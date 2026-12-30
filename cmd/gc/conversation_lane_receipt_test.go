package main

// The conversation lane's delivery receipt: a typed message closes only when
// the transcript of the conversation it was typed into records it as user
// input, and it is typed again only when that is safe.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sessionlog"
	"github.com/gastownhall/gascity/internal/worker"
)

const receiptKey = "5b1c0d2e-0000-4000-8000-0000000000aa"

var receiptSlugRe = regexp.MustCompile(`[^A-Za-z0-9]`)

// receiptLaneFixture is a turn lane fixture whose session is a local Claude
// conversation with a transcript on disk. paste is what the provider does
// with each typing; nil swallows it.
type receiptLaneFixture struct {
	*turnLaneFixture
	path  string
	paste func(typing int, text string)
	typed int
}

func newReceiptLaneFixture(t *testing.T, opts ...laneFixtureOpt) *receiptLaneFixture {
	t.Helper()
	root, work := t.TempDir(), t.TempDir()
	claude := func(meta map[string]string) {
		meta["provider"] = "claude"
		meta["session_key"] = receiptKey
		meta["work_dir"] = work
	}
	f := &receiptLaneFixture{turnLaneFixture: newTurnLaneFixture(t, runtime.ProfileTmux, append([]laneFixtureOpt{claude}, opts...)...)}
	f.cfg.Daemon.ObservePaths = []string{root}
	dir := filepath.Join(root, receiptSlugRe.ReplaceAllString(work, "-"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("creating the project dir: %v", err)
	}
	f.path = filepath.Join(dir, receiptKey+".jsonl")
	old := laneT0.Add(-time.Hour)
	f.append(t, userRow("u0", old, "an earlier question"), replyRow("a0", old.Add(time.Second)))
	f.turns.onTook = func(text string) {
		f.typed++
		if f.paste != nil {
			f.paste(f.typed, text)
		}
	}
	return f
}

// at is the fixture's time: its lane clock plus the virtual time its waits
// slept.
func (f *receiptLaneFixture) at() time.Time { return f.clk.Now().Add(f.waited()) }

func (f *receiptLaneFixture) append(t *testing.T, rows ...map[string]any) {
	t.Helper()
	file, err := os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("opening the transcript: %v", err)
	}
	defer file.Close() //nolint:errcheck // checked by the writes
	for _, row := range rows {
		row["sessionId"], row["isSidechain"] = receiptKey, false
		line, err := json.Marshal(row)
		if err != nil {
			t.Fatalf("encoding a transcript row: %v", err)
		}
		if _, err := file.Write(append(line, '\n')); err != nil {
			t.Fatalf("writing the transcript: %v", err)
		}
	}
}

func rowStamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func userRow(id string, at time.Time, text string) map[string]any {
	return map[string]any{
		"type": "user", "uuid": id, "timestamp": rowStamp(at),
		"message": map[string]any{"role": "user", "content": text},
	}
}

func replyRow(id string, at time.Time) map[string]any {
	return map[string]any{
		"type": "assistant", "uuid": id, "timestamp": rowStamp(at),
		"message": map[string]any{"role": "assistant", "stop_reason": "end_turn", "content": []any{map[string]any{"type": "text", "text": "a reply"}}},
	}
}

func toolCallRow(id string, at time.Time) map[string]any {
	return map[string]any{
		"type": "assistant", "uuid": id, "timestamp": rowStamp(at),
		"message": map[string]any{"role": "assistant", "stop_reason": "tool_use", "content": []any{map[string]any{"type": "tool_use", "id": "toolu_" + id, "name": "Bash", "input": map[string]any{"command": "true"}}}},
	}
}

func queuedCommandRow(id string, at time.Time, text string) map[string]any {
	return map[string]any{
		"type": "attachment", "uuid": id, "timestamp": rowStamp(at),
		"attachment": map[string]any{"type": "queued_command", "prompt": text},
	}
}

