package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/git"
)

// jsonlScopeExportMaxAge is how long a tracked bead scope may go without an
// export reaching the archive, while export runs continue, before
// jsonl-archive warns. It matches the bd backup freshness horizon: 96 runs at
// jsonl-export's default 15-minute interval.
const jsonlScopeExportMaxAge = 24 * time.Hour

// jsonlArchiveState mirrors the keys the jsonl-export.sh script persists in
// its state file. Only the push-health fields and the scope_exports record
// are read here; other keys (pending spike alerts, etc.) are intentionally
// ignored so this check stays a narrow projection of "is the archive being
// backed up, off-box, for every scope?".
type jsonlArchiveState struct {
	ConsecutivePushFailures int    `json:"consecutive_push_failures,omitempty"`
	LastPushAt              string `json:"last_push_at,omitempty"`
	LastPushStderr          string `json:"last_push_stderr,omitempty"`
	// ScopeExports is decoded on its own (see scopeExportFindings), so a
	// malformed record cannot discard the push-health fields above.
	ScopeExports json.RawMessage `json:"scope_exports,omitempty"`
}

// jsonlScopeExports is the scope_exports record jsonl-export.sh keeps: when
// the exporter last ran and, per bead scope ("city" or "rig:<name>"), when
// that scope last exported to the archive.
type jsonlScopeExports struct {
	LastRunAt string                      `json:"last_run_at"`
	Scopes    map[string]jsonlScopeExport `json:"scopes"`
}

// jsonlScopeExport is one scope's entry: the run time of its last export that
// reached the archive or, for a scope that has never exported, when the
// exporter first saw it fail.
type jsonlScopeExport struct {
	LastExportAt string `json:"last_export_at,omitempty"`
	TrackedSince string `json:"tracked_since,omitempty"`
}

type jsonlArchiveDoctorCheck struct {
	cityPath string
	// env overrides for tests. nil means use os.Getenv.
	getenv func(string) string
	// git command override for tests. nil means use exec.Command("git", ...).
	runGit func(dir string, args ...string) ([]byte, error)
	// clock override for tests. nil means use time.Now.
	now func() time.Time
}

func (c *jsonlArchiveDoctorCheck) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func newJsonlArchiveDoctorCheck(cityPath string) *jsonlArchiveDoctorCheck {
	return &jsonlArchiveDoctorCheck{cityPath: cityPath}
}

func (c *jsonlArchiveDoctorCheck) Name() string { return "jsonl-archive" }

func (c *jsonlArchiveDoctorCheck) CanFix() bool { return false }

func (c *jsonlArchiveDoctorCheck) Fix(_ *doctor.CheckContext) error { return nil }

func (c *jsonlArchiveDoctorCheck) env(key string) string {
	if c.getenv != nil {
		return c.getenv(key)
	}
	return os.Getenv(key)
}

