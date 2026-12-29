package runproj

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

func TestProjectorPreservesFirstSeenOrder(t *testing.T) {
	p := NewProjector()
	changed := p.Apply([]events.Event{
		beadEvent(1, events.BeadCreated, "b", "open"),
		beadEvent(2, events.BeadCreated, "a", "open"),
		beadEvent(3, events.BeadCreated, "c", "open"),
		// An update to an existing bead must NOT reorder it.
		beadEvent(4, events.BeadUpdated, "b", "in_progress"),
	})
	if !changed {
		t.Fatal("Apply reported no change for bead events")
	}

	got := idsOf(p.Beads())
	want := []string{"b", "a", "c"}
	if !equalIDs(got, want) {
		t.Errorf("order = %v, want %v (first-seen order, stable across updates)", got, want)
	}
	if p.LastSeq() != 4 {
		t.Errorf("lastSeq = %d, want 4", p.LastSeq())
	}
}

func TestProjectorIncrementalApplyAndDelete(t *testing.T) {
	p := NewProjector()
	p.Apply([]events.Event{
		beadEvent(1, events.BeadCreated, "a", "open"),
		beadEvent(2, events.BeadCreated, "b", "open"),
	})

	// Incremental tail: a new bead appends at the end; a delete drops its slot.
	changed := p.Apply([]events.Event{
		beadEvent(3, events.BeadCreated, "c", "open"),
		beadEvent(4, events.BeadDeleted, "a", "open"),
	})
	if !changed {
		t.Fatal("Apply reported no change")
	}

	got := idsOf(p.Beads())
	want := []string{"b", "c"}
	if !equalIDs(got, want) {
		t.Errorf("order after delete = %v, want %v", got, want)
	}
	if p.LastSeq() != 4 {
		t.Errorf("lastSeq = %d, want 4", p.LastSeq())
	}
}

func TestProjectorNoOpTickReportsUnchanged(t *testing.T) {
	p := NewProjector()
	p.Apply([]events.Event{beadEvent(1, events.BeadCreated, "a", "open")})

	// A tick carrying only non-bead events advances the cursor but changes no
	// bead, so the tailer can skip the rebuild.
	changed := p.Apply([]events.Event{{Seq: 7, Type: events.SessionWoke, Subject: "w"}})
	if changed {
		t.Error("non-bead event should not report a change")
	}
	if p.LastSeq() != 7 {
		t.Errorf("lastSeq = %d, want 7 (cursor advances past ignored events)", p.LastSeq())
	}
}

// TestProjectorCountsDecodeMisses proves the tailer-driven path (Projector.Apply,
// not the free Apply) counts bead.* payload decode misses instead of swallowing
// them — the observable signal the run tailer logs so a live projection starve
// surfaces. Non-bead events are not misses, and the count is cumulative.
func TestProjectorCountsDecodeMisses(t *testing.T) {
	p := NewProjector()
	p.Apply([]events.Event{
		beadEvent(1, events.BeadCreated, "a", "open"),
		{Seq: 2, Type: events.BeadUpdated, Payload: json.RawMessage(`{"status":"open"}`)}, // no id → miss
		{Seq: 3, Type: events.SessionWoke, Subject: "w"},                                  // not a bead event
	})
	if p.DecodeMisses() != 1 {
		t.Fatalf("DecodeMisses = %d, want 1 after first pass", p.DecodeMisses())
	}
	// A second pass with another undecodable bead.* event accumulates the count.
	p.Apply([]events.Event{{Seq: 4, Type: events.BeadClosed, Payload: json.RawMessage(`garbage`)}})
	if p.DecodeMisses() != 2 {
		t.Errorf("DecodeMisses = %d, want 2 (cumulative across passes)", p.DecodeMisses())
	}
}

