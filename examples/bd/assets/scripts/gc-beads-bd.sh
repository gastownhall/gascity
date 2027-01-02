#!/bin/sh
# gc-beads-bd — exec: beads provider for Dolt-backed beads (bd).
#
# Implements the exec beads lifecycle protocol:
#   gc-beads-bd <operation> [args...]
#
# Operations: start, ensure-ready, stop, shutdown, init, health, recover, probe
# Exit codes: 0 = success, 1 = error, 2 = not needed / not running
#
# Environment:
#   GC_CITY_PATH  — city root directory (required for all operations)
#   GC_CITY_RUNTIME_DIR — canonical hidden runtime root (optional)
#   GC_PACK_STATE_DIR — canonical pack runtime root for dolt (optional)
#   GC_DOLT       — set to "skip" to no-op all operations (exit 2)
#   GC_BEADS_BACKEND — "dolt" (default) or "doltlite"
#   GC_DOLT_HOST  — dolt server host (empty = managed local server bound to
#                   127.0.0.1; 0.0.0.0 = managed local server exposed on all
#                   interfaces; anything else = remote server GC won't manage)
#   GC_DOLT_PORT  — dolt server port (default: ephemeral, hashed from city path)
#   GC_DOLT_USER  — dolt user (default: root)
#   GC_DOLT_PASSWORD — dolt password (default: empty)
#   GC_BEADS_PROXY_EXTERNAL_HOST/PORT — adapter-only upstream endpoint for a
#                   proxied-external bd init; never used by Gas City's direct
#                   lifecycle manager.
#   GC_DOLT_CONCURRENT_START_READY_TIMEOUT_MS — concurrent-start wait budget in
#       milliseconds (default: 75000 + 2× the lock-release window = 195000 at
#       defaults, covering the start-flock winner's worst-case stop — 30s
#       SIGTERM grace + SIGKILL lock gate + post-exit lock wait — plus the
#       legacy 45s ready allowance)
#   GC_DOLT_LOCK_RELEASE_TIMEOUT_MS — wait budget for dolt's on-disk exclusive
#       store locks (<data_dir>/.dolt/noms/LOCK and
#       <data_dir>/<db>/.dolt/noms/LOCK) to be released before start/stop
#       fail closed, in milliseconds (default: 60000). gc projects
#       [dolt].dolt_lock_release_timeout from city.toml into this variable.
#   GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS — wall-clock cap, in milliseconds
#       (default: 120000), on how long wait_for_bd_runtime_schema will go
#       between observed advances of a mid-migration database's
#       schema_migrations cursor. The wait is progress-based: every observed
#       advance resets both the stall counter and this cap, so a live
#       migration that keeps advancing is waited out in full. A stalled
#       wait is ended by the stall counter, not this cap: 8 consecutive
#       cursor reads with no change (about 4.5s at the current backoff)
#       give up. The cap only bounds a wait whose cursor reads keep
#       failing outright.
#   GC_DOLT_INIT_LOCK_DIR — directory holding op_init's cross-process,
#       per-database advisory locks. Every op_init step that runs bd
#       migrations (bd init, bd migrate schema) holds its database's lock
#       shared, and every step that discards state (a forced reinit's
#       revalidate-then-force sequence, the interrupted-bootstrap reset)
#       holds it exclusive, so a destructive step never lands on another
#       initializer's in-flight migration (default:
#       /tmp/gc-beads-bd-init-locks-<uid>, one directory per OS user,
#       because a lock directory or file another user or a sudo run created
#       is not writable by this one). Where flock is installed, an init
#       that takes the lock must be able to create its lock file here, and
#       fails naming the file when it cannot. An init that only adopts an
#       existing database that does not look like an interrupted bootstrap
#       never takes it. Neither GC_CITY_PATH nor $TMPDIR is consulted, on
#       purpose: two cities/worktrees that share one managed Dolt server can
#       target the same dolt_database from different city paths or with
#       different TMPDIRs, so the lock must resolve to the same file for
#       both regardless of which city or environment each process was
#       invoked from. Residual limits: initializers running as different OS
#       users share a lock only when this names one directory they can all
#       write to; and initializers whose /tmp is a private mount namespace
#       (systemd PrivateTmp, a container) share no path at all, which only
#       a server-side lock could fix.
#   GC_DOLT_INIT_LOCK_TIMEOUT_MS — wait budget for that lock before op_init
#       gives up on a concurrent initializer and fails closed instead of
#       proceeding unprotected, in milliseconds (default: 60000).
#   GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS — how long start's automatic
#       journal-corruption recovery lets one `dolt backup restore` run
#       before stopping it (default: 45; 0 = no limit). gc SIGKILLs the
#       provider's start operation after 120s. The default fits everything
#       before the restored copy is swapped in inside that: the server start
#       attempt that reported the corruption (up to 30s), the corrupt
#       database's offline probe (up to 30s; a healthy one answers in well
#       under a second), the restore, and the backup's registration on the
#       restored copy (up to 10s). So a restore that runs out of time fails
#       start with a message, and one that finishes is swapped in, before
#       the kill. The server start after the swap (up to 30s) does not have
#       to fit: a start killed there leaves the restored database in place.
#       A restore that runs out of time leaves the corrupt store in place
#       and fails start. `gc dolt start`, which gc runs with no time limit,
#       sets 0, so a large database can finish restoring.

set -e

# bd's migrate consent never reaches this script's bd calls (PHASE3 P3-03b):
# either variable, inherited from an operator's shell, would let any bd open
# here migrate an existing database one-way for every client of it. The one
# `bd migrate schema` below (finish_bd_schema_migrations) needs neither: the
# verb is its own consent, given only for a database this init bootstraps.
unset BD_ALLOW_MIGRATE BD_ALLOW_REMOTE_MIGRATE

# Nor a bd remote selector (beads 1.5): BD_REMOTE names a saved remote that bd
# follows for a call whose environment names no workspace (BEADS_DIR, BEADS_DB
# or BD_DB). This script names the scope in BEADS_DIR for its store work, which
# bd ranks ahead of BD_REMOTE; the unset keeps every other call off an
# operator's exported remote too.
unset BD_REMOTE
# And bd's personal-remote opt-out (beads 1.5): with it set, bd neither selects
# a personal remote nor sends the user's saved login for the store's URL, so
# every bd call here authenticates through the credential ladder gc projects.
export BD_NO_PERSONAL_REMOTES=1

# --- Configuration ---

# DOLT_PORT is set after derived paths are resolved (see allocate_port below).
DOLT_HOST="${GC_DOLT_HOST:-127.0.0.1}"
DOLT_USER="${GC_DOLT_USER:-root}"
DOLT_PASSWORD="${GC_DOLT_PASSWORD:-}"
DOLT_LOGLEVEL="${GC_DOLT_LOGLEVEL:-warning}"
LSOF_TIMEOUT_SECONDS="${GC_LSOF_TIMEOUT_SECONDS:-2}"
CONCURRENT_START_READY_TIMEOUT_MS="${GC_DOLT_CONCURRENT_START_READY_TIMEOUT_MS:-}"
LOCK_RELEASE_TIMEOUT_MS="${GC_DOLT_LOCK_RELEASE_TIMEOUT_MS:-60000}"
# Deliberately NOT derived from GC_CITY_PATH or TMPDIR — see op_init's use of
# this for why (two cities/worktrees sharing one managed Dolt server must
# resolve to the same lock file despite having different city paths or
# TMPDIRs). The per-user default (/tmp/gc-beads-bd-init-locks-<uid>) is
# resolved by acquire_init_lock, so invocations that never take the lock
# never run id(1).
INIT_LOCK_DIR="${GC_DOLT_INIT_LOCK_DIR:-}"
INIT_LOCK_TIMEOUT_MS="${GC_DOLT_INIT_LOCK_TIMEOUT_MS:-60000}"
BEADS_BACKEND="${GC_BEADS_BACKEND:-${BEADS_BACKEND:-dolt}}"

# Probed once in the parent shell — dolt_data_lock_holder runs in $(...)
# subshells, so a lazily-set memo there would never persist. Without flock
# the dolt store lock guard (gastownhall/gascity#3174) cannot probe and
# falls back to the legacy fail-open behavior; warn once so the disabled
# guard is visible — but only for operations that reach the guard.
# Status-style ops (health, probe, init, store bridge) never probe the
# lock and would emit the warning on every invocation.
FLOCK_AVAILABLE=true
if ! command -v flock >/dev/null 2>&1; then
    FLOCK_AVAILABLE=false
    case "${1:-}" in
        start|ensure-ready|stop|shutdown|recover)
            echo "warning: flock unavailable; dolt store lock guard disabled (gastownhall/gascity#3174)" >&2
            ;;
    esac
fi

# Derived paths (set after GC_CITY_PATH validation).
GC_DIR=""
PACK_STATE_DIR=""
DATA_DIR=""
LOG_FILE=""
STATE_FILE=""
PID_FILE=""
LOCK_FILE=""
CONFIG_FILE=""

# --- Helpers ---

die() {
    echo "$@" >&2
    exit 1
}

# trace_bd_argv records one bd invocation this script is about to fork, as a
# single line appended to the file named by $GC_BD_TRACE. No-op when the
# variable is unset, which is every ordinary run.
#
# It exists because this script is a blind spot in gc's own fork accounting.
# gc records the bd calls it makes in-process, but the provider script is a
# separate process that writes nothing, so every bd it forks — the ping behind
# start/ensure-ready/health/probe, the init, the stop — was invisible to the
# very measurement the proxied topology made worth taking.
#
# It deliberately writes the LINE format under $GC_BD_TRACE rather than the
# JSONL under $GC_BD_TRACE_JSON. The JSONL file is where the fork-count gate
# counts, and a test that also substitutes a recording BD_BIN shim would have
# every fork in it twice — once from the shim and once from here. Two formats
# under two variables keep the census and this breadcrumb trail separate.
#
# Best-effort in both directions: an unwritable path is ignored rather than
# failing the operation it was only observing.
trace_bd_argv() {
    # The JSONL trace claims tracing when it is set, exactly as the in-process
    # writer does (internal/beads/bdstore.go newBDExecTrace): that file is where
    # the fork-count gate counts, and a run that also substitutes a recording
    # BD_BIN shim would otherwise have every fork twice, once from the shim and
    # once from here. Two formats sharing one file is the other half of the same
    # hazard. The implementer's claim that the formats never interleave rests on
    # this guard, so the script has to honour it too.
    [ -z "${GC_BD_TRACE_JSON:-}" ] || return 0
    [ -n "${GC_BD_TRACE:-}" ] || return 0
    trace_args=$*
    # One fork, one line. An argv can carry a newline — a bead title, a JSON
    # payload on `bd create` — and a raw one here splits the breadcrumb into two
    # lines, the second with no source= prefix, which any reader counts as a
    # record it cannot attribute. The fold costs a subshell only when there is
    # actually a newline to fold, which no gc-built argv has.
    case $trace_args in
    *"
"*) trace_args=$(printf '%s' "$trace_args" | tr '\n\r' '  ') ;;
    esac
    printf '%s source=provider-script subcommand=%s pid=%s dir=%s args=%s\n' \
        "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${1:-unknown}" "$$" "$(pwd)" "$trace_args" \
        >>"$GC_BD_TRACE" 2>/dev/null || true
}

# require_executable_gc_bin fails closed when GC_BIN names a gc that can no
# longer be executed. GC_BIN is the executable of the gc process that spawned
# this script, usually the long-running supervisor. When that binary is removed
# from disk (package upgrade, `brew unlink`), the supervisor keeps running the
# old build and keeps exporting the dead path. A set GC_BIN is authoritative
# for every gc helper call, so the script stops here, before any side effect,
# instead of failing partway through an operation on its first helper call.
# The restart command depends on how the supervisor is deployed, so the
# message defers to 'gc doctor', which names the right one.
#
# Teardown ($1 is stop or shutdown) warns instead, clears GC_BIN, and runs on
# the shell-native fallbacks an unset GC_BIN selects: refusing would leave the
# Dolt server running when a stale supervisor stops the city.
require_executable_gc_bin() {
    local stale
    [ -n "${GC_BIN:-}" ] || return 0
    if [ -f "$GC_BIN" ] && [ -x "$GC_BIN" ]; then
        return 0
    fi
    stale="gc-beads-bd: GC_BIN=$GC_BIN is not an executable file. The gc process that launched this helper (usually the supervisor) was started from a gc binary that has since been removed or replaced, so it is still running an old build. Restart the supervisor from the current gc binary; 'gc doctor' (check supervisor-binary) names the restart command for this deployment."
    case "${1:-}" in
        stop|shutdown)
            printf '%s Stopping without it.\n' "$stale" >&2
            GC_BIN=
            return 0
            ;;
    esac
    die "$stale"
}

resolve_gc_helper_bin() {
    if [ -n "${GC_BIN:-}" ]; then
        printf '%s\n' "$GC_BIN"
    fi
    return 0
}

# GC_REFUSED_EXIT is the exit code gc's dolt-state start-managed,
# recover-managed and admit-start give when the scope cannot own a managed
# Dolt. Any other non-zero exit, and a gc that lacks the command, means "helper
# unavailable"; this one is a verdict, and no native launch may follow it.
GC_REFUSED_EXIT=3

# GC_DEFERRED_EXIT is the exit code gc's dolt-state recover-managed gives when it
# left a live server running because its restart is deferred. The recover
# operation passes it on, so its caller can tell that the server was kept.
GC_DEFERRED_EXIT=4

# admit_managed_start asks gc whether this scope may start a managed Dolt, before
# anything is created in it, and dies with gc's reason when gc refuses. Without
# GC_BIN there is no gc to ask and the script runs natively; gc dolt start and
# gc dolt restart always pin GC_BIN, so only direct use of this script reaches
# that case.
admit_managed_start() {
    local gc_bin reason status=0
    gc_bin=$(resolve_gc_helper_bin)
    [ -n "$gc_bin" ] || return 0
    # The script runs under set -e: an exit other than 3 (a gc without the
    # command, or one that fails for another reason) must not abort it here.
    reason=$("$gc_bin" dolt-state admit-start --city "$GC_CITY_PATH" 2>&1 </dev/null) || status=$?
    if [ "$status" -eq "$GC_REFUSED_EXIT" ]; then
        die "$reason"
    fi
    return 0
}

is_doltlite_backend() {
    [ "$BEADS_BACKEND" = "doltlite" ]
}

resolve_gc_bin() {
    if [ -n "${GC_BIN:-}" ]; then
        printf '%s\n' "$GC_BIN"
        return 0
    fi
    command -v gc 2>/dev/null || true
}

# is_remote returns 0 (true) when GC_DOLT_HOST explicitly names a remote
# target. Empty, 127.0.0.1 (the default bind), and 0.0.0.0 (the explicit
# wildcard opt-out for multi-host deployments) all mean GC owns a local
# managed server.
is_remote() {
    case "${GC_DOLT_HOST:-}" in
        ''|127.0.0.1|0.0.0.0|localhost|"::1"|"[::1]") return 1 ;;
    esac
    return 0
}

# connect_host returns the host to connect to (loopback IPv4 for local servers).
# Using 127.0.0.1 avoids localhost -> ::1 resolution mismatches when the
# managed Dolt server is only listening on IPv4.
connect_host() {
    if is_remote; then
        echo "$GC_DOLT_HOST"
    else
        echo "127.0.0.1"
    fi
}

trim_space() {
    printf '%s' "$1" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//'
}

normalize_dolt_mode() {
    # Keep shell mode classification aligned with Go's strings.TrimSpace and
    # case-insensitive comparisons. YAML's unquoted inline comments are not
    # part of the value, so discard a comment marker introduced after space.
    local value
    value=$(trim_space "$1")
    value=$(printf '%s' "$value" | sed 's/[[:space:]]\+#.*$//')
    value=$(trim_space "$value")
    printf '%s' "$value" | tr '[:upper:]' '[:lower:]'
}

lower_dolt_database_name() {
    trim_space "$1" | tr '[:upper:]' '[:lower:]'
}

is_system_dolt_database_name() {
    case "$(lower_dolt_database_name "$1")" in
        information_schema|mysql|dolt|dolt_cluster|performance_schema|sys|__gc_probe) return 0 ;;
        *) return 1 ;;
    esac
}

is_legacy_managed_probe_database_name() {
    [ "$(lower_dolt_database_name "$1")" = "__gc_probe" ]
}

csv_unquote_single_field() {
    local value
    value="$1"
    case "$value" in
        \"*\")
            case "$value" in
                *\") ;;
                *) return 1 ;;
            esac
            value=${value#\"}
            value=${value%\"}
            printf '%s\n' "$value" | sed 's/""/"/g'
            ;;
        *)
            printf '%s\n' "$value"
            ;;
    esac
}

first_user_database_from_show_databases_csv() {
    local line name
    while IFS= read -r line || [ -n "$line" ]; do
        name=$(csv_unquote_single_field "$line") || return 1
        name=$(trim_space "$name")
        [ -n "$name" ] || continue
        [ "$(lower_dolt_database_name "$name")" = "database" ] && continue
        if is_system_dolt_database_name "$name"; then
            continue
        fi
        printf '%s\n' "$name"
        return 0
    done <<GC_SHOW_DATABASES_CSV
$1
GC_SHOW_DATABASES_CSV
    return 0
}

quote_dolt_identifier() {
    local escaped
    escaped=$(printf '%s' "$1" | sed 's/`/``/g')
    printf '`%s`' "$escaped"
}

# tcp_check_port returns 0 if the given port is reachable.
tcp_check_port() {
    local port="$1"
    local host
    host=$(connect_host)
    if command -v nc >/dev/null 2>&1; then
        nc -z -w 2 "$host" "$port" 2>/dev/null
    elif command -v bash >/dev/null 2>&1; then
        bash -c "echo >/dev/tcp/$host/$port" 2>/dev/null
    else
        return 1
    fi
}

# tcp_check returns 0 if the dolt port is reachable.
tcp_check() {
    tcp_check_port "$DOLT_PORT"
}

# run_with_timeout runs "$@" and sends it TERM once timeout_seconds elapse
# (after 1s when timeout_seconds is not a plain number of seconds), returning
# its status. The timer is a `sleep` started by this function, so the caller
# can KILL it the moment the command exits: it inherits every caller
# descriptor above 2 (op_start's fd 9 lock) and must not outlive the call.
# The stopper in front of it in the pipeline blocks writing into the pipe
# until the sleep exits, then TERMs the command if it is still running. The
# stopper holds those descriptors too: `wait` on the pipeline's pid waits for
# both of its processes (bash and dash alike), so neither outlives the call.
# No step depends on a process acting on a signal it traps: on macOS a
# watchdog subshell that trapped the caller's TERM sometimes stayed blocked on
# its sleep for the whole timeout.
run_with_timeout() {
    local timeout_seconds="$1"
    shift
    case "$timeout_seconds" in
        '' | . | *[!0-9.]* | *.*.*) timeout_seconds=1 ;;
    esac
    "$@" &
    local cmd_pid=$!
    # shellcheck disable=SC2216 # sleep is the pipe's reader on purpose
    {
        trap '' PIPE
        while printf '%8191s\n' ''; do :; done
        ! kill -0 "$cmd_pid" || kill "$cmd_pid" || true
    } </dev/null 2>/dev/null | sleep "$timeout_seconds" >/dev/null 2>&1 &
    local sleep_pid=$!
    local status=0
    wait "$cmd_pid" || status=$?
    kill -s KILL "$sleep_pid" 2>/dev/null || true
    wait "$sleep_pid" 2>/dev/null || true
    return "$status"
}

run_lsof() {
    command -v lsof >/dev/null 2>&1 || return 127
    run_with_timeout "$LSOF_TIMEOUT_SECONDS" lsof "$@"
}

lsof_reports_open() {
    local status
    run_lsof "$@" >/dev/null 2>&1
    status=$?
    case "$status" in
        0) return 0 ;;
        1) return 1 ;;
        *) return 2 ;;
    esac
}

canonical_dir() {
    local dir="$1"
    (cd "$dir" 2>/dev/null && pwd -P) || printf '%s\n' "$dir"
}

same_dir_path() {
    local left="$1" right="$2" abs_left abs_right
    [ "$left" = "$right" ] && return 0
    abs_left=$(canonical_dir "$left")
    abs_right=$(canonical_dir "$right")
    [ "$abs_left" = "$abs_right" ]
}

path_under_data_dir() {
    local path="$1" abs_data
    abs_data=$(canonical_dir "$DATA_DIR")
    case "$path" in
        "$DATA_DIR"|"$DATA_DIR"/*|"$abs_data"|"$abs_data"/*)
            return 0
            ;;
    esac
    return 1
}

# dolt_client runs a dolt CLI command against the managed server without
# putting a configured password on argv (world-readable /proc/<pid>/cmdline).
# A non-empty password travels only in DOLT_CLI_PASSWORD, scoped to this one
# dolt process. An empty password is also passed as an explicit empty
# --password, which discloses nothing and masks a dolt `default` CLI profile
# that stores a password. Mirrors cmd/gc/dolt_sql_health.go runManagedDoltSQLContext.
# Do not call dolt_client with an assignment prefix: in POSIX sh an assignment
# before a function call can persist in the calling shell.
# Usage: dolt_client <host> <dolt args after --no-tls...>
dolt_client() {
    _dc_host="$1"; shift
    if [ -z "${DOLT_PASSWORD:-}" ]; then
        DOLT_CLI_PASSWORD="" dolt --host "$_dc_host" --port "$DOLT_PORT" --user "$DOLT_USER" --password "" --no-tls "$@"
    else
        DOLT_CLI_PASSWORD="$DOLT_PASSWORD" dolt --host "$_dc_host" --port "$DOLT_PORT" --user "$DOLT_USER" --no-tls "$@"
    fi
}

# do_query_probe runs a read-only information_schema query against the dolt server.
do_query_probe() {
    local host gc_bin
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        "$gc_bin" dolt-state query-probe --host "$host" --port "$DOLT_PORT" --user "$DOLT_USER" >/dev/null 2>&1
        return $?
    fi
    dolt_client "$host" sql -r csv -q "SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA" >/dev/null 2>&1
}

# server_sql runs a SQL query against the running dolt server.
# Returns 0 on success, 1 on failure. Stdout contains query output,
# stderr contains error messages (callers must redirect as needed).
server_sql() {
    local host
    host=$(connect_host)
    dolt_client "$host" \
        sql -q "$1"
}

# is_retryable_error checks if an error message is a transient Dolt failure worth retrying.
# Matches the 7 patterns from upstream isDoltRetryableError().
is_retryable_error() {
    case "$1" in
        *"database is read only"*) return 0 ;;
        *"cannot update manifest"*) return 0 ;;
        *"optimistic lock"*) return 0 ;;
        *"serialization failure"*) return 0 ;;
        *"lock wait timeout"*) return 0 ;;
        *"try restarting transaction"*) return 0 ;;
        *"Unknown database"*) return 0 ;;
    esac
    return 1
}

sleep_ms() {
    local ms="$1"
    local seconds remainder
    seconds=$((ms / 1000))
    remainder=$((ms % 1000))
    if [ "$remainder" -eq 0 ]; then
        sleep "$seconds"
    else
        sleep "$seconds.$(printf '%03d' "$remainder")"
    fi
}

# server_sql_retry wraps server_sql with exponential backoff on transient errors.
# 5 attempts, backoff 500ms→1s→2s→4s→8s (capped at 15s).
server_sql_retry() {
    local query="$1"
    local attempt=1
    local max_attempts=5
    local backoff_ms=500
    local max_backoff_ms=15000
    local output

    while [ "$attempt" -le "$max_attempts" ]; do
        output=$(server_sql "$query" 2>&1) && return 0

        if ! is_retryable_error "$output"; then
            echo "$output" >&2
            return 1
        fi

        if [ "$attempt" -lt "$max_attempts" ]; then
            sleep_ms "$backoff_ms" 2>/dev/null || sleep 1
            backoff_ms=$((backoff_ms * 2))
            if [ "$backoff_ms" -gt "$max_backoff_ms" ]; then
                backoff_ms=$max_backoff_ms
            fi
        fi
        attempt=$((attempt + 1))
    done

    echo "after $max_attempts retries: $output" >&2
    return 1
}

# managed_backing_store_exists reports whether a Dolt database directory
# backing SQL name $1 already exists under DATA_DIR. Catalog invisibility is
# NOT proof of freshness: CREATE DATABASE IF NOT EXISTS adopts an existing
# on-disk directory (see ensure_database_registered's header), so only the
# disk answers "did this invocation create it". Dolt normalizes '-' to '_'
# when exposing a directory as a SQL database, so compare normalized names.
# Fails closed (reports "exists") when the server's disk is not ours to
# inspect — a missing witness only re-arms bd's migration guard, while a
# wrongly-written one bypasses it.
managed_backing_store_exists() {
    local want="$1" d base
    is_remote && return 0
    [ -n "$DATA_DIR" ] || return 0
    [ -d "$DATA_DIR" ] || return 1
    want=$(printf '%s' "$want" | tr '-' '_')
    for d in "$DATA_DIR"/*/; do
        [ -d "$d" ] || continue
        base=$(basename "$d")
        if [ "$(printf '%s' "$base" | tr '-' '_')" = "$want" ]; then
            return 0
        fi
    done
    return 1
}

# ensure_database_registered creates the database on the running server if
# it doesn't already exist. Dolt's CREATE DATABASE both creates the on-disk
# directory and registers it in the server's in-memory catalog. If the
# directory already exists (from bd init), CREATE DATABASE IF NOT EXISTS
# adopts it. Without this, databases created by bd init on disk are
# invisible to the running server.
#
# After CREATE DATABASE, polls with USE <db> to wait for catalog propagation
# (CREATE DATABASE returns before the catalog is fully updated).
#
# GC_DATABASE_CREATED_BY_ENSURE answers for this call alone: every call resets
# it, and a later call finds the database visible. INIT_CREATED_DATABASE is
# the stricter fact whether gc may migrate the database
# (init_bootstraps_database) rests on, kept for the rest of the process: on
# top of this call's own view, the database it just created must hold nothing
# bd wrote. The call's view alone is not proof. A USE can fail for a
# transient reason, and a loopback endpoint gc does not manage keeps its
# databases outside DATA_DIR, so a database that has been on the server all
# along can read as "absent, then created". Such a database holds bd's tables
# or its migration history, and a new one holds neither. Only a definite
# "empty" counts; an unanswered probe does not. It starts false here, so a
# value in the environment never counts.
INIT_CREATED_DATABASE=false
ensure_database_registered() {
    local db="$1"
    GC_DATABASE_CREATED_BY_ENSURE=false

    # Validate database name before SQL interpolation (upstream 38f7b380).
    if ! valid_sql_name "$db"; then
        echo "error: invalid database name: $db" >&2
        return 1
    fi

    # Check if already visible.
    if server_sql "USE \`$db\`" >/dev/null 2>&1; then
        return 0
    fi

    # Capture disk state BEFORE CREATE: adoption and creation are
    # indistinguishable from the catalog's point of view.
    local backing_absent=false
    if ! managed_backing_store_exists "$db"; then
        backing_absent=true
    fi

    # Register with the server (use retry for lock contention).
    local reg_err
    if ! reg_err=$(server_sql_retry "CREATE DATABASE IF NOT EXISTS \`$db\`" 2>&1 >/dev/null); then
        echo "warning: CREATE DATABASE $db failed: $reg_err" >&2
        return 1
    fi

    # Wait for catalog propagation (exponential backoff: 100ms → 200ms → 400ms → 800ms → 1.6s).
    local attempt backoff_ms
    backoff_ms=100
    for attempt in 1 2 3 4 5; do
        if server_sql "USE \`$db\`" >/dev/null 2>&1; then
            if [ "$backing_absent" = true ]; then
                GC_DATABASE_CREATED_BY_ENSURE=true
                local holds_bd_tables=0
                bd_runtime_store_holds_bd_tables "$db" || holds_bd_tables=$?
                if [ "$holds_bd_tables" -eq 1 ]; then
                    INIT_CREATED_DATABASE=true
                fi
            fi
            return 0
        fi
        sleep_ms "$backoff_ms" 2>/dev/null || sleep 1
        backoff_ms=$((backoff_ms * 2))
    done

    echo "warning: database $db not visible after 5 catalog probes" >&2
    return 1
}

database_exists() {
    local db="$1"
    [ -n "$db" ] || return 1

    if ! valid_sql_name "$db"; then
        return 1
    fi

    server_sql "USE \`$db\`" >/dev/null 2>&1
}

database_has_beads_schema() {
    local db="$1"
    [ -n "$db" ] || return 1

    if ! valid_sql_name "$db"; then
        return 1
    fi

    server_sql "SELECT 1 FROM \`$db\`.issues LIMIT 1" >/dev/null 2>&1
}

read_existing_dolt_database() {
    local meta_file="$1"
    [ -f "$meta_file" ] || return 0

    if command -v jq >/dev/null 2>&1; then
        jq -r '.dolt_database // empty' "$meta_file" 2>/dev/null || true
        return 0
    fi

    grep -o '"dolt_database"[[:space:]]*:[[:space:]]*"[^"]*"' "$meta_file" 2>/dev/null |         sed 's/.*"dolt_database"[[:space:]]*:[[:space:]]*"//;s/"//' || true
}

read_metadata_string_field() {
    local meta_file="$1" key="$2"
    [ -f "$meta_file" ] || return 0

    if command -v jq >/dev/null 2>&1; then
        jq -r --arg key "$key" '.[$key] // empty' "$meta_file" 2>/dev/null || true
        return 0
    fi

    grep -o "\"$key\"[[:space:]]*:[[:space:]]*\"[^\"]*\"" "$meta_file" 2>/dev/null |
        sed "s/.*\"$key\"[[:space:]]*:[[:space:]]*\"//;s/\"//" || true
}

metadata_is_doltlite() {
    local meta_file="$1"
    [ "$(read_metadata_string_field "$meta_file" backend)" = "doltlite" ] || [ "$(read_metadata_string_field "$meta_file" database)" = "doltlite" ]
}

scope_backend_is_dolt() {
    # dolt.mode belongs to the Dolt backend namespace. Scope metadata is the
    # strongest persisted backend signal; fall back to the process backend for
    # fresh scopes whose metadata has not been emitted yet. Unknown backends
    # fail closed so a stale Dolt marker cannot redirect another provider.
    local scope="$1" metadata_backend metadata_database configured_backend
    metadata_backend="$(read_metadata_string_field "$scope/.beads/metadata.json" backend)"
    metadata_backend="$(normalize_dolt_mode "$metadata_backend")"
    if [ -n "$metadata_backend" ]; then
        [ "$metadata_backend" = "dolt" ]
        return $?
    fi
    metadata_database="$(read_metadata_string_field "$scope/.beads/metadata.json" database)"
    metadata_database="$(normalize_dolt_mode "$metadata_database")"
    case "$metadata_database" in
        doltlite) return 1 ;;
        dolt) return 0 ;;
    esac
    configured_backend="${GC_BEADS_BACKEND:-${BEADS_BACKEND:-dolt}}"
    configured_backend="$(normalize_dolt_mode "$configured_backend")"
    case "$configured_backend" in
        ""|dolt) return 0 ;;
        *) return 1 ;;
    esac
}

