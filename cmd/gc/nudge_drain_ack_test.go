package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// A route reminder must get a visible refusal after the target acknowledges
// its drain, including the interval before the controller marks stop-pending.
func TestSessionNudgeRefusesDrainAckedGeneration(t *testing.T) {
	for _, ack := range []string{"runtime", "stop-pending", "drained"} {
		for _, mode := range []nudgeDeliveryMode{nudgeDeliveryQueue, nudgeDeliveryWaitIdle, nudgeDeliveryImmediate} {
			t.Run(ack+"/"+string(mode), func(t *testing.T) {
				f := newBusyQueuedNudgeFixture(t)
				setNudgeDrainAckForTest(t, f, ack)
				var stdout, stderr bytes.Buffer
				code := deliverSessionNudgeKeyed(f.target, f.store.Store, f.sp, "check for assigned work", mode, "", false, &stdout, &stderr)
				if code == 0 || !strings.Contains(stderr.String(), "acknowledged its drain") {
					t.Fatalf("nudge = %d, stdout=%q stderr=%q; want explicit drain refusal", code, stdout.String(), stderr.String())
				}
				if len(f.sends()) != 0 {
					t.Fatal("nudge reached the drained generation")
				}
				pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, time.Now())
				if err != nil || len(pending)+len(inFlight)+len(dead) != 0 {
					t.Fatalf("refused nudge changed queue: pending=%d inFlight=%d dead=%d err=%v", len(pending), len(inFlight), len(dead), err)
				}
			})
		}
	}
}

// The fallback must re-read the ack too: a wait-idle delivery can decide to
// queue after its initial lifecycle check, while the target drains meanwhile.
func TestSessionNudgeFallbackRefusesDrainAckedGeneration(t *testing.T) {
	f := newBusyQueuedNudgeFixture(t)
	setNudgeDrainAckForTest(t, f, "runtime")
	result, err := queueSessionNudgeWithWorker(f.target, f.store.Store, f.sp, "check for assigned work", worker.NudgeUndeliveredNoIdleBoundary)
	if err == nil || result.queued || !strings.Contains(err.Error(), "acknowledged its drain") {
		t.Fatalf("fallback = %#v, %v; want drain refusal", result, err)
	}
	pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, time.Now())
	if err != nil || len(pending)+len(inFlight)+len(dead) != 0 {
		t.Fatalf("fallback changed queue: pending=%d inFlight=%d dead=%d err=%v", len(pending), len(inFlight), len(dead), err)
	}
}

// A batch queued before the ack stays pending, uncharged, for a later
// incarnation, just like one held by a kill fence. A stale dispatch snapshot
// must not let it through after the persisted row changes.
func TestQueuedNudgeWaitsForDrainAckedGeneration(t *testing.T) {
	for _, ack := range []string{"runtime", "stop-pending", "drained"} {
		t.Run(ack, func(t *testing.T) {
			f := newBusyQueuedNudgeFixture(t)
			f.fake.Activity[f.target.sessionName] = time.Now().Add(-time.Minute)
			item := newQueuedNudgeWithOptions("worker", "check for assigned work", "session", time.Now().Add(-time.Minute), queuedNudgeOptionsFromTarget(f.target))
			f.enqueue(t, item)
			snapshot, err := loadSessionBeadSnapshot(f.store.Store)
			if err != nil {
				t.Fatal(err)
			}
			setNudgeDrainAckForTest(t, f, ack)
			delivered, err := dispatchAllQueuedNudges(f.dir, supervisorCfg(), f.store.Store, f.store.Store, f.sp, snapshot, nil)
			if err != nil || delivered != 0 || len(f.sends()) != 0 {
				t.Fatalf("dispatch = %d, %v; sends=%v; want no delivery after ack", delivered, err, f.sends())
			}
			// The legacy poller also runs independently of the supervisor.
			idle := time.Now().Add(-time.Minute)
			obs := worker.LiveObservation{Running: true, Alive: true, LastActivity: &idle}
			ok, err := tryDeliverQueuedNudgesByPoller(f.target, f.store.Store, f.store.Store, f.sp, time.Second, obs)
			if err != nil || ok || len(f.sends()) != 0 {
				t.Fatalf("poll = %v, %v; sends=%v; want no delivery after ack", ok, err, f.sends())
			}
			pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, time.Now())
			if err != nil || len(pending) != 1 || len(inFlight)+len(dead) != 0 {
				t.Fatalf("queue = %d/%d/%d, %v; want retained pending item", len(pending), len(inFlight), len(dead), err)
			}
			if pending[0].ID != item.ID || pending[0].Attempts != 0 || pending[0].DeliveryBatch != "" {
				t.Fatalf("held item was claimed or charged: %#v", pending[0])
			}
			if err := f.store.SetMetadataBatch(f.target.sessionID, map[string]string{"state": "active", "state_reason": "", "sleep_reason": ""}); err != nil {
				t.Fatal(err)
			}
			if err := f.fake.RemoveMeta(f.target.sessionName, "GC_DRAIN_ACK"); err != nil {
				t.Fatal(err)
			}
			ok, err = tryDeliverQueuedNudgesByPoller(f.target, f.store.Store, f.store.Store, f.sp, time.Second, obs)
			if err != nil || !ok || len(f.sends()) != 1 {
				t.Fatalf("delivery after ack cleared = %v, %v; sends=%v", ok, err, f.sends())
			}
		})
	}
}

