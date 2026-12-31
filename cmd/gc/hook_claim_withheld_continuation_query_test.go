package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// continuationRow is one row of the fake store the generated work query reads
// in these tests: open, assigned to assignee ("" for routed work), with meta.
type continuationRow struct {
	ID       string            `json:"id"`
	Status   string            `json:"status"`
	Type     string            `json:"issue_type"`
	Assignee string            `json:"assignee,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

func routedContinuationRow(id string) continuationRow {
	return continuationRow{ID: id, Status: "open", Type: "task", Metadata: map[string]string{"gc.routed_to": assignedHoldAlias}}
}

func assignedContinuationRow(id string) continuationRow {
	return continuationRow{ID: id, Status: "open", Type: "task", Assignee: assignedHoldSession, Metadata: map[string]string{"gc.routed_to": assignedHoldAlias}}
}

// migrationContinuationRow is a never-expanded workflow root routed the
// legacy way (gc.run_target), the migration tier's row.
func migrationContinuationRow(id string) continuationRow {
	return continuationRow{ID: id, Status: "open", Type: "task", Metadata: map[string]string{"gc.run_target": assignedHoldAlias, "gc.kind": "workflow"}}
}

// runContinuationQuery runs the pool seat's generated work query, the first
// read's or the withheld continuation's, over rows through the fake reader,
// with withheld named in the continuation's environment. It returns the ids
// the query served and every read it made.
func runContinuationQuery(t *testing.T, continuation bool, rows []continuationRow, withheld []string) ([]string, string) {
	t.Helper()
	if _, err := findPreferredBinary("jq"); err != nil {
		t.Skip("jq is required to run the generated work query")
	}
	a := config.Agent{Name: "worker", Dir: "example", BindingName: "pool", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1)}
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "bd"), []byte(assignedHoldFakeReader), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	rowsPath, logPath := filepath.Join(tmp, "rows.json"), filepath.Join(tmp, "reads.log")
	if err := os.WriteFile(rowsPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + tmp + string(os.PathListSeparator) + os.Getenv("PATH"),
		"FAKE_ROWS=" + rowsPath,
		"FAKE_READ_LOG=" + logPath,
		"GC_SESSION_ID=" + assignedHoldSession,
		"GC_SESSION_NAME=" + assignedHoldSessionName,
		"GC_ALIAS=" + assignedHoldAlias,
		"GC_SESSION_ORIGIN=ephemeral",
	}
	if continuation {
		env = append(env,
			config.WorkQueryWithheldEnv+"="+strings.Join(withheld, ","),
			fmt.Sprintf("%s=%d", config.WorkQueryContinuationExtraEnv, len(withheld)+config.RoutedReadyClaimWindow))
	}
	out, err := shellWorkQueryWithEnv(a.EffectiveWorkQueryFor(config.QueryTopology{WithheldContinuation: continuation}), t.TempDir(), env)
	if err != nil {
		t.Fatalf("work query failed: %v", err)
	}
	var served []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &served); err != nil {
		t.Fatalf("work query answer %q: %v", out, err)
	}
	ids := make([]string, 0, len(served))
	for _, row := range served {
		ids = append(ids, row.ID)
	}
	reads, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	return ids, string(reads)
}

// TestWithheldContinuationQueryServesTheRowBehindAFullWindow: twenty withheld
// routed rows fill the first read's window and hide the claimable row behind
// them. The continuation drops them and grows the window past them, so the row
// behind is served, by a bounded read.
func TestWithheldContinuationQueryServesTheRowBehindAFullWindow(t *testing.T) {
	var rows []continuationRow
	var withheld []string
	for i := 1; i <= 20; i++ {
		id := fmt.Sprintf("gc-w%02d", i)
		rows, withheld = append(rows, routedContinuationRow(id)), append(withheld, id)
	}
	rows = append(rows, routedContinuationRow("gc-ready"))

	first, _ := runContinuationQuery(t, false, rows, nil)
	if !reflect.DeepEqual(first, withheld) {
		t.Fatalf("the first read served %v, want the window of twenty withheld rows", first)
	}
	served, reads := runContinuationQuery(t, true, rows, withheld)
	if !reflect.DeepEqual(served, []string{"gc-ready"}) {
		t.Fatalf("the continuation served %v, want [gc-ready]", served)
	}
	// The routed window grows to 20 + 20 withheld + one page. No ready read is
	// unbounded; the wisp snapshots (`bd query`) are the first read's too.
	if !strings.Contains(reads, "--json --limit=60") {
		t.Fatalf("the continuation's routed read is not one grown window of 60:\n%s", reads)
	}
	for _, read := range strings.Split(reads, "\n") {
		if strings.HasPrefix(read, "bd ready ") && strings.Contains(read, "--limit=0") {
			t.Fatalf("the continuation read the ready queue unbounded: %s", read)
		}
	}
}

// TestWithheldContinuationQueryKeepsTierPrecedence: dropping withheld rows
// never reorders the tiers. An assigned row behind a withheld one is still
// served ahead of routed work; routed work ahead of the migration tier; and a
// tier whose rows are all withheld falls through to the next.
func TestWithheldContinuationQueryKeepsTierPrecedence(t *testing.T) {
	rows := []continuationRow{
		assignedContinuationRow("gc-a1"), assignedContinuationRow("gc-a2"),
		routedContinuationRow("gc-r1"), routedContinuationRow("gc-r2"),
		migrationContinuationRow("gc-m1"), migrationContinuationRow("gc-m2"),
	}
	for _, tc := range []struct {
		name     string
		withheld []string
		want     []string
	}{
		{"assigned ahead of routed", []string{"gc-a1"}, []string{"gc-a2"}},
		{"routed once every assignment is withheld", []string{"gc-a1", "gc-a2"}, []string{"gc-r1", "gc-r2"}},
		{"routed behind a withheld routed row", []string{"gc-a1", "gc-a2", "gc-r1"}, []string{"gc-r2"}},
		{"migration once every routed row is withheld", []string{"gc-a1", "gc-a2", "gc-r1", "gc-r2", "gc-m1"}, []string{"gc-m2"}},
		{"nothing past the last tier", []string{"gc-a1", "gc-a2", "gc-r1", "gc-r2", "gc-m1", "gc-m2"}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			served, _ := runContinuationQuery(t, true, rows, tc.withheld)
			if !reflect.DeepEqual(served, tc.want) {
				t.Fatalf("the continuation served %v, want %v", served, tc.want)
			}
		})
	}
	first, _ := runContinuationQuery(t, false, rows, nil)
	if !reflect.DeepEqual(first, []string{"gc-a1"}) {
		t.Fatalf("the first read served %v, want its single assigned row [gc-a1]", first)
	}
}
