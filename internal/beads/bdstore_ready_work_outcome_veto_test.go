package beads_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// vetoReadRunner stands in for bd across one ReadyWorkOutcomeVetoes call and
// records every argument vector it is handed, in order. depList answers
// `bd dep list` and show answers `bd show`; any other command fails the test.
func vetoReadRunner(t *testing.T, depList, show func(args []string) ([]byte, error)) (beads.CommandRunner, *[][]string) {
	t.Helper()
	calls := &[][]string{}
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" || len(args) == 0 {
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		*calls = append(*calls, append([]string(nil), args...))
		switch {
		case len(args) > 1 && args[0] == "dep" && args[1] == "list":
			return depList(args)
		case args[0] == "show" && show != nil:
			return show(args)
		}
		t.Fatalf("unexpected bd %v", args)
		return nil, nil
	}
	return runner, calls
}

// depRecords answers a batched `bd dep list` of bd-dependent with one
// dependency record per edge: alternating target id and dependency type.
func depRecords(edges ...string) func([]string) ([]byte, error) {
	return func([]string) ([]byte, error) {
		rows := make([]string, 0, len(edges)/2)
		for i := 0; i+1 < len(edges); i += 2 {
			rows = append(rows, fmt.Sprintf(`{"issue_id":"bd-dependent","depends_on_id":%q,"type":%q}`, edges[i], edges[i+1]))
		}
		return []byte("[" + strings.Join(rows, ",") + "]"), nil
	}
}

// judgeOne judges bd-dependent alone, the read a claim pays for the one
// candidate it is about to claim, and returns the blocker that withholds it.
func judgeOne(s *beads.BdStore) (string, error) {
	vetoedBy, err := s.ReadyWorkOutcomeVetoes([]string{"bd-dependent"}, nil)
	return vetoedBy["bd-dependent"], err
}

// closedBlocker answers `bd show` with bd-blocker, closed carrying metadata.
func closedBlocker(metadata string) func([]string) ([]byte, error) {
	return func([]string) ([]byte, error) {
		return []byte(`[{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":` + metadata + `}]`), nil
	}
}

// TestBdStoreReadyWorkOutcomeVetoWithholdsDependentOfBlockedOutcome pins the
// read a claim pays for a candidate with one blocking edge: one batched
// dependency read naming the candidate twice (the records shape), then one
// targeted bd show of its blocker. The blocker closed recording
// gc.work_outcome=blocked, so the candidate is withheld and the blocker named.
func TestBdStoreReadyWorkOutcomeVetoWithholdsDependentOfBlockedOutcome(t *testing.T) {
	runner, calls := vetoReadRunner(t,
		depRecords("bd-blocker", "blocks"),
		closedBlocker(`{"gc.work_outcome":"blocked"}`))
	blocker, err := judgeOne(beads.NewBdStore("/city", runner))
	if err != nil {
		t.Fatal(err)
	}
	if blocker != "bd-blocker" {
		t.Fatalf("verdict = %q, want bd-blocker: a blocker closed gc.work_outcome=blocked withholds its dependent", blocker)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-dependent", "bd-dependent"},
		{"show", "--json", "--", "bd-blocker"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want exactly %v", *calls, want)
	}
}

// TestBdStoreReadyWorkOutcomeVetoJudgesWaitsForAndConditionalBlocks: bd's
// dependency_count counts blocks edges only, so a waits-for or
// conditional-blocks edge is visible only to the dependency read. Each is
// judged as a blocks edge is.
func TestBdStoreReadyWorkOutcomeVetoJudgesWaitsForAndConditionalBlocks(t *testing.T) {
	for _, depType := range []string{"waits-for", "conditional-blocks"} {
		t.Run(depType, func(t *testing.T) {
			runner, calls := vetoReadRunner(t,
				depRecords("bd-blocker", depType),
				closedBlocker(`{"gc.work_outcome":"blocked"}`))
			blocker, err := judgeOne(beads.NewBdStore("/city", runner))
			if err != nil {
				t.Fatal(err)
			}
			if blocker != "bd-blocker" {
				t.Fatalf("verdict = %q, want bd-blocker: a %s blocker closed gc.work_outcome=blocked withholds its dependent", blocker, depType)
			}
			if len(*calls) != 2 {
				t.Fatalf("bd calls = %v, want the dependency read and one blocker read", *calls)
			}
		})
	}
}

// TestBdStoreReadyWorkOutcomeVetoKeepsDependentWhenBlockerStepPassed: the
// readiness work outcome of a formula step whose control-plane step passed is
// empty (beads.ReadinessWorkOutcome), so its blocked gc.work_outcome withholds
// nothing, exactly as in Ready.
func TestBdStoreReadyWorkOutcomeVetoKeepsDependentWhenBlockerStepPassed(t *testing.T) {
	runner, _ := vetoReadRunner(t,
		depRecords("bd-blocker", "blocks"),
		closedBlocker(`{"gc.step_ref":"review","gc.outcome":"pass","gc.work_outcome":"blocked"}`))
	blocker, err := judgeOne(beads.NewBdStore("/city", runner))
	if err != nil {
		t.Fatal(err)
	}
	if blocker != "" {
		t.Fatalf("verdict = %q, want none: a blocker whose step passed satisfies its dependent whatever its gc.work_outcome", blocker)
	}
}

// TestBdStoreReadyWorkOutcomeVetoKeepsDependentOfAnyOtherClose: the veto is
// narrow. A blocker that closed with no work outcome, or with any other, or a
// plain work bead that passed with a blocked outcome is judged as Ready judges
// it.
func TestBdStoreReadyWorkOutcomeVetoKeepsDependentOfAnyOtherClose(t *testing.T) {
	for _, tc := range []struct {
		name, metadata, want string
	}{
		{"no outcome", `{}`, ""},
		{"done outcome", `{"gc.work_outcome":"done"}`, ""},
		{"work bead passed but blocked", `{"gc.outcome":"pass","gc.work_outcome":"blocked"}`, "bd-blocker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, _ := vetoReadRunner(t,
				depRecords("bd-blocker", "blocks"),
				closedBlocker(tc.metadata))
			blocker, err := judgeOne(beads.NewBdStore("/city", runner))
			if err != nil {
				t.Fatal(err)
			}
			if blocker != tc.want {
				t.Fatalf("verdict = %q, want %q", blocker, tc.want)
			}
		})
	}
}

