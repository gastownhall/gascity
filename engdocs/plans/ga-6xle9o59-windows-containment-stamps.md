# Preserve containment stamps across platform-specific stat calls

Existing P1 task: ga-6xle9o59. Architecture: ga-7pzy2dam.
Pinned intake base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.

The untagged containment lease implementation directly uses unix.Stat_t and
unix.Stat, which the controlled Windows type-check reports as undefined.
The architect has specified a per-platform metadata read and a shared pure
formatter. Preserve every byte of Linux and Darwin stamps: a controller
and a command on the same host can straddle an upgrade and still compare
the basis through the existing socket field-equality check.

Keep the complete architecture contract on this same task. This is one
test-first validator -> builder handoff, without a duplicate build bead.
It is independent of PR #9592, the provider mirror, and the other portability
repairs. The current discovered-from and related links are context, not
blocking prerequisites. Do not claim that gc ships for Windows.

## Build and acceptance

T1. Start from fresh main and confirm the direct unix.Stat_t reference is
still present in storage_containment_lease.go. It is present at this pinned
base. If another repair removes it first, read that code and stop if this
decision no longer applies. Do not duplicate a landed implementation.

T2. Keep containmentBasisStamp's signature and callers. Introduce only the
architect-specified unexported containmentFileStat fields: Dev and Ino as
uint64; Size, MtimeNs and CtimeNs as int64. Read through statContainmentFile,
map errors.Is(fs.ErrNotExist) to `absent` with no error, propagate every other
error, and format a successful result through pure formatContainmentStamp.

The formatter's output is exactly the legacy string, including field order,
decimal rendering and separators. Identity-only is `dev=%d;ino=%d`.
Change-sensitive is `dev=%d;ino=%d;size=%d;mtime_ns=%d;ctime_ns=%d`.
Manifest and cleared-note stamps remain change-sensitive; the database
remains identity-only so ordinary writes do not invalidate its lease.
No socket/wire shape, lease policy, comparison scope or fallback changes.

T3. Add storage_containment_stamp_unix.go tagged !windows. Its stat uses
unix.Stat and the same metadata values as the existing code: uint64(st.Dev),
st.Ino, st.Size, st.Mtim.Nano and st.Ctim.Nano. Preserve the Dev conversion
and nolint:unconvert explanation for Darwin's signed int32 field. Remove
Unix-only imports from the untagged implementation after moving their last
use. Each platform selects exactly one stat half using the existing pairing
convention; no public surface or new platform abstraction.

T4. Add storage_containment_stamp_windows.go tagged windows, following the
architecture's exact API contract. CreateFile requests FILE_READ_ATTRIBUTES,
shares READ|WRITE|DELETE, uses OPEN_EXISTING and FILE_FLAG_BACKUP_SEMANTICS,
follows links, and always closes the handle. This supports both file and
database-directory stamps without excluding other writers' open handles.
Wrap an open failure in fs.PathError with Op stat and the original path so
missing-path classification still works. Propagate metadata-read failures.

GetFileInformationByHandle supplies volume serial, combined high/low file
index and combined high/low size. GetFileInformationByHandleEx with
FileBasicInfo reads times from the same handle. The pinned x/sys/windows
v0.49.0 has the call and class but no FILE_BASIC_INFO struct: use the declared
local unexported mirror, four int64 times followed by uint32 attributes and
explicit uint32 padding, with a compile-time size assertion of exactly
40 bytes on both 386 and amd64. Do not alter the module version to obtain a
different API. LastWriteTime and ChangeTime become Unix-epoch nanoseconds
through windows.Filetime.Nanoseconds; CreationTime is not the change time.
Identity-only formatting ignores all times and size on every platform.

T5. Preserve capture failure semantics. The caller keeps the contextual
`capturing the containment basis: stat ...` error and an empty basis;
an uncapturable basis withdraws the published lease. No best-effort stamp,
silent error masking or fallback identity. Existing callers remain intact.

T6. Update containmentBasisStamp's comment to describe the per-platform stat,
Unix device/inode versus Windows volume/file index, the two sensitivity modes
and same-host comparison. Preserve the still-applicable reasons for absent
and identity-only stamps. Remove the old no-Windows/no-fallback rationale.
Do not change release claims or say Windows runtime behavior was tested.

