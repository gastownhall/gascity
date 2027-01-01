package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
	"github.com/gastownhall/gascity/internal/telemetry"
	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// A Beads Cloud gateway in front of a cell that drops metadata filters answers
// a metadata-filtered ready read 501, which every beads library decodes into a
// *bdhttp.ProblemError (v1.5 wraps the portable *beadslib.ErrUnsupported in
// it). internal/readywork reads that leg as empty; these
// tests pin what the CLI and the controller make of it: `gc ready` warns once
// on stderr and never on stdout, the controller counts it and relays it, gc
// hook forwards the warning once, and a claim that meets the same refusal
// still fails.

// metadataRefusalShapes are the gateway's metadata 501 as beads v1.4.2 and
// v1.5 decode it.
func metadataRefusalShapes(op string) map[string]error {
	return map[string]error{
		"gateway 501, v1.4.2 decode": fmt.Errorf("native %s: %w", op, &bdhttp.ProblemError{
			Op: op, ServerURL: "https://cell.example",
			Status: 501, Code: "unsupported", Param: "metadata_field", Reason: "refused_before_write",
		}),
		"gateway 501, v1.5 decode": fmt.Errorf("native %s: %w", op, &bdhttp.ProblemError{
			Op: op, ServerURL: "https://cell.example",
			Status: 501, Code: "unsupported", Param: "metadata_field", Reason: "refused_before_write",
			Err: &beadslib.ErrUnsupported{Op: op, Backend: "http"},
		}),
	}
}

// gateway501 is the gateway's metadata 501 as beads v1.4.2 decodes it.
func gateway501(op string) error { return metadataRefusalShapes(op)["gateway 501, v1.4.2 decode"] }

// metadataRefusingStore refuses every ready read that pushes a metadata
// predicate, as a stopgapped cell does, and counts the ready reads it gets.
type metadataRefusingStore struct {
	beads.Store
	metadataReads, plainReads *int
}

func newMetadataRefusingStore(store beads.Store) metadataRefusingStore {
	return metadataRefusingStore{Store: store, metadataReads: new(int), plainReads: new(int)}
}

func (s metadataRefusingStore) Ready(query ...beads.ReadyQuery) ([]beads.Bead, error) {
	q := beads.ReadyQuery{}
	if len(query) > 0 {
		q = query[0]
	}
	if len(q.MetadataEquals) > 0 {
		*s.metadataReads++
		return nil, gateway501("listReadyWork")
	}
	*s.plainReads++
	return s.Store.Ready(q)
}

func (s metadataRefusingStore) ReadyOrdered(q beads.ReadyQuery, order beads.ReadyOrder) ([]beads.Bead, bool, error) {
	if len(q.MetadataEquals) > 0 {
		*s.metadataReads++
		return nil, false, gateway501("listReadyWork")
	}
	*s.plainReads++
	return beads.ReadyOrdered(s.Store, q, order)
}

// readyLegNoticeMetrics binds the telemetry instruments to a manual reader for
// the test.
func readyLegNoticeMetrics(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()
	telemetry.ResetInstrumentsForTest()
	t.Cleanup(telemetry.ResetInstrumentsForTest)
	reader := sdkmetric.NewManualReader()
	prev := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(prev) })
	return reader
}

// readyLegNoticeCounts returns gc.ready.leg_notices.total by "leg/reason".
func readyLegNoticeCounts(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	var out metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &out); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	counts := map[string]int64{}
	for _, sm := range out.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "gc.ready.leg_notices.total" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("gc.ready.leg_notices.total is %T, want an int64 sum", m.Data)
			}
			for _, dp := range sum.DataPoints {
				leg, _ := dp.Attributes.Value(attribute.Key("leg"))
				reason, _ := dp.Attributes.Value(attribute.Key("reason"))
				counts[leg.AsString()+"/"+reason.AsString()] += dp.Value
			}
		}
	}
	return counts
}

const cityRefusedWarning = "gc ready: warning: city store refused a metadata-filtered read (unsupported); treating that routed lane as empty until the server supports it"

