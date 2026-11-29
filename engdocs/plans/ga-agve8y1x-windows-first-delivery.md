# Windows-first delivery

Windows build, test and release work is the operator's first priority and is
outside the queue and weekly build budget. The operator's 2026-11-29 15:01Z
request is recorded in `ga-6mn5ae52`; mayor mail `gcg-19667969` assigns the nine
scopes below to PM. This plan coordinates those existing scopes. Their full
architecture contracts, acceptance criteria and source gates remain authoritative.

Planning record: `ga-agve8y1x`. New Windows work carries a direct
`discovered-from:ga-6mn5ae52` edge. The standing operator record stays open until
the mayor records shipment or retirement of the request. Budget admission does
not establish landing, test evidence, claimability or permission to bypass a gate.

## Verified starting point

Fetched `origin/main` at 2026-11-29T15:18:22Z:
`2405adbcce81a0276aeb13ab770818f901bc556c`.

| Actual-main witness | Result | Scopes awaiting it |
| --- | --- | --- |
| `func runNativeBdProviderOwnedOp` in `cmd/gc/provider_owned_native_windows.go` | `git grep` exit 1 | Guard, then three reconciliation scopes; PR #9592 remains the foundation |
| `func TestNativeBdProviderMirrorsTheScript` in `cmd/gc/` | `git grep` exit 1 | Three reconciliation scopes after the guard lands |
| `actions/upload-artifact@` in `.github/workflows/ci.yml` | `git grep` exit 1 | Session join, sling join, transitional list; logging work `ga-a9fk0bph` |
| `func TestScanEntryPointsDefinedExactlyOncePerGOOS` in `internal/runtime/proctable` | `git grep` exit 1 | Session join's second source prerequisite |
| `cmd/gc/storage_containment_stamp_windows.go` | `git cat-file -e` exit 128 | Extended-length stamp follow-up |

Each command uses the fetched main ref, never the status of a build or deploy
bead. All nine original scopes remain open and unclaimed by PM. The release
also awaits its compile and behavior prerequisites. None is represented here as
queued for implementation. Re-fetch and repeat the original bead's exact gate
before claiming or cutting its test/build scope.

The release record `ga-7y1y2b5t` was missing the direct operator edge and Windows
intake labels. Those are now present and read back. Existing blocking edges and
release conditions were preserved. This repairs admission provenance without
inventing implementation progress.

## Delivery sequence and existing ownership

| Workstream | Sequence | Next owner/action |
| --- | --- | --- |
| Native task-store behavior | PR #9592 actual-main function → `ga-ckf9l493` guard → `ga-bu9gyjjq`, `ga-dio5jg1p`, `ga-979ytp0s` in parallel → mirror completion/release | Existing deploy path supplies foundation; PM packages the same architecture-defined scopes when their witnesses hold |
| Native evidence and package joins | `ga-a9fk0bph` retained logs → session/sling joins and transitional list | Builder already holds logging scope; no duplicate task or re-sling |
| Session native test prerequisites | Proctable repair on main plus retained logs → `ga-c9fooii1` | Existing P0 re-gate `ga-37v3ajal` / PR #9598 is relevant deployment work; PM verifies the exact source symbol afterwards |
| Whole-module Windows compilation | Existing production repairs plus session/sling typed-store repairs → `ga-c6388sbg` | Existing build scope retains its blocking edges to both joins; it retires compile lists only under its own contract |
| Long paths | Stamp foundation on main → reread merged implementation → `ga-6xradhwf` | Existing foundation deployment `ga-3ail4o4w`; evidence question `ga-dezoodk5` goes to architect now |
| Shipping | Compile repair and mirror/three parity scopes actually on main → `ga-7y1y2b5t` | PM then packages the release change, with helper eligibility returned to architect if undecided |

