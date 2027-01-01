//go:build acceptance_bd_contract

// Beads CLI contract acceptance test.
//
// Exercises every bd CLI command that gastown code depends on. When the
// beads dependency pin is bumped, this test catches removed or renamed
// commands before they reach users.
//
// Context: quad341 hit multiple breakages upgrading gastown because beads
// v0.62 removed CLI commands (bd slot, bd merge-slot, multi-rig routing)
// that gastown depended on. This test is the contract firewall.
//
// Each sub-test verifies:
//   - The command exits successfully (exit code 0)
//   - The output format is parseable by gastown code (JSON where used)
package acceptance_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	helpers "github.com/gastownhall/gascity/test/acceptance/helpers"
)

// runBD executes a bd command in dir with BEADS_DIR set to dir/.beads.
// Returns combined output and any error.
func runBD(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	out, err := bdCommand(t, dir, args...).CombinedOutput()
	return string(out), err
}

// runBDStdout runs a bd command like runBD but returns stdout alone, for a
// caller that parses it the way gc does: gc reads stdout, never stderr.
func runBDStdout(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	out, err := bdCommand(t, dir, args...).Output()
	return string(out), err
}

// bdCommand builds a bd command that runs in dir with BEADS_DIR set to
// dir/.beads.
func bdCommand(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()
	bdPath := helpers.RequireBD(t)
	cmd := helpers.ToolCommand(t, bdPath, args...)
	cmd.Dir = dir
	// BEADS_TEST_MODE keeps bd's detached metrics flusher from racing the
	// TempDir teardown (ga-aik16g).
	cmd.Env = append(cmd.Env, "BEADS_DIR="+filepath.Join(dir, ".beads"), beadstest.EnvBeadsTestMode+"=1")
	return cmd
}

