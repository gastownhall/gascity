package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/fsys"
)

const defaultManagedDoltHost = "127.0.0.1"

// bdCommandRunnerForCity centralizes bd subprocess env construction so all
// GC-managed bd calls resolve Dolt against the same city-scoped runtime.
// Env is rebuilt on each call so GC_DOLT_PORT reflects the current managed
// dolt port (which can change across city restarts).
func bdCommandRunnerForCity(cityPath string) beads.CommandRunner {
	completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
	if err != nil {
		return func(_, _ string, _ ...string) ([]byte, error) { return nil, err }
	}
	if completeBinding {
		return bdContextCommandRunnerForCity(cityPath)
	}
	return bdCommandRunnerWithManagedRetryErr(cityPath, func(dir string) (map[string]string, error) {
		env, err := bdRuntimeEnvWithError(cityPath)
		env["BEADS_DIR"] = filepath.Join(dir, ".beads")
		return env, err
	})
}

// bdContextCommandRunnerForCity delegates complete external bindings to the
// workspace-pinned bd without projecting or recovering a managed backend.
func bdContextCommandRunnerForCity(cityPath string) beads.CommandRunner {
	return func(dir, name string, args ...string) ([]byte, error) {
		env := cityRuntimeEnvMapForCity(cityPath)
		if err := pinBdGCEnvironment(env); err != nil {
			return nil, err
		}
		bdBin, err := workspacePinnedBdBinary(cityPath)
		if err != nil {
			return nil, err
		}
		env["BD_BIN"] = bdBin
		env["BEADS_DIR"] = filepath.Join(dir, ".beads")
		env["GC_RIG"] = ""
		env["GC_RIG_ROOT"] = ""
		// Direct-path guard only; inert on bd's proxied path (see
		// applyProxiedDoltEnv and beads cmd/bd/main.go:1758).
		env["BEADS_DOLT_AUTO_START"] = "0"
		env["BD_EXPORT_AUTO"] = "false"
		hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath)
		if err != nil {
			return nil, err
		}
		credentialsFile := completeBindingCredentialsFile(env, cityPath, hosted)
		setExecProjectedBackendEnvEmpty(env)
		if credentialsFile != "" {
			env["BEADS_CREDENTIALS_FILE"] = credentialsFile
		}
		if err := applyHostedBeadsCredentialEnv(env, cityPath); err != nil {
			return nil, err
		}
		runner, err := beadsCommandRunnerForHostedCity(cityPath, env)
		if err != nil {
			return nil, err
		}
		return runner(dir, name, args...)
	}
}

// completeBindingCredentialsFile returns the BEADS_CREDENTIALS_FILE a bd child
// of a complete storage binding at scopeRoot must name: env's value, else
// (outside the hosted provider, whose bindings take nothing ambient) the
// controller's own, always made absolute against the controller's working
// directory, since the child runs elsewhere. A library-extension (http) scope
// also names bd's default file when it exists, so every bd gc spawns for it
// (gc bd, hooks and their claims, work queries, orders, the city runner) reads
// the file the controller's in-process client reads and shares bd's token
// cache beside it. FilterInherited strips the key from inherited env, so the
// caller sets it as an override; "" means none.
func completeBindingCredentialsFile(env map[string]string, scopeRoot string, hosted bool) string {
	credentialsFile := strings.TrimSpace(env["BEADS_CREDENTIALS_FILE"])
	if credentialsFile == "" && !hosted {
		credentialsFile = strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_CREDENTIALS_FILE"))
	}
	if credentialsFile != "" {
		return doltauth.ResolveCredentialsFile(credentialsFile)
	}
	if !hosted && scopeNamesLibraryExtensionBackend(scopeRoot) {
		return libraryBackendCredentialFile()
	}
	return ""
}

// workspacePinnedBdBinary resolves the pinned bd executable in the order
// workspace.env BD_BIN, then workspace.env PATH, then an ambient BD_BIN. It
// adds one strictness to workspacePinnedBdBinaryOptional: a workspace PATH
// that resolves no bd is a configuration error rather than an empty pin.
// Returning "" means no pin was configured anywhere, and the caller keeps its
// own ambient executable lookup.
func workspacePinnedBdBinary(cityPath string) (string, error) {
	pinned, err := workspacePinnedBdBinaryOptional(cityPath)
	if err != nil {
		return "", err
	}
	if pinned != "" {
		return pinned, nil
	}
	// Re-ask the memoized root-file table, solely to re-answer whether
	// workspace.env configured a PATH at all. The optional resolver's contract
	// stays a single answer ("which bd is pinned") rather than returning an
	// intermediate signal that exists only for this one strict caller. The
	// second lookup is a stat plus a map clone, not a re-parse.
	table, err := workspaceEnvTable(cityPath)
	if err != nil {
		return "", err
	}
	if _, configured := expandEnvMap(table)["PATH"]; configured {
		return "", fmt.Errorf("workspace.env PATH is configured but contains no executable bd at an absolute path")
	}
	return "", nil
}

// workspacePinnedBdBinaryOptional resolves an explicitly configured bd
// executable without requiring every workspace PATH customization to contain
// bd. The strict workspacePinnedBdBinary wrapper uses the same resolution for
// externally bound stores, while managed-city process environments use this
// optional form to carry a valid pin when one exists.
//
// A workspace.env BD_BIN that is set but not an absolute executable is an
// error here. workspace.env is a declared pin: this layer answers "which bd
// did the operator pin", so a declared value that cannot be a pin is a
// configuration fault to report, not a value to quietly drop — reporting it
// names the stale pin instead of running a different bd against a Dolt store.
//
// An ambient (inherited process) BD_BIN is not a declared pin. A relative or
// non-executable ambient value is ignored with a one-line stderr warning and
// resolves as "no pin", so a stale value left in a long-lived shell cannot
// take the whole city offline (ga-weekw). applyWorkspacePinnedBdBinary then
// writes the empty result into the child env, masking the stale inherited
// value so execCommandRunner in internal/beads/bdstore.go — which reads
// BD_BIN off the resolved child environment as a last-mile executable
// override — falls back to PATH instead of exec'ing it. Keep both sides in
// mind when changing either: this function decides whether a pin exists,
// that one only applies a pin already decided here.
func workspacePinnedBdBinaryOptional(cityPath string) (string, error) {
	if _, err := os.Stat(filepath.Join(cityPath, "city.toml")); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	// Resolving an executable is an environment-only operation, and
	// [workspace.env] lives in the root city.toml alone. Read that table
	// directly: a composed load resolves imports and packs, takes the repo-cache
	// lock, and would queue every bd call behind a `gc import install` clone
	// (#7170). The table is memoized raw; expansion reads the process
	// environment and so runs on every call.
	table, err := workspaceEnvTable(cityPath)
	if err != nil {
		return "", err
	}
	env := expandEnvMap(table)
	if raw := strings.TrimSpace(env["BD_BIN"]); raw != "" {
		if !filepath.IsAbs(raw) {
			return "", fmt.Errorf("workspace.env BD_BIN must be an absolute executable path")
		}
		candidate, err := exec.LookPath(raw)
		if err != nil {
			return "", fmt.Errorf("workspace.env BD_BIN %q is not executable: %w", raw, err)
		}
		return candidate, nil
	}
	pathValue, configured := env["PATH"]
	if configured {
		for _, dir := range filepath.SplitList(pathValue) {
			dir = strings.TrimSpace(dir)
			if !filepath.IsAbs(dir) {
				continue
			}
			candidate, err := exec.LookPath(filepath.Join(dir, "bd"))
			if err == nil && filepath.IsAbs(candidate) {
				return candidate, nil
			}
		}
		// An explicit workspace PATH is authoritative. Do not silently
		// substitute the controller's ambient BD_BIN when that PATH does not
		// contain bd; the strict caller reports the configuration error.
		return "", nil
	}
	// Fresh `gc init` runs before the generated city.toml can carry a
	// workspace.env pin. An explicitly inherited BD_BIN is still an operator
	// choice, so carry it through managed lifecycle subprocesses for that
	// first initialization (and for callers that intentionally keep the pin
	// process-scoped). Once workspace.env has a PATH or BD_BIN, the branches
	// above remain authoritative. Read it through the native-open env guard: a
	// concurrent scope's proxied native open withholds every BD_* key from the
	// process env for its whole library open, and a bare os.Getenv inside that
	// window would see no pin at all.
	if raw := strings.TrimSpace(ambientNativeDoltOpenEnv("BD_BIN")); raw != "" {
		if !filepath.IsAbs(raw) {
			warnIgnoredAmbientBdBin(raw, "not an absolute path")
			return "", nil
		}
		candidate, err := exec.LookPath(raw)
		if err != nil {
			warnIgnoredAmbientBdBin(raw, "not executable")
			return "", nil
		}
		return candidate, nil
	}
	return "", nil
}

// ambientBdBinWarnOut receives the ignored-ambient-BD_BIN warning. Tests swap
// it to capture the line.
var ambientBdBinWarnOut io.Writer = os.Stderr

// ambientBdBinWarned dedupes the warning per ignored value: one gc process
// resolves the pin on several paths (preflight, env composition, exec), and
// the operator needs the line once, not once per resolution.
var ambientBdBinWarned sync.Map

// warnIgnoredAmbientBdBin reports, once per process and value, that an
// inherited BD_BIN was ignored rather than treated as a pin.
func warnIgnoredAmbientBdBin(raw, reason string) {
	if _, loaded := ambientBdBinWarned.LoadOrStore(raw, struct{}{}); loaded {
		return
	}
	fmt.Fprintf(ambientBdBinWarnOut, "gc: warning: ignoring ambient BD_BIN %q (%s); using bd from PATH\n", raw, reason) //nolint:errcheck // best-effort stderr
}

// errBdNotOnPath reports that neither the workspace pin nor the ambient
// lookup produced a bd executable. Callers phrase their own remediation.
var errBdNotOnPath = errors.New("bd not found in PATH")

// resolveBdBinaryForScope resolves the bd executable a scope's commands run.
// The city scope and rigs that inherit its backend use the workspace pin so
// every command speaks the same schema as the managed runtime. A rig whose
// metadata names the dolt backend but whose endpoint is inherited from the
// city is served by the city's managed Dolt and so inherits the pin too, and
// so does a gc-owned proxied-server rig (what `gc rig add` creates in a
// born-split city): its metadata names a backend of its own, but it is gc's
// own managed store, and its runtime env starts from the city's, which carries
// the pinned BD_BIN, so gc's own bd calls for it already run the pin (#9262).
// A rig that explicitly overrides the city backend otherwise keeps the ambient
// lookup unless it carries a complete storage binding of its own. An ambient
// miss is errBdNotOnPath so callers can phrase their own remediation; a
// configured but unresolvable pin is returned verbatim rather than masked as a
// missing binary.
func resolveBdBinaryForScope(cityPath, scopeRoot string) (string, error) {
	bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot)
	if err != nil {
		return "", err
	}
	usesCityBackend := samePath(cityPath, scopeRoot) || !scopeOverridesCityBackend(cityPath, scopeRoot) ||
		scopeInheritsCityDoltEndpoint(cityPath, scopeRoot)
	gcOwnedProxied := !bound && !usesCityBackend && scopeUsesProxiedDoltMode(cityPath, scopeRoot)
	if bound || usesCityBackend || gcOwnedProxied {
		pinned, err := workspacePinnedBdBinary(cityPath)
		if err != nil {
			return "", err
		}
		if pinned = strings.TrimSpace(pinned); filepath.IsAbs(pinned) {
			return pinned, nil
		}
	}
	bdPath, err := exec.LookPath("bd")
	if err != nil {
		return "", errBdNotOnPath
	}
	return bdPath, nil
}

// scopeStoreIsExternallyBound reports whether a scope's bead store is served by
// a storage binding gc does not manage: the scope carries a complete binding of
// its own, or it inherits the city's the way applyCanonicalScopeBackendEnv
// does. A scope that overrides the city backend never reads the city binding,
// so a fault in it is not that scope's fault and answers false rather than
// taking the scope offline. Only the scope's own binding surfaces an error.
//
// This is the single predicate for "gc does not own this store": whether to
// project a Dolt environment, whether to manage or recover a Dolt runtime, and
// whether the scope needs a local Dolt identity are all the same question asked
// from different places. A site that answers it some other way is how the store
// gc does not serve acquires a Dolt server.
func scopeStoreIsExternallyBound(cityPath, scopeRoot string) (bool, error) {
	completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(scopeRoot))
	if err != nil || completeBinding {
		return completeBinding, err
	}
	if samePath(cityPath, scopeRoot) || scopeOverridesCityBackend(cityPath, scopeRoot) {
		return false, nil
	}
	inherited, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
	return err == nil && inherited, nil
}

// scopeStoreIsExternallyBoundBestEffort answers scopeStoreIsExternallyBound for
// callers that have no way to report a read failure. A scope whose binding
// cannot be read is treated as gc's own, which is the conservative answer: the
// paths that would then run all fail loudly on their own metadata read.
func scopeStoreIsExternallyBoundBestEffort(cityPath, scopeRoot string) bool {
	bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot)
	return err == nil && bound
}

func bdStoreForCity(dir, cityPath string) *beads.BdStore {
	return bdStoreForCityWithConfig(dir, cityPath, nil)
}

// bdStoreForCityWithConfig is bdStoreForCity for a caller that already holds
// this city's config: the issue prefix and store options are read from cfg
// instead of reloading city.toml and every pack include. A nil cfg is loaded
// here (a failed load leaves it nil, as bdStoreForCity always has).
func bdStoreForCityWithConfig(dir, cityPath string, cfg *config.City) *beads.BdStore {
	if cfg == nil {
		loaded, err := loadCityConfig(cityPath, io.Discard)
		if err == nil {
			cfg = loaded
		}
	}
	reapStaleBdExportJSONL(dir)
	return beads.NewBdStoreWithPrefix(
		dir,
		withBdReadMemo(cityPath, bdCommandRunnerForCity(cityPath)),
		issuePrefixForScope(dir, cityPath, cfg),
		bdStoreOptionsWithReadMemo(cityPath, cfg)...,
	)
}

// bdStoreForRig opens a bead store at rigDir using rig-level Dolt config
// when available, falling back to city-level config. Use this when the rig
// may have its own Dolt server (e.g., shared from another city).
func bdStoreForRig(rigDir, cityPath string, cfg *config.City, knownPrefix ...string) *beads.BdStore {
	prefix := issuePrefixForScope(rigDir, cityPath, cfg)
	if prefix == "" {
		for _, candidate := range knownPrefix {
			if strings.TrimSpace(candidate) != "" {
				prefix = candidate
				break
			}
		}
	}
	reapStaleBdExportJSONL(rigDir)
	return beads.NewBdStoreWithPrefix(
		rigDir,
		withBdReadMemo(cityPath, bdCommandRunnerForRig(cityPath, cfg, rigDir)),
		prefix,
		bdStoreOptionsWithReadMemo(cityPath, cfg)...,
	)
}

func bdStoreOptionsForConfig(cfg *config.City) []beads.BdStoreOption {
	var opts []beads.BdStoreOption
	if cfg != nil && cfg.Beads.UsesBD105CLISemantics() {
		opts = append(opts, beads.WithBdStoreListSkipLabels(true))
	}
	// Every bd-backed store this binary opens is a work ledger, so the classes
	// a split city serves elsewhere are exactly the classes its SQL reads must
	// refuse. Nil on a city that relocates nothing, which leaves the option
	// list byte-identical to what it was.
	if relocated := relocatedBeadClasses(cfg); len(relocated) > 0 {
		opts = append(opts, beads.WithBdStoreRelocatedClasses(relocated...))
	}
	return opts
}

