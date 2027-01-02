package beadmeta

import "testing"

func TestScopeBodyAwaitingVerdict(t *testing.T) {
	body := func(outcome string) map[string]string {
		return map[string]string{
			KindMetadataKey:      KindScope,
			ScopeRoleMetadataKey: ScopeRoleBody,
			OutcomeMetadataKey:   outcome,
		}
	}
	tests := []struct {
		name     string
		metadata map[string]string
		want     bool
	}{
		{"scope body with no outcome", map[string]string{KindMetadataKey: KindScope, ScopeRoleMetadataKey: ScopeRoleBody}, true},
		{"scope body with empty outcome", body(""), true},
		{"scope body with whitespace-only outcome", body("  \t"), true},
		{"scope body passed", body(OutcomePass), false},
		{"scope body failed", body(OutcomeFail), false},
		{"scope body skipped", body(OutcomeSkipped), false},
		{"scope body canceled", body(OutcomeCanceled), false},
		{"scope body with unrecognized outcome", body("passed"), false},
		{"scope body with work outcome but no outcome", map[string]string{KindMetadataKey: KindScope, ScopeRoleMetadataKey: ScopeRoleBody, WorkOutcomeMetadataKey: WorkOutcomeShipped}, true},
		{"scope kind with another role", map[string]string{KindMetadataKey: KindScope, ScopeRoleMetadataKey: ScopeRoleMember}, false},
		{"body role with another kind", map[string]string{KindMetadataKey: KindCleanup, ScopeRoleMetadataKey: ScopeRoleBody}, false},
		{"plain bead", map[string]string{}, false},
		{"nil metadata", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ScopeBodyAwaitingVerdict(tt.metadata); got != tt.want {
				t.Fatalf("ScopeBodyAwaitingVerdict(%v) = %v, want %v", tt.metadata, got, tt.want)
			}
		})
	}
}
