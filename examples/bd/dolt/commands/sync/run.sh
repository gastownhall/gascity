#!/bin/sh
# gc dolt sync — Push Dolt databases to their configured remotes.
#
# Uses the live Dolt SQL server when reachable so sync does not restart
# active databases. Falls back to CLI mode only when no server is running.
# Pushes committed branch state only; it does not auto-commit working
# changes before pushing.
# Use --gc to purge closed ephemeral beads before syncing: those closed more
# than 168h ago, from the one bead store whose .beads/metadata.json declares
# the database. A database that no store or several stores declare is not
# purged and fails the run.
# Use --dry-run to preview without pushing.
#
# On a bd-owned proxied city (see proxied_scope.sh) there is no managed server
# to dial: bd starts and owns each scope's sql-server. Sync then reaches every
# bead scope — the city and each rig that is neither the HQ entry nor
# suspended — through `gc bd --city <city> [--rig <rig>] sql --csv`, one
# statement per call, and applies the same remote selection and fast-forward
# rules to each scope's database. A suspended rig is left cold: any bd call
# would restart its retired proxy. --gc is refused there (purge each scope
# with `gc bd purge`).
#
# Refspec resolution (per database):
#   1. GC_DOLT_REFSPEC_<DB_UPPER> env var override, in <local>:<remote> form
#      (e.g. GC_DOLT_REFSPEC_GA=main:gascity-3). DB name is uppercased with
#      '-' replaced by '_' to derive the env var key; database names that
#      differ only by '-' vs '_' intentionally share the same env var key.
#   2. Default: the database's active branch is pushed to a same-named branch
#      on the remote (i.e. <active>:<active>). This works transparently for the
#      common case where local and remote branch names match, including 'main'
#      on legacy setups.
#   3. Fallback when active_branch() cannot be resolved (or in CLI mode): 'main'.
#
# Remote resolution (per database):
#   1. GC_DOLT_REMOTE_<DB_UPPER> env var override, naming a configured remote
#      by name (same key derivation as GC_DOLT_REFSPEC_<DB_UPPER> above). This
#      pins the remote. A file:// remote needs nothing more. A non-local
#      remote additionally requires GC_DOLT_SYNC_ALLOW_REMOTE_<DB_UPPER>=1 (the
#      push-side twin of pull's GC_DOLT_PULL_ALLOW_REMOTE_<DB_UPPER>): pushing
#      private data to a network remote is the more dangerous direction, so
#      naming the remote is not by itself enough. Without the flag the
#      database fails with an error that names it.
#   2. No override: the first file:// remote in name-sorted order wins,
#      deterministically and independent of whatever order the database
#      itself returns candidates in (gc-fqi7kq: an unordered SELECT made
#      this pick 1-of-N at random, occasionally selecting a public network
#      remote for private fleet data). Preferring file:// keeps local/backup
#      remotes from losing to a network remote by accident.
#   3. No override and no candidate is file://: ambiguous by policy,
#      REGARDLESS of how many remotes are configured — including exactly
#      one. Sync skips the database and reports why rather than pushing
#      private data to a network remote by default; set the override
#      (case 1) to choose one deliberately.
#
# Environment:
#   GC_CITY_PATH                          (required) — city root
#   GC_DOLT_PORT                          (required on managed cities) — managed dolt port
#   GC_DOLT_USER                          (default: root)
#   GC_DOLT_PASSWORD                      (optional)
#   GC_DOLT_REMOTE_<DB>                   (optional) — select which remote to
#                     push to when a database has several, or to name a
#                     non-file:// remote (see Remote resolution).
#                     On a proxied city DOLT_FETCH and DOLT_PUSH run inside
#                     bd's db-proxy-child sql-server, so remote credentials
#                     (ssh, git, aws) come from the environment of the process
#                     that started that child, not from the gc dolt sync caller.
#   GC_DOLT_SYNC_ALLOW_REMOTE_<DB>        (optional) — must be exactly 1 for
#                     GC_DOLT_REMOTE_<DB> to push to a non-file:// remote.
#   GC_DOLT_SYNC_PUSH_TIMEOUT_SECS
#     (default: 1800) — wall-clock bound for SQL-mode remote push. Increase for
#                     slow links or large first pushes (a multi-GB first push to
#                     a fresh remote can exceed the prior fixed 120s ceiling).
#                     Metadata queries (remote lookup, active branch) keep their
#                     own 120s bound.
set -e

dry_run=false
force=false
do_gc=false
db_filter=""

while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=true; shift ;;
    --force)   force=true; shift ;;
    --gc)      do_gc=true; shift ;;
    --db)      db_filter="$2"; shift 2 ;;
    -h|--help)
      echo "Usage: gc dolt sync [--dry-run] [--force] [--gc] [--db NAME]"
      echo ""
      echo "Fast-forward-push Dolt databases to their configured remotes."
      echo "Each database is fetched and classified against its remote; only"
      echo "fast-forward (ahead-only or first) pushes proceed. A behind or"
      echo "diverged database is refused with an actionable status and is never"
      echo "force-pushed. This keeps shared multi-writer databases safe."
      echo ""
      echo "Flags:"
      echo "  --dry-run   Show the per-database classification without pushing"
      echo "              (fetches read-only to classify; makes no other change)"
      echo "  --force     Force-push to remotes (bypasses the fast-forward check)"
      echo "  --gc        Purge ephemeral beads closed more than 168h ago before sync."
      echo "              A database that no scope declares is not purged: the sync"
      echo "              continues, but the command fails. 'gc dolt cleanup' lists such"
      echo "              leftovers; with --force it deletes all of them."
      echo "  --db NAME   Sync only the named database"
      echo ""
      echo "On a bd-owned proxied city each bead scope (the city and every active"
      echo "rig) is synced through 'gc bd sql'; --gc is refused there."
      echo ""
      echo "Policy:"
      echo "  Create .no-sync in a database's .beads/dolt/<db>/ directory to"
      echo "  exclude it from sync (reported as 'skipped (.no-sync)')."
      echo ""
      echo "Environment:"
      echo "  GC_DOLT_REMOTE_<DB>              Select which remote to push to when a database has several"
      echo "                                   (a non-file:// remote also needs GC_DOLT_SYNC_ALLOW_REMOTE_<DB>=1)"
      echo "  GC_DOLT_SYNC_ALLOW_REMOTE_<DB>   Set to 1 to let GC_DOLT_REMOTE_<DB> push to a non-file:// remote"
      echo "  GC_DOLT_SYNC_FETCH_TIMEOUT_SECS  pre-push fetch bound (default 60)"
      echo "  GC_DOLT_SYNC_PUSH_TIMEOUT_SECS   push bound (default 1800)"
      exit 0
      ;;
    *) echo "gc dolt sync: unknown flag: $1" >&2; exit 1 ;;
  esac
done

