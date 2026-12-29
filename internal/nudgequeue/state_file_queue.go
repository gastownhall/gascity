package nudgequeue

import (
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// StateFileQueue is the two verbs of the city's state.json nudge queue that
// packages below cmd/gc write through: the deferred-submit append and the
// wait-nudge withdrawal. cmd/gc's file queue delegates these two verbs here, so
// each has exactly one implementation. Snapshot is its lock-free read.
type StateFileQueue struct {
	// CityPath is the city whose queue this is.
	CityPath string
	// Shadows is the nudges-class store holding the queue's shadow beads; the
	// zero handle means the withdrawal removes queue entries and touches no
	// shadow.
	Shadows beads.NudgesStore
}

// EnqueueDeferred appends item to the pending bucket. It runs no maintenance,
// writes no shadow and does not check for a duplicate id: a deferred submit
// mints a fresh id for every message. When item's CreatedAt equals that of a
// pending item with another id for the same agent and session, which a clock
// coarser than the gap between two enqueues stamps, item is stamped a
// nanosecond later until it is unique, so the order of the two stays the order
// they were enqueued in instead of falling to their random ids (SortState).
func (q StateFileQueue) EnqueueDeferred(item Item) error {
	return WithStateFor(q.CityPath, "enqueue_deferred", func(state *State) error {
		item.CreatedAt = createdAfterTies(state.Pending, item)
		state.Pending = append(state.Pending, item)
		SortState(state)
		return nil
	})
}

// createdAfterTies is item's CreatedAt moved forward a nanosecond at a time
// until no item in pending with another id for the same agent and session
// carries it: the id cannot break a tie with an item of its own id, so a copy
// of one is no tie. An unset CreatedAt stays unset.
func createdAfterTies(pending []Item, item Item) time.Time {
	created := item.CreatedAt
	if created.IsZero() {
		return created
	}
	for tied := true; tied; {
		tied = false
		for _, queued := range pending {
			if queued.ID != item.ID && queued.Agent == item.Agent && queued.SessionID == item.SessionID && queued.CreatedAt.Equal(created) {
				created, tied = created.Add(time.Nanosecond), true
				break
			}
		}
	}
	return created
}

// WithdrawQueuedWaitNudges withdraws the pending and in-flight wait nudges
// ids (WithdrawWaitNudges).
func (q StateFileQueue) WithdrawQueuedWaitNudges(ids []string) error {
	return WithdrawWaitNudges(q.Shadows, q.CityPath, ids)
}

// Snapshot reads the whole queue without the lock. It runs no maintenance,
// so it may be stale.
func (q StateFileQueue) Snapshot() (State, error) {
	return LoadState(q.CityPath)
}
