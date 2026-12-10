package doctor

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// TestRigStoreBindingCheckSkipsProxiedLocalRig: a bd-owned local proxied
// rig resolves to no SQL port, so the check must not try to dial it (it
// used to fail with `invalid dolt port ""` on every proxied city).
func TestRigStoreBindingCheckSkipsProxiedLocalRig(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "demo")
	buildProxiedLocalRig(t, cityDir, rigDir)

	r := NewRigStoreBindingCheck(cityDir, config.Rig{Name: "demo", Path: rigDir}, false).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
	}
	if r.Message != "not required (bd backend=dolt proxied-server)" {
		t.Errorf("message = %q, want the proxied-server skip", r.Message)
	}
}

func TestRigStoreCollapsed(t *testing.T) {
	tests := []struct {
		name     string
		live     int
		baseline int
		want     bool
	}{
		{name: "no baseline", live: 0, baseline: 0, want: false},
		{name: "empty store under small baseline", live: 0, baseline: 3, want: true},
		{name: "empty store under large baseline", live: 0, baseline: 3509, want: true},
		{name: "small baseline losing one is noise", live: 3, baseline: 4, want: false},
		{name: "just below floor ignores percentage", live: 1, baseline: rigStoreBindingMinBaselineIssues - 1, want: false},
		{name: "at floor below retention", live: 79, baseline: rigStoreBindingMinBaselineIssues, want: true},
		{name: "at floor at retention", live: 80, baseline: rigStoreBindingMinBaselineIssues, want: false},
		{name: "large baseline collapsed", live: 4, baseline: 3330, want: true},
		{name: "large baseline retained", live: 3000, baseline: 3330, want: false},
		{name: "growth past baseline", live: 4000, baseline: 3330, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rigStoreCollapsed(tt.live, tt.baseline); got != tt.want {
				t.Fatalf("rigStoreCollapsed(%d, %d) = %v, want %v", tt.live, tt.baseline, got, tt.want)
			}
		})
	}
}

// TestRigStoreBindingCheckManagedRuntimeUnavailableIsOK: an inherited rig
// under a managed city whose Dolt runtime is stopped must not go red; the
// city-level dolt checks own that failure.
func TestRigStoreBindingCheckManagedRuntimeUnavailableIsOK(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "demo")
	fs := fsys.OSFS{}
	writeDoctorCanonicalConfig(t, fs, cityDir, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginManagedCity,
		EndpointStatus: contract.EndpointStatusVerified,
	})
	writeDoctorCanonicalMetadata(t, fs, cityDir, "hq")
	writeDoctorCanonicalConfig(t, fs, rigDir, contract.ConfigState{
		IssuePrefix:    "de",
		EndpointOrigin: contract.EndpointOriginInheritedCity,
		EndpointStatus: contract.EndpointStatusVerified,
	})
	writeDoctorCanonicalMetadata(t, fs, rigDir, "de")

	r := NewRigStoreBindingCheck(cityDir, config.Rig{Name: "demo", Path: rigDir}, false).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
	}
	if r.Message != "not checked (city dolt runtime not running)" {
		t.Errorf("message = %q, want the stopped-runtime skip", r.Message)
	}
}

// TestRigStoreBindingCheckInheritedDriftIsError mirrors RigDoltServerCheck:
// an inherited rig whose mirrored endpoint drifted from the city's fails.
func TestRigStoreBindingCheckInheritedDriftIsError(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "demo")
	fs := fsys.OSFS{}
	writeDoctorCanonicalConfig(t, fs, cityDir, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
	})
	writeDoctorCanonicalMetadata(t, fs, cityDir, "hq")
	writeDoctorCanonicalConfig(t, fs, rigDir, contract.ConfigState{
		IssuePrefix:    "de",
		EndpointOrigin: contract.EndpointOriginInheritedCity,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "stale.example.com",
		DoltPort:       "5507",
	})
	writeDoctorCanonicalMetadata(t, fs, rigDir, "de")

	r := NewRigStoreBindingCheck(cityDir, config.Rig{Name: "demo", Path: rigDir}, false).Run(&CheckContext{})
	if r.Status != StatusError {
		t.Fatalf("status = %d, want Error; msg = %s", r.Status, r.Message)
	}
	if !strings.Contains(r.Message, "inherited city endpoint drift") {
		t.Errorf("message = %q, want inherited drift message", r.Message)
	}
}

func writeRigStoreTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadRigExportStatsSkipsNonIssueRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "issues.jsonl")
	writeRigStoreTestFile(t, path, `{"_type":"issue","id":"a","created_at":"2026-08-01T00:00:00Z"}

{"id":"b","created_at":"2026-08-02T00:00:00Z"}
{"_type":"memory","id":"m","created_at":"2026-09-01T00:00:00Z"}
   
{"_type":"issue","id":"c","created_at":"2026-08-03T00:00:00.5Z"}
`)
	stats, err := readRigExportStats(path)
	if err != nil {
		t.Fatal(err)
	}
	if stats.lines != 3 {
		t.Errorf("lines = %d, want 3 (memory and blank lines skipped)", stats.lines)
	}
	want := time.Date(2026, 8, 3, 0, 0, 0, 500_000_000, time.UTC)
	if !stats.newest.Equal(want) {
		t.Errorf("newest = %v, want %v (memory record's later timestamp ignored)", stats.newest, want)
	}
}

