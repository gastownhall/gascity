package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

func jsonUnmarshalString(s string, v interface{}) error {
	return json.Unmarshal([]byte(s), v)
}

type stubArchiveEnv struct {
	vars map[string]string
}

func (s stubArchiveEnv) get(key string) string { return s.vars[key] }

func initBareArchiveRepo(t *testing.T, dir string, withOrigin bool) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if withOrigin {
		if out, err := exec.Command("git", "-C", dir, "remote", "add", "origin", "https://example.invalid/archive.git").CombinedOutput(); err != nil {
			t.Fatalf("git remote add: %v\n%s", err, out)
		}
	}
}

func writeArchiveState(t *testing.T, stateDir, body string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	path := filepath.Join(stateDir, "jsonl-export-state.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func runJsonlArchiveCheck(t *testing.T, cityPath string, env map[string]string) *doctor.CheckResult {
	t.Helper()
	check := newJsonlArchiveDoctorCheck(cityPath)
	check.getenv = stubArchiveEnv{vars: env}.get
	return check.Run(&doctor.CheckContext{CityPath: cityPath})
}

func TestJsonlArchiveDoctorCheck_NoStateNoArchive(t *testing.T) {
	cityDir := t.TempDir()
	result := runJsonlArchiveCheck(t, cityDir, map[string]string{})
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "no archive activity yet") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_MalformedArchiveRepo(t *testing.T) {
	cityDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	// No .git subdir → malformed per the check.
	env := map[string]string{"GC_JSONL_ARCHIVE_REPO": archiveDir}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want Error; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "malformed (no .git)") {
		t.Fatalf("message = %q", result.Message)
	}
	if result.FixHint == "" {
		t.Fatalf("expected a fix hint on malformed archive")
	}
}

func TestJsonlArchiveDoctorCheck_LocalOnlyWarning(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, false)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "local-only mode") {
		t.Fatalf("message = %q", result.Message)
	}
	if !strings.Contains(result.FixHint, "remote add origin") {
		t.Fatalf("fix hint = %q", result.FixHint)
	}
}

func TestJsonlArchiveDoctorCheck_LocalPathOriginStillWarns(t *testing.T) {
	for _, remote := range []string{
		filepath.Join(t.TempDir(), "archive.git"),
		"file://" + filepath.Join(t.TempDir(), "archive.git"),
		"../archive.git",
	} {
		t.Run(remote, func(t *testing.T) {
			cityDir := t.TempDir()
			archiveDir := filepath.Join(cityDir, "archive")
			initBareArchiveRepo(t, archiveDir, false)
			runGit(t, archiveDir, "remote", "add", "origin", remote)

			result := runJsonlArchiveCheck(t, cityDir, map[string]string{
				"GC_JSONL_ARCHIVE_REPO": archiveDir,
			})
			if result.Status != doctor.StatusWarning {
				t.Fatalf("status = %v, want Warning; result=%#v", result.Status, result)
			}
			if !strings.Contains(result.Message, "off-box backup disabled") {
				t.Fatalf("message = %q", result.Message)
			}
		})
	}
}

func TestArchiveRemoteIsOffBox(t *testing.T) {
	for _, tc := range []struct {
		remote string
		want   bool
	}{
		{`C:\x`, false},
		{"c:/x", false},
		{"~/x", false},
		{"./x", false},
		{"FILE://x", false},
		{"/abs", false},
		{"", false},
		{"git@host:x", true},
		{"ssh://host/x", true},
		{"https://h/x", true},
	} {
		if got := archiveRemoteIsOffBox(tc.remote); got != tc.want {
			t.Errorf("archiveRemoteIsOffBox(%q) = %v, want %v", tc.remote, got, tc.want)
		}
	}
}

