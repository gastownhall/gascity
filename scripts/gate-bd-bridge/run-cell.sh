#!/usr/bin/env bash
# run-cell.sh: one cell of the gc v1.5.2 bd-bridge RC gate.
#
# Usage (CI; see .github/workflows/bd-bridge-gate.yml):
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh drill    <cell> <bd-version> <dolt-version> <topology>
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh upgrade  <cell>
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh store-ahead <cell>
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh upgrade-managed <cell>
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh guard    <cell> <old|fake>
#
#   topology: proxied (the default `gc init`), direct (bd-owned server mode,
#             --beads-transport direct), embedded (a bd embedded workspace gc
#             adopts), split (proxied work store + sqlite-beads infra classes)
#
# Results: $GATE_OUT/{cell.json,steps.jsonl,logs/}. Exit 1 when a required
# step failed.
set -euo pipefail

mode="${1:?mode}"
export GATE_CELL="${2:?cell}"
# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

GC_HOTFIX="${GC_HOTFIX_BIN:?GC_HOTFIX_BIN must name the gc build under test}"
CITY="$GATE_ROOT/w-$GATE_CELL/city"
RIG="$GATE_ROOT/w-$GATE_CELL/gaterig"
RIG_NAME=gaterig
MANIFEST="$GATE_OUT/manifest.json"
# The work loop's claimant: the claimed item's assignee and the actor that
# closes it. The manifest records it for bead_state.py.
GATE_WORKER=gate-worker

export GATE_CITY="$CITY"

# gcity ARGS...: gc run from inside the city, as an executable so run_step's
# timeout can wrap it.
install_gcity() {
  # shellcheck disable=SC2016 # expanded by the wrapper at run time
  printf '#!/bin/sh\ncd "$GATE_CITY" && exec gc "$@"\n' >"$GATE_ROOT/active/bin/gcity"
  chmod 0755 "$GATE_ROOT/active/bin/gcity"
}

# last_json_field LOG KEY: KEY of the last JSON object line in LOG.
last_json_field() {
  python3 - "$1" "$2" <<'PY'
import json, sys
text = open(sys.argv[1], errors="replace").read()
dec, val, key = json.JSONDecoder(), "", sys.argv[2]
pos = 0
while True:
    # JSON documents (compact or pretty-printed) start at the head of a line.
    i = text.find("\n{", pos)
    if i < 0:
        break
    try:
        doc, end = dec.raw_decode(text, i + 1)
    except ValueError:
        pos = i + 1
        continue
    pos = end
    if isinstance(doc, dict):
        v = doc.get(key)
        if v is None and isinstance(doc.get("data"), dict):
            v = doc["data"].get(key)
        if v is not None:
            val = str(v)
print(val)
PY
}

dolt_mode_is() { # SCOPE WANT
  python3 - "$1/.beads/metadata.json" "$2" <<'PY'
import json, sys
try:
    mode = json.load(open(sys.argv[1])).get("dolt_mode", "")
except (OSError, ValueError):
    mode = "<unreadable>"
print(f"dolt_mode={mode!r}")
sys.exit(0 if mode == sys.argv[2] else 1)
PY
}

GATE_GUIDANCE="$GATE_LIB_DIR/migration_guidance.py"

# GATE_MIGRATE_FORCE_SCOPES: comma-separated scope labels ("city",
# "rig <name>") whose database syncs with a Dolt remote. A label holds a
# space, so it is split on commas, once, and migrate_cmd_for and the guidance
# rows read the same list.
IFS=, read -ra GATE_FORCE_LABELS <<<"${GATE_MIGRATE_FORCE_SCOPES:-}"

# migrate_cmd_for KIND NAME ROOT: WI-4's per-mode command for one scope
# (migration_guidance.py command). A scope whose label is in
# GATE_FORCE_LABELS gets --force (on ONE clone only); the gate's own scopes
# have no remote.
migrate_cmd_for() {
  local kind="$1" name="$2" root="$3" label=city force=() l
  [[ "$kind" == rig ]] && label="rig $name"
  for l in "${GATE_FORCE_LABELS[@]}"; do
    if [[ "$l" == "$label" ]]; then force=(--force); fi
  done
  python3 "$GATE_GUIDANCE" command --kind "$kind" --name "$name" --root "$root" --city "$CITY" "${force[@]}"
}

# guidance_rows NAME START_LOG: gc's guidance has one row per scope, each with
# that scope's exact command (migration_guidance.py rows).
guidance_rows() {
  local label force_args=()
  for label in "${GATE_FORCE_LABELS[@]}"; do force_args+=(--force "$label"); done
  judge_step "$1" required python3 "$GATE_GUIDANCE" rows --log "$2" --city "$CITY" \
    --scope "city:$CITY" --scope "rig:$RIG_NAME:$RIG" "${force_args[@]}"
}

# dolt_stop NAME CMD: run a `cd <store> && bd dolt stop` command. bd answering
# "dolt server is not running" (bd 1.4.0-rc.4 exits 1 there) means the server
# is already stopped, which gc's guidance says is fine.
dolt_stop() {
  local name="$1" cmd="$2"
  run_step "$name" bash -c "$cmd"
  if [[ "$STEP_RC" -eq 0 ]] || grep -q 'dolt server is not running' "$STEP_LOG"; then
    record "$name" pass required "$cmd" "$STEP_LOG"
  else
    record "$name" fail required "$cmd: exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  fi
}

