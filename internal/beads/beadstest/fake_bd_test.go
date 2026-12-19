package beadstest

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestFakeBdUpdateUnsetsMetadataThroughBdStore pins the fake's --unset-metadata:
// a BdStore unset round-trips through it and the key is gone, so a BdStore
// case cannot pass with the key still set.
func TestFakeBdUpdateUnsetsMetadataThroughBdStore(t *testing.T) {
	store := NewFakeBd().NewBdStore()
	created, err := store.Create(beads.Bead{Title: "unset target", Type: "task"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Update(created.ID, beads.UpdateOpts{Metadata: map[string]string{"kept": "1", "gone": "2"}}); err != nil {
		t.Fatalf("Update(set): %v", err)
	}
	if err := store.Update(created.ID, beads.UpdateOpts{UnsetMetadata: []string{"gone"}}); err != nil {
		t.Fatalf("Update(unset): %v", err)
	}
	got, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, ok := got.Metadata["gone"]; ok || got.Metadata["kept"] != "1" {
		t.Errorf("metadata = %v, want only kept=1", got.Metadata)
	}
}

// TestFakeBdUpdateRefusesAFlagItDoesNotModel pins the other half: an update
// flag the fake does not apply fails the command rather than being dropped.
func TestFakeBdUpdateRefusesAFlagItDoesNotModel(t *testing.T) {
	f := NewFakeBd()
	created, err := f.NewBdStore().Create(beads.Bead{Title: "target", Type: "task"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, err = f.Run("", "bd", "update", "--json", created.ID, "--add-label", "x")
	if err == nil || !strings.Contains(err.Error(), "--add-label") {
		t.Fatalf("update --add-label = %v, want a refusal naming the flag", err)
	}
	got, err := f.NewBdStore().Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got.Labels) != 0 {
		t.Errorf("labels = %v, want the refused update to write nothing", got.Labels)
	}
}

// TestFakeBdUpdateEnforcesItsPreconditions pins the fake's --if-status and
// --if-assignee: a BdStore compare-and-swap that does not hold writes nothing
// and reports the lost swap, and one that holds writes.
func TestFakeBdUpdateEnforcesItsPreconditions(t *testing.T) {
	store := NewFakeBd().NewBdStore()
	created, err := store.Create(beads.Bead{Title: "fenced", Type: "task", Assignee: "worker-1"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	closed := "closed"
	ok, err := store.UpdateIfAssignment(created.ID, "open", "worker-2", beads.UpdateOpts{Status: &closed})
	if err != nil || ok {
		t.Fatalf("UpdateIfAssignment(wrong assignee) = (%t, %v), want a lost swap", ok, err)
	}
	if got, err := store.Get(created.ID); err != nil || got.Status != "open" {
		t.Fatalf("after a lost swap: status = %q (%v), want open", got.Status, err)
	}
	ok, err = store.UpdateIfAssignment(created.ID, "open", "worker-1", beads.UpdateOpts{Status: &closed})
	if err != nil || !ok {
		t.Fatalf("UpdateIfAssignment(holder) = (%t, %v), want the swap", ok, err)
	}
	if got, err := store.Get(created.ID); err != nil || got.Status != "closed" {
		t.Fatalf("after the swap: status = %q (%v), want closed", got.Status, err)
	}
}

// TestFakeBdStatusFilterMatchesTheStoredStatusExactly pins the fake's status
// filters to bd's: `bd list --status=open` and a `bd query` status clause
// match the stored status literally, so a bead moved to blocked is absent from
// the open answer and present in the blocked one, as real bd answers, whatever
// a non-Live "open" means to the MemStore behind the fake.
func TestFakeBdStatusFilterMatchesTheStoredStatusExactly(t *testing.T) {
	f := NewFakeBd()
	store := f.NewBdStore()
	blocked := "blocked"
	ids := map[string]string{}
	for _, tc := range []struct {
		name      string
		ephemeral bool
		status    string
	}{
		{name: "open", status: "open"},
		{name: "blocked", status: blocked},
		{name: "open wisp", ephemeral: true, status: "open"},
		{name: "blocked wisp", ephemeral: true, status: blocked},
	} {
		created, err := store.Create(beads.Bead{Title: tc.name, Type: "task", Ephemeral: tc.ephemeral})
		if err != nil {
			t.Fatalf("Create(%s): %v", tc.name, err)
		}
		if tc.status == blocked {
			if err := store.Update(created.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
				t.Fatalf("bd update --status blocked (%s): %v", tc.name, err)
			}
		}
		ids[tc.name] = created.ID
	}

	listed := func(args ...string) []string {
		t.Helper()
		out, err := f.Run("", "bd", args...)
		if err != nil {
			t.Fatalf("bd %v: %v", args, err)
		}
		var rows []fakeBdIssue
		if err := json.Unmarshal(out, &rows); err != nil {
			t.Fatalf("bd %v: decode %q: %v", args, out, err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.ID)
		}
		slices.Sort(got)
		return got
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"list", "--json", "--status=open"}, want: "open"},
		{args: []string{"list", "--json", "--status=blocked"}, want: "blocked"},
		{args: []string{"query", "--json", "ephemeral=true AND status=open"}, want: "open wisp"},
		{args: []string{"query", "--json", "ephemeral=true AND status=blocked"}, want: "blocked wisp"},
	} {
		if got := listed(tc.args...); !slices.Equal(got, []string{ids[tc.want]}) {
			t.Errorf("bd %v = %v, want only the %s bead %s", tc.args, got, tc.want, ids[tc.want])
		}
	}
}

// TestFakeBdCreateKeepsParentAndEphemeral pins the fake's create flags:
// --parent records the parent (and fails for an unknown one, as bd does), and
// --ephemeral keeps the row off `bd list` while `bd show` still answers it.
func TestFakeBdCreateKeepsParentAndEphemeral(t *testing.T) {
	fb := NewFakeBd()
	store := fb.NewBdStore()
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "molecule"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "child", Type: "step", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	if got, err := fb.Bead(child.ID); err != nil || got.ParentID != parent.ID {
		t.Fatalf("child's parent = %q (err %v), want %q", got.ParentID, err, parent.ID)
	}
	if _, err := store.Create(beads.Bead{Title: "orphan", Type: "step", ParentID: "no-such-bead"}); err == nil {
		t.Fatal("a create naming an unknown --parent succeeded; bd fails it")
	}
	eph, err := store.Create(beads.Bead{Title: "wisp", Type: "step", Ephemeral: true})
	if err != nil {
		t.Fatalf("Create(ephemeral): %v", err)
	}
	if got, err := fb.Bead(eph.ID); err != nil || !got.Ephemeral {
		t.Fatalf("ephemeral create stored Ephemeral=%v (err %v)", got.Ephemeral, err)
	}
	listed, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierIssues})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, b := range listed {
		if b.ID == eph.ID {
			t.Fatal("bd list returned an ephemeral bead")
		}
	}
	if _, err := store.Get(eph.ID); err != nil {
		t.Fatalf("bd show did not answer the ephemeral bead: %v", err)
	}
}