func TestJsonlArchiveDoctorCheck_LocalPushURLWarnsDespiteRemoteFetchURL(t *testing.T) {
	cityDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	runGit(t, archiveDir, "remote", "set-url", "--push", "origin", filepath.Join(t.TempDir(), "archive.git"))

	result := runJsonlArchiveCheck(t, cityDir, map[string]string{
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	})
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "off-box backup disabled") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_PushFailuresWinOverLocalPathOrigin(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, false)
	runGit(t, archiveDir, "remote", "add", "origin", filepath.Join(t.TempDir(), "archive.git"))
	writeArchiveState(t, stateDir, `{"consecutive_push_failures":2}`)

	result := runJsonlArchiveCheck(t, cityDir, map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	})
	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want Error; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "2 consecutive push failure") {
		t.Fatalf("message = %q", result.Message)
	}
}

// TestJsonlArchiveDoctorCheck_ArchiveHasOriginIgnoresPoisonedGitEnv proves the
// archive remote query resolves from the archive repo passed via -C even when
// git-locating environment variables point at an unrelated repository. Running
// gc doctor inside a pre-commit hook or nested worktree exports
// GIT_DIR/GIT_WORK_TREE for the parent repo; without git.SanitizedEnv() the
// leaked GIT_DIR redirects `git -C <archive> remote -v` to the poisoned repo, so
// the check would report push-mode health for the wrong repository.
func TestJsonlArchiveDoctorCheck_ArchiveHasOriginIgnoresPoisonedGitEnv(t *testing.T) {
	cityDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	// Archive repo has an origin remote → push mode.
	initBareArchiveRepo(t, archiveDir, true)

	// Unrelated repo with no origin whose git-locating env vars would make
	// archiveHasOrigin read its (empty) remote list if inherited.
	poison := t.TempDir()
	initBareArchiveRepo(t, poison, false)
	t.Setenv("GIT_DIR", filepath.Join(poison, ".git"))
	t.Setenv("GIT_WORK_TREE", poison)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(poison, ".git", "index"))

	// Real git path (no runGit stub) exercises cmd.Env = git.SanitizedEnv().
	check := newJsonlArchiveDoctorCheck(cityDir)
	hasOrigin, err := check.archiveHasOrigin(archiveDir)
	if err != nil {
		t.Fatalf("archiveHasOrigin with poisoned git env: %v", err)
	}
	if !hasOrigin {
		t.Fatalf("archiveHasOrigin = false, want true (must query archive repo via -C, not poisoned GIT_DIR)")
	}
}

func TestJsonlArchiveDoctorCheck_PushModeHealthyWithTimestamp(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, stateDir, `{"consecutive_push_failures":0,"last_push_at":"2026-05-11T12:00:00Z"}`)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "last successful push 2026-05-11T12:00:00Z") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_PushModeHealthyNoTimestamp(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, stateDir, `{}`)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "no pushes attempted yet") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_PushModeFailuresSurfaceStderr(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, stateDir, `{"consecutive_push_failures":3,"last_push_stderr":"fatal: remote rejected"}`)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want Error; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "3 consecutive push failure") {
		t.Fatalf("message = %q (missing failure count)", result.Message)
	}
	if !strings.Contains(result.Message, "fatal: remote rejected") {
		t.Fatalf("message = %q (missing stderr)", result.Message)
	}
	if !strings.Contains(result.FixHint, "verify credentials") {
		t.Fatalf("fix hint = %q", result.FixHint)
	}
}