func (c *jsonlArchiveDoctorCheck) git(dir string, args ...string) ([]byte, error) {
	if c.runGit != nil {
		return c.runGit(dir, args...)
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	// Strip leaked GIT_DIR/GIT_WORK_TREE/GIT_INDEX_FILE (and related) variables
	// so the archive remote query resolves from the archive repo passed via -C,
	// not a parent repository inherited from a pre-commit hook or nested worktree
	// (which would report push-mode health for the wrong repository).
	cmd.Env = git.SanitizedEnv()
	return cmd.Output()
}

// resolveStateFile mirrors the precedence rules embedded in jsonl-export.sh:
//  1. $GC_PACK_STATE_DIR/jsonl-export-state.json
//  2. $GC_CITY_RUNTIME_DIR/packs/core/jsonl-export-state.json
//  3. <cityPath>/.gc/runtime/packs/core/jsonl-export-state.json
//
// When the primary path is absent, legacy maintenance-pack and pre-pack state
// files are returned if they exist.
func (c *jsonlArchiveDoctorCheck) resolveStateFile() string {
	base := c.env("GC_PACK_STATE_DIR")
	runtime := c.env("GC_CITY_RUNTIME_DIR")
	if runtime == "" {
		runtime = filepath.Join(c.cityPath, ".gc", "runtime")
	}
	if base == "" {
		base = filepath.Join(runtime, "packs", "core")
	}
	primary := filepath.Join(base, "jsonl-export-state.json")
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	legacyPack := filepath.Join(runtime, "packs", "maintenance", "jsonl-export-state.json")
	if _, err := os.Stat(legacyPack); err == nil {
		return legacyPack
	}
	legacy := filepath.Join(c.cityPath, ".gc", "jsonl-export-state.json")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return primary
}

// resolveArchiveRepo mirrors the precedence rules embedded in jsonl-export.sh
// for locating the archive repository. The script falls back from the
// primary location to legacy locations when the primary has no `.git`.
func (c *jsonlArchiveDoctorCheck) resolveArchiveRepo() string {
	if v := strings.TrimSpace(c.env("GC_JSONL_ARCHIVE_REPO")); v != "" {
		return v
	}
	base := c.env("GC_PACK_STATE_DIR")
	runtime := c.env("GC_CITY_RUNTIME_DIR")
	if runtime == "" {
		runtime = filepath.Join(c.cityPath, ".gc", "runtime")
	}
	if base == "" {
		base = filepath.Join(runtime, "packs", "core")
	}
	primary := filepath.Join(base, "jsonl-archive")
	if _, err := os.Stat(filepath.Join(primary, ".git")); err == nil {
		return primary
	}
	legacyPack := filepath.Join(runtime, "packs", "maintenance", "jsonl-archive")
	if _, err := os.Stat(filepath.Join(legacyPack, ".git")); err == nil {
		return legacyPack
	}
	legacy := filepath.Join(c.cityPath, ".gc", "jsonl-archive")
	if _, err := os.Stat(filepath.Join(legacy, ".git")); err == nil {
		return legacy
	}
	return primary
}

func (c *jsonlArchiveDoctorCheck) readState(path string) (jsonlArchiveState, bool, error) {
	var st jsonlArchiveState
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, false, nil
		}
		return st, false, err
	}
	if len(data) == 0 {
		return st, true, nil
	}
	// Tolerate malformed state: the script itself resets to `{}` on a bad
	// parse, so doctor should not promote that to ERROR.
	_ = json.Unmarshal(data, &st)
	return st, true, nil
}

func (c *jsonlArchiveDoctorCheck) archiveHasOrigin(archiveRepo string) (bool, error) {
	remote, err := c.archiveOriginURL(archiveRepo)
	return remote != "", err
}

func (c *jsonlArchiveDoctorCheck) archiveOriginURL(archiveRepo string) (string, error) {
	out, err := c.git(archiveRepo, "remote", "get-url", "origin")
	if err != nil {
		// A missing origin is normal local-only mode. Distinguish it from a
		// malformed repository by confirming the remote name is absent.
		remotes, listErr := c.git(archiveRepo, "remote")
		if listErr != nil {
			return "", err
		}
		for _, name := range strings.Fields(string(remotes)) {
			if name == "origin" {
				return "", err
			}
		}
		return "", nil
	}
	return strings.TrimSpace(string(out)), nil
}

// archivePushURLs returns every push URL configured for origin. Locality is
// judged from these rather than the fetch URL because the export pushes.
func (c *jsonlArchiveDoctorCheck) archivePushURLs(archiveRepo string) ([]string, error) {
	out, err := c.git(archiveRepo, "remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return nil, err
	}
	var urls []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			urls = append(urls, line)
		}
	}
	return urls, nil
}

