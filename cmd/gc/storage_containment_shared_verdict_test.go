package main

// Tests for the one-shot fallback behind the containment lease
// (storage_containment_shared_verdict.go): concurrent one-shots with no lease
// to accept share one full census; the verdict it leaves is accepted only
// under the lease's own discipline, and every reason to distrust it sends the
// caller to its own full check rather than to a refusal; and no failure of
// the sharing machinery ever fails a command.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/testutil"
)

// censusCountingStore counts the census reads a containment check makes of
// the work store (readInfraSnapshotRows), and holds each one until hold
// closes when hold is non-nil. It counts only a full scan asked for as one
// (beads.ListFullScan), so every count in this file is also the proof that
// the census asks for the remote full-scan deadline.
type censusCountingStore struct {
	beads.Store
	censuses *atomic.Int32
	hold     <-chan struct{}
}

func (s censusCountingStore) ListFullScan(q beads.ListQuery) ([]beads.Bead, error) {
	if beads.IsFullScan(q) {
		s.censuses.Add(1)
		if s.hold != nil {
			<-s.hold
		}
	}
	return s.List(q)
}

// countWorkStoreCensuses points the work-store seam at source behind a census
// counter for the rest of the test.
func countWorkStoreCensuses(t *testing.T, source beads.Store, hold <-chan struct{}) *atomic.Int32 {
	t.Helper()
	censuses := new(atomic.Int32)
	prev := openInfraMigrationSource
	openInfraMigrationSource = func(string) (beads.Store, error) {
		return censusCountingStore{Store: source, censuses: censuses, hold: hold}, nil
	}
	t.Cleanup(func() { openInfraMigrationSource = prev })
	return censuses
}

// trustSharedVerdictBuild runs the test as a build whose classifier basis two
// processes can share (classifierBuildIdentityTrusted): an untagged make
// build of a clean commit. The test binary itself carries no commit stamp,
// so without this the shared path is skipped, as it is for any build whose
// basis carries a per-process nonce.
func trustSharedVerdictBuild(t *testing.T) {
	t.Helper()
	setGCBuildIdentity(t, "dev", "c91f5744a2", "(devel)")
	// Every test starts as a fresh process that has not yet waited out a
	// lock wait.
	containmentVerdictWaitSpent.Store(false)
	t.Cleanup(func() { containmentVerdictWaitSpent.Store(false) })
	if !classifierBuildIdentityTrusted() {
		t.Fatal("fixture: the build identity is not trusted, so no verdict could be shared")
	}
}

// sharedVerdictCity is convergedInfraCity under a trusted build identity.
func sharedVerdictCity(t *testing.T) (cityPath string, cfg *config.City, source beads.Store, target infraBindingTarget) {
	t.Helper()
	trustSharedVerdictBuild(t)
	return convergedInfraCity(t)
}

// oneShotContainmentCheck is the CLI funnel's own call shape: a leased
// re-check (storageBootGateWith with opts.lease, cli_storage_routes.go).
func oneShotContainmentCheck(cityPath string, cfg *config.City) infraMigrationReport {
	return checkInfraClassConvergenceWith(cityPath, cfg, "gc", io.Discard, storageBootGateOpts{lease: true})
}

// mustServeConverged fails the test unless report is the converged verdict.
func mustServeConverged(t *testing.T, what string, report infraMigrationReport) {
	t.Helper()
	if report.Outcome != infraMigrationConverged {
		t.Fatalf("%s = %s, want converged (fault: %v)", what, report.Outcome, report.Fault)
	}
}

