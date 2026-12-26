#!/usr/bin/env bash
# lint-gate.sh — the Bazel lint for a merge gate that lints in a throwaway
# checkout (`make lint-gate`).
#
# Three steps, all of which run even when an earlier one fails:
#
#   1. Every Go file of the checkout is a source of a go_* target that
#      `//...` builds, or is left out by scripts/lint-gate-unlisted.txt.
#      Bazel does not lint a file that no target lists.
#   2. nogo over //... (what `make lint` runs).
#   3. The tests of the lint analyzers, //tools/nogo/...
#
# The exit status is the lint's, else the tests', else the listing check's.
#
# A throwaway path gets a new Bazel output base and server on every run, so the
# run makes its own output base and removes both on every way out. A run that
# was killed outright is removed by the next one. What is alive is read from
# a lock on its marker, with process-table checks for older runs and on
# systems without flock. Bazel clients and servers carry the output base in
# their arguments.
#
# Environment:
#   BAZEL              bazel binary (default: bazel)
#   BAZEL_FLAGS        extra flags for the build and the tests
#   NOGO_BUILD_FLAGS   the lint's build flags
#   LINT_GATE_ROOT     where build folders go; several GiB each
#                      (default: ${TMPDIR:-/var/tmp}/gc-lint-gate-<uid>)
set -uo pipefail

readonly marker=.lint-gate-run
readonly unlisted_list=scripts/lint-gate-unlisted.txt
readonly sources_query='labels(srcs, kind("^go_(library|binary|test|source) rule$", //...) except attr("tags", "[\[ ]manual[,\]]", //...))'

run_dir=""
has_flock=0
missing_reported=0

log() { printf 'lint-gate: %s\n' "$*" >&2; }

# process_list prints the process table the gate uses to find Bazel servers
# and clients. A failed listing means liveness is unknown.
process_list() {
  local uid
  uid=$(id -u) || return 1
  ps -ww -u "$uid" -o pid=,args= 2>/dev/null
}

# bazel_pids prints the PIDs of the Bazel processes of one kind that use the
# output base $1. A server names its workspace in its arguments; a client does
# not. $2 is "server" or "client".
bazel_pids() {
  local pid args kind proc_list
  proc_list=$(process_list) || return 1
  while read -r pid args; do
    [[ " $args " == *" --output_base=$1 "* ]] || continue
    kind=client
    [[ " $args " != *" --workspace_directory="* ]] || kind=server
    [[ "$kind" != "$2" ]] || printf '%s\n' "$pid"
  done <<<"$proc_list"
}

# bazel_shutdown_server asks Bazel itself to stop the server when process-table
# inspection cannot establish whether it is still running.
bazel_shutdown_server() {
  log "cannot inspect processes for $1; asking Bazel to shut down its server"
  "${BAZEL:-bazel}" --output_base="$1" shutdown 9>&- >/dev/null 2>&1 || {
    log "cleanup error: could not shut down the Bazel server of $1"
    return 1
  }
}

# stop_server ends the server of output base $1: TERM, then KILL after 30s.
stop_server() {
  local signal pids tick
  for signal in TERM KILL; do
    if ! pids=$(bazel_pids "$1" server); then
      bazel_shutdown_server "$1" || return 1
      return 0
    fi
    [[ -n "$pids" ]] || return 0
    # shellcheck disable=SC2086 # one word per PID
    kill -"$signal" $pids 2>/dev/null
    for ((tick = 0; tick < 300; tick++)); do
      if ! pids=$(bazel_pids "$1" server); then
        bazel_shutdown_server "$1" || return 1
        return 0
      fi
      [[ -n "$pids" ]] || return 0
      sleep 0.1
    done
  done
  log "cleanup error: the Bazel server of $1 does not stop"
  return 1
}

# remove_run stops the server of build folder $1 and removes the folder.
remove_run() {
  stop_server "$1/ob" || return 1
  # Bazel leaves read-only directories behind.
  chmod -R u+w "$1" 2>/dev/null
  rm -rf "$1" 2>/dev/null
  [[ ! -e "$1" ]] || {
    log "cleanup error: could not remove $1"
    return 1
  }
}

