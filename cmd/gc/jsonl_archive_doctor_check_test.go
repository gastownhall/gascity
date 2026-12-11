package main

import (
	"encoding/json"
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

// jsonlDoctorNow is the injected doctor clock for scope-export freshness tests.
var jsonlDoctorNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func runJsonlArchiveCheckAt(t *testing.T, cityPath string, env map[string]string, now time.Time) *doctor.CheckResult {
	t.Helper()
	check := newJsonlArchiveDoctorCheck(cityPath)
	check.getenv = stubArchiveEnv{vars: env}.get
	check.now = func() time.Time { return now }
	return check.Run(&doctor.CheckContext{CityPath: cityPath})
}

// stamp formats a time jsonl-export.sh would write: UTC RFC3339, whole seconds.
func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339) }

// jsonlArchiveMode sets up one of the check's four mode exits: the archive
// remote configuration plus the push-health state keys that select it.
type jsonlArchiveMode struct {
	name         string
	origin       string // "" for none
	pushState    string // push-health state keys, comma-terminated
	wantStatus   doctor.CheckStatus
	wantSeverity doctor.CheckSeverity
	wantText     string
	wantHint     string // "" when the mode has no hint of its own
}

func jsonlArchiveModes(t *testing.T) []jsonlArchiveMode {
	return []jsonlArchiveMode{
		{"push mode", "https://example.invalid/archive.git", `"last_push_at":"2026-05-11T12:00:00Z",`, doctor.StatusWarning, doctor.SeverityAdvisory, "push mode, last successful push 2026-05-11T12:00:00Z", ""},
		{"local-only", "", "", doctor.StatusWarning, doctor.SeverityBlocking, "local-only mode", "remote add origin"},
		{"push failures", "https://example.invalid/archive.git", `"consecutive_push_failures":2,`, doctor.StatusError, doctor.SeverityBlocking, "2 consecutive push failure(s)", "verify credentials"},
		{"local-path origin", filepath.Join(t.TempDir(), "archive.git"), "", doctor.StatusWarning, doctor.SeverityBlocking, "local-path origin configured", "remote set-url origin"},
	}
}

// setupJsonlArchiveMode builds the archive and state for mode with the given
// scope_exports JSON value ("" leaves the record absent).
func setupJsonlArchiveMode(t *testing.T, mode jsonlArchiveMode, scopeExports string) (string, map[string]string) {
	t.Helper()
	cityDir := t.TempDir()
	stateDir := t.TempDir()
	archiveDir := filepath.Join(cityDir, "archive")
	initBareArchiveRepo(t, archiveDir, false)
	if mode.origin != "" {
		runGit(t, archiveDir, "remote", "add", "origin", mode.origin)
	}
	body := "{" + mode.pushState
	if scopeExports != "" {
		body += `"scope_exports":` + scopeExports + ","
	}
	writeArchiveState(t, stateDir, strings.TrimSuffix(body, ",")+"}")
	return cityDir, map[string]string{"GC_PACK_STATE_DIR": stateDir, "GC_JSONL_ARCHIVE_REPO": archiveDir}
}

