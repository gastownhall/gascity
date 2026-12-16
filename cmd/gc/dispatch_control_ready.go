package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// This file cuts the gc->bd read-storm documented on ga-ak6rt1: the
// control-dispatcher's per-tick readiness scan (workflowServeControlReadyQueryForBeads,
// dispatch_runtime.go) builds a shell script that fork-execs up to ~9
// bd/jq processes per agent per tick. Wire that same readiness evaluation to
// answer from exactly one Ready read per ledger leg (one `bd ready` call on a
// bd leg, in-process elsewhere), falling back to one batched shell
// `bd ready --json` call only when the legs cannot be opened, instead of the
// shell script's N separate `bd` invocations.
//
// Why this hooks into nextWorkflowServeBeads (the default workflowServeList
// implementation) rather than drainWorkflowServeWork: workflowServeList is a
// package var every existing serve-loop test overrides wholesale to fake the
// ready queue, so changing drainWorkflowServeWork's call site to bypass it
// for control-dispatcher agents would silently stop exercising ~25 existing
// tests' fakes. nextWorkflowServeBeads is never called directly by any
// existing test (they all replace workflowServeList outright), so extending
// its body here is additive: the exact query-string shape from
// workflowServeControlReadyQueryForBeads is unchanged (still asserted upon by
// TestWorkflowServeControlReadyQuery* tests), and any non-control-ready query
// falls straight through to the original shell exec, unchanged.

// controlReadyQueryMarkerPrefix identifies a workQuery produced by
// workflowServeControlReadyQueryForBeads. That function always writes this
// exact literal prefix (BD_EXPORT_AUTO=false plus a non-empty
// GC_CONTROL_TARGET, dispatch_runtime.go:788); no other work_query shape
// produces it.
const controlReadyQueryMarkerPrefix = "BD_EXPORT_AUTO=false GC_CONTROL_TARGET="

// controlReadyExcludeType mirrors the shell script's --exclude-type=epic.
const controlReadyExcludeType = "epic"

// controlReadyFallbackLimit bounds the single batched bd ready call issued
// when the cache can't answer. It must be generous enough that per-candidate/
// per-route filtering in Go (each capped at workflowServeScanLimit) is never
// starved by an earlier truncation at the bd layer -- unlike the shell script
// this replaces (which ran each candidate/route's own independently-capped bd
// call), this single batched call's cap is shared across every candidate and
// route, so it must hold a whole city's ready set even during the write
// bursts that make the cache dirty in the first place. It costs one bd call
// regardless of value, so err on the generous side; controlReadyFallbackReady
// also logs if a response ever comes back exactly at this limit, so silent
// truncation is at least observable.
const controlReadyFallbackLimit = 5000

// parsedControlReadyQuery holds the values workflowServeControlReadyQueryForBeads
// bakes into its generated shell command as env-var prefix assignments.
type parsedControlReadyQuery struct {
	target             string
	controlSessionName string
	legacyTarget       string
	bareTarget         string
	includeEphemeral   bool
}

// parseControlReadyQuery recognizes a workQuery built by
// workflowServeControlReadyQueryForBeads and recovers the values it encoded
// as shell-quoted env-var prefix assignments, using shellquote.Split (the
// same package the query was built with) rather than hand-rolled parsing.
func parseControlReadyQuery(workQuery string) (parsedControlReadyQuery, bool) {
	if !strings.HasPrefix(workQuery, controlReadyQueryMarkerPrefix) {
		return parsedControlReadyQuery{}, false
	}
	parsed := parsedControlReadyQuery{
		includeEphemeral: strings.Contains(workQuery, "--include-ephemeral"),
	}
	for _, tok := range shellquote.Split(workQuery) {
		if tok == "sh" {
			break
		}
		switch {
		case strings.HasPrefix(tok, "GC_CONTROL_TARGET="):
			parsed.target = strings.TrimPrefix(tok, "GC_CONTROL_TARGET=")
		case strings.HasPrefix(tok, "GC_CONTROL_SESSION_NAME="):
			parsed.controlSessionName = strings.TrimPrefix(tok, "GC_CONTROL_SESSION_NAME=")
		case strings.HasPrefix(tok, "GC_CONTROL_LEGACY_TARGET="):
			parsed.legacyTarget = strings.TrimPrefix(tok, "GC_CONTROL_LEGACY_TARGET=")
		case strings.HasPrefix(tok, "GC_CONTROL_BARE_TARGET="):
			parsed.bareTarget = strings.TrimPrefix(tok, "GC_CONTROL_BARE_TARGET=")
		}
	}
	return parsed, parsed.target != ""
}

