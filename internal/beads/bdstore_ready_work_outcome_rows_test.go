package beads_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// listingRow prints one bd listing row for id: deps is its dependencies
// array, given as target and type pairs (nil prints no array), and count its
// dependency_count (negative prints none).
func listingRow(id string, count int, deps ...string) string {
	fields := []string{fmt.Sprintf(`"id":%q,"title":%q,"status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z"`, id, id)}
	if count >= 0 {
		fields = append(fields, fmt.Sprintf(`"dependency_count":%d`, count))
	}
	if deps != nil {
		edges := make([]string, 0, len(deps)/2)
		for i := 0; i+1 < len(deps); i += 2 {
			edges = append(edges, fmt.Sprintf(`{"issue_id":%q,"depends_on_id":%q,"type":%q}`, id, deps[i], deps[i+1]))
		}
		fields = append(fields, `"dependencies":[`+strings.Join(edges, ",")+`]`)
	}
	return "{" + strings.Join(fields, ",") + "}"
}

func listing(rows ...string) []byte { return []byte("[" + strings.Join(rows, ",") + "]") }

// TestListingRowVouchesOnlyForEdgesItCarries: a row's edges
// are taken from the row only when it carries the fields bd prints them in,
// consistently. On a licensed listing such a row costs no dependency read;
// every other row's edges are read. A missing field never means "no edges".
func TestListingRowVouchesOnlyForEdgesItCarries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		row   string
		reads bool
	}{
		{"count 0 and no array: no edges", listingRow("bd-a", 0), false},
		{"blocks edge counted", listingRow("bd-a", 1, "bd-x", "blocks"), false},
		{"waits-for edge, counted 0 as bd counts", listingRow("bd-a", 0, "bd-x", "waits-for"), false},
		{"array with no count", listingRow("bd-a", -1, "bd-x", "conditional-blocks"), false},
		{"empty array", listingRow("bd-a", -1, []string{}...), false},
		{"neither field", listingRow("bd-a", -1), true},
		{"count with no array", listingRow("bd-a", 1), true},
		{"count disagrees with the array", listingRow("bd-a", 2, "bd-x", "blocks"), true},
		{"an entry of another row", `{"id":"bd-a","title":"a","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","dependency_count":0,"dependencies":[{"issue_id":"bd-other","depends_on_id":"bd-x","type":"waits-for"}]}`, true},
		{"an entry that is not an edge", `{"id":"bd-a","title":"a","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","dependency_count":0,"dependencies":[{"issue_id":"bd-a","type":"waits-for"}]}`, true},
		{"copies that disagree", listingRow("bd-a", 0) + "," + listingRow("bd-a", 0, "bd-x", "waits-for"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := vetoReadRunner(t, edgeRecords(), closedBlockers("bd-x", `{}`))
			rows := beads.ParseListingRows(listing(tc.row), true)
			verdicts := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVerdicts([]string{"bd-a"}, rows)
			if _, err := verdicts.FirstUnjudged([]string{"bd-a"}); err != nil {
				t.Fatal(err)
			}
			read := false
			for _, c := range *calls {
				read = read || c[0] == "dep"
			}
			if read != tc.reads {
				t.Fatalf("dependency read = %t, want %t; bd calls %v", read, tc.reads, *calls)
			}
		})
	}
}

