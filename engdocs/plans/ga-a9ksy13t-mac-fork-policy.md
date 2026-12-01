# Plan: truthful macOS CI evidence

Root: `ga-a9ksy13t`

Source: the two-part architect ruling in that bead, 2026-12-01

Pinned source: `b23d0b941e821abcfac61999435abe5e7e01cebc`

Class: P3 machinery, normal admission and budget

## Outcome and present limit

Contributors should be able to tell whether macOS tests ran and which revision
they tested. A future funded smoke run should cover the merge-group commit;
making that evidence merge-blocking remains an operator decision.

Today the workflow skips fork PRs and requests no Mac tier for merge groups,
yet its summary can be green and its reason says Mac was verified at PR head.
The architect's audit found 274 fork PRs among 588 merges since November 1:
none received automatic pre-merge Mac execution. Three manual fork-head runs
existed for two of them; none passed. These are historical audit findings,
not executions or measurements performed by PM.

Package A fixes the false signal and explains the actual coverage. It adds no
automatic Mac execution. Package B, if funded, adds advisory merge-group
smoke. It provides detection on the landed revision rather than a merge veto.
Packages C and D below are recorded alternatives, with no implementation bead.

## Work packages

Every implementation scope is one `needs-tests` bead. Validator authors the
guards and passes that same bead to builder; there is no second build copy.
Detailed Build scope, measurable acceptance and common verification rules are
in each bead's notes and acceptance field.

| Bead | Scope | Start prerequisite | Route |
| --- | --- | --- | --- |
| `ga-ismqdw.4` | A3: show a job-level skipped summary when nothing ran; keep selected tiers fail-closed; put reason and tested revision in the gate summary | Current-source intake | Validator, then same bead to builder |
| `ga-11i28b8d` | A1/A2/A4/A5: correct coverage claims, identify dispatched revisions safely, publish the contributor coverage matrix | A3 actually landed | Validator, then same bead to builder |
| `ga-6jcoya6h` | B: advisory, credential-free smoke on each merge-group commit, bounded jobs and a defined soak handoff | Explicit operator spend approval on `ga-ismqdw.3`, both A scopes landed, and the baseline/soak start guard | Validator after prerequisites, then same bead to builder |

A3 belongs to the existing `ga-ismqdw` parent. Its separate
`discovered-from` edge points to this root. The other two scopes also carry
their real origin back to this root; no new parent replaces the old problem.

The same-store blocking graph is:

```text
ga-ismqdw.4 -> ga-11i28b8d -> ga-6jcoya6h
                                  ^
ga-ismqdw.3 (operator U1) ----------+
```

An arrow means the left item is a prerequisite of the right. Raw dependency
readback is the record for these edges. Parent/origin links are not blocking
edges. The A ordering avoids concurrent edits to the same workflow and lets
the visibility text describe the implemented summary state.

### A3: skip means unrun

The summary job is skipped when the gate succeeded and selected no tier. A
failed gate or selected failed, cancelled, skipped or missing job still makes
the summary fail. Its script also fails if it runs despite no selected tier:
that is condition/script drift, not a successful Mac run.

The gate remains an always-present explanation of the reason and revision
kind/SHA. New values reach scripts through environment variables. The summary
context keeps its existing name; no publisher or permission is added.

Tests retain the existing routing table and add meaningful controls for
vacuous success, incomplete summary conditions, selected-tier masking, missing
revision identity and smoke secret references. Watchdog rows pin that skipped
Mac evidence fails a `needs-mac` request, that old-head success cannot satisfy
a new head, and that a current successful selected smoke run can satisfy it.

This makes a latent consequence visible: a fork or draft PR carrying
`needs-mac` has red, non-required `Evidence / critical-path suites` rather
than false green. Its label-dispatched run lives on another ref and does not
satisfy PR-head evidence. This plan does not weaken that evaluator or change
merge enforcement. The mayor owns how city-side review consumes the signal.

Real-run acceptance includes fork and docs-only skips with an explanatory
gate summary, plus a same-repo code PR with a successful summary and all 15
smoke jobs successful. Existing baseline failures are not labelled passes.

### Visibility and contributor documentation

Remove the false "Mac verified at PR head" statement. Correct the contributor
guide, harness header and test name that imply every code PR runs smoke.
Dispatch run names identify numeric PR number, tested hex SHA, suite and a
fixed `base`/`fork` word. They must not include an untrusted branch or
repository name. Guard these limits and record a real smoke dispatch's title
and tested revision; a secret-bearing fork run is not a validation shortcut.

Write the complete event matrix in `CONTRIBUTING.md` or `TESTING.md`, using
the landed source. These are its essential distinctions at the design pin:

| Route | What executes/tests | Limit to explain |
| --- | --- | --- |
| Same-repo, non-draft code PR | Smoke on the PR merge ref | Advisory; not automatically the final landed tree |
| Same-repo docs-only PR | Gate, no Mac tier | A skipped result proves no Mac test pass |
| Draft PR | No Mac tier, even with `needs-mac` | Ready-for-review starts a new run |
| Fork PR | No automatic Mac tier | Author trust does not change that PR-time skip |
| `needs-mac` label dispatch | Trusted author only; explicit raw head; deeper suite | Run is attached to the chosen ref, not PR-head evidence; later pushes are not redispatched |
| Head update | New evidence required | Old-head success cannot carry over |
| Merge group before B | No Mac tier | PR-time evidence may exist; no automatic group proof |
| Merge group after funded B | Credential-free smoke on group SHA | Advisory detection; association must be measured |
| Nightly | Main at start, deeper suites | Historical red baseline and ownership limits remain |
| Manual dispatch/reusable release call | Explicit repository/SHA or chosen ref | Record exact tested revision; existing credential restrictions remain |