// TestProjectorFoldsRepeatedIdenticalUpdateIdempotently pins what makes two
// writers announcing the same change safe: a worker's `gc hook --claim`
// records the claim's bead.updated, and the supervisor may record the same
// snapshot again when it reads the row back. The repeat lands on the same
// snapshot and keeps the bead's first-seen slot, and a close that follows in
// log order still wins.
func TestProjectorFoldsRepeatedIdenticalUpdateIdempotently(t *testing.T) {
	claimed := beads.Bead{
		ID: "step", Status: "in_progress", Type: "task", Assignee: "worker-1",
		Metadata: map[string]string{"gc.root_bead_id": "root"},
	}
	payload, err := beads.EncodeBeadEventPayload(claimed)
	if err != nil {
		t.Fatal(err)
	}
	hookClaim := events.Event{Seq: 3, Type: events.BeadUpdated, Actor: "worker-1", Subject: "step", Payload: payload}
	supervisorRepeat := events.Event{Seq: 4, Type: events.BeadUpdated, Actor: "cache-reconcile", Subject: "step", Payload: payload}

	p := NewProjector()
	p.Apply([]events.Event{
		beadEvent(1, events.BeadCreated, "root", "open"),
		beadEvent(2, events.BeadCreated, "step", "open"),
		hookClaim,
	})
	once := p.Beads()

	p.Apply([]events.Event{supervisorRepeat})
	twice := p.Beads()

	if !equalIDs(idsOf(twice), []string{"root", "step"}) {
		t.Fatalf("beads after the repeat = %v, want [root step]", idsOf(twice))
	}
	if !reflect.DeepEqual(once, twice) {
		t.Fatalf("a repeated identical bead.updated changed the fold:\n once:  %+v\n twice: %+v", once, twice)
	}
	if got := twice[1]; got.Status != "in_progress" || got.Assignee != "worker-1" {
		t.Fatalf("step = status %q assignee %q, want in_progress owned by worker-1", got.Status, got.Assignee)
	}

	closed := claimed
	closed.Status = "closed"
	closedPayload, err := beads.EncodeBeadEventPayload(closed)
	if err != nil {
		t.Fatal(err)
	}
	p.Apply([]events.Event{
		{Seq: 5, Type: events.BeadClosed, Actor: "worker-1", Subject: "step", Payload: closedPayload},
		{Seq: 6, Type: events.BeadClosed, Actor: "cache-reconcile", Subject: "step", Payload: closedPayload},
	})
	if got := p.Beads()[1]; got.Status != "closed" {
		t.Fatalf("step after a repeated close = status %q, want closed", got.Status)
	}
	if p.LastSeq() != 6 {
		t.Fatalf("lastSeq = %d, want 6", p.LastSeq())
	}
}

// TestProjectorIDOnlyDeleteDropsRunFromCensus pins what a cache's delete
// tombstone relies on (#5934): a bead.deleted whose payload is the bare bead
// id — all a cache can announce for a row it holds no snapshot of — removes
// the run root, so the census stops counting it as pending. The fold only
// ever removes a row on bead.deleted, and ColdLoad replays the retained log on
// every restart, so without the event the root reads pending forever.
func TestProjectorIDOnlyDeleteDropsRunFromCensus(t *testing.T) {
	root := beads.Bead{
		ID: "gc-wisp-1", Title: "patrol", Type: "molecule", Status: "open",
		Metadata: beads.StringMap{
			beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
			beadmeta.KindMetadataKey:            beadmeta.KindRun,
			beadmeta.FormulaMetadataKey:         "mol-patrol",
		},
	}
	created, err := beads.EncodeBeadEventPayload(root)
	if err != nil {
		t.Fatal(err)
	}
	tombstone, err := beads.EncodeBeadEventPayload(beads.Bead{ID: root.ID})
	if err != nil {
		t.Fatal(err)
	}

	p := NewProjector()
	p.Apply([]events.Event{{Seq: 1, Type: events.BeadCreated, Subject: root.ID, Payload: created}})
	if got := projectedRunCensus(p); got.Pending != 1 {
		t.Fatalf("precondition: census = %+v, want the run pending", got)
	}

	if !p.Apply([]events.Event{{Seq: 2, Type: events.BeadDeleted, Subject: root.ID, Payload: tombstone}}) {
		t.Fatal("Apply reported no change for the id-only bead.deleted")
	}

	if got := projectedRunCensus(p); got != (CanonicalRunStatusCounts{}) {
		t.Fatalf("census after the id-only bead.deleted = %+v, want no runs", got)
	}
	if got := idsOf(p.Beads()); len(got) != 0 {
		t.Fatalf("folded beads = %v, want none", got)
	}
	if p.DecodeMisses() != 0 {
		t.Fatalf("DecodeMisses = %d, want 0: an id-only payload decodes", p.DecodeMisses())
	}
}