// TestListingRowsJudgeVouchedEdgesWithTheBlockerReadAlone: a licensed
// listing's vouching rows cost no dependency read, only the blocker read for
// the edges the veto judges, so waits-for and conditional-blocks blockers are
// judged from the row as blocks ones are. Rows that do not vouch are read
// together.
func TestListingRowsJudgeVouchedEdgesWithTheBlockerReadAlone(t *testing.T) {
	runner, calls := vetoReadRunner(t,
		edgeRecords("bd-d", "bd-z", "blocks"),
		closedBlockers("bd-x", `{"gc.work_outcome":"blocked"}`, "bd-y", `{"gc.work_outcome":"blocked"}`, "bd-z", `{"gc.work_outcome":"blocked"}`))
	rows := beads.ParseListingRows(listing(
		listingRow("bd-a", 0, "bd-x", "waits-for"),
		listingRow("bd-b", 0, "bd-y", "conditional-blocks"),
		listingRow("bd-c", 0),
		listingRow("bd-d", -1),
	), true)
	verdicts := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVerdicts([]string{"bd-a", "bd-b", "bd-c", "bd-d"}, rows)
	if want := map[string]string{"bd-a": "bd-x", "bd-b": "bd-y", "bd-d": "bd-z"}; !reflect.DeepEqual(verdicts.Withheld, want) || len(verdicts.Unjudged) != 0 {
		t.Fatalf("verdicts = %+v, want withheld %v", verdicts, want)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-d", "bd-d"},
		{"show", "--json", "--", "bd-x", "bd-y", "bd-z"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}

	runner, calls = vetoReadRunner(t, edgeRecords(), nil)
	beads.NewBdStore("/city", runner).ReadyWorkOutcomeVerdicts([]string{"bd-c"}, rows)
	if len(*calls) != 0 {
		t.Fatalf("a vouched edge-free row read %v, want nothing", *calls)
	}
}

// TestListingRowsWithoutALicenseAreRead: on a scope that is not positively
// bd's own Dolt engine, a vouching row is taken only once the listing itself
// carried a blocks edge inline, as the cache's witness requires. A served
// scope's rows carry their count and no edges, so they never witness, and a
// row whose only edge is waits-for reads as edge-free there: its edges are
// read.
func TestListingRowsWithoutALicenseAreRead(t *testing.T) {
	served := listing(listingRow("bd-a", 0), listingRow("bd-b", 1))
	witnessed := listing(listingRow("bd-a", 0), listingRow("bd-b", 1, "bd-x", "blocks"))
	contradicted := listing(listingRow("bd-b", 1, "bd-x", "blocks"), listingRow("bd-a", 0), listingRow("bd-c", 2, "bd-x", "blocks"))
	for _, tc := range []struct {
		name  string
		rows  beads.ListingRows
		reads bool
	}{
		{"unlicensed scope, no witness", beads.ParseListingRows(served, false), true},
		{"unlicensed scope, listing witnessed", beads.ParseListingRows(witnessed, false), false},
		{"unlicensed scope, witness contradicted", beads.ParseListingRows(contradicted, false), true},
		{"licensed scope", beads.ParseListingRows(served, true), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := vetoReadRunner(t, edgeRecords(), nil)
			beads.NewBdStore("/city", runner).ReadyWorkOutcomeVerdicts([]string{"bd-a"}, tc.rows)
			if read := len(*calls) > 0; read != tc.reads {
				t.Fatalf("dependency read = %t, want %t; bd calls %v", read, tc.reads, *calls)
			}
		})
	}
}

