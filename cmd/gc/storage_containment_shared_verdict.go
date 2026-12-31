package main

// The one-shot fallback behind the containment lease: single-flight, plus a
// short-lived verdict shared through the binding root.
//
// storage_containment_lease_fetch.go lets a one-shot process stand on the
// controller's last full containment check instead of repeating it. When no
// lease is acceptable — no controller, a boot that published none, a lapsed
// lease, a recheck whose last attempt failed reading the work store — every
// one-shot process used to run the full check itself, and the full check
// reads the whole work-store ledger. On a remote work store with dozens of
// sessions that is dozens of concurrent ledger scans, arriving exactly when
// the store is struggling, and the scans that fail refuse the hooks that ran
// them.
//
// This file bounds that fallback. A one-shot that cannot accept a lease:
//
//  1. reads the verdict the last one-shot full check left beside the
//     binding's convergence marker, and accepts it only under the lease's own
//     discipline (acceptContainmentLease against this process's own basis
//     capture, its age measured here);
//  2. otherwise takes the binding's verdict lock, a kernel file lock, and once
//     it holds the lock reads the verdict again: the holder it waited for has
//     usually just written one;
//  3. otherwise, holding the lock, runs the full check, as before, and leaves
//     what it found for the next process.
//
// So among one-shots at most one full check runs per binding at a time, and
// about one per freshness window.
//
// A one-shot waits for the lock at most containmentVerdictLockWait, once per
// process: after one wait ran out, a later resolution in the same process
// tries the lock once without waiting (containmentVerdictWaitSpent). A holder
// still checking past that — a census of a slow remote store may run for
// minutes — gets a transient refusal back, naming the check in progress,
// rather than a census of the waiter's own beside it (a second concurrent
// census of the store is what this file exists to prevent) or a block that
// outlasts the hook that ran it. Agent hooks retry, and by then the holder's
// verdict, or the controller's lease, usually answers. While it waits it asks
// the controller for its lease again every containmentLeaseRefetchInterval,
// and once more before refusing, so a lease the controller publishes during
// the wait answers it at once.
//
// A process that could not finish a census does not start one. On a remote
// work store, a process whose parent handed it a deadline less than
// containmentCensusMinRunway away (a hook child of gc hook run, an order's
// condition check) takes no lock and runs no census: it would be killed
// mid-census, leaving no verdict, after holding the lock against every other
// process. It waits for the controller's lease or a shared verdict until just
// before its deadline instead, and otherwise refuses transiently too.
//
// Those transient refusals are the only ones this file produces; they are
// never memoized (storageGateTransientFault).
//
// Nothing else here decides a refusal or fails a command. A verdict is
// accepted only when it is serving or degraded-serving; anything else, and
// every other failure on the way — a lock file that cannot be opened, a
// verdict that will not read, parse or write — leaves the caller running the
// full check exactly as it did before this file existed. A build whose
// classifier basis carries a per-process nonce (classifierBuildIdentityTrusted
// false: no verdict it writes can match another process's basis) does not
// share at all: every one-shot runs its own full check, as before.
//
// The verdict is a file, which the lease deliberately is not (Option D in
// storage_containment_lease.go: a file outlives the process that wrote it).
// What makes a file safe here is that it vouches for nothing by being
// present: a reader accepts it only for a basis equal, field for field, to
// the one the reader captures itself, and only while it is younger than the
// freshness budget the controller's lease would carry for a check that took
// as long (strandRecheckFreshness), never past the lease's ten-minute cap.
// A stale or foreign file is simply a verdict nobody accepts.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/platform/filelock"
)

// containmentVerdictFormat is the shared verdict file's own format. A reader
// that does not recognize it ignores the file and runs the full check.
const containmentVerdictFormat = 1

