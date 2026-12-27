package beads_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// nonIDSelectors are strings that cannot be bead ids: a rig-qualified session
// name, slash-qualified names (one with a leading "/"), and a revision-shaped
// one. bd 1.5 reads "/" as a BDP path id and "@" as a revision pin.
var nonIDSelectors = []string{"rig/agent.name", "a/b", "/x/y", "x@y"}

// noBdExecStore returns a BdStore whose runner fails the test on any bd exec.
func noBdExecStore(t *testing.T) *beads.BdStore {
	t.Helper()
	return beads.NewBdStore(t.TempDir(), func(_, name string, args ...string) ([]byte, error) {
		t.Errorf("ran %s %s, want no bd exec for a selector that cannot be a bead id", name, strings.Join(args, " "))
		return nil, errors.New("unexpected bd exec")
	})
}

func TestBdStoreReadsAnswerNonIDSelectorsAsAbsentWithoutBd(t *testing.T) {
	for _, sel := range nonIDSelectors {
		t.Run(sel, func(t *testing.T) {
			s := noBdExecStore(t)
			if _, err := s.Get(sel); !errors.Is(err, beads.ErrNotFound) || !errors.Is(err, beads.ErrNotBeadID) {
				t.Errorf("Get(%q) = %v, want ErrNotFound (ErrNotBeadID)", sel, err)
			}
			found, unresolved, err := s.GetExactBatch([]string{sel})
			if err != nil || len(found) != 0 || !slices.Equal(unresolved, []string{sel}) {
				t.Errorf("GetExactBatch([%q]) = %v, %v, %v; want no rows, %q unresolved", sel, found, unresolved, err, sel)
			}
			if deps, err := s.DepList(sel, ""); err != nil || len(deps) != 0 {
				t.Errorf("DepList(%q) = %v, %v; want no deps", sel, deps, err)
			}
			if deps, err := s.DepList(sel, "up"); err != nil || len(deps) != 0 {
				t.Errorf("DepList(%q, up) = %v, %v; want no deps", sel, deps, err)
			}
			if deps, err := s.DepListBatch([]string{sel}); err != nil || len(deps) != 0 {
				t.Errorf("DepListBatch([%q]) = %v, %v; want no deps", sel, deps, err)
			}
			if kids, err := s.ChildrenOfAny([]string{sel}); err != nil || len(kids) != 0 {
				t.Errorf("ChildrenOfAny([%q]) = %v, %v; want no children", sel, kids, err)
			}
		})
	}
}

// writeVerbs is every BdStore write that hands bd a bead id positionally.
var writeVerbs = []struct {
	name string
	run  func(s *beads.BdStore, id string) error
}{
	{"Update", func(s *beads.BdStore, id string) error {
		title := "t"
		return s.Update(id, beads.UpdateOpts{Title: &title})
	}},
	{"UpdateReporting", func(s *beads.BdStore, id string) error {
		title := "t"
		_, err := s.UpdateReporting(id, beads.UpdateOpts{Title: &title})
		return err
	}},
	{"Claim", func(s *beads.BdStore, id string) error { _, _, err := s.Claim(id); return err }},
	{"UpdateAll", func(s *beads.BdStore, id string) error {
		title := "t"
		_, err := s.UpdateAll([]string{"tst-1", id}, beads.UpdateOpts{Title: &title})
		return err
	}},
	{"SetMetadata", func(s *beads.BdStore, id string) error { return s.SetMetadata(id, "k", "v") }},
	{"SetMetadataBatch", func(s *beads.BdStore, id string) error {
		return s.SetMetadataBatch(id, map[string]string{"k": "v"})
	}},
	{"CloseAll", func(s *beads.BdStore, id string) error {
		_, err := s.CloseAll([]string{"tst-1", id}, map[string]string{"close_reason": "done"})
		return err
	}},
	{"CloseAll without metadata", func(s *beads.BdStore, id string) error {
		_, err := s.CloseAll([]string{id, "tst-1"}, nil)
		return err
	}},
	{"CloseAllWithReason", func(s *beads.BdStore, id string) error {
		_, err := s.CloseAllWithReason([]string{id}, "done")
		return err
	}},
	{"Close", func(s *beads.BdStore, id string) error { return s.Close(id) }},
	{"CloseWithReason", func(s *beads.BdStore, id string) error { return s.CloseWithReason(id, "done") }},
	{"Reopen", func(s *beads.BdStore, id string) error { return s.Reopen(id) }},
	{"Delete", func(s *beads.BdStore, id string) error { return s.Delete(id) }},
	{"DeleteBatch", func(s *beads.BdStore, id string) error { return s.DeleteBatch([]string{"tst-1", id}) }},
	{"DepAdd issue", func(s *beads.BdStore, id string) error { return s.DepAdd(id, "tst-1", "blocks") }},
	{"DepAdd target", func(s *beads.BdStore, id string) error { return s.DepAdd("tst-1", id, "blocks") }},
	{"DepRemove issue", func(s *beads.BdStore, id string) error { return s.DepRemove(id, "tst-1") }},
	{"DepRemove target", func(s *beads.BdStore, id string) error { return s.DepRemove("tst-1", id) }},
	{"UpdateIfMatch", func(s *beads.BdStore, id string) error {
		title := "t"
		return s.UpdateIfMatch(id, 1, beads.UpdateOpts{Title: &title})
	}},
	{"CloseIfMatch", func(s *beads.BdStore, id string) error { return s.CloseIfMatch(id, 1) }},
	{"DeleteIfMatch", func(s *beads.BdStore, id string) error { return s.DeleteIfMatch(id, 1) }},
	{"CompareAndSetMetadataKey", func(s *beads.BdStore, id string) error {
		_, err := s.CompareAndSetMetadataKey(id, "k", "", "v")
		return err
	}},
	{"ReleaseIfCurrent", func(s *beads.BdStore, id string) error {
		_, err := s.ReleaseIfCurrent(id, "worker")
		return err
	}},
	{"TransferIfCurrent", func(s *beads.BdStore, id string) error {
		_, err := s.TransferIfCurrent(id, "worker", "other")
		return err
	}},
	{"UpdateIfAssignment", func(s *beads.BdStore, id string) error {
		title := "t"
		_, err := s.UpdateIfAssignment(id, "in_progress", "worker", beads.UpdateOpts{Title: &title})
		return err
	}},
	{"Tx Update", func(s *beads.BdStore, id string) error {
		return s.Tx("test", func(tx beads.Tx) error {
			title := "t"
			return tx.Update(id, beads.UpdateOpts{Title: &title})
		})
	}},
	{"Tx Close", func(s *beads.BdStore, id string) error {
		return s.Tx("test", func(tx beads.Tx) error { return tx.Close(id) })
	}},
}