// reapStaleBdExportJSONL removes .beads/issues.jsonl best-effort when the
// scope is gc-managed. The file is a stale export from when bd's auto-export
// was on (the upstream default); keeping it on disk causes bd 1.x to detect
// a "fresh clone" / "empty database" on the next write and stall bd create /
// gc mail send for the full 2m subprocess timeout while it re-imports the
// JSONL (sa-41j3kp).
//
// Cleanup conditions (any of which proves the scope is gc-managed and the
// JSONL is therefore stale, unless export.auto:true explicitly retains it):
//
//   - config.yaml explicitly sets export.auto:false (PR 1965 canonical state)
//   - config.yaml's gc.endpoint_origin is one of the managed origins
//
// Best-effort: any error is ignored because the env-var BD_EXPORT_AUTO=false
// in bdRuntimeEnv is a second line of defense, and a concurrent reader of the
// file (e.g., a bd-aware viewer) shouldn't fail the caller's operation. Reads
// use os.Stat/os.Remove (not fsys.OSFS) so the helper stays callable from
// store constructors that don't carry an fs seam.
func reapStaleBdExportJSONL(scopeRoot string) {
	scopeRoot = strings.TrimSpace(scopeRoot)
	if scopeRoot == "" {
		return
	}
	jsonlPath := filepath.Join(scopeRoot, ".beads", "issues.jsonl")
	if _, err := os.Stat(jsonlPath); err != nil {
		// Fast path: no file → nothing to do. This is the steady state
		// once the cleanup has run once, so the rest of the helper is
		// only reached during the one-shot transition.
		return
	}
	if !scopeJSONLIsReapable(fsys.OSFS{}, scopeRoot) {
		// Unmanaged scope: leave the file alone. Removing it under those
		// conditions could race with a legitimate auto-exporter (e.g., a
		// rig that opted out of managed canonicalization).
		return
	}
	_ = os.Remove(jsonlPath)
}

// scopeJSONLIsReapable reports whether a scope's .beads/config.yaml proves
// the scope is gc-managed under the canonical (non-explicit) shape. An
// explicit export.auto:true is the scope-independent retention opt-out; it
// takes precedence over endpoint ownership so cities can retain JSONL without
// claiming the rig-only EndpointOriginExplicit topology. A config that exists
// but cannot be read is never reaped, since it may hold that opt-out.
//
// Otherwise, either of two signals counts as proof:
//   - export.auto is explicitly false (PR 1965 wrote it; the user did not
//     opt back into auto-export afterward)
//   - gc.endpoint_origin is one of the canonical managed origins (the scope
//     was initialized by gc, even if the export.auto key has not yet been
//     normalized into the config on disk)
//
// Either signal alone is sufficient: the first covers post-normalization
// state, the second covers the transitional state where samtown-style
// long-lived cities still have a pre-PR-1965 config but were always
// gc-managed.
//
// EndpointOriginExplicit is intentionally excluded: per PR 1965, that is
// the deliberate opt-out path for rigs that want to keep JSONL-based
// sharing, so issues.jsonl there is load-bearing, not stale. The
// endpoint-origin check runs ahead of the export.auto:false signal so that
// an opt-out rig that *also* has export.auto:false (e.g. left over from a
// prior canonicalization, or hand-set) is still never reaped.
func scopeJSONLIsReapable(fs fsys.FS, scopeRoot string) bool {
	configPath := filepath.Join(scopeRoot, ".beads", "config.yaml")
	// One snapshot of export.auto for both arms below: re-reading the file
	// after the endpoint-origin switch would answer from a config that may
	// have been rewritten in between. A config that cannot be read may hide
	// an explicit true, so a read error leaves the file alone.
	autoExport, autoExportSet, autoExportErr := contract.ReadExportAuto(fs, configPath)
	if autoExportErr != nil || (autoExportSet && autoExport) {
		return false
	}
	state, stateOK, stateErr := contract.ReadConfigState(fs, configPath)
	if stateErr == nil && stateOK {
		switch state.EndpointOrigin {
		case contract.EndpointOriginExplicit:
			// Deliberate opt-out — JSONL is load-bearing, leave alone
			// regardless of any other signal in the config.
			return false
		case contract.EndpointOriginManagedCity,
			contract.EndpointOriginCityCanonical,
			contract.EndpointOriginInheritedCity:
			return true
		}
	}
	// The early return above already consumed a read error and an explicit
	// true, so a present key here is an explicit false.
	return autoExportSet
}

func controlBdStoreForCity(dir, cityPath string, cfg *config.City) *beads.BdStore {
	reapStaleBdExportJSONL(dir)
	return beads.NewBdStoreWithPrefix(
		dir,
		withBdReadMemo(cityPath, controlBdCommandRunnerForCity(cityPath)),
		issuePrefixForScope(dir, cityPath, cfg),
		bdStoreOptionsWithReadMemo(cityPath, cfg)...,
	)
}

func controlBdStoreForRig(rigDir, cityPath string, cfg *config.City, knownPrefix ...string) *beads.BdStore {
	prefix := issuePrefixForScope(rigDir, cityPath, cfg)
	if prefix == "" {
		for _, candidate := range knownPrefix {
			if strings.TrimSpace(candidate) != "" {
				prefix = candidate
				break
			}
		}
	}
	reapStaleBdExportJSONL(rigDir)
	return beads.NewBdStoreWithPrefix(
		rigDir,
		withBdReadMemo(cityPath, controlBdCommandRunnerForRig(cityPath, cfg, rigDir)),
		prefix,
		bdStoreOptionsWithReadMemo(cityPath, cfg)...,
	)
}

func controlBdCommandRunnerForCity(cityPath string) beads.CommandRunner {
	return countControlBdCalls(bdCommandRunnerWithManagedRetryErr(cityPath, func(dir string) (map[string]string, error) {
		env, err := bdRuntimeEnvWithError(cityPath)
		env["BEADS_DIR"] = filepath.Join(dir, ".beads")
		applyControllerBdEnv(env)
		return env, err
	}))
}

func controlBdCommandRunnerForRig(cityPath string, cfg *config.City, rigDir string) beads.CommandRunner {
	return countControlBdCalls(bdCommandRunnerWithManagedRetryErr(cityPath, func(_ string) (map[string]string, error) {
		env, err := bdRuntimeEnvForRigWithError(cityPath, cfg, rigDir)
		applyControllerBdEnv(env)
		return env, err
	}))
}

func applyExportSuppressionEnv(env map[string]string) {
	env["BD_EXPORT_AUTO"] = "false"
}

func applyControllerBdEnv(env map[string]string) {
	applyExportSuppressionEnv(env)
	if strings.TrimSpace(os.Getenv("BEADS_ACTOR")) == "" {
		env["BEADS_ACTOR"] = "controller"
	}
}

func issuePrefixForScope(scopeRoot, cityPath string, cfg *config.City) string {
	if prefix := readScopeIssuePrefix(scopeRoot); prefix != "" {
		return prefix
	}
	if cfg == nil {
		return ""
	}
	scopeRoot = filepath.Clean(scopeRoot)
	if filepath.Clean(cityPath) == scopeRoot {
		return config.EffectiveHQPrefix(cfg)
	}
	for i := range cfg.Rigs {
		rigPath := resolveStoreScopeRoot(cityPath, cfg.Rigs[i].Path)
		if filepath.Clean(rigPath) == scopeRoot {
			return cfg.Rigs[i].EffectivePrefix()
		}
	}
	return ""
}

func readScopeIssuePrefix(scopeRoot string) string {
	prefix, ok, err := contract.ReadIssuePrefix(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok {
		return ""
	}
	return prefix
}

func bdCommandRunnerForRig(cityPath string, cfg *config.City, rigDir string) beads.CommandRunner {
	return bdCommandRunnerWithManagedRetryErr(cityPath, func(_ string) (map[string]string, error) {
		return bdRuntimeEnvForRigWithError(cityPath, cfg, rigDir)
	})
}

func canonicalScopeDoltTarget(cityPath, scopeRoot string) (contract.DoltConnectionTarget, bool, error) {
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil {
		return contract.DoltConnectionTarget{}, false, err
	}
	if resolved.Kind != contract.ScopeConfigAuthoritative {
		return contract.DoltConnectionTarget{}, false, nil
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot)
	if err != nil {
		return contract.DoltConnectionTarget{}, true, err
	}
	return target, true, nil
}

// k8sSessionStoreIdentityEnv projects the canonical identity for one session's
// selected store scope. It is called with the scope-specific backend env, never
// from controller process env, so a rig worker cannot inherit the HQ identity.
func k8sSessionStoreIdentityEnv(cityPath, scopeRoot string, cfg *config.City, backendEnv map[string]string) (map[string]string, error) {
	scopeRoot = filepath.Clean(scopeRoot)
	identity := map[string]string{
		"GC_BEADS_PROJECT_ID": "",
		"GC_BEADS_PREFIX":     "",
		"GC_DOLT_DATABASE":    "",
		"GC_STORE_ROOT":       scopeRoot,
		"GC_STORE_SCOPE":      "rig",
		"GC_BEADS_SCOPE_ROOT": scopeRoot,
	}
	if samePath(cityPath, scopeRoot) {
		identity["GC_STORE_SCOPE"] = "city"
	}

	host := strings.TrimSpace(backendEnv["GC_DOLT_HOST"])
	port := strings.TrimSpace(backendEnv["GC_DOLT_PORT"])
	if host == "" {
		host = strings.TrimSpace(backendEnv["BEADS_DOLT_SERVER_HOST"])
	}
	if port == "" {
		port = strings.TrimSpace(backendEnv["BEADS_DOLT_SERVER_PORT"])
	}
	// A withheld managed-local target has no endpoint here but still projects a
	// hosted endpoint into the pod, so it needs the same store identity.
	managedLocal := strings.TrimSpace(backendEnv["GC_DOLT_MANAGED_LOCAL"]) == "1"
	if host == "" && port == "" && !managedLocal {
		return identity, nil
	}
	if host != "" && port == "" {
		return nil, fmt.Errorf("hosted Dolt scope %q has a host without a port", scopeRoot)
	}

	metadataPath := scopeMetadataJSONPath(scopeRoot)
	metadata, metadataOK, err := contract.LoadMetadataState(fsys.OSFS{}, metadataPath)
	if err != nil {
		return nil, fmt.Errorf("hosted Dolt scope %q metadata: %w", scopeRoot, err)
	}
	if !metadataOK || (metadata.Backend != "" && metadata.Backend != "dolt") {
		return nil, fmt.Errorf("hosted Dolt endpoint for scope %q has no Dolt store metadata", scopeRoot)
	}
	projectID, projectOK, err := contract.ReadProjectIdentity(fsys.OSFS{}, scopeRoot)
	if err != nil {
		return nil, fmt.Errorf("hosted Dolt scope %q project identity: %w", scopeRoot, err)
	}
	if !projectOK {
		return nil, fmt.Errorf("hosted Dolt scope %q is missing project identity at %q", scopeRoot, contract.ProjectIdentityPath(scopeRoot))
	}
	if metadataID, ok, err := readMetadataProjectID(metadataPath); err != nil {
		return nil, fmt.Errorf("hosted Dolt scope %q metadata project identity: %w", scopeRoot, err)
	} else if !ok {
		// Pod startup requires this mirror; fail here with the repair, not by
		// provisioning a pod that can never pass.
		return nil, fmt.Errorf("hosted Dolt scope %q metadata %q is missing project_id; set it to %q", scopeRoot, metadataPath, projectID)
	} else if metadataID != projectID {
		return nil, fmt.Errorf("hosted Dolt scope %q has inconsistent project identity at %q: identity=%q metadata.json=%q", scopeRoot, contract.ProjectIdentityPath(scopeRoot), projectID, metadataID)
	}
	prefix := strings.TrimSpace(issuePrefixForScope(scopeRoot, cityPath, cfg))
	if prefix == "" {
		return nil, fmt.Errorf("hosted Dolt scope %q is missing its beads issue prefix", scopeRoot)
	}
	database, databaseOK, err := contract.ReadDoltDatabase(fsys.OSFS{}, metadataPath)
	if err != nil {
		return nil, fmt.Errorf("hosted Dolt scope %q database identity: %w", scopeRoot, err)
	}
	if !databaseOK || strings.TrimSpace(database) == "" {
		return nil, fmt.Errorf("hosted Dolt scope %q is missing .beads/metadata.json dolt_database", scopeRoot)
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot)
	if err != nil {
		return nil, fmt.Errorf("hosted Dolt scope %q connection target: %w", scopeRoot, err)
	}
	if target.Database != database {
		return nil, fmt.Errorf("hosted Dolt scope %q has inconsistent database identity: metadata=%q target=%q", scopeRoot, database, target.Database)
	}
	if strings.TrimSpace(target.Socket) != "" {
		return nil, fmt.Errorf("hosted Dolt scope %q uses a socket binding that Kubernetes sessions cannot project", scopeRoot)
	}

	identity["GC_BEADS_PROJECT_ID"] = projectID
	identity["GC_BEADS_PREFIX"] = prefix
	identity["GC_DOLT_DATABASE"] = database
	return identity, nil
}

func readMetadataProjectID(metadataPath string) (string, bool, error) {
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		return "", false, err
	}
	var metadata struct {
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return "", false, err
	}
	projectID := strings.TrimSpace(metadata.ProjectID)
	return projectID, projectID != "", nil
}

// canonicalScopeDoltProjectionAuthoritative reports whether canonical
// Dolt projection would resolve auth for the city scope: the city's store
// is gc's to project, and the scope config resolves authoritative — the
// same ResolveScopeConfigState gate applyOrderExecCanonicalDoltEnv and its
// managed fallback apply before calling applyCanonicalDoltAuthEnv.
// Callers that feed ambient environments into the projection use this
// to strip untrusted password mirrors from the resolution input without
// breaking the strict no-op pass-through for non-authoritative scopes.
// A city served by a storage binding gets no projection at all, so
// stripping its operator-set password mirrors would remove auth nothing
// downstream restores.
func canonicalScopeDoltProjectionAuthoritative(cityPath string) bool {
	if scopeStoreIsExternallyBoundBestEffort(cityPath, cityPath) {
		return false
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil {
		return false
	}
	return resolved.Kind == contract.ScopeConfigAuthoritative
}

func applyCanonicalDoltTargetEnv(env map[string]string, target contract.DoltConnectionTarget) {
	if env == nil {
		return
	}
	if socket := strings.TrimSpace(target.Socket); socket != "" {
		delete(env, "GC_DOLT_HOST")
		delete(env, "GC_DOLT_PORT")
		env["BEADS_DOLT_SERVER_SOCKET"] = socket
		return
	}
	delete(env, "BEADS_DOLT_SERVER_SOCKET")
	// GC-owned projections must use the resolved target, not ambient parent
	// shell host/port. Stale GC_DOLT_HOST/PORT was causing gc bd and projected
	// session flows to drift away from the canonical external endpoint.
	if shouldProjectResolvedDoltHost(target) {
		env["GC_DOLT_HOST"] = strings.TrimSpace(target.Host)
	} else {
		delete(env, "GC_DOLT_HOST")
	}
	if strings.TrimSpace(target.Port) != "" {
		env["GC_DOLT_PORT"] = target.Port
	} else {
		delete(env, "GC_DOLT_PORT")
	}
}

func shouldProjectResolvedDoltHost(target contract.DoltConnectionTarget) bool {
	host := strings.TrimSpace(target.Host)
	if host == "" {
		return false
	}
	if target.External {
		return true
	}
	return !managedLocalDoltHost(host)
}

func applyCanonicalDoltAuthEnv(env map[string]string, cityPath, scopeRoot string, target contract.DoltConnectionTarget) {
	if env == nil {
		return
	}
	authScopeRoot := doltauth.AuthScopeRoot(cityPath, scopeRoot, target)
	if !samePath(authScopeRoot, cityPath) {
		clearProjectedDoltPasswordEnv(env)
	}
	applyResolvedDoltAuthEnv(env, authScopeRoot, strings.TrimSpace(target.User))
}

// applyCompleteNonDoltStorageBindingEnv is the whole of gc's support for a
// backend it does not implement, and the reason no other support is needed.
//
// A scope carrying a complete storage binding is served by the linked beads
// library reading the workspace's own configuration. So gc withholds the
// entire projected backend namespace rather than a list of keys — the set of
// variables that library reads is the library's to grow — sets only the bd
// binary to run, and preserves a credentials file the operator pointed at. The
// library's credential ladder does the rest. Nothing here branches on which
// backend the binding names, which is why no name has to be registered, no
// connection shape parsed, and no credential resolved on this side.
func applyCompleteNonDoltStorageBindingEnv(env map[string]string, cityPath, scopeRoot string) (bool, error) {
	completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(scopeRoot))
	if err != nil || !completeBinding {
		return completeBinding, err
	}
	hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath)
	if err != nil {
		return true, err
	}
	credentialsFile := completeBindingCredentialsFile(env, scopeRoot, hosted)
	setExecProjectedBackendEnvEmpty(env)
	if credentialsFile != "" {
		env["BEADS_CREDENTIALS_FILE"] = credentialsFile
	}
	if err := applyHostedBeadsCredentialEnv(env, cityPath); err != nil {
		return true, err
	}
	bdBin, err := workspacePinnedBdBinary(cityPath)
	if err != nil {
		return true, err
	}
	env["BD_BIN"] = bdBin
	return true, nil
}