func (f *receiptLaneFixture) pass(t *testing.T, l *opjournal.ConversationLane, st *opjournal.Store) opjournal.PassResult {
	t.Helper()
	e, v := f.exec(t, st)
	e.now = f.at
	res, err := l.Pass(context.Background(), v, e)
	if err != nil {
		t.Fatalf("Pass: %v", err)
	}
	return res
}

// passAfter passes d later.
func (f *receiptLaneFixture) passAfter(t *testing.T, d time.Duration, l *opjournal.ConversationLane, st *opjournal.Store) {
	t.Helper()
	f.clk.Advance(d)
	f.pass(t, l, st)
}

// wantWaiting requires id to be open and maybe delivered, with no failure
// counted.
func (f *receiptLaneFixture) wantWaiting(t *testing.T, st *opjournal.Store, id string) opjournal.Op {
	t.Helper()
	op := f.get(t, st, id)
	if op.Status != opjournal.StatusAccepted || op.MaybeDelivered == 0 || op.Failures != 0 {
		t.Fatalf("op = %s %s{%s} maybe_delivered %d failures %d; want accepted, maybe delivered, no failure",
			op.Status, op.Outcome.Arm, op.Outcome.Reason, op.MaybeDelivered, op.Failures)
	}
	return op
}

// wantClosed requires id closed with arm, reason and degradation, after
// typings typings.
func (f *receiptLaneFixture) wantClosed(t *testing.T, st *opjournal.Store, id string, arm opjournal.Arm, reason, degradation string, typings int) {
	t.Helper()
	op := f.get(t, st, id)
	if op.Status != opjournal.StatusClosed || op.Outcome.Arm != arm || op.Outcome.Reason != reason || op.Outcome.Degradation != degradation {
		t.Fatalf("op = %s %s{%s} degradation %q; want closed %s{%s} degradation %q",
			op.Status, op.Outcome.Arm, op.Outcome.Reason, op.Outcome.Degradation, arm, reason, degradation)
	}
	if got := f.nudges(); len(got) != typings {
		t.Fatalf("runtime nudges = %d, want %d: %+v", len(got), typings, got)
	}
}

func (f *receiptLaneFixture) proposeHi(t *testing.T, mods ...func(*opjournal.Request)) (*opjournal.ConversationLane, *opjournal.Store, string) {
	t.Helper()
	st := f.laneStore(t)
	op := f.propose(t, st, f.msg("k1", opjournal.RolePrompt, "hi", mods...))
	return f.lane(t, st), st, op.ID
}

// lands records each typing as a user row.
func (f *receiptLaneFixture) lands(t *testing.T) func(int, string) {
	return func(_ int, text string) { f.append(t, userRow("in", f.at(), text)) }
}

func TestLaneReceiptRecordedInputClosesAtOnce(t *testing.T) {
	for name, row := range map[string]func(string, time.Time, string) map[string]any{
		"user row": userRow, "queued command": queuedCommandRow,
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			f.paste = func(_ int, text string) { f.append(t, row("in", f.at(), text)) }
			l, st, id := f.proposeHi(t)
			f.pass(t, l, st)
			f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "", 1)
		})
	}
}

// A typing to a row that cannot be fenced is confirmed as any other, and
// keeps its unfenced label; unrecorded, it is never typed again, since no
// retype goes out without a fence.
func TestLaneReceiptUnfencedTypingIsLabeled(t *testing.T) {
	t.Run("recorded", func(t *testing.T) {
		f := newReceiptLaneFixture(t, noLaneToken)
		f.paste = f.lands(t)
		l, st, id := f.proposeHi(t)
		f.pass(t, l, st)
		f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", opjournal.DegradationUnfencedDelivery, 1)
	})
	t.Run("swallowed", func(t *testing.T) {
		f := newReceiptLaneFixture(t, noLaneToken)
		l, st, id := f.proposeHi(t)
		f.pass(t, l, st)
		f.wantWaiting(t, st, id)
		f.passAfter(t, time.Minute, l, st)
		f.wantClosed(t, st, id, opjournal.ArmFailed, opjournal.ReasonDeliveryUnconfirmed, "", 1)
	})
}