func TestBdStoreWritesRefuseNonIDSelectorsWithoutBd(t *testing.T) {
	for _, verb := range writeVerbs {
		for _, sel := range nonIDSelectors {
			t.Run(verb.name+"/"+sel, func(t *testing.T) {
				err := verb.run(noBdExecStore(t), sel)
				if !errors.Is(err, beads.ErrNotBeadID) || !errors.Is(err, beads.ErrNotFound) {
					t.Fatalf("%s(%q) = %v, want ErrNotBeadID wrapping ErrNotFound", verb.name, sel, err)
				}
				if want := `"` + sel + `" is not a bead id`; !strings.Contains(err.Error(), want) {
					t.Fatalf("%s(%q) error %q does not say %s", verb.name, sel, err, want)
				}
			})
		}
	}
}

// recordingFakeBd is a fake bd that records every argv it runs.
type recordingFakeBd struct {
	fake *beadstest.FakeBd
	mu   sync.Mutex
	argv [][]string
}

func (r *recordingFakeBd) run(dir, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	r.argv = append(r.argv, append([]string(nil), args...))
	r.mu.Unlock()
	return r.fake.Run(dir, name, args...)
}

func (r *recordingFakeBd) handed(sel string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, argv := range r.argv {
		if slices.Contains(argv, sel) {
			return true
		}
	}
	return false
}

