package dispatch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/convergence"
)

// controlPendingBudgetKeys are the drift-pending budget keys the cmd-layer
// disposition stamps on a bead held open by ErrControlDriftPending.
var controlPendingBudgetKeys = []string{
	beadmeta.ControlPendingReasonMetadataKey,
	beadmeta.ControlPendingCountMetadataKey,
	beadmeta.ControlPendingFirstSeenMetadataKey,
	beadmeta.ControlPendingStalledMetadataKey,
}

// TestRunRalphCheckUnlaunchableScriptIsDriftPending pins that a check script
// the orchestrator cannot launch (missing, not a regular file, not executable)
// is reported as ErrControlDriftPending rather than a bare error. A bare error
// classifies TierNone and quarantine-closes the step, releasing its dependents
// (gastownhall/gascity#4239).
func TestRunRalphCheckUnlaunchableScriptIsDriftPending(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		setup    func(t *testing.T, cityPath string) (checkPath, workDir string)
		wantRoot error
	}{
		{
			name: "missing relative path",
			setup: func(_ *testing.T, _ string) (string, string) {
				return ".gc/scripts/checks/missing.sh", ""
			},
			wantRoot: fs.ErrNotExist,
		},
		{
			name: "missing absolute path inside the city root",
			setup: func(_ *testing.T, cityPath string) (string, string) {
				return filepath.Join(cityPath, ".gc", "scripts", "checks", "missing.sh"), ""
			},
			wantRoot: fs.ErrNotExist,
		},
		{
			name: "script without execute bit",
			setup: func(t *testing.T, cityPath string) (string, string) {
				t.Helper()
				dir := filepath.Join(cityPath, ".gc", "scripts")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "check.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
					t.Fatalf("write: %v", err)
				}
				return ".gc/scripts/check.sh", ""
			},
			wantRoot: convergence.ErrConditionNotExecutable,
		},
		{
			name: "directory at the check path",
			setup: func(t *testing.T, cityPath string) (string, string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "scripts", "check.sh"), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return ".gc/scripts/check.sh", ""
			},
			wantRoot: convergence.ErrConditionNotRegular,
		},
		{
			// Both the worktree lookup and the #3008 store fallback miss: the
			// preserved original not-exist error must still pend.
			name: "work_dir and store fallback both miss",
			setup: func(t *testing.T, cityPath string) (string, string) {
				t.Helper()
				workDir := filepath.Join(cityPath, "worktrees", "w1")
				if err := os.MkdirAll(workDir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return ".gc/scripts/checks/missing.sh", workDir
			},
			wantRoot: fs.ErrNotExist,
		},
		{
			// The worktree lookup misses but the #3008 store fallback finds a
			// copy that is not executable: the fallback's error is the
			// actionable one, so it must be the one surfaced.
			name: "work_dir misses and store fallback is not executable",
			setup: func(t *testing.T, cityPath string) (string, string) {
				t.Helper()
				workDir := filepath.Join(cityPath, "worktrees", "w1")
				if err := os.MkdirAll(workDir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				dir := filepath.Join(cityPath, ".gc", "scripts")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "check.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
					t.Fatalf("write: %v", err)
				}
				return ".gc/scripts/check.sh", workDir
			},
			wantRoot: convergence.ErrConditionNotExecutable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := t.TempDir()
			checkPath, workDir := tc.setup(t, cityPath)
			store := beads.NewMemStore()
			meta := map[string]string{beadmeta.CheckPathMetadataKey: checkPath}
			if workDir != "" {
				meta[beadmeta.WorkDirMetadataKey] = workDir
			}
			check := beads.Bead{ID: "check-unlaunchable", Type: "task", Metadata: meta}
			subject := beads.Bead{ID: "run-unlaunchable", Type: "task"}
			opts := ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}

			_, err := runRalphCheck(beadstest.Graph(store), check, subject, 1, opts)
			if !errors.Is(err, ErrControlDriftPending) {
				t.Fatalf("runRalphCheck error = %v, want ErrControlDriftPending", err)
			}
			if !errors.Is(err, ErrControlPending) {
				t.Fatalf("runRalphCheck error = %v, want it to also match ErrControlPending", err)
			}
			if !errors.Is(err, tc.wantRoot) {
				t.Fatalf("runRalphCheck error = %v, lost the underlying %v", err, tc.wantRoot)
			}
			// The dispatcher announces the refusal to operators; it needs the
			// unresolved path as data, not as a substring of the message.
			var unlaunchable *UnlaunchableCheckError
			if !errors.As(err, &unlaunchable) {
				t.Fatalf("runRalphCheck error = %v (%T), want an *UnlaunchableCheckError", err, err)
			}
			if unlaunchable.CheckPath != checkPath {
				t.Fatalf("UnlaunchableCheckError.CheckPath = %q, want the stamped gc.check_path %q", unlaunchable.CheckPath, checkPath)
			}
			msg := err.Error()
			if !strings.Contains(msg, check.ID) || !strings.Contains(msg, "resolving check path") {
				t.Fatalf("error %q must name the bead and \"resolving check path\"", msg)
			}
			// The cmd layer freezes bookkeeping on a verbatim repeat, so the
			// refusal text must be stable across sweeps.
			_, again := runRalphCheck(beadstest.Graph(store), check, subject, 1, opts)
			if again == nil || again.Error() != msg {
				t.Fatalf("second runRalphCheck error = %v, want verbatim repeat %q", again, msg)
			}
		})
	}
}

