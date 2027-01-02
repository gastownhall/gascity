#!/usr/bin/env bash
# jsonl-export — export every bead scope to JSONL and push to a git archive.
#
# Core exec order. All operations are deterministic: `gc bd export` per scope
# (the city and each rig, reached through `gc bd`, so bd picks the transport),
# jq record-count comparisons against the spike threshold, git
# add/commit/push. No LLM judgment needed.
#
# The archive holds bd's native export format, one issue per line with its
# labels, dependencies and comments embedded, so a snapshot restores with
# `gc bd import <file>`.
#
# Runs as an exec order (no LLM, no agent, no wisp).
set -euo pipefail

CITY="${GC_CITY_PATH:-${GC_CITY:-.}}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# CITY_ABS is read by scope_bd.sh.
# shellcheck disable=SC2034
CITY_ABS="$(cd "$CITY" 2>/dev/null && pwd -P || printf '%s\n' "$CITY")"
# shellcheck disable=SC1091
. "$SCRIPT_DIR/scope_bd.sh"
# shellcheck disable=SC1091
. "$SCRIPT_DIR/order_outcome.sh"

# jq is a hard dependency: count_jsonl_rows below relies on it, and a missing
# jq would silently zero every record count and could mask spikes on a stale
# baseline. Fail loud at startup instead.
if ! command -v jq >/dev/null 2>&1; then
    echo "jsonl-export: jq is required but not found in PATH" >&2
    exit 1
fi
PACK_STATE_DIR="${GC_PACK_STATE_DIR:-${GC_CITY_RUNTIME_DIR:-$CITY/.gc/runtime}/packs/core}"
LEGACY_PACK_STATE_DIR="${GC_CITY_RUNTIME_DIR:-$CITY/.gc/runtime}/packs/maintenance"
LEGACY_PACK_ARCHIVE_REPO="$LEGACY_PACK_STATE_DIR/jsonl-archive"
LEGACY_ARCHIVE_REPO="$CITY/.gc/jsonl-archive"
LEGACY_STATE_FILE="$CITY/.gc/jsonl-export-state.json"

# Configurable via environment (defaults match the old formula).
SPIKE_THRESHOLD="${GC_JSONL_SPIKE_THRESHOLD:-20}"  # percentage (0-100)
# Skip the percentage spike check when the previous record count is below
# this absolute floor — small-N percentages are noise. A fresh bead store
# growing 10→309 records during stand-up legitimately trips a 20% delta on
# every cycle; raising the floor to 100 keeps the check meaningful on real
# data while suppressing stand-up flares. Set to 0 to disable.
MIN_PREV_FOR_SPIKE_CHECK="${GC_JSONL_MIN_PREV_FOR_SPIKE:-100}"
MAX_PUSH_FAILURES="${GC_JSONL_MAX_PUSH_FAILURES:-3}"
PUSH_RETRY_DELAY_MIN="${GC_JSONL_PUSH_RETRY_DELAY_MIN:-1}"
PUSH_RETRY_DELAY_SPAN="${GC_JSONL_PUSH_RETRY_DELAY_SPAN:-4}"
SCRUB="${GC_JSONL_SCRUB:-true}"
ARCHIVE_REPO="${GC_JSONL_ARCHIVE_REPO:-$PACK_STATE_DIR/jsonl-archive}"
# Re-log the archive mode at least this often (seconds) even without a mode
# transition, so operators who missed the first line still see the current
# configuration. Default one week.
MODE_RELOG_INTERVAL_SECONDS="${GC_JSONL_MODE_RELOG_INTERVAL:-604800}"
# Keep the local archive's Git object database bounded. Each export commit
# creates loose objects even in local-only mode; without periodic packing a
# busy city can exhaust the host filesystem long before Git's object count
# alone reaches its built-in auto-gc trigger. Maintenance runs after the
# export, never before it, and packs incrementally (git repack --geometric,
# git 2.32 or newer): it merges only the loose objects and the small packs, so
# the archive's large pack is left as it is.
GC_LOOSE_OBJECT_LIMIT="${GC_JSONL_GC_LOOSE_OBJECTS:-2000}"
GC_LOOSE_KB_LIMIT="${GC_JSONL_GC_LOOSE_KB:-262144}"
GC_WINDOW_MEMORY="${GC_JSONL_GC_WINDOW_MEMORY:-256m}"
# A repack writes new packs before it removes the old ones, so it only starts
# when the archive's filesystem can hold the copy and still keep this many KiB
# free (default 500 MiB, the managed Dolt floor). When it cannot hold a copy
# of the whole archive, the repack leaves the largest pack out. 0 disables the
# check.
GC_MIN_FREE_KB="${GC_JSONL_GC_MIN_FREE_KB:-512000}"

# Cached archive mode ("push" or "local-only"). Resolved once on the first
# get_archive_mode call and reused thereafter so every push checkpoint in a
# single run sees a consistent value even if an operator adds or removes the
# origin remote mid-run.
ARCHIVE_MODE=""

require_non_negative_integer() {
    local name="$1"
    local value="$2"

    case "$value" in
        ''|*[!0-9]*)
            echo "jsonl-export: $name must be a non-negative integer" >&2
            exit 1
            ;;
    esac
    # [ ] rejects a value beyond the 64-bit range with an error, which the
    # later if tests of this setting would read as false.
    if ! [ "$value" -ge 0 ] 2>/dev/null; then
        echo "jsonl-export: $name must be at most 9223372036854775807" >&2
        exit 1
    fi
}

require_non_negative_integer GC_JSONL_GC_LOOSE_OBJECTS "$GC_LOOSE_OBJECT_LIMIT"
require_non_negative_integer GC_JSONL_GC_LOOSE_KB "$GC_LOOSE_KB_LIMIT"
require_non_negative_integer GC_JSONL_GC_MIN_FREE_KB "$GC_MIN_FREE_KB"
# Git reads pack.windowMemory as a byte count with an optional unit suffix,
# takes 0 to mean no limit and a leading 0 as octal; reject all of those now
# rather than on the first packing run.
case "${GC_WINDOW_MEMORY%[kKmMgG]}" in
    ''|0*|*[!0-9]*)
        echo "jsonl-export: GC_JSONL_GC_WINDOW_MEMORY must be a positive byte count, without leading zeros, with an optional k, m or g suffix in either case (e.g. 256m)" >&2
        exit 1
        ;;
esac

resolve_escalate_script() {
    local candidate
    local pack
    local system_packs="${GC_SYSTEM_PACKS_DIR:-$CITY/.gc/system/packs}"

    if [ -n "${GC_ESCALATE_SCRIPT:-}" ]; then
        printf '%s\n' "$GC_ESCALATE_SCRIPT"
        return
    fi
    for pack in ${GC_ESCALATE_SEARCH_PACKS:-gastown maintenance bd core}; do
        candidate="$system_packs/$pack/assets/scripts/escalate.sh"
        if [ -x "$candidate" ]; then
            printf '%s\n' "$candidate"
            return
        fi
    done
    printf '%s\n' "$SCRIPT_DIR/escalate.sh"
}

ESCALATE_SCRIPT="$(resolve_escalate_script)"

maintenance_done() {
    local summary="$1"
    local target="${GC_MAINTENANCE_DONE_TARGET:-}"

    [ -n "$target" ] || return 0
    gc session nudge "$target" "MAINTENANCE_DONE: $summary" 2>/dev/null || true
}

