package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/convergence"
)

const convergeTestCreatePayload = `{"command":"create","params":{"formula":"test-formula","target":"test-agent","max_iterations":"3"}}`

// convergeOverSocket runs handleConvergeSocketCmd for payload over an
// in-memory connection and returns the single reply line it writes.
func convergeOverSocket(t *testing.T, payload string, ch chan convergenceRequest) convergenceReply {
	t.Helper()
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck // test cleanup
	go func() {
		handleConvergeSocketCmd(server, payload, ch)
		server.Close() //nolint:errcheck // test cleanup
	}()
	line, err := bufio.NewReader(client).ReadString('\n')
	if err != nil {
		t.Fatalf("reading socket reply: %v", err)
	}
	var reply convergenceReply
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		t.Fatalf("decoding socket reply %q: %v", line, err)
	}
	return reply
}

// liveConvergenceRoots counts the convergence loop roots that are not closed.
func liveConvergenceRoots(t *testing.T, store beads.Store) int {
	t.Helper()
	loops, err := store.List(beads.ListQuery{Type: "convergence"})
	if err != nil {
		t.Fatalf("listing convergence roots: %v", err)
	}
	live := 0
	for _, b := range loops {
		if b.Status != "closed" {
			live++
		}
	}
	return live
}

// serviceOneConvergenceRequest dequeues one request and handles it the way the
// event loop's between-ticks arm does.
func serviceOneConvergenceRequest(cr *CityRuntime) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := <-cr.convergenceReqCh
		reply := cr.safeHandleConvergenceRequest(context.Background(), req)
		req.replyCh <- reply
	}()
	return done
}

// TestConvergeSocketCmdPendingTimeoutNotRun: a create that is still queued when
// the socket reply wait expires is abandoned. The caller is told it was not
// run, the later drain creates nothing, and a promptly serviced retry yields
// exactly one live loop (gastownhall/gascity#8387).
func TestConvergeSocketCmdPendingTimeoutNotRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)

		// The event loop is inside a long tick and does not read the queue.
		reply := convergeOverSocket(t, convergeTestCreatePayload, cr.convergenceReqCh)
		const want = "controller did not respond in time; the request was not run"
		if reply.Error != want || reply.Result != nil {
			t.Fatalf("timeout reply = %+v, want error %q and no result", reply, want)
		}

		// The tick ends and drains the abandoned request.
		cr.processConvergenceRequests(context.Background())
		if n := liveConvergenceRoots(t, store); n != 0 {
			t.Fatalf("live convergence roots after draining the abandoned create = %d, want 0", n)
		}

		// The caller retries; this time the event loop services it promptly.
		done := serviceOneConvergenceRequest(cr)
		retry := convergeOverSocket(t, convergeTestCreatePayload, cr.convergenceReqCh)
		<-done
		if retry.Error != "" || retry.Result == nil {
			t.Fatalf("retry reply = %+v, want a create result", retry)
		}
		if n := liveConvergenceRoots(t, store); n != 1 {
			t.Fatalf("live convergence roots after one abandoned create and one retry = %d, want 1", n)
		}
	})
}

