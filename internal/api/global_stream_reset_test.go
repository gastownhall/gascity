package api

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/testutil"
)

// Supervisor-stream reset contract (issue #7649): a resume cursor whose
// per-city component is above that city's log head (a city recreated under
// the same name) must not silently drop the city's new events. The stream
// leads with a tagged stream_reset frame for that city — its id carrying the
// rebased composite cursor — and then delivers the city's later events.

// nextFrame returns the next non-heartbeat frame of any event name, so a test
// can assert on stream_reset frames the same way as on tagged_event frames.
func (s *liveGlobalStream) nextFrame(t *testing.T) sseTestFrame {
	t.Helper()
	deadline := time.After(testutil.GoroutineRaceTimeout)
	for {
		select {
		case frame, ok := <-s.frames:
			if !ok {
				t.Fatal("event stream ended before the expected frame")
			}
			if frame.Event == "heartbeat" {
				continue
			}
			return frame
		case <-deadline:
			t.Fatal("no frame arrived on the supervisor event stream")
			return sseTestFrame{}
		}
	}
}

func TestSupervisorGlobalEventStreamResetForCursorAheadComponent(t *testing.T) {
	cases := []struct {
		name        string
		query       string
		lastEventID string
	}{
		{name: "last_event_id", lastEventID: "alpha:50"},
		{name: "after_cursor", query: "?after_cursor=alpha:50"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alpha := newNamedFakeState(t, "alpha", events.NewFake())
			for range 2 {
				alpha.eventProv.Record(events.Event{Type: events.SessionWoke, Actor: "tester", Subject: "alpha-old"})
			}
			resolver := newDynamicCityResolver(map[string]*fakeState{"alpha": alpha})
			sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
			stream := openLiveGlobalStream(t, sm, tc.query, tc.lastEventID)

			// The reset leads the stream, before any alpha event.
			frame := stream.nextFrame(t)
			if frame.Event != "stream_reset" {
				t.Fatalf("first frame event = %q, want stream_reset; id=%q data=%s", frame.Event, frame.ID, frame.Data)
			}
			if frame.ID != "alpha:2" {
				t.Fatalf("stream_reset id = %q, want alpha:2 (the rebased component)", frame.ID)
			}
			data := decodeSSETestData(t, frame)
			want := map[string]any{
				"city":          "alpha",
				"reason":        "cursor_ahead",
				"requested_seq": float64(50),
				"resume_seq":    float64(2),
				"head_seq":      float64(2),
			}
			for key, value := range want {
				if data[key] != value {
					t.Fatalf("stream_reset %s = %v, want %v; data=%s", key, data[key], value, frame.Data)
				}
			}

			// The city's later events are delivered after the reset, not dropped.
			for i := 3; i <= 5; i++ {
				subject := "alpha-new"
				alpha.eventProv.Record(events.Event{Type: events.SessionWoke, Actor: "tester", Subject: subject})
				frame, data := stream.nextTaggedEvent(t)
				assertTaggedEvent(t, frame, data, "alpha", subject, "alpha:"+strconv.FormatUint(uint64(i), 10))
			}
		})
	}
}

// probeProvider wraps an events.Fake and pulses a channel on every watcher
// attach and every watcher close, so a test can wait for a watcher's Nth
// attach or detach as a fact instead of sleeping.
type probeProvider struct {
	*events.Fake
	watched chan struct{} // one pulse per Watch
	closed  chan struct{} // one pulse per watcher Close
}

func newProbeProvider() *probeProvider {
	return &probeProvider{
		Fake:    events.NewFake(),
		watched: make(chan struct{}, 32),
		closed:  make(chan struct{}, 32),
	}
}

func (p *probeProvider) Watch(ctx context.Context, afterSeq uint64) (events.Watcher, error) {
	inner, err := p.Fake.Watch(ctx, afterSeq)
	if err != nil {
		return nil, err
	}
	select {
	case p.watched <- struct{}{}:
	default:
	}
	return &probeWatcher{Watcher: inner, p: p}, nil
}

