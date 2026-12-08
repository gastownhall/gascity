package api

import (
	"context"
	"errors"
	"fmt"
	"sync"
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

	// Each reset frame's id lowers only its own city's component: a city
	// whose reset frame is still to come keeps the component the client sent.
	const betaReset = `{"city":"beta","reason":"cursor_ahead","requested_seq":9,"resume_seq":1,"head_seq":1}`
	twoCitiesAhead := func(t *testing.T) *SupervisorMux {
		t.Helper()
		resolver := newDynamicCityResolver(map[string]*fakeState{
			"beta":  newNamedFakeState(t, "beta", newFakeWithEvents("beta", 1)),
			"alpha": newNamedFakeState(t, "alpha", newFakeWithEvents("alpha", 2)),
		})
		return NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
	}

	t.Run("two cities ahead reset in city order", func(t *testing.T) {
		stream := openLiveGlobalStream(t, twoCitiesAhead(t), "?after_cursor=alpha:50,beta:9", "")
		assertStreamReset(t, stream.nextFrame(t), "alpha:2,beta:9", alphaReset)
		assertStreamReset(t, stream.nextFrame(t), "alpha:2,beta:1", betaReset)
	})

	// A client that adopts the first reset frame's id and drops before the
	// second frame arrives reconnects with beta's stale component, so the
	// reconnect still resets beta, and only beta.
	t.Run("a reconnect with the first reset frame's id still resets the second city", func(t *testing.T) {
		sm := twoCitiesAhead(t)
		first := openLiveGlobalStream(t, sm, "?after_cursor=alpha:50,beta:9", "").nextFrame(t)
		assertStreamReset(t, first, "alpha:2,beta:9", alphaReset)
		reconnect := openLiveGlobalStream(t, sm, "", first.ID)
		assertStreamReset(t, reconnect.nextFrame(t), "alpha:2,beta:1", betaReset)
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

// queueSignalProvider is a latestCloseProvider whose latest watcher reports,
// by closing its queued channel, that the stream's multiplexer asked it for
// the event after its first want events. The multiplexer asks for the next
// event only once it has queued the previous one, so by then every one of the
// want events was either sent or is queued for the client in the multiplexer
// and the stream's read-ahead buffer.
type queueSignalProvider struct {
	*latestCloseProvider
	want   int
	mu     sync.Mutex
	queued chan struct{} // the latest watcher's signal
}

func newQueueSignalProvider(want int) *queueSignalProvider {
	return &queueSignalProvider{latestCloseProvider: newLatestCloseProvider(), want: want}
}

func (p *queueSignalProvider) Watch(ctx context.Context, afterSeq uint64) (events.Watcher, error) {
	inner, err := p.latestCloseProvider.Watch(ctx, afterSeq)
	if err != nil {
		return nil, err
	}
	w := &queueSignalWatcher{Watcher: inner, want: p.want, queued: make(chan struct{})}
	p.mu.Lock()
	p.queued = w.queued
	p.mu.Unlock()
	return w, nil
}

// lastQueued returns the latest watcher's queued signal.
func (p *queueSignalProvider) lastQueued() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queued
}

type queueSignalWatcher struct {
	events.Watcher
	want, returned int
	once           sync.Once
	queued         chan struct{}
}

func (w *queueSignalWatcher) Next() (events.Event, error) {
	if w.returned == w.want {
		w.once.Do(func() { close(w.queued) })
	}
	e, err := w.Watcher.Next()
	if err == nil {
		w.returned++
	}
	return e, err
}

// slowClientPause is how long a slow client waits before reading its next
// frame.
const slowClientPause = 10 * time.Millisecond

// readSlowlyUntil reads the stream's frames one at a time, pausing before each
// read, until done is closed, and returns the frames it read. The stream is
// blocked on a frame the client has not read, so it runs once per frame the
// client reads: the events queued behind that frame stay queued while the
// stream acts on a city change.
func (s *liveGlobalStream) readSlowlyUntil(t *testing.T, done <-chan struct{}, what string) []sseTestFrame {
	t.Helper()
	var read []sseTestFrame
	deadline := time.After(testutil.GoroutineRaceTimeout)
	for {
		select {
		case <-done:
			return read
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
			return nil
		case <-time.After(slowClientPause):
		}
		select {
		case frame, ok := <-s.frames:
			if !ok {
				t.Fatalf("event stream ended before %s", what)
			}
			read = append(read, frame)
		case <-done:
			return read
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
			return nil
		}
	}
}

// A city that leaves while events of its old log are still queued for a slow
// client, and returns with a recreated log, gets its stream_reset and then
// only the new log's events. The old log's queued events are dropped rather
// than delivered after the reset, where their seqs would advance the city's
// reset cursor past the new log's events and drop those.
func TestSupervisorGlobalEventStreamDropsQueuedOldLogEventsAfterReattachReset(t *testing.T) {
	// More events than the client's frame buffer holds, fewer than that
	// buffer, the stream's read-ahead buffer and the multiplexer hold
	// together: the client stops reading, and the rest stay queued.
	const oldLogEvents = 120
	oldAlpha := newQueueSignalProvider(oldLogEvents)
	resolver := newDynamicCityResolver(map[string]*fakeState{
		"alpha": newNamedFakeState(t, "alpha", oldAlpha),
		"beta":  newNamedFakeState(t, "beta", events.NewFake()),
	})
	sm := NewSupervisorMux(resolver, nil, false, "test", "", time.Now())
	stream := openLiveGlobalStream(t, sm, "", "")

	for i := 1; i <= oldLogEvents; i++ {
		recordSubjects(oldAlpha, fmt.Sprintf("alpha-old-%d", i))
	}
	waitSignal(t, oldAlpha.lastQueued(), "the stream to queue city alpha's old log")

	oldWatcherClosed := oldAlpha.lastClosed()
	resolver.removeCity(resolver.CityState("alpha").(*fakeState))
	read := stream.readSlowlyUntil(t, oldWatcherClosed, "the stream to close city alpha's watcher")

	newAlpha := newLatestCloseProvider()
	recordSubjects(newAlpha, "alpha-new-1")
	attached := newAlpha.nextWatch()
	resolver.addCity(newNamedFakeState(t, "alpha", newAlpha))
	read = append(read, stream.readSlowlyUntil(t, attached, "the stream to re-attach city alpha")...)
	recordSubjects(newAlpha, "alpha-new-2", "alpha-new-3")

	next := func() sseTestFrame {
		t.Helper()
		for len(read) > 0 {
			frame := read[0]
			read = read[1:]
			if frame.Event != "heartbeat" {
				return frame
			}
		}
		return stream.nextFrame(t)
	}
	reset := next()
	for reset.Event != "stream_reset" {
		reset = next()
	}
	if reset.ID != "alpha:1,beta:0" {
		t.Fatalf("stream_reset id = %q, want %q", reset.ID, "alpha:1,beta:0")
	}
	data := decodeSSETestData(t, reset)
	requested, _ := data["requested_seq"].(float64)
	if data["city"] != "alpha" || data["resume_seq"] != float64(1) || data["head_seq"] != float64(1) || requested <= 1 {
		t.Fatalf("stream_reset data = %s, want city alpha resumed after its new head 1 from a seq above it", reset.Data)
	}
	for i, want := range []string{"alpha:2,beta:0", "alpha:3,beta:0"} {
		frame := next()
		if frame.Event != "tagged_event" {
			t.Fatalf("frame after the reset = %+v, want a tagged_event", frame)
		}
		assertTaggedEvent(t, frame, decodeSSETestData(t, frame), "alpha", fmt.Sprintf("alpha-new-%d", i+2), want)
	}
}

// slowFirstHeadProvider is a latestCloseProvider whose first LatestSeq call
// signals entered, blocks until released, and signals answered as it returns
// the head it then reads. It stands in for a recreated city whose first head
// read outlives the stream's attach timeout (an exec provider runs latest-seq
// under a 30-second timeout).
type slowFirstHeadProvider struct {
	*latestCloseProvider
	mu       sync.Mutex
	calls    int
	entered  chan struct{}
	gate     chan struct{}
	answered chan struct{}
	release  func()
}

func newSlowFirstHeadProvider() *slowFirstHeadProvider {
	p := &slowFirstHeadProvider{
		latestCloseProvider: newLatestCloseProvider(),
		entered:             make(chan struct{}),
		gate:                make(chan struct{}),
		answered:            make(chan struct{}),
	}
	var once sync.Once
	p.release = func() { once.Do(func() { close(p.gate) }) }
	return p
}

func (p *slowFirstHeadProvider) LatestSeq() (uint64, error) {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if !first {
		return p.latestCloseProvider.LatestSeq()
	}
	close(p.entered)
	<-p.gate
	defer close(p.answered)
	return p.latestCloseProvider.LatestSeq()
}

// An attach attempt that times out changes nothing on the stream when it
// finishes late. A city that returns with a recreated log and whose first head
// read is slow is re-attached by the next membership sync, with its
// stream_reset. When the first sync's abandoned attempt finally reads the
// head, it sends no second stream_reset and does not cost the city's live
// watcher its events.
func TestSupervisorGlobalEventStreamIgnoresAnAbandonedReattach(t *testing.T) {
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

	newAlpha := newSlowFirstHeadProvider()
	t.Cleanup(newAlpha.release) // runs before the stream's own cleanup stops it
	recordSubjects(newAlpha, "alpha-new-1")
	attached := newAlpha.nextWatch()
	resolver.addCity(newNamedFakeState(t, "alpha", newAlpha))
	waitSignal(t, newAlpha.entered, "the first sync to read city alpha's head")
	// A second change while the first sync waits on alpha's head: the stream
	// runs a second sync once the first gives up on alpha and returns.
	resolver.update(func(map[string]*fakeState) {})
	waitSignal(t, attached, "the second sync to re-attach city alpha")
	recordSubjects(newAlpha, "alpha-new-2", "alpha-new-3")
	assertStreamReset(t, stream.nextFrame(t), "alpha:1,beta:0",
		`{"city":"alpha","reason":"cursor_ahead","requested_seq":10,"resume_seq":1,"head_seq":1}`)
	for i, want := range []string{"alpha:2,beta:0", "alpha:3,beta:0"} {
		frame, data := stream.nextTaggedEvent(t)
		assertTaggedEvent(t, frame, data, "alpha", fmt.Sprintf("alpha-new-%d", i+2), want)
	}

	// The abandoned attempt reads alpha's head now, still planning a reset
	// from the cursor it read before the second sync reset the city.
	newAlpha.release()
	waitSignal(t, newAlpha.answered, "the abandoned attempt to read city alpha's head")
	recordSubjects(newAlpha, "alpha-new-4", "alpha-new-5")
	for i, want := range []string{"alpha:4,beta:0", "alpha:5,beta:0"} {
		frame := stream.nextFrame(t)
		if frame.Event != "tagged_event" {
			t.Fatalf("frame after the abandoned attempt read the head = %+v, want alpha-new-%d", frame, i+4)
		}
		assertTaggedEvent(t, frame, decodeSSETestData(t, frame), "alpha", fmt.Sprintf("alpha-new-%d", i+4), want)
	}
}

// newDetachedAlphaAttach returns a supervisor stream's attach over a
// MuxWatcher whose city alpha delivered one event and was then detached, with
// the stream cursor at alpha:10,beta:0, and alpha's delivered event.
func newDetachedAlphaAttach(t *testing.T) (*globalStreamAttach, events.TaggedEvent) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	beta := events.NewFake()
	mux := events.NewMultiplexer()
	mux.Add("alpha", newFakeWithEvents("alpha", 1))
	mux.Add("beta", beta)
	mw, err := mux.Watch(ctx, map[string]uint64{"alpha": 0, "beta": 0})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mw.Close() })
	delivered, err := mw.Next()
	if err != nil || delivered.City != "alpha" {
		t.Fatalf("Next() = %+v, %v; want alpha's event", delivered, err)
	}
	if _, err := mw.Sync(map[string]events.Provider{"beta": beta}, func(string, events.Provider) (uint64, error) {
		t.Error("Sync attached a city; want alpha detached only")
		return 0, nil
	}); err != nil {
		t.Fatal(err)
	}
	return &globalStreamAttach{
		ctx:      ctx,
		mw:       mw,
		position: events.NewStreamCursor(map[string]uint64{"alpha": 10, "beta": 0}),
		resets:   make(chan attachReset),
	}, delivered
}

