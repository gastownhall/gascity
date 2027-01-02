package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// Doctor checks for the split-city cross-store blocker rule (internal/readywork
// crossstore.go, internal/dispatch cross_store_gate.go). Both report nothing on
// a city with no class binding: there every store keeps its own ready answer.

// doctorScope is one store a cross-store check reads, by its operator label.
type doctorScope struct {
	label string
	store beads.Store
	// binding: the scope is the city's class binding, which holds the
	// relocated infrastructure classes.
	binding bool
}

// splitCityDoctorScopes returns the stores a split city's cross-store checks
// read — the city work store, every rig store that is not suspended and the
// class binding — or nil when the city relocates nothing.
//
// A rig is suspended by the same rule the rest of doctor uses (the runtime
// suspension state, then the rig's suspended / suspended_on_start fields). A
// suspended rig, and a rig whose store would not open, is not read; its id
// namespace is returned in unread so a caller treats every id in it as
// UNDECIDED rather than absent. skipped names the stores that would not open.
func splitCityDoctorScopes(cfg *config.City, cityPath string, newStore func(string) (beads.Store, error)) (scopes []doctorScope, unread []string, skipped []string) {
	graph, relocated := cliStorageRoutes(cityPath).storeFor(coordclass.ClassGraph) // residency:allow — a doctor scan of every store a split city's blockers may live in
	if !relocated || graph == nil || newStore == nil {
		return nil, nil, nil
	}
	if store, err := newStore(cityPath); err != nil {
		skipped = append(skipped, fmt.Sprintf("city skipped: opening bead store: %v", err))
	} else {
		scopes = append(scopes, doctorScope{label: "city", store: store})
	}
	if cfg != nil {
		suspState, _ := loadSuspensionState(fsys.OSFS{}, cityPath)
		for i := range cfg.Rigs {
			rig := cfg.Rigs[i]
			prefix := strings.ToLower(strings.Trim(strings.TrimSpace(rig.EffectivePrefix()), "-"))
			if suspensionstate.EffectiveRigSuspended(suspState, rig.Name, rig.EffectiveSuspendedOnStart()) || strings.TrimSpace(rig.Path) == "" {
				if prefix != "" {
					unread = append(unread, prefix)
				}
				continue
			}
			store, err := newStore(rig.Path)
			if err != nil {
				skipped = append(skipped, fmt.Sprintf("rig %s skipped: opening bead store: %v", rig.Name, err))
				if prefix != "" {
					unread = append(unread, prefix)
				}
				continue
			}
			scopes = append(scopes, doctorScope{label: "rig " + rig.Name, store: store})
		}
	}
	scopes = append(scopes, doctorScope{label: "graph binding", store: graph, binding: true})
	return scopes, unread, skipped
}

// inUnreadNamespace reports whether id is in one of the unread rigs' id
// namespaces. Namespaces are matched whole (storeref.IDInNamespace), so a
// hyphenated rig prefix such as "gc-ops" owns "gc-ops-12" and not "gc-12".
func inUnreadNamespace(id string, unread []string) bool {
	for _, prefix := range unread {
		if storeref.IDInNamespace(strings.ToLower(id), prefix) { // residency:allow — decides only whether an unread rig might hold id; reads nothing
			return true
		}
	}
	return false
}

// crossStoreGatesCheck reports the open cross-store gates that hold a drain's
// items on something only an operator can change:
//
//   - a blocker no store holds (gc.cross_store_gate_state=unresolved). An
//     unresolvable blocker blocks, forever; the operator decides — close the
//     gate to release the items, or restore the blocker;
//   - a store the release pass could not read. A store that would not open, or
//     whose read failed, may hold an open copy of any blocker, so every gate
//     it may decide is held exactly as it is; the check names each gate held
//     only because of it (dispatch.CrossStoreGatesHeldUndecided), with the
//     store and the error, so access can be restored.
type crossStoreGatesCheck struct {
	cfg      *config.City
	cityPath string
	newStore func(string) (beads.Store, error)
}

func newCrossStoreGatesCheck(cfg *config.City, cityPath string, newStore func(string) (beads.Store, error)) *crossStoreGatesCheck {
	return &crossStoreGatesCheck{cfg: cfg, cityPath: cityPath, newStore: newStore}
}

func (c *crossStoreGatesCheck) Name() string         { return "cross-store-gates" }
func (c *crossStoreGatesCheck) CanFix() bool         { return false }
func (c *crossStoreGatesCheck) WarmupEligible() bool { return false }
func (c *crossStoreGatesCheck) Fix(*doctor.CheckContext) error {
	return nil
}

