package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
)

// readyCancelPrompt bounds how long a controller read may outlive the request
// that started it. The store's reads block until their context ends, so
// anything near this is a read that kept running.
const readyCancelPrompt = 5 * time.Second

// slowReadyStore is a store that runs no subprocess and whose ready read is
// slow: the store's own Ready runs until release closes, as a whole-store read
// of a large hosted ledger does. Bound to a request (beads.ReadContextBinder)
// its ready read runs until that request ends. It counts the full reads that
// ran to their end and the bound reads that stopped with their request.
type slowReadyStore struct {
	*beads.MemStore
	release   chan struct{}
	entered   chan struct{}
	enterOnce sync.Once
	completed atomic.Int64
	canceled  atomic.Int64
	// stopped closes when the first bound read stops with its request.
	stopped  chan struct{}
	stopOnce sync.Once
}

func newSlowReadyStore(t *testing.T) *slowReadyStore {
	t.Helper()
	return &slowReadyStore{MemStore: beads.NewMemStore(), release: make(chan struct{}), entered: make(chan struct{}), stopped: make(chan struct{})}
}

// releaseAtCleanup lets the store's reads finish when the test ends. It is
// registered after the test server, so it runs before the server's close,
// which waits for every handler.
func (s *slowReadyStore) releaseAtCleanup(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { close(s.release) })
}

func (s *slowReadyStore) enter() { s.enterOnce.Do(func() { close(s.entered) }) }

func (s *slowReadyStore) Ready(query ...beads.ReadyQuery) ([]beads.Bead, error) {
	s.enter()
	<-s.release
	s.completed.Add(1)
	return s.MemStore.Ready(query...)
}

func (s *slowReadyStore) BindReadContext(ctx context.Context) (beads.Store, bool) {
	return &slowReadyView{slowReadyStore: s, ctx: ctx}, true
}

// slowReadyView is slowReadyStore bound to one request.
type slowReadyView struct {
	*slowReadyStore
	ctx context.Context
}

func (v *slowReadyView) Ready(query ...beads.ReadyQuery) ([]beads.Bead, error) {
	v.enter()
	select {
	case <-v.ctx.Done():
		v.canceled.Add(1)
		v.stopOnce.Do(func() { close(v.stopped) })
		return nil, v.ctx.Err()
	case <-v.release:
		v.completed.Add(1)
		return v.MemStore.Ready(query...)
	}
}

// slowReadyController is a controller holding only a city store.
func slowReadyController(t *testing.T, store beads.Store) *controllerState {
	t.Helper()
	const cityName = "readycancel-city"
	return &controllerState{
		cfg:           &config.City{Workspace: config.Workspace{Name: cityName}},
		cityBeadStore: store,
		cityName:      cityName,
		cityPath:      t.TempDir(),
	}
}

// awaitReadCanceled waits for the store's bound read to stop with its request.
func awaitReadCanceled(t *testing.T, store *slowReadyStore) {
	t.Helper()
	select {
	case <-store.stopped:
	case <-time.After(readyCancelPrompt):
		t.Fatalf("the controller's ready read was still running %s after its request ended (completed %d); a client that gives up must cancel it", readyCancelPrompt, store.completed.Load())
	}
}

// TestControllerReadyWorkStopsTheStoreReadWhenTheClientGivesUp pins the API
// half: a ready request whose client times out cancels the store read it
// started in the controller, in flight, rather than leaving it to run to its
// end.
func TestControllerReadyWorkStopsTheStoreReadWhenTheClientGivesUp(t *testing.T) {
	store := newSlowReadyStore(t)
	cs := slowReadyController(t, store)
	client := readyWorkTestServer(t, cs)
	store.releaseAtCleanup(t)
	backoff := &demandLiveBackoff{}
	defer registerDemandLiveBackoff(context.Background(), cs.cityPath, backoff)()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := client.ReadyWork(ctx, readywork.Query{}); err == nil {
		t.Fatal("ReadyWork answered over a store that never finishes its read")
	}
	awaitReadCanceled(t, store)
	if n := store.completed.Load(); n != 0 {
		t.Fatalf("%d full read(s) ran to the end for a request its client gave up on", n)
	}
	backoff.mu.Lock()
	defer backoff.mu.Unlock()
	if len(backoff.entries) != 0 {
		t.Fatalf("a request its client gave up on reached the demand reads' backoff: %v", backoff.entries)
	}
}

