package session

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

func TestClaimsLiveRuntime(t *testing.T) {
	cases := []struct {
		name   string
		info   Info
		claims bool
	}{
		{name: "active", info: Info{MetadataState: string(StateActive)}, claims: true},
		{name: "awake", info: Info{MetadataState: string(StateAwake)}, claims: true},
		{name: "creating", info: Info{MetadataState: string(StateCreating)}, claims: true},
		{name: "start-pending", info: Info{MetadataState: string(StateStartPending)}, claims: true},
		{name: "empty legacy state", info: Info{}, claims: true},
		{name: "asleep", info: Info{MetadataState: string(StateAsleep)}},
		{name: "suspended", info: Info{MetadataState: string(StateSuspended)}},
		{name: "failed-create", info: Info{MetadataState: string(StateFailedCreate)}},
		{name: "draining", info: Info{MetadataState: string(StateDraining)}},
		{name: "drained", info: Info{MetadataState: string(StateDrained)}},
		{name: "archived", info: Info{MetadataState: string(StateArchived)}},
		{name: "quarantined", info: Info{MetadataState: string(StateQuarantined)}},
		{name: "closed active", info: Info{MetadataState: string(StateActive), Closed: true}},
		{name: "closed empty state", info: Info{Closed: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClaimsLiveRuntime(tc.info); got != tc.claims {
				t.Fatalf("ClaimsLiveRuntime(%+v) = %t, want %t", tc.info, got, tc.claims)
			}
		})
	}
}

// recipientListCountingStore counts the unfiltered session listings (the ListAll legs)
// so a test can pin that a live owner costs no sibling scan.
type recipientListCountingStore struct {
	beads.Store
	listAll int
}

func (s *recipientListCountingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if len(q.Metadata) == 0 {
		s.listAll++
	}
	return s.Store.List(q)
}

// recipientListFailingStore fails the unfiltered session listings (the
// sibling ListAll legs) while address resolution passes through.
type recipientListFailingStore struct {
	beads.Store
}

func (s *recipientListFailingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if len(q.Metadata) == 0 {
		return nil, errors.New("probe: listing unavailable")
	}
	return s.Store.List(q)
}

