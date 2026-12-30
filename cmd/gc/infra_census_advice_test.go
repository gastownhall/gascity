package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
)

// seedForeignInfraRows fills a work store with the infrastructure rows an
// earlier single-store city leaves behind, plus work beads that must not be
// counted, and returns the infrastructure ids it created.
func seedForeignInfraRows(t *testing.T, source beads.Store) []string {
	t.Helper()
	var ids []string
	add := func(b beads.Bead) {
		ids = append(ids, mustCreateInfraBead(t, source, b).ID)
	}
	add(beads.Bead{Title: "SECRET-session-title", Type: "session", Assignee: "SECRET-assignee", Labels: []string{"SECRET-label"}})
	add(beads.Bead{Title: "SECRET-session-title-2", Type: "session"})
	add(beads.Bead{Title: "SECRET-mail-subject", Type: "message", Description: "SECRET-mail-body", From: "SECRET-sender", Labels: []string{"SECRET-mail-label"}, Metadata: map[string]string{"SECRET-key": "SECRET-value"}})
	add(beads.Bead{Title: "SECRET-step", Type: "task", Metadata: map[string]string{"gc.root_bead_id": "old-1", "SECRET-step-key": "SECRET-step-value"}})
	add(beads.Bead{Title: "SECRET-order", Type: "task", Labels: []string{"order-tracking"}})
	add(beads.Bead{Title: "SECRET-nudge", Type: "chore", Labels: []string{"gc:nudge"}})
	mustCreateInfraBead(t, source, beads.Bead{Title: "plain work", Type: "task"})
	mustCreateInfraBead(t, source, beads.Bead{Title: "presence", Type: citypresence.BeadType, Labels: []string{citypresence.Label}})
	return ids
}

// TestStorageGateRefusalCountsTheForeignInfraRows: a city with no marker over a
// work store holding infrastructure rows refuses exactly as before, and the
// refusal says what tripped it — the count, the per-class and per-type
// breakdown, sample ids — names who could have written them, and gives both
// choices, leading with the census rather than the missing binding root.
func TestStorageGateRefusalCountsTheForeignInfraRows(t *testing.T) {
	cityPath := t.TempDir()
	cfg := infraSplitConfig(filepath.Join(t.TempDir(), "store"))
	source := stubInfraMigrationSource(t)
	ids := seedForeignInfraRows(t, source)
	target := mustResolveInfraTarget(t, cityPath, cfg)

	var stderr bytes.Buffer
	rec := events.NewFake()
	routes, err := storageBootGate(cityPath, cfg, "gc start", rec, &stderr)
	if err == nil {
		_ = routes.close()
		t.Fatal("a city with no marker over infrastructure rows started")
	}
	msg := err.Error()
	for _, want := range []string{
		"the work store holds 6 infrastructure bead(s)",
		"workflow/formula steps 1 [task 1]; mail 1 [message 1]; sessions 2 [session 2]; order runs 1 [task 1]; nudges 1 [chore 1]",
		" and 1 more",
		"no convergence marker exists at " + target.MarkerPath(),
		"over work beads alone it would have started",
		"has no infrastructure state of its own",
		"ANOTHER city",
		"If this city IS that older city adding [storage]",
		storageMigrationCommand,
		"DELETES them from the work store",
		"on this machine or any other",
		"an empty or work-only project",
		"Starting a split city on a store that already has beads",
		// The probe stays, as a secondary line, with its hazard.
		"could not read that binding",
		"is not evidence",
		"not mounted",
		"divergent",
		"Do NOT revert",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not contain %q:\n%s", want, msg)
		}
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	for _, id := range sorted[:infraStrandedIDsReported] {
		if !strings.Contains(msg, id) {
			t.Errorf("the refusal does not name sample id %s:\n%s", id, msg)
		}
	}
	if strings.Contains(msg, "SECRET") {
		t.Errorf("the refusal printed bead content (a title, body, label, metadata, assignee or sender):\n%s", msg)
	}
	if strings.Contains(stderr.String(), "SECRET") {
		t.Errorf("stderr carried bead content:\n%s", stderr.String())
	}
	event, payload := decodeStorageBindingOutcome(t, rec)
	if !strings.Contains(payload.Invariant, "the work store holds 6 infrastructure bead(s)") {
		t.Errorf("the %s event does not carry the census: %+v", event.Type, payload)
	}
	if raw := fmt.Sprintf("%+v %s", event, event.Payload); strings.Contains(raw, "SECRET") {
		t.Errorf("the event carried bead content: %s", raw)
	}
	if strings.Contains(msg, "has not migrated onto it") {
		t.Errorf("the refusal asserted this city never migrated:\n%s", msg)
	}
	census := strings.Index(msg, "infrastructure bead(s)")
	probe := strings.Index(msg, "could not read that binding")
	remedy := strings.Index(msg, storageMigrationCommand)
	if census > probe || probe > remedy {
		t.Errorf("want census, then the probe hazard, then the remedy; got offsets %d, %d, %d:\n%s", census, probe, remedy, msg)
	}
	if _, err := os.Stat(target.MarkerPath()); !os.IsNotExist(err) {
		t.Errorf("a refusing gate wrote a marker: %v", err)
	}
}

