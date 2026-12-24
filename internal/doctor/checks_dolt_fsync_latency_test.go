package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

type fsyncProbeCall struct {
	dir   string
	bound time.Duration
}

// fakeFsyncProbe makes c answer every probe with res and records the calls.
func fakeFsyncProbe(c *DoltFsyncLatencyCheck, res fsyncprobe.Result) *[]fsyncProbeCall {
	calls := &[]fsyncProbeCall{}
	c.probe = func(dir string, bound time.Duration) fsyncprobe.Result {
		*calls = append(*calls, fsyncProbeCall{dir: dir, bound: bound})
		return res
	}
	return calls
}

func finishedFsync(ms int64) fsyncprobe.Result {
	return fsyncprobe.Result{Status: fsyncprobe.StatusFinished, FsyncMS: ms}
}

func TestDoltFsyncLatencyCheck_Verdicts(t *testing.T) {
	const (
		sensitivity = "a pass does not rule out stalls"
		page        = "docs/troubleshooting/dolt-storage-stalls.md"
	)
	cases := []struct {
		name      string
		warnEnv   string
		errorEnv  string
		probe     fsyncprobe.Result
		want      CheckStatus
		wantMsg   []string
		wantBound time.Duration
	}{
		{
			name: "fast fsync is OK", probe: finishedFsync(3), want: StatusOK,
			wantMsg: []string{"3 ms", sensitivity}, wantBound: 5 * time.Second,
		},
		{
			name: "just below warn is OK", probe: finishedFsync(999), want: StatusOK,
			wantMsg: []string{"999 ms", sensitivity}, wantBound: 5 * time.Second,
		},
		{
			name: "at warn warns", probe: finishedFsync(1000), want: StatusWarning,
			wantMsg: []string{"1000 ms", page, sensitivity}, wantBound: 5 * time.Second,
		},
		{
			name: "just below error warns", probe: finishedFsync(4999), want: StatusWarning,
			wantMsg: []string{"4999 ms"}, wantBound: 5 * time.Second,
		},
		{
			name: "at error errors", probe: finishedFsync(5000), want: StatusError,
			wantMsg: []string{"5000 ms", page}, wantBound: 5 * time.Second,
		},
		{
			name:  "unfinished errors",
			probe: fsyncprobe.Result{Status: fsyncprobe.StatusUnfinished, FsyncMS: 5000},
			want:  StatusError, wantMsg: []string{"had not finished after 5000 ms", page},
			wantBound: 5 * time.Second,
		},
		{
			name:  "inconclusive probe warns with its error",
			probe: fsyncprobe.Result{Status: fsyncprobe.StatusError, Error: "sync probe file: input/output error"},
			want:  StatusWarning, wantMsg: []string{"could not measure", "sync probe file: input/output error", sensitivity},
			wantBound: 5 * time.Second,
		},
		{
			name: "warn threshold from env", warnEnv: "10", probe: finishedFsync(10), want: StatusWarning,
			wantMsg: []string{"10 ms"}, wantBound: 5 * time.Second,
		},
		{
			name: "error threshold from env is the bound", errorEnv: "200", probe: finishedFsync(200), want: StatusError,
			wantMsg: []string{"200 ms"}, wantBound: 200 * time.Millisecond,
		},
		{
			name: "non-numeric env falls back", warnEnv: "abc", errorEnv: "soon", probe: finishedFsync(999), want: StatusOK,
			wantBound: 5 * time.Second,
		},
		{
			name: "zero env falls back", warnEnv: "0", errorEnv: "0", probe: finishedFsync(1000), want: StatusWarning,
			wantBound: 5 * time.Second,
		},
		{
			name: "negative env falls back", warnEnv: "-1", errorEnv: "-1", probe: finishedFsync(1000), want: StatusWarning,
			wantBound: 5 * time.Second,
		},
		{
			// A bound too large for a time.Duration must not wrap into an
			// immediate "unfinished".
			name: "out-of-range error threshold falls back", errorEnv: "9999999999999999", probe: finishedFsync(3),
			want: StatusOK, wantBound: 5 * time.Second,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupManagedDoltCity(t)
			t.Setenv("GC_DOLT_FSYNC_WARN_MS", tc.warnEnv)
			t.Setenv("GC_DOLT_FSYNC_ERROR_MS", tc.errorEnv)
			c := NewDoltFsyncLatencyCheck(dir, false)
			calls := fakeFsyncProbe(c, tc.probe)

			r := c.Run(&CheckContext{})

			if r.Status != tc.want {
				t.Fatalf("status = %d, want %d; msg = %s", r.Status, tc.want, r.Message)
			}
			for _, want := range tc.wantMsg {
				if !strings.Contains(r.Message, want) {
					t.Errorf("message = %q, want it to contain %q", r.Message, want)
				}
			}
			wantCalls := []fsyncProbeCall{{dir: filepath.Join(dir, ".beads", "dolt"), bound: tc.wantBound}}
			if len(*calls) != 1 || (*calls)[0] != wantCalls[0] {
				t.Errorf("probe calls = %v, want %v", *calls, wantCalls)
			}
		})
	}
}