# beads_config_value <config.yaml> <section.field> prints a two-part dotted
# bd config key's value in either spelling bd reads: the flat top-level
# `section.field: v` gc writes, or the nested `section:` / `  field: v` that
# bd >= 1.3.1 writes on `bd config set`. The flat spelling wins when both are
# present, as it does in viper. Trailing comments and surrounding quotes are
# stripped; an absent file or key prints nothing. Mirrors findConfigValue in
# internal/beads/contract/files.go.
beads_config_value() {
    [ -f "$1" ] || return 0
    awk -v key="$2" '
        function clean(v) {
            sub(/^[[:space:]]+/, "", v)
            if (v ~ /^#/) v = ""
            sub(/[[:space:]]+#.*$/, "", v)
            sub(/[[:space:]]+$/, "", v)
            if (v ~ /^".*"$/ || v ~ /^\047.*\047$/) v = substr(v, 2, length(v) - 2)
            return v
        }
        BEGIN {
            dot = index(key, ".")
            section = substr(key, 1, dot - 1)
            field = substr(key, dot + 1)
        }
        { sub(/\r$/, "") }
        /^[[:space:]]*(#.*)?$/ { next }
        /^[^[:space:]]/ {
            in_section = 0
            child_indent = -1
            if (!flat_seen && index($0, key ":") == 1) {
                flat_seen = 1
                flat = clean(substr($0, length(key) + 2))
            }
            if (index($0, section ":") == 1 && clean(substr($0, length(section) + 2)) == "") in_section = 1
            next
        }
        in_section {
            match($0, /^[[:space:]]+/)
            if (child_indent < 0) child_indent = RLENGTH
            if (RLENGTH == child_indent && nested == "" && index(substr($0, RLENGTH + 1), field ":") == 1)
                nested = clean(substr($0, RLENGTH + length(field) + 2))
        }
        END {
            if (flat_seen) print flat
            else if (nested != "") print nested
        }
    ' "$1"
}

scope_is_proxied() {
    # Persisted scope markers are authoritative. Ambient proxy mode is only a
    # fallback for an otherwise-unmarked scope and must not override an
    # explicit direct-server binding.
    scope_backend_is_dolt "$1" || return 1
    local metadata_mode config_mode normalized_mode
    metadata_mode="$(normalize_dolt_mode "$(read_metadata_string_field "$1/.beads/metadata.json" dolt_mode)")"
    if [ -n "$metadata_mode" ]; then
        [ "$metadata_mode" = "proxied-server" ] && return 0
        return 1
    fi
    # config.yaml is a legacy compatibility input for the direct/server shapes
    # only. bd records the proxied binding in metadata.json and writes no
    # dolt.mode of its own, so a "proxied-server" here is drift and must not
    # move a scope onto the proxy path.
    if [ -f "$1/.beads/config.yaml" ]; then
        config_mode=$(beads_config_value "$1/.beads/config.yaml" dolt.mode)
        normalized_mode=$(normalize_dolt_mode "$config_mode")
        if [ -n "$normalized_mode" ]; then
            return 1
        fi
    fi
    [ "${BEADS_DOLT_PROXIED_SERVER:-}" = "1" ] && return 0
    return 1
}

write_doltlite_metadata() {
    local dir="$1" database="$2" metadata_path tmp project_id
    metadata_path="$dir/.beads/metadata.json"
    mkdir -p "$dir/.beads"
    project_id=$(read_metadata_string_field "$metadata_path" project_id)
    if [ -z "$project_id" ]; then
        project_id="$(basename "$dir")"
    fi
    tmp="$metadata_path.tmp.$$"
    cat > "$tmp" <<EOF
{
  "backend": "doltlite",
  "database": "doltlite",
  "dolt_database": "$database",
  "project_id": "$project_id"
}
EOF
    chmod 600 "$tmp"
    mv "$tmp" "$metadata_path"
}

ensure_doltlite_schema() {
    local db_path="$1" db_dir
    db_dir="${db_path%/*}"
    mkdir -p "$db_dir"
    command -v sqlite3 >/dev/null 2>&1 || die "sqlite3 is required to initialize doltlite beads"

    sqlite3 "$db_path" <<'SQL' || die "failed to initialize doltlite database schema"
CREATE TABLE IF NOT EXISTS config (
  "key" TEXT PRIMARY KEY,
  value TEXT
);
CREATE TABLE IF NOT EXISTS issues (
  id TEXT PRIMARY KEY,
  title TEXT,
  status TEXT,
  issue_type TEXT,
  priority INTEGER,
  created_at TEXT,
  updated_at TEXT,
  assignee TEXT,
  description TEXT,
  design TEXT,
  acceptance_criteria TEXT,
  notes TEXT,
  metadata TEXT
);
CREATE TABLE IF NOT EXISTS wisps (
  id TEXT PRIMARY KEY,
  title TEXT,
  status TEXT,
  issue_type TEXT,
  priority INTEGER,
  created_at TEXT,
  updated_at TEXT,
  assignee TEXT,
  description TEXT,
  design TEXT,
  acceptance_criteria TEXT,
  notes TEXT,
  metadata TEXT
);
CREATE TABLE IF NOT EXISTS labels (
  issue_id TEXT,
  label TEXT
);
CREATE TABLE IF NOT EXISTS wisp_labels (
  issue_id TEXT,
  label TEXT
);
CREATE TABLE IF NOT EXISTS dependencies (
  issue_id TEXT,
  depends_on_id TEXT,
  depends_on_issue_id TEXT,
  depends_on_wisp_id TEXT,
  depends_on_external TEXT,
  type TEXT
);
CREATE TABLE IF NOT EXISTS wisp_dependencies (
  issue_id TEXT,
  depends_on_id TEXT,
  depends_on_issue_id TEXT,
  depends_on_wisp_id TEXT,
  depends_on_external TEXT,
  type TEXT
);
SQL
    chmod 600 "$db_path" 2>/dev/null || true
}

identity_toml_present() {
    local dir="$1"
    [ -f "$dir/.beads/identity.toml" ]
}

ensure_project_identity() {
    local dir="$1" meta_file gc_bin dolt_database host
    meta_file="$dir/.beads/metadata.json"
    gc_bin=$(resolve_gc_helper_bin)
    if [ -z "$gc_bin" ]; then
        return 0
    fi
    dolt_database=$(read_existing_dolt_database "$meta_file")
    if [ -z "$dolt_database" ]; then
        return 0
    fi
    set -- --city "$GC_CITY_PATH" --metadata "$meta_file"
    if [ "${GC_BEADS_PROVIDER_OWNED:-}" != "1" ] || {
        [ "${GC_BEADS_TRANSPORT:-}" = "direct" ] &&
            [ "${GC_BEADS_TARGET:-}" = "external" ] &&
            [ -z "${BEADS_DOLT_SERVER_SOCKET:-}" ] && [ -n "$DOLT_PORT" ];
    }; then
        # Managed init already resolved DOLT_PORT from gc's runtime layout,
        # and direct/external TCP init has the endpoint bd just used. Keep
        # forwarding those explicit endpoints. Provider-owned local init and
        # socket-backed init (BEADS_DOLT_SERVER_SOCKET takes precedence over
        # any inherited TCP port) reconcile from the binding bd persisted.
        if [ "${GC_BEADS_PROVIDER_OWNED:-}" = "1" ] &&
            [ "${GC_BEADS_TRANSPORT:-}" = "direct" ] &&
            [ "${GC_BEADS_TARGET:-}" = "external" ] &&
            [ -z "${BEADS_DOLT_SERVER_SOCKET:-}" ]; then
            # Reuse the exact host bd received at init. connect_host folds
            # loopback IPv6 into IPv4 for gc-managed local servers, but an
            # external binding may be IPv6-only.
            host="${GC_DOLT_HOST:-$DOLT_HOST}"
        else
            host=$(connect_host)
        fi
        set -- "$@" --host "$host" --port "$DOLT_PORT"
    fi
    set -- "$@" --user "$DOLT_USER" --database "$dolt_database"
    "$gc_bin" dolt-state ensure-project-id "$@" >/dev/null \
        || die "failed to ensure project identity for $dir"
}

ensure_bd_runtime_issue_prefix() {
    local db="$1"
    local prefix="$2"
    ensure_bd_runtime_config_value "$db" "issue_prefix" "$prefix"
}

# gc_custom_types prints the bd custom bead types Gas City requires, as the CSV
# bd's types.custom config takes. Custom bead types were extracted from beads
# core in v0.46.0. "convergence" is required because gc's convergence handler
# creates beads with that type; "step" is required for non-root formula step
# beads (#1039). Must match doctor.RequiredCustomTypes.
# GC_BEADS_CUSTOM_TYPES overrides the default SDK set.
gc_custom_types() {
    printf '%s\n' "${GC_BEADS_CUSTOM_TYPES:-molecule,convoy,message,event,gate,merge-request,agent,role,rig,session,spec,convergence,step,startup-health-episode,op,stalled-bead-episode}"
}

valid_custom_types_value() {
    local types="$1" old_ifs typ
    [ -n "$types" ] || return 1
    old_ifs=$IFS
    IFS=','
    for typ in $types; do
        [ -n "$typ" ] || { IFS=$old_ifs; return 1; }
        valid_sql_name "$typ" || { IFS=$old_ifs; return 1; }
    done
    IFS=$old_ifs
    return 0
}

# ensure_bd_runtime_custom_types registers GC's custom bead types with bd's
# runtime SQL state, in raw SQL only (ga-5mym: no `bd config set` inside the
# provider op timeout).
#
# bd validates a bead type against the normalized custom_types table first and
# falls back to the config row's types.custom only when that table is empty;
# .beads/config.yaml is invisible to the native (library) store. So:
#
#   - The config row is MERGED, never overwritten: every missing GC type is
#     appended and every existing entry, operator extras included, is kept.
#     A JSON-array row (bd config set's form) is normalized to CSV first so
#     the append stays well-formed.
#   - When custom_types is non-empty, the GC types are INSERT IGNOREd into it.
#     This is what heals an upgraded store whose table an older bd populated
#     with an older GC list: the row alone never reaches the validator then
#     (#6495). An empty table is left alone -- bd still validates against the
#     row, and its backfill copies the row in later. A missing table (a schema
#     older than bd's custom_types migration) is likewise left to bd.
#   - Against a remote Dolt server GC does not own the table, so it only
#     warns about required types missing from it and points at `gc doctor`.
#     The row merge still happens there, as the row write always has, but it
#     can no longer narrow the list.
ensure_bd_runtime_custom_types() {
    local db="$1"
    local types="$2"
    local old_ifs typ row_sql table_sql req_sql output tables_changed missing
    [ -n "$db" ] || return 0
    [ -n "$types" ] || return 0
    valid_sql_name "$db" || die "invalid dolt database name: $db"
    validate_bd_runtime_config_value "types.custom" "$types"

    row_sql="USE \`$db\`; INSERT INTO config (\`key\`, value) VALUES ('types.custom', '$types') ON DUPLICATE KEY UPDATE value = value; UPDATE config SET value = REPLACE(REPLACE(REPLACE(REPLACE(value, '[', ''), ']', ''), '\"', ''), ' ', '') WHERE \`key\` = 'types.custom' AND TRIM(value) LIKE '[%';"
    req_sql=""
    old_ifs=$IFS
    IFS=','
    for typ in $types; do
        row_sql="$row_sql UPDATE config SET value = IF(TRIM(value) = '', '$typ', CONCAT(value, ',$typ')) WHERE \`key\` = 'types.custom' AND FIND_IN_SET('$typ', REPLACE(value, ' ', '')) = 0;"
        if [ -z "$req_sql" ]; then
            req_sql="SELECT '$typ' AS n"
        else
            req_sql="$req_sql UNION ALL SELECT '$typ'"
        fi
    done
    IFS=$old_ifs

    server_sql_retry "$row_sql" >/dev/null || die "failed to set bd runtime types.custom for $db"

    tables_changed=config
    if is_remote; then
        # Read-only on a server GC does not own: report, never write.
        output=$(server_sql "USE \`$db\`; SELECT CONCAT('gc-missing-custom-types:', COALESCE(GROUP_CONCAT(n), '')) AS r FROM ($req_sql) req WHERE EXISTS (SELECT 1 FROM custom_types) AND n NOT IN (SELECT name FROM custom_types)" 2>&1) || output=""
        missing=$(printf '%s\n' "$output" | sed -n 's/.*gc-missing-custom-types:\([A-Za-z0-9_,-]*\).*/\1/p' | head -n 1)
        if [ -n "$missing" ]; then
            echo "warning: bd custom_types table for $db on external Dolt server is missing required types ($missing); bd will reject beads of those types. Run \`gc doctor\` and, if custom-types fails, \`gc doctor --fix\`." >&2
        fi
    else
        table_sql="USE \`$db\`; INSERT IGNORE INTO custom_types (name) SELECT n FROM ($req_sql) req WHERE EXISTS (SELECT 1 FROM custom_types)"
        if output=$(server_sql_retry "$table_sql" 2>&1); then
            tables_changed="config custom_types"
        else
            case "$output" in
                *"table not found"*) ;;
                *) echo "warning: failed to register required types in bd custom_types table for $db; bd may reject GC bead types until \`gc doctor --fix\` runs: $output" >&2 ;;
            esac
        fi
    fi
    # shellcheck disable=SC2086 # tables_changed is a word list of table names.
    commit_bd_runtime_config "$db" "types.custom" $tables_changed
}

validate_bd_runtime_config_value() {
    local key="$1"
    local value="$2"
    [ -n "$value" ] || return 0
    case "$key" in
        issue_prefix)
            valid_sql_name "$value" || die "invalid beads prefix: $value"
            ;;
        types.custom)
            valid_custom_types_value "$value" || die "invalid custom bead types: $value"
            ;;
        *)
            die "unsupported bd runtime config key: $key"
            ;;
    esac
}

ensure_bd_runtime_config_value() {
    local db="$1"
    local key="$2"
    local value="$3"
    [ -n "$db" ] || return 0
    [ -n "$value" ] || return 0
    valid_sql_name "$db" || die "invalid dolt database name: $db"
    validate_bd_runtime_config_value "$key" "$value"

    # bd v1.0.3 rejects `bd config set issue_prefix`; GC still needs raw
    # bd commands to see GC's config in the DB-backed config table.
    server_sql_retry "USE \`$db\`; INSERT INTO config (\`key\`, value) VALUES ('$key', '$value') ON DUPLICATE KEY UPDATE value = VALUES(value)" >/dev/null || die "failed to set bd runtime $key for $db"
    commit_bd_runtime_config "$db" "$key"
}

# commit_bd_runtime_config commits the config row written above. Without it the
# row lives in the Dolt working set forever: `config` is not registered in
# dolt_ignore, so the database stays permanently dirty. That is not cosmetic.
#
#   - beads refuses to run a schema migration that alters a table holding
#     pre-existing uncommitted changes. Migration 0030 already issues
#     `DELETE FROM config`, so the next migration touching `config` blocks
#     every database GC provisioned. Its documented recovery, `bd dolt commit`,
#     cannot run against an external Dolt server -- gastownhall/beads#4566
#     fixed that deadlock for embedded mode only -- so there is no in-band way
#     out short of hand-committing over a raw SQL connection.
#   - A table that lives only in the working set is later swept into an
#     unrelated `DOLT_COMMIT -Am`, drifting the database hash and quarantining
#     GC for that database (the same hazard the read-only probe table is
#     registered in dolt_ignore to avoid).
#
# Staging is scoped to the tables GC wrote (`config`, plus `custom_types` for
# the custom-types writer): a blanket DOLT_ADD('.') would sweep
# whatever else happens to be dirty into GC's commit, which is the hash-drift
# failure above rather than a fix for it.
#
# Fail-open: the value itself is already written, so a commit failure leaves
# the pre-existing (dirty but functional) state rather than breaking
# provisioning -- notably on a read-only replica. It is always reported, never
# swallowed, so the operator knows the working set needs attention.
#
# Extra arguments name the tables the caller wrote (default: config). The
# custom-types writer also stages custom_types, and only when it actually wrote
# it: DOLT_ADD of a table the schema does not have yet is an error.
commit_bd_runtime_config() {
    local db="$1"
    local key="$2"
    local output tbl add_args
    [ -n "$db" ] || return 0
    if [ "$#" -ge 2 ]; then shift 2; else set --; fi
    [ "$#" -gt 0 ] || set -- config
    add_args=""
    for tbl in "$@"; do
        valid_sql_name "$tbl" || continue
        if [ -z "$add_args" ]; then
            add_args="'$tbl'"
        else
            add_args="$add_args, '$tbl'"
        fi
    done
    output=$(server_sql "USE \`$db\`; CALL DOLT_ADD($add_args); CALL DOLT_COMMIT('-m', 'gc: record beads runtime config', '--author', 'gascity-builder <builder@gascity.local>')" 2>&1) && return 0
    # An idempotent re-run has nothing to commit; that is success, not failure.
    case "$output" in
        *"nothing to commit"*|*"no changes added to commit"*|*"No changes"*) return 0 ;;
    esac
    echo "warning: failed to commit bd runtime $key for $db; the Dolt working set is left dirty and a future beads schema migration touching config will refuse to run: $output" >&2
    return 0
}

ensure_doltlite_runtime_config_value() {
    local db_path="$1"
    local key="$2"
    local value="$3"
    local key_sql value_sql
    [ -n "$db_path" ] || return 0
    [ -n "$value" ] || return 0
    [ -f "$db_path" ] || die "missing doltlite database: $db_path"
    command -v sqlite3 >/dev/null 2>&1 || die "sqlite3 is required to configure doltlite runtime state"
    validate_bd_runtime_config_value "$key" "$value"

    key_sql=$(printf '%s' "$key" | sed "s/'/''/g")
    value_sql=$(printf '%s' "$value" | sed "s/'/''/g")
    sqlite3 "$db_path" <<SQL ||
.parameter init
.parameter set @gc_config_key '$key_sql'
.parameter set @gc_config_value '$value_sql'
REPLACE INTO config ("key", value) VALUES (@gc_config_key, @gc_config_value);
SQL
        die "failed to set doltlite runtime $key for $db_path"
}

ensure_doltlite_runtime_issue_prefix() {
    local db_path="$1"
    local prefix="$2"
    ensure_doltlite_runtime_config_value "$db_path" "issue_prefix" "$prefix"
}

ensure_doltlite_runtime_custom_types() {
    local db_path="$1"
    local types="$2"
    ensure_doltlite_runtime_config_value "$db_path" "types.custom" "$types"
}

# bd_runtime_schema_state answers three ways, and every caller that would
# force a re-initialization on the answer must honour all three:
#   0  the pinned database carries a bd schema (the probe query answered)
#   1  it does not (dolt reported the config table missing)
#   2  unknown: the probe itself failed (server not answering, database not
#      selectable, timeout). Its output is left in BD_SCHEMA_PROBE_ERROR.
# The bare yes/no this replaced collapsed 2 into 1. Under CI load a transient
# probe failure then forced `bd init --force` onto a live database whose
# schema was complete and committed (dolt_log showed migration 0066 applied)
# with bd's ordinary uncommitted counters in the working set; bd's guard
# refused, and the init died on "pending ignored schema migrations alter
# pre-existing dirty tables: child_counters" (see dump_bd_init_forensics).
BD_SCHEMA_PROBE_ERROR=""
bd_runtime_schema_state() {
    local db="$1"
    local out
    BD_SCHEMA_PROBE_ERROR=""
    if [ -z "$db" ]; then
        BD_SCHEMA_PROBE_ERROR="no database name"
        return 2
    fi
    if ! valid_sql_name "$db"; then
        BD_SCHEMA_PROBE_ERROR="invalid database name"
        return 2
    fi
    if out=$(server_sql "USE \`$db\`; SELECT 1 FROM config LIMIT 1" 2>&1); then
        return 0
    fi
    case "$out" in
        *"table not found: config"*) return 1 ;;
    esac
    BD_SCHEMA_PROBE_ERROR="$out"
    return 2
}

# server_sql_scalar runs a single-column, single-row query and prints the
# cell, whatever dolt prints around the table (the old-version notice goes to
# stdout on some builds, so "line 4 of the output" is not the value).
server_sql_scalar() {
    local out
    out=$(server_sql "$1" 2>/dev/null) || return 1
    printf '%s\n' "$out" | grep -E '^\| ' | grep -vE '^\| *[A-Za-z_(*)]+ *\|$' | tail -1 | sed -E 's/^\| *//; s/ *\|$//'
}

# acquire_init_lock takes op_init's cross-process advisory lock for database
# $1 (see GC_DOLT_INIT_LOCK_DIR above) on FD 8, in mode $2: "shared" for a
# step that runs bd migrations, "exclusive" for a step that discards state
# (the interrupted-bootstrap reset, a forced reinit). Migrations never queue
# behind one another, as they never did before the lock existed, but a
# destructive step waits until no migration is in flight and keeps new ones
# out until it is done, so it never lands on another process's half-applied
# migration step. Held until release_init_lock or process exit. The lock
# belongs to the open file, not to this process, so every bd command run
# while it is held closes FD 8 (`8>&-`): a bd that kept a copy, or anything
# that bd started, would hold the lock for as long as it ran. A hold at
# least as strong as the one asked for is kept as is, which lets the heal
# carry its exclusive hold through the migration step that follows it; a
# shared hold asked to become exclusive is dropped and re-taken, so callers
# re-check what they guard once this returns. Callers check FLOCK_AVAILABLE
# first. A process only ever locks one database (op_init pins a single
# $dolt_database): a held lock is matched by mode alone, whatever database
# it was taken for.
INIT_LOCK_HELD=""
acquire_init_lock() {
    local db="$1" mode="$2" mode_flag open_err
    case "$INIT_LOCK_HELD:$mode" in
        exclusive:*|shared:shared) return 0 ;;
    esac
    case "$mode" in
        shared) mode_flag=-s ;;
        exclusive) mode_flag=-x ;;
        *) die "acquire_init_lock: unknown lock mode '$mode'" ;;
    esac
    [ -n "$INIT_LOCK_DIR" ] || INIT_LOCK_DIR="/tmp/gc-beads-bd-init-locks-$(id -u)"
    local init_lock_file="$INIT_LOCK_DIR/$db.lock"
    case "$INIT_LOCK_TIMEOUT_MS" in
        ''|*[!0-9]*) INIT_LOCK_TIMEOUT_MS=60000 ;;
    esac
    local init_lock_timeout_s=$((INIT_LOCK_TIMEOUT_MS / 1000))
    # A failed redirection on exec, a special builtin, exits a POSIX shell
    # outright, even inside an `if`, leaving only the shell's bare error. So
    # the open is tried first on `true`, a regular builtin whose failed
    # redirection is an ordinary error, in the append mode FD 8 then uses.
    if ! open_err=$({ mkdir -p "$INIT_LOCK_DIR" && true >>"$init_lock_file"; } 2>&1); then
        die "could not open init lock for database '$db' ($init_lock_file): $open_err; set GC_DOLT_INIT_LOCK_DIR to a directory this user can write to."
    fi
    exec 8>>"$init_lock_file"
    # util-linux flock reads -w 0 as "do not wait", but the macOS port
    # (brew install flock) refuses a timeout of zero, so a budget under a
    # second asks for that with -n, which both read the same way.
    if [ "$init_lock_timeout_s" -gt 0 ]; then
        flock "$mode_flag" -w "$init_lock_timeout_s" 8
    else
        flock "$mode_flag" -n 8
    fi || die "could not acquire init lock for database '$db' ($init_lock_file) within ${init_lock_timeout_s}s; a concurrent initializer may be stuck. inspect the store with 'bd dolt status' before retrying, or raise GC_DOLT_INIT_LOCK_TIMEOUT_MS."
    INIT_LOCK_HELD="$mode"
}

# release_init_lock drops the lock acquire_init_lock took, if any.
release_init_lock() {
    [ -n "$INIT_LOCK_HELD" ] || return 0
    exec 8>&-
    INIT_LOCK_HELD=""
}

# bd_bootstrap_interrupted reports whether the pinned database looks like a
# bootstrap that died between a migration's DDL and its per-step commit:
# uncommitted table changes in the working set and no user data at all
# (issues absent or empty). bd recognises exactly this state and heals it
# with a one-shot DOLT_RESET('--hard'), but only in the process whose own
# CREATE DATABASE made the database (gastownhall/beads#5012, #5042). This
# script creates the database before bd ever connects (bd refuses to init a
# pre-seeded server-mode scope whose database is missing), so that authority
# never arms for a gc-managed database and the same rule has to live here.
# Seen on CI 2026-09-02: migration 0049's ALTERs on issues/comments left
# dirty, every later open refused with "pending schema migrations alter
# pre-existing dirty tables: comments, issues", and the previous readiness
# probe (config table present) even reported the half-migrated database as
# ready. The zero-issues check is the whole safety argument: a database with
# user rows is never reset here, whatever its working set holds. Every probe
# answers three ways, and only a definite answer can license the reset: a
# probe that fails for any reason other than the one it is asking about
# leaves the database's contents unknown, and unknown never resets.
bd_bootstrap_interrupted() {
    local db="$1" dirty status_tables issues issues_probe
    valid_sql_name "$db" || return 1
    dirty=$(server_sql_scalar "USE \`$db\`; SELECT COUNT(*) FROM dolt_status" | tr -dc '0-9')
    [ -n "$dirty" ] && [ "$dirty" -gt 0 ] || return 1
    # bd's SetConfig/SetMetadata land in the working set and are only
    # committed by a later write's DOLT_COMMIT; a user's `bd config set` on a
    # scope that has no issues yet is therefore uncommitted but NOT a
    # bootstrap remnant. A dirty config or metadata table disqualifies the
    # reset: this script's own runtime-config writes are committed
    # (record_bd_runtime_config), so on a genuinely interrupted bootstrap
    # neither table is dirty. An unreadable table list cannot show that
    # either, so it disqualifies the reset too.
    status_tables=$(server_sql "USE \`$db\`; SELECT table_name FROM dolt_status" 2>/dev/null) || return 1
    if printf '%s\n' "$status_tables" | grep -qE '^\| *(config|metadata) *\|'; then
        return 1
    fi
    # Only dolt's explicit "table not found" licenses treating issues as
    # absent; any other failure of this probe says nothing about its rows.
    if issues_probe=$(server_sql "USE \`$db\`; SELECT 1 FROM issues LIMIT 1" 2>&1); then
        issues=$(server_sql_scalar "USE \`$db\`; SELECT COUNT(*) FROM issues" | tr -dc '0-9')
        [ "${issues:-1}" = "0" ] || return 1
    else
        case "$issues_probe" in
            *"table not found: issues"*) ;;
            *) return 1 ;;
        esac
    fi
    return 0
}

# heal_interrupted_bootstrap discards the working set of a database that
# bd_bootstrap_interrupted matches, so the following bd open can re-run the
# interrupted migration step instead of refusing. That signature is also
# exactly what a CONCURRENT initializer looks like between one migration
# step's DDL and its commit, so the reset only ever happens under the
# exclusive init lock, after re-checking once it is held (every migration
# that was in flight has committed, or its process has died, by the time the
# lock is granted), and the lock stays held through the migration step that
# follows, which releases it. Prints what it did: this is a destructive step,
# gated on the database holding no issues. A reset is recorded in
# INIT_HEALED_BOOTSTRAP: the migration step re-runs the migrations the reset
# discarded, which makes this init the database's bootstrap
# (init_bootstraps_database).
INIT_HEALED_BOOTSTRAP=false
heal_interrupted_bootstrap() {
    local db="$1"
    bd_bootstrap_interrupted "$db" || return 0
    if [ "$FLOCK_AVAILABLE" != true ]; then
        die "database '$db' looks like an interrupted bd bootstrap, but flock is required to safely reset it (data-safety): the same signature is what a concurrent initializer looks like mid-migration, and without flock that initializer cannot be excluded. Install: brew install flock (macOS) or apt install util-linux (Linux)"
    fi
    acquire_init_lock "$db" exclusive
    bd_bootstrap_interrupted "$db" || return 0
    echo "warning: database '$db' holds an interrupted bd bootstrap (uncommitted schema changes, no issues); discarding its working set and re-running migrations" >&2
    server_sql "USE \`$db\`; CALL DOLT_RESET('--hard')" >/dev/null 2>&1 \
        || die "failed to reset the interrupted bootstrap working set of database '$db'"
    INIT_HEALED_BOOTSTRAP=true
}

# init_bootstraps_database reports whether this init is bootstrapping the
# database it pinned, the only kind of database gc runs `bd migrate schema`
# on (see finish_bd_schema_migrations): this init's ensure_database_registered
# created it, so creating it was consent for its schema, or
# heal_interrupted_bootstrap just reset an interrupted bootstrap of it, whose
# discarded migrations the step re-runs. Any other database already existed
# on its server before this init, and clients gc cannot see may depend on it.
init_bootstraps_database() {
    [ "$INIT_CREATED_DATABASE" = true ] || [ "$INIT_HEALED_BOOTSTRAP" = true ]
}

# finish_bd_schema_migrations completes the schema of a database this init is
# bootstrapping, and leaves every other database at the schema it has.
#
# `bd migrate schema` is bd's explicit consent to a one-way migration: since
# bd 1.3.0 for a database on a shared server (gastownhall/beads#5920), and in
# bd releases that carry bd's migration-consent gate for every existing
# database (gastownhall/beads#5764). Migrating promotes the schema for every
# client of the database at once, and a bd built for the older schema then
# refuses the database. Whether every client is ready is an operator's call,
# so gc makes it only for a database it is bootstrapping
# (init_bootstraps_database): one this init created, or an interrupted
# bootstrap this init just reset. Every other database keeps its schema and
# init carries on: gc start, gc reload and gc doctor name a database whose
# schema differs from the one the beads library linked into gc expects, with
# the command an operator runs.
# That includes a database whose bootstrap was interrupted and left clean,
# which an earlier init created: nothing here can tell it from a database that
# clients have been using all along.
#
# For a database being bootstrapped this completes a schema that is clean but
# behind (the state a healed bootstrap is in): bd's store open applies pending
# migrations, and `bd migrate schema` is the idempotent entry point for exactly
# that. The migration runs under the shared init lock: while a step is in
# flight this database looks like an interrupted bootstrap, and only the lock
# keeps a concurrent initializer's heal from resetting it. Without flock no
# heal can run at all, so there is nothing to exclude.
#
# `bd migrate schema` arrived in bd 1.0.5. An older bd's `migrate` has no
# subcommands: it would take `schema` as an ignored argument and run the bare
# metadata and repo-id migration, which this path must not run. That bd
# applies pending migrations when it next opens the store for a write, so the
# step is skipped on a bd that reports an older version. Every other bd runs
# it, one whose version cannot be read included: every bd old enough to lack
# the step reports a version this reads. A skipped step still drops the hold
# a heal left.
#
# What bd reports the step did goes to stderr instead of being dropped.
finish_bd_schema_migrations() {
    local dir="$1" db="$2" out bd_version
    if ! init_bootstraps_database; then
        # A heal that re-checked under its exclusive hold and found nothing
        # to reset leaves that hold behind; drop it here, as the step would.
        release_init_lock
        return 0
    fi
    bd_version=$(bd_version_number 8>&-)
    case "$bd_version" in
        0.* | v0.* | 1.0.[0-4] | v1.0.[0-4] | 1.0.[0-4][-+]* | v1.0.[0-4][-+]*)
            echo "warning: bd ${bd_version} predates 'bd migrate schema' (bd 1.0.5); any pending schema migrations for '$db' are left to bd's next write" >&2
            release_init_lock
            return 0
            ;;
    esac
    if [ "$FLOCK_AVAILABLE" = true ]; then
        acquire_init_lock "$db" shared
    fi
    if ! out=$(run_bd_pinned "$dir" migrate schema --quiet 8>&- 2>&1); then
        # A remote-backed scope refuses unattended migration by design (bd's
        # remote-migrate gate, #4259): that is an operator decision, not a
        # broken bootstrap, and this ready path ran no bd command at all
        # before the heal existed. Report it and carry on; the scope stays
        # usable at its current schema and bd says what to do next. Match the
        # gate's own messages (RemoteMigrateGateError), not any failure that
        # happens to mention a remote and a migration: the auto-apply refusal,
        # and the "refusing to migrate" one for a remote that is already
        # migrated or whose schema has forked.
        case "$out" in
            *"refusing to auto-apply "*" to a remote-backed database"*|*"refusing to migrate a remote-backed database"*)
                echo "warning: pending bd schema migrations for '$db' were not applied (remote-backed scope; see bd's message below)" >&2
                printf '%s\n' "$out" >&2
                release_init_lock
                return 0
                ;;
        esac
        printf '%s\n' "$out" >&2
        die "failed to complete bd schema migrations for database '$db'"
    fi
    if [ -n "$out" ]; then
        printf '%s\n' "$out" >&2
    fi
    release_init_lock
}

# bd_runtime_schema_ready is the read-only view: true only when the schema is
# known to be present. Callers that decide to FORCE on a negative answer must
# use probe_schema_state_or_die instead, which never lets "unknown" pass for
# "missing". It runs the same probe as bd_runtime_schema_state's 0 answer
# rather than calling it, so it stays self-contained for the tests that lift
# it into a harness on its own.
bd_runtime_schema_ready() {
    local db="$1"
    [ -n "$db" ] || return 1
    valid_sql_name "$db" || return 1
    server_sql "USE \`$db\`; SELECT 1 FROM config LIMIT 1" >/dev/null 2>&1
}

# probe_schema_state_or_die returns 0 (schema present) or 1 (schema missing),
# retrying an unknown answer a few times, and refuses to go on when it stays
# unknown: forcing a re-initialization onto a database nobody could inspect is
# the same data-safety failure the unreachable-server check refuses.
probe_schema_state_or_die() {
    local db="$1"
    local attempt=0
    local state
    while :; do
        # `|| state=$?` rather than a bare call followed by `$?`: the script
        # runs under set -e, and a bare non-zero return aborts it unless the
        # enclosing function happens to be called inside a condition.
        state=0
        bd_runtime_schema_state "$db" || state=$?
        if [ "$state" -ne 2 ]; then
            return "$state"
        fi
        attempt=$((attempt + 1))
        if [ "$attempt" -ge 3 ]; then
            break
        fi
        sleep 1
    done
    die "cannot tell whether database '$db' already carries a bd schema (probe failed: ${BD_SCHEMA_PROBE_ERROR:-no output}); refusing to force-reinitialize (data-safety). retry once the Dolt server answers"
}

# server_reachable reports whether the managed Dolt server answers a
# trivial query. Used to distinguish a transient connection failure
# (port drift, an exclusive lock held by a stale dolt, a slow server
# start) from a genuinely missing schema/registration before deciding to
# force a destructive reinit. server_sql carries the connect target, so
# this stays in lockstep with bd_runtime_schema_ready / ensure_database_registered.
server_reachable() {
    server_sql "SELECT 1" >/dev/null 2>&1
}

# wait_for_bd_runtime_schema waits for bd's schema to become queryable in
# database $1, tracking real migration progress instead of a fixed attempt
# count or total-wait ceiling: each attempt re-reads the schema_migrations
# cursor via bd_runtime_schema_cursor, and both the stall counter and the
# GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS deadline reset whenever the cursor has
# moved since the previous attempt. A slow-but-live concurrent migration
# keeps resetting both and is waited out in full, however long it
# ultimately takes; only a gap with no observed advance -- once it reaches
# STALL_BUDGET consecutive attempts or the settle-timeout cap, whichever
# comes first -- ends the wait early. The prior fixed 8-attempt/~4.5s
# budget measured short against a real 66-migration run (7.19s unloaded,
# worse under a saturated CI host) -- exactly the window that let a racing
# initializer's database read as "missing schema" in ga-e2z1zb. A cursor
# read that fails outright (bd_runtime_schema_cursor returns
# non-numeric/empty) is treated as a stalled attempt rather than progress
# -- there is no evidence of advancement to reset the counters on.
wait_for_bd_runtime_schema() {
    local db="$1"
    local backoff_ms stalls last_cursor cursor cap_ms now deadline
    local stall_budget=8
    [ -n "$db" ] || return 1
    valid_sql_name "$db" || return 1

    cap_ms="${GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS:-120000}"
    case "$cap_ms" in
        ''|*[!0-9]*) cap_ms=120000 ;;
    esac
    now=$(date +%s 2>/dev/null) || now=0
    deadline=$((now + cap_ms / 1000))

    backoff_ms=100
    stalls=0
    last_cursor=""
    while :; do
        if bd_runtime_schema_ready "$db"; then
            return 0
        fi

        cursor=$(bd_runtime_schema_cursor "$db") || cursor=""
        case "$cursor" in
            ''|*[!0-9]*) cursor="" ;;
        esac
        if [ -n "$cursor" ] && [ "$cursor" != "$last_cursor" ]; then
            stalls=0
            last_cursor="$cursor"
            now=$(date +%s 2>/dev/null) || now=0
            deadline=$((now + cap_ms / 1000))
        else
            stalls=$((stalls + 1))
            if [ "$stalls" -ge "$stall_budget" ]; then
                return 1
            fi

            now=$(date +%s 2>/dev/null) || now=0
            if [ "$now" -ge "$deadline" ]; then
                return 1
            fi
        fi

        sleep_ms "$backoff_ms" 2>/dev/null || sleep 1
        if [ "$backoff_ms" -lt 1000 ]; then
            backoff_ms=$((backoff_ms * 2))
            if [ "$backoff_ms" -gt 1000 ]; then
                backoff_ms=1000
            fi
        fi
    done
}

# bd_runtime_bd_table_count prints how many of bd's own tables exist in the
# database. It returns 1 without printing when the query itself fails, so a
# caller can tell "this database is empty" from "the server did not answer" —
# the distinction bd_runtime_schema_ready collapses by design, because a bare
# readiness probe has no reason to care why it came back negative.
#
# The table names below are bd's, listed literally. That is a known ceiling on
# how much the guard protects: if bd renames these or adds others, a populated
# store whose tables all fall outside the list counts 0 and reads as empty, so
# the force-reinit gets authorized again. The failure lands on the behaviour
# that shipped before this guard existed rather than on something worse, and
# widening the list belongs with whatever change renames the tables.
bd_runtime_bd_table_count() {
    local db="$1"
    local host output
    [ -n "$db" ] || return 1
    valid_sql_name "$db" || return 1
    host=$(connect_host)
    output=$(dolt_client "$host" \
        sql -r csv -q "SELECT COUNT(*) AS cnt FROM information_schema.tables WHERE table_schema = '$db' AND table_name IN ('issues', 'comments', 'events', 'dependencies')" 2>/dev/null) || return 1
    # Parse CSV: "cnt\n3\n" — take the last non-empty line, as get_connection_count does.
    echo "$output" | tail -1 | tr -d '[:space:]'
}