// envListValue looks up key in a KEY=VALUE environment list such as the one
// mergeRuntimeEnv produces, preferring the last match (matching os/exec's own
// last-wins semantics for duplicate keys).
func envListValue(environ []string, key string) string {
	prefix := key + "="
	for i := len(environ) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(environ[i], prefix); ok {
			return v
		}
	}
	return ""
}

// candidateLegacyVariant mirrors the shell loop's per-candidate legacy
// expansion: `case "$id" in *control-dispatcher) legacy="${id%control-dispatcher}workflow-control";; esac`.
// This is a plain suffix rewrite of whatever raw session/alias/id string is
// being checked, distinct from workflowServeLegacyControlRoute (which only
// matches a qualified-name-shaped target).
func candidateLegacyVariant(id string) string {
	const suffix = "control-dispatcher"
	if !strings.HasSuffix(id, suffix) {
		return ""
	}
	return strings.TrimSuffix(id, suffix) + "workflow-control"
}

// controlReadyCandidates returns the deduped, precedence-ordered assignee
// candidates the shell script would have checked: GC_CONTROL_SESSION_NAME,
// GC_SESSION_NAME, GC_ALIAS, GC_CONTROL_TARGET, GC_SESSION_ID, each paired
// with its control-dispatcher -> workflow-control legacy variant.
func controlReadyCandidates(parsed parsedControlReadyQuery, envList []string) []string {
	sources := []string{
		parsed.controlSessionName,
		envListValue(envList, "GC_SESSION_NAME"),
		envListValue(envList, "GC_ALIAS"),
		parsed.target,
		envListValue(envList, "GC_SESSION_ID"),
	}

	seen := make(map[string]struct{}, len(sources)*2)
	var candidates []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		candidates = append(candidates, id)
	}
	for _, id := range sources {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		add(id)
		add(candidateLegacyVariant(id))
	}
	return candidates
}

// controlReadyRoutes returns the routes routed_ready would have checked, in
// order: the target itself, its legacy alias, its bare alias.
func controlReadyRoutes(parsed parsedControlReadyQuery) []string {
	var routes []string
	for _, route := range []string{parsed.target, parsed.legacyTarget, parsed.bareTarget} {
		route = strings.TrimSpace(route)
		if route != "" {
			routes = append(routes, route)
		}
	}
	return routes
}

