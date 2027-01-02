package agent

import (
	"testing"
)

func TestSanitizeQualifiedNameForSession(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain", input: "mayor", want: "mayor"},
		{name: "rig scoped", input: "repo/polecat", want: "repo--polecat"},
		{name: "imported city scoped", input: "wendy.wendy", want: "wendy__wendy"},
		{name: "imported rig scoped", input: "repo/wendy.wendy", want: "repo--wendy__wendy"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeQualifiedNameForSession(tt.input); got != tt.want {
				t.Fatalf("SanitizeQualifiedNameForSession(%q) = %q, want %q", tt.input, got, tt.want)
			}
			if got := SessionNameFor("city", tt.input, ""); got != tt.want {
				t.Fatalf("SessionNameFor(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestUnsanitizeQualifiedNameFromSession(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "mayor", want: "mayor"},
		{input: "repo--polecat", want: "repo/polecat"},
		{input: "wendy__wendy", want: "wendy.wendy"},
		{input: "repo--wendy__wendy", want: "repo/wendy.wendy"},
	}

	for _, tt := range tests {
		if got := UnsanitizeQualifiedNameFromSession(tt.input); got != tt.want {
			t.Fatalf("UnsanitizeQualifiedNameFromSession(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestRouteIdentitiesEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "identical canonical", a: "repo/polecat", b: "repo/polecat", want: true},
		{name: "canonical vs dash-encoded", a: "repo/polecat", b: "repo--polecat", want: true},
		{name: "canonical vs dot-encoded", a: "wendy.wendy", b: "wendy__wendy", want: true},
		{name: "different agents", a: "repo/polecat", b: "repo/reviewer", want: false},
		{name: "empty vs non-empty", a: "", b: "repo/polecat", want: false},
		{name: "case-differing spellings are distinct agents", a: "repo/Polecat", b: "repo/polecat", want: false},
		{name: "legacy bound-template spelling is not collapsed", a: "repo/wendy.polecat", b: "repo/polecat", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RouteIdentitiesEqual(tt.a, tt.b); got != tt.want {
				t.Errorf("RouteIdentitiesEqual(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
			if got := RouteIdentitiesEqual(tt.b, tt.a); got != tt.want {
				t.Errorf("RouteIdentitiesEqual(%q, %q) = %v, want %v (reversed)", tt.b, tt.a, got, tt.want)
			}
		})
	}
}

func TestQualifiedNameRoundTripIsBestEffort(t *testing.T) {
	// A name segment may legally contain "--" (validAgentName permits repeated
	// hyphens), so encode/decode is not a bijection. See
	// docs/reference/specs/identity-separator-contract-v1.md §2.
	const raw = "rig/builder--1"
	encoded := SanitizeQualifiedNameForSession(raw)
	if encoded != "rig--builder--1" {
		t.Fatalf("encode = %q, want %q", encoded, "rig--builder--1")
	}
	if got := UnsanitizeQualifiedNameFromSession(encoded); got != "rig/builder/1" {
		t.Fatalf("decode = %q, want %q (documented best-effort collision)", got, "rig/builder/1")
	}
}
