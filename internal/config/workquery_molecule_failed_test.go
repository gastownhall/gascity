package config

import (
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// The steps of a workflow whose instantiation aborted partway carry
// molecule_failed=true and no instantiating fence. bd has no negative metadata
// filter, so its readers return them like live work; the hook never serves an
// open one (cmd/gc isFailedPartialMoleculeHookCandidate). These tests EXECUTE
// the generated shell against a fake bd to pin the query half (ga-68bpqu).

const failedQueryPool = "myrig/review"

func failedQueryRow(id, status, assignee string, failed bool) string {
	md := `"gc.routed_to":"` + failedQueryPool + `"`
	if failed {
		md += `,"` + beadmeta.MoleculeFailedMetadataKey + `":"true","` + beadmeta.InstantiatingMetadataKey + `":""`
	}
	return `{"id":"` + id + `","status":"` + status + `","assignee":"` + assignee + `","metadata":{` + md + `}}`
}

func failedQueryAgent() Agent {
	return Agent{Name: "review", Dir: "myrig"}
}

// TestPoolDemandCountExcludesFailedMoleculeRows: the reconciler's count-form
// must not count a row no worker's hook will serve, or it mints a seat that
// reads empty, drains, and is counted again every tick.
func TestPoolDemandCountExcludesFailedMoleculeRows(t *testing.T) {
	requireJQ(t)
	rows := `[` + failedQueryRow("failed-1", "open", "", true) + `,` + failedQueryRow("healthy-2", "open", "", false) + `]`
	a := failedQueryAgent()
	out := runShellWithFakeBd(t, a.EffectivePoolDemandQuery(), nil, excludeQueryFakeBD(rows, rows))
	if strings.TrimSpace(out) != "1" {
		t.Fatalf("EffectivePoolDemandQuery() = %q, want 1: a molecule_failed step is not demand", strings.TrimSpace(out))
	}
}

// TestEffectiveWorkQuerySkipsFailedRoutedHead: a failed step at the head of
// the routed window is dropped before the tier serves, so the healthy row
// behind it is what the worker gets.
func TestEffectiveWorkQuerySkipsFailedRoutedHead(t *testing.T) {
	requireJQ(t)
	rows := `[` + failedQueryRow("failed-1", "open", "", true) + `,` + failedQueryRow("healthy-2", "open", "", false) + `]`
	out := runEffectiveWorkQuery(t, failedQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
	}, excludeQueryFakeBD(rows, rows))
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "healthy-2" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [healthy-2] behind the molecule_failed head", ids)
	}
}

// TestEffectiveWorkQueryWidensPastAFullyFailedWindow: a full bounded window of
// failed steps widens to the unbounded read, so healthy work past it is found
// instead of the tier answering [] while demand still counts it.
func TestEffectiveWorkQueryWidensPastAFullyFailedWindow(t *testing.T) {
	requireJQ(t)
	failed := make([]string, 0, RoutedReadyClaimWindow)
	for i := range RoutedReadyClaimWindow {
		failed = append(failed, failedQueryRow("failed-"+strconv.Itoa(i), "open", "", true))
	}
	window := `[` + strings.Join(failed, ",") + `]`
	full := `[` + strings.Join(append(failed, failedQueryRow("healthy-21", "open", "", false)), ",") + `]`
	out := runEffectiveWorkQuery(t, failedQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
	}, excludeQueryFakeBD(window, full))
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "healthy-21" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [healthy-21] past a window of %d failed rows", ids, RoutedReadyClaimWindow)
	}
}

// TestEffectiveWorkQueryAssignedReadyTierSkipsFailedHead: the assigned-ready
// tier reads --limit=1 and serves its first row, so a failed head there would
// hide the identity's healthy assignment. An emptied head re-reads the
// identity's assigned ready set unbounded and keeps the first survivor.
func TestEffectiveWorkQueryAssignedReadyTierSkipsFailedHead(t *testing.T) {
	requireJQ(t)
	bd := `#!/bin/sh
case "$1" in
  ready)
    case "$*" in
      *"--assignee"*"--limit=1"*) printf '%s' '[` + failedQueryRow("pinned-failed", "open", "sess-1", true) + `]' ;;
      *"--assignee"*"--limit=0"*) printf '%s' '[` + failedQueryRow("pinned-failed", "open", "sess-1", true) + `,` +
		failedQueryRow("pinned-healthy", "open", "sess-1", false) + `,` + failedQueryRow("pinned-later", "open", "sess-1", false) + `]' ;;
      *"--assignee"*) printf '[]' ;;
      *"gc.run_target"*) printf '[]' ;;
      *"gc.routed_to=` + failedQueryPool + `"*) printf '%s' '[` + failedQueryRow("fresh-routed", "open", "", false) + `]' ;;
      *) printf '[]' ;;
    esac ;;
  *) printf '[]' ;;
esac
`
	out := runEffectiveWorkQuery(t, failedQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_SESSION_ID":     "sess-1",
	}, bd)
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "pinned-healthy" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [pinned-healthy] behind the molecule_failed assigned head", ids)
	}
}

// TestEffectiveWorkQueryKeepsInProgressFailedAssignment: only OPEN failed rows
// are dropped. An in_progress failed bead belongs to its claimant, and the
// crash-recovery tier still serves it to the owner.
func TestEffectiveWorkQueryKeepsInProgressFailedAssignment(t *testing.T) {
	requireJQ(t)
	bd := `#!/bin/sh
case "$1" in
  list) printf '%s' '[` + failedQueryRow("claimed-failed", "in_progress", "sess-1", true) + `]' ;;
  show) printf '%s' '[{"id":"claimed-failed","status":"in_progress","dependencies":[]}]' ;;
  *) printf '[]' ;;
esac
`
	out := runEffectiveWorkQuery(t, failedQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_SESSION_ID":     "sess-1",
	}, bd)
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "claimed-failed" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [claimed-failed] for its owner", ids)
	}
}

// TestEffectiveWorkQueryFailedDropFailsOpenOnUnparseableRows: a payload jq
// cannot parse is served unchanged, like every other jq gate in the query.
func TestEffectiveWorkQueryFailedDropFailsOpenOnUnparseableRows(t *testing.T) {
	requireJQ(t)
	const garbage = `not-json`
	out := runEffectiveWorkQuery(t, failedQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
	}, excludeQueryFakeBD(garbage, garbage))
	if strings.TrimSpace(out) != garbage {
		t.Fatalf("EffectiveWorkQuery() = %q, want the unparseable payload passed through", out)
	}
}
