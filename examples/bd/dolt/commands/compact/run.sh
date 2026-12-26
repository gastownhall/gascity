#!/bin/sh
# gc dolt compact — flatten Dolt commit history on managed databases.
#
# Why this exists: every bead mutation creates a Dolt commit. Over time
# this builds an enormous commit graph (thousands of commits/day on busy
# cities). The commit graph IS the storage cost — DOLT_GC alone cannot
# reclaim space when all commits are live history. Flattening squashes
# the graph into a single commit and lets the next DOLT_GC reclaim
# orphaned chunks.
#
# This command replaces the formula-based mol-dog-compactor that was
# routed to the dog pool. Per the formula's own ZFC-exemption notice,
# compaction requires SQL access (database/sql) that agents don't have.
# Running as an exec order gives us direct SQL access via the dolt CLI.
#
# Algorithm (flatten mode):
#   0. Version a dirty dolt_ignore in its own commit, so the flatten's -Am
#      cannot first-commit it (gc's read-only health probe registers its probe
#      table there and leaves the row uncommitted).
#   1. Pre-flight: record row counts and value hashes for all user tables and
#      require HEAD to remain stable across a bounded retry loop.
#   1a. Pin the stable pre-flight HEAD to a Dolt branch
#      (__gc_compact_preflight_<db>) BEFORE the mutating reset. Flatten
#      orphans that commit (the flatten commit's parent becomes the
#      gc-compact-base watermark, not the previous HEAD), and managed
#      auto-GC then collects it. Without the pin, DOLT_DIFF_STAT/DOLT_DIFF
#      against the recorded preflight hash fail with "target commit not
#      found" and operators cannot prove row preservation (hq 2026-09-17 /
#      ga-f5n). The pin is dropped only once post-flatten integrity passes,
#      just before full GC so GC can reclaim the orphaned graph; quarantine
#      and writer-race defer keep it. The same call moves the pre-reset
#      branch of step 3a to this HEAD, so one an earlier deferred run left
#      behind stops pinning that run's orphaned history.
#   2. Soft-reset to the history-provenance watermark (the gc-compact-base
#      tag; see "History protection" below); all data stays staged.
#   3. Commit everything as a single "compaction: flatten history" commit.
#   3a. When a writer moved HEAD between the pre-flight snapshot and the
#      reset, pin that pre-reset HEAD to __gc_compact_prereset_<db>. Flatten
#      orphans it just like the pre-flight commit, and it is the base of the
#      flatten-window proof in step 4a and in a later quarantine auto-clear.
#      It is pinned right after the flatten's HEAD probe, not before the
#      reset, because one more call before the reset would widen the window
#      in which a second writer's commit is absorbed into the flatten unseen,
#      and one before the probe the window in which a writer's commit is read
#      as the flatten's own. It is dropped with the pre-flight pin.
#   4. Re-check post-flatten row counts, table value hashes, and database
#      value hash. Row-count increases are treated as concurrent-writer
#      evidence and allowed to continue only when table and database value
#      hashes stay stable. Same-count table hash drift, table-list drift,
#      or row-count decrease without a proven concurrent writer is
#      quarantined before full GC.
#   4a. Local-verify HEAD-stability gate. The pre-flight stability loop cannot
#      close the residual window between its final HEAD check and the flatten,
#      nor the window during post-flatten verify, so a normal MVCC writer (the
#      beads/mail workload) can still commit inside the flatten window. That
#      legitimately adds rows and shifts value hashes versus the snapshot, which
#      otherwise looks identical to the ambiguous gain+drift corruption signal.
#      Quarantining that false positive blocks all future GC of the db and
#      starves DOLT_GC until host memory is exhausted. So, mirroring the remote-
#      push path's HEAD-stability defer, gain+drift, row-count-decrease,
#      same-count value-hash-drift, and the mixed INSERT+UPDATE of gain+drift
#      on some tables plus same-count hash drift on others are downgraded from
#      a blocking quarantine to a skip-and-retry-next-run ONLY when a concurrent
#      writer is proven. Busy databases produce that mixed signature on every
#      flatten (hq 2026-09-02 / ga-mku): append-only tables gain rows while
#      update-in-place tables keep their count and drift their hash. A writer
#      is proven (and distinguished from the flatten's OWN commit) when either
#      HEAD captured immediately before the mutating reset differs from the
#      stable pre-flight HEAD (a writer landed in the preflight->reset window,
#      before the flatten committed), or HEAD captured after verify moved past
#      the flatten's own commit (a writer landed during/after verify). All
#      other failures — and any of those signatures with a stable HEAD — still
#      quarantine. Probe failure leaves the race unproven and quarantines.
#   4b. Committed-root drift gate. When per-table verification passed but the
#      whole-database hash still drifted, DOLT_DIFF_STAT names the tables that
#      differ across the flatten. Drift is benign only when every named table
#      is either already verified or a table the -Am first-committed whose
#      content diff is added-only; anything else quarantines.
#   5. Run CALL DOLT_GC('--full', '--archive-level=0') to reclaim chunks orphaned
#      by the flatten.
#
# Remote push failures are recorded in compact-pending-push markers and do not
# fail local compaction. Later runs retry those markers before threshold skips,
# and unverified remote heads must become ancestry-verifiable before push.
# A push is reported as pushed (and its marker cleared) only after the remote-
# tracking ref is re-probed and matches the local tip; a zero exit whose tip did
# not move keeps the marker and fails the run. A marker older than
# GC_DOLT_COMPACT_PENDING_PUSH_MAX_AGE_SECS gets one final automatic retry and,
# if that does not clear it, a single operator alert (see
# ensure_remote_push_retry_fresh).
# A database marked .no-sync (same marker the sync and pull commands honor) has
# no remote phase at all: it is never fetched or pushed, never gets a
# pending-push marker, and an existing one is cleared so it cannot block flatten.
#
# History protection (#5958). The compactor protects history that may be
# shared through a Dolt remote and history from before it first saw the
# database. The watermark is a position, not an author: every commit after it
# is squashed, whichever city wrote it, so a database several cities write to
# is flattened for all of them when this city's managed runtime holds it or
# this city reaches it over loopback. An external endpoint on a non-loopback
# host is skipped before connecting (no flatten, no GC, no watermark); the
# managed runtime is compacted whatever GC_DOLT_HOST names it. See #7896.
#   * Shared-history guard: a database with ANY configured Dolt remote may share
#     its history with other clones (a team remote, bd's refs/dolt/data, a
#     federated city), so it is never flattened or force-pushed. It gets a bare
#     working-set CALL DOLT_GC('--archive-level=0') instead. .no-sync and
#     --skip-fetch do not bypass this; GC_DOLT_COMPACT_ALLOW_FEDERATED=1 does
#     (announced windows only). A pending-GC retry still runs its local
#     DOLT_GC --full but drops the deferred push; a pending-push marker is held
#     for operator review.
#   * Provenance watermark: the Dolt tag gc-compact-base, stamped the first time
#     the compactor sees a database (never under --dry-run). It goes on the root
#     commit when root's child is a "compaction: flatten history" commit (a
#     database this compactor already manages) or when the operator created
#     <data_dir>/<db>/.compact-full-history; otherwise on HEAD, so adopted or
#     pre-existing history is frozen. The flatten soft-resets to the tag, and
#     the threshold counts commits since the tag. A tag that is not an ancestor
#     of HEAD (rollback/restore to before the watermark) refuses the flatten
#     until an operator re-stamps or deletes it.
#
# Surgical mode (preserve recent N commits via interactive rebase) is
# intentionally not implemented; flatten is sufficient for bloat recovery
# and avoids the rebase-vs-concurrent-write hazards.
#
# Runs from the dolt pack's mol-dog-compactor order.
#
# Environment:
#   GC_CITY_PATH                          (required) — city root
#   GC_DOLT_PORT                          (required) — managed dolt port
#   GC_DOLT_HOST                          (default: 127.0.0.1)
#   GC_DOLT_USER                          (default: root)
#   GC_DOLT_PASSWORD                      (optional)
#   GC_DOLT_COMPACT_THRESHOLD_COMMITS
#     (default: 2000) — skip databases with fewer commits than this since
#                     the gc-compact-base watermark.
#   GC_DOLT_COMPACT_ALLOW_FEDERATED       (optional) — truthy (1, true, yes)
#                                         lifts the shared-history guard:
#                                         databases with configured remotes
#                                         are flattened and the rewritten
#                                         branch is FORCE-PUSHED to the
#                                         remote. Use only during a
#                                         compaction window announced to
#                                         every clone of that history.
#   GC_DOLT_COMPACT_CALL_TIMEOUT_SECS
#     (default: 1800) — wall-clock bound for each SQL CALL.
#   GC_DOLT_COMPACT_PUSH_TIMEOUT_SECS
#     (default: 120) — wall-clock bound for remote compare-and-push
#                     after local compaction. Push failures are recorded for
#                     repair but do not fail local compaction.
#   GC_DOLT_COMPACT_LIVE_PROBE_ATTEMPTS
#     (default: 3) — how many times the live-database gate asks the server
#                   for a rewritten database's HEAD before quarantining it.
#   GC_DOLT_COMPACT_LIVE_PROBE_DELAY_SECS
#     (default: 2) — seconds the live-database gate waits between those
#                   attempts.
#   GC_DOLT_RIG_LIST_TIMEOUT_SECS
#     (default: 30) — wall-clock bound for `gc rig list --json` rig
#                     discovery. Shared with the health command; the
#                     default lives in runtime.sh.
#   GC_DOLT_COMPACT_PENDING_PUSH_MAX_AGE_SECS
#     (default: 172800) — age past which a pending remote-push marker gets one
#                       final automatic retry. If that retry does not clear
#                       the marker the run fails and alerts the operator
#                       (subject to GC_DOLT_COMPACT_RENOTIFY_BACKSTOP_SECS);
#                       removing the marker or its .retry-state sidecar
#                       grants another automatic retry.
#   GC_DOLT_COMPACT_RENOTIFY_BACKSTOP_SECS
#     (default: 86400) — once a quarantine, pending-push, or pending-gc
#                       marker has mailed an alert for an unchanged reason,
#                       suppress repeat mail until this many seconds have
#                       elapsed since the last notification, then send
#                       exactly one more. Set to 0 to restore
#                       notify-once-per-reason-forever (the marker never
#                       re-mails on its own once a given reason has been
#                       reported, even if left unresolved indefinitely).
#   GC_DOLT_COMPACT_REMOTE               (optional) — remote to fetch/push.
#                                         Defaults to origin when present;
#                                         ambiguous multi-remote stores fail.
#   GC_DOLT_COMPACT_DRY_RUN              (optional) — when set, prints
#                                         what would happen but does not
#                                         execute any DOLT_RESET / COMMIT.
#   GC_DOLT_COMPACT_ONLY_DBS              (optional) — comma-separated list of
#                                         database names to compact. When set,
#                                         all other databases are skipped.
#   GC_DOLT_MANAGED_LOCAL                 (optional) — 1 for gc-managed local
#                                         runtime validation; 0 allows explicit
#                                         loopback host/port targets and skips
#                                         non-local external targets.
#   GC_DOLT_REFSPEC_<DB_UPPER>            (optional) — compact remote push
#                                         refspec in <local>:<remote> form.
#                                         DB name is uppercased with '-'
#                                         replaced by '_' to derive the env
#                                         key; DB names that differ only by
#                                         '-' vs '_' share that key.
#   GC_DOLT_COMPACT_BARE_GC               (optional) — when set to a truthy
#                                         value (1, true, yes — matching
#                                         the GC_DOLT_MANAGED_LOCAL style),
#                                         skip the commit-count threshold
#                                         AND the flatten/full-GC path
#                                         entirely, and run a bare
#                                         CALL DOLT_GC('--archive-level=0')
#                                         on each discovered database.
#                                         Decouples
#                                         the working-set GC pass (which
#                                         resets the NBS journal range
#                                         index that grows with write
#                                         churn) from the threshold-gated
#                                         flatten, so a memory-pressure
#                                         caller can run a short-cadence
#                                         GC without rewriting history.
#                                         Honors GC_DOLT_COMPACT_ONLY_DBS,
#                                         GC_DOLT_COMPACT_DRY_RUN, and the
#                                         per-db quarantine marker; does
#                                         NOT write pending-GC /
#                                         pending-push markers (those are
#                                         flatten-remediation state).
set -eu

: "${GC_CITY_PATH:?GC_CITY_PATH must be set}"

# CLI flags. The discovered-command bridge forwards `gc dolt compact` argv here
# with flag-parsing disabled, so this script owns its option parsing. Flags map
# onto the GC_DOLT_COMPACT_* environment defaults (and the gc_only mode) read
# below, giving operators a discoverable, sanctioned reclaim path without
# exporting environment variables. --help is intercepted by the bridge.
#   --gc-only          reclaim orphaned chunks via
#                      CALL DOLT_GC('--full', '--archive-level=0') on
#                      each database, bypassing the commit-count threshold and
#                      the flatten path — recovery for a database stranded below
#                      the threshold with orphaned oldgen archives.
#   --only-db <name>   restrict to the named database (repeatable, a repeat is
#                      ignored; augments GC_DOLT_COMPACT_ONLY_DBS).
#   --dry-run          print intended actions without mutating Dolt.
#   --force            run CALL DOLT_GC even on a database with live sessions
#                      connected, or when the live-session probe fails (see
#                      gc_live_session_gate). Deliberate operator use only.
#   --skip-fetch       bypass CALL DOLT_FETCH for every database (sets
#                      GC_DOLT_COMPACT_SKIP_FETCH=1) — opt-out for cities whose
#                      remote is uncredentialed, where the fetch would crash the
#                      managed dolt server. Compaction proceeds from the local
#                      source of truth and any remote push is deferred.

# disk_preflight grants pending-GC recovery under critical disk only to a
# selection made entirely with --only-db, so keep the scope the environment (or
# an order override) set before the flags below augment it.
only_dbs_env_input="${GC_DOLT_COMPACT_ONLY_DBS:-}"

# select_only_db NAME appends one --only-db name to GC_DOLT_COMPACT_ONLY_DBS. A
# repeated name is ignored, so one database selected twice is still a
# single-database selection.
select_only_db() {
  if [ -z "$1" ]; then
    printf 'compact: --only-db requires a database name\n' >&2
    exit 2
  fi
  case ",${GC_DOLT_COMPACT_ONLY_DBS:-}," in
    *,"$1",*)
      ;;
    ,,)
      GC_DOLT_COMPACT_ONLY_DBS="$1"
      ;;
    *)
      GC_DOLT_COMPACT_ONLY_DBS="${GC_DOLT_COMPACT_ONLY_DBS},$1"
      ;;
  esac
}

gc_only=0
force_gc=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --force)
      force_gc=1
      shift
      ;;
    --gc-only)
      gc_only=1
      shift
      ;;
    --only-db)
      if [ "$#" -lt 2 ]; then
        printf 'compact: --only-db requires a database name\n' >&2
        exit 2
      fi
      select_only_db "$2"
      shift 2
      ;;
    --only-db=*)
      select_only_db "${1#--only-db=}"
      shift
      ;;
    --dry-run)
      GC_DOLT_COMPACT_DRY_RUN=1
      shift
      ;;
    --skip-fetch)
      GC_DOLT_COMPACT_SKIP_FETCH=1
      shift
      ;;
    --)
      shift
      break
      ;;
    -*)
      printf 'compact: unknown flag %s (supported: --gc-only, --only-db <name>, --dry-run, --skip-fetch, --force)\n' "$1" >&2
      exit 2
      ;;
    *)
      printf 'compact: unexpected argument %s\n' "$1" >&2
      exit 2
      ;;
  esac
done

: "${GC_DOLT_PORT:=}"
gc_dolt_port_input="$GC_DOLT_PORT"
gc_dolt_host_input="${GC_DOLT_HOST:-}"

compact_dolt_host_is_local() (
  compact_host=$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')
  case "$compact_host" in
    ''|localhost|0.0.0.0|::1|::|'[::1]'|'[::]')
      return 0
      ;;
    127.*.*.*)
      IFS=.
      set -- $compact_host
      [ "$#" -eq 4 ] || return 1
      [ "$1" = "127" ] || return 1
      for compact_octet in "$2" "$3" "$4"; do
        case "$compact_octet" in
          ''|*[!0-9]*)
            return 1
            ;;
        esac
        [ "$compact_octet" -le 255 ] 2>/dev/null || return 1
      done
      return 0
      ;;
  esac
  return 1
)

explicit_external_local_dolt=0
case "${GC_DOLT_MANAGED_LOCAL:-}" in
  0|false|FALSE|no|NO)
    if [ -z "$gc_dolt_port_input" ]; then
      printf 'compact: managed local Dolt runtime is not applicable and GC_DOLT_PORT is empty — skip\n'
      exit 0
    fi
    if compact_dolt_host_is_local "$gc_dolt_host_input"; then
      GC_DOLT_PORT="$gc_dolt_port_input"
      explicit_external_local_dolt=1
    else
      printf 'compact: GC_DOLT_HOST=%s is not a local Dolt compaction target — skip\n' \
        "$gc_dolt_host_input"
      exit 0
    fi
    ;;
esac

PACK_DIR="${GC_PACK_DIR:-$(unset CDPATH; cd -- "$(dirname "$0")/.." && pwd)}"
# shellcheck disable=SC1091
. "$PACK_DIR/assets/scripts/runtime.sh"
# shellcheck disable=SC1091
. "$PACK_DIR/assets/scripts/compact-gain-drift-proof.sh"

if [ "${GC_DOLT_MANAGED_LOCAL:-}" = "1" ]; then
  managed_port=$(managed_runtime_port "$DOLT_STATE_FILE" "$DOLT_DATA_DIR" || true)
  if [ -n "$managed_port" ]; then
    if [ -n "$gc_dolt_port_input" ] && [ "$gc_dolt_port_input" != "$managed_port" ]; then
      printf 'compact: GC_DOLT_PORT=%s does not match managed runtime port=%s for data_dir=%s — skip\n' \
        "$gc_dolt_port_input" "$managed_port" "$DOLT_DATA_DIR"
      exit 0
    fi
    GC_DOLT_PORT="$managed_port"
  elif [ -z "$gc_dolt_port_input" ]; then
    printf 'compact: managed local Dolt runtime is not active for data_dir=%s — skip\n' \
      "$DOLT_DATA_DIR"
    exit 0
  else
    GC_DOLT_PORT="$gc_dolt_port_input"
  fi
elif [ "$explicit_external_local_dolt" = "1" ]; then
  :
elif [ -n "$gc_dolt_port_input" ]; then
  if ! compact_dolt_host_is_local "$gc_dolt_host_input"; then
    printf 'compact: GC_DOLT_HOST=%s is not a local managed Dolt host — skip\n' \
      "$gc_dolt_host_input"
    exit 0
  fi
  managed_port=$(managed_runtime_port "$DOLT_STATE_FILE" "$DOLT_DATA_DIR" || true)
  if [ -z "$managed_port" ] || [ "$gc_dolt_port_input" != "$managed_port" ]; then
    printf 'compact: GC_DOLT_PORT=%s does not match managed runtime port=%s for data_dir=%s — skip\n' \
      "$gc_dolt_port_input" "${managed_port:-<inactive>}" "$DOLT_DATA_DIR"
    exit 0
  fi
  GC_DOLT_PORT="$managed_port"
elif [ -z "$gc_dolt_port_input" ]; then
  managed_port=$(managed_runtime_port "$DOLT_STATE_FILE" "$DOLT_DATA_DIR" || true)
  if [ -z "$managed_port" ]; then
    printf 'compact: managed local Dolt runtime is not active for data_dir=%s — skip\n' \
      "$DOLT_DATA_DIR"
    exit 0
  fi
  GC_DOLT_PORT="$managed_port"
fi

: "${GC_DOLT_PORT:?GC_DOLT_PORT must be set}"
: "${GC_DOLT_USER:=root}"

host="${GC_DOLT_HOST:-127.0.0.1}"
threshold_commits="${GC_DOLT_COMPACT_THRESHOLD_COMMITS:-2000}"
call_timeout="${GC_DOLT_COMPACT_CALL_TIMEOUT_SECS:-1800}"
# Caps the live-session probe before CALL DOLT_GC; matches
# cleanupLiveSessionProbeTimeout in cmd/gc/dolt_cleanup_drop.go.
live_session_probe_timeout=2
push_timeout="${GC_DOLT_COMPACT_PUSH_TIMEOUT_SECS:-120}"
live_probe_attempts="${GC_DOLT_COMPACT_LIVE_PROBE_ATTEMPTS:-3}"
live_probe_delay="${GC_DOLT_COMPACT_LIVE_PROBE_DELAY_SECS:-2}"
pending_push_max_age_secs="${GC_DOLT_COMPACT_PENDING_PUSH_MAX_AGE_SECS:-172800}"
compact_renotify_backstop_secs="${GC_DOLT_COMPACT_RENOTIFY_BACKSTOP_SECS:-86400}"
compact_remote="${GC_DOLT_COMPACT_REMOTE:-}"
dry_run="${GC_DOLT_COMPACT_DRY_RUN:-}"
only_dbs="${GC_DOLT_COMPACT_ONLY_DBS:-}"
pending_gc_recovery_only=0
disk_critical=0
disk_critical_reason=""
disk_held_scopes=""
compact_gc_ran=0
recovery_marker_gone_hold="pending-GC marker disappeared, recovery-only run held other work"
bare_gc_input="${GC_DOLT_COMPACT_BARE_GC:-}"
skip_fetch_input="${GC_DOLT_COMPACT_SKIP_FETCH:-}"
allow_federated_input="${GC_DOLT_COMPACT_ALLOW_FEDERATED:-}"
skip_fetch_dbs="${GC_DOLT_COMPACT_SKIP_FETCH_DBS:-}"
compact_alert_to="${GC_DOLT_COMPACT_ALERT_TO:-mayor}"
case "$bare_gc_input" in
  ''|0|false|FALSE|no|NO)
    bare_gc=0
    ;;
  1|true|TRUE|yes|YES)
    bare_gc=1
    ;;
  *)
    printf 'compact: invalid GC_DOLT_COMPACT_BARE_GC=%s (must be 1/true/yes or 0/false/no)\n' \
      "$bare_gc_input" >&2
    exit 2
    ;;
esac

case "$skip_fetch_input" in
  ''|0|false|FALSE|no|NO)
    skip_fetch=0
    ;;
  1|true|TRUE|yes|YES)
    skip_fetch=1
    ;;
  *)
    printf 'compact: invalid GC_DOLT_COMPACT_SKIP_FETCH=%s (must be 1/true/yes or 0/false/no)\n' \
      "$skip_fetch_input" >&2
    exit 2
    ;;
esac

case "$allow_federated_input" in
  ''|0|false|FALSE|no|NO)
    allow_federated=0
    ;;
  1|true|TRUE|yes|YES)
    allow_federated=1
    ;;
  *)
    printf 'compact: invalid GC_DOLT_COMPACT_ALLOW_FEDERATED=%s (must be 1/true/yes or 0/false/no)\n' \
      "$allow_federated_input" >&2
    exit 2
    ;;
esac

if [ "$gc_only" = "1" ] && [ "$bare_gc" = "1" ]; then
  printf 'compact: --gc-only cannot be combined with bare GC (GC_DOLT_COMPACT_BARE_GC) — choose one reclaim mode\n' >&2
  exit 2
fi

case "$threshold_commits" in
  ''|*[!0-9]*)
    printf 'compact: invalid GC_DOLT_COMPACT_THRESHOLD_COMMITS=%s (must be a non-negative integer)\n' \
      "$threshold_commits" >&2
    exit 2
    ;;
esac

case "$call_timeout" in
  ''|*[!0-9]*|0)
    printf 'compact: invalid GC_DOLT_COMPACT_CALL_TIMEOUT_SECS=%s (must be a positive integer)\n' \
      "$call_timeout" >&2
    exit 2
    ;;
esac

case "$push_timeout" in
  ''|*[!0-9]*|0)
    printf 'compact: invalid GC_DOLT_COMPACT_PUSH_TIMEOUT_SECS=%s (must be a positive integer)\n' \
      "$push_timeout" >&2
    exit 2
    ;;
esac

# live_probe_setting NAME VALUE MIN RULE validates a live-probe setting and
# leaves it in live_probe_setting_value without leading zeros, so 08 reads as
# decimal. A value with more than nine digits is refused so the retry
# arithmetic cannot overflow.
live_probe_setting() {
  live_probe_setting_value=$(printf '%s' "$2" | sed 's/^0*//')
  case "$2" in
    ''|*[!0-9]*) live_probe_setting_value=invalid ;;
  esac
  [ -n "$live_probe_setting_value" ] || live_probe_setting_value=0
  if [ "$live_probe_setting_value" = invalid ] || [ "${#live_probe_setting_value}" -gt 9 ] ||
    [ "$live_probe_setting_value" -lt "$3" ]; then
    printf 'compact: invalid %s=%s (%s)\n' "$1" "$2" "$4" >&2
    exit 2
  fi
}

live_probe_setting GC_DOLT_COMPACT_LIVE_PROBE_ATTEMPTS "$live_probe_attempts" 1 "must be a positive integer"
live_probe_attempts="$live_probe_setting_value"
live_probe_setting GC_DOLT_COMPACT_LIVE_PROBE_DELAY_SECS "$live_probe_delay" 0 "must be a non-negative integer"
live_probe_delay="$live_probe_setting_value"

# The live-database probe is a single cheap SELECT, so it gets at most 30s even
# when the per-call ceiling is the GC-sized default. The comparison runs on the
# value without leading zeros and only when it has at most two digits, so a long
# call timeout can never overflow the shell's arithmetic.
live_probe_timeout=30
_live_probe_call_timeout=$(printf '%s' "$call_timeout" | sed 's/^0*//')
if [ -n "$_live_probe_call_timeout" ] && [ "${#_live_probe_call_timeout}" -le 2 ] &&
  [ "$_live_probe_call_timeout" -lt 30 ]; then
  live_probe_timeout="$_live_probe_call_timeout"
fi

case "$GC_DOLT_RIG_LIST_TIMEOUT_SECS" in
  ''|*[!0-9]*|0)
    printf 'compact: invalid GC_DOLT_RIG_LIST_TIMEOUT_SECS=%s (must be a positive integer)\n' \
      "$GC_DOLT_RIG_LIST_TIMEOUT_SECS" >&2
    exit 2
    ;;
esac

case "$pending_push_max_age_secs" in
  ''|*[!0-9]*)
    printf 'compact: invalid GC_DOLT_COMPACT_PENDING_PUSH_MAX_AGE_SECS=%s (must be a non-negative integer)\n' \
      "$pending_push_max_age_secs" >&2
    exit 2
    ;;
esac

case "$compact_renotify_backstop_secs" in
  ''|*[!0-9]*)
    printf 'compact: invalid GC_DOLT_COMPACT_RENOTIFY_BACKSTOP_SECS=%s (must be a non-negative integer)\n' \
      "$compact_renotify_backstop_secs" >&2
    exit 2
    ;;
esac

case "$compact_remote" in
  ''|[A-Za-z0-9_.-]*)
    case "$compact_remote" in
      *[!A-Za-z0-9_.-]*)
        printf 'compact: invalid GC_DOLT_COMPACT_REMOTE=%s\n' "$compact_remote" >&2
        exit 2
        ;;
    esac
    ;;
  *)
    printf 'compact: invalid GC_DOLT_COMPACT_REMOTE=%s\n' "$compact_remote" >&2
    exit 2
    ;;
esac

# Cross-city flock keyed on host:port so concurrent compactions on the
# same Dolt server don't interleave. Compaction holds open transactions
# and a second compactor running concurrently would race on the
# graph-rewrite step.
lock_host=$(printf '%s' "$host" | tr '[:upper:]' '[:lower:]' | sed 's/^\[\(.*\)\]$/\1/')
if compact_dolt_host_is_local "$lock_host"; then
  # Deliberately collapse loopback aliases; over-serializing local endpoints is
  # safer than allowing two compaction jobs to interleave on one local runtime.
  lock_host="127.0.0.1"
fi
lock_key=$(printf '%s-%s' "$lock_host" "$GC_DOLT_PORT" | tr -c 'A-Za-z0-9_.-' '-')
lock_root="/tmp/gc-dolt-compact"
old_umask=$(umask)
umask 077
mkdir -p "$lock_root" || {
  umask "$old_umask"
  printf 'compact: unable to create lock directory %s\n' "$lock_root" >&2
  exit 1
}
umask "$old_umask"
chmod 700 "$lock_root" 2>/dev/null || {
  printf 'compact: unable to secure lock directory %s\n' "$lock_root" >&2
  exit 1
}
lock_path="$lock_root/${lock_key}.lock"
lock_dir="$lock_root/${lock_key}.dir"
lock_pid_path="$lock_dir/pid"
lock_cmd_path="$lock_dir/cmd"
pending_gc_dir="$PACK_STATE_DIR/compact-pending-gc"
pending_push_dir="$PACK_STATE_DIR/compact-pending-push"
pending_push_backup_dir="$PACK_STATE_DIR/compact-pending-push-backup"
quarantine_dir="$PACK_STATE_DIR/compact-quarantine"
notify_state_root="$PACK_STATE_DIR/compact-notify-state"

# DB discovery uses rig metadata.json files first (authoritative), with a
# filesystem-scan fallback when gc itself is unavailable.
#
# The rig-list bound must absorb a slow-but-healthy gc on a busy host
# (~16s observed): the fallback scan only sees the city directory, so a
# premature timeout silently drops every external rig database from
# compaction (gascity#2740). The default lives in runtime.sh, shared with
# the health command.
rig_list_timeout="$GC_DOLT_RIG_LIST_TIMEOUT_SECS"
metadata_files() {
  printf '%s\n' "$GC_CITY_PATH/.beads/metadata.json"
  if command -v gc >/dev/null 2>&1; then
    if rig_json=$(run_bounded "$rig_list_timeout" gc rig list --json 2>/dev/null); then
      rig_paths=$(printf '%s\n' "$rig_json" \
        | if command -v jq >/dev/null 2>&1; then
            jq -r '.rigs[].path' 2>/dev/null
          else
            grep '"path"' | sed 's/.*"path": *"//;s/".*//'
          fi) || true
      if [ -n "$rig_paths" ]; then
        printf '%s\n' "$rig_paths" | while IFS= read -r p; do
          [ -n "$p" ] && printf '%s\n' "$p/.beads/metadata.json"
        done
        return
      fi
    else
      rig_status=$?
      if [ "$rig_status" -eq 124 ]; then
        printf 'compact: gc rig list timed out after %ss; falling back to local filesystem metadata scan\n' "$rig_list_timeout" >&2
      else
        printf 'compact: gc rig list failed rc=%s; falling back to local filesystem metadata scan\n' "$rig_status" >&2
      fi
    fi
  fi
  find "$GC_CITY_PATH" \
    \( -path "$GC_CITY_PATH/.gc" -o -path "$GC_CITY_PATH/.git" \) -prune -o \
    -path '*/.beads/metadata.json' -print 2>/dev/null || true
}

metadata_db() {
  meta="$1"
  db=""
  if [ ! -f "$meta" ]; then
    printf '%s\n' "beads"
    return 0
  fi
  if command -v jq >/dev/null 2>&1; then
    db=$(jq -r '.dolt_database // empty' "$meta" 2>/dev/null || true)
  else
    db=$(grep -o '"dolt_database"[[:space:]]*:[[:space:]]*"[^"]*"' "$meta" 2>/dev/null \
      | sed 's/.*: *"//;s/"$//' || true)
  fi
  if [ -z "$db" ]; then
    db="beads"
  fi
  printf '%s\n' "$db"
}

