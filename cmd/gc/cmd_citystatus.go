package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/worker"
	"github.com/spf13/cobra"
)

// StatusJSON is the JSON output format for gc status.
type StatusJSON struct {
	// CacheAgeS is set only on output read from the city's API: the age in
	// seconds the server reported for the status it answered with
	// (X-GC-Cache-Age-S). Nil, and so absent, on locally built output.
	CacheAgeS     *float64               `json:"_cache_age_s,omitempty"`
	SchemaVersion string                 `json:"schema_version"`
	OK            bool                   `json:"ok"`
	CityName      string                 `json:"city_name"`
	Workspace     WorkspaceJSON          `json:"workspace"`
	CityPath      string                 `json:"city_path"`
	APIURL        string                 `json:"api_url,omitempty"` // config-derived API base URL (cityStatusAPIURL); absent when none is usable
	Controller    ControllerJSON         `json:"controller"`
	Running       bool                   `json:"running"`
	Suspended     bool                   `json:"suspended"`
	Health        HealthJSON             `json:"health"`
	Beads         *beads.BeadsDiagnostic `json:"beads,omitempty"`
	// ConditionalWrites mirrors the API status block verbatim (§12.5).
	ConditionalWrites *api.StatusConditionalWrites `json:"conditional_writes,omitempty"`
	Agents            []StatusAgentJSON            `json:"agents"`
	Rigs              []StatusRigJSON              `json:"rigs"`
	Summary           StatusSummaryJSON            `json:"summary"`
	Partial           bool                         `json:"partial,omitempty"`
	PartialErrors     []string                     `json:"partial_errors,omitempty"`
}

type WorkspaceJSON struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type HealthJSON struct {
	Usable   bool     `json:"usable"`
	Degraded bool     `json:"degraded"`
	Signals  []string `json:"signals,omitempty"`
}

