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
//  2. otherwise takes the binding's verdict lock, a kernel file lock, for at
//     most containmentVerdictLockWait, and once it holds the lock reads the
//     verdict again: the holder it waited for has usually just written one;
//  3. otherwise runs the full check, as before, and leaves what it found for
//     the next process.
//
// So among one-shots at most one full check runs per binding at a time, and
// about one per freshness window.
//
// Nothing here decides a refusal, and nothing here can fail a command. A
// verdict is accepted only when it is serving or degraded-serving; anything
// else, and every failure on the way — a lock that cannot be taken or is not
// released in time, a verdict that will not read, parse or write — leaves the
// caller running the full check exactly as it did before this file existed.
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
	"io"
	"os"
	"path/filepath"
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

// containmentVerdictLockWait and containmentVerdictRemoteLockWait bound how
// long a one-shot waits for another one-shot's full check before it runs its
// own (containmentVerdictLockWaitFor). Each is the longest the holder's
// work-store read may legitimately run, plus a minute for the rest of its
// check: the native read budget (90s) on a local work store, and the
// whole-ledger deadline (beads.RemoteLedgerScanDeadline) on a remote one,
// whose census may run that long without anything being wrong. So a waiter
// never gives up on a holder that is still within its own deadline — giving up
// sooner would send every waiter to its own census exactly when the store is
// slowest — and only a holder stopped or hung past it costs a waiter its own
// full check, as before. Vars so a test can shorten them.
var (
	containmentVerdictLockWait       = 90*time.Second + time.Minute
	containmentVerdictRemoteLockWait = beads.RemoteLedgerScanDeadline + time.Minute
)

// containmentVerdictLockWaitFor is how long a one-shot on cityPath waits for
// the verdict lock: containmentVerdictRemoteLockWait when the city's work
// store answers remotely (workStoreReadsRemotely), else
// containmentVerdictLockWait.
func containmentVerdictLockWaitFor(cityPath string) time.Duration {
	if workStoreReadsRemotely(cityPath) {
		return containmentVerdictRemoteLockWait
	}
	return containmentVerdictLockWait
}

// workStoreReadsRemotely reports whether cityPath's work store is a remote
// one — its .beads/metadata.json names a backend that answers every read
// from a shared server (contract.BackendServesRemotely: http) — whose
// census may run to the whole-ledger deadline. An unreadable metadata file
// reads as local, which only shortens the wait. A var so a test can mark a
// city remote without a server behind it.
var workStoreReadsRemotely = func(cityPath string) bool {
	backend, _, err := contract.ReadMetadataBackend(fsys.OSFS{}, scopeMetadataJSONPath(cityPath))
	return err == nil && contract.BackendServesRemotely(backend)
}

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
func sharedContainmentReport(cityPath string, target infraBindingTarget, logPrefix string, stderr io.Writer, lease containmentLeaseAnswer) infraMigrationReport {
	if containmentLeaseDisabled() {
		return confirmInfraContainment(cityPath, target, logPrefix, stderr)
	}
	if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
		return report
	}
	if release, locked := acquireContainmentVerdictLock(target, containmentVerdictLockWaitFor(cityPath)); locked {
		defer release()
		if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
			return report
		}
	} else if report, ok := acceptSharedContainmentVerdict(cityPath, target, lease); ok {
		// No lock — one this process cannot take, or a holder still at it past
		// the wait — but the verdict may have landed meanwhile.
		return report
	}
	takenAt := time.Now()
	report := confirmInfraContainment(cityPath, target, logPrefix, stderr)
	recordSharedContainmentVerdict(target, report, takenAt, time.Since(takenAt))
	return report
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

// acquireContainmentVerdictLock is lockContainmentVerdict behind a seam, so a
// test can tell when every concurrent one-shot has reached the lock.
var acquireContainmentVerdictLock = lockContainmentVerdict

// lockContainmentVerdict takes target's verdict lock, waiting at most wait,
// and returns its release. ok is false when it could not: a binding root it
// cannot create the lock file in, a lock that failed, or another one-shot
// still holding it when the wait ran out.
func lockContainmentVerdict(target infraBindingTarget, wait time.Duration) (release func(), ok bool) {
	path := containmentVerdictLockPath(target)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	// A wait that is not positive is one attempt, never filelock's blocking
	// wait, which a zero Timeout would otherwise ask for.
	lock, err := filelock.Acquire(f, filelock.Options{
		Mode:        filelock.Exclusive,
		NonBlocking: wait <= 0,
		Timeout:     max(wait, 0),
		RetryEvery:  containmentVerdictLockPoll,
		Label:       path,
	})
	if err != nil {
		_ = f.Close()
		return nil, false
	}
	return func() {
		_ = lock.Release()
		_ = f.Close()
	}, true
}
