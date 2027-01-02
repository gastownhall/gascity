#!/usr/bin/env bash
# nudge-on-route — wake the target session the moment a bead is routed to it.
#
# `gc sling` does not nudge warm-idle workers (issue #1129, closed by
# design: cities that reuse warm workers were told to "introduce orders
# that trigger on new beads being created and manually nudge the workers
# in the warm set"). Without that nudge, a bead whose metadata.gc.routed_to
# is newly set or changed sits unclaimed against any worker that is not
# currently in an active turn cycle.
#
# This order is exactly that workaround, shipped. It subscribes to
# bead.updated events; whenever a bead carries a gc.routed_to target it
# nudges one active member of that target, one that holds no work when there
# is one, or the target itself when no members can be resolved (see
# nudge_routed_target).
# Idempotent: a given (bead, routed_to) pair is handled at most once.
# Dedup state lives in
# $GC_PACK_STATE_DIR/nudge-on-route-state.json, so it is both city- and
# pack-scoped — multi-city installs never cross-pollinate.
#
# Two event sources, one window. Routing is often stamped in the CREATE
# payload (`gc order run`, formula pours, poured step beads), so the only
# lifecycle event such a bead ever emits before it is claimed is
# bead.created (#4382); bead.updated alone misses every one of them. And
# the controller fires this order on its own dispatch cadence — under
# max_dispatches_per_tick that can be many minutes apart — while a fixed
# wall-clock lookback only sees the last couple of minutes, so events
# between two runs were dropped. Each run therefore processes every
# bead.created/bead.updated event with seq > the high-water seq recorded by
# the previous run (bounded by WINDOW), and records the new high-water mark.
#
# Runs as an exec order (no LLM, no agent, no wisp).
set -euo pipefail

__SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
. "$__SCRIPT_DIR/_bd_trace.sh" "nudge-on-route"

# jq is a hard dependency: without it the event stream cannot be decoded
# and every nudge would be silently skipped. Fail loud at startup.
if ! command -v jq >/dev/null 2>&1; then
    echo "nudge-on-route: jq is required but not found in PATH" >&2
    exit 1
fi

# A native Windows jq ends its lines with a carriage return, which would become
# part of every bead id, target and member name read below. pipefail keeps jq's
# own exit status.
jq() {
    command jq "$@" | tr -d '\r'
}

CITY="${GC_CITY:-.}"
# Upper bound on how far back one run reads. The real cut is the persisted
# high-water seq; this only bounds the read (and is the lookback on the very
# first run, when no seq has been recorded yet).
WINDOW="${GC_NUDGE_ON_ROUTE_WINDOW:-${GC_NUDGE_ON_ROUTE_LOOKBACK:-1h}}"
# Dedup entries older than this are pruned so the state file stays bounded.
# Must comfortably exceed WINDOW so an active routing — which keeps
# re-emitting bead.updated as the reconciler refreshes it — is never
# pruned and re-nudged. Accepts a simple Ns / Nm / Nh duration.
RETENTION="${GC_NUDGE_ON_ROUTE_RETENTION:-2h}"
NUDGE_MESSAGE="${GC_NUDGE_ON_ROUTE_MESSAGE:-check for assigned work}"

PACK_STATE_DIR="${GC_PACK_STATE_DIR:-${GC_CITY_RUNTIME_DIR:-$CITY/.gc/runtime}/packs/core}"
STATE_FILE="$PACK_STATE_DIR/nudge-on-route-state.json"
# Highest event seq processed by the previous run (a bare integer).
SEQ_FILE="$PACK_STATE_DIR/nudge-on-route-seq"
mkdir -p "$PACK_STATE_DIR"

# Convert a simple Go-style duration (Ns/Nm/Nh) to whole seconds.
duration_to_seconds() {
    case "$1" in
        *h) echo $(( ${1%h} * 3600 )) ;;
        *m) echo $(( ${1%m} * 60 )) ;;
        *s) echo "${1%s}" ;;
        *)  echo "$1" ;;
    esac
}

