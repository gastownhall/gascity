//go:build unix

package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// firstBashBlock returns the contents of the first fenced bash block in a
// step description. Unlike singleBashBlock it does not require the block to
// be the only one: a work-formula step carries one block per instruction.
func firstBashBlock(t *testing.T, body string) string {
	t.Helper()
	const open = "```bash\n"
	start := strings.Index(body, open)
	if start < 0 {
		t.Fatalf("step has no fenced bash block:\n%s", body)
	}
	start += len(open)
	end := strings.Index(body[start:], "\n```")
	if end < 0 {
		t.Fatalf("step's first bash block is not closed:\n%s", body)
	}
	return body[start:start+end] + "\n"
}

// TestMolDoWorkFailsLoudlyWhenConvoyStatusFails pins #5715, AC-7: when the
// do-work step's convoy read fails — the timeout the deadline now guarantees,
// or any other non-zero exit — the step must fail naming `gc convoy status`,
// not mask the failure behind the member-count complaint. The unfixed block
// captures the read with no failure check, so an empty CONVOY_STATUS makes jq
// return nothing and the step blames "requires an input convoy with exactly
// one tracked member" while the real error scrolls past above, and the agent
// escalates a routing problem as a convoy-shape problem.
func TestMolDoWorkFailsLoudlyWhenConvoyStatusFails(t *testing.T) {
	requireJQ(t)
	step := formulaStep(t, readFormula(t, "mol-do-work.toml"), "do-work")
	block := strings.ReplaceAll(firstBashBlock(t, step), "{{convoy_id}}", "cv-1")

	script := filepath.Join(t.TempDir(), "read-assignment.sh")
	if err := os.WriteFile(script, []byte(block), 0o644); err != nil {
		t.Fatalf("write extracted block: %v", err)
	}

	binDir, logPath := fakeGCBin(t, `case "$1" in
convoy) echo 'gc convoy status: local store read timed out after 1m while opening store (route=fallback reason=controller-down)' >&2; exit 3 ;;
bd) exit 99 ;;
esac
exit 0
`)

	out, err := runPackScript(t, script, binDir, map[string]struct{}{}, nil)
	if err == nil {
		t.Fatalf("the read-assignment block must fail when gc convoy status fails, got exit 0:\n%s", out)
	}
	if !strings.Contains(out, "gc convoy status cv-1") {
		t.Errorf("the failure must name the failed `gc convoy status cv-1`:\n%s", out)
	}
	if !strings.Contains(out, "{{escalation_target}}") && !strings.Contains(out, "escalation") {
		t.Errorf("the failure must point at the escalation target when the read keeps failing:\n%s", out)
	}
	if strings.Contains(out, "exactly one tracked member") {
		t.Errorf("the wrong failure is blamed: the convoy status read failed, not the member count:\n%s", out)
	}
	calls := gcLog(t, logPath)
	if shows := callsWithPrefix(calls, "gc bd show "); len(shows) != 0 {
		t.Errorf("the block must not read a work bead after the failed convoy status:\n%s", strings.Join(calls, "\n"))
	}
}
