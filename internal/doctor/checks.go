package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/deps"
	"gopkg.in/yaml.v3"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltversion"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/platform/filelock"
	"github.com/gastownhall/gascity/internal/platform/livefile"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/workspacesvc"
)

// --- Core checks ---

// CityStructureCheck verifies city.toml exists and reports legacy-only layouts.
type CityStructureCheck struct{}

// Name returns the check identifier.
func (c *CityStructureCheck) Name() string { return "city-structure" }

// Run checks that the city directory has the expected structure.
func (c *CityStructureCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	toml := filepath.Join(ctx.CityPath, "city.toml")

	if _, err := os.Stat(toml); err != nil {
		if citylayout.HasRuntimeRoot(ctx.CityPath) {
			r.Status = StatusWarning
			r.Message = "legacy .gc/ layout detected; city.toml missing"
			return r
		}
		r.Status = StatusError
		r.Message = "city.toml missing"
		return r
	}
	r.Status = StatusOK
	r.Message = "city.toml present"
	return r
}

// CanFix returns false — structure must be created by gc init.
func (c *CityStructureCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *CityStructureCheck) Fix(_ *CheckContext) error { return nil }

// CityConfigCheck verifies city.toml parses and an effective workspace name can
// be resolved.
type CityConfigCheck struct{}

// Name returns the check identifier.
func (c *CityConfigCheck) Name() string { return "city-config" }

// Run parses city.toml and checks effective workspace identity.
func (c *CityConfigCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	cfg, err := config.Load(fsys.OSFS{}, filepath.Join(ctx.CityPath, "city.toml"))
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("city.toml parse error: %v", err)
		return r
	}
	if cfg.Workspace.Name == "" && cfg.ResolvedWorkspaceName == "" {
		r.Status = StatusError
		r.Message = "workspace.name not set (and could not derive from path)"
		return r
	}
	summary := fmt.Sprintf("city.toml loaded (%d agents, %d rigs); effective city name %q", len(cfg.Agents), len(cfg.Rigs), cfg.ResolvedWorkspaceName)
	r.Status = StatusOK
	r.Message = summary
	return r
}

// CanFix returns false.
func (c *CityConfigCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *CityConfigCheck) Fix(_ *CheckContext) error { return nil }

// ConfigValidCheck runs ValidateAgents and ValidateRigs.
type ConfigValidCheck struct {
	cfg *config.City
}

// NewConfigValidCheck creates a check that validates the parsed config.
func NewConfigValidCheck(cfg *config.City) *ConfigValidCheck {
	return &ConfigValidCheck{cfg: cfg}
}

// Name returns the check identifier.
func (c *ConfigValidCheck) Name() string { return "config-valid" }

// Run validates agents and rigs in the config.
func (c *ConfigValidCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if err := config.ValidateAgents(c.cfg.Agents); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("agent validation: %v", err)
		return r
	}
	if err := config.ValidateRigs(c.cfg.Rigs, config.EffectiveHQPrefix(c.cfg)); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig validation: %v", err)
		return r
	}
	cityPath := ""
	if ctx != nil {
		cityPath = ctx.CityPath
	}
	if err := config.ValidateRigFederationLayout(cityPath, c.cfg); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig validation: %v", err)
		return r
	}
	if err := config.ValidateWebhooks(c.cfg.Webhooks); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("webhook validation: %v", err)
		return r
	}
	if err := config.ValidateServices(c.cfg.Services); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("service validation: %v", err)
		return r
	}
	if err := workspacesvc.ValidateRuntimeSupport(c.cfg.Services); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("service validation: %v", err)
		return r
	}
	if warnings := config.RigFederationWarnings(c.cfg.Rigs); len(warnings) > 0 {
		r.Status = StatusWarning
		r.Message = "agents, rigs, and services valid; " + strings.Join(warnings, "; ")
		return r
	}
	r.Status = StatusOK
	r.Message = "agents, rigs, and services valid"
	return r
}

// CanFix returns false.
func (c *ConfigValidCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *ConfigValidCheck) Fix(_ *CheckContext) error { return nil }

// ConfigRefsCheck validates that file/directory paths referenced in agent
// config (prompt_template, session_setup_script, overlay_dir) actually exist,
// and that provider names reference defined providers.
type ConfigRefsCheck struct {
	cfg      *config.City
	cityPath string
}

// NewConfigRefsCheck creates a check for config reference validity.
func NewConfigRefsCheck(cfg *config.City, cityPath string) *ConfigRefsCheck {
	return &ConfigRefsCheck{cfg: cfg, cityPath: cityPath}
}

// Name returns the check identifier.
func (c *ConfigRefsCheck) Name() string { return "config-refs" }

// Run validates that referenced paths exist and provider names are defined.
func (c *ConfigRefsCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	var issues []string

	builtinProviders := config.BuiltinProviders()
	for _, a := range c.cfg.Agents {
		qn := a.QualifiedName()
		if a.PromptTemplate != "" {
			path := resolveConfigRefPath(c.cityPath, a.PromptTemplate)
			if _, err := os.Stat(path); err != nil {
				issues = append(issues, fmt.Sprintf("agent %q: prompt_template %q not found", qn, path))
			}
		}
		if a.SessionSetupScript != "" {
			path := config.ResolveSessionSetupScriptPath(c.cityPath, a.SourceDir, a.SessionSetupScript)
			if _, err := os.Stat(path); err != nil {
				issues = append(issues, fmt.Sprintf("agent %q: session_setup_script %q not found", qn, path))
			}
		}
		if a.OverlayDir != "" {
			path := resolveConfigRefPath(c.cityPath, a.OverlayDir)
			if fi, err := os.Stat(path); err != nil {
				issues = append(issues, fmt.Sprintf("agent %q: overlay_dir %q not found", qn, path))
			} else if !fi.IsDir() {
				issues = append(issues, fmt.Sprintf("agent %q: overlay_dir %q is not a directory", qn, path))
			}
		}
		if a.Provider != "" && len(c.cfg.Providers) > 0 {
			_, declared := c.cfg.Providers[a.Provider]
			_, builtin := builtinProviders[a.Provider]
			if !declared && !builtin {
				issues = append(issues, fmt.Sprintf("agent %q: provider %q not defined in [providers]", qn, a.Provider))
			}
		}
	}

	if len(issues) == 0 {
		r.Status = StatusOK
		r.Message = "all config references valid"
		return r
	}
	r.Status = StatusWarning
	r.Message = fmt.Sprintf("%d config reference issue(s)", len(issues))
	r.Details = issues
	return r
}

// CanFix returns false — missing files must be created by the user.
func (c *ConfigRefsCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *ConfigRefsCheck) Fix(_ *CheckContext) error { return nil }

// resolveConfigRefPath resolves an agent config path reference against the
// city root. Schema=2 packs emit absolute paths; legacy [[agent]] tables
// use city-relative paths, so guard against double-rooting before joining.
func resolveConfigRefPath(cityPath, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(cityPath, p)
}

// BuiltinPackFamilyCheck fails when a city overrides only one member of the
// builtin bd/dolt pack family. Mixed system/user families are unsupported.
type BuiltinPackFamilyCheck struct {
	cfg      *config.City
	cityPath string
}

// NewBuiltinPackFamilyCheck creates a check for builtin bd/dolt family
// overrides in non-system pack roots.
func NewBuiltinPackFamilyCheck(cfg *config.City, cityPath string) *BuiltinPackFamilyCheck {
	return &BuiltinPackFamilyCheck{cfg: cfg, cityPath: cityPath}
}

// Name returns the check identifier.
func (c *BuiltinPackFamilyCheck) Name() string { return "builtin-pack-family" }

// Run validates that bd/dolt overrides are all-or-nothing.
func (c *BuiltinPackFamilyCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	provider := c.cfg.Beads.Provider
	if v := os.Getenv("GC_BEADS"); v != "" {
		provider = v
	}
	if strings.EqualFold(strings.TrimSpace(c.cfg.Beads.Backend), "doltlite") {
		r.Status = StatusOK
		r.Message = "builtin bd/dolt pack family not required for doltlite backend"
		return r
	}
	if !providerUsesBDDoltStore(provider) {
		r.Status = StatusOK
		r.Message = "builtin bd/dolt pack family not required"
		return r
	}

	overrides := c.userBuiltinPackOverrides()
	switch len(overrides) {
	case 0:
		r.Status = StatusOK
		r.Message = "builtin bd/dolt pack family unmodified"
	case 2:
		r.Status = StatusOK
		r.Message = "user overrides full builtin bd/dolt pack family"
	default:
		r.Status = StatusError
		if overrides["bd"] {
			r.Message = "user overrides builtin pack \"bd\" without also providing \"dolt\""
		} else {
			r.Message = "user overrides builtin pack \"dolt\" without also providing \"bd\""
		}
		r.FixHint = "override both builtin packs together or remove the partial override"
	}
	return r
}

// CanFix returns false.
func (c *BuiltinPackFamilyCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *BuiltinPackFamilyCheck) Fix(_ *CheckContext) error { return nil }

func (c *BuiltinPackFamilyCheck) userBuiltinPackOverrides() map[string]bool {
	systemRoot := filepath.Clean(filepath.Join(c.cityPath, citylayout.SystemPacksRoot))
	// Builtin packs compose from the user-global repo cache; dirs under it
	// are the bundled packs themselves, not user-authored overrides.
	cacheRoot := ""
	if root, err := config.GlobalRepoCacheRoot(); err == nil {
		cacheRoot = filepath.Clean(root)
	}
	seenDirs := make(map[string]bool)
	overrides := make(map[string]bool)

	for _, dir := range packDirsForCheck(c.cfg) {
		dir = filepath.Clean(dir)
		if seenDirs[dir] || isSubpath(systemRoot, dir) {
			continue
		}
		if cacheRoot != "" && isSubpath(cacheRoot, dir) {
			continue
		}
		seenDirs[dir] = true
		switch readPackName(dir) {
		case "bd", "dolt":
			overrides[readPackName(dir)] = true
		}
	}

	return overrides
}

func packDirsForCheck(cfg *config.City) []string {
	dirs := append([]string{}, cfg.PackDirs...)
	for _, rigDirs := range cfg.RigPackDirs {
		dirs = append(dirs, rigDirs...)
	}
	return dirs
}

func isSubpath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return !pathutil.IsOutsideDir(rel)
}

func readPackName(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "pack.toml"))
	if err != nil {
		return ""
	}
	var pc struct {
		Pack struct {
			Name string `toml:"name"`
		} `toml:"pack"`
	}
	if _, err := toml.Decode(string(data), &pc); err != nil {
		return ""
	}
	return pc.Pack.Name
}

// --- Infrastructure checks ---

// LookPathFunc is the function used to find binaries. Defaults to exec.LookPath.
// Tests can override this.
type LookPathFunc func(file string) (string, error)

// BinaryCheck verifies a binary is on PATH and optionally checks its
// minimum version.
type BinaryCheck struct {
	binary     string
	skipMsg    string // non-empty means skip with OK + this message
	lookPath   LookPathFunc
	minVersion string                             // minimum required version (empty = no version check)
	getVersion func() (version string, err error) // returns installed version
	installURL string                             // install/upgrade hint URL
}

// NewBinaryCheck creates a check for the given binary (no version check).
// If skipMsg is non-empty, the check returns OK with that message (used when
// the binary is not needed due to env config like GC_BEADS=file).
func NewBinaryCheck(binary string, skipMsg string, lp LookPathFunc) *BinaryCheck {
	if lp == nil {
		lp = exec.LookPath
	}
	return &BinaryCheck{binary: binary, skipMsg: skipMsg, lookPath: lp}
}

// NewVersionedBinaryCheck creates a check that also verifies minimum version.
func NewVersionedBinaryCheck(binary, skipMsg string, lp LookPathFunc, minVersion string, getVersion func() (string, error), installURL string) *BinaryCheck {
	if lp == nil {
		lp = exec.LookPath
	}
	return &BinaryCheck{
		binary:     binary,
		skipMsg:    skipMsg,
		lookPath:   lp,
		minVersion: minVersion,
		getVersion: getVersion,
		installURL: installURL,
	}
}

// Name returns the check identifier.
func (c *BinaryCheck) Name() string { return c.binary + "-binary" }

// Run checks if the binary is on PATH and optionally verifies its version.
func (c *BinaryCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skipMsg != "" {
		r.Status = StatusOK
		r.Message = c.skipMsg
		return r
	}
	path, err := c.lookPath(c.binary)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("%s not found in PATH", c.binary)
		r.FixHint = fmt.Sprintf("install %s and ensure it's in PATH", c.binary)
		if c.installURL != "" {
			r.FixHint = fmt.Sprintf("install %s: %s", c.binary, c.installURL)
		}
		return r
	}

	// If no version check configured, just report found.
	if c.minVersion == "" || c.getVersion == nil {
		r.Status = StatusOK
		r.Message = fmt.Sprintf("found %s", path)
		return r
	}

	// Check version.
	version, err := c.getVersion()
	if err != nil {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("found %s but could not determine version", path)
		return r
	}

	if deps.CompareVersions(version, c.minVersion) < 0 {
		r.Status = StatusError
		r.Message = fmt.Sprintf("%s v%s is too old (minimum: %s)", c.binary, version, c.minVersion)
		hint := fmt.Sprintf("upgrade %s to %s+", c.binary, c.minVersion)
		if c.installURL != "" {
			hint = fmt.Sprintf("upgrade %s to %s+: %s", c.binary, c.minVersion, c.installURL)
		}
		r.FixHint = hint
		return r
	}

	r.Status = StatusOK
	r.Message = fmt.Sprintf("found %s v%s (minimum: %s)", c.binary, version, c.minVersion)
	return r
}

// CanFix returns false.
func (c *BinaryCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *BinaryCheck) Fix(_ *CheckContext) error { return nil }

// --- Session checks (skipped when controller is running) ---

// SessionRegistry reads the open session rows from the store the city keeps
// its sessions in and returns each row's runtime session name mapped to the
// qualified name of the agent it runs. It leaves out a row whose agent or
// named session is no longer configured, so that row's runtime stays an
// orphan. The runtime names a pool instance or a bead-named session after its
// session row, not after agent.SessionNameFor, so the session checks read the
// registry to know which running sessions the city accounts for. A nil
// SessionRegistry knows only the agent.SessionNameFor names.
type SessionRegistry func() (map[string]string, error)

