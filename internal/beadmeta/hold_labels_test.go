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

// TestDispatchHold pins the single hold predicate callers use when they need
// to NAME the hold (not just detect one): the canonical value is returned even
// for case/whitespace-folded input, and agreement with HasDispatchHold can
// never drift because HasDispatchHold answers through this function.
func TestDispatchHold(t *testing.T) {
	cases := []struct {
		name   string
		labels []string
		want   string
	}{
		{"nil", nil, ""},
		{"unrelated", []string{"mysql-cutover", "needs-mayor", "mpr-human-hold"}, ""},
		{"other hold value", []string{"hold:polecat"}, ""},
		{"human is not a hold", []string{HumanLabel}, ""},
		{"hold external", []string{"x", HoldExternalLabel}, HoldExternalLabel},
		{"hold mayor", []string{HoldMayorLabel}, HoldMayorLabel},
		{"case and space folded to canonical", []string{"  Hold:External "}, HoldExternalLabel},
		{"first held label wins", []string{"hold:external", "hold:mayor"}, HoldExternalLabel},
	}
	for _, tc := range cases {
		if got := DispatchHold(tc.labels); got != tc.want {
			t.Errorf("%s: DispatchHold(%q) = %q, want %q", tc.name, tc.labels, got, tc.want)
		}
		if held := HasDispatchHold(tc.labels); held != (tc.want != "") {
			t.Errorf("%s: HasDispatchHold(%q) = %v, want %v (must agree with DispatchHold)", tc.name, tc.labels, held, tc.want != "")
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
