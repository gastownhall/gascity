package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/rollout"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/spf13/cobra"
)

var (
	newDoctorDoltServerCheck    = doctor.NewDoltServerCheck
	newDoctorRigDoltServerCheck = doctor.NewRigDoltServerCheck
	newDoctorDoltBackupCheck    = doctor.NewDoltBackupCheck
	newDoctorDoltLocalOnlyCheck = doctor.NewDoltLocalOnlyRemoteCheck
)

func newDoctorCmd(stdout, stderr io.Writer) *cobra.Command {
	var opts doctorOpts
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check workspace health",
		Long: `Run diagnostic health checks on the city workspace.

Checks city structure, config validity, binary dependencies (tmux, git,
bd, dolt), controller status, agent sessions, zombie/orphan sessions,
bead stores, Dolt server health, event log integrity, formula compiler
requirements (deprecated contract = "graph.v2" opt-ins, missing
[requires] formula_compiler = ">=2.0.0" declarations, and requirements
the host's [daemon] formula_v2 setting cannot satisfy), v2 config
deprecations such as legacy [formulas].dir, and per-rig health. Use
--fix for the canonical remediation path, including any safe mechanical
legacy-to-current pack rewrites that are available on this branch.

--check runs only the checks you name, so a caller after one verdict does
not pay for the whole sweep. It is repeatable and also accepts a comma
list, results keep their normal run order rather than the order you asked
for, and the exit code reflects the selected checks alone. A name that no
registered check matches fails the run: an empty result set would read as
a clean bill of health to a caller filtering by name. Which names exist
depends on the workspace, because doctor registers checks conditionally —
run without --check to see them, or name a nonexistent check to have them
listed.

--check with --fix runs only the fixes you name, so a check whose fix
depends on another check's fix running first (packv2-import-state needs
builtin-pack-imports) is refused until you name that check too. A refused
run applies no fix.`,
		Example: `  gc doctor
  gc doctor --fix
  gc doctor --verbose
  gc doctor --json
  gc doctor --check controller
  gc doctor --check controller --check events-log
  gc doctor --check controller,events-log --json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return exitForCode(doDoctor(opts, stdout, stderr))
		},
	}
	cmd.Flags().BoolVar(&opts.Fix, "fix", false, "attempt automatic repairs and safe mechanical migrations")
	cmd.Flags().BoolVarP(&opts.Verbose, "verbose", "v", false, "show extra diagnostic details")
	cmd.Flags().BoolVar(&opts.JSON, "json", false, "emit structured JSON instead of human-readable output")
	cmd.Flags().DurationVar(&opts.CheckTimeout, "check-timeout", 60*time.Second,
		"per-check time budget; a check or its --fix remediation exceeding it is abandoned and reported as timed out (0 disables)")
	cmd.Flags().StringArrayVar(&opts.Checks, "check", nil,
		"run only the named check(s); repeatable and comma-separated. A name matching no registered check fails the run rather than reporting an empty result")
	return cmd
}

// doctorOpts carries gc doctor's flag state. It is a struct rather than a
// parameter list because the flags are mostly booleans, and a fifth one makes
// the call sites unreadable.
type doctorOpts struct {
	Fix          bool
	Verbose      bool
	JSON         bool
	CheckTimeout time.Duration
	// Checks holds the raw --check values, still unsplit. Empty runs every
	// registered check, which is what a plain `gc doctor` does.
	Checks []string
}

// splitDoctorCheckNames expands the raw --check values into one name each.
// The flag is a string array rather than pflag's stringSlice, which does the
// comma splitting itself but reads an empty value as no values at all: that
// would turn `gc doctor --check "$NAME"` with an unset NAME into the full
// sweep, and gate its exit code on every registered check the caller never asked about.
// Splitting here keeps the comma form working while an empty element survives
// to fail the run.
func splitDoctorCheckNames(values []string) []string {
	var names []string
	for _, value := range values {
		names = append(names, strings.Split(value, ",")...)
	}
	return names
}

func doctorSkipsDoltChecks(cityPath string) bool {
	if gcDoltSkip() {
		return true
	}
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		return !cityUsesBdStoreContract(cityPath)
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	return !workspaceUsesManagedBdStoreContract(cityPath, cfg.Rigs)
}

func workspaceNeedsCityDoltCheck(cityPath string, cfg *config.City) bool {
	if cfg == nil {
		return false
	}
	for _, rig := range cfg.Rigs {
		if !rigUsesManagedBdStoreContract(cityPath, rig) {
			continue
		}
		explicit, err := contract.ScopeUsesExplicitEndpoint(fsys.OSFS{}, cityPath, rig.Path)
		if err != nil || !explicit {
			return true
		}
	}
	return false
}

func managedDoltOpsCheckSkip(cityPath string, cfg *config.City, cfgErr error) bool {
	if gcDoltSkip() {
		return true
	}
	return !doctor.ManagedLocalDoltChecksApplicableForConfig(cityPath, cfg, cfgErr)
}

type doltTopologyCheck struct {
	cityPath string
	cfg      *config.City
}

func newDoltTopologyCheck(cityPath string, cfg *config.City) *doltTopologyCheck {
	return &doltTopologyCheck{cityPath: cityPath, cfg: cfg}
}

func (c *doltTopologyCheck) Name() string { return "dolt-topology" }

func (c *doltTopologyCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name()}
	if c.cfg == nil || !workspaceUsesManagedBdStoreContract(c.cityPath, c.cfg.Rigs) {
		r.Status = doctor.StatusOK
		r.Message = "not using bd-backed Dolt topology"
		return r
	}
	if err := validateCanonicalCompatDoltDrift(c.cityPath, c.cfg); err != nil {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("canonical/compat Dolt drift: %v", err)
		r.FixHint = "reconcile canonical .beads config with deprecated city.toml Dolt settings"
		return r
	}
	r.Status = doctor.StatusOK
	r.Message = "canonical and deprecated Dolt endpoint config agree"
	return r
}

func (c *doltTopologyCheck) CanFix() bool { return false }

func (c *doltTopologyCheck) Fix(_ *doctor.CheckContext) error { return nil }

type buildDoctorChecksOpts struct {
	Stderr                  io.Writer
	ControllerRunning       bool
	SupervisorRunning       bool
	SupervisorPID           int
	SupervisorUnitOwnership doctor.SupervisorUnitOwnership
	SupervisorBinary        doctor.SupervisorBinary
	SkipCityDoltCheck       bool
	SkipManagedDoltCheck    bool
	SkipRigDoltChecks       bool
	// SkipStorePreflight suppresses the #5064 bead-store probe. Set by the
	// `gc start` warmup path: every store-dependent check the preflight gates
	// is WarmupEligible() == false, so warmupEligibleChecks filters all of them
	// out and the probe's result cannot affect warmup output — it would only
	// add up to doctorBeadStorePreflightTimeout of startup latency.
	SkipStorePreflight bool
	// Warmup builds the checks for gc start's warm-up scan: checks that
	// would do slow work (the bd command-tree walk) report from caches only.
	Warmup bool
	// RolloutFlags is the on-disk rollout-gate snapshot doctor renders; RolloutResolveErr
	// is set when resolving it failed (an out-of-enum config value).
	RolloutFlags      rollout.Flags
	RolloutResolveErr error
}

// doctorOrderFiringCurrentLastRunFunc answers "when did this order last run"
// for the order-firing check.
//
// It stays one labeled read per order per leg, which on a bd-backed store is
// two subprocesses each. A whole-city index keyed on the `order-tracking`
// label was tried and withdrawn: the authoritative evidence for a firing is the
// `order-run:<scoped>` label, and that rides graph-class molecule and wisp roots
// which carry no tracking label (order_dispatch.go stamps the root; only
// orders.CreateRun adds both). An index built from tracking beads therefore
// cannot be trusted about an order it does not mention, and falling back
// per-order for the ones it misses costs the bulk read on top of every read it
// was meant to replace — measured as a net +38 forks on a fresh city, where no
// order has a tracking bead at all. The stores behind it are already shared for
// the run by cachedOrderHistoryStoresResolver.
func doctorOrderFiringCurrentLastRunFunc(cityPath string, cfg *config.City, stderr io.Writer) doctor.OrderFiringCurrentLastRunFunc {
	if stderr == nil {
		stderr = io.Discard
	}
	resolveStores := cachedOrderHistoryStoresResolver(cityPath, cfg, stderr)
	return func(order orders.Order) (time.Time, error) {
		stores, err := resolveStores(order)
		if err != nil {
			return time.Time{}, err
		}
		return orders.LastRunAcross(orderFrontDoorsForTypedStores(stores))(order.ScopedName())
	}
}

// doctorScopeBdBinary resolves the bd executable a doctor check must run for
// one scope, through the same resolver every other gc bd call uses: the
// city.toml `[workspace.env] BD_BIN` pin first, then PATH.
//
// A check that execs bare `bd` talks to a different binary than the one that
// created the store, and for a proxied scope a different one than owns the
// proxy — the hazard providerOwnedScopeCustomTypesEnv already spells out for
// these same two `bd config` calls. Resolution failure degrades to "" rather
// than refusing: doctor's job is to report, and the check's own error is a
// better diagnosis than no check at all.
func doctorScopeBdBinary(cityPath, scopeRoot string) string {
	bdPath, err := resolveBdBinaryForScope(cityPath, scopeRoot)
	if err != nil {
		return ""
	}
	return bdPath
}

func buildDoctorChecks(cityPath string, cfg *config.City, cfgErr error, opts buildDoctorChecksOpts) []doctor.Check {
	var checks []doctor.Check
	register := func(c doctor.Check) {
		checks = append(checks, c)
	}

	// Doctor never starts a stopped city's servers and never wakes a suspended
	// scope: a store-reading check against a stopped bd-owned proxied store
	// would start its proxy and Dolt (see doctorStoreGate), so each such check
	// asks the gate and is replaced by a "not checked" line for a skipped scope.
	storeGate := newDoctorStoreGate(opts.ControllerRunning, suspendedBeadsScopes(cityPath, cfg).Suspended)
	cityStoreStopped := storeGate.Skipped(cityPath)
	registerCityStoreCheck := func(c doctor.Check) {
		register(storeGate.Check(c, []string{cityPath}, []string{"city"}))
	}
	liveSessionSinks := doctorLiveSessionSinks(cityPath, cfg)
	if cityStoreStopped {
		liveSessionSinks = func() []string { return nil }
	}

	managedDoltDataDir := filepath.Join(cityPath, ".beads", "dolt")
	if layout, err := resolveManagedDoltRuntimeLayout(cityPath); err == nil {
		managedDoltDataDir = layout.DataDir
	}

	var reconcilerCheck *sessionReconcilerDoctorCheck

	// Core checks — always run.
	register(&doctor.CityStructureCheck{})
	register(&doctor.CityConfigCheck{})
	for _, c := range v2DeprecationChecks() {
		register(c)
	}
	register(newProviderCatalogDoctorCheck(cityPath))
	register(newProviderCatalogReadinessAdvisoryCheck(cityPath))
	register(newProviderArgsAppendDoctorCheck(cityPath))
	register(expandedConfigLoadCheck{})
	register(&doctor.ImplicitImportCacheCheck{})
	register(&doctor.DeprecatedAttachmentFieldsCheck{})
	// Reads only ctx.CityPath, so it stays outside the config gate: a broken
	// city.toml is precisely when session diagnostics need to be visible. It
	// scopes itself to live sessions through the session store, which doctor
	// will not start for a stopped city; there it counts every session
	// directory and says so.
	liveSessionNames := doctorLiveSessionNames(cityPath, cfg)
	startupNudgeActivity := doctorStartupNudgeActivityLookup(cityPath, cfg)
	if cityStoreStopped {
		liveSessionNames = func() (map[string]struct{}, error) {
			return nil, errors.New("city store is not running")
		}
		startupNudgeActivity = func(observations []doctor.StartupNudgeObservation) map[string]doctor.StartupNudgeActivity {
			results := make(map[string]doctor.StartupNudgeActivity, len(observations))
			for _, observation := range observations {
				results[observation.SessionName] = doctor.StartupNudgeActivity{Err: errors.New("city store is not running")}
			}
			return results
		}
	}
	register(doctor.NewNudgeUnconfirmedCheck(
		doctor.WithLiveSessionNames(liveSessionNames),
		doctor.WithStartupNudgeActivity(startupNudgeActivity),
	))

	// Config-dependent checks run only when city.toml loaded cleanly. If it
	// fails, the core config check above reports the parse error.
	if cfgErr == nil && cfg != nil {
		resolveRigPaths(cityPath, cfg.Rigs)
		if workspaceUsesManagedBdStoreContract(cityPath, cfg.Rigs) {
			register(newDoltTopologyCheck(cityPath, cfg))
			register(newDoltDriftCheck(cityPath, cfg))
		}
		register(doctor.NewConfigValidCheck(cfg))
		// A split city's gc bd refuses everything when the scope's bd matches
		// no pinned command-tree inventory (bd_inventory_trust.go).
		if opts.Warmup {
			register(newWarmupBdInventoryCheck(cityPath, cfg))
		} else {
			register(newBdInventoryCheck(cityPath, cfg))
		}
		register(doctor.NewLegacySuspendedFieldCheck(cfg))
		reconcilerCheck = newSessionReconcilerDoctorCheck(cfg, reconcilerModeLookupEnv)
		register(reconcilerCheck)
		register(newLedgerFeedDoctorCheck(cfg, queryLedgerFeedStatus))
		// Asks only the controller socket, so it opens no store and needs
		// no store gate: a stopped city's state is unknown.
		register(newV2DemandReadyDoctorCheck(queryDemandReadyStatus))
		register(doctor.NewCitySuspensionCheck(cfg))
		// Rollout gates section: one advisory line per registered gate (value +
		// origin + notices). Never blocks the exit code.
		for _, c := range rolloutGateChecks(opts.RolloutFlags, opts.RolloutResolveErr) {
			register(c)
		}
		// The ops-recording line sits with the rollout gates it reports on, so
		// it runs before the bead-store preflight and opens its own store
		// rather than the preflight's shared factory. With every ops gate off,
		// or auto by default over a store the default does not record on (not
		// SQLite, or unable to record ops), the check reads at most one op
		// row, and scans for expired legacy ops only once that read finds
		// one; during a store outage it reports the outage too, beside the
		// preflight's line. It also counts op rows (one bd read per bd scope
		// the store gate lets doctor read) and, on a scope holding any, reads
		// the purge and prune help and the types.retained setting, as the
		// core reaper does before it purges.
		registerCityStoreCheck(newOpsRecordingDoctorCheck(cityPath, cfg, opts.RolloutFlags, opts.RolloutResolveErr, storeGate.Skipped))
		lanesCheck := newConversationLanesDoctorCheck(cityPath, cfg)
		registerCityStoreCheck(lanesCheck)
		// legacy-delivery reports the queue and pollers even when the city
		// store is skipped, so it probes the sessions store through the gate
		// rather than being replaced by the gate's stand-in.
		register(newLegacyDeliveryDoctorCheck(cfg, func() (laneStoreFit, string, error) {
			if err := storeGate.skipErr(cityPath); err != nil {
				return laneStoreFitNone, "", err
			}
			return lanesCheck.sessionsFit()
		}))
		register(doctor.NewConfigRefsCheck(cfg, cityPath))
		register(doctor.NewStaleLocalPackDirCheck(cfg.Packs, cfg.Imports, cfg.DefaultRigImports, cityPath, cfg.Rigs...))
		register(doctor.NewPreStartScriptsCheck(cfg))
		register(doctor.NewBuiltinPackFamilyCheck(cfg, cityPath))
		register(doctor.NewConfigSemanticsCheck(cfg, filepath.Join(cityPath, "city.toml")))
		register(doctor.NewDurationRangeCheck(cfg))
		register(doctor.NewProviderParityCheck(cfg))
		register(doctor.NewFormulaRequirementsCheck(cfg, cityPath))
		register(doctor.NewNamedAlwaysMinConflictCheck(cfg))
		register(doctor.NewScaleCheckWorkQueryCorrespondenceCheck(cfg))
		register(doctor.NewInstructionsFileCheck(cfg, cityPath))
		register(doctor.NewServiceSecretsPermsCheck(cfg, cityPath))
		register(doctor.NewSkillCollisionCheck(cfg, cityPath))
		register(doctor.NewSkillDanglingSinkCheck(doctorSkillStaticSinks(cityPath, cfg), materialize.LegacyOwnedRootsFor(cityPath), liveSessionSinks))
		registerCityStoreCheck(doctor.NewSkillMissingSinkCheck(doctorSkillMissingSinkCandidates(cityPath, cfg)))
		registerCityStoreCheck(doctor.NewOrderFiringCurrentCheck(cfg, cityPath,
			doctor.WithOrderFiringCurrentLastRunFunc(
				storeGate.OrderLastRun(cityPath, cfg, doctorOrderFiringCurrentLastRunFunc(cityPath, cfg, opts.Stderr))),
			doctor.WithOrderFiringCurrentInapplicableFunc(func(a orders.Order) (string, bool) {
				return orderInapplicableBackend(cityPath, cfg, a)
			})))
		register(doctor.NewOrderOutcomeHealthyCheck(cfg, cityPath))
		register(doctor.NewOrderDispatchFloorCheck(cfg, cityPath,
			doctor.WithOrderDispatchFloorInapplicableFunc(func(a orders.Order) (string, bool) {
				return orderInapplicableBackend(cityPath, cfg, a)
			})))
		register(newCodexHooksDriftCheck(cityPath, codexHookWorkDirs(cityPath, cfg)))
		register(doctor.NewRigPackCoverageCheck(cfg, cityPath))
		register(newPackRuntimesDoctorCheck(cfg))
		register(newPromptDeliveryBudgetDoctorCheck(cityPath, cfg, exec.LookPath))
		register(newMCPConfigDoctorCheck(cityPath, cfg, exec.LookPath))
		register(newMCPSharedTargetDoctorCheck(cityPath, cfg, exec.LookPath))
		register(newMCPAdoptionDoctorCheck(cityPath, cfg, exec.LookPath))
	}
	if _, rawCfgErr := loadCityConfigForEditFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml")); rawCfgErr == nil {
		register(newBuiltinImportDoctorCheck(cityPath))
		register(newImportStateDoctorCheck(cityPath))
		register(newGascityPackBindingDoctorCheck(cityPath))
		register(newJsonlArchiveDoctorCheck(cityPath))
	}

	// System formulas/orders now ship via the core bootstrap pack; pack
	// materialization and the bootstrap collision checks cover what the
	// legacy SystemFormulasCheck used to verify.

	// Pack cache check (if config has remote packs).
	if cfgErr == nil && cfg != nil && len(cfg.Packs) > 0 {
		register(doctor.NewPackCacheCheck(cfg.Packs, cityPath))
	}

	// Pack-source credential check: validates credentials.toml load and reports
	// which remote imports lack a matching rule.
	if cfgErr == nil && cfg != nil {
		register(doctor.NewPackCredentialsCheck(cfg.Imports))
	}

	// Infrastructure checks — universal dependencies.
	// dolt/bd/flock are checked by pack doctor scripts (check-bd.sh,
	// check-dolt.sh) which also verify versions and service health.
	register(doctor.NewBinaryCheck("tmux", "", exec.LookPath))
	register(doctor.NewBinaryCheck("git", "", exec.LookPath))
	register(doctor.NewBinaryCheck("jq", "", exec.LookPath))
	register(doctor.NewBinaryCheck("pgrep", "", exec.LookPath))
	register(doctor.NewBinaryCheck("lsof", "", exec.LookPath))
	// beads.role must be set before any bd command runs; check it here so
	// the missing-role error appears before the downstream data/Dolt checks
	// that will all fail for the same root cause.
	if initNeedsBdTooling(cityPath) {
		register(&doctor.BeadsRoleCheck{})
		// The city's pinned bd against the range this gc supports: one
		// root cause the store checks below would otherwise report as
		// symptoms.
		register(newBDVersionRangeDoctorCheck(cityPath))
	}
	if bdBatchFileCheckApplies(cityPath) {
		register(newBdBatchFileCheck(cityPath))
	}
	registerWindowsSymlinksCheck(register)

	// Controller check + supervisor HTTP check + session checks. Session
	// checks are read-only reporting and register regardless of controller
	// state (GH#5742); only their Fix() remediation defers to a running
	// controller, guarded inside ZombieSessionsCheck.Fix and
	// OrphanSessionsCheck.Fix via doctor.IsControllerRunning.
	controllerRunning := opts.ControllerRunning
	register(doctor.NewControllerCheck(cityPath, controllerRunning))
	register(doctor.NewSupervisorHTTPCheck(opts.SupervisorRunning))
	register(doctor.NewSupervisorUnitOwnershipCheck(opts.SupervisorRunning, opts.SupervisorPID, opts.SupervisorUnitOwnership))
	register(doctor.NewSupervisorBinaryCheck(opts.SupervisorRunning, opts.SupervisorPID, opts.SupervisorBinary))

	// sessionSP is the session provider the session checks read, and the
	// ownerless-runtimes check after them; sessionSPErr is why there is none.
	var sessionSP runtime.Provider
	sessionSPErr := errors.New("the session provider was not built")
	if cfgErr == nil && cfg != nil {
		cityName := loadedCityName(cfg, cityPath)
		st := cfg.Workspace.SessionTemplate
		// The session provider reads the city store as it is built, so a
		// stopped proxied city gets the not-running lines without building it.
		if cityStoreStopped {
			for _, name := range []string{"agent-sessions", "zombie-sessions", "orphan-sessions"} {
				register(storeGate.StandIn(name, []string{cityPath}, []string{"city"}))
			}
		} else {
			sp, err := newSessionProvider()
			if err != nil {
				register(doctor.ErrorCheck("session-provider", err.Error()))
				sessionSPErr = err
			} else {
				registry := doctorSessionRegistry(cityPath, cfg)
				register(doctor.NewAgentSessionsCheck(cfg, cityName, st, sp, registry))
				register(doctor.NewZombieSessionsCheck(cfg, cityName, st, sp))
				register(doctor.NewOrphanSessionsCheck(cfg, cityName, st, sp, registry))
				sessionSP = sp
			}
		}
	}

	storeFactory := storeGate.StoreFactory(perRunStoreFactory(openStoreForCity(cityPath)))

	// One preflight gates all store-dependent checks so outages are not re-probed (#5064).
	storeOK := true
	// storePreflightPassed is strictly stronger than storeOK: it means the
	// probe actually ran and the controller's own read succeeded. storeOK stays
	// true when the probe is skipped and when it failed in a non-outage shape
	// (isBeadStoreUnreachable deliberately excludes missing/uninitialized
	// stores). Only a check that asserts a differential against the controller
	// needs the stronger signal.
	storePreflightPassed := false
	var storePreflightErr error
	var activeRigs []config.Rig
	if cfgErr == nil && cfg != nil {
		suspState, _ := loadSuspensionState(fsys.OSFS{}, cityPath)
		activeRigs = make([]config.Rig, 0, len(cfg.Rigs))
		for _, rig := range cfg.Rigs {
			if suspensionstate.EffectiveRigSuspended(suspState, rig.Name, rig.EffectiveSuspendedOnStart()) {
				continue
			}
			if strings.TrimSpace(rig.Path) == "" {
				continue
			}
			activeRigs = append(activeRigs, rig)
		}
		var probeErr error
		// The preflight is a store read, so it is not run against a stopped
		// proxied city; the checks it gates report "not checked" instead.
		if !opts.SkipStorePreflight && !cityStoreStopped {
			probeErr = doctorBeadStorePreflight(cityPath, storeFactory)
			storePreflightPassed = probeErr == nil
		}
		if isBeadStoreUnreachable(probeErr) {
			storeOK = false
			storePreflightErr = probeErr
			// Register early so the preflight error precedes omitted store checks.
			skipCount := beadStorePreflightSkipCount(len(activeRigs))
			register(doctor.ErrorCheck("bead-store-preflight", beadStorePreflightSkipMessage(skipCount, len(activeRigs), storePreflightErr)))
		}
	}

	// Data checks.
	if cfgErr == nil && cfg != nil {
		register(doctor.NewBDSplitStoreCheck(cityPath))
		if storeOK {
			registerCityStoreCheck(doctor.NewBeadsStoreCheck(cityPath, openStoreResultForCity(cityPath)))
			registerCityStoreCheck(newV2RoutedToNamespaceCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newExecutorIdentityResidueCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newCensusOwnerLivenessCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newRunTargetRoutedToBackfillCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newRouteRecoveryQuarantineCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newCrossStoreGatesCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newStorageRigsCheck(cfg, cityPath))
			registerCityStoreCheck(newStorageSplitCheck(cfg, cityPath))
			registerCityStoreCheck(newFullScanHeadroomCheck(cityPath, func(ctx context.Context) (beads.FullScanHeadroom, bool, error) {
				store, err := storeFactory(cityPath)
				if err != nil {
					return beads.FullScanHeadroom{}, false, fmt.Errorf("opening the city bead store: %w", err)
				}
				// The factory hands out the store under cmd/gc's bead-policy
				// layer, which beads.As does not see through: count the engine
				// below it.
				base, _, _ := unwrapBeadPolicyStore(store)
				return beads.FullScanHeadroomOf(ctx, base)
			}))
			registerCityStoreCheck(newDanglingBlockingEdgesCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newHoldLabelRoutedToCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newPoolIdleRoutedWorkCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newUnreachableRoutedWorkCheck(cfg, cityPath, func(path string, q beads.ListQuery) ([]beads.Bead, error) {
				store, err := storeFactory(path)
				if err != nil {
					return nil, fmt.Errorf("opening bead store: %w", err)
				}
				return store.List(q)
			}))
			registerCityStoreCheck(newV2DemandMigrationsCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newV2SessionMigrationCheck(cfg, cityPath))
			registerCityStoreCheck(newExecRuntimeIdentityCheck(cfg, cityPath, sessionSP, sessionSPErr))
			if !cityStoreStopped {
				reconcilerCheck.capabilities = func() ([]v2StoreCapability, error) {
					store, err := storeFactory(cityPath)
					if err != nil {
						return nil, err
					}
					routes := cliStorageRoutes(cityPath)
					return v2ClassStoreCapabilities(resolveSessionStore(routes, store, cfg, cityPath, nil), resolveGraphStore(routes, store, cfg, cityPath, nil), true), nil
				}
			}
			registerCityStoreCheck(newWorkOptionMetadataMigrationCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newBacklogDepthCheck(cityPath, storeFactory))
			registerCityStoreCheck(newOrderTrackingRetentionCheck(cityPath, storeFactory))
			registerCityStoreCheck(&sessionModelDoctorCheck{cfg: cfg, cityPath: cityPath, newStore: storeFactory})
			registerCityStoreCheck(newStartupHealthEpisodesCheck(cfg, cityPath, storeFactory))
			registerCityStoreCheck(newOwnerlessRuntimesCheck(cfg, cityPath, storeFactory, sessionSP, sessionSPErr))
			registerCityStoreCheck(newProgramCaptureDoctorCheck(cfg, func() (*sessionBeadSnapshot, error) {
				store, err := storeFactory(cityPath)
				if err != nil {
					return nil, fmt.Errorf("opening the city bead store: %w", err)
				}
				return loadSessionBeadSnapshot(cliSessionStore(store, cfg, cityPath))
			}, sessionSP, sessionSPErr))
			// One live city per bead store (city_presence.go). The factory is
			// the run's shared, gated one: doctor closes none of its stores,
			// and a store it leaves cold is reported as not checked.
			registerCityStoreCheck(newSharedBeadStoreCheck(cityPath, loadedCityName(cfg, cityPath), cityPresenceCheckTargets(cityPath, cfg), func(root string) (citypresence.Lister, func(), error) {
				store, err := storeFactory(root)
				if err != nil {
					return nil, func() {}, err
				}
				return store, func() {}, nil
			}))
			// Differential probe: the preflight above just proved the store
			// reachable with the controller's environment, so a read that
			// fails under the gate sandbox isolates the sandbox (ga-pqlgh).
			// The check's message asserts that control ("the same read
			// succeeded for the controller"), so it needs the preflight to
			// have actually run and passed — storeOK alone also holds when the
			// probe was skipped or failed in a non-outage shape, and in both
			// of those the assertion would be false. On a stopped proxied city
			// it is listed as not checked, like every other store read.
			if storePreflightPassed || cityStoreStopped {
				registerCityStoreCheck(newGateSandboxReadCheck(cityPath))
			}
		}
	}
	register(newDoctorDoltServerCheck(cityPath, opts.SkipCityDoltCheck))
	// Host-level fork-rate watch: surfaces the per-command data-plane fork storm
	// (gc -> bd.real -> dolt) that operators routinely misread as CPU saturation.
	// Advisory + read-only (/proc/stat); no config needed.
	register(newForkRateCheck())
	// Managed Dolt ops checks (PR 3). Size + config drift are only
	// meaningful when the workspace uses the managed bd/Dolt backend; rigs
	// can inherit the city-managed server even when the city itself is not a
	// managed bd scope. The version check follows the same gate so file-backed
	// and external Dolt workspaces do not get irrelevant local-binary warnings.
	register(doctor.NewDoltNomsSizeCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	// Read-only recovery readiness: the backup and JSONL-export orders
	// maintain only bound scopes, so an unbound database in the shared data
	// dir has no restore source — the database a recovery would silently
	// drop (#1979).
	register(doctor.NewDoltUnboundDatabasesCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	// Preserved corrupt stores from start-time journal-corruption recovery
	// are postmortem evidence; keep reporting them until the operator has
	// confirmed the live database and removed the copy (#1979).
	register(doctor.NewDoltCorruptAsideCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	register(doctor.NewDoltCompactStateCheck(cityPath, opts.SkipManagedDoltCheck))
	register(doctor.NewDoltJournalSizeCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	// Managed Dolt server log growth canary. dolt.log is opened O_APPEND at
	// every start and nothing rotates or truncates it, so it accumulates for
	// the life of the pack runtime directory.
	register(doctor.NewDoltLogSizeCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	register(doctor.NewDoltConfigCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	register(doctor.NewScopedDoltVersionCheckForConfig(cityPath, opts.SkipManagedDoltCheck, cfg, cfgErr))
	// gc migrates a bd database only while bootstrapping it; this names every
	// other one whose schema differs from the linked beads library's, with
	// the command an operator runs (see bd_schema_gap.go).
	register(newBdSchemaDoctorCheck(cfg, activeRigs, opts.SkipRigDoltChecks))
	register(&doctor.EventsLogCheck{})
	register(doctor.NewEventLogSizeCheck())
	// bd auto-backup growth canary. bd's auto-backup pipeline (upstream of
	// gascity, gastownhall/beads#2993) writes to .beads/backup/ on every bd
	// invocation without retention. This check warns before the directory
	// fills the disk and cascades into broken dolt writes.
	register(doctor.NewBdBackupSizeCheckForConfig(cityPath, cfg, cfgErr))
	// Stale bd backup state: corrupt-store quarantines that were never
	// reclaimed and dolt-backup.json registrations pointing at deleted
	// paths (ga-yfbs28).
	register(doctor.NewBdBackupStateCheckForConfig(cityPath, cfg, cfgErr))
	// Backup freshness: a configured bd backup that silently stopped syncing
	// looks healthy to every other backup check while its recovery point ages
	// out — the only surviving backup can be weeks stale before anyone notices.
	register(doctor.NewBdBackupFreshnessCheckForConfig(cityPath, cfg, cfgErr))
	// Backup coverage on the proxied default. Every per-scope backup check
	// goes quiet on a bd-owned proxy root — gc can register nothing there —
	// so one city-level line asks each proxied scope's bd (`bd backup status`)
	// whether it holds a recent backup, or says the store is the only copy when
	// that bd refuses proxied backup. Gated like the custom-types checks: only
	// when the store preflight passed, and never over a suspended rig — bd
	// 1.3.1's `backup status` starts a stopped scope's proxy and Dolt. The
	// check itself also skips any scope whose proxy is not already running.
	// Registered only when the city actually has a proxied scope.
	if storeOK {
		coverageCfg := cfg
		if cfgErr == nil && cfg != nil {
			coverageCfg = &config.City{Rigs: activeRigs}
		}
		if c := doctor.NewProxiedBackupCoverageCheckForConfig(cityPath, coverageCfg, cfgErr, func(scopeRoot string) string {
			return doctorScopeBdBinary(cityPath, scopeRoot)
		}); c != nil {
			register(c)
		}
	}
	// A gc-owned proxied scope whose sidecar does not pin its proxy resident.
	// bd elides a zero idle_timeout, so an absent key means its provider
	// substitutes 30s and retires the proxy and its Dolt child after every
	// quiet period — invisible to every other check, and paid for as a cold
	// start on the next command against that scope. Registered only when the
	// city actually has such a scope.
	if c := doctor.NewProxiedIdleTimeoutCheckForConfig(cityPath, cfg, cfgErr); c != nil {
		register(c)
	}
	// A gc-owned proxied scope exposed to bd's user-level shared-server mode
	// (dolt.shared-server: true in ~/.beads or ~/.config/bd) would have its
	// store relocated into ~/.beads/shared-server, shared with every other
	// city on the host. Registered only when the city has such a scope.
	if cfgErr == nil {
		roots, classifyErrs := gcOwnedProxiedScopeRoots(cityPath, cfg)
		if c := doctor.NewProxiedSharedServerCheck(cityPath, roots, classifyErrs); c != nil {
			register(c)
		}
	}
	// Worktree checks deliberately run even when cfgErr != nil — they
	// only need the city path, and a broken city.toml is exactly when
	// silent disk-fill is most likely. The zero-value DoctorConfig
	// produces sensible 10/50 GB defaults via its accessor methods.
	var doctorCfg config.DoctorConfig
	if cfg != nil {
		doctorCfg = cfg.Doctor
	}
	register(doctor.NewWorktreeDiskSizeCheck(doctorCfg))
	register(doctor.NewNestedWorktreePruneCheck(doctorCfg))

	// Custom types / hold-label conventions — city store (gated with preflight).
	if storeOK {
		registerCityStoreCheck(doctor.NewCustomTypesCheck(cityPath, "city", doctorScopeBdBinary(cityPath, cityPath)))
		registerCityStoreCheck(newHoldLabelConventionsCheck(cityPath, "city", storeFactory))
	}

	// Per-rig checks. Skip effectively-suspended rigs — opening their
	// bead store triggers bd auto-start of orphan Dolt servers (ga-wzk).
	if cfgErr == nil && cfg != nil {
		// bead-store-preflight already registered early (near city data gates) when storeOK is false.
		for _, rig := range activeRigs {
			register(doctor.NewRigPathCheck(rig))
			// Per-bead worktrees live at <rig>/worktrees/, not under
			// $CITY/.gc/worktrees/, so none of the city-scoped worktree
			// checks above can see them.
			register(doctor.NewRigWorktreesCheck(rig, doctorCfg))
			register(doctor.NewRigGitCheck(rig))
			register(doctor.NewRigRootBranchCheck(rig))
			register(doctor.NewRigSSHKeepaliveCheck(rig))
			register(doctor.NewRigBDSplitStoreCheck(cityPath, rig))
			rigScope := []string{rig.Path}
			rigLabel := []string{rig.Name}
			if storeOK {
				register(storeGate.Check(doctor.NewRigBeadsCheck(cityPath, rig, storeFactory), rigScope, rigLabel))
			}
			register(newDoctorRigDoltServerCheck(cityPath, rig, !rigUsesManagedBdStoreContract(cityPath, rig) || opts.SkipRigDoltChecks))
			if storeOK {
				register(storeGate.Check(doctor.NewCustomTypesCheck(rig.Path, rig.Name, doctorScopeBdBinary(cityPath, rig.Path)), rigScope, rigLabel))
				register(storeGate.Check(newHoldLabelConventionsCheck(rig.Path, rig.Name, storeFactory), rigScope, rigLabel))
			}
			// Dolt-backup registration catches the silent gap left by
			// `gc rig add` before the rig is eligible for mol-dog backup
			// automation. Gated to match the sibling dolt-server check:
			// skip non-managed-bdstore rigs and GC_DOLT=skip environments.
			if rigUsesManagedBdStoreContract(cityPath, rig) && !opts.SkipRigDoltChecks {
				register(newDoctorDoltBackupCheck(cityPath, rig, managedDoltDataDir))
				register(newDoctorDoltLocalOnlyCheck(cityPath, rig, managedDoltDataDir))
			}
		}
	}

	// Worktree integrity check.
	register(&doctor.WorktreeCheck{})

	// Pack doctor checks — scripts shipped with packs.
	if cfgErr == nil && cfg != nil {
		for _, entry := range cfg.PackDoctors {
			register(&doctor.PackScriptCheck{
				CheckName: entry.PackName + ":" + entry.Name,
				Script:    entry.RunScript,
				FixScript: entry.FixScript,
				PackDir:   entry.PackDir,
				PackName:  entry.PackName,
				Warmup:    entry.Warmup,
			})
		}
		registerLocalDoctorChecksTo(register, cityPath, cfg.Doctor.Checks)
	}

	return checks
}

// gatherSupervisorUnitOwnership relates the live supervisor PID to gc's own
// systemd user unit for the supervisor-unit-ownership doctor check.
func gatherSupervisorUnitOwnership(pid int) doctor.SupervisorUnitOwnership {
	raw := supervisorDetermineUnitOwnership(pid)
	return doctor.SupervisorUnitOwnership{
		Status:     raw.Status,
		Unit:       raw.Unit,
		UnitActive: raw.UnitActive,
		UnitPID:    raw.UnitPID,
		ProbeErr:   raw.ProbeErr,
	}
}

// doDoctor runs the health checks and prints results. With opts.Checks set it
// runs only those checks and derives the exit code from them alone.
func doDoctor(opts doctorOpts, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc doctor: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Deliberately no d.Wait() here: gc doctor's whole point in bounding a check
	// is that a wedged one cannot stall the command, and waiting on an abandoned
	// goroutine would restore exactly that hang. Nothing this function owns
	// outlives the process, and ctx holds no handle a late writer can corrupt --
	// an abandoned check writes only to its own private buffer. A future caller
	// that reuses a Doctor in-process must call Wait before releasing ctx.
	d := &doctor.Doctor{CheckTimeout: opts.CheckTimeout}
	// Identical bd reads are shared across this run's checks; see bdReadMemo.
	defer installDoctorBdReadMemo(d, cityPath)()
	ctx := &doctor.CheckContext{CityPath: cityPath, Verbose: opts.Verbose}
	cfg, cfgErr := loadCityConfig(cityPath, stderr)
	if cfgErr == nil {
		resolveRigPaths(cityPath, cfg.Rigs)
	}
	controllerRunning := doctor.IsControllerRunning(cityPath)
	supervisorPID := supervisorAliveHook()
	supervisorRunning := supervisorPID != 0
	var supervisorUnitOwnership doctor.SupervisorUnitOwnership
	var supervisorBinary doctor.SupervisorBinary
	if supervisorPID != 0 {
		supervisorBinary = gatherSupervisorBinary(supervisorPID)
		supervisorUnitOwnership = gatherSupervisorUnitOwnership(supervisorPID)
	}
	skipRigDoltChecks := gcDoltSkip()
	skipCityDoltCheck := skipRigDoltChecks || (!scopeUsesManagedBdStoreContract(cityPath, cityPath) && !workspaceNeedsCityDoltCheck(cityPath, cfg))
	skipManagedDoltCheck := managedDoltOpsCheckSkip(cityPath, cfg, cfgErr)
	// Resolve the rollout-gate snapshot for the doctor section from the on-disk
	// config plus THIS doctor process's env (Resolve's default LookupEnv); a
	// running controller may have latched a different value from its own boot
	// env, so the rendered lines are advisory, not the live latch (guarded:
	// Resolve errors on a nil cfg).
	var rolloutFlags rollout.Flags
	var rolloutResolveErr error
	if cfgErr == nil && cfg != nil {
		rolloutFlags, rolloutResolveErr = rollout.Resolve(cfg, rollout.ResolveOptions{})
	}
	registered := buildDoctorChecks(cityPath, cfg, cfgErr, buildDoctorChecksOpts{
		Stderr:                  stderr,
		ControllerRunning:       controllerRunning,
		SupervisorRunning:       supervisorRunning,
		SupervisorPID:           supervisorPID,
		SupervisorUnitOwnership: supervisorUnitOwnership,
		SupervisorBinary:        supervisorBinary,
		SkipCityDoltCheck:       skipCityDoltCheck,
		SkipManagedDoltCheck:    skipManagedDoltCheck,
		SkipRigDoltChecks:       skipRigDoltChecks,
		RolloutFlags:            rolloutFlags,
		RolloutResolveErr:       rolloutResolveErr,
	})
	selected, unmatched := doctor.SelectChecks(registered, splitDoctorCheckNames(opts.Checks))
	if len(unmatched) > 0 {
		reportUnknownDoctorChecks(unmatched, registered, opts.JSON, stdout, stderr)
		return 1
	}
	if opts.Fix {
		if gaps := doctorFixPrerequisiteGaps(selected, registered); len(gaps) > 0 {
			reportDoctorFixPrerequisiteGaps(gaps, opts.JSON, stdout, stderr)
			return 1
		}
	}
	for _, check := range selected {
		d.Register(check)
	}

	var report *doctor.Report
	if opts.JSON {
		report = d.RunCollect(ctx, opts.Fix)
		if err := writeDoctorJSON(stdout, report); err != nil {
			fmt.Fprintf(stderr, "gc doctor: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	} else {
		report = d.Run(ctx, stdout, opts.Fix)
		doctor.PrintSummary(stdout, report)
	}

	if report.BlockingFailed > 0 {
		return doctorBlockingFailureExitCode
	}
	return 0
}

// doctorBlockingFailureExitCode is the exit code gc doctor returns when any
// blocking check fails. The --json failure record carries it as
// error.exit_code, so the record and the process agree.
const doctorBlockingFailureExitCode = 1

// maxDoctorCheckSuggestions bounds the "did you mean" list so one typo cannot
// print most of the registry inline. The full list still follows in text mode.
const maxDoctorCheckSuggestions = 5

// doctorUnknownCheckErrorCode is the error code an unresolvable --check name
// reports under --json, so a caller can branch on it without parsing prose.
const doctorUnknownCheckErrorCode = "unknown_check"

// doctorUnknownCheckFailure is the --json payload for an unresolvable --check
// name. It is the shared failure envelope (schemas/failure.schema.json), not a
// doctor report, because a report-shaped payload gets ok:true from
// withDefaultSuccessOK and carries zeroed counts with an empty results array —
// a run that measured nothing reading clean to exactly the caller this flag
// exists to protect. registered_checks rides along under the schema's
// additionalProperties, so the caller learns what it could have asked for
// without a second invocation.
type doctorUnknownCheckFailure struct {
	jsonSchemaErrorPayload
	RegisteredChecks []string `json:"registered_checks,omitempty"`
}

// doctorFixPrerequisites maps a check to the checks whose fix has to run before
// its own. Doctor runs fixes in registration order, so a full `gc doctor --fix`
// honors this by construction; `--check X --fix` runs only what it names and
// would skip the handoff. packv2-import-state owns the wave-1 public-pack
// sources that builtin-pack-imports deliberately leaves alone, and it reads
// the imports builtin-pack-imports adds first
// (TestDoDoctorFixConvergesWave1CityRootImportsThroughImportState).
var doctorFixPrerequisites = map[string][]string{
	"packv2-import-state": {"builtin-pack-imports"},
}

// doctorFixPrerequisiteGaps returns one "X's fix needs Y first" entry for each
// selected check whose registered fix-time prerequisite is not also selected.
// A prerequisite that is not registered in this workspace is no gap: there is
// nothing to run first. Refusing beats pulling the prerequisite in silently,
// because a --check run reports exactly the checks the caller named.
func doctorFixPrerequisiteGaps(selected, registered []doctor.Check) []string {
	named := make(map[string]struct{}, len(selected))
	for _, c := range selected {
		named[c.Name()] = struct{}{}
	}
	exists := make(map[string]struct{}, len(registered))
	for _, name := range doctor.CheckNames(registered) {
		exists[name] = struct{}{}
	}
	var gaps []string
	for _, c := range selected {
		for _, pre := range doctorFixPrerequisites[c.Name()] {
			_, isNamed := named[pre]
			if _, isRegistered := exists[pre]; isRegistered && !isNamed {
				gaps = append(gaps, fmt.Sprintf("%s's fix needs %s to run first (add --check %s)", c.Name(), pre, pre))
			}
		}
	}
	return gaps
}

// doctorFixPrerequisiteErrorCode is the error code a --check --fix run reports
// under --json when a selected check's fix-time prerequisite was not named.
const doctorFixPrerequisiteErrorCode = "doctor_fix_prerequisite_missing"

// reportDoctorFixPrerequisiteGaps refuses a --check --fix run before anything
// runs, so no fix is applied out of order. The caller exits 1.
func reportDoctorFixPrerequisiteGaps(gaps []string, jsonOut bool, stdout, stderr io.Writer) {
	message := "--check --fix: " + strings.Join(gaps, "; ") + "; or drop --check to run every check in order"
	if jsonOut {
		if err := writeCLIJSONLine(stdout, jsonSchemaErrorPayload{
			SchemaVersion: "1",
			OK:            false,
			Error: jsonSchemaErrorDetail{
				Code:     doctorFixPrerequisiteErrorCode,
				Message:  message,
				ExitCode: 1,
			},
		}); err != nil {
			fmt.Fprintf(stderr, "gc doctor: %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return
	}
	fmt.Fprintf(stderr, "gc doctor: %s\n", message) //nolint:errcheck // best-effort stderr
}

// doctorBlockingFailedErrorCode is the error code a --json run reports when
// at least one blocking check failed, mirroring the non-zero exit code.
const doctorBlockingFailedErrorCode = "doctor_blocking_failed"

// doctorBlockingFailure is the --json payload for a run with blocking
// failures. It is the shared failure envelope (schemas/failure.schema.json),
// so ok:false always arrives with an error object, and the full report rides
// along under the schema's additionalProperties so the caller still sees
// which checks failed. Advisory-only failures keep the report shape and
// ok:true, matching the zero exit code.
type doctorBlockingFailure struct {
	jsonSchemaErrorPayload
	doctorJSONReport
}

// reportUnknownDoctorChecks fails a --check run whose names do not all resolve,
// and tells the caller what it could have asked for. Running the names that did
// match would be worse than erroring: a caller filtering doctor output by name
// reads a short result set as a clean one, so a single typo would report health
// nobody measured. The caller exits 1.
func reportUnknownDoctorChecks(unmatched []string, registered []doctor.Check, jsonOut bool, stdout, stderr io.Writer) {
	names := doctor.CheckNames(registered)
	message := unknownDoctorChecksMessage(unmatched, names)
	if jsonOut {
		if err := writeCLIJSONLine(stdout, doctorUnknownCheckFailure{
			jsonSchemaErrorPayload: jsonSchemaErrorPayload{
				SchemaVersion: "1",
				OK:            false,
				Error: jsonSchemaErrorDetail{
					Code:     doctorUnknownCheckErrorCode,
					Message:  message,
					ExitCode: 1,
				},
			},
			RegisteredChecks: names,
		}); err != nil {
			fmt.Fprintf(stderr, "gc doctor: %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return
	}
	fmt.Fprintf(stderr, "gc doctor: %s\n", message)                                //nolint:errcheck // best-effort stderr
	fmt.Fprintf(stderr, "checks registered in this workspace (%d):\n", len(names)) //nolint:errcheck // best-effort stderr
	for _, name := range names {
		fmt.Fprintf(stderr, "  %s\n", name) //nolint:errcheck // best-effort stderr
	}
}

func unknownDoctorChecksMessage(unmatched, registered []string) string {
	var b strings.Builder
	b.WriteString("--check: no registered check matches ")
	for i, name := range unmatched {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q", name)
	}
	if suggestions := doctorCheckSuggestions(unmatched, registered); len(suggestions) > 0 {
		b.WriteString(" (did you mean ")
		for i, name := range suggestions {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%q", name)
		}
		b.WriteString("?)")
	}
	// Naming both readings matters because doctor has no static catalog of
	// every possible check name: a skipped check registers no name at all, so
	// a correct name and a typo are indistinguishable from here.
	fmt.Fprintf(&b, ". This workspace registers %d checks; a check it skips —"+
		" Dolt checks on a file-backed store, any check belonging to a suspended rig, or"+
		" every store-dependent check when bead-store-preflight reports the store unreachable —"+
		" registers no name to match", len(registered))
	return b.String()
}

// maxDoctorCheckNameDistance bounds how far a suggestion may sit from what was
// typed. Two edits catches the everyday slips — a dropped letter, a
// transposition, a wrong one — without pairing "controller" with "custom-types".
const maxDoctorCheckNameDistance = 2

// doctorCheckSuggestions returns registered names worth offering for the
// unmatched ones. Substring matching in both directions covers a name that is
// merely incomplete ("dolt-server" against "rig:core:dolt-server"); edit
// distance covers the misspelling, which substrings miss entirely — "controler"
// is not a substring of "controller" and does not contain it either.
func doctorCheckSuggestions(unmatched, registered []string) []string {
	var suggestions []string
	seen := make(map[string]bool)
	for _, miss := range unmatched {
		lowerMiss := strings.ToLower(strings.TrimSpace(miss))
		if lowerMiss == "" {
			continue
		}
		for _, name := range registered {
			if seen[name] || !doctorCheckNameIsNear(lowerMiss, strings.ToLower(name)) {
				continue
			}
			seen[name] = true
			suggestions = append(suggestions, name)
			if len(suggestions) == maxDoctorCheckSuggestions {
				return suggestions
			}
		}
	}
	return suggestions
}

func doctorCheckNameIsNear(typed, name string) bool {
	if strings.Contains(name, typed) || strings.Contains(typed, name) {
		return true
	}
	return editDistanceAtMost(typed, name, maxDoctorCheckNameDistance)
}

// editDistanceAtMost reports whether a and b are within limit Levenshtein
// edits, computing only the two rows the recurrence needs and bailing out as
// soon as the whole row exceeds the limit.
func editDistanceAtMost(a, b string, limit int) bool {
	ar, br := []rune(a), []rune(b)
	if len(ar) > len(br) {
		ar, br = br, ar
	}
	if len(br)-len(ar) > limit {
		return false
	}
	prev := make([]int, len(ar)+1)
	curr := make([]int, len(ar)+1)
	for i := range prev {
		prev[i] = i
	}
	for j := 1; j <= len(br); j++ {
		curr[0] = j
		rowMin := curr[0]
		for i := 1; i <= len(ar); i++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			curr[i] = min(min(curr[i-1]+1, prev[i]+1), prev[i-1]+cost)
			rowMin = min(rowMin, curr[i])
		}
		if rowMin > limit {
			return false
		}
		prev, curr = curr, prev
	}
	return prev[len(ar)] <= limit
}

type expandedConfigLoadCheck struct{}

func (expandedConfigLoadCheck) Name() string { return "expanded-config-load" }

func (expandedConfigLoadCheck) CanFix() bool { return false }

func (expandedConfigLoadCheck) WarmupEligible() bool { return false }

func (expandedConfigLoadCheck) Fix(_ *doctor.CheckContext) error { return nil }

func (expandedConfigLoadCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	if _, err := loadCityConfig(ctx.CityPath, io.Discard); err != nil {
		return errorCheck("expanded-config-load",
			fmt.Sprintf("expanded config load error: %v", err),
			expandedConfigLoadFixHint(err),
			nil)
	}
	return okCheck("expanded-config-load", "expanded config loaded")
}

func expandedConfigLoadFixHint(err error) string {
	var providerErr *config.ProviderCatalogError
	if errors.As(err, &providerErr) {
		return "run `gc doctor --fix` to add missing builtin provider aliases; add custom providers manually"
	}
	if config.IsFragmentLegacyV1SurfaceError(err) {
		return "move fragment-authored legacy surfaces by hand; `gc doctor --fix` only rewrites root city.toml/pack.toml surfaces"
	}
	return "fix the reported config, include, import, or pack-layout error and rerun gc doctor"
}

func registerLocalDoctorChecks(d *doctor.Doctor, cityPath string, checks []config.LocalDoctorCheck) {
	registerLocalDoctorChecksTo(d.Register, cityPath, checks)
}

func registerLocalDoctorChecksTo(register func(doctor.Check), cityPath string, checks []config.LocalDoctorCheck) {
	for _, check := range checks {
		checkName := "local:" + check.Name
		script, err := resolveLocalDoctorScript(cityPath, check.Script)
		if err != nil {
			register(doctor.ErrorCheck(checkName, err.Error()))
			continue
		}

		packCheck := &doctor.PackScriptCheck{
			CheckName: checkName,
			Script:    script,
			PackDir:   cityPath,
		}
		if check.Fix != "" {
			fixScript, err := resolveLocalDoctorFixScript(cityPath, check.Fix)
			if err != nil {
				register(doctor.ErrorCheck(checkName, err.Error()))
				continue
			}
			packCheck.FixScript = fixScript
		}
		register(packCheck)
	}
}

func resolveLocalDoctorScript(cityPath, scriptPath string) (string, error) {
	return resolveLocalDoctorPath("script", cityPath, scriptPath)
}

func resolveLocalDoctorFixScript(cityPath, fixPath string) (string, error) {
	return resolveLocalDoctorPath("fix path", cityPath, fixPath)
}

func resolveLocalDoctorPath(kind, cityPath, relPath string) (string, error) {
	if relPath == "" {
		return "", fmt.Errorf("%s must not be empty", kind)
	}
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("%s %q must be relative to the city root", kind, relPath)
	}

	candidate := filepath.Clean(filepath.Join(cityPath, relPath))
	absCityPath, err := filepath.Abs(cityPath)
	if err != nil {
		return "", err
	}
	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absCityPath, absCandidate)
	if err != nil {
		return "", err
	}
	if pathutil.IsOutsideDir(rel) {
		return "", fmt.Errorf("%s %q escapes the city directory", kind, relPath)
	}
	return candidate, nil
}

// doctorJSONResult mirrors doctor.CheckResult for JSON output. Keeping the
// shape separate from the internal type keeps the wire format stable if the
// internal struct grows new fields that shouldn't leak out.
type doctorJSONResult struct {
	Name         string   `json:"name"`
	Status       string   `json:"status"`
	Severity     string   `json:"severity"`
	Message      string   `json:"message"`
	FixHint      string   `json:"fix_hint,omitempty"`
	Details      []string `json:"details,omitempty"`
	FixAttempted bool     `json:"fix_attempted,omitempty"`
	FixError     string   `json:"fix_error,omitempty"`
	Fixed        bool     `json:"fixed,omitempty"`
	// TimedOut projects CheckResult.TimedOut so automation can structurally
	// distinguish an abandoned check (outcome unknown, worth retrying) from a
	// check that ran and returned an ordinary advisory error.
	TimedOut bool `json:"timed_out,omitempty"`
	// Payload projects CheckResult.Payload: a check's structured findings, for
	// consumers that must not parse Message. Absent for the checks that set
	// none, which is nearly all of them.
	Payload any `json:"payload,omitempty"`
}

// doctorJSONReport carries no ok or error key of its own: a clean or
// advisory-only run gets ok:true from withDefaultSuccessOK, and a blocking
// failure wraps it in doctorBlockingFailure, whose envelope supplies both.
type doctorJSONReport struct {
	Passed         int                `json:"passed"`
	Warned         int                `json:"warned"`
	Failed         int                `json:"failed"`
	BlockingFailed int                `json:"blocking_failed"`
	Fixed          int                `json:"fixed"`
	Results        []doctorJSONResult `json:"results"`
}

func doctorStatusString(s doctor.CheckStatus) string {
	switch s {
	case doctor.StatusOK:
		return "ok"
	case doctor.StatusWarning:
		return "warning"
	case doctor.StatusError:
		return "error"
	}
	return "unknown"
}

func doctorSeverityString(s doctor.CheckSeverity) string {
	switch s {
	case doctor.SeverityAdvisory:
		return "advisory"
	case doctor.SeverityBlocking:
		return "blocking"
	}
	return "blocking"
}

func writeDoctorJSON(w io.Writer, report *doctor.Report) error {
	out := doctorJSONReport{
		Passed:         report.Passed,
		Warned:         report.Warned,
		Failed:         report.Failed,
		BlockingFailed: report.BlockingFailed,
		Fixed:          report.Fixed,
		Results:        make([]doctorJSONResult, 0, len(report.Results)),
	}
	for _, r := range report.Results {
		out.Results = append(out.Results, doctorJSONResult{
			Name:         r.Name,
			Status:       doctorStatusString(r.Status),
			Severity:     doctorSeverityString(r.Severity),
			Message:      r.Message,
			FixHint:      r.FixHint,
			Details:      r.Details,
			FixAttempted: r.FixAttempted,
			FixError:     r.FixError,
			Fixed:        r.Fixed,
			TimedOut:     r.TimedOut,
			Payload:      r.Payload,
		})
	}
	if report.BlockingFailed > 0 {
		return writeCLIJSONLine(w, doctorBlockingFailure{
			jsonSchemaErrorPayload: jsonSchemaErrorPayload{
				SchemaVersion: "1",
				OK:            false,
				Error: jsonSchemaErrorDetail{
					Code:     doctorBlockingFailedErrorCode,
					Message:  fmt.Sprintf("%d blocking check(s) failed", report.BlockingFailed),
					ExitCode: doctorBlockingFailureExitCode,
				},
			},
			doctorJSONReport: out,
		})
	}
	return writeCLIJSONLine(w, out)
}

// collectPackDirs returns all unique pack directories from the city
// config (both city-level and per-rig). Used to discover pack doctor checks.
func collectPackDirs(cfg *config.City) []string {
	seen := make(map[string]bool)
	var result []string
	for _, dir := range cfg.PackDirs {
		if !seen[dir] {
			seen[dir] = true
			result = append(result, dir)
		}
	}
	for _, dirs := range cfg.RigPackDirs {
		for _, dir := range dirs {
			if !seen[dir] {
				seen[dir] = true
				result = append(result, dir)
			}
		}
	}
	return result
}

// openStoreForCity creates a beads.Store factory rooted in the given city.
// Doctor uses this so rig stores outside the city tree still inherit the
// canonical city topology instead of guessing from the rig path.
func openStoreForCity(cityPath string) func(string) (beads.Store, error) {
	return func(dirPath string) (beads.Store, error) {
		return openStoreAtForCity(dirPath, cityPath)
	}
}

// perRunStoreFactory memoizes a store factory for the length of one doctor
// run, so the dozen-odd store-backed checks share one store per scope instead
// of each opening its own.
//
// No check closes the store it is handed, so reusing the handle is the same
// object lifetime the checks already assume. What it saves is the open: on a
// bd-backed scope that is a version probe, a config read and a custom-types
// read per check, all of them subprocesses. A shared bd-backed handle also
// shares its bd runner, which a doctor run memoizes (see bdReadMemo), so a
// check repeating an earlier check's read may get that earlier answer rather
// than a live re-read.
//
// Failures are memoized too. A store that could not be opened will not open on
// the next check either, and re-attempting it once per check is how one
// unreachable scope turned into a doctor run that spent its whole budget
// failing the same way.
//
// observe, when given, is told each scope directory the factory opens, once,
// when the open succeeds: a caller that owns the run's handles (the guided
// split's demand repairs) closes exactly those.
func perRunStoreFactory(open func(string) (beads.Store, error), observe ...func(dir string)) func(string) (beads.Store, error) {
	type opened struct {
		store beads.Store
		err   error
	}
	var mu sync.Mutex
	cache := map[string]opened{}
	return func(dirPath string) (beads.Store, error) {
		key := normalizePathForCompare(dirPath)
		mu.Lock()
		defer mu.Unlock()
		if got, ok := cache[key]; ok {
			return got.store, got.err
		}
		store, err := open(dirPath)
		cache[key] = opened{store: store, err: err}
		if err == nil {
			for _, o := range observe {
				o(dirPath)
			}
		}
		return store, err
	}
}

// openStoreResultForCity is openStoreForCity's counterpart for checks that
// need the native/fallback selection diagnostic openStoreForCity discards
// (gastownhall/gascity#4245).
func openStoreResultForCity(cityPath string) func(string) (beads.StoreOpenResult, error) {
	return func(dirPath string) (beads.StoreOpenResult, error) {
		return openStoreResultAtForCity(dirPath, cityPath)
	}
}
