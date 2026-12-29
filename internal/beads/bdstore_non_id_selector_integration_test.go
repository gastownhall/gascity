//go:build integration

package beads_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestRealBdStoreNonIDSelectors runs against the pinned bd binary. A string
// BdStore never addresses as a bead id is answered ErrNotFound by Get and
// refused by a write, whatever bd itself would make of it (bd 1.5 reads a
// selector holding '/' as a path rather than a bead id, one holding '@' as a
// revision pin, and a leading '-' as a flag), while real ids still read and
// write through bd, after "--".
func TestRealBdStoreNonIDSelectors(t *testing.T) {
	s, dir := newConditionalIntegrationBdStore(t)
	runner := newConditionalIntegrationRunner(t, dir)
	for _, sel := range pathOrPinnedSelectors {
		// Only the path and pinned shapes are shown to bd raw: a flag-shaped
		// one would reach bd as a flag.
		out, err := runner(dir, "bd", "show", "--json", sel)
		t.Logf("bd show --json %s: err=%v out=%s", sel, err, out)
	}
	for _, sel := range nonIDSelectors {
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
	other, err := s.Create(beads.Bead{Title: "other"})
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
	found, unresolved, err := s.GetExactBatch(append([]string{created.ID}, nonIDSelectors...))
	if err != nil || found[created.ID].ID != created.ID || !slices.Equal(unresolved, nonIDSelectors) {
		t.Fatalf("GetExactBatch = %v, %v, %v", found, unresolved, err)
	}
	if err := s.DepAdd(other.ID, created.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	deps, err := s.DepList(other.ID, "")
	if err != nil || len(deps) != 1 || deps[0].DependsOnID != created.ID {
		t.Fatalf("DepList(%q) = %v, %v", other.ID, deps, err)
	}
	if err := s.DepRemove(other.ID, created.ID); err != nil {
		t.Fatalf("DepRemove: %v", err)
	}
	n, err := s.CloseAll([]string{created.ID, "rig/agent.name"},
		map[string]string{"close_reason": "integration close reason"})
	if n != 1 || !errors.Is(err, beads.ErrNotBeadID) {
		t.Fatalf("CloseAll = %d, %v; want 1 closed and ErrNotBeadID", n, err)
	}
	if err := s.Reopen(created.ID); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if err := s.DeleteBatch([]string{created.ID, other.ID}); err != nil {
		t.Fatalf("DeleteBatch: %v", err)
	}
	if _, err := s.Get(created.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get after DeleteBatch = %v, want ErrNotFound", err)
	}
}
