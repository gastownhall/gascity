package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// A supervisor that boots a city (after a reboot, say) with a bd outside the
// supported range refuses the city with the shared out-of-range message
// (bdOutOfRangeError) instead of failing later in an obscure way. Exactly
// GC_BD_VERSION_GUARD=warn downgrades the refusal to a warning, as it does for
// gc start. PHASE3 P3-08 (FP-04b).

// newSupervisorBDRangeCity writes a city whose stores run bd (GC_BEADS=bd)
// and returns its path. body is appended to city.toml.
func newSupervisorBDRangeCity(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BD_BIN", "")
	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"c\"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return city
}

func TestSupervisorBDRangeCheck(t *testing.T) {
	tests := []struct {
		name    string
		version string
		guard   string
		wantErr string
		wantLog string
	}{
		{name: "1.3 below floor", version: "bd version 1.3.4 (Homebrew)", wantErr: "bd (found v1.3.4; this gc supports bd >= 1.4.0 and < 1.6.0); install a bd 1.4.x or 1.5.x release; "},
		{name: "1.4 in range", version: "bd version 1.4.0"},
		{name: "1.4 prerelease in range", version: "bd version 1.4.0-rc.4"},
		{name: "1.5 in range", version: "bd version 1.5.0"},
		{name: "1.5 prerelease in range", version: "bd version 1.5.0-rc.1"},
		{name: "below floor", version: "bd version 1.2.2", wantErr: "bd (found v1.2.2; this gc supports bd >= 1.4.0 and < 1.6.0); install a bd "},
		{name: "at ceiling", version: "bd version 1.6.0", wantErr: "bd (found v1.6.0; this gc supports bd >= 1.4.0 and < 1.6.0); install a bd "},
		{name: "ceiling prerelease", version: "bd version 1.6.0-rc.1", wantErr: "bd (found v1.6.0-rc.1; this gc supports bd >= 1.4.0 and < 1.6.0)"},
		{
			name:    "unparsed dev build",
			version: "bd version dev",
			wantLog: `gc supervisor: city 'c': warning: bd version "bd version dev" is not a release version; skipping the bd version range check (this gc supports bd >= 1.4.0 and < 1.6.0)`,
		},
		{
			name:    "warn override",
			version: "bd version 1.6.0",
			guard:   "warn",
			wantLog: "gc supervisor: city 'c': warning: bd v1.6.0 is not supported (this gc supports bd >= 1.4.0 and < 1.6.0); continuing because GC_BD_VERSION_GUARD=warn",
		},
		{
			name:    "warn override below floor",
			version: "bd version 1.2.2",
			guard:   "warn",
			wantLog: "gc supervisor: city 'c': warning: bd v1.2.2 is not supported (this gc supports bd >= 1.4.0 and < 1.6.0); continuing because GC_BD_VERSION_GUARD=warn",
		},
		{
			name:    "WARN is not warn",
			version: "bd version 1.6.0",
			guard:   "WARN",
			wantErr: "bd (found v1.6.0; this gc supports bd >= 1.4.0 and < 1.6.0)",
			wantLog: `gc supervisor: city 'c': warning: GC_BD_VERSION_GUARD="WARN" is not recognized and is ignored; only GC_BD_VERSION_GUARD=warn relaxes the bd version guard`,
		},
		{
			name:    "trailing space is not warn",
			version: "bd version 1.6.0",
			guard:   "warn ",
			wantErr: "bd (found v1.6.0; this gc supports bd >= 1.4.0 and < 1.6.0)",
			wantLog: `gc supervisor: city 'c': warning: GC_BD_VERSION_GUARD="warn " is not recognized and is ignored; only GC_BD_VERSION_GUARD=warn relaxes the bd version guard`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			s.set("bd", tt.version, nil)
			if tt.guard != "" {
				t.Setenv(bdVersionGuardEnv, tt.guard)
			}
			city := newSupervisorBDRangeCity(t, "")
			var stderr bytes.Buffer
			err := supervisorCheckBDRange(city, "c", &stderr)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("supervisorCheckBDRange = %v, want the city to start", err)
				}
			} else {
				if err == nil {
					t.Fatalf("supervisorCheckBDRange = nil, want a refusal containing %q", tt.wantErr)
				}
				msg := err.Error()
				if !strings.Contains(msg, tt.wantErr) {
					t.Fatalf("refusal %q lacks %q", msg, tt.wantErr)
				}
				if !isBDOutOfRangeMessage("init: " + msg) {
					t.Fatalf("refusal %q is not recognized as an out-of-range bd", msg)
				}
				if !isStructuralInitFailureMessage("init: " + msg) {
					t.Fatalf("an out-of-range bd must be a structural init failure: %q", msg)
				}
				if got := initFailureBackoffDelay(1, "init: "+msg); got != structuralInitFailureBackoff {
					t.Fatalf("out-of-range backoff = %s, want the structural %s", got, structuralInitFailureBackoff)
				}
			}
			if got := strings.TrimSpace(stderr.String()); got != tt.wantLog {
				t.Fatalf("stderr = %q, want %q", got, tt.wantLog)
			}
		})
	}
}

