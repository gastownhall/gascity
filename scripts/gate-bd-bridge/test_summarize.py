import json
import os
import re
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
        self.put(cell("c-upgrade-managed", "fail", [
            {"name": "gc-start-first", "status": "fail", "kind": "required", "detail": "exit 1"}]))
        s = summarize.summarize(summarize.load_results(self.dir),
                                [{"id": "b-proxied"}, {"id": "c-upgrade-managed", "advisory": True}])
        self.assertEqual(s["verdict"], "pass")
        self.assertEqual(s["cells"][1]["required_failures"][0]["name"], "gc-start-first")
        self.assertIn("c-upgrade-managed (advisory) | fail", summarize.markdown(s))

    def test_required_failure_fails_and_is_named(self):
        self.put(cell("neg-fake", "fail", [
            {"name": "gc-init-refuses-bd-1.5.0", "status": "fail", "kind": "required", "detail": "exit 0 | x"},
            {"name": "gc-bd-list", "status": "fail", "kind": "observe", "detail": ""}]))
        s = summarize.summarize(summarize.load_results(self.dir), [{"id": "neg-fake"}])
        self.assertEqual(s["verdict"], "fail")
        md = summarize.markdown(s)
        self.assertIn("`gc-init-refuses-bd-1.5.0`: exit 0 \\| x", md)
        self.assertIn("observed `gc-bd-list`", md)



WORKFLOW = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                        "..", "..", ".github", "workflows", "bd-bridge-gate.yml")


class WorkflowCellsTest(unittest.TestCase):
    """The matrix (which job runs, and which has continue-on-error) and the
    summary's cells.json (which verdict blocks) must name the same cells and
    the same advisory set, or an "advisory" cell silently blocks the gate."""

    def load(self):
        text = open(WORKFLOW).read()
        matrix = {}
        for m in re.finditer(r"^\s*- \{ id: ([\w.-]+),.*?\}\s*$", text, re.M):
            matrix[m.group(1)] = "advisory: true" in m.group(0)
        start = text.index("cat >cells.json <<'EOF'") + len("cat >cells.json <<'EOF'")
        cells = json.loads(text[start:text.index("EOF", start)])
        return matrix, {c["id"]: bool(c.get("advisory")) for c in cells}

    def test_matrix_and_summary_agree(self):
        matrix, cells = self.load()
        self.assertTrue(matrix)
        self.assertEqual(sorted(matrix), sorted(cells))
        self.assertEqual({k for k, v in matrix.items() if v}, {k for k, v in cells.items() if v})

    def test_advisory_cells_are_continue_on_error(self):
        self.assertIn("continue-on-error: ${{ matrix.advisory == true }}", open(WORKFLOW).read())

if __name__ == "__main__":
    unittest.main()