// requireBD runs a bd command and fails the test if it returns non-zero.
func requireBD(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runBD(t, dir, args...)
	if err != nil {
		t.Fatalf("bd %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// initBeadsDir creates a temp directory and initializes a beads database.
// Returns the directory path.
func initBeadsDir(t *testing.T) string {
	t.Helper()
	helpers.RequireBD(t)
	dir := beadstest.GuardedTempDir(t)
	requireBD(t, dir, "init", "-p", "ct", "--skip-hooks", "-q")
	return dir
}

// createBead creates a bead with the given title and returns its ID
// extracted from JSON output.
func createBead(t *testing.T, dir, title string) string {
	t.Helper()
	out := requireBD(t, dir, "create", "--json", title, "-t", "task")
	id := extractBeadID(t, out)
	if id == "" {
		t.Fatalf("bd create returned no bead ID in output:\n%s", out)
	}
	return id
}

// extractBeadID parses the bead ID from bd create --json output.
// bd create returns a JSON object with an "id" field.
func extractBeadID(t *testing.T, jsonOut string) string {
	t.Helper()
	// bd may emit preamble before JSON; find the first '{'.
	idx := strings.Index(jsonOut, "{")
	if idx < 0 {
		return ""
	}
	var issue struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(jsonOut[idx:]), &issue); err != nil {
		t.Fatalf("parsing bd create JSON: %v\nraw: %s", err, jsonOut)
	}
	return issue.ID
}

// beadShown reports whether bd show --json resolves id. A failing show
// means the bead is gone; a successful one must list it in its JSON array.
func beadShown(t *testing.T, dir, id string) bool {
	t.Helper()
	out, err := runBD(t, dir, "show", "--json", id)
	if err != nil {
		return false
	}
	idx := strings.Index(out, "[")
	if idx < 0 {
		t.Fatalf("bd show --json %s returned no JSON array:\n%s", id, out)
	}
	var issues []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
		t.Fatalf("bd show --json %s not parseable: %v\n%s", id, err, out)
	}
	for _, iss := range issues {
		if iss.ID == id {
			return true
		}
	}
	return false
}

// --- Contract tests ---

// TestBdBasicCRUD exercises all basic CRUD operations against a single
// shared beads directory. Subtests run sequentially.
func TestBdBasicCRUD(t *testing.T) {
	dir := initBeadsDir(t)

	t.Run("Init", func(t *testing.T) {
		beadsDir := filepath.Join(dir, ".beads")
		if _, err := os.Stat(beadsDir); err != nil {
			t.Fatalf(".beads directory not created after bd init: %v", err)
		}
	})

	// --- Create variants ---

	t.Run("CreateJSON", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "contract test bead", "-t", "task")

		// Must contain valid JSON with id, status, and issue_type fields.
		idx := strings.Index(out, "{")
		if idx < 0 {
			t.Fatalf("bd create --json returned no JSON object:\n%s", out)
		}

		var issue struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Status    string `json:"status"`
			IssueType string `json:"issue_type"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issue); err != nil {
			t.Fatalf("bd create --json output not parseable: %v\n%s", err, out)
		}
		if issue.ID == "" {
			t.Fatal("bd create --json returned empty id")
		}
		if issue.Status == "" {
			t.Fatal("bd create --json returned empty status")
		}
	})

	t.Run("CreateWithLabels", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "labeled bead",
			"-t", "task", "--labels", "pool:test-agent")

		idx := strings.Index(out, "{")
		if idx < 0 {
			t.Fatalf("no JSON in output:\n%s", out)
		}
		var issue struct {
			ID     string   `json:"id"`
			Labels []string `json:"labels"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issue); err != nil {
			t.Fatalf("parsing output: %v\n%s", err, out)
		}
		if issue.ID == "" {
			t.Fatal("no id in output")
		}

		// Read the bead back and verify the label is actually set.
		showOut := requireBD(t, dir, "show", "--json", issue.ID)
		showIdx := strings.Index(showOut, "[")
		if showIdx < 0 {
			t.Fatalf("bd show returned no JSON array:\n%s", showOut)
		}
		var shown []struct {
			Labels []string `json:"labels"`
		}
		if err := json.Unmarshal([]byte(showOut[showIdx:]), &shown); err != nil {
			t.Fatalf("parsing show output: %v\n%s", err, showOut)
		}
		if len(shown) == 0 {
			t.Fatal("bd show returned empty array")
		}
		found := false
		for _, l := range shown[0].Labels {
			if l == "pool:test-agent" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("label %q not found on bead after create; labels = %v", "pool:test-agent", shown[0].Labels)
		}
	})

	t.Run("CreateWithMetadata", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "metadata bead",
			"-t", "task", "--metadata", `{"from":"test","gc.routed_to":"agent-1"}`)

		idx := strings.Index(out, "{")
		if idx < 0 {
			t.Fatalf("no JSON in output:\n%s", out)
		}
		var issue struct {
			ID       string            `json:"id"`
			Metadata map[string]string `json:"metadata"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issue); err != nil {
			// Metadata may be returned with non-string values; tolerate that.
			var fallback struct {
				ID string `json:"id"`
			}
			if err2 := json.Unmarshal([]byte(out[idx:]), &fallback); err2 != nil {
				t.Fatalf("parsing output: %v\n%s", err, out)
			}
			if fallback.ID == "" {
				t.Fatal("no id in output")
			}
			return
		}
		if issue.ID == "" {
			t.Fatal("no id in output")
		}
	})

	t.Run("CreateWithParent", func(t *testing.T) {
		parentID := createBead(t, dir, "molecule root")

		out := requireBD(t, dir, "create", "--json", "step 1",
			"-t", "task", "--parent", parentID)
		childID := extractBeadID(t, out)
		if childID == "" {
			t.Fatal("no child id returned")
		}

		// Verify the child's parent field.
		showOut := requireBD(t, dir, "show", "--json", childID)
		if !strings.Contains(showOut, parentID) {
			t.Fatalf("child bead does not reference parent %s:\n%s", parentID, showOut)
		}
	})

	t.Run("CreateWithAssignee", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "assigned work",
			"-t", "task", "--assignee", "test-polecat")
		id := extractBeadID(t, out)
		if id == "" {
			t.Fatal("no id returned")
		}

		// Read the bead back and verify the assignee is actually set.
		showOut := requireBD(t, dir, "show", "--json", id)
		showIdx := strings.Index(showOut, "[")
		if showIdx < 0 {
			t.Fatalf("bd show returned no JSON array:\n%s", showOut)
		}
		var shown []struct {
			Assignee string `json:"assignee"`
		}
		if err := json.Unmarshal([]byte(showOut[showIdx:]), &shown); err != nil {
			t.Fatalf("parsing show output: %v\n%s", err, showOut)
		}
		if len(shown) == 0 {
			t.Fatal("bd show returned empty array")
		}
		if shown[0].Assignee != "test-polecat" {
			t.Fatalf("assignee = %q, want %q", shown[0].Assignee, "test-polecat")
		}
	})

	t.Run("CreateWithPriority", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "priority work",
			"-t", "task", "--priority", "1")
		id := extractBeadID(t, out)
		if id == "" {
			t.Fatal("no id returned")
		}

		// Read the bead back and verify the priority is actually set.
		showOut := requireBD(t, dir, "show", "--json", id)
		showIdx := strings.Index(showOut, "[")
		if showIdx < 0 {
			t.Fatalf("bd show returned no JSON array:\n%s", showOut)
		}
		var shown []struct {
			Priority json.RawMessage `json:"priority"`
		}
		if err := json.Unmarshal([]byte(showOut[showIdx:]), &shown); err != nil {
			t.Fatalf("parsing show output: %v\n%s", err, showOut)
		}
		if len(shown) == 0 {
			t.Fatal("bd show returned empty array")
		}
		// Priority may be returned as int or string depending on bd version;
		// either way, the raw JSON must contain "1".
		if shown[0].Priority == nil || !strings.Contains(string(shown[0].Priority), "1") {
			t.Fatalf("priority = %s, want value containing %q", string(shown[0].Priority), "1")
		}
	})

	t.Run("CreateWithDescription", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "described bead",
			"-t", "task", "--description", "full description of work")
		id := extractBeadID(t, out)
		if id == "" {
			t.Fatal("no id returned")
		}

		// Read the bead back and verify the description is actually set.
		showOut := requireBD(t, dir, "show", "--json", id)
		showIdx := strings.Index(showOut, "[")
		if showIdx < 0 {
			t.Fatalf("bd show returned no JSON array:\n%s", showOut)
		}
		var shown []struct {
			Description string `json:"description"`
		}
		if err := json.Unmarshal([]byte(showOut[showIdx:]), &shown); err != nil {
			t.Fatalf("parsing show output: %v\n%s", err, showOut)
		}
		if len(shown) == 0 {
			t.Fatal("bd show returned empty array")
		}
		if shown[0].Description != "full description of work" {
			t.Fatalf("description = %q, want %q", shown[0].Description, "full description of work")
		}
	})

	t.Run("CreateGraphJSON", func(t *testing.T) {
		// Write a minimal graph plan file. The plan must have at least
		// one node with a "key" field — bd rejects empty graphs and
		// nodes without keys.
		plan := `{"nodes":[{"key":"root","title":"graph root","issue_type":"task"}],"edges":[]}`
		planFile := filepath.Join(dir, "graph-plan.json")
		if err := os.WriteFile(planFile, []byte(plan), 0o644); err != nil {
			t.Fatalf("writing graph plan: %v", err)
		}

		out, err := runBD(t, dir, "create", "--graph", planFile, "--json")
		if err != nil {
			// bd create --graph may not be available in all versions.
			// If the command is unrecognized, skip rather than fail.
			if strings.Contains(out, "unknown") || strings.Contains(out, "unrecognized") {
				t.Skipf("bd create --graph not supported in this version: %s", out)
			}
			t.Fatalf("bd create --graph failed: %v\n%s", err, out)
		}

		// Output should contain JSON with created IDs.
		idx := strings.Index(out, "{")
		arrIdx := strings.Index(out, "[")
		if idx < 0 && arrIdx < 0 {
			t.Fatalf("bd create --graph returned no JSON:\n%s", out)
		}
	})

	// --- Show ---

	t.Run("ShowJSON", func(t *testing.T) {
		id := createBead(t, dir, "show test bead")

		out := requireBD(t, dir, "show", "--json", id)

		// bd show --json returns a JSON array of issues.
		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd show --json returned no JSON array:\n%s", out)
		}

		var issues []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Title  string `json:"title"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("bd show --json output not parseable as array: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd show --json returned empty array")
		}
		if issues[0].ID != id {
			t.Fatalf("bd show --json returned wrong id: got %q, want %q", issues[0].ID, id)
		}
		if issues[0].Status == "" {
			t.Fatal("bd show --json returned empty status field")
		}
	})

	// --- Query ---

	// BdStore.Get proves a bd show miss with `bd query --json 'id="<id>"'
	// --all --limit 1` (bdShowMissError), so bd must carry the quoted ID
	// verbatim and match it exactly. This workspace holds only a bead and its
	// child, so every other ID, from a strict prefix of the bead's ID to the
	// dot, slash, space and double-underscore shapes of child bead IDs and
	// session names, must answer an empty array.
	t.Run("QueryExactIDLiteral", func(t *testing.T) {
		qdir := initBeadsDir(t)
		parentID := createBead(t, qdir, "query root")
		childID := extractBeadID(t, requireBD(t, qdir, "create", "--json", "query step",
			"-t", "task", "--parent", parentID))
		if childID == "" {
			t.Fatal("no child id returned")
		}
		for _, tc := range []struct {
			id   string
			want []string
		}{
			{id: parentID, want: []string{parentID}},
			{id: childID, want: []string{childID}},
			{id: parentID[:len(parentID)-1]},
			{id: "ga-abc.9"},
			{id: "gascity/worker-1"},
			{id: "gascity/worker 1"},
			{id: "gascity--gc__worker-1"},
		} {
			out := requireBD(t, qdir, "query", "--json", `id="`+tc.id+`"`, "--all", "--limit", "1")
			idx := strings.Index(out, "[")
			if idx < 0 {
				t.Fatalf("bd query --json for id %q returned no JSON array:\n%s", tc.id, out)
			}
			var rows []struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(out[idx:]), &rows); err != nil {
				t.Fatalf("bd query --json for id %q not parseable as array: %v\n%s", tc.id, err, out)
			}
			var got []string
			for _, row := range rows {
				got = append(got, row.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("bd query for id %q returned %q, want %q", tc.id, got, tc.want)
			}
		}
	})

	// --- List variants ---

	t.Run("ListJSON", func(t *testing.T) {
		createBead(t, dir, "list test bead")

		out := requireBD(t, dir, "list", "--json", "--limit", "0", "--include-infra")

		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd list --json returned no JSON array:\n%s", out)
		}

		var issues []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("bd list --json output not parseable: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd list --json returned empty array — expected at least one bead")
		}
	})

	t.Run("ListByLabel", func(t *testing.T) {
		// Create a bead with a specific label.
		requireBD(t, dir, "create", "--json", "labeled for query",
			"-t", "task", "--labels", "contract-test:query")

		// Create a bead without the label.
		createBead(t, dir, "unlabeled bead")

		out := requireBD(t, dir, "list", "--json",
			"--label=contract-test:query", "--all", "--include-infra", "--limit", "10")

		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd list --label returned no JSON array:\n%s", out)
		}

		var issues []struct {
			ID    string   `json:"id"`
			Title string   `json:"title"`
			Label []string `json:"labels"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("parsing: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd list --label returned empty — expected at least the labeled bead")
		}
		for _, iss := range issues {
			if iss.Title == "unlabeled bead" {
				t.Error("bd list --label returned the unlabeled bead — filter broken")
			}
		}
	})

	t.Run("ListByAssignee", func(t *testing.T) {
		requireBD(t, dir, "create", "--json", "assigned bead",
			"-t", "task", "--assignee", "test-agent")

		out := requireBD(t, dir, "list", "--json",
			"--assignee=test-agent", "--status=open",
			"--include-infra", "--limit", "10")

		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("no JSON array in output:\n%s", out)
		}

		var issues []struct {
			ID       string `json:"id"`
			Assignee string `json:"assignee"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("parsing: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd list --assignee returned empty — expected the assigned bead")
		}
	})

	t.Run("ListByMetadataField", func(t *testing.T) {
		requireBD(t, dir, "create", "--json", "routed bead",
			"-t", "task", "--metadata", `{"gc.routed_to":"test-agent"}`)

		out, err := runBD(t, dir, "list", "--json", "--all", "--include-infra",
			"--limit", "10", "--metadata-field", "gc.routed_to=test-agent")
		if err != nil {
			if strings.Contains(out, "unknown flag") {
				t.Skip("bd version does not support --metadata-field")
			}
			t.Fatalf("bd list --metadata-field failed: %v\n%s", err, out)
		}

		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("no JSON array in output:\n%s", out)
		}

		var issues []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("parsing: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd list --metadata-field returned empty — expected the routed bead")
		}
	})

	// --- Update variants ---

	t.Run("UpdateStatus", func(t *testing.T) {
		id := createBead(t, dir, "update status bead")

		requireBD(t, dir, "update", "--json", id, "--status", "in_progress")

		out := requireBD(t, dir, "show", "--json", id)
		if !strings.Contains(out, "in_progress") {
			t.Fatalf("bead status not updated to in_progress:\n%s", out)
		}
	})

	t.Run("UpdateAddLabel", func(t *testing.T) {
		id := createBead(t, dir, "label test bead")

		requireBD(t, dir, "update", "--json", id, "--add-label", "pool:test-agent")

		out := requireBD(t, dir, "show", "--json", id)
		if !strings.Contains(out, "pool:test-agent") {
			t.Fatalf("label not added:\n%s", out)
		}
	})

	t.Run("UpdateRemoveLabel", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "remove label bead",
			"-t", "task", "--labels", "to-remove")
		id := extractBeadID(t, out)

		requireBD(t, dir, "update", "--json", id, "--remove-label", "to-remove")

		showOut := requireBD(t, dir, "show", "--json", id)
		if strings.Contains(showOut, "to-remove") {
			t.Fatalf("label not removed:\n%s", showOut)
		}
	})

	t.Run("UpdateSetMetadata", func(t *testing.T) {
		id := createBead(t, dir, "metadata update bead")

		requireBD(t, dir, "update", "--json", id,
			"--set-metadata", "gc.routed_to=test-agent",
			"--set-metadata", "from=mayor")

		out := requireBD(t, dir, "show", "--json", id)
		if !strings.Contains(out, "gc.routed_to") {
			t.Fatalf("metadata not set:\n%s", out)
		}
	})

	t.Run("UpdateTitle", func(t *testing.T) {
		id := createBead(t, dir, "original title")

		requireBD(t, dir, "update", "--json", id, "--title", "updated title")

		out := requireBD(t, dir, "show", "--json", id)
		if !strings.Contains(out, "updated title") {
			t.Fatalf("title not updated:\n%s", out)
		}
	})

	// --- Close ---

	t.Run("CloseJSON", func(t *testing.T) {
		id := createBead(t, dir, "close test bead")

		requireBD(t, dir, "close", "--json", id)

		// Verify the bead is now closed via bd show.
		out := requireBD(t, dir, "show", "--json", id)
		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd show after close returned no JSON:\n%s", out)
		}
		var issues []struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("parsing: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd show after close returned empty array")
		}
		if issues[0].Status != "closed" {
			t.Fatalf("bead status after close = %q, want %q", issues[0].Status, "closed")
		}
	})

	t.Run("CloseBatch", func(t *testing.T) {
		id1 := createBead(t, dir, "batch close 1")
		id2 := createBead(t, dir, "batch close 2")

		requireBD(t, dir, "close", "--json", id1, id2)

		// Verify both are closed.
		for _, id := range []string{id1, id2} {
			out := requireBD(t, dir, "show", "--json", id)
			if !strings.Contains(out, `"closed"`) {
				t.Errorf("bead %s not closed after batch close", id)
			}
		}
	})

	// --- Comment ---

	t.Run("Comment", func(t *testing.T) {
		id := createBead(t, dir, "comment test bead")

		// Try "bd comment" first (newer bd), fall back to "bd comments add".
		_, err := runBD(t, dir, "comment", id, "test comment from contract test")
		if err != nil {
			requireBD(t, dir, "comments", "add", id, "test comment from contract test")
		}
	})

	// --- Ready ---

	t.Run("ReadyJSON", func(t *testing.T) {
		createBead(t, dir, "ready test bead")

		out := requireBD(t, dir, "ready", "--json", "--limit", "0")

		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd ready --json returned no JSON array:\n%s", out)
		}
		var issues []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &issues); err != nil {
			t.Fatalf("bd ready --json not parseable: %v\n%s", err, out)
		}
		if len(issues) == 0 {
			t.Fatal("bd ready --json returned empty — expected at least one ready bead")
		}
	})

	t.Run("ReadyWithLabelFilter", func(t *testing.T) {
		requireBD(t, dir, "create", "--json", "pool work",
			"-t", "task", "--labels", "pool:mypool")

		// Should succeed without error even if no results match.
		out, err := runBD(t, dir, "ready", "--label=pool:mypool", "--unassigned", "--limit=1")
		// bd returns exit 1 for "no results" which is acceptable.
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
				// Acceptable: no ready work found (bead may need deps resolved).
				return
			}
			t.Fatalf("bd ready --label failed unexpectedly: %v\n%s", err, out)
		}
	})

	// --- Output field completeness ---

	t.Run("OutputFieldCompleteness", func(t *testing.T) {
		out := requireBD(t, dir, "create", "--json", "field check",
			"-t", "task", "--assignee", "check-agent",
			"--labels", "check-label",
			"--metadata", `{"check_key":"check_val"}`)

		idx := strings.Index(out, "{")
		if idx < 0 {
			t.Fatalf("no JSON:\n%s", out)
		}

		// Parse into a map to check field presence without caring about values.
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out[idx:]), &raw); err != nil {
			t.Fatalf("parsing: %v\n%s", err, out)
		}

		// Fields that gastown's bdIssue struct depends on.
		requiredFields := []string{
			"id",
			"title",
			"status",
			"issue_type",
			"created_at",
		}
		for _, field := range requiredFields {
			if _, ok := raw[field]; !ok {
				t.Errorf("bd create --json output missing required field %q", field)
			}
		}
	})

	// --- Config ---

	t.Run("ConfigSet", func(t *testing.T) {
		requireBD(t, dir, "config", "set", "export.auto", "false")
		out := requireBD(t, dir, "config", "get", "export.auto")
		if strings.TrimSpace(out) != "false" {
			t.Fatalf("bd config get export.auto = %q, want false", strings.TrimSpace(out))
		}
	})

	t.Run("ConfigGetIssuePrefix", func(t *testing.T) {
		out := requireBD(t, dir, "config", "get", "issue_prefix")
		if strings.TrimSpace(out) != "ct" {
			t.Fatalf("bd config get issue_prefix = %q, want ct", strings.TrimSpace(out))
		}
	})

	// --- Ping ---
	//
	// gc shells out to bd ping in two places: the dashboard's store-health
	// sampler (internal/api/dashboardbff, `ping --db <.beads> --json`) and the
	// proxied-server migration check (cmd/gc/cmd_beads_city_migrate_proxied.go,
	// `ping --json`). Both read stdout only, and the sampler's parsePingCheck
	// requires it to be a JSON object that starts with '{' and carries "status"
	// (ok, case-insensitive) or "error". --readonly is deliberately not part of
	// this contract: the proxied-server provider rejects it.

	t.Run("PingJSON", func(t *testing.T) {
		assertBdPingOK(t, dir, "ping", "--json")
	})

	t.Run("PingDBFlagJSON", func(t *testing.T) {
		assertBdPingOK(t, dir, "ping", "--db", filepath.Join(dir, ".beads"), "--json")
	})

	t.Run("PingWithoutStoreFails", func(t *testing.T) {
		// gc treats a non-zero exit as "store down"; a ping that exited 0
		// with no store behind it would read as healthy.
		empty := beadstest.GuardedTempDir(t)
		if out, err := runBDStdout(t, empty, "ping", "--json"); err == nil {
			t.Fatalf("bd ping --json with no .beads store exited 0, want non-zero:\n%s", out)
		}
	})

	// --- Ready type exclusion ---

	// gc's beads.readyExcludeTypes lists thirteen infrastructure types; bd's own
	// ready query excludes only seven of them. gc's stores re-filter bd's rows,
	// so gc readers are unaffected, but a raw `bd ready` returns the other six.
	// This pins bd's side of that skew so the contract radar names it when bd
	// starts (or stops) excluding a type, which is the moment gc's list and the
	// comment on it need revisiting. ga-tzh9bl.
	t.Run("ReadyNativeTypeExclusion", func(t *testing.T) {
		nativelyExcluded := []string{"merge-request", "gate", "molecule", "message", "agent", "role", "rig"}
		gcOnlyExcluded := []string{"step", "convoy", "session", "startup-health-episode", "op", "stalled-bead-episode"}
		all := slices.Concat(nativelyExcluded, gcOnlyExcluded)

		requireBD(t, dir, "config", "set", "types.custom", strings.Join(all, ","))
		typeByID := map[string]string{}
		for _, typ := range all {
			out := requireBD(t, dir, "create", "--json", "ready exclusion "+typ, "-t", typ)
			typeByID[extractBeadID(t, out)] = typ
		}

		out := requireBD(t, dir, "ready", "--json", "--limit", "0")
		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd ready --json returned no JSON array:\n%s", out)
		}
		var ready []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &ready); err != nil {
			t.Fatalf("bd ready --json not parseable: %v\n%s", err, out)
		}
		var returned []string
		for _, r := range ready {
			if typ, ok := typeByID[r.ID]; ok {
				returned = append(returned, typ)
			}
		}
		slices.Sort(returned)
		want := slices.Clone(gcOnlyExcluded)
		slices.Sort(want)
		if !slices.Equal(returned, want) {
			t.Fatalf("bd ready returned infra types %v, want exactly %v (bd's native exclusion list changed: update beads.readyExcludeTypes' comment and this pin)", returned, want)
		}
	})
}

