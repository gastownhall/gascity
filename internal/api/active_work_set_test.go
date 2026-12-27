package api

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// naiveActiveBead is the per-identity, per-store search the shared set
// replaces: identity order first, then store order, then newest first.
func naiveActiveBead(t *testing.T, stores []beads.Store, identities []string) string {
	t.Helper()
	for _, identity := range identities {
		for _, store := range stores {
			rows, err := store.List(activeWorkQuery(identity))
			if err != nil {
				t.Fatalf("naive List(%s): %v", identity, err)
			}
			if len(rows) > 0 {
				return rows[0].ID
			}
		}
	}
	return ""
}

// TestActiveWorkLookupReadsEachStoreOncePerResponse: a list response whose
// rows each carry several identities reads each work store once, not once per
// row, identity and store, and every row still resolves the bead the
// per-identity search would: identity order first, then store order, then
// newest first.
func TestActiveWorkLookupReadsEachStoreOncePerResponse(t *testing.T) {
	alpha := &slowActiveWorkStore{Store: beads.NewMemStore()}
	beta := &slowActiveWorkStore{Store: beads.NewMemStore()}
	const rows = 40
	identities := func(i int) []string {
		return []string{
			fmt.Sprintf("sess-%d", i),
			fmt.Sprintf("worker-%d", i),
			fmt.Sprintf("alias-%d", i),
			"worker-template",
		}
	}
	for i := range rows {
		ids := identities(i)
		switch i % 5 {
		case 0: // work in the first store under the session id
			addActiveWork(t, alpha.Store, ids[0])
		case 1: // work in the second store only, under the session name
			addActiveWork(t, beta.Store, ids[1])
		case 2: // a lower-priority identity in the first store loses to a
			// higher-priority one in the second
			addActiveWork(t, alpha.Store, ids[2])
			addActiveWork(t, beta.Store, ids[0])
		case 3: // two beads for one identity: the newest wins
			addActiveWork(t, alpha.Store, ids[1])
			addActiveWork(t, alpha.Store, ids[1])
		}
	}
	// Open work assigned to a row's identity is not active work.
	if _, err := alpha.Create(beads.Bead{Title: "open", Assignee: "sess-4"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"alpha": alpha, "beta": beta}
	srv := New(fs)
	lookup := newTestActiveWorkLookup(t)
	alpha.reads.Store(0)
	beta.reads.Store(0)

	for i := range rows {
		ids := identities(i)
		want := naiveActiveBead(t, []beads.Store{alpha.Store, beta.Store}, ids)
		if got := srv.findActiveBeadForAssignees(lookup, "", ids...); got != want {
			t.Errorf("row %d active bead = %q, want %q", i, got, want)
		}
	}

	if a, b := alpha.reads.Load(), beta.reads.Load(); a != 1 || b != 1 {
		t.Fatalf("store reads = %d, %d; want 1 each for %d rows of %d identities (per-identity reads would be up to %d each)", a, b, rows, len(identities(0)), rows*len(identities(0)))
	}
	if errs := lookup.failures(); len(errs) != 0 {
		t.Fatalf("failures = %q, want none", errs)
	}
}

// TestActiveWorkListRoutesReadAStoreOncePerResponse: each list endpoint
// reads the work store once per response however many active rows it has.
func TestActiveWorkListRoutesReadAStoreOncePerResponse(t *testing.T) {
	for _, route := range activeWorkListRoutes {
		t.Run(route.name, func(t *testing.T) {
			work := &faultyActiveWorkStore{Store: beads.NewMemStore()}
			fs := newActiveWorkListState(t, work)
			for i := range 10 {
				createTestSession(t, fs.cityBeadStore, fs.sp, fmt.Sprintf("Extra%d", i))
			}
			h := route.handler(t, fs, New(fs))

			body, _ := getActiveWorkList(t, h, httptest.NewRequest("GET", route.path(fs), nil))
			if len(body.ActiveWorkErrors) > 0 || body.Partial {
				t.Fatalf("active_work_errors = %q, partial_errors = %q; want none", body.ActiveWorkErrors, body.PartialErrors)
			}
			if got := work.reads.Load(); got != 1 {
				t.Fatalf("store reads for a response of %d rows = %d, want 1", len(body.Items), got)
			}
		})
	}
}

// TestActiveWorkLookupBacksOffAFailingStore: once a store's live read fails,
// later responses do not read it again until its backoff ends, and report
// why; each further failure doubles the backoff, and a successful read
// clears it.
func TestActiveWorkLookupBacksOffAFailingStore(t *testing.T) {
	work := &faultyActiveWorkStore{Store: beads.NewMemStore(), err: errors.New("bd list: too many requests")}
	want := addActiveWork(t, work.Store, "worker")
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"myrig": work}
	srv := New(fs)
	respond := func() (string, []string) {
		lookup := srv.newActiveWorkLookup(context.Background())
		got := srv.findActiveBeadForAssignees(lookup, "myrig", "worker")
		return got, lookup.failures()
	}
	synctest.Test(t, func(t *testing.T) {
		if got, errs := respond(); got != "" || len(errs) != 1 || work.reads.Load() != 1 {
			t.Fatalf("first response: bead %q, failures %q, reads %d; want none, the failed read, 1", got, errs, work.reads.Load())
		}
		_, errs := respond()
		if work.reads.Load() != 1 {
			t.Fatalf("reads within the backoff = %d, want 1", work.reads.Load())
		}
		if len(errs) != 1 || !strings.Contains(errs[0], "next read in") || !strings.Contains(errs[0], `"myrig"`) {
			t.Fatalf("failures within the backoff = %q, want the backoff of myrig named", errs)
		}

		<-time.After(activeWorkBackoffBase)
		respond()
		if work.reads.Load() != 2 {
			t.Fatalf("reads after the backoff = %d, want 2", work.reads.Load())
		}
		<-time.After(activeWorkBackoffBase)
		respond()
		if work.reads.Load() != 2 {
			t.Fatalf("reads within the doubled backoff = %d, want 2", work.reads.Load())
		}

		<-time.After(activeWorkBackoffBase)
		work.err = nil
		if got, errs := respond(); got != want || len(errs) != 0 || work.reads.Load() != 3 {
			t.Fatalf("after the doubled backoff: bead %q, failures %q, reads %d; want %q, none, 3", got, errs, work.reads.Load(), want)
		}
		work.err = errors.New("bd list: too many requests")
		respond()
		<-time.After(activeWorkBackoffBase)
		respond()
		if work.reads.Load() != 5 {
			t.Fatalf("reads = %d, want 5: a success resets the backoff to its base", work.reads.Load())
		}
	})
}

