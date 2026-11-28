package dispatch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/formulatest"
)

// createdSince returns every bead in store whose ID is not in before.
func createdSince(t *testing.T, store beads.Store, before map[string]bool) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	var out []beads.Bead
	for _, b := range all {
		if !before[b.ID] {
			out = append(out, b)
		}
	}
	return out
}

func beadIDSet(t *testing.T, store beads.Store) map[string]bool {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	ids := make(map[string]bool, len(all))
	for _, b := range all {
		ids[b.ID] = true
	}
	return ids
}

// The retry control's next attempt inherits the workflow's exclusion (carried
// on the control bead) on every bead it creates, the executable attempt root
// included, alongside the attempt step's own authored members.
func TestRetryAttemptInheritsRootExclusion(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	root := mustCreate(t, store, beads.Bead{
		Title: "workflow",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
			beadmeta.ExcludeClaimantsMetadataKey: "alice",
		},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "review",
		Metadata: map[string]string{
			"gc.kind":                            "retry",
			"gc.root_bead_id":                    root.ID,
			"gc.step_ref":                        "mol-test.review",
			"gc.step_id":                         "review",
			"gc.max_attempts":                    "3",
			"gc.on_exhausted":                    "hard_fail",
			"gc.source_step_spec":                `{"id":"review","title":"Review","type":"task","metadata":{"gc.exclude_claimants":"bob"},"retry":{"max_attempts":3}}`,
			"gc.control_epoch":                   "1",
			beadmeta.ExcludeClaimantsMetadataKey: "alice",
		},
	})
	attempt1 := mustCreate(t, store, beads.Bead{
		Title: "review attempt 1",
		Metadata: map[string]string{
			"gc.root_bead_id":                    root.ID,
			"gc.step_ref":                        "mol-test.review.attempt.1",
			"gc.attempt":                         "1",
			"gc.outcome":                         "fail",
			"gc.failure_class":                   "transient",
			"gc.failure_reason":                  "rate_limited",
			beadmeta.ExcludeClaimantsMetadataKey: "alice,bob",
		},
	})
	mustClose(t, store, attempt1.ID)
	mustDep(t, store, control.ID, attempt1.ID, "blocks")
	before := beadIDSet(t, store)

	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl: %v", err)
	}
	if result.Action != "retry" {
		t.Fatalf("action = %q, want retry", result.Action)
	}
	created := createdSince(t, store, before)
	if len(created) == 0 {
		t.Fatal("retry created no attempt beads")
	}
	sawAuthored := false
	for _, b := range created {
		got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]
		if !beadmeta.ExcludesClaimant(b.Metadata, "alice") {
			t.Errorf("attempt bead %s (%q, step_ref %q) %s = %q, want it to exclude alice",
				b.ID, b.Title, b.Metadata["gc.step_ref"], beadmeta.ExcludeClaimantsMetadataKey, got)
		}
		if got == "alice,bob" {
			sawAuthored = true
		}
	}
	if !sawAuthored {
		t.Fatalf("no attempt bead carries alice,bob; the attempt step's authored member was lost: %+v", created)
	}
}

