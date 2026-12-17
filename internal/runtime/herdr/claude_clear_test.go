package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

const (
	composerName = "work-session"
	composerPane = "pane-7"
	// The approved M1 constant is exactly 16 pairs, not an adjustable reach.
	// Assert its observable burst length so these RED tests compile before the
	// builder adds the production constant; the reach cases share this pin.
	m1SweepPairs    = 16
	composerPayload = "Continue the assigned work."
)

func composerNudge(p *Provider, now bool, text string) error {
	content := runtime.TextContent(text)
	if now {
		return p.NudgeNow(composerName, content)
	}
	return p.Nudge(composerName, content)
}

func assertComposerSubmitted(t *testing.T, s composerScenario, want string) {
	t.Helper()
	b := s.Boxes[composerPane]
	if !reflect.DeepEqual(b.Submitted, []string{want}) || b.Text != "" || b.Cursor != 0 {
		t.Errorf("composer = %+v; want one submission %q and empty input", b, want)
	}
	if other := s.Boxes["untargeted-pane"]; other.Text != "another person's draft" || other.Cursor != 0 || len(other.Submitted) != 0 {
		t.Errorf("changed untargeted pane: %+v", other)
	}
}

func assertComposerUntouched(t *testing.T, s composerScenario, draft string) {
	t.Helper()
	b := s.Boxes[composerPane]
	if b.Text != draft || b.Cursor != len([]rune(draft)) || len(b.Submitted) != 0 {
		t.Errorf("composer = %+v; want unchanged draft %q, no submission", b, draft)
	}
}

func composerVerbs(s composerScenario) []string {
	var verbs []string
	for _, e := range s.Events {
		verbs = append(verbs, e.Verb)
	}
	return verbs
}

func assertComposerOrder(t *testing.T, s composerScenario, want ...string) {
	t.Helper()
	if got := composerVerbs(s); !reflect.DeepEqual(got, want) {
		t.Errorf("CLI order = %q; want %q", got, want)
	}
	for _, e := range s.Events {
		if e.Verb == "agent get" || e.Verb == "agent list" {
			continue
		}
		if e.Target != composerPane {
			t.Errorf("%s targets %q; want pane ID %q", e.Verb, e.Target, composerPane)
		}
	}
}

func assertComposerSweep(t *testing.T, s composerScenario) {
	t.Helper()
	var calls []composerEvent
	for _, e := range s.Events {
		if e.Verb == "pane send-keys" && !reflect.DeepEqual(e.Args, []string{"Enter"}) {
			calls = append(calls, e)
		}
	}
	if len(calls) != 1 {
		t.Errorf("sweep calls = %d; want exactly one", len(calls))
		return
	}
	keys := calls[0].Args
	if len(keys) != 2*m1SweepPairs || len(keys) >= 64 {
		t.Errorf("sweep = %d control tokens; want exactly %d and <64 (tokenizer cliff)", len(keys), 2*m1SweepPairs)
	}
	for i, key := range keys {
		want := []string{"ctrl+u", "ctrl+k"}[i%2]
		if key != want {
			t.Errorf("sweep key[%d] = %q; want herdr spelling %q", i, key, want)
		}
	}
}

// T1/T2/T8: a stale draft must not ride either mid-session entry point, for
// history recalled at either end or in the middle, including multiple rows.
func TestClaudeNudgeSweepsDraftAndHistory(t *testing.T) {
	for _, tc := range []struct {
		name, draft string
	}{
		{"typed", "half typed draft"},
		{"history", "previous recalled prompt"},
		{"three_rows", "first row\nsecond row\nthird row"},
		{"unicode_rows", "前の行\n続き🙂\n最後"},
	} {
		for _, pos := range []string{"start", "middle", "end"} {
			for _, now := range []bool{false, true} {
				entry := "Nudge"
				if now {
					entry = "NudgeNow"
				}
				t.Run(tc.name+"/"+pos+"/"+entry, func(t *testing.T) {
					cursor := len([]rune(tc.draft))
					if pos == "start" {
						cursor = 0
					}
					if pos == "middle" {
						cursor /= 2
					}
					f := newComposerFixture(t, tc.draft, cursor, claudeKind)
					if err := composerNudge(f.p, now, composerPayload); err != nil {
						t.Fatal(err)
					}
					s := f.read(t)
					assertComposerSubmitted(t, s, composerPayload)
					assertComposerSweep(t, s)
					assertComposerOrder(t, s, "agent get", "agent get", "pane send-keys", "agent prompt")
				})
			}
		}
	}
}

// T3: pin the production constant through the exact emitted burst, its spelling,
// single-call grouping and the bound 2*pairs<64, even with an empty composer.
func TestClaudeNudgeSweepBurstBound(t *testing.T) {
	f := newComposerFixture(t, "", 0, claudeKind)
	if err := composerNudge(f.p, false, composerPayload); err != nil {
		t.Fatal(err)
	}
	s := f.read(t)
	assertComposerSubmitted(t, s, composerPayload)
	assertComposerSweep(t, s)
	assertComposerOrder(t, s, "agent get", "agent get", "pane send-keys", "agent prompt")
}

