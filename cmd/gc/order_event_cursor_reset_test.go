package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// staleRunSeq is a run cursor stamped against an event log that has since
// restarted: the restarted log's head is far below it (#8567).
const staleRunSeq = 999999

// resetLogEventOrder is an exec event order whose run records outlive an event
// log restart.
func resetLogEventOrder() orders.Order {
	return orders.Order{Name: "release-exec", Trigger: "event", On: events.BeadClosed, Exec: "scripts/release.sh"}
}

// seedClosedRunRecord stores a completed run record of order that consumed the
// event log through seq.
func seedClosedRunRecord(t *testing.T, store beads.Store, order string, seq uint64) {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:  "order:" + order,
		Labels: []string{"order-run:" + order, "order:" + order, labelOrderTracking, fmt.Sprintf("seq:%d", seq)},
	})
	if err != nil {
		t.Fatalf("creating run record: %v", err)
	}
	if err := store.Close(b.ID); err != nil {
		t.Fatalf("closing run record: %v", err)
	}
}

// runSeqLabels returns the seq labels of order's run records, sorted.
func runSeqLabels(t *testing.T, store beads.Store, order string) []string {
	t.Helper()
	var seqs []string
	for _, b := range trackingBeads(t, store, "order-run:"+order) {
		for _, l := range b.Labels {
			if strings.HasPrefix(l, "seq:") {
				seqs = append(seqs, l)
			}
		}
	}
	slices.Sort(seqs)
	return seqs
}

// newResetLogDispatcherFixture returns a store holding only a stale run record
// of resetLogEventOrder and a restarted event log whose seq 1 is a matching
// event recorded before the dispatcher began watching.
func newResetLogDispatcherFixture(t *testing.T) (beads.Store, *events.Fake) {
	t.Helper()
	store := beads.NewMemStore()
	seedClosedRunRecord(t, store, resetLogEventOrder().Name, staleRunSeq)
	eventLog := events.NewFake()
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	if head, err := eventLog.LatestSeq(); err != nil || head != 1 {
		t.Fatalf("restarted log head = %d (%v), want 1", head, err)
	}
	return store, eventLog
}

// TestOrderDispatchEventCursorAboveLogHeadFiresOnNewLog: a run record stamped
// against a previous event log is above the restarted log's head and must not
// hold the order's cursor there. The order has run, so the matching event
// already in the restarted log fires it once, and the run stamps the new head.
func TestOrderDispatchEventCursorAboveLogHeadFiresOnNewLog(t *testing.T) {
	store, eventLog := newResetLogDispatcherFixture(t)
	var runs int
	var stderr bytes.Buffer
	m := eventFloorDispatcher(resetLogEventOrder(), store, eventLog, &runs, &stderr)

	tickOrders(t, m, time.Now())

	if runs != 1 {
		t.Fatalf("exec runs = %d, want 1 on the restarted log's matching event; stderr: %s", runs, stderr.String())
	}
	want := []string{"seq:1", fmt.Sprintf("seq:%d", staleRunSeq)}
	if got := runSeqLabels(t, store, "release-exec"); !slices.Equal(got, want) {
		t.Fatalf("run seq labels = %v, want %v (new run cursor 1, stale record retained)", got, want)
	}
}

// TestOrderDispatchEventCursorAboveLogHeadDoesNotRefire: once a post-reset run
// stamped the restarted log's head, the stale record still in the scan window
// does not send the order back to the start of the log; only a new matching
// event fires it again.
func TestOrderDispatchEventCursorAboveLogHeadDoesNotRefire(t *testing.T) {
	store, eventLog := newResetLogDispatcherFixture(t)
	var runs int
	var stderr bytes.Buffer
	m := eventFloorDispatcher(resetLogEventOrder(), store, eventLog, &runs, &stderr)
	now := time.Now()

	tickOrders(t, m, now)
	if runs != 1 {
		t.Fatalf("exec runs after the first tick = %d, want 1; stderr: %s", runs, stderr.String())
	}

	tickOrders(t, m, now.Add(10*time.Second))
	if runs != 1 {
		t.Fatalf("exec runs after a tick with no new event = %d, want 1 (no repeat fire); stderr: %s", runs, stderr.String())
	}

	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	tickOrders(t, m, now.Add(20*time.Second))
	if runs != 2 {
		t.Fatalf("exec runs after a new matching event = %d, want 2; stderr: %s", runs, stderr.String())
	}
	want := []string{"seq:1", "seq:2", fmt.Sprintf("seq:%d", staleRunSeq)}
	if got := runSeqLabels(t, store, "release-exec"); !slices.Equal(got, want) {
		t.Fatalf("run seq labels = %v, want %v", got, want)
	}
}

