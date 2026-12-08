#!/usr/bin/env bash
# run-cell.sh: one cell of the gc v1.5.2 bd-bridge RC gate.
#
# Usage (CI; see .github/workflows/bd-bridge-gate.yml):
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh drill    <cell> <bd-version> <dolt-version> <topology>
#   GC_HOTFIX_BIN=/path/to/gc run-cell.sh upgrade  <cell>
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
val = ""
for line in open(sys.argv[1], errors="replace"):
    line = line.strip()
    if not line.startswith("{"):
        continue
    try:
        doc = json.loads(line)
    except ValueError:
        continue
    if isinstance(doc, dict):
        v = doc.get(sys.argv[2])
        if v is None and isinstance(doc.get("data"), dict):
            v = doc["data"].get(sys.argv[2])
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

log_contains() { grep -Fq -- "$2" "$1"; }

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
    embedded) check "city-stays-embedded" "$kind" "$(dolt_mode_is "$CITY" embedded || true)" dolt_mode_is "$CITY" embedded ;;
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

  expect_ok "bd-claim-$sfx" "$kind" gcity bd update "$BEAD_CLAIMED" --assignee=gate-worker --status=in_progress --json
  expect_ok "bd-close-$sfx" "$kind" gcity bd close "$BEAD_CLOSED" --json
  expect_ok "bd-show-claimed-$sfx" "$kind" gcity bd show "$BEAD_CLAIMED" --json
  check "claim-persisted-$sfx" "$kind" "show reports in_progress + gate-worker" \
    bash -c "grep -q in_progress '$STEP_LOG' && grep -q gate-worker '$STEP_LOG'"
  expect_ok "bd-ready-$sfx" "$kind" gcity bd ready --json
  expect_ok "bd-list-all-$sfx" "$kind" gcity bd list --all --json
  check "list-sees-every-city-bead-$sfx" "$kind" "list contains open/claimed/closed" \
    bash -c "grep -q '$BEAD_OPEN' '$STEP_LOG' && grep -q '$BEAD_CLAIMED' '$STEP_LOG' && grep -q '$BEAD_CLOSED' '$STEP_LOG'"

  MAIL_SUBJECT="gate-mail-$GATE_CELL-$sfx"
  expect_ok "mail-send-$sfx" "$kind" gcity mail send --to human -s "$MAIL_SUBJECT" -m "bridge gate body $sfx"
  expect_ok "mail-inbox-$sfx" "$kind" gcity mail inbox --json
  check "mail-delivered-$sfx" "$kind" "inbox holds $MAIL_SUBJECT" log_contains "$STEP_LOG" "$MAIL_SUBJECT"
}

write_manifest() {
  python3 - "$MANIFEST" "$BEAD_OPEN" "$BEAD_CLAIMED" "$BEAD_CLOSED" "$BEAD_RIG" "$MAIL_SUBJECT" <<'PY'
import json, sys
p, o, c, x, r, m = sys.argv[1:]
json.dump({"open": o, "claimed": c, "closed": x, "rig": r, "mail_subject": m}, open(p, "w"), indent=2)
PY
}

# verify_manifest SUFFIX KIND: every item from the manifest reads back with its
# state, and the store still takes writes.
verify_manifest() {
  local sfx="$1" kind="$2"
  local o c x r m
  o="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["open"])' "$MANIFEST")"
  c="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["claimed"])' "$MANIFEST")"
  x="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["closed"])' "$MANIFEST")"
  r="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["rig"])' "$MANIFEST")"
  m="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["mail_subject"])' "$MANIFEST")"
  expect_ok "read-list-$sfx" "$kind" gcity bd list --all --json
  check "read-all-city-items-$sfx" "$kind" "open=$o claimed=$c closed=$x" \
    bash -c "grep -q '$o' '$STEP_LOG' && grep -q '$c' '$STEP_LOG' && grep -q '$x' '$STEP_LOG'"
  expect_ok "read-claimed-$sfx" "$kind" gcity bd show "$c" --json
  check "claimed-state-intact-$sfx" "$kind" "in_progress/gate-worker" \
    bash -c "grep -q in_progress '$STEP_LOG' && grep -q gate-worker '$STEP_LOG'"
  expect_ok "read-closed-$sfx" "$kind" gcity bd show "$x" --json
  check "closed-state-intact-$sfx" "$kind" "closed" bash -c "grep -q closed '$STEP_LOG'"
  expect_ok "read-rig-$sfx" "$kind" gcity bd --rig "$RIG_NAME" show "$r" --json
  expect_ok "read-mail-$sfx" "$kind" gcity mail inbox --json
  check "mail-intact-$sfx" "$kind" "inbox holds $m" log_contains "$STEP_LOG" "$m"
  # Writes after the fact: close the claimed item, create a fresh one.
  expect_ok "write-close-claimed-$sfx" "$kind" gcity bd close "$c" --json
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
}

