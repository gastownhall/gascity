# Retain native Windows test results by name and PR head

Existing work bead: ga-a9fk0bph, P1, architecture source ga-1gujgibq.
Pinned PM base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.

Windows-only tests need actual named results from Windows. The current native
jobs print package summaries without `-v`, leaving the gate unable to establish
that a particular owned test passed. Keep the current test coverage and make
the result available as complete text logs associated with the PR head.
The architect's by-name evidence ruling is settled; package `ok`, registration
proof, and a Linux run cannot replace the Windows result.

Recorded reproduction: PR #9586 head
`011e5ffb78aa05274333a086f1b976bfa3d636ac`,
[run 46182503478, job 141095087669](https://github.com/gastownhall/gascity/actions/runs/46182503478/job/141095087669),
reported processgroup's package summary without a result for
TestStartCommandFailureAfterStartWaitsForCommand. This is the architect's
recorded measurement, not a new native run by PM.

## Work boundary and sequencing

Use this same existing task for validator -> builder. Both native jobs stay in
one test-first scope: they share the same evidence contract, workflow and
policy hash. No second implementation child or new public issue is needed for
this focused CI change. Preserve the full architectural body in the bead.

Jobs in scope: `windows-lane-test` (one unfiltered native invocation) and
`credential-provider-windows` (unit invocation plus its existing filtered
integration invocation). The latter keeps its path condition. All three test
invocations receive named text output, raw log retention and correct failure
propagation. The cross-compile job and native package selector stay unchanged.

ga-c6388sbg independently owns whole-module cross-compilation. Keep the
existing related edge and add no blocking edge: this evidence change can land
without waiting for that task's Windows-port prerequisites. Whichever lands
second rebases, preserves the other's coverage, and recomputes the workflow
execution hash. Put new policy tests in a separate file using the existing
typed parser; do not extend/rewrite ci_critical_path_test.go for this scope.
If an overlapping fixture concretely pins the old native command text, this
scope's validator coordinates only the necessary compatibility adjustment,
without taking over the other scope's tests or weakening their assertions.

ga-3av5t2jw / [PR #9586](https://github.com/gastownhall/gascity/pull/9586)
is related evidence, not an implementation prerequisite. Its missing Windows
owned row remains missing until the landed lane supplies a genuine result
associated with the exact reviewed head. PM neither waives that gate nor
changes that PR's content. Pack-author owns the platform-accounting amendment;
do not copy that machinery into the product workflow scope.

## Acceptance and Build

N1. Every native `go test` invocation in both jobs runs with verbose Go text
output and never JSON. Preserve `-count=1`. windows-lane-test still reads
`.github/windows-lane/test.txt`, with no `-run`, `-short`, or narrowed package
selection. The credential integration step retains its existing filter, tags
and timeout. Preserve job names, needs, runners, conditions, timeouts, checkout,
cache choices and required rollups. No new job, required context, trigger,
workflow_dispatch, permission or native package is introduced.

N2. Stream complete raw test output to the job log and retain it in workspace
files. Preserve stdout/stderr test diagnostics, PASS/FAIL/SKIP lines, package
context and failures before individual tests execute. Do not keep only a grep
of successful names or manufacture output for a skipped invocation. Each test
step's log must be distinguishable. The step succeeds exactly when its actual
go test process succeeds; neither streaming nor later printing may mask its
exit code. The builder chooses the shell form; the real failing run below
proves its behavior on Windows rather than inferring it from PowerShell text.

N3. Each retained log starts with a self-describing header group containing
the PR head SHA, GITHUB_SHA, actual Go version and effective GOFLAGS. Preserve
both SHAs: a PR's merge ref is a different coordinate from its head. For other
supported events, use the architecture's fallback. Keep logs free of secrets,
tokens and machine-specific endpoints; do not dump the rest of the environment.

N4. After test steps, each job uploads its genuine raw files with the
upload-artifact pin already used in bazel.yml. The artifact name contains the
job identity and `${{ github.event.pull_request.head.sha || github.sha }}`;
github.sha alone is insufficient on PRs. Keep artifacts unambiguous across
jobs and attempts. Upload after test failure with `!cancelled()` or `always()`;
`if-no-files-found: error` makes absent logs an error. Keep default retention
and current `contents: read` permissions. Successful upload on the first real
run must prove that permission boundary; do not preemptively widen it. The
deployer copies the selected raw log to its gate evidence and records its hash;
this task does not change the gate collector or its verdict rules.

N5. Update the workflow's native-log explanation and
`scripts/cipolicy/policy.go` execution hash through the normal reviewed delta.
Include the architect's requested `Bumped again (by-name Windows evidence,
ga-1gujgibq)` explanation: verbose native commands, retained files and upload
steps; no new job, trigger or permission. Recompute after any concurrent CI
change. Do not bless a broader unrelated workflow difference in the hash.

Build: implement N1-N5 in ci.yml and its existing policy/hash boundary, with a
new separate policy test file under scripts. Reuse readCriticalPathWorkflow
and its existing Name/If/Run/Uses/With fields. No new production Go surface,
test bridge, generic log service, output format or runner framework is needed.

## Test-first and real-run evidence

The validator observes named RED before implementation, then hands this same
bead to the builder. Cover both jobs and every native go test step:

| Proof | Expected behavior |
| --- | --- |
| TestWindowsNativeJobsPrintPerTestResults | Effective verbose text output required; accepted verbose spellings remain true, false verbosity and JSON rejected; native selector/unfiltered/count-one and credential integration constraints preserved |
| TestWindowsNativeJobsRetainTheRawLogByHeadSHA | Both jobs upload actual earlier-written test logs at the existing derived action pin, with head SHA and job identity, failure-path upload and missing-file error |
| Header and log coverage | All native test invocations retain self-describing complete output; no fake coverage of a skipped step |
| Existing TestCurrentWorkflowsMatchPolicy | Workflow edit alone is RED; the reviewed hash/comment update makes it GREEN |

Test failures name ga-1gujgibq and explain why named Windows-only gate evidence
requires these logs. Kill the prescribed mutations by name: remove verbosity,
add JSON, remove upload, remove missing-file error, or substitute github.sha
alone. Preserve TestCheckAndCIRequiredFanInTheGatingJobs, runner policy and the
rest of the scripts/cipolicy suites. Tests should inspect actual workflow
structure and contracts, not enforce one arbitrary streaming implementation.
Prefer pure tests with no new exec/sleep/env/CWD resource sites. Any unavoidable
resource-policy change follows TESTING.md's exact census regeneration and
staged-diff council; never hand-raise a ceiling.

Run Bazel scripts and cipolicy targets with named verbose RED/GREEN evidence,
register the new file using bazel-sync, run check-hooks and the real staged
pre-commit, and run make check. A filtered pass requires the actual named
`--- PASS:` lines; account for rules_go's control-byte prefixes. Tests run via
Bazel, never a local plain-Go substitute. Complexity has zero growth against
the pinned gate base, using the prescribed base/merge comparison when the
baseline is already red; never refresh the feature's complexity baseline.

The code PR also requires its own changed lane's first real run under the
existing CI-config gate rule. Link exact SHAs, run/job IDs and artifacts in the
PR evidence. Download the successful artifacts and show header values and
actual named PASS lines from each native-selected package; include both
credential step logs. Package totals alone are insufficient.

On an owned scratch draft PR, add a deliberately failing test to an already
selected native package. Verify the native job is red and the retained raw
artifact contains its named FAIL; record the test process outcome and job
result. Never make that branch mergeable, never merge its failing test, and
close the draft unmerged after capturing the evidence. This is a temporary
proof of the logging/exit contract, not evidence for another PR's owned test.
No contributor branch or PR is edited, commented on or pushed to.

## Delivery and handoff

Publish this plan on docs/ga-a9fk0bph-windows-native-evidence, verify exact
remote SHA, tracked/present file and clean scope, then relabel the same open
bead needs-tests, explicitly sling/nudge gascity/validator, release PM's claim
and verify its own query. Notify validator, the overlapping CI scope's owner,
architect and mayor through verified gc-mail receipts. PM does not close the
implementation task or the unrelated stale formula step.

Actual lane landing and real artifacts remain downstream obligations. Once
landed, the owner of PR #9586 may obtain fresh CI against the new main at its
same head through the ruled supported PR event, then verify that the effective
workflow really produced the new artifact and named result. An old run without
the name still reads MISSING. Record actual SHA/run/job/merge context and raw
log hash; do not infer evidence from landing, package registration, or a PM
handoff. The platform-accounting pack amendment remains mayor/pack-author work.
