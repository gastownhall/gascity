package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// TestDecideDriftAction exercises the flag×outcome matrix from the
// designer brief (§ "Flag-combination matrix"). Six flag combinations
// times {no drift, drift detected} = twelve cells, plus the cells for the
// other cities a restart of the shared supervisor would cycle. Each cell
// pins a single decision so the operator-facing UX is locked behind a test.
func TestDecideDriftAction(t *testing.T) {
	const localID = "abc12345"
	const svID = "abc12345"
	const driftedID = "9e21abcd"

	tests := []struct {
		name          string
		localBuildID  string
		supervisorID  string
		flags         driftFlags
		wantProceed   bool
		wantRestart   bool
		wantError     bool
		wantDryRun    bool
		wantBinaryBit bool
		wantRefusal   driftRefusal
	}{
		{
			name:         "no flags + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{},
			wantProceed:  true,
		},
		{
			name:          "no flags + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{},
			wantRestart:   true,
			wantBinaryBit: true,
		},
		{
			name:         "--dry-run + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{DryRun: true},
			wantProceed:  true,
		},
		{
			name:          "--dry-run + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{DryRun: true},
			wantDryRun:    true,
			wantBinaryBit: true,
		},
		{
			name:         "--no-auto-restart + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{NoAutoRestart: true},
			wantProceed:  true,
		},
		{
			name:          "--no-auto-restart + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{NoAutoRestart: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalNoAutoRestart,
		},
		{
			name:         "--dry-run --no-auto-restart + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{DryRun: true, NoAutoRestart: true},
			wantProceed:  true,
		},
		{
			name:          "--dry-run --no-auto-restart + drift (dry-run wins)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{DryRun: true, NoAutoRestart: true},
			wantDryRun:    true,
			wantBinaryBit: true,
			wantRefusal:   refusalNoAutoRestart,
		},
		{
			name:         "kill-switch + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{KillSwitchActive: true},
			wantProceed:  true,
		},
		{
			name:          "kill-switch + drift (errors with config-disabled message)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{KillSwitchActive: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalKillSwitch,
		},
		{
			name:         "kill-switch + --dry-run + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{KillSwitchActive: true, DryRun: true},
			wantProceed:  true,
		},
		{
			name:          "kill-switch + --dry-run + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{KillSwitchActive: true, DryRun: true},
			wantDryRun:    true,
			wantBinaryBit: true,
			wantRefusal:   refusalKillSwitch,
		},
		{
			name:         "other cities + no drift",
			localBuildID: localID,
			supervisorID: svID,
			flags:        driftFlags{OtherCities: []string{"a (/a)"}},
			wantProceed:  true,
		},
		{
			name:          "other cities + drift (shared supervisor refused)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{OtherCities: []string{"a (/a)"}},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalSharedSupervisor,
		},
		{
			name:          "unreadable registry + drift (fails closed)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{TenantsUnknown: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalTenantsUnknown,
		},
		{
			name:          "--no-auto-restart + other cities + drift (flag named first)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{NoAutoRestart: true, OtherCities: []string{"a (/a)"}},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalNoAutoRestart,
		},
		{
			name:          "other cities + --allow-supervisor-restart + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{OtherCities: []string{"a (/a)"}, AllowSharedRestart: true},
			wantRestart:   true,
			wantBinaryBit: true,
		},
		{
			name:          "--no-auto-restart + --allow-supervisor-restart + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{NoAutoRestart: true, OtherCities: []string{"a (/a)"}, AllowSharedRestart: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalNoAutoRestart,
		},
		{
			name:          "unreadable registry + --allow-supervisor-restart + drift (still fails closed)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{TenantsUnknown: true, AllowSharedRestart: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalTenantsUnknown,
		},
		{
			name:          "other city kill-switch + --allow-supervisor-restart + drift",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{OtherCities: []string{"a (/a)"}, OtherKillSwitches: []string{"a (/a)"}, AllowSharedRestart: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalKillSwitch,
		},
		{
			name:          "--dry-run + other cities + drift (reports the refusal)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{DryRun: true, OtherCities: []string{"a (/a)"}},
			wantDryRun:    true,
			wantBinaryBit: true,
			wantRefusal:   refusalSharedSupervisor,
		},
		{
			name:          "other city config unreadable + --allow-supervisor-restart + drift (still fails closed)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{OtherCities: []string{"a (/a)"}, OtherUnreadable: []string{"a (/a): boom"}, AllowSharedRestart: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalKillSwitchUnknown,
		},
		{
			name:          "other city kill-switch + another city's config unreadable + drift (the kill switch is named)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{OtherCities: []string{"a (/a)", "b (/b)"}, OtherKillSwitches: []string{"a (/a)"}, OtherUnreadable: []string{"b (/b): boom"}, AllowSharedRestart: true},
			wantError:     true,
			wantBinaryBit: true,
			wantRefusal:   refusalKillSwitch,
		},
		{
			name:          "--dry-run + other city config unreadable + drift (reports the refusal)",
			localBuildID:  localID,
			supervisorID:  driftedID,
			flags:         driftFlags{DryRun: true, OtherCities: []string{"a (/a)"}, OtherUnreadable: []string{"a (/a): boom"}, AllowSharedRestart: true},
			wantDryRun:    true,
			wantBinaryBit: true,
			wantRefusal:   refusalKillSwitchUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sv := SupervisorStatus{BuildID: tc.supervisorID}
			got := decideDriftAction(gcBinaryIdentity{BuildID: tc.localBuildID}, sv, nil, tc.flags)
			if got.ProceedNormally != tc.wantProceed {
				t.Errorf("ProceedNormally = %v, want %v", got.ProceedNormally, tc.wantProceed)
			}
			if got.Restart != tc.wantRestart {
				t.Errorf("Restart = %v, want %v", got.Restart, tc.wantRestart)
			}
			if got.Error != tc.wantError {
				t.Errorf("Error = %v, want %v", got.Error, tc.wantError)
			}
			if got.DryRun != tc.wantDryRun {
				t.Errorf("DryRun = %v, want %v", got.DryRun, tc.wantDryRun)
			}
			if got.BinaryDrift != tc.wantBinaryBit {
				t.Errorf("BinaryDrift = %v, want %v", got.BinaryDrift, tc.wantBinaryBit)
			}
			if got.Refusal != tc.wantRefusal {
				t.Errorf("Refusal = %v, want %v", got.Refusal, tc.wantRefusal)
			}
		})
	}
}

