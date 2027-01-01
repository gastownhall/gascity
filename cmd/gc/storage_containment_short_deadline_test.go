package main

// Tests for the short-deadline and lease-refetch rules of the one-shot
// containment fallback (storage_containment_shared_verdict.go): on a remote
// work store a process whose own deadline cannot hold a census never starts
// one, and waits for the controller's lease or a shared verdict instead; a
// process waiting on another's census picks up a lease the controller
// publishes meanwhile; and a local store, or a process with time to spare,
// is unchanged.

import (
	"bufio"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// switchableLeaseListener serves cityDir's controller socket. Every
// storage-verdict request is counted; it is answered with the lease the
// returned pointer holds, or with no reply at all (a controller with nothing
// to serve) while it holds nil.
func switchableLeaseListener(t *testing.T, cityDir string) (*atomic.Pointer[containmentLease], *atomic.Int32) {
	t.Helper()
	var lease atomic.Pointer[containmentLease]
	var asks atomic.Int32
	lis := listenControllerSocketForTest(t, cityDir)
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close() //nolint:errcheck
				scanner := bufio.NewScanner(conn)
				if !scanner.Scan() || scanner.Text() != storageVerdictCommand {
					return
				}
				asks.Add(1)
				if l := lease.Load(); l != nil {
					writeJSONLine(conn, l.wire(time.Now()))
				}
			}()
		}
	}()
	return &lease, &asks
}

// recheckLease runs one controller recheck tick of the city and returns the
// serving lease it published, the lease a controller would serve.
func recheckLease(t *testing.T, cityPath string, target infraBindingTarget) *containmentLease {
	t.Helper()
	recheck := &strandRecheck{cityPath: cityPath, target: target, stderr: io.Discard, logPrefix: "gc start", routes: &storageRoutes{target: target}}
	recheck.tick()
	l := recheck.routes.lease.Load()
	if l == nil || !l.Serving {
		t.Fatalf("fixture: the recheck published %+v, want a serving lease", l)
	}
	return l
}

// markWorkStoreRemote makes the city's work store read as remote (or not)
// for the rest of the test.
func markWorkStoreRemote(t *testing.T, remote bool) {
	t.Helper()
	prev := workStoreReadsRemotely
	workStoreReadsRemotely = func(string) bool { return remote }
	t.Cleanup(func() { workStoreReadsRemotely = prev })
}

// setProcessDeadline sets the deadline env vars a parent hands this process;
// an empty value unsets that one.
func setProcessDeadline(t *testing.T, hook, storeOpen string) {
	t.Helper()
	t.Setenv(hookDeadlineEnv, hook)
	t.Setenv(beads.StoreOpenDeadlineEnv, storeOpen)
}

// shortenContainmentWaits shortens the lock wait and the refetch interval for
// the rest of the test.
func shortenContainmentWaits(t *testing.T, lockWait, refetch time.Duration) {
	t.Helper()
	prevWait, prevRefetch := containmentVerdictLockWait, containmentLeaseRefetchInterval
	containmentVerdictLockWait, containmentLeaseRefetchInterval = lockWait, refetch
	t.Cleanup(func() {
		containmentVerdictLockWait, containmentLeaseRefetchInterval = prevWait, prevRefetch
	})
}

// countVerdictLockAttempts counts every attempt on the verdict lock for the
// rest of the test.
func countVerdictLockAttempts(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	prev := acquireContainmentVerdictLock
	acquireContainmentVerdictLock = func(target infraBindingTarget, wait time.Duration, answered func() bool) (func(), containmentVerdictLockOutcome) {
		n.Add(1)
		return prev(target, wait, answered)
	}
	t.Cleanup(func() { acquireContainmentVerdictLock = prev })
	return &n
}

func deadlineIn(d time.Duration) string { return hookDeadlineEnvValue(time.Now().Add(d)) }

