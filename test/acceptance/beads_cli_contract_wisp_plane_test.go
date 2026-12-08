//go:build acceptance_bd_contract

// Wisp-plane read coverage for bd_compatibility = "bd-1.0.5". Kept in its own
// file so beads_cli_contract_test.go's test list stays the focused external
// contract manifest pinned by
// TestAcceptanceTargetsSeparateTierAFromExternalBdContracts
// (scripts/ci_critical_path_test.go). Same build tag and package as
// beads_cli_contract_test.go, so this file shares requireBD, createBead and
// extractBeadID directly instead of duplicating them.
package acceptance_test

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestBdListIncludeEphemeralSpansTheWispPlane pins the three bd behaviors the
// crash-recovery read of a bd_compatibility = "bd-1.0.5" city rests on: plain
// `bd list --status in_progress` omits a claimed no-history bead, which bd
// keeps on its wisp plane; --include-ephemeral returns it; and a claimed
// message stays out under the flag. That read carries no
// --exclude-type=message of its own, so a claimed mail row bd let through
// would take the one row the read asks for (#5815).
//
// OSS bd first takes the flag on `bd list` in v1.3.1. An older bd is skipped
// by name, because gc start refuses it for a bd-1.0.5 city; a newer bd
// without the flag fails.
func TestBdListIncludeEphemeralSpansTheWispPlane(t *testing.T) {
	dir := initBeadsDir(t)
	if help := requireBD(t, dir, "list", "--help"); !strings.Contains(help, "--include-ephemeral") {
		version := requireBD(t, dir, "version")
		if bdVersionBelow(t, version, 1, 3, 1) {
			t.Skipf("bd list takes no --include-ephemeral before OSS bd v1.3.1, and gc start refuses such a bd for a bd-1.0.5 city: %s", strings.TrimSpace(version))
		}
		t.Fatalf("bd list takes no --include-ephemeral, which a bd-1.0.5 city's work query passes: %s\n%s", strings.TrimSpace(version), help)
	}

	durable := createBead(t, dir, "durable claim")
	noHistory := extractBeadID(t, requireBD(t, dir, "create", "--json", "no-history claim", "-t", "task", "--no-history"))
	mail := extractBeadID(t, requireBD(t, dir, "create", "--json", "claimed mail", "-t", "message"))
	for _, id := range []string{noHistory, mail} {
		if id == "" {
			t.Fatal("bd create --json returned no bead ID")
		}
	}
	for _, id := range []string{durable, noHistory, mail} {
		requireBD(t, dir, "update", id, "--status", "in_progress", "--assignee", "worker")
	}

	plain := listedIDs(t, dir, "list", "--status", "in_progress", "--assignee=worker", "--json", "--limit=0")
	if want := []string{durable}; !slices.Equal(plain, want) {
		t.Errorf("bd list --status in_progress = %v, want only the durable claim %v", plain, want)
	}
	spanning := listedIDs(t, dir, "list", "--status", "in_progress", "--include-ephemeral", "--assignee=worker", "--json", "--limit=0")
	want := []string{durable, noHistory}
	slices.Sort(want)
	if !slices.Equal(spanning, want) {
		t.Errorf("bd list --status in_progress --include-ephemeral = %v, want the durable and no-history claims %v without the message %s", spanning, want, mail)
	}
}

// listedIDs runs a `bd list ... --json` read and returns the sorted IDs of
// the rows it lists. The array is read from the first line that starts one,
// so a warning bd prints first cannot be mistaken for it.
func listedIDs(t *testing.T, dir string, args ...string) []string {
	t.Helper()
	out := requireBD(t, dir, args...)
	start := 0
	if !strings.HasPrefix(out, "[") {
		start = strings.Index(out, "\n[") + 1
		if start == 0 {
			t.Fatalf("bd %s returned no JSON array:\n%s", strings.Join(args, " "), out)
		}
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&rows); err != nil {
		t.Fatalf("bd %s output not parseable: %v\n%s", strings.Join(args, " "), err, out)
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	slices.Sort(ids)
	return ids
}

// bdVersionRE reads the release from `bd version` output.
var bdVersionRE = regexp.MustCompile(`bd version v?(\d+)\.(\d+)\.(\d+)`)

// bdVersionBelow reports whether the `bd version` output names a release
// below major.minor.patch, and fails the test when it names none.
func bdVersionBelow(t *testing.T, out string, major, minor, patch int) bool {
	t.Helper()
	m := bdVersionRE.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("bd version output names no release:\n%s", out)
	}
	got := make([]int, 3)
	for i := range got {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			t.Fatalf("bd version %q: %v", m[0], err)
		}
		got[i] = n
	}
	return slices.Compare(got, []int{major, minor, patch}) < 0
}
