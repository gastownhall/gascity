package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/pidutil"
)

// providerLifecycleLaunchctlGetenv reads a value from `launchctl getenv` on
// macOS. Used by providerLifecycleProcessEnv as a fallback when an env var
// the bd-provider script consumes (currently only GC_DOLT_LOGLEVEL) isn't
// set in os.Environ — without this, `gc start` from a user shell silently
// drops `launchctl setenv` values because they live in launchd's domain,
// not the shell's env. Returns "" on non-Darwin or when the key is unset
// or launchctl is unavailable.
//
// var so tests can stub without invoking real launchctl. Same pattern as
// supervisorLaunchctlRun / supervisorLaunchdActive in cmd_supervisor_lifecycle.go.
var providerLifecycleLaunchctlGetenv = func(key string) string {
	if goruntime.GOOS != "darwin" {
		return ""
	}
	out, err := exec.Command("launchctl", "getenv", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// cityDoltConfigs stores per-city Dolt configuration keyed by cityPath.
// Registered by startBeadsLifecycle so env builders and isExternalDolt can
// read city-scoped config without relying on process-global env vars (which
// break supervisor multi-tenancy where multiple cities share one process).
var cityDoltConfigs sync.Map // cityPath → config.DoltConfig

// providerOpSemaphores limits concurrent provider operations per city.
// When dolt goes down, health checks and recovery attempts from multiple
// callers can pile up. Without backpressure, all queued operations fire
// simultaneously when dolt restarts, causing a thundering herd that
// hammers the server back down. Each semaphore allows at most 1
// concurrent provider operation per city (serialize lifecycle ops).
var providerOpSemaphores sync.Map // cityPath → chan struct{}

// providerRecoverCooldown is the minimum interval between consecutive
// managed-dolt recover attempts on a single city. Stubbable for tests.
// 30s is the lower bound suggested by issue #2792 — long enough to
// span the bd breaker cooldown + dolt startup, short enough that a
// genuinely-degraded server still recovers on the next tick.
var providerRecoverCooldown = func() time.Duration { return 30 * time.Second }

// providerRecoverNow is the clock for the recover-backoff window.
// Stubbable for tests.
var providerRecoverNow = time.Now

// isBreakerOpenError reports whether err looks like a bd circuit
// breaker fail-fast — emitted by the bd client when the breaker is
// open. The two substrings hedge against either half of the canonical
// message being rephrased upstream; they match the strings the
// integration suite already asserts on
// (test/integration/integration_test.go).
func isBreakerOpenError(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "dolt circuit breaker is open") ||
		strings.Contains(s, "server appears down, failing fast")
}

// isDataReadFailureError reports whether a provider health error is the data-read
// probe's verdict (gc-beads-bd.sh health_data_read_gate) that a pre-existing
// table cannot be read. Restarting the server cannot restore a lost chunk.
func isDataReadFailureError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "dolt data read probe failed:")
}

// healthErrorSkipsRecover reports whether a provider health error must be
// returned as-is instead of triggering recover:
//   - an open bd circuit breaker means a recovery is already in flight (#2533
//     clears the breaker on kill); recovering again would re-trip the breaker
//     and re-desync the PID.
//   - a data-read failure is not something recover can fix, and the helper's
//     recovery path reports success without re-running the probe: recovering
//     would replace the failure with a green health check on data that is
//     still unreadable.
func healthErrorSkipsRecover(err error) bool {
	return isBreakerOpenError(err) || isDataReadFailureError(err)
}

func cityDoltConfigHasLifecycleFields(cfg config.DoltConfig) bool {
	return cfg.Host != "" ||
		cfg.Port != 0 ||
		cfg.ArchiveLevel != nil ||
		cfg.AutoGCEnabled != nil ||
		cfg.MaxConnections != 0 ||
		cfg.ReadTimeoutMillis != 0 ||
		cfg.WriteTimeoutMillis != 0 ||
		cfg.WaitTimeoutSeconds != 0 ||
		cfg.DoltLockReleaseTimeout != ""
}

func registerCityDoltConfig(cityPath string, cfg config.DoltConfig) {
	cityDoltConfigs.Store(normalizePathForCompare(cityPath), cfg)
}

func clearCityDoltConfig(cityPath string) {
	cityDoltConfigs.Delete(normalizePathForCompare(cityPath))
}

// registerCityDoltConfigIfAbsent registers cfg for cityPath only when nothing is
// registered yet, returning true when it added the entry (so the caller knows to
// clear it). It never overwrites an existing registration: in the controller
// process the city dolt config is registered persistently at boot and on every
// reload by startBeadsLifecycleResolvingCityDatabase, and a transient
// per-request provisioning window must not delete or clobber it.
func registerCityDoltConfigIfAbsent(cityPath string, cfg config.DoltConfig) (added bool) {
	_, loaded := cityDoltConfigs.LoadOrStore(normalizePathForCompare(cityPath), cfg)
	return !loaded
}

// bestEffortProviderLifecycleGCBinary resolves GC_BIN for a legacy managed
// provider env without refusing. See pinBdGCEnvironmentBestEffort.
func bestEffortProviderLifecycleGCBinary() string {
	if gcBin, err := resolveProviderLifecycleGCBinary(); err == nil {
		return gcBin
	}
	return bestEffortInvokingGCBinary()
}

var resolveProviderLifecycleGCBinary = func() (string, error) {
	if isTestBinary() {
		// Lifecycle tests deliberately inject a fake GC_BIN into their child
		// environment. Do not replace it with the Go test executable: that
		// would recursively execute the test binary as gc.
		return "", nil
	}
	return resolveBdInvokingGCBinary()
}

var (
	providerProbeTimeout = 10 * time.Second
	// Override only in tests that do not call t.Parallel while the hook is changed.
	providerLifecycleContext = context.WithTimeout
)

var (
	initDirIfReadyEnsureBeadsProvider = ensureBeadsProvider
	initDirIfReadyInitAndHookDir      = initAndHookDir
	initDirIfReadyWaitForManagedDolt  = waitForManagedDoltInitReady
	initAndHookDirWaitForScopeReady   = waitForBeadsScopeReadyAfterRecovery
	// startBeadsLifecycleInitRig is how the bead lifecycle initializes each
	// rig, replaced by the tests that pin how it treats a rig it cannot serve.
	startBeadsLifecycleInitRig = initAndHookDir
)

func isRetryableManagedDoltLifecycleError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "dolt server exited during startup") ||
		strings.Contains(msg, "did not become query-ready") ||
		strings.Contains(msg, "signal: terminated") ||
		strings.Contains(msg, "table not found: issues") ||
		strings.Contains(msg, "table not found: config")
}

// ── Consolidated lifecycle operations ────────────────────────────────────
//
// The bead store lifecycle has a strict ordering:
//
//   start → [init + hooks]* → (agents run) → health* → stop
//
// These high-level functions enforce that ordering so call sites don't
// need to know the sequence. Use these instead of calling the low-level
// functions (ensureBeadsProvider, initBeadsForDir, installBeadHooks)
// directly.
//
// Exec provider protocol operations:
//   start         — start the backing service
//   init          — initialize beads in a directory
//   health        — check provider health
//   stop          — stop the backing service

// startBeadsLifecycle is the boot bead lifecycle, run by gc start and the
// supervisor's city prepare: start → init+hooks(city) → init+hooks(each rig) →
// regenerate routes, then it records the city's store binding for the runtime
// built after it. Config reload must run startBeadsLifecycleForReload instead,
// which holds the city to that record. Rigs must have absolute paths before
// calling (resolve relative paths first).
func startBeadsLifecycle(cityPath, _ string, cfg *config.City, stderr io.Writer) error {
	err := startBeadsLifecycleResolvingCityDatabase(cityPath, cfg, stderr, nil)
	// Init migrates only a database it is bootstrapping. Name every other
	// one whose schema differs from the linked beads library's, with the
	// command an operator runs, whether or not the lifecycle succeeded: a
	// city store the pinned bd cannot open is one way it fails.
	writeBdSchemaNotices(stderr, "warning: ", bdSchemaNoticesFor(cityPath, cfg))
	if err != nil {
		return err
	}
	// The binding boot leaves behind is the one every reload must keep.
	recordBootCityStore(cityPath)
	return nil
}

// startBeadsLifecycleResolvingCityDatabase is the bead lifecycle boot and
// reload share. A nil bootStore is boot: the city scope's Dolt database name
// is read from metadata with a default-name fallback. Reload passes the
// binding recorded at boot; city init and normalization hold the city's
// metadata to it and take the database name from it, never the fallback.
func startBeadsLifecycleResolvingCityDatabase(cityPath string, cfg *config.City, stderr io.Writer, bootStore *cityStoreRecord) error {
	if err := ensureFreshRigProviderOwnership(cityPath, cfg); err != nil {
		return err
	}
	if err := validateProviderScopeOwnership(cityPath, cfg); err != nil {
		return err
	}
	if err := validateCanonicalCompatDoltDrift(cityPath, cfg); err != nil {
		return err
	}
	// Register per-city dolt config so env builders and isExternalDolt can
	// read it without process-global env vars. This is the single
	// registration point — supervisor, standalone, and reload all flow
	// through here. Always write (or clear) to handle config reload:
	// removing [dolt] after a reload must not leave stale entries.
	entry, providerOwned, ownershipErr := providerScopeOwnership(cityPath, cityPath)
	if ownershipErr != nil {
		return ownershipErr
	}
	// A generic external selector has supplied its endpoint only for this init
	// process. Do not erase that ephemeral input by reloading an intentionally
	// endpoint-free city.toml before bd gets to persist its own binding.
	keepPendingExternalSelector := providerOwned && entry.State == providerScopeInitializing && entry.Intent.Target == "external" && hasSelectorExternalInitOptions(cityPath)
	if !keepPendingExternalSelector {
		if cityDoltConfigHasLifecycleFields(cfg.Dolt) {
			registerCityDoltConfig(cityPath, cfg.Dolt)
		} else {
			clearCityDoltConfig(cityPath)
		}
	}
	// Proxied-server scopes own their Dolt child and proxy through beads' UOW.
	// Gas City must not start or publish a second direct sql-server for them.
	skipLocalDolt := scopeUsesProxiedDoltMode(cityPath, cityPath)
	if cityUsesBdStoreContract(cityPath) {
		var err error
		completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
		if err != nil {
			return err
		}
		skipLocalDolt = skipLocalDolt || completeBinding
	}
	switch {
	case skipLocalDolt:
	case isExternalDolt(cityPath):
		// An externally-pinned dolt endpoint (city_canonical / explicit, e.g. a
		// hosted beads-gateway) is not a gc-managed local lifecycle: connect to
		// the external server, never spawn or adopt a local managed Dolt for it.
		skipLocalDolt = true
	case cityUsesManagedDoltBeadsLifecycle(cityPath):
		owned, err := managedDoltLifecycleOwned(cityPath)
		if err != nil {
			return err
		}
		skipLocalDolt = !owned
	case cityUsesDoltliteBeadsBackend(cityPath):
		skipLocalDolt = true
	}
	// A city classified from its own bd binding (migrated or cloned) has no
	// journal entry, so its effective state — ready — comes from the binding.
	cityState, cityProviderOwned, err := providerOwnedScopeState(cityPath, cityPath)
	if err != nil {
		return err
	}
	if cityProviderOwned {
		if cityState.State == providerScopeReady {
			// The provider script pins a ready scope out of bd's shared-server
			// mode by reading this pin, so it has to be in place before the
			// start op runs bd (a city initialized by a build that did not
			// write it is repaired here).
			if err := ensureGCOwnedProxiedScopeSharedServerOff(cityPath, cityPath); err != nil {
				return err
			}
			if err := ensureBeadsProvider(cityPath); err != nil {
				return fmt.Errorf("provider-owned bead store: %w", err)
			}
		}
	} else if !skipLocalDolt {
		if err := ensureBeadsProvider(cityPath); err != nil {
			return fmt.Errorf("bead store: %w", err)
		}
	}
	beadsPrefix := config.EffectiveHQPrefix(cfg)
	// Leave doltDatabase empty unless the caller knows a canonical server DB
	// identity that differs from the bead prefix. New managed bd stores still
	// default to prefix-named databases, but older/imported metadata may carry
	// a different dolt_database that gc-beads-bd should preserve.
	if err := initAndHookDirResolvingDatabase(cityPath, cityPath, beadsPrefix, bootStore); err != nil {
		return fmt.Errorf("init city beads: %w", err)
	}
	suspended := suspendedBeadsScopes(cityPath, cfg)
	for i := range cfg.Rigs {
		if strings.TrimSpace(cfg.Rigs[i].Path) == "" {
			continue
		}
		if suspended.Suspended(cfg.Rigs[i].Path) && providerOwnedScopeReady(cityPath, cfg.Rigs[i].Path) {
			// A suspended rig whose store already exists is left cold: its
			// readiness ping would restart its proxy and Dolt.
			continue
		}
		prefix := cfg.Rigs[i].EffectivePrefix()
		if err := startBeadsLifecycleInitRig(cityPath, cfg.Rigs[i].Path, prefix); err != nil {
			// A rig whose database the pinned bd cannot open because of its
			// schema waits for an operator to migrate it (init migrates only
			// a database it is bootstrapping). Leave that rig unserved, as
			// the runtime leaves any rig whose store will not open, rather
			// than take the whole city down for it.
			if until, ok := bdSchemaUnservedUntil(err); ok {
				fmt.Fprintf(stderr, "init rig %q beads: %v; leaving the rig unserved %s\n", cfg.Rigs[i].Name, err, until) //nolint:errcheck // best-effort stderr
				continue
			}
			return fmt.Errorf("init rig %q beads: %w", cfg.Rigs[i].Name, err)
		}
	}
	if err := normalizeCanonicalBdScopeFilesResolvingCityDatabase(cityPath, cfg, bootStore, stderr); err != nil {
		return err
	}
	// Regenerate routes for cross-rig routing.
	if len(cfg.Rigs) > 0 {
		allRigs := collectRigRoutes(cityPath, cfg)
		if err := writeAllRoutes(allRigs); err != nil {
			return fmt.Errorf("writing routes: %w", err)
		}
	}
	return nil
}

// initDirIfReady initializes beads for a single directory, ensuring the
// backing service is ready first. For the bd provider, this is a no-op
// (Dolt isn't running until gc start). Used by gc init and gc rig add.
//
// Returns (deferred bool, err). deferred=true means the bd provider
// skipped init — the caller should tell the user it's deferred to gc start.
func initDirIfReady(cityPath, dir, prefix string) (deferred bool, err error) {
	if gcDoltSkip() {
		scopeOwned, ownershipErr := scopeProviderOwned(cityPath, dir)
		if ownershipErr != nil {
			return false, ownershipErr
		}
		if scopeOwned {
			return true, nil
		}
		// A legacy skip keeps its historical deferred scaffold. Once the city
		// has delegated its lifecycle, however, the new scope needs a durable
		// intent before any deferred artifact can be written.
		cityOwned, ownershipErr := cityScopeProviderOwned(cityPath)
		if ownershipErr != nil {
			return false, ownershipErr
		}
		if cityOwned {
			if err := ensureProviderScopeOwnershipBeforeInit(cityPath, dir); err != nil {
				return false, err
			}
			return true, nil
		}
	} else {
		if err := ensureProviderScopeOwnershipBeforeInit(cityPath, dir); err != nil {
			return false, err
		}
	}
	if owned, ownershipErr := scopeProviderOwned(cityPath, dir); ownershipErr != nil {
		return false, ownershipErr
	} else if owned {
		if err := initDirIfReadyInitAndHookDir(cityPath, dir, prefix); err != nil {
			return false, err
		}
		if err := runProviderOwnedScopeLifecycleOpContext(context.Background(), cityPath, dir, "health"); err != nil {
			return false, fmt.Errorf("provider-owned bead store readiness: %w", err)
		}
		return false, nil
	}
	provider := beadsProvider(cityPath)
	if scopeInitUsesProxiedDoltMode(cityPath, dir) {
		if err := initDirIfReadyInitAndHookDir(cityPath, dir, prefix); err != nil {
			return false, err
		}
		return false, nil
	}
	if cityUsesManagedDoltBeadsLifecycle(cityPath) {
		if gcDoltSkip() {
			// Defer to controller/startup without forcing a new dolt_database:
			// preserve existing metadata identity when present.
			if err := seedDeferredManagedBeadsErr(cityPath, dir, prefix, ""); err != nil {
				return false, err
			}
			return true, nil
		}
		owned, err := managedDoltLifecycleOwned(cityPath)
		if err != nil {
			return false, err
		}
		if !owned {
			// An unverified external (hosted) endpoint has no guaranteed
			// credentials at init time. Write the canonical scope files and
			// defer the live bd init to gc start, which carries the credential
			// command; init never requires a live connection (R5).
			if cityExternalDoltEndpointUnverified(cityPath) {
				if err := seedDeferredManagedBeadsErr(cityPath, dir, prefix, ""); err != nil {
					return false, err
				}
				return true, nil
			}
			if err := initDirIfReadyInitAndHookDir(cityPath, dir, prefix); err != nil {
				return false, err
			}
			return false, nil
		}
		if err := initDirIfReadyManagedDolt(cityPath, dir, prefix, provider); err != nil {
			return false, err
		}
		return false, nil
	}

	if provider == "" {
		if err := seedDeferredManagedBeadsErr(cityPath, dir, prefix, ""); err != nil {
			return false, err
		}
		return true, nil
	}
	// For exec: providers, probe to check if the backing service is available.
	// If not available (exit 2 or error), defer initialization to gc start.
	if strings.HasPrefix(provider, "exec:") {
		script := strings.TrimPrefix(provider, "exec:")
		if !runProviderProbe(script, cityPath, provider) {
			if cityUsesBdStoreContract(cityPath) {
				if err := seedDeferredManagedBeadsErr(cityPath, dir, prefix, ""); err != nil {
					return false, err
				}
			}
			return true, nil // Not running — defer to gc start.
		}
	}
	if err := initDirIfReadyManagedDolt(cityPath, dir, prefix, provider); err != nil {
		return false, err
	}
	return false, nil
}

func initDirIfReadyManagedDolt(cityPath, dir, prefix, _ string) error {
	if err := initDirIfReadyEnsureBeadsProvider(cityPath); err != nil {
		return fmt.Errorf("bead store: %w", err)
	}
	if err := initDirIfReadyWaitForManagedDolt(cityPath, managedDoltInitReadyTimeout); err != nil {
		return err
	}
	return initDirIfReadyInitAndHookDir(cityPath, dir, prefix)
}

// scopeUsesProxiedDoltMode reports whether a scope is bound to beads RC's
// proxied-server UOW path. The persisted metadata/config marker wins; when a
// scope is brand new, derive the mode from the desired managed-local state so
// startup can skip direct-Dolt lifecycle before the first bd init.
func scopeUsesProxiedDoltMode(cityPath, scopeRoot string) bool {
	if entry, owned, err := providerScopeOwnership(cityPath, scopeRoot); err == nil && owned && entry.State == providerScopeInitializing {
		return entry.Intent.Transport == "proxied"
	}
	// A complete storage binding is owned by the linked beads backend. It must
	// never be reclassified as a fresh managed-local scope merely because a
	// config selector requests proxy mode; doing so would replace the binding's
	// withheld environment with a local proxy marker.
	if bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot); err == nil && bound {
		return false
	}
	// A backend other than Dolt owns its mode vocabulary. In particular, a
	// doltlite metadata/config file may retain a stale dolt_mode marker from an
	// older canonicalisation, but that marker must not select the Dolt proxy.
	// Resolve the effective configured backend before considering either mode
	// marker or the fresh-scope default.
	effectiveBackend := strings.TrimSpace(beadsBackend(cityPath))
	hasDoltMetadata := false
	if backend, ok, err := contract.ReadMetadataBackend(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot)); err == nil && ok {
		effectiveBackend = strings.TrimSpace(backend)
		hasDoltMetadata = contract.IsDoltBackend(effectiveBackend)
	}
	if !contract.IsDoltBackend(effectiveBackend) {
		return false
	}
	if mode, ok, err := contract.ReadDoltMode(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot)); err == nil && ok {
		if contract.IsProxiedDoltMode(effectiveBackend, mode) {
			return true
		}
		// Any persisted non-proxied mode is authoritative too. In particular,
		// an older direct-server marker must not be overridden by a newer
		// config default or an ambient proxy environment.
		return false
	}
	if cfg, ok, err := contract.ReadConfigState(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "config.yaml")); err == nil && ok {
		// config.yaml answers direct/server only. bd records the proxied
		// binding in metadata.json and writes no dolt.mode of its own (D1), so
		// a "proxied-server" here is drift, not authority — treating it as one
		// is how a legacy direct workspace acquired a second Dolt owner.
		if canonicalConfigDoltMode(cfg.DoltMode) != "" || strings.TrimSpace(string(cfg.EndpointOrigin)) != "" {
			// An endpoint-origin marker is an existing canonical config. Older
			// versions omitted dolt.mode and meant direct server mode.
			return false
		}
	}
	// An initialized Dolt scope from before dolt_mode was persisted is a
	// legacy direct server. Only scopes without a persisted Dolt identity may
	// receive the fresh proxied-local default below.
	if hasDoltMetadata {
		return false
	}
	// A process-local external endpoint remains an explicit direct-server
	// selection for this invocation. It is deliberately not persisted into the
	// canonical scope files, but it must take precedence over config selection
	// so the child bd process can connect to the requested server.
	// Persisted proxied markers above remain authoritative and ignore ambient
	// direct-server variables.
	if _, ok := externalDoltEnvOverrideTarget(); ok {
		return false
	}
	// A pre-existing Gas City runtime publication is evidence that this
	// workspace was already using the direct managed-server lifecycle. Preserve
	// that compatibility path until an authoritative mode marker is written.
	for _, runtimePath := range []string{managedDoltStatePath(cityPath), providerManagedDoltStatePath(cityPath)} {
		if _, err := os.Stat(runtimePath); err == nil {
			return false
		}
	}
	// Absence of ownership is legacy for the city scope. Fresh provider init
	// records its pending intent before it reaches this classifier; a valid
	// existing city with no journal or Beads identity must retain the direct
	// lifecycle rather than acquire the fresh proxied default.
	if samePath(cityPath, scopeRoot) {
		return false
	}
	// Only bd-contract scopes can use the proxied Dolt UOW path — the whole
	// path, not just the init. A proxied scope is provider-owned by its
	// binding, and every provider-owned lifecycle op runs through the city's
	// exec provider; a city whose provider is a bare non-bd name has none, so a
	// rig initialized proxied under it is one gc can start, health-check and
	// stop exactly never, with bd's idle-never proxy left resident. Its default
	// rig store stays on the direct server path.
	if !providerUsesBdStoreContract(beadsProvider(cityPath)) {
		return false
	}
	if strings.TrimSpace(cityPath) == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(cityPath, "city.toml")); err != nil {
		return false
	}
	// A malformed city configuration cannot establish the fresh-scope default.
	// Fail closed here so recovery/stop paths can still inspect and clean up an
	// existing direct runtime rather than treating its artifacts as a newly
	// proxied scope. The caller will report the config parse error through its
	// normal invalid-config handling.
	if _, err := loadCityConfig(cityPath, io.Discard); err != nil {
		return false
	}
	state, ok, err := desiredScopeDoltConfigStateForInit(cityPath, scopeRoot, scopePrefixForInit(cityPath, scopeRoot))
	return err == nil && ok && strings.EqualFold(strings.TrimSpace(state.DoltMode), "proxied-server")
}

func scopePrefixForInit(cityPath, scopeRoot string) string {
	if cfg, err := loadCityConfig(cityPath, io.Discard); err == nil && cfg != nil {
		if samePath(cityPath, scopeRoot) {
			return config.EffectiveHQPrefix(cfg)
		}
		resolveRigPaths(cityPath, cfg.Rigs)
		for _, rig := range cfg.Rigs {
			if samePath(rig.Path, scopeRoot) {
				return rig.EffectivePrefix()
			}
		}
	}
	return filepath.Base(scopeRoot)
}

