package dispatch

import (
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// The three launch-facing half-products of cross_store_gate.go: the pending
// gate a launcher mints before its owner exists (NewPendingCrossStoreGate),
// adoption (AdoptCrossStoreGate), and retirement of a gate its launch never
// took (RetireCrossStoreGate). A sling `--on` a split city uses them to hold a
// workflow's steps back behind its input's work-store blockers.

// TestPendingCrossStoreGateShape: the pending gate is exactly NewCrossStoreGate's
// bead minus the parts that need an owner — same type, label, title and blocker
// metadata, no id (the store mints it), no owner, no root.
func TestPendingCrossStoreGateShape(t *testing.T) {
	graph := sqliteGraphStore(t)
	owner := newGateControl(t, graph)
	want := NewCrossStoreGate(beadstest.Graph(graph), owner, "gc-9")
	got := NewPendingCrossStoreGate("gc-9")
	if got.ID != "" {
		t.Errorf("pending gate id = %q, want empty: the store mints it", got.ID)
	}
	if got.Type != want.Type || got.Title != want.Title {
		t.Errorf("pending gate type/title = %q/%q, want %q/%q", got.Type, got.Title, want.Type, want.Title)
	}
	if !slices.Equal(got.Labels, want.Labels) {
		t.Errorf("pending gate labels = %v, want %v", got.Labels, want.Labels)
	}
	if got.Metadata[beadmeta.CrossStoreBlockerMetadataKey] != want.Metadata[beadmeta.CrossStoreBlockerMetadataKey] {
		t.Errorf("pending gate blocker = %q, want %q",
			got.Metadata[beadmeta.CrossStoreBlockerMetadataKey], want.Metadata[beadmeta.CrossStoreBlockerMetadataKey])
	}
	for _, key := range []string{beadmeta.CrossStoreGateOwnerMetadataKey, beadmeta.RootBeadIDMetadataKey} {
		if v, ok := got.Metadata[key]; ok {
			t.Errorf("pending gate carries %s=%q; the owner does not exist yet", key, v)
		}
	}
}

// TestAdoptCrossStoreGateStampsOwnerRootAndScope: adoption is one batch write
// that stamps the owner, the root the gate's subtree closes with, and the
// owner's gc.root_store_ref when it carries one — and writes no scope key
// when the owner carries none.
func TestAdoptCrossStoreGateStampsOwnerRootAndScope(t *testing.T) {
	for name, graph := range map[string]beads.Store{
		"minted id": beads.NewMemStoreFrom(1000, nil, nil),
		"pinned id": sqliteGraphStore(t),
	} {
		t.Run(name, func(t *testing.T) {
			gate, err := graph.Create(NewPendingCrossStoreGate("gc-9"))
			if err != nil {
				t.Fatalf("minting the pending gate: %v", err)
			}
			owner, err := graph.Create(beads.Bead{
				Title:    "workflow root",
				Type:     "task",
				Metadata: map[string]string{beadmeta.RootStoreRefMetadataKey: "rig:west"},
			})
			if err != nil {
				t.Fatalf("minting the owner: %v", err)
			}
			if err := AdoptCrossStoreGate(beadstest.Graph(graph), gate.ID, owner); err != nil {
				t.Fatalf("AdoptCrossStoreGate: %v", err)
			}
			got := mustGetBead(t, graph, gate.ID)
			if v := got.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey]; v != owner.ID {
				t.Errorf("gate owner = %q, want %q", v, owner.ID)
			}
			if v := got.Metadata[beadmeta.RootBeadIDMetadataKey]; v != owner.ID {
				t.Errorf("gate root = %q, want the owner root %q (the owner carries no root of its own)", v, owner.ID)
			}
			if v := got.Metadata[beadmeta.RootStoreRefMetadataKey]; v != "rig:west" {
				t.Errorf("gate root_store_ref = %q, want the owner's %q", v, "rig:west")
			}

			// An owner carrying no scope writes no scope key.
			gate2, err := graph.Create(NewPendingCrossStoreGate("gc-10"))
			if err != nil {
				t.Fatalf("minting the second pending gate: %v", err)
			}
			plainOwner, err := graph.Create(beads.Bead{Title: "scoped root", Type: "task"})
			if err != nil {
				t.Fatalf("minting the unscoped owner: %v", err)
			}
			if err := AdoptCrossStoreGate(beadstest.Graph(graph), gate2.ID, plainOwner); err != nil {
				t.Fatalf("AdoptCrossStoreGate (unscoped owner): %v", err)
			}
			got2 := mustGetBead(t, graph, gate2.ID)
			if v, ok := got2.Metadata[beadmeta.RootStoreRefMetadataKey]; ok {
				t.Errorf("gate root_store_ref = %q on an owner that carries none", v)
			}
		})
	}
}