// TestShortDeadlineOneShotRunsNoCensusOnARemoteStore: on a remote work store,
// with no lease and no shared verdict, a process whose deadline is under a
// minute away — a hook child, an order's condition check, either deadline
// variable alone, or a value that does not parse — takes no lock and runs no
// census. It returns the transient refusal before its deadline.
func TestShortDeadlineOneShotRunsNoCensusOnARemoteStore(t *testing.T) {
	for _, tc := range []struct {
		name            string
		hook, storeOpen func() string
		budget          time.Duration
	}{
		{"both deadlines, as gc hook run hands them", func() string { return deadlineIn(1500 * time.Millisecond) }, func() string { return deadlineIn(1500 * time.Millisecond) }, 1500 * time.Millisecond},
		{"the store-open deadline alone", func() string { return "" }, func() string { return deadlineIn(1500 * time.Millisecond) }, 1500 * time.Millisecond},
		{"the hook deadline alone", func() string { return deadlineIn(1500 * time.Millisecond) }, func() string { return "" }, 1500 * time.Millisecond},
		{"the earlier of two deadlines", func() string { return deadlineIn(time.Hour) }, func() string { return deadlineIn(1500 * time.Millisecond) }, 1500 * time.Millisecond},
		{"a deadline that does not parse", func() string { return "not-a-time" }, func() string { return "" }, 500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			markWorkStoreRemote(t, true)
			shortenContainmentWaits(t, containmentVerdictLockWait, 50*time.Millisecond)
			censuses := countWorkStoreCensuses(t, source, nil)
			locks := countVerdictLockAttempts(t)
			_, asks := switchableLeaseListener(t, cityPath)
			start := time.Now()
			setProcessDeadline(t, tc.hook(), tc.storeOpen())

			report := oneShotContainmentCheck(cityPath, cfg)
			took := time.Since(start)
			if report.Outcome != infraMigrationUncheckable || !report.Transient {
				t.Fatalf("a short-deadline one-shot = %s (transient %v, fault %v), want a transient refusal", report.Outcome, report.Transient, report.Fault)
			}
			if report.Fault == nil || !strings.Contains(report.Fault.Error(), "retry shortly") || !strings.Contains(report.Fault.Error(), target.Binding) {
				t.Fatalf("the refusal %v does not name the binding and say to retry", report.Fault)
			}
			if got := censuses.Load(); got != 0 {
				t.Fatalf("a short-deadline one-shot read the remote ledger %d time(s), want none", got)
			}
			if got := locks.Load(); got != 0 {
				t.Fatalf("a short-deadline one-shot tried the verdict lock %d time(s), want none", got)
			}
			if took >= tc.budget {
				t.Fatalf("a short-deadline one-shot returned after %s, past its %s deadline", took, tc.budget)
			}
			if tc.budget > time.Second && asks.Load() < 2 {
				t.Fatalf("a short-deadline one-shot asked the controller %d time(s) while it waited, want it to keep asking", asks.Load())
			}
		})
	}
}

// TestShortDeadlineOneShotAcceptsAVerdictPublishedWhileItWaits: the same
// short-deadline process succeeds, with no census of its own, the moment the
// controller publishes a lease, or another process leaves a shared verdict,
// before its deadline.
func TestShortDeadlineOneShotAcceptsAVerdictPublishedWhileItWaits(t *testing.T) {
	for _, via := range []string{"controller lease", "shared verdict"} {
		t.Run(via, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			markWorkStoreRemote(t, true)
			shortenContainmentWaits(t, containmentVerdictLockWait, 50*time.Millisecond)
			published := recheckLease(t, cityPath, target)
			fullReport := confirmInfraContainment(cityPath, target, "gc", io.Discard)
			censuses := countWorkStoreCensuses(t, source, nil)
			locks := countVerdictLockAttempts(t)
			lease, asks := switchableLeaseListener(t, cityPath)
			// A hook child of gc hook run --timeout 15s.
			setProcessDeadline(t, deadlineIn(15*time.Second), deadlineIn(15*time.Second))

			got := make(chan infraMigrationReport, 1)
			start := time.Now()
			go func() { got <- oneShotContainmentCheck(cityPath, cfg) }()
			awaitCond(t, func() bool { return asks.Load() >= 1 }, "the one-shot's first lease fetch")
			if via == "controller lease" {
				lease.Store(published)
			} else {
				recordSharedContainmentVerdict(target, fullReport, time.Now(), time.Millisecond)
			}
			report := <-got
			mustServeConverged(t, "a short-deadline one-shot after the "+via+" landed", report)
			if took := time.Since(start); took >= 5*time.Second {
				t.Fatalf("the one-shot took %s to pick up the %s, want well inside its deadline", took, via)
			}
			if c, l := censuses.Load(), locks.Load(); c != 0 || l != 0 {
				t.Fatalf("the one-shot made %d census(es) and %d lock attempt(s), want none", c, l)
			}
		})
	}
}

