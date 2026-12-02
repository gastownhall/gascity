package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
)

// These tests pin the one case in which a control-ready scan answers without
// reading the ledger (gastownhall/gascity#7159): the scope's own database is
// unchanged since a scan that found this dispatcher's queue empty. They pin the
// edges of that rule too, so the freshness ga-vnycm2.9 bought survives it: a
// write is read on the very next scan, a queue with work in it is never
// reused, and a scan whose ledger has no token is read every time, as before.

// installControlReadyLedgerToken swaps the ledger-token seam and the scan's
// clock for the duration of a test, and gives the test a serve loop that
// remembers nothing yet. The returned clock is the test's to advance.
func installControlReadyLedgerToken(t *testing.T, token func(dir, cityPath string) (string, error)) *time.Time {
	t.Helper()
	prevLedger, prevToken, prevNow, prevIdle := controlReadyScopeLedgerFn, controlReadyLedgerTokenFn, controlReadyNow, controlReadyIdle
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	setControlReadyLedgerToken(token)
	controlReadyNow = func() time.Time { return now }
	controlReadyIdle = &controlReadyIdleMemo{}
	t.Cleanup(func() {
		controlReadyScopeLedgerFn, controlReadyLedgerTokenFn, controlReadyNow, controlReadyIdle = prevLedger, prevToken, prevNow, prevIdle
	})
	return &now
}

// setControlReadyLedgerToken makes token the token of every scope's ledger: a
// scope resolves to a stand-in database that carries the scan's own arguments,
// and reading that database's token asks token with them. Only for a test that
// has called installControlReadyLedgerToken, whose cleanup restores the seams.
func setControlReadyLedgerToken(token func(dir, cityPath string) (string, error)) {
	controlReadyScopeLedgerFn = func(dir, cityPath string) (contract.DoltConnectionTarget, error) {
		return contract.DoltConnectionTarget{Host: dir, Database: cityPath}, nil
	}
	controlReadyLedgerTokenFn = func(ledger contract.DoltConnectionTarget) (string, error) {
		return token(ledger.Host, ledger.Database)
	}
}

// controlReadyTestLedger is the ledger behind a test dispatcher's scope: one
// in-memory store every scan reads, a count of the Ready reads it answered,
// and a token that moves with every write, the way the hash of a Dolt working
// set does.
type controlReadyTestLedger struct {
	*beads.MemStore
	readies  int
	writes   int
	readyErr error
}

func (l *controlReadyTestLedger) Ready(q ...beads.ReadyQuery) ([]beads.Bead, error) {
	l.readies++
	if l.readyErr != nil {
		return nil, l.readyErr
	}
	return l.MemStore.Ready(q...)
}

func (l *controlReadyTestLedger) Create(b beads.Bead) (beads.Bead, error) {
	l.writes++
	return l.MemStore.Create(b)
}

func (l *controlReadyTestLedger) Close(id string) error {
	l.writes++
	return l.MemStore.Close(id)
}

func (l *controlReadyTestLedger) DepAdd(issueID, dependsOnID, depType string) error {
	l.writes++
	return l.MemStore.DepAdd(issueID, dependsOnID, depType)
}

func (l *controlReadyTestLedger) token(string, string) (string, error) {
	return fmt.Sprintf("working-set-%d", l.writes), nil
}

// newControlReadyTestCity writes the smallest city a readiness scan resolves.
func newControlReadyTestCity(t *testing.T) string {
	t.Helper()
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	return cityDir
}

// installControlReadyTestLedger gives the readiness scan of a new city one
// ledger to read and that ledger's token to compare.
func installControlReadyTestLedger(t *testing.T) (ledger *controlReadyTestLedger, cityDir string, clock *time.Time) {
	t.Helper()
	configureIsolatedRuntimeEnv(t)
	cityDir = newControlReadyTestCity(t)
	ledger = &controlReadyTestLedger{MemStore: beads.NewMemStore()}
	installControlReadyLegSourcesFn(t, func(_, _ string, _ *config.City) ([]beads.Store, []beads.Store, error) {
		// Not owned: every scan reads the test's one ledger, so none may close it.
		return []beads.Store{ledger}, nil, nil
	})
	clock = installControlReadyLedgerToken(t, ledger.token)
	return ledger, cityDir, clock
}

