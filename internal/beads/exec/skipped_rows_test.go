package exec //nolint:revive // internal package, always imported with alias

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

var updateSkippedRowsBaseline = flag.Bool("update-skipped-rows-baseline", false, "record the pre-change List result")

func skippedRowsExecFixture(t *testing.T, n int, closed bool) beads.Store {
	t.Helper()
	dir := t.TempDir()
	rows := []map[string]any{
		{"id": "sr-z", "title": "last ID first", "status": "in_progress", "type": "task", "created_at": "2026-01-02T00:00:00Z", "metadata": map[string]any{"gc.exclude_claimants": "agent-a", "flag": true}},
		{"id": "sr-a", "title": "first ID last", "status": "open", "type": "task", "created_at": "2026-01-01T00:00:00Z", "metadata": map[string]any{"retries": 3}},
	}
	// Unlike native/bd, exec refuses every non-string exclude-claimants
	// value. Keep the #8571 trigger set distinct, including JSON null.
	values := []any{[]string{"PRIVATE-SKIPPED-ROW"}, map[string]any{"PRIVATE-SKIPPED-ROW": true}, 3, true, nil}
	statuses := []string{"open", "in_progress", "blocked", "deferred", "pinned"}
	for i := range n {
		state := statuses[i%len(statuses)]
		kind := "task"
		if i%3 == 2 {
			kind = "message"
		}
		if closed {
			state = "closed"
		}
		rows = append(rows, map[string]any{
			"id": fmt.Sprintf("sr-bad-%02d", i), "title": "PRIVATE-SKIPPED-ROW", "description": "PRIVATE-SKIPPED-ROW", "status": state, "type": kind, "ephemeral": i%3 == 1,
			"created_at": "2026-01-03T00:00:00Z",
			"metadata":   map[string]any{"gc.exclude_claimants": values[i%len(values)], "private-key": "PRIVATE-SKIPPED-ROW"},
		})
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rows.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	script := writeScript(t, dir, `
case "$1" in
  list) cat "$GC_STORE_ROOT/rows.json" ;;
  *) printf '%s\n' "$1" >> "$GC_STORE_ROOT/unexpected-ops"; exit 70 ;;
esac
`)
	store := NewStore(script)
	store.SetEnv(storeTargetEnv(dir))
	t.Cleanup(func() {
		if raw, err := os.ReadFile(filepath.Join(dir, "unexpected-ops")); !os.IsNotExist(err) {
			t.Errorf("read-only scan used unexpected operations: %s (read error %v)", raw, err)
		}
	})
	return store
}

func TestExecSkippedRowsListBaseline(t *testing.T) {
	beadstest.CheckSkippedRowsListBaseline(t, skippedRowsExecFixture(t, 5, false), "testdata/skipped_rows_list.golden.json", *updateSkippedRowsBaseline)
}

func TestExecSkippedRowsReport(t *testing.T) {
	beadstest.RunSkippedRowReaderTests(t, skippedRowsExecFixture, "exclude-claimants-not-string")
}

func TestExecSkippedRowsClassHandleConformance(t *testing.T) {
	store := skippedRowsExecFixture(t, 1, false)
	beadstest.RequireSkippedRowReader(t, store)
	beadstest.RunClassHandleCapabilityConformance(t, func(*testing.T) beads.Store { return store })
}

func TestExecSkippedRowsBackingFailure(t *testing.T) {
	store := NewStore(writeScript(t, t.TempDir(), "printf '%s\\n' 'backend unavailable' >&2\nexit 1\n"))
	reader, ok := beads.As[beadstest.SkippedRowReader](store)
	if !ok {
		t.Fatal("exec store has no skipped-row read capability")
	}
	if _, err := reader.SkippedRows(t.Context()); err == nil {
		t.Fatal("failed backing read reported success; doctor would print a false zero")
	}
}