// TestConvergenceHandoffIsExclusive: a request leaves pending exactly once,
// to started or to abandoned, and a nil handoff always starts and never
// abandons.
func TestConvergenceHandoffIsExclusive(t *testing.T) {
	t.Run("start first", func(t *testing.T) {
		h := &convergenceHandoff{}
		if !h.start() {
			t.Fatal("start on a pending handoff = false, want true")
		}
		if h.abandon() {
			t.Error("abandon after start = true, want false")
		}
		if h.start() {
			t.Error("second start = true, want false")
		}
	})
	t.Run("abandon first", func(t *testing.T) {
		h := &convergenceHandoff{}
		if !h.abandon() {
			t.Fatal("abandon on a pending handoff = false, want true")
		}
		if h.start() {
			t.Error("start after abandon = true, want false")
		}
		if h.abandon() {
			t.Error("second abandon = true, want false")
		}
	})
	t.Run("nil", func(t *testing.T) {
		var h *convergenceHandoff
		for i := 0; i < 2; i++ {
			if !h.start() {
				t.Errorf("start %d on a nil handoff = false, want true", i+1)
			}
		}
		if h.abandon() {
			t.Error("abandon on a nil handoff = true, want false")
		}
	})
	t.Run("concurrent contenders", func(t *testing.T) {
		const contenders = 64
		for round := 0; round < 50; round++ {
			h := &convergenceHandoff{}
			release := make(chan struct{})
			wins := make(chan bool, contenders)
			for i := 0; i < contenders; i++ {
				transition := h.start
				if i%2 == 1 {
					transition = h.abandon
				}
				go func() {
					<-release
					wins <- transition()
				}()
			}
			close(release)
			won := 0
			for i := 0; i < contenders; i++ {
				if <-wins {
					won++
				}
			}
			if won != 1 {
				t.Fatalf("round %d: %d contenders won the handoff, want exactly 1", round, won)
			}
		}
	})
}

// createConvergenceLoop creates a manual-gate loop directly through the
// handler and returns its create result.
func createConvergenceLoop(t *testing.T, cr *CityRuntime) convergence.CreateResult {
	t.Helper()
	reply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params:  map[string]string{"formula": "test-formula", "target": "test-agent", "max_iterations": "5"},
	})
	if reply.Error != "" {
		t.Fatalf("create: %s", reply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(reply.Result, &created); err != nil {
		t.Fatalf("decoding create result: %v", err)
	}
	return created
}

// snapshotConvergenceStore returns every bead in store, closed ones included.
func snapshotConvergenceStore(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing store: %v", err)
	}
	return all
}