# Resolve active pool members once per target per run, ordered by last activity
# (unknown last activity last) and name. Members that hold an in-progress bead
# are left out while another member is free: a holder does not take a second
# bead, and the routing counts as handled once one member was told. Each new
# routing picks the next member not yet nudged successfully in this run. Once
# all members have been reached, extra routings are handled without another
# nudge. wait-idle requests a safe boundary; a queued nudge also counts as
# handled. If no member can be resolved, try the target directly. A failed
# nudge is not recorded, and no second member is tried for that pair.
TARGET_LOOKUPS='{}'
FULL_TARGETS=$'\n'

is_full_target() {
    case "$FULL_TARGETS" in
        *$'\n'"$1"$'\n'*) return 0 ;;
    esac
    return 1
}

mark_target_full() {
    FULL_TARGETS="${FULL_TARGETS}$1"$'\n'
}

# Assignees of every in-progress bead in the city, read at most once per run
# and only when a target has more than one member to choose from. `gc ready`
# reads every store a member can hold work in; `gc bd list` reads only one. A
# failed read leaves the list empty, so every member counts as free.
HELD_BY=""
load_held_by() {
    [ -z "$HELD_BY" ] || return 0
    HELD_BY="$(gc ready --status in_progress --json 2>/dev/null | jq -ce '
        if type != "array" then error("invalid claims list") else
          [.[] | .assignee? // empty | strings | select(. != "")] | unique
        end' 2>/dev/null)" || HELD_BY='[]'
}

lookup_target() {
    _target="$1"
    if printf '%s\n' "$TARGET_LOOKUPS" | jq -e --arg t "$_target" 'has($t)' >/dev/null 2>&1; then
        return 0
    fi
    _raw=""
    _raw="$(gc session list --json --state active --template "$_target" 2>/dev/null)" || _raw=""
    _members="$(printf '%s\n' "$_raw" | jq -ce '
        if type != "object" or (.sessions | type) != "array" then error("invalid session list") else
          [.sessions[] | {name: (.name // .id // ""), last: (.last_active // ""),
                          ids: [.id, .name, .session_name, .alias, .agent_name]}]
          | if any(.[]; (.name | type) != "string" or .name == "" or (.last | type) != "string")
            then error("invalid session") else . end
          | sort_by([(.last == ""), .last, .name])
        end' 2>/dev/null)" || _members='[]'
    if printf '%s\n' "$_members" | jq -e 'length > 1' >/dev/null 2>&1; then
        load_held_by
    fi
    # agent_name can be the target itself, which names no single member.
    _members="$(printf '%s\n' "$_members" | jq -c --arg t "$_target" --argjson held "${HELD_BY:-[]}" '
        map(select((.ids - [$t]) - $held == (.ids - [$t]))) as $free
        | (if ($free | length) > 0 then $free else . end) | map(.name)')"
    _members="$(printf '%s\n' "$_members" | jq -c --arg t "$_target" 'if length == 0 then [$t] else . end')"
    TARGET_LOOKUPS="$(printf '%s\n' "$TARGET_LOOKUPS" | jq -c \
        --arg t "$_target" --argjson members "$_members" '.[$t] = {members:$members, next:0, nudged:[]}')"
}

nudge_routed_target() {
    _target="$1"
    _NUDGE_SENT=0
    lookup_target "$_target"
    if is_full_target "$_target"; then
        return 0
    fi

    _pick="$(printf '%s\n' "$TARGET_LOOKUPS" | jq -r --arg t "$_target" '
        .[$t] as $entry
        | ($entry.members | length) as $len
        | [range(0; $len) as $offset
           | (($entry.next + $offset) % $len) as $index
           | select(($entry.nudged | index($entry.members[$index])) == null)
           | {member:$entry.members[$index], index:$index,
              last:(($entry.nudged | length) + 1 >= $len)}][0]
        | if . == null then empty else [.member, .index, .last] | @tsv end')"
    if [ -z "$_pick" ]; then
        mark_target_full "$_target"
        return 0
    fi
    IFS="$(printf '\t')" read -r _member _index _last <<< "$_pick"
    TARGET_LOOKUPS="$(printf '%s\n' "$TARGET_LOOKUPS" | jq -c \
        --arg t "$_target" --argjson next "$((_index + 1))" \
        '.[$t].next = ($next % (.[$t].members | length))')"
    if gc session nudge "$_member" "$NUDGE_MESSAGE" --delivery=wait-idle >/dev/null 2>&1; then
        _NUDGE_SENT=1
        TARGET_LOOKUPS="$(printf '%s\n' "$TARGET_LOOKUPS" | jq -c \
            --arg t "$_target" --arg member "$_member" '.[$t].nudged += [$member]')"
        if [ "$_last" = true ]; then
            mark_target_full "$_target"
        fi
        return 0
    fi
    return 1
}

# Pull recent events. Best-effort: a read failure (API down) must not crash
# the controller's order loop. One unfiltered read: `gc events --type` takes
# a single exact type and both bead.created and bead.updated are needed.
EVENTS="$(gc events --since "$WINDOW" 2>/dev/null)" || exit 0
[ -n "$EVENTS" ] || exit 0

LAST_SEQ="$(cat "$SEQ_FILE" 2>/dev/null || true)"
case "$LAST_SEQ" in ''|*[!0-9]*) LAST_SEQ=0 ;; esac

# Newest event seq this run read (the next high-water mark).
HEAD_SEQ="$(printf '%s\n' "$EVENTS" | jq -r '.seq // 0' 2>/dev/null | sort -n | tail -1)" || HEAD_SEQ=""
case "$HEAD_SEQ" in ''|*[!0-9]*) HEAD_SEQ=0 ;; esac
# Event log reset/rebuilt below our mark: start over rather than wedge.
if [ "$LAST_SEQ" -gt 0 ] && [ "$HEAD_SEQ" -gt 0 ] && [ "$HEAD_SEQ" -lt "$LAST_SEQ" ]; then
    echo "nudge-on-route: event seq went backwards ($HEAD_SEQ < $LAST_SEQ); resetting mark" >&2
    LAST_SEQ=0