func TestLaneReceiptSwallowedPasteIsRetypedOnce(t *testing.T) {
	f := newReceiptLaneFixture(t)
	lands := f.lands(t)
	f.paste = func(typing int, text string) {
		if typing > 1 {
			lands(typing, text)
		}
	}
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	op := f.wantWaiting(t, st, id)
	if op.RetryAt.Before(laneT0.Add(30 * time.Second)) {
		t.Fatalf("retry at %s, want no sooner than 30s after the typing at %s", op.RetryAt, laneT0)
	}
	f.passAfter(t, time.Minute, l, st)
	f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "", 2)
	if got := f.nudges()[1].Message; !strings.Contains(got, opjournal.RedeliveryNote) {
		t.Fatalf("retype = %q, want the redelivery note", got)
	}
}

// When the session has since moved to another conversation, the retype would
// go there, so that one is read too before any key.
func TestLaneReceiptRetypeReadsTheConversationItWouldTypeInto(t *testing.T) {
	const next = "5b1c0d2e-0000-4000-8000-0000000000bb"
	for name, tc := range map[string]struct {
		rows   func(at time.Time) []map[string]any
		closed bool
	}{
		"records the text": {rows: func(at time.Time) []map[string]any { return []map[string]any{userRow("n1", at, "hi")} }, closed: true},
		"has a tool call open": {rows: func(at time.Time) []map[string]any {
			return []map[string]any{userRow("n1", at, "a human question"), toolCallRow("n2", at)}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			l, st, id := f.proposeHi(t)
			f.pass(t, l, st)
			f.wantWaiting(t, st, id)
			if err := f.store.SetMetadata(f.id, "session_key", next); err != nil {
				t.Fatalf("moving the session to another conversation: %v", err)
			}
			f.path = filepath.Join(filepath.Dir(f.path), next+".jsonl")
			f.append(t, tc.rows(f.at())...)
			f.passAfter(t, time.Minute, l, st)
			if tc.closed {
				f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "", 1)
				return
			}
			f.wantWaiting(t, st, id)
			if got := f.nudges(); len(got) != 1 {
				t.Fatalf("runtime nudges = %+v, want none over an unanswered tool call", got)
			}
		})
	}
}

func TestLaneReceiptLateRecordTypesNothingMore(t *testing.T) {
	for name, row := range map[string]func(string, time.Time, string) map[string]any{
		"user row": userRow, "queued command": queuedCommandRow,
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			l, st, id := f.proposeHi(t)
			f.pass(t, l, st)
			f.wantWaiting(t, st, id)
			f.append(t, row("in", f.at(), "hi"))
			f.passAfter(t, time.Minute, l, st)
			f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "", 1)
		})
	}
}

