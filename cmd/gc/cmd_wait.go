package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/logutil"
	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storebinding"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/spf13/cobra"
)

const (
	waitBeadType  = sessionpkg.WaitBeadType
	waitBeadLabel = sessionpkg.WaitBeadLabel

	waitStatePending  = "pending"
	waitStateReady    = "ready"
	waitStateClosed   = "closed"
	waitStateCanceled = "canceled"
	waitStateExpired  = "expired"
	waitStateFailed   = "failed"
)

type waitSetStateResult struct {
	WaitID      string
	ReadyWaitID string
	Retried     bool
	RetriedFrom string
}

type sessionWaitDeps struct {
	sessions         *sessionpkg.Store
	dependencies     waitDependencyReader
	now              func() time.Time
	createdBySession string
	pokeController   func() error
}

type waitDependencyReader interface {
	Get(string) (beads.Bead, error)
}

type waitDependencyReaderFunc func(string) (beads.Bead, error)

func (f waitDependencyReaderFunc) Get(id string) (beads.Bead, error) {
	return f(id)
}

// errWaitDependencyUnproven marks a dependency lookup that found nothing over a
// frame narrower than the city. It is deliberately NOT beads.ErrNotFound:
// prepareWaitWakeStateWithSnapshot FAILS a wait on a proved absence, which is
// terminal and destructive, so "no leg could answer" must never arrive wearing
// the same error as "this bead does not exist".
var errWaitDependencyUnproven = errors.New("wait dependency absence not proved: no leg could answer")

// waitDependencyPlanReader resolves a wait's dependency beads through the
// residency resolver's BY-ID door, over a topology the caller captured once,
// instead of over a store list assembled here.
//
// # Why ByID and not the work federation
//
// A wait dependency is read BY ID, and the binding leads for an id inside a
// relocated class's reserved namespace: that is what makes a graph-class step a
// wait can watch visible at all (#5488), and it is what stops the read landing
// on the frozen pre-migration twin `gc storage migrate` left in the work ledger
// when the id was minted before the cutover and preserved across it (ga-cu12x).
// The list this replaced went through storeref.Resolve, whose PrefixOwner fast
// path routes on the id's own prefix and therefore answered every such id from
// the retained copy no matter which store the caller put first.
//
// Outside every reserved namespace the plan is the house by-id order — the
// unretired binding residence probes, then the city work ledger, then the rig
// legs whose configured prefix covers the id — so a co-resident id still answers
// from the copy `gc ready` serves and the claim lands on.
//
// # The topology is captured, not re-derived
//
// Re-planning per dependency from a city path could open a second engine on a
// binding root and answer from a different handle than the one the tick's other
// reads used. The plan itself is per-id (a ByID plan is id-specific), but every
// plan is cut from the one captured frame.
type waitDependencyPlanReader struct {
	topo storeref.Topology
	// outOfFrame says what this frame leaves out of the city, or is empty when
	// it leaves out nothing. A bead the frame cannot reach is out of FRAME, not
	// out of the city, so a miss over it is not proof and must not fail a wait
	// the whole city would satisfy.
	outOfFrame string
}

// newWaitDependencyPlanReader captures the frame the dependency reads plan over,
// and what that frame leaves out.
func newWaitDependencyPlanReader(topo storeref.Topology, narrowedBySuspension bool) waitDependencyPlanReader {
	return waitDependencyPlanReader{topo: topo, outOfFrame: waitFrameGap(topo, narrowedBySuspension)}
}

// waitFrameGap names every part of the city this frame cannot answer for.
//
// Two things put a store out of frame, and they arrive from opposite
// directions. Suspension is TOLD to the constructor: the caller already dropped
// the rig from the serving set, so the leg is simply not there. A prefix fault
// is READ off the frame itself: the leg is there, and the by-id plan declines
// to reach it because the prefix the city configured for that rig is not the
// prefix its store declares (storeref.Topology.PrefixFaults).
//
// A rig leg the plan gates out on an AGREEING prefix is neither, and must not
// be listed here. Gating on the configured prefix is how absence stays provable
// at all: on any multi-rig city most legs are gated out of most by-id plans, so
// a rule that called every one of them a gap would make "this dependency is
// gone" unprovable and a wait on a genuinely deleted dependency would pend
// forever.
func waitFrameGap(topo storeref.Topology, narrowedBySuspension bool) string {
	var gaps []string
	if narrowedBySuspension {
		gaps = append(gaps, "a suspended rig is out of frame")
	}
	for _, fault := range topo.PrefixFaults() {
		gaps = append(gaps, fault.String())
	}
	return strings.Join(gaps, "; ")
}

// Get answers three ways, and keeping them distinct is the point of the type: a
// hit, a PROVED absence (beads.ErrNotFound, which fails the wait), and an
// unproved one (errWaitDependencyUnproven, which retains it).
//
// A read that FAILED is neither: it surfaces as itself. The resolver's by-id
// plan makes every leg fatal, and a fault is never flattened into absence here
// — the pass reports it and retries on the next tick rather than reaping a
// waiter over a store it could not read.
func (r waitDependencyPlanReader) Get(id string) (beads.Bead, error) {
	bead, err := byIDBeadForTopology(r.topo, id)
	switch {
	case err == nil:
		return bead, nil
	case errors.Is(err, beads.ErrNotFound) && r.outOfFrame != "":
		return beads.Bead{}, fmt.Errorf("%w: %s", errWaitDependencyUnproven, r.outOfFrame)
	default:
		return beads.Bead{}, err
	}
}

func newWaitCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Inspect and manage durable session waits",
	}
	cmd.AddCommand(
		newWaitListCmd(stdout, stderr),
		newWaitInspectCmd(stdout, stderr),
		newWaitCancelCmd(stdout, stderr),
		newWaitReadyCmd(stdout, stderr),
	)
	return cmd
}

