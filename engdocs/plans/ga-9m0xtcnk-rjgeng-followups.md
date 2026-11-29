# rjgeng post-merge follow-ups

Operator goal: `ga-9m0xtcnk`. The operator approved maintainer replies to the
recent unanswered questions and two small prose fixes, with thanks and a cc to
`@rjgeng` in each fix PR. This package does not authorize a merge or a public
review verdict. The ongoing comment-detector and other open-PR review work in
the mayor's research are separate scopes.

Input: `/home/jaword/mayor-claude/state/research-20261129-rjgeng-comments.md`,
Actionable list C1–C4 and the older #8545 item. PM independently re-read the
eleven referenced conversation threads through GitHub's paginated issue-comment
API. At intake each ended with rjgeng's question and had no later answer.
Every thread is checked again immediately before posting; a later answer
requires reassessment rather than an automatic duplicate reply.

Source pin: `3c50c8bcfa9beca26eb6797de7509611ee2657eb` on fetched main.
The three previously inferred answers are checked against that tree below.
Source inspection and an existing test assertion are not described as a new
live runtime proof.

## Work packages and order

| Scope | Bead and lane | Acceptance | Dependency |
| --- | --- | --- | --- |
| C1: suspend/wake help | `ga-bcsbl4wk`, `ready-to-build` → builder | Qualify the Cobra help in `cmd/gc/cmd_session.go`; regenerate `docs/reference/cli.md` from source. Explain that a pending suspend is canceled but a will-not-start gate can still let the orchestrator stop the runtime. Preserve behavior and standalone semantics. Freshness/docs/Bazel checks pass. | Independent; operator provenance is the root. |
| C2: Windows check comments | `ga-01qk5q9p`, `ready-to-build` → builder | Correct `scripts/windows_unix_gap_test.go`'s exemption claim: both checks apply to the six listed cmd/gc files. Document today's gc-osc7501 Linux/Darwin restriction at source if still accurate. No test body, inventory, platform tag, workflow, BUILD policy or release behavior change. | Independent; direct root and Windows-standing-request provenance. Windows work goes first. |
| C3: skipped metadata visibility | `ga-5jadk54b`, `needs-architecture` → architect, P3 | Trace existing operator-visible diagnostics. If a gap remains, propose one bounded reporting/counting scope while preserving valid-row results, unreadable-row claim refusal and exec/native parity. No code, tests or runtime probe in this decision. | Optional observability follow-up; blocks none of the replies or prose fixes. |
| Maintainer answers | PM on the root | Verify source, answer the eight recent reply-only questions and the older #8545 report. Recheck threads before posting and independently read back each real comment ID/body/author/target. | C3's follow-up must exist before saying it was recorded. |
| Fix-link replies | PM when the actual PRs exist | On #8599 and #9600, thank rjgeng and link the verified fix PR. If another maintainer answered first, avoid a duplicate. | Actual C1/C2 PR URL and exact head, not build closure. |

The two prose corrections have no test-authoring step and are separate scopes;
neither gets a duplicate validator/builder pair. Their full Build and acceptance
criteria are in the child notes. Ordinary review and deployer handoffs stay in
place. The builder does not open PRs or engage on contributor threads; the
deployer publishes the bounded fix PR after review, with this task's
OPEN-PR-ONLY constraint carried through. No merge or auto-merge is requested.

Every fix PR description thanks and cc's `@rjgeng`, naming the exact comment:
C1, #8599 comment `7258548285`; C2, #9600 comment `7258548570`. Public replies
remain with PM under this explicit operator authorization. A PR creator must
verify its real URL/head and notify PM with the root ID. A released parent
returns to PM intake for the link reply; an active claim is never cleared by a
downstream worker.

## Answer evidence and limits