# cleanup runs on every exit, preserving failures and reporting cleanup errors.
cleanup() {
  local status=$? pid tick
  trap '' INT TERM HUP
  for pid in $(jobs -p); do
    kill -TERM "$pid" 2>/dev/null
    for ((tick = 0; tick < 600; tick++)); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    kill -KILL "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  done
  if [[ -n "$run_dir" && -d "$run_dir" ]]; then
    remove_run "$run_dir" || { ((status != 0)) || status=2; }
  elif [[ -n "$run_dir" ]]; then
    check_run_dir || { ((status != 0)) || status=2; }
  fi
  exit "$status"
}

# sweep_runs removes the build folders that dead runs left under $1. A folder
# stays while the run that made it, or a Bazel client building in it, is alive.
sweep_runs() {
  local dir owner
  for dir in "$1"/run-*; do
    [[ -d "$dir" && ! -L "$dir" && -O "$dir" ]] || continue
    [[ "${dir##*/}" =~ ^run-([0-9]+)\.[A-Za-z0-9]+$ ]] || continue
    owner=${BASH_REMATCH[1]}
    [[ "$dir" != "$run_dir" ]] || continue
    if [[ ! -f "$dir/$marker" ]]; then
      # Setup and sweep share a root lock when flock is available.
      rmdir "$dir" 2>/dev/null
      continue
    fi
    if ((has_flock)); then
      # Hold the probe lock through removal; failure is conservatively live.
      (
        exec 7<"$dir/$marker" || exit 1
        flock -n 7 || exit 1
        sweep_run "$dir" "$owner"
      )
    else
      sweep_run "$dir" "$owner"
    fi
  done
}

# sweep_run checks legacy process liveness and removes a dead run.
sweep_run() {
  local dir=$1 owner=$2 owner_args clients pid args proc_list
  # A successful process list with no matching owner means the run is dead.
  # A failed listing cannot establish that, so leave its folder alone.
  proc_list=$(process_list) || return
  owner_args=""
  while read -r pid args; do
    [[ "$pid" != "$owner" ]] || { owner_args=$args; break; }
  done <<<"$proc_list"
  # The command line guards against a reused PID.
  [[ "$owner_args" != *lint-gate.sh* ]] || return
  clients=$(bazel_pids "$dir/ob" client) || return
  [[ -z "$clients" ]] || return
  log "removing the build folder of a dead run: $dir"
  remove_run "$dir"
}

# Report a missing build folder once, before any later Bazel call recreates it.
check_run_dir() {
  [[ -d "$run_dir" ]] && return 0
  if ((missing_reported == 0)); then
    log "build folder disappeared during the run: $run_dir"
    missing_reported=1
  fi
  return 2
}

# run_bazel runs bazel against this run's output base. It runs in the
# background so that a signal reaches the traps while bazel is still working.
run_bazel() {
  local rc=0
  check_run_dir || return 2
  "${BAZEL:-bazel}" --output_base="$run_dir/ob" "$@" 9>&- &
  wait "$!" || rc=$?
  check_run_dir || return 2
  return "$rc"
}

# has_build_tag reports whether the //go:build line of file $1 requires or
# offers the tag $2 un-negated.
has_build_tag() {
  local line pattern
  line=$(grep -m1 '^//go:build ' "$1") || return 1
  pattern="(^//go:build |[[:space:](&|])$2(\$|[[:space:])&|])"
  [[ "$line" =~ $pattern ]]
}