valid_database_name() {
  name="$1"
  case "$name" in
    [A-Za-z0-9_]*)
      case "$name" in
        *[!A-Za-z0-9_-]*) return 1 ;;
        *) return 0 ;;
      esac
      ;;
    *) return 1 ;;
  esac
}

valid_table_name() {
  valid_database_name "$1"
}

valid_remote_name() {
  remote_candidate="$1"
  case "$remote_candidate" in
    [A-Za-z0-9_.-]*)
      case "$remote_candidate" in
        *[!A-Za-z0-9_.-]*) return 1 ;;
        *) return 0 ;;
      esac
      ;;
    *) return 1 ;;
  esac
}

valid_branch_name() {
  branch_candidate="$1"
  case "$branch_candidate" in
    -*|.*|*..*|*@{*) return 1 ;;
    [A-Za-z0-9_.-]*)
      case "$branch_candidate" in
        *[!A-Za-z0-9_./-]*) return 1 ;;
        *) return 0 ;;
      esac
      ;;
    *) return 1 ;;
  esac
}

# preflight_evidence_ref DB — Dolt branch that keeps the pre-flight HEAD
# reachable across flatten + auto-GC. Name is ASCII-safe: valid_database_name
# already rejects anything outside [A-Za-z0-9_-].
preflight_evidence_ref() {
  _pe_db="$1"
  valid_database_name "$_pe_db" || return 1
  printf '__gc_compact_preflight_%s' "$_pe_db"
}

# pin_preflight_evidence DB HEAD — force-create the evidence branch at HEAD
# before flatten. Fail closed: flattening without a pin is how the preflight
# commit becomes unreviewable. The same call points the pre-reset evidence
# branch at HEAD too: a writer-race defer keeps that branch on its own run's
# pre-reset commit, and left there it would hold that run's orphaned history
# through every later full GC until an integrity pass or auto-clear dropped
# it. At HEAD it holds nothing the preflight branch does not, and
# pin_prereset_evidence moves it to this run's pre-reset commit if a writer
# moves HEAD before the reset.
pin_preflight_evidence() {
  _pe_db="$1"
  _pe_head="$2"
  case "$_pe_head" in
    ''|*[!A-Za-z0-9]*)
      printf 'compact: db=%s preflight HEAD %s is not a pin-able commit id — aborting before flatten\n' \
        "$_pe_db" "${_pe_head:-<empty>}" >&2
      return 1
      ;;
  esac
  flatten_preflight_ref=$(preflight_evidence_ref "$_pe_db") || {
    printf 'compact: db=%s cannot derive preflight evidence branch name — aborting before flatten\n' \
      "$_pe_db" >&2
    return 1
  }
  valid_branch_name "$flatten_preflight_ref" || {
    printf 'compact: db=%s preflight evidence branch %s is not a valid branch name — aborting before flatten\n' \
      "$_pe_db" "$flatten_preflight_ref" >&2
    flatten_preflight_ref=""
    return 1
  }
  if ! _pe_prereset_ref=$(prereset_evidence_ref "$_pe_db") || ! valid_branch_name "$_pe_prereset_ref"; then
    printf 'compact: db=%s cannot derive a valid pre-reset evidence branch name — aborting before flatten\n' \
      "$_pe_db" >&2
    flatten_preflight_ref=""
    return 1
  fi
  _pe_err=$(mktemp)
  if ! dolt_query "$_pe_db" \
    "CALL DOLT_BRANCH('-f', '$flatten_preflight_ref', '$_pe_head'); CALL DOLT_BRANCH('-f', '$_pe_prereset_ref', '$_pe_head')" \
    >/dev/null 2>"$_pe_err"; then
    printf 'compact: db=%s failed to pin preflight HEAD=%s at branches %s and %s — aborting before flatten so evidence stays reachable\n' \
      "$_pe_db" "$_pe_head" "$flatten_preflight_ref" "$_pe_prereset_ref" >&2
    emit_error_file "$_pe_db" "$_pe_err"
    rm -f "$_pe_err"
    flatten_preflight_ref=""
    return 1
  fi
  rm -f "$_pe_err"
  printf 'compact: db=%s pinned preflight HEAD=%s at branch %s so flatten cannot GC the evidence commit, and moved pre-reset branch %s there\n' \
    "$_pe_db" "$_pe_head" "$flatten_preflight_ref" "$_pe_prereset_ref"
  return 0
}

# prereset_evidence_ref DB — Dolt branch that keeps the pre-reset HEAD a
# writer committed after the pre-flight snapshot reachable across flatten +
# auto-GC. Without such a writer it points at the pre-flight HEAD
# (pin_preflight_evidence). Named like preflight_evidence_ref under its own
# prefix, so it cannot collide with any database's preflight ref.
prereset_evidence_ref() {
  _pr_db="$1"
  valid_database_name "$_pr_db" || return 1
  printf '__gc_compact_prereset_%s' "$_pr_db"
}

# pin_prereset_evidence DB HEAD — force-create the pre-reset evidence branch at
# HEAD, the pre-reset commit of a writer that landed after the pre-flight
# snapshot, and set flatten_pre_reset_ref to it. The flatten orphans that
# commit just as it orphans the pre-flight commit, and it is the base of the
# flatten-window proof (resolve_flatten_proof_base) in this run and in a later
# quarantine auto-clear (#6245). It runs after the flatten, so a failure
# cannot abort anything: it logs, leaves flatten_pre_reset_ref empty and
# returns 1, and the proofs fall back to the raw hash, failing closed once
# auto-GC collects it.
pin_prereset_evidence() {
  _pp_db="$1"
  _pp_head="$2"
  flatten_pre_reset_ref=""
  case "$_pp_head" in ''|*[!A-Za-z0-9]*) return 1 ;; esac
  _pp_ref=$(prereset_evidence_ref "$_pp_db") || return 1
  valid_branch_name "$_pp_ref" || return 1
  _pp_err=$(mktemp)
  if ! dolt_query "$_pp_db" \
    "CALL DOLT_BRANCH('-f', '$_pp_ref', '$_pp_head')" \
    >/dev/null 2>"$_pp_err"; then
    printf 'compact: db=%s failed to pin pre-reset HEAD=%s at branch %s — flatten-window proofs fall back to the raw hash, which auto-GC can collect\n' \
      "$_pp_db" "$_pp_head" "$_pp_ref" >&2
    emit_error_file "$_pp_db" "$_pp_err"
    rm -f "$_pp_err"
    return 1
  fi
  rm -f "$_pp_err"
  flatten_pre_reset_ref="$_pp_ref"
  printf 'compact: db=%s pinned pre-reset HEAD=%s at branch %s so auto-GC cannot collect the flatten-window proof base\n' \
    "$_pp_db" "$_pp_head" "$_pp_ref"
  return 0
}

# unpin_preflight_evidence DB — drop the evidence branches, the pre-flight
# pin and the pre-reset pin, once preservation is proven (post-flatten
# integrity passed, or a quarantine auto-clear proved it), ahead of full GC so
# GC can reclaim the orphaned graph. The pre-reset branch is dropped even when
# this run did not pin it: a run that deferred on a writer race keeps its
# pins until a later flatten moves them (pin_preflight_evidence) or a later
# proven run drops them. Best-effort: a missing branch must not fail the
# compact run.
unpin_preflight_evidence() {
  _ue_db="$1"
  for _ue_ref in "$(preflight_evidence_ref "$_ue_db" || true)" "$(prereset_evidence_ref "$_ue_db" || true)"; do
    if [ -z "$_ue_ref" ] || ! valid_branch_name "$_ue_ref"; then
      continue
    fi
    _ue_err=$(mktemp)
    dolt_query "$_ue_db" "CALL DOLT_BRANCH('-D', '$_ue_ref')" \
      >/dev/null 2>"$_ue_err" || true
    rm -f "$_ue_err"
  done
  return 0
}

# preflight_diff_from HEAD — prefer the pinned evidence branch for
# DOLT_DIFF / DOLT_DIFF_STAT so proofs survive flatten even if the raw
# commit hash has already dropped out of dolt_log.
preflight_diff_from() {
  if [ -n "${flatten_preflight_ref:-}" ]; then
    printf '%s' "$flatten_preflight_ref"
  else
    printf '%s' "$1"
  fi
}

refspec_env_value() {
  db="$1"
  valid_database_name "$db" || return 1
  key=$(printf '%s' "$db" | tr 'a-z-' 'A-Z_')
  case "$key" in
    *[!A-Z0-9_]*) return 0 ;;
  esac
  eval "printf '%s' \"\${GC_DOLT_REFSPEC_$key:-}\""
}

refspec_parts() {
  rs="$1"
  case "$rs" in
    *:*)
      local_branch=${rs%%:*}
      remote_branch=${rs#*:}
      ;;
    *)
      local_branch="$rs"
      remote_branch="$rs"
      ;;
  esac
  [ -z "$local_branch" ] && return 1
  [ -z "$remote_branch" ] && return 1
  valid_branch_name "$local_branch" || return 1
  valid_branch_name "$remote_branch" || return 1
  printf '%s\n%s\n' "$local_branch" "$remote_branch"
}

warn_refspec_fallback() {
  printf 'compact: db=%s WARN: active branch unresolved; falling back to main\n' "$1" >&2
}

is_system_database() {
  system_candidate=$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')
  case "$system_candidate" in
    information_schema|mysql|dolt_cluster|performance_schema|sys|__gc_probe) return 0 ;;
    *) return 1 ;;
  esac
}

emit_database_name() {
  db="$1"
  if ! valid_database_name "$db"; then
    printf 'compact: db=%s invalid database name — skip\n' "$db" >&2
    return 0
  fi
  if is_system_database "$db"; then
    printf 'compact: db=%s system database — skip\n' "$db" >&2
    return 0
  fi
  printf '%s\n' "$db"
}

# Scope endpoints. Discovery collects a database name from every scope's
# metadata.json, but this run compacts exactly one server: $host:$GC_DOLT_PORT.
# A rig pinned to another Dolt endpoint (`gc rig set-endpoint --external` or
# --self, [[rigs]] dolt_host/dolt_port, or bd's own binding to a remote host)
# keeps its database there, not here. Asking this server for it fails with
# Error 1049, and a same-named database this server does hold is not that
# rig's store. Such scopes are skipped, as a non-local GC_DOLT_HOST skips the
# whole run: gc never compacts a server it does not manage. The test below is
# compact's own approximation of the endpoint policy that `gc dolt cleanup`
# (rigSharesResolvedDoltServer in cmd/gc) and
# contract.ResolveDoltConnectionTarget apply, not the same rule;
# scope_pinned_endpoint lists where it differs. See gascity#7994.

# compact_unknown_endpoint stands in for the endpoint of a scope whose
# config.yaml cannot be read.
compact_unknown_endpoint='<unknown>'

# compact_same_dolt_host A B — succeed when A and B name the same Dolt host:
# both loopback or unspecified spellings, or equal ignoring case.
compact_same_dolt_host() {
  if compact_dolt_host_is_local "$1" && compact_dolt_host_is_local "$2"; then
    return 0
  fi
  [ "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" = "$(printf '%s' "$2" | tr '[:upper:]' '[:lower:]')" ]
}

# scope_pinned_endpoint META — print the endpoint of the Dolt server that the
# scope owning META is pinned to, when that server is not this run's target.
# Print nothing when the scope follows the city endpoint. The evidence:
#   1. gc's pin, gc.endpoint_origin=explicit in config.yaml: its dolt.socket,
#      or dolt.host (default 127.0.0.1) and dolt.port. The pin names this
#      target only when the port matches and the host is the same.
#   2. No gc.endpoint_origin, so gc never claimed the scope: a legacy
#      config.yaml dolt.socket or dolt.host, else bd's dolt_server_host
#      binding in metadata.json. A loopback host follows the city on any port,
#      since it may be a stale copy of gc's own server. Any other host counts
#      unless it is the target's host with the target's port or no port.
# A socket always counts: this run reaches its target over TCP and cannot
# tell which server owns a socket. Every other origin follows the city
# endpoint, and so does the city's scope.
# A config.yaml that cannot be read leaves the endpoint unknown: warn and
# print $compact_unknown_endpoint, so the scope is skipped like a pinned one
# rather than risk compacting a same-named copy, and set -e does not end the
# whole run on one rig's file.
#
# The Go side draws these lines differently. `gc dolt cleanup` compares only
# the resolved port, where this also compares hosts. The resolver treats a
# loopback legacy host on another port as an explicit pin and honors bd's
# binding to one, where this lets both follow. It lets a legacy socket that
# mirrors a city_canonical city's own socket follow the city, where this
# skips every socket. It also reads dolt_mode and sends a proxied-server
# scope to the server bd's sidecar names; compact reads neither, so such a
# scope follows the city here unless it carries a pin (help.md lists it among
# the shapes compact does not yet recognize). bindingNamesForeignServer
# ignores a bd binding's port, where this also skips the target's host on
# another port.
scope_pinned_endpoint() {
  _spe_scope=$(dirname "$(dirname "$1")")
  [ "$_spe_scope" = "$GC_CITY_PATH" ] && return 0
  _spe_cfg="$(dirname "$1")/config.yaml"
  if ! _spe_origin=$(beads_config_value "$_spe_cfg" gc.endpoint_origin); then
    printf 'compact: scope=%s WARN: cannot read %s, so its Dolt endpoint is unknown\n' \
      "$_spe_scope" "$_spe_cfg" >&2
    printf '%s\n' "$compact_unknown_endpoint"
    return 0
  fi
  case "$_spe_origin" in
    explicit|'') ;;
    *) return 0 ;;
  esac
  _spe_socket=$(beads_config_value "$_spe_cfg" dolt.socket)
  if [ -n "$_spe_socket" ]; then
    printf 'unix:%s\n' "$_spe_socket"
    return 0
  fi
  _spe_host=$(beads_config_value "$_spe_cfg" dolt.host)
  _spe_port=$(beads_config_value "$_spe_cfg" dolt.port)
  if [ "$_spe_origin" = explicit ]; then
    [ -n "$_spe_host" ] || _spe_host="127.0.0.1"
    if [ "$_spe_port" = "$GC_DOLT_PORT" ] && compact_same_dolt_host "$_spe_host" "$host"; then
      return 0
    fi
  else
    if [ -z "$_spe_host" ]; then
      _spe_host=$(read_runtime_state_string "$1" dolt_server_host)
      _spe_port=$(read_runtime_state_number "$1" dolt_server_port)
    fi
    [ -n "$_spe_host" ] || return 0
    compact_dolt_host_is_local "$_spe_host" && return 0
    if compact_same_dolt_host "$_spe_host" "$host"; then
      case "$_spe_port" in
        ''|"$GC_DOLT_PORT") return 0 ;;
      esac
    fi
  fi
  printf '%s:%s\n' "$_spe_host" "${_spe_port:-<unset>}"
  return 0
}

# compact_endpoint_doubt ENDPOINT — print why ENDPOINT, a pinned endpoint as
# scope_pinned_endpoint prints it, may still lead to this run's target: a
# socket may be this server's, and another port on this run's host may be a
# stale record of it. Print nothing when ENDPOINT names another host.
compact_endpoint_doubt() {
  case "$1" in
    unix:*)
      printf 'a Unix socket that may belong to this server\n'
      return 0
      ;;
  esac
  if compact_same_dolt_host "${1%:*}" "$host"; then
    printf 'another port on this host and may be stale\n'
  fi
  return 0
}

# emit_scope_database_name META DB — emit DB unless the scope owning META is
# pinned to another Dolt endpoint or its endpoint is unknown. Such a scope is
# logged and its claim on the name recorded, so the server-side passes can
# tell its same-named copy apart from a database this server owns.
emit_scope_database_name() {
  _esd_endpoint=$(scope_pinned_endpoint "$1")
  if [ -z "$_esd_endpoint" ]; then
    if valid_database_name "$2"; then
      case "$compact_target_dbs" in
        *" $2 "*) ;;
        *) compact_target_dbs="$compact_target_dbs$2 " ;;
      esac
    fi
    emit_database_name "$2"
    return 0
  fi
  _esd_scope=$(dirname "$(dirname "$1")")
  if [ "$_esd_endpoint" = "$compact_unknown_endpoint" ]; then
    printf 'compact: db=%s scope=%s has an unknown Dolt endpoint, which may not be this compaction target %s:%s — skip\n' \
      "$2" "$_esd_scope" "$host" "$GC_DOLT_PORT" >&2
  else
    printf 'compact: db=%s scope=%s is pinned to Dolt endpoint %s, not this compaction target %s:%s — skip\n' \
      "$2" "$_esd_scope" "$_esd_endpoint" "$host" "$GC_DOLT_PORT" >&2
  fi
  valid_database_name "$2" || return 0
  compact_pinned_dbs="$compact_pinned_dbs$2$compact_tab$_esd_scope$compact_tab$_esd_endpoint
"
}

# emit_server_database_name DB [PATH] — emit a database this server holds (a
# data-dir entry at PATH) or one named by --only-db, unless only pinned or
# unknown-endpoint scopes claim its name. Then it is not, or may not be, their
# store: warn and skip it. A scope pinned to a socket, or to another port on
# this host, may still keep its live store here: the socket may be this
# server's, and the port may be stale, as bd's binding is once gc's server
# restarts on a new one. Then the warning says to check before dropping the
# database rather than calling it a copy.
emit_server_database_name() {
  case "$compact_target_dbs" in
    *" $1 "*)
      emit_database_name "$1"
      return 0
      ;;
  esac
  _esn_claim=$(printf '%s' "$compact_pinned_dbs" | awk -F '\t' -v db="$1" '$1 == db { print $2 "\t" $3; exit }')
  if [ -z "$_esn_claim" ]; then
    emit_database_name "$1"
    return 0
  fi
  _esn_scope=${_esn_claim%%"$compact_tab"*}
  _esn_endpoint=${_esn_claim#*"$compact_tab"}
  if [ "$_esn_endpoint" = "$compact_unknown_endpoint" ]; then
    if [ -n "${2:-}" ]; then
      printf 'compact: db=%s WARN: %s on this server may not be the store of scope=%s, whose Dolt endpoint is unknown — skip until its config.yaml can be read\n' \
        "$1" "$2" "$_esn_scope" >&2
    else
      printf 'compact: db=%s WARN: requested by name, but it is the database of scope=%s, whose Dolt endpoint is unknown — skip until its config.yaml can be read\n' \
        "$1" "$_esn_scope" >&2
    fi
    return 0
  fi
  _esn_doubt=$(compact_endpoint_doubt "$_esn_endpoint")
  if [ -n "$_esn_doubt" ]; then
    if [ -n "${2:-}" ]; then
      printf 'compact: db=%s WARN: %s on this server may still be the live store of scope=%s, whose Dolt endpoint %s is %s — skip; check which server the scope uses before you drop it\n' \
        "$1" "$2" "$_esn_scope" "$_esn_endpoint" "$_esn_doubt" >&2
    else
      printf 'compact: db=%s WARN: requested by name, but it is the database of scope=%s, whose Dolt endpoint %s is %s; this server, %s:%s, may still hold its live store — skip; check which server the scope uses first\n' \
        "$1" "$_esn_scope" "$_esn_endpoint" "$_esn_doubt" "$host" "$GC_DOLT_PORT" >&2
    fi
    return 0
  fi
  if [ -n "${2:-}" ]; then
    printf 'compact: db=%s WARN: %s on this server is not the store of scope=%s, which is pinned to Dolt endpoint %s — skip; drop or archive the copy if it is stale\n' \
      "$1" "$2" "$_esn_scope" "$_esn_endpoint" >&2
  else
    printf 'compact: db=%s WARN: requested by name, but it is the database of scope=%s, which is pinned to Dolt endpoint %s; gc compacts only %s:%s — skip\n' \
      "$1" "$_esn_scope" "$_esn_endpoint" "$host" "$GC_DOLT_PORT" >&2
  fi
}

discover_database_names() {
  compact_target_dbs=" "
  compact_pinned_dbs=""
  compact_tab=$(printf '\t')
  while IFS= read -r meta; do
    [ -n "$meta" ] || continue
    db=$(metadata_db "$meta")
    emit_scope_database_name "$meta" "$db"
  done < "$_meta_tmp"

  if [ -d "$DOLT_DATA_DIR" ]; then
    for d in "$DOLT_DATA_DIR"/*/; do
      [ -d "$d/.dolt" ] || continue
      db=${d%/}
      db=${db##*/}
      is_system_database "$db" && continue
      emit_server_database_name "$db" "${d%/}"
    done
  fi

  if [ -n "$only_dbs" ]; then
    printf '%s\n' "$only_dbs" | tr ',' '\n' | while IFS= read -r db; do
      db=$(printf '%s' "$db" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
      [ -n "$db" ] || continue
      emit_server_database_name "$db"
    done
  fi
}

# dolt_query — wrapper that runs a single SQL statement against the
# managed server with the configured port/host/user. Honors the
# per-call timeout. Output is the raw -r result-format-tsv body.
dolt_query() {
  db="$1"
  query="$2"
  dolt_query_bounded "$call_timeout" "$db" "$query"
}

# dolt_query_bounded TIMEOUT DB QUERY runs QUERY like dolt_query under its own
# per-call TIMEOUT, without touching the caller's db/query globals.
dolt_query_bounded() {
  export DOLT_CLI_PASSWORD="${GC_DOLT_PASSWORD:-}"
  run_bounded "$1" \
    dolt --host "$host" --port "$GC_DOLT_PORT" \
    --user "$GC_DOLT_USER" --no-tls \
    --use-db "$2" \
    sql -r tabular -q "$3"
}

emit_error_file() {
  db="$1"
  err_file="$2"
  [ -s "$err_file" ] || return 0
  while IFS= read -r err_line; do
    printf 'compact: db=%s %s\n' "$db" "$err_line" >&2
  done < "$err_file"
}

query_single_cell() {
  db="$1"
  failure_message="$2"
  query="$3"
  out_tmp=$(mktemp)
  err_tmp=$(mktemp)
  if ! dolt_query "$db" "$query" > "$out_tmp" 2>"$err_tmp"; then
    printf 'compact: db=%s %s\n' "$db" "$failure_message" >&2
    emit_error_file "$db" "$err_tmp"
    rm -f "$out_tmp" "$err_tmp"
    return 1
  fi
  awk 'NR==4 {gsub(/[| ]/, ""); print; exit}' "$out_tmp"
  rm -f "$out_tmp" "$err_tmp"
}

resolve_refspec_sql() {
  db="$1"
  if ! valid_database_name "$db"; then
    printf 'compact: db=%s invalid database name — fail\n' "$db" >&2
    return 1
  fi

  active=$(query_single_cell "$db" "active branch probe failed" "SELECT active_branch()" 2>/dev/null || true)
  active_resolved=0
  if [ -n "$active" ] && valid_branch_name "$active"; then
    active_resolved=1
  fi

  override=$(refspec_env_value "$db") || return 1
  if [ -n "$override" ]; then
    parts=$(refspec_parts "$override") || {
      printf 'compact: db=%s invalid refspec override=%s\n' "$db" "$override" >&2
      return 1
    }
    local_branch=$(printf '%s\n' "$parts" | sed -n '1p')
    if [ "$active_resolved" != "1" ]; then
      printf 'compact: db=%s refspec override requires resolved active branch — fail\n' "$db" >&2
      return 1
    fi
    if [ "$local_branch" != "$active" ]; then
      printf 'compact: db=%s refspec override local branch=%s does not match active branch=%s — fail\n' \
        "$db" "$local_branch" "$active" >&2
      return 1
    fi
    printf '%s\n' "$parts"
    return 0
  fi

  if [ "$active_resolved" = "1" ]; then
    printf '%s\n%s\n' "$active" "$active"
    return 0
  fi

  warn_refspec_fallback "$db"
  printf 'main\nmain\n'
}

# commit_count — count of commits reachable from the current branch. Bounded scan
# (LIMIT 200000) so a runaway DB doesn't tie up the connection.
commit_count() {
  db="$1"
  query_single_cell "$db" "commit count probe failed" \
    "SELECT COUNT(*) FROM (SELECT 1 FROM dolt_log LIMIT 200000) AS t"
}

# root_commit — the parentless commit reachable from the current branch. Chosen
# by ancestry, never by commit date: dates are author-supplied and can be
# skewed (#5958), so the date-earliest commit need not be the root. With
# several parentless ancestors (unrelated histories merged in), the
# date-earliest of them is returned, but resolve_compact_base (root_count)
# never stamps the watermark at root in that case — it stamps HEAD.
root_commit() {
  db="$1"
  query_single_cell "$db" "root commit probe failed" \
    "SELECT l.commit_hash FROM dolt_log l JOIN dolt_commit_ancestors a ON a.commit_hash = l.commit_hash WHERE a.parent_hash IS NULL ORDER BY l.date ASC LIMIT 1"
}

# root_count — number of parentless commits reachable from the current branch.
# More than one means unrelated histories were merged in; resolve_compact_base
# then stamps the watermark at HEAD rather than trusting any single root.
root_count() {
  db="$1"
  query_single_cell "$db" "root count probe failed" \
    "SELECT COUNT(*) FROM dolt_log l JOIN dolt_commit_ancestors a ON a.commit_hash = l.commit_hash WHERE a.parent_hash IS NULL"
}

# head_commit — the current branch HEAD. Resolved by ref, never by commit date:
# a future-dated commit (clock skew) would otherwise masquerade as HEAD and
# misplace the gc-compact-base watermark and the HEAD-stability checks (#5958).
head_commit() {
  db="$1"
  query_single_cell "$db" "HEAD commit probe failed" \
    "SELECT HASHOF('HEAD')"
}

# user_tables — emit one user-table name per line (excludes dolt_*
# system tables and information_schema views).
user_tables() {
  db="$1"
  out_tmp=$(mktemp)
  err_tmp=$(mktemp)
  if ! dolt_query "$db" \
    "SELECT table_name FROM information_schema.tables WHERE table_schema = '$db' AND table_type = 'BASE TABLE' AND table_name NOT LIKE 'dolt\\_%' ESCAPE '\\\\' ORDER BY table_name" \
    > "$out_tmp" 2>"$err_tmp"; then
    printf 'compact: db=%s table list probe failed\n' "$db" >&2
    emit_error_file "$db" "$err_tmp"
    rm -f "$out_tmp" "$err_tmp"
    return 1
  fi
  awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$out_tmp"
  rm -f "$out_tmp" "$err_tmp"
}

# committed_tables — emit one table name per line for the tables present in
# the committed root at <at_head>. Tables visible in information_schema but
# absent from the committed root (dolt_ignore'd working-set-only tables such
# as bd's wisp tier, or not-yet-committed new tables) churn freely under
# concurrent writers, and the dolt_ignore'd ones cannot be staged by the
# flatten's -Am at all — so flatten integrity verification must be scoped to
# this set, not to all user tables. A non-ignored table absent from the
# committed root IS first-committed by the -Am; it stays out of the per-table
# checks, and db_root_drift_within_verified_tables accounts for it instead.
committed_tables() {
  db="$1"
  at_head="$2"
  out_tmp=$(mktemp)
  err_tmp=$(mktemp)
  if ! dolt_query "$db" "SHOW TABLES AS OF '$at_head'" \
    > "$out_tmp" 2>"$err_tmp"; then
    printf 'compact: db=%s committed table list probe failed at head=%s\n' "$db" "$at_head" >&2
    emit_error_file "$db" "$err_tmp"
    rm -f "$out_tmp" "$err_tmp"
    return 1
  fi
  awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$out_tmp"
  rm -f "$out_tmp" "$err_tmp"
}

# dolt_ignore_patterns — emit one pattern per line from dolt_ignore WHERE ignored=1.
# Fails open (returns 0 with empty output) when dolt_ignore does not exist or the
# query fails: older stores and bare servers may lack this table. The ignored=1
# filter matches only explicit ignore entries; negative entries (ignored=0) that
# un-ignore sub-patterns of a broader glob are deliberately excluded.
dolt_ignore_patterns() {
  db="$1"
  out_tmp=$(mktemp)
  err_tmp=$(mktemp)
  if ! dolt_query "$db" \
    "SELECT pattern FROM dolt_ignore WHERE ignored = 1" \
    > "$out_tmp" 2>"$err_tmp"; then
    rm -f "$out_tmp" "$err_tmp"
    return 0
  fi
  awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$out_tmp"
  rm -f "$out_tmp" "$err_tmp"
}

# version_dirty_dolt_ignore — commit a dirty dolt_ignore before the flatten.
# gc's read-only health probe registers its probe table in dolt_ignore, which
# leaves an uncommitted dolt_ignore row on every database it touches. The
# flatten's -Am commits a dirty dolt_ignore like any other tracked table, so
# the committed root drifts on a table no per-table check covers and the run
# hard-quarantines (the daa 2026-08-04 incident class, one table removed).
# Versioning it in its own commit first keeps the flatten's diff confined to
# tables the verification set knows about. Always returns 0: this is an
# optimization pass and must never block the flatten. Callers must run it
# before capturing the pre-flight HEAD, since the commit moves HEAD.
version_dirty_dolt_ignore() {
  db="$1"
  ignore_dirty=$(query_single_cell "$db" "dolt_ignore status probe failed" \
    "SELECT COUNT(*) FROM dolt_status WHERE table_name = 'dolt_ignore'" || true)
  # A failed or non-numeric probe fails safe but not free: dolt_ignore is
  # outside user_tables, so one left dirty for the -Am to first-commit lands in
  # the drift proof's "outside verified set" branch — quarantine, not defer.
  case "$ignore_dirty" in
    ''|*[!0-9]*) return 0 ;;
  esac
  [ "$ignore_dirty" -gt 0 ] || return 0
  ignore_err_tmp=$(mktemp)
  ignore_rc=0
  dolt_query "$db" "CALL DOLT_ADD('dolt_ignore')" >/dev/null 2>"$ignore_err_tmp" || ignore_rc=$?
  if [ "$ignore_rc" -ne 0 ]; then
    printf 'compact: db=%s WARN: staging dirty dolt_ignore failed rc=%s — flattening anyway\n' \
      "$db" "$ignore_rc" >&2
    emit_error_file "$db" "$ignore_err_tmp"
    rm -f "$ignore_err_tmp"
    return 0
  fi
  rm -f "$ignore_err_tmp"
  # DOLT_COMMIT fails with "nothing to commit" when the add staged nothing, so
  # confirm the staged row before issuing the targeted commit.
  ignore_staged=$(query_single_cell "$db" "dolt_ignore staged status probe failed" \
    "SELECT COUNT(*) FROM dolt_status WHERE table_name = 'dolt_ignore' AND staged = 1" || true)
  [ "$ignore_staged" = "1" ] || return 0
  ignore_err_tmp=$(mktemp)
  ignore_rc=0
  dolt_query "$db" "CALL DOLT_COMMIT('-m', 'compaction: version dolt_ignore')" \
    >/dev/null 2>"$ignore_err_tmp" || ignore_rc=$?
  if [ "$ignore_rc" -ne 0 ]; then
    printf 'compact: db=%s WARN: committing dirty dolt_ignore failed rc=%s — flattening anyway\n' \
      "$db" "$ignore_rc" >&2
    emit_error_file "$db" "$ignore_err_tmp"
    rm -f "$ignore_err_tmp"
    return 0
  fi
  rm -f "$ignore_err_tmp"
  printf 'compact: db=%s versioned dirty dolt_ignore before flatten\n' "$db"
  return 0
}

# row_count — COUNT(*) for one table. Returns "" on error.
row_count() {
  db="$1"
  table="$2"
  query_single_cell "$db" "row count probe failed for table=$table" \
    "SELECT COUNT(*) FROM \`$table\`"
}

table_value_hash() {
  db="$1"
  table="$2"
  query_single_cell "$db" "table value hash probe failed for table=$table" \
    "SELECT DOLT_HASHOF_TABLE('$table')"
}