case "$(printf '%s' "$db_filter" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | tr '[:upper:]' '[:lower:]')" in
  information_schema|mysql|dolt_cluster|performance_schema|sys|__gc_probe)
  echo "gc dolt sync: reserved Dolt database name: $(printf '%s' "$db_filter" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//') (used internally by Dolt or gc)" >&2
  exit 1
  ;;
esac

: "${GC_DOLT_USER:=root}"
PACK_DIR="${GC_PACK_DIR:-$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)}"
# Sync handles bd-owned proxied scopes itself (through gc bd) instead of
# taking runtime.sh's lifecycle no-op.
GC_DOLT_PROXIED_HANDLED=1
. "$PACK_DIR/assets/scripts/runtime.sh"
proxied=false
[ "${GC_DOLT_SCOPE_BD_PROXIED:-0}" = "1" ] && proxied=true

beads_bd="$GC_BEADS_BD_SCRIPT"
data_dir="$DOLT_DATA_DIR"

# Wall-clock bound for SQL-mode remote push (seconds). Defaults to 1800s; the
# prior fixed 120s ceiling SIGKILLed large first pushes that succeed when issued
# directly to the running sql-server. An explicitly-empty / non-numeric / any
# numeric-zero value is rejected (not silently defaulted) so a misconfigured
# bound fails loud instead of producing a misleading "TIMEOUT after 0s".
# Validated before any per-database logic so an invalid value aborts before any
# db is touched.
#
# A valid value is non-empty, all-digit, and has at least one non-zero digit.
# Matching only the literal "0" would let leading-zero forms ("00", "000")
# through; GNU `timeout` treats a 0 duration as "disable the timeout", which
# would run the push UNBOUNDED — the exact anti-hang outcome this bound exists
# to prevent. The first arm rejects empty/non-digit input; the second accepts
# any all-digit string containing a non-zero digit; the default arm rejects the
# remaining all-digit-but-all-zero forms.
push_timeout="${GC_DOLT_SYNC_PUSH_TIMEOUT_SECS-1800}"
case "$push_timeout" in
  ''|*[!0-9]*) push_timeout_valid=false ;;
  *[1-9]*)     push_timeout_valid=true ;;
  *)           push_timeout_valid=false ;;
esac
if [ "$push_timeout_valid" != true ]; then
  printf 'gc dolt sync: invalid GC_DOLT_SYNC_PUSH_TIMEOUT_SECS=%s (must be a positive integer)\n' \
    "$push_timeout" >&2
  exit 2
fi

# Wall-clock bound for the SQL-mode pre-push fetch (seconds). Defaults to 60s.
# A hung fetch against a sick remote must not stall the whole patrol, so the
# fetch is bounded and a timeout skips that database without pushing. Validated
# with the same rules as the push timeout (reject empty / non-numeric /
# all-zero — GNU `timeout 0` disables the timeout, i.e. unbounded).
fetch_timeout="${GC_DOLT_SYNC_FETCH_TIMEOUT_SECS-60}"
case "$fetch_timeout" in
  ''|*[!0-9]*) fetch_timeout_valid=false ;;
  *[1-9]*)     fetch_timeout_valid=true ;;
  *)           fetch_timeout_valid=false ;;
esac
if [ "$fetch_timeout_valid" != true ]; then
  printf 'gc dolt sync: invalid GC_DOLT_SYNC_FETCH_TIMEOUT_SECS=%s (must be a positive integer)\n' \
    "$fetch_timeout" >&2
  exit 2
fi

if [ "$proxied" = true ] && [ "$do_gc" = true ]; then
  echo "gc dolt sync: --gc is not supported on bd-owned proxied scopes; purge each scope with 'gc bd purge' instead" >&2
  exit 2
fi

# Check if server is running.
is_running() {
  managed_runtime_tcp_reachable "$GC_DOLT_PORT"
}

# routes_files — emit one routes.jsonl path per line.
# Uses gc rig list --json when available so external rigs are included.
# Falls back to a filesystem glob when gc is absent.
routes_files() {
  printf '%s\n' "$GC_CITY_PATH/.beads/routes.jsonl"

  if command -v gc >/dev/null 2>&1; then
    rig_paths=$(gc rig list --json 2>/dev/null \
      | if command -v jq >/dev/null 2>&1; then
          jq -r '.rigs[].path' 2>/dev/null
        else
          grep '"path"' | sed 's/.*"path": *"//;s/".*//'
        fi) || true
    if [ -n "$rig_paths" ]; then
      printf '%s\n' "$rig_paths" | while IFS= read -r p; do
        [ -n "$p" ] && printf '%s\n' "$p/.beads/routes.jsonl"
      done
      return
    fi
  fi

  # Fallback: scan local rigs/ directory only. Cannot discover external rigs
  # when gc is unavailable — acceptable degradation.
  find "$GC_CITY_PATH/rigs" -path '*/.beads/routes.jsonl' 2>/dev/null || true
}

valid_database_name() {
  case "$1" in
    [A-Za-z0-9_]*)
      case "$1" in *[!A-Za-z0-9_-]*) return 1 ;; *) return 0 ;; esac
      ;;
    *) return 1 ;;
  esac
}

valid_remote_name() {
  case "$1" in
    [A-Za-z0-9_.-]*)
      case "$1" in *[!A-Za-z0-9_.-]*) return 1 ;; *) return 0 ;; esac
      ;;
    *) return 1 ;;
  esac
}

valid_branch_name() {
  case "$1" in
    -*|.*|*..*|*@{*) return 1 ;;
    [A-Za-z0-9_.-]*)
      case "$1" in *[!A-Za-z0-9_./-]*) return 1 ;; *) return 0 ;; esac
      ;;
    *) return 1 ;;
  esac
}

# db_env_key <db> — uppercase a database name and replace '-' with '_' to form
# an env-var key segment (shared by GC_DOLT_REFSPEC_<KEY> and
# GC_DOLT_REMOTE_<KEY>). Returns 1 if the name itself is invalid. Empty stdout
# with a 0 return means the name is valid but its uppercased form still
# contains characters that cannot form a bare env var name (e.g. '.') — no
# override is possible for it; callers treat that as "no override" rather
# than an error.
db_env_key() {
  valid_database_name "$1" || return 1
  key=$(printf '%s' "$1" | tr 'a-z-' 'A-Z_')
  case "$key" in
    *[!A-Z0-9_]*) return 0 ;;
  esac
  printf '%s' "$key"
}

# refspec_env_value <db> — emit the GC_DOLT_REFSPEC_<DB_UPPER> override, if any.
refspec_env_value() {
  key=$(db_env_key "$1") || return 1
  [ -z "$key" ] && return 0
  eval "printf '%s' \"\${GC_DOLT_REFSPEC_$key:-}\""
}

# remote_env_value <db> — emit the GC_DOLT_REMOTE_<DB_UPPER> override, if any.
# See select_remote for how this pins remote selection.
remote_env_value() {
  key=$(db_env_key "$1") || return 1
  [ -z "$key" ] && return 0
  eval "printf '%s' \"\${GC_DOLT_REMOTE_$key:-}\""
}

