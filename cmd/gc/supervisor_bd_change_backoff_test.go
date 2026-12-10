package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/supervisor"
)

// supervisorBDStub models the city's bd binary for the supervisor's init
// backoff through the two seams the fingerprint reads: initLookPath finds bd,
// bdVersionFingerprint identifies it.
type supervisorBDStub struct {
	mu      sync.Mutex
	missing bool
	readErr error
	mtime   int64
}

func installSupervisorBDStub(t *testing.T) *supervisorBDStub {
	t.Helper()
	s := &supervisorBDStub{mtime: 1}
	oldLookPath, oldID := initLookPath, bdVersionFingerprint
	t.Cleanup(func() { initLookPath, bdVersionFingerprint = oldLookPath, oldID })
	initLookPath = func(name string) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.missing {
			return "", fmt.Errorf("exec: %q: %w", name, os.ErrNotExist)
		}
		return "/opt/fake-bd/bin/" + name, nil
	}
	bdVersionFingerprint = func(path string) (bdBinaryID, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.readErr != nil {
			return bdBinaryID{}, s.readErr
		}
		return bdBinaryID{Path: path, Dev: 1, Ino: 7, Size: 1024, MTime: s.mtime, CTime: s.mtime}, nil
	}
	return s
}

func (s *supervisorBDStub) set(f func(*supervisorBDStub)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

// bdChangeBackoffHarness is a registered city whose every init attempt fails
// at the first step after the backoff gate (the worker-site refusal), so a
// start attempt either stays parked (prints nothing) or retries (prints the
// refusal).
type bdChangeBackoffHarness struct {
	t       *testing.T
	cityDir string
	reg     *supervisor.Registry
	cr      *cityRegistry
}

func newBDChangeBackoffHarness(t *testing.T) *bdChangeBackoffHarness {
	t.Helper()
	resetControlPlaneForTest(t)
	t.Setenv("GC_HOME", t.TempDir())
	cityDir := newWorkerSiteCity(t)
	writeControlPlaneFixture(t, cityDir, testDescriptor(cityDir, nil))
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityDir, "box-city"); err != nil {
		t.Fatal(err)
	}
	return &bdChangeBackoffHarness{t: t, cityDir: cityDir, reg: reg, cr: newCityRegistry()}
}

// attempt runs one supervisor start attempt and reports whether it retried
// the city's init (true) or stayed parked in the backoff (false).
func (h *bdChangeBackoffHarness) attempt() (retried bool, stderr string) {
	h.t.Helper()
	var out, errOut bytes.Buffer
	startOneCity(supervisor.CityEntry{Path: h.cityDir, Name: "box-city"}, h.reg, h.cr, supervisor.PublicationConfig{}, &out, &errOut)
	return strings.Contains(errOut.String(), errWorkerSiteRefusesController.Error()), errOut.String()
}

func (h *bdChangeBackoffHarness) record() *initFailRecord {
	h.t.Helper()
	var rec *initFailRecord
	h.cr.ReadCallback(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if r := initFailures[h.cityDir]; r != nil {
			cp := *r
			rec = &cp
		}
	})
	if rec == nil {
		h.t.Fatal("no init failure recorded for the city")
	}
	return rec
}

// park turns the city's recorded failure into msg with the backoff it earns.
func (h *bdChangeBackoffHarness) park(msg string) {
	h.t.Helper()
	h.cr.BatchUpdate(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		rec := initFailures[h.cityDir]
		if rec == nil {
			h.t.Fatal("no init failure recorded for the city")
		}
		rec.lastError = msg
		rec.backoff = time.Now().Add(initFailureBackoffDelay(rec.count, msg))
	})
}

// firstFailure runs the city's first start attempt, which must fail and
// record a backoff.
func (h *bdChangeBackoffHarness) firstFailure() {
	h.t.Helper()
	if retried, stderr := h.attempt(); !retried {
		h.t.Fatalf("first attempt did not run the city's init; stderr = %q", stderr)
	}
	if rec := h.record(); rec.count != 1 {
		h.t.Fatalf("first failure count = %d, want 1", rec.count)
	}
}

func (h *bdChangeBackoffHarness) wantParked(why string) {
	h.t.Helper()
	before := h.record()
	if retried, stderr := h.attempt(); retried || stderr != "" {
		h.t.Fatalf("%s: the city was retried inside its backoff; stderr = %q", why, stderr)
	}
	if after := h.record(); after.count != before.count || !after.backoff.Equal(before.backoff) {
		h.t.Fatalf("%s: the parked record changed: before %+v, after %+v", why, before, after)
	}
}