// TestBdStoreReadyWorkOutcomeVetoReadsNoBlockerForAnEdgeTheVetoDoesNotJudge:
// a candidate with no edges, or with only edges the veto does not judge
// (non-blocking types, and targets bd files as external), costs the dependency
// read alone.
func TestBdStoreReadyWorkOutcomeVetoReadsNoBlockerForAnEdgeTheVetoDoesNotJudge(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edges []string
	}{
		{"no edges", nil},
		{"non-blocking edges", []string{"bd-parent", "parent-child", "bd-convoy", "tracks", "bd-origin", "discovered-from"}},
		{"external targets", []string{"external:other:bd-1", "blocks", "discovered-from:bd-origin", "blocks"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := vetoReadRunner(t, depRecords(tc.edges...), nil)
			blocker, err := judgeOne(beads.NewBdStore("/city", runner))
			if err != nil {
				t.Fatal(err)
			}
			if blocker != "" {
				t.Fatalf("verdict = %q, want none", blocker)
			}
			if len(*calls) != 1 {
				t.Fatalf("bd calls = %v, want the dependency read alone", *calls)
			}
		})
	}
}

// TestBdStoreReadyWorkOutcomeVetoFailsClosed: a read that fails is an error,
// never "no blocker". That holds for the dependency read, a refused batch
// (which is never retried per anchor), and the blocker read.
func TestBdStoreReadyWorkOutcomeVetoFailsClosed(t *testing.T) {
	failed := func([]string) ([]byte, error) {
		return nil, errors.New("exit status 1: Error: storage unavailable")
	}
	refused := func([]string) ([]byte, error) {
		return []byte(`{"error":"bd serve at https://store.example.test answered 503 DB_UNAVAILABLE: try again","schema_version":1}`),
			errors.New("exit status 1: bd serve at https://store.example.test answered 503 DB_UNAVAILABLE: try again")
	}
	for _, tc := range []struct {
		name      string
		depList   func([]string) ([]byte, error)
		show      func([]string) ([]byte, error)
		wantCalls int
	}{
		{"dependency read fails", failed, nil, 1},
		{"dependency read refused", refused, nil, 1},
		{"blocker read fails", depRecords("bd-blocker", "blocks"), failed, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := vetoReadRunner(t, tc.depList, tc.show)
			blocker, err := judgeOne(beads.NewBdStore("/city", runner))
			if err == nil {
				t.Fatalf("verdict = %q, nil error: a failed read was served as a verdict", blocker)
			}
			if blocker != "" {
				t.Fatalf("verdict = %q alongside its error, want none", blocker)
			}
			if len(*calls) != tc.wantCalls {
				t.Fatalf("bd calls = %v, want %d", *calls, tc.wantCalls)
			}
		})
	}
}

