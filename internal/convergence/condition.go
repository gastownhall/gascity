package convergence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/gchome"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/processenv"
)

// SafePATH is the fallback PATH for gate script execution.
const SafePATH = "/usr/local/bin:/usr/bin:/bin"

const (
	textFileBusyRetryAttempts = 5
	textFileBusyRetryDelay    = 25 * time.Millisecond
)

// ErrConditionNotRegular reports that a gate condition path resolved, inside its
// containment boundary, to something other than a regular file (a directory,
// device, socket or FIFO).
var ErrConditionNotRegular = errors.New("not a regular file")

// ErrConditionNotExecutable reports that a gate condition path resolved to a
// regular file with no execute permission bit set.
var ErrConditionNotExecutable = errors.New("file is not executable")

// conditionHome returns the HOME a condition script runs with: the HOME of the
// process running the script (conditionActor lists which process that is),
// which is also the HOME processenv.ProviderProcessPassthroughEnv passes to
// agents. bd and gc inside the script then keep their per-user state where the
// process's own bd calls and the agents' bd keep it: bd's root binding key
// under ~/.beads/private, bd's user-level config, Dolt's ~/.dolt. Gates used to
// run with HOME=<city>, which gave a gate's bd a second binding key, so a
// proxied store's root_password was re-bound between the two keys (under bd
// 1.5.0, concurrent re-binds could lose it). It also made ~/.beads the city's
// own .beads directory.
//
// The XDG base directories the process passes to agents go with it
// (conditionUserDirEnvKeys); the rest of the environment stays an explicit
// whitelist (Environ). Only a process with no HOME at all gives the script the
// city directory, else the temp directory.
func conditionHome(cityPath string) string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	if cityPath != "" {
		return cityPath
	}
	return os.TempDir()
}

// conditionUserDirEnvKeys are the XDG base directories the process running a
// gate passes to its agents (processenv.ProviderProcessPassthroughEnv). A gate
// gets the ones the process set, so the bd it runs finds that process's user
// config, as the agents' bd does. Without XDG_CONFIG_HOME, a gate's bd took its
// user config to be $HOME/.config/bd/config.yaml. When the process kept bd's
// user config under another XDG_CONFIG_HOME, the gate's bd wrote bd's metrics
// defaults into $HOME/.config/bd/config.yaml. bd ranks that file above the XDG
// one, so a metrics opt-out kept there was turned back off for every bd under
// that HOME.
var conditionUserDirEnvKeys = []string{
	"XDG_CONFIG_HOME",
	"XDG_STATE_HOME",
}

// conditionGCHome resolves the gc state directory for gate subprocesses. It is
// passed explicitly, not left to HOME, because the process running the gate
// may set a GC_HOME other than HOME/.gc.
func conditionGCHome() (string, error) {
	path := gchome.ResolveReadOnly().Path()
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve GC_HOME %q: %w", path, err)
	}
	return absPath, nil
}

// conditionToolNames are the tools gate scripts call by name.
var conditionToolNames = []string{"bd", "gc", "dolt", "jq"}

// conditionTools resolves each tool gate scripts call by name to the binary
// the running city uses. gc is the running binary itself when this process is
// a gc binary; every other tool, and gc otherwise, resolves on this process's
// PATH. Tools that do not resolve are omitted.
func conditionTools() map[string]string {
	tools := make(map[string]string, len(conditionToolNames))
	for _, name := range conditionToolNames {
		if path, err := exec.LookPath(name); err == nil {
			if abs, absErr := filepath.Abs(path); absErr == nil {
				path = abs
			}
			tools[name] = path
		}
	}
	if exe, err := os.Executable(); err == nil && filepath.Base(exe) == "gc" {
		tools["gc"] = exe
	}
	return tools
}

