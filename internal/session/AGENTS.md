# Session Module

Read `REQUIREMENTS.md` before changing session behavior, tests, or callers that
depend on session lifecycle semantics. Read `PLAN.md` before changing session
ownership boundaries, deciders, command APIs, events, or extraction sequencing.
(`DESIGN.md` is the long-form architecture document; it has not landed yet and
is iterating under design-review bead `ga-unpr2y`.)

## Purpose

`internal/session` owns the session primitive: start, stop, prompt, observe,
identify, and project provider-backed sessions. Session state is bead-backed;
runtime state is observed through providers; work must survive session churn.

## Reconcile Rule

When code, tests, or docs disagree with `REQUIREMENTS.md`, do not silently pick
one. Reconcile them in the same change:

- If the requirement is right, update code and add or adjust tests.
- If current behavior is right, update `REQUIREMENTS.md` and cite proof.
- If the mismatch is ambiguous, stop and ask for the product rule.

New session behavior needs at least one scenario row in `REQUIREMENTS.md` with
evidence from tests, source, an issue, or a commit.

## Boundaries

- Use `ProjectLifecycle` and lifecycle helper APIs for read-side decisions.
- Inside `internal/session`, lifecycle transition/patch helpers may build
  mutations. Outside `internal/session`, call session-owned command APIs instead
  of applying patch maps or writing lifecycle metadata directly.
- Treat duplicated session decisions in API, CLI, worker, or runtime adapters as
  extraction candidates. Prefer moving the rule into `internal/session` and
  leaving the adapter to gather facts, execute actions, or render responses.
- Extract decisions one cluster at a time. Do not introduce a broad session
  facade before a narrow contract and tests prove it.
- Do not add production session lifecycle or identity metadata writes outside
  `internal/session`. Existing external `SetMetadata*`/bead mutation sites are
  extraction candidates unless they are tests, fixtures, or migration/doctor
  repair code.