func TestLaneReceiptNotArrival(t *testing.T) {
	for name, paste := range map[string]func(t *testing.T, f *receiptLaneFixture, text string){
		"queue operation alone": func(t *testing.T, f *receiptLaneFixture, text string) {
			f.append(t, map[string]any{"type": "queue-operation", "operation": "enqueue", "timestamp": rowStamp(f.at()), "content": text})
		},
		"older identical text": func(t *testing.T, f *receiptLaneFixture, text string) {
			f.append(t, userRow("old", laneT0.Add(-time.Minute), text), replyRow("old-reply", laneT0.Add(-59*time.Second)))
		},
		"text inside a tool result": func(t *testing.T, f *receiptLaneFixture, text string) {
			row := userRow("result", f.at(), "")
			row["message"] = map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_x", "content": text}}}
			f.append(t, row, replyRow("after", f.at()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			f.paste = func(_ int, text string) { paste(t, f, text) }
			l, st, id := f.proposeHi(t)
			f.pass(t, l, st)
			f.wantWaiting(t, st, id)
		})
	}
}

func TestLaneReceiptUnansweredToolCallIsNeverTypedInto(t *testing.T) {
	f := newReceiptLaneFixture(t)
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.wantWaiting(t, st, id)
	f.append(t, userRow("u1", f.at(), "a human question"), toolCallRow("a1", f.at()))
	f.passAfter(t, time.Minute, l, st)
	f.wantWaiting(t, st, id)
	if got := f.nudges(); len(got) != 1 {
		t.Fatalf("runtime nudges = %+v, want none over an unanswered tool call", got)
	}
	f.passAfter(t, 10*time.Minute, l, st)
	f.wantClosed(t, st, id, opjournal.ArmFailed, "delivery_unconfirmed", "", 1)
}

func TestLaneReceiptPendingInteractionIsNeverTypedInto(t *testing.T) {
	f := newReceiptLaneFixture(t)
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.wantWaiting(t, st, id)
	f.laneFixture.sp.SetPendingInteraction(f.name, &runtime.PendingInteraction{RequestID: "r1", Kind: "approval", Prompt: "allow?"})
	f.passAfter(t, time.Minute, l, st)
	f.wantWaiting(t, st, id)
	if got := f.nudges(); len(got) != 1 {
		t.Fatalf("runtime nudges = %+v, want none into a pending interaction", got)
	}
}

// The unconfirmed cutoff bounds only a retype that a tool call or an input
// box not on screen blocks. A look that comes late for any other reason reads
// the transcript and types again.
func TestLaneReceiptLateLookStillRetypes(t *testing.T) {
	late := opjournal.UnconfirmedAfter + time.Minute
	t.Run("quiet session", func(t *testing.T) {
		f := newReceiptLaneFixture(t)
		l, st, id := f.proposeHi(t)
		f.pass(t, l, st)
		f.wantWaiting(t, st, id)
		f.passAfter(t, late, l, st)
		f.wantWaiting(t, st, id)
		if got := f.nudges(); len(got) != 2 {
			t.Fatalf("runtime nudges = %d, want a retype: %+v", len(got), got)
		}
	})
	t.Run("interaction answered late", func(t *testing.T) {
		f := newReceiptLaneFixture(t)
		l, st, id := f.proposeHi(t)
		f.pass(t, l, st)
		f.wantWaiting(t, st, id)
		f.laneFixture.sp.SetPendingInteraction(f.name, &runtime.PendingInteraction{RequestID: "r1", Kind: "approval", Prompt: "allow?"})
		f.passAfter(t, late, l, st)
		f.wantWaiting(t, st, id)
		f.laneFixture.sp.SetPendingInteraction(f.name, nil)
		f.passAfter(t, time.Minute, l, st)
		f.wantWaiting(t, st, id)
		if got := f.nudges(); len(got) != 2 {
			t.Fatalf("runtime nudges = %d, want a retype: %+v", len(got), got)
		}
	})
	t.Run("turn ended just before the look", func(t *testing.T) {
		f := newReceiptLaneFixture(t)
		l, st, id := f.proposeHi(t)
		f.pass(t, l, st)
		f.wantWaiting(t, st, id)
		f.clk.Advance(late)
		f.append(t, userRow("u1", f.at().Add(-6*time.Second), "a human question"), replyRow("a1", f.at().Add(-5*time.Second)))
		f.pass(t, l, st)
		f.wantWaiting(t, st, id)
		if got := f.nudges(); len(got) != 1 {
			t.Fatalf("runtime nudges = %+v, want the op held until the conversation settles", got)
		}
		f.passAfter(t, time.Minute, l, st)
		f.wantWaiting(t, st, id)
		if got := f.nudges(); len(got) != 2 {
			t.Fatalf("runtime nudges = %d, want a retype once settled: %+v", len(got), got)
		}
	})
}

// A retype the runtime refuses before any key, as tmux does with no input box
// on screen, holds the op until the unconfirmed cutoff, then fails it.
func TestLaneReceiptRefusedRetypeFailsAfterTheCutoff(t *testing.T) {
	f := newReceiptLaneFixture(t)
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.wantWaiting(t, st, id)
	f.laneFixture.sp.NudgeErrors = map[string]error{f.name: runtime.ErrNudgeNotSent}
	f.passAfter(t, time.Minute, l, st)
	f.wantWaiting(t, st, id)
	f.passAfter(t, opjournal.UnconfirmedAfter, l, st)
	// Three calls: the typing and two refused ones.
	f.wantClosed(t, st, id, opjournal.ArmFailed, opjournal.ReasonDeliveryUnconfirmed, "", 3)
	if op := f.get(t, st, id); op.Typed.Count != 1 || op.Failures != 0 {
		t.Fatalf("typings %d failures %d, want the one typing and no failure", op.Typed.Count, op.Failures)
	}
}

// A send the runtime reports as never made is no typing: it does not close
// the op, whether or not a receipt can be had, and it is sent once the
// runtime takes it.
func TestLaneReceiptNothingSentIsNoTyping(t *testing.T) {
	noSource := func(meta map[string]string) { delete(meta, "work_dir") }
	atMostOnce := func(r *opjournal.Request) { r.Policy.Guarantee = opjournal.GuaranteeAtMostOnce }
	for name, tc := range map[string]struct {
		err  error
		text string
		opts []laneFixtureOpt
		mods []func(*opjournal.Request)
	}{
		"unsourced":                   {err: runtime.ErrInputNotSent, opts: []laneFixtureOpt{noSource}},
		"unsourced at most once":      {err: runtime.ErrInputNotSent, opts: []laneFixtureOpt{noSource}, mods: []func(*opjournal.Request){atMostOnce}},
		"unsourced session not found": {err: runtime.ErrSessionNotFound, opts: []laneFixtureOpt{noSource}},
		"sourced":                     {err: runtime.ErrInputNotSent},
		"sourced at most once":        {err: runtime.ErrInputNotSent, mods: []func(*opjournal.Request){atMostOnce}},
		"sourced command input":       {err: runtime.ErrInputNotSent, text: "/status"},
		"sourced session not found":   {err: runtime.ErrSessionNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t, tc.opts...)
			f.laneFixture.sp.NudgeErrors = map[string]error{f.name: tc.err}
			st := f.laneStore(t)
			text := tc.text
			if text == "" {
				text = "hi"
			}
			id := f.propose(t, st, f.msg("k1", opjournal.RolePrompt, text, tc.mods...)).ID
			l := f.lane(t, st)
			f.pass(t, l, st)
			op := f.get(t, st, id)
			if op.Status != opjournal.StatusAccepted || op.Typed.Count != 0 || op.MaybeDelivered != 0 || op.Failures != 0 {
				t.Fatalf("op = %s %s{%s} typings %d maybe_delivered %d failures %d; want accepted and untouched",
					op.Status, op.Outcome.Arm, op.Outcome.Reason, op.Typed.Count, op.MaybeDelivered, op.Failures)
			}
			f.laneFixture.sp.NudgeErrors = nil
			f.passAfter(t, time.Minute, l, st)
			if got := f.nudges(); len(got) != 2 {
				t.Fatalf("runtime nudges = %d, want the text sent again: %+v", len(got), got)
			}
		})
	}
}