fi

# Warn when the read did not reach back to the previous mark (the walk was
# bounded by WINDOW or truncated): routings in that gap are not seen.
MIN_SEQ="$(printf '%s\n' "$EVENTS" | jq -r '.seq // empty' 2>/dev/null | sort -n | sed -n '1p')" || MIN_SEQ=""
case "$MIN_SEQ" in ''|*[!0-9]*) MIN_SEQ=0 ;; esac
if [ "$LAST_SEQ" -gt 0 ] && [ "$MIN_SEQ" -gt $((LAST_SEQ + 1)) ]; then
    echo "nudge-on-route: events $((LAST_SEQ + 1))..$((MIN_SEQ - 1)) were not read (outside WINDOW or truncated walk); routings in that range are skipped" >&2
fi

# Reduce to unique "<bead_id>\t<routed_to>" pairs from events newer than the
# previous run's high-water seq. Only events that actually carry a non-empty
# gc.routed_to target are considered. The bead payload is read as
# (.payload.bead // .payload): the API envelope wraps the bead under
# .payload.bead while the `gc events` local fallback emits the bead fields
# directly under .payload (#5968) — same normalization as the sibling
# notify-on-human-gate-creation.sh. A bead whose newest event says it is no
# longer open is left out: its claim or close also emits bead.updated with the
# route, and nobody needs to be woken for it.
PAIRS="$(printf '%s\n' "$EVENTS" \
    | jq -c --argjson last "$LAST_SEQ" '
        select((.seq // 0) > $last
               and (.type == "bead.created" or .type == "bead.updated"))
        | (.payload.bead // .payload) as $b
        | select($b.metadata."gc.routed_to" != null
                 and $b.metadata."gc.routed_to" != "")
        | {seq: (.seq // 0), id: $b.id, to: $b.metadata."gc.routed_to", status: ($b.status // "open")}' 2>/dev/null \
    | jq -rs 'group_by(.id)[] | select(max_by(.seq).status == "open") | .[] | [.id, .to] | @tsv' 2>/dev/null \
    | sort -u)" || PAIRS=""

# Advance the high-water mark to the newest event seen, regardless of type,
# so the next run starts exactly where this one stopped. Unconditional: a
# nudge that fails is usually a pool with no live member yet (its spawn
# primes it), so holding the mark back for it would stall every later
# routing behind it; a routing that still matters re-emits bead.updated as
# the reconciler refreshes it and is picked up then.
advance_seq() {
    [ "$HEAD_SEQ" -gt "$LAST_SEQ" ] || return 0
    _tmp="$(mktemp "$PACK_STATE_DIR/.nudge-on-route-seq.XXXXXX")"
    printf '%s\n' "$HEAD_SEQ" > "$_tmp"
    mv -f "$_tmp" "$SEQ_FILE"
}
if [ -z "$PAIRS" ]; then
    advance_seq
    exit 0
fi

# Load dedup state (object mapping "<bead>|<routed_to>" -> ISO timestamp).
# A missing or corrupt file resets to an empty object rather than failing.
STATE="$(cat "$STATE_FILE" 2>/dev/null || true)"
echo "$STATE" | jq -e 'type == "object"' >/dev/null 2>&1 || STATE='{}'
KNOWN_KEYS="$(printf '%s\n' "$STATE" | jq -r 'keys[]')"
KNOWN_KEYS=$'\n'"$KNOWN_KEYS"$'\n'
PENDING_KEYS=""
PENDING_COUNT=0

NOW="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
NUDGED=0

key_is_known() {
    case "$KNOWN_KEYS" in
        *$'\n'"$1"$'\n'*) return 0 ;;
    esac
    return 1
}

flush_state() {
    [ -n "$PENDING_KEYS" ] || return 0
    _keys="$(printf '%s' "$PENDING_KEYS" | jq -Rsc 'split("\n") | map(select(length > 0))')"
    STATE="$(printf '%s\n' "$STATE" | jq -c --argjson keys "$_keys" --arg now "$NOW" \
        'reduce $keys[] as $k (. ; .[$k] = $now)')"
    PENDING_KEYS=""
    PENDING_COUNT=0
}

remember_key() {
    _key="$1"
    KNOWN_KEYS="${KNOWN_KEYS}${_key}"$'\n'
    PENDING_KEYS="${PENDING_KEYS}${_key}"$'\n'
    PENDING_COUNT=$((PENDING_COUNT + 1))
    if [ "$PENDING_COUNT" -ge 50 ]; then
        flush_state
    fi
}

while IFS="$(printf '\t')" read -r bead_id routed_to; do
    if [ -z "$bead_id" ] || [ -z "$routed_to" ]; then continue; fi
    key="$bead_id|$routed_to"
    if key_is_known "$key"; then
        # Already handled. Refresh last-seen so this still-active routing is
        # not pruned and re-nudged while it keeps re-emitting.
        remember_key "$key"
        continue
    fi
    # Record a successful delivery, or mark excess routings handled after
    # every member of this target has already been nudged successfully.
    if nudge_routed_target "$routed_to"; then
        remember_key "$key"
        if [ "$_NUDGE_SENT" -eq 1 ]; then
            NUDGED=$((NUDGED + 1))
        fi
    fi
done <<EOF
$PAIRS
EOF
flush_state
advance_seq

# Prune entries older than RETENTION so the state file stays bounded.
RETENTION_S="$(duration_to_seconds "$RETENTION")"
STATE="$(echo "$STATE" | jq --argjson keep "$RETENTION_S" \
    'with_entries(select((now - (.value | fromdateiso8601)) <= $keep))')" || true

# Atomic write: temp file in the same dir, then rename.
TMP="$(mktemp "$PACK_STATE_DIR/.nudge-on-route-state.XXXXXX")"
printf '%s\n' "$STATE" > "$TMP"
mv -f "$TMP" "$STATE_FILE"

if [ "$NUDGED" -gt 0 ]; then
    echo "nudge-on-route: nudged $NUDGED newly-routed bead(s)"
fi
