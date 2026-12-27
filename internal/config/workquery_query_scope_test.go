package config

import (
	"strings"
	"testing"
)

// TestLegacyEphemeralPoolDemandScanPushesUnassignedPredicateIntoBd prevents the
// count-form pool-demand scan from hydrating every open wisp and discarding the
// assigned ones only after bd has returned the full result. The unassigned
// selector bd's query language can express must be part of the database-side
// expression.
func TestLegacyEphemeralPoolDemandScanPushesUnassignedPredicateIntoBd(t *testing.T) {
	script := legacyEphemeralPoolDemandShell(20, QueryTopology{})
	const prefix = "bd query --json "
	start := strings.Index(script, prefix)
	if start < 0 {
		t.Fatalf("generated scan has no bd query: %q", script)
	}
	tail := script[start+len(prefix):]
	end := strings.Index(tail, " --limit=0")
	if end < 0 {
		t.Fatalf("generated scan has no explicit query limit: %q", script)
	}
	const want = `'ephemeral=true AND status=open AND assignee=none'`
	if got := tail[:end]; got != want {
		t.Fatalf("bd query expression = %q, want %q", got, want)
	}
}