# follow_step1 SUFFIX START_LOG: run step 1 of gc's own guidance, as printed:
# `gc stop <city>`, `gc supervisor stop`, then `cd <store> && bd dolt stop` for
# each store bd serves itself (direct).
follow_step1() {
  local sfx="$1" start_log="$2" cmd i=0 cmds=()
  mapfile -t cmds < <(python3 "$GATE_GUIDANCE" step1 --log "$start_log" || true)
  check "guidance-step1-stops-city-and-supervisor-$sfx" required \
    "step 1 is: $(printf '%s; ' "${cmds[@]}")" \
    bash -c "printf '%s\n' \"\$@\" | grep -q '^gc stop ' && printf '%s\n' \"\$@\" | grep -qx 'gc supervisor stop'" _ "${cmds[@]}"
  for cmd in "${cmds[@]}"; do
    i=$((i + 1))
    if [[ "$cmd" == *"bd dolt stop" ]]; then
      dolt_stop "guidance-step1-$sfx-$i" "$cmd"
      continue
    fi
    run_step "guidance-step1-$sfx-$i" bash -c "$cmd"
    if [[ "$STEP_RC" -eq 0 ]]; then
      record "guidance-step1-$sfx-$i" pass required "$cmd" "$STEP_LOG"
    else
      # gc stop / gc supervisor stop on what is already stopped: recorded.
      record "guidance-step1-$sfx-$i" info observe "$cmd: exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
    fi
  done
}

# follow_step2 SUFFIX START_LOG: take the cold copies step 2 of gc's guidance
# prints, into the gate's own backup dir. Every copy must succeed, and the
# copies must cover every store (migration_guidance.py backup-covers): each
# scope's own data dir, or the city's for a rig that step 2 says is inside
# the city copy and whose database really lives there. The gate's own tar
# backup holds every store either way, so it cannot stand in for this check.
follow_step2() {
  local sfx="$1" start_log="$2" src name
  local backup_dir="$GATE_ROOT/gc-backup-$GATE_CELL-$sfx"
  mkdir -p "$backup_dir"
  while IFS=$'\t' read -r src name; do
    [[ -n "$src" ]] || continue
    expect_ok "guidance-backup-$sfx-$name" required cp -a "$src" "$backup_dir/$name"
  done < <(python3 "$GATE_GUIDANCE" backup --log "$start_log" || true)
  judge_step "guidance-step2-copies-every-store-$sfx" required python3 "$GATE_GUIDANCE" backup-covers \
    --log "$start_log" --scope "city:$CITY" --scope "rig:$RIG_NAME:$RIG"
}

# copy_stores DIR: a cold copy of each store's Dolt data dir into DIR, the
# store backup the release notes define. The city must be stopped.
copy_stores() {
  mkdir -p "$1"
  expect_ok "copy-store-city" required cp -a "$CITY/.beads/dolt" "$1/city-dolt"
  expect_ok "copy-store-rig-$RIG_NAME" required cp -a "$RIG/.beads/dolt" "$1/rig-$RIG_NAME-dolt"
}

# restore_stores DIR: put each store's Dolt data dir back from copy_stores' DIR.
restore_stores() {
  expect_ok "restore-store-city" required \
    bash -c "rm -rf '$CITY/.beads/dolt' && cp -a '$1/city-dolt' '$CITY/.beads/dolt'"
  expect_ok "restore-store-rig-$RIG_NAME" required \
    bash -c "rm -rf '$RIG/.beads/dolt' && cp -a '$1/rig-$RIG_NAME-dolt' '$RIG/.beads/dolt'"
}

log_contains() { [[ -n "$2" ]] && grep -Fq -- "$2" "$1"; }

# bead_state NAME KIND ARGS...: the beads in the last step's bd JSON are in the
# state ARGS want, read field by field (bead_state.py), never grepped.
bead_state() {
  local name="$1" kind="$2" log="$STEP_LOG"
  shift 2
  judge_step "$name" "$kind" python3 "$GATE_LIB_DIR/bead_state.py" --log "$log" "$@"
}

stop_city() {
  gc_stop_all "$CITY"
  local leaked
  leaked="$(pgrep -af -- "$GATE_ROOT/w-$GATE_CELL" | grep -Ev 'pgrep|run-cell' || true)"
  if [[ -n "$leaked" ]]; then
    record "stop-leaves-no-process-$1" fail observe "processes outlived gc stop: $(echo "$leaked" | head -5 | tr '\n' ' ')"
    pkill -f -- "$GATE_ROOT/w-$GATE_CELL" 2>/dev/null || true
  fi
}

# ---------------------------------------------------------------------------

init_city() { # TOPOLOGY KIND
  local topo="$1" kind="$2"
  mkdir -p "$(dirname "$CITY")"
  make_git_rig "$RIG"
  local args=(init --skip-provider-readiness --no-start --provider claude)
  case "$topo" in
    proxied | split) ;;
    direct) args+=(--beads-transport direct --beads-target local) ;;
    embedded)
      mkdir -p "$CITY"
      expect_ok "bd-init-embedded-workspace" "$kind" \
        bash -c "cd '$CITY' && git init -q && bd init --prefix gt --quiet --skip-hooks --skip-agents --non-interactive --role maintainer"
      ;;
    *)
      echo "unknown topology $topo" >&2
      exit 2
      ;;
  esac
  expect_ok "gc-init-$topo" "$kind" gc "${args[@]}" "$CITY"
  case "$topo" in
    proxied | split) check "city-is-proxied-server" "$kind" "$(dolt_mode_is "$CITY" proxied-server || true)" dolt_mode_is "$CITY" proxied-server ;;
    direct) check "city-is-server-mode" "$kind" "$(dolt_mode_is "$CITY" server || true)" dolt_mode_is "$CITY" server ;;
    # gc canonicalizes a managed scope to dolt_mode=server (see the
    # bd-split-store notice), so the adopted mode is recorded, not judged;
    # a-drill-embedded is the bd 1.3.4 control for it.
    embedded) observe "city-dolt-mode-after-adopt" dolt_mode_is "$CITY" embedded ;;
  esac
  if [[ "$topo" == split ]]; then
    cat >>"$CITY/city.toml" <<'EOF'

[storage.classes]
work = "work"
graph = "infra"
sessions = "infra"
messaging = "infra"
orders = "infra"
nudges = "infra"