# remote_allow_enabled <db> — succeed only when GC_DOLT_SYNC_ALLOW_REMOTE_<DB_UPPER>
# is exactly "1". select_remote requires it before an override may push to a
# non-local remote; it is the push-side twin of pull's
# GC_DOLT_PULL_ALLOW_REMOTE_<DB>. The value is compared in place and never
# captured with $(...), which strips trailing line feeds and would let "1"+LF
# pass as "1".
remote_allow_enabled() {
  key=$(db_env_key "$1") || return 1
  [ -z "$key" ] && return 1
  eval "[ \"\${GC_DOLT_SYNC_ALLOW_REMOTE_$key:-}\" = 1 ]"
}

warn_refspec_fallback() {
  printf '  %s: WARN: active branch unresolved; falling back to main\n' "$1" >&2
}

# refspec_parts <refspec> — split <local>:<remote> into two lines.
# A bare <branch> expands to <branch>:<branch>. Returns 1 if either side is
# empty or invalid.
refspec_parts() {
  rs="$1"
  case "$rs" in
    *:*)
      l=${rs%%:*}
      r=${rs#*:}
      ;;
    *)
      l="$rs"
      r="$rs"
      ;;
  esac
  [ -z "$l" ] && return 1
  [ -z "$r" ] && return 1
  valid_branch_name "$l" || return 1
  valid_branch_name "$r" || return 1
  printf '%s\n%s\n' "$l" "$r"
}

# dolt_sql QUERY [TIMEOUT_SECS] — run a SQL query against the live server under a
# wall-clock bound. The optional second arg overrides the bound; it defaults to
# 120s, which is sized for SHORT METADATA QUERIES ONLY (remote lookup,
# active_branch). This is a load-bearing contract: any data-transfer operation
# (e.g. DOLT_PUSH) MUST pass its own larger bound, or it will silently re-hit
# this 120s ceiling and be SIGKILLed mid-transfer.
dolt_sql() {
  query="$1"
  tmo="${2:-120}"
  host="${GC_DOLT_HOST:-127.0.0.1}"
  export DOLT_CLI_PASSWORD="${GC_DOLT_PASSWORD:-}"
  run_bounded "$tmo" dolt --host "$host" --port "$GC_DOLT_PORT" --user "$GC_DOLT_USER" --no-tls \
    sql --result-format csv -q "$query"
}

# SCOPE_RIG names the rig whose bead scope scope_bd_bounded reaches; empty
# means the city scope. Only the proxied path sets it.
SCOPE_RIG=""

# scope_bd_bounded SECS ARGS... — run `gc bd ARGS...` against the current bead
# scope under a wall-clock bound. gc picks the scope's transport, so this works
# without any managed Dolt endpoint.
scope_bd_bounded() {
  sb_secs="$1"
  shift
  if [ -n "$SCOPE_RIG" ]; then
    (cd "$GC_CITY_PATH" && run_bounded "$sb_secs" gc bd --city "$GC_CITY_PATH" --rig "$SCOPE_RIG" "$@")
  else
    (cd "$GC_CITY_PATH" && run_bounded "$sb_secs" gc bd --city "$GC_CITY_PATH" "$@")
  fi
}

# db_sql <db> QUERY [TIMEOUT_SECS] — run one SQL statement against database
# <db> and print CSV. On a managed city that is the live server (dolt_sql, with
# a USE prefix); on a proxied city it is the current scope through gc bd, whose
# own database is <db>. bd answers a multi-statement batch with a bare "OK", so
# QUERY must be a single statement. The timeout contract is dolt_sql's.
db_sql() {
  ds_db="$1"
  ds_query="$2"
  ds_tmo="${3:-120}"
  if [ "$proxied" = true ]; then
    scope_bd_bounded "$ds_tmo" sql --csv "$ds_query"
  else
    dolt_sql "USE \`$ds_db\`; $ds_query" "$ds_tmo"
  fi
}

# classify_count <db> <revrange> — emit the dolt_log commit count for a revision
# range (e.g. "remotes/origin/main..main" = commits on the remote-tracking ref
# not on the local branch). Returns non-zero when the range cannot be resolved —
# notably when the remote-tracking ref does not exist yet (Dolt errors
# "branch not found: remotes/..."), which the caller treats as a first push.
# Read-only; bounded by the metadata ceiling. Verified against Dolt 2.1.0:
#   dolt_log('A..B') counts commits reachable from B but not A.
classify_count() {
  cc_db="$1"
  cc_range="$2"
  cc_out=$(db_sql "$cc_db" "SELECT COUNT(*) AS n FROM dolt_log('$cc_range')") || return 1
  printf '%s\n' "$cc_out" | awk -F, 'NR == 2 { gsub(/^"|"$/, "", $1); print $1; exit }'
}

# select_remote <db> <pairs> — apply the remote-selection policy (see the
# "Remote resolution" header doc) over newline-separated "name|url" candidate
# pairs and emit the winner as "name|url". Emits nothing for zero candidates,
# or the literal token "AMBIGUOUS" when no candidate is local and no override
# was given — regardless of how many candidates there are, including exactly
# one: a sole remote is not auto-selected unless it is local. Never depends
# on the input's row order: candidates are sorted by name (under LC_ALL=C, so
# the winner is identical on every host, not merely stable per-locale) before
# any policy rule is applied. Returns 1 (with its own stderr message) only when
# GC_DOLT_REMOTE_<DB> is set but names a remote that is not among the
# candidates, or names a non-local remote without
# GC_DOLT_SYNC_ALLOW_REMOTE_<DB>=1.
select_remote() {
  sr_db="$1"
  sr_pairs="$2"
  [ -z "$sr_pairs" ] && return 0

  sr_sorted=$(printf '%s\n' "$sr_pairs" | LC_ALL=C sort -t'|' -k1,1)

  sr_override=$(remote_env_value "$sr_db") || return 1
  if [ -n "$sr_override" ]; then
    sr_match=$(printf '%s\n' "$sr_sorted" | awk -F'|' -v want="$sr_override" '$1 == want {print; exit}')
    if [ -z "$sr_match" ]; then
      echo "  $sr_db: ERROR: GC_DOLT_REMOTE override '$sr_override' does not match any configured remote" >&2
      return 1
    fi
    sr_url=${sr_match#*|}
    case "$sr_url" in
      file://*) ;;
      *)
        if ! remote_allow_enabled "$sr_db"; then
          echo "  $sr_db: ERROR: GC_DOLT_REMOTE names non-local remote '$sr_override' ($sr_url) — set GC_DOLT_SYNC_ALLOW_REMOTE_<DB>=1 to allow pushing to it" >&2
          return 1
        fi
        ;;
    esac
    printf '%s\n' "$sr_match"
    return 0
  fi

  sr_local=$(printf '%s\n' "$sr_sorted" | awk -F'|' '$2 ~ /^file:\/\// {print; exit}')
  if [ -n "$sr_local" ]; then
    printf '%s\n' "$sr_local"
    return 0
  fi

  printf 'AMBIGUOUS\n'
  return 0
}

