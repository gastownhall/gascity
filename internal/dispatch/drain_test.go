package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/formulatest"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

func TestProcessDrainSeparateExpandsConvoyIntoUnitRoots(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	if result.Action != "drain-expanded" || result.Created != 4 {
		t.Fatalf("result = %+v, want drain-expanded with two units and two roots", result)
	}
	drain = mustGetBead(t, store, drain.ID)
	if got := drain.Metadata["gc.drain_state"]; got != "expanded" {
		t.Fatalf("gc.drain_state = %q, want expanded", got)
	}
	manifest := mustDrainManifest(t, drain)
	if len(manifest.Rows) != 2 {
		t.Fatalf("manifest rows = %d, want 2", len(manifest.Rows))
	}
	for _, row := range manifest.Rows {
		if row.UnitConvoyID == "" || row.ItemRootID == "" || row.Status != "wired" {
			t.Fatalf("row = %+v, want wired unit/root", row)
		}
		unit := mustGetBead(t, store, row.UnitConvoyID)
		if unit.Type != "convoy" || unit.Metadata["gc.synthetic_kind"] != "drain-unit-convoy" {
			t.Fatalf("unit = %+v, want drain-unit convoy", unit)
		}
		root := mustGetBead(t, store, row.ItemRootID)
		if root.Metadata["gc.input_convoy_id"] != row.UnitConvoyID {
			t.Fatalf("item root input convoy = %q, want %q", root.Metadata["gc.input_convoy_id"], row.UnitConvoyID)
		}
		if root.Metadata["gc.drain_control_id"] != drain.ID {
			t.Fatalf("item root metadata = %#v, missing drain control", root.Metadata)
		}
		if root.Metadata["gc.graphv2_root_key"] == row.ItemRootKey {
			t.Fatalf("item root graphv2 key = item root key %q, want formula-level key", row.ItemRootKey)
		}
	}
}

func TestProcessDrainSeparateProjectsMemberDependenciesOntoItemWorkflows(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	parentRoot := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, parentRoot.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("members = %d, want 2", len(members))
	}
	firstMember := members[0]
	secondMember := members[1]
	mustDepAdd(t, store, secondMember.ID, firstMember.ID, "blocks")

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	if result.Action != "drain-expanded" {
		t.Fatalf("result = %+v, want drain-expanded", result)
	}

	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	rowByMember := make(map[string]drainManifestRow, len(manifest.Rows))
	for _, row := range manifest.Rows {
		rowByMember[row.MemberID] = row
	}
	firstRow := rowByMember[firstMember.ID]
	secondRow := rowByMember[secondMember.ID]
	if firstRow.ItemRootID == "" || secondRow.ItemRootID == "" {
		t.Fatalf("missing item roots: first=%+v second=%+v", firstRow, secondRow)
	}

	assertHasBlockingDep(t, store, secondRow.ItemRootID, firstRow.ItemRootID)
	secondWork := mustFindDrainItemWorkStep(t, store, secondRow.ItemRootID)
	assertHasBlockingDep(t, store, secondWork.ID, firstRow.ItemRootID)

	firstWork := mustFindDrainItemWorkStep(t, store, firstRow.ItemRootID)
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if !beadListContainsID(ready, firstWork.ID) {
		t.Fatalf("first item work step %s should be ready; ready=%+v", firstWork.ID, ready)
	}
	if beadListContainsID(ready, secondWork.ID) {
		t.Fatalf("second item work step %s should not be ready while %s is open; ready=%+v", secondWork.ID, firstRow.ItemRootID, ready)
	}
}

func TestProcessDrainSeparateCreatesDependentItemWorkflowsBlocked(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	prevGraphApply := molecule.IsGraphApplyEnabled()
	molecule.SetGraphApplyEnabled(false)
	t.Cleanup(func() { molecule.SetGraphApplyEnabled(prevGraphApply) })

	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	mem, drain := seedDrainWorkflow(t)
	parentRoot := mustGetBead(t, mem, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(mem)}, parentRoot.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("members = %d, want 2", len(members))
	}
	firstMember := members[0]
	secondMember := members[1]
	mustDepAdd(t, mem, secondMember.ID, firstMember.ID, "blocks")

	var firstRootID string
	var secondRootID string
	secondRootCreatedBlocked := false
	secondWorkCreatedBlocked := false
	store := &createObservingStore{
		Store: mem,
		onCreate: func(created beads.Bead) {
			if created.Metadata["gc.drain_member_id"] == firstMember.ID && created.Metadata["gc.kind"] == "workflow" {
				firstRootID = created.ID
			}
			if firstRootID == "" {
				return
			}
			if created.Metadata["gc.drain_member_id"] == secondMember.ID && created.Metadata["gc.kind"] == "workflow" {
				secondRootID = created.ID
				secondRootCreatedBlocked = beadNeedsContains(created.Needs, firstRootID)
			}
			if secondRootID != "" && strings.HasPrefix(created.Title, "Work ") && (created.ParentID == secondRootID || created.Metadata["gc.root_bead_id"] == secondRootID) {
				secondWorkCreatedBlocked = beadNeedsContains(created.Needs, firstRootID)
			}
		},
	}

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	if result.Action != "drain-expanded" {
		t.Fatalf("result = %+v, want drain-expanded", result)
	}
	if !secondRootCreatedBlocked {
		t.Fatalf("second item root was created without a blocks need on first root %s", firstRootID)
	}
	if !secondWorkCreatedBlocked {
		t.Fatalf("second item work step was created without a blocks need on first root %s", firstRootID)
	}
}

func TestProcessDrainSeparateTopologicallyOrdersMembersBeforeCreation(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	prevGraphApply := molecule.IsGraphApplyEnabled()
	molecule.SetGraphApplyEnabled(false)
	t.Cleanup(func() { molecule.SetGraphApplyEnabled(prevGraphApply) })

	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	mem, drain, blocker, dependent := seedReverseOrderedDrainWorkflow(t)
	mustDepAdd(t, mem, dependent.ID, blocker.ID, "blocks")

	var blockerRootID string
	var dependentRootID string
	dependentRootCreatedBlocked := false
	dependentWorkCreatedBlocked := false
	store := &createObservingStore{
		Store: mem,
		onCreate: func(created beads.Bead) {
			if created.Metadata["gc.drain_member_id"] == blocker.ID && created.Metadata["gc.kind"] == "workflow" {
				blockerRootID = created.ID
			}
			if created.Metadata["gc.drain_member_id"] == dependent.ID && created.Metadata["gc.kind"] == "workflow" {
				dependentRootID = created.ID
				dependentRootCreatedBlocked = blockerRootID != "" && beadNeedsContains(created.Needs, blockerRootID)
			}
			if dependentRootID != "" && strings.HasPrefix(created.Title, "Work ") && (created.ParentID == dependentRootID || created.Metadata["gc.root_bead_id"] == dependentRootID) {
				dependentWorkCreatedBlocked = blockerRootID != "" && beadNeedsContains(created.Needs, blockerRootID)
			}
		},
	}

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	if result.Action != "drain-expanded" {
		t.Fatalf("result = %+v, want drain-expanded", result)
	}

	manifest := mustDrainManifest(t, mustGetBead(t, mem, drain.ID))
	if len(manifest.Rows) != 2 {
		t.Fatalf("manifest rows = %d, want 2", len(manifest.Rows))
	}
	if manifest.Rows[0].MemberID != blocker.ID || manifest.Rows[1].MemberID != dependent.ID {
		t.Fatalf("manifest order = [%s, %s], want blocker %s before dependent %s", manifest.Rows[0].MemberID, manifest.Rows[1].MemberID, blocker.ID, dependent.ID)
	}
	if !dependentRootCreatedBlocked {
		t.Fatalf("dependent item root was created without a blocks need on blocker root %s", blockerRootID)
	}
	if !dependentWorkCreatedBlocked {
		t.Fatalf("dependent item work step was created without a blocks need on blocker root %s", blockerRootID)
	}
	assertHasBlockingDep(t, mem, manifest.Rows[1].ItemRootID, manifest.Rows[0].ItemRootID)
}

// TestOrderDrainMembersByDependenciesRoutesMemberDepsToOwningStore proves the
// two-store shape: when a drain's convoy members live in a separate per-class
// store (supplied via ProcessOptions.MemberTail), member dependency ordering
// reads each member's edges from the member's OWNING store, not the ambient
// graph store the drain control runs in. A dependency edge is co-resident with
// its source bead, so reverting orderDrainMembersByDependencies to a bare
// store.DepList makes the (empty) ambient store report no blocker and the
// ordering silently collapses to insertion order — this is the regression
// canary for the member-dep cross-store routing.
func TestOrderDrainMembersByDependenciesRoutesMemberDepsToOwningStore(t *testing.T) {
	ambient := beads.NewMemStore() // the drain control's graph store — holds no members
	memberStore := beads.NewMemStore()

	blocker, err := memberStore.Create(beads.Bead{Title: "blocker", Type: "task"})
	if err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	dependent, err := memberStore.Create(beads.Bead{Title: "dependent", Type: "task"})
	if err != nil {
		t.Fatalf("create dependent: %v", err)
	}
	// dependent blocks-on blocker; the edge lives only in the member store.
	mustDepAdd(t, memberStore, dependent.ID, blocker.ID, "blocks")

	// Pass members in reverse (dependency) order so a no-op ordering would leave
	// them unchanged; correct ordering must move the blocker ahead of the dependent.
	ordered, err := orderDrainMembersByDependencies(beadstest.Graph(ambient), []beads.Bead{dependent, blocker}, ProcessOptions{Work: beadstest.Work(memberStore), MemberTail: true})
	if err != nil {
		t.Fatalf("orderDrainMembersByDependencies: %v", err)
	}
	if len(ordered) != 2 || ordered[0].ID != blocker.ID || ordered[1].ID != dependent.ID {
		got := make([]string, 0, len(ordered))
		for _, b := range ordered {
			got = append(got, b.ID)
		}
		t.Fatalf("order = %v, want blocker %s before dependent %s (member deps must route to the member store)", got, blocker.ID, dependent.ID)
	}
}

// TestDrainProjectedBlockerIDsRoutesMemberDepsToOwningStore proves
// drainProjectedBlockerIDs reads a member's outbound dependency edges from the
// member's owning store when the member lives in a separate per-class store, and
// projects an in-manifest blocker onto the blocker's item root. Reverting to a
// bare store.DepList makes the empty ambient store report no blockers, so this
// is the regression canary for the projected-blocker cross-store routing.
func TestDrainProjectedBlockerIDsRoutesMemberDepsToOwningStore(t *testing.T) {
	ambient := beads.NewMemStore()
	memberStore := beads.NewMemStore()

	blocker, err := memberStore.Create(beads.Bead{Title: "blocker", Type: "task"})
	if err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	dependent, err := memberStore.Create(beads.Bead{Title: "dependent", Type: "task"})
	if err != nil {
		t.Fatalf("create dependent: %v", err)
	}
	mustDepAdd(t, memberStore, dependent.ID, blocker.ID, "blocks")

	manifest := drainManifest{
		Version: 1,
		Rows: []drainManifestRow{
			{Index: 0, MemberID: blocker.ID, ItemRootID: "root-blocker"},
			{Index: 1, MemberID: dependent.ID, ItemRootID: "root-dependent"},
		},
	}

	projection, err := drainProjectedBlockerIDs(beadstest.Graph(ambient), beads.Bead{ID: "drain"}, dependent.ID, manifest, ProcessOptions{Work: beadstest.Work(memberStore), MemberTail: true})
	if err != nil {
		t.Fatalf("drainProjectedBlockerIDs: %v", err)
	}
	if len(projection.BlockerIDs) != 1 || projection.BlockerIDs[0] != "root-blocker" {
		t.Fatalf("blockerIDs = %v, want [root-blocker] (member deps routed to member store, projected onto the blocker's item root)", projection.BlockerIDs)
	}
	if len(projection.Gated) != 0 {
		t.Fatalf("gated = %v, want none: an in-manifest blocker projects onto an item root, which is co-resident with the item workflow by construction", projection.Gated)
	}
}

// colonRefusingStore refuses every point read of an id holding a ':' with an
// error that is not a not-found, the way a remote store answers such an id in
// a URL path.
type colonRefusingStore struct{ beads.Store }

func (s colonRefusingStore) Get(id string) (beads.Bead, error) {
	if strings.Contains(id, ":") {
		return beads.Bead{}, errors.New("show: bd serve at https://bd.example answered 404 ROUTE_NOT_FOUND")
	}
	return s.Store.Get(id)
}

// TestDrainProjectionGatesAnExternalLiteralWithoutReadingIt: a split-city
// member's blocks edge to a typed literal ("discovered-from:<id>"), which bd
// files as external to the member, is gated as a blocker no store holds and
// read from no store. A store that refuses such an id would otherwise fail
// the drain on every pass.
func TestDrainProjectionGatesAnExternalLiteralWithoutReadingIt(t *testing.T) {
	ambient := beads.NewMemStore()
	memberStore := beads.NewMemStore()
	member, err := memberStore.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	const literal = "discovered-from:gc-77"
	mustDepAdd(t, memberStore, member.ID, literal, "blocks")
	manifest := drainManifest{Version: 1, Rows: []drainManifestRow{{Index: 0, MemberID: member.ID, ItemRootID: "root-member"}}}
	opts := ProcessOptions{Work: beadstest.Work(colonRefusingStore{Store: memberStore}), MemberTail: true}
	projection, err := drainProjectedBlockerIDs(beadstest.Graph(colonRefusingStore{Store: ambient}), beads.Bead{ID: "drain"}, member.ID, manifest, opts)
	if err != nil {
		t.Fatalf("drainProjectedBlockerIDs: %v", err)
	}
	if !slices.Equal(projection.Gated, []string{literal}) || len(projection.BlockerIDs) != 1 {
		t.Fatalf("projection = %+v; want the item behind one cross-store gate for %s", projection, literal)
	}
}

// TestDrainProjectionReadsASamePrefixBlockerHoldingAColon: a ':'-holding
// blocker with the member's own bd prefix is a bead id bd accepts
// (`bd create --id gc-a:b`), so the drain reads it: closed, it constrains
// nothing, and no gate is minted for it.
func TestDrainProjectionReadsASamePrefixBlockerHoldingAColon(t *testing.T) {
	ambient := beads.NewMemStore()
	memberStore := beads.NewMemStore()
	memberStore.HonorExplicitIDs = true
	blocker, err := memberStore.Create(beads.Bead{ID: "gc-a:b", Title: "closed blocker", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := memberStore.Close(blocker.ID); err != nil {
		t.Fatal(err)
	}
	member, err := memberStore.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if beads.BdIDPrefix(member.ID) != beads.BdIDPrefix(blocker.ID) {
		t.Fatalf("fixture: %s and %s do not share bd's prefix", member.ID, blocker.ID)
	}
	mustDepAdd(t, memberStore, member.ID, blocker.ID, "blocks")
	manifest := drainManifest{Version: 1, Rows: []drainManifestRow{{Index: 0, MemberID: member.ID, ItemRootID: "root-member"}}}
	projection, err := drainProjectedBlockerIDs(beadstest.Graph(ambient), beads.Bead{ID: "drain"}, member.ID, manifest, ProcessOptions{Work: beadstest.Work(memberStore), MemberTail: true})
	if err != nil {
		t.Fatalf("drainProjectedBlockerIDs: %v", err)
	}
	if len(projection.Gated) != 0 || len(projection.BlockerIDs) != 0 {
		t.Fatalf("projection = %+v; want nothing: %s is closed", projection, blocker.ID)
	}
}

func TestProcessDrainSeparateSucceedsForEmptyInputConvoy(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "empty parent", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.input_convoy_id":  parent.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain, err := store.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.root_bead_id":        root.ID,
			"gc.drain_context":       "separate",
			"gc.drain_formula":       "drain-item",
			"gc.drain_member_access": "read",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(empty drain): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("drain = status %q outcome %q, want closed/pass", drain.Status, drain.Metadata["gc.outcome"])
	}
	manifest := mustDrainManifest(t, drain)
	if len(manifest.Rows) != 0 {
		t.Fatalf("manifest rows = %+v, want none", manifest.Rows)
	}
}

func TestProcessDrainSeparateFailsClosedWhenMaxUnitsExceeded(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_max_units", "1"); err != nil {
		t.Fatalf("SetMetadata(max units): %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(limit exceeded): %v", err)
	}
	if result.Action != "drain-limit-exceeded" {
		t.Fatalf("Action = %q, want drain-limit-exceeded", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("drain = status %q outcome %q, want closed/fail", drain.Status, drain.Metadata["gc.outcome"])
	}
	if got := drain.Metadata["gc.failure_reason"]; got != "limit_exceeded" {
		t.Fatalf("gc.failure_reason = %q, want limit_exceeded", got)
	}
}

func TestProcessDrainSharedAdvancesOneItemAtATime(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadataBatch(drain.ID, map[string]string{
		"gc.drain_context":            "shared",
		"gc.drain_member_access":      "exclusive",
		"gc.drain_on_item_failure":    "skip_remaining",
		"gc.drain_item_single_lane":   "true",
		"gc.drain_continuation_group": "impl",
	}); err != nil {
		t.Fatalf("SetMetadataBatch(shared drain): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared first): %v", err)
	}
	if result.Action != "drain-shared-advanced" || result.Created != 2 {
		t.Fatalf("result = %+v, want first shared unit/root", result)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	if manifest.Context != "shared" || len(manifest.Rows) != 2 {
		t.Fatalf("manifest = %+v, want two-row shared manifest", manifest)
	}
	if manifest.Rows[0].ItemRootID == "" || manifest.Rows[1].ItemRootID != "" {
		t.Fatalf("rows = %+v, want only first item root materialized", manifest.Rows)
	}
	firstRoot := mustGetBead(t, store, manifest.Rows[0].ItemRootID)
	group := "drain:" + drain.ID + ":impl"
	assertFormulaStepMetadata(t, store, firstRoot.ID, "gc.continuation_group", group)
	assertFormulaStepMetadata(t, store, firstRoot.ID, "gc.session_affinity", "require")
	firstMember := mustGetBead(t, store, manifest.Rows[0].MemberID)
	if got := firstMember.Metadata["gc.exclusive_drain_reservation"]; got != drain.ID {
		t.Fatalf("first member reservation = %q, want %s", got, drain.ID)
	}

	if err := updateMetadataAndClose(beadstest.Graph(store), firstRoot.ID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close first root pass: %v", err)
	}
	result, err = ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared second): %v", err)
	}
	if result.Action != "drain-shared-advanced" || result.Created != 2 {
		t.Fatalf("result = %+v, want second shared unit/root", result)
	}
	manifest = mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if manifest.Rows[1].ItemRootID == "" {
		t.Fatalf("second row = %+v, want materialized", manifest.Rows[1])
	}
	secondRootID := manifest.Rows[1].ItemRootID
	if err := updateMetadataAndClose(beadstest.Graph(store), secondRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close second root pass: %v", err)
	}
	result, err = ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared complete): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	manifest = mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	for _, row := range manifest.Rows {
		member := mustGetBead(t, store, row.MemberID)
		if got := strings.TrimSpace(member.Metadata["gc.exclusive_drain_reservation"]); got != "" {
			t.Fatalf("member %s reservation = %q, want released", row.MemberID, got)
		}
	}
}