func (c *crossStoreGatesCheck) Run(*doctor.CheckContext) *doctor.CheckResult {
	graph, relocated := cliStorageRoutes(c.cityPath).storeFor(coordclass.ClassGraph) // residency:allow — the gates live in the binding, by construction
	if !relocated || graph == nil {
		return okCheck(c.Name(), "no class binding; drains need no cross-store gates")
	}
	gates, err := graph.List(beads.ListQuery{
		Label:    dispatch.CrossStoreGateLabel,
		Status:   "open",
		Live:     true,
		TierMode: beads.TierBoth,
	})
	if err != nil {
		return warnCheck(c.Name(), "could not list cross-store gates", "fix the class binding, then rerun gc doctor", []string{err.Error()})
	}
	var details, findings, hints []string
	var judged, unresolved []beads.Bead
	for _, gate := range gates {
		if gate.Metadata[beadmeta.CrossStoreGateStateMetadataKey] != dispatch.CrossStoreGateStateUnresolved {
			judged = append(judged, gate)
			continue
		}
		unresolved = append(unresolved, gate)
	}
	literal, err := gatesOnExternalLiterals(graph, unresolved)
	if err != nil {
		return warnCheck(c.Name(), "could not judge the open cross-store gates", "fix the class binding, then rerun gc doctor", []string{err.Error()})
	}
	for _, gate := range unresolved {
		why := "which no store holds"
		if literal[gate.ID] {
			why = "which bd files as external to the rows the gate stands for and gc reads no store for, holding the gate as on a blocker no store holds"
		}
		details = append(details, fmt.Sprintf("gate %s (drain %s) waits on %s, %s", gate.ID, gate.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey], gate.Metadata[beadmeta.CrossStoreBlockerMetadataKey], why))
	}
	if len(details) > 0 {
		findings = append(findings, fmt.Sprintf("%d cross-store gate(s) hold drain items on a blocker no store holds", len(details)))
		hints = append(hints, "restore the blocker, or close the gate (gc bd close <gate>) to release its drain items")
	}
	held, unreadable, err := c.heldByUnreadableStores(graph, judged)
	if err != nil {
		return warnCheck(c.Name(), "could not judge the open cross-store gates", "fix bead store access, then rerun gc doctor", append(details, err.Error()))
	}
	if len(held) > 0 {
		why := crossStoreUnreadableText(unreadable)
		for _, gate := range held {
			details = append(details, fmt.Sprintf("gate %s (drain %s) waits on %s and is held only because a store could not be read: %s", gate.ID, gate.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey], gate.Metadata[beadmeta.CrossStoreBlockerMetadataKey], why))
		}
		findings = append(findings, fmt.Sprintf("%d cross-store gate(s) hold drain items only because a store could not be read", len(held)))
		hints = append(hints, "restore access to the store named; the release pass judges its gates once it can read it")
	}
	if len(details) == 0 {
		return okCheck(c.Name(), "no cross-store gate waits on a blocker no store holds, or on a store that could not be read")
	}
	sort.Strings(details)
	return warnCheck(c.Name(), strings.Join(findings, "; "), strings.Join(hints, "; "), details)
}

// gatesOnExternalLiterals returns, by id, the unresolved gates whose blocker
// the release pass judges without reading it, a ':'-holding blocker bd files
// as external to every row the gate stands for
// (dispatch.CrossStoreGatesOnExternalLiterals), so the check says so, as the
// dangling-blocking-edges check does for such an edge. It reads the gates'
// owners from graph, the gates' own store, once, and only when a blocker
// holds a ':'.
func gatesOnExternalLiterals(graph beads.StoreReader, unresolved []beads.Bead) (map[string]bool, error) {
	var owners []string
	for _, gate := range unresolved {
		if strings.Contains(gate.Metadata[beadmeta.CrossStoreBlockerMetadataKey], ":") {
			owners = append(owners, strings.TrimSpace(gate.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey]))
		}
	}
	if len(owners) == 0 {
		return nil, nil
	}
	found, err := beads.GetMany(graph, owners)
	if err != nil {
		return nil, fmt.Errorf("reading the drain controls of cross-store gates: %w", err)
	}
	return dispatch.CrossStoreGatesOnExternalLiterals(unresolved, found), nil
}

// heldByUnreadableStores returns the open gates a release pass leaves holding
// their drain items only because a store could not be read, and those stores,
// judged over the stores the cross-store checks read (splitCityDoctorScopes)
// as the controller's pass judges them. A store that would not open may hold
// any blocker, as one whose read fails may. While every store was read it
// returns none: a gate a suspended rig's namespace leaves undecided waits on
// the operator's own suspension.
func (c *crossStoreGatesCheck) heldByUnreadableStores(graph beads.Store, gates []beads.Bead) ([]beads.Bead, []error, error) {
	if len(gates) == 0 {
		return nil, nil, nil
	}
	scopes, unread, skipped := splitCityDoctorScopes(c.cfg, c.cityPath, c.newStore)
	legs := make([]crossStoreBlockerLeg, 0, len(scopes))
	for _, sc := range scopes {
		legs = append(legs, crossStoreBlockerLeg{label: sc.label, store: sc.store})
	}
	read := crossStoreBlockerResolverOver(legs, unread)
	resolve := func(ids []string) (dispatch.CrossStoreBlockerResolution, error) {
		resolved, err := read(ids)
		if err != nil || len(skipped) == 0 {
			return resolved, err
		}
		for _, id := range ids {
			resolved.Undecided[id] = true
		}
		for _, reason := range skipped {
			resolved.Unreadable = append(resolved.Unreadable, errors.New(reason))
		}
		return resolved, nil
	}
	held, unreadable, err := dispatch.CrossStoreGatesHeldUndecided(beads.GraphStore{Store: graph}, gates, resolve)
	if err != nil || len(unreadable) == 0 {
		return nil, nil, err
	}
	return held, unreadable, nil
}