const (
	// containmentVerdictFileName is the shared verdict, at the binding root
	// beside infra.migrated.
	containmentVerdictFileName = "infra.containment-verdict"
	// containmentVerdictLockName is the lock one-shot full checks take
	// before running, at the binding root beside the verdict. The kernel
	// releases it when its holder exits, however it exits, so a crashed
	// holder never leaves it held.
	containmentVerdictLockName = "infra.containment-verdict.lock"
)

// containmentVerdictLockWait bounds how long a one-shot waits for another
// one-shot's full check. A local census takes seconds, so a waiter there
// almost always finds the holder's verdict well inside it, as it would have
// finished its own check. A remote census may run for minutes; a waiter there
// gets a transient refusal once this passes, instead of blocking past the
// hook that ran it. 45 seconds is under the minute agent hooks commonly allow
// and far over a healthy local census. A var so a test can shorten it.
var containmentVerdictLockWait = 45 * time.Second

// workStoreReadsRemotely reports whether cityPath's work store is a remote
// one — its .beads/metadata.json names a backend that answers every read
// from a shared server (contract.BackendServesRemotely: http) — whose census
// may run to beads.RemoteLedgerScanDeadline, and whose controller recheck
// therefore refreshes its lease ahead of the lapse (strandRecheck.remote).
// An unreadable metadata file reads as local, which keeps today's cadence. A
// var so a test can mark a city remote without a server behind it.
var workStoreReadsRemotely = func(cityPath string) bool {
	backend, _, err := contract.ReadMetadataBackend(fsys.OSFS{}, scopeMetadataJSONPath(cityPath))
	return err == nil && contract.BackendServesRemotely(backend)
}

// containmentVerdictWaitSpent is set once this process has waited out a
// whole containmentVerdictLockWait behind another process's census. A command
// resolves its storage routes again after an unsettled answer expires
// (cliStorageRoutesUnsettledTTL), and each resolution used to wait the full
// bound again, so one command could stall for several of them before
// refusing. Once it is set, a later resolution tries the lock once, without
// waiting, and still accepts a lease or a shared verdict that has landed
// meanwhile, and takes the lock and runs the check if it finds the lock free;
// otherwise it refuses at once. The flag is process-wide, not per binding: one
// wait that ran out gives up the wait for every binding the process resolves
// after it. A one-shot process normally resolves one city, so that costs it
// little.
var containmentVerdictWaitSpent atomic.Bool

// containmentVerdictLockPoll is how often a waiting one-shot retries the lock.
const containmentVerdictLockPoll = 25 * time.Millisecond

// containmentVerdictFile is the shared verdict's on-disk shape: the lease a
// definitive check would publish (newContainmentLease), as its wire form at
// age zero, and the wall-clock time that check began. A reader recomputes
// the age itself from TakenAt and never trusts the stored age_ms.
type containmentVerdictFile struct {
	Format  int                  `json:"format"`
	TakenAt time.Time            `json:"taken_at"`
	Lease   containmentLeaseWire `json:"lease"`
}

// containmentLeaseAnswer is what a one-shot's lease fetch got back, kept so
// the shared verdict never stands in for a newer answer from the controller
// (supersedes).
type containmentLeaseAnswer struct {
	wire     containmentLeaseWire
	answered bool
	at       time.Time
}

// supersedes reports whether the controller answered with a verdict about
// basis, the state this process just captured, taken no earlier than
// takenAt. The controller has then looked at this exact state at least as
// recently as the shared verdict did, so the shared verdict must not stand in
// for its answer: reaching the shared verdict at all means that answer was
// not accepted (a refusal, an incomplete list), and a full check is what
// decides then, as it did before. A lease about another basis, or an older
// one (a lapsed lease, one whose last refresh failed), does not supersede.
func (a containmentLeaseAnswer) supersedes(basis containmentBasis, takenAt time.Time) bool {
	if !a.answered || basis.empty() || a.wire.Basis != basis {
		return false
	}
	if a.wire.AgeMS < 0 {
		return true
	}
	if a.wire.AgeMS > containmentLeaseAcceptCap.Milliseconds() {
		// Older than any verdict a reader accepts (acceptContainmentLease
		// caps every age at containmentLeaseAcceptCap), so older than
		// takenAt; and comparing it as a Duration could overflow.
		return false
	}
	leaseTakenAt := a.at.Add(-time.Duration(a.wire.AgeMS) * time.Millisecond)
	return !leaseTakenAt.Before(takenAt)
}

