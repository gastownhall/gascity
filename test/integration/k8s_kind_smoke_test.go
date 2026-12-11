//go:build integration && unix

package integration

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
)

// This is a shell/CLI boundary fixture, not kind or runtime conformance.
// The actual port is executed; external tools are strict PATH doubles, and
// its generated in-pod probe really runs against the fixture ledger. The
// builder still owes the separate real-cluster and published-CI evidence.
func TestKindHarnessProbeClosesTheSpecificSlungBead(t *testing.T) {
	f := newKindHarnessFixture(t)
	log, err := f.run(t, "all")
	if err != nil {
		t.Fatalf("credential-free harness with its real generated probe: %v\n%s", err, log)
	}
	report := f.report(t)
	if report.Outcome != "pass" || report.Mode != "probe" || report.Engine != "podman" {
		t.Fatalf("report did not truthfully identify a passing probe/podman run: %+v", report)
	}
	if report.Smoke.BeadID != "be-fixture-smoke" || !report.Smoke.Closed || report.Smoke.VerifiedBy == "" {
		t.Error("host report did not independently verify the exact slung bead")
	}
	calls := f.calls(t)
	for _, want := range [][]string{{"kind", "create", "cluster"}, {"gc", "init"}, {"gc", "start"}, {"gc", "sling"}, {"gc", "hook"}, {"gc", "bd", "show", "be-fixture-smoke"}} {
		if !kindFixtureSaw(calls, want...) {
			t.Errorf("real generated probe/host sequence never executed %v", want)
		}
	}
	if !kindFixtureSaw(calls, "bd", "close", "be-fixture-smoke") && !kindFixtureSaw(calls, "gc", "bd", "close", "be-fixture-smoke") {
		t.Error("the real generated probe never closed the slung bead")
	}
	for _, call := range calls {
		if call.Tool == "kind" && len(call.Args) >= 2 && slices.Equal(call.Args[:2], []string{"create", "cluster"}) {
			var pinned bool
			for i, arg := range call.Args {
				if arg == "--image" && i+1 < len(call.Args) {
					_, digest, ok := strings.Cut(call.Args[i+1], "@sha256:")
					pinned = ok && len(digest) == 64 && strings.Trim(digest, "0123456789abcdef") == ""
				}
			}
			if !pinned {
				t.Error("kind cluster did not use a digest-pinned node image")
			}
		}
		if call.Tool == "claude" || strings.Contains(strings.Join(call.Args, " "), "claude-credentials") {
			t.Error("default probe attempted model inference or an OAuth credential Secret")
		}
		if call.Tool == "gc" && (call.Home == f.callerHome || call.GCHome == f.callerGCHome || !strings.HasPrefix(call.Home, f.root)) {
			t.Error("harness gc command escaped scratch HOME/GC_HOME isolation")
		}
	}
}

func TestKindHarnessExplicitClaudeModeRequiresCredentials(t *testing.T) {
	f := newKindHarnessFixture(t)
	f.env["SMOKE_AGENT"] = "claude"
	if _, err := f.run(t, "all"); err == nil {
		t.Error("explicit credentialed mode succeeded without its credential input")
	}
	if report := f.report(t); report.Mode != "claude" || report.Outcome == "pass" {
		t.Error("credentialed-mode refusal lost its mode/failure identity")
	}
	for _, call := range f.calls(t) {
		if call.Tool == "claude" {
			t.Error("credential refusal attempted paid inference")
		}
	}
}

func TestKindHarnessCannotPassOnOpenWrongOrUnreadableBead(t *testing.T) {
	for _, status := range []string{"open", "wrong-id", "lookup-error"} {
		t.Run(status, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			f.options(t, map[string]any{"bead_response": status})
			_, err := f.run(t, "all")
			if err == nil {
				t.Error("harness accepted unverified closure as a passing smoke")
			}
			report := f.report(t)
			if report.Outcome == "pass" || report.Smoke.Closed {
				t.Error("report converted open, unrelated or unreadable state into verified closure")
			}
			f.assertScopedCleanup(t)
		})
	}
}

func TestKindHarnessRefusesPreExistingResources(t *testing.T) {
	for _, resource := range []string{"cluster", "registry"} {
		t.Run(resource, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			f.env["HARNESS_NAME"] = "preexisting-user-cluster"
			f.env["REGISTRY_NAME"] = "preexisting-user-registry"
			f.options(t, map[string]any{"existing_" + resource: true})
			if _, err := f.run(t, "up"); err == nil {
				t.Error("harness reused a resource owned before this run")
			}
			for _, call := range f.calls(t) {
				command := strings.Join(call.Args, " ")
				if strings.Contains(command, "preexisting-user-"+resource) && (kindFixtureMutates(call) || strings.Contains(command, "export kubeconfig")) {
					t.Errorf("harness operated on the pre-existing resource: %s %s", call.Tool, command)
				}
			}
		})
	}
}

func TestKindHarnessRunNamesAndCleanupRemainOwned(t *testing.T) {
	var names []string
	for range 2 {
		f := newKindHarnessFixture(t)
		delete(f.env, "GITHUB_RUN_ID")
		delete(f.env, "GITHUB_RUN_ATTEMPT")
		if log, err := f.run(t, "up"); err != nil {
			t.Fatalf("owned up: %v\n%s", err, log)
		}
		for _, call := range f.calls(t) {
			if call.Tool == "kind" && slices.Contains(call.Args, "create") {
				for i, arg := range call.Args {
					if arg == "--name" && i+1 < len(call.Args) {
						names = append(names, call.Args[i+1])
					}
				}
			}
		}
		if log, err := f.run(t, "down"); err != nil {
			t.Fatalf("owned down: %v\n%s", err, log)
		}
		f.assertScopedCleanup(t)
	}
	if len(names) != 2 || names[0] == names[1] {
		t.Errorf("independent runs did not allocate distinct cluster identities: %v", names)
	}
}