// rewriteContainmentVerdict applies edit to target's shared verdict on disk.
func rewriteContainmentVerdict(t *testing.T, target infraBindingTarget, edit func(*containmentVerdictFile)) {
	t.Helper()
	verdict, ok := readContainmentVerdict(target)
	if !ok {
		t.Fatalf("fixture: no shared verdict at %s to rewrite", containmentVerdictPath(target))
	}
	edit(&verdict)
	data, err := json.Marshal(verdict)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(containmentVerdictPath(target), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// concurrentOneShotChecks runs checks one-shot containment checks of the city
// at once and returns how many whole-ledger censuses of the work store they
// made between them. The first census is held until every check has reached
// the verdict lock, so each check past the first either waits for that census
// or runs its own: whatever lets them all through without waiting is what the
// count measures.
func concurrentOneShotChecks(t *testing.T, cityPath string, cfg *config.City, source beads.Store, checks int) int32 {
	t.Helper()
	hold := make(chan struct{})
	var release sync.Once
	releaseHold := func() { release.Do(func() { close(hold) }) }
	t.Cleanup(releaseHold)
	censuses := countWorkStoreCensuses(t, source, hold)

	reached := make(chan struct{}, checks)
	prevLock := acquireContainmentVerdictLock
	acquireContainmentVerdictLock = func(target infraBindingTarget, wait time.Duration, answered func() bool) (func(), containmentVerdictLockOutcome) {
		reached <- struct{}{}
		return prevLock(target, wait, answered)
	}
	t.Cleanup(func() { acquireContainmentVerdictLock = prevLock })

	reports := make([]infraMigrationReport, checks)
	var wg sync.WaitGroup
	for i := range checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reports[i] = oneShotContainmentCheck(cityPath, cfg)
		}()
	}
	deadline := time.After(hangBudget)
	for n := 0; n < checks; n++ {
		select {
		case <-reached:
		case <-deadline:
			releaseHold()
			wg.Wait()
			t.Fatalf("only %d of %d concurrent one-shot checks reached the verdict lock; %d census(es) ran", n, checks, censuses.Load())
		}
	}
	releaseHold()
	wg.Wait()
	for _, report := range reports {
		mustServeConverged(t, "a concurrent one-shot check", report)
	}
	return censuses.Load()
}

// TestConcurrentOneShotChecksRunOneFullCensus is the fix itself: one-shot
// containment checks with no lease to accept, all running at once against one
// converged binding, read the work store's whole ledger once between them.
// The first to take the verdict lock runs the census; the rest wait on the
// lock, take it in turn, and accept the verdict it left instead of reading
// the ledger again. Without the lock every one of them would read it.
func TestConcurrentOneShotChecksRunOneFullCensus(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	const checks = 12
	if got := concurrentOneShotChecks(t, cityPath, cfg, source, checks); got != 1 {
		t.Fatalf("%d concurrent one-shot checks read the work store's whole ledger %d times, want once between them", checks, got)
	}
	if _, ok := readContainmentVerdict(target); !ok {
		t.Fatal("the one census left no shared verdict behind")
	}
}

// TestOneShotWaitersRefuseTransientlyBehindASlowHolder: a one-shot that waits
// out containmentVerdictLockWait behind another one-shot's census — a census
// of a slow remote store may run for minutes — gets a transient refusal naming
// the check in progress, at once, instead of a census of its own beside the
// holder's or a block that outlasts its hook. The holder's census is the only
// one; it still serves the converged city, and the next one-shot accepts the
// verdict it left.
func TestOneShotWaitersRefuseTransientlyBehindASlowHolder(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	hold := make(chan struct{})
	var release sync.Once
	releaseHold := func() { release.Do(func() { close(hold) }) }
	t.Cleanup(releaseHold)
	censuses := countWorkStoreCensuses(t, source, hold)
	prevWait := containmentVerdictLockWait
	containmentVerdictLockWait = 50 * time.Millisecond
	t.Cleanup(func() { containmentVerdictLockWait = prevWait })

	holder := make(chan infraMigrationReport, 1)
	go func() { holder <- oneShotContainmentCheck(cityPath, cfg) }()
	awaitCond(t, func() bool { return censuses.Load() == 1 }, "the holder's census starting")

	const waiters = 4
	for i := range waiters {
		// The bound is the assertion: a waiter returns once its own short wait
		// is over, not when the holder's census ends, which here is never
		// until the test releases it.
		got := make(chan infraMigrationReport, 1)
		go func() { got <- oneShotContainmentCheck(cityPath, cfg) }()
		var report infraMigrationReport
		select {
		case report = <-got:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Fatalf("waiter %d was still blocked %s after reaching a lock held past its %s wait: it waited on the holder's census instead of refusing", i, testutil.GoroutineRaceTimeout, containmentVerdictLockWait)
		}
		if report.Outcome != infraMigrationUncheckable || !report.Transient {
			t.Fatalf("waiter %d behind a census past the wait = %s (transient %v), want a transient refusal", i, report.Outcome, report.Transient)
		}
		for _, want := range []string{"in progress", target.Binding, "retry shortly"} {
			if report.Fault == nil || !strings.Contains(report.Fault.Error(), want) {
				t.Fatalf("waiter %d's refusal %v does not say %q", i, report.Fault, want)
			}
		}
	}
	if got := censuses.Load(); got != 1 {
		t.Fatalf("%d waiters behind a slow holder made %d census(es) in all, want only the holder's", waiters, got)
	}

	releaseHold()
	mustServeConverged(t, "the holder", <-holder)
	mustServeConverged(t, "a one-shot after the holder finished", oneShotContainmentCheck(cityPath, cfg))
	if got := censuses.Load(); got != 1 {
		t.Fatalf("the one-shot after the holder read the ledger again (%d censuses in all), want it to accept the holder's verdict", got)
	}
}