// TestBdStoreRealIDsStillReachBd checks that real ids, plain and child, still
// run through bd, and that a batch read asks bd only about its real ids.
func TestBdStoreRealIDsStillReachBd(t *testing.T) {
	rec := &recordingFakeBd{fake: beadstest.NewFakeBd()}
	s := beads.NewBdStore("/fake-bd", rec.run)
	parent, err := s.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	child, err := s.Create(beads.Bead{Title: "child", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	for _, id := range []string{parent.ID, child.ID} {
		got, err := s.Get(id)
		if err != nil || got.ID != id {
			t.Fatalf("Get(%q) = %+v, %v", id, got, err)
		}
	}
	if err := s.SetMetadata(parent.ID, "k", "v"); err != nil {
		t.Fatalf("SetMetadata(%q): %v", parent.ID, err)
	}
	if got, err := s.Get(parent.ID); err != nil || got.Metadata["k"] != "v" {
		t.Fatalf("Get after SetMetadata = %+v, %v", got, err)
	}

	found, unresolved, err := s.GetExactBatch([]string{parent.ID, "rig/agent.name", child.ID, "x@y"})
	if err != nil {
		t.Fatalf("GetExactBatch: %v", err)
	}
	if len(found) != 2 || found[parent.ID].ID != parent.ID || found[child.ID].ID != child.ID {
		t.Fatalf("GetExactBatch found = %v, want %s and %s", found, parent.ID, child.ID)
	}
	if !slices.Equal(unresolved, []string{"rig/agent.name", "x@y"}) {
		t.Fatalf("GetExactBatch unresolved = %v, want [rig/agent.name x@y]", unresolved)
	}
	kids, err := s.ChildrenOfAny([]string{parent.ID, "a/b"})
	if err != nil || len(kids) != 1 || kids[0].ID != child.ID {
		t.Fatalf("ChildrenOfAny = %v, %v; want [%s]", kids, err, child.ID)
	}
	if deps, err := s.DepListBatch([]string{child.ID, "a/b"}); err != nil || len(deps[child.ID]) != 1 {
		t.Fatalf("DepListBatch = %v, %v; want the parent edge of %s", deps, err, child.ID)
	}
	for _, sel := range nonIDSelectors {
		if rec.handed(sel) {
			t.Fatalf("bd was handed %q, which cannot be a bead id", sel)
		}
	}

	if err := s.Close(child.ID); err != nil {
		t.Fatalf("Close(%q): %v", child.ID, err)
	}
	if got, err := s.Get(child.ID); err != nil || got.Status != "closed" {
		t.Fatalf("Get after Close = %+v, %v", got, err)
	}
}

// TestBdStoreReadyNeverLooksUpANonIDBlocker: a ready row whose blocks edges
// include targets that cannot be bead ids, next to a real blocker. Such a
// target is never handed to bd show (bd 1.5 refuses a "/" selector mixed with
// bd IDs, and a revision-pinned one), so it cannot fail the work-outcome
// lookup, and Ready still answers; the real blocker is still read.
func TestBdStoreReadyNeverLooksUpANonIDBlocker(t *testing.T) {
	var looked []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		looked = append(looked, call)
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", call)
		}
		switch args[0] {
		case "ready":
			return []byte(`[
				{"id":"bd-dependent","title":"dependent","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z",
				 "dependency_count":5,
				 "dependencies":[
					{"issue_id":"bd-dependent","depends_on_id":"bd-blocker","type":"blocks"},
					{"issue_id":"bd-dependent","depends_on_id":"rig/agent.name","type":"blocks"},
					{"issue_id":"bd-dependent","depends_on_id":"a/b","type":"blocks"},
					{"issue_id":"bd-dependent","depends_on_id":"/x/y","type":"blocks"},
					{"issue_id":"bd-dependent","depends_on_id":"x@y","type":"blocks"}]}
			]`), nil
		case "show":
			for _, a := range args[1:] {
				if strings.Contains(a, "/") {
					return nil, errors.New(`path ids (with "/") cannot be mixed with bd IDs or --id in one bd show`)
				}
				if strings.Contains(a, "@") {
					return nil, fmt.Errorf("%s pins revision, but bd IDs have no pinned reads", a)
				}
			}
			return []byte(`[{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z"}]`), nil
		case "query":
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", call)
	}
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatalf("Ready() = %v; a blocks target that cannot be a bead id must not fail the lookup", err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]", got)
	}
	sawBlocker := false
	for _, call := range looked {
		if strings.HasPrefix(call, "bd ready") {
			continue
		}
		for _, sel := range nonIDSelectors {
			if strings.Contains(call, sel) {
				t.Errorf("Ready() ran %q: %q cannot be a bead id and is never read", call, sel)
			}
		}
		sawBlocker = sawBlocker || strings.Contains(call, "bd-blocker")
	}
	if !sawBlocker {
		t.Errorf("Ready() ran %q, never reading the real blocker bd-blocker", looked)
	}
}

// TestBdStoreCloseAllRefusesABatchHoldingANonIDWithoutBd: a close batch that
// holds one id that cannot be a bead id is refused whole before any bd runs,
// so neither the metadata pre-write, the batch close nor the per-id fallback
// is handed it, and nothing in the batch is written.
func TestBdStoreCloseAllRefusesABatchHoldingANonIDWithoutBd(t *testing.T) {
	rec := &recordingFakeBd{fake: beadstest.NewFakeBd()}
	s := beads.NewBdStore("/fake-bd", rec.run)
	kept, err := s.Create(beads.Bead{Title: "real"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	before := len(rec.argv)
	for _, sel := range nonIDSelectors {
		n, err := s.CloseAll([]string{kept.ID, sel}, map[string]string{"close_reason": "done"})
		if !errors.Is(err, beads.ErrNotBeadID) || n != 0 {
			t.Fatalf("CloseAll([%s %s]) = %d, %v; want 0, ErrNotBeadID", kept.ID, sel, n, err)
		}
		n, err = s.CloseAllWithReason([]string{kept.ID, sel}, "done")
		if !errors.Is(err, beads.ErrNotBeadID) || n != 0 {
			t.Fatalf("CloseAllWithReason([%s %s]) = %d, %v; want 0, ErrNotBeadID", kept.ID, sel, n, err)
		}
	}
	if len(rec.argv) != before {
		t.Fatalf("CloseAll ran bd %v for a refused batch", rec.argv[before:])
	}
	if got, err := s.Get(kept.ID); err != nil || got.Status == "closed" {
		t.Fatalf("Get(%s) = %+v, %v; a refused batch closes nothing", kept.ID, got, err)
	}
	if n, err := s.CloseAll([]string{kept.ID}, map[string]string{"close_reason": "done"}); err != nil || n != 1 {
		t.Fatalf("CloseAll([%s]) = %d, %v; want 1, nil", kept.ID, n, err)
	}
}