func archiveRemoteIsOffBox(remote string) bool {
	remote = strings.TrimSpace(remote)
	if remote == "" || strings.HasPrefix(strings.ToLower(remote), "file://") || filepath.IsAbs(remote) {
		return false
	}
	if strings.HasPrefix(remote, "./") || strings.HasPrefix(remote, "../") || strings.HasPrefix(remote, "~/") {
		return false
	}
	// Drive-letter paths are local even when this check runs on a non-Windows
	// host while inspecting a shared archive configuration.
	if len(remote) >= 3 && ((remote[0] >= 'A' && remote[0] <= 'Z') || (remote[0] >= 'a' && remote[0] <= 'z')) && remote[1] == ':' && (remote[2] == '/' || remote[2] == '\\') {
		return false
	}
	return strings.Contains(remote, "://") || strings.Contains(remote, ":")
}

func (c *jsonlArchiveDoctorCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name()}

	archiveRepo := c.resolveArchiveRepo()
	stateFile := c.resolveStateFile()

	state, stateExists, stateErr := c.readState(stateFile)
	if stateErr != nil {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("reading %s: %v", stateFile, stateErr)
		return r
	}

	archiveDirStat, archiveDirErr := os.Stat(archiveRepo)
	archiveDirExists := archiveDirErr == nil && archiveDirStat.IsDir()

	if !stateExists && !archiveDirExists {
		r.Status = doctor.StatusOK
		r.Message = "no archive activity yet (script has not run)"
		return r
	}

	if archiveDirExists {
		if _, err := os.Stat(filepath.Join(archiveRepo, ".git")); err != nil {
			r.Status = doctor.StatusError
			r.Message = fmt.Sprintf("archive repo at %s is malformed (no .git)", archiveRepo)
			r.FixHint = fmt.Sprintf("remove or re-init %s so the next export run recreates it", archiveRepo)
			return r
		}
	}

	scopeFindings := scopeExportFindings(state.ScopeExports, c.clock())

	// When there's no archive repo yet but state exists (rare), we still
	// report OK: the next run will create the repo.
	if !archiveDirExists {
		r.Status = doctor.StatusOK
		r.Message = "no archive activity yet (script has not run)"
		return r
	}

	originURL, err := c.archiveOriginURL(archiveRepo)
	if err != nil {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("querying archive remotes: %v", err)
		r.FixHint = fmt.Sprintf(`run "git -C %s remote -v" to diagnose`, archiveRepo)
		return r
	}

	if originURL == "" {
		r.Status = doctor.StatusWarning
		r.Message = "local-only mode — commits stay on this host, off-box backup disabled"
		r.FixHint = fmt.Sprintf(`configure a remote with "git -C %s remote add origin <url>" to enable push mode`, archiveRepo)
		return withScopeExportFindings(r, scopeFindings)
	}

	if state.ConsecutivePushFailures > 0 {
		r.Status = doctor.StatusError
		r.Message = formatArchivePushFailureMessage(state.ConsecutivePushFailures, state.LastPushStderr)
		r.FixHint = fmt.Sprintf(`check "git -C %s remote -v", verify credentials, then let the next jsonl-export run retry`, archiveRepo)
		return withScopeExportFindings(r, scopeFindings)
	}

	pushURLs, err := c.archivePushURLs(archiveRepo)
	if err != nil {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("querying archive push URLs: %v", err)
		r.FixHint = fmt.Sprintf(`run "git -C %s remote -v" to diagnose`, archiveRepo)
		return r
	}

	localPush := false
	for _, pushURL := range pushURLs {
		if !archiveRemoteIsOffBox(pushURL) {
			localPush = true
			break
		}
	}
	if localPush {
		r.Status = doctor.StatusWarning
		r.Message = "local-path origin configured — commits stay on this host, off-box backup disabled"
		r.FixHint = fmt.Sprintf(`replace origin with an off-box remote using "git -C %s remote set-url origin <url>"`, archiveRepo)
		return withScopeExportFindings(r, scopeFindings)
	}

	r.Status = doctor.StatusOK
	if state.LastPushAt != "" {
		r.Message = fmt.Sprintf("push mode, last successful push %s", state.LastPushAt)
	} else {
		r.Message = "push mode, no pushes attempted yet"
	}
	return withScopeExportFindings(r, scopeFindings)
}

