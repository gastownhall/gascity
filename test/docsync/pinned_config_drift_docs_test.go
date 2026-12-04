package docsync

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPinnedConfigDriftIsDocumented guards the operator-facing account of a
// pinned session's config drift: `gc session pin --help` (rendered into
// docs/reference/cli.md), the session.config_drift_deferred event doc and the
// drift_deferral_escalate_after config doc each say that the reconciler never
// restarts a pinned session for config drift, that the hold is signaled once
// and escalated once while the session is detached, and how to apply the
// change, gc handoff only in mode "always".
func TestPinnedConfigDriftIsDocumented(t *testing.T) {
	for _, tc := range []struct {
		name, path, from, to string
	}{
		{name: "gc session pin help", path: "docs/reference/cli.md", from: "## gc session pin\n", to: "\n## "},
		{name: "session.config_drift_deferred event doc", path: "internal/events/events.go", from: "// SessionConfigDriftDeferred fires", to: "SessionConfigDriftDeferred ="},
		{name: "drift_deferral_escalate_after config doc", path: "docs/reference/config.md", from: "| `drift_deferral_escalate_after` |", to: "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(repoRoot(), tc.path))
			if err != nil {
				t.Fatalf("reading %s: %v", tc.path, err)
			}
			text := string(data)
			start := strings.Index(text, tc.from)
			if start < 0 {
				t.Fatalf("%s has no %q", tc.path, tc.from)
			}
			section := text[start+len(tc.from):]
			if end := strings.Index(section, tc.to); end >= 0 {
				section = section[:end]
			}
			prose := strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(section, "//", " ")), " "))
			for _, want := range []string{"pinned", "never restart", "once", "escalat", "detached", "gc session reset", "gc runtime request-restart", `gc handoff, in mode "always"`, "gc session unpin"} {
				if !strings.Contains(prose, want) {
					t.Errorf("%s (%s) does not say %q about a pinned session's config drift:\n%s", tc.name, tc.path, want, prose)
				}
			}
		})
	}
}