func TestProcessDrainSharedSkipsRemainingAfterFailure(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadataBatch(drain.ID, map[string]string{
		"gc.drain_context":          "shared",
		"gc.drain_on_item_failure":  "skip_remaining",
		"gc.drain_item_single_lane": "true",
	}); err != nil {
		t.Fatalf("SetMetadataBatch(shared drain): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(shared first): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[0].ItemRootID, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_reason": "unit_failed",
	}); err != nil {
		t.Fatalf("close first root fail: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared failure): %v", err)
	}
	if result.Action != "drain-failed" {
		t.Fatalf("Action = %q, want drain-failed", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("drain = %+v, want closed fail", drain)
	}
	manifest = mustDrainManifest(t, drain)
	if manifest.Rows[0].Status != "failed" {
		t.Fatalf("first row status = %q, want failed", manifest.Rows[0].Status)
	}
	if manifest.Rows[1].Status != "skipped" || manifest.Rows[1].ItemRootID != "" {
		t.Fatalf("second row = %+v, want skipped without item root", manifest.Rows[1])
	}
}

func TestProcessDrainSharedContinuesAfterFailure(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadataBatch(drain.ID, map[string]string{
		"gc.drain_context":          "shared",
		"gc.drain_on_item_failure":  "continue",
		"gc.drain_item_single_lane": "true",
	}); err != nil {
		t.Fatalf("SetMetadataBatch(shared drain): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(shared first): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[0].ItemRootID, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_reason": "unit_failed",
	}); err != nil {
		t.Fatalf("close first root fail: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared continue): %v", err)
	}
	if result.Action != "drain-shared-advanced" {
		t.Fatalf("Action = %q, want drain-shared-advanced", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status == "closed" {
		t.Fatalf("drain closed after first failed item despite continue policy")
	}
	manifest = mustDrainManifest(t, drain)
	if manifest.Rows[0].Status != "failed" {
		t.Fatalf("first row status = %q, want failed", manifest.Rows[0].Status)
	}
	if manifest.Rows[1].ItemRootID == "" || manifest.Rows[1].Status != "wired" {
		t.Fatalf("second row = %+v, want materialized after first failure", manifest.Rows[1])
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[1].ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close second root pass: %v", err)
	}
	result, err = ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared complete after continue): %v", err)
	}
	if result.Action != "drain-failed" {
		t.Fatalf("Action = %q, want drain-failed", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("drain = %+v, want closed fail", drain)
	}
}

func TestCloseOpenDrainItemRootsPreservesSucceededRows(t *testing.T) {
	store := beads.NewMemStore()
	passedRoot, err := store.Create(beads.Bead{Title: "passed root", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), passedRoot.ID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close passed root: %v", err)
	}
	openRoot, err := store.Create(beads.Bead{Title: "open root", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	openChild, err := store.Create(beads.Bead{
		Title:    "open child",
		Type:     "task",
		ParentID: openRoot.ID,
		Metadata: map[string]string{
			"gc.root_bead_id": openRoot.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest := drainManifest{Rows: []drainManifestRow{
		{Index: 0, MemberID: "member-1", ItemRootID: passedRoot.ID, Status: "succeeded", OutcomeKind: "pass"},
		{Index: 1, MemberID: "member-2", ItemRootID: openRoot.ID, Status: "wired"},
	}}

	if err := closeOpenDrainItemRoots(beadstest.Graph(store), &manifest, "exclusive_reservation_conflict"); err != nil {
		t.Fatalf("closeOpenDrainItemRoots: %v", err)
	}
	if got := manifest.Rows[0].Status; got != "succeeded" {
		t.Fatalf("first row status = %q, want succeeded", got)
	}
	if got := manifest.Rows[0].OutcomeKind; got != "pass" {
		t.Fatalf("first row outcome = %q, want pass", got)
	}
	if got := manifest.Rows[0].Failure; got != "" {
		t.Fatalf("first row failure = %q, want empty", got)
	}
	if got := manifest.Rows[1].Status; got != "failed" {
		t.Fatalf("second row status = %q, want failed", got)
	}
	openRoot = mustGetBead(t, store, openRoot.ID)
	if openRoot.Status != "closed" || openRoot.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("open root = %+v, want closed fail", openRoot)
	}
	openChild = mustGetBead(t, store, openChild.ID)
	if openChild.Status != "closed" || openChild.Metadata["gc.outcome"] != "skipped" {
		t.Fatalf("open child = %+v, want closed skipped with workflow subtree", openChild)
	}
}

func TestProcessDrainExclusiveReservationConflictFailsClosed(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_member_access", "exclusive"); err != nil {
		t.Fatalf("SetMetadata(exclusive): %v", err)
	}
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	otherDrain := createExclusiveDrainControl(t, store, "other drain")
	if err := store.SetMetadata(members[1].ID, "gc.exclusive_drain_reservation", otherDrain.ID); err != nil {
		t.Fatalf("SetMetadata(reservation): %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(exclusive conflict): %v", err)
	}
	if result.Action != "drain-reservation-failed" {
		t.Fatalf("Action = %q, want drain-reservation-failed", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.failure_reason"] != "exclusive_reservation_conflict" {
		t.Fatalf("drain = %+v, want closed reservation conflict", drain)
	}
	if got := drain.Metadata["gc.failure_subject"]; got != members[1].ID {
		t.Fatalf("gc.failure_subject = %q, want %s", got, members[1].ID)
	}
	if got := drain.Metadata["gc.failure_owner"]; got != otherDrain.ID {
		t.Fatalf("gc.failure_owner = %q, want the open drain %s", got, otherDrain.ID)
	}
	firstMember := mustGetBead(t, store, members[0].ID)
	if got := strings.TrimSpace(firstMember.Metadata["gc.exclusive_drain_reservation"]); got != "" {
		t.Fatalf("first member reservation = %q, want released after partial conflict", got)
	}
	manifest := mustDrainManifest(t, drain)
	for _, row := range manifest.Rows {
		if row.ItemRootID == "" {
			continue
		}
		root := mustGetBead(t, store, row.ItemRootID)
		if root.Status != "closed" {
			t.Fatalf("partial item root %s status = %q, want closed", root.ID, root.Status)
		}
	}
	secondMember := mustGetBead(t, store, members[1].ID)
	if got := secondMember.Metadata["gc.exclusive_drain_reservation"]; got != otherDrain.ID {
		t.Fatalf("second member reservation = %q, want the open drain %s", got, otherDrain.ID)
	}
}

// TestProcessDrainExclusiveReservationTakesOverClosedOwner covers a drain
// re-slung over members whose reservation names a drain control that was
// closed from outside (gc convoy delete --force, run cancel): the closed
// control never ran its own release, so the next drain must take the
// reservation over instead of failing on a dead owner.
func TestProcessDrainExclusiveReservationTakesOverClosedOwner(t *testing.T) {
	for _, tc := range []struct {
		name       string
		metadata   map[string]string
		wantAction string
		reserved   int
	}{
		{name: "separate", metadata: map[string]string{"gc.drain_member_access": "exclusive"}, wantAction: "drain-expanded", reserved: 2},
		{name: "shared", metadata: map[string]string{
			"gc.drain_context":          "shared",
			"gc.drain_member_access":    "exclusive",
			"gc.drain_item_single_lane": "true",
		}, wantAction: "drain-shared-advanced", reserved: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			store, drain := seedDrainWorkflow(t)
			if err := store.SetMetadataBatch(drain.ID, tc.metadata); err != nil {
				t.Fatalf("SetMetadataBatch(exclusive drain): %v", err)
			}
			root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
			members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], false)
			if err != nil {
				t.Fatalf("Members: %v", err)
			}
			oldDrain := createExclusiveDrainControl(t, store, "old drain")
			for _, member := range members {
				if err := store.SetMetadata(member.ID, "gc.exclusive_drain_reservation", oldDrain.ID); err != nil {
					t.Fatalf("SetMetadata(reservation): %v", err)
				}
			}
			if err := updateMetadataAndClose(beadstest.Graph(store), oldDrain.ID, map[string]string{
				beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
				"close_reason":              sourceworkflow.WorkflowSkippedCloseReason,
			}); err != nil {
				t.Fatalf("close old drain: %v", err)
			}

			result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
			if err != nil {
				t.Fatalf("ProcessControl(drain over members reserved by a closed drain): %v", err)
			}
			drain = mustGetBead(t, store, drain.ID)
			if result.Action != tc.wantAction {
				t.Fatalf("Action = %q (gc.failure_reason=%q), want %s", result.Action, drain.Metadata["gc.failure_reason"], tc.wantAction)
			}
			if drain.Status == "closed" || drain.Metadata["gc.failure_reason"] != "" {
				t.Fatalf("drain = %+v, want open with no failure reason", drain)
			}
			manifest := mustDrainManifest(t, drain)
			reserved := 0
			for _, row := range manifest.Rows {
				if row.ItemRootID == "" {
					continue
				}
				reserved++
				member := mustGetBead(t, store, row.MemberID)
				if got := strings.TrimSpace(member.Metadata["gc.exclusive_drain_reservation"]); got != drain.ID {
					t.Fatalf("member %s reservation = %q, want taken over by %s", row.MemberID, got, drain.ID)
				}
			}
			if reserved != tc.reserved {
				t.Fatalf("launched %d item roots, want %d", reserved, tc.reserved)
			}
		})
	}
}

// TestProcessDrainExclusiveReservationWaitsForTheDeadOwnersItemWork covers
// how long a reservation lasts: it guards its member until the owner's item
// workflow for that member finishes, not until the owner's control closes. A
// control closed from outside (a scope abort, an operator close) or purged
// leaves the item workflows it launched open and claimable, so the next
// exclusive drain over the same member waits for them instead of launching
// item work beside them, and takes the reservation over once they close.
func TestProcessDrainExclusiveReservationWaitsForTheDeadOwnersItemWork(t *testing.T) {
	for _, mode := range []struct {
		name       string
		metadata   map[string]string
		wantAction string
		launched   int
	}{
		{name: "separate", metadata: map[string]string{"gc.drain_member_access": "exclusive"}, wantAction: "drain-expanded", launched: 2},
		{name: "shared", metadata: map[string]string{
			"gc.drain_context":          "shared",
			"gc.drain_member_access":    "exclusive",
			"gc.drain_item_single_lane": "true",
		}, wantAction: "drain-shared-advanced", launched: 1},
	} {
		for _, fate := range []struct {
			name string
			end  func(t *testing.T, store *beads.MemStore, drainID string)
		}{
			{name: "closed", end: func(t *testing.T, store *beads.MemStore, drainID string) {
				t.Helper()
				if err := updateMetadataAndClose(beadstest.Graph(store), drainID, map[string]string{
					beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
					"close_reason":              sourceworkflow.WorkflowSkippedCloseReason,
				}); err != nil {
					t.Fatalf("close old drain: %v", err)
				}
			}},
			{name: "purged", end: func(t *testing.T, store *beads.MemStore, drainID string) {
				t.Helper()
				if err := store.Delete(drainID); err != nil {
					t.Fatalf("delete old drain: %v", err)
				}
			}},
		} {
			t.Run(mode.name+"/"+fate.name, func(t *testing.T) {
				formulatest.EnableV2ForTest(t)
				dir := t.TempDir()
				writeDrainItemFormula(t, dir)
				store, oldDrain := seedDrainWorkflow(t)
				if err := store.SetMetadataBatch(oldDrain.ID, mode.metadata); err != nil {
					t.Fatalf("SetMetadataBatch(exclusive drain): %v", err)
				}
				newDrain, err := store.Create(beads.Bead{Title: "new drain", Type: "task", Metadata: maps.Clone(mustGetBead(t, store, oldDrain.ID).Metadata)})
				if err != nil {
					t.Fatalf("create new drain: %v", err)
				}
				opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
				if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, oldDrain.ID), opts); err != nil {
					t.Fatalf("ProcessControl(old drain): %v", err)
				}
				oldRows := launchedDrainRows(mustDrainManifest(t, mustGetBead(t, store, oldDrain.ID)))
				if len(oldRows) != mode.launched {
					t.Fatalf("old drain launched %d item roots, want %d", len(oldRows), mode.launched)
				}
				fate.end(t, store, oldDrain.ID)

				_, err = ProcessControl(beadstest.Graph(store), mustGetBead(t, store, newDrain.ID), opts)
				if !errors.Is(err, ErrControlPending) {
					t.Fatalf("ProcessControl(new drain while the old item work is open) error = %v, want pending", err)
				}
				waiting := mustGetBead(t, store, newDrain.ID)
				if waiting.Status != "open" || waiting.Metadata["gc.failure_reason"] != "" {
					t.Fatalf("new drain = %+v, want open with no failure reason while it waits", waiting)
				}
				if launched := launchedDrainRows(mustDrainManifest(t, waiting)); len(launched) != 0 {
					t.Fatalf("new drain launched %d item roots beside the old drain's open ones", len(launched))
				}
				for _, row := range oldRows {
					if owner := reservationOwner(t, store, row.MemberID); owner != oldDrain.ID {
						t.Fatalf("member %s reservation = %q, want it left with %s while its item workflow %s is open", row.MemberID, owner, oldDrain.ID, row.ItemRootID)
					}
				}

				// The wait is parked, not polled: a pass that still finds the
				// item work open, the way a dispatcher re-runs a drain it
				// still sees, writes nothing to the waiting drain.
				recording := &writeRecordingStore{Store: store}
				recordingOpts := ProcessOptions{Work: beadstest.Work(recording), FormulaSearchPaths: []string{dir}}
				for pass := 1; pass <= 3; pass++ {
					if _, err := ProcessControl(beadstest.Graph(recording), mustGetBead(t, store, newDrain.ID), recordingOpts); !errors.Is(err, ErrControlPending) {
						t.Fatalf("re-dispatch %d of the waiting drain: error = %v, want pending", pass, err)
					}
				}
				if slices.Contains(recording.written, newDrain.ID) {
					t.Fatalf("re-dispatching the waiting drain wrote to it (writes %v), want no write while nothing changed", recording.written)
				}

				// The drain waits on one item workflow at a time, and each
				// close re-runs it.
				for i, row := range oldRows {
					assertDrainParkedOn(t, store, newDrain.ID, row.ItemRootID)
					if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped}); err != nil {
						t.Fatalf("close old item root %s: %v", row.ItemRootID, err)
					}
					if !mustReadyContains(t, store, newDrain.ID) {
						t.Fatalf("new drain is not ready once the item workflow %s it waited on closed", row.ItemRootID)
					}
					if i == len(oldRows)-1 {
						break
					}
					if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, newDrain.ID), opts); !errors.Is(err, ErrControlPending) {
						t.Fatalf("ProcessControl(new drain while the next old item workflow is open) error = %v, want pending", err)
					}
				}
				result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, newDrain.ID), opts)
				if err != nil {
					t.Fatalf("ProcessControl(new drain after the old item work closed): %v", err)
				}
				if result.Action != mode.wantAction {
					t.Fatalf("Action = %q, want %s", result.Action, mode.wantAction)
				}
				newRows := launchedDrainRows(mustDrainManifest(t, mustGetBead(t, store, newDrain.ID)))
				if len(newRows) != mode.launched {
					t.Fatalf("new drain launched %d item roots, want %d", len(newRows), mode.launched)
				}
				for _, row := range newRows {
					if owner := reservationOwner(t, store, row.MemberID); owner != newDrain.ID {
						t.Fatalf("member %s reservation = %q, want taken over by %s", row.MemberID, owner, newDrain.ID)
					}
				}
			})
		}
	}
}

// assertDrainParkedOn fails unless drain waits on rootID through a blocking
// edge: it blocks on rootID, so it is absent from the ready set while rootID
// is open, and the close of rootID is what re-runs it.
func assertDrainParkedOn(t *testing.T, store beads.Store, drainID, rootID string) {
	t.Helper()
	deps, err := store.DepList(drainID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", drainID, err)
	}
	if !slices.ContainsFunc(deps, func(dep beads.Dep) bool { return dep.DependsOnID == rootID && dep.Type == "blocks" }) {
		t.Fatalf("drain %s deps = %+v, want a blocks edge on the open item workflow %s it waits for", drainID, deps, rootID)
	}
	if mustReadyContains(t, store, drainID) {
		t.Fatalf("drain %s is ready while the item workflow %s it waits for is open; a wait with no edge is re-dispatched on every sweep", drainID, rootID)
	}
}

// launchedDrainRows returns the manifest rows whose item root was created.
func launchedDrainRows(manifest drainManifest) []drainManifestRow {
	var launched []drainManifestRow
	for _, row := range manifest.Rows {
		if row.ItemRootID != "" {
			launched = append(launched, row)
		}
	}
	return launched
}

// createExclusiveDrainControl persists an open exclusive drain control, the
// only kind of bead a live reservation can name.
func createExclusiveDrainControl(t *testing.T, store beads.Store, title string) beads.Bead {
	t.Helper()
	control, err := store.Create(beads.Bead{
		Title: title,
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.drain_member_access": beadmeta.DrainMemberAccessExclusive,
		},
	})
	if err != nil {
		t.Fatalf("create drain control %q: %v", title, err)
	}
	return control
}

func TestProcessDrainSeparateCompletesAfterItemRootsClose(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(drain before item close) error = %v, want pending", err)
	}
	for _, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	drain = mustGetBead(t, store, drain.ID)
	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain complete): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("drain = %+v, want closed pass", drain)
	}
}

func TestProcessDrainSeparateReleasesExclusiveReservationsOnCompletion(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_member_access", "exclusive"); err != nil {
		t.Fatalf("SetMetadata(exclusive): %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	for _, row := range manifest.Rows {
		member := mustGetBead(t, store, row.MemberID)
		if got := member.Metadata["gc.exclusive_drain_reservation"]; got != drain.ID {
			t.Fatalf("member %s reservation = %q, want %s", row.MemberID, got, drain.ID)
		}
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain complete): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	manifest = mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	for _, row := range manifest.Rows {
		member := mustGetBead(t, store, row.MemberID)
		if got := strings.TrimSpace(member.Metadata["gc.exclusive_drain_reservation"]); got != "" {
			t.Fatalf("member %s reservation = %q, want released", row.MemberID, got)
		}
	}
}

func TestProcessDrainSeparateFailsOnNonPassItemOutcome(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[0].ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close item root pass: %v", err)
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[1].ItemRootID, map[string]string{"gc.outcome": "skipped"}); err != nil {
		t.Fatalf("close item root skipped: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain complete): %v", err)
	}
	if result.Action != "drain-failed" {
		t.Fatalf("Action = %q, want drain-failed", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("drain = status %q outcome %q, want closed/fail", drain.Status, drain.Metadata["gc.outcome"])
	}
	manifest = mustDrainManifest(t, drain)
	if got := manifest.Rows[1].Status; got != "failed" {
		t.Fatalf("skipped row status = %q, want failed", got)
	}
}

func TestProcessDrainExpandingReusesPersistedManifest(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	if err := store.SetMetadata(drain.ID, "gc.drain_state", "expanding"); err != nil {
		t.Fatalf("rewind drain state: %v", err)
	}
	extra, err := store.Create(beads.Bead{Title: "late member", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], extra.ID); err != nil {
		t.Fatalf("track late member: %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain replay): %v", err)
	}
	replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if len(replayed.Rows) != len(manifest.Rows) {
		t.Fatalf("manifest rows after replay = %d, want original %d", len(replayed.Rows), len(manifest.Rows))
	}
	for i := range manifest.Rows {
		if replayed.Rows[i].MemberID != manifest.Rows[i].MemberID {
			t.Fatalf("row %d member = %q, want snapshot member %q", i, replayed.Rows[i].MemberID, manifest.Rows[i].MemberID)
		}
	}
}

func TestProcessDrainReplayUsesManifestWhenMemberWasDeletedBeforeUnitCreation(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_member_access", "exclusive"); err != nil {
		t.Fatalf("SetMetadata(exclusive): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	parentConvoyID := root.Metadata["gc.input_convoy_id"]
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, parentConvoyID, false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) == 0 {
		t.Fatal("seed members = 0, want at least one")
	}
	manifest := buildDrainManifest(drain, parentConvoyID, "drain-item", members)
	missingID := manifest.Rows[0].MemberID
	if err := store.Delete(missingID); err != nil {
		t.Fatalf("Delete(%s): %v", missingID, err)
	}
	if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, map[string]string{"gc.drain_state": "expanding"}); err != nil {
		t.Fatalf("persist manifest: %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain replay): %v", err)
	}
	replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if replayed.Rows[0].UnitConvoyID == "" || replayed.Rows[0].ItemRootID == "" {
		t.Fatalf("row = %+v, want unit/root despite missing member", replayed.Rows[0])
	}
	unit := mustGetBead(t, store, replayed.Rows[0].UnitConvoyID)
	if got := unit.Metadata["gc.drain_member_unresolved"]; got != "true" {
		t.Fatalf("unit metadata = %#v, want unresolved marker", unit.Metadata)
	}
	unitMembers, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, replayed.Rows[0].UnitConvoyID, true)
	if err != nil {
		t.Fatalf("Members(unit): %v", err)
	}
	if len(unitMembers) != 0 {
		t.Fatalf("unit members = %+v, want no invalid track to missing member %s", unitMembers, missingID)
	}
	deps, err := store.DepList(unit.ID, "down")
	if err != nil {
		t.Fatalf("DepList(unit): %v", err)
	}
	for _, dep := range deps {
		if dep.Type == convoycore.TrackingDepType && dep.DependsOnID == missingID {
			t.Fatalf("unit deps = %+v, want no track dependency to missing member %s", deps, missingID)
		}
	}
}

func TestProcessDrainFailsClosedWhenInitialMembershipHasUnresolvedMember(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	parentConvoyID := root.Metadata["gc.input_convoy_id"]
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, parentConvoyID, false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) == 0 {
		t.Fatal("seed members = 0, want at least one")
	}
	missingID := members[0].ID
	if err := store.Delete(missingID); err != nil {
		t.Fatalf("Delete(%s): %v", missingID, err)
	}

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain unresolved): %v", err)
	}
	if result.Action != "drain-unresolved-member" {
		t.Fatalf("Action = %q, want drain-unresolved-member", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("drain = status %q outcome %q, want closed/fail", drain.Status, drain.Metadata["gc.outcome"])
	}
	if got := drain.Metadata["gc.drain_state"]; got != "failed" {
		t.Fatalf("gc.drain_state = %q, want failed", got)
	}
	if got := drain.Metadata["gc.failure_reason"]; got != "unresolved_member" {
		t.Fatalf("gc.failure_reason = %q, want unresolved_member", got)
	}
	if got := drain.Metadata["gc.failure_subject"]; got != missingID {
		t.Fatalf("gc.failure_subject = %q, want %s", got, missingID)
	}
}

func TestProcessDrainReplayReusesClosedItemRootByKey(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	closedRootID := manifest.Rows[0].ItemRootID
	if err := updateMetadataAndClose(beadstest.Graph(store), closedRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close item root: %v", err)
	}
	manifest.Rows[0].ItemRootID = ""
	manifest.Rows[0].Status = "unit-created"
	if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, map[string]string{"gc.drain_state": "expanding"}); err != nil {
		t.Fatalf("persist rewound manifest: %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain replay): %v", err)
	}
	replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if got := replayed.Rows[0].ItemRootID; got != closedRootID {
		t.Fatalf("replayed item root = %q, want closed root %q", got, closedRootID)
	}
	roots, err := store.ListByMetadata(map[string]string{"gc.item_root_key": replayed.Rows[0].ItemRootKey}, 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("ListByMetadata(item root key): %v", err)
	}
	if len(roots) != 1 {
		t.Fatalf("roots for item key = %d, want 1", len(roots))
	}
}

func TestProcessDrainReplayClosesFailedItemRootBeforeRecreate(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	failedRootID := manifest.Rows[0].ItemRootID
	if err := store.SetMetadata(failedRootID, "molecule_failed", "true"); err != nil {
		t.Fatalf("mark failed item root: %v", err)
	}
	manifest.Rows[0].ItemRootID = ""
	manifest.Rows[0].Status = "unit-created"
	if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, map[string]string{"gc.drain_state": "expanding"}); err != nil {
		t.Fatalf("persist rewound manifest: %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain replay): %v", err)
	}
	replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if got := replayed.Rows[0].ItemRootID; got == "" || got == failedRootID {
		t.Fatalf("replayed item root = %q, want replacement distinct from failed %q", got, failedRootID)
	}
	failedRoot := mustGetBead(t, store, failedRootID)
	if failedRoot.Status != "closed" {
		t.Fatalf("failed root status = %q, want closed", failedRoot.Status)
	}
}

func TestProcessDrainReplayConvoyOrderedManifestBlocksOnItemRootNotSourceMember(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain, blocker, dependent := seedReverseOrderedDrainWorkflow(t)
	mustDepAdd(t, store, dependent.ID, blocker.ID, "blocks")
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	parentConvoyID := root.Metadata["gc.input_convoy_id"]
	// Simulate a manifest persisted by a pre-ordering build: rows in convoy
	// order, with the dependent member materializing before its blocker.
	manifest := buildDrainManifest(drain, parentConvoyID, "drain-item",
		[]beads.Bead{mustGetBead(t, store, dependent.ID), mustGetBead(t, store, blocker.ID)})
	if len(manifest.Rows) != 2 || manifest.Rows[0].MemberID != dependent.ID || manifest.Rows[1].MemberID != blocker.ID {
		t.Fatalf("manifest rows = %+v, want convoy order [dependent %s, blocker %s]", manifest.Rows, dependent.ID, blocker.ID)
	}
	if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, map[string]string{"gc.drain_state": "expanding"}); err != nil {
		t.Fatalf("persist manifest: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain replay): %v", err)
	}
	if result.Action != "drain-expanded" {
		t.Fatalf("result = %+v, want drain-expanded", result)
	}

	replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	rowByMember := make(map[string]drainManifestRow, len(replayed.Rows))
	for _, row := range replayed.Rows {
		rowByMember[row.MemberID] = row
	}
	dependentRow := rowByMember[dependent.ID]
	blockerRow := rowByMember[blocker.ID]
	if dependentRow.ItemRootID == "" || blockerRow.ItemRootID == "" {
		t.Fatalf("missing item roots: dependent=%+v blocker=%+v", dependentRow, blockerRow)
	}

	assertHasBlockingDep(t, store, dependentRow.ItemRootID, blockerRow.ItemRootID)
	dependentWork := mustFindDrainItemWorkStep(t, store, dependentRow.ItemRootID)
	assertHasBlockingDep(t, store, dependentWork.ID, blockerRow.ItemRootID)
	assertNoBlockingDep(t, store, dependentRow.ItemRootID, blocker.ID)
	assertNoBlockingDep(t, store, dependentWork.ID, blocker.ID)

	blockerWork := mustFindDrainItemWorkStep(t, store, blockerRow.ItemRootID)
	if !mustReadyContains(t, store, blockerWork.ID) {
		t.Fatalf("blocker item work step %s should be ready", blockerWork.ID)
	}
	if mustReadyContains(t, store, dependentWork.ID) {
		t.Fatalf("dependent item work step %s should not be ready while blocker root %s is open", dependentWork.ID, blockerRow.ItemRootID)
	}
}

func TestProcessDrainCompleteRepairsEmbeddedSourceMemberDeps(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	parentRoot := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, parentRoot.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("members = %d, want 2", len(members))
	}
	firstMember := members[0]
	secondMember := members[1]
	mustDepAdd(t, store, secondMember.ID, firstMember.ID, "blocks")

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	rowByMember := make(map[string]drainManifestRow, len(manifest.Rows))
	for _, row := range manifest.Rows {
		rowByMember[row.MemberID] = row
	}
	firstRow := rowByMember[firstMember.ID]
	secondRow := rowByMember[secondMember.ID]
	secondWork := mustFindDrainItemWorkStep(t, store, secondRow.ItemRootID)
	// Simulate edges embedded by a build that fell back to source members on
	// a convoy-ordered manifest.
	mustDepAdd(t, store, secondRow.ItemRootID, firstMember.ID, "blocks")
	mustDepAdd(t, store, secondWork.ID, firstMember.ID, "blocks")

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(drain complete): %v", err)
	}

	assertNoBlockingDep(t, store, secondRow.ItemRootID, firstMember.ID)
	assertNoBlockingDep(t, store, secondWork.ID, firstMember.ID)
	assertHasBlockingDep(t, store, secondRow.ItemRootID, firstRow.ItemRootID)
	assertHasBlockingDep(t, store, secondWork.ID, firstRow.ItemRootID)
}

func TestProcessDrainSharedRepairsEmbeddedSourceMemberDeps(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain, blocker, dependent := seedReverseOrderedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_context", "shared"); err != nil {
		t.Fatalf("SetMetadata(shared): %v", err)
	}
	mustDepAdd(t, store, dependent.ID, blocker.ID, "blocks")
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	parentConvoyID := root.Metadata["gc.input_convoy_id"]
	// Simulate a manifest persisted by a pre-ordering build: rows in convoy
	// order, with the dependent member materializing before its blocker.
	manifest := buildDrainManifest(mustGetBead(t, store, drain.ID), parentConvoyID, "drain-item",
		[]beads.Bead{mustGetBead(t, store, dependent.ID), mustGetBead(t, store, blocker.ID)})
	if manifest.Context != "shared" {
		t.Fatalf("manifest context = %q, want shared", manifest.Context)
	}
	if len(manifest.Rows) != 2 || manifest.Rows[0].MemberID != dependent.ID || manifest.Rows[1].MemberID != blocker.ID {
		t.Fatalf("manifest rows = %+v, want convoy order [dependent %s, blocker %s]", manifest.Rows, dependent.ID, blocker.ID)
	}
	if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, map[string]string{"gc.drain_state": "expanding"}); err != nil {
		t.Fatalf("persist manifest: %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(shared advance): %v", err)
	}
	replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	dependentRow := replayed.Rows[0]
	if dependentRow.MemberID != dependent.ID || dependentRow.ItemRootID == "" {
		t.Fatalf("row 0 = %+v, want materialized dependent %s", dependentRow, dependent.ID)
	}
	dependentWork := mustFindDrainItemWorkStep(t, store, dependentRow.ItemRootID)
	// Simulate the stall left by a build that embedded the source member: the
	// blocker's item root cannot exist until this row's root closes.
	mustDepAdd(t, store, dependentRow.ItemRootID, blocker.ID, "blocks")
	mustDepAdd(t, store, dependentWork.ID, blocker.ID, "blocks")
	if mustReadyContains(t, store, dependentWork.ID) {
		t.Fatalf("dependent item work step %s should be blocked before repair", dependentWork.ID)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(shared repair): %v", err)
	}

	assertNoBlockingDep(t, store, dependentRow.ItemRootID, blocker.ID)
	assertNoBlockingDep(t, store, dependentWork.ID, blocker.ID)
	if !mustReadyContains(t, store, dependentWork.ID) {
		t.Fatalf("dependent item work step %s should be ready after repair", dependentWork.ID)
	}
}

