package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// This file implements runtime.SessionEventProvider over herdr's socket API.
//
// Unlike the CLI-verb client in client.go, the event stream talks to the
// session server's unix socket directly: `events.subscribe` holds its
// connection open as an NDJSON event stream, which a shell-out cannot carry.
// The server serves ONE request per connection (it answers, then closes), so
// the subscribe call owns a dedicated connection and any side lookups
// (agent.list) open their own short-lived ones.
//
// Wire facts, verified live against herdr 0.7.3:
//   - Every request needs a `params` field, even when empty.
//   - Subscribe ack: {"id":…,"result":{"type":"subscription_started"}}.
//   - Broadcast kinds stream as {"event":"pane_exited","data":{…}} — the
//     EventEnvelope schema, underscore names. The targeted kinds
//     (pane.output_matched / pane.agent_status_changed / pane.scroll_changed)
//     stream with their dot names and REQUIRE a pane_id filter — there is no
//     broadcast agent-status subscription, which is why the filter set must
//     be maintained per pane as sessions come and go.
//   - pane.output_changed is not a subscribable kind in 0.7.3 (the broadcast
//     EventKind exists, but events.subscribe rejects it).
//   - No frame carries a sequence number, so a dropped connection is an
//     undetectable gap: every (re)connect emits SessionEventResync and the
//     consumer reconciles from polled state.
//   - Frames carry no ids, timestamps or terminal ids, so a frame cannot be
//     dated or matched to a pane occupant from its own content.
//
// Vetted herdr 0.9.5 (commit 2ecf19a92fc3a7fff75b6ce3655ef04f4625ec01): an
// events.subscribe never delivers a frame generated before the request was
// accepted (event kinds start at the hub's sequence at request start, and the
// docs say lifecycle subscriptions "do not replay events retained before that
// point"), and a pane id is never reissued inside one server lifetime (a server
// restart does reuse public ids, but it ends the connection and the hub). The
// opposite held on 0.7.3, which re-delivered a backlog of recent
// pane_closed/agent_detected frames to every new subscription, so these are
// properties of the vetted version, not of herdr. Raw status attribution
// (below) never rests on them alone: a Raw pane's status frame is attributed
// only after a proof taken after the frame, and a Raw fill is opened only
// before the subscription that carries it. herdr-provider-design.md records
// the obligation to re-check both facts before the validated version moves.

// sessionEventChanBuffer sizes the subscriber channel. A variable so unit
// tests can shrink it to pin the backpressure-coalescing contract.
var sessionEventChanBuffer = 256

// sessionEventProofTimeout bounds each Raw ownership proof; tests can shrink it.
var sessionEventProofTimeout = sessionEventOpTimeout

const (
	// sessionEventMinBackoff..MaxBackoff bound the reconnect backoff after a
	// transport failure; a cycle that stayed healthy for
	// sessionEventHealthyCycle resets the backoff to the minimum.
	sessionEventMinBackoff   = 250 * time.Millisecond
	sessionEventMaxBackoff   = 5 * time.Second
	sessionEventHealthyCycle = 5 * time.Second
	// sessionEventRelistDebounce coalesces a burst of pane_created /
	// pane_agent_detected frames into one agent.list refresh.
	sessionEventRelistDebounce = 300 * time.Millisecond
	// sessionEventOpTimeout bounds each bounded socket op (dial, subscribe
	// ack, agent.list) so a wedged server cannot hang the stream loop; the
	// event stream itself legitimately idles indefinitely and carries no
	// deadline.
	sessionEventOpTimeout = 10 * time.Second
)

var (
	_ runtime.SessionEventProvider = (*Provider)(nil)

	// sockRequestID distinguishes concurrent requests in server logs; the
	// client never multiplexes, so it is not used for response routing.
	sockRequestID atomic.Uint64
)

// subscribeSub is one events.subscribe filter entry.
type subscribeSub struct {
	Type   string `json:"type"`
	PaneID string `json:"pane_id,omitempty"`
}

// subscribeParams is the events.subscribe params payload.
type subscribeParams struct {
	Subscriptions []subscribeSub `json:"subscriptions"`
}

// sockRequest is the socket API request envelope.
type sockRequest struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