func desiredScopeDoltConfigStateForInit(cityPath, dir, prefix string) (contract.ConfigState, bool, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(prefix) == "" {
		return contract.ConfigState{}, false, nil
	}
	cityPath = normalizePathForCompare(cityPath)
	cityDolt := config.DoltConfig{}
	if cfg, err := loadCityConfig(cityPath, io.Discard); err == nil {
		resolveRigPaths(cityPath, cfg.Rigs)
		cityPrefix := config.EffectiveHQPrefix(cfg)
		cityDolt = cfg.Dolt
		cityState, _, err := resolveDesiredCityEndpointState(cityPath, cityDolt, cityPrefix)
		if err != nil {
			return contract.ConfigState{}, false, err
		}
		if samePath(cityPath, dir) {
			cityState.IssuePrefix = prefix
			return cityState, true, nil
		}
		for i := range cfg.Rigs {
			if samePath(cfg.Rigs[i].Path, dir) {
				rig := cfg.Rigs[i]
				rig.Prefix = prefix
				rigState, err := resolveDesiredRigEndpointState(cityPath, rig, cityState)
				if err != nil {
					return contract.ConfigState{}, false, err
				}
				return rigState, true, nil
			}
		}
		rigState, err := resolveDesiredRigEndpointState(cityPath, config.Rig{Name: filepath.Base(dir), Path: dir, Prefix: prefix}, cityState)
		if err != nil {
			return contract.ConfigState{}, false, err
		}
		return rigState, true, nil
	}
	if loaded, ok := cityDoltConfigs.Load(cityPath); ok {
		if cfg, ok := loaded.(config.DoltConfig); ok {
			cityDolt = cfg
		}
	}
	cityState, _, err := resolveDesiredCityEndpointState(cityPath, cityDolt, prefix)
	if err != nil {
		return contract.ConfigState{}, false, err
	}
	if samePath(cityPath, dir) {
		return cityState, true, nil
	}
	rigState, err := resolveDesiredRigEndpointState(cityPath, config.Rig{Name: filepath.Base(dir), Path: dir, Prefix: prefix}, cityState)
	if err != nil {
		return contract.ConfigState{}, false, err
	}
	return rigState, true, nil
}

// registerProviderOwnedScopeCustomTypes registers Gas City's bead vocabulary
// with a provider-owned scope through the provider's own projection of it.
func registerProviderOwnedScopeCustomTypes(cityPath, dir string) {
	registerScopeCustomTypes(cityPath, dir, providerOwnedScopeCustomTypesEnv)
}

// registerScopeCustomTypes registers Gas City's bead vocabulary with a scope
// whose config is bd's to write: a provider-owned scope bd has just created, or
// an embedded one. bd init writes its own generic config, whose types.custom is
// unset, and bd validates bead types on create and on list — so without this
// every gc type (session, molecule, convoy, and the rest) comes back "invalid
// issue type", which takes out `gc status`, the session model, the
// startup-health scan and doctor's custom-types check on a city that has just
// been initialized. `bd config set` is also what keeps bd's normalized
// custom_types table in step, the same call doctor.CustomTypesCheck.Fix makes.
// scopeEnv aims each bd call at dir's store.
//
// Nothing else in the scope's .beads is gc's to write: bd owns that config for
// a scope whose Dolt topology it owns. The vocabulary goes in through bd's own
// front door rather than by editing its file.
//
// It lives here rather than in gc-beads-bd.sh on purpose: ga-5mym bans
// `bd config set` from that script because it runs inside the provider op
// timeout, where bd's auto-migrate can cost tens of seconds on a populated
// store. This runs once the scope is initialized, on every start and outside
// that budget; on a store that is already registered it costs two bd reads and
// no write.
//
// Existing registrations are merged, never narrowed: the value written is the
// config row ∪ what `bd types --json` reports (the custom_types table bd's
// validator reads) ∪ doctor.RequiredCustomTypes, and it is written only when a
// required type is missing from the row or the table. A scope migrated from a
// legacy city, or any scope an older gc registered, already carries a list
// without the newer required types (startup-health-episode, #6495); skipping
// it because the row was non-empty left those types unregistered. Reading the
// table as well matters twice: bd validates against it whenever it is
// non-empty, and `bd config set` replaces it wholesale, so a table-only extra
// must be in the merged value or the write would delete it.
//
// Best-effort by design. A read failure writes nothing — a list that cannot be
// proven a superset must not replace the table — and every failure logs the
// `gc doctor --fix` hint instead of failing init: doctor's custom-types check
// reports the same drift and --fix performs the same merge. Failing the whole
// init over it would destroy a city that is otherwise complete.
func registerScopeCustomTypes(cityPath, dir string, scopeEnv func(cityPath, dir string) (map[string]string, error)) {
	const hint = "; run `gc doctor --fix`"
	env, err := scopeEnv(cityPath, dir)
	if err != nil {
		log.Printf("gc: custom bead types not registered for %s: %v%s", dir, err, hint)
		return
	}
	run := beads.ExecCommandRunnerWithEnv(env)

	out, err := run(dir, "bd", "config", "get", "--json", "types.custom")
	if err != nil {
		log.Printf("gc: custom bead types not registered for %s: read types.custom: %v%s", dir, err, hint)
		return
	}
	row, err := doctor.ParseCustomTypesConfigJSON(out)
	if err != nil {
		log.Printf("gc: custom bead types not registered for %s: %v%s", dir, err, hint)
		return
	}
	out, err = run(dir, "bd", "types", "--json")
	if err != nil {
		log.Printf("gc: custom bead types not registered for %s: read custom_types: %v%s", dir, err, hint)
		return
	}
	table, err := doctor.ParseRegisteredTypesJSON(out)
	if err != nil {
		log.Printf("gc: custom bead types not registered for %s: %v%s", dir, err, hint)
		return
	}
	if !doctor.CustomTypesNeedRegistration(row, table) {
		return
	}
	merged := doctor.MergeRequiredCustomTypes(row, table)
	if _, err := run(dir, "bd", "config", "set", "types.custom", strings.Join(merged, ",")); err != nil {
		log.Printf("gc: custom bead types not registered for %s: %v%s", dir, err, hint)
	}
}

// providerOwnedScopeCustomTypesEnv builds the env for the two `bd config` calls
// above.
//
// It is the same projection every other bd call in this file uses — the
// workspace's pinned BD_BIN, the scope's proxied/direct selectors, the GC_BIN
// pin, export suppression — rather than a hand-rolled BEADS_DIR map. The bd init
// this follows ran through cityRuntimeProcessEnvWithError and therefore honored
// a city.toml `[workspace.env] BD_BIN`; running the follow-up against whatever
// `bd` PATH resolves to would talk to a different binary than the one that
// created the store, and for a proxied scope a different one than owns the proxy.
func providerOwnedScopeCustomTypesEnv(cityPath, dir string) (map[string]string, error) {
	provider := beadsProvider(cityPath)
	base, err := providerLifecycleProcessEnvForScopeInitWithError(cityPath, dir, provider)
	if err != nil {
		return nil, err
	}
	env := runtimeEnvEntriesToMap(base)
	if err := applyWorkspacePinnedBdBinary(env, cityPath); err != nil {
		return nil, err
	}
	env["BEADS_DIR"] = filepath.Join(dir, ".beads")
	applyExportSuppressionEnv(env)
	return env, nil
}

// libraryExtensionScopeCustomTypesEnv builds registerScopeCustomTypes' env for
// a scope the linked beads library opens in process as an extension backend
// (scopeSelectsLibraryExtensionBackend: a `bd connect`ed folder once the http
// backend is registered). It is the provider projection every other bd call in
// this file uses, then the scope's OWN opaque binding over it: an http rig can
// sit under a Dolt city, and the city's Dolt projection does not describe a
// store bd reaches over http. bd then reads the scope's metadata.json, its
// sidecar and its credentials itself, with no backend env forced on it.
func libraryExtensionScopeCustomTypesEnv(cityPath, dir string) (map[string]string, error) {
	env, err := providerOwnedScopeCustomTypesEnv(cityPath, dir)
	if err != nil {
		return nil, err
	}
	if _, err := applyCompleteNonDoltStorageBindingEnv(env, cityPath, dir); err != nil {
		return nil, err
	}
	env["BEADS_DIR"] = filepath.Join(dir, ".beads")
	return env, nil
}

// scopeSelectsLibraryExtensionBackend reports whether scopeRoot's own
// .beads/metadata.json names a backend the linked beads library registered as
// a self-sufficient extension (contract.IsLibraryExtensionBackend: "http" once
// registerHTTPBackend ran) and carries no storage-binding fields. That is the
// folder `bd connect` leaves, and the same test the store factory applies
// before it opens the scope in process (internal/beads libraryExtensionBackend).
// It answers from the scope's own file only: such a workspace is never
// inherited, because bd resolves the remote target from the sidecar beside
// that file.
func scopeSelectsLibraryExtensionBackend(scopeRoot string) bool {
	if strings.TrimSpace(scopeRoot) == "" {
		return false
	}
	data, err := fsys.OSFS{}.ReadFile(scopeMetadataJSONPath(scopeRoot))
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

// embeddedScopeCustomTypesEnv builds registerScopeCustomTypes' env for a scope
// whose metadata.json records embedded Dolt: doctor's custom-types store
// projection, the one `gc doctor --fix` registers under, which aims bd at the
// scope's own .beads with every server selector cleared, plus the workspace's
// pinned BD_BIN and export suppression. The provider projection would hand bd
// the city's server endpoint, which an embedded scope never serves from.
func embeddedScopeCustomTypesEnv(cityPath, dir string) (map[string]string, error) {
	base, err := doctor.CustomTypesStoreEnv(cityPath, dir)
	if err != nil {
		return nil, err
	}
	env := runtimeEnvEntriesToMap(base)
	if err := applyWorkspacePinnedBdBinary(env, cityPath); err != nil {
		return nil, err
	}
	applyExportSuppressionEnv(env)
	return env, nil
}

//nolint:unparam // keep fs seam for future testable FS injection
func ensureCanonicalScopeConfigState(fs fsys.FS, dir string, state contract.ConfigState) error {
	beadsDir := filepath.Join(dir, ".beads")
	embedded, err := scopeMetadataRecordsEmbeddedDolt(fs, dir)
	if err != nil {
		return err
	}
	if embedded {
		// An embedded scope keeps its storage mode (ga-p9iuv) and its config.yaml
		// stays bd's: gc only takes back endpoint claims an earlier pass stamped.
		// No managed endpoint, topology or policy keys, no prefix or types line
		// (bd keeps both in the store, where initAndHookDir registers gc's types
		// through bd), and no removal of an issues.jsonl nothing gc replaces. Nor
		// does this pass create or chmod .beads; only the metadata
		// canonicalization beside it may tighten an existing .beads to the
		// owner-only mode bd warns without, and git tracks no directory modes.
		return scrubEmbeddedScopeEndpointClaims(fs, dir)
	}
	if err := ensureBeadsDir(fs, beadsDir); err != nil {
		return err
	}
	// Go owns canonical types.custom shaping (formerly gc-beads-bd.sh's
	// ensure_types_custom_in_yaml). doctor.RequiredCustomTypes is the single
	// source; union (not replace) so the baseline is always present even if a
	// future caller supplies its own extra types, and EnsureCanonicalConfig
	// then unions the result with any on-disk extensions.
	state.CustomTypes = contract.MergeCustomTypes(state.CustomTypes, doctor.RequiredCustomTypes)
	// The topology belongs to metadata.json, not here. See canonicalConfigDoltMode.
	state.DoltMode = canonicalConfigDoltMode(state.DoltMode)
	changed, err := contract.EnsureCanonicalConfig(fs, filepath.Join(beadsDir, "config.yaml"), state)
	if err != nil {
		return err
	}
	autoExport, autoExportSet, autoExportErr := contract.ReadExportAuto(fs, filepath.Join(beadsDir, "config.yaml"))
	if changed && state.EndpointOrigin != contract.EndpointOriginExplicit &&
		autoExportErr == nil && (!autoExportSet || !autoExport) {
		// PR 1965 made export.auto:false canonical, but a pre-existing
		// .beads/issues.jsonl from before this normalization still triggers
		// bd's auto-import-on-write trap (sa-41j3kp) — bd sees the file,
		// detects a "stale DB", and stalls bd create for the full 2m
		// subprocess timeout while it re-imports the JSONL. The file is a
		// stale export from when auto-export was on; with the canonical
		// config now suppressing auto-export, nothing will refresh it. Explicit
		// opt-out scopes and scopes with export.auto:true keep JSONL as
		// load-bearing state. A config that cannot be read back may hold that
		// true, so the file is left for the store-open reaper to judge.
		removeStaleBdExportJSONL(fs, beadsDir)
	}
	return nil
}

// removeStaleBdExportJSONL removes .beads/issues.jsonl if present. Called
// after EnsureCanonicalConfig has canonicalized export.auto to false — that
// is, for scopes where gc does not observe an explicit export.auto:true —
// since the file is then a stale export that bd's auto-import path would
// otherwise re-load on every write, stalling bd create for the full
// subprocess timeout on large datasets.
// Best-effort: any error is non-fatal because the env-var BD_EXPORT_AUTO=false
// path (bdRuntimeEnv) is a second line of defense for gc-initiated calls.
func removeStaleBdExportJSONL(fs fsys.FS, beadsDir string) {
	path := filepath.Join(beadsDir, "issues.jsonl")
	if _, err := fs.Stat(path); err != nil {
		return
	}
	_ = fs.Remove(path)
}

// scopeMetadataRecordsEmbeddedDolt reports whether dir's metadata.json records
// embedded Dolt storage under the explicit dolt backend — the same condition
// under which ensureCanonicalScopeMetadata treats the recorded mode as
// authoritative and preserves it.
func scopeMetadataRecordsEmbeddedDolt(fs fsys.FS, dir string) (bool, error) {
	path := scopeMetadataJSONPath(dir)
	backend, ok, err := contract.ReadMetadataBackend(fs, path)
	if err != nil || !ok || !strings.EqualFold(backend, "dolt") {
		return false, err
	}
	mode, ok, err := contract.ReadDoltMode(fs, path)
	if err != nil || !ok {
		return false, err
	}
	return strings.EqualFold(mode, "embedded"), nil
}

// scrubEmbeddedScopeEndpointClaims takes back the endpoint claims an earlier gc
// pass stamped into an embedded scope's config.yaml (see
// contract.ScrubEmbeddedScopeConfig), and says which: the file is bd's and
// git-tracked, so an edit gc makes to it must not be silent.
func scrubEmbeddedScopeEndpointClaims(fs fsys.FS, dir string) error {
	path := filepath.Join(dir, ".beads", "config.yaml")
	removed, err := contract.ScrubEmbeddedScopeConfig(fs, path)
	if err != nil {
		return fmt.Errorf("removing gc endpoint claims from embedded scope config %s: %w", path, err)
	}
	if len(removed) > 0 {
		log.Printf("gc: removed gc-stamped endpoint claims from embedded scope config %s: %s", path, strings.Join(removed, ", "))
	}
	return nil
}

func seedDeferredManagedBeads(cityPath, dir, prefix, doltDatabase string) {
	_ = seedDeferredManagedBeadsErr(cityPath, dir, prefix, doltDatabase)
}

func seedDeferredManagedBeadsErr(cityPath, dir, prefix, doltDatabase string) error {
	if skipsManagedDolt, err := scopeSkipsManagedDoltForInit(cityPath, dir); err != nil {
		return err
	} else if skipsManagedDolt {
		return nil
	}
	if state, ok, err := desiredScopeDoltConfigStateForInit(cityPath, dir, prefix); err != nil {
		return err
	} else if ok {
		if err := ensureCanonicalScopeConfigState(fsys.OSFS{}, dir, state); err != nil {
			return err
		}
	}
	if strings.TrimSpace(doltDatabase) == "" {
		doltDatabase = readDeferredManagedDoltDatabase(filepath.Join(dir, ".beads", "metadata.json"), defaultScopeDoltDatabase(cityPath, dir, prefix))
	}
	return ensureCanonicalScopeMetadataForInit(fsys.OSFS{}, dir, doltDatabase, defaultFreshScopeDoltMode)
}

func readDeferredManagedDoltDatabase(path, fallback string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return fallback
	}

	var meta map[string]any
	if json.Unmarshal(data, &meta) != nil {
		return fallback
	}
	if db := strings.TrimSpace(fmt.Sprint(meta["dolt_database"])); db != "" && db != "<nil>" {
		return db
	}
	return fallback
}

// defaultScopeDoltDatabase is the database name a scope gets when its
// metadata.json carries no stamp. A city minted an id at init gets
// city_<id>; every other city scope keeps the legacy "hq".
func defaultScopeDoltDatabase(cityPath, dir, prefix string) string {
	if samePath(cityPath, dir) {
		if id := readCityDoltDatabaseID(cityPath); id != "" {
			return sanitizeDoltDatabaseName("city_" + id)
		}
		return legacySharedDoltDatabase
	}
	return sanitizeDoltDatabaseName(prefix)
}

// sanitizeDoltDatabaseName rewrites a rig prefix into a name Dolt will
// accept as a database identifier. Dolt rejects names that start with a
// digit (e.g. a prefix derived from an all-numeric rig directory name like
// t.TempDir()'s "001"), so such names get a non-digit prefix.
func sanitizeDoltDatabaseName(name string) string {
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		return "r" + name
	}
	return name
}

func isReservedManagedDoltDatabase(name string) bool {
	_, ok := managedDoltSystemDatabases[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

func canonicalScopeDoltDatabase(cityPath, dir, prefix string) string {
	return readDeferredManagedDoltDatabase(filepath.Join(dir, ".beads", "metadata.json"), defaultScopeDoltDatabase(cityPath, dir, prefix))
}

func normalizeCanonicalBdScopeFilesForInit(cityPath, dir, prefix, doltDatabase string) error {
	if !cityUsesBdStoreContract(cityPath) {
		return nil
	}
	if skipsManagedDolt, err := scopeSkipsManagedDoltForInit(cityPath, dir); err != nil {
		return err
	} else if skipsManagedDolt {
		return nil
	}
	if state, ok, err := desiredScopeDoltConfigStateForInit(cityPath, dir, prefix); err != nil {
		return err
	} else if ok {
		if err := ensureCanonicalScopeConfigState(fsys.OSFS{}, dir, state); err != nil {
			return err
		}
	}
	// The RC proxied initializer refuses a workspace that already has a
	// metadata.json marker. Leave metadata absent for a brand-new proxied scope;
	// finalizeCanonicalBdScopeInit writes it after bd init has created the UOW
	// and proxy state. Existing metadata is always preserved/canonicalized.
	if scopeUsesProxiedDoltMode(cityPath, dir) {
		if _, err := os.Stat(scopeMetadataJSONPath(dir)); os.IsNotExist(err) {
			return nil
		}
	}
	if strings.TrimSpace(doltDatabase) == "" {
		doltDatabase = canonicalScopeDoltDatabase(cityPath, dir, prefix)
	}
	if isReservedManagedDoltDatabase(doltDatabase) {
		// Preserve legacy probe metadata during startup normalization so old
		// scopes can still boot and migrate deliberately. New init paths still
		// reject this reserved name when it is not already pinned in metadata.
		return ensureCanonicalScopeMetadataForInit(fsys.OSFS{}, dir, doltDatabase, preInitScopeDoltMode(cityPath, dir))
	}
	return enforceCanonicalScopeMetadataForInit(fsys.OSFS{}, dir, doltDatabase, preInitScopeDoltMode(cityPath, dir))
}

// initAndHookDir is the atomic unit of bead store initialization:
// init the directory, then remove any stale gc-managed bead event hooks.
// The ordering matters because init (bd init) may recreate .beads/ and
// wipe existing hooks. installBeadHooks only removes gc-stamped hooks and
// is always safe to run regardless of event_hooks config.
func initAndHookDir(cityPath, dir, prefix string) error {
	return initAndHookDirResolvingDatabase(cityPath, dir, prefix, nil)
}

// initAndHookDirResolvingDatabase is initAndHookDir held, when bootStore is
// non-nil, to the city store binding recorded at boot: the city's metadata
// must still name that store before any init branch classifies or writes the
// scope, and every branch that names the city's Dolt database takes the
// booted one instead of a default-name fallback. Only the city scope passes a
// record.
func initAndHookDirResolvingDatabase(cityPath, dir, prefix string, bootStore *cityStoreRecord) error {
	// The provider start op that runs before the city's init can take
	// seconds, and each branch below acts on the metadata as it is now.
	if bootStore != nil {
		if err := checkReloadCityStore(cityPath, *bootStore); err != nil {
			return err
		}
	}
	if owned, err := scopeProviderOwned(cityPath, dir); err != nil {
		return err
	} else if owned {
		provider := beadsProvider(cityPath)
		if !strings.HasPrefix(provider, "exec:") {
			return fmt.Errorf("provider-owned scope %q requires an exec beads provider", dir)
		}
		// A ready scope's init op is the provider `start` (a bd ping), and the
		// script pins bd's shared-server mode off from this pin: write it first
		// so a scope initialized by a build that wrote none is never pinged
		// unpinned. No-op for an unmaterialized scope; re-applied after init,
		// which rewrites config.yaml.
		if err := ensureGCOwnedProxiedScopeSharedServerOff(cityPath, dir); err != nil {
			return err
		}
		pending, err := runProviderOwnedScopeInit(cityPath, dir, prefix, strings.TrimPrefix(provider, "exec:"))
		if err != nil {
			return err
		}
		if err := ensureGCOwnedProxiedScopeSharedServerOff(cityPath, dir); err != nil {
			return err
		}
		registerProviderOwnedScopeCustomTypes(cityPath, dir)
		if err := installBeadHooks(dir, cityPath); err != nil {
			return fmt.Errorf("install hooks at %s: %w", dir, err)
		}
		if err := runProviderOwnedScopeLifecycleOpContext(context.Background(), cityPath, dir, "health"); err != nil {
			return fmt.Errorf("provider-owned scope readiness: %w", err)
		}
		if pending {
			return markProviderScopeOwnershipReady(cityPath, dir)
		}
		return nil
	}
	if skipsManagedDolt, err := scopeSkipsManagedDoltForInit(cityPath, dir); err != nil {
		return err
	} else if skipsManagedDolt {
		if scopeSelectsLibraryExtensionBackend(dir) {
			// A hosted project (Beads Cloud, any `bd serve` reached through
			// `bd connect`) validates issue types server-side and starts with
			// none of gc's: register them through bd under the scope's own
			// binding, as provider-owned scopes do, or convoy and molecule
			// creation answer 400 until `gc doctor --fix` (#10096). bd init
			// never runs here; it would disconnect the folder. Best-effort; the
			// failure names `gc doctor --fix`.
			registerScopeCustomTypes(cityPath, dir, libraryExtensionScopeCustomTypesEnv)
		}
		if err := installBeadHooks(dir, cityPath); err != nil {
			return fmt.Errorf("install hooks at %s: %w", dir, err)
		}
		return nil
	}
	if embedded, err := scopeMetadataRecordsEmbeddedDolt(fsys.OSFS{}, dir); err != nil {
		return err
	} else if embedded && cityUsesBdStoreContract(cityPath) {
		// An embedded scope's store already lives in .beads/embeddeddolt and
		// stays authoritative (ga-p9iuv). The managed-Dolt init chain would
		// register a database for it on the city's server and run a
		// server-mode bd init over it (#6118), so only the normalization pass
		// runs — it takes back endpoint claims an earlier gc stamped and is a
		// no-op on a clean scope. gc's bead types go into the store through bd,
		// whose write leaves config.yaml and every other tracked file alone.
		doltDatabase := ""
		if bootStore != nil {
			db, err := reloadCityStoreDatabase(cityPath, *bootStore)
			if err != nil {
				return err
			}
			doltDatabase = db
		}
		if err := normalizeCanonicalBdScopeFilesForInit(cityPath, dir, prefix, doltDatabase); err != nil {
			return err
		}
		registerScopeCustomTypes(cityPath, dir, embeddedScopeCustomTypesEnv)
		if err := installBeadHooks(dir, cityPath); err != nil {
			return fmt.Errorf("install hooks at %s: %w", dir, err)
		}
		return nil
	}
	var doltDatabase string
	if bootStore != nil {
		db, err := reloadCityStoreDatabase(cityPath, *bootStore)
		if err != nil {
			return err
		}
		doltDatabase = db
	} else {
		doltDatabase = canonicalScopeDoltDatabase(cityPath, dir, prefix)
	}
	if err := normalizeCanonicalBdScopeFilesForInit(cityPath, dir, prefix, doltDatabase); err != nil {
		return err
	}
	if err := initBeadsForDir(cityPath, dir, prefix, doltDatabase); err != nil {
		return err
	}
	if err := normalizeCanonicalBdScopeFilesForInit(cityPath, dir, prefix, doltDatabase); err != nil {
		return err
	}
	if err := ensureGCOwnedProxiedScopeSharedServerOff(cityPath, dir); err != nil {
		return err
	}
	if cityUsesBdStoreContract(cityPath) && currentResolvableManagedDoltPort(cityPath) != "" {
		if err := syncManagedDoltPortMirrors(cityPath); err != nil {
			return fmt.Errorf("sync managed dolt port mirrors after init: %w", err)
		}
		if err := initAndHookDirWaitForScopeReady(context.Background(), dir, cityPath, time.Now().Add(10*time.Second)); err != nil {
			return scopeReadinessError(cityPath, dir, err)
		}
		// Strong post-init validation: confirm the canonical database
		// actually exists on the running Dolt server. The scope-ready
		// check above pings via the bead store, which has historically
		// returned ok against a server that knows the database name in
		// metadata but doesn't have it in its catalog (gascity-3
		// reproducer where bd init's CREATE DATABASE was silently
		// swallowed and the city's hq was never created). An explicit
		// SHOW DATABASES check fails fast at the actual init step
		// instead of leaking the failure to a downstream "database not
		// found" at gc session attach time.
		if err := verifyManagedDoltDatabaseExistsAfterInit(cityPath, dir, doltDatabase); err != nil {
			return fmt.Errorf("verifying canonical scope database after init: %w", err)
		}
	}
	// Non-fatal: hooks are convenience (event forwarding), not critical.
	if err := installBeadHooks(dir, cityPath); err != nil {
		return fmt.Errorf("install hooks at %s: %w", dir, err)
	}
	return nil
}

// scopeSkipsManagedDoltForInit reports whether this scope owns a complete
// storage binding — its own or, when it inherits, the city's — so callers
// avoid managed-Dolt setup for a store gc does not serve.
func scopeSkipsManagedDoltForInit(cityPath, dir string) (bool, error) {
	path := scopeMetadataJSONPath(dir)
	if completeBinding, err := scopeHasCompleteStorageBinding(path); err != nil {
		return false, err
	} else if completeBinding {
		return true, nil
	}
	if !cityUsesBdStoreContract(cityPath) {
		return false, nil
	}
	// The opaque storage binding above is not the only way a scope names a
	// store gc does not serve. bd's own direct-external shape records the
	// server in the legacy dolt_server_host/dolt_server_port keys, and the
	// ownership classifier cannot see it: the journal is runtime state under
	// `.gc/`, so a clone or a regenerated runtime dir leaves a bd-owned scope
	// looking legacy-managed. Canonicalising it stamps gc's endpoint origin
	// over bd's template, which is exactly the marker that stops the resolver
	// from ever consulting the binding again — the scope is then re-homed onto
	// an empty gc-managed store with no verb that repairs it.
	if bdOwnedDirect, err := scopeIsBdOwnedDirectExternal(cityPath, dir); err != nil {
		return false, err
	} else if bdOwnedDirect {
		return true, nil
	}
	state, ok, err := contract.LoadMetadataState(fsys.OSFS{}, path)
	if err != nil {
		if allowLegacyDoltMetadataRepair(fsys.OSFS{}, path, err) {
			return false, nil
		}
		return false, err
	}
	if ok && state.Backend == "dolt" {
		return false, nil
	}
	if !samePath(cityPath, dir) {
		// A scope carrying no metadata of its own has not chosen a backend, so
		// it inherits the city's — a fact decidable from the city alone. The
		// authoritative-scope-config path below cannot answer for it: `gc rig
		// add` writes the rig's .beads/config.yaml only after this gate runs,
		// so on a fresh rig directory the resolve finds nothing authoritative
		// and every new rig on a city bound to someone else's store fell
		// through to managed Dolt — where the add died reaching a Dolt server
		// that does not exist (gas-4cu).
		//
		// This decides dispatch only. The rig is deliberately left unpinned:
		// an inherited scope resolves the city's binding on each use rather
		// than carrying a copy that would go stale when the city moves.
		if !ok && !scopeHasOwnConfigYAML(dir) {
			return scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
		}
		resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, dir, "")
		if err != nil {
			return false, err
		}
		if resolved.Kind == contract.ScopeConfigAuthoritative && resolved.State.EndpointOrigin == contract.EndpointOriginInheritedCity {
			if completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath)); err != nil {
				return false, err
			} else if completeBinding {
				return true, nil
			}
		}
	}
	return false, nil
}