start_city() { # SUFFIX KIND
  gc supervisor stop --wait >/dev/null 2>&1 || true
  expect_ok "gc-start-$1" "$2" gc start "$CITY"
}

# ---------------------------------------------------------------------------

cmd_drill() {
  local bd_version="$1" dolt_version="$2" topo="$3"
  setup_env
  install_gcity
  local bd dolt
  bd="$(install_bd "$bd_version")"
  dolt="$(install_dolt "$dolt_version")"
  use_tools "$GC_HOTFIX" "$bd" "$dolt"
  sentinel_start "$GATE_ROOT/w-$GATE_CELL"

  init_city "$topo" required
  doctor_clean pre-start required
  start_city first required
  work_loop first required
  observe_readers first required
  doctor_clean running required
  write_manifest
  stop_city first
  start_city restart required
  verify_manifest restart required
  observe_readers restart required
  doctor_clean restart required
  stop_city final

  sentinel_stop_and_judge required
  finish "drill $topo: gc(hotfix) + bd $bd_version + dolt $dolt_version"
}

# The upgrade drill. A user on gc v1.5.1 + bd 1.3.4 upgrades gc, then
# `brew upgrade` swaps bd (and dolt) underneath a live city.
cmd_upgrade() {
  setup_env
  install_gcity
  local gc_base bd_old bd_new dolt_old dolt_new
  gc_base="$(install_gc_release "$GATE_GC_BASE_VERSION")"
  bd_old="$(install_bd "$GATE_BD_CONTROL")"
  bd_new="$(install_bd "$GATE_BD_NEXT")"
  dolt_old="$(install_dolt "$GATE_DOLT_CONTROL")"
  dolt_new="$(install_dolt "$GATE_DOLT_NEXT")"
  sentinel_start "$GATE_ROOT/w-$GATE_CELL"

  # Phase 0: the city as v1.5.1 users have it today.
  use_tools "$gc_base" "$bd_old" "$dolt_old"
  record "phase-0" info observe "gc $GATE_GC_BASE_VERSION + bd $GATE_BD_CONTROL + dolt $GATE_DOLT_CONTROL"
  init_city proxied required
  start_city p0 required
  work_loop p0 required
  write_manifest
  stop_city p0

  # Phase 1: upgrade gc only. bd 1.3.4 must keep working unchanged.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_old"
  record "phase-1" info observe "gc hotfix + bd $GATE_BD_CONTROL"
  start_city p1 required
  verify_manifest p1 required
  write_manifest_after_p1
  doctor_clean p1 required
  stop_city p1

  # Phase 2: bd (and the Dolt it needs) move to 1.4 under the city. gc must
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
  check "premigration-no-silent-success" required \
    "gc does not report a healthy city it cannot read (doctor must not be green while bd refuses the store)" \
    bash -c "grep -q '\\[exit 0\\]' '$read_log' || ! grep -q '\\[exit 0\\]' '$doctor_log'"
  stop_city p2

  # No one-way migration happened behind the operator's back: bd 1.3.4 still
  # reads every item.
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_old"
  record "phase-2-oracle" info observe "bd $GATE_BD_CONTROL reads the store after the 1.4 exposure"
  start_city oracle required
  verify_manifest_readonly oracle required
  stop_city oracle

  # Phase 3: the documented operator migration, after a verified backup.
  use_tools "$GC_HOTFIX" "$bd_new" "$dolt_new"
  local backup="$GATE_ROOT/backup-$GATE_CELL.tgz"
  gc_stop_all "$CITY"
  expect_ok "backup-city-and-rig" required tar -C "$GATE_ROOT/w-$GATE_CELL" -czf "$backup" city gaterig
  expect_ok "verify-backup" required bash -c "tar -tzf '$backup' | grep -q 'city/.beads/metadata.json' && tar -tzf '$backup' | grep -q 'gaterig/.beads/metadata.json'"
  migrate_scopes
  start_city p3 required
  verify_manifest_after_migration p3 required
  observe_readers p3 required
  doctor_clean p3 required
  stop_city p3

  # One-way, as documented: the old bd now refuses (recorded, not judged).
  use_tools "$GC_HOTFIX" "$bd_old" "$dolt_old"
  run_step "old-bd-after-migration" bash -c "cd '$CITY' && bd list --json"
  record "old-bd-after-migration" info observe "exit $STEP_RC (expected refusal): $(tail_excerpt "$STEP_LOG")" "$STEP_LOG"
  gc_stop_all "$CITY"

  sentinel_stop_and_judge required
  finish "upgrade drill: gc $GATE_GC_BASE_VERSION+bd $GATE_BD_CONTROL -> gc hotfix -> bd $GATE_BD_NEXT -> migrate"
}