| Thread | Answer to give | Current source/evidence |
| --- | --- | --- |
| #8599 | The help overstates the runtime guarantee; link C1 once its PR exists. | `newSessionSuspendCmd`'s Long text versus `cmd_session_wake.go`'s `suspendPending`/`rejectStuck` notes at lines 231–240. |
| #9600 | There is no cmd/gc syscall-half exemption for the six listed files. gc-osc7501 currently builds/releases for Linux and Darwin. Link C2 once open. | `windowsGapPackages`, `windowsGapProblems`, the source build constraint in `cmd/gc-osc7501/main.go`, and `.goreleaser.yml`. |
| #8571 | Skipping unreadable metadata while preserving the other list results intentionally matches native behavior. The absence of a skip signal is a separate P3 observability follow-up. | `internal/beads/exec/exec.go:parseBeadList`; corresponding continues in `native_dolt_store_exact_batch.go` and `native_dolt_store_read_roles.go`. Searches for existing unparseable/malformed/skipped-metadata scopes found no duplicate; #9385's field-fidelity record is distinct. |
| #9607 | Live worker create/resume, controller template resolution and API creation/resume carry `OperatorEnv`; the similarly named legacy CLI helper has no production caller. The k8s sentinel test already builds a real Pod. | `worker_handle.go` lines 342/823; `template_resolve.go` line 1035; API `withOperatorEnv` call sites and `session_operator_env_test.go`; `TestHostContextSentinelChainAtK8sEdge` calls `buildHostEnvPod4a`, which calls `buildPod`. No new pod run is claimed. |
| #9508 | Ignoring TMPDIR is deliberate so initializers of one database share the lock path. The override works where a shared writable path is available; isolated mount namespaces without one remain a documented limit. | The provider script's `GC_DOLT_INIT_LOCK_DIR` header/default, CHANGELOG and troubleshooting lock table. No server-side lock is claimed. |
| #9513 | The current common matcher still recognizes Dolt's committed-transaction phrase with or without numeric decorations, plus explicit MySQL/SQLSTATE forms. Bare generic text was intentionally removed. | `deleteSessionBeadAfterClose` delegates to `beads.IsRetryableConflict`; `isNativeDoltSerializationConflict` and `TestIsRetryableConflictContract` enumerate the cases. Do not claim a live survey of all bd versions or that no real error could lose all specific markers. |
| #9278 | Local-only preflight and refusal before writes are intentional. It checks `origin/<ref>` and the literal local ref, without fetching. Fetch the intended remote ref explicitly and retry. | `internal/git/worktree_ops.go:BaseRefMissing`, documented as never fetching; its tests and the sling adapter. |
| #9518 | Claude-layout lookup remains by session key/workdir, including blank/auto provider shapes. Missing transcripts still fail open; this is not an exhaustive guarantee that every real Claude task is discoverable. | `worker/handle_history.go:claudeLayoutTranscript`, `subagent_guard.go`, and discovery tests for all provider/key shapes and no-transcript behavior. |
| #8723 | Zero-exit stderr deliberately fails the local cache reader because diagnostics can mean incomplete porcelain/hash output. Network fetch/clone use a different runner. Tag the actual author pipeline. | `config.RunRepoCacheGit` and `packman.defaultRunGit`; `TestValidateLockedRemoteCacheGitStderrFailsClosed`, including its real-Git unsearchable-directory case. Actual author of commit `3113d0e10d1efcacf64d4fa6dea3da653d62b578` verified as `gascity-eddie[bot]`. Keep test source and any fresh executed evidence distinct. |
| #9520 | The zero store causes enqueue to open its own configured nudges-class store, so relocation is honored rather than writing to the work or rig store. | `nudge_file_queue.go:enqueueQueuedNudgeWithStoreAndClock` → `openOwnedNudgeBeadStore` → `openNudgeBeadStoreOwned` → `cliStores(cityPath, store).Nudges()`. The relocated-class regression explicitly checks shadow placement. |
| #8545 | The isolated filter's zero-ID observation is valid, but the current caller exits on an empty SQL batch before invoking bd delete, so that case does not reach this filter. | `internal/bootstrap/packs/core/assets/scripts/reaper.sh` lines 1649–1657: `BATCH_COUNT` positive guard precedes delete. Preserve the distinction between a filter limitation and a reachable current-path failure. |

There are ten recent question threads plus one older, explicitly included
report. Eight recent replies and the older report can be answered independently
of the fixes. Two replies wait for real PR links. This explains the count without
dropping either the approved ten or the older item.

## Verified replies posted

Eight recent reply-only threads and the older #8545 report now have maintainer
answers. Each comment was GET-read back from GitHub and checked for author
`quad341`, target and exact draft body (trailing newline normalized).

| PR | Verified reply |
| --- | --- |
| #8571 | [Comment 7260052630](https://github.com/gastownhall/gascity/pull/8571#issuecomment-7260052630) |
| #9607 | [Comment 7260053301](https://github.com/gastownhall/gascity/pull/9607#issuecomment-7260053301) |
| #9508 | [Comment 7260053928](https://github.com/gastownhall/gascity/pull/9508#issuecomment-7260053928) |
| #9513 | [Comment 7260054508](https://github.com/gastownhall/gascity/pull/9513#issuecomment-7260054508) |
| #9278 | [Comment 7260055172](https://github.com/gastownhall/gascity/pull/9278#issuecomment-7260055172) |
| #9518 | [Comment 7260055909](https://github.com/gastownhall/gascity/pull/9518#issuecomment-7260055909) |
| #8723 | [Comment 7260056813](https://github.com/gastownhall/gascity/pull/8723#issuecomment-7260056813) |
| #9520 | [Comment 7260057475](https://github.com/gastownhall/gascity/pull/9520#issuecomment-7260057475) |
| #8545 | [Comment 7260058165](https://github.com/gastownhall/gascity/pull/8545#issuecomment-7260058165) |

#8599 and #9600 remain pending the actual fix PR URLs. They were not answered
with a promised or fabricated link. The repo-cache evidence run also reported
named PASS for the parent test, both stub cases and the real-Git unsearchable-
directory case, without a skip; its log is under the root's city artifact
directory.

## Verification and receipts

Public comments cite immutable source permalinks at the pinned main SHA and
existing tests where they settle the question. They stay short and respectful.
They do not claim tests passed unless a fresh result was actually inspected;
the conflict-matcher answer does not claim a live bd/Dolt run.

For every public post, capture the URL/ID GitHub emits, then GET that comment
from the API and check its author, target issue and exact body. Persist verified
receipts on the root. A failed or ambiguous post is diagnosed from the current
thread before retrying, so a lost command response does not become a duplicate.
If a new reply appears during the pre-post check, stop and reassess that thread.

The doc/comment fixes use the existing gates and active hooks, with no invented
test or policy growth for a prose-only correction. Complexity means zero growth
against the pinned base under the shared rule, not merely a stale-baseline
command exit; the feature never edits the complexity baseline.

PM commits and pushes this internal plan on its own root branch and verifies
the exact remote SHA and clean tracked path. After the independent replies and
child handoffs are verified, release the root open/unassigned/unrouted as a
`parent-record` with the two PR-link replies named as remaining work. Do not
close the operator goal on a pushed build or a planned PR. Return it when the
actual fix PRs exist, post or reconcile the two link replies, then report the
verified reply URLs and open PRs to mayor before closing. The optional P3 ruling
does not delay that completion, and no current review or merge verdict is part
of this task.