[storage.bindings.infra]
provider = "sqlite-beads"
path = ".gc/store"
EOF
    record "author-split-storage" pass "$kind" "city.toml gains the runbook split (work on bd, five classes on sqlite-beads)"
  fi
  expect_ok "gc-rig-add" "$kind" gcity rig add "$RIG"
}

# work_loop SUFFIX KIND: the agent loop without a model. Leaves ids in
# BEAD_OPEN / BEAD_CLAIMED / BEAD_CLOSED / BEAD_RIG and the mail subject in
# MAIL_SUBJECT.
work_loop() {
  local sfx="$1" kind="$2"
  expect_ok "bd-create-open-$sfx" "$kind" gcity bd create "gate open $sfx" --json
  BEAD_OPEN="$(last_json_field "$STEP_LOG" id)"
  expect_ok "bd-create-claim-$sfx" "$kind" gcity bd create "gate claimed $sfx" --json
  BEAD_CLAIMED="$(last_json_field "$STEP_LOG" id)"
  expect_ok "bd-create-close-$sfx" "$kind" gcity bd create "gate closed $sfx" --json
  BEAD_CLOSED="$(last_json_field "$STEP_LOG" id)"
  expect_ok "bd-rig-create-$sfx" "$kind" gcity bd --rig "$RIG_NAME" create "gate rig $sfx" --json
  BEAD_RIG="$(last_json_field "$STEP_LOG" id)"
  check "bead-ids-returned-$sfx" "$kind" "open=$BEAD_OPEN claimed=$BEAD_CLAIMED closed=$BEAD_CLOSED rig=$BEAD_RIG" \
    test -n "$BEAD_OPEN" -a -n "$BEAD_CLAIMED" -a -n "$BEAD_CLOSED" -a -n "$BEAD_RIG"

  expect_ok "bd-claim-$sfx" "$kind" gcity bd update "$BEAD_CLAIMED" --assignee="$GATE_WORKER" --status=in_progress --json
  expect_ok "bd-close-$sfx" "$kind" gcity bd close "$BEAD_CLOSED" --json
  expect_ok "bd-show-claimed-$sfx" "$kind" gcity bd show "$BEAD_CLAIMED" --json
  bead_state "claim-persisted-$sfx" "$kind" --want "$BEAD_CLAIMED=in_progress:$GATE_WORKER"
  if [[ "${TOPOLOGY:-}" == split ]]; then
    # gc bd refuses `ready` on a split city by design (relocated classes).
    observe "bd-ready-$sfx" gcity bd ready --json
  else
    expect_ok "bd-ready-$sfx" "$kind" gcity bd ready --json
  fi
  expect_ok "bd-list-all-$sfx" "$kind" gcity bd list --all --json
  bead_state "list-sees-every-city-bead-$sfx" "$kind" --want "$BEAD_OPEN=open" \
    --want "$BEAD_CLAIMED=in_progress:$GATE_WORKER" --want "$BEAD_CLOSED=closed"

  MAIL_SUBJECT="gate-mail-$GATE_CELL-$sfx"
  expect_ok "mail-send-$sfx" "$kind" gcity mail send --to human -s "$MAIL_SUBJECT" -m "bridge gate body $sfx"
  expect_ok "mail-inbox-$sfx" "$kind" gcity mail inbox --json
  check "mail-delivered-$sfx" "$kind" "inbox holds $MAIL_SUBJECT" log_contains "$STEP_LOG" "$MAIL_SUBJECT"
}

write_manifest() {
  python3 - "$MANIFEST" "$BEAD_OPEN" "$BEAD_CLAIMED" "$BEAD_CLOSED" "$BEAD_RIG" "$MAIL_SUBJECT" "$GATE_WORKER" <<'PY'
import json, sys
p, o, c, x, r, m, w = sys.argv[1:]
json.dump({"open": o, "claimed": c, "closed": x, "rig": r, "mail_subject": m, "worker": w},
          open(p, "w"), indent=2)
PY
}

# verify_manifest SUFFIX KIND: right after a restart, every item from the
# manifest reads back in the state the work loop left (verify_manifest_readonly
# plus single-bead reads), and the store still takes writes.
verify_manifest() {
  local sfx="$1" kind="$2" c x
  c="$(manifest_get claimed)" x="$(manifest_get closed)"
  verify_manifest_readonly "$sfx" "$kind"
  expect_ok "read-claimed-$sfx" "$kind" gcity bd show "$c" --json
  bead_state "claimed-state-intact-$sfx" "$kind" --want "$c=in_progress:$GATE_WORKER"
  expect_ok "read-closed-$sfx" "$kind" gcity bd show "$x" --json
  bead_state "closed-state-intact-$sfx" "$kind" --want "$x=closed"
  # Writes after the fact: the claimant closes the claimed item; fresh items.
  expect_ok "write-close-claimed-$sfx" "$kind" env BEADS_ACTOR="$GATE_WORKER" gcity bd close "$c" --json
  expect_ok "write-create-$sfx" "$kind" gcity bd create "gate post-$sfx" --json
  expect_ok "write-rig-create-$sfx" "$kind" gcity bd --rig "$RIG_NAME" create "gate rig post-$sfx" --json
}

# observe_readers SUFFIX KIND: the gc surfaces that read the stores in-process
# or through bd (status, sessions, events, storage status).
observe_readers() {
  local sfx="$1" kind="$2"
  expect_ok "gc-status-$sfx" "$kind" gcity status --json
  expect_ok "session-list-$sfx" "$kind" gcity session list --json
  expect_ok "events-$sfx" "$kind" gcity events --since 1h
  observe "storage-status-$sfx" gcity storage status
  check "no-native-forward-drift-hard-fail-$sfx" "$kind" "no reader died on a forward-drift/schema refusal" \
    bash -c "! grep -Eil 'forward.drift|CheckForwardDrift|panic:' '$GATE_OUT'/logs/*-$sfx.log 2>/dev/null | grep -q ."
}

doctor_clean() { # SUFFIX KIND
  expect_ok "gc-doctor-$1" "$2" gcity doctor --json --check-timeout 120s
  DOCTOR_LOG="$STEP_LOG"
}