func TestJsonlArchiveDoctorCheck_PushModeFailuresWithoutStderr(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, stateDir, `{"consecutive_push_failures":2}`)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want Error; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "2 consecutive push failure") {
		t.Fatalf("message = %q", result.Message)
	}
	if strings.Contains(result.Message, "Last stderr") {
		t.Fatalf("message %q should not include stderr when stderr is empty", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_MalformedStateTreatedAsEmpty(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, stateDir, `not-json`)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK (malformed state must not escalate); result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "no pushes attempted yet") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_StateInLegacyLocation(t *testing.T) {
	cityDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)

	// Legacy state path: <cityPath>/.gc/jsonl-export-state.json
	legacyDir := filepath.Join(cityDir, ".gc")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	legacyPath := filepath.Join(legacyDir, "jsonl-export-state.json")
	if err := os.WriteFile(legacyPath, []byte(`{"last_push_at":"2026-05-11T00:00:00Z"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	env := map[string]string{
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "2026-05-11T00:00:00Z") {
		t.Fatalf("message = %q (legacy state path ignored?)", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_StateInCoreRuntimePackLocation(t *testing.T) {
	cityDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, filepath.Join(cityDir, ".gc", "runtime", "packs", "core"), `{"last_push_at":"2026-06-09T00:00:00Z"}`)

	env := map[string]string{
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "2026-06-09T00:00:00Z") {
		t.Fatalf("message = %q (core state path ignored?)", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_StateInLegacyMaintenancePackLocation(t *testing.T) {
	cityDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, filepath.Join(cityDir, ".gc", "runtime", "packs", "maintenance"), `{"last_push_at":"2026-05-30T00:00:00Z"}`)

	env := map[string]string{
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "2026-05-30T00:00:00Z") {
		t.Fatalf("message = %q (legacy maintenance state path ignored?)", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_StateEnvOverridesRuntimePackLocations(t *testing.T) {
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	writeArchiveState(t, stateDir, `{"last_push_at":"2026-06-09T12:00:00Z"}`)
	writeArchiveState(t, filepath.Join(cityDir, ".gc", "runtime", "packs", "core"), `{"last_push_at":"2026-06-09T00:00:00Z"}`)

	env := map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	result := runJsonlArchiveCheck(t, cityDir, env)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; result=%#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "2026-06-09T12:00:00Z") {
		t.Fatalf("message = %q (GC_PACK_STATE_DIR did not win?)", result.Message)
	}
}

func TestJsonlArchiveDoctorCheck_ArchiveRepoRuntimePackPrecedence(t *testing.T) {
	for _, tt := range []struct {
		name              string
		coreExists        bool
		maintenanceExists bool
		legacyExists      bool
		want              string
	}{
		{
			name:       "core wins",
			coreExists: true,
			want:       "core",
		},
		{
			name:              "maintenance fallback",
			maintenanceExists: true,
			legacyExists:      true,
			want:              "maintenance",
		},
		{
			name:         "pre-pack fallback",
			legacyExists: true,
			want:         "legacy",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cityDir := t.TempDir()
			runtimeDir := filepath.Join(cityDir, ".gc", "runtime")
			paths := map[string]string{
				"core":        filepath.Join(runtimeDir, "packs", "core", "jsonl-archive"),
				"maintenance": filepath.Join(runtimeDir, "packs", "maintenance", "jsonl-archive"),
				"legacy":      filepath.Join(cityDir, ".gc", "jsonl-archive"),
			}
			if tt.coreExists {
				initBareArchiveRepo(t, paths["core"], true)
			}
			if tt.maintenanceExists {
				initBareArchiveRepo(t, paths["maintenance"], true)
			}
			if tt.legacyExists {
				initBareArchiveRepo(t, paths["legacy"], true)
			}

			check := newJsonlArchiveDoctorCheck(cityDir)
			check.getenv = stubArchiveEnv{vars: map[string]string{
				"GC_CITY_RUNTIME_DIR": runtimeDir,
			}}.get
			if got := check.resolveArchiveRepo(); got != paths[tt.want] {
				t.Fatalf("resolveArchiveRepo() = %q, want %q", got, paths[tt.want])
			}
		})
	}
}

func TestDoDoctorRegistersJsonlArchiveCheck(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCityToml(t, cityDir, `[workspace]
name = "demo"

[beads]
provider = "file"
`)
	writePackToml(t, cityDir, `[pack]
name = "demo"
schema = 1
`)
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, false)
	t.Setenv("GC_JSONL_ARCHIVE_REPO", archiveDir)

	prevCityFlag := cityFlag
	prevCityDoltCheck := newDoctorDoltServerCheck
	prevRigDoltCheck := newDoctorRigDoltServerCheck
	t.Cleanup(func() {
		cityFlag = prevCityFlag
		newDoctorDoltServerCheck = prevCityDoltCheck
		newDoctorRigDoltServerCheck = prevRigDoltCheck
	})
	cityFlag = cityDir
	newDoctorDoltServerCheck = func(cityPath string, _ bool) *doctor.DoltServerCheck {
		return doctor.NewDoltServerCheck(cityPath, true)
	}
	newDoctorRigDoltServerCheck = func(cityPath string, rig config.Rig, _ bool) *doctor.RigDoltServerCheck {
		return doctor.NewRigDoltServerCheck(cityPath, rig, true)
	}

	var stdout, stderr strings.Builder
	_ = doDoctor(doctorOpts{Verbose: true}, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if !strings.Contains(out, "jsonl-archive") {
		t.Fatalf("doctor output missing jsonl-archive check:\n%s", out)
	}
	if !strings.Contains(out, "local-only mode") {
		t.Fatalf("doctor output missing local-only warning:\n%s", out)
	}
}

func TestDoDoctorJSONOutputIncludesArchiveCheck(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCityToml(t, cityDir, `[workspace]
name = "demo"

[beads]
provider = "file"
`)
	writePackToml(t, cityDir, `[pack]
name = "demo"
schema = 1
`)
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, false)
	t.Setenv("GC_JSONL_ARCHIVE_REPO", archiveDir)

	prevCityFlag := cityFlag
	prevCityDoltCheck := newDoctorDoltServerCheck
	prevRigDoltCheck := newDoctorRigDoltServerCheck
	t.Cleanup(func() {
		cityFlag = prevCityFlag
		newDoctorDoltServerCheck = prevCityDoltCheck
		newDoctorRigDoltServerCheck = prevRigDoltCheck
	})
	cityFlag = cityDir
	newDoctorDoltServerCheck = func(cityPath string, _ bool) *doctor.DoltServerCheck {
		return doctor.NewDoltServerCheck(cityPath, true)
	}
	newDoctorRigDoltServerCheck = func(cityPath string, rig config.Rig, _ bool) *doctor.RigDoltServerCheck {
		return doctor.NewRigDoltServerCheck(cityPath, rig, true)
	}

	var stdout, stderr strings.Builder
	_ = doDoctor(doctorOpts{JSON: true}, &stdout, &stderr)

	out := stdout.String()
	if !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("expected JSON object, got:\n%s", out)
	}
	var decoded struct {
		Passed  int
		Warned  int
		Failed  int
		Results []struct {
			Name    string
			Status  string
			Message string
			FixHint string `json:"fix_hint"`
		}
	}
	if err := jsonUnmarshalString(out, &decoded); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v\n%s", err, out)
	}
	var found *struct {
		Name    string
		Status  string
		Message string
		FixHint string `json:"fix_hint"`
	}
	for i := range decoded.Results {
		if decoded.Results[i].Name == "jsonl-archive" {
			found = &decoded.Results[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("jsonl-archive check missing from JSON output:\n%s", out)
	}
	if found.Status != "warning" {
		t.Fatalf("jsonl-archive status = %q, want \"warning\"", found.Status)
	}
	if !strings.Contains(found.Message, "local-only mode") {
		t.Fatalf("jsonl-archive message = %q", found.Message)
	}
	if found.FixHint == "" {
		t.Fatalf("expected fix_hint in JSON result")
	}
}

func TestFormatArchivePushFailureMessage(t *testing.T) {
	tests := []struct {
		count  int
		stderr string
		want   string
	}{
		{1, "", "push mode, 1 consecutive push failure(s)"},
		{5, "  ", "push mode, 5 consecutive push failure(s)"},
		{2, "fatal: remote rejected", "push mode, 2 consecutive push failure(s). Last stderr: fatal: remote rejected"},
	}
	for _, tt := range tests {
		got := formatArchivePushFailureMessage(tt.count, tt.stderr)
		if got != tt.want {
			t.Errorf("formatArchivePushFailureMessage(%d, %q) = %q, want %q", tt.count, tt.stderr, got, tt.want)
		}
	}
}

// runJsonlArchiveCheckAt runs the check with a fixed clock so freshness
// boundaries are exact, not wall-clock dependent.
func runJsonlArchiveCheckAt(t *testing.T, cityPath string, env map[string]string, now time.Time) *doctor.CheckResult {
	t.Helper()
	check := newJsonlArchiveDoctorCheck(cityPath)
	check.getenv = stubArchiveEnv{vars: env}.get
	check.now = func() time.Time { return now }
	return check.Run(&doctor.CheckContext{CityPath: cityPath})
}

// jsonlArchiveFreshnessEnv is the healthy push-mode environment every
// freshness test starts from: an archive repo with an off-box origin and a
// state dir the test seeds.
func jsonlArchiveFreshnessEnv(t *testing.T) (cityDir, stateDir string, env map[string]string) {
	t.Helper()
	cityDir = t.TempDir()
	stateDir = t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, true)
	env = map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}
	return cityDir, stateDir, env
}

// TestJsonlArchiveDoctorCheck_FreshScopeStampsStayOK: a recent run with
// fresh per-scope stamps — including one tracked since first failure — keeps
// the push-mode result green, and a state with no scope_exports record at all
// (the pre-#8520 shape) stays green too.
func TestJsonlArchiveDoctorCheck_FreshScopeStampsStayOK(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for name, body := range map[string]string{
		"no record": `{"consecutive_push_failures":0}`,
		"fresh stamps": `{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{` +
			`"city":{"last_export_at":"2026-12-09T11:00:00Z"},` +
			`"rig:api":{"tracked_since":"2026-12-09T10:00:00Z"}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
			writeArchiveState(t, stateDir, body)
			result := runJsonlArchiveCheckAt(t, cityDir, env, now)
			if result.Status != doctor.StatusOK {
				t.Fatalf("status = %v, want OK; msg=%q details=%v", result.Status, result.Message, result.Details)
			}
			if strings.Contains(result.Message, "scope freshness") {
				t.Fatalf("message = %q, want no freshness findings", result.Message)
			}
		})
	}
}

// TestJsonlArchiveDoctorCheck_StaleCityExportWarnsInPushMode is the doctor
// half of #8520: the run itself is recent and push mode is healthy, but the
// city scope has not been archived for two weeks. That must surface as an
// advisory warning instead of a green check, while the fresh rig scope is not
// implicated.
func TestJsonlArchiveDoctorCheck_StaleCityExportWarnsInPushMode(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
	writeArchiveState(t, stateDir, `{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{`+
		`"city":{"last_export_at":"2026-11-25T11:00:00Z"},`+
		`"rig:api":{"last_export_at":"2026-12-09T11:00:00Z"}}}}`)

	result := runJsonlArchiveCheckAt(t, cityDir, env, now)
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning; msg=%q", result.Status, result.Message)
	}
	if result.Severity != doctor.SeverityAdvisory {
		t.Fatalf("severity = %v, want advisory — staleness must not gate clean-doctor dependencies", result.Severity)
	}
	if !strings.Contains(result.Message, "city") || !strings.Contains(result.Message, "not archived") {
		t.Fatalf("message = %q, want the stale city scope named", result.Message)
	}
	if !strings.Contains(result.Message, "push mode") {
		t.Fatalf("message = %q, want the push-mode status retained", result.Message)
	}
	joined := strings.Join(result.Details, "\n")
	if !strings.Contains(joined, "city") {
		t.Fatalf("details = %v, want a city finding", result.Details)
	}
	if strings.Contains(strings.ReplaceAll(joined, "city", ""), "rig:api not archived") {
		t.Fatalf("details = %v, the fresh rig scope must not be implicated", result.Details)
	}
	if !strings.Contains(result.FixHint, "gc order history jsonl-export") {
		t.Fatalf("fix hint = %q, want the order-history inspection hint", result.FixHint)
	}
}

