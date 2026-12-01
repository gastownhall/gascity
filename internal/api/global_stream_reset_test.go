package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/testutil"
)

// nextFrame returns the next frame that is not a heartbeat.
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

// assertStreamReset checks that frame is the supervisor stream_reset for city.
func assertStreamReset(t *testing.T, frame sseTestFrame, id, wantData string) {
	t.Helper()
	if frame.Event != "stream_reset" {
		t.Fatalf("frame = %+v, want a stream_reset", frame)
	}
	if frame.ID != id {
		t.Fatalf("stream_reset id = %q, want %q", frame.ID, id)
	}
	if frame.Data != wantData {
		t.Fatalf("stream_reset data = %s, want %s", frame.Data, wantData)
	}
}

// recordSubjects records one event per subject on prov.
func recordSubjects(prov events.Recorder, subjects ...string) {
	for _, s := range subjects {
		prov.Record(events.Event{Type: events.SessionWoke, Actor: "tester", Subject: s})
	}
}

// newFakeWithEvents returns an events.Fake holding n events of city.
func newFakeWithEvents(city string, n int) *events.Fake {
	f := events.NewFake()
	for i := range n {
		recordSubjects(f, fmt.Sprintf("%s-old-%d", city, i+1))
	}
	return f
}

// A resume cursor whose component for a city is above that city's log head
// (the city was recreated under the same name) resets that city at its head
// with a stream_reset frame before any of its events, instead of silently
// dropping its new events up to the stale component.
func TestSupervisorGlobalEventStreamResetsCursorAheadCity(t *testing.T) {
	const alphaReset = `{"city":"alpha","reason":"cursor_ahead","requested_seq":50,"resume_seq":2,"head_seq":2}`

	for _, tc := range []struct {
		name, query, lastEventID string
	}{
		{name: "after_cursor", query: "?after_cursor=alpha:50,beta:1"},
		{name: "Last-Event-ID", lastEventID: "alpha:50,beta:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alphaProv := newFakeWithEvents("alpha", 2)
			betaProv := newFakeWithEvents("beta", 1)
			resolver := newDynamicCityResolver(map[string]*fakeState{
				"alpha": newNamedFakeState(t, "alpha", alphaProv),
				"beta":  newNamedFakeState(t, "beta", betaProv),
			})
			sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
			stream := openLiveGlobalStream(t, sm, tc.query, tc.lastEventID)

			assertStreamReset(t, stream.nextFrame(t), "alpha:2,beta:1", alphaReset)
			recordSubjects(alphaProv, "alpha-3", "alpha-4", "alpha-5")
			for i, want := range []string{"alpha:3,beta:1", "alpha:4,beta:1", "alpha:5,beta:1"} {
				frame, data := stream.nextTaggedEvent(t)
				assertTaggedEvent(t, frame, data, "alpha", fmt.Sprintf("alpha-%d", i+3), want)
			}
		})
	}

	t.Run("two cities ahead reset in city order", func(t *testing.T) {
		resolver := newDynamicCityResolver(map[string]*fakeState{
			"beta":  newNamedFakeState(t, "beta", newFakeWithEvents("beta", 1)),
			"alpha": newNamedFakeState(t, "alpha", newFakeWithEvents("alpha", 2)),
		})
		sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
		stream := openLiveGlobalStream(t, sm, "?after_cursor=alpha:50,beta:9", "")
		assertStreamReset(t, stream.nextFrame(t), "alpha:2,beta:1", alphaReset)
		assertStreamReset(t, stream.nextFrame(t), "alpha:2,beta:1",
			`{"city":"beta","reason":"cursor_ahead","requested_seq":9,"resume_seq":1,"head_seq":1}`)
	})

	// Cursors the logs can honor resume with no reset: the first frame the
	// stream sends is the next event.
	for _, tc := range []struct {
		name, query, wantSubject, wantID string
	}{
		{name: "city missing from the cursor floors to head", query: "?after_cursor=beta:1", wantSubject: "alpha-3", wantID: "alpha:3,beta:1"},
		{name: "zero cursor replays history", query: "?after_cursor=0"},
		{name: "component at head", query: "?after_cursor=alpha:2,beta:1", wantSubject: "alpha-3", wantID: "alpha:3,beta:1"},
		{name: "component below head", query: "?after_cursor=alpha:1,beta:1", wantSubject: "alpha-old-2", wantID: "alpha:2,beta:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alphaProv := newFakeWithEvents("alpha", 2)
			resolver := newDynamicCityResolver(map[string]*fakeState{
				"alpha": newNamedFakeState(t, "alpha", alphaProv),
				"beta":  newNamedFakeState(t, "beta", newFakeWithEvents("beta", 1)),
			})
			sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
			stream := openLiveGlobalStream(t, sm, tc.query, "")
			recordSubjects(alphaProv, "alpha-3")
			frame := stream.nextFrame(t)
			if frame.Event != "tagged_event" {
				t.Fatalf("first frame = %+v, want a tagged_event and no reset", frame)
			}
			if tc.wantSubject == "" {
				return // a replay interleaves the cities; only the absent reset is pinned
			}
			assertTaggedEvent(t, frame, decodeSSETestData(t, frame), "alpha", tc.wantSubject, tc.wantID)
		})
	}
}

// A city that leaves the supervisor stream's provider set and returns with a
// recreated log whose head is below the position the stream delivered it to
// resets at the new head with a stream_reset before any event from the new
// log, and the new log's events are delivered rather than dropped by the
// stream cursor.
func TestSupervisorGlobalEventStreamResetsRecreatedCityOnReattach(t *testing.T) {
	oldAlpha := newLatestCloseProvider()
	beta := newNamedFakeState(t, "beta", events.NewFake())
	resolver := newDynamicCityResolver(map[string]*fakeState{
		"alpha": newNamedFakeState(t, "alpha", oldAlpha),
		"beta":  beta,
	})
	sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
	stream := openLiveGlobalStream(t, sm, "", "")

	for i := 1; i <= 10; i++ {
		recordSubjects(oldAlpha, fmt.Sprintf("alpha-old-%d", i))
		frame, data := stream.nextTaggedEvent(t)
		assertTaggedEvent(t, frame, data, "alpha", fmt.Sprintf("alpha-old-%d", i), fmt.Sprintf("alpha:%d,beta:0", i))
	}

	resolver.removeCity(resolver.CityState("alpha").(*fakeState))
	waitSignal(t, oldAlpha.lastClosed(), "the stream to close city alpha's watcher")

	newAlpha := newLatestCloseProvider()
	recordSubjects(newAlpha, "alpha-new-1")
	attached := newAlpha.nextWatch()
	resolver.addCity(newNamedFakeState(t, "alpha", newAlpha))
	waitSignal(t, attached, "the stream to re-attach city alpha")
	recordSubjects(newAlpha, "alpha-new-2", "alpha-new-3")

	assertStreamReset(t, stream.nextFrame(t), "alpha:1,beta:0",
		`{"city":"alpha","reason":"cursor_ahead","requested_seq":10,"resume_seq":1,"head_seq":1}`)
	for i, want := range []string{"alpha:2,beta:0", "alpha:3,beta:0"} {
		frame, data := stream.nextTaggedEvent(t)
		assertTaggedEvent(t, frame, data, "alpha", fmt.Sprintf("alpha-new-%d", i+2), want)
	}
}