// TestBdStoreReadyWorkOutcomeVetoReadsPerAnchorWhenTheBatchIsUnsupported: a
// backend that cannot batch dependency reads is read per anchor, the fallback
// every DepListBatch caller takes, and the per-anchor answer is still judged.
func TestBdStoreReadyWorkOutcomeVetoReadsPerAnchorWhenTheBatchIsUnsupported(t *testing.T) {
	depList := func(args []string) ([]byte, error) {
		if len(args) == 6 { // dep list --json -- id id: the batch
			return nil, errors.New(`exit status 1: Error: operation "IssueRelations" not supported by the postgres backend`)
		}
		return []byte(`[{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","dependency_type":"waits-for"}]`), nil
	}
	runner, calls := vetoReadRunner(t, depList, closedBlocker(`{"gc.work_outcome":"blocked"}`))
	blocker, err := judgeOne(beads.NewBdStore("/city", runner))
	if err != nil {
		t.Fatal(err)
	}
	if blocker != "bd-blocker" {
		t.Fatalf("verdict = %q, want bd-blocker", blocker)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-dependent", "bd-dependent"},
		{"dep", "list", "--json", "--", "bd-dependent"},
		{"show", "--json", "--", "bd-blocker"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}
}

// edgeRecords answers a batched `bd dep list` with one dependency record per
// edge, given as dependent, target and type triples.
func edgeRecords(triples ...string) func([]string) ([]byte, error) {
	return func([]string) ([]byte, error) {
		rows := make([]string, 0, len(triples)/3)
		for i := 0; i+2 < len(triples); i += 3 {
			rows = append(rows, fmt.Sprintf(`{"issue_id":%q,"depends_on_id":%q,"type":%q}`, triples[i], triples[i+1], triples[i+2]))
		}
		return []byte("[" + strings.Join(rows, ",") + "]"), nil
	}
}

// closedBlockers answers `bd show` with closed blockers, given as id and
// metadata pairs.
func closedBlockers(pairs ...string) func([]string) ([]byte, error) {
	return func([]string) ([]byte, error) {
		rows := make([]string, 0, len(pairs)/2)
		for i := 0; i+1 < len(pairs); i += 2 {
			rows = append(rows, fmt.Sprintf(`{"id":%q,"title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":%s}`, pairs[i], pairs[i+1]))
		}
		return []byte("[" + strings.Join(rows, ",") + "]"), nil
	}
}

// TestBdStoreReadyWorkOutcomeVetoesJudgesManyCandidatesInTwoRequests pins the
// batched read a claim pays after its first veto: one dependency read naming
// every candidate, then one bd show of every judged blocker, whatever the
// number of candidates. Each is judged by its own edges: blocks and waits-for
// blockers closed blocked withhold theirs, a normal close and an edge-free
// candidate withhold nothing.
func TestBdStoreReadyWorkOutcomeVetoesJudgesManyCandidatesInTwoRequests(t *testing.T) {
	runner, calls := vetoReadRunner(t,
		edgeRecords(
			"bd-a", "bd-x", "blocks",
			"bd-b", "bd-y", "blocks",
			"bd-d", "bd-z", "waits-for",
		),
		closedBlockers(
			"bd-x", `{"gc.work_outcome":"blocked"}`,
			"bd-y", `{}`,
			"bd-z", `{"gc.work_outcome":"blocked"}`,
		))
	got, err := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVetoes([]string{"bd-a", "bd-b", "bd-c", "bd-d"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"bd-a": "bd-x", "bd-d": "bd-z"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadyWorkOutcomeVetoes = %v, want %v", got, want)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-a", "bd-b", "bd-c", "bd-d"},
		{"show", "--json", "--", "bd-x", "bd-y", "bd-z"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want exactly %v", *calls, want)
	}
}

// TestBdStoreReadyWorkOutcomeVetoesSkipsBlankAndRepeatedIDs: a blank id is
// never sent to bd and a repeated one is asked about once; nothing to judge
// reads nothing.
func TestBdStoreReadyWorkOutcomeVetoesSkipsBlankAndRepeatedIDs(t *testing.T) {
	runner, calls := vetoReadRunner(t, edgeRecords(), nil)
	store := beads.NewBdStore("/city", runner)
	if got, err := store.ReadyWorkOutcomeVetoes([]string{"", ""}, nil); err != nil || got != nil || len(*calls) != 0 {
		t.Fatalf("ReadyWorkOutcomeVetoes(blanks) = %v, %v after %v, want nothing read", got, err, *calls)
	}
	if _, err := store.ReadyWorkOutcomeVetoes([]string{"bd-a", "", "bd-a", "bd-b", "bd-a"}, nil); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"dep", "list", "--json", "--", "bd-a", "bd-b"}}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}
}