// applyHostedBeadsCredentialEnv selects the credential command for bd
// subprocesses. Existing legacy helpers always win. Otherwise, and only for
// the exact hosted beads-workspace storage selector, gc installs its fixed
// bridge to the credential-provider protocol.
func applyHostedBeadsCredentialEnv(env map[string]string, cityPath string) error {
	if env == nil {
		return nil
	}
	selected, err := citySelectsHostedBeadsCredentialProvider(cityPath)
	if err != nil {
		return err
	}
	if selected {
		// Exact hosted bindings must not inherit any part of the BEADS_*
		// namespace. Explicit compatibility values below are projected into the
		// map before the command runner applies it; ambient BEADS_* values are
		// never treated as authorization for this binding.
		withholdAmbientHostedBeadsEnv(env)
	}
	if command := strings.TrimSpace(env["GC_DOLT_CRED_CMD"]); command != "" {
		env["BEADS_DOLT_CREDENTIAL_COMMAND"] = command
		return nil
	}
	if strings.TrimSpace(env["BEADS_DOLT_CREDENTIAL_COMMAND"]) != "" {
		return nil
	}
	if command := strings.TrimSpace(os.Getenv("GC_DOLT_CRED_CMD")); command != "" {
		env["BEADS_DOLT_CREDENTIAL_COMMAND"] = command
		return nil
	}
	// The ambient BEADS_* namespace is untrusted for the exact hosted
	// workspace selector. In particular, an inherited credential command must
	// not replace the bridge selected below. Non-hosted/legacy paths retain the
	// historical ambient fallback for compatibility, read through the native-open
	// env guard: a concurrent scope's native open projects its own credential
	// command into the process env for the length of the open.
	if !selected {
		if command := strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_DOLT_CREDENTIAL_COMMAND")); command != "" {
			env["BEADS_DOLT_CREDENTIAL_COMMAND"] = command
			return nil
		}
		return nil
	}
	command, err := hostedBeadsCredentialCommand()
	if err != nil {
		return err
	}
	projectCredentialProviderEnv(env)
	env["BEADS_DOLT_CREDENTIAL_COMMAND"] = command
	return nil
}

// beadsCommandRunnerForHostedCity chooses the hermetic runner only for the
// exact hosted Beads workspace binding. Explicit values in env remain valid
// overrides; only the inherited BEADS_* namespace is withheld by the variant.
func beadsCommandRunnerForHostedCity(cityPath string, env map[string]string) (beads.CommandRunner, error) {
	selected, err := citySelectsHostedBeadsCredentialProvider(cityPath)
	if err != nil {
		return nil, err
	}
	if selected {
		return beadsExecCommandRunnerWithEnvWithoutAmbientBeads(env), nil
	}
	return beadsExecCommandRunnerWithEnv(env), nil
}

// withholdAmbientHostedBeadsEnv pins every ambient BEADS_* key absent from an
// explicit projection to an empty value. Runtime adapters interpret empty
// values as removal, so unknown variables cannot flow into an agent session.
func withholdAmbientHostedBeadsEnv(env map[string]string) {
	if env == nil {
		return
	}
	for _, entry := range processEnvSnapshotExcludingNativeDoltOpen() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(key, "BEADS_") {
			continue
		}
		if _, explicit := env[key]; !explicit {
			env[key] = ""
		}
	}
}

// projectCredentialProviderEnv carries the provider argv configuration into
// subprocess and session maps. LookupEnv is intentional: an explicitly empty
// override is invalid configuration and must reach the bridge so invocation
// fails closed instead of silently using the default provider.
func projectCredentialProviderEnv(env map[string]string) {
	if env == nil {
		return
	}
	if _, exists := env[registryCredentialProviderEnv]; exists {
		return
	}
	if raw, configured := os.LookupEnv(registryCredentialProviderEnv); configured {
		env[registryCredentialProviderEnv] = raw
	}
}

// hostedCredentialProbeLoad is the load option set for the hosted Beads
// credential probe below, which loads city.toml only to read one boolean off
// the storage binding and then discards the Provenance.
//
// The load-time revision snapshot content-hashes every pack directory —
// reading and SHA-256ing every file, recursively — so that a later
// config.Revision() can compare against the tree as it was loaded. This probe
// never computes a Revision, so nothing it loads can observe the snapshot.
//
// It is declined here rather than left as harmless prefetch because of where
// this probe sits: beadsCommandRunnerForHostedCity calls it once per bd
// command-runner construction, which is once per bd subprocess. On a
// long-running controller that is thousands of loads per reconcile tick.
// Measured on gc-management 2026-09-16 (ga-s3cnmy): 72.7% of ALL controller
// CPU sat inside config.LoadWithIncludesOptions, 80% of that under this
// function, and declining the snapshot cut one load from 94.6ms to 38.8ms.
//
// Same reasoning as advisoryLoad in cmd_agent.go, whose own guard test
// (TestCityConfigLoadersDeclineTheRevisionSnapshot) deliberately scoped itself
// to that file and left the other Provenance-discarding call sites — this one
// among them — for later.
var hostedCredentialProbeLoad = config.LoadOptions{SkipRevisionSnapshot: true}

// hostedCredentialProbeCache memoizes citySelectsHostedBeadsCredentialProvider
// per city.
//
// The probe answers one boolean, but answering it composes the whole city
// config: city.toml, every include, and the pack discovery those pull in. The
// bd environment builder asks up to three times per bd subprocess (once per
// scope-resolution branch), and a single `gc ready` on maintainer-city loaded
// its 118 KB config 147 times — 30 s of a 33 s query and 381k file opens
// (cherry, 2026-09-23, after ga-s3cnmy had already dropped the snapshot). The
// long-running supervisor asks thousands of times per tick.
//
// Entries are keyed by the normalized city.toml path and validated on every
// hit against the size and mtime of every source file the load reported
// (city.toml and each include), so an edit to any of them is observed on the
// next call without a restart. Errors are never cached.
var hostedCredentialProbeCache sync.Map // normalized city.toml path → *hostedCredentialProbeEntry

// hostedCredentialProbeLoads counts the probe's config loads (its cache misses)
// so tests can assert that repeated probes reuse the entry. Inside an
// invocation scope a miss is answered by the memo rather than composed again;
// composedCityConfigLoads counts real compositions.
var hostedCredentialProbeLoads atomic.Int64

type hostedCredentialProbeEntry struct {
	selected bool
	sources  []hostedCredentialProbeSource
}

type hostedCredentialProbeSource struct {
	path    string
	size    int64
	modTime time.Time
}

func statHostedCredentialProbeSource(path string) (hostedCredentialProbeSource, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return hostedCredentialProbeSource{}, false
	}
	return hostedCredentialProbeSource{path: path, size: fi.Size(), modTime: fi.ModTime()}, true
}

func (e *hostedCredentialProbeEntry) valid() bool {
	for _, want := range e.sources {
		got, ok := statHostedCredentialProbeSource(want.path)
		if !ok || got.size != want.size || !got.modTime.Equal(want.modTime) {
			return false
		}
	}
	return true
}

// resetHostedCredentialProbeCache drops every memoized probe (tests only).
func resetHostedCredentialProbeCache() {
	hostedCredentialProbeCache.Range(func(key, _ any) bool {
		hostedCredentialProbeCache.Delete(key)
		return true
	})
}

func citySelectsHostedBeadsCredentialProvider(cityPath string) (bool, error) {
	cityConfigPath := filepath.Join(cityPath, "city.toml")
	before, ok := statHostedCredentialProbeSource(cityConfigPath)
	if !ok {
		if _, err := os.Stat(cityConfigPath); errors.Is(err, os.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, fmt.Errorf("read hosted Beads credential configuration: %w", err)
		}
	}
	key := normalizePathForCompare(cityConfigPath)
	if v, loaded := hostedCredentialProbeCache.Load(key); loaded {
		if entry, isEntry := v.(*hostedCredentialProbeEntry); isEntry && entry.valid() {
			return entry.selected, nil
		}
		hostedCredentialProbeCache.Delete(key)
	}
	// Inside an invocation scope (a `gc bd` passthrough) this is answered from
	// the composition the rest of the command already read; see
	// invocationConfigMemo. Outside one it is a plain composed load.
	cfg, prov, err := loadComposedCityConfig(fsys.OSFS{}, cityConfigPath, hostedCredentialProbeLoad)
	hostedCredentialProbeLoads.Add(1)
	if err != nil {
		return false, fmt.Errorf("load hosted Beads credential configuration: %w", err)
	}
	selected := configSelectsHostedBeadsCredentialProvider(cfg)
	entry := &hostedCredentialProbeEntry{selected: selected}
	cacheable := true
	for _, source := range prov.Sources {
		stat, ok := statHostedCredentialProbeSource(source)
		if !ok {
			cacheable = false
			break
		}
		entry.sources = append(entry.sources, stat)
	}
	// A city.toml rewritten while the load was in flight could leave an
	// entry whose stat describes the new file but whose answer came from the
	// old one; skip caching so the next call reloads. A memo answer inside an
	// invocation scope can predate both stats, which this cannot see; only
	// the same one-shot command reads such an entry again, and it already
	// shares that composition.
	if after, ok := statHostedCredentialProbeSource(cityConfigPath); !ok || after != before {
		cacheable = false
	}
	if cacheable {
		hostedCredentialProbeCache.Store(key, entry)
	}
	return selected, nil
}

func configSelectsHostedBeadsCredentialProvider(cfg *config.City) bool {
	if cfg == nil {
		return false
	}
	storage := cfg.EffectiveStorage()
	shape, bindingName := storageSplitShapeOf(storage)
	if shape != storageSplitWhole {
		return false
	}
	binding, ok := storage.Bindings[bindingName]
	return ok &&
		binding.Provider == config.StorageProviderBeadsWorkspace &&
		strings.TrimSpace(binding.URL) != "" &&
		binding.Auth == config.StorageAuthCredentialProvider
}

// applyCanonicalScopeBackendEnv dispatches to the appropriate backend
// helper based on the scope's MetadataState.Backend.
//
// Returns (true, nil) when the scope is authoritative and the backend
// projection succeeded. Returns (false, nil) when the scope is
// non-authoritative — caller falls through to inherited-city. Returns
// (true, err) on a known backend that failed to project; caller MUST
// surface this error rather than retrying.
func applyCanonicalScopeBackendEnv(env map[string]string, cityPath, scopeRoot string) (bool, error) {
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil {
		return false, err
	}
	if resolved.Kind != contract.ScopeConfigAuthoritative {
		return false, nil
	}
	if completeBinding, err := applyCompleteNonDoltStorageBindingEnv(env, cityPath, scopeRoot); err != nil {
		return true, err
	} else if completeBinding {
		return true, nil
	}
	meta, _, metaErr := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if metaErr != nil {
		return true, metaErr
	}
	if resolved.State.EndpointOrigin == contract.EndpointOriginInheritedCity && meta.Backend == "" {
		if inherited, err := applyCityStorageBindingEnv(env, cityPath); err != nil {
			return true, err
		} else if inherited {
			return true, nil
		}
	}
	if resolved.State.EndpointOrigin == contract.EndpointOriginInheritedCity &&
		(meta.Backend == "" || meta.Backend == "doltlite") &&
		cityUsesDoltliteBeadsBackend(cityPath) {
		clearProjectedDoltEnv(env)
		env["GC_BEADS_BACKEND"] = "doltlite"
		env["BEADS_BACKEND"] = "doltlite"
		mirrorBeadsDoltEnv(env)
		return true, nil
	}
	switch meta.Backend {
	case "", "dolt":
		return true, applyScopeRecordedDoltTargetEnv(env, cityPath, scopeRoot)
	case "doltlite":
		clearProjectedDoltEnv(env)
		env["GC_BEADS_BACKEND"] = "doltlite"
		env["BEADS_BACKEND"] = "doltlite"
		mirrorBeadsDoltEnv(env)
		return true, nil
	default:
		return true, unprojectableBackendError(meta.Backend, scopeRoot)
	}
}

// unprojectableBackendError refuses a backend this projector has no arm for.
//
// It reports the same four facts the metadata loader reports — the name, where
// it was found, what this build registers, and that nothing was opened —
// because an operator who meets one backend refusal must not have to learn a
// second vocabulary to read the next one. This is the last guard before a bd
// subprocess would inherit the ambient environment, so it never returns nil.
//
// A registered backend arriving here is a composition defect rather than bad
// metadata (a registrar added a name without an env-projection arm), and the
// message says so instead of telling the operator their metadata is wrong.
func unprojectableBackendError(backend, scopeRoot string) error {
	if err := contract.RecognizeBackend(backend); err != nil {
		return fmt.Errorf("%w (scope %s)", err, scopeRoot)
	}
	supported, err := contract.RegisteredBackends()
	if err != nil {
		return fmt.Errorf("backend %q for scope %s cannot be projected: %w; %s", backend, scopeRoot, err, contract.BackendNotOpenedGuarantee)
	}
	return fmt.Errorf("backend %q for scope %s is registered by this build but has no environment projection (registered: %s); %s",
		backend, scopeRoot, strings.Join(supported, ", "), contract.BackendNotOpenedGuarantee)
}

// applyCityStorageBindingEnv covers the two city-scope shapes the caller's
// Dolt projection does not: a complete storage binding, which withholds the
// whole projected namespace, and a backend this build cannot project, which is
// refused by name before any bd subprocess could inherit an ambient
// environment. Returns (false, nil) when the city names a backend the caller's
// Dolt path handles.
func applyCityStorageBindingEnv(env map[string]string, cityPath string) (bool, error) {
	if completeBinding, err := applyCompleteNonDoltStorageBindingEnv(env, cityPath, cityPath); err != nil {
		return true, err
	} else if completeBinding {
		return true, nil
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil {
		return false, err
	}
	if resolved.Kind != contract.ScopeConfigAuthoritative {
		return false, nil
	}
	meta, _, metaErr := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(cityPath))
	if metaErr != nil {
		return true, metaErr
	}
	switch meta.Backend {
	case "", "dolt", "doltlite":
		return false, nil
	default:
		return true, unprojectableBackendError(meta.Backend, cityPath)
	}
}