// The stream loop sends a returning city's stream_reset, and supersedes the
// city's detached watchers, only while the membership sync whose attach
// attempt planned it runs. A reset of a sync that returned (it gave up on the
// attempt) is refused: nothing sent, superseded or rebased.
func TestGlobalStreamAttachSendsAResetOnlyWhileItsSyncRuns(t *testing.T) {
	reset := TaggedEventStreamResetEvent{City: "alpha", Reason: streamResetReasonCursorAhead, RequestedSeq: 10, ResumeSeq: 1, HeadSeq: 1}
	for _, tc := range []struct {
		name       string
		syncReturn bool
		wantSent   bool
		wantCursor string
	}{
		{name: "sync running", wantSent: true, wantCursor: "alpha:1,beta:0"},
		{name: "sync returned", syncReturn: true, wantCursor: "alpha:10,beta:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, oldEvent := newDetachedAlphaAttach(t)
			window := newAttachWindow(a.ctx)
			if tc.syncReturn {
				window.shut()
			}
			var frames []StringIDMessage
			send := func(m StringIDMessage) error {
				frames = append(frames, m)
				return nil
			}
			r := attachReset{reset: reset, window: window, sent: make(chan bool, 1)}
			if err := a.sendAttachReset(r, send); err != nil {
				t.Fatalf("sendAttachReset() error = %v", err)
			}
			if sent := <-r.sent; sent != tc.wantSent {
				t.Fatalf("answer = %v, want %v", sent, tc.wantSent)
			}
			if got := len(frames) == 1; got != tc.wantSent {
				t.Fatalf("frames = %+v, want a reset frame sent: %v", frames, tc.wantSent)
			}
			if tc.wantSent && (frames[0].ID != tc.wantCursor || frames[0].Data != reset) {
				t.Fatalf("frame = %+v, want the reset under id %s", frames[0], tc.wantCursor)
			}
			if got := a.mw.Superseded(oldEvent); got != tc.wantSent {
				t.Fatalf("Superseded(alpha's detached watcher's event) = %v, want %v", got, tc.wantSent)
			}
			if got := a.position.Format(); got != tc.wantCursor {
				t.Fatalf("stream cursor = %s, want %s", got, tc.wantCursor)
			}
		})
	}
}

