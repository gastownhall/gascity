package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// hungSweepProvider answers a process-table scan only once release is closed,
// like a /proc walk stuck on a read that never returns.
type hungSweepProvider struct {
	*processTableSweepProvider
	release chan struct{}
}

func (p *hungSweepProvider) FindRuntimesBySessionID(id string) ([]runtime.LiveRuntime, error) {
	<-p.release
	return p.processTableSweepProvider.FindRuntimesBySessionID(id)
}

// hungDrainProvider is hungSweepProvider over a runtime.Fake that holds a
// drain-ack wedged seat.
type hungDrainProvider struct {
	*runtime.Fake
	release chan struct{}
}

func (p *hungDrainProvider) FindRuntimesBySessionID(id string) ([]runtime.LiveRuntime, error) {
	<-p.release
	return p.Fake.FindRuntimesBySessionID(id)
}

// requireScanKeyOutstanding fails unless a scan is already in flight under key:
// the bounded helper then answers at once without starting another.
func requireScanKeyOutstanding(t *testing.T, key, sessionID string) {
	t.Helper()
	start := time.Now()
	_, err := runtime.FindRuntimesBySessionIDBounded(context.Background(), newProcessTableSweepProvider(), key, sessionID, orphanScanBudget)
	if !errors.Is(err, runtime.ErrProcessTableScanUnavailable) || time.Since(start) != 0 {
		t.Fatalf("scan under %q: err = %v after %s, want an immediate unavailable error from the outstanding scan", key, err, time.Since(start))
	}
}

func TestSweepProcessTableOrphansGivesUpAtBudgetWhenScanHangs(t *testing.T) {
	prevInfrastructure := sweepRootIsCityInfrastructure
	sweepRootIsCityInfrastructure = func(runtime.LiveRuntime) (bool, error) { return false, nil }
	t.Cleanup(func() { sweepRootIsCityInfrastructure = prevInfrastructure })

	synctest.Test(t, func(t *testing.T) {
		cityPath := t.TempDir()
		store := beads.NewMemStore()
		sp := &hungSweepProvider{
			processTableSweepProvider: newProcessTableSweepProvider(runtime.LiveRuntime{
				SessionID: "gm-orphan", City: cityPath, PID: 201, PPID: 1, StartIdentity: "1",
			}),
			release: make(chan struct{}),
		}
		var stderr bytes.Buffer
		// sweep runs one sweep and reports how long it held its caller. A sweep
		// still waiting after twice the budget is released and failed, so the
		// bubble never deadlocks on it.
		sweep := func() (int, time.Duration) {
			t.Helper()
			start := time.Now()
			done := make(chan int, 1)
			go func() {
				done <- sweepProcessTableOrphans(sp, newSessionBeadSnapshot(nil), nil, store, cityPath, &stderr)
			}()
			select {
			case reaped := <-done:
				return reaped, time.Since(start)
			case <-time.After(2 * orphanScanBudget):
				close(sp.release)
				<-done
				t.Fatalf("sweep still waiting on a hung scan after %s", time.Since(start))
				return 0, 0
			}
		}

		reaped, elapsed := sweep()
		if reaped != 0 || len(sp.terminated) != 0 {
			t.Fatalf("reaped = %d, terminated = %v, want nothing from a scan that did not return", reaped, sp.terminated)
		}
		if elapsed != orphanScanBudget {
			t.Fatalf("sweep returned after %s, want the %s budget", elapsed, orphanScanBudget)
		}
		if got := stderr.String(); !strings.Contains(got, "orphaned runtimes") || !strings.Contains(got, "did not finish") {
			t.Fatalf("stderr = %q, want a line saying the orphan scan did not finish", got)
		}
		requireScanKeyOutstanding(t, orphanScanKey(cityPath, ""), "")

		// While that scan is still stuck, the next sweep does not wait at all.
		stderr.Reset()
		reaped, elapsed = sweep()
		if reaped != 0 || len(sp.terminated) != 0 || elapsed != 0 {
			t.Fatalf("sweep during an outstanding scan: reaped = %d, terminated = %v, waited %s, want an immediate no-op", reaped, sp.terminated, elapsed)
		}
		if got := stderr.String(); !strings.Contains(got, "still running") {
			t.Fatalf("stderr = %q, want a line saying the earlier scan is still running", got)
		}

		close(sp.release)
		synctest.Wait()
		reaped, _ = sweep()
		if reaped != 1 || len(sp.terminated) != 1 || sp.terminated[0].SessionID != "gm-orphan" {
			t.Fatalf("sweep after the scan returned: reaped = %d, terminated = %v, want gm-orphan; stderr=%q", reaped, sp.terminated, stderr.String())
		}
	})
}