func (r SessionRegistry) read() (map[string]string, error) {
	if r == nil {
		return nil, nil
	}
	return r()
}

// AgentSessionsCheck verifies non-suspended agents have running sessions.
type AgentSessionsCheck struct {
	cfg             *config.City
	cityName        string
	sessionTemplate string
	sp              runtime.Provider
	registry        SessionRegistry
}

// NewAgentSessionsCheck creates a check for agent session liveness. An agent
// has a session when a registry session mapped to it is running, or when its
// agent.SessionNameFor name is.
func NewAgentSessionsCheck(cfg *config.City, cityName, sessionTemplate string, sp runtime.Provider, registry SessionRegistry) *AgentSessionsCheck {
	return &AgentSessionsCheck{cfg: cfg, cityName: cityName, sessionTemplate: sessionTemplate, sp: sp, registry: registry}
}

// Name returns the check identifier.
func (c *AgentSessionsCheck) Name() string { return "agent-sessions" }

// Run checks that each non-suspended agent has a running session.
func (c *AgentSessionsCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	registered, err := c.registry.read()
	if err != nil {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("cannot tell which agents have sessions: reading the session registry: %v", err)
		return r
	}
	byAgent := make(map[string][]string)
	for sn, qn := range registered {
		byAgent[qn] = append(byAgent[qn], sn)
	}
	for _, names := range byAgent {
		sort.Strings(names)
	}
	listed := c.attestedRunning()
	var missing []string
	for _, a := range c.cfg.Agents {
		if a.Suspended {
			continue
		}
		if !c.hasRunningSession(listed, byAgent[a.QualifiedName()], a.QualifiedName()) {
			missing = append(missing, a.QualifiedName())
		}
	}
	if len(missing) == 0 {
		r.Status = StatusOK
		r.Message = "all agent sessions running"
		return r
	}
	r.Status = StatusWarning
	r.Message = fmt.Sprintf("%d agent(s) without sessions", len(missing))
	r.Details = missing
	r.FixHint = "run gc start to reconcile sessions"
	return r
}

// attestedRunning lists the running sessions once, when the provider attests
// that an error-free listing is complete. It returns nil when the listing
// proves no absence: the provider does not attest it, or it failed.
func (c *AgentSessionsCheck) attestedRunning() map[string]bool {
	running, attested, err := runtime.ListRunningWithAttestation(c.sp, "") // per-city socket isolation: all sessions belong to this city
	if !attested || err != nil {
		return nil
	}
	listed := make(map[string]bool, len(running))
	for _, s := range running {
		listed[s] = true
	}
	return listed
}

// hasRunningSession reports whether one of the agent's registry sessions, or
// its agent.SessionNameFor name, is running. A name absent from an attested
// listing is not running and is not probed; any other name is confirmed through
// IsRunning, stopping at the first running session.
func (c *AgentSessionsCheck) hasRunningSession(listed map[string]bool, registered []string, qualifiedName string) bool {
	names := append(append([]string(nil), registered...), agent.SessionNameFor(c.cityName, qualifiedName, c.sessionTemplate))
	for _, sn := range names {
		if listed != nil && !listed[sn] {
			continue
		}
		if c.sp.IsRunning(sn) {
			return true
		}
	}
	return false
}

// CanFix returns false.
func (c *AgentSessionsCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *AgentSessionsCheck) Fix(_ *CheckContext) error { return nil }

// ZombieSessionsCheck finds sessions that are alive but the agent process is dead.
type ZombieSessionsCheck struct {
	cfg             *config.City
	cityName        string
	sessionTemplate string
	sp              runtime.Provider
}

// NewZombieSessionsCheck creates a check for zombie sessions.
func NewZombieSessionsCheck(cfg *config.City, cityName, sessionTemplate string, sp runtime.Provider) *ZombieSessionsCheck {
	return &ZombieSessionsCheck{cfg: cfg, cityName: cityName, sessionTemplate: sessionTemplate, sp: sp}
}

// Name returns the check identifier.
func (c *ZombieSessionsCheck) Name() string { return "zombie-sessions" }

// Run checks for sessions where the session exists but the agent process is dead.
func (c *ZombieSessionsCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	var zombies []string
	for _, a := range c.cfg.Agents {
		if a.Suspended || len(a.ProcessNames) == 0 {
			continue
		}
		sn := agent.SessionNameFor(c.cityName, a.QualifiedName(), c.sessionTemplate)
		if c.sp.IsRunning(sn) && !c.sp.ProcessAlive(sn, a.ProcessNames) {
			zombies = append(zombies, sn)
		}
	}
	if len(zombies) == 0 {
		r.Status = StatusOK
		r.Message = "no zombie sessions"
		return r
	}
	r.Status = StatusWarning
	r.Message = fmt.Sprintf("%d zombie session(s)", len(zombies))
	r.Details = zombies
	return r
}

// CanFix returns true — zombie sessions can be killed.
func (c *ZombieSessionsCheck) CanFix() bool { return true }

// Fix kills all zombie sessions. It refuses while a controller is running
// (GH#5742): the controller's own health patrol already reconciles zombie
// sessions, and an uncoordinated Stop here would race it. A zombie that is
// already gone when Fix stops it — its tmux server died after the observation —
// is fixed, so Fix stops through runtime.StopForCleanup and reports only a
// stop that failed to remove a session.
func (c *ZombieSessionsCheck) Fix(ctx *CheckContext) error {
	if IsControllerRunning(ctx.CityPath) {
		return errControllerRunningFixSkipped
	}
	for _, a := range c.cfg.Agents {
		if a.Suspended || len(a.ProcessNames) == 0 {
			continue
		}
		sn := agent.SessionNameFor(c.cityName, a.QualifiedName(), c.sessionTemplate)
		if c.sp.IsRunning(sn) && !c.sp.ProcessAlive(sn, a.ProcessNames) {
			if err := runtime.StopForCleanup(c.sp, sn); err != nil {
				return fmt.Errorf("killing zombie session %q: %w", sn, err)
			}
		}
	}
	return nil
}

// OrphanSessionsCheck finds running sessions that neither a configured agent
// nor an open session registry row accounts for.
type OrphanSessionsCheck struct {
	cfg             *config.City
	cityName        string
	sessionTemplate string
	sp              runtime.Provider
	registry        SessionRegistry
}

// NewOrphanSessionsCheck creates a check for orphaned sessions. A running
// session is accounted for when it carries a configured agent's
// agent.SessionNameFor name or an open registry row's session name.
func NewOrphanSessionsCheck(cfg *config.City, cityName, sessionTemplate string, sp runtime.Provider, registry SessionRegistry) *OrphanSessionsCheck {
	return &OrphanSessionsCheck{cfg: cfg, cityName: cityName, sessionTemplate: sessionTemplate, sp: sp, registry: registry}
}

// expectedSessions returns every session name the city accounts for: each
// configured agent's agent.SessionNameFor name and each open registry row's
// session name. It reads the registry afresh, so a caller that lists the
// running sessions first never takes a session whose row was written meanwhile
// for an orphan.
func (c *OrphanSessionsCheck) expectedSessions() (map[string]bool, error) {
	registered, err := c.registry.read()
	if err != nil {
		return nil, fmt.Errorf("reading the session registry: %w", err)
	}
	expected := make(map[string]bool, len(c.cfg.Agents)+len(registered))
	for _, a := range c.cfg.Agents {
		expected[agent.SessionNameFor(c.cityName, a.QualifiedName(), c.sessionTemplate)] = true
	}
	for sn := range registered {
		expected[sn] = true
	}
	return expected, nil
}

// Name returns the check identifier.
func (c *OrphanSessionsCheck) Name() string { return "orphan-sessions" }

// Run finds running sessions that neither a configured agent's
// agent.SessionNameFor name nor an open registry row of a configured agent
// accounts for.
func (c *OrphanSessionsCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	prefix := "" // per-city socket isolation: all sessions belong to this city
	running, err := c.sp.ListRunning(prefix)
	partialList := runtime.IsPartialListError(err)
	if err != nil && !partialList {
		r.Status = StatusError
		r.Message = fmt.Sprintf("listing sessions: %v", err)
		return r
	}

	expected, registryErr := c.expectedSessions()
	if registryErr != nil {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("cannot tell which sessions are orphaned: %v", registryErr)
		return r
	}

	var orphans []string
	for _, s := range running {
		if !expected[s] {
			orphans = append(orphans, s)
		}
	}

	if len(orphans) == 0 {
		if partialList {
			r.Status = StatusWarning
			r.Message = fmt.Sprintf("listing sessions partially failed: %v", err)
			return r
		}
		r.Status = StatusOK
		r.Message = "no orphaned sessions"
		return r
	}
	r.Status = StatusWarning
	if partialList {
		r.Message = fmt.Sprintf("listing sessions partially failed: %v (%d visible orphaned session(s))", err, len(orphans))
	} else {
		r.Message = fmt.Sprintf("%d orphaned session(s)", len(orphans))
	}
	r.Details = orphans
	return r
}

// CanFix returns true — orphan sessions can be killed.
func (c *OrphanSessionsCheck) CanFix() bool { return true }

// Fix kills all orphaned sessions. It refuses while a controller is running
// (GH#5742): the controller's own health patrol already reconciles orphan
// sessions, and an uncoordinated Stop here would race it. Like
// ZombieSessionsCheck.Fix, it stops through runtime.StopForCleanup, so an
// orphan whose tmux server died after the listing counts as removed. It stops
// nothing when the session registry cannot be read: every bead-named session
// would otherwise look orphaned.
func (c *OrphanSessionsCheck) Fix(ctx *CheckContext) error {
	if IsControllerRunning(ctx.CityPath) {
		return errControllerRunningFixSkipped
	}
	prefix := "" // per-city socket isolation: all sessions belong to this city
	running, err := c.sp.ListRunning(prefix)
	if runtime.IsPartialListError(err) {
		return fmt.Errorf("listing sessions partially failed: %w", err)
	}
	if err != nil {
		return err
	}
	expected, err := c.expectedSessions()
	if err != nil {
		return fmt.Errorf("stopping no session: %w", err)
	}
	for _, s := range running {
		if !expected[s] {
			if err := runtime.StopForCleanup(c.sp, s); err != nil {
				return fmt.Errorf("killing orphan session %q: %w", s, err)
			}
		}
	}
	return nil
}

// --- Data checks ---

// BeadsStoreCheck verifies the bead store opens and Ping succeeds, and warns
// when the store selection silently fell back to the fork-per-op BdStore
// (gastownhall/gascity#4245) instead of the native store.
type BeadsStoreCheck struct {
	cityPath string
	newStore func(cityPath string) (beads.StoreOpenResult, error)
}

// NewBeadsStoreCheck creates a check for the bead store.
// newStore is a factory that opens a store from the city path and reports
// the native/fallback selection diagnostic alongside it.
func NewBeadsStoreCheck(cityPath string, newStore func(string) (beads.StoreOpenResult, error)) *BeadsStoreCheck {
	return &BeadsStoreCheck{cityPath: cityPath, newStore: newStore}
}

// Name returns the check identifier.
func (c *BeadsStoreCheck) Name() string { return "beads-store" }

// Run opens the store and pings it to verify accessibility. A successful
// open that silently fell back to BdStore (fork-per-op, dramatically more
// expensive than the native store) surfaces as a warning naming the
// preflight gate and reason, instead of looking identically healthy to a
// native-store city.
func (c *BeadsStoreCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if pending := pendingScopeInitResult(c.Name(), c.cityPath, c.cityPath); pending != nil {
		return pending
	}
	target, fixHint, active, err := validateBDStoreTarget(c.cityPath, c.cityPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("resolve dolt target: %v", err)
		if active {
			r.FixHint = fixHint
		}
		return r
	}
	if active {
		if !strings.EqualFold(target.DoltMode, "proxied-server") || target.External {
			addr, conn, err := dialDoltTarget(target)
			if err != nil {
				r.Status = StatusError
				r.Message = fmt.Sprintf("dolt server not reachable at %s", addr)
				r.FixHint = doltServerFixHint(target)
				return r
			}
			conn.Close() //nolint:errcheck // best-effort close
		}
	}
	result, err := c.newStore(c.cityPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("store open failed: %v", err)
		return r
	}
	pingErr := result.Store.Ping()
	// The structured half of the answer, for the consumers that must not parse
	// the message below. On a proxied scope it carries gc's read-only account
	// of bd's proxy — the record, the liveness verdict and its evidence, the
	// idle policy and both schema cursors — which is what the native-over-proxy
	// work has to be able to observe before it may use any of it.
	//
	// On the proxied-native lane it ALSO carries the store open's own account of
	// bd's proxy — the generation it pinned, the verdict if it refused, whether
	// the handle has since dropped to bd — projected from the same diagnostic the
	// message below is built from, and sitting beside the independent endpoint
	// account so a disagreement between the two is visible rather than averaged.
	//
	// It is the account the handle gives NOW, not only the one the open gave.
	// The store doctor holds has been through wrapStoreWithBeadPolicies, which
	// embeds the Store interface and therefore strips the wrapper's own methods;
	// beads.LiveProxiedDiagnostic asks through the unwrap seam that wrapper
	// participates in, and falls back to the open-time account for every store
	// that carries no split store — which is every store on every other lane, so
	// their payload is byte-identical to today's.
	//
	// The difference is the whole point: a handle that stood down after the open
	// (a migration under a controller store, a proxy that went away) reports
	// itself native forever if the payload is only ever the open's account, and
	// a demoted city reading as healthy is the one thing `gc doctor` must not
	// say.
	proxied := beads.LiveProxiedDiagnostic(result.Store, result.Diagnostic.Proxied)
	r.Payload = newBeadsStorePayload(c.cityPath, target, beadsStoreDiagnostic{
		Store:           result.Diagnostic.Store,
		PreflightGate:   result.Diagnostic.PreflightGate,
		PreflightReason: result.Diagnostic.PreflightReason,
		Proxied:         proxied,
	})
	// The ping is reported AFTER the payload is built, not instead of it
	// (council B-F2). Returning on the ping error dropped the whole proxied
	// diagnostic block — the generation, the verdict, whether the handle has
	// stood down — on precisely the failure it exists to explain, and left an
	// operator with one line of driver text. The failure is still an error; it
	// now arrives with the evidence attached.
	//
	// It is read after LiveProxiedDiagnostic as well as after newStore, because
	// on the proxied lane a failing Ping is itself a demotion trigger: it runs
	// through withReadRetry, so its verdict stands the native leaf down, and the
	// diagnostic must be the account the handle gives once that has happened.
	if pingErr != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("store ping failed: %v", pingErr)
		return r
	}
	if result.Diagnostic.Store == beads.BeadsStoreNameNativeDoltStore && proxied != nil {
		// The proxied-native lane. The store name is NativeDoltStore because that
		// is what serves the reads (design 5.3); the message is what tells an
		// operator that this native store is reading through somebody else's
		// proxy and writing through somebody else's CLI.
		//
		// A handle that has since stood down gets its own line: the open took the
		// lane and the handle lost it, which is a different fact from a scope that
		// never took it, and "native reads over bd proxy" would be a false
		// statement about a store that is forking for every read.
		r.Status = StatusOK
		if proxied.Demoted {
			r.Message = proxiedDemotedStoreMessage(proxied)
			return r
		}
		r.Message = proxiedNativeStoreMessage(proxied)
		return r
	}
	if result.Diagnostic.Store == beads.BeadsStoreNameBdStore && result.Diagnostic.PreflightGate == beads.BeadsGateProxiedProvider {
		// Not a degraded fallback: bd owns the Dolt topology for proxied
		// scopes and the CLI front door is the only supported store.
		r.Status = StatusOK
		r.Message = proxiedFallbackStoreMessage(proxied)
		return r
	}
	if result.Diagnostic.Store == beads.BeadsStoreNameBdStore {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf(
			"beads store running on BdStore fallback (fork-per-op; gate=%s): %s",
			result.Diagnostic.PreflightGate, result.Diagnostic.PreflightReason)
		r.FixHint = "native store unavailable; repair the named preflight gate, then restart the process to pick up native store eligibility"
		return r
	}
	r.Status = StatusOK
	r.Message = "store accessible"
	return r
}