// danglingBlockingEdgesCheck reports open and in-progress rows whose blocking
// edge names a bead no store holds. On a split city gc ready holds such a row
// forever (an unresolvable blocker blocks), where bd on a single-store city
// would have served it.
//
// --fix acts only on what it proved, and never while any store could not be
// read:
//
//   - A blocking edge to a malformed "<type>:<id>" literal — the
//     maintainer-city shape is "discovered-from:<id>", a typed edge written as
//     a blocks target — is REWRITTEN as the real <type> edge to <id> when the
//     row's own store holds <id>. When only the class binding holds <id> (a
//     storage split moved it there, or the binding minted it) the literal is
//     REMOVED and the typed edge it meant is recorded on the row, with the
//     literal's payload (gc.migrated_cross_edges, action "dropped"), as
//     --from-rigs records the boundary edges it drops (ga-vt61ld): writing it
//     would be a cross-store edge, which gc never writes. A row whose store
//     cannot report that payload, or whose record already holds that typed
//     edge without it, keeps the literal, and the fix says so. When another
//     store holds <id> — a rig, or one that could not be read — it is
//     reported for the operator and left alone.
//   - Any other blocking edge whose target no store holds is removed from the
//     row's own store. Nothing is written in its place. The exception is an
//     "external:<id>" edge in a store bd's CLI serves: `bd dep remove` refuses
//     that target, so it is reported for the operator and left alone.
//   - A target in the namespace of a suspended rig, or of a rig whose store
//     would not open, is undecided: never reported, never touched.
//
// A ':'-holding target bd files as external to its row
// (beads.BlockingTargetIsExternalLiteral: a typed literal such as
// "discovered-from:<id>") is not in the scan's batched read: a store that
// refuses such an id would fail the read of every target with it. The scan
// reports the edge as gc's readers answer it, as one no store holds, and
// --fix re-reads the id with a live Get in each store before it acts
// (stillAbsent). A ':'-holding target with the row's own bd prefix is a bead
// id bd accepts, and is read like any other.
type danglingBlockingEdgesCheck struct {
	cfg      *config.City
	cityPath string
	newStore func(string) (beads.Store, error)
	// scopes are the stores the last collect read; Fix re-asks them whether a
	// target is still absent right before it removes an edge to it.
	scopes []doctorScope
}

func newDanglingBlockingEdgesCheck(cfg *config.City, cityPath string, newStore func(string) (beads.Store, error)) *danglingBlockingEdgesCheck {
	return &danglingBlockingEdgesCheck{cfg: cfg, cityPath: cityPath, newStore: newStore}
}

func (c *danglingBlockingEdgesCheck) Name() string         { return "dangling-blocking-edges" }
func (c *danglingBlockingEdgesCheck) CanFix() bool         { return true }
func (c *danglingBlockingEdgesCheck) WarmupEligible() bool { return false }

// danglingAction is what --fix does with a dangling edge.
type danglingAction int

const (
	// danglingRemove: no store holds the target; the edge is removed.
	danglingRemove danglingAction = iota
	// danglingRewrite: a "<type>:<id>" literal whose <id> the row's own store
	// holds; the edge is rewritten as the real <type> edge.
	danglingRewrite
	// danglingOperator: a "<type>:<id>" literal whose <id> only another store
	// (not the class binding) holds, or may hold; left for the operator.
	danglingOperator
	// danglingCrossStore: a "<type>:<id>" literal whose <id> only the class
	// binding holds; the literal is removed and the typed edge recorded on
	// the row with the literal's payload, never written.
	danglingCrossStore
	// danglingUnremovable: an "external:<id>" edge no store resolves, in a
	// store bd's CLI serves. `bd dep remove` takes an external: target only as
	// external:<project>:<capability> and refuses this one, so it is left for
	// the operator.
	danglingUnremovable
)

// danglingEdge is one blocking edge no store resolves as written.
type danglingEdge struct {
	label   string
	store   beads.Store
	rowID   string
	target  string // the edge's DependsOnID as written
	action  danglingAction
	depType string // danglingRewrite / danglingOperator / danglingCrossStore: the literal's type
	realID  string // danglingRewrite / danglingOperator / danglingCrossStore: the literal's id
	// realStatus is the binding's status for realID (danglingCrossStore).
	realStatus string
	// external: the target holds a ':' and bd files it as external to the
	// row (beads.BlockingTargetIsExternalLiteral), so the scan read no store
	// for it; gc's readers hold the row on it as on a target no store holds.
	external bool
}

