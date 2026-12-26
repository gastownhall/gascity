#!/bin/sh
# gc dolt sql — Open a Dolt SQL shell or run a one-shot query.
#
# Connects to the running Dolt server if available, otherwise opens
# in embedded mode using the first database directory found, unless dolt.lock
# is held exclusively (exit 75). Trailing
# arguments are forwarded verbatim to `dolt sql`, so non-interactive
# use is supported via `gc dolt sql -q "QUERY"`.
#
# Environment: GC_CITY_PATH, GC_DOLT_HOST, GC_DOLT_PORT, GC_DOLT_USER,
#              GC_DOLT_PASSWORD (all optional except GC_CITY_PATH)
set -e

: "${GC_DOLT_USER:=root}"
PACK_DIR="${GC_PACK_DIR:-$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)}"
. "$PACK_DIR/assets/scripts/runtime.sh"
data_dir="$DOLT_DATA_DIR"

# Check if the server is reachable.
is_running() {
  if [ -n "$GC_DOLT_HOST" ]; then
    # Remote server — TCP probe.
    (echo > /dev/tcp/"$GC_DOLT_HOST"/"$GC_DOLT_PORT") 2>/dev/null && return 0
    # Fallback: nc/ncat.
    command -v nc >/dev/null 2>&1 && nc -z "$GC_DOLT_HOST" "$GC_DOLT_PORT" 2>/dev/null && return 0
    return 1
  fi
  managed_runtime_tcp_reachable "$GC_DOLT_PORT"
}

if is_running; then
  # Build connection args.
  args=""
  if [ -n "$GC_DOLT_HOST" ]; then
    host="$GC_DOLT_HOST"
  else
    host="127.0.0.1"
  fi
  args="--host $host --port $GC_DOLT_PORT --user $GC_DOLT_USER --no-tls"
  # Always export DOLT_CLI_PASSWORD so dolt's credential parser skips
  # the TTY password prompt. When GC_DOLT_PASSWORD is empty (the
  # managed-local default — root has no password), an unset env var
  # causes `dolt sql -q "..."` to fail with "inappropriate ioctl for
  # device" under non-interactive callers (CI, scripts, automation).
  # Exporting empty satisfies dolt without changing auth outcomes.
  export DOLT_CLI_PASSWORD="${GC_DOLT_PASSWORD:-}"
  exec dolt $args sql "$@"
else
  # Embedded mode — find first database directory.
  if [ ! -d "$data_dir" ]; then
    echo "gc dolt sql: no dolt server running and no databases found" >&2
    exit 1
  fi
  first_db=""
  for d in "$data_dir"/*/; do
    [ -d "$d/.dolt" ] && first_db="$d" && break
  done
  if [ -z "$first_db" ]; then
    echo "gc dolt sql: no dolt server running and no databases found" >&2
    exit 1
  fi
  # A server start holds dolt.lock while the server is not up yet (gc-beads-bd.sh takes it with `flock -n 9`), and
  # other work on a stopped server may hold it too. Opening the data dir in embedded mode writes to it, so refuse
  # while somebody holds the lock exclusively. The probe itself is shared (-s), so two commands probing at the same
  # time do not refuse each other. Three states: free (no lock file, or flock takes it) -> go on; held (flock exit 1)
  # -> refuse, exit 75; cannot tell (no flock, any other flock exit, or a lock path that cannot be stat'ed) -> warn
  # and go on, because refusing there would break `gc dolt sql` wherever flock is missing.
  lock_file="${GC_DOLT_LOCK_FILE:-$PACK_STATE_DIR/dolt.lock}"
  lock_dir="${lock_file%/*}"
  if [ -f "$lock_file" ]; then
    if command -v flock >/dev/null 2>&1; then
      lock_rc=0
      flock -s -n "$lock_file" true 2>/dev/null || lock_rc=$?
      if [ "$lock_rc" = 1 ]; then
        echo "gc dolt sql: no dolt server running and the dolt lock is held ($lock_file): another process owns the data dir, so it is not opened in embedded mode. Retry when it ends." >&2
        exit 75
      elif [ "$lock_rc" != 0 ]; then
        echo "gc dolt sql: warning: cannot probe the dolt lock $lock_file (flock exit $lock_rc); opening in embedded mode anyway" >&2
      fi
    else
      echo "gc dolt sql: warning: flock is not installed, cannot tell whether the dolt lock $lock_file is held; opening in embedded mode anyway" >&2
    fi
  elif [ -e "$lock_file" ] || { [ -d "$lock_dir" ] && [ ! -x "$lock_dir" ]; }; then
    echo "gc dolt sql: warning: cannot stat the dolt lock $lock_file (not a regular file, or its directory cannot be searched); opening in embedded mode anyway" >&2
  fi
  exec dolt --data-dir "$data_dir" sql "$@"
fi
