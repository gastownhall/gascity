# Preserve runtime uncertainty before destructive Kubernetes actions

Plan owner: `gascity/pm`. Goal: `ga-2hc1fd2b` (bug).
Architecture: the accepted design and caller trace in that bead, sections 0–14.
Design and planning base: `a0bed95d03da007d331f3f7922113817cd5c200b` on main.
Implementation records its own current-main base; the gate pins its actual base.

An unavailable Kubernetes observation can look like a stopped, detached or idle
session when a caller reads only a bool or a zero time. A destructive caller can
then close a session, release work or restart a conversation that may still be
running. These work packages make the remaining callers preserve uncertainty
using the existing typed observation contracts.

## Existing delivery and remaining exposure

The architect traced the full wrappers, optional capabilities and mutation
guards. The six unsafe sites are U1–U6 below; a textual bool call alone is not
evidence of an unsafe path. The full guarded and safe-skip matrix remains in
architecture section 4.

| Path | Delivery | Planning state |
| --- | --- | --- |
| U1: retire through `stopRuntimeBeforeSessionBeadMutation[Info]` | Existing `ga-53cicyn6` | Reviewed, not landed |
| U2: `closeSeatIfRuntimeStopped` | Same existing delivery | Reviewed, not landed |
| U3: `reapStaleSessionBeads` | Same existing delivery | Reviewed, not landed |
| U4: `Manager.tearDownRuntimeForSuspend` | WI-2 | New test-first scope |
| U5: doctor `ZombieSessionsCheck.Run/Fix` | WI-3 | New test-first scope |
| U6: attachment/activity used by automatic drift and related actions | WI-4a and WI-4b | Two independent test-first scopes |

WI-0 already exists: source `42b560562fc3b2658868946669472cd2bbf5f8a5`,
review `ga-ajxu0bty`, deploy `ga-8snm9fb3`. The new work does not duplicate its
runtime-confirm implementation or its production call sites. Its k8s-shaped
regression coverage is WI-1, after actual landing. The separate existing
`ga-avnopz6t` covers the grace window and deferral line; its scope and budget
deferral remain independent.

Herdr requires both that common caller repair and its provider work in PR
#10082. This plan does not claim herdr, ssh or bool-only exec coverage.

## Work packages and routing

Each scope is one `needs-tests` bead. The validator authors its tests and hands
the same bead to the builder. There is no second implementation bead for the
same scope. Every child has a `discovered-from` edge to `ga-2hc1fd2b`.

| Item | Bead | Priority | Outcome | Prerequisite |
| --- | --- | --- | --- | --- |
| WI-1 | `ga-cjyltak4` | P3 | Pin the observer-only k8s shape at retire, close and reap boundaries | `ga-1kpziskc`: existing repair verified on actual main |
| WI-2 | `ga-38fh7naa` | P2 | Surface a failed suspend when liveness is unknown | None |
| WI-3 | `ga-5ezor7be` | P3 | Never classify or stop an unobservable session as a zombie | None |
| WI-4a | `ga-47thdp9h` | P2 | Preserve attachment errors through the production k8s provider | None |
| WI-4b | `ga-0srruwow` | P3 | Preserve activity errors before named-session drift restarts | None |

P2 covers automatic suspend and attachment-dependent lifecycle actions. Doctor
repair is operator-run, and the activity residual requires a narrower partial
failure after a confirmed-detached attachment read, so those remain P3. The
regression characterization follows an implementation already owned elsewhere.

`ga-1kpziskc` is a same-store condition record, labelled `gate-tracker`, with no
route, intake label, assignee or sling. PM owns an actual-main landing callback
from the existing delivery. It closes only after independently verified primary
main/squash or canonical-merge equivalence of the approved repair. Closing a
build, review or deploy bead is not that evidence. Only WI-1 depends on it.

WI-2, WI-3, WI-4a and WI-4b have no blocking edges among themselves or to F4
PR #10086. They can be built from current main before F4 lands. The mayor and
operator retain the F4 hold and merge-order decision.

