# Publish the reviewed exec-order outcome fix with auditable ancestry

Work `ga-6kpc7w3r`, P2. Keep this existing unit through the regular builder,
fresh review and a fresh deploy gate. The PM creates no duplicate feature
or test-authoring scope and changes no implementation.

## Problem and evidence

The original operator-approved work `ga-nzrnsc` makes an exec order's tracking
close reason reflect success, nonzero exit, timeout or start failure while
preserving which tracking beads close and when. Review correction
`ga-01xzdf8` also sanitizes NUL and invalid UTF-8 and preserves one close
helper. Review `ga-42aqputl` passed source
`9ccaa851c79a913fdfcb1f4061a23228db38ad72`.

The deploy gate correctly refused publication before the full suite:
`assert_deploy_ancestry_scope_stack_aware` returned 21 because the first of
three unmerged commits has no accepted bead citation:

| Commit | Role in the reviewed source |
| --- | --- |
| `2f63ce8b41fa61ed099eeac5a09f6978357f2adb` | Initial implementation, no bead citation in its message. |
| `9b413ab949dc3c6a3378ccfa4ed1c45d20d9c9bb` | Review correction's RED plus structural lint repair, citing `ga-01xzdf8`. |
| `9ccaa851c79a913fdfcb1f4061a23228db38ad72` | Reviewed GREEN, citing `ga-01xzdf8`. |

PM read the gate record, raw refusal, source/build/review records and commit
messages. The net feature diff is only `cmd/gc/order_dispatch.go` and
`cmd/gc/order_dispatch_test.go`: 122 insertions and 12 deletions against the
then-current main. This is one feature with an unauditable commit message;
the guard's generic unrelated-theme suggestion is not an observed second
feature. Adding more accepted ids cannot cite a message containing none.

The failed gate's base was `cef6ca2d74710a1017b5210ef664b8f859ac20c5`,
with clean merge `b5a7d6861a4b7055c3da4b7fb4004fb26923edfa`. Criterion 6
built/vetted 1,526 Bazel targets. Criteria 2 and 3 were not run; no suite,
publication clearance, PR or shipping result follows from that build.
Retained evidence lives under
`/var/tmp/gc-heavy-gate/runs/ga-6kpc7w3r.context/`.

PM's fresh main for this package is
`bd660ad200d2cad3682e92e2e5c22c61cc62ea0d`. A read-only merge of that main
with the reviewed source succeeds and yields reference tree
`60008663f41a57d69326b651247a4ac84aa60823`. The builder must pin its own
actual fresh base rather than treat this snapshot as a moving guarantee.

## Build: publication lineage repair

Produce a new, independently reviewable publication of the
same reviewed patch on fresh main. Preserve the original branch, commits,
authorship and review history as immutable references. Use a new builder
branch owned by this bead; do not rewrite or force-push the existing
`builder/ga-nzrnsc` branch or alter another worktree.

The builder owns the Git mechanics. Reapply the reviewed net change with
honest citations and original-author attribution rather than carrying the
uncited ancestor into the new publication range. This authorizes no feature
redesign, test authoring, acceptance relaxation or commit-message fiction.

## Acceptance

1. Record the exact fresh-main base, new branch/head and original source
   SHAs. Every new non-merge commit cites this real work bead or an actual
   confirmed member of its lineage. Preserve the old refs and attribute the
   original authors from Git metadata. Do not manufacture a stack, add a
   meaningless accepted id, alter the guard, change its base to hide work,
   or use force/bypass flags.
2. Prove content equivalence to a clean merge of the reviewed source into
   that same fresh base. Record the independently computed reference tree
   and the new head's tree and show equality. Only the two order-dispatch
   files carry the feature delta. A conflict or any semantic/support change
   beyond that reviewed delta stops at PM with a concrete proposal; it is
   not folded into this publication repair.
3. Preserve original behavior and coverage: success keeps its success
   reason; failed exec, timeout and start failure get a failure reason;
   sanitization retains valid spawnable text; the same beads close at the
   same time. Keep the existing success control and the three owned tests:
   `TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason`,
   `TestCloseOrderTrackingBeadErrorsWhenVerificationStillOpen`, and
   `TestCloseOrderTrackingBeadRetriesTransientCloseConflict`. No assertion,
   subtest or guard is removed to make publication easier.
4. Record literal named Bazel PASS evidence on the new head/validated merge,
   including the nonzero, start-error, timeout and NUL/half-rune cases, plus
   the success control. Complete normal builder and reviewer gates on the
   exact new source. Original RED/GREEN and mutation records remain
   historical evidence; do not claim a fresh RED or fresh mutation kill
   without an actual run. No new test file is required for a lineage repair.
5. Run the unchanged ancestry checks on the new publication range and
   record the actual result with the real accepted lineage ids, including
   `ga-6kpc7w3r`, `ga-01xzdf8` and `ga-nzrnsc` where applicable. A refusal
   stops publication. The deployer still repeats its own fresh stack-aware,
   reviewed-head, denylist and push-target checks before cutting/publishing
   a deploy branch.
6. Submit the new exact head to a fresh review through the normal pipeline.
   The old review PASS and old criterion-6 build do not clear this new head.
   A fresh deploy gate must run the previously unrun acceptance/full-suite
   and policy/drift/CI-closure checks, with its own actual evidence. No
   existing gate FAIL, reviewed SHA or clearance is rewritten to PASS.

Complexity stays at zero growth against the gate's exact pinned base. If
the base check is green, the canonical-merge check must pass. Otherwise
record base/merge rows with none worse and inspect
`COMPLEXITY_BASE_REF=<base> make complexity-diff` for no new/regressed or
deleted still-live function. An unmeasured run proves nothing; the feature
never changes `engdocs/complexity-baseline.json`.

## Handoff and limits

Re-route the SAME open `ga-6kpc7w3r` to `ready-to-build` and the regular
builder, using normal admission and a nudge; read the route back and release
the PM claim. Record target-own claimability separately. A refused admission
is recorded and honored, with no retry, copied grant, new bead, reset round
counter or manual PM implementation. The existing lineage/round metadata is
preserved. The source's old deploy/gate fields identify failed historical
evidence; the next review/deploy must identify the new exact source.

The builder then hands off the new head through ordinary review and deploy.
The source remains work rather than a closed container or held PM tracking
record. Closing a build is not actual landing. No production merge or
deployment is performed by PM.

The reviewer already disclosed persistence/redaction limits and nonblocking
follow-ups `ga-0bgy6tcq` and `ga-57ygaut2`. Retain those disclosures. Formula
orders, extra pre-run/label-failure tests, scheduling/retry changes, wire or
configuration changes and fixes to the publication guard are outside this
repair. A needed wider scope returns to PM before implementation.