// typedDepLiteralTypes are the edge types a malformed "<type>:<id>" blocks
// target is read as. Only non-blocking types: rewriting must never make a
// row wait on something it did not wait on.
var typedDepLiteralTypes = map[string]bool{"discovered-from": true, "related": true}

// typedDepLiteral splits a "<type>:<id>" target for a known non-blocking type.
func typedDepLiteral(target string) (depType, id string, ok bool) {
	depType, id, found := strings.Cut(target, ":")
	if !found || !typedDepLiteralTypes[depType] || strings.TrimSpace(id) == "" || strings.Contains(id, ":") {
		return "", "", false
	}
	return depType, strings.TrimSpace(id), true
}

// malformedLiteralRows lists, sorted, each blocking edge of rows (deps, keyed
// by row) whose target is a malformed "<type>:<id>" literal, with where <id>
// ends up: moved (a bead the copy moves to the class binding), staying (any
// other row the work store holds, in held), or in no row of the work store,
// and counts the rows that carry one. bd reads such a literal as no blocker,
// so the row is ready on a single-store city; no store resolves the literal,
// so a split city's gc ready holds the row until doctor --fix repairs it
// (ga-vt61ld), whichever case it is. A moved row's own edges are not listed:
// the copy carries only edges between the beads it moves, so it drops a moved
// row's literal and the split holds nothing on it. It reads nothing.
func malformedLiteralRows(deps map[string][]beads.Dep, moved, held map[string]bool) (edges []string, rows int) {
	for row, rowEdges := range deps {
		if moved[row] {
			continue
		}
		listed := len(edges)
		for _, d := range rowEdges {
			if !beads.IsReadyBlockingDependencyType(d.Type) {
				continue
			}
			_, id, ok := typedDepLiteral(d.DependsOnID)
			if !ok {
				continue
			}
			where := "stays in the work store"
			switch {
			case moved[id]:
				where = "moves to the binding"
			case !held[id]:
				where = "is not in the work store"
			}
			edges = append(edges, fmt.Sprintf("%s -[%s]-> %s (%s %s)", row, d.Type, d.DependsOnID, id, where))
		}
		if len(edges) > listed {
			rows++
		}
	}
	sort.Strings(edges)
	return edges, rows
}

// collect reads, per store, the open and in-progress rows (two lists), their
// edges as stored (one batched read, doctorDepsFor) and then every distinct
// target from every store (one batched read per store).
func (c *danglingBlockingEdgesCheck) collect() (edges []danglingEdge, skipped []string) {
	scopes, unread, skipped := splitCityDoctorScopes(c.cfg, c.cityPath, c.newStore)
	c.scopes = scopes
	if len(scopes) == 0 {
		return nil, skipped
	}
	type candidate struct {
		scope  doctorScope
		rowID  string
		raw    string
		target string
		// bdCLI: bd's CLI serves the row's store (bdCLIDeps).
		bdCLI bool
		// external: a ':'-holding target bd files as external to the row
		// (beads.BlockingTargetIsExternalLiteral), which no store is asked
		// for: a store that refuses such an id would fail the batch it rides
		// in, and with it the scan.
		external bool
	}
	var candidates []candidate
	targetSet := make(map[string]bool)
	for _, sc := range scopes {
		var rows []beads.Bead
		failed := false
		for _, status := range []string{"open", "in_progress"} {
			got, err := sc.store.List(beads.ListQuery{Status: status, AllowScan: true, Live: true, TierMode: beads.TierBoth})
			if err != nil {
				skipped = append(skipped, fmt.Sprintf("%s skipped: listing %s rows: %v", sc.label, status, err))
				failed = true
				break
			}
			rows = append(rows, got...)
		}
		if failed || len(rows) == 0 {
			continue
		}
		ids := make([]string, 0, len(rows))
		for _, b := range rows {
			ids = append(ids, b.ID)
		}
		deps, err := doctorDepsFor(sc.store, ids)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s skipped: listing dependencies: %v", sc.label, err))
			continue
		}
		bdCLI := bdCLIDeps(sc.store)
		for _, id := range ids {
			for _, dep := range deps[id] {
				if !beads.IsReadyBlockingDependencyType(dep.Type) {
					continue
				}
				target, capability := beads.ExternalBlockerTarget(dep.DependsOnID)
				if capability || target == "" {
					continue
				}
				external := beads.BlockingTargetIsExternalLiteral(id, target)
				candidates = append(candidates, candidate{scope: sc, rowID: id, raw: dep.DependsOnID, target: target, bdCLI: bdCLI, external: external})
				if !external {
					targetSet[target] = true
				}
				if _, realID, ok := typedDepLiteral(target); ok {
					targetSet[realID] = true
				}
			}
		}
	}
	if len(candidates) == 0 {
		return nil, skipped
	}
	targets := make([]string, 0, len(targetSet))
	for t := range targetSet {
		targets = append(targets, t)
	}
	sort.Strings(targets)
	heldBy := make(map[string]map[beads.Store]bool, len(targets))
	// bindingStatus is each target's status in the class binding.
	bindingStatus := map[string]string{}
	for _, sc := range scopes {
		found, err := beads.GetMany(sc.store, targets)
		if err != nil {
			// A store that cannot be read may hold any target: report nothing
			// rather than call a held blocker dangling.
			return nil, append(skipped, fmt.Sprintf("%s: reading blockers: %v (no edge reported dangling while a store is unreadable)", sc.label, err))
		}
		for id, b := range found {
			if heldBy[id] == nil {
				heldBy[id] = map[beads.Store]bool{}
			}
			heldBy[id][sc.store] = true
			if sc.binding {
				bindingStatus[id] = b.Status
			}
		}
	}
	for _, cand := range candidates {
		if len(heldBy[cand.target]) > 0 || inUnreadNamespace(cand.target, unread) {
			continue
		}
		edge := danglingEdge{label: cand.scope.label, store: cand.scope.store, rowID: cand.rowID, target: cand.raw, action: danglingRemove, external: cand.external}
		if depType, realID, ok := typedDepLiteral(cand.target); ok {
			edge.depType, edge.realID = depType, realID
			switch {
			case heldBy[realID][cand.scope.store]:
				edge.action = danglingRewrite
			case inUnreadNamespace(realID, unread):
				edge.action = danglingOperator
			case len(heldBy[realID]) == 1 && bindingStatus[realID] != "":
				edge.action, edge.realStatus = danglingCrossStore, bindingStatus[realID]
			case len(heldBy[realID]) > 0:
				edge.action = danglingOperator
			}
		} else if cand.bdCLI && strings.HasPrefix(strings.TrimSpace(cand.raw), "external:") {
			// A bead ref, not a capability (those were never candidates): the
			// two-part shape bd's dep remove refuses.
			edge.action = danglingUnremovable
		}
		edges = append(edges, edge)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].rowID != edges[j].rowID {
			return edges[i].rowID < edges[j].rowID
		}
		return edges[i].target < edges[j].target
	})
	return edges, skipped
}