// writeScope writes dir/.beads/metadata.json with body (no file when body is
// "") and returns dir.
func writeScope(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestListingScopeCarriesEdgesIsPositive: a scope is
// trusted only for being bd's own Dolt engine, never for not being a known
// served backend. A served scope named wrongly, a name spelled any other way,
// doltlite, or metadata that is missing or unreadable all fail.
func TestListingScopeCarriesEdgesIsPositive(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		want           bool
	}{
		{"bd's own metadata", `{"database":"dolt","backend":"dolt","dolt_mode":"embedded"}`, true},
		{"server mode", `{"database":"dolt","backend":"dolt","dolt_mode":"server"}`, true},
		{"no backend named", `{"database":"dolt"}`, true},
		{"empty object", `{}`, true},
		{"null backend", `{"backend":null}`, true},
		{"http", `{"backend":"http","server_url":"https://store.example.test"}`, false},
		{"http misspelled as Http", `{"backend":"Http","server_url":"https://store.example.test"}`, false},
		{"served scope named Dolt", `{"backend":"Dolt","server_url":"https://store.example.test"}`, false},
		{"served scope named with a trailing space", `{"backend":"dolt ","server_url":"https://store.example.test"}`, false},
		{"an unknown backend", `{"backend":"postgres","database":"dolt"}`, false},
		{"doltlite backend", `{"backend":"doltlite"}`, false},
		{"doltlite database", `{"database":"doltlite"}`, false},
		{"a non-string backend", `{"backend":7}`, false},
		{"not an object", `["dolt"]`, false},
		{"unparseable", `{"backend":`, false},
		{"missing", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeScope(t, t.TempDir(), tc.metadata)
			if got := beads.ListingScopeCarriesEdges(dir, nil); got != tc.want {
				t.Fatalf("ListingScopeCarriesEdges = %t, want %t for %s", got, tc.want, tc.metadata)
			}
		})
	}

	dolt := `{"database":"dolt","backend":"dolt"}`
	t.Run("a bd serve named in the environment", func(t *testing.T) {
		dir := writeScope(t, t.TempDir(), dolt)
		if beads.ListingScopeCarriesEdges(dir, []string{"BEADS_SERVER_URL=https://store.example.test"}) {
			t.Fatal("a scope read through a bd serve was trusted for its local metadata")
		}
	})
	t.Run("BEADS_DIR names the scope", func(t *testing.T) {
		local, served := writeScope(t, t.TempDir(), dolt), writeScope(t, t.TempDir(), `{"backend":"http"}`)
		if beads.ListingScopeCarriesEdges(local, []string{"BEADS_DIR=" + filepath.Join(served, ".beads")}) {
			t.Fatal("dir's metadata was read although BEADS_DIR names a served scope")
		}
		if !beads.ListingScopeCarriesEdges(served, []string{"BEADS_DIR=" + filepath.Join(local, ".beads")}) {
			t.Fatal("BEADS_DIR's own Dolt scope was not trusted")
		}
	})
	t.Run("one redirect is followed", func(t *testing.T) {
		for _, tc := range []struct {
			target string
			want   bool
		}{{dolt, true}, {`{"backend":"http"}`, false}} {
			target := writeScope(t, t.TempDir(), tc.target)
			// The redirecting scope's own metadata is not the one bd reads.
			worktree := writeScope(t, t.TempDir(), dolt)
			if err := os.WriteFile(filepath.Join(worktree, ".beads", "redirect"), []byte(filepath.Join(target, ".beads")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := beads.ListingScopeCarriesEdges(worktree, nil); got != tc.want {
				t.Fatalf("redirect to %s: ListingScopeCarriesEdges = %t, want %t", tc.target, got, tc.want)
			}
			second := writeScope(t, t.TempDir(), "")
			if err := os.WriteFile(filepath.Join(second, ".beads", "redirect"), []byte(filepath.Join(worktree, ".beads")), 0o644); err != nil {
				t.Fatal(err)
			}
			if beads.ListingScopeCarriesEdges(second, nil) {
				t.Fatal("a second redirect was followed")
			}
		}
	})
}

// TestReadyWorkOutcomeVerdictsFailClosedPerCandidate: a read that fails leaves
// unjudged only the candidates it would have judged. A failed dependency read
// leaves the rows it read; a blocker that could not be confirmed leaves the
// rows with an edge to it, unless a confirmed blocker withholds them; every
// other candidate keeps its verdict.
func TestReadyWorkOutcomeVerdictsFailClosedPerCandidate(t *testing.T) {
	down := errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
	rows := beads.ParseListingRows(listing(
		listingRow("bd-clean", 0),
		listingRow("bd-held", 1, "bd-x", "blocks"),
		listingRow("bd-both", 2, "bd-bad", "blocks", "bd-x", "blocks"),
		listingRow("bd-odd", 0, `bd-"quoted"`, "waits-for"),
		listingRow("bd-onlybad", 1, "bd-bad", "blocks"),
		listingRow("bd-unread", -1),
	), true)
	// The dependency read fails, bd show returns bd-x alone, and the exact
	// query that would confirm bd-bad fails.
	inner, _ := vetoReadRunner(t,
		func([]string) ([]byte, error) { return nil, down },
		closedBlockers("bd-x", `{"gc.work_outcome":"blocked"}`))
	store := beads.NewBdStore("/city", func(dir, name string, args ...string) ([]byte, error) {
		if name == "bd" && len(args) > 0 && args[0] == "query" {
			return nil, down
		}
		return inner(dir, name, args...)
	})
	ids := []string{"bd-clean", "bd-held", "bd-both", "bd-odd", "bd-onlybad", "bd-unread"}
	verdicts := store.ReadyWorkOutcomeVerdicts(ids, rows)
	if want := map[string]string{"bd-held": "bd-x", "bd-both": "bd-x"}; !reflect.DeepEqual(verdicts.Withheld, want) {
		t.Fatalf("withheld = %v, want %v: a confirmed blocked blocker withholds whatever else failed", verdicts.Withheld, want)
	}
	if len(verdicts.Unjudged) != 3 || verdicts.Unjudged["bd-unread"] == nil || verdicts.Unjudged["bd-odd"] == nil || verdicts.Unjudged["bd-onlybad"] == nil {
		t.Fatalf("unjudged = %v, want bd-unread (its dependency read failed), bd-odd (its blocker cannot be looked up) and bd-onlybad (its blocker's confirmation failed)", verdicts.Unjudged)
	}
	if !errors.Is(verdicts.Unjudged["bd-odd"], beads.ErrWorkOutcomeUnjudgeable) || errors.Is(verdicts.Unjudged["bd-unread"], beads.ErrWorkOutcomeUnjudgeable) {
		t.Fatalf("unjudged = %v, want only the unqueryable blocker marked unjudgeable: a failed read may answer next time", verdicts.Unjudged)
	}
	if id, err := verdicts.FirstUnjudged(ids); id != "bd-odd" || err == nil {
		t.Fatalf("FirstUnjudged = %q, %v, want bd-odd in candidate order", id, err)
	}
}

// TestReadyWorkOutcomeVerdictsTakeInlineEdgesWhenTheStoreRefusesRelationReads:
// a backend that refuses the relation read outright leaves each row that
// vouches for its edges judged from them, licensed or not, and a row that does
// not unjudgeable. The scope is not asked for relations again in the process.
func TestReadyWorkOutcomeVerdictsTakeInlineEdgesWhenTheStoreRefusesRelationReads(t *testing.T) {
	refused := func([]string) ([]byte, error) {
		return nil, errors.New(`exit status 1: Error: operation "IssueRelations" not supported by the postgres backend`)
	}
	rows := beads.ParseListingRows(listing(listingRow("bd-a", 0, "bd-x", "waits-for"), listingRow("bd-b", -1)), false)
	runner, calls := vetoReadRunner(t, refused, closedBlockers("bd-x", `{"gc.work_outcome":"blocked"}`))
	store := beads.NewBdStore(t.TempDir(), runner)
	verdicts := store.ReadyWorkOutcomeVerdicts([]string{"bd-a", "bd-b"}, rows)
	if want := map[string]string{"bd-a": "bd-x"}; !reflect.DeepEqual(verdicts.Withheld, want) {
		t.Fatalf("withheld = %v, want %v from bd-a's inline edges", verdicts.Withheld, want)
	}
	if !errors.Is(verdicts.Unjudged["bd-b"], beads.ErrWorkOutcomeUnjudgeable) {
		t.Fatalf("unjudged = %v, want bd-b unjudgeable: its row vouches for no edges", verdicts.Unjudged)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-a", "bd-b"},
		{"dep", "list", "--json", "--", "bd-a"},
		{"show", "--json", "--", "bd-x"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}
	*calls = nil
	store.ReadyWorkOutcomeVerdicts([]string{"bd-a"}, rows)
	if want := [][]string{{"show", "--json", "--", "bd-x"}}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls after the refusal = %v, want %v: the scope's refusal is not spent again", *calls, want)
	}
}

// TestReadyWorkOutcomeVerdictsReadEachAnchorPastAFailedOne: on a backend that
// cannot batch, an anchor whose own read fails is left unjudged, with an error
// another read may answer, and the next anchor is still read. Only a refusal
// of the relation read itself sends the rest to their rows' inline edges.
func TestReadyWorkOutcomeVerdictsReadEachAnchorPastAFailedOne(t *testing.T) {
	depList := func(args []string) ([]byte, error) {
		switch {
		case len(args) > 5: // the batch
			return nil, errors.New(`exit status 1: Error: batch dep list not supported by this backend`)
		case args[4] == "bd-a":
			return nil, errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
		}
		return []byte(`[{"id":"bd-x","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","dependency_type":"waits-for"}]`), nil
	}
	rows := beads.ParseListingRows(listing(listingRow("bd-a", 0), listingRow("bd-b", 0)), false)
	runner, calls := vetoReadRunner(t, depList, closedBlockers("bd-x", `{"gc.work_outcome":"blocked"}`))
	verdicts := beads.NewBdStore(t.TempDir(), runner).ReadyWorkOutcomeVerdicts([]string{"bd-a", "bd-b"}, rows)
	if err := verdicts.Unjudged["bd-a"]; err == nil || errors.Is(err, beads.ErrWorkOutcomeUnjudgeable) {
		t.Fatalf("bd-a's verdict = %v, want unjudged by its failed read, which another read may answer", err)
	}
	if want := map[string]string{"bd-b": "bd-x"}; !reflect.DeepEqual(verdicts.Withheld, want) {
		t.Fatalf("withheld = %v, want %v from bd-b's own read", verdicts.Withheld, want)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-a", "bd-b"},
		{"dep", "list", "--json", "--", "bd-a"},
		{"dep", "list", "--json", "--", "bd-b"},
		{"show", "--json", "--", "bd-x"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}
}

// readyRunner answers `bd ready` with ready and dependency and blocker reads
// as vetoReadRunner does, recording every call.
func readyRunner(t *testing.T, ready []byte, depList, show func([]string) ([]byte, error)) (beads.CommandRunner, *[][]string) {
	t.Helper()
	inner, calls := vetoReadRunner(t, depList, show)
	return func(dir, name string, args ...string) ([]byte, error) {
		if name == "bd" && len(args) > 0 && args[0] == "ready" {
			*calls = append(*calls, append([]string(nil), args...))
			return ready, nil
		}
		return inner(dir, name, args...)
	}, calls
}

// TestBdStoreReadyVetoesOnALedgerWithNoBlocksEdge is the controller half of the
// claim's rule: Ready judges its candidates with what their rows say, so a
// dependent whose only edge is a waits-for onto a blocker closed blocked is
// withheld on bd's own Dolt engine from the first read. Before, the veto
// waited for a listed row with a blocks edge to witness the projection, and a
// ledger without one never did: Ready served the dependent the claim refuses.
func TestBdStoreReadyVetoesOnALedgerWithNoBlocksEdge(t *testing.T) {
	ready := listing(listingRow("bd-waits", 0, "bd-gate", "waits-for"), listingRow("bd-free", 0))
	runner, calls := readyRunner(t, ready, edgeRecords(), closedBlockers("bd-gate", `{"gc.work_outcome":"blocked"}`))
	dir := writeScope(t, t.TempDir(), `{"database":"dolt","backend":"dolt"}`)
	got, err := beads.NewBdStore(dir, runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-free" {
		t.Fatalf("Ready = %v, want only bd-free: bd-waits's gate closed gc.work_outcome=blocked", got)
	}
	for _, c := range *calls {
		if c[0] == "dep" {
			t.Fatalf("bd calls = %v, want no dependency read: the rows vouch for their edges", *calls)
		}
	}
}

// TestBdStoreReadyReadsEdgesItCannotTrust: on a scope that is not positively
// bd's own Dolt engine, a candidate whose row testifies about its edges, here
// a served scope's count with no edges, has them read. A row with no edge
// field at all on such a scope keeps the old gate and is served unread, so the
// cache's ready fallback spends no dependency read for a bd that prints no
// edge data.
func TestBdStoreReadyReadsEdgesItCannotTrust(t *testing.T) {
	gate := closedBlockers("bd-gate", `{"gc.work_outcome":"blocked"}`)
	for _, tc := range []struct {
		name     string
		metadata string
		row      string
		want     []string
		read     bool
	}{
		{"served scope's row", `{"backend":"http"}`, listingRow("bd-waits", 0), nil, true},
		{"row with no edge field", `{"backend":"http"}`, listingRow("bd-waits", -1), []string{"bd-waits"}, false},
		{"row with no edge field on bd's own engine", `{"backend":"dolt"}`, listingRow("bd-waits", -1), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := readyRunner(t, listing(tc.row), edgeRecords("bd-waits", "bd-gate", "waits-for"), gate)
			got, err := beads.NewBdStore(writeScope(t, t.TempDir(), tc.metadata), runner).Ready()
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, b := range got {
				ids = append(ids, b.ID)
			}
			if !reflect.DeepEqual(ids, tc.want) {
				t.Fatalf("Ready = %v, want %v", ids, tc.want)
			}
			read := false
			for _, c := range *calls {
				read = read || c[0] == "dep"
			}
			if read != tc.read {
				t.Fatalf("dependency read = %t, want %t; bd calls %v", read, tc.read, *calls)
			}
		})
	}
}

// TestBdStoreReadyWithholdsOnlyTheCandidatesItCouldNotJudge: a blocker read
// that fails withholds the candidates with an edge to it, and Ready serves the
// rest as a partial result, as the controller's demand read takes one.
func TestBdStoreReadyWithholdsOnlyTheCandidatesItCouldNotJudge(t *testing.T) {
	ready := listing(listingRow("bd-gated", 0, "bd-gate", "waits-for"), listingRow("bd-free", 0))
	failed := func([]string) ([]byte, error) { return nil, errors.New("exit status 1: Error: storage unavailable") }
	runner, _ := readyRunner(t, ready, edgeRecords(), failed)
	got, err := beads.NewBdStore(writeScope(t, t.TempDir(), `{"backend":"dolt"}`), runner).Ready()
	if !beads.IsPartialResult(err) {
		t.Fatalf("Ready error = %v, want a partial result", err)
	}
	if len(got) != 1 || got[0].ID != "bd-free" {
		t.Fatalf("Ready = %v, want bd-free alone: bd-gated could not be judged", got)
	}

	runner, _ = readyRunner(t, listing(listingRow("bd-gated", 0, "bd-gate", "waits-for")), edgeRecords(), failed)
	got, err = beads.NewBdStore(writeScope(t, t.TempDir(), `{"backend":"dolt"}`), runner).Ready()
	if err == nil || beads.IsPartialResult(err) || len(got) != 0 {
		t.Fatalf("Ready = %v, %v, want no rows and a failed read", got, err)
	}
}