func (h *bdChangeBackoffHarness) wantRetriedForBD(why string) {
	h.t.Helper()
	retried, stderr := h.attempt()
	if !retried {
		h.t.Fatalf("%s: the city stayed parked; stderr = %q", why, stderr)
	}
	if !strings.Contains(stderr, "bd binary changed since the last init failure") {
		h.t.Fatalf("%s: stderr = %q, want the bd-change retry line", why, stderr)
	}
	if rec := h.record(); rec.count != 1 {
		h.t.Fatalf("%s: failure count after the reset = %d, want 1 (a fresh backoff)", why, rec.count)
	}
}

const structuralBDTestFailure = "beads store: schema version mismatch: database is at v74, binary knows up to v66"

// TestStartOneCityChangedBDClearsStructuralInitBackoff: a city parked for the
// structural hour stays parked while bd is unchanged, and is retried at once
// when the operator replaces bd.
func TestStartOneCityChangedBDClearsStructuralInitBackoff(t *testing.T) {
	stub := installSupervisorBDStub(t)
	h := newBDChangeBackoffHarness(t)
	h.firstFailure()
	h.park(structuralBDTestFailure)
	if !isStructuralInitFailureMessage(h.record().lastError) {
		t.Fatal("the parked failure is not structural")
	}

	h.wantParked("same bd")
	h.wantParked("same bd, again")

	stub.set(func(s *supervisorBDStub) { s.mtime = 2 }) // brew upgrade beads
	h.wantRetriedForBD("upgraded bd")
}

// TestStartOneCityChangedBDClearsTransientInitBackoff: an ordinary backoff is
// cleared by a bd change too.
func TestStartOneCityChangedBDClearsTransientInitBackoff(t *testing.T) {
	stub := installSupervisorBDStub(t)
	h := newBDChangeBackoffHarness(t)
	h.firstFailure()
	h.park("bd init: exit status 1")
	if isStructuralInitFailureMessage(h.record().lastError) {
		t.Fatal("the parked failure is structural, want transient")
	}

	h.wantParked("same bd")

	stub.set(func(s *supervisorBDStub) { s.mtime = 3 })
	h.wantRetriedForBD("replaced bd")
}

// TestStartOneCityBDFingerprintReadErrorIsDeterministic: an unreadable bd, or
// a missing one, equal to what the failure recorded is no change (no reset
// storm while it stays so), and leaving that state is a change.
func TestStartOneCityBDFingerprintReadErrorIsDeterministic(t *testing.T) {
	t.Run("unreadable stays parked, readable retries", func(t *testing.T) {
		stub := installSupervisorBDStub(t)
		stub.set(func(s *supervisorBDStub) { s.readErr = errors.New("reading bd binary: permission denied (1)") })
		h := newBDChangeBackoffHarness(t)
		h.firstFailure()
		h.park(structuralBDTestFailure)

		h.wantParked("unreadable bd")
		// Another read error on the same binary is the same state: the
		// error text is not part of the fingerprint.
		stub.set(func(s *supervisorBDStub) { s.readErr = errors.New("reading bd binary: permission denied (2)") })
		h.wantParked("unreadable bd, another error text")

		stub.set(func(s *supervisorBDStub) { s.readErr = nil })
		h.wantRetriedForBD("bd readable again")
	})
	t.Run("missing stays parked, appearing retries", func(t *testing.T) {
		stub := installSupervisorBDStub(t)
		stub.set(func(s *supervisorBDStub) { s.missing = true })
		h := newBDChangeBackoffHarness(t)
		h.firstFailure()
		h.park(structuralBDTestFailure)

		h.wantParked("bd missing")
		h.wantParked("bd still missing")

		stub.set(func(s *supervisorBDStub) { s.missing = false })
		h.wantRetriedForBD("bd installed")
	})
	t.Run("disappearing retries", func(t *testing.T) {
		stub := installSupervisorBDStub(t)
		h := newBDChangeBackoffHarness(t)
		h.firstFailure()
		h.park(structuralBDTestFailure)

		h.wantParked("bd present")

		stub.set(func(s *supervisorBDStub) { s.missing = true })
		h.wantRetriedForBD("bd removed")
	})
	t.Run("readable to unreadable retries", func(t *testing.T) {
		stub := installSupervisorBDStub(t)
		h := newBDChangeBackoffHarness(t)
		h.firstFailure()
		h.park(structuralBDTestFailure)

		stub.set(func(s *supervisorBDStub) { s.readErr = errors.New("reading bd binary: permission denied") })
		h.wantRetriedForBD("bd became unreadable")
		// The retry recorded the unreadable state; it does not reset again.
		h.park(structuralBDTestFailure)
		h.wantParked("bd still unreadable")
	})
}

// TestInitFailureBDChangedIgnoresAnUnrecordedFingerprint: a record made before
// any bd was looked at (the absent-directory branch) is never a bd change.
func TestInitFailureBDChangedIgnoresAnUnrecordedFingerprint(t *testing.T) {
	installSupervisorBDStub(t)
	if initFailureBDChanged(t.TempDir(), supervisorBDState{}) {
		t.Fatal("an unrecorded bd state counted as a change")
	}
}
