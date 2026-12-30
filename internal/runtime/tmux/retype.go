package tmux

import (
	"context"
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// A retype (runtime.FencedNudge.Retype) types text whose first typing was not
// recorded, often because something other than the input box had the pane's
// input. So it sends no key unless Claude's framed input box is on screen, and
// the box is the last thing it looks for before the text.

// retypeNow is nudgeNow for a retype: it sends nothing, and reports
// runtime.ErrNudgeNotSent, unless the input box is on screen.
func (p *Provider) retypeNow(ctx context.Context, name string, content []runtime.ContentBlock) error {
	target, err := p.tm.agentInputTarget(name)
	if err != nil {
		return fmt.Errorf("%w: finding session %q's input pane: %w", runtime.ErrNudgeNotSent, name, err)
	}
	if err := p.tm.requireInputBox(name, target); err != nil {
		return err
	}
	return p.nudgeNow(runtime.WithNudgeRetype(ctx), name, content)
}

// requireInputBox returns an error wrapping runtime.ErrNudgeNotSent unless
// target shows Claude's framed input box. No other family's box can be read.
func (t *Tmux) requireInputBox(session, target string) error {
	if !t.isClaudeTarget(target) {
		return fmt.Errorf("%w: session %q: no input box reader for its provider", runtime.ErrNudgeNotSent, session)
	}
	_, framed, err := t.readInput(target)
	if err != nil {
		return fmt.Errorf("%w: session %q: reading its input box: %w", runtime.ErrNudgeNotSent, session, err)
	}
	if !framed {
		return fmt.Errorf("%w: session %q: its input box is not on screen", runtime.ErrNudgeNotSent, session)
	}
	return nil
}

// retypeGate wraps a nudge's send and look for a retype: until the text is
// sent, a look also needs the input box, read after look. Once the text is
// sent the looks are the usual ones, since a refusal there can no longer say
// that nothing was typed.
func (t *Tmux) retypeGate(
	session string,
	send func(context.Context, string, string, time.Duration) error,
	look func(string) error,
) (func(context.Context, string, string, time.Duration) error, func(string) error) {
	typed := false
	return func(ctx context.Context, target, text string, timeout time.Duration) error {
			typed = true
			return send(ctx, target, text, timeout)
		}, func(target string) error {
			if err := look(target); err != nil || typed {
				return err
			}
			return t.requireInputBox(session, target)
		}
}
