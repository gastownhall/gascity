package main

import (
	"slices"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/extmsg"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
)

// listQueryRecorder keeps the queries a store's List was asked.
type listQueryRecorder struct {
	beads.Store
	mu      sync.Mutex
	queries []beads.ListQuery
}

func (s *listQueryRecorder) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	s.queries = append(s.queries, q)
	s.mu.Unlock()
	return s.Store.List(q)
}

func TestSeatWorkCensusLeavesOutTranscriptsAndMail(t *testing.T) {
	work := &listQueryRecorder{Store: beads.NewMemStore()}
	rig := &listQueryRecorder{Store: beads.NewMemStore()}
	create := func(b beads.Bead) string {
		t.Helper()
		created, err := work.Create(b)
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	transcript := []string{extmsg.TranscriptLabel}
	create(beads.Bead{Title: "chat", Labels: transcript})
	create(beads.Bead{Title: "mail", Type: beadmail.MessageBeadType, Assignee: "mailed"})
	task := create(beads.Bead{Title: "work", Assignee: "worker"})
	assignedChat := create(beads.Bead{Title: "assigned chat", Labels: transcript, Assignee: "chatter"})

	cfg := servingCity()
	cfg.Rigs = []config.Rig{{Name: "rig", Path: t.TempDir()}}
	sw := testSeatWork(t.TempDir(), cfg, work, map[string]beads.Store{"rig": rig})
	for seat, want := range map[string][]string{
		"worker":  {task},
		"mailed":  nil,
		"chatter": {assignedChat},
	} {
		// The close gate asks in this scope.
		hits, err := sw.match(seatWorkQuery{scope: ReleaseScope{ids: []string{seat}}, statuses: seatWorkStatuses}, false)
		if err != nil {
			t.Fatalf("%s: %v", seat, err)
		}
		var got []string
		for _, h := range hits {
			got = append(got, h.bead.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: work = %v, want %v", seat, got, want)
		}
	}

	check := func(name string, s *listQueryRecorder, labels []string) {
		t.Helper()
		if len(s.queries) != len(seatWorkStatuses) {
			t.Fatalf("%s: %d lists, want %d", name, len(s.queries), len(seatWorkStatuses))
		}
		for _, q := range s.queries {
			if !slices.Equal(q.ExcludeTypes, []string{beadmail.MessageBeadType}) || !slices.Equal(q.ExcludeUnassignedLabels, labels) {
				t.Errorf("%s: list %q excludes types %v and labels %v, want [message] and %v",
					name, q.Status, q.ExcludeTypes, q.ExcludeUnassignedLabels, labels)
			}
		}
	}
	// Only the city store holds transcripts.
	check("city", work, transcript)
	check("rig", rig, nil)
}

func TestSeatWorkOneSeatReadExcludesNothing(t *testing.T) {
	work := &listQueryRecorder{Store: beads.NewMemStore()}
	scope := ReleaseScope{ids: []string{"worker"}}
	sw := seatWorkFor(testWorkLegs(t.TempDir(), servingCity(), work, nil), scope)
	if _, err := sw.has(seatWorkQuery{scope: scope, statuses: seatWorkStatuses}); err != nil {
		t.Fatal(err)
	}
	for _, q := range work.queries {
		if len(q.ExcludeTypes) != 0 || len(q.ExcludeUnassignedLabels) != 0 {
			t.Errorf("seat read excludes %v / %v, want nothing", q.ExcludeTypes, q.ExcludeUnassignedLabels)
		}
	}
}