// TestReadyWarnsOnStderrWhenTheControllerReadsARefusedLegAsEmpty is the hook's
// route on a split city whose city store is a stopgapped cell: `gc ready`
// asks the controller, the controller reads the city leg as empty and counts
// it, and the CLI prints the other legs' rows, the graph binding's routed step
// among them, with one warning on stderr and none on stdout. The city's rig is
// broken, so the rows are the controller's answer, not an in-process read.
func TestReadyWarnsOnStderrWhenTheControllerReadsARefusedLegAsEmpty(t *testing.T) {
	newReadyCityWithBrokenRig(t)
	metrics := readyLegNoticeMetrics(t)
	f := newReadyWorkSplitFixture(t)
	cityRows := cityLegReadyIDs(t, f.city, beads.ReadyQuery{TierMode: beads.FederatedReadTier})
	refusing := newMetadataRefusingStore(f.city)
	f.city = refusing
	client := readyWorkTestServer(t, f.controller())
	prev := readyAPIClient
	readyAPIClient = func(string) (*api.Client, string) { return client, "" }
	t.Cleanup(func() { readyAPIClient = prev })

	for _, q := range []readywork.Query{
		{MetadataFields: []string{"gc.routed_to=" + f.routedTo}, Unassigned: true, Limit: 20},
		{MetadataFields: []string{"gc.routed_to=" + f.routedTo}, Unassigned: true},
	} {
		var stdout, stderr bytes.Buffer
		if code := cmdReady(readyFlags{query: q}, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdReady(%+v) = %d; stderr=%s", q, code, stderr.String())
		}
		var rows []readywork.ReadyBead
		if err := json.Unmarshal(stdout.Bytes(), &rows); err != nil {
			t.Fatalf("stdout is not the JSON array: %v\n%s", err, stdout.String())
		}
		var fromBinding bool
		for _, row := range rows {
			// The relic's id is held by the binding too, which serves it.
			if row.ID != f.relicID && slices.Contains(cityRows, row.ID) {
				t.Fatalf("row %s is the refused city leg's", row.ID)
			}
			if strings.HasPrefix(row.ID, "gcg-") {
				fromBinding = true
			}
		}
		if !fromBinding {
			t.Fatalf("rows %v carry no graph-binding step; the refused city leg hid the other legs' rows", rows)
		}
		if strings.Contains(stdout.String(), "warning") {
			t.Fatalf("stdout carries the warning; it must go to stderr only:\n%s", stdout.String())
		}
		if got := strings.Count(stderr.String(), cityRefusedWarning); got != 1 {
			t.Fatalf("stderr carries the warning %d times, want once:\n%s", got, stderr.String())
		}
	}
	if *refusing.plainReads != 0 {
		t.Fatalf("the refused city leg got %d plain reads, want none", *refusing.plainReads)
	}
	if *refusing.metadataReads != 2 {
		t.Fatalf("the refused city leg got %d metadata reads for two queries, want 2 (no retry)", *refusing.metadataReads)
	}
	want := map[string]int64{"city/" + readywork.NoticeMetadataFilterUnsupported: 2}
	if got := readyLegNoticeCounts(t, metrics); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("gc.ready.leg_notices.total = %v, want %v", got, want)
	}
}

// TestReadyWarnsOnStderrWhenItReadsARefusedLegAsEmptyInProcess is the
// in-process route: the same read, the same single warning.
func TestReadyWarnsOnStderrWhenItReadsARefusedLegAsEmptyInProcess(t *testing.T) {
	f := newReadyWorkSplitFixture(t)
	refusing := newMetadataRefusingStore(f.city)
	legs, err := readyFederationLegsOverBinding(f.cityName, refusing, f.rigs, f.binding)
	if err != nil {
		t.Fatalf("legs: %v", err)
	}
	var stderr bytes.Buffer
	warn := readyLegNoticeWarner(&stderr)
	ctx := readywork.WithLegNotices(context.Background(), warn)
	q := readywork.Query{MetadataFields: []string{"gc.routed_to=" + f.routedTo}, Unassigned: true, Limit: 20}
	for range 2 {
		if _, err := (readyFlags{query: q}).read(ctx, legs); err != nil {
			t.Fatalf("read: %v", err)
		}
	}
	if got := strings.Count(stderr.String(), cityRefusedWarning); got != 1 {
		t.Fatalf("stderr carries the warning %d times over two reads, want once:\n%s", got, stderr.String())
	}
}

// cityLegReadyIDs is the ids of store's ready set for q.
func cityLegReadyIDs(t *testing.T, store beads.Store, q beads.ReadyQuery) []string {
	t.Helper()
	rows, err := store.Ready(q)
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	ids := make([]string, 0, len(rows))
	for _, b := range rows {
		ids = append(ids, b.ID)
	}
	return ids
}

// gcReadyWarningScript is a `gc` on PATH that answers `gc ready` with a routed
// row and writes the warning a refused leg produces to stderr, as `gc ready`
// does.
const gcReadyWarningScript = `#!/bin/sh
case "$1" in
  ready)
    printf '%s\n' "` + cityRefusedWarning + `" >&2
    case "$*" in
      *--assignee*) printf '[]' ;;
      *) printf '%s' "$GC_READY_ROWS" ;;
    esac ;;
  *) printf '[]' ;;
esac
`