// TestPrintSupervisorIdentity pins the operator-facing first line of
// `gc start` output. The format is the single most load-bearing UX
// piece — operators scan it for the build hash to confirm they're on
// the right binary. The wording is referenced from runbooks and log
// scrapers; if the format drifts, downstream tooling silently breaks.
func TestPrintSupervisorIdentity(t *testing.T) {
	var buf bytes.Buffer
	now := time.Now()
	printSupervisorIdentity(&buf, supervisorIdentity{
		PID:     12345,
		ExePath: "/home/op/.local/bin/gc",
		BuildID: "abc12345",
		Started: now.Add(-2 * time.Minute),
	}, now)

	out := buf.String()
	if !strings.HasPrefix(out, "Supervisor:") {
		t.Fatalf("first line must start with %q; got %q", "Supervisor:", strings.SplitN(out, "\n", 2)[0])
	}
	for _, want := range []string{"pid=12345", "exe=/home/op/.local/bin/gc", "buildID=abc12345"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q is missing token %q", out, want)
		}
	}
}

// TestPrintSupervisorIdentity_StartedHumanization confirms started=
// uses humanized durations rather than RFC3339 epochs. Operators
// prefer "2m ago" / "just now" / "1h ago" — same humanizer convention
// as the rest of gc.
func TestPrintSupervisorIdentity_StartedHumanization(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name    string
		started time.Time
		want    string
	}{
		{"just now", now, "started=just now"},
		{"two minutes", now.Add(-2 * time.Minute), "started=2m ago"},
		{"one hour", now.Add(-1 * time.Hour), "started=1h ago"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			printSupervisorIdentity(&buf, supervisorIdentity{
				PID:     1,
				ExePath: "/x",
				BuildID: "x",
				Started: tc.started,
			}, now)
			if !strings.Contains(buf.String(), tc.want) {
				t.Errorf("output %q is missing %q", buf.String(), tc.want)
			}
		})
	}
}

// TestPrintSupervisorIdentity_EmptyBuildID surfaces the missing-buildID
// fallback. Older supervisors don't expose build_id; the line still
// prints (operators still need pid/exe/started) but the buildID token
// reads "buildID=(unknown)" so it's clear why we couldn't compare.
func TestPrintSupervisorIdentity_EmptyBuildID(t *testing.T) {
	var buf bytes.Buffer
	now := time.Now()
	printSupervisorIdentity(&buf, supervisorIdentity{
		PID:     1,
		ExePath: "/x",
		BuildID: "",
		Started: now,
	}, now)
	out := buf.String()
	if !strings.Contains(out, "buildID=(unknown)") {
		t.Errorf("expected buildID=(unknown) for empty buildID; got %q", out)
	}
}

func TestPIDGoneReturnsFalseForCurrentProcess(t *testing.T) {
	pid := os.Getpid()
	if pidGone(pid) {
		t.Fatalf("pidGone(%d) = true for current live process", pid)
	}
}

