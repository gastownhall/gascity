#!/usr/bin/env bash
# jsonl-archive-retain — read-only retention planner for the local JSONL
# archive history.
#
# Reads the archive repository and the exporter state files and prints one JSON
# object saying whether the history older than the retention window could be
# dropped, and what dropping it would keep. It never writes: no ref, object,
# config, lock or marker is created or changed, and no remote is contacted.
#
# Status/reason pairs (exit 0 for all of them):
#   disabled  days-zero
#   not-due   history-inside-window | already-rooted | hysteresis-not-reached
#   skipped   unreadable | remote-configured | detached-head | branch-mismatch |
#             extra-ref | merge-in-history | keep-pack | alternates |
#             linked-worktree | spike-alert-pending | clock-behind-tip |
#             tip-outside-window | unreplayable-commit
#   planned   due
# Exit 2 is a bad invocation; exit 1 is not used.
set -euo pipefail

usage() {
    cat >&2 <<'EOF'
Usage: jsonl-archive-retain.sh [--archive PATH] [--branch NAME] [--state-file PATH]
                               [--days N] [--seal none|DIR] [-h|--help]

Plans the local-only history retention of the JSONL archive without changing it.
Defaults come from GC_JSONL_ARCHIVE_REPO, GC_JSONL_ARCHIVE_BRANCH,
GC_PACK_STATE_DIR, GC_JSONL_LOCAL_HISTORY_DAYS and GC_JSONL_LOCAL_HISTORY_SEAL.
EOF
}

die_usage() {
    echo "jsonl-archive-retain: $*" >&2
    exit 2
}

ARCHIVE_ARG="" BRANCH_ARG="" STATE_ARG="" DAYS_ARG="" SEAL_ARG=""
DAYS_SET=0 SEAL_SET=0
while [ $# -gt 0 ]; do
    case "$1" in
        -h | --help)
            usage
            exit 0
            ;;
        --archive | --branch | --state-file | --days | --seal)
            [ $# -ge 2 ] || die_usage "$1 requires a value"
            case "$1" in
                --archive) ARCHIVE_ARG=$2 ;;
                --branch) BRANCH_ARG=$2 ;;
                --state-file) STATE_ARG=$2 ;;
                --days) DAYS_ARG=$2 DAYS_SET=1 ;;
                --seal) SEAL_ARG=$2 SEAL_SET=1 ;;
            esac
            shift 2
            ;;
        *) die_usage "unknown option: $1" ;;
    esac
done

for tool in jq git; do
    command -v "$tool" >/dev/null 2>&1 || die_usage "$tool is required but not found in PATH"
done

if [ "$DAYS_SET" = 1 ]; then
    DAYS=$DAYS_ARG DAYS_NAME=--days
else
    DAYS=${GC_JSONL_LOCAL_HISTORY_DAYS:-} DAYS_NAME=GC_JSONL_LOCAL_HISTORY_DAYS
fi
DAYS=${DAYS:-0}
case "$DAYS" in
    *[!0-9]*) die_usage "$DAYS_NAME must be a non-negative integer" ;;
esac
# [ ] rejects a value beyond the 64-bit range with an error.
if ! [ "$DAYS" -ge 0 ] 2>/dev/null; then
    die_usage "$DAYS_NAME must be at most 9223372036854775807"