// TestUntrustedBuildsDoNotShare: a build whose classifier basis carries a
// per-process nonce (no trusted commit stamp) can never match another
// process's verdict, so it does not share at all — no lock, no verdict file,
// no waiting on another process's census — and every one-shot runs its own
// full check, exactly as before.
func TestUntrustedBuildsDoNotShare(t *testing.T) {
	cityPath, cfg, source, target := convergedInfraCity(t)
	setGCBuildIdentity(t, "dev", "", "(devel)")
	if classifierBuildIdentityTrusted() {
		t.Fatal("fixture: a build with no commit stamp reads as trusted")
	}
	censuses := countWorkStoreCensuses(t, source, nil)
	mustServeConverged(t, "the first one-shot check", oneShotContainmentCheck(cityPath, cfg))
	mustServeConverged(t, "the second one-shot check", oneShotContainmentCheck(cityPath, cfg))
	if got := censuses.Load(); got != 2 {
		t.Fatalf("an untrusted build's two one-shot checks read the ledger %d times, want two full censuses", got)
	}
	for _, path := range []string{containmentVerdictPath(target), containmentVerdictLockPath(target)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("an untrusted build left %s behind (err %v)", path, err)
		}
	}
}

// TestSharedVerdictTakenAtIsTheChecksStart pins taken_at, which the verdict's
// age is measured from, to the start of the check that produced it: before
// its work-store read, never at the write after it, so a slow census cannot
// make its verdict look younger than it is.
func TestSharedVerdictTakenAtIsTheChecksStart(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	var censusStarted time.Time
	prev := openInfraMigrationSource
	openInfraMigrationSource = func(string) (beads.Store, error) {
		return &sideEffectOnFirstListStore{Store: source, before: func() { censusStarted = time.Now() }}, nil
	}
	t.Cleanup(func() { openInfraMigrationSource = prev })

	mustServeConverged(t, "the one-shot check", oneShotContainmentCheck(cityPath, cfg))
	verdict, ok := readContainmentVerdict(target)
	if !ok {
		t.Fatal("the one-shot check left no shared verdict")
	}
	if censusStarted.IsZero() {
		t.Fatal("fixture: the check never read the work store")
	}
	if verdict.TakenAt.After(censusStarted) {
		t.Fatalf("the verdict's taken_at %s is after its census started at %s: the age would be measured from the write, not the check's start", verdict.TakenAt, censusStarted)
	}
}