// SubscribeSessionEvents implements runtime.SessionEventProvider: it starts a
// self-healing subscription to herdr's event stream and translates pane/agent
// frames into session-attributed events. The stream does not require the
// session server to be up yet — it keeps dialing until the socket appears —
// and it never starts the server itself (that stays with Start /
// ConfigureServer; a sensor should not own the server lifecycle).
func (p *Provider) SubscribeSessionEvents(ctx context.Context) (<-chan runtime.SessionEvent, error) {
	ch := make(chan runtime.SessionEvent, sessionEventChanBuffer)
	go p.runSessionEventStream(ctx, ch)
	return ch, nil
}

// runSessionEventStream drives connection cycles until ctx is canceled. A
// cycle ending in resubscribe (the pane filter set grew) reconnects
// immediately; a transport failure reconnects with capped exponential
// backoff. Failures are logged once per streak, not per retry.
func (p *Provider) runSessionEventStream(ctx context.Context, ch chan runtime.SessionEvent) {
	defer close(ch)
	s := &sessionEventStream{c: p.c, ch: ch, bound: p.boundSessions}
	s.prove = func(name, pane string) bool {
		pctx, cancel := context.WithTimeout(ctx, sessionEventProofTimeout)
		defer cancel()
		return p.proveBinding(pctx, name, pane)
	}
	backoff := sessionEventMinBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		resubscribe, err := s.runCycle(ctx)
		cycle := time.Since(start)
		if ctx.Err() != nil {
			return
		}
		if resubscribe {
			backoff = sessionEventMinBackoff
			continue
		}
		if err != nil && backoff == sessionEventMinBackoff {
			fmt.Fprintf(os.Stderr, "gc: herdr session-event stream for %q: %v (reconnecting)\n", p.c.session, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if cycle >= sessionEventHealthyCycle {
			backoff = sessionEventMinBackoff
			continue
		}
		backoff *= 2
		if backoff > sessionEventMaxBackoff {
			backoff = sessionEventMaxBackoff
		}
	}
}

// sessionEventStream is one subscriber's translation state.
type sessionEventStream struct {
	c  *client
	ch chan runtime.SessionEvent
	// bound reads one snapshot of the bound sessions. herdr's registry holds
	// only their herdrAgentName forms, so named attribution reverse-maps
	// through their names, and the Raw candidate stage reads the rest. Nil
	// means no bound sessions.
	bound func() []boundSession
	// prove is the fresh, read-only ownership proof of a Raw candidate: it
	// reports whether the named session still owns the pane. Each call is
	// bounded by sessionEventProofTimeout. Nil proves nothing, so no Raw fill
	// opens.
	prove func(name, pane string) bool

	// paneNames maps pane id → gc session name. Rebuilt at cycle start and
	// merge-only within a cycle: entries are never deleted mid-cycle, so a
	// late pane_exited for an agent that already dropped out of the registry
	// (herdr reaps the record before the pane dies) still attributes.
	paneNames map[string]string
	// subscribed tracks pane ids covered by a per-pane agent-status filter in
	// the current cycle; a known agent pane missing from it forces a
	// resubscribe. Removals are lazy — herdr just never fires for a gone pane
	// — so only additions cycle the connection.
	subscribed map[string]bool
	// fills maps pane id → gc session name for Raw panes herdr lists without a
	// registry name. A fill is a proven candidate, not an attribution: it lets
	// a status frame on the pane be proved, and each such frame is attributed
	// only if a proof taken after the frame still holds. initialListing is the
	// only writer, before the subscription that carries the pane's filter, so
	// no frame is delivered for a pane whose fill has not been proved first.
	// Nil means no fills.
	fills map[string]string
	// pendingResync records that events were dropped on a full channel; the
	// loss is surfaced as a SessionEventResync once the consumer drains.
	pendingResync bool
}

// runCycle runs one connection cycle: list agents, subscribe with the derived
// filter set, emit the leading resync, then translate frames until the
// transport fails (err), the filter set must grow (resubscribe), or ctx ends.
func (s *sessionEventStream) runCycle(ctx context.Context) (resubscribe bool, err error) {
	subs, err := s.initialListing(ctx)
	if err != nil {
		return false, err
	}

	// cctx scopes the connection and its reader goroutine to this cycle:
	// every exit path (transport error, resubscribe, parent cancel) cancels
	// it, which closes the conn (unblocking a pending ReadBytes) and releases
	// a reader blocked on handing over a line — otherwise each resubscribe
	// would strand one reader goroutine until the whole subscription ends.
	cctx, ccancel := context.WithCancel(ctx)
	defer ccancel()

	conn, err := s.c.dialSocket(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()
	stopAfter := context.AfterFunc(cctx, func() { _ = conn.Close() })
	defer stopAfter()

	_ = conn.SetDeadline(time.Now().Add(sessionEventOpTimeout))
	if err := sockSend(conn, "events.subscribe", subscribeParams{Subscriptions: subs}); err != nil {
		return false, fmt.Errorf("herdr events.subscribe: %w", err)
	}
	reader := bufio.NewReader(conn)
	if _, err := readSockResponse(reader); err != nil {
		return false, fmt.Errorf("herdr events.subscribe: %w", err)
	}
	// The stream idles indefinitely between events — no deadline from here.
	_ = conn.SetDeadline(time.Time{})

	// Stream established. Events since the last cycle are lost, so the first
	// delivery is the reconcile marker; it also subsumes any resync owed from
	// the previous cycle. This send intentionally blocks: there is no point
	// reading frames a full consumer cannot take, and ctx bounds the wait.
	select {
	case s.ch <- resyncEvent():
		s.pendingResync = false
	case <-ctx.Done():
		return false, ctx.Err()
	}

	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				readErr <- err
				return
			}
			select {
			case lines <- line:
			case <-cctx.Done():
				return
			}
		}
	}()

	relist := time.NewTimer(sessionEventRelistDebounce)
	if !relist.Stop() {
		<-relist.C
	}
	defer relist.Stop()
	relistArmed := false

	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case err := <-readErr:
			return false, err
		case <-relist.C:
			relistArmed = false
			s.tryPendingResync() // piggyback: a drained consumer gets its owed resync even in a quiet stream
			again, err := s.relistDecision(ctx)
			if err != nil {
				return false, err
			}
			if again {
				return true, nil
			}
		case line := <-lines:
			if s.handleFrame(line) && !relistArmed {
				relist.Reset(sessionEventRelistDebounce)
				relistArmed = true
			}
		}
	}
}