fi
DAYS=$((10#$DAYS))
if [ "$DAYS" -gt 36500 ]; then
    die_usage "$DAYS_NAME must be at most 36500"
fi

if [ "$DAYS" -eq 0 ]; then
    printf '{"status":"disabled","reason":"days-zero"}\n'
    exit 0
fi

if [ "$SEAL_SET" = 1 ]; then
    SEAL=$SEAL_ARG SEAL_NAME=--seal
else
    SEAL=${GC_JSONL_LOCAL_HISTORY_SEAL:-} SEAL_NAME=GC_JSONL_LOCAL_HISTORY_SEAL
fi
[ -n "$SEAL" ] || die_usage "$SEAL_NAME must be set when $DAYS_NAME is greater than 0 (use 'none' to waive the sealed bundle)"
case "$SEAL" in
    none) ;;
    /*) die_usage "directory seals are not supported yet" ;;
    *) die_usage "$SEAL_NAME must be none or an absolute directory" ;;
esac

STATE_DIR=${GC_PACK_STATE_DIR:-}
ARCHIVE=${ARCHIVE_ARG:-${GC_JSONL_ARCHIVE_REPO:-}}
if [ -z "$ARCHIVE" ]; then
    [ -n "$STATE_DIR" ] || die_usage "archive not set: pass --archive, or set GC_JSONL_ARCHIVE_REPO or GC_PACK_STATE_DIR"
    ARCHIVE=$STATE_DIR/jsonl-archive
fi
[ -e "$ARCHIVE/.git" ] || die_usage "archive $ARCHIVE has no .git"

STATE=$STATE_ARG
if [ -z "$STATE" ]; then
    [ -n "$STATE_DIR" ] || die_usage "state file not set: pass --state-file or set GC_PACK_STATE_DIR"
    STATE=$STATE_DIR/jsonl-export-state.json
fi

# The archive named above is the only repository this script may read.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES
g() { git -C "$ARCHIVE" "$@"; }

J=$(jq -cn --argjson d "$DAYS" --arg s "$SEAL" '{mode: "local-only", days: $d, seal: $s}')
add_json() { J=$(jq -c --arg k "$1" --argjson v "$2" '.[$k] = $v' <<<"$J"); }
add_str() { J=$(jq -c --arg k "$1" --arg v "$2" '.[$k] = $v' <<<"$J"); }
finish() {
    jq -cn --argjson j "$J" --arg s "$1" --arg r "$2" '{status: $s, reason: $r} + $j'
    exit 0
}
unreadable() {
    echo "jsonl-archive-retain: could not read $1" >&2
    finish skipped unreadable
}

# Every probe runs before any reason is judged, so an unreadable archive or
# state file outranks every other skip.
REMOTES=$(g remote) || unreadable "the archive remotes"
rc=0
ATTACHED=$(g symbolic-ref -q --short HEAD) || rc=$?
case "$rc" in
    0) ;;
    1) ATTACHED="" ;;
    *) unreadable "the archive HEAD" ;;
esac
BRANCH=${BRANCH_ARG:-${GC_JSONL_ARCHIVE_BRANCH:-$ATTACHED}}

REFS=$(g for-each-ref --format='%(refname) %(objectname)') || unreadable "the archive refs"
EXTRA_REF=0 TIP=""
while read -r name oid; do
    case "$name" in
        '' | refs/jsonl-archive-retain/*) ;;
        "refs/heads/$BRANCH") TIP=$oid ;;
        *) EXTRA_REF=1 ;;
    esac
done <<<"$REFS"

MERGE=""
if [ -n "$TIP" ]; then
    MERGE=$(g rev-list --min-parents=2 -n 1 "$TIP") || unreadable "the archive history"
fi

GIT_PATHS=$(g rev-parse --path-format=absolute --git-path objects/pack --git-path objects/info/alternates) ||
    unreadable "the archive object paths"
{ IFS= read -r PACK_DIR; IFS= read -r ALTERNATES_FILE; } <<<"$GIT_PATHS"
KEEP_PACK=0
for keep in "$PACK_DIR"/*.keep; do
    if [ -e "$keep" ]; then
        KEEP_PACK=1
        break
    fi
done
ALTERNATES=0
if [ -e "$ALTERNATES_FILE" ]; then ALTERNATES=1; fi
WORKTREES=$(g worktree list --porcelain | awk '/^worktree / {n++} END {print n + 0}') ||
    unreadable "the archive worktrees"

# A valid JSON object in the primary state file wins, else the backup.
STATE_USED="" STATE_SEEN=0
for candidate in "$STATE" "$STATE.bak"; do
    [ -e "$candidate" ] || continue
    STATE_SEEN=1
    if jq -e 'type == "object"' "$candidate" >/dev/null 2>&1; then
        STATE_USED=$candidate
        break
    fi
done
if [ "$STATE_SEEN" = 1 ] && [ -z "$STATE_USED" ]; then
    unreadable "the export state file"
fi
SPIKE=false PUSHED=false
if [ -n "$STATE_USED" ]; then
    FACTS=$(jq -r '
        ((.pending_spike_alerts | type == "object" and length > 0) or ((.pending_spike_alert // null) != null)),
        (((.last_push_at // "") | tostring) != "")' "$STATE_USED") || unreadable "the export state file"
    { IFS= read -r SPIKE; IFS= read -r PUSHED; } <<<"$FACTS"
fi
add_json pushed_before "$PUSHED"

CHAIN=""
if [ -n "$TIP" ]; then
    CHAIN=$(g rev-list --first-parent --reverse --timestamp "$TIP") || unreadable "the archive history"
fi

[ -z "$REMOTES" ] || finish skipped remote-configured
[ -n "$ATTACHED" ] || finish skipped detached-head
[ "$BRANCH" = "$ATTACHED" ] || finish skipped branch-mismatch
[ "$EXTRA_REF" = 0 ] || finish skipped extra-ref
[ -z "$MERGE" ] || finish skipped merge-in-history
[ "$KEEP_PACK" = 0 ] || finish skipped keep-pack
[ "$ALTERNATES" = 0 ] || finish skipped alternates
[ "$WORKTREES" -le 1 ] || finish skipped linked-worktree
[ "$SPIKE" = false ] || finish skipped spike-alert-pending
[ -n "$TIP" ] || finish not-due history-inside-window

NOW=$(date +%s) || unreadable "the clock"
case "$NOW" in
    '' | *[!0-9]*) unreadable "the clock" ;;
esac
CUTOFF=$((NOW - DAYS * 86400))
add_json now_epoch "$NOW"
add_json cutoff_epoch "$CUTOFF"

# Fields: root, root time, tip time, chain length, then the anchor, its time
# and the number of commits before it ("-" when no commit is old enough). The
# anchor is the last commit of the leading run at or before the cutoff.
read -r ROOT ROOT_TIME TIP_TIME TOTAL ANCHOR ANCHOR_TIME DROPPED < <(awk -v c="$CUTOFF" '
    NR == 1 { root = $2; root_time = $1; anchor = "-"; anchor_time = "-"; dropped = "-" }
    {
        tip_time = $1
        if (!stopped) {
            if ($1 <= c) { anchor = $2; anchor_time = $1; dropped = NR - 1 } else { stopped = 1 }
        }
    }
    END { print root, root_time, tip_time, NR, anchor, anchor_time, dropped }' <<<"$CHAIN")
add_str tip "$TIP"
add_str root "$ROOT"

[ "$TIP_TIME" -le "$NOW" ] || finish skipped clock-behind-tip
[ "$TIP_TIME" -gt "$CUTOFF" ] || finish skipped tip-outside-window
[ "$ANCHOR" != - ] || finish not-due history-inside-window

add_str anchor "$ANCHOR"
add_json anchor_committed_at "$ANCHOR_TIME"
add_json dropped_commits "$DROPPED"
add_json retained_commits "$((TOTAL - DROPPED))"
[ "$DROPPED" -gt 0 ] || finish not-due already-rooted
[ "$ROOT_TIME" -lt $((CUTOFF - 86400)) ] || finish not-due hysteresis-not-reached

# A replayed commit is rebuilt from its tree, parent, author and committer
# alone, so any other header (encoding, signature, mergetag, ...) would be lost.
RETAINED=$(awk -v d="$DROPPED" 'NR > d {print $2}' <<<"$CHAIN")
while read -r sha; do
    BODY=$(g cat-file commit "$sha") || unreadable "the archive commits"
    if ! awk '$0 == "" {exit} !/^(tree|parent|author|committer) / {bad = 1} END {exit bad}' <<<"$BODY"; then
        finish skipped unreplayable-commit
    fi
done <<<"$RETAINED"

finish planned due