// TestSharedVerdictDistrustSendsTheCallerToTheFullCheck: once one one-shot
// has left a verdict, the next accepts it without reading the work store —
// until anything it rests on changes. Each change below sends the next
// one-shot to its own full census, and the census, not the verdict, decides:
// every case still serves the converged city, so no rejected verdict ever
// turns into a refusal on its own.
func TestSharedVerdictDistrustSendsTheCallerToTheFullCheck(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, cityPath string, target infraBindingTarget)
	}{
		{"the marker", func(t *testing.T, _ string, target infraBindingTarget) {
			data, err := os.ReadFile(target.MarkerPath())
			if err != nil {
				t.Fatal(err)
			}
			body := strings.TrimRight(string(data), "\n")
			cut := strings.LastIndex(body, " ")
			rewritten := body[:cut+1] + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + "\n"
			if err := os.WriteFile(target.MarkerPath(), []byte(rewritten), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"the manifest", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteInfraManifestInPlace(t, target)
		}},
		{"the database file (a restore)", func(t *testing.T, _ string, target infraBindingTarget) {
			data, err := os.ReadFile(target.Database)
			if err != nil {
				t.Fatal(err)
			}
			restored := target.Database + ".restored"
			if err := os.WriteFile(restored, data, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(restored, target.Database); err != nil {
				t.Fatal(err)
			}
		}},
		{"the work-store identity", func(t *testing.T, cityPath string, _ infraBindingTarget) {
			// The marker records no project, so a project id appearing does not
			// contradict it (no identity hold); it changes the basis alone.
			writeScopeProjectID(t, cityPath, "prj-arrived-later")
		}},
		{"the classifier (another build)", func(t *testing.T, _ string, _ infraBindingTarget) {
			setGCBuildIdentity(t, "9.9.9", "c91f5744a2", "9.9.9")
		}},
		{"the verdict's age past its freshness", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) {
				v.TakenAt = time.Now().Add(-time.Duration(v.Lease.FreshMS+1000) * time.Millisecond)
			})
		}},
		{"the verdict's age past the lease's cap", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) {
				v.Lease.FreshMS = time.Hour.Milliseconds()
				v.TakenAt = time.Now().Add(-containmentLeaseAcceptCap - time.Minute)
			})
		}},
		{"a verdict from the future (the clock stepped back)", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.TakenAt = time.Now().Add(time.Minute) })
		}},
		{"a refusing verdict", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) {
				v.Lease.Outcome = infraMigrationStranded.String()
				v.Lease.Serving, v.Lease.ServesDegraded = false, false
				v.Lease.Stranded = []string{"gc-held"}
			})
		}},
		{"a retained-copies verdict", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) {
				v.Lease.Outcome = infraMigrationRetained.String()
				v.Lease.Serving = false
			})
		}},
		{"an incomplete verdict", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.Lease.Complete = false })
		}},
		{"another binding", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.Lease.Binding = "elsewhere" })
		}},
		{"another database", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.Lease.Database += ".other" })
		}},
		{"an empty basis", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.Lease.Basis = containmentBasis{} })
		}},
		{"another lease protocol", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.Lease.V = containmentLeaseProtocolVersion + 1 })
		}},
		{"another verdict format", func(t *testing.T, _ string, target infraBindingTarget) {
			rewriteContainmentVerdict(t, target, func(v *containmentVerdictFile) { v.Format = containmentVerdictFormat + 1 })
		}},
		{"an unparseable verdict", func(t *testing.T, _ string, target infraBindingTarget) {
			if err := os.WriteFile(containmentVerdictPath(target), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			censuses := countWorkStoreCensuses(t, source, nil)
			mustServeConverged(t, "the first one-shot check", oneShotContainmentCheck(cityPath, cfg))
			mustServeConverged(t, "the second one-shot check", oneShotContainmentCheck(cityPath, cfg))
			if got := censuses.Load(); got != 1 {
				t.Fatalf("fixture: two one-shot checks read the ledger %d times, want once: the second did not accept the verdict the first left", got)
			}

			tc.change(t, cityPath, target)
			mustServeConverged(t, "the one-shot check after "+tc.name+" changed", oneShotContainmentCheck(cityPath, cfg))
			if got := censuses.Load(); got != 2 {
				t.Fatalf("after %s changed the next one-shot check read the ledger %d time(s) in all, want a census of its own (2)", tc.name, got)
			}
		})
	}
}