// TestActiveWorkLookupBackoffCapped: consecutive failures stop doubling the
// backoff at activeWorkBackoffMax.
func TestActiveWorkLookupBackoffCapped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b activeWorkBackoff
		for range 20 {
			b.failed("myrig")
		}
		if got := b.remaining("myrig"); got != activeWorkBackoffMax {
			t.Fatalf("backoff after 20 failures = %s, want the %s cap", got, activeWorkBackoffMax)
		}
		b.succeeded("myrig")
		if got := b.remaining("myrig"); got != 0 {
			t.Fatalf("backoff after a success = %s, want none", got)
		}
	})
}

// TestActiveWorkListRoutesShareTheBackoff: list endpoints share the server's
// backoff, so a failed read in one response spares the store the next
// response's read.
func TestActiveWorkListRoutesShareTheBackoff(t *testing.T) {
	for _, route := range activeWorkListRoutes {
		t.Run(route.name, func(t *testing.T) {
			work := &faultyActiveWorkStore{Store: beads.NewMemStore(), err: errors.New("bd list: too many requests")}
			fs := newActiveWorkListState(t, work)
			h := route.handler(t, fs, New(fs))

			getActiveWorkList(t, h, httptest.NewRequest("GET", route.path(fs), nil))
			body, _ := getActiveWorkList(t, h, httptest.NewRequest("GET", route.path(fs), nil))

			if got := work.reads.Load(); got != 1 {
				t.Fatalf("store reads over two responses = %d, want 1: the second is backed off", got)
			}
			route.checkActiveWorkFailure(t, body, "myrig")
		})
	}
}

// slowStoreBackoffResponses runs n list responses' lookups of every store
// against the real clock, as a server does, and waits for the reads of slow
// that the budget abandoned to return before the test ends.
func slowStoreBackoffResponses(t *testing.T, srv *Server, n int, slow ...*slowActiveWorkStore) []string {
	t.Helper()
	t.Cleanup(func() {
		for _, store := range slow {
			store.waitReads()
		}
	})
	var errs []string
	for range n {
		lookup := srv.newActiveWorkLookup(context.Background())
		srv.findActiveBeadForAssignees(lookup, "", "nobody")
		errs = append(errs, lookup.failures()...)
	}
	return errs
}

