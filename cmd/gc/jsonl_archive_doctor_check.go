package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/git"
)

// jsonlArchiveFreshnessMaxAge bounds how old a scope's last successful export
// (or first observed failure) may be before the check flags it. It matches
// the bd-backup-freshness threshold so both archive guarantees age alike.
const jsonlArchiveFreshnessMaxAge = 24 * time.Hour

// jsonlArchiveInspectHint rides every result that carries scope findings so
// an operator knows where the export order's history lives.
const jsonlArchiveInspectHint = "Inspect with: gc order check && gc order history jsonl-export"

// jsonlArchiveState mirrors the keys the jsonl-export.sh script persists in
// its state file. Only the push-health fields are read here; other keys
// (pending spike alerts, etc.) are intentionally ignored so this check stays
// a narrow projection of "is the archive being backed up off-box?".
type jsonlArchiveState struct {
	ConsecutivePushFailures int    `json:"consecutive_push_failures,omitempty"`
	LastPushAt              string `json:"last_push_at,omitempty"`
	LastPushStderr          string `json:"last_push_stderr,omitempty"`
}

// jsonlArchiveScope is one scope's export facts, written by jsonl-export.sh
// at its archive convergence points. LastExportAt is the last successful
// export; TrackedSince marks a scope first observed failing, which never
// gets a success stamp until it actually exports.
type jsonlArchiveScope struct {
	LastExportAt string `json:"last_export_at,omitempty"`
	TrackedSince string `json:"tracked_since,omitempty"`
}

// jsonlArchiveScopeExports is the scope_exports record in the state file:
// when the run itself ran, and what each scope's archive facts are.
type jsonlArchiveScopeExports struct {
	LastRunAt string                       `json:"last_run_at,omitempty"`
	Scopes    map[string]jsonlArchiveScope `json:"scopes,omitempty"`
}

type jsonlArchiveDoctorCheck struct {
	cityPath string
	// env overrides for tests. nil means use os.Getenv.
	getenv func(string) string
	// git command override for tests. nil means use exec.Command("git", ...).
	runGit func(dir string, args ...string) ([]byte, error)
	// clock override for tests. nil means time.Now.
	now func() time.Time
}

func newJsonlArchiveDoctorCheck(cityPath string) *jsonlArchiveDoctorCheck {
	return &jsonlArchiveDoctorCheck{cityPath: cityPath}
}