func TestProcessDrainSharedMaterializesInDependencyOrderAndBlocksOnItemRoot(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain, blocker, dependent := seedReverseOrderedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_context", "shared"); err != nil {
		t.Fatalf("SetMetadata(shared): %v", err)
	}
	mustDepAdd(t, store, dependent.ID, blocker.ID, "blocks")

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(shared first): %v", err)
	}
	if result.Action != "drain-shared-advanced" {
		t.Fatalf("Action = %q, want drain-shared-advanced", result.Action)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	if len(manifest.Rows) != 2 || manifest.Rows[0].MemberID != blocker.ID || manifest.Rows[1].MemberID != dependent.ID {
		t.Fatalf("manifest rows = %+v, want dependency order [blocker %s, dependent %s]", manifest.Rows, blocker.ID, dependent.ID)
	}
	blockerRow := manifest.Rows[0]
	if blockerRow.ItemRootID == "" || manifest.Rows[1].ItemRootID != "" {
		t.Fatalf("rows = %+v, want only blocker item root materialized", manifest.Rows)
	}

	if err := updateMetadataAndClose(beadstest.Graph(store), blockerRow.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close blocker root pass: %v", err)
	}
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(shared second): %v", err)
	}
	manifest = mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	dependentRow := manifest.Rows[1]
	if dependentRow.MemberID != dependent.ID || dependentRow.ItemRootID == "" {
		t.Fatalf("row 1 = %+v, want materialized dependent %s", dependentRow, dependent.ID)
	}

	dependentWork := mustFindDrainItemWorkStep(t, store, dependentRow.ItemRootID)
	assertHasBlockingDep(t, store, dependentRow.ItemRootID, blockerRow.ItemRootID)
	assertHasBlockingDep(t, store, dependentWork.ID, blockerRow.ItemRootID)
	assertNoBlockingDep(t, store, dependentRow.ItemRootID, blocker.ID)
	assertNoBlockingDep(t, store, dependentWork.ID, blocker.ID)
	if !mustReadyContains(t, store, dependentWork.ID) {
		t.Fatalf("dependent item work step %s should be ready once blocker root %s closed", dependentWork.ID, blockerRow.ItemRootID)
	}
}

func TestProcessDrainPassesParentRuntimeVarsToItemFormula(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormulaWithExtra(t, dir)
	store, drain := seedDrainWorkflow(t)
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	if err := store.SetMetadata(root.ID, graphv2.RuntimeVarsMetadataKey, graphv2.RuntimeVarsMetadata(map[string]string{"extra": "provided"})); err != nil {
		t.Fatalf("SetMetadata(runtime vars): %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	itemRoot := mustGetBead(t, store, manifest.Rows[0].ItemRootID)
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List beads: %v", err)
	}
	foundSubstitutedItem := false
	for _, bead := range all {
		if strings.Contains(bead.Title, "provided") {
			foundSubstitutedItem = true
			break
		}
	}
	if !foundSubstitutedItem {
		t.Fatalf("beads = %+v, want an item bead with parent runtime var substituted", all)
	}
	if raw := itemRoot.Metadata[graphv2.RuntimeVarsMetadataKey]; !strings.Contains(raw, "provided") {
		t.Fatalf("item root runtime vars metadata = %q, want inherited var", raw)
	}
}

func TestProcessDrainPropagatesSourceMemberWorkDirToItemWorkflow(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("convoycore.Members: %v", err)
	}
	sourceWorkDir := filepath.Join(t.TempDir(), "source-worktree")
	if err := store.SetMetadata(members[0].ID, beadmeta.LegacyWorkDirMetadataKey, sourceWorkDir); err != nil {
		t.Fatalf("SetMetadata(source legacy work dir): %v", err)
	}
	if err := store.SetMetadata(root.ID, beadmeta.WorkDirMetadataKey, filepath.Join(t.TempDir(), "launcher")); err != nil {
		t.Fatalf("SetMetadata(launcher work dir): %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	var itemRootID string
	for _, row := range manifest.Rows {
		if row.MemberID == members[0].ID {
			itemRootID = row.ItemRootID
			break
		}
	}
	if itemRootID == "" {
		t.Fatalf("manifest rows = %+v, want item root for source member %s", manifest.Rows, members[0].ID)
	}
	itemRoot := mustGetBead(t, store, itemRootID)
	for _, key := range []string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey} {
		if got := itemRoot.Metadata[key]; got != sourceWorkDir {
			t.Fatalf("item root %s = %q, want source member work dir %q", key, got, sourceWorkDir)
		}
	}
	workStep := mustFindDrainItemWorkStep(t, store, itemRootID)
	for _, key := range []string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey} {
		if got := workStep.Metadata[key]; got != sourceWorkDir {
			t.Fatalf("item work step %s = %q, want source member work dir %q", key, got, sourceWorkDir)
		}
	}
}

func TestProcessDrainAppliesItemFormulaDefaultsToRootMetadata(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormulaWithDefault(t, dir)
	store, drain := seedDrainWorkflow(t)

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	drain = mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, drain)
	row := manifest.Rows[0]
	itemRoot := mustGetBead(t, store, row.ItemRootID)
	runtimeVars, err := graphv2.ParseRuntimeVarsMetadata(itemRoot.Metadata[graphv2.RuntimeVarsMetadataKey])
	if err != nil {
		t.Fatalf("ParseRuntimeVarsMetadata: %v", err)
	}
	if got := runtimeVars["mode"]; got != "defaulted" {
		t.Fatalf("runtime vars = %#v, want item formula default mode", runtimeVars)
	}
	unit := mustGetBead(t, store, row.UnitConvoyID)
	wantKey := graphv2.RootKey(unit.ID, "drain-item", map[string]string{
		graphv2.ConvoyIDVar: unit.ID,
		"mode":              "defaulted",
	}, "drain", drain.ID+":"+row.MemberID)
	if got := itemRoot.Metadata["gc.graphv2_root_key"]; got != wantKey {
		t.Fatalf("gc.graphv2_root_key = %q, want %q", got, wantKey)
	}
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List beads: %v", err)
	}
	foundDefaultedItem := false
	for _, bead := range all {
		if strings.Contains(bead.Title, "defaulted") {
			foundDefaultedItem = true
			break
		}
	}
	if !foundDefaultedItem {
		t.Fatalf("beads = %+v, want item formula default substituted", all)
	}
}