// conditionPATH builds the PATH for gate scripts: narrow, and resolving each
// tool in conditionToolNames to exactly the binary conditionTools chose, never
// to whatever older copy happens to live elsewhere.
//
// Listing the resolved tools' directories is not enough. One directory can
// hold several of these tools, for example bd beside an older gc in
// ~/.local/bin, and the first directory listed would then shadow a tool
// resolved from a later one. So PATH starts with a directory of links, one per
// tool, to the exact resolved binary. The resolved directories and SafePATH
// follow for anything else a script runs. When the link directory cannot be
// prepared, PATH falls back to the resolved directories alone.
func conditionPATH() string {
	tools := conditionTools()
	dirs := make([]string, 0, 8)
	seen := make(map[string]struct{})
	addDir := func(dir string) {
		if dir == "" {
			return
		}
		if _, ok := seen[dir]; ok {
			return
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	if gcHome, err := conditionGCHome(); err == nil {
		if linkDir, err := conditionToolLinkDir(gcHome, tools); err == nil {
			addDir(linkDir)
		}
	}
	for _, name := range conditionToolNames {
		if path, ok := tools[name]; ok {
			addDir(filepath.Dir(path))
		}
	}
	for _, dir := range strings.Split(SafePATH, ":") {
		addDir(dir)
	}
	return strings.Join(dirs, ":")
}

// conditionToolLinkDir returns a directory under gcHome holding one symlink
// per tool, named for the tool and pointing at its resolved binary. The
// directory is named for its contents, so a given set of tools reuses one
// directory and a changed set gets a new one; it is built under a temporary
// name and renamed into place, so a concurrent gate never sees a partial set.
func conditionToolLinkDir(gcHome string, tools map[string]string) (string, error) {
	if gcHome == "" || len(tools) == 0 {
		return "", errors.New("no gc home or no tools")
	}
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	sum := sha256.New()
	for _, name := range names {
		_, _ = fmt.Fprintf(sum, "%s=%s\n", name, tools[name])
	}
	parent := filepath.Join(gcHome, "run", "gate-tools")
	dir := filepath.Join(parent, hex.EncodeToString(sum.Sum(nil))[:16])
	if conditionToolLinksMatch(dir, tools) {
		return dir, nil
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // best-effort cleanup of an unused staging dir
	for _, name := range names {
		if err := os.Symlink(tools[name], filepath.Join(tmp, name)); err != nil {
			return "", err
		}
	}
	if err := os.Rename(tmp, dir); err != nil && !conditionToolLinksMatch(dir, tools) {
		return "", err
	}
	if !conditionToolLinksMatch(dir, tools) {
		return "", fmt.Errorf("gate tool links in %s do not match", dir)
	}
	return dir, nil
}

// conditionToolLinksMatch reports whether dir holds exactly a link per tool to
// its resolved binary.
func conditionToolLinksMatch(dir string, tools map[string]string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(tools) {
		return false
	}
	for name, target := range tools {
		got, err := os.Readlink(filepath.Join(dir, name))
		if err != nil || got != target {
			return false
		}
	}
	return true
}

// ConditionActor is the BEADS_ACTOR a condition script runs as when the
// process that runs it sets none. It is the default the controller's own bd
// calls use (applyControllerBdEnv and defaultSupervisorBeadsActor in cmd/gc).
const ConditionActor = "controller"

// conditionActor returns the BEADS_ACTOR a condition script runs as: that of
// the process running the script when set, otherwise ConditionActor. Environ
// passes no other session-scoped identity key (execenv.SessionScopedEnvKeys),
// so gc's eventActor attributes the script's writes to this actor, and bd
// checks the script's closes against it. The process that runs the script
// decides which actor that is:
//
//   - The controller runs convergence gates and triggers. A supervisor sets
//     its BEADS_ACTOR to "controller" unless an operator set another; a
//     standalone controller (gc start --foreground) sets none, so its scripts
//     get ConditionActor.
//   - The control dispatcher runs ralph checks inside its own managed session,
//     so a check script runs as that session's identity, the actor of the
//     dispatcher's own writes, and bd lets it close what that session holds.
//   - gc converge test-gate and test-trigger, and gc convoy control for one
//     bead, run the script in the caller's process: it runs as the caller's
//     BEADS_ACTOR, or as ConditionActor from a shell that sets none.
func conditionActor() string {
	if actor := strings.TrimSpace(os.Getenv("BEADS_ACTOR")); actor != "" {
		return actor
	}
	return ConditionActor
}

// ConditionEnv builds the environment variables for a gate condition script.
// All bead-derived values are passed as env vars — never interpolated into commands.
type ConditionEnv struct {
	BeadID               string
	Iteration            int
	CityPath             string
	StorePath            string
	WorkDir              string
	WispID               string
	DocPath              string // from var.doc_path, may be empty
	MoleculeDir          string // molecule.Dir(CityPath, rootID); may be empty for non-molecule beads
	ArtifactDir          string // per-step artifact dir; GC_ARTIFACT_DIR is omitted when empty (matches the sling-time contract)
	IterationDurationMs  int64
	CumulativeDurationMs int64
	MaxIterations        int
	AgentVerdict         string // normalized verdict, may be empty
	AgentProvider        string // may be empty
	AgentModel           string // may be empty
}

// conditionBeadsCredentialsFile resolves the beads credentials file gate
// commands must read.
//
// When gate commands ran with HOME=<CityPath>, bd's own default landed on
// <CityPath>/.config/beads/credentials — a path that never exists — and every
// bd read inside a gate failed to authenticate (gastownhall/gascity ga-pqlgh).
// Gates now run with the HOME of the process running them (conditionHome), and
// the file is still named explicitly, as it is for sessions, orders and hooks.
// An ambient BEADS_CREDENTIALS_FILE wins, because operators already use it to
// select scoped stores. Otherwise the OS default resolved against the
// controller's real home is used, and only when it exists — exporting a path
// that does not resolve would mask bd's own fallback for no gain. Either way
// the path is absolute (a relative override resolves against the controller's
// working directory): the gate runs in another directory, and bd keeps its
// client_credentials token cache beside the file only for an absolute path.
func conditionBeadsCredentialsFile() string {
	return doltauth.ResolveCredentialsFile(os.Getenv("BEADS_CREDENTIALS_FILE"))
}

// conditionHTTPClientEnvKeys are the non-ladder settings the http client of a
// `bd connect` store reads from env. A proxy URL can carry credentials; these
// values reach only the gate child, never a log.
var conditionHTTPClientEnvKeys = []string{
	"BEADS_HTTP_ALLOW_INSECURE",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"no_proxy",
}

// conditionTelemetryOptOutEnvKeys are the usage-metrics opt-outs that the
// tools a gate runs read from the environment: bd's (BD_DISABLE_METRICS,
// BD_DISABLE_EVENT_FLUSH, DO_NOT_TRACK), dolt's (DOLT_DISABLE_EVENT_FLUSH) and
// gc's (GC_DISABLE_USAGE_METRICS, DO_NOT_TRACK). A gate gets the ones the
// process running it set, so its bd, dolt and gc honor that process's choice,
// as the process's own do. Without BD_DISABLE_METRICS, a gate's bd sends usage
// metrics the process opted out of, and bd's first run under a HOME writes bd's
// metrics defaults into that HOME's .config/bd/config.yaml: the user config of
// the process running the gate (conditionHome).
var conditionTelemetryOptOutEnvKeys = []string{
	"BD_DISABLE_METRICS",
	"BD_DISABLE_EVENT_FLUSH",
	"DO_NOT_TRACK",
	"DOLT_DISABLE_EVENT_FLUSH",
	"GC_DISABLE_USAGE_METRICS",
}

// conditionStoreIsLibraryBackend reports whether scopeRoot's own metadata
// names a backend the linked beads library registered as an extension ("http"
// for a `bd connect` store). Unreadable metadata answers false.
func conditionStoreIsLibraryBackend(scopeRoot string) bool {
	if strings.TrimSpace(scopeRoot) == "" {
		return false
	}
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil || !ok {
		return false
	}
	return contract.IsLibraryExtensionBackend(strings.TrimSpace(meta.Backend))
}

// Environ returns the environment variable slice for exec.Cmd.
// Only whitelisted variables: PATH (safe default), HOME (conditionHome) and the
// agents' XDG base directories (conditionUserDirEnvKeys), TMPDIR, convergence vars, BEADS_ACTOR (conditionActor), Dolt/Beads connection env, the
// resolved beads credentials file, the http store's token command and CA bundle
// (plus BEADS_HTTP_ALLOW_INSECURE and the proxy keys for a gate on an http
// store), the telemetry opt-outs (conditionTelemetryOptOutEnvKeys), and
// GC_INTEGRATION_REAL_BD when present for
// integration-test bd shims.
func (ce ConditionEnv) Environ() ([]string, error) {
	home := conditionHome(ce.CityPath)
	storePath := ce.StorePath
	if storePath == "" {
		storePath = ce.CityPath
	}
	gcHome, err := conditionGCHome()
	if err != nil {
		return nil, err
	}
	env := []string{
		"PATH=" + conditionPATH(),
		"HOME=" + home,
		"GC_HOME=" + gcHome,
		"TMPDIR=" + os.TempDir(),
		"BEADS_DIR=" + filepath.Join(storePath, ".beads"),
		"BEADS_ACTOR=" + conditionActor(),
		"GC_BEAD_ID=" + ce.BeadID,
		"GC_ITERATION=" + strconv.Itoa(ce.Iteration),
		"GC_WISP_ID=" + ce.WispID,
		"GC_ITERATION_DURATION_MS=" + strconv.FormatInt(ce.IterationDurationMs, 10),
		"GC_CUMULATIVE_DURATION_MS=" + strconv.FormatInt(ce.CumulativeDurationMs, 10),
		"GC_MAX_ITERATIONS=" + strconv.Itoa(ce.MaxIterations),
		// bd's personal-remote opt-out: a gate's bd never selects a personal
		// remote or sends a saved login (processenv.BeadsPersonalRemotesOptOutEnv).
		processenv.BeadsPersonalRemotesOptOutEnv + "=1",
	}
	env = append(env, citylayout.CityRuntimeEnvForRuntimeDir(ce.CityPath, citylayout.TrustedAmbientCityRuntimeDir(ce.CityPath))...)

	// Optional fields: only include if non-empty.
	if ce.DocPath != "" {
		env = append(env, "GC_DOC_PATH="+ce.DocPath)
	}
	if ce.AgentVerdict != "" {
		env = append(env, "GC_AGENT_VERDICT="+ce.AgentVerdict)
	}
	if ce.AgentProvider != "" {
		env = append(env, "GC_AGENT_PROVIDER="+ce.AgentProvider)
	}
	if ce.AgentModel != "" {
		env = append(env, "GC_AGENT_MODEL="+ce.AgentModel)
	}
	if ce.WorkDir != "" {
		env = append(env, "GC_WORK_DIR="+ce.WorkDir)
	}
	if ce.StorePath != "" {
		env = append(env, "GC_STORE_PATH="+ce.StorePath)
	}
	if ce.ArtifactDir != "" {
		env = append(env, "GC_ARTIFACT_DIR="+ce.ArtifactDir)
	}
	if ce.MoleculeDir != "" {
		env = append(env, "GC_MOLECULE_DIR="+ce.MoleculeDir)
	}
	if realBD := os.Getenv("GC_INTEGRATION_REAL_BD"); realBD != "" {
		env = append(env, "GC_INTEGRATION_REAL_BD="+realBD)
	}
	if credentials := conditionBeadsCredentialsFile(); credentials != "" {
		env = append(env, "BEADS_CREDENTIALS_FILE="+credentials)
	}
	for _, key := range []string{
		"BEADS_DOLT_AUTO_START",
		"BEADS_DOLT_SERVER_HOST",
		"BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_USER",
		"BEADS_DOLT_PASSWORD",
		"GC_DOLT",
		"GC_DOLT_HOST",
		"GC_DOLT_PORT",
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		// An http (`bd connect`) store authenticates through bd's credential
		// ladder: the token command (a helper reference, not a secret) and
		// the credentials file threaded above. The raw BEADS_HTTP_TOKEN does
		// not cross the sandbox. The command runs with the gate's narrow
		// PATH, so it must name its helper by an absolute path.
		"BEADS_HTTP_TOKEN_COMMAND",
		// The CA bundle bd trusts for an http store, passed through
		// unchanged: bd refuses a relative path itself, and a gate must not
		// accept what the operator's own bd refuses.
		"BEADS_HTTP_CA_FILE",
	} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	for _, key := range conditionTelemetryOptOutEnvKeys {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	for _, key := range conditionUserDirEnvKeys {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	// A gate on an http store also gets what the http client bd builds reads
	// from env: plain-http consent and the proxy settings. Other gates keep
	// their environment unchanged.
	if conditionStoreIsLibraryBackend(storePath) || conditionStoreIsLibraryBackend(ce.CityPath) {
		for _, key := range conditionHTTPClientEnvKeys {
			if value := os.Getenv(key); value != "" {
				env = append(env, key+"="+value)
			}
		}
	}

	return env, nil
}

// containedIn reports whether absPath is the same as or nested under root.
// Both arguments must already be cleaned/absolute; the comparison is lexical
// (no further symlink resolution) and is intended to be combined with
// pre-resolved (EvalSymlinks'd) inputs at the call site.
func containedIn(absPath, root string) bool {
	rel, err := filepath.Rel(root, absPath)
	if err != nil {
		return false
	}
	return !pathutil.IsOutsideDir(rel)
}

// ResolveConditionPath resolves and validates a gate condition path.
//
//   - envelope: a security boundary; relative-path traversal validation
//     accepts the resolved path if it stays under this root. For city-scoped
//     gates pass the city path; for rig-scoped ralph checks
//     (gastownhall/gascity#2320) pass the city path here even though `base`
//     may point at a rig subtree. Must be non-empty — an empty envelope
//     would silently disable the traversal check, so it is rejected.
//   - base: the directory that relative conditionPath values are joined
//     against, AND a second permitted security boundary used in addition
//     to envelope: paths that stay under base are accepted even when base
//     is not a subtree of envelope (gastownhall/gascity#2354 — sibling
//     rig/city layouts). Callers MUST ensure base is an operator-controlled
//     path; this function performs no validation of base itself. When
//     empty, falls back to envelope to preserve historical single-arg
//     behavior.
//   - conditionPath: the path declared by the gate. May be absolute or
//     relative to `base`.
//
// For relative paths, both the lexically-joined and the symlink-resolved
// targets must land inside envelope OR base — defending against both
// `../`-style traversal and symlinks that escape containment after
// resolution. Absolute paths skip containment in this function because
// imported and registry-installed packs can live outside the city/store roots.
// Callers must only pass absolute paths from surfaces they trust. Returns the
// canonical absolute path after symlink resolution and an exec-eligible file
// check. Unlaunchable targets are classified by IsConditionUnlaunchable.
func ResolveConditionPath(envelope, base, conditionPath string) (string, error) {
	if conditionPath == "" {
		return "", fmt.Errorf("resolving gate condition path: empty path")
	}
	if envelope == "" {
		return "", fmt.Errorf("resolving gate condition path: empty envelope")
	}
	if base == "" {
		base = envelope
	}

	// Canonicalize envelope and base first via pathutil.NormalizePathForCompare,
	// which absolutizes before resolving symlinks (falling back to a
	// best-effort ancestor walk when the path doesn't exist yet). This keeps
	// symlinked workspace roots (e.g., /tmp → /private/tmp on macOS) from
	// causing false rejections, keeps a relative envelope/base (e.g. ".")
	// from staying relative while a resolved target becomes absolute via a
	// symlink — which broke filepath.Rel in the containment checks below —
	// and ensures the post-resolution containment check compares like with
	// like.
	//
	// NormalizePathForCompare does more than absolutize-and-resolve: on
	// darwin it also collapses the /private/tmp and /private/var host
	// aliases back to /tmp and /var, which is the REVERSE direction from
	// bare filepath.EvalSymlinks. Any value compared against canonEnvelope
	// or canonBase must therefore go through pathutil too — a bare
	// EvalSymlinks result is in a different convention and will mismatch on
	// darwin even when the paths name the same location.
	canonEnvelope := pathutil.NormalizePathForCompare(envelope)
	canonBase := pathutil.NormalizePathForCompare(base)

	var absPath string
	if filepath.IsAbs(conditionPath) {
		absPath = filepath.Clean(conditionPath)
	} else {
		absPath = filepath.Clean(filepath.Join(canonBase, conditionPath))
	}

	// Pre-resolution containment: for relative paths the lexical join
	// must stay under envelope OR base (gastownhall/gascity#2354). This
	// rejects `../../foo` style traversal before any filesystem access.
	// Absolute paths skip the check here; callers vouch for them.
	if !filepath.IsAbs(conditionPath) {
		if !containedIn(absPath, canonEnvelope) && !containedIn(absPath, canonBase) {
			return "", fmt.Errorf("resolving gate condition path: path traversal not allowed: %s", conditionPath)
		}
	}

	// Resolve symlinks to the real path. Scripts may be symlinked from
	// a shared tooling directory (e.g., ~/tooling/scripts/).
	// canonical-path-exception: existence/resolvability only, not comparison
	// preparation. This call's error path is the behavior — a dangling or
	// unresolvable conditionPath must fail gate resolution here, so it
	// cannot be replaced with pathutil.NormalizePathForCompare, which never
	// errors.
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("resolving gate condition path: %w", err)
	}

	// Post-resolution containment: a symlink under envelope or base can
	// point outside both trees (e.g. `base/scripts/check.sh -> /etc/passwd`).
	// Re-validate the symlink-resolved path against the same envelope-OR-base
	// rule to close the symlink-escape gap (gastownhall/gascity#2354 review).
	// Absolute paths still skip — same rationale as the pre-resolution check.
	//
	// Use pathutil.PathWithin rather than the lexical containedIn: resolved
	// comes from bare filepath.EvalSymlinks, so on darwin it carries the
	// /private prefix that canonEnvelope/canonBase have had collapsed away.
	// PathWithin normalizes both operands, so the alias collapse applies
	// symmetrically. (The pre-resolution check above keeps containedIn:
	// absPath is derived from canonBase, so both sides already share a
	// convention there.)
	if !filepath.IsAbs(conditionPath) {
		if !pathutil.PathWithin(canonEnvelope, resolved) && !pathutil.PathWithin(canonBase, resolved) {
			return "", fmt.Errorf("resolving gate condition path: symlink target outside containment: %s", conditionPath)
		}
	}

	// Check the resolved file exists and is a regular executable.
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("resolving gate condition path: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("resolving gate condition path: %w: %s", ErrConditionNotRegular, resolved)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("resolving gate condition path: %w: %s", ErrConditionNotExecutable, resolved)
	}

	return resolved, nil
}

// IsConditionUnlaunchable reports whether err, as returned by
// ResolveConditionPath, means the declared condition names nothing that can be
// executed: the target is missing (including a dangling symlink), is not a
// regular file, or is not executable. These are repaired out of band (ship the
// script, chmod it) and never by re-running. Containment refusals (traversal,
// symlink escape) and argument errors are deliberately not unlaunchable, with
// one exception: a dangling symlink whose absent target lies outside
// containment still reports unlaunchable, because the post-resolution
// containment check needs a resolved target and a dangling link has none. Once
// that target exists, the same path is a containment refusal.
func IsConditionUnlaunchable(err error) bool {
	return errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, ErrConditionNotRegular) ||
		errors.Is(err, ErrConditionNotExecutable)
}

// RunCondition executes a gate condition script with the given environment.
// Handles timeout, output capture (truncated to MaxOutputBytes), and retry logic.
// The retryBudget parameter controls max retries on timeout (0 = no retries).
// Returns the final GateResult after all retries are exhausted.
func RunCondition(ctx context.Context, scriptPath string, env ConditionEnv, timeout time.Duration, retryBudget int) GateResult {
	var lastResult GateResult
	retries := 0

	for attempt := 0; attempt <= retryBudget; attempt++ {
		lastResult = runOnce(ctx, scriptPath, env, timeout)

		// Only retry on timeout outcomes.
		if lastResult.Outcome != GateTimeout || attempt == retryBudget {
			lastResult.RetryCount = retries
			return lastResult
		}
		retries++
	}

	// Should not reach here, but be safe.
	lastResult.RetryCount = retries
	return lastResult
}

// runOnce executes a single attempt of the gate condition script.
func runOnce(ctx context.Context, scriptPath string, env ConditionEnv, timeout time.Duration) GateResult {
	var result GateResult
	for attempt := 0; attempt <= textFileBusyRetryAttempts; attempt++ {
		result = runOnceNoPreExecRetry(ctx, scriptPath, env, timeout)
		if !isTextFileBusyPreExecError(result) || attempt == textFileBusyRetryAttempts {
			return result
		}

		timer := time.NewTimer(textFileBusyRetryDelay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return result
		case <-timer.C:
		}
	}
	return result
}

func isTextFileBusyPreExecError(result GateResult) bool {
	return result.Outcome == GateError && strings.Contains(strings.ToLower(result.Stderr), "text file busy")
}

func runOnceNoPreExecRetry(ctx context.Context, scriptPath string, env ConditionEnv, timeout time.Duration) GateResult {
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, scriptPath)
	cmd.Dir = env.CityPath
	if env.StorePath != "" {
		cmd.Dir = env.StorePath
	}
	if env.WorkDir != "" {
		cmd.Dir = env.WorkDir
	}
	cmdEnv, envErr := env.Environ()
	if envErr != nil {
		return GateResult{
			Outcome: GateError,
			Stderr:  fmt.Sprintf("build gate environment: %v", envErr),
		}
	}
	cmd.Env = cmdEnv
	// WaitDelay ensures cmd.Wait returns promptly after the context
	// cancels and SIGKILL is sent, even if child I/O pipes are still open.
	cmd.WaitDelay = time.Second

	// Capture slightly more than MaxOutputBytes so that TruncateOutput
	// can detect overflow and properly trim to a UTF-8 rune boundary.
	stdout := newBoundedBuffer(MaxOutputBytes + utf8.UTFMax)
	stderr := newBoundedBuffer(MaxOutputBytes + utf8.UTFMax)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	var workDirAtStart os.FileInfo
	if env.WorkDir != "" {
		// Recorded only to notice a work dir removed while the check runs;
		// a work dir already missing here fails at chdir below.
		workDirAtStart, _ = os.Stat(env.WorkDir)
	}

	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)

	outStr, outTrunc := TruncateOutput(stdout.Bytes(), MaxOutputBytes)
	errStr, errTrunc := TruncateOutput(stderr.Bytes(), MaxOutputBytes)
	truncated := outTrunc || errTrunc || stdout.Overflowed() || stderr.Overflowed()

	// Check parent context first — if the parent is done, don't
	// misclassify as a gate-level timeout (which would trigger retries
	// against an already-canceled parent).
	if ctx.Err() != nil {
		return GateResult{
			Outcome:   GateError,
			Stdout:    outStr,
			Stderr:    errStr,
			Duration:  duration,
			Truncated: truncated,
		}
	}

	// Check for gate-level timeout (per-script deadline).
	if execCtx.Err() != nil && errors.Is(execCtx.Err(), context.DeadlineExceeded) {
		return GateResult{
			Outcome:   GateTimeout,
			Stdout:    outStr,
			Stderr:    errStr,
			Duration:  duration,
			Truncated: truncated,
		}
	}

	if err != nil {
		// Try to extract exit code.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code := exitErr.ExitCode()
			var note string
			if workDirChangedSince(env.WorkDir, workDirAtStart) {
				note = workDirChangedNote(env.WorkDir)
			}
			return GateResult{
				Outcome:   GateFail,
				ExitCode:  &code,
				Stdout:    outStr,
				Stderr:    errStr,
				Duration:  duration,
				Truncated: truncated,
				Note:      note,
			}
		}
		// Non-exit error (e.g., script not found, permission denied).
		return GateResult{
			Outcome:   GateError,
			Stderr:    err.Error(),
			Duration:  duration,
			Truncated: truncated,
		}
	}

	// Successful exit (code 0).
	code := 0
	return GateResult{
		Outcome:   GatePass,
		ExitCode:  &code,
		Stdout:    outStr,
		Stderr:    errStr,
		Duration:  duration,
		Truncated: truncated,
	}
}

// workDirChangedSince reports whether dir, which was start when the check
// was forked, has since been removed or replaced by a different directory.
// It reports false when dir was not recorded at fork or when its current
// state cannot be determined.
func workDirChangedSince(dir string, start os.FileInfo) bool {
	if dir == "" || start == nil {
		return false
	}
	now, err := os.Stat(dir)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return !os.SameFile(start, now)
}

// workDirChangedNote is the GateResult.Note of a failed check whose working
// directory was removed or replaced while the check ran.
func workDirChangedNote(dir string) string {
	return "gc: check working directory " + dir + " was removed or replaced while the check ran"
}
