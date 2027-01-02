package beadmeta

import (
	"slices"
	"strings"
	"testing"
)

// TestKnownMetadataKeysWellFormed asserts the declared vocabulary is internally
// consistent: every key is namespaced, non-empty, and unique. Identifier
// uniqueness is already guaranteed by the compiler (duplicate const names do not
// build); this covers the value side the compiler cannot see.
func TestKnownMetadataKeysWellFormed(t *testing.T) {
	if len(KnownMetadataKeys) == 0 {
		t.Fatal("KnownMetadataKeys is empty")
	}
	seen := make(map[string]struct{}, len(KnownMetadataKeys))
	for _, k := range KnownMetadataKeys {
		if k == "" {
			t.Error("KnownMetadataKeys contains an empty string")
			continue
		}
		if !strings.HasPrefix(k, Namespace) {
			t.Errorf("key %q does not start with namespace %q", k, Namespace)
		}
		if _, dup := seen[k]; dup {
			t.Errorf("key %q is declared more than once", k)
		}
		seen[k] = struct{}{}
	}
}

// TestKnownMetadataPrefixesWellFormed asserts every declared open-world prefix is
// namespaced and is a strict prefix (not a whole declared key).
func TestKnownMetadataPrefixesWellFormed(t *testing.T) {
	keys := make(map[string]struct{}, len(KnownMetadataKeys))
	for _, k := range KnownMetadataKeys {
		keys[k] = struct{}{}
	}
	for _, p := range KnownMetadataPrefixes {
		if !strings.HasPrefix(p, Namespace) {
			t.Errorf("prefix %q does not start with namespace %q", p, Namespace)
		}
		if _, isKey := keys[p]; isKey {
			t.Errorf("prefix %q is also declared as a whole key", p)
		}
	}
}

// TestPinnedValues guards the highest-churn keys against accidental value edits.
// These exact strings are part of the cross-module contract; renaming a value
// here without migrating call sites would silently break reads/writes, so they
// are pinned independently of the generator.
func TestPinnedValues(t *testing.T) {
	pinned := map[string]string{
		KindMetadataKey:              "gc.kind",
		RootBeadIDMetadataKey:        "gc.root_bead_id",
		StepRefMetadataKey:           "gc.step_ref",
		OutcomeMetadataKey:           "gc.outcome",
		RoutedToMetadataKey:          "gc.routed_to",
		ScopeRefMetadataKey:          "gc.scope_ref",
		AttemptMetadataKey:           "gc.attempt",
		ExecutionRoutedToMetadataKey: "gc.execution_routed_to",
		InstantiatingMetadataKey:     "gc.instantiating",
		FormulaVarPrefix:             "gc.var.",
		Namespace:                    "gc.",
		OptionMetadataPrefix:         "opt_",
		MoleculeFailedMetadataKey:    "molecule_failed",
		// The session-bead claim back-channel: `gc hook --claim` writes it and
		// `gc hook current` reads it back, so a value drift here would silently
		// break the only route a pool step has to its own bead id.
		CurrentClaimBeadIDMetadataKey: "current_claim_bead_id",
		// The verified launcher of a piece of work: the supervisor stamps it
		// and out-of-process credential resolvers read it by this exact name.
		InitiatorMetadataKey: "gc.initiator",
	}
	for got, want := range pinned {
		if got != want {
			t.Errorf("pinned value drift: got %q, want %q", got, want)
		}
	}
}

// TestHandoffBeadIDKeyDeclared: gc.handoff_bead_id is the optional successor
// pointer a gc.work_outcome=blocked close may stamp. It is read by `gc graph`
// and written by closers, so it belongs to the declared vocabulary rather than
// staying a pack-private literal.
func TestHandoffBeadIDKeyDeclared(t *testing.T) {
	const key = "gc.handoff_bead_id"
	for _, k := range KnownMetadataKeys {
		if k == key {
			return
		}
	}
	t.Errorf("%q is not in KnownMetadataKeys", key)
}

// TestInitiatorKeyIsKnown pins the server-owned initiator key into the
// declared vocabulary so the generic bead API's reservation and the drift guard
// both see it.
func TestInitiatorKeyIsKnown(t *testing.T) {
	for _, k := range KnownMetadataKeys {
		if k == InitiatorMetadataKey {
			return
		}
	}
	t.Fatalf("KnownMetadataKeys does not declare %q", InitiatorMetadataKey)
}

// TestHoldReleaseMetadataKey pins the per-attempt release key of a held retry
// control: one key for each attempt number, under a declared prefix, in a
// shape every bead-metadata write route accepts.
func TestHoldReleaseMetadataKey(t *testing.T) {
	if !slices.Contains(KnownMetadataPrefixes, HoldReleasePrefix) {
		t.Fatalf("KnownMetadataPrefixes does not declare %q", HoldReleasePrefix)
	}
	for attempt, want := range map[int]string{1: "gc.hold_release.1", 12: "gc.hold_release.12"} {
		got := HoldReleaseMetadataKey(attempt)
		if got != want {
			t.Errorf("HoldReleaseMetadataKey(%d) = %q, want %q", attempt, got, want)
		}
		if !ValidKey(got) {
			t.Errorf("HoldReleaseMetadataKey(%d) = %q, which bead-metadata writes refuse", attempt, got)
		}
	}
}

// TestValidLabel: a label is valid only when bd's CSV parse (pflag's string
// slice) reads it back unchanged as one field.
func TestValidLabel(t *testing.T) {
	for label, want := range map[string]bool{
		"gc:session":      true,
		"pool:hw/polecat": true,
		"a b":             true,
		"":                false, // pflag reads no label at all
		"note,gc:session": false,
		`"gc:session"`:    false,
		`a"b`:             false,
		"gc:session\n":    false,
		"\ngc:session":    false,
		"gc:session\r":    false,
		"gc:session\r\n":  false,
		"a\nb":            false,
	} {
		if got := ValidLabel(label); got != want {
			t.Errorf("ValidLabel(%q) = %v, want %v", label, got, want)
		}
	}
}