// CanFix returns false.
func (c *BeadsStoreCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *BeadsStoreCheck) Fix(_ *CheckContext) error { return nil }

// dialDoltTarget probes the transport selected by the canonical connection
// contract. A Unix socket is authoritative when present; otherwise host/port
// identifies the TCP endpoint. Callers own the returned connection.
func dialDoltTarget(target contract.DoltConnectionTarget) (string, net.Conn, error) {
	network, addr := "tcp", net.JoinHostPort(target.Host, target.Port)
	if target.Socket != "" {
		network, addr = "unix", target.Socket
	}
	conn, err := net.DialTimeout(network, addr, 2*time.Second)
	return addr, conn, err
}

// BDSplitStoreCheck warns when legacy bd embedded/server store directories
// coexist and the inactive store still contains Dolt data.
type BDSplitStoreCheck struct {
	cityPath  string
	name      string
	scopePath string
}

// NewBDSplitStoreCheck creates a city-level split-store check.
func NewBDSplitStoreCheck(scopePath string) *BDSplitStoreCheck {
	return &BDSplitStoreCheck{cityPath: scopePath, name: "bd-split-store", scopePath: scopePath}
}

// NewRigBDSplitStoreCheck creates a rig-level split-store check.
func NewRigBDSplitStoreCheck(cityPath string, rig config.Rig) *BDSplitStoreCheck {
	return &BDSplitStoreCheck{cityPath: cityPath, name: "rig:" + rig.Name + ":bd-split-store", scopePath: rig.Path}
}

// Name returns the check identifier.
func (c *BDSplitStoreCheck) Name() string { return c.name }

// Run detects legacy split bd store directories and reports inactive Dolt repos.
func (c *BDSplitStoreCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	beadsDir := filepath.Join(c.scopePath, ".beads")
	serverDir := filepath.Join(beadsDir, "dolt")
	embeddedDir := filepath.Join(beadsDir, "embeddeddolt")

	serverExists := splitStoreDirExists(serverDir)
	embeddedExists := splitStoreDirExists(embeddedDir)
	if !serverExists || !embeddedExists {
		if unread := c.unreadStoreBesideTheActiveOne(beadsDir, serverDir, embeddedDir); unread != nil {
			return unread
		}
		r.Status = StatusOK
		r.Message = "no legacy split store detected"
		return r
	}

	serverRepos, serverErr := doltReposUnder(serverDir)
	embeddedRepos, embeddedErr := doltReposUnder(embeddedDir)
	if serverErr != nil || embeddedErr != nil {
		r.Status = StatusWarning
		r.Message = "could not inspect legacy bd split store directories"
		r.FixHint = "inspect .beads/dolt and .beads/embeddeddolt manually before deleting either directory"
		if serverErr != nil {
			r.Details = append(r.Details, fmt.Sprintf("scan .beads/dolt: %v", serverErr))
		}
		if embeddedErr != nil {
			r.Details = append(r.Details, fmt.Sprintf("scan .beads/embeddeddolt: %v", embeddedErr))
		}
		return r
	}

	activeSource, activeStore := c.activeBDStore(beadsDir)
	if activeStore == "" {
		if len(serverRepos)+len(embeddedRepos) == 0 {
			r.Status = StatusOK
			r.Message = "legacy split store directories present but no Dolt repos found"
			return r
		}
		r.Status = StatusWarning
		r.Message = "legacy split store detected: both .beads/dolt and .beads/embeddeddolt contain or may contain data, but no active local store was identified"
		r.Details = splitStoreDetails("unknown", activeSource, serverRepos, embeddedRepos)
		r.FixHint = splitStoreFixHint("unknown")
		return r
	}

	inactiveStore := "embeddeddolt"
	inactiveRepos := embeddedRepos
	if activeStore == "embeddeddolt" {
		inactiveStore = "dolt"
		inactiveRepos = serverRepos
	}
	if len(inactiveRepos) == 0 {
		r.Status = StatusOK
		r.Message = "legacy split store directories present but inactive store is empty"
		return r
	}

	r.Status = StatusWarning
	r.Message = fmt.Sprintf("legacy split store detected: active .beads/%s (%s), inactive .beads/%s contains %d Dolt repo(s)", activeStore, activeSource, inactiveStore, len(inactiveRepos))
	r.Details = splitStoreDetails(activeStore, activeSource, serverRepos, embeddedRepos)
	r.FixHint = splitStoreFixHint(activeStore)
	return r
}

// unreadStoreBesideTheActiveOne reports a bead database sitting in the mode
// directory the scope's metadata does NOT point at, when the mode it does point
// at has no directory of its own yet.
//
// That shape is the one gc's own storage-mode change produces, and it is the
// one the announcement steers here for: canonicalizing an embedded workspace to
// server mode re-points the ledger before any .beads/dolt exists, so the
// both-directories test above answers "no legacy split store detected" for
// exactly the scope that has one. A diagnostic an operator is told to run and
// which reports OK on the state they were warned about is worse than no
// diagnostic — it converts a real warning into a false all-clear.
//
// The evidential standard is the one this check already applies: a `.dolt`
// repository under the inactive mode's directory, without opening it. A
// repository `bd init` created and never wrote to reports the same as a
// populated one, which is why this is a WARNING that names both paths and never
// an error — see splitStoreDetails for the recovery it prescribes.
//
// It answers nothing when the active store is unidentifiable, when the inactive
// directory is absent, or when it holds no repository: each of those is a scope
// with one ledger, which is the ordinary case.
func (c *BDSplitStoreCheck) unreadStoreBesideTheActiveOne(beadsDir, serverDir, embeddedDir string) *CheckResult {
	activeSource, activeStore := c.activeBDStore(beadsDir)
	inactiveStore, inactiveDir := "embeddeddolt", embeddedDir
	switch activeStore {
	case "dolt":
	case "embeddeddolt":
		inactiveStore, inactiveDir = "dolt", serverDir
	default:
		return nil
	}
	if !splitStoreDirExists(inactiveDir) {
		return nil
	}
	inactiveRepos, err := doltReposUnder(inactiveDir)
	if err != nil || len(inactiveRepos) == 0 {
		return nil
	}
	serverRepos, embeddedRepos := inactiveRepos, []string(nil)
	if inactiveStore == "embeddeddolt" {
		serverRepos, embeddedRepos = nil, inactiveRepos
	}
	return &CheckResult{
		Name:   c.Name(),
		Status: StatusWarning,
		Message: fmt.Sprintf("unread bead database beside the active store: active .beads/%s (%s), unread .beads/%s contains %d Dolt repo(s)",
			activeStore, activeSource, inactiveStore, len(inactiveRepos)),
		Details: splitStoreDetails(activeStore, activeSource, serverRepos, embeddedRepos),
		FixHint: splitStoreFixHint(activeStore),
	}
}

// CanFix returns false; reconciliation requires explicit user review.
func (c *BDSplitStoreCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *BDSplitStoreCheck) Fix(_ *CheckContext) error { return nil }

func (c *BDSplitStoreCheck) activeBDStore(beadsDir string) (string, string) {
	activeSource, activeStore := activeBDStoreFromMetadata(filepath.Join(beadsDir, "metadata.json"))
	if c.cityPath == "" {
		return activeSource, activeStore
	}
	if !scopeUsesBDDoltStore(c.cityPath, c.scopePath) {
		return activeSource, ""
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, c.cityPath, c.scopePath, "")
	if err != nil {
		if source, ok := c.rawNonLocalEndpointSource(); ok {
			return source, ""
		}
		if source, ok := c.rawCityNonLocalEndpointSource(); ok {
			return source, ""
		}
		return activeSource, activeStore
	}
	if resolved.Kind != contract.ScopeConfigAuthoritative {
		if source, ok := c.rawCityNonLocalEndpointSource(); ok {
			return source, ""
		}
		return activeSource, activeStore
	}
	switch resolved.State.EndpointOrigin {
	case contract.EndpointOriginManagedCity:
		if sameDoctorScope(c.cityPath, c.scopePath) {
			return "canonical endpoint_origin=" + string(resolved.State.EndpointOrigin), "dolt"
		}
		return "canonical endpoint_origin=" + string(resolved.State.EndpointOrigin), ""
	case contract.EndpointOriginCityCanonical, contract.EndpointOriginExplicit, contract.EndpointOriginInheritedCity:
		return "canonical endpoint_origin=" + string(resolved.State.EndpointOrigin), ""
	default:
		return activeSource, activeStore
	}
}

func (c *BDSplitStoreCheck) rawNonLocalEndpointSource() (string, bool) {
	return rawNonLocalEndpointSource(c.scopePath)
}

func (c *BDSplitStoreCheck) rawCityNonLocalEndpointSource() (string, bool) {
	if sameDoctorScope(c.cityPath, c.scopePath) {
		return "", false
	}
	return rawNonLocalEndpointSource(c.cityPath)
}

func rawNonLocalEndpointSource(scopePath string) (string, bool) {
	cfg, ok, err := contract.ReadConfigState(fsys.OSFS{}, filepath.Join(scopePath, ".beads", "config.yaml"))
	if err != nil || !ok {
		return "", false
	}
	switch cfg.EndpointOrigin {
	case contract.EndpointOriginCityCanonical, contract.EndpointOriginExplicit, contract.EndpointOriginInheritedCity:
		return "canonical endpoint_origin=" + string(cfg.EndpointOrigin), true
	default:
		return "", false
	}
}

func activeBDStoreFromMetadata(path string) (string, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	var meta struct {
		Database string `json:"database"`
		Backend  string `json:"backend"`
		DoltMode string `json:"dolt_mode"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", ""
	}
	mode := strings.ToLower(strings.TrimSpace(meta.DoltMode))
	database := strings.ToLower(strings.TrimSpace(meta.Database))
	backend := strings.ToLower(strings.TrimSpace(meta.Backend))
	declaresNonDoltStore := (database != "" && database != "dolt") || (backend != "" && backend != "dolt")
	declaresDoltStore := database == "dolt" || backend == "dolt"
	if mode != "" && declaresNonDoltStore && !declaresDoltStore {
		return mode, ""
	}
	switch mode {
	case "server":
		return "metadata.json dolt_mode=" + mode, "dolt"
	case "embedded", "local":
		return "metadata.json dolt_mode=" + mode, "embeddeddolt"
	default:
		return mode, ""
	}
}

func sameDoctorScope(a, b string) bool {
	return pathutil.SamePath(a, b)
}

func splitStoreDetails(activeStore, activeSource string, serverRepos, embeddedRepos []string) []string {
	activeLine := "active store: unknown"
	recoveryLine := "recovery: export from copies of the legacy stores, review with bd import --dry-run, then import into the current or intended active store"
	if activeStore != "unknown" && activeStore != "" {
		activeLine = fmt.Sprintf("active store: .beads/%s (%s)", activeStore, activeSource)
		recoveryLine = "recovery: export from a copy of the inactive store, review with bd import --dry-run, then import into the active store"
	}
	details := []string{
		activeLine,
		fmt.Sprintf(".beads/dolt repositories: %s", describeRepoList(serverRepos)),
		fmt.Sprintf(".beads/embeddeddolt repositories: %s", describeRepoList(embeddedRepos)),
		recoveryLine,
	}
	return details
}

// splitStoreFixHint prescribes the reconciliation, and names what the operator
// will see while they are in the middle of it.
//
// "Keep both directories until reconciled" parks a scope in the exact shape
// BdStore's read-time guard notices (internal/beads/unread_store_notice.go): an
// active store with no rows beside a second bead database. That guard is a
// notice and never a refusal precisely so this advice stays safe to follow —
// but an operator who takes it and then sees an unexplained line on every empty
// `gc ready` has been sent into a state the diagnostic did not warn them about.
// Naming the override here is what keeps the two from contradicting each other.
//
// The bound stated here is the one the guard actually holds: once per scope per
// process. A `gc` command is one process, so an operator sees it once per
// command; a supervisor sees it once for the life of the daemon.
func splitStoreFixHint(activeStore string) string {
	silence := "; keep both directories until reconciled — while both exist, an empty whole-ledger read from this scope prints one notice per gc process, which " +
		beads.AllowUnreadStoreReadEnvVar + "=1 silences"
	if activeStore == "" || activeStore == "unknown" {
		return "export from each legacy store into backup JSONL, review with bd import --dry-run, then import into the current or intended active store" + silence
	}
	return "export from the inactive store into a backup JSONL, review with bd import --dry-run, then import into the active store" + silence
}

func describeRepoList(repos []string) string {
	if len(repos) == 0 {
		return "(none)"
	}
	return strings.Join(repos, ", ")
}

func doltReposUnder(root string) ([]string, error) {
	var repos []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if d.Name() == ".dolt" {
			return filepath.SkipDir
		}
		if !splitStoreDirExists(filepath.Join(path, ".dolt")) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			rel = filepath.Base(path)
		}
		repos = append(repos, filepath.ToSlash(rel))
		return filepath.SkipDir
	})
	sort.Strings(repos)
	return repos, err
}

func splitStoreDirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// scopeIsLibraryExtensionForDoctor reports whether scopeRoot's own
// .beads/metadata.json names a backend the linked beads library registered as
// a self-sufficient extension (contract.IsLibraryExtensionBackend: "http"
// once gc registered it at startup) and carries no storage-binding fields:
// the folder `bd connect` leaves. The store factory opens such a scope in
// process through the library, so it has no Dolt endpoint, runtime state or
// server for a doctor check to resolve or dial.
func scopeIsLibraryExtensionForDoctor(scopeRoot string) bool {
	if strings.TrimSpace(scopeRoot) == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil {
		return false
	}
	var meta struct {
		Backend         string          `json:"backend"`
		StorageEndpoint json.RawMessage `json:"storage_endpoint"`
		StorageDatabase json.RawMessage `json:"storage_database"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return false
	}
	if len(meta.StorageEndpoint) != 0 || len(meta.StorageDatabase) != 0 {
		return false
	}
	return contract.IsLibraryExtensionBackend(strings.TrimSpace(meta.Backend))
}