func scopeBackendIsDoltlite(cityPath, scopeRoot string) bool {
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err == nil && ok && meta.Backend != "" {
		return meta.Backend == "doltlite"
	}
	if samePath(cityPath, scopeRoot) {
		return cityUsesDoltliteBeadsBackend(cityPath)
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil || resolved.Kind != contract.ScopeConfigAuthoritative {
		return false
	}
	return resolved.State.EndpointOrigin == contract.EndpointOriginInheritedCity &&
		cityUsesDoltliteBeadsBackend(cityPath)
}

// scopeInheritsCityDoltEndpoint reports whether a rig whose metadata names the
// dolt backend still takes its endpoint from the city's managed Dolt, so its
// metadata backend is a restatement of the city's rather than an override.
func scopeInheritsCityDoltEndpoint(cityPath, scopeRoot string) bool {
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err != nil || !ok || strings.TrimSpace(meta.Backend) != "dolt" {
		return false
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	return err == nil && resolved.Kind == contract.ScopeConfigAuthoritative &&
		resolved.State.EndpointOrigin == contract.EndpointOriginInheritedCity
}

func scopeOverridesCityBackend(cityPath, scopeRoot string) bool {
	if samePath(cityPath, scopeRoot) {
		return false
	}
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err == nil && ok && strings.TrimSpace(meta.Backend) != "" {
		return true
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil || resolved.Kind != contract.ScopeConfigAuthoritative {
		return false
	}
	return resolved.State.EndpointOrigin != contract.EndpointOriginInheritedCity
}

// scopeMetadataJSONPath returns the absolute path to a scope's
// .beads/metadata.json. Centralized so the dispatcher and the recovery
// hook helpers agree on the file location.
func scopeMetadataJSONPath(scopeRoot string) string {
	return filepath.Join(scopeRoot, ".beads", "metadata.json")
}

// cityOwnsInitializedBdStore reports whether the city scope has a bd store of
// its own that gc could be asked to bring back: .beads/metadata.json is a
// regular file and .beads/redirect does not exist. Recovery restarts a managed
// Dolt server a city already had; it must never be a city's first start. A
// directory that merely carries city.toml (a checkout or worktree of a city
// repo, or a city-scope agent worktree reached through --city "$(pwd)") has no
// metadata.json, or points elsewhere through a redirect, and starting a server
// there leaves an orphaned dolt sql-server nothing can use: bd refuses a
// .beads/dolt without metadata.json. A redirect whose state cannot be read is
// answered as not owned, because gc starts no server for a scope it cannot
// classify.
func cityOwnsInitializedBdStore(cityPath string) bool {
	info, err := os.Stat(scopeMetadataJSONPath(cityPath))
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	_, err = os.Lstat(filepath.Join(cityPath, ".beads", "redirect"))
	return os.IsNotExist(err)
}

func applyCanonicalConfigStateDoltEnv(env map[string]string, cityPath, scopeRoot string, state contract.ConfigState) {
	target := contract.DoltConnectionTarget{
		Host:           strings.TrimSpace(state.DoltHost),
		Port:           strings.TrimSpace(state.DoltPort),
		User:           strings.TrimSpace(state.DoltUser),
		EndpointOrigin: state.EndpointOrigin,
		EndpointStatus: state.EndpointStatus,
		External:       true,
	}
	applyCanonicalDoltTargetEnv(env, target)
	applyCanonicalDoltAuthEnv(env, cityPath, scopeRoot, target)
	mirrorBeadsDoltScopeEnv(env, target)
}

func applyCanonicalScopeInitDoltEnv(env map[string]string, cityPath, scopeRoot string) error {
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil {
		return err
	}
	if resolved.Kind != contract.ScopeConfigAuthoritative {
		return nil
	}
	switch resolved.State.EndpointOrigin {
	case contract.EndpointOriginManagedCity:
		return nil
	case contract.EndpointOriginCityCanonical, contract.EndpointOriginExplicit:
		applyCanonicalConfigStateDoltEnv(env, cityPath, scopeRoot, resolved.State)
		return nil
	case contract.EndpointOriginInheritedCity:
		cityResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
		if err != nil {
			return err
		}
		if cityResolved.Kind == contract.ScopeConfigAuthoritative && cityResolved.State.EndpointOrigin == contract.EndpointOriginCityCanonical {
			applyCanonicalConfigStateDoltEnv(env, cityPath, scopeRoot, resolved.State)
		}
		return nil
	default:
		return nil
	}
}

var projectedDoltEnvKeys = []string{
	"GC_DOLT_HOST",
	"GC_DOLT_PORT",
	"GC_DOLT_USER",
	"GC_DOLT_PASSWORD",
	"BEADS_CREDENTIALS_FILE",
	"BEADS_DOLT_SERVER_HOST",
	"BEADS_DOLT_SERVER_PORT",
	"BEADS_DOLT_SERVER_SOCKET",
	"BEADS_DOLT_SERVER_USER",
	"BEADS_DOLT_PASSWORD",
	// BEADS_DOLT_SERVER_TLS is intentionally NOT a projected key: it is an
	// ambient hosted-gateway credential passthrough (see
	// hostedBeadsCredentialPassthroughKeys) with no per-scope source, so
	// mergeRuntimeEnv must not strip it. mirrorBeadsDoltEnv clears it (non-external
	// scopes) and mirrorBeadsDoltScopeEnv carries it (external endpoints) into the
	// native-open env instead.
}

var bdCLIRemoteSyncOptOutEnvKeys = [...]string{
	// BD_DOLT_SYNC_CLI_REMOTES is the key bd's BD-prefixed Viper env
	// binding consumes today; keep BEADS_DOLT_SYNC_CLI_REMOTES as a
	// compatibility alias only.
	"BD_DOLT_SYNC_CLI_REMOTES",
	"BEADS_DOLT_SYNC_CLI_REMOTES",
}

func appendBdCLIRemoteSyncOptOutEnvKeys(keys []string) []string {
	for _, key := range bdCLIRemoteSyncOptOutEnvKeys {
		keys = append(keys, key)
	}
	return keys
}

// bdAutoBackupOptOutEnvKeys disables bd's PersistentPostRun auto-backup —
// the hardcoded "backup_export" Dolt remote bd syncs on (almost) every
// invocation. A stuck-looping backup_export sync was the root cause of the
// 2026-06-08 town-wide Dolt wedge (ga-0eq): it saturated the commit path
// while oscillating not-found/already-exists. gc never relies on this path
// (managed backups run through mol-dog-backup), so it is pure downside here.
// BD_BACKUP_ENABLED is the key bd's BD-prefixed Viper env binding consumes
// today; keep BEADS_BACKUP_ENABLED as a compatibility alias only.
var bdAutoBackupOptOutEnvKeys = [...]string{
	"BD_BACKUP_ENABLED",
	"BEADS_BACKUP_ENABLED",
}

func appendBdAutoBackupOptOutEnvKeys(keys []string) []string {
	for _, key := range bdAutoBackupOptOutEnvKeys {
		keys = append(keys, key)
	}
	return keys
}

// bdContributorRoutingOptOutEnvKeys disables bd's fork/contributor
// auto-routing for gc-managed bd invocations. When a gcy-style store has
// routing.mode=auto and routing.contributor=~/.beads-planning persisted in
// its .beads config, upstream bd silently routes `create`/`list`/`update`
// to that out-of-band "planning" store while `show` (prefix-routed) and gc's
// in-process dispatch (sling/scale-check/hook pickup, which open the scope
// store directly via openCityStoreAt) keep reading the scope store. The
// result is a three-way split brain: a bead that `bd list --rig` shows is
// invisible to `bd show` and unresolvable by `gc sling`. gc owns scope→store
// resolution itself (BEADS_DIR + the rig registry), so contributor routing is
// pure downside here. Forcing routing.mode=off via the env override (which
// beadslib's getRoutingConfigValue / resolveRoutingConfigValue honor ahead of
// the persisted DB value) makes every gc-managed bd subcommand operate on the
// scope's own store — the same store sling and show already use.
//
// BD_ROUTING_MODE is the key bd's BD-prefixed Viper env binding consumes;
// BEADS_ROUTING_MODE is kept as a compatibility alias only.
var bdContributorRoutingOptOutEnvKeys = [...]string{
	"BD_ROUTING_MODE",
	"BEADS_ROUTING_MODE",
}

func appendBdContributorRoutingOptOutEnvKeys(keys []string) []string {
	for _, key := range bdContributorRoutingOptOutEnvKeys {
		keys = append(keys, key)
	}
	return keys
}

var (
	beadsExecCommandRunnerWithEnv                    = beads.ExecCommandRunnerWithEnv
	beadsExecCommandRunnerWithEnvWithoutAmbientBeads = beads.ExecCommandRunnerWithEnvWithoutAmbientBeads
	processEnvSnapshotExcludingNativeDoltOpen        = beads.ProcessEnvSnapshotExcludingNativeDoltOpen
	ambientNativeDoltOpenEnv                         = beads.AmbientNativeDoltOpenEnv
)

var recoverManagedBDCommand = func(cityPath string) error {
	script := gcBeadsBdScriptPath(cityPath)
	overrides := cityRuntimeEnvMapForCity(cityPath)
	// Recovering the legacy managed server is the path an in-place gc upgrade
	// most needs to keep working, so the GC_BIN pin is best effort here.
	if gcBin := bestEffortProviderLifecycleGCBinary(); gcBin != "" {
		overrides["GC_BIN"] = gcBin
	}
	if err := applyWorkspacePinnedBdBinary(overrides, cityPath); err != nil {
		return err
	}
	setProjectedDoltEnvEmpty(overrides)
	applyBdCLIRemoteSyncOptOut(overrides)
	applyBdAutoBackupOptOut(overrides)
	applyBdContributorRoutingOptOut(overrides)
	environ := mergeRuntimeEnv(processEnvSnapshotExcludingNativeDoltOpen(), overrides)
	environ = append(environ, providerLifecycleDoltPathEnv(cityPath)...)
	environ = withManagedDoltRecoverCaller(environ, managedDoltRecoverCallerBdRetry)
	return runProviderOpWithEnv(script, environ, "recover")
}

func setProjectedDoltEnvEmpty(env map[string]string) {
	for _, key := range projectedDoltEnvKeys {
		env[key] = ""
	}
}

func ensureProjectedDoltEnvExplicit(env map[string]string) {
	for _, key := range projectedDoltEnvKeys {
		if _, ok := env[key]; !ok {
			env[key] = ""
		}
	}
}

func clearProjectedDoltEnv(env map[string]string) {
	delete(env, "BEADS_DOLT_PROXIED_SERVER")
	for _, key := range projectedDoltEnvKeys {
		delete(env, key)
	}
}

// clearManagedDoltLifecycleEnv removes Gas City's direct sql-server control
// plane when beads owns a proxied server and its child Dolt process.
func clearManagedDoltLifecycleEnv(env map[string]string) {
	for _, key := range []string{
		"GC_PACK_STATE_DIR", "GC_DOLT_DATA_DIR", "GC_DOLT_LOG_FILE",
		"GC_DOLT_STATE_FILE", "GC_DOLT_PID_FILE", "GC_DOLT_LOCK_FILE",
		"GC_DOLT_CONFIG_FILE", "GC_DOLT_ARCHIVE_LEVEL", "GC_DOLT_AUTO_GC_ENABLED",
		"GC_DOLT_MAX_CONNECTIONS", "GC_DOLT_READ_TIMEOUT_MILLIS",
		"GC_DOLT_WRITE_TIMEOUT_MILLIS", "GC_DOLT_LOCK_RELEASE_TIMEOUT_MS",
		"GC_DOLT_WAIT_TIMEOUT", "GC_DOLT_CONCURRENT_START_READY_TIMEOUT_MS",
		"BEADS_DOLT_AUTO_START", "BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_SOCKET", "BEADS_DOLT_SERVER_USER", "BEADS_DOLT_SERVER_DATABASE",
		"BEADS_DOLT_SERVER_MODE",
	} {
		delete(env, key)
	}
}

// applyProxiedDoltEnv projects the environment a child bd process needs when
// beads owns the scope through its proxied-server UOW path.
//
// clearManagedDoltLifecycleEnv deliberately drops BEADS_DOLT_AUTO_START here,
// and that removal is the honest state of the world rather than a policy: on
// bd v1.3.0-rc.2 the variable is INERT on the proxied path. Every ordinary
// command short-circuits into the proxied UOW provider (beads
// cmd/bd/main.go:1758) before the Dolt auto-start policy is consulted, so any
// bd read — a dashboard sample, gc doctor, a straggler agent — restarts the
// proxy and its Dolt child. Retiring them is `gc stop`'s job (see
// shutdownBeadsProvider and cmdStopBodyWithoutSuccess), not an env var's.
func applyProxiedDoltEnv(env map[string]string) {
	clearProjectedDoltEnv(env)
	clearManagedDoltLifecycleEnv(env)
	env["GC_BEADS_BACKEND"] = "dolt"
	env["BEADS_BACKEND"] = "dolt"
	env["BEADS_DOLT_PROXIED_SERVER"] = "1"
}

// applyProxiedSharedServerOptOut keeps a gc-owned scope out of bd's user-level
// shared-server mode.
//
// bd resolves dolt.shared-server through its layered config (env >
// BEADS_DIR/project .beads/config.yaml > ~/.config/bd/config.yaml >
// ~/.beads/config.yaml). A user-level `dolt.shared-server: true` therefore
// relocates every proxied scope that does not say otherwise into
// ~/.beads/shared-server — silently, and with one Dolt root for every city on
// the host, so two cities' `hq` stores become one database — and queues every
// bd call on a managed server-mode scope behind that root's gate lock, which a
// bd init under the same HOME takes exclusively (gm-uasy78). gc never
// supported that topology (v1.4.2 refused it loudly), so every bd process gc
// spawns for a scope gc OWNS (gcOwnsScope) pins the mode off:
//
//   - BD_DOLT_SHARED_SERVER=false is bd's viper env binding for the key and
//     outranks every config file layer;
//   - BEADS_DOLT_SHARED_SERVER is bd's separate env switch, checked BEFORE the
//     config layer and only for "1"/"true". Deleting it from the projection is
//     not enough when the parent process carries it (the runners layer this map
//     over the inherited environment), so it is pinned to "0" — a value bd
//     reads as "not forced on" and then falls through to the BD_ override.
//
// The scope's own config.yaml carries the same pin (see
// ensureGCOwnedProxiedScopeSharedServerOff) for the bd processes gc does not
// spawn — an agent running `bd` in its shell. A scope gc merely found gets
// neither, so gc's bd and an agent's bd resolve it the same way.
func applyProxiedSharedServerOptOut(env map[string]string) {
	env[proxiedSharedServerModeEnv] = "0"
	env[proxiedSharedServerConfigEnv] = "false"
}

// clearProxiedSharedServerOptOut drops the projection applyProxiedSharedServerOptOut
// adds, for a scope gc does not own.
func clearProxiedSharedServerOptOut(env map[string]string) {
	delete(env, proxiedSharedServerModeEnv)
	delete(env, proxiedSharedServerConfigEnv)
}

const (
	// proxiedSharedServerModeEnv is bd's shared-server env switch
	// (doltserver.IsSharedServerMode); only "1"/"true" turn it on.
	proxiedSharedServerModeEnv = "BEADS_DOLT_SHARED_SERVER"
	// proxiedSharedServerConfigEnv is bd's viper env binding for the
	// dolt.shared-server config key (prefix BD_, "." and "-" -> "_").
	proxiedSharedServerConfigEnv = "BD_DOLT_SHARED_SERVER"
)

var projectedBeadsBackendEnvKeys = []string{
	"GC_BEADS_BACKEND",
	"BEADS_BACKEND",
}

func clearProjectedBeadsBackendEnv(env map[string]string) {
	for _, key := range projectedBeadsBackendEnvKeys {
		delete(env, key)
	}
}

func clearProjectedDoltPasswordEnv(env map[string]string) {
	delete(env, "GC_DOLT_PASSWORD")
	delete(env, "BEADS_DOLT_PASSWORD")
}

func managedLocalDoltHost(host string) bool {
	return contract.DoltHostIsLocal(host)
}

// externalDoltEnvOverrideTarget reports a process-local external endpoint:
// an ambient BEADS_DOLT_SERVER_SOCKET, else a non-local GC_DOLT_HOST. The
// socket is read through the native-open env guard, because a concurrent
// scope's native open projects its own socket into the process env for the
// length of the open; the GC_DOLT_* keys are never projected there.
func externalDoltEnvOverrideTarget() (contract.DoltConnectionTarget, bool) {
	if socket := strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_DOLT_SERVER_SOCKET")); socket != "" {
		return contract.DoltConnectionTarget{Socket: socket, External: true}, true
	}
	hostOverride := strings.TrimSpace(os.Getenv("GC_DOLT_HOST"))
	if hostOverride == "" || managedLocalDoltHost(hostOverride) {
		return contract.DoltConnectionTarget{}, false
	}
	// Tests and runbooks use the reserved .invalid TLD as a stale ambient
	// endpoint sentinel. Never promote that sentinel into a child bd process.
	if strings.HasSuffix(strings.Trim(hostOverride, "[]"), ".invalid") {
		return contract.DoltConnectionTarget{}, false
	}
	return contract.DoltConnectionTarget{
		Host:     hostOverride,
		Port:     strings.TrimSpace(os.Getenv("GC_DOLT_PORT")),
		External: true,
	}, true
}

// currentResolvableManagedDoltPort returns a live managed Dolt port from the
// published runtime state, or from provider state when publication has not
// caught up yet. Provider fallback uses validDoltRuntimeState instead of the
// contract package's lighter published-state validation because callers may
// mirror or publish this value into user-visible runtime files.
func currentResolvableManagedDoltPort(cityPath string) string {
	if port := currentManagedDoltPort(cityPath); port != "" {
		return port
	}
	state, ok := readValidProviderManagedDoltState(cityPath)
	if !ok {
		return ""
	}
	return strconv.Itoa(state.Port)
}

func readValidProviderManagedDoltState(cityPath string) (doltRuntimeState, bool) {
	state, err := readDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath))
	if err != nil {
		return doltRuntimeState{}, false
	}
	if !validDoltRuntimeState(state, cityPath) {
		return doltRuntimeState{}, false
	}
	return state, true
}