// assertBdPingOK runs bd ping with args in dir and checks the shape gc's
// store-health sampler parses: exit 0, stdout a JSON object that starts with
// '{' and whose "status" is "ok" (case-insensitive).
func assertBdPingOK(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := runBDStdout(t, dir, args...)
	if err != nil {
		t.Fatalf("bd %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	trimmed := strings.TrimSpace(out)
	if !strings.HasPrefix(trimmed, "{") {
		t.Fatalf("bd %s stdout does not start with '{' (gc reads stdout only):\n%s", strings.Join(args, " "), out)
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		t.Fatalf("bd %s stdout not parseable as a JSON object: %v\n%s", strings.Join(args, " "), err, out)
	}
	if !strings.EqualFold(payload.Status, "ok") {
		t.Fatalf("bd %s status = %q, want ok:\n%s", strings.Join(args, " "), payload.Status, out)
	}
}

// TestBdDependencies exercises all dependency operations against a single
// shared beads directory.
func TestBdDependencies(t *testing.T) {
	dir := initBeadsDir(t)

	t.Run("DepAdd", func(t *testing.T) {
		parent := createBead(t, dir, "parent bead")
		child := createBead(t, dir, "child bead")

		requireBD(t, dir, "dep", "add", parent, child, "--type", "blocks")
	})

	t.Run("DepListJSON", func(t *testing.T) {
		parent := createBead(t, dir, "dep parent")
		child := createBead(t, dir, "dep child")

		requireBD(t, dir, "dep", "add", parent, child, "--type", "blocks")

		out := requireBD(t, dir, "dep", "list", parent, "--json")

		// bd dep list --json returns a JSON array.
		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd dep list --json returned no JSON array:\n%s", out)
		}
		if err := json.Unmarshal([]byte(out[idx:]), &json.RawMessage{}); err != nil {
			t.Fatalf("bd dep list --json output not parseable: %v\n%s", err, out)
		}
	})

	t.Run("DepListDirection", func(t *testing.T) {
		parent := createBead(t, dir, "dir parent")
		child := createBead(t, dir, "dir child")

		requireBD(t, dir, "dep", "add", parent, child, "--type", "blocks")

		// direction=up from child should show parent.
		out := requireBD(t, dir, "dep", "list", child, "--json", "--direction=up")

		idx := strings.Index(out, "[")
		if idx < 0 {
			t.Fatalf("bd dep list --direction=up returned no JSON array:\n%s", out)
		}
		if err := json.Unmarshal([]byte(out[idx:]), &json.RawMessage{}); err != nil {
			t.Fatalf("parsing: %v\n%s", err, out)
		}
	})

	t.Run("DepRemove", func(t *testing.T) {
		parent := createBead(t, dir, "rm parent")
		child := createBead(t, dir, "rm child")

		requireBD(t, dir, "dep", "add", parent, child, "--type", "blocks")
		requireBD(t, dir, "dep", "remove", parent, child)

		// Verify dep is gone.
		out := requireBD(t, dir, "dep", "list", parent, "--json")
		idx := strings.Index(out, "[")
		if idx >= 0 {
			var deps []json.RawMessage
			if err := json.Unmarshal([]byte(out[idx:]), &deps); err == nil && len(deps) > 0 {
				t.Fatalf("dep not removed — still %d deps:\n%s", len(deps), out)
			}
		}
	})

	// ListingRowsCarryEdgeFields pins the row shape gc's
	// gc.work_outcome=blocked veto takes on bd's word
	// (internal/beads/bdstore_listing_edges.go). Every row of the reads gc's
	// work query and ready read make prints dependency_count, counting the
	// row's blocks edges alone, and a row with any edge prints a dependencies
	// array naming each of them, every type. gc takes the edges of a row that
	// prints them so; it reads the edges of any other row, except that its
	// ready read serves unread a row with no edge field at all on a scope it
	// cannot vouch for, which this pin keeps out of reach on every supported bd.
	t.Run("ListingRowsCarryEdgeFields", func(t *testing.T) {
		routed := `{"gc.routed_to":"worker"}`
		create := func(title string, extra ...string) string {
			t.Helper()
			id := extractBeadID(t, requireBD(t, dir, append([]string{"create", "--json", title, "-t", "task"}, extra...)...))
			if id == "" {
				t.Fatalf("bd create %q returned no id", title)
			}
			return id
		}
		b, g, c, r := create("rows blocks blocker"), create("rows waits-for blocker"), create("rows conditional blocker"), create("rows related target")
		blocksDependent := create("rows blocks dependent", "--metadata", routed, "--deps", "blocked-by:"+b)
		free := create("rows edge-free", "--metadata", routed)
		edges := map[string][]string{
			blocksDependent: {"blocks:" + b},
			create("rows waits-for dependent", "--metadata", routed, "--deps", "waits-for:"+g):            {"waits-for:" + g},
			create("rows conditional dependent", "--metadata", routed, "--deps", "conditional-blocks:"+c): {"conditional-blocks:" + c},
			create("rows related dependent", "--metadata", routed, "--deps", "related:"+r):                {"related:" + r},
			free: nil,
		}
		requireBD(t, dir, "close", "--reason", "closed", "--json", b, g, c)

		for _, read := range []struct {
			args []string
			// every reports that the read serves every tracked row; a ready
			// read serves at least the edge-free row and the blocks dependent.
			every bool
		}{
			{[]string{"ready", "--json", "--unassigned", "--metadata-field", "gc.routed_to=worker", "--limit", "20"}, false},
			{[]string{"ready", "--json", "--limit", "0"}, false},
			{[]string{"list", "--json", "--status", "open", "--limit", "0"}, true},
			{[]string{"query", "--json", "status=open", "--limit", "0"}, true},
		} {
			name := "bd " + strings.Join(read.args, " ")
			out, err := runBDStdout(t, dir, read.args...)
			if err != nil {
				t.Fatalf("%s: %v\n%s", name, err, out)
			}
			idx := strings.Index(out, "[")
			if idx < 0 {
				t.Fatalf("%s returned no JSON array:\n%s", name, out)
			}
			var rows []map[string]json.RawMessage
			if err := json.Unmarshal([]byte(out[idx:]), &rows); err != nil {
				t.Fatalf("%s not parseable: %v\n%s", name, err, out)
			}
			seen := map[string]bool{}
			for _, row := range rows {
				var id string
				_ = json.Unmarshal(row["id"], &id)
				rawCount, counted := row["dependency_count"]
				if !counted {
					t.Errorf("%s: row %s prints no dependency_count", name, id)
					continue
				}
				want, tracked := edges[id]
				if !tracked {
					continue
				}
				seen[id] = true
				var deps []struct {
					DependsOnID string `json:"depends_on_id"`
					Type        string `json:"type"`
				}
				if raw, ok := row["dependencies"]; ok {
					if err := json.Unmarshal(raw, &deps); err != nil {
						t.Errorf("%s: row %s dependencies not parseable: %v", name, id, err)
					}
				}
				var got []string
				blocks := 0
				for _, d := range deps {
					got = append(got, d.Type+":"+d.DependsOnID)
					if d.Type == "blocks" {
						blocks++
					}
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s: row %s prints edges %q, want %q", name, id, got, want)
				}
				var count int
				if err := json.Unmarshal(rawCount, &count); err != nil || count != blocks {
					t.Errorf("%s: row %s prints dependency_count %s, want %d, its blocks edges", name, id, rawCount, blocks)
				}
			}
			for id := range edges {
				if !seen[id] && (read.every || id == free || id == blocksDependent) {
					t.Errorf("%s did not serve %s", name, id)
				}
			}
		}
	})

	// ExactIDQueriesOrTogether pins the batched blocker confirmation gc's veto
	// makes (internal/beads/bdstore_blocker_confirm_batch.go). Exact-ID clauses
	// OR'd into one query with --all return closed rows as well as open ones;
	// the same clauses under ephemeral=true return the wisp tier's alone; and a
	// clause bd cannot parse is refused as an invalid query expression, which
	// gc answers by confirming each blocker with its own query.
	t.Run("ExactIDQueriesOrTogether", func(t *testing.T) {
		closed, open := createBead(t, dir, "or closed"), createBead(t, dir, "or open")
		wisp := extractBeadID(t, requireBD(t, dir, "create", "--json", "or wisp", "-t", "task", "--ephemeral"))
		if wisp == "" {
			t.Fatal("bd create --ephemeral returned no id")
		}
		requireBD(t, dir, "close", "--reason", "closed", "--json", closed)
		queryIDs := func(clause string) []string {
			t.Helper()
			out, err := runBDStdout(t, dir, "query", "--json", clause, "--all", "--limit", "0")
			if err != nil {
				t.Fatalf("bd query %q: %v\n%s", clause, err, out)
			}
			idx := strings.Index(out, "[")
			if idx < 0 {
				t.Fatalf("bd query %q returned no JSON array:\n%s", clause, out)
			}
			var rows []struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(out[idx:]), &rows); err != nil {
				t.Fatalf("bd query %q not parseable: %v\n%s", clause, err, out)
			}
			var ids []string
			for _, row := range rows {
				ids = append(ids, row.ID)
			}
			return ids
		}
		or := `id="` + closed + `" OR id="` + open + `" OR id="` + wisp + `"`
		if got := queryIDs(or); !slices.Contains(got, closed) || !slices.Contains(got, open) {
			t.Errorf("bd query %q returned %q, want %s (closed) and %s (open) among them", or, got, closed, open)
		}
		wispTier := `ephemeral=true AND (id="` + closed + `" OR id="` + wisp + `")`
		if got := queryIDs(wispTier); !slices.Equal(got, []string{wisp}) {
			t.Errorf("bd query %q returned %q, want [%s] alone", wispTier, got, wisp)
		}
		malformed := `id="` + closed + `" OR OR id="` + open + `"`
		out, err := runBD(t, dir, "query", "--json", malformed, "--all", "--limit", "0")
		if err == nil || !strings.Contains(out, "invalid query expression") {
			t.Errorf("bd query %q = %v\n%s\nwant it refused as an invalid query expression", malformed, err, out)
		}
	})
}

