# Plan: Preserve input and queued nudges when activity is unreadable

- Work and architecture authority: `ga-bvzvafv1`
- Class: bounded correction; priority: P4
- Date: 2027-01-01
- Architect inspection: `613568b77c3a7aa957599f36fb8c49be756c4225`
- Implementation base: current `origin/main`, recorded when work begins
- Plan branch: `docs/ga-bvzvafv1-activity-liveness-plan`

An unreadable activity clock must not prevent an otherwise running session
from accepting input merely because configuration prohibits starting it.
Sling must retain one courtesy nudge when observation of its pool instances
fails, and describe that uncertainty accurately.

The architect's findings are from source reading. Neither a production
incident nor a test reproduction is established. The ruling on the work
bead controls the correction, validation and accepted residuals.

## One scope on the existing bead

`ga-bvzvafv1` remains the single test-first implementation work item:

```text
PM packaging -> validator (needs-tests) -> SAME bead builder (ready-to-build)
```

PM commits and verifies this plan, then releases its claim and hands the
existing bead to the validator. PM does not close the implementation bead
or create a separate test, build or landing-witness record. This preserves
the architect's explicit one-build contract.

No prerequisite landing is required. The current main already has the
whole-observation failure at the affected callers, and another provider
already returns the unavailable error. The accepted activity change
`613568b77c3a7aa957599f36fb8c49be756c4225`, review `ga-461zrfk0` and
publisher `ga-cn0u2aj5` remain separate and nonblocking. Their records and
source are not amended or reopened.

## Acceptance

| Boundary | Required behavior | Required evidence |
|---|---|---|
| Worker start refusal, running runtime, unreadable activity | `Start`, `Attach`, `Message` and `Nudge` reach the running session without calling `Provider.Start` | Assertion-level RED on the chosen main base, then named GREEN through real worker entrypoints |
| Start and restart permission controls | A stopped runtime and an unanswered liveness probe remain refused; interrupt-now and interrupt-with-restart remain refused; no runtime is started | Named controls, including the live runtime remaining running |
| Fixed-agent sling observation failure | Exactly one nudge is queued and the controller is poked; no direct input is typed | Queue count, direct-delivery and poke assertions |
| Pool sling observation failure | An observed-running instance wins; otherwise the first instance with a non-session-not-found observation error receives the queue-and-poke path | Error-only pool and mixed running/error controls; at most one nudge per sling |
| Observation diagnostics | Neither affected path calls an unobservable session asleep or absent; stderr reports the observation failure with its error | Captured output assertions; cleanly not-running behavior retained |
| Session contract | The new worker regression is named in the `SESSION-START-029` coverage cell | Requirement and owning boundary documentation reviewed with the implementation |

The test fixture must distinguish known running liveness from unavailable
activity. Use a narrow fake wrapper or extension as permitted by the
architect; a fake that makes every read fail does not prove this split.
Preserve session-not-found handling, instance search order, pending
interactions and existing no-double-delivery controls.

## Build contract

The worker's `startCommand` refusal branch asks for liveness alone through
a session-manager method. The ruling fixes the underlying error-bearing
liveness read, provider, session name and process names; the builder names
the method. It performs no activity read or attach probe. Running permits
reuse without starting; missing session name/provider, not running and
unanswered liveness retain refusal.

Keep `restartCommand`, `ObserveRuntimeForInfo`, both `LiveObservation`
methods, refusal setters and permission settings unchanged. The existing
worker/session boundary remains in force. A general observation-policy
change is outside this scope.

For the fixed-agent sling path, retaining queue plus poke is the accepted
delivery policy. For instance expansion, search for an observed-running
instance first across the existing store passes. Only if none is found,
pass the first instance with a non-session-not-found observation error to
the existing queue-and-poke path. Send at most one nudge. Preserve the
behavior when every instance is cleanly observed not running.

Only the two affected diagnostic branches change their claims about
uncertain liveness. This plan commissions no dispatcher, poller, retry,
retention, configuration, provider-interface or runtime-policy redesign.

## Validation and normal handoff

The validator records genuine assertion-level RED against its actual main
base and passes this same bead, with the full Build contract, to the
builder. The builder records immutable GREEN source, commands, named test
results and the unchanged controls. A compile error, skipped test or empty
filter is insufficient.

Required owning targets are:

```bash
bazel test //internal/worker:worker_test //internal/session:session_test //cmd/gc:gc_test
```

For named evidence, add `--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all`
and inspect each new test's `--- PASS` line. Run `make check`, active hooks
and the affected integration/acceptance tiers required by `TESTING.md`.
Regenerate BUILD files after file/import changes. The implementation must
keep the worker-boundary and typed-store guards; added resources follow
the repository's test policy.

Complexity acceptance is zero growth against the exact pinned merge/gate
base. If that base passes `make complexity-check`, the canonical merge
must pass. Otherwise retain base and merge output with no worse row, and
`COMPLEXITY_BASE_REF=<exact-base> make complexity-diff` must report no
new/regressed row or deleted function that still exists. A failed
measurement is no evidence. Never edit `engdocs/complexity-baseline.json`.

Normal build admission, review, source and publication rules apply. Routing
to validation does not admit a build or reserve capacity. Keep historical
admission, read-back route and fresh target claimability as separate
receipts. A refusal authorizes no workaround or replacement scope.

## Accepted limits

- Unreadable activity continues to hold queued-nudge delivery. The
  supervisor dispatcher can deliver after observation recovers. The
  session poller may stop after five minutes of observation failures;
  the item then waits for a later poller or the session's hook drain.
  Existing 24-hour expiry still applies and work remains routed.
- An unanswered liveness probe continues to refuse input to a session
  whose starts are prohibited, using the existing refusal diagnostic.
- `gc session nudge` and mail nudge-notify retain their general
  observation hold and may fail without queuing. They are not repaired
  by the worker refusal-branch correction.
- The conversation-lane route, hook drain and live Kubernetes runtime
  were not traced or exercised by this ruling. Do not claim their
  repair or verification from the caller tests.

No live cluster, provider session, management-city data or service
lifecycle operation is commissioned. PM writes only this internal plan
and bead requirements; runtime behavior and test authoring remain with
the downstream roles.

Tracker import is a no-op: no tracker skill or `tracker-to-beads` helper
is installed in this scope. No tracker-sync manifest changes are needed.