func TestLaneReceiptIsNeverRetypedWhenItMayRunTwice(t *testing.T) {
	atMostOnce := func(r *opjournal.Request) { r.Policy.Guarantee = opjournal.GuaranteeAtMostOnce }
	for name, tc := range map[string]struct {
		submit error
		mods   []func(*opjournal.Request)
	}{
		"delivered unobserved": {submit: runtime.ErrNudgeDeliveredUnobserved},
		"at most once":         {mods: []func(*opjournal.Request){atMostOnce}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			if tc.submit != nil {
				f.laneFixture.sp.NudgeErrors = map[string]error{f.name: tc.submit}
			}
			l, st, id := f.proposeHi(t, tc.mods...)
			f.pass(t, l, st)
			f.wantWaiting(t, st, id)
			f.passAfter(t, time.Minute, l, st)
			f.wantClosed(t, st, id, opjournal.ArmFailed, "delivery_unconfirmed", "", 1)
		})
	}
}

func TestLaneReceiptUnconfirmedSubmitLooksBeforeTyping(t *testing.T) {
	f := newReceiptLaneFixture(t)
	f.laneFixture.sp.NudgeErrors = map[string]error{f.name: runtime.ErrNudgeDeliveryUnconfirmed}
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.append(t, userRow("in", f.at(), "hi"))
	f.laneFixture.sp.NudgeErrors = nil
	f.passAfter(t, time.Minute, l, st)
	f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "", 1)
}

