package coordclass

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// A cross-store gate — including one minted before its owning workflow root
// exists, so carrying no workflow metadata — is graph class: it is minted in
// the graph binding and holds graph.v2 topology behind a blocker held in
// another store, and a strict split store refuses any other class's write.
func TestClassifyCrossStoreGateIsGraph(t *testing.T) {
	pending := beads.Bead{
		Type:   "gate",
		Labels: []string{"gc:cross-store-gate"},
	}
	if got := Classify(pending); got != ClassGraph {
		t.Errorf("Classify(pending cross-store gate) = %s, want %s", got, ClassGraph)
	}
	if got := ClassifyAt(pending, GenerationLegacy); got != ClassGraph {
		t.Errorf("ClassifyAt(pending cross-store gate, legacy) = %s, want %s: the shape is new, no generation may re-read it as work", got, ClassGraph)
	}
	owned := beads.Bead{
		Type:     "gate",
		Labels:   []string{"gc:cross-store-gate"},
		Metadata: map[string]string{"gc.root_bead_id": "gcg-9"},
	}
	if got := Classify(owned); got != ClassGraph {
		t.Errorf("Classify(owned cross-store gate) = %s, want %s", got, ClassGraph)
	}
}