func setNudgeDrainAckForTest(t *testing.T, f busyQueuedNudgeFixture, ack string) {
	t.Helper()
	var patch map[string]string
	switch ack {
	case "runtime":
		if err := f.fake.SetMeta(f.target.sessionName, "GC_DRAIN_ACK", "1"); err != nil {
			t.Fatal(err)
		}
		return
	case "stop-pending":
		patch = session.DrainAckStopPendingPatch(time.Now())
	case "drained":
		patch = session.AcknowledgeDrainPatch(time.Now(), false)
	default:
		t.Fatalf("unknown ack fixture %q", ack)
	}
	if err := f.store.SetMetadataBatch(f.target.sessionID, patch); err != nil {
		t.Fatal(err)
	}
}

func TestNudgeDrainAckReadFailureHoldsQueue(t *testing.T) {
	f := newBusyQueuedNudgeFixture(t)
	f.enqueue(t, newQueuedNudge("worker", "earlier reminder", time.Now().Add(-time.Minute)))
	before := f.queue(t)
	unavailable := errors.New("ack metadata unavailable")
	f.fake.GetMetaErrors[f.target.sessionName] = map[string]error{"GC_DRAIN_ACK": unavailable}
	if _, err := queueSessionNudgeWithWorker(f.target, f.store.Store, f.sp, "new reminder", ""); !errors.Is(err, unavailable) {
		t.Fatalf("enqueue error = %v, want ack read failure", err)
	}
	if ok, err := f.pass(); ok || !errors.Is(err, unavailable) {
		t.Fatalf("poll = %v, %v; want retained item and ack read failure", ok, err)
	}
	if len(f.sends()) != 0 || f.queue(t) != before {
		t.Fatal("unreadable ack allowed delivery or changed the queue")
	}
}

// A turn observation can race the session's ack after the batch was claimed.
// Observe the real queue boundary rather than relying on timing or read counts.
type ackDuringClaimProvider struct {
	*liveTurnProvider
	cityPath string
}

func (p *ackDuringClaimProvider) TurnRunning(name string) (bool, error) {
	state, err := nudgequeue.LoadState(p.cityPath)
	if err != nil {
		return false, err
	}
	if len(state.InFlight) > 0 {
		if err := p.SetMeta(name, "GC_DRAIN_ACK", "1"); err != nil {
			return false, err
		}
	}
	return p.liveTurnProvider.TurnRunning(name)
}

func TestQueuedNudgeRechecksDrainAckAfterClaim(t *testing.T) {
	f := newBusyQueuedNudgeFixture(t)
	f.enqueue(t, newQueuedNudge("worker", "earlier reminder", time.Now().Add(-queuedNudgeStarvedAfter-time.Second)))
	sp := &ackDuringClaimProvider{liveTurnProvider: f.sp, cityPath: f.dir}
	ok, err := tryDeliverQueuedNudgesByPoller(f.target, f.store.Store, f.store.Store, sp, time.Hour, f.obs)
	if err != nil || ok || len(f.sends()) != 0 {
		t.Fatalf("poll = %v, %v; sends=%v; want no delivery after ack during claim", ok, err, f.sends())
	}
	pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, time.Now())
	if err != nil || len(pending) != 1 || len(inFlight)+len(dead) != 0 {
		t.Fatalf("queue = %d/%d/%d, %v; want returned claim", len(pending), len(inFlight), len(dead), err)
	}
	if pending[0].DeliveryBatch == "" || pending[0].Attempts != 0 {
		t.Fatalf("item was not claimed and returned uncharged: %#v", pending[0])
	}
}

