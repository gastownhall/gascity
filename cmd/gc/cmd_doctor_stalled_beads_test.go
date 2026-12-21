package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

func stalledBeadsDoctorChecks(t *testing.T, cfg *config.City, cfgErr error) []doctor.Check {
	t.Helper()
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_DOLT", "skip")
	return buildDoctorChecks(cityDir, cfg, cfgErr, buildDoctorChecksOpts{
		SkipStorePreflight:   true,
		SkipCityDoltCheck:    true,
		SkipManagedDoltCheck: true,
	})
}

func findDoctorCheck(checks []doctor.Check, name string) doctor.Check {
	for _, c := range checks {
		if c.Name() == name {
			return c
		}
	}
	return nil
}

// The stalled-beads check is part of every doctor run over a loaded city
// config, so an operator sees stalled work without opting in.
func TestBuildDoctorChecksRegistersStalledBeadsCheck(t *testing.T) {
	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}
	checks := stalledBeadsDoctorChecks(t, cfg, nil)
	names := doctorCheckNames(checks)
	if doctorCheckIndex(names, "stalled-beads") < 0 {
		t.Fatalf("stalled-beads check missing: %v", names)
	}
}

// An invalid [stalled_beads] section must surface as an error naming the
// offending key, never as a check that silently falls back to the defaults.
func TestBuildDoctorChecksReportsInvalidStalledBeadsThresholds(t *testing.T) {
	cfg := &config.City{
		Workspace:    config.Workspace{Name: "demo"},
		StalledBeads: config.StalledBeadsConfig{Thresholds: map[string]string{"P1": "not-a-duration"}},
	}
	check := findDoctorCheck(stalledBeadsDoctorChecks(t, cfg, nil), "stalled-beads")
	if check == nil {
		t.Fatal("stalled-beads check missing for an invalid [stalled_beads] section")
	}
	result := check.Run(&doctor.CheckContext{})
	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error; result=%+v", result.Status, result)
	}
	if !strings.Contains(result.Message, "[stalled_beads]") || !strings.Contains(result.Message, "P1") {
		t.Fatalf("message = %q, want it to name [stalled_beads] and P1", result.Message)
	}
}

// Without a loaded config the thresholds are unknown and the city-config
// check already reports why, so the stalled-beads check is not registered.
func TestBuildDoctorChecksSkipsStalledBeadsCheckWithoutConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg    *config.City
		cfgErr error
	}{
		"nil config":        {},
		"config load error": {cfg: &config.City{Workspace: config.Workspace{Name: "demo"}}, cfgErr: os.ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			names := doctorCheckNames(stalledBeadsDoctorChecks(t, tc.cfg, tc.cfgErr))
			if got := doctorCheckIndex(names, "stalled-beads"); got >= 0 {
				t.Fatalf("stalled-beads registered at %d, want absent; names=%v", got, names)
			}
		})
	}
}
