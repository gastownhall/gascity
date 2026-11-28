package beadmeta

import "testing"

// UnionExcludedClaimants is what every exclusion-stamping site composes
// through, so its exactness is the contract: dedupe across inputs, sort (the
// result is deterministic and re-slings are idempotent), trim members, drop
// empties, and "" when nothing survives.
func TestUnionExcludedClaimants(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		want   string
	}{
		{name: "no values", values: nil, want: ""},
		{name: "all empty", values: []string{"", "", ""}, want: ""},
		{name: "single value passes through", values: []string{"alice"}, want: "alice"},
		{name: "dedupes across inputs", values: []string{"alice,bob", "bob,carol", "alice"}, want: "alice,bob,carol"},
		{name: "sorts members deterministically", values: []string{"carol,alice,bob"}, want: "alice,bob,carol"},
		{name: "trims whitespace around members", values: []string{" alice , bob "}, want: "alice,bob"},
		{name: "drops empty members", values: []string{"alice,,bob,"}, want: "alice,bob"},
		{name: "empty input between values contributes nothing", values: []string{"alice", "", "bob"}, want: "alice,bob"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UnionExcludedClaimants(tc.values...); got != tc.want {
				t.Fatalf("UnionExcludedClaimants(%q) = %q, want %q", tc.values, got, tc.want)
			}
		})
	}
}