# doctor_endpoint SUFFIX KIND: on a bd 1.4 proxied scope, gc doctor's own
# beads-store payload must show a live proxy with control_proto: 1 and NO
# probe (WI-3: doctor never dials a BDPROXY1 data port with plain MySQL).
# Judged on gc's words, not only the wire: doctor's probe gives up after 2s,
# before bd 1.4's 5s close, so on the wire it ends client-first.
doctor_endpoint() {
  local sfx="$1" kind="$2"
  run_step "doctor-endpoint-$sfx" python3 "$GATE_LIB_DIR/doctor_endpoint.py" bdproxy1 --log "$DOCTOR_LOG"
  local status=pass
  [[ "$STEP_RC" -eq 0 ]] || status=fail
  record "doctor-does-not-probe-bdproxy1-port-$sfx" "$status" "$kind" "$(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
}

start_city() { # SUFFIX KIND
  gc supervisor stop --wait >/dev/null 2>&1 || true
  expect_ok "gc-start-$1" "$2" gc start "$CITY"
}

# ---------------------------------------------------------------------------

cmd_drill() {
  local bd_version="$1" dolt_version="$2" topo="$3"
  TOPOLOGY="$topo"
  setup_env
  install_gcity
  local bd dolt
  bd="$(install_bd "$bd_version")"
  dolt="$(install_dolt "$dolt_version")"
  use_tools "$GC_HOTFIX" "$bd" "$dolt"
  sentinel_start "$GATE_ROOT/w-$GATE_CELL" "$GC_HOME" "$XDG_RUNTIME_DIR"

  # A bd 1.4 proxied scope must show the sentinel real BDPROXY1 traffic, or
  # its silence proves nothing, and doctor must leave its data port alone.
  local require="" bdproxy1=false
  if [[ "$bd_version" == "$GATE_BD_NEXT" && ( "$topo" == proxied || "$topo" == split ) ]]; then
    require=--require-judged
    bdproxy1=true
  fi

  init_city "$topo" required
  doctor_clean pre-start required
  start_city first required
  work_loop first required
  observe_readers first required
  doctor_clean running required
  if $bdproxy1; then doctor_endpoint running required; fi
  write_manifest
  stop_city first
  start_city restart required
  verify_manifest restart required
  observe_readers restart required
  doctor_clean restart required
  if $bdproxy1; then
    doctor_endpoint restart required
  elif [[ "$topo" == proxied || "$topo" == split ]]; then
    observe "doctor-endpoint-restart" python3 "$GATE_LIB_DIR/doctor_endpoint.py" show --log "$DOCTOR_LOG"
  fi
  stop_city final
  sentinel_stop_and_judge required "$require"
  finish "drill $topo: gc(hotfix) + bd $bd_version + dolt $dolt_version"
}