// scopeHasOwnConfigYAML reports whether the scope has written its own
// .beads/config.yaml. A fresh `gc rig add` has not — it writes that file only
// after this gate runs — so the inheritance shortcut stays scoped to a
// directory with no config of its own, and a scope that DOES carry one still
// goes through ResolveScopeConfigState's endpoint-origin validation.
func scopeHasOwnConfigYAML(dir string) bool {
	_, err := fsys.OSFS{}.Stat(filepath.Join(dir, ".beads", "config.yaml"))
	return err == nil
}

// scopeHasCompleteStorageBinding recognizes the opaque workspace binding
// before legacy metadata parsing. Only all three non-empty fields authorize
// this dispatch; absent fields remain ordinary legacy metadata and partial
// fields fail closed. A scope whose metadata names a backend the linked beads
// library registered as an extension (contract.IsLibraryExtensionBackend) and
// carries no storage fields is the same opaque binding by another shape.
func scopeHasCompleteStorageBinding(path string) (bool, error) {
	data, err := fsys.OSFS{}.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read beads storage binding %s: %w", path, err)
	}

	var presence struct {
		StorageEndpoint json.RawMessage `json:"storage_endpoint"`
		StorageDatabase json.RawMessage `json:"storage_database"`
	}
	if err := json.Unmarshal(data, &presence); err != nil {
		// This is a dispatch probe, not the metadata parser. Preserve the
		// established LoadMetadataState error surface for malformed metadata.
		return false, nil
	}
	if len(presence.StorageEndpoint) == 0 && len(presence.StorageDatabase) == 0 {
		// A backend the linked beads library registered as an extension keeps
		// its target beside metadata.json rather than in it, and is just as
		// opaque to gc: the library opens it and bd reads its own credentials.
		var named struct {
			Backend string `json:"backend"`
		}
		if err := json.Unmarshal(data, &named); err != nil {
			return false, fmt.Errorf("parse beads storage binding %s: %w", path, err)
		}
		return contract.IsLibraryExtensionBackend(strings.TrimSpace(named.Backend)), nil
	}

	var binding struct {
		Backend         string `json:"backend"`
		StorageEndpoint string `json:"storage_endpoint"`
		StorageDatabase string `json:"storage_database"`
	}
	if err := json.Unmarshal(data, &binding); err != nil {
		return false, fmt.Errorf("parse beads storage binding %s: %w", path, err)
	}
	if strings.TrimSpace(binding.Backend) != "" &&
		strings.TrimSpace(binding.StorageEndpoint) != "" &&
		strings.TrimSpace(binding.StorageDatabase) != "" {
		return true, nil
	}
	return false, fmt.Errorf("partial beads storage binding %s: backend, storage_endpoint, and storage_database must all be non-empty", path)
}

