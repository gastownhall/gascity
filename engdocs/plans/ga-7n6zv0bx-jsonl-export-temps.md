# Keep JSONL export temporaries outside snapshots

Existing S1 bug: ga-7n6zv0bx, P2. Architecture: ga-89biogx8.
Pinned intake base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.
Public context: [Refs #8931](https://github.com/gastownhall/gascity/issues/8931),
never Closes. This repairs temporary-file leakage, not history retention.

The architect recorded a committed zero-byte scope temp in the live archive.
Current source creates export/filter temps inside a staged scope, so a killed
export can leave a temporary file that the next successful snapshot commits.
The replacement puts run temps outside every staged path, cleans observable
exits, and narrowly sweeps the residue of an untrappable kill. PM has not run
anything against the live archive.

Keep this as one existing test-first bug, validator -> builder on the same ID.
It is independent of planner/apply/integration work and may proceed first.
Preserve the architect's full source description and acceptance contract.
Architect reply gcg-18898945 and S1 AMENDMENT 1 clarify that a run directory
with committed or staged descendants is retained whole. Probe failures skip
the affected sweep without failing the export. Those requirements are part
of this finalized handoff, not an implementation discretion.
S1 AMENDMENT 2 corrects the retained-directory fixture's history assertion:
compare index membership and formerly untracked paths against the pre-run
state, preserving the snapshot helper's existing whole-index commit behavior.

## Build and acceptance

T1. After the archive repository exists and before scope export, create one
mktemp directory at archive depth 1 named `.jsonl-export.tmp.XXXXXX`, outside
every staged path. Both existing temp file patterns move into that directory;
bd's atomic sibling is therefore there too. Preserve the final filtered-file
same-filesystem rename and flat mirror. A successful export with the same
input has the same committed snapshot tree. No temporary file is created in
a scope, and the exporter stages the same scope paths as before.

T2. Replace the single EXIT trap with one on_script_exit handler. The run-dir
pointer is safely empty until creation succeeds. The handler removes only
that run directory, then invokes order_outcome_write exactly once; failed
removal emits one stderr diagnostic without changing the original status.
TERM, INT and HUP exit 143, 130 and 129 through EXIT respectively. No second
explicit invocation of the handler. Normal, failed export and signal paths
retain correct outcome JSON and status. SIGKILL cannot run a trap; its residue
belongs to the next-run sweep, not a claim of successful signal cleanup.

T3. Sweep before any git add. Old run candidates are only real, non-symlink
depth-1 `.jsonl-export.tmp.*` directories with mtime more than 60 minutes old.
59-minute directories and the active run survive; 61-minute candidates are
removed only when a successful literal-path git ls-files probe returns no
tracked path. Committed and staged descendants both count. Otherwise retain
the whole directory and emit one naming diagnostic, with no partial deletion
or git rm. Never touch .git or anything outside the archive. A failed probe
in either sweep skips that sweep, emits one diagnostic and leaves the export
running; set -e/pipefail must not turn that case into an export failure.

T4. Legacy scope-temp cleanup uses git's untracked set, including ignored
files, with NUL-safe names and the exact three patterns at depth 2:
`*/export.jsonl.tmp.*`, `*/issues.jsonl.tmp.*`, and
`*/.~export.jsonl.tmp.*`. Remove only regular non-symlink files. Preserve
tracked matching files, links and their targets, matching directories,
depth-1/depth-3 files, near misses, non-regular candidates, .git contents and
outside files. Do not broaden the sweep or let ignore rules conceal a legacy
leftover. The shell may implement an equivalent selection; these sets and
boundaries, not one particular command spelling, are the contract.

T5. Preserve the named residuals. A committed historical placeholder remains
tracked and untouched; removal is an operator's optional manual git rm. An
old-version run still in flight during upgrade may lose its legacy temp to
the new sweep, fail closed at rename, and recover on the next run. Record that
accepted overlap in the implementation PR; it does not justify weakening the
legacy sweep or modifying scheduling/timeout.

T6. Add only the short user-facing paragraph under JSONL Archive Push Failures
in docs/getting-started/troubleshooting.md: what the run directory represents,
how a next run cleans stale residue, and why an old committed temp can remain
harmlessly or be removed deliberately. Follow gascity-docs and docsync. Keep
retention knobs, default-policy claims, internal lineage and broader archive
rewrite instructions out of this bounded documentation update.

Build: implement T1-T6 in the existing embedded pack script, its new separate
test file, necessary checked test-resource registration and the small docs
paragraph. Do not edit maintenance_scripts_test.go, stage selection, the flat
mirror, the row cap, settle/maintenance behavior, order interval or timeout.
No new production Go, provider interface or platform surface. Do not blindly
cherry-pick d82958de2fba: its unrelated row cap is excluded. If copying its
actual source text, preserve the contributor's author identity in a
Co-authored-by trailer; the reusable idea is not a ready-made implementation.

## Behavioral proof

Use owned synthetic archives and existing maintenance fixture/helpers, with
stubbed bd/dolt/gc and real git. New tests live separately under
examples/gastown. Signal and kill fixtures own their process groups and signal
those groups; a leader-only signal can be deferred while a child blocks and
does not prove the order-runner path. Never signal a shared process or run the
exporter against this city's archive.

| Named regression | Required observation |
| --- | --- |
| TestJsonlExportStaleTempSweepRemovesUntrackedLegacyTemps | All three genuine leftover patterns disappear before staging and never occur in archive commit history |
| TestJsonlExportStaleTempSweepKeepsTrackedAndLookalikes | Real leftover removed, while every stated tracked/link/directory/depth/name/outside control survives byte-for-byte |
| TestJsonlExportStaleTempRunDirSweepHonorsAge | Old real candidate removed, young candidate/link/target/regular-file lookalikes preserved; include the clarified tracked-descendant case |
| TestJsonlExportStaleTempRunDirWithTrackedPathIsRetained | A genuine old untracked directory is removed while committed/staged descendant directories survive whole, retain their pre-run index membership and add no formerly untracked path to new history; failed probes preserve both sweep classes and export succeeds |
| TestJsonlExportStaleTempNoTempReachesAnySnapshot | A SIGKILL during bd output followed by a successful export never commits any temp |
| TestJsonlExportStaleTempExitCleansRunDir | Recorded bd -o directory is the run directory; normal and export-failure exits remove it while preserving failure status |
| TestJsonlExportStaleTempSignalsCleanRunDir | TERM/INT/HUP on the owned group produce the specified status, cleaned run dir and valid expected order outcome |
| TestJsonlExportStaleTempKillLeavesDirAndNextRunRecovers | SIGKILL leaves residue; a young residue survives a successful next export, then becomes sweepable after aging |
| TestJsonlExportStaleTempBdAtomicSiblingIsCleaned | bd-style atomic sibling is in the run dir and later cleaned; a legacy scope sibling is swept too |

For that retained-directory fixture, TRKDIR holds a committed file and an
untracked file; STAGED holds a staged file and an untracked file. Record the
pre-run HEAD, each directory's NUL-delimited index listing with a literal
pathspec, and each directory's untracked listing without --exclude-standard.
After export succeeds, both directories and all fixture files survive with
their original bytes, each directory is named once on stderr, and each index
listing equals its pre-run listing. No path from either pre-run untracked
listing may appear in any commit of `<pre-run HEAD>..HEAD`.

The existing snapshot helper commits the whole index, so the already-staged
file may enter that snapshot even when exported data is unchanged. The test
neither requires nor forbids that existing behavior. It must not assert that
all history is empty of paths under these directories. Cleanup does not change
commit, staging or no-change semantics. A directory made tracked by that
snapshot remains protected on subsequent runs; removal remains a deliberate
manual git rm outside this work.

Observe named RED on current main before implementation. Kill the prescribed
mutants by name: remove age protection, sweep tracked data, follow a link,
remove EXIT cleanup, remove TERM handling, or put run temps inside a scope.
Also kill mutations that sweep tracked run directories or delete after a
failed probe. The index-listing assertion must also kill a mutation that
unstages or removes an indexed path under a retained run directory. Preserve
the exact amended test cases from the source body; the inventory remains nine
named regressions.
Keep existing exporter regressions, core maintenance asset checks and archive
object-database contract unchanged and green; derive their inventory instead
of freezing an old test count. Use the declared exact resource-census update
flow and required staged-diff council for new subprocess/sleep owners; do not
hand-raise counts or move code to hide sites.

Run the owning Bazel targets with verbose named evidence, inspect actual shard
logs when console output is truncated, and run default-config target builds
for nogo. Run bazel-sync, resource checks, docsync, active staged pre-commit,
check-hooks and make check. No plain local go test or locally run ICU-dependent
test binary substitutes for remote Bazel evidence. Complexity has zero growth
against the pinned gate base; follow the base/merge comparison when already
red and never change its baseline here. The builder also demonstrates a real
mid-scope kill/recovery on a small scratch archive, recording root/scope
contents and commit history without temps. Live timers, cold storage and host
backup tooling stay untouched.

## Handoff and overlap

Keep this independent of S2a/S2b and leave related settle ga-bm4ur161 and
maintenance ga-arny43bo untouched. Rebase onto whichever overlapping script
change lands first; never retry, expand or bypass the deferred settle
admission, and never re-implement its work here. No live retention or cleanup
authorization is inferred from this plan; operator-gated ga-08ix0nqq remains
parked and #8931 remains open.

Publish the finalized plan on docs/ga-7n6zv0bx-jsonl-export-temps, verify the
exact remote SHA, tracked/present file and clean scope, append the finalized
Build and clarification to this same bug, relabel needs-tests, explicitly
sling/nudge validator, release PM's claim and verify its own query. Send
verified coordination receipts. Do not close the content bug or any unrelated
formula step; implementation and scratch proof remain downstream work.
