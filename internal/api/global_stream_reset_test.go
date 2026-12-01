package api

import (
	"strconv"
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