// bindingSnapshot reads the bound sessions once for one agent listing and
// derives the registry reverse map from the same snapshot, so named and Raw
// attribution cannot disagree about which sessions are bound.
func (s *sessionEventStream) bindingSnapshot() (byRegistry map[string]string, bound []boundSession) {
	if s.bound == nil {
		return nil, nil
	}
	bound = s.bound()
	names := make([]string, 0, len(bound))
	for _, b := range bound {
		names = append(names, b.name)
	}
	return registryToSessionNames(names), bound
}

// proveFill runs the bounded ownership proof of one Raw candidate.
func (s *sessionEventStream) proveFill(f rawFill) bool {
	return s.prove != nil && s.prove(f.session, f.pane)
}

// initialListing lists agents for a new cycle, rebuilds the pane maps and
// returns the subscription filters. It is the only place a Raw fill opens:
// each candidate is proved before it is written, and all of that happens
// before the caller dials, so a fill never follows its own subscription.
func (s *sessionEventStream) initialListing(ctx context.Context) ([]subscribeSub, error) {
	agents, err := s.c.sockAgentList(ctx)
	if err != nil {
		return nil, err
	}
	s.paneNames = make(map[string]string, len(agents))
	s.subscribed = make(map[string]bool, len(agents))
	s.fills = make(map[string]string)
	gcNames, bound := s.bindingSnapshot()
	subs := []subscribeSub{
		{Type: "pane.created"},
		{Type: "pane.closed"},
		{Type: "pane.exited"},
		{Type: "pane.agent_detected"},
	}
	for _, a := range agents {
		if a.PaneID == "" || a.Name == "" {
			continue
		}
		s.paneNames[a.PaneID] = sessionNameFor(gcNames, a.Name)
		if !s.subscribed[a.PaneID] {
			s.subscribed[a.PaneID] = true
			subs = append(subs, subscribeSub{Type: "pane.agent_status_changed", PaneID: a.PaneID})
		}
	}
	for _, f := range rawFillCandidates(agents, bound) {
		if s.proveFill(f) {
			s.fills[f.pane] = f.session
			s.subscribed[f.pane] = true
			subs = append(subs, subscribeSub{Type: "pane.agent_status_changed", PaneID: f.pane})
		}
	}
	return subs, nil
}