# bd_runtime_schema_cursor prints the highest schema_migrations.version value
# recorded in the database, or 0 if the schema_migrations table does not exist
# yet. This is what tells a zero bd_runtime_bd_table_count apart from a
# genuinely fresh (never-initialized) store: a concurrent initializer creates
# schema_migrations and starts advancing its cursor before any of bd's own
# tables (issues, comments, events, dependencies) exist, so a snapshot taken
# in that window reads 0 tables yet is not empty. Returns 1 (printing
# nothing) if either query fails or answers with something unparseable, so a
# caller can tell "no migration in flight" from "could not tell" and treat
# the latter as unknown rather than as zero.
bd_runtime_schema_cursor() {
    local db="$1"
    local host exists_output exists cursor_output cursor
    [ -n "$db" ] || return 1
    valid_sql_name "$db" || return 1
    host=$(connect_host)
    exists_output=$(dolt_client "$host" \
        sql -r csv -q "SELECT COUNT(*) AS cnt FROM information_schema.tables WHERE table_schema = '$db' AND table_name = 'schema_migrations'" 2>/dev/null) || return 1
    exists=$(echo "$exists_output" | tail -1 | tr -d '[:space:]')
    case "$exists" in
        ''|*[!0-9]*) return 1 ;;
    esac
    if [ "$exists" -eq 0 ]; then
        echo 0
        return 0
    fi
    cursor_output=$(dolt_client "$host" \
        sql -r csv -q "SELECT COALESCE(MAX(version), 0) AS cur FROM \`$db\`.schema_migrations" 2>/dev/null) || return 1
    cursor=$(echo "$cursor_output" | tail -1 | tr -d '[:space:]')
    case "$cursor" in
        ''|*[!0-9]*) return 1 ;;
    esac
    echo "$cursor"
}

# bd_runtime_schema_migration_count prints how many rows schema_migrations
# holds, or 0 if the table does not exist yet. bd_runtime_store_holds_bd_tables
# consults this as a third signal, after bd table count and the migration
# cursor both read empty: a parked store -- no bd tables, no in-flight
# migration -- can still carry real migration history left behind by a
# migrator that has since exited, and that history must not be misread as a
# genuinely fresh database (ga-m1qxc8). Returns 1 (printing nothing) on any
# query failure, so a caller can treat "could not tell" as unknown rather
# than as zero.
bd_runtime_schema_migration_count() {
    local db="$1"
    local host exists_output exists count_output count
    [ -n "$db" ] || return 1
    valid_sql_name "$db" || return 1
    host=$(connect_host)
    exists_output=$(dolt_client "$host" \
        sql -r csv -q "SELECT COUNT(*) AS cnt FROM information_schema.tables WHERE table_schema = '$db' AND table_name = 'schema_migrations'" 2>/dev/null) || return 1
    exists=$(echo "$exists_output" | tail -1 | tr -d '[:space:]')
    case "$exists" in
        ''|*[!0-9]*) return 1 ;;
    esac
    if [ "$exists" -eq 0 ]; then
        echo 0
        return 0
    fi
    count_output=$(dolt_client "$host" \
        sql -r csv -q "SELECT COUNT(*) AS cnt FROM \`$db\`.schema_migrations" 2>/dev/null) || return 1
    count=$(echo "$count_output" | tail -1 | tr -d '[:space:]')
    case "$count" in
        ''|*[!0-9]*) return 1 ;;
    esac
    echo "$count"
}

# bd_runtime_store_holds_bd_tables answers whether the database carries bd's own
# tables, which is what decides whether `bd init --force` would create schema or
# migrate over live rows. It has three answers and the call site needs all three:
#
#   0  yes, tables are present. A forced reinit re-runs bd's migrations over the
#      existing working set, and beads refuses to migrate any table holding
#      uncommitted changes (gastownhall/beads#4566), so the reinit aborts city
#      init instead of repairing anything.
#   1  no, the database is genuinely empty: zero bd tables, no schema_migrations
#      cursor in progress, AND no migration history left behind in
#      schema_migrations by a migrator that has since exited. This is the fresh
#      store gc pre-seeds metadata.json for, and reinitializing it is exactly
#      right. Zero bd tables with a nonzero cursor is NOT this case -- it means
#      a concurrent initializer has created schema_migrations and started
#      migrating but hasn't reached bd's own tables yet, and answers 0 here too
#      (see below), never 1. Neither is zero bd tables with a settled (zero)
#      cursor but rows still sitting in schema_migrations -- a parked store a
#      migrator already finished with and exited (ga-m1qxc8) -- for the same
#      reason: real prior state, not a fresh database.
#   2  could not tell, because a query did not answer.
#
# Collapsing 2 into either of the others is the mistake this exists to prevent.
# Folding it into 0 turns an unreadable count into a refusal to initialize a
# fresh city; folding it into 1 re-creates the destructive guess this whole
# guard was added to stop. The same reasoning extends to the cursor and
# migration-row-count reads: either one failing on a zero table count is
# unknown (2), not empty, because there is no way to distinguish "fresh" from
# "settled state the probe just misread" without both answering.
bd_runtime_store_holds_bd_tables() {
    local db="$1"
    local count cursor mig_count
    count=$(bd_runtime_bd_table_count "$db") || return 2
    case "$count" in
        ''|*[!0-9]*) return 2 ;;
    esac
    if [ "$count" -gt 0 ]; then
        return 0
    fi
    cursor=$(bd_runtime_schema_cursor "$db") || return 2
    case "$cursor" in
        ''|*[!0-9]*) return 2 ;;
    esac
    if [ "$cursor" -gt 0 ]; then
        return 0
    fi
    mig_count=$(bd_runtime_schema_migration_count "$db") || return 2
    case "$mig_count" in
        ''|*[!0-9]*) return 2 ;;
    esac
    [ "$mig_count" -gt 0 ]
}

# bd_runtime_reinit_refusal_subject disambiguates the two live states that
# bd_runtime_store_holds_bd_tables collapses into its single "not empty"
# return code (0): bd's own tables are present, or the table count is still
# zero but schema_migrations shows a cursor in flight (a concurrent
# initializer that hasn't reached bd's tables yet). Echoes "tables" or
# "migration" so a caller can choose the refusal message that actually
# matches what is there. Re-queries the table count at the moment of the
# call -- whatever produced the caller's classification is stale by however
# long has passed since.
bd_runtime_reinit_refusal_subject() {
    local db="$1"
    local table_count=""
    table_count=$(bd_runtime_bd_table_count "$db" 2>/dev/null) || table_count=""
    case "$table_count" in
        ''|*[!0-9]*) table_count="" ;;
    esac
    if [ -n "$table_count" ] && [ "$table_count" -gt 0 ]; then
        echo "tables"
    else
        echo "migration"
    fi
}

# --- Robustness Helpers ---

# save_state writes the private provider runtime state atomically (no jq dependency).
save_state() {
    local pid="$1" running="$2" gc_bin
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        "$gc_bin" dolt-state write-provider \
            --file "$STATE_FILE" \
            --pid "$pid" \
            --running "$running" \
            --port "$DOLT_PORT" \
            --data-dir "$DATA_DIR" || die "failed to write provider state via gc helper $gc_bin"
        return 0
    fi
    mkdir -p "$(dirname "$STATE_FILE")"
    local tmp
    tmp=$(mktemp "$STATE_FILE.tmp.XXXXXX")
    printf '{"running":%s,"pid":%s,"port":%s,"data_dir":"%s","started_at":"%s"}\n' \
        "$running" "$pid" "$DOLT_PORT" "$DATA_DIR" \
        "$(date -u +"%Y-%m-%dT%H:%M:%SZ")" > "$tmp"
    mv "$tmp" "$STATE_FILE"
}

# load_state_field extracts a field from the private provider runtime state (no jq dependency).
load_state_field() {
    [ -f "$STATE_FILE" ] || return 0
    local gc_bin
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        "$gc_bin" dolt-state read-provider --file "$STATE_FILE" --field "$1" 2>/dev/null || true
        return 0
    fi
    sed -n 's/.*"'"$1"'"[[:space:]]*:[[:space:]]*"\{0,1\}\([^",}]*\)"\{0,1\}.*/\1/p' "$STATE_FILE" | head -1
}
load_runtime_layout_from_gc() {
    local gc_bin output key value
    gc_bin=$(resolve_gc_helper_bin)
    [ -n "$gc_bin" ] || return 1
    output=$("$gc_bin" dolt-state runtime-layout --city "$GC_CITY_PATH" </dev/null 2>/dev/null) || return 1
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            GC_PACK_STATE_DIR) PACK_STATE_DIR="$value" ;;
            GC_DOLT_DATA_DIR) DATA_DIR="$value" ;;
            GC_DOLT_LOG_FILE) LOG_FILE="$value" ;;
            GC_DOLT_STATE_FILE) STATE_FILE="$value" ;;
            GC_DOLT_PID_FILE) PID_FILE="$value" ;;
            GC_DOLT_LOCK_FILE) LOCK_FILE="$value" ;;
            GC_DOLT_CONFIG_FILE) CONFIG_FILE="$value" ;;
        esac
    done <<EOF
$output
EOF
    [ -n "$PACK_STATE_DIR" ] && [ -n "$DATA_DIR" ] && [ -n "$LOG_FILE" ] && [ -n "$STATE_FILE" ] && [ -n "$PID_FILE" ] && [ -n "$LOCK_FILE" ] && [ -n "$CONFIG_FILE" ]
}

load_managed_process_inspection_from_gc() {
    local gc_bin output key value
    gc_bin=$(resolve_gc_helper_bin)
    [ -n "$gc_bin" ] || return 1
    output=$("$gc_bin" dolt-state inspect-managed --city "$GC_CITY_PATH" --port "$DOLT_PORT" </dev/null 2>/dev/null) || return 1
    GC_MANAGED_PID=""
    GC_MANAGED_OWNED="false"
    GC_MANAGED_DELETED="false"
    GC_PORT_HOLDER_PID=""
    GC_PORT_HOLDER_OWNED="false"
    GC_PORT_HOLDER_DELETED="false"
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            managed_pid)
                [ "$value" != "0" ] && GC_MANAGED_PID="$value"
                ;;
            managed_owned)
                GC_MANAGED_OWNED="$value"
                ;;
            managed_deleted_inodes)
                GC_MANAGED_DELETED="$value"
                ;;
            port_holder_pid)
                [ "$value" != "0" ] && GC_PORT_HOLDER_PID="$value"
                ;;
            port_holder_owned)
                GC_PORT_HOLDER_OWNED="$value"
                ;;
            port_holder_deleted_inodes)
                GC_PORT_HOLDER_DELETED="$value"
                ;;
        esac
    done <<EOF
$output
EOF
    return 0
}

load_probe_managed_from_gc() {
    local gc_bin host output key value status parsed=false
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    GC_PROBE_USED="false"
    GC_PROBE_RUNNING="false"
    GC_PROBE_PORT_HOLDER_PID=""
    GC_PROBE_PORT_HOLDER_OWNED="false"
    GC_PROBE_PORT_HOLDER_DELETED="false"
    GC_PROBE_TCP_REACHABLE="false"
    [ -n "$gc_bin" ] || return 1
    GC_PROBE_USED="true"
    output=$("$gc_bin" dolt-state probe-managed --city "$GC_CITY_PATH" --host "$host" --port "$DOLT_PORT" </dev/null 2>/dev/null)
    status=$?
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            running)
                GC_PROBE_RUNNING="$value"
                parsed=true
                ;;
            port_holder_pid)
                [ "$value" != "0" ] && GC_PROBE_PORT_HOLDER_PID="$value"
                parsed=true
                ;;
            port_holder_owned)
                GC_PROBE_PORT_HOLDER_OWNED="$value"
                parsed=true
                ;;
            port_holder_deleted_inodes)
                GC_PROBE_PORT_HOLDER_DELETED="$value"
                parsed=true
                ;;
            tcp_reachable)
                GC_PROBE_TCP_REACHABLE="$value"
                parsed=true
                ;;
        esac
    done <<EOF
$output
EOF
    if [ "$status" -ne 0 ] && [ "$parsed" != "true" ]; then
        GC_PROBE_USED="false"
        return 1
    fi
    [ "$status" -eq 0 ]
}

load_existing_managed_from_gc() {
    local gc_bin host output key value status parsed=false timeout_ms="${1:-30000}"
    case "$timeout_ms" in
        ''|*[!0-9]*)
            timeout_ms=30000
            ;;
    esac
    if [ "$timeout_ms" -lt 1 ]; then
        timeout_ms=1
    fi
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    GC_EXISTING_USED="false"
    GC_EXISTING_MANAGED_PID=""
    GC_EXISTING_MANAGED_OWNED="false"
    GC_EXISTING_DELETED_INODES="false"
    GC_EXISTING_STATE_PORT=""
    GC_EXISTING_READY="false"
    GC_EXISTING_REUSABLE="false"
    [ -n "$gc_bin" ] || return 1
    GC_EXISTING_USED="true"
    output=$("$gc_bin" dolt-state existing-managed --city "$GC_CITY_PATH" --host "$host" --port "$DOLT_PORT" --user "$DOLT_USER" --timeout-ms "$timeout_ms" </dev/null 2>/dev/null)
    status=$?
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            managed_pid)
                [ "$value" != "0" ] && GC_EXISTING_MANAGED_PID="$value"
                parsed=true
                ;;
            managed_owned)
                GC_EXISTING_MANAGED_OWNED="$value"
                parsed=true
                ;;
            deleted_inodes)
                GC_EXISTING_DELETED_INODES="$value"
                parsed=true
                ;;
            state_port)
                [ "$value" != "0" ] && GC_EXISTING_STATE_PORT="$value"
                parsed=true
                ;;
            ready)
                GC_EXISTING_READY="$value"
                parsed=true
                ;;
            reusable)
                GC_EXISTING_REUSABLE="$value"
                parsed=true
                ;;
        esac
    done <<EOF
$output
EOF
    if [ "$status" -ne 0 ] && [ "$parsed" != "true" ]; then
        GC_EXISTING_USED="false"
        return 1
    fi
    [ "$status" -eq 0 ]
}

current_time_ms() {
    local gc_bin now
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        now=$("$gc_bin" dolt-state now-ms </dev/null 2>/dev/null) || now=""
        case "$now" in
            ''|*[!0-9]*)
                now=""
                ;;
        esac
        if [ -n "$now" ]; then
            printf '%s\n' "$now"
            return 0
        fi
    fi
    now=$(date +%s 2>/dev/null) || return 1
    case "$now" in
        ''|*[!0-9]*)
            return 1
            ;;
    esac
    printf '%s000\n' "$now"
}

run_preflight_cleanup() {
    local gc_bin
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        if "$gc_bin" dolt-state preflight-clean --city "$GC_CITY_PATH" </dev/null 2>/dev/null; then
            return 0
        fi
    fi
    clean_stale_sockets
}

# find_port_holder returns the PID of the process listening on DOLT_PORT.

find_port_holder() {
    run_lsof -nP -t -iTCP:"$DOLT_PORT" -sTCP:LISTEN 2>/dev/null | head -1
}

# verify_our_server checks if a PID belongs to our server (matching data-dir).
# Returns 0 if ours, 1 if imposter or unknown.
verify_our_server() {
    local pid="$1"
    [ -n "$pid" ] || return 1

    # Layer 1: State file data-dir comparison.
    local state_dir
    state_dir=$(load_state_field data_dir)
    if [ -n "$state_dir" ] && ! same_dir_path "$state_dir" "$DATA_DIR"; then
        return 1
    fi

    # Layer 2: Process args from ps — check --config or --data-dir.
    local proc_args
    proc_args=$(ps -p "$pid" -o args= 2>/dev/null) || return 1
    case "$proc_args" in
        *"--config $CONFIG_FILE"*|*"--config=$CONFIG_FILE"*)
            return 0
            ;;
        *"--config"*)
            # --config present but doesn't match our CONFIG_FILE — imposter.
            return 1
            ;;
        *"--data-dir"*)
            local proc_dir
            proc_dir=$(echo "$proc_args" | sed -n 's/.*--data-dir[= ]*\([^ ]*\).*/\1/p')
            if [ -n "$proc_dir" ]; then
                if same_dir_path "$proc_dir" "$DATA_DIR"; then
                    return 0
                fi
                return 1
            fi
            ;;
    esac

    # Layer 3: /proc/PID/cwd fallback (Linux only).
    if [ -d "/proc/$pid" ]; then
        local cwd
        cwd=$(readlink "/proc/$pid/cwd" 2>/dev/null) || true
        if [ -n "$cwd" ] && same_dir_path "$cwd" "$DATA_DIR"; then
            return 0
        fi
    fi

    # State file said it's ours (or no state file) and we couldn't disprove it.
    if [ -n "$state_dir" ] && same_dir_path "$state_dir" "$DATA_DIR"; then
        return 0
    fi

    # Cannot verify — treat as unknown (not ours).
    return 1
}

has_deleted_data_inodes() {
    local pid="$1"
    [ -n "$pid" ] || return 1

    local checked_proc=false
    if [ -d "/proc/$pid" ]; then
        checked_proc=true
        local cwd
        cwd=$(readlink "/proc/$pid/cwd" 2>/dev/null) || true
        case "$cwd" in
            *" (deleted)")
                return 0
                ;;
        esac
    fi

    if [ -d "/proc/$pid/fd" ]; then
        checked_proc=true
        local fd target
        for fd in /proc/"$pid"/fd/*; do
            [ -e "$fd" ] || [ -L "$fd" ] || continue
            target=$(readlink "$fd" 2>/dev/null) || continue
            case "$target" in
                *" (deleted)")
                    target=${target% (deleted)}
                    if path_under_data_dir "$target"; then
                        return 0
                    fi
                    ;;
            esac
        done
    fi

    if [ "$checked_proc" = "true" ]; then
        return 1
    fi

    if command -v lsof >/dev/null 2>&1; then
        local abs_data
        abs_data=$(canonical_dir "$DATA_DIR")
        if run_lsof -a -p "$pid" +L1 -Fnk 2>/dev/null | awk -v data_dir="$DATA_DIR" -v abs_data="$abs_data" '
            function normalize(path) {
                gsub(/^[ \t\r\n]+|[ \t\r\n]+$/, "", path)
                if (path == "/private/tmp") {
                    return "/tmp"
                }
                if (substr(path, 1, 13) == "/private/tmp/") {
                    return "/tmp/" substr(path, 14)
                }
                if (path == "/private/var") {
                    return "/var"
                }
                if (substr(path, 1, 13) == "/private/var/") {
                    return "/var/" substr(path, 14)
                }
                return path
            }
            function within(path, root) {
                path = normalize(path)
                root = normalize(root)
                return path == root || substr(path, 1, length(root) + 1) == root "/"
            }
            function within_data(path) {
                return within(path, data_dir) || within(path, abs_data)
            }
            function flush() {
                if (name != "" && deleted && within_data(name)) {
                    found = 1
                }
                name = ""
                deleted = 0
            }
            substr($0, 1, 1) == "f" {
                flush()
                next
            }
            substr($0, 1, 1) == "k" {
                if (substr($0, 2) == "0") {
                    deleted = 1
                }
                next
            }
            substr($0, 1, 1) == "n" {
                if (name != "") {
                    flush()
                }
                name = substr($0, 2)
                if (name ~ / \(deleted\)$/) {
                    deleted = 1
                    sub(/ \(deleted\)$/, "", name)
                }
                next
            }
            END {
                flush()
                exit(found ? 0 : 1)
            }
        '; then
            return 0
        fi
        if run_lsof -p "$pid" 2>/dev/null | grep ' (deleted)' | grep -F -e "$DATA_DIR" -e "$abs_data" >/dev/null 2>&1; then
            return 0
        fi
    fi

    return 1
}

wait_deleted_data_inodes() {
    local pid="$1" attempt=0
    while [ "$attempt" -lt 6 ]; do
        if has_deleted_data_inodes "$pid"; then
            return 0
        fi
        sleep 0.05 2>/dev/null || sleep 1
        attempt=$((attempt + 1))
    done
    return 1
}

# leave_foreign_port_holder_alone handles a listener on DOLT_PORT that is not
# this scope's dolt server. It never signals the holder: it says so on stderr
# and moves DOLT_PORT to the next free port, so the server starts beside it.
# Only a server verify_our_server recognizes as ours is ever stopped here.
leave_foreign_port_holder_alone() {
    local holder="$1"
    echo "gc-beads-bd: port $DOLT_PORT is held by pid $holder, which is not this scope's dolt server; leaving it alone and starting on another port." >&2
    DOLT_PORT=$(next_available_port $((DOLT_PORT + 1)))
}

# dolt_data_lock_holder prints the path of the first dolt exclusive store
# lock (root-level <data_dir>/.dolt/noms/LOCK or per-database
# <data_dir>/<db>/.dolt/noms/LOCK) held by a live process and returns 0, or
# returns 1 when every lock is free. Dolt holds this flock until its chunk
# journal is flushed and the store is closed — it is the authoritative
# "safe to bind / safe to force-kill" signal (gastownhall/gascity#3174).
# A lock flock cannot probe (exit code other than 0 or 1, e.g. an unreadable
# file) is skipped with a warning — fail open, matching the gc helper's
# probe convention. Without the flock binary no lock state can be probed;
# report free so callers keep the legacy behavior. Unlike the gc helper's
# probe, the per-database glob does not match dot-prefixed database
# directories; managed layouts never create them.
dolt_data_lock_holder() {
    local lock_file probe_err probe_status
    [ "$FLOCK_AVAILABLE" = "true" ] || return 1
    for lock_file in "$DATA_DIR"/.dolt/noms/LOCK "$DATA_DIR"/*/.dolt/noms/LOCK; do
        [ -f "$lock_file" ] || continue
        probe_status=0
        probe_err=$(flock -n "$lock_file" true 2>&1) || probe_status=$?
        case "$probe_status" in
            0) ;;
            1)
                printf '%s\n' "$lock_file"
                return 0
                ;;
            *)
                echo "warning: cannot probe dolt store lock $lock_file: ${probe_err:-flock exit status $probe_status}; treating as free (gastownhall/gascity#3174)" >&2
                ;;
        esac
    done
    return 1
}

# lock_release_timeout_ms prints LOCK_RELEASE_TIMEOUT_MS sanitized to a
# non-negative integer, defaulting to 60000 — matching the gc helper's
# config.DefaultDoltLockReleaseTimeout (1m).
lock_release_timeout_ms() {
    case "$LOCK_RELEASE_TIMEOUT_MS" in
        ''|*[!0-9]*) printf '60000\n' ;;
        *) printf '%s\n' "$LOCK_RELEASE_TIMEOUT_MS" ;;
    esac
}

# wait_dolt_data_lock_free blocks until no live process holds a dolt
# exclusive store lock under DATA_DIR, or LOCK_RELEASE_TIMEOUT_MS elapses.
# Lock release on a clean dolt shutdown happens only after the chunk journal
# is flushed, so success also means the prior instance finished writing.
# Returns 1 (fail closed) when a lock is still held at the deadline.
wait_dolt_data_lock_free() {
    local timeout_ms deadline_ms now_ms holder
    timeout_ms=$(lock_release_timeout_ms)
    holder=$(dolt_data_lock_holder) || return 0
    now_ms=$(current_time_ms) || return 1
    deadline_ms=$((now_ms + timeout_ms))
    while :; do
        now_ms=$(current_time_ms) || return 1
        if [ "$now_ms" -ge "$deadline_ms" ]; then
            echo "dolt exclusive store lock $holder is still held by a live process after ${timeout_ms}ms; a prior dolt sql-server has not released the data dir" >&2
            return 1
        fi
        sleep_ms 250 2>/dev/null || sleep 1
        holder=$(dolt_data_lock_holder) || return 0
    done
}

# graceful_stop_owned_pid stops one of OUR dolt server processes without ever
# SIGKILLing it mid-journal-write: SIGTERM, wait for exit (60 × 500ms = 30s,
# matching the gc helper's default dolt_stop_timeout), then force-kill only if
# the dolt exclusive store lock is free. After exit, blocks until the lock is
# released so a follow-up start cannot bind the data_dir mid-flush. Returns 1
# (fail closed) when the process survives while still holding the lock.
graceful_stop_owned_pid() {
    local pid="$1" waited=0 holder lock_window_ms lock_deadline_ms now_ms
    [ -n "$pid" ] || return 0
    kill "$pid" 2>/dev/null || true
    while [ "$waited" -lt 60 ] && kill -0 "$pid" 2>/dev/null; do
        sleep 0.5 2>/dev/null || sleep 1
        waited=$((waited + 1))
    done
    if kill -0 "$pid" 2>/dev/null; then
        # The process outlived the SIGTERM grace. Extend the wait by the
        # lock-release window while the store lock is held — the holder is
        # mid-flush — then force-kill only once the lock is free.
        lock_window_ms=$(lock_release_timeout_ms)
        now_ms=$(current_time_ms) || now_ms=0
        lock_deadline_ms=$((now_ms + lock_window_ms))
        while kill -0 "$pid" 2>/dev/null && dolt_data_lock_holder >/dev/null; do
            now_ms=$(current_time_ms) || break
            [ "$now_ms" -lt "$lock_deadline_ms" ] || break
            sleep_ms 250 2>/dev/null || sleep 1
        done
        if kill -0 "$pid" 2>/dev/null; then
            if holder=$(dolt_data_lock_holder); then
                echo "PID $pid did not exit within the SIGTERM grace and a live process still holds dolt exclusive store lock $holder; refusing SIGKILL mid-journal-write (gastownhall/gascity#3174)" >&2
                return 1
            fi
            kill -9 "$pid" 2>/dev/null || true
            sleep 1
        fi
    fi
    wait_dolt_data_lock_free
}

# managed_dolt_user_private_gid prints the gid of the user-private group of
# uid $1, read from the passwd database $2 and the group database $3: the
# user's primary group, named after the user, whose only member is the user (no
# other uid has it as its primary group, and no group entry for it lists anyone
# else). It prints nothing when there is none, or when either file holds an
# entry it cannot vouch for (a NIS +/- line, a malformed line). Twin of gc's
# parseUserPrivateGroup; keep the two in step.
managed_dolt_user_private_gid() {
    awk -F: -v uid="$1" '
        /^[ \t\r]*$/ || /^#/ { next }
        /^[+-]/ { bad = 1; next }
        FILENAME == ARGV[1] {
            if (NF < 4 || $3 !~ /^[0-9]+$/ || $4 !~ /^[0-9]+$/) { bad = 1; next }
            if ($3 + 0 == uid + 0 && !have_user) { have_user = 1; name = $1; gid = $4 + 0 }
            accounts++; account_uid[accounts] = $3 + 0; account_gid[accounts] = $4 + 0
            next
        }
        {
            if (NF < 3 || $3 !~ /^[0-9]+$/) { bad = 1; next }
            groups++; group_name[groups] = $1; group_gid[groups] = $3 + 0; group_members[groups] = $4
        }
        END {
            if (bad || !have_user) exit
            for (i = 1; i <= accounts; i++)
                if (account_gid[i] == gid && account_uid[i] != uid + 0) exit
            for (i = 1; i <= groups; i++) {
                if (group_gid[i] != gid) continue
                if (group_name[i] != name) exit
                n = split(group_members[i], members, ",")
                for (j = 1; j <= n; j++)
                    if (members[j] != "" && members[j] != name) exit
                found = 1
            }
            if (found) print gid
        }' "$2" "$3"
}

# managed_dolt_dir_stat prints "<mode> <uid> <gid>" for directory $1: its mode
# string, owner and group as ls -ldn shows them. It fails when ls fails or
# prints anything else.
managed_dolt_dir_stat() {
    LC_ALL=C ls -ldn -- "$1" 2>/dev/null | awk '
        NR == 1 && $1 ~ /^.[-r][-w][-xsS][-r][-w][-xsS][-r][-w][-xtT]/ && $3 ~ /^[0-9]+$/ && $4 ~ /^[0-9]+$/ {
            print $1, $3, $4; shown = 1
        }
        END { exit !shown }'
}

# managed_dolt_mode_private succeeds when mode string $1 (ls -l form) lets no
# user but the owner enter the directory: no search permission for other, and
# none for group unless $2 is non-empty (the group permission counts as the
# owner's own).
managed_dolt_mode_private() {
    case $1 in
        ?????????[xt]*) return 1 ;;
    esac
    case $1 in
        ??????[xs]*) [ -n "$2" ] ;;
        *) return 0 ;;
    esac
}

# managed_dolt_mode_loose succeeds when mode string $1 (ls -l form) lets another
# user replace the directory's entries: no sticky bit, and writable by other,
# or by group unless $2 is non-empty (the group permission counts as the
# owner's own).
managed_dolt_mode_loose() {
    case $1 in
        ?????????[tT]*) return 1 ;;
    esac
    case $1 in
        ????????w*) return 0 ;;
        ?????w*) [ -z "$2" ] ;;
        *) return 1 ;;
    esac
}

# managed_dolt_dir_access_acl reports whether directory $1, not following a
# final symlink, carries a POSIX access ACL (Linux's system.posix_acl_access),
# read with getfattr from the attr package. It prints "none" only when getfattr
# reports no such attribute, "present" when it reads one, and otherwise
# "unknown: " and why it cannot tell: getfattr is missing, the filesystem does
# not support POSIX ACLs, or getfattr fails another way. Twin of gc's
# fileHasAccessACL.
managed_dolt_dir_access_acl() {
    local out
    if out=$(LC_ALL=C getfattr -h -n system.posix_acl_access -- "$1" 2>&1); then
        echo present
        return 0
    fi
    case $out in
        *': system.posix_acl_access: No such attribute') echo none ;;
        *) printf 'unknown: %s\n' "${out:-getfattr failed without a message}" ;;
    esac
}

# verify_managed_dolt_secure_file_ancestors dies when an ancestor of directory
# $1 (absolute, symlinks resolved) lets another user replace the subtree that
# holds it: one writable by others without the sticky bit. It walks from / down
# and stops, accepted, at the first ancestor private to the current user (one it
# owns that no other user can enter). Group permission counts as the user's own
# on the user's directories in its user-private group that carry no POSIX
# access ACL, so the 0775 directories and 0750 home of a user-private-group
# layout pass. Under an ACL the group permission bits are the ACL mask, the
# most that any user or group the ACL names may get. Only getfattr's "no such
# attribute" shows that a directory has no ACL (managed_dolt_dir_access_acl):
# where getfattr is missing or cannot read the ACL, as on a filesystem without
# POSIX ACL support, group permission does not count, as in gc. A "+" that
# ls -l prints after the mode bits, its mark for an ACL, denies the exception
# before getfattr runs. GNU ls also prints it for a directory whose only ACL is
# a default ACL, which grants nothing on the directory itself: this walk denies
# such a directory the group exception that gc's grants, so it is stricter
# there, never looser. Twin of gc's verifyManagedDoltSecureFileAncestors; keep
# the two in step.
verify_managed_dolt_secure_file_ancestors() {
    local dir uid private_gid path rest stat mode owner group user_group group_note acl
    dir=$1
    uid=$(id -u) || die "failed to read the current uid"
    private_gid=$(managed_dolt_user_private_gid "$uid" /etc/passwd /etc/group 2>/dev/null) || private_gid=
    path=/
    rest=${dir#/}
    while :; do
        stat=$(managed_dolt_dir_stat "$path") || die "failed to inspect secure_file_priv ancestor $path"
        mode=${stat%% *}
        stat=${stat#* }
        owner=${stat%% *}
        group=${stat#* }
        user_group=
        group_note=
        if [ "$owner" = "$uid" ]; then
            if [ -z "$private_gid" ] || [ "$group" != "$private_gid" ]; then
                group_note="; its group (gid $group) is not your user-private group${private_gid:+ (gid $private_gid)}"
            else
                case $mode in
                    ??????????+*) acl=present ;;
                    *) acl=$(managed_dolt_dir_access_acl "$path") ;;
                esac
                case $acl in
                    none) user_group=1 ;;
                    present) group_note="; its group (gid $group) is your user-private group, but it carries a POSIX ACL, which can give other users that group permission" ;;
                    *) group_note="; its group (gid $group) is your user-private group, but gc-beads-bd could not check it for a POSIX ACL: ${acl#"unknown: "}" ;;
                esac
            fi
        fi
        if [ "$owner" = "$uid" ] && managed_dolt_mode_private "$mode" "$user_group"; then
            return 0
        fi
        if managed_dolt_mode_loose "$mode" "$user_group"; then
            case $mode in
                ????????w*) group_note= ;;
            esac
            die "refusing secure_file_priv directory $dir: ancestor $path is writable by group or other without the sticky bit (mode $mode)$group_note; remove that write permission (chmod go-w $path) or make a directory above it private to you (chmod 700)"
        fi
        case $rest in
            */*) ;;
            *) return 0 ;;
        esac
        path=${path%/}/${rest%%/*}
        rest=${rest#*/}
    done
}

# prepare_managed_dolt_private_dir creates directory $1 (mode 0700) unless it
# exists, and dies unless it is a real directory, not a symlink, owned by the
# current user; a looser mode is tightened to 0700. Twin of gc's
# prepareManagedDoltPrivateDir.
prepare_managed_dolt_private_dir() {
    if [ -L "$1" ]; then
        die "refusing secure_file_priv directory $1: it is a symlink"
    fi
    if [ ! -e "$1" ]; then
        mkdir -m 700 "$1" || die "failed to create secure_file_priv directory $1"
    fi
    if [ -L "$1" ] || [ ! -d "$1" ]; then
        die "refusing secure_file_priv directory $1: not a directory"
    fi
    [ -O "$1" ] || die "refusing secure_file_priv directory $1: not owned by the current user"
    chmod 700 "$1" || die "failed to restrict secure_file_priv directory $1 to 0700"
}

