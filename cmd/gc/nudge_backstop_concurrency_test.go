package main

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
)

// Block the first marker write for each session until the test releases
// the whole pass. Record the calls on either side of the store boundary.
type blockedBackstopStore struct {
	*beads.MemStore
	release chan struct{}
	mu      sync.Mutex
	steps   map[string][]string
}

func (s *blockedBackstopStore) record(id, step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps[id] = append(s.steps[id], step)
}

func (s *blockedBackstopStore) Get(id string) (beads.Bead, error) {
	s.record(strings.TrimPrefix(id, "work-"), "read")
	return s.MemStore.Get(id)
}

func (s *blockedBackstopStore) SetMetadataBatch(id string, patch map[string]string) error {
	if _, ok := patch[idleClaimNudgeHoldKey]; ok {
		s.record(id, "clear hold")
		<-s.release
	} else {
		s.record(id, "attempt "+patch[idleClaimNudgeCountKey])
	}
	return s.MemStore.SetMetadataBatch(id, patch)
}

type backstopBusyRuntime struct {
	*runtime.Fake
	store *blockedBackstopStore
}

func (p backstopBusyRuntime) Nudge(name string, _ []runtime.ContentBlock) error {
	p.store.record(name, "deliver")
	return runtime.ErrSessionBusy
}

func TestNudgeBackstopConcurrency(t *testing.T) {
	for _, count := range []int{2, 12} {
		t.Run(fmt.Sprintf("%d sessions", count), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				last := now.Add(-idleClaimNudgeGrace).UTC().Format(time.RFC3339)
				sp := runtime.NewFake()
				var rows, work []beads.Bead
				for i := range count {
					id := fmt.Sprintf("session-%d", i)
					if err := sp.Start(context.Background(), id, runtime.Config{}); err != nil {
						t.Fatal(err)
					}
					row := idleClaimPoolSession()
					row.ID = id
					row.Metadata["session_name"] = id
					row.Metadata[testTriggerBeadIDKey] = "work-" + id
					row.Metadata[idleClaimNudgeTriggerKey] = "work-" + id
					row.Metadata[idleClaimNudgeAtKey] = last
					row.Metadata[idleClaimNudgeHoldKey] = backstopHoldPendingInteraction + " " + last
					rows = append(rows, row)
					work = append(work, beads.Bead{ID: "work-" + id, Status: "open"})
				}
				store := &blockedBackstopStore{
					MemStore: beads.NewMemStoreFrom(0, slices.Concat(rows, work), nil),
					release:  make(chan struct{}),
					steps:    make(map[string][]string),
				}
				// A repeated row must not start a second delivery, even when
				// the first delivery refunds its reservation.
				if count > 2 {
					rows = append(rows, rows[0])
				}
				var out bytes.Buffer
				done := make(chan struct{})
				go func() {
					defer close(done)
					nudgeStalledPoolClaims(backstopBusyRuntime{sp, store}, idleClaimTestCfg(), store, rows, work, nil, now, liveClaimDrain(store, nil), &out)
				}()
				synctest.Wait()
				// Every worker is now blocked inside SetMetadataBatch.
				if got, want := len(store.steps), min(count, 5); got != want {
					t.Errorf("sessions in flight = %d, want %d", got, want)
				}
				close(store.release)
				<-done
				want := []string{"read", "clear hold", "attempt 1", "deliver", "attempt 0"}
				for _, row := range rows {
					if got := store.steps[row.ID]; !slices.Equal(got, want) {
						t.Errorf("%s steps = %v, want %v", row.ID, got, want)
					}
					if got := row.Metadata[idleClaimNudgeAtKey]; got != last {
						t.Errorf("%s refunded timestamp = %q, want %q", row.ID, got, last)
					}
				}
				if got := strings.Count(out.String(), "without spending an attempt\n"); got != count {
					t.Errorf("got %d deferrals, want %d: %q", got, count, out.String())
				}
			})
		})
	}
}