// relistDecision re-lists agents on the relist timer, merges named panes into
// paneNames, and reports whether the cycle must restart to widen its filters:
// a named pane not yet subscribed, or a Raw candidate that proves and is not
// subscribed. It decides only. It never opens a fill, because a fill written
// here would follow its own subscription; the restarted cycle's
// initialListing opens it under the fence. A candidate whose proof fails
// forces nothing.
func (s *sessionEventStream) relistDecision(ctx context.Context) (bool, error) {
	agents, err := s.c.sockAgentList(ctx)
	if err != nil {
		return false, err
	}
	gcNames, bound := s.bindingSnapshot()
	widen := false
	for _, a := range agents {
		if a.PaneID == "" || a.Name == "" {
			continue
		}
		s.paneNames[a.PaneID] = sessionNameFor(gcNames, a.Name)
		if !s.subscribed[a.PaneID] {
			widen = true
		}
	}
	if widen {
		return true, nil
	}
	candidates := rawFillCandidates(agents, bound)
	s.retireStaleFills(candidates)
	for _, f := range candidates {
		if !s.subscribed[f.pane] && s.proveFill(f) {
			return true, nil
		}
	}
	return false, nil
}

// retireStaleFills retires every open fill the fresh candidate stage no longer
// produces for the same session (the binding was cleared, rebound, contested
// or named), so a changed binding stops attributing at the next relist. A
// retired pane also leaves subscribed, which lets the same relist re-prove it
// should it become a candidate again.
func (s *sessionEventStream) retireStaleFills(candidates []rawFill) {
	current := make(map[string]string, len(candidates))
	for _, f := range candidates {
		current[f.pane] = f.session
	}
	for pane, name := range s.fills {
		if current[pane] != name {
			s.retireFill(pane)
		}
	}
}

// attributeFill decides a status frame on a Raw fill. A pane with a named
// paneNames entry is never a fill. For a fill, one fresh proof runs after the
// frame was read: if the session still owns the pane the frame is the
// session's; otherwise it stays unattributed and the fill is retired. Retiring
// drops the fill and the pane's subscribed mark, so the relist that the true
// return arms re-proves the pane and a new owner opens through a fresh cycle.
// The terminal and detection frames of a fill never reach here: they stay
// unattributed and cost no proof.
func (s *sessionEventStream) attributeFill(ev *runtime.SessionEvent) (retired bool) {
	name, ok := s.fills[ev.Ref]
	if !ok || ev.Session != "" {
		return false
	}
	if s.proveFill(rawFill{pane: ev.Ref, session: name}) {
		ev.Session = name
		return false
	}
	s.retireFill(ev.Ref)
	return true
}

// retireFill drops a fill and the pane's subscribed mark.
func (s *sessionEventStream) retireFill(pane string) {
	delete(s.fills, pane)
	delete(s.subscribed, pane)
}

