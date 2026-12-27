//go:build integration

package beads_test

import (
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestRealBdStoreNonIDSelectors runs against the pinned bd binary. A string
// that cannot be a bead id is answered ErrNotFound by Get and refused by a
// write, whatever bd show itself would answer for it (bd 1.5 refuses a "/"
// selector as a BDP path id and an "ID@REV" selector as a revision pin), while
// real ids still read and write through bd.
func TestRealBdStoreNonIDSelectors(t *testing.T) {
	s, dir := newConditionalIntegrationBdStore(t)
	runner := newConditionalIntegrationRunner(t, dir)
	for _, sel := range nonIDSelectors {
		out, err := runner(dir, "bd", "show", "--json", sel)
		t.Logf("bd show --json %s: err=%v out=%s", sel, err, out)

		if _, err := s.Get(sel); !errors.Is(err, beads.ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", sel, err)
		}
		if err := s.SetMetadata(sel, "k", "v"); !errors.Is(err, beads.ErrNotBeadID) {
			t.Errorf("SetMetadata(%q) = %v, want ErrNotBeadID", sel, err)
		}
	}

	created, err := s.Create(beads.Bead{Title: "real"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.SetMetadata(created.ID, "k", "v"); err != nil {
		t.Fatalf("SetMetadata(%q): %v", created.ID, err)
	}
	got, err := s.Get(created.ID)
	if err != nil || got.ID != created.ID || got.Metadata["k"] != "v" {
		t.Fatalf("Get(%q) = %+v, %v", created.ID, got, err)
	}
	found, unresolved, err := s.GetExactBatch([]string{created.ID, "rig/agent.name"})
	if err != nil || found[created.ID].ID != created.ID || len(unresolved) != 1 || unresolved[0] != "rig/agent.name" {
		t.Fatalf("GetExactBatch = %v, %v, %v", found, unresolved, err)
	}
}
