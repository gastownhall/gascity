package main

// The close-time re-read (mc-3ixn3.16). The tick's SeatWork read is as fresh
// as its read, so a claim assigned to a seat after it was invisible to the
// tick's gates: the seat closed holding it, and an unrouted open claim was
// stranded on the closed row for good. Before a close, the closing seat's
// narrow identities are read again:
//
//   - live on the local legs (the SQLite binding, a native rig, the uncached
//     work store of a standalone controller or a one-shot pass);
//   - from the event-fed cache on a controller's work store and on a bd rig,
//     which costs no I/O. A bd-backed store is never read live here: one with
//     no cache leaves the tick's answer standing (mc-3ixn3.19/.20).
//
// A close a gate decided ("this seat holds nothing") is refused on a hit; a
// close that releases the seat's work anyway (a corpse, a stranded repair)
// releases what the re-read found too.
//
// The blocked read (blockedSeatWork) lists a seat's store-blocked claims for
// the releases that give them back. It reads a cached leg from the cache
// alone too, but lists a bd leg with no cache live: no other read lists a
// store-blocked claim there. A leg it cannot list in full is named in the
// release log (errBlockedUnread).

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
)

// seatLegRead is the read lateSeatWork makes of each leg (closeTimeLister).
type seatLegRead uint8

const (
	// closeReRead is the close-time re-read of a seat's claims in the
	// statuses asked.
	closeReRead seatLegRead = iota
	// blockedRead lists a seat's claims not closed, for the store-blocked
	// ones among them (blockedSeatWork).
	blockedRead
)

// errBlockedUnread is a leg the blocked read could not list in full
// (blockedFromCache): a store-blocked claim there may stay assigned to its
// holder.
var errBlockedUnread = errors.New("store-blocked claims not read in full")

// lateSeatWork reads, as read says, what the work scope's identities hold now
// across legs: rows in one of statuses ("" is every status but closed), not
// session or mail beads, that keep (when set) accepts. A leg the read could
// not list in full (errBlockedUnread) is named once in the error, beside what
// the read did list there.
func lateSeatWork(legs WorkLegs, scope workScope, statuses []string, keep func(beads.Store, beads.Bead) (bool, error), read seatLegRead) ([]seatWorkHit, error) {
	if err := legs.unusable(); err != nil {
		return nil, err
	}
	var hits []seatWorkHit
	var errs error
	legs.eachLeg(func(ref string, store beads.Store) {
		list := closeTimeLister(store, legs.isWork(store), read)
		if list == nil {
			return
		}
		var unread error
		for _, status := range statuses {
			for _, id := range scope.scopeIDs() {
				if id = strings.TrimSpace(id); id == "" {
					continue
				}
				items, err := list(beads.ListQuery{Assignee: id, Status: status, TierMode: beads.TierBoth})
				if errors.Is(err, errBlockedUnread) {
					unread, err = err, nil
				}
				errs = errors.Join(errs, err)
				for _, b := range items {
					if sessionpkg.IsSessionBeadOrRepairable(b) || beadmail.IsMessageBead(b) {
						continue
					}
					if keep != nil {
						ok, err := keep(store, b)
						if errs = errors.Join(errs, err); !ok || err != nil {
							continue
						}
					}
					hits = append(hits, seatWorkHit{store: store, bead: b})
				}
			}
		}
		if unread != nil {
			errs = errors.Join(errs, fmt.Errorf("leg %s: %w", releaseLogLegName(ref), unread))
		}
	})
	return hits, errs
}

// blockedSeatWork lists the store-blocked claims (storeBlocked) the work
// scope's identities hold across legs, which no status-filtered read returns:
// each identity is listed with no status, at the close-time re-read's cost
// (lateSeatWork's blockedRead), and the rows its store records blocked are
// kept.
func blockedSeatWork(legs WorkLegs, scope workScope) ([]seatWorkHit, error) {
	hits, err := lateSeatWork(legs, scope, []string{""}, nil, blockedRead)
	return slices.DeleteFunc(hits, func(h seatWorkHit) bool { return !storeBlocked(h.bead) }), err
}

// releaseLogLegName is how the release log names a leg: its store ref, or
// "city work store" for the city work store's, which is empty
// (storeref.WorkRef).
func releaseLogLegName(ref string) string {
	if ref == string(storeref.WorkRef) {
		return "city work store"
	}
	return ref
}

