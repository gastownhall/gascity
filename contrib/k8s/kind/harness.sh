#!/usr/bin/env bash
# harness.sh - bring up a kind cluster, build and push the contrib/k8s images,
# apply contrib/k8s, run a gascity city whose sessions are pods, sling ONE bead,
# verify on the host that this exact bead closed, and tear down only what this
# run created. It writes a durable report (report.json) either way.
#
# Ported from the investigator's harness (ga-61pa5gih, k8s baseline; plan epic
# gm-oq61pu), the ONE existing artifact. Changes from that artifact:
#   - no PID files or pid records: processes are found in the process table,
#     scoped by this run's unique state path (down)
#   - a unique per-run identity names the cluster and registry; a pre-existing
#     cluster or registry is refused, never reused
#   - report.json (gascity.k8s-kind-smoke.report/v1) is written from an EXIT /
#     TERM / INT trap, with sanitized diagnostics, stage timings, the cleanup
#     result, and mode-aware workaround accounting (report.py)
#   - closure is verified on the host with `gc bd show <id> --json` (id match
#     and status closed); the pod's own claim of success is not evidence
#   - the node image is pinned by digest; installs are skipped when a tool is
#     already present; INJECT_FAILURE and HARNESS_WORKAROUNDS_OFF exist for
#     proving the report and the workaround inventory
#
# Usage:  harness.sh all          # preflight up build push deploy city smoke, then down + report
#         harness.sh up|build|push|deploy|city|smoke|down|status|report
#
# Everything is configured by environment; no prompts. State lives under
# $HARNESS_STATE (never /tmp: hosts sweep it daily). Exit 0 only when the slung
# bead is verified closed AND cleanup of everything this run made succeeded.
#
# SMOKE_AGENT=probe (default) runs a deterministic, LLM-free shell agent: it
# claims routed work with `gc hook --claim` inside its pod and closes it with
# bd. It needs no credentials. SMOKE_AGENT=claude runs the example coder agent;
# it needs CLAUDE_CREDENTIALS_JSON (its refresh token is removed before it
# enters the cluster) and spends model tokens; this lane never runs it.
#
# Each accommodation for a gascity defect is marked with a WORKAROUND marker:
# the word, then the id (and optionally a source location) in parentheses. The
# ids are exactly the entries of workaround-inventory.json; report.py refuses
# a mismatch, and derive-markers.py lists them. HARNESS_WORKAROUNDS_OFF=<id>,..
# switches blocks off: a run that still passes with one off, and exercised its
# path, is the removal proof the report records.
set -Eeuo pipefail

# ---------------------------------------------------------------- settings
KIND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SELF="$KIND_DIR/$(basename "${BASH_SOURCE[0]}")"
GASCITY_SRC="${GASCITY_SRC:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}"
HARNESS_STATE="${HARNESS_STATE:-/var/tmp/gc-k8s-harness-${USER:-ci}}"
HARNESS_REPORT_DIR="${HARNESS_REPORT_DIR:-$HARNESS_STATE/report}"
NAMESPACE=gc                                           # contrib/k8s hard-codes "gc"
REGISTRY_PORT="${REGISTRY_PORT:-5001}"
DOLT_PF_PORT="${DOLT_PF_PORT:-13307}"
API_PORT="${API_PORT:-19443}"                          # the city controller API (loopback)
SMOKE_AGENT="${SMOKE_AGENT:-probe}"                    # probe | claude
SMOKE_TIMEOUT="${SMOKE_TIMEOUT:-300}"                  # seconds for the slung bead to close
INJECT_FAILURE="${INJECT_FAILURE:-none}"               # none | smoke | before-report
HARNESS_WORKAROUNDS_OFF="${HARNESS_WORKAROUNDS_OFF:-}" # comma-separated inventory ids
HOST_OS="$(uname -s | tr 'A-Z' 'a-z')"
case "$(uname -m)" in
  x86_64|amd64) HOST_ARCH=amd64 ;;
  arm64|aarch64) HOST_ARCH=arm64 ;;
  *) HOST_ARCH="$(uname -m)" ;;
esac
# The pinned SHA-256s below belong to the default KIND_VERSION/KUBECTL_VERSION;
# set KIND_SHA256/KUBECTL_SHA256 alongside a different version.
case "$HOST_OS-$HOST_ARCH" in
  linux-amd64)
    kind_sum=aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d
    kubectl_sum=9a1b55af2795b25dd288dbef62387db9b5530087ab918d28c6ad067f2e3cb07c ;;
  linux-arm64)
    kind_sum=20022bee6cfcd5086cb7234d218e3454e6090022f2a8f55d1fa7fcf42c3867a2
    kubectl_sum=da160b41491cc5c5e575d78bb665810fb900f70fad666d834094b24ec56d304f ;;
  darwin-amd64)
    kind_sum=5a99f26f57246dc9319dd294803313197a0f34d33c525b3ea8b655db5916ece0
    kubectl_sum=82db1bc2b466e9f46ed36d609d8c10523a425664e6e648a666df252b9502fe9e ;;
  darwin-arm64)
    kind_sum=0c8c7dbe5e23594a198b786c4bc13dacc101fa6196b0cb0b23a1ca44e61f4b4f
    kubectl_sum=7ac1234e7731e902e5ab2153e2ed29bbe7abddd7b0be5ffd94afb7df47da8f27 ;;
  *) kind_sum=""; kubectl_sum="" ;;
esac
KIND_VERSION="${KIND_VERSION:-v0.33.0}"
KIND_SHA256="${KIND_SHA256:-$kind_sum}"
KUBECTL_VERSION="${KUBECTL_VERSION:-v1.37.3}"
KUBECTL_SHA256="${KUBECTL_SHA256:-$kubectl_sum}"
NODE_IMAGE="${NODE_IMAGE:-kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5}"
SKIP_BUILD="${SKIP_BUILD:-0}"                          # 1 = images gc-agent-base etc. already built locally
# The local registry the nodes pull from, pinned by the index digest of registry:2.
REGISTRY_IMAGE="${REGISTRY_IMAGE:-docker.io/library/registry@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373}"
# Time bounds. HARNESS_DEADLINE is the budget for every stage of a run and
# HARNESS_TEARDOWN_BUDGET the budget for diagnostics plus teardown after it;
# their sum stays below the workflow step's 30 minutes, so a hung tool still
# ends with diagnostics, cleanup and a report. Each external command also has
# its own cap (T_* below); a command never runs past the time that is left.
HARNESS_DEADLINE="${HARNESS_DEADLINE:-1500}"
HARNESS_TEARDOWN_BUDGET="${HARNESS_TEARDOWN_BUDGET:-240}"
T_INSTALL=180; T_BUILD=900; T_PUSH=180; T_KIND_CREATE=420; T_APPLY=120
T_ROLLOUT=270; T_GC=120; T_QUERY=30; T_CLEAN=120
# KEEP=1 skips teardown; KEEP_IMAGES=1 keeps the images this run tagged.

if [ -z "${KIND_EXPERIMENTAL_PROVIDER:-}" ]; then
  if command -v podman >/dev/null 2>&1 && ! docker info >/dev/null 2>&1; then
    export KIND_EXPERIMENTAL_PROVIDER=podman
  else
    export KIND_EXPERIMENTAL_PROVIDER=docker
  fi
fi
ENGINE="${ENGINE:-$KIND_EXPERIMENTAL_PROVIDER}"         # podman | docker, for builds/push

BIN="$HARNESS_STATE/bin"; LOGS="$HARNESS_STATE/logs"; RUN="$HARNESS_STATE/run"
HOST_TOOLS="$HARNESS_STATE/host-tools"                  # macOS only: links to tmux, flock, lsof
CREATED="$HARNESS_STATE/created.list"                   # what down may remove
export KUBECONFIG="$RUN/kubeconfig"
export PATH="$BIN:$PATH"
CITY="$RUN/city"; GCHOME="$RUN/gchome"; GCUSERHOME="$RUN/home"
INVENTORY="$KIND_DIR/workaround-inventory.json"

