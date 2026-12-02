package beads

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func recordingBdRunner(calls *[][]string) CommandRunner {
	return func(_, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, append([]string{name}, args...))
		return []byte("{}"), nil
	}
}

func TestBdStoreDeleteBatchBatchesInOneCall(t *testing.T) {
	var calls [][]string
	s := NewBdStore("/city", recordingBdRunner(&calls))
	if err := s.DeleteBatch([]string{"a", "b", "c"}); err != nil {
		t.Fatalf("DeleteBatch: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("want 1 batched bd call, got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[0], " ")
	for _, want := range []string{"bd", "delete", "a", "b", "c", "--force"} {
		if !strings.Contains(got, want) {
			t.Errorf("batched call %q missing %q", got, want)
		}
	}
	// The batch delete must use --force (orphan external dependents), never
	// --cascade (recursively delete dependents outside the collected closure).
	// Passing --cascade here is the data-loss regression this test guards.
	if strings.Contains(got, "--cascade") {
		t.Errorf("batched call %q must not pass --cascade (would recursively delete external dependents)", got)
	}
}

func TestBdStoreDeleteBatchChunksLargeSets(t *testing.T) {
	var calls [][]string
	s := NewBdStore("/city", recordingBdRunner(&calls))
	n := bdDeleteBatchChunk + 5
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "id" + strconv.Itoa(i)
	}
	if err := s.DeleteBatch(ids); err != nil {
		t.Fatalf("DeleteBatch: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("want 2 chunked calls for %d ids (chunk=%d), got %d", n, bdDeleteBatchChunk, len(calls))
	}
}

func TestBdStoreDeleteBatchEmptyIsNoop(t *testing.T) {
	called := false
	s := NewBdStore("/city", func(_, _ string, _ ...string) ([]byte, error) {
		called = true
		return nil, nil
	})
	if err := s.DeleteBatch(nil); err != nil {
		t.Fatalf("DeleteBatch(nil): %v", err)
	}
	if called {
		t.Fatalf("DeleteBatch(nil) should not invoke bd")
	}
}

// A later chunk failing after earlier chunks committed must report the
// committed ids so a caching layer can reconcile the partial success instead of
// treating the whole batch as untouched.
func TestBdStoreDeleteBatchReportsCommittedOnLaterChunkFailure(t *testing.T) {
	var call int
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		call++
		if call == 2 { // second chunk fails after the first committed
			return nil, errors.New("bd delete: backend unavailable")
		}
		return []byte("{}"), nil
	}
	s := NewBdStore("/city", runner)

	n := bdDeleteBatchChunk + 5 // two chunks: [0:chunk] then [chunk:chunk+5]
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "id" + strconv.Itoa(i)
	}

	err := s.DeleteBatch(ids)
	var batchErr *BatchDeleteError
	if !errors.As(err, &batchErr) {
		t.Fatalf("DeleteBatch err = %v, want *BatchDeleteError", err)
	}
	if len(batchErr.Committed) != bdDeleteBatchChunk {
		t.Fatalf("Committed len = %d, want %d (the fully-applied first chunk)", len(batchErr.Committed), bdDeleteBatchChunk)
	}
	for i := 0; i < bdDeleteBatchChunk; i++ {
		if batchErr.Committed[i] != ids[i] {
			t.Fatalf("Committed[%d] = %q, want %q", i, batchErr.Committed[i], ids[i])
		}
	}
}

// A first-chunk failure has committed nothing, so the reported committed set is
// empty and a caching layer leaves the cache untouched.
func TestBdStoreDeleteBatchReportsNoCommittedOnFirstChunkFailure(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, errors.New("bd delete: backend unavailable")
	}
	s := NewBdStore("/city", runner)

	err := s.DeleteBatch([]string{"a", "b", "c"})
	var batchErr *BatchDeleteError
	if !errors.As(err, &batchErr) {
		t.Fatalf("DeleteBatch err = %v, want *BatchDeleteError", err)
	}
	if len(batchErr.Committed) != 0 {
		t.Fatalf("Committed = %v, want empty on first-chunk failure", batchErr.Committed)
	}
}

