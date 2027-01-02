package session

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// listRecorder wraps a store, records every List query, and either honors
// ListQuery.HasMetadataKey (the wrapped store's own behavior) or ignores it,
// the way a backend that cannot push the filter returns a superset.
type listRecorder struct {
	beads.Store
	ignoreHasMetadataKey bool
	listErr              map[int]error // keyed by 0-based call number
	queries              []beads.ListQuery
}

// List records the query, then delegates to the embedded store, dropping
// HasMetadataKey first when ignoreHasMetadataKey simulates a store that cannot
// push the field, and returns the configured error for that call index.
func (r *listRecorder) List(q beads.ListQuery) ([]beads.Bead, error) {
	call := len(r.queries)
	r.queries = append(r.queries, q)
	if r.ignoreHasMetadataKey {
		q.HasMetadataKey = ""
	}
	rows, err := r.Store.List(q)
	if e, ok := r.listErr[call]; ok {
		return rows, e
	}
	return rows, err
}

// closedIndexFixture seeds one store with closed session beads in every shape
// the prefilter has to tolerate: an identity with a value, the key present with
// an empty value, the key present with a whitespace-only value, no key at all,
// and the Label-only (non-canonical Type) shape.
func closedIndexFixture(t *testing.T) *beads.MemStore {
	t.Helper()
	store := beads.NewMemStore()
	closeNew := func(typ string, labels []string, md map[string]string) {
		t.Helper()
		b, err := store.Create(beads.Bead{Type: typ, Labels: labels, Metadata: md})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := store.Close(b.ID); err != nil {
			t.Fatalf("Close(%s): %v", b.ID, err)
		}
	}
	closeNew(BeadType, []string{LabelSession}, map[string]string{NamedSessionIdentityMetadata: "mayor", "session_name": "rt-mayor"})
	closeNew(BeadType, []string{LabelSession}, map[string]string{NamedSessionIdentityMetadata: "", "session_name": "rt-empty"})
	closeNew(BeadType, []string{LabelSession}, map[string]string{NamedSessionIdentityMetadata: "   ", "session_name": "rt-blank"})
	closeNew(BeadType, []string{LabelSession}, map[string]string{"session_name": "rt-plain"})
	closeNew("gc:session", []string{LabelSession}, map[string]string{NamedSessionIdentityMetadata: "legacy", "session_name": "rt-legacy"})
	return store
}

// TestBuildClosedNamedSessionBeadIndexPrefiltersBothLegsByIdentityKey pins the
// two list queries the index build issues: the type leg and the label leg, each
// with the identity-key prefilter.
func TestBuildClosedNamedSessionBeadIndexPrefiltersBothLegsByIdentityKey(t *testing.T) {
	rec := &listRecorder{Store: closedIndexFixture(t)}

	if _, err := BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: rec}); err != nil {
		t.Fatalf("BuildClosedNamedSessionBeadIndex: %v", err)
	}

	want := []beads.ListQuery{
		{Type: BeadType, HasMetadataKey: NamedSessionIdentityMetadata, IncludeClosed: true, Sort: beads.SortCreatedDesc},
		{Label: LabelSession, HasMetadataKey: NamedSessionIdentityMetadata, IncludeClosed: true, Sort: beads.SortCreatedDesc},
	}
	if !reflect.DeepEqual(rec.queries, want) {
		t.Fatalf("List queries =\n%+v\nwant\n%+v", rec.queries, want)
	}
}

// The prefilter only narrows what the store returns; the Go-side identity,
// eligibility, union and sort rules still decide the index. A store that
// ignores the field (returning a superset) must therefore build the same index
// as one that honors it.
func TestBuildClosedNamedSessionBeadIndexIgnoredPrefilterBuildsSameIndex(t *testing.T) {
	store := closedIndexFixture(t)

	honoring, err := BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: &listRecorder{Store: store}})
	if err != nil {
		t.Fatalf("honoring store: %v", err)
	}
	ignoring, err := BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: &listRecorder{Store: store, ignoreHasMetadataKey: true}})
	if err != nil {
		t.Fatalf("ignoring store: %v", err)
	}
	if !reflect.DeepEqual(honoring.byIdentity, ignoring.byIdentity) {
		t.Fatalf("index differs by whether the store honors the prefilter:\nhonoring=%v\nignoring=%v", honoring.byIdentity, ignoring.byIdentity)
	}
	for _, identity := range []string{"mayor", "legacy"} {
		if _, ok := ignoring.Find(identity); !ok {
			t.Errorf("Find(%q) = false, want the named identity indexed", identity)
		}
	}
}

// Rows that carry the key with an empty or whitespace-only value pass the
// store's existence filter (the filter is a superset of the predicate), so the
// Go-side NamedSessionIdentity check has to keep them out of the index.
func TestBuildClosedNamedSessionBeadIndexExcludesEmptyValuedIdentityRows(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		rec := &listRecorder{Store: closedIndexFixture(t), ignoreHasMetadataKey: ignore}
		idx, err := BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: rec})
		if err != nil {
			t.Fatalf("ignore=%v: %v", ignore, err)
		}
		if len(idx.byIdentity) != 2 {
			t.Errorf("ignore=%v: indexed identities = %v, want exactly mayor and legacy", ignore, idx.byIdentity)
		}
		for _, identity := range []string{"", "   "} {
			if b, ok := idx.byIdentity[identity]; ok {
				t.Errorf("ignore=%v: index holds %q -> %s, want empty-valued rows excluded", ignore, identity, b.ID)
			}
		}
	}
}

// TestBuildClosedNamedSessionBeadIndexPartialLegStillFoldsRows pins that rows
// from a leg that returned a partial result are still folded into the index,
// alongside the partial-result error.
func TestBuildClosedNamedSessionBeadIndexPartialLegStillFoldsRows(t *testing.T) {
	partial := &beads.PartialResultError{Op: "bd list", Err: errors.New("bad row")}
	rec := &listRecorder{Store: closedIndexFixture(t), listErr: map[int]error{0: partial}}

	idx, err := BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: rec})
	if !beads.IsPartialResult(err) {
		t.Fatalf("err = %v, want the leg's PartialResultError", err)
	}
	if _, ok := idx.Find("mayor"); !ok {
		t.Fatal("rows from the partial leg must still be folded into the index")
	}
}

// TestBuildClosedNamedSessionBeadIndexHardErrorReturnsZeroIndex pins that a
// hard list failure returns the zero index and wraps the failure.
func TestBuildClosedNamedSessionBeadIndexHardErrorReturnsZeroIndex(t *testing.T) {
	boom := errors.New("store down")
	rec := &listRecorder{Store: closedIndexFixture(t), listErr: map[int]error{1: boom}}

	idx, err := BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: rec})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap the label-leg failure", err)
	}
	if _, ok := idx.Find("mayor"); ok || idx.byIdentity != nil {
		t.Fatalf("a hard error must return the zero index, got %v", idx.byIdentity)
	}
}