// driftCheckEnv stands up the shared seams runStartDriftCheck needs:
// an httptest server serving /health with the chosen build_id, a
// GC_HOME pointed at a temp dir, and stubbed supervisorAliveHook /
// supervisorAPIBaseURLHook / supervisorSystemctlActive /
// restartHelpersHook. Production globals are saved on entry and
// restored via t.Cleanup. The returned commit string is the local
// build identity the test should compare against the supervisor's
// reported build_id.
func driftCheckEnv(t *testing.T, supervisorBuildID string) (cityPath string, restoreCommit func(string)) {
	t.Helper()

	// Isolated GC_HOME so recordDriftRestartAttempt writes into a temp
	// dir instead of the user's real ~/.gc.
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("GC_DOLT", "skip")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"status":"ok","version":"v0","build_id":%q,"uptime_sec":1,"cities_total":0,"cities_running":0}`, supervisorBuildID)
	}))
	t.Cleanup(srv.Close)

	oldAlive := supervisorAliveHook
	oldBaseURL := supervisorAPIBaseURLHook
	oldActive := supervisorSystemctlActive
	oldHelpers := restartHelpersHook
	oldReadExe := readSupervisorExePathHook
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorAPIBaseURLHook = oldBaseURL
		supervisorSystemctlActive = oldActive
		restartHelpersHook = oldHelpers
		readSupervisorExePathHook = oldReadExe
	})

	supervisorAliveHook = os.Getpid
	supervisorAPIBaseURLHook = func() (string, error) { return srv.URL, nil }
	supervisorSystemctlActive = func(string) bool { return false }
	// The fake supervisor runs this very executable, i.e. an in-place
	// upgrade: the drift restart can bring it onto the local build. A
	// supervisor from a different gc installation is refused before the
	// drift check (supervisor_binary_mismatch_test.go).
	supervisorExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	readSupervisorExePathHook = func(int) (string, error) { return supervisorExe, nil }
	restartHelpersHook = func() restartHelpers {
		return restartHelpers{
			Systemctl: func(...string) error { return nil },
			Kill:      func(int) error { return nil },
			WaitExit:  func(int) error { return nil },
			Spawn:     func(string, ...string) error { return nil },
		}
	}

	oldCommit := commit
	restoreCommit = func(local string) { commit = local }
	t.Cleanup(func() { commit = oldCommit })

	cityPath = t.TempDir()
	return cityPath, restoreCommit
}

// shrinkDriftReadyTimeout shortens the post-restart verification budget to
// 300ms so delegated drift tests whose restart never lands (or whose probe
// never verifies) fail fast instead of waiting the full production
// driftReadyTimeout — pollDelegatedRestartVerified polls until that budget
// expires before reporting the last obstacle.
func shrinkDriftReadyTimeout(t *testing.T) {
	t.Helper()
	old := driftReadyTimeout
	driftReadyTimeout = 300 * time.Millisecond
	t.Cleanup(func() { driftReadyTimeout = old })
}

// TestRunStartDriftCheck_RestartReturnsContinue pins the load-bearing
// post-restart contract: when drift triggers a successful auto-restart,
// runStartDriftCheck must return (0, true) so the caller continues into
// normal supervisor registration / start. Returning (0, false) here
// (which was the previous behavior on the success arm) left the
// requested city un-registered after the supervisor came back up.
func TestRunStartDriftCheck_RestartReturnsContinue(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id") // local commit differs → drift detected → Restart disposition

	// Make sure dry-run / no-auto-restart flags are off so the
	// decideDriftAction switch lands on Restart.
	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 {
		t.Errorf("exitCode = %d, want 0; stderr=%q", exitCode, stderr.String())
	}
	if !cont {
		t.Fatalf("cont = false on successful Restart; caller would skip city registration.\nstdout:\n%s\nstderr:\n%s",
			stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Drift detected:") {
		t.Errorf("stdout missing drift report:\n%s", stdout.String())
	}
}

// restartedSupervisorFixture models a direct drift restart whose replacement
// comes up the way runSupervisor brings it up: /health serves the new build
// from the moment the replacement is spawned, while the control socket and
// the follow-up /health probes behave as the caller scripts them. The old
// supervisor is restartedSupervisorOldPID; the caller decides when, if ever,
// the replacement answers as restartedSupervisorNewPID.
//
// socketAfterSpawn answers the n-th control-socket probe after the spawn
// (1-based); healthAfterSpawn answers whether the n-th /health request after
// the spawn succeeds (false = 503).
func restartedSupervisorFixture(t *testing.T, socketAfterSpawn func(n int32) int, healthAfterSpawn func(n int32) bool) {
	t.Helper()
	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })
	oldJustRestarted := justRestartedSupervisorPID
	t.Cleanup(func() { justRestartedSupervisorPID = oldJustRestarted })

	var spawned atomic.Bool
	var healthAfter, probesAfter atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		build := "old-build-id"
		if spawned.Load() {
			build = "new-build-id"
			if !healthAfterSpawn(healthAfter.Add(1)) {
				http.Error(w, "replacement still starting", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"status":"ok","version":"v0","build_id":%q,"uptime_sec":1,"cities_total":0,"cities_running":0}`, build)
	}))
	t.Cleanup(srv.Close)
	supervisorAPIBaseURLHook = func() (string, error) { return srv.URL, nil }
	supervisorAliveHook = func() int {
		if !spawned.Load() {
			return restartedSupervisorOldPID
		}
		return socketAfterSpawn(probesAfter.Add(1))
	}
	restartHelpersHook = func() restartHelpers {
		return restartHelpers{
			Kill:     func(int) error { return nil },
			WaitExit: func(int) error { return nil },
			Spawn: func(string, ...string) error {
				spawned.Store(true)
				return nil
			},
		}
	}
}

const (
	restartedSupervisorOldPID = 4101
	restartedSupervisorNewPID = 4102
)

// assertPostRestartIdentity checks that the re-printed Supervisor: line names
// the replacement and its new build, after the ready marker, and that the
// replacement's PID was handed to ensureNoStandaloneController.
func assertPostRestartIdentity(t *testing.T, stdout, stderr string) {
	t.Helper()
	want := fmt.Sprintf("Supervisor: pid=%d ", restartedSupervisorNewPID)
	ready := strings.Index(stdout, " ready (")
	reprint := strings.LastIndex(stdout, want)
	if ready < 0 || reprint < ready || !strings.Contains(stdout[reprint:], "buildID=new-build-id") {
		t.Fatalf("post-restart identity line missing: want %q with buildID=new-build-id after the ready marker\nstdout:\n%s\nstderr:\n%s", want, stdout, stderr)
	}
	if justRestartedSupervisorPID != restartedSupervisorNewPID {
		t.Errorf("justRestartedSupervisorPID = %d, want %d (the replacement)", justRestartedSupervisorPID, restartedSupervisorNewPID)
	}
}

