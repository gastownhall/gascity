package herdr

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// A Claude composer keeps whatever a human typed or recalled from history, and
// a nudge typed into it is appended to that input and submitted with it. Before
// a nudge reaches a pane marked as Claude, delivery sends a fixed kill-key
// sweep: ctrl+u deletes to the start of the cursor's row and ctrl+k to its end,
// so the pair clears a row wherever the cursor sits and each pair also joins
// one adjacent row.
//
// The sweep clears up to about claudeClearPairs/2 wrapped rows of pending
// input. It does not check that the input is empty: a longer draft can stay and
// be submitted with the nudge. A person's half-typed draft is discarded.

// claudeClearPairs is the number of ctrl+u, ctrl+k pairs in one sweep. The whole
// sweep is one send-keys call, and herdr's key tokenizer reads a run of 64 or
// more control bytes as pasted text rather than key events, so 2*pairs must stay
// under 64.
const claudeClearPairs = 16

// claudeClearKeys is the sweep as herdr spells keys.
func claudeClearKeys() []string {
	keys := make([]string, 0, 2*claudeClearPairs)
	for i := 0; i < claudeClearPairs; i++ {
		keys = append(keys, "ctrl+u", "ctrl+k")
	}
	return keys
}

// isClaudePane reports whether the session's sidecar marks it as a Claude
// agent. A marker that cannot be read means not Claude, as in claudeSafeNudge.
func (p *Provider) isClaudePane(name string) bool {
	kind, err := p.GetMeta(name, metaAgentKind)
	if err != nil {
		fmt.Fprintf(os.Stderr, "herdr: reading the agent kind of %q failed, so its nudge goes without a composer clear: %v\n", name, err) //nolint:errcheck // best-effort diagnostic
	}
	return kind == claudeKind
}

// clearClaudeComposer refuses a pane herdr reports as blocked, then sends the
// sweep. Both failures are returned before anything is typed, so a failed
// sweep never submits. A pane herdr has no agent for passes the gate.
func (p *Provider) clearClaudeComposer(ctx context.Context, paneID string) error {
	info, _, err := p.c.getAgent(ctx, paneID)
	if err != nil {
		return fmt.Errorf("%w: reading the agent state of pane %s: %w", runtime.ErrNudgeNotSent, paneID, err)
	}
	if normalizeAgentState(info.AgentStatus) == agentStateBlocked {
		return fmt.Errorf("%w: pane %s is waiting on a prompt of its own", runtime.ErrAgentBlocked, paneID)
	}
	if err := p.c.sendKeys(ctx, paneID, claudeClearKeys()...); err != nil {
		return fmt.Errorf("%w: clearing the composer of pane %s: %w", runtime.ErrNudgeNotSent, paneID, err)
	}
	time.Sleep(p.c.settleDelay)
	return nil
}

// deliverNudgeClearing delivers text to the pane, first clearing the composer when the
// session is a Claude agent.
func (p *Provider) deliverNudgeClearing(ctx context.Context, name, paneID, text string) error {
	if p.isClaudePane(name) {
		if err := p.clearClaudeComposer(ctx, paneID); err != nil {
			return err
		}
	}
	return p.c.deliverNudge(ctx, paneID, text)
}
