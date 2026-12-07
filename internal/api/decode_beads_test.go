package api

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api/genclient"
	"github.com/gastownhall/gascity/internal/beads"
)

func TestBeadsFromGenList_Valid(t *testing.T) {
	priority := int64(2)
	assignee := "builder-1"
	desc := "work here"
	labels := []string{"ready-to-build", "source:actual-pm"}
	createdAt := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	updatedAt := createdAt.Add(5 * time.Minute)
	deferUntil := createdAt.Add(2 * time.Hour)
	ephemeral := true
	statusDetail := "blocked"
	items := []genclient.Bead{
		{
			Id:           "gc-1",
			Title:        "first",
			IssueType:    "task",
			Status:       "open",
			StatusDetail: &statusDetail,
			CreatedAt:    createdAt,
			UpdatedAt:    &updatedAt,
			Assignee:     &assignee,
			Priority:     &priority,
			Description:  &desc,
			Labels:       &labels,
			DeferUntil:   &deferUntil,
			Ephemeral:    &ephemeral,
		},
		{Id: "gc-2", Title: "second", IssueType: "task", Status: "closed"},
	}
	body := &genclient.ListBodyBead{Items: &items, Total: int64(len(items))}

	got := beadsFromGenList(body)

	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].ID != "gc-1" || got[0].Title != "first" || got[0].Type != "task" || got[0].Status != "open" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[0].StatusDetail != "blocked" {
		t.Errorf("got[0].StatusDetail = %q, want blocked", got[0].StatusDetail)
	}
	if got[0].Assignee != "builder-1" {
		t.Errorf("got[0].Assignee = %q, want builder-1", got[0].Assignee)
	}
	if got[0].Priority == nil || *got[0].Priority != 2 {
		t.Errorf("got[0].Priority = %v, want *int(2)", got[0].Priority)
	}
	if got[0].Description != "work here" {
		t.Errorf("got[0].Description = %q", got[0].Description)
	}
	if !got[0].CreatedAt.Equal(createdAt) {
		t.Errorf("got[0].CreatedAt = %s, want %s", got[0].CreatedAt, createdAt)
	}
	if !got[0].UpdatedAt.Equal(updatedAt) {
		t.Errorf("got[0].UpdatedAt = %s, want %s", got[0].UpdatedAt, updatedAt)
	}
	if got[0].DeferUntil == nil || !got[0].DeferUntil.Equal(deferUntil) {
		t.Errorf("got[0].DeferUntil = %v, want %s", got[0].DeferUntil, deferUntil)
	}
	if !got[0].Ephemeral {
		t.Errorf("got[0].Ephemeral = false, want true")
	}
	if len(got[0].Labels) != 2 || got[0].Labels[0] != "ready-to-build" {
		t.Errorf("got[0].Labels = %v", got[0].Labels)
	}
	if got[1].ID != "gc-2" || got[1].Status != "closed" || got[1].Assignee != "" {
		t.Errorf("got[1] = %+v", got[1])
	}
}

func TestBeadsFromGenList_Empty(t *testing.T) {
	t.Run("nil body", func(t *testing.T) {
		got := beadsFromGenList(nil)
		if got == nil {
			t.Fatal("want non-nil slice, got nil")
		}
		if len(got) != 0 {
			t.Errorf("len = %d, want 0", len(got))
		}
	})
	t.Run("nil items", func(t *testing.T) {
		body := &genclient.ListBodyBead{}
		got := beadsFromGenList(body)
		if got == nil || len(got) != 0 {
			t.Errorf("got = %+v, want empty non-nil", got)
		}
	})
	t.Run("empty items slice", func(t *testing.T) {
		items := []genclient.Bead{}
		body := &genclient.ListBodyBead{Items: &items}
		got := beadsFromGenList(body)
		if got == nil || len(got) != 0 {
			t.Errorf("got = %+v, want empty non-nil", got)
		}
	})
}