// TestRunStartDriftCheck_RestartRePrintsIdentityWhenControlSocketLagsHealth
// pins the post-restart identity line against the supervisor's startup order:
// runSupervisor serves /health before it binds its control socket, so the
// first socket probe after PollReady's 2xx can find nothing listening yet (a
// real `gc supervisor run` answered its socket 3.6ms after /health on a
// loaded host, ga-ai1gn9p5). gc start must wait for the replacement to answer
// instead of silently dropping the line.
func TestRunStartDriftCheck_RestartRePrintsIdentityWhenControlSocketLagsHealth(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")
	restartedSupervisorFixture(t,
		func(n int32) int {
			if n <= 2 {
				return 0 // control socket not bound yet
			}
			return restartedSupervisorNewPID
		},
		func(int32) bool { return true })

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || !cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, true)\nstdout:\n%s\nstderr:\n%s", exitCode, cont, stdout.String(), stderr.String())
	}
	assertPostRestartIdentity(t, stdout.String(), stderr.String())
}

// TestRunStartDriftCheck_RestartRePrintsIdentityAfterTransientStatusFailure
// pins the other half of the same handoff: one failed /health read right
// after PollReady's 2xx must not drop the post-restart identity line either.
func TestRunStartDriftCheck_RestartRePrintsIdentityAfterTransientStatusFailure(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")
	restartedSupervisorFixture(t,
		func(int32) int { return restartedSupervisorNewPID },
		// Request 1 is PollReady's ping; request 2, the first identity
		// read after it, fails once.
		func(n int32) bool { return n != 2 })

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || !cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, true)\nstdout:\n%s\nstderr:\n%s", exitCode, cont, stdout.String(), stderr.String())
	}
	assertPostRestartIdentity(t, stdout.String(), stderr.String())
}

// TestRunStartDriftCheck_RestartWarnsWhenReplacementNeverAnswersSocket pins
// the bounded end of that wait: a replacement that serves /health but never
// answers on its control socket within driftReadyTimeout is reported on
// stderr, not swallowed, and the restart stays non-terminal so registration
// still runs (and reports any real breakage).
func TestRunStartDriftCheck_RestartWarnsWhenReplacementNeverAnswersSocket(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")
	shrinkDriftReadyTimeout(t)
	restartedSupervisorFixture(t,
		func(int32) int { return 0 },
		func(int32) bool { return true })

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || !cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, true)\nstdout:\n%s\nstderr:\n%s", exitCode, cont, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), fmt.Sprintf("Supervisor: pid=%d", restartedSupervisorNewPID)) {
		t.Errorf("stdout re-printed an identity the replacement never confirmed:\n%s", stdout.String())
	}
	for _, want := range []string{"warning:", "control socket", driftReadyTimeout.String()} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
		}
	}
}

// TestRunStartDriftCheck_DarwinLaunchdRestartDoesNotRequireProcExe pins the
// macOS production upgrade path: launchd owns the supervisor lifecycle, so
// binary drift restart must delegate to launchctl even though /proc/<pid>/exe
// is unavailable on Darwin.
func TestRunStartDriftCheck_DarwinLaunchdRestartDoesNotRequireProcExe(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	oldGOOS := supervisorRuntimeGOOS
	oldLaunchdActive := supervisorLaunchdActive
	oldReadExe := readSupervisorExePathHook
	oldHelpers := restartHelpersHook
	t.Cleanup(func() {
		supervisorRuntimeGOOS = oldGOOS
		supervisorLaunchdActive = oldLaunchdActive
		readSupervisorExePathHook = oldReadExe
		restartHelpersHook = oldHelpers
	})

	supervisorRuntimeGOOS = "darwin"
	supervisorLaunchdActive = func(label string) bool {
		return label == supervisorLaunchdLabel()
	}
	readSupervisorExePathHook = func(pid int) (string, error) {
		return "", fmt.Errorf("readlink /proc/%d/exe: no such file or directory", pid)
	}
	var launchctlArgs []string
	restartHelpersHook = func() restartHelpers {
		return restartHelpers{
			Launchctl: func(args ...string) error {
				launchctlArgs = append([]string(nil), args...)
				return nil
			},
			Systemctl: func(...string) error {
				t.Fatal("systemctl should not handle a Darwin launchd supervisor")
				return nil
			},
			Kill: func(int) error {
				t.Fatal("direct kill should not handle a Darwin launchd supervisor")
				return nil
			},
			WaitExit: func(int) error { return nil },
			Spawn: func(string, ...string) error {
				t.Fatal("direct spawn should not handle a Darwin launchd supervisor")
				return nil
			},
		}
	}

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0; stdout=%q stderr=%q", exitCode, stdout.String(), stderr.String())
	}
	if !cont {
		t.Fatalf("cont = false after successful launchd restart; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	wantArgs := []string{"kickstart", "-k", supervisorLaunchdServiceTarget(supervisorLaunchdLabel())}
	if len(launchctlArgs) != len(wantArgs) {
		t.Fatalf("launchctl args = %v, want %v", launchctlArgs, wantArgs)
	}
	for i := range wantArgs {
		if launchctlArgs[i] != wantArgs[i] {
			t.Fatalf("launchctl arg %d = %q, want %q; full args=%v", i, launchctlArgs[i], wantArgs[i], launchctlArgs)
		}
	}
	if strings.Contains(stderr.String(), "/proc/") {
		t.Fatalf("stderr leaked /proc restart failure despite launchd management:\n%s", stderr.String())
	}
}

// TestRunStartDriftCheck_DryRunReturnsTerminal pins the dry-run arm:
// drift is reported, the operator is told what would happen, and the
// caller exits (cont == false) so no further side effects fire.
func TestRunStartDriftCheck_DryRunReturnsTerminal(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = true, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 {
		t.Errorf("exitCode = %d, want 0 on --dry-run", exitCode)
	}
	if cont {
		t.Errorf("cont = true on --dry-run; should be terminal")
	}
	if !strings.Contains(stdout.String(), "(would auto-restart; --dry-run)") {
		t.Errorf("stdout missing dry-run suffix:\n%s", stdout.String())
	}
}

// TestRunStartDriftCheck_ErrorReturnsTerminal pins the --no-auto-restart
// arm: drift is detected, an error is printed, and the caller exits
// non-zero with cont == false.
func TestRunStartDriftCheck_ErrorReturnsTerminal(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, true
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 1 {
		t.Errorf("exitCode = %d, want 1 on --no-auto-restart drift", exitCode)
	}
	if cont {
		t.Errorf("cont = true on --no-auto-restart error; should be terminal")
	}
	if !strings.Contains(stderr.String(), "supervisor binary drift") {
		t.Errorf("stderr missing drift error:\n%s", stderr.String())
	}
}

func TestDoStartJSONAlreadyRunningSupervisorKeepsStdoutJSONOnly(t *testing.T) {
	cases := []struct {
		name              string
		localBuildID      string
		supervisorBuildID string
	}{
		{
			name:              "no drift",
			localBuildID:      "same-build-id",
			supervisorBuildID: "same-build-id",
		},
		{
			name:              "drift restart",
			localBuildID:      "new-build-id",
			supervisorBuildID: "old-build-id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_DOLT", "skip")
			t.Setenv("GC_BEADS", "file")
			cityPath, setCommit := driftCheckEnv(t, tc.supervisorBuildID)
			setCommit(tc.localBuildID)
			if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
				t.Fatalf("mkdir city .gc: %v", err)
			}
			writeCityToml(t, cityPath, "[workspace]\nname = \"test-city\"\n")

			oldDry, oldNoAR := dryRunMode, noAutoRestartMode
			dryRunMode, noAutoRestartMode = false, false
			t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

			oldRegister := registerCityWithSupervisorTestHook
			registerCityWithSupervisorTestHook = func(_ string, _ string, stdout, _ io.Writer) (bool, int) {
				if _, err := fmt.Fprintln(stdout, "Registered city 'test-city'"); err != nil {
					t.Fatalf("write registration output: %v", err)
				}
				return true, 0
			}
			t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

			var stdout, stderr bytes.Buffer
			code := doStartWithNameOverrideJSON([]string{cityPath}, false, &stdout, &stderr, "", true)
			if code != 0 {
				t.Fatalf("doStartWithNameOverrideJSON = %d; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
			}
			if strings.Contains(stdout.String(), "Supervisor:") || strings.Contains(stdout.String(), "Drift detected:") || strings.Contains(stdout.String(), "Registered city") {
				t.Fatalf("stdout contains human text in JSON mode:\n%s", stdout.String())
			}
			lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
			if len(lines) != 1 {
				t.Fatalf("stdout lines = %d, want 1 JSONL record:\n%s", len(lines), stdout.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
				t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
			}
			if payload["command"] != "start" || payload["action"] != "start" {
				t.Fatalf("payload command/action = %v/%v, want start/start\n%s", payload["command"], payload["action"], stdout.String())
			}
		})
	}
}