// TestRunWorkflowServeFollowReadsAnUnchangedLedgerOnceInAnIdleMinute drives the
// real --follow loop over the real readiness scan for one simulated idle
// minute: a bd-backed scope with nothing ready for the dispatcher, no bead
// event, and a ledger nobody writes to. The loop keeps sweeping on its 1s to 5s
// backoff, because a worker's plain bd write publishes no city event, but only
// the first sweep may run `bd ready`. Every later one asks the ledger for its
// token and stops there.
func TestRunWorkflowServeFollowReadsAnUnchangedLedgerOnceInAnIdleMinute(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	cityDir := newControlReadyTestCity(t)
	bdLog := installArgvLoggingFakeBd(t, false, fakeBdReplyJSON("[]"))

	asks := 0
	clock := installControlReadyLedgerToken(t, func(string, string) (string, error) {
		asks++
		return "working-set-at-rest", nil
	})

	ep := newTestProvider(t, t.TempDir())
	prevProvider, prevWait := workflowServeOpenEventsProvider, workflowServeWaitForWake
	t.Cleanup(func() {
		workflowServeOpenEventsProvider, workflowServeWaitForWake = prevProvider, prevWait
	})
	workflowServeOpenEventsProvider = func(io.Writer) (events.Provider, error) { return ep, nil }

	// Each wait is one sweep's sleep: no event arrives, the timer fires, and the
	// simulated clock moves on by the sleep the loop asked for.
	started := *clock
	scans := 0
	idleMinuteOver := errors.New("idle minute over")
	workflowServeWaitForWake = func(_ <-chan workflowWatchResult, sleepDur time.Duration, _ int) (bool, error) {
		scans++
		*clock = clock.Add(sleepDur)
		if clock.Sub(started) >= time.Minute {
			return false, idleMinuteOver
		}
		return false, nil
	}

	agent := freshnessControlAgent()
	err := runWorkflowServeFollow(agent, cityDir, cityDir, workflowServeControlReadyQuery(agent), nil, io.Discard)
	if !errors.Is(err, idleMinuteOver) {
		t.Fatalf("runWorkflowServeFollow error = %v, want the test's stop after one idle minute", err)
	}

	bdCalls := readFakeBdCalls(t, bdLog)
	t.Logf("one idle minute over an unchanged ledger: %d readiness scans, %d ledger-token reads, %d bd processes", scans, asks, len(bdCalls))
	if scans < 10 {
		t.Fatalf("the loop scanned %d times in an idle minute, want its 1s to 5s backoff to sweep at least 10 times", scans)
	}
	if asks != scans {
		t.Fatalf("ledger token read %d times over %d scans, want once per scan", asks, scans)
	}
	if len(bdCalls) != 1 || bdCalls[0][0] != "ready" || !slices.Contains(bdCalls[0], "--include-ephemeral") {
		t.Fatalf("bd ran %d times over %d scans of an unchanged ledger, want one `bd ready --include-ephemeral` for the whole idle minute:\n%s",
			len(bdCalls), scans, formatFakeBdCalls(bdCalls))
	}
}

func formatFakeBdCalls(calls [][]string) string {
	lines := make([]string, 0, len(calls))
	for _, call := range calls {
		lines = append(lines, "bd "+strings.Join(call, " "))
	}
	return strings.Join(lines, "\n")
}

// TestControlReadyScanReadsAnUnchangedLedgerOnce is the rule itself: an empty
// queue read under a ledger token answers every later scan under that token.
func TestControlReadyScanReadsAnUnchangedLedgerOnce(t *testing.T) {
	ledger, cityDir, _ := installControlReadyTestLedger(t)

	const scans = 5
	for i := 0; i < scans; i++ {
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %d = %v, want an empty queue", i, got)
		}
	}
	if ledger.readies != 1 {
		t.Fatalf("%d scans of an unchanged ledger read it %d times, want 1", scans, ledger.readies)
	}
}