## Acceptance by scope

### WI-1: observer-only regression controls

Allowed files: new `cmd/gc/session_runtime_confirm_k8s_shape_test.go` and its
generated `BUILD.bazel` entries. Production files remain outside this scope.

Use doubles that implement `ObserveLivenessWithError` without implementing
`FreshLivenessObserver`. Cover unknown, observer-running with a false bool, and
confirmed absence at the mutation helper, removed/duplicate named-session
retirement, `closeSeatIfRuntimeStopped` and `reapStaleSessionBeads`. Unknown must
not become a stopped result or permit retire, close, reap, work release or
assignee churn. Running follows the intended running path; absence preserves
existing cleanup. The reaper fixture includes held work and is past grace.

These are characterization pins on repaired main. Demonstrate discrimination
with an uncommitted mutation reverting the second confirmation to a bool-only
read: unknown and observer-running controls fail. Restore it, verify the
production diff is empty, and retain final named GREEN. Do not manufacture an
unfixed baseline or fold tests into the already reviewed repair.

Filter: `K8sShapedObserver` on `//cmd/gc:gc_test`, with test sharding disabled.
The complete proposed test names and controls are in this child's notes.

### WI-2: suspend failure and rollback

Allowed files: `internal/session/manager.go`, appended tests in
`manager_states_test.go`, and one next-free scenario in `REQUIREMENTS.md`.

Use the existing typed liveness observation before `StopForCleanup`, within
the existing suspend mutation lock. Any observer error means the runtime may
be live. Preserve running and absent behavior. Unknown plus successful stop
still suspends; unknown plus stop failure surfaces the error and restores the
existing rollback/stamp state instead of reporting stopped success.

Named RED cases are `TestSuspendRuntimeObservation_UnknownStopFailureIsNotSwallowed`
and `_ObserverRunningStopFailureSurfaces`. Unknown/stop-success and
observer-absent/stop-failure controls stay GREEN, along with the existing
best-effort cleanup and conformance tests named in the bead.

Builder verification V1 is a release requirement: establish that a cold,
never-refreshed CLI tmux cache does not systematically produce unknown for a
stopped session's suspend. An adverse or unresolved finding returns to the
architect through PM; it does not authorize a broader fix or live test.

Filter: `TestSuspendRuntimeObservation` on `//internal/session:session_test`.

### WI-3: honest doctor diagnosis and repair

Allowed files: `internal/doctor/checks.go` and `checks_test.go`.

Run and Fix share one classification using the existing typed liveness read
and each agent's actual process names. A zombie is confirmed running and
not alive with no observation error. Any error is unknown: Run reports a
warning, count and affected names; Fix records no stop for that session.
Unknown-only results cannot report healthy/no zombies.

Named RED cases cover unknown not listed, Fix skipping unknown, and all-unknown
not OK. Confirmed running/not-alive and absent controls preserve real zombie
repair and healthy no-zombie behavior. Existing bool-only controls and the
controller-running Fix guard stay unchanged.

Filter: `TestZombieSessionsCheck` on `//internal/doctor:doctor_test`.

### WI-4a: attachment error propagation

Allowed files: new k8s `attached_observe.go` and `attached_observe_test.go`,
the passthrough in `cutover.go`, generated `BUILD.bazel`, and one next-free
row in `internal/runtime/REQUIREMENTS.md`.

Implement the existing optional `AttachmentObserverWithError` contract.
List or transport failures return `ErrRuntimeUnavailable`; directly confirmed
no pod returns `ErrSessionNotFound`; confirmed non-running container and a
definitive tmux exit return detached; successful output preserves existing
attached/detached meaning. Cached negatives require direct confirmation. The
single exec uses the existing liveness-observation bound with no retry.

The eight raw observation controls and the separate
`TestSeamBackedIsAttachedWithErrorPassthrough` must discriminate unavailable
from confirmed detached. The seam test is mandatory: a raw-only method does
not reach the production callers. Builder verification V4 traces the CLI,
hybrid and auto wrappers and proves the typed error survives them.