The later documentation must preserve the trusted/untrusted fork,
code/docs/draft, event, selected-job, raw-head/merge-ref/landed-SHA, signal,
proof and enforcement dimensions. A top-level green run is insufficient.

### B: spend-gated advisory smoke

The selected design runs smoke, never full or review-formulas, on
`merge_group`. It reads no label or dispatch input and performs no head-repo
lookup. Permissions remain `contents: read`; the selected smoke graph remains
credential-free. Queue-ref concurrency stays intact. The first cut includes
docs-only groups because the existing diff filter is PR-only.

Runner-policy, gate and summary receive 5, 10 and 5 minute bounds. Every
selected path must stay below the queue's 60 minute timeout, including the
shard timeout expression evaluated without dispatch inputs. Tests catch an
accidentally selected full tier and an unbounded path.

The architect estimates an additional **1,200–2,350 macOS job-minutes/day**,
or **49–97%** over the measured approximately 2,400/day. Price, concurrency
limit and quota are unknown. No dollar estimate or operator approval is
inferred. `ga-ismqdw.3` must explicitly authorize this all-groups option before
work or automatic runner spend starts. Approval of a fork-only variant needs
an updated design; closing the decision alone is not permission.

A green baseline is preferred. An explicitly authorized early diagnostic
soak may instead measure association and timeout for a seven-day time box on
a red baseline, without claiming the healthy-baseline success criterion.

Before B publishes, it must name a durable post-merge proof record and owner.
PM packages that record after funding and exact publication details exist;
the build claim is not held for the observation period. Required evidence is:

- At least seven days **and** 100 landed commits; at least 99% run/landed SHA
  association; expected queue branch form; summary and all 15 smoke job
  check-runs on each accounted landed commit; at least one fork entry.
- Wall-time p95 below 30 minutes and maximum below 45; queue-to-merge compared
  with the architect's 9.0 minute Bazel p90 baseline. B remains non-required.
- Dequeued/unlanded groups accounted separately, including whether their
  orphaned runs finish; no red attributed to a commit they did not land on.
- Peak Mac concurrency and Blacksmith queue waits, with waits above five
  minutes reported to the operator. The measured reference was 22–63 seconds.
- For normal green-baseline qualification, at least 95% successful landed
  groups and every failure classified product/infrastructure. A separately
  authorized red-baseline diagnostic soak cannot satisfy that later proof.

Reports retain the exact window, run/job IDs, SHAs and raw read-only evidence.
Association alone is not proof of test execution or a pass.

## Authority, existing work and deferred scope

| Decision/record | Disposition |
| --- | --- |
| U1 spend, `ga-ismqdw.3` | Existing operator decision blocks B; no approval inferred |
| U2 merge enforcement, same decision record | No ruleset or required-check change in A/B |
| U3 credential/first dispatcher run, `ga-pg4tv2v` | Existing hold remains, including the separately reported manual-path concern |
| U4 Mac price/concurrency/quota | Mayor carries the unknowns to operator/provider; no fabricated cost |
| Mac baseline, `ga-4r15w4j8` / `ga-5jolqfmz` / `ga-8vx1hr3g` / `ga-7is17mto` | Existing fixes stay separate; no duplicate repair |
| Neutral publisher deploy `ga-gtctds` | Recommend retirement to its mayor owner now A3 is packaged; PM does not close it or clear its separate gate holds |
| Red-streak monitor `ga-clmemp.4`, `.5`, `ga-5kf2of` | Mayor decides land/retire and observation ownership; do not rebuild it here |
| Fork-head full-tier verdict `ga-vigc2z` | Deferred; owner can correct its obsolete publisher premise |
| Concurrency record `ga-52dqr8` | Owner assesses its source-fixed condition; no PM closure |
| City evidence classification/soft gate | Mayor owns the stale comments and consumption decision; A3 does not automatically change review-pack policy |

The held automatic trusted-fork dispatcher `ga-z3il2l9` is deeper, credential
adjacent and covers only trusted authors. It is neither replaced nor rolled
out by A/B. No allowlist, privilege, hold or existing reviewed commit changes.

**C is design-only.** A new merge-group-only required context needs an explicit
operator merge-blocking ruling, seven green nightlies and twenty green group
smoke runs, and B's qualifying soak. Before any ruleset flip, prove failed and
missing/hung queue behavior, clarify skipped-context eligibility, accept the
estimated 12–18 minute added queue latency, and define/exercise break-glass
authority. No C bead exists or enforcement change is authorized here.

**D is design-only fallback.** Push-to-main smoke is considered if B is
rejected or bypass merges grow. It would need per-commit non-cancelling
concurrency and its own authorization; it is not a prevention mechanism.
No D bead exists.

## Verification and delivery boundary

Children follow Bazel, existing harnesses, `make check`, hook verification,
BUILD synchronization when required, staged pre-commit and normal pre-push.
No diff-owned skip or empty filter is reported as a pass. Every new scope
retains exact base/head and named evidence. Complexity is zero growth against
the pinned gate base: use the green-base shortcut or measured base/merge
comparison and `complexity-diff`; never refresh the feature baseline.

This PM change is this plan only. It implements no workflow or test and
executes no Mac run, dispatcher, ruleset edit or privileged action. Publication
and target-visibility receipts are recorded in the root and child beads after
verification. PM closes only its packaging task; unfinished operator decisions,
implementation and future soak remain separate work.
