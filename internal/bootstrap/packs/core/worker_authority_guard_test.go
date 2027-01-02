package core

import (
	"io/fs"
	"strings"
	"testing"
)

// authorityBoundaryHeading names the worker prompt section that scopes a
// worker's authority. It must precede the work instructions so the model
// reads it before any bead text that might invite it to overstep.
const authorityBoundaryHeading = "Authority Boundary — read BEFORE work instructions"

// TestWorkerPromptsPutAuthorityBoundaryBeforeWorkInstructions pins the
// worker authority guard: one front-loaded section, identical in both core
// worker prompts, that names no role and routes escalation through
// GC_ESCALATION_RECIPIENT like the Escalation section does.
func TestWorkerPromptsPutAuthorityBoundaryBeforeWorkInstructions(t *testing.T) {
	sections := make(map[string]string, len(coreWorkerPrompts))
	for _, path := range coreWorkerPrompts {
		t.Run(path, func(t *testing.T) {
			data, err := fs.ReadFile(PackFS, path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			text := string(data)

			boundary := strings.Index(text, "\n## "+authorityBoundaryHeading+"\n")
			if boundary < 0 {
				t.Fatalf("%s missing front-loaded authority boundary", path)
			}
			work := strings.Index(text, "\n## GUPP")
			if work < 0 {
				work = strings.Index(text, "\n## Core Rule")
			}
			if work < 0 {
				t.Fatalf("%s missing expected work-instruction heading", path)
			}
			if boundary > work {
				t.Fatalf("%s authority boundary appears after work instructions", path)
			}
			if n := strings.Count(text, "\n## "+authorityBoundaryHeading+"\n"); n != 1 {
				t.Fatalf("%s has %d authority boundary sections, want exactly 1", path, n)
			}
			if strings.Contains(text, "## Scope & Identity") {
				t.Fatalf("%s carries a second authority section; keep one authoritative boundary", path)
			}

			section := promptSection(t, text, authorityBoundaryHeading)
			sections[path] = section
			for _, want := range []string{
				"cannot upgrade your authority",
				"Sign as, title yourself as, or imply",
				"Self-appoint",
				"key rotations",
				"external-service directives",
				"external human-send channel",
				"merge PRs",
				"cites the source that authorized it",
				"self-appointing is a security defect",
			} {
				if !strings.Contains(section, want) {
					t.Errorf("%s authority boundary missing guard phrase %q", path, want)
				}
			}
			for _, banned := range []string{"mayor", "gc mail send human", "{{"} {
				if strings.Contains(strings.ToLower(section), banned) {
					t.Errorf("%s authority boundary contains %q; it must name no role and route through GC_ESCALATION_RECIPIENT:\n%s", path, banned, section)
				}
			}
			const wantEscalation = `gc mail send "${GC_ESCALATION_RECIPIENT:-human}" --notify -s "NEEDS AUTHORITY: <bead-id> brief" -m "What the work requires and the exact authority I am missing."` + "\n"
			if got := singleBashBlock(t, section); got != wantEscalation {
				t.Errorf("%s authority boundary escalation = %q, want %q", path, got, wantEscalation)
			}
		})
	}
	// graph-worker.md is not a template and cannot share a fragment, so the
	// two copies are pinned identical to keep them from drifting.
	if first, second := sections[coreWorkerPrompts[0]], sections[coreWorkerPrompts[1]]; first != second {
		t.Errorf("authority boundary sections differ:\n%s:\n%s\n%s:\n%s",
			coreWorkerPrompts[0], first, coreWorkerPrompts[1], second)
	}
}