This establishes conservative handling of unreadable attachment. It does not
establish reliable attachment visibility or change k8s's TimedOnly capability.
Existing bool `IsAttached`, `seams.go` and F4's verb contract stay outside scope.

Filters: `TestIsAttachedWithError` and, separately,
`TestSeamBackedIsAttachedWithErrorPassthrough` on
`//internal/runtime/k8s:k8s_test`.

### WI-4b: activity errors reach the destructive gate

Use architecture Option A. Allowed changes: k8s `GetLastActivity` and its doc
comment, a private `readActivity` helper, the required `cutover.go` passthrough,
new `activity_observe_test.go`, generated `BUILD.bazel`, and one next-free
runtime requirement. `rawActivity` remains a best-effort wrapper; poke's
baseline/commit behavior and callers are preserved.

Confirmed no pod stays zero/nil. Transport, nonzero tmux exit and unparseable
output return `ErrRuntimeUnavailable` without applying poke discount. Normal
read/discount behavior stays unchanged. Named RED cases cover transport,
nonzero exit and `TestSeamBackedGetLastActivityPreservesError`; the absent,
normal and existing poke controls stay GREEN.

Builder verification V2 proves a genuinely not-alive named session is not
permanently stalled by conservative activity errors. V3 re-traces every
non-test activity consumer at the actual base, including manager and worker
observations, and confirms errors are no less conservative than zero. An
unmet check returns to the architect; it does not select the gate-side
heuristic fallback.

If F4 lands first, preserve its context preamble and pass that context to
`readActivity`. The textual hunk and generated BUILD overlap are rebase
hygiene, not a dependency. No unpublished F4 symbol is required.

Filters: `TestGetLastActivity` and, separately,
`TestSeamBackedGetLastActivityPreservesError` on
`//internal/runtime/k8s:k8s_test`.

## Evidence and scope boundaries

The detailed, self-contained child notes carry the accepted architecture's
test matrix, allowed files, Build scope and reopen conditions. Validator
handoff preserves the same bead and immutable test source. New-method tests
may use compile-only scaffolding to obtain assertion RED; no hook bypass or
compile failure substitutes for that evidence.

Every focused Bazel invocation includes
`--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all`. Read the actual named PASS
lines, including subcases; a filter matching nothing is not proof. Run the
owning package and required `make check`, active hooks and generated-file gates.
Use the matching integration tier only if behavior changes; integration-config
evidence also needs default-config nogo compilation. Agents do not use
`go test`.

Complexity acceptance is **zero growth against the pinned base**. A green
base requires a green canonical merge. Otherwise retain measured base and
merge `make complexity-check` output with no worsened row, and
`COMPLEXITY_BASE_REF=<exact-base> make complexity-diff` with no new/regressed
function or deleted function still present elsewhere. Judge its measured
lines, not exit status. The full city complexity rule applies; never edit
`engdocs/complexity-baseline.json`.

Take requirement IDs from the next free row at implementation time. Existing
unmerged branches both use SESSION-RUNTIME-041; this is merge hygiene. The
resource census remains unchanged, using existing fakes and helpers. The
worker boundary and provider-specific ownership remain intact. No new
interface, primitive, deadline, resource policy, role-specific Go behavior,
generic circuit breaker or broader probe budget is part of these packages.

## Handoff and completion

PM publishes this internal plan on the dedicated
`docs/ga-2hc1fd2b-k8s-destructive-callers` branch, verifies the exact committed
path and remote SHA, and then closes the planning goal. All five children route
to the validator with `--nudge`; the landing condition itself is never slung.
Receipts distinguish admission, route, target-own claimability and actual
holding. WI-1 may be admitted and routed while unclaimable behind its condition.

The mayor receives the current exposure and independent ordering facts for
the existing F4 decision. The deployer receives the WI-1 actual-main callback
request for its existing repair. Closing this planning goal means the work
packages are defined and handed off; it claims no implementation, test result,
deployment or removal of the operator's hold. PM ran no runtime or cluster
action while preparing this plan.