// ControllerJSON represents controller state in JSON output.
type ControllerJSON struct {
	Running bool   `json:"running"`
	PID     int    `json:"pid,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Status  string `json:"status,omitempty"`
}

// StatusAgentJSON represents an agent in the JSON status output.
type StatusAgentJSON struct {
	Name          string    `json:"name"`
	QualifiedName string    `json:"qualified_name"`
	Scope         string    `json:"scope"`
	Running       bool      `json:"running"`
	Suspended     bool      `json:"suspended"`
	Pool          *PoolJSON `json:"pool,omitempty"`
}

// PoolJSON represents pool configuration in JSON output.
type PoolJSON struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// StatusRigJSON represents a rig in the JSON status output.
type StatusRigJSON struct {
	Name                string   `json:"name"`
	Path                string   `json:"path"`
	Prefix              string   `json:"prefix,omitempty"`
	Suspended           bool     `json:"suspended"`
	DefaultSlingTarget  string   `json:"default_sling_target,omitempty"`
	DefaultSlingTargets []string `json:"default_sling_targets,omitempty"`
}

// StatusSummaryJSON is the agent count summary in JSON output.
type StatusSummaryJSON struct {
	TotalAgents   int `json:"total_agents"`
	RunningAgents int `json:"running_agents"`
	// UnknownAgents is how many of TotalAgents the runtime probe never
	// answered for. It is zero unless the status is partial. RunningAgents
	// stays a count of agents observed running, so during partial status
	// TotalAgents-RunningAgents is not a count of stopped agents and
	// UnknownAgents is the part of that difference nothing was learned
	// about. Without it a consumer reads running_agents=0 out of a probe
	// that reached nobody and cannot tell it from a genuinely idle city.
	UnknownAgents     int          `json:"unknown_agents,omitempty"`
	ActiveSessions    int          `json:"active_sessions,omitempty"`
	SuspendedSessions int          `json:"suspended_sessions,omitempty"`
	StoreHealth       *StoreHealth `json:"store_health,omitempty"`
}

// StoreHealth is the JSON shape of the Dolt bead store health block
// surfaced by gc status. See ADR 0002 / bead ga-d5y design D9.
type StoreHealth struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	LiveRows  int    `json:"live_rows"`
	// LiveRowsUnknown is true when the row count failed or timed out.
	// LiveRows, RatioMB, and Warning carry no meaning in that case — a
	// consumer MUST check this field before trusting a "0" LiveRows or a
	// "false" Warning as a real measurement.
	LiveRowsUnknown bool    `json:"live_rows_unknown,omitempty"`
	RatioMB         float64 `json:"ratio_mb_per_row"`
	Warning         bool    `json:"warning"`
	ThresholdMB     float64 `json:"threshold_mb_per_row"`
	LastGCAt        string  `json:"last_gc_at,omitempty"`
	LastGCStatus    string  `json:"last_gc_status,omitempty"`
}

var (
	observeSessionTargetForStatus = workerObserveSessionTargetWithConfig
	openCityStoreAtForStatus      = openObservationCityStoreForStatus
)

var (
	controllerStatusStandaloneFallbackTimeout = 250 * time.Millisecond
	statusObservationTimeout                  = statusObservationTimeoutDefault
	statusSessionSnapshotTimeout              = 3 * time.Second
)

// newStatusCmd creates the "gc status [path]" command.
func newStatusCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonFlag bool
	var formatFlag string
	cmd := &cobra.Command{
		Use:   "status [path|name]",
		Short: "Show city-wide status overview",
		Long: `Shows a city-wide overview: controller state, suspension,
all agents with running status, rigs, and a summary count.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeCityNames,
		RunE: func(_ *cobra.Command, args []string) error {
			format := strings.ToLower(strings.TrimSpace(formatFlag))
			switch format {
			case "", "text", "json":
			default:
				fmt.Fprintf(stderr, "gc status: unsupported format %q\n", formatFlag) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if cmdCityStatus(args, jsonFlag || format == "json", stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Output in JSON format")
	cmd.Flags().StringVar(&formatFlag, "format", "", "Output format: text or json")
	return cmd
}

// cmdCityStatus is the CLI entry point for the city status overview.
// Routes through the supervisor API when a controller is up and falls
// back to the local snapshot builder otherwise.
func cmdCityStatus(args []string, jsonOutput bool, stdout, stderr io.Writer) int {
	cityPath, err := resolveCommandCity(args)
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "city_resolve_failed", fmt.Sprintf("gc status: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc status: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	warnSupervisorBinaryMismatch("gc status", stderr)

	configStderr := stderr
	if jsonOutput {
		configStderr = io.Discard
	}
	cfg, err := loadCityConfig(cityPath, configStderr)
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "config_load_failed", fmt.Sprintf("gc status: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc status: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// The local snapshot opens the bead/Dolt store. Keep it behind the API
	// fallback: the supervisor builds the status from its own caches and
	// bounds the wait for that build (past about 10s it answers with its saved
	// view), so touching the contended local store first defeats the bounded
	// control-plane route and can leave gc status with no output until an
	// external timeout kills it.
	localFallback := func() int {
		return cmdCityStatusLocalFallback(cfg, cityPath, jsonOutput, stdout, stderr)
	}
	c, reason := cityStatusAPIClient(cityPath)
	if c == nil {
		logRoute(stderr, "status", "fallback", reason)
		return localFallback()
	}

	// API rendering only needs the runtime provider for drain-state display;
	// a nil session snapshot deliberately avoids a bead-store read here. ACP
	// route registration then uses deterministic session names, so ACP agents
	// with custom runtime session names may not show "(draining)" in
	// API-rendered text.
	sp, err := newStatusSessionProviderForCityWithSnapshot(cfg, cityPath, nil)
	if err != nil {
		message := fmt.Sprintf("gc status: %v", err)
		if jsonOutput {
			return writeJSONError(stdout, stderr, "session_provider_failed", message, 1)
		}
		fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
		return 1
	}
	dops := newDrainOps(sp)
	return routeCityStatus(cityPath, cfg, dops, c, reason, jsonOutput, stdout, stderr, localFallback)
}

// cmdCityStatusLocalFallback builds the direct-store status view only when no
// supervisor API response is available. Its provider receives the loaded
// session snapshot because ACP transport routing depends on that local state.
func cmdCityStatusLocalFallback(cfg *config.City, cityPath string, jsonOutput bool, stdout, stderr io.Writer) int {
	storeStderr := stderr
	if jsonOutput {
		storeStderr = io.Discard
	}
	store, diagnostic, unavailable, code := openCityStatusStoreState(cityPath, storeStderr)
	if code != 0 {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "store_open_failed", "gc status: opening bead store failed", code)
		}
		return code
	}
	if unavailable != nil && jsonOutput {
		// The JSON payload carries the state as a health signal; stderr names
		// it for the operator reading both streams.
		fmt.Fprintf(stderr, "gc status: %v\n", unavailable) //nolint:errcheck // best-effort stderr
	}
	statusSnapshot := loadStatusSessionSnapshot(cityPath, cfg, observationSessionStore(store, cfg, cityPath), stderr)
	sp, err := newStatusSessionProviderForCityWithSnapshot(cfg, cityPath, statusSnapshot)
	if err != nil {
		message := fmt.Sprintf("gc status: %v", err)
		if jsonOutput {
			return writeJSONError(stdout, stderr, "session_provider_failed", message, 1)
		}
		fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
		return 1
	}
	dops := newDrainOps(sp)
	if jsonOutput {
		return doCityStatusJSONObserved(namedSessionStatusObserved, sp, cfg, cityPath, store, diagnostic, unavailable, statusSnapshot, stdout, stderr)
	}
	return doCityStatusObserved(namedSessionStatusObserved, sp, dops, cfg, cityPath, store, unavailable, statusSnapshot, stdout, stderr)
}

// cityStatusAPIClient returns (client, "") when the API path is available,
// or (nil, reason) when the caller should fall back. Indirected through a
// var so tests inject a client pointed at httptest.Server or force a
// specific fallback reason without spinning up a real controller.
//
// Uses the shared supervisorFallthroughAPIClient helper (gascity ga-tp7,
// ra-r9hm6v) rather than plain apiClient: a supervisor-managed city with no
// standalone [api] port in city.toml — the common case — otherwise falls
// straight to nil here even though the supervisor is reachable, and
// `gc status`'s local fallback re-opens the full local bead/dolt store and
// rescans event archives to rebuild store health, which measured ~9.5s of
// CPU on a 26-agent/1.2GB city versus ~3.65s for the supervisor to build the
// status from its warm caches (#5028), the build `gc status` waits for
// (ga-v1vyh8.17). Status has a local fallback (unlike maintenance), so this
// change only affects the ROUTE picked, not the correctness of either path.
var cityStatusAPIClient = supervisorFallthroughAPIClient

// routeCityStatus dispatches `gc status` to the supervisor API when a
// controller is up; otherwise falls back to the local snapshot builder.
// Emits exactly one route=... log line per exit path (gated on GC_DEBUG).
func routeCityStatus(
	cityPath string,
	cfg *config.City,
	dops drainOps,
	c *api.Client,
	nilReason string,
	jsonOutput bool,
	stdout, stderr io.Writer,
	fallback func() int,
) int {
	var cr api.CachedRead[api.StatusView]
	return routeRead(c, "status", nilReason, stderr,
		func() error {
			var err error
			cr, err = c.GetStatus()
			return err
		},
		func() int { return renderCityStatusFromAPI(cityPath, cfg, cr, dops, jsonOutput, stdout, stderr) },
		fallback,
	)
}

// renderCityStatusFromAPI renders the server's StatusView using the same
// text and JSON formatters as the fallback path. The API path adds
// _cache_age_s on --json output; human output is followed by the cache-age
// footer on stderr when the server's cache is behind (writeCacheAgeFooter).
// The wire rig rows lack the config-derived fields,
// so they are filled from cfg (fillStatusRigConfigFields) to match the
// local route's rows.
//
// Controller authority is not surfaced through the API response (the
// server is the controller, so the CLI resolves that locally via
// controllerStatusForCity — same call the fallback path makes).
func renderCityStatusFromAPI(cityPath string, cfg *config.City, cr api.CachedRead[api.StatusView], dops drainOps, jsonOutput bool, stdout, stderr io.Writer) int {
	snapshot := snapshotFromStatusView(cityPath, cr.Body)
	snapshot.APIURL = cityStatusAPIURL(cfg, snapshot.Controller, stderr)
	fillStatusRigConfigFields(snapshot.Rigs, cfg)
	if jsonOutput {
		writeCityStatusJSONWithCache(snapshot, snapshot.Summary, cr.AgeSeconds, stdout)
		return 0
	}
	renderCityStatusText(snapshot, dops, stdout)
	if cr.Body.SessionCounts.Active > 0 || cr.Body.SessionCounts.Suspended > 0 {
		fmt.Fprintln(stdout)                                                                                                      //nolint:errcheck // best-effort stdout
		fmt.Fprintf(stdout, "Sessions: %d active, %d suspended\n", cr.Body.SessionCounts.Active, cr.Body.SessionCounts.Suspended) //nolint:errcheck // best-effort stdout
	}
	writeCacheAgeFooter(stderr, cr.AgeSeconds, cr.Refresh)
	return 0
}

// snapshotFromStatusView builds a cityStatusSnapshot from the API's
// StatusView so the existing renderCityStatusText + cityStatusJSONFromSnapshot
// helpers produce identical output on the API path.
func snapshotFromStatusView(cityPath string, v api.StatusView) cityStatusSnapshot {
	snapshot := cityStatusSnapshot{
		CityName:          v.CityName,
		CityPath:          v.CityPath,
		Suspended:         v.Suspended,
		Controller:        controllerStatusForCity(cityPath),
		Beads:             v.Beads,
		ConditionalWrites: v.ConditionalWrites,
		Partial:           v.Partial,
		PartialErrors:     append([]string(nil), v.PartialErrors...),
		Summary: StatusSummaryJSON{
			TotalAgents:       v.Summary.TotalAgents,
			RunningAgents:     v.Summary.RunningAgents,
			ActiveSessions:    v.SessionCounts.Active,
			SuspendedSessions: v.SessionCounts.Suspended,
		},
	}
	for _, a := range v.Agents {
		snapshot.Agents = append(snapshot.Agents, cityStatusAgentRow{
			Agent: StatusAgentJSON{
				Name:          a.Name,
				QualifiedName: a.QualifiedName,
				Scope:         a.Scope,
				Running:       a.Running,
				Suspended:     a.Suspended,
			},
			SessionName: a.SessionName,
			GroupName:   a.GroupName,
			ScaleLabel:  a.ScaleLabel,
			Expanded:    a.Expanded,
		})
	}
	for _, r := range v.Rigs {
		snapshot.Rigs = append(snapshot.Rigs, StatusRigJSON{
			Name:      r.Name,
			Path:      r.Path,
			Suspended: r.Suspended,
		})
	}
	for _, ns := range v.NamedSessions {
		snapshot.NamedSessions = append(snapshot.NamedSessions, cityStatusNamedSession{
			Identity: ns.Identity,
			Status:   ns.Status,
			Mode:     ns.Mode,
		})
	}
	if v.StoreHealth != nil {
		snapshot.Summary.StoreHealth = &StoreHealth{
			Path:      v.StoreHealth.Path,
			SizeBytes: v.StoreHealth.SizeBytes,
			LiveRows:  v.StoreHealth.LiveRows,
			// Inverted from the view's positive flag, never inferred from
			// LiveRows == 0: that would report a genuinely empty store as
			// unmeasured and reintroduce the conflation the flag removes.
			// Before the view carried RowsMeasured this field had no source
			// here at all, so it zero-filled to false and told the renderer
			// every API-path count was real — including the ones that were
			// never taken.
			LiveRowsUnknown: !v.StoreHealth.RowsMeasured,
			RatioMB:         v.StoreHealth.RatioMB,
			Warning:         v.StoreHealth.Warning,
			ThresholdMB:     v.StoreHealth.ThresholdMB,
			LastGCAt:        v.StoreHealth.LastGCAt,
			LastGCStatus:    v.StoreHealth.LastGCStatus,
		}
	}
	return snapshot
}

// fillStatusRigConfigFields sets the config-derived rig fields the status API
// does not carry (prefix, default_sling_target, default_sling_targets) from
// the city's own config, matched by rig name, so `gc status --json` prints
// the same rig rows on both routes. renderRigListFromAPI does the same for
// `gc rig list` (#2490). A rig cfg does not name keeps its wire row.
func fillStatusRigConfigFields(rigs []StatusRigJSON, cfg *config.City) {
	if cfg == nil {
		return
	}
	byName := make(map[string]*config.Rig, len(cfg.Rigs))
	for i := range cfg.Rigs {
		byName[cfg.Rigs[i].Name] = &cfg.Rigs[i]
	}
	for i := range rigs {
		rig, ok := byName[rigs[i].Name]
		if !ok {
			continue
		}
		rigs[i].Prefix = rig.EffectivePrefix()
		rigs[i].DefaultSlingTarget = rig.DefaultSlingTarget
		rigs[i].DefaultSlingTargets = append([]string(nil), rig.DefaultSlingTargets...)
	}
}

// writeCityStatusJSONWithCache writes the snapshot's JSON form for output
// read from the city's API, setting StatusJSON.CacheAgeS so _cache_age_s
// prints as the leading key (0 included). There is no envelope wrapper: the
// payload is the same StatusJSON the local route prints, plus that field.
func writeCityStatusJSONWithCache(
	snapshot cityStatusSnapshot,
	summary StatusSummaryJSON,
	ageSeconds float64,
	stdout io.Writer,
) {
	status := cityStatusJSONFromSnapshot(snapshot, summary)
	status.CacheAgeS = &ageSeconds
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		fmt.Fprintf(stdout, "{\"error\": %q}\n", err.Error()) //nolint:errcheck // best-effort stdout
		return
	}
	fmt.Fprintln(stdout, string(data)) //nolint:errcheck // best-effort stdout
}

func observeSessionTargetWithWarning(
	cmdName string,
	cityPath string,
	_ beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	target statusObservationTarget,
	stderr io.Writer,
) worker.LiveObservation {
	// Status already passes a concrete runtime session name. Resolving that
	// string back through the bead store turns stopped pool instances such as
	// "dog-1" into invalid bd show lookups, which can block the overview.
	type observeResult struct {
		observation worker.LiveObservation
		err         error
	}
	done := make(chan observeResult, 1)
	// Read the seam before spawning: a timed-out goroutine can outlive the
	// caller, and with it a test's restore of the package var.
	observe := observeSessionTargetForStatus
	go func() {
		obs, err := observe(cityPath, nil, sp, cfg, target.runtimeSessionName)
		done <- observeResult{observation: obs, err: err}
	}()

	select {
	case result := <-done:
		if result.err != nil {
			markStatusProviderPartial(sp)
			if stderr != nil {
				fmt.Fprintf(stderr, "%s: observing %q: %v\n", cmdName, target.runtimeSessionName, result.err) //nolint:errcheck // best-effort stderr
			}
		}
		return result.observation
	case <-time.After(statusObservationTimeout):
		markStatusProviderPartial(sp)
		if stderr != nil {
			fmt.Fprintf(stderr, "%s: observing %q timed out after %s\n", cmdName, target.runtimeSessionName, statusObservationTimeout) //nolint:errcheck // best-effort stderr
		}
		return worker.LiveObservation{}
	}
}

type statusObservationTarget struct {
	runtimeSessionName string
	sessionID          string
	suspended          bool
}

func loadStatusSessionSnapshot(cityPath string, cfg *config.City, store beads.Store, stderr io.Writer) *sessionBeadSnapshot {
	if store == nil {
		return newSessionBeadSnapshotFromInfos(nil)
	}
	// Callers pass the session coordination-class store (cliSessionStore) so a
	// [beads.classes.sessions] relocation reaches this snapshot; the guard in
	// frontdoor_di_guard_test.go pins that seam at each read-site file.

	// A throwaway, ctx-bound clone of store when it's bd-CLI-backed: on
	// timeout below, canceling reqCtx kills an in-flight bd child instead
	// of abandoning it to run past this function's return (gascity
	// ga-cdmx6x). scopedStoreLike answers (nil, nil) for non-bd-CLI
	// backends, which have no subprocess to leak — those keep reading
	// through store directly, unchanged.
	//
	// SPLIT CAVEAT (must fix in cmd/gc/scoped_store.go before enabling the
	// domain/infra split): scopedStoreLike is CLASS-BLIND — it unwraps to the
	// backing *beads.BdStore and rebuilds a scoped clone from cityPath / the
	// backing Dir(), never re-consulting resolveClassStore. Today that is
	// byte-identical (cliSessionStore is identity, so store's backing Dir() ==
	// cityPath). Once [beads.classes.sessions] relocates to a bd-CLI-backed
	// store, this clone would silently re-point the session read at the WORK
	// store, defeating the cliSessionStore seam above (the DI guard cannot catch
	// it — the cliSessionStore( needle is still present). scopedStoreLike must be
	// made class-preserving (clone what it unwrapped, or refuse to unwrap a
	// relocated store so this keeps reading through the routed store) as part of
	// the split, where a real infra store makes the fix testable.
	reqCtx, cancel := context.WithTimeout(context.Background(), statusSessionSnapshotTimeout)
	defer cancel()
	readStore := store
	if scoped, err := scopedStoreLike(reqCtx, cityPath, cfg, store); err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "gc status: loading session snapshot: resolving store: %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return newSessionBeadSnapshotWithError(fmt.Errorf("loading session snapshot: resolving store: %w", err))
	} else if scoped != nil {
		readStore = scoped
	}

	type snapshotResult struct {
		snapshot *sessionBeadSnapshot
		err      error
	}
	done := make(chan snapshotResult, 1)
	go func() {
		snapshot, err := loadSessionBeadSnapshot(readStore)
		done <- snapshotResult{snapshot: snapshot, err: err}
	}()

	select {
	case result := <-done:
		if result.err != nil {
			if stderr != nil {
				fmt.Fprintf(stderr, "gc status: loading session snapshot: %v\n", result.err) //nolint:errcheck // best-effort stderr
			}
			return newSessionBeadSnapshotWithError(fmt.Errorf("loading session snapshot: %w", result.err))
		}
		if result.snapshot == nil {
			return newSessionBeadSnapshotFromInfos(nil)
		}
		return result.snapshot
	case <-time.After(statusSessionSnapshotTimeout):
		if stderr != nil {
			fmt.Fprintf(stderr, "gc status: loading session snapshot timed out after %s; continuing with runtime-only status\n", statusSessionSnapshotTimeout) //nolint:errcheck // best-effort stderr
		}
		return newSessionBeadSnapshotWithError(fmt.Errorf("loading session snapshot timed out after %s", statusSessionSnapshotTimeout))
	}
}

func statusObservationTargetForIdentity(
	snapshot *sessionBeadSnapshot,
	cityName string,
	identity string,
	sessionTemplate string,
) statusObservationTarget {
	if snapshot != nil {
		if info, ok := snapshot.FindInfoByTemplate(identity); ok {
			if sessionName := strings.TrimSpace(info.SessionNameMetadata); sessionName != "" {
				return statusObservationTarget{
					runtimeSessionName: sessionName,
					sessionID:          info.ID,
					suspended:          sessionMetadataStateInfo(info) == string(session.StateSuspended),
				}
			}
		}
		if info, ok := snapshot.FindInfoByNamedIdentity(identity); ok {
			if sessionName := strings.TrimSpace(info.SessionNameMetadata); sessionName != "" {
				return statusObservationTarget{
					runtimeSessionName: sessionName,
					sessionID:          info.ID,
					suspended:          sessionMetadataStateInfo(info) == string(session.StateSuspended),
				}
			}
		}
	}
	return statusObservationTarget{
		runtimeSessionName: sessionName(nil, cityName, identity, sessionTemplate),
	}
}

func namedSessionBlockedBySuspension(cfg *config.City, agentCfg *config.Agent, suspState suspensionstate.State, suspendedRigs map[string]bool) bool {
	if cfg == nil {
		return false
	}
	if citySuspendedWithState(cfg, suspState) {
		return true
	}
	if agentCfg == nil {
		return false
	}
	return agentCfg.Suspended || (agentCfg.Dir != "" && suspendedRigs[agentCfg.Dir])
}

// doCityStatus prints the city-wide status overview. Accepts injected
// runtime.Provider for testability.
func doCityStatus(
	sp runtime.Provider,
	dops drainOps,
	cfg *config.City,
	cityPath string,
	stdout, stderr io.Writer,
) int {
	store, _, code := openCityStatusStore(cityPath, stderr)
	if code != 0 {
		return code
	}
	return doCityStatusWithStoreAndSnapshot(sp, dops, cfg, cityPath, store, loadStatusSessionSnapshot(cityPath, cfg, cliSessionStore(store, cfg, cityPath), stderr), stdout, stderr)
}

func doCityStatusWithStoreAndSnapshot(
	sp runtime.Provider,
	dops drainOps,
	cfg *config.City,
	cityPath string,
	store beads.Store,
	statusSnapshot *sessionBeadSnapshot,
	stdout, stderr io.Writer,
) int {
	return doCityStatusObserved(namedSessionStatusForCity, sp, dops, cfg, cityPath, store, nil, statusSnapshot, stdout, stderr)
}

// doCityStatusObserved renders status text for a store that may be
// unavailable. An unavailable store is a degraded view, not a load failure,
// when no controller is running: the exit stays 0 so a monitor polling a
// stopped city is not paged for a fact it already knows. With a controller
// running, or with an unreachable store, the missing store is a real fault
// and the exit is 1.
func doCityStatusObserved(
	namedStatus namedSessionStatusFunc,
	sp runtime.Provider,
	dops drainOps,
	cfg *config.City,
	cityPath string,
	store beads.Store,
	unavailable *storeUnavailableError,
	statusSnapshot *sessionBeadSnapshot,
	stdout, stderr io.Writer,
) int {
	snapshot := collectCityStatusSnapshotObserved(namedStatus, sp, cfg, cityPath, store, unavailable, statusSnapshot, stderr)
	renderCityStatusText(snapshot, dops, stdout)

	// Track session-snapshot degradation so we can render the textual report
	// AND signal the failure via exit code. Restores the pre-#2005 contract
	// that monitoring callers rely on (see #2147).
	snapshotDegraded := statusSnapshot.LoadError() != nil

	if store != nil {
		sessions := collectCitySessionCountsObserved(statusSnapshot)
		if sessions.ActiveSessions > 0 || sessions.SuspendedSessions > 0 {
			fmt.Fprintln(stdout)                                                                                            //nolint:errcheck // best-effort stdout
			fmt.Fprintf(stdout, "Sessions: %d active, %d suspended\n", sessions.ActiveSessions, sessions.SuspendedSessions) //nolint:errcheck // best-effort stdout
		}
	}

	if snapshotDegraded || statusStoreUnavailableFails(snapshot) {
		return 1
	}
	return 0
}

// statusStoreUnavailableFails reports whether an unavailable store makes
// gc status fail: always for an unreachable store, and for a stopped or stale
// one only while a controller is running (it should have kept the store up).
func statusStoreUnavailableFails(snapshot cityStatusSnapshot) bool {
	unavailable := snapshot.StoreUnavailable
	if unavailable == nil {
		return false
	}
	return unavailable.State == storeStateUnreachable || snapshot.Controller.Running
}

// doCityStatusJSON outputs city status as JSON. Accepts injected providers
// for testability.
func doCityStatusJSON(
	sp runtime.Provider,
	cfg *config.City,
	cityPath string,
	stdout, stderr io.Writer,
) int {
	store, diagnostic, code := openCityStatusStore(cityPath, stderr)
	if code != 0 {
		return code
	}
	return doCityStatusJSONWithDiagnosticAndSnapshot(sp, cfg, cityPath, store, diagnostic, loadStatusSessionSnapshot(cityPath, cfg, cliSessionStore(store, cfg, cityPath), stderr), stdout, stderr)
}

func doCityStatusJSONWithDiagnosticAndSnapshot(
	sp runtime.Provider,
	cfg *config.City,
	cityPath string,
	store beads.Store,
	diagnostic *beads.BeadsDiagnostic,
	statusSnapshot *sessionBeadSnapshot,
	stdout, stderr io.Writer,
) int {
	return doCityStatusJSONObserved(namedSessionStatusForCity, sp, cfg, cityPath, store, diagnostic, nil, statusSnapshot, stdout, stderr)
}

// doCityStatusJSONObserved is doCityStatusObserved for the JSON payload: the
// unavailable state is carried as a store_<state> health signal.
func doCityStatusJSONObserved(
	namedStatus namedSessionStatusFunc,
	sp runtime.Provider,
	cfg *config.City,
	cityPath string,
	store beads.Store,
	diagnostic *beads.BeadsDiagnostic,
	unavailable *storeUnavailableError,
	statusSnapshot *sessionBeadSnapshot,
	stdout, stderr io.Writer,
) int {
	snapshot := collectCityStatusSnapshotObserved(namedStatus, sp, cfg, cityPath, store, unavailable, statusSnapshot, stderr)
	snapshot.Beads = diagnostic
	// Track session-snapshot degradation so we can emit the JSON payload AND
	// signal the failure via exit code. Restores the pre-#2005 contract that
	// monitoring callers rely on (see #2147).
	snapshotDegraded := statusSnapshot.LoadError() != nil
	if store != nil {
		sessions := collectCitySessionCountsObserved(statusSnapshot)
		snapshot.Summary.ActiveSessions = sessions.ActiveSessions
		snapshot.Summary.SuspendedSessions = sessions.SuspendedSessions
	}

	status := cityStatusJSONFromSnapshot(snapshot, snapshot.Summary)
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "gc status: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintln(stdout, string(data)) //nolint:errcheck // best-effort stdout
	if snapshotDegraded || statusStoreUnavailableFails(snapshot) {
		return 1
	}
	return 0
}

func controllerStatusForCity(cityPath string) ControllerJSON {
	_, registered, err := registeredCityEntry(cityPath)
	observedSupervisorPID := 0
	if err == nil && registered {
		ctrl := ControllerJSON{Mode: "supervisor"}
		if pid := supervisorAliveHook(); pid != 0 {
			observedSupervisorPID = pid
			ctrl.PID = pid
			if running, status, known := supervisorCityRunningHook(cityPath); known {
				ctrl.Running = running
				ctrl.Status = status
				return ctrl
			}
			if supervisorAliveHook() != 0 {
				ctrl.Status = "unknown"
				return ctrl
			}
		}
	}
	if observedSupervisorPID != 0 {
		if identity := controllerIdentityWithin(cityPath, controllerStatusStandaloneFallbackTimeout); identity.PID != 0 {
			mode := identity.HostingMode
			if !mode.known() && identity.PID == observedSupervisorPID {
				// PID equality ties this legacy numeric-only controller response
				// to the supervisor observed immediately before the retry.
				mode = controllerHostingSupervisor
			}
			return ControllerJSON{Running: true, PID: identity.PID, Mode: string(mode)}
		}
	}
	if identity := controllerIdentityHook(cityPath); identity.PID != 0 {
		return ControllerJSON{Running: true, PID: identity.PID, Mode: string(identity.HostingMode)}
	}
	if err == nil && registered {
		return ControllerJSON{Mode: "supervisor"}
	}
	return ControllerJSON{}
}

func controllerIdentityWithin(cityPath string, timeout time.Duration) controllerIdentityReply {
	if timeout <= 0 {
		return probeControllerIdentity(cityPath)
	}
	deadline := time.Now().Add(timeout)
	for {
		if identity := probeControllerIdentity(cityPath); identity.PID != 0 {
			return identity
		}
		if time.Now().After(deadline) {
			return controllerIdentityReply{}
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func controllerSupervisorStatusText(status string) string {
	switch status {
	case "":
		return "city stopped"
	case "loading_config":
		return "loading configuration"
	case "starting_bead_store":
		return "starting bead store"
	case "resolving_formulas":
		return "resolving formulas"
	case "adopting_sessions":
		return "adopting sessions"
	case "starting_agents":
		return "starting agents"
	case "init_failed":
		return "init failed"
	default:
		return strings.ReplaceAll(status, "_", " ")
	}
}

func controllerStatusLine(ctrl ControllerJSON) string {
	switch ctrl.Mode {
	case "supervisor":
		if ctrl.Running {
			return fmt.Sprintf("supervisor-managed (PID %d)", ctrl.PID)
		}
		if ctrl.PID != 0 {
			return fmt.Sprintf("supervisor-managed (PID %d, %s)", ctrl.PID, controllerSupervisorStatusText(ctrl.Status))
		}
		return "supervisor-managed (supervisor not running)"
	case "standalone":
		if ctrl.Running {
			return fmt.Sprintf("standalone-managed (PID %d)", ctrl.PID)
		}
	}
	if ctrl.Running {
		return fmt.Sprintf("controller running (PID %d, hosting mode unknown)", ctrl.PID)
	}
	return "stopped"
}

func controllerStatusGuidance(ctrl ControllerJSON, cityPath string) []string {
	quotedPath := shellQuotePath(cityPath)
	startCommand := "gc start " + quotedPath

	switch ctrl.Mode {
	case "standalone":
		if !ctrl.Running {
			return nil
		}
		authority := "Authority: standalone controller"
		if ctrl.PID != 0 {
			authority = fmt.Sprintf("Authority: standalone controller PID %d", ctrl.PID)
		}
		return []string{
			authority,
			"Next: gc stop " + quotedPath + " && " + startCommand + " to hand ownership to the supervisor",
		}
	case "supervisor":
		if ctrl.PID == 0 {
			return []string{
				"Authority: supervisor registry; no supervisor process is running",
				"Next: " + startCommand + " to start the supervisor and reconcile this city",
			}
		}
		lines := []string{fmt.Sprintf("Authority: supervisor process PID %d", ctrl.PID)}
		if ctrl.Running {
			return lines
		}
		if ctrl.Status == "" || ctrl.Status == "unknown" {
			return append(lines, "Next: "+startCommand+" to ask the supervisor to start this city")
		}
		if ctrl.Status == "init_failed" {
			return append(lines, "Next: gc supervisor logs to see the init failure")
		}
		return append(lines, "Next: gc supervisor logs to inspect startup progress")
	}
	if ctrl.Running {
		authority := "Authority: controller hosting mode unknown"
		if ctrl.PID != 0 {
			authority = fmt.Sprintf("Authority: controller PID %d; hosting mode unknown", ctrl.PID)
		}
		return []string{
			authority,
			"Next: upgrade or restart the running controller to restore authoritative hosting information",
		}
	}
	return nil
}