func currentPublishedOrRecoveredManagedDoltPort(cityPath string, allowRecovery bool) (string, error) {
	if port := currentManagedDoltPort(cityPath); port != "" {
		return port, nil
	}
	if !allowRecovery {
		return "", nil
	}
	state, ok := readValidProviderManagedDoltState(cityPath)
	if !ok {
		return "", nil
	}
	published, err := publishManagedDoltRuntimeStateIfOwnedResultFromState(cityPath, state)
	if err != nil {
		return "", fmt.Errorf("publish managed dolt runtime state from provider state: %w", err)
	}
	port := currentManagedDoltPort(cityPath)
	if port == "" {
		if !published {
			return "", fmt.Errorf("publish managed dolt runtime state from provider state: managed dolt lifecycle is not owned and published state is absent")
		}
		return "", fmt.Errorf("publish managed dolt runtime state from provider state: published state is not valid")
	}
	return port, nil
}

func resolvedRuntimeCityDoltTarget(cityPath string, allowRecovery bool) (contract.DoltConnectionTarget, bool, error) {
	return resolvedRuntimeCityDoltTargetContext(context.Background(), cityPath, allowRecovery)
}

func resolvedRuntimeCityDoltTargetContext(ctx context.Context, cityPath string, allowRecovery bool) (contract.DoltConnectionTarget, bool, error) {
	if err := ctx.Err(); err != nil {
		return contract.DoltConnectionTarget{}, false, err
	}
	var managedRuntimeErr error
	var recoveryErr error
	recoveryChecked := false
	recoveryPort := ""
	recoveredManagedDoltPort := func() string {
		if recoveryChecked {
			return recoveryPort
		}
		recoveryChecked = true
		port, err := currentPublishedOrRecoveredManagedDoltPort(cityPath, allowRecovery)
		if err != nil {
			recoveryErr = err
			return ""
		}
		recoveryPort = port
		return port
	}
	resetRecoveryCache := func() {
		recoveryChecked = false
		recoveryPort = ""
	}
	if target, ok, err := canonicalScopeDoltTarget(cityPath, cityPath); err != nil {
		if !allowRecovery || !contract.IsManagedRuntimeUnavailable(err) {
			return contract.DoltConnectionTarget{}, false, err
		}
		if port := recoveredManagedDoltPort(); port != "" {
			return contract.DoltConnectionTarget{Host: defaultManagedDoltHost, Port: port}, true, nil
		}
		managedRuntimeErr = err
	} else if ok {
		return target, true, nil
	}
	if host, port, ok, invalid := resolveConfiguredCityDoltTarget(cityPath); invalid {
		return contract.DoltConnectionTarget{}, false, fmt.Errorf("invalid canonical city endpoint state")
	} else if ok {
		return contract.DoltConnectionTarget{Host: host, Port: port, External: true}, true, nil
	}

	if target, ok := externalDoltEnvOverrideTarget(); ok {
		return target, true, nil
	}

	if port := recoveredManagedDoltPort(); port != "" {
		return contract.DoltConnectionTarget{Host: defaultManagedDoltHost, Port: port}, true, nil
	}
	// The provider health op creates .beads/dolt and .gc/runtime/packs/dolt and
	// allocates a port, so it too waits for a city that owns a store.
	if allowRecovery && !cityDoltReadinessBelongsToBd(cityPath) && cityOwnsInitializedBdStore(cityPath) {
		if err := healthBeadsProviderContext(ctx, cityPath, false); err == nil {
			resetRecoveryCache()
			if port := recoveredManagedDoltPort(); port != "" {
				return contract.DoltConnectionTarget{Host: defaultManagedDoltHost, Port: port}, true, nil
			}
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			return contract.DoltConnectionTarget{}, false, ctxErr
		}
	}
	// Last-resort: when all other recovery paths have been exhausted but the
	// managed Dolt lifecycle is owned, attempt to read the port directly from
	// provider state using the symlink-aware validation path. This handles the
	// case where currentPublishedOrRecoveredManagedDoltPort encounters a publish
	// failure (e.g., write permission error, post-publish re-validation failure)
	// while the server is still accessible.
	if allowRecovery {
		if owned, _ := managedDoltLifecycleOwned(cityPath); owned {
			if port := currentResolvableManagedDoltPort(cityPath); port != "" {
				return contract.DoltConnectionTarget{Host: defaultManagedDoltHost, Port: port}, true, nil
			}
		}
	}
	if recoveryErr != nil {
		return contract.DoltConnectionTarget{}, false, recoveryErr
	}
	if managedRuntimeErr != nil {
		return contract.DoltConnectionTarget{}, false, managedRuntimeErr
	}
	return contract.DoltConnectionTarget{}, false, nil
}

func managedLocalDoltEnv(env map[string]string) bool {
	return managedLocalDoltHost(env["GC_DOLT_HOST"])
}

// managedBDRecoveryAllowed is the one place that answers "may gc recover this
// scope's store?" — both the retry and the recovery classifier ask it.
//
// A scope served by a storage binding is answered first and unconditionally.
// The projection for such a scope withholds the whole backend namespace, so
// GC_DOLT_HOST arrives empty and every question below it reads a withheld
// projection as managed-local Dolt: canonicalScopeDoltTarget reports no managed
// runtime, and managedLocalDoltEnv agrees with an empty host. Recovering on
// that answer would start a managed Dolt server for a store gc does not serve.
// A binding that cannot be read is answered the same way, because a scope whose
// ownership is unknown is not a scope to start servers for.
func managedBDRecoveryAllowed(cityPath, scopeRoot string, env map[string]string) bool {
	if scopeRoot == "" {
		scopeRoot = cityPath
	}
	if bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot); err != nil || bound {
		return false
	}
	if target, ok, err := canonicalScopeDoltTarget(cityPath, scopeRoot); err != nil {
		return contract.IsManagedRuntimeUnavailable(err) && managedLocalDoltEnv(env)
	} else if ok {
		return !target.External && managedLocalDoltHost(target.Host)
	}
	return managedLocalDoltEnv(env)
}

func bdTransportErrorMatches(cityPath, scopeRoot string, env map[string]string, err error, markers []string) bool {
	if err == nil || !providerUsesBdStoreContract(rawBeadsProviderForScope(scopeRoot, cityPath)) || !managedBDRecoveryAllowed(cityPath, scopeRoot, env) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range markers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// bdSilentFallbackMarkerImport and bdSilentFallbackMarkerEmptyDB are the
// substring pair bd emits when it loses the managed Dolt server and silently
// falls back to opening the on-disk store with a JSONL auto-import. They are
// load-bearing in four places — the two transport-error classifiers below,
// gc hook's store-unavailable classification (through
// bdTransportRetryableMarkers), and bdOutputIndicatesSilentFallback — so they
// live here as the single source of truth. If bd's banner wording ever changes,
// this is the only edit site. (The root cause is fixed upstream in beads
// post-#3691; these markers remain the symptom detector for deployments still
// on stable bd.)
const (
	bdSilentFallbackMarkerImport  = "auto-importing"
	bdSilentFallbackMarkerEmptyDB = "into empty database"

	bdCommandRetryBaseDelay = 500 * time.Millisecond
)

var bdCommandRetrySleep = time.Sleep

// bdTransportRetryableMarkers is the bd stderr/error string table gc uses
// to classify transport-class failures. The managed retry below and gc
// hook's store-unavailable signal both read it, so it is hoisted out of
// bdTransportRetryableError rather than inlined: a marker added for one
// consumer must classify for the other. gc hook classifies more than this
// table lists (classifyWorkQueryStoreUnavailable): the dispatch availability
// tier, which includes bd's circuit-breaker fail-fast, and bd's own
// connection-error messages (bdConnectionErrorMarkers). Those are deliberately
// not listed here, because the managed retry would fire on them too: it re-runs
// any bd command, writes included, and a retry against a server whose breaker
// is open lands inside the cooldown and fails fast again.
//
// The two consumers apply the table under different gates on purpose. The
// managed retry runs only for a bd-contract store gc may recover
// (bdTransportErrorMatches), while gc hook applies it to every failed work
// query whatever the provider: a work query is an arbitrary shell command, and
// a transport marker in its error leaves the answer unknown whichever store
// printed it.
//
// It is an explicit compatibility surface with the bd CLI, and remains the
// classification mechanism until bd ships a typed machine-readable error
// envelope (a reserved exit-code contract distinguishing transport from
// application failures; bd currently exits 1 for both, so exit codes carry
// no transport signal today).
var bdTransportRetryableMarkers = []string{
	"server unreachable",
	"dial tcp",
	"connection refused",
	"broken pipe",
	"unexpected eof",
	"bad connection",
	"use of closed network connection",
	// bd silently falls back to opening the on-disk store when it cannot
	// reach the managed Dolt server. On an empty .beads/dolt/ that fallback
	// triggers a JSONL auto-import, which presents as a 2m command timeout
	// rather than a network error. Treat the auto-import marker as a
	// transport failure so the managed-retry path republishes the correct
	// port and retries against the live server. See gastownhall/gascity#1930.
	bdSilentFallbackMarkerImport,
	bdSilentFallbackMarkerEmptyDB,
}

func bdTransportRetryableError(cityPath, scopeRoot string, env map[string]string, err error) bool {
	return bdTransportErrorMatches(cityPath, scopeRoot, env, err, bdTransportRetryableMarkers)
}

// bdTransportRecoverableError is the deliberately narrower trigger for managed
// Dolt recovery: only markers that name an unreachable endpoint, or bd's silent
// fallback after losing the server. The connection-teardown markers in
// bdTransportRetryableMarkers ("broken pipe", "unexpected eof", "bad
// connection", "use of closed network connection") are transient disconnects
// that are retried but must not restart the managed server (#1878), so a marker
// added to the shared table does not join this list by default.
func bdTransportRecoverableError(cityPath, scopeRoot string, env map[string]string, err error) bool {
	return bdTransportErrorMatches(cityPath, scopeRoot, env, err, []string{
		"server unreachable",
		"dial tcp",
		"connection refused",
		// When bd auto-imports into an empty on-disk store it has lost the
		// managed Dolt server; republishing the port via the recovery path
		// is what unsticks the next attempt. See gastownhall/gascity#1930.
		bdSilentFallbackMarkerImport,
		bdSilentFallbackMarkerEmptyDB,
	})
}

// bdOutputIndicatesSilentFallback reports whether the given bd output
// (typically captured stderr) contains the marker pair that bd emits
// when it loses the managed Dolt server and silently falls back to
// opening the on-disk store with a JSONL auto-import. Operators of
// `gc bd ...` rely on this to convert the silent fallback into a loud,
// non-zero-exit error — in managed mode (BD_EXPORT_AUTO=false) the
// fallback drops writes. See gastownhall/gascity#2080 (bd update path)
// and gastownhall/gascity#2079 (bd close path) — both subcommands flow
// through the shared doBd handoff, so a single detection site covers
// the bd-write-persistence quad.
func bdOutputIndicatesSilentFallback(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, bdSilentFallbackMarkerImport) &&
		strings.Contains(lower, bdSilentFallbackMarkerEmptyDB)
}

// bdDoltStartSuggestionMarkerAutoStart and bdDoltStartSuggestionMarkerCommand
// are the substring pair bd emits when the managed Dolt server is
// unreachable and dolt.auto-start is disabled: bd suggests running
// `bd dolt start` to recover. In a gc-managed city (gc always sets
// dolt.auto-start: false) that suggestion is actively harmful — it starts a
// second, unmanaged Dolt server that fights gc's own server for the same
// data directory (gastownhall/gascity#1374). Load-bearing only in
// bdOutputSuggestsConflictingDoltStart; if bd's banner wording ever
// changes, this is the only edit site.
const (
	bdDoltStartSuggestionMarkerAutoStart = "auto-start is disabled"
	bdDoltStartSuggestionMarkerCommand   = "bd dolt start"
)

// bdOutputSuggestsConflictingDoltStart reports whether the given bd output
// (typically captured stderr) contains the marker pair bd emits when it
// tells the operator to run `bd dolt start` because managed auto-start is
// disabled. Requiring both markers (rather than the command substring
// alone) avoids a false positive on unrelated mentions of "bd dolt start",
// e.g. in bd's own --help text.
func bdOutputSuggestsConflictingDoltStart(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, bdDoltStartSuggestionMarkerAutoStart) &&
		strings.Contains(lower, bdDoltStartSuggestionMarkerCommand)
}

// bdScopeDoltIsGcManaged reports whether the corrective `gc start` /
// `gc dolt restart` hint applies to this scope. gc owns the Dolt
// lifecycle only for a managed, local endpoint: an externally-bound
// store, or an explicit/city-canonical endpoint (which resolves
// External even on 127.0.0.1), is not gc's to restart, and pointing the
// operator at gc lifecycle commands there sends them at the wrong
// remedy. Mirrors the ownership predicate managedBDRecoveryAllowed
// applies. Fails closed — no hint — when ownership cannot be resolved.
func bdScopeDoltIsGcManaged(cityPath, scopeRoot string) bool {
	if scopeRoot == "" {
		scopeRoot = cityPath
	}
	if bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot); err != nil || bound {
		return false
	}
	target, ok, err := canonicalScopeDoltTarget(cityPath, scopeRoot)
	if err != nil || !ok {
		return false
	}
	return !target.External && managedLocalDoltHost(target.Host)
}

func bdCommandRunnerWithManagedRetry(cityPath string, envFn func(dir string) map[string]string) beads.CommandRunner {
	return bdCommandRunnerWithManagedRetryErr(cityPath, func(dir string) (map[string]string, error) {
		return envFn(dir), nil
	})
}

func bdCommandRunnerWithManagedRetryErr(cityPath string, envFn func(dir string) (map[string]string, error)) beads.CommandRunner {
	return func(dir, name string, args ...string) ([]byte, error) {
		env, envErr := envFn(dir)
		if envErr != nil {
			return nil, envErr
		}
		if env == nil {
			env = map[string]string{}
		}
		// Legacy managed path: best effort. See pinBdGCEnvironmentBestEffort.
		pinBdGCEnvironmentBestEffort(env)
		ensureProjectedDoltEnvExplicit(env)
		runner, runnerErr := beadsCommandRunnerForHostedCity(cityPath, env)
		if runnerErr != nil {
			return nil, runnerErr
		}
		out, err := runner(dir, name, args...)
		if name != "bd" {
			return out, err
		}
		if !bdTransportRetryableError(cityPath, dir, env, err) {
			return out, err
		}
		if bdTransportRecoverableError(cityPath, dir, env, err) {
			if !cityOwnsInitializedBdStore(cityPath) {
				return out, err
			}
			// A deferred restart left the server running, so the retry below
			// can still reach it. Any other recovery failure ends here.
			if recErr := recoverManagedBDCommand(cityPath); recErr != nil {
				var deferred *providerRecoverDeferredError
				if !errors.As(recErr, &deferred) {
					return out, err
				}
			}
		}
		bdCommandRetrySleep(bdCommandRetryBaseDelay)
		retryEnv, retryEnvErr := envFn(dir)
		if retryEnvErr != nil {
			return nil, retryEnvErr
		}
		if retryEnv == nil {
			retryEnv = map[string]string{}
		}
		pinBdGCEnvironmentBestEffort(retryEnv)
		ensureProjectedDoltEnvExplicit(retryEnv)
		retryRunner, runnerErr := beadsCommandRunnerForHostedCity(cityPath, retryEnv)
		if runnerErr != nil {
			return nil, runnerErr
		}
		return retryRunner(dir, name, args...)
	}
}

func applyResolvedCityDoltEnv(env map[string]string, cityPath string, allowRecovery bool) error {
	return applyResolvedCityDoltEnvContext(context.Background(), env, cityPath, allowRecovery)
}

