package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// nudgeObservationReads records the store work an observation performs.
type nudgeObservationReads struct {
	beads.Store
	gets   []string
	lists  int
	getErr error
}

func (s *nudgeObservationReads) Get(id string) (beads.Bead, error) {
	s.gets = append(s.gets, id)
	if s.getErr != nil {
		return beads.Bead{}, s.getErr
	}
	return s.Store.Get(id)
}

func (s *nudgeObservationReads) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.lists++
	return s.Store.List(q)
}

func TestNudgeObserveByID(t *testing.T) {
	for _, scenario := range []string{"steady", "delivery", "dead", "missing", "closed", "generation", "epoch", "store-error"} {
		t.Run(scenario, func(t *testing.T) {
			backing := beads.NewMemStore()
			b, err := backing.Create(beads.Bead{Type: session.BeadType, Status: "open", Labels: []string{session.LabelSession}, Metadata: map[string]string{
				"session_name": "worker-session", "state": "active", "continuation_epoch": "1",
			}})
			if err != nil {
				t.Fatal(err)
			}
			sp := runtime.NewFake()
			if err := sp.Start(context.Background(), "worker-session", runtime.Config{}); err != nil {
				t.Fatal(err)
			}
			if err := sp.SetMeta("worker-session", "GC_SESSION_ID", b.ID); err != nil {
				t.Fatal(err)
			}
			if err := sp.SetMeta("worker-session", "GC_CONTINUATION_EPOCH", "1"); err != nil {
				t.Fatal(err)
			}
			target := nudgeTarget{cityPath: t.TempDir(), sessionName: "worker-session", sessionID: b.ID, continuationEpoch: "1"}
			store := &nudgeObservationReads{Store: backing}
			wantRunning, wantResolve := true, false
			switch scenario {
			case "dead":
				if err := sp.Stop("worker-session"); err != nil {
					t.Fatal(err)
				}
				wantRunning = false
			case "missing":
				target.sessionID = "gone-id"
				wantRunning, wantResolve = false, true
			case "closed":
				if err := backing.Close(b.ID); err != nil {
					t.Fatal(err)
				}
				wantResolve = true
			case "generation":
				if err := sp.SetMeta("worker-session", "GC_SESSION_ID", "replacement-id"); err != nil {
					t.Fatal(err)
				}
				wantRunning, wantResolve = false, true
			case "epoch":
				if err := sp.SetMeta("worker-session", "GC_CONTINUATION_EPOCH", "2"); err != nil {
					t.Fatal(err)
				}
				wantRunning, wantResolve = false, true
			case "store-error":
				store.getErr = errors.New("store unavailable")
			}
			// Repeated calls must each read the current row, without resolving
			// its name again or retaining the previous observation.
			for observation := range 2 {
				if scenario == "steady" && observation == 1 {
					if err := backing.SetMetadata(b.ID, "state", string(session.StateSuspended)); err != nil {
						t.Fatal(err)
					}
				}
				store.gets, store.lists = nil, 0
				var obs worker.LiveObservation
				if scenario == "delivery" {
					var handle worker.Handle
					handle, err = workerHandleForNudgeTarget(target, store, sp)
					if err == nil {
						obs, err = worker.ObserveHandle(context.Background(), handle)
					}
				} else {
					obs, err = workerObserveNudgeTarget(target, store, sp)
				}
				if scenario == "store-error" {
					if !errors.Is(err, store.getErr) || store.lists != 0 || len(store.gets) != 1 {
						t.Fatalf("error/read counts = %v/%v/%d, want store error, one Get, no List", err, store.gets, store.lists)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if obs.Running != wantRunning {
					t.Fatalf("Running = %v, want %v", obs.Running, wantRunning)
				}
				if scenario == "steady" && obs.Suspended != (observation == 1) {
					t.Fatalf("Suspended = %v on observation %d, want fresh row state", obs.Suspended, observation)
				}
				if wantResolve {
					if store.lists == 0 {
						t.Fatal("did not re-resolve session by name")
					}
				} else if !slices.Equal(store.gets, []string{b.ID}) || store.lists != 0 {
					t.Fatalf("Get IDs/List count = %v/%d, want [%s]/0", store.gets, store.lists, b.ID)
				}
				if scenario == "generation" || scenario == "epoch" || scenario == "missing" {
					if _, err := workerHandleForNudgeTarget(target, store, sp); !errors.Is(err, runtime.ErrSessionNotFound) {
						t.Fatalf("delivery handle error = %v, want stale generation refused", err)
					}
				}
			}
		})
	}
}