// allowLegacyDoltMetadataRepair reports whether a metadata rejection may be
// repaired in place rather than surfaced. It admits exactly one shape:
// backend="legacy", the marker a pre-registry gc wrote, which names no backend
// this build can serve and no backend anything else can either.
//
// It is deliberately not a general "unknown backend" escape hatch. Every
// caller probes for a complete storage binding first, so a scope served by a
// backend gc does not implement never reaches here; a name that is neither is
// an operator-facing refusal, not something to silently rewrite to dolt.
func allowLegacyDoltMetadataRepair(fs fsys.FS, path string, err error) bool {
	var parseErr *contract.MetadataParseError
	if !errors.As(err, &parseErr) {
		return false
	}
	data, readErr := fs.ReadFile(path)
	if readErr != nil {
		return false
	}
	var raw struct {
		Backend string `json:"backend"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(raw.Backend), "legacy")
}

// verifyManagedDoltDatabaseExistsAfterInit confirms the named database is
// present in the running managed Dolt server's catalog. Used as a post-init
// guardrail to catch the silent-init failure mode where bd init reports
// success but the database was never actually created. Returns nil when
// the database is found, or an actionable error otherwise.
//
// The function is a no-op (returns nil) when the city does not use the bd
// store contract or when no managed Dolt port is resolvable — the caller
// already gates on those conditions, but we double-check defensively so
// the helper is safe to call from new sites without re-checking.
var verifyManagedDoltDatabaseExistsAfterInit = func(cityPath, dir, dbName string) error {
	if !cityUsesBdStoreContract(cityPath) {
		return nil
	}
	if isExternalDolt(cityPath) {
		// External/hosted dolt endpoint (e.g. a per-tenant beads-gateway): the
		// managed-local catalog is irrelevant, and the gateway denies the
		// SHOW DATABASES catalog listing this guard relies on (it scopes each
		// connection to its own provisioner-created project DB). Reachability of
		// that DB is already proven by bd init's own connection.
		return nil
	}
	port := currentResolvableManagedDoltPort(cityPath)
	if port == "" {
		return nil
	}
	dbName = strings.TrimSpace(dbName)
	if dbName == "" {
		return nil
	}
	if isLegacyManagedDoltProbeDatabase(dbName) {
		// Startup normalization preserves this one legacy reserved database
		// when existing metadata already uses it as the real bead store.
		return nil
	}

	dbs, err := managedDoltListUserDatabasesAfterInit(port)
	if err != nil {
		return err
	}
	for _, d := range dbs {
		if strings.EqualFold(d, dbName) {
			return nil
		}
	}
	return fmt.Errorf("database %q not found in managed Dolt server catalog after init for scope %s (server-visible: %v); bd init reported success but the database was never created — usually means CREATE DATABASE was swallowed (see gc-beads-bd.sh)", dbName, dir, dbs)
}

var managedDoltListUserDatabasesAfterInit = func(port string) ([]string, error) {
	host, user := managedDoltConnectHost(""), "root"
	// Pooled handle owned by internal/doltpool; do not Close.
	db, err := managedDoltOpenDB(host, port, user)
	if err != nil {
		return nil, fmt.Errorf("connect to managed Dolt at %s:%s: %w", host, port, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire connection to managed Dolt: %w", err)
	}
	defer conn.Close() //nolint:errcheck

	dbs, err := managedDoltSelectUserDatabasesFromConn(ctx, conn)
	if err != nil {
		return nil, fmt.Errorf("list databases on managed Dolt: %w", err)
	}
	return dbs, nil
}

func shouldRetryExecBdInit(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "bd schema not visible")
}

func isBdAlreadyInitializedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already initialized") || strings.Contains(msg, "already exists")
}

// resolveRigPaths resolves relative rig paths to absolute (relative to
// cityPath). Mutates rigs in place. Must be called after loading city config
// and before any access to rigs[i].Path for filesystem operations. Required
// call sites include: doRigList, doRigAdd, doRigRemove, doRigDefault,
// cmd_start, cmd_hook, cmd_sling, dispatch_runtime, city_runtime,
// cmd_supervisor, cmd_convoy_dispatch.
func resolveRigPaths(cityPath string, rigs []config.Rig) {
	for i := range rigs {
		if strings.TrimSpace(rigs[i].Path) == "" {
			continue
		}
		if !filepath.IsAbs(rigs[i].Path) {
			rigs[i].Path = filepath.Join(cityPath, rigs[i].Path)
		}
	}
}

// ── Low-level provider operations ────────────────────────────────────────
//
// These are the building blocks. Prefer the consolidated functions above
// for new call sites. These remain exported for tests that need to verify
// individual operations.

// ensureBeadsProvider starts the bead store's backing service if needed.
// For exec providers, fires "start". For file providers, always available.
// Acquires a per-city semaphore to prevent concurrent start operations
// from causing spawn storms.
func runProviderOwnedLifecycleOp(cityPath, op string) error {
	return runProviderOwnedLifecycleOpContext(context.Background(), cityPath, op)
}

func runProviderOwnedLifecycleOpContext(parent context.Context, cityPath, op string) error {
	return runProviderOwnedScopeLifecycleOpContext(parent, cityPath, cityPath, op)
}

func runProviderOwnedScopeLifecycleOpContext(parent context.Context, cityPath, scopeRoot, op string) error {
	return runProviderOwnedScopeLifecycleOpGuarded(parent, cityPath, scopeRoot, op, nil)
}

// runProviderOwnedScopeLifecycleOpGuarded is runProviderOwnedScopeLifecycleOpContext
// with a precondition checked while the per-city lifecycle slot is HELD, after
// any wait for it and before the provider script runs. A non-nil error from it
// is returned as-is and nothing is run.
//
// It exists for a verb aimed at a particular state that may change while this
// one queues: the proxied admission recover, whose target generation the
// health loop's own recover of the same zombie may have replaced with a
// healthy proxy by the time the slot is granted (round4 review F3), and the
// controller's stop of a suspended scope, which a resume may have reached by
// then (stopStillSuspendedScope).
func runProviderOwnedScopeLifecycleOpGuarded(parent context.Context, cityPath, scopeRoot, op string, precondition func() error) error {
	provider := beadsProvider(cityPath)
	if !strings.HasPrefix(provider, "exec:") {
		return fmt.Errorf("provider-owned scope requires an exec beads provider")
	}
	if !providerOwnedOpRetires(op) {
		// Refuse before the semaphore and before any bd invocation so the
		// refusal cannot leave a half-created store behind.
		if err := validateProviderOwnedProxiedScopeStore(cityPath, scopeRoot); err != nil {
			return err
		}
	}
	entry, _, err := providerScopeOwnership(cityPath, scopeRoot)
	if err != nil {
		return err
	}
	proxied, err := providerOwnedScopeIsProxied(scopeRoot, entry)
	if err != nil {
		return err
	}
	timeout := providerOwnedOpTimeout(op, proxied)
	release, err := acquireProviderSemaphoreForOpTimeout(parent, cityPath, timeout)
	if err != nil {
		return err
	}
	defer release()
	if precondition != nil {
		if err := precondition(); err != nil {
			return err
		}
	}
	env, err := providerLifecycleProcessEnvForScopeInitWithError(cityPath, scopeRoot, provider)
	if err != nil {
		return err
	}
	// Transport and target selectors are one-shot init input. A ready or
	// transferred scope must derive its topology from bd's persisted binding,
	// never from an ambient process environment left by another city.
	for _, key := range []string{"GC_BEADS_TRANSPORT", "GC_BEADS_TARGET", "BEADS_DOLT_PROXIED_SERVER"} {
		env = removeEnvKey(env, key)
	}
	if entry.State == providerScopeInitializing {
		env = overlayEnvEntries(env, map[string]string{
			"GC_BEADS_TRANSPORT": entry.Intent.Transport,
			"GC_BEADS_TARGET":    entry.Intent.Target,
		})
		if entry.Intent.Transport == "proxied" {
			env = overlayEnvEntries(env, map[string]string{"BEADS_DOLT_PROXIED_SERVER": "1"})
		}
	}
	env = overlayEnvEntries(env, map[string]string{
		"BEADS_DIR":               filepath.Join(scopeRoot, ".beads"),
		"GC_BEADS_PROVIDER_OWNED": "1",
	})
	// bd's own schema message stays as bd wrote it: a refusal gets the
	// scope's remediation appended, and a warning on a run that succeeded
	// (bd's read-only `bd ping` reads through a pending migration) is kept
	// for the notices gc start, the boot lifecycle, gc reload and gc doctor
	// print. So is a refusal: the boot lifecycle leaves a rig bd refuses
	// unserved and starts the city, so its record is what names that rig
	// there (#10456).
	stderr, err := runProviderOwnedOpStrictOutput(parent, timeout, strings.TrimPrefix(provider, "exec:"), env, op)
	if err != nil {
		noteBdSchemaRefusal(cityPath, scopeRoot, liveBdSchemaDeps.binary(cityPath, scopeRoot), stderr)
		return withBdSchemaRefusalRemediation(cityPath, scopeRoot, err)
	}
	noteBdSchemaOutput(cityPath, scopeRoot, liveBdSchemaDeps.binary(cityPath, scopeRoot), op, stderr)
	return nil
}

func runProviderOwnedScopesLifecycleOp(cityPath, op string) error {
	return runProviderOwnedScopesLifecycleOpContext(context.Background(), cityPath, op)
}

func runProviderOwnedScopesLifecycleOpContext(parent context.Context, cityPath, op string) error {
	_, err := runProviderOwnedScopesLifecycleOpReportingFailures(parent, cityPath, op)
	return err
}

// runProviderOwnedScopesLifecycleOpReportingFailures runs op across the city's
// provider-owned scopes and additionally reports which scope roots failed.
//
// Recovery needs the set, not just the verdict. `recover` is `bd dolt stop`
// followed by `bd ping`: issued to a scope whose health passed it retires a
// working proxy child and its dolt sql-server under live agents, so a single
// flaky rig must not cycle the city's Dolt and every other rig's.
func runProviderOwnedScopesLifecycleOpReportingFailures(parent context.Context, cityPath, op string) ([]string, error) {
	scopes, err := providerOwnedLifecycleScopeRoots(cityPath, op)
	if err != nil {
		return nil, err
	}
	everyScope := providerOwnedOpVisitsEveryScope(op)
	fan := providerFanOutFor(parent, op)
	var failures []error
	var failed, notProbed []string
	for _, scopeRoot := range fan.rotate(scopes) {
		visit, err := visitProviderOwnedScope(parent, cityPath, scopeRoot, op, fan)
		if visit == scopeDeferred {
			notProbed = append(notProbed, scopeRoot)
			continue
		}
		if visit == scopeSkipped || err == nil {
			continue
		}
		failed = append(failed, scopeRoot)
		err = fmt.Errorf("provider-owned scope %q %s: %w", scopeRoot, op, err)
		if !everyScope {
			return failed, err
		}
		failures = append(failures, err)
	}
	if err := fan.recordSweep(notProbed); err != nil {
		failures = append(failures, err)
	}
	return failed, errors.Join(failures...)
}

// runProviderOwnedScopeRootsLifecycleOp runs op against exactly the given scope
// roots, joining every failure rather than stopping at the first: these are the
// scopes already known to be unhealthy, and one that cannot be recovered must
// not hide the outcome of the others.
func runProviderOwnedScopeRootsLifecycleOp(parent context.Context, cityPath string, scopeRoots []string, op string) error {
	var failures []error
	for _, scopeRoot := range scopeRoots {
		if err := runProviderOwnedScopeLifecycleOpContext(parent, cityPath, scopeRoot, op); err != nil {
			failures = append(failures, fmt.Errorf("provider-owned scope %q %s: %w", scopeRoot, op, err))
		}
	}
	return errors.Join(failures...)
}

// recoverUnhealthyProviderOwnedScopes recovers only the scopes whose health
// failed, the scope that has waited longest since its last recover first, and
// then re-checks only those that it recovered. Every started
// recover, whether it failed or succeeded, gets its confirming probe. It
// returns the joined error of whatever is still unhealthy, including a scope
// whose recover failed or whose recovery was skipped by its cooldown or the
// call's fan-out budget, and a sweep that left scopes unprobed.
func recoverUnhealthyProviderOwnedScopes(ctx context.Context, cityPath string, unhealthy []string) error {
	fan := providerFanOutFor(ctx, "health")
	started, skips, failures := startProviderOwnedRecovers(ctx, cityPath, unhealthy, fan)
	confirmErr := runProviderOwnedScopeRootsLifecycleOp(ctx, cityPath, started, "health")
	errs := append(append(failures, skips...), confirmErr, fan.incompleteErr())
	return errors.Join(errs...)
}

// hasProviderOwnedRigScope reports whether any non-city scope op would visit
// in this city is provider-owned. The scope set depends on op exactly as
// providerOwnedLifecycleScopeRoots describes: a retiring op also sees rigs
// detached from city.toml and survives a city.toml that will not parse, while
// a starting op sees only configured rigs and refuses to guess past a broken
// config.
func hasProviderOwnedRigScope(cityPath, op string) (bool, error) {
	roots, err := providerOwnedLifecycleScopeRoots(cityPath, op)
	if err != nil {
		return false, err
	}
	for _, root := range roots {
		if samePath(root, cityPath) {
			continue
		}
		owned, err := scopeProviderOwned(cityPath, root)
		if err != nil {
			return false, err
		}
		if owned {
			return true, nil
		}
	}
	return false, nil
}

// runProviderOwnedScopeInit initializes a pending GC-owned scope. Ready and
// explicitly transferred scopes already have durable bd state, so reopening
// their provider is sufficient and must not require erased selector intent.
// The bool reports whether this invocation may commit the pending GC journal.
func runProviderOwnedScopeInit(cityPath, dir, prefix, script string) (bool, error) {
	if err := validateProviderOwnedProxiedScopeStore(cityPath, dir); err != nil {
		return false, err
	}
	entry, owned, err := providerOwnedScopeState(cityPath, dir)
	if err != nil {
		return false, err
	}
	if !owned {
		return false, fmt.Errorf("provider-owned scope %q has no initialization intent", dir)
	}
	if entry.State == providerScopeReady {
		return false, runProviderOwnedScopeLifecycleOpContext(context.Background(), cityPath, dir, "start")
	}
	env, err := providerLifecycleProcessEnvForScopeInitWithError(cityPath, dir, "exec:"+script)
	if err != nil {
		return false, err
	}
	if env, err = withProxiedInitIdleTimeout(env, cityPath, dir, "exec:"+script); err != nil {
		return false, err
	}
	if entry.Intent.Target == "local" {
		// A fresh local provider scope owns its listener. Do not pass legacy
		// GC managed-server coordinates, auto-start policy, or runtime paths to
		// bd: those turn a new owned server into a client of a stale endpoint.
		for _, key := range []string{
			"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD",
			"BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT", "BEADS_DOLT_SERVER_SOCKET",
			"BEADS_DOLT_AUTO_START", "GC_DOLT_DATA_DIR", "GC_DOLT_LOG_FILE",
			"GC_DOLT_STATE_FILE", "GC_DOLT_PID_FILE", "GC_DOLT_LOCK_FILE", "GC_DOLT_CONFIG_FILE",
		} {
			env = removeEnvKey(env, key)
		}
	}
	if entry.Intent.Target == "external" && !samePath(cityPath, dir) {
		overrides, err := inheritedProviderExternalEndpointEnv(cityPath, entry.Intent)
		if err != nil {
			return false, err
		}
		env = overlayEnvEntries(env, overrides)
	}
	if err := validatePendingProviderEndpoint(cityPath, dir, entry.Intent, env); err != nil {
		return false, err
	}
	overrides := map[string]string{
		"BEADS_DIR":               filepath.Join(dir, ".beads"),
		"GC_BEADS_PROVIDER_OWNED": "1",
	}
	if entry.State == providerScopeInitializing {
		overrides["GC_BEADS_TRANSPORT"] = entry.Intent.Transport
		overrides["GC_BEADS_TARGET"] = entry.Intent.Target
	}
	env = overlayEnvEntries(env, overrides)
	if entry.State == providerScopeInitializing && entry.Intent.Transport == "proxied" {
		env = overlayEnvEntries(env, map[string]string{"BEADS_DOLT_PROXIED_SERVER": "1"})
	}
	args := []string{"init", dir, prefix}
	database := ""
	if entry.Intent.Target == "external" && !samePath(cityPath, dir) {
		// A fresh rig must never inherit the city's external database from a
		// caller environment. Its scope identity determines its own database.
		database = canonicalScopeDoltDatabase(cityPath, dir, prefix)
	} else {
		database = selectorExternalInitDatabase(cityPath, dir)
		if database == "" && entry.Intent.Target == "external" {
			database = strings.TrimSpace(os.Getenv(envDoltDatabase))
		}
		if database == "" && entry.Intent.Target == "local" {
			// Provider ownership changes who runs the server, not what the
			// scope is called. Without this bd falls back to naming the
			// database after the bead prefix, so a city initialized through
			// the provider-owned path got "<prefix>" while the legacy path
			// gave it the canonical "hq" — the same city with two different
			// database names depending on how it was created.
			database = canonicalScopeDoltDatabase(cityPath, dir, prefix)
		}
	}
	if database != "" {
		args = append(args, database)
	}
	proxied, err := providerOwnedScopeIsProxied(dir, entry)
	if err != nil {
		return false, err
	}
	stderr, err := runProviderOwnedOpStrictOutput(context.Background(), providerOwnedOpTimeout("init", proxied), script, env, args...)
	if err != nil {
		noteBdSchemaRefusal(cityPath, dir, liveBdSchemaDeps.binary(cityPath, dir), stderr)
		return false, withBdSchemaRefusalRemediation(cityPath, dir, err)
	}
	noteBdSchemaOutput(cityPath, dir, liveBdSchemaDeps.binary(cityPath, dir), "init", stderr)
	return true, nil
}

// inheritedProviderExternalEndpointEnv projects the ready city's durable bd
// binding into a freshly-owned rig. The selector environment is intentionally
// not required here: it belongs only to a city whose first init never
// completed. A rig gets a distinct database from its own scope prefix.
func inheritedProviderExternalEndpointEnv(cityPath string, intent providerScopeIntent) (map[string]string, error) {
	if intent.Transport == "proxied" {
		data, err := os.ReadFile(filepath.Join(cityPath, ".beads", "proxied_server_client_info.json"))
		if err != nil {
			return nil, fmt.Errorf("read city proxied server binding: %w", err)
		}
		var sidecar struct {
			External *struct {
				Host   string `json:"host"`
				Port   int    `json:"port"`
				Socket string `json:"socket"`
			} `json:"external"`
		}
		if err := json.Unmarshal(data, &sidecar); err != nil {
			return nil, fmt.Errorf("parse city proxied server binding: %w", err)
		}
		if sidecar.External == nil {
			return nil, fmt.Errorf("city proxied server binding has no external upstream")
		}
		if socket := strings.TrimSpace(sidecar.External.Socket); socket != "" {
			return map[string]string{"GC_BEADS_PROXY_EXTERNAL_SOCKET": socket}, nil
		}
		if strings.TrimSpace(sidecar.External.Host) == "" || sidecar.External.Port < 1 || sidecar.External.Port > 65535 {
			return nil, fmt.Errorf("city proxied server binding has an invalid external upstream")
		}
		return map[string]string{
			"GC_BEADS_PROXY_EXTERNAL_HOST": strings.TrimSpace(sidecar.External.Host),
			"GC_BEADS_PROXY_EXTERNAL_PORT": strconv.Itoa(sidecar.External.Port),
		}, nil
	}
	state, ok, err := contract.ResolveAuthoritativeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil {
		return nil, fmt.Errorf("read city external binding: %w", err)
	}
	if !ok || state.EndpointOrigin != contract.EndpointOriginCityCanonical {
		// A provider-owned direct city has no gc endpoint keys at all — gc does
		// not canonicalize a scope bd owns — so its upstream lives only in the
		// binding bd persisted. That is the city a fresh rig has to inherit, and
		// without it the rig was initialized against this machine instead.
		binding, bound, bindErr := contract.ReadPersistedServerBinding(fsys.OSFS{}, scopeMetadataJSONPath(cityPath))
		if bindErr != nil {
			return nil, fmt.Errorf("read city beads server binding: %w", bindErr)
		}
		if !bound {
			return nil, fmt.Errorf("city has no durable direct external binding")
		}
		state = binding
	}
	if socket := strings.TrimSpace(state.DoltSocket); socket != "" {
		return map[string]string{"BEADS_DOLT_SERVER_SOCKET": socket}, nil
	}
	if strings.TrimSpace(state.DoltHost) == "" || strings.TrimSpace(state.DoltPort) == "" {
		return nil, fmt.Errorf("city direct external binding has no endpoint")
	}
	host, port := strings.TrimSpace(state.DoltHost), strings.TrimSpace(state.DoltPort)
	return map[string]string{
		"GC_DOLT_HOST": host, "GC_DOLT_PORT": port,
		"BEADS_DOLT_SERVER_HOST": host, "BEADS_DOLT_SERVER_PORT": port,
	}, nil
}

func validatePendingProviderEndpoint(cityPath, scopeRoot string, intent providerScopeIntent, environ []string) error {
	if intent.Target != "external" {
		return nil
	}
	env := runtimeEnvEntriesToMap(environ)
	host, port := env["BEADS_DOLT_SERVER_HOST"], env["BEADS_DOLT_SERVER_PORT"]
	if intent.Transport == "direct" && strings.TrimSpace(env["BEADS_DOLT_SERVER_SOCKET"]) != "" {
		host, port = "socket", "socket"
	} else if intent.Transport == "proxied" {
		if strings.TrimSpace(env["GC_BEADS_PROXY_EXTERNAL_SOCKET"]) != "" {
			host, port = "socket", "socket"
		} else {
			host, port = env["GC_BEADS_PROXY_EXTERNAL_HOST"], env["GC_BEADS_PROXY_EXTERNAL_PORT"]
		}
	}
	if strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return fmt.Errorf("provider-owned external scope is pending initialization but its endpoint is unavailable; rerun gc start with GC_DOLT_HOST, GC_DOLT_PORT, and GC_DOLT_DATABASE set")
	}
	// A new rig inherits a ready city's durable endpoint and receives its own
	// canonical database name below. Only an incomplete city has no durable
	// binding to recover from, so it still requires the one-shot selector or
	// explicit retry environment.
	if samePath(cityPath, scopeRoot) && selectorExternalInitDatabase(cityPath, scopeRoot) == "" && strings.TrimSpace(os.Getenv(envDoltDatabase)) == "" {
		return fmt.Errorf("provider-owned external scope is pending initialization but its database is unavailable; rerun gc start with GC_DOLT_HOST, GC_DOLT_PORT, and GC_DOLT_DATABASE set")
	}
	return nil
}

// providerScriptTraceSource is the `source` every provider-script record
// carries, so a trace consumer can separate the bd calls gc makes in-process
// from the ones it delegates to the exec provider.
const providerScriptTraceSource = "provider-script"

// traceProviderScriptCall records one provider-script invocation in the same
// JSONL trace gc's in-process bd calls use.
//
// Without it the trace is a partial census of its own subject. gc's bd calls go
// through internal/beads and are recorded; the provider script's do not — it is
// a separate process that never writes the trace file — so every `bd ping` the
// lifecycle delegates to the script was invisible to the fork accounting, which
// is exactly the traffic the proxied topology added. The record names the op
// rather than the bd subcommand, because that is the level gc controls: one
// `health` becomes one `bd ping`, and an op that fans out is the thing worth
// seeing.
//
// Best-effort and unconditional in cost: TraceBDCall returns immediately when
// the trace env var is unset.
func traceProviderScriptCall(script, dir string, args []string, start time.Time, err error) {
	record := make([]string, 0, len(args)+1)
	record = append(record, filepath.Base(script))
	record = append(record, args...)

	exitCode := 0
	if err != nil {
		// -1 for a kill, a spawn failure or a context cancellation: the child
		// never reported a status of its own, and reporting 0 for those would
		// make a failed op read as a successful one.
		exitCode = -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	beads.TraceBDCall(providerScriptTraceSource, dir, record, start, exitCode, err)
}

// providerScriptTraceDir reports the city the script was pointed at, read back
// out of the environment gc built for it. The trace's dir field is per-call
// context, and the script runs with no working directory of its own.
func providerScriptTraceDir(environ []string) string {
	for _, entry := range environ {
		if value, ok := strings.CutPrefix(entry, "GC_CITY_PATH="); ok {
			return value
		}
	}
	return ""
}

// runProviderOwnedOpStrict differs from the legacy generic provider runner:
// an exit status of 2 is a provider failure for a scope GC has explicitly
// handed to the provider, never an invitation to fall back to GC lifecycle.
// Where the platform cannot exec the bundled gc-beads-bd script, gc's native
// form of it runs in its place (builtinProviderOwnedOp).
func runProviderOwnedOpStrict(parent context.Context, timeout time.Duration, script string, environ []string, args ...string) error {
	_, err := runProviderOwnedOpStrictOutput(parent, timeout, script, environ, args...)
	return err
}

// runProviderOwnedOpStrictOutput is runProviderOwnedOpStrict that also
// returns what the op wrote to stderr: when it succeeded, for the bd schema
// warnings a read-only bd run prints and carries on past, and when it ran and
// failed, for bd's schema refusal, which the error carries too. An op gc's
// deadline or its caller cut short returns none.
func runProviderOwnedOpStrictOutput(parent context.Context, timeout time.Duration, script string, environ []string, args ...string) (string, error) {
	op := "provider operation"
	if len(args) > 0 {
		op = args[0]
	}
	ctx, cancel := providerLifecycleContext(parent, timeout)
	defer cancel()
	var stderr bytes.Buffer
	var start time.Time
	var err error
	if native := builtinProviderOwnedOp(script, environ); native != nil {
		start = time.Now()
		err = native(ctx, environ, &stderr, args)
	} else {
		cmd := exec.CommandContext(ctx, script, args...)
		cmd.WaitDelay = 2 * time.Second
		prepareProviderOpCommand(cmd)
		cmd.Env = environ
		cmd.Stderr = &stderr
		start = time.Now()
		err = cmd.Run()
	}
	traceProviderScriptCall(script, providerScriptTraceDir(environ), args, start, err)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("provider-owned beads %s: %w", op, ctxErr)
		}
		output := stderr.String()
		msg := strings.TrimSpace(output)
		if msg == "" {
			msg = err.Error()
		}
		text := fmt.Sprintf("provider-owned beads %s: %s", op, msg)
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return output, &providerOpExitError{text: text, exit: exitErr}
		}
		return output, errors.New(text)
	}
	return stderr.String(), nil
}

// providerOpExitError is a provider-owned op whose script RAN and exited
// non-zero before gc's deadline: the text runProviderOwnedOpStrict has always
// returned, now with the child's exit status as its cause instead of dropped.
//
// The proxied lane needs that cause to tell bd's own answer from gc's
// contention (see markProviderReportedFailure). Everything else reads the text
// alone, which is unchanged.
type providerOpExitError struct {
	text string
	exit *exec.ExitError
}

func (e *providerOpExitError) Error() string { return e.text }

func (e *providerOpExitError) Unwrap() error { return e.exit }

func ensureBeadsProvider(cityPath string) error {
	if owned, err := cityScopeProviderOwned(cityPath); err != nil {
		return err
	} else if owned {
		return runProviderOwnedLifecycleOp(cityPath, "start")
	}
	if cityUsesBdStoreContract(cityPath) && gcDoltSkip() {
		return nil
	}
	if scopeUsesProxiedDoltMode(cityPath, cityPath) {
		return nil
	}
	if cityUsesDoltliteBeadsBackend(cityPath) {
		return nil
	}
	if cityUsesBdStoreContract(cityPath) {
		if completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath)); err != nil {
			return err
		} else if completeBinding {
			return nil
		}
	}
	provider := beadsProvider(cityPath)
	if strings.HasPrefix(provider, "exec:") {
		release, err := acquireProviderSemaphoreForOp(cityPath, "start")
		if err != nil {
			return err
		}
		defer release()

		script := strings.TrimPrefix(provider, "exec:")
		managedBDProvider := samePath(script, gcBeadsBdScriptPath(cityPath))
		if managedBDProvider {
			if err := standaloneBdDoltConflictIfPresent(cityPath); err != nil {
				return err
			}
		}
		providerEnv, envErr := providerLifecycleProcessEnvWithError(cityPath, provider)
		if envErr != nil {
			return envErr
		}
		if err := runProviderOpWithEnv(script, providerEnv, "start"); err != nil {
			// Managed bd startup occasionally reports a start error even though
			// the Dolt server is already live. If the follow-up health probe
			// succeeds, prefer the actual server state over the start error.
			if managedBDProvider {
				if healthErr := runProviderOpWithEnv(script, providerEnv, "health"); healthErr == nil {
					if err := publishManagedDoltRuntimeStateIfOwned(cityPath); err != nil {
						return err
					}
					return nil
				}
			}
			return err
		}
		if err := publishManagedDoltRuntimeStateIfOwned(cityPath); err != nil {
			return err
		}
	}
	return nil
}

// shutdownBeadsProvider stops the bead store's backing service.
// Called by gc stop after agents have been terminated.
// For exec providers, fires "stop". For file providers, always available.
//
// For provider-owned scopes this fires `bd dolt stop` per scope, which is
// idempotent on bd v1.3.0-rc.2, so a repeated gc stop is a clean no-op. It
// must remain the LAST teardown step: bd restarts a proxied scope's proxy and
// Dolt child on any read, so a reader that outlives this call undoes it.
//
// For that reason it first stops the city's nudge pollers, the long-lived
// readers the city itself spawns (#6857), and then stops the store even if a
// poller could not be stopped.
func shutdownBeadsProvider(cityPath string) error {
	pollersErr := stopCityNudgePollers(cityPath)
	storeErr := stopBeadsProviderBackend(cityPath)
	if pollersErr == nil {
		return storeErr
	}
	return errors.Join(fmt.Errorf("stopping nudge pollers: %w", pollersErr), storeErr)
}

// stopBeadsProviderBackend stops the bead store's backing service. See
// shutdownBeadsProvider, its only caller.
func stopBeadsProviderBackend(cityPath string) error {
	if owned, err := cityScopeProviderOwned(cityPath); err != nil {
		return err
	} else if owned {
		return runProviderOwnedScopesLifecycleOp(cityPath, "stop")
	}
	if ownedRig, err := hasProviderOwnedRigScope(cityPath, "stop"); err != nil {
		return err
	} else if ownedRig {
		if err := runProviderOwnedScopesLifecycleOp(cityPath, "stop"); err != nil {
			return err
		}
	}
	if cityUsesBdStoreContract(cityPath) && gcDoltSkip() {
		return clearManagedDoltRuntimeStateUnlessBound(cityPath)
	}
	if scopeUsesProxiedDoltMode(cityPath, cityPath) {
		return clearManagedDoltRuntimeStateUnlessBound(cityPath)
	}
	if cityUsesDoltliteBeadsBackend(cityPath) {
		return clearManagedDoltRuntimeStateUnlessBound(cityPath)
	}
	provider := beadsProvider(cityPath)
	if strings.HasPrefix(provider, "exec:") {
		if providerUsesBdStoreContract(provider) {
			owned, err := managedDoltLifecycleOwned(cityPath)
			if err != nil {
				return err
			}
			if !owned {
				return clearManagedDoltRuntimeStateUnlessBound(cityPath)
			}
		}
		script := strings.TrimPrefix(provider, "exec:")
		providerEnv, err := providerLifecycleProcessEnvWithError(cityPath, provider)
		if err != nil {
			return err
		}
		if err := runProviderOpWithEnv(script, providerEnv, "stop"); err != nil {
			return err
		}
		if err := clearManagedDoltRuntimeStateIfOwned(cityPath); err != nil {
			return err
		}
	}
	return nil
}

// initBeadsForDir initializes bead store infrastructure in a directory.
// Idempotent — skips if already initialized. Callers should use
// initAndHookDir instead to ensure hooks are installed afterward.
//
// Every load-bearing exec path that invokes bd init locally ensures
// BEADS_DIR=<dir>/.beads. bd init creates a .git/ as a side effect when
// BEADS_DIR is unset (upstream gastownhall/beads cmd/bd/init.go), so generic
// exec providers get the scope's bead directory in the subprocess env and
// providers that run bd init elsewhere (for example gc-beads-k8s inside the
// pod) must set it in their own wrapper before invoking bd init.
func initBeadsForDir(cityPath, dir, prefix, doltDatabase string) error {
	return initBeadsForDirWithExecutor(cityPath, dir, prefix, doltDatabase, runProviderOpWithEnv)
}

type providerOpExecutor func(script string, environ []string, args ...string) error

// finalizeCanonicalBdScopeInitForProvider isolates the real store-readiness
// proof from the operation coordinator. Recording-executor tests exercise
// retry and recovery ordering without owning a real Dolt process.
var finalizeCanonicalBdScopeInitForProvider = finalizeCanonicalBdScopeInit

func initBeadsForDirWithExecutor(cityPath, dir, prefix, doltDatabase string, execute providerOpExecutor) error {
	if cityUsesBdStoreContract(cityPath) && gcDoltSkip() {
		if err := seedDeferredManagedBeadsErr(cityPath, dir, prefix, doltDatabase); err != nil {
			return err
		}
		return nil
	}
	provider := beadsProvider(cityPath)
	if provider == "file" {
		return initFileStoreForDir(cityPath, dir)
	}
	if strings.HasPrefix(provider, "exec:") {
		args := []string{"init", dir, prefix}
		if strings.TrimSpace(doltDatabase) != "" {
			args = append(args, doltDatabase)
		}
		script := strings.TrimPrefix(provider, "exec:")
		if execProviderUsesCanonicalBdScopeFiles(provider) && scopeInitUsesProxiedDoltMode(cityPath, dir) {
			// Callers may invoke initBeadsForDir directly without the
			// initAndHookDir wrapper that normally supplies the canonical
			// database name. Resolve the same fallback here so proxied and
			// direct canonical providers receive identical init arguments.
			canonicalDoltDatabase := strings.TrimSpace(doltDatabase)
			if canonicalDoltDatabase == "" {
				canonicalDoltDatabase = canonicalScopeDoltDatabase(cityPath, dir, prefix)
			}
			baseEnv, err := providerLifecycleProcessEnvForScopeInitWithError(cityPath, dir, provider)
			if err != nil {
				return err
			}
			if baseEnv, err = withProxiedInitIdleTimeout(baseEnv, cityPath, dir, provider); err != nil {
				return err
			}
			env := overlayEnvEntries(baseEnv, map[string]string{
				"BEADS_DIR":                 filepath.Join(dir, ".beads"),
				"BEADS_DOLT_PROXIED_SERVER": "1",
			})
			args = []string{"init", dir, prefix}
			if canonicalDoltDatabase != "" {
				args = append(args, canonicalDoltDatabase)
			}
			if err := execute(script, env, args...); err != nil {
				if isBdAlreadyInitializedError(err) {
					return finalizeCanonicalBdScopeInit(cityPath, dir, prefix, doltDatabase)
				}
				return err
			}
			return finalizeCanonicalBdScopeInit(cityPath, dir, prefix, doltDatabase)
		}
		if execProviderUsesCanonicalBdScopeFiles(provider) && cityUsesDoltliteBeadsBackend(cityPath) {
			env, err := providerLifecycleProcessEnvWithError(cityPath, provider)
			if err != nil {
				return err
			}
			if err := execute(script, env, args...); err != nil {
				if isBdAlreadyInitializedError(err) {
					return nil
				}
				return err
			}
			return nil
		}
		if execProviderUsesCanonicalBdScopeFiles(provider) && !execProviderNeedsScopedDoltInit(provider) {
			baseEnv, err := providerLifecycleProcessEnvForScopeInitWithError(cityPath, dir, provider)
			if err != nil {
				return err
			}
			if baseEnv, err = withProxiedInitIdleTimeout(baseEnv, cityPath, dir, provider); err != nil {
				return err
			}
			overrides := map[string]string{
				"BEADS_DIR": filepath.Join(dir, ".beads"),
			}
			canonicalDoltDatabase := strings.TrimSpace(doltDatabase)
			if canonicalDoltDatabase == "" {
				canonicalDoltDatabase = canonicalScopeDoltDatabase(cityPath, dir, prefix)
			}
			if strings.TrimSpace(canonicalDoltDatabase) != "" {
				args = []string{"init", dir, prefix, canonicalDoltDatabase}
			}
			if strings.TrimSpace(cityPath) != "" {
				overrides["GC_PACK_STATE_DIR"] = citylayout.PackStateDir(cityPath, "dolt")
				if err := applyCanonicalScopeInitDoltEnv(overrides, cityPath, dir); err != nil {
					return err
				}
			}
			env := overlayEnvEntries(baseEnv, overrides)
			if err := execute(script, env, args...); err != nil {
				if isBdAlreadyInitializedError(err) {
					return finalizeCanonicalBdScopeInitForProvider(cityPath, dir, prefix, canonicalDoltDatabase)
				}
				reinit := func() error { return execute(script, env, args...) }
				if shouldRetryExecBdInit(err) {
					for attempt := 0; attempt < 3; attempt++ {
						time.Sleep(time.Second)
						retryErr := reinit()
						if retryErr == nil {
							return finalizeCanonicalBdScopeInitForProvider(cityPath, dir, prefix, canonicalDoltDatabase)
						}
						err = retryErr
						if !shouldRetryExecBdInit(retryErr) {
							break
						}
					}
				}
				// beads refuses to migrate tables with an uncommitted working
				// set and prescribes a remedy that hits the same refusal. We
				// created this database, so clear it here instead of handing
				// the operator that circular advice.
				if isBdInitDirtyTablesError(err) {
					if recoverErr := recoverBdInitFromDirtyTables(cityPath, canonicalDoltDatabase, err, reinit); recoverErr != nil {
						// A re-init that reports the scope is already
						// initialized succeeded, exactly as it does on the
						// first attempt above.
						if !isBdAlreadyInitializedError(recoverErr) {
							return recoverErr
						}
					}
					return finalizeCanonicalBdScopeInitForProvider(cityPath, dir, prefix, canonicalDoltDatabase)
				}
				return err
			}
			return finalizeCanonicalBdScopeInitForProvider(cityPath, dir, prefix, canonicalDoltDatabase)
		}
		if !execProviderNeedsScopedDoltInit(provider) {
			baseEnv, err := cityRuntimeProcessEnvWithError(cityPath)
			if err != nil {
				return err
			}
			if strings.TrimSpace(cityPath) == "" {
				baseEnv = providerInitBaseEnvWithoutCity()
			}
			env := overlayEnvEntries(baseEnv, map[string]string{
				"BEADS_DIR": filepath.Join(dir, ".beads"),
			})
			if err := execute(script, env, args...); err != nil {
				if shouldRetryExecBdInit(err) {
					for attempt := 0; attempt < 3; attempt++ {
						time.Sleep(time.Second)
						retryErr := execute(script, env, args...)
						if retryErr == nil {
							return nil
						}
						if !shouldRetryExecBdInit(retryErr) {
							return retryErr
						}
						err = retryErr
					}
				}
				return err
			}
			return nil
		}
		target, err := resolveConfiguredExecStoreTarget(cityPath, dir)
		if err != nil {
			return err
		}
		providerEnv, err := gcExecLifecycleInitProcessEnv(cityPath, target, provider)
		if err != nil {
			return err
		}
		return execute(script, providerEnv, args...)
	}
	if shouldInitDefaultRigBdStore(cityPath, dir, provider) {
		return initDefaultRigBdStore(cityPath, dir, prefix, doltDatabase)
	}
	return nil
}

func shouldInitDefaultRigBdStore(cityPath, dir, provider string) bool {
	if strings.TrimSpace(cityPath) == "" || strings.TrimSpace(dir) == "" {
		return false
	}
	if samePath(resolveStoreScopeRoot(cityPath, dir), resolveStoreScopeRoot(cityPath, cityPath)) {
		return false
	}
	provider = strings.TrimSpace(provider)
	return provider != "" && provider != "file" && !strings.HasPrefix(provider, "exec:") && !providerUsesBdStoreContract(provider)
}

// scopeInitUsesProxiedDoltMode reports whether an initializer is creating this
// scope's store through bd's proxied path: the scope's own classification when
// it has one, otherwise the city's unless the scope overrides the city backend.
// It is the single statement of that decision, so the argv bd is handed and the
// dolt_mode gc records for the store bd just created cannot disagree.
func scopeInitUsesProxiedDoltMode(cityPath, dir string) bool {
	return scopeUsesProxiedDoltMode(cityPath, dir) ||
		(!scopeOverridesCityBackend(cityPath, dir) && scopeUsesProxiedDoltMode(cityPath, cityPath))
}

// postInitScopeDoltMode reports the dolt_mode to record for a scope whose store
// was just initialized. It is preInitScopeDoltMode's counterpart and rests on
// the same rule: the marker must be a true statement about the store that now
// exists. A proxied marker over a store bd created with `--server` is the trap
// preInitScopeDoltMode documents, reached from the other side — that marker is
// itself what makes a scope provider-owned, and every later lifecycle op then
// demands a proxy nobody ever started.
//
// The question is settled by the city's provider rather than by re-reading the
// scope: on a city that is not bd-contract the proxied path is unavailable end
// to end, so initDefaultRigBdStore created this store with `--server`. Every
// other scope keeps the fresh proxied default — including one whose provider
// just wrote metadata naming some other backend, which this same pass is in the
// middle of canonicalising.
func postInitScopeDoltMode(cityPath string) string {
	if !providerUsesBdStoreContract(beadsProvider(cityPath)) {
		return "server"
	}
	return defaultFreshScopeDoltMode
}

func initDefaultRigBdStore(cityPath, dir, prefix, doltDatabase string) error {
	canonicalDoltDatabase := strings.TrimSpace(doltDatabase)
	if canonicalDoltDatabase == "" {
		canonicalDoltDatabase = canonicalScopeDoltDatabase(cityPath, dir, prefix)
	}
	env := map[string]string{
		"BEADS_DIR": filepath.Join(dir, ".beads"),
		// A gc store never adopts a Dolt remote derived from git origin, and a
		// rig is often a clone of a project whose origin has Dolt history:
		// bd 1.5 refuses that non-interactive init without consent. The
		// variable, not --no-adopt, because bd 1.4.x init has no such flag
		// and ignores the variable. Only this init gets it; bd dolt push and
		// bd sync read it too.
		"BD_NO_REMOTE_ADOPT": "1",
	}
	if err := pinBdGCEnvironment(env); err != nil {
		return err
	}
	applyExportSuppressionEnv(env)
	args := []string{"init", "-p", prefix, "--skip-hooks"}
	if scopeInitUsesProxiedDoltMode(cityPath, dir) {
		env["BEADS_DOLT_PROXIED_SERVER"] = "1"
		// bd init under a user-level dolt.shared-server: true would root the
		// new proxy in ~/.beads/shared-server and persist that choice into the
		// scope's config.yaml. See applyProxiedSharedServerOptOut.
		applyProxiedSharedServerOptOut(env)
		// The idle timeout is always passed explicitly: left out, bd retires
		// the proxy and its Dolt child after its own 30s default, and it is
		// also what makes bd write the client-info sidecar the lifecycle reads
		// to find the proxy root. The value is the configured one
		// ([beads] proxied_idle_timeout, the rig override, or the env).
		idle, err := resolveScopeProxiedIdleTimeout(cityPath, dir, os.Stderr)
		if err != nil {
			return err
		}
		args = append(args[:1], "--proxied-server", "--proxied-server-idle-timeout", idle.BdFlagValue(), "-p", prefix, "--skip-hooks")
	} else {
		args = append(args[:1], "--server", "-p", prefix, "--skip-hooks")
	}
	if canonicalDoltDatabase != "" {
		args = append(args, "--database", canonicalDoltDatabase)
	}
	if _, err := beads.ExecCommandRunnerWithEnv(env)(dir, "bd", args...); err != nil {
		if isBdAlreadyInitializedError(err) {
			return finalizeCanonicalBdScopeInit(cityPath, dir, prefix, canonicalDoltDatabase)
		}
		return fmt.Errorf("bd init: %w", err)
	}
	return finalizeCanonicalBdScopeInit(cityPath, dir, prefix, canonicalDoltDatabase)
}

func finalizeCanonicalBdScopeInit(cityPath, dir, prefix, doltDatabase string) error {
	// This is where `gc init` and `gc rig add` commit a scope's canonical
	// binding, so it is where an in-process projection of the OLD topology
	// stops being true — including a city rebuilt at a path this process has
	// already read. Deferred because every exit path below may already have
	// rewritten config.yaml or metadata.json.
	defer forgetProxiedScopeRuntimeEnv(cityPath)
	if state, ok, err := forcedScopeDoltConfigStateForInit(cityPath, dir, prefix); err != nil {
		return err
	} else if ok {
		if err := ensureCanonicalScopeConfigState(fsys.OSFS{}, dir, state); err != nil {
			return err
		}
	}
	if strings.TrimSpace(doltDatabase) == "" {
		doltDatabase = defaultScopeDoltDatabase(cityPath, dir, prefix)
	}
	freshDoltMode := postInitScopeDoltMode(cityPath)
	if isReservedManagedDoltDatabase(doltDatabase) {
		if err := ensureCanonicalScopeMetadataForInit(fsys.OSFS{}, dir, doltDatabase, freshDoltMode); err != nil {
			return err
		}
	} else if err := enforceCanonicalScopeMetadataForInit(fsys.OSFS{}, dir, doltDatabase, freshDoltMode); err != nil {
		return err
	}
	// In proxied-server mode bd init owns the UOW, proxy, and child Dolt
	// lifecycle. Do not reopen through Gas City's native/factory path here:
	// that path can run direct SQL preflight and would either fail before the
	// proxy is ready or accidentally create a second managed server.
	if scopeInitUsesProxiedDoltMode(cityPath, dir) {
		return ensureGCOwnedProxiedScopeSharedServerOff(cityPath, dir)
	}
	store, err := openStoreAtForCity(dir, cityPath)
	if err != nil {
		return err
	}
	return verifyCanonicalBdScopeStoreReady(store, time.Sleep)
}

func verifyCanonicalBdScopeStoreReady(store beads.Store, sleep func(time.Duration)) error {
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		_, err := store.List(beads.ListQuery{AllowScan: true, Limit: 1})
		if err == nil {
			return nil
		}
		lastErr = err
		sleep(500 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("store verification failed")
	}
	return lastErr
}

//nolint:unparam // error slot preserves the resolver-shaped contract
func forcedScopeDoltConfigStateForInit(cityPath, dir, prefix string) (contract.ConfigState, bool, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(prefix) == "" {
		return contract.ConfigState{}, false, nil
	}
	cityPath = normalizePathForCompare(cityPath)
	cityDolt := config.DoltConfig{}
	if cfg, err := loadCityConfig(cityPath, io.Discard); err == nil {
		resolveRigPaths(cityPath, cfg.Rigs)
		cityPrefix := config.EffectiveHQPrefix(cfg)
		cityState, _, err := resolveDesiredCityEndpointState(cityPath, cfg.Dolt, cityPrefix)
		if err != nil {
			// Provider init may leave a temporary or malformed endpoint file
			// behind. The finalizer owns canonicalization of that output, so
			// fall back to the configured desired state; valid authoritative
			// state was already returned above and remains preserved.
			cityState = desiredCityDoltConfigState(cityPath, cfg.Dolt, cityPrefix)
		}
		if samePath(cityPath, dir) {
			cityState.IssuePrefix = prefix
			return cityState, true, nil
		}
		for i := range cfg.Rigs {
			if samePath(cfg.Rigs[i].Path, dir) {
				rig := cfg.Rigs[i]
				rig.Prefix = prefix
				return desiredRigDoltConfigState(cityPath, rig, cityState), true, nil
			}
		}
		return desiredRigDoltConfigState(cityPath, config.Rig{Name: filepath.Base(dir), Path: dir, Prefix: prefix}, cityState), true, nil
	}
	if loaded, ok := cityDoltConfigs.Load(cityPath); ok {
		if cfg, ok := loaded.(config.DoltConfig); ok {
			cityDolt = cfg
		}
	}
	cityState, _, err := resolveDesiredCityEndpointState(cityPath, cityDolt, prefix)
	if err != nil {
		cityState = desiredCityDoltConfigState(cityPath, cityDolt, prefix)
	}
	if samePath(cityPath, dir) {
		return cityState, true, nil
	}
	return desiredRigDoltConfigState(cityPath, config.Rig{Name: filepath.Base(dir), Path: dir, Prefix: prefix}, cityState), true, nil
}

func initFileStoreForDir(cityPath, dir string) error {
	if !fileStoreUsesScopedRoots(cityPath) {
		return nil
	}
	return ensurePersistedScopeLocalFileStore(dir)
}

type healthyManagedRuntimePublicationDeps struct {
	currentPort     func(string) string
	lifecycleOwned  func(string) (bool, error)
	publishIfOwned  func(string) error
	waitScopesReady func(context.Context, string, time.Duration) error
}

func reconcileHealthyManagedRuntimePublication(ctx context.Context, cityPath string, waitForScopes bool, deps healthyManagedRuntimePublicationDeps) error {
	if deps.currentPort(cityPath) != "" {
		return nil
	}
	owned, err := deps.lifecycleOwned(cityPath)
	if err != nil {
		return fmt.Errorf("determine managed dolt ownership: %w", err)
	}
	if !owned {
		return nil
	}
	if err := deps.publishIfOwned(cityPath); err != nil {
		return fmt.Errorf("healthy but failed to publish managed dolt runtime state: %w", err)
	}
	if waitForScopes {
		if err := deps.waitScopesReady(ctx, cityPath, 10*time.Second); err != nil {
			return fmt.Errorf("healthy but store not ready after publishing managed dolt runtime state: %w", err)
		}
	}
	return nil
}

// healthBeadsProvider checks the bead store's backing service health.
// For exec providers, fires the "health" operation. For bd (dolt), runs
// a three-layer health check and attempts recovery on failure. For file
// provider, always healthy (no-op).
//
// Acquires a per-city semaphore to prevent concurrent health/recovery
// operations from causing a thundering herd when dolt bounces.
func healthBeadsProvider(cityPath string) error {
	return healthBeadsProviderContext(context.Background(), cityPath, true)
}

// healthBeadsProviderContext is healthBeadsProvider with a caller-owned
// deadline. Native read reconnects skip the all-scope readiness barrier: their
// immediately following OpenNativeStorage call is the scoped readiness check
// and already shares this context.
func healthBeadsProviderContext(ctx context.Context, cityPath string, waitForScopes bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = withProviderFanOut(ctx, cityPath)
	if owned, err := cityScopeProviderOwned(cityPath); err != nil {
		return err
	} else if owned {
		unhealthy, err := runProviderOwnedScopesLifecycleOpReportingFailures(ctx, cityPath, "health")
		if err == nil {
			return nil
		}
		if recoverErr := recoverUnhealthyProviderOwnedScopes(ctx, cityPath, unhealthy); recoverErr != nil {
			return fmt.Errorf("provider-owned scope unhealthy (%w) and recovery failed: %w", err, recoverErr)
		}
		return nil
	}
	if ownedRig, err := hasProviderOwnedRigScope(cityPath, "health"); err != nil {
		return err
	} else if ownedRig {
		unhealthy, err := runProviderOwnedScopesLifecycleOpReportingFailures(ctx, cityPath, "health")
		if err != nil {
			if recoverErr := recoverUnhealthyProviderOwnedScopes(ctx, cityPath, unhealthy); recoverErr != nil {
				return fmt.Errorf("provider-owned rig scope unhealthy (%w) and recovery failed: %w", err, recoverErr)
			}
		}
	}
	if cityUsesBdStoreContract(cityPath) && gcDoltSkip() {
		return nil
	}
	if scopeUsesProxiedDoltMode(cityPath, cityPath) {
		return nil
	}
	if cityUsesDoltliteBeadsBackend(cityPath) {
		return nil
	}
	if cityUsesBdStoreContract(cityPath) {
		if completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath)); err != nil {
			return err
		} else if completeBinding {
			return nil
		}
	}
	provider := beadsProvider(cityPath)
	if strings.HasPrefix(provider, "exec:") {
		release, err := acquireProviderSemaphoreForOpContext(ctx, cityPath, "health")
		if err != nil {
			return err
		}
		defer release()
		// The readiness waits below re-check any provider-owned scope, which takes
		// this same slot. Tell them it is already held.
		ctx = withHeldProviderSemaphore(ctx, cityPath)

		script := strings.TrimPrefix(provider, "exec:")
		providerEnv, err := providerLifecycleProcessEnvWithError(cityPath, provider)
		if err != nil {
			return err
		}
		if err := runProviderOpWithEnvContext(ctx, script, providerEnv, "health"); err != nil {
			if providerUsesBdStoreContract(provider) {
				owned, ownershipErr := managedDoltLifecycleOwned(cityPath)
				if ownershipErr != nil {
					return fmt.Errorf("determine managed dolt ownership: %w", ownershipErr)
				}
				if !owned {
					return err
				}
				if healthErrorSkipsRecover(err) {
					return err
				}
				// Recover backoff: refuse a 2nd recover within
				// providerRecoverCooldown of the prior one, across every
				// process checking this city. This alone breaks the low-RSS
				// restart-loop where each tick (~60-110s apart) starts a
				// fresh recover.
				if admitErr := admitProviderManagedDoltRecover(ctx, cityPath, err); admitErr != nil {
					return admitErr
				}
			}
			recoverEnv := withManagedDoltRecoverCaller(providerEnv, managedDoltRecoverCallerProviderHealth)
			if recErr := runProviderOpWithEnvContext(ctx, script, recoverEnv, "recover"); recErr != nil {
				return fmt.Errorf("unhealthy (%w) and recovery failed: %w", err, recErr)
			}
			if pubErr := publishManagedDoltRuntimeStateIfOwned(cityPath); pubErr != nil {
				return fmt.Errorf("recovered but failed to publish managed dolt runtime state: %w", pubErr)
			}
			if waitForScopes {
				if waitErr := waitForAllBeadsScopesReadyAfterRecovery(ctx, cityPath, 10*time.Second); waitErr != nil {
					return fmt.Errorf("recovered but store not ready: %w", waitErr)
				}
			}
		} else if providerUsesBdStoreContract(provider) {
			if err := clearProviderManagedDoltUnresponsiveStreak(ctx, cityPath); err != nil {
				return err
			}
			deps := healthyManagedRuntimePublicationDeps{
				currentPort:     currentManagedDoltPort,
				lifecycleOwned:  managedDoltLifecycleOwned,
				publishIfOwned:  publishManagedDoltRuntimeStateIfOwned,
				waitScopesReady: waitForAllBeadsScopesReadyAfterRecovery,
			}
			if err := reconcileHealthyManagedRuntimePublication(ctx, cityPath, waitForScopes, deps); err != nil {
				return err
			}
		}
		return nil
	}
	return nil // file: always healthy
}

func waitForAllBeadsScopesReadyAfterRecovery(ctx context.Context, cityPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	if err := waitForBeadsScopeReadyAfterRecovery(ctx, cityPath, cityPath, deadline); err != nil {
		return err
	}
	// Use the full config load (site-binding overlay applied) so
	// migrated rigs (rig.path only in .gc/site.toml) are still waited
	// for. A raw config.Load here would silently skip every migrated
	// rig — the site binding wouldn't populate rig.Path.
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		return nil
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	suspended := suspendedBeadsScopes(cityPath, cfg)
	for _, rig := range cfg.Rigs {
		if strings.TrimSpace(rig.Path) == "" || suspended.Suspended(rig.Path) {
			continue
		}
		if err := waitForBeadsScopeReadyAfterRecovery(ctx, resolveStoreScopeRoot(cityPath, rig.Path), cityPath, deadline); err != nil {
			return fmt.Errorf("rig %q store not ready: %w", rig.Name, err)
		}
	}
	return nil
}

// waitForBeadsScopeReadyAfterRecovery confirms one scope is serving again. It
// takes the caller's context so a provider-owned scope's readiness op can see
// that the city's lifecycle slot is already held by the recovery it belongs to.
func waitForBeadsScopeReadyAfterRecovery(ctx context.Context, scopeRoot, cityPath string, deadline time.Time) error {
	if owned, err := scopeProviderOwned(cityPath, scopeRoot); err != nil {
		return err
	} else if owned {
		return runProviderOwnedScopeLifecycleOpContext(ctx, cityPath, scopeRoot, "health")
	}
	if scopeUsesProxiedDoltMode(cityPath, scopeRoot) || (!scopeOverridesCityBackend(cityPath, scopeRoot) && scopeUsesProxiedDoltMode(cityPath, cityPath)) {
		return nil
	}
	var lastErr error
	for {
		store, err := openStoreAtForCity(scopeRoot, cityPath)
		if err == nil {
			pingErr := store.Ping()
			if pingErr == nil {
				return nil
			}
			lastErr = pingErr
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if lastErr == nil {
				lastErr = fmt.Errorf("timed out waiting for beads store readiness")
			}
			return lastErr
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// isExternalDolt returns true when the city uses an explicitly configured
// (user-managed) Dolt server rather than the managed local one.
//
// Checks canonical city .beads config first, then falls back to deprecated
// city.toml-derived registration only when the canonical file does not exist.
// Env vars remain explicit per-process overrides for non-controller paths.
// With canonical or compat config, any explicit host or port means
// "user-managed" regardless of whether the host resolves to localhost.
// Without config, the env-var fallback excludes localhost addresses for
// backwards compatibility.
func isExternalDolt(cityPath string) bool {
	target, ok, err := resolvedRuntimeCityDoltTarget(cityPath, false)
	return err == nil && ok && target.External
}

// doltHostForCity returns the effective Dolt host for a city.
// Canonical or compat-configured targets win over ambient env so child
// processes stay aligned with the resolved city endpoint. Env-only host
// overrides remain a last-resort fallback when no configured target exists.
func doltHostForCity(cityPath string) string {
	target, ok, err := resolvedRuntimeCityDoltTarget(cityPath, false)
	if err != nil || !ok || !target.External {
		return ""
	}
	return target.Host
}

// doltPortForCity returns the effective Dolt port for a city.
// Canonical or compat-configured targets win over ambient env so child
// processes stay aligned with the resolved city endpoint. Env-only port
// overrides remain a last-resort fallback when no configured target exists.
func doltPortForCity(cityPath string) string {
	target, ok, err := resolvedRuntimeCityDoltTarget(cityPath, false)
	if err != nil || !ok || !target.External {
		return ""
	}
	return target.Port
}

func configuredCityDoltTarget(cityPath string) (string, string, bool) {
	host, port, ok, _ := resolveConfiguredCityDoltTarget(cityPath)
	return host, port, ok
}

func resolveConfiguredCityDoltTarget(cityPath string) (string, string, bool, bool) {
	cityPath = normalizePathForCompare(cityPath)
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil {
		var invalid *contract.InvalidCanonicalConfigError
		if errors.As(err, &invalid) {
			return "", "", false, true
		}
		return "", "", false, false
	}
	if resolved.Kind == contract.ScopeConfigAuthoritative {
		if resolved.State.EndpointOrigin == contract.EndpointOriginCityCanonical {
			return canonicalExternalHost(resolved.State.DoltHost, resolved.State.DoltPort), strings.TrimSpace(resolved.State.DoltPort), true, false
		}
		return "", "", false, false
	}
	if resolved.Kind == contract.ScopeConfigMissing || resolved.Kind == contract.ScopeConfigLegacyMinimal {
		if v, ok := cityDoltConfigs.Load(cityPath); ok {
			dc := v.(config.DoltConfig)
			port := ""
			if dc.Port != 0 {
				port = strconv.Itoa(dc.Port)
			}
			host := canonicalExternalHost(dc.Host, port)
			if host != "" || port != "" {
				return host, port, true, false
			}
		}
	}
	return "", "", false, false
}

type doltRuntimeState struct {
	Running   bool   `json:"running"`
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	DataDir   string `json:"data_dir"`
	StartedAt string `json:"started_at"`
	// InfraScope names the transient systemd user scope unit the server was
	// started in (see infraArgv); empty when it was started unscoped.
	InfraScope string `json:"infra_scope,omitempty"`
}

// currentDoltPort returns the controller-managed Dolt port for the city.
// Published runtime state is preferred; valid provider state is accepted while
// publication catches up so the raw-bd compatibility mirror does not get
// removed during a live managed-Dolt window.
// .beads/dolt-server.port is a compatibility mirror for raw bd, not a GC
// control-plane input.
func currentDoltPort(cityPath string) string {
	if port := currentResolvableManagedDoltPort(cityPath); port != "" {
		writeDoltPortFile(cityPath, port, "", io.Discard)
		return port
	}
	if port := currentOwnedManagedDoltPortMirror(cityPath, pidAlive, managedDoltRuntimeProcessOwned); port != "" {
		return port
	}
	removeDoltPortFile(cityPath)
	return ""
}

// currentOwnedManagedDoltPortMirror preserves an existing raw-bd compatibility
// mirror while its matching managed process is still owned but temporarily not
// reachable. It never creates or rewrites a mirror from an unreachable state.
func currentOwnedManagedDoltPortMirror(
	cityPath string,
	processAlive func(int) bool,
	processOwned func(doltRuntimeState, managedDoltRuntimeLayout) bool,
) string {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil || !owned || processAlive == nil || processOwned == nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(cityPath, ".beads", "dolt-server.port"))
	if err != nil {
		return ""
	}
	portText := strings.TrimSpace(string(data))
	port, err := strconv.Atoi(portText)
	if err != nil || !validDoltPort(port) {
		return ""
	}

	for _, statePath := range []string{
		providerManagedDoltStatePath(cityPath),
		managedDoltStatePath(cityPath),
	} {
		state, err := readDoltRuntimeStateFile(statePath)
		if err != nil || state.Port != port {
			continue
		}
		layout, ok := validDoltRuntimeStateIdentity(state, cityPath)
		if ok && processAlive(state.PID) && processOwned(state, layout) {
			return strconv.Itoa(port)
		}
	}
	return ""
}

func managedDoltStatePath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt-state.json")
}

// managedDoltPortResolution classifies the outcome of resolving a city's
// published managed dolt port, so a caller that must fail closed (doctor's stop
// guard) can tell a genuinely-stopped city apart from a transient read/parse
// error it must not act on.
type managedDoltPortResolution int

const (
	// managedDoltPortAbsent: the city publishes no managed dolt server.
	managedDoltPortAbsent managedDoltPortResolution = iota
	// managedDoltPortFound: a valid, owned, live server is published; the
	// returned port is its listener.
	managedDoltPortFound
	// managedDoltPortError: presence could not be determined because the
	// ownership probe, the state-file read, or the JSON parse failed. Callers
	// that stop servers must treat this as "do not touch."
	managedDoltPortError
)

// resolveManagedDoltPort resolves cityPath's published managed dolt port with an
// explicit found/absent/error outcome. A stopped city (nothing owned or nothing
// published) is absent, not an error; only a probe/read/parse failure that
// leaves presence genuinely unknown is an error.
func resolveManagedDoltPort(cityPath string) (string, managedDoltPortResolution) {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		log.Printf("gc: managed dolt ownership probe failed for %s: %v", cityPath, err)
		return "", managedDoltPortError
	}
	if !owned {
		return "", managedDoltPortAbsent
	}
	data, err := os.ReadFile(managedDoltStatePath(cityPath))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// The city owns its lifecycle but has published nothing yet:
			// genuinely stopped, not an error.
			return "", managedDoltPortAbsent
		}
		return "", managedDoltPortError
	}
	var state doltRuntimeState
	if json.Unmarshal(data, &state) != nil {
		return "", managedDoltPortError
	}
	if resolution := resolveDoltRuntimeStatePresence(state, cityPath, defaultManagedDoltStatePresenceProbes()); resolution != managedDoltPortFound {
		return "", resolution
	}
	return strconv.Itoa(state.Port), managedDoltPortFound
}

// managedDoltStatePresenceProbes are the impure per-process reads that decide
// whether a parsed dolt runtime state describes our live, owned server. They are
// injected — mirroring doctorManagedDoltDeps — so the deterministic-vs-transient
// classification wiring is testable without spawning a real owned-but-unreachable
// server (gastownhall/gascity#4827 review finding 3).
type managedDoltStatePresenceProbes struct {
	identity  func(state doltRuntimeState, cityPath string) (managedDoltRuntimeLayout, bool)
	pidAlive  func(pid int) bool
	owned     func(state doltRuntimeState, layout managedDoltRuntimeLayout) bool
	reachable func(port string) bool
}

// defaultManagedDoltStatePresenceProbes wires the presence assembly to the real
// managed-dolt probes.
func defaultManagedDoltStatePresenceProbes() managedDoltStatePresenceProbes {
	return managedDoltStatePresenceProbes{
		identity:  validDoltRuntimeStateIdentity,
		pidAlive:  pidAlive,
		owned:     managedDoltRuntimeProcessOwned,
		reachable: doltPortReachable,
	}
}

// resolveDoltRuntimeStatePresence classifies an already-parsed runtime state into
// found/absent/error.
//
// It separates the deterministic "is this our live, owned process" verdict from
// the one transient probe (port reachability). Structural identity, PID liveness,
// and ownership are stable reads: when any fails the server is genuinely not
// running now (stopped, dead PID, wrong layout, or unowned) and the city is
// absent — so doctor's #4685 self-cleanup guard still arms. The checks
// short-circuit so a stopped, dead, or unowned city never pays the 250ms port
// dial. See classifyDoltRuntimeStatePresence for why a present-but-unreachable
// server fails closed to error rather than absent.
func resolveDoltRuntimeStatePresence(state doltRuntimeState, cityPath string, probes managedDoltStatePresenceProbes) managedDoltPortResolution {
	layout, identityOK := probes.identity(state, cityPath)
	deterministicallyPresent := identityOK &&
		probes.pidAlive(state.PID) &&
		probes.owned(state, layout)
	portReachable := deterministicallyPresent && probes.reachable(strconv.Itoa(state.Port))
	return classifyDoltRuntimeStatePresence(deterministicallyPresent, portReachable)
}

// classifyDoltRuntimeStatePresence turns the deterministic "this is our live,
// owned process" verdict and the transient port-reachability probe into a
// found/absent/error resolution.
//
// When deterministicallyPresent is false the server is genuinely not running
// (stopped, dead PID, wrong layout, or unowned), so the city is absent. When it
// is true but the listener did not answer, presence is only transiently unknown
// — an owned, live server can miss one probe — so the result is error (fail
// closed), never absent. Classing that transient case absent would arm doctor's
// stop guard with wasRunning=false and let release stop a pre-existing server
// the moment its port answered again (gastownhall/gascity#4827 review finding 3).
func classifyDoltRuntimeStatePresence(deterministicallyPresent, portReachable bool) managedDoltPortResolution {
	if !deterministicallyPresent {
		return managedDoltPortAbsent
	}
	if !portReachable {
		return managedDoltPortError
	}
	return managedDoltPortFound
}

// currentManagedDoltPort is the port-or-empty projection of resolveManagedDoltPort
// for callers that do not distinguish absent from error.
func currentManagedDoltPort(cityPath string) string {
	port, resolution := resolveManagedDoltPort(cityPath)
	if resolution != managedDoltPortFound {
		return ""
	}
	return port
}

func validDoltRuntimeState(state doltRuntimeState, cityPath string) bool {
	layout, ok := validDoltRuntimeStateIdentity(state, cityPath)
	if !ok || !pidAlive(state.PID) {
		return false
	}
	if !managedDoltPortReachableOrHeldBy(strconv.Itoa(state.Port), state.PID) {
		return false
	}
	return managedDoltRuntimeProcessOwned(state, layout)
}

func validDoltRuntimeStateIdentity(state doltRuntimeState, cityPath string) (managedDoltRuntimeLayout, bool) {
	if !state.Running || state.Port <= 0 || state.PID <= 0 {
		return managedDoltRuntimeLayout{}, false
	}
	expectedDataDir := filepath.Join(cityPath, ".beads", "dolt")
	if !samePath(strings.TrimSpace(state.DataDir), expectedDataDir) {
		return managedDoltRuntimeLayout{}, false
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		return managedDoltRuntimeLayout{}, false
	}
	return layout, true
}

func managedDoltRuntimeProcessOwned(state doltRuntimeState, layout managedDoltRuntimeLayout) bool {
	holderPID := findPortHolderPID(strconv.Itoa(state.Port), state.PID)
	if holderPID > 0 && holderPID != state.PID {
		return false
	}
	owned, deleted, err := inspectManagedDoltOwnership(state.PID, layout)
	if err != nil {
		// Ownership undecided: refuse to adopt the process as ours. This gate
		// only grants trust, so declining is the safe direction.
		return false
	}
	if deleted {
		return false
	}
	if holderPID == state.PID {
		return true
	}
	return owned
}

func pidAlive(pid int) bool {
	return pidutil.Alive(pid)
}

func doltPortReachable(port string) bool {
	if strings.TrimSpace(port) == "" {
		return false
	}
	return managedDoltTCPReachable("127.0.0.1", port)
}

// writeDoltPortFile writes the managed Dolt port into dir/.beads/dolt-server.port.
// When the existing file contains a non-empty port different from the one being
// written, a WARN line naming scopeLabel and both ports is emitted on warn so
// operators can see that their on-disk port file is being reconciled to the
// canonical managed port. scopeLabel may be empty for silent callers; warn may
// be nil or io.Discard to suppress warnings entirely.
func writeDoltPortFile(dir, port, scopeLabel string, warn io.Writer) {
	if dir == "" || port == "" {
		return
	}
	trimmedPort := strings.TrimSpace(port)
	if trimmedPort == "" {
		return
	}
	portFile := filepath.Join(dir, ".beads", "dolt-server.port")
	existing := ""
	if data, err := os.ReadFile(portFile); err == nil {
		existing = strings.TrimSpace(string(data))
		if existing == trimmedPort {
			return
		}
	}
	if warn != nil && existing != "" && existing != trimmedPort {
		label := strings.TrimSpace(scopeLabel)
		if label == "" {
			label = dir
		}
		fmt.Fprintf(warn, "WARN: %s .beads/dolt-server.port rewrite %s → %s (managed city port)\n", label, existing, trimmedPort) //nolint:errcheck // best-effort stderr
	}
	writePath, err := resolveDoltPortFileWritePath(fsys.OSFS{}, portFile)
	if err != nil {
		return
	}
	if err := ensureBeadsDir(fsys.OSFS{}, filepath.Dir(writePath)); err != nil {
		return
	}
	_ = fsys.WriteFileAtomic(fsys.OSFS{}, writePath, []byte(trimmedPort+"\n"), 0o644)
}

func removeDoltPortFile(dir string) {
	if dir == "" {
		return
	}
	// Resolve through any operator symlink so cleanup clears the target and
	// preserves the link, mirroring writeDoltPortFile's symlink-preserving
	// write path (ga-lurp5d). Best-effort: ignore the resolve/remove error.
	_ = removeResolvedDoltPortFile(fsys.OSFS{}, dir)
}

func removeScopeLocalDoltServerArtifacts(dir string) error {
	if dir == "" {
		return nil
	}
	for _, name := range []string{
		"dolt-server.pid",
		"dolt-server.lock",
		"dolt-server.log",
	} {
		if err := os.Remove(filepath.Join(dir, ".beads", name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func validateManagedDoltDatabaseName(path, doltDatabase string) (string, error) {
	doltDatabase = strings.TrimSpace(doltDatabase)
	if doltDatabase == "" {
		return "", fmt.Errorf("missing pinned dolt_database for %s", path)
	}
	if isReservedManagedDoltDatabase(doltDatabase) {
		return "", fmt.Errorf("reserved pinned dolt_database %q for %s: used internally by managed Dolt health probes; choose a different dolt_database in metadata.json and rename or move the bead database before retrying", doltDatabase, path)
	}
	return doltDatabase, nil
}

func isLegacyManagedDoltProbeDatabase(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), managedDoltProbeDatabase)
}

func ensureCanonicalScopeMetadata(fs fsys.FS, scopeRoot, doltDatabase, freshDoltMode string, preserveExisting bool) error {
	path := filepath.Join(scopeRoot, ".beads", "metadata.json")
	preserveReservedExisting := false
	metadataModeAuthoritative := false
	// A scope with no metadata is a fresh initialization and takes the mode the
	// caller resolved for it — callers hold the cityPath this function does
	// not, and the fresh-scope default is a decision only they can make. A
	// hardcoded proxied-server default here wrote a proxied marker over scopes
	// scopeUsesProxiedDoltMode had just classified as direct, and because that
	// marker is itself what makes a scope provider-owned, the scope became
	// permanently unusable: owned by a proxied store that was never created.
	// Existing metadata is still treated as a legacy/direct contract unless it
	// explicitly identifies a Dolt mode, so old workspaces are never silently
	// converted.
	metadataExists := false
	metadataBackend := ""
	if _, err := fs.Stat(path); err == nil {
		metadataExists = true
		if data, readErr := fs.ReadFile(path); readErr == nil {
			var raw struct {
				Backend string `json:"backend"`
			}
			if json.Unmarshal(data, &raw) == nil {
				metadataBackend = strings.ToLower(strings.TrimSpace(raw.Backend))
			}
		}
	}
	doltMode := freshDoltMode
	if strings.TrimSpace(doltMode) == "" {
		doltMode = "proxied-server"
	}
	if metadataExists && (metadataBackend == "legacy" || metadataBackend == "dolt") {
		doltMode = "server"
	}
	if preserveExisting {
		if _, _, err := contract.LoadMetadataState(fs, path); err != nil {
			if !allowLegacyDoltMetadataRepair(fs, path, err) {
				return err
			}
		}
		if existing, ok, err := contract.ReadDoltDatabase(fs, path); err != nil {
			return err
		} else if ok && strings.TrimSpace(existing) != "" {
			doltDatabase = strings.TrimSpace(existing)
			if isReservedManagedDoltDatabase(doltDatabase) {
				// New init paths reject this reserved name, but existing metadata
				// may use the legacy probe database as its real bead store.
				// Preserve only that one migration case; Dolt system databases
				// are unsafe bead-store targets even when already pinned.
				preserveReservedExisting = isLegacyManagedDoltProbeDatabase(doltDatabase)
			}
		}
	}
	if existingMode, ok, err := contract.ReadDoltMode(fs, path); err == nil && ok && strings.TrimSpace(existingMode) != "" {
		if strings.EqualFold(metadataBackend, "dolt") {
			switch strings.ToLower(strings.TrimSpace(existingMode)) {
			case "server", "proxied-server", "embedded":
			default:
				return fmt.Errorf("unsupported persisted dolt_mode %q in %s", existingMode, path)
			}
		}
		// Unknown legacy metadata is not authoritative; canonicalizing it is a
		// migration into the current managed default. Registered Dolt metadata,
		// however, keeps its explicit mode (including embedded/local) intact.
		preserveMode := false
		if data, readErr := fs.ReadFile(path); readErr == nil {
			var raw struct {
				Backend string `json:"backend"`
			}
			if json.Unmarshal(data, &raw) == nil && strings.EqualFold(strings.TrimSpace(raw.Backend), "dolt") {
				preserveMode = true
			}
		}
		if preserveMode {
			doltMode = strings.TrimSpace(existingMode)
			metadataModeAuthoritative = true
		}
	}
	// An explicit endpoint is a direct server contract. This also covers
	// legacy scopes whose metadata omitted dolt_mode but whose canonical config
	// already records an external origin.
	if cfg, ok, err := contract.ReadConfigState(fs, filepath.Join(scopeRoot, ".beads", "config.yaml")); err == nil && ok {
		if !metadataModeAuthoritative && (!metadataExists || metadataBackend == "dolt") && (cfg.EndpointOrigin == contract.EndpointOriginCityCanonical || cfg.EndpointOrigin == contract.EndpointOriginExplicit || strings.TrimSpace(cfg.DoltHost) != "" || strings.TrimSpace(cfg.DoltPort) != "") {
			doltMode = "server"
		} else if !metadataModeAuthoritative && canonicalConfigDoltMode(cfg.DoltMode) != "" && (!metadataExists || metadataBackend == "dolt") {
			// config.yaml is a legacy compatibility input for direct/server
			// only. It must never promote a scope onto bd's proxied path:
			// metadata.json is the authority (D1), and copying a stray
			// proxied-server from config.yaml into metadata is what turned a
			// GC-managed direct workspace into one bd would open a proxy over.
			doltMode = strings.TrimSpace(cfg.DoltMode)
		}
	}
	var err error
	if !preserveReservedExisting {
		if doltDatabase, err = validateManagedDoltDatabaseName(path, doltDatabase); err != nil {
			return err
		}
	}
	if err := ensureBeadsDir(fs, filepath.Dir(path)); err != nil {
		return err
	}
	announceStorageModeChange(fs, path, doltMode, doltDatabase)
	_, err = contract.EnsureCanonicalMetadata(fs, path, contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     doltMode,
		DoltDatabase: doltDatabase,
	})
	return err
}

// storageModeChangeSink is where a canonicalization announces that it changed a
// scope's storage mode. os.Stderr by default so the operator running the
// command sees it and the controller's log captures it; tests redirect it.
//
// It is a package sink rather than a threaded io.Writer because the flip has
// SIX entry points — `gc init`, `gc start`, `gc supervisor run`, `gc rig add`,
// the controller's rig-create handler, and `gc dolt config write-managed` — and
// three of them reach ensureCanonicalScopeMetadata through initAndHookDir,
// whose signature is the rig.Deps.InitAndHook contract. Threading a writer
// through that boundary to carry one warning would have been a wider change
// than the warning itself, and a sink that some callers pass io.Discard to is
// how this went unseen in the first place: normalizeCanonicalBdScopeFiles
// already takes a warn writer, and `gc rig add` passes io.Discard to it.
// defaultV2MigrationWarnSink and cliStorageStderr are the in-tree precedents
// for the shape.
var storageModeChangeSink io.Writer = os.Stderr

// announceStorageModeChange reports a canonicalization that is about to change
// which bead database a scope reads, before it happens.
//
// It is now a standing guard rather than a live path on the Dolt backend.
// ga-qi9km shipped it because canonicalization used to rewrite an initialized
// embedded scope to server mode, which re-points the ledger — server databases
// live in .beads/dolt, embedded ones in .beads/embeddeddolt/<db> — without
// moving a single row. The ga-p9iuv architecture contract (2026-09-04) then
// settled the question the other way: "existing direct local/remote, embedded,
// DoltLite, and proxied scopes remain authoritative and are not automatically
// converted", and "automatic embedded migration" is explicitly out of scope. So
// ensureCanonicalScopeMetadata preserves a registered Dolt scope's persisted
// mode and this announcement stays silent, which is what
// storage_mode_rewrite_test.go proves door by door.
//
// What it keeps is the property that made the old rewrite survivable: should
// any canonicalization ever change a scope's storage mode again, it does so out
// loud. metadata.json is the only thing that says which database holds a
// scope's beads.
//
// The consequence is named when it is knowable. If the mode being replaced
// still has a Dolt repository on disk, that repository is what the scope will
// stop reading, and the line says so with its path — which is the difference
// between an operator seeing "my beads are gone" and seeing where they are.
// When the previous mode has no database on disk there is nothing to leave
// behind and the line reports only the change.
//
// What it does NOT claim is that the directory holds rows. `bd init` creates
// the embedded repository whether or not a bead is ever filed in it, so a
// freshly initialized workspace and a year-old one are the same directory shape
// (beads.BeadDatabaseDirForDoltMode) and telling them apart requires opening the
// database. The line names the path and the remediation and leaves the count to
// `gc doctor`, which enumerates both stores.
//
// The remediation is the durable one, and it is `gc doctor`'s own
// (splitStoreFixHint): export, review with `bd import --dry-run`, import, keep
// both directories until reconciled. Editing dolt_mode back is deliberately not
// offered: a recovery that consists of hand-editing the file gc canonicalizes
// is only as durable as the next lifecycle command, and one gc might itself
// revert sends an operator round a loop.
//
// Nothing is announced when the mode is unchanged, absent, or unreadable: a
// scope gc initialized is already canonical and re-canonicalizing it every boot
// must stay quiet, or the signal is worth nothing.
func announceStorageModeChange(fs fsys.FS, metadataPath, want, doltDatabase string) {
	previous, ok, err := contract.ReadDoltMode(fs, metadataPath)
	if err != nil || !ok {
		return
	}
	if strings.EqualFold(strings.TrimSpace(previous), strings.TrimSpace(want)) {
		return
	}
	scopeRoot := filepath.Dir(filepath.Dir(filepath.Clean(metadataPath)))
	if recorded, ok, err := contract.ReadDoltDatabase(fs, metadataPath); err == nil && ok {
		doltDatabase = recorded
	}
	left, leftBehind := beads.BeadDatabaseDirForDoltMode(scopeRoot, previous, doltDatabase)
	if leftBehind {
		_, _ = fmt.Fprintf(storageModeChangeSink, "gc: changing the bead storage mode of %s from %q to %q; %s is a Dolt "+
			"bead database that this scope will STOP reading, and no rows are copied out of it. Reads answer from the %q "+
			"store from now on, so if beads you expect stop appearing, that directory is still where they are. Run `gc "+
			"doctor` (check bd-split-store) to see what each store holds, then export from a copy of the inactive one, review with "+
			"`bd import --dry-run`, and import into the active one; keep both directories until reconciled. Editing "+
			"dolt_mode back does not hold — every `gc start`, `gc rig add` and `gc supervisor run` re-canonicalizes this "+
			"scope to %q.\n",
			scopeRoot, strings.TrimSpace(previous), want, left, want, want)
		return
	}
	_, _ = fmt.Fprintf(storageModeChangeSink, "gc: changing the bead storage mode of %s from %q to %q; no %q bead database is "+
		"present, so nothing is left behind.\n",
		scopeRoot, strings.TrimSpace(previous), want, strings.TrimSpace(previous))
}