// BdStore must advertise the batched delete capability so the wisp GC discovers
// it by interface assertion.
var _ BatchDeleter = (*BdStore)(nil)

// bdListIDChunkRunner answers `bd list --id=…` from ledger: each id the
// argument names that ledger holds comes back as one row, in the order the
// argument names it. Every bd argv is recorded. failOnCall, when non-zero,
// makes that 1-based bd list call fail; corruptOnCall makes that call's
// answer carry one extra row that does not parse.
type bdListIDChunkRunner struct {
	mu            sync.Mutex
	ledger        map[string]string // id -> row JSON
	calls         [][]string
	failOnCall    int
	corruptOnCall int
}

func (r *bdListIDChunkRunner) run(_, _ string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, append([]string(nil), args...))
	if len(args) == 0 || args[0] != "list" {
		return nil, fmt.Errorf("unexpected bd %v", args)
	}
	n := len(r.calls)
	if n == r.failOnCall {
		return nil, errors.New("bd exploded")
	}
	var rows []string
	for _, a := range args {
		v, ok := strings.CutPrefix(a, "--id=")
		if !ok {
			continue
		}
		for _, id := range strings.Split(v, ",") {
			if row, ok := r.ledger[id]; ok {
				rows = append(rows, row)
			}
		}
	}
	if n == r.corruptOnCall {
		rows = append(rows, `{"id":"bd-corrupt","priority":"not-a-number"}`)
	}
	return []byte("[" + strings.Join(rows, ",") + "]"), nil
}

// idChunkLedger returns n distinct ids and a ledger holding a row for each,
// every row at priority 2 except the ids named in urgent, at priority 0.
func idChunkLedger(n int, urgent ...int) ([]string, map[string]string) {
	ids := make([]string, n)
	ledger := make(map[string]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("bd-%05d", i)
		priority := 2
		if slices.Contains(urgent, i) {
			priority = 0
		}
		ledger[ids[i]] = fmt.Sprintf(`{"id":%q,"title":"t","status":"open","issue_type":"task","priority":%d,"created_at":"2026-05-01T00:00:00Z"}`, ids[i], priority)
	}
	return ids, ledger
}

// TestBdStoreListChunksIDsAcrossBdListCalls pins the argv bound: an id read
// with more ids than one --id= argument carries runs one bd list per chunk,
// each chunk at most bdListIDChunk ids, every distinct id in exactly one
// chunk, and the result is every matching row exactly once.
func TestBdStoreListChunksIDsAcrossBdListCalls(t *testing.T) {
	ids, ledger := idChunkLedger(2*bdListIDChunk + 7)
	runner := &bdListIDChunkRunner{ledger: ledger}
	s := NewBdStore("/city", runner.run)
	query := append(slices.Clone(ids), ids[3]) // one duplicate
	got, err := s.List(ListQuery{IDs: query})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runner.calls) != 3 {
		t.Fatalf("bd list calls = %d, want 3", len(runner.calls))
	}
	seen := map[string]int{}
	for i, call := range runner.calls {
		var idArgs []string
		for _, a := range call {
			if v, ok := strings.CutPrefix(a, "--id="); ok {
				idArgs = append(idArgs, v)
			}
		}
		if len(idArgs) != 1 {
			t.Fatalf("call %d carries %d --id= arguments, want one", i+1, len(idArgs))
		}
		chunk := strings.Split(idArgs[0], ",")
		if len(chunk) > bdListIDChunk {
			t.Fatalf("call %d carries %d ids, want at most %d", i+1, len(chunk), bdListIDChunk)
		}
		for _, id := range chunk {
			seen[id]++
		}
	}
	if len(seen) != len(ids) {
		t.Fatalf("chunks named %d distinct ids, want %d", len(seen), len(ids))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("id %s appears in %d chunks, want exactly one", id, n)
		}
	}
	gotIDs := make([]string, 0, len(got))
	for _, b := range got {
		gotIDs = append(gotIDs, b.ID)
	}
	slices.Sort(gotIDs)
	if !slices.Equal(gotIDs, ids) {
		t.Fatalf("List returned %d rows, want each of the %d ids exactly once", len(gotIDs), len(ids))
	}
}

