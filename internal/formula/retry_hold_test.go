package formula

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// retryHoldFormula is a graph.v2 formula with one retry-managed step that opts
// into holding a hard-failed attempt for an operator, and one that does not.
const retryHoldFormula = `
formula = "retry-hold"
version = 2
contract = "graph.v2"

[[steps]]
id = "gate"
title = "Gate"

[steps.retry]
max_attempts = 2
on_hard_fail = "hold"

[[steps]]
id = "plain"
title = "Plain"
needs = ["gate"]

[steps.retry]
max_attempts = 2
`

func TestApplyRetriesStampsOnHardFail(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "retry-hold.toml"), []byte(retryHoldFormula), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}
	recipe, err := Compile(context.Background(), "retry-hold", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	control := recipe.StepByID("retry-hold.gate")
	if control == nil {
		t.Fatal("retry-hold.gate control step missing")
	}
	if got := control.Metadata["gc.kind"]; got != "retry" {
		t.Fatalf("gate gc.kind = %q, want retry", got)
	}
	if got := control.Metadata["gc.on_hard_fail"]; got != "hold" {
		t.Fatalf("gate control gc.on_hard_fail = %q, want hold", got)
	}
	attempt := recipe.StepByID("retry-hold.gate.attempt.1")
	if attempt == nil {
		t.Fatal("retry-hold.gate.attempt.1 missing")
	}
	if got, ok := attempt.Metadata["gc.on_hard_fail"]; ok {
		t.Fatalf("gate attempt carries gc.on_hard_fail = %q, want absent", got)
	}

	plain := recipe.StepByID("retry-hold.plain")
	if plain == nil {
		t.Fatal("retry-hold.plain control step missing")
	}
	if got, ok := plain.Metadata["gc.on_hard_fail"]; ok {
		t.Fatalf("plain control carries gc.on_hard_fail = %q, want absent", got)
	}
}

func TestValidateRetryOnHardFail(t *testing.T) {
	for _, tc := range []struct {
		value   string
		wantErr string
	}{
		{value: ""},
		{value: "fail"},
		{value: "hold"},
		{value: "pause", wantErr: `(gate).retry: unsupported on_hard_fail "pause" (want fail or hold)`},
	} {
		t.Run("value="+tc.value, func(t *testing.T) {
			f := &Formula{
				Formula: "mol-retry-hold",
				Type:    TypeWorkflow,
				Steps: []*Step{{
					ID:    "gate",
					Title: "Gate",
					Retry: &RetrySpec{MaxAttempts: 1, OnHardFail: tc.value},
				}},
			}
			err := f.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate(on_hard_fail=%q): %v", tc.value, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate(on_hard_fail=%q) error = %v, want it to contain %q", tc.value, err, tc.wantErr)
			}
		})
	}
}