// TestUnshortDeadlinesStillRunTheSingleFlightCensus: a process with no
// deadline, or with a minute or more left, and any process on a local work
// store however short its deadline, takes the lock and runs the census
// itself, as before, leaving a shared verdict.
func TestUnshortDeadlinesStillRunTheSingleFlightCensus(t *testing.T) {
	for _, tc := range []struct {
		name       string
		remote     bool
		hook, open func() string
	}{
		{"remote, no deadline", true, func() string { return "" }, func() string { return "" }},
		{"remote, five minutes left", true, func() string { return "" }, func() string { return deadlineIn(5 * time.Minute) }},
		{"remote, ten minutes left", true, func() string { return deadlineIn(10 * time.Minute) }, func() string { return deadlineIn(10 * time.Minute) }},
		{"remote, just over a minute left", true, func() string { return deadlineIn(containmentCensusMinRunway + 5*time.Second) }, func() string { return "" }},
		{"local, a hook's deadline", false, func() string { return deadlineIn(15 * time.Second) }, func() string { return deadlineIn(15 * time.Second) }},
		{"local, a deadline that does not parse", false, func() string { return "not-a-time" }, func() string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			markWorkStoreRemote(t, tc.remote)
			censuses := countWorkStoreCensuses(t, source, nil)
			locks := countVerdictLockAttempts(t)
			setProcessDeadline(t, tc.hook(), tc.open())

			mustServeConverged(t, "the one-shot", oneShotContainmentCheck(cityPath, cfg))
			if c, l := censuses.Load(), locks.Load(); c != 1 || l != 1 {
				t.Fatalf("the one-shot made %d census(es) and %d lock attempt(s), want its own single-flight census", c, l)
			}
			if _, ok := readContainmentVerdict(target); !ok {
				t.Fatal("the census left no shared verdict")
			}
		})
	}
}

// TestLockWaiterAcceptsALeasePublishedDuringItsWait: a process waiting on
// another's census asks the controller for its lease again while it waits,
// and accepts one published meanwhile at once, without waiting out the lock
// wait or running a census, on a remote or a local store alike.
func TestLockWaiterAcceptsALeasePublishedDuringItsWait(t *testing.T) {
	for _, remote := range []bool{true, false} {
		name := "remote"
		if !remote {
			name = "local"
		}
		t.Run(name, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			markWorkStoreRemote(t, remote)
			setProcessDeadline(t, "", "")
			const lockWait = 20 * time.Second
			shortenContainmentWaits(t, lockWait, 50*time.Millisecond)
			published := recheckLease(t, cityPath, target)
			censuses := countWorkStoreCensuses(t, source, nil)
			lease, asks := switchableLeaseListener(t, cityPath)
			held, outcome := lockContainmentVerdict(target, time.Second, nil)
			if outcome != containmentVerdictLocked {
				t.Fatal("fixture: could not take the verdict lock")
			}
			defer held()

			got := make(chan infraMigrationReport, 1)
			start := time.Now()
			go func() { got <- oneShotContainmentCheck(cityPath, cfg) }()
			awaitCond(t, func() bool { return asks.Load() >= 1 }, "the waiter's first lease fetch")
			lease.Store(published)
			var report infraMigrationReport
			select {
			case report = <-got:
			case <-time.After(lockWait / 2):
				t.Fatalf("the waiter was still waiting %s after the controller published its lease: it never asked again", lockWait/2)
			}
			mustServeConverged(t, "a waiter after the controller published", report)
			if took := time.Since(start); took >= lockWait/2 {
				t.Fatalf("the waiter took %s, want well inside the %s lock wait", took, lockWait)
			}
			if c := censuses.Load(); c != 0 {
				t.Fatalf("the waiter made %d census(es), want none", c)
			}
		})
	}
}