CMD="${1:-all}"
CURRENT=""          # the stage in progress; non-empty at exit means it did not finish
FAILED_STAGE=""
# OWNED becomes 1 only once this invocation has passed every refusal that
# protects an earlier run's resources. Until then the exit trap tears nothing
# down: a refused invocation owns nothing, and what created.list names belongs
# to whoever recorded it.
OWNED=0

log()  { printf '%s [harness] %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }
die()  { log "FAIL: $*"; exit 1; }

# The harness runs on Linux (GNU userland) and macOS (BSD userland).
owner_and_mode() { stat -c '%u %a' "$1" 2>/dev/null || stat -f '%u %Lp' "$1"; }
# GNU and uutils coreutils sha256sum check with --status; macOS's has no --status.
coreutils_sha256sum() { case "$(sha256sum --version 2>/dev/null)" in *coreutils*) return 0 ;; esac; return 1; }
# Bracket ranges follow the locale's collation in bash 3.2, so the hex digits
# are listed; uppercase digests are accepted, as sha256sum -c accepts them.
sha256_matches() { # file sum
  local sum h
  sum=$(printf '%s' "$2" | LC_ALL=C tr ABCDEF abcdef)
  case "$sum" in ''|*[!0123456789abcdef]*) return 1 ;; esac
  [ "${#sum}" = 64 ] || return 1
  if coreutils_sha256sum; then echo "$sum  $1" | sha256sum -c --status
  else h=$(shasum -a 256 "$1") || return 1; [ "${h%% *}" = "$sum" ]; fi
}
sha256_record() {
  if coreutils_sha256sum; then sha256sum "$1"; else shasum -a 256 "$1"; fi
}
sed_inplace() { sed -i.bak "$1" "$2" && rm -f "$2.bak"; }

# secure_state makes sure the state dir holds this user's tools, kubeconfig and
# credentials and nobody else's: it is created private (0700), and an existing
# one is refused when it is a symlink, owned by someone else, or writable by
# group or other.
secure_state() {
  local d="$HARNESS_STATE" owner mode
  [ ! -L "$d" ] || die "state dir $d is a symlink; refusing to put a kubeconfig behind it"
  if [ ! -e "$d" ]; then
    mkdir -p "$(dirname "$d")" && mkdir -m 0700 "$d" || die "cannot create state dir $d"
  fi
  [ -d "$d" ] || die "state dir $d is not a directory"
  read -r owner mode < <(owner_and_mode "$d") || die "cannot stat state dir $d"
  case "$owner" in ''|*[!0123456789]*) die "cannot stat state dir $d" ;; esac
  case "$mode" in ''|*[!01234567]*) die "cannot stat state dir $d" ;; esac
  [ "$owner" = "$(id -u)" ] || die "state dir $d is owned by another user"
  if [ $(( 8#$mode & 8#022 )) -ne 0 ]; then
    die "state dir $d is writable by group or others (mode $mode); chmod go-w it or choose another HARNESS_STATE"
  fi
}
case "$CMD" in
  all|up|build|push|deploy|city|smoke|down|status|report) secure_state ;;
esac

# Time budget (see the T_* settings): WINDOW_END is the $SECONDS value after
# which no new external command starts. $SECONDS, not the date command, so a
# fixture or a skewed clock cannot move it.
case "$HARNESS_DEADLINE$HARNESS_TEARDOWN_BUDGET" in
  ''|*[!0-9]*) die "HARNESS_DEADLINE and HARNESS_TEARDOWN_BUDGET must be whole seconds" ;;
esac
[ "$HARNESS_DEADLINE" -ge 1 ] && [ "$HARNESS_TEARDOWN_BUDGET" -ge 1 ] || die "HARNESS_DEADLINE and HARNESS_TEARDOWN_BUDGET must be at least 1"
open_window() { WINDOW_END=$(( SECONDS + $1 )); }
open_window "$HARNESS_DEADLINE"
# cap_for prints the seconds a command capped at $1 may still run.
cap_for() {
  local left=$(( WINDOW_END - SECONDS ))
  if [ "$left" -le 0 ]; then echo 0; elif [ "$1" -lt "$left" ]; then echo "$1"; else echo "$left"; fi
}
# bounded runs an external command for at most $1 seconds or the time left,
# terminating it (and, after 5 more seconds, killing it). --foreground keeps it in
# this script's process group, so a signal sent to the whole group (a canceled
# workflow, the test driver) still reaches it instead of orphaning it. It returns
# 124 when the time ran out, and starts nothing once the window is shut.
bounded() {
  local cap=$1 secs rc=0; shift
  secs=$(cap_for "$cap")
  if [ "$secs" -le 0 ]; then log "time budget spent before: ${1:-} ${2:-}"; return 124; fi
  timeout --foreground --kill-after=5 "$secs" "$@" || rc=$?
  if [ "$rc" = 124 ] || [ "$rc" = 137 ]; then log "timed out after ${secs}s: ${1:-} ${2:-}"; fi
  return "$rc"
}
# wait_for waits up to $3 seconds (or the time left) for pattern $2 in file $1.
wait_for() {
  local end=$(( SECONDS + $(cap_for "$3") ))
  while [ "$SECONDS" -lt "$end" ]; do grep -aq "$2" "$1" 2>/dev/null && return 0; nap 1; done
  return 1
}

# Run identity. In CI it is the workflow run and attempt; locally it is random
# and remembered in the state dir so the stage subcommands share it.
if [ -n "${GITHUB_RUN_ID:-}" ]; then
  RUN_ID="${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT:-1}"
elif [ -s "$RUN/run-id" ]; then
  RUN_ID="$(cat "$RUN/run-id")"
else
  RUN_ID="l$$-${RANDOM}${RANDOM}"
fi
RUN_ID="$(printf '%s' "$RUN_ID" | tr -c 'A-Za-z0-9-\n' '-' | tr 'A-Z' 'a-z')"
HARNESS_NAME="${HARNESS_NAME:-gck8s-${RUN_ID}}"        # kind cluster name
REGISTRY_NAME="${REGISTRY_NAME:-${HARNESS_NAME}-registry}"
RUN_TAG="${RUN_TAG:-r${RUN_ID}}"
REG="localhost:${REGISTRY_PORT}"

# retain records something this run used but does not remove, for the report.
retain() { printf '%s\n' "$*" >> "$RUN/cleanup.retained"; }
made() { printf '%s\n' "$*" >> "$CREATED"; }            # record a thing this run created
was_made() { grep -qxF "$*" "$CREATED" 2>/dev/null; }
# nap sleeps in real time with a shell builtin: polls must not depend on a
# sleep binary, and deadlines use $SECONDS, not the date command.
nap() {
  if { : <> <(:); } 2>/dev/null; then read -rt "$1" <> <(:) 2>/dev/null || true; return; fi
  # macOS cannot open a process substitution read-write; a FIFO opened
  # read-write never reaches EOF either, so read waits out its timeout.
  [ -p "$RUN/nap.fifo" ] || mkfifo "$RUN/nap.fifo" 2>/dev/null || true
  read -rt "$1" <> "$RUN/nap.fifo" 2>/dev/null || true
}

# redact masks credential-looking values in diagnostics before they leave the
# state dir: NAME=value pairs whose name mentions a token or secret, JSON and
# kubeconfig token fields, and model API keys.
redact() {
  sed -E \
    -e 's/([A-Za-z0-9_]*(TOKEN|SECRET|PASSWORD|CREDENTIAL|API_KEY)[A-Za-z0-9_]*)=[^[:space:]"'"'"']+/\1=REDACTED/g' \
    -e 's/("[A-Za-z-]*([Tt]oken|[Pp]assword|key-data|certificate-data|authority-data)"[[:space:]]*:[[:space:]]*")[^"]*"/\1REDACTED"/g' \
    -e 's/(([Tt]oken|password|client-key-data|client-certificate-data):[[:space:]]*)[^[:space:]]+/\1REDACTED/g' \
    -e 's/sk-ant-[A-Za-z0-9_-]+/sk-ant-REDACTED/g'
}

