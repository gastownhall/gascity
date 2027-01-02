package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/orders"
)

type (
	orderStoreResolver  func(orders.Order) (beads.OrdersStore, error)
	orderStoresResolver func(orders.Order) ([]beads.OrdersStore, error)
)

// orderFrontDoorsForStores wraps a federation of raw stores (the dispatcher's
// city + rig scopes) as order front doors for the mixed orders+graph reads
// (LastRunAcross / CursorAcross). Each store is used as BOTH the orders leg and
// the graph leg: on a single-store city the order-tracking beads and the
// wisp/molecule roots are colocated, so the two legs wrap one store and the
// union deduplicates to a single read — byte-identical to the pre-split behavior.
// Under a graph-store split the dispatcher's per-scope store resolution would
// supply a distinct graph leg; that resolution is a separate concern from this
// front-door construction.
func orderFrontDoorsForStores(stores []beads.Store) []*orders.Store {
	out := make([]*orders.Store, 0, len(stores))
	for _, s := range stores {
		out = append(out, orders.NewStoreWithGraph(beads.OrdersStore{Store: s}, beads.GraphStore{Store: s}))
	}
	return out
}

// orderFrontDoorsForTypedStores is orderFrontDoorsForStores over already
// class-typed orders stores (the per-order resolution outputs), preserving the
// same orders-leg/graph-leg pairing.
func orderFrontDoorsForTypedStores(stores []beads.OrdersStore) []*orders.Store {
	out := make([]*orders.Store, 0, len(stores))
	for _, s := range stores {
		out = append(out, orders.NewStoreWithGraph(s, beads.GraphStore(s)))
	}
	return out
}

// rawOrderStores returns the underlying stores of a typed orders-store slice for
// the ONE remaining raw federated read: bdCursorAcrossStores, which reads the
// order:<name> event-cursor labels the dispatcher stamps on wisp/molecule roots
// (a graph-class residual read, tracked separately from the typed Cursor path).
// The typed LastRun/Cursor reads no longer unwrap — they take order front doors.
func rawOrderStores(stores []beads.OrdersStore) []beads.Store {
	out := make([]beads.Store, len(stores))
	for i, s := range stores {
		out[i] = s.Store
	}
	return out
}

type orderTrackingSweepTarget struct {
	target execStoreTarget
	label  string
}

// orderTrackingSweepScopedStore wraps one store in the multi-scope order-tracking
// sweep (city + every rig) with its scope label and dedup key. The sweep is a
// federated READ/close across heterogeneous scopes — the orders federated-read
// exception (analogous to the by-id sweep) — so it carries a bare beads.Store
// rather than a beads.OrdersStore: the sweep iterates a []beads.Store and
// recovers each store's label/key via a structural type assertion
// (orderTrackingSweepStoreKey / orderTrackingSweepStoreLabel), which would not
// promote through the OrdersStore wrapper. Per-order resolution (openOrderStoreForOrder,
// cachedOrderStoresResolver) IS strongly typed as beads.OrdersStore; only this
// federated sweep enumeration stays beads.Store by design.
type orderTrackingSweepScopedStore struct {
	beads.Store
	label string
	key   string
}

func (s orderTrackingSweepScopedStore) orderTrackingSweepLabel() string {
	return s.label
}

func (s orderTrackingSweepScopedStore) orderTrackingSweepKey() string {
	return s.key
}

// DeleteBatch forwards the wrapped store's batch delete. Embedding a bare
// beads.Store hides BatchDeleter, so without it the retention prune deleted one
// bead at a time, two dep reads and a delete each, where a batch is one bd call
// that also tolerates ids already gone. beads.As finds the capability through a
// class handle the wrapped store may be.
func (s orderTrackingSweepScopedStore) DeleteBatch(ids []string) error {
	deleter, ok := beads.As[beads.BatchDeleter](s.Store)
	if !ok {
		return beads.ErrBatchDeleteUnsupported
	}
	return deleter.DeleteBatch(ids)
}

func openOrderStoreForOrder(cityPath string, cfg *config.City, a orders.Order, stderr io.Writer, cmdName string) (beads.OrdersStore, int) {
	target, err := resolveOrderStoreTarget(cityPath, cfg, a)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return beads.OrdersStore{}, 1
	}
	store, err := openStoreAtForCity(target.ScopeRoot, cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err)                   //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
		return beads.OrdersStore{}, 1
	}
	return beads.OrdersStore{Store: store}, 0
}