// TestPrintDriftReport pins the drift report wording. `Drift detected:`
// is the greppable headline; the per-component lines are how the
// operator sees what changed.
func TestPrintDriftReport(t *testing.T) {
	var buf bytes.Buffer
	printDriftReport(&buf, driftReport{
		BinaryDrift:  true,
		LocalBuildID: "abc12345",
		SupervisorID: "9e21abcd",
		PackDrifted:  []string{"packs/gastown", "packs/foo"},
	})
	out := buf.String()
	for _, want := range []string{
		"Drift detected:",
		"binary: local=abc12345 supervisor=9e21abcd",
		"pack: packs/gastown",
		"pack: packs/foo",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("drift report missing %q\nfull output:\n%s", want, out)
		}
	}
}

// TestSpawnDetachedSupervisorScrubsSessionIdentity pins the sibling of #6316:
// a `gc start` drift respawn run from an agent shell forks a Setpgid
// supervisor that outlives it and reparents to init. Carrying the agent's
// GC_SESSION_ID would make that supervisor the session's orphan-sweep target
// once the session closes. The child here is /bin/sh, not the test binary, so
// the snapshot is the environment exactly as spawnDetachedSupervisor built it.
func TestSpawnDetachedSupervisorScrubsSessionIdentity(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires /bin/sh")
	}
	t.Setenv("GC_HOME", t.TempDir())
	snapshot := filepath.Join(t.TempDir(), "supervisor.env")
	t.Setenv("GC_TEST_SUPERVISOR_ENV_SNAPSHOT", snapshot)
	t.Setenv("GC_TEST_SUPERVISOR_ENV_CONTROL", "kept")
	for _, key := range managedDoltSessionScopedEnvKeys {
		t.Setenv(key, "stamped")
	}

	if err := spawnDetachedSupervisor("/bin/sh", "-c", `env > "$GC_TEST_SUPERVISOR_ENV_SNAPSHOT.tmp" && mv "$GC_TEST_SUPERVISOR_ENV_SNAPSHOT.tmp" "$GC_TEST_SUPERVISOR_ENV_SNAPSHOT"`); err != nil {
		t.Fatalf("spawnDetachedSupervisor: %v", err)
	}
	var data []byte
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var err error
		data, err = os.ReadFile(snapshot)
		if err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("supervisor child did not write its environment: %v", err)
		case <-tick.C:
		}
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			env[key] = value
		}
	}
	for _, key := range managedDoltSessionScopedEnvKeys {
		if value, ok := env[key]; ok {
			t.Errorf("detached supervisor inherited %s=%q from the spawning session", key, value)
		}
	}
	if env["GC_TEST_SUPERVISOR_ENV_CONTROL"] != "kept" {
		t.Errorf("detached supervisor lost unrelated env; GC_TEST_SUPERVISOR_ENV_CONTROL=%q", env["GC_TEST_SUPERVISOR_ENV_CONTROL"])
	}
}

