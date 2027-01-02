package config

import (
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// The default work query filters gc.exclude_claimants BEFORE it picks the head
// it serves, so an excluded bead at the front of a bounded read cannot starve
// the allowed work behind it. `gc hook --claim` enforces the same exclusion in
// Go on every tier (cmd/gc/cmd_hook_claim_exclude_claimants_test.go); these
// tests EXECUTE the generated shell against a fake bd to pin the query half.

const (
	excludeQueryPool     = "myrig/review"
	excludeQueryReviewer = "myrig/review.one"
	excludeQueryOther    = "myrig/review.two"
)

func excludeQueryRow(id, status, assignee, exclude string) string {
	md := `"gc.routed_to":"` + excludeQueryPool + `"`
	if exclude != "" {
		md += `,"` + beadmeta.ExcludeClaimantsMetadataKey + `":"` + exclude + `"`
	}
	return `{"id":"` + id + `","status":"` + status + `","assignee":"` + assignee + `","metadata":{` + md + `}}`
}

func excludeQueryAgent() Agent {
	return Agent{Name: "review", Dir: "myrig"}
}

// excludeQueryFakeBD serves window to the bounded routed read and full to an
// unbounded one; every other read is empty.
func excludeQueryFakeBD(window, full string) string {
	return `#!/bin/sh
case "$1" in
  ready)
    case "$*" in
      *"--assignee"*) printf '[]' ;;
      *"gc.run_target"*) printf '[]' ;;
      *"--limit 0"*|*"--limit=0"*) printf '%s' '` + full + `' ;;
      *"gc.routed_to=` + excludeQueryPool + `"*) printf '%s' '` + window + `' ;;
      *) printf '[]' ;;
    esac ;;
  *) printf '[]' ;;
esac
`
}

func TestEffectiveWorkQuerySkipsExcludedRoutedHead(t *testing.T) {
	requireJQ(t)
	rows := `[` + excludeQueryRow("recheck-1", "open", "", excludeQueryReviewer) + `,` +
		excludeQueryRow("fresh-2", "open", "", "") + `]`
	for _, key := range []string{"GC_ALIAS", "GC_AGENT", "GC_SESSION_ID"} {
		t.Run(key, func(t *testing.T) {
			out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
				"GC_SESSION_ORIGIN": "ephemeral",
				key:                 excludeQueryReviewer,
			}, excludeQueryFakeBD(rows, rows))
			ids := workQueryOutputIDOrder(t, strings.TrimSpace(out))
			if len(ids) != 1 || ids[0] != "fresh-2" {
				t.Fatalf("EffectiveWorkQuery() ids = %v, want [fresh-2]: recheck-1 excludes %s", ids, excludeQueryReviewer)
			}
		})
	}
}

func TestEffectiveWorkQueryServesExcludedBeadToEligibleClaimant(t *testing.T) {
	requireJQ(t)
	rows := `[` + excludeQueryRow("recheck-1", "open", "", excludeQueryReviewer) + `]`
	out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_ALIAS":          excludeQueryOther,
	}, excludeQueryFakeBD(rows, rows))
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "recheck-1" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [recheck-1] for an identity the bead does not exclude", ids)
	}
}

// A full bounded window of excluded rows widens to an unbounded read, so the
// allowed bead past the window is still found.
func TestEffectiveWorkQueryWidensPastAFullyExcludedWindow(t *testing.T) {
	requireJQ(t)
	excluded := make([]string, 0, 20)
	for i := range 20 {
		excluded = append(excluded, excludeQueryRow("recheck-"+strconv.Itoa(i), "open", "", excludeQueryReviewer))
	}
	window := `[` + strings.Join(excluded, ",") + `]`
	full := `[` + strings.Join(append(excluded, excludeQueryRow("fresh-21", "open", "", "")), ",") + `]`
	out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_ALIAS":          excludeQueryReviewer,
	}, excludeQueryFakeBD(window, full))
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "fresh-21" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [fresh-21] past a window of 20 excluded rows", ids)
	}
}

// A short window that filters to nothing is the whole answer: no widening read.
func TestEffectiveWorkQueryDoesNotWidenAShortExcludedWindow(t *testing.T) {
	requireJQ(t)
	window := `[` + excludeQueryRow("recheck-1", "open", "", excludeQueryReviewer) + `]`
	full := `[` + excludeQueryRow("unbounded-only", "open", "", "") + `]`
	out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_ALIAS":          excludeQueryReviewer,
	}, excludeQueryFakeBD(window, full))
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("EffectiveWorkQuery() = %q, want [] (a short window is complete; no widened read)", out)
	}
}