// TestANewerLeaseAboutTheSameStateSupersedesTheSharedVerdict: reaching the
// shared verdict means the controller's lease was not accepted. When the
// controller answered about this very state AFTER the shared verdict was
// taken — here a refusal — its answer is the newer word, and the shared
// verdict must not stand in for it: the caller runs its own full check. A
// lease about the same state taken BEFORE the shared verdict (a lapsed one, or
// one whose refresh failed) does not stop the shared verdict being accepted;
// that is the case the sharing exists for.
func TestANewerLeaseAboutTheSameStateSupersedesTheSharedVerdict(t *testing.T) {
	for _, tc := range []struct {
		name        string
		lease       func(base containmentLease, verdictTakenAt time.Time) containmentLease
		wantCensus2 int32
	}{
		{"a newer refusing lease", func(base containmentLease, _ time.Time) containmentLease {
			base.Outcome = infraMigrationStranded.String()
			base.Serving, base.ServesDegraded = false, false
			base.Stranded = []string{"gc-held"}
			base.TakenAt, base.LastAttemptAt = time.Now(), time.Now()
			return base
		}, 2},
		{"an older refusing lease", func(base containmentLease, verdictTakenAt time.Time) containmentLease {
			base.Outcome = infraMigrationStranded.String()
			base.Serving, base.ServesDegraded = false, false
			base.Stranded = []string{"gc-held"}
			base.TakenAt = verdictTakenAt.Add(-time.Minute)
			base.LastAttemptAt = base.TakenAt
			return base
		}, 1},
		{"an older lapsed serving lease", func(base containmentLease, verdictTakenAt time.Time) containmentLease {
			base.TakenAt = verdictTakenAt.Add(-time.Second)
			base.LastAttemptAt = base.TakenAt
			base.FreshMS = 0
			return base
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg, source, target := sharedVerdictCity(t)
			recheck := &strandRecheck{cityPath: cityPath, target: target, stderr: io.Discard, logPrefix: "gc start", routes: &storageRoutes{target: target}}
			recheck.tick()
			base := recheck.routes.lease.Load()
			if base == nil || !base.Serving {
				t.Fatalf("fixture: the recheck published %+v, want a serving lease", base)
			}

			censuses := countWorkStoreCensuses(t, source, nil)
			mustServeConverged(t, "the one-shot check that leaves the verdict", oneShotContainmentCheck(cityPath, cfg))
			verdict, ok := readContainmentVerdict(target)
			if !ok {
				t.Fatal("fixture: the first one-shot check left no shared verdict")
			}
			if base.Basis != verdict.Lease.Basis {
				t.Fatalf("fixture: the lease and the verdict describe different bases:\n lease   %+v\n verdict %+v", base.Basis, verdict.Lease.Basis)
			}

			served := tc.lease(*base, verdict.TakenAt)
			bornSplitLeaseListener(t, cityPath, &served)
			mustServeConverged(t, "the one-shot check behind "+tc.name, oneShotContainmentCheck(cityPath, cfg))
			if got := censuses.Load(); got != tc.wantCensus2 {
				t.Fatalf("behind %s the one-shot checks read the ledger %d time(s) in all, want %d", tc.name, got, tc.wantCensus2)
			}
		})
	}
}

