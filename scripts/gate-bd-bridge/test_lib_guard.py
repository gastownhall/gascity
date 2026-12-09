"""Self-test for lib.sh's version-guard checks, held to gc's own pinned text.

gc init and gc start refuse an out-of-range bd on WI-1's missing-dependency
line, which cmd/gc/bd_version_range_test.go pins as wantBd150RefusalLine
(TestDoStartRefusesOutOfRangeBd, TestFinalizeInitRefusesOutOfRangeBd). These
tests source lib.sh in bash and run the cell's checks on that line, so a change
on either side fails here instead of turning the neg-bd-* cells red.

Run: python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
"""

import json
import os
import re
import subprocess
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
LIB = os.path.join(HERE, "lib.sh")
PINNED = os.path.join(HERE, "..", "..", "cmd", "gc", "bd_version_range_test.go")
# What run_step writes before the output: the command line, whose city path
# holds the cell id.
INIT_CMD = "$ gc init --skip-provider-readiness --no-start --provider claude /r/w-neg-bd-fake-1.5.0/city"


def pinned_refusal():
    """wantBd150RefusalLine up to its install hint: the bd 1.5.0 line."""
    with open(PINNED) as f:
        m = re.search(r'^const wantBd150RefusalLine = ("(?:[^"\\]|\\.)*")', f.read(), re.M)
    if m is None:
        raise AssertionError(f"{PINNED} no longer pins wantBd150RefusalLine")
    return json.loads(m.group(1))


class GuardChecksTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.log = os.path.join(self.dir, "step.log")

    def write_log(self, *lines):
        with open(self.log, "w") as f:
            f.write("\n".join(lines) + "\n\n[exit 1]\n")

    def lib(self, script, *args):
        """Exit status of SCRIPT run in bash after sourcing lib.sh, with the
        gate's defaults (no GATE_* from this environment) under a scratch
        GATE_ROOT."""
        env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "GATE_ROOT": self.dir}
        proc = subprocess.run(["bash", "-c", 'source "$1" && shift && ' + script, "_", LIB, *args],
                              env=env, capture_output=True, text=True)
        self.assertIn(proc.returncode, (0, 1), proc.stderr)
        return proc.returncode

    def test_refusal_names_the_bd_gc_found(self):
        self.write_log(INIT_CMD, "gc init: missing required dependencies:", pinned_refusal())
        self.assertEqual(self.lib('guard_names_bd "$1" "$2"', "1.5.0", self.log), 0)

    def test_guard_regex_matches_the_refusal(self):
        # expect_refused's own grep.
        self.write_log(INIT_CMD, "gc init: missing required dependencies:", pinned_refusal())
        self.assertEqual(self.lib('grep -Eiq -- "$GATE_GUARD_REGEX" "$1"', self.log), 0)

    def test_command_line_alone_passes_neither_check(self):
        self.write_log(INIT_CMD, "gc init: some other failure")
        self.assertEqual(self.lib('guard_names_bd "$1" "$2"', "1.5.0", self.log), 1)
        self.assertEqual(self.lib('grep -Eiq -- "$GATE_GUARD_REGEX" "$1"', self.log), 1)

    def test_refusal_naming_another_bd_does_not_name_this_one(self):
        self.write_log(INIT_CMD, "gc init: missing required dependencies:", pinned_refusal())
        self.assertEqual(self.lib('guard_names_bd "$1" "$2"', "1.2.2", self.log), 1)

    def test_doctors_sentence_is_not_the_init_or_start_refusal(self):
        # gc doctor's bd-version-range message, which gc init and gc start
        # never print.
        self.write_log(INIT_CMD, "bd v1.5.0 is not supported: this gc supports bd >= 1.3.0 and < 1.5.0")
        self.assertEqual(self.lib('guard_names_bd "$1" "$2"', "1.5.0", self.log), 1)


if __name__ == "__main__":
    unittest.main()