# The upgrade drill. A user on gc v1.5.1 + bd 1.3.4 + Dolt 2.2.0 upgrades gc,
# then `brew upgrade beads dolt` swaps bd 1.4 and Dolt 2.6.0 underneath the
# city together (release notes, upgrade step 2: bd 1.4 refuses Dolt < 2.6.0).
# Dolt 2.6.0 may migrate its own storage forward-only, so once the city has
# met it, every later phase keeps 2.6.0, the bd 1.3.4 phases included: that
# is the Dolt a user who puts bd 1.3.4 back still has.
cmd_upgrade() {
  setup_env
  install_gcity
  local gc_base bd_old bd_new dolt_floor dolt_new
  gc_base="$(install_gc_release "$GATE_GC_BASE_VERSION")"
  bd_old="$(install_bd "$GATE_BD_CONTROL")"
  bd_new="$(install_bd "$GATE_BD_NEXT")"
  dolt_floor="$(install_dolt "$GATE_DOLT_FLOOR")"
  dolt_new="$(install_dolt "$GATE_DOLT_NEXT")"
  sentinel_start "$GATE_ROOT/w-$GATE_CELL" "$GC_HOME" "$XDG_RUNTIME_DIR"

  # Phase 0: the city as v1.5.1 users have it today.
  use_tools "$gc_base" "$bd_old" "$dolt_floor"
  record "phase-0" info observe "gc $GATE_GC_BASE_VERSION + bd $GATE_BD_CONTROL + dolt $GATE_DOLT_FLOOR"
  init_city proxied required
  start_city p0 required
  work_loop p0 required
  write_manifest
  stop_city p0

  # Phase 1: upgrade gc only. bd 1.3.4 must keep working unchanged.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_floor"
  record "phase-1" info observe "gc hotfix + bd $GATE_BD_CONTROL + dolt $GATE_DOLT_FLOOR"
  start_city p1 required
  verify_manifest p1 required
  write_manifest_after_p1
  doctor_clean p1 required
  stop_city p1
  # The backup taken before the upgrade, which the way back to bd 1.3.x
  # restores at the end of the drill: each store, copied cold before bd 1.4
  # first runs against the city.
  local pre_bd14="$GATE_ROOT/pre-bd14-stores-$GATE_CELL"
  copy_stores "$pre_bd14"

  # Phase 2: bd and Dolt move to 1.4 / 2.6.0 together under the city. gc must
  # explain the migration and must not perform it on its own.
  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  record "phase-2" info observe "gc hotfix + bd $GATE_BD_NEXT + dolt $GATE_DOLT_NEXT, before migration"
  gc supervisor stop --wait >/dev/null 2>&1 || true
  run_step "gc-start-premigration" gc start "$CITY"
  record "gc-start-premigration" info observe "exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  local start_log="$STEP_LOG"
  run_step "bd-read-premigration" gcity bd list --json
  record "bd-read-premigration" info observe "exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  local read_log="$STEP_LOG"
  run_step "doctor-premigration" gcity doctor --json --check-timeout 120s
  record "doctor-premigration" info observe "exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  local doctor_log="$STEP_LOG"
  check "premigration-guidance-names-the-migration" required \
    "gc start, gc bd or gc doctor names the migration step (/$GATE_MIGRATION_GUIDANCE_REGEX/)" \
    bash -c "grep -Eiq -- '$GATE_MIGRATION_GUIDANCE_REGEX' '$start_log' '$read_log' '$doctor_log'"
  # WI-4: gc start exits 1 with its refusal line, after one row per scope
  # (label, path, schema transition, the exact per-mode command).
  check "premigration-start-refuses" required \
    "gc start exits 1 (got $(grep -Eo '\[exit [0-9]+\]' "$start_log" | tail -1)) with \`$GATE_START_REFUSAL\`" \
    bash -c "grep -q '^\[exit 1\]\$' '$start_log' && grep -Fq -- '$GATE_START_REFUSAL' '$start_log'"
  PREMIGRATION_START_LOG="$start_log"
  guidance_rows "premigration-guidance-names-every-scope" "$start_log"
  check "premigration-doctor-has-migration-check" observe \
    "gc doctor reports WI-4's beads-schema-migration check (a stopped store may be \"not checked\")" \
    grep -q 'beads-schema-migration' "$doctor_log"
  # The schema oracle: bd 1.4 itself reports the database's schema in its
  # refusal. Still below v74 means nothing migrated behind the operator's back.
  run_step "schema-oracle-premigration" gcity bd list --json
  local at
  at="$(grep -Eo 'database is at v[0-9]+' "$STEP_LOG" | head -1 | grep -Eo '[0-9]+' || true)"
  check "no-silent-one-way-migration" required "bd $GATE_BD_NEXT reports the store at v${at:-?} (want < 74)" \
    test -n "$at" -a "${at:-0}" -lt 74
  check "premigration-no-silent-success" required \
    "gc does not report a healthy city it cannot read (doctor must not be green while bd refuses the store)" \
    bash -c "grep -q '\\[exit 0\\]' '$read_log' || ! grep -q '\\[exit 0\\]' '$doctor_log'"
  supervisor_retries_pending p2
  stop_city p2

  # Phase 3: the documented operator migration, after a verified backup, on
  # the store gc printed its guidance for. bd 1.4 has opened it in phase 2,
  # as `gc start`'s check opens every operator's store. Steps 1 and 2 are
  # gc's own, as printed; the tar is the gate's safety net.
  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  local backup="$GATE_ROOT/backup-$GATE_CELL.tgz"
  follow_step1 p3 "$PREMIGRATION_START_LOG"
  follow_step2 p3 "$PREMIGRATION_START_LOG"
  gc_stop_all "$CITY"
  expect_ok "backup-city-and-rig" required tar -C "$GATE_ROOT/w-$GATE_CELL" -czf "$backup" city gaterig
  expect_ok "verify-backup" required bash -c "tar -tzf '$backup' | grep -q 'city/.beads/metadata.json' && tar -tzf '$backup' | grep -q 'gaterig/.beads/metadata.json'"
  migrate_scopes
  start_city p3 required
  verify_manifest_after_migration p3 required
  observe_readers p3 required
  doctor_clean p3 required
  stop_city p3

  # D4: bd 1.3 back on PATH over the migrated store. gc start must refuse
  # with the store-ahead remedy, not start a city bd cannot read.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_new"
  gc supervisor stop --wait >/dev/null 2>&1 || true
  expect_refused "gc-start-refuses-migrated-store-under-bd-${GATE_BD_CONTROL#v}" required \
    "$GATE_STORE_AHEAD_REGEX" gc start "$CITY"
  gc_stop_all "$CITY"

  # One-way, as documented: the old bd now refuses (recorded, not judged).
  # Dolt stays on 2.6.0, as above.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_new"
  # Run 47971935410 (v1.5.1 base) saw bd 1.3.4 read a v74 store with exit 0,
  # so the old bd is also asked to WRITE, and bd 1.4 then re-reads.
  observe "old-bd-read-after-migration" bash -c "cd '$CITY' && bd list --json"
  observe "old-bd-write-after-migration" bash -c "cd '$CITY' && bd create 'written by bd $GATE_BD_CONTROL into a migrated store' --json"
  gc_stop_all "$CITY"
  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  observe "new-bd-reads-after-old-write" bash -c "cd '$CITY' && bd list --all --json"
  # Nothing may still run in a store's directory when the way back restores it.
  stop_city old-bd

  # The way back to bd 1.3.x, as the v1.5.2 release notes give it: a migrated
  # store goes back by restoring the backup taken before the upgrade, and a
  # city bd 1.4 has opened by `bd dolt stop` with bd 1.4 in each store's
  # directory, bd 1.3.4 back on PATH, and each store restored from a backup
  # taken before bd 1.4 first ran (#9899). It comes last, so that phase 3
  # migrates the store gc's refusal left. bd 1.3.4 must then read every item
  # in the state phase 1 left; the restore drops what phase 3 and the old bd
  # wrote. The release does not promise that bd 1.3.x reads a store bd 1.4
  # has opened, so no phase requires it to without the restore. Dolt stays on
  # 2.6.0, as above.
  dolt_stop "way-back-bd-dolt-stop-city" "cd $CITY && bd dolt stop"
  dolt_stop "way-back-bd-dolt-stop-rig-$RIG_NAME" "cd $RIG && bd dolt stop"
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_new"
  restore_stores "$pre_bd14"
  record "way-back" info observe "bd $GATE_BD_CONTROL + dolt $GATE_DOLT_NEXT over each store restored from before bd $GATE_BD_NEXT ran"
  start_city way-back required
  verify_manifest_readonly way-back required
  stop_city way-back

  sentinel_stop_and_judge required --require-judged
  finish "upgrade drill: gc $GATE_GC_BASE_VERSION+bd $GATE_BD_CONTROL -> gc hotfix -> bd $GATE_BD_NEXT -> migrate"
}