# write_config_yaml generates a managed dolt-config.yaml with timeouts and GC settings.
# Overwritten on each server start. Without read/write timeouts, CLOSE_WAIT connections
# accumulate and the server enters unrecoverable read-only mode.
write_config_yaml() {
    local archive_level auto_gc_enabled auto_gc_sysvar gc_bin raw_wait_timeout wait_timeout_line max_connections read_timeout_millis write_timeout_millis secure_file_root secure_file_dir data_dir_resolved secure_file_priv_yaml
    # Surface the resolved managed-server bind. Since the default flipped from
    # 0.0.0.0 to loopback, an operator who relied on the old wildcard bind would
    # otherwise see a bare connection-refused; this line names the bind host and
    # the override knob.
    printf 'gc-beads-bd: managed dolt server binding %s:%s (override bind with GC_DOLT_HOST=0.0.0.0)\n' "$DOLT_HOST" "$DOLT_PORT" >&2
    archive_level=${GC_DOLT_ARCHIVE_LEVEL:-0}
    case "$archive_level" in
        ''|*[!0-9]*)
            archive_level=0
            ;;
    esac
    # Incremental auto-GC defaults to ON; only explicit false-y overrides
    # disable it. Mirrors parseEnvAutoGCEnabled in cmd/gc/dolt_start_managed.go,
    # including its whitespace trim.
    auto_gc_enabled=true
    auto_gc_sysvar=ON
    case "$(printf '%s' "${GC_DOLT_AUTO_GC_ENABLED:-}" | tr -d '[:space:]')" in
        0|[Ff]|[Ff][Aa][Ll][Ss][Ee]|[Oo][Ff][Ff])
            auto_gc_enabled=false
            auto_gc_sysvar=OFF
            ;;
    esac
    max_connections=${GC_DOLT_MAX_CONNECTIONS:-256}
    case "$max_connections" in
        ''|*[!0-9]*|0)
            max_connections=256
            ;;
    esac
    # Must track config.DefaultDoltReadTimeoutMillis (internal/config/config.go).
    # Raised from 15000 to 120000 after #5383 (the Reaper's own maintenance
    # query was killed mid-production by the old 15s bound) -- see that
    # constant's comment for the full rationale.
    read_timeout_millis=${GC_DOLT_READ_TIMEOUT_MILLIS:-120000}
    case "$read_timeout_millis" in
        ''|*[!0-9]*|0)
            read_timeout_millis=120000
            ;;
    esac
    write_timeout_millis=${GC_DOLT_WRITE_TIMEOUT_MILLIS:-300000}
    case "$write_timeout_millis" in
        ''|*[!0-9]*|0)
            write_timeout_millis=300000
            ;;
    esac
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        "$gc_bin" dolt-config write-managed \
            --file "$CONFIG_FILE" \
            --host "$DOLT_HOST" \
            --port "$DOLT_PORT" \
            --data-dir "$DATA_DIR" \
            --log-level "$DOLT_LOGLEVEL" \
            --archive-level "$archive_level" \
            --auto-gc-enabled="$auto_gc_enabled" \
            --max-connections "$max_connections" \
            --read-timeout-millis "$read_timeout_millis" \
            --write-timeout-millis "$write_timeout_millis" || die "failed to write managed dolt config via gc helper $gc_bin"
        return 0
    fi
    wait_timeout_line='  wait_timeout: "30"'
    raw_wait_timeout=${GC_DOLT_WAIT_TIMEOUT:-}
    case "$raw_wait_timeout" in
        '' ) ;;
        -*)
            case "${raw_wait_timeout#-}" in
                ''|*[!0-9]* ) ;;
                * ) wait_timeout_line="" ;;
            esac
            ;;
        *[!0-9]* ) ;;
        * )
            if [ "$raw_wait_timeout" -gt 0 ] 2>/dev/null; then
                wait_timeout_line="  wait_timeout: \"$raw_wait_timeout\""
            else
                wait_timeout_line=""
            fi
            ;;
    esac
    # Fallback twin of gc's prepareManagedDoltSecureFileDir: confine SQL file
    # access (LOAD_FILE, LOAD DATA INFILE, SELECT ... INTO OUTFILE/DUMPFILE)
    # to dolt-sql-files/files beside the config, failing closed unless both
    # are real 0700 directories owned by this user and no ancestor lets
    # another user replace them. secure_file_priv names the child, not
    # dolt-sql-files itself, because Dolt matches OUTFILE/DUMPFILE/INFILE
    # paths by string prefix: every path with the child's prefix stays inside
    # the private parent.
    secure_file_root="$(cd "$(dirname "$CONFIG_FILE")" && pwd -P)/dolt-sql-files" ||
        die "failed to resolve secure_file_priv directory for $CONFIG_FILE"
    data_dir_resolved=$DATA_DIR
    if [ -d "$DATA_DIR" ]; then
        data_dir_resolved=$(cd "$DATA_DIR" && pwd -P) || die "failed to resolve Dolt data_dir $DATA_DIR"
    fi
    case "$secure_file_root/" in
        "${data_dir_resolved%/}"/*) die "refusing secure_file_priv directory $secure_file_root: it is inside the Dolt data_dir $DATA_DIR" ;;
    esac
    prepare_managed_dolt_private_dir "$secure_file_root"
    verify_managed_dolt_secure_file_ancestors "$secure_file_root"
    secure_file_dir=$secure_file_root/files
    prepare_managed_dolt_private_dir "$secure_file_dir"
    # YAML double-quoted scalar, with $ doubled for Dolt's ${VAR} interpolation.
    secure_file_priv_yaml=$(printf '%s' "$secure_file_dir" | sed -e 's/[\\"]/\\&/g' -e 's/\$/$$/g')
    local tmp
    tmp=$(mktemp "$CONFIG_FILE.tmp.XXXXXX")
    cat > "$tmp" <<YAML
# Dolt SQL server configuration — managed by gc-beads-bd
# Do not edit manually; changes are overwritten on each server start.
# To customize, set environment variables:
#   GC_DOLT_PORT, GC_DOLT_HOST, GC_DOLT_USER, GC_DOLT_PASSWORD, GC_DOLT_LOGLEVEL

log_level: $DOLT_LOGLEVEL

listener:
  port: $DOLT_PORT
  host: $DOLT_HOST
  max_connections: $max_connections
  back_log: 50
  max_connections_timeout_millis: 5000
  read_timeout_millis: $read_timeout_millis
  write_timeout_millis: $write_timeout_millis

data_dir: "$DATA_DIR"

# Incremental auto-GC bounds the noms journal so it never reaches GB scale,
# shrinking both the unclean-stop corruption window and the recovery blast
# radius (#3176). Historically OFF to work around dolt#10944 (load-avg gating
# that never fired); fixed upstream in dolt 2.0.3 and the managed floor is
# 2.6.0+. Scheduled compaction (gc dolt compact) still handles history
# flattening — see #1918, #1200 for that lineage. Override via city.toml
# [dolt] auto_gc_enabled or GC_DOLT_AUTO_GC_ENABLED.
#
# Hazard: Dolt's generational GC makes a separate pass over dolt_ignore'd
# tables and the working set that no table-level retention policy protects, so
# auto-GC can destroy dolt_ignore'd data (ga-vrq5pu: mail and wisps). A city
# that keeps state in dolt_ignore'd tables should override auto_gc_enabled to
# false.
behavior:
  auto_gc_behavior:
    enable: $auto_gc_enabled
    archive_level: $archive_level

# Managed Gas City workloads generate short-lived probe and metadata queries.
# Dolt's persistent stats worker can make those tiny databases grow large
# stats stores and burn CPU, especially on macOS endpoint-managed machines.
# Keep stats disabled for managed servers; use explicit gc dolt maintenance
# commands for storage cleanup instead of background workers.
system_variables:
  dolt_auto_gc_enabled: "$auto_gc_sysvar"
  dolt_stats_enabled: "OFF"
  dolt_stats_gc_enabled: "OFF"
  dolt_stats_memory_only: "ON"
  dolt_stats_paused: "ON"
  secure_file_priv: "$secure_file_priv_yaml"
$wait_timeout_line
YAML
    mv "$tmp" "$CONFIG_FILE"
}

# get_connection_count queries the active connection count from the dolt server.
# Prints the count to stdout. Returns 1 on failure.
get_connection_count() {
    local host output
    host=$(connect_host)
    output=$(dolt_client "$host" \
        sql -r csv -q "SELECT COUNT(*) AS cnt FROM information_schema.PROCESSLIST" 2>/dev/null) || return 1
    # Parse CSV: "cnt\n5\n" — take last non-empty line.
    echo "$output" | tail -1 | tr -d '[:space:]'
}

# drain_connections_before_stop waits briefly for in-flight SQL work to leave
# before SIGTERM. It is best-effort: an unreachable or wedged server should not
# block explicit stop/recover forever.
drain_connections_before_stop() {
    local count waited
    waited=0
    while [ "$waited" -lt 100 ]; do
        count=$(get_connection_count 2>/dev/null) || return 0
        case "$count" in
            ''|*[!0-9]*) return 0 ;;
        esac
        [ "$count" -le 1 ] && return 0
        sleep 0.1 2>/dev/null || sleep 1
        waited=$((waited + 1))
    done
}

# check_read_only tests if the dolt server is in read-only mode.
# Returns 0 if read-only, 1 if writable, 2 if the write probe is inconclusive.
check_read_only() {
    local host gc_bin db quoted_db probe_table ignore_table sql output err_file err_text status
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        err_file=$(mktemp "${TMPDIR:-/tmp}/gc-dolt-read-only-check.XXXXXX") || return 2
        if "$gc_bin" dolt-state read-only-check --host "$host" --port "$DOLT_PORT" --user "$DOLT_USER" >/dev/null 2>"$err_file"; then
            rm -f "$err_file"
            return 0
        fi
        err_text=$(cat "$err_file" 2>/dev/null || true)
        rm -f "$err_file"
        if [ -n "$err_text" ]; then
            echo "$err_text" >&2
            return 2
        fi
        return 1
    fi
    err_file=$(mktemp "${TMPDIR:-/tmp}/gc-dolt-show-databases.XXXXXX") || return 2
    if output=$(dolt_client "$host" \
        sql -r csv -q "SHOW DATABASES" 2>"$err_file"); then
        status=0
    else
        status=$?
    fi
    err_text=$(cat "$err_file" 2>/dev/null || true)
    rm -f "$err_file"
    if [ "$status" -ne 0 ]; then
        case "$err_text" in
            *"read only"*|*"READ ONLY"*|*"Read-only"*)
                return 0
                ;;
        esac
        [ -n "$err_text" ] && echo "dolt SHOW DATABASES failed: $err_text" >&2
        return 2
    fi
    db=$(first_user_database_from_show_databases_csv "$output") || return 2
    if [ -z "$db" ]; then
        echo "dolt read-only probe inconclusive: no user database available" >&2
        return 2
    fi
    quoted_db=$(quote_dolt_identifier "$db")
    probe_table='`__gc_read_only_probe`'
    ignore_table='`dolt_ignore`'
    # The probe table is registered in dolt_ignore so history flattening can
    # never first-commit it: a non-ignored table that lives only in the working
    # set is committed by the compaction flatten's DOLT_COMMIT -Am, which drifts
    # the database hash and quarantines GC for that database (hq June 2026, daa
    # 2026-08-04). INSERT IGNORE keeps an operator's explicit ignored = 0
    # override. The probe opens with USE because dolt_ignore is a session-root
    # backed system table: this remote connection has no default schema, and a
    # qualified write to dolt_ignore without a current database fails with "no
    # root value found in session". USE is read-only, so the registration stays
    # last and a read-only server still fails on the CREATE or REPLACE, which
    # the classification below keys on. Mirrors cmd/gc/dolt_sql_health.go
    # managedDoltReadOnlyProbeStatementsFor.
    sql="USE ${quoted_db}; CREATE TABLE IF NOT EXISTS ${quoted_db}.${probe_table} (k INT PRIMARY KEY); REPLACE INTO ${quoted_db}.${probe_table} VALUES (1); INSERT IGNORE INTO ${quoted_db}.${ignore_table} (pattern, ignored) VALUES ('__gc_read_only_probe', 1);"
    if output=$(dolt_client "$host" \
        sql -q "$sql" 2>&1); then
        return 1
    fi
    case "$output" in
        *"read only"*|*"READ ONLY"*|*"Read-only"*)
            return 0  # Is read-only.
            ;;
    esac
    [ -n "$output" ] && echo "dolt write probe failed: $output" >&2
    return 2
}

# load_health_check_from_gc runs `gc dolt-state health-check` and loads its
# report into the GC_HEALTH_* variables. $1 and $2 name the scope database to
# prove and the data dir that must hold it. $3=false drops --check-read-only:
# the check then runs no read-only probe and no sample write against the
# database. Returns 1 when there is no helper or the helper fails.
load_health_check_from_gc() {
    local gc_bin host output key value health_db="${1:-}" health_data_dir="${2:-}" health_check_read_only="${3:-true}"
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    [ -n "$gc_bin" ] || return 1
    set -- --host "$host" --port "$DOLT_PORT" --user "$DOLT_USER"
    [ "$health_check_read_only" = "true" ] && set -- "$@" --check-read-only
    [ -n "$health_db" ] && set -- "$@" --database "$health_db"
    [ -n "$health_data_dir" ] && set -- "$@" --data-dir "$health_data_dir"
    output=$("$gc_bin" dolt-state health-check "$@" </dev/null 2>/dev/null) || return 1
    GC_HEALTH_QUERY_READY="false"
    GC_HEALTH_READ_ONLY=""
    GC_HEALTH_CONNECTION_COUNT=""
    GC_HEALTH_DATA_READ_ERROR=""
    GC_HEALTH_DATA_READ_WARNING=""
    GC_HEALTH_DATABASE_READY=""
    GC_HEALTH_DATABASE_ERROR=""
    GC_HEALTH_DATABASE_FAULT_PERSISTENT=""
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            query_ready)
                GC_HEALTH_QUERY_READY="$value"
                ;;
            read_only)
                GC_HEALTH_READ_ONLY="$value"
                ;;
            connection_count)
                GC_HEALTH_CONNECTION_COUNT="$value"
                ;;
            data_read_error)
                GC_HEALTH_DATA_READ_ERROR="$value"
                ;;
            data_read_warning)
                GC_HEALTH_DATA_READ_WARNING="$value"
                ;;
            database_ready)
                GC_HEALTH_DATABASE_READY="$value"
                ;;
            database_error)
                GC_HEALTH_DATABASE_ERROR="$value"
                ;;
            database_fault_persistent)
                GC_HEALTH_DATABASE_FAULT_PERSISTENT="$value"
                ;;
        esac
    done <<EOF
$output
EOF
    return 0
}

# city_health_database prints the city scope's Dolt database: the one every
# city-level bead read and write goes through. A server can answer SQL while
# this database is missing from its catalog or its default branch head will
# not resolve, so health has to prove the database itself, not just the
# server. Empty until the city scope names a database.
city_health_database() {
    read_existing_dolt_database "$GC_CITY_PATH/.beads/metadata.json"
}

# city_health_data_dir prints the data dir that must hold the city database's
# repository on disk. Only a gc-managed local server keeps its data under
# DATA_DIR; an external endpoint, loopback or not, keeps its databases
# somewhere this script cannot see, so the on-disk check is skipped for it.
city_health_data_dir() {
    is_remote && return 0
    [ "$(beads_config_value "$GC_CITY_PATH/.beads/config.yaml" gc.endpoint_origin)" = "managed_city" ] || return 0
    printf '%s\n' "$DATA_DIR"
}

# check_city_database is the helper-less form of the database checks
# `gc dolt-state health-check --database` runs: the repository is on disk
# (managed servers only), the database is in the catalog, and its default
# branch head resolves. Prints the failure and returns 1 when any fails
# because the database itself is at fault, and 2 when the head probe failed
# without the server saying so (a lost connection), the way
# managedDoltHeadFaultPersistent tells them apart.
check_city_database() {
    local db="$1" data_dir="$2" host output head db_lower entry entry_name found
    if [ -n "$data_dir" ] && [ ! -d "$data_dir/$db/.dolt" ]; then
        # Dolt matches database names case-insensitively, so a repository
        # directory that differs only in case counts.
        found=false
        db_lower=$(printf '%s' "$db" | tr '[:upper:]' '[:lower:]')
        for entry in "$data_dir"/*/; do
            [ -d "$entry" ] || continue
            entry_name=$(basename "$entry")
            if [ "$(printf '%s' "$entry_name" | tr '[:upper:]' '[:lower:]')" = "$db_lower" ] && [ -d "$data_dir/$entry_name/.dolt" ]; then
                found=true
                break
            fi
        done
        if [ "$found" != "true" ]; then
            echo "database \"$db\" absent from data dir $data_dir"
            return 1
        fi
    fi
    host=$(connect_host)
    if ! output=$(dolt_client "$host" \
        sql -r csv -q "USE $(quote_dolt_identifier "$db"); SELECT DOLT_HASHOF('HEAD') AS head" 2>&1); then
        echo "database \"$db\" default branch head unresolvable: $(printf '%s' "$output" | tr '\n' ' ')"
        case "$output" in
            *"Error 1049 ("*) return 1 ;;
            *"Error 1105 ("*"cannot resolve default branch head"*) return 1 ;;
            *"Error 1105 ("*"no root value found in session"*) return 1 ;;
        esac
        return 2
    fi
    head=$(printf '%s\n' "$output" | tail -n 1 | tr -d '[:space:]')
    case "$head" in
        ''|*[!0-9a-v]*) ;;
        *) [ "${#head}" -eq 32 ] && return 0 ;;
    esac
    echo "database \"$db\" default branch head unresolvable: unexpected head \"$head\""
    return 1
}

# city_database_unavailable_on_answering_server prints why the city database
# is unavailable and returns 0 when the server answers SQL but the city
# database has a fault a restart cannot repair: its repository is absent from
# the data dir, or the server says it is not in the catalog or its head does
# not resolve. It returns 1 when no city database is named, the server is not
# answering, the city database is ready, or the checks do not confirm such a
# fault (a probe timed out or lost its connection). It runs no sample write:
# a failing write path is recover-managed's to diagnose. A helper report
# without a database verdict falls back to the shell checks.
city_database_unavailable_on_answering_server() {
    local db data_dir failure
    db=$(city_health_database)
    [ -n "$db" ] || return 1
    tcp_check || return 1
    data_dir=$(city_health_data_dir)
    if load_health_check_from_gc "$db" "$data_dir" false; then
        [ "$GC_HEALTH_QUERY_READY" = "true" ] || return 1
        case "$GC_HEALTH_DATABASE_READY" in
            true) return 1 ;;
            false)
                [ "$GC_HEALTH_DATABASE_FAULT_PERSISTENT" = "true" ] || return 1
                printf '%s\n' "${GC_HEALTH_DATABASE_ERROR:-health check reported database \"$db\" unavailable}"
                return 0
                ;;
        esac
    fi
    do_query_probe || return 1
    failure=$(check_city_database "$db" "$data_dir") && return 1
    [ "$?" -eq 1 ] || return 1
    printf '%s\n' "$failure"
    return 0
}

load_wait_ready_from_gc() {
    local pid="$1" timeout_ms="$2" check_deleted="${3:-false}"
    local gc_bin host output key value status parsed=false
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    GC_WAIT_READY_USED="false"
    GC_WAIT_READY="false"
    GC_WAIT_PID_ALIVE="false"
    GC_WAIT_DELETED_INODES="false"
    [ -n "$gc_bin" ] || return 1
    GC_WAIT_READY_USED="true"
    if [ "$check_deleted" = "true" ]; then
        output=$("$gc_bin" dolt-state wait-ready --city "$GC_CITY_PATH" --host "$host" --port "$DOLT_PORT" --user "$DOLT_USER" --pid "$pid" --timeout-ms "$timeout_ms" --check-deleted </dev/null 2>/dev/null)
        status=$?
    else
        output=$("$gc_bin" dolt-state wait-ready --city "$GC_CITY_PATH" --host "$host" --port "$DOLT_PORT" --user "$DOLT_USER" --pid "$pid" --timeout-ms "$timeout_ms" </dev/null 2>/dev/null)
        status=$?
    fi
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            ready)
                GC_WAIT_READY="$value"
                parsed=true
                ;;
            pid_alive)
                GC_WAIT_PID_ALIVE="$value"
                parsed=true
                ;;
            deleted_inodes)
                GC_WAIT_DELETED_INODES="$value"
                parsed=true
                ;;
        esac
    done <<EOF
$output
EOF
    if [ "$status" -ne 0 ] && [ "$parsed" != "true" ]; then
        GC_WAIT_READY_USED="false"
        return 1
    fi
    [ "$status" -eq 0 ]
}

wait_for_managed_pid_ready() {
    local pid="$1" port="$2" timeout_ms="${3:-30000}" check_deleted="${4:-false}"
    local attempt=0 max_attempts=1
    [ -n "$pid" ] || return 1
    [ -n "$port" ] || port="$DOLT_PORT"
    DOLT_PORT="$port"

    if load_wait_ready_from_gc "$pid" "$timeout_ms" "$check_deleted"; then
        [ "$GC_WAIT_READY" = "true" ] || return 1
        if [ "$check_deleted" = "true" ] && [ "$GC_WAIT_DELETED_INODES" = "true" ]; then
            return 1
        fi
        return 0
    elif [ "$GC_WAIT_READY_USED" = "true" ]; then
        [ "$GC_WAIT_READY" = "true" ] || return 1
        if [ "$check_deleted" = "true" ] && [ "$GC_WAIT_DELETED_INODES" = "true" ]; then
            return 1
        fi
        return 0
    fi

    if [ "$timeout_ms" -gt 0 ] 2>/dev/null; then
        max_attempts=$((timeout_ms / 500))
        if [ "$max_attempts" -lt 1 ]; then
            max_attempts=1
        fi
    fi

    while [ "$attempt" -lt "$max_attempts" ]; do
        if ! kill -0 "$pid" 2>/dev/null; then
            return 1
        fi
        if [ "$check_deleted" = "true" ] && has_deleted_data_inodes "$pid"; then
            return 1
        fi
        if tcp_check_port "$port" && do_query_probe; then
            if [ "$check_deleted" = "true" ] && has_deleted_data_inodes "$pid"; then
                return 1
            fi
            return 0
        fi
        sleep 0.5 2>/dev/null || sleep 1
        attempt=$((attempt + 1))
    done
    return 1
}

# launch_dolt_sql_server_detached starts dolt sql-server for the start path
# that runs without the gc helper and prints the server PID. The server is
# city infrastructure, not part of whatever process ran the start, so it is
# detached the way the managed start detaches it: it leads its own session
# (setsid) or, where setsid is missing, its own process group (job control),
# so a kill aimed at the caller's process group leaves it running; and it
# drops the per-session identity variables, so a process-table sweep keyed on
# GC_SESSION_ID does not count it as the caller's. The variable list mirrors
# managedDoltSessionScopedEnvKeys in cmd/gc/dolt_start_managed.go. Close the
# startup lock fd in the child so the flock is released when this starter
# exits.
launch_dolt_sql_server_detached() {
    (
        for key in GC_HOOK_DEADLINE GC_STORE_OPEN_DEADLINE GC_SESSION_ID \
            GC_SESSION_NAME GC_ALIAS GC_AGENT GC_TEMPLATE GC_SESSION_ORIGIN \
            GC_RUNTIME_EPOCH \
            GC_CONTINUATION_EPOCH GC_INSTANCE_TOKEN BEADS_HOLDER_TOKEN \
            BEADS_ACTOR CLAUDE_CODE_SESSION_ID; do
            unset "$key"
        done
        if command -v setsid >/dev/null 2>&1; then
            # Without job control the background child is not a process
            # group leader, so setsid(1) calls setsid(2) in place and the
            # PID below is the server's.
            nohup setsid sh -c 'exec 9>&-; exec dolt sql-server --config "$1"' sh "$CONFIG_FILE" < /dev/null >> "$LOG_FILE" 2>&1 &
        else
            set -m
            nohup sh -c 'exec 9>&-; exec dolt sql-server --config "$1"' sh "$CONFIG_FILE" < /dev/null >> "$LOG_FILE" 2>&1 &
        fi
        echo "$!"
    )
}

load_start_managed_from_gc() {
    local gc_bin host output key value status parsed=false err_file
    host=$(connect_host)
    gc_bin=$(resolve_gc_helper_bin)
    GC_START_MANAGED_USED="false"
    GC_START_READY="false"
    GC_START_PID=""
    GC_START_PORT="$DOLT_PORT"
    GC_START_ADDRESS_IN_USE="false"
    GC_START_HELPER_ERROR=""
    [ -n "$gc_bin" ] || return 1
    GC_START_MANAGED_USED="true"
    # The helper's stderr carries its reason for a failed start, such as a
    # refusal that comes before the server log is opened; the caller's error
    # repeats it. Stdout stays the report parsed below.
    err_file=$(mktemp "${TMPDIR:-/tmp}/gc-dolt-start-managed.XXXXXX") || err_file=/dev/null
    output=$("$gc_bin" dolt-state start-managed --city "$GC_CITY_PATH" --host "$DOLT_HOST" --port "$DOLT_PORT" --user "$DOLT_USER" --log-level "$DOLT_LOGLEVEL" --timeout-ms 30000 9>&- </dev/null 2>"$err_file")
    status=$?
    if [ "$err_file" != /dev/null ]; then
        GC_START_HELPER_ERROR=$(cat "$err_file" 2>/dev/null || true)
        rm -f "$err_file"
    fi
    [ "$status" -ne "$GC_REFUSED_EXIT" ] || die "gc refused to start a managed dolt in $GC_CITY_PATH (run: gc dolt-state admit-start --city $GC_CITY_PATH)"
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            ready)
                GC_START_READY="$value"
                parsed=true
                ;;
            pid)
                [ "$value" != "0" ] && GC_START_PID="$value"
                parsed=true
                ;;
            port)
                [ -n "$value" ] && GC_START_PORT="$value"
                parsed=true
                ;;
            address_in_use)
                GC_START_ADDRESS_IN_USE="$value"
                parsed=true
                ;;
        esac
    done <<EOF
$output
EOF
    if [ "$status" -ne 0 ] && [ "$parsed" != "true" ]; then
        GC_START_MANAGED_USED="false"
        return 1
    fi
    [ "$status" -eq 0 ]
}

wait_for_concurrent_start_ready() {
    local existing_pid="" existing_port="" holder="" timeout_ms deadline_ms now_ms remaining_ms wait_ms
    timeout_ms="$CONCURRENT_START_READY_TIMEOUT_MS"
    case "$timeout_ms" in
        ''|*[!0-9]*)
            # The start-flock winner's stop path can spend a 30s SIGTERM
            # grace plus one lock-release window before SIGKILL and one more
            # after exit before it launches. Cover that worst case plus the
            # legacy 45s ready allowance, or a slow-but-recoverable winner
            # stop hard-fails every concurrent starter
            # (gastownhall/gascity#3174).
            timeout_ms=$((75000 + 2 * $(lock_release_timeout_ms)))
            ;;
    esac
    if [ "$timeout_ms" -lt 500 ]; then
        timeout_ms=500
    fi
    now_ms=$(current_time_ms) || return 1
    deadline_ms=$((now_ms + timeout_ms))
    while :; do
        now_ms=$(current_time_ms) || return 1
        remaining_ms=$((deadline_ms - now_ms))
        if [ "$remaining_ms" -le 0 ]; then
            return 1
        fi
        if load_existing_managed_from_gc "$remaining_ms"; then
            existing_pid="$GC_EXISTING_MANAGED_PID"
            if [ "$GC_EXISTING_REUSABLE" = "true" ] && [ -n "$GC_EXISTING_STATE_PORT" ] && [ -n "$existing_pid" ]; then
                DOLT_PORT="$GC_EXISTING_STATE_PORT"
                echo "$existing_pid" > "$PID_FILE"
                save_state "$existing_pid" true
                return 0
            fi
        fi
        if load_probe_managed_from_gc; then
            holder="$GC_PROBE_PORT_HOLDER_PID"
            if [ "$GC_PROBE_RUNNING" = "true" ] && [ -n "$holder" ]; then
                if do_query_probe; then
                    echo "$holder" > "$PID_FILE"
                    save_state "$holder" true
                    return 0
                fi
            fi
        fi
        if [ "$GC_EXISTING_USED" != "true" ] && [ "$GC_PROBE_USED" != "true" ]; then
            existing_port=$(load_state_field port)
            if [ -n "$existing_port" ]; then
                existing_pid=$(find_dolt_pid)
                if [ -n "$existing_pid" ] && verify_our_server "$existing_pid"; then
                    DOLT_PORT="$existing_port"
                    if tcp_check_port "$existing_port" && do_query_probe; then
                        echo "$existing_pid" > "$PID_FILE"
                        save_state "$existing_pid" true
                        return 0
                    fi
                fi
            fi
        fi
        now_ms=$(current_time_ms) || return 1
        remaining_ms=$((deadline_ms - now_ms))
        if [ "$remaining_ms" -le 0 ]; then
            return 1
        fi
        wait_ms=500
        if [ "$remaining_ms" -lt "$wait_ms" ]; then
            wait_ms="$remaining_ms"
        fi
        if [ "$wait_ms" -le 0 ]; then
            return 1
        fi
        sleep_ms "$wait_ms" 2>/dev/null || sleep 1
    done
}

load_stop_managed_from_gc() {
    local gc_bin output key value status parsed=false
    gc_bin=$(resolve_gc_helper_bin)
    GC_STOP_MANAGED_USED="false"
    GC_STOP_HAD_PID="false"
    GC_STOP_PID=""
    GC_STOP_FORCED="false"
    [ -n "$gc_bin" ] || return 1
    GC_STOP_MANAGED_USED="true"
    output=$("$gc_bin" dolt-state stop-managed --city "$GC_CITY_PATH" --port "$DOLT_PORT" </dev/null 2>/dev/null)
    status=$?
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            had_pid)
                GC_STOP_HAD_PID="$value"
                parsed=true
                ;;
            pid)
                [ "$value" != "0" ] && GC_STOP_PID="$value"
                parsed=true
                ;;
            forced)
                GC_STOP_FORCED="$value"
                parsed=true
                ;;
        esac
    done <<EOF
$output
EOF
    if [ "$status" -ne 0 ] && [ "$parsed" != "true" ]; then
        GC_STOP_MANAGED_USED="false"
        return 1
    fi
    [ "$status" -eq 0 ]
}

load_recover_managed_from_gc() {
    local gc_bin output key value status parsed=false err_file
    gc_bin=$(resolve_gc_helper_bin)
    GC_RECOVER_MANAGED_USED="false"
    GC_RECOVER_DIAGNOSED_READ_ONLY="false"
    GC_RECOVER_HAD_PID="false"
    GC_RECOVER_FORCED="false"
    GC_RECOVER_READY="false"
    GC_RECOVER_PID=""
    GC_RECOVER_PORT="$DOLT_PORT"
    GC_RECOVER_HEALTHY="false"
    GC_RECOVER_RESTARTED="false"
    GC_RECOVER_HELPER_ERROR=""
    GC_RECOVER_DEFERRED="false"
    [ -n "$gc_bin" ] || return 1
    GC_RECOVER_MANAGED_USED="true"
    # As in load_start_managed_from_gc: the helper's stderr is the reason the
    # caller reports for a failed recovery.
    err_file=$(mktemp "${TMPDIR:-/tmp}/gc-dolt-recover-managed.XXXXXX") || err_file=/dev/null
    output=$("$gc_bin" dolt-state recover-managed --city "$GC_CITY_PATH" --host "$DOLT_HOST" --port "$DOLT_PORT" --user "$DOLT_USER" --log-level "$DOLT_LOGLEVEL" --timeout-ms 30000 </dev/null 2>"$err_file")
    status=$?
    if [ "$err_file" != /dev/null ]; then
        GC_RECOVER_HELPER_ERROR=$(cat "$err_file" 2>/dev/null || true)
        rm -f "$err_file"
    fi
    [ "$status" -ne "$GC_REFUSED_EXIT" ] || die "gc refused to recover a managed dolt in $GC_CITY_PATH (run: gc dolt-state admit-start --city $GC_CITY_PATH)"
    while IFS="$(printf '	')" read -r key value; do
        case "$key" in
            diagnosed_read_only)
                GC_RECOVER_DIAGNOSED_READ_ONLY="$value"
                parsed=true
                ;;
            had_pid)
                GC_RECOVER_HAD_PID="$value"
                parsed=true
                ;;
            forced)
                GC_RECOVER_FORCED="$value"
                parsed=true
                ;;
            ready)
                GC_RECOVER_READY="$value"
                parsed=true
                ;;
            pid)
                [ "$value" != "0" ] && GC_RECOVER_PID="$value"
                parsed=true
                ;;
            port)
                [ -n "$value" ] && GC_RECOVER_PORT="$value"
                parsed=true
                ;;
            healthy)
                GC_RECOVER_HEALTHY="$value"
                parsed=true
                ;;
            restarted)
                GC_RECOVER_RESTARTED="$value"
                parsed=true
                ;;
        esac
    done <<EOF
$output
EOF
    # A failed recovery carries the helper's stderr in the caller's die message.
    # On every other outcome, its diagnostics still have to reach stderr.
    if [ -n "$GC_RECOVER_HELPER_ERROR" ] && { [ "$status" -eq 0 ] || [ "$parsed" != "true" ]; }; then
        printf '%s\n' "$GC_RECOVER_HELPER_ERROR" >&2
    fi
    if [ "$status" -ne 0 ] && [ "$parsed" != "true" ]; then
        GC_RECOVER_MANAGED_USED="false"
        return 1
    fi
    [ "$status" -ne "$GC_DEFERRED_EXIT" ] || GC_RECOVER_DEFERRED="true"
    [ "$status" -eq 0 ]
}

# find_dolt_pid finds the dolt sql-server process.
# Priority: PID file → lsof port holder → ps grep fallback.
find_dolt_pid() {
    if [ -z "$DATA_DIR" ]; then
        return
    fi

    # 1. PID file (most reliable if we wrote it).
    if [ -f "$PID_FILE" ]; then
        local file_pid
        file_pid=$(cat "$PID_FILE" 2>/dev/null)
        # Only a positive decimal is a PID, so check that before kill -0. In
        # POSIX mode bash 5.3 (/bin/sh on Fedora 44) kill -0 exits 0 for an
        # operand that is not a PID, and kill -0 0 or -1 signals a whole
        # process group in every shell: either would read as a live Dolt.
        case "$file_pid" in
            ''|0*|*[!0-9]*) ;;
            *)
                if kill -0 "$file_pid" 2>/dev/null; then
                    echo "$file_pid"
                    return
                fi
                ;;
        esac
        # Stale PID file — clean up.
        rm -f "$PID_FILE"
    fi

    # 2. lsof port holder.
    local holder
    holder=$(find_port_holder)
    if [ -n "$holder" ]; then
        echo "$holder"
        return
    fi

    # 3. ps grep fallback (least reliable) — try --config first, then --data-dir.
    if [ -n "$CONFIG_FILE" ]; then
        local config_pid
        config_pid=$(ps ax -o pid,args 2>/dev/null | grep "dolt sql-server" | grep -- "--config.*$CONFIG_FILE" | grep -v grep | awk '{print $1}' | head -1)
        if [ -n "$config_pid" ]; then
            echo "$config_pid"
            return
        fi
    fi
    ps ax -o pid,args 2>/dev/null | grep "dolt sql-server" | grep -- "--data-dir.*$(basename "$DATA_DIR")" | grep -v grep | awk '{print $1}' | head -1
}