// filterReadyByAssignee mirrors `bd ready --assignee=$cand --exclude-type=epic --limit=N`.
// ready is expected to already be in canonical ready order
// (SortBeadsReadyOrder), matching bd's own default (no --sort) ready order.
func filterReadyByAssignee(ready []beads.Bead, assignee string, limit int) []beads.Bead {
	var out []beads.Bead
	for _, b := range ready {
		if b.Assignee != assignee || b.Type == controlReadyExcludeType {
			continue
		}
		out = append(out, b)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// filterReadyByRoute mirrors `bd ready --metadata-field $metadataKey=$route --unassigned --exclude-type=epic --exclude-label <label>... --sort oldest --limit=N`,
// where the excluded labels are config.PoolDemandServeRulesForQuery().ExcludeLabels:
// the dispatch holds and bd's native human label.
// This is a route-scoped, unassigned tier (Tier 3 pool-demand/control-dispatcher
// routing), so beads parked for a hold or a person must be excluded (ga-5736js):
// filterReadyByAssignee (Tier 1/2, assignee-scoped) stays transparent to both
// by design and must not gain this filter.
func filterReadyByRoute(ready []beads.Bead, metadataKey, route string) []beads.Bead {
	var matched []beads.Bead
	for _, b := range ready {
		if b.Assignee != "" || b.Type == controlReadyExcludeType {
			continue
		}
		if b.Metadata[metadataKey] != route {
			continue
		}
		if controlReadyLabelExcluded(b.Labels) {
			continue
		}
		matched = append(matched, b)
	}
	beads.SortBeads(matched, beads.SortCreatedAsc)
	if len(matched) > workflowServeScanLimit {
		matched = matched[:workflowServeScanLimit]
	}
	return matched
}

// controlReadyLabelExcluded reports whether the route-scoped ready filter
// withholds a row for its labels. It compares exactly, like bd's
// --exclude-label; the control dispatcher has no hook post-filter, so this
// is the last word on what it is served.
func controlReadyLabelExcluded(labels []string) bool {
	for _, label := range config.PoolDemandServeRulesForQuery().ExcludeLabels {
		if beadLabelsContain(labels, label) {
			return true
		}
	}
	return false
}

// mergeControlReadyGroups flattens the per-candidate/per-route result groups
// in the order they were checked, dropping beads still mid-instantiation and
// deduping by ID on first occurrence -- mirroring the shell script's closing
// `jq -s 'reduce add[] as $item (...)'` filter exactly, including its
// specific quirk: an instantiating-tagged occurrence of an ID is skipped
// WITHOUT being marked seen, so a later non-instantiating occurrence of the
// same ID still gets admitted.
func mergeControlReadyGroups(groups ...[]beads.Bead) []beads.Bead {
	seen := make(map[string]struct{})
	var merged []beads.Bead
	for _, group := range groups {
		for _, b := range group {
			if _, ok := seen[b.ID]; ok {
				continue
			}
			if strings.TrimSpace(b.Metadata[beadmeta.InstantiatingMetadataKey]) != "" {
				continue
			}
			seen[b.ID] = struct{}{}
			merged = append(merged, b)
		}
	}
	return merged
}

// evaluateControlReady answers a control-dispatcher readiness scan against an
// already-fetched ready set (from the per-leg Ready reads or the single
// batched fallback), applying the exact candidate precedence, legacy/bare route
// aliasing, and instantiating-metadata dedup that
// workflowServeControlReadyQueryForBeads encodes as shell.
func evaluateControlReady(ready []beads.Bead, parsed parsedControlReadyQuery, envList []string) []beads.Bead {
	var groups [][]beads.Bead
	for _, cand := range controlReadyCandidates(parsed, envList) {
		groups = append(groups, filterReadyByAssignee(ready, cand, workflowServeScanLimit))
	}
	for _, route := range controlReadyRoutes(parsed) {
		groups = append(groups, filterReadyByRoute(ready, beadmeta.RunTargetMetadataKey, route))
		groups = append(groups, filterReadyByRoute(ready, beadmeta.RoutedToMetadataKey, route))
	}
	return mergeControlReadyGroups(groups...)
}

func beadsToHookBeads(items []beads.Bead) []hookBead {
	out := make([]hookBead, 0, len(items))
	for _, b := range items {
		out = append(out, hookBead{ID: b.ID, Metadata: hookBeadMetadata(b.Metadata)})
	}
	return out
}

// controlReadyFallbackReady answers the batched ready scan when the in-process
// legs cannot be opened.
//
// It reads whichever ledger(s) the control dispatcher will actually dispatch
// against, which controlGraphBinding and controlGraphRelicLeg answer between
// them:
//
//   - A CITY scope whose graph class relocated reads the binding INSTEAD of its
//     own store. `bd` in dir speaks to the work store, and the control beads
//     there are the copies the migration retained, which no longer receive the
//     workflow's mutations. Enumerating those would hand the drain loop a queue
//     of ids the dispatch then no-ops on forever.
//   - A RIG scope on that same city reads the binding FIRST, where every tree
//     minted since S4 lives (city-scoped molecules routed here by name, and the
//     rig's own new trees), and its own store second while the rig may still
//     hold pre-S4 trees. Once the rig is proven relic-free it reads the binding
//     only.
//
// Every leg fails LOUD, matching `gc ready`: a work query has nowhere to say
// "this answer is short", so a leg that errors must not degrade to a partial
// array that reads as "no work".
func controlReadyFallbackReady(dir, cityPath string, env map[string]string, includeEphemeral bool) ([]beads.Bead, error) {
	binding, relocated := controlGraphBinding(cityPath, dir)
	if !relocated {
		return controlReadyScopeShellReady(dir, cityPath, env, includeEphemeral)
	}
	graphRows, err := controlReadyLegReady(dir, binding, includeEphemeral)
	if err != nil {
		return nil, err
	}
	if !controlGraphRelicLeg(cityPath, dir) {
		return graphRows, nil
	}
	scoped, err := controlReadyScopeShellReady(dir, cityPath, env, includeEphemeral)
	if err != nil {
		return nil, err
	}
	return mergeControlReadyLegs(graphRows, scoped), nil
}

// mergeControlReadyLegs unions the legs in order, first leg winning on a
// duplicate id, then restores canonical ready order over the whole set.
//
// The global re-sort is a deliberate divergence from `gc ready`'s federation,
// which preserves per-leg order. evaluateControlReady's inputs are documented as
// canonical (see filterReadyByAssignee), and its assignee tiers cap at
// workflowServeScanLimit by truncating the head of that order — so leaving the
// graph leg's rows appended after the scope leg's would let leg membership, not
// readiness, decide which beads survive the cap.
func mergeControlReadyLegs(legs ...[]beads.Bead) []beads.Bead {
	var merged []beads.Bead
	seen := make(map[string]struct{})
	for _, leg := range legs {
		for _, b := range leg {
			if _, ok := seen[b.ID]; ok {
				continue
			}
			seen[b.ID] = struct{}{}
			merged = append(merged, b)
		}
	}
	beads.SortBeadsReadyOrder(merged)
	return merged
}

// controlReadyScopeShellReady is the scope leg: the batched ready scan taken by
// shelling `bd` in the scope directory.
//
// The read runs `bd --readonly --sandbox` except on a scope the shared
// classifier (scopeUsesProxiedDoltMode) puts on a Dolt proxied-server, where bd
// refuses strict --readonly (proxy.readonly.unsupported) and the read runs with
// --sandbox alone. Such a read may start the workspace proxy or run bd's
// maintenance, as any ordinary proxied bd read can.
func controlReadyScopeShellReady(dir, cityPath string, env map[string]string, includeEphemeral bool) ([]beads.Bead, error) {
	globalFlags := "--readonly --sandbox"
	if scopeUsesProxiedDoltMode(cityPath, resolveStoreScopeRoot(cityPath, dir)) {
		globalFlags = "--sandbox"
	}
	query := fmt.Sprintf("bd %s ready --json --exclude-type=%s --limit=%d", globalFlags, controlReadyExcludeType, controlReadyFallbackLimit)
	if includeEphemeral {
		query += " --include-ephemeral"
	}
	output, err := shellWorkQueryWithEnv(query, dir, mergeRuntimeEnv(os.Environ(), env))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(output)
	if !workQueryHasReadyWork(trimmed) {
		return nil, nil
	}
	var result []beads.Bead
	if err := json.Unmarshal([]byte(trimmed), &result); err != nil {
		return nil, fmt.Errorf("control-ready fallback: unexpected bd ready output: %s", trimmed)
	}
	if len(result) == controlReadyFallbackLimit {
		log.Printf("control-ready fallback: bd ready for %s returned exactly the %d-item limit -- city-wide ready set may be truncated, some candidates/routes could see fewer beads than are actually ready", dir, controlReadyFallbackLimit)
	}
	beads.SortBeadsReadyOrder(result)
	return result, nil
}

// controlReadyLegReady is one leg's batched ready read, taken through the
// leg's store: every leg of the in-process scan, and the relocated-graph arm of
// the fallback, where the binding is read in-process instead of by shelling
// `bd` in a directory that no longer holds the class.
//
// It reproduces the shell arm's three filters rather than approximating them:
// --include-ephemeral is the TierBoth/TierIssues split BdStore.Ready itself
// applies, --exclude-type is applied in Go because ReadyQuery carries no type
// selector, and the limit is taken after that exclusion so the batched cap means
// the same thing on both arms.
func controlReadyLegReady(dir string, binding beads.Store, includeEphemeral bool) ([]beads.Bead, error) {
	tier := beads.TierIssues
	if includeEphemeral {
		tier = beads.TierBoth
	}
	ready, err := binding.Ready(beads.ReadyQuery{TierMode: tier})
	if err != nil {
		return nil, fmt.Errorf("control-ready fallback: reading the graph binding for %s: %w", dir, err)
	}
	result := make([]beads.Bead, 0, len(ready))
	for _, bead := range ready {
		if bead.Type == controlReadyExcludeType {
			continue
		}
		result = append(result, bead)
		if len(result) == controlReadyFallbackLimit {
			log.Printf("control-ready fallback: the graph binding for %s returned at least the %d-item limit -- city-wide ready set may be truncated, some candidates/routes could see fewer beads than are actually ready", dir, controlReadyFallbackLimit)
			break
		}
	}
	beads.SortBeadsReadyOrder(result)
	return result, nil
}

// controlReadyLegsReady answers one readiness scan with exactly one Ready read
// per leg for dir, and closes every leg it opened before returning. ok is false
// only when the legs cannot be opened; callers must treat that as "fall back to
// the shell bd query", not as an error -- an unopenable store here is possible
// in scopes this readiness scan does not normally run against (e.g. test
// fixtures with no rig configured) and the sibling control-bead-processing path
// (runControlDispatcherInStore) would already be failing loudly if it were a
// real production gap. A leg whose Ready read fails fails the whole scan
// loudly: a work query has nowhere to say "this answer is short", so a partial
// union must not read as a complete queue.
//
// Every call reads afresh; no row is kept for a later scan. The serve loop
// re-scans only after it has written (processed a control bead) or after it has
// waited for another writer (idle re-poll, event wake, follow sweep), so a
// reused answer is stale on both arms: it re-offers the control bead the loop
// just closed, and it hides the control bead a worker's close just made ready
// (ga-vnycm2.9). The one scan that does not get here is the one whose ledger
// reports no write since a scan that found the queue empty
// (tryControlReadyScan, dispatch_control_ready_unchanged.go).
//
// One Ready read per leg is the whole cost of a scan (ga-vnycm2.19): one
// `bd ready` call on a bd leg, in-process on file, SQLite and native legs. Each
// read is TierBoth, the tier the dispatcher's queue has always been drawn from
// (the primed snapshot this replaces held ephemeral rows too), and it applies
// the same work-outcome veto the snapshot applied.
//
// The legs are the SAME ledgers runControlDispatcherWithStoreAndConfig
// dispatches against -- controlReadyLegSources applies the routing rule
// controlBeadLedger resolves against -- so the queue and the mutation are the
// same set. They must not diverge. A queue drawn from the work store while the
// dispatch closes the binding's copy re-offers the same id every sweep --
// ProcessControl no-ops on the already-closed copy, so drainWorkflowServeWork
// pays a full dispatch on every sweep to skip it; and the beads the dispatch
// CREATES (fanout fragments, retry attempts, drain units) would land in a
// ledger the scan never reads, stalling the workflow at its first hop.
func controlReadyLegsReady(dir, cityPath string, cfg *config.City) (ready []beads.Bead, ok bool, err error) {
	sources, owned, err := controlReadyLegSourcesFn(dir, cityPath, cfg)
	if err != nil {
		return nil, false, nil
	}
	// Release the scoped backing handles as soon as the read returns, on the
	// success and the error path alike, so no read mark on a shared WAL outlives
	// the scan (#6255). Only owned legs are closed; the graph binding is
	// process-shared (see controlReadyLegSources).
	defer func() {
		for _, s := range owned {
			if err := closeBeadStoreHandle(s); err != nil {
				log.Printf("control-ready scan: closing scope store for %s: %v", dir, err)
			}
		}
	}()
	legs := make([][]beads.Bead, 0, len(sources))
	for _, source := range sources {
		// Read the engine, not the one-shot emitter around a binding leg: the
		// scan never writes, so the emitter adds nothing.
		leg, err := controlReadyLegReady(dir, bindingEngine(source), true)
		if err != nil {
			return nil, true, err
		}
		legs = append(legs, leg)
	}
	if len(legs) == 1 {
		return legs[0], true, nil
	}
	return mergeControlReadyLegs(legs...), true, nil
}

// controlReadyLegSources returns the ordered ledgers to read, applying the same
// routing rule as controlReadyFallbackReady so the in-process answer and the
// fallback answer cannot disagree about which stores hold this scope's queue.
//
// owned is the subset of sources this call constructed and is therefore
// responsible for closing once the scan's read has returned. It is
// deliberately NOT every source. The graph-class binding legs
// (controlGraphBinding) resolve through the per-city
// cliStorageRoutes memo, so the binding store is process-shared and closed only
// by closeCLIStorageRoutes at process exit; CloseStore is a one-way latch, so
// closing a binding leg here would poison every later graph-class read and write
// in the process with ErrStoreClosed. Only the scoped leg
// (openControlStoreAtForCity) is freshly constructed per call, so only it is
// returned as owned.
//
// An error return must not hand back opened stores. controlReadyLegsReady
// registers its closing defer only after this call succeeds, so a store opened
// before an error return would have nothing to close it. Today the sole error
// return IS the failed open, so nothing is open on that path; an arm added
// later that can fail after a successful open must close what it opened before
// returning. The same obligation binds any controlReadyLegSourcesFn seam.
func controlReadyLegSources(dir, cityPath string, cfg *config.City) (sources, owned []beads.Store, err error) {
	// A relocated scope with no relic leg does not open its scope store at all
	// — that would be a bd process this scan never reads. The binding is
	// process-shared, so nothing here owns it. A rig scope that may still hold
	// pre-S4 trees reads its own store second.
	if binding, relocated := controlGraphBinding(cityPath, dir); relocated {
		if !controlGraphRelicLeg(cityPath, dir) {
			return []beads.Store{binding}, nil, nil
		}
		scoped, err := openControlStoreAtForCity(dir, cityPath, cfg)
		if err != nil {
			return nil, nil, err
		}
		return []beads.Store{binding, scoped}, []beads.Store{scoped}, nil
	}
	scoped, err := openControlStoreAtForCity(dir, cityPath, cfg)
	if err != nil {
		return nil, nil, err
	}
	return []beads.Store{scoped}, []beads.Store{scoped}, nil
}

// controlReadyLegSourcesFn is the test seam for controlReadyLegSources,
// following the package's own var-seam idiom (cf. controlDispatcherServe,
// dispatch_runtime.go). Production always uses controlReadyLegSources.
var controlReadyLegSourcesFn = controlReadyLegSources

// tryControlReadyScan answers a control-dispatcher readiness scan in-process
// instead of running workflowServeControlReadyQueryForBeads's shell script.
// handled reports whether workQuery was even recognized as a control-ready
// query; when handled is false the caller must run workQuery as a shell command
// exactly as before. This changes the DATA SOURCE for control-dispatcher
// readiness, not the decision logic (ga-ak6rt1): candidate precedence,
// legacy/bare route aliasing, and the instantiating-metadata dedup filter are
// reproduced exactly by evaluateControlReady.
//
// A scan reads the ledger afresh in every case but one: the scope's database
// reports the working set under which an earlier scan found this dispatcher's
// queue empty, and that scan is younger than controlReadyUnchangedCeiling
// (dispatch_control_ready_unchanged.go). The queue is then still empty, and
// the scan says so without loading the config or opening a store.
func tryControlReadyScan(workQuery, dir string, env map[string]string) (queue []hookBead, handled bool, err error) {
	parsed, ok := parseControlReadyQuery(workQuery)
	if !ok {
		return nil, false, nil
	}

	cityPath := cityForStoreDir(dir)
	envList := mergeRuntimeEnv(os.Environ(), env)

	// The ledger is asked whether it changed before it is asked what is ready,
	// in that order: a write that lands during the read below then moves the
	// token the next scan compares.
	asked := time.Now()
	key := controlReadyScanKey(dir, workQuery, envList)
	reading, unchanged := controlReadyIdle.reading(key, dir, cityPath, controlReadyNow())
	if unchanged {
		workflowTracef("control-ready scan source=unchanged ready=0 queue=0 dur=%s", time.Since(asked))
		return []hookBead{}, true, nil
	}
	// From here the scan reads the ledger, and how it comes out replaces what
	// the last one left behind, on every return.
	emptyQueue := false
	defer func() { controlReadyIdle.settle(key, reading, emptyQueue) }()

	cfg, _ := loadCityConfig(cityPath, io.Discard)
	start := time.Now()
	ready, opened, err := controlReadyLegsReady(dir, cityPath, cfg)
	if err != nil {
		return nil, true, err
	}
	source := "ready"
	if !opened {
		source = "shell"
		ready, err = controlReadyFallbackReady(dir, cityPath, env, parsed.includeEphemeral)
		if err != nil {
			return nil, true, err
		}
	}
	queue = beadsToHookBeads(evaluateControlReady(ready, parsed, envList))
	// Only an empty queue drawn from the legs' whole ready set is remembered:
	// the fallback reads what it can reach of a scope whose legs would not
	// open, and a ready set at the item limit may be a truncated one.
	emptyQueue = opened && len(queue) == 0 && len(ready) < controlReadyFallbackLimit
	workflowTracef("control-ready scan source=%s ready=%d queue=%d dur=%s", source, len(ready), len(queue), time.Since(start))
	return queue, true, nil
}