// TestBdStoreReadyWorkOutcomeVetoesReadsEachAnchorWhenTheBatchIsUnsupported:
// on a backend that cannot batch, each candidate is read on its own, and the
// blockers are still read together.
func TestBdStoreReadyWorkOutcomeVetoesReadsEachAnchorWhenTheBatchIsUnsupported(t *testing.T) {
	depList := func(args []string) ([]byte, error) {
		if len(args) > 5 { // the batch: dep list --json -- id id ...
			return nil, errors.New(`exit status 1: Error: operation "IssueRelations" not supported by the postgres backend`)
		}
		switch args[4] {
		case "bd-a":
			return []byte(`[{"id":"bd-x","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","dependency_type":"blocks"}]`), nil
		default:
			return []byte(`[{"id":"bd-y","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","dependency_type":"conditional-blocks"}]`), nil
		}
	}
	runner, calls := vetoReadRunner(t, depList, closedBlockers("bd-x", `{}`, "bd-y", `{"gc.work_outcome":"blocked"}`))
	got, err := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVetoes([]string{"bd-a", "bd-b"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"bd-b": "bd-y"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadyWorkOutcomeVetoes = %v, want %v", got, want)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-a", "bd-b"},
		{"dep", "list", "--json", "--", "bd-a"},
		{"dep", "list", "--json", "--", "bd-b"},
		{"show", "--json", "--", "bd-x", "bd-y"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}
}

// TestBdStoreReadyWorkOutcomeVetoesTakesKnownEdgesWithoutADependencyRead: an id
// whose edges the caller vouches for costs no dependency read. With every id
// known the judgement is the blocker read alone, and a known edge-free id costs
// nothing; ids without an entry are still read, together.
func TestBdStoreReadyWorkOutcomeVetoesTakesKnownEdgesWithoutADependencyRead(t *testing.T) {
	known := map[string][]beads.Dep{
		"bd-a": {{IssueID: "bd-a", DependsOnID: "bd-x", Type: "waits-for"}},
		"bd-b": nil,
	}
	for _, tc := range []struct {
		name  string
		ids   []string
		want  map[string]string
		calls [][]string
	}{
		{"every id known", []string{"bd-a", "bd-b"}, map[string]string{"bd-a": "bd-x"},
			[][]string{{"show", "--json", "--", "bd-x"}}},
		{"known and edge-free", []string{"bd-b"}, nil, [][]string{}},
		{"known and unknown ids", []string{"bd-a", "bd-b", "bd-c", "bd-d"}, map[string]string{"bd-a": "bd-x", "bd-c": "bd-y"},
			[][]string{{"dep", "list", "--json", "--", "bd-c", "bd-d"}, {"show", "--json", "--", "bd-x", "bd-y"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := vetoReadRunner(t,
				edgeRecords("bd-c", "bd-y", "blocks"),
				closedBlockers("bd-x", `{"gc.work_outcome":"blocked"}`, "bd-y", `{"gc.work_outcome":"blocked"}`))
			got, err := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVetoes(tc.ids, known)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) && (len(got) != 0 || len(tc.want) != 0) {
				t.Fatalf("ReadyWorkOutcomeVetoes = %v, want %v", got, tc.want)
			}
			if !reflect.DeepEqual(*calls, tc.calls) {
				t.Fatalf("bd calls = %v, want %v", *calls, tc.calls)
			}
		})
	}
}

// confirmRunner stands in for bd across a judgement whose blockers bd show
// mostly leaves out: `bd dep list` answers deps, `bd show` returns shown, and
// `bd query` answers query. Every argument vector is recorded.
func confirmRunner(t *testing.T, deps, shown func([]string) ([]byte, error), query func([]string) ([]byte, error)) (beads.CommandRunner, *[][]string) {
	t.Helper()
	calls := &[][]string{}
	return func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" || len(args) == 0 {
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		*calls = append(*calls, append([]string(nil), args...))
		switch args[0] {
		case "dep":
			return deps(args)
		case "show":
			return shown(args)
		case "query":
			return query(args)
		}
		t.Fatalf("unexpected bd %v", args)
		return nil, nil
	}, calls
}