func validateBDStoreTarget(cityPath, scopeRoot string) (contract.DoltConnectionTarget, string, bool, error) {
	if !scopeUsesBDDoltStore(cityPath, scopeRoot) {
		return contract.DoltConnectionTarget{}, "", false, nil
	}
	// A `bd connect`ed scope the library opens in process has no Dolt target:
	// its store is the bd serve its sidecar names. The store open and ping the
	// caller runs next are what check it.
	if scopeIsLibraryExtensionForDoctor(resolveDoctorScopePath(cityPath, scopeRoot)) {
		return contract.DoltConnectionTarget{}, "", false, nil
	}
	if scopeUsesBDDoltliteStore(cityPath, scopeRoot) {
		return contract.DoltConnectionTarget{}, "", false, nil
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil {
		return contract.DoltConnectionTarget{}, "reconcile the canonical Dolt endpoint", true, err
	}
	if resolved.Kind == contract.ScopeConfigMissing {
		return contract.DoltConnectionTarget{}, "", false, nil
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot)
	if err != nil {
		return contract.DoltConnectionTarget{}, fixHintForBDScopeResolution(cityPath, resolved), true, err
	}
	return target, "", true, nil
}

func fixHintForBDScopeResolution(cityPath string, resolved contract.ScopeConfigResolution) string {
	if resolved.Kind == contract.ScopeConfigAuthoritative {
		origin := resolved.State.EndpointOrigin
		if origin == contract.EndpointOriginInheritedCity {
			if cityState, ok, err := contract.ResolveAuthoritativeConfigState(fsys.OSFS{}, cityPath, cityPath, ""); err == nil && ok {
				origin = cityState.EndpointOrigin
			}
		}
		return doltServerFixHint(contract.DoltConnectionTarget{EndpointOrigin: origin})
	}
	return resolveDoltServerFixHint(fsys.OSFS{}, cityPath)
}

func providerUsesBDDoltStore(provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" || provider == "bd" {
		return true
	}
	if strings.HasPrefix(provider, "exec:") && doctorExecProviderBase(provider) == "gc-beads-bd" {
		return true
	}
	return false
}

func scopeUsesBDDoltliteStore(cityPath, scopePath string) bool {
	if backend := strings.TrimSpace(os.Getenv("GC_BEADS_BACKEND")); strings.EqualFold(backend, "doltlite") {
		scopedRoot := strings.TrimSpace(os.Getenv("GC_BEADS_SCOPE_ROOT"))
		if scopedRoot == "" || sameDoctorScope(resolveDoctorScopePath(cityPath, scopedRoot), resolveDoctorScopePath(cityPath, scopePath)) {
			return true
		}
	}
	cfg, err := config.Load(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(cfg.Beads.Backend), "doltlite")
}

func doctorExecProviderBase(provider string) string {
	script := strings.TrimSpace(strings.TrimPrefix(provider, "exec:"))
	return strings.TrimSuffix(filepath.Base(script), ".sh")
}

func effectiveDoctorBeadsProvider(cityPath string) string {
	if v := strings.TrimSpace(os.Getenv("GC_BEADS")); v != "" {
		return v
	}
	return configuredDoctorBeadsProvider(cityPath)
}

func configuredDoctorBeadsProvider(cityPath string) string {
	cfg, err := config.Load(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return "bd"
	}
	return cfg.Beads.Provider
}

func scopeUsesBDDoltStore(cityPath, scopePath string) bool {
	resolvedScope := resolveDoctorScopePath(cityPath, scopePath)
	if explicit, ok := scopedDoctorBeadsProviderOverride(cityPath, resolvedScope); ok {
		return providerUsesBDDoltStore(explicit)
	}
	provider := effectiveDoctorBeadsProvider(cityPath)
	if strings.TrimSpace(os.Getenv("GC_BEADS_SCOPE_ROOT")) != "" {
		provider = configuredDoctorBeadsProvider(cityPath)
	}
	if sameDoctorScope(resolvedScope, cityPath) {
		return providerUsesBDDoltStore(provider)
	}
	if strings.HasPrefix(strings.TrimSpace(provider), "exec:") && !providerUsesBDDoltStore(provider) {
		return false
	}
	if doctorScopeHasBDMetadata(resolvedScope) {
		return true
	}
	if doctorScopeHasFileStoreMarker(resolvedScope) {
		return false
	}
	return providerUsesBDDoltStore(provider)
}

func scopedDoctorBeadsProviderOverride(cityPath, scopePath string) (string, bool) {
	provider := strings.TrimSpace(os.Getenv("GC_BEADS"))
	if provider == "" {
		return "", false
	}
	scopedRoot := strings.TrimSpace(os.Getenv("GC_BEADS_SCOPE_ROOT"))
	if scopedRoot == "" {
		return provider, true
	}
	if sameDoctorScope(resolveDoctorScopePath(cityPath, scopedRoot), scopePath) {
		return provider, true
	}
	return "", false
}

func resolveDoctorScopePath(cityPath, scopePath string) string {
	scopePath = strings.TrimSpace(scopePath)
	if scopePath == "" {
		scopePath = cityPath
	}
	if !filepath.IsAbs(scopePath) {
		scopePath = filepath.Join(cityPath, scopePath)
	}
	return filepath.Clean(scopePath)
}

func doctorScopeHasBDMetadata(scopePath string) bool {
	info, err := os.Stat(filepath.Join(scopePath, ".beads", "metadata.json"))
	return err == nil && !info.IsDir()
}

func doctorScopeHasFileStoreMarker(scopePath string) bool {
	if doctorScopeHasBDMetadata(scopePath) {
		return false
	}
	info, err := os.Stat(filepath.Join(scopePath, ".gc", "beads.json"))
	return err == nil && !info.IsDir()
}

// scopeNonDoltBackend reports the backend a scope's .beads/metadata.json names
// when that backend is not Dolt, so a Dolt-only check can answer "not
// applicable" instead of dialing a server that does not exist. It decides from
// metadata alone and names no backend: "is Dolt" is contract.IsDoltBackend, the
// predicate the store factory and the provider lifecycle route on, so every
// spelling they serve as Dolt ("dolt", "bd", in any case) keeps its dial and
// any other name is not Dolt. Metadata that names nothing, or cannot be read,
// stays with the Dolt checks: an unnamed backend is the Dolt default, and an
// unreadable file must not silence a check that would report it.
func scopeNonDoltBackend(scopeRoot string) (string, bool) {
	backend, named, err := contract.ReadMetadataBackend(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil || !named || contract.IsDoltBackend(backend) {
		return "", false
	}
	return backend, true
}

// nonDoltScopeResult is the not-applicable answer for a Dolt-server check on a
// scope bound to a non-Dolt backend.
func nonDoltScopeResult(name, backend string) *CheckResult {
	return &CheckResult{
		Name:    name,
		Status:  StatusOK,
		Message: fmt.Sprintf("not applicable (beads backend %q is not Dolt)", backend),
	}
}

// DoltServerCheck verifies the dolt server is running and reachable.
type DoltServerCheck struct {
	cityPath string
	skip     bool
}

// NewDoltServerCheck creates a check for the dolt server.
// If skip is true, the check returns OK (dolt not needed).
func NewDoltServerCheck(cityPath string, skip bool) *DoltServerCheck {
	return &DoltServerCheck{cityPath: cityPath, skip: skip}
}

// Name returns the check identifier.
func (c *DoltServerCheck) Name() string { return "dolt-server" }

// Run checks if the dolt server is running and reachable via TCP.
func (c *DoltServerCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip {
		r.Status = StatusOK
		r.Message = "skipped (file backend or GC_DOLT=skip)"
		return r
	}
	if scopeUsesBDDoltliteStore(c.cityPath, c.cityPath) {
		r.Status = StatusOK
		r.Message = "not required (bd backend=doltlite)"
		return r
	}
	if backend, ok := scopeNonDoltBackend(c.cityPath); ok {
		return nonDoltScopeResult(c.Name(), backend)
	}
	if pending := pendingScopeInitResult(c.Name(), c.cityPath, c.cityPath); pending != nil {
		return pending
	}

	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, c.cityPath, c.cityPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("resolve dolt target: %v", err)
		r.FixHint = withManagedDoltInfraScopeHint(c.cityPath, resolveDoltServerFixHint(fsys.OSFS{}, c.cityPath))
		return r
	}
	if target.DoltMode == "proxied-server" && target.Host == "" && target.Port == "" && target.Socket == "" {
		r.Status = StatusOK
		r.Message = "managed by beads proxied-server provider"
		return r
	}
	addr, conn, err := dialDoltTarget(target)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt server not reachable at %s", addr)
		r.FixHint = doltServerFixHint(target)
		if target.EndpointOrigin == contract.EndpointOriginManagedCity {
			r.FixHint = withManagedDoltInfraScopeHint(c.cityPath, r.FixHint)
		}
		return r
	}
	conn.Close() //nolint:errcheck // best-effort close

	r.Status = StatusOK
	r.Message = fmt.Sprintf("reachable on %s", addr)
	return r
}

// CanFix returns false.
func (c *DoltServerCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *DoltServerCheck) Fix(_ *CheckContext) error { return nil }

// RigDoltServerCheck verifies a rig-local explicit Dolt endpoint is reachable.
type RigDoltServerCheck struct {
	cityPath string
	rig      config.Rig
	skip     bool
}

// NewRigDoltServerCheck creates a check for an explicit rig Dolt endpoint.
func NewRigDoltServerCheck(cityPath string, rig config.Rig, skip bool) *RigDoltServerCheck {
	return &RigDoltServerCheck{cityPath: cityPath, rig: rig, skip: skip}
}

// Name returns the check identifier.
func (c *RigDoltServerCheck) Name() string { return "rig:" + c.rig.Name + ":dolt-server" }

// Run checks if an explicit rig Dolt endpoint is reachable. Inherited rigs are
// handled by the city-level DoltServerCheck and therefore skip here.
func (c *RigDoltServerCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip {
		r.Status = StatusOK
		r.Message = "skipped (file backend or GC_DOLT=skip)"
		return r
	}
	rigPath := c.rig.Path
	if !filepath.IsAbs(rigPath) {
		rigPath = filepath.Join(c.cityPath, rigPath)
	}
	if scopeUsesBDDoltliteStore(c.cityPath, rigPath) {
		r.Status = StatusOK
		r.Message = "not required (bd backend=doltlite)"
		return r
	}
	if backend, ok := scopeNonDoltBackend(rigPath); ok {
		return nonDoltScopeResult(c.Name(), backend)
	}
	if pending := pendingScopeInitResult(c.Name(), c.cityPath, rigPath); pending != nil {
		return pending
	}
	if err := contract.ValidateInheritedCityEndpointMirror(fsys.OSFS{}, c.cityPath, rigPath); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("inherited city endpoint drift: %v", err)
		r.FixHint = "reconcile the inherited city endpoint mirror"
		return r
	}
	explicit, err := contract.ScopeUsesExplicitEndpoint(fsys.OSFS{}, c.cityPath, rigPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("resolve dolt target: %v", err)
		r.FixHint = "reconcile the canonical external Dolt endpoint"
		return r
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, c.cityPath, rigPath)
	if err != nil {
		if !explicit && contract.IsManagedRuntimeUnavailable(err) {
			r.Status = StatusOK
			r.Message = "inherits city dolt endpoint"
			return r
		}
		r.Status = StatusError
		r.Message = fmt.Sprintf("resolve dolt target: %v", err)
		r.FixHint = "reconcile the canonical external Dolt endpoint"
		return r
	}
	if strings.EqualFold(target.DoltMode, "proxied-server") && target.External {
		addr, conn, dialErr := dialDoltTarget(target)
		if dialErr != nil {
			r.Status = StatusError
			r.Message = fmt.Sprintf("dolt server not reachable at %s", addr)
			r.FixHint = doltServerFixHint(target)
			return r
		}
		conn.Close() //nolint:errcheck // best-effort close
		r.Status = StatusOK
		r.Message = fmt.Sprintf("reachable on %s (proxied-server external)", addr)
		return r
	}
	if strings.EqualFold(target.DoltMode, "proxied-server") && !target.External {
		r.Status = StatusOK
		r.Message = "not required (bd backend=dolt proxied-server)"
		return r
	}
	if !explicit {
		r.Status = StatusOK
		r.Message = "inherits city dolt endpoint"
		return r
	}
	addr, conn, err := dialDoltTarget(target)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt server not reachable at %s", addr)
		r.FixHint = doltServerFixHint(target)
		return r
	}
	conn.Close() //nolint:errcheck // best-effort close

	r.Status = StatusOK
	r.Message = fmt.Sprintf("reachable on %s", addr)
	return r
}

