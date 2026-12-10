#!/usr/bin/env bash
# lib.sh: shared helpers for the bd bridge RC gate cells (gc v1.5.2).
#
# The bridge release keeps linking beads 1.3.x but has to run under the bd CLI
# 1.3.x AND 1.4.x. Each cell is a black-box drill over real binaries: a gc
# build, a bd release tarball and a Dolt release tarball, every one pinned by
# SHA-256 and installed under the cell's own root. Nothing here touches the
# host's ~/.gc, a user supervisor, systemd or launchd: the isolation env is the
# one test/acceptance/helpers/env.go builds for the Tier A harness.
#
# A cell records one JSON line per step in $GATE_OUT/steps.jsonl and a cell
# verdict in $GATE_OUT/cell.json; summarize.py folds every cell into the
# matrix. Steps keep running after a failure so one run localizes every
# broken step, not only the first.
#
# CI-only: these drills start real Dolt servers and bd proxies. Run them on a
# CI runner (bd-bridge-gate.yml), never on a shared host.

set -euo pipefail

GATE_LIB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
GATE_REPO_ROOT="$(cd "$GATE_LIB_DIR/../.." && pwd)"

# Pins. Overridable from the workflow; the defaults are the gate's contract.
: "${GATE_BD_CONTROL:=v1.3.4}"
: "${GATE_BD_NEXT:=v1.4.0-rc.4}"
: "${GATE_BD_OLD:=v1.2.2}"
: "${GATE_BD_FAKE_VERSION:=1.5.0}"
# bd 1.4 refuses a Dolt older than 2.6.0 outside embedded mode
# (beads internal/doltversion/policy.go RequiredMin), so the 1.4 cells default
# to 2.6.0. GATE_DOLT_PINNED is the hotfix line's own deps.env pin.
: "${GATE_DOLT_NEXT:=2.6.0}"
GATE_DOLT_PINNED="${GATE_DOLT_PINNED:-$(sed -n 's/^DOLT_VERSION=//p' "$GATE_REPO_ROOT/deps.env")}"
# The Dolt v1.5.1 users run today (deps.env before the bridge bumped it to
# 2.6.0): the a-control-dolt22 cell proves bd 1.3 on it still works under the
# gc build. Pinned by SHA-256 in .github/scripts/install-dolt-archive.sh.
: "${GATE_DOLT_FLOOR:=2.2.0}"
: "${GATE_DOLT_CONTROL:=$GATE_DOLT_PINNED}"
# The released gc the upgrade drill starts from, and its tarball SHA-256s
# (gascity_1.5.1_checksums.txt on the v1.5.1 release).
: "${GATE_GC_BASE_VERSION:=v1.5.1}"
# A pre-journal gc (before #6273 made proxied the default), the only kind that
# still creates the gc-managed Dolt topology the c-upgrade-managed cell starts
# from (test/acceptance/helpers/beads_topology.go M5).
: "${GATE_GC_LEGACY_VERSION:=v1.3.1}"

# What the bridge release is expected to say: WI-1's exact refusal, and its
# warn-mode line under GC_BD_VERSION_GUARD=warn.
: "${GATE_GUARD_REGEX:=this gc supports bd >= 1\.3\.0 and < 1\.5\.0}"
: "${GATE_GUARD_WARN_REGEX:=gc: warning: bd v[0-9][^ ]* is outside the supported range.*continuing because GC_BD_VERSION_GUARD=warn}"
: "${GATE_MIGRATION_GUIDANCE_REGEX:=(bd migrate schema|gc beads migrate)}"
# WI-4's gc start refusal line (#9899 wording; migration_guidance.py REFUSAL,
# held equal by test_migration_guidance.py).
: "${GATE_START_REFUSAL:=gc start: refusing to start: the beads stores listed above need the operator first}"
# D4: a store migrated to bd 1.4's schema, with bd 1.3 back on PATH, makes
# gc start refuse with this remedy (cmd/gc/beads_schema_migration.go
# storeAheadRemedy).
: "${GATE_STORE_AHEAD_REGEX:=store needs bd >= 1\.4}"