// TestBdStoreConfirmsMissingBlockersTogether: blockers bd show left out are
// confirmed in two requests however many there are. One unqualified query ORs
// them all, then one wisp-tier query ORs those it did not return. A blocker
// found in either is judged, and one neither returns is absent.
func TestBdStoreConfirmsMissingBlockersTogether(t *testing.T) {
	deps := edgeRecords(
		"bd-a", "bd-p", "blocks",
		"bd-a", "bd-q", "blocks",
		"bd-b", "bd-r", "waits-for",
		"bd-c", "bd-s", "blocks",
	)
	shown := closedBlockers("bd-p", `{}`)
	query := func(args []string) ([]byte, error) {
		switch args[2] {
		case `id="bd-q" OR id="bd-r" OR id="bd-s"`:
			return []byte(`[{"id":"bd-q","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`), nil
		case `ephemeral=true AND (id="bd-r" OR id="bd-s")`:
			return []byte(`[{"id":"bd-r","title":"wisp","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`), nil
		}
		return nil, fmt.Errorf("unexpected query: %v", args)
	}
	runner, calls := confirmRunner(t, deps, shown, query)
	got, err := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVetoes([]string{"bd-a", "bd-b", "bd-c"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"bd-a": "bd-q", "bd-b": "bd-r"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadyWorkOutcomeVetoes = %v, want %v: bd-s is absent from both tiers and withholds nothing", got, want)
	}
	want := [][]string{
		{"dep", "list", "--json", "--", "bd-a", "bd-b", "bd-c"},
		{"show", "--json", "--", "bd-p", "bd-q", "bd-r", "bd-s"},
		{"query", "--json", `id="bd-q" OR id="bd-r" OR id="bd-s"`, "--all", "--limit", "0"},
		{"query", "--json", `ephemeral=true AND (id="bd-r" OR id="bd-s")`, "--all", "--limit", "0"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("bd calls = %v, want %v", *calls, want)
	}
}

// TestBdStoreConfirmsEachBlockerWhenBdRefusesTheBatchedClause: a bd that reads
// the OR'd clause as an invalid expression has each blocker confirmed by its
// own exact queries, as before batching. Any other failure of the batched query
// fails the judgement rather than confirming blockers one by one.
func TestBdStoreConfirmsEachBlockerWhenBdRefusesTheBatchedClause(t *testing.T) {
	deps := edgeRecords("bd-a", "bd-q", "blocks", "bd-a", "bd-r", "blocks")
	shown := func([]string) ([]byte, error) {
		return []byte(`{"error":"no issues found matching the provided IDs","schema_version":1}`),
			errors.New(`exit status 1: no issue found matching "bd-q"`)
	}
	t.Run("clause refused", func(t *testing.T) {
		query := func(args []string) ([]byte, error) {
			if strings.Contains(args[2], " OR ") {
				return []byte(`{"error":"invalid query expression: expected field name at position 14, got OR","schema_version":1}`),
					errors.New("exit status 1: invalid query expression: expected field name at position 14, got OR")
			}
			if args[2] == `id="bd-q"` {
				return []byte(`[{"id":"bd-q","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`), nil
			}
			return []byte(`[]`), nil
		}
		runner, calls := confirmRunner(t, deps, shown, query)
		got, err := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVetoes([]string{"bd-a"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got["bd-a"] != "bd-q" {
			t.Fatalf("ReadyWorkOutcomeVetoes = %v, want bd-a withheld by bd-q", got)
		}
		var queries []string
		for _, c := range *calls {
			if c[0] == "query" {
				queries = append(queries, c[2])
			}
		}
		want := []string{`id="bd-q" OR id="bd-r"`, `id="bd-q"`, `id="bd-r"`, `ephemeral=true AND id="bd-r"`}
		if !reflect.DeepEqual(queries, want) {
			t.Fatalf("queries = %q, want the batch then each blocker's own: %q", queries, want)
		}
	})
	t.Run("transport failure", func(t *testing.T) {
		query := func([]string) ([]byte, error) {
			return nil, errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
		}
		runner, calls := confirmRunner(t, deps, shown, query)
		got, err := beads.NewBdStore("/city", runner).ReadyWorkOutcomeVetoes([]string{"bd-a"}, nil)
		if err == nil {
			t.Fatalf("ReadyWorkOutcomeVetoes = %v, nil error: a failed confirmation was served as a verdict", got)
		}
		if n := len(*calls); n != 3 {
			t.Fatalf("bd calls = %v, want the dependency read, bd show and the one failed batch query", *calls)
		}
	})
}
