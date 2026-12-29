package nudgequeue

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

func deferredTestItem(id string, deliverAfter time.Time) Item {
	return Item{
		ID: id, Agent: "alpha", SessionID: "s-1", ContinuationEpoch: "2", Source: "session",
		Message: "later", CreatedAt: deliverAfter, DeliverAfter: deliverAfter, ExpiresAt: deliverAfter.Add(time.Hour),
	}
}

// EnqueueDeferred writes the bytes the deferred-submit append always wrote: the
// item appended to pending and the buckets sorted, under the queue lock.
func TestStateFileQueueEnqueueDeferredWritesTheAppendBytes(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	earlier := deferredTestItem("nudge-early", now)
	later := deferredTestItem("nudge-late", now.Add(time.Minute))

	viaQueue := t.TempDir()
	queue := StateFileQueue{CityPath: viaQueue}
	for _, item := range []Item{later, earlier} {
		if err := queue.EnqueueDeferred(item); err != nil {
			t.Fatalf("EnqueueDeferred(%s): %v", item.ID, err)
		}
	}

	direct := t.TempDir()
	for _, item := range []Item{later, earlier} {
		if err := WithState(direct, func(state *State) error {
			state.Pending = append(state.Pending, item)
			SortState(state)
			return nil
		}); err != nil {
			t.Fatalf("WithState: %v", err)
		}
	}

	got, err := os.ReadFile(StatePath(viaQueue))
	if err != nil {
		t.Fatalf("reading the queue's state.json: %v", err)
	}
	want, err := os.ReadFile(StatePath(direct))
	if err != nil {
		t.Fatalf("reading the direct state.json: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("state.json =\n%s\nwant\n%s", got, want)
	}
	state, err := LoadState(viaQueue)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if len(state.Pending) != 2 || state.Pending[0].ID != "nudge-early" {
		t.Fatalf("pending = %+v, want nudge-early then nudge-late", state.Pending)
	}
}

// The deferred append keeps no idempotence: the same id twice is two entries.
func TestStateFileQueueEnqueueDeferredDoesNotDeduplicate(t *testing.T) {
	city := t.TempDir()
	queue := StateFileQueue{CityPath: city}
	item := deferredTestItem("nudge-twice", time.Now().UTC())
	for range 2 {
		if err := queue.EnqueueDeferred(item); err != nil {
			t.Fatalf("EnqueueDeferred: %v", err)
		}
	}
	state, err := LoadState(city)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if len(state.Pending) != 2 {
		t.Fatalf("pending = %d entries, want 2", len(state.Pending))
	}
}

// Items enqueued in sequence for one session keep their enqueue order when the
// clock stamps them with one instant (a coarse clock, here a frozen one): the
// ids run against the enqueue order, so only the queue's own stamping can keep
// it. An item for another session is not restamped.
func TestStateFileQueueEnqueueDeferredKeepsEnqueueOrderOnAFrozenClock(t *testing.T) {
	frozen := time.Date(2026, 12, 2, 3, 3, 17, 837811200, time.UTC)
	city := t.TempDir()
	queue := StateFileQueue{CityPath: city}
	other := deferredTestItem("nudge-other", frozen)
	other.SessionID = "s-2"
	sequence := []Item{
		deferredTestItem("nudge-c", frozen),
		deferredTestItem("nudge-b", frozen),
		deferredTestItem("nudge-a", frozen),
	}
	for _, item := range append([]Item{other}, sequence...) {
		if err := queue.EnqueueDeferred(item); err != nil {
			t.Fatalf("EnqueueDeferred(%s): %v", item.ID, err)
		}
	}
	state, err := LoadState(city)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	var got []string
	for _, item := range state.Pending {
		if item.SessionID == "s-1" {
			got = append(got, item.ID)
		}
		if item.ID == other.ID && !item.CreatedAt.Equal(frozen) {
			t.Errorf("%s created at %s, want it left at %s", item.ID, item.CreatedAt, frozen)
		}
	}
	if want := []string{"nudge-c", "nudge-b", "nudge-a"}; !slices.Equal(got, want) {
		t.Fatalf("pending order for s-1 = %v, want the enqueue order %v", got, want)
	}
}

// WithdrawQueuedWaitNudges is WithdrawWaitNudges over the queue's shadow store:
// with one, the shadow is closed as wait-canceled before the entry is removed;
// without one, the entry is removed alone.
func TestStateFileQueueWithdrawQueuedWaitNudges(t *testing.T) {
	for _, withShadows := range []bool{true, false} {
		name := "without shadows"
		if withShadows {
			name = "with shadows"
		}
		t.Run(name, func(t *testing.T) {
			city := t.TempDir()
			store := beads.NewMemStore()
			item := deferredTestItem("wait-w1-0-1", time.Now().UTC())
			beadID, _, err := NewStore(beads.NudgesStore{Store: store}).Save(item)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			item.BeadID = beadID
			if err := (StateFileQueue{CityPath: city}).EnqueueDeferred(item); err != nil {
				t.Fatalf("EnqueueDeferred: %v", err)
			}
			queue := StateFileQueue{CityPath: city}
			if withShadows {
				queue.Shadows = beadstest.Nudges(store)
			}
			if err := queue.WithdrawQueuedWaitNudges([]string{item.ID}); err != nil {
				t.Fatalf("WithdrawQueuedWaitNudges: %v", err)
			}
			state, err := LoadState(city)
			if err != nil {
				t.Fatalf("LoadState: %v", err)
			}
			if len(state.Pending) != 0 {
				t.Fatalf("pending = %+v, want the wait nudge withdrawn", state.Pending)
			}
			shadow, err := store.Get(beadID)
			if err != nil {
				t.Fatalf("Get shadow: %v", err)
			}
			if closed := shadow.Status == "closed"; closed != withShadows {
				t.Fatalf("shadow status = %q, want closed only when the queue holds the shadow store", shadow.Status)
			}
		})
	}
}

// Kills a snapshot that takes the queue lock or runs maintenance: Snapshot
// reads state.json as is, under a held lock, expired items included.
func TestStateFileQueueSnapshot(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	city := t.TempDir()
	pending := deferredTestItem("p", now)
	expired := deferredTestItem("x", now.Add(-2*time.Hour))
	inFlight := deferredTestItem("f", now)
	if err := WithState(city, func(state *State) error {
		state.Pending = []Item{pending, expired}
		state.InFlight = []Item{inFlight}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockState(city, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	state, err := StateFileQueue{CityPath: city}.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot under a held lock: %v", err)
	}
	if len(state.Pending) != 2 || len(state.InFlight) != 1 || len(state.Dead) != 0 {
		t.Fatalf("Snapshot = %d pending, %d in flight, %d dead; want 2, 1, 0: as stored, unmaintained", len(state.Pending), len(state.InFlight), len(state.Dead))
	}
}