Build: implement T1-T6 in the existing containment file plus the two specified
platform halves, small Linux-running tests and necessary BUILD registration.
No new configuration, API, provider interface, native Windows test or change
to .github/windows-lane. Other Unix-call repairs belong to their own tasks.

## Behavioral proof

| Proof | Required observation |
| --- | --- |
| TestFormatContainmentStamp | For fields 7, 9, 11, 13, 15, identity-only is exactly dev=7;ino=9 and change-sensitive is exactly dev=7;ino=9;size=11;mtime_ns=13;ctime_ns=15 |
| Unix legacy characterization | A temporary file and directory in both modes match the old unix.Stat-based formatter byte-for-byte; do not write between the compared stats |
| Missing-path characterization | A missing path returns absent and nil error in both modes |
| Existing capture and rewrite tests | TestConfirmInfraContainmentCapturesTheBasisBeforeTheRead, TestContainmentBasisStampDatabaseIgnoresOrdinaryWrites and TestContainmentBasisStampClearedNoteCatchesASameInodeRewrite remain unchanged and pass |

TestFormatContainmentStamp has no build constraint. Its valid first RED uses
the declared compile-only formatter returning an empty string; record the
exact assertion failure before implementing the real formatter. Do not use a
compiler failure as that RED or bypass hooks. The Unix characterization is a
new !windows test file because it uses unix.Stat; its expected legacy Dev
conversion retains the Darwin nolint explanation and uses Mtim/Ctim Nano.
The missing-path case has no build constraint. These characterizations pass
before and after the split; do not label them regressions that fail at base.

Use only temporary files/directories and direct metadata reads. No new
os.Setenv, exec.Command or time.Sleep site, Windows-only test or timing-based
assertion. Do not raise resource counts or edit a baseline to admit growth.
Run focused owning Bazel tests with GO_TEST_WRAP_TESTV=1 and test_output=all,
verify each named PASS in the actual logs, and preserve their evidence flags.
Build the default-config cmd/gc test target for nogo, run bazel-sync for new
files/imports, make check, check-hooks and the actual staged pre-commit gate.
Never substitute plain go test or a locally run test binary.

For Windows evidence use the read-only reviewer kit under city
`.gc/artifacts/gascity/ga-9eyr54za/`, whose README describes the tolerant
offline go/packages type-check. Copy its existing helper into an owned
throwaway worktree as zz_wincheck/main.go, never into a commit. Run the pinned
base control and head with the prescribed readonly-module/offline settings.
Base must report the two unix.Stat_t/unix.Stat errors; head must lose those
errors, introduce no error and contain no error in an added/changed file.
The new Windows half must actually participate in that check. Plain Windows
go build failing at an earlier dependency cannot establish this result.

The PR states the proof's limits: Linux tests and Windows source type-check,
without a Windows runtime run or claim of a clean Windows build. ReFS and
network-share identity, FAT-family ChangeTime behavior, and NTFS timestamps
from an unflushed or still-open writer remain undecided. Do not infer those
facts from Unix tests. The cleared-note in-place rewrite is the relevant
exposure; the database deliberately ignores ordinary size/time changes.

Complexity has zero growth against the gate's pinned base. Require a green
canonical merge check if the base check is green. Otherwise compare captured
base/merge diagnostics with no worse row, and require measured complexity-diff
output with no new/regressed row or deleted function that still exists.
Inspect its lines rather than treating exit zero as proof. Do not change
engdocs/complexity-baseline.json in this work.

## Handoff and reopening

Publish this plan on docs/ga-6xle9o59-windows-containment-stamps, verify exact
remote SHA, tracked/present file and clean scope, and append final Build to
the original task. Relabel needs-tests, explicitly sling/nudge validator,
guardedly release PM's claim, then verify the target's own ready query.
The same task proceeds to the builder and stays open for implementation.
No content-task or unrelated formula closure follows from publishing prose.

Return to the architect if a Windows run shows unstable stamps without a
file change or missed cleared-note rewrites, a usable file index is absent,
or x/sys gains the native FILE_BASIC_INFO structure. Do not decide alternative
filesystem identities or a new formatter here. Keep ga-bib4redc coordination
and scope-A's eventual whole-module compile separate from this repair; a
passing focused proof does not certify the rest of cmd/gc on Windows.