// TestActiveWorkLookupBacksOffASlowStoreReadAfterAFastOne: a store slower
// than the budget is backed off even when another store's read, which any
// read charges to the budget however quick, comes first in the response.
// It runs on the real clock: under synctest a quick read spends exactly
// nothing, which hid the case.
func TestActiveWorkLookupBacksOffASlowStoreReadAfterAFastOne(t *testing.T) {
	pinStatusStoreReadTimeout(t, 400*time.Millisecond)
	const delay = time.Second
	alpha := beads.NewMemStore() // sorts first and answers at once
	beta := &slowActiveWorkStore{Store: beads.NewMemStore(), delay: delay}
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"alpha": alpha, "beta": beta}
	srv := New(fs)

	errs := slowStoreBackoffResponses(t, srv, 3, beta)

	if got := beta.reads.Load(); got != 1 {
		t.Fatalf("live reads of the slow store over 3 responses = %d, want 1: the timeout backs it off", got)
	}
	if len(errs) != 3 || !strings.Contains(errs[1], "next read in") || !strings.Contains(errs[1], `"beta"`) {
		t.Fatalf("failures = %q, want the timeout, then the backoff of beta named twice", errs)
	}
}

// TestActiveWorkLookupDoesNotBackOffAStoreEarlierReadsStarved: a read cut
// short because earlier reads in the response spent most of the budget is
// not the store's fault, so it is not backed off and the next response reads
// it again.
func TestActiveWorkLookupDoesNotBackOffAStoreEarlierReadsStarved(t *testing.T) {
	pinStatusStoreReadTimeout(t, 400*time.Millisecond)
	const delay = time.Second
	alpha := &slowActiveWorkStore{Store: beads.NewMemStore(), delay: 300 * time.Millisecond} // more than half the budget
	beta := &slowActiveWorkStore{Store: beads.NewMemStore(), delay: delay}
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"alpha": alpha, "beta": beta}
	srv := New(fs)

	errs := slowStoreBackoffResponses(t, srv, 2, alpha, beta)

	if a, b := alpha.reads.Load(), beta.reads.Load(); a != 2 || b != 2 {
		t.Fatalf("live reads over 2 responses = %d, %d; want 2 each: neither store is backed off", a, b)
	}
	for _, err := range errs {
		if strings.Contains(err, "next read in") || !strings.Contains(err, "earlier reads had spent") {
			t.Fatalf("failures = %q, want each to blame the budget earlier reads spent, none a backoff", errs)
		}
	}
}

// TestActiveWorkLookupKeepsAPartialSetAndDoesNotBackOff: a read that returns
// a partial result, such as one row that does not decode, is reported, but
// its decoded rows still answer the rows they hold, a row they miss resolves
// no work-store bead, and the store is not backed off: the next response
// reads it again.
func TestActiveWorkLookupKeepsAPartialSetAndDoesNotBackOff(t *testing.T) {
	work := &faultyActiveWorkStore{Store: beads.NewMemStore(), err: &beads.PartialResultError{Op: "bd list", Err: errors.New("bad row")}}
	held := addActiveWork(t, work.Store, "held")
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"myrig": work}
	srv := New(fs)

	for i := range 2 {
		lookup := srv.newActiveWorkLookup(context.Background())
		if got := srv.findActiveBeadForAssignees(lookup, "myrig", "held"); got != held {
			t.Fatalf("response %d: decoded row's bead = %q, want %q", i, got, held)
		}
		if got := srv.findActiveBeadForAssignees(lookup, "myrig", "missed"); got != "" {
			t.Fatalf("response %d: a row the partial set misses = %q, want none", i, got)
		}
		errs := lookup.failures()
		if len(errs) != 1 || !strings.Contains(errs[0], `rig "myrig"`) || !strings.Contains(errs[0], "bad row") {
			t.Fatalf("response %d: failures = %q, want the partial read of myrig once", i, errs)
		}
	}
	if got := work.reads.Load(); got != 2 {
		t.Fatalf("reads over 2 responses = %d, want 2: a partial result does not back the store off", got)
	}
}

