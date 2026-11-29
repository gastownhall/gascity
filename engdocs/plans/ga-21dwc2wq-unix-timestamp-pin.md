# Distinguish mtime and ctime in the Unix containment stamp test

Work item: ga-21dwc2wq, P3. Source: review ga-3toia6jt of build
ga-6xle9o59. This is one test-only scope on the existing bead. The original
description and reviewer evidence remain authoritative intake context.

The containment stamp crosses the controller socket and must retain exact
bytes across an upgrade. The reviewed production mapping is correct, but
the characterization test creates file and directory fixtures with equal
mtime and ctime. Swapping the mappings therefore survives its assertions.
The improvement must demonstrate that each field is independently pinned.

## Evidence and prerequisite

PM inspected reviewed commit
`ea2e8a14bb52029e0b01a183c2171fb4b4b4d5c7` without modifying its branch.
The owner is `cmd/gc/storage_containment_stamp_unix_test.go`,
`TestContainmentBasisStampMatchesLegacyUnixStat`. Production
`statContainmentFile` maps `st.Mtim.Nano()` to `MtimeNs` and
`st.Ctim.Nano()` to `CtimeNs`. The existing test already checks a file and
directory in identity-only and change-sensitive modes against a direct
`unix.Stat` expectation.

Reviewer evidence under
`.gc/artifacts/gascity/ga-3toia6jt/evidence/` records a surviving SWAP
mutation (invocation `d6eddfd3-f094-45e8-aaa8-215039a0f557`) and a failing
Size+1 control (invocation `c174d6f1-b97c-48bc-b316-5d7773e18d6b`).
These are historical reviewer results, not new PM test executions.

Freshly fetched main at PM intake is
`aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`; it lacks the owning test file.
Existing deploy ga-3ail4o4w carries the reviewed foundation. Before validator
test authoring or builder execution, fetch main and verify that the owner
file, named test and correct production stat mapping have actually landed.
Read the merged version before adapting the fixture: fix-merge may change
names or placement. A closed build, passed review or closed deploy is not
an actual-main witness.

The same bead waits for existing deploy ga-3ail4o4w through a same-store
blocks dependency and a mayor hold. The mayor owns the exit: record fetched
main SHA plus the owner/test/mapping witnesses, clear the hold and
needs-mayor, then route this same needs-tests bead to gascity/validator.
If the deployment closes without landing, the hold remains until the
mayor resolves the landing. Preserve upstream outcomes; do not clear a
blocked outcome to make a ready query succeed. Do not copy the foundation
onto this plan branch or start on the contributor/reviewer branch.

## Build:

Strengthen the existing owner test's fixture and assertions so an mtime/ctime
swap is observable for both subjects. Keep the direct legacy-byte oracle,
both modes, and the correct production implementation. The source suggests
setting each subject's mtime to a fixed past value using `os.Chtimes`;
the validator selects the fixture details. Complete content/directory
mutations before timestamp setup and comparisons. Use observed stat values
rather than assuming a filesystem's timestamp precision.

This is one existing needs-tests bead, subsequently handed by the validator
to the builder if its workflow requires a separate implementation stage.
Do not create a second build bead or a second foundation/deploy task.
The fixture repair may already be the complete test change. Correct
production code is expected to pass it; the required RED is a controlled
temporary SWAP mutation, not an artificial failure of correct behavior.

## Acceptance criteria

1. Both file and directory fixtures have observably distinct
   `st.Mtim.Nano()` and `st.Ctim.Nano()` before their stamp comparisons.
   Timestamp setup errors and equal observed values fail the test with
   useful subject context; neither subject silently skips the check.
   Setup is deterministic, without sleeps, polling, elapsed-time bounds or
   dependence on incidental write/clock timing. A fixed past mtime is a
   permitted setup, not a promised nanosecond precision.
2. For each subject, identity-only and change-sensitive cases continue to
   compare the complete returned string against the independently formatted
   direct `unix.Stat` expectation. Preserve legacy key order, separators
   and numeric conversions, including independent mtime_ns and ctime_ns
   values in the change-sensitive mode. Do not derive expected bytes using
   the formatter or mapping under test. Preserve the neighboring missing-path
   and stat-error coverage.
3. With correct production code, the named owner test and its file/directory
   mode cases pass. A temporary mutation swapping only production MtimeNs
   and CtimeNs must fail the named test's legacy-byte comparison for both
   file and directory change-sensitive cases. Capture the rebuilt target,
   mutation diff, invocation/log and named failure evidence. Restore the
   mutation and capture a named GREEN on the final test change. Mutation
   code is never committed or handed off, and no production repair is
   claimed.
4. Preserve Darwin compilation compatibility: retain the existing
   `uint64(st.Dev)` conversion and Darwin-specific `//nolint:unconvert`
   explanation, and use Darwin-compatible fixture APIs and the existing
   Mtim/Ctim nanosecond conversions. Linux evidence is identified as Linux;
   report any actual Darwin compile/run separately. Do not claim Darwin or
   Windows runtime verification from a Linux run.
5. Scope stays within the Unix test and any mechanically required test
   import/BUILD synchronization. Production mappings and stamp format do
   not change. Add no Windows-only tests, subprocesses, listeners, tmux
   resources, environment mutation, os.Setenv, exec.Command or time.Sleep
   sites. Do not widen resource ceilings or change a baseline to admit the
   work. Existing resource policy and test constraints remain in force.
6. Use Bazel only. On the landed source, verify that BUILD.bazel includes
   the owner file. Run the focused test through `//cmd/gc:gc_test` with
   `--test_filter=^TestContainmentBasisStampMatchesLegacyUnixStat$`,
   `--test_sharding_strategy=disabled`,
   `--test_env=GO_TEST_WRAP_TESTV=1` and `--test_output=all`.
   Inspect actual named PASS/FAIL lines and subcases; exit zero alone can
   mean a filter matched nothing. Use the same flags for mutation and
   restored runs. Run `make bazel-sync` if files/imports change, then
   `make check`, `make check-hooks`, the active staged pre-commit gate
   and normal pre-push gate. Retain exact final SHA, evidence paths and
   platform limits; do not bypass admission or resource limits.
7. Complexity has zero growth against the gate's pinned base, never a
   refreshed feature baseline. If that base's complexity check passes,
   the canonical merge's check must pass. Otherwise capture check output
   at base and merge with no merge row worse, plus a measured
   `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` with no new,
   regressed or deleted-still-existing function lines. Judge measured
   output, not exit zero alone. Outside a gate use the merge base with
   the target. Never edit `engdocs/complexity-baseline.json`.
8. Retain the original description and review linkage. Record these
   criteria both in acceptance_criteria and bead notes with this Build
   scope and ordering guard. ga-3toia6jt remains passed and this P3
   follow-up does not gate or reopen it. Only this follow-up waits for the
   actual-main foundation.

## PM delivery boundary

This artifact specifies requirements; PM changes no production or test
code and runs no mutation. Plan validation does not satisfy the future
implementation criteria. Publication receipts and hold/routing verification
are recorded on ga-21dwc2wq after those actions complete.

