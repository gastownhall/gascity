"""Self-test for doctor_retry.py and lib.sh doctor_with_order_retry.

The fixtures under testdata/doctor are real gc doctor step logs from RC Gate
runs:
  order-firing-current-only.log  b-direct running doctor, run 48423667620: the
                                 cold-start false positive (retry)
  order-firing-current-and-beads-store.log
                                 c-upgrade-managed p1 doctor: a stale order
                                 next to a real failure (no retry)
  clean.log                      b-direct restart doctor, run 48423667620

Run: python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
"""

import json
import os
import shutil
import subprocess
import tempfile
import unittest

import doctor_retry as dr

HERE = os.path.dirname(os.path.abspath(__file__))
LIB = os.path.join(HERE, "lib.sh")
FIXTURES = os.path.join(HERE, "testdata", "doctor")
RETRY = os.path.join(FIXTURES, "order-firing-current-only.log")
MIXED = os.path.join(FIXTURES, "order-firing-current-and-beads-store.log")
CLEAN = os.path.join(FIXTURES, "clean.log")


def synthetic(results, blocking_failed=None):
    """A doctor step log holding one report with RESULTS."""
    if blocking_failed is None:
        blocking_failed = sum(1 for r in results if r["status"] == "error" and r["severity"] == "blocking")
    doc = {"passed": 1, "warned": 0, "failed": blocking_failed, "blocking_failed": blocking_failed,
           "fixed": 0, "results": results}
    return "$ gcity doctor --json --check-timeout 120s\n" + json.dumps(doc) + "\n\n[exit 1]\n"


def result(name, status="error", severity="blocking"):
    return {"name": name, "status": status, "severity": severity, "message": name}


class ClassifyTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir)

    def classify_text(self, text):
        path = os.path.join(self.dir, "doctor.log")
        with open(path, "w") as f:
            f.write(text)
        return dr.classify(dr.last_report(path))

    def test_cold_start_stale_order_is_retryable(self):
        code, detail = dr.classify(dr.last_report(RETRY))
        self.assertEqual(code, dr.EXIT_RETRY, detail)
        self.assertIn("dolt-health", detail)

    def test_stale_order_next_to_another_blocking_failure_is_not(self):
        code, detail = dr.classify(dr.last_report(MIXED))
        self.assertEqual(code, dr.EXIT_FAIL, detail)
        self.assertIn("beads-store", detail)

    def test_clean_report(self):
        self.assertEqual(dr.classify(dr.last_report(CLEAN))[0], dr.EXIT_CLEAN)

    def test_other_single_blocking_failure_is_not_retryable(self):
        code, _ = self.classify_text(synthetic([result("ok-check", "ok"), result("beads-store")]))
        self.assertEqual(code, dr.EXIT_FAIL)

    def test_advisory_stale_order_and_warnings_do_not_count(self):
        # A warning, even of blocking severity, never fails doctor.
        code, _ = self.classify_text(synthetic([result("agent-sessions", "warning"),
                                                result("beads-store", "error", "advisory")]))
        self.assertEqual(code, dr.EXIT_CLEAN)

    def test_count_mismatch_fails_closed(self):
        # blocking_failed says 2 but only order-firing-current is visible.
        code, detail = self.classify_text(synthetic([result("order-firing-current")], blocking_failed=2))
        self.assertEqual(code, dr.EXIT_FAIL, detail)

    def test_no_report_fails(self):
        code, _ = self.classify_text("$ gcity doctor --json\ngc doctor: panic\n\n[exit 1]\n")
        self.assertEqual(code, dr.EXIT_FAIL)

    def test_cli_exit_codes(self):
        for log, want in ((RETRY, 3), (MIXED, 1), (CLEAN, 0)):
            proc = subprocess.run(["python3", os.path.join(HERE, "doctor_retry.py"), "classify", "--log", log],
                                  capture_output=True, text=True)
            self.assertEqual(proc.returncode, want, (log, proc.stdout, proc.stderr))


# fake-doctor replays one fixture per call (its log body after the command
# line, exiting with the code on its "[exit N]" line), staying on the last
# one. The loop's sleep advances bash's clock instead of waiting.
FAKE_DOCTOR = r'''#!/usr/bin/env bash
n=$(( $(cat "$FAKE_CALLS" 2>/dev/null || echo 0) + 1 ))
echo "$n" >"$FAKE_CALLS"
read -ra fx <<<"$FAKE_FIXTURES"
f="${fx[$(( n <= ${#fx[@]} ? n - 1 : ${#fx[@]} - 1 ))]}"
sed -e '1d' -e '/^\[exit [0-9]*\]$/d' "$f"
exit "$(sed -n 's/^\[exit \([0-9]*\)\]$/\1/p' "$f" | tail -n1)"
'''

