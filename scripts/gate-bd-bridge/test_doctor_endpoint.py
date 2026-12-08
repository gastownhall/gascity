"""Self-test for doctor_endpoint.py: the beads-store endpoint payload judge.

Run: python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
"""

import json
import os
import tempfile
import unittest

import doctor_endpoint as de


def doctor_line(endpoint, blocking=False):
    results = [
        {"name": "city-structure", "status": "ok", "severity": "blocking", "message": "ok"},
        {"name": "beads-store", "status": "ok", "severity": "blocking", "message": "bd",
         "payload": {"store": "BdStore", "endpoint": endpoint} if endpoint is not None else {"store": "BdStore"}},
    ]
    doc = {"passed": 2, "warned": 0, "failed": 0, "blocking_failed": 0, "fixed": 0, "results": results}
    if blocking:
        doc.update({"schema_version": "1", "ok": False,
                    "error": {"code": "doctor_blocking_failed", "message": "1", "exit_code": 1}})
    return json.dumps(doc)


LIVE_14 = {"root": "/c/.beads", "host": "127.0.0.1", "port": 40001, "pid": 7,
           "control_port": 40002, "control_proto": 1, "verdict": "live",
           "evidence": "argv+birth", "birth_evidence": "matched", "idle_policy": "never",
           "idle_policy_source": "sidecar", "expected_cursors": {"main": 74, "ignored": 0},
           "detail": "bd 1.4 proxy: the data port accepts only bd's BDPROXY1 handshake; not probed"}


class DoctorEndpointTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.log = os.path.join(self.dir, "doctor.log")

    def write(self, *lines):
        with open(self.log, "w") as f:
            f.write("$ gcity doctor --json\n")
            for line in lines:
                f.write(line + "\n")
            f.write("\n[exit 0]\n")

    def judge(self, endpoint, **kw):
        self.write(doctor_line(endpoint))
        return de.judge_bdproxy1(de.endpoint_from_log(self.log), **kw)

    def test_bd14_live_proxy_unprobed_is_clean(self):
        ok, detail = self.judge(dict(LIVE_14))
        self.assertTrue(ok, detail)

    def test_bd14_proxy_with_a_probe_fails(self):
        # WI-3's defect: gc doctor dials the BDPROXY1 port with plain MySQL.
        ep = dict(LIVE_14, probe="accepted_no_greeting")
        ok, detail = self.judge(ep)
        self.assertFalse(ok)
        self.assertIn("probe", detail)

    def test_missing_control_proto_fails(self):
        ep = dict(LIVE_14)
        del ep["control_proto"]
        ok, detail = self.judge(ep)
        self.assertFalse(ok)
        self.assertIn("control_proto", detail)

    def test_non_live_verdict_is_vacuous_and_fails(self):
        ok, detail = self.judge(dict(LIVE_14, verdict="dead"))
        self.assertFalse(ok)
        self.assertIn("live", detail)

    def test_no_endpoint_fails(self):
        ok, detail = self.judge(None)
        self.assertFalse(ok)
        self.assertIn("endpoint", detail)

    def test_blocking_envelope_and_pretty_noise_are_parsed(self):
        self.write("gc: some stderr line", doctor_line(dict(LIVE_14), blocking=True))
        ok, detail = de.judge_bdproxy1(de.endpoint_from_log(self.log))
        self.assertTrue(ok, detail)

    def test_unparseable_log_reports_no_endpoint(self):
        self.write("not json at all")
        self.assertIsNone(de.endpoint_from_log(self.log))

    def test_main_exit_codes(self):
        self.write(doctor_line(dict(LIVE_14)))
        self.assertEqual(de.main(["bdproxy1", "--log", self.log]), 0)
        self.write(doctor_line(dict(LIVE_14, probe="served")))
        self.assertEqual(de.main(["bdproxy1", "--log", self.log]), 1)
        self.assertEqual(de.main(["show", "--log", self.log]), 0)


if __name__ == "__main__":
    unittest.main()