// projectedRunCensus classifies the folded runs as the run tailer and the
// runs API do.
func projectedRunCensus(p *Projector) CanonicalRunStatusCounts {
	beadList := FilterRunBeads(p.Beads())
	_, lanes := BuildRunSummaryWithAllLanes(beadList)
	return CountCanonicalRunStatuses(beadList, lanes)
}

func idsOf(bl []beads.Bead) []string {
	out := make([]string, len(bl))
	for i, b := range bl {
		out[i] = b.ID
	}
	return out
}

func equalIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

const (
	archive1to3      = "events.jsonl.archive-20260507T120000Z-seq-1-3.gz"
	laterArchive1to3 = "events.jsonl.archive-20260507T130000Z-seq-1-3.gz"
	rotating1to3     = "events.jsonl.rotating-20260507T120000Z-seq-1-3"
	rotating4to6     = "events.jsonl.rotating-20260507T122000Z-seq-4-6"
	activeLog        = "events.jsonl"
)

// writeEventLog writes evts as JSON lines, gzipped if name ends in .gz.
func writeEventLog(t *testing.T, dir, name string, evts ...events.Event) {
	t.Helper()
	var plain bytes.Buffer
	enc := json.NewEncoder(&plain)
	for _, e := range evts {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	data := plain.Bytes()
	if filepath.Ext(name) == ".gz" {
		var packed bytes.Buffer
		gz := gzip.NewWriter(&packed)
		if _, err := gz.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		data = packed.Bytes()
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestColdLoadMatchesCollectedReplay holds the streamed cold load to the result
// of collecting the whole log and applying it: beads, order, cursor and misses.
func TestColdLoadMatchesCollectedReplay(t *testing.T) {
	bad := func(seq uint64) events.Event {
		return events.Event{Seq: seq, Type: events.BeadUpdated, Payload: json.RawMessage(`"not a bead"`)}
	}
	other := func(seq uint64) events.Event { return events.Event{Seq: seq, Type: events.SessionWoke, Subject: "w"} }
	first := []events.Event{
		beadEvent(1, events.BeadCreated, "b", "open"),
		beadEvent(2, events.BeadCreated, "a", "open"),
		bad(3),
	}
	second := []events.Event{
		beadEvent(4, events.BeadCreated, "c", "open"),
		beadEvent(5, events.BeadUpdated, "b", "open"),
		beadEvent(6, events.BeadUpdated, "a", "in_progress"),
	}
	tests := []struct {
		name       string
		files      map[string][]events.Event
		wantIDs    []string
		wantStatus map[string]string
		wantSeq    uint64
		wantMisses int
	}{
		{name: "no log"},
		{
			name: "active only", files: map[string][]events.Event{activeLog: first},
			wantIDs: []string{"b", "a"}, wantSeq: 3, wantMisses: 1,
		},
		{
			name:    "archive and active",
			files:   map[string][]events.Event{archive1to3: first, activeLog: second},
			wantIDs: []string{"b", "a", "c"}, wantSeq: 6, wantMisses: 1,
			wantStatus: map[string]string{"a": "in_progress"},
		},
		{
			name: "newer snapshots and deletion after a rotating file",
			files: map[string][]events.Event{
				archive1to3: first, rotating4to6: second,
				activeLog: {
					beadEvent(7, events.BeadClosed, "b", "closed"),
					beadEvent(8, events.BeadDeleted, "c", "open"),
					beadEvent(9, events.BeadCreated, "d", "open"),
				},
			},
			wantIDs: []string{"b", "a", "d"}, wantSeq: 9, wantMisses: 1,
			wantStatus: map[string]string{"b": "closed", "a": "in_progress"},
		},
		{
			name: "bad payload in an archive and its rotating twin counts once",
			files: map[string][]events.Event{
				archive1to3: first, rotating1to3: first, activeLog: {beadEvent(4, events.BeadDeleted, "b", "open")},
			},
			wantIDs: []string{"a"}, wantSeq: 4, wantMisses: 1,
		},
		{
			name:    "bad payload in two archives of one window counts twice",
			files:   map[string][]events.Event{archive1to3: first, laterArchive1to3: first, activeLog: second},
			wantIDs: []string{"b", "a", "c"}, wantSeq: 6, wantMisses: 2,
			wantStatus: map[string]string{"a": "in_progress"},
		},
		{
			name:    "log that ends with other events",
			files:   map[string][]events.Event{archive1to3: first, activeLog: {other(4), other(5)}},
			wantIDs: []string{"b", "a"}, wantSeq: 5, wantMisses: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, evts := range tt.files {
				writeEventLog(t, dir, name, evts...)
			}
			path := filepath.Join(dir, activeLog)

			evts, err := events.ReadFilteredWithInFlight(path, events.Filter{})
			if err != nil {
				t.Fatalf("ReadFilteredWithInFlight: %v", err)
			}
			collected := NewProjector()
			collected.Apply(evts)

			p := NewProjector()
			if err := p.ColdLoad(path); err != nil {
				t.Fatalf("ColdLoad: %v", err)
			}
			if !reflect.DeepEqual(p.Beads(), collected.Beads()) {
				t.Errorf("beads = %+v, collected replay has %+v", p.Beads(), collected.Beads())
			}
			if p.LastSeq() != collected.LastSeq() || p.LastSeq() != tt.wantSeq {
				t.Errorf("lastSeq = %d, want %d (collected replay: %d)", p.LastSeq(), tt.wantSeq, collected.LastSeq())
			}
			if p.DecodeMisses() != collected.DecodeMisses() || p.DecodeMisses() != tt.wantMisses {
				t.Errorf("decodeMisses = %d, want %d (collected replay: %d)", p.DecodeMisses(), tt.wantMisses, collected.DecodeMisses())
			}
			if got := idsOf(p.Beads()); !equalIDs(got, tt.wantIDs) {
				t.Errorf("order = %v, want %v", got, tt.wantIDs)
			}
			for _, b := range p.Beads() {
				if want, ok := tt.wantStatus[b.ID]; ok && b.Status != want {
					t.Errorf("%s.status = %q, want %q", b.ID, b.Status, want)
				}
			}
		})
	}
}

func TestColdLoadErrorLeavesProjectorUnchanged(t *testing.T) {
	dir := t.TempDir()
	writeEventLog(t, dir, archive1to3,
		beadEvent(1, events.BeadCreated, "a", "closed"),
		beadEvent(2, events.BeadDeleted, "b", "open"),
		beadEvent(3, events.BeadCreated, "c", "open"))
	damaged := filepath.Join(dir, "events.jsonl.archive-20260507T120100Z-seq-4-6.gz")
	if err := os.WriteFile(damaged, []byte("not gzip"), 0o644); err != nil {
		t.Fatal(err)
	}

	load := func(p *Projector) {
		p.Apply([]events.Event{
			beadEvent(1, events.BeadCreated, "a", "open"),
			beadEvent(2, events.BeadCreated, "b", "open"),
		})
	}
	p, want := NewProjector(), NewProjector()
	load(p)
	load(want)
	if err := p.ColdLoad(filepath.Join(dir, activeLog)); err == nil {
		t.Fatal("ColdLoad of a damaged archive returned no error")
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("projector after a failed load = %+v, want it unchanged: %+v", p, want)
	}
}
