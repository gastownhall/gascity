//go:build integration

package boxchannel

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

// TestAdmissionSyncGatePrecedesPodVerification crosses the real hub rather
// than asking the bare pod verifier to enforce the informer's sync gate.
func TestAdmissionSyncGatePrecedesPodVerification(t *testing.T) {
	for _, state := range []string{"cold", "unsynced", "stopped after sync"} {
		t.Run(state, func(t *testing.T) {
			rig := newPreAuthRig(t, time.Minute, 4)
			handler := rig.server.Config.Handler.(*hub)
			var synced atomic.Bool
			handler.auth.synced = synced.Load
			if state == "stopped after sync" {
				synced.Store(true)
				rig.completeHandshake(t, rig.mustDial(t), rig.message)
				synced.Store(false)
			}
			verified, registered := rig.verified.Load(), rig.registrations.Load()
			connection := rig.mustDial(t)
			if err := writePeerControl(connection, controlFrame{Hello: &rig.message}); err != nil {
				t.Fatal(err)
			}
			if close := awaitClose(t, connection); close.Code != websocket.ClosePolicyViolation || close.Text != "" {
				t.Fatalf("%s admission close = %#v; want generic 1008", state, close)
			}
			rig.awaitNoSlots(t, "sync refusal")
			if rig.verified.Load() != verified || rig.registrations.Load() != registered {
				t.Fatal("unusable informer reached the verifier or registered a peer")
			}
			if got := rig.failures(t, "pod_cache_unsynced"); got != 1 {
				t.Errorf("sync failure metric = %d, want one", got)
			}
		})
	}
}

// TestAdmissionVerifierFailureClassAndNoRetry separates stale identity from
// failed API reads without exposing the distinction in the websocket close.
func TestAdmissionVerifierFailureClassAndNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name, class string
		err         error
	}{
		{name: "stale identity", class: "stale_launch"},
		{name: "API error", class: "pod_verifier_error", err: errors.New("injected API refusal")},
		{name: "canceled GET", class: "pod_verifier_error", err: context.Canceled},
		{name: "expired GET", class: "pod_verifier_error", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newPreAuthRig(t, time.Minute, 1)
			handler := rig.server.Config.Handler.(*hub)
			handler.auth.verify = func(context.Context, string, string, string) (bool, error) {
				rig.verified.Add(1)
				return false, tc.err
			}
			connection := rig.mustDial(t)
			if err := writePeerControl(connection, controlFrame{Hello: &rig.message}); err != nil {
				t.Fatal(err)
			}
			if close := awaitClose(t, connection); close.Code != websocket.ClosePolicyViolation || close.Text != "" {
				t.Fatalf("verifier refusal = %#v; want generic 1008", close)
			}
			rig.awaitNoSlots(t, "verifier refusal")
			if rig.verified.Load() != 1 || rig.registrations.Load() != 0 {
				t.Fatalf("verification=%d registration=%d; want one read, no retry, no registration", rig.verified.Load(), rig.registrations.Load())
			}
			if got := rig.failures(t, tc.class); got != 1 {
				t.Errorf("%s failures = %d, want one", tc.class, got)
			}
		})
	}
}

// TestAdmissionSecondHelloDoesNotReverify pins the order check ahead of the
// verifier: one connection can consume at most one hello GET.
func TestAdmissionSecondHelloDoesNotReverify(t *testing.T) {
	rig := newPreAuthRig(t, time.Minute, 1)
	connection := rig.mustDial(t)
	if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	if err := writePeerControl(connection, controlFrame{Hello: &rig.message}); err != nil {
		t.Fatal(err)
	}
	challenge, err := readPeerControl(connection)
	if err != nil || challenge.HubProof == nil {
		t.Fatalf("first hello challenge = %+v, %v", challenge, err)
	}
	if err := writePeerControl(connection, controlFrame{Hello: &rig.message}); err != nil {
		t.Fatal(err)
	}
	if close := awaitClose(t, connection); close.Code != websocket.ClosePolicyViolation {
		t.Fatalf("second hello close = %#v, want 1008", close)
	}
	rig.awaitNoSlots(t, "second hello")
	if rig.verified.Load() != 1 || rig.registrations.Load() != 0 || rig.failures(t, failureClassOrder) != 1 {
		t.Fatal("second hello retried verification, registered, or missed its order failure")
	}
}