# Count issue records in an archived snapshot. Current snapshots are gc bd export
# JSONL (one record per line; memory records carry "_type":"memory" and are
# not issues). Snapshots written before the switch to gc bd export are a single
# `dolt sql -r json` object ({"rows":[...]}, or {} when empty); they are still
# read so the first run after the switch compares against the old baseline
# instead of tripping the spike check. Falls back to 0 on empty/missing/
# unparseable input; jq parse errors are forwarded to stderr so a corrupt
# archive surfaces in operator logs instead of being silently scored as zero.
count_jsonl_rows() {
    jq -s -r '
        if length == 0 then 0
        elif length == 1 and (.[0] | type) == "object" and ((.[0] | has("rows")) or .[0] == {}) then
            ((.[0].rows // []) | length)
        else
            map(select(type == "object" and ((._type // "issue") == "issue"))) | length
        end' || echo "0"
}

push_retry_delay_seconds() {
    # LC_ALL=C so printf emits a dot, not a locale decimal separator: `sleep`
    # rejects "3,97" with "invalid time interval" and the backoff below is then
    # silently skipped. Matches the LC_ALL=C awk already used in
    # truncate_push_stderr_for_state.
    LC_ALL=C awk -v seed="$RANDOM$$" -v min="$PUSH_RETRY_DELAY_MIN" -v span="$PUSH_RETRY_DELAY_SPAN" \
        'BEGIN{srand(seed); printf "%.2f", min + rand() * span}'
}

# select_archived_records filters a `gc bd export --all` stream down to what the
# archive keeps. `--all` is used because plain `gc bd export` also drops role
# beads and templates, which the archive has always carried. Always dropped:
# wisps-plane rows (ephemeral, or no-history wisps stamped "wisp_plane"),
# which never belonged to the durable issue archive. Memory records
# ("_type":"memory") are always kept. With scrub=true, issue records are also
# filtered by the archive's scrub rules: test pollution, system issue types
# (message, event, wisp, agent), gc:/order: system titles and sling
# auto-convoys. Every line must be a JSON object; anything else fails the
# scope rather than scoring as zero rows.
select_archived_records() {
    local scrub="$1"
    jq -c --arg scrub "$scrub" '
        if type != "object" then error("gc bd export line is not a JSON object") else . end
        | select(
            ((._type // "issue") == "memory") or (
                ((._type // "issue") == "issue")
                and ((.ephemeral // false) | not)
                and ((.wisp_plane // false) | not)
                and (
                    $scrub != "true" or (
                        ((.title // "") | test("^(Test Issue|test_)") | not) and
                        (
                            (
                                (.id // "") == "bd-1" or
                                (.id // "") == "bd-abc12" or
                                ((.id // "") | test("^(testdb_|beads_t)"))
                            ) | not
                        ) and
                        ((.issue_type // "") | test("^(message|event|wisp|agent)$") | not) and
                        ((.title // "") | test("^(gc:|order:)") | not) and
                        ((((.issue_type // "") == "convoy") and ((.title // "") | test("^sling-"))) | not)
                    )
                )
            )
        )
    '
}

normalize_pending_spike_alert_state() {
    jq -c '
        (.pending_spike_alerts //= {}) |
        if (.pending_spike_alert? | type) == "object" and ((.pending_spike_alert.database // "") != "") then
            .pending_spike_alerts[.pending_spike_alert.database] = (.pending_spike_alerts[.pending_spike_alert.database] // .pending_spike_alert)
        else
            .
        end |
        del(.pending_spike_alert) |
        if .pending_spike_alerts == {} then
            del(.pending_spike_alerts)
        else
            .
        end
    '
}

read_state_object() {
    local path="$1"

    jq -c '
        if type == "object" then
            .
        else
            error("state root must be a JSON object")
        end
    ' "$path" 2>/dev/null
}

read_state_json() {
    if [ -f "$STATE_FILE" ] && read_state_object "$STATE_FILE"; then
        return
    fi
    if [ -f "$STATE_FILE_BACKUP" ] && read_state_object "$STATE_FILE_BACKUP"; then
        if [ -f "$STATE_FILE" ]; then
            echo "jsonl-export: state file malformed; using last-known-good backup" >&2
        else
            echo "jsonl-export: state file missing; using last-known-good backup" >&2
        fi
        return
    fi
    if [ -f "$STATE_FILE" ]; then
        echo "jsonl-export: state file malformed; resetting to empty state" >&2
    fi
    echo '{}'
}

write_state_file_atomically() {
    local path="$1"
    local label="$2"
    local content="$3"
    local tmpfile

    if ! tmpfile=$(mktemp "${path}.tmp.XXXXXX"); then
        echo "jsonl-export: creating temporary $label failed" >&2
        return 1
    fi
    if ! printf '%s\n' "$content" > "$tmpfile"; then
        echo "jsonl-export: writing temporary $label failed" >&2
        rm -f "$tmpfile"
        return 1
    fi
    if ! mv -f "$tmpfile" "$path"; then
        echo "jsonl-export: replacing $label failed" >&2
        rm -f "$tmpfile"
        return 1
    fi
}

write_state_json() {
    if ! write_state_file_atomically "$STATE_FILE" "state file" "$1"; then
        return 1
    fi
    if ! write_state_file_atomically "$STATE_FILE_BACKUP" "state backup" "$1"; then
        echo "jsonl-export: state backup update failed; continuing with primary state only" >&2
    fi
}

set_consecutive_push_failures() {
    local count="$1"
    write_state_json "$(read_state_json | jq -c --argjson count "$count" '.consecutive_push_failures = $count')"
}

mark_push_failure_escalated() {
    write_state_json "$(read_state_json | jq -c '.push_failure_escalated = true')"
}

clear_push_failure_escalation() {
    write_state_json "$(read_state_json | jq -c 'del(.push_failure_escalated)')"
}

# Truncate push stderr before persisting it to state so the state file stays
# small regardless of how verbose git/network errors get. The head of the
# output is almost always the actionable message.
truncate_push_stderr_for_state() {
    local raw="$1"
    local max_bytes=512

    if [ -z "$raw" ]; then
        printf '%s' ""
        return
    fi
    LC_ALL=C awk -v max="$max_bytes" '
        BEGIN { total = 0 }
        {
            line = $0
            if (NR > 1) {
                line = "\n" line
            }
            len = length(line)
            if (total + len > max) {
                remaining = max - total
                if (remaining > 0) {
                    printf "%s", substr(line, 1, remaining)
                }
                printf "..."
                exit
            }
            printf "%s", line
            total += len
        }
    ' <<<"$raw"
}

# Record a successful push in state so `gc doctor` can surface a timestamp for
# the archive health check. Clears any stale stderr from previous failures and
# any prior escalation marker so the next failure-cycle escalates fresh.
record_archive_push_success() {
    local now
    now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    write_state_json "$(
        read_state_json \
            | jq -c \
                --arg now "$now" \
                '.consecutive_push_failures = 0
                 | del(.pending_archive_push)
                 | del(.push_failure_escalated)
                 | .last_push_at = $now
                 | del(.last_push_stderr)'
    )"
}

set_pending_archive_push() {
    write_state_json "$(read_state_json | jq -c '.pending_archive_push = true')"
}

clear_pending_archive_push() {
    write_state_json "$(read_state_json | jq -c 'del(.pending_archive_push)')"
}

has_pending_archive_push() {
    [ "$(read_state_json | jq -r '.pending_archive_push // false')" = "true" ]
}

# Scope export tracking. gc doctor's jsonl-archive check reads the state's
# scope_exports record to tell a scope that keeps failing to export, while
# runs continue, from one that exports with no changes:
#
#   "scope_exports": {
#     "last_run_at": "<UTC RFC3339>",
#     "scopes": {
#       "city":    {"last_export_at": "<UTC RFC3339>"},
#       "rig:new": {"tracked_since": "<UTC RFC3339>"}
#     }
#   }
#
# last_export_at is the run time of the scope's last export that reached the
# archive; tracked_since is when a scope that has never exported was first seen
# failing. The scope loop sorts each scope it visits into one of three lists
# (newline-separated labels):
#   SCOPE_EXPORTED  exported this run (unchanged data included)
#   SCOPE_FAILED    unreachable or export failed: keeps its entry, or starts
#                   tracking when it has none, and never gains a success
#   SCOPE_DROPPED   not a bd store, a bd store without SQL, or a database an
#                   earlier scope already exported: nothing of its own to track
# Planned scopes the loop never reached (a HALT stops it) keep their entries
# unchanged. When the rig list was read, entries for scopes no longer planned
# (removed or suspended rigs) are pruned; when it was not, they are kept.
SCOPE_RUN_AT=""
SCOPE_PLANNED=""
SCOPE_RIGS_ENUMERATED=0
SCOPE_EXPORTED=""
SCOPE_FAILED=""
SCOPE_DROPPED=""

# scope_list_add <list> <label> prints list with label appended. The
# separator leads, because command substitution strips trailing newlines.
scope_list_add() {
    printf '%s\n%s' "$1" "$2"
}

# record_scope_exports folds this run's scope results into scope_exports.
# Called only once the run's exports are in the archive (committed, or
# unchanged from HEAD), so a failed staging or commit records no export. Only
# an absent scope_exports key starts a new record: a present value that is not
# the expected shape, null and false included, is reported and left untouched
# rather than silently replaced. Returns 1, after saying why on stderr, when
# the state cannot be updated.
record_scope_exports() {
    local updated

    if ! updated=$(read_state_json | jq -c \
        --arg now "$SCOPE_RUN_AT" \
        --arg planned "$SCOPE_PLANNED" \
        --arg rigs_enumerated "$SCOPE_RIGS_ENUMERATED" \
        --arg exported "$SCOPE_EXPORTED" \
        --arg failed "$SCOPE_FAILED" \
        --arg dropped "$SCOPE_DROPPED" '
        def labels: split("\n") | map(select(length > 0));
        ($planned | labels) as $planned
        | (if has("scope_exports") then .scope_exports else {"scopes": {}} end) as $prev
        | if ($prev | type) != "object" or ($prev.scopes | type) != "object" then
            error("scope_exports must be an object whose scopes is an object")
          else . end
        | ($prev.scopes
            | if $rigs_enumerated == "1" then
                with_entries(select(.key as $k | any($planned[]; . == $k)))
              else . end
            | reduce ($dropped | labels)[] as $l (.; del(.[$l]))
            | reduce ($failed | labels)[] as $l (.; if has($l) then . else .[$l] = {"tracked_since": $now} end)
            | reduce ($exported | labels)[] as $l (.; .[$l] = {"last_export_at": $now})
          ) as $scopes
        | .scope_exports = ($prev + {"last_run_at": $now, "scopes": $scopes})
    '); then
        echo "jsonl-export: recording scope export results failed; scope_exports left unchanged" >&2
        return 1
    fi
    if ! write_state_json "$updated"; then
        echo "jsonl-export: writing scope export results failed" >&2
        return 1
    fi
}

refresh_archive_remote_branch() {
    git -c maintenance.auto=false -c gc.auto=0 fetch origin "$ARCHIVE_BRANCH" -q 2>/dev/null
}

archive_has_local_only_commits_from_tracking() {
    local merge_base

    if ! git rev-parse --verify "refs/remotes/origin/$ARCHIVE_BRANCH" >/dev/null 2>&1; then
        return 1
    fi
    merge_base=$(git merge-base "refs/remotes/origin/$ARCHIVE_BRANCH" HEAD 2>/dev/null) || return 1
    [ "$(git rev-list --count "$merge_base..HEAD" 2>/dev/null || echo "0")" -gt 0 ]
}

archive_has_local_only_commits() {
    if refresh_archive_remote_branch >/dev/null 2>&1; then
        archive_has_local_only_commits_from_tracking
        return
    fi
    if archive_has_local_only_commits_from_tracking; then
        echo "jsonl-export: fetch failed while checking deferred archive push; using existing origin/$ARCHIVE_BRANCH tracking ref" >&2
        return 0
    fi
    return 1
}

# Detect the archive's push mode from the live state of its remotes rather
# than from a cached state field. Operators opt into off-box backup by adding
# an `origin` remote; removing it reverts to local-only on the next run with
# no extra command. The result is memoized in ARCHIVE_MODE on first call so
# every push checkpoint within a single run agrees, even if the remote changes
# mid-run.
resolve_archive_mode() {
    if [ -n "$ARCHIVE_MODE" ]; then
        return
    fi
    if [ -d "$ARCHIVE_REPO/.git" ] \
        && git -C "$ARCHIVE_REPO" remote get-url origin >/dev/null 2>&1; then
        ARCHIVE_MODE="push"
    else
        ARCHIVE_MODE="local-only"
    fi
}

get_archive_mode() {
    resolve_archive_mode
    echo "$ARCHIVE_MODE"
}

should_attempt_push() {
    resolve_archive_mode
    [ "$ARCHIVE_MODE" = "push" ]
}

# Log the archive mode on transitions and re-log weekly so operators who
# missed the first line still see the current configuration. State fields
# last_logged_mode and last_logged_at drive the re-log interval.
log_archive_mode_if_needed() {
    local current_mode
    local state_json
    local last_logged_mode
    local last_logged_at
    local stale_push_failures
    local stale_push_escalation
    local now
    local now_ts
    local last_ts
    local should_log=0
    local message

    resolve_archive_mode
    current_mode="$ARCHIVE_MODE"
    state_json=$(read_state_json)
    last_logged_mode=$(printf '%s\n' "$state_json" | jq -r '.last_logged_mode // empty')
    last_logged_at=$(printf '%s\n' "$state_json" | jq -r '.last_logged_at // empty')
    stale_push_failures=$(printf '%s\n' "$state_json" | jq -r '.consecutive_push_failures // 0')
    stale_push_escalation=$(printf '%s\n' "$state_json" | jq -r '.push_failure_escalated // false')
    now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    now_ts=$(date -u +%s)

    if [ "$current_mode" != "$last_logged_mode" ]; then
        should_log=1
    elif [ -z "$last_logged_at" ]; then
        should_log=1
    else
        last_ts=$(jq -n -r --arg ts "$last_logged_at" '$ts | try fromdateiso8601 catch 0')
        if [ "$last_ts" = "0" ] || [ "$((now_ts - last_ts))" -gt "$MODE_RELOG_INTERVAL_SECONDS" ]; then
            should_log=1
        fi
    fi

    if [ "$should_log" -eq 0 ] && [ "$current_mode" = "local-only" ] && { [ "$stale_push_failures" != "0" ] || [ "$stale_push_escalation" = "true" ]; }; then
        write_state_json "$(printf '%s\n' "$state_json" | jq -c '.consecutive_push_failures = 0 | del(.push_failure_escalated)')"
        return 0
    fi

    if [ "$should_log" -eq 0 ]; then
        return 0
    fi

    if [ "$current_mode" = "push" ]; then
        message="jsonl-export: archive running in push mode (origin configured; will push commits to remote)"
    else
        message="jsonl-export: archive running in local-only mode (no origin remote; commits stay on this host — off-box backup disabled)"
    fi
    echo "$message" >&2

    # On entering local-only mode, clear consecutive_push_failures so a later
    # return to push mode starts from a clean counter. Without this, a
    # push→local-only→push round-trip (operator removes then re-adds origin)
    # would carry the old failure count forward and could trigger a premature
    # HIGH escalation on the very first failure after origin returns.
    # pending_archive_push is intentionally NOT cleared here — it correctly
    # tracks that local commits still need to be pushed once origin returns.
    # shellcheck disable=SC2016  # $mode/$at are jq variables, not bash
    local jq_filter='.last_logged_mode = $mode | .last_logged_at = $at'
    if [ "$current_mode" = "local-only" ]; then
        jq_filter="$jq_filter | .consecutive_push_failures = 0 | del(.push_failure_escalated)"
    fi

    write_state_json "$(
        printf '%s\n' "$state_json" \
            | jq -c --arg mode "$current_mode" --arg at "$now" "$jq_filter"
    )"
}

set_pending_spike_alert() {
    local db="$1"
    local prev_count="$2"
    local current_count="$3"
    local delta="$4"
    local threshold="$5"

    write_state_json "$(
        read_state_json \
            | normalize_pending_spike_alert_state \
            | jq -c \
            --arg db "$db" \
            --argjson prev_count "$prev_count" \
            --argjson current_count "$current_count" \
            --argjson delta "$delta" \
            --argjson threshold "$threshold" \
            '.pending_spike_alerts[$db] = {
                database: $db,
                prev_count: $prev_count,
                current_count: $current_count,
                delta: $delta,
                threshold: $threshold
            }'
    )"
}

clear_pending_spike_alert() {
    local db="${1:-}"

    if [ -z "$db" ]; then
        write_state_json "$(read_state_json | jq -c 'del(.pending_spike_alert, .pending_spike_alerts)')"
        return
    fi

    write_state_json "$(
        read_state_json \
            | normalize_pending_spike_alert_state \
            | jq -c --arg db "$db" '
                del(.pending_spike_alerts[$db]) |
                if (.pending_spike_alerts // {}) == {} then
                    del(.pending_spike_alerts)
                else
                    .
                end
            '
    )"
}

send_spike_alert() {
    local db="$1"
    local prev_count="$2"
    local current_count="$3"
    local delta="$4"
    local threshold="$5"

    "$ESCALATE_SCRIPT" \
        --subject "ESCALATION: JSONL spike detected [HIGH]" \
        --message "Database: $db, prev: $prev_count, current: $current_count, delta: ${delta}%, threshold: ${threshold}%" \
        2>/dev/null
}

retry_pending_spike_alert() {
    local state_json
    local updated_state_json
    local state_changed=0
    local alert_json
    local pending_alerts=()
    local db
    local prev_count
    local current_count
    local delta
    local threshold

    state_json=$(read_state_json | normalize_pending_spike_alert_state)
    updated_state_json="$state_json"
    while IFS= read -r alert_json; do
        [ -n "$alert_json" ] || continue
        pending_alerts+=("$alert_json")
    # A here-string, not process substitution: bash 3.2 (macOS) rejects <(...)
    # in POSIX mode (POSIXLY_CORRECT).
    done <<< "$(
        printf '%s\n' "$state_json" \
            | jq -c '.pending_spike_alerts // {} | to_entries | sort_by(.key) | .[].value'
    )"
    if [ "${#pending_alerts[@]}" -eq 0 ]; then
        return
    fi

    for alert_json in "${pending_alerts[@]}"; do
        db=$(printf '%s\n' "$alert_json" | jq -r '.database // empty')
        if [ -z "$db" ]; then
            continue
        fi
        prev_count=$(printf '%s\n' "$alert_json" | jq -r '.prev_count // 0')
        current_count=$(printf '%s\n' "$alert_json" | jq -r '.current_count // 0')
        delta=$(printf '%s\n' "$alert_json" | jq -r '.delta // 0')
        threshold=$(printf '%s\n' "$alert_json" | jq -r '.threshold // 0')

        if send_spike_alert "$db" "$prev_count" "$current_count" "$delta" "$threshold"; then
            updated_state_json=$(
                printf '%s\n' "$updated_state_json" \
                    | jq -c --arg db "$db" '
                        del(.pending_spike_alerts[$db]) |
                        if (.pending_spike_alerts // {}) == {} then
                            del(.pending_spike_alerts)
                        else
                            .
                        end
                    '
            )
            state_changed=1
            continue
        fi
        echo "jsonl-export: pending spike alert delivery failed for $db" >&2
    done

    if [ "$state_changed" -eq 1 ]; then
        write_state_json "$updated_state_json"
    fi
}

# Retain only the last ~20 lines of stderr so an extremely chatty failure
# doesn't drown the escalation body.
truncate_stderr_context() {
    local raw="$1"

    [ -z "$raw" ] && return 0
    printf '%s\n' "$raw" | tail -n 20
}

push_archive_main() {
    local consecutive
    local fetch_err
    local rebase_err
    local push_err
    local push_attempt
    local push_succeeded

    record_archive_push_failure() {
        local message="$1"
        local stderr_context="$2"
        local body
        local stderr_display
        local already_escalated
        local state_stderr=""

        echo "$message" >&2
        if [ -n "$stderr_context" ]; then
            state_stderr=$(truncate_push_stderr_for_state "$stderr_context")
        fi
        consecutive=$(read_state_json | jq -r '.consecutive_push_failures // 0' || echo "0")
        consecutive=$((consecutive + 1))
        write_state_json "$(
            read_state_json \
                | jq -c \
                    --argjson count "$consecutive" \
                    --arg stderr "$state_stderr" \
                    '.consecutive_push_failures = $count
                     | .pending_archive_push = true
                     | if $stderr == "" then del(.last_push_stderr) else .last_push_stderr = $stderr end'
        )"

        already_escalated=$(read_state_json | jq -r '.push_failure_escalated // false' || echo "false")
        if [ "$consecutive" -ge "$MAX_PUSH_FAILURES" ] && [ "$already_escalated" != "true" ]; then
            stderr_display=$(truncate_stderr_context "$stderr_context")
            if [ -z "$stderr_display" ]; then
                stderr_display="(no stderr captured)"
            fi
            body=$(cat <<ESCALATION
Order: jsonl-export
Archive: $ARCHIVE_REPO
Consecutive failures: $consecutive (threshold: $MAX_PUSH_FAILURES)

Last git push stderr:
$stderr_display

Remediation:
- Check remote: git -C $ARCHIVE_REPO remote -v
- Verify remote is reachable and credentials are valid
- Temporarily suppress: export GC_JSONL_MAX_PUSH_FAILURES=99
- See docs/getting-started/troubleshooting.md#jsonl-archive-push-failures
ESCALATION
)
            if "$ESCALATE_SCRIPT" \
                --subject "ESCALATION: JSONL push failed [HIGH]" \
                --message "$body" \
                2>/dev/null; then
                mark_push_failure_escalated
            fi
        fi

        return 1
    }

    # Branch on the actual git exit status, not on whether stderr is non-empty.
    # Successful git commands can emit benign stderr (e.g. "warning: redirecting
    # to https://...", credential-helper notes, protocol upgrade hints) which
    # would otherwise misclassify the run as a failure and falsely escalate.
    if ! fetch_err=$(git -c maintenance.auto=false -c gc.auto=0 fetch origin "$ARCHIVE_BRANCH" -q 2>&1 >/dev/null); then
        if git rev-parse --verify "refs/remotes/origin/$ARCHIVE_BRANCH" >/dev/null 2>&1; then
            record_archive_push_failure \
                "jsonl-export: fetching origin/$ARCHIVE_BRANCH failed" \
                "$fetch_err"
            return 1
        fi
        echo "jsonl-export: origin/$ARCHIVE_BRANCH missing; attempting initial push bootstrap" >&2
    fi

    if git rev-parse --verify "refs/remotes/origin/$ARCHIVE_BRANCH" >/dev/null 2>&1; then
        if ! git merge-base --is-ancestor "refs/remotes/origin/$ARCHIVE_BRANCH" HEAD >/dev/null 2>&1; then
            if ! rebase_err=$(git -c maintenance.auto=false -c gc.auto=0 rebase "refs/remotes/origin/$ARCHIVE_BRANCH" 2>&1 >/dev/null); then
                git rebase --abort >/dev/null 2>&1 || true
                record_archive_push_failure \
                    "jsonl-export: rebase onto origin/$ARCHIVE_BRANCH failed during archive push recovery" \
                    "$rebase_err"
                return 1
            fi
        fi
        if ! archive_has_local_only_commits_from_tracking; then
            record_archive_push_success
            return 0
        fi
    fi

    # Retry-with-backoff for transient push failures. Concurrent rigs pushing
    # to the same local bare archive can race on the ref-update lock or produce
    # non-fast-forward (a sibling rig commits between our fetch and our push).
    # Retry up to 3 times with jitter; re-fetch and rebase before each retry to
    # absorb any new commits. Delay bounds default to 1-5s and are overridden
    # in tests to keep failure-path coverage fast.
    push_succeeded=false
    for push_attempt in 1 2 3; do
        if push_err=$(git push origin "HEAD:refs/heads/$ARCHIVE_BRANCH" -q 2>&1 >/dev/null); then
            push_succeeded=true
            if [ "$push_attempt" -gt 1 ]; then
                echo "jsonl-export: push succeeded on retry attempt $push_attempt" >&2
            fi
            break
        fi

        if [ "$push_attempt" -lt 3 ]; then
            sleep "$(push_retry_delay_seconds)"

            # Refresh origin tracking before retry — a sibling rig may have
            # moved the ref while we slept.
            if fetch_err=$(git -c maintenance.auto=false -c gc.auto=0 fetch origin "$ARCHIVE_BRANCH" -q 2>&1 >/dev/null); then
                if git rev-parse --verify "refs/remotes/origin/$ARCHIVE_BRANCH" >/dev/null 2>&1 \
                    && ! git merge-base --is-ancestor "refs/remotes/origin/$ARCHIVE_BRANCH" HEAD >/dev/null 2>&1; then
                    if ! rebase_err=$(git -c maintenance.auto=false -c gc.auto=0 rebase "refs/remotes/origin/$ARCHIVE_BRANCH" 2>&1 >/dev/null); then
                        git rebase --abort >/dev/null 2>&1 || true
                        record_archive_push_failure \
                            "jsonl-export: rebase onto origin/$ARCHIVE_BRANCH failed during retry $push_attempt" \
                            "$rebase_err"
                        return 1
                    fi
                fi
            fi
            # If fetch failed, fall through and retry the push anyway —
            # origin may just be momentarily unavailable.
        fi
    done

    if [ "$push_succeeded" != "true" ]; then
        record_archive_push_failure \
            "jsonl-export: pushing archive $ARCHIVE_BRANCH failed after 3 attempts" \
            "$push_err"
        return 1
    fi

    record_archive_push_success
    return 0
}

commit_archive_snapshot() {
    local message="$1"
    local context="$2"

    if ! GIT_AUTHOR_NAME="Gas Town Daemon" \
        GIT_AUTHOR_EMAIL="daemon@gastown.local" \
        GIT_COMMITTER_NAME="Gas Town Daemon" \
        GIT_COMMITTER_EMAIL="daemon@gastown.local" \
        git -c maintenance.auto=false -c gc.auto=0 commit -q -m "$message"; then
        echo "jsonl-export: $context commit failed" >&2
        return 1
    fi
}

# Git 2.55 and newer start a detached maintenance run after a commit, and
# fetch and rebase run git's auto-maintenance too; the snapshot commit and the
# archive's fetches and rebases turn that off for each call (above), so the
# repack below is the only thing that packs the archive.
run_archive_repack() {
    local -a repack_command=(
        git -C "$ARCHIVE_REPO"
        -c "pack.windowMemory=$GC_WINDOW_MEMORY"
        -c pack.threads=1
        repack -d -l -q --geometric=2
    )

    if [ -n "$ARCHIVE_KEEP_PACK" ]; then
        repack_command+=("--keep-pack=$ARCHIVE_KEEP_PACK")
    fi
    # Pack at the lowest CPU and I/O priority the host allows. With -t, ionice
    # still runs git when it cannot set the I/O class; the probe leaves out an
    # ionice that cannot start a command here at all.
    if command -v nice >/dev/null 2>&1; then
        repack_command=(nice -n 19 "${repack_command[@]}")
    fi
    if command -v ionice >/dev/null 2>&1 && ionice -t -c 3 true >/dev/null 2>&1; then
        repack_command=(ionice -t -c 3 "${repack_command[@]}")
    fi
    "${repack_command[@]}"
}

# Pack to keep out of the repack ("pack-<id>.pack"), or empty to repack all.
ARCHIVE_KEEP_PACK=""

# Decides how much of the archive the repack may rewrite when it holds
# archive_kb KiB of objects. Fails when even a repack that leaves out the
# largest pack would leave less than GC_MIN_FREE_KB free; sets
# ARCHIVE_KEEP_PACK when only that repack fits. Warns and passes when df
# cannot report free space.
check_archive_gc_free_space() {
    local archive_kb="$1"
    local free_kb
    local largest_pack
    local largest_kb
    local rest_kb

    ARCHIVE_KEEP_PACK=""
    if [ "$GC_MIN_FREE_KB" -eq 0 ]; then
        return 0
    fi
    free_kb=$(df -Pk "$ARCHIVE_REPO" 2>/dev/null | awk 'NR == 2 { print $4 }') || free_kb=""
    case "$free_kb" in
        ''|*[!0-9]*)
            echo "jsonl-export: could not read free disk space for $ARCHIVE_REPO; packing without the free-space check" >&2
            return 0
            ;;
    esac
    if [ "$((free_kb - archive_kb))" -ge "$GC_MIN_FREE_KB" ]; then
        return 0
    fi
    # shellcheck disable=SC2012  # pack names are pack-<hex>.pack
    largest_pack=$(ls -S "$ARCHIVE_REPO"/.git/objects/pack/pack-*.pack 2>/dev/null | sed -n '1p') || largest_pack=""
    rest_kb="$archive_kb"
    if [ -n "$largest_pack" ]; then
        largest_kb=$(( $(wc -c < "$largest_pack" | tr -d ' ') / 1024 ))
        rest_kb=$((archive_kb - largest_kb))
        if [ "$((free_kb - rest_kb))" -ge "$GC_MIN_FREE_KB" ]; then
            ARCHIVE_KEEP_PACK=$(basename "$largest_pack")
            echo "jsonl-export: ${free_kb} KiB free is short of a full repack of the ${archive_kb} KiB archive; repacking without its largest pack, ${ARCHIVE_KEEP_PACK}" >&2
            return 0
        fi
    fi
    echo "jsonl-export: not packing the archive object database: ${free_kb} KiB free, and repacking the ${archive_kb} KiB archive (${rest_kb} KiB without its largest pack) would leave less than GC_JSONL_GC_MIN_FREE_KB=${GC_MIN_FREE_KB} KiB; free disk space or set GC_JSONL_GC_MIN_FREE_KB=0 to disable this check" >&2
    printf 'jsonl-export: the archive size counts loose objects at their full size, though they usually pack to a small fraction of it; to pack the archive once by hand, run: git -C %q -c pack.windowMemory=%s -c pack.threads=1 repack -d -l -q --geometric=2\n' "$ARCHIVE_REPO" "$GC_WINDOW_MEMORY" >&2
    return 1
}

# Sets ARCHIVE_LOOSE_OBJECTS, ARCHIVE_LOOSE_KB, ARCHIVE_PACKS and
# ARCHIVE_PACK_KB from git count-objects.
read_archive_object_stats() {
    local object_stats
    local key
    local value

    ARCHIVE_LOOSE_OBJECTS=""
    ARCHIVE_LOOSE_KB=""
    ARCHIVE_PACKS=""
    ARCHIVE_PACK_KB=""
    object_stats=$(git -C "$ARCHIVE_REPO" count-objects -v) || {
        echo "jsonl-export: reading archive object statistics failed" >&2
        return 1
    }
    while IFS=': ' read -r key value; do
        case "$key" in
            count) ARCHIVE_LOOSE_OBJECTS="$value" ;;
            size) ARCHIVE_LOOSE_KB="$value" ;;
            packs) ARCHIVE_PACKS="$value" ;;
            size-pack) ARCHIVE_PACK_KB="$value" ;;
        esac
    done <<< "$object_stats"

    case "$ARCHIVE_LOOSE_OBJECTS:$ARCHIVE_LOOSE_KB:$ARCHIVE_PACKS:$ARCHIVE_PACK_KB" in
        *[!0-9:]*)
            echo "jsonl-export: archive object statistics were malformed" >&2
            return 1
            ;;
        :*|*:|*::*)
            echo "jsonl-export: archive object statistics were incomplete" >&2
            return 1
            ;;
    esac
}

# Pack the archive once its loose objects reach either limit, and report what
# the pass did. Callers treat a non-zero return as a failed run; call it in a
# condition so the explicit returns below, not set -e, decide the outcome.
maintain_archive_repository() {
    local loose_objects
    local loose_kb
    local packs_before
    local mode=geometric
    local started
    local wall

    read_archive_object_stats || return 1
    if [ "$ARCHIVE_LOOSE_OBJECTS" -lt "$GC_LOOSE_OBJECT_LIMIT" ] \
        && [ "$ARCHIVE_LOOSE_KB" -lt "$GC_LOOSE_KB_LIMIT" ]; then
        return 0
    fi
    loose_objects="$ARCHIVE_LOOSE_OBJECTS"
    loose_kb="$ARCHIVE_LOOSE_KB"
    packs_before="$ARCHIVE_PACKS"

    check_archive_gc_free_space "$((ARCHIVE_PACK_KB + loose_kb))" || return 1
    if [ -n "$ARCHIVE_KEEP_PACK" ]; then
        mode=geometric-keep-largest
    fi
    echo "jsonl-export: packing archive object database (loose_objects=$loose_objects, loose_kb=$loose_kb)" >&2
    started=$SECONDS
    if ! run_archive_repack; then
        echo "jsonl-export: archive maintenance: mode=$mode wall=$((SECONDS - started))s loose_before=$loose_objects packs_before=$packs_before status=failed" >&2
        echo "jsonl-export: archive object database maintenance failed (repack --geometric needs git 2.32 or newer)" >&2
        return 1
    fi
    wall=$((SECONDS - started))
    read_archive_object_stats || return 1
    echo "jsonl-export: archive maintenance: mode=$mode wall=${wall}s loose_before=$loose_objects loose_after=$ARCHIVE_LOOSE_OBJECTS packs_before=$packs_before packs_after=$ARCHIVE_PACKS pack_kb_after=$ARCHIVE_PACK_KB" >&2
}

# Maintenance runs after the export and its push, so a failed pass never holds
# the snapshot back. Its failure still fails the run, with the summary the run
# would have reported.
maintain_archive_or_exit() {
    local summary="$1"

    if [ -d "$ARCHIVE_REPO/.git" ] && ! maintain_archive_repository; then
        echo "jsonl-export: $summary; archive maintenance failed" >&2
        exit 1
    fi
}

discard_failed_db_outputs() {
    local db="$1"

    # Put the scope's directory and flat mirror back exactly as HEAD has them
    # (or remove them when HEAD never had them). Nothing committed is lost.
    git -C "$ARCHIVE_REPO" reset -q -- "$db" "$db.jsonl" >/dev/null 2>&1 || true
    if git -C "$ARCHIVE_REPO" cat-file -e "HEAD:$db" 2>/dev/null; then
        git -C "$ARCHIVE_REPO" checkout -q HEAD -- "$db" >/dev/null 2>&1 || true
        git -C "$ARCHIVE_REPO" clean -q -fd -- "$db" >/dev/null 2>&1 || true
    else
        rm -rf "${ARCHIVE_REPO:?}/$db"
    fi
    if git -C "$ARCHIVE_REPO" cat-file -e "HEAD:$db.jsonl" 2>/dev/null; then
        git -C "$ARCHIVE_REPO" checkout -q HEAD -- "$db.jsonl" >/dev/null 2>&1 || true
    else
        rm -f "$ARCHIVE_REPO/$db.jsonl"
    fi
}

discard_staged_archive_outputs() {
    local path

    if [ "${#STAGE_PATHS[@]}" -eq 0 ]; then
        return
    fi

    git reset -q -- "${STAGE_PATHS[@]}" >/dev/null 2>&1 || true
    for path in "${STAGE_PATHS[@]}"; do
        if git cat-file -e "HEAD:$path" 2>/dev/null; then
            git restore --source=HEAD --staged --worktree -- "$path" >/dev/null 2>&1 || true
            git clean -fd -- "$path" >/dev/null 2>&1 || true
            continue
        fi
        rm -rf "$path"
    done
}

# EXPORT_RUN_DIR is this run's scratch directory, a depth-1 child of the
# archive: every export temp lives inside it, so a run that is killed leaves
# one directory the next run sweeps, never a file inside a scope that a
# snapshot could commit. It stays empty until mktemp succeeds.
EXPORT_RUN_DIR=""
EXPORT_RUN_DIR_PREFIX=".jsonl-export.tmp."
# A run directory younger than this is left alone: its owner may still be
# running.
STALE_RUN_DIR_MINUTES=60

# remove_export_run_dir removes this run's scratch directory, once. Best
# effort: a failure prints one line naming the directory and never changes the
# exit status, and the pointer is cleared first so nothing retries.
remove_export_run_dir() {
    local dir="$EXPORT_RUN_DIR"

    [ -n "$dir" ] || return 0
    EXPORT_RUN_DIR=""
    if ! rm -rf "$dir"; then
        echo "jsonl-export: could not remove the temporary directory $dir" >&2
    fi
    return 0
}

# on_script_exit runs on every exit, including the TERM, INT and HUP traps
# below. The outcome record is written exactly once, here.
on_script_exit() {
    local rc=$?

    remove_export_run_dir
    order_outcome_write
    exit "$rc"
}

# sweep_stale_run_dirs removes run directories an earlier run left behind. A
# directory is removed whole or kept whole: if the index holds any path under
# it, or the index cannot be read, the directory stays and one line names it.
sweep_stale_run_dirs() {
    local list="$EXPORT_RUN_DIR/stale-dirs.list"
    local entry name tracked

    # Through a file, not process substitution: bash 3.2 (macOS) rejects
    # <(...) in POSIX mode. -H follows a symlinked archive root, but not
    # symlinks inside it.
    if ! find -H "$ARCHIVE_REPO" -mindepth 1 -maxdepth 1 -type d -name "${EXPORT_RUN_DIR_PREFIX}*" -mmin "+$STALE_RUN_DIR_MINUTES" -print0 >"$list" 2>/dev/null; then
        echo "jsonl-export: skipping the stale temporary directory sweep: the archive could not be listed" >&2
        return 0
    fi
    while IFS= read -r -d '' entry; do
        name="${entry##*/}"
        [ "$entry" != "$EXPORT_RUN_DIR" ] || continue
        if ! tracked=$(git -C "$ARCHIVE_REPO" ls-files -z -- ":(literal)$name" | tr '\0' '\n'); then
            echo "jsonl-export: keeping stale temporary directory $entry: its paths could not be checked against the index" >&2
            continue
        fi
        if [ -n "$tracked" ]; then
            echo "jsonl-export: keeping stale temporary directory $entry: it holds tracked paths" >&2
            continue
        fi
        if ! rm -rf "$entry"; then
            echo "jsonl-export: could not remove the stale temporary directory $entry" >&2
        fi
    done <"$list"
}

# sweep_legacy_scope_temps removes the untracked temp files that runs before
# the run directory left inside scope directories. Only untracked regular
# files at depth 2 are removed (ignored ones included, hence no
# --exclude-standard); tracked files, symlinks and everything else stay.
sweep_legacy_scope_temps() {
    local list="$EXPORT_RUN_DIR/legacy-temps.list"
    local path

    if ! git -C "$ARCHIVE_REPO" ls-files -z --others -- \
        ':(glob)*/export.jsonl.tmp.*' ':(glob)*/issues.jsonl.tmp.*' ':(glob)*/.~export.jsonl.tmp.*' \
        >"$list"; then
        echo "jsonl-export: skipping the legacy temp sweep: the archive's untracked files could not be listed" >&2
        return 0
    fi
    while IFS= read -r -d '' path; do
        # The globs also match inside run directories; those belong to the run
        # (live) or to sweep_stale_run_dirs (stale), never to this sweep.
        case "$path" in "$EXPORT_RUN_DIR_PREFIX"*) continue ;; esac
        if [ -f "$ARCHIVE_REPO/$path" ] && [ ! -L "$ARCHIVE_REPO/$path" ]; then
            rm -f "$ARCHIVE_REPO/$path" || echo "jsonl-export: could not remove the legacy temp file $path" >&2
        fi
    done <"$list"
}

# State file for tracking consecutive push failures.
STATE_FILE="$PACK_STATE_DIR/jsonl-export-state.json"
LEGACY_PACK_STATE_FILE="$LEGACY_PACK_STATE_DIR/jsonl-export-state.json"

if [ -z "${GC_JSONL_ARCHIVE_REPO:-}" ] && [ ! -d "$ARCHIVE_REPO/.git" ]; then
    if [ -d "$LEGACY_PACK_ARCHIVE_REPO/.git" ]; then
        ARCHIVE_REPO="$LEGACY_PACK_ARCHIVE_REPO"
    elif [ -d "$LEGACY_ARCHIVE_REPO/.git" ]; then
        ARCHIVE_REPO="$LEGACY_ARCHIVE_REPO"
    fi
fi
# Later steps cd into the archive and still address it by this path.
case "$ARCHIVE_REPO" in
    /*) ;;
    *) ARCHIVE_REPO="$PWD/$ARCHIVE_REPO" ;;
esac
if [ ! -e "$STATE_FILE" ] && [ -e "$LEGACY_PACK_STATE_FILE" ]; then
    STATE_FILE="$LEGACY_PACK_STATE_FILE"
elif [ ! -e "$STATE_FILE" ] && [ -e "$LEGACY_STATE_FILE" ]; then
    STATE_FILE="$LEGACY_STATE_FILE"
fi
STATE_FILE_BACKUP="${STATE_FILE}.bak"
mkdir -p "$(dirname "$STATE_FILE")"

log_archive_mode_if_needed
retry_pending_spike_alert

# The first export in the bd format moves a scope's snapshot files from the
# old `dolt sql -r json` layout ({"rows":[...]} issues.jsonl, the flat
# <db>.jsonl mirror and the per-table comments/config/dependencies/labels/
# metadata files) into <db>/legacy/ with `git mv`. History is kept and nothing
# is deleted; normal archive retention ages the legacy copies out.
LEGACY_TABLE_FILES="issues comments config dependencies labels metadata"

archived_file_is_legacy_format() {
    local path="$1"
    local head

    git -C "$ARCHIVE_REPO" cat-file -e "HEAD:$path" 2>/dev/null || return 1
    head=$(git -C "$ARCHIVE_REPO" show "HEAD:$path" 2>/dev/null | { head -c 16; cat >/dev/null; } | tr -d '[:space:]')
    case "$head" in
        '{"rows"'* | '{}') return 0 ;;
    esac
    return 1
}

move_legacy_snapshot_files() {
    local db="$1"
    local table
    local moved=0

    if ! archived_file_is_legacy_format "$db/issues.jsonl"; then
        return 0
    fi
    mkdir -p "$ARCHIVE_REPO/$db/legacy"
    for table in $LEGACY_TABLE_FILES; do
        if git -C "$ARCHIVE_REPO" cat-file -e "HEAD:$db/$table.jsonl" 2>/dev/null; then
            git -C "$ARCHIVE_REPO" mv -f "$db/$table.jsonl" "$db/legacy/$table.jsonl" || return 1
            moved=1
        fi
    done
    if archived_file_is_legacy_format "$db.jsonl"; then
        git -C "$ARCHIVE_REPO" mv -f "$db.jsonl" "$db/legacy/$db.jsonl" || return 1
        moved=1
    fi
    if [ "$moved" -eq 1 ]; then
        echo "jsonl-export: moved the pre-bd-export snapshot of $db to $db/legacy/" >&2
    fi
}

# Ensure archive repo exists. A first run initializes the repo beside its
# final path and renames it into place, so the archive path never exists
# without its .git: gc doctor's jsonl-archive check reports such a path as a
# malformed archive, and a doctor run during a first export would fail on it.
# A path that already exists without .git is initialized in place, as before.
if [ ! -d "$ARCHIVE_REPO/.git" ]; then
    if [ -e "$ARCHIVE_REPO" ]; then
        git -C "$ARCHIVE_REPO" init -q 2>/dev/null || true
    else
        archive_parent=$(dirname "$ARCHIVE_REPO")
        mkdir -p "$archive_parent"
        archive_init=$(mktemp -d "$archive_parent/.jsonl-archive-init.XXXXXX") || archive_init=""
        # Something may create the archive path between the check and the
        # mv; POSIX mv then moves the staging repo inside it (macOS mv has no
        # -T to refuse). Such a nested staging repo is removed, and the run
        # falls back to the in-place init.
        if [ -n "$archive_init" ] && git -C "$archive_init" init -q 2>/dev/null \
            && [ ! -e "$ARCHIVE_REPO" ] && mv "$archive_init" "$ARCHIVE_REPO" \
            && [ ! -e "$ARCHIVE_REPO/$(basename "$archive_init")" ]; then
            :
        else
            [ -n "$archive_init" ] && rm -rf "${ARCHIVE_REPO:?}/$(basename "$archive_init")"
            [ -n "$archive_init" ] && rm -rf "$archive_init"
            mkdir -p "$ARCHIVE_REPO"
            git -C "$ARCHIVE_REPO" init -q 2>/dev/null || true
        fi
    fi
fi
# Existing archives retain their current branch. New repositories use Git's
# configured default. An explicit override selects the remote destination
# without requiring the local branch to be renamed.
ARCHIVE_BRANCH="${GC_JSONL_ARCHIVE_BRANCH:-$(git -C "$ARCHIVE_REPO" symbolic-ref --quiet --short HEAD 2>/dev/null || printf '%s\n' main)}"

TOTAL_EXPORTED=0
TOTAL_DBS=0
FAILED_DBS=""
FAILED_DB_COUNT=0
# A scope bd serves without SQL (embedded mode) cannot be named for the
# archive, so it is not exported. That is not a failure, but the scope counts
# toward TOTAL_DBS and every summary and snapshot commit names it, so a run
# never claims coverage the archive does not have.
NOT_ARCHIVED_SCOPES=""
NOT_ARCHIVED_COUNT=0
HALTED=0
STAGE_PATHS=()
HALT_DB=""
HALT_PREV_COUNT=0
HALT_CURRENT_COUNT=0
HALT_DELTA=0
SCOPE_SCRUB_WHERE=""
if [ "$SCRUB" = "true" ]; then
    SCOPE_SCRUB_WHERE="WHERE issue_type NOT IN ('message', 'event', 'wisp', 'agent') AND title NOT LIKE 'gc:%' AND title NOT LIKE 'order:%' AND NOT (issue_type = 'convoy' AND title LIKE 'sling-%')"
fi

record_failed_db() {
    FAILED_DB_COUNT=$((FAILED_DB_COUNT + 1))
    FAILED_DBS="${FAILED_DBS}$1
"
}

record_not_archived_scope() {
    NOT_ARCHIVED_COUNT=$((NOT_ARCHIVED_COUNT + 1))
    NOT_ARCHIVED_SCOPES="${NOT_ARCHIVED_SCOPES:+$NOT_ARCHIVED_SCOPES }$1"
}

# coverage_gaps prints the suffix that summaries and snapshot commits end
# with: the counted scopes the archive does not hold, those bd serves without
# SQL and then those that failed. It prints nothing when every counted scope
# was exported.
coverage_gaps() {
    if [ -n "$NOT_ARCHIVED_SCOPES" ]; then
        printf ', not archived (bd embedded mode): %s' "$NOT_ARCHIVED_SCOPES"
    fi
    if [ -n "$FAILED_DBS" ]; then
        printf ', failed: %s' "$(printf '%s' "$FAILED_DBS" | tr '\n' ' ')"
    fi
}

# read_source_issue_count counts the scope's durable issues with the same
# scrub rules, straight from the store, so a drop spike in the export can be
# checked against the source of truth.
read_source_issue_count() {
    local db="$1"
    local output
    local count

    if ! output=$(scope_sql_read csv "SELECT COUNT(*) AS row_count FROM \`$db\`.issues $SCOPE_SCRUB_WHERE" 2>/dev/null); then
        return 1
    fi
    count=$(printf '%s\n' "$output" | tail -n 1 | tr -d '\r')
    case "$count" in
        ''|*[!0-9]*)
            return 1
            ;;
    esac
    printf '%s\n' "$count"
}

should_halt_for_jsonl_spike() {
    local db="$1"
    local prev_count="$2"
    local current_count="$3"
    local threshold="$4"
    local source_count
    local source_drop

    # Growth spikes are still suspicious. Only drop spikes can be suppressed by
    # checking the store behind the passive JSONL export.
    if [ "$current_count" -ge "$prev_count" ]; then
        return 0
    fi

    if ! source_count=$(read_source_issue_count "$db"); then
        echo "jsonl-export: source-of-truth count unavailable for $db; preserving JSONL spike halt" >&2
        return 0
    fi

    if [ "$source_count" -ge "$prev_count" ]; then
        echo "jsonl-export: suppressing JSONL drop spike for $db; source count $source_count >= previous $prev_count" >&2
        return 1
    fi

    source_drop=$(( (prev_count - source_count) * 100 / prev_count ))
    if [ "$source_drop" -le "$threshold" ]; then
        echo "jsonl-export: suppressing JSONL drop spike for $db; source drop ${source_drop}% <= ${threshold}%" >&2
        return 1
    fi

    return 0
}

# export_scope exports the current scope into <archive>/<db>/issues.jsonl
# (plus the flat <db>.jsonl mirror). Returns 1 when the scope failed; its
# outputs are then restored to HEAD.
export_scope() {
    local DB="$SCOPE_DB"
    local db_dir="$ARCHIVE_REPO/$DB"
    local raw_tmp
    local out
    local filtered_tmp

    if ! move_legacy_snapshot_files "$DB"; then
        echo "jsonl-export: moving the legacy snapshot of $DB to $DB/legacy/ failed" >&2
        discard_failed_db_outputs "$DB"
        return 1
    fi
    mkdir -p "$db_dir"

    # Step 1: gc bd export of the whole scope (read-only; one consistent snapshot).
    raw_tmp=$(mktemp "$EXPORT_RUN_DIR/export.jsonl.tmp.XXXXXX")
    if ! out=$(scope_bd export --all -o "$raw_tmp" 2>&1); then
        echo "jsonl-export: gc bd export failed for $SCOPE_LABEL ($DB): $out" >&2
        discard_failed_db_outputs "$DB"
        return 1
    fi

    # Step 2: keep the archived records (see select_archived_records). A
    # malformed export fails the scope so it cannot become the new baseline.
    filtered_tmp=$(mktemp "$EXPORT_RUN_DIR/issues.jsonl.tmp.XXXXXX")
    if ! select_archived_records "$SCRUB" <"$raw_tmp" >"$filtered_tmp"; then
        echo "jsonl-export: gc bd export for $SCOPE_LABEL ($DB) is not valid JSONL" >&2
        discard_failed_db_outputs "$DB"
        return 1
    fi
    # The run directory goes away with the run; empty the raw export now so
    # a run over many scopes does not hold every one on disk.
    : >"$raw_tmp" || true
    mv -f "$filtered_tmp" "$db_dir/issues.jsonl"

    # The flat <db>.jsonl mirrors the per-db snapshot for readers of the
    # older flat layout.
    if ! cp -f "$db_dir/issues.jsonl" "$ARCHIVE_REPO/$DB.jsonl" 2>/dev/null; then
        discard_failed_db_outputs "$DB"
        return 1
    fi
    return 0
}

# Every scope is visited through bd: the city first, then each rig.
SCOPE_RUN_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
SCOPE_SPECS="city"
SCOPE_PLANNED=$(scope_list_add "" "city")
if RIG_NAMES=$(core_rig_names); then
    SCOPE_RIGS_ENUMERATED=1
    while IFS= read -r rig_name; do
        [ -n "$rig_name" ] || continue
        SCOPE_SPECS="$SCOPE_SPECS
rig $rig_name"
        SCOPE_PLANNED=$(scope_list_add "$SCOPE_PLANNED" "rig:$rig_name")
    done <<< "$RIG_NAMES"
else
    echo "jsonl-export: gc rig list failed; exporting the city scope only" >&2
    order_outcome_scope_skipped "rigs" "rig list unavailable"
fi
trap on_script_exit EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
trap 'exit 129' HUP

if ! EXPORT_RUN_DIR=$(mktemp -d "$ARCHIVE_REPO/${EXPORT_RUN_DIR_PREFIX}XXXXXX"); then
    EXPORT_RUN_DIR=""
    echo "jsonl-export: could not create a temporary directory under $ARCHIVE_REPO" >&2
    exit 1
fi
sweep_stale_run_dirs
sweep_legacy_scope_temps

VISITED_DBS=""
while IFS= read -r SCOPE_SPEC; do
    [ -n "$SCOPE_SPEC" ] || continue
    # shellcheck disable=SC2086 # "city" or "rig <name>"
    scope_select $SCOPE_SPEC
    if ! scope_resolve_db; then
        if [ "$SCOPE_NOT_BD" -eq 1 ]; then
            echo "jsonl-export: $SCOPE_LABEL is not a bd bead store; nothing to export there"
            order_outcome_scope_skipped "$SCOPE_LABEL" "not a bd bead store"
            SCOPE_DROPPED=$(scope_list_add "$SCOPE_DROPPED" "$SCOPE_LABEL")
            continue
        fi
        if [ "$SCOPE_SQL_UNSUPPORTED" -eq 1 ]; then
            echo "jsonl-export: $SCOPE_LABEL is a bd store that serves no SQL (embedded mode); its database cannot be named for the archive, so it is not archived"
            TOTAL_DBS=$((TOTAL_DBS + 1))
            record_not_archived_scope "$SCOPE_LABEL"
            order_outcome_scope_skipped "$SCOPE_LABEL" "bead store serves no SQL (bd embedded mode)"
            SCOPE_DROPPED=$(scope_list_add "$SCOPE_DROPPED" "$SCOPE_LABEL")
            continue
        fi
        echo "jsonl-export: $SCOPE_LABEL unreachable through gc bd: $SCOPE_LAST_ERROR" >&2
        TOTAL_DBS=$((TOTAL_DBS + 1))
        record_failed_db "$SCOPE_LABEL"
        order_outcome_scope_skipped "$SCOPE_LABEL" "bead store unreachable"
        SCOPE_FAILED=$(scope_list_add "$SCOPE_FAILED" "$SCOPE_LABEL")
        continue
    fi
    case "
$VISITED_DBS
" in
        *"
$SCOPE_DB
"*)
            # The first scope on this database owns its result.
            SCOPE_DROPPED=$(scope_list_add "$SCOPE_DROPPED" "$SCOPE_LABEL")
            continue
            ;;
    esac
    VISITED_DBS="${VISITED_DBS}${SCOPE_DB}
"
    DB="$SCOPE_DB"
    TOTAL_DBS=$((TOTAL_DBS + 1))

    if ! export_scope; then
        record_failed_db "$DB"
        order_outcome_scope_skipped "$SCOPE_LABEL" "export failed"
        SCOPE_FAILED=$(scope_list_add "$SCOPE_FAILED" "$SCOPE_LABEL")
        continue
    fi

    # Count records from the final persisted payload (post-scrub) so commit
    # messages and maintenance summaries reflect what was actually archived.
    CURRENT_COUNT=$(count_jsonl_rows < "$ARCHIVE_REPO/$DB/issues.jsonl")
    TOTAL_EXPORTED=$((TOTAL_EXPORTED + CURRENT_COUNT))

    STAGE_PATHS+=("$DB" "$DB.jsonl")
    SCOPE_EXPORTED=$(scope_list_add "$SCOPE_EXPORTED" "$SCOPE_LABEL")

    # Step 3: Spike detection — compare record counts against previous commit.
    PREV_COUNT=0
    if git -C "$ARCHIVE_REPO" cat-file -e "HEAD:$DB/issues.jsonl" 2>/dev/null; then
        PREV_COUNT=$(git -C "$ARCHIVE_REPO" show "HEAD:$DB/issues.jsonl" 2>/dev/null | count_jsonl_rows || echo "0")
    fi

    # Skip the percentage check on the first run (no prior commit) and when
    # the previous count is below the absolute floor — a 1→2 swing is 100% but
    # meaningless on a tiny database. The PREV_COUNT > 0 guard also avoids the
    # division by zero when the floor is set to 0 to disable the small-N skip.
    if [ "$PREV_COUNT" -gt 0 ] && [ "$PREV_COUNT" -ge "$MIN_PREV_FOR_SPIKE_CHECK" ]; then
        FILTERED_COUNT="$CURRENT_COUNT"
        DELTA=$(( (FILTERED_COUNT - PREV_COUNT) * 100 / PREV_COUNT ))
        if [ "$DELTA" -lt 0 ]; then
            DELTA=$(( -DELTA ))
        fi
        if [ "$DELTA" -gt "$SPIKE_THRESHOLD" ] && should_halt_for_jsonl_spike "$DB" "$PREV_COUNT" "$FILTERED_COUNT" "$SPIKE_THRESHOLD"; then
            HALTED=1
            HALT_DB="$DB"
            HALT_PREV_COUNT="$PREV_COUNT"
            HALT_CURRENT_COUNT="$FILTERED_COUNT"
            HALT_DELTA="$DELTA"
            echo "jsonl-export: HALTED — spike in $DB (${DELTA}% > ${SPIKE_THRESHOLD}%)"
            break
        fi
    fi
done <<EOF
$SCOPE_SPECS
EOF

# Every temp is done with: leave nothing in the archive for the commit and the
# maintenance that follow (a run killed there must not strand the directory).
remove_export_run_dir

EXPORTED_DBS=$((TOTAL_DBS - FAILED_DB_COUNT - NOT_ARCHIVED_COUNT))
if [ "$TOTAL_DBS" -eq 0 ]; then
    order_outcome_set skipped "no bd bead store to export"
elif [ "$EXPORTED_DBS" -eq 0 ]; then
    order_outcome_set skipped "no bead scope could be exported"
fi

cd "$ARCHIVE_REPO"
if [ "${#STAGE_PATHS[@]}" -gt 0 ]; then
    if ! git add -A -- "${STAGE_PATHS[@]}"; then
        discard_staged_archive_outputs
        echo "jsonl-export: staging archive outputs failed" >&2
        exit 1
    fi
fi

# On HALT we still commit the new export so PREV_COUNT advances on the next
# run — otherwise the same spike re-fires every cooldown and floods the inbox
# (#1547 root cause #3). Push is skipped, so the spike snapshot stays local
# until a later run pushes the archive forward.
if [ "$HALTED" -eq 1 ]; then
    if ! git diff --cached --quiet 2>/dev/null; then
        commit_archive_snapshot \
            "[HALT] backup $(date -u +%Y-%m-%dT%H:%M:%SZ): exported=$EXPORTED_DBS/$TOTAL_DBS records=$TOTAL_EXPORTED (spike detected; push skipped)$(coverage_gaps)" \
            "HALT baseline" || {
            discard_staged_archive_outputs
            exit 1
        }
        set_pending_archive_push
    fi
    # The HALT baseline holds every scope exported before the spike. A
    # recording failure is reported on stderr and leaves the record stale for
    # gc doctor to see; it does not hold back the alert or maintenance.
    record_scope_exports || true
    set_pending_spike_alert "$HALT_DB" "$HALT_PREV_COUNT" "$HALT_CURRENT_COUNT" "$HALT_DELTA" "$SPIKE_THRESHOLD"
    if send_spike_alert "$HALT_DB" "$HALT_PREV_COUNT" "$HALT_CURRENT_COUNT" "$HALT_DELTA" "$SPIKE_THRESHOLD"; then
        clear_pending_spike_alert "$HALT_DB"
    else
        echo "jsonl-export: spike alert delivery failed; will retry from state" >&2
    fi
    # Pack only after the alert is sent or saved for retry: the commit above
    # already advanced the baseline, so this spike is never detected again.
    SUMMARY="jsonl — HALTED on spike detection$(coverage_gaps)"
    maintain_archive_or_exit "$SUMMARY"
    maintenance_done "$SUMMARY"
    exit 0
fi

if git diff --cached --quiet 2>/dev/null; then
    # Nothing staged: every exported scope matches the archive's HEAD.
    record_scope_exports || true
    if has_pending_archive_push || archive_has_local_only_commits; then
        if should_attempt_push; then
            PUSH_STATUS="ok"
            if ! push_archive_main; then
                PUSH_STATUS="failed"
            fi
        else
            PUSH_STATUS="skipped (local-only)"
        fi
        if [ -n "$FAILED_DBS$NOT_ARCHIVED_SCOPES" ]; then
            SUMMARY="jsonl — exported $EXPORTED_DBS/$TOTAL_DBS, records: $TOTAL_EXPORTED, push: $PUSH_STATUS$(coverage_gaps)"
        else
            SUMMARY="jsonl — no changes, push: $PUSH_STATUS"
        fi
        maintain_archive_or_exit "$SUMMARY"
        maintenance_done "$SUMMARY"
        echo "jsonl-export: $SUMMARY"
        exit 0
    fi
    if [ -n "$FAILED_DBS$NOT_ARCHIVED_SCOPES" ]; then
        SUMMARY="jsonl — exported $EXPORTED_DBS/$TOTAL_DBS, records: $TOTAL_EXPORTED, push: skipped$(coverage_gaps)"
        maintain_archive_or_exit "$SUMMARY"
        maintenance_done "$SUMMARY"
        echo "jsonl-export: $SUMMARY"
        exit 0
    fi
    # No changes.
    SUMMARY="jsonl — no changes"
    maintain_archive_or_exit "$SUMMARY"
    maintenance_done "$SUMMARY"
    exit 0
fi

commit_archive_snapshot \
    "backup $(date -u +%Y-%m-%dT%H:%M:%SZ): exported=$EXPORTED_DBS/$TOTAL_DBS records=$TOTAL_EXPORTED$(coverage_gaps)" \
    "archive snapshot" || {
    discard_staged_archive_outputs
    exit 1
}
set_pending_archive_push
# Before the push: a push or maintenance failure does not unarchive the
# committed snapshot.
record_scope_exports || true

if should_attempt_push; then
    PUSH_STATUS="ok"
    if ! push_archive_main; then
        PUSH_STATUS="failed"
    fi
else
    PUSH_STATUS="skipped (local-only)"
fi

SUMMARY="jsonl — exported $EXPORTED_DBS/$TOTAL_DBS, records: $TOTAL_EXPORTED, push: $PUSH_STATUS$(coverage_gaps)"

# After the push, so a packing failure never holds back the new snapshot.
maintain_archive_or_exit "$SUMMARY"
maintenance_done "$SUMMARY"
echo "jsonl-export: $SUMMARY"