func TestRigStoreBindingResolveExportBaseline(t *testing.T) {
	legacyBody := `{"id":"x","created_at":"2026-08-01T00:00:00Z"}` + "\n"

	t.Run("prefers archive file keyed by database name", func(t *testing.T) {
		cityDir := t.TempDir()
		archive := t.TempDir()
		archived := filepath.Join(archive, "demo_db", "issues.jsonl")
		writeRigStoreTestFile(t, archived, legacyBody)
		writeRigStoreTestFile(t, filepath.Join(cityDir, ".beads-jsonl-export", "demo", "demo-2026-08-10.jsonl"), legacyBody)

		c := NewRigStoreBindingCheck(cityDir, config.Rig{Name: "demo"}, false).WithArchiveRepo(archive)
		got, err := c.resolveExportBaseline("demo_db")
		if err != nil {
			t.Fatal(err)
		}
		if got != archived {
			t.Errorf("baseline = %q, want archive file %q", got, archived)
		}
	})

	t.Run("falls back to legacy directory when archive file is missing", func(t *testing.T) {
		cityDir := t.TempDir()
		archive := t.TempDir()
		legacy := filepath.Join(cityDir, ".beads-jsonl-export", "demo", "demo-2026-08-10.jsonl")
		writeRigStoreTestFile(t, legacy, legacyBody)

		c := NewRigStoreBindingCheck(cityDir, config.Rig{Name: "demo"}, false).WithArchiveRepo(archive)
		got, err := c.resolveExportBaseline("demo")
		if err != nil {
			t.Fatal(err)
		}
		if got != legacy {
			t.Errorf("baseline = %q, want legacy file %q", got, legacy)
		}
	})

	t.Run("no archive repo and no legacy export", func(t *testing.T) {
		c := NewRigStoreBindingCheck(t.TempDir(), config.Rig{Name: "demo"}, false)
		got, err := c.resolveExportBaseline("demo")
		if err != nil {
			t.Fatal(err)
		}
		if got != "" {
			t.Errorf("baseline = %q, want none", got)
		}
	})
}

func TestRigStoreBindingLegacyRowsFormatSkipsComparison(t *testing.T) {
	archive := t.TempDir()
	writeRigStoreTestFile(t, filepath.Join(archive, "demo", "issues.jsonl"), "\n"+`{"rows":[{"id":"a"},{"id":"b"}]}`+"\n")

	c := NewRigStoreBindingCheck(t.TempDir(), config.Rig{Name: "demo"}, false).WithArchiveRepo(archive)
	r := c.compareToBaseline(&CheckResult{Name: c.Name()}, "demo", "127.0.0.1:3307", 0, sql.NullTime{})
	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
	}
	for _, d := range r.Details {
		if strings.Contains(d, "issues)") {
			t.Errorf("detail %q reports a count for a legacy rows export", d)
		}
	}
	if len(r.Details) == 0 || !strings.Contains(r.Details[0], "legacy") {
		t.Errorf("details = %v, want a legacy-format note", r.Details)
	}
}

func TestRigStoreFrozen(t *testing.T) {
	export := time.Date(2026, 8, 3, 12, 0, 0, 400_000_000, time.UTC)
	tests := []struct {
		name string
		live sql.NullTime
		want bool
	}{
		{name: "equal at second precision is healthy", live: sql.NullTime{Valid: true, Time: export.Truncate(time.Second)}, want: false},
		{name: "newer is healthy", live: sql.NullTime{Valid: true, Time: export.Add(time.Hour)}, want: false},
		{name: "older is frozen", live: sql.NullTime{Valid: true, Time: export.Add(-time.Second)}, want: true},
		{name: "empty live under export is frozen", live: sql.NullTime{}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rigStoreFrozen(tt.live, export); got != tt.want {
				t.Fatalf("rigStoreFrozen(%v) = %v, want %v", tt.live, got, tt.want)
			}
		})
	}
	if rigStoreFrozen(sql.NullTime{}, time.Time{}) {
		t.Error("rigStoreFrozen with no export newest = true, want false")
	}
}

func TestRigStoreBindingEndpointSocket(t *testing.T) {
	network, addr, port, err := rigStoreBindingEndpoint(contract.DoltConnectionTarget{Socket: "/run/dolt.sock"})
	if err != nil {
		t.Fatal(err)
	}
	if network != "unix" || addr != "/run/dolt.sock" || port != 0 {
		t.Errorf("endpoint = (%q, %q, %d), want (unix, /run/dolt.sock, 0)", network, addr, port)
	}
	network, addr, port, err = rigStoreBindingEndpoint(contract.DoltConnectionTarget{Host: "127.0.0.1", Port: "3307"})
	if err != nil {
		t.Fatal(err)
	}
	if network != "tcp" || addr != "127.0.0.1:3307" || port != 3307 {
		t.Errorf("endpoint = (%q, %q, %d), want (tcp, 127.0.0.1:3307, 3307)", network, addr, port)
	}
}