// containmentVerdictPath is target's shared verdict file.
func containmentVerdictPath(target infraBindingTarget) string {
	return filepath.Join(target.Root, containmentVerdictFileName)
}

// containmentVerdictLockPath is target's verdict lock file.
func containmentVerdictLockPath(target infraBindingTarget) string {
	return filepath.Join(target.Root, containmentVerdictLockName)
}

// sharedContainmentReport is confirmInfraConvergenceWith's fallback for a
// one-shot (opts.lease) process that could not accept a controller lease;
// lease is what the controller answered, if anything. It returns the shared
// verdict when one is acceptable, else the report of this process's own full
// check (confirmInfraContainment), taken at most one at a time per binding
// among one-shots. The kill switch (containmentLeaseDisabled) turns the
// sharing off with the lease: every caller then runs its own full check.
//
// A process whose own deadline cannot hold a census of its remote work store
// (shortContainmentDeadline) never takes the lock or runs the check: it waits
// for the controller's lease or a shared verdict instead
// (awaitContainmentVerdict). While a process waits for the lock it re-fetches
// the controller's lease every containmentLeaseRefetchInterval, and once more
// before it refuses, so a lease the controller publishes meanwhile answers it
// at once.
func sharedContainmentReport(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer, lease containmentLeaseAnswer) infraMigrationReport {
	if containmentLeaseDisabled() || !classifierBuildIdentityTrusted() {
		return confirmInfraContainment(cityPath, target, logPrefix, stderr)
	}
	if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
		return report
	}
	if deadline, short := shortContainmentDeadline(cityPath, time.Now()); short {
		return awaitContainmentVerdict(cityPath, target, logPrefix, stderr, lease, deadline)
	}
	var leased infraMigrationReport
	refetch := func() bool {
		report, answer, ok := leasedContainmentReport(cityPath, target)
		if answer.answered {
			lease = answer
		}
		if ok {
			leased = report
		}
		return ok
	}
	wait := containmentVerdictLockWait
	if containmentVerdictWaitSpent.Load() {
		wait = 0
	}
	release, outcome := acquireContainmentVerdictLock(target, wait, refetch)
	switch outcome {
	case containmentVerdictLeased:
		return leased
	case containmentVerdictLocked:
		defer release()
		if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
			return report
		}
		takenAt := time.Now()
		report := confirmInfraContainment(cityPath, target, logPrefix, stderr)
		recordSharedContainmentVerdict(target, report, takenAt, time.Since(takenAt))
		return report
	case containmentVerdictBusy:
		// Another one-shot is still checking past the wait. Its verdict, or
		// the controller's lease, may have landed meanwhile; otherwise this
		// refuses for now rather than census the store beside it. This
		// process has had its wait: a later resolution tries the lock once.
		containmentVerdictWaitSpent.Store(true)
		if refetch() {
			return leased
		}
		if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
			return report
		}
		return containmentCheckInProgressReport(target, logPrefix, stderr)
	default:
		// A lock this process cannot take at all costs only the sharing: the
		// full check runs, as it did before, and leaves nothing behind, since
		// only a lock holder writes the verdict.
		return confirmInfraContainment(cityPath, target, logPrefix, stderr)
	}
}

// containmentCensusMinRunway is the least time a process must have left
// before its own deadline to start a census of a remote work store itself. A
// census of a busy remote store runs for tens of seconds to minutes, so a
// process with less (a hook child of gc hook run, an order's condition
// check) would be killed or discarded mid-census, leaving no verdict for the
// next process and having held the verdict lock against every other one the
// whole time.
const containmentCensusMinRunway = 60 * time.Second

