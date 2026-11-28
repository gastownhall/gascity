package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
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

// The dirty set observed in the field shrank 9 -> 1 -> 0: bd init makes
// partial progress each pass and re-dirties tables, so one re-run does not
// always clear it. Recovery must keep re-running init until it stops
// refusing, and commits nothing itself.
func TestRecoverBdInitFromDirtyTablesLoopsUntilClean(t *testing.T) {
	var runs int
	err := recoverBdInitFromDirtyTables("gsp", errors.New(bdDirtyTablesErrText), func() error {
		runs++
		if runs < 3 {
			return errors.New(bdDirtyTablesErrText)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("recoverBdInitFromDirtyTables() = %v, want nil", err)
	}
	if runs != 3 {
		t.Fatalf("re-init runs = %d, want 3", runs)
	}
}

// writeDirectServerBdCity lays down the city fixture every dirty-table
// recovery test shares: a bd-contract city whose persisted server-mode marker
// keeps a fresh scope on the direct-server init branch that owns this
// recovery, and rigDir as the scope being initialized.
func writeDirectServerBdCity(t *testing.T, cityToml string) (cityDir, rigDir string) {
	t.Helper()
	cityDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "metadata.json"), []byte(`{"backend":"dolt","dolt_mode":"server"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rigDir = filepath.Join(cityDir, "rigs", "gascity-packs")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return cityDir, rigDir
}

// End-to-end through the entry point `gc rig add` actually calls: a rig whose
// fresh database comes back dirty is recovered in-process by re-running init,
// never by gc writing to the scope's Dolt database.
func TestInitBeadsForDirWithExecutorRecoversFromDirtyTables(t *testing.T) {
	cityDir, rigDir := writeDirectServerBdCity(t, `[workspace]
name = "demo"

[beads]
provider = "bd"
`)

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
		t.Fatalf("bd init attempts = %d, want 2 (initial + recovery re-run)", calls)
	}
}

// The recovery from beads' dirty-table refusal must clear the deadlock by
// re-running the provider init alone: gc itself must not commit, stage or
// reset anything in the scope's Dolt database — it cannot tell its own
// interrupted bootstrap from rows another client wrote, and a commit wipes
// the dirty-working-set signal the init script's ownership-scoped heal keys
// on. The fake dolt records every invocation, so the assertion covers the
// whole database, dirty `config` rows included.
func TestInitBeadsForDirWithExecutorDirtyTablesRecoveryCommitsNothing(t *testing.T) {
	cityDir, rigDir := writeDirectServerBdCity(t, `[workspace]
name = "demo"

[beads]
provider = "bd"
`)

	// A live listener plus provider runtime state makes the managed Dolt port
	// resolvable, so a run of the old commit machinery reaches its dolt call
	// instead of failing on a missing port: a red run must fail on gc having
	// committed, not on an unmet precondition.
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, filepath.Join(cityDir, ".beads", "dolt"))
	if err := writeDoltRuntimeStateFile(providerManagedDoltStatePath(cityDir), doltRuntimeState{
		Running: true,
		PID:     listener.Process.Pid,
		Port:    port,
		DataDir: filepath.Join(cityDir, ".beads", "dolt"),
	}); err != nil {
		t.Fatal(err)
	}

	// No managed password selects the dolt CLI path. The fake records its
	// argv and answers the dolt_status count with three dirty tables, so any
	// commit attempt both runs and is visible in the log.
	t.Setenv("GC_DOLT_PASSWORD", "")
	doltBinDir := t.TempDir()
	doltLog := filepath.Join(t.TempDir(), "dolt-invocations.log")
	fakeDolt := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> '" + doltLog + "'\n" +
		"case \" $* \" in\n" +
		"  *\" -r csv -q \"*) printf 'cnt\\n3\\n' ;;\n" +
		"esac\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(doltBinDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", doltBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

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
		t.Fatalf("bd init attempts = %d, want 2 (initial + recovery re-run)", calls)
	}
	log, readErr := os.ReadFile(doltLog)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("read dolt invocations: %v", readErr)
	}
	for _, proc := range []string{"DOLT_COMMIT", "DOLT_ADD", "DOLT_RESET"} {
		if strings.Contains(string(log), proc) {
			t.Fatalf("gc ran %s against the scope's Dolt database; dolt invocations:\n%s", proc, log)
		}
	}
}

// A database that keeps refusing must not re-run forever: after
// maxBdInitDirtyTableRounds rounds the recovery stops with a terminal error
// that wraps the last refusal and hands the working set to the operator,
// naming the database, the re-run count, and the dolt_status review.
func TestRecoverBdInitFromDirtyTablesBoundsRoundsTerminalError(t *testing.T) {
	refusal := errors.New(bdDirtyTablesErrText)
	var runs int
	err := recoverBdInitFromDirtyTables("gsp", refusal, func() error {
		runs++
		return refusal
	})
	if err == nil {
		t.Fatal("recoverBdInitFromDirtyTables() = nil, want an error")
	}
	if runs != maxBdInitDirtyTableRounds {
		t.Fatalf("re-init runs = %d, want %d", runs, maxBdInitDirtyTableRounds)
	}
	if !errors.Is(err, refusal) {
		t.Fatalf("error = %v, want it to wrap the last refusal", err)
	}
	for _, want := range []string{
		"gsp",
		strconv.Itoa(maxBdInitDirtyTableRounds),
		"dolt_status",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want it to name %q", err, want)
		}
	}
}

// A non-dirty-table failure on the retry is the real outcome and must surface
// unchanged rather than being retried as if it were still the deadlock.
func TestRecoverBdInitFromDirtyTablesSurfacesUnrelatedRetryFailure(t *testing.T) {
	other := errors.New("bd init: connection refused")
	var runs int
	err := recoverBdInitFromDirtyTables("gsp", errors.New(bdDirtyTablesErrText), func() error {
		runs++
		return other
	})
	if !errors.Is(err, other) {
		t.Fatalf("error = %v, want %v unchanged", err, other)
	}
	if runs != 1 {
		t.Fatalf("re-init runs = %d, want 1", runs)
	}
}