// registerOtherDriftCity registers a city named "production", other than the
// drift-check target, in the isolated GC_HOME registry and returns its path.
func registerOtherDriftCity(t *testing.T, cityToml string) string {
	t.Helper()
	dir := t.TempDir()
	if cityToml != "" {
		writeCityToml(t, dir, cityToml)
	}
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(dir, "production"); err != nil {
		t.Fatalf("registering city production: %v", err)
	}
	return dir
}

// countingRestartHelpers installs restartHelpersHook stubs that count every
// kill, spawn and systemctl call the drift restart arm makes.
func countingRestartHelpers(t *testing.T) (killed, spawned, systemctl *int) {
	t.Helper()
	var k, s, sc int
	restartHelpersHook = func() restartHelpers {
		return restartHelpers{
			Systemctl: func(...string) error { sc++; return nil },
			Launchctl: func(...string) error { sc++; return nil },
			Kill:      func(int) error { k++; return nil },
			WaitExit:  func(int) error { return nil },
			Spawn:     func(string, ...string) error { s++; return nil },
		}
	}
	return &k, &s, &sc
}

// TestRunStartDriftCheck_DoesNotCycleSupervisorServingOtherCities pins
// issue #6798: `gc start`/`gc restart` targets one city, so it must not
// kill-and-respawn the machine-wide supervisor while that supervisor is
// serving other, unrelated registered cities.
func TestRunStartDriftCheck_DoesNotCycleSupervisorServingOtherCities(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id") // binary drift between local gc and the live supervisor

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	// A production city, unrelated to the target, lives under the supervisor.
	productionCity := registerOtherDriftCity(t, "")
	killed, spawned, systemctl := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if *killed != 0 || *spawned != 0 || *systemctl != 0 {
		t.Fatalf("starting city %s cycled the shared supervisor serving unrelated city %s (kill=%d spawn=%d systemctl=%d)\nstdout:\n%s\nstderr:\n%s",
			cityPath, productionCity, *killed, *spawned, *systemctl, stdout.String(), stderr.String())
	}
	if exitCode != 1 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (1, false): the refusal must stop gc start before registration", exitCode, cont)
	}
	for _, want := range []string{"production", productionCity, "--allow-supervisor-restart", supervisorRestartGuidance()} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}
}

// TestRunStartDriftCheck_UnreadableRegistryRefusesRestart pins that the
// drift restart fails closed when the registry cannot say which other
// cities the shared supervisor serves.
func TestRunStartDriftCheck_UnreadableRegistryRefusesRestart(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	oldRegistry := newSupervisorRegistry
	newSupervisorRegistry = func() supervisorRegistry {
		return &fakeSupervisorRegistry{listErr: errors.New("registry boom")}
	}
	t.Cleanup(func() { newSupervisorRegistry = oldRegistry })
	killed, spawned, systemctl := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if *killed != 0 || *spawned != 0 || *systemctl != 0 {
		t.Fatalf("restart attempted with an unreadable registry (kill=%d spawn=%d systemctl=%d)", *killed, *spawned, *systemctl)
	}
	if exitCode != 1 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (1, false)", exitCode, cont)
	}
	if !strings.Contains(stderr.String(), "registry boom") {
		t.Errorf("stderr missing the registry error:\n%s", stderr.String())
	}
}

// TestRunStartDriftCheck_RestartsWhenTargetIsOnlyRegisteredCity pins that a
// single-city host keeps today's drift auto-restart: the target's own
// registration does not count as another city on the supervisor.
func TestRunStartDriftCheck_RestartsWhenTargetIsOnlyRegisteredCity(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityPath, "target"); err != nil {
		t.Fatalf("registering target city: %v", err)
	}
	killed, spawned, _ := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || !cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, true)\nstderr:\n%s", exitCode, cont, stderr.String())
	}
	if *killed != 1 || *spawned != 1 {
		t.Fatalf("restart calls kill=%d spawn=%d, want 1 and 1 for a single-city host", *killed, *spawned)
	}
	if !strings.Contains(stdout.String(), "Restarting supervisor (direct)...") {
		t.Errorf("stdout missing the restart line:\n%s", stdout.String())
	}
}

// TestRunStartDriftCheck_AllowSupervisorRestartRestartsSharedSupervisor pins
// that --allow-supervisor-restart lets gc start restart a drifted supervisor
// that also serves other cities, through the existing restart path.
func TestRunStartDriftCheck_AllowSupervisorRestartRestartsSharedSupervisor(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR, oldAllow := dryRunMode, noAutoRestartMode, allowSupervisorRestart
	dryRunMode, noAutoRestartMode, allowSupervisorRestart = false, false, true
	t.Cleanup(func() { dryRunMode, noAutoRestartMode, allowSupervisorRestart = oldDry, oldNoAR, oldAllow })

	registerOtherDriftCity(t, "")
	killed, spawned, _ := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || !cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, true)\nstderr:\n%s", exitCode, cont, stderr.String())
	}
	if *killed != 1 || *spawned != 1 {
		t.Fatalf("restart calls kill=%d spawn=%d, want 1 and 1 with --allow-supervisor-restart", *killed, *spawned)
	}
	// The loop guard still counts the allowed restart.
	if got := len(loadDriftRestartHistory(driftRestartHistoryPath())); got != 1 {
		t.Errorf("drift restart history entries = %d, want 1", got)
	}
}