// A drained row over a runtime that is already gone is a finished drain, not
// one in progress: nothing is stopping, so a retry never succeeds (only a wake
// clears the row). The nudge queues, and wait-idle asks the controller for the
// wake, exactly as for any other stopped session.
func TestSessionNudgeToStoppedDrainedSessionQueuesAndRequestsWake(t *testing.T) {
	for _, mode := range []nudgeDeliveryMode{nudgeDeliveryQueue, nudgeDeliveryWaitIdle} {
		t.Run(string(mode), func(t *testing.T) {
			f := newBusyQueuedNudgeFixture(t)
			pokes := 0
			prevManaged, prevPoke := nudgeCityUsesManagedReconciler, nudgePokeController
			nudgeCityUsesManagedReconciler = func(cityPath string) bool { return cityPath == f.dir }
			nudgePokeController = func(string, reconcilekey.Key) error { pokes++; return nil }
			t.Cleanup(func() { nudgeCityUsesManagedReconciler, nudgePokeController = prevManaged, prevPoke })
			stopAndCompleteDrainForTest(t, f)

			var stdout, stderr bytes.Buffer
			code := deliverSessionNudgeKeyed(f.target, f.store.Store, f.sp, "check for assigned work", mode, "", false, &stdout, &stderr)
			if code != 0 || strings.Contains(stderr.String(), "acknowledged its drain") {
				t.Fatalf("nudge = %d, stdout=%q stderr=%q; want queued, not a drain refusal", code, stdout.String(), stderr.String())
			}
			pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, time.Now())
			if err != nil || len(pending) != 1 || len(inFlight)+len(dead) != 0 {
				t.Fatalf("queue = %d/%d/%d, %v; want one pending nudge", len(pending), len(inFlight), len(dead), err)
			}
			if len(f.sends()) != 0 {
				t.Fatal("nudge was typed into a stopped runtime")
			}
			if mode != nudgeDeliveryWaitIdle {
				return
			}
			row, err := f.store.Get(f.target.sessionID)
			if err != nil {
				t.Fatal(err)
			}
			if got := row.Metadata["wake_request"]; got != string(session.WakeCauseExplicit) {
				t.Fatalf("wake_request = %q, want %q", got, session.WakeCauseExplicit)
			}
			if pokes != 1 {
				t.Fatalf("controller pokes = %d, want 1", pokes)
			}
		})
	}
}

// stopAndCompleteDrainForTest leaves f's session as the reconciler leaves it
// once a drained runtime is gone: the runtime stopped and the row asleep with
// sleep_reason=drained.
func stopAndCompleteDrainForTest(t *testing.T, f busyQueuedNudgeFixture) {
	t.Helper()
	if err := f.fake.Stop(f.target.sessionName); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetMetadataBatch(f.target.sessionID, session.CompleteDrainPatch(time.Now(), "drained", false)); err != nil {
		t.Fatal(err)
	}
}

// dispatchOnlyForTest runs one supervisor dispatch pass over f's session with
// a due reminder queued. It never calls the poller itself, so what it records
// is the dispatcher's own decision.
func dispatchOnlyForTest(t *testing.T, f busyQueuedNudgeFixture) (delivered int, debug string, state nudgequeue.State, err error) {
	t.Helper()
	t.Setenv("GC_DEBUG", "1")
	f.enqueue(t, newQueuedNudgeWithOptions("worker", "check for assigned work", "session", time.Now().Add(-time.Minute), queuedNudgeOptionsFromTarget(f.target)))
	snapshot, snapErr := loadSessionBeadSnapshot(f.store.Store)
	if snapErr != nil {
		t.Fatal(snapErr)
	}
	var debugOut strings.Builder
	delivered, err = dispatchAllQueuedNudges(f.dir, supervisorCfg(), f.store.Store, f.store.Store, f.sp, snapshot, &debugOut)
	state, stateErr := nudgequeue.LoadState(f.dir)
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	return delivered, debugOut.String(), state, err
}