func applyResolvedCityDoltEnvContext(ctx context.Context, env map[string]string, cityPath string, allowRecovery bool) error {
	target, ok, err := resolvedRuntimeCityDoltTargetContext(ctx, cityPath, allowRecovery)
	if err != nil {
		return err
	}
	fallbackUser := ""
	if ok {
		applyCanonicalDoltTargetEnv(env, target)
		fallbackUser = strings.TrimSpace(target.User)
	}
	applyResolvedDoltAuthEnv(env, cityPath, fallbackUser)
	mirrorBeadsDoltScopeEnv(env, target)
	return nil
}

func rigConfigForScopeRoot(cityPath, rigPath string, rigs []config.Rig) *config.Rig {
	rigPath = filepath.Clean(rigPath)
	for i := range rigs {
		rp := rigs[i].Path
		if !filepath.IsAbs(rp) {
			rp = filepath.Join(cityPath, rp)
		}
		if samePath(rp, rigPath) {
			return &rigs[i]
		}
	}
	return nil
}

func rigAllowsManagedCityRuntimeRecovery(cityPath, rigPath string) bool {
	rigResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, rigPath, "")
	if err != nil || rigResolved.Kind != contract.ScopeConfigAuthoritative || rigResolved.State.EndpointOrigin != contract.EndpointOriginInheritedCity {
		return false
	}
	cityResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil {
		return false
	}
	return cityResolved.Kind == contract.ScopeConfigAuthoritative && cityResolved.State.EndpointOrigin == contract.EndpointOriginManagedCity
}

func rigAllowsResolvedCityTargetFallback(cityPath, rigPath string) bool {
	rigResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, rigPath, "")
	if err != nil || rigResolved.Kind != contract.ScopeConfigAuthoritative || rigResolved.State.EndpointOrigin != contract.EndpointOriginInheritedCity {
		return false
	}
	cityResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil {
		return false
	}
	return cityResolved.Kind != contract.ScopeConfigAuthoritative
}

func applyResolvedRigDoltEnv(env map[string]string, cityPath, rigPath string, explicitRig *config.Rig, allowRecovery bool) error {
	return applyResolvedRigDoltEnvContext(context.Background(), env, cityPath, rigPath, explicitRig, allowRecovery)
}

func applyResolvedRigDoltEnvContext(ctx context.Context, env map[string]string, cityPath, rigPath string, explicitRig *config.Rig, allowRecovery bool) error {
	if usedCanonical, err := applyCanonicalScopeBackendEnv(env, cityPath, rigPath); err != nil {
		var invalid *contract.InvalidCanonicalConfigError
		if errors.As(err, &invalid) {
			fallback, fallbackErr := contract.AllowsInvalidInheritedCityFallback(fsys.OSFS{}, cityPath, rigPath)
			if fallbackErr == nil && fallback {
				return applyResolvedCityDoltEnvContext(ctx, env, cityPath, allowRecovery)
			}
		}
		if rigAllowsResolvedCityTargetFallback(cityPath, rigPath) {
			return applyResolvedCityDoltEnvContext(ctx, env, cityPath, allowRecovery)
		}
		if allowRecovery && contract.IsManagedRuntimeUnavailable(err) && rigAllowsManagedCityRuntimeRecovery(cityPath, rigPath) {
			return applyResolvedCityDoltEnvContext(ctx, env, cityPath, true)
		}
		return err
	} else if usedCanonical {
		return nil
	}
	if explicitRig != nil && (explicitRig.DoltHost != "" || explicitRig.DoltPort != "") {
		target := applyLegacyRigExternalTarget(env, *explicitRig)
		clearProjectedDoltPasswordEnv(env)
		applyResolvedDoltAuthEnv(env, rigPath, "")
		mirrorBeadsDoltScopeEnv(env, target)
		return nil
	}
	// A rig bd owns, recorded in direct server mode with a Dolt backend
	// (scopeRecordsBdOwnedDirectServer), dials the binding bd recorded for it,
	// not the city's: bd's own config.yaml names no gc endpoint, so the rig
	// reads as legacy-minimal, and inheriting the city target would point bd
	// at a server that holds none of the rig's databases. Such a rig whose
	// recorded binding cannot be resolved is an error rather than a silent
	// fall-through to the city target.
	if bdOwned, err := scopeRecordsBdOwnedDirectServer(cityPath, rigPath); err != nil {
		return err
	} else if bdOwned {
		return applyScopeRecordedDoltTargetEnv(env, cityPath, rigPath)
	}
	// Rigs without local endpoint authority inherit the resolved city target.
	// A minimal local .beads/config.yaml must not suppress valid city compat fallback.
	return applyResolvedCityDoltEnvContext(ctx, env, cityPath, allowRecovery)
}

// scopeRecordsBdOwnedDirectServer reports whether scopeRoot is bd's
// (scopeIsBdOwnedDirectExternal) AND its metadata.json records a Dolt-backed
// store in direct server mode. The second half scopes the projection: a
// proxied scope's metadata may carry a host and port (bd's sidecar upstream),
// and a doltlite scope is never given Dolt env.
func scopeRecordsBdOwnedDirectServer(cityPath, scopeRoot string) (bool, error) {
	// Classify first: it reads only a persisted server binding, so a scope on
	// a storage binding gc does not model (a hosted "postgres" backend) is
	// answered false before the strict metadata load below would reject it.
	if bdOwned, err := scopeIsBdOwnedDirectExternal(cityPath, scopeRoot); err != nil || !bdOwned {
		return false, err
	}
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err != nil || !ok {
		return false, err
	}
	if !strings.EqualFold(strings.TrimSpace(meta.DoltMode), "server") {
		return false, nil
	}
	backend := strings.TrimSpace(meta.Backend)
	return backend == "" || backend == "dolt", nil
}

// applyScopeRecordedDoltTargetEnv projects the Dolt target recorded for
// scopeRoot (contract.ResolveDoltConnectionTarget, which reads its canonical
// config or bd's metadata.json binding) with its auth. The canonical
// projection's Dolt arm and a bd-owned direct-server rig share it.
func applyScopeRecordedDoltTargetEnv(env map[string]string, cityPath, scopeRoot string) error {
	clearProjectedBeadsBackendEnv(env)
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot)
	if err != nil {
		return err
	}
	applyCanonicalDoltTargetEnv(env, target)
	applyCanonicalDoltAuthEnv(env, cityPath, scopeRoot, target)
	mirrorBeadsDoltScopeEnv(env, target)
	return nil
}

// applyLegacyRigExternalTarget projects a legacy config.Rig{DoltHost,DoltPort}
// external endpoint onto env and returns the resolved external
// DoltConnectionTarget. A rig that sets an explicit Dolt host/port is an
// external endpoint by construction — the same way applyCanonicalConfigStateDoltEnv
// treats an explicit canonical endpoint as External — so callers mirror the
// returned target through mirrorBeadsDoltScopeEnv. That helper carries the
// hosted-gateway BEADS_DOLT_SERVER_TLS requirement into the native-open env only
// for a non-local endpoint (targetCarriesHostedGatewayTLS): a legacy rig that
// points at a hosted gateway connects with TLS, while an explicit or port-only
// 127.0.0.1 rig stays plaintext instead of inheriting a controller's ambient
// TLS=1. Using the non-scoped mirrorBeadsDoltEnv here would clear TLS for the
// gateway case too and force a TLS-required gateway rig configured through this
// compatibility path to attempt plaintext.
func applyLegacyRigExternalTarget(env map[string]string, rig config.Rig) contract.DoltConnectionTarget {
	host, port := configuredExternalDoltTargetForRig(rig)
	if host != "" {
		env["GC_DOLT_HOST"] = host
	}
	if port != "" {
		env["GC_DOLT_PORT"] = port
	}
	return contract.DoltConnectionTarget{Host: host, Port: port, External: true}
}

func rigRuntimeEnvIndependentOfCityProjection(cityPath, rigPath string, explicitRig *config.Rig) bool {
	if explicitRig != nil && (explicitRig.DoltHost != "" || explicitRig.DoltPort != "") {
		return true
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, rigPath, "")
	if err != nil {
		return false
	}
	return resolved.Kind == contract.ScopeConfigAuthoritative && resolved.State.EndpointOrigin != contract.EndpointOriginInheritedCity
}

func bdRuntimeEnvForRigWithError(cityPath string, cfg *config.City, rigPath string) (map[string]string, error) {
	return bdRuntimeEnvForRigWithErrorRecovery(cityPath, cfg, rigPath, true)
}

// bdRuntimeEnvForRigWithErrorNoRecovery is bdRuntimeEnvForRigWithError
// without the managed-dolt recovery side effects; see
// bdRuntimeEnvWithErrorNoRecovery for why (gascity ga-cdmx6x).
func bdRuntimeEnvForRigWithErrorNoRecovery(cityPath string, cfg *config.City, rigPath string) (map[string]string, error) {
	return bdRuntimeEnvForRigWithErrorRecovery(cityPath, cfg, rigPath, false)
}

func bdRuntimeEnvForRigWithErrorRecovery(cityPath string, cfg *config.City, rigPath string, allowRecovery bool) (map[string]string, error) {
	return bdRuntimeEnvForRigWithErrorRecoveryContext(context.Background(), cityPath, cfg, rigPath, allowRecovery)
}

func bdRuntimeEnvForRigWithErrorRecoveryContext(ctx context.Context, cityPath string, cfg *config.City, rigPath string, allowRecovery bool) (map[string]string, error) {
	env, _, err := bdRuntimeEnvForRigReportingContext(ctx, cityPath, cfg, rigPath, allowRecovery)
	return env, err
}

// rigManagedRuntimeUnavailable reports whether rigPath's store resolves to a
// managed Dolt runtime that is not running: the case bdRuntimeEnvForRigWithError
// answers with an env naming no Dolt server and a nil error, so every read
// through that env fails. It asks without recovery, so it starts nothing. An
// env that cannot be built at all is not that case and reports false.
func rigManagedRuntimeUnavailable(cityPath string, cfg *config.City, rigPath string) bool {
	_, unavailable, _ := bdRuntimeEnvForRigReportingContext(context.Background(), cityPath, cfg, rigPath, false)
	return unavailable
}

// bdRuntimeEnvForRigReportingContext is bdRuntimeEnvForRigWithErrorRecoveryContext,
// also reporting whether the rig's managed Dolt runtime was unavailable: the
// recoverable resolution failure (isRecoverableManagedDoltEnvError) that the env
// answers with its Dolt coordinates cleared rather than with an error.
func bdRuntimeEnvForRigReportingContext(ctx context.Context, cityPath string, cfg *config.City, rigPath string, allowRecovery bool) (map[string]string, bool, error) {
	cached, stamp, ok := cachedProxiedScopeRuntimeEnv(cityPath, rigPath)
	if ok {
		return cached, false, nil
	}
	env, cityErr := bdRuntimeEnvWithErrorRecoveryContext(ctx, cityPath, allowRecovery)
	// The city projection carries the shared-server opt-out when gc owns the
	// CITY. It belongs to the rig only if gc owns the rig too (re-added below); a
	// rig gc does not own keeps bd's own resolution.
	clearProxiedSharedServerOptOut(env)
	rigPath = normalizePathForCompare(rigPath)
	// Pin the rig store explicitly. The gc-beads-bd provider derives its Dolt
	// data root from GC_CITY_PATH unless BEADS_DIR is set, so cwd-based
	// discovery is not sufficient for rig-scoped operations.
	env["BEADS_DIR"] = filepath.Join(rigPath, ".beads")
	env["GC_RIG_ROOT"] = rigPath
	var explicitRig *config.Rig
	if cfg != nil {
		explicitRig = rigConfigForScopeRoot(cityPath, rigPath, cfg.Rigs)
		if explicitRig != nil {
			env["GC_RIG"] = explicitRig.Name
		}
	}
	rigDoltlite := scopeBackendIsDoltlite(cityPath, rigPath)
	cityDoltlite := scopeBackendIsDoltlite(cityPath, cityPath)
	if rigDoltlite || (cityDoltlite && !scopeOverridesCityBackend(cityPath, rigPath)) {
		clearProjectedDoltEnv(env)
		env["GC_BEADS_BACKEND"] = "doltlite"
		env["BEADS_BACKEND"] = "doltlite"
		mirrorBeadsDoltEnv(env)
		return env, false, nil
	}
	// Each proxied workspace has its own proxy root, so a rig answers from its
	// own binding rather than inheriting the city's endpoint.
	if scopeUsesProxiedDoltMode(cityPath, rigPath) {
		if err := applyProxiedScopeRuntimeEnvFn(env, rigPath); err != nil {
			return env, false, err
		}
		if err := applyGCOwnedScopeSharedServerOptOut(env, cityPath, rigPath); err != nil {
			return env, false, err
		}
		if cityErr != nil {
			return env, false, cityErr
		}
		return rememberProxiedScopeRuntimeEnv(cityPath, rigPath, stamp, env), false, nil
	}
	// A managed server-mode rig is gc's own store as a proxied one is, so it
	// takes the same opt-out — ahead of the Dolt projection, which hands env
	// back alongside its error.
	if err := applyGCOwnedScopeSharedServerOptOut(env, cityPath, rigPath); err != nil {
		return env, false, err
	}
	if err := applyResolvedRigDoltEnvContext(ctx, env, cityPath, rigPath, explicitRig, allowRecovery); err != nil {
		clearProjectedDoltEnv(env)
		mirrorBeadsDoltEnv(env)
		if isRecoverableManagedDoltEnvError(err) {
			return env, true, nil
		}
		return env, false, err
	}
	if cityErr != nil {
		return env, false, cityErr
	}
	return env, false, nil
}

func nativeDoltOpenEnvForScope(cityPath string, cfg *config.City, scopeRoot string) (map[string]string, error) {
	return nativeDoltOpenEnvForScopeContext(context.Background(), cityPath, cfg, scopeRoot)
}

// nativeDoltOpenEnvForScopeContext builds the env a direct native open of
// scopeRoot projects for the linked beads library. Besides the scope's
// runtime env it carries the city's beads.allow_schema_behind_migrate decision
// as beads.BDAllowRemoteMigrateEnvKey: the opt-in belongs to the city whichever
// scope opens, including a rig outside the city's directory tree, and the open
// env is the only way the decision reaches the library. The native-store
// preflight reads the same decision (cityAllowSchemaBehindMigrate).
func nativeDoltOpenEnvForScopeContext(ctx context.Context, cityPath string, cfg *config.City, scopeRoot string) (map[string]string, error) {
	scopeRoot = resolveStoreScopeRoot(cityPath, scopeRoot)
	var env map[string]string
	var err error
	if samePath(scopeRoot, cityPath) {
		env, err = bdRuntimeEnvWithErrorRecoveryContext(ctx, cityPath, true)
	} else {
		if cfg == nil {
			loaded, loadErr := loadCityConfig(cityPath, io.Discard)
			if loadErr != nil {
				return nil, loadErr
			}
			cfg = loaded
		}
		env, err = bdRuntimeEnvForRigWithErrorRecoveryContext(ctx, cityPath, cfg, scopeRoot, true)
	}
	if err != nil {
		return env, err
	}
	// The env builders above return a caller-owned map (the proxied-scope
	// cache stores and hands out clones), so setting or deleting the key
	// here never touches a shared cache entry.
	if cityAllowSchemaBehindMigrate(cityPath, cfg) {
		env[beads.BDAllowRemoteMigrateEnvKey] = "1"
	} else {
		delete(env, beads.BDAllowRemoteMigrateEnvKey)
	}
	// bd's general migrate consent is never gc's to give, opt-in or not
	// (PHASE3 P3-03, OD-P3-1); the open window unsets it as well.
	delete(env, beads.BDAllowMigrateEnvKey)
	return env, nil
}

// nativeDoltOneShotOpenEnvForScope is nativeDoltOpenEnvForScope for a
// one-shot CLI store open: the same projected env with the single-connection
// project-pool cap applied. Long-lived opens (the controller's city and rig
// stores) call the uncapped form, which keeps the upstream daemon-sized pool.
func nativeDoltOneShotOpenEnvForScope(cityPath string, cfg *config.City, scopeRoot string) (map[string]string, error) {
	env, err := nativeDoltOpenEnvForScope(cityPath, cfg, scopeRoot)
	return nativeDoltCliPoolCap(env), err
}

