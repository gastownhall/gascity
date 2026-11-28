package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/formulatest"
)

// A drain materializes one item workflow per convoy member: that workflow is
// work derived from the member, so the member's claimant exclusions — unioned
// with the run root's — must gate it (the AGENTS.md layering invariant). An
// identity excluded on the member must not be able to claim the item's steps
// just because the drain re-materialized the work under a fresh root.
func TestProcessDrainCarriesExclusionsToItemWorkflow(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	root := mustGetBead(t, store, drain.Metadata["gc.root_bead_id"])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata[beadmeta.InputConvoyIDMetadataKey], false)
	if err != nil {
		t.Fatalf("convoycore.Members: %v", err)
	}
	if len(members) < 2 {
		t.Fatalf("seed drain convoy has %d members, want 2", len(members))
	}
	// The run root excludes alice; the first member excludes bob (and alice
	// again — the overlap must dedupe, not duplicate).
	if err := store.SetMetadata(root.ID, beadmeta.ExcludeClaimantsMetadataKey, "alice"); err != nil {
		t.Fatalf("SetMetadata(root exclusions): %v", err)
	}
	if err := store.SetMetadata(members[0].ID, beadmeta.ExcludeClaimantsMetadataKey, "bob, alice"); err != nil {
		t.Fatalf("SetMetadata(member exclusions): %v", err)
	}
	if err := store.SetMetadata(root.ID, beadmeta.InitiatorMetadataKey, "launcher"); err != nil {
		t.Fatalf("SetMetadata(root initiator): %v", err)
	}

	if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
		t.Fatalf("ProcessControl(drain expand): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	rows := make(map[string]string, len(manifest.Rows)) // member ID -> item root ID
	for _, row := range manifest.Rows {
		rows[row.MemberID] = row.ItemRootID
	}
	firstRoot := mustGetBead(t, store, rows[members[0].ID])
	if got := firstRoot.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("first item root gc.exclude_claimants = %q, want %q (member bob unions with run-root alice)", got, "alice,bob")
	}
	if got := firstRoot.Metadata[beadmeta.InitiatorMetadataKey]; got != "launcher" {
		t.Fatalf("first item root gc.initiator = %q, want launcher (initiator inheritance is unchanged)", got)
	}
	workStep := mustFindDrainItemWorkStep(t, store, rows[members[0].ID])
	if got := workStep.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("first item work step gc.exclude_claimants = %q, want %q (every step under the item root inherits it)", got, "alice,bob")
	}
	// The second member carries no exclusion of its own: its item workflow
	// inherits only the run root's — the union is per-member, not global.
	secondRoot := mustGetBead(t, store, rows[members[1].ID])
	if got := secondRoot.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice" {
		t.Fatalf("second item root gc.exclude_claimants = %q, want %q (run-root set only)", got, "alice")
	}
}