// The dispatcher refuses a drain-acked generation on its own read, before it
// observes the target or reaches the poller's pre-claim read: it records the
// drain-acked skip and leaves the reminder pending and unclaimed for a later
// incarnation. Without the dispatcher's read the poller still declines, which
// is why the skip reason, not the absence of a send, is what pins it.
func TestDispatchQueuedNudgesSkipsDrainAckedGeneration(t *testing.T) {
	for _, ack := range []string{"runtime", "stop-pending", "drained"} {
		t.Run(ack, func(t *testing.T) {
			f := newBusyQueuedNudgeFixture(t)
			setNudgeDrainAckForTest(t, f, ack)
			delivered, debug, state, err := dispatchOnlyForTest(t, f)
			if err != nil || delivered != 0 || len(f.sends()) != 0 {
				t.Fatalf("dispatch = %d, %v; sends=%v; want no delivery after ack", delivered, err, f.sends())
			}
			if !strings.Contains(debug, "route=skip reason=drain-acked") || !strings.Contains(debug, "session="+f.target.sessionName) {
				t.Fatalf("debug output = %q, want a drain-acked skip line for %s", debug, f.target.sessionName)
			}
			if got := state.DispatchSkips["drain-acked"]; got != 1 {
				t.Fatalf("DispatchSkips[drain-acked] = %d, want 1 (full map: %#v)", got, state.DispatchSkips)
			}
			if len(state.Pending) != 1 || len(state.InFlight)+len(state.Dead) != 0 || state.Pending[0].Attempts != 0 || state.Pending[0].DeliveryBatch != "" {
				t.Fatalf("queue = %d/%d/%d; want one pending item, unclaimed and uncharged", len(state.Pending), len(state.InFlight), len(state.Dead))
			}
		})
	}
}

// An ack the dispatcher cannot read leaves delivery unproven: the pass reports
// the error, counts the drain-ack-error skip and holds the reminder.
func TestDispatchQueuedNudgesRecordsDrainAckReadFailure(t *testing.T) {
	f := newBusyQueuedNudgeFixture(t)
	unavailable := errors.New("ack metadata unavailable")
	f.fake.GetMetaErrors[f.target.sessionName] = map[string]error{"GC_DRAIN_ACK": unavailable}
	delivered, debug, state, err := dispatchOnlyForTest(t, f)
	if !errors.Is(err, unavailable) || delivered != 0 || len(f.sends()) != 0 {
		t.Fatalf("dispatch = %d, %v; sends=%v; want the ack read failure and no delivery", delivered, err, f.sends())
	}
	if !strings.Contains(debug, "route=skip reason=drain-ack-error") || !strings.Contains(debug, unavailable.Error()) {
		t.Fatalf("debug output = %q, want a drain-ack-error skip line naming the failure", debug)
	}
	if got := state.DispatchSkips["drain-ack-error"]; got != 1 {
		t.Fatalf("DispatchSkips[drain-ack-error] = %d, want 1 (full map: %#v)", got, state.DispatchSkips)
	}
	if len(state.Pending) != 1 || len(state.InFlight)+len(state.Dead) != 0 || state.Pending[0].Attempts != 0 || state.Pending[0].DeliveryBatch != "" {
		t.Fatalf("queue = %d/%d/%d; want one pending item, unclaimed and uncharged", len(state.Pending), len(state.InFlight), len(state.Dead))
	}
}

// The dispatcher does not read a drained row over a gone runtime as an ack
// either: the target is simply not running, as for any stopped session.
func TestDispatchQueuedNudgesDoesNotTreatStoppedDrainedSessionAsAcked(t *testing.T) {
	f := newBusyQueuedNudgeFixture(t)
	stopAndCompleteDrainForTest(t, f)
	delivered, debug, state, err := dispatchOnlyForTest(t, f)
	if err != nil || delivered != 0 {
		t.Fatalf("dispatch = %d, %v; want no delivery and no error", delivered, err)
	}
	if !strings.Contains(debug, "route=skip reason=not-running") {
		t.Fatalf("debug output = %q, want a not-running skip line", debug)
	}
	if state.DispatchSkips["drain-acked"] != 0 || state.DispatchSkips["not-running"] != 1 {
		t.Fatalf("DispatchSkips = %#v, want not-running=1 and no drain-acked", state.DispatchSkips)
	}
}