// TestHookForwardsTheReadyWarningOncePerRun runs the generated federated work
// query through the production shell runner, against a `gc ready` that warns
// on every call: the claim succeeds, the warning reaches the hook's stderr
// once although the query ran `gc ready` several times, and the hook's stdout
// does not carry it.
func TestHookForwardsTheReadyWarningOncePerRun(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; the generated work query requires it")
	}
	prevSeen := forwardedReadyWarnings
	forwardedReadyWarnings = &lineSet{}
	t.Cleanup(func() { forwardedReadyWarnings = prevSeen })

	query := (&config.Agent{Name: "worker", Dir: "rig"}).EffectiveWorkQueryFor(config.QueryTopology{FederatedReady: true})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gc"), []byte(gcReadyWarningScript), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GC_SESSION_ORIGIN=ephemeral",
		"GC_READY_ROWS=" + routedRowJSON("gcg-step"),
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
	if code := claimHookWorkWithRunner(query, dir, env, stores, failureClaimOptions(), ops, shellWorkQueryWithEnv, h.emitFailure, &stdout, &stderr); code != 0 {
		t.Fatalf("claim exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if !slices.Equal(claimed, []string{"gcg-step"}) {
		t.Fatalf("claimed %v, want [gcg-step]", claimed)
	}
	if got := strings.Count(warnings.String(), cityRefusedWarning); got != 1 {
		t.Fatalf("forwarded the ready warning %d times, want once:\n%s", got, warnings.String())
	}
	if strings.Contains(stdout.String(), readywork.WarningPrefix) {
		t.Fatalf("the hook's stdout carries the warning:\n%s", stdout.String())
	}
}

// TestForwardWorkQueryWarningsForwardsTheReadyWarningOnce pins the forwarder:
// both prefixes are forwarded, the ready warning only the first time this
// process sees it, the rest of stderr never.
func TestForwardWorkQueryWarningsForwardsTheReadyWarningOnce(t *testing.T) {
	prevSeen := forwardedReadyWarnings
	forwardedReadyWarnings = &lineSet{}
	t.Cleanup(func() { forwardedReadyWarnings = prevSeen })
	filter := config.WorkQueryFilterWarningPrefix + " the bead store ignored --metadata-field; 3 rows filtered client-side"
	in := "chatter\n" + cityRefusedWarning + "\n" + filter + "\n" + cityRefusedWarning + "\n"
	var w bytes.Buffer
	forwardWorkQueryWarnings(in, &w)
	if got, want := w.String(), cityRefusedWarning+"\n"+filter+"\n"; got != want {
		t.Fatalf("forwarded %q, want %q", got, want)
	}
	w.Reset()
	forwardWorkQueryWarnings(in, &w)
	if got, want := w.String(), filter+"\n"; got != want {
		t.Fatalf("second run forwarded %q, want only %q", got, want)
	}
}

// TestHookClaimThatMeetsAnUnsupportedRefusalStillFails pins that the empty-leg
// answer is a READ answer: a claim write the store refuses as unsupported is
// a failed claim, never a claimed bead and never "no work".
func TestHookClaimThatMeetsTheMetadataRefusalStillFails(t *testing.T) {
	for shape, refusal := range metadataRefusalShapes("claimNextIssue") {
		t.Run(shape, func(t *testing.T) {
			runner := func(string, string) (string, error) {
				return `[{"id":"hw-a","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
			}
			var attempts []string
			drained := false
			ops := hookClaimOps{
				Runner: runner,
				Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
					attempts = append(attempts, beadID)
					return beads.Bead{}, false, refusal
				},
				DrainAck: func(io.Writer) error {
					drained = true
					return nil
				},
			}
			opts := hookClaimOptions{
				Assignee:           "worker-1",
				IdentityCandidates: []string{"worker-1"},
				RouteTargets:       []string{"worker"},
				DrainAck:           true,
				JSON:               true,
			}
			var stdout, stderr bytes.Buffer
			doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
			if !slices.Equal(attempts, []string{"hw-a"}) {
				t.Fatalf("claim attempts = %v, want [hw-a]", attempts)
			}
			var result hookClaimJSONResult
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
			}
			if result.Action != "drain" || result.Reason != "claims_errored" {
				t.Fatalf("claim result = %+v, want drain/claims_errored: a refused claim is neither a claim nor no work", result)
			}
			if !drained {
				t.Fatal("drain ack was not called")
			}
		})
	}
}
