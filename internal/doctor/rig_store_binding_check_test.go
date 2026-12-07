package doctor

import (
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// TestRigStoreBindingCheckSkipsProxiedLocalRig: a bd-owned local proxied
// rig resolves to no SQL port, so the check must not try to dial it (it
// used to fail with `invalid dolt port ""` on every proxied city).
func TestRigStoreBindingCheckSkipsProxiedLocalRig(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "demo")
	buildProxiedLocalRig(t, cityDir, rigDir)

	r := NewRigStoreBindingCheck(cityDir, config.Rig{Name: "demo", Path: rigDir}, false).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
	}
	if r.Message != "not required (bd backend=dolt proxied-server)" {
		t.Errorf("message = %q, want the proxied-server skip", r.Message)
	}
}

func TestRigStoreCollapsed(t *testing.T) {
	tests := []struct {
		name     string
		live     int
		baseline int
		want     bool
	}{
		{name: "no baseline", live: 0, baseline: 0, want: false},
		{name: "empty store under small baseline", live: 0, baseline: 3, want: true},
		{name: "empty store under large baseline", live: 0, baseline: 3509, want: true},
		{name: "small baseline losing one is noise", live: 3, baseline: 4, want: false},
		{name: "just below floor ignores percentage", live: 1, baseline: rigStoreBindingMinBaselineIssues - 1, want: false},
		{name: "at floor below retention", live: 79, baseline: rigStoreBindingMinBaselineIssues, want: true},
		{name: "at floor at retention", live: 80, baseline: rigStoreBindingMinBaselineIssues, want: false},
		{name: "large baseline collapsed", live: 4, baseline: 3330, want: true},
		{name: "large baseline retained", live: 3000, baseline: 3330, want: false},
		{name: "growth past baseline", live: 4000, baseline: 3330, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rigStoreCollapsed(tt.live, tt.baseline); got != tt.want {
				t.Fatalf("rigStoreCollapsed(%d, %d) = %v, want %v", tt.live, tt.baseline, got, tt.want)
			}
		})
	}
}
