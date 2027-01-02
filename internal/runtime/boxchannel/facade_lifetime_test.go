package boxchannel

import (
	"errors"
	"math"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
)

// lifetimeTimers stands in for Hub.afterFunc: it records every timer armed and
// runs one only when a test says so.
type lifetimeTimers struct {
	mu    sync.Mutex
	armed []*lifetimeTimer
}

type lifetimeTimer struct {
	after   time.Duration
	expire  func()
	stopped atomic.Bool
}

func (l *lifetimeTimers) arm(after time.Duration, expire func()) func() {
	timer := &lifetimeTimer{after: after, expire: expire}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.armed = append(l.armed, timer)
	return func() { timer.stopped.Store(true) }
}

func (l *lifetimeTimers) all() []*lifetimeTimer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*lifetimeTimer(nil), l.armed...)
}

func (l *lifetimeTimers) only(t *testing.T) *lifetimeTimer {
	t.Helper()
	armed := l.all()
	if len(armed) != 1 {
		t.Fatalf("pre-authentication lifetime timers armed = %d, want 1", len(armed))
	}
	return armed[0]
}

func TestHubLifetimeIsThreeHandshakeDeadlines(t *testing.T) {
	for _, deadline := range []time.Duration{10 * time.Second, time.Hour} {
		_, _, timers := preAuthAcceptedTimed(t, deadline, &deadlineRecorder{})
		if got := timers.only(t).after; got != 3*deadline {
			t.Errorf("lifetime at HandshakeDeadline %s = %s, want %s", deadline, got, 3*deadline)
		}
	}
	// A deadline too long to triple must not wrap into a short or past one.
	for _, deadline := range []time.Duration{math.MaxInt64/3 + 1, math.MaxInt64} {
		_, _, timers := preAuthAcceptedTimed(t, deadline, &deadlineRecorder{})
		if got := timers.only(t).after; got < deadline {
			t.Errorf("lifetime at HandshakeDeadline %d = %d, want no less than the deadline", deadline, got)
		}
	}
}

// lifetimeExpiry runs an armed timer's callback and returns when it has.
func lifetimeExpiry(timer *lifetimeTimer) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer.expire()
	}()
	return done
}

func awaitLifetimeSignal(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestHubLifetimeExpiryAndSuccess(t *testing.T) {
	newGate := func(err error) *closeGate {
		return &closeGate{entered: make(chan struct{}), release: make(chan struct{}), err: err}
	}
	t.Run("expiry then success releases nothing early", func(t *testing.T) {
		raw := newGate(errors.New("close failed"))
		hub, conn, timers := preAuthAcceptedTimed(t, time.Second, raw)
		expired := lifetimeExpiry(timers.only(t))
		awaitLifetimeSignal(t, raw.entered, "the expiry closing the socket")
		conn.releaseSlot()
		if got := preAuthSlots(hub); got != 1 {
			t.Errorf("slots held while the expired socket is closing = %d, want 1", got)
		}
		closed := make(chan error, 1)
		go func() { closed <- conn.Close() }()
		close(raw.release)
		awaitLifetimeSignal(t, expired, "the expiry returning")
		if err := <-closed; !errors.Is(err, raw.err) {
			t.Errorf("Close = %v, want %v", err, raw.err)
		}
		if got := preAuthSlots(hub); got != 0 {
			t.Errorf("slots held after the socket closed = %d, want 0", got)
		}
		if got := raw.calls.Load(); got != 1 {
			t.Errorf("raw Close calls = %d, want 1", got)
		}
	})
	t.Run("success then expiry closes nothing", func(t *testing.T) {
		raw := newGate(nil)
		close(raw.release)
		hub, conn, timers := preAuthAcceptedTimed(t, time.Second, raw)
		timer := timers.only(t)
		conn.releaseSlot()
		if got := preAuthSlots(hub); got != 0 {
			t.Errorf("slots held after success = %d, want 0", got)
		}
		if !timer.stopped.Load() {
			t.Error("success left the lifetime timer running")
		}
		// A callback already running when success won.
		awaitLifetimeSignal(t, lifetimeExpiry(timer), "the stale expiry returning")
		if got := raw.calls.Load(); got != 0 {
			t.Errorf("a stale expiry closed an authenticated connection %d times", got)
		}
	})
	t.Run("another close stops the timer", func(t *testing.T) {
		server, client := net.Pipe()
		t.Cleanup(func() { _ = client.Close() })
		_, conn, timers := preAuthAcceptedTimed(t, time.Second, server)
		timer := timers.only(t)
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		if !timer.stopped.Load() {
			t.Error("Close left the lifetime timer running")
		}
	})
}