// containmentDeadlineReserveMax caps the time a short-deadline process keeps
// back from its deadline, after it stops waiting, to refuse and exit: a third
// of the time it had left when it began waiting, at most this.
const containmentDeadlineReserveMax = 3 * time.Second

// containmentLeaseFetchBudget is the longest one lease fetch can take: its
// dial, write and read timeouts together (fetchContainmentLease).
const containmentLeaseFetchBudget = containmentLeaseDialTimeout + containmentLeaseWriteTimeout + containmentLeaseReadTimeout

// containmentLeaseRefetchInterval is how often a waiting process asks the
// controller for its lease again, and a short-deadline process reads the
// shared verdict again. Each fetch is bounded by the lease's own socket
// timeouts (fetchContainmentLease). A var so a test can shorten it.
var containmentLeaseRefetchInterval = time.Second

// containmentProcessDeadline is the earliest deadline a parent handed this
// process: beads.StoreOpenDeadlineEnv and hookDeadlineEnv, each an absolute
// RFC 3339 time (UTC, nanosecond precision) by which the parent kills or
// discards it. ok is false when neither is set. A value that does not parse
// leaves no time, as it does for the store open and the hook's archive
// margin: the deadline is now.
func containmentProcessDeadline(now time.Time) (deadline time.Time, ok bool) {
	for _, name := range []string{beads.StoreOpenDeadlineEnv, hookDeadlineEnv} {
		raw := strings.TrimSpace(os.Getenv(name))
		if raw == "" {
			continue
		}
		d, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			d = now
		}
		if !ok || d.Before(deadline) {
			deadline, ok = d, true
		}
	}
	return deadline, ok
}

// shortContainmentDeadline reports whether, at now, this process must not
// start a census of cityPath's work store: the store is remote
// (workStoreReadsRemotely) and the process's own deadline
// (containmentProcessDeadline) leaves less than containmentCensusMinRunway.
// A local store, or a process without a deadline, is never short.
func shortContainmentDeadline(cityPath string, now time.Time) (time.Time, bool) {
	deadline, ok := containmentProcessDeadline(now)
	if !ok || deadline.Sub(now) >= containmentCensusMinRunway {
		return time.Time{}, false
	}
	if !workStoreReadsRemotely(cityPath) {
		return time.Time{}, false
	}
	return deadline, true
}

// awaitContainmentVerdict is a short-deadline process's whole fallback: it
// takes no lock and runs no census, but asks the controller for its lease and
// reads the shared verdict every containmentLeaseRefetchInterval until its
// deadline less a reserve, accepting either the moment one is usable, and
// otherwise returns the transient refusal. It starts a poll only while a
// whole lease fetch (containmentLeaseFetchBudget) still fits before that end,
// so a controller that never answers cannot carry it past its deadline.
// lease is the controller's last answer, kept current so the shared verdict
// never stands in for a newer one (containmentLeaseAnswer.supersedes).
func awaitContainmentVerdict(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer, lease containmentLeaseAnswer, deadline time.Time) infraMigrationReport {
	start := time.Now()
	reserve := min(containmentDeadlineReserveMax, max(deadline.Sub(start), 0)/3)
	end := deadline.Add(-reserve)
	for {
		// Each poll ends with a lease fetch, which a controller that accepts
		// the connection and never answers holds for its whole socket budget;
		// the poll starts only while that still fits before end.
		remaining := time.Until(end) - containmentLeaseFetchBudget
		if remaining <= 0 {
			break
		}
		<-time.NewTimer(min(containmentLeaseRefetchInterval, remaining)).C
		report, answer, ok := leasedContainmentReport(cityPath, target)
		if ok {
			return report
		}
		if answer.answered {
			lease = answer
		}
		if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
			return report
		}
	}
	fault := fmt.Errorf("a storage containment check of binding %q does not fit in this process's deadline (%s left; a check of a remote work store needs at least %s), and no controller lease or shared verdict arrived while it waited; retry shortly", target.Binding, max(deadline.Sub(start), 0).Round(time.Millisecond), containmentCensusMinRunway)
	fmt.Fprintf(stderr, "%s: %v\n", logPrefix, fault) //nolint:errcheck // best-effort stderr
	return infraMigrationReport{Outcome: infraMigrationUncheckable, Fault: fault, Transient: true}
}

