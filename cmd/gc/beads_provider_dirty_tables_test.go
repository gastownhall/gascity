package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

// bdDirtyTablesErrText is the refusal beads emits (verbatim, modulo the table
// list) when pending schema migrations would alter tables that already carry
// uncommitted working-set changes. Reproduced here so the classifier is tested
// against the real upstream text rather than a paraphrase of it.
const bdDirtyTablesErrText = "bd init: pending schema migrations alter pre-existing dirty tables: " +
	"config, dependencies; run 'bd dolt commit' to commit the working set at the current schema, " +
	"then re-run the migration (gastownhall/beads#4566)"

func TestIsBdInitDirtyTablesError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "verbatim beads refusal", err: errors.New(bdDirtyTablesErrText), want: true},
		{
			name: "ignored-migration variant",
			err: errors.New("pending ignored schema migrations alter pre-existing dirty tables: " +
				"issue_snapshots"),
			want: true,
		},
		{
			name: "wrapped by an exec provider",
			err:  fmt.Errorf("gc-beads-bd init: %w", errors.New(bdDirtyTablesErrText)),
			want: true,
		},
		{
			name: "unrelated migration failure",
			err:  errors.New("bd init: Unknown column 'agent_state' in 'issues'"),
			want: false,
		},
		{name: "already initialized", err: errors.New("bd init: already initialized"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBdInitDirtyTablesError(tt.err); got != tt.want {
				t.Fatalf("isBdInitDirtyTablesError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// bd init makes partial progress on each run, so the refusal can repeat before
// the provider settles the schema: recovery keeps re-running until it stops.
func TestRecoverBdInitFromDirtyTablesReRunsUntilInitSucceeds(t *testing.T) {
	var reinits int
	err := recoverBdInitFromDirtyTables("gsp", errors.New(bdDirtyTablesErrText), func() error {
		reinits++
		if reinits < 3 {
			return errors.New(bdDirtyTablesErrText)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("recoverBdInitFromDirtyTables() = %v, want nil", err)
	}
	if reinits != 3 {
		t.Fatalf("re-init runs = %d, want 3", reinits)
	}
}

// A database that keeps refusing stops after the bound with an error that
// keeps the last refusal and points the operator at the working set.
func TestRecoverBdInitFromDirtyTablesBoundsReRuns(t *testing.T) {
	var reinits int
	var last error
	err := recoverBdInitFromDirtyTables("gsp", errors.New(bdDirtyTablesErrText), func() error {
		reinits++
		last = fmt.Errorf("re-run %d: %s", reinits, bdDirtyTablesErrText)
		return last
	})
	if reinits != maxBdInitDirtyTableRounds {
		t.Fatalf("re-init runs = %d, want %d", reinits, maxBdInitDirtyTableRounds)
	}
	if !errors.Is(err, last) {
		t.Fatalf("error = %v, want it to wrap the last refusal %v", err, last)
	}
	for _, want := range []string{`"gsp"`, strconv.Itoa(maxBdInitDirtyTableRounds) + " re-runs", "dolt_status"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to mention %q", err, want)
		}
	}
}

// A re-run that fails for another reason is the real outcome: it surfaces
// unchanged and stops the loop.
func TestRecoverBdInitFromDirtyTablesSurfacesUnrelatedReRunFailure(t *testing.T) {
	other := errors.New("bd init: connection refused")
	var reinits int
	err := recoverBdInitFromDirtyTables("gsp", errors.New(bdDirtyTablesErrText), func() error {
		reinits++
		return other
	})
	if err != other { //nolint:errorlint // the failure must surface unchanged, not wrapped
		t.Fatalf("error = %v, want %v unchanged", err, other)
	}
	if reinits != 1 {
		t.Fatalf("re-init runs = %d, want 1", reinits)
	}
}

// End-to-end through the entry point `gc rig add` actually calls: a rig whose
// first init beads refused over a dirty working set is re-run in-process
// instead of handing the operator beads' circular "run 'bd dolt commit'"
// advice, and the re-run's result is what the caller sees.
func TestInitBeadsForDirWithExecutorRecoversFromDirtyTables(t *testing.T) {
	cityDir := writeDirectServerBdCity(t)
	rigDir := filepath.Join(cityDir, "rigs", "gascity-packs")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	doltInvocations := installFailingDoltRecorder(t)

	// Fail the first init the way beads does, then stop with a sentinel so the
	// assertion stays on the recovery and never reaches the real store
	// finalization.
	stopAfterRecovery := errors.New("stop after recovery")
	var calls int
	execute := func(_ string, _ []string, _ ...string) error {
		calls++
		if calls == 1 {
			return errors.New(bdDirtyTablesErrText)
		}
		return stopAfterRecovery
	}

	err := initBeadsForDirWithExecutor(cityDir, rigDir, "gsp", "gsp", execute)
	if !errors.Is(err, stopAfterRecovery) {
		t.Fatalf("initBeadsForDirWithExecutor error = %v, want %v", err, stopAfterRecovery)
	}
	if calls != 2 {
		t.Fatalf("provider init runs = %d, want 2 (initial + re-run)", calls)
	}
	if invocations := doltInvocations(); invocations != "" {
		t.Fatalf("recovery shelled out to dolt: %s", invocations)
	}
}

// writeDirectServerBdCity lays out an existing direct-server bd city: the
// persisted `dolt_mode: server` marker keeps new scopes off the proxied path,
// so their init reaches the dirty-table recovery.
func writeDirectServerBdCity(t *testing.T) string {
	t.Helper()
	cityDir := t.TempDir()
	cityConfig := "[workspace]\nname = \"demo\"\n\n[beads]\nprovider = \"bd\"\n"
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	writeDirectServerMarker(t, cityDir)
	return cityDir
}

// writeDirectServerMarker persists the city-level direct-server bd marker.
func writeDirectServerMarker(t *testing.T, cityDir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads", "dolt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "metadata.json"), []byte(`{"backend":"dolt","dolt_mode":"server"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// installRecordingDolt puts a dolt first on PATH that records each invocation,
// answers every query with a dirty-table count of 3, and succeeds, so a code
// path that would commit the working set gets as far as issuing the commit.
func installRecordingDolt(t *testing.T) func() string {
	t.Helper()
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "dolt-argv.log")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nprintf 'cnt\\n3\\n'\nexit 0\n", logPath)
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		data, err := os.ReadFile(logPath)
		if errors.Is(err, os.ErrNotExist) {
			return ""
		}
		if err != nil {
			t.Fatalf("reading dolt invocations: %v", err)
		}
		return string(data)
	}
}

// gc cannot tell its own interrupted bootstrap from rows other clients left
// uncommitted, so the dirty-table recovery must never write to the scope
// database itself, even when the managed Dolt server is up and reports dirty
// tables. It re-runs the provider init and returns that run's result.
func TestInitBeadsForDirWithExecutorDirtyTablesRecoveryCommitsNothing(t *testing.T) {
	cityDir := writeDirectServerBdCity(t)
	rigDir := filepath.Join(cityDir, "rigs", "gascity-packs")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(cityDir, ".beads", "dolt")
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, dataDir)
	if err := writeDoltRuntimeStateFile(providerManagedDoltStatePath(cityDir), doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   dataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if got := currentResolvableManagedDoltPort(cityDir); got != strconv.Itoa(port) {
		t.Fatalf("precondition: managed Dolt port = %q, want %d", got, port)
	}
	t.Setenv("GC_DOLT_PASSWORD", "")
	doltInvocations := installRecordingDolt(t)

	sentinel := errors.New("re-run result")
	var calls int
	execute := func(_ string, _ []string, _ ...string) error {
		calls++
		if calls == 1 {
			return errors.New(bdDirtyTablesErrText)
		}
		return sentinel
	}

	err := initBeadsForDirWithExecutor(cityDir, rigDir, "gsp", "gsp", execute)
	if !errors.Is(err, sentinel) {
		t.Fatalf("initBeadsForDirWithExecutor error = %v, want the re-run's result %v", err, sentinel)
	}
	if calls != 2 {
		t.Fatalf("provider init runs = %d, want 2 (initial + re-run)", calls)
	}
	log := doltInvocations()
	for _, write := range []string{"DOLT_COMMIT", "DOLT_ADD", "DOLT_RESET"} {
		if strings.Contains(strings.ToUpper(log), write) {
			t.Fatalf("recovery issued %s against the scope database:\n%s", write, log)
		}
	}
}

// A database that never stops refusing must not spin forever, and the error
// it ends with has to tell the operator what to look at.
func TestInitBeadsForDirWithExecutorDirtyTablesRecoveryIsBounded(t *testing.T) {
	cityDir := writeDirectServerBdCity(t)
	rigDir := filepath.Join(cityDir, "rigs", "gascity-packs")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var calls int
	var last error
	execute := func(_ string, _ []string, _ ...string) error {
		calls++
		last = fmt.Errorf("run %d: %s", calls, bdDirtyTablesErrText)
		return last
	}

	err := initBeadsForDirWithExecutor(cityDir, rigDir, "gsp", "gsp", execute)
	if err == nil {
		t.Fatal("initBeadsForDirWithExecutor() = nil, want the terminal refusal")
	}
	if calls != 1+maxBdInitDirtyTableRounds {
		t.Fatalf("provider init runs = %d, want %d (initial + %d re-runs)", calls, 1+maxBdInitDirtyTableRounds, maxBdInitDirtyTableRounds)
	}
	if !errors.Is(err, last) {
		t.Fatalf("error = %v, want it to wrap the last refusal %v", err, last)
	}
	for _, want := range []string{`"gsp"`, strconv.Itoa(maxBdInitDirtyTableRounds) + " re-runs", "dolt_status"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to mention %q", err, want)
		}
	}
}

// A re-run that fails for some other reason is the real outcome: it surfaces
// unchanged and is not re-run as if it were still the refusal.
func TestInitBeadsForDirWithExecutorDirtyTablesRecoverySurfacesOtherFailure(t *testing.T) {
	cityDir := writeDirectServerBdCity(t)
	rigDir := filepath.Join(cityDir, "rigs", "gascity-packs")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}

	other := errors.New("bd init: connection refused")
	var calls int
	execute := func(_ string, _ []string, _ ...string) error {
		calls++
		switch calls {
		case 1:
			return errors.New(bdDirtyTablesErrText)
		case 2:
			return other
		default:
			t.Fatalf("provider init re-ran after an unrelated failure (run %d)", calls)
			return nil
		}
	}

	err := initBeadsForDirWithExecutor(cityDir, rigDir, "gsp", "gsp", execute)
	if err != other { //nolint:errorlint // the failure must surface unchanged, not wrapped
		t.Fatalf("initBeadsForDirWithExecutor error = %v, want %v unchanged", err, other)
	}
	if calls != 2 {
		t.Fatalf("provider init runs = %d, want 2", calls)
	}
}

// Fresh rigs added one after another to a direct-server city, through both the
// CLI and the API, each recover from a first init that beads refused over a
// dirty working set: the provider re-runs once and the add succeeds.
func TestRigCreationPathsRecoverDirtyTablesWithoutCommitting(t *testing.T) {
	const rigCount = 3
	tests := []struct {
		name string
		add  func(t *testing.T, cityPath, rigPath, prefix string)
	}{
		{
			name: "cli",
			add: func(t *testing.T, cityPath, rigPath, prefix string) {
				t.Helper()
				var stdout, stderr bytes.Buffer
				if code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", prefix, "", false, false, &stdout, &stderr); code != 0 {
					t.Fatalf("doRigAdd(%s) = %d, stderr=%s", rigPath, code, stderr.String())
				}
			},
		},
		{
			name: "api",
			add: func(t *testing.T, cityPath, rigPath, prefix string) {
				t.Helper()
				cfg, err := config.Load(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
				if err != nil {
					t.Fatalf("loading city config: %v", err)
				}
				cs := newControllerState(context.Background(), cfg, runtime.NewFake(), events.NewFake(), "test-city", cityPath)
				if err := cs.CreateRig(config.Rig{Name: filepath.Base(rigPath), Path: rigPath, Prefix: prefix}); err != nil {
					t.Fatalf("CreateRig(%s) = %v", rigPath, err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cityPath := t.TempDir()
			writeSchema2RigCity(t, cityPath, "test-city", "[workspace]\n", "")
			writeDirectServerMarker(t, cityPath)

			countDir := t.TempDir()
			refusal := filepath.Join(t.TempDir(), "refusal.txt")
			if err := os.WriteFile(refusal, []byte(bdDirtyTablesErrText+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			// Each rig's first init is refused over a dirty working set;
			// every later init of that rig succeeds.
			script := fmt.Sprintf(`#!/bin/sh
[ "$1" = init ] || exit 0
f=%q/$(basename "$2")
n=$(cat "$f" 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" > "$f"
if [ "$n" -eq 1 ]; then cat %q >&2; exit 1; fi
exit 0
`, countDir, refusal)
			provider := filepath.Join(cityPath, "gc-beads-bd")
			if err := os.WriteFile(provider, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GC_BEADS", "exec:"+provider)
			t.Setenv("GC_DOLT", "")
			doltInvocations := installRecordingDolt(t)

			origEnsure := initDirIfReadyEnsureBeadsProvider
			origWait := initDirIfReadyWaitForManagedDolt
			origFinalize := finalizeCanonicalBdScopeInitForProvider
			t.Cleanup(func() {
				initDirIfReadyEnsureBeadsProvider = origEnsure
				initDirIfReadyWaitForManagedDolt = origWait
				finalizeCanonicalBdScopeInitForProvider = origFinalize
			})
			initDirIfReadyEnsureBeadsProvider = func(string) error { return nil }
			initDirIfReadyWaitForManagedDolt = func(string, time.Duration) error { return nil }
			finalizeCanonicalBdScopeInitForProvider = func(string, string, string, string) error { return nil }

			for i := 1; i <= rigCount; i++ {
				name := fmt.Sprintf("fresh-rig-%d", i)
				rigPath := filepath.Join(cityPath, "rigs", name)
				if err := os.MkdirAll(rigPath, 0o755); err != nil {
					t.Fatal(err)
				}
				tt.add(t, cityPath, rigPath, fmt.Sprintf("fr%d", i))

				data, err := os.ReadFile(filepath.Join(countDir, name))
				if err != nil {
					t.Fatalf("reading init count for %s: %v", name, err)
				}
				if got := strings.TrimSpace(string(data)); got != "2" {
					t.Fatalf("provider init runs for %s = %s, want 2", name, got)
				}
			}
			if log := doltInvocations(); strings.Contains(strings.ToUpper(log), "DOLT_COMMIT") {
				t.Fatalf("rig creation committed a scope working set:\n%s", log)
			}
		})
	}
}