func newSessionWaitCmd(stdout, stderr io.Writer) *cobra.Command {
	var depIDs []string
	var matchAny bool
	var note string
	var sleep bool
	cmd := &cobra.Command{
		Use:   "wait [session-id-or-alias]",
		Short: "Register a dependency wait for a session",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionWait(args, depIDs, matchAny, note, sleep, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().StringSliceVar(&depIDs, "on-beads", nil, "bead IDs to watch")
	cmd.Flags().BoolVar(&matchAny, "any", false, "wake when any watched bead closes (default: all)")
	cmd.Flags().StringVar(&note, "note", "", "reminder text delivered when the wait is satisfied")
	cmd.Flags().BoolVar(&sleep, "sleep", false, "set wait hold so the session can drain to sleep")
	return cmd
}

func newWaitListCmd(stdout, stderr io.Writer) *cobra.Command {
	var stateFilter string
	var sessionFilter string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List durable waits",
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdWaitList(stateFilter, sessionFilter, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&stateFilter, "state", "", "filter by wait state")
	cmd.Flags().StringVar(&sessionFilter, "session", "", "filter by session ID")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	return cmd
}

func newWaitInspectCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "inspect <wait-id>",
		Short: "Show details for a wait",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdWaitInspect(args[0], jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	return cmd
}

func newWaitCancelCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "cancel <wait-id>",
		Short: "Cancel a wait",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if jsonOutput {
				result, code := cmdWaitSetStateResult(args[0], waitStateCanceled, io.Discard, stderr)
				if code != 0 {
					return errExit
				}
				return writeManagementActionJSON(stdout, managementActionResult{
					Command: commandName("wait", "cancel"),
					Action:  "cancel",
					Name:    result.WaitID,
					State:   waitStateCanceled,
				})
			}
			if cmdWaitSetState(args[0], waitStateCanceled, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSONL format")
	return cmd
}

func newWaitReadyCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "ready <wait-id>",
		Short: "Manually mark a wait ready",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if jsonOutput {
				result, code := cmdWaitSetStateResult(args[0], waitStateReady, io.Discard, stderr)
				if code != 0 {
					return errExit
				}
				payload := managementActionResult{
					Command: commandName("wait", "ready"),
					Action:  "ready",
					Name:    result.WaitID,
					State:   waitStateReady,
				}
				if result.Retried {
					payload.Retried = managementBoolPtr(true)
					payload.RetriedFrom = result.RetriedFrom
					payload.ReadyWaitID = result.ReadyWaitID
				}
				return writeManagementActionJSON(stdout, payload)
			}
			if cmdWaitSetState(args[0], waitStateReady, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSONL format")
	return cmd
}

func cmdSessionWait(args, depIDs []string, matchAny bool, note string, sleep bool, stdout, stderr io.Writer) int {
	if len(depIDs) == 0 {
		fmt.Fprintln(stderr, "gc session wait: at least one --on-beads value is required") //nolint:errcheck
		return 1
	}
	if strings.TrimSpace(note) == "" {
		fmt.Fprintln(stderr, "gc session wait: --note is required") //nolint:errcheck
		return 1
	}
	store, code := openCityStore(stderr, "gc session wait")
	if store == nil {
		return code
	}
	target := ""
	if len(args) > 0 {
		target = args[0]
	} else {
		target = os.Getenv("GC_SESSION_ID")
	}
	if target == "" {
		fmt.Fprintln(stderr, "gc session wait: session not specified (pass an ID/name or set $GC_SESSION_ID)") //nolint:errcheck
		return 1
	}
	if err := waitLifecycleEnabled(); err != nil {
		fmt.Fprintf(stderr, "gc session wait: %v\n", err) //nolint:errcheck
		return 1
	}
	if sleep {
		cityPath, err := resolveCity()
		if err != nil || !cityUsesManagedReconciler(cityPath) {
			fmt.Fprintln(stderr, "gc session wait: a managed controller must be running when --sleep is used") //nolint:errcheck
			return 1
		}
	}
	cityPath, cityErr := resolveCity()
	var cfg *config.City
	if cityErr == nil {
		cfg, _ = loadCityConfig(cityPath, stderr)
	}
	// Route SESSION/wait access to the session coordination-class store; identity
	// today (cfg nil / cityPath "" on resolve failure -> identity).
	sessStore := cliSessionStore(store, cfg, cityPath)
	sessFront := sessionFrontDoor(sessStore)
	sessionID, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, target)
	if err != nil {
		fmt.Fprintf(stderr, "gc session wait: %v\n", err) //nolint:errcheck
		return 1
	}
	dependencies := waitDependencyReaderFunc(func(depID string) (beads.Bead, error) {
		return loadWaitDependencyBead(cityPath, store, depID)
	})
	return doSessionWait(sessionID, depIDs, matchAny, note, sleep, stdout, stderr, sessionWaitDeps{
		sessions:         sessFront,
		dependencies:     dependencies,
		now:              time.Now,
		createdBySession: os.Getenv("GC_SESSION_ID"),
		pokeController: func() error {
			resolvedCityPath, err := resolveCity()
			if err != nil {
				return nil
			}
			return enqueueController(resolvedCityPath, reconcilekey.Session(sessionID))
		},
	})
}

func doSessionWait(sessionID string, depIDs []string, matchAny bool, note string, sleep bool, stdout, stderr io.Writer, deps sessionWaitDeps) int {
	for _, depID := range depIDs {
		if _, err := deps.dependencies.Get(depID); err != nil {
			fmt.Fprintf(stderr, "gc session wait: dependency %s: %v\n", depID, err) //nolint:errcheck
			return 1
		}
	}
	depMode := "all"
	if matchAny {
		depMode = "any"
	}
	now := deps.now().UTC()
	wait, err := deps.sessions.CreateWait(sessionpkg.WaitSpec{
		SessionID:        sessionID,
		Kind:             "deps",
		DepIDs:           depIDs,
		DepMode:          depMode,
		Note:             note,
		CreatedBySession: deps.createdBySession,
		Now:              now,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gc session wait: creating wait: %v\n", err) //nolint:errcheck
		return 1
	}
	ready, depErr := depsWaitReadyDetailedFrom(deps.dependencies, wait)
	if depErr != nil {
		if err := deps.sessions.FailWait(wait.ID, now, depErr.Error()); err != nil {
			fmt.Fprintf(stderr, "gc session wait: setting failed state: %v\n", err) //nolint:errcheck
		}
		fmt.Fprintf(stderr, "gc session wait: dependency state check: %v\n", depErr) //nolint:errcheck
		return 1
	}
	if ready {
		if err := deps.sessions.MarkWaitReady(wait.ID, now); err != nil {
			fmt.Fprintf(stderr, "gc session wait: setting ready state: %v\n", err) //nolint:errcheck
			return 1
		}
		fmt.Fprintf(stdout, "Registered wait %s for session %s (already ready).\n", wait.ID, sessionID) //nolint:errcheck
		return 0
	}
	if sleep {
		if err := setSessionWaitHold(deps.sessions, sessionID); err != nil {
			fmt.Fprintf(stderr, "gc session wait: setting wait hold: %v\n", err) //nolint:errcheck
			return 1
		}
		if err := deps.pokeController(); err != nil && !noteWorkerSitePoke(stderr, "gc session wait", err) {
			fmt.Fprintf(stderr, "gc session wait: poking controller: %v\n", err) //nolint:errcheck
			return 1
		}
		fmt.Fprintf(stdout, "Registered wait %s for session %s.\nSession %s draining to sleep.\n", wait.ID, sessionID, sessionID) //nolint:errcheck
		return 0
	}
	fmt.Fprintf(stdout, "Registered wait %s for session %s.\n", wait.ID, sessionID) //nolint:errcheck
	return 0
}

func cmdWaitList(stateFilter, sessionFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	return routeReadCmd("wait list", stderr, waitListAPIClient, func(cityPath string, c *api.Client, nilReason string) int {
		return routeWaitList(cityPath, c, nilReason, stateFilter, sessionFilter, jsonOutput, stdout, stderr)
	})
}

// waitListAPIClient is indirected so tests inject a client pointed at
// httptest.Server (or force a specific fallback reason) without spinning
// up a real controller.
var waitListAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// routeWaitList dispatches `gc wait list` through the supervisor API when a
// controller is up; otherwise falls back to the local store iterator. It is a
// three-rung ladder: the typed /v0/waits endpoint (rung 1), the legacy
// generic-beads leg when an old server lacks that route (rung 2), and the local
// store leg for connection/cache errors (rung 3). Exactly one route=... line per
// exit path (gated on GC_DEBUG).
func routeWaitList(cityPath string, c *api.Client, nilReason, stateFilter, sessionFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	const cmdName = "wait list"
	if c != nil {
		cr, err := c.ListWaits(stateFilter, sessionFilter)
		if err == nil {
			logRoute(stderr, cmdName, "api", "")
			emitWaitListPartialNotice(stderr, cr.Body)
			return renderWaitList(cityPath, cr.Body.Waits, cr.AgeSeconds, cr.Refresh, stateFilter, sessionFilter, jsonOutput, stdout, stderr)
		}
		// Rung 2: an old server lacks /v0/waits (404 with no problem+json body);
		// serve via the generic gc:wait beads endpoint instead.
		if api.IsRouteMissing(err) {
			lr, lerr := c.ListWaitsViaBeads()
			if lerr == nil {
				logRoute(stderr, cmdName, "api-legacy", "route-missing")
				emitWaitListPartialNotice(stderr, lr.Body)
				return renderWaitList(cityPath, lr.Body.Waits, lr.AgeSeconds, lr.Refresh, stateFilter, sessionFilter, jsonOutput, stdout, stderr)
			}
			err = lerr
		}
		if !api.ShouldFallbackForRead(c, err) {
			logRoute(stderr, cmdName, "api", "error")
			fmt.Fprintf(stderr, "gc wait list: %v\n", err) //nolint:errcheck
			return 1
		}
		logRoute(stderr, cmdName, "fallback", api.FallbackReason(c, err))
	} else {
		logRoute(stderr, cmdName, "fallback", nilReason)
	}
	return doWaitListFallback(cityPath, stateFilter, sessionFilter, jsonOutput, stdout, stderr)
}

// emitWaitListPartialNotice surfaces a degraded (partial) wait read on stderr
// without failing the command, matching the generic /beads partial contract: the
// surviving rows still render, and the operator sees the degradation. Both the
// typed /waits rung and the legacy generic-beads rung carry
// Partial/PartialErrors.
func emitWaitListPartialNotice(stderr io.Writer, wl api.WaitList) {
	if !wl.Partial {
		return
	}
	detail := strings.Join(wl.PartialErrors, "; ")
	if detail == "" {
		detail = "partial wait read"
	}
	fmt.Fprintf(stderr, "gc wait list: %s; showing partial results\n", detail) //nolint:errcheck
}

// renderWaitList applies the idempotent client-side stable ascending sort and
// state/session filter over already-projected WaitInfo, so the typed rung, the
// legacy rung, and the local fallback produce byte-identical output. Human
// output is followed by the cache-age footer on stderr when the server's cache
// is behind (writeCacheAgeFooter).
func renderWaitList(cityPath string, waits []sessionpkg.WaitInfo, ageSeconds float64, refresh api.CacheRefresh, stateFilter, sessionFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	items := append([]sessionpkg.WaitInfo(nil), waits...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	filtered := filterWaitListItems(items, stateFilter, sessionFilter)
	if jsonOutput {
		return writeWaitListJSON(stdout, stderr, cityPath, filtered)
	}
	writeWaitListTable(filtered, stdout)
	writeCacheAgeFooter(stderr, ageSeconds, refresh)
	return 0
}

func doWaitListFallback(cityPath, stateFilter, sessionFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	store, err := openStoreAtForCity(cityPath, cityPath)
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "store_open_failed", fmt.Sprintf("gc wait list: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc wait list: %v\n", err)                  //nolint:errcheck
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck
		return 1
	}
	// Route SESSION/wait access to the session coordination-class store; identity today.
	cfg, _ := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	sessFront := sessionFrontDoor(cliSessionStore(store, cfg, cityPath))
	return doWaitListFromSessionStore(sessFront, cityPath, stateFilter, sessionFilter, jsonOutput, stdout, stderr)
}

func doWaitListFromSessionStore(sessFront *sessionpkg.Store, cityPath, stateFilter, sessionFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	var (
		items []sessionpkg.WaitInfo
		err   error
	)
	if sessionFilter != "" {
		items, err = sessFront.WaitsForSession(sessionFilter)
	} else {
		items, err = sessFront.ListWaits("", "")
	}
	if err != nil {
		switch {
		case isWaitLookupLimitError(err):
			fmt.Fprintf(stderr, "gc wait list: %v; showing capped results\n", err) //nolint:errcheck
		case beads.IsPartialResult(err):
			// The typed store folded the surviving rows through with a
			// PartialResultError (mirrors the /waits handler and the generic /beads
			// contract): show them and flag the degradation instead of dying.
			fmt.Fprintf(stderr, "gc wait list: %v; showing partial results\n", err) //nolint:errcheck
		default:
			fmt.Fprintf(stderr, "gc wait list: %v\n", err) //nolint:errcheck
			return 1
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	filtered := filterWaitListItems(items, stateFilter, "")
	if jsonOutput {
		return writeWaitListJSON(stdout, stderr, cityPath, filtered)
	}
	writeWaitListTable(filtered, stdout)
	return 0
}

func filterWaitListItems(items []sessionpkg.WaitInfo, stateFilter, sessionFilter string) []sessionpkg.WaitInfo {
	filtered := make([]sessionpkg.WaitInfo, 0, len(items))
	for _, item := range items {
		if stateFilter != "" && item.State != stateFilter {
			continue
		}
		if sessionFilter != "" && item.SessionID != sessionFilter {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func writeWaitListTable(items []sessionpkg.WaitInfo, stdout io.Writer) {
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WAIT\tSESSION\tSTATE\tKIND\tNOTE") //nolint:errcheck
	for _, item := range items {
		note := item.Note
		if note == "" {
			note = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", item.ID, item.SessionID, item.State, item.Kind, note) //nolint:errcheck
	}
	_ = tw.Flush()
}

func cmdWaitInspect(waitID string, jsonOutput bool, stdout, stderr io.Writer) int {
	return routeReadCmd("wait inspect", stderr, waitInspectAPIClient, func(cityPath string, c *api.Client, nilReason string) int {
		return routeWaitInspect(cityPath, c, nilReason, waitID, jsonOutput, stdout, stderr)
	})
}

var waitInspectAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// routeWaitInspect dispatches `gc wait inspect <id>` through the supervisor
// API and falls back to a direct store lookup otherwise. Three-rung ladder like
// routeWaitList; a not-a-wait answer (from either the typed not_a_wait 404 or a
// legacy IsWaitBead rejection) is definitive and never triggers a fallback.
func routeWaitInspect(cityPath string, c *api.Client, nilReason, waitID string, jsonOutput bool, stdout, stderr io.Writer) int {
	const cmdName = "wait inspect"
	if c != nil {
		cr, err := c.GetWait(waitID)
		if err == nil {
			logRoute(stderr, cmdName, "api", "")
			return renderWaitInspect(cityPath, cr.Body, cr.AgeSeconds, cr.Refresh, jsonOutput, stdout, stderr)
		}
		var naw *api.NotAWaitError
		if errors.As(err, &naw) {
			logRoute(stderr, cmdName, "api", "error")
			fmt.Fprintf(stderr, "gc wait inspect: %s is not a wait\n", waitID) //nolint:errcheck
			return 1
		}
		if api.IsRouteMissing(err) {
			lr, lerr := c.GetWaitViaBead(waitID)
			if lerr == nil {
				logRoute(stderr, cmdName, "api-legacy", "route-missing")
				return renderWaitInspect(cityPath, lr.Body, lr.AgeSeconds, lr.Refresh, jsonOutput, stdout, stderr)
			}
			if errors.As(lerr, &naw) {
				logRoute(stderr, cmdName, "api-legacy", "error")
				fmt.Fprintf(stderr, "gc wait inspect: %s is not a wait\n", waitID) //nolint:errcheck
				return 1
			}
			err = lerr
		}
		if !api.ShouldFallbackForRead(c, err) {
			logRoute(stderr, cmdName, "api", "error")
			fmt.Fprintf(stderr, "gc wait inspect: %v\n", err) //nolint:errcheck
			return 1
		}
		logRoute(stderr, cmdName, "fallback", api.FallbackReason(c, err))
	} else {
		logRoute(stderr, cmdName, "fallback", nilReason)
	}
	return doWaitInspectFallback(cityPath, waitID, jsonOutput, stdout, stderr)
}

// renderWaitInspect prints one wait as JSON or a human detail block; the human
// block is followed by the cache-age footer on stderr when the server's cache
// is behind (writeCacheAgeFooter).
func renderWaitInspect(cityPath string, wait sessionpkg.WaitInfo, ageSeconds float64, refresh api.CacheRefresh, jsonOutput bool, stdout, stderr io.Writer) int {
	if jsonOutput {
		return writeWaitInspectJSON(stdout, stderr, cityPath, wait)
	}
	writeWaitDetail(wait, stdout)
	writeCacheAgeFooter(stderr, ageSeconds, refresh)
	return 0
}

func doWaitInspectFallback(cityPath, waitID string, jsonOutput bool, stdout, stderr io.Writer) int {
	store, err := openStoreAtForCity(cityPath, cityPath)
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "store_open_failed", fmt.Sprintf("gc wait inspect: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc wait inspect: %v\n", err)               //nolint:errcheck
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck
		return 1
	}
	// Route SESSION/wait access to the session coordination-class store; identity today.
	cfg, _ := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	sessFront := sessionFrontDoor(cliSessionStore(store, cfg, cityPath))
	wait, err := sessFront.GetWait(waitID)
	if err != nil {
		if errors.Is(err, sessionpkg.ErrNotAWait) {
			fmt.Fprintf(stderr, "gc wait inspect: %s is not a wait\n", waitID) //nolint:errcheck
			return 1
		}
		fmt.Fprintf(stderr, "gc wait inspect: %v\n", err) //nolint:errcheck
		return 1
	}
	if jsonOutput {
		return writeWaitInspectJSON(stdout, stderr, cityPath, wait)
	}
	writeWaitDetail(wait, stdout)
	return 0
}

func writeWaitDetail(w sessionpkg.WaitInfo, stdout io.Writer) {
	epoch := w.RegisteredEpoch
	if w.RegisteredResetPending {
		epoch += " (registered during a pending reset)"
	}
	fmt.Fprintf(stdout, "Wait:       %s\n", w.ID)                                        //nolint:errcheck
	fmt.Fprintf(stdout, "Session:    %s\n", w.SessionID)                                 //nolint:errcheck
	fmt.Fprintf(stdout, "State:      %s\n", w.State)                                     //nolint:errcheck
	fmt.Fprintf(stdout, "Kind:       %s\n", w.Kind)                                      //nolint:errcheck
	fmt.Fprintf(stdout, "Deps:       %s (%s)\n", strings.Join(w.DepIDs, ","), w.DepMode) //nolint:errcheck
	fmt.Fprintf(stdout, "Epoch:      %s\n", epoch)                                       //nolint:errcheck
	fmt.Fprintf(stdout, "Attempt:    %s\n", w.DeliveryAttempt)                           //nolint:errcheck
	fmt.Fprintf(stdout, "Nudge:      %s\n", w.NudgeID)                                   //nolint:errcheck
	fmt.Fprintf(stdout, "Note:       %s\n", w.Note)                                      //nolint:errcheck
}

type waitJSON struct {
	ID                     string   `json:"id"`
	SessionID              string   `json:"session_id"`
	SessionName            string   `json:"session_name,omitempty"`
	State                  string   `json:"state"`
	Kind                   string   `json:"kind"`
	DepIDs                 []string `json:"dep_ids,omitempty"`
	DepMode                string   `json:"dep_mode,omitempty"`
	RegisteredEpoch        string   `json:"registered_epoch,omitempty"`
	RegisteredResetPending bool     `json:"registered_reset_pending,omitempty"`
	DeliveryAttempt        string   `json:"delivery_attempt,omitempty"`
	NudgeID                string   `json:"nudge_id,omitempty"`
	Note                   string   `json:"note,omitempty"`
	Status                 string   `json:"status"`
	CreatedAt              string   `json:"created_at,omitempty"`
}

type waitListJSONEnvelope struct {
	SchemaVersion string     `json:"schema_version"`
	CityPath      string     `json:"city_path"`
	Waits         []waitJSON `json:"waits"`
}

type waitInspectJSONEnvelope struct {
	SchemaVersion string   `json:"schema_version"`
	CityPath      string   `json:"city_path"`
	Wait          waitJSON `json:"wait"`
}

func waitJSONFromInfo(w sessionpkg.WaitInfo) waitJSON {
	return waitJSON{
		ID:                     w.ID,
		SessionID:              w.SessionID,
		SessionName:            w.SessionName,
		State:                  w.State,
		Kind:                   w.Kind,
		DepIDs:                 w.DepIDs,
		DepMode:                w.DepMode,
		RegisteredEpoch:        w.RegisteredEpoch,
		RegisteredResetPending: w.RegisteredResetPending,
		DeliveryAttempt:        w.DeliveryAttempt,
		NudgeID:                w.NudgeID,
		Note:                   w.Note,
		Status:                 w.Status,
		CreatedAt:              formatOptionalTime(w.CreatedAt),
	}
}

func writeWaitListJSON(stdout, stderr io.Writer, cityPath string, waits []sessionpkg.WaitInfo) int {
	rows := make([]waitJSON, 0, len(waits))
	for _, wait := range waits {
		rows = append(rows, waitJSONFromInfo(wait))
	}
	payload := waitListJSONEnvelope{
		SchemaVersion: "1",
		CityPath:      cityPath,
		Waits:         rows,
	}
	if err := writeCLIJSONLine(stdout, payload); err != nil {
		fmt.Fprintf(stderr, "gc wait list: encode JSON: %v\n", err) //nolint:errcheck
		return 1
	}
	return 0
}

func writeWaitInspectJSON(stdout, stderr io.Writer, cityPath string, wait sessionpkg.WaitInfo) int {
	payload := waitInspectJSONEnvelope{
		SchemaVersion: "1",
		CityPath:      cityPath,
		Wait:          waitJSONFromInfo(wait),
	}
	if err := writeCLIJSONLine(stdout, payload); err != nil {
		fmt.Fprintf(stderr, "gc wait inspect: encode JSON: %v\n", err) //nolint:errcheck
		return 1
	}
	return 0
}

func cmdWaitSetState(waitID, state string, stdout, stderr io.Writer) int {
	_, code := cmdWaitSetStateResult(waitID, state, stdout, stderr)
	return code
}

func cmdWaitSetStateResult(waitID, state string, stdout, stderr io.Writer) (waitSetStateResult, int) {
	result := waitSetStateResult{WaitID: waitID}
	store, cityPath, code := openCityStoreWithPath(stderr, "gc wait")
	if store == nil {
		return result, code
	}
	// Route SESSION/wait access to the session coordination-class store and the
	// nudge lookup to the nudges class store. Identity today; on a relocated city
	// an unrouted nudge read is silent-empty, which re-delivers a nudge that was
	// already delivered.
	cfg, _ := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	sessFront := sessionFrontDoor(cliSessionStore(store, cfg, cityPath))
	nudges := cliNudgesStore(store, cfg, cityPath)
	w, err := sessFront.GetWait(waitID)
	if err != nil {
		if errors.Is(err, sessionpkg.ErrNotAWait) {
			fmt.Fprintf(stderr, "gc wait: %s is not a wait\n", waitID) //nolint:errcheck
			return result, 1
		}
		fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
		return result, 1
	}
	if state == waitStateReady {
		if err := waitLifecycleEnabled(); err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
	}
	now := time.Now().UTC()
	if state == waitStateReady && w.Status == "closed" {
		if err := waitNoticeHoldsRetry(sessFront, w); err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
		nextAttempt, err := nextWaitDeliveryAttempt(sessFront, nudgeShadows(nudges), w)
		if err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
		retried, err := sessFront.RetryClosedWait(waitID, nextAttempt, now)
		if err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
		fmt.Fprintf(stdout, "Retried wait %s as %s.\n", waitID, retried.ID) //nolint:errcheck
		result.WaitID = retried.ID
		result.ReadyWaitID = retried.ID
		result.Retried = true
		result.RetriedFrom = waitID
		return result, 0
	}
	switch state {
	case waitStateReady:
		nextAttempt, err := nextWaitDeliveryAttempt(sessFront, nudgeShadows(nudges), w)
		if err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
		if err := sessFront.MarkWaitReadyForRedelivery(waitID, nextAttempt, now); err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
	case waitStateCanceled:
		if err := sessFront.CancelWait(waitID, now, ""); err != nil {
			fmt.Fprintf(stderr, "gc wait: %v\n", err) //nolint:errcheck
			return result, 1
		}
	}
	if state == waitStateCanceled {
		if cityPath, err := resolveCity(); err == nil {
			if err := withdrawQueuedWaitNudges(cityPath, []string{w.NudgeID}); err != nil {
				fmt.Fprintf(stderr, "gc wait: withdrawing queued nudge: %v\n", err) //nolint:errcheck
				return result, 1
			}
		}
		if err := clearSessionWaitHoldIfIdle(sessFront, w.SessionID); err != nil {
			fmt.Fprintf(stderr, "gc wait: clearing session wait hold: %v\n", err) //nolint:errcheck
			return result, 1
		}
	}
	fmt.Fprintf(stdout, "Updated wait %s to %s.\n", waitID, state) //nolint:errcheck
	return result, 0
}

// readyWaitSetForList returns the set of session IDs that have a ready wait
// nudge, keyed by session_id. It reads WAIT beads, which are session
// coordination-class: gc:wait maps to coordclass.ClassSessions alongside the
// session lifecycle beads (see internal/coordclass), so under a
// [beads.classes.sessions] relocation `gc session list` reads them from the
// session-class store. `gc session list` consumes it to surface a
// "wait" wake reason.
func readyWaitSetForList(sessFront *sessionpkg.Store) (map[string]bool, error) {
	items, err := sessFront.ListWaits("", "")
	ready := make(map[string]bool)
	for _, item := range items {
		if item.State != waitStateReady {
			continue
		}
		if item.SessionID != "" {
			ready[item.SessionID] = true
		}
	}
	return ready, err
}

const waitLookupLimit = sessionpkg.SessionWaitLookupLimit

func isWaitLookupLimitError(err error) bool {
	return beads.IsLookupLimitError(err)
}

func stampWaitLookupCapDiagnostic(sessFront *sessionpkg.Store, sessionID string, err error, now time.Time, source string) {
	if sessFront == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	var limitErr beads.LookupLimitError
	if !errors.As(err, &limitErr) {
		return
	}
	label := limitErr.Label
	if label == "" {
		label = "session:" + sessionID
	}
	if source == "" {
		source = "wait-lookup"
	}
	batch := map[string]string{}
	sessionpkg.StampWaitLookupCapMetadata(batch, label, limitErr.Limit, now, source)
	if err := sessFront.ApplyPatch(sessionID, batch); err != nil {
		log.Printf("gc wait: recording lookup cap diagnostic for session %s failed: %v", sessionID, err)
	}
}

func stampGlobalWaitLookupCapDiagnostics(sessFront *sessionpkg.Store, sessionBeads *sessionBeadSnapshot, err error, now time.Time) {
	for _, sessionInfo := range sessionBeads.OpenInfos() {
		stampWaitLookupCapDiagnostic(sessFront, sessionInfo.ID, err, now, "wake-state-global")
	}
}

func loadWaitsForWakeState(sessFront *sessionpkg.Store, sessionBeads *sessionBeadSnapshot) ([]sessionpkg.WaitInfo, error) {
	// Open sessions get per-session coverage; waits tied only to closed
	// sessions can fall outside the newest global capped window under
	// saturation, with cap diagnostics as the operator signal.
	waits, seen, err := loadWaitsForOpenSessionsWithSeen(sessFront, sessionBeads)
	if err != nil {
		return nil, err
	}
	globalWaits, err := sessFront.ListWaits("", "")
	if err != nil {
		if !isWaitLookupLimitError(err) {
			return nil, err
		}
		stampGlobalWaitLookupCapDiagnostics(sessFront, sessionBeads, err, time.Now().UTC())
		log.Printf("gc wait: global wake-state wait lookup failed; continuing with open-session waits: %v", err)
	}
	for _, wait := range globalWaits {
		if seen[wait.ID] {
			continue
		}
		seen[wait.ID] = true
		waits = append(waits, wait)
	}
	return waits, nil
}

func loadWaitsForOpenSessions(sessFront *sessionpkg.Store, sessionBeads *sessionBeadSnapshot) ([]sessionpkg.WaitInfo, error) {
	waits, _, err := loadWaitsForOpenSessionsWithSeen(sessFront, sessionBeads)
	return waits, err
}

func loadWaitsForOpenSessionsWithSeen(sessFront *sessionpkg.Store, sessionBeads *sessionBeadSnapshot) ([]sessionpkg.WaitInfo, map[string]bool, error) {
	seen := map[string]bool{}
	if !sessFront.Backed() || sessionBeads == nil {
		return nil, seen, nil
	}
	waits := []sessionpkg.WaitInfo(nil)
	for _, sessionInfo := range sessionBeads.OpenInfos() {
		sessionWaits, err := sessFront.WaitsForSession(sessionInfo.ID)
		if err != nil {
			if !isWaitLookupLimitError(err) {
				return nil, seen, err
			}
			stampWaitLookupCapDiagnostic(sessFront, sessionInfo.ID, err, time.Now().UTC(), "wake-state-session")
			log.Printf("gc wait: session %s wait lookup capped; continuing with filtered partial waits: %v", sessionInfo.ID, err)
		}
		for _, wait := range sessionWaits {
			if seen[wait.ID] {
				continue
			}
			seen[wait.ID] = true
			waits = append(waits, wait)
		}
	}
	return waits, seen, nil
}

func depsWaitReady(store beads.Store, wait sessionpkg.WaitInfo) bool {
	ready, err := depsWaitReadyDetailed(store, wait)
	return err == nil && ready
}

func depsWaitReadyDetailed(store beads.Store, wait sessionpkg.WaitInfo) (bool, error) {
	return depsWaitReadyDetailedFrom(store, wait)
}

func depsWaitReadyDetailedFrom(dependencies waitDependencyReader, wait sessionpkg.WaitInfo) (bool, error) {
	depIDs := wait.DepIDs
	if len(depIDs) == 0 {
		return false, nil
	}
	mode := wait.DepMode
	closedCount := 0
	foundAny := false
	var missingErr error
	// An unproved absence can neither ready a wait nor fail one, so it is carried
	// to the end: a later dependency may still answer the question outright.
	var unprovenErr error
	for _, depID := range depIDs {
		dep, err := dependencies.Get(depID)
		if err != nil {
			if errors.Is(err, errWaitDependencyUnproven) {
				if unprovenErr == nil {
					unprovenErr = fmt.Errorf("dependency %s: %w", depID, err)
				}
				continue
			}
			if errors.Is(err, beads.ErrNotFound) {
				if mode != "any" {
					return false, fmt.Errorf("dependency %s: %w", depID, err)
				}
				if missingErr == nil {
					missingErr = fmt.Errorf("dependency %s: %w", depID, err)
				}
				continue
			}
			return false, fmt.Errorf("dependency %s: %w", depID, err)
		}
		foundAny = true
		if dep.Status == "closed" {
			closedCount++
			if mode == "any" {
				return true, nil
			}
		}
	}
	if unprovenErr != nil {
		// Reported ahead of missingErr on purpose: if one dependency could not be
		// read, "every dependency is missing" is not proved either, so the wait
		// must pend rather than fail.
		return false, unprovenErr
	}
	if mode == "any" {
		if !foundAny && missingErr != nil {
			return false, missingErr
		}
		return false, nil
	}
	return closedCount == len(depIDs), nil
}

// loadWaitDependencyBead reads a wait's dependency on the ONE-SHOT plane.
//
// The binding is resolved FIRST, and the scan below is only what answers for an
// id no binding holds. The scan's work axis is the city's store DIRECTORIES, and
// a relocated class binding is not one of them — so before this leg went in
// front, a dependency `gc storage migrate` had moved was not merely unrouted. The
// scan answered, successfully, with the permanently-open copy the migration
// retained in the city store, and a waiter on that dependency slept forever.
//
// Same defect the controller arm carried (waitDependencyPlanReader's
// predecessor, ga-qdt5y.16), reached by a different code path; both arms now end
// on the resolver.
//
// #5488 put a classBindingForID probe here first, which closed the blindness but
// restated the judgement: its own class-leads rule, its own refusal arm, and a
// second Get of a row the probe had already read. cliByIDBindingOwner is the
// same question asked of storeref — the binding leads for an id inside its
// reserved namespace, every unretired binding is a residence probe for an id
// inside none, a refusal is classified by the leg's role, and beadForOwner
// consumes the row the winning probe already paid for.
func loadWaitDependencyBead(cityPath string, cityStore beads.Store, depID string) (beads.Bead, error) {
	if strings.TrimSpace(cityPath) == "" {
		if cityStore == nil {
			return beads.Bead{}, beads.ErrNotFound
		}
		return cityStore.Get(depID)
	}
	owner, ownedByBinding, err := cliByIDBindingOwner(cityPath, depID)
	if err != nil {
		return beads.Bead{}, err
	}
	if ownedByBinding {
		return beadForOwner(owner, depID)
	}
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		return beads.Bead{}, err
	}
	cityRoot := filepath.Clean(cityPath)
	// A scope whose store will not open is not a scope that lacks the
	// dependency. It is remembered, and if no other scope holds the id the read
	// fails with it rather than answering ErrNotFound — which the wait consumes
	// as a deleted dependency, so one rig outage failed the wait for good
	// (read-audit R15).
	var openErr error
	for _, scopeRoot := range convoyStoreCandidates(cfg, cityPath, depID) {
		scopeRoot = resolveStoreScopeRoot(cityPath, scopeRoot)
		if scopeRoot == cityRoot && cityStore != nil {
			dep, err := cityStore.Get(depID)
			if err == nil {
				return dep, nil
			}
			if !errors.Is(err, beads.ErrNotFound) {
				return beads.Bead{}, err
			}
			continue
		}
		scopeStore, err := waitDependencyScopeStore(scopeRoot, cityPath)
		if err != nil {
			if openErr == nil {
				openErr = fmt.Errorf("opening the bead store at %s to read wait dependency %s: %w", scopeRoot, depID, err)
			}
			continue
		}
		dep, err := scopeStore.Get(depID)
		if err == nil {
			return dep, nil
		}
		if !errors.Is(err, beads.ErrNotFound) {
			return beads.Bead{}, err
		}
	}
	if openErr != nil {
		return beads.Bead{}, openErr
	}
	return beads.Bead{}, beads.ErrNotFound
}

// waitDependencyScopeStore opens one scope's store for loadWaitDependencyBead;
// a variable so a test can make a scope's open fail.
var waitDependencyScopeStore = openStoreAtForCity

func prepareWaitWakeState(store beads.Store, now time.Time) (map[string]bool, error) {
	return prepareWaitWakeStateForCity("", store, now)
}

func prepareWaitWakeStateForCity(cityPath string, store beads.Store, now time.Time) (map[string]bool, error) {
	// Single-store wrapper: fan the one work store into every class param so the
	// ~22 existing test call sites stay untouched. Route the session arm through
	// the session coordination-class store (via cliSessionFrontDoor) so a
	// [beads.classes.sessions] relocation reaches it; identity to the work store
	// today.
	var cfg *config.City
	if strings.TrimSpace(cityPath) != "" {
		cfg, _ = loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	}
	dependencies := waitDependencyReaderFunc(func(depID string) (beads.Bead, error) {
		return loadWaitDependencyBead(cityPath, store, depID)
	})
	return prepareWaitWakeStateWithSnapshot(cliSessionFrontDoor(store, cfg, cityPath), dependencies, cliNudgesStore(store, cfg, cityPath), now, nil)
}

func prepareWaitWakeStateWithSnapshot(sessFront *sessionpkg.Store, dependencies waitDependencyReader, nudges beads.NudgesStore, now time.Time, sessionBeads *sessionBeadSnapshot) (map[string]bool, error) {
	return prepareWaitWakeStateHooked(sessFront, dependencies, nudges, now, sessionBeads, waitWakeHooks{})
}

// waitWakeHooks are the v2 waits step's seams in prepareWaitWakeState; the
// zero value is legacy's. clearHold clears a session's wait hold once its
// waits end (nil: clearSessionWaitHoldIfIdle). pending sees each deps wait
// left pending.
type waitWakeHooks struct {
	clearHold func(sessFront *sessionpkg.Store, sessionID string) error
	pending   func(wait sessionpkg.WaitInfo)
}

func prepareWaitWakeStateHooked(sessFront *sessionpkg.Store, dependencies waitDependencyReader, nudges beads.NudgesStore, now time.Time, sessionBeads *sessionBeadSnapshot, hooks waitWakeHooks) (map[string]bool, error) {
	clearHold := hooks.clearHold
	if clearHold == nil {
		clearHold = clearSessionWaitHoldIfIdle
	}
	pending := hooks.pending
	if pending == nil {
		pending = func(sessionpkg.WaitInfo) {}
	}
	if sessionBeads == nil {
		var err error
		sessionBeads, err = loadSessionBeadSnapshot(sessFront.Store().Store)
		if err != nil {
			return nil, err
		}
	}
	waits, err := loadWaitsForWakeState(sessFront, sessionBeads)
	if err != nil {
		return nil, err
	}
	readyWaitSet := make(map[string]bool)
	for _, wait := range waits {
		state := wait.State
		sessionID := wait.SessionID
		if sessionID == "" {
			continue
		}
		if isWaitTerminal(state) {
			continue
		}
		sessionInfo, ok := sessionBeads.FindInfoByID(sessionID)
		if !ok {
			if wait.RegisteredEpoch != "" {
				var found bool
				sessionInfo, found, err = lookupSessionBeadByIDInfo(sessFront, sessionID)
				if err != nil {
					return nil, err
				}
				if !found {
					continue
				}
			} else {
				continue
			}
		}
		if wait.ContinuationStale(sessionInfo) {
			if err := sessFront.CancelWait(wait.ID, now, "continuation-stale"); err != nil {
				return nil, err
			}
			if err := clearHold(sessFront, sessionID); err != nil {
				return nil, err
			}
			continue
		}
		if sessionInfo.Closed {
			if err := sessFront.CancelWait(wait.ID, now, "session-closed"); err != nil {
				return nil, err
			}
			continue
		}
		if !ok {
			continue
		}
		if expiresAt := wait.ExpiresAt; expiresAt != "" {
			if ts, err := time.Parse(time.RFC3339, expiresAt); err == nil && !ts.After(now) {
				if err := sessFront.ExpireWait(wait.ID, now); err != nil {
					return nil, err
				}
				if err := clearHold(sessFront, sessionID); err != nil {
					return nil, err
				}
				continue
			}
		}
		if state == waitStateReady {
			// Wait-nudge shadow lookup rides the nudges class; the wait bead
			// itself is session-class. Route each to its own store; identity today.
			done, err := finalizeReadyWaitFromNudge(sessFront, nudges, wait, now)
			if err != nil {
				// Retain THIS wait, still ready, and keep going: one wait that
				// cannot be finalized now holds up no other wait in the city.
				logWaitFinalizeFailure(wait, err)
				readyWaitSet[sessionID] = true
				continue
			}
			if done {
				if err := clearHold(sessFront, sessionID); err != nil {
					return nil, err
				}
				continue
			}
			readyWaitSet[sessionID] = true
			continue
		}
		if wait.Kind != "deps" {
			continue
		}
		// The wait bead is session-class; its dependencies can be any class or
		// scope, so resolution is the caller's, through the legs it assembled.
		ready, depErr := depsWaitReadyDetailedFrom(dependencies, wait)
		if depErr != nil {
			if errors.Is(depErr, errWaitDependencyUnproven) {
				// Retain THIS wait and keep going. The frame is narrower than the
				// city — a suspended rig is out of it, and so is a rig whose store
				// declares a prefix its config does not — so a miss over that frame
				// is not the proof this pass reaps a waiter on.
				log.Printf("gc wait: wait %s: %v; retaining the wait for the next pass", wait.ID, depErr)
				pending(wait)
				continue
			}
			if errors.Is(depErr, beads.ErrNotFound) {
				if err := sessFront.FailWait(wait.ID, now, depErr.Error()); err != nil {
					return nil, err
				}
				if err := clearHold(sessFront, sessionID); err != nil {
					return nil, err
				}
				continue
			}
			// An ordinary read fault on ANY leg — rig or city-work, this wait's
			// dependency or any other's — aborts the whole pass and discards every
			// ready wait this pass already found, deliberately: the by-id plan
			// makes every leg fatal (TestPrepareWaitWakeState_DarkCityWorkLegStillAbortsThePass,
			// the "dark serving rig" row of TestPrepareWaitWakeState_ResolvesRigDependencyBeads),
			// and both callers additionally re-zero the ready-wait set on any
			// error from this function, so a failed pass contributes no wake
			// demand from this pass; a wait already marked ready earlier in the
			// pass keeps that state and is still nudged
			// (city_runtime.go, reconcile_steps_waits.go). There is today no
			// signal here that distinguishes "this one dependency's read failed
			// for an isolated reason" from "the store this plan depends on is
			// unreliable enough that nothing it answered this pass should be
			// trusted" — so every read fault is treated as the latter. Relaxing
			// that to let unrelated, independently-provable waits still ready
			// during a degraded pass is a real availability/safety trade-off,
			// not a mechanical change; see gascity#7998.
			return nil, depErr
		}
		if ready {
			if err := sessFront.MarkWaitReady(wait.ID, now); err != nil {
				return nil, err
			}
			readyWaitSet[sessionID] = true
			continue
		}
		pending(wait)
	}
	clearOrphanedWaitHolds(sessFront, sessionBeads, waits, clearHold)
	return readyWaitSet, nil
}

// clearOrphanedWaitHolds re-derives the wait holds owed a clear (mc-q6x43):
// an open row that still carries a wait hold with no non-terminal wait left
// among this pass's waits has its hold cleared, whatever pass ended the wait
// and whether its own clear then lost. clearHold reads the waits again
// fresh, so a wait registered since keeps its hold. A clear that loses every
// CAS, or fails, is owed again and retried on the next pass; a failure is
// logged and spends no other row's clear nor the pass's ready waits.
func clearOrphanedWaitHolds(sessFront *sessionpkg.Store, sessionBeads *sessionBeadSnapshot, waits []sessionpkg.WaitInfo, clearHold func(*sessionpkg.Store, string) error) {
	live := make(map[string]bool, len(waits))
	for _, w := range waits {
		if !isWaitTerminal(w.State) {
			live[w.SessionID] = true
		}
	}
	for _, info := range sessionBeads.OpenInfos() {
		d := sessionpkg.DispositionOfInfo(info)
		if live[info.ID] || (!d.Wait && !d.WaitIntent) {
			continue
		}
		if err := clearHold(sessFront, info.ID); err != nil && !errors.Is(err, errWaitHoldClearContended) {
			log.Printf("gc wait: clearing session %s's orphaned wait hold: %v", info.ID, err)
		}
	}
}

// lookupSessionBeadByIDInfo is the wait-diagnostic fallback that reads a single
// session bead by ID (when it is absent from the snapshot) through the typed
// session front door. It preserves the pre-front-door (Info{}, false, nil)
// not-found contract: a missing bead or a non-session bead is reported as
// "not found, no error", and only a genuine store failure surfaces as an error.
func lookupSessionBeadByIDInfo(sessFront *sessionpkg.Store, id string) (sessionpkg.Info, bool, error) {
	if sessFront == nil || strings.TrimSpace(id) == "" {
		return sessionpkg.Info{}, false, nil
	}
	info, err := sessFront.Get(id)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) || errors.Is(err, sessionpkg.ErrSessionNotFound) {
			return sessionpkg.Info{}, false, nil
		}
		return sessionpkg.Info{}, false, err
	}
	return info, true, nil
}

func dispatchReadyWaitNudges(cityPath string, store beads.Store, _ runtime.Provider, now time.Time) error {
	// Single-store wrapper: fan the one work store into the session and nudges
	// class params so existing test call sites stay untouched. Both arms route
	// through their coordination-class store (cliSessionFrontDoor, cliNudgesStore)
	// so a [beads.classes.*] relocation reaches them; identity to the work store
	// today.
	var cfg *config.City
	if strings.TrimSpace(cityPath) != "" {
		cfg, _ = loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	}
	return dispatchReadyWaitNudgesWithSnapshot(cityPath, cfg, cliSessionFrontDoor(store, cfg, cityPath), cliNudgesStore(store, cfg, cityPath), now, nil)
}

func dispatchReadyWaitNudgesWithSnapshot(cityPath string, cfg *config.City, sessFront *sessionpkg.Store, nudges beads.NudgesStore, now time.Time, sessionBeads *sessionBeadSnapshot) error {
	if sessionBeads == nil {
		var err error
		sessionBeads, err = loadSessionBeadSnapshot(sessFront.Store().Store)
		if err != nil {
			return err
		}
	}
	waits, err := loadWaitsForOpenSessions(sessFront, sessionBeads)
	if err != nil {
		return err
	}
	// The controller's lane host for this sessions store, when it executes
	// message: a ready wait's nudge is then a lane notice for a session it
	// serves (wait_lane_notice.go).
	lane := plannerNoticeLaneFor(sessFront.Store().Store)
	// A wait that fails to dispatch is reported with the others once the
	// pass is done; it holds up none of the waits after it, which a refused
	// or failing one would otherwise starve on every pass.
	var errs []error
	for _, wait := range waits {
		if wait.State != waitStateReady {
			continue
		}
		sessionID := wait.SessionID
		if sessionID == "" {
			continue
		}
		sessionInfo, ok := sessionBeads.FindInfoByID(sessionID)
		if !ok {
			continue
		}
		if !cachedSessionCanReceiveWaitNudge(sessionInfo) {
			continue
		}
		if wait.HeldForPendingReset(sessionInfo) {
			continue
		}
		nudgeID := waitNudgeID(wait)
		if nudgeID == "" {
			continue
		}
		message := strings.TrimSpace(wait.Note)
		if message == "" {
			message = "Wait satisfied."
		}
		message = fmt.Sprintf("Wait satisfied (%s): %s", wait.ID, message)
		// Each attempt is delivered by whichever path recorded it first, so
		// flipping message into or out of [ops] authoritative never sends it
		// twice: a queue item for it stays the attempt's (checked before the
		// lane), and a lane notice for it stays the attempt's after a
		// rollback (checked before the queue; an open notice still drains).
		queued, err := waitNudgeAttemptQueuedOrResolved(nudgeShadows(nudges), nudgeID)
		if err != nil {
			if beads.IsLookupLimitError(err) {
				stampWaitLookupCapDiagnostic(sessFront, sessionID, err, now, "ready-wait-nudge")
				continue
			}
			errs = append(errs, err)
			continue
		}
		if queued {
			continue
		}
		if lane != nil {
			handled, err := dispatchWaitNotice(lane, sessFront, sessionInfo, wait, nudgeID, message)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if handled {
				continue
			}
		}
		noticed, err := waitNoticeRecorded(sessFront, wait, nudgeID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if noticed {
			continue
		}
		// The queue item is recorded as the wait's nudge_id before it is
		// queued, as a notice is before it is proposed: every withdrawal
		// reads nudge_id, so it finds the item whenever the item can be live,
		// never a notice that was never proposed in its place, and a refused
		// record queues nothing.
		if err := sessFront.SetWaitNudgeID(wait.ID, nudgeID); err != nil {
			errs = append(errs, fmt.Errorf("setting wait nudge_id: %w", err))
			continue
		}
		item := newQueuedNudgeWithOptions(waitNudgeAgent(sessionInfo), message, "wait", now, queuedNudgeOptions{
			ID:                nudgeID,
			SessionID:         sessionID,
			ContinuationEpoch: wait.DeliveryEpoch(sessionInfo),
			Reference:         &nudgeReference{Kind: "bead", ID: wait.ID},
		})
		if err := enqueueQueuedNudgeWithStore(cityPath, nudges, item); err != nil {
			errs = append(errs, err)
			continue
		}
		// provider_kind is stamped from ResolvedProvider.Kind /
		// BuiltinAncestor at session-bead creation, so wrapped aliases
		// already surface as their built-in family here. The provider
		// fallback covers sessions created before provider_kind was stamped.
		if waitNudgeProviderNeedsPoller(sessionInfo) && !nudgeDispatcherIsSupervisor(cfg) {
			if err := startNudgePoller(cityPath, waitNudgePollerKey(sessionInfo), sessionInfo.SessionNameMetadata); err != nil {
				errs = append(errs, fmt.Errorf("starting wait nudge poller: %w", err))
			}
		}
	}
	return errors.Join(errs...)
}

// waitNudgeAttemptQueuedOrResolved reports whether the wait nudge attempt
// nudgeID needs no new enqueue: an open shadow is already queued, or a terminal
// shadow already delivered or failed this attempt. The id embeds the delivery
// attempt, so a resolved shadow means a delivery acked after this tick's wait
// prepare; the next prepare finalizes the wait from it. A superseded shadow did
// not resolve the attempt and is re-queued. A capped terminal lookup is also
// unresolved: FindIncludingTerminal returns the newest terminal shadow before
// it checks the cap, so the cap means none of the newest closed shadows
// delivered or failed the attempt (for example, enqueues rolled back by
// RollbackEnqueue), and the reminder is re-queued.
func waitNudgeAttemptQueuedOrResolved(front storebinding.NudgeShadows, nudgeID string) (bool, error) {
	_, open, err := front.Find(nudgeID)
	if err != nil || open {
		return open, err
	}
	shadow, ok, err := front.FindIncludingTerminal(nudgeID)
	if beads.IsLookupLimitError(err) {
		return false, nil
	}
	if err != nil || !ok {
		return false, err
	}
	switch nudgequeue.ClassifyTerminalState(shadow.State) {
	case nudgequeue.OutcomeDelivered, nudgequeue.OutcomeFailed:
		return true, nil
	default:
		return false, nil
	}
}

func waitNudgeProviderNeedsPoller(info sessionpkg.Info) bool {
	switch sessionProviderFamily(info) {
	case "codex", "pi":
		return true
	default:
		return false
	}
}

func cachedSessionCanReceiveWaitNudge(info sessionpkg.Info) bool {
	switch sessionpkg.State(strings.TrimSpace(info.MetadataState)) {
	case "", sessionpkg.StateActive, sessionpkg.StateAwake:
		return true
	default:
		return false
	}
}

// finalizeReadyWaitFromNudge closes a ready wait once its shadow nudge reaches a
// terminal state. sessFront is the session coordination-class front door for the
// wait bead and cap-diagnostic stamp; nudges is the nudges-class store for the
// shadow nudge lookup. Identity today (both wrap the same work store).
func finalizeReadyWaitFromNudge(sessFront *sessionpkg.Store, nudges beads.NudgesStore, wait sessionpkg.WaitInfo, now time.Time) (bool, error) {
	nudgeID := wait.NudgeID
	if opjournal.IsOpID(nudgeID) {
		// A lane notice's op (wait_lane_notice.go). One that names no op was
		// never proposed and holds no delivery: the queue's item for the
		// attempt, under its own id, ends the wait as below if there is one.
		done, found, err := finalizeWaitFromNotice(sessFront, wait, nudgeID, now)
		if err != nil || found {
			return done, err
		}
		nudgeID = ""
	}
	if nudgeID == "" {
		nudgeID = waitNudgeID(wait)
	}
	if nudgeID == "" {
		return false, nil
	}
	nudge, ok, err := nudgeShadows(nudges).FindIncludingTerminal(nudgeID)
	if err != nil {
		if beads.IsLookupLimitError(err) {
			stampWaitLookupCapDiagnostic(sessFront, wait.SessionID, err, now, "ready-wait-finalize-nudge")
			return false, nil
		}
		return false, err
	}
	if !ok {
		return false, err
	}
	switch nudgequeue.ClassifyTerminalState(nudge.State) {
	case nudgequeue.OutcomeDelivered:
		return true, sessFront.CloseWaitFromNudge(wait.ID, now, nudgeID, nudge.CommitBoundary)
	case nudgequeue.OutcomeFailed:
		return true, sessFront.FailWaitFromNudge(wait.ID, now, nudgeID, nudge.TerminalReason, nudge.CommitBoundary)
	default:
		return false, nil
	}
}

// waitFinalizeFailures holds the finalize failures the wake-state pass has
// logged, so a wait that fails the same way pass after pass logs it once.
var waitFinalizeFailures = logutil.NewDedup(logutil.DefaultDedupCapacity)

// logWaitFinalizeFailure logs, once per wait and error, that ready wait could
// not be finalized from its nudge and is retained for the next pass.
func logWaitFinalizeFailure(wait sessionpkg.WaitInfo, err error) {
	if waitFinalizeFailures.First(wait.ID + "\x00" + err.Error()) {
		log.Printf("gc wait: wait %s: finalizing from nudge %s: %v; retaining the wait for the next pass", wait.ID, wait.NudgeID, err)
	}
}

func cancelWaitsForSession(sessFront *sessionpkg.Store, sessionID string) error {
	if !sessFront.Backed() || sessionID == "" {
		return nil
	}
	nudgeIDs, _, err := sessFront.CancelWaits(context.Background(), sessionID, time.Now().UTC())
	if err != nil {
		if !isWaitLookupLimitError(err) {
			return err
		}
	}
	if cityPath, err := resolveCity(); err == nil {
		if err := withdrawQueuedWaitNudges(cityPath, nudgeIDs); err != nil {
			return err
		}
	}
	return err
}

// setSessionWaitHold parks the session for a wait: the disposition's
// WaitBegin cell (wait_hold, and sleep_intent=wait-hold unless an operator's
// user hold already explains the row, so a wait never turns a user hold into
// a heartbeat hold), decided on a fresh read and fenced.
func setSessionWaitHold(sessFront *sessionpkg.Store, sessionID string) error {
	return sessFront.SetWaitHold(sessionID, true, "")
}

// clearSessionWaitHoldIfIdle drops the wait hold once no wait is pending,
// deciding as the v2 wait step does: only the wait's own intent and reason
// go, never an operator's user-hold (CONTRACT v5.9 D8).
func clearSessionWaitHoldIfIdle(sessFront *sessionpkg.Store, sessionID string) error {
	return clearSessionWaitHoldWith(sessFront, sessionID, sessFront.UpdateMetadataFenced)
}

func hasNonTerminalWaits(sessFront *sessionpkg.Store, sessionID string) (bool, error) {
	waits, err := sessFront.WaitsForSession(sessionID)
	if err != nil && !isWaitLookupLimitError(err) {
		return false, err
	}
	capped := err != nil
	for _, wait := range waits {
		if !isWaitTerminal(wait.State) {
			return true, nil
		}
	}
	if capped {
		log.Printf("gc wait: session %s wait-hold lookup capped; preserving wait hold: %v", sessionID, err)
		return true, nil
	}
	return false, nil
}

func isWaitTerminal(state string) bool {
	return sessionpkg.IsWaitTerminalState(state)
}

func waitNudgeID(wait sessionpkg.WaitInfo) string {
	attempt := wait.DeliveryAttempt
	if attempt == "" {
		attempt = "1"
	}
	epoch := wait.RegisteredEpoch
	if epoch == "" {
		epoch = "0"
	}
	return "wait-" + strings.ReplaceAll(wait.ID, "/", "-") + "-" + epoch + "-" + attempt
}

func waitNudgeAgent(info sessionpkg.Info) string {
	if info.AgentName != "" {
		return info.AgentName
	}
	return info.Template
}

func waitNudgePollerKey(info sessionpkg.Info) string {
	return sessionpkg.PollerKeyFromInfo(info)
}

// sessionProviderFamily returns the built-in provider family for a session,
// resolving the precedence ladder (builtin_ancestor → provider_kind → provider)
// off the typed Info.
func sessionProviderFamily(info sessionpkg.Info) string {
	return sessionpkg.ProviderFamilyFromInfo(info, "")
}

// nextWaitDeliveryAttempt is the delivery attempt a re-armed wait takes: none
// (keep the current one) while the attempt's delivery is still in flight, an
// open queue shadow or an open lane notice, so a re-arm never sends it twice,
// and the next attempt otherwise. sessFront is the sessions-class front door
// the lane notice's op journal lives over; front reads the queue shadows.
func nextWaitDeliveryAttempt(sessFront *sessionpkg.Store, front storebinding.NudgeShadows, wait sessionpkg.WaitInfo) (string, error) {
	state := wait.State
	if state == waitStatePending || state == waitStateReady {
		return "", nil
	}
	next := waitAttemptAfter(wait)
	nudgeID := wait.NudgeID
	if opjournal.IsOpID(nudgeID) {
		// A lane notice (wait_lane_notice.go). One that names no op was never
		// proposed, and the queue may hold the attempt under its own id.
		inFlight, found, err := waitNoticeInFlight(sessFront, wait, nudgeID)
		switch {
		case err != nil:
			return "", err
		case inFlight:
			return "", nil
		case found:
			return next, nil
		}
		nudgeID = ""
	}
	if nudgeID == "" {
		nudgeID = waitNudgeID(wait)
	}
	if nudgeID == "" || front == nil {
		return next, nil
	}
	nudge, ok, err := front.FindIncludingTerminal(nudgeID)
	if err != nil {
		return "", err
	}
	if !ok || nudgequeue.IsTerminalState(nudge.State) {
		return next, nil
	}
	return "", nil
}

// waitAttemptAfter is the delivery attempt after wait's current one, which
// is 1 when the wait records none.
func waitAttemptAfter(wait sessionpkg.WaitInfo) string {
	attempt, err := strconv.Atoi(wait.DeliveryAttempt)
	if err != nil || attempt <= 0 {
		attempt = 1
	}
	return strconv.Itoa(attempt + 1)
}

// withdrawQueuedWaitNudges withdraws the queued nudges a wait registered. It
// closes only the work store handle it opened, never the nudges-class store
// (see openOwnedNudgeBeadStore).
func withdrawQueuedWaitNudges(cityPath string, nudgeIDs []string) error {
	ops, queued := splitWaitNudgeIDs(nudgeIDs)
	store, opened := openOwnedNudgeBeadStore(cityPath)
	defer func() { _ = closeBeadStoreHandle(opened) }()
	err := openNudgeQueue(cityPath, store).Queue.WithdrawQueuedWaitNudges(queued)
	if len(ops) == 0 {
		return err
	}
	// A wait's lane notice lives in the sessions class's op journal, which
	// the city store this call opened reaches, never the nudges class.
	if opened == nil {
		return errors.Join(err, fmt.Errorf("withdrawing wait notices %s: the city store did not open", strings.Join(ops, ", ")))
	}
	cfg, _ := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	return errors.Join(err, withdrawWaitNotices(beads.SessionStore{Store: cliSessionStore(opened, cfg, cityPath)}, ops))
}

func waitLifecycleEnabled() error {
	cityPath, err := resolveCity()
	if err != nil {
		return err
	}
	// Validate config loads successfully. The bead reconciler is always
	// enabled now (legacy reconciler removed), so this just confirms
	// the city is usable.
	_, _, err = config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	return err
}