// TestLockWaiterAsksOnceMoreBeforeRefusing: a waiter whose lock wait ran out
// asks the controller once more before it refuses, and accepts a lease it
// gets then.
func TestLockWaiterAsksOnceMoreBeforeRefusing(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	setProcessDeadline(t, "", "")
	// A refetch interval longer than the wait: the waiter never asks during
	// it, so only the final ask can find the lease.
	shortenContainmentWaits(t, 200*time.Millisecond, time.Hour)
	published := recheckLease(t, cityPath, target)
	censuses := countWorkStoreCensuses(t, source, nil)
	lease, asks := switchableLeaseListener(t, cityPath)
	held, outcome := lockContainmentVerdict(target, time.Second, nil)
	if outcome != containmentVerdictLocked {
		t.Fatal("fixture: could not take the verdict lock")
	}
	defer held()
	prev := acquireContainmentVerdictLock
	acquireContainmentVerdictLock = func(target infraBindingTarget, wait time.Duration, answered func() bool) (func(), containmentVerdictLockOutcome) {
		release, outcome := prev(target, wait, answered)
		lease.Store(published)
		return release, outcome
	}
	t.Cleanup(func() { acquireContainmentVerdictLock = prev })

	mustServeConverged(t, "a waiter that asked once more", oneShotContainmentCheck(cityPath, cfg))
	if got := asks.Load(); got != 2 {
		t.Fatalf("the waiter asked the controller %d time(s), want the first fetch and one more before refusing", got)
	}
	if c := censuses.Load(); c != 0 {
		t.Fatalf("the waiter made %d census(es), want none", c)
	}
}