# find_remote_sql <db> — query all configured remotes over SQL and resolve
# the one to sync against via select_remote. ORDER BY name keeps the raw
# query itself deterministic; select_remote re-sorts independently so
# correctness never relies on the server actually honoring it. Returns 1 when
# the query itself fails (and reports that), and 2 when select_remote refuses
# — it has already printed its own, more specific reason.
find_remote_sql() {
  db="$1"
  remote_csv=$(db_sql "$db" "SELECT name, url FROM dolt_remotes ORDER BY name") || {
    echo "  $db: ERROR: failed to query remotes" >&2
    return 1
  }
  pairs=$(printf '%s\n' "$remote_csv" | awk -F, 'NR > 1 && $1 != "" {print $1 "|" $2}')
  # 2 = select_remote already printed a specific policy refusal; 1 = lookup failed.
  select_remote "$db" "$pairs" || return 2
}

# branch_tip_sql <db> <query> / branch_tip_cli <db-dir> <query> — emit the
# single hash cell of a tip probe (a missing branch yields an empty string).
# The SQL twin goes through the live server; the CLI twin runs an offline
# `dolt sql` inside the database directory because no server is up in CLI
# mode. Both stay under the metadata ceiling: a tip probe is a local read.
branch_tip_sql() {
  bt_out=$(db_sql "$1" "$2") || return 1
  printf '%s\n' "$bt_out" | awk 'NR == 2 { gsub(/^"|"$/, ""); print; exit }'
}

branch_tip_cli() {
  bt_out=$(cd "$1" && run_bounded 120 dolt sql --result-format csv -q "$2") || return 1
  printf '%s\n' "$bt_out" | awk 'NR == 2 { gsub(/^"|"$/, ""); print; exit }'
}

# verify_pushed_tip <probe-fn> <probe-target> <db> <remote> <local> <remote-branch> <prepush-tip>
#   After a push that exited 0, confirm remotes/<remote>/<remote-branch> now
#   points at the local branch tip. The tip read before the push and the tip
#   read after it are both accepted: a bd writer can commit after the push
#   (the remote then matches the pre-push tip) or between the pre-push probe
#   and the push (the remote then matches the post-push tip). Dolt advances that tracking ref only once
#   the remote has accepted the push, so a zero exit whose tracking ref still
#   lags is a push that never landed — seen in production when the proxied
#   client outlived the managed sql-server's read_timeout and exited 0, which
#   this command then reported as "pushed". Mismatch and probe failure both
#   return 1 with an actionable ERROR: an unverifiable push is never reported
#   as pushed.
verify_pushed_tip() {
  vp_probe="$1"
  vp_target="$2"
  vp_db="$3"
  vp_remote="$4"
  vp_local_branch="$5"
  vp_remote_branch="$6"
  vp_prepush="$7"
  vp_local=$("$vp_probe" "$vp_target" "SELECT hash FROM dolt_branches WHERE name = '$vp_local_branch'") || {
    echo "  $vp_db: ERROR: push returned 0 but the local $vp_local_branch tip could not be probed — push unverified" >&2
    return 1
  }
  vp_remote_tip=$("$vp_probe" "$vp_target" "SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/$vp_remote/$vp_remote_branch'") || {
    echo "  $vp_db: ERROR: push returned 0 but remotes/$vp_remote/$vp_remote_branch could not be probed — push unverified" >&2
    return 1
  }
  if [ -n "$vp_remote_tip" ] && { [ "$vp_remote_tip" = "$vp_prepush" ] || [ "$vp_remote_tip" = "$vp_local" ]; }; then
    return 0
  fi
  echo "  $vp_db: ERROR: push returned 0 but remote HEAD=${vp_remote_tip:-<none>} does not match local HEAD=${vp_local:-<none>} (pre-push ${vp_prepush:-<none>}) — push did not land (retry; if it persists, raise the server read timeout or push directly with dolt push)" >&2
  return 1
}

# resolve_refspec_sql <db> — emit two lines: local-branch and remote-branch.
# Honors GC_DOLT_REFSPEC_<DB> first, then falls back to active_branch() over SQL,
# then to 'main' if both fail.
resolve_refspec_sql() {
  db="$1"
  if ! valid_database_name "$db"; then
    echo "  $db: ERROR: invalid database name" >&2
    return 1
  fi
  override=$(refspec_env_value "$db") || return 1
  if [ -n "$override" ]; then
    parts=$(refspec_parts "$override") || {
      echo "  $db: ERROR: invalid refspec override: $override" >&2
      return 1
    }
    printf '%s\n' "$parts"
    return 0
  fi
  if active_csv=$(db_sql "$db" "SELECT active_branch()" 2>/dev/null); then
    active=$(printf '%s\n' "$active_csv" | awk 'NR > 1 && $0 != "" {gsub(/^"|"$/, ""); print; exit}')
    if [ -n "$active" ] && valid_branch_name "$active"; then
      printf '%s\n%s\n' "$active" "$active"
      return 0
    fi
  fi
  warn_refspec_fallback "$db"
  printf 'main\nmain\n'
}

