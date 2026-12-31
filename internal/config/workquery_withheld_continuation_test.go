package config

import (
	"strings"
	"testing"
)

// withheldContinuationAgents are the generated work queries' two shapes: a
// standard pool worker, and the legacy control dispatcher, whose tiers probe a
// second target.
func withheldContinuationAgents() map[string]Agent {
	return map[string]Agent{
		"standard": {Name: "worker", Dir: "rig"},
		"legacy":   {Name: "control-dispatcher", Dir: "rig"},
	}
}

// TestWithheldContinuationLeavesTheFirstReadUnchanged: the first read is the
// generated query as it was. It names neither continuation variable and keeps
// its fixed windows and its unbounded routed re-read.
func TestWithheldContinuationLeavesTheFirstReadUnchanged(t *testing.T) {
	for name, a := range withheldContinuationAgents() {
		for _, topo := range []QueryTopology{{}, {Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility104}}} {
			query := a.EffectiveWorkQueryFor(topo)
			for _, token := range []string{WorkQueryWithheldEnv, WorkQueryContinuationExtraEnv, "$(("} {
				if strings.Contains(query, token) {
					t.Fatalf("%s: the first read names %q:\n%s", name, token, query)
				}
			}
			// The assigned-ready read names its identity variable: $id, or the
			// legacy dispatcher's $cand.
			for _, want := range []string{"--assignee=\"$", "--json --limit=1)", "--limit=20", "--limit=0"} {
				if !strings.Contains(query, want) {
					t.Fatalf("%s: the first read lost %q", name, want)
				}
			}
		}
	}
}

// TestWithheldContinuationReadsNothingUnbounded: every claim tier's window is
// the tier's own grown by $GC_HOOK_CONTINUATION_EXTRA, and no ready read is
// unbounded: the routed tier's unbounded re-read is gone. (The bd-1.0.4 wisp
// snapshot, `bd query`, is the read the first pass makes too, of the wisp
// table rather than the ready queue.)
func TestWithheldContinuationReadsNothingUnbounded(t *testing.T) {
	for name, a := range withheldContinuationAgents() {
		for _, topo := range []QueryTopology{{WithheldContinuation: true}, {WithheldContinuation: true, Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility105}}} {
			query := a.EffectiveWorkQueryFor(topo)
			for _, read := range strings.Split(query, "bd ready ")[1:] {
				if end := strings.Index(read, ")"); end >= 0 && (strings.Contains(read[:end], "--limit=0") || strings.Contains(read[:end], "--limit 0")) {
					t.Fatalf("%s: the continuation has an unbounded ready read: bd ready %s", name, read[:end])
				}
			}
			assigned := `--limit=$((1 + ${` + WorkQueryContinuationExtraEnv + `:-0}))`
			window := `--limit=$((20 + ${` + WorkQueryContinuationExtraEnv + `:-0}))`
			if !strings.Contains(query, assigned) {
				t.Fatalf("%s: the assigned-ready tier's window does not grow: want %q", name, assigned)
			}
			// The graph-anchor, routed and migration tiers' bodies, each
			// written once whatever the number of targets probed.
			if n := strings.Count(query, window); n != 3 {
				t.Fatalf("%s: %d tiers grow a 20-row window, want 3 (graph anchor, routed, migration)", name, n)
			}
		}
	}
}

// TestWithheldContinuationDropsWithheldRowsBeforeEveryCut: in every tier a
// claim takes rows from, the withheld filter runs after the read and before the
// tier prints or cuts anything.
func TestWithheldContinuationDropsWithheldRowsBeforeEveryCut(t *testing.T) {
	topo := QueryTopology{WithheldContinuation: true, Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility104}}
	query := (&Agent{Name: "worker", Dir: "rig"}).EffectiveWorkQueryFor(topo)
	filter := `if [ -n "$` + WorkQueryWithheldEnv + `" ]`
	for _, tc := range []struct{ tier, read, cut string }{
		{"assigned ready", `bd ready --assignee="$id"`, `[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0`},
		{"graph anchor", `"gc.root_bead_id=$graph_anchor_id"`, `[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0`},
		{"routed", `gc_routed_window="$r"`, `gc_preferred_pool_demand=`},
		{"migration", `legacy_candidates=$(`, `r=$(printf "%s" "$legacy_candidates"`},
	} {
		at := strings.Index(query, tc.read)
		if at < 0 {
			t.Fatalf("%s: read %q not found", tc.tier, tc.read)
		}
		rest := query[at:]
		f, c := strings.Index(rest, filter), strings.Index(rest, tc.cut)
		if f < 0 || c < 0 || f > c {
			t.Fatalf("%s: the withheld filter (at %d) does not run before the cut (at %d)", tc.tier, f, c)
		}
	}
	// The bd-1.0.4 snapshots are filtered before their jq selections cut them.
	if n := strings.Count(query, `if [ -n "$`+WorkQueryWithheldEnv+`" ] && [ -n "$open_ephemeral" ]`); n != 2 {
		t.Fatalf("%d ephemeral snapshots filter withheld rows, want 2 (the assigned wisp probe and the routed legacy tier)", n)
	}
}

// TestWithheldContinuationKeepsTheTierOrder: the continuation probes the tiers
// in the first read's order, so a tier still takes precedence over every tier
// behind it once its withheld rows are dropped.
func TestWithheldContinuationKeepsTheTierOrder(t *testing.T) {
	order := func(query string) []int {
		var at []int
		for _, marker := range []string{`bd list --status in_progress --assignee="$id"`, `bd ready --assignee="$id"`, `probe_assigned_graph_anchor_ready "$1"; `, `probe_pool_demand "$1"; `} {
			at = append(at, strings.Index(query, marker))
		}
		return at
	}
	a := Agent{Name: "worker", Dir: "rig"}
	first, cont := order(a.EffectiveWorkQueryFor(QueryTopology{})), order(a.EffectiveWorkQueryFor(QueryTopology{WithheldContinuation: true}))
	for i := 1; i < len(cont); i++ {
		if cont[i-1] < 0 || cont[i] < 0 || cont[i-1] > cont[i] || (first[i-1] > first[i]) {
			t.Fatalf("tier order: first read %v, continuation %v; want in-progress, assigned ready, graph anchor, routed, in that order", first, cont)
		}
	}
}