# guard_names_bd VERSION LOG: gc init's and gc start's refusal names the bd it
# found, on WI-1's missing-dependency line
#   "  - bd (found v1.5.0; this gc supports bd >= 1.3.0 and < 1.5.0)"
# (cmd/gc/bd_version_range_test.go wantBd150RefusalLine; test_lib_guard.py
# holds this check to it). `bd v<version> is not supported` is gc doctor's
# sentence, not theirs. A fixed string, so a bare version cannot pass for it:
# the log's command line holds the cell id ("neg-bd-fake-1.5.0") and the range
# reads "< 1.5.0", but neither says "(found v".
guard_names_bd() {
  grep -Fq -- "- bd (found v$1; " "$2"
}

GATE_ROOT="${GATE_ROOT:-${RUNNER_TEMP:-/tmp}/bd-bridge-gate}"
GATE_CELL="${GATE_CELL:-unnamed}"
GATE_OUT="${GATE_OUT:-$GATE_ROOT/out/$GATE_CELL}"
GATE_TOOLS="$GATE_ROOT/tools"
GATE_STEP_SEQ=0
GATE_REQUIRED_FAILED=0

mkdir -p "$GATE_OUT/logs" "$GATE_TOOLS"
: >"$GATE_OUT/steps.jsonl"

log() { printf '[gate %s] %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }

json_str() { python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$1"; }

# record NAME STATUS KIND DETAIL [LOGFILE]
#   STATUS: pass | fail | info
#   KIND:   required (fails the cell) | observe (recorded, never fails it)
record() {
  local name="$1" status="$2" kind="$3" detail="$4" logfile="${5:-}"
  printf '{"seq":%d,"name":%s,"status":%s,"kind":%s,"detail":%s,"log":%s}\n' \
    "$GATE_STEP_SEQ" "$(json_str "$name")" "$(json_str "$status")" "$(json_str "$kind")" \
    "$(json_str "$detail")" "$(json_str "${logfile#"$GATE_OUT"/}")" >>"$GATE_OUT/steps.jsonl"
  case "$status" in
    pass) log "PASS  $name" ;;
    info) log "INFO  $name: $detail" ;;
    fail)
      log "FAIL  $name: $detail"
      if [[ "$kind" == required ]]; then GATE_REQUIRED_FAILED=1; fi
      ;;
  esac
}

# run_step NAME CMD... : runs CMD with output captured to a per-step log and
# sets STEP_RC / STEP_LOG / STEP_OUT for the caller's assertions. Never exits.
run_step() {
  local name="$1"
  shift
  GATE_STEP_SEQ=$((GATE_STEP_SEQ + 1))
  STEP_LOG="$GATE_OUT/logs/$(printf '%02d' "$GATE_STEP_SEQ")-${name//[^A-Za-z0-9_.-]/_}.log"
  {
    printf '$'
    printf ' %q' "$@"
    printf '\n'
  } >"$STEP_LOG"
  set +e
  timeout --kill-after=30s "${GATE_STEP_TIMEOUT:-600}" "$@" >>"$STEP_LOG" 2>&1
  STEP_RC=$?
  set -e
  printf '\n[exit %d]\n' "$STEP_RC" >>"$STEP_LOG"
}

# expect_ok NAME [required|observe] CMD...
expect_ok() {
  local name="$1" kind="$2"
  shift 2
  run_step "$name" "$@"
  if [[ "$STEP_RC" -eq 0 ]]; then
    record "$name" pass "$kind" "exit 0" "$STEP_LOG"
  else
    record "$name" fail "$kind" "exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  fi
}

# expect_refused NAME KIND REGEX CMD... : CMD must exit non-zero and its output
# must match REGEX (extended, case-insensitive).
expect_refused() {
  local name="$1" kind="$2" regex="$3"
  shift 3
  run_step "$name" "$@"
  if [[ "$STEP_RC" -eq 0 ]]; then
    record "$name" fail "$kind" "exit 0, want a refusal matching /$regex/: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  elif ! grep -Eiq -- "$regex" "$STEP_LOG"; then
    record "$name" fail "$kind" "exit $STEP_RC but no message matching /$regex/: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  else
    record "$name" pass "$kind" "refused (exit $STEP_RC)" "$STEP_LOG"
  fi
}

# judge_step NAME KIND CMD... : CMD is a judge (exit 0 = pass); the end of its
# output is the record's detail either way.
judge_step() {
  local name="$1" kind="$2" status=pass
  shift 2
  run_step "$name" "$@"
  [[ "$STEP_RC" -eq 0 ]] || status=fail
  record "$name" "$status" "$kind" "$(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
}