// TestJsonlArchiveDoctorCheck_StaleScopeAddsToLocalOnlyWarning: on the
// local-only exit the staleness finding rides along instead of being
// swallowed by the earlier return.
func TestJsonlArchiveDoctorCheck_StaleScopeAddsToLocalOnlyWarning(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, false)
	writeArchiveState(t, stateDir, `{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{`+
		`"city":{"last_export_at":"2026-11-25T11:00:00Z"}}}}`)

	result := runJsonlArchiveCheckAt(t, cityDir, map[string]string{
		"GC_PACK_STATE_DIR":     stateDir,
		"GC_JSONL_ARCHIVE_REPO": archiveDir,
	}, now)
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", result.Status)
	}
	if !strings.Contains(result.Message, "local-only mode") {
		t.Fatalf("message = %q, want the local-only status retained", result.Message)
	}
	if !strings.Contains(result.Message, "not archived") {
		t.Fatalf("message = %q, want the city staleness appended", result.Message)
	}
}

// TestJsonlArchiveDoctorCheck_StaleScopeAppendsToPushFailure: an ERROR
// push-failure result keeps its status and gains the staleness finding — the
// two problems are reported together, not first-wins.
func TestJsonlArchiveDoctorCheck_StaleScopeAppendsToPushFailure(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
	writeArchiveState(t, stateDir, `{"consecutive_push_failures":2,"last_push_stderr":"fatal: rejected",`+
		`"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{`+
		`"city":{"last_export_at":"2026-11-25T11:00:00Z"}}}}`)

	result := runJsonlArchiveCheckAt(t, cityDir, env, now)
	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want Error — the push failure is the bigger problem", result.Status)
	}
	if !strings.Contains(result.Message, "consecutive push failure") {
		t.Fatalf("message = %q, want the push-failure status retained", result.Message)
	}
	if !strings.Contains(result.Message, "not archived") {
		t.Fatalf("message = %q, want the staleness finding appended", result.Message)
	}
}

