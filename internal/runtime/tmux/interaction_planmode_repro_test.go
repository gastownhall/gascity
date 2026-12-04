package tmux

import (
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// planModeApprovalPane is the bottom of a Claude Code pane after ExitPlanMode:
// the plan-approval menu owns the input, so a typed Enter picks the
// highlighted option.
const planModeApprovalPane = `⏺ I have a plan for this change.

────────────────────────────────────────────────────────────────────────────────
 Ready to code?

 Here is Claude's plan:
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 Plan: write the date

 1. Write the current date to date.txt
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌

 Would you like to proceed?

 ❯ 1. Yes, and auto-accept edits
   2. Yes, manually approve edits
   3. No, keep planning

 ctrl-g to edit in Vim · ~/.claude/plans/write-the-date.md
`

// TestPending_ReportsPlanModeApprovalMenu: issue #7116 expects the plan-mode
// approval menu to be a pending interaction carrying its option labels, and
// a nudge to refuse to type into it, as for a permission prompt.
func TestPending_ReportsPlanModeApprovalMenu(t *testing.T) {
	fe := &fakeExecutor{agentPane: true, out: planModeApprovalPane}
	provider := &Provider{tm: &Tmux{exec: fe}}
	pending, err := provider.Pending("s")
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if pending == nil {
		t.Fatal("Pending = nil while the plan-mode approval menu is up, want a pending interaction")
	}
	if len(pending.Options) != 3 || pending.Options[2] != "No, keep planning" {
		t.Fatalf("Options = %q, want the three plan-mode menu labels", pending.Options)
	}
	if err := provider.NudgeNow("s", runtime.TextContent("hello?")); !errors.Is(err, runtime.ErrPendingInteraction) {
		t.Fatalf("NudgeNow error = %v, want runtime.ErrPendingInteraction", err)
	}
}