db_value_hash() {
  db="$1"
  # Pinned to the committed root: the bare working-set hash also covers
  # dolt_ignore'd tables, whose concurrent churn drifts it with no HEAD
  # movement — a guaranteed false quarantine on a busy db. The flatten only
  # rewrites committed history, so the committed root is the surface whose
  # preservation this hash must prove.
  query_single_cell "$db" "database value hash probe failed" \
    "SELECT DOLT_HASHOF_DB('HEAD')"
}

remote_count() {
  db="$1"
  query_single_cell "$db" "remote count probe failed" \
    "SELECT COUNT(*) FROM dolt_remotes"
}

remote_exists() {
  db="$1"
  remote="$2"
  query_single_cell "$db" "remote existence probe failed" \
    "SELECT COUNT(*) FROM dolt_remotes WHERE name = '$remote'"
}

single_remote_name() {
  db="$1"
  query_single_cell "$db" "remote probe failed" \
    "SELECT name FROM dolt_remotes ORDER BY name LIMIT 1"
}

# list_remotes emits one "name<TAB>url" line per configured remote, sorted by
# name. The only current consumer is backup_remotes' scheme filter.
list_remotes() {
  db="$1"
  out_tmp=$(mktemp)
  err_tmp=$(mktemp)
  if ! dolt_query "$db" "SELECT name, url FROM dolt_remotes ORDER BY name" > "$out_tmp" 2>"$err_tmp"; then
    printf 'compact: db=%s remote listing probe failed\n' "$db" >&2
    emit_error_file "$db" "$err_tmp"
    rm -f "$out_tmp" "$err_tmp"
    return 1
  fi
  awk 'NR>2 && /^\|/ {
    line=$0
    gsub(/^\| */, "", line)
    gsub(/ *\|$/, "", line)
    n=split(line, parts, /[ \t]*\|[ \t]*/)
    if (n>=2) print parts[1] "\t" parts[2]
  }' "$out_tmp"
  rm -f "$out_tmp" "$err_tmp"
}

select_remote() {
  db="$1"

  if [ -n "$compact_remote" ]; then
    exists=$(remote_exists "$db" "$compact_remote") || return 1
    if [ "$exists" != "1" ]; then
      printf 'compact: db=%s configured remote=%s not found — fail\n' \
        "$db" "$compact_remote" >&2
      return 1
    fi
    printf '%s\n' "$compact_remote"
    return 0
  fi

  count=$(remote_count "$db") || return 1
  case "$count" in
    ''|*[!0-9]*)
      printf 'compact: db=%s remote count probe returned invalid value=%s\n' \
        "$db" "$count" >&2
      return 1
      ;;
  esac

  if [ "$count" -eq 0 ]; then
    printf '\n'
    return 0
  fi
  if [ "$count" -eq 1 ]; then
    single_remote_name "$db"
    return $?
  fi

  origin_exists=$(remote_exists "$db" "origin") || return 1
  if [ "$origin_exists" = "1" ]; then
    printf 'origin\n'
    return 0
  fi
  printf 'compact: db=%s multiple remotes found without origin; set GC_DOLT_COMPACT_REMOTE — fail\n' \
    "$db" >&2
  return 1
}

# backup_remotes emits the name of every configured remote that is a local
# file:// path other than the authoritative remote — the set that
# reconcile_backup_remotes fetches and pushes alongside the authoritative
# push. Never matches by literal remote name; a remote qualifies purely by
# scheme and by not being the authoritative pick.
backup_remotes() {
  db="$1"
  authoritative="$2"
  remotes_tmp=$(mktemp)
  if ! list_remotes "$db" > "$remotes_tmp"; then
    rm -f "$remotes_tmp"
    return 1
  fi
  while read -r name url; do
    [ -n "$name" ] || continue
    [ "$name" = "$authoritative" ] && continue
    case "$url" in
      file://*)
        printf '%s\n' "$name"
        ;;
    esac
  done < "$remotes_tmp"
  rm -f "$remotes_tmp"
}

fetch_remote() {
  db="$1"
  remote="$2"
  dolt_query "$db" "CALL DOLT_FETCH('$remote')"
}

# skip_fetch_for_db reports whether CALL DOLT_FETCH must be bypassed for the
# given database. True when the global GC_DOLT_COMPACT_SKIP_FETCH opt-out is set
# or when <db> appears in the GC_DOLT_COMPACT_SKIP_FETCH_DBS allowlist. The
# fetch crashes the managed dolt server for uncredentialed remotes (issue
# #2361), so this opt-out keeps one misconfigured remote from cascading.
skip_fetch_for_db() {
  db="$1"
  if [ "$skip_fetch" = "1" ]; then
    return 0
  fi
  if [ -n "$skip_fetch_dbs" ]; then
    case ",$skip_fetch_dbs," in
      *,"$db",*)
        return 0
        ;;
    esac
  fi
  return 1
}

remote_branch_head() {
  db="$1"
  remote="$2"
  branch="$3"
  valid_branch_name "$branch" || return 1
  query_single_cell "$db" "remote HEAD probe failed" \
    "SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/$remote/$branch'"
}

# local_branch_head — tip of the local branch a push sends. Probed immediately
# before the push so push_remote_after_compaction can verify afterwards that
# the remote-tracking ref landed on exactly that commit.
local_branch_head() {
  db="$1"
  branch="$2"
  valid_branch_name "$branch" || return 1
  query_single_cell "$db" "local branch HEAD probe failed" \
    "SELECT hash FROM dolt_branches WHERE name = '$branch'"
}

commit_exists_in_local_log() {
  db="$1"
  hash="$2"
  query_single_cell "$db" "remote ancestry probe failed" \
    "SELECT COUNT(*) FROM dolt_log WHERE commit_hash = '$hash'"
}

push_remote_refspec() {
  db="$1"
  remote="$2"
  local_branch="$3"
  remote_branch="$4"
  if [ "$local_branch" = "$remote_branch" ]; then
    refspec_arg="$local_branch"
  else
    refspec_arg="$local_branch:$remote_branch"
  fi
  export DOLT_CLI_PASSWORD="${GC_DOLT_PASSWORD:-}"
  run_bounded "$push_timeout" \
    dolt --host "$host" --port "$GC_DOLT_PORT" \
    --user "$GC_DOLT_USER" --no-tls \
    --use-db "$db" \
    sql -r tabular -q "CALL DOLT_PUSH('--force', '--set-upstream', '$remote', '$refspec_arg')"
}

# preflight_counts — write "<table> <count> <value-hash>" lines for the user
# tables present in the committed root at <at_head>. Two categories are excluded:
#
# 1. Tables absent from the committed root (dolt_ignore'd working-set-only tables,
#    not-yet-committed new tables): their concurrent churn is indistinguishable
#    from the gain+drift corruption signal, and the Option A DOLT_DIFF
#    preservation probe structurally fails on a table that exists in no commit —
#    a guaranteed false quarantine. The flatten cannot stage a dolt_ignore'd
#    table at all; a non-ignored one it DOES first-commit, which is why the
#    committed-root drift proof re-admits this category with an added-only
#    content diff (db_root_drift_within_verified_tables).
#
# 2. Tables present in the committed root that are dolt_ignore'd (#3541): a
#    force-healed store (dolt#11131) can inline a dolt_ignore'd table into HEAD
#    via DOLT_ADD('--force',...)+commit, so SHOW TABLES AS OF HEAD returns it.
#    But -Am still cannot stage dolt_ignore'd tables, so their live count/hash
#    drifts freely under concurrent writers and would false-quarantine identically
#    to category 1. Querying dolt_ignore and removing matching tables from the
#    committed-root set catches this case before the per-table verification loop.
#
# Excluded names are recorded in preflight_excluded_tables so verify_counts can
# skip them in the post-flatten table-list comparison symmetrically.
preflight_counts() {
  db="$1"
  out="$2"
  at_head="$3"
  tables_tmp=$(mktemp)
  : > "$out"
  preflight_excluded_tables=""
  # Reset unconditionally, not inside the dolt_ignore branch below: compaction
  # walks every database in one shell process, so a database with no
  # dolt_ignore patterns would otherwise inherit the previous database's list.
  # db_root_drift_within_verified_tables reads this to admit drift, so a stale
  # value would admit it for the wrong database.
  preflight_dolt_ignored_tables=""
  if ! user_tables "$db" > "$tables_tmp"; then
    rm -f "$tables_tmp"
    return 1
  fi
  committed_tmp=$(mktemp)
  if ! committed_tables "$db" "$at_head" > "$committed_tmp"; then
    rm -f "$tables_tmp" "$committed_tmp"
    return 1
  fi
  # Remove dolt_ignore'd tables from the committed-root set even if they appear
  # in HEAD (see category 2 in the function comment above for why).
  ignored_patterns_tmp=$(mktemp)
  dolt_ignore_patterns "$db" > "$ignored_patterns_tmp" || true
  if [ -s "$ignored_patterns_tmp" ]; then
    filtered_committed_tmp=$(mktemp)
    while IFS= read -r ct; do
      [ -n "$ct" ] || continue
      ct_matched=0
      while IFS= read -r pat; do
        [ -n "$pat" ] || continue
        case "$ct" in
          $pat) ct_matched=1; break ;;
        esac
      done < "$ignored_patterns_tmp"
      if [ "$ct_matched" = "1" ]; then
        preflight_dolt_ignored_tables="$preflight_dolt_ignored_tables $ct"
      else
        printf '%s\n' "$ct" >> "$filtered_committed_tmp"
      fi
    done < "$committed_tmp"
    rm -f "$committed_tmp"
    committed_tmp="$filtered_committed_tmp"
    if [ -n "$preflight_dolt_ignored_tables" ]; then
      printf 'compact: db=%s excluding dolt_ignored committed table(s) from flatten verification (force-inlined into HEAD but -Am cannot stage them):%s\n' \
        "$db" "$preflight_dolt_ignored_tables"
    fi
  fi
  rm -f "$ignored_patterns_tmp"
  preflight_failed=0
  while IFS= read -r t; do
    [ -n "$t" ] || continue
    if ! valid_table_name "$t"; then
      printf 'compact: db=%s invalid table name from information_schema table=%s — fail\n' \
        "$db" "$t" >&2
      preflight_failed=1
      break
    fi
    if ! grep -Fxq "$t" "$committed_tmp"; then
      preflight_excluded_tables="$preflight_excluded_tables $t"
      continue
    fi
    if ! cnt=$(row_count "$db" "$t"); then
      printf 'compact: db=%s pre-flight row count failed for table=%s\n' "$db" "$t" >&2
      preflight_failed=1
      break
    fi
    case "$cnt" in
      ''|*[!0-9]*)
        printf 'compact: db=%s pre-flight row count failed for table=%s\n' "$db" "$t" >&2
        preflight_failed=1
        break
        ;;
    esac
    if ! table_hash=$(table_value_hash "$db" "$t"); then
      printf 'compact: db=%s pre-flight table value hash failed for table=%s\n' "$db" "$t" >&2
      preflight_failed=1
      break
    fi
    if [ -z "$table_hash" ]; then
      printf 'compact: db=%s pre-flight table value hash returned empty value for table=%s\n' "$db" "$t" >&2
      preflight_failed=1
      break
    fi
    printf '%s %s %s\n' "$t" "$cnt" "$table_hash" >> "$out"
  done < "$tables_tmp"
  rm -f "$tables_tmp" "$committed_tmp"
  if [ "$preflight_failed" -eq 0 ] && [ -n "$preflight_excluded_tables" ]; then
    printf 'compact: db=%s excluding unversioned table(s) from flatten verification (absent from committed root at %s):%s\n' \
      "$db" "$at_head" "$preflight_excluded_tables"
  fi
  return "$preflight_failed"
}

# verify_counts — re-count/re-hash and compare against the pre-flight file.
# Row-count decreases fail. Row-count increases are recorded as concurrent
# writer evidence only when the table value hash stays stable. Any table hash
# drift is quarantined before full GC because row-count gain alone cannot prove
# pre-flight rows remain reachable. Sets category flags plus
# verify_counts_failure_reason and verify_counts_failure_guidance for callers.
verify_counts() {
  db="$1"
  preflight="$2"
  fail=0
  verify_counts_saw_gain=0
  verify_counts_saw_gain_hash_drift=0
  verify_counts_gain_drift_tables=""
  verify_counts_saw_row_decrease=0
  verify_counts_saw_decrease_hash_drift=0
  verify_counts_saw_same_count_hash_drift=0
  verify_counts_same_count_drift_tables=""
  verify_counts_saw_table_list_change=0
  verify_counts_saw_probe_failure=0
  verify_counts_failure_reason=""
  verify_counts_failure_guidance=""
  verify_counts_drift_details=""
  preflight_tables=""
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    t=${line%% *}
    preflight_tables="$preflight_tables $t"
    rest=${line#* }
    expected=${rest%% *}
    expected_hash=${rest#* }
    if ! actual=$(row_count "$db" "$t"); then
      printf 'compact: db=%s post-flatten row count failed for table=%s\n' "$db" "$t" >&2
      verify_counts_saw_probe_failure=1
      if [ "$fail" -eq 0 ]; then
        fail=2
        verify_counts_failure_reason="post-flatten row count probe failed"
        verify_counts_failure_guidance="post-flatten row count probe failed; investigate before re-running"
      fi
      continue
    fi
    case "$actual" in
      ''|*[!0-9]*)
        printf 'compact: db=%s post-flatten row count failed for table=%s\n' "$db" "$t" >&2
        verify_counts_saw_probe_failure=1
        if [ "$fail" -eq 0 ]; then
          fail=2
          verify_counts_failure_reason="post-flatten row count probe failed"
          verify_counts_failure_guidance="post-flatten row count probe failed; investigate before re-running"
        fi
        continue
        ;;
    esac
    if ! actual_hash=$(table_value_hash "$db" "$t"); then
      printf 'compact: db=%s post-flatten table value hash failed for table=%s\n' "$db" "$t" >&2
      verify_counts_saw_probe_failure=1
      if [ "$fail" -eq 0 ]; then
        fail=2
        verify_counts_failure_reason="post-flatten table value hash probe failed"
        verify_counts_failure_guidance="post-flatten table value hash probe failed; investigate before re-running"
      fi
      continue
    fi
    if [ -z "$actual_hash" ]; then
      printf 'compact: db=%s post-flatten table value hash returned empty value for table=%s\n' "$db" "$t" >&2
      verify_counts_saw_probe_failure=1
      if [ "$fail" -eq 0 ]; then
        fail=2
        verify_counts_failure_reason="post-flatten table value hash probe failed"
        verify_counts_failure_guidance="post-flatten table value hash probe failed; investigate before re-running"
      fi
      continue
    fi
    table_gained_rows=0
    table_had_row_decrease=0
    if [ "$actual" != "$expected" ]; then
      if [ "$actual" -lt "$expected" ]; then
        printf 'compact: db=%s row count decreased after flatten table=%s before=%s after=%s\n' \
          "$db" "$t" "$expected" "$actual" >&2
        verify_counts_drift_details="${verify_counts_drift_details};table=$t,before_rows=$expected,after_rows=$actual,before_hash=$expected_hash,after_hash=$actual_hash,category=row_count_decrease"
        verify_counts_saw_row_decrease=1
        table_had_row_decrease=1
        if [ "$fail" -ne 1 ]; then
          fail=1
          verify_counts_failure_reason="post-flatten row count decreased"
          verify_counts_failure_guidance="row counts decreased; investigate before re-running"
        fi
      else
        printf 'compact: db=%s table=%s gained rows during flatten before=%s after=%s — pending value-hash verification\n' \
          "$db" "$t" "$expected" "$actual"
        verify_counts_saw_gain=1
        table_gained_rows=1
      fi
    fi
    if [ "$actual_hash" != "$expected_hash" ]; then
      if [ "$table_gained_rows" = "1" ]; then
        verify_counts_saw_gain_hash_drift=1
        verify_counts_gain_drift_tables="$verify_counts_gain_drift_tables $t"
        verify_counts_drift_details="${verify_counts_drift_details};table=$t,before_rows=$expected,after_rows=$actual,before_hash=$expected_hash,after_hash=$actual_hash,category=row_count_gain_hash_drift"
        printf 'compact: db=%s table=%s value hash changed with row-count increase before=%s after=%s — quarantine and investigate before GC\n' \
          "$db" "$t" "$expected_hash" "$actual_hash" >&2
        if [ "$fail" -ne 1 ]; then
          fail=1
          verify_counts_failure_reason="post-flatten table value hash changed with row-count increase"
          verify_counts_failure_guidance="row-count increase plus table value hash drift cannot prove row preservation; investigate before re-running"
        fi
      elif [ "$table_had_row_decrease" = "1" ]; then
        verify_counts_saw_decrease_hash_drift=1
        verify_counts_drift_details="${verify_counts_drift_details};table=$t,before_rows=$expected,after_rows=$actual,before_hash=$expected_hash,after_hash=$actual_hash,category=row_count_decrease_hash_drift"
        printf 'compact: db=%s table=%s value hash changed with row-count decrease before=%s after=%s\n' \
          "$db" "$t" "$expected_hash" "$actual_hash" >&2
      else
        verify_counts_drift_details="${verify_counts_drift_details};table=$t,before_rows=$expected,after_rows=$actual,before_hash=$expected_hash,after_hash=$actual_hash,category=same_row_count_hash_drift"
        printf 'compact: db=%s table=%s value hash changed after flatten without row-count increase before=%s after=%s — quarantine and investigate before GC\n' \
          "$db" "$t" "$expected_hash" "$actual_hash" >&2
        verify_counts_saw_same_count_hash_drift=1
        verify_counts_same_count_drift_tables="$verify_counts_same_count_drift_tables $t"
        if [ "$fail" -ne 1 ]; then
          fail=1
          verify_counts_failure_reason="post-flatten table value hash changed without row-count increase"
          verify_counts_failure_guidance="same-count table value hash changed; investigate before re-running"
        fi
      fi
    fi
  done < "$preflight"
  post_tables_tmp=$(mktemp)
  if ! user_tables "$db" > "$post_tables_tmp"; then
    verify_counts_saw_probe_failure=1
    if [ "$fail" -eq 0 ]; then
      fail=2
      verify_counts_failure_reason="post-flatten table list probe failed"
      verify_counts_failure_guidance="post-flatten table list probe failed; investigate before re-running"
    fi
    rm -f "$post_tables_tmp"
    return "$fail"
  fi
  while IFS= read -r post_table; do
    [ -n "$post_table" ] || continue
    # Tables excluded from preflight verification (absent from the committed
    # root at the stable preflight HEAD) stay outside the flatten's blast
    # radius; skip them here too or every dolt_ignore'd table would read as
    # "appeared after pre-flight snapshot".
    case " $preflight_excluded_tables " in
      *" $post_table "*) continue ;;
    esac
    if ! valid_table_name "$post_table"; then
      printf 'compact: db=%s invalid table name after flatten table=%s — quarantine and investigate before GC\n' \
        "$db" "$post_table" >&2
      verify_counts_saw_table_list_change=1
      if [ "$fail" -ne 1 ]; then
        fail=1
        verify_counts_failure_reason="post-flatten table list changed"
        verify_counts_failure_guidance="post-flatten table list changed; investigate before re-running"
      fi
      continue
    fi
    case " $preflight_tables " in
      *" $post_table "*) ;;
      *)
        printf 'compact: db=%s table=%s appeared after pre-flight snapshot — quarantine and investigate before GC\n' \
          "$db" "$post_table" >&2
        verify_counts_saw_table_list_change=1
        if [ "$fail" -ne 1 ]; then
          fail=1
          verify_counts_failure_reason="post-flatten table list changed"
          verify_counts_failure_guidance="post-flatten table list changed; investigate before re-running"
        fi
        ;;
    esac
  done < "$post_tables_tmp"
  rm -f "$post_tables_tmp"
  return "$fail"
}

# diff_stat_preserved_tables — emit one table name per line for every table
# DOLT_DIFF_STAT(<from>, <to>) reports as drifted whose content is PROVEN
# preserved: rows_deleted=0 AND rows_modified=0 for that table between the
# two heads, meaning any change is pure row addition, never a mutation or
# removal of an existing row. This is the proof
# db_root_drift_within_verified_tables() requires of its preflight_file
# argument when called from the quarantine auto-clear path, where there is
# no live verify_counts state to reuse (the quarantine marker was written by
# a prior cycle). Table PRESENCE at <to> — e.g. via committed_tables()'s bare
# SHOW TABLES AS OF listing — is not sufficient: a same-row-count UPDATE
# leaves a table present with its committed content silently changed, the
# exact signature of the live production corruption this guards against
# (table `issues`, 19012 rows before and after, hash changed). A table name
# DOLT_DIFF_STAT reports that fails valid_table_name, or any per-table probe
# failure, fails the whole proof closed (no output, non-zero exit) instead
# of silently skipping that table.
diff_stat_preserved_tables() {
  db="$1"
  from="$2"
  to="$3"
  [ -n "$from" ] && [ -n "$to" ] || return 1
  stat_tmp=$(mktemp)
  if ! dolt_query "$db" \
    "SELECT table_name FROM DOLT_DIFF_STAT('$from', '$to')" \
    > "$stat_tmp" 2>/dev/null; then
    rm -f "$stat_tmp"
    return 1
  fi
  drift_tables=$(awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$stat_tmp")
  rm -f "$stat_tmp"
  [ -n "$drift_tables" ] || return 1
  for stat_t in $drift_tables; do
    if ! valid_table_name "$stat_t"; then
      return 1
    fi
    deleted=$(query_single_cell "$db" "diff stat rows_deleted probe failed for table=$stat_t" \
      "SELECT rows_deleted FROM DOLT_DIFF_STAT('$from', '$to', '$stat_t')") || return 1
    case "$deleted" in
      ''|*[!0-9]*) return 1 ;;
    esac
    modified=$(query_single_cell "$db" "diff stat rows_modified probe failed for table=$stat_t" \
      "SELECT rows_modified FROM DOLT_DIFF_STAT('$from', '$to', '$stat_t')") || return 1
    case "$modified" in
      ''|*[!0-9]*) return 1 ;;
    esac
    if [ "$deleted" -eq 0 ] && [ "$modified" -eq 0 ]; then
      printf '%s\n' "$stat_t"
    fi
  done
}