// T4: only herdr's blocked verdict denies input, including normalized spelling.
func TestClaudeNudgeGateStatuses(t *testing.T) {
	for _, status := range []string{"blocked", " BLOCKED ", "idle", "done", "working", "unknown", ""} {
		t.Run(status, func(t *testing.T) {
			const draft = "human draft"
			f := newComposerFixture(t, draft, len(draft), claudeKind)
			s := f.read(t)
			s.Status = status
			f.write(t, s)
			err := composerNudge(f.p, false, composerPayload)
			s = f.read(t)
			if strings.EqualFold(strings.TrimSpace(status), "blocked") {
				if !errors.Is(err, runtime.ErrAgentBlocked) || errors.Is(err, runtime.ErrNudgeNotSent) {
					t.Errorf("blocked error = %v", err)
				}
				assertComposerUntouched(t, s, draft)
				assertComposerOrder(t, s, "agent get", "agent get")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertComposerSubmitted(t, s, composerPayload)
			assertComposerSweep(t, s)
		})
	}
}

// T5/T6: a failed gate or even a partially applied failed clear cannot submit.
func TestClaudeNudgeGateAndClearFailures(t *testing.T) {
	for _, mode := range []string{"gate_read", "clear", "partial_clear"} {
		t.Run(mode, func(t *testing.T) {
			const draft = "pending input"
			f := newComposerFixture(t, draft, len(draft), claudeKind)
			s := f.read(t)
			s.GateError = mode == "gate_read"
			s.ClearError = mode != "gate_read"
			s.PartialClear = mode == "partial_clear"
			f.write(t, s)
			err := composerNudge(f.p, false, composerPayload)
			if !errors.Is(err, runtime.ErrNudgeNotSent) || errors.Is(err, runtime.ErrAgentBlocked) {
				t.Errorf("error = %v; want only ErrNudgeNotSent", err)
			}
			cause := "invalid_key"
			if s.GateError {
				cause = "transport_error"
			}
			if err == nil || !strings.Contains(err.Error(), cause) {
				t.Errorf("lost failure cause: %v", err)
			}
			s = f.read(t)
			if mode == "partial_clear" {
				b := s.Boxes[composerPane]
				if b.Text != "" || b.Cursor != 0 || len(b.Submitted) != 0 {
					t.Errorf("partial-clear composer = %+v", b)
				}
			} else {
				assertComposerUntouched(t, s, draft)
			}
			want := []string{"agent get", "agent get"}
			if mode != "gate_read" {
				want = append(want, "pane send-keys")
			}
			assertComposerOrder(t, s, want...)
		})
	}
}

// T7: clear both native and registry-proven agentless delivery, but never use
// the detected kind as a substitute for a successfully read sidecar marker.
func TestClaudeNudgeMarkerAndAgentlessSelection(t *testing.T) {
	for _, agentless := range []bool{false, true} {
		for _, marker := range []string{claudeKind, "", "copilot", "CLAUDE", "unreadable"} {
			path := "native/"
			if agentless {
				path = "agentless/"
			}
			t.Run(path+marker, func(t *testing.T) {
				const draft = "old draft"
				stored := marker
				if marker == "unreadable" {
					stored = ""
				}
				f := newComposerFixture(t, draft, len(draft), stored)
				if marker == "unreadable" {
					if err := os.MkdirAll(filepath.Join(f.p.metaDir, sanitize(composerName), metaAgentKind), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				s := f.read(t)
				s.Agentless = agentless
				// Prove marker=claude still selects even if detection disagrees;
				// unselected cases deliberately report detected kind=claude.
				if marker == claudeKind {
					s.DetectedKind = "copilot"
				}
				f.write(t, s)
				if err := composerNudge(f.p, false, composerPayload); err != nil {
					t.Fatal(err)
				}
				s = f.read(t)
				want := []string{"agent get"}
				payload := draft + composerPayload
				if marker == claudeKind {
					payload = composerPayload
					want = append(want, "agent get")
					if agentless {
						want = append(want, "agent list")
					}
					want = append(want, "pane send-keys")
					assertComposerSweep(t, s)
				}
				want = append(want, "agent prompt")
				if agentless {
					want = append(want, "agent list", "pane run", "pane send-keys")
				}
				assertComposerSubmitted(t, s, payload)
				assertComposerOrder(t, s, want...)
			})
		}
	}
}

// T9: the nudge still uses its existing Claude-safe file-pointer payload.
func TestClaudeNudgeSweepsBeforeMultilinePointer(t *testing.T) {
	const text = "First instruction.\n\nSecond instruction."
	const draft = "half typed draft"
	f := newComposerFixture(t, draft, len(draft), claudeKind)
	if err := composerNudge(f.p, false, text); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(f.p.metaDir, sanitize(composerName), claudeNudgePrefix+"*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("pointer files = %q; error = %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || string(data) != text {
		t.Fatalf("message file = %q, %v; want %q", data, err, text)
	}
	s := f.read(t)
	assertComposerSubmitted(t, s, "Gas City sent you a message for this session in "+files[0]+". Read that file and act on it now.")
	assertComposerSweep(t, s)
	assertComposerOrder(t, s, "agent get", "agent get", "pane send-keys", "agent prompt")
}

// M1 knowingly returns success with residue beyond this derived, unmeasured
// bound. This is a limitation test, not a verified-empty assertion.
func TestClaudeNudgeSweepReachBoundary(t *testing.T) {
	for _, rows := range []int{m1SweepPairs / 2, m1SweepPairs/2 + 1} {
		t.Run(fmt.Sprintf("%d_rows", rows), func(t *testing.T) {
			draft := strings.TrimSuffix(strings.Repeat("row\n", rows), "\n")
			f := newComposerFixture(t, draft, len(draft), claudeKind)
			if err := composerNudge(f.p, false, composerPayload); err != nil {
				t.Fatalf("bounded sweep still delivers: %v", err)
			}
			s := f.read(t)
			want := composerPayload
			if rows > m1SweepPairs/2 {
				want = "row" + want
			}
			assertComposerSubmitted(t, s, want)
			assertComposerSweep(t, s)
		})
	}
}

func TestClaudeNudgePreservesPostSweepRefusals(t *testing.T) {
	for _, code := range []string{"agent_blocked", "agent_not_ready", "transport_error"} {
		t.Run(code, func(t *testing.T) {
			const draft = "pending draft"
			f := newComposerFixture(t, draft, len(draft), claudeKind)
			s := f.read(t)
			s.PromptCode = code
			f.write(t, s)
			err := composerNudge(f.p, false, composerPayload)
			if err == nil || !strings.Contains(err.Error(), code) || errors.Is(err, runtime.ErrNudgeNotSent) {
				t.Errorf("delivery error = %v; want preserved %s", err, code)
			}
			if errors.Is(err, runtime.ErrAgentBlocked) != (code == "agent_blocked") {
				t.Errorf("blocked classification: %v", err)
			}
			s = f.read(t)
			b := s.Boxes[composerPane]
			if b.Text != "" || b.Cursor != 0 || len(b.Submitted) != 0 {
				t.Errorf("refused composer = %+v; want cleared, no submission", b)
			}
			assertComposerSweep(t, s)
			want := []string{"agent get", "agent get", "pane send-keys", "agent prompt"}
			if code == "agent_not_ready" {
				want = append(want, "agent list")
			}
			assertComposerOrder(t, s, want...)
		})
	}
}

// Exercise the tokenizer cliff through the subprocess fake itself. A control
// run of 64+ bytes is one text token, not individual key events in this model.
func TestComposerFakeTokenizerCliff(t *testing.T) {
	for _, count := range []int{2 * m1SweepPairs, 63, 64, 66} {
		t.Run(fmt.Sprintf("%d_bytes", count), func(t *testing.T) {
			const draft = "recalled prompt"
			f := newComposerFixture(t, draft, len(draft), "")
			keys := make([]string, count)
			for i := range keys {
				keys[i] = []string{"ctrl+u", "ctrl+k"}[i%2]
			}
			if err := f.p.c.sendKeys(context.Background(), composerPane, keys...); err != nil {
				t.Fatal(err)
			}
			s := f.read(t)
			want, tokens := "", 0
			if count >= 64 {
				want, tokens = draft, 1
			}
			b := s.Boxes[composerPane]
			if b.Text != want || s.TextTokens != tokens || len(b.Submitted) != 0 {
				t.Errorf("burst %d: box=%+v text tokens=%d; want text %q tokens=%d", count, b, s.TextTokens, want, tokens)
			}
			assertComposerOrder(t, s, "pane send-keys")
		})
	}
}

func TestComposerFakeRowRelativeKeys(t *testing.T) {
	for _, tc := range []struct {
		name, key, text    string
		cursor, wantCursor int
		want               string
	}{
		{"kill_to_start", "ctrl+u", "one\ntwo", 6, 4, "one\no"},
		{"join_previous_row", "ctrl+u", "one\ntwo", 4, 3, "onetwo"},
		{"kill_to_end", "ctrl+k", "one\ntwo", 5, 5, "one\nt"},
		{"join_next_row", "ctrl+k", "one\ntwo", 3, 3, "onetwo"},
		{"empty_u", "ctrl+u", "", 0, 0, ""},
		{"empty_k", "ctrl+k", "", 0, 0, ""},
		{"interrupt_is_not_a_kill", "ctrl+c", "draft", 5, 5, "draft"},
		{"tmux_spelling_is_not_a_kill", "C-u", "draft", 5, 5, "draft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newComposerFixture(t, tc.text, tc.cursor, "")
			if err := f.p.c.sendKeys(context.Background(), composerPane, tc.key); err != nil {
				t.Fatal(err)
			}
			s := f.read(t)
			b := s.Boxes[composerPane]
			if b.Text != tc.want || b.Cursor != tc.wantCursor || len(b.Submitted) != 0 {
				t.Errorf("box = %+v; want text %q cursor %d, no submission", b, tc.want, tc.wantCursor)
			}
		})
	}
}
