package scripts_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ga-b2duv677 round 3 (F6/F7): the M-hol driver script must read the raw
// samples Bazel leaves behind in either shape, and refuse to report a run that
// left none. These tests run the REAL contrib/k8s/kind/channel_mhol.sh with a
// fake bazel on PATH; nothing here starts a real Bazel or the real driver.

const mholRawFixture = `{"samples_per_case":3,"cases":{` +
	`"unloaded":{"samples_ms":[1,2,3],"load1":1,"nproc":8},` +
	`"saturated":{"samples_ms":[4,5,6],"load1":1,"nproc":8},` +
	`"throttled_reader":{"samples_ms":[7,8,9],"load1":1,"nproc":8}}}`

// mholScriptRun is one run of channel_mhol.sh against a scratch repo.
type mholScriptRun struct {
	rc     int
	stderr string
	record map[string]any // nil when the script wrote no record
}

// runMholScript lays out the test.outputs directory Bazel would leave (rawJSON
// as a plain file, as a zip member, or absent), puts a fake bazel on PATH, and
// runs the real script. extraEnv overrides the defaults; mode is the state
// directory's permission bits.
func runMholScript(t *testing.T, layout string, mode os.FileMode, extraEnv ...string) mholScriptRun {
	t.Helper()
	root := t.TempDir()

	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitEnv := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "seed"}} {
		if out, err := runIn(repo, gitEnv, nil, "git", args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	outputs := filepath.Join(root, "testlogs", "internal", "runtime", "boxchannel", "boxchannel_test", "test.outputs")
	if err := os.MkdirAll(outputs, 0o755); err != nil {
		t.Fatal(err)
	}
	switch layout {
	case "plain":
		if err := os.WriteFile(filepath.Join(outputs, "mhol-raw.json"), []byte(mholRawFixture), 0o644); err != nil {
			t.Fatal(err)
		}
	case "zip":
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		member, err := w.Create("mhol-raw.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write([]byte(mholRawFixture)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outputs, "outputs.zip"), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	case "none":
	default:
		t.Fatalf("unknown layout %q", layout)
	}

	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// info rejects --config=integration as the real bazel does here: .bazelrc
	// defines that config for test only (ga-az7ud0mp).
	fake := `#!/bin/sh
case "$1" in
  info)
    for arg in "$@"; do
      if [ "$arg" = "--config=integration" ]; then
        echo "ERROR: Config value 'integration' is not defined in any .rc file" >&2
        exit 2
      fi
    done
    if [ -n "${FAKE_INFO_ERROR:-}" ]; then
      echo "$FAKE_INFO_ERROR" >&2
      exit 37
    fi
    printf '%s\n' "$FAKE_TESTLOGS"
    ;;
  *) exit 0 ;;
esac
`
	writeExecutable(t, filepath.Join(bin, "bazel"), fake)

	state := filepath.Join(root, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, mode); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(repoRoot(t), "contrib/k8s/kind/channel_mhol.sh")
	env := append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GASCITY_SRC="+repo, "HARNESS_STATE="+state, "FAKE_TESTLOGS="+filepath.Join(root, "testlogs"),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	env = append(env, extraEnv...)
	var stderr bytes.Buffer
	_, err := runIn(repo, env, &stderr, "bash", script)
	run := mholScriptRun{stderr: stderr.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		run.rc = exit.ExitCode()
	default:
		t.Fatalf("run %s: %v", script, err)
	}
	if body, err := os.ReadFile(filepath.Join(state, "mhol.json")); err == nil {
		if err := json.Unmarshal(body, &run.record); err != nil {
			t.Fatalf("mhol.json is not JSON: %v\n%s", err, body)
		}
	}
	return run
}

// runIn runs one command in dir with env; stderr, when non-nil, receives the
// command's standard error, otherwise it is part of the returned output.
func runIn(dir string, env []string, stderr *bytes.Buffer, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	if stderr == nil {
		return cmd.CombinedOutput()
	}
	cmd.Stderr = stderr
	return cmd.Output()
}

func requireMholCases(t *testing.T, run mholScriptRun) {
	t.Helper()
	if run.rc != 0 {
		t.Fatalf("exit %d, want 0; stderr:\n%s", run.rc, run.stderr)
	}
	if run.record == nil {
		t.Fatalf("no mhol.json was written; stderr:\n%s", run.stderr)
	}
	cases, _ := run.record["cases"].(map[string]any)
	for _, name := range []string{"unloaded", "saturated", "throttled_reader"} {
		got, _ := cases[name].(map[string]any)
		if samples, _ := got["samples_ms"].([]any); len(samples) != 3 {
			t.Errorf("record cases[%q] has no samples: the raw samples did not reach the record: %v", name, run.record)
		}
	}
	if run.record["samples_per_case"] != float64(3) {
		t.Errorf("samples_per_case = %v, want 3", run.record["samples_per_case"])
	}
}

// F6: Bazel leaves the raw samples as a plain test.outputs/mhol-raw.json unless
// --zip_undeclared_test_outputs is set. The script read only outputs.zip, so at
// default flags it exited 0 with an empty record.
func TestKindChannelMholScriptReadsRawSamplesFromEitherBazelOutputShape(t *testing.T) {
	for _, layout := range []string{"plain", "zip"} {
		t.Run(layout, func(t *testing.T) {
			requireMholCases(t, runMholScript(t, layout, 0o700))
		})
	}
}

// AC3-E1: a run that left no raw samples is an error, never a record.
func TestKindChannelMholScriptFailsWhenBazelLeftNoRawSamples(t *testing.T) {
	run := runMholScript(t, "none", 0o700)
	if run.rc == 0 {
		t.Errorf("exit 0 with no raw samples; stderr:\n%s", run.stderr)
	}
	if !strings.Contains(run.stderr, "mhol-raw.json") {
		t.Errorf("stderr does not name the missing mhol-raw.json:\n%s", run.stderr)
	}
	if run.record != nil {
		t.Errorf("a record was written for a run with no samples: %v", run.record)
	}
}

// ga-az7ud0mp: a failed bazel info shows bazel's own message and writes no
// record, even though the raw samples are there to read.
func TestKindChannelMholScriptFailsWhenBazelInfoFails(t *testing.T) {
	const message = "ERROR: fake bazel info failure"
	run := runMholScript(t, "plain", 0o700, "FAKE_INFO_ERROR="+message)
	if run.rc == 0 {
		t.Errorf("exit 0 after a failed bazel info; stderr:\n%s", run.stderr)
	}
	if !strings.Contains(run.stderr, message) {
		t.Errorf("stderr does not show bazel's message:\n%s", run.stderr)
	}
	if run.record != nil {
		t.Errorf("a record was written after a failed bazel info: %v", run.record)
	}
}

// The two guards the script already has stay pinned: a target other than 50 ms
// and a state directory others can write are refused before anything runs.
func TestKindChannelMholScriptRefusesAnotherTargetAndAnUnsafeStateDirectory(t *testing.T) {
	run := runMholScript(t, "plain", 0o700, "MHOL_TARGET_MS=60")
	if run.rc != 2 || !strings.Contains(run.stderr, "fixed at 50 ms") || run.record != nil {
		t.Errorf("MHOL_TARGET_MS=60: rc=%d record=%v stderr:\n%s", run.rc, run.record, run.stderr)
	}
	run = runMholScript(t, "plain", 0o770)
	if run.rc != 2 || !strings.Contains(run.stderr, "private directory") || run.record != nil {
		t.Errorf("group-writable state dir: rc=%d record=%v stderr:\n%s", run.rc, run.record, run.stderr)
	}
}

// F7: the harness copies mhol.json into the run when the smoke stage closes, so
// a record written after smoke is never read. The docs must say "smoke".
func TestKindChannelMholDocsPlaceTheDriverBeforeTheSmokeStage(t *testing.T) {
	for _, rel := range []string{"contrib/k8s/kind/README.md", "contrib/k8s/kind/channel_mhol.sh"} {
		body, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(body)), " ")
		if strings.Contains(text, "before the harness's `report` stage") || strings.Contains(text, "before the `report` stage") {
			t.Errorf("%s still says to run the driver before the report stage", rel)
		}
		if !strings.Contains(text, "before the smoke stage") {
			t.Errorf("%s does not say to run the driver before the smoke stage", rel)
		}
	}
}
