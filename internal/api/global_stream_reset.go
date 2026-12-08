package api

import (
	"context"
	"errors"
	"log"
	"sync"

	"github.com/gastownhall/gascity/internal/events"
)

// connectStreamResets projects the resume gaps a supervisor event stream found
// at connect onto the stream_reset frames it sends before any event, in city
// order.
func connectStreamResets(gaps []cityResumeGap) ([]TaggedEventStreamResetEvent, error) {
	resets := make([]TaggedEventStreamResetEvent, 0, len(gaps))
	for _, g := range gaps {
		reset, err := taggedEventStreamResetFrom(g.City, g.Gap)
		if err != nil {
			return nil, err
		}
		resets = append(resets, reset)
	}
	return resets, nil
}

// streamStartPositions returns the stream cursor a supervisor event stream
// starts from: each city at the seq its watcher resumes after, except a city
// whose resume-cursor component its log cannot honor, which keeps that
// component until its own stream_reset frame lowers it (sendStreamReset). A
// client that adopts the id of one city's reset frame and reconnects before
// the next city's frame arrives still presents that city's component, and so
// still gets its reset.
func streamStartPositions(cursors map[string]uint64, gaps []cityResumeGap) map[string]uint64 {
	positions := make(map[string]uint64, len(cursors))
	for city, seq := range cursors {
		positions[city] = seq
	}
	for _, g := range gaps {
		positions[g.City] = g.Gap.RequestedSeq
	}
	return positions
}

// sendStreamResets sends resets in order with sendStreamReset, stopping at the
// first send error.
func sendStreamResets(position *events.StreamCursor, send StringIDSender, resets []TaggedEventStreamResetEvent, trigger string) error {
	for _, reset := range resets {
		if err := sendStreamReset(position, send, reset, trigger); err != nil {
			return err
		}
	}
	return nil
}

// sendStreamReset lowers the reset city's component of the stream cursor to
// the frame's resume seq and sends the frame under the lowered cursor. A
// client that adopts the frame's id resumes that city after resume_seq; every
// other city keeps its component.
func sendStreamReset(position *events.StreamCursor, send StringIDSender, reset TaggedEventStreamResetEvent, trigger string) error {
	position.Rebase(reset.City, reset.ResumeSeq)
	log.Printf("api: supervisor events-stream: %s reset city=%s reason=%s requested_seq=%d resume_seq=%d head_seq=%d",
		trigger, reset.City, reset.Reason, reset.RequestedSeq, reset.ResumeSeq, reset.HeadSeq)
	return send(StringIDMessage{ID: position.Format(), Data: reset})
}

// errAttachWindowShut reports that an attach attempt changed nothing on the
// stream because its membership sync had returned, giving up on the attempt,
// or the stream had ended.
var errAttachWindowShut = errors.New("attach abandoned: its membership sync returned or the stream ended")

// attachWindow is the span of one membership sync. The sync's attach attempts
// change the stream (record a city on the stream cursor, have the select loop
// send a city's stream_reset) only while it is open. MuxWatcher.Sync gives up
// on an attempt that does not complete within its timeout and returns while
// the attempt's start callback runs on; the window shuts as Sync returns, so
// such an attempt changes nothing when it finishes. The select loop starts the
// next sync only after it has seen this one return, so whatever an attempt
// changes precedes every change of the next sync's attempts.
type attachWindow struct {
	ctx    context.Context // done once the window shut or the stream ended
	cancel context.CancelFunc
	mu     sync.Mutex // held across apply's change and by shut
}

func newAttachWindow(stream context.Context) *attachWindow {
	ctx, cancel := context.WithCancel(stream)
	return &attachWindow{ctx: ctx, cancel: cancel}
}

// shut closes the window once a change apply is making has completed.
func (w *attachWindow) shut() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cancel()
}

// open reports whether the window is open: its sync has not returned and the
// stream has not ended.
func (w *attachWindow) open() bool {
	return w.ctx.Err() == nil
}

// apply makes change while the window is open, and reports whether it did.
// The window does not shut while change runs.
func (w *attachWindow) apply(change func()) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.open() {
		return false
	}
	change()
	return true
}

// attachReset is the stream_reset of a city that returns with a recreated
// log, handed by the attach attempt that planned it to the select loop.
type attachReset struct {
	reset TaggedEventStreamResetEvent
	// window is the attempt's membership sync's: the loop sends the reset
	// only while it is open.
	window *attachWindow
	// sent carries the loop's answer: whether it sent the reset. The attempt
	// attaches the city only after the loop sent it.
	sent chan bool
}