# check_unlisted names the Go files that no BUILD target lists. It returns 1
# when there are any, and another nonzero status when it cannot tell.
check_unlisted() {
  local patterns=() tags=() pattern tag rest file i allowed found=0 started=$SECONDS
  while read -r pattern tag rest; do
    case "$pattern" in
      '' | '#'*) continue ;;
    esac
    [[ "$tag" != '#'* ]] || tag=""
    if [[ "$pattern" == */ && "$pattern" != '**/testdata/' && -z "$tag" ]]; then
      log "$unlisted_list: entry '$pattern' is a directory and needs a build tag"
      return 2
    fi
    patterns+=("$pattern")
    tags+=("$tag")
  done <"$unlisted_list" || return 2

  run_bazel query "$sources_query" >"$run_dir/labels" || return $?
  sed -e '/^\/\//!d' -e '/\.go$/!d' -e 's,^//,,' -e 's,^:,,' -e 's,:,/,' "$run_dir/labels" |
    LC_ALL=C sort -u >"$run_dir/listed" || return 2
  git -c core.quotePath=false ls-files --cached --others --exclude-standard -- '*.go' |
    LC_ALL=C sort -u >"$run_dir/present" || return 2
  git -c core.quotePath=false ls-files --deleted -- '*.go' |
    LC_ALL=C sort -u >"$run_dir/deleted" || return 2
  LC_ALL=C comm -23 "$run_dir/present" "$run_dir/listed" |
    LC_ALL=C comm -23 - "$run_dir/deleted" >"$run_dir/unlisted" || return 2

  while IFS= read -r file; do
    allowed=0
    for ((i = 0; i < ${#patterns[@]}; i++)); do
      case "${patterns[i]}" in
        '**/testdata/') [[ "/$file" != */testdata/* ]] || allowed=1 ;;
        */) [[ "$file" != "${patterns[i]}"* ]] || ! has_build_tag "$file" "${tags[i]}" || allowed=1 ;;
        *) [[ "$file" != "${patterns[i]}" ]] || allowed=1 ;;
      esac
    done
    ((allowed == 0)) || continue
    ((found == 1)) || log "Go files in no BUILD target, which Bazel therefore does not lint:"
    found=1
    printf '  %s\n' "$file" >&2
  done <"$run_dir/unlisted"

  log "listing check took $((SECONDS - started))s"
  ((found == 0)) || {
    log "run 'make bazel-sync', or add the file to $unlisted_list with the reason"
    return 1
  }
}

main() {
  local root listing=0 lint=0 tests=0
  local nogo_flags=() bazel_flags=()
  read -r -a nogo_flags <<<"${NOGO_BUILD_FLAGS:---keep_going --output_groups=nogo_fix}"
  read -r -a bazel_flags <<<"${BAZEL_FLAGS:-}"

  cd -P -- "$(dirname "$0")/.." || exit 2

  root=${LINT_GATE_ROOT:-${TMPDIR:-/var/tmp}/gc-lint-gate-$(id -u)}
  mkdir -p "$root" || exit 2
  [[ -O "$root" && ! -L "$root" ]] || {
    log "$root is not a directory of this user"
    exit 2
  }
  # Resolved, because that is the form Bazel's arguments carry.
  root=$(cd -P -- "$root" && pwd -P) || exit 2

  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  trap 'exit 129' HUP
  if command -v flock >/dev/null 2>&1; then
    has_flock=1
    # Serialize folder creation and sweeping to close the interval before the
    # new marker is locked. This lock is released before Bazel starts.
    exec 8>"$root/.lint-gate-sweep.lock" || exit 2
    flock -x 8 || exit 2
  fi
  run_dir=$(mktemp -d "$root/run-$$.XXXXXX") || exit 2
  exec 9>"$run_dir/$marker" || exit 2
  if ((has_flock)); then
    flock -x 9 || exit 2
  fi

  sweep_runs "$root"
  if ((has_flock)); then
    flock -u 8
    exec 8>&-
  fi

  check_unlisted || listing=$?
  # bazel-* links in the checkout would point into the folder this run removes,
  # and replace a developer's own.
  local no_links=--experimental_convenience_symlinks=ignore
  run_bazel build "$no_links" ${bazel_flags[@]+"${bazel_flags[@]}"} ${nogo_flags[@]+"${nogo_flags[@]}"} //... || lint=$?
  run_bazel test "$no_links" ${bazel_flags[@]+"${bazel_flags[@]}"} --keep_going //tools/nogo/... || tests=$?

  log "listing check $listing, lint $lint, analyzer tests $tests (0 is a pass)"
  ((lint == 0)) || exit "$lint"
  ((tests == 0)) || exit "$tests"
  exit "$listing"
}

main "$@"
