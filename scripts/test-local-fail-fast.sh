#!/usr/bin/env bash

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LOCAL_PARALLEL="$REPO_ROOT/scripts/test-local-parallel"

pass=0
fail=0

record_pass() {
  printf 'ok - %s\n' "$1"
  pass=$((pass + 1))
}

record_fail() {
  printf 'not ok - %s: %s\n' "$1" "$2" >&2
  fail=$((fail + 1))
}

assert_eq() {
  local name="$1" got="$2" want="$3"
  if [[ "$got" == "$want" ]]; then
    record_pass "$name"
  else
    record_fail "$name" "got '$got', want '$want'"
  fi
}

assert_contains() {
  local name="$1" haystack="$2" needle="$3"
  if [[ "$haystack" == *"$needle"* ]]; then
    record_pass "$name"
  else
    record_fail "$name" "missing '$needle'"
  fi
}

assert_not_contains() {
  local name="$1" haystack="$2" needle="$3"
  if [[ "$haystack" == *"$needle"* ]]; then
    record_fail "$name" "unexpected '$needle'"
  else
    record_pass "$name"
  fi
}

build_fixture_runner() {
  local fixture="$1" events_q="$2"

  mkdir -p "$fixture/scripts/lib"
  cp -f "$REPO_ROOT/scripts/lib/test-slice.sh" "$fixture/scripts/lib/test-slice.sh"
  cp -f "$REPO_ROOT/scripts/lib/inner-parallelism.sh" "$fixture/scripts/lib/inner-parallelism.sh"
  cp -f "$REPO_ROOT/scripts/lib/harness-reap.sh" "$fixture/scripts/lib/harness-reap.sh"
  cp -f "$REPO_ROOT/scripts/push-gate-lock-lib.sh" "$fixture/scripts/push-gate-lock-lib.sh"
  cp -f "$REPO_ROOT/scripts/test-gitconfig-path" "$fixture/scripts/test-gitconfig-path"

  awk -v events_q="$events_q" '
    /^case "\$mode" in$/ {
      print "case \"$mode\" in"
      print "  serial-fail-fast)"
      print "    add_job \"serial-fails-first\" \"printf '\''%s\\n'\'' serial-fails-first >> " events_q "; exit 42\""
      print "    add_job \"serial-queued-after-failure\" \"printf '\''%s\\n'\'' serial-queued-after-failure >> " events_q "; exit 0\""
      print "    ;;"
      print "  parallel-fail-fast)"
      print "    add_job \"parallel-fails-first\" \"for i in {1..100}; do grep -qx parallel-already-running " events_q " && break; sleep 0.05; done; grep -qx parallel-already-running " events_q " || exit 99; printf '\''%s\\n'\'' parallel-fails-first >> " events_q "; exit 42\""
      print "    add_job \"parallel-already-running\" \"printf '\''%s\\n'\'' parallel-already-running >> " events_q "; for i in {1..100}; do grep -qx parallel-fails-first " events_q " && break; sleep 0.05; done; grep -qx parallel-fails-first " events_q " || exit 99; printf '\''%s\\n'\'' parallel-already-running-done >> " events_q "\""
      print "    add_job \"parallel-queued-after-failure\" \"printf '\''%s\\n'\'' parallel-queued-after-failure >> " events_q "; exit 0\""
      print "    ;;"
      print "  *)"
      print "    usage"
      print "    exit 1"
      print "    ;;"
      print "esac"
      skip=1
      next
    }
    skip && /^esac$/ {
      skip=0
      next
    }
    !skip { print }
  ' "$LOCAL_PARALLEL" >"$fixture/scripts/test-local-parallel"
  chmod +x "$fixture/scripts/test-local-parallel"
}

run_fixture() {
  local fixture="$1" mode="$2" jobs="$3" fail_fast="$4" out="$5"
  local logs="$fixture/logs-$mode-ff$fail_fast"
  mkdir -p "$logs"
  local runner=("$fixture/scripts/test-local-parallel")
  if [[ -n "${GC_TEST_LOCAL_PARALLEL_BASH:-}" ]]; then
    runner=("$GC_TEST_LOCAL_PARALLEL_BASH" "$fixture/scripts/test-local-parallel")
  fi

  set +e
  GC_TEST_NO_SLICE=1 \
    GC_PUSH_GATE_NO_CAP=1 \
    GC_TEST_NO_ORPHAN_SWEEP=1 \
    LOCAL_TEST_JOBS="$jobs" \
    LOCAL_TEST_FAIL_FAST="$fail_fast" \
    LOCAL_TEST_LOG_DIR="$logs" \
    "${runner[@]}" "$mode" >"$out" 2>&1
  local status=$?
  set -e

  printf '%s' "$status"
}

