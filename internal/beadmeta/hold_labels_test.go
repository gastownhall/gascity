package beadmeta

import "testing"

// TestDispatchHoldLabelsMatchCanonicalHoldValues pins beadmeta as the single
// named home for the two canonical hold values documented in
// engdocs/contributors/hold-label-conventions.md (hold:mayor, hold:external)
// so internal/config and cmd/gc can share one definition instead of each
// re-spelling the label strings (ga-x9kptu / ga-5736js).
func TestDispatchHoldLabelsMatchCanonicalHoldValues(t *testing.T) {
	if HoldMayorLabel != "hold:mayor" {
		t.Fatalf("HoldMayorLabel = %q, want %q", HoldMayorLabel, "hold:mayor")
	}
	if HoldExternalLabel != "hold:external" {
		t.Fatalf("HoldExternalLabel = %q, want %q", HoldExternalLabel, "hold:external")
	}
	want := []string{HoldMayorLabel, HoldExternalLabel}
	if len(DispatchHoldLabels) != len(want) {
		t.Fatalf("DispatchHoldLabels = %#v, want %#v", DispatchHoldLabels, want)
	}
	for i, v := range want {
		if DispatchHoldLabels[i] != v {
			t.Fatalf("DispatchHoldLabels[%d] = %q, want %q", i, DispatchHoldLabels[i], v)
		}
	}
}

func TestHasDecisionLabel(t *testing.T) {
	cases := []struct {
		name   string
		labels []string
		want   bool
	}{
		{"nil", nil, false},
		{"unrelated", []string{"needs-mayor", "needs-decision-adjacent", "mpr-human-hold"}, false},
		{"bare", []string{"lane:show", DecisionLabel}, true},
		{"question variant", []string{"lane:show", "needs-decision:pick-a-machine"}, true},
		{"space trimmed", []string{"  needs-decision "}, true},
		{"case folded", []string{"Needs-Decision:PICK"}, true},
		{"dispatch hold is not a decision", DispatchHoldLabels, false},
		{"empty suffix is not a prefix match", []string{"needs-decision-"}, false},
	}
	for _, tc := range cases {
		if got := HasDecisionLabel(tc.labels); got != tc.want {
			t.Errorf("%s: HasDecisionLabel(%q) = %v, want %v", tc.name, tc.labels, got, tc.want)
		}
	}
}

func TestHasServeExcludeLabel(t *testing.T) {
	cases := []struct {
		name   string
		labels []string
		want   bool
	}{
		{"nil", nil, false},
		{"ordinary lane work", []string{"lane:show", "route:pi"}, false},
		{"hold mayor", []string{HoldMayorLabel}, true},
		{"hold external folded", []string{"  Hold:External "}, true},
		{"decision", []string{DecisionLabel}, true},
		{"decision question", []string{"needs-decision:pick"}, true},
		{"human is not serve-excluded here", []string{HumanLabel}, false},
	}
	for _, tc := range cases {
		if got := HasServeExcludeLabel(tc.labels); got != tc.want {
			t.Errorf("%s: HasServeExcludeLabel(%q) = %v, want %v", tc.name, tc.labels, got, tc.want)
		}
	}
}

func TestHasDispatchHold(t *testing.T) {
	cases := []struct {
		name   string
		labels []string
		want   bool
	}{
		{"nil", nil, false},
		{"unrelated", []string{"mysql-cutover", "needs-mayor", "mpr-human-hold"}, false},
		{"other hold value", []string{"hold:polecat"}, false},
		{"hold external", []string{"x", HoldExternalLabel}, true},
		{"hold mayor", []string{HoldMayorLabel}, true},
		{"case and space folded", []string{"  Hold:External "}, true},
	}
	for _, tc := range cases {
		if got := HasDispatchHold(tc.labels); got != tc.want {
			t.Errorf("%s: HasDispatchHold(%q) = %v, want %v", tc.name, tc.labels, got, tc.want)
		}
	}
}

func TestHasHumanLabel(t *testing.T) {
	cases := []struct {
		name   string
		labels []string
		want   bool
	}{
		{"nil", nil, false},
		{"unrelated", []string{"needs-mayor", "mpr-human-hold", "human-hold"}, false},
		{"dispatch hold is not human", []string{HoldMayorLabel, HoldExternalLabel}, false},
		{"human", []string{"x", HumanLabel}, true},
		{"space trimmed", []string{"  human "}, true},
		{"case kept, as bd's --exclude-label keeps it", []string{"Human"}, false},
	}
	for _, tc := range cases {
		if got := HasHumanLabel(tc.labels); got != tc.want {
			t.Errorf("%s: HasHumanLabel(%q) = %v, want %v", tc.name, tc.labels, got, tc.want)
		}
	}
}