func (c *jsonlArchiveDoctorCheck) clock() time.Time {
	if c.now != nil {
		return c.now().UTC()
	}
	return time.Now().UTC()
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

// readStateBytes reads the state file once; every later parse (push view,
// scope_exports probe) works from these bytes so the check never observes a
// half-updated file mid-run.
func (c *jsonlArchiveDoctorCheck) readStateBytes(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

// parseJsonlArchivePushState decodes the push-health view leniently. A whole
// file that does not parse yields the zero state because the script itself
// resets to {} on a bad parse, and doctor must not promote that to ERROR.
func parseJsonlArchivePushState(data []byte) jsonlArchiveState {
	var st jsonlArchiveState
	_ = json.Unmarshal(data, &st)
	return st
}

// scopeFreshnessFindings evaluates the scope_exports record against the
// check's clock and returns one finding string per problem, later sorted by
// the caller. Absence of the record yields no findings — the pre-#8520 state
// shape stays green. A file that is not JSON at all is treated like absence
// (the script resets unreadable state); a scope_exports value that is present
// but not the expected record is an explicit diagnostic, so unreadable
// evidence cannot pass as fresh.
func (c *jsonlArchiveDoctorCheck) scopeFreshnessFindings(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil
	}
	raw, present := probe["scope_exports"]
	if !present {
		return nil
	}
	var exports jsonlArchiveScopeExports
	if err := json.Unmarshal(raw, &exports); err != nil {
		return []string{"scope_exports record is malformed; scope freshness cannot be verified"}
	}

	now := c.clock()
	var findings []string

	runGated := false
	switch {
	case exports.LastRunAt == "":
		findings = append(findings, "scope_exports has no last_run_at; scope freshness cannot be gated on run recency")
	case !jsonlArchiveTimestampParses(exports.LastRunAt):
		findings = append(findings, fmt.Sprintf("scope_exports last_run_at %q is not RFC3339; scope freshness cannot be gated", exports.LastRunAt))
	default:
		runAt, _ := time.Parse(time.RFC3339, exports.LastRunAt)
		switch {
		case runAt.After(now):
			findings = append(findings, fmt.Sprintf("scope_exports last_run_at %s is in the future; check host clocks", exports.LastRunAt))
		case now.Sub(runAt) > jsonlArchiveFreshnessMaxAge:
			// The run itself is stale: per-scope judgments made against it
			// would only repeat the same fact, so they are suppressed.
			findings = append(findings, fmt.Sprintf("last export run %s old (beyond %s): the archive has not been advancing",
				jsonlArchiveAgeString(now.Sub(runAt)), jsonlArchiveFreshnessMaxAge))
			runGated = true
		}
	}

	if !runGated {
		for _, label := range slices.Sorted(maps.Keys(exports.Scopes)) {
			findings = append(findings, c.scopeFreshnessFinding(label, exports.Scopes[label], now)...)
		}
	}
	return findings
}

// scopeFreshnessFinding turns one scope's stamps into at most one finding.
// The age clock is last_export_at when the scope ever exported and
// tracked_since otherwise, so a scope that has never succeeded crosses the
// threshold on observation age alone — the #8520 case of an archive quietly
// not archiving while the order stays green.
func (c *jsonlArchiveDoctorCheck) scopeFreshnessFinding(label string, scope jsonlArchiveScope, now time.Time) []string {
	stamp, kind := jsonlArchiveScopeAgeKind(scope)
	if stamp == "" {
		return []string{fmt.Sprintf("scope %s entry has neither last_export_at nor tracked_since", label)}
	}
	if !jsonlArchiveTimestampParses(stamp) {
		return []string{fmt.Sprintf("scope %s timestamp %q is not RFC3339", label, stamp)}
	}
	at, _ := time.Parse(time.RFC3339, stamp)
	if at.After(now) {
		return []string{fmt.Sprintf("scope %s timestamp %s is in the future; check host clocks", label, stamp)}
	}
	if age := now.Sub(at); age > jsonlArchiveFreshnessMaxAge {
		// The stamp's provenance rides along: "not archived" points at the
		// last success; "failing" points at first observation, the #8520
		// case of a scope that never succeeds while the order stays green.
		provenance := "last export"
		if kind == "failing" {
			provenance = "tracked since"
		}
		return []string{fmt.Sprintf("scope %s %s for %s (%s %s)", label, kind, jsonlArchiveAgeString(age), provenance, stamp)}
	}
	return nil
}

// jsonlArchiveScopeAgeKind words the staleness finding by which stamp aged:
// a scope with a success stamp stopped being archived; one without has been
// failing since it was first observed.
func jsonlArchiveScopeAgeKind(scope jsonlArchiveScope) (stamp, kind string) {
	if scope.LastExportAt != "" {
		return scope.LastExportAt, "not archived"
	}
	return scope.TrackedSince, "failing"
}

func jsonlArchiveTimestampParses(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

// jsonlArchiveAgeString renders an age for humans: days past 48h, hours below.
func jsonlArchiveAgeString(d time.Duration) string {
	if d >= 48*time.Hour {
		return fmt.Sprintf("%.1f days", d.Hours()/24)
	}
	return fmt.Sprintf("%.1f hours", d.Hours())
}

// applyScopeFindings folds freshness findings into a mode result. Findings
// ride every mode exit: an OK result becomes an advisory warning (mirroring
// bd-backup-freshness — staleness must not gate clean-doctor dependencies),
// while a Warning or Error mode keeps its status and severity with the
// findings appended, so neither problem hides the other.
func applyScopeFindings(r *doctor.CheckResult, findings []string) {
	if len(findings) == 0 {
		return
	}
	slices.Sort(findings)
	r.Details = append(r.Details, findings...)
	suffix := fmt.Sprintf("scope freshness: %s", strings.Join(findings, "; "))
	if r.Message == "" {
		r.Message = suffix
	} else {
		r.Message = fmt.Sprintf("%s; %s", r.Message, suffix)
	}
	if r.Status == doctor.StatusOK {
		r.Status = doctor.StatusWarning
		r.Severity = doctor.SeverityAdvisory
	}
	if r.FixHint == "" {
		r.FixHint = jsonlArchiveInspectHint
	} else {
		r.FixHint = fmt.Sprintf("%s | %s", r.FixHint, jsonlArchiveInspectHint)
	}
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

	stateData, stateExists, stateErr := c.readStateBytes(stateFile)
	if stateErr != nil {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("reading %s: %v", stateFile, stateErr)
		return r
	}
	state := parseJsonlArchivePushState(stateData)
	scopeFindings := c.scopeFreshnessFindings(stateData)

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
		applyScopeFindings(r, scopeFindings)
		return r
	}

	if state.ConsecutivePushFailures > 0 {
		r.Status = doctor.StatusError
		r.Message = formatArchivePushFailureMessage(state.ConsecutivePushFailures, state.LastPushStderr)
		r.FixHint = fmt.Sprintf(`check "git -C %s remote -v", verify credentials, then let the next jsonl-export run retry`, archiveRepo)
		applyScopeFindings(r, scopeFindings)
		return r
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
		applyScopeFindings(r, scopeFindings)
		return r
	}

	r.Status = doctor.StatusOK
	if state.LastPushAt != "" {
		r.Message = fmt.Sprintf("push mode, last successful push %s", state.LastPushAt)
	} else {
		r.Message = "push mode, no pushes attempted yet"
	}
	applyScopeFindings(r, scopeFindings)
	return r
}

func formatArchivePushFailureMessage(count int, stderr string) string {
	base := fmt.Sprintf("push mode, %d consecutive push failure(s)", count)
	if strings.TrimSpace(stderr) == "" {
		return base
	}
	return fmt.Sprintf("%s. Last stderr: %s", base, stderr)
}