// The override warning is given once per bd binary, not on every city start
// a long-lived supervisor makes.
func TestSupervisorBDRangeCheckWarnsOnce(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.6.0", nil)
	t.Setenv(bdVersionGuardEnv, "warn")
	city := newSupervisorBDRangeCity(t, "")
	var stderr bytes.Buffer
	for i := 0; i < 3; i++ {
		if err := supervisorCheckBDRange(city, "c", &stderr); err != nil {
			t.Fatalf("start %d refused under %s=warn: %v", i, bdVersionGuardEnv, err)
		}
	}
	if n := strings.Count(stderr.String(), "continuing because GC_BD_VERSION_GUARD=warn"); n != 1 {
		t.Fatalf("override warned %d times, want once:\n%s", n, stderr.String())
	}
	if runs := s.runsOf("bd"); len(runs) != 1 {
		t.Fatalf("bd version ran %d times for an unchanged binary, want once (cached): %q", len(runs), runs)
	}
}

func TestSupervisorBDRangeCheckSkipsCitiesWithoutBD(t *testing.T) {
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.6.0", nil)
	city := newSupervisorBDRangeCity(t, "")
	t.Setenv("GC_BEADS", "file")
	if err := supervisorCheckBDRange(city, "c", &bytes.Buffer{}); err != nil {
		t.Fatalf("a city that does not use bd was refused for bd's version: %v", err)
	}
	if runs := s.runsOf("bd"); len(runs) != 0 {
		t.Fatalf("a city that does not use bd ran `bd version` %d times", len(runs))
	}

	// bd missing entirely is left to the beads lifecycle, as before.
	t.Setenv("GC_BEADS", "bd")
	s.mu.Lock()
	s.missing["bd"] = true
	s.mu.Unlock()
	var stderr bytes.Buffer
	if err := supervisorCheckBDRange(city, "c", &stderr); err != nil {
		t.Fatalf("a missing bd is not a range refusal: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("a missing bd logged %q, want nothing from the range check", stderr.String())
	}
}

// The supervisor judges the bd a city runs: a city that pins a supported bd
// starts whatever bd is on PATH, and a city that pins an unsupported bd is
// refused despite a supported bd on PATH, with a fix that names the pin.
func TestSupervisorBDRangeCheckJudgesThePinnedBD(t *testing.T) {
	pin := filepath.Join(t.TempDir(), "bd")
	writeExecutable(t, pin, "#!/bin/sh\nexit 0\n")
	pinBody := fmt.Sprintf("[workspace.env]\nBD_BIN = %q\n", pin)

	t.Run("supported pin, unsupported bd on PATH", func(t *testing.T) {
		s := stubBDVersionPolicy(t)
		s.set("bd", "bd version 1.6.0", nil)
		s.set(pin, "bd version 1.4.0", nil)
		if err := supervisorCheckBDRange(newSupervisorBDRangeCity(t, pinBody), "c", &bytes.Buffer{}); err != nil {
			t.Fatalf("a city pinning bd 1.4.0 was refused for the bd on PATH: %v", err)
		}
		if runs := s.runsOf("bd"); len(runs) != 0 {
			t.Fatalf("a pinned city read the bd on PATH: %q", runs)
		}
	})
	t.Run("unsupported pin, supported bd on PATH", func(t *testing.T) {
		s := stubBDVersionPolicy(t)
		s.set("bd", "bd version 1.4.0", nil)
		s.set(pin, "bd version 1.6.0", nil)
		err := supervisorCheckBDRange(newSupervisorBDRangeCity(t, pinBody), "c", &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "found v1.6.0") || !strings.Contains(err.Error(), "this city runs its pinned bd "+pin) {
			t.Fatalf("err = %v, want the pinned bd 1.6.0 refused with a fix naming %s", err, pin)
		}
		if !isStructuralInitFailureMessage("init: " + err.Error()) {
			t.Fatalf("an out-of-range pinned bd must be a structural init failure: %v", err)
		}
	})
}

// bdRangeInitFailureRecord returns a copy of path's init failure record.
func bdRangeInitFailureRecord(cr *cityRegistry, path string) *initFailRecord {
	var rec *initFailRecord
	cr.ReadCallback(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if r := initFailures[path]; r != nil {
			cp := *r
			rec = &cp
		}
	})
	return rec
}