func ensureCanonicalDoltliteScopeMetadata(fs fsys.FS, scopeRoot, doltDatabase string, preserveExisting bool) error {
	path := filepath.Join(scopeRoot, ".beads", "metadata.json")
	if preserveExisting {
		if _, _, err := contract.LoadMetadataState(fs, path); err != nil {
			if !allowLegacyDoltMetadataRepair(fs, path, err) {
				return err
			}
		}
		if existing, ok, err := contract.ReadDoltDatabase(fs, path); err != nil {
			return err
		} else if ok && strings.TrimSpace(existing) != "" {
			doltDatabase = strings.TrimSpace(existing)
		}
	}
	if err := ensureBeadsDir(fs, filepath.Dir(path)); err != nil {
		return err
	}
	_, err := contract.EnsureCanonicalMetadata(fs, path, contract.MetadataState{
		Database:     "doltlite",
		Backend:      "doltlite",
		DoltDatabase: doltDatabase,
	})
	return err
}

//nolint:unparam // keep fs seam for future testable FS injection
func ensureCanonicalScopeMetadataForInit(fs fsys.FS, scopeRoot, doltDatabase, freshDoltMode string) error {
	return ensureCanonicalScopeMetadata(fs, scopeRoot, doltDatabase, freshDoltMode, true)
}

