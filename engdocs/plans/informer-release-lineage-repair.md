# Kubernetes pod informer release-lineage repair

Source coordination bead: `ga-aikudfzj`. Original build: `ga-32wgpy6x`.
Review: `ga-0yuxp3g5`. This is a bounded repair of release metadata for the
existing informer scope, with mayor authorization required at the round cap.

## Problem and user outcome

The deploy gate refused the reviewed source because one informer documentation
commit does not cite its bead. The informer code has no identified defect in
this refusal. The outcome is a correctly cited, review-verifiable source that
can enter a fresh normal deploy gate with all existing requirements preserved.

## Evidence and pins

- Reviewed source: `dd3bd8187d21295aa597f5c67eceb6b2704af106`.
- Reviewed final tree: `47b1f31ac326a1fd3a083938a37474be7dfdf5aa`.
- Original implementation head: `994d9f0a04011d66dc4a5930ff32fa4b636c8fa4`.
- Documentation correction: `ace0c9e3e0d170ccffe1fad23b7bc07e8a80281f`,
  parent `994d9f0a04011d66dc4a5930ff32fa4b636c8fa4`.
- Complete offending message:
  `docs(k8s): say where a failed confirming list becomes ErrRuntimeUnavailable`.
  It changes only `internal/runtime/k8s/AGENTS.md`, +2/-1, and cites no bead.
- The final reviewed source adds reviewer tests after that correction, in
  `cmd/gc/k8s_informer_test.go` and `internal/runtime/k8s/informer_test.go`.
  Its `Reviewer-Added-Tests: ga-0yuxp3g5` provenance must survive.
- Mandatory ancestry guard exited 21, accepting IDs `ga-aikudfzj` and
  `ga-32wgpy6x`. Appending a later correctly cited commit does not fix an
  earlier uncited ancestor. Accepting more IDs cannot match a message with none.
- Failed-gate audit: local commit
  `4e07476d73868f88224a1c85b662acc009f48637` and retained directory
  `/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-aikudfzj-20261206.o9fzyimy/`.
  Preserve both; do not mix the audit commit into the product lineage.
- The failed gate independently passed the reviewer-added-tests check and a
  clean synthetic merge build plus nogo on base
  `d09e65d22d846e05c072bef38846c8f8eb686807`. The suite and remaining fast lane
  were not run. It cut no deploy branch and published no PR or clearance.
- Read-only round-cap status: cap 2, original build bead build=2, review=2,
  gate=1, grants=0. Source deploy bead build=0, review=0, gate=1, grants=0.
  Latest verdict: gate FAIL at the reviewed source. These counts are retained.

## Bounded repair contract

One scope, the existing coordination bead; no duplicate implementation or test
package. This is suitable for `ready-to-build` only after mayor resolves the
round cap. It needs no new test-first or architecture step.

1. Preserve the original source refs and review/gate records. Prepare a new,
   dedicated unpublished repair branch from the exact reviewed lineage in the
   assigned builder worktree. Do not force-push the shared original builder or
   reviewer ref, and do not modify the reviewed source in place.
2. Correct the uncited documentation commit's message to cite
   `ga-32wgpy6x`, preserving its patch, author and attribution. Preserve and
   reapply the existing reviewer-added test commit and its provenance.
   Record the old-to-new documentation and final-head SHA mapping.
3. The repaired final source tree must equal the exact tree of `dd3bd8187d21`:
   empty full-tree diff and identical tree object, not merely equal patch IDs.
   No production, test, documentation-body, dependency, CI, generated, census
   or baseline change is part of this repair. A conflict or changed content
   stops this bounded repair and returns concrete evidence to PM/mayor.
4. Independently verify every non-main commit in the repaired release lineage
   has the required accepted citation, and the mandatory deployed ancestry
   scope helper now returns 0 against current main. Preserve the original
   exit-21 result as history. Do not relax or bypass the guard.
5. Obtain an exact-head review-verifiable receipt for the replacement source.
   Preserve the original review's acceptance and native-lane evidence as
   history, prove the tree equality and reviewer-test equivalence independently,
   and bind the new pre-test and final head to the unchanged two test files.
   An old approval on an old SHA alone does not approve a replacement head.
   Use normal review machinery and mayor's bounded round authority; do not
   fabricate a reviewer-test pin, reset counters or assume PR-refresh carryover.
6. The reviewer/deployer owns repinning the existing deploy record through the
   normal verified handoff. PM does not pre-edit `gc.deploy_commit`, claim a
   new review PASS or publish a deploy clearance. Retain the old source and
   failed-gate mapping in the record. A helper may reuse the open deploy bead;
   avoid a parallel duplicate deploy for the same source.
7. Run the normal fresh gate on the replacement reviewed source and its merge
   with current main. Build, mandatory policy checks, complete suite, by-name
   owned-test evidence, zero complexity growth against that gate's pinned base,
   review/test provenance, clean final branch and all release criteria still
   apply. Do not edit `engdocs/complexity-baseline.json`. The earlier C6 pass is
   historical evidence, not completion of a new gate.

## Existing product and PR requirements

The scope remains the pod informer and controller lifetime. Preserve the eight
read-site table: five cache-served positive reads with direct negative
confirmation (`ObserveLivenessWithError`, `ProcessAlive`, `getPodIdentityMeta`,
`findRunningPodObject` through `sessionPods`, `findPod`); three always-direct
operations (`Start`, `Stop`, `ListRunning`). A failed confirming list is an
error, not absence. No deviation from architecture resolution (a) is introduced.

The PR says `Refs #9522`, never `Closes #9522`; names baseline `ga-5oxa062j`
and design `ga-4t78imm4`; retains independently recounted AC3–5 native-lane
evidence; and states that `EnablePodInformer` is the only new exported
identifier, with no new SDK surface triggering the Primitive Test. Preserve
controller-only opt-in, existing RBAC, direct CLI construction, release lifetime
and existing acceptance criteria. No native-lane reproduction or product change
is requested by the citation failure.

## Authorization and dependency

Before any builder/reviewer lane starts, mayor must authorize exactly the
necessary additional round(s), including original build-bead accounting keys,
or designate a supported metadata-only path with exact-head review proof.
PM will present the above bounded contract and observed cap counts once.
Same-store decision `ga-1rfpyx72` blocks `ga-aikudfzj` until that disposition exists;
no dependency on the closed original build with outcome `blocked` is added.

After authorization, route the same repair scope with the target intake label,
remove `needs-pm`, normal sling with `--nudge`, and release PM's claim. Verify
route and target claimability separately. A handoff does not claim the citation
has been repaired, the replacement reviewed, the gate passed or anything shipped.
