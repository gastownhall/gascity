package scripts_test

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// Helpers and timing-artifact types shared by the observable-test-runner tests
// (go_test_observable_test.go, unix only) and by portable scripts tests, so
// they live in a file every platform builds. The helpers that start a process
// stay in the unix-only file.

type observableTimingArtifact struct {
	Schema     int                    `json:"schema"`
	ShardID    string                 `json:"shard_id"`
	Variant    string                 `json:"variant"`
	CommitSHA  string                 `json:"commit_sha"`
	Workflow   string                 `json:"workflow"`
	RunID      string                 `json:"run_id"`
	RunAttempt string                 `json:"run_attempt"`
	Job        string                 `json:"job"`
	Runner     observableTimingRunner `json:"runner"`
	Units      []observableTimingUnit `json:"units"`
}

type observableTimingRunner struct {
	Label    string `json:"label"`
	Name     string `json:"name"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	CPUCount int    `json:"cpu_count"`
}

type observableTimingUnit struct {
	UnitID          string  `json:"unit_id"`
	Kind            string  `json:"kind"`
	Package         string  `json:"package"`
	Test            string  `json:"test"`
	Subtest         string  `json:"subtest"`
	Outcome         string  `json:"outcome"`
	DurationSeconds float64 `json:"duration_seconds"`
}

func replaceScriptEnv(env []string, key, value string) []string {
	prefix := key + "="
	result := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			result = append(result, entry)
		}
	}
	return append(result, key+"="+value)
}

func goEnvValue(t *testing.T, key string) string {
	t.Helper()
	cmd := exec.Command("go", "env", key)
	if testTmpDir := os.Getenv("TEST_TMPDIR"); testTmpDir != "" {
		env := os.Environ()
		for _, name := range []string{"HOME", "USERPROFILE"} {
			if pathWithinDir(testTmpDir, envValue(env, name)) {
				current, err := user.Current()
				if err != nil {
					t.Fatalf("resolve user home for go env: %v", err)
				}
				env = replaceScriptEnv(env, name, current.HomeDir)
			}
		}
		for _, name := range []string{"GOPATH", "GOMODCACHE"} {
			if envValueWithinDir(env, name, testTmpDir) {
				env = removeScriptEnv(env, name)
			}
		}
		cmd.Env = env
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go env %s: %v", key, err)
	}
	return strings.TrimSpace(string(out))
}

func withSharedGoModuleCache(env []string) []string {
	cache := envValue(env, "GOMODCACHE")
	testTmpDir := os.Getenv("TEST_TMPDIR")
	if cache == "" || pathWithinDir(testTmpDir, cache) {
		gopath := envValue(env, "GOPATH")
		for _, path := range filepath.SplitList(gopath) {
			if path != "" && !pathWithinDir(testTmpDir, path) {
				cache = filepath.Join(path, "pkg", "mod")
				break
			}
		}
		if cache == "" || pathWithinDir(testTmpDir, cache) {
			current, err := user.Current()
			if err == nil {
				cache = filepath.Join(current.HomeDir, "go", "pkg", "mod")
			} else {
				cache = filepath.Join(os.TempDir(), "gc-test-gomodcache")
			}
		}
	}
	return replaceScriptEnv(env, "GOMODCACHE", cache)
}

func envValue(env []string, name string) string {
	prefix := name + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

func envValueWithinDir(env []string, name, dir string) bool {
	for _, path := range filepath.SplitList(envValue(env, name)) {
		if pathWithinDir(dir, path) {
			return true
		}
	}
	return false
}

func pathWithinDir(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func removeScriptEnv(env []string, name string) []string {
	prefix := name + "="
	result := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			result = append(result, entry)
		}
	}
	return result
}