// TestRunStartDriftCheck_OtherCityKillSwitchBlocksAllowedRestart pins that
// another city's [daemon].auto_restart_on_drift = false blocks the restart
// even with --allow-supervisor-restart: config beats every flag for every
// city the restart would cycle.
func TestRunStartDriftCheck_OtherCityKillSwitchBlocksAllowedRestart(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR, oldAllow := dryRunMode, noAutoRestartMode, allowSupervisorRestart
	dryRunMode, noAutoRestartMode, allowSupervisorRestart = false, false, true
	t.Cleanup(func() { dryRunMode, noAutoRestartMode, allowSupervisorRestart = oldDry, oldNoAR, oldAllow })

	productionCity := registerOtherDriftCity(t,
		"[workspace]\nname = \"production\"\n\n[daemon]\nauto_restart_on_drift = false\n")
	restartHelpersHook = func() restartHelpers {
		fail := func(what string) { t.Fatalf("restart helper %s called despite city production's kill switch", what) }
		return restartHelpers{
			Systemctl: func(...string) error { fail("Systemctl"); return nil },
			Launchctl: func(...string) error { fail("Launchctl"); return nil },
			Kill:      func(int) error { fail("Kill"); return nil },
			WaitExit:  func(int) error { fail("WaitExit"); return nil },
			Spawn:     func(string, ...string) error { fail("Spawn"); return nil },
		}
	}

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 1 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (1, false)\nstdout:\n%s\nstderr:\n%s", exitCode, cont, stdout.String(), stderr.String())
	}
	for _, want := range []string{"production", productionCity, "auto_restart_on_drift"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}
	if got := len(loadDriftRestartHistory(driftRestartHistoryPath())); got != 0 {
		t.Errorf("drift restart history entries = %d, want 0: a refused restart must not spend the loop-guard budget", got)
	}
}

// TestRunStartDriftCheck_DryRunReportsSharedSupervisorRefusal pins that
// --dry-run with drift and other registered cities says a real run would
// refuse, lists the cities a restart would cycle, and acts on nothing.
func TestRunStartDriftCheck_DryRunReportsSharedSupervisorRefusal(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = true, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })

	productionCity := registerOtherDriftCity(t, "")
	killed, spawned, systemctl := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, false) on --dry-run", exitCode, cont)
	}
	if *killed != 0 || *spawned != 0 || *systemctl != 0 {
		t.Fatalf("--dry-run restarted the supervisor (kill=%d spawn=%d systemctl=%d)", *killed, *spawned, *systemctl)
	}
	out := stdout.String()
	for _, want := range []string{"Drift detected:", "would refuse", "production", productionCity, "--dry-run"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "(would auto-restart; --dry-run)") {
		t.Errorf("stdout claims a real run would auto-restart:\n%s", out)
	}
}

// TestReadCityKillSwitch pins how a city's [daemon].auto_restart_on_drift
// kill switch is read: only that key is decoded, so an error elsewhere in
// the config cannot hide it; a missing city.toml sets none; a city.toml that
// exists but cannot be read or decoded is an error, never "no kill switch".
func TestReadCityKillSwitch(t *testing.T) {
	writeConfig := func(content string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { writeCityToml(t, dir, content) }
	}
	for _, tc := range []struct {
		name           string
		setup          func(t *testing.T, dir string)
		wantKillSwitch bool
		wantErr        string
	}{
		{name: "missing city directory", setup: func(t *testing.T, dir string) {
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "no city.toml", setup: func(*testing.T, string) {}},
		{name: "unset", setup: writeConfig("[workspace]\nname = \"production\"\n")},
		{name: "enabled", setup: writeConfig("[daemon]\nauto_restart_on_drift = true\n")},
		{name: "kill switch", setup: writeConfig("[daemon]\nauto_restart_on_drift = false\n"), wantKillSwitch: true},
		{name: "kill switch beside a field the config loader rejects", setup: writeConfig(killSwitchBesideRejectedFieldToml), wantKillSwitch: true},
		{name: "syntax error", setup: writeConfig(killSwitchWithSyntaxErrorToml), wantErr: "parsing"},
		{name: "kill switch of the wrong type", setup: writeConfig("[daemon]\nauto_restart_on_drift = \"no\"\n"), wantErr: "parsing"},
		{name: "city.toml is a directory", setup: func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, "city.toml"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, wantErr: "city.toml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "production")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, dir)
			got, err := readCityKillSwitch(dir)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("readCityKillSwitch = (%v, %v), want an error mentioning %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.wantKillSwitch {
				t.Fatalf("readCityKillSwitch = (%v, %v), want (%v, nil)", got, err, tc.wantKillSwitch)
			}
		})
	}
}

// killSwitchBesideRejectedFieldToml sets the kill switch in a city.toml that
// config.Load rejects for an unrelated reason: the removed [dolt].mode field.
const killSwitchBesideRejectedFieldToml = "[workspace]\nname = \"production\"\n\n[daemon]\nauto_restart_on_drift = false\n\n[dolt]\nmode = \"server\"\n"

// killSwitchWithSyntaxErrorToml sets the kill switch in a city.toml that is
// not valid TOML, as one caught mid-edit.
const killSwitchWithSyntaxErrorToml = "[workspace]\nname = \"production\"\n\n[daemon]\nauto_restart_on_drift = false\n\n[agent\n"