// TestJsonlArchiveDoctorCheck_FreshnessBoundaryIsStrictlyBeyond24h: a stamp
// exactly 24h old is still fresh; one minute beyond is stale.
func TestJsonlArchiveDoctorCheck_FreshnessBoundaryIsStrictlyBeyond24h(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		stamp     string
		wantStale bool
	}{
		{"exactly 24h", "2026-12-08T12:00:00Z", false},
		{"24h and one minute", "2026-12-08T11:59:00Z", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
			writeArchiveState(t, stateDir, fmt.Sprintf(`{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{`+
				`"city":{"last_export_at":%q}}}}`, tc.stamp))
			result := runJsonlArchiveCheckAt(t, cityDir, env, now)
			if tc.wantStale && result.Status != doctor.StatusWarning {
				t.Fatalf("status = %v, want Warning; msg=%q", result.Status, result.Message)
			}
			if !tc.wantStale && result.Status != doctor.StatusOK {
				t.Fatalf("status = %v, want OK; msg=%q", result.Status, result.Message)
			}
		})
	}
}

// TestJsonlArchiveDoctorCheck_StaleRunSuppressesScopeWarnings: when the run
// itself is older than the threshold, one run-level finding replaces the
// per-scope noise — the scopes cannot be judged against a dead run.
func TestJsonlArchiveDoctorCheck_StaleRunSuppressesScopeWarnings(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
	writeArchiveState(t, stateDir, `{"scope_exports":{"last_run_at":"2026-12-06T11:00:00Z","scopes":{`+
		`"city":{"last_export_at":"2026-12-05T11:00:00Z"}}}}`)

	result := runJsonlArchiveCheckAt(t, cityDir, env, now)
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning; msg=%q", result.Status, result.Message)
	}
	if !strings.Contains(result.Message, "last export run") {
		t.Fatalf("message = %q, want the run-level staleness finding", result.Message)
	}
	if strings.Contains(result.Message, "city not archived") {
		t.Fatalf("message = %q, per-scope findings must be suppressed behind the stale-run finding", result.Message)
	}
}

