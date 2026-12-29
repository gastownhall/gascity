package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// The v2 external-reads lane's demand repairs step re-reads the work legs live
// (runBackstopDemandRepairs). These tests pin that those re-reads go through
// the city's live-read backoff, the one the lane's sources read through.

// repairsHarness is a v2 lane over one remote work store whose city has the
// harness's backoff published, as a controller's lane does.
type repairsHarness struct {
	*backoffHarness
	store   *beads.CachingStore
	backing *liveDemandBacking
	lane    *externalReadsLane
	env     externalReadsEnv
}

func newRepairsHarness(t *testing.T, publish bool) *repairsHarness {
	t.Helper()
	cityPath := t.TempDir()
	h := &repairsHarness{backoffHarness: newBackoffHarness()}
	if publish {
		t.Cleanup(registerDemandLiveBackoff(context.Background(), cityPath, h.backoff))
	}
	h.store, h.backing = newLiveDemandStore(t, routedDemandBead("gc-r1"))
	h.env = externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: h.store}
	h.lane, _ = newTestBackstopLane(h.env)
	h.lane.steps = nil // each test runs the repairs step itself
	awaitEveryRead(h.lane)
	return h
}

// repairsAt runs the repairs step at after and fails t unless the store has
// then seen open live open Lists and ready live Readies in all. A run that
// writes nothing reads the store's open List once, in the assigned
// collection, whose answer the routed collection takes when it was good
// (runRawOpenReads), and its Ready once, in the assigned collection after its
// open List.
func (h *repairsHarness) repairsAt(t *testing.T, after time.Duration, open, ready int) {
	t.Helper()
	h.at(after)
	h.lane.demandRepairs(context.Background(), h.env)
	wantReads(t, h.backing, fmt.Sprintf("after the repairs run at +%s", after), open, ready)
}

// Kills: the repairs step re-reading a failing store once a minute with no
// backoff. Both live reads fail: the run reads each once (the assigned
// collection's open List failure holds the routed collection's read of the
// same store), a run inside the window, one patrol, makes no live read of the
// store, and the run after the window reads the open List again, whose second
// failure doubles its window and holds failing Ready.
func TestDemandRepairsBackOffAFailedRead(t *testing.T) {
	h := newRepairsHarness(t, true)
	h.backing.fail(errLiveDemandDown, errLiveDemandDown)
	h.repairsAt(t, 0, 1, 1)
	h.repairsAt(t, 10*time.Second, 1, 1)                   // inside the 15 s window: no read
	h.repairsAt(t, backoffTestPatrol, 2, 1)                // window over: read, fails again
	h.repairsAt(t, backoffTestPatrol+29*time.Second, 2, 1) // inside the doubled 30 s window
	h.repairsAt(t, backoffTestPatrol+30*time.Second, 3, 1)
}

// Kills: a successful repairs read that leaves the store held, and a backoff
// that keeps doubling across a success. The open List fails, then after the
// window answers: that clears the store's entry, so the next run, at once,
// reads it live again; a later failure starts over at one
// patrol, not at the doubled window. Ready, which answers, is read every run.
func TestDemandRepairsSuccessClearsTheBackoff(t *testing.T) {
	h := newRepairsHarness(t, true)
	h.backing.fail(errLiveDemandDown, nil)
	h.repairsAt(t, 0, 1, 1)
	h.repairsAt(t, 10*time.Second, 1, 2)
	h.backing.fail(nil, nil)
	h.repairsAt(t, backoffTestPatrol, 2, 3)             // window over: read once, answers, both collections take it
	h.repairsAt(t, backoffTestPatrol+time.Second, 3, 4) // cleared: read live again at once
	h.backing.fail(errLiveDemandDown, nil)
	h.repairsAt(t, backoffTestPatrol+2*time.Second, 4, 5)   // fails: a fresh first window
	h.repairsAt(t, 2*backoffTestPatrol+time.Second, 4, 6)   // inside one patrol of it
	h.repairsAt(t, 2*backoffTestPatrol+2*time.Second, 5, 7) // one patrol on, not two: read again
}

