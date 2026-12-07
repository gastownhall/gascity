package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestOrderUnreachedLogResumePoint pins what the spent-budget line owes an
// operator beyond the unreached sample: the scoped order the rotation resumes
// at on the next pass. The cursor that names it survives dispatcher rebuilds,
// and it can point at an order the gates held out of the pass entirely — one
// the unreached list never names — so the line distinguishes "the budget did
// not get here" from "the rotation continues from here".
func TestOrderUnreachedLogResumePoint(t *testing.T) {
	start := time.Date(2030, 12, 7, 13, 0, 0, 0, time.UTC)

	t.Run("names the bounded sample and the resume point", func(t *testing.T) {
		var stderr bytes.Buffer
		rec := &memRecorder{}
		m := suppressedOrderDispatcherFor(t, rotationFixtureOrders(12), beads.NewMemStore(), rec)
		m.maxDispatchesPerTick = 2
		m.stderr = lockedStderr(&stderr)

		m.dispatch(context.Background(), t.TempDir(), start)
		m.drain(context.Background())

		logged := stderr.String()
		for _, want := range []string{
			"10 more order(s)",
			"rot-02, rot-03, rot-04, rot-05, rot-06, rot-07, rot-08, rot-09",
			"(+2 more)",
			"resumes the rotation at rot-02",
		} {
			if !bytes.Contains(stderr.Bytes(), []byte(want)) {
				t.Errorf("spent-budget line missing %q:\n%s", want, logged)
			}
		}
	})

	t.Run("the resume point can name an order the gates held", func(t *testing.T) {
		var stderr bytes.Buffer
		rec := &memRecorder{}
		// rot-02 has an open tracking bead, so the open-tracking gate holds
		// it out of the fire loop entirely: it spends no budget and never
		// appears unreached, but the rotation's cursor lands on it.
		store := newGateBlockingStore("rot-02", start.Add(-time.Hour))
		// The gate that drops a candidate in phase 1 reads status "open"; the
		// fixture ships the strict-gate "in_progress" shape, so retarget the
		// bead before the pass runs.
		store.mu.Lock()
		store.corpus[0].Status = "open"
		store.mu.Unlock()
		m := suppressedOrderDispatcherFor(t, rotationFixtureOrders(4), store, rec)
		m.maxDispatchesPerTick = 2
		m.stderr = lockedStderr(&stderr)

		m.dispatch(context.Background(), t.TempDir(), start)
		m.drain(context.Background())

		logged := stderr.String()
		for _, want := range []string{
			"1 more order(s)",
			": rot-03;",
			"resumes the rotation at rot-02",
		} {
			if !bytes.Contains(stderr.Bytes(), []byte(want)) {
				t.Errorf("spent-budget line missing %q:\n%s", want, logged)
			}
		}
		if bytes.Contains(stderr.Bytes(), []byte("rot-02,")) {
			t.Errorf("gate-held rot-02 listed unreached:\n%s", logged)
		}
	})

	t.Run("the resume point wraps with the rotation", func(t *testing.T) {
		var stderr bytes.Buffer
		rec := &memRecorder{}
		m := suppressedOrderDispatcherFor(t, rotationFixtureOrders(5), beads.NewMemStore(), rec)
		m.maxDispatchesPerTick = 2
		m.stderr = lockedStderr(&stderr)
		m.nextDispatchStart = 4 // the pass fires rot-04 then wraps to rot-00

		m.dispatch(context.Background(), t.TempDir(), start)
		m.drain(context.Background())

		logged := stderr.String()
		for _, want := range []string{
			"3 more order(s)",
			"rot-01, rot-02, rot-03",
			"resumes the rotation at rot-01",
		} {
			if !bytes.Contains(stderr.Bytes(), []byte(want)) {
				t.Errorf("spent-budget line missing %q:\n%s", want, logged)
			}
		}
	})
}