// TestControlReadyScanReadsTheLedgerOnTheFirstScanAfterAWrite is the freshness
// ga-vnycm2.9 bought, under the unchanged-ledger rule: a worker closes the step
// a retry control is blocked on, and the very next scan offers that control.
// A queue with work in it is then read on every scan, and the dispatcher's own
// close is read like any other write.
func TestControlReadyScanReadsTheLedgerOnTheFirstScanAfterAWrite(t *testing.T) {
	ledger, cityDir, _ := installControlReadyTestLedger(t)

	step, err := ledger.Create(beads.Bead{Type: "task", Assignee: "worker"})
	if err != nil {
		t.Fatalf("create step: %v", err)
	}
	retry := createRoutedControl(t, ledger, beadmeta.KindRetry)
	if err := ledger.DepAdd(retry.ID, step.ID, "blocks"); err != nil {
		t.Fatalf("block retry on step: %v", err)
	}

	for i := 0; i < 2; i++ {
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %d before the step closed = %v, want empty (retry is blocked)", i, got)
		}
	}
	if ledger.readies != 1 {
		t.Fatalf("ledger read %d times before the step closed, want 1", ledger.readies)
	}

	if err := ledger.Close(step.ID); err != nil {
		t.Fatalf("close step: %v", err)
	}
	if got, want := scanControlReadyIDs(t, cityDir), []string{retry.ID}; !slices.Equal(got, want) {
		t.Fatalf("first scan after the step closed = %v, want %v: the scan answered for the ledger as it was before the worker's close", got, want)
	}

	if got, want := scanControlReadyIDs(t, cityDir), []string{retry.ID}; !slices.Equal(got, want) {
		t.Fatalf("second scan with the retry ready = %v, want %v", got, want)
	}
	if ledger.readies != 3 {
		t.Fatalf("ledger read %d times, want 3: a queue with work in it is read on every scan, never reused", ledger.readies)
	}

	if err := ledger.Close(retry.ID); err != nil {
		t.Fatalf("close retry: %v", err)
	}
	for i := 0; i < 2; i++ {
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %d after the retry closed = %v, want empty: a closed control bead was re-offered", i, got)
		}
	}
	if ledger.readies != 4 {
		t.Fatalf("ledger read %d times, want 4: one read after the close, then none while the ledger is unchanged", ledger.readies)
	}
}

// TestControlReadyScanReadsAWriteThatLeavesTheQueueEmpty: the token says only
// that something changed, not what, so any write is read once, even one that
// has nothing to do with this dispatcher. The answer it leaves is remembered
// under the new token.
func TestControlReadyScanReadsAWriteThatLeavesTheQueueEmpty(t *testing.T) {
	ledger, cityDir, _ := installControlReadyTestLedger(t)

	scanControlReadyIDs(t, cityDir)
	if _, err := ledger.Create(beads.Bead{Type: "task", Assignee: "worker"}); err != nil {
		t.Fatalf("create a bead for another agent: %v", err)
	}
	for i := 0; i < 3; i++ {
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %d after another agent's write = %v, want empty", i, got)
		}
	}
	if ledger.readies != 2 {
		t.Fatalf("ledger read %d times, want 2: once at first, once after the write, then none", ledger.readies)
	}
}

// TestControlReadyScanReadsAnUnchangedLedgerAgainAtTheCeiling bounds what the
// token cannot see (a deferral that runs out, a dependency in another
// database): an empty answer is reused for less than
// controlReadyUnchangedCeiling, measured from the read that produced it.
func TestControlReadyScanReadsAnUnchangedLedgerAgainAtTheCeiling(t *testing.T) {
	ledger, cityDir, clock := installControlReadyTestLedger(t)

	scan := func(wantReads int, when string) {
		t.Helper()
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %s = %v, want an empty queue", when, got)
		}
		if ledger.readies != wantReads {
			t.Fatalf("ledger read %d times %s, want %d", ledger.readies, when, wantReads)
		}
	}

	scan(1, "at first")
	*clock = clock.Add(controlReadyUnchangedCeiling - time.Second)
	scan(1, "a second before the ceiling")
	*clock = clock.Add(time.Second)
	scan(2, "at the ceiling")
	*clock = clock.Add(controlReadyUnchangedCeiling - time.Second)
	scan(2, "a second before the ceiling of the second read")
	*clock = clock.Add(time.Second)
	scan(3, "at the ceiling of the second read")
}