func TestLaneReceiptThreeSwallowedTypingsAreLost(t *testing.T) {
	f := newReceiptLaneFixture(t)
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	for range 2 {
		f.wantWaiting(t, st, id)
		f.passAfter(t, time.Minute, l, st)
	}
	f.wantWaiting(t, st, id)
	f.passAfter(t, time.Minute, l, st)
	f.wantClosed(t, st, id, opjournal.ArmFailed, "delivery_lost", "", 3)
	if op := f.get(t, st, id); op.Failures != 0 {
		t.Fatalf("failures = %d, want none counted", op.Failures)
	}
}

func TestLaneReceiptRefusedTypingSpendsNoTyping(t *testing.T) {
	f := newReceiptLaneFixture(t)
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.wantWaiting(t, st, id)
	f.laneFixture.sp.NudgeErrors = map[string]error{f.name: runtime.ErrNudgeNotSent}
	f.passAfter(t, time.Minute, l, st)
	f.laneFixture.sp.NudgeErrors = nil
	f.passAfter(t, 6*time.Minute, l, st)
	f.wantWaiting(t, st, id)
	f.passAfter(t, time.Minute, l, st)
	f.wantWaiting(t, st, id)
	f.passAfter(t, time.Minute, l, st)
	// Four calls: three typings and the refused one, which typed nothing.
	f.wantClosed(t, st, id, opjournal.ArmFailed, "delivery_lost", "", 4)
}

func TestLaneReceiptUnreadableTranscriptIsNeverAbsence(t *testing.T) {
	for name, breakIt := range map[string]func(path string) error{
		"not a transcript": func(path string) error { return os.WriteFile(path, []byte("not json\n"), 0o600) },
		"removed":          os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			f.paste = func(int, string) {
				if err := breakIt(f.path); err != nil {
					t.Fatalf("breaking the transcript: %v", err)
				}
			}
			l, st, id := f.proposeHi(t)
			f.pass(t, l, st)
			f.wantWaiting(t, st, id)
			f.passAfter(t, time.Minute, l, st)
			f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "receipt_unavailable", 1)
		})
	}
}

func TestLaneReceiptWithoutASourceClosesUnconfirmable(t *testing.T) {
	f := newReceiptLaneFixture(t, func(meta map[string]string) { delete(meta, "work_dir") })
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.wantClosed(t, st, id, opjournal.ArmSucceeded, "", "receipt_unavailable", 1)
}

func TestLaneReceiptCommandInputCannotBeConfirmed(t *testing.T) {
	f := newReceiptLaneFixture(t)
	st := f.laneStore(t)
	op := f.propose(t, st, f.msg("k1", opjournal.RolePrompt, "/clear"))
	l := f.lane(t, st)
	f.pass(t, l, st)
	f.wantWaiting(t, st, op.ID)
	f.passAfter(t, time.Minute, l, st)
	f.wantClosed(t, st, op.ID, opjournal.ArmSucceeded, "", "receipt_unavailable", 1)
}

func TestLaneReceiptConfirmsEachPayloadOfABatch(t *testing.T) {
	f := newReceiptLaneFixture(t)
	f.paste = func(typing int, _ string) {
		if typing == 1 {
			f.append(t, userRow("in", f.at(), "first payload"))
		}
	}
	st := f.laneStore(t)
	first := f.propose(t, st, f.msg("k1", opjournal.RoleNotice, "first payload"))
	second := f.propose(t, st, f.msg("k2", opjournal.RolePrompt, "second payload"))
	f.pass(t, f.lane(t, st), st)
	if got := f.nudges(); len(got) != 1 || !strings.Contains(got[0].Message, "first payload") || !strings.Contains(got[0].Message, "second payload") {
		t.Fatalf("runtime nudges = %+v, want one batch of both", got)
	}
	f.wantClosed(t, st, first.ID, opjournal.ArmSucceeded, "", "", 1)
	f.wantWaiting(t, st, second.ID)
}