WORK="$(mktemp -d "${TMPDIR:-/var/tmp}/gc-local-fail-fast.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

EVENTS="$WORK/events"
EVENTS_Q="$(printf '%q' "$EVENTS")"
FIXTURE="$WORK/fixture"
mkdir -p "$FIXTURE"
build_fixture_runner "$FIXTURE" "$EVENTS_Q"

# Default (LOCAL_TEST_FAIL_FAST unset/0): every queued job still runs, and the
# runner exits with the failing job's own status, never xargs' 123.
OUT="$WORK/serial-default.out"
: >"$EVENTS"
status="$(run_fixture "$FIXTURE" serial-fail-fast 1 0 "$OUT")"
events="$(cat "$EVENTS")"
output="$(cat "$OUT")"
assert_eq "default.serial.exit_status_preserves_failure" "$status" "42"
assert_contains "default.serial.started_failing_job" "$events" "serial-fails-first"
assert_contains "default.serial.runs_queued_job_after_failure" "$events" "serial-queued-after-failure"
assert_contains "default.serial.progress_is_top_level" "$output" "test-local-progress "
assert_contains "default.serial.progress_reports_no_skips" "$output" "completed=2 failed=1 skipped=0"
assert_contains "default.serial.names_failed_job" "$output" "=== FAILED JOBS ==="

OUT="$WORK/parallel-default.out"
: >"$EVENTS"
status="$(run_fixture "$FIXTURE" parallel-fail-fast 2 0 "$OUT")"
events="$(cat "$EVENTS")"
output="$(cat "$OUT")"
assert_eq "default.parallel.exit_status_preserves_failure" "$status" "42"
assert_contains "default.parallel.drains_already_running_job" "$events" "parallel-already-running-done"
assert_contains "default.parallel.runs_queued_job_after_failure" "$events" "parallel-queued-after-failure"
assert_contains "default.parallel.progress_reports_no_skips" "$output" "completed=3 failed=1 skipped=0"

# LOCAL_TEST_FAIL_FAST=1: no queued job starts after the first failure; jobs
# already running are drained.
OUT="$WORK/serial-fail-fast.out"
: >"$EVENTS"
status="$(run_fixture "$FIXTURE" serial-fail-fast 1 1 "$OUT")"
events="$(cat "$EVENTS")"
output="$(cat "$OUT")"
assert_eq "failfast.serial.exit_status_preserves_failure" "$status" "42"
assert_contains "failfast.serial.started_failing_job" "$events" "serial-fails-first"
assert_not_contains "failfast.serial.did_not_start_queued_job_after_failure" "$events" "serial-queued-after-failure"
assert_contains "failfast.serial.progress_is_top_level" "$output" "test-local-progress "
assert_contains "failfast.serial.progress_reports_skipped_count" "$output" "skipped=1"
assert_contains "failfast.serial.names_failed_job" "$output" "=== FAILED JOBS ==="

OUT="$WORK/parallel-fail-fast.out"
: >"$EVENTS"
status="$(run_fixture "$FIXTURE" parallel-fail-fast 2 1 "$OUT")"
events="$(cat "$EVENTS")"
output="$(cat "$OUT")"
assert_eq "failfast.parallel.exit_status_preserves_first_failure" "$status" "42"
assert_contains "failfast.parallel.started_failing_job" "$events" "parallel-fails-first"
assert_contains "failfast.parallel.preserves_already_running_job" "$events" "parallel-already-running"
assert_contains "failfast.parallel.drains_already_running_job" "$events" "parallel-already-running-done"
assert_not_contains "failfast.parallel.did_not_start_queued_job_after_failure" "$events" "parallel-queued-after-failure"
assert_contains "failfast.parallel.progress_is_top_level" "$output" "test-local-progress "
assert_contains "failfast.parallel.progress_reports_skipped_count" "$output" "skipped=1"

OUT="$WORK/invalid.out"
status="$(run_fixture "$FIXTURE" serial-fail-fast 1 yes "$OUT")"
assert_eq "invalid_fail_fast_value_is_rejected" "$status" "1"
assert_contains "invalid_fail_fast_value_names_the_variable" "$(cat "$OUT")" "LOCAL_TEST_FAIL_FAST must be 0 or 1"

echo
echo "local-fail-fast tests: $pass passed, $fail failed"
[[ "$fail" -eq 0 ]]