# resolve_refspec_cli <db-dir> <db-name> — same as resolve_refspec_sql, but
# resolves the active branch from repo_state.json when the SQL server is down.
repo_state_active_branch() {
  awk '
    function emit(line) {
      sub(/.*"head"[[:space:]]*:[[:space:]]*"refs\/heads\//, "", line)
      sub(/".*/, "", line)
      print line
      exit
    }
    {
      line = $0
      if (depth == 1 && line ~ /^[[:space:]]*"head"[[:space:]]*:[[:space:]]*"refs\/heads\//) {
        emit(line)
      }
      if (depth == 0 && line ~ /^[[:space:]]*\{[[:space:]]*"head"[[:space:]]*:[[:space:]]*"refs\/heads\//) {
        emit(line)
      }
      opens = gsub(/\{/, "{", line)
      closes = gsub(/\}/, "}", line)
      depth += opens - closes
      if (depth < 0) {
        depth = 0
      }
    }
  ' "$1"
}

resolve_refspec_cli() {
  d="$1"
  db="$2"
  if ! valid_database_name "$db"; then
    echo "  $db: ERROR: invalid database name" >&2
    return 1
  fi
  override=$(refspec_env_value "$db") || return 1
  if [ -n "$override" ]; then
    parts=$(refspec_parts "$override") || {
      echo "  $db: ERROR: invalid refspec override: $override" >&2
      return 1
    }
    printf '%s\n' "$parts"
    return 0
  fi
  state="$d/.dolt/repo_state.json"
  if [ -f "$state" ]; then
    head=$(repo_state_active_branch "$state" | head -1)
    if [ -n "$head" ] && valid_branch_name "$head"; then
      printf '%s\n%s\n' "$head" "$head"
      return 0
    fi
  fi
  warn_refspec_fallback "$db"
  printf 'main\nmain\n'
}

# report_remote_skip DB REMOTE_PAIR — DB has no remote sync may push to by
# default (none configured, or only non-file:// ones and no
# GC_DOLT_REMOTE_<DB> override). Prints the skip and leaves its reason in
# last_skip_reason for the order outcome declaration.
report_remote_skip() {
  if [ "$2" = "AMBIGUOUS" ]; then
    last_skip_reason="no local remote; set GC_DOLT_REMOTE_$(db_env_key "$1" 2>/dev/null) and GC_DOLT_SYNC_ALLOW_REMOTE_$(db_env_key "$1" 2>/dev/null)=1 to push to a non-local remote"
  else
    last_skip_reason="no remote"
  fi
  echo "  $1: skipped ($last_skip_reason)"
}

# Record a remote-policy skip for the shared order outcome.
record_remote_skip() {
  skip_count=$((skip_count + 1))
  skipped_summary="$skipped_summary$name ($last_skip_reason); "
  skipped_scopes="${skipped_scopes:+$skipped_scopes,}$(printf '{"scope":"%s","reason":"%s"}' "$name" "$last_skip_reason")"
}

# write_order_outcome declares the databases skipped for lack of a usable
# remote to the order runner (GC_ORDER_OUTCOME_FILE): skipped when every
# counted database was skipped, partial when others synced. Database names
# pass valid_database_name and reasons are fixed text, so neither needs JSON
# escaping.
write_order_outcome() {
  if [ -z "${GC_ORDER_OUTCOME_FILE:-}" ] || [ -z "$skipped_scopes" ]; then return 0; fi
  outcome_kind=partial
  outcome_reason="some databases were not synced to a remote"
  if [ "$skip_count" -eq "$total_count" ]; then
    outcome_kind=skipped
    outcome_reason="no database was synced to a remote"
  fi
  if ! printf '{"outcome":"%s","reason":"%s","scopes":[%s]}\n' \
    "$outcome_kind" "$outcome_reason" "$skipped_scopes" > "$GC_ORDER_OUTCOME_FILE"; then
    printf 'sync: unable to write order outcome declaration to %s\n' "$GC_ORDER_OUTCOME_FILE" >&2
    return 1
  fi
}

sync_database_sql() {
  name="$1"
  if ! valid_database_name "$name"; then
    echo "  $name: ERROR: invalid database name" >&2
    last_fail_reason="invalid database name"
    return 1
  fi

  remote_pair=$(find_remote_sql "$name") || {
    find_rc=$?
    if [ "$find_rc" -eq 2 ]; then
      last_fail_reason="remote selection refused"
    else
      last_fail_reason="failed to query remotes"
    fi
    return 1
  }
  if [ -z "$remote_pair" ] || [ "$remote_pair" = "AMBIGUOUS" ]; then
    report_remote_skip "$name" "$remote_pair"
    return 0
  fi
  remote_name=${remote_pair%%|*}
  remote_url=${remote_pair#*|}
  if ! valid_remote_name "$remote_name"; then
    echo "  $name: ERROR: invalid remote name: $remote_name" >&2
    last_fail_reason="invalid remote name: $remote_name"
    return 1
  fi

  refspec_pair=$(resolve_refspec_sql "$name") || { last_fail_reason="refspec resolution failed"; return 1; }
  local_branch=$(printf '%s\n' "$refspec_pair" | sed -n '1p')
  remote_branch=$(printf '%s\n' "$refspec_pair" | sed -n '2p')

  # gc-6ommo: fast-forward-only-or-refuse. Unless --force, fetch the remote and
  # classify local vs remotes/<remote>/<remote_branch>. Push only on a
  # fast-forward (ahead-only, or a first push where the remote branch does not
  # exist yet). behind / diverged refuse with an actionable status; a fetch
  # timeout or error skips WITHOUT pushing. A patrol never auto-merges (ZFC):
  # it surfaces state + the owning command and lets a human/agent reconcile.
  ff_decision="push"   # push | skip
  ff_status="force"    # human-readable classification (for dry-run / output)
  ff_rc=0              # return code when skipping
  if [ "$force" != true ]; then
    remote_tracking="remotes/$remote_name/$remote_branch"
    fetch_err_tmp=$(mktemp) || {
      echo "  $name: ERROR: cannot create temp file for fetch diagnostics" >&2
      last_fail_reason="cannot create temp file for fetch diagnostics"
      return 1
    }
    fetch_rc=0
    db_sql "$name" "CALL DOLT_FETCH('$remote_name', '$remote_branch')" "$fetch_timeout" \
      >/dev/null 2>"$fetch_err_tmp" || fetch_rc=$?
    if [ "$fetch_rc" -ne 0 ] && { grep -q "no branches found in remote" "$fetch_err_tmp" 2>/dev/null || grep -q "invalid ref spec" "$fetch_err_tmp" 2>/dev/null; }; then
      # The remote has no such branch: an empty remote ("no branches found in
      # remote") or a brand-new branch on a populated remote ("invalid ref
      # spec" — both verified on Dolt 2.1.0). The first push creates the branch
      # and is necessarily a fast-forward.
      ff_status="first-push"
      rm -f "$fetch_err_tmp"
    elif [ "$fetch_rc" -eq 124 ]; then
      rm -f "$fetch_err_tmp"
      echo "  $name: fetch timed out after ${fetch_timeout}s — skipped (NOT pushed)" >&2
      last_fail_reason="fetch timed out after ${fetch_timeout}s"
      return 1
    elif [ "$fetch_rc" -ne 0 ]; then
      echo "  $name: fetch failed (exit $fetch_rc) — skipped (NOT pushed)" >&2
      if [ -s "$fetch_err_tmp" ]; then
        while IFS= read -r line || [ -n "$line" ]; do
          printf '  %s: %s\n' "$name" "$line" >&2
        done < "$fetch_err_tmp"
      fi
      rm -f "$fetch_err_tmp"
      last_fail_reason="fetch failed (exit $fetch_rc)"
      return 1
    else
      rm -f "$fetch_err_tmp"
      # Remote reachable and the branch exists (fetch succeeded) -> classify by
      # ancestry. BOTH range queries must succeed; if either fails, fail closed
      # (skip without pushing) rather than guessing a count and risking a push.
      if ahead=$(classify_count "$name" "$remote_tracking..$local_branch") &&
        behind=$(classify_count "$name" "$local_branch..$remote_tracking"); then
        [ -n "$ahead" ] || ahead=0
        [ -n "$behind" ] || behind=0
        # diverged returns non-zero (needs human action); behind alone is a
        # benign "nothing to push, pull needed" state and returns success.
        if [ "$ahead" = 0 ] && [ "$behind" = 0 ]; then
          ff_decision="skip"; ff_status="up-to-date"; ff_rc=0
        elif [ "$behind" = 0 ]; then
          ff_status="ahead $ahead"
        elif [ "$ahead" = 0 ]; then
          ff_decision="skip"; ff_status="behind $behind"; ff_rc=0
        else
          ff_decision="skip"; ff_status="diverged ($ahead ahead / $behind behind)"; ff_rc=1
        fi
      else
        ff_decision="skip"; ff_status="classify failed"; ff_rc=1
      fi
    fi
  fi

  if [ "$dry_run" = true ]; then
    if [ "$ff_decision" = "skip" ]; then
      echo "  $name: would skip $local_branch -> $remote_name:$remote_branch ($remote_url) [$ff_status]"
      last_fail_reason="$ff_status"
      return "$ff_rc"
    elif [ "$force" = true ]; then
      echo "  $name: would force-push $local_branch -> $remote_name:$remote_branch ($remote_url)"
      return 0
    else
      echo "  $name: would push $local_branch -> $remote_name:$remote_branch ($remote_url) [$ff_status]"
      return 0
    fi
  fi

  if [ "$ff_decision" = "skip" ]; then
    case "$ff_status" in
      up-to-date) echo "  $name: up-to-date with $remote_name:$remote_branch" ;;
      behind*)    echo "  $name: $ff_status — pull needed (gc dolt pull)" ;;
      diverged*)  echo "  $name: $ff_status — manual reconcile" >&2 ;;
      *)          echo "  $name: skipped [$ff_status]" ;;
    esac
    last_fail_reason="$ff_status"
    return "$ff_rc"
  fi

  if [ "$local_branch" = "$remote_branch" ]; then
    refspec_arg="$local_branch"
  else
    refspec_arg="$local_branch:$remote_branch"
  fi

  if [ "$force" = true ]; then
    push_query="CALL DOLT_PUSH('--force', '--set-upstream', '$remote_name', '$refspec_arg')"
  else
    push_query="CALL DOLT_PUSH('$remote_name', '$refspec_arg')"
  fi
  # Read the tip about to be pushed so verify_pushed_tip can accept it even if
  # a writer commits after the push. Without it the push could not be
  # verified, so do not push at all.
  prepush_tip=$(branch_tip_sql "$name" "SELECT hash FROM dolt_branches WHERE name = '$local_branch'") || {
    echo "  $name: ERROR: could not probe the local $local_branch tip before push — not pushing" >&2
    last_fail_reason="local tip probe before push failed"
    return 1
  }
  push_rc=0
  # Guard mktemp: under `set -e` a bare `$(mktemp)` failure (unwritable or
  # exhausted TMPDIR) would abort the whole multi-db sync run with an opaque
  # error — itself the swallowed/opaque-failure class this command set out to
  # eliminate. Degrade to a per-db error so the loop reports this db and moves
  # on rather than killing the run.
  push_err_tmp=$(mktemp) || {
    echo "  $name: ERROR: cannot create temp file for push diagnostics" >&2
    last_fail_reason="cannot create temp file for push diagnostics"
    return 1
  }
  # Route push under push_timeout (not dolt_sql's 120s metadata ceiling) and
  # capture stderr so the underlying dolt diagnostic survives, preserving the
  # real exit code via `|| push_rc=$?`.
  db_sql "$name" "$push_query" "$push_timeout" >/dev/null 2>"$push_err_tmp" || push_rc=$?

  if [ "$push_rc" -eq 0 ]; then
    rm -f "$push_err_tmp"
    verify_pushed_tip branch_tip_sql "$name" "$name" "$remote_name" "$local_branch" "$remote_branch" "$prepush_tip" || {
      last_fail_reason="push reported success but the remote tip could not be verified"
      return 1
    }
    echo "  $name: pushed $local_branch -> $remote_name:$remote_branch ($remote_url)"
    return 0
  fi

  if [ "$push_rc" -eq 124 ]; then
    # Exit 124 is overloaded: a real wall-clock timeout (run_bounded via
    # timeout/gtimeout, runtime.sh) AND the no-mechanism fall-through where
    # neither timeout/gtimeout nor python3 exists and dolt never ran. A
    # SIGKILLed client leaves no stderr; the no-mechanism path leaves the
    # "cannot run bounded command" marker, so the stderr replay below
    # disambiguates the two at zero extra mechanism.
    echo "  $name: TIMEOUT after ${push_timeout}s — push manually or increase timeout (GC_DOLT_SYNC_PUSH_TIMEOUT_SECS)" >&2
    last_fail_reason="TIMEOUT after ${push_timeout}s"
  else
    echo "  $name: ERROR: push failed (exit $push_rc)" >&2
    last_fail_reason="push failed (exit $push_rc)"
  fi

  # Replay the captured dolt stderr, prefixed with the db name for scannable
  # multi-db output. Safe to emit unfiltered (RB6): the password reaches dolt via
  # the DOLT_CLI_PASSWORD env var (see dolt_sql), never as an argv flag, so
  # dolt's own stderr cannot echo it back. The -s guard skips an empty capture so
  # no spurious blank line is emitted.
  if [ -s "$push_err_tmp" ]; then
    # `|| [ -n "$line" ]` flushes a final line that lacks a trailing newline:
    # POSIX `read` returns non-zero at an unterminated EOF, so a terse
    # newline-less dolt diagnostic (e.g. a SIGKILL-truncated `fatal: ...`) would
    # otherwise be captured but never replayed — re-introducing the swallowed
    # failure this command set out to surface.
    while IFS= read -r line || [ -n "$line" ]; do
      printf '  %s: %s\n' "$name" "$line" >&2
    done < "$push_err_tmp"
  fi
  rm -f "$push_err_tmp"
  return 1
}