func TestBeadsFromGenList_PartialMissingFields(t *testing.T) {
	// A bead with optional pointer fields absent must decode to zero values
	// without panicking — mirrors the convoy decoder's partial-field test.
	items := []genclient.Bead{
		{Id: "gc-sparse", Title: "minimal", IssueType: "task", Status: "open"},
	}
	body := &genclient.ListBodyBead{Items: &items, Total: 1}

	got := beadsFromGenList(body)

	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	b := got[0]
	if b.ID != "gc-sparse" || b.Title != "minimal" || b.Status != "open" {
		t.Errorf("core fields: %+v", b)
	}
	if b.Assignee != "" {
		t.Errorf("Assignee = %q, want empty", b.Assignee)
	}
	if b.Priority != nil {
		t.Errorf("Priority = %v, want nil", b.Priority)
	}
	if b.Description != "" {
		t.Errorf("Description = %q, want empty", b.Description)
	}
	if b.Labels != nil {
		t.Errorf("Labels = %v, want nil", b.Labels)
	}
	if b.Metadata != nil {
		t.Errorf("Metadata = %v, want nil", b.Metadata)
	}
	if b.Dependencies != nil {
		t.Errorf("Dependencies = %v, want nil", b.Dependencies)
	}
}

func TestBeadFromGenPtr_Nil(t *testing.T) {
	b := beadFromGenPtr(nil)
	if b.ID != "" || b.Title != "" {
		t.Errorf("beadFromGenPtr(nil) = %+v, want zero value", b)
	}
}

func TestBeadFromGenPtr_Valid(t *testing.T) {
	g := &genclient.Bead{Id: "gc-99", Title: "ok", IssueType: "task", Status: "open"}
	b := beadFromGenPtr(g)
	if b.ID != "gc-99" || b.Title != "ok" || b.Type != "task" {
		t.Errorf("beadFromGenPtr = %+v", b)
	}
}

// TestBeadFromGenRoundTripsEveryBeadJSONField proves the API decode keeps every
// JSON-visible beads.Bead field, so a bead the supervisor serves prints the same
// document as the direct store read. The reflect guard fails the test when a new
// field is added to beads.Bead without being set here (and so without being
// proven to survive the decode). The one exception is IsBlocked, which is set in
// the fixture and must NOT survive the decode.
func TestBeadFromGenRoundTripsEveryBeadJSONField(t *testing.T) {
	priority := 2
	blocked := true
	created := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	deferUntil := created.Add(2 * time.Hour)
	want := beads.Bead{
		ID:           "gc-1",
		Title:        "every field",
		Status:       "closed",
		StatusDetail: "closed",
		Type:         "task",
		Priority:     &priority,
		CreatedAt:    created,
		UpdatedAt:    created.Add(time.Minute),
		Assignee:     "worker-1",
		From:         "sender",
		ParentID:     "gc-0",
		Ref:          "step-1",
		Needs:        []string{"gc-2"},
		Description:  "desc",
		Labels:       []string{"a", "b"},
		Metadata:     beads.StringMap{"k": "v"},
		Dependencies: []beads.Dep{{IssueID: "gc-1", DependsOnID: "gc-2", Type: "blocks"}},
		Ephemeral:    true,
		NoHistory:    true,
		DeferUntil:   &deferUntil,
		IsBlocked:    &blocked,
		CloseReason:  "done",
	}
	rv := reflect.ValueOf(want)
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Type().Field(i)
		if tag := f.Tag.Get("json"); tag == "-" || tag == "" {
			continue
		}
		if rv.Field(i).IsZero() {
			t.Fatalf("fixture leaves JSON field %s zero; set it so the round trip covers it", f.Name)
		}
	}
	wireJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	var g genclient.Bead
	if err := json.Unmarshal(wireJSON, &g); err != nil {
		t.Fatalf("unmarshal into genclient.Bead: %v", err)
	}
	if g.IsBlocked == nil {
		t.Fatal("fixture is_blocked did not reach the wire; the drop below proves nothing")
	}
	// is_blocked is a cache-only readiness value: the server's CachingStore
	// stamps it on open rows over the bd and native-Dolt backends, but no
	// direct store read carries it, so decoding it would make a local city's
	// output differ by route (#8453).
	want.IsBlocked = nil
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal expected bead: %v", err)
	}
	gotJSON, err := json.Marshal(beadFromGen(g))
	if err != nil {
		t.Fatalf("marshal decoded bead: %v", err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("decoded bead JSON differs:\n got %s\nwant %s", gotJSON, wantJSON)
	}
}