// TestReadDaemonAutoRestartReadsTheTargetKillSwitch pins the target city's
// own read: its kill switch is honored beside a field the config loader
// rejects, and a city.toml that cannot be decoded leaves auto-restart on.
func TestReadDaemonAutoRestartReadsTheTargetKillSwitch(t *testing.T) {
	for _, tc := range []struct {
		name, cityToml string
		want           bool
	}{
		{name: "unset", cityToml: "[workspace]\nname = \"production\"\n", want: true},
		{name: "kill switch", cityToml: "[daemon]\nauto_restart_on_drift = false\n", want: false},
		{name: "kill switch beside a field the config loader rejects", cityToml: killSwitchBesideRejectedFieldToml, want: false},
		{name: "syntax error", cityToml: killSwitchWithSyntaxErrorToml, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCityToml(t, dir, tc.cityToml)
			if got := readDaemonAutoRestart(dir); got != tc.want {
				t.Fatalf("readDaemonAutoRestart = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRunStartDriftCheck_OtherCityKillSwitchHonoredBesideRejectedField pins
// that another city's kill switch blocks the restart, even with
// --allow-supervisor-restart, when the rest of that city's city.toml fails
// the config loader (as a stricter new build may reject it).
func TestRunStartDriftCheck_OtherCityKillSwitchHonoredBesideRejectedField(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR, oldAllow := dryRunMode, noAutoRestartMode, allowSupervisorRestart
	dryRunMode, noAutoRestartMode, allowSupervisorRestart = false, false, true
	t.Cleanup(func() { dryRunMode, noAutoRestartMode, allowSupervisorRestart = oldDry, oldNoAR, oldAllow })

	productionCity := registerOtherDriftCity(t, killSwitchBesideRejectedFieldToml)
	if _, err := config.Load(fsys.OSFS{}, filepath.Join(productionCity, "city.toml")); err == nil {
		t.Fatal("fixture premise: config.Load must reject production's city.toml")
	}
	killed, spawned, systemctl := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if *killed != 0 || *spawned != 0 || *systemctl != 0 {
		t.Fatalf("restart attempted despite city production's kill switch (kill=%d spawn=%d systemctl=%d)\nstderr:\n%s", *killed, *spawned, *systemctl, stderr.String())
	}
	if exitCode != 1 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (1, false)\nstderr:\n%s", exitCode, cont, stderr.String())
	}
	for _, want := range []string{"production", productionCity, "auto_restart_on_drift = false"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}
}

// TestRunStartDriftCheck_UnreadableOtherCityConfigBlocksAllowedRestart pins
// that another city whose city.toml cannot be decoded blocks the restart
// even with --allow-supervisor-restart: whether its kill switch forbids the
// restart is unknown, so gc start refuses, naming the city and the error,
// and does not offer the flag that cannot help.
func TestRunStartDriftCheck_UnreadableOtherCityConfigBlocksAllowedRestart(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR, oldAllow := dryRunMode, noAutoRestartMode, allowSupervisorRestart
	dryRunMode, noAutoRestartMode, allowSupervisorRestart = false, false, true
	t.Cleanup(func() { dryRunMode, noAutoRestartMode, allowSupervisorRestart = oldDry, oldNoAR, oldAllow })

	productionCity := registerOtherDriftCity(t, killSwitchWithSyntaxErrorToml)
	killed, spawned, systemctl := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if *killed != 0 || *spawned != 0 || *systemctl != 0 {
		t.Fatalf("restart attempted although production's kill switch cannot be read (kill=%d spawn=%d systemctl=%d)\nstderr:\n%s", *killed, *spawned, *systemctl, stderr.String())
	}
	if exitCode != 1 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (1, false)\nstderr:\n%s", exitCode, cont, stderr.String())
	}
	for _, want := range []string{"production", filepath.Join(productionCity, "city.toml"), "parsing", "auto_restart_on_drift", supervisorRestartGuidance()} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}
	if strings.Contains(stderr.String(), "--allow-supervisor-restart") {
		t.Errorf("stderr offers --allow-supervisor-restart, which cannot allow this restart:\n%s", stderr.String())
	}
	if got := len(loadDriftRestartHistory(driftRestartHistoryPath())); got != 0 {
		t.Errorf("drift restart history entries = %d, want 0: a refused restart must not spend the loop-guard budget", got)
	}
}

// TestRunStartDriftCheck_DryRunReportsUnreadableOtherCityConfig pins that
// --dry-run says a real run would refuse because another city's kill switch
// cannot be read, and names that city.
func TestRunStartDriftCheck_DryRunReportsUnreadableOtherCityConfig(t *testing.T) {
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id")

	oldDry, oldNoAR, oldAllow := dryRunMode, noAutoRestartMode, allowSupervisorRestart
	dryRunMode, noAutoRestartMode, allowSupervisorRestart = true, false, true
	t.Cleanup(func() { dryRunMode, noAutoRestartMode, allowSupervisorRestart = oldDry, oldNoAR, oldAllow })

	productionCity := registerOtherDriftCity(t, killSwitchWithSyntaxErrorToml)
	killed, spawned, systemctl := countingRestartHelpers(t)

	var stdout, stderr bytes.Buffer
	exitCode, cont := runStartDriftCheck(cityPath, &stdout, &stderr)
	if exitCode != 0 || cont {
		t.Fatalf("runStartDriftCheck = (%d, %v), want (0, false) on --dry-run", exitCode, cont)
	}
	if *killed != 0 || *spawned != 0 || *systemctl != 0 {
		t.Fatalf("--dry-run restarted the supervisor (kill=%d spawn=%d systemctl=%d)", *killed, *spawned, *systemctl)
	}
	out := stdout.String()
	for _, want := range []string{"would refuse", "unreadable city.toml: production", filepath.Join(productionCity, "city.toml"), "--dry-run"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
}