func TestDoltFsyncLatencyCheck_Skips(t *testing.T) {
	unfinished := fsyncprobe.Result{Status: fsyncprobe.StatusUnfinished, FsyncMS: 5000}
	cases := map[string]struct {
		build   func(t *testing.T) *DoltFsyncLatencyCheck
		wantMsg string
	}{
		"skip flag": {
			build: func(t *testing.T) *DoltFsyncLatencyCheck {
				return NewDoltFsyncLatencyCheck(setupManagedDoltCity(t), true)
			},
			wantMsg: "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)",
		},
		"not managed": {
			build: func(t *testing.T) *DoltFsyncLatencyCheck {
				return NewDoltFsyncLatencyCheck(setupFreshManagedDoltCity(t), false)
			},
			wantMsg: "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)",
		},
		"not applicable for the loaded config": {
			build: func(t *testing.T) *DoltFsyncLatencyCheck {
				return NewDoltFsyncLatencyCheckForConfig(setupFreshManagedDoltCity(t), false, &config.City{}, nil)
			},
			wantMsg: "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)",
		},
		"target unresolved": {
			build: func(t *testing.T) *DoltFsyncLatencyCheck {
				dir := setupManagedDoltCity(t)
				// managed_city may not track an endpoint, so this cannot resolve.
				if err := os.WriteFile(filepath.Join(dir, ".beads", "config.yaml"), []byte(
					"issue_prefix: gc\n"+
						"gc.endpoint_origin: managed_city\n"+
						"gc.endpoint_status: verified\n"+
						"dolt.host: 127.0.0.1\n"+
						"dolt.port: \"1234\"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return NewDoltFsyncLatencyCheck(dir, false)
			},
			wantMsg: "skipped (dolt target unresolved)",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := tc.build(t)
			calls := fakeFsyncProbe(c, unfinished)
			r := c.Run(&CheckContext{})
			if r.Status != StatusOK {
				t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
			}
			if r.Message != tc.wantMsg {
				t.Errorf("message = %q, want %q", r.Message, tc.wantMsg)
			}
			if len(*calls) != 0 {
				t.Errorf("probe ran on a skipped check: %v", *calls)
			}
		})
	}
}

// A data dir that does not exist yet has nothing to time. The probe reports
// that as an error, which must read as skipped and not as a warning.
func TestDoltFsyncLatencyCheck_MissingDataDirSkips(t *testing.T) {
	dir := setupManagedDoltCity(t)
	if err := os.RemoveAll(filepath.Join(dir, ".beads", "dolt")); err != nil {
		t.Fatal(err)
	}
	// With no .beads/dolt the data dir resolves to the pack state directory.
	dataDir := resolveManagedDoltDataDir(dir)
	c := NewDoltFsyncLatencyCheck(dir, false)
	fakeFsyncProbe(c, fsyncprobe.Result{Status: fsyncprobe.StatusError, Error: "probe directory: no such file or directory"})

	r := c.Run(&CheckContext{})

	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
	}
	if !strings.Contains(r.Message, "skipped") || !strings.Contains(r.Message, dataDir) {
		t.Errorf("message = %q, want skipped and the data dir", r.Message)
	}
}

func TestDoltFsyncLatencyCheck_ForConfigProbesBoundCity(t *testing.T) {
	dir := setupManagedDoltCity(t)
	t.Setenv("GC_DOLT_FSYNC_ERROR_MS", "")
	c := NewDoltFsyncLatencyCheckForConfig(dir, false, &config.City{}, nil)
	calls := fakeFsyncProbe(c, finishedFsync(1))

	r := c.Run(&CheckContext{})

	if r.Status != StatusOK || len(*calls) != 1 {
		t.Fatalf("status = %d, probe calls = %v; msg = %s", r.Status, *calls, r.Message)
	}
}

func TestDoltFsyncLatencyCheck_Contract(t *testing.T) {
	c := NewDoltFsyncLatencyCheck(t.TempDir(), false)
	if c.Name() != "dolt-fsync-latency" {
		t.Errorf("Name() = %q", c.Name())
	}
	if c.CanFix() {
		t.Error("CanFix() = true; a restart cannot fix slow storage")
	}
	if c.WarmupEligible() {
		t.Error("WarmupEligible() = true")
	}
	if err := c.Fix(&CheckContext{}); err != nil {
		t.Errorf("Fix() = %v", err)
	}
}