// TestControlReadyScanResolvesTheLedgerOnlyWhenItReadsIt: where a scope's
// ledger lives is read from the scope's and the city's files, and an idle sweep
// reads none of them. The sweeps that reuse an empty queue ask the database it
// was read from, and stop there. The ledger is resolved by the scans that read
// it: the first one, the one after a write, and the one at the ceiling.
func TestControlReadyScanResolvesTheLedgerOnlyWhenItReadsIt(t *testing.T) {
	ledger, cityDir, clock := installControlReadyTestLedger(t)
	resolved := 0
	resolve := controlReadyScopeLedgerFn
	controlReadyScopeLedgerFn = func(dir, cityPath string) (contract.DoltConnectionTarget, error) {
		resolved++
		return resolve(dir, cityPath)
	}
	check := func(when string, wantResolved, wantReadies int) {
		t.Helper()
		if resolved != wantResolved || ledger.readies != wantReadies {
			t.Fatalf("%s: ledger resolved %d times and read %d times, want %d and %d", when, resolved, ledger.readies, wantResolved, wantReadies)
		}
	}

	for i := 0; i < 5; i++ {
		scanControlReadyIDs(t, cityDir)
	}
	check("after 5 scans of an unchanged ledger", 1, 1)

	if _, err := ledger.Create(beads.Bead{Type: "task", Assignee: "worker"}); err != nil {
		t.Fatalf("create a bead for another agent: %v", err)
	}
	for i := 0; i < 3; i++ {
		scanControlReadyIDs(t, cityDir)
	}
	check("after a write and 3 more scans", 2, 2)

	*clock = clock.Add(controlReadyUnchangedCeiling)
	for i := 0; i < 3; i++ {
		scanControlReadyIDs(t, cityDir)
	}
	check("after the ceiling and 3 more scans", 3, 3)
}

// TestControlReadyScanFollowsALedgerThatMoved: the database a remembered queue
// was read from stops answering, because its server went away or came back on
// another port. The next scan resolves where the scope's ledger is now and
// reads it there. A ledger that moved while the old database still answers as
// before is found at the ceiling, which is what the ceiling is for.
func TestControlReadyScanFollowsALedgerThatMoved(t *testing.T) {
	ledger, cityDir, clock := installControlReadyTestLedger(t)
	at := "first"
	gone := map[string]bool{}
	controlReadyScopeLedgerFn = func(string, string) (contract.DoltConnectionTarget, error) {
		return contract.DoltConnectionTarget{Host: at}, nil
	}
	controlReadyLedgerTokenFn = func(asked contract.DoltConnectionTarget) (string, error) {
		if gone[asked.Host] {
			return "", errors.New("connection refused")
		}
		return "the-token-of-" + asked.Host, nil
	}
	scans := func(when string, wantReadies int) {
		t.Helper()
		for i := 0; i < 2; i++ {
			scanControlReadyIDs(t, cityDir)
		}
		if ledger.readies != wantReadies {
			t.Fatalf("%s: ledger read %d times, want %d", when, ledger.readies, wantReadies)
		}
	}

	scans("at its first place", 1)

	at, gone["first"] = "second", true
	scans("after its database stopped answering", 2)

	at = "third"
	scans("moved again, the old database still answering as before", 2)
	*clock = clock.Add(controlReadyUnchangedCeiling)
	scans("at the ceiling after that move", 3)
}

// TestControlReadyScanReadsEveryScanWhenTheLedgerHasNoToken: a scope whose
// ledger cannot say whether it changed is read on every scan, exactly as before
// the rule existed, and is not asked again on every one of them.
func TestControlReadyScanReadsEveryScanWhenTheLedgerHasNoToken(t *testing.T) {
	ledger, cityDir, clock := installControlReadyTestLedger(t)
	asks := 0
	noToken := errors.New("no token for this scope")
	setControlReadyLedgerToken(func(string, string) (string, error) {
		asks++
		return "", noToken
	})

	for i := 0; i < 3; i++ {
		scanControlReadyIDs(t, cityDir)
	}
	if ledger.readies != 3 {
		t.Fatalf("ledger read %d times over 3 scans with no token, want 3", ledger.readies)
	}
	if asks != 1 {
		t.Fatalf("ledger asked for a token %d times inside the ceiling, want 1", asks)
	}

	*clock = clock.Add(controlReadyUnchangedCeiling)
	scanControlReadyIDs(t, cityDir)
	if ledger.readies != 4 || asks != 2 {
		t.Fatalf("after the ceiling: ledger read %d times and asked for a token %d times, want 4 and 2", ledger.readies, asks)
	}

	// The ledger has a token again: the scan that learns it reads the ledger,
	// and only then is an unchanged ledger left alone.
	setControlReadyLedgerToken(ledger.token)
	*clock = clock.Add(controlReadyUnchangedCeiling)
	scanControlReadyIDs(t, cityDir)
	scanControlReadyIDs(t, cityDir)
	if ledger.readies != 5 {
		t.Fatalf("ledger read %d times, want 5: once under the token it has again, then none", ledger.readies)
	}
}