// CanFix returns false.
func (c *RigDoltServerCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *RigDoltServerCheck) Fix(_ *CheckContext) error { return nil }

func resolveDoltServerFixHint(fs fsys.FS, cityPath string) string {
	state, ok, err := contract.ResolveAuthoritativeConfigState(fs, cityPath, cityPath, "")
	if err != nil || !ok {
		return "reconcile the canonical Dolt endpoint"
	}
	return doltServerFixHint(contract.DoltConnectionTarget{EndpointOrigin: state.EndpointOrigin})
}

func doltServerFixHint(target contract.DoltConnectionTarget) string {
	switch target.EndpointOrigin {
	case contract.EndpointOriginManagedCity:
		return "run gc start to start the dolt server"
	case contract.EndpointOriginCityCanonical, contract.EndpointOriginExplicit, contract.EndpointOriginInheritedCity:
		return "reconcile the canonical external Dolt endpoint"
	default:
		return "reconcile the canonical Dolt endpoint"
	}
}

// EventsLogCheck verifies .gc/events.jsonl exists and is writable.
type EventsLogCheck struct{}

// Name returns the check identifier.
func (c *EventsLogCheck) Name() string { return "events-log" }

// Run checks the events log file.
func (c *EventsLogCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	path := filepath.Join(ctx.CityPath, ".gc", "events.jsonl")
	fi, err := os.Stat(path)
	if err != nil {
		r.Status = StatusWarning
		r.Message = "events.jsonl not found (events will not be logged)"
		return r
	}
	// Check writable by opening for append, without blocking a concurrent
	// rotation of the log.
	f, err := livefile.OpenFile(path, os.O_WRONLY|os.O_APPEND, fi.Mode())
	if err != nil {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("events.jsonl not writable: %v", err)
		return r
	}
	f.Close() //nolint:errcheck // best-effort close
	r.Status = StatusOK
	r.Message = "events.jsonl exists and writable"
	return r
}

// CanFix returns false.
func (c *EventsLogCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *EventsLogCheck) Fix(_ *CheckContext) error { return nil }

// --- Controller check (informational) ---

// ControllerCheck reports whether the controller is running.
type ControllerCheck struct {
	cityPath string
	running  bool // pre-computed by caller
}

// NewControllerCheck creates an informational controller status check.
func NewControllerCheck(cityPath string, running bool) *ControllerCheck {
	return &ControllerCheck{cityPath: cityPath, running: running}
}

// Name returns the check identifier.
func (c *ControllerCheck) Name() string { return "controller" }

// Run reports controller status. Always returns OK — both states are valid.
func (c *ControllerCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name(), Status: StatusOK}
	if c.running {
		r.Message = "controller running (sessions managed)"
	} else {
		r.Message = "controller not running (one-shot mode)"
	}
	return r
}

// CanFix returns false.
func (c *ControllerCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *ControllerCheck) Fix(_ *CheckContext) error { return nil }

// --- Per-rig checks ---

// RigPathCheck verifies a rig's path exists and is a directory.
type RigPathCheck struct {
	rig config.Rig
}

// NewRigPathCheck creates a rig path existence check.
func NewRigPathCheck(rig config.Rig) *RigPathCheck {
	return &RigPathCheck{rig: rig}
}

// Name returns the check identifier.
func (c *RigPathCheck) Name() string { return "rig:" + c.rig.Name + ":path" }

// Run checks the rig path exists and is a directory.
func (c *RigPathCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	fi, err := os.Stat(c.rig.Path)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("path %q not found", c.rig.Path)
		return r
	}
	if !fi.IsDir() {
		r.Status = StatusError
		r.Message = fmt.Sprintf("path %q is not a directory", c.rig.Path)
		return r
	}
	r.Status = StatusOK
	r.Message = fmt.Sprintf("path %q exists", c.rig.Path)
	return r
}

// CanFix returns false.
func (c *RigPathCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *RigPathCheck) Fix(_ *CheckContext) error { return nil }

// RigGitCheck verifies a rig's path is a git repository. Non-git is a warning, not error.
type RigGitCheck struct {
	rig config.Rig
}

// NewRigGitCheck creates a rig git repo check.
func NewRigGitCheck(rig config.Rig) *RigGitCheck {
	return &RigGitCheck{rig: rig}
}

// Name returns the check identifier.
func (c *RigGitCheck) Name() string { return "rig:" + c.rig.Name + ":git" }

// Run checks if the rig path is a git repository.
func (c *RigGitCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	gitDir := filepath.Join(c.rig.Path, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		r.Status = StatusWarning
		r.Message = "not a git repository"
		return r
	}
	r.Status = StatusOK
	r.Message = "git repository"
	return r
}

// CanFix returns false.
func (c *RigGitCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *RigGitCheck) Fix(_ *CheckContext) error { return nil }

// RigBeadsCheck verifies a rig's beads store is accessible.
type RigBeadsCheck struct {
	cityPath string
	rig      config.Rig
	newStore func(rigPath string) (beads.Store, error)
}

// NewRigBeadsCheck creates a rig beads store accessibility check.
func NewRigBeadsCheck(cityPath string, rig config.Rig, newStore func(string) (beads.Store, error)) *RigBeadsCheck {
	return &RigBeadsCheck{cityPath: cityPath, rig: rig, newStore: newStore}
}

// Name returns the check identifier.
func (c *RigBeadsCheck) Name() string { return "rig:" + c.rig.Name + ":beads" }

// Run opens the rig's bead store and pings it to verify accessibility.
func (c *RigBeadsCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	rigPath := c.rig.Path
	if !filepath.IsAbs(rigPath) {
		rigPath = filepath.Join(c.cityPath, rigPath)
	}
	if pending := pendingScopeInitResult(c.Name(), c.cityPath, rigPath); pending != nil {
		return pending
	}
	target, fixHint, active, err := validateBDStoreTarget(c.cityPath, rigPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("resolve dolt target: %v", err)
		if active {
			r.FixHint = fixHint
		}
		return r
	}
	proxied := active && targetIsProviderOwnedProxied(target)
	if active && !proxied {
		addr, conn, err := dialDoltTarget(target)
		if err != nil {
			r.Status = StatusError
			r.Message = fmt.Sprintf("dolt server not reachable at %s", addr)
			r.FixHint = doltServerFixHint(target)
			return r
		}
		conn.Close() //nolint:errcheck // best-effort close
	}
	store, err := c.newStore(rigPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("store open failed: %v", err)
		return r
	}
	if err := store.Ping(); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("store ping failed: %v", err)
		return r
	}
	r.Status = StatusOK
	r.Message = "store accessible"
	if proxied {
		// The rig lane has no store-open diagnostic to project: NewRigBeadsCheck
		// takes a factory that returns a bare beads.Store, and rig diagnostics are
		// not retained anywhere today (the city's are, via CityBeadsDiagnostic).
		// So the lane is read off the store itself, which is the one piece of
		// evidence this check does hold.
		r.Message = rigProxiedStoreMessage(store)
	}
	return r
}

// CanFix returns false.
func (c *RigBeadsCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *RigBeadsCheck) Fix(_ *CheckContext) error { return nil }

// --- Pack cache checks ---

// PackCacheCheck verifies all remote pack caches are present.
type PackCacheCheck struct {
	packs    map[string]config.PackSource
	cityPath string
}

// NewPackCacheCheck creates a check for pack cache completeness.
func NewPackCacheCheck(packs map[string]config.PackSource, cityPath string) *PackCacheCheck {
	return &PackCacheCheck{packs: packs, cityPath: cityPath}
}

// Name returns the check identifier.
func (c *PackCacheCheck) Name() string { return "pack-cache" }

// Run checks that each configured pack has a cached pack.toml.
func (c *PackCacheCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	var missing []string
	for name, src := range c.packs {
		cachePath := config.PackCachePath(c.cityPath, name, src)
		topoFile := filepath.Join(cachePath, "pack.toml")
		if _, err := os.Stat(topoFile); err != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		r.Status = StatusOK
		r.Message = fmt.Sprintf("all %d pack cache(s) present", len(c.packs))
		return r
	}
	r.Status = StatusError
	r.Message = fmt.Sprintf("%d pack cache(s) missing", len(missing))
	r.Details = missing
	r.FixHint = "run gc pack fetch"
	return r
}

// CanFix returns false — use gc pack fetch to populate caches.
func (c *PackCacheCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *PackCacheCheck) Fix(_ *CheckContext) error { return nil }

// --- Worktree checks ---

// WorktreeCheck verifies that worktree .git file pointers are valid.
// A worktree's .git file contains "gitdir: /path/to/.git/worktrees/name".
// If the target doesn't exist, the worktree is broken.
type WorktreeCheck struct {
	broken []string // populated by Run for Fix to use
}

// Name returns the check identifier.
func (c *WorktreeCheck) Name() string { return "worktrees" }

// Run walks the configured worktrees root (workdir.WorktreesRoot) and
// verifies each .git pointer. Per-bead
// worktrees at <rig>/worktrees/ are a separate population and are
// covered by RigWorktreesCheck.
func (c *WorktreeCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	c.broken = nil

	wtRoot := workdir.WorktreesRoot(ctx.CityPath)
	rigEntries, err := os.ReadDir(wtRoot)
	if err != nil {
		if os.IsNotExist(err) {
			r.Status = StatusOK
			// Name the directory. The bare "no worktrees directory"
			// read as a claim about every worktree on the box, and was
			// reported green against a rig whose own worktrees/ held
			// tens of gigabytes.
			r.Message = fmt.Sprintf("no worktrees directory at %s", wtRoot)
			return r
		}
		r.Status = StatusError
		r.Message = fmt.Sprintf("reading worktrees dir: %v", err)
		return r
	}

	var total int
	for _, rigEntry := range rigEntries {
		if !rigEntry.IsDir() {
			continue
		}
		agentEntries, err := os.ReadDir(filepath.Join(wtRoot, rigEntry.Name()))
		if err != nil {
			continue
		}
		for _, agentEntry := range agentEntries {
			if !agentEntry.IsDir() {
				continue
			}
			total++
			wtPath := filepath.Join(wtRoot, rigEntry.Name(), agentEntry.Name())
			if !isWorktreeValid(wtPath) {
				c.broken = append(c.broken, wtPath)
			}
		}
	}

	if len(c.broken) == 0 {
		r.Status = StatusOK
		if total == 0 {
			r.Message = fmt.Sprintf("no agent worktrees under %s", wtRoot)
		} else {
			r.Message = fmt.Sprintf("all %d worktree(s) valid", total)
		}
		return r
	}

	r.Status = StatusError
	r.Message = fmt.Sprintf("%d broken worktree(s)", len(c.broken))
	r.Details = c.broken
	r.FixHint = "run gc doctor --fix to remove broken worktrees"
	return r
}

// CanFix returns true — broken worktrees can be removed.
func (c *WorktreeCheck) CanFix() bool { return true }

// Fix removes broken worktree directories found by the last Run.
func (c *WorktreeCheck) Fix(_ *CheckContext) error {
	for _, wtPath := range c.broken {
		if err := os.RemoveAll(wtPath); err != nil {
			return fmt.Errorf("removing broken worktree %s: %w", wtPath, err)
		}
	}
	return nil
}

// isWorktreeValid reads a worktree's .git file and checks whether the
// gitdir target exists. Returns true if no .git file exists (not a
// worktree) or if the target is valid.
func isWorktreeValid(wtPath string) bool {
	gitFile := filepath.Join(wtPath, ".git")
	data, err := os.ReadFile(gitFile)
	if err != nil {
		// No .git file — not a git worktree, skip.
		return true
	}
	content := strings.TrimSpace(string(data))
	if !strings.HasPrefix(content, "gitdir: ") {
		// Not a worktree .git file — skip.
		return true
	}
	target := strings.TrimPrefix(content, "gitdir: ")
	_, err = os.Stat(target)
	return err == nil
}

// --- Managed Dolt ops checks (PR 3) ---

// Thresholds for the managed Dolt data directory footprint (bytes).
const (
	doltNomsWarnBytes  = int64(2) * 1024 * 1024 * 1024  // 2 GB
	doltNomsErrorBytes = int64(20) * 1024 * 1024 * 1024 // 20 GB
)

var doltVersionCommandTimeout = 10 * time.Second

const doltDirMeasureTimeout = 60 * time.Second

// resolveManagedDoltDataDir returns the effective Dolt data directory for the
// managed provider. Doctor resolves the inspected city from disk, not ambient
// GC_DOLT_* shell overrides that may point at a different city.
func resolveManagedDoltDataDir(cityPath string) string {
	if dataDir := publishedManagedDoltDataDir(cityPath); dataDir != "" {
		return dataDir
	}
	beadsDataDir := filepath.Join(cityPath, ".beads", "dolt")
	if info, err := os.Stat(beadsDataDir); err == nil && info.IsDir() {
		return beadsDataDir
	}

	packDataDir := filepath.Join(doctorDoltPackStateDir(cityPath), "dolt-data")
	legacyDataDir := filepath.Join(cityPath, ".gc", "dolt-data")
	if info, err := os.Stat(legacyDataDir); err == nil && info.IsDir() {
		return legacyDataDir
	}
	if info, err := os.Stat(doctorDoltPackStateDir(cityPath)); err == nil && info.IsDir() {
		return packDataDir
	}
	return packDataDir
}

