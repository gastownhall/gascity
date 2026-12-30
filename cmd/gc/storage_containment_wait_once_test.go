package main

// Tests for the once-per-process lock wait of the one-shot containment
// fallback (containmentVerdictWaitSpent): a process that waited out one lock
// wait behind another process's census does not wait again on a later
// resolution, and still accepts a verdict or lease that landed in between.

import (
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// recordVerdictLockWaits records the wait of every attempt on the verdict
// lock for the rest of the test.
func recordVerdictLockWaits(t *testing.T) *atomic.Pointer[[]time.Duration] {
	t.Helper()
	var waits atomic.Pointer[[]time.Duration]
	waits.Store(&[]time.Duration{})
	prev := acquireContainmentVerdictLock
	acquireContainmentVerdictLock = func(target infraBindingTarget, wait time.Duration, answered func() bool) (func(), containmentVerdictLockOutcome) {
		next := append(append([]time.Duration(nil), *waits.Load()...), wait)
		waits.Store(&next)
		return prev(target, wait, answered)
	}
	t.Cleanup(func() { acquireContainmentVerdictLock = prev })
	return &waits
}

// TestOneShotWaitsOutTheLockOncePerProcess: behind a census that outlasts
// the lock wait, the first resolution waits the whole bound and refuses; a
// later resolution in the same process tries the lock once, without
// waiting, and refuses at once, with no census of its own.
func TestOneShotWaitsOutTheLockOncePerProcess(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	setProcessDeadline(t, "", "")
	const lockWait = 400 * time.Millisecond
	shortenContainmentWaits(t, lockWait, time.Hour)
	censuses := countWorkStoreCensuses(t, source, nil)
	held, outcome := lockContainmentVerdict(target, time.Second, nil)
	if outcome != containmentVerdictLocked {
		t.Fatal("fixture: could not take the verdict lock")
	}
	defer held()
	waits := recordVerdictLockWaits(t)

	start := time.Now()
	first := oneShotContainmentCheck(cityPath, cfg)
	if first.Outcome != infraMigrationUncheckable || !first.Transient {
		t.Fatalf("the first resolution = %s (transient %v), want a transient refusal", first.Outcome, first.Transient)
	}
	if took := time.Since(start); took < lockWait {
		t.Fatalf("the first resolution returned after %s, before its %s wait", took, lockWait)
	}

	start = time.Now()
	second := oneShotContainmentCheck(cityPath, cfg)
	took := time.Since(start)
	if second.Outcome != infraMigrationUncheckable || !second.Transient {
		t.Fatalf("the second resolution = %s (transient %v), want a transient refusal", second.Outcome, second.Transient)
	}
	if took >= lockWait/2 {
		t.Fatalf("the second resolution took %s, want no second %s wait", took, lockWait)
	}
	if got := *waits.Load(); len(got) != 2 || got[0] != lockWait || got[1] != 0 {
		t.Fatalf("lock waits = %v, want [%s 0]", got, lockWait)
	}
	if c := censuses.Load(); c != 0 {
		t.Fatalf("the resolutions made %d census(es), want none", c)
	}
}

// TestALaterResolutionStillAcceptsWhatLandedMeanwhile: after its one wait
// ran out, a process's later resolution accepts a shared verdict left, or a
// lease the controller published, between the two, with no census.
func TestALaterResolutionStillAcceptsWhatLandedMeanwhile(t *testing.T) {
	for _, via := range []string{"shared verdict", "controller lease"} {
		t.Run(via, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			setProcessDeadline(t, "", "")
			shortenContainmentWaits(t, 200*time.Millisecond, time.Hour)
			published := recheckLease(t, cityPath, target)
			fullReport := confirmInfraContainment(cityPath, target, "gc", io.Discard)
			censuses := countWorkStoreCensuses(t, source, nil)
			lease, _ := switchableLeaseListener(t, cityPath)
			held, outcome := lockContainmentVerdict(target, time.Second, nil)
			if outcome != containmentVerdictLocked {
				t.Fatal("fixture: could not take the verdict lock")
			}
			defer held()

			first := oneShotContainmentCheck(cityPath, cfg)
			if first.Outcome != infraMigrationUncheckable || !first.Transient {
				t.Fatalf("the first resolution = %s (transient %v), want a transient refusal", first.Outcome, first.Transient)
			}
			if !containmentVerdictWaitSpent.Load() {
				t.Fatal("the first resolution's wait ran out but is not recorded")
			}
			if via == "shared verdict" {
				recordSharedContainmentVerdict(target, fullReport, time.Now(), time.Millisecond)
			} else {
				lease.Store(published)
			}
			mustServeConverged(t, "the later resolution after the "+via+" landed", oneShotContainmentCheck(cityPath, cfg))
			if c := censuses.Load(); c != 0 {
				t.Fatalf("the resolutions made %d census(es), want none", c)
			}
		})
	}
}