// TestActiveWorkLookupBackedOffStoreDoesNotWaitOnItsDirtyCache: a backed-off
// store's dirty cache is not refreshed, so the response spends none of the
// budget waiting on the store the backoff is sparing, and the failure names
// the backoff.
func TestActiveWorkLookupBackedOffStoreDoesNotWaitOnItsDirtyCache(t *testing.T) {
	pinStatusStoreReadTimeout(t, time.Second)
	cache, backing, _ := newDirtyActiveWorkCache(t, "worker")
	backing.delay = 750 * time.Millisecond
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"myrig": cache}
	srv := New(fs)
	synctest.Test(t, func(t *testing.T) {
		srv.activeWorkBackoff.failed("myrig")
		lookup := srv.newActiveWorkLookup(context.Background())
		start := time.Now()
		if got := srv.findActiveBeadForAssignees(lookup, "myrig", "worker"); got != "" {
			t.Fatalf("row = %q, want none while the store is backed off", got)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Errorf("backed-off store took %s, want no wait on its cache's refresh", elapsed)
		}
		if errs := lookup.failures(); len(errs) != 1 || !strings.Contains(errs[0], "next read in") {
			t.Fatalf("failures = %q, want the backoff named", errs)
		}
	})
}

// TestFormatSpent: the budget earlier reads spent renders to the millisecond,
// and a spend under a millisecond reads "under 1ms", not "0s".
func TestFormatSpent(t *testing.T) {
	for _, c := range []struct {
		in   time.Duration
		want string
	}{
		{0, "under 1ms"},
		{999 * time.Microsecond, "under 1ms"},
		{time.Millisecond, "1ms"},
		{1499 * time.Microsecond, "1ms"},
		{1500 * time.Millisecond, "1.5s"},
	} {
		if got := formatSpent(c.in); got != c.want {
			t.Errorf("formatSpent(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestActiveWorkLookupPartialMissHoldsPriority pins that a partial set's
// miss stops the search: the undecoded rows of an earlier store may hold the
// identity's winning bead, so a later store's hit must not stand in for it.
func TestActiveWorkLookupPartialMissHoldsPriority(t *testing.T) {
	a := &faultyActiveWorkStore{Store: beads.NewMemStore(), err: &beads.PartialResultError{Op: "bd list", Err: errors.New("bad row")}}
	addActiveWork(t, a.Store, "someone-else")
	z := beads.NewMemStore()
	addActiveWork(t, z, "worker")
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"a": a, "z": z}
	srv := New(fs)
	lookup := srv.newActiveWorkLookup(context.Background())
	if got := srv.findActiveBeadForAssignees(lookup, "", "worker"); got != "" {
		t.Fatalf("active bead = %q, want none: a's undecoded rows may hold worker's winning bead", got)
	}
}

// TestActiveWorkLookupBackedOffStoreCleanCacheStillAnswers pins that a
// backoff skips only the live read: a clean cache still answers, the common
// case on a cached in-process lane.
func TestActiveWorkLookupBackedOffStoreCleanCacheStillAnswers(t *testing.T) {
	mem := beads.NewMemStore()
	want := addActiveWork(t, mem, "worker")
	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"myrig": cache}
	srv := New(fs)
	srv.activeWorkBackoff.failed("myrig")
	lookup := srv.newActiveWorkLookup(context.Background())
	if got := srv.findActiveBeadForAssignees(lookup, "myrig", "worker"); got != want {
		t.Fatalf("row = %q, want %q from the clean cache while the store is backed off", got, want)
	}
	if errs := lookup.failures(); len(errs) != 0 {
		t.Fatalf("failures = %q, want none", errs)
	}
}

// TestActiveWorkLookupClientGoneDoesNotBackOff pins that a read canceled by
// the client leaving is reported but does not back the store off: the store
// did not fail.
func TestActiveWorkLookupClientGoneDoesNotBackOff(t *testing.T) {
	fs := newFakeState(t)
	fs.stores = map[string]beads.Store{"myrig": &faultyActiveWorkStore{Store: beads.NewMemStore()}}
	srv := New(fs)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lookup := srv.newActiveWorkLookup(ctx)
	srv.findActiveBeadForAssignees(lookup, "myrig", "worker")
	if errs := lookup.failures(); len(errs) != 1 {
		t.Fatalf("failures = %q, want the canceled read", errs)
	}
	if got := srv.activeWorkBackoff.remaining("myrig"); got != 0 {
		t.Fatalf("backoff after a client disconnect = %s, want none", got)
	}
}