LOOP = r'''
sleep() { SECONDS=$((SECONDS + $1)); }
doctor_with_order_retry gc-doctor-running required "$FAKE_DOCTOR"
echo "FAILED=${GATE_REQUIRED_FAILED:-0}"
'''


class RetryLoopTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir)
        self.out = os.path.join(self.dir, "out")
        os.makedirs(os.path.join(self.out, "logs"))

    def run_loop(self, *fixtures, pause=20, budget=240):
        fake = os.path.join(self.dir, "fake-doctor")
        with open(fake, "w") as f:
            f.write(FAKE_DOCTOR)
        os.chmod(fake, 0o755)
        env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "GATE_ROOT": self.dir,
               "GATE_OUT": self.out, "FAKE_DOCTOR": fake, "FAKE_FIXTURES": " ".join(fixtures),
               "FAKE_CALLS": os.path.join(self.dir, "calls"),
               "GATE_DOCTOR_RETRY_PAUSE": str(pause), "GATE_DOCTOR_RETRY_BUDGET": str(budget)}
        script = 'source "$1" && GATE_STEP_SEQ=0 && ' + LOOP
        proc = subprocess.run(["bash", "-c", script, "_", LIB],
                              env=env, capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        with open(os.path.join(self.out, "steps.jsonl")) as f:
            steps = [json.loads(line) for line in f]
        with open(os.path.join(self.dir, "calls")) as f:
            calls = int(f.read())
        failed = proc.stdout.strip().splitlines()[-1] == "FAILED=1"
        return steps, calls, failed

    def test_clean_first_run_passes_without_retry(self):
        steps, calls, failed = self.run_loop(CLEAN)
        self.assertEqual(calls, 1)
        self.assertFalse(failed)
        self.assertEqual([(s["name"], s["status"], s["detail"]) for s in steps],
                         [("gc-doctor-running", "pass", "exit 0")])

    def test_stale_order_then_clean_passes_on_the_last_run(self):
        steps, calls, failed = self.run_loop(RETRY, RETRY, CLEAN)
        self.assertEqual(calls, 3)
        self.assertFalse(failed)
        self.assertEqual([(s["name"], s["status"], s["kind"]) for s in steps], [
            ("gc-doctor-running-stale-order-1", "info", "observe"),
            ("gc-doctor-running-stale-order-2", "info", "observe"),
            ("gc-doctor-running", "pass", "required"),
        ])
        # Every attempt keeps its own log.
        logs = [s["log"] for s in steps]
        self.assertEqual(len(set(logs)), 3)
        for log in logs:
            self.assertTrue(os.path.exists(os.path.join(self.out, log)), log)
        self.assertIn("order-firing-current", steps[0]["detail"])
        self.assertIn("attempt 3", steps[-1]["detail"])

    def test_still_stale_at_budget_end_fails(self):
        # 20s pauses in a 60s budget: attempts at 0s, 20s; at 40s the next
        # pause would reach the budget, so the third run is judged.
        steps, calls, failed = self.run_loop(RETRY, pause=20, budget=60)
        self.assertEqual(calls, 3)
        self.assertTrue(failed)
        self.assertEqual(steps[-1]["name"], "gc-doctor-running")
        self.assertEqual(steps[-1]["status"], "fail")
        self.assertIn("still stale after 3 attempt(s)", steps[-1]["detail"])
        self.assertEqual([s["status"] for s in steps[:-1]], ["info", "info"])

    def test_default_budget_allows_eleven_retries(self):
        steps, calls, failed = self.run_loop(RETRY)
        self.assertTrue(failed)
        self.assertEqual(calls, 12)  # runs at 0, 20, ..., 220s

    def test_other_blocking_failure_fails_without_retry(self):
        steps, calls, failed = self.run_loop(MIXED, CLEAN)
        self.assertEqual(calls, 1)
        self.assertTrue(failed)
        self.assertEqual([(s["name"], s["status"]) for s in steps], [("gc-doctor-running", "fail")])

    def test_stale_order_then_other_failure_fails(self):
        steps, calls, failed = self.run_loop(RETRY, MIXED, CLEAN)
        self.assertEqual(calls, 2)
        self.assertTrue(failed)
        self.assertEqual([s["status"] for s in steps], ["info", "fail"])

    def test_non_doctor_exit_code_fails_without_retry(self):
        crash = os.path.join(self.dir, "crash.log")
        with open(RETRY) as f:
            body = f.read().split("\n", 1)[1].replace("[exit 1]", "[exit 2]")
        with open(crash, "w") as f:
            f.write("$ gcity doctor --json\n" + body)
        steps, calls, failed = self.run_loop(crash, CLEAN)
        self.assertEqual(calls, 1)
        self.assertTrue(failed)


if __name__ == "__main__":
    unittest.main()