// containmentCheckInProgressReport is the transient refusal a one-shot gets
// when another one-shot has held target's verdict lock past
// containmentVerdictLockWait: the check is in progress, nothing is wrong with
// the city as far as anything here knows, and a retry shortly finds the
// holder's verdict or the controller's lease.
func containmentCheckInProgressReport(target infraBindingTarget, logPrefix string, stderr io.Writer) infraMigrationReport {
	fault := fmt.Errorf("a storage containment check of binding %q is already in progress in another gc process and did not finish within %s; retry shortly", target.Binding, containmentVerdictLockWait)
	fmt.Fprintf(stderr, "%s: %v\n", logPrefix, fault) //nolint:errcheck // best-effort stderr
	return infraMigrationReport{Outcome: infraMigrationUncheckable, Fault: fault, Transient: true}
}

// acceptSharedContainmentVerdict reads target's shared verdict and accepts
// it under acceptContainmentLease's discipline, against a basis this process
// captures now: same protocol version, a serving or degraded-serving
// outcome, complete lists, the same binding and database, equal non-empty
// bases, and an age, measured here from the verdict's TakenAt, within its
// freshness budget and the lease's ten-minute cap. A clock that stepped back
// past TakenAt makes the age negative, which is rejected too. ok is false for
// anything else, including no verdict and a verdict the controller's own
// answer supersedes.
func acceptSharedContainmentVerdict(cityPath string, target infraBindingTarget, lease containmentLeaseAnswer) (infraMigrationReport, bool) {
	verdict, ok := readContainmentVerdict(target)
	if !ok {
		return infraMigrationReport{}, false
	}
	basis, err := captureContainmentBasis(cityPath, target)
	if err != nil {
		return infraMigrationReport{}, false
	}
	if lease.supersedes(basis, verdict.TakenAt) {
		return infraMigrationReport{}, false
	}
	wire := verdict.Lease
	// TakenAt came off disk, so it carries no monotonic reading: this is
	// wall-clock age, on the clock the writer also read.
	wire.AgeMS = time.Since(verdict.TakenAt).Milliseconds()
	wire.RecheckFailing, wire.RecheckFailingFromWorkStore = false, false
	return acceptContainmentLease(wire, target, basis)
}

// readContainmentVerdict reads target's shared verdict. ok is false for a
// missing, unreadable or unparseable file, or one in a format this build
// does not write.
func readContainmentVerdict(target infraBindingTarget) (containmentVerdictFile, bool) {
	data, err := os.ReadFile(containmentVerdictPath(target))
	if err != nil {
		return containmentVerdictFile{}, false
	}
	var verdict containmentVerdictFile
	if err := json.Unmarshal(data, &verdict); err != nil {
		return containmentVerdictFile{}, false
	}
	if verdict.Format != containmentVerdictFormat || verdict.TakenAt.IsZero() {
		return containmentVerdictFile{}, false
	}
	return verdict, true
}

