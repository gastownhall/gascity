# Implicit-agent startup prompt failure coverage

Work bead: `ga-bbapc4o6`. Source: refresh `ga-cdpeb4oa`, reviewed separately
under `ga-a35jxeav`, for [PR #9185](https://github.com/gastownhall/gascity/pull/9185).

An implicit provider agent has an empty `PromptTemplate`, but session resolution
selects a builtin worker prompt through `startupPromptTemplate`. A broken
template must prevent session resolution, and its error must identify the
selected builtin path. A read failure preserves the existing beacon fallback.
The refresh preserves these behaviors but its error tests exercise only an
explicit `prompt_template`.

## Scope and ownership

Refine and hand on the existing bead; one coverage scope needs one bead.
The validator writes the tests and hands the same bead to the builder. The
builder owns integration, final checks and review handoff. This scope adds
tests and their Bazel registration only. Any newly discovered production
defect is reported separately rather than expanding the refresh or duplicating
its fix. The refresh remains unblocked by this coverage work.

Exercise `resolveTemplate` with an implicit agent, `PromptTemplate == ""`, a
configured core pack, and owned prompt files. Reuse the existing implicit-agent
and prompt-error fixtures. Do not replace the selected path with an explicit
template or exercise only the rendering helper. No runtime session, live city,
provider login or network fixture is needed.

## Acceptance criteria

| Case | Expected behavior |
|---|---|
| Pool worker, `formula_v2 = false`, valid `.template.md` | Resolution succeeds and includes rendered content beneath the beacon. |
| Pool worker, malformed template action | Resolution fails; error contains `rendering prompt_template`, the selected nonempty builtin path, and the parse cause. No usable startup prompt is returned. |
| Pool worker, undefined referenced template | Resolution fails with the selected nonempty builtin path and execution cause; raw template text is not delivered. |
| Pool worker, selected file missing or unreadable | Resolution succeeds with beacon fallback; stderr identifies the selected path and read cause; builtin body is absent. |
| Graph worker, default formulas v2, valid plain `.md` | Resolution includes the body verbatim; template-like braces remain literal. A parse-error expectation for this file would change the existing contract. |
| Graph worker, selected file missing or unreadable | Resolution succeeds with beacon fallback and the path-bearing read warning. |

For each read branch, cover missing-file and injected non-not-found read errors
without relying on host permission bits. Assertions must distinguish the
selected path from the empty configured `PromptTemplate`. Existing explicit
prompt precedence, no-core-pack, nil-city, prompt-less explicit agent, and
successful implicit-agent tests remain passing; reuse their coverage rather
than repeating their matrices.

## Base, branches and landing guard

At intake, main is `ef23c881d38ba5b11a5d4b68909b9d62a90e3452`. The
published refresh is `origin/builder/ga-cdpeb4oa` at
`db15c8912454af496c57d341b72889e4a37852cb`. PR #9185 remains open with
head `c962d080dc88da332515059e5c2015e51cc0b9bc`; the refresh snapshot is
under review and is not yet that PR's live head.

Author a separate `fix/ga-bbapc4o6-implicit-prompt-tests` branch from the pinned
main. The new parse/execute tests should fail there because main silently
returns raw template content. Keep the tests compatible with that base: they
need not refer to the refresh's private typed read-error implementation.
In an owned disposable worktree, apply only the test patch to the pinned
refresh snapshot to establish candidate GREEN. Record actual named outcomes;
these are expectations until executed. An already-green case is a guard, not
RED evidence. If main has advanced, retain the pinned RED comparison and
record the actual new integration base.

Build: carry only this bead's test commit onto a fresh `fix/` branch
from current `origin/main` after the upstream behavior has landed. Before
opening the standalone coverage PR, verify the upstream landing through GitHub
and fetched main, then run the new tests against that unmodified production
tree. A squash may change ancestry, so record the actual landed commit and
named test results. Do not cherry-pick the refresh implementation into this
scope, target its branch, modify PR #9185, or block its review/deploy. If the
upstream fix is still absent, preserve the tests and report the unmet landing
guard; if it is closed without the behavior, return for sequencing. A new
production failure is a separate finding, not authorization to rebuild #9185.

## Evidence and gates

Run the focused owner with named output, for example:

```sh
bazel test //cmd/gc:gc_test \
  --test_filter='^TestResolveTemplateImplicitBuiltinPrompt' \
  --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all
```

Choose final test names and record them with the exact command, source SHA,
test commit, exit status and log path. Require named RED at the pinned main
and named GREEN on the refresh snapshot, including passing read-fallback
guards. No mutation is needed to claim a pre-existing failure; if a case
already passes, report it honestly. Preserve the existing explicit-template
error and implicit-startup contract tests. Run `make bazel-sync` for any file
or import registration, verify active pre-commit hooks, and run `make check`
on the final integrated tree. Expected test-first failures are never a green
gate claim. Acceptance/integration behavior is unchanged.

Complexity must show zero growth against the pinned integration base; never
edit `engdocs/complexity-baseline.json`. A green base requires a green canonical
merge check. Otherwise compare the base and merge check output with no worse
row, and require `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` to
print no new/regressed row or deleted function that still exists.