func TestEnsureDrainUnitConvoyRepairsExistingTrack(t *testing.T) {
	store := beads.NewMemStore()
	control, err := store.Create(beads.Bead{Title: "drain", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	row := drainManifestRow{
		Index:    0,
		MemberID: member.ID,
		UnitKey:  "drain-unit:test:0:" + member.ID,
	}
	existing, err := store.Create(beads.Bead{
		Title: "existing unit",
		Type:  "convoy",
		Metadata: map[string]string{
			"gc.drain_unit_key": row.UnitKey,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	unit, created, err := ensureDrainUnitConvoy(beadstest.Graph(store), control, parent.ID, 1, row, member, ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("ensureDrainUnitConvoy: %v", err)
	}
	if created || unit.ID != existing.ID {
		t.Fatalf("unit=%+v created=%v, want existing %s without create", unit, created, existing.ID)
	}
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, existing.ID, true)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) != 1 || members[0].ID != member.ID {
		t.Fatalf("members = %+v, want repaired member %s", members, member.ID)
	}
}

type recordingDrainUnitStore struct {
	beads.Store
	listMetadataOpts [][]beads.QueryOpt
}

func (s *recordingDrainUnitStore) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	s.listMetadataOpts = append(s.listMetadataOpts, opts)
	return s.Store.ListByMetadata(filters, limit, opts...)
}

type createObservingStore struct {
	beads.Store
	onCreate func(beads.Bead)
}

func (s *createObservingStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.Store.Create(b)
	if err == nil && s.onCreate != nil {
		s.onCreate(created)
	}
	return created, err
}

func beadNeedsContains(needs []string, id string) bool {
	for _, need := range needs {
		if need == id || need == "blocks:"+id {
			return true
		}
	}
	return false
}

func TestEnsureDrainUnitConvoyLooksAcrossBothTiers(t *testing.T) {
	store := &recordingDrainUnitStore{Store: beads.NewMemStore()}
	control, err := store.Create(beads.Bead{Title: "drain", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	row := drainManifestRow{
		Index:    0,
		MemberID: member.ID,
		UnitKey:  "drain-unit:test:0:" + member.ID,
	}

	if _, _, err := ensureDrainUnitConvoy(beadstest.Graph(store), control, parent.ID, 1, row, member, ProcessOptions{Work: beadstest.Work(store)}); err != nil {
		t.Fatalf("ensureDrainUnitConvoy: %v", err)
	}
	if len(store.listMetadataOpts) == 0 {
		t.Fatal("ListByMetadata was not called")
	}
	if got := beads.TierModeFromOpts(store.listMetadataOpts[0]); got != beads.TierBoth {
		t.Fatalf("ListByMetadata tier = %v, want TierBoth", got)
	}
}

func TestProcessDrainExclusiveFailsClosedForInvalidItemFormula(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeLegacyDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_member_access", "exclusive"); err != nil {
		t.Fatalf("SetMetadata(exclusive): %v", err)
	}
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(non-graph item formula): %v", err)
	}
	if result.Action != "drain-failed" {
		t.Fatalf("Action = %q, want drain-failed", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("drain = status %q outcome %q, want closed/fail", drain.Status, drain.Metadata["gc.outcome"])
	}
	if got := drain.Metadata["gc.failure_reason"]; got != "invalid_drain_item_formula" {
		t.Fatalf("gc.failure_reason = %q, want invalid_drain_item_formula", got)
	}
	manifest := mustDrainManifest(t, drain)
	for _, row := range manifest.Rows {
		if row.Status != "failed" || row.Failure != "invalid_drain_item_formula" {
			t.Fatalf("row = %+v, want failed invalid item formula", row)
		}
	}
	for _, member := range members {
		after := mustGetBead(t, store, member.ID)
		if got := strings.TrimSpace(after.Metadata["gc.exclusive_drain_reservation"]); got != "" {
			t.Fatalf("member %s reservation = %q, want released", member.ID, got)
		}
	}
}

// TestProcessDrainSharedFailsClosedForOneShotItemRoute: a shared drain stamps
// every executable item step with its shared continuation group, and a
// one-shot pool cannot honor "same session" (ga-sj2h8f.1). Routing the item
// through the real graph binding must close the drain as a hard failure with
// its own coded reason and the offending step as subject, not the generic
// invalid_drain_item_formula, so an operator can tell the two apart.
func TestProcessDrainSharedFailsClosedForOneShotItemRoute(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_context", "shared"); err != nil {
		t.Fatalf("SetMetadata(shared): %v", err)
	}
	prepare := func(recipe *formula.Recipe, _ beads.Bead) error {
		for i := range recipe.Steps {
			step := &recipe.Steps[i]
			if !isSharedDrainExecutableStep(step) {
				continue
			}
			if err := graphroute.ApplyGraphRouteBinding(step, graphroute.GraphRouteBinding{
				QualifiedName:     "worker",
				MetadataOnly:      true,
				ContinuationGroup: step.Metadata[beadmeta.ContinuationGroupMetadataKey],
				IndependentSteps:  true,
			}); err != nil {
				return err
			}
		}
		return nil
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{
		Work:               beadstest.Work(store),
		FormulaSearchPaths: []string{dir},
		PrepareRecipe:      prepare,
	})
	if err != nil {
		t.Fatalf("ProcessControl(one-shot shared drain): %v", err)
	}
	if result.Action != "drain-failed" {
		t.Fatalf("Action = %q, want drain-failed", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "fail" || drain.Metadata["gc.failure_class"] != "hard" {
		t.Fatalf("drain = status %q outcome %q class %q, want closed/fail/hard", drain.Status, drain.Metadata["gc.outcome"], drain.Metadata["gc.failure_class"])
	}
	const wantReason = "drain_item_one_shot_continuation_group"
	if got := drain.Metadata["gc.failure_reason"]; got != wantReason {
		t.Fatalf("gc.failure_reason = %q, want %q", got, wantReason)
	}
	if got := drain.Metadata["gc.failure_subject"]; !strings.HasSuffix(got, "work") {
		t.Fatalf("gc.failure_subject = %q, want the offending item step (…work)", got)
	}
	for _, row := range mustDrainManifest(t, drain).Rows {
		if row.Status != "failed" || row.Failure != wantReason {
			t.Fatalf("row = %+v, want failed with %s", row, wantReason)
		}
	}
}

func TestIsSharedDrainExecutableStepExcludesControlAndTopologyKinds(t *testing.T) {
	t.Parallel()
	excluded := append(append([]string{}, beadmeta.ControlKinds...), beadmeta.WorkflowTopologyKinds...)
	for _, kind := range excluded {
		step := &formula.RecipeStep{Metadata: map[string]string{beadmeta.KindMetadataKey: kind}}
		if isSharedDrainExecutableStep(step) {
			t.Errorf("isSharedDrainExecutableStep(kind=%q) = true, want false", kind)
		}
		padded := &formula.RecipeStep{Metadata: map[string]string{beadmeta.KindMetadataKey: " " + kind + " "}}
		if isSharedDrainExecutableStep(padded) {
			t.Errorf("isSharedDrainExecutableStep(kind=%q padded) = true, want false", kind)
		}
	}
	if isSharedDrainExecutableStep(nil) {
		t.Error("isSharedDrainExecutableStep(nil) = true, want false")
	}
	for _, step := range []*formula.RecipeStep{
		{},
		{Metadata: map[string]string{}},
		{Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindTask}},
	} {
		if !isSharedDrainExecutableStep(step) {
			t.Errorf("isSharedDrainExecutableStep(%+v) = false, want true", step)
		}
	}
}

func TestStampDrainItemRecipeSharedSkipsControlStep(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	content := `
formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[[steps]]
id = "work"
title = "Work {{convoy_id}}"

[steps.on_complete]
for_each = "output.voters"
bond = "mol-voter"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	recipe, err := formula.CompileWithoutRuntimeVarValidation(context.Background(), "drain-item", []string{dir}, map[string]string{graphv2.ConvoyIDVar: "unit-1"})
	if err != nil {
		t.Fatalf("CompileWithoutRuntimeVarValidation: %v", err)
	}
	control := beads.Bead{ID: "drain-1", Metadata: map[string]string{
		beadmeta.KindMetadataKey:         beadmeta.KindDrain,
		beadmeta.DrainContextMetadataKey: beadmeta.DrainContextShared,
	}}
	unit := beads.Bead{ID: "unit-1"}
	member := beads.Bead{ID: "member-1"}
	row := &drainManifestRow{Index: 0, ItemRootKey: "item-key-1"}
	stampDrainItemRecipe(recipe, control, unit, member, 1, row, "drain-item", nil)

	stepsByKind := make(map[string]*formula.RecipeStep)
	var workStep *formula.RecipeStep
	for i := range recipe.Steps {
		step := &recipe.Steps[i]
		if kind := step.Metadata[beadmeta.KindMetadataKey]; kind != "" {
			stepsByKind[kind] = step
		}
		if strings.HasSuffix(step.ID, ".work") || step.ID == "work" {
			workStep = step
		}
	}
	for _, kind := range []string{beadmeta.KindFanout} {
		step, ok := stepsByKind[kind]
		if !ok {
			t.Fatalf("compiled recipe has no %s step; steps=%+v", kind, recipe.Steps)
		}
		if got := step.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "" {
			t.Errorf("%s step gc.continuation_group = %q, want unset", kind, got)
		}
		if got := step.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "" {
			t.Errorf("%s step gc.session_affinity = %q, want unset", kind, got)
		}
	}
	if workStep == nil {
		t.Fatalf("compiled recipe has no work step; steps=%+v", recipe.Steps)
	}
	if got, want := workStep.Metadata[beadmeta.ContinuationGroupMetadataKey], "drain:drain-1"; got != want {
		t.Errorf("work step gc.continuation_group = %q, want %q", got, want)
	}
	if got, want := workStep.Metadata[beadmeta.SessionAffinityMetadataKey], "require"; got != want {
		t.Errorf("work step gc.session_affinity = %q, want %q", got, want)
	}
}

func seedDrainWorkflow(t *testing.T) (*beads.MemStore, beads.Bead) {
	t.Helper()
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Create(beads.Bead{Title: "first", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(beads.Bead{Title: "second", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range []beads.Bead{first, second} {
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, parent.ID, member.ID); err != nil {
			t.Fatal(err)
		}
	}
	root, err := store.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.input_convoy_id":  parent.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain, err := store.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.root_bead_id":        root.ID,
			"gc.drain_context":       "separate",
			"gc.drain_formula":       "drain-item",
			"gc.drain_member_access": "read",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, drain
}

func seedReverseOrderedDrainWorkflow(t *testing.T) (*beads.MemStore, beads.Bead, beads.Bead, beads.Bead) {
	t.Helper()
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := store.Create(beads.Bead{Title: "blocker", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	dependent, err := store.Create(beads.Bead{Title: "dependent", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range []beads.Bead{dependent, blocker} {
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, parent.ID, member.ID); err != nil {
			t.Fatal(err)
		}
	}
	root, err := store.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.input_convoy_id":  parent.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain, err := store.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.root_bead_id":        root.ID,
			"gc.drain_context":       "separate",
			"gc.drain_formula":       "drain-item",
			"gc.drain_member_access": "read",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, drain, blocker, dependent
}

func writeDrainItemFormula(t *testing.T, dir string) {
	t.Helper()
	content := `
formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[[steps]]
id = "work"
title = "Work {{convoy_id}}"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
}

func writeDrainItemFormulaWithExtra(t *testing.T, dir string) {
	t.Helper()
	content := `
formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[vars]
[vars.extra]
required = true

[[steps]]
id = "work"
title = "Work {{convoy_id}} {{extra}}"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
}

func writeDrainItemFormulaWithDefault(t *testing.T, dir string) {
	t.Helper()
	content := `
formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[vars]
[vars.mode]
default = "defaulted"

[[steps]]
id = "work"
title = "Work {{convoy_id}} {{mode}}"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
}

func writeLegacyDrainItemFormula(t *testing.T, dir string) {
	t.Helper()
	content := `
formula = "drain-item"
version = 1
type = "workflow"

[[steps]]
id = "work"
title = "Legacy work"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
}

func mustDrainManifest(t *testing.T, bead beads.Bead) drainManifest {
	t.Helper()
	var manifest drainManifest
	if err := json.Unmarshal([]byte(bead.Metadata[drainManifestMetadataKey]), &manifest); err != nil {
		t.Fatalf("parse drain manifest: %v", err)
	}
	return manifest
}

func assertFormulaStepMetadata(t *testing.T, store beads.Store, rootID, key, want string) {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List beads: %v", err)
	}
	for _, bead := range all {
		if bead.ParentID != rootID && bead.Metadata["gc.root_bead_id"] != rootID {
			continue
		}
		if got := bead.Metadata[key]; got == want {
			return
		}
	}
	t.Fatalf("no child of %s has metadata %s=%q; beads=%+v", rootID, key, want, all)
}

// TestProcessDrainTerminalCloseReconcilesEnclosingScope pins the
// fanout/retry/ralph parity fix: when a scoped drain control reaches a
// terminal close and it was the scope's last open member, the drain must
// reconcile its enclosing scope (closing the body) instead of relying on
// another control's close-time backstop.
func TestProcessDrainTerminalCloseReconcilesEnclosingScope(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "empty parent", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.input_convoy_id":  parent.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := store.Create(beads.Bead{
		Title: "scope body",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":         "scope",
			"gc.scope_role":   "body",
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.iter",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drain, err := store.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.root_bead_id":        root.ID,
			"gc.scope_ref":           "demo.iter",
			"gc.scope_role":          "control",
			"gc.drain_context":       "separate",
			"gc.drain_formula":       "drain-item",
			"gc.drain_member_access": "read",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(scoped empty drain): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	drain = mustGetBead(t, store, drain.ID)
	if drain.Status != "closed" || drain.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("drain = status %q outcome %q, want closed/pass", drain.Status, drain.Metadata["gc.outcome"])
	}
	body = mustGetBead(t, store, body.ID)
	if body.Status != "closed" {
		t.Fatalf("scope body status = %q, want closed (drain terminal close must reconcile the scope)", body.Status)
	}
	if got := body.Metadata["gc.outcome"]; got != "pass" {
		t.Fatalf("scope body gc.outcome = %q, want pass", got)
	}
}

// TestProcessDrainFailureCloseAbortsEnclosingScope pins the fail half of the
// scope-reconcile parity: a scoped drain that fail-closes (limit exceeded)
// must abort its enclosing scope like any failed scope member — body closed
// with outcome fail — rather than leaving the scope to a backstop.
func TestProcessDrainFailureCloseAbortsEnclosingScope(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	rootID := drain.Metadata["gc.root_bead_id"]
	body, err := store.Create(beads.Bead{
		Title: "scope body",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":         "scope",
			"gc.scope_role":   "body",
			"gc.root_bead_id": rootID,
			"gc.step_ref":     "demo.iter",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"gc.scope_ref":       "demo.iter",
		"gc.scope_role":      "control",
		"gc.drain_max_units": "1",
	} {
		if err := store.SetMetadata(drain.ID, k, v); err != nil {
			t.Fatalf("SetMetadata(%s): %v", k, err)
		}
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(scoped limit exceeded): %v", err)
	}
	if result.Action != "drain-limit-exceeded" {
		t.Fatalf("Action = %q, want drain-limit-exceeded", result.Action)
	}
	body = mustGetBead(t, store, body.ID)
	if body.Status != "closed" {
		t.Fatalf("scope body status = %q, want closed (failed scoped drain must abort the scope)", body.Status)
	}
	if got := body.Metadata["gc.outcome"]; got != "fail" {
		t.Fatalf("scope body gc.outcome = %q, want fail", got)
	}
}

// TestProcessDrainFailsWhenBlockingPredecessorFailed pins the drain's
// failed-predecessor gate. A `needs` edge is ordering-only — it is satisfied by
// the predecessor's close whatever gc.outcome it carries — so a validation step
// that closed gc.outcome=fail still lets the drain become ready. A drain mints
// side-effectful work with no agent deciding to (exclusive member
// reservations, unit convoys, item workflow roots), so it must not expand under
// a failed predecessor. It closes failed instead, naming that predecessor, so
// every reader of its outcome (the steps after it, a drain chained behind it,
// workflow-finalize) sees the failure, and the step that needs it still
// becomes ready so the run reaches its failure summary and finalizer.
func TestProcessDrainFailsWhenBlockingPredecessorFailed(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	fx := seedDrainBehindPredecessor(t, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_reason": "context_validation_failed",
	})

	result, err := ProcessControl(beadstest.Graph(fx.store), mustGetBead(t, fx.store, fx.drain.ID), ProcessOptions{Work: beadstest.Work(fx.store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(drain behind failed predecessor): %v", err)
	}
	if result.Action != drainPredecessorFailedAction || result.Created != 0 {
		t.Fatalf("result = %+v, want %s with nothing created", result, drainPredecessorFailedAction)
	}
	minted, err := fx.store.ListByMetadata(map[string]string{"gc.drain_control_id": fx.drain.ID}, 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("ListByMetadata(gc.drain_control_id): %v", err)
	}
	if len(minted) != 0 {
		t.Fatalf("drain minted %d unit convoys/item roots under a failed predecessor: %+v", len(minted), minted)
	}
	for _, memberID := range fx.memberIDs {
		member := mustGetBead(t, fx.store, memberID)
		if got := member.Metadata["gc.exclusive_drain_reservation"]; got != "" {
			t.Fatalf("member %s reservation = %q, want none", memberID, got)
		}
	}
	drain := mustGetBead(t, fx.store, fx.drain.ID)
	if drain.Status != "closed" {
		t.Fatalf("drain status = %q, want closed", drain.Status)
	}
	for key, want := range map[string]string{
		"gc.outcome":         "fail",
		"gc.failure_class":   "hard",
		"gc.failure_reason":  "predecessor_failed",
		"gc.failure_subject": fx.predecessor.ID,
		"gc.drain_state":     "failed",
		"close_reason":       drainPredecessorFailedCloseReason,
	} {
		if got := drain.Metadata[key]; got != want {
			t.Errorf("drain %s = %q, want %q", key, got, want)
		}
	}
	if got := drain.Metadata[drainManifestMetadataKey]; got != "" {
		t.Fatalf("drain manifest = %q, want none (the drain never expanded)", got)
	}
	ready, err := fx.store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if !slices.ContainsFunc(ready, func(b beads.Bead) bool { return b.ID == fx.downstream.ID }) {
		t.Fatalf("downstream step %s not ready after the drain failed; ready = %+v", fx.downstream.ID, ready)
	}
}

// TestProcessDrainBehindFailedPredecessorAbortsEnclosingScope pins that the
// failed-predecessor close is an ordinary failed drain close for the drain's
// scope too: like any failed scoped drain
// (TestProcessDrainFailureCloseAbortsEnclosingScope), it aborts the enclosing
// scope instead of letting the scope settle around a drain that never ran.
func TestProcessDrainBehindFailedPredecessorAbortsEnclosingScope(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	fx := seedDrainBehindPredecessor(t, map[string]string{"gc.outcome": "fail"})
	body, err := fx.store.Create(beads.Bead{
		Title: "scope body",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":         "scope",
			"gc.scope_role":   "body",
			"gc.root_bead_id": fx.drain.Metadata["gc.root_bead_id"],
			"gc.step_ref":     "demo.iter",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"gc.scope_ref":  "demo.iter",
		"gc.scope_role": "control",
	} {
		if err := fx.store.SetMetadata(fx.drain.ID, k, v); err != nil {
			t.Fatalf("SetMetadata(%s): %v", k, err)
		}
	}

	result, err := ProcessControl(beadstest.Graph(fx.store), mustGetBead(t, fx.store, fx.drain.ID), ProcessOptions{Work: beadstest.Work(fx.store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(scoped drain behind failed predecessor): %v", err)
	}
	if result.Action != drainPredecessorFailedAction {
		t.Fatalf("Action = %q, want %s", result.Action, drainPredecessorFailedAction)
	}
	for _, id := range []string{fx.drain.ID, body.ID} {
		if b := mustGetBead(t, fx.store, id); b.Status != "closed" || b.Metadata["gc.outcome"] != "fail" {
			t.Fatalf("%s (%s) = %s/%q, want closed/fail (a failed scoped drain aborts its scope)", b.Title, id, b.Status, b.Metadata["gc.outcome"])
		}
	}
}

// TestProcessDrainExpandsWhenBlockingPredecessorSucceeded is the gate's
// positive control: a predecessor that closed pass, or closed with no
// gc.outcome at all, leaves expansion exactly as before.
func TestProcessDrainExpandsWhenBlockingPredecessorSucceeded(t *testing.T) {
	for name, metadata := range map[string]map[string]string{
		"pass":       {"gc.outcome": "pass"},
		"no-outcome": nil,
	} {
		t.Run(name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			fx := seedDrainBehindPredecessor(t, metadata)

			result, err := ProcessControl(beadstest.Graph(fx.store), mustGetBead(t, fx.store, fx.drain.ID), ProcessOptions{Work: beadstest.Work(fx.store), FormulaSearchPaths: []string{dir}})
			if err != nil {
				t.Fatalf("ProcessControl(drain behind passed predecessor): %v", err)
			}
			if result.Action != "drain-expanded" || result.Created != 4 {
				t.Fatalf("result = %+v, want drain-expanded with two units and two roots", result)
			}
			for _, memberID := range fx.memberIDs {
				member := mustGetBead(t, fx.store, memberID)
				if got := member.Metadata["gc.exclusive_drain_reservation"]; got != fx.drain.ID {
					t.Fatalf("member %s reservation = %q, want %s", memberID, got, fx.drain.ID)
				}
			}
		})
	}
}

// TestDrainBehindFailedPredecessorFinalizesRunFailed drives the failed-
// predecessor gate through the real finalizer, in the two shapes where the
// failure reaches workflow-finalize only through the drain's own outcome: the
// drain as the run's sink (validate -> drain, the user guide's prepare-convoy
// -> implement), and a drain chained behind another drain (validate -> drain
// -> drain). The validation step failed, so neither drain may expand, each
// closes failed naming the bead it waited on, and the run finalizes fail with
// its source work item left open and stamped with the failure — not pass,
// with the source closed as done and no work done.
func TestDrainBehindFailedPredecessorFinalizesRunFailed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		chained bool
	}{
		{name: "drain is the sink"},
		{name: "drain chained behind a drain", chained: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			store, first := seedDrainWorkflow(t)
			opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
			rootID := first.Metadata["gc.root_bead_id"]
			root := mustGetBead(t, store, rootID)
			members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], false)
			if err != nil {
				t.Fatalf("Members: %v", err)
			}
			source := mustCreateWorkflowBead(t, store, beads.Bead{Title: "work item", Type: "task"})
			if err := store.SetMetadata(rootID, "gc.source_bead_id", source.ID); err != nil {
				t.Fatalf("SetMetadata(gc.source_bead_id): %v", err)
			}
			if err := store.SetMetadata(first.ID, "gc.drain_member_access", "exclusive"); err != nil {
				t.Fatalf("SetMetadata(exclusive): %v", err)
			}
			validate := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "validate",
				Type:  "task",
				Metadata: map[string]string{
					"gc.root_bead_id": rootID,
					"gc.step_ref":     "implement.prepare",
				},
			})
			mustDepAdd(t, store, first.ID, validate.ID, "blocks")
			drains := []beads.Bead{first}
			if tc.chained {
				second := mustCreateWorkflowBead(t, store, beads.Bead{
					Title: "second drain",
					Type:  "task",
					Metadata: map[string]string{
						"gc.kind":                "drain",
						"gc.root_bead_id":        rootID,
						"gc.drain_context":       "separate",
						"gc.drain_formula":       "drain-item",
						"gc.drain_member_access": "exclusive",
					},
				})
				mustDepAdd(t, store, second.ID, first.ID, "blocks")
				drains = append(drains, second)
			}
			sink := drains[len(drains)-1]
			finalizer := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "Finalize workflow",
				Type:  "task",
				Metadata: map[string]string{
					"gc.kind":         "workflow-finalize",
					"gc.root_bead_id": rootID,
				},
			})
			mustDepAdd(t, store, finalizer.ID, sink.ID, "blocks")
			mustDepAdd(t, store, rootID, finalizer.ID, "blocks")
			if err := updateMetadataAndClose(beadstest.Graph(store), validate.ID, map[string]string{
				"gc.outcome":        "fail",
				"gc.failure_reason": "context_validation_failed",
			}); err != nil {
				t.Fatalf("close validate: %v", err)
			}

			// Each drain runs once it is ready, in dependency order, as the
			// control dispatcher runs them.
			waitedOn := validate.ID
			for _, drain := range drains {
				result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
				if err != nil {
					t.Fatalf("ProcessControl(drain %s): %v", drain.Title, err)
				}
				if result.Action != drainPredecessorFailedAction || result.Created != 0 {
					t.Fatalf("drain %s result = %+v, want %s with nothing created", drain.Title, result, drainPredecessorFailedAction)
				}
				minted, err := store.ListByMetadata(map[string]string{"gc.drain_control_id": drain.ID}, 0, beads.IncludeClosed)
				if err != nil {
					t.Fatalf("ListByMetadata(gc.drain_control_id): %v", err)
				}
				if len(minted) != 0 {
					t.Fatalf("drain %s minted %d unit convoys/item roots under a failed predecessor: %+v", drain.Title, len(minted), minted)
				}
				closed := mustGetBead(t, store, drain.ID)
				if closed.Status != "closed" {
					t.Fatalf("drain %s status = %q, want closed", drain.Title, closed.Status)
				}
				for key, want := range map[string]string{
					"gc.outcome":         "fail",
					"gc.failure_reason":  "predecessor_failed",
					"gc.failure_subject": waitedOn,
				} {
					if got := closed.Metadata[key]; got != want {
						t.Errorf("drain %s %s = %q, want %q", drain.Title, key, got, want)
					}
				}
				waitedOn = drain.ID
			}
			for _, member := range members {
				if got := mustGetBead(t, store, member.ID).Metadata["gc.exclusive_drain_reservation"]; got != "" {
					t.Errorf("member %s reservation = %q, want none", member.ID, got)
				}
			}

			result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, finalizer.ID), opts)
			if err != nil {
				t.Fatalf("ProcessControl(workflow-finalize): %v", err)
			}
			if result.Action != "workflow-fail" {
				t.Errorf("workflow-finalize action = %q, want workflow-fail", result.Action)
			}
			root = mustGetBead(t, store, rootID)
			if root.Status != "closed" || root.Metadata["gc.outcome"] != "fail" {
				t.Errorf("root = status %q outcome %q, want closed/fail", root.Status, root.Metadata["gc.outcome"])
			}
			source = mustGetBead(t, store, source.ID)
			if source.Status != "open" {
				t.Errorf("source work item status = %q (outcome %q), want open: a failed run never closes its source as done", source.Status, source.Metadata["gc.outcome"])
			}
			for key, want := range map[string]string{
				"gc.failure_reason":  "predecessor_failed",
				"gc.failure_class":   "hard",
				"gc.failure_subject": sink.ID,
			} {
				if got := source.Metadata[key]; got != want {
					t.Errorf("source %s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

type drainBehindPredecessorFixture struct {
	store       *beads.MemStore
	predecessor beads.Bead
	drain       beads.Bead
	downstream  beads.Bead
	memberIDs   []string
}

// seedDrainBehindPredecessor builds the stock implement shape: a closed
// predecessor step (closed with predecessorMetadata) blocks an exclusive
// separate drain that tracks its root, and a downstream step needs the drain.
func seedDrainBehindPredecessor(t *testing.T, predecessorMetadata map[string]string) drainBehindPredecessorFixture {
	t.Helper()
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, "gc.drain_member_access", "exclusive"); err != nil {
		t.Fatalf("SetMetadata(exclusive): %v", err)
	}
	rootID := drain.Metadata["gc.root_bead_id"]
	root := mustGetBead(t, store, rootID)
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata["gc.input_convoy_id"], false)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberIDs = append(memberIDs, member.ID)
	}
	predecessor, err := store.Create(beads.Bead{
		Title: "validate",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": rootID,
			"gc.step_ref":     "implement.prepare",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	downstream, err := store.Create(beads.Bead{
		Title: "wait for drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": rootID,
			"gc.step_ref":     "implement.wait-for-drain",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DepAdd(drain.ID, predecessor.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd(drain blocks on predecessor): %v", err)
	}
	if err := store.DepAdd(drain.ID, rootID, "tracks"); err != nil {
		t.Fatalf("DepAdd(drain tracks root): %v", err)
	}
	if err := store.DepAdd(downstream.ID, drain.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd(downstream blocks on drain): %v", err)
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), predecessor.ID, predecessorMetadata); err != nil {
		t.Fatalf("close predecessor: %v", err)
	}
	return drainBehindPredecessorFixture{
		store:       store,
		predecessor: mustGetBead(t, store, predecessor.ID),
		drain:       mustGetBead(t, store, drain.ID),
		downstream:  downstream,
		memberIDs:   memberIDs,
	}
}

func mustFindDrainItemWorkStep(t *testing.T, store beads.Store, rootID string) beads.Bead {
	t.Helper()
	all, err := beads.DirectMembers(store, rootID)
	if err != nil {
		t.Fatalf("beads.DirectMembers(%s): %v", rootID, err)
	}
	for _, bead := range all {
		if bead.ID != rootID && strings.HasPrefix(bead.Title, "Work ") {
			return bead
		}
	}
	t.Fatalf("no drain item work step found under %s; beads=%+v", rootID, all)
	return beads.Bead{}
}

func assertHasBlockingDep(t *testing.T, store beads.Store, issueID, dependsOnID string) {
	t.Helper()
	deps, err := store.DepList(issueID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", issueID, err)
	}
	for _, dep := range deps {
		if dep.Type == "blocks" && dep.DependsOnID == dependsOnID {
			return
		}
	}
	t.Fatalf("dependencies for %s = %+v, want blocks dependency on %s", issueID, deps, dependsOnID)
}

func assertNoBlockingDep(t *testing.T, store beads.Store, issueID, dependsOnID string) {
	t.Helper()
	deps, err := store.DepList(issueID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", issueID, err)
	}
	for _, dep := range deps {
		if beads.IsReadyBlockingDependencyType(dep.Type) && dep.DependsOnID == dependsOnID {
			t.Fatalf("dependencies for %s = %+v, want no blocking dependency on %s", issueID, deps, dependsOnID)
		}
	}
}

// seedSplitClassDrainWorkflow builds the drain fixture a converged split city
// actually has: the graph.v2 input convoy and its work members in the WORK
// store, the workflow root and the drain control in the graph binding.
//
// carryConvoyCopy models what a city migrated under the PREVIOUS classification
// has on disk. Synthetic convoys used to be graph class, so `gc storage migrate`
// copied the convoy ROW into the binding — but importInfraSnapshot re-adds only
// the dep edges whose BOTH endpoints are infra, so the copy carries none of its
// tracks edges to the work members. Synthetic convoys are work class now, so a
// migration run today leaves no such copy; the copies already written are why
// the shape still has to be covered. The two stores mint from disjoint id
// ranges, the way two real bead databases with different prefixes do.
func seedSplitClassDrainWorkflow(t *testing.T, carryConvoyCopy bool) (work *beads.MemStore, graph *beads.MemStore, drain beads.Bead, memberIDs []string) {
	t.Helper()
	work = beads.NewMemStore()
	newGraph := func(carried []beads.Bead) beads.Store {
		graph = beads.NewMemStoreFrom(1000, carried, nil)
		return graph
	}
	drain, memberIDs = seedSplitClassDrainWorkflowIn(t, work, carryConvoyCopy, newGraph)
	return work, graph, drain, memberIDs
}

// seedSplitClassDrainWorkflowIn is seedSplitClassDrainWorkflow over stores the
// caller chooses: work holds the input convoy and its two members, and
// newGraph builds the graph store (given the beads to carry into it) that holds
// the workflow root and the drain control.
func seedSplitClassDrainWorkflowIn(t *testing.T, work beads.Store, carryConvoyCopy bool, newGraph func(carried []beads.Bead) beads.Store) (drain beads.Bead, memberIDs []string) {
	t.Helper()
	parent, err := work.Create(beads.Bead{
		Title:    "input convoy",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"},
	})
	if err != nil {
		t.Fatalf("create input convoy: %v", err)
	}
	for _, title := range []string{"first", "second"} {
		member, err := work.Create(beads.Bead{Title: title, Type: "task"})
		if err != nil {
			t.Fatalf("create member %s: %v", title, err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(work)}, parent.ID, member.ID); err != nil {
			t.Fatalf("track member %s: %v", title, err)
		}
		memberIDs = append(memberIDs, member.ID)
	}

	var carried []beads.Bead
	if carryConvoyCopy {
		carried = append(carried, parent)
	}
	graph := newGraph(carried)

	root, err := graph.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.input_convoy_id":  parent.ID,
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	drain, err = graph.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.root_bead_id":        root.ID,
			"gc.drain_context":       "separate",
			"gc.drain_formula":       "drain-item",
			"gc.drain_member_access": "read",
		},
	})
	if err != nil {
		t.Fatalf("create drain control: %v", err)
	}
	return drain, memberIDs
}

// TestProcessDrainRefusesAWorkLegTheTailDisagreesWith pins that a drain
// refuses options whose Work and member tail name different stores. Part of
// the drain reads Work and part reads the tail (or the graph store, with no
// tail), so a disagreement mints unit convoys in one store and reloads them
// from another: the first pass expands and the resume pass quarantines on a
// missing convoy. The refusal is loud and comes before any write.
func TestProcessDrainRefusesAWorkLegTheTailDisagreesWith(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts func(work beads.Store) ProcessOptions
		want error
	}{
		{
			name: "no work store",
			opts: func(beads.Store) ProcessOptions {
				return ProcessOptions{MemberTail: true}
			},
			want: errDispatchNoWorkStore,
		},
		{
			// Without a tail the mismatch check would refuse a zero Work too;
			// this case pins that the zero-Work guard answers first.
			name: "no tail and no work store",
			opts: func(beads.Store) ProcessOptions {
				return ProcessOptions{}
			},
			want: errDispatchNoWorkStore,
		},
		{
			name: "no tail and a work store that is not the graph store",
			opts: func(work beads.Store) ProcessOptions {
				return ProcessOptions{Work: beadstest.Work(work)}
			},
			want: errDrainWorkLegMismatch,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			work, graph, drain, _ := seedSplitClassDrainWorkflow(t, false)
			opts := tc.opts(work)
			opts.FormulaSearchPaths = []string{dir}

			_, err := ProcessControl(beadstest.Graph(graph), drain, opts)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ProcessControl = %v, want %v", err, tc.want)
			}
			if got := mustGetBead(t, graph, drain.ID); got.Metadata[beadmeta.DrainStateMetadataKey] != "" {
				t.Fatalf("gc.drain_state = %q after a refused drain, want it unwritten", got.Metadata[beadmeta.DrainStateMetadataKey])
			}
		})
	}
}

// TestRequiredArtifactSourceReadRefusesATailWithNoWorkStore pins the retry
// lanes' half of errDispatchNoWorkStore: with a member tail the required
// artifact source resolves over the drain's residency frame, whose work leg is
// Work, so a zero Work fails loudly, as a hard error, instead of probing a nil
// leg.
func TestRequiredArtifactSourceReadRefusesATailWithNoWorkStore(t *testing.T) {
	work, graph, _, memberIDs := seedSplitClassDrainWorkflow(t, false)
	root := beads.Bead{ID: "gc-root", Metadata: map[string]string{beadmeta.SourceBeadIDMetadataKey: memberIDs[0]}}

	_, _, err := resolveRequiredArtifactSourceBead(beadstest.Graph(graph), root, memberIDs[0], true, ProcessOptions{
		MemberTail: true,
	})
	if !errors.Is(err, errDispatchNoWorkStore) {
		t.Fatalf("resolveRequiredArtifactSourceBead = %v, want %v", err, errDispatchNoWorkStore)
	}
	// A wiring fault never clears on its own: it must fail the control, not
	// retry it forever as a store blip.
	if errors.Is(err, errTransientControllerBoundary) || IsTransientControllerError(err) {
		t.Fatalf("resolveRequiredArtifactSourceBead = %v, classified transient; want a hard failure", err)
	}
	if _, found, err := resolveRequiredArtifactSourceBead(beadstest.Graph(graph), root, memberIDs[0], true, ProcessOptions{
		Work:       beadstest.Work(work),
		MemberTail: true,
	}); err != nil || !found {
		t.Fatalf("resolveRequiredArtifactSourceBead with Work = found %v, %v; want the work-store source", found, err)
	}
}

// TestDrainReadsConvoyMembershipAcrossTheClassBoundary pins the head of the
// membership lookup, which the member tail does not reach.
//
// The member tail resolves member BEADS. The convoy's own membership — its legacy
// children and its tracks edges — is read from one store, and reading it from
// the store the drain runs in is what loses the convoy: a store that never saw
// the convoy answers both reads empty instead of erroring, which is
// indistinguishable from a genuinely empty convoy.
//
// Both shapes are covered because the naive repair — pick the one store that
// holds the convoy bead — passes the first and fails the second. On a converged
// city the convoy bead is in BOTH stores and the binding's copy is the empty one.
func TestDrainReadsConvoyMembershipAcrossTheClassBoundary(t *testing.T) {
	for _, tc := range []struct {
		name            string
		carryConvoyCopy bool
	}{
		{name: "convoy only in the work store", carryConvoyCopy: false},
		{name: "edgeless migration copy also in the binding", carryConvoyCopy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, graph, drain, memberIDs := seedSplitClassDrainWorkflow(t, tc.carryConvoyCopy)
			root := mustGetBead(t, graph, drain.Metadata["gc.root_bead_id"])
			convoyID := root.Metadata["gc.input_convoy_id"]

			members, err := drainConvoyMembers(beadstest.Graph(graph), convoyID, ProcessOptions{Work: beadstest.Work(work), MemberTail: true})
			if err != nil {
				t.Fatalf("drainConvoyMembers: %v", err)
			}
			var got []string
			for _, member := range members {
				got = append(got, member.ID)
			}
			if !slices.Equal(got, memberIDs) {
				t.Fatalf("members = %v, want %v; membership read from a store that does not hold this convoy's edges returns empty instead of failing, and an empty convoy is a drain SUCCESS", got, memberIDs)
			}
		})
	}
}

// TestDrainSingleStoreMembershipIsUnchanged is the compatibility half: with no
// member stores named — every single-store caller — the membership read is the
// one convoycore.Members call it always was, against the one store.
func TestDrainSingleStoreMembershipIsUnchanged(t *testing.T) {
	store, drain := seedDrainWorkflow(t)
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	convoyID := root.Metadata["gc.input_convoy_id"]

	want, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, convoyID, false)
	if err != nil {
		t.Fatalf("convoycore.Members: %v", err)
	}
	got, err := drainConvoyMembers(beadstest.Graph(store), convoyID, ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("drainConvoyMembers: %v", err)
	}
	if len(got) != len(want) || len(got) != 2 {
		t.Fatalf("members = %d, want the same 2 convoycore.Members returns", len(got))
	}
	for i := range got {
		if got[i].ID != want[i].ID {
			t.Fatalf("member %d = %s, want %s; the single-store read must be order-identical", i, got[i].ID, want[i].ID)
		}
	}
}

// TestProcessDrainNeverPassesAConvoyItCouldNotRead is the invariant that makes
// the failure mode unwritable rather than merely fixed.
//
// A drain over an EMPTY input convoy closes gc.outcome=pass with zero rows, and
// TestProcessDrainSeparateSucceedsForEmptyInputConvoy pins that as intended. That
// is exactly what makes a lost convoy invisible: a drain that could not read its
// membership produces byte-for-byte the same terminal state as a drain that
// correctly found nothing to do, so the whole convoy is left open and
// undispatched while the run reports green and exits 0.
//
// Whatever else a split-class drain does, it may never reach that state over a
// convoy that has members. Failing loudly is allowed; passing is not.
func TestProcessDrainNeverPassesAConvoyItCouldNotRead(t *testing.T) {
	for _, tc := range []struct {
		name            string
		carryConvoyCopy bool
	}{
		{name: "convoy only in the work store", carryConvoyCopy: false},
		{name: "edgeless migration copy also in the binding", carryConvoyCopy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			work, graph, drain, memberIDs := seedSplitClassDrainWorkflow(t, tc.carryConvoyCopy)

			result, _ := ProcessControl(beadstest.Graph(graph), drain, ProcessOptions{
				Work:               beadstest.Work(work),
				FormulaSearchPaths: []string{dir},
				MemberTail:         true,
			})
			got := mustGetBead(t, graph, drain.ID)
			manifest := mustDrainManifest(t, got)

			if got.Metadata[beadmeta.OutcomeMetadataKey] == beadmeta.OutcomePass && len(manifest.Rows) == 0 {
				t.Fatalf("drain closed gc.outcome=pass over a convoy of %d members with an empty manifest (action=%q); every member is left open and the run reports green", len(memberIDs), result.Action)
			}
			if len(manifest.Rows) != len(memberIDs) {
				t.Fatalf("manifest rows = %d, want %d — one per convoy member", len(manifest.Rows), len(memberIDs))
			}
			for _, id := range memberIDs {
				if !slices.ContainsFunc(manifest.Rows, func(row drainManifestRow) bool { return row.MemberID == id }) {
					t.Fatalf("member %s is missing from the drain manifest %+v", id, manifest.Rows)
				}
			}
		})
	}
}

// TestProcessDrainSplitCityExpandsAndCompletes is the end-to-end acceptance for
// the owner ruling that a synthetic convoy is a WORK bead.
//
// It is the whole point of the ruling stated as an outcome: on a converged split
// city a drain over a non-empty input convoy must reach the same terminal state
// it reaches on a single-store city — a manifest row per member, a unit convoy
// per row that actually TRACKS its member, and an item root per row. Expansion
// alone is not the bar. Before the ruling the expansion happened and then
// ensureDrainUnitConvoy minted the unit convoy in the GRAPH store while its
// member lived in the work store, so the tracks edge convoycore refuses to write
// across a class boundary failed the whole dispatch and the control quarantined.
//
// Both migration shapes are covered because they exercise different halves: a
// convoy that only ever lived in the work store, and one whose edgeless copy
// `gc storage migrate` left in the binding is the first thing a graph-store read
// finds.
func TestProcessDrainSplitCityExpandsAndCompletes(t *testing.T) {
	for _, tc := range []struct {
		name            string
		carryConvoyCopy bool
	}{
		{name: "convoy only in the work store", carryConvoyCopy: false},
		{name: "edgeless migration copy also in the binding", carryConvoyCopy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			work, graph, drain, memberIDs := seedSplitClassDrainWorkflow(t, tc.carryConvoyCopy)

			result, err := ProcessControl(beadstest.Graph(graph), drain, ProcessOptions{
				Work:               beadstest.Work(work),
				FormulaSearchPaths: []string{dir},
				MemberTail:         true,
			})
			if err != nil {
				t.Fatalf("ProcessControl(split-city drain): %v; a control dispatch that returns a non-transient error is QUARANTINED by the caller, which is the state this ruling exists to remove", err)
			}
			if result.Action != "drain-expanded" {
				t.Fatalf("result = %+v, want drain-expanded", result)
			}
			if result.Created != 2*len(memberIDs) {
				t.Fatalf("created = %d, want %d — one unit convoy and one item root per member", result.Created, 2*len(memberIDs))
			}

			reloaded := mustGetBead(t, graph, drain.ID)
			if got := reloaded.Metadata[beadmeta.DrainStateMetadataKey]; got != beadmeta.DrainStateExpanded {
				t.Fatalf("gc.drain_state = %q, want %q", got, beadmeta.DrainStateExpanded)
			}
			manifest := mustDrainManifest(t, reloaded)
			if len(manifest.Rows) != len(memberIDs) {
				t.Fatalf("manifest rows = %d, want %d", len(manifest.Rows), len(memberIDs))
			}
			for i, row := range manifest.Rows {
				if row.UnitConvoyID == "" {
					t.Fatalf("row %d has no unit convoy", i)
				}
				if row.ItemRootID == "" {
					t.Fatalf("row %d has no item root", i)
				}
				if row.Status != "wired" {
					t.Fatalf("row %d status = %q, want wired", i, row.Status)
				}
				// The unit convoy is a synthetic convoy, so per the ruling it is a
				// work bead: it must be readable from the work store and it must
				// hold the tracks edge to its member there.
				unit, err := work.Get(row.UnitConvoyID)
				if err != nil {
					t.Fatalf("unit convoy %s is not in the work store: %v; a synthetic convoy is a work bead and its tracks edge cannot reference a member the convoy's own store cannot resolve", row.UnitConvoyID, err)
				}
				if unit.Metadata[beadmeta.SyntheticKindMetadataKey] != "drain-unit-convoy" {
					t.Fatalf("unit convoy %s metadata = %v, want gc.synthetic_kind=drain-unit-convoy", unit.ID, unit.Metadata)
				}
				tracked, err := convoycore.HasTrack(beadstest.Work(work), row.UnitConvoyID, row.MemberID)
				if err != nil {
					t.Fatalf("HasTrack(%s, %s): %v", row.UnitConvoyID, row.MemberID, err)
				}
				if !tracked {
					t.Fatalf("unit convoy %s does not track member %s; the drain item formula resolves its work from convoy_id, so an untracked unit dispatches an empty convoy", row.UnitConvoyID, row.MemberID)
				}
			}
		})
	}
}

// countingGetStore counts Get calls so a test can assert that a code path
// issued no read at all, which is what "byte-identical" means for a probe that
// must not run.
type countingGetStore struct {
	beads.Store
	gets int
}

func (s *countingGetStore) Get(id string) (beads.Bead, error) {
	s.gets++
	return s.Store.Get(id)
}

// TestDrainUnitConvoyStoreIsTheAmbientStoreOnASingleStoreCity is the
// byte-identity half of routing unit convoys to the member's owning store.
//
// Every city with no relocated graph class names no member stores, and for those
// the unit convoy's store is not a question: it is the one store there is. The
// owning-store probe must not run for them — not because the answer would be
// wrong (it would be the same store) but because it is a read the drain does not
// make today, once per unit convoy per pass, on the per-tick projection sweep.
//
// The identity assertion alone would not catch a probe, because the probe
// returns the same handle. Counting the reads is what does.
func TestDrainUnitConvoyStoreIsTheAmbientStoreOnASingleStoreCity(t *testing.T) {
	store := &countingGetStore{Store: beads.NewMemStore()}
	member, err := store.Create(beads.Bead{Title: "a member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	store.gets = 0

	got, err := drainUnitConvoyStore(beadstest.Graph(store), member, ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("drainUnitConvoyStore: %v", err)
	}
	if !beads.SameStore(got, store) {
		t.Fatalf("drainUnitConvoyStore returned a different handle than the ambient store; the optional-capability assertions the drain makes are against that instance")
	}
	if store.gets != 0 {
		t.Fatalf("the single-store path issued %d owning-store probe read(s); with no member stores named there is nothing to probe and the read is pure overhead", store.gets)
	}
}

// TestDrainUnitConvoyStoreFollowsTheMemberAcrossTheClassBoundary is the other
// half: once a work-class member store is named, the unit convoy goes where the
// member is, because convoy.TrackItemIn refuses an edge whose member is owned by
// another class store.
func TestDrainUnitConvoyStoreFollowsTheMemberAcrossTheClassBoundary(t *testing.T) {
	work := beads.NewMemStore()
	graph := beads.NewMemStoreFrom(1000, nil, nil)
	member, err := work.Create(beads.Bead{Title: "a work member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}

	got, err := drainUnitConvoyStore(beadstest.Graph(graph), member, ProcessOptions{Work: beadstest.Work(work), MemberTail: true})
	if err != nil {
		t.Fatalf("drainUnitConvoyStore: %v", err)
	}
	if !beads.SameStore(got, work) {
		t.Fatalf("drainUnitConvoyStore chose the ambient graph store for a work-resident member; the tracks edge it is about to write cannot reference an id that store cannot resolve")
	}
}

// itemWorkflowBeadIDs returns every bead id in the item workflow rooted at
// rootID, so an assertion can talk about the whole molecule rather than guessing
// which step carries the projection.
func itemWorkflowBeadIDs(t *testing.T, store beads.Store, rootID string) []string {
	t.Helper()
	workflowBeads, err := beads.DirectMembers(store, rootID)
	if err != nil {
		t.Fatalf("beads.DirectMembers(%s): %v", rootID, err)
	}
	ids := make([]string, 0, len(workflowBeads))
	for _, bead := range workflowBeads {
		ids = append(ids, bead.ID)
	}
	return ids
}

// assertNoUnresolvableBlockingDeps fails on any ready-blocking dependency in
// store whose target store cannot resolve.
//
// This is the invariant, not a proxy for it: a dependency row lives in one
// store's dep table, and both MemStore.readyLocked and sqliteReadySQL read a
// missing target's status as "" — which is not "closed", so the dependent is
// excluded from Ready forever and no action in any other store can release it.
func assertNoUnresolvableBlockingDeps(t *testing.T, store beads.Store) {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, bead := range all {
		deps, err := store.DepList(bead.ID, "down")
		if err != nil {
			t.Fatalf("DepList(%s): %v", bead.ID, err)
		}
		for _, dep := range deps {
			if !beads.IsReadyBlockingDependencyType(dep.Type) {
				continue
			}
			if _, err := store.Get(dep.DependsOnID); err != nil {
				t.Fatalf("dangling %s edge %s -> %s: the store holding the edge cannot resolve the target, so the dependent never becomes ready and closing the real blocker in its own store cannot release it: %v",
					dep.Type, bead.ID, dep.DependsOnID, err)
			}
		}
	}
}

// TestProcessDrainSplitCityResumeCompletesAfterAMemberVanishes pins the resume
// half of routing unit convoys across the class boundary.
//
// A drain resumes from its persisted manifest, and expandDrain persists after
// every row, so any mid-loop exit — ErrControlPending from the spawn boundary, a
// reservation retry, a transient store error on row i>0 — leaves rows 0..i-1
// with their unit convoy ids recorded and gc.drain_state=expanding. That is a
// designed re-entry, not a crash.
//
// A member hard-deleted between passes is likewise a supported state, pinned for
// single-store cities by TestProcessDrainReplayUsesManifestWhenMemberWasDeleted-
// BeforeUnitCreation: loadDrainManifestMembers substitutes an unresolved
// placeholder and the drain continues. Deriving the unit convoy's store from the
// member breaks that on a split city, because the manifest records the convoy's
// id but not the store that answered when it was minted — so mint and reload
// disagree the moment the member's resolvability changes, and a not-found is not
// a transient controller error, so the caller QUARANTINES the drain instead of
// retrying it.
func TestProcessDrainSplitCityResumeCompletesAfterAMemberVanishes(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	work, graph, drain, memberIDs := seedSplitClassDrainWorkflow(t, false)
	opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}

	if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil {
		t.Fatalf("ProcessControl(first pass): %v", err)
	}
	expanded := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))

	// The designed re-entry: rows persisted, control still expanding.
	if err := graph.SetMetadata(drain.ID, beadmeta.DrainStateMetadataKey, beadmeta.DrainStateExpanding); err != nil {
		t.Fatalf("rewind gc.drain_state: %v", err)
	}
	if err := work.Delete(memberIDs[0]); err != nil {
		t.Fatalf("Delete(%s): %v", memberIDs[0], err)
	}

	result, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(resume after a member vanished): %v; a non-transient control error is quarantined by the caller, and the drain never expands its remaining rows", err)
	}
	if result.Action != "drain-expanded" {
		t.Fatalf("result = %+v, want drain-expanded", result)
	}
	resumed := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))
	if len(resumed.Rows) != len(expanded.Rows) {
		t.Fatalf("manifest rows after resume = %d, want the original %d", len(resumed.Rows), len(expanded.Rows))
	}
	for i, row := range resumed.Rows {
		if row.UnitConvoyID != expanded.Rows[i].UnitConvoyID {
			t.Fatalf("row %d unit convoy = %q, want the already-minted %q; a resume that cannot find the convoy it minted mints a duplicate", i, row.UnitConvoyID, expanded.Rows[i].UnitConvoyID)
		}
		if row.ItemRootID != expanded.Rows[i].ItemRootID {
			t.Fatalf("row %d item root = %q, want the already-created %q", i, row.ItemRootID, expanded.Rows[i].ItemRootID)
		}
		if row.Status != "wired" {
			t.Fatalf("row %d status = %q, want wired", i, row.Status)
		}
	}
}

// TestProcessDrainSplitCityUnitConvoyForAVanishedMember is the mint half, and
// the split-city counterpart of
// TestProcessDrainReplayUsesManifestWhenMemberWasDeletedBeforeUnitCreation.
//
// A drain resumes with row.UnitConvoyID empty either because no pass ever got to
// the mint, or because one crashed between minting and persisting the id — and
// both are the same shape once the member has since been deleted, because the
// resumed pass sees only an unresolved placeholder for it.
//
// Neither may be answered from the ambient graph binding. A unit convoy is a
// synthetic convoy and a synthetic convoy is a WORK bead, so a fresh mint belongs
// in the work store — a member no store can resolve is a reason to have no tracks
// edge (trackDrainMember stamps gc.drain_member_unresolved instead), not a reason
// to file the convoy in the infra ledger, which the migration's own equality
// invariant says work never enters. And the gc.drain_unit_key lookup that decides
// between mint and reuse has to span the same stores, or the crashed-mid-mint
// resume silently mints a second unit convoy for a row that already has one.
func TestProcessDrainSplitCityUnitConvoyForAVanishedMember(t *testing.T) {
	for _, tc := range []struct {
		name     string
		premint  bool
		wantMint bool
	}{
		{name: "no unit convoy minted yet", premint: false, wantMint: true},
		{name: "a previous pass minted one before crashing", premint: true, wantMint: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			work, graph, drain, _ := seedSplitClassDrainWorkflow(t, false)
			if err := graph.SetMetadata(drain.ID, beadmeta.DrainMemberAccessMetadataKey, "exclusive"); err != nil {
				t.Fatalf("SetMetadata(exclusive): %v", err)
			}
			drain = mustGetBead(t, graph, drain.ID)
			root := mustGetBead(t, graph, drain.Metadata["gc.root_bead_id"])
			parentConvoyID := root.Metadata["gc.input_convoy_id"]
			members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(work)}, parentConvoyID, false)
			if err != nil {
				t.Fatalf("Members: %v", err)
			}
			manifest := buildDrainManifest(drain, parentConvoyID, "drain-item", members)
			missingID := manifest.Rows[0].MemberID

			preminted := ""
			if tc.premint {
				// The mint the crashed pass completed, while the member was
				// still resolvable. Its id never reached the manifest.
				unit, created, err := ensureDrainUnitConvoy(beadstest.Graph(graph), drain, parentConvoyID, len(members), manifest.Rows[0], members[0], ProcessOptions{Work: beadstest.Work(work), MemberTail: true})
				if err != nil {
					t.Fatalf("pre-mint unit convoy: %v", err)
				}
				if !created {
					t.Fatal("pre-mint did not create the unit convoy")
				}
				preminted = unit.ID
			}

			if err := work.Delete(missingID); err != nil {
				t.Fatalf("Delete(%s): %v", missingID, err)
			}
			if err := persistDrainManifest(beadstest.Graph(graph), drain.ID, manifest, map[string]string{beadmeta.DrainStateMetadataKey: beadmeta.DrainStateExpanding}); err != nil {
				t.Fatalf("persist manifest: %v", err)
			}

			if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), ProcessOptions{
				Work:               beadstest.Work(work),
				FormulaSearchPaths: []string{dir},
				MemberTail:         true,
			}); err != nil {
				t.Fatalf("ProcessControl(replay with a vanished member): %v", err)
			}

			replayed := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))
			row := replayed.Rows[0]
			if row.UnitConvoyID == "" || row.ItemRootID == "" {
				t.Fatalf("row = %+v, want a unit convoy and an item root despite the missing member", row)
			}
			if !tc.wantMint && row.UnitConvoyID != preminted {
				t.Fatalf("row unit convoy = %s, want the already-minted %s; a gc.drain_unit_key lookup that does not span the store the mint chose mints a duplicate for a row that already has one", row.UnitConvoyID, preminted)
			}
			if _, err := graph.Get(row.UnitConvoyID); err == nil {
				t.Fatalf("unit convoy %s for the vanished member %s is in the GRAPH binding; a synthetic convoy is a work bead, and the migration's own equality invariant says work never crosses into the infra ledger", row.UnitConvoyID, missingID)
			}
			unit, err := work.Get(row.UnitConvoyID)
			if err != nil {
				t.Fatalf("unit convoy %s is not in the work store either: %v", row.UnitConvoyID, err)
			}
			if got := unit.Metadata[beadmeta.DrainMemberUnresolvedMetadataKey]; tc.wantMint && got != "true" {
				t.Fatalf("unit convoy metadata = %#v, want the unresolved marker", unit.Metadata)
			}
			unitMembers, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(work)}, row.UnitConvoyID, true)
			if err != nil {
				t.Fatalf("Members(unit): %v", err)
			}
			for _, member := range unitMembers {
				if member.ID == missingID && !convoycore.IsUnresolvedTrackedItem(member) {
					t.Fatalf("unit members = %+v, want no resolvable track to the missing member %s", unitMembers, missingID)
				}
			}
			// The surviving sibling is unaffected and still lands in the work store.
			sibling := replayed.Rows[1]
			if _, err := work.Get(sibling.UnitConvoyID); err != nil {
				t.Fatalf("sibling unit convoy %s is not in the work store: %v", sibling.UnitConvoyID, err)
			}
		})
	}
}

// TestEnsureDrainUnitConvoyPrefersTheWorkStoreOverAnEdgelessBindingCopy pins the
// probe ORDER of the gc.drain_unit_key idempotence lookup.
//
// The lookup has to span every store the mint could have chosen, or a resume
// mints a duplicate. Spanning them primary-first gets the wrong one on a real
// converged city: a city migrated under the previous classification carries an
// EDGELESS copy of every synthetic convoy in its binding — `gc storage migrate`
// copied the row, and importInfraSnapshot re-added only the edges whose both
// endpoints were infra — so the binding answers with a convoy that has no tracks
// edge and cannot grow one, and the repair attempt fails cross-class.
//
// A unit convoy is a work bead, so the work class answers first.
func TestEnsureDrainUnitConvoyPrefersTheWorkStoreOverAnEdgelessBindingCopy(t *testing.T) {
	work := beads.NewMemStore()
	control, err := work.Create(beads.Bead{Title: "drain", Type: "task"})
	if err != nil {
		t.Fatalf("create control: %v", err)
	}
	parent, err := work.Create(beads.Bead{Title: "parent", Type: "convoy"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	member, err := work.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	row := drainManifestRow{Index: 0, MemberID: member.ID, UnitKey: "drain-unit:" + control.ID + ":0:" + member.ID}

	// The real unit convoy, minted in the work store with its tracks edge.
	minted, created, err := ensureDrainUnitConvoy(beadstest.Graph(work), control, parent.ID, 1, row, member, ProcessOptions{Work: beadstest.Work(work)})
	if err != nil {
		t.Fatalf("ensureDrainUnitConvoy(single store): %v", err)
	}
	if !created {
		t.Fatal("first ensureDrainUnitConvoy did not create the unit convoy")
	}

	// What `gc storage migrate` left in the binding: the row, none of its edges.
	graph := beads.NewMemStoreFrom(1000, []beads.Bead{minted}, nil)

	reused, createdAgain, err := ensureDrainUnitConvoy(beadstest.Graph(graph), control, parent.ID, 1, row, member, ProcessOptions{Work: beadstest.Work(work), MemberTail: true})
	if err != nil {
		t.Fatalf("ensureDrainUnitConvoy(split city): %v; the lookup answered with the binding's edgeless copy and then tried to repair its missing track across the class boundary", err)
	}
	if createdAgain {
		t.Fatalf("the lookup missed the unit convoy %s a previous pass already minted and created a duplicate", minted.ID)
	}
	if reused.ID != minted.ID {
		t.Fatalf("reused unit convoy = %s, want the already-minted %s", reused.ID, minted.ID)
	}
	tracked, err := convoycore.HasTrack(beadstest.Work(work), minted.ID, member.ID)
	if err != nil {
		t.Fatalf("HasTrack: %v", err)
	}
	if !tracked {
		t.Fatalf("unit convoy %s lost its tracks edge to %s", minted.ID, member.ID)
	}
}

// TestProcessDrainSplitCityDoesNotWriteACrossStoreBlockerEdge pins how a drain
// item waits for a blocker held in another store (read-audit R3).
//
// A drained member's out-of-convoy `blocks` dependency is an ordinary backlog
// shape, and its target is a WORK bead. The item workflow the drain builds for
// that member is graph-resident, so projecting the raw id writes a dependency row
// into a store that cannot resolve its own target: SQLite and the in-memory
// stores then read the item as blocked forever (closing the real blocker in the
// work store cannot release it), and bd/Dolt reads it as never blocked. So no
// such edge may be written. The drain used to drop it and let the item run at
// once, ahead of the work its member waits for — on a single-store city the edge
// exists and the item waits.
//
// Now the item waits behind a cross-store GATE: a gate bead in the item's own
// store that mirrors the remote blocker, which every reader of readiness honors
// because the edge to it is an ordinary same-store edge. The controller releases
// the gate once the blocker closes in its own store, and the item runs then and
// not before. An already-closed blocker constrains nothing and gets no gate.
//
// It runs over the in-memory graph store and over a real SQLite binding (the
// store a split city really serves its graph class from).
func TestProcessDrainSplitCityDoesNotWriteACrossStoreBlockerEdge(t *testing.T) {
	graphs := map[string]func(t *testing.T) func(carried []beads.Bead) beads.Store{
		"memstore": func(*testing.T) func([]beads.Bead) beads.Store {
			return func(carried []beads.Bead) beads.Store { return beads.NewMemStoreFrom(1000, carried, nil) }
		},
		"sqlite": func(t *testing.T) func([]beads.Bead) beads.Store {
			return func(carried []beads.Bead) beads.Store {
				store, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gcg"))
				if err != nil {
					t.Fatalf("opening the SQLite graph binding: %v", err)
				}
				t.Cleanup(func() { _ = store.(interface{ CloseStore() error }).CloseStore() })
				for _, b := range carried {
					if _, err := store.(beads.ForeignIDCreator).CreateWithForeignID(b); err != nil {
						t.Fatalf("carrying %s into the binding: %v", b.ID, err)
					}
				}
				return store
			}
		},
	}
	for graphName, newGraph := range graphs {
		for _, tc := range []struct {
			name         string
			closeBlocker bool
		}{
			{name: "open out-of-convoy blocker holds its item behind a gate", closeBlocker: false},
			{name: "closed out-of-convoy blocker constrains nothing", closeBlocker: true},
		} {
			t.Run(graphName+"/"+tc.name, func(t *testing.T) {
				formulatest.EnableV2ForTest(t)
				dir := t.TempDir()
				writeDrainItemFormula(t, dir)
				work := beads.NewMemStore()
				var graph beads.Store
				build := newGraph(t)
				drain, memberIDs := seedSplitClassDrainWorkflowIn(t, work, false, func(carried []beads.Bead) beads.Store {
					graph = build(carried)
					return graph
				})

				blocker, err := work.Create(beads.Bead{Title: "outside the convoy", Type: "task"})
				if err != nil {
					t.Fatalf("create blocker: %v", err)
				}
				if tc.closeBlocker {
					if err := work.Close(blocker.ID); err != nil {
						t.Fatalf("Close(%s): %v", blocker.ID, err)
					}
				}
				mustDepAdd(t, work, memberIDs[0], blocker.ID, "blocks")

				result, err := ProcessControl(beadstest.Graph(graph), drain, ProcessOptions{
					Work:               beadstest.Work(work),
					FormulaSearchPaths: []string{dir},
					MemberTail:         true,
				})
				if err != nil {
					t.Fatalf("ProcessControl(member with an out-of-convoy blocker): %v", err)
				}
				if result.Action != "drain-expanded" {
					t.Fatalf("result = %+v, want drain-expanded", result)
				}

				assertNoUnresolvableBlockingDeps(t, graph)
				manifest := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))
				runnable := func(row int) bool {
					t.Helper()
					ready, err := graph.Ready()
					if err != nil {
						t.Fatalf("Ready: %v", err)
					}
					readyIDs := make(map[string]bool, len(ready))
					for _, b := range ready {
						readyIDs[b.ID] = true
					}
					for _, id := range itemWorkflowBeadIDs(t, graph, manifest.Rows[row].ItemRootID) {
						if readyIDs[id] {
							return true
						}
					}
					return false
				}
				// The sibling row has no blocker at all and runs at once.
				if !runnable(1) {
					t.Fatalf("row 1 item workflow %s has nothing ready; it has no blocker", manifest.Rows[1].ItemRootID)
				}
				gates := crossStoreGatesIn(t, graph)
				resolve := storesResolver(work)
				if tc.closeBlocker {
					if len(gates) != 0 {
						t.Fatalf("gates = %+v, want none: a closed blocker constrains nothing", gates)
					}
					if !runnable(0) {
						t.Fatalf("row 0 item workflow %s has nothing ready although its only blocker is closed", manifest.Rows[0].ItemRootID)
					}
					return
				}
				if len(gates) != 1 || gates[0].Metadata[beadmeta.CrossStoreBlockerMetadataKey] != blocker.ID {
					t.Fatalf("gates = %+v, want one gate mirroring %s", gates, blocker.ID)
				}
				if runnable(0) {
					t.Fatalf("row 0 item workflow %s is ready while its member's blocker %s is open in the work store: the drain ran ahead of the work it waits for", manifest.Rows[0].ItemRootID, blocker.ID)
				}
				if got := mustGetBead(t, graph, manifest.Rows[0].ItemRootID).Metadata[beadmeta.DrainUnprojectedBlockersMetadataKey]; got != "" {
					t.Fatalf("item root records %s = %q; the constraint is enforced now, not dropped", beadmeta.DrainUnprojectedBlockersMetadataKey, got)
				}

				// A release pass while the blocker is open changes nothing.
				report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), resolve)
				if err != nil || len(report.Released) != 0 || runnable(0) {
					t.Fatalf("release with the blocker open = %+v, %v (row 0 runnable=%v); want the gate kept", report, err, runnable(0))
				}
				// A second pass over the drain mints no second gate.
				if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}); err != nil && !errors.Is(err, ErrControlPending) {
					t.Fatalf("ProcessControl(second pass): %v", err)
				}
				if again := crossStoreGatesIn(t, graph); len(again) != 1 {
					t.Fatalf("gates after a second pass = %+v, want the one gate reused", again)
				}

				if err := work.Close(blocker.ID); err != nil {
					t.Fatalf("Close(%s): %v", blocker.ID, err)
				}
				report, err = ReleaseCrossStoreGates(beadstest.Graph(graph), resolve)
				if err != nil || len(report.Released) != 1 {
					t.Fatalf("release after the blocker closed = %+v, %v; want the gate released", report, err)
				}
				if !runnable(0) {
					t.Fatalf("row 0 item workflow %s has nothing ready after its blocker %s closed and its gate was released", manifest.Rows[0].ItemRootID, blocker.ID)
				}
			})
		}
	}
}

// TestReleaseCrossStoreGatesKeepsAGateWhoseBlockerNoStoreHolds pins the
// unresolvable arm of the owner rule: a blocker no store holds blocks, and the
// gate says why; a gate whose drain control closed is released.
func TestReleaseCrossStoreGatesKeepsAGateWhoseBlockerNoStoreHolds(t *testing.T) {
	graph := beads.NewMemStoreFrom(1000, nil, nil)
	control, err := graph.Create(beads.Bead{Title: "drain", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-root"}})
	if err != nil {
		t.Fatal(err)
	}
	gateID, err := ensureCrossStoreGate(beadstest.Graph(graph), control, "gc-404", true)
	if err != nil || gateID == "" {
		t.Fatalf("ensureCrossStoreGate = %q, %v", gateID, err)
	}
	none := storesResolver()
	report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), none)
	if err != nil || len(report.Released) != 0 || len(report.Unresolved) != 1 {
		t.Fatalf("release = %+v, %v; want the gate kept and reported unresolved", report, err)
	}
	if got := mustGetBead(t, graph, gateID).Metadata[beadmeta.CrossStoreGateStateMetadataKey]; got != "unresolved" {
		t.Fatalf("gate state = %q, want unresolved", got)
	}
	if err := graph.Close(control.ID); err != nil {
		t.Fatal(err)
	}
	report, err = ReleaseCrossStoreGates(beadstest.Graph(graph), none)
	if err != nil || len(report.Retired) != 1 {
		t.Fatalf("release after the drain control closed = %+v, %v; want the gate retired", report, err)
	}
}

// storesResolver resolves gate blockers against stores, one batched read per
// store, as the controller's resolver does.
func storesResolver(stores ...beads.Store) CrossStoreBlockerResolver {
	return func(ids []string) (CrossStoreBlockerResolution, error) {
		copies := make(map[string][]beads.Bead)
		for _, store := range stores {
			found, err := beads.GetMany(store, ids)
			if err != nil {
				return CrossStoreBlockerResolution{}, err
			}
			for _, id := range ids {
				if b, ok := found[id]; ok {
					copies[id] = append(copies[id], b)
				}
			}
		}
		return CrossStoreBlockerResolution{Copies: copies}, nil
	}
}

func crossStoreGatesIn(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	gates, err := store.List(beads.ListQuery{Label: CrossStoreGateLabel, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("listing cross-store gates: %v", err)
	}
	return gates
}

// TestDrainProjectedBlockerIDsIsProbeFreeOnASingleStoreCity is the byte-identity
// half of the blocker co-residence rule.
//
// Every city with no relocated graph class names no member stores, and for those
// co-residence is not a question: there is one store, so every id it resolves is
// co-resident. The check must not run for them — the projection is a per-row,
// per-pass sweep, and the answer would be the read it already did.
func TestDrainProjectedBlockerIDsIsProbeFreeOnASingleStoreCity(t *testing.T) {
	inner := beads.NewMemStore()
	blocker, err := inner.Create(beads.Bead{Title: "blocker", Type: "task"})
	if err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	member, err := inner.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	mustDepAdd(t, inner, member.ID, blocker.ID, "blocks")
	store := &countingGetStore{Store: inner}

	manifest := drainManifest{Version: 1, Rows: []drainManifestRow{{Index: 0, MemberID: member.ID, ItemRootID: "root-member"}}}
	projection, err := drainProjectedBlockerIDs(beadstest.Graph(store), beads.Bead{ID: "drain"}, member.ID, manifest, ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("drainProjectedBlockerIDs: %v", err)
	}
	if len(projection.BlockerIDs) != 1 || projection.BlockerIDs[0] != blocker.ID {
		t.Fatalf("blockerIDs = %v, want [%s]", projection.BlockerIDs, blocker.ID)
	}
	if len(projection.Gated) != 0 {
		t.Fatalf("gated = %v, want none on a single-store city", projection.Gated)
	}
	if store.gets != 0 {
		t.Fatalf("the single-store path issued %d co-residence probe read(s); with one store every blocker is co-resident and the read is pure overhead on a per-row, per-pass sweep", store.gets)
	}
}

// TestEnsureDrainUnitConvoyFindsAConvoyMintedBeforeItsMemberVanished pins the
// SPAN of the gc.drain_unit_key idempotence lookup, as
// TestEnsureDrainUnitConvoyPrefersTheWorkStoreOverAnEdgelessBindingCopy pins its
// order.
//
// The key is the token that decides mint-or-reuse, and the manifest persists the
// unit convoy's id but never the store that answered when it was minted. So the
// lookup cannot be re-derived from the member: convoy members may be graph-class
// (convoy.MemberClasses names Graph for exactly that), and a member that resolves
// on the minting pass and not on the resuming pass moves the derived answer. Ask
// one store and the resume misses a convoy that exists and mints a second one for
// a row that already has one.
func TestEnsureDrainUnitConvoyFindsAConvoyMintedBeforeItsMemberVanished(t *testing.T) {
	work := beads.NewMemStore()
	graph := beads.NewMemStoreFrom(1000, nil, nil)
	opts := ProcessOptions{Work: beadstest.Work(work), MemberTail: true}

	control, err := graph.Create(beads.Bead{Title: "drain", Type: "task"})
	if err != nil {
		t.Fatalf("create control: %v", err)
	}
	parent, err := work.Create(beads.Bead{Title: "parent", Type: "convoy"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	member, err := graph.Create(beads.Bead{Title: "a graph-class member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	row := drainManifestRow{Index: 0, MemberID: member.ID, UnitKey: "drain-unit:" + control.ID + ":0:" + member.ID}

	minted, created, err := ensureDrainUnitConvoy(beadstest.Graph(graph), control, parent.ID, 1, row, member, opts)
	if err != nil {
		t.Fatalf("ensureDrainUnitConvoy(minting pass): %v", err)
	}
	if !created {
		t.Fatal("minting pass did not create the unit convoy")
	}
	if _, err := graph.Get(minted.ID); err != nil {
		t.Fatalf("unit convoy %s did not land with its member: %v", minted.ID, err)
	}

	// The member vanishes before the resuming pass, which therefore sees the
	// unresolved placeholder loadDrainManifestMembers synthesizes.
	if err := graph.Delete(member.ID); err != nil {
		t.Fatalf("Delete(%s): %v", member.ID, err)
	}
	placeholder := beads.Bead{ID: member.ID, Title: member.ID, Type: "task", Status: "unknown"}

	reused, createdAgain, err := ensureDrainUnitConvoy(beadstest.Graph(graph), control, parent.ID, 1, row, placeholder, opts)
	if err != nil {
		t.Fatalf("ensureDrainUnitConvoy(resuming pass): %v", err)
	}
	if createdAgain || reused.ID != minted.ID {
		t.Fatalf("resuming pass created unit convoy %s (created=%v), want the already-minted %s; a lookup re-derived from the member moves stores the moment the member stops resolving", reused.ID, createdAgain, minted.ID)
	}
}

// prefixDeclaringStore is a MemStore that DECLARES its mint prefix as a method,
// which is what storeref.PrefixOwner routes on (storeref.HasIDPrefix).
// beads.MemStore carries IDPrefix as a FIELD, so every existing drain fixture
// stands its two stores up as prefix-LESS to storeref and the id-prefix fast
// path never fires. Production stores all declare it (bdstore, native_dolt,
// caching, exec), so a divergence that only appears when it fires is invisible
// to a suite built on bare MemStores.
type prefixDeclaringStore struct {
	*beads.MemStore
}

func (s prefixDeclaringStore) IDPrefix() string { return s.MemStore.IDPrefix }

// seedCoResidentDrainMember builds the shape neither existing fixture has: ONE
// member id present in BOTH stores, over stores that declare their prefixes.
//
// seedSplitClassDrainWorkflow carries a copy of the CONVOY into the binding but
// never of a member, and its stores are bare MemStores. Both gaps have to close
// at once for a resolution disagreement about a member to be observable at all.
func seedCoResidentDrainMember(t *testing.T) (work, graph prefixDeclaringStore, control, member beads.Bead) {
	t.Helper()
	workMem := beads.NewMemStore()
	workMem.IDPrefix = "wrk"
	work = prefixDeclaringStore{MemStore: workMem}

	member, err := work.Create(beads.Bead{Title: "work copy", Type: "task"})
	if err != nil {
		t.Fatalf("create member in the work store: %v", err)
	}

	// The binding's co-resident copy: same id, its own row. This is what a
	// migration leaves behind — the row is copied and the original retained.
	graphMem := beads.NewMemStoreFrom(1000, []beads.Bead{{
		ID:        member.ID,
		Title:     "binding copy",
		Type:      "task",
		Status:    member.Status,
		CreatedAt: member.CreatedAt,
		UpdatedAt: member.UpdatedAt,
	}}, nil)
	graphMem.IDPrefix = "gcb"
	graph = prefixDeclaringStore{MemStore: graphMem}

	control, err = graph.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "drain",
			"gc.drain_member_access": beadmeta.DrainMemberAccessExclusive,
		},
	})
	if err != nil {
		t.Fatalf("create drain control: %v", err)
	}
	return work, graph, control, member
}

// TestClassifyDrainBlockerFaultIsAnErrorNeverAnOmittedEdge is the fault control
// for the blocker classification's move onto the resolver. classifyDrainBlocker
// answers a question whose "no" SILENTLY DROPS a dependency edge, so a store it
// could not read must reach it as an error: an unread leg reported as
// drainBlockerUnprojectable omits an edge that constrains the workflow, and an
// unread leg reported as drainBlockerSatisfied omits one on the claim that a
// blocker it never saw is terminal.
func TestClassifyDrainBlockerFaultIsAnErrorNeverAnOmittedEdge(t *testing.T) {
	work, graph, _, member := seedCoResidentDrainMember(t)
	hardErr := errors.New("work store unavailable")
	opts := ProcessOptions{Work: beadstest.Work(drainGetErrorStore{Store: work, prefix: "wrk", err: hardErr}), MemberTail: true}

	residence, err := classifyDrainBlocker(beadstest.Graph(graph), member.ID, "wrk-blocker-1", opts)
	if !errors.Is(err, hardErr) {
		t.Fatalf("classifyDrainBlocker error = %v, want %v", err, hardErr)
	}
	if residence != drainBlockerUnclassified {
		t.Fatalf("classifyDrainBlocker residence = %v, want drainBlockerUnclassified; a leg that could not be read must never decide an edge", residence)
	}
}

// drainGetErrorStore is a leg whose every point read fails, with the id prefix
// it declares kept intact so the plan still routes to it.
type drainGetErrorStore struct {
	beads.Store
	prefix string
	err    error
}

func (s drainGetErrorStore) IDPrefix() string { return s.prefix }

func (s drainGetErrorStore) Get(string) (beads.Bead, error) { return beads.Bead{}, s.err }

func coResidentDrainManifest(memberID string) drainManifest {
	return drainManifest{
		Version: 1,
		Context: "separate",
		Rows:    []drainManifestRow{{Index: 0, MemberID: memberID, UnitKey: "unit-0"}},
	}
}

// TestManifestLoadAndReservationAgreeOnACoResidentMember pins the agreement the
// two consumers of drainMemberProbeSet do not have: the manifest LOADS a member
// through storeref.Resolve, which tries the id-prefix owner first, while the
// reservation WRITES through drainMemberOwningStore, which hand-walks the same
// list with no such fast path. Same list, different consultation order, so the
// exclusive reservation can land on a row the manifest never serves — and an
// exclusive reservation nothing reads is not a lock.
func TestManifestLoadAndReservationAgreeOnACoResidentMember(t *testing.T) {
	work, graph, control, member := seedCoResidentDrainMember(t)
	opts := ProcessOptions{Work: beadstest.Work(work), MemberTail: true}

	if err := reserveDrainMember(beadstest.Graph(graph), control, member, opts); err != nil {
		t.Fatalf("reserveDrainMember: %v", err)
	}
	loaded, err := loadDrainManifestMembers(beadstest.Graph(graph), control.ID, coResidentDrainManifest(member.ID), opts)
	if err != nil {
		t.Fatalf("loadDrainManifestMembers: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("loaded %d members, want 1", len(loaded))
	}
	if got := loaded[0].Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]; got != control.ID {
		t.Fatalf("manifest member reservation = %q, want %q; the reservation was written to a copy the manifest does not serve", got, control.ID)
	}
}

// TestReserveDrainMemberLiveRelicOwnerConflicts pins the owner check to the
// drain's residency frame. On a split city a drain control minted before the
// split stays in the work store while the reserving control lives on the
// binding: the owner is live even though the binding has no row for it, so
// the reservation must conflict. Closing that control releases it.
func TestReserveDrainMemberLiveRelicOwnerConflicts(t *testing.T) {
	work, graph, control, member := seedCoResidentDrainMember(t)
	opts := ProcessOptions{Work: beadstest.Work(work), MemberTail: true}
	relic := createExclusiveDrainControl(t, work, "pre-split drain")
	if _, err := graph.Get(relic.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("graph.Get(%s) error = %v, want not found: the owner must live only in the work store", relic.ID, err)
	}
	if err := graph.SetMetadata(member.ID, beadmeta.ExclusiveDrainReservationMetadataKey, relic.ID); err != nil {
		t.Fatalf("stamp reservation on the binding copy: %v", err)
	}

	err := reserveDrainMember(beadstest.Graph(graph), control, member, opts)
	var re drainReservationError
	if !errors.As(err, &re) {
		t.Fatalf("reserveDrainMember error = %v, want drainReservationError naming the open work-store owner", err)
	}
	if re.Owner != relic.ID || re.MemberID != member.ID || re.ControlID != control.ID {
		t.Fatalf("reservation error = %+v, want owner %s member %s control %s", re, relic.ID, member.ID, control.ID)
	}
	if owner := reservationOwner(t, graph, member.ID); owner != relic.ID {
		t.Fatalf("binding reservation = %q, want it left with %s", owner, relic.ID)
	}

	t.Run("closed relic owner is taken over", func(t *testing.T) {
		if err := work.Close(relic.ID); err != nil {
			t.Fatalf("close relic drain: %v", err)
		}
		if err := reserveDrainMember(beadstest.Graph(graph), control, member, opts); err != nil {
			t.Fatalf("reserveDrainMember over a closed work-store owner: %v", err)
		}
		if owner := reservationOwner(t, graph, member.ID); owner != control.ID {
			t.Fatalf("binding reservation = %q, want taken over by %s", owner, control.ID)
		}
	})
}

// TestReserveDrainMemberLiveItemRootOutvotesAFrozenOpenCopy pins the item-work
// check to the row the residency frame serves. A class split copies each graph
// bead into the binding and keeps the original, frozen, in the work store, so
// an item root that was open at the split stays open there for good. The live
// row in the binding decides: open, it holds the member; closed, the frozen
// open copy must not.
func TestReserveDrainMemberLiveItemRootOutvotesAFrozenOpenCopy(t *testing.T) {
	workMem := beads.NewMemStore()
	workMem.IDPrefix = "wrk"
	work := prefixDeclaringStore{MemStore: workMem}
	member, err := work.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	owner := createExclusiveDrainControl(t, work, "pre-split drain")
	root, err := work.Create(beads.Bead{
		Title: "item workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
			beadmeta.DrainControlIDMetadataKey:  owner.ID,
			beadmeta.DrainMemberIDMetadataKey:   member.ID,
		},
	})
	if err != nil {
		t.Fatalf("create item root: %v", err)
	}
	if err := work.SetMetadata(member.ID, beadmeta.ExclusiveDrainReservationMetadataKey, owner.ID); err != nil {
		t.Fatalf("stamp the owner's reservation: %v", err)
	}
	// The split's copies, which then live on in the binding: the drain control
	// is closed from outside there, while its item workflow is still open.
	closedOwner := owner
	closedOwner.Status = "closed"
	graphPrefix, ok := beadmeta.ReservedClassPrefix(beadmeta.ClassNameGraph)
	if !ok {
		t.Fatal("the graph class reserves no id prefix")
	}
	graphMem := beads.NewMemStoreFrom(1000, []beads.Bead{closedOwner, root}, nil)
	graphMem.IDPrefix = graphPrefix
	graph := prefixDeclaringStore{MemStore: graphMem}
	control := createExclusiveDrainControl(t, graph, "post-split drain")
	opts := ProcessOptions{Work: beadstest.Work(work), MemberTail: true}

	err = reserveDrainMember(beadstest.Graph(graph), control, member, opts)
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("reserveDrainMember error = %v, want pending while the live item root %s is open", err, root.ID)
	}
	if got := reservationOwner(t, work, member.ID); got != owner.ID {
		t.Fatalf("reservation = %q, want it left with %s", got, owner.ID)
	}
	// The live row is the binding's, the store the drain lives in, so the
	// wait is parked on it there.
	assertDrainParkedOn(t, graph, control.ID, root.ID)

	if err := graph.Close(root.ID); err != nil {
		t.Fatalf("close the live item root: %v", err)
	}
	if err := reserveDrainMember(beadstest.Graph(graph), control, member, opts); err != nil {
		t.Fatalf("reserveDrainMember once the live item root closed, over a frozen open copy: %v", err)
	}
	if got := reservationOwner(t, work, member.ID); got != control.ID {
		t.Fatalf("reservation = %q, want taken over by %s", got, control.ID)
	}
	if frozen := mustGetBead(t, work, root.ID); frozen.Status == "closed" {
		t.Fatalf("frozen copy of %s is closed, want it open: the takeover must have read past an open frozen copy", root.ID)
	}
}

// TestReserveDrainMemberWaitsUnparkedOnAWorkStoreItemRoot pins the one wait a
// blocking edge cannot carry. An owner minted before a class split keeps its
// item roots in the work store, while the drain waiting on one lives on the
// binding: the drain's store holds no row an edge could name, so the drain
// waits with no edge, is re-checked on each pass, and takes the reservation
// over once the root closes.
func TestReserveDrainMemberWaitsUnparkedOnAWorkStoreItemRoot(t *testing.T) {
	workMem := beads.NewMemStore()
	workMem.IDPrefix = "wrk"
	work := prefixDeclaringStore{MemStore: workMem}
	member, err := work.Create(beads.Bead{Title: "member", Type: "task"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	owner, root := seedClosedOwnerWithOpenItemRoot(t, work, member.ID)
	graphPrefix, ok := beadmeta.ReservedClassPrefix(beadmeta.ClassNameGraph)
	if !ok {
		t.Fatal("the graph class reserves no id prefix")
	}
	graphMem := beads.NewMemStore()
	graphMem.IDPrefix = graphPrefix
	graph := prefixDeclaringStore{MemStore: graphMem}
	control := createExclusiveDrainControl(t, graph, "post-split drain")
	if _, err := graph.Get(root.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("graph.Get(%s) error = %v, want not found: the item root must live only in the work store", root.ID, err)
	}
	opts := ProcessOptions{Work: beadstest.Work(work), MemberTail: true}

	for pass := 1; pass <= 2; pass++ {
		err = reserveDrainMember(beadstest.Graph(graph), control, member, opts)
		if !errors.Is(err, ErrControlPending) {
			t.Fatalf("pass %d: reserveDrainMember error = %v, want pending while the work-store item root %s is open", pass, err, root.ID)
		}
		if got := reservationOwner(t, work, member.ID); got != owner.ID {
			t.Fatalf("pass %d: reservation = %q, want it left with %s", pass, got, owner.ID)
		}
	}
	deps, err := graph.DepList(control.ID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", control.ID, err)
	}
	if len(deps) != 0 {
		t.Fatalf("drain deps = %+v, want none: an edge onto %s, which the binding does not hold, would block the drain for good", deps, root.ID)
	}

	if err := work.Close(root.ID); err != nil {
		t.Fatalf("close the work-store item root: %v", err)
	}
	if err := reserveDrainMember(beadstest.Graph(graph), control, member, opts); err != nil {
		t.Fatalf("reserveDrainMember once the work-store item root closed: %v", err)
	}
	if got := reservationOwner(t, work, member.ID); got != control.ID {
		t.Fatalf("reservation = %q, want taken over by %s", got, control.ID)
	}
}

// TestCoResidentDrainMemberAnswersFromTheBinding is the absolute row behind the
// relative one above. A drain member is a FOREIGN bead of statically unknown
// class — the drain reads it, it did not mint it — so a binding copy of a member
// id is the live relocated bead and the work copy is the one the migration
// retained frozen. Answering from work serves the frozen copy, which is the
// stale-read half of the shape storereftest's binding-wins clauses forbid.
//
// It is deliberately not satisfied by making both surfaces agree: a fix that
// converged them on work-first would pass the row above and fail this one.
func TestCoResidentDrainMemberAnswersFromTheBinding(t *testing.T) {
	work, graph, control, member := seedCoResidentDrainMember(t)
	opts := ProcessOptions{Work: beadstest.Work(work), MemberTail: true}

	if err := reserveDrainMember(beadstest.Graph(graph), control, member, opts); err != nil {
		t.Fatalf("reserveDrainMember: %v", err)
	}
	loaded, err := loadDrainManifestMembers(beadstest.Graph(graph), control.ID, coResidentDrainManifest(member.ID), opts)
	if err != nil {
		t.Fatalf("loadDrainManifestMembers: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Title != "binding copy" {
		t.Fatalf("manifest served %q, want the binding copy", loaded[0].Title)
	}

	bindingRow, err := graph.Get(member.ID)
	if err != nil {
		t.Fatalf("graph.Get(member): %v", err)
	}
	if got := bindingRow.Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]; got != control.ID {
		t.Fatalf("binding copy reservation = %q, want %q", got, control.ID)
	}

	workRow, err := work.Get(member.ID)
	if err != nil {
		t.Fatalf("work.Get(member): %v", err)
	}
	if workRow.Title != "work copy" {
		t.Fatalf("retained work copy title = %q, want it untouched", workRow.Title)
	}
	if got := workRow.Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]; got != "" {
		t.Fatalf("retained work copy carries reservation %q, want none; the frozen copy must not be written", got)
	}
}

// TestDrainUnitConvoyByKeyTakesOnlyAConvoy (architecture B): a task carrying
// a unit's drain key is no unit convoy to resume; the convoy is.
func TestDrainUnitConvoyByKeyTakesOnlyAConvoy(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{Title: "forged", Type: "task", Metadata: map[string]string{beadmeta.DrainUnitKeyMetadataKey: "u"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, found, err := drainUnitConvoyByKey(beadstest.Graph(store), "u", ProcessOptions{Work: beadstest.Work(store)}); err != nil || found {
		t.Fatalf("found %t (%v), want no unit convoy", found, err)
	}
	unit, err := store.Create(beads.Bead{Title: "unit", Type: "convoy", Metadata: map[string]string{beadmeta.DrainUnitKeyMetadataKey: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _, found, err := drainUnitConvoyByKey(beadstest.Graph(store), "u", ProcessOptions{Work: beadstest.Work(store)}); err != nil || !found || got.ID != unit.ID {
		t.Fatalf("got %s found %t (%v), want %s", got.ID, found, err, unit.ID)
	}
}

// TestProcessDrainGatesAnExternalRefOnTheRealBead: a member's blocker written
// as external:<id> is gated on the real bead, so the gate releases when that
// bead closes; an external capability ref gates nothing.
func TestProcessDrainGatesAnExternalRefOnTheRealBead(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	work := beads.NewMemStore()
	var graph beads.Store
	drain, memberIDs := seedSplitClassDrainWorkflowIn(t, work, false, func(carried []beads.Bead) beads.Store {
		graph = beads.NewMemStoreFrom(1000, carried, nil)
		return graph
	})
	blocker, err := work.Create(beads.Bead{Title: "outside the convoy", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	mustDepAdd(t, work, memberIDs[0], "external:"+blocker.ID, "blocks")
	mustDepAdd(t, work, memberIDs[1], "external:rig:some-capability", "blocks")
	if _, err := ProcessControl(beadstest.Graph(graph), drain, ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl: %v", err)
	}
	gates := crossStoreGatesIn(t, graph)
	if len(gates) != 1 || gates[0].Metadata[beadmeta.CrossStoreBlockerMetadataKey] != blocker.ID {
		t.Fatalf("gates = %+v, want one gate naming the real bead %s (not the external: literal, and none for the capability)", gates, blocker.ID)
	}
	if err := work.Close(blocker.ID); err != nil {
		t.Fatal(err)
	}
	report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work))
	if err != nil || len(report.Released) != 1 {
		t.Fatalf("release after %s closed = %+v, %v; want the gate released", blocker.ID, report, err)
	}
}

// TestProcessDrainHoldsItsItemAgainWhenAReleasedBlockerReopens is single-store
// parity for a blocker that reopens: open -> held, closed -> its gate released
// and the item runnable, reopened -> the drain's next pass reopens the gate and
// the item is held again, on a real SQLite binding.
func TestProcessDrainHoldsItsItemAgainWhenAReleasedBlockerReopens(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	work := beads.NewMemStore()
	var graph beads.Store
	drain, memberIDs := seedSplitClassDrainWorkflowIn(t, work, false, func(_ []beads.Bead) beads.Store {
		store, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gcg"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.(interface{ CloseStore() error }).CloseStore() })
		graph = store
		return store
	})
	blocker, err := work.Create(beads.Bead{Title: "outside", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	mustDepAdd(t, work, memberIDs[0], blocker.ID, "blocks")
	opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
	if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatal(err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))
	runnable := func() bool {
		t.Helper()
		ready, err := graph.Ready()
		if err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, b := range ready {
			ids[b.ID] = true
		}
		for _, id := range itemWorkflowBeadIDs(t, graph, manifest.Rows[0].ItemRootID) {
			if ids[id] {
				return true
			}
		}
		return false
	}
	if runnable() {
		t.Fatal("the item runs while its blocker is open")
	}
	if err := work.Close(blocker.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work)); err != nil {
		t.Fatal(err)
	}
	if !runnable() {
		t.Fatal("the item is held after its blocker closed and its gate was released")
	}
	if err := work.Reopen(blocker.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatal(err)
	}
	if runnable() {
		t.Fatalf("blocker %s is open again but the item is runnable: the released gate stayed released", blocker.ID)
	}
}

// TestProcessDrainDoesNotFlapAClosedCrossRigBlocker: the drain's residency
// frame (its work store and the binding) is narrower than the release pass's
// resolver (every serving rig). A closed cross-rig blocker — rg-77, or
// external:rg-77 — is released by the pass; the drain, which cannot find it,
// must leave the gate released rather than reopen it, or the item flips
// runnable and held every tick and an agent can claim in each runnable window.
func TestProcessDrainDoesNotFlapAClosedCrossRigBlocker(t *testing.T) {
	for _, target := range []string{"rg-77", "external:rg-77"} {
		t.Run(target, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			work := beads.NewMemStore()
			rig := beads.NewMemStore()
			rig.HonorExplicitIDs = true
			if _, err := rig.Create(beads.Bead{ID: "rg-77", Title: "rig blocker", Type: "task"}); err != nil {
				t.Fatal(err)
			}
			var graph beads.Store
			drain, memberIDs := seedSplitClassDrainWorkflowIn(t, work, false, func(_ []beads.Bead) beads.Store {
				store, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gcg"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.(interface{ CloseStore() error }).CloseStore() })
				graph = store
				return store
			})
			mustDepAdd(t, work, memberIDs[0], target, "blocks")
			opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
			if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil && !errors.Is(err, ErrControlPending) {
				t.Fatal(err)
			}
			manifest := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))
			runnable := func() bool {
				t.Helper()
				ready, err := graph.Ready()
				if err != nil {
					t.Fatal(err)
				}
				ids := map[string]bool{}
				for _, b := range ready {
					ids[b.ID] = true
				}
				for _, id := range itemWorkflowBeadIDs(t, graph, manifest.Rows[0].ItemRootID) {
					if ids[id] {
						return true
					}
				}
				return false
			}
			if runnable() {
				t.Fatal("the item runs while its cross-rig blocker is open")
			}
			if err := rig.Close("rg-77"); err != nil {
				t.Fatal(err)
			}
			for tick := 0; tick < 4; tick++ {
				if _, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work, rig)); err != nil {
					t.Fatal(err)
				}
				if !runnable() {
					t.Fatalf("tick %d: the item is held after the release pass, though rg-77 is closed", tick)
				}
				if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts); err != nil && !errors.Is(err, ErrControlPending) {
					t.Fatal(err)
				}
				if !runnable() {
					t.Fatalf("tick %d: the drain re-held the item behind a gate whose closed blocker it simply cannot see", tick)
				}
			}
		})
	}
}

// splitSQLiteDrain seeds a split drain whose graph store is a real SQLite
// binding, returning the graph store, the drain control, its members and the
// formula dir.
func splitSQLiteDrain(t *testing.T, work beads.Store) (beads.Store, beads.Bead, []string, string) {
	t.Helper()
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	var graph beads.Store
	drain, memberIDs := seedSplitClassDrainWorkflowIn(t, work, false, func(_ []beads.Bead) beads.Store {
		store, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gcg"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.(interface{ CloseStore() error }).CloseStore() })
		graph = store
		return store
	})
	return graph, drain, memberIDs, dir
}

func drainRowRunnable(t *testing.T, graph beads.Store, drainID string) bool {
	t.Helper()
	manifest := mustDrainManifest(t, mustGetBead(t, graph, drainID))
	ready, err := graph.Ready()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, b := range ready {
		ids[b.ID] = true
	}
	for _, id := range itemWorkflowBeadIDs(t, graph, manifest.Rows[0].ItemRootID) {
		if ids[id] {
			return true
		}
	}
	return false
}

// TestProcessDrainHonorsAnOperatorCloseWithAReason: an operator overrides a
// gate with `gc bd close <gate> --reason ...` (CloseAll stamping close_reason)
// or the API close with a reason, while the blocker is still open. That close
// is final: neither the drain nor the release pass reopens it.
func TestProcessDrainHonorsAnOperatorCloseWithAReason(t *testing.T) {
	for _, viaAPI := range []bool{false, true} {
		name := map[bool]string{false: "gc bd close --reason", true: "API close with a reason"}[viaAPI]
		t.Run(name, func(t *testing.T) {
			work := beads.NewMemStore()
			graph, drain, memberIDs, dir := splitSQLiteDrain(t, work)
			blocker, err := work.Create(beads.Bead{Title: "open blocker", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			mustDepAdd(t, work, memberIDs[0], blocker.ID, "blocks")
			opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
			if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil && !errors.Is(err, ErrControlPending) {
				t.Fatal(err)
			}
			gates := crossStoreGatesIn(t, graph)
			if len(gates) != 1 || drainRowRunnable(t, graph, drain.ID) {
				t.Fatalf("setup: gates = %d, runnable = %v", len(gates), drainRowRunnable(t, graph, drain.ID))
			}
			gateID := gates[0].ID
			if viaAPI {
				if err := graph.SetMetadata(gateID, "close_reason", "operator: blocker irrelevant"); err != nil {
					t.Fatal(err)
				}
				if err := graph.Close(gateID); err != nil {
					t.Fatal(err)
				}
			} else if _, err := graph.CloseAll([]string{gateID}, map[string]string{"close_reason": "operator: blocker irrelevant"}); err != nil {
				t.Fatal(err)
			}
			for tick := 0; tick < 2; tick++ {
				if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts); err != nil && !errors.Is(err, ErrControlPending) {
					t.Fatal(err)
				}
				if _, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work)); err != nil {
					t.Fatal(err)
				}
			}
			if g := mustGetBead(t, graph, gateID); g.Status != "closed" || g.Metadata[beadmeta.CrossStoreGateStateMetadataKey] != CrossStoreGateStateOverridden {
				t.Fatalf("gate = %s/%q; want the operator's close kept and recorded as overridden", g.Status, g.Metadata[beadmeta.CrossStoreGateStateMetadataKey])
			}
			if !drainRowRunnable(t, graph, drain.ID) {
				t.Fatal("the item is held again although the operator overrode its gate")
			}
		})
	}
}

// TestProcessDrainReHoldsAReopenedControlsItemBehindARetiredGate: a drain
// control closed mid-flight (its gate retired) is reopened by an operator
// while its cross-rig blocker is still open. The drain cannot see the rig, so
// it hands the retired gate back to the release pass, which reads the rig and
// holds the item again.
func TestProcessDrainReHoldsAReopenedControlsItemBehindARetiredGate(t *testing.T) {
	work := beads.NewMemStore()
	rig := beads.NewMemStore()
	rig.HonorExplicitIDs = true
	if _, err := rig.Create(beads.Bead{ID: "rg-77", Title: "rig blocker", Type: "task"}); err != nil {
		t.Fatal(err)
	}
	graph, drain, memberIDs, dir := splitSQLiteDrain(t, work)
	mustDepAdd(t, work, memberIDs[0], "rg-77", "blocks")
	opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
	if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatal(err)
	}
	if drainRowRunnable(t, graph, drain.ID) {
		t.Fatal("setup: the item runs while rg-77 is open")
	}
	if err := graph.Close(drain.ID); err != nil {
		t.Fatal(err)
	}
	if report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work, rig)); err != nil || len(report.Retired) != 1 {
		t.Fatalf("control closed: %+v, %v; want the gate retired", report, err)
	}
	if err := graph.Reopen(drain.ID); err != nil {
		t.Fatal(err)
	}
	for tick := 0; tick < 2; tick++ {
		if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts); err != nil && !errors.Is(err, ErrControlPending) {
			t.Fatal(err)
		}
		if _, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work, rig)); err != nil {
			t.Fatal(err)
		}
	}
	if drainRowRunnable(t, graph, drain.ID) {
		t.Fatal("the control was reopened with rg-77 still open, yet its item stays runnable")
	}
}

// TestProcessDrainGatesABlockerClosedBlocked: a blocker closed with
// gc.work_outcome=blocked does not release its dependents — readiness vetoes
// it (beads.DependencySatisfied), and so does the release pass — so a drain
// that finds its member's out-of-convoy blocker closed blocked holds the item
// behind a gate, as it holds one behind an open blocker, and the release pass
// keeps that gate. An ordinarily closed blocker constrains nothing and mints no
// gate.
func TestProcessDrainGatesABlockerClosedBlocked(t *testing.T) {
	for _, tc := range []struct {
		name     string
		closing  map[string]string
		wantGate bool
	}{
		{name: "closed blocked", closing: map[string]string{beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, wantGate: true},
		{name: "closed", closing: map[string]string{}, wantGate: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := beads.NewMemStore()
			graph, drain, memberIDs, dir := splitSQLiteDrain(t, work)
			blocker, err := work.Create(beads.Bead{Title: "outside the convoy", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := work.CloseAll([]string{blocker.ID}, tc.closing); err != nil {
				t.Fatal(err)
			}
			mustDepAdd(t, work, memberIDs[0], blocker.ID, "blocks")
			opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
			if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil && !errors.Is(err, ErrControlPending) {
				t.Fatal(err)
			}
			assertNoUnresolvableBlockingDeps(t, graph)
			gates := crossStoreGatesIn(t, graph)
			if !tc.wantGate {
				if len(gates) != 0 || !drainRowRunnable(t, graph, drain.ID) {
					t.Fatalf("gates = %+v, item runnable = %v; want no gate and the item runnable: a closed blocker constrains nothing", gates, drainRowRunnable(t, graph, drain.ID))
				}
				return
			}
			if len(gates) != 1 || gates[0].Status == "closed" || gates[0].Metadata[beadmeta.CrossStoreBlockerMetadataKey] != blocker.ID {
				t.Fatalf("gates = %+v, want one open gate mirroring %s", gates, blocker.ID)
			}
			for pass := 0; pass < 2; pass++ {
				if drainRowRunnable(t, graph, drain.ID) {
					t.Fatalf("pass %d: the item runs although its blocker %s closed blocked", pass, blocker.ID)
				}
				report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work))
				if err != nil || len(report.Released) != 0 {
					t.Fatalf("pass %d: release = %+v, %v; want the gate kept: a blocker closed blocked does not release", pass, report, err)
				}
				if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts); err != nil && !errors.Is(err, ErrControlPending) {
					t.Fatal(err)
				}
			}
			if again := crossStoreGatesIn(t, graph); len(again) != 1 {
				t.Fatalf("gates after more passes = %+v, want the one gate reused", again)
			}
		})
	}
}

// TestProcessDrainReHoldsItsItemWhenAReleasedBlockerClosesBlocked: a blocker
// that closes (its gate released, the item runnable), is reopened and closes
// again blocked holds its dependents again, as on a single-store city. The
// drain finding it closed blocked is evidence enough to reopen the gate the
// release pass had released, exactly as finding it open is.
func TestProcessDrainReHoldsItsItemWhenAReleasedBlockerClosesBlocked(t *testing.T) {
	work := beads.NewMemStore()
	graph, drain, memberIDs, dir := splitSQLiteDrain(t, work)
	blocker, err := work.Create(beads.Bead{Title: "outside the convoy", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	mustDepAdd(t, work, memberIDs[0], blocker.ID, "blocks")
	opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
	if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatal(err)
	}
	if err := work.Close(blocker.ID); err != nil {
		t.Fatal(err)
	}
	if report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work)); err != nil || len(report.Released) != 1 || !drainRowRunnable(t, graph, drain.ID) {
		t.Fatalf("release after %s closed = %+v, %v; want the gate released and the item runnable", blocker.ID, report, err)
	}
	if err := work.Reopen(blocker.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := work.CloseAll([]string{blocker.ID}, map[string]string{beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}); err != nil {
		t.Fatal(err)
	}
	if _, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatal(err)
	}
	if drainRowRunnable(t, graph, drain.ID) {
		t.Fatalf("blocker %s closed blocked again but the item is runnable: the released gate stayed released", blocker.ID)
	}
	gates := crossStoreGatesIn(t, graph)
	if len(gates) != 1 || gates[0].Status == "closed" || gates[0].Metadata[beadmeta.CrossStoreGateStateMetadataKey] != "" {
		t.Fatalf("gates = %+v; want the one gate reopened as an ordinary open gate", gates)
	}
}

func TestDrainItemRuntimeVarsResolvesDefaultsReferencingParentAndConvoyVars(t *testing.T) {
	reviewDefault := "{{binding_prefix}}reviewer"
	subjectDefault := "unit {{convoy_id}}"
	recipe := &formula.Recipe{Vars: map[string]*formula.VarDef{
		"review_target": {Default: &reviewDefault},
		"subject":       {Default: &subjectDefault},
	}}
	vars := map[string]string{
		"binding_prefix":    "ops.",
		graphv2.ConvoyIDVar: "unit-1",
	}
	got := drainItemRuntimeVars(recipe, vars)
	if got["review_target"] != "ops.reviewer" {
		t.Fatalf("review_target = %q, want ops.reviewer", got["review_target"])
	}
	// subject derives from the unit's convoy: it stays out of the item root's
	// key and persisted runtime vars, and instantiation derives it.
	if subject, ok := got["subject"]; ok {
		t.Fatalf("subject = %q, want the convoy-derived default left out", subject)
	}
	if subject := formula.ApplyVarDefaults(recipe.Vars, got)["subject"]; subject != "unit unit-1" {
		t.Fatalf("subject derived from the runtime vars = %q, want %q", subject, "unit unit-1")
	}
	if got := drainItemRuntimeVars(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("drainItemRuntimeVars(nil, nil) = %v, want empty non-nil map", got)
	}
}

func TestProcessDrainItemDerivesConvoyDefaultFromItsUnitConvoy(t *testing.T) {
	tests := []struct {
		name       string
		callerVars map[string]string
		// wantSubject is the subject every item binds; empty means the
		// item's own unit convoy.
		wantSubject string
	}{
		{name: "parent default derived from its convoy is not inherited"},
		{
			name:        "caller-supplied parent value is inherited",
			callerVars:  map[string]string{"subject": "manual"},
			wantSubject: "manual",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeConvoySubjectDrainFormulas(t, dir)
			store, drain := seedDrainWorkflow(t)
			root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
			parentConvoyID := root.Metadata["gc.input_convoy_id"]
			// Persist the parent's runtime vars the way sling stamps them on
			// the workflow root.
			inv, err := graphv2.PrepareInvocation(context.Background(), beadstest.Work(store), "parent", []string{dir}, parentConvoyID, tt.callerVars)
			if err != nil {
				t.Fatalf("PrepareInvocation(parent): %v", err)
			}
			if raw := graphv2.RuntimeVarsMetadata(inv.Vars); raw != "" {
				if err := store.SetMetadata(root.ID, graphv2.RuntimeVarsMetadataKey, raw); err != nil {
					t.Fatalf("SetMetadata(runtime vars): %v", err)
				}
			}

			if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
				t.Fatalf("ProcessControl(drain expand): %v", err)
			}
			manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
			if len(manifest.Rows) == 0 {
				t.Fatal("drain expanded no rows")
			}
			for _, row := range manifest.Rows {
				subject := tt.wantSubject
				if subject == "" {
					subject = row.UnitConvoyID
				}
				if got, want := mustFindDrainItemWorkStep(t, store, row.ItemRootID).Title, "Work on "+subject; got != want {
					t.Fatalf("item work step title = %q, want %q (parent convoy %s)", got, want, parentConvoyID)
				}
				itemRoot := mustGetBead(t, store, row.ItemRootID)
				itemVars, err := graphv2.ParseRuntimeVarsMetadata(itemRoot.Metadata[graphv2.RuntimeVarsMetadataKey])
				if err != nil {
					t.Fatalf("ParseRuntimeVarsMetadata(item root): %v", err)
				}
				if got, want := itemVars["subject"], tt.callerVars["subject"]; got != want {
					t.Fatalf("item root runtime vars subject = %q, want %q", got, want)
				}
			}
		})
	}
}

func writeConvoySubjectDrainFormulas(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"parent.formula.toml": `
formula = "parent"
version = 1
contract = "graph.v2"
type = "workflow"

[vars.subject]
default = "{{convoy_id}}"

[[steps]]
id = "drain"
title = "Drain {{subject}}"

[steps.drain]
context = "separate"
formula = "drain-item"
`,
		"drain-item.formula.toml": `
formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[vars.subject]
default = "{{convoy_id}}"

[[steps]]
id = "work"
title = "Work on {{subject}}"
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
			t.Fatalf("write formula %s: %v", name, err)
		}
	}
}

// TestProcessDrainItemRootsInheritRunInitiator pins that every item workflow a
// drain instantiates carries the launching run's gc.initiator, in both the
// separate and the shared drain contexts. Each item formula is a new
// self-rooted workflow, so without the inherited stamp everything reached
// through the item root reads as unattributed.
func TestProcessDrainItemRootsInheritRunInitiator(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata map[string]string
	}{
		{name: "separate"},
		{name: "shared", metadata: map[string]string{
			"gc.drain_context":       "shared",
			"gc.drain_member_access": "exclusive",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			store, drain := seedDrainWorkflow(t)
			if err := store.SetMetadata(drain.Metadata[beadmeta.RootBeadIDMetadataKey], beadmeta.InitiatorMetadataKey, "kid-alice"); err != nil {
				t.Fatalf("SetMetadata(root initiator): %v", err)
			}
			if len(tc.metadata) > 0 {
				if err := store.SetMetadataBatch(drain.ID, tc.metadata); err != nil {
					t.Fatalf("SetMetadataBatch(drain): %v", err)
				}
			}

			if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
				t.Fatalf("ProcessControl(drain expand): %v", err)
			}
			created := assertDrainItemRootsInitiator(t, store, drain.ID, "kid-alice")
			if created == 0 {
				t.Fatalf("drain %s materialized no item roots", drain.ID)
			}
		})
	}
}