// TestBdDestructive exercises destructive operations (delete, purge) against
// a single shared beads directory.
func TestBdDestructive(t *testing.T) {
	dir := initBeadsDir(t)

	t.Run("DeleteForce", func(t *testing.T) {
		id := createBead(t, dir, "delete test bead")

		requireBD(t, dir, "delete", "--force", "--json", id)

		// Verify the bead is actually gone. bd show may error or return
		// an empty array for a deleted bead — either is acceptable.
		out, err := runBD(t, dir, "show", "--json", id)
		if err != nil {
			// Command failed — bead is gone. This is the expected path.
			return
		}
		// Command succeeded — verify the bead is not in the output.
		idx := strings.Index(out, "[")
		if idx >= 0 {
			var issues []struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(out[idx:]), &issues); err == nil {
				for _, iss := range issues {
					if iss.ID == id {
						t.Fatalf("bead %s still present after delete --force:\n%s", id, out)
					}
				}
			}
		}
	})

	t.Run("PurgeJSON", func(t *testing.T) {
		// Create and close a bead to give purge something to consider.
		id := createBead(t, dir, "purge candidate")
		requireBD(t, dir, "close", "--json", id)

		out := requireBD(t, dir, "purge", "--json", "--dry-run")

		// Output must contain valid JSON with purged_count.
		idx := strings.Index(out, "{")
		if idx < 0 {
			t.Fatalf("bd purge --json returned no JSON:\n%s", out)
		}
		var result struct {
			PurgedCount *int `json:"purged_count"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &result); err != nil {
			t.Fatalf("bd purge --json not parseable: %v\n%s", err, out)
		}
	})

	// BdStore.Purge depends on this: without --force, bd purge only
	// previews and exits non-zero when something matches, so a real purge
	// must pass --force and read purged_count from the JSON.
	t.Run("PurgeRequiresForce", func(t *testing.T) {
		dir := initBeadsDir(t)
		out := requireBD(t, dir, "create", "--json", "--ephemeral", "purge force candidate", "-t", "task")
		id := extractBeadID(t, out)
		if id == "" {
			t.Fatalf("bd create --ephemeral returned no bead ID in output:\n%s", out)
		}
		requireBD(t, dir, "close", "--json", id)

		if out, err := runBD(t, dir, "purge", "--json"); err == nil {
			t.Fatalf("unforced bd purge --json with a purgeable bead exited 0, want non-zero:\n%s", out)
		}
		if !beadShown(t, dir, id) {
			t.Fatalf("bead %s gone after unforced bd purge", id)
		}

		out = requireBD(t, dir, "purge", "--json", "--force")
		idx := strings.Index(out, "{")
		if idx < 0 {
			t.Fatalf("bd purge --json --force returned no JSON:\n%s", out)
		}
		var result struct {
			PurgedCount *int `json:"purged_count"`
		}
		if err := json.Unmarshal([]byte(out[idx:]), &result); err != nil {
			t.Fatalf("bd purge --json --force not parseable: %v\n%s", err, out)
		}
		if result.PurgedCount == nil || *result.PurgedCount != 1 {
			t.Fatalf("bd purge --json --force purged_count = %v, want 1:\n%s", result.PurgedCount, out)
		}
		if beadShown(t, dir, id) {
			t.Fatalf("bead %s still present after bd purge --force", id)
		}
	})
}

// TestBdWorkflow exercises a realistic gastown lifecycle:
// create -> update -> dep add -> dep list -> close. This catches
// interaction bugs where individual commands work but the sequence breaks.
func TestBdWorkflow(t *testing.T) {
	dir := initBeadsDir(t)

	// 1. Create a molecule root bead.
	rootOut := requireBD(t, dir, "create", "--json", "molecule root",
		"-t", "task", "--metadata", `{"from":"test-mayor"}`)
	rootID := extractBeadID(t, rootOut)

	// 2. Create a step bead (no --parent, since bd prevents adding
	// explicit deps between parent-child to avoid deadlocks).
	stepOut := requireBD(t, dir, "create", "--json", "step 1",
		"-t", "task", "--labels", "pool:polecat")
	stepID := extractBeadID(t, stepOut)

	// 3. Add a dependency: step depends on root.
	requireBD(t, dir, "dep", "add", stepID, rootID, "--type", "blocks")

	// 4. Update step with routing metadata.
	requireBD(t, dir, "update", "--json", stepID,
		"--set-metadata", "gc.routed_to=polecat-1",
		"--assignee", "polecat-1")

	// 5. Verify dep list returns the dependency.
	depOut := requireBD(t, dir, "dep", "list", stepID, "--json")
	if !strings.Contains(depOut, rootID) {
		t.Fatalf("dep list does not contain root id %s:\n%s", rootID, depOut)
	}

	// 6. Close the root (unassigned), then the step. The step was assigned to
	// polecat-1 above, and this test process drives bd as a different actor (it
	// never sets BEADS_ACTOR), so closing it exercises bd's cross-actor
	// close-authority guard (gastownhall/beads#3734) and must pass --force — the
	// same override the SDK BdStore always applies.
	requireBD(t, dir, "close", "--json", rootID)
	requireBD(t, dir, "close", "--force", "--json", stepID)

	// 7. Verify both are closed.
	for _, id := range []string{rootID, stepID} {
		showOut := requireBD(t, dir, "show", "--json", id)
		if !strings.Contains(showOut, `"closed"`) {
			t.Errorf("bead %s not closed after workflow:\n%s", id, showOut)
		}
	}
}