# db_root_drift_within_verified_tables — prove a committed-root drift benign.
# Reached only after per-table verification has PASSED: every verified table's
# working-set value matches the pre-flight snapshot. The flatten's -Am commits
# the working set by design, so standing uncommitted changes on a tracked
# table (e.g. a writer's cursor cell) move the committed root across the
# flatten with no HEAD movement — indistinguishable from corruption by the
# aggregate hash alone. DOLT_DIFF_STAT between the pre-flight head and the
# flatten head names exactly which tables differ; each one must be proven
# benign in one of two ways:
#
# 1. Verified: present in the pre-flight file, so its current value is already
#    proven equal to the pre-flight snapshot and the drift is absorbed
#    working-set state.
# 2. Preflight-excluded (preflight_excluded_tables), which holds both of the
#    categories preflight_counts drops: a table absent from the committed root
#    at the pre-flight head, which the -Am first-commits when it is not
#    dolt_ignore'd (gc's own __gc_read_only_probe is exactly this shape); and a
#    dolt_ignore'd table a force-healed store inlined into the committed root
#    (#3541, dolt#11131). For both the load-bearing preservation proof is the
#    added-only content diff: nothing committed at <from> was deleted or
#    rewritten, so a first commit only introduced rows, and an
#    already-committed table keeps every row it held at <from> intact at <to>.
#
#    One shape inside category 2 cannot satisfy that proof, and must not be
#    asked to: a dolt_ignore'd table that a force-healed store inlined into the
#    committed root. -Am cannot stage a dolt_ignore'd table, so the flatten's
#    DOLT_RESET('--soft', root) un-tracks it and the flatten commit DROPS it.
#    The diff is a deletion by construction, on every flatten of an affected
#    database, for as long as the table stays inlined -- so it never self-heals
#    and deferring starves GC exactly as a quarantine does. It is admitted on
#    preflight's own positive identification (preflight_dolt_ignored_tables)
#    rather than on a content diff. The rows are not lost: they remain in the
#    working set, which DOLT_GC keeps reachable, and that is already the steady
#    state for every database whose ignored tables were never force-inlined.
#    What the flatten drops is the table's presence in the committed root --
#    which is the same thing a flatten does to all history by design.
#
# Any other table (system tables such as dolt_schemas), a first-committed
# table whose diff is not added-only or whose diff probe fails, an empty
# DOLT_DIFF_STAT, or a DIFF_STAT probe failure fails closed. Exports the full
# drift-table list in db_root_drift_stat_tables for the quarantine marker.
db_root_drift_within_verified_tables() {
  db="$1"
  from="$2"
  to="$3"
  preflight_file="$4"
  db_root_drift_proven_tables=""
  db_root_drift_first_committed_tables=""
  db_root_drift_dropped_ignored_tables=""
  db_root_drift_stat_tables=""
  [ -n "$from" ] && [ -n "$to" ] || return 1
  stat_tmp=$(mktemp)
  stat_err_tmp=$(mktemp)
  if ! dolt_query "$db" \
    "SELECT table_name FROM DOLT_DIFF_STAT('$from', '$to')" \
    > "$stat_tmp" 2>"$stat_err_tmp"; then
    printf 'compact: db=%s committed-root drift probe (DOLT_DIFF_STAT %s..%s) failed\n' \
      "$db" "$from" "$to" >&2
    emit_error_file "$db" "$stat_err_tmp"
    rm -f "$stat_tmp" "$stat_err_tmp"
    return 1
  fi
  rm -f "$stat_err_tmp"
  drift_tables=$(awk 'NR>=4 && /^\|/ {gsub(/^\| | \|$/, ""); gsub(/ /, ""); if ($0 != "") print}' "$stat_tmp")
  rm -f "$stat_tmp"
  if [ -z "$drift_tables" ]; then
    printf 'compact: db=%s committed-root drift probe returned empty DOLT_DIFF_STAT(%s..%s) — quarantine\n' \
      "$db" "$from" "$to" >&2
    return 1
  fi
  drift_verified_tables=""
  drift_first_committed_tables=""
  drift_dropped_ignored_tables=""
  drift_unproven_tables=""
  for drift_t in $drift_tables; do
    db_root_drift_stat_tables="$db_root_drift_stat_tables $drift_t"
    if ! valid_table_name "$drift_t"; then
      drift_unproven_tables="$drift_unproven_tables $drift_t (invalid name)"
      continue
    fi
    if awk -v t="$drift_t" '$1 == t {found=1} END {exit !found}' "$preflight_file"; then
      drift_verified_tables="$drift_verified_tables $drift_t"
      continue
    fi
    case " $preflight_excluded_tables " in
      *" $drift_t "*)
        case " $preflight_dolt_ignored_tables " in
          *" $drift_t "*)
            # Category 2, drop direction. -Am cannot stage a dolt_ignore'd
            # table, so the flatten's DOLT_RESET('--soft') un-tracks it and the
            # flatten commit DROPS it. The diff is a deletion by construction,
            # so diff_is_additive_only can never admit it -- see the comment on
            # this function for why that is not evidence of corruption.
            drift_dropped_ignored_tables="$drift_dropped_ignored_tables $drift_t"
            ;;
          *)
            if diff_is_additive_only "$db" "$from" "$to" "$drift_t"; then
              drift_first_committed_tables="$drift_first_committed_tables $drift_t"
            else
              drift_unproven_tables="$drift_unproven_tables $drift_t (first-commit diff not added-only or diff probe failed)"
            fi
            ;;
        esac
        ;;
      *)
        drift_unproven_tables="$drift_unproven_tables $drift_t (outside verified set)"
        ;;
    esac
  done
  db_root_drift_stat_tables=${db_root_drift_stat_tables# }
  if [ -n "$drift_unproven_tables" ]; then
    printf 'compact: db=%s committed-root drift includes unproven table(s):%s — quarantine\n' \
      "$db" "$drift_unproven_tables" >&2
    return 1
  fi
  db_root_drift_proven_tables=${drift_verified_tables# }
  db_root_drift_first_committed_tables=${drift_first_committed_tables# }
  db_root_drift_dropped_ignored_tables=${drift_dropped_ignored_tables# }
  return 0
}

oldgen_has_files() {
  db="$1"
  oldgen_dir="$DOLT_DATA_DIR/$db/.dolt/noms/oldgen"
  [ -d "$oldgen_dir" ] || return 1
  [ -n "$(find "$oldgen_dir" -mindepth 1 -print -quit 2>/dev/null)" ]
}

# no_sync_database reports whether the operator excluded this database from all
# remote sync with a .no-sync marker — the same contract the sync and pull
# commands honor (commands/sync/run.sh, commands/pull/run.sh). Such a database
# has no push step, so compaction treats it exactly like a database with no
# remotes: flatten and GC locally, never fetch or push, never defer a push.
no_sync_database() {
  db="$1"
  [ -f "$DOLT_DATA_DIR/$db/.no-sync" ]
}

compact_marker_path() {
  dir="$1"
  db="$2"
  printf '%s/%s\n' "$dir" "$db"
}

has_compact_marker() {
  dir="$1"
  db="$2"
  [ -f "$(compact_marker_path "$dir" "$db")" ]
}

# compact_notify_state_dir MARKER_DIR
#   Notification cadence is operational state, not quarantine evidence. Keep
#   it under a parallel tree keyed by marker kind so alert bookkeeping never
#   rewrites the marker an operator must preserve for recovery.
compact_notify_state_dir() {
  _ns_marker_dir="$1"
  _ns_marker_kind=$(basename "$_ns_marker_dir")
  printf '%s/%s\n' "$notify_state_root" "$_ns_marker_kind"
}

# compact_notify_state_value MARKER_DIR DB KEY
#   Read the dedicated sidecar when present. Fall back to legacy bookkeeping
#   embedded in the marker so an upgrade does not immediately re-page every
#   already-deduplicated quarantine.
compact_notify_state_value() {
  _ns_marker_dir="$1"
  _ns_db="$2"
  _ns_key="$3"
  _ns_state_dir=$(compact_notify_state_dir "$_ns_marker_dir")
  _ns_state_path=$(compact_marker_path "$_ns_state_dir" "$_ns_db")
  if [ -f "$_ns_state_path" ]; then
    compact_marker_value "$_ns_state_dir" "$_ns_db" "$_ns_key"
    return
  fi
  compact_marker_value "$_ns_marker_dir" "$_ns_db" "$_ns_key"
}

write_compact_marker() {
  dir="$1"
  db="$2"
  reason="$3"
  shift 3

  marker_path=$(compact_marker_path "$dir" "$db")
  created_at=""
  if [ -f "$marker_path" ]; then
    created_at=$(awk 'index($0, "created_at=") == 1 { print substr($0, 12); exit }' "$marker_path" || true)
    case "$created_at" in
      ''|*[!0-9TZ:.-]*)
        created_at=""
        ;;
    esac
  fi
  if [ -z "$created_at" ]; then
    created_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  fi

  old_umask=$(umask)
  umask 077
  if ! mkdir -p "$dir"; then
    umask "$old_umask"
    printf 'compact: db=%s unable to create marker directory %s\n' "$db" "$dir" >&2
    return 1
  fi
  tmp=$(mktemp "$dir/.$db.tmp.XXXXXX") || {
    umask "$old_umask"
    printf 'compact: db=%s unable to create marker in %s\n' "$db" "$dir" >&2
    return 1
  }
  umask "$old_umask"

  {
    printf 'db=%s\n' "$db"
    printf 'reason=%s\n' "$reason"
    printf 'created_at=%s\n' "$created_at"
    while [ "$#" -gt 0 ]; do
      printf '%s\n' "$1"
      shift
    done
  } > "$tmp" || {
    rm -f "$tmp"
    printf 'compact: db=%s unable to write marker %s\n' "$db" "$tmp" >&2
    return 1
  }

  if ! mv -f "$tmp" "$marker_path"; then
    rm -f "$tmp"
    printf 'compact: db=%s unable to install marker in %s\n' "$db" "$dir" >&2
    return 1
  fi
  if [ "$dir" = "$quarantine_dir" ]; then
    emit_compact_quarantine_event "$db" "compact-quarantine" "$marker_path" "$reason" "$created_at"
    if marker_should_notify "$quarantine_dir" "$db" "$reason" "$compact_renotify_backstop_secs"; then
      if mail_compact_quarantine_alert "$db" "compact-quarantine" "$marker_path" "$reason" "$created_at"; then
        record_marker_notify_state "$quarantine_dir" "$db" "$reason" 1
      else
        record_marker_notify_state "$quarantine_dir" "$db" "$reason" 0 "$quarantine_notify_error"
      fi
    else
      record_marker_notify_state "$quarantine_dir" "$db" "$reason" 0
    fi
  fi
  return 0
}

emit_compact_quarantine_event() {
  _ca_db="$1"
  _ca_type="$2"
  _ca_path="$3"
  _ca_reason="$4"
  _ca_created_at="${5:-<unknown>}"
  _ca_msg="db=$_ca_db type=$_ca_type marker=$_ca_path reason=$_ca_reason created_at=$_ca_created_at recipient=$compact_alert_to"
  gc event emit dolt.compact.quarantine --actor controller --message "$_ca_msg" || true
}

# quarantine_notify_error holds why the last alert did not land, for the
# marker. Empty means delivered; callers reset it before each attempt.
quarantine_notify_error=""

# mail_compact_quarantine_alert DB TYPE MARKER REASON [CREATED_AT]
#   Send the quarantine alert; return 0 on delivery, 1 on a failed send with
#   the reason recorded in quarantine_notify_error. CONTRACT: call this ONLY as
#   a condition (e.g. `if mail_compact_quarantine_alert ...`), never as a bare
#   statement. The internal _ca_err=$(gc mail send ...) capture runs under
#   `set -eu`, so a bare-statement call would abort the whole compaction run on
#   a failed send -- the exact silent mid-cycle failure this alert exists to
#   prevent.
mail_compact_quarantine_alert() {
  _ca_db="$1"
  _ca_type="$2"
  _ca_path="$3"
  _ca_reason="$4"
  _ca_created_at="${5:-<unknown>}"
  _ca_msg="db=$_ca_db type=$_ca_type marker=$_ca_path reason=$_ca_reason created_at=$_ca_created_at recipient=$compact_alert_to"
  quarantine_notify_error=""
  exec 4>&1
  _ca_err=$(gc mail send "$compact_alert_to" --from controller -s "dolt compact quarantine: $_ca_db $_ca_type" -m "$_ca_msg" 2>&1 1>&4)
  _ca_status=$?
  exec 4>&-
  if [ "$_ca_status" -eq 0 ]; then
    return 0
  fi
  # A quarantine nobody is told about is a quarantine nobody clears, so an
  # undelivered alert has to be as loud as the quarantine itself.
  quarantine_notify_error=$(printf '%s' "$_ca_err" | tr '\n' ' ' | cut -c1-200)
  printf 'compact: db=%s quarantine alert did not reach recipient %s: %s\n' \
    "$_ca_db" "$compact_alert_to" "${quarantine_notify_error:-<no error output>}" >&2
  return 1
}

# marker_should_notify DIR DB REASON BACKSTOP_SECS
#   Fail-open dedup+backstop check: EMIT (return 0) unless DIR/DB's notify
#   sidecar already matches REASON and the marker instance exactly AND fewer
#   than BACKSTOP_SECS have elapsed since last_notified_ts. A missing/
#   unreadable marker or sidecar, a marker never notified before, a changed
#   reason or marker instance, or a missing/unparseable last_notified_ts all
#   emit — this must never wrongly suppress a real alert. BACKSTOP_SECS<=0
#   disables the backstop re-notify
#   (dedup holds forever once a reason has been notified, matching the
#   original notify-once-per-distinct-state contract). Shared by quarantine,
#   pending-push, and pending-gc markers — their sidecars carry the same
#   seen_count/notify_count/last_notified_ts/last_notified_reason shape.
#   Mirrors the notify-once-per-distinct-state marker shape in
#   gc-management's packs/maintainer-pr-review/scripts/hold-notice-lib.sh,
#   extended with a time backstop so an unresolved condition cannot go
#   silent forever.
marker_should_notify() {
  _mn_dir="$1"
  _mn_db="$2"
  _mn_reason="$3"
  _mn_backstop_secs="$4"

  _mn_marker=$(compact_marker_path "$_mn_dir" "$_mn_db")
  [ -f "$_mn_marker" ] && [ -r "$_mn_marker" ] || return 0

  _mn_prev_reason=$(compact_notify_state_value "$_mn_dir" "$_mn_db" last_notified_reason || true)
  [ -n "$_mn_prev_reason" ] || return 0
  [ "$_mn_prev_reason" = "$_mn_reason" ] || return 0

  _mn_created_at=$(compact_marker_value "$_mn_dir" "$_mn_db" created_at || true)
  _mn_prev_created_at=$(compact_notify_state_value "$_mn_dir" "$_mn_db" last_notified_created_at || true)
  if [ -n "$_mn_prev_created_at" ] && [ "$_mn_prev_created_at" != "$_mn_created_at" ]; then
    return 0
  fi

  [ "$_mn_backstop_secs" -gt 0 ] 2>/dev/null || return 1

  _mn_last_ts=$(compact_notify_state_value "$_mn_dir" "$_mn_db" last_notified_ts || true)
  _mn_last_epoch=$(parse_compact_timestamp "$_mn_last_ts" || true)
  [ -n "$_mn_last_epoch" ] || return 0

  _mn_now_epoch=$(date -u +%s)
  _mn_age=$(( _mn_now_epoch - _mn_last_epoch ))
  [ "$_mn_age" -lt 0 ] && _mn_age=0
  [ "$_mn_age" -ge "$_mn_backstop_secs" ] && return 0
  return 1
}

# record_marker_notify_state DIR DB REASON EMITTED
#   Writes notify-bookkeeping fields (seen_count, notify_count,
#   last_notified_ts, last_notified_reason, last_notified_created_at,
#   last_notify_error) to a dedicated sidecar. DB's evidence marker in DIR is
#   never rewritten. EMITTED=1 bumps notify_count, stamps the notified state,
#   and clears last_notify_error; EMITTED=0 bumps seen_count and records ERROR,
#   so a marker stuck at notify_count=0 says why instead of leaving the
#   operator to guess. A missing marker or write failure is a silent no-op —
#   bookkeeping must never block or fail compaction.
record_marker_notify_state() {
  _mn_dir="$1"
  _mn_db="$2"
  _mn_reason="$3"
  _mn_emitted="$4"
  _mn_error="${5:-}"

  _mn_marker=$(compact_marker_path "$_mn_dir" "$_mn_db")
  [ -f "$_mn_marker" ] && [ -r "$_mn_marker" ] || return 0
  _mn_state_dir=$(compact_notify_state_dir "$_mn_dir")
  _mn_state=$(compact_marker_path "$_mn_state_dir" "$_mn_db")
  if [ -f "$_mn_state" ] && [ ! -r "$_mn_state" ]; then
    return 0
  fi

  _mn_seen_count=$(compact_notify_state_value "$_mn_dir" "$_mn_db" seen_count || true)
  case "$_mn_seen_count" in ''|*[!0-9]*) _mn_seen_count=0 ;; esac
  _mn_seen_count=$((_mn_seen_count + 1))

  _mn_notify_count=$(compact_notify_state_value "$_mn_dir" "$_mn_db" notify_count || true)
  case "$_mn_notify_count" in ''|*[!0-9]*) _mn_notify_count=0 ;; esac
  _mn_last_ts=$(compact_notify_state_value "$_mn_dir" "$_mn_db" last_notified_ts || true)
  _mn_last_reason=$(compact_notify_state_value "$_mn_dir" "$_mn_db" last_notified_reason || true)
  _mn_last_created_at=$(compact_notify_state_value "$_mn_dir" "$_mn_db" last_notified_created_at || true)
  _mn_current_created_at=$(compact_marker_value "$_mn_dir" "$_mn_db" created_at || true)
  _mn_last_error="$_mn_error"
  if [ "$_mn_emitted" = "1" ]; then
    _mn_notify_count=$((_mn_notify_count + 1))
    _mn_last_ts=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    _mn_last_reason="$_mn_reason"
    _mn_last_created_at="$_mn_current_created_at"
    _mn_last_error=""
  elif [ -z "$_mn_last_created_at" ] && [ -n "$_mn_last_reason" ]; then
    # Migrate legacy in-marker cadence state to the sidecar without paging or
    # touching the evidence marker. Pin it to the marker instance that carried
    # the legacy fields so a later replacement with the same reason still
    # alerts immediately.
    _mn_last_created_at="$_mn_current_created_at"
  fi

  _mn_old_umask=$(umask)
  umask 077
  if ! mkdir -p "$_mn_state_dir"; then
    umask "$_mn_old_umask"
    return 0
  fi
  _mn_tmp=$(mktemp "$_mn_state_dir/$_mn_db.tmp.XXXXXX") || {
    umask "$_mn_old_umask"
    return 0
  }
  umask "$_mn_old_umask"
  if ! {
    printf 'db=%s\n' "$_mn_db"
    printf 'marker_kind=%s\n' "$(basename "$_mn_dir")"
    printf 'seen_count=%s\n' "$_mn_seen_count"
    printf 'notify_count=%s\n' "$_mn_notify_count"
    printf 'last_notified_ts=%s\n' "$_mn_last_ts"
    printf 'last_notified_reason=%s\n' "$_mn_last_reason"
    printf 'last_notified_created_at=%s\n' "$_mn_last_created_at"
    printf 'last_notify_error=%s\n' "$_mn_last_error"
  } > "$_mn_tmp" 2>/dev/null; then
    rm -f "$_mn_tmp"
    return 0
  fi
  if ! grep -q '^db=' "$_mn_tmp" 2>/dev/null; then
    rm -f "$_mn_tmp"
    return 0
  fi
  mv -f "$_mn_tmp" "$_mn_state" || rm -f "$_mn_tmp"
  return 0
}

# report_existing_quarantine DB
#   Diagnostic + alert path for a compact/bare-gc invocation that hit an
#   already-quarantined database. The event still fires every cycle; the
#   mail is gated by marker_should_notify so a stable quarantine reason
#   pages on discovery and then again only after the renotify backstop
#   elapses, instead of once ever or on every single cycle.
report_existing_quarantine() {
  db="$1"
  # One run reports many dbs; a prior db's send failure is not this db's.
  quarantine_notify_error=""
  quarantine_marker=$(compact_marker_path "$quarantine_dir" "$db")
  quarantine_reason=$(compact_marker_value "$quarantine_dir" "$db" reason || true)
  quarantine_created_at=$(compact_marker_value "$quarantine_dir" "$db" created_at || true)
  print_existing_quarantine_marker "$db" "$quarantine_marker" "$quarantine_reason" "$quarantine_created_at"

  emit_compact_quarantine_event "$db" "compact-quarantine" "$quarantine_marker" "${quarantine_reason:-<unknown>}" "${quarantine_created_at:-<unknown>}"

  quarantine_alert_emitted=0
  if marker_should_notify "$quarantine_dir" "$db" "${quarantine_reason:-<unknown>}" "$compact_renotify_backstop_secs"; then
    quarantine_seen_count=$(compact_notify_state_value "$quarantine_dir" "$db" seen_count || true)
    case "$quarantine_seen_count" in ''|*[!0-9]*) quarantine_seen_count=0 ;; esac
    if mail_compact_quarantine_alert "$db" "compact-quarantine" "$quarantine_marker" "${quarantine_reason:-<unknown>} seen=$((quarantine_seen_count + 1))" "${quarantine_created_at:-<unknown>}"; then
      quarantine_alert_emitted=1
    fi
  fi
  record_marker_notify_state "$quarantine_dir" "$db" "${quarantine_reason:-<unknown>}" "$quarantine_alert_emitted" "$quarantine_notify_error"
}

ensure_compact_marker_writable() {
  dir="$1"
  db="$2"

  old_umask=$(umask)
  umask 077
  if ! mkdir -p "$dir"; then
    umask "$old_umask"
    printf 'compact: db=%s unable to create marker directory %s\n' "$db" "$dir" >&2
    return 1
  fi
  probe=$(mktemp "$dir/.$db.probe.XXXXXX") || {
    umask "$old_umask"
    printf 'compact: db=%s unable to create marker in %s\n' "$db" "$dir" >&2
    return 1
  }
  umask "$old_umask"

  if ! printf 'probe\n' > "$probe"; then
    rm -f "$probe"
    printf 'compact: db=%s unable to write marker probe %s\n' "$db" "$probe" >&2
    return 1
  fi
  if ! rm -f "$probe"; then
    printf 'compact: db=%s unable to remove marker probe %s\n' "$db" "$probe" >&2
    return 1
  fi
  return 0
}

ensure_repair_marker_paths_writable() {
  db="$1"
  remote="$2"

  ensure_compact_marker_writable "$quarantine_dir" "$db" || return 1
  ensure_compact_marker_writable "$pending_gc_dir" "$db" || return 1
  if [ -n "$remote" ]; then
    ensure_compact_marker_writable "$pending_push_dir" "$db" || return 1
  fi
  return 0
}

write_pending_push_marker() {
  db="$1"
  remote="$2"
  expected_remote_head="${3:-}"
  expected_remote_head_verified="${4:-0}"
  compacted_from_head="${5:-}"
  reason="$6"
  local_branch="${7:-main}"
  remote_branch="${8:-$local_branch}"

  write_compact_marker "${push_marker_dir:-$pending_push_dir}" "${push_marker_key:-$db}" "$reason" \
    "remote=$remote" \
    "expected_remote_head=$expected_remote_head" \
    "expected_remote_head_verified=$expected_remote_head_verified" \
    "compacted_from_head=$compacted_from_head" \
    "local_branch=$local_branch" \
    "remote_branch=$remote_branch"
}

write_pending_gc_marker() {
  _pg_db="$1"
  _pg_reason="$2"
  _pg_remote="${3:-}"
  _pg_expected_remote_head="${4:-}"
  _pg_expected_remote_head_verified="${5:-0}"
  _pg_compacted_from_head="${6:-}"
  _pg_local_branch="${7:-main}"
  _pg_remote_branch="${8:-$_pg_local_branch}"

  write_compact_marker "$pending_gc_dir" "$_pg_db" "$_pg_reason" \
    "remote=$_pg_remote" \
    "expected_remote_head=$_pg_expected_remote_head" \
    "expected_remote_head_verified=$_pg_expected_remote_head_verified" \
    "compacted_from_head=$_pg_compacted_from_head" \
    "local_branch=$_pg_local_branch" \
    "remote_branch=$_pg_remote_branch"
}

compact_marker_value() {
  dir="$1"
  db="$2"
  key="$3"
  marker=$(compact_marker_path "$dir" "$db")
  [ -f "$marker" ] || return 1
  awk -v prefix="$key=" 'index($0, prefix) == 1 { print substr($0, length(prefix) + 1); exit }' "$marker"
}

compact_marker_summary_value() {
  dir="$1"
  db="$2"
  key="$3"
  value=$(compact_marker_value "$dir" "$db" "$key" || true)
  if [ -n "$value" ]; then
    printf ' %s=%s' "$key" "$value"
  fi
}

print_existing_quarantine_marker() {
  db="$1"
  marker="$2"
  reason="$3"
  created_at="$4"

  printf 'compact: db=%s integrity quarantine marker exists at %s reason=%s created_at=%s%s%s%s%s%s%s%s%s%s%s%s%s%s%s — manual intervention required before compaction or GC\n' \
    "$db" "$marker" "${reason:-<unknown>}" "${created_at:-<unknown>}" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" integrity_table_drift)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" database_value_hash_drift)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" flatten_preflight_head)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" flatten_preflight_ref)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" flatten_pre_reset_head)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" flatten_pre_reset_ref)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" flatten_head)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" flatten_post_verify_head)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" live_gate_failed_step)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" live_gate_failure)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" live_gate_probe_failure)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" live_gate_data_dir_entry_after)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" live_gate_pre_compaction_head)" \
    "$(compact_marker_summary_value "$quarantine_dir" "$db" decision)" >&2
  if [ "$reason" = "$live_gate_quarantine_reason" ]; then
    printf 'compact: db=%s quarantine recovery: restore the database from a backup only if %s is gone; if it is still on disk, restart the Dolt server (gc dolt restart) instead. Confirm the server serves it with gc dolt sql -q "USE %s; SELECT HASHOF('"'"'HEAD'"'"')" (compare that HEAD with the pre-compaction HEAD=%s) and gc bd list --rig <rig> --limit 1, then remove %s and any pending-GC or pending-push marker that predates the restore, and rerun gc dolt compact --dry-run --only-db %s; see "Compact Quarantine Reasons" in docs/troubleshooting/dolt-bloat-recovery.md\n' \
      "$db" "$(live_gate_data_dir_entry "$db")" "$db" "$(compact_marker_value "$quarantine_dir" "$db" live_gate_pre_compaction_head || true)" "$marker" "$db" >&2
    return 0
  fi
  printf 'compact: db=%s quarantine recovery: keep marker unless git status is clean, the Dolt server is reachable, live bead queries are healthy, and marker diff/hash evidence proves no data loss (DOLT_DIFF_STAT and DOLT_SCHEMA_DIFF the flatten window against flatten_head, from the flatten_pre_reset_ref branch when the marker names one and the flatten_preflight_ref branch otherwise, because auto-GC collects the raw hashes); then remove %s and rerun gc dolt compact --gc-only --only-db %s\n' \
    "$db" "$marker" "$db" >&2
}

write_quarantine_marker() {
  db="$1"
  reason="$2"
  shift 2

  write_compact_marker "$quarantine_dir" "$db" "$reason" \
    "flatten_preflight_head=${head:-}" \
    "flatten_preflight_ref=${flatten_preflight_ref:-}" \
    "flatten_pre_reset_head=${head_before_reset:-}" \
    "flatten_pre_reset_ref=${flatten_pre_reset_ref:-}" \
    "flatten_head=${flatten_head:-}" \
    "flatten_post_verify_head=${post_verify_head:-}" \
    "preflight_db_value_hash=${preflight_hash:-}" \
    "postflight_db_value_hash=${postflight_hash:-}" \
    "decision=preserve_marker_manual_review_required" \
    "clear_decision=clear_only_after_clean_worktree_reachable_server_healthy_bead_queries_and_diff_hash_evidence_proves_no_loss" \
    "$@"
}

# parse_compact_timestamp TIMESTAMP
#   Parses a UTC "%Y-%m-%dT%H:%M:%SZ" marker timestamp field to epoch
#   seconds, trying GNU date then BSD date. Empty or non-timestamp-charset
#   input fails without invoking date.
parse_compact_timestamp() {
  _pt_ts="$1"
  [ -n "$_pt_ts" ] || return 1
  case "$_pt_ts" in
    *[!0-9TZ:.-]*)
      return 1
      ;;
  esac
  date -u -d "$_pt_ts" +%s 2>/dev/null ||
    date -ju -f "%Y-%m-%dT%H:%M:%SZ" "$_pt_ts" +%s 2>/dev/null
}

compact_marker_created_at_epoch() {
  dir="$1"
  db="$2"
  created_at=$(compact_marker_value "$dir" "$db" created_at || true)
  parse_compact_timestamp "$created_at"
}

# Stale pending-push bookkeeping. A marker older than pending_push_max_age_secs
# used to be refused forever ("manual review required"), so a push that died
# once to a transient failure (e.g. the managed sql-server's read_timeout)
# stayed stranded until a human noticed. The gate now grants ONE automatic
# retry before it fails closed. That retry bookkeeping lives in a sidecar next
# to the marker (<marker>.retry-state) rather than in the marker itself,
# because a failed retry rewrites the marker (write_compact_marker preserves
# only created_at) and would erase any in-marker field. The sidecar is bound
# to the marker it describes through marker_created_at, so a marker that is
# removed and later re-created starts over with a fresh retry;
# clear_compact_marker drops the sidecar with the marker, and removing just
# the sidecar grants another automatic retry. Alerting stays with the shared
# marker_should_notify / record_marker_notify_state bookkeeping — this gate
# only decides whether a retry is still owed.
pending_push_retry_state_path() {
  printf '%s/%s.retry-state\n' "$1" "$2"
}

pending_push_retry_state_value() {
  _rs_state=$(pending_push_retry_state_path "$1" "$2")
  [ -f "$_rs_state" ] && [ -r "$_rs_state" ] || return 1
  awk -v prefix="$3=" 'index($0, prefix) == 1 { print substr($0, length(prefix) + 1); exit }' "$_rs_state"
}

# pending_push_retry_state_current DIR DB
#   True when the sidecar describes the marker currently on disk (same
#   created_at). Anything else counts as no state at all.
pending_push_retry_state_current() {
  _rs_marker_created=$(compact_marker_value "$1" "$2" created_at || true)
  _rs_state_created=$(pending_push_retry_state_value "$1" "$2" marker_created_at || true)
  [ -n "$_rs_marker_created" ] && [ "$_rs_marker_created" = "$_rs_state_created" ]
}

pending_push_stale_retry_attempted() {
  pending_push_retry_state_current "$1" "$2" || return 1
  [ "$(pending_push_retry_state_value "$1" "$2" stale_retry_attempted || true)" = "1" ]
}

# record_pending_push_retry_state DIR DB
#   Stamps the single automatic retry for the marker currently on disk. A
#   write failure is a silent no-op — bookkeeping must never block compaction
#   (worst case one extra retry, never a stranded push).
record_pending_push_retry_state() {
  dir="$1"
  db="$2"

  _rs_marker_created=$(compact_marker_value "$dir" "$db" created_at || true)
  [ -n "$_rs_marker_created" ] || return 0

  _rs_attempted_at=""
  if pending_push_retry_state_current "$dir" "$db"; then
    _rs_attempted_at=$(pending_push_retry_state_value "$dir" "$db" stale_retry_at || true)
  fi
  [ -n "$_rs_attempted_at" ] || _rs_attempted_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)

  _rs_old_umask=$(umask)
  umask 077
  _rs_tmp=$(mktemp "$dir/$db.retry-state.tmp.XXXXXX") || {
    umask "$_rs_old_umask"
    return 0
  }
  umask "$_rs_old_umask"
  if ! {
    printf 'db=%s\n' "$db"
    printf 'marker_created_at=%s\n' "$_rs_marker_created"
    printf 'stale_retry_attempted=%s\n' 1
    printf 'stale_retry_at=%s\n' "$_rs_attempted_at"
  } > "$_rs_tmp" 2>/dev/null; then
    rm -f "$_rs_tmp"
    return 0
  fi
  mv -f "$_rs_tmp" "$(pending_push_retry_state_path "$dir" "$db")" || rm -f "$_rs_tmp"
  return 0
}

# ensure_remote_push_retry_fresh DIR DB MARKER_LABEL
#   Age gate for a deferred remote push. Fresh markers retry every run. A
#   marker past pending_push_max_age_secs gets exactly one automatic retry
#   (return 0 once); when it is still present on the next run the gate fails
#   closed with the manual-review message and alerts. The alert event fires
#   every cycle; the alert mail is gated by marker_should_notify so a stranded
#   marker pages on first detection and then again only after the renotify
#   backstop elapses, instead of on every single cycle. Dry runs report the
#   decision without consuming the retry, recording state, or alerting.
ensure_remote_push_retry_fresh() {
  dir="$1"
  db="$2"
  marker_label="$3"

  created_epoch=$(compact_marker_created_at_epoch "$dir" "$db" || true)
  if [ -z "$created_epoch" ]; then
    printf 'compact: db=%s %s marker has missing or invalid created_at — manual review required before remote push retry\n' \
      "$db" "$marker_label" >&2
    return 1
  fi
  now_epoch=$(date -u +%s)
  age_secs=$(( now_epoch - created_epoch ))
  if [ "$age_secs" -lt 0 ]; then
    age_secs=0
  fi
  if [ "$age_secs" -le "$pending_push_max_age_secs" ]; then
    return 0
  fi

  if ! pending_push_stale_retry_attempted "$dir" "$db"; then
    if [ -n "$dry_run" ]; then
      printf 'compact: db=%s %s marker is stale age=%ss max_age=%ss — dry-run (would attempt one automatic remote push retry before manual review)\n' \
        "$db" "$marker_label" "$age_secs" "$pending_push_max_age_secs" >&2
      return 0
    fi
    printf 'compact: db=%s %s marker is stale age=%ss max_age=%ss — attempting one automatic remote push retry before manual review\n' \
      "$db" "$marker_label" "$age_secs" "$pending_push_max_age_secs" >&2
    record_pending_push_retry_state "$dir" "$db"
    return 0
  fi

  stale_reason="$marker_label marker is stale"
  stale_marker_path=$(compact_marker_path "$dir" "$db")
  stale_marker_type=$(basename "$dir")
  stale_created_at=$(compact_marker_value "$dir" "$db" created_at || true)
  stale_state_path=$(pending_push_retry_state_path "$dir" "$db")
  stale_retry_at=$(pending_push_retry_state_value "$dir" "$db" stale_retry_at || true)
  printf 'compact: db=%s %s marker is stale age=%ss max_age=%ss and the automatic retry at %s did not clear it — manual review required before remote push retry (remove %s to grant another automatic retry)\n' \
    "$db" "$marker_label" "$age_secs" "$pending_push_max_age_secs" "${stale_retry_at:-<unknown>}" "$stale_state_path" >&2
  if [ -n "$dry_run" ]; then
    return 1
  fi
  emit_compact_quarantine_event "$db" "$stale_marker_type" "$stale_marker_path" "$stale_reason" "$stale_created_at"
  if marker_should_notify "$dir" "$db" "$stale_reason" "$compact_renotify_backstop_secs"; then
    stale_seen_count=$(compact_notify_state_value "$dir" "$db" seen_count || true)
    case "$stale_seen_count" in ''|*[!0-9]*) stale_seen_count=0 ;; esac
    if mail_compact_quarantine_alert "$db" "$stale_marker_type" "$stale_marker_path" "$stale_reason age=${age_secs}s seen=$((stale_seen_count + 1))" "$stale_created_at"; then
      record_marker_notify_state "$dir" "$db" "$stale_reason" 1
    else
      record_marker_notify_state "$dir" "$db" "$stale_reason" 0 "$quarantine_notify_error"
    fi
  else
    printf 'compact: db=%s %s stale-marker alert already sent at %s — not re-alerting until the renotify backstop elapses\n' \
      "$db" "$marker_label" "$(compact_notify_state_value "$dir" "$db" last_notified_ts || true)" >&2
    record_marker_notify_state "$dir" "$db" "$stale_reason" 0
  fi
  return 1
}

recover_legacy_pending_push_contract() {
  db="$1"

  legacy_remote=$(select_remote "$db") || return 1
  if [ -z "$legacy_remote" ]; then
    printf 'compact: db=%s legacy pending_push marker recovery found no remote — manual intervention required\n' \
      "$db" >&2
    return 1
  fi
  valid_remote_name "$legacy_remote" || {
    printf 'compact: db=%s legacy pending_push marker recovery found invalid remote=%s — manual intervention required\n' \
      "$db" "$legacy_remote" >&2
    return 1
  }

  legacy_active=$(query_single_cell "$db" "active branch probe failed" "SELECT active_branch()" 2>/dev/null || true)
  if [ -z "$legacy_active" ] || ! valid_branch_name "$legacy_active"; then
    printf 'compact: db=%s legacy pending_push marker recovery requires resolved active branch — manual intervention required\n' \
      "$db" >&2
    return 1
  fi

  legacy_override=$(refspec_env_value "$db") || return 1
  if [ -n "$legacy_override" ]; then
    legacy_parts=$(refspec_parts "$legacy_override") || {
      printf 'compact: db=%s legacy pending_push marker recovery found invalid refspec override=%s — manual intervention required\n' \
        "$db" "$legacy_override" >&2
      return 1
    }
    legacy_local_branch=$(printf '%s\n' "$legacy_parts" | sed -n '1p')
    legacy_remote_branch=$(printf '%s\n' "$legacy_parts" | sed -n '2p')
    if [ "$legacy_local_branch" != "$legacy_active" ]; then
      printf 'compact: db=%s legacy pending_push marker recovery local branch=%s does not match active branch=%s — manual intervention required\n' \
        "$db" "$legacy_local_branch" "$legacy_active" >&2
      return 1
    fi
  else
    legacy_local_branch="$legacy_active"
    legacy_remote_branch="$legacy_active"
  fi

  legacy_remote_head=$(remote_branch_head "$db" "$legacy_remote" "$legacy_remote_branch") || return 1
  if [ -z "$legacy_remote_head" ]; then
    printf 'compact: db=%s legacy pending_push marker recovery requires non-empty remote HEAD — manual intervention required\n' \
      "$db" >&2
    return 1
  fi
  case "$legacy_remote_head" in
    *[!A-Za-z0-9]*)
      printf 'compact: db=%s legacy pending_push marker recovery found invalid remote HEAD=%s — manual intervention required\n' \
        "$db" "$legacy_remote_head" >&2
      return 1
      ;;
  esac

  legacy_in_local=$(commit_exists_in_local_log "$db" "$legacy_remote_head") || return 1
  if [ "$legacy_in_local" != "1" ]; then
    printf 'compact: db=%s legacy pending_push marker recovery requires remote HEAD=%s in local history; got=%s — manual intervention required\n' \
      "$db" "$legacy_remote_head" "${legacy_in_local:-<empty>}" >&2
    return 1
  fi

  printf '%s\n%s\n%s\n%s\n' "$legacy_remote" "$legacy_local_branch" "$legacy_remote_branch" "$legacy_remote_head"
  return 0
}

clear_compact_marker() {
  dir="$1"
  db="$2"
  rm -f "$(compact_marker_path "$dir" "$db")" "$(pending_push_retry_state_path "$dir" "$db")"
}