func resolveOrderStoreTarget(cityPath string, cfg *config.City, a orders.Order) (execStoreTarget, error) {
	if strings.TrimSpace(a.Rig) == "" {
		prefix := ""
		if cfg != nil {
			prefix = config.EffectiveHQPrefix(cfg)
		}
		return execStoreTarget{ScopeRoot: cityPath, ScopeKind: "city", Prefix: prefix}, nil
	}
	if cfg == nil {
		return execStoreTarget{}, fmt.Errorf("rig-scoped order %q requires city config", a.ScopedName())
	}
	if strings.TrimSpace(a.Pool) != "" {
		pool, err := qualifyOrderPool(a, cfg)
		if err != nil {
			return execStoreTarget{}, err
		}
		if !strings.Contains(pool, "/") {
			return execStoreTarget{
				ScopeRoot: cityPath,
				ScopeKind: "city",
				Prefix:    config.EffectiveHQPrefix(cfg),
			}, nil
		}
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	rig, ok := rigByName(cfg, a.Rig)
	if !ok {
		return execStoreTarget{}, fmt.Errorf("rig %q not found in %s", a.Rig, filepath.Join(cityPath, "city.toml"))
	}
	if strings.TrimSpace(rig.Path) == "" {
		return execStoreTarget{}, fmt.Errorf("rig %q is declared but has no path binding — run `gc rig add <dir> --name %s` to bind it before dispatching rig-scoped orders", rig.Name, rig.Name)
	}
	return execStoreTarget{
		ScopeRoot: rig.Path,
		ScopeKind: "rig",
		Prefix:    rig.EffectivePrefix(),
		RigName:   rig.Name,
	}, nil
}

func resolveOrderExecTarget(cityPath string, cfg *config.City, a orders.Order) (execStoreTarget, error) {
	return resolveOrderStoreTarget(cityPath, cfg, a)
}

func orderStoreTargetKey(target execStoreTarget) string {
	return target.ScopeKind + "\x00" + filepath.Clean(target.ScopeRoot)
}

func orderExecEnvWithError(cityPath string, cfg *config.City, target execStoreTarget, a orders.Order, vars map[string]string) ([]string, error) {
	if err := validateOrderExecEnvOverrides(a); err != nil {
		return nil, err
	}
	var env map[string]string
	var err error
	if target.ScopeKind == "rig" {
		env, err = bdRuntimeEnvForRigWithError(cityPath, cfg, target.ScopeRoot)
	} else {
		env, err = bdRuntimeEnvWithError(cityPath)
		env["BEADS_DIR"] = filepath.Join(target.ScopeRoot, ".beads")
	}
	if err != nil {
		return nil, fmt.Errorf("building order env for %s: %w", a.ScopedName(), err)
	}
	env["GC_STORE_ROOT"] = target.ScopeRoot
	env["GC_STORE_SCOPE"] = target.ScopeKind
	env["GC_BEADS_PREFIX"] = target.Prefix
	// Tag every bd interaction this exec order produces with the order's
	// name so audit logs and the dashboard can attribute housekeeping
	// activity to the responsible order rather than an ambient identity.
	if name := strings.TrimSpace(a.Name); name != "" {
		env["BEADS_ACTOR"] = "order:" + name
	}
	if target.ScopeKind == "rig" {
		env["GC_RIG"] = target.RigName
		env["GC_RIG_ROOT"] = target.ScopeRoot
	} else {
		env["GC_RIG"] = ""
		env["GC_RIG_ROOT"] = ""
	}
	if a.Source != "" {
		env["ORDER_DIR"] = filepath.Dir(a.Source)
	}
	if a.FormulaLayer != "" {
		packDir := filepath.Dir(a.FormulaLayer)
		env["PACK_DIR"] = packDir
		env["GC_PACK_DIR"] = packDir

		packName := filepath.Base(packDir)
		if packName != "." && packName != string(filepath.Separator) {
			env["GC_PACK_NAME"] = packName
			env["GC_PACK_STATE_DIR"] = citylayout.PackStateDir(cityPath, packName)
		}
	}
	if a.Rig != "" && target.RigName == "" {
		env["GC_RIG"] = a.Rig
	}
	applyOrderExecCanonicalDoltEnv(cityPath, target.ScopeRoot, env)
	ensureProjectedDoltEnvExplicit(env)
	// Carry the controller's GitHub CLI auth token into the exec order so its
	// `gh` calls authenticate. Projected before the [order.env] loop below so an
	// order can still scope its own GH_TOKEN; see projectGitHubTokenExecEnv.
	projectGitHubTokenExecEnv(env)
	// Same for the HTTP beads credential command, so condition checks that call
	// bd reach an HTTP store authenticated; see projectBeadsHTTPTokenCommandExecEnv.
	projectBeadsHTTPTokenCommandExecEnv(env)
	// An http (library-extension) city's orders also get the controller's
	// absolute credentials file (see projectLibraryBackendOrderEnv).
	var rigs []config.Rig
	if cfg != nil {
		rigs = cfg.Rigs
	}
	if err := applyLibraryBackendCredentialEnv(env, cityPath, rigs, projectLibraryBackendOrderEnv); err != nil {
		return nil, fmt.Errorf("building order env for %s: %w", a.ScopedName(), err)
	}
	// Order-supplied [order.env] entries take effect last so they can tune
	// non-controller thresholds (e.g. raising GC_DOCTOR_LATENCY_WARN_S for a
	// noisy city) without editing the order's shell scripts or the parent
	// process environment.
	for k, v := range a.Env {
		env[k] = v
	}
	// Dispatch-time vars (webhook rule args / `gc order run --var`) overlay
	// last so the args channel reaches an exec order's process. Reserved-key
	// namespacing/guarding for these dynamic vars is deferred (see the design's
	// R4); the static [order.env] guard above is unchanged.
	for k, v := range vars {
		env[k] = v
	}
	return mergeRuntimeEnv(nil, env), nil
}

func validateOrderExecEnvOverrides(a orders.Order) error {
	return orders.ValidateExecEnvOverrides(a)
}

func isReservedOrderExecEnvKey(key string) bool {
	return orders.IsReservedExecEnvKey(key)
}

func orderTriggerOptions(cityPath string, cfg *config.City, a orders.Order) (orders.TriggerOptions, error) {
	if a.Trigger != "condition" || strings.TrimSpace(cityPath) == "" {
		return orders.TriggerOptions{}, nil
	}
	target, err := resolveOrderExecTarget(cityPath, cfg, a)
	if err != nil {
		return orders.TriggerOptions{}, err
	}
	return orderTriggerOptionsForTarget(cityPath, cfg, target, a)
}

func orderTriggerOptionsForTarget(cityPath string, cfg *config.City, target execStoreTarget, a orders.Order) (orders.TriggerOptions, error) {
	if a.Trigger != "condition" || strings.TrimSpace(cityPath) == "" {
		return orders.TriggerOptions{}, nil
	}
	env, err := orderExecEnvWithError(cityPath, cfg, target, a, nil)
	if err != nil {
		return orders.TriggerOptions{}, err
	}
	return orders.TriggerOptions{
		ConditionDir:     target.ScopeRoot,
		ConditionEnv:     env,
		ConditionTimeout: a.CheckTimeoutOrDefault(),
	}, nil
}

func applyOrderExecCanonicalDoltEnv(cityPath, scopeRoot string, env map[string]string) {
	if env == nil {
		return
	}
	if strings.TrimSpace(scopeRoot) == "" {
		scopeRoot = cityPath
	}
	if scopeStoreIsExternallyBoundBestEffort(cityPath, scopeRoot) {
		return
	}
	target, ok, err := canonicalScopeDoltTarget(cityPath, scopeRoot)
	if err != nil {
		if applyOrderExecManagedDoltFallback(cityPath, scopeRoot, env, err) {
			return
		}
		return
	}
	if !ok {
		return
	}
	applyCanonicalDoltTargetEnv(env, target)
	applyCanonicalDoltAuthEnv(env, cityPath, scopeRoot, target)
	if target.External {
		env["GC_DOLT_MANAGED_LOCAL"] = "0"
		clearManagedDoltRuntimeLayoutEnv(env, cityPath)
	} else {
		env["GC_DOLT_MANAGED_LOCAL"] = "1"
		applyManagedDoltRuntimeLayoutEnv(env, cityPath)
	}
	mirrorBeadsDoltScopeEnv(env, target)
}

func applyOrderExecManagedDoltFallback(cityPath, scopeRoot string, env map[string]string, _ error) bool {
	if scopeStoreIsExternallyBoundBestEffort(cityPath, scopeRoot) {
		return false
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil || resolved.Kind != contract.ScopeConfigAuthoritative {
		return false
	}
	switch resolved.State.EndpointOrigin {
	case contract.EndpointOriginManagedCity:
	case contract.EndpointOriginInheritedCity:
		cityResolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
		if err != nil || cityResolved.Kind != contract.ScopeConfigAuthoritative || cityResolved.State.EndpointOrigin != contract.EndpointOriginManagedCity {
			return false
		}
	default:
		return false
	}

	layout, err := resolveManagedDoltOrderRuntimeLayout(cityPath, env)
	if err != nil {
		return false
	}
	delete(env, "GC_DOLT_HOST")
	if port := managedDoltPortForLayout(layout); port != "" {
		env["GC_DOLT_PORT"] = port
	} else {
		delete(env, "GC_DOLT_PORT")
	}
	env["GC_DOLT_MANAGED_LOCAL"] = "1"
	applyManagedDoltRuntimeLayoutEnv(env, cityPath)
	target := contract.DoltConnectionTarget{
		User:           strings.TrimSpace(resolved.State.DoltUser),
		EndpointOrigin: resolved.State.EndpointOrigin,
	}
	applyCanonicalDoltAuthEnv(env, cityPath, scopeRoot, target)
	mirrorBeadsDoltEnv(env)
	return true
}

func applyManagedDoltRuntimeLayoutEnv(env map[string]string, cityPath string) {
	layout, err := resolveManagedDoltOrderRuntimeLayout(cityPath, env)
	if err != nil {
		return
	}
	env["GC_DOLT_DATA_DIR"] = layout.DataDir
	env["GC_DOLT_LOG_FILE"] = layout.LogFile
	env["GC_DOLT_STATE_FILE"] = managedDoltOrderStateFile(layout)
	env["GC_DOLT_PID_FILE"] = layout.PIDFile
	env["GC_DOLT_LOCK_FILE"] = layout.LockFile
	env["GC_DOLT_CONFIG_FILE"] = layout.ConfigFile
}

func clearManagedDoltRuntimeLayoutEnv(env map[string]string, cityPath string) {
	root := normalizePathForCompare(filepath.Join(managedDoltOrderPackStateDir(cityPath, env), "external-target"))
	env["GC_DOLT_DATA_DIR"] = root
	env["GC_DOLT_LOG_FILE"] = filepath.Join(root, "dolt.log")
	env["GC_DOLT_STATE_FILE"] = filepath.Join(root, "dolt-state.json")
	env["GC_DOLT_PID_FILE"] = filepath.Join(root, "dolt.pid")
	env["GC_DOLT_LOCK_FILE"] = filepath.Join(root, "dolt.lock")
	env["GC_DOLT_CONFIG_FILE"] = filepath.Join(root, "dolt-config.yaml")
}

func resolveManagedDoltOrderRuntimeLayout(cityPath string, env map[string]string) (managedDoltRuntimeLayout, error) {
	cityPath = filepath.Clean(strings.TrimSpace(cityPath))
	if cityPath == "" || cityPath == "." {
		return managedDoltRuntimeLayout{}, fmt.Errorf("missing --city")
	}
	cityPath = normalizePathForCompare(cityPath)
	packStateDir := managedDoltOrderPackStateDir(cityPath, env)
	layout := managedDoltRuntimeLayout{
		PackStateDir: packStateDir,
		DataDir:      normalizePathForCompare(filepath.Join(cityPath, ".beads", "dolt")),
		LogFile:      normalizePathForCompare(filepath.Join(packStateDir, "dolt.log")),
		StateFile:    normalizePathForCompare(filepath.Join(packStateDir, "dolt-state.json")),
		PIDFile:      normalizePathForCompare(filepath.Join(packStateDir, "dolt.pid")),
		LockFile:     normalizePathForCompare(filepath.Join(packStateDir, "dolt.lock")),
		ConfigFile:   normalizePathForCompare(filepath.Join(packStateDir, "dolt-config.yaml")),
	}
	layout.DataDir = managedDoltOrderDataDir(cityPath, layout.DataDir)
	return layout, nil
}

func managedDoltOrderPackStateDir(cityPath string, env map[string]string) string {
	if runtimeDir := citylayout.TrustedAmbientCityRuntimeDir(cityPath); runtimeDir != "" {
		return normalizePathForCompare(filepath.Join(runtimeDir, "packs", "dolt"))
	}
	if env != nil {
		if runtimeDir := strings.TrimSpace(env["GC_CITY_RUNTIME_DIR"]); runtimeDir != "" {
			return normalizePathForCompare(filepath.Join(runtimeDir, "packs", "dolt"))
		}
	}
	return normalizePathForCompare(citylayout.PackStateDir(cityPath, "dolt"))
}

func managedDoltOrderDataDir(cityPath, fallback string) string {
	if dataDir := publishedManagedDoltDataDir(cityPath); dataDir != "" {
		return dataDir
	}
	if info, err := os.Stat(fallback); err == nil && info.IsDir() {
		return fallback
	}
	legacy := normalizePathForCompare(filepath.Join(cityPath, ".gc", "dolt-data"))
	if info, err := os.Stat(legacy); err == nil && info.IsDir() {
		return legacy
	}
	return fallback
}

func publishedManagedDoltDataDir(cityPath string) string {
	packStateDir := managedDoltOrderPackStateDir(cityPath, nil)
	data, err := os.ReadFile(managedDoltOrderStateFile(managedDoltRuntimeLayout{
		PackStateDir: packStateDir,
	})) //nolint:gosec // path is derived from managed city layout
	if err != nil {
		return ""
	}
	var state doltRuntimeState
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
	if state.Running {
		if !validPublishedManagedDoltDataDirState(cityPath, state, dataDir) {
			return ""
		}
		return normalizePathForCompare(dataDir)
	}
	if !state.Running && managedDoltDefaultDataDirExists(cityPath, dataDir) {
		return ""
	}
	return normalizePathForCompare(dataDir)
}

func validPublishedManagedDoltDataDirState(cityPath string, state doltRuntimeState, dataDir string) bool {
	if !state.Running || state.Port <= 0 || state.PID <= 0 {
		return false
	}
	if !samePath(strings.TrimSpace(state.DataDir), dataDir) {
		return false
	}
	if !pidAlive(state.PID) || !doltPortReachable(strconv.Itoa(state.Port)) {
		return false
	}
	holderPID := findPortHolderPID(strconv.Itoa(state.Port), state.PID)
	if holderPID > 0 {
		return holderPID == state.PID
	}
	layout := managedDoltOrderRuntimeLayoutForDataDir(cityPath, dataDir)
	owned, deleted, err := inspectManagedDoltOwnership(state.PID, layout)
	if err != nil {
		// Ownership undecided: decline to adopt. This gate only grants trust.
		return false
	}
	return owned && !deleted
}

func managedDoltOrderRuntimeLayoutForDataDir(cityPath, dataDir string) managedDoltRuntimeLayout {
	packStateDir := managedDoltOrderPackStateDir(cityPath, nil)
	return managedDoltRuntimeLayout{
		PackStateDir: packStateDir,
		DataDir:      normalizePathForCompare(dataDir),
		LogFile:      normalizePathForCompare(filepath.Join(packStateDir, "dolt.log")),
		StateFile:    normalizePathForCompare(filepath.Join(packStateDir, "dolt-state.json")),
		PIDFile:      normalizePathForCompare(filepath.Join(packStateDir, "dolt.pid")),
		LockFile:     normalizePathForCompare(filepath.Join(packStateDir, "dolt.lock")),
		ConfigFile:   normalizePathForCompare(filepath.Join(packStateDir, "dolt-config.yaml")),
	}
}

func managedDoltDefaultDataDirExists(cityPath, dataDir string) bool {
	for _, candidate := range []string{
		filepath.Join(cityPath, ".beads", "dolt"),
		filepath.Join(cityPath, ".gc", "dolt-data"),
	} {
		if samePath(candidate, dataDir) {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func managedDoltOrderStateFile(layout managedDoltRuntimeLayout) string {
	return filepath.Join(layout.PackStateDir, "dolt-state.json")
}

func managedDoltPortForLayout(layout managedDoltRuntimeLayout) string {
	data, err := os.ReadFile(managedDoltOrderStateFile(layout)) //nolint:gosec // path is derived from managed city layout
	if err != nil {
		return ""
	}
	var state doltRuntimeState
	if json.Unmarshal(data, &state) != nil {
		return ""
	}
	if !validDoltRuntimeStateForLayout(state, layout) {
		return ""
	}
	return strconv.Itoa(state.Port)
}

func validDoltRuntimeStateForLayout(state doltRuntimeState, layout managedDoltRuntimeLayout) bool {
	if !state.Running || state.Port <= 0 || state.PID <= 0 {
		return false
	}
	if !samePath(strings.TrimSpace(state.DataDir), layout.DataDir) {
		return false
	}
	if !pidAlive(state.PID) || !doltPortReachable(strconv.Itoa(state.Port)) {
		return false
	}
	holderPID := findPortHolderPID(strconv.Itoa(state.Port), state.PID)
	if holderPID > 0 && holderPID != state.PID {
		return false
	}
	owned, deleted, err := inspectManagedDoltOwnership(state.PID, layout)
	if err != nil {
		// Ownership undecided: decline to adopt. This gate only grants trust.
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

func cachedOrderStoresResolver(cityPath string, cfg *config.City) orderStoresResolver {
	stores := make(map[string]beads.Store)
	openCached := func(target execStoreTarget) (beads.Store, error) {
		key := orderStoreTargetKey(target)
		if store, ok := stores[key]; ok {
			return store, nil
		}
		store, err := openStoreAtForCity(target.ScopeRoot, cityPath)
		if err != nil {
			return nil, err
		}
		stores[key] = store
		return store, nil
	}
	ordersStore := relocatedOrdersClassStore(cityPath, cfg)
	return func(a orders.Order) ([]beads.OrdersStore, error) {
		target, err := resolveOrderStoreTarget(cityPath, cfg, a)
		if err != nil {
			return nil, err
		}
		primary, err := openCached(target)
		if err != nil {
			return nil, err
		}
		out := []beads.OrdersStore{{Store: primary}}
		if legacyOrderCityFallbackNeeded(cityPath, target) {
			legacy, err := openCached(legacyOrderCityTarget(cityPath, cfg))
			if err != nil {
				return nil, err
			}
			out = append(out, beads.OrdersStore{Store: legacy})
		}
		return appendOrdersClassStore(out, ordersStore), nil
	}
}

func orderTrackingSweepTargetsForConfig(cityPath string, cfg *config.City) []orderTrackingSweepTarget {
	targets := []orderTrackingSweepTarget{{
		target: legacyOrderCityTarget(cityPath, cfg),
		label:  "city",
	}}
	if cfg != nil {
		resolveRigPaths(cityPath, cfg.Rigs)
		// A suspended rig is left untouched: a bd read restarts its retired
		// proxy, and nothing dispatches orders into it while it is suspended.
		suspended := buildEffectiveSuspendedRigNames(cfg, loadSuspensionStateBestEffort(cityPath))
		for _, rig := range cfg.Rigs {
			if strings.TrimSpace(rig.Path) == "" || suspended[rig.Name] {
				continue
			}
			targets = append(targets, orderTrackingSweepTarget{
				target: execStoreTarget{
					ScopeRoot: rig.Path,
					ScopeKind: "rig",
					Prefix:    rig.EffectivePrefix(),
					RigName:   rig.Name,
				},
				label: fmt.Sprintf("rig %q", rig.Name),
			})
		}
	}
	return targets
}

// orderTrackingSweepStoresForConfigTargets returns the per-scope ORDER stores a
// sweep closes tracking beads in, together with the store its wisp-subtree half
// has to run against when that is a different database.
//
// The two are returned together on purpose. `gc order sweep-tracking
// --include-wisps` sweeps two coordination classes, and a caller that resolves
// the tracking stores and forgets the wisp store gets a sweep that reports
// wispClosed: 0 on a split city and exits 0 — the silent no-op this pairing
// exists to make un-writable.
func orderTrackingSweepStoresForConfigTargets(cityPath string, cfg *config.City, requiredTargets map[string][]string) ([]beads.Store, beads.Store, error) {
	targets := withoutRelicFreeRigSweepTargets(cliStorageRoutes(cityPath), orderTrackingSweepTargetsForConfig(cityPath, cfg))
	if len(requiredTargets) > 0 {
		filtered := targets[:0]
		for _, target := range targets {
			if _, ok := requiredTargets[orderStoreTargetKey(target.target)]; ok {
				filtered = append(filtered, target)
			}
		}
		targets = filtered
	}
	stores, err := orderTrackingSweepStoresFromTargets(targets, func(sweepTarget orderTrackingSweepTarget) (beads.Store, error) {
		return openStoreAtForCity(sweepTarget.target.ScopeRoot, cityPath)
	})
	stores = appendOrdersSweepStore(stores, relocatedOrdersClassStore(cityPath, cfg))
	return stores, orderWispSweepStore(cityPath, cfg), err
}

// withoutRelicFreeRigSweepTargets drops the rig targets a tracking sweep no
// longer needs to read: on a split city a rig order's tracking beads are born
// in the orders binding, and a rig store holds only pre-split history until
// the rig is imported or proven clean (the S4 relic-free predicate). A city
// that relocates nothing keeps every target.
func withoutRelicFreeRigSweepTargets(routes *storageRoutes, targets []orderTrackingSweepTarget) []orderTrackingSweepTarget {
	out := targets[:0:0]
	for _, target := range targets {
		if target.target.ScopeKind == "rig" && splitRigGraphRelicFree(routes, target.target.RigName) {
			continue
		}
		out = append(out, target)
	}
	return out
}

// orderWispSweepStore returns the store that owns this city's order wisp roots
// when it is NOT one of the stores orderTrackingSweepStoresForConfigTargets
// opens — that is, when [storage] serves the graph class from its own binding.
//
// nil is the answer for every city that relocates nothing, and it is the signal
// to keep sweeping wisp subtrees in the same store as the tracking beads. That
// makes the single-store path byte-identical: resolveGraphStore returns the
// workStore it is handed when nothing is relocated, and the workStore handed in
// here is nil.
//
// The split-city case is the one this exists for. dispatchWisp creates the wisp
// root in the graph store and the single-flight gate reads it there, so
// `gc order sweep-tracking --include-wisps` — the only gc-level force-close for
// a stalled wisp, and the recovery the docs name — has to look there too.
func orderWispSweepStore(cityPath string, cfg *config.City) beads.Store {
	return resolveGraphStore(cliStorageRoutes(cityPath), nil, cfg, cityPath, nil)
}

// relocatedOrdersClassStore returns the store this city serves the ORDERS class
// from when [storage] relocates it, and nil when it does not.
//
// nil is the answer for every city that relocates nothing, and it is the signal
// to leave a federation exactly as it was: passing a nil workStore to
// resolveOrderStore makes the identity branch return nil rather than smuggling
// a second copy of the work store into the list. That is what keeps the
// single-store path byte-identical — the same shape orderWispSweepStore uses for
// the graph class.
//
// Every one-shot order command needs it, because a relocated tracking bead is
// invisible to a reader that only opens the order's target scope: `gc order
// check` would report an order that just fired as never run, `gc order history`
// would print nothing, and `gc order sweep-tracking` would report zero and exit
// zero on a city whose tracking beads are all in the binding.
func relocatedOrdersClassStore(cityPath string, cfg *config.City) beads.Store {
	return resolveOrderStore(cliStorageRoutes(cityPath), nil, cfg, cityPath, nil)
}

// orderTrackingFrontDoor returns the front door a one-shot command writes its
// order-tracking bead through, given the scope store it already opened.
//
// It is the CLI twin of memoryOrderDispatcher.orderFrontDoorFor: a manual
// `gc order run` records the same orders-class bead a dispatched run does — the
// one whose CreatedAt is the cooldown clock the next tick reads — so it has to
// land in the same database, or the manual run advances a clock nothing consults
// and the order re-fires immediately (#3294, with the stores swapped). The scope
// store stays the caller's for everything else it does; only the tracking bead
// routes here. On a city that relocates nothing this returns a front door over
// the exact store value it was handed.
func orderTrackingFrontDoor(cityPath string, _ *config.City, scopeStore beads.OrdersStore) *orders.Store {
	return orders.NewStore(cliStores(cityPath, scopeStore.Store).Orders())
}

// appendOrdersSweepStore adds the orders-class binding to a tracking sweep's
// store list, labeled so the sweep's own diagnostics can name it.
//
// The scope stores stay in the list rather than being replaced. A converged
// split city holds tracking beads in both: everything written before cutover
// stayed in the work ledger, and the sweep is the mechanism that drains it.
// Trading the work half for the binding half would leave those beads open
// forever, suppressing their orders with exactly the wedge the sweep exists to
// clear.
func appendOrdersSweepStore(stores []beads.Store, ordersStore beads.Store) []beads.Store {
	if ordersStore == nil {
		return stores
	}
	for _, existing := range stores {
		if unwrapOrderTrackingSweepStore(existing) == ordersStore {
			return stores
		}
	}
	return append(stores, orderTrackingSweepScopedStore{
		Store: ordersStore,
		label: "orders binding",
		key:   ordersClassSweepStoreKey,
	})
}

// ordersClassSweepStoreKey is the sweep dedup/reporting key for the orders
// binding. It names the class rather than a scope root, because one binding
// serves every scope; an execStoreTarget-shaped key would claim it is a city or
// rig store, which it is not.
const ordersClassSweepStoreKey = "orders\x00class"

// unwrapOrderTrackingSweepStore returns the underlying store behind a sweep's
// scope wrapper, so identity comparisons see the database rather than the label
// that was attached to it.
func unwrapOrderTrackingSweepStore(store beads.Store) beads.Store {
	if scoped, ok := store.(orderTrackingSweepScopedStore); ok {
		return scoped.Store
	}
	return store
}

// appendOrdersClassHandle appends an orders class handle to a typed federation
// of order stores, unless the federation already reads it: on a city that
// relocates nothing the handle over a scope store is that scope store's leg.
func appendOrdersClassHandle(stores []beads.OrdersStore, leg beads.OrdersStore) []beads.OrdersStore {
	if leg == (beads.OrdersStore{}) {
		return stores
	}
	for _, existing := range stores {
		if existing == leg {
			return stores
		}
	}
	return append(stores, leg)
}

// appendOrdersClassStore appends the orders-class binding to a typed federation
// of order stores, unless the federation already reads it.
//
// The append is deduplicated on the underlying store value for the same reason
// the dispatcher's gate federation is: a city that relocates nothing resolves no
// binding at all (nil), and a city whose orders binding IS one of the scope
// stores must read it once, not twice.
func appendOrdersClassStore(stores []beads.OrdersStore, ordersStore beads.Store) []beads.OrdersStore {
	if ordersStore == nil {
		return stores
	}
	for _, existing := range stores {
		if existing.Store == ordersStore {
			return stores
		}
	}
	return append(stores, beads.OrdersStore{Store: ordersStore})
}

func orderTrackingSweepStoresFromTargets(targets []orderTrackingSweepTarget, openStore func(orderTrackingSweepTarget) (beads.Store, error)) ([]beads.Store, error) {
	stores := make([]beads.Store, 0, len(targets))
	seen := make(map[string]struct{}, len(targets))
	var errs []error
	for _, sweepTarget := range targets {
		key := orderStoreTargetKey(sweepTarget.target)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		store, err := openStore(sweepTarget)
		if err != nil {
			errs = append(errs, fmt.Errorf("opening %s order store: %w", sweepTarget.label, err))
			continue
		}
		stores = append(stores, orderTrackingSweepScopedStore{
			Store: store,
			label: sweepTarget.label,
			key:   key,
		})
	}
	return stores, errors.Join(errs...)
}

// cachedOrderHistoryStoresResolver returns a resolver that opens each scope's
// store once and reuses it. The returned resolver is safe for concurrent use:
// the order-firing doctor check fans its per-order lookups out across
// goroutines, and an unguarded cache map would be a data race there.
func cachedOrderHistoryStoresResolver(cityPath string, cfg *config.City, stderr io.Writer) orderStoresResolver {
	var mu sync.Mutex
	stores := make(map[string]beads.Store)
	openCached := func(target execStoreTarget) (beads.Store, error) {
		key := orderStoreTargetKey(target)
		mu.Lock()
		defer mu.Unlock()
		if store, ok := stores[key]; ok {
			return store, nil
		}
		store, err := openStoreAtForCity(target.ScopeRoot, cityPath)
		if err != nil {
			return nil, err
		}
		stores[key] = store
		return store, nil
	}
	return func(a orders.Order) ([]beads.OrdersStore, error) {
		target, err := resolveOrderStoreTarget(cityPath, cfg, a)
		if err != nil {
			return nil, err
		}
		primary, err := openCached(target)
		if err != nil {
			return nil, err
		}
		// The orders leg is the class handle over the order's scope store, the
		// one gc order run records its tracking bead through
		// (orderTrackingFrontDoor): the binding on a split city, and the scope
		// store itself on a city that relocates nothing, where the append
		// below folds it into the primary leg.
		ordersLeg := cliStores(cityPath, primary).Orders()
		out := []beads.OrdersStore{{Store: primary}}
		if legacyOrderCityFallbackNeeded(cityPath, target) {
			legacy, err := openCached(legacyOrderCityTarget(cityPath, cfg))
			if err != nil {
				fmt.Fprintf(stderr, "gc order history: legacy city fallback unavailable for %s: %v\n", a.ScopedName(), err) //nolint:errcheck
				return appendOrdersClassHandle(out, ordersLeg), nil
			}
			out = append(out, beads.OrdersStore{Store: legacy})
		}
		return appendOrdersClassHandle(out, ordersLeg), nil
	}
}

func legacyOrderCityFallbackNeeded(cityPath string, target execStoreTarget) bool {
	return target.ScopeKind == "rig" && filepath.Clean(target.ScopeRoot) != filepath.Clean(cityPath)
}

func legacyOrderCityTarget(cityPath string, cfg *config.City) execStoreTarget {
	prefix := ""
	if cfg != nil {
		prefix = config.EffectiveHQPrefix(cfg)
	}
	return execStoreTarget{ScopeRoot: cityPath, ScopeKind: "city", Prefix: prefix}
}