# allocate_port determines the dolt server port.
# Resolution order:
#   1. State file has a reachable port + PID is alive → reuse it
#   2. GC_DOLT_PORT env var (initial/operator override) → use it
#   3. State file has a port nothing listens on (its server died) → reuse it
#   4. Hash GC_CITY_PATH into range 10000–60000, probe with lsof, increment until free
allocate_port() {
    local gc_bin helper_port
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        helper_port=$("$gc_bin" dolt-state allocate-port --city "$GC_CITY_PATH" --state-file "$STATE_FILE" </dev/null 2>/dev/null || true)
        if [ -n "$helper_port" ]; then
            echo "$helper_port"
            return
        fi
    fi

    # 1. Provider state port with live PID. Long-lived agents can inherit a
    # stale GC_DOLT_PORT after managed Dolt rolls to a new port, so validated
    # state wins over the inherited environment.
    if [ -f "$STATE_FILE" ]; then
        local state_port state_pid
        state_port=$(load_state_field port)
        state_pid=$(load_state_field pid)
        if [ -n "$state_port" ] && [ -n "$state_pid" ] && kill -0 "$state_pid" 2>/dev/null && tcp_check_port "$state_port"; then
            echo "$state_port"
            return
        fi
    fi

    # 2. Explicit override when no live provider state is available.
    if [ -n "$GC_DOLT_PORT" ]; then
        echo "$GC_DOLT_PORT"
        return
    fi

    # 3. The port a dead server recorded, when it is a valid TCP port (a
    # decimal integer from 1 to 65535) and free. Running sessions pin the port
    # they were spawned with, so a restart must come back on it.
    if [ -f "$STATE_FILE" ]; then
        local recorded_port
        recorded_port=$(load_state_field port)
        case "$recorded_port" in
            ''|*[!0-9]*|0*) recorded_port="" ;;
        esac
        if [ -n "$recorded_port" ] && [ "$recorded_port" -le 65535 ] &&
            ! run_lsof -nP -iTCP:"$recorded_port" -sTCP:LISTEN >/dev/null 2>&1; then
            echo "$recorded_port"
            return
        fi
    fi

    # 4. Deterministic hash of city path, probe until free.
    local hash_val
    hash_val=$(printf '%s' "$GC_CITY_PATH" | cksum | awk '{print $1 % 50000 + 10000}')
    local port="$hash_val"
    local attempts=0
    while [ "$attempts" -lt 100 ]; do
        if ! run_lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
            echo "$port"
            return
        fi
        port=$((port + 1))
        if [ "$port" -gt 60000 ]; then
            port=10000
        fi
        attempts=$((attempts + 1))
    done

    # Exhausted probes — fall back to the hash value and hope for the best.
    echo "$hash_val"
}

next_available_port() {
    local port="${1:-10000}"
    local attempts=0
    while [ "$attempts" -lt 1000 ]; do
        if [ "$port" -gt 60000 ]; then
            port=10000
        fi
        if ! run_lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
            echo "$port"
            return
        fi
        port=$((port + 1))
        attempts=$((attempts + 1))
    done
    echo "${1:-10000}"
}

# --- Operations ---

# valid_sql_name checks that a name is safe for backtick-quoted SQL identifiers.
# Allows alphanumeric, hyphens, underscores. Rejects empty names and names
# containing backticks, quotes, or other special characters (upstream 38f7b380).
valid_sql_name() {
    case "$1" in
        "") return 1 ;;
        *[!a-zA-Z0-9_-]*) return 1 ;;
    esac
    return 0
}

is_reserved_dolt_database_name() {
    is_system_dolt_database_name "$1"
}

# clean_stale_sockets removes stale Unix domain sockets left by a crashed
# dolt server. Without cleanup, "unix socket set up failed: file already in
# use" prevents clean restarts (upstream 2e058fa1).
clean_stale_sockets() {
    local sock
    for sock in /tmp/dolt*.sock; do
        [ -S "$sock" ] || continue
        local open_status
        set +e
        lsof_reports_open "$sock"
        open_status=$?
        set -e
        case "$open_status" in
            0)
                ;;
            1)
                echo "removing stale socket: $sock" >&2
                rm -f "$sock"
                ;;
            *)
                echo "preserving socket with unknown open-file state: $sock" >&2
                ;;
        esac
    done
}

# ensure_beads_role ensures beads.role is set, reading the effective git config
# (includes and conditional includes honored, as bd sees it) from the optional
# directory argument. It writes the default to global git config only when git
# reports the key missing (exit status 1). A blank value or any other read
# failure is reported on stderr and left alone: the helper returns 0 and writes
# nothing, as it always did when the key existed.
# bd exits non-zero with "beads.role not configured" (gastownhall/beads#2950)
# when this key is absent. That non-zero exit causes the `run_bd_pinned … ||
# true` calls in op_init to fail silently, leaving issue_prefix and
# types.custom unset in the Dolt database and making every subsequent
# bd-create call fail with "database not initialized". Defaulting to
# "maintainer" matches the role that gc-managed agents use to create beads.
ensure_beads_role() {
    local role_dir="${1:-}" role="" rc=0 detail=""
    [ -d "$role_dir" ] || role_dir=.
    role=$(cd "$role_dir" 2>/dev/null || exit 128; git config --includes --get beads.role 2>/dev/null) || rc=$?
    case "$rc" in
        0)
            if [ -n "$(printf '%s' "$role" | tr -d '[:space:]')" ]; then
                return 0
            fi
            detail=$(cd "$role_dir" 2>/dev/null && git config --includes --show-origin --get beads.role 2>/dev/null | cut -f1) || true
            echo "gc-beads-bd: warning: beads.role is blank in git config (${detail:-unknown location}); beads.role left unchanged" >&2
            return 0
            ;;
        1) ;;
        *)
            detail=$(cd "$role_dir" 2>&1 && git config --includes --get beads.role 2>&1 | head -n 1) || true
            echo "gc-beads-bd: warning: cannot read beads.role from git config (${detail:-exit status $rc}); beads.role left unchanged" >&2
            return 0
            ;;
    esac
    echo "gc-beads-bd: setting git config --global beads.role maintainer" >&2
    git config --global beads.role maintainer || die "failed to set git config beads.role"
}

# ensure_dolt_identity ensures dolt has user.name and user.email configured.
#
# Resolution order per field, in order of precedence:
#   1. dolt config --global (returned as-is if already set)
#   2. git config --global  (copied into dolt config)
#
# If a field is missing from BOTH dolt and git, fail with an error that
# names the specific field(s) the user must set — never instruct the user
# to set a value they have already configured. Historically this function
# would report "user.name not available" whenever EITHER field was missing
# (because the dolt-side guard required both), which left users running
# `dolt config --add user.name` over and over while the real culprit was
# user.email.
ensure_dolt_identity() {
    # Use dolt's exit code as the canonical "is this field configured?"
    # signal. Real dolt returns 0 with the value on stdout when the field
    # is set, non-zero otherwise; some tests stub dolt to return 0 with
    # empty stdout for any `config` invocation, and we treat that as
    # configured too (matches historical behavior of this helper).
    local dolt_has_name=0 dolt_has_email=0
    local dolt_name="" dolt_email="" git_name git_email
    if dolt config --global --get user.name >/dev/null 2>&1; then
        dolt_has_name=1
        dolt_name=$(dolt config --global --get user.name 2>/dev/null || true)
    fi
    if dolt config --global --get user.email >/dev/null 2>&1; then
        dolt_has_email=1
        dolt_email=$(dolt config --global --get user.email 2>/dev/null || true)
    fi
    if [ "$dolt_has_name" -eq 1 ] && [ "$dolt_has_email" -eq 1 ]; then
        return 0
    fi

    git_name=$(git config --global user.name 2>/dev/null || true)
    git_email=$(git config --global user.email 2>/dev/null || true)

    # Accumulate missing-field hints in a semicolon-joined string rather
    # than a bash array so this stays runnable under POSIX /bin/sh
    # (matches the script's shebang). Each branch reports only the field
    # that is truly missing from BOTH dolt and git — never instruct the
    # user to set a value they have already configured.
    local missing=""
    if [ "$dolt_has_name" -ne 1 ] && [ -z "$git_name" ]; then
        missing='dolt config --global --add user.name "Your Name"'
    fi
    if [ "$dolt_has_email" -ne 1 ] && [ -z "$git_email" ]; then
        if [ -n "$missing" ]; then
            missing="$missing; "
        fi
        missing="${missing}dolt config --global --add user.email \"you@example.com\""
    fi
    if [ -n "$missing" ]; then
        die "dolt identity incomplete; run: $missing"
    fi

    # Backfill missing dolt fields from git.
    if [ "$dolt_has_name" -ne 1 ]; then
        dolt config --global --add user.name "$git_name" || die "failed to set dolt user.name"
    fi
    if [ "$dolt_has_email" -ne 1 ]; then
        dolt config --global --add user.email "$git_email" || die "failed to set dolt user.email"
    fi
}

# journal_corruption_signature filters stdin for the dolt startup errors that
# indicate a corrupted noms journal ("possible data loss detected in journal
# file at offset N: corrupted journal", "journal index is malformed"). Used on
# captured startup output, the managed log tail, and per-database offline
# probe output.
journal_corruption_signature() {
    grep -qiE 'corrupted journal|journal index is malformed|possible data loss detected in journal file'
}

# log_tail_has_journal_corruption reports whether the recent managed dolt log
# contains a journal-corruption startup error. Bounded to the log tail so a
# huge log cannot stall start; stale matches from earlier incidents are
# harmless because recovery re-verifies each database with an offline probe
# before touching anything.
log_tail_has_journal_corruption() {
    [ -f "$LOG_FILE" ] || return 1
    tail -c 65536 "$LOG_FILE" 2>/dev/null | journal_corruption_signature
}

# database_journal_corrupt probes one database directory offline and reports
# whether dolt refuses to load it with a journal-corruption error. Only safe
# while the managed server is down — offline dolt commands contend with a
# running server's file locks. Probe output is spooled to a temp file so stdout
# and stderr can be scanned together without retaining the diagnostic stream
# in a shell variable.
database_journal_corrupt() {
    local probe_db_dir="$1" probe_out probe_hit=1
    probe_out=$(mktemp) || {
        echo "gc-beads-bd: probe tempfile unavailable; treating $probe_db_dir as not corrupt" >&2
        return 1
    }
    (cd "$probe_db_dir" && run_with_timeout 30 dolt status) > "$probe_out" 2>&1 || true
    if journal_corruption_signature < "$probe_out"; then
        probe_hit=0
    fi
    rm -f "$probe_out"
    return "$probe_hit"
}

# backup_registry_entries prints one `name<TAB>url` line for each backup
# registered in a database's repo_state.json, which stays readable as plain
# JSON when the noms store itself can no longer be opened. An entry is a key
# of the top-level "backups" object, in either shape the file has used: the
# object form ("name": {"url": "..."}) and the legacy plain string form. An
# entry without a string URL prints an empty URL: callers select by presence
# and fail closed on an unusable URL. Without jq, a small awk scanner tracks
# strings and nesting, so a key of any other object (a remote or a tracked
# branch named `default`, a field inside a backup's own object) is never read
# as a backup.
backup_registry_entries() {
    if command -v jq >/dev/null 2>&1; then
        jq -r '(.backups // {}) | objects | to_entries[] | [.key, ((.value.url? // .value) | (strings // ""))] | @tsv' "$1" 2>/dev/null
        return
    fi
    awk '
        function in_backups() {
            return kind[1] == "{" && key[1] == "backups" && kind[2] == "{"
        }
        { text = text $0 "\n" }
        END {
            n = length(text)
            i = 1
            while (i <= n) {
                c = substr(text, i, 1)
                if (c == "\"") {
                    str = ""
                    for (i++; i <= n; i++) {
                        c = substr(text, i, 1)
                        if (c == "\"") break
                        if (c == "\\") {
                            i++
                            c = substr(text, i, 1)
                            if (c != "\"" && c != "\\" && c != "/") c = "\\" c
                        }
                        str = str c
                    }
                    i++
                    j = i
                    while (j <= n && index(" \t\r\n", substr(text, j, 1)) > 0) j++
                    if (j <= n && substr(text, j, 1) == ":") {
                        key[depth] = str
                        if (depth == 2 && in_backups()) {
                            if (!(str in url)) names[++count] = str
                            url[str] = ""
                        }
                        i = j + 1
                    } else if (depth == 2 && in_backups()) {
                        url[key[2]] = str
                    } else if (depth == 3 && in_backups() && kind[3] == "{" && key[3] == "url") {
                        url[key[2]] = str
                    }
                    continue
                }
                if (c == "{" || c == "[") {
                    depth++
                    kind[depth] = c
                    key[depth] = ""
                } else if (c == "}" || c == "]") {
                    depth--
                }
                i++
            }
            for (k = 1; k <= count; k++) printf "%s\t%s\n", names[k], url[names[k]]
        }
    ' "$1"
}

# backup_registry_has_backup reports whether a backup name is registered in
# repo_state.json. Presence means the key exists, not that its URL is usable:
# the caller fails closed on an unusable selection rather than silently
# skipping to a lower-precedence backup.
backup_registry_has_backup() {
    backup_registry_entries "$1" | cut -f1 | grep -qxF -- "$2"
}

# backup_registry_backup_url prints the URL recorded for a registered backup
# name, or an empty line when the entry has none.
backup_registry_backup_url() {
    backup_registry_entries "$1" | awk -F '\t' -v name="$2" '$1 == name { url = $2 } END { print url }'
}

# backup_registry_summary prints a compact name=url listing of every backup
# registered in a database's repo_state.json, for refusal diagnostics: the
# operator judging a manual restore needs to see every registered backup,
# not just the one recovery selected.
backup_registry_summary() {
    local repo_state="$1/.dolt/repo_state.json" summary
    [ -f "$repo_state" ] || { printf 'none (no repo_state.json)'; return 0; }
    summary=$(backup_registry_entries "$repo_state" | awk -F '\t' '{ printf "%s%s=%s", (NR > 1 ? ", " : ""), $1, $2 }')
    printf '%s' "${summary:-none registered}"
}

# backup_remote_url_for_recovery prints the backup a journal-corrupt database
# should be restored from, as `name<TAB>url`. It selects the first of bd's
# canonical `default` backup (the name mol-dog-backup has registered via
# `bd backup init` since #6751) and the legacy <db>-backup name that is
# registered in the database's repo_state.json. Selection is by presence
# only; the caller decides usability and fails closed instead of falling
# through to a lower-precedence backup — the legacy entry stopped being
# synced when #6751 renamed it. Returns 1 when neither name is registered.
backup_remote_url_for_recovery() {
    local recovery_db="$1" recovery_db_dir="$2" repo_state name
    repo_state="$recovery_db_dir/.dolt/repo_state.json"
    [ -f "$repo_state" ] || return 1
    for name in default "${recovery_db}-backup"; do
        if backup_registry_has_backup "$repo_state" "$name"; then
            printf '%s\t%s\n' "$name" "$(backup_registry_backup_url "$repo_state" "$name")"
            return 0
        fi
    done
    return 1
}

# backup_restore_refusal prints why auto-recovery must not restore database
# db from the backup at url, or nothing when it may. Only a non-empty local
# file:// directory qualifies: remote backups cannot be cheaply verified, and
# restoring from an unverified source is exactly the kind of silent data
# movement auto-recovery must not do. A directory that another database in
# the data dir also registers is refused too: a shared backup directory holds
# whichever database synced to it last.
backup_restore_refusal() {
    local refusal_db="$1" refusal_url="$2" refusal_path other_dir other_state
    case "$refusal_url" in
        '') printf 'it has no URL'; return 0 ;;
        file://*) refusal_path="${refusal_url#file://}" ;;
        *) printf 'it is not a local file:// backup'; return 0 ;;
    esac
    if [ ! -d "$refusal_path" ]; then
        printf 'its directory %s does not exist' "$refusal_path"
        return 0
    fi
    if [ -z "$(ls -A "$refusal_path" 2>/dev/null)" ]; then
        printf 'its directory %s is empty' "$refusal_path"
        return 0
    fi
    for other_dir in "$DATA_DIR"/*/; do
        other_state="${other_dir}.dolt/repo_state.json"
        if [ "$(basename "$other_dir")" = "$refusal_db" ] || [ ! -f "$other_state" ]; then
            continue
        fi
        if backup_registry_entries "$other_state" | cut -f2 | grep -qxF -- "$refusal_url"; then
            printf 'database %s registers the same directory, and a shared backup directory holds whichever database synced to it last' "$(basename "$other_dir")"
            return 0
        fi
    done
}

# journal_recovery_note reports one journal-recovery step on stderr and
# appends it, timestamped, to $LOG_FILE. The provider's caller keeps stderr
# only when an op fails, so the log is the durable record of a recovery that
# succeeded, and operators need that record: a restored database is missing
# every write since its last backup sync.
journal_recovery_note() {
    printf 'gc-beads-bd: %s\n' "$1" >&2
    [ -n "${LOG_FILE:-}" ] || return 0
    printf '%s gc-beads-bd: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" >> "$LOG_FILE" ||
        printf 'gc-beads-bd: could not record the line above in %s\n' "$LOG_FILE" >&2
}

# reregister_restored_backup registers the backup database db was just
# restored from on the restored copy in dir, while the server is still down.
# `dolt backup restore` leaves the copy with no backups registered, and
# nothing else adds one back: mol-dog-backup.sh asks bd, whose record of the
# destination (.beads/dolt-backup.json) survives the restore, so every later
# sync would fail and a second corruption would find nothing to restore from.
# `dolt backup add` only opens the store and rewrites repo_state.json, which
# takes a fraction of a second even for a gigabyte-scale copy, so it is
# stopped after 10s: the registration runs before the restored copy is
# swapped in, inside gc's start operation (see
# GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS in the header). Returns 1, after
# saying so loudly, when the registration fails.
reregister_restored_backup() {
    local rereg_dir="$1" rereg_db="$2" rereg_name="$3" rereg_url="$4" rereg_state
    rereg_state="$rereg_dir/.dolt/repo_state.json"
    if [ -f "$rereg_state" ] && backup_registry_has_backup "$rereg_state" "$rereg_name"; then
        journal_recovery_note "restored '$rereg_db' still registers backup '$rereg_name'"
        return 0
    fi
    if (cd "$rereg_dir" && run_with_timeout 10 dolt backup add "$rereg_name" "$rereg_url") >> "$LOG_FILE" 2>&1; then
        journal_recovery_note "re-registered backup '$rereg_name' at $rereg_url on the restored '$rereg_db'"
        return 0
    fi
    journal_recovery_note "WARNING: restored '$rereg_db' has no backup registered and is not backed up until it has one: with the server down, run \"dolt backup add $rereg_name '$rereg_url'\" in $DATA_DIR/$rereg_db (see $LOG_FILE)"
    return 1
}

# journal_restore_limit prints how many seconds the automatic recovery lets
# one `dolt backup restore` run, 0 meaning no limit: the whole number in
# GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS, else 45, which keeps the restore
# inside gc's start operation (see the header).
journal_restore_limit() {
    case "${GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS:-45}" in
        *[!0-9]*)
            journal_recovery_note "ignoring GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS='$GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS', which is not a whole number of seconds; using 45"
            printf '45\n'
            ;;
        *) printf '%s\n' "${GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS:-45}" ;;
    esac
}

# restore_backup_within runs `dolt backup restore url db` in the current
# directory, stopping it after limit seconds unless limit is 0.
restore_backup_within() {
    local within_limit="$1" within_url="$2" within_db="$3"
    if [ "$within_limit" -gt 0 ]; then
        run_with_timeout "$within_limit" dolt backup restore "$within_url" "$within_db"
    else
        dolt backup restore "$within_url" "$within_db"
    fi
}

# restore_swap_refusal prints why recovery cannot move databases between
# each given directory and $DATA_DIR by renaming them, or nothing when it can.
# Across filesystems mv copies instead, and a start killed during the copy
# leaves a partial database where recovery relies on a whole one. A hard link
# cannot cross filesystems either, so linking a file from each directory into
# $DATA_DIR proves that a rename between them is atomic.
restore_swap_refusal() {
    local swap_dir swap_err swap_link="${DATA_DIR:?}/.gc-restore-fs-probe"
    for swap_dir in "$@"; do
        if ! swap_err=$(mkdir -p "$swap_dir" 2>&1); then
            printf 'could not create %s: %s' "$swap_dir" "$swap_err"
            return 0
        fi
        rm -f "$swap_dir/.gc-restore-fs-probe" "$swap_link"
        if ! swap_err=$({ : > "$swap_dir/.gc-restore-fs-probe" && ln "$swap_dir/.gc-restore-fs-probe" "$swap_link"; } 2>&1); then
            rm -f "$swap_dir/.gc-restore-fs-probe" "$swap_link"
            printf '%s is not on the filesystem of %s (%s), and recovery moves a database only by renaming it' "$swap_dir" "$DATA_DIR" "$swap_err"
            return 0
        fi
        rm -f "$swap_dir/.gc-restore-fs-probe" "$swap_link"
    done
}

# finish_interrupted_journal_recovery puts the data dir in order after a
# journal-corruption recovery that was killed or failed part way, and runs
# before the server starts: a server started without a database serves the
# city without it, and init then creates it as an empty bead store. A
# restored copy in restore-ready/ whose database is missing from $DATA_DIR,
# where a recovery stopped between moving the corrupt store aside and moving
# the copy in, is moved into place. One whose database is in $DATA_DIR is
# removed, and so is a partial restore in restore-staging/. Stores preserved
# under corrupt-aside/ are never touched. Returns 1, after a CRITICAL note,
# while a database is still missing.
finish_interrupted_journal_recovery() {
    local staging="${PACK_STATE_DIR:?}/restore-staging" ready="${PACK_STATE_DIR:?}/restore-ready"
    local entry db refusal missing=0
    if [ -d "$staging" ] && [ -n "$(ls -A "$staging")" ]; then
        if rm -rf "${staging:?}"; then
            journal_recovery_note "removed $staging, left by an interrupted restore"
        else
            journal_recovery_note "could not remove $staging, left by an interrupted restore"
        fi
    fi
    for entry in "$ready"/*/; do
        [ -d "$entry" ] || continue
        db=$(basename "$entry")
        if [ -e "$DATA_DIR/$db" ]; then
            if rm -rf "${ready:?}/${db:?}"; then
                journal_recovery_note "removed $ready/$db, left by an interrupted recovery: '$db' is in $DATA_DIR"
            else
                journal_recovery_note "could not remove $ready/$db, left by an interrupted recovery: '$db' is in $DATA_DIR"
            fi
            continue
        fi
        refusal=$(restore_swap_refusal "$ready")
        if [ -z "$refusal" ] && mv "$ready/$db" "$DATA_DIR/$db"; then
            journal_recovery_note "RESTORED '$db' by moving in $ready/$db, which an interrupted recovery restored from its backup — writes since the last backup sync are NOT in the restored copy; pre-corruption store kept under $PACK_STATE_DIR/corrupt-aside"
        else
            journal_recovery_note "CRITICAL: '$db' is missing from $DATA_DIR, and the copy an interrupted recovery restored could not be moved in from $ready/$db${refusal:+ ($refusal)}; the pre-corruption store is under $PACK_STATE_DIR/corrupt-aside. Move one of them to $DATA_DIR/$db before the server starts"
            missing=1
        fi
    done
    return "$missing"
}

# jsonl_archive_dir prints the git repository the core jsonl-export order
# archives each bead scope into, resolved the way that order resolves it:
# GC_JSONL_ARCHIVE_REPO (relative to the city, where the order runs); else
# the core pack's archive when it is a git repository; else the archive a
# city migrated from the gastown maintenance pack, or from before packs,
# kept; else the core pack's path.
jsonl_archive_dir() {
    local archive_runtime archive_dir
    if [ -n "${GC_JSONL_ARCHIVE_REPO:-}" ]; then
        case "$GC_JSONL_ARCHIVE_REPO" in
            /*) printf '%s\n' "$GC_JSONL_ARCHIVE_REPO" ;;
            *) printf '%s\n' "$GC_CITY_PATH/$GC_JSONL_ARCHIVE_REPO" ;;
        esac
        return 0
    fi
    archive_runtime="${GC_CITY_RUNTIME_DIR:-$GC_CITY_PATH/.gc/runtime}"
    for archive_dir in "$archive_runtime/packs/core/jsonl-archive" \
        "$archive_runtime/packs/maintenance/jsonl-archive" \
        "$GC_CITY_PATH/.gc/jsonl-archive"; do
        if [ -d "$archive_dir/.git" ]; then
            printf '%s\n' "$archive_dir"
            return 0
        fi
    done
    printf '%s\n' "$archive_runtime/packs/core/jsonl-archive"
}

# print_manual_journal_recovery_steps tells the operator how to recover
# database $1 alone after start-time recovery failed closed: $2 is the
# recovery timestamp for the staging and aside names and $3 the URL to
# restore from, the one the manual restore command names, or <url>. The data
# dir is shared by every database the managed server hosts, so the steps
# never act on $DATA_DIR itself and name each sibling database to leave in
# place. Like the runbook's Step 4 block, they restore into a staging
# directory next to $DATA_DIR and register the store's backups again on the
# restored copy there, since a restored copy has none; only then do they move
# the store aside and the copy in. An operator pastes them as one block, which
# runs on past a failed command, so each command checks for itself that the
# ones before it worked: a failed restore removes the staging directory and
# the partial copy dolt leaves in it; the swap runs only when the restored
# copy is there and the aside path is free; the store moves back when the
# copy cannot move in; and `gc start` runs only with the database in place,
# so it never finds the database missing and initializes it empty.
# The JSONL fallback names the export the core jsonl-export order keeps of a
# bead store, which it files under the database's SQL name (Dolt serves
# directory my-db as my_db).
print_manual_journal_recovery_steps() {
    local manual_db="$1" manual_ts="$2" manual_url="$3" manual_state manual_dir manual_name manual_backup manual_siblings="" manual_jsonl
    local manual_staging="$DATA_DIR.restore.$manual_ts" manual_aside="$PACK_STATE_DIR/corrupt-aside/$manual_db.$manual_ts" manual_store="$DATA_DIR/$manual_db"
    for manual_dir in "$DATA_DIR"/*/; do
        [ -d "$manual_dir/.dolt" ] || continue
        manual_name=$(basename "$manual_dir")
        [ "$manual_name" = "$manual_db" ] && continue
        manual_siblings="$manual_siblings $manual_name"
    done
    manual_state="$manual_store/.dolt/repo_state.json"
    manual_jsonl="$(jsonl_archive_dir)/$(printf '%s' "$manual_db" | tr '-' '_')/issues.jsonl"
    if [ -n "$manual_siblings" ]; then
        journal_recovery_note "$DATA_DIR is shared; leave these databases in place:$manual_siblings"
    fi
    journal_recovery_note "do not move, delete or re-create $DATA_DIR itself"
    journal_recovery_note "to restore '$manual_db' alone, from a backup that holds a copy of '$manual_db': restore it into a staging directory, register its backups again there (a restored copy has none), then swap it in for the store"
    journal_recovery_note "each command checks that the ones before it worked, so $manual_store stays in place until the swap: a failed restore removes $manual_staging (then try another backup), the swap runs only when the restored copy is there, and the store moves back from $manual_aside when the copy cannot move in"
    journal_recovery_note "\"gc start\" runs only with $manual_store in place; if it does not run, move $manual_aside or the restored copy $manual_staging/$manual_db to $manual_store first"
    journal_recovery_note "  gc stop"
    journal_recovery_note "  mkdir \"$manual_staging\""
    journal_recovery_note "  (cd \"$manual_staging\" && dolt backup restore '$manual_url' $manual_db) || rm -rf \"$manual_staging\""
    for manual_name in default "${manual_db}-backup"; do
        [ -f "$manual_state" ] && backup_registry_has_backup "$manual_state" "$manual_name" || continue
        manual_backup=$(backup_registry_backup_url "$manual_state" "$manual_name")
        [ -n "$manual_backup" ] || continue
        journal_recovery_note "  (cd \"$manual_staging/$manual_db\" && dolt backup add $manual_name '$manual_backup')"
    done
    journal_recovery_note "  mkdir -p \"$PACK_STATE_DIR/corrupt-aside\""
    journal_recovery_note "  [ -d \"$manual_staging/$manual_db\" ] && [ ! -e \"$manual_aside\" ] && mv \"$manual_store\" \"$manual_aside\" && mv \"$manual_staging/$manual_db\" \"$manual_store\" && rmdir \"$manual_staging\""
    journal_recovery_note "  [ -e \"$manual_store\" ] || mv \"$manual_aside\" \"$manual_store\""
    journal_recovery_note "  [ -d \"$manual_store\" ] && gc start"
    if [ -f "$manual_jsonl" ]; then
        journal_recovery_note "with no backup, rebuild '$manual_db' from its last JSONL export, $manual_jsonl (the dolt pack's docs/journal-corruption-recovery.md, Step 4b)"
    else
        journal_recovery_note "'$manual_db' has no JSONL export at $manual_jsonl"
    fi
    journal_recovery_note "a database that is not a bead store has no JSONL archive; restore it from a backup only"
}