// An excluded in_progress assignment falls through to the session's other
// work instead of being served and refused on every tick.
func TestEffectiveWorkQueryInProgressTierFallsThroughWhenExcluded(t *testing.T) {
	requireJQ(t)
	bd := `#!/bin/sh
case "$1" in
  list) printf '%s' '[` + excludeQueryRow("held-1", "in_progress", "sess-1", excludeQueryReviewer) + `]' ;;
  show) printf '%s' '[{"id":"held-1","status":"in_progress","dependencies":[]}]' ;;
  ready)
    case "$*" in
      *"--assignee"*) printf '%s' '[` + excludeQueryRow("pinned-2", "open", "sess-1", "") + `]' ;;
      *) printf '[]' ;;
    esac ;;
  *) printf '[]' ;;
esac
`
	out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_SESSION_ID":     "sess-1",
		"GC_ALIAS":          excludeQueryReviewer,
	}, bd)
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "pinned-2" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [pinned-2] behind the excluded in_progress bead", ids)
	}
}

// An excluded ready assignment falls through to routed work.
func TestEffectiveWorkQueryAssignedReadyTierFallsThroughWhenExcluded(t *testing.T) {
	requireJQ(t)
	bd := `#!/bin/sh
case "$1" in
  ready)
    case "$*" in
      *"--assignee"*) printf '%s' '[` + excludeQueryRow("pinned-1", "open", "sess-1", excludeQueryReviewer) + `]' ;;
      *"gc.run_target"*) printf '[]' ;;
      *"gc.routed_to=` + excludeQueryPool + `"*) printf '%s' '[` + excludeQueryRow("fresh-2", "open", "", "") + `]' ;;
      *) printf '[]' ;;
    esac ;;
  *) printf '[]' ;;
esac
`
	out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_SESSION_ID":     "sess-1",
		"GC_ALIAS":          excludeQueryReviewer,
	}, bd)
	if ids := workQueryOutputIDOrder(t, strings.TrimSpace(out)); len(ids) != 1 || ids[0] != "fresh-2" {
		t.Fatalf("EffectiveWorkQuery() ids = %v, want [fresh-2] behind the excluded ready assignment", ids)
	}
}

// A routed read whose payload jq cannot parse fails the query before the
// exclusion filter sees it: the client-side metadata re-check
// (pushedReadFilter.clientFilterScript) refuses to serve output it cannot
// verify, rather than passing it through. The exclusion filter itself stays
// fail-open; it only ever sees a re-checked array on this tier.
func TestEffectiveWorkQueryRoutedTierFailsLoudOnUnparseableRows(t *testing.T) {
	requireJQ(t)
	const garbage = `not-json`
	agent := excludeQueryAgent()
	stdout, stderr, exit := runShellWithFakeBdCapture(t, agent.EffectiveWorkQuery(), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_ALIAS":          excludeQueryReviewer,
	}, excludeQueryFakeBD(garbage, garbage))
	if exit == 0 || !strings.Contains(stderr, "bd ready output is not valid JSON") {
		t.Fatalf("EffectiveWorkQuery() exit %d stdout %q stderr %q, want a loud parse failure", exit, stdout, stderr)
	}
}

// The reconciler's count-form runs with no session identity, so an excluded
// bead is still demand for its pool: some other seat can claim it.
func TestPoolDemandCountStillCountsExcludedBeads(t *testing.T) {
	requireJQ(t)
	rows := `[` + excludeQueryRow("recheck-1", "open", "", excludeQueryReviewer) + `]`
	a := excludeQueryAgent()
	out := runShellWithFakeBd(t, a.EffectivePoolDemandQuery(), map[string]string{
		"GC_ALIAS": excludeQueryReviewer,
	}, excludeQueryFakeBD(rows, rows))
	if strings.TrimSpace(out) != "1" {
		t.Fatalf("EffectivePoolDemandQuery() = %q, want 1: exclusion is a per-claimant filter, not a demand filter", out)
	}
}

// excludeQueryRawRow renders a routed work-query row whose stored
// gc.exclude_claimants is the raw JSON value exclude, under key, or a row
// without the key when exclude is empty.
func excludeQueryRawRow(id, key, exclude string) string {
	md := `"gc.routed_to":"` + excludeQueryPool + `"`
	if exclude != "" {
		md += `,"` + key + `":` + exclude
	}
	return `{"id":"` + id + `","status":"open","assignee":"","metadata":{` + md + `}}`
}