# observe NAME CMD... : run and record the outcome without judging it.
observe() {
  local name="$1"
  shift
  run_step "$name" "$@"
  record "$name" info observe "exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
}

# check NAME KIND DETAIL CMD... : a pure assertion (no log beyond the detail).
check() {
  local name="$1" kind="$2" detail="$3"
  shift 3
  GATE_STEP_SEQ=$((GATE_STEP_SEQ + 1))
  if "$@"; then
    record "$name" pass "$kind" "$detail"
  else
    record "$name" fail "$kind" "$detail"
  fi
}

# doctor_with_order_retry NAME KIND CMD... : run a `gc doctor --json` CMD and
# judge it like expect_ok, except for gc doctor's cold-start false positive:
# order-firing-current goes blocking when an order that never fired is 1.5x
# its interval overdue, and right after gc start (slow ticks in direct mode)
# it is red in short windows that clear on their own (identical in v1.5.1).
# When CMD exits 1 and that check is the ONLY blocking failure
# (doctor_retry.py classify), the attempt is recorded as info (its log is
# kept), and after GATE_DOCTOR_RETRY_PAUSE seconds the full doctor runs again,
# within GATE_DOCTOR_RETRY_BUDGET seconds of the first attempt. NAME is
# judged on the last run: any other blocking failure, or order-firing-current
# still stale when the budget runs out, fails it. Sets STEP_LOG to the last
# run's log.
doctor_with_order_retry() {
  local name="$1" kind="$2"
  shift 2
  local pause="${GATE_DOCTOR_RETRY_PAUSE:-20}" budget="${GATE_DOCTOR_RETRY_BUDGET:-240}"
  local start="$SECONDS" attempt=1 verdict verdict_rc
  while :; do
    run_step "$name" "$@"
    if [[ "$STEP_RC" -eq 0 ]]; then
      local detail="exit 0"
      ((attempt == 1)) || detail="exit 0 on attempt $attempt, $((SECONDS - start))s after the first"
      record "$name" pass "$kind" "$detail" "$STEP_LOG"
      return 0
    fi
    verdict_rc=0
    if [[ "$STEP_RC" -eq 1 ]]; then
      verdict="$(python3 "$GATE_LIB_DIR/doctor_retry.py" classify --log "$STEP_LOG" 2>&1)" || verdict_rc=$?
    fi
    if [[ "$verdict_rc" -eq 3 ]] && ((SECONDS - start + pause < budget)); then
      record "$name-stale-order-$attempt" info observe \
        "attempt $attempt: $verdict; re-running doctor in ${pause}s" "$STEP_LOG"
      sleep "$pause"
      attempt=$((attempt + 1))
      continue
    fi
    local why=""
    if [[ "$verdict_rc" -eq 3 ]]; then
      why="order-firing-current still stale after $attempt attempt(s) in $((SECONDS - start))s (budget ${budget}s): "
    elif [[ "$STEP_RC" -eq 1 ]]; then
      why="$verdict: "
    fi
    record "$name" fail "$kind" "exit $STEP_RC (attempt $attempt): $why$(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
    return 0
  done
}

tail_excerpt() {
  tail -n 12 "$1" | tr '\n' ' ' | sed 's/  */ /g' | cut -c1-600
}

# ---------------------------------------------------------------------------
# Binaries. Every artifact is verified against a pinned SHA-256 by the repo's
# own installers (.github/scripts/install-{bd,dolt}-archive.sh); the gc base
# releases are verified here against their gascity_<v>_checksums.txt.

install_bd() { # VERSION -> prints the bd path
  local version="$1" dir="$GATE_TOOLS/bd-$1/bin"
  if [[ ! -x "$dir/bd" ]]; then
    BD_INSTALL_BIN_DIR="$dir" "$GATE_REPO_ROOT/.github/scripts/install-bd-archive.sh" "$version" >&2
  fi
  printf '%s\n' "$dir/bd"
}

install_dolt() { # VERSION -> prints the dolt path
  local version="$1" dir="$GATE_TOOLS/dolt-$1/bin"
  if [[ ! -x "$dir/dolt" ]]; then
    DOLT_INSTALL_BIN_DIR="$dir" "$GATE_REPO_ROOT/.github/scripts/install-dolt-archive.sh" "$version" >&2
  fi
  printf '%s\n' "$dir/dolt"
}