// Every fragment bead a fan-out spawns under a workflow root carries the
// root's exclusion, alongside a template's own authored members.
func TestFanoutFragmentInheritsRootExclusion(t *testing.T) {
	t.Parallel()

	cityPath, sessions, _ := namedWorkerSessionCity(t)
	expansion := `
formula = "expansion-review"
type = "expansion"
version = 2
contract = "graph.v2"

[[template]]
id = "{target}.review"
title = "Review {reviewer}"
metadata = { "gc.run_target" = "{reviewer}", "gc.exclude_claimants" = "bob" }

[[template]]
id = "{target}.recheck"
title = "Recheck {reviewer}"
metadata = { "gc.run_target" = "{reviewer}" }
retry = { max_attempts = 2 }
`
	if err := os.WriteFile(filepath.Join(cityPath, "expansion-review.toml"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion formula: %v", err)
	}

	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                            "workflow",
			"gc.formula_contract":                "graph.v2",
			beadmeta.ExcludeClaimantsMetadataKey: "alice",
		},
	})
	source := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "survey",
		Type:   "task",
		Status: "closed",
		Metadata: map[string]string{
			"gc.root_bead_id":                    workflow.ID,
			"gc.step_ref":                        "demo.survey",
			"gc.outcome":                         "pass",
			"gc.output_json":                     `{"items":[{"name":"worker"}]}`,
			beadmeta.ExcludeClaimantsMetadataKey: "alice",
		},
	})
	fanout := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Expand fanout for survey",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                            "fanout",
			"gc.root_bead_id":                    workflow.ID,
			"gc.control_for":                     "demo.survey",
			"gc.execution_routed_to":             "worker",
			"gc.for_each":                        "output.items",
			"gc.bond":                            "expansion-review",
			"gc.bond_vars":                       `{"reviewer":"{item.name}"}`,
			"gc.fanout_mode":                     "parallel",
			beadmeta.ExcludeClaimantsMetadataKey: "alice",
		},
	})
	mustDepAdd(t, store, fanout.ID, source.ID, "blocks")
	before := beadIDSet(t, store)

	result, err := ProcessControl(beadstest.Graph(store), fanout, ProcessOptions{
		Work:               beadstest.Work(store),
		Sessions:           beadstest.Sessions(sessions),
		CityPath:           cityPath,
		FormulaSearchPaths: []string{cityPath},
	})
	if err != nil {
		t.Fatalf("ProcessControl(fanout spawn): %v", err)
	}
	if !result.Processed || result.Action != "fanout-spawn" {
		t.Fatalf("result = %+v, want processed fanout-spawn", result)
	}
	created := createdSince(t, store, before)
	if len(created) < 2 {
		t.Fatalf("fan-out created %d beads, want the fragment's steps", len(created))
	}
	for _, b := range created {
		if !beadmeta.ExcludesClaimant(b.Metadata, "alice") {
			t.Errorf("fragment bead %s (%q, step_ref %q) %s = %q, want it to exclude alice",
				b.ID, b.Title, b.Metadata["gc.step_ref"], beadmeta.ExcludeClaimantsMetadataKey, b.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
		}
	}
	review := findAttemptByRef(t, store, workflow.ID, "expansion-review.demo.survey.item.1.review")
	if got := review.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("review fragment bead %s = %q, want alice,bob", beadmeta.ExcludeClaimantsMetadataKey, got)
	}
}

// Every item workflow a drain instantiates excludes the union of the run
// root's and its member's claimants, on the item root and on every bead
// materialized under it, in both the separate and the shared drain contexts.
func TestDrainItemWorkflowInheritsRunAndMemberExclusions(t *testing.T) {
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
			if err := store.SetMetadata(drain.Metadata[beadmeta.RootBeadIDMetadataKey], beadmeta.ExcludeClaimantsMetadataKey, "alice"); err != nil {
				t.Fatalf("SetMetadata(root exclusion): %v", err)
			}
			if len(tc.metadata) > 0 {
				if err := store.SetMetadataBatch(drain.ID, tc.metadata); err != nil {
					t.Fatalf("SetMetadataBatch(drain): %v", err)
				}
			}
			members := drainMemberIDs(t, store, drain)
			if err := store.SetMetadata(members[0], beadmeta.ExcludeClaimantsMetadataKey, "bob"); err != nil {
				t.Fatalf("SetMetadata(member exclusion): %v", err)
			}
			want := map[string]string{members[0]: "alice,bob", members[1]: "alice"}

			if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
				t.Fatalf("ProcessControl(drain expand): %v", err)
			}
			all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
			if err != nil {
				t.Fatalf("list beads: %v", err)
			}
			created := 0
			for _, row := range mustDrainManifest(t, mustGetBead(t, store, drain.ID)).Rows {
				if row.ItemRootID == "" {
					continue
				}
				created++
				wantExclusion, ok := want[row.MemberID]
				if !ok {
					t.Fatalf("manifest row names unexpected member %q", row.MemberID)
				}
				for _, b := range all {
					if b.ID != row.ItemRootID && b.Metadata[beadmeta.RootBeadIDMetadataKey] != row.ItemRootID {
						continue
					}
					if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != wantExclusion {
						t.Errorf("item bead %s (%q) for member %s %s = %q, want %q",
							b.ID, b.Title, row.MemberID, beadmeta.ExcludeClaimantsMetadataKey, got, wantExclusion)
					}
				}
			}
			if created == 0 {
				t.Fatalf("drain %s materialized no item roots", drain.ID)
			}
		})
	}
}

// drainMemberIDs returns the tracked members of the drain's input convoy.
func drainMemberIDs(t *testing.T, store *beads.MemStore, drain beads.Bead) []string {
	t.Helper()
	root := mustGetBead(t, store, drain.Metadata[beadmeta.RootBeadIDMetadataKey])
	convoyID := root.Metadata["gc.input_convoy_id"]
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, convoyID, false)
	if err != nil {
		t.Fatalf("convoy members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("convoy %s has %d members, want 2", convoyID, len(members))
	}
	return []string{members[0].ID, members[1].ID}
}