// resolveManagedDoltConfigPath returns the effective path to the managed
// dolt-config.yaml for the inspected city, ignoring ambient GC_DOLT_* shell
// overrides that may point at a different city.
func resolveManagedDoltConfigPath(cityPath string) string {
	return filepath.Join(doctorDoltPackStateDir(cityPath), "dolt-config.yaml")
}

type managedDoltDoctorRuntimeState struct {
	Running bool   `json:"running"`
	PID     int    `json:"pid"`
	Port    int    `json:"port"`
	DataDir string `json:"data_dir"`
	// InfraScope names the transient systemd user scope unit gc started the
	// server in; empty when it was started unscoped.
	InfraScope string `json:"infra_scope"`
}

// managedDoltInfraScopeHint tells the operator where to look when a managed
// Dolt server gc started in a transient systemd user scope is not running:
// the scope is collected once its processes exit, but the user manager's
// journal records for it remain. It reads the published runtime state, then
// the provider state, and returns "" when neither records a scope.
func managedDoltInfraScopeHint(cityPath string) string {
	for _, name := range []string{"dolt-state.json", "dolt-provider-state.json"} {
		data, err := os.ReadFile(filepath.Join(doctorDoltPackStateDir(cityPath), name)) //nolint:gosec // path is derived from managed city layout
		if err != nil {
			continue
		}
		var state managedDoltDoctorRuntimeState
		if json.Unmarshal(data, &state) != nil {
			continue
		}
		unit := strings.TrimSpace(state.InfraScope)
		if unit == "" {
			continue
		}
		return fmt.Sprintf("the managed Dolt server (pid %d) was started in systemd user scope %s, which is removed once it exits; "+
			"its journal records remain: journalctl --user-unit=%s (all such scopes: journalctl -g 'gascity infra:'; without per-user journals this needs adm or systemd-journal group access), and its own output is in the managed dolt.log",
			state.PID, unit, unit)
	}
	return ""
}

// withManagedDoltInfraScopeHint appends managedDoltInfraScopeHint to hint.
func withManagedDoltInfraScopeHint(cityPath, hint string) string {
	scopeHint := managedDoltInfraScopeHint(cityPath)
	if scopeHint == "" {
		return hint
	}
	if hint == "" {
		return scopeHint
	}
	return hint + "; " + scopeHint
}

func publishedManagedDoltDataDir(cityPath string) string {
	stateFile := filepath.Join(doctorDoltPackStateDir(cityPath), "dolt-state.json")
	data, err := os.ReadFile(stateFile) //nolint:gosec // path is derived from managed city layout
	if err != nil {
		return ""
	}
	var state managedDoltDoctorRuntimeState
	if json.Unmarshal(data, &state) != nil {
		return ""
	}
	dataDir := strings.TrimSpace(state.DataDir)
	if dataDir == "" {
		return ""
	}
	if info, err := os.Stat(dataDir); err != nil || !info.IsDir() {
		return ""
	}
	if state.Running && !validPublishedManagedDoltDoctorState(cityPath, state, dataDir) {
		return ""
	}
	if !state.Running && managedDoltDoctorDefaultDataDirExists(cityPath, dataDir) {
		return ""
	}
	return dataDir
}

func doctorDoltPackStateDir(cityPath string) string {
	return filepath.Join(doctorCityRuntimeDir(cityPath), "packs", "dolt")
}

func doctorCityRuntimeDir(cityPath string) string {
	runtimeDir := strings.TrimSpace(os.Getenv("GC_CITY_RUNTIME_DIR"))
	if runtimeDir != "" {
		for _, key := range []string{"GC_CITY_PATH", "GC_CITY"} {
			if sameDoctorScope(strings.TrimSpace(os.Getenv(key)), cityPath) {
				return filepath.Clean(runtimeDir)
			}
		}
	}
	return citylayout.RuntimeDataDir(cityPath)
}

func validPublishedManagedDoltDoctorState(cityPath string, state managedDoltDoctorRuntimeState, dataDir string) bool {
	if state.PID <= 0 || state.Port <= 0 {
		return false
	}
	if !pidutil.Alive(state.PID) {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(state.Port)), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	holderPID := managedDoltDoctorPortHolderPID(state.Port, state.PID)
	if holderPID > 0 {
		return holderPID == state.PID
	}
	return managedDoltDoctorProcessOwnsRuntime(state.PID, dataDir, resolveManagedDoltConfigPath(cityPath))
}

func managedDoltDoctorProcessOwnsRuntime(pid int, dataDir, configPath string) bool {
	cmdline := managedDoltDoctorProcCmdline(pid)
	if cmdline != "" {
		if strings.Contains(cmdline, dataDir) || strings.Contains(cmdline, configPath) {
			return true
		}
	}
	cwd, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
	if err == nil && sameDoctorScope(cwd, dataDir) {
		return true
	}
	return false
}

func managedDoltDoctorProcCmdline(pid int) string {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err == nil {
		return strings.ReplaceAll(string(data), "\x00", " ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// managedDoltDoctorPortHolderPID returns the PID listening on port, checking
// candidate first. Linux reads /proc (see pidutil.ListenerPID); hosts without
// /proc/net fall back to lsof.
func managedDoltDoctorPortHolderPID(port, candidate int) int {
	if port <= 0 {
		return 0
	}
	if pid, checked := pidutil.ListenerPID(port, candidate); checked {
		return pid
	}
	return managedDoltDoctorPortHolderFromLsof(port)
}

func managedDoltDoctorPortHolderFromLsof(port int) int {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t").Output()
	if err != nil {
		return 0
	}
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		if err == nil && pidutil.Alive(pid) {
			return pid
		}
	}
	return 0
}

func managedDoltDoctorDefaultDataDirExists(cityPath, dataDir string) bool {
	for _, candidate := range []string{
		filepath.Join(cityPath, ".beads", "dolt"),
		filepath.Join(cityPath, ".gc", "dolt-data"),
	} {
		if sameDoctorScope(candidate, dataDir) {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

type doltDataScanTarget struct {
	Database string
	ScanRoot string
	Orphan   bool
}

func isManagedDoltSystemDatabase(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "information_schema", "mysql", "dolt_cluster", "__gc_probe":
		return true
	default:
		return false
	}
}

func isManagedDoltUserDatabase(name string) bool {
	name = strings.TrimSpace(name)
	if isManagedDoltSystemDatabase(name) {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		valid := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
		if i > 0 {
			valid = valid || c == '-'
		}
		if !valid {
			return false
		}
	}
	return true
}

func appendDoltDataScanTarget(targets *[]doltDataScanTarget, seenRoots map[string]struct{}, db, scanRoot string, orphan bool) {
	if _, seen := seenRoots[scanRoot]; seen {
		return
	}
	seenRoots[scanRoot] = struct{}{}
	*targets = append(*targets, doltDataScanTarget{
		Database: db,
		ScanRoot: scanRoot,
		Orphan:   orphan,
	})
}

func managedDoltScopeRootsFromConfig(cityPath string, cfg *config.City) []string {
	scopeRoots := []string{cityPath}
	if cfg == nil {
		return scopeRoots
	}
	for _, rig := range cfg.Rigs {
		rigPath := strings.TrimSpace(rig.Path)
		if rigPath == "" {
			continue
		}
		if !filepath.IsAbs(rigPath) {
			rigPath = filepath.Join(cityPath, rigPath)
		}
		scopeRoots = append(scopeRoots, rigPath)
	}
	return scopeRoots
}

func managedDoltScopeRootsForConfig(cityPath string, cfg *config.City, cfgErr error) []string {
	if cfgErr != nil {
		return managedDoltScopeRootsFromFilesystem(cityPath)
	}
	return managedDoltScopeRootsFromConfig(cityPath, cfg)
}

func managedDoltScopeRootsFromFilesystem(cityPath string) []string {
	scopeRoots := []string{cityPath}
	seen := map[string]struct{}{filepath.Clean(cityPath): {}}
	err := filepath.WalkDir(cityPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", ".gc":
				return fs.SkipDir
			}
			return nil
		}
		if name != "metadata.json" || filepath.Base(filepath.Dir(path)) != ".beads" {
			return nil
		}
		scopeRoot := filepath.Clean(filepath.Dir(filepath.Dir(path)))
		if _, ok := seen[scopeRoot]; ok {
			return nil
		}
		seen[scopeRoot] = struct{}{}
		scopeRoots = append(scopeRoots, scopeRoot)
		return nil
	})
	if err != nil {
		return []string{cityPath}
	}
	return scopeRoots
}

func managedDoltScopeRoots(cityPath string) []string {
	cfg, err := config.Load(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return managedDoltScopeRootsFromFilesystem(cityPath)
	}
	return managedDoltScopeRootsFromConfig(cityPath, cfg)
}

// managedLocalDoltScanTargets returns distinct local Dolt databases referenced
// by the workspace plus orphaned on-disk databases under the managed data dir.
// External targets are skipped because their disk footprint is not local state.
func managedLocalDoltScanTargets(cityPath string) ([]doltDataScanTarget, bool) {
	return managedLocalDoltScanTargetsForScopeRoots(cityPath, managedDoltScopeRoots(cityPath))
}

func managedLocalDoltScanTargetsForScopeRoots(cityPath string, scopeRoots []string) ([]doltDataScanTarget, bool) {
	dataDir := resolveManagedDoltDataDir(cityPath)
	seenRoots := map[string]struct{}{}
	targets := make([]doltDataScanTarget, 0, len(scopeRoots))
	unresolved := false
	for _, scopeRoot := range scopeRoots {
		target, _, active, err := validateBDStoreTarget(cityPath, scopeRoot)
		if err == nil {
			if !active || target.External {
				continue
			}
			db := strings.TrimSpace(target.Database)
			if !isManagedDoltUserDatabase(db) {
				continue
			}
			scanRoot := dataDir
			if db != "" {
				scanRoot = filepath.Join(dataDir, db, ".dolt")
			}
			appendDoltDataScanTarget(&targets, seenRoots, db, scanRoot, false)
			continue
		}
		if !active {
			continue
		}

		resolved, resolveErr := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
		if resolveErr != nil || resolved.Kind != contract.ScopeConfigAuthoritative {
			unresolved = true
			continue
		}
		switch resolved.State.EndpointOrigin {
		case contract.EndpointOriginManagedCity, contract.EndpointOriginInheritedCity:
		default:
			continue
		}
		db, ok, dbErr := contract.ReadDoltDatabase(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "metadata.json"))
		if dbErr != nil {
			unresolved = true
			continue
		}
		if !ok {
			db = "beads"
		}
		db = strings.TrimSpace(db)
		if !isManagedDoltUserDatabase(db) {
			continue
		}
		scanRoot := dataDir
		if db != "" {
			scanRoot = filepath.Join(dataDir, db, ".dolt")
		}
		appendDoltDataScanTarget(&targets, seenRoots, db, scanRoot, false)
	}

	if entries, err := os.ReadDir(dataDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			db := entry.Name()
			if isManagedDoltSystemDatabase(db) {
				continue
			}
			scanRoot := filepath.Join(dataDir, db, ".dolt")
			if info, statErr := os.Stat(scanRoot); statErr != nil || !info.IsDir() {
				continue
			}
			appendDoltDataScanTarget(&targets, seenRoots, db, scanRoot, true)
		}
	} else if !os.IsNotExist(err) {
		unresolved = true
	}

	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Database == targets[j].Database {
			return targets[i].ScanRoot < targets[j].ScanRoot
		}
		return targets[i].Database < targets[j].Database
	})
	return targets, unresolved
}

func workspaceHasLocalManagedDoltTarget(cityPath string) bool {
	targets, _ := managedLocalDoltScanTargets(cityPath)
	return len(targets) > 0
}

// ManagedLocalDoltChecksApplicableForConfig reports whether managed-local Dolt
// doctor checks apply, using an already-loaded city config when available.
func ManagedLocalDoltChecksApplicableForConfig(cityPath string, cfg *config.City, cfgErr error) bool {
	return managedLocalDoltChecksApplicableForScopeRoots(cityPath, managedDoltScopeRootsForConfig(cityPath, cfg, cfgErr), cfgErr != nil)
}

// ManagedLocalDoltChecksApplicable reports whether managed-local Dolt doctor
// checks apply for a city path.
func ManagedLocalDoltChecksApplicable(cityPath string) bool {
	return managedLocalDoltChecksApplicable(cityPath)
}

func managedLocalDoltChecksApplicable(cityPath string) bool {
	if strings.TrimSpace(cityPath) == "" {
		return true
	}

	cityConfigPath := filepath.Join(cityPath, "city.toml")
	cityHasConfig := false
	if info, err := os.Stat(cityConfigPath); err == nil && !info.IsDir() {
		cityHasConfig = true
	}
	if cityHasConfig {
		cfg, err := config.Load(fsys.OSFS{}, cityConfigPath)
		if err != nil {
			return managedLocalDoltChecksApplicableForScopeRoots(cityPath, managedDoltScopeRootsFromFilesystem(cityPath), true)
		}
		return managedLocalDoltChecksApplicableForScopeRoots(cityPath, managedDoltScopeRootsFromConfig(cityPath, cfg), false)
	}

	return managedLocalDoltChecksApplicableForScopeRoots(cityPath, managedDoltScopeRootsFromConfig(cityPath, nil), false)
}