// Where one op of a batch may not be typed again, nothing is typed by that
// look: the others are held, and then retyped without it.
func TestLaneReceiptHoldsTheRestOfABatchItCannotRetypeWhole(t *testing.T) {
	f := newReceiptLaneFixture(t)
	f.paste = func(typing int, text string) {
		if typing > 1 {
			f.lands(t)(typing, text)
		}
	}
	st := f.laneStore(t)
	again := f.propose(t, st, f.msg("k1", opjournal.RoleNotice, "first payload"))
	once := f.propose(t, st, f.msg("k2", opjournal.RolePrompt, "second payload", func(r *opjournal.Request) {
		r.Policy.Guarantee = opjournal.GuaranteeAtMostOnce
	}))
	l := f.lane(t, st)
	f.pass(t, l, st)
	f.passAfter(t, time.Minute, l, st)
	f.wantClosed(t, st, once.ID, opjournal.ArmFailed, opjournal.ReasonDeliveryUnconfirmed, "", 1)
	if op := f.wantWaiting(t, st, again.ID); op.Typed.Count != 1 {
		t.Fatalf("held op records %d typings, want 1", op.Typed.Count)
	}
	f.pass(t, l, st)
	f.wantClosed(t, st, again.ID, opjournal.ArmSucceeded, "", "", 2)
	if got := f.nudges()[1].Message; strings.Contains(got, "second payload") {
		t.Fatalf("retype = %q, want only the op that may be typed again", got)
	}
}

// Without a receipt source the lane plans as it did before receipts: no
// typing is recorded on an op, so an at-most-once op whose lease expired is
// still closed ambiguous and never typed again.
func TestLaneReceiptCapabilityNeedsASource(t *testing.T) {
	for name, tc := range map[string]struct {
		opts []laneFixtureOpt
		want bool
	}{
		"with a transcript":        {want: true},
		"without a work directory": {opts: []laneFixtureOpt{func(meta map[string]string) { delete(meta, "work_dir") }}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t, tc.opts...)
			st := f.laneStore(t)
			f.propose(t, st, f.msg("k1", opjournal.RolePrompt, "hi"))
			e, v := f.exec(t, st)
			p, err := e.Probe(context.Background(), v)
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if !p.Caps.Live || p.Caps.Receipts != tc.want {
				t.Fatalf("caps live %t receipts %t, want live and receipts %t", p.Caps.Live, p.Caps.Receipts, tc.want)
			}
		})
	}
}

// With no receipt source, only a delivery or an unconfirmed submit closes as
// receipt_unavailable: an error that says neither is handed back.
func TestLaneReceiptWithoutASourceHandsBackAnUnnamedFailure(t *testing.T) {
	noSource := func(meta map[string]string) { delete(meta, "work_dir") }
	for name, tc := range map[string]struct {
		guarantee opjournal.Guarantee
		cause     error
		status    opjournal.Status
		arm       opjournal.Arm
		reason    string
		label     string
	}{
		"at least once, no class": {
			guarantee: opjournal.GuaranteeAtLeastOnce, cause: errors.New("exec transport failed"),
			status: opjournal.StatusAccepted,
		},
		"at most once, no class": {
			guarantee: opjournal.GuaranteeAtMostOnce, cause: errors.New("exec transport failed"),
			status: opjournal.StatusClosed, arm: opjournal.ArmFailed, reason: "ambiguous_delivery",
		},
		"partial fence miss": {
			guarantee: opjournal.GuaranteeAtMostOnce, cause: &runtime.FenceMismatchError{Session: "s", Found: "another", Partial: true},
			status: opjournal.StatusClosed, arm: opjournal.ArmSucceeded, label: "receipt_unavailable",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t, noSource)
			f.laneFixture.sp.NudgeErrors = map[string]error{f.name: tc.cause}
			l, st, id := f.proposeHi(t, func(r *opjournal.Request) { r.Policy.Guarantee = tc.guarantee })
			f.pass(t, l, st)
			op := f.get(t, st, id)
			if op.Status != tc.status || op.Outcome.Arm != tc.arm || op.Outcome.Reason != tc.reason || op.Outcome.Degradation != tc.label {
				t.Fatalf("op = %s %s{%s} degradation %q; want %s %s{%s} degradation %q",
					op.Status, op.Outcome.Arm, op.Outcome.Reason, op.Outcome.Degradation, tc.status, tc.arm, tc.reason, tc.label)
			}
		})
	}
}