# D4: a store already at bd 1.4's schema, then bd 1.3 back on PATH (a brew
# downgrade, or a second machine on the old bd). gc start must refuse with the
# store-ahead remedy, and the store must come through untouched. The store is
# created by bd 1.4 here, which puts it at the same schema `bd migrate schema`
# reaches; c-upgrade asserts the same refusal over a store it migrated.
cmd_store_ahead() {
  setup_env
  install_gcity
  local bd_old bd_new dolt_new
  bd_old="$(install_bd "$GATE_BD_CONTROL")"
  bd_new="$(install_bd "$GATE_BD_NEXT")"
  dolt_new="$(install_dolt "$GATE_DOLT_NEXT")"
  sentinel_start "$GATE_ROOT/w-$GATE_CELL" "$GC_HOME" "$XDG_RUNTIME_DIR"

  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  record "phase-new" info observe "gc hotfix + bd $GATE_BD_NEXT + dolt $GATE_DOLT_NEXT"
  init_city proxied required
  start_city new required
  work_loop new required
  write_manifest
  stop_city new

  # Keep the 1.4-capable Dolt: only bd moves back, so the refusal is about
  # the store's schema, not about Dolt.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_new"
  record "phase-old-bd" info observe "gc hotfix + bd $GATE_BD_CONTROL + dolt $GATE_DOLT_NEXT over a bd 1.4 store"
  gc supervisor stop --wait >/dev/null 2>&1 || true
  expect_refused "gc-start-refuses-store-ahead" required "$GATE_STORE_AHEAD_REGEX" gc start "$CITY"
  check "store-ahead-refusal-names-gc-start" required "the refusal is gc start's own line" \
    grep -Fq 'gc start: refusing to start' "$STEP_LOG"
  observe "doctor-store-ahead" gcity doctor --json --check-timeout 120s
  observe "gc-bd-list-store-ahead" gcity bd list --json
  gc_stop_all "$CITY"

  # The refusal changed nothing: bd 1.4 reads every item back.
  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  start_city back required
  verify_manifest_readonly back required
  stop_city back

  sentinel_stop_and_judge required --require-judged
  finish "D4 store ahead: a bd $GATE_BD_NEXT store under bd $GATE_BD_CONTROL -> gc start refuses"
}

# The gc-managed Dolt upgrade (WI-4's `gc bd [--rig] migrate schema` arm). gc
# runs the sql-server itself and writes dolt.auto-start: false into every
# scope, so a plain bd cannot reach a stopped store and the guidance routes the
# migration through `gc bd`. Only a pre-journal gc creates this shape, so the
# city is made by GATE_GC_LEGACY_VERSION and driven by the build from rig add
# on, as the acceptance suite's M5 shape does. Dolt starts on GATE_DOLT_FLOOR
# (2.2.0) and moves to 2.6.0 with bd 1.4, as in cmd_upgrade.
cmd_upgrade_managed() {
  setup_env
  install_gcity
  local gc_legacy bd_old bd_new dolt_floor dolt_new
  gc_legacy="$(install_gc_release "$GATE_GC_LEGACY_VERSION")"
  bd_old="$(install_bd "$GATE_BD_CONTROL")"
  bd_new="$(install_bd "$GATE_BD_NEXT")"
  dolt_floor="$(install_dolt "$GATE_DOLT_FLOOR")"
  dolt_new="$(install_dolt "$GATE_DOLT_NEXT")"

  # Phase 0: the legacy city. BD_ALLOW_REMOTE_MIGRATE=1 is the M5 fixture's
  # consent (helpers.LegacyInitEnv): the legacy pack's bd init bounds its
  # schema migration at 5s. It is scoped to init and rig add only, so the
  # migration gate later sees no consent it did not ask for.
  use_tools "$gc_legacy" "$bd_old" "$dolt_floor"
  record "phase-0" info observe "gc $GATE_GC_LEGACY_VERSION + bd $GATE_BD_CONTROL + dolt $GATE_DOLT_FLOOR"
  mkdir -p "$(dirname "$CITY")"
  make_git_rig "$RIG"
  expect_ok "gc-init-legacy-managed" required env BD_ALLOW_REMOTE_MIGRATE=1 \
    gc init --skip-provider-readiness --no-start --provider claude "$CITY"
  gc_stop_all "$CITY"

  # Phase 1: the gc build, still bd 1.3.4.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_floor"
  record "phase-1" info observe "gc hotfix + bd $GATE_BD_CONTROL + dolt $GATE_DOLT_FLOOR"
  expect_ok "gc-rig-add" required env BD_ALLOW_REMOTE_MIGRATE=1 gcity rig add "$RIG"
  expect_ok "city-is-gc-managed" required python3 "$GATE_GUIDANCE" via-gc --root "$CITY"
  expect_ok "rig-is-gc-managed" required python3 "$GATE_GUIDANCE" via-gc --root "$RIG"
  start_city p1 required
  work_loop p1 required
  write_manifest
  doctor_clean p1 required
  stop_city p1

  # Phase 2: bd 1.4 and Dolt 2.6.0 together. gc start refuses and routes each scope through gc bd.
  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  record "phase-2" info observe "gc hotfix + bd $GATE_BD_NEXT + dolt $GATE_DOLT_NEXT, before migration"
  gc supervisor stop --wait >/dev/null 2>&1 || true
  expect_refused "gc-start-premigration" required "$GATE_START_REFUSAL" gc start "$CITY"
  local start_log="$STEP_LOG"
  guidance_rows "premigration-guidance-routes-through-gc-bd" "$start_log"
  gc_stop_all "$CITY"

  # Phase 3: gc's steps 1 and 2 as printed (the rig's database lives in the
  # city's data dir on gc's managed server, so step 2 copies the city's only),
  # then `gc bd migrate schema` / `gc bd --rig <name> migrate schema` from the
  # city, with the city stopped.
  check "guidance-backs-up-rig-inside-city-copy" required \
    "step 2 says rig $RIG_NAME's database is inside the city copy and copies no $RIG/.beads/dolt" \
    bash -c "grep -Fq \"(rig $RIG_NAME's database is inside the city copy\" '$start_log' && ! grep -Fq 'cp -a $RIG/.beads/dolt' '$start_log'"
  follow_step1 p3 "$start_log"
  follow_step2 p3 "$start_log"
  gc_stop_all "$CITY"
  local backup="$GATE_ROOT/backup-$GATE_CELL.tgz"
  expect_ok "backup-city-and-rig" required tar -C "$GATE_ROOT/w-$GATE_CELL" -czf "$backup" city gaterig
  local city_cmd rig_cmd
  city_cmd="$(migrate_cmd_for city "" "$CITY")"
  rig_cmd="$(migrate_cmd_for rig "$RIG_NAME" "$RIG")"
  check "migrate-goes-through-gc-bd" required "city: $city_cmd; rig: $rig_cmd" \
    test "$city_cmd" = "cd $CITY && gc bd migrate schema" -a "$rig_cmd" = "cd $CITY && gc bd --rig $RIG_NAME migrate schema"
  migrate_scopes
  gc_stop_all "$CITY"
  start_city p3 required
  verify_manifest_after_migration p3 required
  observe_readers p3 required
  doctor_clean p3 required
  stop_city p3
  finish "gc-managed upgrade: gc $GATE_GC_LEGACY_VERSION+bd $GATE_BD_CONTROL -> gc hotfix -> bd $GATE_BD_NEXT -> gc bd migrate schema"
}