# explain_full_gc_cancellation DB ERR_FILE ELAPSED
#   One extra stderr line after a failed
#   CALL DOLT_GC('--full', '--archive-level=0') that ended the
#   way a sql-server read deadline ends a statement. The sql-server reports a
#   statement that outran listener.read_timeout_millis as `connection was
#   closed` or `row read wait bigger than connection timeout` (the pair
#   mol-dog-backup.sh classifies for `dolt backup sync`); DOLT_GC also surfaces
#   the kill as `context canceled` through its own context, so this set is a
#   superset of that one. DOLT_GC produces no rows until it finishes, so the
#   timeout caps the whole reclaim.
#
#   The signature alone cannot tell the deadline from another cancellation (a
#   server stop or restart, a dropped connection). ELAPSED is the statement's
#   wall time, measured from before it started, so a deadline kill always has
#   ELAPSED >= ceiling - 1s; the ceiling is blamed only when ELAPSED reached it.
#   Both managed config writers render the file right before they launch the
#   server, so it holds the running server's value. GC_DOLT_READ_TIMEOUT_MILLIS
#   in this command's env is not read: it carries city.toml's current value,
#   which an edit makes differ from the running server's until gc dolt restart.
#   With no readable config the line is hedged. An explicit external-local
#   target reads only GC_DOLT_CONFIG_FILE, never the managed pack state, and
#   gets a target-neutral remedy.
explain_full_gc_cancellation() {
  db="$1"
  err_file="$2"
  gc_elapsed="$3"
  [ -s "$err_file" ] || return 0
  gc_stderr=$(tr '\n' ' ' <"$err_file")
  case "$gc_stderr" in
    *"connection was closed"*|*"row read wait bigger than connection timeout"*|*"context canceled"*) ;;
    *) return 0 ;;
  esac
  if [ "$explicit_external_local_dolt" = "1" ]; then
    gc_server="sql-server"
    gc_server_config="${GC_DOLT_CONFIG_FILE:-}"
    gc_remedy="raise it in that sql-server's own config, then restart the server"
  else
    gc_server="managed sql-server"
    gc_server_config="${GC_DOLT_CONFIG_FILE:-${DOLT_STATE_DIR:-}/dolt-config.yaml}"
    gc_remedy='raise it via city.toml [dolt] read_timeout_millis (keep it under half of write_timeout_millis), then gc dolt restart (see docs/troubleshooting/dolt-bloat-recovery.md "A full GC canceled at the read timeout")'
  fi
  gc_ceiling=""
  if [ -n "$gc_server_config" ] && [ -r "$gc_server_config" ]; then
    gc_ceiling=$(sed -n 's/^[[:space:]]*read_timeout_millis:[[:space:]]*\([1-9][0-9]*\).*/\1/p' "$gc_server_config" | sed -n '1p')
  fi
  if [ -z "$gc_ceiling" ]; then
    printf 'compact: db=%s DOLT_GC was canceled after %ss, most likely by the %s at its listener.read_timeout_millis ceiling — DOLT_GC produces no rows until it finishes, so that timeout caps the whole reclaim; if the sql-server log shows an i/o timeout on that connection, %s\n' \
      "$db" "$gc_elapsed" "$gc_server" "$gc_remedy" >&2
    return 0
  fi
  if [ "$(( (gc_elapsed + 1) * 1000 ))" -lt "$gc_ceiling" ]; then
    printf 'compact: db=%s DOLT_GC was canceled after %ss, before the listener.read_timeout_millis=%s ceiling in %s, so that timeout did not end it — look in the sql-server log for a stop, restart, or dropped connection\n' \
      "$db" "$gc_elapsed" "$gc_ceiling" "$gc_server_config" >&2
    return 0
  fi
  printf 'compact: db=%s the %s ended DOLT_GC after %ss at its listener.read_timeout_millis=%s ceiling in %s — DOLT_GC produces no rows until it finishes, so that timeout caps the whole reclaim and the next full GC hits the same ceiling; %s\n' \
    "$db" "$gc_server" "$gc_elapsed" "$gc_ceiling" "$gc_server_config" "$gc_remedy" >&2
}

# Live-database gate. A flatten or DOLT_GC rewrites a live database's storage
# under the running sql-server, and a rewrite that goes wrong can leave the
# database out of the data dir while the statement itself reports success. Every
# per-database pass that reaches a storage rewrite arms the gate immediately
# before its first rewrite and checks it after each one: a database whose
# <data_dir>/<db>/.dolt directory was present before the pass must still be
# present, and the server must still serve the database with a resolvable HEAD.
# A failed check quarantines the database, sets live_gate_failed, and makes the
# pass return 1 before any further statement touches the database.
#
# The gate state is shared shell globals (POSIX sh has no locals), so every
# helper uses an _lg_ prefix and must run in the current shell, never in a
# pipeline or command substitution.
live_gate_quarantine_reason="live database unavailable after compaction"
live_probe_query="SELECT CONCAT(DATABASE(), ':', HASHOF('HEAD'))"

# live_gate_reset clears the gate state at the start of each database pass.
live_gate_reset() {
  live_gate_armed=0
  live_gate_failed=0
  live_gate_failed_step=""
  live_gate_steps=""
  live_gate_dir_before=""
  live_gate_pre_head=""
  live_probe_head=""
  live_probe_failure=""
}

# live_gate_data_dir_entry DB prints the local data-dir entry the gate watches.
live_gate_data_dir_entry() {
  printf '%s/%s/.dolt\n' "$DOLT_DATA_DIR" "$1"
}

# live_gate_dir_state DB prints present or absent for the watched entry.
live_gate_dir_state() {
  if [ -d "$(live_gate_data_dir_entry "$1")" ]; then
    printf 'present\n'
  else
    printf 'absent\n'
  fi
}

# live_gate_probe DB asks the server which database it serves under DB and the
# HEAD it resolves there. It returns 0 with live_probe_head set when the answer
# names DB (case-insensitively) and a non-empty alphanumeric HEAD, and 1 with a
# single-line live_probe_failure otherwise. The HEAD may differ from the
# pre-rewrite HEAD: a flatten moves it on purpose.
live_gate_probe() {
  _lg_db="$1"
  live_probe_head=""
  live_probe_failure=""
  _lg_out=$(mktemp)
  _lg_err=$(mktemp)
  _lg_rc=0
  dolt_query_bounded "$live_probe_timeout" "$_lg_db" "$live_probe_query" >"$_lg_out" 2>"$_lg_err" || _lg_rc=$?
  _lg_cell=$(awk 'NR==4 {gsub(/[| ]/, ""); print; exit}' "$_lg_out")
  _lg_detail=$(tr '\n\r\t' '   ' < "$_lg_err" | sed 's/  */ /g; s/^ //; s/ $//' | cut -c1-300)
  rm -f "$_lg_out" "$_lg_err"
  if [ "$_lg_rc" -eq 124 ]; then
    live_probe_failure="probe timed out after ${live_probe_timeout}s"
    return 1
  fi
  if [ "$_lg_rc" -ne 0 ]; then
    live_probe_failure="probe failed rc=$_lg_rc: ${_lg_detail:-no server error}"
    return 1
  fi
  case "$_lg_cell" in
    *:*) ;;
    *)
      live_probe_failure="probe returned no database:HEAD answer (got '$_lg_cell')"
      return 1
      ;;
  esac
  _lg_served_db="${_lg_cell%%:*}"
  _lg_served_head="${_lg_cell#*:}"
  if [ "$(printf '%s' "$_lg_served_db" | tr '[:upper:]' '[:lower:]')" != "$(printf '%s' "$_lg_db" | tr '[:upper:]' '[:lower:]')" ]; then
    live_probe_failure="probe served database '$_lg_served_db', not '$_lg_db'"
    return 1
  fi
  case "$_lg_served_head" in
    ''|*[!0-9A-Za-z]*)
      live_probe_failure="probe returned unresolvable HEAD '$_lg_served_head'"
      return 1
      ;;
  esac
  live_probe_head="$_lg_served_head"
  return 0
}

# live_gate_probe_served DB runs live_gate_probe up to live_probe_attempts
# times, waiting live_probe_delay seconds between attempts, so a server that
# recovers from a brief stall after a rewrite is not quarantined. It logs each
# failed attempt and a recovery, and leaves live_probe_failure set to the last
# failure when every attempt fails.
live_gate_probe_served() {
  _lg_attempt=1
  while :; do
    if live_gate_probe "$1"; then
      if [ "$_lg_attempt" -gt 1 ]; then
        printf 'compact: db=%s live probe recovered on attempt %s/%s\n' \
          "$1" "$_lg_attempt" "$live_probe_attempts" >&2
      fi
      return 0
    fi
    printf 'compact: db=%s live probe attempt %s/%s failed: %s\n' \
      "$1" "$_lg_attempt" "$live_probe_attempts" "$live_probe_failure" >&2
    if [ "$_lg_attempt" -ge "$live_probe_attempts" ]; then
      return 1
    fi
    sleep "$live_probe_delay"
    _lg_attempt=$((_lg_attempt + 1))
  done
}

# live_gate_arm DB STEP PRE_HEAD records the pre-rewrite evidence the first
# time a pass arms the gate; later arms in the same pass keep that baseline and
# only append STEP to the list of rewrites the pass ran. A pass whose first
# rewrite is a GC has no preflight HEAD, so an empty PRE_HEAD makes the gate
# probe for one. A database the server does not serve before the GC is an
# ordinary failure: the arm returns 1, the GC never starts, and nothing is
# quarantined.
live_gate_arm() {
  _lg_db="$1"
  _lg_step="$2"
  if [ "$live_gate_armed" = "1" ]; then
    live_gate_steps="$live_gate_steps,$_lg_step"
    return 0
  fi
  live_gate_dir_before=$(live_gate_dir_state "$_lg_db")
  live_gate_pre_head="$3"
  if [ -z "$live_gate_pre_head" ]; then
    if ! live_gate_probe_served "$_lg_db"; then
      printf 'compact: db=%s live database baseline probe failed before %s: %s — not starting the rewrite\n' \
        "$_lg_db" "$_lg_step" "$live_probe_failure" >&2
      return 1
    fi
    live_gate_pre_head="$live_probe_head"
  fi
  live_gate_steps="$_lg_step"
  live_gate_armed=1
  return 0
}

# live_gate_check DB STEP runs after the rewrite STEP, whatever its exit
# status. It returns 0 when the database is still live and 1, after
# quarantining it, when it is not.
live_gate_check() {
  _lg_db="$1"
  _lg_step="$2"
  _lg_entry=$(live_gate_data_dir_entry "$_lg_db")
  _lg_dir_after=$(live_gate_dir_state "$_lg_db")
  if [ "$live_gate_dir_before" = "present" ] && [ "$_lg_dir_after" != "present" ]; then
    # Probe anyway so the marker records what the server says about it.
    live_gate_probe "$_lg_db" || true
    live_gate_fail "$_lg_db" "$_lg_step" "$_lg_entry" "$_lg_dir_after" "data-dir entry $_lg_entry disappeared"
    return 1
  fi
  if live_gate_probe_served "$_lg_db"; then
    return 0
  fi
  live_gate_fail "$_lg_db" "$_lg_step" "$_lg_entry" "$_lg_dir_after" "served-HEAD probe failed"
  return 1
}

# live_gate_fail DB STEP ENTRY DIR_AFTER WHY records the failed gate and writes
# the quarantine marker; write_compact_marker raises the quarantine event and
# mail. The run aborts on live_gate_failed even when the marker cannot be
# written, so the evidence then goes to stderr instead.
live_gate_fail() {
  _lg_db="$1"
  _lg_step="$2"
  _lg_entry="$3"
  _lg_dir_after="$4"
  _lg_why="$5"
  live_gate_failed=1
  live_gate_failed_step="$_lg_step"
  _lg_probe_failure="${live_probe_failure:-none (served $_lg_db:$live_probe_head)}"
  printf 'compact: db=%s live database gate failed after %s: %s (probe=%s data_dir_entry=%s before=%s after=%s pre_compaction_head=%s) — quarantining\n' \
    "$_lg_db" "$_lg_step" "$_lg_why" "$_lg_probe_failure" "$_lg_entry" "$live_gate_dir_before" "$_lg_dir_after" "${live_gate_pre_head:-<unknown>}" >&2
  if ! write_compact_marker "$quarantine_dir" "$_lg_db" "$live_gate_quarantine_reason" \
    "live_gate_steps=$live_gate_steps" \
    "live_gate_failed_step=$_lg_step" \
    "live_gate_failure=$_lg_why" \
    "live_gate_probe_failure=$_lg_probe_failure" \
    "live_gate_data_dir_entry=$_lg_entry" \
    "live_gate_data_dir_entry_before=$live_gate_dir_before" \
    "live_gate_data_dir_entry_after=$_lg_dir_after" \
    "live_gate_pre_compaction_head=$live_gate_pre_head" \
    "decision=preserve_marker_manual_review_required" \
    "clear_decision=clear_only_after_restoring_the_database_and_verifying_resolvable_head_and_healthy_bead_data"; then
    printf 'compact: db=%s unable to write the live-database quarantine marker; the run still aborts — restore the database before compacting it again\n' \
      "$_lg_db" >&2
  fi
  return 0
}

# live_session_count DB — prints how many sessions are connected to DB. The
# probe selects no database (no --use-db), so its own connection is not counted
# in information_schema.processlist. Reads the same information_schema.processlist
# surface as ProbeLiveSessions in cmd/gc/dolt_cleanup_drop.go, filtered to one
# database. Any error, timeout, or non-numeric answer returns non-zero.
live_session_count() {
  probe_db="$1"
  valid_database_name "$probe_db" || return 1
  export DOLT_CLI_PASSWORD="${GC_DOLT_PASSWORD:-}"
  probe_out=$(run_bounded "$live_session_probe_timeout" \
    dolt --host "$host" --port "$GC_DOLT_PORT" \
    --user "$GC_DOLT_USER" --no-tls \
    sql -r tabular -q "SELECT COUNT(*) FROM information_schema.processlist WHERE db = '$probe_db'") || return 1
  probe_count=$(printf '%s\n' "$probe_out" | awk 'NR==4 {gsub(/[| ]/, ""); print; exit}')
  case "$probe_count" in
    ""|*[!0-9]*) return 1 ;;
  esac
  printf '%s\n' "$probe_count"
}

# gc_live_session_gate DB — run immediately before every CALL DOLT_GC. DOLT_GC
# also collects dolt_ignore'd tables (mail, wisps) that no retention policy
# protects, so GC only runs on a database no session is connected to. Returns
# 0 to proceed, 1 when sessions are connected (a routine skip), 2 when the
# probe failed (fail-closed: not confirmed quiescent is not quiescent).
# --force logs and proceeds in both cases.
#
# This is a point-in-time check, not a lock: a session can connect between the
# probe and the CALL DOLT_GC that follows, and nothing here fences it. The
# conservative any-connection bar lowers the odds; retries give a busy database
# another chance to be seen idle. Neither closes the window.
gc_live_session_gate() {
  gate_db="$1"
  gate_rc=0
  gate_err_tmp=$(mktemp)
  gate_count=$(live_session_count "$gate_db" 2>"$gate_err_tmp") || gate_rc=$?
  if [ "$gate_rc" -ne 0 ]; then
    emit_error_file "$gate_db" "$gate_err_tmp"
    rm -f "$gate_err_tmp"
    if [ "$force_gc" = "1" ]; then
      printf 'compact: db=%s live-session probe failed rc=%s — running DOLT_GC anyway (--force)\n' "$gate_db" "$gate_rc" >&2
      return 0
    fi
    printf 'compact: db=%s live-session probe failed rc=%s — cannot confirm the database is quiescent, skipping DOLT_GC; re-run with --force to override\n' \
      "$gate_db" "$gate_rc" >&2
    return 2
  fi
  rm -f "$gate_err_tmp"
  [ "$gate_count" -gt 0 ] || return 0
  if [ "$force_gc" = "1" ]; then
    printf 'compact: db=%s %s live session(s) connected — running DOLT_GC anyway (--force)\n' "$gate_db" "$gate_count" >&2
    return 0
  fi
  printf 'compact: db=%s %s live session(s) connected — skipping DOLT_GC to protect dolt_ignore'"'"'d tables; re-run with --force to override\n' \
    "$gate_db" "$gate_count" >&2
  return 1
}

# Every GC here passes --archive-level=0: Dolt 2.3.3-2.5.1 default to
# SimpleArchive, which duplicates its zstd dictionaries once an archive holds
# more than 256, and each duplicate pins about 137 KB of C memory for the whole
# GC, enough to OOM a large store (ga-rgwfyg4). Level 0 writes classic table
# files instead.
run_full_gc() {
  db="$1"
  failure_prefix="$2"
  success_prefix="$3"
  start="$4"
  gc_step="$5"

  gc_live_session_gate "$db" || return 1
  live_gate_arm "$db" "$gc_step" "" || return 1
  printf "compact: db=%s — running DOLT_GC('--full', '--archive-level=0')...\n" "$db"
  gc_rc=0
  gc_err_tmp=$(mktemp)
  gc_start=$(date +%s)
  dolt_query "$db" "CALL DOLT_GC('--full', '--archive-level=0')" >/dev/null 2>"$gc_err_tmp" || gc_rc=$?

  elapsed=$(( $(date +%s) - start ))
  gc_elapsed=$(( $(date +%s) - gc_start ))
  if [ "$gc_rc" -ne 0 ]; then
    printf 'compact: db=%s %s DOLT_GC failed rc=%s duration=%ss\n' \
      "$db" "$failure_prefix" "$gc_rc" "$elapsed" >&2
    emit_error_file "$db" "$gc_err_tmp"
    explain_full_gc_cancellation "$db" "$gc_err_tmp" "$gc_elapsed"
    rm -f "$gc_err_tmp"
    live_gate_check "$db" "$gc_step" || return 1
    return 1
  fi
  rm -f "$gc_err_tmp"
  compact_gc_ran=1
  live_gate_check "$db" "$gc_step" || return 1

  printf 'compact: db=%s %s duration=%ss — ok\n' \
    "$db" "$success_prefix" "$elapsed"
  return 0
}

push_remote_after_compaction() {
  db="$1"
  remote="$2"
  expected_remote_head="${3:-}"
  expected_remote_head_verified="${4:-0}"
  push_context="${5:-initial}"
  compacted_from_head="${6:-}"
  local_branch="${7:-main}"
  remote_branch="${8:-$local_branch}"
  push_marker_dir="${9:-$pending_push_dir}"
  push_marker_key="${10:-$db}"
  [ -n "$remote" ] || return 0
  valid_branch_name "$local_branch" || {
    printf 'compact: db=%s invalid local branch=%s before remote push\n' "$db" "$local_branch" >&2
    return 1
  }
  valid_branch_name "$remote_branch" || {
    printf 'compact: db=%s invalid remote branch=%s before remote push\n' "$db" "$remote_branch" >&2
    return 1
  }

  if skip_fetch_for_db "$db"; then
    # skip-fetch opt-out (#2361): the pre-push fetch carries the same managed-
    # server crash risk as the pre-flatten one (B23 sibling). Skip both the fetch
    # and the force-push; local compaction already succeeded, so record a pending-
    # push marker and defer remote sync until credentials are wired.
    printf 'compact: db=%s remote=%s — skip-fetch set, deferring remote push after local compaction\n' \
      "$db" "$remote"
    write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
      "flatten and full GC succeeded but remote push deferred by skip-fetch" "$local_branch" "$remote_branch" || return 1
    return 0
  fi

  fetch_rc=0
  fetch_err_tmp=$(mktemp)
  fetch_remote "$db" "$remote" >/dev/null 2>"$fetch_err_tmp" || fetch_rc=$?
  if [ "$fetch_rc" -ne 0 ]; then
    printf 'compact: db=%s remote=%s fetch failed rc=%s before push after local compaction\n' \
      "$db" "$remote" "$fetch_rc" >&2
    emit_error_file "$db" "$fetch_err_tmp"
    rm -f "$fetch_err_tmp"
    write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
      "flatten and full GC succeeded but remote fetch before push failed" "$local_branch" "$remote_branch" || return 1
    return 0
  fi
  rm -f "$fetch_err_tmp"

  if ! latest_remote_head=$(remote_branch_head "$db" "$remote" "$remote_branch"); then
    printf 'compact: db=%s remote=%s HEAD probe failed before push after local compaction\n' \
      "$db" "$remote" >&2
    write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
      "flatten and full GC succeeded but remote HEAD probe before push failed" "$local_branch" "$remote_branch" || return 1
    return 0
  fi
  if [ -n "$latest_remote_head" ]; then
    case "$latest_remote_head" in
      *[!A-Za-z0-9]*)
        printf 'compact: db=%s remote=%s returned invalid HEAD=%s before push — fail\n' \
          "$db" "$remote" "$latest_remote_head" >&2
        write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
          "flatten and full GC succeeded but remote HEAD before push was invalid" "$local_branch" "$remote_branch" || return 1
        return 0
        ;;
    esac
  fi
  if [ "$latest_remote_head" != "$expected_remote_head" ]; then
    if [ -z "$expected_remote_head" ] && [ -n "$latest_remote_head" ]; then
      printf 'compact: db=%s remote=%s recovered HEAD=%s after unknown preflight HEAD — verifying before push\n' \
        "$db" "$remote" "$latest_remote_head"
      expected_remote_head="$latest_remote_head"
      expected_remote_head_verified=0
    elif [ "$push_context" = "retry" ]; then
      if [ -z "$latest_remote_head" ]; then
        printf 'compact: db=%s remote=%s HEAD changed during pending push retry expected_HEAD=%s got_HEAD=<empty> — deferred for next run; manual reconciliation required if this persists\n' \
          "$db" "$remote" "${expected_remote_head:-<empty>}" >&2
        write_pending_push_marker "$db" "$remote" "" 0 "$compacted_from_head" \
          "remote push retry deferred: remote HEAD changed during pending push retry" "$local_branch" "$remote_branch" || return 1
        return 1
      fi
      printf 'compact: db=%s remote=%s HEAD changed during pending push retry expected_HEAD=%s got_HEAD=%s — verifying latest remote HEAD\n' \
        "$db" "$remote" "${expected_remote_head:-<empty>}" "$latest_remote_head" >&2
      expected_remote_head="$latest_remote_head"
      expected_remote_head_verified=0
    else
      printf 'compact: db=%s remote=%s HEAD changed before push expected_HEAD=%s got_HEAD=%s — leaving local compaction pending remote repair\n' \
        "$db" "$remote" "${expected_remote_head:-<empty>}" "${latest_remote_head:-<empty>}" >&2
      write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
        "flatten and full GC succeeded but remote HEAD changed before push" "$local_branch" "$remote_branch" || return 1
      return 0
    fi
  fi
  if [ -n "$latest_remote_head" ] && [ "$expected_remote_head_verified" != "1" ]; then
    if [ -n "$compacted_from_head" ] && [ "$latest_remote_head" = "$compacted_from_head" ]; then
      expected_remote_head_verified=1
      printf 'compact: db=%s remote=%s HEAD=%s matches compacted source head — retrying push\n' \
        "$db" "$remote" "$latest_remote_head"
    else
      if ! in_local=$(commit_exists_in_local_log "$db" "$latest_remote_head"); then
        printf 'compact: db=%s remote=%s HEAD=%s ancestry probe failed before push after local compaction\n' \
          "$db" "$remote" "$latest_remote_head" >&2
        write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
          "flatten and full GC succeeded but remote ancestry probe before push failed" "$local_branch" "$remote_branch" || return 1
        return 0
      fi
      case "$in_local" in
        1)
          expected_remote_head_verified=1
          printf 'compact: db=%s remote=%s HEAD=%s is now verified in local history — retrying push\n' \
            "$db" "$remote" "$latest_remote_head"
          ;;
        0)
          if [ "$push_context" = "retry" ]; then
            printf 'compact: db=%s remote=%s HEAD=%s remains absent from local history — deferred for next run; manual reconciliation required if this persists\n' \
              "$db" "$remote" "$latest_remote_head" >&2
            write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
              "remote push retry deferred: remote has unique commits not in local history" "$local_branch" "$remote_branch" || return 1
            return 1
          fi
          printf 'compact: db=%s remote=%s HEAD=%s was not verified in local history before flatten — leaving local compaction pending remote repair\n' \
            "$db" "$remote" "$latest_remote_head" >&2
          write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
            "flatten and full GC succeeded but remote has unique commits not in local history" "$local_branch" "$remote_branch" || return 1
          return 0
          ;;
        *)
          printf 'compact: db=%s remote=%s ancestry probe returned invalid value=%s before push after local compaction\n' \
            "$db" "$remote" "$in_local" >&2
          write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
            "flatten and full GC succeeded but remote ancestry probe returned invalid result" "$local_branch" "$remote_branch" || return 1
          return 0
          ;;
      esac
    fi
  fi

  # Capture the tip about to be pushed so the post-push verification below
  # compares against exactly that commit. With no local tip there is nothing
  # to verify a push against, so defer rather than push blind.
  if ! local_push_head=$(local_branch_head "$db" "$local_branch"); then
    printf 'compact: db=%s remote=%s local branch=%s HEAD probe failed before push after local compaction\n' \
      "$db" "$remote" "$local_branch" >&2
    write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
      "flatten and full GC succeeded but local HEAD probe before push failed" "$local_branch" "$remote_branch" || return 1
    return 0
  fi
  case "$local_push_head" in
    ''|*[!A-Za-z0-9]*)
      printf 'compact: db=%s remote=%s local branch=%s returned invalid HEAD=%s before push — fail\n' \
        "$db" "$remote" "$local_branch" "${local_push_head:-<empty>}" >&2
      write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
        "flatten and full GC succeeded but local HEAD before push was invalid" "$local_branch" "$remote_branch" || return 1
      return 0
      ;;
  esac

  push_rc=0
  push_err_tmp=$(mktemp)
  push_remote_refspec "$db" "$remote" "$local_branch" "$remote_branch" >/dev/null 2>"$push_err_tmp" || push_rc=$?
  if [ "$push_rc" -ne 0 ]; then
    printf 'compact: db=%s remote=%s push failed rc=%s after local compaction\n' \
      "$db" "$remote" "$push_rc" >&2
    emit_error_file "$db" "$push_err_tmp"
    rm -f "$push_err_tmp"
    write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
      "flatten and full GC succeeded but remote push failed" "$local_branch" "$remote_branch" || return 1
    return 0
  fi
  rm -f "$push_err_tmp"

  # A zero exit is not proof the push landed. DOLT_PUSH advances the
  # remotes/<remote>/<branch> tracking ref only once the remote has accepted
  # the push, so re-probing it (no second fetch: the tracking ref is local
  # state, and DOLT_FETCH carries the #2361 crash risk) separates a push that
  # completed from one the proxied client abandoned with rc=0 — e.g. when the
  # managed sql-server's read_timeout killed the connection mid-push. Such a
  # push used to be reported as "pushed" with its marker cleared, leaving the
  # remote silently diverged. Mismatch and probe failure both keep the push
  # pending and fail the run so the caller's failure path surfaces it.
  if ! pushed_remote_head=$(remote_branch_head "$db" "$remote" "$remote_branch"); then
    printf 'compact: db=%s remote=%s HEAD probe failed after push rc=0 — push unverified, remote push stays pending\n' \
      "$db" "$remote" >&2
    write_pending_push_marker "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "$compacted_from_head" \
      "remote push reported success but remote HEAD probe after push failed" "$local_branch" "$remote_branch" || return 1
    return 1
  fi
  if [ "$pushed_remote_head" != "$local_push_head" ]; then
    printf 'compact: db=%s remote=%s push reported success rc=0 but remote HEAD=%s does not match local HEAD=%s — push did not land, remote push stays pending\n' \
      "$db" "$remote" "${pushed_remote_head:-<empty>}" "$local_push_head" >&2
    unmoved_remote_head="$pushed_remote_head"
    unmoved_remote_head_verified=0
    case "$unmoved_remote_head" in
      *[!A-Za-z0-9]*)
        unmoved_remote_head=""
        ;;
      *)
        if [ "$unmoved_remote_head" = "$expected_remote_head" ]; then
          unmoved_remote_head_verified="$expected_remote_head_verified"
        fi
        ;;
    esac
    write_pending_push_marker "$db" "$remote" "$unmoved_remote_head" "$unmoved_remote_head_verified" "$compacted_from_head" \
      "remote push reported success but remote HEAD did not move" "$local_branch" "$remote_branch" || return 1
    return 1
  fi
  clear_compact_marker "${push_marker_dir:-$pending_push_dir}" "${push_marker_key:-$db}"
  printf 'compact: db=%s remote=%s pushed compacted %s remote_head=%s\n' "$db" "$remote" "$remote_branch" "$pushed_remote_head"
  return 0
}

# reconcile_backup_remotes pushes the compacted database to every file://
# backup remote (backup_remotes), reusing push_remote_after_compaction's
# fetch/verify/push protocol unchanged for each. Each backup remote gets its
# own compact-pending-push-backup marker, namespaced by "$db.$name" so a
# failure on one backup remote never collides with the authoritative push's
# marker or another backup remote's marker. Always returns success: a backup
# remote is a redundancy measure, never a condition the authoritative push
# depends on.
reconcile_backup_remotes() {
  db="$1"
  authoritative="$2"
  compacted_from_head="$3"
  local_branch="${4:-main}"
  remote_branch="${5:-$local_branch}"

  backup_tmp=$(mktemp)
  if ! backup_remotes "$db" "$authoritative" > "$backup_tmp"; then
    rm -f "$backup_tmp"
    return 0
  fi
  while read -r name; do
    [ -n "$name" ] || continue
    if ! valid_remote_name "$name"; then
      printf 'compact: db=%s backup remote name=%s invalid — skipping\n' "$db" "$name" >&2
      continue
    fi
    push_remote_after_compaction "$db" "$name" "" 0 "initial" "$compacted_from_head" "$local_branch" "$remote_branch" \
      "$pending_push_backup_dir" "$db.$name" || true
  done < "$backup_tmp"
  rm -f "$backup_tmp"
  return 0
}

restore_head_if_current() {
  db="$1"
  head="$2"
  expected_current="$3"
  reason="$4"

  current_head=$(head_commit "$db" || true)
  if [ "$current_head" = "$head" ]; then
    printf 'compact: db=%s already at pre-flatten HEAD=%s after %s\n' \
      "$db" "$head" "$reason" >&2
    return 0
  fi
  if [ "$current_head" != "$expected_current" ]; then
    printf 'compact: db=%s current HEAD=%s is neither pre-flatten HEAD=%s nor expected recovery HEAD=%s after %s — refusing hard reset; manual repair required\n' \
      "$db" "${current_head:-<empty>}" "$head" "$expected_current" "$reason" >&2
    return 1
  fi

  restore_rc=0
  restore_err_tmp=$(mktemp)
  dolt_query "$db" "CALL DOLT_RESET('--hard', '$head')" >/dev/null 2>"$restore_err_tmp" || restore_rc=$?
  if [ "$restore_rc" -ne 0 ]; then
    printf 'compact: db=%s restore to pre-flatten HEAD=%s failed rc=%s — manual repair required\n' \
      "$db" "$head" "$restore_rc" >&2
    emit_error_file "$db" "$restore_err_tmp"
    rm -f "$restore_err_tmp"
    return 1
  fi
  rm -f "$restore_err_tmp"

  restored_head=$(head_commit "$db" || true)
  if [ "$restored_head" != "$head" ]; then
    printf 'compact: db=%s restore verification failed want_HEAD=%s got_HEAD=%s after %s — manual repair required\n' \
      "$db" "$head" "${restored_head:-<empty>}" "$reason" >&2
    return 1
  fi
  printf 'compact: db=%s restored pre-flatten HEAD=%s after %s\n' \
    "$db" "$head" "$reason" >&2
  return 0
}

restore_head_after_flatten_failure() {
  db="$1"
  head="$2"
  root="$3"
  restore_head_if_current "$db" "$head" "$root" "flatten failure"
}

preserve_head_after_integrity_failure() {
  db="$1"
  flatten_head="$2"
  current_head=$(head_commit "$db" || true)
  if [ -z "$current_head" ]; then
    current_head="$flatten_head"
  fi
  printf 'compact: db=%s leaving post-flatten HEAD=%s in place after integrity failure; manual repair required before compaction or GC to avoid discarding possible writer data\n' \
    "$db" "${current_head:-<empty>}" >&2
  return 0
}

preserve_head_after_writer_race_defer() {
  db="$1"
  flatten_head="$2"
  current_head=$(head_commit "$db" || true)
  if [ -z "$current_head" ]; then
    current_head="$flatten_head"
  fi
  printf 'compact: db=%s leaving post-flatten HEAD=%s in place after writer race; pending-GC marker will retry full GC next run\n' \
    "$db" "${current_head:-<empty>}" >&2
  return 0
}

defer_writer_race_after_flatten() {
  db="$1"
  flatten_head="$2"
  defer_remote="$3"
  defer_expected_remote_head="$4"
  defer_expected_remote_head_verified="$5"
  defer_compacted_from_head="$6"
  defer_local_branch="$7"
  defer_remote_branch="$8"
  if ! write_pending_gc_marker "$db" "writer race during flatten deferred full GC" \
    "$defer_remote" "$defer_expected_remote_head" "$defer_expected_remote_head_verified" \
    "$defer_compacted_from_head" "$defer_local_branch" "$defer_remote_branch"; then
    current_head=$(head_commit "$db" || true)
    if [ -z "$current_head" ]; then
      current_head="$flatten_head"
    fi
    printf 'compact: db=%s leaving post-flatten HEAD=%s in place after writer race; pending-GC marker write failed, manual repair required before compaction or GC\n' \
      "$db" "${current_head:-<empty>}" >&2
    return 1
  fi
  preserve_head_after_writer_race_defer "$db" "$flatten_head" || true
  return 0
}