// TestRunRalphCheckSecurityRefusalsStayTerminal pins that containment
// refusals keep their terminal disposition: they are refused, not held open.
func TestRunRalphCheckSecurityRefusalsStayTerminal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		setup func(t *testing.T, root, cityPath string) (checkPath, workDir string)
	}{
		{
			// Also missing: the trusted-roots refusal runs before resolution.
			name: "absolute path outside trusted roots that does not exist",
			setup: func(_ *testing.T, root, _ string) (string, string) {
				return filepath.Join(root, "elsewhere", "missing.sh"), ""
			},
		},
		{
			name: "absolute path outside trusted roots that exists",
			setup: func(t *testing.T, root, _ string) (string, string) {
				t.Helper()
				script := filepath.Join(root, "elsewhere", "check.sh")
				writeExecutableScript(t, script, "#!/bin/sh\nexit 0\n")
				return script, ""
			},
		},
		{
			name: "relative traversal",
			setup: func(_ *testing.T, _, _ string) (string, string) {
				return "../x.sh", ""
			},
		},
		{
			name: "work_dir escaping both roots",
			setup: func(t *testing.T, root, _ string) (string, string) {
				t.Helper()
				workDir := filepath.Join(root, "elsewhere")
				if err := os.MkdirAll(workDir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return ".gc/scripts/checks/missing.sh", workDir
			},
		},
		{
			name: "relative symlink resolving outside containment",
			setup: func(t *testing.T, root, cityPath string) (string, string) {
				t.Helper()
				outside := filepath.Join(root, "outside.sh")
				writeExecutableScript(t, outside, "#!/bin/sh\nexit 0\n")
				if err := os.Symlink(outside, filepath.Join(cityPath, "escape.sh")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return "escape.sh", ""
			},
		},
		{
			// The worktree lookup misses and the #3008 store fallback hits a
			// symlink escaping containment: the containment refusal must win
			// over the worktree's not-exist miss.
			name: "work_dir misses and store fallback symlink escapes containment",
			setup: func(t *testing.T, root, cityPath string) (string, string) {
				t.Helper()
				workDir := filepath.Join(cityPath, "worktrees", "w1")
				if err := os.MkdirAll(workDir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				outside := filepath.Join(root, "outside.sh")
				writeExecutableScript(t, outside, "#!/bin/sh\nexit 0\n")
				if err := os.Symlink(outside, filepath.Join(cityPath, "escape.sh")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return "escape.sh", workDir
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			cityPath := filepath.Join(root, "city")
			if err := os.MkdirAll(cityPath, 0o755); err != nil {
				t.Fatalf("mkdir city: %v", err)
			}
			checkPath, workDir := tc.setup(t, root, cityPath)
			meta := map[string]string{beadmeta.CheckPathMetadataKey: checkPath}
			if workDir != "" {
				meta[beadmeta.WorkDirMetadataKey] = workDir
			}
			check := beads.Bead{ID: "check-refused", Type: "task", Metadata: meta}
			subject := beads.Bead{ID: "run-refused", Type: "task"}

			_, err := runRalphCheck(beadstest.Graph(beads.NewMemStore()), check, subject, 1, ProcessOptions{Work: beadstest.Work(beads.NewMemStore()), CityPath: cityPath})
			if err == nil {
				t.Fatal("runRalphCheck = nil error, want a terminal refusal")
			}
			if errors.Is(err, ErrControlPending) {
				t.Fatalf("runRalphCheck error = %v, a security refusal must not be pending", err)
			}
			if errors.As(err, new(*UnlaunchableCheckError)) {
				t.Fatalf("runRalphCheck error = %v, a security refusal must not be announced as an unlaunchable check", err)
			}
		})
	}
}

// newUnlaunchableCheckRalphControl builds a compiled kind=ralph control
// (max_attempts=1, exec check at checkPath) blocking on a closed first
// iteration whose check has not run yet.
func newUnlaunchableCheckRalphControl(t *testing.T, checkPath string) (*beads.MemStore, beads.Bead) {
	t.Helper()
	store := beads.NewMemStore()
	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "verified step",
		Metadata: map[string]string{
			"gc.kind":                     "ralph",
			"gc.root_bead_id":             root.ID,
			"gc.step_ref":                 "mol-test.verified",
			"gc.step_id":                  "verified",
			"gc.max_attempts":             "1",
			"gc.control_epoch":            "1",
			beadmeta.CheckModeMetadataKey: beadmeta.CheckModeExec,
			beadmeta.CheckPathMetadataKey: checkPath,
		},
	})
	iteration := mustCreate(t, store, beads.Bead{
		Title: "verified step iteration 1",
		Metadata: map[string]string{
			"gc.kind":         "scope",
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "mol-test.verified.iteration.1",
			"gc.attempt":      "1",
		},
	})
	mustClose(t, store, iteration.ID)
	mustDep(t, store, control.ID, iteration.ID, "blocks")
	return store, mustGet(t, store, control.ID)
}

func countAllBeads(t *testing.T, store beads.Store) int {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	return len(all)
}

// assertUnlaunchableRalphControlHeldOpen asserts the compiled-lane control was
// held open without spending its attempt or spawning a successor iteration.
func assertUnlaunchableRalphControlHeldOpen(t *testing.T, store beads.Store, controlID string, wantBeads int) {
	t.Helper()
	got := mustGet(t, store, controlID)
	if got.Status == "closed" {
		t.Fatalf("control %s closed (outcome=%q), want it held open", controlID, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	for _, key := range []string{
		beadmeta.OutcomeMetadataKey,
		beadmeta.AttemptLogMetadataKey,
		beadmeta.FailedAttemptMetadataKey,
		beadmeta.CheckInfraRetryMetadataKey,
	} {
		if v := got.Metadata[key]; v != "" {
			t.Errorf("%s = %q, want empty (an unlaunchable check produces no verdict)", key, v)
		}
	}
	if n := countAllBeads(t, store); n != wantBeads {
		t.Errorf("bead count = %d, want %d (no successor iteration may be spawned)", n, wantBeads)
	}
}

// TestProcessRalphControlUnlaunchableCheckStaysOpen covers the compiled
// kind=ralph lane: a missing check script holds the control open, and shipping
// the script lets the next sweep pass it.
func TestProcessRalphControlUnlaunchableCheckStaysOpen(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := ".gc/scripts/checks/verify.sh"
	store, control := newUnlaunchableCheckRalphControl(t, checkPath)
	opts := ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}
	beadsBefore := countAllBeads(t, store)

	_, err := ProcessControl(beadstest.Graph(store), control, opts)
	if !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("ProcessControl error = %v, want ErrControlDriftPending", err)
	}
	// The compiled lane wraps the check error ("running check: ..."); the
	// typed refusal the dispatcher announces must survive that wrap.
	var unlaunchable *UnlaunchableCheckError
	if !errors.As(err, &unlaunchable) || unlaunchable.CheckPath != checkPath {
		t.Fatalf("ProcessControl error = %v, want an *UnlaunchableCheckError naming %q", err, checkPath)
	}
	assertUnlaunchableRalphControlHeldOpen(t, store, control.ID, beadsBefore)

	writeExecutableScript(t, filepath.Join(cityPath, checkPath), "#!/bin/sh\nexit 0\n")
	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl after shipping the script: %v", err)
	}
	if result.Action != "pass" {
		t.Fatalf("result = %+v, want pass", result)
	}
	got := mustGet(t, store, control.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("control status=%q outcome=%q, want closed pass", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
}

// TestProcessRalphControlNonExecutableCheckRecoversAfterChmod covers a script
// that ships without its execute bit: held open until chmod, then passes.
func TestProcessRalphControlNonExecutableCheckRecoversAfterChmod(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := ".gc/scripts/checks/verify.sh"
	scriptPath := filepath.Join(cityPath, checkPath)
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	store, control := newUnlaunchableCheckRalphControl(t, checkPath)
	opts := ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}
	beadsBefore := countAllBeads(t, store)

	_, err := ProcessControl(beadstest.Graph(store), control, opts)
	if !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("ProcessControl error = %v, want ErrControlDriftPending", err)
	}
	if !errors.Is(err, convergence.ErrConditionNotExecutable) {
		t.Fatalf("ProcessControl error = %v, want ErrConditionNotExecutable preserved", err)
	}
	assertUnlaunchableRalphControlHeldOpen(t, store, control.ID, beadsBefore)

	if err := os.Chmod(scriptPath, 0o755); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl after chmod: %v", err)
	}
	if result.Action != "pass" {
		t.Fatalf("result = %+v, want pass", result)
	}
	if got := mustGet(t, store, control.ID); got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("control status=%q outcome=%q, want closed pass", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
}