// TestBdStoreListChunkedIDsKeepNativeOrderUnderLimit pins that a SortDefault
// read with a Limit keeps the same first rows a single bd list would: the
// chunks' rows are put back into bd's default listing order before the limit
// applies, so a high-priority row in a later chunk is not cut.
func TestBdStoreListChunkedIDsKeepNativeOrderUnderLimit(t *testing.T) {
	n := 2*bdListIDChunk + 7
	ids, ledger := idChunkLedger(n, n-1, n-2)
	runner := &bdListIDChunkRunner{ledger: ledger}
	s := NewBdStore("/city", runner.run)
	got, err := s.List(ListQuery{IDs: ids, Limit: 3})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	all := make([]Bead, 0, n)
	for _, id := range ids {
		issues, err := parseIssuesTolerant([]byte("[" + ledger[id] + "]"))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, issues[0].toBead())
	}
	sortBeadsNativeListDefaultOrder(all)
	want := []string{all[0].ID, all[1].ID, all[2].ID}
	gotIDs := make([]string, 0, len(got))
	for _, b := range got {
		gotIDs = append(gotIDs, b.ID)
	}
	if !slices.Equal(gotIDs, want) {
		t.Fatalf("List = %v, want bd's default order's first three %v", gotIDs, want)
	}
}

// TestBdStoreListChunkedIDsFailWholeOnAChunkError pins that a hard error on
// any chunk fails the whole read with no rows: a read missing a chunk would
// silently drop rows, such as the closed blockers whose work outcome vetoes
// a dependent.
func TestBdStoreListChunkedIDsFailWholeOnAChunkError(t *testing.T) {
	ids, ledger := idChunkLedger(2*bdListIDChunk + 7)
	runner := &bdListIDChunkRunner{ledger: ledger, failOnCall: 2}
	s := NewBdStore("/city", runner.run)
	got, err := s.List(ListQuery{IDs: ids})
	if err == nil {
		t.Fatalf("List = %d rows, nil error; want the second chunk's failure", len(got))
	}
	if got != nil {
		t.Fatalf("List returned %d rows with its error, want none", len(got))
	}
	if !strings.Contains(err.Error(), "id chunk 2 of 3") {
		t.Fatalf("List error = %v, want it to name id chunk 2 of 3", err)
	}
}

// TestBdStoreListChunkedIDsCarryAPartialParse pins that a partial parse in
// one chunk still returns every chunk's good rows, with a
// *PartialResultError so the caller knows the list is short.
func TestBdStoreListChunkedIDsCarryAPartialParse(t *testing.T) {
	ids, ledger := idChunkLedger(2*bdListIDChunk + 7)
	runner := &bdListIDChunkRunner{ledger: ledger, corruptOnCall: 2}
	s := NewBdStore("/city", runner.run)
	got, err := s.List(ListQuery{IDs: ids})
	var partial *PartialResultError
	if !errors.As(err, &partial) {
		t.Fatalf("List error = %v, want a *PartialResultError", err)
	}
	if len(got) != len(ids) {
		t.Fatalf("List returned %d rows, want all %d good rows from every chunk", len(got), len(ids))
	}
}

// TestBdStoreListMultiAssigneeIDReadSendsIDsOnEveryRead pins that the
// assignee fan-out inherits the id pushdown: each per-assignee bd list
// carries the --id= argument.
func TestBdStoreListMultiAssigneeIDReadSendsIDsOnEveryRead(t *testing.T) {
	ids, ledger := idChunkLedger(3)
	runner := &bdListIDChunkRunner{ledger: ledger}
	s := NewBdStore("/city", runner.run)
	if _, err := s.List(ListQuery{IDs: ids, Assignees: []string{"rig/a", "rig/b"}}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("bd calls = %q, want one bd list per assignee", runner.calls)
	}
	for _, call := range runner.calls {
		if !slices.Contains(call, "--id="+strings.Join(ids, ",")) {
			t.Fatalf("per-assignee read %q lacks --id=%s", call, strings.Join(ids, ","))
		}
	}
}