// Kills: a repairs read failure that the lane's own reads of the store do not
// share. The leg read well, the repairs step ran on that read, then its next
// run read the store live (the recorded read predates the last run) and its
// open List failed, and the store recovered: the lane's next pass, inside the window, does not read the
// store's open List, keeps serving the leg's last good rows as complete, marks
// the skip as the leg's failed read, and the leg counts as failing, so the
// steps stay gated. After the window the pass reads it live again and the leg
// is no longer failing.
func TestDemandRepairsFailureHoldsTheLanesReadsOfTheStore(t *testing.T) {
	ctx := context.Background()
	h := newRepairsHarness(t, true)
	passAt := func(after time.Duration) *externalReadsRecording {
		t.Helper()
		passAndJoin(ctx, at(h.lane, h.at(after)))
		return h.lane.recording()
	}
	if rec := passAt(0); rec.failing(sourceDemand) {
		t.Fatal("the first pass recorded a failing leg; the store answers")
	}
	wantReads(t, h.backing, "after the good pass", 1, 1)
	// The repairs take the good pass's reads from its recording; the next run
	// does not, since that read started before this run ended: it reads the
	// open List live, and leaves the Ready it cannot take from the recording
	// unread.
	h.repairsAt(t, time.Second, 1, 1)

	h.backing.fail(errLiveDemandDown, nil)
	h.repairsAt(t, 5*time.Second, 2, 1)
	h.backing.fail(nil, nil) // the store recovered, but the repairs failure holds it

	now := h.at(10 * time.Second)
	rec := passAt(10 * time.Second)
	wantReads(t, h.backing, "after the pass inside the repairs failure's window", 2, 2) // Ready, unheld, is read
	src, ok := rec.source(keyOf(sourceDemand, h.store))
	if !ok || !errors.Is(src.FailedRead, errDemandLiveReadBackedOff) || !src.EndedAt.Equal(h.start) {
		t.Fatalf("the pass recorded %+v (ok=%t), want the good result from +0s kept, marked with the backed-off read", src, ok)
	}
	if !rec.failing(sourceDemand) || !rec.failing(sourceDemandOpen) {
		t.Fatal("the leg does not count as failing, whole and in its open List; the steps would read the held store")
	}
	rows, err := newV2DemandReads(now, rec).RawOpen(h.store)
	if err != nil || !slices.Equal(ids(rows), []string{"gc-r1"}) {
		t.Fatalf("v2 serves the leg's open List as %v, %v; want the last good gc-r1, complete", ids(rows), err)
	}

	rec = passAt(5*time.Second + backoffTestPatrol) // the repairs failure's window is over
	wantReads(t, h.backing, "after the pass past the window", 3, 3)
	if rec.failing(sourceDemand) {
		t.Fatal("after a good read past the window the leg still counts as failing")
	}
}

// Kills: the repairs step gaining a backoff in a process that runs no
// controller. With none published for the city, every run of the step reads
// the failing store as legacy's reads do: as many live reads as the step makes
// with nil reads, on every run.
func TestDemandRepairsReadAsTodayWithNoBackoffPublished(t *testing.T) {
	h := newRepairsHarness(t, false)
	h.backing.fail(errLiveDemandDown, errLiveDemandDown)
	runBackstopDemandRepairs(context.Background(), h.env, nil, true, h.lane.stderr)
	legacyOpen, legacyReady := h.backing.reads()
	if legacyOpen == 0 {
		t.Fatal("fixture: the repairs made no live read of the store")
	}
	for run := 1; run <= 3; run++ {
		h.lane.demandRepairs(context.Background(), h.env)
		wantReads(t, h.backing, fmt.Sprintf("after lane repairs run %d", run), (run+1)*legacyOpen, (run+1)*legacyReady)
	}
}