// TestProcessRalphControlTornDownWorkDirStaysOpenWithoutStalling covers the
// compiled lane when gc.work_dir was torn down and the check script exists
// nowhere else: the step is held open (never passed, closed, or quarantined),
// spends no attempt and no infrastructure budget, spawns no successor, and a
// repeat sweep refuses the same way instead of hanging or looping. Restoring
// the script heals it.
func TestProcessRalphControlTornDownWorkDirStaysOpenWithoutStalling(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := ".gc/scripts/checks/verify.sh"
	store, control := newUnlaunchableCheckRalphControl(t, checkPath)
	workDir := filepath.Join(cityPath, "worktrees", "torn-down")
	if err := store.SetMetadata(control.ID, beadmeta.WorkDirMetadataKey, workDir); err != nil {
		t.Fatalf("set work_dir: %v", err)
	}
	opts := ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}
	beadsBefore := countAllBeads(t, store)

	var first string
	for sweep := 1; sweep <= 2; sweep++ {
		_, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), opts)
		if !errors.Is(err, ErrControlDriftPending) || !errors.As(err, new(*UnlaunchableCheckError)) {
			t.Fatalf("sweep %d: ProcessControl error = %v, want a held-open *UnlaunchableCheckError", sweep, err)
		}
		if !strings.Contains(err.Error(), cityPath) {
			t.Fatalf("sweep %d: error %q must name the missing path under the torn-down worktree", sweep, err)
		}
		if sweep == 1 {
			first = err.Error()
		} else if err.Error() != first {
			t.Fatalf("sweep %d: error %q is not a verbatim repeat of %q", sweep, err, first)
		}
		assertUnlaunchableRalphControlHeldOpen(t, store, control.ID, beadsBefore)
	}

	writeExecutableScript(t, filepath.Join(cityPath, checkPath), "#!/bin/sh\nexit 0\n")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("restore work_dir: %v", err)
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), opts)
	if err != nil || result.Action != "pass" {
		t.Fatalf("after restoring the worktree: result=%+v err=%v, want pass", result, err)
	}
}