# --- History protection (#5958) ---------------------------------------------
#
# The compactor may only squash history after its watermark, the Dolt tag
# gc-compact-base. The watermark is a position, not an author: commits from any
# writer after it are squashed. The tag is stored IN the database: it survives
# runtime-state wipes, travels with dolt backups, and keeps the protected
# history reachable through DOLT_GC --full. Branch pushes never carry it.
compact_base_tag="gc-compact-base"
compact_flatten_message="compaction: flatten history"

# compact_base_tag_hash prints the commit gc-compact-base points at, or an
# empty line when the tag does not exist yet.
compact_base_tag_hash() {
  db="$1"
  query_single_cell "$db" "$compact_base_tag tag probe failed" \
    "SELECT tag_hash FROM dolt_tags WHERE tag_name = '$compact_base_tag'"
}

# history_is_compactor_owned prints a non-zero count when root's child on the
# current branch is a compactor flatten commit — the fingerprint of a database
# this compactor has already flattened from root.
history_is_compactor_owned() {
  db="$1"
  owned_root="$2"
  query_single_cell "$db" "flatten provenance probe failed" \
    "SELECT COUNT(*) FROM dolt_log l JOIN dolt_commit_ancestors a ON a.commit_hash = l.commit_hash WHERE a.parent_hash = '$owned_root' AND l.message = '$compact_flatten_message'"
}

# commits_since_base counts commits reachable from HEAD but not from base
# (bounded like commit_count).
commits_since_base() {
  db="$1"
  since_base="$2"
  query_single_cell "$db" "commits-since-$compact_base_tag probe failed" \
    "SELECT COUNT(*) FROM (SELECT 1 FROM DOLT_LOG('$since_base..HEAD') LIMIT 200000) AS t"
}

compact_full_history_marker() {
  printf '%s/%s/.compact-full-history\n' "$DOLT_DATA_DIR" "$1"
}

# resolve_compact_base DB ROOT
#   Sets compact_base to the commit the flatten may soft-reset to. Stamps the
#   watermark on first sight (a dry run only reports what it would stamp).
#   Refuses (returns 1) when the existing watermark is not an ancestor of HEAD.
resolve_compact_base() {
  db="$1"
  base_root="$2"
  compact_base=""
  base_tag=$(compact_base_tag_hash "$db") || return 1
  if [ -n "$base_tag" ]; then
    case "$base_tag" in
      *[!A-Za-z0-9]*)
        printf 'compact: db=%s %s probe returned invalid hash=%s — refusing flatten\n' \
          "$db" "$compact_base_tag" "$base_tag" >&2
        return 1
        ;;
    esac
    base_in_log=$(commit_exists_in_local_log "$db" "$base_tag") || return 1
    if [ "$base_in_log" != "1" ]; then
      base_head=$(head_commit "$db" || true)
      base_delete_sql="CALL DOLT_TAG('-d', '$compact_base_tag')"
      printf 'compact: db=%s REFUSING flatten: %s=%s is not an ancestor of HEAD=%s — the history was rolled back or restored to before the watermark, or the tag was moved; nothing was changed. Operator action: run %s in database %s and the next run re-stamps the tag by the first-sight rule — at HEAD, protecting the current history as-is, unless the child of root is a compactor flatten commit or %s exists, in which case at root (touch that marker first only if this history was grown entirely by this city) (see docs/troubleshooting/dolt-bloat-recovery.md "History protection")\n' \
        "$db" "$compact_base_tag" "$base_tag" "${base_head:-<unknown>}" "$base_delete_sql" "$db" "$(compact_full_history_marker "$db")" >&2
      return 1
    fi
    compact_base="$base_tag"
    return 0
  fi

  base_roots=$(root_count "$db") || return 1
  case "$base_roots" in
    ''|*[!0-9]*)
      printf 'compact: db=%s root count probe returned invalid value=%s — fail\n' \
        "$db" "$base_roots" >&2
      return 1
      ;;
  esac
  base_owned=0
  if [ "$base_roots" -le 1 ]; then
    base_owned=$(history_is_compactor_owned "$db" "$base_root") || return 1
  fi
  case "$base_owned" in
    ''|*[!0-9]*)
      printf 'compact: db=%s flatten provenance probe returned invalid value=%s — fail\n' \
        "$db" "$base_owned" >&2
      return 1
      ;;
  esac
  if [ "$base_roots" -gt 1 ]; then
    if ! compact_base=$(head_commit "$db"); then
      return 1
    fi
    if [ -z "$compact_base" ]; then
      printf 'compact: db=%s HEAD commit probe returned empty value — fail\n' "$db" >&2
      return 1
    fi
    base_why="$base_roots parentless commits reachable from HEAD (unrelated histories merged) — no single root is trusted, so the whole current history is protected; only later commits will be flattened"
  elif [ "$base_owned" -gt 0 ]; then
    compact_base="$base_root"
    base_why="history already flattened by this compactor"
  elif [ -f "$(compact_full_history_marker "$db")" ]; then
    compact_base="$base_root"
    base_why="operator opt-in $(compact_full_history_marker "$db")"
  else
    if ! compact_base=$(head_commit "$db"); then
      return 1
    fi
    if [ -z "$compact_base" ]; then
      printf 'compact: db=%s HEAD commit probe returned empty value — fail\n' "$db" >&2
      return 1
    fi
    base_why="history not grown by this compactor (adopted, imported, or pre-existing) is protected; only later commits will be flattened"
  fi
  if [ -n "$dry_run" ]; then
    printf 'compact: db=%s would set %s=%s: %s — dry-run\n' \
      "$db" "$compact_base_tag" "$compact_base" "$base_why"
    return 0
  fi
  tag_err_tmp=$(mktemp)
  if ! dolt_query "$db" "CALL DOLT_TAG('-m', 'gc dolt compact provenance watermark: flatten never rewrites history at or before this commit', '$compact_base_tag', '$compact_base')" >/dev/null 2>"$tag_err_tmp"; then
    printf 'compact: db=%s failed to set %s=%s — refusing flatten\n' \
      "$db" "$compact_base_tag" "$compact_base" >&2
    emit_error_file "$db" "$tag_err_tmp"
    rm -f "$tag_err_tmp"
    return 1
  fi
  rm -f "$tag_err_tmp"
  printf 'compact: db=%s set %s=%s: %s\n' \
    "$db" "$compact_base_tag" "$compact_base" "$base_why"
  return 0
}

# run_bare_gc runs a working-set CALL DOLT_GC('--archive-level=0'): it reclaims
# journal and working-set garbage without touching history. A database with live
# sessions is skipped (return 0, routine); a failed probe returns 1.
run_bare_gc() {
  db="$1"
  gc_step="$2"
  gate_status=0
  gc_live_session_gate "$db" || gate_status=$?
  case "$gate_status" in
    0) ;;
    1) return 0 ;;
    *) return 1 ;;
  esac
  live_gate_arm "$db" "$gc_step" "" || return 1
  start=$(date +%s)
  gc_rc=0
  gc_err_tmp=$(mktemp)
  dolt_query "$db" "CALL DOLT_GC('--archive-level=0')" >/dev/null 2>"$gc_err_tmp" || gc_rc=$?
  elapsed=$(( $(date +%s) - start ))
  if [ "$gc_rc" -ne 0 ]; then
    printf 'compact: db=%s bare-gc failed rc=%s duration=%ss\n' \
      "$db" "$gc_rc" "$elapsed" >&2
    emit_error_file "$db" "$gc_err_tmp"
    rm -f "$gc_err_tmp"
    live_gate_check "$db" "$gc_step" || return 1
    return 1
  fi
  rm -f "$gc_err_tmp"
  compact_gc_ran=1
  live_gate_check "$db" "$gc_step" || return 1

  printf 'compact: db=%s bare-gc duration=%ss — ok\n' "$db" "$elapsed"
  return 0
}

# report_held_pending_push DB REMOTE
#   Raise a pending-push marker held by the shared-history guard through the
#   compactor alert path (event every run; mail gated by marker_should_notify
#   and the renotify backstop). Bookkeeping lives in the notify-state sidecar,
#   so the held marker itself is never rewritten.
report_held_pending_push() {
  held_db="$1"
  held_remote="$2"
  held_marker=$(compact_marker_path "$pending_push_dir" "$held_db")
  held_created_at=$(compact_marker_value "$pending_push_dir" "$held_db" created_at || true)
  held_reason="pending push to remote=$held_remote held by shared-history guard; reconcile manually or push during an announced window with GC_DOLT_COMPACT_ALLOW_FEDERATED=1"
  emit_compact_quarantine_event "$held_db" "compact-pending-push-held" "$held_marker" "$held_reason" "${held_created_at:-<unknown>}"
  if marker_should_notify "$pending_push_dir" "$held_db" "$held_reason" "$compact_renotify_backstop_secs"; then
    quarantine_notify_error=""
    if mail_compact_quarantine_alert "$held_db" "compact-pending-push-held" "$held_marker" "$held_reason" "${held_created_at:-<unknown>}"; then
      record_marker_notify_state "$pending_push_dir" "$held_db" "$held_reason" 1
    else
      record_marker_notify_state "$pending_push_dir" "$held_db" "$held_reason" 0 "$quarantine_notify_error"
    fi
  else
    record_marker_notify_state "$pending_push_dir" "$held_db" "$held_reason" 0
  fi
  return 0
}

# pending_push_remote_is_gone DB REMOTE
#   True only when the existence probe answered and REMOTE is not configured.
#   A probe that fails or returns anything else proves nothing, so it is not
#   "gone" and the marker keeps its existing handling.
pending_push_remote_is_gone() {
  gone_db="$1"
  gone_remote="$2"
  gone_count=$(remote_exists "$gone_db" "$gone_remote" 2>/dev/null) || return 1
  [ "$gone_count" = "0" ]
}

# report_unsatisfiable_pending_push DB REMOTE
#   A pending-push marker whose remote was removed can never be retried: the
#   retry would fail forever and the stale-age alert would re-fire every cycle.
#   Report it once as its own defect (compact-pending-push-unsatisfiable): the
#   event fires every run, the mail only on first sight or when the reason
#   changes (backstop 0). Bookkeeping lives in the notify-state sidecar; the
#   evidence marker is never rewritten. The database stays blocked until an
#   operator reconciles or clears the marker.
report_unsatisfiable_pending_push() {
  unsat_db="$1"
  unsat_remote="$2"
  unsat_marker=$(compact_marker_path "$pending_push_dir" "$unsat_db")
  unsat_created_at=$(compact_marker_value "$pending_push_dir" "$unsat_db" created_at || true)
  unsat_reason="pending push to remote=$unsat_remote can never complete: the remote no longer exists; restore the remote or clear the pending-push marker after reconciling the database manually"
  emit_compact_quarantine_event "$unsat_db" "compact-pending-push-unsatisfiable" "$unsat_marker" "$unsat_reason" "${unsat_created_at:-<unknown>}"
  if marker_should_notify "$pending_push_dir" "$unsat_db" "$unsat_reason" 0; then
    quarantine_notify_error=""
    if mail_compact_quarantine_alert "$unsat_db" "compact-pending-push-unsatisfiable" "$unsat_marker" "$unsat_reason" "${unsat_created_at:-<unknown>}"; then
      record_marker_notify_state "$pending_push_dir" "$unsat_db" "$unsat_reason" 1
    else
      record_marker_notify_state "$pending_push_dir" "$unsat_db" "$unsat_reason" 0 "$quarantine_notify_error"
    fi
  else
    record_marker_notify_state "$pending_push_dir" "$unsat_db" "$unsat_reason" 0
  fi
  return 0
}

# compact_shared_history_database handles a database the shared-history guard
# protects: never flatten, never push. A pending-GC marker (an earlier run
# already flattened locally) still gets its local DOLT_GC --full, with the
# deferred push dropped rather than re-recorded; a pending-push marker is held
# for operator review, or reported unsatisfiable when its remote no longer
# exists; everything else gets a bare working-set GC.
compact_shared_history_database() {
  db="$1"
  guard_remote_count="$2"
  guard_remote="$3"
  printf 'compact: db=%s remote=%s remotes=%s — history may be shared with other clones; skipping flatten and remote push (set GC_DOLT_COMPACT_ALLOW_FEDERATED=1 only during a compaction window announced to every clone)\n' \
    "$db" "$guard_remote" "$guard_remote_count"

  if [ "$disk_critical" = "1" ] && [ "$pending_gc_recovery_only" != "1" ] && has_compact_marker "$pending_gc_dir" "$db"; then
    printf 'compact: db=%s pending_gc=present — skipping full GC under critical disk; working-set GC only, marker kept; select it alone with --only-db %s to recover\n' \
      "$db" "$db" >&2
    record_disk_hold "$db" "pending-GC full GC held below the disk floor, working-set GC only"
  elif has_compact_marker "$pending_gc_dir" "$db"; then
    guard_pending_remote=$(compact_marker_value "$pending_gc_dir" "$db" remote || true)
    guard_pending_from_head=$(compact_marker_value "$pending_gc_dir" "$db" compacted_from_head || true)
    # The marker is the operator's only record of the pre-flatten HEAD, and
    # DOLT_GC --full below makes that commit unreachable; log it first.
    printf 'compact: db=%s pending_gc marker=%s compacted_from_head=%s remote=%s — pre-flatten HEAD recorded before full GC\n' \
      "$db" "$(compact_marker_path "$pending_gc_dir" "$db")" "${guard_pending_from_head:-<unknown>}" "${guard_pending_remote:-<none>}" >&2
    if [ -n "$dry_run" ]; then
      printf 'compact: db=%s pending_gc=present — dry-run (would retry DOLT_GC --full locally; deferred push dropped by shared-history guard)\n' "$db"
      return 0
    fi
    printf 'compact: db=%s pending_gc=present — retrying DOLT_GC --full locally; deferred push dropped by shared-history guard\n' "$db"
    start=$(date +%s)
    if ! run_full_gc "$db" "pending-GC retry" "pending-GC retry" "$start" "shared-history pending-GC retry"; then
      return 1
    fi
    clear_compact_marker "$pending_gc_dir" "$db"
    if [ -n "$guard_pending_remote" ]; then
      printf 'compact: db=%s an earlier run flattened this database locally but never pushed it; remote=%s still holds the full shared history, so gc dolt sync will report diverged until an operator reconciles (see docs/troubleshooting/dolt-bloat-recovery.md "Databases with remotes")\n' \
        "$db" "$guard_pending_remote" >&2
    fi
    return 0
  fi

  if has_compact_marker "$pending_push_dir" "$db"; then
    guard_pending_remote=$(compact_marker_value "$pending_push_dir" "$db" remote || true)
    # The marker's remote is interpolated into the existence probe, so only a
    # valid name is probed; anything else, like a probe that fails, is not
    # "gone" and the marker stays held.
    if [ -n "$guard_pending_remote" ] && valid_remote_name "$guard_pending_remote" &&
      pending_push_remote_is_gone "$db" "$guard_pending_remote"; then
      printf 'compact: db=%s pending_push=present but remote=%s no longer exists — unsatisfiable, manual review required\n' \
        "$db" "$guard_pending_remote" >&2
      if [ -z "$dry_run" ]; then
        report_unsatisfiable_pending_push "$db" "$guard_pending_remote"
      fi
    else
      printf 'compact: db=%s pending_push=present remote=%s — NOT force-pushing: the shared-history guard holds %s for operator review. Reconcile the flattened local history manually, or re-run with GC_DOLT_COMPACT_ALLOW_FEDERATED=1 during an announced window to force-push it (see docs/troubleshooting/dolt-bloat-recovery.md "Databases with remotes")\n' \
        "$db" "${guard_pending_remote:-<unknown>}" "$(compact_marker_path "$pending_push_dir" "$db")" >&2
      if [ -z "$dry_run" ]; then
        report_held_pending_push "$db" "${guard_pending_remote:-<unknown>}"
      fi
    fi
  fi

  if [ -n "$dry_run" ]; then
    printf 'compact: db=%s — dry-run (would bare GC)\n' "$db"
    return 0
  fi
  run_bare_gc "$db" "shared-history bare GC"
}

# writer_race_gain_drift_deferrable — true when the post-flatten verify
# failure is a HEAD-proven writer race whose signature is row-count gain plus
# hash drift and nothing else (no same-count hash drift, row decrease,
# table-list change or probe failure). Gain mixed with same-count hash drift
# is the busy-db INSERT+UPDATE shape and is proven by
# writer_race_flatten_window_deferrable instead. Reads the verify_counts_*
# flags and writer_race_detected set by flatten_database.
writer_race_gain_drift_deferrable() {
  [ "$writer_race_detected" = "1" ] || return 1
  [ "${verify_counts_saw_gain:-0}" = "1" ] || return 1
  [ "${verify_counts_saw_gain_hash_drift:-0}" = "1" ] || return 1
  [ "${verify_counts_saw_same_count_hash_drift:-0}" != "1" ] || return 1
  [ "${verify_counts_saw_row_decrease:-0}" != "1" ] || return 1
  [ "${verify_counts_saw_table_list_change:-0}" != "1" ] || return 1
  [ "${verify_counts_saw_probe_failure:-0}" != "1" ] || return 1
  return 0
}

# writer_race_flatten_window_deferrable DB — true when the post-flatten
# verify failure is a HEAD-proven writer race whose signature is same-count
# hash drift, optionally mixed with row-count gain plus hash drift on other
# tables (one beads write commits an UPDATE and an INSERT together), and
# nothing else (no row decrease, table-list change or probe failure), and the
# flatten-window proof holds: every drifted table, gained or same-count, has
# no removed or modified rows in DOLT_DIFF(P, flatten_head) and no schema
# change in DOLT_SCHEMA_DIFF(P, flatten_head), where P is the pre-reset HEAD
# when it descends from the snapshot HEAD (see resolve_flatten_proof_base).
# P replaces the snapshot as the base, so a writer UPDATE absorbed into the
# flatten is compared against the writer's own values rather than read as a
# flatten mutation. With P past the snapshot, every table the writer changed
# (DOLT_DIFF_SUMMARY(snapshot, P), schema-only changes included) is proven as
# well: one the flatten reverted to its snapshot value shows no drift. And
# flatten_kept_writer_changes proves the flatten put back no row and no table
# the writer deleted, which a diff from P reads as additions. P names the
# pinned evidence branch of its commit (flatten_preflight_ref,
# flatten_pre_reset_ref) when one exists. Sets
# flatten_proof_base and flatten_proof_tables for the defer log and, when an
# attempted proof fails, flatten_proof_failure naming the cause for the
# quarantine log. Reads the verify_counts_* flags, writer_race_detected,
# head, head_before_reset, flatten_pre_reset_ref and flatten_head set by
# flatten_database, and preflight_dolt_ignored_tables set by preflight_counts.
writer_race_flatten_window_deferrable() {
  _fw_db="$1"
  flatten_proof_base=""
  flatten_proof_tables=""
  flatten_proof_failure=""
  [ "$writer_race_detected" = "1" ] || return 1
  [ "${verify_counts_saw_same_count_hash_drift:-0}" = "1" ] || return 1
  [ "${verify_counts_saw_row_decrease:-0}" != "1" ] || return 1
  [ "${verify_counts_saw_table_list_change:-0}" != "1" ] || return 1
  [ "${verify_counts_saw_probe_failure:-0}" != "1" ] || return 1
  _fw_rc=0
  flatten_proof_base=$(resolve_flatten_proof_base "$_fw_db" "$head" "${head_before_reset:-}" \
    "$(preflight_diff_from "$head")" "${flatten_pre_reset_ref:-}") || _fw_rc=$?
  case "$_fw_rc" in
    0) ;;
    1)
      flatten_proof_base=""
      flatten_proof_failure="pre-reset HEAD does not descend from snapshot HEAD"
      return 1
      ;;
    *)
      flatten_proof_base=""
      flatten_proof_failure="cannot prove pre-reset HEAD descends from snapshot HEAD: the ancestry probe failed"
      return 1
      ;;
  esac
  flatten_proof_tables="${verify_counts_gain_drift_tables# } ${verify_counts_same_count_drift_tables# }"
  flatten_proof_tables="${flatten_proof_tables# }"
  # Drift is measured against the snapshot, so with P past it a table the
  # writer changed and the flatten reverted to its snapshot value shows none:
  # prove every table the writer changed too, a schema-only change included.
  # A table the writer dropped or renamed away no longer exists at P, so it
  # is not diffed from P; flatten_kept_writer_changes proves it stays gone. A
  # failed or refused listing fails the proof, never shrinks it.
  _fw_snapshot=$(preflight_diff_from "$head")
  _fw_writer_present=""
  _fw_writer_gone=""
  if [ "$flatten_proof_base" != "$_fw_snapshot" ]; then
    if ! _fw_listed_present=$(diff_summary_tables "$_fw_db" "$_fw_snapshot" "$flatten_proof_base" present) ||
      ! _fw_listed_gone=$(diff_summary_tables "$_fw_db" "$_fw_snapshot" "$flatten_proof_base" gone); then
      flatten_proof_failure="cannot list the tables the pre-reset writer changed via DOLT_DIFF_SUMMARY($_fw_snapshot..$flatten_proof_base): the probe failed or named an invalid table"
      return 1
    fi
    for _fw_t in $_fw_listed_present; do
      case " $preflight_dolt_ignored_tables " in *" $_fw_t "*) continue ;; esac
      _fw_writer_present="${_fw_writer_present:+$_fw_writer_present }$_fw_t"
      case " $flatten_proof_tables " in *" $_fw_t "*) continue ;; esac
      flatten_proof_tables="${flatten_proof_tables:+$flatten_proof_tables }$_fw_t"
    done
    for _fw_t in $_fw_listed_gone; do
      case " $preflight_dolt_ignored_tables " in *" $_fw_t "*) continue ;; esac
      _fw_writer_gone="${_fw_writer_gone:+$_fw_writer_gone }$_fw_t"
    done
  fi
  # A dolt_ignore'd table that a force-healed store inlined is dropped by
  # every flatten (see db_root_drift_within_verified_tables), so it is not
  # part of this proof: verify_counts never drifts it, and the writer's
  # tables skip it above.
  if ! gain_drift_is_additive_only "$_fw_db" "$flatten_proof_base" "$flatten_head" "$flatten_proof_tables"; then
    flatten_proof_failure="flatten-window proof failed for table=${gain_drift_failed_table:-<none>} via DOLT_DIFF($flatten_proof_base..$flatten_head)"
    return 1
  fi
  if ! flatten_window_schema_preserved "$_fw_db" "$flatten_proof_base" "$flatten_head" "$flatten_proof_tables"; then
    flatten_proof_failure="flatten-window schema proof failed for table=${flatten_window_schema_failed_table:-<none>} via DOLT_SCHEMA_DIFF($flatten_proof_base..$flatten_head): the table was dropped, renamed or altered, or the probe failed"
    return 1
  fi
  # From P, a row the writer deleted and the flatten put back reads as an
  # added row, and a table it dropped and the flatten brought back as a new
  # table, so both proofs above pass them.
  if [ "$flatten_proof_base" != "$_fw_snapshot" ] &&
    ! flatten_kept_writer_changes "$_fw_db" "$_fw_snapshot" "$flatten_proof_base" "$flatten_head" "$_fw_writer_present" "$_fw_writer_gone"; then
    flatten_proof_failure="flatten-window proof of the pre-reset writer's changes failed for $writer_changes_failure"
    return 1
  fi
  return 0
}

# flatten_window_autoclear_proven DB PREFLIGHT_HEAD PRE_RESET_HEAD PREFLIGHT_FROM PRE_RESET_FROM FLATTEN_HEAD
# The auto-clear proof for a quarantine marker that records the flatten
# commit F (#6245). P (resolve_flatten_proof_base over the recorded HEADs and
# the evidence branches PREFLIGHT_FROM and PRE_RESET_FROM) must be provable,
# F must still be an ancestor of the current HEAD, and the flatten window P..F
# must keep every row (flatten_window_preserved) and every table's schema
# (flatten_window_schema_preserved). When P is the pre-reset HEAD, F must
# also keep the rows and tables the writer that committed P deleted
# (flatten_kept_writer_changes over the tables DOLT_DIFF_SUMMARY(snapshot, P)
# names). Commits after F are later writer traffic, not the flatten's effect,
# so they cannot block the clear. Returns 0 with autoclear_proof describing
# the proof, or 1 with autoclear_refusal naming the first check that failed;
# a failed ancestry probe is reported apart from ancestry the probe
# disproved.
flatten_window_autoclear_proven() {
  _fa_db="$1"
  _fa_preflight="$2"
  _fa_pre_reset="$3"
  _fa_preflight_from="$4"
  _fa_pre_reset_from="$5"
  _fa_flatten="$6"
  _fa_rc=0
  _fa_base=$(resolve_flatten_proof_base "$_fa_db" "$_fa_preflight" "$_fa_pre_reset" \
    "$_fa_preflight_from" "$_fa_pre_reset_from") || _fa_rc=$?
  case "$_fa_rc" in
    0) ;;
    1)
      autoclear_refusal="recorded pre-reset HEAD=${_fa_pre_reset:-<empty>} does not descend from snapshot HEAD=${_fa_preflight:-<empty>}"
      return 1
      ;;
    *)
      autoclear_refusal="cannot prove recorded pre-reset HEAD=${_fa_pre_reset:-<empty>} descends from snapshot HEAD=${_fa_preflight:-<empty>}: the ancestry probe failed (a commit no evidence branch pins stops resolving once auto-GC collects it)"
      return 1
      ;;
  esac
  if ! _fa_current=$(head_commit "$_fa_db") || [ -z "$_fa_current" ]; then
    autoclear_refusal="current HEAD probe failed"
    return 1
  fi
  _fa_rc=0
  commit_is_ancestor "$_fa_db" "$_fa_flatten" "$_fa_current" || _fa_rc=$?
  case "$_fa_rc" in
    0) ;;
    1)
      autoclear_refusal="flatten_HEAD=$_fa_flatten is not an ancestor of current HEAD=$_fa_current"
      return 1
      ;;
    *)
      autoclear_refusal="cannot prove flatten_HEAD=$_fa_flatten is an ancestor of current HEAD=$_fa_current: the ancestry probe failed"
      return 1
      ;;
  esac
  if ! flatten_window_preserved "$_fa_db" "$_fa_base" "$_fa_flatten"; then
    autoclear_refusal="flatten window DOLT_DIFF_STAT($_fa_base..$_fa_flatten) shows a deleted or modified row or its probe failed"
    return 1
  fi
  if ! flatten_window_schema_preserved "$_fa_db" "$_fa_base" "$_fa_flatten"; then
    autoclear_refusal="flatten window DOLT_SCHEMA_DIFF($_fa_base..$_fa_flatten) shows a table that existed at its start dropped, renamed or altered, or its probe failed"
    return 1
  fi
  # With P past the snapshot, a flatten that put back a row or a table the
  # pre-reset writer deleted passes both window checks above, as it does the
  # live proof's (flatten_kept_writer_changes).
  _fa_snapshot="${_fa_preflight_from:-$_fa_preflight}"
  _fa_writer_proof=""
  if [ "$_fa_base" != "$_fa_snapshot" ]; then
    if ! _fa_writer_present=$(diff_summary_tables "$_fa_db" "$_fa_snapshot" "$_fa_base" present) ||
      ! _fa_writer_gone=$(diff_summary_tables "$_fa_db" "$_fa_snapshot" "$_fa_base" gone); then
      autoclear_refusal="cannot list the tables the recorded pre-reset writer changed via DOLT_DIFF_SUMMARY($_fa_snapshot..$_fa_base): the probe failed or named an invalid table"
      return 1
    fi
    if ! flatten_kept_writer_changes "$_fa_db" "$_fa_snapshot" "$_fa_base" "$_fa_flatten" "$_fa_writer_present" "$_fa_writer_gone"; then
      autoclear_refusal="flatten window does not keep the recorded pre-reset writer's changes: $writer_changes_failure"
      return 1
    fi
    _fa_writer_proof=", no row or table the pre-reset writer deleted is back in table(s) [$_fa_writer_present${_fa_writer_gone:+ $_fa_writer_gone}]"
  fi
  autoclear_proof="flatten window DOLT_DIFF_STAT($_fa_base..$_fa_flatten) has no deleted or modified rows in table(s) [${flatten_window_tables:-}], DOLT_SCHEMA_DIFF shows no table dropped, renamed or altered$_fa_writer_proof, and flatten_HEAD=$_fa_flatten is an ancestor of current HEAD=$_fa_current"
  return 0
}