// TestControlReadyScanRemembersNothingFromAFailedRead: a scan that could not
// read the ledger knows nothing about its queue, so the next scan under the
// same token reads instead of answering empty.
func TestControlReadyScanRemembersNothingFromAFailedRead(t *testing.T) {
	ledger, cityDir, _ := installControlReadyTestLedger(t)
	query := workflowServeControlReadyQuery(freshnessControlAgent())

	scanControlReadyIDs(t, cityDir)
	control := createRoutedControl(t, ledger, beadmeta.KindScopeCheck)

	ledger.readyErr = errors.New("ledger unavailable")
	if _, handled, err := tryControlReadyScan(query, cityDir, nil); err == nil || !handled {
		t.Fatalf("scan over a failing ledger = handled %t, err %v; want handled and the read's error", handled, err)
	}
	ledger.readyErr = nil

	if got, want := scanControlReadyIDs(t, cityDir), []string{control.ID}; !slices.Equal(got, want) {
		t.Fatalf("scan after the failed read = %v, want %v: the failed read was remembered as an empty queue", got, want)
	}
}

// TestControlReadyScanRemembersNothingFromAReadAtTheItemLimit: a ready set of
// controlReadyFallbackLimit items may be a truncated one, and which beads a
// truncated read leaves out is the store's order to decide, not something the
// ledger's token covers. An empty queue drawn from it is read again on every
// scan, as before. One ready bead fewer and the read is whole.
func TestControlReadyScanRemembersNothingFromAReadAtTheItemLimit(t *testing.T) {
	ledger, cityDir, _ := installControlReadyTestLedger(t)

	var last beads.Bead
	for i := 0; i < controlReadyFallbackLimit; i++ {
		created, err := ledger.Create(beads.Bead{Type: "task", Assignee: "worker"})
		if err != nil {
			t.Fatalf("create bead %d for another agent: %v", i, err)
		}
		last = created
	}
	if ready, err := ledger.MemStore.Ready(beads.ReadyQuery{TierMode: beads.TierBoth}); err != nil || len(ready) != controlReadyFallbackLimit {
		t.Fatalf("the ledger's ready set = %d beads, %v; want exactly the %d-item limit", len(ready), err, controlReadyFallbackLimit)
	}

	const scans = 3
	for i := 0; i < scans; i++ {
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %d = %v, want an empty queue", i, got)
		}
	}
	if ledger.readies != scans {
		t.Fatalf("%d scans of an unchanged ledger at the %d-item limit read it %d times, want %d: a read that may be truncated was remembered as an empty queue",
			scans, controlReadyFallbackLimit, ledger.readies, scans)
	}

	if err := ledger.Close(last.ID); err != nil {
		t.Fatalf("close one bead: %v", err)
	}
	for i := 0; i < scans; i++ {
		if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
			t.Fatalf("scan %d below the limit = %v, want an empty queue", i, got)
		}
	}
	if ledger.readies != scans+1 {
		t.Fatalf("ledger read %d times, want %d: once below the limit, then none while the ledger is unchanged", ledger.readies, scans+1)
	}
}

// TestControlReadyScanRemembersOneScanAtATime: what is remembered belongs to
// one scope and query. A scan of another scope starts over, even under an equal
// token.
func TestControlReadyScanRemembersOneScanAtATime(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	idleCity, busyCity := newControlReadyTestCity(t), newControlReadyTestCity(t)
	ledgers := map[string]*controlReadyTestLedger{
		idleCity: {MemStore: beads.NewMemStore()},
		busyCity: {MemStore: beads.NewMemStore()},
	}
	installControlReadyLegSourcesFn(t, func(dir, _ string, _ *config.City) ([]beads.Store, []beads.Store, error) {
		return []beads.Store{ledgers[dir]}, nil, nil
	})
	installControlReadyLedgerToken(t, func(string, string) (string, error) { return "the-same-token", nil })

	control := createRoutedControl(t, ledgers[busyCity], beadmeta.KindScopeCheck)

	if got := scanControlReadyIDs(t, idleCity); len(got) != 0 {
		t.Fatalf("idle scope's queue = %v, want empty", got)
	}
	if got, want := scanControlReadyIDs(t, busyCity), []string{control.ID}; !slices.Equal(got, want) {
		t.Fatalf("busy scope's queue = %v, want %v: it was answered with the idle scope's remembered empty queue", got, want)
	}
	if got := scanControlReadyIDs(t, idleCity); len(got) != 0 {
		t.Fatalf("idle scope's queue = %v, want empty", got)
	}
	if got := ledgers[idleCity].readies; got != 2 {
		t.Fatalf("idle scope read %d times, want 2: a scan of another scope in between starts it over", got)
	}
}

