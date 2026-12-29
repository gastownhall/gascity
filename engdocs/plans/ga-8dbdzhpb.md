# Plan: correct ready-reader claim scope before source lands

- Root: `ga-8dbdzhpb`
- Goal class: bug
- Reproduction baseline: `67a0c21ba0ca19de2e1cfdff4febe2906351aa60`
- Delivery: existing source rework `ga-cwi0pzu4`

Correct the unconditional ready-reader change in its existing source rework
before publication. A city-wide ready answer must be claimed through the
store that owns the selected row, without changing configured eligibility
or inverting priority. Preserve the readiness veto that motivated the
reader change.

## Evidence

The report originated in `ga-i2sgd8`, whose published candidate is
`builder/ga-i2sgd8@9c834297cdab6289a6cf18f56d6b3e7e6e00114f`.
The initially reported `58ed048f7b5` has the same tree. The candidate makes
`internal/config/workquery.go:readyReaderCommand` return `gc ready`
unconditionally, including when no coordination class is relocated.

On that topology, `singleStoreHookWorkQuery` returns an empty string and
the hook retains its per-store fan-out. The new ready tiers read the whole
city inside that fan-out, while crash recovery still reads each store.
[PR #8407](https://github.com/gastownhall/gascity/pull/8407), merged as
`84b7d0481af149430132556abb6c6ac14a805d46`, established the per-store hook
contract. The candidate adapts its string/shape pin without exercising
the actual selection and mutation effects.

Reviewer callback `gcg-55211009` reports an end-to-end reproduction with
real `gc`, pinned `bd v1.5.0-rc.2`, a city store and one rig store, generated
queries and real `gc hook --claim` calls:

| Agent and work | Baseline | Candidate |
| --- | --- | --- |
| City-scoped agent; rig P0 and city P2 routed to it | Claims rig P0 | Claims city P2; rig row skipped as not found |
| Rig agent; city P0 and rig P2 | Claims city P0 | Claims rig P2 |
| City agent with default scope; an open rig row assigned to it and routed city P2 | Claims city P2 | Repeated `claims_errored`; claims neither |

The reviewer recorded `gc` argv, resulting row states in both stores and
hook skip output. Each `bd` claim call's working directory was **not**
recorded. The behavioral results are observed; the precise workspace
mechanism also rests on source inspection.

The scratch reproduction passed on the baseline (invocation
`3ba83f3e-f07f-456a-9672-8fb1bff61163`) and failed on the candidate
(`a29ff236-6954-4d6e-a9d6-2b86e7ad9fff`). Its source is in a comment on
`ga-cwi0pzu4`. The reviewer also recorded twelve identical city-wide ready
reads per hook for the rig-agent case and six for the city-scoped case.
The existing 320-target suite passed, showing that its current coverage
does not establish these behaviors. These are reviewer results; PM ran no
implementation tests.

## Delivery and retired records

`ga-cwi0pzu4` has a `request-changes` verdict and is routed back to the
builder with rework workflow `ga-58k77c7j`. The correction belongs in that
existing source delivery, before the unconditional reader lands. The
candidate must not be published as a reviewed fix in its current form.

| Record | Disposition |
| --- | --- |
| `ga-cwi0pzu4` | Active existing source rework; owns the correction and fresh review |
| `ga-48m87osl` | Closed as superseded/moot, not shipped; its acceptance remains available to the source owner |
| `ga-6d6bqaqh` | Canceled as an obsolete post-landing prerequisite; no landing was established |

The obsolete child-to-tracker blocking edge became nonblocking
`discovered-from` provenance while PM held the child. Both records then
closed without force. There is no separate post-landing fix, new
implementation successor, rollup or extra public PR. Existing source
review, build, gate and publication records continue to own delivery.

```text
ga-8dbdzhpb --delivery reference--> ga-cwi0pzu4
                                    |
                                    v
                         existing builder/review/gate flow

ga-48m87osl --provenance--> ga-6d6bqaqh
   CLOSED, moot              CLOSED, canceled
```

## Required correction and coverage

1. Pin the generated query plus selection/claim path with a city store and
   a distinct rig store, no relocated coordination class. Cover all three
   reproduced cases above, both priority directions, and the existing
   assigned/crash-recovery tier precedence and equal-priority ordering.
   Preserve configured store eligibility: the default-scope case must not
   acquire new cross-store eligibility merely to conceal starvation.
2. Claim the highest-priority eligible same-tier row in its owning store.
   A speculative foreign-store mutation followed by error/drop/reselection
   is not an ownership mechanism. Record reader and mutation contexts in
   lasting regression coverage, including the claim workspace where the
   review reproduction lacked that trace.
3. Give ready reads an explicit coverage contract: distinct single-leg
   reads, or a city-wide read with correct owning-store claims. Avoid
   repeating the same city-wide read for every hook leg. Assert call
   traces per selection/revalidation phase, distinguishing legitimate
   preclaim revalidation; add no sleeps or host timing threshold.
4. Preserve the unconditional `gc ready` veto for a dependent whose closed
   blocker has `gc.work_outcome=blocked`. Returning to bare `bd ready`
   would restore the original readiness bug. Keep the existing veto
   regression and its ordinary-close control meaningful.
5. Preserve verbatim custom `work_query` behavior, serving/suspended-store
   selection, assigned and crash-recovery coverage, relocated graph/wisp
   coverage, dispatch holds, lost claim races and loud read failures.
   Simply collapsing the whole mixed query to its primary leg can remove
   assigned-work coverage.
6. Use existing query/claim infrastructure and the smallest correction.
   Add no role-specific behavior, configuration knob or public/SDK
   surface. Return to PM/architect if a new boundary is required; keep
   readiness/domain logic in its owning packages.
7. Convert the reproduced cases into durable Bazel-owned behavioral
   regressions. Show runnable named RED against the affected source and
   GREEN against the corrected exact SHA, with meaningful controls.
   Undefined symbols, string spelling alone or a deliberately inaccurate
   stub are not behavioral RED. The source owner follows `TESTING.md`,
   owning `AGENTS.md`, BUILD synchronization, normal hooks and the reached
   repository/integration/acceptance/split-strict checks.

The corrected head needs its normal independent review and publication
gates. Earlier review or test results do not approve a new tree. No source
outcome, review counter, budget, hold or main-landing proof is rewritten by
this plan.

## Planning artifact

The planning artifact is a retained docs branch, not a public plan PR.
The root remains open until the required checks, normal commit and exact
tracked/clean-path verification are real. Its closure records completed
planning and routing through the existing source rework, not a shipped
bug fix.

The first temporary checkout lacked the host's existing remote-build
configuration; its generator and test requests timed out in local-heavy
admission before running. The plan was moved to the already configured,
owned PM checkout for the documented remote-execution lane. No admission
mode, holder, budget, certificate or configuration file is changed. Final
check, commit and remote-reference receipts belong in the root notes.