# attempt_journal_corruption_recovery scans the data dir for databases whose
# noms journal dolt refuses to load and restores each from its registered
# local backup (#3176): bd's canonical `default` backup when present, else
# the legacy <db>-backup remote. The restore runs in
# $PACK_STATE_DIR/restore-staging/ and the backup is registered on the
# restored copy again. Only the finished copy moves to restore-ready/, and
# then two renames run back to back: the corrupt store to
# $PACK_STATE_DIR/corrupt-aside/ (never deleted), the copy into its place.
# Until then the store stays in place: a restore that fails, runs out of time
# (journal_restore_limit), or is SIGKILLed with gc's start operation leaves
# it untouched, not an empty database that the next start would initialize
# as a fresh bead store. A start killed between the two renames leaves the
# database missing from $DATA_DIR; finish_interrupted_journal_recovery, which
# op_start runs before it starts the server, moves the copy in from
# restore-ready/ and removes a partial restore from restore-staging/. Every
# move is a rename, so recovery refuses while those directories are not on
# $DATA_DIR's filesystem (restore_swap_refusal), and no move targets an
# existing path, which mv would move the source into.
# Fail-closed: when the selected backup is unusable or the restore does not
# succeed, the function returns 1 so the server cannot come up silently
# missing a database, and a refusal or a failed restore prints the steps that
# recover that database alone (print_manual_journal_recovery_steps). Returns
# 0 only when at least one database was restored and none were left
# unrecoverable. Every step is reported through journal_recovery_note, so it
# reaches $LOG_FILE as well as stderr: restored copies are missing all writes
# since the last backup sync, and operators must know that.
attempt_journal_corruption_recovery() {
    local aside_root="${PACK_STATE_DIR:?}/corrupt-aside" staging="${PACK_STATE_DIR:?}/restore-staging" ready="${PACK_STATE_DIR:?}/restore-ready"
    local ts db_dir db aside sel backup_name url refusal manual_url manual_hint limit began recovered=0
    ts=$(date -u +%Y%m%dT%H%M%SZ 2>/dev/null || date +%s)
    limit=$(journal_restore_limit)
    journal_recovery_note "journal corruption reported at startup; probing databases in $DATA_DIR"
    for db_dir in "$DATA_DIR"/*/; do
        [ -d "$db_dir/.dolt" ] || continue
        db=$(basename "$db_dir")
        database_journal_corrupt "$db_dir" || continue
        journal_recovery_note "journal corruption confirmed in database '$db'"
        sel=$(backup_remote_url_for_recovery "$db" "$db_dir") || sel=""
        # The manual command names the selected URL only when it may work: a
        # usable backup that recovery cannot swap in, or a remote backup an
        # operator can choose to trust. An empty, missing or shared local
        # directory gets a placeholder instead.
        manual_url='<url>'
        manual_hint=", with <url> a backup from the registered backups listed above that holds this database"
        if [ -n "$sel" ]; then
            backup_name=$(printf '%s' "$sel" | cut -f1)
            url=$(printf '%s' "$sel" | cut -f2)
            refusal=$(backup_restore_refusal "$db" "$url")
            if [ -n "$refusal" ]; then
                refusal="selected backup '$backup_name' (url: ${url:-none}) cannot be restored automatically: $refusal"
                case "$url" in
                    '' | file://*) ;;
                    *)
                        manual_url="$url"
                        manual_hint=""
                        ;;
                esac
            else
                refusal=$(restore_swap_refusal "$staging" "$ready" "$aside_root")
                manual_url="$url"
                manual_hint=""
            fi
        else
            backup_name=""
            url=""
            refusal="neither backup default nor ${db}-backup is registered"
        fi
        if [ -n "$refusal" ]; then
            journal_recovery_note "NOT auto-recovering '$db': $refusal"
            journal_recovery_note "candidate backups checked: default, ${db}-backup; registered backups: $(backup_registry_summary "$db_dir")"
            journal_recovery_note "manual recovery required: restore '$db' with \"dolt backup restore '$manual_url' $db\" in a staging directory and swap the copy in for $DATA_DIR/$db, as the steps below do$manual_hint"
            print_manual_journal_recovery_steps "$db" "$ts" "$manual_url"
            return 1
        fi
        if [ "$limit" -gt 0 ]; then
            journal_recovery_note "restoring '$db' from backup '$backup_name' at $url in $staging; an automatic restore may take ${limit}s, and \"gc dolt start\" lets it run to completion"
        else
            journal_recovery_note "restoring '$db' from backup '$backup_name' at $url in $staging"
        fi
        began=$(date +%s)
        if ! (cd "$staging" && restore_backup_within "$limit" "$url" "$db") >> "$LOG_FILE" 2>&1; then
            # Only the staging copy is partial; the store was never moved.
            rm -rf "${staging:?}"
            if [ "$limit" -gt 0 ] && [ "$(($(date +%s) - began))" -ge "$limit" ]; then
                journal_recovery_note "backup restore of '$db' did not finish within ${limit}s and was stopped; $DATA_DIR/$db is untouched. Run \"gc dolt start\", which lets the restore run to completion, then \"gc start\""
            else
                journal_recovery_note "backup restore failed for '$db' (see $LOG_FILE); $DATA_DIR/$db is untouched; not retrying"
                # Every registered backup is listed, so another one can be
                # tried by hand.
                journal_recovery_note "registered backups: $(backup_registry_summary "$db_dir")"
                print_manual_journal_recovery_steps "$db" "$ts" '<url>'
            fi
            return 1
        fi
        # A failed registration is reported by the helper and flagged by
        # mol-dog-doctor's backup coverage check; the restore stands.
        reregister_restored_backup "$staging/$db" "$db" "$backup_name" "$url" || true
        aside="$aside_root/$db.$ts"
        if [ -e "$ready/$db" ] || [ -e "$aside" ] || ! mv "$staging/$db" "$ready/$db"; then
            rm -rf "${staging:?}"
            journal_recovery_note "could not move the restored '$db' to $ready/$db, or $aside is taken; $DATA_DIR/$db is untouched; aborting recovery"
            return 1
        fi
        if ! mv "$DATA_DIR/$db" "$aside"; then
            rm -rf "${ready:?}/${db:?}"
            journal_recovery_note "could not move corrupt store $DATA_DIR/$db aside to $aside; aborting recovery"
            return 1
        fi
        if [ -e "$DATA_DIR/$db" ] || ! mv "$ready/$db" "$DATA_DIR/$db"; then
            # Fail closed: put the corrupt store back so the server cannot
            # start without this database. The restored copy stays in
            # restore-ready/ unless the store is back, and the next start
            # moves it in.
            if [ ! -e "$DATA_DIR/$db" ] && mv "$aside" "$DATA_DIR/$db"; then
                rm -rf "${ready:?}/${db:?}"
                journal_recovery_note "could not move the restored '$db' into $DATA_DIR; the corrupt store is back in place"
            else
                journal_recovery_note "CRITICAL: the restored '$db' could not be moved into $DATA_DIR AND the corrupt store could not be moved back; original data is at $aside, the restored copy at $ready/$db"
            fi
            return 1
        fi
        recovered=$((recovered + 1))
        journal_recovery_note "preserved corrupt store at $aside"
        journal_recovery_note "RESTORED '$db' from backup '$backup_name' at $url — writes since the last backup sync are NOT in the restored copy; pre-corruption store kept at $aside"
    done
    rm -rf "${staging:?}"
    if [ "$recovered" -eq 0 ]; then
        journal_recovery_note "no corrupt database confirmed by offline probe; not recovering"
        return 1
    fi
    return 0
}

# op_start starts the dolt server if not already running.
op_start() {
    if is_remote; then
        # Remote server — nothing to start locally.
        exit 2
    fi

    admit_managed_start

    local gc_helper_bin
    gc_helper_bin=$(resolve_gc_helper_bin)

    ensure_dolt_identity

    # Check for required tools before attempting anything.
    if ! command -v flock >/dev/null 2>&1; then
        die "flock is required but not installed. Install: brew install flock (macOS) or apt install util-linux (Linux)"
    fi
    if ! command -v dolt >/dev/null 2>&1; then
        die "dolt is required but not installed. Install: https://github.com/dolthub/dolt/releases"
    fi

    # Create data dir and runtime state dir if needed.
    mkdir -p "$DATA_DIR" "$(dirname "$LOCK_FILE")"

    # Acquire exclusive start lock (prevents concurrent starts).
    # Use fd 9 for the lock and keep retrying on the same inode. Deleting and
    # recreating the lock file after retry exhaustion is unsafe because flock
    # attaches to the inode, not the pathname, so a second starter could bypass
    # a live holder by acquiring a brand-new file.
    exec 9>"$LOCK_FILE"
    local lock_acquired=false
    local attempt=0
    while [ "$attempt" -lt 6 ]; do
        if flock -n 9 2>/dev/null; then
            lock_acquired=true
            break
        fi
        sleep 0.5 2>/dev/null || sleep 1
        attempt=$((attempt + 1))
    done
    if [ "$lock_acquired" = "false" ]; then
        if wait_for_concurrent_start_ready; then
            exit 0
        fi
        die "could not acquire dolt start lock ($LOCK_FILE)"
    fi

    # Check if a dolt process is already serving our data dir (any port).
    # This prevents starting a second server that dies on database locks.
    # If the server is ours, wait for it to become ready before restarting.
    local existing_pid holder
    if load_existing_managed_from_gc; then
        existing_pid="$GC_EXISTING_MANAGED_PID"
        if [ "$GC_EXISTING_REUSABLE" = "true" ] && [ -n "$GC_EXISTING_STATE_PORT" ]; then
            DOLT_PORT="$GC_EXISTING_STATE_PORT"
            echo "$existing_pid" > "$PID_FILE"
            save_state "$existing_pid" true
            exit 0
        fi
        if [ -n "$existing_pid" ] && [ "$GC_EXISTING_MANAGED_OWNED" = "true" ]; then
            graceful_stop_owned_pid "$existing_pid" || \
                die "could not stop existing dolt server (PID $existing_pid) without risking journal corruption (check $LOG_FILE)"
        fi
    else
        if ! load_managed_process_inspection_from_gc; then
            existing_pid=$(find_dolt_pid)
        else
            existing_pid="$GC_MANAGED_PID"
            holder="$GC_PORT_HOLDER_PID"
        fi
        if [ -n "$existing_pid" ] && kill -0 "$existing_pid" 2>/dev/null; then
            local existing_owned=true
            local existing_deleted=false
            if [ -n "${GC_MANAGED_PID:-}" ] && [ "$existing_pid" = "$GC_MANAGED_PID" ]; then
                existing_owned="$GC_MANAGED_OWNED"
                existing_deleted="$GC_MANAGED_DELETED"
            else
                if verify_our_server "$existing_pid"; then
                    existing_owned=true
                else
                    existing_owned=false
                fi
                if wait_deleted_data_inodes "$existing_pid"; then
                    existing_deleted=true
                fi
            fi
            if [ "$existing_owned" = true ]; then
                local existing_port
                existing_port=$(load_state_field port)
                if [ -n "$existing_port" ]; then
                    DOLT_PORT="$existing_port"
                    if wait_for_managed_pid_ready "$existing_pid" "$existing_port" 30000 true; then
                        echo "$existing_pid" > "$PID_FILE"
                        save_state "$existing_pid" true
                        exit 0
                    fi
                fi

                # Our server exists but never became ready — restart it.
                graceful_stop_owned_pid "$existing_pid" || \
                    die "could not stop unready dolt server (PID $existing_pid) without risking journal corruption (check $LOG_FILE)"
            fi
        fi
    fi

    # Check if a process already holds the port.
    if load_probe_managed_from_gc; then
        holder="$GC_PROBE_PORT_HOLDER_PID"
        if [ "$GC_PROBE_RUNNING" = "true" ] && [ -n "$holder" ]; then
            # Our server is already running — update state and exit success.
            echo "$holder" > "$PID_FILE"
            save_state "$holder" true
            exit 0
        fi
        if [ -n "$holder" ]; then
            if [ "$GC_PROBE_PORT_HOLDER_OWNED" = "true" ]; then
                graceful_stop_owned_pid "$holder" || \
                    die "could not stop dolt server (PID $holder) holding port $DOLT_PORT without risking journal corruption (check $LOG_FILE)"
            fi
        fi
    else
        if [ -z "$holder" ]; then
            holder=$(find_port_holder)
        fi
        if [ -n "$holder" ]; then
            local holder_owned=false
            local holder_deleted=false
            if [ -n "${GC_PORT_HOLDER_PID:-}" ] && [ "$holder" = "$GC_PORT_HOLDER_PID" ]; then
                holder_owned="$GC_PORT_HOLDER_OWNED"
                holder_deleted="$GC_PORT_HOLDER_DELETED"
            else
                if verify_our_server "$holder"; then
                    holder_owned=true
                fi
                if wait_deleted_data_inodes "$holder"; then
                    holder_deleted=true
                fi
            fi
            if [ "$holder_owned" = true ] && [ "$holder_deleted" != true ]; then
                # Our server is already running — update state and exit success.
                echo "$holder" > "$PID_FILE"
                save_state "$holder" true
                exit 0
            elif [ -z "$gc_helper_bin" ]; then
                if [ "$holder_owned" = true ]; then
                    # Our server, still running on deleted data inodes — restart it.
                    graceful_stop_owned_pid "$holder" || \
                        die "could not stop stale dolt server (PID $holder) holding port $DOLT_PORT without risking journal corruption (check $LOG_FILE)"
                else
                    # Someone else's listener on our port — never signal it.
                    leave_foreign_port_holder_alone "$holder"
                fi
            fi
        fi
    fi

    # A journal-corruption recovery stopped between its two renames leaves a
    # database's restored copy in restore-ready/, and the server must not
    # start without it.
    finish_interrupted_journal_recovery ||
        die "a database is missing from $DATA_DIR after an interrupted journal-corruption recovery (check $LOG_FILE)"

    local journal_recovery_attempted=false
    while :; do
        if load_start_managed_from_gc; then
            DOLT_PORT="$GC_START_PORT"
            return 0
        elif [ "$GC_START_MANAGED_USED" = "true" ]; then
            # Auto-recover from a corrupted noms journal before failing the
            # whole control plane (#3176). One attempt per start invocation;
            # the offline probe inside recovery confirms actual corruption
            # before any store is touched.
            if [ "$journal_recovery_attempted" != "true" ] && log_tail_has_journal_corruption; then
                journal_recovery_attempted=true
                if attempt_journal_corruption_recovery; then
                    continue
                fi
            fi
            DOLT_PORT="$GC_START_PORT"
            rm -f "$PID_FILE"
            save_state 0 false
            die "dolt server could not start via gc helper (check $LOG_FILE)${GC_START_HELPER_ERROR:+: $GC_START_HELPER_ERROR}"
        fi
        break
    done

    local launch_attempt=0
    while [ "$launch_attempt" -lt 5 ]; do
        # Pre-launch cleanup.
        run_preflight_cleanup

        # Lock-keyed singleton guard (gastownhall/gascity#3174): never bind a
        # data_dir whose exclusive store lock is still held. A prior instance
        # that is shutting down holds the lock until its chunk journal is
        # flushed; binding before release corrupts the journal. Fail closed
        # rather than race the holder.
        wait_dolt_data_lock_free || \
            die "refusing to start dolt sql-server: a prior instance still holds the data dir exclusive lock (check $LOG_FILE)"

        # Write managed config.yaml with timeouts and GC settings.
        write_config_yaml

        local log_offset=0
        if [ -f "$LOG_FILE" ]; then
            log_offset=$(wc -c < "$LOG_FILE" 2>/dev/null || echo 0)
        fi

        local server_pid
        server_pid=$(launch_dolt_sql_server_detached)

        # Write PID file.
        echo "$server_pid" > "$PID_FILE"

        # Save state.
        save_state "$server_pid" true

        # Wait for server: combined PID alive + TCP reachable + query-ready check.
        # 60 iterations × 500ms = 30s max. Large data dirs with many databases
        # can take 10-20s to start, and the TCP listener can come up before
        # the SQL layer is ready to answer queries.
        local ready=false
        if load_wait_ready_from_gc "$server_pid" 30000 false; then
            ready="$GC_WAIT_READY"
        elif [ "$GC_WAIT_READY_USED" != "true" ]; then
            attempt=0
            while [ "$attempt" -lt 60 ]; do
                # Fail fast if process crashed during startup.
                if ! kill -0 "$server_pid" 2>/dev/null; then
                    break
                fi

                # Check TCP reachability and a lightweight query probe.
                if tcp_check && do_query_probe; then
                    ready=true
                    break
                fi
                sleep 0.5 2>/dev/null || sleep 1
                attempt=$((attempt + 1))
            done
        fi

        if [ "$ready" = true ]; then
            return 0
        fi

        if kill -0 "$server_pid" 2>/dev/null; then
            # Clean up: kill the stuck server and reset state to prevent double-launch.
            kill "$server_pid" 2>/dev/null || true
            rm -f "$PID_FILE"
            save_state 0 false
            die "dolt server started (PID $server_pid) but did not become query-ready after 30s (check $LOG_FILE)"
        fi

        rm -f "$PID_FILE"
        save_state 0 false

        local startup_output=""
        if [ -f "$LOG_FILE" ]; then
            startup_output=$(tail -c +$((log_offset + 1)) "$LOG_FILE" 2>/dev/null || true)
        fi
        if printf '%s' "$startup_output" | grep -qiE 'address already in use|port [0-9]+ already in use'; then
            launch_attempt=$((launch_attempt + 1))
            DOLT_PORT=$(next_available_port $((DOLT_PORT + 1)))
            continue
        fi

        # Auto-recover from a corrupted noms journal before failing the whole
        # control plane (#3176). One attempt per start invocation; the offline
        # probe inside recovery confirms actual corruption before any store is
        # touched.
        if printf '%s' "$startup_output" | journal_corruption_signature; then
            if [ "$journal_recovery_attempted" != "true" ]; then
                journal_recovery_attempted=true
                if attempt_journal_corruption_recovery; then
                    launch_attempt=$((launch_attempt + 1))
                    continue
                fi
            fi
            die "dolt server exited during startup: noms journal corruption (check $LOG_FILE; corrupt stores are preserved under $PACK_STATE_DIR/corrupt-aside)"
        fi

        die "dolt server exited during startup (check $LOG_FILE)"
    done

    rm -f "$PID_FILE"
    save_state 0 false
    die "dolt server could not find a free port after repeated address-in-use failures (check $LOG_FILE)"

}

# op_ensure_ready is a legacy alias for start.
op_ensure_ready() {
    if ! is_remote; then
        local pid state_port
        pid=$(find_dolt_pid)
        if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null && verify_our_server "$pid"; then
            state_port=$(load_state_field port)
            if [ -z "$state_port" ]; then
                state_port="$DOLT_PORT"
            fi
            DOLT_PORT="$state_port"
            if wait_for_managed_pid_ready "$pid" "$state_port" 30000 true; then
                echo "$pid" > "$PID_FILE"
                save_state "$pid" true
                return 0
            fi
        fi
    fi
    op_start
}

# run_bd_pinned executes bd against the already-selected Dolt backend for this
# provider operation. Without these exports, plain bd commands can rediscover
# or auto-start a different local server mid-init.
run_bd_pinned() {
    local dir="$1"
    shift
    local beads_dir="$dir/.beads"
    local host
    host=$(connect_host)
    (
        cd "$dir" || exit 1
        export BEADS_DIR="$beads_dir"
        export GC_DOLT_HOST="$host"
        export BEADS_DOLT_SERVER_HOST="$host"
        export GC_DOLT_PORT="$DOLT_PORT"
        export BEADS_DOLT_SERVER_PORT="$DOLT_PORT"
        export GC_DOLT_USER="$DOLT_USER"
        export GC_DOLT_PASSWORD="$DOLT_PASSWORD"
        export BEADS_DOLT_SERVER_USER="$DOLT_USER"
        export BEADS_DOLT_PASSWORD="$DOLT_PASSWORD"
        trace_bd_argv "$@"
        "${BD_BIN:-bd}" "$@"
    )
}

# ensure_current_era_scope_metadata writes the canonical scope metadata BEFORE
# the first `bd init` when it is missing or not server-mode.
#
# GC's managed Dolt materializes .beads/dolt before bd ever runs. If bd then
# finds no metadata.json beside it (a fresh scope reached through op_init, or
# the retry path that deliberately drops metadata), bd's legacy-workspace guard
# reads cfg == nil and takes its EMBEDDED branch — "legacy Dolt workspace
# detected" — and that branch never consults the version witness. The server
# branch does. So the scope has to SAY it is server-mode before bd reads it,
# which is simply true: every init through this wrapper is --server against
# GC's managed host/port.
#
# This reuses `gc dolt-config normalize-scope`, the same Go writer
# (ensureCanonicalScopeMetadata -> contract.EnsureCanonicalMetadata,
# dolt_mode="server") that every post-init and reconcile path already uses, so
# there is one definition of canonical metadata, not a second one in bash.
#
# Two earlier attempts at this same failure are recorded so nobody retries
# them: exporting BEADS_DOLT_SHARED_SERVER=1 does satisfy the guard's embedded
# branch, but it also routes `bd init` onto the shared-server path where bd
# tries to START and own the server (reclaimPort) and refuses GC's managed one
# as "another project's dolt server"; adding --external to skip that start then
# skips project identity too, and the native store gate (identity_match) falls
# back to the bd subprocess store — the original symptom. Writing the metadata
# bd expects is the fix; changing bd's mode is not.
#
# Writing it has one consequence the caller must honour: to bd, metadata beside
# a registered database means "already initialized", and a plain `bd init`
# aborts with "This workspace is already initialized". That is the metadata-only
# scope the script already knows about — schema-repair on such a scope must be a
# forced init so bd seeds the missing tables into the pinned database. So this
# sets GC_SCOPE_METADATA_PRESEEDED=1 when it wrote, and op_init forces the init
# when that is set and the database still has no bd schema. Never forced over a
# database that already carries a schema: that is a live store.
GC_SCOPE_METADATA_PRESEEDED=0
ensure_current_era_scope_metadata() {
    local dir="$1"
    local prefix="$2"
    local dolt_database="$3"
    local meta="$dir/.beads/metadata.json"
    if [ -f "$meta" ] && grep -q '"dolt_mode"[[:space:]]*:[[:space:]]*"server"' "$meta" 2>/dev/null; then
        return 0
    fi
    normalize_scope_after_init "$dir" "$prefix" "$dolt_database"
    # Only count it as preseeded if metadata really is there now. Without a gc
    # helper binary normalize_scope_after_init only clears runtime files, and a
    # scope that is still metadata-less must keep taking the plain init path.
    if [ -f "$meta" ] && grep -q '"dolt_mode"[[:space:]]*:[[:space:]]*"server"' "$meta" 2>/dev/null; then
        GC_SCOPE_METADATA_PRESEEDED=1
    fi
}

# bd_version_output prints `bd version` for the same "${BD_BIN:-bd}" that
# run_bd_pinned runs, through the traced fork chokepoint, so the version
# witness and the init forensics name the binary that actually initializes
# the workspace rather than whichever bd happens to be on PATH. A failed read
# prints nothing, so it is never parsed as a version.
bd_version_output() {
    local raw
    trace_bd_argv version
    raw=$("${BD_BIN:-bd}" version 2>/dev/null) || return 1
    printf '%s\n' "$raw"
}

# bd_version_number prints the version bd_version_output reports, as bd prints
# it (`1.3.1`), and nothing when there is none to read. [0-9v]: bd's own
# writeLocalVersion and classifyVersionWitness accept a v-prefixed value
# (release tooling can stamp `v1.2.2`), so a digit-only pattern would read a
# real version as none.
bd_version_number() {
    bd_version_output | sed -n 's/^bd version \([0-9v][^ ]*\).*/\1/p'
}

# bd >= 1.2 refuses to open a server-mode workspace that has a .beads/dolt root
# but no .beads/.local_version witness: it classifies that shape as a pre-1.0
# "legacy Dolt server workspace" and demands an explicit cross-era migration.
# GC provisions the dolt root itself -- the managed Dolt server materializes it
# before `bd init` ever runs -- so a freshly provisioned scope trips the guard
# with nothing legacy involved, and city init dies with
# "legacy Dolt server workspace detected; explicit migration is required".
#
# The witness records which bd last touched the workspace, so stamping the bd
# about to run is the truthful value, not a bypass. Both safety conditions are
# checked here rather than assumed from the call site.
ensure_current_era_version_witness() {
    local dir="$1"
    local dolt_database="$2"
    local witness="$dir/.beads/.local_version"

    # Never overwrite an existing witness: the file is a ONE-SHOT upgrade
    # signal bd consumes to drive its version-bump reconciliation, so
    # rewriting it would silently swallow a pending migration.
    [ -e "$witness" ] && return 0
    [ -d "$dir/.beads" ] || return 0

    # Stamp only on a DEFINITE answer, never on an unanswered probe (server
    # not responding, database not selectable): that proves nothing either
    # way and must not stamp past the guard on a workspace whose shape was
    # never established.
    #   1 (no bd schema): the database is empty or brand new; bd init will
    #     create the current-era schema, so the witness is true by
    #     construction.
    #   0 (schema present): bd writes the witness only on a successful init,
    #     so a NEW scope directory pointed at an existing database (a rig
    #     re-clone, or a second scope on a shared server) never gets one and
    #     bd's server-branch guard refuses it as "legacy Dolt server
    #     workspace" forever. schema_migrations is a >= 1.0 table (pre-1.0
    #     stores tracked versions in config), so its presence is positive
    #     evidence of a current-era store, and the witness may be stamped.
    #     Without it the schema is present but its era unknown: leave the
    #     guard to decide.
    local schema_state=0
    bd_runtime_schema_state "$dolt_database" 2>/dev/null || schema_state=$?
    case "$schema_state" in
        1)
            # "No bd schema" is NOT by itself proof of freshness. CREATE
            # DATABASE IF NOT EXISTS ADOPTS an existing on-disk directory, and
            # an adopted store whose database carries no config table lands
            # here looking brand new. Stamping it would bypass bd's cross-era
            # migration guard on exactly the workspace that needs it. Only the
            # disk, sampled when this invocation STARTED (op_init, before the
            # CREATE), answers whether this invocation created the store, so
            # defer to that (upstream #5294's insight): refuse when the backing
            # store already existed, which is the adoption case. A store this
            # invocation created, or none at all (metadata-only re-seed), is a
            # legitimate stamp. Fail closed: an unsampled flag counts as
            # pre-existing, because a missing witness only re-arms bd's guard,
            # while a wrongly-written one disarms it.
            if [ "${GC_STORE_PREEXISTED:-true}" = true ] \
                && [ "${GC_DATABASE_CREATED_BY_ENSURE:-false}" != true ]; then
                return 0
            fi
            ;;
        0)
            if ! server_sql "USE \`$dolt_database\`; SELECT 1 FROM schema_migrations LIMIT 1" >/dev/null 2>&1; then
                return 0
            fi
            ;;
        *) return 0 ;;
    esac

    local version tmp
    version=$(bd_version_number 8>&-)
    case "$version" in
        "")
            echo "warning: could not parse a version from 'bd version'; not stamping ${witness}. If bd init now fails with 'legacy Dolt server workspace detected', that is why." >&2
            return 0
            ;;
        0.* | v0.*)
            # Pre-1.0 bd: the guard's own era test would call this legacy, so
            # leave the decision to bd rather than stamping past it.
            echo "warning: bd reports pre-1.0 version '${version}'; not stamping ${witness} (leaving the legacy-workspace guard to decide)." >&2
            return 0
            ;;
    esac

    # Write to a temp file and rename it into place: a witness cut short by a
    # crash would otherwise be kept forever by the never-overwrite rule above.
    tmp="$witness.tmp.$$"
    if ! ( umask 077 && printf '%s\n' "$version" > "$tmp" ) 2>/dev/null \
        || ! mv -f "$tmp" "$witness" 2>/dev/null; then
        rm -f "$tmp"
        echo "warning: could not write ${witness}; if bd init fails with 'legacy Dolt server workspace detected', an unwritable .beads is why." >&2
    fi
    return 0
}