// TestAdoptCrossStoreGateIsOneBatchWrite: adoption writes the owner, the root
// and the scope in one SetMetadataBatch — never a bare SetMetadata per key,
// so no failure between two writes can leave a half-adopted gate.
func TestAdoptCrossStoreGateIsOneBatchWrite(t *testing.T) {
	inner := beads.NewMemStore()
	rec := beadstest.NewOpRecordingStore(inner)
	gate, err := rec.Create(NewPendingCrossStoreGate("gc-9"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := rec.Create(beads.Bead{Title: "workflow root", Type: "task", Metadata: map[string]string{beadmeta.RootStoreRefMetadataKey: "rig:west"}})
	if err != nil {
		t.Fatal(err)
	}
	rec.Reset() // so only adoption's writes are counted
	if err := AdoptCrossStoreGate(beadstest.Graph(rec), gate.ID, owner); err != nil {
		t.Fatalf("AdoptCrossStoreGate: %v", err)
	}
	var batches, singles int
	for _, op := range rec.Ops() {
		switch op.Kind {
		case beadstest.OpSetMetadataBatch:
			batches++
		case beadstest.OpSetMetadata:
			singles++
		}
	}
	if batches != 1 || singles != 0 {
		t.Fatalf("adoption wrote %d batch and %d single metadata writes; want exactly one batch write", batches, singles)
	}
}

// TestRetireCrossStoreGateClosesLikeTheController: a retired minted gate is
// closed, reads as the controller's own close, and a second retire over it
// neither errors nor rewrites.
func TestRetireCrossStoreGateClosesLikeTheController(t *testing.T) {
	graph := beads.NewMemStoreFrom(1000, nil, nil)
	gate, err := graph.Create(NewPendingCrossStoreGate("gc-9"))
	if err != nil {
		t.Fatal(err)
	}
	if err := RetireCrossStoreGate(beadstest.Graph(graph), gate.ID, "launch failed"); err != nil {
		t.Fatalf("RetireCrossStoreGate: %v", err)
	}
	got := mustGetBead(t, graph, gate.ID)
	if got.Status != "closed" {
		t.Fatalf("retired gate is %s, want closed", got.Status)
	}
	if !IsControllerClosedCrossStoreGate(got) {
		t.Errorf("retired gate does not read as a controller close: state=%q close_reason=%q",
			got.Metadata[beadmeta.CrossStoreGateStateMetadataKey], got.Metadata["close_reason"])
	}
	if err := RetireCrossStoreGate(beadstest.Graph(graph), gate.ID, "launch failed"); err != nil {
		t.Fatalf("retiring an already-retired gate: %v", err)
	}
}

// TestOwnerlessCrossStoreGateReleasesOnBlockerOnly: the window between mint
// and adoption is safe because the pass judges an ownerless gate by its
// blocker alone — it releases only when the blocker really releases, and a
// gone owner retires nothing.
func TestOwnerlessCrossStoreGateReleasesOnBlockerOnly(t *testing.T) {
	graph := beads.NewMemStoreFrom(1000, nil, nil)
	work := beads.NewMemStore()
	work.HonorExplicitIDs = true
	if _, err := work.Create(beads.Bead{ID: "gc-7", Title: "blocker", Type: "task"}); err != nil {
		t.Fatal(err)
	}
	gate, err := graph.Create(NewPendingCrossStoreGate("gc-7"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work))
	if err != nil || len(report.Released) != 0 {
		t.Fatalf("release with the blocker open = %+v, %v; want nothing released", report, err)
	}
	if got := mustGetBead(t, graph, gate.ID); got.Status != "open" {
		t.Fatalf("gate is %s with its blocker open, want open", got.Status)
	}
	if err := work.Close("gc-7"); err != nil {
		t.Fatal(err)
	}
	report, err = ReleaseCrossStoreGates(beadstest.Graph(graph), storesResolver(work))
	if err != nil || !slices.Equal(report.Released, []string{gate.ID}) {
		t.Fatalf("release with the blocker closed = %+v, %v; want gate %s released", report, err, gate.ID)
	}
	got := mustGetBead(t, graph, gate.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.CrossStoreGateStateMetadataKey] != CrossStoreGateStateReleased {
		t.Fatalf("gate is %s state=%q, want closed %q", got.Status, got.Metadata[beadmeta.CrossStoreGateStateMetadataKey], CrossStoreGateStateReleased)
	}
}