# wa_on says whether workaround <id> is applied, and records that the decision
# (so the path) was reached: report.py turns that into removal evidence.
wa_quiet() { case ",${HARNESS_WORKAROUNDS_OFF}," in *",$1,"*) return 1 ;; esac; return 0; }
wa_on() {
  local on=1; wa_quiet "$1" || on=0
  printf '%s\t%s\n' "$1" "$on" >> "$RUN/evidence.tsv"
  [ "$on" = 1 ]
}

mkdirs() {
  mkdir -p "$BIN" "$LOGS" "$RUN" "$GCHOME" "$GCUSERHOME" "$HARNESS_REPORT_DIR"
  [ -s "$RUN/run-id" ] || printf '%s\n' "$RUN_ID" > "$RUN/run-id"
  # /var/tmp is swept after 30 idle days and the scratch reaper takes unmarked
  # dirs after 7; the marker (with text) keeps the state for the run's owner.
  [ -s "$HARNESS_STATE/.gc-no-reap" ] || printf 'gascity k8s kind harness state (%s); delete when done\n' "$HARNESS_NAME" > "$HARNESS_STATE/.gc-no-reap"
  touch "$CREATED"
}

# gc runs with a scratch HOME/GC_HOME and none of the caller's GC_*/BEADS_*
# variables, so it can never touch a live city on the same host. kind and the
# container engine keep the real HOME (rootless podman storage lives there).
gcx() {
  local -a extra=()
  # A spent window leaves no time, and timeout treats a duration of 0 as "no
  # limit": start nothing, as bounded does.
  local secs; secs=$(gcx_secs)
  if [ "$secs" -le 0 ]; then log "time budget spent before: ${1:-} ${2:-}"; return 124; fi
  local image="$REG/gc-agent:$RUN_TAG"
  wa_quiet pullalways || image="gc-agent:$RUN_TAG"
  # WORKAROUND(session-k8s-env, cmd/gc/runtime_registry.go): [session.k8s] in
  # city.toml is ignored; the provider reads only GC_K8S_* from its environment.
  if wa_quiet session-k8s-env; then
    extra=(GC_K8S_IMAGE="$image" GC_K8S_NAMESPACE="$NAMESPACE")
  fi
  [ "$HOST_OS" != darwin ] || [ -d "$HOST_TOOLS" ] || link_host_tools
  env -i HOME="$GCUSERHOME" USER="${USER:-ci}" LANG=C.UTF-8 TERM=xterm-256color \
    PATH="$GASCITY_SRC:$BIN:/usr/local/bin:/usr/bin:/bin$(gcx_host_tools_path)" \
    GC_HOME="$GCHOME" KUBECONFIG="$KUBECONFIG" GC_DISABLE_USAGE_METRICS=1 \
    ${extra[@]+"${extra[@]}"} timeout --foreground --kill-after=5 "$secs" "$@"
}
# On macOS, tools gcx needs (gc init's tmux, flock, lsof and jq, and timeout)
# may live outside gcx's fixed PATH: in Homebrew, or lsof in /usr/sbin.
# link_host_tools links exactly those tools into HOST_TOOLS, which gcx appends
# after the system directories; no other host directory reaches gcx, and Linux
# hosts keep gcx's PATH as it was.
link_host_tools() {
  [ "$HOST_OS" = darwin ] || return 0
  local t p
  rm -rf "$HOST_TOOLS" && mkdir -p "$HOST_TOOLS" || die "cannot create $HOST_TOOLS"
  for t in tmux flock lsof jq timeout; do
    p=$(command -v "$t" 2>/dev/null) || { [ "$t" != lsof ] || [ ! -x /usr/sbin/lsof ] || p=/usr/sbin/lsof; }
    case "$p" in
      /*) ln -s "$p" "$HOST_TOOLS/$t" ;;
      *) die "missing $t, which gc needs on the host (brew install $t)" ;;
    esac
  done
}
gcx_host_tools_path() { [ "$HOST_OS" != darwin ] || printf ':%s' "$HOST_TOOLS"; }
# GCX_CAP=<seconds> in front of a gcx call caps it (default T_GC); 0 leaves it
# unbounded, for the long-lived controller that down stops.
gcx_secs() {
  local cap="${GCX_CAP:-$T_GC}"
  if [ "$cap" = 0 ]; then echo "$(( 86400 * 7 ))"; else cap_for "$cap"; fi
}

# ---------------------------------------------------------------- records
reset_records() {
  : > "$RUN/stages.tsv"; : > "$RUN/evidence.tsv"; : > "$RUN/versions.tsv"
  rm -f "$RUN/smoke.env" "$RUN/cleanup.env" "$RUN/cleanup.leftovers" "$RUN/cleanup.retained" "$RUN/outcome.env"
}
stage_done() { printf '%s\t%s\t%s\n' "$1" "$2" "$3" >> "$RUN/stages.tsv"; }
# stage runs one stage function. errexit stays live inside it (it is not in an
# if/|| context), so any failing command ends the run; the EXIT trap then
# records the stage as failed because CURRENT is still set.
stage() {
  CURRENT="$1"; local t0=$SECONDS
  [ "$SECONDS" -lt "$WINDOW_END" ] || die "the ${HARNESS_DEADLINE}s run deadline passed before stage $1 started"
  "$@"
  stage_done "$1" pass $(( SECONDS - t0 ))
  CURRENT=""
}
record_version() { printf '%s\t%s\n' "$1" "$2" >> "$RUN/versions.tsv"; }

# ---------------------------------------------------------------- tools
need_tool() { # name url sha256
  local name=$1 url=$2 sum=$3
  [ -n "$sum" ] || die "no pinned sha256 for $name on $HOST_OS-$HOST_ARCH; set $(printf %s "$name" | tr a-z A-Z)_SHA256"
  if [ -x "$BIN/$name" ] && sha256_matches "$BIN/$name" "$sum"; then return; fi
  command -v curl >/dev/null || die "missing curl (needed to install $name)"
  log "installing $name from $url"
  bounded "$T_INSTALL" curl -fsSL --retry 3 --connect-timeout 20 --max-time 180 -o "$BIN/$name.tmp" "$url" || die "downloading $name failed"
  sha256_matches "$BIN/$name.tmp" "$sum" || die "$name sha256 mismatch"
  chmod 0755 "$BIN/$name.tmp"; mv -f "$BIN/$name.tmp" "$BIN/$name"
}
# pinned_tool installs bd or dolt with the repo's checksum-pinned installer and
# records the hash of what it installed (trust on first install, with the
# installer's own archive check as the root of trust). A tool already present is
# kept only while that record verifies; anything else is replaced, never trusted.
pinned_tool() { # name installer-script version
  local name=$1 script=$2 version=$3 var
  if [ -x "$BIN/$name" ] && [ -s "$BIN/$name.sha256" ] && sha256_matches "$BIN/$name" "$(cut -d ' ' -f 1 "$BIN/$name.sha256")"; then
    return
  fi
  [ ! -e "$BIN/$name" ] || log "$name under $BIN has no checksum record that verifies; reinstalling it"
  rm -f "$BIN/$name" "$BIN/$name.sha256"
  var="$(printf '%s' "$name" | tr 'a-z' 'A-Z')_INSTALL_BIN_DIR"
  ( cd "$GASCITY_SRC" && export "$var=$BIN" && bounded "$T_INSTALL" ".github/scripts/$script" "$version" ) >"$LOGS/install-$name.log" 2>&1 \
    || { cat "$LOGS/install-$name.log" >&2; die "installing $name"; }
  [ -x "$BIN/$name" ] || die "$name is not installed under $BIN"
  ( cd "$BIN" && sha256_record "$name" > "$name.sha256" ) || die "cannot record the checksum of $name"
}
tools() {
  [ "${TOOLS_READY:-0}" = 1 ] && return
  TOOLS_READY=1
  need_tool kind "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-${HOST_OS}-${HOST_ARCH}" "$KIND_SHA256"
  need_tool kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${HOST_OS}/${HOST_ARCH}/kubectl" "$KUBECTL_SHA256"
  for t in python3 git "$ENGINE"; do command -v "$t" >/dev/null || die "missing $t"; done
  command -v timeout >/dev/null || die "missing timeout (coreutils); every long command here is bounded with it"
  link_host_tools
  # The images get Linux gc and br for the host's architecture, so the engine
  # must build for that architecture too.
  if [ "$HOST_OS" != linux ]; then
    case "${DOCKER_DEFAULT_PLATFORM:-linux/$HOST_ARCH}" in
      "linux/$HOST_ARCH"|"linux/$HOST_ARCH/"*) ;;
      *) die "DOCKER_DEFAULT_PLATFORM=$DOCKER_DEFAULT_PLATFORM; unset it, the images are built for linux/$HOST_ARCH" ;;
    esac
  fi
  # gc on the host controller needs the pinned bd and dolt; install them with the
  # repo's own CI installers (checksum-pinned) so the run does not depend on
  # whatever happens to be on the caller's PATH. A bd or dolt already under
  # $BIN is reused only when the hash recorded at its install still verifies.
  local bd_version dolt_version
  read -r bd_version dolt_version < <(cd "$GASCITY_SRC" && . ./deps.env && printf '%s %s\n' "$BD_VERSION" "$DOLT_VERSION") \
    || die "cannot read the bd and dolt versions from $GASCITY_SRC/deps.env"
  pinned_tool bd install-bd-archive.sh "$bd_version"
  pinned_tool dolt install-dolt-archive.sh "$dolt_version"
  record_version kind "$(kind version 2>/dev/null | sed -n '1p' || true)"
  record_version kubectl "$(kubectl version --client 2>/dev/null | sed -n '1p' || true)"
  record_version engine "$ENGINE $("$ENGINE" --version 2>/dev/null | sed -n '1p' || true)"
  record_version node_image "$NODE_IMAGE"
}

# ---------------------------------------------------------------- preflight
# claim takes ownership of this invocation's resources. It is the last refusal:
# created.list naming anything means an earlier run's resources are still up, and
# those are not this invocation's to adopt or to tear down.
claim() {
  [ "$OWNED" = 1 ] && return
  if [ -s "$CREATED" ]; then die "$CREATED lists resources from an earlier run; run '$0 down' first"; fi
  OWNED=1
}

preflight() {
  mkdirs
  local id known
  known=$(python3 -c 'import json,sys; print(" ".join(e["id"] for e in json.load(open(sys.argv[1]))["entries"]))' "$INVENTORY") \
    || die "cannot read $INVENTORY"
  for id in $(printf '%s' "$HARNESS_WORKAROUNDS_OFF" | tr ',' ' '); do
    case " $known " in *" $id "*) ;; *) die "HARNESS_WORKAROUNDS_OFF names unknown workaround $id" ;; esac
  done
  case "$SMOKE_AGENT" in probe|claude) ;; *) die "SMOKE_AGENT must be probe or claude, got $SMOKE_AGENT" ;; esac
  case "$INJECT_FAILURE" in none|smoke|before-report) ;; *) die "INJECT_FAILURE must be none, smoke or before-report, got $INJECT_FAILURE" ;; esac
  if [ "$SMOKE_AGENT" = claude ]; then
    [ -f "${CLAUDE_CREDENTIALS_JSON:-}" ] || die "SMOKE_AGENT=claude needs CLAUDE_CREDENTIALS_JSON"
  fi
  claim
  reset_records
  tools
}

# ---------------------------------------------------------------- up
up() {
  mkdirs; tools
  local use_registry=0
  wa_on pullalways && use_registry=1
  # Refuse anything that existed before this run: the harness only ever deletes
  # what it created, so it must also never adopt what it did not.
  if bounded "$T_QUERY" kind get clusters 2>/dev/null | grep -xF "$HARNESS_NAME" >/dev/null; then
    die "cluster $HARNESS_NAME already exists; refusing to reuse a cluster this run does not own"
  fi
  if [ "$use_registry" = 1 ] && bounded "$T_QUERY" "$ENGINE" inspect "$REGISTRY_NAME" >/dev/null 2>&1; then
    die "registry $REGISTRY_NAME already exists; refusing to reuse a registry this run does not own"
  fi
  # WORKAROUND(pullalways, internal/runtime/k8s/pod.go:441): the agent container is
  # hard-coded PullAlways, so kind-loaded images never start. Serve images from a
  # local registry the nodes can pull from (kind's documented local-registry recipe).
  if [ "$use_registry" = 1 ]; then
    cat > "$RUN/kind.yaml" <<EOF
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".registry]
    config_path = "/etc/containerd/certs.d"
EOF
  else
    printf 'kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\n' > "$RUN/kind.yaml"
  fi
  made "cluster $HARNESS_NAME"
  bounded "$T_KIND_CREATE" kind create cluster --name "$HARNESS_NAME" --image "$NODE_IMAGE" --config "$RUN/kind.yaml" \
    --kubeconfig "$KUBECONFIG" --wait 5m >"$LOGS/kind-create.log" 2>&1 || { cat "$LOGS/kind-create.log" >&2; die "kind create"; }
  # Pulled, not built, and possibly in use by someone else: down leaves them.
  retain "$NODE_IMAGE"
  if [ "$use_registry" = 1 ]; then
    made "registry $REGISTRY_NAME"
    if [ "$ENGINE" = podman ]; then
      bounded "$T_PUSH" podman run -d --name "$REGISTRY_NAME" --network kind -p "127.0.0.1:${REGISTRY_PORT}:5000" "$REGISTRY_IMAGE" >/dev/null
    else
      bounded "$T_PUSH" docker run -d --name "$REGISTRY_NAME" -p "127.0.0.1:${REGISTRY_PORT}:5000" "$REGISTRY_IMAGE" >/dev/null
      bounded "$T_QUERY" docker network connect kind "$REGISTRY_NAME" 2>/dev/null || true
    fi
    retain "$REGISTRY_IMAGE"
    local node
    for node in $(bounded "$T_QUERY" kind get nodes --name "$HARNESS_NAME"); do
      bounded "$T_QUERY" "$ENGINE" exec "$node" sh -c "mkdir -p /etc/containerd/certs.d/${REG} && printf '[host.\"http://${REGISTRY_NAME}:5000\"]\n' > /etc/containerd/certs.d/${REG}/hosts.toml"
    done
  fi
  bounded "$T_QUERY" kubectl get nodes >/dev/null || die "cluster not reachable"
}

# ---------------------------------------------------------------- build
# Every image this run uses carries the run-unique tag $RUN_TAG, recorded in
# created.list the moment it exists. down removes those tags by name, never by an
# image ID inferred from a before/after listing (which also names images another
# process created meanwhile) and never forced.
IMAGES="gc-agent gc-controller gc-mcp-mail"
build() {
  mkdirs
  local brc=0
  if [ "$SKIP_BUILD" = 1 ]; then
    log "SKIP_BUILD=1: using local gc-agent/gc-controller/gc-mcp-mail images"
    tag_run_images $IMAGES
    return
  fi
  # Steps are chained with && on purpose: errexit is suspended inside a subshell
  # on the left of ||, so a failed base build would otherwise fall through.
  ( cd "$GASCITY_SRC" && . ./deps.env &&
    if [ "$HOST_OS" = linux ]; then
      bounded "$T_BUILD" env CGO_ENABLED=0 go build -o gc ./cmd/gc &&
      # WORKAROUND(br-in-context): Dockerfile.agent COPYs a br binary from the build
      # context; install the pinned one the way container-scan.yml does.
      { ! wa_on br-in-context || [ -x br ] || { BR_INSTALL_BIN_DIR="$BIN" bounded "$T_INSTALL" .github/scripts/install-br-archive.sh "$BR_VERSION" >/dev/null && cp -f "$BIN/br" br; }; } &&
      build_images
    else
      cross_build_images
    fi ) || brc=$?
  [ "$brc" = 0 ] || die "image build failed (rc=$brc); see $LOGS/build-*.log"
}

# cross_build_images builds the images on a non-Linux host (macOS). The images
# take gc and br from the build context, so for the build those are Linux
# binaries for the host's architecture (the engine's Linux VM runs it natively).
# The host's own gc is built first and set aside with any br in the checkout;
# both are moved back afterwards, also on failure, timeout or interrupt, and a
# set-aside pair an interrupted run left behind is moved back first. Runs in
# build's subshell, inside $GASCITY_SRC, so its traps end with that subshell.
cross_build_images() {
  local rc=0 stash="$HARNESS_STATE/host-bins" brdir="$BIN/br-$BR_VERSION-linux-$HOST_ARCH"
  [ ! -d "$stash" ] || restore_host_bins "$stash" || return 1
  log "cross-building linux/$HOST_ARCH gc and br for the images on a $HOST_OS/$HOST_ARCH host"
  bounded "$T_BUILD" env CGO_ENABLED=0 go build -o gc ./cmd/gc || return
  mkdir -p "$stash" || return 1
  if [ -e br ] || [ -L br ]; then mv -f br "$stash/br" || { restore_host_bins "$stash"; return 1; }; fi
  mv -f gc "$stash/gc" || { restore_host_bins "$stash"; return 1; }
  trap 'restore_host_bins "$stash"' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  bounded "$T_BUILD" env CGO_ENABLED=0 GOOS=linux GOARCH="$HOST_ARCH" go build -o gc ./cmd/gc &&
    { ! wa_on br-in-context || { stage_linux_br "$brdir" && cp -f "$brdir/br" br; }; } &&
    build_images || rc=$?
  trap - EXIT INT TERM
  restore_host_bins "$stash" || { [ "$rc" != 0 ] || rc=1; }
  return "$rc"
}
# restore_host_bins undoes cross_build_images' set-aside. A set-aside gc means
# the checkout may hold the Linux gc and br, which are removed first.
restore_host_bins() { # stash
  if [ -e "$1/gc" ]; then rm -f gc br && mv -f "$1/gc" gc || return 1; fi
  if [ -e "$1/br" ] || [ -L "$1/br" ]; then rm -f br && mv -f "$1/br" br || return 1; fi
  rmdir "$1"
}
# stage_linux_br installs the pinned Linux br under a directory named for its
# version and architecture, and reuses it only while its recorded hash verifies.
stage_linux_br() { # dir
  local d="$1"
  if [ -x "$d/br" ] && [ -s "$d/br.sha256" ] && sha256_matches "$d/br" "$(cut -d ' ' -f 1 "$d/br.sha256")"; then return 0; fi
  rm -rf "$d" && mkdir -p "$d" &&
    BR_INSTALL_BIN_DIR="$d" BR_INSTALL_OS=linux BR_INSTALL_ARCH="$HOST_ARCH" bounded "$T_INSTALL" .github/scripts/install-br-archive.sh "$BR_VERSION" >/dev/null &&
    ( cd "$d" && sha256_record br > br.sha256 )
}

# tag_run_images gives images that exist under their :latest names (built by make,
# or supplied with SKIP_BUILD=1) this run's tag, so the rest of the run and down
# work on tags that are the run's own. The :latest names stay: they may be the
# caller's, and are reported as retained.
tag_run_images() {
  local img
  for img in "$@"; do
    bounded "$T_QUERY" "$ENGINE" tag "${img}:latest" "${img}:$RUN_TAG" || die "no local ${img}:latest image to tag for this run"
    made "image ${img}:$RUN_TAG"
    retain "${img}:latest"
  done
}

# build_images builds the four contrib/k8s images with the selected engine.
build_images() {
  # WORKAROUND(docker-only-make): make docker-* require docker+buildx; build the
  # same images container-scan.yml builds with the selected engine instead, under
  # the run's tag (the Dockerfiles take their base through a build arg).
  if wa_on docker-only-make; then
    made "image gc-agent-base:$RUN_TAG"
    bounded "$T_BUILD" "$ENGINE" build -f contrib/k8s/Dockerfile.base --build-arg DOLT_VERSION="$DOLT_VERSION" -t "gc-agent-base:$RUN_TAG" . >"$LOGS/build-base.log" 2>&1 &&
    made "image gc-agent:$RUN_TAG" &&
    bounded "$T_BUILD" "$ENGINE" build -f contrib/k8s/Dockerfile.agent --build-arg BASE_IMAGE="gc-agent-base:$RUN_TAG" -t "gc-agent:$RUN_TAG" . >"$LOGS/build-agent.log" 2>&1 &&
    made "image gc-controller:$RUN_TAG" &&
    bounded "$T_BUILD" "$ENGINE" build -f contrib/k8s/Dockerfile.controller --build-arg BASE="gc-agent:$RUN_TAG" -t "gc-controller:$RUN_TAG" . >"$LOGS/build-controller.log" 2>&1 || return 1
  else
    bounded "$T_BUILD" make docker-base docker-agent docker-controller >"$LOGS/build-make.log" 2>&1 || return 1
    tag_run_images gc-agent-base gc-agent gc-controller || return 1
  fi
  made "image gc-mcp-mail:$RUN_TAG"
  bounded "$T_BUILD" "$ENGINE" build -f contrib/k8s/Dockerfile.mail -t "gc-mcp-mail:$RUN_TAG" . >"$LOGS/build-mail.log" 2>&1
}

push() {
  local img tlsflag=(); [ "$ENGINE" = podman ] && tlsflag=(--tls-verify=false)
  for img in $IMAGES; do
    if wa_on pullalways; then
      bounded "$T_QUERY" "$ENGINE" tag "${img}:$RUN_TAG" "$REG/${img}:$RUN_TAG"
      made "image $REG/${img}:$RUN_TAG"
      bounded "$T_PUSH" "$ENGINE" push ${tlsflag[@]+"${tlsflag[@]}"} "$REG/${img}:$RUN_TAG" >/dev/null
    else
      bounded "$T_PUSH" kind load docker-image "${img}:$RUN_TAG" --name "$HARNESS_NAME" >/dev/null
    fi
  done
}

# ---------------------------------------------------------------- deploy contrib/k8s
deploy() {
  # WORKAROUND(apply-order): `kubectl apply -f contrib/k8s/` applies files in
  # lexical order, namespaced objects before namespace.yaml; apply it first.
  if wa_on apply-order; then
    bounded "$T_APPLY" kubectl apply -f "$GASCITY_SRC/contrib/k8s/namespace.yaml" >/dev/null
  fi
  bounded "$T_APPLY" kubectl apply -f "$GASCITY_SRC/contrib/k8s/" >"$LOGS/apply.log" 2>&1 || { cat "$LOGS/apply.log" >&2; die "apply contrib/k8s"; }
  made "namespace $NAMESPACE"
  # WORKAROUND(mcp-mail-nonnumeric-user): Dockerfile.mail sets USER mcp-mail (name),
  # the Deployment sets runAsNonRoot without runAsUser -> CreateContainerConfigError.
  # Image comes from the harness registry (the manifest names gc-mcp-mail:latest).
  if wa_on mcp-mail-nonnumeric-user; then
    local mailimg="gc-mcp-mail:$RUN_TAG"; wa_quiet pullalways && mailimg="$REG/gc-mcp-mail:$RUN_TAG"
    bounded "$T_APPLY" kubectl -n "$NAMESPACE" patch deployment mcp-mail --type=json -p "[
      {\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/image\",\"value\":\"$mailimg\"},
      {\"op\":\"add\",\"path\":\"/spec/template/spec/securityContext/runAsUser\",\"value\":999},
      {\"op\":\"add\",\"path\":\"/spec/template/spec/securityContext/runAsGroup\",\"value\":999},
      {\"op\":\"add\",\"path\":\"/spec/template/spec/securityContext/fsGroup\",\"value\":999}]" >/dev/null
  fi
  bounded "$T_ROLLOUT" kubectl -n "$NAMESPACE" rollout status statefulset/dolt --timeout=240s >/dev/null
  bounded "$T_ROLLOUT" kubectl -n "$NAMESPACE" rollout status deployment/mcp-mail --timeout=240s >/dev/null
  if [ "$SMOKE_AGENT" = claude ]; then
    [ -f "${CLAUDE_CREDENTIALS_JSON:-}" ] || die "SMOKE_AGENT=claude needs CLAUDE_CREDENTIALS_JSON"
    # WORKAROUND(claude-secret-refresh-token, Makefile k8s-secret): the documented
    # secret targets copy the refresh token into the cluster; a pod that refreshes
    # it would rotate the operator's own login out from under them, so strip it.
    local creds
    if wa_on claude-secret-refresh-token; then
      creds=$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); d["claudeAiOauth"].pop("refreshToken", None); print(json.dumps({"claudeAiOauth": d["claudeAiOauth"]}))' "$CLAUDE_CREDENTIALS_JSON")
    else
      creds=$(cat "$CLAUDE_CREDENTIALS_JSON")
    fi
    printf '%s' "$creds" \
      | bounded "$T_APPLY" kubectl -n "$NAMESPACE" create secret generic claude-credentials --from-file=.credentials.json=/dev/stdin \
        --from-literal=.claude.json='{"hasCompletedOnboarding":true,"theme":"dark","bypassPermissionsModeAccepted":true}' >/dev/null
  fi
}

# ---------------------------------------------------------------- city (host controller, ledger in-cluster)
start_dolt_pf() {
  # WORKAROUND(split-brain): a host controller with a host-managed Dolt hands pods
  # dolt.gc.svc.cluster.local, a different ledger. Pin the city to the in-cluster
  # Dolt through a loopback port-forward; pods get the in-cluster alias for it.
  # The command line carries this run's kubeconfig path, which is how down finds
  # the process again without a PID record.
  kubectl --kubeconfig "$KUBECONFIG" -n "$NAMESPACE" port-forward svc/dolt "${DOLT_PF_PORT}:3307" --address 127.0.0.1 >"$LOGS/pf-dolt.log" 2>&1 &
  wait_for "$LOGS/pf-dolt.log" Forwarding 30 && return
  die "dolt port-forward did not come up"
}

# write_agents writes the probe agent (and, in claude mode, the coder agent).
# Arguments: database name and project id; both are empty when the pod env is
# left to gc (workaround switched off).
write_agents() {
  local db=$1 pid=$2
  mkdir -p "$CITY/agents/probe"
  cat > "$CITY/agents/probe/probe-agent.sh" <<'SH'
#!/bin/sh
# LLM-free probe: claim routed work with gc hook --claim, close it with bd, exit.
ts() { date -u +%H:%M:%S; }
echo "PROBE READY ${GC_SESSION_NAME:-?} $(ts)"
cd "${GC_DIR:-/workspace}" 2>/dev/null || cd /workspace
while :; do
  out=$(gc hook --claim --json 2>/dev/null | tr -d '\n')
  case "$out" in
    *'"action"'*'"work"'*)
      id=$(printf '%s' "$out" | sed -n 's/.*"bead_id"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
      if [ -n "$id" ]; then
        if bd close "$id" --reason "probe agent closed it" >/dev/null 2>&1; then
          echo "PROBE CLOSED $id $(ts)"; exit 0
        fi
        echo "PROBE CLOSE-FAILED $id $(ts)"
      fi ;;
  esac
  sleep 3
done
SH
  # WORKAROUND(env-leak, internal/processenv/provider.go:200): the controller's
  # HOME/GC_HOME/PATH/XDG_* are projected into pods; pin pod HOME and GC_HOME.
  # WORKAROUND(pod-init-no-database): pods get GC_DOLT_HOST/PORT but no database,
  # so in-pod `gc init --from` refuses the external target; pass it explicitly.
  local -a kv=()
  if wa_on env-leak; then kv+=('HOME = "/home/gcagent"' 'GC_HOME = "/home/gcagent/.gc"'); fi
  if wa_on pod-init-no-database; then kv+=("GC_DOLT_DATABASE = \"$db\"" "GC_BEADS_PROJECT_ID = \"$pid\""); fi
  kv+=('BD_DISABLE_METRICS = "1"')
  local podenv="env = { $(IFS=,; printf '%s' "${kv[*]}" | sed 's/,/, /g') }"
  cat > "$CITY/agents/probe/agent.toml" <<EOF
start_command = "sh {{.ConfigDir}}/agents/probe/probe-agent.sh"
prompt_mode = "none"
process_names = ["sh"]
min_active_sessions = 0
max_active_sessions = 2
$podenv
EOF
  if [ "$SMOKE_AGENT" = claude ]; then
    cp -rf "$GASCITY_SRC/contrib/k8s/agents/coder" "$CITY/agents/"
    printf '\n%s\n' "$podenv" >> "$CITY/agents/coder/agent.toml"
  fi
  # A suspended-agent run keeps every other agent of the city from starting.
  if [ -n "${HARNESS_SUSPEND_AGENTS:-}" ]; then
    local a
    for a in $(printf '%s' "$HARNESS_SUSPEND_AGENTS" | tr ',' ' '); do
      [ -d "$CITY/agents/$a" ] && printf '\nsuspended = true\n' >> "$CITY/agents/$a/agent.toml"
    done
  fi
}

city() {
  mkdirs
  local name db; name=$(basename "$CITY"); db="bd_${name}"
  local -a init_args=(--template minimal --default-provider claude)
  local -a dolt_args=()
  if wa_on split-brain; then
    start_dolt_pf
    dolt_args=(--dolt-host 127.0.0.1 --dolt-port "$DOLT_PF_PORT" --dolt-database "$db" --dolt-user root)
  fi
  GCX_CAP=$T_QUERY gcx dolt config --global --add user.name gc-k8s-harness >/dev/null 2>&1 || true
  GCX_CAP=$T_QUERY gcx dolt config --global --add user.email gc-k8s-harness@example.com >/dev/null 2>&1 || true
  # WORKAROUND(example-city, contrib/k8s/example-city.toml): `gc init --file` copies
  # only city.toml (not the pack.toml and agents/ the example's root pack needs) and
  # cannot be combined with --dolt-*; init minimal and add the [session] it documents.
  # WORKAROUND(split-remote-stage, cmd/gc/cmd_init.go): with bd >= 1.3.2 a new city is
  # split (sessions, mail, orders, workflows in SQLite under .gc/store). gc init only
  # falls back to single-store when the session runtime is remote AT INIT, and
  # [session] is added below, so force it: a split city's pods are remote stages
  # whose `gc hook` is refused "until worker-site transport (CN-2) exists".
  # WORKAROUND(host-provider-readiness, cmd/gc init provider readiness): gc init's
  # readiness gate demands Claude Code on the HOST for a city whose sessions run in pods.
  if wa_on example-city; then
    :
  else
    init_args=(--file "$GASCITY_SRC/contrib/k8s/example-city.toml")
    dolt_args=()
  fi
  if wa_on split-remote-stage; then init_args+=(--storage single); fi
  if wa_on host-provider-readiness; then init_args+=(--skip-provider-readiness); fi
  GCX_CAP=$T_GC gcx gc init "${init_args[@]}" ${dolt_args[@]+"${dolt_args[@]}"} --no-start "$CITY" >"$LOGS/city-init.log" 2>&1 \
    || { cat "$LOGS/city-init.log" >&2; die "gc init"; }
  made "city $CITY"
  printf '\n[session]\nprovider = "k8s"\n[session.k8s]\nnamespace = "%s"\n' "$NAMESPACE" >> "$CITY/city.toml"
  wa_on session-k8s-env || true
  sed_inplace "s/^port = 9443$/port = ${API_PORT}/" "$CITY/city.toml"
  local pid=""
  # WORKAROUND(identity-mismatch, ga-61pa5gih.11): on an empty server, the first start
  # creates the schema with a random project id that disagrees with the id gc derived
  # from bd_<name>. Let a dry-run create it, then align identity.toml with the stamp.
  if wa_on identity-mismatch; then
    GCX_CAP=$T_GC gcx gc start --dry-run "$CITY" >"$LOGS/city-dryrun.log" 2>&1 || true
    pid=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("project_id",""))' "$CITY/.beads/metadata.json" 2>/dev/null || true)
    [ -n "$pid" ] || die "no project_id in $CITY/.beads/metadata.json (see $LOGS/city-dryrun.log)"
    sed_inplace "s/^id = \".*\"/id = \"$pid\"/" "$CITY/.beads/identity.toml"
  fi
  write_agents "$db" "$pid"
  made "controller $CITY"
  ( cd "$CITY" && GCX_CAP=0 gcx gc start --foreground "$CITY" >"$LOGS/controller.log" 2>&1 ) &
  wait_for "$LOGS/controller.log" 'City started' 120 && return
  tail -40 "$LOGS/controller.log" >&2; die "controller did not start"
}

# ---------------------------------------------------------------- smoke
# host_status prints the status of bead $1 as the host's own gc sees it, or
# "unverified" when the lookup fails or answers for a different bead.
host_status() {
  local out
  out=$(cd "$CITY" && GCX_CAP=$T_QUERY gcx gc bd show "$1" --json 2>/dev/null) || { echo unverified; return; }
  printf '%s' "$out" | python3 -c '
import json, sys
want = sys.argv[1]
try:
    data = json.load(sys.stdin)
except ValueError:
    print("unverified"); sys.exit(0)
rows = data if isinstance(data, list) else [data]
for row in rows:
    if isinstance(row, dict) and row.get("id") == want:
        print(row.get("status") or "unverified"); sys.exit(0)
print("unverified")' "$1"
}

smoke() {
  [ "$INJECT_FAILURE" = smoke ] && die "injected failure: smoke"
  local target=probe; [ "$SMOKE_AGENT" = claude ] && target=coder
  local out id t0=$SECONDS st left limit
  limit=$(cap_for "$SMOKE_TIMEOUT")
  out=$(cd "$CITY" && GCX_CAP=$T_GC gcx gc sling "$target" "k8s harness smoke: claim this bead with gc hook and close it.") || die "gc sling failed: $out"
  id=$(printf '%s\n' "$out" | sed -n 's/^Created \([^ ]*\) .*/\1/p' | sed -n '1p')
  [ -n "$id" ] || die "sling printed no bead id: $out"
  printf 'bead_id=%s\nclosed=false\nverified_by=\n' "$id" > "$RUN/smoke.env"
  log "slung $id -> $target; waiting up to ${limit}s for the host to see it closed"
  while :; do
    st=$(host_status "$id")
    if [ "$st" = closed ]; then
      printf 'bead_id=%s\nclosed=true\nseconds_to_close=%s\nverified_by=host-gc-bd-show\n' "$id" $(( SECONDS - t0 )) > "$RUN/smoke.env"
      log "PASS: $id closed after $(( SECONDS - t0 ))s (verified on the host)"
      return 0
    fi
    left=$(( limit - (SECONDS - t0) ))
    [ "$left" -gt 0 ] || break
    nap $(( left < 5 ? left : 5 ))
  done
  die "$id not verified closed within ${limit}s (last host status: $st)"
}

