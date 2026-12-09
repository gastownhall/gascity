package scripts_test

import (
	"maps"
	"slices"
	"testing"
)

// ciUnionRequiredChecks: the authoritative union of required contexts for a
// pull request into main, both from classic branch protection and from
// ruleset 14017226 (ci-speed-review-2026-11-20.md §3). Classic protection
// requires gascityRequiredChecks (bazel_multilane_test.go): Check, the four
// Analyze legs, CI / required, "bazel test (side-by-side)" and "BUILD files
// in sync". The ruleset requires the same list minus CI / required, plus the
// storeclass gate. The effective set a pull request must clear is the union:
// 9 contexts.
//
// Refresh by hand (there is no live-endpoint test: see the package doc of
// ci_pr_required_checks_test.go):
//
//	gh api repos/gastownhall/gascity/branches/main/protection \
//	  --jq '.required_status_checks.contexts'
//	gh api repos/gastownhall/gascity/rulesets/14017226 \
//	  --jq '.rules[] | select(.type == "required_status_checks") | .parameters.required_status_checks[].context'
//
// Union the two lists and update ciUnionRequiredChecks below. Then name the
// job that reports each new or renamed context in ciUnionRequiredProducers,
// and set gascityRequiredChecks to the classic list.
// TestCIUnionRequiredCheckListsAgree fails until ciUnionRequiredProducers
// names exactly the contexts of ciUnionRequiredChecks and every context of
// gascityRequiredChecks is among them. It cannot see a classic context left
// out of gascityRequiredChecks, so copy the classic list there in full.
// TestPRRequiredChecksAllReportOnEveryRelevantEvent fails for a context that
// no job posts on every run, before it can stall a real pull request the way
// #9114 did.
var ciUnionRequiredChecks = []string{
	"Check",
	"Analyze (actions)",
	"Analyze (go)",
	"Analyze (javascript-typescript)",
	"Analyze (python)",
	"CI / required",
	"bazel test (side-by-side)",
	"BUILD files in sync",
	"storeclass baseline and growth gate",
}

// ciUnionRequiredProducers: the job id that reports each context of
// ciUnionRequiredChecks, by its final (matrix-expanded) name. It is a
// cross-check against what the YAML actually names the producer, not the
// source of truth: TestPRRequiredChecksAllReportOnEveryRelevantEvent finds
// the producers by scanning the workflows, then compares.
var ciUnionRequiredProducers = map[string]string{
	// ci.yml
	"Check":         "check",
	"CI / required": "ci-required",
	// codeql.yml (one job, four matrix legs)
	"Analyze (actions)":               "analyze",
	"Analyze (go)":                    "analyze",
	"Analyze (javascript-typescript)": "analyze",
	"Analyze (python)":                "analyze",
	// bazel.yml
	"bazel test (side-by-side)": "gate",
	"BUILD files in sync":       "sync-check",
	// storeclass-baseline.yml
	"storeclass baseline and growth gate": "baseline",
}

// TestCIUnionRequiredCheckListsAgree: ciUnionRequiredProducers names a job
// for exactly the contexts of ciUnionRequiredChecks, and every check of the
// classic branch-protection list, gascityRequiredChecks, is in the union. A
// refresh that updates one list but not the others fails here.
func TestCIUnionRequiredCheckListsAgree(t *testing.T) {
	for _, name := range ciUnionRequiredChecks {
		if _, ok := ciUnionRequiredProducers[name]; !ok {
			t.Errorf("required check %q has no ciUnionRequiredProducers entry; add the job that reports it", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(ciUnionRequiredProducers)) {
		if !slices.Contains(ciUnionRequiredChecks, name) {
			t.Errorf("ciUnionRequiredProducers lists %q, which is not in ciUnionRequiredChecks; drop the entry", name)
		}
	}
	for _, name := range gascityRequiredChecks {
		if !slices.Contains(ciUnionRequiredChecks, name) {
			t.Errorf("classic required check %q (gascityRequiredChecks) is not in ciUnionRequiredChecks; refresh the union", name)
		}
	}
}
