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

// TestDispatchHold pins DispatchHold to the canonical hold set: it names the
// canonical value a label matches (trimmed, case-insensitive, as
// HasDispatchHold compares) and agrees with HasDispatchHold on every input,
// while non-canonical holds, the human label and pack metadata words acquire
// no dispatch-hold meaning.
func TestDispatchHold(t *testing.T) {
	cases := []struct {
		name      string
		labels    []string
		want      string
		wantLabel string
	}{
		{"nil", nil, "", ""},
		{"unrelated", []string{"mysql-cutover", "needs-mayor"}, "", ""},
		{"non-canonical hold", []string{"hold:review"}, "", ""},
		{"human is not a dispatch hold", []string{HumanLabel}, "", ""},
		{"pack metadata words are not labels", []string{"halt_reason", "branch_ready", "auto_push"}, "", ""},
		{"hold mayor", []string{HoldMayorLabel}, HoldMayorLabel, HoldMayorLabel},
		{"hold external after others", []string{"x", HoldExternalLabel}, HoldExternalLabel, HoldExternalLabel},
		{"case and space folded to canonical", []string{"  Hold:External "}, HoldExternalLabel, "  Hold:External "},
		{"first canonical match wins", []string{"HOLD:MAYOR", HoldExternalLabel}, HoldMayorLabel, "HOLD:MAYOR"},
	}
	for _, tc := range cases {
		got := DispatchHold(tc.labels)
		if got != tc.want {
			t.Errorf("%s: DispatchHold(%q) = %q, want %q", tc.name, tc.labels, got, tc.want)
		}
		if has := HasDispatchHold(tc.labels); has != (got != "") {
			t.Errorf("%s: HasDispatchHold(%q) = %v disagrees with DispatchHold = %q", tc.name, tc.labels, has, got)
		}
		// DispatchHoldLabel names the same hold and the label as spelled,
		// which is what removing the hold takes.
		label, hold := DispatchHoldLabel(tc.labels)
		if hold != tc.want || label != tc.wantLabel {
			t.Errorf("%s: DispatchHoldLabel(%q) = (%q, %q), want (%q, %q)", tc.name, tc.labels, label, hold, tc.wantLabel, tc.want)
		}
	}
}
