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

// pathOrPinnedSelectors are strings BdStore never addresses as bead ids
// because bd 1.5 reads them as something else even after "--": one holding
// '/' (a rig-qualified session name among them) as a path rather than a bead
// id, and one holding '@' as a revision pin.
var pathOrPinnedSelectors = []string{
	"rig/agent.name", "a/b", "/a", "/a/b", "a//b", "//a", "a@b",
}

// flagShapedSelectors start with "-": a dash-led id not preceded by "--"
// reaches bd as a flag, not as an id. They take the shapes of a short and a
// long flag, bare, clustered and with a value, some holding '/'.
var flagShapedSelectors = []string{
	"-a", "-ab", "-a=b", "-a/b", "--a", "--a=b", "--a=b/c",
}

// nonIDSelectors is every string BdStore never addresses as a bead id.
var nonIDSelectors = append(slices.Clone(pathOrPinnedSelectors), flagShapedSelectors...)

// noBdExecStore returns a BdStore whose runner fails the test on any bd exec.
func noBdExecStore(t *testing.T) *beads.BdStore {
	t.Helper()
	return beads.NewBdStore(t.TempDir(), func(_, name string, args ...string) ([]byte, error) {
		t.Errorf("ran %s %s, want no bd exec for a selector BdStore never addresses as a bead id",
			name, strings.Join(args, " "))
		return nil, errors.New("unexpected bd exec")
	})
}