// TestJsonlArchiveDoctorCheck_MalformedScopeExportsDiagnostic: a well-formed
// state file whose scope_exports value is not the expected record gets an
// explicit diagnostic — present-but-unreadable evidence is a finding, not
// silence.
func TestJsonlArchiveDoctorCheck_MalformedScopeExportsDiagnostic(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
	writeArchiveState(t, stateDir, `{"consecutive_push_failures":0,"scope_exports":"not-a-record"}`)

	result := runJsonlArchiveCheckAt(t, cityDir, env, now)
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning; msg=%q", result.Status, result.Message)
	}
	if !strings.Contains(result.Message, "malformed") {
		t.Fatalf("message = %q, want the malformed-record diagnostic", result.Message)
	}
}

// TestJsonlArchiveDoctorCheck_WholeFileMalformedStaysLenient keeps the
// script's own contract: it resets unreadable state to {}, so doctor does not
// promote a mangled file to findings beyond what the push view already does.
func TestJsonlArchiveDoctorCheck_WholeFileMalformedStaysLenient(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
	writeArchiveState(t, stateDir, `{"scope_exports":`)

	result := runJsonlArchiveCheckAt(t, cityDir, env, now)
	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK; msg=%q", result.Status, result.Message)
	}
	if strings.Contains(result.Message, "scope freshness") {
		t.Fatalf("message = %q, want no scope findings from an unparseable file", result.Message)
	}
}