//nolint:unparam // keep fs seam for future testable FS injection
func ensureCanonicalDoltliteScopeMetadataForInit(fs fsys.FS, scopeRoot, doltDatabase string) error {
	return ensureCanonicalDoltliteScopeMetadata(fs, scopeRoot, doltDatabase, true)
}

//nolint:unparam // keep fs seam for future testable FS injection
func enforceCanonicalScopeMetadataForInit(fs fsys.FS, scopeRoot, doltDatabase, freshDoltMode string) error {
	return ensureCanonicalScopeMetadata(fs, scopeRoot, doltDatabase, freshDoltMode, false)
}

// defaultFreshScopeDoltMode is the mode a genuinely fresh scope is initialized
// into: bd's proxied-local UOW. Callers that run after bd init, or that are
// themselves the init, pass this — the store they just created is proxied, so
// the marker they write is a true statement about it.
const defaultFreshScopeDoltMode = "proxied-server"

// preInitScopeDoltMode reports the dolt_mode startup normalization may stamp
// on a scope that has no metadata yet and no store behind it.
//
// Normalization runs BEFORE init, so it cannot assume the fresh proxied
// default: for a scope scopeUsesProxiedDoltMode classifies as direct — an
// unjournaled city grandfathered off the proxied default, say — a proxied
// marker is a false statement about a store that does not exist. It is also a
// self-inflicted trap, because that same marker is what makes a scope
// provider-owned: the next lifecycle op then demands a proxied store nobody
// ever created and the scope is refused for good. Deferring to the classifier
// keeps what gc writes and what gc reads in agreement.
func preInitScopeDoltMode(cityPath, dir string) string {
	if scopeUsesProxiedDoltMode(cityPath, dir) {
		return defaultFreshScopeDoltMode
	}
	return "server"
}

// normalizeCanonicalBdScopeFiles reconciles canonical bd metadata/config/port
// mirrors under the city and each rig. warn receives operator-visible WARN
// lines when port-file rewrites change on-disk contents (pass io.Discard to
// suppress, or a stderr writer from the caller to show them). When omitted,
// warning output is suppressed.
func normalizeCanonicalBdScopeFiles(cityPath string, cfg *config.City, warns ...io.Writer) error {
	return normalizeCanonicalBdScopeFilesResolvingCityDatabase(cityPath, cfg, nil, warns...)
}