func TestBdStoreReadsAnswerNonIDSelectorsAsAbsentWithoutBd(t *testing.T) {
	for _, sel := range nonIDSelectors {
		t.Run(sel, func(t *testing.T) {
			s := noBdExecStore(t)
			_, err := s.Get(sel)
			if !errors.Is(err, beads.ErrNotFound) || !errors.Is(err, beads.ErrNotBeadID) {
				t.Errorf("Get(%q) = %v, want ErrNotFound (ErrNotBeadID)", sel, err)
			}
			found, unresolved, err := s.GetExactBatch([]string{sel})
			if err != nil || len(found) != 0 || !slices.Equal(unresolved, []string{sel}) {
				t.Errorf("GetExactBatch([%q]) = %v, %v, %v; want no rows, %q unresolved",
					sel, found, unresolved, err, sel)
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
		})
	}
}

// ChildrenOfAny must answer completely, so a parent it cannot read by id is an
// error that does not read as the parent's absence.
func TestBdStoreChildrenOfAnyRefusesANonIDParentWithoutBd(t *testing.T) {
	for _, sel := range nonIDSelectors {
		t.Run(sel, func(t *testing.T) {
			kids, err := noBdExecStore(t).ChildrenOfAny([]string{"tst-1", sel})
			if err == nil || errors.Is(err, beads.ErrNotFound) || len(kids) != 0 {
				t.Fatalf("ChildrenOfAny([tst-1 %q]) = %v, %v; want an error that is not ErrNotFound",
					sel, kids, err)
			}
		})
	}
}

// A dep list row naming a child BdStore cannot read by id fails the whole
// read: skipping it would report a child that exists as gone.
func TestBdStoreChildrenOfAnyRefusesANonIDChildRow(t *testing.T) {
	for _, sel := range nonIDSelectors {
		t.Run(sel, func(t *testing.T) {
			fb := beadstest.NewFakeBd()
			s := beads.NewBdStore("/fake-bd", fb.Run)
			parent, err := s.Create(beads.Bead{Title: "parent"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Create(beads.Bead{Title: "real child", ParentID: parent.ID}); err != nil {
				t.Fatal(err)
			}
			// bd takes an explicit id as given when it holds a '-'.
			childID := "tst-" + sel
			if strings.HasPrefix(sel, "-") {
				childID = sel + "-1"
			}
			if _, err := s.Create(beads.Bead{ID: childID, Title: "child", ParentID: parent.ID}); err != nil {
				t.Fatalf("seeding child %s: %v", childID, err)
			}
			kids, err := s.ChildrenOfAny([]string{parent.ID})
			if err == nil || errors.Is(err, beads.ErrNotFound) || len(kids) != 0 {
				t.Fatalf("ChildrenOfAny = %v, %v; want an error that is not ErrNotFound", kids, err)
			}
		})
	}
}

// writeVerbs is every BdStore write that hands bd one bead id positionally.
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
	{"SetMetadata", func(s *beads.BdStore, id string) error { return s.SetMetadata(id, "k", "v") }},
	{"SetMetadataBatch", func(s *beads.BdStore, id string) error {
		return s.SetMetadataBatch(id, map[string]string{"k": "v"})
	}},
	{"Close", func(s *beads.BdStore, id string) error { return s.Close(id) }},
	{"CloseWithReason", func(s *beads.BdStore, id string) error { return s.CloseWithReason(id, "done") }},
	{"Reopen", func(s *beads.BdStore, id string) error { return s.Reopen(id) }},
	{"Delete", func(s *beads.BdStore, id string) error { return s.Delete(id) }},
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
	// A batch of only such ids runs no bd at all.
	{"UpdateAll", func(s *beads.BdStore, id string) error {
		title := "t"
		_, err := s.UpdateAll([]string{id}, beads.UpdateOpts{Title: &title})
		return err
	}},
	{"CloseAll", func(s *beads.BdStore, id string) error {
		_, err := s.CloseAll([]string{id}, map[string]string{"close_reason": "done"})
		return err
	}},
	{"CloseAll without metadata", func(s *beads.BdStore, id string) error {
		_, err := s.CloseAll([]string{id}, nil)
		return err
	}},
	{"CloseAllWithReason", func(s *beads.BdStore, id string) error {
		_, err := s.CloseAllWithReason([]string{id}, "done")
		return err
	}},
	{"DeleteBatch", func(s *beads.BdStore, id string) error { return s.DeleteBatch([]string{id}) }},
}

func TestBdStoreWritesRefuseNonIDSelectorsWithoutBd(t *testing.T) {
	for _, verb := range writeVerbs {
		for _, sel := range nonIDSelectors {
			t.Run(verb.name+"/"+sel, func(t *testing.T) {
				err := verb.run(noBdExecStore(t), sel)
				if !errors.Is(err, beads.ErrNotBeadID) || !errors.Is(err, beads.ErrNotFound) {
					t.Fatalf("%s(%q) = %v, want ErrNotBeadID wrapping ErrNotFound", verb.name, sel, err)
				}
				if want := fmt.Sprintf("%q is not a bead id", sel); !strings.Contains(err.Error(), want) {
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

func newRecordingFakeBd() *recordingFakeBd {
	return &recordingFakeBd{fake: beadstest.NewFakeBd()}
}

func (r *recordingFakeBd) run(dir, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	r.argv = append(r.argv, append([]string(nil), args...))
	r.mu.Unlock()
	return r.fake.Run(dir, name, args...)
}

// assertNoNonIDOperands fails t when any recorded argv carries one of
// nonIDSelectors, or carries an id-shaped operand before "--".
func (r *recordingFakeBd) assertNoNonIDOperands(t *testing.T) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, argv := range r.argv {
		for _, sel := range nonIDSelectors {
			if slices.Contains(argv, sel) {
				t.Errorf("bd ran %q, which carries %q", argv, sel)
			}
		}
	}
}

// assertIDsFollowDoubleDash fails t when a recorded argv for a verb that
// takes bead ids positionally carries one of ids anywhere but after "--".
func (r *recordingFakeBd) assertIDsFollowDoubleDash(t *testing.T, ids ...string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, argv := range r.argv {
		if len(argv) == 0 || argv[0] == "create" || argv[0] == "query" || argv[0] == "list" {
			continue
		}
		dash := slices.Index(argv, "--")
		for i, a := range argv {
			if slices.Contains(ids, a) && (dash < 0 || i < dash) {
				t.Errorf("bd ran %q with bead id %q before \"--\"", argv, a)
			}
		}
	}
}

// TestBdStoreRealIDsStillReachBd checks that real ids, plain and child, still
// run through bd, after "--", and that a batch read asks bd only about its
// real ids.
func TestBdStoreRealIDsStillReachBd(t *testing.T) {
	rec := newRecordingFakeBd()
	s := beads.NewBdStore("/fake-bd", rec.run)
	parent, err := s.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	child, err := s.Create(beads.Bead{Title: "child", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	other, err := s.Create(beads.Bead{Title: "other"})
	if err != nil {
		t.Fatalf("Create other: %v", err)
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
	title := "renamed"
	if err := s.Update(other.ID, beads.UpdateOpts{Title: &title}); err != nil {
		t.Fatalf("Update(%q): %v", other.ID, err)
	}

	batch := append([]string{parent.ID}, nonIDSelectors...)
	batch = append(batch, child.ID)
	found, unresolved, err := s.GetExactBatch(batch)
	if err != nil {
		t.Fatalf("GetExactBatch: %v", err)
	}
	if len(found) != 2 || found[parent.ID].ID != parent.ID || found[child.ID].ID != child.ID {
		t.Fatalf("GetExactBatch found = %v, want %s and %s", found, parent.ID, child.ID)
	}
	if !slices.Equal(unresolved, nonIDSelectors) {
		t.Fatalf("GetExactBatch unresolved = %v, want %v", unresolved, nonIDSelectors)
	}
	kids, err := s.ChildrenOfAny([]string{parent.ID})
	if err != nil || len(kids) != 1 || kids[0].ID != child.ID {
		t.Fatalf("ChildrenOfAny = %v, %v; want [%s]", kids, err, child.ID)
	}
	deps, err := s.DepListBatch(append([]string{child.ID}, nonIDSelectors...))
	if err != nil || len(deps[child.ID]) != 1 {
		t.Fatalf("DepListBatch = %v, %v; want the parent edge of %s", deps, err, child.ID)
	}

	if err := s.Close(child.ID); err != nil {
		t.Fatalf("Close(%q): %v", child.ID, err)
	}
	if got, err := s.Get(child.ID); err != nil || got.Status != "closed" {
		t.Fatalf("Get after Close = %+v, %v", got, err)
	}
	rec.assertNoNonIDOperands(t)
	rec.assertIDsFollowDoubleDash(t, parent.ID, child.ID, other.ID)
}

// The batch writes refuse an id BdStore never addresses as a bead id alone,
// with an ErrNotBeadID error naming it, and write the rest; the refused id
// never reaches bd.
func TestBdStoreBatchWritesRefuseEachNonIDAndWriteTheRest(t *testing.T) {
	for _, sel := range nonIDSelectors {
		t.Run(sel, func(t *testing.T) {
			rec := newRecordingFakeBd()
			s := beads.NewBdStore("/fake-bd", rec.run)
			mk := func() string {
				t.Helper()
				b, err := s.Create(beads.Bead{Title: "t"})
				if err != nil {
					t.Fatal(err)
				}
				return b.ID
			}
			wantRefused := func(op string, err error) {
				t.Helper()
				want := fmt.Sprintf("%q is not a bead id", sel)
				if !errors.Is(err, beads.ErrNotBeadID) || !strings.Contains(err.Error(), want) {
					t.Fatalf("%s = %v, want ErrNotBeadID naming %q", op, err, sel)
				}
			}
			status := func(id string) string {
				t.Helper()
				b, err := rec.fake.Bead(id)
				if err != nil {
					return "gone"
				}
				return b.Status
			}

			a, b := mk(), mk()
			title := "x"
			n, err := s.UpdateAll([]string{a, sel, b}, beads.UpdateOpts{Title: &title})
			wantRefused("UpdateAll", err)
			if n != 2 {
				t.Fatalf("UpdateAll updated %d, want 2", n)
			}

			n, err = s.CloseAll([]string{a, sel}, map[string]string{"close_reason": "done"})
			wantRefused("CloseAll", err)
			if n != 1 || status(a) != "closed" {
				t.Fatalf("CloseAll closed %d (%s is %s), want 1 and closed", n, a, status(a))
			}
			if got, _ := rec.fake.Bead(a); got.Metadata["close_reason"] != "done" {
				t.Fatalf("CloseAll metadata pre-write on %s = %v, want close_reason=done", a, got.Metadata)
			}

			n, err = s.CloseAllWithReason([]string{sel, b}, "done")
			wantRefused("CloseAllWithReason", err)
			if n != 1 || status(b) != "closed" {
				t.Fatalf("CloseAllWithReason closed %d (%s is %s), want 1 and closed", n, b, status(b))
			}

			c, d := mk(), mk()
			err = s.DeleteBatch([]string{c, sel, d})
			wantRefused("DeleteBatch", err)
			var partial *beads.BatchDeleteError
			if !errors.As(err, &partial) || !slices.Equal(partial.Committed, []string{c, d}) {
				t.Fatalf("DeleteBatch = %#v, want a *BatchDeleteError committing [%s %s]", err, c, d)
			}
			if status(c) != "gone" || status(d) != "gone" {
				t.Fatalf("DeleteBatch left %s %s, %s %s; want both gone", c, status(c), d, status(d))
			}
			rec.assertNoNonIDOperands(t)
		})
	}
}

// TestBdStoreReadyNeverLooksUpAPathOrPinnedBlocker: a ready row whose blocks
// edges include targets holding '/' or '@', next to a real blocker. bd 1.5
// reads such a target as a path or a revision pin even after "--", so it
// is never handed to bd show and cannot fail the work-outcome lookup; Ready
// still answers and the real blocker is still read. A blocker id starting with
// '-' is looked up: after "--" bd reads it literally.
func TestBdStoreReadyNeverLooksUpAPathOrPinnedBlocker(t *testing.T) {
	var looked [][]string
	deps := []string{
		`{"issue_id":"bd-dependent","depends_on_id":"bd-blocker","type":"blocks"}`,
		`{"issue_id":"bd-dependent","depends_on_id":"-bd-dash","type":"blocks"}`,
	}
	for _, sel := range pathOrPinnedSelectors {
		deps = append(deps, fmt.Sprintf(
			`{"issue_id":"bd-dependent","depends_on_id":%q,"type":"blocks"}`, sel))
	}
	readyRows := fmt.Sprintf(`[{"id":"bd-dependent","title":"dependent","status":"open",`+
		`"issue_type":"task","created_at":"2025-01-15T10:30:00Z",`+
		`"dependency_count":%d,"dependencies":[%s]}]`,
		len(deps), strings.Join(deps, ","))
	runner := func(_, name string, args ...string) ([]byte, error) {
		looked = append(looked, append([]string(nil), args...))
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", name)
		}
		switch args[0] {
		case "ready":
			return []byte(readyRows), nil
		case "show":
			for _, a := range args[1:] {
				if strings.Contains(a, "/") {
					return nil, errors.New(
						`path ids (with "/") cannot be mixed with bd IDs or --id in one bd show`)
				}
				if strings.Contains(a, "@") {
					return nil, fmt.Errorf("%s pins revision, but bd IDs have no pinned reads", a)
				}
			}
			return []byte(`[{"id":"bd-blocker","title":"blocker","status":"closed",` +
				`"issue_type":"task","created_at":"2025-01-15T10:00:00Z"}]`), nil
		case "query":
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatalf("Ready() = %v; a blocks target holding '/' or '@' must not fail the lookup", err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]", got)
	}
	var shows [][]string
	for _, argv := range looked {
		if argv[0] == "ready" {
			continue
		}
		for _, sel := range pathOrPinnedSelectors {
			if slices.Contains(argv, sel) {
				t.Errorf("Ready() ran %q: %q is never read", argv, sel)
			}
		}
		if argv[0] == "show" {
			shows = append(shows, argv)
		}
	}
	if len(shows) != 1 {
		t.Fatalf("bd show argv = %q, want exactly one", shows)
	}
	dash := slices.Index(shows[0], "--")
	afterDash := shows[0][dash+1:]
	if dash < 0 || !slices.Contains(afterDash, "bd-blocker") || !slices.Contains(afterDash, "-bd-dash") {
		t.Fatalf("bd show argv = %q, want bd-blocker and -bd-dash after \"--\"", shows[0])
	}
}

// A blocks edge to a flag-shaped target is looked up as a literal id after
// "--", never as a flag, and does not fail Ready.
func TestBdStoreReadyLooksUpAFlagShapedBlockerAfterDoubleDash(t *testing.T) {
	var deps []string
	for _, sel := range flagShapedSelectors {
		deps = append(deps, fmt.Sprintf(
			`{"issue_id":"bd-dependent","depends_on_id":%q,"type":"blocks"}`, sel))
	}
	readyRows := fmt.Sprintf(`[{"id":"bd-dependent","title":"dependent","status":"open",`+
		`"issue_type":"task","created_at":"2025-01-15T10:30:00Z",`+
		`"dependency_count":%d,"dependencies":[%s]}]`,
		len(deps), strings.Join(deps, ","))
	var shows [][]string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", name)
		}
		switch args[0] {
		case "ready":
			return []byte(readyRows), nil
		case "show":
			shows = append(shows, append([]string(nil), args...))
			return []byte(`[]`), nil
		case "query":
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatalf("Ready() = %v; a flag-shaped blocks target must not fail the lookup", err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]", got)
	}
	if len(shows) != 1 {
		t.Fatalf("bd show argv = %q, want exactly one", shows)
	}
	dash := slices.Index(shows[0], "--")
	if dash < 0 {
		t.Fatalf("bd show argv = %q, want its ids after \"--\"", shows[0])
	}
	// One holding '/' ("-a/b", "--a=b/c") is left out like any '/' target:
	// bd 1.5 reads it as a path rather than a bead id even after "--".
	var want []string
	for _, sel := range flagShapedSelectors {
		if !strings.Contains(sel, "/") {
			want = append(want, sel)
		}
	}
	operands := slices.Clone(shows[0][dash+1:])
	slices.Sort(operands)
	slices.Sort(want)
	if !slices.Equal(operands, want) {
		t.Fatalf("bd show operands = %q, want exactly %q after \"--\"", operands, want)
	}
}

// Create passes the title as --title=<title>, so bd keeps a title that looks
// like a flag literal instead of reading it as one.
func TestBdStoreCreatePassesAFlagShapedTitleLiterally(t *testing.T) {
	for _, title := range []string{"-a", "--a", "--a=b/c", "two words here"} {
		t.Run(title, func(t *testing.T) {
			rec := newRecordingFakeBd()
			s := beads.NewBdStore("/fake-bd", rec.run)
			b, err := s.Create(beads.Bead{Title: title})
			if err != nil {
				t.Fatalf("Create(%q): %v", title, err)
			}
			if b.Title != title {
				t.Fatalf("Create(%q) title = %q", title, b.Title)
			}
			rec.mu.Lock()
			argv := rec.argv[0]
			rec.mu.Unlock()
			if !slices.Contains(argv, "--title="+title) {
				t.Fatalf("bd create argv = %q, want --title=%s as one argument", argv, title)
			}
			if slices.Contains(argv, title) {
				t.Fatalf("bd create argv = %q carries the title as its own argument", argv)
			}
		})
	}
}