// nativeDoltOneShotOpenEnvForScopeContext is
// nativeDoltOneShotOpenEnvForScope under a caller-supplied context, for the
// native read-path reopen hook.
func nativeDoltOneShotOpenEnvForScopeContext(ctx context.Context, cityPath string, cfg *config.City, scopeRoot string) (map[string]string, error) {
	env, err := nativeDoltOpenEnvForScopeContext(ctx, cityPath, cfg, scopeRoot)
	return nativeDoltCliPoolCap(env), err
}

// nativeDoltCliPoolCap pins the native-Dolt project pool ceiling for
// in-process store opens to a single connection. gc opens the store fresh on
// every one-shot CLI invocation (gc ready, gc convoy status, gc hook
// --claim, orders' scale_check probes): each open pays a fail-fast probe
// dial, a no-database initDB check, and one project-pool connection in the
// beads library's openServerConnection path. The upstream pool defaults
// (MaxOpenConns=10 / MaxIdleConns=5, "deliberately oriented at long-lived
// daemons") are sized for the wrong program: at the measured ~10 store opens
// per second the city makes, a 10-wide pool ceiling lets churn reach ~40 new
// connections per second against the dolt server although a serial one-shot
// never holds more than one pool connection at a time. Capping MaxOpenConns
// at 1 via the documented BEADS_DOLT_MAX_CONNS knob makes the pool ceiling
// match the one connection a serial CLI actually uses: zero behavior change
// for the serial CLI today, and a hard ceiling if a concurrent-query path is
// ever added to a one-shot command. The fail-fast probe and initDB
// connections are separate sql.DB opens outside this pool; eliminating them
// is a separate, larger change (see #5539, the gc-side connection-churn issue
// that this pin accompanies).
//
// The key is load-bearing only while it stays in
// beads.nativeDoltOpenEnvKeys: the native open projects exactly that
// allowlist into the process environment for the duration of an open, so a
// key absent from it never reaches the library's os.Getenv and this cap
// silently becomes a no-op.
func nativeDoltCliPoolCap(env map[string]string) map[string]string {
	if env == nil {
		return env
	}
	env["BEADS_DOLT_MAX_CONNS"] = "1"
	return env
}

func bdRuntimeEnvWithError(cityPath string) (map[string]string, error) {
	return bdRuntimeEnvWithErrorRecovery(cityPath, true)
}

// bdRuntimeEnvWithErrorNoRecovery is bdRuntimeEnvWithError without the
// managed-dolt recovery/health-check/autostart side effects: it reads
// existing published or configured connection state only, and fails fast
// (env still gets the non-Dolt opt-out vars set) when no managed server is
// currently reachable. Recovering a managed dolt server is legitimate
// work, but doing it from every concurrent, short-budget scoped-store
// construction would multiply exactly the load a read-storm mitigation
// exists to bound (gascity ga-cdmx6x) — those callers use this instead of
// bdRuntimeEnvWithError.
func bdRuntimeEnvWithErrorNoRecovery(cityPath string) (map[string]string, error) {
	return bdRuntimeEnvWithErrorRecovery(cityPath, false)
}

func bdRuntimeEnvWithErrorRecovery(cityPath string, allowRecovery bool) (map[string]string, error) {
	return bdRuntimeEnvWithErrorRecoveryContext(context.Background(), cityPath, allowRecovery)
}

func bdRuntimeEnvWithErrorRecoveryContext(ctx context.Context, cityPath string, allowRecovery bool) (map[string]string, error) {
	cached, stamp, ok := cachedProxiedScopeRuntimeEnv(cityPath, cityPath)
	if ok {
		return cached, nil
	}
	env := cityRuntimeEnvMapForCity(cityPath)
	if err := applyWorkspacePinnedBdBinary(env, cityPath); err != nil {
		return env, err
	}
	env["BEADS_DIR"] = filepath.Join(cityPath, ".beads")
	env["GC_RIG"] = ""
	env["GC_RIG_ROOT"] = ""
	// Suppress bd's built-in Dolt auto-start. The gc controller manages the
	// Dolt server lifecycle via gc-beads-bd; bd's CLI auto-start ignores the
	// dolt.auto-start:false config (beads resolveAutoStart priority bug) and
	// starts rogue servers from the agent's cwd with the wrong data_dir.
	//
	// This governs the DIRECT server path only. It is inert for a proxied
	// scope: bd v1.3.0-rc.2 routes every ordinary command into the proxied UOW
	// provider (beads cmd/bd/main.go:1758) before auto-start policy is read,
	// so a proxied scope's proxy comes back on the next bd read regardless.
	// applyProxiedDoltEnv drops the variable for those scopes rather than
	// projecting a promise bd does not keep.
	env["BEADS_DOLT_AUTO_START"] = "0"
	// Suppress bd's auto-export of issues.jsonl on every write. The canonical
	// config also persists export.auto:false unless the scope explicitly opted
	// into export.auto:true (see internal/beads/contract/files.go), but the env
	// var is projected either way: it is the bulletproof per-invocation guard.
	// It covers fresh scopes whose config has not yet been canonicalized, and
	// it short-circuits the export → next-write-auto-import stall cycle
	// (sa-41j3kp) by keeping gc's own writes from re-creating
	// .beads/issues.jsonl (it gates bd's export only, not its auto-import, so
	// it cannot stop bd from importing a file that is already on disk).
	// Without this, bd's "auto-importing N bytes ... into empty database" path
	// can stall bd create / gc mail send for the full 2m subprocess timeout on
	// large datasets. An opted-in scope therefore keeps its issues.jsonl but
	// has to refresh it out of band —
	// see docs/runbooks/managed-city-endpoints.md.
	env["BD_EXPORT_AUTO"] = "false"
	// Disable bd's fork/contributor auto-routing. Without this, a store with
	// routing.mode=auto + routing.contributor (gcy's ~/.beads-planning) sends
	// bd create/list/update to that out-of-band store while gc's in-process
	// dispatch (sling) and bd show read the scope store — a three-way split
	// brain. See bdContributorRoutingOptOutEnvKeys.
	applyBdContributorRoutingOptOut(env)
	applyBdCLIRemoteSyncOptOut(env)
	// Suppress bd's PersistentPostRun auto-backup (the "backup_export" Dolt
	// remote). Like BD_EXPORT_AUTO above, the env var is the bulletproof
	// per-invocation guard: it covers fresh rig scopes whose config has not
	// been canonicalized and overrides any drifted backup.enabled:true. A
	// stuck-looping backup_export sync wedged the whole town on 2026-06-08
	// (ga-0eq); managed backups run through mol-dog-backup, not this path.
	applyBdAutoBackupOptOut(env)
	if !cityUsesBdStoreContract(cityPath) {
		return env, nil
	}
	if err := applyHostedBeadsCredentialEnv(env, cityPath); err != nil {
		return env, err
	}
	if scopeBackendIsDoltlite(cityPath, cityPath) {
		clearProjectedDoltEnv(env)
		env["GC_BEADS_BACKEND"] = "doltlite"
		env["BEADS_BACKEND"] = "doltlite"
		mirrorBeadsDoltEnv(env)
		return env, nil
	}
	// bd owns a proxied scope's listener and its readiness. Answer from the
	// persisted binding and stop: the managed-Dolt ladder below can only fail
	// to find a port that does not exist, and its last rung is a city-wide
	// health fan-out that would run one `bd ping` per provider-owned scope for
	// every bd command gc makes. See bd_env_proxied.go.
	if scopeUsesProxiedDoltMode(cityPath, cityPath) {
		if err := applyProxiedScopeRuntimeEnvFn(env, cityPath); err != nil {
			return env, err
		}
		if err := applyGCOwnedScopeSharedServerOptOut(env, cityPath, cityPath); err != nil {
			return env, err
		}
		return rememberProxiedScopeRuntimeEnv(cityPath, cityPath, stamp, env), nil
	}
	// A managed server-mode city is gc's own store as a proxied one is, so it
	// takes the same opt-out — ahead of the Dolt projection, which hands env
	// back alongside its error.
	if err := applyGCOwnedScopeSharedServerOptOut(env, cityPath, cityPath); err != nil {
		return env, err
	}
	if bound, err := applyCityStorageBindingEnv(env, cityPath); err != nil {
		clearProjectedDoltEnv(env)
		mirrorBeadsDoltEnv(env)
		return env, err
	} else if bound {
		return env, nil
	}
	if err := applyResolvedCityDoltEnvContext(ctx, env, cityPath, allowRecovery); err != nil {
		clearProjectedDoltEnv(env)
		mirrorBeadsDoltEnv(env)
		if isRecoverableManagedDoltEnvError(err) {
			return env, nil
		}
		return env, err
	}
	return env, nil
}

func isRecoverableManagedDoltEnvError(err error) bool {
	if err == nil {
		return false
	}
	return contract.IsManagedRuntimeUnavailable(err)
}

func cityRuntimeEnvMapForCity(cityPath string) map[string]string {
	return citylayout.CityRuntimeEnvMapForRuntimeDir(cityPath, citylayout.TrustedAmbientCityRuntimeDir(cityPath))
}

// cityIdentityAnchorsForCity returns only the three identity anchors
// (GC_CITY, GC_CITY_PATH, GC_CITY_RUNTIME_DIR) for cityPath. The shared
// projection lives in internal/citylayout so CLI and API session resolvers
// keep the identity-only contract in sync.
func cityIdentityAnchorsForCity(cityPath string) map[string]string {
	return citylayout.CityIdentityEnvMap(cityPath)
}

func cityRuntimeProcessEnvWithError(cityPath string) ([]string, error) {
	cityPath = normalizePathForCompare(cityPath)
	overrides := cityRuntimeEnvMapForCity(cityPath)
	if err := applyWorkspacePinnedBdBinary(overrides, cityPath); err != nil {
		return nil, err
	}
	var projectionErr error
	var hostedBeads bool
	if cityUsesBdStoreContract(cityPath) {
		var err error
		hostedBeads, err = citySelectsHostedBeadsCredentialProvider(cityPath)
		if err != nil {
			projectionErr = err
		}
		source := map[string]string{"BEADS_DOLT_AUTO_START": "0"}
		applyBdContributorRoutingOptOut(source)
		applyBdCLIRemoteSyncOptOut(source)
		applyBdAutoBackupOptOut(source)
		if err := applyHostedBeadsCredentialEnv(source, cityPath); err != nil {
			projectionErr = err
		}
		if bound, err := applyCityStorageBindingEnv(source, cityPath); err != nil {
			clearProjectedDoltEnv(source)
			mirrorBeadsDoltEnv(source)
			projectionErr = err
		} else if !bound {
			err := applyResolvedCityDoltEnv(source, cityPath, false)
			if err != nil {
				// Mirror the storage-binding error branch: clearing the projected Dolt
				// keys alone leaves BEADS_DOLT_SERVER_TLS unset in source, so it
				// never reaches overrides and preserveHostedBeadsCredentialEnv
				// re-injects the ambient hosted-gateway TLS=1 onto this
				// local/plaintext fallback. mirrorBeadsDoltEnv stamps the
				// non-external TLS="" clear so the fallback stays plaintext.
				clearProjectedDoltEnv(source)
				mirrorBeadsDoltEnv(source)
			}
		}
		keys := execProjectedBackendCopyKeys()
		// BEADS_DOLT_AUTO_START and BEADS_DOLT_SERVER_TLS are carried explicitly:
		// neither is in execProjectedBackendCopyKeys. TLS is deliberately kept out
		// of projectedDoltEnvKeys because it is a hosted-gateway credential
		// passthrough (preserveHostedBeadsCredentialEnv must be able to keep an
		// ambient value), but the scope mirror sets source[BEADS_DOLT_SERVER_TLS]=""
		// for a non-external/local city. That cleared value has to reach overrides —
		// present including empty — or preserveHostedBeadsCredentialEnv re-injects
		// the ambient hosted-gateway TLS=1 and forces TLS against a plaintext local
		// Dolt server.
		keys = append(keys, "BEADS_DOLT_AUTO_START", "BEADS_DOLT_SERVER_TLS")
		for _, key := range keys {
			if value, ok := source[key]; ok {
				overrides[key] = value
			}
		}
	}
	environ := processEnvSnapshotExcludingNativeDoltOpen()
	if hostedBeads {
		environ = removeEnvKeyPrefix(environ, "BEADS_")
	}
	return mergeRuntimeEnv(environ, overrides), projectionErr
}

// applyWorkspacePinnedBdBinary carries a valid workspace bd pin into
// controller and provider subprocess environments. Workspace.env is otherwise
// session-scoped configuration; BD_BIN is special because managed lifecycle
// scripts must use the same schema-compatible executable before any worker
// session exists.
func applyWorkspacePinnedBdBinary(env map[string]string, cityPath string) error {
	if env == nil {
		return nil
	}
	pinned, err := workspacePinnedBdBinaryOptional(cityPath)
	if err != nil {
		return err
	}
	// Always write the resolved value: an empty pin masks a stale inherited
	// BD_BIN that execCommandRunner would otherwise exec from the base env.
	env["BD_BIN"] = pinned
	return nil
}

func applyBdCLIRemoteSyncOptOut(env map[string]string) {
	if env == nil {
		return
	}
	for _, key := range bdCLIRemoteSyncOptOutEnvKeys {
		env[key] = "false"
	}
}

// applyBdAutoBackupOptOut forces bd's PersistentPostRun auto-backup off for
// gc-managed bd invocations. It overrides any ambient or per-scope config
// value so a fresh or drifted rig store cannot re-enable the destructive
// backup_export sync (ga-0eq). See bdAutoBackupOptOutEnvKeys.
func applyBdAutoBackupOptOut(env map[string]string) {
	if env == nil {
		return
	}
	for _, key := range bdAutoBackupOptOutEnvKeys {
		env[key] = "false"
	}
}

// applyBdContributorRoutingOptOut forces bd's fork/contributor auto-routing
// off for gc-managed bd invocations. It overrides any ambient or per-scope
// routing.mode=auto config so a gcy-style store cannot siphon create/list/
// update to ~/.beads-planning while sling/show read the scope store — the
// three-way split brain documented on bdContributorRoutingOptOutEnvKeys.
func applyBdContributorRoutingOptOut(env map[string]string) {
	if env == nil {
		return
	}
	for _, key := range bdContributorRoutingOptOutEnvKeys {
		env[key] = "off"
	}
}

// mirrorBeadsDoltEnv projects the GC_DOLT_* connection values onto the
// BEADS_DOLT_SERVER_* names beadslib's in-process native store reads, and clears
// the native-open TLS requirement. Clearing TLS is the safe default for every
// non-external scope (doltlite, managed-local dolt, cleared/error
// fallbacks): such a scope must never negotiate TLS, including a requirement
// inherited from a hosted-gateway city env this scope's map was cloned from (rig
// runtime env is built on top of the city env). A scope that resolves to an
// external endpoint uses mirrorBeadsDoltScopeEnv instead, which carries TLS only
// for a non-local hosted-gateway endpoint.
func mirrorBeadsDoltEnv(env map[string]string) {
	mirrorBeadsDoltServerEnv(env, false)
}

// mirrorBeadsDoltScopeEnv is mirrorBeadsDoltEnv keyed on a resolved Dolt target:
// it carries the hosted-gateway BEADS_DOLT_SERVER_TLS requirement into the
// native-open env only for a target that actually speaks hosted-gateway TLS — an
// external endpoint with a non-local host (targetCarriesHostedGatewayTLS).
// Callers that already hold the resolved DoltConnectionTarget use this so ambient
// TLS reaches only genuine hosted gateways and never bleeds into a local/plaintext
// scope, including an explicit or port-only 127.0.0.1 endpoint that resolves
// External by topology but connects in the clear.
func mirrorBeadsDoltScopeEnv(env map[string]string, target contract.DoltConnectionTarget) {
	mirrorBeadsDoltServerEnv(env, targetCarriesHostedGatewayTLS(target))
}