// doctorDepsFor reads ids' down edges as the store holds them, an edge whose
// target no store holds — the edge this check looks for — included. The scan
// and the re-read before a fix both read through it.
//
// A store's batched read is that read, in one round trip; on bd it is bd's raw
// dependency records. A batch that fails is an error, never a cue to read row
// by row, and so is a bd backend that refuses the batched read
// (beads.ErrDepListBatchUnsupported): on bd the per-row read is the one-row
// `bd dep list`, which cannot show the edge, so falling back to it would
// report a scope full of dangling edges as clean. Any other store without the
// batch, or whose batch reports ErrDepListBatchUnsupported (a wrapper over one
// without it, such as SQLite), keeps its own edge table and lists it as
// stored, so it is read with one DepList per row.
func doctorDepsFor(store beads.Store, ids []string) (map[string][]beads.Dep, error) {
	if batch, ok := beads.DepListBatchFor(store); ok {
		deps, err := batch.DepListBatch(ids)
		switch {
		case err == nil:
			return deps, nil
		case !errors.Is(err, beads.ErrDepListBatchUnsupported):
			return nil, err
		case bdCLIDeps(store):
			return nil, fmt.Errorf("%w (bd's one-row dep list cannot show an edge to a bead with no row, so it is no substitute)", err)
		}
	}
	out := make(map[string][]beads.Dep, len(ids))
	for _, id := range ids {
		deps, err := store.DepList(id, "down")
		if err != nil {
			return nil, err
		}
		out[id] = deps
	}
	return out, nil
}

// bdCLIDeps reports whether bd's CLI serves store's dependency edges, behind
// the class, policy and cache wrappers. Two of its answers matter here: its
// one-row `bd dep list` joins a row's edges onto the beads they name, so it
// cannot show an edge to a bead with no row, and its `bd dep remove` takes an
// "external:" target only as external:<project>:<capability>.
func bdCLIDeps(store beads.Store) bool {
	return storeBackedBy[*beads.BdStore](store)
}