# dump_bd_init_forensics prints, on a failed bd init, the facts needed to tell
# apart the ways a "fresh" database can already be dirty: what dolt_status
# holds (working vs staged tables), the last commits, and whether git/dolt
# carry a committer identity (presence only, never the values). bd's schema
# guard refuses to migrate over dirty pre-existing tables, and the guard's
# message alone cannot say who left them there.
dump_bd_init_forensics() {
    local db="$1"
    echo "bd init forensics for database '$db':" >&2
    echo "  bd: $(bd_version_output 8>&- | head -1)" >&2
    echo "  dolt: $(dolt version 2>/dev/null | head -1)" >&2
    echo "  git identity: name=$(git config --global user.name >/dev/null 2>&1 && echo set || echo unset) email=$(git config --global user.email >/dev/null 2>&1 && echo set || echo unset)" >&2
    echo "  dolt identity: name=$(dolt config --global --get user.name >/dev/null 2>&1 && echo set || echo unset) email=$(dolt config --global --get user.email >/dev/null 2>&1 && echo set || echo unset)" >&2
    if [ -n "$db" ] && valid_sql_name "$db"; then
        echo "  dolt_status:" >&2
        server_sql "USE \`$db\`; SELECT table_name, staged, status FROM dolt_status" 2>&1 | sed 's/^/    /' >&2
        echo "  dolt_log (newest 3 of $(server_sql_scalar "USE \`$db\`; SELECT COUNT(*) FROM dolt_log" | tr -dc '0-9')):" >&2
        server_sql "USE \`$db\`; SELECT commit_hash, committer, date, message FROM dolt_log ORDER BY date DESC LIMIT 3" 2>&1 | sed 's/^/    /' >&2
        echo "  tables:" >&2
        server_sql "USE \`$db\`; SHOW TABLES" 2>&1 | sed 's/^/    /' >&2
        echo "  issues: $(server_sql_scalar "USE \`$db\`; SELECT COUNT(*) FROM issues" 2>/dev/null || echo 'no table')  interrupted-bootstrap signature: $(bd_bootstrap_interrupted "$db" && echo yes || echo no)" >&2
    fi
}

# Every bd init this script runs carries BD_NO_REMOTE_ADOPT=1. No other bd
# command needs it: bd dolt push and bd sync read it too, and this script runs
# neither, so a shell that keeps a prefix assignment after the function
# returns (macOS /bin/sh, bash 3.2) and hands it to later bd commands of the
# same op changes nothing. Given no remote, bd 1.5
# derives one from git origin and refuses a non-interactive init whose origin
# already has Dolt history (gastownhall/beads#8353); a rig is often a clone of
# a project that has some. gc's stores never adopt a remote: gc picks their
# prefix and database and seeds their identity. It is the variable, not
# --no-adopt, because bd 1.4.x init has no such flag and ignores the variable.
run_bd_init_pinned() {
    local dir="$1"
    local prefix="$2"
    local dolt_database="$3"
    local host="$4"
    local force_init="${5:-false}"
    set -- init
    if [ "$force_init" = "true" ]; then
        set -- "$@" --force
    fi
    BD_NO_REMOTE_ADOPT=1 run_bd_pinned "$dir" "$@" --quiet --server -p "$prefix" --database "$dolt_database" --skip-hooks --skip-agents \
        --server-host "$host" --server-port "$DOLT_PORT" "$dir" 8>&- || {
            dump_bd_init_forensics "$dolt_database"
            die "bd init failed for $dir"
        }
}

# run_bd_init_pinned_over_verified_empty runs a PLAIN bd init (no --force)
# over a database op_init has just reconfirmed is genuinely empty. There is
# nothing on a verified-empty store for --force's destructive
# --reinit-local preflight to protect: gc's own pre-seeded metadata.json
# stub is the only thing tripping bd's already-initialized guard, so set it
# aside first, run a plain init, and restore the stub if that init fails so
# the scope is never left without any metadata.json at all. Using --force
# here instead is exactly the bug this guards against: --reinit-local runs a
# writable, wall-clock-bounded countExistingIssues preflight (beads v1.3.0
# cmd/bd/init.go ~994/~2702) that migrates a cursor-0 database, and on a
# loaded host that preflight can be cut mid-migration -- bd's own #5920
# shared-store gate then refuses the resulting partial schema on the very
# next open (ga-k8l7y9, ga-h8haz6, gastownhall/beads#6746).
#
# The plain-init argv below intentionally mirrors run_bd_init_pinned's
# non-force branch; change both together if either changes.
run_bd_init_pinned_over_verified_empty() {
    local dir="$1"
    local prefix="$2"
    local dolt_database="$3"
    local host="$4"
    local metadata_path="$dir/.beads/metadata.json"
    local stub_aside="$metadata_path.gc-init-stub"
    if [ -f "$metadata_path" ]; then
        mv -f "$metadata_path" "$stub_aside" || die "could not set aside metadata stub for $dir before a plain bd init over a verified-empty store"
    fi
    if ! BD_NO_REMOTE_ADOPT=1 run_bd_pinned "$dir" init --quiet --server -p "$prefix" --database "$dolt_database" --skip-hooks --skip-agents \
        --server-host "$host" --server-port "$DOLT_PORT" "$dir" 8>&-; then
        if [ -f "$stub_aside" ]; then
            mv -f "$stub_aside" "$metadata_path" || die "bd init failed for $dir, and could not restore the metadata stub set aside at $stub_aside; restore it manually before retrying"
        fi
        dump_bd_init_forensics "$dolt_database"
        die "bd init failed for $dir"
    fi
    rm -f "$stub_aside"
}

# require_proxied_idle_timeout dies unless gc projected the idle timeout it
# resolved for the scope being initialized. A proxied init without it must not
# fall back to bd's own 30s default or to a value nobody configured.
require_proxied_idle_timeout() {
    [ -n "${GC_BEADS_PROXIED_IDLE_TIMEOUT:-}" ] || die "proxied init requires GC_BEADS_PROXIED_IDLE_TIMEOUT (gc projects the resolved [beads] proxied_idle_timeout)"
}

# run_bd_init_proxied initializes a local workspace through beads RC's
# proxied-server UOW path. Gas City deliberately does not provide a Dolt
# host/port here: the RC owns both the proxy and its local Dolt child.
run_bd_init_proxied() {
    local dir="$1"
    local prefix="$2"
    local dolt_database="$3"
    local external_host="${GC_BEADS_PROXY_EXTERNAL_HOST:-}"
    local external_port="${GC_BEADS_PROXY_EXTERNAL_PORT:-}"
    (
        cd "$dir" || exit 1
        export BEADS_DIR="$dir/.beads"
        export BEADS_DOLT_PROXIED_SERVER=1
        # This subshell runs only bd init (see run_bd_init_pinned).
        export BD_NO_REMOTE_ADOPT=1
        pin_proxied_shared_server_off
        unset BEADS_DOLT_AUTO_START
        unset GC_DOLT GC_DOLT_HOST GC_DOLT_PORT GC_DOLT_USER GC_DOLT_PASSWORD
        unset GC_DOLT_DATA_DIR GC_DOLT_LOG_FILE GC_DOLT_STATE_FILE GC_DOLT_PID_FILE GC_DOLT_LOCK_FILE GC_DOLT_CONFIG_FILE
        unset BEADS_DOLT_SERVER_MODE BEADS_DOLT_SERVER_DATABASE BEADS_DOLT_SERVER_HOST BEADS_DOLT_SERVER_PORT BEADS_DOLT_SERVER_SOCKET BEADS_DOLT_SERVER_USER BEADS_DOLT_PASSWORD
        bd_bin="${BD_BIN:-bd}"
        # The idle timeout applies to every proxied scope GC owns, not only the
        # ones that arrive through the provider-owned front door. gc resolves
        # it ([beads] proxied_idle_timeout, the rig override, or the env) and
        # projects it as GC_BEADS_PROXIED_IDLE_TIMEOUT; passing it is also what
        # makes bd write the client-info sidecar the lifecycle reads to find
        # the proxy root.
        require_proxied_idle_timeout
        set -- init --quiet --proxied-server --proxied-server-idle-timeout "$GC_BEADS_PROXIED_IDLE_TIMEOUT"
        if [ -n "$external_host" ] || [ -n "$external_port" ]; then
            [ -n "$external_host" ] && [ -n "$external_port" ] || die "proxied-external init requires both GC_BEADS_PROXY_EXTERNAL_HOST and GC_BEADS_PROXY_EXTERNAL_PORT"
            set -- "$@" --proxied-server-external-host "$external_host" --proxied-server-external-port "$external_port"
        fi
        set -- "$@" -p "$prefix"
        if [ -n "$dolt_database" ]; then
            set -- "$@" --database "$dolt_database"
        fi
        set -- "$@" --skip-hooks --skip-agents "$dir"
        trace_bd_argv "$@"
        "$bd_bin" "$@"
    )
}

run_bd_doltlite() {
    local dir="$1"
    shift
    (
        cd "$dir" || exit 1
        export BEADS_DIR="$dir/.beads"
        export BEADS_BACKEND="doltlite"
        export GC_BEADS_BACKEND="doltlite"
        unset GC_DOLT_HOST GC_DOLT_PORT GC_DOLT_USER GC_DOLT_PASSWORD GC_DOLT
        unset BEADS_DOLT_DATABASE BEADS_DOLT_PORT
        unset BEADS_DOLT_SERVER_DATABASE BEADS_DOLT_SERVER_HOST BEADS_DOLT_SERVER_MODE BEADS_DOLT_SERVER_PORT BEADS_DOLT_SERVER_SOCKET BEADS_DOLT_SERVER_USER BEADS_DOLT_PASSWORD
        export BEADS_DOLT_AUTO_START=0
        trace_bd_argv "$@"
        "${BD_BIN:-bd}" "$@"
    )
}

doltlite_bd_issue_prefix() {
    local dir="$1"
    run_bd_doltlite "$dir" config get issue_prefix 2>/dev/null | sed 's/[[:space:]]*$//' || true
}

doltlite_bd_schema_ready() {
    local dir="$1" prefix="$2"
    doltlite_bd_issue_prefix "$dir" | grep -Fx "$prefix" >/dev/null 2>&1
}

run_bd_doltlite_init() {
    local dir="$1" prefix="$2" database="$3" reinit="${4:-false}"
    if [ "$reinit" = true ]; then
        BD_NO_REMOTE_ADOPT=1 run_bd_doltlite "$dir" init --reinit-local --quiet -p "$prefix" --database "$database" --skip-hooks --skip-agents || die "bd doltlite init failed for $dir"
        return 0
    fi
    BD_NO_REMOTE_ADOPT=1 run_bd_doltlite "$dir" init --quiet -p "$prefix" --database "$database" --skip-hooks --skip-agents || die "bd doltlite init failed for $dir"
}

ensure_doltlite_bd_schema() {
    local dir="$1" prefix="$2" database="$3" reinit=false
    if doltlite_bd_schema_ready "$dir" "$prefix"; then
        return 0
    fi
    if [ -d "$dir/.beads/embeddeddolt/$database/.dolt" ]; then
        reinit=true
    fi
    run_bd_doltlite_init "$dir" "$prefix" "$database" "$reinit"
}

doltlite_maintenance_due() {
    local dir="$1"
    local stamp="$dir/.beads/doltlite/.gc-maintenance.stamp"
    local interval="${GC_DOLTLITE_MAINTENANCE_INTERVAL_SECONDS:-86400}"
    local now last
    [ "$interval" -gt 0 ] 2>/dev/null || return 0
    [ -f "$stamp" ] || return 0
    now=$(date +%s 2>/dev/null || echo 0)
    last=$(stat -c %Y "$stamp" 2>/dev/null || stat -f %m "$stamp" 2>/dev/null || echo 0)
    [ $((now - last)) -ge "$interval" ]
}

# run_doltlite_reindex rebuilds the DoltLite store's SQLite secondary indexes.
# `bd flatten`/`bd gc` rewrite the store (like a clone/pull) and leave the
# secondary indexes stale, so index-path reads (count/status/list) silently
# return wrong results until a REINDEX (ga-7hei). REINDEX is SQLite-specific
# DDL, so it must run against the physical .beads/doltlite/<db>.db file through
# gc's in-process SQLite driver (gc dolt-config doltlite-reindex, which resolves
# the same .db the read path opens from metadata.json). It cannot go through
# `bd sql`: that surface speaks Dolt/MySQL and rejects REINDEX, and it is
# refused outright in the embedded mode run_bd_doltlite forces. Best-effort and
# non-fatal: the caller warns on non-zero exit.
run_doltlite_reindex() {
    local dir="$1"
    local gc_bin
    gc_bin=$(resolve_gc_helper_bin)
    if [ -z "$gc_bin" ]; then
        return 1
    fi
    "$gc_bin" dolt-config doltlite-reindex --dir "$dir"
}

# doltlite_reindex_supported reports whether the resolved gc helper can rebuild
# the DoltLite SQLite indexes in process. Only a gc built with the native beads
# SQLite driver can (gc dolt-config doltlite-reindex --check); a default build
# returns non-zero. The maintenance path probes this BEFORE the stale-index-
# producing flatten/gc so it never creates index corruption it cannot heal
# (ga-7hei).
doltlite_reindex_supported() {
    local dir="$1"
    local gc_bin
    gc_bin=$(resolve_gc_helper_bin)
    if [ -z "$gc_bin" ]; then
        return 1
    fi
    "$gc_bin" dolt-config doltlite-reindex --dir "$dir" --check >/dev/null 2>&1
}

run_doltlite_existing_db_maintenance() {
    local dir="$1"
    local stamp="$dir/.beads/doltlite/.gc-maintenance.stamp"
    if ! doltlite_maintenance_due "$dir"; then
        return 0
    fi
    # flatten/gc rewrite the store and leave its SQLite secondary indexes stale;
    # only a reindex-capable gc build can heal that (ga-7hei). If reindex is
    # unavailable (e.g. a default, non-native gc binary), do NOT run the
    # stale-index-producing flatten/gc at all: creating index corruption we
    # cannot heal and then latching the maintenance stamp "done" is worse than
    # skipping compaction. Leave the stamp untouched so a later reindex-capable
    # binary still runs maintenance.
    if ! doltlite_reindex_supported "$dir"; then
        echo "warning: skipping doltlite maintenance for $dir: no reindex-capable gc helper (build gc with -tags gascity_native_beads); leaving the store un-flattened to avoid stale indexes (ga-7hei)" >&2
        return 0
    fi
    echo "gc-beads-bd: running doltlite maintenance for $dir" >&2
    run_bd_doltlite "$dir" flatten --force --json >/dev/null 2>&1 || echo "warning: bd flatten failed for $dir" >&2
    run_bd_doltlite "$dir" gc --skip-decay --force --json >/dev/null 2>&1 || echo "warning: bd gc failed for $dir" >&2
    # flatten/gc leave the SQLite secondary indexes stale; rebuild them so
    # index-path reads don't silently return wrong data (ga-7hei). Only stamp
    # maintenance complete when the reindex succeeds — a failed reindex (e.g. a
    # transient SQLite lock) must stay visible and retryable on the next cycle,
    # not be suppressed for the whole maintenance interval.
    if ! run_doltlite_reindex "$dir"; then
        echo "warning: doltlite reindex failed for $dir; leaving maintenance stamp unrefreshed so the next run retries (ga-7hei)" >&2
        return 0
    fi
    mkdir -p "$dir/.beads/doltlite" 2>/dev/null || true
    date +%s > "$stamp" 2>/dev/null || true
}

ensure_beads_dir_permissions() {
    local dir="$1"
    local beads_dir="$dir/.beads"
    mkdir -p "$beads_dir" || die "failed to create $beads_dir"
    chmod 700 "$beads_dir" || die "failed to set $beads_dir permissions to 700"
}

normalize_scope_after_init() {
    local dir="$1"
    local prefix="$2"
    local dolt_database="$3"
    local gc_bin
    gc_bin=$(resolve_gc_helper_bin)
    if [ -n "$gc_bin" ]; then
        if [ -n "$dolt_database" ]; then
            "$gc_bin" dolt-config normalize-scope --city "$GC_CITY_PATH" --dir "$dir" --prefix "$prefix" --dolt-database "$dolt_database" || die "failed to normalize canonical scope state for $dir"
        else
            "$gc_bin" dolt-config normalize-scope --city "$GC_CITY_PATH" --dir "$dir" --prefix "$prefix" || die "failed to normalize canonical scope state for $dir"
        fi
        return 0
    fi
    rm -f "$dir/.beads/dolt-server.pid" "$dir/.beads/dolt-server.lock" "$dir/.beads/dolt-server.log" "$dir/.beads/dolt-server.port"
}

# op_init initializes beads in a directory.
# Args: <dir> <prefix> [dolt_database]
op_init() {
    local dir="$1"
    local prefix="$2"
    local dolt_database="${3:-}"
    local metadata_path="$dir/.beads/metadata.json"
    local existing_db=""
    local allow_reserved_existing=false
    local bd_init_force=""
    local bd_init_over_verified_empty=false
    if [ -z "$dir" ] || [ -z "$prefix" ]; then
        die "usage: gc-beads-bd init <dir> <prefix> [dolt_database]"
    fi

    if [ -f "$metadata_path" ]; then
        existing_db=$(read_existing_dolt_database "$metadata_path")
        if [ -n "$existing_db" ] && is_legacy_managed_probe_database_name "$existing_db"; then
            allow_reserved_existing=true
        fi
    fi

    # Validate prefix before SQL interpolation (upstream 38f7b380).
    if ! valid_sql_name "$prefix"; then
        die "invalid beads prefix: $prefix (must be alphanumeric, hyphens, underscores)"
    fi
    if [ -n "$dolt_database" ]; then
        if is_reserved_dolt_database_name "$dolt_database"; then
            if [ "$allow_reserved_existing" = true ]; then
                dolt_database="$existing_db"
            else
                die "reserved dolt database name: $dolt_database (used internally by gc)"
            fi
        fi
        if ! valid_sql_name "$dolt_database"; then
            die "invalid dolt database name: $dolt_database (must be alphanumeric, hyphens, underscores)"
        fi
    fi
    # Filter BEADS_DIR from inherited environment to prevent bd from
    # finding a parent directory's .beads/ database (upstream parity).
    local beads_dir="$dir/.beads"
    unset BEADS_DIR
    export BEADS_DIR="$beads_dir"
    ensure_beads_dir_permissions "$dir"
    ensure_beads_role "$dir"

    if [ -z "$dolt_database" ]; then
        # Compatibility fallback for direct gc-beads-bd invocations.
        # GC's canonical path passes dolt_database explicitly.
        if [ -n "$existing_db" ]; then
            if is_reserved_dolt_database_name "$existing_db"; then
                if [ "$allow_reserved_existing" = true ]; then
                    # Preserve legacy probe metadata for already-initialized
                    # scopes so startup can recover them into the canonical
                    # migration flow. Fresh init still rejects this name.
                    dolt_database="$existing_db"
                else
                    die "reserved dolt database name: $existing_db (used internally by gc)"
                fi
            elif ! valid_sql_name "$existing_db"; then
                die "invalid existing dolt database name: $existing_db"
            else
                dolt_database="$existing_db"
            fi
        else
            dolt_database="$prefix"
        fi
    fi
    if is_reserved_dolt_database_name "$dolt_database" && [ "$allow_reserved_existing" != true ]; then
        die "reserved dolt database name: $dolt_database (used internally by gc)"
    fi

    # Sample disk provenance ONCE, here: the database name is now fully
    # resolved (an omitted argument has fallen back to metadata or the prefix
    # above), and nothing in this invocation has created a backing store yet.
    # This is the only honest answer to "did the store already exist when we
    # started": ensure_database_registered's own flag is not it, because that
    # function early-returns when the database is already catalogued (leaving
    # the flag false) and can also run after bd has put the store on disk
    # itself. Consulted by ensure_current_era_version_witness.
    GC_STORE_PREEXISTED=false
    if managed_backing_store_exists "$dolt_database"; then
        GC_STORE_PREEXISTED=true
    fi

    local custom_types
    custom_types=$(gc_custom_types)

    # Fresh managed-local scopes use direct/server mode by default. Beads
    # metadata/config and a pending provider intent are the topology authority;
    # existing authoritative modes remain unchanged.
    if scope_is_proxied "$dir"; then
        ensure_beads_dir_permissions "$dir"
        # An explicitly opted-in proxied scope may already have config.yaml (gc writes the
        # canonical mode before invoking this helper) but no metadata.json.
        # `bd context` can succeed from ambient parent state in that shape, so
        # use the RC's metadata marker as the initialization witness. Honor
        # BD_BIN here just as run_bd_init_proxied does; tests and pinned
        # deployments must not silently invoke an unrelated PATH binary.
        bd_bin="${BD_BIN:-bd}"
        # The context probe is a bd fork like any other and has to be recorded
        # like one: a fork census with a hole in it is worse than none, because
        # the budget it informs reads as met. The condition is split rather than
        # traced in place because the original `[ ! -f metadata ] || ! (… bd
        # context …)` short-circuits — a trace above it would count a fork that
        # never happened on a scope with no metadata.json, which is the common
        # case on a first init.
        proxied_needs_init=true
        if [ -f "$metadata_path" ]; then
            trace_bd_argv context
            if (cd "$dir" && { ! scope_pins_shared_server_off "$dir" || pin_proxied_shared_server_off; } && BEADS_DIR="$dir/.beads" BEADS_DOLT_PROXIED_SERVER=1 "$bd_bin" context >/dev/null 2>&1); then
                proxied_needs_init=false
            fi
        fi
        if [ "$proxied_needs_init" = true ]; then
            run_bd_init_proxied "$dir" "$prefix" "$dolt_database" || die "bd proxied-server init failed for $dir"
        fi
        ensure_beads_dir_permissions "$dir"
        normalize_scope_after_init "$dir" "$prefix" "$dolt_database"
        exit 0
    fi

    # Hosted beads-gateway: when a credential command is configured, bd
    # authenticates to the gateway via that command (EIA-as-username over TLS) and
    # the gateway owns database routing. The managed-local-dolt path below (raw
    # `dolt --no-tls` reachability probes, server lifecycle, CREATE DATABASE)
    # cannot reach a TLS+EIA gateway, so defer to bd: it connects over the gateway
    # and inits/adopts the (provisioner-created) project database itself. Only
    # engages for hosted scopes; managed cities have no credential command and
    # fall through to the unchanged path.
    if [ -n "${BEADS_DOLT_CREDENTIAL_COMMAND:-}" ]; then
        local hosted_host
        hosted_host=$(connect_host)
        if ! run_bd_pinned "$dir" ready >/dev/null 2>&1; then
            run_bd_init_pinned "$dir" "$prefix" "$dolt_database" "$hosted_host" ""
        fi
        ensure_beads_dir_permissions "$dir"
        exit 0
    fi

    if is_doltlite_backend; then
        local database already_ready
        database="$dolt_database"
        if [ -z "$database" ]; then
            database="$prefix"
        fi
        if ! valid_sql_name "$database"; then
            die "invalid doltlite database name: $database (must be alphanumeric, hyphens, underscores)"
        fi
        validate_bd_runtime_config_value "types.custom" "$custom_types"
        ensure_beads_dir_permissions "$dir"
        already_ready=false
        if doltlite_bd_schema_ready "$dir" "$prefix"; then
            already_ready=true
        fi
        ensure_doltlite_bd_schema "$dir" "$prefix" "$database"
        write_doltlite_metadata "$dir" "$database"
        if [ "$already_ready" = true ]; then
            run_doltlite_existing_db_maintenance "$dir"
        fi
        exit 0
    fi

    # If already initialized on disk, ensure the database is also registered
    # with the running server. gc's normalizeCanonicalBdScopeFilesForInit
    # writes metadata.json (dolt_database/dolt_mode) BEFORE invoking us, so a
    # fresh init also reaches this branch — that is intentional. The branch
    # does NOT blindly skip init: it only exits early when the server already
    # has a live bd schema (bd_runtime_schema_ready). Otherwise it sets
    # bd_init_force="--force" so the fall-through bd init reinitializes over
    # the gc-pre-seeded metadata stub instead of aborting with bd's "This
    # workspace is already initialized" guard. Gating this branch on project_id
    # instead breaks fresh init: gc-pre-seeded metadata has no project_id, so
    # --force is never set and bd init aborts.
    if [ -f "$dir/.beads/metadata.json" ]; then
        # A pre-existing metadata.json means the store may already be
        # initialized. Both checks below run SQL against the managed Dolt
        # server, so a transient server-unreachable blip (port drift, an
        # exclusive lock held by a stale dolt process, a slow server start)
        # is indistinguishable from "schema missing" / "not registered" —
        # and both of those branches react by forcing a DESTRUCTIVE reinit
        # (--force), which trips bd's remote-history guard and aborts city
        # init on an otherwise healthy store. Confirm the server actually
        # answers before trusting a negative result; otherwise fail closed
        # so the caller's retry loop waits for the server to come up instead
        # of reinitializing live data.
        if ! server_reachable; then
            die "managed Dolt server unreachable while inspecting existing store '$dolt_database'; refusing to force-reinitialize (data-safety). retry once the Dolt server is reachable."
        fi
        if ensure_database_registered "$dolt_database"; then
            local schema_ready=false
            local holds_bd_tables=0
            if probe_schema_state_or_die "$dolt_database"; then
                schema_ready=true
            else
                # The probe found no bd schema, and the only response this branch
                # offers is a destructive --force reinit. One failed probe cannot
                # separate "the schema is absent" from "the server hiccuped" or
                # "a concurrent init has not finished writing it": server_reachable
                # above only proves a database-less SELECT 1 answered a moment
                # earlier, on a different connection. Ask the database itself
                # before acting, and skip the extra work entirely when it says it
                # is empty, which is the ordinary fresh-init path.
                bd_runtime_store_holds_bd_tables "$dolt_database" || holds_bd_tables=$?
                if [ "$holds_bd_tables" -ne 1 ]; then
                    if wait_for_bd_runtime_schema "$dolt_database"; then
                        schema_ready=true
                    elif [ "$holds_bd_tables" -eq 0 ]; then
                        # holds_bd_tables=0 covers two distinct give-up states that
                        # share one code: bd's own tables are present, or the table
                        # count is still zero but schema_migrations shows a cursor in
                        # flight (a concurrent initializer that hasn't reached bd's
                        # tables yet). Ask which one now, at give-up time -- the
                        # earlier read that produced holds_bd_tables is stale by
                        # however long the wait just ran.
                        if [ "$(bd_runtime_reinit_refusal_subject "$dolt_database")" = "tables" ]; then
                            die "database '$dolt_database' holds bd tables but its bd schema stayed unreadable across retries; refusing to force-reinitialize (data-safety). a forced reinit re-runs migrations over the existing working set, which beads rejects when a table it migrates carries uncommitted changes (gastownhall/beads#4566). inspect the store with 'bd dolt status' before retrying."
                        else
                            die "database '$dolt_database' has a schema_migrations cursor in progress but it never settled; refusing to force-reinitialize (data-safety). this means a concurrent initializer is still migrating '$dolt_database', or a previous migration crashed mid-way. a forced reinit cannot succeed here -- beads refuses to auto-apply pending migrations to a database with existing history -- and would only corrupt the store further. wait for the concurrent init to finish, or inspect the stalled migration with 'bd dolt status' before retrying."
                        fi
                    else
                        # Undetermined: the table count never answered, so there is
                        # no evidence either way. Keep the pre-existing behaviour
                        # rather than inventing a new way for init to fail, but say
                        # so, because this is the one path that still reinitializes
                        # on an unverified negative.
                        echo "warning: could not determine whether '$dolt_database' holds bd tables; reinitializing on an unverified schema probe" >&2
                    fi
                fi
            fi
            if [ "$schema_ready" = true ]; then
                heal_interrupted_bootstrap "$dolt_database"
                # Witness before the first bd command (see the fresh-scope
                # path below): a scope whose metadata was written by hand or
                # by an older gc may have none.
                ensure_current_era_version_witness "$dir" "$dolt_database"
                # A config table proves a bootstrap started, not that it
                # finished. A database this init is bootstrapping (it created
                # it, or the heal above just reset it) gets its pending
                # migrations completed before the scope reports ready: it sits
                # behind the binary's schema, and bd's read-only opens never
                # migrate, so nothing else would finish it. Any other database
                # keeps its schema; finish_bd_schema_migrations says why.
                # `bd migrate schema` only; the bare repo-id migration stays
                # off this path
                # (TestGcBeadsBdInitUsesProjectIDHelperWithoutRepoIDMigration).
                finish_bd_schema_migrations "$dir" "$dolt_database"
                # GC owns canonical metadata/config normalization after this backend
                # bridge returns. Keep the backend focused on database registration
                # and bd-specific bootstrap only.
                ensure_beads_dir_permissions "$dir"
                normalize_scope_after_init "$dir" "$prefix" "$dolt_database"
                ensure_bd_runtime_custom_types "$dolt_database" "$custom_types"
                ensure_bd_runtime_issue_prefix "$dolt_database" "$prefix"
                ensure_project_identity "$dir"
                exit 0
            fi
            echo "warning: database '$dolt_database' missing bd schema; re-initializing" >&2
            heal_interrupted_bootstrap "$dolt_database"
            bd_init_force="--force"
        else
            echo "warning: database '$dolt_database' not registered; re-initializing" >&2
            bd_init_force="--force"
        fi
    fi

    local host
    host=$(connect_host)

    # Register the database with the running server first. CREATE DATABASE
    # IF NOT EXISTS both creates the on-disk directory and registers it in
    # the server's catalog. This is the upstream gastown pattern — when the
    # server is running, always go through SQL rather than dolt init on disk.
    #
    # Failure here is a hard stop: bd init in server mode requires the
    # database to exist on the server. The previous `|| true` swallowed
    # CREATE DATABASE failures and let bd init fail later with a cryptic
    # "database not found" error — root cause of the gascity-3 reproducer
    # where the city's hq database was never created on first start.
    if ! ensure_database_registered "$dolt_database"; then
        die "failed to register Dolt database '$dolt_database' on running server (CREATE DATABASE failed); see warnings above. cannot proceed with bd init."
    fi

    ensure_current_era_scope_metadata "$dir" "$prefix" "$dolt_database"
    # A scope with no metadata.json is not proof of a fresh database. The
    # database can already hold an interrupted bootstrap from an earlier init
    # of the same scope (CI's template city, killed after migration 0050:
    # config present, issues/comments/events dirty, no issues), or a complete
    # schema (a re-cloned rig, a second scope on a shared server), and bd's
    # plain init refuses the latter as "already initialized". So once the
    # canonical metadata is in place this path takes the same decision the
    # metadata-present branch takes: heal an interrupted bootstrap, then
    # ADOPT a present schema (finish the migrations of one this init is
    # bootstrapping, normalize, identity) or FORCE-seed a missing one. Only a
    # database with no bd schema reaches bd init at all.
    heal_interrupted_bootstrap "$dolt_database"
    if [ "$GC_SCOPE_METADATA_PRESEEDED" = "1" ] && [ -z "$bd_init_force" ]; then
        if probe_schema_state_or_die "$dolt_database"; then
            # Witness BEFORE the first bd command: bd's server-branch guard
            # refuses a server-mode scope with no .local_version as a legacy
            # workspace, and `bd migrate schema` is a bd command.
            ensure_current_era_version_witness "$dir" "$dolt_database"
            finish_bd_schema_migrations "$dir" "$dolt_database"
            ensure_beads_dir_permissions "$dir"
            normalize_scope_after_init "$dir" "$prefix" "$dolt_database"
            ensure_bd_runtime_custom_types "$dolt_database" "$custom_types"
            ensure_bd_runtime_issue_prefix "$dolt_database" "$prefix"
            ensure_project_identity "$dir"
            exit 0
        fi
        # We just wrote the metadata bd reads as "initialized"; the database
        # has no bd schema yet. Seed it the way the schema-repair path does.
        bd_init_force="--force"
    fi

    # The classification above (whichever branch set bd_init_force) can go
    # stale before the force actually runs: ensure_database_registered,
    # ensure_current_era_scope_metadata and the interrupted-bootstrap heal
    # all do real work in the gap between that decision and here, during
    # which a concurrent initializer can create schema_migrations and start
    # advancing its cursor. Revalidate immediately before forcing rather than
    # acting on a read that is now however-old -- this is the same probe the
    # classification above used, just re-run at the moment it actually matters.
    if [ -n "$bd_init_force" ]; then
        # Revalidating alone is not enough when the concurrent initializer
        # is a SEPARATE OS process (e.g. a second city/worktree pointed at
        # this same dolt_database): two processes can each revalidate
        # "still empty" and each proceed to force, because neither
        # process's revalidation can observe the other's in-flight force
        # until that force has actually landed and mutated visible state
        # (gastownhall/beads#4566). Take a cross-process advisory lock,
        # keyed by dolt_database (the one thing guaranteed identical
        # between such processes — GC_CITY_PATH is not) and rooted outside
        # any single city's directory tree, so a second process's
        # revalidation cannot even begin until the first's force (or
        # refusal) has completed and made its outcome visible.
        if [ "$FLOCK_AVAILABLE" != true ]; then
            die "flock is required to safely force-reinitialize database '$dolt_database' (data-safety): without it, two concurrent initializers cannot be serialized and could both force a destructive reinit (gastownhall/beads#4566). Install: brew install flock (macOS) or apt install util-linux (Linux)"
        fi
        acquire_init_lock "$dolt_database" exclusive

        local reinit_still_empty=0
        bd_runtime_store_holds_bd_tables "$dolt_database" || reinit_still_empty=$?
        if [ "$reinit_still_empty" -eq 0 ]; then
            if [ "$(bd_runtime_reinit_refusal_subject "$dolt_database")" = "tables" ]; then
                die "database '$dolt_database' now holds bd tables that were not there moments ago; refusing to force-reinitialize (data-safety). a concurrent initializer completed between the freshness check and this forced reinit; forcing now would re-run migrations over its working set, which beads rejects when a table it migrates carries uncommitted changes (gastownhall/beads#4566). inspect the store with 'bd dolt status' before retrying."
            else
                die "database '$dolt_database' now has a schema_migrations cursor in progress that was not there moments ago; refusing to force-reinitialize (data-safety). a concurrent initializer started migrating '$dolt_database' between the freshness check and this forced reinit, and beads refuses to auto-apply pending migrations to a database with existing history. wait for the concurrent init to finish, or inspect the migration with 'bd dolt status' before retrying."
            fi
        elif [ "$reinit_still_empty" -eq 2 ]; then
            echo "warning: could not confirm '$dolt_database' is still empty immediately before forcing; proceeding on the earlier classification" >&2
        else
            # reinit_still_empty == 1: freshly reconfirmed genuinely empty --
            # no bd tables, no schema_migrations history at all, not merely
            # "not yet visible". Route the fall-through init through the
            # verified-empty helper instead of --force: see
            # run_bd_init_pinned_over_verified_empty for why --force has
            # nothing to protect here and what it breaks instead
            # (ga-k8l7y9, ga-h8haz6).
            bd_init_over_verified_empty=true
        fi
    fi

    # Run bd init in server mode through the pinned wrapper so the fallback
    # path uses the same authenticated Dolt target as the rest of init.
    # Metadata-only scopes already look initialized to bd, so schema-repair
    # fallback must force reinit to seed the missing tables into the pinned DB
    # -- UNLESS the revalidation above just reconfirmed the store is
    # genuinely empty, in which case there is nothing to reinit over and a
    # plain init through the stub-aside helper avoids --force's destructive
    # preflight entirely (see run_bd_init_pinned_over_verified_empty).
    # Always pass the pinned server database explicitly; `-p` controls the
    # visible issue prefix, while `--database` tells bd which existing Dolt
    # database to initialize. Without `--database`, bd can seed beads_<prefix>
    # and leave the pinned database schema-less.
    # A plain bd init runs migrations too, so it takes the shared init lock
    # like every other migration step (a no-op when the force path above
    # already holds it exclusively).
    if [ "$FLOCK_AVAILABLE" = true ]; then
        acquire_init_lock "$dolt_database" shared
    fi
    ensure_current_era_version_witness "$dir" "$dolt_database"
    if [ "$bd_init_over_verified_empty" = true ]; then
        run_bd_init_pinned_over_verified_empty "$dir" "$prefix" "$dolt_database" "$host"
    else
        run_bd_init_pinned "$dir" "$prefix" "$dolt_database" "$host" "${bd_init_force:+true}"
    fi

    # Release the init lock promptly rather than holding it through the
    # post-init verification below: once run_bd_init_pinned has returned, the
    # database's schema is now genuinely present, so whichever process is
    # next in line for this lock will see that in its own revalidation and
    # correctly refuse to force again — it does not also need to wait out
    # this process's own settle/verification below.
    release_init_lock

    # Re-register post-init: if bd init didn't catalog-register the DB
    # (server-mode quirk), do it now. After a successful bd init this is a
    # no-op via the USE check inside ensure_database_registered. Failure
    # here means bd init claimed success but the server can't see the DB —
    # equally a hard stop, equally previously swallowed by `|| true`.
    if ! ensure_database_registered "$dolt_database"; then
        die "Dolt database '$dolt_database' is unreachable on the server after bd init reported success; see warnings above. probable causes: server crashed mid-init, port collision, or stale catalog state."
    fi

    # GC owns canonical metadata/config normalization after this backend
    # bridge returns. Keep bd-specific config/migration here only.
    ensure_beads_dir_permissions "$dir"
    if ! wait_for_bd_runtime_schema "$dolt_database"; then
        if [ "${GC_BD_INIT_RETRY:-0}" != "1" ]; then
            # Keep the canonical metadata for the re-exec: bd >= 1.2 reads a
            # dolt root with no metadata beside it as a pre-1.0 workspace
            # ("legacy Dolt workspace detected") and refuses to init it. The
            # re-exec's schema-missing branch re-seeds with a forced init.
            echo "warning: bd schema for '$dolt_database' not visible after init; retrying init" >&2
            GC_BD_INIT_RETRY=1 exec "$0" init "$dir" "$prefix" "$dolt_database"
            die "failed to re-exec init for $dir"
        fi
        die "bd schema not visible for $dolt_database after init"
    fi

    # Configure custom bead types without invoking `bd config set`, which can
    # spend tens of seconds in auto-migrate on populated stores. The canonical
    # .beads/config.yaml types.custom line is now Go-owned (EnsureCanonicalConfig);
    # here we only register the types in bd's runtime SQL state (the config row
    # and, when bd has populated it, the custom_types table).
    ensure_bd_runtime_custom_types "$dolt_database" "$custom_types"

    # Keep bd's runtime config in sync with GC's canonical prefix. This is
    # compatibility state for raw bd operations, not a second GC authority.
    ensure_bd_runtime_issue_prefix "$dolt_database" "$prefix"

    ensure_project_identity "$dir"

    # Drop orphan database created by bd init (upstream gt-sv1h) only after
    # the pinned database schema is visible. Some bd builds appear to stage
    # schema work before the pinned catalog entry is fully adopted; deleting
    # beads_<prefix> too early can discard the only initialized schema.
    local orphan_db="beads_${prefix}"
    if [ "$orphan_db" != "$dolt_database" ]; then
        server_sql "DROP DATABASE IF EXISTS \`$orphan_db\`" >/dev/null 2>&1 || true
    fi

    normalize_scope_after_init "$dir" "$prefix" "$dolt_database"
}


scope_store_dir() {
    if [ -n "${GC_STORE_ROOT:-}" ]; then
        printf '%s\n' "$GC_STORE_ROOT"
        return
    fi
    printf '%s\n' "$GC_CITY_PATH"
}

op_store_bridge() {
    local scope_dir host gc_bin
    scope_dir=$(scope_store_dir)
    host=$(connect_host)

    gc_bin=$(resolve_gc_bin)
    if [ -z "$gc_bin" ]; then
        die "gc binary not found for exec store operations"
    fi

    GC_DOLT_PASSWORD="$DOLT_PASSWORD"     BEADS_DOLT_PASSWORD="$DOLT_PASSWORD"     "$gc_bin" bd-store-bridge         --dir "$scope_dir"         --host "$host"         --port "$DOLT_PORT"         --user "$DOLT_USER"         "$@"
    return $?
}
# health_data_read_gate fails the health check when the gc helper's data-read
# probe could not read a pre-existing dolt-ignored table (a lost chunk: catalog
# queries and the probe's own table stay green while bd's tables are unreadable).
# An inconclusive read only warns. Only the gc helper path reports this; the
# shell-native fallback has no data-read probe.
health_data_read_gate() {
    if [ -n "${GC_HEALTH_DATA_READ_ERROR:-}" ]; then
        die "dolt data read probe failed: $GC_HEALTH_DATA_READ_ERROR"
    fi
    if [ -n "${GC_HEALTH_DATA_READ_WARNING:-}" ]; then
        echo "warning: dolt data read probe inconclusive: $GC_HEALTH_DATA_READ_WARNING" >&2
    fi
}

# health_store_open_gate exercises bd's own store-open path (bd ping opens the
# store and runs a trivial query): a server that answers SQL can still hand bd a
# store it cannot open.
health_store_open_gate() {
    local out
    [ -d "$GC_CITY_PATH/.beads" ] || return 0
    if ! out=$(run_bd_pinned "$GC_CITY_PATH" ping 2>&1); then
        die "bd store-open probe failed (bd ping): $out"
    fi
}

op_health() {
    local conn_count="" read_only_status health_db health_data_dir db_failure

    # TCP check.
    if ! tcp_check; then
        die "dolt server not reachable on $(connect_host):$DOLT_PORT"
    fi

    health_db=$(city_health_database)
    health_data_dir=""
    [ -n "$health_db" ] && health_data_dir=$(city_health_data_dir)

    if load_health_check_from_gc "$health_db" "$health_data_dir"; then
        if [ "$GC_HEALTH_QUERY_READY" != "true" ]; then
            die "dolt query probe failed (information_schema.SCHEMATA)"
        fi
        # Fail closed: a requested database the helper did not report ready
        # is unhealthy, whether it reported a failure or nothing at all.
        if [ -n "$health_db" ] && [ "$GC_HEALTH_DATABASE_READY" != "true" ]; then
            die "dolt city database unavailable: ${GC_HEALTH_DATABASE_ERROR:-health check did not report database \"$health_db\"}"
        fi
        if ! is_remote && [ "$GC_HEALTH_READ_ONLY" = "true" ]; then
            die "dolt server is in read-only mode"
        fi
        if ! is_remote && [ "$GC_HEALTH_READ_ONLY" = "unknown" ]; then
            echo "warning: dolt read-only probe inconclusive" >&2
        fi
        health_data_read_gate
        conn_count="$GC_HEALTH_CONNECTION_COUNT"
    else
        # Query probe.
        if ! do_query_probe; then
            die "dolt query probe failed (information_schema.SCHEMATA)"
        fi

        if [ -n "$health_db" ] && ! db_failure=$(check_city_database "$health_db" "$health_data_dir"); then
            die "dolt city database unavailable: $db_failure"
        fi

        # Imposter detection disabled: TCP + query probe passed, server is
        # healthy. False-positive imposter kills (caused by inherited supervisor
        # fds and stale state files) were actively harmful — killing the
        # managed dolt server and losing all in-flight work.

        # Read-only detection (local only).
        if ! is_remote; then
            set +e
            check_read_only
            read_only_status=$?
            set -e
            case "$read_only_status" in
                0) die "dolt server is in read-only mode" ;;
                1) ;;
                *) echo "warning: dolt read-only probe inconclusive" >&2 ;;
            esac
        fi

        # Connection capacity warning (non-fatal, single query).
        conn_count=$(get_connection_count 2>/dev/null) || conn_count=""
    fi

    health_store_open_gate

    if [ -n "$conn_count" ] && [ "$conn_count" -ge 800 ] 2>/dev/null; then
        echo "warning: connection count ($conn_count) near capacity (80% of 1000)" >&2
    fi
}

# op_probe checks if the dolt server is available.
# Exit 0 = running, exit 2 = not running.
op_probe() {
    if is_remote; then
        # Remote server — check TCP.
        if tcp_check; then
            exit 0
        else
            exit 2
        fi
    fi

    if load_probe_managed_from_gc; then
        if [ "$GC_PROBE_RUNNING" = "true" ]; then
            exit 0
        fi
        exit 2
    fi

    # Local server — check port holder and verify identity.
    local holder
    if load_managed_process_inspection_from_gc; then
        holder="$GC_PORT_HOLDER_PID"
        if [ -n "$holder" ]; then
            if [ "$GC_PORT_HOLDER_OWNED" = true ] && tcp_check; then
                exit 0
            fi
            exit 2
        fi
    fi
    holder=$(find_port_holder)
    if [ -z "$holder" ]; then
        exit 2
    fi

    # Verify it's our server.
    if verify_our_server "$holder" && tcp_check; then
        exit 0
    fi

    # Imposter or unreachable.
    exit 2
}

enospc_helper="$(CDPATH= cd -- "$(dirname "$0")" && pwd)/dolt-enospc.sh"
if [ -r "$enospc_helper" ]; then
    . "$enospc_helper"
else
    # Some focused shell harnesses execute gc-beads-bd's prelude as a single
    # temporary file without sibling assets. Keep the production helper as the
    # canonical copy, but preserve the same detector behavior for those harnesses.
    recovery_should_skip_due_to_enospc() {
        [ -n "${LOG_FILE:-}" ] && [ -r "$LOG_FILE" ] || return 1
        tail -n 1000 "$LOG_FILE" 2>/dev/null \
            | grep -qE 'no space left on device|copy_file_range:.*no space|ENOSPC' \
            || return 1
        enospc_disk_has_headroom && return 1
        return 0
    }

    enospc_disk_has_headroom() {
        enospc_dir="${DATA_DIR:-}"
        if [ -z "$enospc_dir" ] || [ ! -d "$enospc_dir" ]; then
            enospc_dir=$(dirname "$LOG_FILE")
        fi
        enospc_floor="${GC_DOLT_WARN_FREE_BYTES:-2147483648}"
        case "$enospc_floor" in
            ''|*[!0-9]*) enospc_floor=2147483648 ;;
        esac
        # Read the floor as decimal: shell arithmetic takes a leading 0 as octal.
        enospc_floor=$(printf '%s' "$enospc_floor" | sed 's/^0*//')
        [ -n "$enospc_floor" ] || enospc_floor=0
        # More than 18 digits can overflow shell arithmetic.
        [ "${#enospc_floor}" -le 18 ] || enospc_floor=2147483648
        # 0 means "no disk warning" to gc; it must not switch the skip off.
        [ "$enospc_floor" -gt 0 ] || enospc_floor=2147483648
        enospc_avail_kb=$(df -Pk "$enospc_dir" 2>/dev/null | awk 'NR == 2 { print $4 }')
        case "$enospc_avail_kb" in
            ''|*[!0-9]*) return 1 ;;
        esac
        [ "$enospc_avail_kb" -ge $(( (enospc_floor + 1023) / 1024 )) ]
    }
fi

fsync_stall_helper="$(CDPATH= cd -- "$(dirname "$0")" && pwd)/dolt-fsync-stall.sh"
if [ -r "$fsync_stall_helper" ]; then
    . "$fsync_stall_helper"
else
    # Focused shell harnesses can run gc-beads-bd without sibling assets. The
    # production helper is the only copy of the detector, so say that the
    # guard is missing rather than silently dropping it.
    recovery_should_skip_due_to_fsync_stall() {
        echo "warning: fsync-stall guard skipped: dolt-fsync-stall.sh not found beside gc-beads-bd" >&2
        return 1
    }
fi

