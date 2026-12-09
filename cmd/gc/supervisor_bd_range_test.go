package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/supervisor"
)

// A supervisor that boots a city (after a reboot, say) with a bd outside the
// supported range refuses the city the way `gc start` does, with WI-1's
// message, instead of failing later in an obscure way. GC_BD_VERSION_GUARD=warn
// is honored as it is by `gc start`.

// stubSupervisorBDRange stubs bd on PATH for the supervisor's range check:
// version answers `bd version`, and stat always fails so the version cache
// never carries a verdict across tests.
func stubSupervisorBDRange(t *testing.T, version *string) *int {
	t.Helper()
	stubBdRangeDeps(t, "", "dolt version "+bd14DoltMinVersion)
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	oldStat := bdVersionStat
	bdVersionStat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	t.Cleanup(func() { bdVersionStat = oldStat })
	runs := 0
	old := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		if binary == "bd" {
			runs++
			return *version, nil
		}
		return old(binary)
	}
	t.Cleanup(func() { initRunVersion = old })
	return &runs
}

func TestSupervisorBDRangeCheck(t *testing.T) {
	tests := []struct {
		name    string
		version string
		warn    bool
		wantErr bool
		wantLog string
	}{
		{name: "1.3 in range", version: "bd version 1.3.4 (Homebrew)"},
		{name: "1.4 in range", version: "bd version 1.4.0-rc.4"},
		{name: "below floor", version: "bd version 1.2.2", wantErr: true},
		{name: "at ceiling", version: "bd version 1.5.0", wantErr: true},
		{name: "ceiling prerelease", version: "bd version 1.5.0-rc.1", wantErr: true},
		{name: "unparsed dev build", version: "bd version dev"},
		{name: "warn override", version: "bd version 1.5.0", warn: true, wantLog: "gc supervisor: city 'c': warning: bd v1.5.0 is not supported: this gc supports bd >= 1.3.0 and < 1.5.0; continuing because GC_BD_VERSION_GUARD=warn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version := tt.version
			stubSupervisorBDRange(t, &version)
			if tt.warn {
				t.Setenv(bdVersionGuardEnv, "warn")
			}
			var stderr bytes.Buffer
			err := supervisorCheckBDRange(t.TempDir(), "c", &stderr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				msg := err.Error()
				for _, want := range []string{"is not supported: this gc supports bd >= 1.3.0 and < 1.5.0", bdOutOfRangeInstallHint} {
					if !strings.Contains(msg, want) {
						t.Fatalf("refusal %q lacks %q", msg, want)
					}
				}
				if got := classifyInitFailureMessage("init: " + msg); got != initFailureStructural {
					t.Fatalf("an out-of-range bd classifies as %v, want structural", got)
				}
			}
			if got := strings.TrimSpace(stderr.String()); got != tt.wantLog {
				t.Fatalf("stderr = %q, want %q", got, tt.wantLog)
			}
		})
	}
}

func TestSupervisorBDRangeCheckSkipsCitiesWithoutBD(t *testing.T) {
	version := "bd version 1.5.0"
	runs := stubSupervisorBDRange(t, &version)
	t.Setenv("GC_BEADS", "file")
	if err := supervisorCheckBDRange(t.TempDir(), "c", &bytes.Buffer{}); err != nil {
		t.Fatalf("a city that does not use bd was refused for bd's version: %v", err)
	}
	if *runs != 0 {
		t.Fatalf("a city that does not use bd ran `bd version` %d times", *runs)
	}

	// bd missing entirely is left to the beads lifecycle, as before.
	t.Setenv("GC_BEADS", "bd")
	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "", errors.New("not found") }
	t.Cleanup(func() { initLookPath = oldLookPath })
	if err := supervisorCheckBDRange(t.TempDir(), "c", &bytes.Buffer{}); err != nil {
		t.Fatalf("a missing bd is not a range refusal: %v", err)
	}
}