// orderCheckDue runs gc order check over aa and reports whether its single
// order is due, failing the test on an exit code or output that disagrees.
func orderCheckDue(t *testing.T, aa []orders.Order, ep events.Provider, store beads.Store, jsonOutput bool) (due bool, stderr string) {
	t.Helper()
	resolver := func(orders.Order) ([]beads.OrdersStore, error) {
		return []beads.OrdersStore{{Store: store}}, nil
	}
	var stdout, errOut bytes.Buffer
	code := doOrderCheckWithStoresResolverScopedJSON("", nil, aa, time.Now(), ep, resolver, jsonOutput, &stdout, &errOut)
	if jsonOutput {
		var result orderCheckJSON
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("gc order check --json stdout is not JSON (%v): %q; stderr: %s", err, stdout.String(), errOut.String())
		}
		if len(result.Orders) != 1 {
			t.Fatalf("gc order check --json rows = %d, want 1: %s", len(result.Orders), stdout.String())
		}
		due = result.Orders[0].Due
	} else {
		fields := strings.Fields(strings.TrimSpace(stdout.String()))
		if len(fields) < 7 || fields[4] != aa[0].Name {
			t.Fatalf("gc order check stdout = %q, want a header and one row for %s", stdout.String(), aa[0].Name)
		}
		due = fields[6] == "yes"
	}
	if wantCode := map[bool]int{true: 0, false: 1}[due]; code != wantCode {
		t.Fatalf("gc order check exit = %d, want %d for due=%v; stdout: %s; stderr: %s", code, wantCode, due, stdout.String(), errOut.String())
	}
	return due, errOut.String()
}

// TestOrderCheckEventCursorAboveLogHead: gc order check, text and JSON, reads
// an order whose only run cursor is above the restarted log's head as having
// run before the restart: due on the restarted log's matching event, not due
// once a run stamped the head, and due again on a new matching event. The
// checks themselves create no run records.
func TestOrderCheckEventCursorAboveLogHead(t *testing.T) {
	for _, jsonOutput := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%v", jsonOutput), func(t *testing.T) {
			order := resetLogEventOrder()
			aa := []orders.Order{order}
			store := beads.NewMemStore()
			seedClosedRunRecord(t, store, order.Name, staleRunSeq)
			ep := events.NewFake()
			ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})

			if due, stderr := orderCheckDue(t, aa, ep, store, jsonOutput); !due {
				t.Fatalf("before a post-reset run: due = false, want true; stderr: %s", stderr)
			}
			if got := len(runSeqLabels(t, store, order.Name)); got != 1 {
				t.Fatalf("run records after check = %d, want 1 (checks create none)", got)
			}

			head, err := ep.LatestSeq()
			if err != nil {
				t.Fatal(err)
			}
			seedClosedRunRecord(t, store, order.Name, head)
			if due, stderr := orderCheckDue(t, aa, ep, store, jsonOutput); due {
				t.Fatalf("after a run stamped head %d: due = true, want false; stderr: %s", head, stderr)
			}

			ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
			if due, stderr := orderCheckDue(t, aa, ep, store, jsonOutput); !due {
				t.Fatalf("after a new matching event: due = false, want true; stderr: %s", stderr)
			}
			if got := len(runSeqLabels(t, store, order.Name)); got != 2 {
				t.Fatalf("run records after checks = %d, want 2 (checks create none)", got)
			}
		})
	}
}