func (e danglingEdge) describe() string {
	switch e.action {
	case danglingRewrite:
		return fmt.Sprintf("%s row %s blocks on the malformed literal %q; --fix rewrites it as a %s edge to %s", e.label, e.rowID, e.target, e.depType, e.realID)
	case danglingOperator:
		return fmt.Sprintf("%s row %s blocks on the malformed literal %q; %s is held by another store, so it is left for the operator (gc never writes a cross-store edge)", e.label, e.rowID, e.target, e.realID)
	case danglingCrossStore:
		return fmt.Sprintf("%s row %s blocks on the malformed literal %q; only the class binding holds %s, so --fix removes the literal and records the %s edge on the row (%s); no cross-store edge is written", e.label, e.rowID, e.target, e.realID, e.depType, beadmeta.MigratedCrossEdgesMetadataKey)
	case danglingUnremovable:
		return fmt.Sprintf("%s row %s blocks on %s, which no store holds; bd dep remove takes an external: target only as external:<project>:<capability> and refuses this one, so it is left for the operator", e.label, e.rowID, e.target)
	default:
		if e.external {
			return fmt.Sprintf("%s row %s blocks on %s, which bd files as external to the row and gc reads no store for, holding the row as on a blocker no store holds; --fix removes the edge once no store returns that id", e.label, e.rowID, e.target)
		}
		return fmt.Sprintf("%s row %s blocks on %s, which no store holds; --fix removes the edge", e.label, e.rowID, e.target)
	}
}

func (c *danglingBlockingEdgesCheck) Run(*doctor.CheckContext) *doctor.CheckResult {
	edges, skipped := c.collect()
	if len(edges) == 0 && len(skipped) == 0 {
		return okCheck(c.Name(), "no open row is held by a blocking edge no store resolves")
	}
	details := make([]string, 0, len(edges)+len(skipped))
	for _, e := range edges {
		details = append(details, e.describe())
	}
	details = append(details, skipped...)
	if len(edges) == 0 {
		return warnCheck(c.Name(), fmt.Sprintf("dangling-edge scan skipped %d scope(s)", len(skipped)), "fix bead store access, then rerun gc doctor", details)
	}
	hint := "run gc doctor --fix to rewrite or remove the dangling edges (no cross-store edge is written)"
	if len(skipped) > 0 {
		hint = "fix bead store access first: --fix acts on nothing while a store could not be read"
	}
	return warnCheck(c.Name(),
		fmt.Sprintf("%d blocking edge(s) name a bead no store holds; gc ready holds their rows forever on a split city", len(edges)),
		hint, details)
}

