package main

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

type blockingDrainCloseStore struct {
	beads.Store
	entered chan string
	release chan struct{}
	fail    string
	mu      sync.Mutex
	active  int
	peak    int
}

func (s *blockingDrainCloseStore) Tx(message string, fn func(beads.Tx) error) error {
	s.mu.Lock()
	s.active++
	s.peak = max(s.peak, s.active)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()
	s.entered <- message
	<-s.release
	if message == s.fail {
		return errors.New("injected close failure")
	}
	return s.Store.Tx(message, fn)
}

func TestDrainCloseConcurrency(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	recorder := events.NewFake()
	env.rec = recorder
	const n = 7
	infos := make([]sessionpkg.Info, 0, n)
	for i := 0; i < n; i++ {
		b := env.createSessionBead(fmt.Sprintf("worker-%d", i), "worker")
		patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
		patch[poolManagedMetadataKey] = boolMetadata(true)
		if err := env.store.SetMetadataBatch(b.ID, patch); err != nil {
			t.Fatal(err)
		}
		infos = append(infos, env.sessionInfo(b.ID))
	}
	synctest.Test(t, func(t *testing.T) {
		s := &blockingDrainCloseStore{Store: env.store, entered: make(chan string, n), release: make(chan struct{}, n)}
		sw := testSeatWork(env.city, env.cfg, beads.SessionStore{Store: s}, nil)
		done := make(chan int, 1)
		go func() {
			done <- finalizeDrainAckStopPendingSessions(env.city, env.cfg, env.sp, beads.SessionStore{Store: s}, sw, infos, newFakeDrainOps(), env.dt, nil, env.clk, env.rec, io.Discard)
		}()
		synctest.Wait()
		if got := len(s.entered); got != 4 {
			t.Errorf("concurrent closes = %d, want 4", got)
		}
		var result int
		returned := false
		select {
		case result = <-done:
			returned = true
			t.Error("pass returned while closes were blocked")
		default:
		}
		// Release every close, including those waiting for a slot, so the old
		// serial implementation also exits cleanly after exposing the failure.
		for range n {
			s.release <- struct{}{}
		}
		if !returned {
			result = <-done
		}
		if result != n {
			t.Errorf("finalized = %d, want %d", result, n)
		}
		s.mu.Lock()
		peak := s.peak
		s.mu.Unlock()
		if peak != 4 {
			t.Errorf("peak concurrent closes = %d, want 4", peak)
		}
	})
	for _, info := range infos {
		b, err := env.store.Get(info.ID)
		if err != nil || b.Status != "closed" {
			t.Errorf("session %s: status %q, error %v; want closed", info.ID, b.Status, err)
		}
	}
	stopped := 0
	for _, event := range recorder.Events {
		if event.Type == events.SessionStopped {
			stopped++
		}
	}
	if stopped != n {
		t.Errorf("stopped events = %d, want %d", stopped, n)
	}
}

func TestDrainCloseFailureDoesNotBlockOthers(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	var infos []sessionpkg.Info
	for i := 0; i < 3; i++ {
		b := env.createSessionBead(fmt.Sprintf("worker-%d", i), "worker")
		patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
		patch[poolManagedMetadataKey] = boolMetadata(true)
		if err := env.store.SetMetadataBatch(b.ID, patch); err != nil {
			t.Fatal(err)
		}
		infos = append(infos, env.sessionInfo(b.ID))
	}
	s := &blockingDrainCloseStore{Store: env.store, entered: make(chan string, 3), release: make(chan struct{}, 3), fail: "gc: close session " + infos[1].ID}
	for range infos {
		s.release <- struct{}{}
	}
	got := finalizeDrainAckStopPendingSessions(env.city, env.cfg, env.sp, beads.SessionStore{Store: s}, testSeatWork(env.city, env.cfg, beads.SessionStore{Store: s}, nil), infos, newFakeDrainOps(), env.dt, nil, env.clk, env.rec, io.Discard)
	if got != 3 {
		t.Fatalf("finalized attempts = %d, want 3", got)
	}
	for i, info := range infos {
		b, err := env.store.Get(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		if closed := b.Status == "closed"; closed != (i != 1) {
			t.Errorf("session %d status = %s", i, b.Status)
		}
	}
}

func TestDrainCloseKeepsAssignedWorkAndHeldSeats(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	var infos []sessionpkg.Info
	for i := 0; i < 3; i++ {
		b := env.createSessionBead(fmt.Sprintf("worker-%d", i), "worker")
		patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
		patch[poolManagedMetadataKey] = boolMetadata(true)
		if i == 1 {
			patch["sleep_intent"] = "user-hold"
		}
		if err := env.store.SetMetadataBatch(b.ID, patch); err != nil {
			t.Fatal(err)
		}
		infos = append(infos, env.sessionInfo(b.ID))
	}
	work, err := env.store.Create(beads.Bead{Title: "assigned work", Type: "task", Status: "open", Assignee: infos[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	store := beads.SessionStore{Store: env.store}
	got := finalizeDrainAckStopPendingSessions(env.city, env.cfg, env.sp, store, testSeatWork(env.city, env.cfg, store, nil), infos, newFakeDrainOps(), env.dt, nil, env.clk, env.rec, io.Discard)
	if got != len(infos) {
		t.Errorf("finalized attempts = %d, want %d", got, len(infos))
	}
	for i, info := range infos {
		b, err := env.store.Get(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		if closed := b.Status == "closed"; closed != (i == 2) {
			t.Errorf("session %d status = %s", i, b.Status)
		}
	}
	work, err = env.store.Get(work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if work.Assignee != infos[0].ID {
		t.Errorf("assigned work moved to %q, want %q", work.Assignee, infos[0].ID)
	}
}