// AC-4: a recent run with a scope whose last export is 14 days old names the
// scope and its age at every mode exit, keeping each mode's own diagnostic,
// status, severity and hint, and raising a healthy push mode to an advisory
// Warning.
func TestJsonlArchiveDoctorCheck_StaleScopeExportWarnsInEveryMode(t *testing.T) {
	record := `{"last_run_at":"` + stamp(jsonlDoctorNow.Add(-15*time.Minute)) + `","scopes":{` +
		`"city":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-14*24*time.Hour)) + `"},` +
		`"rig:api":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-15*time.Minute)) + `"}}}`
	for _, mode := range jsonlArchiveModes(t) {
		t.Run(mode.name, func(t *testing.T) {
			cityDir, env := setupJsonlArchiveMode(t, mode, record)
			result := runJsonlArchiveCheckAt(t, cityDir, env, jsonlDoctorNow)

			if result.Status != mode.wantStatus || result.Severity != mode.wantSeverity {
				t.Fatalf("status/severity = %v/%v, want %v/%v; result=%#v", result.Status, result.Severity, mode.wantStatus, mode.wantSeverity, result)
			}
			const finding = `scope city: last export 336h0m0s ago, over the 24h0m0s limit`
			if !strings.Contains(result.Message, mode.wantText) || !strings.Contains(result.Message, finding) {
				t.Fatalf("message = %q, want the mode diagnostic %q and %q", result.Message, mode.wantText, finding)
			}
			if strings.Contains(result.Message, "rig:api") {
				t.Fatalf("message = %q names the fresh scope rig:api", result.Message)
			}
			if len(result.Details) != 1 || result.Details[0] != finding {
				t.Fatalf("details = %q, want exactly [%q]", result.Details, finding)
			}
			if !strings.Contains(result.FixHint, mode.wantHint) ||
				!strings.Contains(result.FixHint, `"gc events --type order.skipped --payload-match order_name=jsonl-export"`) ||
				!strings.Contains(result.FixHint, `"gc order run jsonl-export"`) ||
				strings.Contains(result.FixHint, "scope_exports key") {
				t.Fatalf("fix hint = %q, want %q plus the commands that show the skipped scopes and their errors, without the record remedy", result.FixHint, mode.wantHint)
			}
		})
	}
}