// TestSharedVerdictFailuresNeverFailTheCommand: every way the sharing can
// fail costs the caller the shortcut, never its command. The check still
// runs, in full, and serves the converged city.
func TestSharedVerdictFailuresNeverFailTheCommand(t *testing.T) {
	t.Run("the lock file cannot be opened", func(t *testing.T) {
		cityPath, cfg, source, target := sharedVerdictCity(t)
		censuses := countWorkStoreCensuses(t, source, nil)
		if err := os.MkdirAll(containmentVerdictLockPath(target), 0o755); err != nil {
			t.Fatal(err)
		}
		mustServeConverged(t, "a one-shot check with no lock to take", oneShotContainmentCheck(cityPath, cfg))
		if got := censuses.Load(); got != 1 {
			t.Fatalf("a one-shot check that could not take the lock read the ledger %d times, want its own full census", got)
		}
		// Only a lock holder writes the verdict, so a check that ran without
		// the lock can never overwrite a holder's newer one.
		if _, err := os.Stat(containmentVerdictPath(target)); !os.IsNotExist(err) {
			t.Fatalf("a one-shot check that ran without the lock left a shared verdict (err %v)", err)
		}
	})
	t.Run("another one-shot holds the lock past the wait", func(t *testing.T) {
		// Not a failure of the sharing but the census it exists to protect,
		// still running: the waiter refuses transiently, without a census of
		// its own (TestOneShotWaitersRefuseTransientlyBehindASlowHolder), and
		// the refusal is never memoized.
		cityPath, cfg, source, target := sharedVerdictCity(t)
		censuses := countWorkStoreCensuses(t, source, nil)
		held, outcome := lockContainmentVerdict(target, time.Second, nil)
		if outcome != containmentVerdictLocked {
			t.Fatal("fixture: could not take the verdict lock")
		}
		defer held()
		prevWait := containmentVerdictLockWait
		containmentVerdictLockWait = 50 * time.Millisecond
		t.Cleanup(func() { containmentVerdictLockWait = prevWait })
		report := oneShotContainmentCheck(cityPath, cfg)
		if report.Outcome != infraMigrationUncheckable || !report.Transient {
			t.Fatalf("a one-shot behind a lock held past the wait = %s (transient %v), want a transient refusal", report.Outcome, report.Transient)
		}
		if got := censuses.Load(); got != 0 {
			t.Fatalf("a one-shot behind a lock held past the wait read the ledger %d times, want none", got)
		}
	})
	t.Run("the verdict can be neither written nor read", func(t *testing.T) {
		cityPath, cfg, source, target := sharedVerdictCity(t)
		censuses := countWorkStoreCensuses(t, source, nil)
		if err := os.MkdirAll(containmentVerdictPath(target), 0o755); err != nil {
			t.Fatal(err)
		}
		mustServeConverged(t, "the first one-shot check with no verdict to write", oneShotContainmentCheck(cityPath, cfg))
		mustServeConverged(t, "the second one-shot check with no verdict to read", oneShotContainmentCheck(cityPath, cfg))
		if got := censuses.Load(); got != 2 {
			t.Fatalf("two one-shot checks with no verdict to share read the ledger %d times, want two full censuses", got)
		}
	})
}

// TestRecordSharedContainmentVerdictFollowsTheLeasesRules pins the writer:
// a verdict a reader with the same basis would accept is written; a
// definitive verdict no reader would accept removes the old one (a newer
// check no longer vouches for it, as a definitive recheck tick replaces the
// lease); an uncheckable report leaves it alone (a check that could not run
// says nothing new, as a transient recheck failure keeps the lease).
func TestRecordSharedContainmentVerdictFollowsTheLeasesRules(t *testing.T) {
	cityPath, _, _, target := sharedVerdictCity(t)
	serving := confirmInfraContainment(cityPath, target, "gc", io.Discard)
	mustServeConverged(t, "the fixture's own check", serving)

	record := func(report infraMigrationReport) {
		recordSharedContainmentVerdict(target, report, time.Now(), time.Second)
	}
	present := func() bool {
		_, err := os.Stat(containmentVerdictPath(target))
		return err == nil
	}

	record(serving)
	if !present() {
		t.Fatal("a serving, complete, based verdict was not written")
	}
	info, err := os.Stat(containmentVerdictPath(target))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("the shared verdict's mode = %v, want 0600", perm)
	}
	if _, ok := acceptSharedContainmentVerdict(cityPath, target, containmentLeaseAnswer{}); !ok {
		t.Fatal("the verdict just written is not accepted by a reader with the same basis")
	}

	uncheckable := infraMigrationReport{Outcome: infraMigrationUncheckable, Fault: io.ErrUnexpectedEOF, basis: serving.basis}
	record(uncheckable)
	if !present() {
		t.Fatal("an uncheckable report removed the shared verdict: a check that could not run says nothing new about the city")
	}

	refusing := serving
	refusing.Outcome = infraMigrationRetained
	refusing.Retained = []string{"gc-retained"}
	record(refusing)
	if present() {
		t.Fatal("a definitive verdict no reader would accept left the older serving verdict in place")
	}

	record(serving)
	basisless := serving
	basisless.basis = containmentBasis{}
	record(basisless)
	if present() {
		t.Fatal("a definitive verdict with no basis left the older verdict in place")
	}
}