// TestProcessDrainItemRootsDoNotInventInitiator pins that a drain launched by
// an unattributed run leaves its item roots unattributed: the stamp is only
// ever inherited.
func TestProcessDrainItemRootsDoNotInventInitiator(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if err := store.SetMetadata(drain.ID, beadmeta.InitiatorMetadataKey, "kid-control-only"); err != nil {
		t.Fatalf("SetMetadata(control initiator): %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	if created := assertDrainItemRootsInitiator(t, store, drain.ID, ""); created == 0 {
		t.Fatalf("drain %s materialized no item roots", drain.ID)
	}
}

func assertDrainItemRootsInitiator(t *testing.T, store beads.Store, drainID, want string) int {
	t.Helper()
	manifest := mustDrainManifest(t, mustGetBead(t, store, drainID))
	created := 0
	for _, row := range manifest.Rows {
		if row.ItemRootID == "" {
			continue
		}
		created++
		itemRoot := mustGetBead(t, store, row.ItemRootID)
		got, ok := itemRoot.Metadata[beadmeta.InitiatorMetadataKey]
		if want == "" {
			if ok {
				t.Fatalf("item root %s gc.initiator = %q, want unset", itemRoot.ID, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("item root %s gc.initiator = %q, want %q", itemRoot.ID, got, want)
		}
	}
	return created
}

// drainUnitConvoysFor lists every drain-unit convoy, open or closed, that
// store holds for drainID.
func drainUnitConvoysFor(t *testing.T, store beads.Store, drainID string) []beads.Bead {
	t.Helper()
	units, err := store.ListByMetadata(map[string]string{
		beadmeta.DrainControlIDMetadataKey: drainID,
		beadmeta.SyntheticKindMetadataKey:  "drain-unit-convoy",
	}, 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("ListByMetadata(drain unit convoys for %s): %v", drainID, err)
	}
	return units
}

// assertDrainUnitRetired fails unless the unit convoy is closed with outcome
// and the retirement close reason.
func assertDrainUnitRetired(t *testing.T, store beads.Store, unitID, outcome string) {
	t.Helper()
	unit := mustGetBead(t, store, unitID)
	if unit.Status != "closed" {
		t.Fatalf("drain unit convoy %s status = %q after its drain closed, want closed", unitID, unit.Status)
	}
	if got := unit.Metadata[beadmeta.OutcomeMetadataKey]; got != outcome {
		t.Fatalf("drain unit convoy %s gc.outcome = %q, want %q", unitID, got, outcome)
	}
	if got := unit.Metadata["close_reason"]; got != DrainUnitRetiredCloseReason {
		t.Fatalf("drain unit convoy %s close_reason = %q, want %q", unitID, got, DrainUnitRetiredCloseReason)
	}
}

func TestProcessDrainSeparateClosesUnitConvoysOnCompletion(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}

	if _, err := ProcessControl(beadstest.Graph(store), drain, opts); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	for _, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(drain complete): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	closed := mustGetBead(t, store, drain.ID)
	if closed.Status != "closed" || closed.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("drain = status %q outcome %q, want closed/pass", closed.Status, closed.Metadata[beadmeta.OutcomeMetadataKey])
	}
	if len(DrainUnitRetiredCloseReason) < 20 {
		t.Fatalf("DrainUnitRetiredCloseReason %q is shorter than the 20 characters bd requires of a close reason", DrainUnitRetiredCloseReason)
	}
	for _, row := range manifest.Rows {
		if row.UnitConvoyID == "" {
			t.Fatalf("row %d has no unit convoy after expansion", row.Index)
		}
		assertDrainUnitRetired(t, store, row.UnitConvoyID, beadmeta.OutcomePass)
	}
}

func TestDrainUnitRetiredOutcome(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   string
	}{
		{status: "succeeded", want: beadmeta.OutcomePass},
		{status: "failed", want: beadmeta.OutcomeFail},
		{status: "skipped", want: beadmeta.OutcomeSkipped},
		{status: "wired", want: beadmeta.OutcomeSkipped},
		{status: "unit-created", want: beadmeta.OutcomeSkipped},
		{status: "", want: beadmeta.OutcomeSkipped},
	} {
		if got := drainUnitRetiredOutcome(tc.status); got != tc.want {
			t.Errorf("drainUnitRetiredOutcome(%q) = %q, want %q", tc.status, got, tc.want)
		}
	}
}