// globalStreamAttach attaches the cities a supervisor event stream's
// background membership sync finds. It runs off the stream's select loop and
// shares the stream cursor with it.
type globalStreamAttach struct {
	ctx      context.Context
	mw       *events.MuxWatcher
	position *events.StreamCursor
	// resets hands the select loop the stream_reset of a city that returns
	// with a recreated log. The loop sends it (sendAttachReset) before it
	// reads its next event, and the city's new watcher attaches only after
	// the loop sent it, so the reset precedes every event of the new log.
	resets chan attachReset
	// replayNewCitiesFromZero starts a city the stream never knew from zero
	// rather than from its head: the client asked for replay from zero.
	replayNewCitiesFromZero bool
}

// syncCities reconciles the stream's city watchers with providers, the
// provider set the stream now merges (MuxWatcher.Sync): it detaches the cities
// that left and attaches the cities that are not attached, inside one attach
// window.
func (a *globalStreamAttach) syncCities(providers map[string]events.Provider) error {
	// Prune departing cities before their watchers are detached, so no frame
	// sent after a detach still names a city that left.
	a.position.Retain(providers)
	window := newAttachWindow(a.ctx)
	defer window.shut()
	_, err := a.mw.Sync(providers, func(city string, p events.Provider) (uint64, error) {
		return a.start(window, city, p)
	})
	return err
}

// start returns the seq city's watcher resumes after, recorded on the stream
// cursor before the watcher exists, so the composite SSE id carries it and a
// reconnect resumes the city from where this stream attached. Sync starts
// delivering a city's events as soon as its watcher attaches, before Sync
// returns: recording the start seq afterwards would let the city's first
// frames go out with an id that omits the city. An attempt whose window shut
// records nothing and fails.
func (a *globalStreamAttach) start(window *attachWindow, city string, p events.Provider) (uint64, error) {
	seq, err := a.startSeq(window, city, p)
	if err != nil {
		return 0, err
	}
	if !window.apply(func() { a.position.Attach(map[string]uint64{city: seq}) }) {
		return 0, errAttachWindowShut
	}
	return seq, nil
}

// startSeq picks where city resumes. A city the client already has a position
// for (from its resume cursor, from what this stream delivered, or from before
// it left the city set) resumes there. Otherwise it starts from "now", like a
// head-start connection, unless the client asked for replay from zero.
func (a *globalStreamAttach) startSeq(window *attachWindow, city string, p events.Provider) (uint64, error) {
	if seq, ok := a.position.Resume(city); ok {
		return a.resume(window, city, p, seq)
	}
	if a.replayNewCitiesFromZero {
		return 0, nil
	}
	return p.LatestSeq()
}

// resume resumes city after seq, its position in the stream. When its log
// cannot honor seq (the log was recreated, so its head is below seq), the city
// resumes from that head with a stream_reset, which goes to the select loop
// before the city's new watcher attaches. An attempt whose window shut before
// the loop sent the reset fails.
func (a *globalStreamAttach) resume(window *attachWindow, city string, p events.Provider, seq uint64) (uint64, error) {
	plan, err := events.PlanResume(p, seq)
	if err != nil {
		return 0, err
	}
	if plan.Gap == nil {
		return plan.AfterSeq, nil
	}
	reset, err := taggedEventStreamResetFrom(city, *plan.Gap)
	if err != nil {
		return 0, err
	}
	handoff := attachReset{reset: reset, window: window, sent: make(chan bool, 1)}
	select {
	case a.resets <- handoff:
	case <-window.ctx.Done():
		return 0, errAttachWindowShut
	}
	if !<-handoff.sent {
		return 0, errAttachWindowShut
	}
	return plan.AfterSeq, nil
}

// sendAttachReset sends the stream_reset an attach attempt handed the select
// loop, and answers the attempt whether it did. It sends only while the
// attempt's window is open. No later sync has started then, and none starts
// before this returns: only the loop starts one, once it has seen the running
// sync return. The city's earlier watchers are superseded first: events of
// the old log still queued for the stream are dropped rather than delivered
// after the reset, where their seqs would raise the city's reset position
// above the new log's events and drop those. A reset whose window shut is not
// sent: its sync gave up on the attempt, and a later sync resumes the city
// from the stream cursor as it stands.
func (a *globalStreamAttach) sendAttachReset(r attachReset, send StringIDSender) error {
	if !r.window.open() {
		r.sent <- false
		return nil
	}
	a.mw.Supersede(r.reset.City)
	err := sendStreamReset(a.position, send, r.reset, "re-attach")
	r.sent <- err == nil
	return err
}