Mayor has already put the Windows foundation re-gates first at the deployer:
`ga-a4d8bqf0` (#9592), `ga-37v3ajal` (#9598), `ga-82j7m6q3`,
`ga-3ail4o4w`, and `ga-3av5t2jw`. Their current holds and fresh-gate duties
belong to that owner. The budget override does not clear a tracker, convert a
blocked outcome into a landing, or produce a missing native PASS.

At the portfolio read, `ga-a9fk0bph` was `in_progress` with
`gascity/builder`, claimed 2026-11-29T15:06:59Z. Its validator evidence is
`553de5bbe52257d52ca67973fa0373ef12fd13b6`. This is evidence of an existing
held task, not a claim that its code landed. It is the highest-impact build
unblocker for the three lane scopes and native test accounting. The independent
`ready-visibility` check returned HELD at 2026-11-29T15:21:17Z.

## Nine existing work packages

Every row retains its existing `needs-pm` intake until its own source gate is
satisfied. Behavioral test-first work becomes one `needs-tests` bead per scope,
with the fixed implementation under `Build:` on that same bead; the validator
hands it to the builder. There is no parallel builder bead for the same scope.
Existing owner hunks and architecture decisions are reused. PM does not author
tests, choose production designs or modify another worker's in-flight branch.

| Existing bead and user outcome | Measurable completion requirements | Start/ordering and subsequent route |
| --- | --- | --- |
| `ga-ckf9l493`: keep the Windows provider-owned stand-in tied to its script contract | Linux, untagged `TestNativeBdProviderMirrorsTheScript`; 11 matching pins and six pending parts with strict markers; six checker mutation cases; text-only reading of embedded scripts and real twin files; header accurately distinguishes pinned and pending behavior. No production behavior change. | Native function on main first. Test-first scope to validator after PM intake; same bead reaches builder. Three reconciliation scopes wait for this named guard on main. |
| `ga-bu9gyjjq`: initialize and dispatch provider-owned operations with script-equivalent identity and environment | Exact script-oracle coverage for idle timeout, fresh-directory anchor, shared pin, project identity and GC_BIN guard; named tests `TestNativeBdInitArgvFollowsTheScript`, `TestNativeBdFreshDirAnchorFollowsTheScript`, `TestNativeBdProjectIdentityFollowsTheScript`, `TestNativeBdGCBinGuardFollowsTheScript`; reconcile R1 pins only. | Native function and named mirror guard on main. One test-first scope. Reuse the shared pin helper if its sibling landed first. |
| `ga-dio5jg1p`: classify scopes and pin proxied run-bd environments like the script | Exact flat/nested config reader and shared-server-pin behavior from the fixed architecture contract; real-script oracle, no second YAML-reader interpretation; named tests `TestNativeBdConfigValueFollowsTheScript`, `TestNativeBdScopeClassificationFollowsTheScript`, `TestNativeBdSharedServerPinFollowsTheScript`; reconcile R2 pins only. | Same two actual-main gates. One test-first scope. Shared pin helper is one file/function, never a duplicate across siblings. |
| `ga-979ytp0s`: avoid retiring Dolt during a bounded storage stall with script-equivalent recover behavior | Script-oracle coverage for stall environment, decision, bound, data root and retire behavior; preserve shutdown ordering and bounded probing; reconcile R3 pins only. Windows stall probing remains explicitly fail-open with a warning until supported, as fixed by the architecture contract. | Same two actual-main gates. One test-first scope; no claim of native Windows runtime proof from Linux oracle or type-check output. |
| `ga-c9fooii1`: run session's Windows test owners natively | Carry only the reviewed session import plus three `beadstest.Sessions` call-site hunks from `712e30c06941`, unless already on main; join existing native/compile lists while compile lists exist. Real scratch draft measurement precedes a shipping candidate. Retained log at its PR head shows all 20 named owners in the source bead PASS, without SKIP/FAIL; record lane duration. | Artifact and proctable witnesses on main before shipment. Artifact witness permits the contract's scratch-only proctable cherry-pick measurement. Existing carve-out decision stands. Test-first package to validator once admitted. |
| `ga-8493vzq8`: run sling's cmd.exe bead-id protections natively | Carry only the reviewed sling `beadstest.Work` hunk from `712e30c06941`, unless already landed, plus the package join in the same diff. Exact-head native artifact names `TestSlingBatchRefusesAChildIDCmdExeWouldRead` and `TestSlingQueryRefusesABeadIDCmdExeWouldRead` PASS with no SKIP/FAIL. Record duration. | Artifact witness on main. Test-first package after admission. The second session/sling join rebases and measures combined lane duration again. |
| `ga-4cdgrbt6`: account for eligible Windows-only tests before a whole package graduates | Disjoint transitional list, valid empty list, deterministic default-tag selector and strict raw-log verifier; every selected registered top-level test has a native PASS without SKIP/FAIL. One added step in the existing job, same retained log, propagated failure for every package. Fixture and mutation evidence plus real native positive/fail/skip/empty-selection runs; admin scripts review and recomputed workflow policy hash. | Artifact witness on main. One test-first scope, not a second package-join implementation. Candidate membership comes from measurement; whole-package success earns `test.txt`; no qualifying package permits an empty initial list. |
| `ga-6xradhwf`: stamp existing long Windows paths without misclassifying them as absent | In-place helper export and stamp call only, threshold and helper behavior unchanged, original caller path preserved in errors; no wrapper or duplicated helper. Existing seven Linux stamp/lease tests remain PASS; Windows type-check evidence is labeled honestly. Native ownership conflict is now explicitly referred to architect in `ga-dezoodk5`. | Stamp file actually on main, then read it first and stop if already fixed. No code/test/CI work from this bead before that gate. Architecture must resolve the evidence conflict before implementation admission; PM does not invent an exception. |
| `ga-7y1y2b5t`: receive Windows gc archives with the next eligible release | Actual-main compile and guard/parity landings; Windows lane green at the release commit; GoReleaser snapshot contains gc ZIPs for windows/amd64 and windows/arm64. Helper-binary eligibility (`gc-osc7501`, `gc-write-mint`, `gc-archive`) receives an explicit architecture answer if not already fixed by then. | Preserve existing blocks, including `ga-3sj6rd1a` mirror-completion record. Recheck actual source and whole-module evidence before packaging. Release scope has no current shipping claim. |

The three parity builders can work concurrently after their gates. Their guard
tables have separate R1/R2/R3 hunks. The later shared-pin landing reuses the
first implementation; later workflow changes rebase and recompute
`expectedCIExecutionHash`. The last reconciliation removes pending-only
infrastructure under its existing contract. Mayor closes mirror-completion
record `ga-3sj6rd1a` only after the required actual landings are verified.

## Evidence and reopen conditions

Windows compile evidence, Linux script-oracle evidence and native Windows test
evidence are three different claims. Whole-module cross-compilation under
`ga-c6388sbg` does not establish native behavioral parity. A Linux oracle proves
the helper's agreement with the real script; it does not run the Windows glue.
Thin Windows glue uses the approved reviewer type-check tool and controls from
the source contracts, with no clean-build or runtime claim beyond its output.

Native Windows owners need retained verbose results at the reviewed PR head,
with actual named PASS lines and no SKIP/FAIL. Package `ok`, registration,
successful type-checking and a filter that matched nothing cannot substitute.
`ga-4t1d57sy` is the existing single evidence-condition tracker. Its two landing
requirements are gascity logging `ga-a9fk0bph` and HQ gate accounting
`gm-vvt1le`; the owner's package must also be run by a native step. A foreign
store edge alone does not enforce a hold. Do not create another tracker per
Windows test or close this one merely because its fix task closed.

Session/sling first runs measure readiness. Only individually evidenced POSIX
tests may receive correct constraints, with the same Linux coverage preserved.
A production port, an unresolved dependency compile failure, missing per-test
artifact lines, selector disagreement on a default-tag file, or a joining lane
over 15 minutes returns to architect under the source contract. The
transitional selector remains default-tag-only under ruling 3; tagged ownership
accounting is the existing pack-author work, not an expansion of its scope.

All later test/code scopes retain their source resource guards, Bazel targets,
default-config nogo checks, `make bazel-sync` where required, and `make check`.
Complexity acceptance means **zero growth against the pinned base** under the
shared complexity rule: when base is green the merge check passes; otherwise
record base/merge rows and a measured diff with no new/regressed row or deleted
function that still lives. A feature never edits
`engdocs/complexity-baseline.json`.

## Narrow decision that can proceed now

`ga-dezoodk5` asks the architect to resolve native evidence for the required
`TestExtendedLengthPath` body edit. At this snapshot no native step runs
`internal/platform/livefile`; the old PM default left lists unchanged and
specified type-check-only evidence. The owned-test rule makes that a concrete
gap. The decision task must identify an admissible existing evidence path and
later measurable scope, without code, CI edits, premature native probes,
weakened tests or a waiver. The original stamp gate stays intact. No new
blocking edge is imposed on foundation deployment, compilation, unrelated
Windows joins, release or k8s work by this question.

The architect records the ruling and notifies PM. Any packaging follow-up is a
new bounded `needs-pm` record with operator provenance, rather than reopening
this completed portfolio record. Broader raw-CreateFile investigation remains
deferred under the earlier decision; this task addresses only the demonstrated
owned-test evidence conflict.

## Completion of this planning record

The deliverable is this committed, remote-verified plan, the nine-scope
inventory, verified release provenance repair, one routed architecture
question, and a verified mayor receipt. Existing implementation records remain
open for their actual delivery outcomes. There are no duplicate build/test
beads and no re-sling of held work. All source gates are re-read on the next
relevant wake; absence is reported accurately without retrying an admission or
altering a prerequisite outcome.