// TestAdmissionStaleLaunchCannotResetCurrentDispatcher tests C18's registry
// side through two real TLS peers. The k8s verifier matrix separately owns the
// stale-positive informer/direct-GET split. The facade's WaitReady/Exec
// composition remains a separate provider-suite obligation.
func TestAdmissionStaleLaunchCannotResetCurrentDispatcher(t *testing.T) {
	rig := newPreAuthRig(t, time.Minute, 4)
	handler := rig.server.Config.Handler.(*hub)
	current := rig.message
	current.LaunchID, current.PodUID = strings.Repeat("ab", 16), "replacement-uid"
	handler.auth.verify = func(_ context.Context, name, uid, launch string) (bool, error) {
		rig.verified.Add(1)
		return name == current.PodName && uid == current.PodUID && launch == current.LaunchID, nil
	}
	declarations := make(chan struct{}, 4)
	handler.auth.onData = func(controlFrame) { declarations <- struct{}{} }
	dispatch := &dispatcher{metrics: handler.auth.metrics, maxInflight: 4}
	handler.dispatcher = func(string) *dispatcher { return dispatch }
	key, err := deriveLaunchKey(vectorBytes(t, rig.vector.Master), current.Session, current.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	currentRig := *rig
	currentRig.vector.Key = hex.EncodeToString(key)
	connection := currentRig.mustDial(t)
	currentRig.completeHandshake(t, connection, current)
	answer := responseFrameForNegotiation(protocolRequestID)
	if err := writePeerControl(connection, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	select {
	case <-declarations:
	case <-ctx.Done():
		t.Fatal("current connection did not declare proc.exec")
	}
	registered, err := handler.registry.lookup(current.Session, current.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	dispatch.mu.Lock()
	generation := dispatch.generation
	dispatch.mu.Unlock()
	done := make(chan execOutcome, 1)
	go func() {
		result, err := dispatch.exec(ctx, execArgs{Argv: []string{"held-on-current-box"}})
		done <- execOutcome{result: result, err: err}
	}()
	request, err := readPeerControl(connection)
	if err != nil || request.Request == nil || request.Request.Op != "exec" {
		t.Fatalf("current box did not receive its pending exec: %+v, %v", request, err)
	}
	stale := rig.mustDial(t)
	if err := writePeerControl(stale, controlFrame{Hello: &rig.message}); err != nil {
		t.Fatal(err)
	}
	if close := awaitClose(t, stale); close.Code != websocket.ClosePolicyViolation {
		t.Fatalf("stale launch close = %#v, want 1008", close)
	}
	rig.awaitNoSlots(t, "stale launch beside current box")
	if got, err := handler.registry.lookup(current.Session, current.LaunchID); err != nil || got != registered {
		t.Fatal("stale hello replaced the current registered connection")
	}
	if _, err := handler.registry.lookup(current.Session, rig.message.LaunchID); err == nil {
		t.Fatal("stale launch was registered")
	}
	dispatch.mu.Lock()
	reset, pending := dispatch.generation != generation, len(dispatch.pending)
	dispatch.mu.Unlock()
	if reset || pending != 1 || rig.verified.Load() != 2 || rig.registrations.Load() != 1 {
		t.Fatalf("stale hello reset=%t pending=%d verification=%d registration=%d", reset, pending, rig.verified.Load(), rig.registrations.Load())
	}
	if rig.failures(t, "stale_launch") != 1 || channelMetricValue(t, rig.reader, "gc.runtime_channel.stale_launch") != 1 {
		t.Fatal("stale hello did not record exactly one stale-launch failure")
	}
	response := response{ID: request.Request.ID, Out: []byte("current box result")}
	if err := writePeerControl(connection, controlFrame{Response: &response}); err != nil {
		t.Fatal(err)
	}
	select {
	case outcome := <-done:
		if outcome.err != nil || string(outcome.result.Out) != "current box result" {
			t.Fatalf("stale hello failed current in-flight exec: %+v", outcome)
		}
	case <-ctx.Done():
		t.Fatal("current in-flight exec did not finish")
	}
}
