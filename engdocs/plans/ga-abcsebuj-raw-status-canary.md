# Raw status canary: review disposition

F7's live status-lifetime canary skips whenever Bazel sets `TEST_SRCDIR`.
That is a diff-owned SKIP, so review round 1 correctly requested changes even
though the other 27 owned tests and the full suite passed. PM selects option
(a) from decision bead `ga-abcsebuj`: move this live-only scope out of F7's
current diff and retain it as a separate work package.

## Evidence and authority

- Build: `ga-8yic28h4`, reviewed head
  `f8623001d111c7995f9bef7b6c9d80341b881933`, base
  `576a36ba703e3e24f6a8857f62d18b06765e4558`.
- Review: `ga-00jvz1sl`, round 1, one blocker at
  `internal/runtime/herdr/raw_attribution_test.go:1335-1336`.
- Validator source: `d968c38873c40420934bb8eee42fd6590bfc0c21`.
- Accepted architecture: F7 NOTE7, including its pinned herdr 0.9.5 source
  proof, version-movement obligations and separate live authorization.

The review reports 27 named owned PASS results, 316/316 passing targets and
five independently killed mutants. These are the reviewer's recorded
results; PM has read the source and records and has run no F7 tests or live
canary. The skipped case earns no execution evidence.

## Existing F7 correction

The builder resumes the same review/build lineage after this decision closes:

1. Remove `TestRawStatusLifetimeCanary` and only imports/helpers used solely
   by it. Keep the remaining 27 owned test bodies, their assertions, the
   timeout seam and all production behavior unchanged. Inspect actual uses;
   do not delete shared fixtures or `rawTestWait` by assumption.
2. Remove the internal design note's statements advertising this unavailable
   in-diff live test or its Bazel skip. Preserve the vetted version/commit,
   source anchors, no-replay/no-ID-reissue facts, first-root caveat and rule
   requiring source reread plus authorized live validation before version
   movement. Refer the separately packaged canary to `ga-cahsdknn`.
3. Run the remaining named cases and owning target with Bazel; verify literal
   PASS and no new owned SKIP. Keep ordinary full checks, BUILD sync, review
   round accounting, mutation obligations and applicable platform gates.
   Do not change skip allowlists or bypass evidence policy.
4. Demonstrate zero complexity growth against the exact pinned base under
   the city rule. Never edit `engdocs/complexity-baseline.json`. When the
   base is red, compare its rows with the canonical merge and inspect the
   pinned-base diff output; an analyzer's exit status alone proves nothing.

PM expressly releases this validator-authored canary for that bounded removal.
This decision changes its packaging; it grants no PASS, waiver or shipment.
Round 2 must verify the resulting diff and its actual test population.

## Separate live work package

`ga-cahsdknn` owns the canary and starts with the architect because the
previous `make test-herdr-live` recipe is Go-native and does not establish a
permitted agent runner on this Bazel host. The architect specifies the lane,
suite membership, file/target boundary and execution owner, then returns the
same scope through validator and builder if code is needed.

Its measurable contract preserves both NOTE7 checks:

| Check | Required observation |
| --- | --- |
| C-a: subscription fence | Generate working before subscription acceptance, then idle after its ack on the same pane and subscription entry; the first delivered status must be idle. Missing delivery, timeout and SKIP cannot pass. |
| C-b: public pane identity | Close the highest public pane ID, create its successor and verify the new ID differs from every ID observed in that server lifetime. |

Record actual code and herdr version/commit, runner, command, time, named
results, private state/socket provenance, cleanup and teardown. These finite
observations supplement the independent source proof; they do not prove
arbitrary future uniqueness or every possible event schedule. Any missing
capability or execution authority remains UNPROVEN.

Architecture may proceed now. Any later extraction/implementation uses F7's
final actual-main source, with an independent landing witness. No reverse
dependency from F7's implementation, review or merge is added to the canary.
Source proof remains the accepted basis at herdr 0.9.5 commit
`2ecf19a92fc3a7fff75b6ce3655ef04f4625ec01`.

## Existing deployment and lab obligations

P10 still requires actual F7 merge, deployment and authorized lab Phase C,
including sidecar/list tab-ID correspondence and frame-proof observations.
The canary remains an outstanding D7/Phase C and pre-cutover obligation,
including at the pinned version; splitting its source does not satisfy it.
Raw terminal frames remain unattributed, and no end-to-end recovery latency
is promised. Changing the validated version still requires the source reread
and actual live-canary evidence; cutover on another version retains that gate.

Use existing lab ownership `ga-1bh2qynd` for any shared Phase C execution;
create no second lab/watch. Its latest mayor execution-go and actual deadline,
custodian handover, H5 check, stopped retention, T8/T10 and main-city/cutover
limits remain in force. Neither this decision nor the follow-up authorizes a
live server, lab start/stop/signal/deletion, upgrade or runtime replacement.

The decision completes only after this artifact is committed, rechecked clean
and published, the follow-up route is read back, and builder/reviewer context
is delivered with verified receipts. The existing review's dependency on
`ga-abcsebuj` then releases through the decision's normal close.