// TestEventOrderCursorFailsClosedWhenHeadUnreadable: an event order's cursor is
// bounded by the event head, so a head that cannot be read stops the check
// instead of trusting an unbounded run cursor, even for an order that has run.
func TestEventOrderCursorFailsClosedWhenHeadUnreadable(t *testing.T) {
	newFixture := func(t *testing.T) (beads.Store, events.Provider) {
		t.Helper()
		store := beads.NewMemStore()
		seedClosedRunRecord(t, store, resetLogEventOrder().Name, 1)
		fake := events.NewFake()
		fake.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
		fake.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
		return store, latestSeqFailProvider{Provider: fake}
	}

	t.Run("dispatcher", func(t *testing.T) {
		store, ep := newFixture(t)
		var runs int
		var stderr bytes.Buffer
		m := eventFloorDispatcher(resetLogEventOrder(), store, ep, &runs, &stderr)
		tickOrders(t, m, time.Now())
		if runs != 0 {
			t.Fatalf("exec runs = %d, want 0 with an unreadable event head", runs)
		}
		if got := runSeqLabels(t, store, "release-exec"); !slices.Equal(got, []string{"seq:1"}) {
			t.Fatalf("run seq labels = %v, want only the seeded seq:1", got)
		}
		if !strings.Contains(stderr.String(), "release-exec") || !strings.Contains(stderr.String(), "latest seq failed") {
			t.Fatalf("stderr = %q, want the order and the head read failure", stderr.String())
		}
	})

	for _, jsonOutput := range []bool{false, true} {
		t.Run(fmt.Sprintf("check json=%v", jsonOutput), func(t *testing.T) {
			store, ep := newFixture(t)
			resolver := func(orders.Order) ([]beads.OrdersStore, error) {
				return []beads.OrdersStore{{Store: store}}, nil
			}
			var stdout, stderr bytes.Buffer
			code := doOrderCheckWithStoresResolverScopedJSON("", nil, []orders.Order{resetLogEventOrder()}, time.Now(), ep, resolver, jsonOutput, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("gc order check exit = %d, want 1 with an unreadable event head; stdout: %s", code, stdout.String())
			}
			for _, want := range []string{"gc order check", "release-exec", "latest seq failed"} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr = %q, want it to name %q", stderr.String(), want)
				}
			}
			if got := runSeqLabels(t, store, "release-exec"); !slices.Equal(got, []string{"seq:1"}) {
				t.Fatalf("run seq labels = %v, want only the seeded seq:1", got)
			}
		})
	}
}

// staleCursorWarning is the part of the stale run cursor warning that names
// the order, the discarded seq and the head it was above.
func staleCursorWarning(order string, discarded, head uint64) string {
	return fmt.Sprintf("event order %s: ignoring run cursor seq:%d above the event log head %d", order, discarded, head)
}

// TestEventOrderCursorAboveLogHeadWarns: a run cursor above the event head is
// reported. The dispatcher reports each order and discarded seq once per
// lifetime, however many ticks see it; gc order check reports it on every
// invocation, in text and JSON mode.
func TestEventOrderCursorAboveLogHeadWarns(t *testing.T) {
	t.Run("dispatcher", func(t *testing.T) {
		store, eventLog := newResetLogDispatcherFixture(t)
		var runs int
		var stderr bytes.Buffer
		m := eventFloorDispatcher(resetLogEventOrder(), store, eventLog, &runs, &stderr)
		now := time.Now()
		for i := range 3 {
			tickOrders(t, m, now.Add(time.Duration(i)*10*time.Second))
		}
		warning := staleCursorWarning("release-exec", staleRunSeq, 1)
		if got := strings.Count(stderr.String(), warning); got != 1 {
			t.Fatalf("stale cursor warnings over three ticks = %d, want 1; stderr: %s", got, stderr.String())
		}

		seedClosedRunRecord(t, store, "release-exec", staleRunSeq+1)
		tickOrders(t, m, now.Add(30*time.Second))
		tickOrders(t, m, now.Add(40*time.Second))
		if got := strings.Count(stderr.String(), staleCursorWarning("release-exec", staleRunSeq+1, 1)); got != 1 {
			t.Fatalf("warnings for a new discarded seq = %d, want 1; stderr: %s", got, stderr.String())
		}
		if runs != 1 {
			t.Fatalf("exec runs = %d, want 1: warnings never move the cursor", runs)
		}
	})

	for _, jsonOutput := range []bool{false, true} {
		t.Run(fmt.Sprintf("check json=%v", jsonOutput), func(t *testing.T) {
			order := resetLogEventOrder()
			store := beads.NewMemStore()
			seedClosedRunRecord(t, store, order.Name, staleRunSeq)
			ep := events.NewFake()
			ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
			warning := staleCursorWarning(order.Name, staleRunSeq, 1)
			for i := range 2 {
				_, stderr := orderCheckDue(t, []orders.Order{order}, ep, store, jsonOutput)
				if got := strings.Count(stderr, warning); got != 1 {
					t.Fatalf("invocation %d: stale cursor warnings = %d, want 1; stderr: %q", i+1, got, stderr)
				}
			}
		})
	}
}

