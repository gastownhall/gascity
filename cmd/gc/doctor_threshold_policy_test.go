package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

func TestDoctorThresholdWarningsAreNonFatalInStrictMode(t *testing.T) {
	cfg := &config.City{Doctor: config.DoctorConfig{WorktreeRigWarnSize: "not-a-size"}}
	var warnings []string
	for _, warning := range config.ValidateSemantics(cfg, "city.toml") {
		if strings.Contains(warning, "doctor.worktree_rig_warn_size") {
			warnings = append(warnings, warning)
		}
	}
	if len(warnings) != 1 {
		t.Fatalf("expected one real doctor warning to exercise strict startup/reload classification, got %v", warnings)
	}
	fatal, nonFatal := splitStrictConfigWarnings(warnings)
	if len(fatal) != 0 || len(nonFatal) != 1 {
		t.Errorf("doctor setting became fatal in strict mode: fatal=%v nonFatal=%v", fatal, nonFatal)
	}
	if !shouldEmitLoadCityConfigWarning(warnings[0]) {
		t.Errorf("doctor warning would be hidden from the operator: %q", warnings[0])
	}
}

func TestDoctorThresholdCLIUnmatchedDirectoryUsesCityLimits(t *testing.T) {
	city := newDoctorSelectorCity(t)
	path := filepath.Join(city, "city.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("\n[doctor]\nworktree_rig_warn_size='8KB'\nworktree_rig_error_size='256KB'\n")...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(city, ".gc", "worktrees", "unmatched", "one")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact"), bytes.Repeat([]byte("x"), 16*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	code, payload, stderr := runDoctorJSON(t, city, "--check", "worktree-disk-size")
	if code != 0 || payload.BlockingFailed != 0 || len(payload.Results) != 1 || payload.Results[0].Status != "warning" {
		t.Errorf("unmatched directory did not use city warn: code=%d report=%+v stderr=%s", code, payload, stderr)
	}
}

func TestDoctorThresholdCLIShowsWarningWithoutFailing(t *testing.T) {
	city := newDoctorSelectorCity(t)
	path := filepath.Join(city, "city.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("\n[doctor]\nworktree_rig_warn_size='not-a-size'\n")...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--city", city, "doctor", "--json", "--check", "config-semantics"}, &stdout, &stderr)
	var report doctorJSONReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("doctor output is not JSON: %v; stdout=%s stderr=%s", err, &stdout, &stderr)
	}
	if code != 0 || report.BlockingFailed != 0 {
		t.Errorf("warning-only doctor code=%d blocking=%d stderr=%s", code, report.BlockingFailed, &stderr)
	}
	if len(report.Results) != 1 || report.Results[0].Status != "warning" {
		t.Fatalf("config-semantics must visibly warn: %+v", report)
	}
	details := strings.Join(report.Results[0].Details, "\n")
	for _, part := range []string{"city.toml", "doctor.worktree_rig_warn_size", "not-a-size"} {
		if !strings.Contains(details, part) {
			t.Errorf("semantic details %q omit %q", details, part)
		}
	}
}

func TestDoctorThresholdCLIBothWorktreeConsumers(t *testing.T) {
	city := newDoctorSelectorCity(t)
	large, small := filepath.Join(city, "large"), filepath.Join(city, "small")
	path := filepath.Join(city, "city.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte(`
[doctor]
worktree_rig_warn_size = "8KB"
worktree_rig_error_size = "256KB"
[[rigs]]
name = "large"
[rigs.doctor]
worktree_rig_warn_size = "1MB"
worktree_rig_error_size = "2MB"
[[rigs]]
name = "small"
`)...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := config.PersistRigSiteBindings(fsys.OSFS{}, city, []config.Rig{{Name: "large", Path: large}, {Name: "small", Path: small}}); err != nil {
		t.Fatal(err)
	}
	for _, population := range []struct {
		path string
		size int
	}{
		{filepath.Join(city, ".gc", "worktrees", "large", "one"), 64 * 1024},
		{filepath.Join(city, ".gc", "worktrees", "small", "one"), 16 * 1024},
		{filepath.Join(large, "worktrees", "one"), 64 * 1024},
		{filepath.Join(small, "worktrees", "one"), 16 * 1024},
	} {
		if err := os.MkdirAll(population.path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(population.path, "artifact"), bytes.Repeat([]byte("x"), population.size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--city", city, "doctor", "--json", "--check", "worktree-disk-size,rig:large:worktrees,rig:small:worktrees"}, &stdout, &stderr)
	var report doctorJSONReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("doctor output: %v; stdout=%s stderr=%s", err, &stdout, &stderr)
	}
	if code != 0 || report.BlockingFailed != 0 || len(report.Results) != 3 {
		t.Fatalf("doctor code=%d report=%+v stderr=%s stdout=%s", code, report, &stderr, &stdout)
	}
	for _, result := range report.Results {
		switch result.Name {
		case "worktree-disk-size":
			if result.Status != "warning" || !strings.Contains(result.Message, "small") || strings.Contains(result.Message, "largest: \"large\"") {
				t.Errorf("summary names compliant large rig instead of violating small rig: %+v", result)
			}
			if !strings.Contains(result.FixHint, "[rigs.doctor]") || strings.Contains(result.FixHint, "10 GB") {
				t.Errorf("hint must describe effective limits and rig overrides: %q", result.FixHint)
			}
			details := strings.Join(result.Details, "\n")
			for _, part := range []string{"large", "small", "1.0 MB", "8.0 KB"} {
				if !strings.Contains(details, part) {
					t.Errorf("details %q omit per-rig effective limit %q", details, part)
				}
			}
			if !strings.Contains(details, "rigs.large.doctor") && !strings.Contains(details, "[rigs.doctor]") && !strings.Contains(strings.ToLower(details), "rig override") {
				t.Errorf("details must identify the rig override source: %q", details)
			}
		case "rig:large:worktrees":
			if result.Status != "ok" || !strings.Contains(result.Message, "under") || !strings.Contains(result.Message, "1") {
				t.Errorf("large rig override not used for under-warn text: %+v", result)
			}
		case "rig:small:worktrees":
			if result.Status != "warning" || !strings.Contains(result.Message, "8") {
				t.Errorf("small rig must inherit city warning: %+v", result)
			}
		default:
			t.Errorf("unexpected selected result: %+v", result)
		}
	}
}