# remotes_json_pairs <remotes.json path> — emit newline-separated "name|url"
# pairs from a Dolt CLI remotes.json. Requires name and url to appear
# adjacent as "name":"...","url":"..." (the compact shape this parser
# requires; the same pattern `pull/run.sh` uses); an entry that doesn't match
# this shape is skipped rather than guessed at.
remotes_json_pairs() {
  [ -f "$1" ] || return 0
  grep -o '"name":"[^"]*","url":"[^"]*"' "$1" 2>/dev/null |
    sed 's/"name":"//;s/","url":"/|/;s/"$//'
}

sync_database_cli() {
  d="$1"
  name="$2"
  if ! valid_database_name "$name"; then
    echo "  $name: ERROR: invalid database name" >&2
    return 1
  fi

  # Check for remote.
  pairs=$(remotes_json_pairs "$d/.dolt/remotes.json")
  remote_pair=$(select_remote "$name" "$pairs") || {
    last_fail_reason="remote selection refused"
    return 1
  }
  if [ -z "$remote_pair" ] || [ "$remote_pair" = "AMBIGUOUS" ]; then
    report_remote_skip "$name" "$remote_pair"
    return 0
  fi
  remote_name=${remote_pair%%|*}
  remote=${remote_pair#*|}

  if ! valid_remote_name "$remote_name"; then
    echo "  $name: ERROR: invalid remote name: $remote_name" >&2
    last_fail_reason="invalid remote name: $remote_name"
    return 1
  fi

  refspec_pair=$(resolve_refspec_cli "$d" "$name") || { last_fail_reason="refspec resolution failed"; return 1; }
  local_branch=$(printf '%s\n' "$refspec_pair" | sed -n '1p')
  remote_branch=$(printf '%s\n' "$refspec_pair" | sed -n '2p')

  if [ "$dry_run" = true ]; then
    echo "  $name: would push $local_branch -> $remote_name:$remote_branch ($remote)"
    return 0
  fi

  if [ "$local_branch" = "$remote_branch" ]; then
    refspec_arg="$local_branch"
  else
    refspec_arg="$local_branch:$remote_branch"
  fi

  # Capture the real exit code via `|| cli_rc=$?` on each branch BEFORE the
  # success test — a post-`if` `$?` would read the compound's 0 and silently lose
  # the failure code. `2>&1` is preserved so dolt's stderr still reaches the
  # terminal (CLI mode has no wall-clock ceiling; exit 124 cannot occur here).
  prepush_tip=$(branch_tip_cli "$d" "SELECT hash FROM dolt_branches WHERE name = '$local_branch'") || {
    echo "  $name: ERROR: could not probe the local $local_branch tip before push — not pushing" >&2
    last_fail_reason="local tip probe before push failed"
    return 1
  }
  cli_rc=0
  if [ "$force" = true ]; then
    (cd "$d" && dolt push --force --set-upstream "$remote_name" "$refspec_arg" 2>&1) || cli_rc=$?
  else
    (cd "$d" && dolt push "$remote_name" "$refspec_arg" 2>&1) || cli_rc=$?
  fi

  if [ "$cli_rc" -eq 0 ]; then
    verify_pushed_tip branch_tip_cli "$d" "$name" "$remote_name" "$local_branch" "$remote_branch" "$prepush_tip" || {
      last_fail_reason="push reported success but the remote tip could not be verified"
      return 1
    }
    echo "  $name: pushed $local_branch -> $remote_name:$remote_branch ($remote)"
    return 0
  fi

  echo "  $name: ERROR: push failed (exit $cli_rc)" >&2
  last_fail_reason="push failed (exit $cli_rc)"
  return 1
}

# record_failure <label> <reason> — count one failed database or scope for the
# exit code and the closing summary line.
record_failure() {
  exit_code=1
  fail_count=$((fail_count + 1))
  failed_summary="$failed_summary$1 ($2); "
}

# replay_prefixed <label> <file> — copy a captured stderr file to stderr, each
# line prefixed with the label. `|| [ -n "$line" ]` keeps a final line that
# lacks a trailing newline.
replay_prefixed() {
  [ -s "$2" ] || return 0
  while IFS= read -r line || [ -n "$line" ]; do
    printf '  %s: %s\n' "$1" "$line" >&2
  done < "$2"
}

# proxied_scope_specs — emit one "<rig>|<path>" line per bead scope to sync on a
# proxied city: first the city ("|<city path>"), then each rig gc reports that
# is neither the HQ entry (the city scope again) nor suspended. Returns 1 when
# rig discovery fails, after emitting the city line.
proxied_scope_specs() {
  printf '|%s\n' "$GC_CITY_PATH"
  ps_rigs=$(cd "$GC_CITY_PATH" && run_bounded "$GC_DOLT_RIG_LIST_TIMEOUT_SECS" gc rig list --json 2>/dev/null) || return 1
  printf '%s\n' "$ps_rigs" |
    jq -r '.rigs[]? | select((.hq // false) == false and (.suspended // false) == false) | "\(.name)|\(.path // "")"' || return 1
}

# sync_proxied_scopes — sync each proxied bead scope's database through gc bd.
# A scope gc refuses as not bd-backed (a file or exec provider) has nothing to
# push and is skipped; an unreachable scope fails. Two scopes that resolve to
# the same database push it once.
sync_proxied_scopes() {
  if ! command -v jq >/dev/null 2>&1; then
    echo "gc dolt sync: jq is required to enumerate proxied bead scopes" >&2
    exit 1
  fi
  ps_specs_rc=0
  ps_specs=$(proxied_scope_specs) || ps_specs_rc=$?
  if [ "$ps_specs_rc" -ne 0 ]; then
    echo "  ERROR: gc rig list failed; only the city scope is synced" >&2
    total_count=$((total_count + 1))
    record_failure "rigs" "gc rig list failed"
  fi
  ps_visited=" "
  while IFS= read -r ps_spec; do
    [ -n "$ps_spec" ] || continue
    SCOPE_RIG=${ps_spec%%|*}
    ps_path=${ps_spec#*|}
    ps_label="city"
    [ -n "$SCOPE_RIG" ] && ps_label="rig:$SCOPE_RIG"

    # A scope whose metadata already names a .no-sync database is skipped
    # without a bd call, so an idle proxy and its Dolt child stay asleep.
    if [ -n "$ps_path" ]; then
      pre_db=$(proxied_metadata_field "$ps_path/.beads/metadata.json" dolt_database)
      if [ -n "$pre_db" ] && valid_database_name "$pre_db" && [ -f "$ps_path/.beads/dolt/$pre_db/.no-sync" ]; then
        [ -n "$db_filter" ] && [ "$pre_db" != "$db_filter" ] && continue
        echo "  $pre_db: skipped (.no-sync)"
        continue
      fi
    fi

    ps_err=$(mktemp) || {
      echo "  $ps_label: ERROR: cannot create temp file for scope diagnostics" >&2
      total_count=$((total_count + 1))
      record_failure "$ps_label" "cannot create temp file for scope diagnostics"
      continue
    }
    ps_rc=0
    ps_db_csv=$(scope_bd_bounded 120 sql --csv "SELECT DATABASE()" 2>"$ps_err") || ps_rc=$?
    if [ "$ps_rc" -ne 0 ]; then
      if grep -q "only supported for bd-backed beads providers" "$ps_err" 2>/dev/null; then
        echo "  $ps_label: skipped (not a bd bead store)"
        rm -f "$ps_err"
        continue
      fi
      echo "  $ps_label: ERROR: bead store unreachable (exit $ps_rc)" >&2
      replay_prefixed "$ps_label" "$ps_err"
      rm -f "$ps_err"
      total_count=$((total_count + 1))
      record_failure "$ps_label" "bead store unreachable"
      continue
    fi
    rm -f "$ps_err"
    name=$(printf '%s\n' "$ps_db_csv" | tr -d '\r' | awk 'NF { last = $0 } END { gsub(/^"|"$/, "", last); print last }')
    if ! valid_database_name "$name"; then
      echo "  $ps_label: ERROR: bd reported an unusable database name: $name" >&2
      total_count=$((total_count + 1))
      record_failure "$ps_label" "unusable database name"
      continue
    fi
    [ -n "$db_filter" ] && [ "$name" != "$db_filter" ] && continue
    case "$ps_visited" in *" $name "*) echo "  $ps_label: $name already synced via an earlier scope"; continue ;; esac
    ps_visited="$ps_visited$name "
    if [ -n "$ps_path" ] && [ -f "$ps_path/.beads/dolt/$name/.no-sync" ]; then
      echo "  $name: skipped (.no-sync)"
      continue
    fi

    total_count=$((total_count + 1))
    last_fail_reason=""
    last_skip_reason=""
    call_rc=0
    sync_database_sql "$name" || call_rc=$?
    if [ "$call_rc" -ne 0 ]; then
      record_failure "$name" "${last_fail_reason:-unknown error}"
    elif [ -n "$last_skip_reason" ]; then
      record_remote_skip
    fi
  done <<PROXIED_SCOPES
$ps_specs
PROXIED_SCOPES
  SCOPE_RIG=""
}

# Age limit for --gc, the core reaper's default. An open cross-store gate can
# still be waiting on a bead that was closed a moment ago, and calling bd
# directly skips the check `gc bd purge` makes for that.
purge_age=168h

# bead_stores_for <database> <routes-file-list> — emit the .beads directory of
# every scope whose metadata.json declares the database, one canonical path per
# line. The routes files cannot answer this: gc writes every prefix into each.
bead_stores_for() {
  printf '%s\n' "$2" | while IFS= read -r route_file; do
    [ -n "$route_file" ] || continue
    bs_dir=$(dirname "$route_file")
    [ "$(proxied_metadata_field "$bs_dir/metadata.json" dolt_database)" = "$1" ] || continue
    (CDPATH= cd -- "$bs_dir" && pwd -P)
  done | sort -u
}

# purge_database <database> <routes-file-list> — purge (or with --dry-run,
# preview) the closed ephemeral beads of the one scope that declares the
# database, and report bd's count. Returns 1, having said why on stderr, when
# there is not exactly one such scope or bd fails.
purge_database() {
  pd_stores=$(bead_stores_for "$1" "$2")
  if [ -z "$pd_stores" ]; then
    echo "  $1: ERROR: no scope declares database $1 (dolt_database in .beads/metadata.json) — nothing purged; the sync continues. 'gc dolt cleanup' lists leftover databases; with --force it deletes all of them and their beads." >&2
    return 1
  fi
  if [ "$(printf '%s\n' "$pd_stores" | wc -l)" -gt 1 ]; then
    echo "  $1: ERROR: more than one bead store declares database $1 — nothing purged: $(printf '%s' "$pd_stores" | tr '\n' ' ')" >&2
    return 1
  fi
  # bd purge only previews unless it is given --force.
  pd_mode=--force
  pd_verb="Purged"
  if [ "$dry_run" = true ]; then
    pd_mode=--dry-run
    pd_verb="Would purge"
  fi
  pd_rc=0
  # BEADS_DIR names the store; an inherited database override would point bd
  # at another one.
  pd_out=$(
    unset BEADS_DOLT_SERVER_DATABASE
    BEADS_DIR="$pd_stores" bd purge --older-than "$purge_age" "$pd_mode" 2>&1
  ) || pd_rc=$?
  if [ "$pd_rc" -ne 0 ]; then
    printf '%s\n' "$pd_out" | sed "s/^/  $1: /" >&2
    echo "  $1: ERROR: the purge failed (exit $pd_rc)" >&2
    return 1
  fi
  pd_count=$(printf '%s\n' "$pd_out" | sed -n "s/.*$pd_verb \([0-9][0-9]*\) closed ephemeral bead.*/\1/p" | head -n 1)
  if [ -n "$pd_count" ]; then
    if [ "$pd_count" -gt 0 ]; then
      echo "$pd_verb $pd_count ephemeral bead(s) from $1"
    fi
  else
    case "$pd_out" in
      *"No closed ephemeral beads to purge"*) ;;
      *) printf '%s\n' "$pd_out" | sed "s/^/  $1: unrecognized purge output: /" >&2 ;;
    esac
  fi
}