func managedLocalDoltChecksApplicableForScopeRoots(cityPath string, scopeRoots []string, configLoadErr bool) bool {
	if strings.TrimSpace(cityPath) == "" {
		return true
	}
	cityHasConfig := false
	if info, err := os.Stat(filepath.Join(cityPath, "city.toml")); err == nil && !info.IsDir() {
		cityHasConfig = true
	}

	seenScopes := map[string]struct{}{}
	for _, scopeRoot := range scopeRoots {
		scopeRoot = resolveDoctorScopePath(cityPath, scopeRoot)
		if _, seen := seenScopes[scopeRoot]; seen {
			continue
		}
		seenScopes[scopeRoot] = struct{}{}

		if sameDoctorScope(scopeRoot, cityPath) && !cityHasConfig && !doctorScopeHasBDMetadata(scopeRoot) {
			continue
		}
		if configLoadErr && sameDoctorScope(scopeRoot, cityPath) && !doctorScopeHasBDMetadata(scopeRoot) {
			continue
		}
		if !scopeUsesBDDoltStore(cityPath, scopeRoot) {
			continue
		}
		// Three arms, not two: managed-local, bd-owned proxied, external. A city
		// migrated with `gc beads city migrate-proxied` keeps
		// gc.endpoint_origin: managed_city in its canonical config — the managed
		// city is still where its rigs inherit from — but its Dolt is bd's
		// proxied server now and migrate-proxied retired gc's dolt-config.yaml on
		// purpose. Classifying it as managed-local produced a permanent
		// 'dolt-config — managed dolt-config.yaml not found' warning whose fix
		// hint (gc start / gc dolt restart) is a typed no-op on a proxied scope:
		// a doctor line no operator can ever clear, on the documented migration
		// path. Ask bd's own binding, which is the authority for who runs the
		// process.
		if doctorScopeIsBdOwnedProxied(cityPath, scopeRoot) {
			continue
		}

		resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
		if err != nil {
			if doctorRawScopeUsesManagedCity(cityPath, scopeRoot) {
				return true
			}
			continue
		}
		switch resolved.Kind {
		case contract.ScopeConfigMissing:
			return true
		case contract.ScopeConfigAuthoritative:
			switch resolved.State.EndpointOrigin {
			case contract.EndpointOriginManagedCity:
				return true
			case contract.EndpointOriginInheritedCity:
				if inheritedDoctorScopeUsesManagedCity(cityPath) {
					return true
				}
			}
		}
	}
	return false
}

// doctorScopeIsBdOwnedProxied reports whether the scope's Dolt is bd's proxied
// server rather than a server gc would start.
//
// bd's committed metadata.json answers first: it is the durable binding, and a
// scope carries it whether gc journaled the initialization or `bd migrate` wrote
// it in place. The resolved authoritative state is the fallback for a scope
// whose metadata is unreadable but whose canonical config still records the
// mode.
func doctorScopeIsBdOwnedProxied(cityPath, scopeRoot string) bool {
	if scopeBindingIsProviderOwnedProxied(scopeRoot) {
		return true
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil || resolved.Kind != contract.ScopeConfigAuthoritative {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(resolved.State.DoltMode), "proxied-server")
}

func inheritedDoctorScopeUsesManagedCity(cityPath string) bool {
	cityResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil || cityResolved.Kind != contract.ScopeConfigAuthoritative {
		return false
	}
	return cityResolved.State.EndpointOrigin == contract.EndpointOriginManagedCity
}

func doctorRawScopeUsesManagedCity(cityPath, scopeRoot string) bool {
	state, ok, err := contract.ReadConfigState(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok {
		return false
	}
	switch state.EndpointOrigin {
	case contract.EndpointOriginManagedCity:
		return true
	case contract.EndpointOriginInheritedCity:
		return inheritedDoctorScopeUsesManagedCity(cityPath)
	default:
		return false
	}
}

func managedDoltRuntimeMaterialized(cityPath string) bool {
	for _, path := range []string{
		resolveManagedDoltDataDir(cityPath),
		filepath.Join(cityPath, ".beads", "dolt"),
		filepath.Join(cityPath, ".gc", "dolt-data"),
		doctorDoltPackStateDir(cityPath),
	} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// sumDirBytes walks root recursively and returns the total size of regular
// files found. Missing roots return (0, false, nil); any other walk error is
// returned.
func sumDirBytes(root string) (int64, bool, error) {
	return sumDirBytesWithContext(context.Background(), root)
}

func sumDirBytesWithContext(ctx context.Context, root string) (int64, bool, error) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if !info.IsDir() {
		return 0, false, fmt.Errorf("%s is not a directory", root)
	}
	var total int64
	err = filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		fi, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		if fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	if err != nil {
		return 0, true, err
	}
	return total, true, nil
}

func boundedSumDirBytes(root string) (int64, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), doltDirMeasureTimeout)
	defer cancel()
	return sumDirBytesWithContext(ctx, root)
}

// duStderrLimit caps how much du stderr duDirBytes keeps. A scan over a
// tree that is being reaped can report one vanished path per entry; past
// the cap the output is no longer fully classifiable, so du's non-zero
// exit stays an error.
const duStderrLimit = 1 << 20

// duRun is the outcome of one `du -sk` invocation.
type duRun struct {
	stdout          []byte
	stderr          []byte
	stderrTruncated bool
	// exitCode is du's exit status; -1 when du did not exit normally
	// (killed by a signal).
	exitCode int
}

// duRunner runs `du -sk root`. A non-zero du exit is reported through
// duRun.exitCode, not the error, which is reserved for failing to run du at
// all (for example exec.ErrNotFound) or being canceled.
type duRunner func(ctx context.Context, root string) (duRun, error)

// cappedBuffer collects up to limit bytes and discards the rest, noting
// that it did.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); len(p) > room {
		b.truncated = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

// runDuSk is the production duRunner. It pins LC_ALL=C so du's diagnostics
// are in the English form duVanishedOnly recognizes.
func runDuSk(ctx context.Context, root string) (duRun, error) {
	cmd := exec.CommandContext(ctx, "du", "-sk", root)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stdout bytes.Buffer
	stderr := &cappedBuffer{limit: duStderrLimit}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	run := duRun{stdout: stdout.Bytes(), stderr: stderr.buf.Bytes(), stderrTruncated: stderr.truncated}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		run.exitCode = exitErr.ExitCode()
		return run, nil
	}
	return run, err
}

// duVanishedLine reports whether a du stderr line is a "No such file or
// directory" report, the GNU ("du: cannot access '/p': ...") or BSD
// ("du: /p: ...") form of an entry that disappeared mid-walk.
func duVanishedLine(line string) bool {
	return strings.HasPrefix(line, "du: ") && strings.HasSuffix(line, ": No such file or directory")
}

// duVanishedOnly reports whether a non-zero du run failed only because
// entries disappeared while it walked the tree: du exited 1 and every
// stderr line is a vanished-path report. du still prints the total of what
// it measured in that case. Any other stderr line (permission denied, I/O
// error), truncated stderr, or a different exit status is a real failure.
func duVanishedOnly(run duRun) bool {
	if run.exitCode != 1 || run.stderrTruncated {
		return false
	}
	seen := false
	for _, line := range strings.Split(string(run.stderr), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !duVanishedLine(line) {
			return false
		}
		seen = true
	}
	return seen
}

// duFailureLine returns the stderr line that best explains a failed du: the
// first line that is not a vanished-path report, else the first non-empty
// line, else "".
func duFailureLine(run duRun) string {
	first := ""
	for _, line := range strings.Split(string(run.stderr), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !duVanishedLine(line) {
			return line
		}
		if first == "" {
			first = line
		}
	}
	return first
}

func duDirBytes(root string) (int64, bool, error) {
	return measureDirWithDu(root, runDuSk)
}

// measureDirWithDu sizes root with `du -sk` through run. A du that exits 1
// only because entries vanished mid-walk (worktrees reaped and re-cut while
// the scan runs) still reports the total of what it saw, so that total is
// the measurement rather than an error.
func measureDirWithDu(root string, run duRunner) (int64, bool, error) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	if !info.IsDir() {
		return 0, false, fmt.Errorf("%s is not a directory", root)
	}

	ctx, cancel := context.WithTimeout(context.Background(), doltDirMeasureTimeout)
	defer cancel()

	res, err := run(ctx, root)
	if ctx.Err() == context.DeadlineExceeded {
		total, exists, fallbackErr := boundedSumDirBytes(root)
		if fallbackErr != nil {
			return 0, true, fmt.Errorf("measure directory: du -sk timed out after %s; fallback walk: %w", doltDirMeasureTimeout, fallbackErr)
		}
		return total, exists, nil
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return boundedSumDirBytes(root)
		}
		return 0, true, fmt.Errorf("measure directory with du -sk: %w", err)
	}
	if res.exitCode != 0 && !duVanishedOnly(res) {
		if line := duFailureLine(res); line != "" {
			return 0, true, fmt.Errorf("measure directory with du -sk: exit status %d: %s", res.exitCode, line)
		}
		return 0, true, fmt.Errorf("measure directory with du -sk: exit status %d", res.exitCode)
	}

	fields := strings.Fields(string(res.stdout))
	if len(fields) == 0 {
		return 0, true, fmt.Errorf("measure directory with du -sk: empty output")
	}
	kb, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, true, fmt.Errorf("measure directory with du -sk: parse %q: %w", fields[0], err)
	}
	return kb * 1024, true, nil
}

func formatGB(bytes int64) string {
	gb := float64(bytes) / (1024.0 * 1024.0 * 1024.0)
	return fmt.Sprintf("%.2f GB", gb)
}

// DoltNomsSizeCheck warns when the managed Dolt database's on-disk footprint
// is approaching or exceeds operator-set thresholds.
type DoltNomsSizeCheck struct {
	cityPath        string
	skip            bool
	measureDir      func(string) (int64, bool, error)
	applicableKnown bool
	applicable      bool
	scopeRoots      []string
}

// NewDoltNomsSizeCheck creates a Dolt noms/on-disk size check.
func NewDoltNomsSizeCheck(cityPath string, skip bool) *DoltNomsSizeCheck {
	return &DoltNomsSizeCheck{cityPath: cityPath, skip: skip, measureDir: duDirBytes}
}

// NewDoltNomsSizeCheckForConfig creates a Dolt size check using preloaded city config.
func NewDoltNomsSizeCheckForConfig(cityPath string, skip bool, cfg *config.City, cfgErr error) *DoltNomsSizeCheck {
	return &DoltNomsSizeCheck{
		cityPath:        cityPath,
		skip:            skip,
		measureDir:      duDirBytes,
		applicableKnown: true,
		applicable:      ManagedLocalDoltChecksApplicableForConfig(cityPath, cfg, cfgErr),
		scopeRoots:      managedDoltScopeRootsForConfig(cityPath, cfg, cfgErr),
	}
}

func (c *DoltNomsSizeCheck) managedApplicable() bool {
	if c.applicableKnown {
		return c.applicable
	}
	return managedLocalDoltChecksApplicable(c.cityPath)
}

// Name returns the check identifier.
func (c *DoltNomsSizeCheck) Name() string { return "dolt-noms-size" }

// Run inspects the workspace's managed local Dolt databases and compares the
// largest footprint to warning/error thresholds.
func (c *DoltNomsSizeCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip || !c.managedApplicable() {
		r.Status = StatusOK
		r.Message = "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)"
		return r
	}

	targets, unresolved := managedLocalDoltScanTargets(c.cityPath)
	if c.applicableKnown {
		targets, unresolved = managedLocalDoltScanTargetsForScopeRoots(c.cityPath, c.scopeRoots)
	}
	if len(targets) == 0 {
		if unresolved {
			// Let the beads-store / dolt-server checks report resolution errors.
			r.Status = StatusOK
			r.Message = "skipped (dolt target unresolved)"
			return r
		}
		r.Status = StatusOK
		r.Message = "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)"
		return r
	}

	var (
		worstTarget doltDataScanTarget
		worstBytes  int64
		totalBytes  int64
		existsCount int
	)
	measureDir := c.measureDir
	if measureDir == nil {
		measureDir = duDirBytes
	}
	for _, target := range targets {
		total, exists, err := measureDir(target.ScanRoot)
		if err != nil {
			r.Status = StatusWarning
			r.Message = fmt.Sprintf("scan dolt data dir: %v", err)
			return r
		}
		if !exists {
			continue
		}
		existsCount++
		totalBytes += total
		if total > worstBytes {
			worstBytes = total
			worstTarget = target
		}
	}
	if existsCount == 0 {
		r.Status = StatusOK
		r.Message = "no dolt data yet"
		return r
	}

	targetLabel := strings.TrimSpace(worstTarget.Database)
	if targetLabel == "" {
		targetLabel = "managed dolt data"
	} else if worstTarget.Orphan {
		targetLabel = "orphan database " + targetLabel
	}
	size := formatGB(worstBytes)
	scopeNote := ""
	if existsCount > 1 {
		scopeNote = fmt.Sprintf(" (largest of %d databases)", existsCount)
	}
	switch {
	case worstBytes >= doltNomsErrorBytes:
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt noms directory for %s is %s%s — excessive; recovery recommended", targetLabel, size, scopeNote)
		r.FixHint = "see docs/troubleshooting/dolt-bloat-recovery.md"
	case totalBytes >= doltNomsErrorBytes:
		r.Status = StatusError
		r.Message = fmt.Sprintf("aggregate dolt data footprint is %s across %d databases — excessive; recovery recommended", formatGB(totalBytes), existsCount)
		r.FixHint = "see docs/troubleshooting/dolt-bloat-recovery.md"
	case worstBytes >= doltNomsWarnBytes:
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("dolt noms directory for %s is %s%s — approaching threshold", targetLabel, size, scopeNote)
		r.FixHint = "see docs/troubleshooting/dolt-bloat-recovery.md"
	case totalBytes >= doltNomsWarnBytes:
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("aggregate dolt data footprint is %s across %d databases — approaching threshold", formatGB(totalBytes), existsCount)
		r.FixHint = "see docs/troubleshooting/dolt-bloat-recovery.md"
	default:
		r.Status = StatusOK
		if existsCount > 1 {
			r.Message = fmt.Sprintf("aggregate dolt data footprint is %s across %d databases (largest %s: %s)", formatGB(totalBytes), existsCount, targetLabel, size)
		} else {
			r.Message = fmt.Sprintf("dolt data footprint for %s %s%s", targetLabel, size, scopeNote)
		}
	}
	return r
}

// CanFix returns false — see PR 4 for bloat recovery runbook.
func (c *DoltNomsSizeCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *DoltNomsSizeCheck) Fix(_ *CheckContext) error { return nil }

// DoltConfigExpectedValue is a dotted YAML path and value expected in the
// managed dolt-config.yaml.
type DoltConfigExpectedValue struct {
	Path  string
	Value any
}