// TestControlReadyScanReadsTheGraphBindingOnEveryScan: on a city whose graph
// class is relocated the scan reads the binding, which the scope database's
// token does not cover, so that token is never consulted and every scan reads.
func TestControlReadyScanReadsTheGraphBindingOnEveryScan(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	cityDir := newControlReadyTestCity(t)
	binding := &controlReadyTestLedger{MemStore: beads.NewMemStore()}
	seedCLIStorageRoutes(t, cityDir, messagingSplitRoutes(binding))
	asks := 0
	installControlReadyLedgerToken(t, func(string, string) (string, error) {
		asks++
		return "scope-database-at-rest", nil
	})

	if got := scanControlReadyIDs(t, cityDir); len(got) != 0 {
		t.Fatalf("queue before the binding holds a control = %v, want empty", got)
	}
	control := createRoutedControl(t, binding, beadmeta.KindScopeCheck)
	if got, want := scanControlReadyIDs(t, cityDir), []string{control.ID}; !slices.Equal(got, want) {
		t.Fatalf("queue = %v, want %v from the graph binding: the scope database's token answered for a ledger it does not cover", got, want)
	}
	if asks != 0 {
		t.Fatalf("scope database asked for its token %d times on a scan that reads the graph binding, want 0", asks)
	}
}

// writeControlReadyTestScope gives cityDir the bead-store files of one
// topology: what bd, or gc, leaves in .beads once the scope is initialized.
func writeControlReadyTestScope(t *testing.T, cityDir, beadsConfig, metadata, sidecar string) {
	t.Helper()
	beadsDir := filepath.Join(cityDir, ".beads")
	if err := os.MkdirAll(beadsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"config.yaml":                     beadsConfig,
		"metadata.json":                   metadata,
		"proxied_server_client_info.json": sidecar,
	} {
		if content == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(beadsDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestControlReadyLedgerTokenNeedsADoltSQLServer pins which stores can have a
// token at all: a bd scope whose beads are in a Dolt database behind a SQL
// server, in server or proxied mode. Every other store's `bd ready` reads
// something this process cannot ask over SQL, so its scans read as they always
// have.
func TestControlReadyLedgerTokenNeedsADoltSQLServer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata string
		wantWhy  string // empty: the store is a Dolt database behind a SQL server
	}{
		{"Dolt in server mode", directLocalMetadata, ""},
		{"Dolt in server mode, on a server bd was pointed at", directExternalMetadata, ""},
		{"Dolt behind bd's proxy", proxiedLocalMetadata, ""},
		{"embedded Dolt", `{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"prov"}`, "embedded"},
		{"DoltLite", `{"database":"doltlite","backend":"doltlite","dolt_database":"prov"}`, "DoltLite"},
		{"a storage binding", `{"backend":"dolt","storage_endpoint":"opaque-remote","storage_database":"work"}`, "storage binding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			installArgvLoggingFakeBd(t, false, fakeBdReplyJSON("[]"))
			cityDir := newControlReadyTestCity(t)
			writeControlReadyTestScope(t, cityDir, bdTemplateBeadsConfig, tc.metadata, "")

			err := controlReadyLedgerHasNoSQLServer(cityDir, cityDir)
			switch {
			case tc.wantWhy == "" && err != nil:
				t.Fatalf("controlReadyLedgerHasNoSQLServer = %v, want nil: this store is a Dolt database behind a SQL server", err)
			case tc.wantWhy != "" && (err == nil || !strings.Contains(err.Error(), tc.wantWhy)):
				t.Fatalf("controlReadyLedgerHasNoSQLServer = %v, want an error naming %q", err, tc.wantWhy)
			}
		})
	}

	t.Run("a file store", func(t *testing.T) {
		cityDir, _ := setUpControlReadyFileStoreCity(t)
		if ledger, err := controlReadyScopeLedger(cityDir, cityDir); err == nil || !strings.Contains(err.Error(), "not a bd store") {
			t.Fatalf("controlReadyScopeLedger(file-store scope) = %s, %v; want an error: there is no database to hash", doltSQLEndpointLabel(ledger), err)
		}
	})
}

