import contextlib
import io
import json
import os
from pathlib import Path
import textwrap
import unittest
from unittest import mock


WORKFLOW = Path(__file__).resolve().parents[1] / "dispatch-labeled-pr-suite.yml"


def run_dispatch(*, response_status=204, **overrides):
    """Execute the workflow's Python with owned context and recording HTTP I/O."""
    workflow = WORKFLOW.read_text()
    marker = "python3 - <<'PY'\n"
    if workflow.count(marker) != 1:
        raise AssertionError("expected exactly one inline dispatcher Python script")
    source = textwrap.dedent(workflow.split(marker, 1)[1].split("\n          PY", 1)[0])
    script = compile(source, str(WORKFLOW), "exec")
    env = {
        "GH_TOKEN": "test-only-token",
        "REPOSITORY": "gastownhall/gascity",
        "BASE_REF": "main",
        "LABEL_NAME": "needs-mac",
        "PR_NUMBER": "7",
        "PR_DRAFT": "false",
        "PR_AUTHOR": "member-author",
        "PR_ASSOCIATION": "MEMBER",
        "PR_HEAD_REPO": "gastownhall/gascity",
        "PR_HEAD_REF": "topic",
        "PR_HEAD_SHA": "a" * 40,
    }
    for key, value in overrides.items():
        if value is None:
            env.pop(key, None)
        else:
            env[key] = value
    calls = []

    def read_allowlist(path, *args, **kwargs):
        if path.as_posix() != ".github/blacksmith-allowlist.txt":
            raise AssertionError(f"unexpected dispatcher file read: {path}")
        return "allowlisted-author # test fixture\n"

    def dispatch(request, *, timeout):
        calls.append({
            "url": request.full_url,
            "method": request.get_method(),
            "payload": json.loads(request.data),
            "timeout": timeout,
        })
        response = mock.MagicMock()
        response.__enter__.return_value.status = response_status
        return response

    output = io.StringIO()
    error = None
    with (
        mock.patch.dict(os.environ, env, clear=True),
        mock.patch.object(Path, "read_text", autospec=True, side_effect=read_allowlist),
        mock.patch("urllib.request.urlopen", side_effect=dispatch),
        contextlib.redirect_stdout(output),
    ):
        try:
            exec(script, {"__name__": "__main__"})
        except SystemExit as exc:
            if exc.code not in (None, 0):
                error = f"exit {exc.code}"
        except Exception as exc:
            error = f"{type(exc).__name__}: {exc}"
    return calls, output.getvalue(), error


class DispatchLabeledPRSuitePolicyTests(unittest.TestCase):
    def test_dispatch_accepts_github_success_statuses(self) -> None:
        workflow = WORKFLOW.read_text()

        self.assertIn("if response.status not in {200, 204}:", workflow)
        self.assertIn("unexpected dispatch status", workflow)

    def test_mac_fork_heads_are_refused_for_every_supported_base_and_trusted_author(self):
        for base in ("main", "release/v1.6.0", "hotfix/v1.5.4"):
            for author, association in (
                ("member-author", "MEMBER"),
                ("collaborator-author", "COLLABORATOR"),
                ("allowlisted-author", "CONTRIBUTOR"),
            ):
                with self.subTest(base=base, association=association):
                    calls, output, error = run_dispatch(
                        BASE_REF=base, PR_AUTHOR=author, PR_ASSOCIATION=association,
                        PR_HEAD_REPO="contributor/gascity",
                    )
                    self.assertIsNone(error, output)
                    self.assertEqual(calls, [], "a needs-mac fork head must issue no dispatch request")
                    self.assertIn("mac", output.lower())
                    self.assertRegex(output.lower(), r"skip|refus|not dispatch")
                    self.assertRegex(output.lower(), r"fork|own|head|source")

    def test_mac_missing_source_identity_is_an_explicit_refusal(self):
        for key in ("PR_HEAD_REPO", "PR_HEAD_SHA"):
            for value in ("", None):
                with self.subTest(key=key, value=value):
                    calls, output, error = run_dispatch(**{key: value})
                    self.assertEqual(calls, [], "incomplete source identity must issue no Mac dispatch")
                    self.assertIsNone(error, "missing identity needs a diagnostic, not a traceback")
                    self.assertRegex(output.lower(), r"skip|refus|not dispatch")

    def test_own_mac_heads_keep_explicit_source_and_base_payloads(self):
        for base in ("main", "release/v1.6.0", "hotfix/v1.5.4"):
            for association in ("OWNER", "MEMBER", "COLLABORATOR"):
                with self.subTest(base=base, association=association):
                    calls, output, error = run_dispatch(BASE_REF=base, PR_ASSOCIATION=association)
                    self.assertIsNone(error, output)
                    self.assertEqual(len(calls), 1, output)
                    self.assertEqual(calls[0], {
                        "url": "https://api.github.com/repos/gastownhall/gascity/actions/workflows/mac-regression.yml/dispatches",
                        "method": "POST",
                        "payload": {"ref": base, "inputs": {
                            "suite": "needs-mac", "pr_number": "7",
                            "head_repo": "gastownhall/gascity", "head_ref": "topic",
                            "head_sha": "a" * 40,
                        }},
                        "timeout": 30,
                    })

    def test_allowlisted_own_mac_head_still_dispatches(self):
        calls, output, error = run_dispatch(
            PR_AUTHOR="allowlisted-author", PR_ASSOCIATION="CONTRIBUTOR",
        )
        self.assertIsNone(error, output)
        self.assertEqual(len(calls), 1, output)
        self.assertEqual(calls[0]["payload"]["inputs"]["suite"], "needs-mac")

    def test_review_formulas_fork_dispatch_is_preserved(self):
        for base in ("main", "release/v1.6.0", "hotfix/v1.5.4"):
            with self.subTest(base=base):
                calls, output, error = run_dispatch(
                    BASE_REF=base, LABEL_NAME="needs-review-formulas",
                    PR_HEAD_REPO="contributor/gascity",
                )
                self.assertIsNone(error, output)
                self.assertEqual(len(calls), 1, output)
                self.assertTrue(calls[0]["url"].endswith("/review-formulas.yml/dispatches"))
                self.assertEqual(calls[0]["payload"], {"ref": base, "inputs": {
                    "pr_number": "7", "head_repo": "contributor/gascity",
                    "head_ref": "topic", "head_sha": "a" * 40,
                }})

    def test_draft_and_untrusted_author_guards_remain_effective(self):
        for label in ("needs-mac", "needs-review-formulas"):
            for overrides, reason in (
                ({"PR_DRAFT": "true"}, "draft"),
                ({"PR_AUTHOR": "outside-author", "PR_ASSOCIATION": "CONTRIBUTOR"}, "not trusted"),
            ):
                with self.subTest(label=label, reason=reason):
                    calls, output, error = run_dispatch(LABEL_NAME=label, **overrides)
                    self.assertIsNone(error, output)
                    self.assertEqual(calls, [], output)
                    self.assertIn(reason, output)

    def test_actual_dispatch_accepts_success_and_reports_failure(self):
        for status in (200, 204, 500):
            with self.subTest(status=status):
                calls, output, error = run_dispatch(response_status=status)
                self.assertEqual(len(calls), 1)
                if status in (200, 204):
                    self.assertIsNone(error, output)
                else:
                    self.assertIn("unexpected dispatch status 500", error or "")


if __name__ == "__main__":
    unittest.main(verbosity=2)