// A conversation the session moved to may have no transcript until its first
// prompt, so a hold on reading it ends at the cutoff and the next message is
// typed.
func TestLaneReceiptUnreadableNewConversationFailsAtTheCutoff(t *testing.T) {
	f := newReceiptLaneFixture(t)
	l, st, id := f.proposeHi(t)
	f.pass(t, l, st)
	f.wantWaiting(t, st, id)
	if err := f.store.SetMetadata(f.id, "session_key", "5b1c0d2e-0000-4000-8000-0000000000cc"); err != nil {
		t.Fatalf("moving the session: %v", err)
	}
	second := f.propose(t, st, f.msg("k2", opjournal.RolePrompt, "are you there")).ID
	f.passAfter(t, time.Minute, l, st)
	f.wantWaiting(t, st, id)
	f.passAfter(t, opjournal.UnconfirmedAfter, l, st)
	f.pass(t, l, st)
	first := f.get(t, st, id)
	if first.Status != opjournal.StatusClosed || first.Outcome.Arm != opjournal.ArmFailed || first.Outcome.Reason != opjournal.ReasonDeliveryUnconfirmed {
		t.Fatalf("first = %s %s{%s}; want closed failed{delivery_unconfirmed}", first.Status, first.Outcome.Arm, first.Outcome.Reason)
	}
	got := f.nudges()
	if len(got) != 2 || !strings.Contains(got[1].Message, "are you there") {
		t.Fatalf("runtime nudges = %+v, want the second message typed once the first failed (second = %s)", got, f.get(t, st, second).Status)
	}
}

// movedToUnreadable is a session whose earlier conversation reads with no
// record of the text, and whose current one cannot be read.
type movedToUnreadable struct {
	worker.TurnHandle
	onCurrent func()
}

func (h movedToUnreadable) TypedInput(_ context.Context, key string, _ time.Time, _ []string) (worker.InputScan, error) {
	if key != "" {
		return worker.InputScan{Inputs: []sessionlog.InputRecord{{Verdict: worker.InputAbsent}}}, nil
	}
	h.onCurrent()
	return worker.InputScan{}, errors.New("no transcript yet")
}

func TestLaneReceiptUnreadableNewConversationHold(t *testing.T) {
	for name, tc := range map[string]struct {
		sinceTyping time.Duration
		cancel      bool
		want        opjournal.ReceiptState
	}{
		"within the cutoff":     {sinceTyping: time.Minute, want: opjournal.ReceiptHeld},
		"at the cutoff":         {sinceTyping: opjournal.UnconfirmedAfter, want: opjournal.ReceiptFailed},
		"the pass was canceled": {sinceTyping: opjournal.UnconfirmedAfter, cancel: true, want: opjournal.ReceiptHeld},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReceiptLaneFixture(t)
			e, _ := f.exec(t, f.laneStore(t))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e.turnHandle = movedToUnreadable{onCurrent: func() {
				if tc.cancel {
					cancel()
				}
			}}
			e.info.SessionKey = "the-new-conversation"
			at := f.clk.Now().Add(-tc.sinceTyping)
			r, retype := e.lookBeforeRetype(ctx, opjournal.Fence{}, opjournal.Op{}, opjournal.Typing{SessionKey: receiptKey, Since: at, At: at})
			if retype || r.State != tc.want {
				t.Fatalf("lookBeforeRetype = %+v, retype %t; want state %v and no retype", r, retype, tc.want)
			}
		})
	}
}