func TestDrainAckEscalationGivesUpAtBudgetWhenScanHangs(t *testing.T) {
	e := newEscalationEnv(t)

	synctest.Test(t, func(t *testing.T) {
		sp := &hungDrainProvider{Fake: e.sp, release: make(chan struct{})}
		released := false
		// tick runs one stop-pending pass and reports how long its detached
		// termination ran. One still running after twice the budget is released
		// and failed, so the bubble never deadlocks on it.
		tick := func() time.Duration {
			t.Helper()
			tracker := &asyncStartTracker{}
			sessions := beads.SessionStore{Store: e.store}
			start := time.Now()
			finalizeDrainAckStopPendingSessions(
				e.cityPath, e.cfg, sp, sessions, testSeatWork(e.cityPath, e.cfg, sessions, nil),
				[]sessionpkg.Info{e.info()}, nil, newDrainTracker(), tracker,
				e.clk, e.rec, e.out,
			)
			if !tracker.wait(2 * orphanScanBudget) {
				if !released {
					close(sp.release)
				}
				tracker.wait(time.Minute)
				t.Fatalf("termination still waiting on a hung scan after %s", time.Since(start))
			}
			return time.Since(start)
		}

		elapsed := tick()
		// The ordinary stop's confirm-dead loop runs before the scan, so the
		// total is the budget plus that loop's short test timeout.
		if elapsed < orphanScanBudget || elapsed >= orphanScanBudget+time.Second {
			t.Fatalf("termination ran for %s, want about the %s budget", elapsed, orphanScanBudget)
		}
		if n := e.terminateCalls(); n != 0 {
			t.Fatalf("TerminateRuntime calls = %d, want 0 for a scan that did not return", n)
		}
		if got := e.escalations(); len(got) != 0 {
			t.Fatalf("escalations = %+v, want none for a scan that did not return", got)
		}
		if n := e.poke.count(); n != 0 {
			t.Fatalf("controller pokes = %d, want 0: the retry waits for its normal cadence", n)
		}
		if got := e.out.String(); !strings.Contains(got, "did not finish") || !strings.Contains(got, e.name) {
			t.Fatalf("stderr = %q, want a line naming the seat and the unfinished scan", got)
		}
		requireScanKeyOutstanding(t, orphanScanKey(e.cityPath, e.bead.ID), e.bead.ID)

		close(sp.release)
		released = true
		synctest.Wait()
		e.clk.Time = e.now.Add(drainAckEscalationRetryInterval + time.Minute)
		tick()
		if n := e.terminateCalls(); n != 1 {
			t.Fatalf("TerminateRuntime calls after the scan returned = %d, want 1; stderr=%q", n, e.out.String())
		}
		got := e.escalations()
		if len(got) != 1 || !strings.Contains(got[0].Message, "force_terminated") {
			t.Fatalf("escalations after the scan returned = %+v, want one force_terminated", got)
		}
	})
}

// The orphan sweep scans with session id "", for every root at once. Its latch
// key must not collide with one session's, and both use the scheme of
// session.Manager's start-time orphan scan so the same scan is never stacked.
func TestOrphanScanKey(t *testing.T) {
	city := t.TempDir()
	every := orphanScanKey(city, "")
	for _, other := range []string{
		orphanScanKey(city, "gm-a"),
		postStartObservationKey(city, ""),
		postStartObservationKey(city, "gm-a"),
	} {
		if every == other {
			t.Fatalf("orphanScanKey(city, \"\") = %q collides with %q", every, other)
		}
	}
	want := "orphan-scan\x00" + normalizePathForCompare(city) + "\x00gm-a"
	for _, spelling := range []string{city, city + "/", " " + city + " "} {
		if got := orphanScanKey(spelling, "gm-a"); got != want {
			t.Fatalf("orphanScanKey(%q, gm-a) = %q, want %q", spelling, got, want)
		}
	}
}
