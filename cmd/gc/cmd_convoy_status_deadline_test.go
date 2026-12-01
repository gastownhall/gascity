package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// stubDeadlineSeams shortens localReadDeadline to 50ms and installs an
// afterAbandonedLocalRead hook the test can wait on, so a test can observe a
// timeout quickly and restore the store factory seam only after the abandoned
// leg has finished using it. It returns the release channel the stub factory
// blocks on and the channel the abandoned hook closes.
func stubDeadlineSeams(t *testing.T) (release, abandoned chan struct{}) {
	t.Helper()
	t.Setenv("GC_DEBUG", "")
	restoreDeadline := localReadDeadline
	localReadDeadline = 50 * time.Millisecond
	t.Cleanup(func() { localReadDeadline = restoreDeadline })

	release = make(chan struct{})
	abandoned = make(chan struct{})
	restoreAbandoned := afterAbandonedLocalRead
	afterAbandonedLocalRead = func() { close(abandoned) }
	t.Cleanup(func() { afterAbandonedLocalRead = restoreAbandoned })
	return release, abandoned
}

// waitForAbandonedLocalRead releases a blocked stub and waits for the
// deadline-bounded leg's goroutine to finish, so the test may restore package
// seams without racing the abandoned leg (see afterAbandonedLocalRead).
func waitForAbandonedLocalRead(t *testing.T, release, abandoned chan struct{}) {
	t.Helper()
	close(release)
	select {
	case <-abandoned:
	case <-time.After(10 * time.Second):
		t.Fatal("the abandoned local leg did not finish after its stub was released")
	}
}

// warmConvoyStatusLocalLeg runs one unbounded local convoy status read on the
// city, so the deadline-bounded run that follows starts warm: a fresh city's
// first store open pays the builtin-runtime-assets self-heal on top of the
// config load, and a 50ms test deadline must not race those. The convoy will
// not be found in the real store; the read's exit code is irrelevant here.
func warmConvoyStatusLocalLeg(t *testing.T, cityPath, convoyID string) {
	t.Helper()
	routeConvoyStatus(cityPath, convoyID, nil, "", false, io.Discard, io.Discard)
}

// TestConvoyStatusLocalLegTimesOutOnBlockedStoreOpen pins #5715, AC-1: on the
// local (fallback) leg — the steady-state path of a supervisor-managed city
// with no [api] port — a convoy status whose store open stalls must fail
// within the deadline with a diagnostic naming the command, the deadline, the
// stalled phase and the route, writing nothing to stdout, instead of wedging
// silently forever with zero bytes of output.
func TestConvoyStatusLocalLegTimesOutOnBlockedStoreOpen(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	warmConvoyStatusLocalLeg(t, cityPath, "cv-1")
	release, abandoned := stubDeadlineSeams(t)

	var opens, opensWithoutDeadline atomic.Int32
	restoreFactory := openStoreFactoryForCity
	openStoreFactoryForCity = func(ctx context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		opens.Add(1)
		if _, ok := ctx.Deadline(); !ok {
			opensWithoutDeadline.Add(1)
		}
		<-release // stall: a store that never answers
		return beads.StoreOpenResult{}, context.DeadlineExceeded
	}
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := routeConvoyStatus(cityPath, "cv-1", nil, "controller-down", false, &stdout, &stderr)
	elapsed := time.Since(start)
	waitForAbandonedLocalRead(t, release, abandoned)

	if code != 1 {
		t.Fatalf("routeConvoyStatus exit = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if elapsed > localReadDeadline+5*time.Second {
		t.Fatalf("convoy status took %s to fail, want within the %s deadline plus 5s", elapsed, localReadDeadline)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want no output on a timed-out local leg", stdout.String())
	}
	diag := stderr.String()
	for _, want := range []string{
		"gc convoy status",
		"timed out after 50ms",
		"opening store ",
		"route=fallback reason=controller-down",
	} {
		if !strings.Contains(diag, want) {
			t.Errorf("timeout diagnostic missing %q:\n%s", want, diag)
		}
	}
	if !strings.Contains(diag, `hint: the bead store did not answer`) {
		t.Errorf("timeout diagnostic missing the retry hint:\n%s", diag)
	}
	if opens.Load() == 0 {
		t.Fatal("the local convoy status leg never reached the store factory")
	}
	if n := opensWithoutDeadline.Load(); n > 0 {
		t.Errorf("%d of %d store opens on the local leg carry no deadline; a stalled open wedges the command unboundedly", n, opens.Load())
	}
}

// blockingConvoyListStore stalls a convoy status read at the member listing: List
// blocks until release, or a 2s fallback so a pre-fix run — whose listing is
// unbounded — fails the test quickly instead of hanging it. Get and every
// other method delegate to the wrapped store.
type blockingConvoyListStore struct {
	beads.Store
	release chan struct{}
}

func (s *blockingConvoyListStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	select {
	case <-s.release:
	case <-time.After(2 * time.Second):
	}
	return s.Store.List(q)
}

// TestConvoyStatusLocalLegTimesOutOnBlockedMemberListing pins #5715, AC-2: a
// convoy status local leg whose member listing (List by parent) stalls fails
// within the deadline with a diagnostic naming the listing phase, instead of
// wedging silently after the store has already opened.
func TestConvoyStatusLocalLegTimesOutOnBlockedMemberListing(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	warmConvoyStatusLocalLeg(t, cityPath, "cv-1")
	release, abandoned := stubDeadlineSeams(t)

	mem := beads.NewMemStore()
	convoy, err := mem.Create(beads.Bead{Title: "cv", Type: "convoy"})
	if err != nil {
		t.Fatalf("seed convoy: %v", err)
	}

	restoreFactory := openStoreFactoryForCity
	openStoreFactoryForCity = func(_ context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: &blockingConvoyListStore{Store: mem, release: release}}, nil
	}
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := routeConvoyStatus(cityPath, convoy.ID, nil, "controller-down", false, &stdout, &stderr)
	elapsed := time.Since(start)

	if code != 1 {
		t.Fatalf("routeConvoyStatus exit = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if elapsed > localReadDeadline+5*time.Second {
		t.Fatalf("convoy status took %s to fail, want within the %s deadline plus 5s", elapsed, localReadDeadline)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want no output on a timed-out local leg", stdout.String())
	}
	diag := stderr.String()
	for _, want := range []string{
		"gc convoy status",
		"timed out after 50ms",
		"listing members of " + convoy.ID,
		"route=fallback reason=controller-down",
	} {
		if !strings.Contains(diag, want) {
			t.Errorf("timeout diagnostic missing %q:\n%s", want, diag)
		}
	}
	waitForAbandonedLocalRead(t, release, abandoned)
}