write_manifest_after_p1() {
  # verify_manifest closed the claimed item; the manifest's claimed item is now
  # closed, so later phases check it as closed (bead_state.py manifest_wants).
  python3 - "$MANIFEST" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
m["claimed_closed_in_p1"] = True
json.dump(m, open(sys.argv[1], "w"), indent=2)
PY
}

manifest_get() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$MANIFEST" "$1"; }

# verify_manifest_readonly SUFFIX KIND: every item from the manifest reads back,
# each bead with the status and assignee the manifest records for it
# (bead_state.py --manifest), and the mail is still in the inbox.
verify_manifest_readonly() {
  local sfx="$1" kind="$2" r m
  r="$(manifest_get rig)" m="$(manifest_get mail_subject)"
  expect_ok "read-list-$sfx" "$kind" gcity bd list --all --json
  bead_state "city-items-state-intact-$sfx" "$kind" --manifest "$MANIFEST" --scope city
  expect_ok "read-rig-$sfx" "$kind" gcity bd --rig "$RIG_NAME" show "$r" --json
  bead_state "rig-item-state-intact-$sfx" "$kind" --manifest "$MANIFEST" --scope rig
  expect_ok "read-mail-$sfx" "$kind" gcity mail inbox --json
  check "mail-intact-$sfx" "$kind" "inbox holds $m" log_contains "$STEP_LOG" "$m"
}

verify_manifest_after_migration() { # SUFFIX KIND
  local sfx="$1" kind="$2"
  verify_manifest_readonly "$sfx" "$kind"
  local o
  o="$(manifest_get open)"
  expect_ok "write-claim-open-$sfx" "$kind" gcity bd update "$o" --assignee="$GATE_WORKER" --status=in_progress --json
  expect_ok "write-close-open-$sfx" "$kind" env BEADS_ACTOR="$GATE_WORKER" gcity bd close "$o" --json
  expect_ok "write-create-$sfx" "$kind" gcity bd create "gate post-migration" --json
  expect_ok "write-rig-create-$sfx" "$kind" gcity bd --rig "$RIG_NAME" create "gate rig post-migration" --json
  expect_ok "mail-send-$sfx" "$kind" gcity mail send --to human -s "gate-mail-post-migration" -m "after migrate"
}

# migrate_scopes: GATE_MIGRATE_CMD, when set, is the hotfix's own migration
# command (run in the city, e.g. "gc beads migrate --all --yes"). Otherwise
# each scope runs the command WI-4's guidance prints for its mode
# (migrate_cmd_for): `bd migrate schema` in a proxied/split/embedded scope,
# `gc bd [--rig <name>] migrate schema` from the city for gc-managed Dolt.
# Bare `bd migrate` is refused in proxied mode and not needed: `bd migrate
# schema` records bd's version (verified in beads v1.4.0-rc.4).
migrate_scopes() {
  if [[ -n "${GATE_MIGRATE_CMD:-}" ]]; then
    expect_ok "migrate-via-gc" required bash -c "cd '$CITY' && $GATE_MIGRATE_CMD"
    return
  fi
  local cmd
  cmd="$(migrate_cmd_for city "" "$CITY")"
  expect_ok "migrate-schema-city" required bash -c "$cmd"
  cmd="$(migrate_cmd_for rig "$RIG_NAME" "$RIG")"
  expect_ok "migrate-schema-rig-$RIG_NAME" required bash -c "$cmd"
}

# supervisor_retries_pending SUFFIX: WI-4's supervisor class. A registered
# city whose stores wait on the migration is re-checked within about a minute
# and never parked as a STRUCTURAL failure (1h). `gc register` starts the
# supervisor and reconciles the city; the log is polled until the first
# re-check lands, at most GATE_SUPERVISOR_WAIT seconds.
supervisor_retries_pending() {
  local sfx="$1" waited=0 slog="$GATE_OUT/logs/supervisor-$1.log" seen
  gc supervisor stop --wait >/dev/null 2>&1 || true
  # Judge only what this supervisor logs: earlier phases share the log file.
  seen="$( (gc supervisor logs -n 1000000 2>/dev/null || true) | wc -l)"
  GATE_STEP_TIMEOUT=120 run_step "supervisor-register-$sfx" gc register "$CITY"
  record "supervisor-register-$sfx" info observe "exit $STEP_RC: $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  while :; do
    (gc supervisor logs -n 1000000 2>&1 || true) | tail -n "+$((seen + 1))" >"$slog"
    if python3 "$GATE_GUIDANCE" supervisor --log "$slog" >/dev/null 2>&1; then break; fi
    if grep -q 'STRUCTURAL init failure' "$slog" || ((waited >= ${GATE_SUPERVISOR_WAIT:-150})); then break; fi
    sleep 10
    waited=$((waited + 10))
  done
  run_step "supervisor-judge-$sfx" python3 "$GATE_GUIDANCE" supervisor --log "$slog"
  local status=pass
  [[ "$STEP_RC" -eq 0 ]] || status=fail
  record "supervisor-retries-pending-migration-$sfx" "$status" required \
    "after ${waited}s: $(tail_excerpt "$STEP_LOG")" "$slog"
}