flatten_database() {
  db="$1"
  verify_counts_saw_gain=0
  verify_counts_saw_gain_hash_drift=0
  verify_counts_gain_drift_tables=""
  verify_counts_saw_row_decrease=0
  verify_counts_saw_decrease_hash_drift=0
  verify_counts_saw_same_count_hash_drift=0
  verify_counts_same_count_drift_tables=""
  verify_counts_saw_table_list_change=0
  verify_counts_saw_probe_failure=0
  verify_counts_failure_reason=""
  verify_counts_failure_guidance=""
  head=""
  head_before_reset=""
  flatten_head=""
  post_verify_head=""
  final_verify_head=""
  flatten_preflight_ref=""
  flatten_pre_reset_ref=""
  preflight_hash=""
  postflight_hash=""
  writer_race_detected=0
  flatten_proof_base=""
  flatten_proof_tables=""
  flatten_proof_failure=""
  preflight_excluded_tables=""
  integrity_defer_blocked_by=""

  if [ -n "$only_dbs" ]; then
    case ",$only_dbs," in
      *,"$db",*) ;;
      *)
        printf 'compact: db=%s not in GC_DOLT_COMPACT_ONLY_DBS — skip\n' "$db"
        return 0
        ;;
    esac
  fi

  if [ "$pending_gc_recovery_only" = "1" ] && ! has_compact_marker "$pending_gc_dir" "$db"; then
    printf 'compact: db=%s pending_gc marker disappeared — skipping under critical disk\n' "$db" >&2
    record_disk_hold "$db" "$recovery_marker_gone_hold"
    return 0
  fi

  if has_compact_marker "$quarantine_dir" "$db"; then
    quarantine_marker=$(compact_marker_path "$quarantine_dir" "$db")
    quarantine_reason=$(compact_marker_value "$quarantine_dir" "$db" reason || true)
    quarantine_created_at=$(compact_marker_value "$quarantine_dir" "$db" created_at || true)
    case "${quarantine_reason:-}" in
      "post-flatten table value hash changed without row-count increase"|"post-flatten value hash changed without row-count increase"|"post-flatten table value hash changed with row-count increase"|"post-flatten value hash changed with row-count increase")
        autoclear_preflight_head=$(compact_marker_value "$quarantine_dir" "$db" flatten_preflight_head || true)
        # Prove preservation from the pinned evidence branch when the marker
        # names it: flatten orphaned the raw preflight commit, and auto-GC may
        # already have collected it (ga-f5n). Only the exact branch this
        # script pins for $db is trusted; anything else falls back to the hash.
        autoclear_diff_from="$autoclear_preflight_head"
        autoclear_marker_ref=$(compact_marker_value "$quarantine_dir" "$db" flatten_preflight_ref || true)
        if [ -n "$autoclear_marker_ref" ] && \
           [ "$autoclear_marker_ref" = "$(preflight_evidence_ref "$db" || true)" ]; then
          autoclear_diff_from="$autoclear_marker_ref"
        fi
        # A marker that records flatten_head F is judged on the flatten window
        # alone (#6245; flatten_window_autoclear_proven). Older markers without
        # flatten_head keep the legacy proof from the snapshot to the current
        # HEAD.
        autoclear_flatten_head=$(compact_marker_value "$quarantine_dir" "$db" flatten_head || true)
        autoclear_proven=0
        autoclear_refusal="preservation proof did not confirm drift is confined to content-preserved, verified tables"
        if [ -n "$autoclear_flatten_head" ]; then
          autoclear_pre_reset_head=$(compact_marker_value "$quarantine_dir" "$db" flatten_pre_reset_head || true)
          # As with the preflight ref above, only the exact pre-reset branch
          # this script pins for $db is trusted; anything else falls back to
          # the raw pre-reset hash.
          autoclear_pre_reset_from=""
          autoclear_pre_reset_ref=$(compact_marker_value "$quarantine_dir" "$db" flatten_pre_reset_ref || true)
          if [ -n "$autoclear_pre_reset_ref" ] && \
             [ "$autoclear_pre_reset_ref" = "$(prereset_evidence_ref "$db" || true)" ]; then
            autoclear_pre_reset_from="$autoclear_pre_reset_ref"
          fi
          if flatten_window_autoclear_proven "$db" "$autoclear_preflight_head" "$autoclear_pre_reset_head" \
            "$autoclear_diff_from" "$autoclear_pre_reset_from" "$autoclear_flatten_head"; then
            autoclear_proven=1
          fi
        else
          autoclear_preserved_tables_tmp=$(mktemp)
          if autoclear_current_head=$(head_commit "$db") && [ -n "$autoclear_current_head" ] && \
             diff_stat_preserved_tables "$db" "$autoclear_diff_from" "$autoclear_current_head" > "$autoclear_preserved_tables_tmp" && \
             db_root_drift_within_verified_tables "$db" "$autoclear_diff_from" "$autoclear_current_head" "$autoclear_preserved_tables_tmp"; then
            autoclear_proven=1
            autoclear_proof="drift confined to content-preserved table(s) [${db_root_drift_proven_tables:-}] via DOLT_DIFF_STAT(${autoclear_diff_from:-<empty>}..$autoclear_current_head)"
          fi
          rm -f "$autoclear_preserved_tables_tmp"
        fi
        if [ "$autoclear_proven" = "1" ]; then
          printf 'compact: db=%s integrity quarantine marker auto-cleared — %s, reason=%s created_at=%s\n' \
            "$db" "$autoclear_proof" "${quarantine_reason:-<unknown>}" "${quarantine_created_at:-<unknown>}" >&2
          emit_compact_quarantine_event "$db" "compact-quarantine-autoclear" "$quarantine_marker" "${quarantine_reason:-<unknown>}" "${quarantine_created_at:-<unknown>}"
          mail_compact_quarantine_alert "$db" "compact-quarantine-autoclear" "$quarantine_marker" "${quarantine_reason:-<unknown>}" "${quarantine_created_at:-<unknown>}" || true
          rm -f "$quarantine_marker"
          # Preservation is proven, so the evidence branch has done its job;
          # drop it so it stops holding the orphaned pre-flatten graph.
          unpin_preflight_evidence "$db"
        else
          printf 'compact: db=%s cannot auto-clear integrity quarantine marker — %s (reason=%s)\n' \
            "$db" "$autoclear_refusal" "${quarantine_reason:-<unknown>}" >&2
          report_existing_quarantine "$db"
          return 1
        fi
        ;;
      *)
        report_existing_quarantine "$db"
        return 1
        ;;
    esac
  fi

  if [ "$pending_gc_recovery_only" = "1" ] && ! has_compact_marker "$pending_gc_dir" "$db"; then
    printf 'compact: db=%s pending_gc marker disappeared — refusing non-recovery work under critical disk\n' "$db" >&2
    record_disk_hold "$db" "$recovery_marker_gone_hold"
    return 0
  fi

  # Shared-history guard (#5958; remote guard adapted from #6052). Any
  # configured remote means other clones may share this history, and a flatten
  # would have to be force-pushed over it. Checked independently of remote
  # selection, .no-sync, --skip-fetch, and --dry-run, and before the deferred
  # GC/push markers so an earlier run's push is never replayed without opt-in.
  if [ "$allow_federated" != "1" ]; then
    guard_remote_count=$(remote_count "$db") || return 1
    case "$guard_remote_count" in
      ''|*[!0-9]*)
        printf 'compact: db=%s remote count probe returned invalid value=%s — refusing flatten\n' \
          "$db" "$guard_remote_count" >&2
        return 1
        ;;
    esac
    if [ "$guard_remote_count" -gt 0 ]; then
      guard_remote=$(single_remote_name "$db") || return 1
      if [ -z "$guard_remote" ]; then
        printf 'compact: db=%s remote probe returned empty name — refusing flatten\n' "$db" >&2
        return 1
      fi
      compact_shared_history_database "$db" "$guard_remote_count" "$guard_remote"
      return $?
    fi
  fi

  if [ "$disk_critical" = "1" ] && [ "$pending_gc_recovery_only" != "1" ]; then
    if has_compact_marker "$pending_gc_dir" "$db"; then
      printf 'compact: db=%s pending_gc=present — skipping full GC under critical disk, marker kept; select it alone with --only-db %s to recover\n' \
        "$db" "$db" >&2
      record_disk_hold "$db" "pending-GC full GC held below the disk floor"
    else
      printf 'compact: db=%s skipping history rewrite under critical disk\n' "$db" >&2
      record_disk_hold "$db" "compaction held below the disk floor"
    fi
    return 0
  fi

  if has_compact_marker "$pending_gc_dir" "$db"; then
    if [ -n "$dry_run" ]; then
      printf 'compact: db=%s pending_gc=present — dry-run (would retry DOLT_GC --full)\n' "$db"
      return 0
    fi
    pending_remote=$(compact_marker_value "$pending_gc_dir" "$db" remote || true)
    if [ -n "$pending_remote" ] && no_sync_database "$db"; then
      # Marker predates the .no-sync marker: retry the GC, drop the push.
      printf 'compact: db=%s pending_gc remote=%s dropped — remote sync disabled (.no-sync)\n' "$db" "$pending_remote"
      pending_remote=""
    fi
    pending_expected_remote_head=$(compact_marker_value "$pending_gc_dir" "$db" expected_remote_head || true)
    pending_expected_remote_head_verified=$(compact_marker_value "$pending_gc_dir" "$db" expected_remote_head_verified || true)
    pending_compacted_from_head=$(compact_marker_value "$pending_gc_dir" "$db" compacted_from_head || true)
    pending_local_branch=$(compact_marker_value "$pending_gc_dir" "$db" local_branch || true)
    pending_remote_branch=$(compact_marker_value "$pending_gc_dir" "$db" remote_branch || true)
    [ -n "$pending_local_branch" ] || pending_local_branch="main"
    [ -n "$pending_remote_branch" ] || pending_remote_branch="$pending_local_branch"
    if [ -n "$pending_remote" ] && ! valid_remote_name "$pending_remote"; then
      printf 'compact: db=%s pending_gc marker has invalid remote=%s — manual intervention required\n' \
        "$db" "$pending_remote" >&2
      return 1
    fi
    if ! valid_branch_name "$pending_local_branch"; then
      printf 'compact: db=%s pending_gc marker has invalid local_branch=%s — manual intervention required\n' \
        "$db" "$pending_local_branch" >&2
      return 1
    fi
    if ! valid_branch_name "$pending_remote_branch"; then
      printf 'compact: db=%s pending_gc marker has invalid remote_branch=%s — manual intervention required\n' \
        "$db" "$pending_remote_branch" >&2
      return 1
    fi
    if [ -n "$pending_expected_remote_head" ]; then
      case "$pending_expected_remote_head" in
        *[!A-Za-z0-9]*)
          printf 'compact: db=%s pending_gc marker has invalid expected_remote_head=%s — manual intervention required\n' \
            "$db" "$pending_expected_remote_head" >&2
          return 1
          ;;
      esac
    fi
    case "$pending_expected_remote_head_verified" in
      ''|0|1)
        ;;
      *)
        printf 'compact: db=%s pending_gc marker has invalid expected_remote_head_verified=%s — manual intervention required\n' \
          "$db" "$pending_expected_remote_head_verified" >&2
        return 1
        ;;
    esac
    if [ -n "$pending_compacted_from_head" ]; then
      case "$pending_compacted_from_head" in
        *[!A-Za-z0-9]*)
          printf 'compact: db=%s pending_gc marker has invalid compacted_from_head=%s — manual intervention required\n' \
            "$db" "$pending_compacted_from_head" >&2
          return 1
          ;;
      esac
    fi
    if [ -n "$pending_remote" ]; then
      ensure_remote_push_retry_fresh "$pending_gc_dir" "$db" "pending_gc" || return 1
    fi
    printf 'compact: db=%s pending_gc=present — retrying DOLT_GC --full\n' "$db"
    start=$(date +%s)
    if run_full_gc "$db" "pending-GC retry" "pending-GC retry" "$start" "pending-GC retry"; then
      push_rc=0
      push_remote_after_compaction "$db" "$pending_remote" "$pending_expected_remote_head" "${pending_expected_remote_head_verified:-0}" "retry" "$pending_compacted_from_head" "$pending_local_branch" "$pending_remote_branch" || push_rc=$?
      if [ "$push_rc" -eq 0 ] || { [ -n "$pending_remote" ] && has_compact_marker "$pending_push_dir" "$db"; }; then
        clear_compact_marker "$pending_gc_dir" "$db"
      fi
      return "$push_rc"
    fi
    return 1
  fi

  if [ "$pending_gc_recovery_only" = "1" ]; then
    printf 'compact: db=%s pending_gc marker disappeared — refusing non-recovery work under critical disk\n' "$db" >&2
    record_disk_hold "$db" "$recovery_marker_gone_hold"
    return 0
  fi

  if has_compact_marker "$pending_push_dir" "$db" && no_sync_database "$db"; then
    # The marker records a push this database must never make. Keeping it would
    # block flatten forever: the retry branch below returns before the flatten
    # path, and past the max-age window it hard-fails as stale on every run.
    if [ -n "$dry_run" ]; then
      printf 'compact: db=%s pending_push=present but remote sync disabled (.no-sync) — dry-run (would clear deferred push)\n' "$db"
      return 0
    fi
    printf 'compact: db=%s pending_push=present but remote sync disabled (.no-sync) — clearing deferred push\n' "$db"
    clear_compact_marker "$pending_push_dir" "$db"
  fi

  if has_compact_marker "$pending_push_dir" "$db"; then
    legacy_pending_push_recovered=0
    pending_remote=$(compact_marker_value "$pending_push_dir" "$db" remote || true)
    pending_expected_remote_head=$(compact_marker_value "$pending_push_dir" "$db" expected_remote_head || true)
    pending_expected_remote_head_verified=$(compact_marker_value "$pending_push_dir" "$db" expected_remote_head_verified || true)
    pending_compacted_from_head=$(compact_marker_value "$pending_push_dir" "$db" compacted_from_head || true)
    pending_local_branch=$(compact_marker_value "$pending_push_dir" "$db" local_branch || true)
    pending_remote_branch=$(compact_marker_value "$pending_push_dir" "$db" remote_branch || true)
    [ -n "$pending_local_branch" ] || pending_local_branch="main"
    [ -n "$pending_remote_branch" ] || pending_remote_branch="$pending_local_branch"
    if [ -z "$pending_remote" ]; then
      legacy_contract=$(recover_legacy_pending_push_contract "$db") || return 1
      pending_remote=$(printf '%s\n' "$legacy_contract" | sed -n '1p')
      pending_local_branch=$(printf '%s\n' "$legacy_contract" | sed -n '2p')
      pending_remote_branch=$(printf '%s\n' "$legacy_contract" | sed -n '3p')
      pending_expected_remote_head=$(printf '%s\n' "$legacy_contract" | sed -n '4p')
      pending_expected_remote_head_verified=1
      pending_compacted_from_head=""
      legacy_pending_push_recovered=1
      printf 'compact: db=%s legacy pending_push marker recovered remote=%s local_branch=%s remote_branch=%s expected_remote_head=%s — retrying with live remote verification\n' \
        "$db" "$pending_remote" "$pending_local_branch" "$pending_remote_branch" "$pending_expected_remote_head"
    fi
    if ! valid_branch_name "$pending_local_branch"; then
      printf 'compact: db=%s pending_push marker has invalid local_branch=%s — manual intervention required\n' \
        "$db" "$pending_local_branch" >&2
      return 1
    fi
    if ! valid_branch_name "$pending_remote_branch"; then
      printf 'compact: db=%s pending_push marker has invalid remote_branch=%s — manual intervention required\n' \
        "$db" "$pending_remote_branch" >&2
      return 1
    fi
    if ! valid_remote_name "$pending_remote"; then
      printf 'compact: db=%s pending_push marker has invalid remote=%s — manual intervention required\n' \
        "$db" "$pending_remote" >&2
      return 1
    fi
    if [ -n "$pending_expected_remote_head" ]; then
      case "$pending_expected_remote_head" in
        *[!A-Za-z0-9]*)
          printf 'compact: db=%s pending_push marker has invalid expected_remote_head=%s — manual intervention required\n' \
            "$db" "$pending_expected_remote_head" >&2
          return 1
          ;;
      esac
    fi
    case "$pending_expected_remote_head_verified" in
      ''|0|1)
        ;;
      *)
        printf 'compact: db=%s pending_push marker has invalid expected_remote_head_verified=%s — manual intervention required\n' \
          "$db" "$pending_expected_remote_head_verified" >&2
        return 1
        ;;
    esac
    if [ -n "$pending_compacted_from_head" ]; then
      case "$pending_compacted_from_head" in
        *[!A-Za-z0-9]*)
          printf 'compact: db=%s pending_push marker has invalid compacted_from_head=%s — manual intervention required\n' \
            "$db" "$pending_compacted_from_head" >&2
          return 1
          ;;
      esac
    fi
    if [ "$legacy_pending_push_recovered" != "1" ] && pending_push_remote_is_gone "$db" "$pending_remote"; then
      if [ -n "$dry_run" ]; then
        printf 'compact: db=%s pending_push=present but remote=%s no longer exists — dry-run (would report unsatisfiable pending push)\n' \
          "$db" "$pending_remote"
        return 0
      fi
      printf 'compact: db=%s pending_push=present but remote=%s no longer exists — unsatisfiable, manual review required\n' \
        "$db" "$pending_remote" >&2
      report_unsatisfiable_pending_push "$db" "$pending_remote"
      return 1
    fi
    if [ "$legacy_pending_push_recovered" != "1" ]; then
      ensure_remote_push_retry_fresh "$pending_push_dir" "$db" "pending_push" || return 1
    fi
    if [ -n "$dry_run" ]; then
      printf 'compact: db=%s pending_push=present — dry-run (would retry remote push)\n' "$db"
      return 0
    fi
    printf 'compact: db=%s pending_push=present — retrying remote push before threshold check\n' "$db"
    push_remote_after_compaction "$db" "$pending_remote" "$pending_expected_remote_head" "${pending_expected_remote_head_verified:-0}" "retry" "$pending_compacted_from_head" "$pending_local_branch" "$pending_remote_branch"
    return $?
  fi

  if ! count=$(commit_count "$db"); then
    return 1
  fi
  case "$count" in
    ''|*[!0-9]*)
      printf 'compact: db=%s commit count probe returned invalid value=%s\n' "$db" "$count" >&2
      return 1
      ;;
  esac

  if ! root=$(root_commit "$db"); then
    return 1
  fi
  if [ -z "$root" ]; then
    printf 'compact: db=%s root commit probe returned empty value — fail\n' "$db" >&2
    return 1
  fi

  # Provenance watermark: stamped on first sight at any commit count, so the
  # threshold below only ever counts history written after the stamp.
  resolve_compact_base "$db" "$root" || return 1
  flatten_base="$compact_base"
  if [ "$flatten_base" = "$root" ]; then
    compactable_count="$count"
    base_detail=""
    flatten_target_detail=" root=$root"
  else
    if ! compactable_count=$(commits_since_base "$db" "$flatten_base"); then
      return 1
    fi
    case "$compactable_count" in
      ''|*[!0-9]*)
        printf 'compact: db=%s commits-since-%s probe returned invalid value=%s\n' \
          "$db" "$compact_base_tag" "$compactable_count" >&2
        return 1
        ;;
    esac
    base_detail=" commits_since_base=$compactable_count base=$flatten_base"
    flatten_target_detail="$base_detail"
  fi

  if [ "$compactable_count" -lt "$threshold_commits" ]; then
    if oldgen_has_files "$db"; then
      printf 'compact: db=%s commits=%s%s below_threshold=%s oldgen_archives=present pending_gc=absent — skip (run "gc dolt compact --gc-only" to reclaim if these archives are orphaned)\n' \
        "$db" "$count" "$base_detail" "$threshold_commits"
      return 0
    fi
    printf 'compact: db=%s commits=%s%s below_threshold=%s — skip\n' \
      "$db" "$count" "$base_detail" "$threshold_commits"
    return 0
  fi

  # Runs before the HEAD probe below because it may commit, and every commit
  # hash this run relies on must be captured after it. Skipped under dry-run,
  # which mutates nothing. The watermark above is an ancestor of anything this
  # commits, so it stays valid.
  if [ -z "$dry_run" ]; then
    version_dirty_dolt_ignore "$db"
  fi

  if ! head=$(head_commit "$db"); then
    return 1
  fi
  if [ -z "$head" ]; then
    printf 'compact: db=%s HEAD commit probe returned empty value — fail\n' "$db" >&2
    return 1
  fi
  compacted_from_head="$head"

  if [ -n "$dry_run" ]; then
    printf 'compact: db=%s commits=%s%s — dry-run (would flatten)\n' \
      "$db" "$count" "$flatten_target_detail"
    return 0
  fi

  remote=""
  local_branch="main"
  remote_branch="main"
  expected_remote_head=""
  expected_remote_head_verified=0
  if no_sync_database "$db"; then
    printf 'compact: db=%s remote sync disabled (.no-sync) — compacting locally only\n' "$db"
  elif probed_remote=$(select_remote "$db"); then
    remote="$probed_remote"
  else
    printf 'compact: db=%s remote selection failed — fail\n' "$db" >&2
    return 1
  fi
  if [ -n "$remote" ]; then
    if ! valid_remote_name "$remote"; then
      printf 'compact: db=%s invalid remote name=%s — fail\n' "$db" "$remote" >&2
      return 1
    fi

    refspec_pair=$(resolve_refspec_sql "$db") || return 1
    local_branch=$(printf '%s\n' "$refspec_pair" | sed -n '1p')
    remote_branch=$(printf '%s\n' "$refspec_pair" | sed -n '2p')

    if skip_fetch_for_db "$db"; then
      # skip-fetch opt-out (#2361): the fetch crashes the managed dolt server for
      # uncredentialed remotes. Bypass it and take the same downstream path the
      # fetch-failure branch takes — remote stays set, expected_remote_head="" and
      # expected_remote_head_verified=0 (their initialized values), so the push
      # after local compaction is deferred via a pending-push marker.
      printf 'compact: db=%s remote=%s — skip-fetch set, proceeding from local source of truth\n' "$db" "$remote"
    else
      printf 'compact: db=%s remote=%s — fetching before flatten...\n' "$db" "$remote"
      fetch_rc=0
      fetch_err_tmp=$(mktemp)
      fetch_remote "$db" "$remote" >/dev/null 2>"$fetch_err_tmp" || fetch_rc=$?
      if [ "$fetch_rc" -ne 0 ]; then
        printf 'compact: db=%s remote=%s fetch failed rc=%s — proceeding from local source of truth\n' \
          "$db" "$remote" "$fetch_rc" >&2
        emit_error_file "$db" "$fetch_err_tmp"
      else
        if ! remote_head=$(remote_branch_head "$db" "$remote" "$remote_branch"); then
          rm -f "$fetch_err_tmp"
          return 1
        fi
        expected_remote_head="$remote_head"
        if [ -n "$remote_head" ] && [ "$remote_head" != "$head" ]; then
          case "$remote_head" in
            *[!A-Za-z0-9]*)
              printf 'compact: db=%s remote=%s returned invalid HEAD=%s — fail\n' \
                "$db" "$remote" "$remote_head" >&2
              rm -f "$fetch_err_tmp"
              return 1
              ;;
          esac
          if ! in_local=$(commit_exists_in_local_log "$db" "$remote_head"); then
            rm -f "$fetch_err_tmp"
            return 1
          fi
          if [ "$in_local" != "1" ]; then
            printf 'compact: db=%s remote=%s remote HEAD=%s is not in local history — proceeding from local source of truth; remote push will remain pending\n' \
              "$db" "$remote" "$remote_head" >&2
          else
            expected_remote_head_verified=1
            printf 'compact: db=%s remote=%s fetch ok\n' "$db" "$remote"
          fi
        elif [ "$remote_head" = "$head" ]; then
          expected_remote_head_verified=1
          printf 'compact: db=%s remote=%s fetch ok\n' "$db" "$remote"
        else
          expected_remote_head_verified=0
          printf 'compact: db=%s remote=%s fetch ok; remote HEAD empty — push will verify after local compaction\n' "$db" "$remote"
        fi
      fi
      rm -f "$fetch_err_tmp"
    fi
  fi

  ensure_repair_marker_paths_writable "$db" "$remote" || return 1

  # Race window: between the `head` capture above and the flatten transaction
  # below, a busy database (notably hq, where many writers commit constantly)
  # may move HEAD. The post-flatten value-hash check then fails and the DB is
  # quarantined. Retry preflight up to 3 times with jittered 1-5s sleep,
  # refreshing HEAD between attempts; require HEAD to stay stable across a
  # preflight gather before flattening. This narrows but does not eliminate the
  # race: a writer can still commit between the final HEAD check and DOLT_RESET,
  # in which case post-flatten quarantine catches the run and the next order can
  # retry.
  preflight_tmp=$(mktemp)
  preflight_max_attempts=3
  preflight_attempt=1
  preflight_succeeded=false
  current_head=""
  while [ "$preflight_attempt" -le "$preflight_max_attempts" ]; do
    if [ "$preflight_attempt" -gt 1 ]; then
      if ! head=$(head_commit "$db"); then
        rm -f "$preflight_tmp"
        return 1
      fi
      if [ -z "$head" ]; then
        printf 'compact: db=%s HEAD commit probe returned empty value during retry — fail\n' "$db" >&2
        rm -f "$preflight_tmp"
        return 1
      fi
      compacted_from_head="$head"
    fi

    : > "$preflight_tmp"
    if ! preflight_counts "$db" "$preflight_tmp" "$head"; then
      rm -f "$preflight_tmp"
      return 1
    fi
    if ! preflight_hash=$(db_value_hash "$db"); then
      rm -f "$preflight_tmp"
      return 1
    fi
    if [ -z "$preflight_hash" ]; then
      printf 'compact: db=%s pre-flatten value hash probe returned empty value — fail\n' "$db" >&2
      rm -f "$preflight_tmp"
      return 1
    fi

    if ! current_head=$(head_commit "$db"); then
      rm -f "$preflight_tmp"
      return 1
    fi
    if [ -z "$current_head" ]; then
      printf 'compact: db=%s HEAD commit probe returned empty value during preflight verify — fail\n' "$db" >&2
      rm -f "$preflight_tmp"
      return 1
    fi
    if [ "$current_head" = "$head" ]; then
      preflight_succeeded=true
      break
    fi

    if [ "$preflight_attempt" -lt "$preflight_max_attempts" ]; then
      printf 'compact: db=%s HEAD moved during preflight attempt=%s/%s want_HEAD=%s got_HEAD=%s — retrying\n' \
        "$db" "$preflight_attempt" "$preflight_max_attempts" "$head" "${current_head:-<empty>}" >&2
      sleep "$(awk 'BEGIN{srand(); printf "%d", 1 + rand() * 5}')"
    fi
    preflight_attempt=$((preflight_attempt + 1))
  done

  if [ "$preflight_succeeded" != "true" ]; then
    printf 'compact: db=%s HEAD kept moving across %s preflight attempts last_want_HEAD=%s last_got_HEAD=%s — aborting before flatten\n' \
      "$db" "$preflight_max_attempts" "$head" "${current_head:-<empty>}" >&2
    rm -f "$preflight_tmp"
    return 1
  fi

  if ! pin_preflight_evidence "$db" "$head"; then
    rm -f "$preflight_tmp"
    return 1
  fi

  table_count=$(($(wc -l < "$preflight_tmp")))
  printf 'compact: db=%s commits=%s%s tables=%s — flattening...\n' \
    "$db" "$count" "$flatten_target_detail" "$table_count"

  start=$(date +%s)

  # Capture HEAD one last time immediately before the mutating flatten. The
  # preflight loop already proved HEAD == "$head" stayed stable across the
  # snapshot gather, so this probe runs strictly BEFORE the flatten's own
  # DOLT_RESET/DOLT_COMMIT — any difference from "$head" here can only be an
  # external writer that committed inside the residual preflight->reset window,
  # never the flatten's own commit (which has not happened yet). An empty/failed
  # probe leaves head_before_reset empty, which the writer-race gate treats as
  # "unproven" and therefore falls back to the safe quarantine behavior.
  head_before_reset=$(head_commit "$db" || true)

  live_gate_arm "$db" "flatten" "$head"

  # Soft-reset to the watermark + commit-everything is the flatten
  # transaction. Both run in a single dolt sql invocation so the session keeps
  # the USE selection across the two CALLs. History at or before the watermark
  # is never rewritten.
  reset_rc=0
  reset_err_tmp=$(mktemp)
  dolt_query "$db" "
    CALL DOLT_RESET('--soft', '$flatten_base');
    CALL DOLT_COMMIT('-Am', '$compact_flatten_message');
  " >/dev/null 2>"$reset_err_tmp" || reset_rc=$?

  if [ "$reset_rc" -ne 0 ]; then
    printf 'compact: db=%s flatten failed rc=%s — restoring pre-flatten HEAD=%s\n' \
      "$db" "$reset_rc" "$head" >&2
    emit_error_file "$db" "$reset_err_tmp"
    rm -f "$preflight_tmp"
    rm -f "$reset_err_tmp"
    restore_head_after_flatten_failure "$db" "$head" "$flatten_base" || true
    live_gate_check "$db" "flatten" || return 1
    return 1
  fi
  rm -f "$reset_err_tmp"
  if ! live_gate_check "$db" "flatten"; then
    rm -f "$preflight_tmp"
    return 1
  fi

  flatten_head=$(head_commit "$db" || true)
  # A writer that moved HEAD before the reset made its commit the base of the
  # flatten-window proof, here and in a later quarantine auto-clear. The
  # flatten just orphaned that commit, so pin it before auto-GC can collect it
  # (step 3a above). The pin comes after the flatten_head probe, so no extra
  # call widens the gap in which a writer's commit would be read as the
  # flatten's own. A failed pin is logged and the proofs use the raw hash.
  if [ -n "$head_before_reset" ] && [ "$head_before_reset" != "$head" ]; then
    pin_prereset_evidence "$db" "$head_before_reset" || true
  fi
  if [ -z "$flatten_head" ]; then
    printf 'compact: db=%s post-flatten HEAD probe failed — quarantine and investigate before GC\n' \
      "$db" >&2
    write_quarantine_marker "$db" "post-flatten HEAD probe failed" || {
      rm -f "$preflight_tmp"
      return 1
    }
    rm -f "$preflight_tmp"
    return 1
  fi

  verify_counts_rc=0
  verify_counts "$db" "$preflight_tmp" || verify_counts_rc=$?

  # Writer-race gate (local-verify HEAD-stability). A normal MVCC writer (the
  # beads/mail workload) can commit to this db inside the flatten window, which
  # legitimately adds rows and changes value hashes versus the pre-flight
  # snapshot. That is a benign, self-healing condition — the next scheduled run
  # retries — and must NOT be quarantined (a quarantine marker blocks all future
  # GC of the db and is the production memory-exhaustion bug).
  #
  # We distinguish a writer commit from the flatten's OWN commit using two
  # independent signals, both anchored so the flatten's own commit never trips
  # them:
  #   * head_before_reset != head  — HEAD moved between the stable pre-flight
  #     snapshot and the pre-reset probe. That probe runs before the flatten
  #     mutates anything, so only an external writer can have moved HEAD.
  #   * post_verify_head != flatten_head — HEAD moved past the flatten's own
  #     commit during/after verify_counts. The script issues no commit between
  #     the flatten and this probe, so only an external writer can have moved it.
  # Either signal proves a concurrent writer. If a HEAD probe fails/returns
  # empty we leave the corresponding value empty and the equality below cannot
  # become true, so an unprovable race safely falls through to quarantine.
  post_verify_head=$(head_commit "$db" || true)
  writer_race_detected=0
  if [ -n "$head" ] && [ -n "$head_before_reset" ] && [ "$head_before_reset" != "$head" ]; then
    writer_race_detected=1
    compacted_from_head="$head_before_reset"
  fi
  if [ -n "$flatten_head" ] && [ -n "$post_verify_head" ] && [ "$post_verify_head" != "$flatten_head" ]; then
    writer_race_detected=1
  fi

  if [ "$verify_counts_rc" -ne 0 ]; then
    integrity_reason="${verify_counts_failure_reason:-post-flatten integrity check failed}"
    integrity_guidance="${verify_counts_failure_guidance:-post-flatten integrity check failed; investigate before re-running}"
    # Downgrade quarantine -> defer for specific integrity-failure categories
    # where a concurrent writer is proven, rather than assuming corruption.
    # Each category gets its own proof-gated defer path below: gain+drift
    # (HEAD-proven writer race, or an absorbed-writer race proven
    # additive-only via diff), row-count decrease (HEAD-proven concurrent
    # DELETE), and same-count hash drift, alone or mixed with gain+drift
    # (HEAD-proven concurrent UPDATE, or the busy-db INSERT+UPDATE of ga-mku,
    # with every drifted table proven additive-only over the flatten window
    # DOLT_DIFF(P..flatten_head)). Table-list drift, probe failure, or any
    # case whose specific proof fails still quarantine below unchanged.
    if writer_race_gain_drift_deferrable; then
      printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s) — table value hash drift with row-count increase is concurrent-writer data, not corruption; deferring, will retry next run\n' \
        "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" >&2
      if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
        "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
        "$compacted_from_head" "$local_branch" "$remote_branch"; then
        rm -f "$preflight_tmp"
        return 1
      fi
      rm -f "$preflight_tmp"
      return 0
    fi
    # Option A (#2846): HEAD movement is only a proxy for "pre-flight rows
    # remain reachable". When gain+drift is the only failure category but no
    # concurrent writer was HEAD-proven — the absorbed-writer race, where the
    # writer's commit was folded into the flatten and left no HEAD fingerprint
    # — prove preservation directly by diffing the pre-flight snapshot HEAD
    # against the flatten commit for each gained+drifted table. Purely additive
    # (no removed/modified rows) proves every pre-flight row survived; defer
    # exactly as the HEAD-proven path above does. Any removed/modified row, or
    # a diff-probe failure, fails closed and falls through to the quarantine.
    if [ "${verify_counts_saw_gain:-0}" = "1" ] && \
       [ "${verify_counts_saw_gain_hash_drift:-0}" = "1" ] && \
       [ "${verify_counts_saw_row_decrease:-0}" != "1" ] && \
       [ "${verify_counts_saw_same_count_hash_drift:-0}" != "1" ] && \
       [ "${verify_counts_saw_table_list_change:-0}" != "1" ] && \
       [ "${verify_counts_saw_probe_failure:-0}" != "1" ] && \
       gain_drift_is_additive_only "$db" "$(preflight_diff_from "$head")" "$flatten_head" "$verify_counts_gain_drift_tables"; then
      printf 'compact: db=%s gain+drift proven additive-only via DOLT_DIFF(%s..%s) for tables [%s] — pre-flight rows preserved (absorbed-writer race), not corruption; deferring, will retry next run\n' \
        "$db" "$(preflight_diff_from "$head")" "$flatten_head" "${verify_counts_gain_drift_tables# }" >&2
      if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
        "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
        "${compacted_from_head:-}" "$local_branch" "$remote_branch"; then
        rm -f "$preflight_tmp"
        return 1
      fi
      rm -f "$preflight_tmp"
      return 0
    fi
    # Downgrade quarantine -> defer for concurrent-writer DELETE. A concurrent
    # DELETE during the flatten window legitimately reduces row counts and shifts
    # table value hashes. Safe to defer when a concurrent writer is proven and no
    # other anomaly (unexplained same-count hash drift, table-list change, probe
    # failure, or gain+drift) prevents safe deferral.
    if [ "$writer_race_detected" = "1" ] && \
       [ "${verify_counts_saw_row_decrease:-0}" = "1" ] && \
       [ "${verify_counts_saw_same_count_hash_drift:-0}" != "1" ] && \
       [ "${verify_counts_saw_gain_hash_drift:-0}" != "1" ] && \
       [ "${verify_counts_saw_table_list_change:-0}" != "1" ] && \
       [ "${verify_counts_saw_probe_failure:-0}" != "1" ]; then
      printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s) — row-count decrease is concurrent-writer DELETE, not corruption; deferring, will retry next run\n' \
        "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" >&2
      if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
        "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
        "$compacted_from_head" "$local_branch" "$remote_branch"; then
        rm -f "$preflight_tmp"
        return 1
      fi
      rm -f "$preflight_tmp"
      return 0
    fi
    # Downgrade quarantine -> defer for concurrent-writer UPDATE, alone or
    # mixed with a concurrent INSERT on another table. A concurrent UPDATE
    # during the flatten window changes row values without changing row
    # counts, which verify_counts cannot distinguish from corruption by count
    # alone. Prove it directly over the flatten window: diff P against the
    # flatten commit for each drifted table, where P is the pre-reset HEAD
    # when the writer committed before the reset (its UPDATE is then part of
    # the flatten commit and must not count against it) and the pre-flight
    # snapshot otherwise; with P the pre-reset HEAD, every table that writer
    # changed is proven too. No removed/modified rows and no schema change
    # proves the flatten itself never rewrote the table, so the drift is the
    # concurrent writer's; defer exactly as the other proven-writer-race paths
    # above do. Any removed/modified row, a schema change, a row or table the
    # pre-reset writer deleted back in the flatten commit, a probe failure, a
    # pre-reset HEAD that is not proven to descend from the snapshot, or an
    # unproven HEAD movement fails closed and falls through to quarantine.
    if writer_race_flatten_window_deferrable "$db"; then
      if [ "${verify_counts_saw_gain_hash_drift:-0}" = "1" ]; then
        flatten_proof_category="mixed row-gain and same-count table value hash drift"
        flatten_proof_writer="concurrent-writer INSERT+UPDATE"
      else
        flatten_proof_category="same-count table value hash drift"
        flatten_proof_writer="concurrent-writer UPDATE"
      fi
      printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s) — %s proven additive-only via DOLT_DIFF(%s..%s) for tables [%s] is %s, not corruption; deferring, will retry next run\n' \
        "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" "$flatten_proof_category" "$flatten_proof_base" "$flatten_head" "$flatten_proof_tables" "$flatten_proof_writer" >&2
      if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
        "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
        "$compacted_from_head" "$local_branch" "$remote_branch"; then
        rm -f "$preflight_tmp"
        return 1
      fi
      rm -f "$preflight_tmp"
      return 0
    fi
    if [ "$writer_race_detected" = "1" ] && \
       { [ "${verify_counts_saw_gain_hash_drift:-0}" = "1" ] || \
         [ "${verify_counts_saw_row_decrease:-0}" = "1" ] || \
         [ "${verify_counts_saw_same_count_hash_drift:-0}" = "1" ]; }; then
      integrity_defer_blocked_by=""
      [ "${verify_counts_saw_table_list_change:-0}" = "1" ] && \
        integrity_defer_blocked_by="$integrity_defer_blocked_by table_list_change"
      [ "${verify_counts_saw_probe_failure:-0}" = "1" ] && \
        integrity_defer_blocked_by="$integrity_defer_blocked_by probe_failure"
      [ "${verify_counts_saw_row_decrease:-0}" = "1" ] && \
        [ "${verify_counts_saw_gain_hash_drift:-0}" = "1" ] && \
        integrity_defer_blocked_by="$integrity_defer_blocked_by row_decrease_with_gain_drift"
      [ "${verify_counts_saw_gain:-0}" != "1" ] && \
        integrity_defer_blocked_by="$integrity_defer_blocked_by missing_row_gain"
      [ -n "$flatten_proof_failure" ] && \
        integrity_defer_blocked_by="$integrity_defer_blocked_by flatten_window_proof"
      integrity_defer_blocked_by=${integrity_defer_blocked_by# }
      if [ -n "$flatten_proof_failure" ]; then
        printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s), but %s; quarantine unchanged\n' \
          "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" "$flatten_proof_failure" >&2
      else
        printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s), but additional integrity failure category prevents defer blocked_by=%s; quarantine unchanged\n' \
          "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" "${integrity_defer_blocked_by:-unspecified}" >&2
      fi
    fi
    printf 'compact: db=%s post-flatten INTEGRITY check failed — escalate (%s)\n' \
      "$db" "$integrity_guidance" >&2
    write_quarantine_marker "$db" "$integrity_reason" \
      "integrity_table_drift=${verify_counts_drift_details#;}" \
      "integrity_failure_guidance=$integrity_guidance" \
      "integrity_defer_blocked_by=${integrity_defer_blocked_by:-}" || {
      preserve_head_after_integrity_failure "$db" "$flatten_head" || true
      rm -f "$preflight_tmp"
      return 1
    }
    preserve_head_after_integrity_failure "$db" "$flatten_head" || true
    rm -f "$preflight_tmp"
    return 1
  fi
  pre_db_hash_head=$(head_commit "$db" || true)
  if ! postflight_hash=$(db_value_hash "$db"); then
    printf 'compact: db=%s post-flatten value hash probe failed — quarantine and investigate before GC\n' \
      "$db" >&2
    write_quarantine_marker "$db" "post-flatten value hash probe failed" || {
      preserve_head_after_integrity_failure "$db" "$flatten_head" || true
      rm -f "$preflight_tmp"
      return 1
    }
    preserve_head_after_integrity_failure "$db" "$flatten_head" || true
    rm -f "$preflight_tmp"
    return 1
  fi
  if [ -z "$postflight_hash" ]; then
    printf 'compact: db=%s post-flatten value hash probe returned empty value — quarantine and investigate before GC\n' \
      "$db" >&2
    write_quarantine_marker "$db" "post-flatten value hash probe returned empty value" || {
      preserve_head_after_integrity_failure "$db" "$flatten_head" || true
      rm -f "$preflight_tmp"
      return 1
    }
    preserve_head_after_integrity_failure "$db" "$flatten_head" || true
    rm -f "$preflight_tmp"
    return 1
  fi
  post_db_hash_head=$(head_commit "$db" || true)
  db_hash_writer_race_detected=0
  if [ -n "$flatten_head" ] && [ -n "$pre_db_hash_head" ] && [ "$pre_db_hash_head" != "$flatten_head" ]; then
    db_hash_writer_race_detected=1
  fi
  if [ -n "$flatten_head" ] && [ -n "$post_db_hash_head" ] && [ "$post_db_hash_head" != "$flatten_head" ]; then
    db_hash_writer_race_detected=1
  fi
  if [ -n "$pre_db_hash_head" ] && [ -n "$post_db_hash_head" ] && [ "$post_db_hash_head" != "$pre_db_hash_head" ]; then
    db_hash_writer_race_detected=1
  fi
  if [ "$db_hash_writer_race_detected" = "1" ]; then
    writer_race_detected=1
  fi
  if [ "$postflight_hash" != "$preflight_hash" ]; then
    if [ "$db_hash_writer_race_detected" = "1" ]; then
      # The DB hash probe runs after table-level verification has already
      # passed. HEAD movement across this probe means an external writer may
      # have changed any value without changing the checked table row counts.
      db_hash_drift_detail="database value hash drift"
      if [ "${verify_counts_saw_gain:-0}" = "1" ]; then
        db_hash_drift_detail="database value hash drift with row-count increase"
      fi
      printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s pre_db_hash_HEAD=%s post_db_hash_HEAD=%s) — %s is concurrent-writer data, not corruption; deferring, will retry next run\n' \
        "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" "${pre_db_hash_head:-<empty>}" "${post_db_hash_head:-<empty>}" "$db_hash_drift_detail" >&2
      if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
        "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
        "$compacted_from_head" "$local_branch" "$remote_branch"; then
        rm -f "$preflight_tmp"
        return 1
      fi
      rm -f "$preflight_tmp"
      return 0
    fi
    if [ "${verify_counts_saw_gain:-0}" = "1" ]; then
      # Same writer-race downgrade as the per-table gain+drift case above: a
      # proven concurrent writer that added rows also shifts the whole-database
      # value hash. Defer instead of quarantining. A stable-HEAD gain+drift here
      # is still a genuine anomaly and quarantines unchanged.
      if [ "$writer_race_detected" = "1" ]; then
        printf 'compact: db=%s writer race detected during flatten (snapshot_HEAD=%s pre_reset_HEAD=%s flatten_HEAD=%s post_verify_HEAD=%s) — database value hash drift with row-count increase is concurrent-writer data, not corruption; deferring, will retry next run\n' \
          "$db" "$head" "${head_before_reset:-<empty>}" "$flatten_head" "${post_verify_head:-<empty>}" >&2
        if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
          "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
          "$compacted_from_head" "$local_branch" "$remote_branch"; then
          rm -f "$preflight_tmp"
          return 1
        fi
        rm -f "$preflight_tmp"
        return 0
      fi
      # Option A's per-table DOLT_DIFF preservation proof is intentionally NOT
      # extended to this whole-database value-hash path. It is reachable only
      # when per-table verify already PASSED (verify_counts_rc==0) yet the
      # aggregate DB hash drifted with a row gain and no writer was HEAD-proven
      # — a near-unreachable combination for real appends, since a genuine
      # per-table row gain would have tripped the per-table gain+drift signal
      # (proven additive-only and deferred above). Quarantine is the safe
      # default here; revisit only if a real incident shows this path reachable.
      printf 'compact: db=%s value hash changed with row-count increase before=%s after=%s — quarantine and investigate before GC\n' \
        "$db" "$preflight_hash" "$postflight_hash" >&2
      write_quarantine_marker "$db" "post-flatten value hash changed with row-count increase" \
        "database_value_hash_drift=before=$preflight_hash,after=$postflight_hash,category=row_count_gain_db_hash_drift" || {
        preserve_head_after_integrity_failure "$db" "$flatten_head" || true
        rm -f "$preflight_tmp"
        return 1
      }
      preserve_head_after_integrity_failure "$db" "$flatten_head" || true
      rm -f "$preflight_tmp"
      return 1
    else
      # Per-table verification passed, no row gain, no HEAD movement — the
      # remaining benign explanations are standing uncommitted working-set
      # state on a tracked table that the flatten's -Am committed (observed
      # on a production hq: one dirty cursor cell in `config`) and tables the
      # -Am first-committed because they were never in the committed root
      # (gc's __gc_read_only_probe; daa 2026-08-04). Prove each drifted table
      # belongs to one of those categories; defer exactly as the proven
      # writer-race paths do. Anything else stays quarantined.
      if db_root_drift_within_verified_tables "$db" "$(preflight_diff_from "$head")" "$flatten_head" "$preflight_tmp"; then
        printf 'compact: db=%s committed-root drift confined to verified table(s) [%s], first-committed unversioned table(s) [%s] and dropped dolt_ignore'"'"'d table(s) [%s] via DOLT_DIFF_STAT(%s..%s) with per-table verification passed — absorbed working-set state committed by the flatten, not corruption; deferring, will retry next run\n' \
          "$db" "${db_root_drift_proven_tables:-}" "${db_root_drift_first_committed_tables:-}" "${db_root_drift_dropped_ignored_tables:-}" "$(preflight_diff_from "$head")" "$flatten_head" >&2
        if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
          "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
          "$compacted_from_head" "$local_branch" "$remote_branch"; then
          rm -f "$preflight_tmp"
          return 1
        fi
        rm -f "$preflight_tmp"
        return 0
      fi
      printf 'compact: db=%s value hash changed without row-count increase before=%s after=%s — quarantine and investigate before GC\n' \
        "$db" "$preflight_hash" "$postflight_hash" >&2
      write_quarantine_marker "$db" "post-flatten value hash changed without row-count increase" \
        "database_value_hash_drift=before=$preflight_hash,after=$postflight_hash,category=same_row_count_db_hash_drift" \
        "db_root_drift_stat_tables=${db_root_drift_stat_tables:-unavailable}" || {
        preserve_head_after_integrity_failure "$db" "$flatten_head" || true
        rm -f "$preflight_tmp"
        return 1
      }
      preserve_head_after_integrity_failure "$db" "$flatten_head" || true
      rm -f "$preflight_tmp"
      return 1
    fi
  fi
  if [ "${verify_counts_saw_gain:-0}" = "1" ]; then
    printf 'compact: db=%s row-count increase passed value-hash verification — full GC allowed\n' \
      "$db"
  fi

  # Treat HEAD movement after the database-hash probes as a final signal that
  # this is not a quiet compaction window. Deferring here avoids starting an
  # expensive full GC while a writer is already known to be active. This probe
  # is intentionally not described as quiescence: a writer can still commit
  # after it. Concurrent-GC correctness comes from Dolt's online-GC safepoint
  # controller; this check only detects the residual window we can observe and
  # leaves reclamation for a quieter retry.
  # A failed HEAD probe (empty result) is treated as quiet and allows GC: this
  # fence is an optimization, not a safety boundary, and the pending-GC retry
  # path is unfenced regardless.
  final_verify_head=$(head_commit "$db" || true)
  if [ -n "$flatten_head" ] && [ -n "$final_verify_head" ] && [ "$final_verify_head" != "$flatten_head" ]; then
    printf 'compact: db=%s writer race detected during flatten verification (snapshot_HEAD=%s flatten_HEAD=%s final_verify_HEAD=%s) — deferring full GC until the next quiet run\n' \
      "$db" "$head" "$flatten_head" "$final_verify_head" >&2
    if ! defer_writer_race_after_flatten "$db" "$flatten_head" \
      "$remote" "$expected_remote_head" "$expected_remote_head_verified" \
      "$compacted_from_head" "$local_branch" "$remote_branch"; then
      rm -f "$preflight_tmp"
      return 1
    fi
    rm -f "$preflight_tmp"
    return 0
  fi

  rm -f "$preflight_tmp"

  after_count=$(commit_count "$db" || true)

  # Integrity passed, so the preflight commit is no longer needed as
  # review evidence. Drop the pin before full GC so the flatten's
  # orphaned graph (including that commit) can actually be reclaimed.
  unpin_preflight_evidence "$db"

  # A bare CALL DOLT_GC('--archive-level=0') only reclaims working-set chunks —
  # the bulk of the orphaned history lives in noms/oldgen/ archives that
  # require --full to rewrite. Since flatten always orphans the entire prior
  # commit graph, --full is always appropriate here.
  if run_full_gc "$db" "flatten ok commits=$count->${after_count:-?} but" \
    "commits=$count->${after_count:-?}" "$start" "post-flatten full GC"; then
    clear_compact_marker "$pending_gc_dir" "$db"
    primary_push_rc=0
    push_remote_after_compaction "$db" "$remote" "$expected_remote_head" "$expected_remote_head_verified" "initial" "$compacted_from_head" "$local_branch" "$remote_branch" || primary_push_rc=$?
    if [ -n "$remote" ]; then
      reconcile_backup_remotes "$db" "$remote" "$compacted_from_head" "$local_branch" "$remote_branch" || true
    fi
    return "$primary_push_rc"
  fi
  if [ "$live_gate_failed" = "1" ]; then
    return 1
  fi
  write_compact_marker "$pending_gc_dir" "$db" "flatten succeeded but full GC failed" \
    "remote=$remote" "expected_remote_head=$expected_remote_head" \
    "expected_remote_head_verified=$expected_remote_head_verified" \
    "compacted_from_head=$compacted_from_head" \
    "local_branch=$local_branch" \
    "remote_branch=$remote_branch" || return 1
  return 1
}