gc_release_sha() { # VERSION TUPLE
  case "$1:$2" in
    v1.5.1:linux_amd64) echo 3a405a5455eb6216f7f65d4516a614e4913d83bc8964df8800e0533ab2d40044 ;;
    v1.5.1:linux_arm64) echo e75083c01562b1a66cb1931c336139693f51effa0e48dc91c402556bddf50e72 ;;
    v1.5.1:darwin_arm64) echo 26c56827bf1606f19720bd26b52f910700ff2d7fb7e1801da12ed7679d2e02a2 ;;
    v1.5.1:darwin_amd64) echo 6aac6aa31c5fab4552ed2b3ef44909ebd5474d3424e0550116a9aa846d0ae2a3 ;;
    # gascity_1.3.1_checksums.txt on the v1.3.1 release.
    v1.3.1:linux_amd64) echo b773b94d439085e78beb7983a3497f1f628d64feb049874ebedfa6a4c2aae21c ;;
    v1.3.1:linux_arm64) echo 99a0243e56612da8ec9a891fbb69ede1a2051a71381403edaf42864fb697c538 ;;
    v1.3.1:darwin_arm64) echo c6aebdca4f93ef2d32ceae565b487d7942361adc5901936fe7724cfd336691d5 ;;
    v1.3.1:darwin_amd64) echo 66a59e05e8a181d1bfb5d7925b1d2a49b6e5399990cf8571d36da07eae23264d ;;
    *) return 1 ;;
  esac
}

install_gc_release() { # VERSION -> prints the gc path
  local version="$1" dir="$GATE_TOOLS/gc-$1/bin"
  if [[ -x "$dir/gc" ]]; then
    printf '%s\n' "$dir/gc"
    return
  fi
  local os arch tuple sha archive tmp
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) arch="$(uname -m)" ;; esac
  tuple="${os}_${arch}"
  sha="$(gc_release_sha "$version" "$tuple")" || {
    echo "no pinned gc ${version} checksum for ${tuple}" >&2
    return 1
  }
  archive="gascity_${version#v}_${tuple}.tar.gz"
  tmp="$(mktemp -d)"
  curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors -o "$tmp/$archive" \
    "https://github.com/gastownhall/gascity/releases/download/${version}/${archive}"
  local got
  got="$(sha256sum "$tmp/$archive" | cut -d' ' -f1)"
  if [[ "$got" != "$sha" ]]; then
    echo "gc ${version} checksum mismatch: expected ${sha}, got ${got}" >&2
    return 1
  fi
  tar -xzf "$tmp/$archive" -C "$tmp"
  mkdir -p "$dir"
  cp "$(find "$tmp" -type f -name gc -perm -u+x | head -1)" "$dir/gc"
  chmod 0755 "$dir/gc"
  rm -rf "$tmp"
  printf '%s\n' "$dir/gc"
}

# make_fake_bd REAL_BD VERSION -> prints a bd that claims VERSION and forwards
# every other command to REAL_BD. It stands in for a bd release gc has never
# seen (the upper bound of the guard); nothing it forwards is changed except
# the version it reports through `bd version` and `bd context --json`.
make_fake_bd() {
  local real="$1" version="$2" dir="$GATE_TOOLS/bd-fake-$2/bin"
  mkdir -p "$dir"
  sed -e "s|@REAL_BD@|$real|g" -e "s|@FAKE_VERSION@|$version|g" \
    "$GATE_LIB_DIR/fake-bd.sh.in" >"$dir/bd"
  chmod 0755 "$dir/bd"
  printf '%s\n' "$dir/bd"
}

# ---------------------------------------------------------------------------
# Isolation env: mirrors test/acceptance/helpers/env.go (NewEnv + TopologyEnv).