// TestControlReadyLedgerTargetIsTheServerItsBdReads pins where the token is
// read from in each topology: the canonical endpoint of a scope gc
// canonicalized, and for a scope bd owns the server bd recorded, which is the
// one its `bd ready` reads. A scope with no live server to name has no target,
// and so no token.
func TestControlReadyLedgerTargetIsTheServerItsBdReads(t *testing.T) {
	for _, tc := range []struct {
		name         string
		beadsConfig  string
		metadata     string
		sidecar      string
		wantEndpoint string // empty: no server to read the token from
		wantDatabase string
	}{
		{"a scope gc canonicalized onto an external server", canonicalExternalConfig, directLocalMetadata, "", "db.example:4406", "prov"},
		{"a scope bd pointed at an external server", bdTemplateBeadsConfig, directExternalMetadata, "", "db.example:4406", "hosted"},
		{"a scope whose proxy bd pointed at an external server", bdTemplateBeadsConfig, proxiedLocalMetadata, externalProxySidecar, "db.example:4406", "prov"},
		{"a scope whose own server bd is not running", bdTemplateBeadsConfig, directLocalMetadata, "", "", ""},
		{"a scope whose own proxy bd is not running", bdTemplateBeadsConfig, proxiedLocalMetadata, residentProxySidecar, "", ""},
		{"a scope on a managed server gc is not running", legacyManagedConfig, directLocalMetadata, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			// No endpoint from this process's environment: these cases are
			// about what the scope's own files resolve to.
			disableManagedDoltRecoveryForTest(t)
			cityDir := newControlReadyTestCity(t)
			writeControlReadyTestScope(t, cityDir, tc.beadsConfig, tc.metadata, tc.sidecar)

			target, err := controlReadyLedgerTarget(cityDir, cityDir)
			if tc.wantEndpoint == "" {
				if err == nil {
					t.Fatalf("controlReadyLedgerTarget = %s, want an error: no server answers for this scope", doltSQLEndpointLabel(target))
				}
				return
			}
			if err != nil {
				t.Fatalf("controlReadyLedgerTarget: %v", err)
			}
			if got := doltSQLEndpointLabel(target); got != tc.wantEndpoint || target.Database != tc.wantDatabase {
				t.Fatalf("controlReadyLedgerTarget = %s database %q, want %s database %q", got, target.Database, tc.wantEndpoint, tc.wantDatabase)
			}
		})
	}
}