// AC-4: age is strictly over 24h to warn, a never-exported scope ages from
// tracked_since, and findings are sorted by scope.
func TestJsonlArchiveDoctorCheck_StaleScopeExportBoundaryAndTracking(t *testing.T) {
	runAt := stamp(jsonlDoctorNow.Add(-time.Minute))
	for _, tc := range []struct {
		name   string
		scopes string
		want   []string
	}{
		{"exactly 24h is within the limit", `"city":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-24*time.Hour)) + `"}`, nil},
		{
			"one second over 24h warns", `"city":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-24*time.Hour-time.Second)) + `"}`,
			[]string{"scope city: last export 24h0m0s ago, over the 24h0m0s limit"},
		},
		{
			"never exported ages from tracked_since", `"rig:new":{"tracked_since":"` + stamp(jsonlDoctorNow.Add(-30*time.Hour)) + `"}`,
			[]string{"scope rig:new: no export since tracking began 30h0m0s ago, over the 24h0m0s limit"},
		},
		{"tracked under 24h is within the limit", `"rig:new":{"tracked_since":"` + stamp(jsonlDoctorNow.Add(-23*time.Hour)) + `"}`, nil},
		{
			"findings sorted by scope", `"rig:zeta":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-48*time.Hour)) + `"},` +
				`"city":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-72*time.Hour)) + `"},` +
				`"rig:alpha":{"tracked_since":"` + stamp(jsonlDoctorNow.Add(-25*time.Hour)) + `"}`,
			[]string{
				"scope city: last export 72h0m0s ago, over the 24h0m0s limit",
				"scope rig:alpha: no export since tracking began 25h0m0s ago, over the 24h0m0s limit",
				"scope rig:zeta: last export 48h0m0s ago, over the 24h0m0s limit",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, env := setupJsonlArchiveMode(t, jsonlArchiveModes(t)[0], `{"last_run_at":"`+runAt+`","scopes":{`+tc.scopes+`}}`)
			result := runJsonlArchiveCheckAt(t, cityDir, env, jsonlDoctorNow)
			if tc.want == nil {
				if result.Status != doctor.StatusOK || len(result.Details) != 0 {
					t.Fatalf("result = %#v, want OK with no scope findings", result)
				}
				return
			}
			if result.Status != doctor.StatusWarning || result.Severity != doctor.SeverityAdvisory {
				t.Fatalf("status/severity = %v/%v, want advisory Warning; result=%#v", result.Status, result.Severity, result)
			}
			if strings.Join(result.Details, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("details = %q, want %q", result.Details, tc.want)
			}
		})
	}
}

// AC-5: fresh scopes, an absent record, or a run older than 24h add no scope
// warning at any mode exit, however old the archive's last commit or push;
// each mode's own result is unchanged.
func TestJsonlArchiveDoctorCheck_NoScopeExportWarningWithoutActiveStaleness(t *testing.T) {
	recentRun := stamp(jsonlDoctorNow.Add(-15 * time.Minute))
	for _, tc := range []struct{ name, record string }{
		{"fresh scopes", `{"last_run_at":"` + recentRun + `","scopes":{` +
			`"city":{"last_export_at":"` + recentRun + `"},` +
			`"rig:new":{"tracked_since":"` + stamp(jsonlDoctorNow.Add(-2*time.Hour)) + `"}}}`},
		{"absent record", ""},
		{"no scopes yet", `{"last_run_at":"` + recentRun + `","scopes":{}}`},
		{"run older than 24h", `{"last_run_at":"` + stamp(jsonlDoctorNow.Add(-25*time.Hour)) + `","scopes":{` +
			`"city":{"last_export_at":"` + stamp(jsonlDoctorNow.Add(-14*24*time.Hour)) + `"}}}`},
	} {
		for _, mode := range jsonlArchiveModes(t) {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				cityDir, env := setupJsonlArchiveMode(t, mode, tc.record)
				// The archive's only commit is two weeks old.
				twoWeeksAgo := stamp(jsonlDoctorNow.Add(-14 * 24 * time.Hour))
				t.Setenv("GIT_AUTHOR_DATE", twoWeeksAgo)
				t.Setenv("GIT_COMMITTER_DATE", twoWeeksAgo)
				runGit(t, env["GC_JSONL_ARCHIVE_REPO"], "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "old snapshot")
				result := runJsonlArchiveCheckAt(t, cityDir, env, jsonlDoctorNow)

				wantStatus, wantSeverity := mode.wantStatus, mode.wantSeverity
				if wantStatus == doctor.StatusWarning && wantSeverity == doctor.SeverityAdvisory {
					wantStatus, wantSeverity = doctor.StatusOK, doctor.SeverityBlocking
				}
				if result.Status != wantStatus || result.Severity != wantSeverity || len(result.Details) != 0 {
					t.Fatalf("result = %#v, want the mode's own %v/%v with no details", result, wantStatus, wantSeverity)
				}
				if !strings.Contains(result.Message, mode.wantText) || strings.Contains(result.Message, "scope") {
					t.Fatalf("message = %q, want only the mode diagnostic %q", result.Message, mode.wantText)
				}
				if strings.Contains(result.FixHint, "order.skipped") || strings.Contains(result.FixHint, "gc order run") {
					t.Fatalf("fix hint = %q gained the scope-export hint", result.FixHint)
				}
			})
		}
	}
}