// An attach attempt records its city on the stream cursor only while its
// membership sync runs: an attempt still running when its sync returned (the
// sync gave up on it) records nothing and fails.
func TestGlobalStreamAttachRecordsACityOnlyWhileItsSyncRuns(t *testing.T) {
	for _, tc := range []struct {
		name       string
		syncReturn bool
		wantCursor string
	}{
		{name: "sync running", wantCursor: "alpha:10,beta:0,gamma:2"},
		{name: "sync returned", syncReturn: true, wantCursor: "alpha:10,beta:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newDetachedAlphaAttach(t)
			window := newAttachWindow(a.ctx)
			if tc.syncReturn {
				window.shut()
			}
			seq, err := a.start(window, "gamma", newFakeWithEvents("gamma", 2))
			if tc.syncReturn {
				if !errors.Is(err, errAttachWindowShut) {
					t.Fatalf("start() = %d, %v; want errAttachWindowShut", seq, err)
				}
			} else if err != nil || seq != 2 {
				t.Fatalf("start() = %d, %v; want gamma started at its head 2", seq, err)
			}
			if got := a.position.Format(); got != tc.wantCursor {
				t.Fatalf("stream cursor = %s, want %s", got, tc.wantCursor)
			}
		})
	}
}

// An attach attempt that planned a stream_reset attaches its city only once
// the stream loop answered that it sent the reset: an attempt the loop
// answers it did not send it fails.
func TestGlobalStreamAttachAttemptFailsWhenTheLoopDoesNotSendItsReset(t *testing.T) {
	a, _ := newDetachedAlphaAttach(t)
	window := newAttachWindow(a.ctx)
	defer window.shut()
	type result struct {
		seq uint64
		err error
	}
	done := make(chan result, 1)
	go func() {
		seq, err := a.start(window, "alpha", newFakeWithEvents("alpha", 1))
		done <- result{seq: seq, err: err}
	}()
	var r attachReset
	select {
	case r = <-a.resets:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("the attempt handed the loop no reset")
	}
	if r.reset.City != "alpha" || r.reset.RequestedSeq != 10 || r.reset.ResumeSeq != 1 {
		t.Fatalf("reset = %+v, want alpha reset from 10 to 1", r.reset)
	}
	r.sent <- false
	select {
	case got := <-done:
		if !errors.Is(got.err, errAttachWindowShut) {
			t.Fatalf("start() = %d, %v; want errAttachWindowShut", got.seq, got.err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("the attempt did not return once the loop answered")
	}
	if got := a.position.Format(); got != "alpha:10,beta:0" {
		t.Fatalf("stream cursor = %s, want alpha:10,beta:0 unchanged", got)
	}
}