// TestStorageGateStartsOverWorkBeadsAndPresenceRecords pins case (b): a city
// with no marker over a work store holding only work beads, presence records
// included, is a genesis, not the refusal.
func TestStorageGateStartsOverWorkBeadsAndPresenceRecords(t *testing.T) {
	cityPath := t.TempDir()
	cfg := infraSplitConfig(filepath.Join(t.TempDir(), "store"))
	source := stubInfraMigrationSource(t)
	mustCreateInfraBead(t, source, beads.Bead{Title: "a task", Type: "task"})
	mustCreateInfraBead(t, source, beads.Bead{Title: "a bug", Type: "bug"})
	mustCreateInfraBead(t, source, beads.Bead{Title: "presence", Type: citypresence.BeadType, Labels: []string{citypresence.Label}})
	target := mustResolveInfraTarget(t, cityPath, cfg)

	var stderr bytes.Buffer
	routes, err := storageBootGate(cityPath, cfg, "gc start", nil, &stderr)
	if err != nil {
		t.Fatalf("a city over work beads alone was refused: %v", err)
	}
	t.Cleanup(func() { _ = routes.close() })
	if _, err := os.Stat(target.MarkerPath()); err != nil {
		t.Errorf("genesis wrote no marker: %v", err)
	}
}

// TestInfraCensusBreakdownCountsByClassAndType pins the breakdown format: the
// classifier's declared class order, per-type counts sorted by type.
func TestInfraCensusBreakdownCountsByClassAndType(t *testing.T) {
	rows := []infraCensusRow{
		{ID: "a", Type: "session", Class: coordclass.ClassSessions},
		{ID: "b", Type: "gate", Class: coordclass.ClassSessions},
		{ID: "c", Type: "session", Class: coordclass.ClassSessions},
		{ID: "d", Type: "molecule", Class: coordclass.ClassGraph},
		{ID: "e", Type: "", Class: coordclass.ClassNudges},
	}
	got := infraCensusBreakdown(rows)
	want := "workflow/formula steps 1 [molecule 1]; sessions 3 [gate 1, session 2]; nudges 1 [untyped 1]"
	if got != want {
		t.Errorf("breakdown = %q, want %q", got, want)
	}
}

// TestUnconvergedAdviceWithoutCensusIsUnchanged: the operator command's
// unconverged reports carry no census and keep their sentence.
func TestUnconvergedAdviceWithoutCensusIsUnchanged(t *testing.T) {
	report := infraMigrationReport{Outcome: infraMigrationUnconverged, Target: infraBindingTarget{Binding: "infra", Root: "/x/.gc/store"}}
	got := infraMigrationOperatorAdvice(report, "gc start")
	if !strings.Contains(got, "has not migrated onto it") || strings.Contains(got, "infrastructure bead(s)") {
		t.Errorf("advice without a census changed: %s", got)
	}
}
