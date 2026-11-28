package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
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