func TestProcessDrainRetiresUnitConvoysOnFailureCloses(t *testing.T) {
	t.Run("separate with a skipped item outcome", func(t *testing.T) {
		formulatest.EnableV2ForTest(t)
		dir := t.TempDir()
		writeDrainItemFormula(t, dir)
		store, drain := seedDrainWorkflow(t)
		opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
		if _, err := ProcessControl(beadstest.Graph(store), drain, opts); err != nil {
			t.Fatalf("ProcessControl(drain expand): %v", err)
		}
		manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
		if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[0].ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root pass: %v", err)
		}
		if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[1].ItemRootID, map[string]string{"gc.outcome": "skipped"}); err != nil {
			t.Fatalf("close item root skipped: %v", err)
		}
		result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
		if err != nil {
			t.Fatalf("ProcessControl(drain complete): %v", err)
		}
		if result.Action != "drain-failed" {
			t.Fatalf("Action = %q, want drain-failed", result.Action)
		}
		assertDrainUnitRetired(t, store, manifest.Rows[0].UnitConvoyID, beadmeta.OutcomePass)
		assertDrainUnitRetired(t, store, manifest.Rows[1].UnitConvoyID, beadmeta.OutcomeFail)
	})

	t.Run("shared skip_remaining after the first item fails", func(t *testing.T) {
		formulatest.EnableV2ForTest(t)
		dir := t.TempDir()
		writeDrainItemFormula(t, dir)
		store, drain := seedDrainWorkflow(t)
		if err := store.SetMetadataBatch(drain.ID, map[string]string{
			"gc.drain_context":          "shared",
			"gc.drain_on_item_failure":  "skip_remaining",
			"gc.drain_item_single_lane": "true",
		}); err != nil {
			t.Fatalf("SetMetadataBatch(shared drain): %v", err)
		}
		opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
		if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts); err != nil {
			t.Fatalf("ProcessControl(shared first): %v", err)
		}
		manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
		if err := updateMetadataAndClose(beadstest.Graph(store), manifest.Rows[0].ItemRootID, map[string]string{
			"gc.outcome":        "fail",
			"gc.failure_reason": "unit_failed",
		}); err != nil {
			t.Fatalf("close first root fail: %v", err)
		}
		result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
		if err != nil {
			t.Fatalf("ProcessControl(shared failure): %v", err)
		}
		if result.Action != "drain-failed" {
			t.Fatalf("Action = %q, want drain-failed", result.Action)
		}
		closed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
		if closed.Rows[1].UnitConvoyID != "" {
			t.Fatalf("skipped row has unit convoy %s, want none", closed.Rows[1].UnitConvoyID)
		}
		assertDrainUnitRetired(t, store, closed.Rows[0].UnitConvoyID, beadmeta.OutcomeFail)
		if units := drainUnitConvoysFor(t, store, drain.ID); len(units) != 1 {
			t.Fatalf("drain unit convoys = %d, want exactly the one the first row minted", len(units))
		}
	})

	t.Run("invalid item formula", func(t *testing.T) {
		formulatest.EnableV2ForTest(t)
		dir := t.TempDir()
		writeLegacyDrainItemFormula(t, dir)
		store, drain := seedDrainWorkflow(t)
		if err := store.SetMetadata(drain.ID, "gc.drain_member_access", "exclusive"); err != nil {
			t.Fatalf("SetMetadata(exclusive): %v", err)
		}
		opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
		result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
		if err != nil {
			t.Fatalf("ProcessControl(non-graph item formula): %v", err)
		}
		if result.Action != "drain-failed" {
			t.Fatalf("Action = %q, want drain-failed", result.Action)
		}
		manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
		if manifest.Rows[0].UnitConvoyID == "" {
			t.Fatal("first row has no unit convoy; the failing pass mints it before resolving the item formula")
		}
		if manifest.Rows[1].UnitConvoyID != "" {
			t.Fatalf("second row has unit convoy %s, want none", manifest.Rows[1].UnitConvoyID)
		}
		assertDrainUnitRetired(t, store, manifest.Rows[0].UnitConvoyID, beadmeta.OutcomeFail)
		if units := drainUnitConvoysFor(t, store, drain.ID); len(units) != 1 {
			t.Fatalf("drain unit convoys = %d, want exactly the one the first row minted", len(units))
		}
	})
}