// TestReadyCostsOneFullReadWhenTheControllerIsSlow pins the double read: a
// `gc ready` that gives up on a slow controller and reads in-process leaves the
// controller's read stopped, not running beside its own, so the command costs
// one full read that runs to its end, the in-process one.
func TestReadyCostsOneFullReadWhenTheControllerIsSlow(t *testing.T) {
	newReadyCityWithRigs(t)
	store := newSlowReadyStore(t)
	client := readyWorkTestServer(t, slowReadyController(t, store))
	store.releaseAtCleanup(t)
	prevClient, prevTimeout := readyAPIClient, readyAPITimeout
	readyAPIClient = func(string) (*api.Client, string) { return client, "" }
	readyAPITimeout = 100 * time.Millisecond
	t.Cleanup(func() { readyAPIClient, readyAPITimeout = prevClient, prevTimeout })

	var stdout, stderr bytes.Buffer
	if code := cmdReady(readyFlags{}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdReady = %d; stderr=%s", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "[]" {
		t.Fatalf("stdout = %q, want the in-process answer of an empty city", stdout.String())
	}
	select {
	case <-store.entered:
	default:
		t.Fatal("the controller never started its read; the test did not reach the double read")
	}
	awaitReadCanceled(t, store)
	if n := store.completed.Load(); n != 0 {
		t.Fatalf("the controller ran %d full read(s) to the end beside the in-process read; want none", n)
	}
}

// boundLegStore binds one leg's store to ctx the way the controller's ready
// read binds every leg (readyLegsBoundTo), and returns the store it reads.
func boundLegStore(ctx context.Context, t *testing.T, store beads.Store) beads.Store {
	t.Helper()
	legs, err := readyLegsBoundTo(ctx, t.TempDir(), &config.City{}, []readywork.Leg{{Label: "city", Store: store}})
	if err != nil {
		t.Fatalf("readyLegsBoundTo: %v", err)
	}
	return legs[0].Store
}

// TestReadyLegsBoundToKeepsThePolicyLayer pins the binding of one leg: a store
// that can be bound is read through its view behind the same policy layer,
// borrowed so no close reaches the shared store, and bound afresh for every
// request; a store that cannot be bound is read as held.
func TestReadyLegsBoundToKeepsThePolicyLayer(t *testing.T) {
	store := newSlowReadyStore(t)
	store.releaseAtCleanup(t)
	cfg := &config.City{}
	held := wrapStoreWithBeadPolicies(store, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inner, policy, wrapped := unwrapBeadPolicyStore(boundLegStore(ctx, t, held))
	if !wrapped {
		t.Fatalf("bound store is %T, want the policy layer kept", inner)
	}
	if !policy.borrowed || policy.cfg != cfg {
		t.Fatalf("bound policy layer = %+v, want a borrowed layer over the same config", policy)
	}
	view, ok := inner.(*slowReadyView)
	if !ok || view.ctx != ctx || view.slowReadyStore != store {
		t.Fatalf("policy layer wraps %T, want the store's view bound to the request", inner)
	}
	cancel()

	// A later request gets its own view, bound to its own context: nothing
	// keeps the first request's.
	later, cancelLater := context.WithCancel(context.Background())
	defer cancelLater()
	laterInner, _, _ := unwrapBeadPolicyStore(boundLegStore(later, t, held))
	if laterView, ok := laterInner.(*slowReadyView); !ok || laterView.ctx != later || laterView == view {
		t.Fatalf("a later request was bound through %T, want a fresh view on its own context", laterInner)
	}

	unbindable := wrapStoreWithBeadPolicies(beads.NewMemStore(), cfg)
	if got := boundLegStore(later, t, unbindable); got != unbindable {
		t.Fatalf("a store with nothing to bind came back as %T, want the store held", got)
	}
}