// TestConvergenceAbandonedRequestNotRunForAnyCommand: a request abandoned at
// the socket reply timeout is refused by both dequeue paths for every
// command: the store is unchanged, the error log names the skipped command,
// and exactly one refusal reply is buffered without blocking the drain. The
// same request, not abandoned, does run, so each fixture is valid.
func TestConvergenceAbandonedRequestNotRunForAnyCommand(t *testing.T) {
	type fixture func(t *testing.T, cr *CityRuntime, store *beads.MemStore) convergenceRequest
	waitingManual := func(t *testing.T, cr *CityRuntime, store *beads.MemStore) string {
		created := createConvergenceLoop(t, cr)
		if err := hqScope(t, cr).adapter.populateIndex(); err != nil {
			t.Fatalf("populateIndex: %v", err)
		}
		if err := store.Close(created.FirstWispID); err != nil {
			t.Fatalf("closing first wisp: %v", err)
		}
		cr.convergenceTick(context.Background())
		return created.BeadID
	}
	commands := []struct {
		name    string
		fixture fixture
	}{
		{"create", func(*testing.T, *CityRuntime, *beads.MemStore) convergenceRequest {
			return convergenceRequest{
				Command: "create",
				Params:  map[string]string{"formula": "test-formula", "target": "test-agent", "max_iterations": "3"},
			}
		}},
		{"retry", func(t *testing.T, cr *CityRuntime, _ *beads.MemStore) convergenceRequest {
			created := createConvergenceLoop(t, cr)
			if r := sendAndReceive(t, cr, convergenceRequest{Command: "stop", BeadID: created.BeadID, User: "op"}); r.Error != "" {
				t.Fatalf("stop: %s", r.Error)
			}
			return convergenceRequest{Command: "retry", BeadID: created.BeadID, User: "op"}
		}},
		{"approve", func(t *testing.T, cr *CityRuntime, store *beads.MemStore) convergenceRequest {
			return convergenceRequest{Command: "approve", BeadID: waitingManual(t, cr, store), User: "op"}
		}},
		{"iterate", func(t *testing.T, cr *CityRuntime, store *beads.MemStore) convergenceRequest {
			return convergenceRequest{Command: "iterate", BeadID: waitingManual(t, cr, store), User: "op"}
		}},
		{"stop", func(t *testing.T, cr *CityRuntime, _ *beads.MemStore) convergenceRequest {
			return convergenceRequest{Command: "stop", BeadID: createConvergenceLoop(t, cr).BeadID, User: "op"}
		}},
	}
	paths := []struct {
		name     string
		dispatch func(cr *CityRuntime, req convergenceRequest)
	}{
		{"tick drain", func(cr *CityRuntime, req convergenceRequest) {
			cr.convergenceReqCh <- req
			cr.processConvergenceRequests(context.Background())
		}},
		{"between ticks", func(cr *CityRuntime, req convergenceRequest) {
			reply := cr.safeHandleConvergenceRequest(context.Background(), req)
			req.replyCh <- reply
		}},
	}
	for _, tc := range commands {
		for _, path := range paths {
			t.Run(tc.name+"/"+path.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					cr, store := setupConvergenceRuntime(t)
					sent := tc.fixture(t, cr, store)
					payload, err := json.Marshal(sent)
					if err != nil {
						t.Fatalf("encoding request: %v", err)
					}
					before := snapshotConvergenceStore(t, store)

					if reply := convergeOverSocket(t, string(payload), cr.convergenceReqCh); !strings.Contains(reply.Error, "the request was not run") {
						t.Fatalf("timeout reply = %+v, want the request reported not run", reply)
					}
					req := <-cr.convergenceReqCh
					path.dispatch(cr, req)

					if n := len(req.replyCh); n != 1 {
						t.Fatalf("buffered replies after dispatch = %d, want 1", n)
					}
					refusal := <-req.replyCh
					if !strings.Contains(refusal.Error, "no longer pending") || refusal.Result != nil {
						t.Errorf("dispatch reply = %+v, want a refusal saying the request is no longer pending", refusal)
					}
					if after := snapshotConvergenceStore(t, store); !reflect.DeepEqual(after, before) {
						t.Errorf("abandoned %s changed the store:\nbefore %+v\nafter  %+v", tc.name, before, after)
					}
					logged := cr.stderr.(*bytes.Buffer).String()
					if want := fmt.Sprintf("gc test: convergence: %s %s: %s", tc.name, sent.BeadID, refusal.Error); !strings.Contains(logged, want) {
						t.Errorf("stderr = %q, want it to log %q", logged, want)
					}

					if r := sendAndReceive(t, cr, sent); r.Error != "" {
						t.Fatalf("the same %s not abandoned failed, so the fixture is invalid: %s", tc.name, r.Error)
					}
					if after := snapshotConvergenceStore(t, store); reflect.DeepEqual(after, before) {
						t.Errorf("the same %s not abandoned left the store unchanged, so the fixture is invalid", tc.name)
					}
				})
			})
		}
	}

	t.Run("refusal reply never blocks a following valid request", func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)
		params := map[string]string{"formula": "test-formula", "target": "test-agent"}
		abandoned := convergenceRequest{
			Command: "create", Params: params,
			replyCh: make(chan convergenceReply, 1), handoff: newAbandonedHandoff(t),
		}
		valid := convergenceRequest{
			Command: "create", Params: params,
			replyCh: make(chan convergenceReply, 1),
		}
		cr.convergenceReqCh <- abandoned
		cr.convergenceReqCh <- valid
		// Nobody reads abandoned's reply; the drain must still complete.
		cr.processConvergenceRequests(context.Background())
		select {
		case reply := <-abandoned.replyCh:
			if !strings.Contains(reply.Error, "no longer pending") || reply.Result != nil {
				t.Errorf("abandoned reply = %+v, want a refusal saying the request is no longer pending", reply)
			}
		default:
			t.Fatal("no refusal reply for the abandoned request")
		}
		select {
		case reply := <-valid.replyCh:
			if reply.Error != "" {
				t.Fatalf("valid create after a refusal failed: %q", reply.Error)
			}
		default:
			t.Fatal("the valid request after a refusal got no reply")
		}
		if got := liveConvergenceRoots(t, store); got != 1 {
			t.Fatalf("live convergence roots = %d, want 1 (only the valid create)", got)
		}
	})

	t.Run("nil and pending handoffs still run", func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)
		// A nil handoff: an in-process request with no socket caller.
		var plain convergenceRequest
		if err := json.Unmarshal([]byte(`{"command":"create","params":{"formula":"test-formula","target":"test-agent"}}`), &plain); err != nil {
			t.Fatalf("decoding payload: %v", err)
		}
		if r := cr.handleConvergenceRequest(context.Background(), plain); r.Error != "" {
			t.Fatalf("nil-handoff create failed: %q", r.Error)
		}
		// A pending handoff: allocated but neither started nor abandoned.
		pending := convergenceRequest{
			Command: "create",
			Params:  map[string]string{"formula": "test-formula", "target": "other-agent"},
			replyCh: make(chan convergenceReply, 1),
			handoff: &convergenceHandoff{},
		}
		if r := cr.handleConvergenceRequest(context.Background(), pending); r.Error != "" {
			t.Fatalf("pending-handoff create failed: %q", r.Error)
		}
		if got := liveConvergenceRoots(t, store); got != 2 {
			t.Fatalf("live convergence roots = %d, want 2 (one nil-handoff, one pending-handoff)", got)
		}
	})
}