# Optional GC phase: purge closed ephemerals while server is still up.
purge_failed=""
if [ "$do_gc" = true ] && [ -d "$data_dir" ]; then
  route_list=$(routes_files)
  if [ -n "$db_filter" ]; then
    purge_database "$db_filter" "$route_list" || purge_failed="$db_filter"
  else
    for d in "$data_dir"/*/; do
      [ ! -d "$d/.dolt" ] && continue
      name="$(basename "$d")"
      case "$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]')" in information_schema|mysql|dolt_cluster|performance_schema|sys|__gc_probe) continue ;; esac
      purge_database "$name" "$route_list" || purge_failed="$purge_failed${purge_failed:+, }$name"
    done
  fi
fi

# Sync each database.
exit_code=0
fail_count=0
total_count=0
failed_summary=""
skip_count=0
skipped_summary=""
skipped_scopes=""
if [ "$proxied" = true ]; then
  sync_proxied_scopes
elif [ -d "$data_dir" ]; then
  server_running=false
  is_running && server_running=true
  for d in "$data_dir"/*/; do
    [ ! -d "$d/.dolt" ] && continue
    name="$(basename "$d")"
    case "$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]')" in information_schema|mysql|dolt_cluster|performance_schema|sys|__gc_probe) continue ;; esac
    [ -n "$db_filter" ] && [ "$name" != "$db_filter" ] && continue
    if [ -f "$d/.no-sync" ]; then
      echo "  $name: skipped (.no-sync)"
      continue
    fi

    total_count=$((total_count + 1))
    last_fail_reason=""
    last_skip_reason=""
    call_rc=0
    if [ "$server_running" = true ]; then
      sync_database_sql "$name" || call_rc=$?
    else
      sync_database_cli "$d" "$name" || call_rc=$?
    fi
    if [ "$call_rc" -ne 0 ]; then
      record_failure "$name" "${last_fail_reason:-unknown error}"
    elif [ -n "$last_skip_reason" ]; then
      record_remote_skip
    fi
  done
fi

if [ "$skip_count" -gt 0 ] && [ "$skip_count" -eq "$total_count" ]; then
  echo "sync: $skip_count/$total_count database(s) skipped, nothing synced: $skipped_summary" >&2
fi
# The order runner reads the declaration only from a run that exits 0; a
# failed run records order.failed from the failure summary below instead. An
# unwritable declaration fails the run rather than recording a skip as success.
[ -z "$purge_failed" ] || exit_code=1
if [ "$exit_code" -eq 0 ]; then
  write_order_outcome || exit 1
fi

# Positioned as the last line of output: an OrderFailed event built from this
# script's output (tailForOrderFailureEvent, cmd/gc/order_dispatch.go) keeps
# only a bounded tail, so this summary must survive that truncation window.
if [ -n "$purge_failed" ]; then
  echo "sync: purge failed: $purge_failed" >&2
fi
if [ "$fail_count" -gt 0 ]; then
  echo "sync: $fail_count/$total_count database(s) failed: $failed_summary" >&2
fi

exit $exit_code
