"""Self-test for bead_state.py over read-back logs shaped like the cells' own
(`gcity bd show|list ... --json`, as run 47979895983 logged them).
"""

import json
import os
import tempfile
import unittest

import bead_state as bs


def issue(bead_id, title, status, assignee=None):
    doc = {"id": bead_id, "title": title, "status": status, "priority": 2, "issue_type": "task"}
    if assignee:
        doc["assignee"] = assignee
    return doc


def step_log(command, issues, notice="gc bd: answering from the city store", rc=0):
    """A run_step log: the command line, gc's notice, bd's JSON, the exit."""
    return f"$ {command}\n{notice}\n{json.dumps(issues, indent=2)}\n\n[exit {rc}]\n"


OPEN = issue("ci-22j", "gate open first", "open")
CLAIMED = issue("ci-6fa", "gate claimed first", "in_progress", "gate-worker")
CLOSED = issue("ci-7bs", "gate closed first", "closed")
RIG = issue("ga-ub4", "gate rig first", "open")
LIST_LOG = step_log("gcity bd list --all --json", [issue("ci-cup", "gate post-p1", "open"), OPEN, CLAIMED, CLOSED])


class IssuesTest(unittest.TestCase):
    def test_reads_every_issue_after_gc_notice(self):
        self.assertEqual(sorted(bs.issues(LIST_LOG)), ["ci-22j", "ci-6fa", "ci-7bs", "ci-cup"])

    def test_single_object_and_data_envelope(self):
        text = "$ x\n" + json.dumps(CLOSED) + "\n" + json.dumps({"data": [RIG]}) + "\n"
        self.assertEqual(sorted(bs.issues(text)), ["ci-7bs", "ga-ub4"])

    def test_a_refusal_has_no_issues(self):
        text = "$ gcity bd list --all --json\nError: schema version mismatch: database is at v66\n\n[exit 1]\n"
        self.assertEqual(bs.issues(text), {})


class MismatchTest(unittest.TestCase):
    def test_closed_state_is_read_from_the_field_not_the_title(self):
        # Run 47979895983's closed-state check passed this log: the title says
        # "closed" while the bead is open again.
        reopened = dict(CLOSED, status="open")
        log = step_log("gcity bd show ci-7bs --json", [reopened])
        miss = bs.mismatches(bs.issues(log), [bs.parse_want("ci-7bs=closed")])
        self.assertEqual(len(miss), 1)
        self.assertIn("status='open'", miss[0])
        self.assertEqual(bs.mismatches(bs.issues(step_log("x", [CLOSED])), [bs.parse_want("ci-7bs=closed")]), [])

    def test_a_lost_assignee_is_reported(self):
        unassigned = dict(CLAIMED)
        del unassigned["assignee"]
        miss = bs.mismatches(bs.issues(step_log("x", [unassigned])), [bs.parse_want("ci-6fa=in_progress:gate-worker")])
        self.assertEqual(len(miss), 1)
        self.assertIn("assignee=''", miss[0])

    def test_an_unexpected_assignee_is_reported(self):
        claimed_open = dict(OPEN, assignee="gate-worker")
        miss = bs.mismatches(bs.issues(step_log("x", [claimed_open])), [bs.parse_want("ci-22j=open")])
        self.assertEqual(len(miss), 1)

    def test_an_absent_bead_is_reported_even_when_the_command_line_names_it(self):
        log = step_log("gcity bd show ci-7bs --json", [])
        miss = bs.mismatches(bs.issues(log), [bs.parse_want("ci-7bs=closed")])
        self.assertEqual(miss, ["ci-7bs: not in bd's output"])

    def test_bad_wants_are_rejected(self):
        for spec in ("=open", "ci-1", "ci-1=", "ci-1=open:"):
            with self.assertRaises(ValueError):
                bs.parse_want(spec)


class ManifestTest(unittest.TestCase):
    MANIFEST = {"open": "ci-22j", "claimed": "ci-6fa", "closed": "ci-7bs", "rig": "ga-ub4",
                "mail_subject": "gate-mail", "worker": "gate-worker"}

    def test_city_items_as_the_work_loop_left_them(self):
        wants = bs.manifest_wants(self.MANIFEST, "city")
        self.assertEqual(bs.mismatches(bs.issues(LIST_LOG), wants), [])

    def test_claimed_item_closed_in_p1_must_read_closed(self):
        m = dict(self.MANIFEST, claimed_closed_in_p1=True)
        miss = bs.mismatches(bs.issues(LIST_LOG), bs.manifest_wants(m, "city"))
        self.assertEqual(len(miss), 1)
        self.assertIn("ci-6fa", miss[0])
        closed_claim = dict(CLAIMED, status="closed")
        log = step_log("gcity bd list --all --json", [OPEN, closed_claim, CLOSED])
        self.assertEqual(bs.mismatches(bs.issues(log), bs.manifest_wants(m, "city")), [])

    def test_rig_item(self):
        log = step_log("gcity bd --rig gaterig show ga-ub4 --json", [RIG], 'gc bd: answering from the rig "gaterig" store')
        self.assertEqual(bs.mismatches(bs.issues(log), bs.manifest_wants(self.MANIFEST, "rig")), [])
        self.assertEqual(len(bs.mismatches(bs.issues(LIST_LOG), bs.manifest_wants(self.MANIFEST, "rig"))), 1)


class MainTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.log = os.path.join(tmp.name, "read.log")
        self.manifest = os.path.join(tmp.name, "manifest.json")
        with open(self.manifest, "w") as f:
            json.dump(ManifestTest.MANIFEST, f)

    def run_main(self, text, *args):
        with open(self.log, "w") as f:
            f.write(text)
        return bs.main(["--log", self.log, *args])

    def test_exit_codes(self):
        self.assertEqual(self.run_main(LIST_LOG, "--manifest", self.manifest, "--scope", "city"), 0)
        self.assertEqual(self.run_main(LIST_LOG, "--want", "ci-7bs=closed", "--want", "ci-22j=open"), 0)
        self.assertEqual(self.run_main(LIST_LOG, "--want", "ci-22j=closed"), 1)
        self.assertEqual(self.run_main("no json\n", "--manifest", self.manifest, "--scope", "city"), 1)

    def test_nothing_to_judge_is_a_usage_error(self):
        with self.assertRaises(SystemExit):
            self.run_main(LIST_LOG)


if __name__ == "__main__":
    unittest.main()