// newAbandonedHandoff returns a handoff already withdrawn, as it is after
// the socket caller's reply wait expired before the event loop dispatched
// the request.
func newAbandonedHandoff(t *testing.T) *convergenceHandoff {
	t.Helper()
	h := &convergenceHandoff{}
	if !h.abandon() {
		t.Fatal("a fresh handoff must be abandonable")
	}
	return h
}

// blockingCreateStore holds its first Create until release is closed, after
// signaling entered.
type blockingCreateStore struct {
	*beads.MemStore
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (s *blockingCreateStore) Create(b beads.Bead) (beads.Bead, error) {
	s.once.Do(func() {
		close(s.entered)
		<-s.release
	})
	return s.MemStore.Create(b)
}

// TestConvergeSocketCmdStartedRequestMayStillComplete: a create the event loop
// has started but not finished when the reply wait expires is reported as
// possibly still completing, and that single invocation then finishes
// normally with one loop.
func TestConvergeSocketCmdStartedRequestMayStillComplete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cr, _ := setupConvergenceRuntime(t)
		store := &blockingCreateStore{
			MemStore: beads.NewMemStore(),
			entered:  make(chan struct{}),
			release:  make(chan struct{}),
		}
		cr.convScopes[""] = cr.newConvergenceScope("", store, cr.cityPath, []string{sharedTestFormulaDir}, false)
		var releaseOnce sync.Once
		releaseCreate := func() { releaseOnce.Do(func() { close(store.release) }) }
		defer releaseCreate()

		replies := make(chan convergenceReply, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			req := <-cr.convergenceReqCh
			reply := cr.safeHandleConvergenceRequest(context.Background(), req)
			req.replyCh <- reply
			replies <- reply
		}()

		reply := convergeOverSocket(t, convergeTestCreatePayload, cr.convergenceReqCh)
		select {
		case <-store.entered:
		default:
			t.Fatal("the reply wait expired before the create reached the store")
		}
		if !strings.Contains(reply.Error, "may still complete") || reply.Result != nil {
			t.Fatalf("timeout reply = %+v, want it to say the started request may still complete", reply)
		}
		if strings.Contains(reply.Error, "was not run") {
			t.Errorf("timeout reply = %q, must not claim a started request was not run", reply.Error)
		}

		releaseCreate()
		<-done
		if finished := <-replies; finished.Error != "" || finished.Result == nil {
			t.Fatalf("started create finished with %+v, want a create result", finished)
		}
		if n := liveConvergenceRoots(t, store); n != 1 {
			t.Fatalf("live convergence roots after the started create finished = %d, want 1", n)
		}
	})
}