// TestControlReadyLedgerTargetFollowsWhereGcPointsARigsBd pins the one thing
// that outranks the server bd recorded for a server-mode scope it owns: an
// endpoint gc puts into that bd's environment. A rig with no canonical endpoint
// of its own is given the one the city config names for it, else the city's.
// When that is another server than the one bd recorded, the rig has no token:
// the hash would be of a database its scans do not read.
func TestControlReadyLedgerTargetFollowsWhereGcPointsARigsBd(t *testing.T) {
	const (
		rigOnTheCitysServer = `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_server_host":"db.example","dolt_server_port":4406,"dolt_database":"rigdb"}`
		rigOnItsOwnServer   = `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_server_host":"replica.example","dolt_server_port":4407,"dolt_database":"rigdb"}`
		rigBehindItsProxy   = `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"rigdb"}`
		proxyToItsOwnServer = `{"idle_timeout":-1,"external":{"host":"replica.example","port":4407}}`
		namesTheCitysServer = "dolt_host = \"db.example\"\ndolt_port = \"4406\"\n"
		namesTheRigsServer  = "dolt_host = \"replica.example\"\ndolt_port = \"4407\"\n"
	)
	for _, tc := range []struct {
		name         string
		rigEndpoint  string // the rig's dolt_host and dolt_port lines in city.toml
		cityConfig   string // the city's .beads/config.yaml
		rigMetadata  string
		rigSidecar   string
		wantEndpoint string // empty: no token
	}{
		{"gc resolves no server for the city", "", bdTemplateBeadsConfig, rigOnItsOwnServer, "", "replica.example:4407"},
		{"the city's server is the one bd recorded for the rig", "", canonicalExternalConfig, rigOnTheCitysServer, "", "db.example:4406"},
		{"the city's server is another one", "", canonicalExternalConfig, rigOnItsOwnServer, "", ""},
		{"the city config names the server bd recorded for the rig", namesTheRigsServer, canonicalExternalConfig, rigOnItsOwnServer, "", "replica.example:4407"},
		{"the city config names another server for the rig", namesTheCitysServer, bdTemplateBeadsConfig, rigOnItsOwnServer, "", ""},
		{"a proxied rig is given no endpoint", "", canonicalExternalConfig, rigBehindItsProxy, proxyToItsOwnServer, "replica.example:4407"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			// The endpoints under test come from the city's files, not from
			// this process's environment.
			disableManagedDoltRecoveryForTest(t)
			cityDir := t.TempDir()
			rigDir := filepath.Join(cityDir, "rigs", "demo")
			cityTOML := "[workspace]\nname = \"test-city\"\n\n[[rigs]]\nname = \"demo\"\npath = \"rigs/demo\"\nprefix = \"dm\"\n" + tc.rigEndpoint
			if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o644); err != nil {
				t.Fatalf("write city.toml: %v", err)
			}
			writeControlReadyTestScope(t, cityDir, tc.cityConfig, directLocalMetadata, "")
			writeControlReadyTestScope(t, rigDir, bdTemplateBeadsConfig, tc.rigMetadata, tc.rigSidecar)

			target, err := controlReadyLedgerTarget(cityDir, rigDir)
			if tc.wantEndpoint == "" {
				if err == nil {
					t.Fatalf("controlReadyLedgerTarget = %s, want an error: gc points this rig's bd at another server", doltSQLEndpointLabel(target))
				}
				return
			}
			if err != nil {
				t.Fatalf("controlReadyLedgerTarget: %v", err)
			}
			if got := doltSQLEndpointLabel(target); got != tc.wantEndpoint || target.Database != "rigdb" {
				t.Fatalf("controlReadyLedgerTarget = %s database %q, want %s database %q", got, target.Database, tc.wantEndpoint, "rigdb")
			}
		})
	}
}

// TestSameDoltSQLEndpoint pins the comparison that keeps the token off a
// server the scope's bd does not read: the endpoint gc projects into bd's
// environment must be the listener bd recorded, and every spelling of the
// local host is one host.
func TestSameDoltSQLEndpoint(t *testing.T) {
	at := func(host, port string) contract.DoltConnectionTarget {
		return contract.DoltConnectionTarget{Host: host, Port: port}
	}
	socket := func(path string) contract.DoltConnectionTarget {
		return contract.DoltConnectionTarget{Socket: path}
	}
	for _, tc := range []struct {
		name string
		a, b contract.DoltConnectionTarget
		want bool
	}{
		{"one host and port", at("db.example", "4406"), at("db.example", "4406"), true},
		{"one host, spelled in another case", at("DB.example", "4406"), at("db.example", "4406"), true},
		{"two spellings of the local host", at("127.0.0.1", "4406"), at("localhost", "4406"), true},
		{"the local host and an unnamed one", at("", "4406"), at("::1", "4406"), true},
		{"another port", at("db.example", "4406"), at("db.example", "4407"), false},
		{"another host", at("db.example", "4406"), at("replica.example", "4406"), false},
		{"the local host and a remote one", at("127.0.0.1", "4406"), at("db.example", "4406"), false},
		{"one socket", socket("/run/dolt.sock"), socket("/run/dolt.sock"), true},
		{"another socket", socket("/run/dolt.sock"), socket("/run/other.sock"), false},
		{"a socket and a port", socket("/run/dolt.sock"), at("127.0.0.1", "4406"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameDoltSQLEndpoint(tc.a, tc.b); got != tc.want {
				t.Fatalf("sameDoltSQLEndpoint = %v, want %v", got, tc.want)
			}
			if got := sameDoltSQLEndpoint(tc.b, tc.a); got != tc.want {
				t.Fatalf("sameDoltSQLEndpoint, arguments swapped = %v, want %v", got, tc.want)
			}
		})
	}
}