write_manifest_after_p1() {
  # verify_manifest closed the claimed item; the manifest's claimed item is now
  # closed, so later phases check it as closed.
  python3 - "$MANIFEST" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
m["claimed_closed_in_p1"] = True
json.dump(m, open(sys.argv[1], "w"), indent=2)
PY
}

manifest_get() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$MANIFEST" "$1"; }

verify_manifest_readonly() { # SUFFIX KIND
  local sfx="$1" kind="$2"
  local o c x r m
  o="$(manifest_get open)" c="$(manifest_get claimed)" x="$(manifest_get closed)" r="$(manifest_get rig)" m="$(manifest_get mail_subject)"
  expect_ok "read-list-$sfx" "$kind" gcity bd list --all --json
  check "read-all-city-items-$sfx" "$kind" "open=$o claimed=$c closed=$x" \
    bash -c "grep -q '$o' '$STEP_LOG' && grep -q '$c' '$STEP_LOG' && grep -q '$x' '$STEP_LOG'"
  expect_ok "read-rig-$sfx" "$kind" gcity bd --rig "$RIG_NAME" show "$r" --json
  expect_ok "read-mail-$sfx" "$kind" gcity mail inbox --json
  check "mail-intact-$sfx" "$kind" "inbox holds $m" log_contains "$STEP_LOG" "$m"
}

verify_manifest_after_migration() { # SUFFIX KIND
  local sfx="$1" kind="$2"
  verify_manifest_readonly "$sfx" "$kind"
  local o
  o="$(manifest_get open)"
  expect_ok "write-claim-open-$sfx" "$kind" gcity bd update "$o" --assignee=gate-worker --status=in_progress --json
  expect_ok "write-close-open-$sfx" "$kind" gcity bd close "$o" --json
  expect_ok "write-create-$sfx" "$kind" gcity bd create "gate post-migration" --json
  expect_ok "write-rig-create-$sfx" "$kind" gcity bd --rig "$RIG_NAME" create "gate rig post-migration" --json
  expect_ok "mail-send-$sfx" "$kind" gcity mail send --to human -s "gate-mail-post-migration" -m "after migrate"
}

# migrate_scopes: GATE_MIGRATE_CMD, when set, is the hotfix's own migration
# command (run in the city, e.g. "gc beads migrate --all --yes"). Otherwise the
# documented bd steps run per scope: `bd migrate schema`, then bare
# `bd migrate` to record the version (beads CHANGELOG 1.4.0 upgrade notes).
migrate_scopes() {
  if [[ -n "${GATE_MIGRATE_CMD:-}" ]]; then
    expect_ok "migrate-via-gc" required bash -c "cd '$CITY' && $GATE_MIGRATE_CMD"
    return
  fi
  local scope
  for scope in "$CITY" "$RIG"; do
    local name
    name="$(basename "$scope")"
    expect_ok "bd-migrate-schema-$name" required bash -c "cd '$scope' && bd migrate schema"
    expect_ok "bd-migrate-record-$name" observe bash -c "cd '$scope' && bd migrate"
  done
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
  local label_re="${label//./\\.}"

  use_tools "$GC_HOTFIX" "$bad" "$dolt"
  mkdir -p "$(dirname "$CITY")"
  expect_refused "gc-init-refuses-bd-$label" required "$GATE_GUARD_REGEX" \
    gc init --skip-provider-readiness --no-start --provider claude "$CITY"
  check "init-refusal-names-bd-$label" required "the refusal names the offending version" \
    grep -Eq -- "$label_re" "$STEP_LOG"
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
  check "start-refusal-names-bd-$label" required "the refusal names the offending version" \
    grep -Eq -- "$label_re" "$STEP_LOG"
  observe "gc-bd-list-under-bd-$label" gcity bd list --json
  observe "gc-doctor-under-bd-$label" gcity doctor --json --check-timeout 60s
  gc_stop_all "$CITY"
  finish "guard: gc(hotfix) refuses bd $label"
}

case "$mode" in
  drill) cmd_drill "${3:?bd version}" "${4:?dolt version}" "${5:?topology}" ;;
  upgrade) cmd_upgrade ;;
  guard) cmd_guard "${3:?old|fake}" ;;
  *)
    echo "unknown mode $mode" >&2
    exit 2
    ;;
esac
