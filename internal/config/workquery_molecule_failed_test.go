package config

import (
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