// excludeQueryEscapedKey spells gc.exclude_claimants with a JSON escape; jq
// decodes it to the same key.
var excludeQueryEscapedKey = strings.Replace(beadmeta.ExcludeClaimantsMetadataKey, ".", "\\"+"u002e", 1)

// A gc.exclude_claimants that is neither a JSON string nor null names no
// claimant as text, so it reads as beadmeta.ExcludeEveryClaimant, as the store
// read edges render it: the claim filter drops such a row for every identity,
// as it drops a string holding that member. A null names no one, and a missing
// key and named members behave as before.
func TestExcludeClaimantsJQClauseDropsRowsNoClaimantCanTake(t *testing.T) {
	requireJQ(t)
	key := beadmeta.ExcludeClaimantsMetadataKey
	for _, tc := range []struct {
		name    string
		key     string
		exclude string
		want    []string
	}{
		{name: "number", key: key, exclude: `42`, want: []string{"fresh-2"}},
		{name: "array", key: key, exclude: `["` + excludeQueryOther + `"]`, want: []string{"fresh-2"}},
		{name: "array names reviewer", key: key, exclude: `["` + excludeQueryReviewer + `"]`, want: []string{"fresh-2"}},
		{name: "boolean", key: key, exclude: `false`, want: []string{"fresh-2"}},
		{name: "object", key: key, exclude: `{}`, want: []string{"fresh-2"}},
		{name: "escaped key array", key: excludeQueryEscapedKey, exclude: `["` + excludeQueryReviewer + `"]`, want: []string{"fresh-2"}},
		{name: "every claimant", key: key, exclude: `"` + beadmeta.ExcludeEveryClaimant + `"`, want: []string{"fresh-2"}},
		{name: "every claimant among names", key: key, exclude: `"` + excludeQueryReviewer + ` , ` + beadmeta.ExcludeEveryClaimant + `"`, want: []string{"fresh-2"}},
		{name: "null names no one", key: key, exclude: `null`, want: []string{"head-1", "fresh-2"}},
		{name: "missing key", key: key, exclude: "", want: []string{"head-1", "fresh-2"}},
		{name: "string excludes claimant", key: key, exclude: `"` + excludeQueryOther + `"`, want: []string{"fresh-2"}},
		{name: "string names another", key: key, exclude: `"` + excludeQueryReviewer + `"`, want: []string{"head-1", "fresh-2"}},
		{name: "star inside a name", key: key, exclude: `"` + excludeQueryReviewer + `*"`, want: []string{"head-1", "fresh-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := `[` + excludeQueryRawRow("head-1", tc.key, tc.exclude) + `,` + excludeQueryRawRow("fresh-2", key, "") + `]`
			out := runEffectiveWorkQuery(t, excludeQueryAgent(), map[string]string{
				"GC_SESSION_ORIGIN": "ephemeral",
				"GC_ALIAS":          excludeQueryOther,
			}, excludeQueryFakeBD(rows, rows))
			ids := workQueryOutputIDOrder(t, strings.TrimSpace(out))
			if strings.Join(ids, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("EffectiveWorkQuery() ids = %v, want %v (head-1 %s = %s)",
					ids, tc.want, tc.key, tc.exclude)
			}
		})
	}
}

// The pool-demand count agrees with the claim filter about a bead no claimant
// can take: it is not demand, since no seat could be served it. A bead
// excluding named identities, and one whose stored value is null, still are.
func TestPoolDemandCountSkipsBeadsNoClaimantCanTake(t *testing.T) {
	requireJQ(t)
	key := beadmeta.ExcludeClaimantsMetadataKey
	rows := `[` +
		excludeQueryRawRow("array-1", key, `["`+excludeQueryReviewer+`"]`) + `,` +
		excludeQueryRawRow("every-2", key, `"`+beadmeta.ExcludeEveryClaimant+`"`) + `,` +
		excludeQueryRawRow("named-3", key, `"`+excludeQueryReviewer+`"`) + `,` +
		excludeQueryRawRow("null-4", key, `null`) + `,` +
		excludeQueryRawRow("plain-5", key, "") + `]`
	a := excludeQueryAgent()
	out := runShellWithFakeBd(t, a.EffectivePoolDemandQuery(), nil, excludeQueryFakeBD(rows, rows))
	if strings.TrimSpace(out) != "3" {
		t.Fatalf("EffectivePoolDemandQuery() = %q, want 3: named-3, null-4 and plain-5 are demand, array-1 and every-2 no seat can claim", out)
	}
}