setup_env() {
  export GC_HOME="$GATE_ROOT/gchome-$GATE_CELL"
  export XDG_RUNTIME_DIR="$GATE_ROOT/xdg-$GATE_CELL"
  export TMUX_TMPDIR="$XDG_RUNTIME_DIR/tmux"
  export DOLT_ROOT_PATH="$GC_HOME"
  export GIT_CONFIG_GLOBAL="$GC_HOME/gitconfig"
  export GIT_CONFIG_NOSYSTEM=1
  export GC_SESSION=subprocess
  export GC_BEADS=bd
  export BD_NON_INTERACTIVE=1
  unset GC_DOLT GC_BEADS_BACKEND BEADS_DIR BD_ALLOW_MIGRATE || true
  mkdir -p "$GC_HOME/bin" "$GC_HOME/.dolt" "$TMUX_TMPDIR" "$GATE_ROOT/active/bin"
  chmod 0700 "$XDG_RUNTIME_DIR" "$TMUX_TMPDIR"
  printf '{"user.name":"gc-test","user.email":"gc-test@test.local"}' >"$GC_HOME/.dolt/config_global.json"
  cat >"$GIT_CONFIG_GLOBAL" <<'EOF'
[user]
	name = gc-test
	email = gc-test@test.local
[beads]
	role = maintainer
[safe]
	directory = *
[init]
	defaultBranch = main
EOF
  # Service-manager shims: gc must fork its supervisor, never hand it to the
  # host's systemd/launchd (helpers/env.go installServiceManagerShims).
  local shim
  for shim in systemctl launchctl; do
    printf '#!/bin/sh\nexit 1\n' >"$GC_HOME/bin/$shim"
    chmod 0755 "$GC_HOME/bin/$shim"
  done
  # Hermetic provider double: an agent that never calls a model
  # (helpers/provider_shim.go).
  printf '#!/bin/sh\nexec sleep 3600\n' >"$GC_HOME/bin/claude"
  chmod 0755 "$GC_HOME/bin/claude"
  local port
  port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
  printf '[supervisor]\nport = %d\nbind = "127.0.0.1"\n' "$port" >"$GC_HOME/supervisor.toml"
  # $GC_HOME/bin (shims) first, then the active toolset the drill swaps.
  export PATH="$GC_HOME/bin:$GATE_ROOT/active/bin:$PATH"
}

# use_tools GC BD DOLT : point the active toolset at these binaries. Swapping a
# binary under a live city is exactly what a `brew upgrade` does.
use_tools() {
  ln -sfn "$1" "$GATE_ROOT/active/bin/gc"
  ln -sfn "$2" "$GATE_ROOT/active/bin/bd"
  ln -sfn "$3" "$GATE_ROOT/active/bin/dolt"
  hash -r
  {
    echo "gc:   $(readlink "$GATE_ROOT/active/bin/gc") -> $("$GATE_ROOT/active/bin/gc" version 2>&1 | head -1)"
    echo "bd:   $(readlink "$GATE_ROOT/active/bin/bd") -> $("$GATE_ROOT/active/bin/bd" version 2>&1 | head -1)"
    echo "dolt: $(readlink "$GATE_ROOT/active/bin/dolt") -> $("$GATE_ROOT/active/bin/dolt" version 2>&1 | head -1)"
  } | tee -a "$GATE_OUT/toolsets.txt" >&2
}

# A git rig, as createGitRig in the acceptance suite makes it.
make_git_rig() { # PATH
  mkdir -p "$1"
  git -C "$1" init -q
  git -C "$1" commit -q --allow-empty -m "rig root"
}

gc_stop_all() { # CITY: the re-runnable stop order of helpers/beads_topology.go Stop.
  gc stop "$1" >/dev/null 2>&1 || true
  gc supervisor stop --wait >/dev/null 2>&1 || true
  gc stop "$1" >/dev/null 2>&1 || true
}

# ---------------------------------------------------------------------------
# Foreign-handshake sentinel. bd 1.4's proxy data port accepts only a client
# that speaks first with "BDPROXY1 <token> <nonce>\n"; a plain MySQL client
# waits for a server greeting that never comes and is closed after 5s
# (beads internal/storage/dbproxy/proxy/data_auth.go). The proxy logs that only
# under BD_DEBUG, which would change bd's output under gc, so the sentinel
# watches the wire instead: a loopback capture plus a poll of every proxy.pid,
# judged by handshake_sentinel.py after the cell.