// closeTimeLister reads one leg for the re-read:
//   - the city work store from its event-fed cache when it has one (a
//     controller's), which costs no I/O, and live when the cache declines
//     the query, unless bd backs it;
//   - any other local leg live: the SQLite binding, a native rig, and the
//     uncached work store of a standalone controller or a one-shot pass;
//   - a bd-backed leg from its cache, or not at all when it has none or the
//     cache declines: the residual of mc-3ixn3.19/.20, where the tick's read
//     stands alone.
//
// The blocked read (blockedRead) lists not-closed at no more cost than the
// re-read: from the cache alone where the re-read reads the cache
// (blockedFromCache), and live where the re-read reads live. A bd leg with no
// cache (a one-shot command's, such as gc session close on a bd city) is read
// live too: the one-shot command's own seat read already lists it live, the
// blocked read is the one read that lists a store-blocked claim there, and it
// lists only the scope's identities.
//
// DoltliteReadStore is not a bd-backed leg here: storeBackedBy does not reach
// its embedded BdStore, and need not, since it lists by SQL in-process rather
// than by running bd. Its list filters on the raw status, as bd's does, so a
// cache over it primed in part holds no claim blocked before the prime:
// blockedFromCache reports that read as in part.
func closeTimeLister(store beads.Store, isWork bool, read seatLegRead) func(beads.ListQuery) ([]beads.Bead, error) {
	cache, cached := storeLayer[cachedLister](store)
	bd := storeBackedBy[*beads.BdStore](store)
	live := func(q beads.ListQuery) ([]beads.Bead, error) {
		q.Live = true
		return store.List(q)
	}
	switch {
	case cached && (isWork || bd) && read == blockedRead:
		return func(q beads.ListQuery) ([]beads.Bead, error) {
			return blockedFromCache(cache, bd, q, live)
		}
	case cached && (isWork || bd):
		return func(q beads.ListQuery) ([]beads.Bead, error) {
			if items, ok := cache.CachedList(q); ok || bd {
				return items, nil
			}
			return live(q)
		}
	case bd && read != blockedRead:
		return nil
	}
	return live
}

// cachedLister is a cache that answers a list from memory alone when it can
// (beads.CachingStore.CachedList).
type cachedLister interface {
	CachedList(beads.ListQuery) ([]beads.Bead, bool)
}

// blockedFromCache is the blocked read of a leg closeTimeLister reads from its
// cache: the claims of q's assignee that are not closed. A cache holding every
// row answers that itself. One primed in part (PrimeActive, a controller's
// until its full prime lands) answers only open and in_progress, and its open
// rows are not every store-blocked claim: they leave out one an event blocked
// since the prime, and, over a store whose list filters on the raw status
// (BdStore, DoltliteReadStore), every one blocked before it. So that read is
// never taken as whole:
//   - a bd leg is not read (errBlockedUnread): its open rows hold no claim
//     blocked before the prime, and bd is not read live here;
//   - any other leg answers with its open rows, which hold what a folding
//     store (NativeDoltStore) primed as open, and says the read was in part
//     (errBlockedUnread).
//
// When the cache answers neither (it is cold, or holds a dirty row), a bd leg
// is not read either, and any other leg is read live, as the re-read reads
// it.
func blockedFromCache(cache cachedLister, bd bool, q beads.ListQuery, live func(beads.ListQuery) ([]beads.Bead, error)) ([]beads.Bead, error) {
	q.Status = ""
	if items, ok := cache.CachedList(q); ok {
		return items, nil
	}
	if bd {
		return nil, fmt.Errorf("%w: its cache cannot answer, and a bd-backed leg is not read live here", errBlockedUnread)
	}
	open := q
	open.Status = "open"
	if items, ok := cache.CachedList(open); ok {
		return items, fmt.Errorf("%w: its cache was primed in part, and its open rows are not every store-blocked claim", errBlockedUnread)
	}
	return live(q)
}

// storeLayer finds the first layer of store, through the class, policy and
// cache wrappers, that is a T.
func storeLayer[T any](store beads.Store) (T, bool) {
	for i := 0; store != nil && i < 8; i++ {
		if t, ok := store.(T); ok {
			return t, true
		}
		switch v := store.(type) {
		case beads.SessionStore:
			store = v.Store
		case beads.WorkStore:
			store = v.Store
		case interface{ Backing() beads.Store }:
			store = v.Backing()
		case interface{ ConditionalWritesResolveTarget() beads.Store }:
			store = v.ConditionalWritesResolveTarget()
		default:
			store = nil
		}
	}
	var zero T
	return zero, false
}

func storeBackedBy[T any](store beads.Store) bool {
	_, ok := storeLayer[T](store)
	return ok
}

// appendUniqueSeatWork adds the rows of more that rows does not already hold.
func appendUniqueSeatWork(rows, more []seatWorkHit) []seatWorkHit {
	for _, m := range more {
		dup := false
		for _, r := range rows {
			if r.store == m.store && r.bead.ID == m.bead.ID {
				dup = true
				break
			}
		}
		if !dup {
			rows = append(rows, m)
		}
	}
	return rows
}