// TestEventOrderCursorAboveLogHeadWarnsOncePerOrder: two event orders whose
// run cursors are both above the restarted log's head 2 are each warned about
// exactly once, however many ticks see them.
func TestEventOrderCursorAboveLogHeadWarnsOncePerOrder(t *testing.T) {
	store := beads.NewMemStore()
	release := resetLogEventOrder()
	audit := resetLogEventOrder()
	audit.Name = "audit-exec"
	aa := []orders.Order{release, audit}
	for _, order := range aa {
		seedClosedRunRecord(t, store, order.Name, staleRunSeq)
	}
	eventLog := events.NewFake()
	for range 2 {
		eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	}
	var runs int
	execRun := func(context.Context, string, string, []string) ([]byte, error) {
		runs++
		return []byte("ok"), nil
	}
	m := buildOrderDispatcherFromListExec(aa, store, eventLog, execRun, events.Discard).(*memoryOrderDispatcher)
	var stderr bytes.Buffer
	m.stderr = lockedStderr(&stderr)

	now := time.Now()
	for i := range 2 {
		tickOrders(t, m, now.Add(time.Duration(i)*10*time.Second))
	}

	if runs != 2 {
		t.Fatalf("exec runs over two ticks = %d, want 2 (each order fires once); stderr: %s", runs, stderr.String())
	}
	for _, order := range aa {
		if got := strings.Count(stderr.String(), staleCursorWarning(order.Name, staleRunSeq, 2)); got != 1 {
			t.Fatalf("stale cursor warnings for %s = %d, want 1; stderr: %s", order.Name, got, stderr.String())
		}
	}
}

// TestEventOrderCursorAboveLogHeadWarnsAgainForANewDispatcher: the warned set
// lives with its dispatcher, so a rebuilt dispatcher reports the same
// discarded run cursor again.
func TestEventOrderCursorAboveLogHeadWarnsAgainForANewDispatcher(t *testing.T) {
	store, eventLog := newResetLogDispatcherFixture(t)
	var runs int
	warning := staleCursorWarning("release-exec", staleRunSeq, 1)
	now := time.Now()

	var first bytes.Buffer
	m := eventFloorDispatcher(resetLogEventOrder(), store, eventLog, &runs, &first)
	tickOrders(t, m, now)
	if got := strings.Count(first.String(), warning); got != 1 {
		t.Fatalf("stale cursor warnings from the first dispatcher = %d, want 1; stderr: %s", got, first.String())
	}

	var second bytes.Buffer
	rebuilt := eventFloorDispatcher(resetLogEventOrder(), store, eventLog, &runs, &second)
	tickOrders(t, rebuilt, now.Add(10*time.Second))
	if got := strings.Count(second.String(), warning); got != 1 {
		t.Fatalf("stale cursor warnings from the rebuilt dispatcher = %d, want 1; stderr: %s", got, second.String())
	}
	if runs != 1 {
		t.Fatalf("exec runs = %d, want 1: the rebuilt dispatcher reads the post-reset run cursor", runs)
	}
}