sentinel_start() { # ROOT...
  GATE_PCAP="$GATE_OUT/loopback.pcap"
  GATE_PORTS="$GATE_OUT/proxy-records.jsonl"
  : >"$GATE_PORTS"
  if command -v tcpdump >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
    # shellcheck disable=SC2024 # tcpdump's own diagnostics, a user-owned file
    sudo -n tcpdump -i lo -U -nn -s 192 -w "$GATE_PCAP" 'tcp' >"$GATE_OUT/logs/tcpdump.log" 2>&1 &
    GATE_TCPDUMP_PID=$!
  else
    GATE_TCPDUMP_PID=""
    log "sentinel: no tcpdump/sudo; the foreign-handshake check will be recorded as unavailable"
  fi
  (
    # The poll outlives missing roots and find errors; it must not inherit -e.
    # `seen` scopes each record to the polls that saw it: the judge holds a
    # connection to the record live at its first packet, since a freed port
    # can come back as another proxy's data or control port.
    set +euo pipefail
    while :; do
      find "$@" -name proxy.pid -type f 2>/dev/null | while read -r f; do
        printf '{"file":%s,"seen":%s,"record":%s}\n' "$(json_str "$f")" "$(date +%s)" "$(tr -d '\n' <"$f" 2>/dev/null || echo null)"
      done >>"$GATE_PORTS"
      sleep 1
    done
  ) &
  GATE_POLL_PID=$!
}

sentinel_stop_and_judge() { # KIND [--require-judged]
  local kind="${1:-required}" require="${2:-}"
  kill "$GATE_POLL_PID" 2>/dev/null || true
  if [[ -z "$GATE_TCPDUMP_PID" ]]; then
    # A required (or --require-judged) sentinel that never ran proved nothing:
    # fail closed instead of passing silently.
    if [[ "$kind" == required || -n "$require" ]]; then
      record "no-plain-mysql-dial-of-bdproxy1-port" fail "$kind" "sentinel unavailable (no tcpdump or passwordless sudo)"
    else
      record "no-plain-mysql-dial-of-bdproxy1-port" info observe "sentinel unavailable (no tcpdump or passwordless sudo)"
    fi
    return
  fi
  sleep 1
  sudo -n kill -INT "$GATE_TCPDUMP_PID" 2>/dev/null || true
  wait "$GATE_TCPDUMP_PID" 2>/dev/null || true
  sudo -n chown "$(id -u):$(id -g)" "$GATE_PCAP" 2>/dev/null || true
  run_step "sentinel-judge" python3 "$GATE_LIB_DIR/handshake_sentinel.py" \
    --pcap "$GATE_PCAP" --records "$GATE_PORTS" --json "$GATE_OUT/sentinel.json" ${require:+"$require"}
  # The capture is large; keep only the verdict unless the sentinel failed.
  # A capture tcpdump never wrote must not stop the verdict being recorded.
  if [[ "$STEP_RC" -eq 0 ]]; then
    rm -f "$GATE_PCAP"
  elif [[ -f "$GATE_PCAP" ]]; then
    gzip -f "$GATE_PCAP" || log "sentinel: could not compress $GATE_PCAP; kept it as is"
  fi
  if [[ "$STEP_RC" -eq 0 ]]; then
    record "no-plain-mysql-dial-of-bdproxy1-port" pass "$kind" "$(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  else
    record "no-plain-mysql-dial-of-bdproxy1-port" fail "$kind" "$(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  fi
}

# ---------------------------------------------------------------------------

# finish CELL_TITLE : writes cell.json and exits non-zero when a required step
# failed.
finish() {
  local title="$1" verdict=pass
  if [[ "$GATE_REQUIRED_FAILED" -ne 0 ]]; then verdict=fail; fi
  python3 - "$GATE_OUT" "$GATE_CELL" "$title" "$verdict" <<'PY'
import json, os, sys
out, cell, title, verdict = sys.argv[1:5]
steps = [json.loads(l) for l in open(os.path.join(out, "steps.jsonl")) if l.strip()]
tools = ""
p = os.path.join(out, "toolsets.txt")
if os.path.exists(p):
    tools = open(p).read()
json.dump({"cell": cell, "title": title, "verdict": verdict, "toolsets": tools,
           "gc_ref": os.environ.get("GITHUB_SHA", ""), "steps": steps},
          open(os.path.join(out, "cell.json"), "w"), indent=2)
PY
  log "cell $GATE_CELL: $verdict"
  [[ "$verdict" == pass ]]
}
