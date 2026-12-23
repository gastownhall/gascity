# Plan: refresh PR #6931 and retain recorded external claims

Root/gate record: `ga-ktgzv0` · Priority: P2 · Goal class: bug

Existing implementation PR: [#6931](https://github.com/gastownhall/gascity/pull/6931)

## Decision and evidence

The mayor's December 23 instruction authorizes the smallest same-PR rework
if the original admission and orphan-release failure still exists on main.
The architect rules **YES on both paths**, based on source at
`72ea1ccb9349d1be71a5c1b73c8f8bc6f5f5ecf1`. No new tests were run for that
assessment. The fetched planning/test baseline is
`ae8e359b942fc48e74668854473383e8733835e1`; its intervening changes are tests,
a generated test BUILD entry and a gate record, not the cited production
paths. Source findings are not an executed regression result.

Admission currently charges no slot for recorded outside work. The per-tick
release pass can reopen an empty or unknown bare assignee even when its
worktree remains live. Reopening also removes the `in_progress` condition
that an admission fix would count. Existing foreign-identity, routed-away
and current-bead-holder protections do not cover this complete scenario.
The ruling finds none of the PR's production delta landed; keep it while
porting to current code rather than resurrecting removed helper names.

## Detection limit and product value

The work only detects a worker whose bead records the **outside directory**
in `gc.work_dir` or `work_dir`. Automatic gc stamps record gc's own directory;
they do not discover a directory created with `EnterWorktree`.

The original cairn collision beads now record gc directories; their
incident-time metadata is unknown. This city already disallows
`EnterWorktree`, with one launch-definition exception reported by the
architect. This rework closes an upstream gap and buys this deployment
limited protection. It cannot establish that the original collision is
fixed. The mayor received this section 4 limitation with the concrete work
package before its sling (receipt `gcg-40623105`).

The mayor explicitly confirmed GO at **P2** in `gcg-40629249`, superseding
the initial P1. Any weekly-budget refusal remains with normal deacon
dispatch; no override is requested. The existing-PR text must state the
value limit in plain words. Proposed wording for the builder/reviewer to
carry to the mayor's publication:

> This protects an in-progress outside-worktree claim only when the bead
> records that outside directory and the worktree is live. It does not
> discover outside workers whose directory is missing or still points at
> a gc directory, and it does not establish that the original cairn
> collision is fixed.

Builder supplies proposed wording in its handoff; the mayor edits the
existing PR with the independently reviewed source. No direct PR edit is
authorized for builder.

If the mayor chooses to close #6931 instead, `ga-k1xyk0` and the standing
`ga-vvz4fk` rule need a disposition too. PM proceeds under the already
authorized YES path and the architect's recommendation.

## One test-first work package

| Bead | User story | Initial route | Scope |
| --- | --- | --- | --- |
| `ga-60tciqp2` | As a pool operator, retain recorded external work through admission and orphan cleanup | `needs-tests` → validator | Same-PR refresh, admission in both lanes, ruled retain-only sweep protection, regression controls and exact-head review. |

The child contains `Build:`, measurable acceptance and the complete
architecture ruling, including its residuals. Validator authors real RED
and hands **the same bead** to builder as `ready-to-build`. No separate
implementation successor or artificial test-before-build edge is created.

## Source, ancestry and publication

The existing first-party source is `quad341/gascity`, branch
`deploy/ga-qw96c9-gate`, at full lease
`92e0eb5bc03e3a7586564524fe684b1ce26916f9`. Verify the live PR head before
editing; unexpected movement stops the rework for coordination.

Validator's behavioral RED baseline is current main. Builder resumes the
recorded PR source, **merges current main rather than rebasing the PR
lineage**, incorporates the test changes and records the exact new
head/tree/parents. The original lease stays an ancestor. Its copied
`gc.deploy_commit`/branch fields are a documented builder source-fork hint,
not authority to gate the old head. Work happens on the builder's own
source branch and sanctioned worktree, preserving the original PR branch.

The child carries the established landing route:

```
gc.deploy_ref=existing-pr-6931:mayor-pushes-reviewed-head-then-reactivates-ga-ktgzv0
```

`deploy-ref.sh fork-ref` verified that exact ref. It distinguishes an
existing-PR landing from the PR's `main` target and the source pin.
Normal review may produce one deduplicated `needs-fork-land` landing
receipt for the mayor. That receipt is not another gate or PR and must
not be slung to the upstream deployer. Do not invoke or enable automatic
fork landing. Carry the ref through review so its normal mint cannot open
an unrelated PR.

After independent delta review on the exact new source, the mayor
coordinates same-PR full-lease publication, final-head confirmation and
reactivation/retarget of **the original gate `ga-ktgzv0`**. No prior PASS,
old release-gates document or old-head CI transfers to the new source.
The old `92e0eb5bc03e` remains **NOT FINAL / DO NOT GATE** throughout PM
planning. PM changes none of that record's deployment fields or existing
outcomes/dependency edges.

## Acceptance

1. Both legacy and v2 admission: cap 1 plus a live recorded outside
   `in_progress` claim yields zero desired new sessions; idle yields one.
   Cover an unrecognized assignee and an empty assignee. Observe actual
   behavioral pre-fix RED and named post-fix Bazel PASS.
2. Both lanes' release-then-rebuild sequence preserves the live external
   bead's status and identical assignee, including empty, then still
   admits no new session. Removing the sweep guard fails this assertion;
   removing admission protection fails the admission assertion.
3. Use the architect's precise retain predicate: status is `in_progress`,
   its recorded directory is live, no non-closed gc session records that
   directory, and identity provenance is not local. A lookup error keeps.
   Read closed records only after the directory test; log a distinct keep
   reason. Preserve the separate confirmed-orphan release contract.
4. Controls retain legitimate cleanup: idle directory releases and permits
   demand; closed session records by bead ID and session name release;
   dead local pool identity releases despite a live directory; an unknown
   foreign identity stays protected; empty assignee naming a gc session
   directory releases; a bare identity with no directory releases.
   Preserve reassigned-snapshot and routed-away behavior. No stopping,
   interrupting or tearing down a real session to create headroom.
5. Enumeration failure is unknown, not idle, for the sweep: retain
   unowned claims naming that rig for the pass and report the degraded
   evidence. Lookup errors retain/log. Preserve the admission failure
   policy where the ruling leaves it unchanged.
6. One liveness scan per build/gather, none when no assigned
   `in_progress` candidate records a directory. Legacy carries the same
   gather through `DesiredStateResult`; v2 gathers I/O outside its planner
   and carries it through `World`/`allocInputs` and its release summary.
7. Retain the full detection boundary in descriptions and review. Do not
   claim to find unrecorded paths, fix the cairn collision, disambiguate
   local identities, protect starts after the gather, or solve the known
   ownership/awake-count residuals. Inaccessible liveness and purged
   session provenance remain documented limitations.
8. Require named Bazel execution and actual PASS logs, the matching
   reconciler acceptance/integration lanes, `make check`, normal hooks and
   `make bazel-sync` when files/imports change. Preserve coverage,
   platform and timeout rules. Update owning invariant guidance where
   required. Compile/setup failures are not behavioral RED.
9. Complexity is **zero growth against the pinned target/gate base**.
   Never edit `engdocs/complexity-baseline.json`. A green base requires a
   green merge check. For a red base compare base/merge rows and real
   complexity-diff output: no new/regressed row or deleted function that
   still exists elsewhere.

## Dependency and tracking contract

The new child has only `discovered-from:ga-ktgzv0` provenance and no
blocking prerequisite. No execution dependency was added, so the package
introduces no execution cycle. A full historical connected-graph read
returned 2,769 records; the focused dependency read is the relevant scope.

Do not make the rework wait on `ga-k1xyk0`, `ga-v43r3u`, `ga-4jx7mp` or
`ga-ymfa3l`: they wait on the base this PR supplies. Do not rewrite their
outcomes, old blocked provenance or existing edges. Ownership skip and
awake-count consistency remain the `ga-k1xyk0`/`ga-vvz4fk` follow-up; the
required narrow no-candidate scan guard does not recommission the broader
follow-up work. Reassess those scopes only against actual landing.

Unlike a disposable planning root, `ga-ktgzv0` is the existing gate and a
prerequisite of older work, so it stays **open**. After committing/publishing
this exact plan and verifying handoff, PM marks it `parent-record`, removes
`needs-pm`, releases its claim and clears its route/claim stamps in the same
update. It intentionally stays open because `ga-60tciqp2` carries the
rework and the original record must later carry the new gate. The mayor
removes `parent-record` and reactivates it only after the new independently
reviewed head is ready. Builder/reviewer notify PM and mayor with
`--notify`; no live PM claim is retained to watch the chain.

Planning publication and source-based acceptance are not implementation,
executed regression, review clearance or shipment evidence.