func TestReconcileCitiesRefusesOutOfRangeBDAndRetriesOnBDSwap(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	version := "bd version 1.5.0"
	stubSupervisorBDRange(t, &version)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, &fp)
	calls := stubSupervisorPrepare(t, func(int) error { return nil })

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := initFailureRecordFor(cr, key)
	if rec == nil || *calls != 1 {
		t.Fatalf("first pass: record=%+v calls=%d, want one refused init (stderr: %s)", rec, *calls, stderr.String())
	}
	if !strings.Contains(rec.lastError, "bd v1.5.0 is not supported: this gc supports bd >= 1.3.0 and < 1.5.0") {
		t.Fatalf("the refusal must carry WI-1's message, got %q", rec.lastError)
	}
	log := stderr.String()
	for _, want := range []string{
		"the city's bd (/usr/bin/bd) is outside the supported range",
		"retries as soon as the bd binary changes",
		"or set GC_BD_VERSION_GUARD=warn in the supervisor's environment",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("the park must say what clears it (%q), not park silently:\n%s", want, log)
		}
	}
	if wait := time.Until(rec.backoff); wait < structuralInitFailureBackoff-time.Minute {
		t.Fatalf("out-of-range backoff = %s, want the structural hour (only a bd change clears it)", wait)
	}
	if strings.Contains(log, "beads lifecycle") || strings.Contains(log, "starting_bead_store") {
		t.Fatalf("an out-of-range bd reached the beads lifecycle:\n%s", log)
	}

	// Same bd: parked, bd is not even asked again.
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("an out-of-range park retried with the same bd (calls=%d)", *calls)
	}

	// The operator installs another bd (still out of range here, so the test
	// never reaches a real bd lifecycle): the park clears at once and the new
	// version is what is reported.
	version = "bd version 1.2.2"
	fp = bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 2, ModTime: time.Unix(1700000600, 0)}
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("a bd swap did not clear the out-of-range park (calls=%d; stderr: %s)", *calls, stderr.String())
	}
	if rec = initFailureRecordFor(cr, key); rec == nil || !strings.Contains(rec.lastError, "bd v1.2.2 is not supported") {
		t.Fatalf("after the swap the refusal must name the new bd: %+v", rec)
	}
}

// The supervisor judges the bd a city runs: a city that pins a supported bd
// starts whatever bd is on PATH, and a city that pins an unsupported bd is
// refused despite a supported bd on PATH, with a fix that names the pin.
func TestSupervisorBDRangeCheckJudgesThePinnedBD(t *testing.T) {
	t.Run("supported pin, unsupported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.5.0", "bd version 1.4.0")
		if err := supervisorCheckBDRange(p.pinnedCity(t), "c", &bytes.Buffer{}); err != nil {
			t.Fatalf("a city pinning bd 1.4.0 was refused for the bd on PATH: %v", err)
		}
	})
	t.Run("unsupported pin, supported bd on PATH", func(t *testing.T) {
		p := stubBDPair(t, "bd version 1.3.4", "bd version 1.5.0")
		err := supervisorCheckBDRange(p.pinnedCity(t), "c", &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "bd v1.5.0 is not supported") || !strings.Contains(err.Error(), p.pinBD) {
			t.Fatalf("err = %v, want the pinned bd 1.5.0 refused with a fix naming %s", err, p.pinBD)
		}
		if got := classifyInitFailureMessage("init: " + err.Error()); got != initFailureStructural {
			t.Fatalf("an out-of-range pinned bd classifies as %v, want structural", got)
		}
	})
}

// A supervised city that pins an out-of-range bd is refused by its pin, and
// only a change to the pinned binary clears the park: a new bd on PATH is not
// the bd it runs.
func TestReconcileCitiesRefusesAPinnedOutOfRangeBDUntilItsPinChanges(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	p := stubBDPair(t, "bd version 1.3.4", "bd version 1.5.0")
	p.pinIn(t, cityPath)
	calls := stubSupervisorPrepare(t, func(int) error { return nil })

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := initFailureRecordFor(cr, key)
	if rec == nil || *calls != 1 {
		t.Fatalf("first pass: record=%+v calls=%d, want one refused init (stderr: %s)", rec, *calls, stderr.String())
	}
	if !strings.Contains(rec.lastError, "bd v1.5.0 is not supported") || !strings.Contains(rec.lastError, p.pinBD) {
		t.Fatalf("the refusal must judge the pinned bd 1.5.0 and name the pin, got %q", rec.lastError)
	}

	writeExecutable(t, p.pathBD, "#!/bin/sh\n# a newer bd on PATH\nexit 1\n")
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("a bd swap on PATH cleared the park of a city that pins another bd (calls=%d)", *calls)
	}

	// Replacing the pinned binary clears the park at once (still out of range
	// here, so the test never reaches a real bd lifecycle).
	p.pinLine = "bd version 1.2.2"
	writeExecutable(t, p.pinBD, "#!/bin/sh\n# the replaced pin\nexit 1\n")
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("replacing the pinned bd did not clear the park (calls=%d; stderr: %s)", *calls, stderr.String())
	}
	if rec = initFailureRecordFor(cr, key); rec == nil || !strings.Contains(rec.lastError, "bd v1.2.2 is not supported") {
		t.Fatalf("after the replacement the refusal must name the new pinned bd: %+v", rec)
	}
}