// TestKillSwitchTurnsTheSharedVerdictOff: GC_STORAGE_CONTAINMENT_LEASE=off
// turns the sharing off with the lease. Every one-shot runs its own full
// check, as before, and nothing is written to the binding root.
func TestKillSwitchTurnsTheSharedVerdictOff(t *testing.T) {
	resetContainmentLeaseKillSwitchForTest(t)
	t.Setenv(containmentLeaseKillSwitchEnv, "off")
	cityPath, cfg, source, target := sharedVerdictCity(t)
	censuses := countWorkStoreCensuses(t, source, nil)
	mustServeConverged(t, "the first one-shot check", oneShotContainmentCheck(cityPath, cfg))
	mustServeConverged(t, "the second one-shot check", oneShotContainmentCheck(cityPath, cfg))
	if got := censuses.Load(); got != 2 {
		t.Fatalf("with the kill switch set two one-shot checks read the ledger %d times, want two full censuses", got)
	}
	for _, path := range []string{containmentVerdictPath(target), containmentVerdictLockPath(target)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("with the kill switch set %s exists (err %v)", path, err)
		}
	}
}

// TestOnlyTheOneShotFunnelSharesAVerdict: the controller's boot and recheck
// and the operator commands run their own full check and never read or leave
// a shared verdict; only the CLI funnel's leased re-check does.
func TestOnlyTheOneShotFunnelSharesAVerdict(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	routes, err := storageBootGate(cityPath, cfg, "gc start", nil, io.Discard)
	if err != nil {
		t.Fatalf("the converged city refused: %v", err)
	}
	_ = routes.close()
	recheck := &strandRecheck{cityPath: cityPath, target: target, stderr: io.Discard, logPrefix: "gc start", routes: &storageRoutes{target: target}}
	recheck.tick()
	_ = confirmInfraConvergence(cityPath, target, "gc storage migrate", io.Discard)
	if _, err := os.Stat(containmentVerdictPath(target)); !os.IsNotExist(err) {
		t.Fatalf("a non-funnel check left a shared verdict (err %v)", err)
	}

	censuses := countWorkStoreCensuses(t, source, nil)
	mustServeConverged(t, "the funnel's one-shot check", oneShotContainmentCheck(cityPath, cfg))
	if _, ok := readContainmentVerdict(target); !ok {
		t.Fatal("the funnel's one-shot check left no shared verdict")
	}
	// censusCountingStore counts only a full scan asked for as one
	// (beads.ListFullScan), so this is also the proof that the census asks
	// for the remote full-scan deadline.
	if got := censuses.Load(); got != 1 {
		t.Fatalf("the funnel's one-shot check made %d whole-ledger read(s) of the work store, want its census to be exactly one", got)
	}
	// A verdict left for the controller's own checks would change nothing:
	// they never read it.
	var log bytes.Buffer
	routes, err = storageBootGate(cityPath, cfg, "gc start", nil, &log)
	if err != nil {
		t.Fatalf("the converged city refused: %v\n%s", err, log.String())
	}
	_ = routes.close()
	if got := censuses.Load(); got != 2 {
		t.Fatalf("the controller's boot read the ledger %d time(s) in all, want its own full census beside the funnel's verdict", got)
	}
}

// TestSharedVerdictCarriesADegradedVerdict: a stranded city served degraded
// shares its verdict like a converged one, ids and all, so a one-shot behind
// it warns exactly as one that ran the census would.
func TestSharedVerdictCarriesADegradedVerdict(t *testing.T) {
	cityPath, cfg, source, target := sharedVerdictCity(t)
	stray := mustCreateInfraBead(t, source, beads.Bead{Title: "finding", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-1"}})
	censuses := countWorkStoreCensuses(t, source, nil)

	first := oneShotContainmentCheck(cityPath, cfg)
	if !first.servesDegraded() {
		t.Fatalf("fixture: the stranded city's verdict = %s (degraded %v), want degraded serving", first.Outcome, first.servesDegraded())
	}
	second := oneShotContainmentCheck(cityPath, cfg)
	if got := censuses.Load(); got != 1 {
		t.Fatalf("two one-shot checks of a degraded city read the ledger %d times, want once", got)
	}
	if !second.servesDegraded() || len(second.Stranded) != 1 || second.Stranded[0] != stray.ID {
		t.Fatalf("the shared degraded verdict = %s stranded %v, want degraded naming %s", second.Outcome, second.Stranded, stray.ID)
	}
	if verdict, ok := readContainmentVerdict(target); !ok || !verdict.Lease.ServesDegraded {
		t.Fatalf("the shared verdict on disk = %+v (ok %v), want a degraded-serving one", verdict, ok)
	}
}