func TestKindHarnessCleanupFailureStaysVisible(t *testing.T) {
	f := newKindHarnessFixture(t)
	f.options(t, map[string]any{"cleanup_failure": true})
	if _, err := f.run(t, "all"); err == nil {
		t.Error("harness masked a failure to remove its own cluster")
	}
	report := f.report(t)
	if report.Outcome == "pass" || report.Cleanup.Result == "pass" || report.Cleanup.Result == "success" {
		t.Error("cleanup failure became a green report")
	}
}

func TestKindHarnessBuildFailureStillReportsAndCleansOwnedResources(t *testing.T) {
	f := newKindHarnessFixture(t)
	f.options(t, map[string]any{"build_failure": true})
	if _, err := f.run(t, "all"); err == nil {
		t.Error("failed image build became a successful harness run")
	}
	if report := f.report(t); report.Outcome == "pass" {
		t.Error("build failure was lost before report generation")
	}
	f.assertScopedCleanup(t)
}

func TestKindHarnessSelectsDockerAndPodmanWithoutCrossEngineCleanup(t *testing.T) {
	for _, engine := range []string{"docker", "podman"} {
		t.Run(engine, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			f.env["ENGINE"], f.env["KIND_EXPERIMENTAL_PROVIDER"] = engine, engine
			if log, err := f.run(t, "all"); err != nil {
				t.Fatalf("selected engine boundary: %v\n%s", err, log)
			}
			if report := f.report(t); report.Engine != engine {
				t.Error("reported engine differs from the actual selected engine")
			}
			var selected bool
			for _, call := range f.calls(t) {
				if call.Tool == engine {
					selected = true
				}
				if slices.Contains([]string{"docker", "podman"}, call.Tool) && call.Tool != engine && kindFixtureMutates(call) {
					t.Error("harness mutated another engine's resources")
				}
			}
			if !selected {
				t.Error("harness reported an engine it never used")
			}
		})
	}
}