// handleFrame translates one wire frame into a SessionEvent. It reports
// whether the frame hints at a new agent pane (arm the debounced re-list).
// Unknown frame shapes and kinds are ignored for forward compatibility.
func (s *sessionEventStream) handleFrame(line []byte) (relistHint bool) {
	var f struct {
		Event string `json:"event"`
		Data  struct {
			PaneID      string `json:"pane_id"`
			AgentStatus string `json:"agent_status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(line, &f); err != nil {
		return false
	}
	ev := runtime.SessionEvent{
		Session: s.paneNames[f.Data.PaneID],
		Ref:     f.Data.PaneID,
		Time:    time.Now(),
	}
	switch f.Event {
	case "pane_exited":
		ev.Kind = runtime.SessionEventExited
	case "pane_closed":
		ev.Kind = runtime.SessionEventClosed
	case "pane_agent_detected":
		// An agent registered — possibly a session started after this cycle's
		// filter set was built.
		ev.Kind = runtime.SessionEventAgentDetected
		relistHint = true
	case "pane.agent_status_changed":
		// Translate at the boundary: herdr's idle state is the one with a
		// generic meaning, so it maps to the semantic kind, and every other
		// state maps to the vocabulary-free change kind. agentStateIdle is
		// herdr's own spelling and stays in this package; nothing downstream
		// learns it.
		//
		// The frame is never swallowed. Its arrival carries two things besides
		// a status: emit below flushes a resync this stream already owes the
		// consumer, and the package's own activity tracker polls on any event
		// without reading its kind. Dropping non-idle frames would cost both,
		// turning 300ms event-driven reconciliation into a 30s ticker.
		//
		// normalizeAgentState is shared with the tracker so the two cannot
		// classify the same payload differently.
		if normalizeAgentState(f.Data.AgentStatus) == agentStateIdle {
			ev.Kind = runtime.SessionEventAgentIdle
		} else {
			ev.Kind = runtime.SessionEventAgentStateChanged
		}
		relistHint = s.attributeFill(&ev)
	case "pane_created":
		// Filter-maintenance hint only (the payload nests the pane object and
		// carries no agent mapping yet); consumers see the session once its
		// agent registers.
		return true
	default:
		return false
	}
	s.emit(ev)
	return relistHint
}

// emit delivers ev without ever blocking the read loop: an owed resync is
// flushed first, and a full channel converts the event into an owed resync
// (the event itself is dropped — the consumer reconciles on the resync).
func (s *sessionEventStream) emit(ev runtime.SessionEvent) {
	if !s.tryPendingResync() {
		return
	}
	select {
	case s.ch <- ev:
	default:
		s.pendingResync = true
	}
}

// tryPendingResync flushes an owed resync if any; false while one is still owed.
func (s *sessionEventStream) tryPendingResync() bool {
	if !s.pendingResync {
		return true
	}
	select {
	case s.ch <- resyncEvent():
		s.pendingResync = false
		return true
	default:
		return false
	}
}

func resyncEvent() runtime.SessionEvent {
	return runtime.SessionEvent{Kind: runtime.SessionEventResync, Time: time.Now()}
}

// ── socket-native request helpers ────────────────────────────────────────────

// dialSocket connects to this session server's unix socket under
// sessionEventOpTimeout, which that constant's own comment already describes as
// bounding the dial. The dial was the one op outside it: both callers set the
// connection deadline only after DialContext returns, and subscribeCycle dials
// under the stream context, which carries no deadline at all, so a connect that
// never completed hung the stream loop the bound exists to protect.
func (c *client) dialSocket(ctx context.Context) (net.Conn, error) {
	// The bound only tightens. WithTimeout keeps the earlier of the two
	// deadlines, so a caller that brought a sooner one keeps it, and the
	// caller's cancellation still reaches the connect.
	dctx, cancel := context.WithTimeout(ctx, sessionEventOpTimeout)
	defer cancel()
	return c.dialUnix(dctx, c.socketPath())
}

// sockSend writes one request line. params must be non-nil — the server
// rejects requests without a params field.
func sockSend(conn net.Conn, method string, params any) error {
	b, err := json.Marshal(sockRequest{
		ID:     "gc-evt-" + strconv.FormatUint(sockRequestID.Add(1), 10),
		Method: method,
		Params: params,
	})
	if err != nil {
		return err
	}
	_, err = conn.Write(append(b, '\n'))
	return err
}

// readSockResponse reads one response line and unwraps the envelope.
func readSockResponse(r *bufio.Reader) (json.RawMessage, error) {
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if env.Error != nil {
		return nil, fmt.Errorf("%s: %s", env.Error.Code, env.Error.Message)
	}
	return env.Result, nil
}

// sockAgentList is agent.list over a dedicated short-lived connection (the
// server serves one request per connection), bounded by sessionEventOpTimeout.
func (c *client) sockAgentList(ctx context.Context) ([]agentInfo, error) {
	conn, err := c.dialSocket(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(sessionEventOpTimeout))
	if err := sockSend(conn, "agent.list", struct{}{}); err != nil {
		return nil, fmt.Errorf("herdr agent.list (socket): %w", err)
	}
	res, err := readSockResponse(bufio.NewReader(conn))
	if err != nil {
		return nil, fmt.Errorf("herdr agent.list (socket): %w", err)
	}
	var wrap struct {
		Agents []agentInfo `json:"agents"`
	}
	if err := json.Unmarshal(res, &wrap); err != nil {
		return nil, fmt.Errorf("herdr agent.list (socket): decode: %w", err)
	}
	return wrap.Agents, nil
}