// DoltConfigExpectedValues returns the load-bearing managed Dolt config keys
// asserted by DoltConfigCheck.
//
// This is intentionally a contract subset, not a byte-for-byte mirror of
// writeManagedDoltConfigFile in cmd/gc/cmd_dolt_config.go. It covers the keys
// whose drift would change managed runtime behavior materially. wait_timeout
// follows the same GC_DOLT_WAIT_TIMEOUT environment override as config
// generation. Dynamic values such as data_dir are checked by DoltConfigCheck
// because they depend on the inspected city path.
func DoltConfigExpectedValues() []DoltConfigExpectedValue {
	return DoltConfigExpectedValuesForConfig(config.DoltConfig{})
}

// DoltConfigExpectedValuesForConfig returns the managed Dolt config contract
// after applying city-level [dolt] overrides.
func DoltConfigExpectedValuesForConfig(doltConfig config.DoltConfig) []DoltConfigExpectedValue {
	values := []DoltConfigExpectedValue{
		{"behavior.auto_gc_behavior.enable", doltConfig.EffectiveAutoGCEnabled()},
		{"behavior.auto_gc_behavior.archive_level", doltConfig.EffectiveArchiveLevel()},
		{"system_variables.dolt_auto_gc_enabled", doltConfig.AutoGCSysVar()},
		{"system_variables.dolt_stats_enabled", "OFF"},
		{"system_variables.dolt_stats_gc_enabled", "OFF"},
		{"system_variables.dolt_stats_memory_only", "ON"},
		{"system_variables.dolt_stats_paused", "ON"},
		{"listener.read_timeout_millis", doltConfig.EffectiveReadTimeoutMillis()},
		{"listener.write_timeout_millis", doltConfig.EffectiveWriteTimeoutMillis()},
		{"listener.max_connections", doltConfig.EffectiveMaxConnections()},
		{"listener.back_log", 50},
		{"listener.max_connections_timeout_millis", 5000},
	}
	if waitTimeout := managedDoltConfigExpectedWaitTimeoutForConfig(doltConfig); waitTimeout > 0 {
		values = append(values, DoltConfigExpectedValue{
			Path:  "system_variables.wait_timeout",
			Value: strconv.Itoa(waitTimeout),
		})
	}
	return values
}

// managedDoltConfigExpectedWaitTimeoutForConfig mirrors the renderer's
// resolution order so the drift check compares against what a start would
// actually write. Reading only the env made the check report drift on any city
// that configures wait_timeout while doctor runs from a shell that does not
// export GC_DOLT_WAIT_TIMEOUT — and its remediation hint ("stop dolt and
// restart to regenerate managed config") then pointed at the one action that
// would really have introduced drift.
func managedDoltConfigExpectedWaitTimeoutForConfig(doltConfig config.DoltConfig) int {
	if doltConfig.WaitTimeoutSeconds > 0 {
		return doltConfig.WaitTimeoutSeconds
	}
	return managedDoltConfigExpectedWaitTimeout()
}

func managedDoltConfigExpectedWaitTimeout() int {
	const defaultWaitTimeout = 30
	raw := os.Getenv("GC_DOLT_WAIT_TIMEOUT")
	if raw == "" {
		return defaultWaitTimeout
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return defaultWaitTimeout
	}
	if n < 0 {
		return 0
	}
	return n
}

// lookupYAMLPath walks a dotted key path through a decoded YAML map and
// returns the leaf value, whether it was present, and whether the traversal
// hit a non-map node before reaching the leaf.
func lookupYAMLPath(doc map[string]any, dotted string) (any, bool) {
	parts := strings.Split(dotted, ".")
	var cur any = doc
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, present := m[p]
		if !present {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

// yamlIntEqual compares a decoded YAML scalar to an expected int value,
// accepting int, int64, uint64, and float64 decodings (gopkg.in/yaml.v3
// normally produces int, but be defensive).
func yamlIntEqual(got any, want int) bool {
	switch v := got.(type) {
	case int:
		return v == want
	case int64:
		return int64(want) == v
	case uint64:
		return uint64(want) == v //nolint:gosec // want is a fixed positive constant
	case float64:
		return v == float64(want)
	}
	return false
}

// DoltConfigCheck verifies the managed dolt-config.yaml exists and contains
// the load-bearing keys/values required by Gas City's managed Dolt contract.
type DoltConfigCheck struct {
	cityPath        string
	skip            bool
	applicableKnown bool
	applicable      bool
	doltConfig      config.DoltConfig
}

// NewDoltConfigCheck creates a managed Dolt config drift check.
func NewDoltConfigCheck(cityPath string, skip bool) *DoltConfigCheck {
	return &DoltConfigCheck{cityPath: cityPath, skip: skip}
}

// NewDoltConfigCheckForConfig creates a managed Dolt config drift check using preloaded city config.
func NewDoltConfigCheckForConfig(cityPath string, skip bool, cfg *config.City, cfgErr error) *DoltConfigCheck {
	var doltConfig config.DoltConfig
	if cfg != nil {
		doltConfig = cfg.Dolt
	}
	return &DoltConfigCheck{
		cityPath:        cityPath,
		skip:            skip,
		applicableKnown: true,
		applicable:      ManagedLocalDoltChecksApplicableForConfig(cityPath, cfg, cfgErr),
		doltConfig:      doltConfig,
	}
}

func (c *DoltConfigCheck) managedApplicable() bool {
	if c.applicableKnown {
		return c.applicable
	}
	return managedLocalDoltChecksApplicable(c.cityPath)
}

// Name returns the check identifier.
func (c *DoltConfigCheck) Name() string { return "dolt-config" }

// Run parses the managed dolt-config.yaml and verifies required keys/values.
func (c *DoltConfigCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip || !c.managedApplicable() {
		r.Status = StatusOK
		r.Message = "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)"
		return r
	}

	path := resolveManagedDoltConfigPath(c.cityPath)
	data, err := os.ReadFile(path) //nolint:gosec // path is derived from city layout
	if err != nil {
		if os.IsNotExist(err) {
			if !managedDoltRuntimeMaterialized(c.cityPath) {
				r.Status = StatusOK
				r.Message = "managed dolt-config.yaml not yet generated (run gc start to materialize)"
				return r
			}
			r.Status = StatusWarning
			r.Message = "managed dolt-config.yaml not found"
			r.FixHint = "run gc start (or gc dolt restart) to regenerate"
			return r
		}
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("read dolt-config.yaml: %v", err)
		r.FixHint = "run gc start (or gc dolt restart) to regenerate"
		return r
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("parse dolt-config.yaml: %v", err)
		r.FixHint = "stop dolt (gc dolt stop) and restart to regenerate managed config"
		return r
	}

	var drifted []string
	for _, exp := range DoltConfigExpectedValuesForConfig(c.doltConfig) {
		got, present := lookupYAMLPath(doc, exp.Path)
		if !present {
			drifted = append(drifted, exp.Path+" (missing)")
			continue
		}
		switch want := exp.Value.(type) {
		case bool:
			if gotBool, ok := got.(bool); !ok || gotBool != want {
				drifted = append(drifted, fmt.Sprintf("%s (got %v, want %v)", exp.Path, got, want))
			}
		case int:
			if !doltConfigExpectedIntEqual(exp.Path, got, want) {
				drifted = append(drifted, fmt.Sprintf("%s (got %v, want %d)", exp.Path, got, want))
			}
		default:
			// Strings / other scalars — stringify for compare.
			if fmt.Sprintf("%v", got) != fmt.Sprintf("%v", want) {
				drifted = append(drifted, fmt.Sprintf("%s (got %v, want %v)", exp.Path, got, want))
			}
		}
	}
	if got, present := lookupYAMLPath(doc, "data_dir"); !present {
		drifted = append(drifted, "data_dir (missing)")
	} else {
		want := resolveManagedDoltDataDir(c.cityPath)
		if !sameDoctorScope(fmt.Sprintf("%v", got), want) {
			drifted = append(drifted, fmt.Sprintf("data_dir (got %v, want %s)", got, want))
		}
	}

	if len(drifted) > 0 {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("managed dolt-config.yaml drift: %s", strings.Join(drifted, ", "))
		r.FixHint = "stop dolt (gc dolt stop) and restart to regenerate managed config"
		return r
	}

	r.Status = StatusOK
	r.Message = "dolt config OK"
	return r
}

func doltConfigExpectedIntEqual(path string, got any, want int) bool {
	if yamlIntEqual(got, want) {
		return true
	}
	// Managed configs written before archive_level defaulted to 0 can contain
	// archive_level: 1. Accept that one-release compatibility value so first
	// post-upgrade doctor runs do not report drift before gc start rewrites the
	// managed config.
	if path == "behavior.auto_gc_behavior.archive_level" && want == 0 {
		return yamlIntEqual(got, 1)
	}
	return false
}

// CanFix returns false. TODO: wire Fix() into the same code path as
// `gc start` uses to rewrite the managed config once that helper is exposed
// from the doctor package.
func (c *DoltConfigCheck) CanFix() bool { return false }

// Fix is a no-op. See TODO on CanFix.
func (c *DoltConfigCheck) Fix(_ *CheckContext) error { return nil }

type doltVersionInfo = doltversion.Info

func parseDoltVersion(out string) (doltVersionInfo, error) {
	return doltversion.Parse(out)
}

func compareDoltVersion(a, b doltVersionInfo) int {
	return doltversion.Compare(a, b)
}

// DoltVersionCheck shells out to `dolt version` and verifies the managed-Dolt
// minimum version requirement.
type DoltVersionCheck struct {
	cityPath string
	// versionOutput is injectable for tests. Nil means exec `dolt version`.
	versionOutput   func() (string, error)
	skip            bool
	applicableKnown bool
	applicable      bool
}

// NewDoltVersionCheck creates a dolt binary version check.
func NewDoltVersionCheck(skip ...bool) *DoltVersionCheck {
	return NewScopedDoltVersionCheck("", skip...)
}

// NewScopedDoltVersionCheck creates a dolt binary version check for a
// specific workspace scope so external-only targets can be skipped cleanly.
func NewScopedDoltVersionCheck(cityPath string, skip ...bool) *DoltVersionCheck {
	c := &DoltVersionCheck{cityPath: cityPath}
	if len(skip) > 0 {
		c.skip = skip[0]
	}
	return c
}

// NewScopedDoltVersionCheckForConfig creates a scoped Dolt version check using preloaded city config.
func NewScopedDoltVersionCheckForConfig(cityPath string, skip bool, cfg *config.City, cfgErr error) *DoltVersionCheck {
	return &DoltVersionCheck{
		cityPath:        cityPath,
		skip:            skip,
		applicableKnown: true,
		applicable:      ManagedLocalDoltChecksApplicableForConfig(cityPath, cfg, cfgErr),
	}
}

func (c *DoltVersionCheck) managedApplicable() bool {
	if c.applicableKnown {
		return c.applicable
	}
	return managedLocalDoltChecksApplicable(c.cityPath)
}

// Name returns the check identifier.
func (c *DoltVersionCheck) Name() string { return "dolt-version" }

// Run invokes `dolt version` and compares against the managed-Dolt minimum.
func (c *DoltVersionCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip || (c.cityPath != "" && !c.managedApplicable()) {
		r.Status = StatusOK
		r.Message = "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)"
		return r
	}

	getOutput := c.versionOutput
	if getOutput == nil {
		getOutput = func() (string, error) {
			path, lookErr := exec.LookPath("dolt")
			if lookErr != nil {
				return "", lookErr
			}
			ctx, cancel := context.WithTimeout(context.Background(), doltVersionCommandTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, path, "version")
			out, err := cmd.CombinedOutput()
			if ctx.Err() == context.DeadlineExceeded {
				return string(out), fmt.Errorf("dolt version timed out after %s", doltVersionCommandTimeout)
			}
			return string(out), err
		}
	}

	out, err := getOutput()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "executable file not found") {
			r.Status = StatusWarning
			r.Message = "dolt binary not in PATH"
			return r
		}
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("invoke dolt version: %v", err)
		return r
	}

	info, err := doltversion.CheckFinalMinimum(out, doltversion.ManagedMin)
	switch {
	case errors.Is(err, doltversion.ErrPreRelease):
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt version %s is a pre-release; final release %s or newer is required for managed config", info.Raw, doltversion.ManagedMin)
		r.FixHint = "upgrade dolt: https://docs.dolthub.com/introduction/installation"
		return r
	case errors.Is(err, doltversion.ErrBelowMinimum):
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt version %s is below minimum %s required for managed config", info.Raw, doltversion.ManagedMin)
		r.FixHint = "upgrade dolt: https://docs.dolthub.com/introduction/installation"
		return r
	case err != nil:
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("parse dolt version: %v", err)
		return r
	}

	r.Status = StatusOK
	r.Message = fmt.Sprintf("dolt %s", info.Raw)
	return r
}

// CanFix returns false — upgrade instructions live in the FixHint.
func (c *DoltVersionCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *DoltVersionCheck) Fix(_ *CheckContext) error { return nil }

// errControllerRunningFixSkipped is returned by ZombieSessionsCheck.Fix and
// OrphanSessionsCheck.Fix when a controller is running (GH#5742). The
// controller's own health patrol already owns session remediation while it
// runs; stopping sessions here too would race that reconciliation, so Fix
// refuses instead of running — a documented no-op, not a silent skip.
var errControllerRunningFixSkipped = errors.New("controller is running; skipping fix to avoid racing its own session reconciliation")

// IsControllerRunning probes the controller lock file to determine if a
// controller is currently running. It tries to acquire the flock — if it
// fails with EWOULDBLOCK, the controller holds the lock.
func IsControllerRunning(cityPath string) bool {
	path := filepath.Join(cityPath, ".gc", "controller.lock")
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		// Lock file doesn't exist — no controller is running.
		return false
	}
	defer f.Close() //nolint:errcheck // probe only

	lock, err := filelock.Acquire(f, filelock.Options{
		Mode:        filelock.Exclusive,
		NonBlocking: true,
		Label:       path,
	})
	if err != nil {
		// A busy lock means the controller holds it; an unknown lock error is
		// treated as running so fixers do not race a controller they cannot rule out.
		return true
	}
	// We got the lock, release immediately — no controller running.
	lock.Release() //nolint:errcheck // best-effort unlock
	return false
}