// AC-5: a scope_exports record that is present but not usable is diagnosed
// explicitly rather than read as absent, while a malformed state file as a
// whole keeps its tolerated handling.
func TestJsonlArchiveDoctorCheck_MalformedScopeExportsDiagnosed(t *testing.T) {
	recentRun := stamp(jsonlDoctorNow.Add(-15 * time.Minute))
	future := stamp(jsonlDoctorNow.Add(time.Hour))
	for _, tc := range []struct{ name, record, want string }{
		{"not an object", `"yesterday"`, "scope_exports record is malformed"},
		{"null", `null`, "scope_exports record is malformed"},
		{"scope entry not an object", `{"last_run_at":"` + recentRun + `","scopes":{"city":"ok"}}`, "scope_exports record is malformed"},
		{"empty record", `{}`, "scope_exports last_run_at is missing"},
		{"invalid run time", `{"last_run_at":"yesterday","scopes":{}}`, `scope_exports last_run_at "yesterday" is not an RFC3339 time`},
		{"future run time", `{"last_run_at":"` + future + `","scopes":{}}`, "scope_exports last_run_at " + future + " is in the future"},
		{"missing scopes", `{"last_run_at":"` + recentRun + `"}`, "scope_exports record has no scopes object"},
		{"scope without times", `{"last_run_at":"` + recentRun + `","scopes":{"city":{}}}`, "scope_exports scope city has neither last_export_at nor tracked_since"},
		{"invalid scope time", `{"last_run_at":"` + recentRun + `","scopes":{"city":{"last_export_at":"soon"}}}`, `scope_exports scope city last_export_at "soon" is not an RFC3339 time`},
		{"future tracking time", `{"last_run_at":"` + recentRun + `","scopes":{"rig:api":{"tracked_since":"` + future + `"}}}`, "scope_exports scope rig:api tracked_since " + future + " is in the future"},
		{"invalid record behind a stale run", `{"last_run_at":"` + stamp(jsonlDoctorNow.Add(-48*time.Hour)) + `","scopes":{"city":{}}}`, "scope_exports scope city has neither last_export_at nor tracked_since"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, env := setupJsonlArchiveMode(t, jsonlArchiveModes(t)[0], tc.record)
			result := runJsonlArchiveCheckAt(t, cityDir, env, jsonlDoctorNow)
			if result.Status != doctor.StatusWarning || result.Severity != doctor.SeverityAdvisory {
				t.Fatalf("status/severity = %v/%v, want advisory Warning; result=%#v", result.Status, result.Severity, result)
			}
			if !strings.Contains(strings.Join(result.Details, "\n"), tc.want) || !strings.Contains(result.Message, tc.want) {
				t.Fatalf("message = %q, details = %q, want a diagnostic containing %q", result.Message, result.Details, tc.want)
			}
			assertScopeExportRecordHint(t, result.FixHint, env)
		})
	}

	t.Run("push failures keep their status", func(t *testing.T) {
		cityDir, env := setupJsonlArchiveMode(t, jsonlArchiveModes(t)[2], `{}`)
		result := runJsonlArchiveCheckAt(t, cityDir, env, jsonlDoctorNow)
		if result.Status != doctor.StatusError || !strings.Contains(result.Message, "2 consecutive push failure(s)") || !strings.Contains(result.Message, "scope_exports last_run_at is missing") {
			t.Fatalf("result = %#v, want the push-failure Error plus the record diagnostic", result)
		}
		if !strings.Contains(result.FixHint, "verify credentials") {
			t.Fatalf("fix hint = %q, want the push-failure hint kept", result.FixHint)
		}
		assertScopeExportRecordHint(t, result.FixHint, env)
	})

	t.Run("malformed state file stays tolerated", func(t *testing.T) {
		cityDir, env := setupJsonlArchiveMode(t, jsonlArchiveModes(t)[0], "")
		writeArchiveState(t, env["GC_PACK_STATE_DIR"], `{"scope_exports": {"last_run_at": `)
		result := runJsonlArchiveCheckAt(t, cityDir, env, jsonlDoctorNow)
		if result.Status != doctor.StatusOK || len(result.Details) != 0 {
			t.Fatalf("result = %#v, want the tolerated OK for unparseable state", result)
		}
	})
}

// assertScopeExportRecordHint checks that hint tells the operator how to clear
// an unusable scope_exports record in the state file env names, and does not
// send them to the skipped-scope commands, which cannot clear it.
func assertScopeExportRecordHint(t *testing.T, hint string, env map[string]string) {
	t.Helper()
	stateFile := filepath.Join(env["GC_PACK_STATE_DIR"], "jsonl-export-state.json")
	if !strings.Contains(hint, "remove the scope_exports key from "+stateFile+" and keep the file") ||
		!strings.Contains(hint, stateFile+".bak") {
		t.Fatalf("fix hint = %q, want the remedy that removes the scope_exports key from %s, keeps the file and names its .bak copy", hint, stateFile)
	}
	if strings.Contains(hint, "order.skipped") || strings.Contains(hint, "gc order run") {
		t.Fatalf("fix hint = %q, want no skipped-scope hint for a record problem", hint)
	}
}