func TestDescribeMailboxRecipient(t *testing.T) {
	type fixture struct {
		store   *recipientListCountingStore
		session func(metadata map[string]string) beads.Bead
	}
	newFixture := func(t *testing.T) fixture {
		t.Helper()
		store := &recipientListCountingStore{Store: beads.NewMemStore()}
		return fixture{store: store, session: func(metadata map[string]string) beads.Bead {
			t.Helper()
			b, err := store.Create(beads.Bead{Type: BeadType, Labels: []string{LabelSession}, Metadata: metadata})
			if err != nil {
				t.Fatalf("Create session: %v", err)
			}
			return b
		}}
	}
	ids := func(rows []Info) []string {
		out := make([]string, 0, len(rows))
		for _, row := range rows {
			out = append(out, row.ID)
		}
		return out
	}

	t.Run("live owner lists no siblings and scans nothing", func(t *testing.T) {
		f := newFixture(t)
		owner := f.session(map[string]string{"alias": "loial", "session_name": "loial", "template": "loial", "state": "active"})
		f.session(map[string]string{"session_name": "loial-w2", "template": "loial", "state": "active"})

		got, err := NewStore(beads.SessionStore{Store: f.store}).DescribeMailboxRecipient("loial")
		if err != nil {
			t.Fatalf("DescribeMailboxRecipient: %v", err)
		}
		if !got.Found || !got.Live || got.Session.ID != owner.ID || len(got.LiveSiblings) != 0 {
			t.Fatalf("DescribeMailboxRecipient = %+v, want live owner %s with no siblings", got, owner.ID)
		}
		if f.store.listAll != 0 {
			t.Fatalf("unfiltered session listings = %d, want 0 for a live owner", f.store.listAll)
		}
	})

	t.Run("asleep owner lists only open live sessions of its template sorted by ID", func(t *testing.T) {
		f := newFixture(t)
		owner := f.session(map[string]string{"alias": "loial", "session_name": "loial", "template": "loial", "state": "asleep"})
		liveA := f.session(map[string]string{"session_name": "loial-a", "template": "loial", "state": "active"})
		f.session(map[string]string{"session_name": "loial-asleep", "template": "loial", "state": "asleep"})
		f.session(map[string]string{"session_name": "other-live", "template": "other", "state": "active"})
		closed := f.session(map[string]string{"session_name": "loial-closed", "template": "loial", "state": "active"})
		if err := f.store.Close(closed.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		liveB := f.session(map[string]string{"session_name": "loial-b", "template": "loial", "state": "creating"})
		legacy := f.session(map[string]string{"session_name": "loial-legacy", "template": "loial"})

		got, err := NewStore(beads.SessionStore{Store: f.store}).DescribeMailboxRecipient("loial")
		if err != nil {
			t.Fatalf("DescribeMailboxRecipient: %v", err)
		}
		if !got.Found || got.Live || got.Session.ID != owner.ID || got.Session.State != StateAsleep {
			t.Fatalf("DescribeMailboxRecipient = %+v, want asleep owner %s", got, owner.ID)
		}
		want := []string{liveA.ID, liveB.ID, legacy.ID}
		slices.Sort(want)
		if gotIDs := ids(got.LiveSiblings); !slices.Equal(gotIDs, want) {
			t.Fatalf("LiveSiblings = %v, want %v (sorted by ID)", gotIDs, want)
		}
	})

	t.Run("owner without a template lists no siblings", func(t *testing.T) {
		f := newFixture(t)
		f.session(map[string]string{"alias": "loial", "state": "asleep"})
		f.session(map[string]string{"session_name": "loial-a", "state": "active"})

		got, err := NewStore(beads.SessionStore{Store: f.store}).DescribeMailboxRecipient("loial")
		if err != nil {
			t.Fatalf("DescribeMailboxRecipient: %v", err)
		}
		if !got.Found || got.Live || len(got.LiveSiblings) != 0 {
			t.Fatalf("DescribeMailboxRecipient = %+v, want asleep owner with no siblings", got)
		}
		if f.store.listAll != 0 {
			t.Fatalf("unfiltered session listings = %d, want 0 without an owner template", f.store.listAll)
		}
	})

	t.Run("address no open session owns is not found without error", func(t *testing.T) {
		f := newFixture(t)
		retired := f.session(map[string]string{"alias": "loial", "template": "loial", "state": "active"})
		if err := f.store.Close(retired.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}

		got, err := NewStore(beads.SessionStore{Store: f.store}).DescribeMailboxRecipient("loial")
		if err != nil {
			t.Fatalf("DescribeMailboxRecipient: %v", err)
		}
		if got.Found || got.Live || got.Session.ID != "" || len(got.LiveSiblings) != 0 {
			t.Fatalf("DescribeMailboxRecipient = %+v, want not found", got)
		}
	})

	t.Run("address two open sessions claim is ambiguous", func(t *testing.T) {
		f := newFixture(t)
		f.session(map[string]string{"alias": "loial", "template": "loial", "state": "asleep"})
		f.session(map[string]string{"session_name": "loial", "template": "loial", "state": "active"})

		_, err := NewStore(beads.SessionStore{Store: f.store}).DescribeMailboxRecipient("loial")
		if !errors.Is(err, ErrAmbiguous) {
			t.Fatalf("DescribeMailboxRecipient error = %v, want ErrAmbiguous", err)
		}
	})

	t.Run("sibling listing failure surfaces as an error", func(t *testing.T) {
		f := newFixture(t)
		f.session(map[string]string{"alias": "loial", "session_name": "loial", "template": "loial", "state": "asleep"})

		_, err := NewStore(beads.SessionStore{Store: &recipientListFailingStore{Store: f.store}}).DescribeMailboxRecipient("loial")
		if err == nil || !strings.Contains(err.Error(), "listing sessions of template") || !strings.Contains(err.Error(), "listing unavailable") {
			t.Fatalf("DescribeMailboxRecipient error = %v, want the sibling listing failure", err)
		}
	})
}