// TestContainmentProcessDeadline pins the deadline rule: the earlier of the
// two variables, RFC 3339 with nanoseconds, a value that does not parse
// leaving no time, and none without either.
func TestContainmentProcessDeadline(t *testing.T) {
	now := time.Now()
	early, late := now.Add(10*time.Second).UTC(), now.Add(time.Hour).UTC()
	for _, tc := range []struct {
		name, hook, open string
		want             time.Time
		ok               bool
	}{
		{"neither", "", "", time.Time{}, false},
		{"hook only", hookDeadlineEnvValue(early), "", early, true},
		{"store-open only", "", hookDeadlineEnvValue(early), early, true},
		{"the earlier, hook", hookDeadlineEnvValue(early), hookDeadlineEnvValue(late), early, true},
		{"the earlier, store-open", hookDeadlineEnvValue(late), hookDeadlineEnvValue(early), early, true},
		{"unparseable", "garbage", hookDeadlineEnvValue(late), now, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setProcessDeadline(t, tc.hook, tc.open)
			got, ok := containmentProcessDeadline(now)
			if ok != tc.ok || !got.Equal(tc.want) {
				t.Fatalf("containmentProcessDeadline = %s, %v; want %s, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
	setProcessDeadline(t, hookDeadlineEnvValue(now.Add(containmentCensusMinRunway-time.Second)), "")
	markWorkStoreRemote(t, false)
	if _, short := shortContainmentDeadline("", now); short {
		t.Fatal("a local store with under a minute left is short")
	}
	markWorkStoreRemote(t, true)
	if _, short := shortContainmentDeadline("", now); !short {
		t.Fatal("a remote store with under a minute left is not short")
	}
	setProcessDeadline(t, hookDeadlineEnvValue(now.Add(containmentCensusMinRunway)), "")
	if _, short := shortContainmentDeadline("", now); short {
		t.Fatal("a remote store with a full minute left is short")
	}
}

// TestKillSwitchShortDeadlineOneShotRunsItsOwnCensus: with the kill switch
// set, a short-deadline process on a remote store runs its own full check, as
// before the lease existed: no lock, no wait, no shared verdict.
func TestKillSwitchShortDeadlineOneShotRunsItsOwnCensus(t *testing.T) {
	resetContainmentLeaseKillSwitchForTest(t)
	t.Setenv(containmentLeaseKillSwitchEnv, "off")
	cityPath, cfg, source, target := sharedVerdictCity(t)
	markWorkStoreRemote(t, true)
	censuses := countWorkStoreCensuses(t, source, nil)
	locks := countVerdictLockAttempts(t)
	setProcessDeadline(t, deadlineIn(15*time.Second), deadlineIn(15*time.Second))
	start := time.Now()
	mustServeConverged(t, "a short-deadline one-shot with the kill switch set", oneShotContainmentCheck(cityPath, cfg))
	if c, l := censuses.Load(), locks.Load(); c != 1 || l != 0 {
		t.Fatalf("kill switch: %d census(es), %d lock attempt(s); want its own census and no lock", c, l)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("kill switch: the one-shot took %s, want no wait", took)
	}
	if _, err := os.Stat(containmentVerdictPath(target)); !os.IsNotExist(err) {
		t.Fatalf("kill switch: a shared verdict was written (err %v)", err)
	}
}

// TestShortDeadlineOneShotReturnsBeforeItsDeadlineBehindAHungController: a
// short-deadline process returns before its deadline even when the controller
// socket accepts every connection and never answers, so that each lease fetch
// runs to its read timeout.
func TestShortDeadlineOneShotReturnsBeforeItsDeadlineBehindAHungController(t *testing.T) {
	cityPath, cfg, source, _ := sharedVerdictCity(t)
	markWorkStoreRemote(t, true)
	censuses := countWorkStoreCensuses(t, source, nil)
	lis := listenControllerSocketForTest(t, cityPath)
	// Every connection is held open, unanswered, until the test ends.
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func() { <-testDone; _ = conn.Close() }()
		}
	}()
	// At 900ms the reserve left after the first fetch is shorter than one
	// hung fetch, so only the fetch budget keeps the last poll from running
	// past the deadline.
	for _, budget := range []time.Duration{900 * time.Millisecond, 1200 * time.Millisecond, 4 * time.Second} {
		start := time.Now()
		setProcessDeadline(t, hookDeadlineEnvValue(start.Add(budget)), hookDeadlineEnvValue(start.Add(budget)))
		report := oneShotContainmentCheck(cityPath, cfg)
		took := time.Since(start)
		if report.Outcome != infraMigrationUncheckable || !report.Transient {
			t.Fatalf("budget %s: = %s, want a transient refusal", budget, report.Outcome)
		}
		if took >= budget {
			t.Errorf("budget %s: returned after %s, at or past its deadline", budget, took)
		}
	}
	if c := censuses.Load(); c != 0 {
		t.Fatalf("%d census(es); want none", c)
	}
}

// refusingLeaseLike is published turned into a newer refusal about the same
// state.
func refusingLeaseLike(published *containmentLease) *containmentLease {
	refusing := *published
	refusing.Outcome = infraMigrationStranded.String()
	refusing.Serving, refusing.ServesDegraded = false, false
	refusing.Stranded = []string{"gc-held"}
	refusing.TakenAt, refusing.LastAttemptAt = time.Now(), time.Now()
	return &refusing
}

// TestShortDeadlineWaiterHonoursANewerRefusalLandingMidWait: a short-deadline waiter that hears the controller refuse this very state
// mid-wait must not then accept an older shared verdict about it
// (containmentLeaseAnswer.supersedes): it refuses transiently.
func TestShortDeadlineWaiterHonoursANewerRefusalLandingMidWait(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	markWorkStoreRemote(t, true)
	shortenContainmentWaits(t, containmentVerdictLockWait, 50*time.Millisecond)
	published := recheckLease(t, cityPath, target)
	fullReport := confirmInfraContainment(cityPath, target, "gc", io.Discard)
	censuses := countWorkStoreCensuses(t, source, nil)
	locks := countVerdictLockAttempts(t)
	lease, asks := switchableLeaseListener(t, cityPath)
	setProcessDeadline(t, deadlineIn(3*time.Second), deadlineIn(3*time.Second))

	got := make(chan infraMigrationReport, 1)
	go func() { got <- oneShotContainmentCheck(cityPath, cfg) }()
	awaitCond(t, func() bool { return asks.Load() >= 1 }, "the one-shot's first lease fetch")
	verdictTakenAt := time.Now().Add(-time.Second)
	lease.Store(refusingLeaseLike(published))
	awaitCond(t, func() bool { return asks.Load() >= 3 }, "the waiter hearing the refusal")
	recordSharedContainmentVerdict(target, fullReport, verdictTakenAt, time.Millisecond)
	if _, ok := readContainmentVerdict(target); !ok {
		t.Fatal("fixture: no shared verdict written")
	}
	report := <-got
	if report.Outcome != infraMigrationUncheckable || !report.Transient {
		t.Fatalf("a short-deadline waiter = %s (transient %v) after the controller refused this state; want a transient refusal, not the older shared verdict", report.Outcome, report.Transient)
	}
	if c, l := censuses.Load(), locks.Load(); c != 0 || l != 0 {
		t.Fatalf("%d census(es), %d lock attempt(s); want none", c, l)
	}
}

// TestLockWaiterHonoursANewerRefusalLandingMidWait: a lock waiter that hears the controller refuse this very state mid-wait must
// not then accept an older shared verdict about it when its wait runs out.
func TestLockWaiterHonoursANewerRefusalLandingMidWait(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	setProcessDeadline(t, "", "")
	shortenContainmentWaits(t, 800*time.Millisecond, 50*time.Millisecond)
	published := recheckLease(t, cityPath, target)
	fullReport := confirmInfraContainment(cityPath, target, "gc", io.Discard)
	censuses := countWorkStoreCensuses(t, source, nil)
	lease, asks := switchableLeaseListener(t, cityPath)
	held, outcome := lockContainmentVerdict(target, time.Second, nil)
	if outcome != containmentVerdictLocked {
		t.Fatal("fixture: could not take the verdict lock")
	}
	defer held()

	got := make(chan infraMigrationReport, 1)
	go func() { got <- oneShotContainmentCheck(cityPath, cfg) }()
	awaitCond(t, func() bool { return asks.Load() >= 1 }, "the waiter's first lease fetch")
	verdictTakenAt := time.Now().Add(-time.Second)
	lease.Store(refusingLeaseLike(published))
	awaitCond(t, func() bool { return asks.Load() >= 3 }, "the waiter hearing the refusal")
	recordSharedContainmentVerdict(target, fullReport, verdictTakenAt, time.Millisecond)
	report := <-got
	if report.Outcome != infraMigrationUncheckable || !report.Transient {
		t.Fatalf("a lock waiter = %s (transient %v) after the controller refused this state; want a transient refusal, not the older shared verdict", report.Outcome, report.Transient)
	}
	if c := censuses.Load(); c != 0 {
		t.Fatalf("%d census(es); want none", c)
	}
}

// TestLockWaiterAsksBeforeTrustingTheSharedVerdict: the final ask comes
// before the shared verdict, so a refusal the controller
// gives only then still supersedes an older shared verdict.
func TestLockWaiterAsksBeforeTrustingTheSharedVerdict(t *testing.T) {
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
	prev := acquireContainmentVerdictLock
	acquireContainmentVerdictLock = func(target infraBindingTarget, wait time.Duration, answered func() bool) (func(), containmentVerdictLockOutcome) {
		release, outcome := prev(target, wait, answered)
		verdictTakenAt := time.Now().Add(-time.Second)
		lease.Store(refusingLeaseLike(published))
		recordSharedContainmentVerdict(target, fullReport, verdictTakenAt, time.Millisecond)
		return release, outcome
	}
	t.Cleanup(func() { acquireContainmentVerdictLock = prev })

	report := oneShotContainmentCheck(cityPath, cfg)
	if report.Outcome != infraMigrationUncheckable || !report.Transient {
		t.Fatalf("a waiter = %s (transient %v); want a transient refusal: the controller's final answer supersedes the older shared verdict", report.Outcome, report.Transient)
	}
	if c := censuses.Load(); c != 0 {
		t.Fatalf("%d census(es); want none", c)
	}
}