# op_recover stops the dolt server, restarts it, and verifies health.
op_recover() {
    local read_only_status recover_db recover_data_dir recover_db_failure

    if is_remote; then
        die "recovery not supported for remote dolt servers"
    fi

    admit_managed_start

    # Skip auto-recovery when dolt has been failing due to disk exhaustion.
    # Restarting dolt does not free disk space, and the recovery cycle
    # itself amplifies the failure: each restart triggers a conjoin/backup
    # sync that writes another partial table file to the backup remote.
    # Require manual intervention (free disk space) before recovery
    # resumes; the skip lifts once the data dir is back above the free-space
    # floor (see dolt-enospc.sh). See gastownhall/gascity#2158.
    if recovery_should_skip_due_to_enospc; then
        echo "skipping dolt recovery: recent dolt log shows ENOSPC — manual intervention required" >&2
        echo "  free disk space, then re-run health checks" >&2
        die "dolt recovery skipped: ENOSPC detected"
    fi

    # Skip recovery while the data directory's fsync is stalled. One stalled
    # commit fsync freezes the whole Dolt server, so a live but unresponsive
    # Dolt is waiting on storage; restarting it cannot fix that and adds
    # recovery fsync load. A managed Dolt that is running but not yet
    # listening (a stall-slowed relaunch) is exposed the same way, so the gate
    # is "a Dolt is running", not "the port answers". Nothing to protect when
    # neither holds.
    if { tcp_check || [ -n "$(find_dolt_pid)" ]; } && recovery_should_skip_due_to_fsync_stall; then
        echo "skipping dolt recovery: the data directory's fsync is stalled; Dolt is waiting on storage, a restart cannot fix that" >&2
        echo "  see docs/troubleshooting/dolt-storage-stalls.md; use gc dolt restart --force only if a restart is still required" >&2
        die "dolt recovery skipped: storage stall"
    fi

    # Skip recovery when the server answers SQL and the city database has a
    # fault a restart cannot repair. A restart cannot recreate or repair a
    # database, and each health tick that failed would restart the shared
    # server again. A probe that timed out or lost its connection, or a
    # failing write path, still gets recovery.
    if recover_db_failure=$(city_database_unavailable_on_answering_server); then
        recover_db=$(city_health_database)
        echo "skipping dolt recovery: the server answers but city database '$recover_db' is unavailable: $recover_db_failure" >&2
        echo "  a restart cannot recreate or repair a database; restore it, or run gc dolt restart if it is on disk but not loaded" >&2
        die "dolt recovery skipped: city database '$recover_db' unavailable"
    fi

    if load_recover_managed_from_gc; then
        if [ "$GC_RECOVER_DIAGNOSED_READ_ONLY" = "true" ]; then
            echo "detected read-only dolt server — restarting" >&2
        fi
        DOLT_PORT="$GC_RECOVER_PORT"
        # The helper's recovery health check proves only the server. A
        # server that answers SQL while the city database is still missing
        # or unreadable is not recovered.
        recover_db=$(city_health_database)
        if [ -n "$recover_db" ]; then
            recover_data_dir=$(city_health_data_dir)
            if load_health_check_from_gc "$recover_db" "$recover_data_dir"; then
                if [ "$GC_HEALTH_DATABASE_READY" != "true" ]; then
                    die "dolt city database still unavailable after recovery: ${GC_HEALTH_DATABASE_ERROR:-health check did not report database \"$recover_db\"}"
                fi
            elif ! recover_db_failure=$(check_city_database "$recover_db" "$recover_data_dir"); then
                die "dolt city database still unavailable after recovery: $recover_db_failure"
            fi
        fi
        return 0
    elif [ "$GC_RECOVER_MANAGED_USED" = "true" ]; then
        if [ "$GC_RECOVER_DIAGNOSED_READ_ONLY" = "true" ]; then
            echo "detected read-only dolt server — restarting" >&2
        fi
        DOLT_PORT="$GC_RECOVER_PORT"
        if [ "$GC_RECOVER_DEFERRED" = "true" ]; then
            echo "dolt recovery via gc helper failed${GC_RECOVER_HELPER_ERROR:+: $GC_RECOVER_HELPER_ERROR}" >&2
            exit "$GC_DEFERRED_EXIT"
        fi
        die "dolt recovery via gc helper failed${GC_RECOVER_HELPER_ERROR:+: $GC_RECOVER_HELPER_ERROR}"
    fi

    # Diagnose: check for read-only before stopping.
    if tcp_check; then
        if load_health_check_from_gc; then
            if [ "$GC_HEALTH_READ_ONLY" = "true" ]; then
                echo "detected read-only dolt server — restarting" >&2
            fi
        else
            set +e
            check_read_only
            read_only_status=$?
            set -e
            case "$read_only_status" in
                0) echo "detected read-only dolt server — restarting" >&2 ;;
                2) echo "dolt read-only probe inconclusive before recovery" >&2 ;;
            esac
        fi
    fi

    # Stop.
    op_stop_impl || true

    # Clean startup artifacts before restart.
    run_preflight_cleanup

    # Wait a moment for cleanup.
    sleep 1

    # Restart.
    op_start

    # Verify health.
    op_health
}

# op_stop_impl is the internal stop implementation (no exit on "not running").
op_stop_impl() {
    GC_STOP_HAD_PID="false"
    if is_remote; then
        return 0
    fi

    if load_stop_managed_from_gc; then
        return 0
    elif [ "$GC_STOP_MANAGED_USED" = "true" ]; then
        return 1
    fi

    local pid owned holder
    owned="false"
    if ! load_managed_process_inspection_from_gc; then
        pid=$(find_dolt_pid)
        if [ -n "$pid" ] && verify_our_server "$pid"; then
            owned="true"
        else
            holder=$(find_port_holder)
            if [ -n "$holder" ] && verify_our_server "$holder"; then
                pid="$holder"
                owned="true"
            else
                pid=""
            fi
        fi
    else
        if [ -n "${GC_MANAGED_PID:-}" ] && [ "${GC_MANAGED_OWNED:-false}" = "true" ]; then
            pid="$GC_MANAGED_PID"
            owned="true"
        elif [ -n "${GC_PORT_HOLDER_PID:-}" ] && [ "${GC_PORT_HOLDER_OWNED:-false}" = "true" ]; then
            pid="$GC_PORT_HOLDER_PID"
            owned="true"
        else
            pid=""
        fi
    fi
    if [ -z "$pid" ] || [ "$owned" != "true" ]; then
        # No controllable process, but a crashed server's flushing descendant
        # can still hold the store lock. The stop contract says success means
        # the data dir is released — fail closed instead of green-lighting a
        # mid-flush data-dir consumer (gastownhall/gascity#3174).
        wait_dolt_data_lock_free || return 1
        # No process found — clean up state files.
        save_state 0 false
        rm -f "$PID_FILE"
        return 0
    fi
    GC_STOP_HAD_PID="true"

    drain_connections_before_stop

    # SIGTERM and wait (60 × 500ms = 30s grace, matching the gc helper's
    # default dolt_stop_timeout), then a
    # lock-gated force kill: SIGKILL is only safe when the dolt exclusive
    # store lock is free — a holder is mid-flush, and killing it tears the
    # noms journal (gastownhall/gascity#3174). graceful_stop_owned_pid also
    # blocks until the lock is released after exit, so a follow-up start
    # cannot bind the data_dir mid-flush.
    graceful_stop_owned_pid "$pid" || return 1

    # Clean up state files.
    save_state 0 false
    rm -f "$PID_FILE"
}

# op_stop stops the dolt server.
op_stop() {
    if is_remote; then
        exit 2
    fi

    if ! op_stop_impl; then
        die "failed to stop managed dolt server"
    fi
    if [ "$GC_STOP_HAD_PID" != "true" ]; then
        exit 2
    fi
}

# op_shutdown is a legacy alias for stop.
op_shutdown() {
    op_stop
}

# provider_owned_scope_dir resolves the scope carried by GC's provider adapter.
# The legacy wrapper always manages the city-wide Dolt runtime; provider-owned
# scopes instead let bd own its own server or proxied UOW lifecycle.
provider_owned_scope_dir() {
    [ -n "${BEADS_DIR:-}" ] || die "provider-owned beads operation requires BEADS_DIR"
    dirname "$BEADS_DIR"
}

provider_owned_transport() {
    local dir="$1"
    case "${GC_BEADS_TRANSPORT:-}" in
        direct|proxied) printf '%s\n' "$GC_BEADS_TRANSPORT" ;;
        '')
            if scope_is_proxied "$dir"; then
                printf '%s\n' proxied
            else
                printf '%s\n' direct
            fi
            ;;
        *) die "invalid provider-owned beads transport: $GC_BEADS_TRANSPORT" ;;
    esac
}

# provider_owned_scope_is_local reads durable bd topology instead of guessing
# from a loopback address. GC_BEADS_TARGET is present only while a pending
# initialization is being completed; ready scopes derive ownership from the
# binding bd wrote in the scope itself.
provider_owned_scope_is_local() {
    local dir="$1" config sidecar metadata
    case "${GC_BEADS_TARGET:-}" in
        local) return 0 ;;
        external) return 1 ;;
    esac
    config="$dir/.beads/config.yaml"
    [ -f "$config" ] || return 1

    # bd persists proxied-external topology in its client-info sidecar. The
    # endpoint must not be inferred from the loopback proxy listener.
    if scope_is_proxied "$dir"; then
        sidecar="$dir/.beads/proxied_server_client_info.json"
        [ -f "$sidecar" ] && grep -Eq '"external"[[:space:]]*:' "$sidecar" && return 1
        return 0
    fi

    # A direct scope bd initialized against someone else's server records that
    # upstream in its own metadata. That binding is the authority here, the
    # same way the sidecar is for a proxied one: without it a direct-external
    # scope read as local and `gc stop` issued a lifecycle command for a Dolt
    # nobody here started.
    metadata="$dir/.beads/metadata.json"
    if [ -f "$metadata" ] && grep -Eq '"dolt_server_(host|socket)"[[:space:]]*:[[:space:]]*"[^"]' "$metadata"; then
        return 1
    fi

    # Legacy GC-managed direct scopes deliberately disable bd auto-start to
    # prevent a competing server, but GC still owns their local lifecycle.
    local origin
    origin=$(beads_config_value "$config" gc.endpoint_origin)
    if [ "$origin" = "managed_city" ]; then
        return 0
    fi
    # A direct canonical endpoint is local only when bd's own persisted
    # auto-start policy says it owns the process. This keeps transferred local
    # loopback scopes local without treating external loopback endpoints as
    # GC-owned.
    if [ "$origin" = "city_canonical" ]; then
        [ "$(beads_config_value "$config" dolt.auto-start)" = "true" ]
        return $?
    fi
    if [ "$origin" = "explicit" ] ||
        [ -n "$(beads_config_value "$config" dolt.host)" ] ||
        [ -n "$(beads_config_value "$config" dolt.port)" ] ||
        [ -n "$(beads_config_value "$config" dolt.socket)" ]; then
        return 1
    fi
    return 0
}

# pin_proxied_shared_server_off keeps a gc-owned proxied scope out of bd's
# user-level shared-server mode. A `dolt.shared-server: true` in
# ~/.beads/config.yaml or ~/.config/bd/config.yaml would otherwise root the
# scope's proxy and Dolt child in ~/.beads/shared-server -- one Dolt root for
# every city on the host, so two cities' hq stores become one database.
# BD_DOLT_SHARED_SERVER is bd's env binding for the config key and outranks
# every config file; BEADS_DOLT_SHARED_SERVER is bd's separate switch, read
# before config and only for 1/true, so an inherited value is neutralized
# rather than trusted. Mirrors applyProxiedSharedServerOptOut in cmd/gc.
# Applied only to scopes gc owns: a scope being initialized through gc, or one
# whose config.yaml carries gc's pin (scope_pins_shared_server_off). A proxied
# scope gc merely found keeps the operator's resolution, so this script's bd
# and an agent's bd never split one store across two Dolt roots.
pin_proxied_shared_server_off() {
    export BEADS_DOLT_SHARED_SERVER=0
    export BD_DOLT_SHARED_SERVER=false
}

# scope_pins_shared_server_off succeeds when the scope's .beads/config.yaml
# sets dolt.shared-server: false -- the pin gc writes into every gc-owned
# proxied scope (nested form), or bd's flat dotted spelling.
scope_pins_shared_server_off() {
    local cfg="$1/.beads/config.yaml"
    [ -f "$cfg" ] || return 1
    awk '
        { sub(/\r$/, "") }
        /^[^[:space:]#]/ { in_dolt = ($0 ~ /^dolt:[[:space:]]*(#.*)?$/) }
        in_dolt && /^[[:space:]]+shared-server:[[:space:]]*false[[:space:]]*(#.*)?$/ { found = 1 }
        /^dolt\.shared-server:[[:space:]]*false[[:space:]]*(#.*)?$/ { found = 1 }
        END { exit(found ? 0 : 1) }
    ' "$cfg"
}

run_provider_owned_bd() {
    local dir="$1"
    shift
    (
        cd "$dir" || exit 1
        export BEADS_DIR="$dir/.beads"
        if [ "${GC_BEADS_PROVIDER_INIT:-}" != "1" ] || [ "${GC_BEADS_TARGET:-}" = "local" ]; then
            # A completed bd binding owns its endpoint. Do not let the legacy
            # GC-managed projection override it. A direct external init is
            # the one exception: bd needs its supplied endpoint to write that
            # binding in the first place.
            unset GC_DOLT GC_DOLT_HOST GC_DOLT_PORT GC_DOLT_USER GC_DOLT_PASSWORD
            unset GC_DOLT_DATA_DIR GC_DOLT_LOG_FILE GC_DOLT_STATE_FILE GC_DOLT_PID_FILE GC_DOLT_LOCK_FILE GC_DOLT_CONFIG_FILE
            unset BEADS_DOLT_SERVER_HOST BEADS_DOLT_SERVER_PORT BEADS_DOLT_SERVER_SOCKET
            unset BEADS_DOLT_AUTO_START
        fi
        if [ "${GC_BEADS_TRANSPORT:-}" = "proxied" ]; then
            export BEADS_DOLT_PROXIED_SERVER=1
        else
            # A direct ready binding must not inherit a proxy selector from
            # the parent process. The binding determines its own transport.
            unset BEADS_DOLT_PROXIED_SERVER
        fi
        # A scope gc is initializing as proxied is gc-owned by construction.
        # Any other proxied scope is pinned only when its config.yaml carries
        # gc's pin (gc-owned); a found workspace keeps its own resolution.
        # Known corner: a found scope whose own config already says
        # shared-server: false (e.g. a clone of a gc city) under an explicitly
        # exported BEADS_DOLT_SHARED_SERVER=1 is neutralized here (local),
        # while gc's runtime env and an agent's bd honour the =1 (shared).
        # That split needs the operator to force the mode on by env.
        if [ "${GC_BEADS_PROVIDER_INIT:-}" = "1" ] && [ "${GC_BEADS_TRANSPORT:-}" = "proxied" ]; then
            pin_proxied_shared_server_off
        elif { [ "${GC_BEADS_TRANSPORT:-}" = "proxied" ] || scope_is_proxied "$dir"; } && scope_pins_shared_server_off "$dir"; then
            pin_proxied_shared_server_off
        fi
        trace_bd_argv "$@"
        "${BD_BIN:-bd}" "$@"
    )
}

op_provider_owned_init() {
    local dir="$1" prefix="$2" database="${3:-}"
    [ -n "$dir" ] && [ -n "$prefix" ] || die "usage: gc-beads-bd init <dir> <prefix> [dolt_database]"
    case "${GC_BEADS_TRANSPORT:-}:${GC_BEADS_TARGET:-}" in
        direct:local|direct:external)
            set -- init --init-if-missing --quiet --server
            if [ "${GC_BEADS_TARGET:-}" = "external" ]; then
                # bd persists the endpoint it is given at init and nowhere
                # else: --server-host/--server-port land in metadata.json as
                # dolt_server_host/dolt_server_port, which is the whole
                # binding. Handing bd only --external left it on its own
                # default, starting a local sql-server beside the city and
                # writing a binding that named no upstream — so every later
                # command talked to that local server while the operator had
                # asked for someone else's.
                set -- "$@" --external
                if [ -n "${BEADS_DOLT_SERVER_SOCKET:-}" ]; then
                    set -- "$@" --server-socket "$BEADS_DOLT_SERVER_SOCKET"
                else
                    [ -n "${GC_DOLT_HOST:-}" ] && [ -n "${GC_DOLT_PORT:-}" ] || die "direct-external init requires GC_DOLT_HOST and GC_DOLT_PORT"
                    set -- "$@" --server-host "$GC_DOLT_HOST" --server-port "$GC_DOLT_PORT"
                fi
            fi
            ;;
        proxied:local|proxied:external)
            # Both targets own a LOCAL proxy and its Dolt child; only the data
            # upstream differs. bd retires that pair after the idle timeout gc
            # resolved for this scope and projected as
            # GC_BEADS_PROXIED_IDLE_TIMEOUT; the next bd command restarts it,
            # and the stop op retires it explicitly. "0" is bd's
            # IdleTimeoutNever and lands in the client-info sidecar as
            # "idle_timeout": -1; a finite value lands as nanoseconds.
            require_proxied_idle_timeout
            set -- init --init-if-missing --quiet --proxied-server --proxied-server-idle-timeout "$GC_BEADS_PROXIED_IDLE_TIMEOUT"
            if [ "${GC_BEADS_TARGET:-}" = "external" ]; then
                if [ -n "${GC_BEADS_PROXY_EXTERNAL_SOCKET:-}" ]; then
                    set -- "$@" --proxied-server-external-socket-path "$GC_BEADS_PROXY_EXTERNAL_SOCKET"
                else
                    [ -n "${GC_BEADS_PROXY_EXTERNAL_HOST:-}" ] && [ -n "${GC_BEADS_PROXY_EXTERNAL_PORT:-}" ] || die "proxied-external init requires GC_BEADS_PROXY_EXTERNAL_HOST and GC_BEADS_PROXY_EXTERNAL_PORT"
                    set -- "$@" --proxied-server-external-host "$GC_BEADS_PROXY_EXTERNAL_HOST" --proxied-server-external-port "$GC_BEADS_PROXY_EXTERNAL_PORT"
                fi
            fi
            ;;
        *) die "invalid provider-owned beads transport/target: ${GC_BEADS_TRANSPORT:-}/${GC_BEADS_TARGET:-}" ;;
    esac
    set -- "$@" -p "$prefix" --skip-hooks --skip-agents
    [ -n "$database" ] && set -- "$@" --database "$database"
    set -- "$@" "$dir"
    # Registering gc's bead vocabulary with the new store is deliberately NOT
    # done here. ga-5mym bans `bd config set` from this script because it runs
    # under the provider op timeout; cmd/gc owns that step (see
    # registerProviderOwnedScopeCustomTypes) alongside the canonical config it
    # writes for the same scope.
    local anchored=false status=0
    if anchor_fresh_beads_dir "$dir"; then
        anchored=true
    fi
    # BD_NO_REMOTE_ADOPT: see the note above run_bd_init_pinned.
    GC_BEADS_PROVIDER_INIT=1 BD_NO_REMOTE_ADOPT=1 run_provider_owned_bd "$dir" "$@" || status=$?
    if [ "$status" -ne 0 ]; then
        if [ "$anchored" = true ]; then
            release_fresh_beads_dir_anchor "$dir"
        fi
        return "$status"
    fi
    # The normal managed path allocates DOLT_PORT after provider-owned dispatch.
    # Preserve only a direct external TCP endpoint here; local init and a
    # socket init (bd was handed --server-socket, which wins over any
    # inherited GC_DOLT_PORT) reconcile from the binding bd persisted.
    if [ "${GC_BEADS_TRANSPORT:-}" = "direct" ] && [ "${GC_BEADS_TARGET:-}" = "external" ] &&
        [ -z "${BEADS_DOLT_SERVER_SOCKET:-}" ]; then
        DOLT_PORT="${GC_DOLT_PORT:-$DOLT_PORT}"
    fi
    # gc's ProviderRoot must resolve the proxy root under the same
    # shared-server opt-out bd ran under in run_provider_owned_bd, or an
    # inherited BEADS_DOLT_SHARED_SERVER=1 sends it to a different root.
    # This is the op's last step, so exporting in this process is safe.
    if [ "${GC_BEADS_TRANSPORT:-}" = "proxied" ]; then
        pin_proxied_shared_server_off
    fi
    ensure_project_identity "$dir"
}

# anchor_fresh_beads_dir makes BEADS_DIR authoritative for a scope bd has not
# initialized yet. bd honors BEADS_DIR only once that directory already holds
# a project file (metadata.json, config.yaml, dolt/, embeddeddolt/ or *.db —
# beads internal/beads FindBeadsDir/hasBeadsProjectFiles); an empty or missing
# .beads is skipped and bd falls back to walking up from the CWD. A scope
# created anywhere below another bd workspace (a city inside a repo that uses
# beads, or under a home directory with ~/.beads) then binds that ancestor:
# `bd init --init-if-missing --database <db>` aborts with "workspace already
# initialized as database <ancestor>", and without --database it would
# silently reuse the ancestor's store. An empty config.yaml is the smallest
# project file that pins resolution to this scope, and bd init never reads it
# as "already initialized". What bd then does with it depends on the
# transport: proxied init replaces it with bd's all-comment template, direct
# init keeps the existing file and writes the settings it persists
# (dolt.mode, sync.remote, ...) into it. Either way the result matches a
# clean-directory init.
#
# The anchor is created exclusively (noclobber) under a 077 umask, so it can
# never truncate a config.yaml that appeared after the checks, and it is never
# briefly world-readable.
#
# Returns 0 only when it created the anchor, so a caller whose bd init fails
# can remove it again: a leftover config.yaml reads as a persisted beads
# identity to gc (scopeHasPersistedBeadsIdentity) and would misclassify the
# retry.
anchor_fresh_beads_dir() {
    local dir="$1" beads_dir db
    beads_dir="$dir/.beads"
    if [ -e "$beads_dir/metadata.json" ] || [ -e "$beads_dir/config.yaml" ] ||
        [ -d "$beads_dir/dolt" ] || [ -d "$beads_dir/embeddeddolt" ]; then
        return 1
    fi
    # Mirror bd's own *.db rule: vc.db and backups do not count.
    for db in "$beads_dir"/*.db; do
        [ -e "$db" ] || continue
        case "${db##*/}" in
        vc.db | *.backup*) ;;
        *) return 1 ;;
        esac
    done
    ensure_beads_dir_permissions "$dir"
    if ! (umask 077 && set -C && : > "$beads_dir/config.yaml") 2>/dev/null; then
        # Lost the race to another writer: its file already anchors the scope,
        # and it is not ours to remove.
        [ -e "$beads_dir/config.yaml" ] && return 1
        die "failed to create $beads_dir/config.yaml"
    fi
    return 0
}

# release_fresh_beads_dir_anchor removes the anchor anchor_fresh_beads_dir
# created, but only while it is still the empty file this script wrote.
release_fresh_beads_dir_anchor() {
    local config="$1/.beads/config.yaml"
    if [ -f "$config" ] && [ ! -s "$config" ] && [ ! -e "$1/.beads/metadata.json" ]; then
        rm -f "$config"
    fi
}

# provider_owned_retire_local_dolt retires the local Dolt lifecycle bd owns for
# a scope. gc stop must be re-runnable, so "there was nothing to stop" is
# success: bd's proxied path already reports that as exit 0, but the direct
# path exits 1 with "dolt server is not running". Any other failure still
# surfaces with bd's own diagnostics.
provider_owned_retire_local_dolt() {
    local dir="$1" out status
    set +e
    out=$(run_provider_owned_bd "$dir" dolt stop 2>&1)
    status=$?
    set -e
    if [ "$status" -eq 0 ]; then
        if [ -n "$out" ]; then
            printf '%s\n' "$out"
        fi
        return 0
    fi
    case "$out" in
        *"not running"*|*"no server"*) return 0 ;;
    esac
    printf '%s\n' "$out" >&2
    return "$status"
}

# provider_owned_proxy_root prints the physical Dolt root a proxied scope's
# lifecycle commands act on, or nothing when the scope has no proxied binding
# yet. bd resolves that root from the client-info sidecar's root_path (see
# internal/doltserver physical-root resolution: env, then sidecar, then the
# scope's own data dir), and `bd dolt stop` shuts down whatever is serving it.
provider_owned_proxy_root() {
    local dir="$1" sidecar root
    sidecar="$dir/.beads/proxied_server_client_info.json"
    [ -f "$sidecar" ] || return 0
    root=$(sed -n 's/.*"root_path"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$sidecar" | head -n 1)
    [ -n "$root" ] || return 0
    case "$root" in
        /*) ;;
        # bd resolves a relative root_path against BEADS_DIR, not the scope
        # root (internal/configfile resolveSidecarPath -> Join(beadsDir, p)),
        # and cmd/gc/beads_scope_ownership.go does the same. Joining to the
        # scope root instead put the answer one directory too high, so a rig
        # whose sidecar names the city's shared root compared unequal and its
        # recover ran `bd dolt stop` — which bd resolves the sidecar's way,
        # retiring the proxy and Dolt child serving hq and every rig.
        *) root="$dir/.beads/$root" ;;
    esac
    # Physical resolution so two spellings of one directory compare equal: a
    # migrated rig's root_path is the city's, reached through `..` segments.
    (cd "$root" 2>/dev/null && pwd -P) || printf '%s\n' "$root"
}

# provider_owned_scope_shares_city_proxy_root reports whether this scope's proxy
# root is the city's rather than its own.
#
# `gc beads city migrate-proxied` points every rig's Dolt data dir at the city's
# .beads/dolt, so one proxy and one Dolt child serve hq and every rig. bd is
# given only BEADS_DIR, and it resolves the root to stop from the sidecar, so a
# rig-scoped `bd dolt stop` in that shape is a city-wide one.
provider_owned_scope_shares_city_proxy_root() {
    local dir="$1" scope_dir city_dir scope_root city_root
    [ -n "${GC_CITY_PATH:-}" ] || return 1
    scope_dir=$(cd "$dir" 2>/dev/null && pwd -P) || return 1
    city_dir=$(cd "$GC_CITY_PATH" 2>/dev/null && pwd -P) || return 1
    # The city scope owns the shared root; it is the one scope allowed to cycle it.
    [ "$scope_dir" != "$city_dir" ] || return 1
    scope_root=$(provider_owned_proxy_root "$dir")
    [ -n "$scope_root" ] || return 1
    city_root=$(provider_owned_proxy_root "$GC_CITY_PATH")
    [ -n "$city_root" ] || return 1
    [ "$scope_root" = "$city_root" ]
}

# provider_owned_data_root prints the directory whose filesystem a retire of
# this scope's local Dolt would stall on, for the transport the caller exported:
# a proxied scope's physical proxy root (its own .beads before a sidecar names
# one), a direct scope's .beads/dolt (else its .beads).
provider_owned_data_root() {
    local dir="$1" root=""
    if [ "${GC_BEADS_TRANSPORT:-}" = proxied ]; then
        root=$(provider_owned_proxy_root "$dir")
        [ -n "$root" ] || root="$dir/.beads"
    else
        root="$dir/.beads/dolt"
        [ -d "$root" ] || root="$dir/.beads"
    fi
    (cd "$root" 2>/dev/null && pwd -P) || printf '%s\n' "$root"
}

# provider_owned_recover_retire is the retire step of a provider-owned recover.
# While the scope's data root has a stalled fsync it retires nothing: a restart
# cannot fix a storage stall and adds recovery load to it (rule D4(iii) of
# ga-8ws1ne). It returns 0 either way so the ping that follows still runs and
# the op reports the store's real state. Intentional stop/shutdown never come
# through here.
provider_owned_recover_retire() {
    local dir="$1" data_root
    data_root=$(provider_owned_data_root "$dir")
    if (DATA_DIR="$data_root"; recovery_should_skip_due_to_fsync_stall); then
        echo "skipping dolt retire for $dir: storage stall; the data directory's fsync is stalled and a restart cannot fix that" >&2
        echo "  see docs/troubleshooting/dolt-storage-stalls.md; use gc dolt restart --force only if a restart is still required" >&2
        return 0
    fi
    provider_owned_retire_local_dolt "$dir"
}

op_provider_owned_lifecycle() {
    local op="$1" dir transport local_scope=false
    dir=$(provider_owned_scope_dir)
    # A scope with no store has nothing left to retire. This is the half-built
    # shape an interrupted `gc rig add` leaves: the ownership journal records a
    # still-initializing path, and `bd init` then failed, so there is a journaled
    # root with either no directory at all or a directory with no .beads.
    #
    # Both are already-stopped. The missing-directory arm is here because every
    # bd invocation below starts with `cd "$dir"`. The no-.beads arm is here
    # because bd ignores a BEADS_DIR that does not exist and walks up from the
    # cwd instead (FindBeadsDir): for a rig that is its own repository that ends
    # in "no active beads workspace found", which provider_owned_retire_local_dolt
    # does not tolerate, so `gc stop` exited 1 on every run for a scope where
    # nothing was running; and for a rig that is a subdirectory of the city the
    # walk-up finds the CITY's store and the stop acts on the city's proxy under
    # the rig's name, which is worse than the wrong exit code.
    #
    # A starting op still refuses: initializing a store for a scope that is not
    # there is not something to do quietly.
    if [ ! -d "$dir" ] || [ ! -d "$dir/.beads" ]; then
        case "$op" in
            stop|shutdown)
                printf 'scope %s has no beads store; nothing to retire\n' "$dir" >&2
                return 0
                ;;
        esac
    fi
    transport=$(provider_owned_transport "$dir")
    export GC_BEADS_TRANSPORT="$transport"
    if provider_owned_scope_is_local "$dir"; then
        local_scope=true
    fi
    case "$transport" in
        direct)
            case "$op" in
                start|ensure-ready) run_provider_owned_bd "$dir" ping ;;
                health|probe) run_provider_owned_bd "$dir" ping ;;
                recover) [ "$local_scope" != true ] || provider_owned_recover_retire "$dir"; run_provider_owned_bd "$dir" ping ;;
                stop|shutdown) [ "$local_scope" != true ] || provider_owned_retire_local_dolt "$dir" ;;
                *) exit 2 ;;
            esac
            ;;
        proxied)
            case "$op" in
                # One ping is the whole readiness wait: bd's provider open
                # already blocks for the proxy endpoint and then for the Dolt
                # child to report ready (~45s worst case on a cold start). An
                # outer retry loop would only stack another wait on top of it,
                # so GC widens the op budget instead (providerOwnedOpTimeout).
                start|ensure-ready|health|probe) run_provider_owned_bd "$dir" ping ;;
                # A proxied external scope still owns its local proxy child.
                # bd dolt stop retires that proxy without issuing a lifecycle
                # command to the upstream external Dolt server.
                #
                # A scope whose proxy root is the CITY's does not own that pair
                # and must not retire it. `bd dolt stop` resolves the root from
                # the sidecar, not from BEADS_DIR, so for a migrated rig the
                # stop takes down the one proxy and Dolt child serving hq and
                # every other rig, under live agents, to recover one rig — and
                # the ping that follows cold-starts it while the rig-local cause
                # is still there, so each health pass does it again. Recovery
                # for such a rig is a ping; cycling the shared pair belongs to
                # the city scope, whose own recover op does exactly that.
                recover)
                    if provider_owned_scope_shares_city_proxy_root "$dir"; then
                        printf 'scope %s shares the city proxy root; recovering by ping only\n' "$dir" >&2
                    else
                        provider_owned_recover_retire "$dir"
                    fi
                    run_provider_owned_bd "$dir" ping
                    ;;
                stop|shutdown) provider_owned_retire_local_dolt "$dir" ;;
                *) exit 2 ;;
            esac
            ;;
        *) die "invalid provider-owned beads transport/target: ${GC_BEADS_TRANSPORT:-}/${GC_BEADS_TARGET:-}" ;;
    esac
}

# --- Main ---

# GC_DOLT=skip → no-op for all operations.
if [ "$GC_DOLT" = "skip" ]; then
    exit 2
fi

op="$1"
shift || true

# Validate GC_CITY_PATH.
if [ -z "$GC_CITY_PATH" ]; then
    die "GC_CITY_PATH not set"
fi

# A fresh scope which GC has explicitly delegated to bd must never reach the
# historical GC-managed Dolt lifecycle below. The adapter supplies this marker
# for every operation; init additionally carries the ephemeral selector.
if [ "${GC_BEADS_PROVIDER_OWNED:-}" = "1" ]; then
    require_executable_gc_bin "$op"
    case "$op" in
        init) op_provider_owned_init "$@" ;;
        start|ensure-ready|health|probe|recover|stop|shutdown) op_provider_owned_lifecycle "$op" ;;
        *) exit 2 ;;
    esac
    exit $?
fi

# Set derived paths.
GC_DIR="$GC_CITY_PATH/.gc"
BEADS_DIR_ROOT="$GC_CITY_PATH/.beads"

if scope_is_proxied "$GC_CITY_PATH"; then
    case "$op" in
        start|ensure-ready|health|probe|recover|stop|shutdown)
            exit 2
            ;;
    esac
    require_executable_gc_bin "$op"
    # Proxied store bridge operations are handled by bd through the GC bridge;
    # no managed listener exists from which to derive a port.
    DOLT_PORT=0
    DOLT_USER="${GC_DOLT_USER:-root}"
    case "$op" in
        init) op_init "$@"; exit $? ;;
        create|get|update|close|reopen|list|ready|children|list-by-label|set-metadata|delete|dep-add|dep-remove|dep-list)
            op_store_bridge "$op" "$@"; exit $? ;;
    esac
fi

# Refuse a stale GC_BIN before any helper call can fall back to legacy
# behavior or touch city state. Every branch above that can reach a helper
# call or city state runs the same check first.
require_executable_gc_bin "$op"

# Prefer GC-owned runtime layout derivation when the current gc binary is
# available. Fall back to the legacy shell derivation for compatibility.
if ! load_runtime_layout_from_gc; then
    if [ -n "$GC_PACK_STATE_DIR" ]; then
        PACK_STATE_DIR="$GC_PACK_STATE_DIR"
    elif [ -n "$GC_CITY_RUNTIME_DIR" ]; then
        PACK_STATE_DIR="$GC_CITY_RUNTIME_DIR/packs/dolt"
    else
        PACK_STATE_DIR="$GC_DIR/runtime/packs/dolt"
    fi

    # All data lives under .beads/dolt by default. Runtime state (logs, PID,
    # lock) lives under PACK_STATE_DIR. GC may project the fully resolved paths so
    # this backend bridge does not have to own runtime layout policy.
    DATA_DIR="${GC_DOLT_DATA_DIR:-$BEADS_DIR_ROOT/dolt}"
    LOG_FILE="${GC_DOLT_LOG_FILE:-$PACK_STATE_DIR/dolt.log}"
    STATE_FILE="${GC_DOLT_STATE_FILE:-$PACK_STATE_DIR/dolt-provider-state.json}"
    PID_FILE="${GC_DOLT_PID_FILE:-$PACK_STATE_DIR/dolt.pid}"
    LOCK_FILE="${GC_DOLT_LOCK_FILE:-$PACK_STATE_DIR/dolt.lock}"
    CONFIG_FILE="${GC_DOLT_CONFIG_FILE:-$PACK_STATE_DIR/dolt-config.yaml}"
fi
# Ask gc before anything is created in the scope: a refused start or
# recover must leave no managed data or pack-state directory behind. A remote
# server has nothing to start or recover here; op_start and op_recover answer
# that case before they ask, and so does this.
case "$op" in
    start|recover) is_remote || admit_managed_start ;;
esac
if is_doltlite_backend; then
    mkdir -p "$PACK_STATE_DIR"
else
    mkdir -p "$DATA_DIR" "$PACK_STATE_DIR"
fi

# Resolve DOLT_PORT now that STATE_FILE is set.
DOLT_PORT=$(allocate_port)

case "$op" in
    start)        op_start ;;
    ensure-ready) op_ensure_ready ;;
    init)         op_init "$@" ;;
    create|get|update|close|reopen|list|ready|children|list-by-label|set-metadata|delete|dep-add|dep-remove|dep-list)
                  op_store_bridge "$op" "$@" ;;
    health)       op_health ;;
    probe)        op_probe ;;
    recover)      op_recover ;;
    stop)         op_stop ;;
    shutdown)     op_shutdown ;;
    *)            exit 2 ;;  # Unknown operation — forward compatible.
esac
