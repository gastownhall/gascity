# Require Windows compilation for the whole module

Root: ga-0k59jusl. Public regression: [#9583](https://github.com/gastownhall/gascity/issues/9583).
Pinned intake base: `0d4388bcb772fbe05abd3c1fefde48ca2ce17569`.

The operator requires main to compile for Windows before a change can merge.
Every package in the root module must build and have its tests compile/link;
adding a package must include it automatically. This strengthens the existing
required Windows cross-compile job. Native test execution and Windows release
archives remain separate work.

## Evidence and limits

- [#8977](https://github.com/gastownhall/gascity/pull/8977), merged 2026-11-09,
  intentionally introduced incremental Windows allowlists. The present operator
  request supersedes that coverage policy; growing another allowlist is insufficient.
- [#9129](https://github.com/gastownhall/gascity/pull/9129), merge
  `a07d754c757556d8d9af00d2819be65750d8e968` on 2026-11-13, introduced the missing
  Windows definition of `proctable.ScanBySessionIDOutsideTmux`. Its
  [cross-compile](https://github.com/gastownhall/gascity/actions/runs/43347392347/job/131630101053)
  and [native-test](https://github.com/gastownhall/gascity/actions/runs/43347392347/job/131630101137)
  jobs both passed. The affected import closure was outside the compiled subset.
- At the pinned base, `.github/workflows/ci.yml` builds `build.txt` and compiles
  tests from `test-build.txt`. Both `Check` and `CI / required` already depend on
  `windows-lane`; it has no path filter. Live main ruleset 14017226 is active,
  requires `Check`, and has a merge queue. Active ruleset 24480948 requires
  `CI / required` on hotfix/release branches. The classic branch-protection
  endpoint returns 404; that is not evidence of an unprotected main.
- Existing repair: ga-52lxm5zi -> ga-0d9apf50 -> open deploy ga-3jwum92d,
  reviewed source `2a52eec9e236b9c1e99f2db84798813d5133b950`. Its ancestor
  `9bf245ff7f189b2fa17d143221821643b2dcc001` supplies the missing definition
  and platform helpers. The reviewed tip also removes runtime/exec and
  runtimecontract from test-build: their test dependency's `reference.OnFirstOp`
  uses `syscall.Mkfifo`. That workaround does not satisfy whole-module coverage.
- A fresh whole-module Windows build/test-compile has not been run during PM
  intake. The complete latent failure inventory and repair landing date are
  unknown. The investigator must measure them; no fixed package/error count is
  an acceptance oracle. Search history and contributor work before duplicating fixes.

## Acceptance contract

W1. On every PR and merge-group commit, the existing Windows cross-compile
job builds the full root Go module and compiles/links the tests of its packages
for Windows. The root command package, cmd/gc, and the runtime/proctable import
closure are included. No build/test-compile package allowlist, denylist,
changed-path filter, error masking, or success-on-skip may narrow that promise.
The coverage follows the toolchain's complete `./...` package set for the target
and existing default build tags; this does not newly require every optional tag
combination. A genuinely platform-specific source may use correct constraints,
but blanket exclusions/stubs that evade supported Windows behavior do not count.

W2. A newly added package and a Windows-only compile error in an ordinary file
or `_test.go` file are picked up without editing a manifest. A compile or link
failure returns nonzero and makes both required rollups fail. Existing macOS
whole-module and separate tools/nogo analyzer build/test-compile coverage remain
effective. Preserve native Windows test coverage and its independent execution
allowlist; this scope does not convert all tests to native execution. Nogo
continues to own lint/vet, without a duplicate legacy vet lane.

W3. Keep `Windows lane / cross-compile`, `Check`, and `CI / required` identities
and required fan-in. Exercise the actual aggregate logic against success,
failure, cancellation, missing/unknown, and skipped Windows outcomes: success
passes; all non-success Windows outcomes fail. Preserve supported PR events,
fork behavior, push coverage, runner policy, and merge-group checkout semantics.
Avoid new required-context settings when the existing enforced aggregate already
provides the guarantee. If live settings drift, record the exact correction for
the authorized repository owner and keep activation open until verified.

W4. Before claiming delivery, attach exact-SHA, real Actions evidence for a green
whole-module Windows build and test-compile and green required aggregates. On an
isolated regression branch, undo the relevant existing Windows repair (or show
an equivalent precise missing-symbol regression if later code prevents a clean
revert). The real cross-compile and required aggregate must go red because of
that compiler diagnostic, and merge must be blocked. Also cover a test-only
compile break and a new package outside the retired lists through meaningful
fixtures/policy tests or an isolated CI run. Red/green comparisons name tested
SHAs, package coverage, command, exit status, diagnostic, and run/check URLs.
Do not merge a deliberately broken branch or weaken settings to prove the gate.

W5. Retiring the allowlists cannot hide existing failures. Inventory every
observed whole-module failure on pinned main and on the exact repair candidate,
separating production compile, test compile/link, platform constraints,
dependencies/toolchain, and infrastructure. Preserve real diagnostics. Link each
remaining defect to its existing repair or a distinct owning fix; route design
questions to architecture. No speculative broad port, new SDK surface, dummy
success implementation, exclusion ratchet, or contributor branch rewrite belongs
to this workflow scope. Keep the gate honest while substantive blockers land.

W6. Read TESTING.md and scripts/AGENTS.md before test work, plus each owning
area's instructions before platform fixes. Write regression tests first and
observe failure, then implement on the same test-first bead. Run Bazel package
and repository gates; actual Windows Actions compile evidence complements them.
For CI config changes, follow the existing exact-source CI accounting and
review/deploy process. No local plain-Go test pass replaces the Bazel gates.
Run bazel-sync for new files/imports, check-hooks, active staged pre-commit,
make check, and the matching behavior tiers if production fixes need them.
Complexity has zero growth against the pinned gate base: use the base/merge
comparison when the baseline is already red, and never refresh the feature's
complexity baseline to conceal growth. Policy tests derive package sets rather
than fixing a package count. No runtime/API/config changes are authorized by
the CI child merely to make its fixtures convenient.

## Work packages

| Scope | Owner and route | Deliverable |
| --- | --- | --- |
| A: ga-c6388sbg, full-module compile gate | Validator, `needs-tests`, then builder on the same bead | Workflow coverage, retired build/test-compile manifests, regression and aggregate policy proofs; W1-W4/W6 |
| B: ga-bwyqnvlr, latent Windows compile gaps | Investigator, `needs-investigation` | Exact-base/candidate diagnostic inventory, existing-fix reconciliation, distinct owned successors for substantive gaps; W5 |
| C: ga-bib4redc, activation and landing | Mayor-held coordination through an unrouted `parent-record` | Actual code/fix landing, full green run, adversarial red/merge-block proof and live required-gate verification |

A and B can start independently: A owns workflow/policy code, B owns diagnosis
and prerequisite reconciliation, not another implementation of A. Connect them
with related evidence. If B establishes a real new blocking prerequisite, add
the same-store `blocks` edge on A and read it back; a report's closure alone is
not proof its fixes landed. Track B's real fix/review/deploy descendants in C.
The existing repair ga-3jwum92d is related provenance; do not replace it, mark it
landed from a closed builder/reviewer bead, or introduce arbitrary ordering
against unrelated releases. Delivery requires an actually green combined tree.

Build (A): expand the current Windows build and compile-only test steps to
the whole root module, maintain existing tools/nogo/macOS/native behavior and
required rollups, remove retired build/test-compile inventory consumers, and
add only the necessary repository-owned policy/regression tests. Reuse existing
workflow parsers and aggregate tests. Fixes that change production behavior
need their own evidence and owner; coordinate with B and the existing repair.

C stays open, unassigned, and unrouted; never sling it or treat it as a code
task. Its closure requires the implementation commit(s) on the consumer ref,
green full-module Actions evidence, the real repair-reversion red proof, and
live required settings/fan-in checked at the final SHA. A report, test plan,
review PASS, or PM closure cannot substitute for those receipts.

## Publication and handoff

Publish this plan on `docs/ga-0k59jusl-windows-compile-gate`, then verify the
tracked file, pushed SHA, clean scope, routing labels and each recipient's own
claimability. Send final context through gc-mail and verify its receipt. Close
the PM root for completed breakdown only. Until the plan lands on origin/main,
record its work outcome as blocked with the published commit, branch and work
directory; C continues to represent the undelivered product behavior.

The separate Windows release request ga-7y1y2b5t owns amd64/arm64 zip delivery.
This plan neither promises those archives nor changes release signing or assets.
