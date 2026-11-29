# Reuse platform process lookup and snapshot locks

Existing P1 task: ga-d4vh6kkq. Architecture: ga-7pzy2dam.
Pinned intake base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.

Two untagged cmd/gc files call Unix-only primitives directly, preventing
Windows type-checking from reaching a useful result: the escaped-order
snapshot calls syscall.Getpgrp and the snapshot directory lock calls
syscall.Flock with LOCK_EX and LOCK_NB. Existing platform helpers already
provide both operations. This work uses those helpers while preserving
Linux and Darwin behavior, snapshot exclusion and current error messages.

Keep the architect's full source contract on this same task. Use one
test-first handoff, validator -> builder, without a second implementation
bead. The two sites form one bounded portability repair. PR #9592 and the
provider-mirror guard are independent and do not gate this work. The
discovered-from and related edges are context, not blockers.

## Build and acceptance

T1. Start from fresh main. Both direct calls are present at the pinned base.
If another change removes either call first, carry only the remaining site
after reading its actual replacement; avoid re-implementing a landed repair.
Do not modify the contributor port or Windows workflow allowlists.

T2. snapshotEscapedOrderGroups calls the existing platformGetpgrp helper.
Drop its syscall import if unused. No new process helper, global or file.
The Unix half still calls syscall.Getpgrp; the Windows half uses os.Getpid.
Windows-shaped process records have PGID zero and no session leaders, so
escapedOrderGroups returns no groups and terminateProcessGroups(nil, grace)
returns nil. Preserve the existing Job Object start/cancel ownership path;
do not invent a bare-PID group or a new termination mechanism.

The architect's Windows ownership explanation is source evidence, not a
Windows run: the existing start assigns the suspended command to its job
without a breakaway flag, and cancellation terminates the owned tree. A
service manager or WMI launching another process on the command's behalf
is outside the descendant claim. The implementation PR states that limit.

T3. lockSnapshotDir retains its existing OpenFile of the actual
`.snapshot.lock`, O_CREATE|O_RDWR and mode 0600. Acquire on that same handle
using internal/platform/filelock, Exclusive, NonBlocking true, with the lock
file path as Label. Do not use AcquireAdvisoryFile or create a sidecar lock.
Every acquisition failure still closes the opened file and returns exactly
`another snapshot or restore is using %s; run this again when it is done`,
formatted with the target directory. Preserve open-error propagation too.
Do not distinguish contention from other acquisition errors in this task.

T4. Return the architect-specified small unexported snapshotDirLock holding
the file and filelock.Lock. Its Close releases the lock, then closes the
file, and joins both errors. Update only lockSnapshotDir and
lockSnapshotForRestore return types to that handle. The three existing
defer dirLock.Close callers keep their cleanup pattern; existing tests that
hold the lock retain Close. snapshotRestoreEnv.lock is a different lock
and keeps its current type and ownership.

T5. Preserve the lock's stable identity while held. Current source removes
snapshot-id directories inside the destination rather than renaming or
removing the destination or `.snapshot.lock`. If a contrary path is found,
return to the architect before proceeding. No changes to snapshot contents,
retention, restore semantics, public APIs, session lifecycle or roles.

Build: implement T1-T5 in the two affected source files and the restore
return type, with small Linux-running tests and generated BUILD changes.
Use the existing platform/filelock adapter rather than extending platform
surface. No new SDK primitive, provider interface or configuration.

## Behavioral proof

The validator separates characterization from the new handle's RED. New
tests have no Windows-only build constraint and use temporary directories
or in-memory process records. Add no os.Setenv, exec.Command or time.Sleep
site. A command struct with an os.Process PID is sufficient for the snapshot
seam test; no process starts. Restore the orderExecProcessSnapshot seam in
cleanup, following existing tests, without concurrent mutation of the seam.

| Proof | Required observation |
| --- | --- |
| Windows-shaped group characterization | Several PIDs, all PGID zero and no session leaders, yield no escaped groups; terminating nil groups returns nil |
| Snapshot-seam characterization | A command carrying a synthetic Process PID plus Windows-shaped records returns an empty result and no error through orderExecProcessSnapshot |
| TestLockSnapshotDirIsReleasedByClose | First acquisition succeeds; a separate second open is refused with the exact existing message; Close on the first handle permits a third acquisition, which is closed |
| Existing exclusion coverage | Existing snapshot and restore busy-lock tests and escaped-order selection/cancellation tests remain unchanged and pass |

The first two characterizations also pass at base; do not present them as
new failing regressions. First inspect existing lock tests for an already
covered acquire/Close/reacquire cycle and add only missing proof. The named
release test's valid RED is the declared compile-only handle scaffolding:
Close returns nil without releasing its resources, so reacquisition stays
busy. Record that failing assertion explicitly, then the real Close GREEN.
No bypass of hooks or claim that this scaffolding failure occurred on
unmodified main. The port's compile defect is established separately by
the controlled Windows type-check below.

Run focused Bazel tests with GO_TEST_WRAP_TESTV=1 and test_output=all; inspect
actual logs for each named PASS, not just target success. For a narrow cmd/gc
filter disable sharding as appropriate, and keep the same evidence flags on
repeated runs. Run the default-config cmd/gc test target build for nogo,
make bazel-sync after import/file changes, make check, check-hooks and the
actual staged pre-commit gate. Bazel is the test runner; never plain go test.
No source-resource ceiling increase is authorized.

For Windows compile evidence, read the review kit at city
`.gc/artifacts/gascity/ga-9eyr54za/README.md` and its evidence directory.
In an owned disposable worktree, place the existing wincheck-tool-main.go
under zz_wincheck/main.go temporarily and run the prescribed offline,
readonly-module go/packages type-check. Keep the helper out of commits.
Run the pinned base as a control: it must show Getpgrp and the three Flock
line errors. At head those four lines disappear, no changed file has a type
error, and the run introduces no other error. Plain GOOS=windows go build
stopping at an earlier dependency is insufficient evidence. This is a
type-check tool, not a substitute for Bazel tests or Windows runtime proof.

The implementation PR reports which errors disappeared and which remain.
It does not claim a clean Windows build or runtime behavior exercised on
Windows. Linux and Darwin preserve their current behavior; the PR records
the Windows ownership facts as read, not run.

Complexity has zero growth against the gate's pinned base. If that base's
canonical check is green, require a green canonical merge check; otherwise
quote base/merge diagnostics with no worse row, and require complexity-diff
to print no new/regressed row or deleted function that still exists. Inspect
its output, not just exit zero. Never change the complexity baseline here.

## Handoff and reopening

Publish this plan on its own docs/ga-d4vh6kkq-windows-order-snapshot branch,
verify the exact remote SHA, tracked/present file and clean scope, and append
the finalized Build to the same task. Relabel needs-tests, explicitly
sling/nudge gascity/validator, release PM's own claim and verify the target's
own ready query before claiming a queued handoff. The original content task
stays open through downstream implementation; do not close a formula step
or coordination record merely because planning finished.

Return to the architect if Windows proctable begins reporting nonzero PGID
or session leadership, a held lock's destination/file can be renamed or
removed, or tests show Unix filelock.Acquire differs from the old flock.
Keep non-contention lock-error classification and new Windows escaped-group
reporting out of this repair. Containment stamps in ga-6xle9o59 are a
separate same-main task; scope-A and release coordination consume these
repairs after landing, without duplicating their implementation.