// normalizeCanonicalBdScopeFilesResolvingCityDatabase is
// normalizeCanonicalBdScopeFiles with the city's database name taken, when
// bootStore is non-nil, from the binding recorded at boot (confirmed against
// metadata at the point of use) instead of the default name a missing city
// metadata.json would otherwise be stamped with.
func normalizeCanonicalBdScopeFilesResolvingCityDatabase(cityPath string, cfg *config.City, bootStore *cityStoreRecord, warns ...io.Writer) error {
	if cfg == nil {
		return nil
	}
	var warn io.Writer
	if len(warns) > 0 {
		warn = warns[0]
	}
	if warn == nil {
		warn = io.Discard
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	cityProviderOwned, err := scopeProviderOwned(cityPath, cityPath)
	if err != nil {
		return fmt.Errorf("classifying city provider ownership: %w", err)
	}
	if !cityProviderOwned && scopeUsesManagedBdStoreContract(cityPath, cityPath) {
		if skipsManagedDolt, err := scopeSkipsManagedDoltForInit(cityPath, cityPath); err != nil {
			return fmt.Errorf("classifying city backend: %w", err)
		} else if !skipsManagedDolt {
			doltDatabase := defaultScopeDoltDatabase(cityPath, cityPath, config.EffectiveHQPrefix(cfg))
			if bootStore != nil {
				db, err := reloadCityStoreDatabase(cityPath, *bootStore)
				if err != nil {
					return err
				}
				doltDatabase = db
			}
			if cityUsesDoltliteBeadsBackend(cityPath) {
				if err := ensureCanonicalDoltliteScopeMetadataForInit(fsys.OSFS{}, cityPath, doltDatabase); err != nil {
					return fmt.Errorf("canonicalizing city doltlite metadata: %w", err)
				}
			} else if err := ensureCanonicalScopeMetadataForInit(fsys.OSFS{}, cityPath, doltDatabase, defaultFreshScopeDoltMode); err != nil {
				return fmt.Errorf("canonicalizing city metadata: %w", err)
			}
		}
	}
	for i := range cfg.Rigs {
		providerOwned, err := scopeProviderOwned(cityPath, cfg.Rigs[i].Path)
		if err != nil {
			return fmt.Errorf("classifying rig %q provider ownership: %w", cfg.Rigs[i].Name, err)
		}
		if providerOwned {
			continue
		}
		if !rigUsesManagedBdStoreContract(cityPath, cfg.Rigs[i]) {
			continue
		}
		if skipsManagedDolt, err := scopeSkipsManagedDoltForInit(cityPath, cfg.Rigs[i].Path); err != nil {
			return fmt.Errorf("classifying rig %q backend: %w", cfg.Rigs[i].Name, err)
		} else if !skipsManagedDolt {
			doltDatabase := defaultScopeDoltDatabase(cityPath, cfg.Rigs[i].Path, cfg.Rigs[i].EffectivePrefix())
			if cityUsesDoltliteBeadsBackend(cityPath) {
				if err := ensureCanonicalDoltliteScopeMetadataForInit(fsys.OSFS{}, cfg.Rigs[i].Path, doltDatabase); err != nil {
					return fmt.Errorf("canonicalizing rig %q doltlite metadata: %w", cfg.Rigs[i].Name, err)
				}
			} else if err := ensureCanonicalScopeMetadataForInit(fsys.OSFS{}, cfg.Rigs[i].Path, doltDatabase, defaultFreshScopeDoltMode); err != nil {
				return fmt.Errorf("canonicalizing rig %q metadata: %w", cfg.Rigs[i].Name, err)
			}
		}
	}
	if err := syncConfiguredDoltPortFiles(cityPath, cfg.Dolt, config.EffectiveHQPrefix(cfg), cfg.Rigs, warn); err != nil {
		return fmt.Errorf("syncing canonical dolt config: %w", err)
	}
	return nil
}

// syncConfiguredDoltPortFiles reconciles each scope's .beads/dolt-server.port
// compatibility mirror with the canonical managed-city Dolt port. When warn is
// non-nil, a WARN line is emitted for every port file whose prior non-empty
// contents disagreed with the canonical port (operator-visible signal that gc
// is overriding a rig-local or stale port). Pass io.Discard to suppress.
func syncConfiguredDoltPortFiles(cityPath string, cityDolt config.DoltConfig, cityPrefix string, rigs []config.Rig, warn io.Writer) error {
	if warn == nil {
		warn = io.Discard
	}
	resolveRigPaths(cityPath, rigs)
	cityProviderOwned, err := scopeProviderOwned(cityPath, cityPath)
	if err != nil {
		return fmt.Errorf("classifying city provider ownership: %w", err)
	}
	cityUsesBd := !cityProviderOwned && scopeUsesManagedBdStoreContract(cityPath, cityPath)
	cityHasCompleteStorageBinding := false
	if cityUsesBd {
		completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
		if err != nil {
			return fmt.Errorf("classifying city backend: %w", err)
		}
		cityHasCompleteStorageBinding = completeBinding
	}
	// A city bd bound to a server it was pointed at keeps bd's config.yaml and
	// bd's own port file, as a provider-owned city does: gc's endpoint keys
	// there are the claim scopeIsBdOwnedDirectExternal reads. A complete
	// storage binding decides first, as it does for a rig below: one that
	// still carries bd's legacy host and port must keep the skip that leaves
	// the city's inheriting rigs alone.
	cityBdOwnedDirect := false
	if !cityProviderOwned && !cityHasCompleteStorageBinding {
		cityBdOwnedDirect, err = scopeIsBdOwnedDirectExternal(cityPath, cityPath)
		if err != nil {
			return fmt.Errorf("classifying city store binding: %w", err)
		}
	}
	cityUsesBd = cityUsesBd && !cityBdOwnedDirect
	anyRigUsesBd := false
	for _, rig := range rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		rigProviderOwned, err := scopeProviderOwned(cityPath, rig.Path)
		if err != nil {
			return fmt.Errorf("classifying rig %q provider ownership: %w", rig.Name, err)
		}
		if !rigProviderOwned && rigUsesManagedBdStoreContract(cityPath, rig) {
			anyRigUsesBd = true
			break
		}
	}
	if !cityUsesBd && !anyRigUsesBd {
		return nil
	}
	// .beads/config.yaml is a bd compatibility mirror, not the canonical
	// source of routing identity. GC owns reconciliation of the mirrored
	// prefix and endpoint shape from city.toml plus runtime publication.
	// .beads/dolt-server.port remains a managed-local compatibility artifact
	// only. External scopes must resolve from canonical config, not a loopback
	// port file that older callers may misinterpret as local ownership.
	cityState, err := syncDesiredCityDoltConfigState(cityPath, cityDolt, cityPrefix)
	if err != nil {
		return err
	}
	managedPort := ""
	// currentDoltPort removes the raw-bd compatibility mirror when it cannot
	// resolve a managed port, so it must not be asked about a city whose store
	// gc does not serve: there is no managed port to find and the mirror is not
	// gc's to delete.
	if !cityProviderOwned && !cityBdOwnedDirect && cityState.EndpointOrigin == contract.EndpointOriginManagedCity && !cityHasCompleteStorageBinding && !strings.EqualFold(strings.TrimSpace(cityState.DoltMode), "proxied-server") {
		managedPort = currentDoltPort(cityPath)
	}
	if cityUsesBd && !cityHasCompleteStorageBinding {
		if err := normalizeScopeDoltConfig(cityPath, cityState); err != nil {
			return err
		}
		if managedPort != "" {
			writeDoltPortFile(cityPath, managedPort, "city", warn)
		} else {
			removeDoltPortFile(cityPath)
		}
	} else if !cityUsesBd && !cityProviderOwned && !cityBdOwnedDirect {
		removeDoltPortFile(cityPath)
	}

	for i := range rigs {
		// An unbound rig (no path on this machine) has no scope to reconcile.
		// Test the raw path: normalizedRigConfig maps an empty path onto the
		// city root, which would reconcile the rig AS the city scope and
		// overwrite the city's own prefix with the rig's.
		if strings.TrimSpace(rigs[i].Path) == "" {
			continue
		}
		rig := normalizedRigConfig(cityPath, rigs[i])
		rigProviderOwned, err := scopeProviderOwned(cityPath, rig.Path)
		if err != nil {
			return fmt.Errorf("classifying rig %q provider ownership: %w", rig.Name, err)
		}
		if rigProviderOwned {
			continue
		}
		if !rigUsesManagedBdStoreContract(cityPath, rig) {
			removeDoltPortFile(rig.Path)
			continue
		}
		rigHasCompleteStorageBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(rig.Path))
		if err != nil {
			return err
		}
		if rigHasCompleteStorageBinding {
			continue
		}
		if bdOwnedDirect, err := scopeIsBdOwnedDirectExternal(cityPath, rig.Path); err != nil {
			return fmt.Errorf("classifying rig %q store binding: %w", rig.Name, err)
		} else if bdOwnedDirect {
			continue
		}
		embedded, err := scopeMetadataRecordsEmbeddedDolt(fsys.OSFS{}, rig.Path)
		if err != nil {
			return fmt.Errorf("classifying rig %q storage mode: %w", rig.Name, err)
		}
		if embedded {
			// An embedded rig serves its own store (ga-p9iuv): it inherits no
			// city endpoint and never reaches the managed server, so its
			// .beads/dolt-server.port is not gc's to write or remove, and a
			// desired endpoint resolved for it would only be a server claim
			// on bd's config.yaml. The claims an earlier gc stamped come off.
			if err := scrubEmbeddedScopeEndpointClaims(fsys.OSFS{}, rig.Path); err != nil {
				return err
			}
			continue
		}
		rigState, err := syncDesiredRigDoltConfigState(cityPath, rig, cityState)
		if err != nil {
			return err
		}
		if cityHasCompleteStorageBinding && rigState.EndpointOrigin == contract.EndpointOriginInheritedCity {
			continue
		}
		rigManagedPort := ""
		if cityState.EndpointOrigin == contract.EndpointOriginManagedCity && rigState.EndpointOrigin == contract.EndpointOriginInheritedCity && strings.EqualFold(strings.TrimSpace(cityState.DoltMode), "proxied-server") {
			removeDoltPortFile(rig.Path)
			continue
		}
		if cityState.EndpointOrigin == contract.EndpointOriginManagedCity && rigState.EndpointOrigin == contract.EndpointOriginInheritedCity {
			rigManagedPort = managedPort
		}
		if err := normalizeScopeDoltConfig(rig.Path, rigState); err != nil {
			return err
		}
		if rigManagedPort != "" {
			writeDoltPortFile(rig.Path, rigManagedPort, "rig "+rig.Name, warn)
		} else {
			removeDoltPortFile(rig.Path)
		}
	}
	return nil
}

func syncDesiredCityDoltConfigState(cityPath string, cityDolt config.DoltConfig, cityPrefix string) (contract.ConfigState, error) {
	state, _, err := resolveDesiredCityEndpointState(cityPath, cityDolt, cityPrefix)
	if err != nil {
		return contract.ConfigState{}, err
	}
	return state, nil
}

func syncDesiredRigDoltConfigState(cityPath string, rig config.Rig, cityState contract.ConfigState) (contract.ConfigState, error) {
	state, err := resolveDesiredRigEndpointState(cityPath, rig, cityState)
	if err != nil {
		return contract.ConfigState{}, err
	}
	return state, nil
}

func normalizedRigConfig(cityPath string, rig config.Rig) config.Rig {
	if !filepath.IsAbs(rig.Path) {
		rig.Path = filepath.Join(cityPath, rig.Path)
	}
	return rig
}

func desiredCityDoltConfigState(cityPath string, cityDolt config.DoltConfig, cityPrefix string) contract.ConfigState {
	cityHost, cityPort := configuredExternalDoltTargetForCity(cityDolt)
	if cityHost != "" || cityPort != "" {
		state := contract.ConfigState{
			IssuePrefix:    cityPrefix,
			EndpointOrigin: contract.EndpointOriginCityCanonical,
			DoltHost:       cityHost,
			DoltPort:       cityPort,
			DoltMode:       "server",
		}
		state.DoltUser = preservedDoltUser(cityPath, state)
		state.EndpointStatus = preservedEndpointStatus(cityPath, state, contract.EndpointStatusUnverified)
		return state
	}
	if mode := persistedScopeDoltMode(cityPath); mode != "" {
		return contract.ConfigState{IssuePrefix: cityPrefix, EndpointOrigin: contract.EndpointOriginManagedCity, EndpointStatus: contract.EndpointStatusVerified, DoltMode: mode}
	}
	// Fresh bd/Dolt scopes default to Beads' proxied-local UOW path. A Dolt
	// scope whose metadata predates dolt_mode is not a candidate for it: it is
	// a legacy direct server, and stamping the fresh default on it moved a
	// GC-managed workspace onto bd's proxy over the same data dir.
	return contract.ConfigState{
		IssuePrefix:    cityPrefix,
		EndpointOrigin: contract.EndpointOriginManagedCity,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltMode:       freshScopeCanonicalDoltMode(cityPath),
	}
}

// canonicalConfigDoltMode maps a resolved topology onto what belongs in
// .beads/config.yaml, which is not the same set of values.
//
// The mode is metadata.json's to record (D1): bd writes it only there, and its
// own validator accepts just "server"|"embedded" for the config.yaml key
// (beads internal/config/yaml_config.go). "proxied-server" there was a second
// topology store holding a value bd rejects — and, because canonicalisation
// also copies config.yaml's mode into metadata when metadata has none, it
// stamped proxied-server onto legacy direct workspaces whose metadata simply
// predates the field.
//
// ConfigState.DoltMode keeps carrying the resolved topology, because it is also
// how the fresh-scope default reaches scopeUsesProxiedDoltMode. Only the write
// drops it.
func canonicalConfigDoltMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), "proxied-server") {
		return ""
	}
	return mode
}

// freshScopeCanonicalDoltMode reports the mode a scope with no persisted
// dolt_mode resolves to: server for an existing Dolt workspace (the
// pre-dolt_mode legacy shape), the fresh proxied-local default otherwise. It
// mirrors the hasDoltMetadata rule in scopeUsesProxiedDoltMode.
func freshScopeCanonicalDoltMode(cityPath string) string {
	if backend, ok, err := contract.ReadMetadataBackend(fsys.OSFS{}, scopeMetadataJSONPath(cityPath)); err == nil && ok && contract.IsDoltBackend(backend) {
		return "server"
	}
	// A doltlite city has no Dolt server and no proxy — its store is the
	// embedded engine under .beads/embeddeddolt. The proxied-local default is a
	// decision about a Dolt process bd manages, and applying it here handed a
	// doltlite city the one binding the ownership classifier reads as a bd-owned
	// proxied scope: bd raised a proxy and a Dolt child over a workspace that is
	// supposed to have neither. doltlite keeps the mode it had before the
	// default flipped.
	if cityUsesDoltliteBeadsBackend(cityPath) {
		return "server"
	}
	return "proxied-server"
}

func desiredRigDoltConfigState(cityPath string, rig config.Rig, cityState contract.ConfigState) contract.ConfigState {
	rig = normalizedRigConfig(cityPath, rig)
	if rig.DoltHost != "" || rig.DoltPort != "" {
		state := contract.ConfigState{
			IssuePrefix:    rig.EffectivePrefix(),
			EndpointOrigin: contract.EndpointOriginExplicit,
			DoltMode:       "server",
		}
		state.DoltHost, state.DoltPort = configuredExternalDoltTargetForRig(rig)
		state.DoltUser = preservedDoltUser(rig.Path, state)
		state.EndpointStatus = preservedEndpointStatus(rig.Path, state, contract.EndpointStatusUnverified)
		return state
	}
	state := inheritedRigDoltConfigState(rig.Path, rig.EffectivePrefix(), cityState)
	// A rig that already carries a dolt_mode keeps it — that is what the
	// embedded and legacy shapes need — but keeping the mode is not a reason to
	// drop the endpoint it inherits. Under a city bound to a Dolt server
	// somebody else runs, an inherited rig config with no dolt.host and no
	// dolt.port is invalid by the canonical contract's own rule, and `gc rig
	// add` wrote exactly that: from then on the whole city refused to start.
	if mode := persistedScopeDoltMode(rig.Path); mode != "" {
		state.DoltMode = mode
	}
	return state
}

func persistedScopeDoltMode(scopeRoot string) string {
	mode, ok, err := contract.ReadDoltMode(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err != nil || !ok {
		return ""
	}
	return strings.TrimSpace(mode)
}

func inheritedRigDoltConfigState(rigPath, prefix string, cityState contract.ConfigState) contract.ConfigState {
	state := contract.ConfigState{
		IssuePrefix:    prefix,
		EndpointOrigin: contract.EndpointOriginInheritedCity,
		DoltMode:       cityState.DoltMode,
	}
	if cityState.EndpointOrigin == contract.EndpointOriginCityCanonical {
		state.DoltHost = cityState.DoltHost
		state.DoltPort = cityState.DoltPort
		state.DoltUser = strings.TrimSpace(cityState.DoltUser)
		state.EndpointStatus = inheritedEndpointStatus(rigPath, state, cityState.EndpointStatus)
		return state
	}
	state.EndpointStatus = contract.EndpointStatusVerified
	return state
}

func wrapInvalidEndpointStateError(scope string, err error) error {
	var invalid *contract.InvalidCanonicalConfigError
	if !errors.As(err, &invalid) {
		return err
	}
	switch scope {
	case "city":
		return fmt.Errorf("invalid canonical city endpoint state in %s: %w", invalid.Path, invalid.Err)
	case "rig":
		return fmt.Errorf("invalid canonical rig endpoint state in %s: %w", invalid.Path, invalid.Err)
	default:
		return err
	}
}

func validateCanonicalCompatDoltDrift(cityPath string, cfg *config.City) error {
	if cfg == nil || !workspaceUsesManagedBdStoreContract(cityPath, cfg.Rigs) {
		return nil
	}
	cityResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, config.EffectiveHQPrefix(cfg))
	if err != nil {
		return wrapInvalidEndpointStateError("city", err)
	}
	cityState := cityResolved.State
	cityCanonical := cityResolved.Kind == contract.ScopeConfigAuthoritative
	compatCityHost, compatCityPort := configuredExternalDoltTargetForCity(cfg.Dolt)
	if cityCanonical {
		switch cityState.EndpointOrigin {
		case contract.EndpointOriginManagedCity:
			if compatCityHost != "" || compatCityPort != "" {
				return fmt.Errorf("deprecated city.toml [dolt] endpoint conflicts with canonical managed city config")
			}
		case contract.EndpointOriginCityCanonical:
			if (compatCityHost != "" || compatCityPort != "") && !sameConfiguredExternalTarget(cityState.DoltHost, cityState.DoltPort, compatCityHost, compatCityPort) {
				return fmt.Errorf("deprecated city.toml [dolt] endpoint drifts from canonical city endpoint")
			}
		}
	}
	for i := range cfg.Rigs {
		rig := normalizedRigConfig(cityPath, cfg.Rigs[i])
		rigResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, rig.Path, rig.EffectivePrefix())
		if err != nil {
			return wrapInvalidEndpointStateError("rig", err)
		}
		rigState := rigResolved.State
		rigCanonical := rigResolved.Kind == contract.ScopeConfigAuthoritative
		if !rigCanonical {
			continue
		}
		compatRigHost, compatRigPort := configuredExternalDoltTargetForRig(cfg.Rigs[i])
		switch rigState.EndpointOrigin {
		case contract.EndpointOriginInheritedCity:
			if cityState.EndpointOrigin == contract.EndpointOriginManagedCity {
				if compatRigHost != "" || compatRigPort != "" {
					return fmt.Errorf("deprecated rig dolt_host/dolt_port conflict with inherited canonical endpoint for rig %q", cfg.Rigs[i].Name)
				}
				break
			}
			if (compatRigHost != "" || compatRigPort != "") && !sameConfiguredExternalTarget(rigState.DoltHost, rigState.DoltPort, compatRigHost, compatRigPort) {
				return fmt.Errorf("deprecated rig dolt_host/dolt_port drift from inherited canonical endpoint for rig %q", cfg.Rigs[i].Name)
			}
		case contract.EndpointOriginExplicit:
			if (compatRigHost != "" || compatRigPort != "") && !sameConfiguredExternalTarget(rigState.DoltHost, rigState.DoltPort, compatRigHost, compatRigPort) {
				return fmt.Errorf("deprecated rig dolt_host/dolt_port drift from canonical endpoint for rig %q", cfg.Rigs[i].Name)
			}
		}
	}
	return nil
}

func sameConfiguredExternalTarget(aHost, aPort, bHost, bPort string) bool {
	return canonicalExternalHost(aHost, aPort) == canonicalExternalHost(bHost, bPort) && strings.TrimSpace(aPort) == strings.TrimSpace(bPort)
}

func configuredExternalDoltTargetForCity(dc config.DoltConfig) (string, string) {
	// Canonical tracked endpoint defaults come only from persisted city config.
	// Env-only GC_DOLT_* overrides remain process-local escape hatches and must
	// not be mirrored into tracked .beads/config.yaml files.
	port := ""
	if dc.Port != 0 {
		port = strconv.Itoa(dc.Port)
	}
	return canonicalExternalHost(dc.Host, port), port
}

func configuredExternalDoltTargetForRig(rig config.Rig) (string, string) {
	port := strings.TrimSpace(rig.DoltPort)
	return canonicalExternalHost(rig.DoltHost, port), port
}

func canonicalExternalHost(host, port string) string {
	host = strings.TrimSpace(host)
	if host == "" && strings.TrimSpace(port) != "" {
		return "127.0.0.1"
	}
	return host
}

func preservedDoltUser(dir string, want contract.ConfigState) string {
	existing, ok, err := contract.ReadConfigState(fsys.OSFS{}, filepath.Join(dir, ".beads", "config.yaml"))
	if err != nil || !ok {
		return ""
	}
	if existing.EndpointOrigin == want.EndpointOrigin {
		return strings.TrimSpace(existing.DoltUser)
	}
	// During migration, preserve legacy external dolt.user when the existing
	// file still lacks gc.endpoint_origin but already points at the same
	// external endpoint we are canonicalizing.
	if existing.EndpointOrigin == "" && (strings.TrimSpace(want.DoltHost) != "" || strings.TrimSpace(want.DoltPort) != "") {
		if strings.TrimSpace(existing.DoltPort) == strings.TrimSpace(want.DoltPort) && canonicalExternalHost(existing.DoltHost, existing.DoltPort) == canonicalExternalHost(want.DoltHost, want.DoltPort) {
			return strings.TrimSpace(existing.DoltUser)
		}
	}
	return ""
}

func preservedEndpointStatus(dir string, want contract.ConfigState, fallback contract.EndpointStatus) contract.EndpointStatus {
	existing, ok, err := contract.ReadConfigState(fsys.OSFS{}, filepath.Join(dir, ".beads", "config.yaml"))
	if err != nil || !ok {
		return fallback
	}
	if existing.EndpointOrigin != want.EndpointOrigin {
		return fallback
	}
	if strings.TrimSpace(existing.DoltHost) != strings.TrimSpace(want.DoltHost) {
		return fallback
	}
	if strings.TrimSpace(existing.DoltPort) != strings.TrimSpace(want.DoltPort) {
		return fallback
	}
	if strings.TrimSpace(existing.DoltUser) != strings.TrimSpace(want.DoltUser) {
		return fallback
	}
	if existing.EndpointStatus == contract.EndpointStatusVerified {
		return contract.EndpointStatusVerified
	}
	return fallback
}

func inheritedEndpointStatus(_ string, _ contract.ConfigState, inherited contract.EndpointStatus) contract.EndpointStatus {
	// Inherited rigs do not own independent endpoint verification state.
	// Their canonical endpoint status is the city endpoint status, even when
	// the local mirrored host/port/user fields need to be normalized.
	return inherited
}

func normalizeScopeDoltConfig(dir string, state contract.ConfigState) error {
	return ensureCanonicalScopeConfigState(fsys.OSFS{}, dir, state)
}

// runProviderProbe runs a "probe" operation against an exec beads script.
// Returns true if the backing service is available (exit 0), false if not
// available (exit 2) or on any error. Unlike runProviderOp, exit 2 means
// "not running" rather than "not needed."
func runProviderProbe(script, cityPath, provider string) bool {
	ctx, cancel := providerLifecycleContext(context.Background(), providerProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, script, "probe")
	cmd.WaitDelay = 2 * time.Second
	prepareProviderOpCommand(cmd)
	if cityPath != "" {
		env, err := providerLifecycleProcessEnvWithError(cityPath, provider)
		if err != nil {
			return false
		}
		cmd.Env = env
	}
	start := time.Now()
	err := cmd.Run()
	traceProviderScriptCall(script, cityPath, []string{"probe"}, start, err)
	return err == nil
}

func providerLifecycleDoltPathEnv(cityPath string) []string {
	cityPath = normalizePathForCompare(cityPath)
	packStateDir := citylayout.PackStateDir(cityPath, "dolt")
	dataDir := filepath.Join(cityPath, ".beads", "dolt")
	return []string{
		"GC_PACK_STATE_DIR=" + packStateDir,
		"GC_DOLT_DATA_DIR=" + dataDir,
		"GC_DOLT_LOG_FILE=" + filepath.Join(packStateDir, "dolt.log"),
		"GC_DOLT_STATE_FILE=" + filepath.Join(packStateDir, "dolt-provider-state.json"),
		"GC_DOLT_PID_FILE=" + filepath.Join(packStateDir, "dolt.pid"),
		"GC_DOLT_LOCK_FILE=" + filepath.Join(packStateDir, "dolt.lock"),
		"GC_DOLT_CONFIG_FILE=" + filepath.Join(packStateDir, "dolt-config.yaml"),
	}
}

func providerLifecycleProcessEnvWithError(cityPath, provider string) ([]string, error) {
	if strings.TrimSpace(cityPath) == "" {
		return nil, nil
	}
	cityPath = normalizePathForCompare(cityPath)
	if _, _, err := providerScopeOwnership(cityPath, cityPath); err != nil {
		return nil, err
	}
	// The base env passes this process's GC_SESSION_ID through. City
	// infrastructure scoping depends on it: an agent's gc autostarts the store
	// via the provider script (gc-beads-bd.sh start -> gc dolt-state
	// start-managed), and that inner gc knows it was started from a session,
	// and so scopes the Dolt server, only through this variable. Pinned by
	// TestProviderLifecycleEnvCarriesSessionIdentity.
	env, err := cityRuntimeProcessEnvWithError(cityPath)
	if err != nil {
		return nil, err
	}
	return providerLifecycleProcessEnvFromBase(cityPath, provider, env)
}