// targetCarriesHostedGatewayTLS reports whether ambient BEADS_DOLT_SERVER_TLS
// should be carried into target's native-open env. TLS is transport policy, not
// endpoint topology: DoltConnectionTarget.External marks every non-managed
// explicit/city-canonical endpoint — including a plaintext 127.0.0.1 or a
// port-only legacy rig that populateExternalTarget/canonicalExternalHost default
// to loopback — so gating the carry on External alone forces TLS onto plaintext
// local endpoints and breaks them under a controller running with ambient
// BEADS_DOLT_SERVER_TLS=1 (PR #4008 review finding). A hosted beads-gateway, the
// only endpoint that terminates client TLS, is remote by construction, so the
// carry is gated on an external endpoint with a non-local host. This is
// deliberately narrower than the identity-deferral gate (which stays keyed on
// External): deferral only Pass-marks and relies on beadslib's open-time identity
// check, so it is safe for a local endpoint the plaintext probe can already
// authenticate, whereas forcing TLS onto that same endpoint is not.
func targetCarriesHostedGatewayTLS(target contract.DoltConnectionTarget) bool {
	return target.External && !contract.DoltHostIsLocal(target.Host)
}

func mirrorBeadsDoltServerEnv(env map[string]string, carryAmbientTLS bool) {
	if env == nil {
		return
	}
	if host := strings.TrimSpace(env["GC_DOLT_HOST"]); host != "" {
		env["BEADS_DOLT_SERVER_HOST"] = host
	} else {
		delete(env, "BEADS_DOLT_SERVER_HOST")
	}
	if port := strings.TrimSpace(env["GC_DOLT_PORT"]); port != "" {
		env["BEADS_DOLT_SERVER_PORT"] = port
	} else {
		// Keep the key present so child bd processes cannot inherit a stale
		// BEADS_DOLT_SERVER_PORT from an ambient parent environment.
		env["BEADS_DOLT_SERVER_PORT"] = ""
	}
	if user := strings.TrimSpace(env["GC_DOLT_USER"]); user != "" {
		env["BEADS_DOLT_SERVER_USER"] = user
	} else {
		delete(env, "BEADS_DOLT_SERVER_USER")
	}
	// Note: beads v1.0.0 reads BEADS_DOLT_PASSWORD (no _SERVER_ infix).
	// The asymmetry with BEADS_DOLT_SERVER_USER is intentional per beads
	// upstream convention.
	if pass := env["GC_DOLT_PASSWORD"]; pass != "" {
		env["BEADS_DOLT_PASSWORD"] = pass
	} else {
		delete(env, "BEADS_DOLT_PASSWORD")
	}
	// Carry the hosted beads-gateway credential command into the projected env.
	// bd authenticates to the gateway by running the helper named in
	// BEADS_DOLT_CREDENTIAL_COMMAND; without it bd falls back to the static/root
	// user and the gateway rejects the connection (MySQL Error 1045). That key
	// contains "CREDENTIAL", so execenv.FilterInherited strips it from every
	// gc-spawned bd subprocess and agent session. preserveHostedBeadsCredentialEnv
	// re-adds it on the slice-merge paths (overlayEnvEntries / mergeRuntimeEnv),
	// but only when it is already present in the pre-filter environ and only on
	// those paths — the agent session env is built from this projected map, which
	// does not carry the ambient value, and a controller that exports the helper
	// under only the non-sensitive GC_DOLT_CRED_CMD (which survives filtering) has
	// nothing for that pass to preserve. Mirror GC_DOLT_CRED_CMD into
	// BEADS_DOLT_CREDENTIAL_COMMAND here (map value wins, else the ambient value
	// of either key) so bd authenticates the same way the in-process native store
	// does.
	//
	// Two intentional asymmetries with the sibling BEADS_DOLT_* branches above,
	// kept deliberately (do not "normalize" them into the map->map convention):
	//  1. Ambient fallback: like the external-endpoint TLS branch
	//     (mirrorNativeDoltTLSEnv), this branch reads the ambient process env,
	//     because a controller commonly exports only the helper and never seeds it
	//     into the projected map. BEADS_DOLT_CREDENTIAL_COMMAND is read through the
	//     ambientNativeDoltOpenEnv guard, since a concurrent scope's native open
	//     projects its own command there; GC_DOLT_CRED_CMD is never projected.
	//  2. Preserve-not-clear: when no source exists this branch leaves any
	//     existing target value untouched instead of deleting/emptying it. The
	//     siblings clear their target to defeat stale tmux inheritance; the
	//     credential key is instead preserved from ambient by
	//     preserveHostedBeadsCredentialEnv on the slice-merge paths, so clearing
	//     it here would fight that pass.
	if cred := strings.TrimSpace(env["GC_DOLT_CRED_CMD"]); cred != "" {
		env["BEADS_DOLT_CREDENTIAL_COMMAND"] = cred
	} else if cred := strings.TrimSpace(env["BEADS_DOLT_CREDENTIAL_COMMAND"]); cred != "" {
		env["BEADS_DOLT_CREDENTIAL_COMMAND"] = cred
	} else if ambient := strings.TrimSpace(os.Getenv("GC_DOLT_CRED_CMD")); ambient != "" {
		env["BEADS_DOLT_CREDENTIAL_COMMAND"] = ambient
	} else if ambient := strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_DOLT_CREDENTIAL_COMMAND")); ambient != "" {
		env["BEADS_DOLT_CREDENTIAL_COMMAND"] = ambient
	}
	mirrorNativeDoltTLSEnv(env, carryAmbientTLS)
}

// mirrorNativeDoltTLSEnv scopes the BEADS_DOLT_SERVER_TLS native-open requirement
// to the resolved target, keeping the GC_DOLT_*->BEADS_DOLT_* projection in
// mirrorBeadsDoltServerEnv flat and the TLS gate readable as one unit. Only a
// hosted-gateway target (carryAmbientTLS, computed by targetCarriesHostedGatewayTLS)
// negotiates TLS; every non-carry scope — non-external, and an external-but-local
// plaintext endpoint — clears it.
func mirrorNativeDoltTLSEnv(env map[string]string, carryAmbientTLS bool) {
	if !carryAmbientTLS {
		// Non-carry scope (non-external, or an external endpoint with a local host
		// such as an explicit or port-only 127.0.0.1 rig): clear any TLS
		// requirement — including one inherited from a hosted-gateway city env this
		// map was cloned from, or a stale ambient value — so the native store, and
		// the bd fallback built from the same map, connect with the scope's real
		// (plaintext) transport instead of forcing TLS against a non-TLS server.
		// Key kept present but empty (like the PORT projection in
		// mirrorBeadsDoltServerEnv) so a child bd or reused map cannot resurrect it.
		// TLS is not a DoltConnectionTarget field, so there is no GC_DOLT_* source
		// to project.
		env["BEADS_DOLT_SERVER_TLS"] = ""
		return
	}
	// Hosted-gateway endpoint: carry the TLS requirement to the in-process native
	// store. A hosted beads-gateway terminates client TLS and rejects plaintext
	// ("TLS required"); the shell-out bd inherits BEADS_DOLT_SERVER_TLS from the
	// ambient controller env, but the native store opens beadslib against this
	// projected map, which CityRuntimeEnvMapForRuntimeDir builds fresh without the
	// ambient value. An explicit scoped value wins; otherwise mirror it from the
	// ambient process env — the same signal bd reads. Read the ambient value
	// through the native-open env guard, not a bare os.Getenv: a native open
	// mutates BEADS_DOLT_SERVER_TLS inside its projection window, so an unguarded
	// read here could observe a concurrent cross-scope open's transient TLS rather
	// than the true ambient value.
	if tls := strings.TrimSpace(env["BEADS_DOLT_SERVER_TLS"]); tls != "" {
		env["BEADS_DOLT_SERVER_TLS"] = tls
	} else if ambient := strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_DOLT_SERVER_TLS")); ambient != "" {
		env["BEADS_DOLT_SERVER_TLS"] = ambient
	} else {
		env["BEADS_DOLT_SERVER_TLS"] = ""
	}
}

// cityForStoreDir resolves ambient store contexts. GC_CITY intentionally wins
// over filesystem discovery here; callers with an authoritative city path or
// hook-projected store root must pass that city directly.
func cityForStoreDir(dir string) string {
	if cityPath, ok := resolveExplicitCityPathEnv(); ok {
		return cityPath
	}
	if p, err := findCity(dir); err == nil {
		return p
	}
	return dir
}

func overlayEnvEntries(environ []string, overrides map[string]string) []string {
	out := execenv.FilterInherited(environ)
	if len(overrides) == 0 {
		return out
	}
	overrideKeys := make([]string, 0, len(overrides))
	for key := range overrides {
		overrideKeys = append(overrideKeys, key)
	}
	sort.Strings(overrideKeys)
	for _, key := range overrideKeys {
		out = removeEnvKey(out, key)
		out = append(out, key+"="+overrides[key])
	}
	out = preserveHostedBeadsCredentialEnv(out, environ, overrides)
	return out
}

func mergeRuntimeEnv(environ []string, overrides map[string]string) []string {
	keys := []string{
		"BEADS_CREDENTIALS_FILE",
		"BEADS_BACKEND",
		"BEADS_DIR",
		"BEADS_DOLT_AUTO_START",
		"BEADS_DOLT_PASSWORD",
		"BEADS_DOLT_SERVER_HOST",
		"BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_SOCKET",
		"BEADS_DOLT_SERVER_USER",
		"GC_CITY",
		"GC_CITY_ROOT", // kept for stripping: no code emits this anymore, but inherited values must be cleaned
		"GC_CITY_PATH",
		"GC_CITY_RUNTIME_DIR",
		"GC_BEADS_BACKEND",
		"GC_DOLT",
		"GC_DOLT_CONFIG_FILE",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_HOST",
		"GC_DOLT_LOCK_FILE",
		"GC_DOLT_LOG_FILE",
		"GC_DOLT_MANAGED_LOCAL",
		"GC_DOLT_PASSWORD",
		"GC_DOLT_PID_FILE",
		"GC_DOLT_PORT",
		"GC_DOLT_STATE_FILE",
		"GC_DOLT_USER",
		"GC_PACK_STATE_DIR",
		"GC_RIG",
		"GC_RIG_ROOT",
	}
	keys = appendBdCLIRemoteSyncOptOutEnvKeys(keys)
	keys = appendBdAutoBackupOptOutEnvKeys(keys)
	keys = appendBdContributorRoutingOptOutEnvKeys(keys)
	if len(overrides) > 0 {
		for key := range overrides {
			if !containsString(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	out := execenv.FilterInherited(environ)
	for _, key := range keys {
		out = removeEnvKey(out, key)
	}
	overrideKeys := make([]string, 0, len(overrides))
	for key := range overrides {
		overrideKeys = append(overrideKeys, key)
	}
	sort.Strings(overrideKeys)
	for _, key := range overrideKeys {
		out = append(out, key+"="+overrides[key])
	}
	out = preserveHostedBeadsCredentialEnv(out, environ, overrides)
	// Every env this builds is for a child gc runs for its own store,
	// lifecycle or probe work, so it never carries bd's migrate consent
	// (PHASE3 P3-03b): an operator's exported BD_ALLOW_MIGRATE must not let
	// gc's first bd read migrate every store. Nor a bd remote selector: gc
	// resolves the scope's store itself (beads.BDRemoteSelectorEnvKeys). And
	// bd's personal-remote opt-out is pinned on, so the child authenticates
	// through the credential ladder gc projects, never a saved login.
	return beads.WithoutBDAmbientRemotes(beads.WithoutBDMigrateConsentEnv(out))
}

// hostedBeadsCredentialPassthroughKeys are env vars the bd provider needs to
// authenticate to a hosted beads-gateway: the credential command and the inputs
// its helper (e.g. eia-helper) reads. Several contain execenv.IsSensitiveKey
// markers (CREDENTIAL / TOKEN) and would otherwise be stripped by
// FilterInherited, but they carry command/URL/path references — not secret
// values (the orchestrator key itself stays in a file mount) — so they are
// preserved explicitly for gc-spawned bd subprocesses.
var hostedBeadsCredentialPassthroughKeys = []string{
	"BEADS_DOLT_CREDENTIAL_COMMAND",
	"BEADS_DOLT_SERVER_TLS",
	registryCredentialProviderEnv,
	"ORCHESTRATOR_KEY_FILE",
	"EIA_AUDIENCE",
	"EIA_SCOPES",
	"STS_MACHINE_URL",
	"STS_TOKEN_URL",
	// bd's HTTP backend credential command (host=command). Like
	// BEADS_DOLT_CREDENTIAL_COMMAND it names a helper, not a secret value, but
	// "TOKEN" marks it sensitive; without it every gc-spawned bd that targets an
	// HTTP beads store runs unauthenticated. The raw BEADS_HTTP_TOKEN stays
	// filtered: it is a secret value, not a reference.
	beadsHTTPTokenCommandEnv,
}

// beadsHTTPTokenCommandEnv names the helper bd runs to mint a bearer token for
// an HTTP beads store ("host=command", one host per value).
const beadsHTTPTokenCommandEnv = "BEADS_HTTP_TOKEN_COMMAND"

// projectBeadsHTTPTokenCommandExecEnv copies the controller's ambient
// BEADS_HTTP_TOKEN_COMMAND into an exec-order env map. Order exec commands get
// it back from preserveHostedBeadsCredentialEnv, but condition checks merge the
// map over a filtered environment and never pass through that step, so a check
// that runs `gc bd` or bd against an HTTP store would otherwise run
// unauthenticated. A value already in the map is kept, and an empty ambient
// value is not projected. An explicit [order.env] entry also wins, but not by
// being in the map here: orderExecEnvWithError applies the [order.env] entries
// after this projection, so they overwrite whatever it set.
func projectBeadsHTTPTokenCommandExecEnv(env map[string]string) {
	if env == nil || strings.TrimSpace(env[beadsHTTPTokenCommandEnv]) != "" {
		return
	}
	if ambient := strings.TrimSpace(os.Getenv(beadsHTTPTokenCommandEnv)); ambient != "" {
		env[beadsHTTPTokenCommandEnv] = ambient
	}
}

// githubTokenExecEnvKeys are the GitHub CLI auth env vars an exec order needs
// to run `gh`. Merge orders (and other PR housekeeping) shell out to `gh`,
// which authenticates from GH_TOKEN (preferred) or GITHUB_TOKEN. Both keys
// contain the substring TOKEN, so execenv.IsSensitiveKey reports them sensitive
// and the curated order-exec env — built from a map, then merged through
// FilterInherited — never carries the controller's ambient token into the child
// process. Every `gh` call the order runs then fails auth even though the
// controller holds a valid token. GH_TOKEN wins over GITHUB_TOKEN in `gh`'s own
// precedence, but both are projected independently when present.
var githubTokenExecEnvKeys = []string{
	"GH_TOKEN",
	"GITHUB_TOKEN",
}

// projectGitHubTokenExecEnv copies the controller's ambient GitHub CLI auth
// tokens into an exec-order env map so shelled-out `gh` invocations
// authenticate. It mirrors the ambient value the same way mirrorBeadsDoltEnv
// carries the hosted-gateway credential command, rather than weakening
// execenv.IsSensitiveKey: keeping these keys sensitive means execenv.RedactText
// still masks their values in captured exec output and logs. A value already in
// the map (an explicit [order.env] entry) is left untouched so an order can
// scope its own credential, and only non-empty ambient values are projected.
func projectGitHubTokenExecEnv(env map[string]string) {
	if env == nil {
		return
	}
	for _, key := range githubTokenExecEnvKeys {
		if strings.TrimSpace(env[key]) != "" {
			continue
		}
		if ambient := strings.TrimSpace(os.Getenv(key)); ambient != "" {
			env[key] = ambient
		}
	}
}

// preserveHostedBeadsCredentialEnv re-adds the hosted-gateway credential env
// from the original (pre-filter) environ, unless an override already set the
// key. Without this, FilterInherited drops the credential command (and the
// STS token URL) and gc-spawned bd cannot reach a hosted beads-gateway.
func preserveHostedBeadsCredentialEnv(out, environ []string, overrides map[string]string) []string {
	for _, key := range hostedBeadsCredentialPassthroughKeys {
		if _, ok := overrides[key]; ok {
			continue
		}
		prefix := key + "="
		for _, entry := range environ {
			if strings.HasPrefix(entry, prefix) {
				out = removeEnvKey(out, key)
				out = append(out, entry)
				break
			}
		}
	}
	return out
}

func removeEnvKey(environ []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