// recordSharedContainmentVerdict leaves what a one-shot's own full check
// found for the next one-shot. takenAt is when that check began, before its
// basis capture and its work-store read, and took is how long it ran, which
// sizes the verdict's freshness exactly as a recheck tick's duration sizes
// the controller's lease (strandRecheckFreshness of the next adaptive
// interval).
//
// Only a definitive report changes the file. One a reader with the same
// basis would accept right now is written, atomically (temp file and rename,
// mode 0600); any other definitive report removes the file, because a newer
// check no longer vouches for the city the old verdict described, just as a
// definitive recheck tick replaces the controller's lease. An uncheckable
// report leaves the file alone: a check that could not run says nothing new
// about the city, as a transient recheck failure keeps the lease. Every
// failure here is ignored; it costs the next process the shortcut, never its
// command.
func recordSharedContainmentVerdict(target infraBindingTarget, report infraMigrationReport, takenAt time.Time, took time.Duration) {
	if report.Outcome == infraMigrationUncheckable {
		return
	}
	path := containmentVerdictPath(target)
	freshMS := strandRecheckFreshness(strandRecheckNextInterval(took), took).Milliseconds()
	lease := newContainmentLease(target, report, freshMS, takenAt)
	if lease == nil {
		_ = os.Remove(path)
		return
	}
	wire := lease.wire(takenAt)
	if _, ok := acceptContainmentLease(wire, target, report.basis); !ok {
		_ = os.Remove(path)
		return
	}
	data, err := json.Marshal(containmentVerdictFile{Format: containmentVerdictFormat, TakenAt: takenAt, Lease: wire})
	if err != nil {
		return
	}
	_ = fsys.WriteFileAtomic(fsys.OSFS{}, path, data, 0o600)
}

// containmentVerdictLockOutcome is how an attempt on the verdict lock ended.
type containmentVerdictLockOutcome int

const (
	// containmentVerdictLocked: this process holds the lock.
	containmentVerdictLocked containmentVerdictLockOutcome = iota
	// containmentVerdictBusy: another process held it for the whole wait.
	containmentVerdictBusy
	// containmentVerdictUnavailable: the lock could not be taken at all — a
	// lock file that cannot be opened or a lock call that failed.
	containmentVerdictUnavailable
	// containmentVerdictLeased: the wait's answered callback reported an
	// answer, so the wait ended without the lock.
	containmentVerdictLeased
)

// acquireContainmentVerdictLock is lockContainmentVerdict behind a seam, so a
// test can tell when every concurrent one-shot has reached the lock.
var acquireContainmentVerdictLock = lockContainmentVerdict

// lockContainmentVerdict takes target's verdict lock, waiting at most wait,
// and returns its release when it holds it (containmentVerdictLocked).
// containmentVerdictBusy is another one-shot still holding it when the wait
// ran out; containmentVerdictUnavailable is a lock that cannot be taken at
// all: a binding root it cannot create the lock file in, or a lock call that
// failed. While the lock is busy, answered, when non-nil, is called every
// containmentLeaseRefetchInterval; once it reports true the wait ends without
// the lock (containmentVerdictLeased).
func lockContainmentVerdict(target infraBindingTarget, wait time.Duration, answered func() bool) (release func(), outcome containmentVerdictLockOutcome) {
	path := containmentVerdictLockPath(target)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, containmentVerdictUnavailable
	}
	// Polled non-blocking, so contention (filelock.ErrBusy) is told apart
	// from a lock call that failed, and a wait that is not positive is a
	// single attempt rather than filelock's unbounded blocking wait.
	deadline := time.Now().Add(wait)
	nextAsk := time.Now().Add(containmentLeaseRefetchInterval)
	for {
		lock, err := filelock.Acquire(f, filelock.Options{Mode: filelock.Exclusive, NonBlocking: true, Label: path})
		if err == nil {
			return func() {
				_ = lock.Release()
				_ = f.Close()
			}, containmentVerdictLocked
		}
		if !errors.Is(err, filelock.ErrBusy) {
			_ = f.Close()
			return nil, containmentVerdictUnavailable
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			_ = f.Close()
			return nil, containmentVerdictBusy
		}
		if answered != nil && !time.Now().Before(nextAsk) {
			if answered() {
				_ = f.Close()
				return nil, containmentVerdictLeased
			}
			nextAsk = time.Now().Add(containmentLeaseRefetchInterval)
			continue
		}
		time.Sleep(min(containmentVerdictLockPoll, remaining))
	}
}