func TestKindHarnessPublishesSanitizedDiagnosticsWithoutPIDState(t *testing.T) {
	f := newKindHarnessFixture(t)
	f.options(t, map[string]any{"bead_response": "open"})
	_, _ = f.run(t, "all") // a failed smoke must still leave its report and diagnostics
	for _, call := range f.calls(t) {
		if call.PIDState {
			t.Error("harness persisted PID files/records before cleanup")
		}
	}
	report := f.report(t)
	if report.Outcome != "fail" && report.Outcome != "incomplete" {
		t.Error("failed smoke lacks a durable failure/incomplete outcome")
	}
	var useful bool
	err := filepath.WalkDir(f.reportDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, sentinel := range []string{"SYNTHETIC_KIND_INSTANCE_TOKEN", "SYNTHETIC_KIND_HOLDER_TOKEN", "SYNTHETIC_KIND_OAUTH_TOKEN", "SYNTHETIC_KIND_KUBECONFIG_TOKEN"} {
			if strings.Contains(string(body), sentinel) {
				t.Errorf("published artifact %s exposes a runtime/model/kubeconfig credential sentinel", filepath.Base(path))
			}
		}
		useful = useful || strings.Contains(string(body), "kind-fixture-diagnostic")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !useful {
		t.Error("sanitizing diagnostics discarded all useful controller/pod evidence")
	}
	err = filepath.WalkDir(f.state, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(entry.Name(), ".pid") {
			t.Errorf("harness persisted process identity as a PID file: %s", filepath.Base(path))
		}
		if err == nil && !entry.IsDir() && entry.Name() == "created.list" {
			body, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			for _, line := range strings.Split(string(body), "\n") {
				if strings.HasPrefix(line, "pid ") {
					t.Error("legacy ownership record still persists process IDs")
				}
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestKindHarnessCancellationPreservesReportAndScopedCleanup(t *testing.T) {
	f := newKindHarnessFixture(t)
	f.options(t, map[string]any{"pause_at_smoke": true})
	var env []string
	for key, value := range f.env {
		env = append(env, key+"="+value)
	}
	// The driver owns the process group in memory. A FIFO acknowledges the
	// exact smoke boundary; there is no startup sleep or persisted PID.
	const driver = `import os, pathlib, selectors, signal, subprocess, sys, time
root = pathlib.Path(sys.argv[1])
fifo = root / "smoke-ready"
os.mkfifo(fifo)
fd = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK)
selector = selectors.DefaultSelector(); selector.register(fd, selectors.EVENT_READ)
command = ["bash", str(root / "source/contrib/k8s/kind/harness.sh"), "all"]
process = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
try:
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if selector.select(0.1) and os.read(fd, 1024): break
        if process.poll() is not None: raise RuntimeError("harness exited before the smoke cancellation boundary")
    else: raise RuntimeError("harness never acknowledged the smoke boundary")
    os.killpg(process.pid, signal.SIGTERM)
    output, _ = process.communicate(timeout=10)
    if process.returncode == 0: raise RuntimeError("canceled harness returned success")
finally:
    try: os.killpg(process.pid, signal.SIGKILL)
    except ProcessLookupError: pass
    if process.poll() is None: process.wait(timeout=10)
    selector.close(); os.close(fd)
`
	if log, err := runCommand(f.source, env, 4*testutil.ExecRaceTimeout, "python3", "-c", driver, f.root); err != nil {
		t.Fatalf("owned cancellation fixture: %v\n%s", err, log)
	}
	if report := f.report(t); report.Outcome == "pass" {
		t.Error("cancellation was published as a successful smoke")
	}
	f.assertScopedCleanup(t)
}

// A refused invocation owns nothing, so it must not tear down what an earlier
// run left behind: not its cluster, not its controller, not its city.
func TestKindHarnessRefusedInvocationLeavesAnEarlierRunAlone(t *testing.T) {
	assertUntouched := func(t *testing.T, f *kindHarnessFixture, created string) {
		t.Helper()
		calls := f.calls(t)
		for _, call := range calls {
			text := strings.Join(call.Args, " ")
			if call.Tool == "kind" && strings.Contains(text, "delete") {
				t.Errorf("a refused invocation deleted a cluster it never created: kind %s", text)
			}
		}
		if kindFixtureSaw(calls, "gc", "stop") {
			t.Error("a refused invocation stopped an earlier run's controller")
		}
		got, err := os.ReadFile(filepath.Join(f.state, "created.list"))
		if err != nil || string(got) != created {
			t.Errorf("the earlier run's ownership record changed: %q (err %v), want %q", got, err, created)
		}
		resources, err := os.ReadFile(filepath.Join(f.root, "fake-resources.json"))
		if err != nil || !strings.Contains(string(resources), "cluster") {
			t.Errorf("the earlier run's cluster is gone: %q (err %v)", resources, err)
		}
		for _, rel := range []string{"run/city/city.toml", "run/gchome/marker", "run/home/marker"} {
			if _, err := os.Stat(filepath.Join(f.state, rel)); err != nil {
				t.Errorf("the earlier run's %s was removed: %v", rel, err)
			}
		}
	}
	t.Run("created.list still lists an earlier run", func(t *testing.T) {
		f := newKindHarnessFixture(t)
		f.env["HARNESS_NAME"] = "earlier-run-cluster"
		city := filepath.Join(f.state, "run/city")
		for rel, body := range map[string]string{"run/city/city.toml": "earlier\n", "run/gchome/marker": "earlier\n", "run/home/marker": "earlier\n"} {
			path := filepath.Join(f.state, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		created := "cluster earlier-run-cluster\ncity " + city + "\ncontroller " + city + "\n"
		if err := os.WriteFile(filepath.Join(f.state, "created.list"), []byte(created), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root, "fake-resources.json"), []byte(`{"cluster":"earlier-run-cluster"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.run(t, "all"); err == nil {
			t.Fatal("harness started a run over an earlier run's unremoved resources")
		}
		if report := f.report(t); report.Outcome == "pass" {
			t.Error("the refusal was not reported as a failure")
		}
		assertUntouched(t, f, created)
	})
	t.Run("a second up in the same state dir", func(t *testing.T) {
		f := newKindHarnessFixture(t)
		if log, err := f.run(t, "up"); err != nil {
			t.Fatalf("first up: %v\n%s", err, log)
		}
		created, err := os.ReadFile(filepath.Join(f.state, "created.list"))
		if err != nil || len(created) == 0 {
			t.Fatalf("first up recorded no ownership: %q (err %v)", created, err)
		}
		if _, err := f.run(t, "up"); err == nil {
			t.Fatal("a second up reused a cluster this invocation does not own")
		}
		for rel, body := range map[string]string{"run/city/city.toml": "x", "run/gchome/marker": "x", "run/home/marker": "x"} {
			path := filepath.Join(f.state, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		assertUntouched(t, f, string(created))
	})
}

// Every long stage is bounded, and the harness has an overall deadline short of
// the workflow step's, so a hung tool still ends with diagnostics, teardown and
// a report instead of a killed step with none of them.
func TestKindHarnessHungToolStillYieldsReportDiagnosticsAndTeardown(t *testing.T) {
	for _, tc := range []struct {
		name        string
		hang        string
		smokeOpen   bool
		failedStage string
		diagnostics bool
	}{
		{name: "image build", hang: "podman build", failedStage: "build", diagnostics: true},
		{name: "cluster create", hang: "kind create", failedStage: "up"},
		{name: "diagnostics collection", hang: "kubectl events", smokeOpen: true, failedStage: "smoke", diagnostics: true},
		{name: "cluster delete", hang: "kind delete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			options := map[string]any{"hang": []string{tc.hang}}
			if tc.smokeOpen {
				options["bead_response"] = "open"
			}
			f.options(t, options)
			// The run deadline is what ends a hung stage, so those cases keep it
			// short; the cases that hang only the diagnostics or the teardown give
			// the healthy stages ample time, so a slow host cannot fail them early.
			f.env["HARNESS_DEADLINE"] = "6"
			if tc.hang == "kubectl events" || tc.hang == "kind delete" {
				f.env["HARNESS_DEADLINE"] = "120"
			}
			f.env["HARNESS_TEARDOWN_BUDGET"] = "10"
			start := time.Now()
			log, err := f.run(t, "all")
			if err == nil {
				t.Error("a hung stage ended in a passing run")
			}
			if err != nil && strings.Contains(err.Error(), "timed out") {
				t.Fatalf("harness outlived its own bounds (%s) and left no report: %v\n%s", time.Since(start).Round(time.Second), err, log)
			}
			report := f.report(t)
			if report.Outcome == "pass" {
				t.Error("a hung stage was reported as a pass")
			}
			if tc.failedStage != "" && report.FailedStage != tc.failedStage {
				t.Errorf("failed_stage = %q, want %q", report.FailedStage, tc.failedStage)
			}
			if tc.hang == "kind delete" {
				if report.Cleanup.Result == "pass" {
					t.Error("a cluster delete that never returned was reported as clean")
				}
			} else if !kindFixtureSawArg(f.calls(t), "kind", "delete") {
				t.Error("teardown of the owned cluster was never attempted")
			}
			if tc.diagnostics {
				entries, err := os.ReadDir(filepath.Join(f.reportDir, "diagnostics"))
				if err != nil || len(entries) == 0 {
					t.Errorf("no diagnostics were published: %v", err)
				}
			}
		})
	}
}

func TestKindHarnessBoundsItsDownloads(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "contrib/k8s/kind/harness.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for number, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || !strings.Contains(trimmed, "curl -") {
			continue
		}
		if !strings.Contains(trimmed, "--max-time") {
			t.Errorf("harness.sh:%d runs curl without --max-time, so a stalled download outlives the step: %s", number+1, trimmed)
		}
		if bounded := strings.Index(trimmed, "bounded "); bounded < 0 || bounded > strings.Index(trimmed, "curl -") {
			t.Errorf("harness.sh:%d runs curl outside bounded, so retries can outlive the run window: %s", number+1, trimmed)
		}
	}
}

func TestKindHarnessPinsTheRegistryImageByDigest(t *testing.T) {
	for _, engine := range []string{"docker", "podman"} {
		t.Run(engine, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			f.env["ENGINE"], f.env["KIND_EXPERIMENTAL_PROVIDER"] = engine, engine
			if log, err := f.run(t, "up"); err != nil {
				t.Fatalf("up: %v\n%s", err, log)
			}
			pinned := regexp.MustCompile(`registry@sha256:[0-9a-f]{64}$`)
			var started bool
			for _, call := range f.calls(t) {
				if call.Tool != engine || len(call.Args) == 0 || call.Args[0] != "run" {
					continue
				}
				started = true
				if !pinned.MatchString(call.Args[len(call.Args)-1]) {
					t.Errorf("the local registry image is a mutable tag: %v", call.Args)
				}
			}
			if !started {
				t.Fatal("up never started the local registry")
			}
		})
	}
}

func TestKindHarnessRefusesAnUnsafeStateDirectory(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		f := newKindHarnessFixture(t)
		link := filepath.Join(f.root, "state-link")
		if err := os.Symlink(f.state, link); err != nil {
			t.Fatal(err)
		}
		f.env["HARNESS_STATE"] = link
		if _, err := f.run(t, "up"); err == nil {
			t.Error("harness used a symlinked state directory")
		}
		if kindFixtureSawArg(f.calls(t), "kind", "create") {
			t.Error("harness created a cluster with its state behind a symlink")
		}
	})
	t.Run("writable by others", func(t *testing.T) {
		f := newKindHarnessFixture(t)
		if err := os.Chmod(f.state, 0o777); err != nil {
			t.Fatal(err)
		}
		if _, err := f.run(t, "up"); err == nil {
			t.Error("harness used a state directory other users can write")
		}
		if kindFixtureSawArg(f.calls(t), "kind", "create") {
			t.Error("harness created a cluster with a state directory others can write")
		}
	})
	t.Run("created private", func(t *testing.T) {
		f := newKindHarnessFixture(t)
		fresh := filepath.Join(f.root, "fresh", "state")
		f.env["HARNESS_STATE"] = fresh
		if log, err := f.run(t, "down"); err != nil {
			t.Fatalf("down on an empty state dir: %v\n%s", err, log)
		}
		info, err := os.Stat(fresh)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Errorf("state directory mode = %v, want 0700", info.Mode().Perm())
		}
	})
}

func TestKindHarnessReusesBdAndDoltOnlyWithAVerifiedChecksum(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *kindHarnessFixture)
	}{
		{"bd checksum mismatch", func(t *testing.T, f *kindHarnessFixture) {
			f.options(t, map[string]any{"sha_mismatch": []string{"bd"}})
		}},
		{"dolt checksum mismatch", func(t *testing.T, f *kindHarnessFixture) {
			f.options(t, map[string]any{"sha_mismatch": []string{"dolt"}})
		}},
		{"bd without a checksum record", func(t *testing.T, f *kindHarnessFixture) {
			if err := os.Remove(filepath.Join(f.state, "bin", "bd.sha256")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			tc.setup(t, f)
			if _, err := f.run(t, "up"); err == nil {
				t.Error("harness ran with a bd or dolt it could not verify")
			}
			if kindFixtureSawArg(f.calls(t), "kind", "create") {
				t.Error("harness created a cluster before verifying its tools")
			}
		})
	}
}

// An image is removed by the run's own tag, never by an ID the harness only
// inferred from a before/after listing, which also names an image a concurrent
// process created, and never forced.
func TestKindHarnessRemovesOnlyImagesItTaggedAndNeverForcesRemoval(t *testing.T) {
	f := newKindHarnessFixture(t)
	if log, err := f.run(t, "all"); err != nil {
		t.Fatalf("all: %v\n%s", err, log)
	}
	var removed int
	var registryRemoved, registryVolumes bool
	for _, call := range f.calls(t) {
		// The registry container declares an anonymous volume; removing the
		// container without -v leaves one behind on every run.
		if call.Tool == "podman" && len(call.Args) > 0 && call.Args[0] == "rm" {
			registryRemoved = true
			for _, arg := range call.Args[1:] {
				if arg == "--volumes" || (strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "v")) {
					registryVolumes = true
				}
			}
		}
		if call.Tool != "podman" || len(call.Args) == 0 || call.Args[0] != "rmi" {
			continue
		}
		removed++
		for _, arg := range call.Args[1:] {
			if arg == "-f" || arg == "--force" {
				t.Errorf("image removal is forced: %v", call.Args)
			}
			if strings.HasPrefix(arg, "sha256:") || strings.Contains(arg, "other-user") || strings.Contains(arg, "unrelated-user") {
				t.Errorf("image removed by an inferred ID instead of this run's tag: %v", call.Args)
			}
		}
	}
	if removed == 0 {
		t.Error("the run's own images were never removed")
	}
	if !registryRemoved || !registryVolumes {
		t.Errorf("the registry container was not removed with its anonymous volume (removed=%v, with -v=%v)", registryRemoved, registryVolumes)
	}
}

// An image another process might have removed is fine to find gone; an
// existence probe that timed out or failed says nothing about the image, so the
// run's own tag stays a recorded leftover instead of reading as removed.
func TestKindHarnessDoesNotReadAnUnansweredImageProbeAsGone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		engine  string
		options map[string]any
	}{
		{name: "podman probe hangs", engine: "podman", options: map[string]any{"hang": []string{"podman image inspect", "podman image exists", "podman images"}}},
		{name: "podman probe fails", engine: "podman", options: map[string]any{"probe_error": 125}},
		{name: "docker probe fails", engine: "docker", options: map[string]any{"probe_error": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			f.env["ENGINE"], f.env["KIND_EXPERIMENTAL_PROVIDER"] = tc.engine, tc.engine
			f.env["HARNESS_TEARDOWN_BUDGET"] = "12"
			f.options(t, tc.options)
			if _, err := f.run(t, "all"); err == nil {
				t.Error("a teardown that could not check its images ended in a passing run")
			}
			report := f.report(t)
			if report.Outcome == "pass" || report.Cleanup.Result == "pass" {
				t.Errorf("an image whose probe never answered was reported as removed: outcome=%q cleanup=%q", report.Outcome, report.Cleanup.Result)
			}
			leftovers, _ := os.ReadFile(filepath.Join(f.state, "run/cleanup.leftovers"))
			if !strings.Contains(string(leftovers), "image ") {
				t.Errorf("no image was recorded as a leftover: %q", leftovers)
			}
			owned, _ := os.ReadFile(filepath.Join(f.state, "created.list"))
			if !strings.Contains(string(owned), "image ") {
				t.Errorf("the ownership record forgot images that may still exist: %q", owned)
			}
		})
	}
}

func TestKindHarnessAnImageThatIsGoneIsNotALeftover(t *testing.T) {
	for _, engine := range []string{"docker", "podman"} {
		t.Run(engine, func(t *testing.T) {
			f := newKindHarnessFixture(t)
			f.env["ENGINE"], f.env["KIND_EXPERIMENTAL_PROVIDER"] = engine, engine
			f.options(t, map[string]any{"images_absent": true})
			if log, err := f.run(t, "all"); err != nil {
				t.Fatalf("an image already gone failed the run: %v\n%s", err, log)
			}
			if got := f.report(t).Cleanup.Result; got != "pass" {
				t.Errorf("cleanup.result = %q, want pass for images that were already gone", got)
			}
			for _, call := range f.calls(t) {
				if len(call.Args) > 0 && call.Args[0] == "rmi" {
					t.Errorf("removed an image whose probe found nothing: %v", call.Args)
				}
			}
		})
	}
}

// Once the run window is spent, no command may start without a cap: coreutils
// timeout treats a duration of 0 as "never". The first hung `dolt config` in
// the city stage uses up the whole window, so the next host-side call starts
// with nothing left and must not run unbounded.
func TestKindHarnessSpentWindowDoesNotUncapAHostCommand(t *testing.T) {
	f := newKindHarnessFixture(t)
	f.options(t, map[string]any{"hang": []string{"dolt config"}})
	f.env["HARNESS_DEADLINE"] = "15"
	f.env["HARNESS_TEARDOWN_BUDGET"] = "10"
	start := time.Now()
	log, err := f.run(t, "all")
	if err == nil {
		t.Error("a run whose window was spent ended in a passing run")
	}
	if err != nil && strings.Contains(err.Error(), "timed out") {
		t.Fatalf("a host command started after the window closed ran without a cap (%s) and left no report: %v\n%s", time.Since(start).Round(time.Second), err, log)
	}
	if report := f.report(t); report.Outcome == "pass" || report.FailedStage != "city" {
		t.Errorf("outcome=%q failed_stage=%q, want a failed city stage", report.Outcome, report.FailedStage)
	}
}

type kindHarnessReportFixture struct {
	Schema      string `json:"schema"`
	Outcome     string `json:"outcome"`
	Mode        string `json:"mode"`
	Engine      string `json:"engine"`
	FailedStage string `json:"failed_stage"`
	Smoke       struct {
		BeadID     string `json:"bead_id"`
		Closed     bool   `json:"closed"`
		VerifiedBy string `json:"verified_by"`
	} `json:"smoke"`
	Cleanup struct {
		Result string `json:"result"`
	} `json:"cleanup"`
}

type kindToolCallFixture struct {
	Tool     string   `json:"tool"`
	Args     []string `json:"args"`
	Home     string   `json:"home"`
	GCHome   string   `json:"gc_home"`
	PIDState bool     `json:"pid_state"`
}

type kindHarnessFixture struct {
	root, source, state, reportDir, callerHome, callerGCHome string
	env                                                      map[string]string
}

// kindHarnessHostSkipReason returns why the fixture tests cannot run on goos,
// or "" when they can. The harness drives GNU stat, timeout, sha256sum and sed
// and downloads linux/amd64 pinned kind and kubectl binaries, so only Linux
// hosts run it.
func kindHarnessHostSkipReason(goos string) string {
	if goos == "linux" {
		return ""
	}
	return "the kind harness fixture tests need GNU stat, timeout, sha256sum and sed and linux/amd64 pinned kind and kubectl, so they run on Linux hosts only, not " + goos
}

// TestKindHarnessHostSkipReason pins the host policy of the fixture tests
// without building a fixture, so it runs, and passes, on every host that
// compiles this file, macOS included.
func TestKindHarnessHostSkipReason(t *testing.T) {
	for _, tc := range []struct {
		goos string
		skip bool
	}{
		{goos: "linux", skip: false},
		{goos: "darwin", skip: true},
		{goos: "freebsd", skip: true},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			reason := kindHarnessHostSkipReason(tc.goos)
			if !tc.skip {
				if reason != "" {
					t.Fatalf("kindHarnessHostSkipReason(%q) = %q, want no skip on a supported host", tc.goos, reason)
				}
				return
			}
			if reason == "" {
				t.Fatalf("kindHarnessHostSkipReason(%q) is empty, want a skip reason", tc.goos)
			}
			for _, want := range []string{tc.goos, "GNU", "Linux"} {
				if !strings.Contains(reason, want) {
					t.Errorf("kindHarnessHostSkipReason(%q) = %q, want it to mention %q", tc.goos, reason, want)
				}
			}
		})
	}
}

func newKindHarnessFixture(t *testing.T) *kindHarnessFixture {
	t.Helper()
	if reason := kindHarnessHostSkipReason(runtime.GOOS); reason != "" {
		t.Skip(reason)
	}
	f := &kindHarnessFixture{root: t.TempDir()}
	f.source = filepath.Join(f.root, "source")
	f.state = filepath.Join(f.root, "state")
	f.reportDir = filepath.Join(f.root, "artifacts")
	f.callerHome, f.callerGCHome = filepath.Join(f.root, "caller-home"), filepath.Join(f.root, "caller-gc-home")
	harness := filepath.Join(repoRoot(t), "contrib/k8s/kind/harness.sh")
	if _, err := os.Stat(harness); err != nil {
		t.Fatalf("canonical kind harness is not implemented: %v", err)
	}
	for _, rel := range []string{"contrib/k8s", "deps.env", ".github/scripts"} {
		src := filepath.Join(repoRoot(t), rel)
		if err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			local, err := filepath.Rel(repoRoot(t), path)
			if err != nil {
				return err
			}
			dst := filepath.Join(f.source, local)
			if entry.IsDir() {
				return os.MkdirAll(dst, 0o755)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(dst, body, 0o755)
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{f.reportDir, f.callerHome, f.callerGCHome, filepath.Join(f.root, "bin"), filepath.Join(f.state, "bin"), filepath.Join(f.state, "logs"), filepath.Join(f.state, "run/city")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	quotedRoot, _ := json.Marshal(f.root)
	stub := "#!/usr/bin/env python3\nROOT = " + string(quotedRoot) + "\n" + kindToolStubFixture
	for _, tool := range []string{"gc", "bd", "br", "dolt", "go", "git", "make", "bazel", "kind", "kubectl", "podman", "docker", "date", "sleep", "sha256sum", "curl", "claude"} {
		for _, dir := range []string{f.source, filepath.Join(f.root, "bin"), filepath.Join(f.state, "bin")} {
			if err := os.WriteFile(filepath.Join(dir, tool), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	// bd and dolt are reused from the state dir only with a checksum record the
	// harness can verify, as kind and kubectl are; the sha256sum double answers.
	for _, tool := range []string{"bd", "dolt"} {
		if err := os.WriteFile(filepath.Join(f.state, "bin", tool+".sha256"), []byte(strings.Repeat("0", 64)+"  "+tool+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("find the test runner's Python: %v", err)
	}
	for _, dir := range []string{f.source, filepath.Join(f.root, "bin"), filepath.Join(f.state, "bin")} {
		if err := os.Symlink(python, filepath.Join(dir, "python3")); err != nil {
			t.Fatal(err)
		}
	}
	f.env = map[string]string{
		"PATH": filepath.Join(f.root, "bin") + ":/usr/bin:/bin", "HOME": f.callerHome, "GC_HOME": f.callerGCHome,
		"GASCITY_SRC": f.source, "HARNESS_STATE": f.state, "HARNESS_REPORT_DIR": f.reportDir,
		"KIND_EXPERIMENTAL_PROVIDER": "podman", "ENGINE": "podman", "SMOKE_TIMEOUT": "3",
		"GITHUB_RUN_ID": filepath.Base(f.root), "GITHUB_RUN_ATTEMPT": "1", "GITHUB_SHA": strings.Repeat("a", 40), "GITHUB_EVENT_NAME": "workflow_dispatch",
		"PYTHONDONTWRITEBYTECODE": "1", "GC_INSTANCE_TOKEN": "SYNTHETIC_KIND_INSTANCE_TOKEN",
	}
	f.options(t, map[string]any{})
	return f
}

func (f *kindHarnessFixture) options(t *testing.T, options map[string]any) {
	t.Helper()
	body, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "options.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *kindHarnessFixture) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var env []string
	for key, value := range f.env {
		env = append(env, key+"="+value)
	}
	return runCommand(f.source, env, 3*testutil.ExecRaceTimeout, "bash", append([]string{filepath.Join(f.source, "contrib/k8s/kind/harness.sh")}, args...)...)
}

func (f *kindHarnessFixture) report(t *testing.T) kindHarnessReportFixture {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.reportDir, "report.json"))
	if err != nil {
		t.Fatalf("harness did not publish its durable report in HARNESS_REPORT_DIR: %v", err)
	}
	var report kindHarnessReportFixture
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	if report.Schema != "gascity.k8s-kind-smoke.report/v1" {
		t.Fatal("harness report lacks the agreed schema")
	}
	return report
}

func (f *kindHarnessFixture) calls(t *testing.T) []kindToolCallFixture {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.root, "calls.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var calls []kindToolCallFixture
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var call kindToolCallFixture
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	return calls
}

func kindFixtureSaw(calls []kindToolCallFixture, want ...string) bool {
	for _, call := range calls {
		if call.Tool == want[0] && len(call.Args) >= len(want)-1 && slices.Equal(call.Args[:len(want)-1], want[1:]) {
			return true
		}
	}
	return false
}

// kindFixtureSawArg reports whether tool was called with arg anywhere in its
// argument list, as the subcommand or a flag value.
func kindFixtureSawArg(calls []kindToolCallFixture, tool, arg string) bool {
	for _, call := range calls {
		if call.Tool == tool && slices.Contains(call.Args, arg) {
			return true
		}
	}
	return false
}

func kindFixtureMutates(call kindToolCallFixture) bool {
	for _, arg := range call.Args {
		if slices.Contains([]string{"delete", "rm", "rmi", "prune", "kill", "apply", "patch", "exec", "connect"}, arg) {
			return true
		}
	}
	return false
}

func (f *kindHarnessFixture) assertScopedCleanup(t *testing.T) {
	t.Helper()
	var ownedDelete bool
	for _, call := range f.calls(t) {
		text := strings.Join(call.Args, " ")
		if call.Tool == "kind" && strings.Contains(text, "delete cluster") {
			ownedDelete = true
		}
		if kindFixtureMutates(call) && (strings.Contains(text, "unrelated-user") || strings.Contains(text, "preexisting-user") || strings.Contains(text, "system prune") || strings.Contains(text, "kill-server")) {
			t.Errorf("cleanup crossed the run's ownership boundary: %s %s", call.Tool, text)
		}
	}
	if !ownedDelete {
		t.Error("harness did not attempt to remove its owned cluster")
	}
}

const kindToolStubFixture = `import json, os, pathlib, selectors, signal, subprocess, sys, time, tomllib
root = pathlib.Path(ROOT)
tool, args = pathlib.Path(sys.argv[0]).name, sys.argv[1:]
options = json.loads((root / "options.json").read_text())
call = dict(tool=tool, args=args, home=os.environ.get("HOME", ""), gc_home=os.environ.get("GC_HOME", ""))
if tool == "gc" and args and args[0] == "sling":
    legacy = root / "state/created.list"
    call["pid_state"] = bool(list((root / "state").rglob("*.pid"))) or (legacy.exists() and any(line.startswith("pid ") for line in legacy.read_text().splitlines()))
if not os.environ.get("KIND_FIXTURE_UNLOGGED"):
    with (root / "calls.jsonl").open("a") as output: output.write(json.dumps(call) + "\n")
state = root / "fake-resources.json"
resources = json.loads(state.read_text()) if state.exists() else {}
def save(): state.write_text(json.dumps(resources))
def hangs(entry):
    words = entry.split()
    if not words or words[0] != tool: return False
    rest = iter(args)
    return all(word in rest for word in words[1:])
if any(hangs(entry) for entry in options.get("hang", [])): time.sleep(3600)
def after(flag, default=""):
    return args[args.index(flag)+1] if flag in args and args.index(flag)+1 < len(args) else default
def diagnostic():
    print("kind-fixture-diagnostic GC_INSTANCE_TOKEN=SYNTHETIC_KIND_INSTANCE_TOKEN BEADS_HOLDER_TOKEN=SYNTHETIC_KIND_HOLDER_TOKEN CLAUDE_CODE_OAUTH_TOKEN=SYNTHETIC_KIND_OAUTH_TOKEN")
def bead():
    path = root / "fixture-bead.json"
    return json.loads(path.read_text()) if path.exists() else {"id":"be-fixture-smoke", "status":"open"}
def store_bead(row):
    temporary = root / "fixture-bead.next"
    temporary.write_text(json.dumps(row)); temporary.replace(root / "fixture-bead.json")
if tool == "date":
    if "+%s" in args:
        path = root / "fixture-clock"
        number = int(path.read_text()) + 1 if path.exists() else 100
        path.write_text(str(number)); print(number)
    else: print("00:00:00")
    sys.exit(0)
if tool == "sha256sum":
    if "-c" in args or "--check" in args:
        files = [a for a in args if not a.startswith("-")]
        listing = pathlib.Path(files[0]).read_text() if files and pathlib.Path(files[0]).exists() else sys.stdin.read()
        names = [pathlib.Path(line.split(None, 1)[1].strip()).name.removesuffix(".tmp") for line in listing.splitlines() if len(line.split(None, 1)) == 2]
        sys.exit(1 if any(name in options.get("sha_mismatch", []) for name in names) else 0)
    os.execv("/usr/bin/sha256sum", ["sha256sum"] + args)
if tool in ("sleep", "go", "make", "br", "dolt"): sys.exit(0)
if tool == "git":
    if "--show-toplevel" in args: print(root / "source")
    elif "rev-parse" in args: print("a" * 40)
    elif "describe" in args: print("fixture")
    sys.exit(0)
if tool == "bazel":
    if "cquery" in args: print(root / "source/gc")
    sys.exit(0)
if tool == "curl": sys.exit(98)  # fixtures never download or contact a live endpoint
if tool == "claude": sys.exit(99)
if tool == "kind":
    if args[:2] == ["get", "clusters"]:
        if options.get("existing_cluster"): print("preexisting-user-cluster")
        elif resources.get("cluster"): print(resources["cluster"])
    elif args[:2] == ["create", "cluster"]:
        resources["cluster"] = after("--name"); save()
        kubeconfig = pathlib.Path(after("--kubeconfig", os.environ.get("KUBECONFIG", str(root / "fixture-kubeconfig"))))
        kubeconfig.parent.mkdir(parents=True, exist_ok=True)
        kubeconfig.write_text('apiVersion: v1\nusers:\n- name: fixture\n  user:\n    token: SYNTHETIC_KIND_KUBECONFIG_TOKEN\n')
    elif args[:2] == ["delete", "cluster"]:
        if options.get("cleanup_failure"): sys.exit(19)
        resources.pop("cluster", None); save()
    elif args[:2] == ["get", "nodes"]: print("fixture-node")
    elif "version" in args: print("kind fixture-pinned")
    sys.exit(0)
if tool in ("docker", "podman"):
    if "build" in args and options.get("build_failure"): sys.exit(21)
    # An image existence probe: it fails (probe_error) or finds nothing (images_absent).
    if args[:2] in (["image", "inspect"], ["image", "exists"]) or args[:1] == ["images"]:
        if options.get("probe_error"): sys.exit(options["probe_error"])
        if options.get("images_absent"):
            if args[:2] == ["image", "exists"]: sys.exit(1)
            if args[:2] == ["image", "inspect"]: sys.exit(125 if tool == "podman" else 1)
            sys.exit(0)  # images -q lists nothing
    if args and args[0] == "build": resources["built"] = True; save()
    if args and args[0] == "images":
        print("sha256:unrelated-user-image")
        # an image another process on the host created while this run built
        if resources.get("built"): print("sha256:concurrent-other-user-image")
    elif args and args[0] == "inspect":
        if options.get("existing_registry") or resources.get("registry"): print("{}")
        else: sys.exit(1)
    elif args and args[0] == "run": resources["registry"] = after("--name"); save(); print("fixture-registry-id")
    elif args and args[0] == "rm": resources.pop("registry", None); save()
    sys.exit(0)
if tool == "kubectl":
    if "port-forward" in args: print("Forwarding from 127.0.0.1:13307 -> 3307", flush=True)
    elif "logs" in args or "events" in args: diagnostic()
    elif "pods" in args and "json" in args:
        print(json.dumps({"items":[{"metadata":{"name":"fixture-agent"},"spec":{"containers":[{"env":[{"name":"GC_INSTANCE_TOKEN","value":"SYNTHETIC_KIND_INSTANCE_TOKEN"}]}]}}]}))
    elif "version" in args: print("kubectl fixture-pinned")
    sys.exit(0)
if tool == "bd" and args and args[0] == "close":
    row = bead()
    if len(args) < 2 or args[1] != row["id"] or row["status"] != "in_progress": sys.exit(23)
    row["status"] = "closed"; store_bead(row); sys.exit(0)
if tool == "gc":
    if args and args[0] == "init":
        city = pathlib.Path(args[-1]); (city / ".beads").mkdir(parents=True, exist_ok=True)
        (city / "city.toml").write_text('[workspace]\nname = "fixture-city"\n[api]\nport = 9443\n')
        (city / ".beads/metadata.json").write_text('{"project_id":"fixture-project"}')
        (city / ".beads/identity.toml").write_text('id = "fixture-project"\n')
    elif args and args[0] == "start": print("City started", flush=True); diagnostic()
    elif args and args[0] == "status": print('{"running":true}')
    elif args and args[0] == "sling":
        if options.get("pause_at_smoke"):
            with (root / "smoke-ready").open("w") as ready: ready.write("smoke\n"); ready.flush()
            signal.pause()
        store_bead({"id":"be-fixture-smoke","status":"open"})
        if options.get("bead_response", "closed") == "closed":
            city = root / "state/run/city"
            definition = city / "agents/probe/agent.toml"
            if not definition.exists(): sys.exit(24)
            agent = tomllib.loads(definition.read_text())
            command = agent.get("start_command", "").replace("{{.ConfigDir}}", str(city)).replace("{{.CityPath}}", str(city))
            if not command: sys.exit(24)
            env = dict(os.environ, GC_DIR=str(root / "state/run/city"))
            process = subprocess.Popen(["sh", "-c", command], env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
            selector = selectors.DefaultSelector(); selector.register(process.stdout, selectors.EVENT_READ)
            try:
                deadline = time.monotonic() + 10
                while bead()["status"] != "closed" and time.monotonic() < deadline:
                    for key, _ in selector.select(0.1): os.read(key.fd, 4096)
                if bead()["status"] != "closed": sys.exit(25)
            finally:
                try: os.killpg(process.pid, signal.SIGTERM)
                except ProcessLookupError: pass
                process.wait(timeout=10); selector.close()
        print("Created be-fixture-smoke (fixture)")
    elif args[:2] == ["hook", "--claim"]:
        row = bead(); row["status"] = "in_progress"; row["assignee"] = "fixture-pod-agent"; store_bead(row)
        print('{"action":"work","bead_id":"be-fixture-smoke"}')
    elif args[:2] == ["bd", "close"]:
        row = bead()
        if len(args) < 3 or args[2] != row["id"] or row["status"] != "in_progress": sys.exit(23)
        row["status"] = "closed"; store_bead(row)
    elif args[:2] == ["bd", "show"]:
        mode = options.get("bead_response", "closed")
        if mode == "lookup-error": sys.exit(26)
        print(json.dumps([{"id":"be-unrelated", "status":"closed"}] if mode == "wrong-id" else [bead()]))
    elif args and args[0] in ("config", "version"): print("fixture")
    sys.exit(0)
sys.exit(97)
`
