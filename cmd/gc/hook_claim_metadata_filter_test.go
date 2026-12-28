package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// A bead store that ignores --metadata-field (Beads Cloud cells did, on ready,
// list and count) answers the generated routed tier with every routed row in
// the store. `gc hook --claim`'s Go matcher already refuses a row routed
// elsewhere, so the risk on this door is liveness: a window full of other
// agents' rows made the tier "succeed", the matcher refused them all, and the
// seat drained no_work while its own routed bead sat behind the window. These
// tests run the GENERATED work query, through the production shell runner,
// against a fake bd that ignores the metadata and unassigned predicates but
// honors --limit, and pin that the hook claims exactly the bead routed to it.

// metadataIgnoringBd answers a bounded ready read with $MF_WINDOW and an
// unbounded one with $MF_FULL, whatever metadata predicate it was given.
const metadataIgnoringBd = `#!/bin/sh
case "$1" in
  ready)
    case "$*" in
      *--assignee*) printf '[]' ;;
      *"--limit=0"*|*"--limit 0"*) printf '%s' "$MF_FULL" ;;
      *) printf '%s' "$MF_WINDOW" ;;
    esac ;;
  *) printf '[]' ;;
esac
`

func metadataFilterRows(t *testing.T, beadsIn ...beads.Bead) string {
	t.Helper()
	data, err := json.Marshal(beadsIn)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func metadataFilterRoutedBead(id, route string) beads.Bead {
	return beads.Bead{ID: id, Status: "open", Type: "task", Metadata: map[string]string{"gc.routed_to": route}}
}

func TestHookClaimOverMetadataIgnoringStoreClaimsOnlyItsOwnRoutedBead(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; the generated work query requires it")
	}
	query := (&config.Agent{Name: "worker", Dir: "rig"}).EffectiveWorkQueryFor(config.QueryTopology{})

	var window []beads.Bead
	for i := 0; i < config.RoutedReadyClaimWindow; i++ {
		window = append(window, metadataFilterRoutedBead("gcg-foreign-"+string(rune('a'+i)), "rig/other"))
	}
	owned := beads.Bead{ID: "gcg-owned", Status: "open", Type: "task", Assignee: "someone", Metadata: map[string]string{"gc.routed_to": "rig/worker"}}
	mine := metadataFilterRoutedBead("gcg-mine", "rig/worker")

	for _, tc := range []struct {
		name   string
		window []beads.Bead
		full   []beads.Bead
	}{
		// The bounded window holds only other agents' rows; the session's own
		// bead is past it.
		{"own bead behind a full window of foreign rows", window, append(append(append([]beads.Bead(nil), window...), owned), mine)},
		// Foreign and owned rows ahead of the session's bead inside the window.
		{"foreign rows ahead inside the window", []beads.Bead{window[0], owned, window[1], mine}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(metadataIgnoringBd), 0o755); err != nil {
				t.Fatal(err)
			}
			installFakeGCReadyDelegate(t, dir)
			full := tc.full
			if full == nil {
				full = tc.window
			}
			env := []string{
				"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"GC_SESSION_ORIGIN=ephemeral",
				"MF_WINDOW=" + metadataFilterRows(t, tc.window...),
				"MF_FULL=" + metadataFilterRows(t, full...),
			}
			stores := []hookStore{{dir: dir, env: env}}

			var claimed []string
			h := newFailureHookHarness()
			ops := h.ops()
			ops.Claim = func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
				claimed = append(claimed, beadID)
				return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "rig/worker"}}, true, nil
			}
			var warnings bytes.Buffer
			prevSink := workQueryWarningSink
			workQueryWarningSink = &warnings
			t.Cleanup(func() { workQueryWarningSink = prevSink })

			var stdout, stderr bytes.Buffer
			code := claimHookWorkWithRunner(query, dir, env, stores, failureClaimOptions(), ops, shellWorkQueryWithEnv, h.emitFailure, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("claim exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
			if !slices.Equal(claimed, []string{"gcg-mine"}) {
				t.Fatalf("claimed %v, want exactly [gcg-mine] (stdout %q, stderr %q)", claimed, stdout.String(), stderr.String())
			}
			if h.drained {
				t.Fatalf("the seat drained although its own routed bead was claimable")
			}
			if !strings.Contains(warnings.String(), config.WorkQueryFilterWarningPrefix) {
				t.Errorf("forwarded warnings = %q, want the work query's client-side filter warning", warnings.String())
			}
		})
	}
}

func TestForwardWorkQueryWarningsKeepsOnlyMarkerLines(t *testing.T) {
	var w bytes.Buffer
	marker := config.WorkQueryFilterWarningPrefix + " the bead store ignored --metadata-field; 3 rows filtered client-side"
	forwardWorkQueryWarnings("bd: some chatter\n"+marker+"\nmore chatter\n", &w)
	if got := w.String(); got != marker+"\n" {
		t.Fatalf("forwarded %q, want only the marker line", got)
	}
	w.Reset()
	forwardWorkQueryWarnings("bd: some chatter\n", &w)
	if w.Len() != 0 {
		t.Fatalf("forwarded %q from stderr with no marker line", w.String())
	}
}