func (c *danglingBlockingEdgesCheck) Fix(*doctor.CheckContext) error {
	edges, skipped := c.collect()
	if len(skipped) > 0 {
		// A store that was not read may hold a target this scan called
		// dangling: act on nothing.
		return fmt.Errorf("dangling-blocking-edges: not fixing while %d scope(s) could not be read: %s", len(skipped), strings.Join(skipped, "; "))
	}
	var errs []error
	for _, e := range edges {
		if e.action == danglingOperator || e.action == danglingUnremovable {
			continue
		}
		if err := fixDanglingEdge(e, c.stillAbsent); err != nil {
			// One row's failure does not abandon the others.
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// stillAbsent re-asks every store the scan read whether id, the target of a
// blocking edge of dependentID, is held now. An id a store's batched read does
// not return is confirmed with a live Get before it counts as absent there:
// beads.GetMany takes an id an exact batch read left unresolved as absent,
// where the batch contract (beads.ExactBatchGetter) leaves that id for Get to
// settle, and an edge is not removed on less.
//
// A ':'-holding target bd files as external to its dependent
// (beads.BlockingTargetIsExternalLiteral: a typed literal such as
// "discovered-from:<id>"), which the scan reads no store for, is re-read with
// a live Get alone in each store, never in a batch. A store that returns the
// bead keeps the edge: bd accepts an explicit or imported id holding a ':'. A
// failure of the request itself (beads.IsBdRequestFailure: an unreachable
// store, a failed credential command, a 401, 403, 407 or 429, a 5xx, a
// canceled or expired command) proves nothing and fails the re-read, as any
// store that could not be read does. A miss counts as absent there, and so
// does any other error: that is the store refusing the id itself (a remote
// store answers a ':' in a URL path with no route, not a not-found), so it
// holds no bead under it, and were it a failure the very edge this check
// repairs would be unrepairable there.
func (c *danglingBlockingEdgesCheck) stillAbsent(dependentID, id string) (bool, error) {
	if beads.BlockingTargetIsExternalLiteral(dependentID, id) {
		for _, sc := range c.scopes {
			_, err := beads.HandlesFor(sc.store).Live.Get(id)
			switch {
			case err == nil:
				return false, nil
			case beads.IsBdRequestFailure(err):
				return false, fmt.Errorf("%s: re-reading %s: %w", sc.label, id, err)
			}
		}
		return true, nil
	}
	for _, sc := range c.scopes {
		found, err := beads.GetMany(sc.store, []string{id})
		if err != nil {
			return false, fmt.Errorf("%s: re-reading %s: %w", sc.label, id, err)
		}
		if len(found) > 0 {
			return false, nil
		}
		_, err = beads.HandlesFor(sc.store).Live.Get(id)
		switch {
		case err == nil:
			return false, nil
		case !isNotHeld(err):
			return false, fmt.Errorf("%s: re-reading %s: %w", sc.label, id, err)
		}
	}
	return true, nil
}

// isNotHeld reports whether err, from the live Get a fix re-reads with, says
// the store does not hold the bead: a miss, or a refusal of an id under a
// relocated class's reserved prefix (beads.ErrBdSQLClassRelocated, which a
// proxied work store's native lane gives for a bead the class binding minted).
// The scan's beads.GetMany reads both as absent, so a re-read that took the
// refusal for a failure would fail, on every run, to fix an edge the scan
// reported. Any other error leaves the bead's place unknown.
func isNotHeld(err error) bool {
	return errors.Is(err, beads.ErrNotFound) || errors.Is(err, beads.ErrBdSQLClassRelocated)
}

// fixDanglingEdge applies one edge's fix, re-reading right before it writes
// (an agent may have changed things since the scan): the row's edges, with the
// scan's own read (doctorDepsFor; bd's one-row dep list cannot show the edge),
// and — for a removal — that no store holds the target now, or — for a
// rewrite — that no store holds the literal now (the scan reads no store for
// a literal bd files as external to its row) and the row's own store still
// holds the real id. A premise that moved leaves the edge for the next run.
//
// A rewrite never retypes an edge the row already has: on SQLite and the
// in-memory stores adding an edge to a target the row already points at
// RETYPES that edge in place, which would turn a real blocks edge into a
// discovered-from one and let the row stop waiting on an open blocker (and on
// bd the add fails). So when the row already has any edge to the real id, the
// literal is only removed. Otherwise the typed edge is ADDED FIRST — carrying
// the literal edge's payload where the store can say what it is — and the
// literal is removed only once the add succeeded, so a failed add loses
// nothing. (A creator is not carried: the store interface does not expose it.)
func fixDanglingEdge(e danglingEdge, stillAbsent func(dependentID, id string) (bool, error)) error {
	deps, err := doctorDepsFor(e.store, []string{e.rowID})
	if err != nil {
		return fmt.Errorf("%s row %s: re-reading edges before the fix: %w", e.label, e.rowID, err)
	}
	literalPresent, realPresent := false, false
	for _, d := range deps[e.rowID] {
		switch d.DependsOnID {
		case e.target:
			literalPresent = literalPresent || beads.IsReadyBlockingDependencyType(d.Type)
		case e.realID:
			if e.realID != "" {
				realPresent = true
			}
		}
	}
	if !literalPresent {
		return nil
	}
	action := e.action
	switch action {
	case danglingRewrite:
		// The literal itself must still resolve nowhere, as for any removal;
		// then the bead it names must still be the row's store's.
		if stillAbsent != nil {
			absent, err := stillAbsent(e.rowID, e.target)
			if err != nil {
				return fmt.Errorf("%s row %s: %w", e.label, e.rowID, err)
			}
			if !absent {
				return nil
			}
		}
		if _, err := beads.HandlesFor(e.store).Live.Get(e.realID); err != nil {
			if isNotHeld(err) {
				return nil
			}
			return fmt.Errorf("%s row %s: re-reading %s before the rewrite: %w", e.label, e.rowID, e.realID, err)
		}
	case danglingCrossStore:
		// The literal itself must still resolve nowhere; then where the bead
		// it names lives now settles the fix.
		if stillAbsent != nil {
			absent, err := stillAbsent(e.rowID, e.target)
			if err != nil {
				return fmt.Errorf("%s row %s: %w", e.label, e.rowID, err)
			}
			if !absent {
				return nil
			}
		}
		if action, err = settleCrossStoreLiteral(e); err != nil {
			return err
		}
	default:
		target, _ := beads.ExternalBlockerTarget(e.target)
		if stillAbsent != nil {
			absent, err := stillAbsent(e.rowID, target)
			if err != nil {
				return fmt.Errorf("%s row %s: %w", e.label, e.rowID, err)
			}
			if !absent {
				return nil
			}
		}
		if e.realID != "" {
			// A typed literal whose bead no store held at the scan: if the
			// row's own store holds it now, rewrite rather than remove; if
			// another store does, it is the operator's (no cross-store edge).
			_, err := beads.HandlesFor(e.store).Live.Get(e.realID)
			switch {
			case err == nil:
				action = danglingRewrite
			case !isNotHeld(err):
				return fmt.Errorf("%s row %s: re-reading %s before the removal: %w", e.label, e.rowID, e.realID, err)
			case stillAbsent != nil:
				absent, err := stillAbsent(e.rowID, e.realID)
				if err != nil {
					return fmt.Errorf("%s row %s: %w", e.label, e.rowID, err)
				}
				if !absent {
					return nil
				}
			}
		}
	}
	if action == danglingRewrite && !realPresent {
		if err := addTypedEdgeLike(e); err != nil {
			return fmt.Errorf("%s row %s: writing the %s edge to %s (the literal %q is kept): %w", e.label, e.rowID, e.depType, e.realID, e.target, err)
		}
	}
	if err := e.store.DepRemove(e.rowID, e.target); err != nil {
		return fmt.Errorf("%s row %s: removing edge %q: %w", e.label, e.rowID, e.target, err)
	}
	return nil
}

// settleCrossStoreLiteral settles, right before the fix, a literal whose bead
// only the class binding held at the scan. If the row's own store holds the
// bead by now, the literal is rewritten (danglingRewrite). Otherwise the typed
// edge it meant is recorded on the row, payload and all, before the literal
// goes (danglingCrossStore), so a failed read or write loses nothing.
func settleCrossStoreLiteral(e danglingEdge) (danglingAction, error) {
	_, err := beads.HandlesFor(e.store).Live.Get(e.realID)
	switch {
	case err == nil:
		return danglingRewrite, nil
	case !isNotHeld(err):
		return e.action, fmt.Errorf("%s row %s: re-reading %s before the removal: %w", e.label, e.rowID, e.realID, err)
	}
	if err := recordDroppedTypedLiteral(e); err != nil {
		return e.action, fmt.Errorf("%s row %s: recording the %s edge to %s (the literal %q is kept): %w", e.label, e.rowID, e.depType, e.realID, e.target, err)
	}
	return danglingCrossStore, nil
}

// recordDroppedTypedLiteral records, on the row, the typed edge a malformed
// literal meant onto a bead the class binding holds, as a "dropped" entry in
// gc.migrated_cross_edges beside any the row already carries, with the literal
// edge's payload. Once the literal is removed that record is the only trace of
// the payload, so the payload is read the way the migration reads one
// (infraReadEdgePayload): a read that fails, or a store with no payload read
// (bd's CLI has none), is an error, and the literal is kept. So is a record
// that already holds the typed edge without that payload (droppedPayloadLost).
// Both refusals name the way out.
func recordDroppedTypedLiteral(e danglingEdge) error {
	payload, err := infraReadEdgePayload(e.store, e.rowID, e.target)
	if err != nil {
		return fmt.Errorf("%w; run --fix again once the store can read it (a proxied scope reads payloads on its native lane: bring the scope's proxy up, as any bd read in the scope does), or remove the literal yourself with `gc bd dep remove %s %s`, which drops its payload", err, e.rowID, e.target)
	}
	row, err := beads.HandlesFor(e.store).Live.Get(e.rowID)
	if err != nil {
		return err
	}
	existing := row.Metadata[beadmeta.MigratedCrossEdgesMetadataKey]
	entry := rigCrossEdgeRecord{Dir: "out", Type: e.depType, Other: e.realID, OtherStatus: e.realStatus, Payload: payload.Payload, Action: rigEdgeDropped}
	if droppedPayloadLost(existing, entry) {
		return fmt.Errorf("its %s record already holds the %s edge to %s without the literal's payload %s, which removing the literal would lose: add that payload to the record and run --fix again, or keep it where you need it and remove the literal yourself with `gc bd dep remove %s %s`", beadmeta.MigratedCrossEdgesMetadataKey, e.depType, e.realID, payload.Payload, e.rowID, e.target)
	}
	value, changed, err := mergeCrossEdgeRecords(existing, []rigCrossEdgeRecord{entry})
	if err != nil || !changed {
		return err
	}
	return e.store.SetMetadata(e.rowID, beadmeta.MigratedCrossEdgesMetadataKey, value)
}

// droppedPayloadLost reports whether merging entry into existing, a row's
// gc.migrated_cross_edges record, would lose entry's payload: the record
// already holds entry's typed edge (same direction, type and other end), so
// the merge keeps the entry it has and adds nothing, and no entry for that
// edge carries the same payload. An entry with no payload loses nothing, and
// neither does one whose payload the record already carries, as on a fix run
// again after its record was written but its literal not removed. A record
// that does not parse is left to the merge, which refuses it.
func droppedPayloadLost(existing string, entry rigCrossEdgeRecord) bool {
	if entry.Payload == "" {
		return false
	}
	var records []rigCrossEdgeRecord
	if json.Unmarshal([]byte(existing), &records) != nil {
		return false
	}
	recorded, kept := false, false
	for _, r := range records {
		if r.Dir == entry.Dir && r.Type == entry.Type && r.Other == entry.Other {
			recorded = true
			kept = kept || r.Payload == entry.Payload
		}
	}
	return recorded && !kept
}

// addTypedEdgeLike writes the rewrite's typed edge, with the literal edge's
// payload when the store can read and write one.
func addTypedEdgeLike(e danglingEdge) error {
	reader, canRead := e.store.(beads.DepMetadataReader)
	writer, canWrite := e.store.(beads.DepMetadataWriter)
	if canRead && canWrite {
		if payload, carries, err := reader.DepMetadata(e.rowID, e.target); err == nil && carries {
			return writer.DepAddWithMetadata(e.rowID, e.realID, e.depType, payload)
		}
	}
	return e.store.DepAdd(e.rowID, e.realID, e.depType)
}
