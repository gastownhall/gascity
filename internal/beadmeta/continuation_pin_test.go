package beadmeta

import "testing"

func TestIsContinuationPinned(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta map[string]string
		want bool
	}{
		{"nil", nil, false},
		{"empty", map[string]string{}, false},
		{"declared pin", map[string]string{ContinuationGroupMetadataKey: "main", SessionAffinityMetadataKey: "require"}, true},
		{"padded values", map[string]string{ContinuationGroupMetadataKey: "  main ", SessionAffinityMetadataKey: " require\n"}, true},
		{"no group", map[string]string{SessionAffinityMetadataKey: "require"}, false},
		{"blank group", map[string]string{ContinuationGroupMetadataKey: "  ", SessionAffinityMetadataKey: "require"}, false},
		{"no affinity", map[string]string{ContinuationGroupMetadataKey: "main"}, false},
		{"other affinity", map[string]string{ContinuationGroupMetadataKey: "main", SessionAffinityMetadataKey: "prefer"}, false},
		{"shared-drain group", map[string]string{ContinuationGroupMetadataKey: "drain:gc-7", SessionAffinityMetadataKey: "require"}, false},
		{"padded shared-drain group", map[string]string{ContinuationGroupMetadataKey: " drain:gc-7:x", SessionAffinityMetadataKey: "require"}, false},
		{"drain-like but not the prefix", map[string]string{ContinuationGroupMetadataKey: "drainage", SessionAffinityMetadataKey: "require"}, true},
		{"ancestry and kind alone", map[string]string{RootBeadIDMetadataKey: "gc-root", KindMetadataKey: "task", StepRefMetadataKey: "mol.self-review"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsContinuationPinned(tc.meta); got != tc.want {
				t.Fatalf("IsContinuationPinned(%v) = %t, want %t", tc.meta, got, tc.want)
			}
		})
	}
}