status() { bounded "$T_QUERY" kubectl -n "$NAMESPACE" get pods -o wide 2>&1; cat "$CREATED" 2>/dev/null; }

# ---------------------------------------------------------------- diagnostics
# collect_diagnostics publishes sanitized controller/pod evidence into
# $HARNESS_REPORT_DIR/diagnostics. The kubeconfig and the pod specs (which carry
# env values) are never copied. Every cluster query is bounded, so a hung API
# server costs the diagnostics budget, not the teardown that follows.
collect_diagnostics() {
  local d="$HARNESS_REPORT_DIR/diagnostics" f pod
  mkdir -p "$d"
  for f in "$LOGS"/*.log; do
    [ -f "$f" ] && redact < "$f" > "$d/$(basename "$f")"
  done
  if [ -s "$KUBECONFIG" ] && was_made "cluster $HARNESS_NAME"; then
    bounded "$T_QUERY" kubectl -n "$NAMESPACE" get pods -o wide 2>&1 | redact > "$d/pods.txt" || true
    bounded "$T_QUERY" kubectl -n "$NAMESPACE" get events --sort-by=.lastTimestamp 2>&1 | redact > "$d/events.txt" || true
    for pod in $(bounded "$T_QUERY" kubectl -n "$NAMESPACE" get pods -o name 2>/dev/null); do
      bounded "$T_QUERY" kubectl -n "$NAMESPACE" logs "$pod" --all-containers --tail=300 2>&1 | redact > "$d/pod-$(basename "$pod").log" || true
    done
  fi
}

# ---------------------------------------------------------------- down (only what this run made)
scoped_pids() { command -v pgrep >/dev/null 2>&1 && pgrep -f -- "$1" 2>/dev/null || true; }

# remove_image removes one image this run tagged, by that tag, without force.
# A tag that is already gone is fine; a removal that fails is a leftover, and so
# is a lookup that did not answer: only a lookup that succeeds and lists nothing
# says the tag is gone (`images -q` exits 0 with no output for an absent tag on
# both engines, where `image inspect` fails the same way for absent and unknown).
remove_image() {
  local ref=$1 found
  found=$(bounded "$T_QUERY" "$ENGINE" images -q "$ref" 2>/dev/null) || { log "$ENGINE images -q $ref did not answer"; return 1; }
  [ -n "$found" ] || return 0
  bounded "$T_CLEAN" "$ENGINE" rmi "$ref" >/dev/null 2>&1 && return 0
  log "$ENGINE rmi $ref failed"
  return 1
}

down() {
  set +e
  local failed=0 p ref
  mkdir -p "$RUN"; : > "$RUN/cleanup.leftovers"
  if was_made "controller $CITY"; then
    GCX_CAP=$T_CLEAN gcx gc stop "$CITY" >"$LOGS/stop.log" 2>&1 || log "gc stop reported failure (see $LOGS/stop.log)"
  fi
  # Processes are found in the process table by this run's unique paths: the
  # controller's command line ends in the city path, the port-forward's carries
  # the kubeconfig path. Nothing is recorded in a PID file.
  for p in $(scoped_pids "start --foreground ${CITY}\$") $(scoped_pids "--kubeconfig ${KUBECONFIG} .*port-forward"); do
    log "terminating leftover process $p of this run"; kill "$p" 2>/dev/null
  done
  nap 1
  for p in $(scoped_pids "start --foreground ${CITY}\$") $(scoped_pids "--kubeconfig ${KUBECONFIG} .*port-forward"); do
    kill -9 "$p" 2>/dev/null
  done
  if was_made "cluster $HARNESS_NAME"; then
    bounded "$T_CLEAN" kind delete cluster --name "$HARNESS_NAME" >"$LOGS/kind-delete.log" 2>&1 || { failed=1; echo "cluster $HARNESS_NAME" >> "$RUN/cleanup.leftovers"; log "kind delete cluster $HARNESS_NAME failed"; }
  fi
  if was_made "registry $REGISTRY_NAME"; then
    bounded "$T_CLEAN" "$ENGINE" rm -f -v "$REGISTRY_NAME" >/dev/null 2>&1 || { failed=1; echo "registry $REGISTRY_NAME" >> "$RUN/cleanup.leftovers"; log "$ENGINE rm $REGISTRY_NAME failed"; }
  fi
  # Images last-made first: a registry tag before the local tag it was made from,
  # the agent images before the base they were built on.
  while read -r ref; do
    if [ "${KEEP_IMAGES:-0}" = 1 ]; then retain "$ref"; continue; fi
    remove_image "$ref" || { failed=1; echo "image $ref" >> "$RUN/cleanup.leftovers"; }
  done < <(grep '^image ' "$CREATED" 2>/dev/null | cut -d' ' -f2- | awk '{ l[NR] = $0 } END { for (i = NR; i > 0; i--) print l[i] }')
  was_made "city $CITY" && rm -rf "$CITY" "$GCHOME" "$GCUSERHOME"
  # Verify, do not assume: nothing owned may remain.
  if was_made "cluster $HARNESS_NAME" && bounded "$T_QUERY" kind get clusters 2>/dev/null | grep -xF "$HARNESS_NAME" >/dev/null; then
    failed=1; grep -qxF "cluster $HARNESS_NAME" "$RUN/cleanup.leftovers" || echo "cluster $HARNESS_NAME" >> "$RUN/cleanup.leftovers"
  fi
  if [ -n "$(scoped_pids "start --foreground ${CITY}\$")" ]; then
    failed=1; echo "process: controller of $CITY" >> "$RUN/cleanup.leftovers"
  fi
  if [ "$failed" = 0 ]; then
    : > "$CREATED"; rm -f "$KUBECONFIG"; echo "result=pass" > "$RUN/cleanup.env"
  else
    echo "result=fail" > "$RUN/cleanup.env"
  fi
  set -e
  return "$failed"
}

# ---------------------------------------------------------------- report
# write_report publishes report.json from the records under $1 (default $RUN).
write_report() {
  local state="${1:-$RUN}" out="$HARNESS_REPORT_DIR/report.json" rc=0
  mkdir -p "$HARNESS_REPORT_DIR"
  HARNESS_ENGINE="$ENGINE" HARNESS_MODE="$SMOKE_AGENT" HARNESS_RUN_ID="$RUN_ID" \
    HARNESS_INJECT_FAILURE="$INJECT_FAILURE" \
    python3 "$KIND_DIR/report.py" --state "$state" "$INVENTORY" "$SELF" > "$out.tmp" 2>"$LOGS/report.err" || rc=$?
  if [ "$rc" = 0 ]; then
    mv -f "$out.tmp" "$out"
  else
    rm -f "$out.tmp"
    log "report.py failed: $(cat "$LOGS/report.err")"
    printf '{"schema":"gascity.k8s-kind-smoke.report/v1","outcome":"incomplete","failed_stage":"report","mode":"%s","engine":"%s","injected_failure":"%s"}\n' \
      "$SMOKE_AGENT" "$ENGINE" "$INJECT_FAILURE" > "$out"
  fi
  return "$rc"
}

# refused_report reports an invocation that was refused before it owned
# anything. It reads and writes records of its own (under $HARNESS_STATE/refused),
# so the earlier run whose resources caused the refusal keeps its records.
refused_report() {
  local d="$HARNESS_STATE/refused" stage="${FAILED_STAGE:-preflight}"
  rm -rf "$d"; mkdir -p "$d" || return 1
  : > "$d/evidence.tsv"; : > "$d/versions.tsv"
  printf '%s\tfail\t0\n' "$stage" > "$d/stages.tsv"
  printf 'outcome=fail\nfailed_stage=%s\n' "$stage" > "$d/outcome.env"
  printf 'result=skipped\n' > "$d/cleanup.env"
  write_report "$d"
}

# finish runs on every exit, including TERM/INT (which exit 143/130 through the
# signal traps). An invocation that was refused before it owned anything tears
# nothing down. Otherwise, for `all`, it publishes diagnostics, tears down what
# this run made, and writes the report, whatever happened before; each of those
# runs inside the teardown budget, so a hung tool cannot take the report with it.
finish() {
  local rc=$?
  trap - EXIT TERM INT
  set +e
  if [ -n "$CURRENT" ]; then FAILED_STAGE="$CURRENT"; [ "$OWNED" = 1 ] && stage_done "$CURRENT" fail 0; fi
  if [ "$OWNED" != 1 ]; then
    [ "$CMD" = all ] && refused_report
    exit "$rc"
  fi
  local share=$(( HARNESS_TEARDOWN_BUDGET / 3 ))
  [ "$share" -ge 1 ] || share=1
  case "$CMD" in
    all|report) ;;
    down) exit "$rc" ;;
    *) if [ "$rc" != 0 ] && [ "${KEEP:-0}" != 1 ]; then open_window "$HARNESS_TEARDOWN_BUDGET"; down || true; fi; exit "$rc" ;;
  esac
  [ "$CMD" = all ] || { write_report; exit "$rc"; }
  local outcome=pass
  if [ "$rc" != 0 ]; then
    outcome=fail
    case "$rc" in 130|143) outcome=incomplete ;; esac
  fi
  open_window "$share"
  collect_diagnostics
  if [ "${KEEP:-0}" = 1 ]; then
    log "KEEP=1: leaving the cluster and city up"
    printf 'result=skipped\n' > "$RUN/cleanup.env"
  else
    open_window $(( HARNESS_TEARDOWN_BUDGET - share ))
    if ! down; then
      [ "$rc" = 0 ] && rc=1
      [ "$outcome" = pass ] && outcome=fail
    fi
  fi
  printf 'outcome=%s\nfailed_stage=%s\n' "$outcome" "$FAILED_STAGE" > "$RUN/outcome.env"
  if [ "$INJECT_FAILURE" = before-report ]; then
    printf 'outcome=incomplete\nfailed_stage=before-report\n' > "$RUN/outcome.env"
    log "injected failure: exiting before the report is written"
    exit 70
  fi
  write_report || { [ "$rc" = 0 ] && rc=1; }
  exit "$rc"
}

run_all() {
  mkdirs
  trap finish EXIT
  trap 'exit 143' TERM
  trap 'exit 130' INT
  stage preflight; stage up; stage build; stage push; stage deploy; stage city; stage smoke
}

# A stage subcommand continues the run recorded in the state dir. `up` starts
# one, so it refuses, owning nothing, while created.list still names an earlier
# run's resources.
case "$CMD" in
  all) run_all ;;
  up|build|push|deploy|city|smoke)
    mkdirs; : >> "$RUN/stages.tsv"; : >> "$RUN/evidence.tsv"; : >> "$RUN/versions.tsv"
    trap finish EXIT; trap 'exit 143' TERM; trap 'exit 130' INT
    if [ "$CMD" = up ]; then claim; else OWNED=1; fi
    stage "$CMD" ;;
  down) mkdirs; OWNED=1; trap finish EXIT; down ;;
  report) mkdirs; OWNED=1; trap finish EXIT; : ;;
  status) status ;;
  *) echo "usage: $0 all|up|build|push|deploy|city|smoke|down|status|report" >&2; exit 2 ;;
esac