// TestProcessRalphControlRemovedWorkDirStoreCopyIsNotHeld pins the limit of
// the hold for a removed gc.work_dir (formula-spec-v2 §3.1): a copy of the
// script shipped under the store root resolves through the #3008 fallback but
// cannot start, because the check runs inside the removed directory. That
// failed start is not held open: it spends the attempt, spends none of the
// infrastructure budget, and the step closes failed.
func TestProcessRalphControlRemovedWorkDirStoreCopyIsNotHeld(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := ".gc/scripts/checks/verify.sh"
	writeExecutableScript(t, filepath.Join(cityPath, checkPath), "#!/bin/sh\nexit 0\n")
	store, control := newUnlaunchableCheckRalphControl(t, checkPath)
	workDir := filepath.Join(cityPath, "worktrees", "removed")
	if err := store.SetMetadata(control.ID, beadmeta.WorkDirMetadataKey, workDir); err != nil {
		t.Fatalf("set work_dir: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if err != nil {
		t.Fatalf("ProcessControl error = %v, want the failed start graded, not held open", err)
	}
	if result.Action != "fail" {
		t.Fatalf("result = %+v, want fail", result)
	}
	got := mustGet(t, store, control.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("control status=%q outcome=%q, want closed fail", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	if log := got.Metadata[beadmeta.AttemptLogMetadataKey]; !strings.Contains(log, "chdir") {
		t.Fatalf("gc.attempt_log = %q, want the failed start inside the removed work_dir", log)
	}
	if r := got.Metadata[beadmeta.CheckInfraRetryMetadataKey]; r != "" {
		t.Errorf("gc.check_infra_retry = %q, want empty (a failed start is graded, not an infrastructure re-run)", r)
	}
}

// TestProcessRalphControlWorkDirRemovedMidRunNotesAttemptLog pins #6295: a
// check whose work dir is removed while it runs (the close of its bead
// deleting a per-bead work dir) is graded by its exit status exactly as
// before, and the attempt log says the work dir vanished so the producer can
// tell it from a genuine verdict.
func TestProcessRalphControlWorkDirRemovedMidRunNotesAttemptLog(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := ".gc/scripts/checks/verify.sh"
	writeExecutableScript(t, filepath.Join(cityPath, checkPath),
		"#!/bin/sh\nrm -rf \"$GC_WORK_DIR\"\necho 'artifact invalid' >&2\nexit 1\n")
	store, control := newUnlaunchableCheckRalphControl(t, checkPath)
	workDir := filepath.Join(cityPath, "worktrees", "attempt-1")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(control.ID, beadmeta.WorkDirMetadataKey, workDir); err != nil {
		t.Fatalf("set work_dir: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if err != nil {
		t.Fatalf("ProcessControl error = %v, want the failed check graded", err)
	}
	if result.Action != "fail" {
		t.Fatalf("result = %+v, want fail", result)
	}
	got := mustGet(t, store, control.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("control status=%q outcome=%q, want closed fail", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	log := got.Metadata[beadmeta.AttemptLogMetadataKey]
	wantNote := "gc: check working directory " + workDir + " was removed or replaced while the check ran"
	if !strings.Contains(log, wantNote) {
		t.Fatalf("gc.attempt_log = %q, want it to contain %q", log, wantNote)
	}
	if !strings.Contains(log, "artifact invalid") {
		t.Errorf("gc.attempt_log = %q, want the check's own stderr kept", log)
	}
	if r := got.Metadata[beadmeta.CheckInfraRetryMetadataKey]; r != "" {
		t.Errorf("gc.check_infra_retry = %q, want empty (the failed check is graded, not an infrastructure re-run)", r)
	}
}

// TestProcessRalphControlWorkDirRemovedMidRunKeepsInfraRetry pins that the
// work-dir note cannot turn a blind read into a verdict: a check whose stderr
// ends in an infrastructure marker near the output cap, and whose work dir
// vanished while it ran, still takes the attempt-free infrastructure re-run.
func TestProcessRalphControlWorkDirRemovedMidRunKeepsInfraRetry(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := ".gc/scripts/checks/verify.sh"
	writeExecutableScript(t, filepath.Join(cityPath, checkPath),
		"#!/bin/sh\nhead -c 4000 /dev/zero | tr '\\0' x >&2\necho >&2\necho 'Error 1045: Access denied for user' >&2\nrm -rf \"$GC_WORK_DIR\"\nexit 1\n")
	store, control := newUnlaunchableCheckRalphControl(t, checkPath)
	workDir := filepath.Join(cityPath, "worktrees", "attempt-1")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(control.ID, beadmeta.WorkDirMetadataKey, workDir); err != nil {
		t.Fatalf("set work_dir: %v", err)
	}
	beadsBefore := countAllBeads(t, store)

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl = (%+v, %v), want ErrControlPending (a blind read re-runs without spending the iteration)", result, err)
	}
	assertRalphControlInfraRetryPending(t, store, control.ID, "1", beadsBefore)
}

// TestProcessRalphCheckWorkDirRemovedMidRunRecordsNote covers the legacy
// kind=check lane: a failed check whose work dir vanished while it ran is
// graded as a verdict, its gc.stderr ends with the work-dir note, and
// gc.truncated reports the script stderr the note displaced even though the
// capture itself kept all of it.
func TestProcessRalphCheckWorkDirRemovedMidRunRecordsNote(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := writeCheckScript(t, cityPath, "verify.sh",
		"#!/bin/sh\nhead -c 4000 /dev/zero | tr '\\0' e >&2\nrm -rf \"$GC_WORK_DIR\"\nexit 1\n")
	store, _, run1, check1 := newSimpleRalphLoop(t, "implement", checkPath, 3)
	if err := store.Close(run1.ID); err != nil {
		t.Fatalf("close run1: %v", err)
	}
	workDir := filepath.Join(cityPath, "worktrees", "attempt-1")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(check1.ID, beadmeta.WorkDirMetadataKey, workDir); err != nil {
		t.Fatalf("set work_dir: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, check1.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if err != nil {
		t.Fatalf("ProcessControl error = %v, want the failed check graded", err)
	}
	if !result.Processed || result.Action != "retry" {
		t.Fatalf("result = %+v, want processed retry (the failed check is a verdict)", result)
	}
	got := mustGetBead(t, store, check1.ID)
	stderr := got.Metadata[beadmeta.StderrMetadataKey]
	wantNote := "gc: check working directory " + workDir + " was removed or replaced while the check ran"
	if !strings.HasSuffix(stderr, "\n"+wantNote+"\n") {
		t.Errorf("gc.stderr ends %q, want it to end with the note %q on its own line", stderr[max(0, len(stderr)-200):], wantNote)
	}
	if !strings.HasPrefix(stderr, "eee") {
		t.Errorf("gc.stderr starts %q, want the check's own stderr kept ahead of the note", stderr[:min(len(stderr), 20)])
	}
	if len(stderr) > convergence.MaxOutputBytes {
		t.Errorf("len(gc.stderr) = %d, want <= %d", len(stderr), convergence.MaxOutputBytes)
	}
	if tr := got.Metadata[beadmeta.TruncatedMetadataKey]; tr != "true" {
		t.Errorf("gc.truncated = %q, want true (the note displaced part of the check's stderr)", tr)
	}
}

// TestProcessRalphCheckUnlaunchableScriptStaysOpen covers the legacy
// kind=check lane: a missing script holds the check and its logical bead open,
// spends no infrastructure budget, and clones no next attempt.
func TestProcessRalphCheckUnlaunchableScriptStaysOpen(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	store, logical, run1, check1 := newSimpleRalphLoop(t, "implement", ".gc/scripts/checks/missing.sh", 2)
	mustClose(t, store, run1.ID)
	beadsBefore := countAllBeads(t, store)

	_, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, check1.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("ProcessControl error = %v, want ErrControlDriftPending", err)
	}
	for _, id := range []string{check1.ID, logical.ID} {
		if got := mustGet(t, store, id); got.Status == "closed" {
			t.Fatalf("bead %s closed (outcome=%q), want it held open", id, got.Metadata[beadmeta.OutcomeMetadataKey])
		}
	}
	if v := mustGet(t, store, check1.ID).Metadata[beadmeta.CheckInfraRetryMetadataKey]; v != "" {
		t.Errorf("gc.check_infra_retry = %q, want unset (unlaunchable is not an infrastructure blip)", v)
	}
	if n := countAllBeads(t, store); n != beadsBefore {
		t.Errorf("bead count = %d, want %d (no attempt-2 run or check may be cloned)", n, beadsBefore)
	}
}

// TestProcessRalphCheckLaunchClearsHealedPendingBudget pins that a kind=check
// bead which waited on the drift-pending lane closes clean once its script
// launches: a launched check proves the drift healed, so the pending budget
// and its one-shot stall latch must not outlive it.
func TestProcessRalphCheckLaunchClearsHealedPendingBudget(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	checkPath := writeCheckScript(t, cityPath, "healed.sh", "#!/bin/sh\nexit 0\n")
	store, _, run1, check1 := newSimpleRalphLoop(t, "implement", checkPath, 2)
	if err := store.SetMetadataBatch(check1.ID, map[string]string{
		beadmeta.ControlPendingReasonMetadataKey:    "check-1: resolving check path: no such file or directory",
		beadmeta.ControlPendingCountMetadataKey:     "7",
		beadmeta.ControlPendingFirstSeenMetadataKey: "2026-10-01T00:00:00Z",
		beadmeta.ControlPendingStalledMetadataKey:   "true",
	}); err != nil {
		t.Fatalf("stamp pending budget: %v", err)
	}
	mustClose(t, store, run1.ID)

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, check1.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if err != nil {
		t.Fatalf("ProcessControl: %v", err)
	}
	if result.Action != "pass" {
		t.Fatalf("result = %+v, want pass", result)
	}
	got := mustGet(t, store, check1.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("check status=%q outcome=%q, want closed pass", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	for _, key := range controlPendingBudgetKeys {
		if v := got.Metadata[key]; v != "" {
			t.Errorf("%s = %q after a launched check, want cleared", key, v)
		}
	}
}

// TestClearRetryEphemeraDropsControlPendingBudget pins that a retry clone does
// not inherit its predecessor's pending budget or stall latch.
func TestClearRetryEphemeraDropsControlPendingBudget(t *testing.T) {
	t.Parallel()
	meta := map[string]string{
		beadmeta.ControlPendingReasonMetadataKey:    "reason",
		beadmeta.ControlPendingCountMetadataKey:     "3",
		beadmeta.ControlPendingFirstSeenMetadataKey: "2026-10-01T00:00:00Z",
		beadmeta.ControlPendingStalledMetadataKey:   "true",
		"gc.routed_to": "some-agent",
	}
	clearRetryEphemera(meta)
	for _, key := range controlPendingBudgetKeys {
		if _, ok := meta[key]; ok {
			t.Errorf("%s survived clearRetryEphemera", key)
		}
	}
	if meta["gc.routed_to"] != "some-agent" {
		t.Errorf("gc.routed_to = %q, want preserved", meta["gc.routed_to"])
	}
}
