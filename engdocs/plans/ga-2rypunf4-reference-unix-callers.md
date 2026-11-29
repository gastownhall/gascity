# Constrain the FIFO reference helper and exactly its callers

Existing P1 task: ga-2rypunf4. Architecture: ga-7pzy2dam.
Pinned intake base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.

The shell reference runtime's OnFirstOp helper uses syscall.Mkfifo and a
/bin/sh wrapper from an untagged file. That produces a Windows source
type-check error, although this fixture has no native Windows consumer.
The architect chose a precise Unix constraint on that helper and its four
existing test callers. Linux and Darwin keep the same code and test coverage.
This is a file move with matching build constraints, not a Windows port.

Keep the complete original architecture body on this same task. Route it
ready-to-build directly to the builder: there are no new assertions to
author, and the proof compares the existing tests before and after. Do not
create a second validator or implementation task for the same scope. It
does not wait for PR #9592 or the other Unix-call repairs; current related
and discovered-from edges are context rather than blocking gates.

## Build and acceptance

T1. Start from fresh main. syscall.Mkfifo and the declared caller inventory
are present at the pinned base. If the helper was already repaired, read
the change and stop if this decision no longer applies. Search all
OnFirstOp and cancelOnFirstStart references before moving code; do not
leave a caller behind or duplicate another landed repair.

T2. Move OnFirstOp and its existing doc comment/body into
internal/runtime/runtimecontract/reference/onfirstop_unix.go. The first
line is exactly the unix build constraint, followed by normal Go spacing.
Add only the specified doc-comment sentence explaining the FIFO and /bin/sh
requirement. Keep the implementation verbatim. Move fmt, os, path/filepath
and syscall imports as needed for this file; reference.go keeps its other
uses and drops filepath/syscall only after their last use moves.

Use unix rather than !windows: this is the architecture's selected scope.
The _unix.go suffix alone does not select a GOOS. Linux and Darwin select
the file; Windows does not. Existing unsupported-platform release decisions
remain unchanged, including the unix-tag platforms without syscall.Mkfifo.
Do not add a Windows helper, dummy implementation or runtime skip.

T3. Move exactly the following whole tests, and the named helper where
applicable, into files beginning with the same unix constraint:

| Existing package/file | Move unchanged | Destination in that package |
| --- | --- | --- |
| rppcheck/rppcheck_test.go | TestRun_CanceledBareRunSendsServerStopToItsPrivateCity and TestRun_CanceledProvisionLaunchStopsItsSession | rppcheck_onfirstop_unix_test.go |
| runtimecapability/runner_test.go | TestCanceledRunOutsideACitySendsServerStopToItsPrivateCity | runner_onfirstop_unix_test.go |
| runtimecontract/runner_test.go | cancelOnFirstStart and its only user TestCanceledBareRunSendsServerStopToItsPrivateCity | runner_onfirstop_unix_test.go |

All package paths in that table are under internal/runtime. No renamed test,
changed assertion, widened timeout or new runtime skip. Retain shared helpers
in their untagged files: outcomeReference, cityOnly, cityOps, lastOpIn and
launchReference in rppcheck; serverLifecycleRef in runtimecapability;
writeGolden, cityOnly and lastOpIn in runtimecontract. Move another helper
only when a complete caller search proves every remaining caller moves
with it. Drop an old import only when the moved code was its last user.

T4. All three packages remain in the Linux gate, and their native Windows
lane membership does not change. Do not constrain an entire package, move
unrelated POSIX tests or edit .github/windows-lane. A Windows reference
runtime would require its own scripts and native-lane decision, outside
this repair. No new platform/config/provider surface or production behavior.

Build: implement T1-T4 as the exact helper/test moves and import cleanup,
then regenerate BUILD files for the new platform selections. Preserve the
original source body and all of its reopen and undecided bounds.

## Evidence

Use the actual Linux baseline and head, not a count inferred from filenames.
Run these three Bazel targets at both revisions with the same verbose
evidence flags, GO_TEST_WRAP_TESTV=1 and test_output=all:

- //internal/runtime/rppcheck:rppcheck_test
- //internal/runtime/runtimecapability:runtimecapability_test
- //internal/runtime/runtimecontract:runtimecontract_test

Read each full log, including shard logs if console output exceeds its
limit. Compare the sets of passing test names exactly; all four moved tests
must appear by name as PASS at both revisions and none may skip. Use an
unanchored binary-safe PASS search because the wrapper prefixes lines with
a control byte. There is no separate reference test target. Do not add a
mirror test merely to prove that moved code still exists.

Run default-config builds of each package's test target for nogo, bazel-sync
for the new files and platform selects, make check, check-hooks and the
actual staged pre-commit gate. Bazel is the test runner; never plain go test.
The move adds no os.Setenv, exec.Command or time.Sleep call. Their existing
source census sites lie outside the moved functions. If the resource-census
gate detects relocation effects, regenerate through its documented Bazel
run update flow, show no count growth and never hand-edit the ledger.

Windows compile evidence is a controlled source type-check, not a runtime
test. Read the reviewer kit at city
`.gc/artifacts/gascity/ga-9eyr54za/README.md`. In an owned disposable worktree,
copy its existing wincheck helper to zz_wincheck/main.go and run its
readonly-module/offline go/packages command on reference, rppcheck,
runtimecapability and runtimecontract. Never commit the helper. Plain
GOOS=windows go build failing in an earlier dependency does not establish
this result.

The base control must show undefined syscall.Mkfifo in the reference root,
plus reference's dependency error for consumers. At head the reference root
has no error, no consumer reports it as an erroneous dependency, and no root
reports undefined reference.OnFirstOp. Introduce no other error and leave
no error in a changed/added file. This is the actual compile RED/GREEN;
the Linux characterization set stays green and identical throughout.

Other dependency errors, including the reviewed repair's exec/runtimetest
and runtimecontract fshost sites, remain their owners' work. The PR names
what disappeared and what remains, explicitly states Windows was
type-checked rather than run, and does not claim a clean Windows build.

Complexity has zero growth against the gate's pinned base. A green base
requires a green canonical merge check. Otherwise quote base/merge output
with no worse row and require a measured complexity-diff with no new or
regressed row or deleted function that still exists elsewhere. Judge its
lines rather than exit zero. Do not change the complexity baseline.

## Handoff and reopening

Publish on docs/ga-2rypunf4-reference-unix-callers, verify exact remote SHA,
tracked/present plan and clean scope, append final Build to this same task,
relabel ready-to-build and explicitly sling/nudge builder. Release PM's
own claim with guards and verify builder's own ready query before claiming
a queued handoff. Implementation and the two-platform evidence remain
downstream; publishing this plan does not close the original task.

Return to the architect if another caller is production or Windows-reachable,
a moved test fails/skips on Linux, Linux PASS-name sets differ, or a newly
supported release platform makes the unix constraint wrong. Do not solve
other POSIX-only fixture sites here. ga-bib4redc stays coordination-only;
scope-A and the reviewed dependency repair consume the eventual landing
without duplicating this work or using compile evidence as runtime proof.