// writeRecordingStore records the bead id of every write it passes through.
type writeRecordingStore struct {
	beads.Store
	written []string
}

func (s *writeRecordingStore) Update(id string, opts beads.UpdateOpts) error {
	s.written = append(s.written, id)
	return s.Store.Update(id, opts)
}

func (s *writeRecordingStore) Close(id string) error {
	s.written = append(s.written, id)
	return s.Store.Close(id)
}

func (s *writeRecordingStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	s.written = append(s.written, ids...)
	return s.Store.CloseAll(ids, metadata)
}

func (s *writeRecordingStore) SetMetadata(id, key, value string) error {
	s.written = append(s.written, id)
	return s.Store.SetMetadata(id, key, value)
}

func (s *writeRecordingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.written = append(s.written, id)
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *writeRecordingStore) DepAdd(issueID, dependsOnID, depType string) error {
	s.written = append(s.written, issueID)
	return s.Store.DepAdd(issueID, dependsOnID, depType)
}

func (s *writeRecordingStore) DepRemove(issueID, dependsOnID string) error {
	s.written = append(s.written, issueID)
	return s.Store.DepRemove(issueID, dependsOnID)
}

// TestProcessDrainUnitConvoyRetireFailureKeepsDrainOpen pins the transient arm
// of closeDrainControl's contract: a unit convoy close that fails transiently
// leaves the drain open, with an error the dispatcher retries rather than
// quarantines, and the retry retires only the units the failed pass left open.
func TestProcessDrainUnitConvoyRetireFailureKeepsDrainOpen(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	for _, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	unit0, unit1 := manifest.Rows[0].UnitConvoyID, manifest.Rows[1].UnitConvoyID

	injected := errors.New("injected unit convoy close failure: database is locked")
	failing := closeErrorStore{Store: store, failID: unit1, err: injected}
	_, err := ProcessControl(beadstest.Graph(failing), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(failing), FormulaSearchPaths: []string{dir}})
	if !errors.Is(err, injected) {
		t.Fatalf("ProcessControl(failing unit close) error = %v, want it to wrap %v", err, injected)
	}
	if tier := ClassifyControllerError(err); tier != TierAvailability {
		t.Fatalf("ClassifyControllerError(%v) = %v, want TierAvailability: the dispatcher must retry the open drain, not quarantine it on the first refusal", err, tier)
	}
	if !strings.Contains(err.Error(), drain.ID) || !strings.Contains(err.Error(), unit1) {
		t.Fatalf("error %q does not name drain %s and unit convoy %s", err, drain.ID, unit1)
	}
	open := mustGetBead(t, store, drain.ID)
	if open.Status == "closed" {
		t.Fatal("drain closed although retiring one of its unit convoys failed; the open drain is what retries the retirement")
	}
	if state := open.Metadata[beadmeta.DrainStateMetadataKey]; state == "succeeded" || state == "failed" {
		t.Fatalf("gc.drain_state = %q recorded although the close failed", state)
	}
	assertDrainUnitRetired(t, store, unit0, beadmeta.OutcomePass)
	if got := mustGetBead(t, store, unit1).Status; got == "closed" {
		t.Fatalf("unit convoy %s status = %q, want it still open after its close failed", unit1, got)
	}

	recording := &writeRecordingStore{Store: store}
	result, err := ProcessControl(beadstest.Graph(recording), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(recording), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(retry): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	assertDrainUnitRetired(t, store, unit1, beadmeta.OutcomePass)
	if slices.Contains(recording.written, unit0) {
		t.Fatalf("retry wrote to unit convoy %s, which the failed pass had already retired (writes %v)", unit0, recording.written)
	}
	if got := mustGetBead(t, store, drain.ID); got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("drain = status %q outcome %q after retry, want closed/pass", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
}

func TestProcessDrainRecordedCloseRetiresUnitConvoys(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
	if _, err := ProcessControl(beadstest.Graph(store), drain, opts); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	for i, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
		manifest.Rows[i].Status = "succeeded"
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := store.SetMetadataBatch(drain.ID, map[string]string{
		beadmeta.DrainStateMetadataKey: "succeeded",
		beadmeta.OutcomeMetadataKey:    beadmeta.OutcomePass,
		drainManifestMetadataKey:       string(data),
	}); err != nil {
		t.Fatalf("record terminal drain state: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(recorded close): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	if got := mustGetBead(t, store, drain.ID); got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("drain = status %q outcome %q, want closed/pass", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	for _, row := range manifest.Rows {
		assertDrainUnitRetired(t, store, row.UnitConvoyID, beadmeta.OutcomePass)
	}
}

func TestProcessDrainSplitCityRetiresUnitConvoysInTheWorkStore(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	work, graph, drain, _ := seedSplitClassDrainWorkflow(t, false)
	opts := ProcessOptions{Work: beadstest.Work(work), FormulaSearchPaths: []string{dir}, MemberTail: true}
	if _, err := ProcessControl(beadstest.Graph(graph), drain, opts); err != nil {
		t.Fatalf("ProcessControl(split-city expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, graph, drain.ID))
	for _, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(graph), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	result, err := ProcessControl(beadstest.Graph(graph), mustGetBead(t, graph, drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(split-city complete): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	for _, row := range manifest.Rows {
		assertDrainUnitRetired(t, work, row.UnitConvoyID, beadmeta.OutcomePass)
	}
	if units := drainUnitConvoysFor(t, graph, drain.ID); len(units) != 0 {
		t.Fatalf("graph store holds %d drain unit convoy(s), want none: retirement must close the work store's unit, not mint or copy one", len(units))
	}
}

// TestProcessDrainPermanentUnitConvoyRetireFailureClosesDrainWithItsVerdict
// pins the other arm of closeDrainControl's contract. A retirement error the
// dispatcher would quarantine on its first refusal must not decide the drain:
// the drain closes with the verdict its items earned, the walk goes on past the
// unit it could not close, the error is traced, and that unit is left for `gc
// convoy check`, which DrainUnitConvoyRetirement tells to retire it with its
// row's verdict.
func TestProcessDrainPermanentUnitConvoyRetireFailureClosesDrainWithItsVerdict(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	for _, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	unit0, unit1 := manifest.Rows[0].UnitConvoyID, manifest.Rows[1].UnitConvoyID

	injected := errors.New("injected unit convoy close failure")
	if IsTransientControllerError(injected) {
		t.Fatalf("test premise: %v classifies transient", injected)
	}
	failing := closeErrorStore{Store: store, failID: unit0, err: injected}
	var trace strings.Builder
	opts := ProcessOptions{Work: beadstest.Work(failing), FormulaSearchPaths: []string{dir}, Tracef: func(format string, args ...any) {
		fmt.Fprintf(&trace, format, args...)
		trace.WriteByte('\n')
	}}
	result, err := ProcessControl(beadstest.Graph(failing), mustGetBead(t, store, drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(permanent unit close failure) = %v, want the drain closed with its own verdict", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	closed := mustGetBead(t, store, drain.ID)
	if closed.Status != "closed" || closed.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("drain = status %q outcome %q, want closed/pass: every item passed", closed.Status, closed.Metadata[beadmeta.OutcomeMetadataKey])
	}
	assertDrainUnitRetired(t, store, unit1, beadmeta.OutcomePass)
	left := mustGetBead(t, store, unit0)
	if left.Status == "closed" {
		t.Fatalf("unit convoy %s closed although its close failed", unit0)
	}
	if !strings.Contains(trace.String(), "retire-units-deferred") || !strings.Contains(trace.String(), unit0) {
		t.Fatalf("trace does not record the deferred retirement of %s:\n%s", unit0, trace.String())
	}
	outcome, due, err := DrainUnitConvoyRetirement(left, closed)
	if err != nil || !due || outcome != beadmeta.OutcomePass {
		t.Fatalf("DrainUnitConvoyRetirement(%s) = (%q, %v, %v), want it due with its row's pass", unit0, outcome, due, err)
	}
}

// TestProcessDrainRetiresEveryUnitConvoyCarryingARowsKey pins that a row's unit
// key resolving to a convoy other than the one the row records is not a
// malformed graph. The key embeds the drain, the row index and the member, so
// both convoys are units of that row (a duplicate an earlier pass minted), and
// both retire with its verdict instead of failing the drain.
func TestProcessDrainRetiresEveryUnitConvoyCarryingARowsKey(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
	if _, err := ProcessControl(beadstest.Graph(store), drain, opts); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	expanded := mustGetBead(t, store, drain.ID)
	manifest := mustDrainManifest(t, expanded)
	minted := mustGetBead(t, store, manifest.Rows[0].UnitConvoyID)
	duplicate, err := store.Create(beads.Bead{Title: minted.Title, Type: "convoy", Metadata: maps.Clone(minted.Metadata)})
	if err != nil {
		t.Fatalf("create duplicate unit convoy: %v", err)
	}
	// The row records the duplicate, so the key lookup answers first with a
	// convoy the row does not record.
	manifest.Rows[0].UnitConvoyID = duplicate.ID
	if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, nil); err != nil {
		t.Fatalf("persist manifest: %v", err)
	}
	for _, row := range manifest.Rows {
		if err := updateMetadataAndClose(beadstest.Graph(store), row.ItemRootID, map[string]string{"gc.outcome": "pass"}); err != nil {
			t.Fatalf("close item root %s: %v", row.ItemRootID, err)
		}
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(drain complete): %v", err)
	}
	if result.Action != "drain-succeeded" {
		t.Fatalf("Action = %q, want drain-succeeded", result.Action)
	}
	assertDrainUnitRetired(t, store, minted.ID, beadmeta.OutcomePass)
	assertDrainUnitRetired(t, store, duplicate.ID, beadmeta.OutcomePass)
	assertDrainUnitRetired(t, store, manifest.Rows[1].UnitConvoyID, beadmeta.OutcomePass)
}

// TestDrainUnitConvoyRetirementCoversDrainsTheRootGateCloses is the regression
// for the paths #8173's leak continued through. closeOrphanedControl closes an
// expanded drain under a canceled or settled workflow root without running the
// drain, so the drain never retires its units, and a closed drain is never
// processed again. DrainUnitConvoyRetirement, which `gc convoy check` asks of
// every open unit, is what retires them: each is due, and skipped, since no row
// reached a verdict before the gate closed the drain.
func TestDrainUnitConvoyRetirementCoversDrainsTheRootGateCloses(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stop         func(t *testing.T, store *beads.MemStore, rootID string)
		action       string
		drainOutcome string
	}{
		{
			name: "canceled root",
			stop: func(t *testing.T, store *beads.MemStore, rootID string) {
				if err := store.SetMetadata(rootID, beadmeta.CancelRequestedMetadataKey, "true"); err != nil {
					t.Fatalf("cancel root: %v", err)
				}
			},
			action:       "canceled-workflow",
			drainOutcome: beadmeta.OutcomeCanceled,
		},
		{
			name: "settled root",
			stop: func(t *testing.T, store *beads.MemStore, rootID string) {
				if err := store.Close(rootID); err != nil {
					t.Fatalf("close root: %v", err)
				}
			},
			action:       "settled-workflow",
			drainOutcome: beadmeta.OutcomeSkipped,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			formulatest.EnableV2ForTest(t)
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			store, drain := seedDrainWorkflow(t)
			if err := store.SetMetadata(drain.ID, beadmeta.RootStoreRefMetadataKey, "rig:gascity"); err != nil {
				t.Fatalf("SetMetadata(gc.root_store_ref): %v", err)
			}
			opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
			if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts); err != nil {
				t.Fatalf("ProcessControl(drain expand): %v", err)
			}
			manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
			tc.stop(t, store, drain.Metadata[beadmeta.RootBeadIDMetadataKey])

			result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), opts)
			if err != nil {
				t.Fatalf("ProcessControl(drain under a stopped root): %v", err)
			}
			if result.Action != tc.action {
				t.Fatalf("Action = %q, want %q", result.Action, tc.action)
			}
			closed := mustGetBead(t, store, drain.ID)
			if closed.Status != "closed" || closed.Metadata[beadmeta.OutcomeMetadataKey] != tc.drainOutcome {
				t.Fatalf("drain = status %q outcome %q, want closed/%s", closed.Status, closed.Metadata[beadmeta.OutcomeMetadataKey], tc.drainOutcome)
			}
			for _, row := range manifest.Rows {
				unit := mustGetBead(t, store, row.UnitConvoyID)
				outcome, due, err := DrainUnitConvoyRetirement(unit, closed)
				if err != nil || !due || outcome != beadmeta.OutcomeSkipped {
					t.Fatalf("DrainUnitConvoyRetirement(%s) = (%q, %v, %v) under a drain the root gate closed, want it due and skipped", unit.ID, outcome, due, err)
				}
			}
		})
	}
}

// TestDrainUnitConvoyRetirement pins when an open drain unit convoy is due to
// retire and the outcome it retires with.
func TestDrainUnitConvoyRetirement(t *testing.T) {
	const controlID = "gc-10"
	unit := beads.Bead{
		ID:   "gc-20",
		Type: "convoy",
		Metadata: map[string]string{
			beadmeta.SyntheticMetadataKey:      "true",
			beadmeta.SyntheticKindMetadataKey:  "drain-unit-convoy",
			beadmeta.DrainControlIDMetadataKey: controlID,
			beadmeta.DrainUnitKeyMetadataKey:   "gc-10:unit:1:gc-3",
		},
	}
	manifest := func(rows ...drainManifestRow) string {
		data, err := json.Marshal(drainManifest{Version: 1, Rows: rows})
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		return string(data)
	}
	control := func(status, rawManifest string) beads.Bead {
		metadata := map[string]string{beadmeta.KindMetadataKey: beadmeta.KindDrain}
		if rawManifest != "" {
			metadata[drainManifestMetadataKey] = rawManifest
		}
		return beads.Bead{ID: controlID, Status: status, Metadata: metadata}
	}
	other := drainManifestRow{Index: 0, UnitKey: "gc-10:unit:0:gc-2", UnitConvoyID: "gc-19", Status: "succeeded"}
	for _, tc := range []struct {
		name        string
		unit        beads.Bead
		control     beads.Bead
		wantDue     bool
		wantOutcome string
		wantErr     bool
	}{
		{name: "row succeeded", unit: unit, control: control("closed", manifest(other, drainManifestRow{Index: 1, UnitKey: "gc-10:unit:1:gc-3", UnitConvoyID: "gc-20", Status: "succeeded"})), wantDue: true, wantOutcome: beadmeta.OutcomePass},
		{name: "row failed", unit: unit, control: control("closed", manifest(drainManifestRow{Index: 1, UnitConvoyID: "gc-20", Status: "failed"})), wantDue: true, wantOutcome: beadmeta.OutcomeFail},
		{name: "row never reached a verdict", unit: unit, control: control("closed", manifest(drainManifestRow{Index: 1, UnitConvoyID: "gc-20", Status: "wired"})), wantDue: true, wantOutcome: beadmeta.OutcomeSkipped},
		{name: "duplicate unit found by its row's key", unit: unit, control: control("closed", manifest(drainManifestRow{Index: 1, UnitKey: "gc-10:unit:1:gc-3", UnitConvoyID: "gc-21", Status: "failed"})), wantDue: true, wantOutcome: beadmeta.OutcomeFail},
		{name: "row the manifest does not record", unit: unit, control: control("closed", manifest(other)), wantDue: true, wantOutcome: beadmeta.OutcomeSkipped},
		{name: "drain closed with no manifest", unit: unit, control: control("closed", ""), wantDue: true, wantOutcome: beadmeta.OutcomeSkipped},
		{name: "drain still open", unit: unit, control: control("open", manifest(drainManifestRow{Index: 1, UnitConvoyID: "gc-20", Status: "succeeded"}))},
		{name: "another control", unit: unit, control: func() beads.Bead { c := control("closed", ""); c.ID = "gc-11"; return c }()},
		{name: "a closed bead that is no drain", unit: unit, control: beads.Bead{ID: controlID, Status: "closed", Metadata: map[string]string{beadmeta.KindMetadataKey: "retry"}}},
		{name: "a convoy that is no drain unit", unit: beads.Bead{ID: "gc-20", Type: "convoy", Metadata: map[string]string{beadmeta.DrainControlIDMetadataKey: controlID}}, control: control("closed", "")},
		{name: "unparseable manifest", unit: unit, control: control("closed", "{not json"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outcome, due, err := DrainUnitConvoyRetirement(tc.unit, tc.control)
			if (err != nil) != tc.wantErr {
				t.Fatalf("DrainUnitConvoyRetirement err = %v, want error %v", err, tc.wantErr)
			}
			if due != tc.wantDue || outcome != tc.wantOutcome {
				t.Fatalf("DrainUnitConvoyRetirement = (%q, %v), want (%q, %v)", outcome, due, tc.wantOutcome, tc.wantDue)
			}
		})
	}
}

// TestDrainUnitConvoyControlID pins which beads are drain unit convoys: a
// convoy of the drain-unit-convoy synthetic kind, the kind a drain mints.
func TestDrainUnitConvoyControlID(t *testing.T) {
	unitMetadata := map[string]string{
		beadmeta.SyntheticKindMetadataKey:  "drain-unit-convoy",
		beadmeta.DrainControlIDMetadataKey: "gc-10",
	}
	if got := DrainUnitConvoyControlID(beads.Bead{Type: "convoy", Metadata: unitMetadata}); got != "gc-10" {
		t.Fatalf("DrainUnitConvoyControlID(unit convoy) = %q, want gc-10", got)
	}
	if got := DrainUnitConvoyControlID(beads.Bead{Type: "task", Metadata: unitMetadata}); got != "" {
		t.Fatalf("DrainUnitConvoyControlID(task carrying the unit metadata) = %q, want empty", got)
	}
	itemRoot := map[string]string{beadmeta.DrainControlIDMetadataKey: "gc-10"}
	if got := DrainUnitConvoyControlID(beads.Bead{Type: "convoy", Metadata: itemRoot}); got != "" {
		t.Fatalf("DrainUnitConvoyControlID(convoy of another kind) = %q, want empty", got)
	}
}

// DrainParentConvoyID reads the convoy a drain took from the records its
// expansion leaves: the gc.drain_parent_convoy_id stamp of an expanded drain,
// the manifest alone for a shared drain that closed with no rows, and nothing
// for a drain that has not started expanding.
func TestDrainParentConvoyIDReadsTheConvoyTheDrainTook(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	opts := func(store *beads.MemStore) ProcessOptions {
		return ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}
	}

	t.Run("expanded separate drain", func(t *testing.T) {
		store, drain := seedDrainWorkflow(t)
		parentID := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"]).Metadata["gc.input_convoy_id"]
		if got := DrainParentConvoyID(drain); got != "" {
			t.Fatalf("DrainParentConvoyID before expansion = %q, want empty", got)
		}
		if _, err := ProcessControl(beadstest.Graph(store), drain, opts(store)); err != nil {
			t.Fatalf("ProcessControl(drain expand): %v", err)
		}
		drain = mustGetBead(t, store, drain.ID)
		if got := drain.Metadata["gc.drain_parent_convoy_id"]; got != parentID {
			t.Fatalf("gc.drain_parent_convoy_id = %q, want %q", got, parentID)
		}
		if got := DrainParentConvoyID(drain); got != parentID {
			t.Fatalf("DrainParentConvoyID = %q, want %q", got, parentID)
		}
	})

	t.Run("shared drain closed with no rows", func(t *testing.T) {
		store := beads.NewMemStore()
		parent, err := store.Create(beads.Bead{Title: "empty parent", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		root, err := store.Create(beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.input_convoy_id":  parent.ID,
		}})
		if err != nil {
			t.Fatal(err)
		}
		drain, err := store.Create(beads.Bead{Title: "drain", Type: "task", Metadata: map[string]string{
			"gc.kind":                   "drain",
			"gc.root_bead_id":           root.ID,
			"gc.drain_context":          "shared",
			"gc.drain_formula":          "drain-item",
			"gc.drain_member_access":    "exclusive",
			"gc.drain_item_single_lane": "true",
		}})
		if err != nil {
			t.Fatal(err)
		}
		result, err := ProcessControl(beadstest.Graph(store), drain, opts(store))
		if err != nil || result.Action != "drain-succeeded" {
			t.Fatalf("ProcessControl(empty shared drain) = %+v, %v; want drain-succeeded", result, err)
		}
		drain = mustGetBead(t, store, drain.ID)
		if got := drain.Metadata["gc.drain_parent_convoy_id"]; got != "" {
			t.Fatalf("gc.drain_parent_convoy_id = %q, want unstamped", got)
		}
		if got := DrainParentConvoyID(drain); got != parent.ID {
			t.Fatalf("DrainParentConvoyID = %q, want the manifest's %q", got, parent.ID)
		}
	})

	t.Run("one record", func(t *testing.T) {
		manifest, err := json.Marshal(drainManifest{Version: 1, Context: "separate", ParentConvoyID: "gc-manifest", Formula: "drain-item"})
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name     string
			metadata map[string]string
			want     string
		}{
			{name: "stamp only", metadata: map[string]string{"gc.drain_parent_convoy_id": "gc-stamp"}, want: "gc-stamp"},
			{name: "manifest only", metadata: map[string]string{drainManifestMetadataKey: string(manifest)}, want: "gc-manifest"},
			{name: "malformed manifest", metadata: map[string]string{drainManifestMetadataKey: "{"}},
			{name: "neither"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := DrainParentConvoyID(beads.Bead{ID: "gc-drain", Metadata: tc.metadata}); got != tc.want {
					t.Fatalf("DrainParentConvoyID = %q, want %q", got, tc.want)
				}
			})
		}
	})
}