// TestConvergeTimeoutReplyForwardsBufferedReply: when the reply wait expires
// after the event loop started the request and already buffered its reply,
// the caller gets that reply instead of a timeout error.
func TestConvergeTimeoutReplyForwardsBufferedReply(t *testing.T) {
	req := convergenceRequest{handoff: &convergenceHandoff{}, replyCh: make(chan convergenceReply, 1)}
	if !req.handoff.start() {
		t.Fatal("start on a pending handoff = false, want true")
	}
	want := convergenceReply{Result: json.RawMessage(`{"bead_id":"gc-1"}`)}
	req.replyCh <- want
	if got := convergeTimeoutReply(req); !reflect.DeepEqual(got, want) {
		t.Fatalf("timeout reply = %+v, want the buffered reply %+v", got, want)
	}
	if n := len(req.replyCh); n != 0 {
		t.Errorf("replies left buffered = %d, want 0", n)
	}
}

// TestConvergeSocketCmdRepliesBeforeDeadline: a request the event loop
// services before the reply timeout returns its result or error unchanged,
// without waiting for the deadline.
func TestConvergeSocketCmdRepliesBeforeDeadline(t *testing.T) {
	t.Run("result", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cr, store := setupConvergenceRuntime(t)
			start := time.Now()
			done := serviceOneConvergenceRequest(cr)
			reply := convergeOverSocket(t, convergeTestCreatePayload, cr.convergenceReqCh)
			<-done
			if elapsed := time.Since(start); elapsed >= convergeReplyTimeout {
				t.Errorf("reply took %v of virtual time, want it before the %v deadline", elapsed, convergeReplyTimeout)
			}
			if reply.Error != "" {
				t.Fatalf("reply error = %q, want a create result", reply.Error)
			}
			var created convergence.CreateResult
			if err := json.Unmarshal(reply.Result, &created); err != nil {
				t.Fatalf("decoding create result: %v", err)
			}
			if _, err := store.Get(created.BeadID); err != nil {
				t.Errorf("reply names loop %q, which is not in the store: %v", created.BeadID, err)
			}
		})
	})
	t.Run("handler error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cr, _ := setupConvergenceRuntime(t)
			start := time.Now()
			done := serviceOneConvergenceRequest(cr)
			reply := convergeOverSocket(t, `{"command":"bogus"}`, cr.convergenceReqCh)
			<-done
			if elapsed := time.Since(start); elapsed >= convergeReplyTimeout {
				t.Errorf("reply took %v of virtual time, want it before the %v deadline", elapsed, convergeReplyTimeout)
			}
			want := convergenceReply{Error: `unknown convergence command: "bogus"`}
			if !reflect.DeepEqual(reply, want) {
				t.Errorf("reply = %+v, want the handler error unchanged %+v", reply, want)
			}
		})
	})
}

// TestConvergeSocketCmdFullQueueKeepsEnqueueTimeout: when the request queue
// stays full, the caller gets the enqueue timeout and nothing is queued.
func TestConvergeSocketCmdFullQueueKeepsEnqueueTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cr, _ := setupConvergenceRuntime(t)
		for i := 0; i < cap(cr.convergenceReqCh); i++ {
			cr.convergenceReqCh <- convergenceRequest{Command: "stop", replyCh: make(chan convergenceReply, 1)}
		}
		reply := convergeOverSocket(t, convergeTestCreatePayload, cr.convergenceReqCh)
		if want := "controller busy (request timeout)"; reply.Error != want {
			t.Errorf("reply error = %q, want %q", reply.Error, want)
		}
		if n := len(cr.convergenceReqCh); n != cap(cr.convergenceReqCh) {
			t.Fatalf("queued requests = %d, want the %d already queued", n, cap(cr.convergenceReqCh))
		}
		for i := 0; i < cap(cr.convergenceReqCh); i++ {
			if req := <-cr.convergenceReqCh; req.Command != "stop" {
				t.Errorf("queued request %d command = %q, want only the pre-filled stops", i, req.Command)
			}
		}
	})
}