type probeWatcher struct {
	events.Watcher
	p    *probeProvider
	once sync.Once
}

func (w *probeWatcher) Close() error {
	err := w.Watcher.Close()
	w.once.Do(func() {
		select {
		case w.p.closed <- struct{}{}:
		default:
		}
	})
	return err
}

// waitPulses waits for n pulses on ch.
func waitPulses(t *testing.T, ch <-chan struct{}, n int, what string) {
	t.Helper()
	for range n {
		select {
		case <-ch:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Fatalf("timed out waiting for %s (pulse %d of %d)", what, n, n)
		}
	}
}

// TestSupervisorGlobalEventStreamResetForReattachedCityWithRecreatedLog pins
// the in-stream half of the reset contract: a city the stream already
// delivered to seq 10 leaves the provider set and returns with a recreated
// log whose head is below that. The remembered position cannot be honored, so
// the stream rebases the city's cursor to the new head, sends a tagged
// stream_reset before any event from the new log, and delivers the new log's
// later events instead of dropping them at the stale position.
func TestSupervisorGlobalEventStreamResetForReattachedCityWithRecreatedLog(t *testing.T) {
	prov1 := newProbeProvider()
	for range 10 {
		prov1.Record(events.Event{Type: events.SessionWoke, Actor: "tester", Subject: "alpha-old"})
	}
	alpha := newNamedFakeState(t, "alpha", prov1)
	resolver := newDynamicCityResolver(map[string]*fakeState{"alpha": alpha})
	sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
	// The stream's composite cursor knows alpha at 10.
	stream := openLiveGlobalStream(t, sm, "", "alpha:10")
	// The connect-time precheck probed the provider with its own watcher:
	// one attach and one close have already happened.
	waitPulses(t, prov1.watched, 2, "the precheck probe and the stream watcher to attach alpha")
	waitPulses(t, prov1.closed, 1, "the precheck probe's watcher to close")

	// alpha leaves the provider set; the membership sync detaches it. The
	// precheck's close pulse was drained above, so this wait is the stream
	// watcher's own detach — it must complete before alpha returns, or the
	// removal and the re-add coalesce into one sync that leaves the old
	// watcher attached.
	resolver.removeCity(alpha)
	waitPulses(t, prov1.closed, 1, "alpha's stream watcher to be detached")

	// alpha returns with a recreated log whose head is 4, below the 10 the
	// stream remembers for it.
	prov2 := newProbeProvider()
	for range 4 {
		prov2.Record(events.Event{Type: events.SessionWoke, Actor: "tester", Subject: "alpha-reborn"})
	}
	resolver.addCity(newNamedFakeState(t, "alpha", prov2))
	waitPulses(t, prov2.watched, 1, "the stream to re-attach the recreated alpha")

	// The reset leads the new log's events.
	frame := stream.nextFrame(t)
	if frame.Event != "stream_reset" {
		t.Fatalf("first frame after re-attach = %q, want stream_reset; id=%q data=%s", frame.Event, frame.ID, frame.Data)
	}
	data := decodeSSETestData(t, frame)
	want := map[string]any{
		"city":          "alpha",
		"reason":        "cursor_ahead",
		"requested_seq": float64(10),
		"resume_seq":    float64(4),
		"head_seq":      float64(4),
	}
	for key, value := range want {
		if data[key] != value {
			t.Fatalf("stream_reset %s = %v, want %v; data=%s", key, data[key], value, frame.Data)
		}
	}
	if frame.ID != "alpha:4" {
		t.Fatalf("stream_reset id = %q, want alpha:4 (the rebased component)", frame.ID)
	}

	// The new log's later events are delivered, not dropped by the stream
	// cursor's remembered position.
	prov2.Record(events.Event{Type: events.SessionWoke, Actor: "tester", Subject: "alpha-new"})
	frame, data = stream.nextTaggedEvent(t)
	assertTaggedEvent(t, frame, data, "alpha", "alpha-new", "alpha:5")
}
