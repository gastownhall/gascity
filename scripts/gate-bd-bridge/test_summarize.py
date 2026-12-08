import json
import os
import tempfile
import unittest

import summarize


def cell(cid, verdict, steps=()):
    return {"cell": cid, "title": cid, "verdict": verdict, "toolsets": "", "steps": list(steps)}


class SummarizeTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()

    def put(self, doc):
        d = os.path.join(self.dir, "results-" + doc["cell"], "out")
        os.makedirs(d)
        with open(os.path.join(d, "cell.json"), "w") as f:
            json.dump(doc, f)

    def test_missing_cell_fails_the_matrix(self):
        self.put(cell("b-proxied", "pass"))
        s = summarize.summarize(summarize.load_results(self.dir),
                                [{"id": "b-proxied"}, {"id": "c-upgrade"}])
        self.assertEqual(s["verdict"], "fail")
        self.assertEqual(s["cells"][1]["verdict"], "missing")

    def test_advisory_failure_does_not_fail_the_matrix(self):
        self.put(cell("b-proxied", "pass"))
        self.put(cell("b-dolt-pinned", "fail", [
            {"name": "gc-start-first", "status": "fail", "kind": "required", "detail": "exit 1"}]))
        s = summarize.summarize(summarize.load_results(self.dir),
                                [{"id": "b-proxied"}, {"id": "b-dolt-pinned", "advisory": True}])
        self.assertEqual(s["verdict"], "pass")
        self.assertEqual(s["cells"][1]["required_failures"][0]["name"], "gc-start-first")
        self.assertIn("b-dolt-pinned (advisory) | fail", summarize.markdown(s))

    def test_required_failure_fails_and_is_named(self):
        self.put(cell("neg-fake", "fail", [
            {"name": "gc-init-refuses-bd-1.5.0", "status": "fail", "kind": "required", "detail": "exit 0 | x"},
            {"name": "gc-bd-list", "status": "fail", "kind": "observe", "detail": ""}]))
        s = summarize.summarize(summarize.load_results(self.dir), [{"id": "neg-fake"}])
        self.assertEqual(s["verdict"], "fail")
        md = summarize.markdown(s)
        self.assertIn("`gc-init-refuses-bd-1.5.0`: exit 0 \\| x", md)
        self.assertIn("observed `gc-bd-list`", md)


if __name__ == "__main__":
    unittest.main()