- Keep provider-specific runtime behavior behind `internal/runtime`.
- An operator's submitted message under lane authority (message in `[ops]
  authoritative`: POST /submit and /messages, and `gc session submit`'s
  local fallback) is accepted only through `lanesubmit.Accept`
  (`internal/session/lanesubmit`); the projections keep only their answers.
  None of them previews that op, reads the op under its key, proposes it or
  resumes the session for it itself (SESSION-START-025). The one exception
  is `gc session submit` while its own config does not list message and an
  API's lane host still does (a rollback before the controller restarts):
  it answers from the API's lane op as #8399 did, until OJ-21.
- Deferred submits go through the Manager's `DeferredSubmitQueue`
  (`WithDeferredSubmitQueue`); no non-test session file touches the
  state.json nudge queue directly. Enforced by
  `TestSessionReachesTheNudgeQueueOnlyThroughDeferredSubmitQueue`.
- The v2 stop request's keys (`stop_request_keys.go`) are read by cmd/gc's
  `activeStop`, inside the reconciler, by cmd/gc's `v2SignaledUnacked`, for
  legacy's rollback guard, and by `ReadStopRequest`, for the content gate,
  whose one caller is the conversation lane's row read. `ReadStopRequest`
  takes the reading of the controller's latched mode: residue
  (`StopRequestsIgnored`) under legacy, live under v2. The controller's lane
  host reads its own latch; every reader outside the controller (the CLI's
  inline pass, the prompt hook) asks the running controller
  (`reconciler-mode` on the controller socket), never the on-disk config,
  and reads live when the mode is unknown. Only cmd/gc's
  `conversation_lane_view.go` turns a mode into a reading
  (`laneStopReading`, `controllerStopReading`); no other caller names
  `StopRequestsLive` or `StopRequestsIgnored`, and only the controller's
  lane host start, with its own latch, calls `laneStopReading`. The drain-protocol notice
  (`GateContentDrainNotice`) is exempt from `stop_requested`, as from
  `draining`, permanently, for the conversation lane's executors (the
  controller's lane host and the CLI's inline pass), which report it as
  `Probe.ContentAdmit`; the prompt hook's in-band pass admits no class, so
  it holds the notice for the lane host. The single reader, the single
  reading chooser and the key owners are guarded by
  `TestStopRequestKeysAreNewKeys` and
  `TestSessionReadsTheStopRequestOnlyInReadStopRequest`; the reader's rule
  by `TestReadStopRequestAgreesWithActiveStop`; the published mode by
  `TestQueryControllerReconcilerModeReadsTheControllersAnswer`.
- Keep production CLI session creation and lifecycle operations on the
  `internal/worker/handle.go` boundary unless root `AGENTS.md` names an active
  exception.
- Do not make ordinary config names or `template:<name>` values act like live
  session targets.

## Startup Fencing Pitfalls

- `Store.Tx` groups rollback writes but cannot read, so it does not fence a
  stale creating snapshot against completion. `WithPendingCreateRollback` and
  `CommitStartedIfCurrent` share `WithSessionMutationLock` with incarnation
  allocation. Keep the fresh read and write inside that lock; provider calls
  and retired-session cleanup stay outside. This is an in-process fence, not
  protection against arbitrary external bead writers.
- A bounded pre-PreWake liveness result can be unanswered while the old runtime
  is still alive. Preserve that marker even without a persisted row or PreWake
  undo, so a later no-start result remains store-only; without the PreWake
  snapshot there is no T1 state to restore. Positive attribution (reuse,
  existing-initializing or collision) keeps its full prior-identity restore on
  legacy stores without conditional writes, guarded by `HeldAt`, `HoldsMeta`
  and the attempted/current input-fence comparisons. Only the new T1 restore,
  after unanswered pre-PreWake liveness and an unavailable start-boundary
  result with an Unknown witness, requires a conditional-write-backed runtime
  lease on the write. If that conditional writer is unavailable, restore the
  lifecycle fields and clear the in-flight marker while retaining the minted
  identity. The held runtime-name lease excludes another supported starter
  from creating a runtime with the minted identity before a strict T1 restore.
  Roll back only this attempt's restart marker for completed store-only or
  unanswered results and safe T1 restores, and only while the reset generation
  captured with the attempt is still current. Preserve newer restart and
  progress observations. Apply the local undo even when the row is closed or
  the runtime-name lease moved; the lease fences only the persisted delta
  write, which removes this marker and conditionally restores `last_restart`.
  Skip that write on a closed row, moved lease or newer reset generation, and
  keep the local undo; log unexpected store failures and exhausted
  conditional-write retries when the undo patch was still needed. A positive
  current-identity match blocks T1 restoration even if an earlier read matched
  T1. Cancellation after preparation but before sync start or async enqueue
  uses the store-only never-launched cleanup for each prepared item, undoing
  its breaker delta and PreWake state without provider calls; release its async
  slot and tracker entry there too. `abandoned`
  means the wave stopped waiting for a result (or did not launch it); caller
  cancellation does not relabel a completed result the wave received. A
  launched call the wave stopped waiting for before it completed may have
  reached Provider.Start, so retain its attempted identity and breaker entry.
- A planner start takes its runtime-name lease before preparation. Its caller
  must size the lease for the preparation allowance plus the full start-wave
  deadline. The planner reserves the default 60-second preparation allowance
  (or a larger explicit budget) once across batches of at most three starts;
  its cumulative meter defers later candidates but does not interrupt the
  candidate currently being prepared, whose liveness and identity probes have
  their own three-second bounds;
  the lease TTL also includes the wave slack and compensates for
  `SafeUntil`'s clock-skew subtraction so the normal runtime-lease margin
  remains after that bounded window. Keep `RuntimeLeaseTTL`'s generic
  startup-window semantics unchanged.
- The mutation lock's acquire can be timed. `WithSessionMutationLockContext`
  tries the lock first, then waits no longer than its context; a wait that
  ends with the lock still held returns `ErrSessionMutationBusy` (wrapping the
  context's error). A busy result means `fn` never ran and never will, so the
  caller may retry the whole operation. The context bounds only the wait, not
  `fn`. `CommitStartedIfCurrent`, `WithPendingCreateRollback`,
  `RollbackPendingCreateAtomically` (and the `...Under` variants of the first
  and third) take it as their first parameter. A `Manager` or `Store` method that takes a lock-bounding
  `ctx` puts it first and says in its doc comment what it bounds; do not add a
  parallel `...Ctx` variant.
- The reconciler's advisory heal (`ApplyPatchIfLifecycleUnchanged`) decides
  from its tick snapshot. Without conditional writes its re-check fences
  nothing unless the check and the write share the row's mutation lock with the
  in-process operator verbs, so it runs both inside that lock, tried through
  `WithSessionMutationLockContext` with an already-done context: a free lock is
  taken, a held one makes the heal skip (write nothing, `(false, nil)`) without
  waiting. Never make it wait, since `Manager.Suspend` holds the lock through
  the provider stop. Another process's writer (the CLI's managed
  `gc session suspend` takes no mutation lock) is fenced only by a conditional
  writer. `ApplyPatchIfLifecycleUnchangedUnder` runs under a caller-held lock
  and must not take it again (ga-axgaemw).
- `testing/synctest.Wait` does not consider `sync.Mutex.Lock` durably blocked.
  A test that pauses a lock holder on a channel and waits for a competing
  mutex waiter will hang. The context-aware waiter is durably blocked, since
  the lock is a channel, so it can be driven under `synctest` with a
  `context.WithTimeout`. `store_start_fence_test.go` checks the shared lock
  directly at both read and write boundaries instead of relying on timing.
- `awake` is not proof that creation completed: the reconciler can heal a
  running, still-claimed creation to awake before provider Start returns
  (issue #6104 / PR #6105). Rollback must allow that state when its claim and
  identity remain current; active or a cleared claim still blocks rollback.
- A final atomic start commit may reject after the async refresh succeeded.
  Propagate that stale verdict to the provider-aware caller and clean up using
  the attempted identity outside the mutation lock. Persistence failure alone
  must not trigger runtime cleanup.

## Runtime Lease Ownership When a Commit Is Bounded

- A bounded commit phase (`commitAsyncStartBounded`, SESSION-RUNTIME-035) means
  the goroutine that holds the start slot is not the one that finishes the
  commit. One word (`commitHandoff`: waiter-owned, closure-owned, abandoned,
  compare-and-swap only) decides who ends the start's runtime lease. The commit
  closure claims it first and releases it when it returns; the waiter, after the
  bound, abandons it only if the closure never claimed it.
- The waiter makes no store call, so it never calls `RuntimeLease.Release` (that
  reads and writes the row) or the lease-watch stop (that waits for a read in
  flight). It calls `RuntimeLease.Abandon`: no store call, the name's flock
  dropped, the record left to lapse.
- Do not "simplify" the compare-and-swap away. `HoldsMeta` ignores the lease's
  released flag, so after `Abandon` the record on the row still names the lease
  and a late-starting closure would commit under a flock the waiter already
  dropped. Do not change `HoldsMeta`, `CommitVerdict` or
  `StateConfirmsPendingStart` to cover for a missing hand-off.
- A test that keeps a commit hung in the same city sees the lease retained and
  the repair paths defer, except the dead-runtime stale-create rollback, which
  still clears an expired claim (the zombie's late commit is then fenced
  against the closed row; see
  `TestRepairMatrixDeadHungCommitIsRolledBackAndTheLateCommitIsFenced`). A test
  that models a departed controller runs the tick in a fresh city directory, so
  it does not share the hung commit's lock file. See
  `abandonedCommitRepairScenario`.

When a session has a persisted native conversation key and its provider family
resolves transcripts by that key (`transcript.SupportsIDLookup`),
`Manager.TranscriptPathClassified` waits for that exact transcript. Another
conversation in the same work directory is not a fallback. Nor is it for a
provider with a session-id flag whose row is `creating` without a key: that
start's conversation has no key yet. Families without `SupportsIDLookup`
(Codex, Gemini, OpenCode, MiMo, ZCode) still fall back to work-directory
discovery after a keyed miss, as does `SessionLogAdapter.DiscoverTranscript`;
see `SESSION-HISTORY-EXACT-KEY`. OpenCode and ZCode still prefer a keyed hit
(the mirrored export is named for the session key) before that fallback. The
model-usage paths in `internal/worker` resolve OpenCode by key only and never
take the fallback.

## Manual Close During Reconciliation

A desired manual entry retains a previously discovered conversation; it is not
a create request. If a close wins before synchronization refreshes the store,
leave that conversation terminal instead of recreating its alias and runtime.

## Committed conversation recovery

Use the session-owned `PreserveConversationOnRuntimeLoss` policy when healing
a lost process, and `HasStartedManualConversation` where a reaper, a wake
failure or churn would discard a conversation. A committed manual conversation
(`session_origin=manual` or the legacy manual marker, with a `session_key` and
the `started_config_hash` it started under) keeps its provider key and start
configuration through the heal, the stuck-creating, pre-boot and dead-runtime
corpse reapers, wake failure and churn; retry and quarantine accounting still
apply. A failed resume of a conversation the policy covers that has both a
`session_key` and a `started_config_hash`, always-named ones included, returns
`ErrConversationRetained` wrapping the start's own error, its pane output
redacted against the launch's environment, instead of starting fresh, so the
reconciler's resume backstop can still classify a provider refusal from its
pane text; a first start whose key was only preallocated still takes the
stale-key retry. That keeps the session manager from starting it fresh, not
the reconcilers: their wake-failure reset keeps an always-named conversation
only while their transcript probe reads it present, and clears it otherwise.
A committed manual conversation is still reset when a start is prepared if
its provider's keyed transcript is probeable and reads absent (the stale-key
clear, `session.conversation_reset{reason:stale-key}`). While it is kept, the
resume backstop (a refusal, or the third resume-shaped failure in a row) is
its only automatic reset, whatever the provider; `gc session reset` is the
explicit one.

## Legacy session pass parity

A change that adds or alters a step of the legacy session reconciler pass
names its v2 counterpart in the same pull request: an arm or effect by
function, a `v2LatchRefusals` entry in `cmd/gc/reconcile_latch.go`, or a
`parityLegacyOnly` ledger row with an owner bead
(`cmd/gc/reconcile_session_parity_ledger_test.go`). Three inventories fail the
build otherwise:

- Every registry key a legacy site writes and no built v2 site does carries
  exactly one marker: a pending v2 site on the owning bead, or an entry in
  `LegacyOnlyMarkers()` (`fields_legacy_only.go`), which is a ledger or latch
  reference, an accepted reason, or a ruling pending on a bead
  (`TestLegacyOnlyKeysAreMarked`).
- Every ledger row stays current: its legacy symbol is still declared and no
  v2 file yet holds its witness symbol, so the fix that gives the step a v2
  counterpart deletes the row (`TestParityLegacyOnlyTable`).
- Every event type a legacy-pass file emits has a v2 emitter or a cover
  (`TestLegacyPassEventsHaveACounterpart`). The scan reads `events.Event`
  literals, not events whose Type travels through a variable, and classifies by
  file, so a helper shared with other callers is not reachability-analyzed.

- **Label a site by who runs it.** `op` is a site reached from a loop that runs whatever `[daemon] session_reconciler` says: the CLI, the API, the worker boundary, the session Manager and the controller's maintenance phases. A helper that the legacy pass and the v2 pass each call from their own arm keeps its `legacy` site and gains a `v2` site on the function whose body builds the patch. A `cmd/gc` helper takes both labels, and for a `session`-package helper you label the v2 function that calls it. A v2 `Clears` site never counts as a v2 writer. `missingSites` checks only that a labelled function is declared in its file, so cite the call path in the pull request.