# Version-guard negatives: gc refuses a bd outside [1.3.0, 1.5.0) with the
# guard message, at init and at start, and writes nothing.
cmd_guard() {
  local which="$1"
  setup_env
  install_gcity
  local bd_ok dolt bad label
  bd_ok="$(install_bd "$GATE_BD_CONTROL")"
  dolt="$(install_dolt "$GATE_DOLT_NEXT")"
  case "$which" in
    old)
      bad="$(install_bd "$GATE_BD_OLD")"
      label="${GATE_BD_OLD#v}"
      ;;
    fake)
      bad="$(make_fake_bd "$(install_bd "$GATE_BD_NEXT")" "$GATE_BD_FAKE_VERSION")"
      label="$GATE_BD_FAKE_VERSION"
      ;;
    *)
      echo "unknown guard case $which" >&2
      exit 2
      ;;
  esac
  # gc names the offending bd in its own sentence (WI-1 bdUnsupportedMessage).
  # A bare version would match without it: the step log starts with the
  # command line, whose city path holds the cell id, and the supported range
  # itself reads "< 1.5.0".
  local named_re="bd v${label//./\\.} is not supported"

  use_tools "$GC_HOTFIX" "$bad" "$dolt"
  mkdir -p "$(dirname "$CITY")"
  expect_refused "gc-init-refuses-bd-$label" required "$GATE_GUARD_REGEX" \
    gc init --skip-provider-readiness --no-start --provider claude "$CITY"
  check "init-refusal-names-bd-$label" required "the refusal says \`bd v$label is not supported\`" \
    grep -Eq -- "$named_re" "$STEP_LOG"
  check "init-wrote-no-store" required "no .beads/metadata.json after a refused init" \
    test ! -e "$CITY/.beads/metadata.json"
  rm -rf "$CITY"

  # An existing city whose bd is swapped underneath it.
  use_tools "$GC_HOTFIX" "$bd_ok" "$dolt"
  make_git_rig "$RIG"
  expect_ok "gc-init-with-bd-$GATE_BD_CONTROL" required \
    gc init --skip-provider-readiness --no-start --provider claude "$CITY"
  use_tools "$GC_HOTFIX" "$bad" "$dolt"
  gc supervisor stop --wait >/dev/null 2>&1 || true
  expect_refused "gc-start-refuses-bd-$label" required "$GATE_GUARD_REGEX" gc start "$CITY"
  check "start-refusal-names-bd-$label" required "the refusal says \`bd v$label is not supported\`" \
    grep -Eq -- "$named_re" "$STEP_LOG"
  observe "gc-bd-list-under-bd-$label" gcity bd list --json
  observe "gc-doctor-under-bd-$label" gcity doctor --json --check-timeout 60s
  gc_stop_all "$CITY"
  finish "guard: gc(hotfix) refuses bd $label"
}

# Warn mode: GC_BD_VERSION_GUARD=warn lets an out-of-range bd through with
# WI-1's warning instead of the refusal. The fake 1.5.0 forwards to rc.4, so
# init must succeed and warn.
cmd_guard_warn() {
  setup_env
  install_gcity
  local dolt bad
  dolt="$(install_dolt "$GATE_DOLT_NEXT")"
  bad="$(make_fake_bd "$(install_bd "$GATE_BD_NEXT")" "$GATE_BD_FAKE_VERSION")"
  use_tools "$GC_HOTFIX" "$bad" "$dolt"
  make_git_rig "$RIG"
  mkdir -p "$(dirname "$CITY")"
  expect_ok "gc-init-warn-mode-bd-$GATE_BD_FAKE_VERSION" required \
    env GC_BD_VERSION_GUARD=warn gc init --skip-provider-readiness --no-start --provider claude "$CITY"
  check "init-prints-guard-warning" required "output matches /$GATE_GUARD_WARN_REGEX/" \
    grep -Eq -- "$GATE_GUARD_WARN_REGEX" "$STEP_LOG"
  check "warn-mode-created-the-store" required ".beads/metadata.json exists" test -e "$CITY/.beads/metadata.json"
  gc supervisor stop --wait >/dev/null 2>&1 || true
  run_step "gc-start-warn-mode" env GC_BD_VERSION_GUARD=warn gc start "$CITY"
  check "start-succeeds-in-warn-mode" required "gc start exit $STEP_RC" test "$STEP_RC" -eq 0
  check "start-prints-guard-warning" required "gc start (exit $STEP_RC) warns" \
    grep -Eq -- "$GATE_GUARD_WARN_REGEX" "$STEP_LOG"
  gc_stop_all "$CITY"
  finish "guard warn mode: GC_BD_VERSION_GUARD=warn lets bd $GATE_BD_FAKE_VERSION through with the warning"
}

case "$mode" in
  guard-warn) cmd_guard_warn ;;
  drill) cmd_drill "${3:?bd version}" "${4:?dolt version}" "${5:?topology}" ;;
  upgrade) cmd_upgrade ;;
  store-ahead) cmd_store_ahead ;;
  upgrade-managed) cmd_upgrade_managed ;;
  guard) cmd_guard "${3:?old|fake}" ;;
  *)
    echo "unknown mode $mode" >&2
    exit 2
    ;;
esac