// scopeExportFindings evaluates a scope_exports record at now. An absent
// record yields nothing: freshness is then unmeasured, not stale. A record
// that is present but unusable yields its problems, so corrupt evidence is
// not mistaken for absent evidence. A run older than jsonlScopeExportMaxAge
// yields nothing: with no recent run there is no recent measurement, and the
// scheduled-order checks own an exporter that stopped running. Otherwise each
// scope whose last export, or tracking start when it has never exported, is
// more than jsonlScopeExportMaxAge old is named. Results are sorted.
func scopeExportFindings(raw json.RawMessage, now time.Time) []string {
	if len(raw) == 0 {
		return nil
	}
	var rec *jsonlScopeExports
	if err := json.Unmarshal(raw, &rec); err != nil {
		return []string{fmt.Sprintf("scope_exports record is malformed: %v", err)}
	}
	if rec == nil {
		return []string{"scope_exports record is malformed: null"}
	}

	var problems []string
	runAt, problem := scopeExportTime("last_run_at", rec.LastRunAt, now)
	if problem != "" {
		problems = append(problems, problem)
	}
	if rec.Scopes == nil {
		problems = append(problems, "scope_exports record has no scopes object")
	}
	var findings []string
	for scope, entry := range rec.Scopes {
		field, value, what := "last_export_at", entry.LastExportAt, "last export"
		if value == "" {
			field, value, what = "tracked_since", entry.TrackedSince, "no export since tracking began"
		}
		if value == "" {
			problems = append(problems, fmt.Sprintf("scope_exports scope %s has neither last_export_at nor tracked_since", scope))
			continue
		}
		at, problem := scopeExportTime("scope "+scope+" "+field, value, now)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		if age := now.Sub(at); age > jsonlScopeExportMaxAge {
			findings = append(findings, fmt.Sprintf("scope %s: %s %s ago, over the %s limit", scope, what, age.Round(time.Minute), jsonlScopeExportMaxAge))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return problems
	}
	if now.Sub(runAt) > jsonlScopeExportMaxAge {
		return nil
	}
	sort.Strings(findings)
	return findings
}

// scopeExportTime parses one required scope_exports timestamp, returning a
// problem naming the field when it is missing, not RFC3339, or after now.
func scopeExportTime(field, value string, now time.Time) (time.Time, string) {
	if value == "" {
		return time.Time{}, fmt.Sprintf("scope_exports %s is missing", field)
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Sprintf("scope_exports %s %q is not an RFC3339 time", field, value)
	}
	if at.After(now) {
		return time.Time{}, fmt.Sprintf("scope_exports %s %s is in the future", field, value)
	}
	return at, ""
}

// withScopeExportFindings adds scope-export findings to a mode result. A
// healthy result becomes an advisory Warning; a Warning or Error keeps its
// status and severity. The findings join the mode's own message, Details
// and hint.
func withScopeExportFindings(r *doctor.CheckResult, findings []string) *doctor.CheckResult {
	if len(findings) == 0 {
		return r
	}
	if r.Status == doctor.StatusOK {
		r.Status = doctor.StatusWarning
		r.Severity = doctor.SeverityAdvisory
	}
	r.Message += "; " + strings.Join(findings, "; ")
	r.Details = append(r.Details, findings...)
	const hint = `inspect the jsonl-export runs with "gc order history jsonl-export" and "gc order check"`
	if r.FixHint == "" {
		r.FixHint = hint
	} else {
		r.FixHint += "; " + hint
	}
	return r
}

func formatArchivePushFailureMessage(count int, stderr string) string {
	base := fmt.Sprintf("push mode, %d consecutive push failure(s)", count)
	if strings.TrimSpace(stderr) == "" {
		return base
	}
	return fmt.Sprintf("%s. Last stderr: %s", base, stderr)
}