bare_gc_database() {
  db="$1"

  if [ -n "$only_dbs" ]; then
    case ",$only_dbs," in
      *,"$db",*) ;;
      *)
        printf 'compact: db=%s not in GC_DOLT_COMPACT_ONLY_DBS — skip\n' "$db"
        return 0
        ;;
    esac
  fi

  if has_compact_marker "$quarantine_dir" "$db"; then
    report_existing_quarantine "$db"
    return 1
  fi

  if [ -n "$dry_run" ]; then
    printf 'compact: db=%s — dry-run (would bare GC)\n' "$db"
    return 0
  fi

  run_bare_gc "$db" "bare GC"
}

# gc_only_database — reclaim orphaned chunks on one database via a full
# CALL DOLT_GC('--full', '--archive-level=0'), with no flatten and no
# commit-count threshold. This is
# the operator-invoked reclaim path (--gc-only) for a database stranded below
# the flatten threshold with orphaned oldgen archives: a prior flatten dropped
# its commit count below the threshold but the post-flatten full GC was
# deferred, quarantined-then-cleared, or otherwise never ran, so the scheduled
# threshold-gated compactor skips it forever and never reclaims the orphaned
# chunks. Unlike bare-GC (working-set CALL DOLT_GC('--archive-level=0')),
# --full rewrites oldgen so
# the orphaned history is actually reclaimed (see
# docs/troubleshooting/dolt-bloat-recovery.md). Honors GC_DOLT_COMPACT_ONLY_DBS,
# GC_DOLT_COMPACT_DRY_RUN, and the per-db quarantine marker; does NOT write
# pending-GC / pending-push markers (those are flatten-remediation state).
gc_only_database() {
  db="$1"

  if [ -n "$only_dbs" ]; then
    case ",$only_dbs," in
      *,"$db",*) ;;
      *)
        printf 'compact: db=%s not in GC_DOLT_COMPACT_ONLY_DBS — skip\n' "$db"
        return 0
        ;;
    esac
  fi

  if has_compact_marker "$quarantine_dir" "$db"; then
    # Same operator-visible state as a scheduled refusal, so it reports the
    # same way: stdout alone leaves the quarantine off the bus entirely.
    report_existing_quarantine "$db"
    return 1
  fi

  if [ -n "$dry_run" ]; then
    printf 'compact: db=%s — dry-run (would reclaim via DOLT_GC --full)\n' "$db"
    return 0
  fi

  start=$(date +%s)
  run_full_gc "$db" "gc-only reclaim" "gc-only reclaim" "$start" "gc-only reclaim"
}

# shellcheck disable=SC2317
cleanup() {
  if [ "$flock_acquired" = "1" ]; then
    flock -u 9 2>/dev/null || true
    exec 9>&- 2>/dev/null || true
    rm -f "$lock_path" 2>/dev/null || true
  fi
  if [ -n "$lock_cleanup" ]; then
    rm -f "$lock_pid_path" "$lock_cmd_path" 2>/dev/null || true
    rmdir "$lock_cleanup" 2>/dev/null || true
  fi
  if [ -n "${_meta_tmp:-}" ]; then
    rm -f "$_meta_tmp"
  fi
  if [ -n "${_db_tmp:-}" ]; then
    rm -f "$_db_tmp"
  fi
  if [ -n "${_unique_db_tmp:-}" ]; then
    rm -f "$_unique_db_tmp"
  fi
}

lock_process_command() {
  pid="$1"
  command -v ps >/dev/null 2>&1 || return 1
  ps -p "$pid" -o command= 2>/dev/null | sed -n '1p'
}

lock_holder_alive() {
  [ -f "$lock_pid_path" ] || return 1
  pid=$(sed -n '1p' "$lock_pid_path" 2>/dev/null || true)
  case "$pid" in
    ''|*[!0-9]*) return 1 ;;
  esac

  current_cmd=$(lock_process_command "$pid" || true)
  if [ -f "$lock_cmd_path" ]; then
    expected_cmd=$(sed -n '1p' "$lock_cmd_path" 2>/dev/null || true)
    if [ -n "$current_cmd" ] && [ "$current_cmd" = "$expected_cmd" ]; then
      return 0
    fi
    if [ -n "$current_cmd" ]; then
      return 1
    fi
  fi

  if kill -0 "$pid" 2>/dev/null; then
    return 0
  fi
  [ -n "$current_cmd" ]
}

claim_lock_dir() {
  old_umask=$(umask)
  umask 077
  if ! mkdir "$lock_dir" 2>/dev/null; then
    umask "$old_umask"
    return 1
  fi
  if ! printf '%s\n' "$$" > "$lock_pid_path"; then
    umask "$old_umask"
    rmdir "$lock_dir" 2>/dev/null || true
    printf 'compact: unable to write lock metadata %s\n' "$lock_pid_path" >&2
    exit 1
  fi
  lock_cmd=$(lock_process_command "$$" || true)
  if [ -n "$lock_cmd" ]; then
    printf '%s\n' "$lock_cmd" > "$lock_cmd_path" 2>/dev/null || true
  fi
  umask "$old_umask"
  lock_cleanup="$lock_dir"
  return 0
}

clear_stale_lock_dir() {
  [ -d "$lock_dir" ] || return 0
  if [ ! -f "$lock_pid_path" ]; then
    sleep 1
  fi
  if lock_holder_alive; then
    return 1
  fi
  rm -f "$lock_pid_path" "$lock_cmd_path" 2>/dev/null || true
  rmdir "$lock_dir" 2>/dev/null
}

decimal_less_than() {
  awk -v left="$1" -v right="$2" 'BEGIN {
    while (length(left) > 1 && substr(left, 1, 1) == "0") left = substr(left, 2)
    while (length(right) > 1 && substr(right, 1, 1) == "0") right = substr(right, 2)
    if (length(left) < length(right)) exit 0
    if (length(left) > length(right)) exit 1
    exit !("x" left < "x" right)
  }'
}

disk_preflight() {
  _dp_min_free="${GC_DOLT_COMPACT_MIN_FREE_BYTES:-5368709120}"
  case "$_dp_min_free" in
    0)
      return 0
      ;;
    ''|*[!0-9]*)
      printf 'compact: GC_DOLT_COMPACT_MIN_FREE_BYTES=%s is invalid — must be a non-negative integer\n' \
        "$_dp_min_free" >&2
      exit 2
      ;;
  esac

  if [ "$explicit_external_local_dolt" = "1" ]; then
    return 0
  fi

  _dp_data_dir="$DOLT_DATA_DIR"
  case "$_dp_data_dir" in
    -*) _dp_data_dir="./$_dp_data_dir" ;;
  esac
  if ! _dp_df_out=$(df -Pk "$_dp_data_dir" 2>/dev/null); then
    printf 'compact: disk pre-flight probe failed: %s\n' "$DOLT_DATA_DIR" >&2
    return 1
  fi
  _dp_available_kb=$(printf '%s\n' "$_dp_df_out" | awk 'NR==2{
    for (i = 4; i <= NF; i++) {
      if ($i ~ /^[0-9]+%$/ && $(i-1) ~ /^-?[0-9]+$/ && $(i-2) ~ /^[0-9]+$/ && $(i-3) ~ /^[0-9]+$/) {
        print $(i-1)
        exit
      }
    }
  }')
  case "${_dp_available_kb:-}" in
    -[0-9]*)
      case "${_dp_available_kb#-}" in
        *[!0-9]*) ;;
        *) _dp_available_kb=0 ;;
      esac
      ;;
  esac
  case "${_dp_available_kb:-}" in
    ''|*[!0-9]*)
      printf 'compact: disk pre-flight probe failed: %s\n' "$DOLT_DATA_DIR" >&2
      return 1
      ;;
  esac
  _dp_available_bytes=$(awk -v available_kb="$_dp_available_kb" 'BEGIN { printf "%.0f", available_kb * 1024 }')
  if decimal_less_than "$_dp_available_bytes" "$_dp_min_free"; then
    disk_critical=1
    disk_critical_reason="free disk below GC_DOLT_COMPACT_MIN_FREE_BYTES: free_bytes=$_dp_available_bytes floor=$_dp_min_free"
    printf 'compact: disk CRITICAL: free_bytes=%s floor=%s DOLT_DATA_DIR=%s\n' \
      "$_dp_available_bytes" "$_dp_min_free" "$DOLT_DATA_DIR" >&2
    case "$only_dbs" in
      ''|*,*)
        ;;
      *)
        if valid_database_name "$only_dbs" && has_compact_marker "$pending_gc_dir" "$only_dbs"; then
          if [ -n "$only_dbs_env_input" ]; then
            printf 'compact: db=%s pending_gc=present — GC_DOLT_COMPACT_ONLY_DBS does not grant recovery under critical disk; run gc dolt compact --only-db %s without it set\n' \
              "$only_dbs" "$only_dbs" >&2
            return 0
          fi
          pending_gc_recovery_only=1
          printf 'compact: db=%s pending_gc=present — proceeding with recovery only under critical disk\n' "$only_dbs" >&2
          return 0
        fi
        ;;
    esac
    return 0
  fi
}

# record_disk_hold DB REASON
#   Record a database whose work the critical-disk floor held, for the order
#   outcome declaration. Database names pass valid_database_name and reasons
#   are fixed text, so neither needs JSON escaping.
record_disk_hold() {
  disk_held_scopes="${disk_held_scopes:+$disk_held_scopes,}$(printf '{"scope":"%s","reason":"%s"}' "$1" "$2")"
}

# write_order_outcome declares critical-disk holds to the order runner through
# GC_ORDER_OUTCOME_FILE (contract: core assets/scripts/order_outcome.sh):
# skipped when no GC ran, partial when a working-set GC still ran.
# A run that held nothing writes nothing and records as a plain completion.
write_order_outcome() {
  if [ -z "${GC_ORDER_OUTCOME_FILE:-}" ] || [ -z "$disk_held_scopes" ]; then
    return 0
  fi
  outcome_kind=skipped
  if [ "$compact_gc_ran" = "1" ]; then
    outcome_kind=partial
  fi
  if ! printf '{"outcome":"%s","reason":"%s","scopes":[%s]}\n' \
    "$outcome_kind" "$disk_critical_reason" "$disk_held_scopes" > "$GC_ORDER_OUTCOME_FILE"; then
    printf 'compact: unable to write order outcome declaration to %s\n' "$GC_ORDER_OUTCOME_FILE" >&2
    return 1
  fi
}

acquire_lock() {
  if command -v flock >/dev/null 2>&1; then
    old_umask=$(umask)
    umask 077
    if ! : >> "$lock_path" 2>/dev/null; then
      umask "$old_umask"
      if [ -d "$lock_path" ]; then
        return 1
      fi
      printf 'compact: unable to create lock file %s\n' "$lock_path" >&2
      exit 1
    fi
    if ! exec 9<>"$lock_path"; then
      umask "$old_umask"
      if [ -d "$lock_path" ]; then
        return 1
      fi
      printf 'compact: unable to open lock file %s\n' "$lock_path" >&2
      exit 1
    fi
    umask "$old_umask"
    chmod 600 "$lock_path" 2>/dev/null || true
    if ! flock -n 9; then
      return 1
    fi
    flock_acquired=1
    if claim_lock_dir; then
      return 0
    fi
    if [ -d "$lock_dir" ] && clear_stale_lock_dir && claim_lock_dir; then
      return 0
    fi
    return 1
  fi

  if claim_lock_dir; then
    return 0
  fi
  if [ -d "$lock_dir" ] && clear_stale_lock_dir && claim_lock_dir; then
    return 0
  fi
  if [ -d "$lock_dir" ]; then
    return 1
  fi

  printf 'compact: unable to create lock directory %s\n' "$lock_dir" >&2
  exit 1
}

# compact_db_selected DB succeeds when GC_DOLT_COMPACT_ONLY_DBS (with --only-db)
# is unset or names DB, the same rule every per-database pass applies.
compact_db_selected() {
  [ -n "$only_dbs" ] || return 0
  case ",$only_dbs," in
    *,"$1",*) return 0 ;;
  esac
  return 1
}

# compact_unreached_databases INDEX prints, comma-separated, the selected
# databases after line INDEX of the unique database list, or none.
compact_unreached_databases() {
  _cud_list=""
  _cud_line=0
  while IFS= read -r _cud_db; do
    _cud_line=$((_cud_line + 1))
    [ "$_cud_line" -gt "$1" ] || continue
    [ -n "$_cud_db" ] || continue
    compact_db_selected "$_cud_db" || continue
    _cud_list="${_cud_list:+$_cud_list,}$_cud_db"
  done < "$_unique_db_tmp"
  printf '%s\n' "${_cud_list:-none}"
}

# compact_each_database PASS FAILURE_LABEL runs the per-database PASS on every
# discovered database. An ordinary failure is counted and the run moves on to
# the next database; the run exits 1 after the last one if any failed. A failed
# live-database gate ends the run at once: no further database is touched, and
# the diagnostic names the step that failed and the selected databases the run
# never reached.
compact_each_database() {
  _ced_pass="$1"
  _ced_label="$2"
  failed_count=0
  _ced_line=0
  while IFS= read -r _ced_db; do
    _ced_line=$((_ced_line + 1))
    [ -n "$_ced_db" ] || continue
    live_gate_reset
    _ced_rc=0
    "$_ced_pass" "$_ced_db" || _ced_rc=$?
    if [ "$live_gate_failed" = "1" ]; then
      printf 'compact: db=%s live database gate failed after %s — aborting the run; selected databases not reached: %s\n' \
        "$_ced_db" "$live_gate_failed_step" "$(compact_unreached_databases "$_ced_line")" >&2
      exit 1
    fi
    if [ "$_ced_rc" -ne 0 ]; then
      failed_count=$((failed_count + 1))
    fi
  done < "$_unique_db_tmp"

  if [ "$failed_count" -gt 0 ]; then
    printf 'compact: %s database(s) failed %s\n' "$failed_count" "$_ced_label" >&2
    exit 1
  fi
  return 0
}

main() {
  lock_cleanup=""
  flock_acquired=""
  _meta_tmp=""
  _db_tmp=""
  _unique_db_tmp=""
  trap cleanup EXIT

  # Non-blocking host:port lock. Skip rather than queue up; the other
  # compactor is handling this Dolt server.
  if ! acquire_lock; then
    printf 'compact: another compaction already running for %s:%s — skipping\n' \
      "$host" "$GC_DOLT_PORT"
    exit 0
  fi

  if [ "$gc_only" != "1" ] && [ "$bare_gc" != "1" ]; then
    disk_preflight
  fi

  _meta_tmp=$(mktemp)
  metadata_files > "$_meta_tmp"

  _db_tmp=$(mktemp)
  _unique_db_tmp=$(mktemp)
  discover_database_names > "$_db_tmp"

  seen_dbs=""
  while IFS= read -r db; do
    [ -n "$db" ] || continue
    case " $seen_dbs " in
      *" $db "*) continue ;;
    esac
    seen_dbs="$seen_dbs $db"
    printf '%s\n' "$db" >> "$_unique_db_tmp"
  done < "$_db_tmp"

  if [ "$gc_only" = "1" ]; then
    compact_each_database gc_only_database "gc-only reclaim"
    exit 0
  fi

  if [ "$bare_gc" = "1" ]; then
    compact_each_database bare_gc_database "bare GC"
    exit 0
  fi

  compact_each_database flatten_database "compaction"
  write_order_outcome || exit 1
  exit 0
}

main "$@"
