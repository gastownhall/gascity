//go:build integration

package boxchannel

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/gastownhall/gascity/internal/testutil"
)

type facadeTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *facadeTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *facadeTestClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestHubFacadeDispatcherRetentionIsLazyAndBounded(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	clock := &facadeTestClock{now: time.Unix(1000, 0)}
	rig := newFacadeRigWithClock(t, func(cfg *HubConfig) { cfg.Meter = provider.Meter("facade-retention") }, clock)
	_, a, _, _, _ := authFixture(t)
	peerA := rig.handshake(t, a)
	rig.ready(t, a, peerA)
	// A pending command supplies an observable disconnect barrier: its
	// unavailable result follows the core's registry removal/dispatcher loss.
	disconnect := func(message hello, peer *websocket.Conn) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"disconnect-barrier"}, nil)
			done <- err
		}()
		frame, err := readPeerControl(peer)
		if err != nil || frame.Request == nil {
			t.Fatalf("disconnect barrier = %+v, %v", frame, err)
		}
		_ = peer.Close()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "unavailable") {
				t.Fatalf("disconnect did not fail its pending call: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("disconnect never released the pending caller")
		}
	}
	connect := func(session string) (*websocket.Conn, hello) {
		t.Helper()
		message := a
		message.Session = session
		peer := rig.handshake(t, message)
		rig.ready(t, message, peer)
		return peer, message
	}
	disconnect(a, peerA)
	peerB, b := connect("live-b") // First observes A absent; starts retention.
	// Keep B's call pending across every sweep. Neither a live dispatcher nor
	// an in-flight operation may be pruned at A's retention boundary.
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := rig.hub.Exec(ctx, b.Session, b.LaunchID, []string{"still-b"}, nil)
		done <- err
	}()
	frame, err := readPeerControl(peerB)
	if err != nil || frame.Request == nil {
		t.Fatalf("live B did not receive its pending operation: %+v, %v", frame, err)
	}
	clock.advance(2*rig.config.ReconnectMax - time.Nanosecond)
	_, _ = connect("before-retention-boundary")
	peerA, _ = connect(a.Session)
	if got := channelMetricValue(t, reader, "gc.runtime_channel.reconnects"); got != 1 {
		t.Fatalf("A before twice ReconnectMax lost its dispatcher: reconnects=%d", got)
	}
	disconnect(a, peerA)
	_, _ = connect("observe-second-disconnect")
	clock.advance(2 * rig.config.ReconnectMax)
	_, _ = connect("at-retention-boundary")
	_, _ = connect(a.Session)
	if got := channelMetricValue(t, reader, "gc.runtime_channel.reconnects"); got != 1 {
		t.Fatalf("A after twice ReconnectMax retained its dispatcher: reconnects=%d", got)
	}
	// Complete the original call through the original connection.
	answer := response{ID: frame.Request.ID}
	if err := writePeerControl(peerB, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("live B could not finish after pruning A")
	}
}

func TestHubFacadeAppliesConfiguredInflightLimit(t *testing.T) {
	rig := newFacadeRig(t, func(cfg *HubConfig) { cfg.MaxInflight = 1 })
	_, message, _, _, _ := authFixture(t)
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	pending := make(chan error, 1)
	go func() {
		_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"one"}, nil)
		pending <- err
	}()
	frame, err := readPeerControl(peer)
	if err != nil || frame.Request == nil {
		t.Fatalf("first in-flight exec = %+v, %v", frame, err)
	}
	if _, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"must-not-send"}, nil); err == nil || !strings.Contains(err.Error(), "overloaded") || ctx.Err() != nil {
		t.Fatalf("cap+1 call waited or ignored MaxInflight=1: %v", err)
	}
	answer := response{ID: frame.Request.ID}
	if err := writePeerControl(peer, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-pending:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("overload refusal lost the admitted call")
	}
	go func() {
		_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"barrier"}, nil)
		pending <- err
	}()
	frame, err = readPeerControl(peer)
	if err != nil || frame.Request == nil || len(frame.Request.Args.Argv) != 1 || frame.Request.Args.Argv[0] != "barrier" {
		t.Fatalf("locally overloaded call reached the wire: %+v, %v", frame, err)
	}
	answer.ID = frame.Request.ID
	if err := writePeerControl(peer, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-pending:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("completed exec did not release its in-flight slot")
	}
}

func TestHubFacadeExecTimesOutOnALiveBoxThatNeverAnswers(t *testing.T) {
	rig := newFacadeRig(t, func(cfg *HubConfig) {
		cfg.ExecDeadline, cfg.CancelGrace = 50*time.Millisecond, 10*time.Millisecond
	})
	_, message, _, _, _ := authFixture(t)
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	limit := rig.config.hubExecDeadline()
	if err := peer.SetReadDeadline(time.Now().Add(limit + testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := rig.hub.Exec(t.Context(), message.Session, message.LaunchID, []string{"never-answered"}, nil)
		done <- err
	}()
	sent, err := readPeerControl(peer)
	if err != nil || sent.Request == nil {
		t.Fatalf("exec did not reach the box: %+v, %v", sent, err)
	}
	// Reading on keeps the peer answering pings, so the connection stays live.
	canceled, err := readPeerControl(peer)
	if err != nil || canceled.Cancel == nil || canceled.Cancel.ID != sent.Request.ID {
		t.Fatalf("hub deadline did not cancel the exec on the box: %+v, %v", canceled, err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), string(failureTimeout)) {
			t.Fatalf("unanswered exec = %v, want class timeout", err)
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Fatalf("hub deadline was reported as the caller's own end: %v", err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("unanswered exec never returned on a long-lived context")
	}
}