// TestJsonlArchiveDoctorCheck_TimestampDiagnostics: missing, unparseable and
// future timestamps each produce their own diagnostic instead of being read
// as fresh or stale.
func TestJsonlArchiveDoctorCheck_TimestampDiagnostics(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{
			"missing run time",
			`{"scope_exports":{"scopes":{"city":{"last_export_at":"2026-12-09T11:00:00Z"}}}}`,
			"last_run_at",
		},
		{
			"unparseable run time",
			`{"scope_exports":{"last_run_at":"yesterday-ish","scopes":{"city":{"last_export_at":"2026-12-09T11:00:00Z"}}}}`,
			`"yesterday-ish" is not RFC3339`,
		},
		{
			"future run time",
			`{"scope_exports":{"last_run_at":"2026-12-10T12:00:00Z","scopes":{"city":{"last_export_at":"2026-12-09T11:00:00Z"}}}}`,
			"in the future",
		},
		{
			"entry without timestamps",
			`{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{"city":{}}}}`,
			"city",
		},
		{
			"unparseable scope stamp",
			`{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{"city":{"last_export_at":"once"}}}}`,
			`"once" is not RFC3339`,
		},
		{
			"future scope stamp",
			`{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{"city":{"last_export_at":"2027-01-01T00:00:00Z"}}}}`,
			"in the future",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
			writeArchiveState(t, stateDir, tc.body)
			result := runJsonlArchiveCheckAt(t, cityDir, env, now)
			if !strings.Contains(result.Message, tc.want) {
				t.Fatalf("message = %q, want it to mention %q", result.Message, tc.want)
			}
		})
	}
}

// TestJsonlArchiveDoctorCheck_TrackedSinceAgesIntoWarning: a scope that never
// exported successfully ages on its tracked_since stamp alone, so a
// permanently failing scope crosses the threshold without ever having a
// success stamp.
func TestJsonlArchiveDoctorCheck_TrackedSinceAgesIntoWarning(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cityDir, stateDir, env := jsonlArchiveFreshnessEnv(t)
	writeArchiveState(t, stateDir, `{"scope_exports":{"last_run_at":"2026-12-09T11:00:00Z","scopes":{`+
		`"city":{"tracked_since":"2026-12-07T11:00:00Z"}}}}`)

	result := runJsonlArchiveCheckAt(t, cityDir, env, now)
	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning; msg=%q", result.Status, result.Message)
	}
	if !strings.Contains(result.Message, "tracked since") {
		t.Fatalf("message = %q, want the tracked-since phrasing", result.Message)
	}
}