// A supervised city on an out-of-range bd is refused before anything runs
// bd, parked as a structural failure, and the park line names the override.
func TestReconcileCitiesRefusesOutOfRangeBD(t *testing.T) {
	cityPath, reg := newLockOrderCity(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BD_BIN", "")
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.6.0", nil)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := bdRangeInitFailureRecord(cr, key)
	if rec == nil || rec.count != 1 {
		t.Fatalf("first pass: record=%+v, want one refused init (stderr: %s)", rec, stderr.String())
	}
	if !strings.Contains(rec.lastError, "bd (found v1.6.0; this gc supports bd >= 1.4.0 and < 1.6.0)") {
		t.Fatalf("the refusal must carry the shared out-of-range message, got %q", rec.lastError)
	}
	log := stderr.String()
	for _, want := range []string{
		"gc supervisor: city 'lock-city': STRUCTURAL init failure: the city's bd is outside the supported range",
		"or set GC_BD_VERSION_GUARD=warn in the supervisor's environment",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("the park must say what clears it (%q):\n%s", want, log)
		}
	}
	if wait := time.Until(rec.backoff); wait < structuralInitFailureBackoff-time.Minute {
		t.Fatalf("out-of-range backoff = %s, want the structural %s", wait, structuralInitFailureBackoff)
	}
	if strings.Contains(log, "beads lifecycle") || strings.Contains(log, "starting_bead_store") {
		t.Fatalf("an out-of-range bd reached the beads lifecycle:\n%s", log)
	}

	// Same bd, same city.toml: parked, bd is not asked again.
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if rec = bdRangeInitFailureRecord(cr, key); rec == nil || rec.count != 1 {
		t.Fatalf("an out-of-range park retried inside its backoff: %+v", rec)
	}
	if runs := s.runsOf("bd"); len(runs) != 1 {
		t.Fatalf("bd version ran %d times, want once: %q", len(runs), runs)
	}
}

// Under exactly GC_BD_VERSION_GUARD=warn the supervisor's range check lets
// the city past it; the start then fails or proceeds on its own merits, never
// on bd's version.
func TestReconcileCitiesProceedsOnOutOfRangeBDUnderWarn(t *testing.T) {
	cityPath, reg := newLockOrderCity(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BD_BIN", "")
	s := stubBDVersionPolicy(t)
	s.set("bd", "bd version 1.6.0", nil)
	t.Setenv(bdVersionGuardEnv, "warn")
	ran, _ := stubSupervisorPrepareAfterBDRange(t)
	cr := newCityRegistry()

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if !*ran {
		t.Fatalf("the city did not get past the bd range check under %s=warn (stderr: %s)", bdVersionGuardEnv, stderr.String())
	}
	rec := bdRangeInitFailureRecord(cr, canonicalTestPath(cityPath))
	if rec != nil && isBDOutOfRangeMessage(rec.lastError) {
		t.Fatalf("refused for bd's version under %s=warn: %q", bdVersionGuardEnv, rec.lastError)
	}
	if !strings.Contains(stderr.String(), "gc supervisor: city 'lock-city': warning: bd v1.6.0 is not supported") {
		t.Fatalf("the override was not warned about:\n%s", stderr.String())
	}
}

// stubSupervisorPrepareAfterBDRange replaces the supervisor's init step with
// the real bd range check followed by a stop, so a test observes whether the
// check let the city through without running the rest of init.
func stubSupervisorPrepareAfterBDRange(t *testing.T) (ran *bool, refused *error) {
	t.Helper()
	ran, refused = new(bool), new(error)
	prev := supervisorPrepareCity
	t.Cleanup(func() { supervisorPrepareCity = prev })
	supervisorPrepareCity = func(cityPath, cityName string, _ *config.City, stderr io.Writer, _ func(string)) error {
		if err := supervisorCheckBDRange(cityPath, cityName, stderr); err != nil {
			*refused = err
			return err
		}
		*ran = true
		return fmt.Errorf("stop here: the test only observes the bd range check")
	}
	return ran, refused
}