// providerLifecycleProcessEnvForScopeInitWithError builds the process env a
// provider's per-scope init runs under. A city-projection failure is fatal: gc
// owns the projection for every backend it implements, so an error here means
// the city's own store is unresolvable and initializing a scope against a
// half-built environment would put beads somewhere nobody chose.
func providerLifecycleProcessEnvForScopeInitWithError(cityPath, scopeRoot, provider string) ([]string, error) {
	env, err := providerLifecycleProcessEnvWithError(cityPath, provider)
	if err != nil {
		return nil, err
	}
	if providerUsesBdStoreContract(provider) && scopeRuntimeEnvIndependentOfCityProjection(cityPath, scopeRoot) {
		env = providerLifecycleIndependentScopeInitEnv(cityPath, scopeRoot, env)
	}
	return env, nil
}

// withProxiedInitIdleTimeout adds the idle timeout gc resolved for scopeRoot
// to the env of a provider `init` op; the script's proxied init arms refuse to
// run without it rather than fall back to an idle policy nobody configured.
// Only init carries it: start, health, recover and stop never resolve the
// value, so a bad one cannot fail them and they read no config for it.
func withProxiedInitIdleTimeout(env []string, cityPath, scopeRoot, provider string) ([]string, error) {
	if !providerUsesBdStoreContract(provider) {
		return env, nil
	}
	idle, err := resolveScopeProxiedIdleTimeout(cityPath, scopeRoot, os.Stderr)
	if err != nil {
		return nil, err
	}
	return overlayEnvEntries(env, map[string]string{config.ProxiedIdleTimeoutEnv: idle.BdFlagValue()}), nil
}

func providerLifecycleIndependentScopeInitEnv(cityPath, scopeRoot string, env []string) []string {
	cityPath = normalizePathForCompare(cityPath)
	overrides := map[string]string{}
	applyLegacyRigScopeInitDoltEnv(overrides, cityPath, scopeRoot)
	return overlayEnvEntries(env, overrides)
}

func scopeRuntimeEnvIndependentOfCityProjection(cityPath, scopeRoot string) bool {
	if strings.TrimSpace(cityPath) == "" || samePath(cityPath, scopeRoot) {
		return false
	}
	var explicitRig *config.Rig
	if cfg, err := loadCityConfig(cityPath, io.Discard); err == nil && cfg != nil {
		explicitRig = rigConfigForScopeRoot(cityPath, scopeRoot, cfg.Rigs)
	}
	return rigRuntimeEnvIndependentOfCityProjection(cityPath, scopeRoot, explicitRig)
}

func applyLegacyRigScopeInitDoltEnv(env map[string]string, cityPath, scopeRoot string) {
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil || cfg == nil {
		return
	}
	explicitRig := rigConfigForScopeRoot(cityPath, scopeRoot, cfg.Rigs)
	if explicitRig == nil || (explicitRig.DoltHost == "" && explicitRig.DoltPort == "") {
		return
	}
	target := applyLegacyRigExternalTarget(env, *explicitRig)
	clearProjectedDoltPasswordEnv(env)
	applyResolvedDoltAuthEnv(env, scopeRoot, "")
	mirrorBeadsDoltScopeEnv(env, target)
}

func providerLifecycleProcessEnvFromBase(cityPath, provider string, env []string) ([]string, error) {
	if !providerUsesBdStoreContract(provider) {
		return env, nil
	}
	// Strict, before any early branch: this env is what gc hands the provider
	// script, and bd re-invokes gc through it. An unverifiable GC_BIN here is a
	// refusal, not a warning. The legacy-only bd runners (bd_env.go's managed
	// retry runner, gcExecStoreEnv, recoverManagedBDCommand) degrade instead —
	// see pinBdGCEnvironmentBestEffort.
	gcBin, err := resolveProviderLifecycleGCBinary()
	if err != nil {
		return nil, fmt.Errorf("resolve invoking gc executable: %w", err)
	}
	if gcBin != "" {
		env = pinInvokingGCBinary(env, gcBin)
	}
	if entry, owned, err := providerScopeOwnership(cityPath, cityPath); err == nil && owned && entry.State == providerScopeInitializing {
		envMap := runtimeEnvEntriesToMap(env)
		envMap["GC_BEADS_TRANSPORT"] = entry.Intent.Transport
		envMap["GC_BEADS_TARGET"] = entry.Intent.Target
		if entry.Intent.Target == "external" {
			applyPendingProviderExternalEndpoint(cityPath, entry.Intent, envMap)
		}
		if entry.Intent.Transport == "proxied" {
			applyProxiedDoltEnv(envMap)
			// A journaled, initializing scope is gc-owned by construction.
			applyProxiedSharedServerOptOut(envMap)
		}
		return mergeRuntimeEnv(nil, envMap), nil
	}
	if scopeUsesProxiedDoltMode(cityPath, cityPath) {
		envMap := runtimeEnvEntriesToMap(env)
		applyProxiedDoltEnv(envMap)
		if external, err := proxiedScopeHasExternalUpstream(cityPath); err != nil {
			return nil, err
		} else if external {
			overrides, err := inheritedProviderExternalEndpointEnv(cityPath, providerScopeIntent{Transport: "proxied", Target: "external"})
			if err != nil {
				return nil, err
			}
			for key, value := range overrides {
				envMap[key] = value
			}
		}
		return mergeRuntimeEnv(nil, envMap), nil
	}
	if target, ok := externalDoltEnvOverrideTarget(); ok {
		envMap := runtimeEnvEntriesToMap(env)
		// An explicit external endpoint owns the child bd connection. Clear
		// every inherited host/port/socket variant before projecting the
		// canonical target so stale values cannot override a Unix socket.
		for _, key := range []string{
			"GC_DOLT_HOST", "GC_DOLT_PORT",
			"BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT", "BEADS_DOLT_SERVER_SOCKET",
		} {
			delete(envMap, key)
		}
		if target.Socket != "" {
			envMap["BEADS_DOLT_SERVER_SOCKET"] = target.Socket
		} else {
			envMap["GC_DOLT_HOST"] = target.Host
			envMap["GC_DOLT_PORT"] = target.Port
			envMap["BEADS_DOLT_SERVER_HOST"] = target.Host
			envMap["BEADS_DOLT_SERVER_PORT"] = target.Port
		}
		return mergeRuntimeEnv(nil, envMap), nil
	}
	if cityUsesDoltliteBeadsBackend(cityPath) {
		env = removeEnvKey(env, "GC_BEADS_BACKEND")
		env = removeEnvKey(env, "BEADS_BACKEND")
		env = append(env, "GC_BEADS_BACKEND=doltlite", "BEADS_BACKEND=doltlite")
		envMap := runtimeEnvEntriesToMap(env)
		clearProjectedDoltEnv(envMap)
		return mergeRuntimeEnv(nil, envMap), nil
	}
	if target, ok := externalDoltEnvOverrideTarget(); ok && target.Socket != "" {
		env = removeEnvKey(env, "GC_DOLT_HOST")
		env = removeEnvKey(env, "GC_DOLT_PORT")
		env = removeEnvKey(env, "BEADS_DOLT_SERVER_HOST")
		env = removeEnvKey(env, "BEADS_DOLT_SERVER_PORT")
		env = append(env, "BEADS_DOLT_SERVER_SOCKET="+target.Socket)
	}
	for _, key := range []string{
		"GC_PACK_STATE_DIR",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_LOG_FILE",
		"GC_DOLT_STATE_FILE",
		"GC_DOLT_PID_FILE",
		"GC_DOLT_LOCK_FILE",
		"GC_DOLT_CONFIG_FILE",
		"GC_DOLT_ARCHIVE_LEVEL",
		"GC_DOLT_AUTO_GC_ENABLED",
		"GC_DOLT_MAX_CONNECTIONS",
		"GC_DOLT_READ_TIMEOUT_MILLIS",
		"GC_DOLT_WRITE_TIMEOUT_MILLIS",
		"GC_DOLT_LOCK_RELEASE_TIMEOUT_MS",
		"BEADS_DOLT_SERVER_SOCKET",
	} {
		env = removeEnvKey(env, key)
	}
	env = append(env, providerLifecycleDoltPathEnv(cityPath)...)
	if target, ok, err := canonicalScopeDoltTarget(cityPath, cityPath); err == nil && ok && target.Socket != "" {
		env = removeEnvKey(env, "GC_DOLT_HOST")
		env = removeEnvKey(env, "GC_DOLT_PORT")
		env = append(env, "BEADS_DOLT_SERVER_SOCKET="+target.Socket)
	}
	// Strip any inherited test-mode env unconditionally so a stray
	// GC_MANAGED_DOLT_TEST_MODE=1 in a production parent shell can never
	// reach child managed-dolt processes. Only Go test binaries
	// (managedDoltTestMode()) get the variable re-injected. Gating on
	// managedDoltTestModeEnabled() — which also honors the env var itself —
	// would have re-injected the stray value, defeating the guard
	// (gastownhall/gascity#2313 follow-up M1).
	env = removeEnvKey(env, managedDoltTestModeEnv)
	env = removeEnvKey(env, managedDoltTestParentPIDEnv)
	if managedDoltTestMode() {
		env = append(env,
			managedDoltTestModeEnv+"=1",
			managedDoltTestParentPIDEnv+"="+managedDoltTestParentPIDString(),
		)
	}
	// Propagate archive_level from city config so the managed dolt
	// server inherits it without shell-script changes.
	if v, ok := cityDoltConfigs.Load(cityPath); ok {
		dc, _ := v.(config.DoltConfig)
		if dc.ArchiveLevel != nil {
			env = append(env, fmt.Sprintf("GC_DOLT_ARCHIVE_LEVEL=%d", *dc.ArchiveLevel))
		}
		if dc.AutoGCEnabled != nil {
			env = append(env, fmt.Sprintf("GC_DOLT_AUTO_GC_ENABLED=%t", *dc.AutoGCEnabled))
		}
		if dc.MaxConnections > 0 {
			env = append(env, fmt.Sprintf("GC_DOLT_MAX_CONNECTIONS=%d", dc.MaxConnections))
		}
		if dc.ReadTimeoutMillis > 0 {
			env = append(env, fmt.Sprintf("GC_DOLT_READ_TIMEOUT_MILLIS=%d", dc.ReadTimeoutMillis))
		}
		if dc.WriteTimeoutMillis > 0 {
			env = append(env, fmt.Sprintf("GC_DOLT_WRITE_TIMEOUT_MILLIS=%d", dc.WriteTimeoutMillis))
		}
		// Unlike the fields above, GC_DOLT_WAIT_TIMEOUT is not stripped
		// unconditionally: an ambient value is the only way this was
		// configurable before the city field existed, so a city that stays
		// silent must keep inheriting it rather than silently reverting to
		// the managed default. Strip at the point of projection so the city
		// still wins where it speaks, without leaving a duplicate key.
		if dc.WaitTimeoutSeconds > 0 {
			env = removeEnvKey(env, "GC_DOLT_WAIT_TIMEOUT")
			env = append(env, fmt.Sprintf("GC_DOLT_WAIT_TIMEOUT=%d", dc.WaitTimeoutSeconds))
		}
		// An explicit "0s" is meaningful (probe once, no wait), so gate on
		// field presence rather than a non-zero duration.
		if dc.DoltLockReleaseTimeout != "" {
			env = append(env, fmt.Sprintf("GC_DOLT_LOCK_RELEASE_TIMEOUT_MS=%d", dc.DoltLockReleaseTimeoutDuration().Milliseconds()))
		}
	}
	// `gc start` runs in the user's shell, which doesn't see vars set
	// only via `launchctl setenv` — those live in launchd's domain.
	// Fall back to launchctl-getenv so the managed dolt server's log
	// level honors `launchctl setenv GC_DOLT_LOGLEVEL` even when the
	// shell hasn't `export`ed it. The supervisor's reconcile path
	// runs the same lookup; either source delivers the value.
	const loglevelPrefix = "GC_DOLT_LOGLEVEL="
	loglevelInEnv := false
	for _, entry := range env {
		if strings.HasPrefix(entry, loglevelPrefix) {
			loglevelInEnv = true
			break
		}
	}
	if !loglevelInEnv {
		if val := providerLifecycleLaunchctlGetenv("GC_DOLT_LOGLEVEL"); val != "" {
			env = append(env, loglevelPrefix+val)
		}
	}
	return env, nil
}

// applyPendingProviderExternalEndpoint supplies the selector endpoint for a
// pending provider-owned scope. The in-process registration serves the first
// init; a later process may explicitly provide the same endpoint through the
// existing GC_DOLT_HOST/PORT environment integration. Neither path writes
// endpoint state to city.toml.
func applyPendingProviderExternalEndpoint(cityPath string, intent providerScopeIntent, env map[string]string) {
	host, port := "", ""
	socket := ""
	// A selector registration is the active init process's one-shot binding.
	// It predates any provider metadata, so it must outrank the legacy city
	// config cache which can still contain a prior [dolt] endpoint.
	if value, ok := selectorExternalInitOptions.Load(normalizePathForCompare(cityPath)); ok {
		if opts, ok := value.(hostedDoltInitOptions); ok && strings.EqualFold(strings.TrimSpace(opts.Target), "external") {
			host = strings.TrimSpace(opts.Host)
			port = strings.TrimSpace(opts.Port)
		}
	}
	if host == "" || port == "" {
		// GC_DOLT_HOST/PORT and BEADS_DOLT_SERVER_SOCKET are the established
		// explicit gc start retry inputs. A pending selector has no durable
		// city endpoint, so they must win a retained legacy cache entry. The
		// socket is read through the native-open env guard: a concurrent
		// scope's native open projects its own socket for the open's length.
		explicitHost := strings.TrimSpace(os.Getenv(envDoltHost))
		explicitPort := strings.TrimSpace(os.Getenv(envDoltPort))
		if explicitHost != "" && explicitPort != "" {
			host, port = explicitHost, explicitPort
		} else {
			socket = strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_DOLT_SERVER_SOCKET"))
		}
	}
	if socket == "" && (host == "" || port == "") {
		// The pending record's own endpoint. It ranks below an explicit retry
		// input so an operator can still correct a wrong upstream, and above
		// the legacy city cache because it names this scope specifically.
		if journaled := pendingProviderScopeEndpoint(cityPath, cityPath); journaled.Host != "" && journaled.Port != "" {
			host, port = journaled.Host, journaled.Port
		}
	}
	if socket == "" && (host == "" || port == "") {
		// The city cache remains a compatibility fallback only when this
		// process supplied no retry endpoint.
		if value, ok := cityDoltConfigs.Load(normalizePathForCompare(cityPath)); ok {
			if cfg, ok := value.(config.DoltConfig); ok {
				host = strings.TrimSpace(cfg.Host)
				if cfg.Port > 0 {
					port = strconv.Itoa(cfg.Port)
				}
			}
		}
	}
	if socket == "" && (host == "" || port == "") {
		if target, ok := externalDoltEnvOverrideTarget(); ok {
			socket = strings.TrimSpace(target.Socket)
			if socket == "" {
				host, port = strings.TrimSpace(target.Host), strings.TrimSpace(target.Port)
			}
		}
	}
	// A pending external binding is the only endpoint authority for this child.
	// Clear both direct and proxy forms before projecting the selected transport,
	// so a stale parent selector cannot turn a direct scope into a proxy (or the
	// reverse).
	for _, key := range []string{
		"GC_DOLT_HOST", "GC_DOLT_PORT", "BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_SOCKET", "BEADS_DOLT_AUTO_START",
		"GC_BEADS_PROXY_EXTERNAL_HOST", "GC_BEADS_PROXY_EXTERNAL_PORT", "GC_BEADS_PROXY_EXTERNAL_SOCKET",
		"GC_DOLT_DATA_DIR", "GC_DOLT_LOG_FILE", "GC_DOLT_STATE_FILE",
		"GC_DOLT_PID_FILE", "GC_DOLT_LOCK_FILE", "GC_DOLT_CONFIG_FILE",
	} {
		delete(env, key)
	}
	proxied := intent.Transport == "proxied"
	if socket != "" && (host == "" || port == "") {
		if proxied {
			env["GC_BEADS_PROXY_EXTERNAL_SOCKET"] = socket
		} else {
			env["BEADS_DOLT_SERVER_SOCKET"] = socket
		}
		return
	}
	if host == "" || port == "" {
		return
	}
	if proxied {
		env["GC_BEADS_PROXY_EXTERNAL_HOST"] = host
		env["GC_BEADS_PROXY_EXTERNAL_PORT"] = port
		return
	}
	env["GC_DOLT_HOST"] = host
	env["GC_DOLT_PORT"] = port
	env["BEADS_DOLT_SERVER_HOST"] = host
	env["BEADS_DOLT_SERVER_PORT"] = port
}

func runtimeEnvEntriesToMap(environ []string) map[string]string {
	out := make(map[string]string, len(environ))
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if ok && key != "" {
			out[key] = value
		}
	}
	return out
}

// providerSemaphoreHolder marks a context as already holding one city's
// lifecycle slot. The slot is a cap-1 channel with no reentrancy of its own, so
// a nested acquire for the same city cannot be granted: it blocks until its own
// budget expires and then reports a queueing failure for work its own holder is
// in the middle of. A legacy city's health ran into exactly that when one of its
// rigs was provider-owned — the post-recover readiness re-check takes the slot
// health is holding — and reported the store not ready 60s after the managed
// server had come back.
type providerSemaphoreHolder struct{ city string }

// withHeldProviderSemaphore records the slot the caller just took, for the
// lifetime of the release it is deferring.
func withHeldProviderSemaphore(ctx context.Context, cityPath string) context.Context {
	return context.WithValue(ctx, providerSemaphoreHolder{normalizePathForCompare(cityPath)}, struct{}{})
}

func holdsProviderSemaphore(ctx context.Context, cityPath string) bool {
	if ctx == nil {
		return false
	}
	return ctx.Value(providerSemaphoreHolder{normalizePathForCompare(cityPath)}) != nil
}

// acquireProviderSemaphore returns a per-city semaphore channel and waits
// until a slot is available or ctx is canceled. Call the returned function to
// release. Semaphore entries intentionally live for the process lifetime:
// deleting an entry while a lifecycle operation is still running would allow a
// second channel for the same city and break serialization. The map is bounded
// by city roots seen by this controller process.
// This serializes lifecycle operations per city to prevent thundering herd
// when dolt bounces: without this, concurrent health checks all trigger
// recovery simultaneously, spawning a storm of processes that overwhelm
// dolt on restart.
func acquireProviderSemaphore(ctx context.Context, cityPath string) (func(), error) {
	cityPath = normalizePathForCompare(cityPath)
	if holdsProviderSemaphore(ctx, cityPath) {
		// The slot is already this caller's. Queueing behind itself can only end
		// at the deadline, and releasing on the way out would hand the slot to a
		// waiter while the outer operation is still running.
		return func() {}, nil
	}
	v, _ := providerOpSemaphores.LoadOrStore(cityPath, make(chan struct{}, 1))
	sem := v.(chan struct{})
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for provider lifecycle slot for %q: %w", cityPath, ctx.Err())
	}
}

func acquireProviderSemaphoreForOp(cityPath, op string) (func(), error) {
	return acquireProviderSemaphoreForOpContext(context.Background(), cityPath, op)
}

func acquireProviderSemaphoreForOpContext(parent context.Context, cityPath, op string) (func(), error) {
	return acquireProviderSemaphoreForOpTimeout(parent, cityPath, providerOpTimeout(op))
}

// acquireProviderSemaphoreForOpTimeout bounds the wait for a city's lifecycle
// slot by the same budget the operation itself gets, so a proxied scope's
// wider readiness budget is not clipped by a narrower queueing deadline.
func acquireProviderSemaphoreForOpTimeout(parent context.Context, cityPath string, timeout time.Duration) (func(), error) {
	ctx, cancel := providerLifecycleContext(parent, timeout)
	release, err := acquireProviderSemaphore(ctx, cityPath)
	if err != nil {
		cancel()
		return nil, err
	}
	return func() {
		release()
		cancel()
	}, nil
}

// providerOpTimeout returns the context timeout for a given lifecycle
// operation. The "start", "recover", and "init" operations get a longer
// timeout: dolt server startup can take 30+ seconds for large data dirs, and
// initializing a rig's bead store can likewise exceed 30s when it creates or
// migrates a database on a busy shared dolt server. Under the old 30s budget,
// init of an existing-but-unmigrated rig DB during a config reload was
// SIGKILLed, leaving the supervisor "keeping old config" so newly configured
// rigs never came online. All other operations use 30s.
var providerOpTimeout = func(op string) time.Duration {
	switch op {
	case "start", "recover", "init":
		return 120 * time.Second
	default:
		return 30 * time.Second
	}
}

// providerOwnedProxiedOpMinTimeout floors the readiness budget for a bd-owned
// proxied scope. The single `bd ping` that serves as readiness opens beads'
// UOW provider, which waits up to 15s for the proxy endpoint and then up to
// 30s for the Dolt child to report ready — about 45s on a cold start. The
// generic 30s budget SIGKILLs that wait partway through and reports a failure
// for a store that was about to come up.
const providerOwnedProxiedOpMinTimeout = 60 * time.Second

// providerOwnedOpTimeout returns the context timeout for a provider-owned
// lifecycle operation. Direct scopes keep the generic budget; a proxied scope
// raises the readiness operations to providerOwnedProxiedOpMinTimeout.
func providerOwnedOpTimeout(op string, proxied bool) time.Duration {
	timeout := providerOpTimeout(op)
	if !proxied {
		return timeout
	}
	switch op {
	case "start", "ensure-ready", "health", "probe", "recover":
		if timeout < providerOwnedProxiedOpMinTimeout {
			return providerOwnedProxiedOpMinTimeout
		}
	}
	return timeout
}

// runProviderOp runs a lifecycle operation against an exec beads script.
// Exit 2 = not needed (treated as success, no-op). Used for start,
// init, health, recover, and stop operations.
// cityPath is exported via the canonical city runtime env so scripts can
// locate the city root and runtime directories.
func runProviderOp(script, cityPath string, args ...string) error {
	if cityPath == "" {
		return runProviderOpWithEnv(script, nil, args...)
	}
	env, err := cityRuntimeProcessEnvWithError(cityPath)
	if err != nil {
		return err
	}
	return runProviderOpWithEnv(script, env, args...)
}

func runProviderOpWithEnv(script string, environ []string, args ...string) error {
	return runProviderOpWithEnvContext(context.Background(), script, environ, args...)
}

func runProviderOpWithEnvContext(parent context.Context, script string, environ []string, args ...string) error {
	op := ""
	if len(args) > 0 {
		op = args[0]
	}
	ctx, cancel := providerLifecycleContext(parent, providerOpTimeout(op))
	defer cancel()

	cmd := exec.CommandContext(ctx, script, args...)
	cmd.WaitDelay = 2 * time.Second
	prepareProviderOpCommand(cmd)
	if len(environ) > 0 {
		cmd.Env = environ
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	traceProviderScriptCall(script, providerScriptTraceDir(environ), args, start, err)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("exec beads %s: %w", args[0], ctxErr)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 2 {
			return nil // Not needed
		}
		// Detect missing script or missing dolt binary.
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("exec beads %s: provider script not found (%s); run \"gc doctor\" for diagnostics", args[0], script)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if args[0] == "recover" && exitErr != nil && exitErr.ExitCode() == managedDoltDeferredExitCode {
			return &providerRecoverDeferredError{msg: fmt.Sprintf("exec beads %s: %s", args[0], msg)}
		}
		return fmt.Errorf("exec beads %s: %s", args[0], msg)
	}
	return nil
}

// providerRecoverDeferredError is a provider recover that failed only because
// the restart of a live server is deferred (managedDoltDeferredExitCode). The
// server was not stopped, so a command against it may still be retried.
type providerRecoverDeferredError struct{ msg string }

func (e *providerRecoverDeferredError) Error() string { return e.msg }

// providerInitBaseEnvWithoutCity is the env a provider's bd init runs with when
// no city path is known: gc's process env without bd's migrate consent or a bd
// remote selector, and with bd's personal-remote opt-out pinned on, as every
// bd child env gc builds.
func providerInitBaseEnvWithoutCity() []string {
	return beads.WithoutBDAmbientRemotes(beads.WithoutBDMigrateConsentEnv(os.Environ()))
}
