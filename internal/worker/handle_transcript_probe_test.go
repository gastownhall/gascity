package worker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// probedHandle is a stopped session under rotatedKey whose provider names
// each start's transcript root, and that provider's fake probe: it records
// each key it is asked about and answers from a file.
type probedHandle struct {
	rotatedKeyFixture
	t   *testing.T
	dir string
}

func newProbedHandle(t *testing.T) probedHandle {
	t.Helper()
	p := probedHandle{rotatedKeyFixture: newRotatedKeyHandle(t, rotatedKeyOptions{}), t: t, dir: t.TempDir()}
	commitStart(t, p.rotatedKeyFixture)
	p.handle.session.TranscriptProbeCommand = `echo "$GC_PROBE_SESSION_KEY" >> ` + p.dir + `/asked; cat ` + p.dir + `/answer`
	return p
}

func (p probedHandle) answers(root, oldPath string) {
	p.t.Helper()
	data, err := json.Marshal(map[string]any{"transcript_root": root, "transcript_path": oldPath, "env": map[string]string{"ACCOUNT_HOME": "home-b"}})
	if err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "answer"), data, 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p probedHandle) asked() string {
	data, err := os.ReadFile(filepath.Join(p.dir, "asked"))
	if err != nil && !os.IsNotExist(err) {
		p.t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(data)), " ")
}

func (p probedHandle) started() runtime.Config {
	p.t.Helper()
	start := lastCall(p.sp.Calls, "Start")
	if start == nil {
		p.t.Fatalf("runtime calls = %#v, want Start", p.sp.Calls)
	}
	return start.Config
}

// assertFreshUnderNewKey requires the last start to have opened a new
// conversation under the key the row now holds.
func (p probedHandle) assertFreshUnderNewKey() {
	p.t.Helper()
	meta := beadMetadata(p.t, p.store, p.id)
	key := meta["session_key"]
	if cfg := p.started(); key == "" || key == rotatedKey || !strings.HasSuffix(cfg.Command, "--session-id "+key) || strings.Contains(cfg.Command, "--resume") {
		p.t.Fatalf("command %q, stored key %q: want a fresh start under a new key", cfg.Command, key)
	}
	if meta["started_config_hash"] != "" || meta["continuation_reset_pending"] != "" {
		p.t.Fatalf("metadata %v: want the old conversation's hash gone and its reset consumed", meta)
	}
}

const oldTranscript = "/old/home/transcript.jsonl"

func TestSessionStartsAskTheProviderForItsTranscriptRoot(t *testing.T) {
	ops := map[string]func(*testing.T, probedHandle) error{
		"start":  func(t *testing.T, p probedHandle) error { return p.handle.Start(t.Context(), p.operator(t)) },
		"attach": func(t *testing.T, p probedHandle) error { return p.handle.Attach(t.Context(), p.operator(t)) },
		"message": func(t *testing.T, p probedHandle) error {
			_, err := p.handle.Message(t.Context(), p.operator(t), MessageRequest{Text: "hello"})
			return err
		},
		"nudge": func(t *testing.T, p probedHandle) error {
			_, err := p.handle.Nudge(t.Context(), p.operator(t), NudgeRequest{Text: "hello"})
			return err
		},
	}
	for name, op := range ops {
		t.Run(name+" present", func(t *testing.T) {
			p := newProbedHandle(t)
			root := t.TempDir()
			writeKeyedTranscript(t, root, p.workDir)
			p.answers(root, oldTranscript)
			if err := op(t, p); err != nil {
				t.Fatal(err)
			}
			cfg := p.started()
			if cfg.Command != "claude --resume "+rotatedKey || cfg.Env["ACCOUNT_HOME"] != "home-b" || cfg.Env["GC_SESSION_ID"] != p.id || strings.Contains(cfg.Nudge, oldTranscript) {
				t.Fatalf("command %q env %v nudge %q: want a resume with the answer's env", cfg.Command, cfg.Env, cfg.Nudge)
			}
			if p.asked() != rotatedKey {
				t.Fatalf("asked %q, want the stored key once", p.asked())
			}
			// The session is live now: nothing starts, so nothing is asked.
			if err := op(t, p); err != nil || p.asked() != rotatedKey {
				t.Fatalf("on a live session: %v, asked %q", err, p.asked())
			}
		})
		t.Run(name+" absent", func(t *testing.T) {
			p := newProbedHandle(t)
			// gc's own root holds the transcript: it must not count.
			writeKeyedTranscript(t, p.root, p.workDir)
			p.answers(t.TempDir(), oldTranscript)
			if err := op(t, p); err != nil {
				t.Fatal(err)
			}
			p.assertFreshUnderNewKey()
			if cfg := p.started(); !strings.Contains(cfg.Nudge, oldTranscript+" (read only)") || cfg.Env["ACCOUNT_HOME"] != "home-b" {
				t.Fatalf("nudge %q env %v: want the old transcript and the answer's env", cfg.Nudge, cfg.Env)
			}
		})
	}
}

func (p probedHandle) operator(t *testing.T) sessionpkg.Actor {
	return handleActor(t, p.handle, sessionpkg.ActorOperator)
}

func TestSessionStartWithAFailedProbeIsFresh(t *testing.T) {
	p := newProbedHandle(t) // no answer file: the probe fails
	if err := p.handle.Start(t.Context(), p.operator(t)); err != nil {
		t.Fatalf("Start: %v, want the probe's failure not to fail it", err)
	}
	p.assertFreshUnderNewKey()
}

func TestSessionStartWithoutAKeyAsksNothing(t *testing.T) {
	p := newProbedHandle(t)
	if err := p.store.SetMetadata(p.id, "session_key", ""); err != nil {
		t.Fatal(err)
	}
	if err := p.handle.Start(t.Context(), p.operator(t)); err != nil {
		t.Fatal(err)
	}
	if cfg := p.started(); cfg.Command != "claude" || p.asked() != "" {
		t.Fatalf("command %q, asked %q: want a plain start and no probe", cfg.Command, p.asked())
	}
}

// Kills a start that acts on a key its answer is not about: the key changes
// while the probe runs, so the start asks about the new one. The probe runs
// outside the session mutation lock, or the change below could not land.
func TestSessionStartAsksAgainWhenTheKeyChanges(t *testing.T) {
	p := newProbedHandle(t)
	p.answers(t.TempDir(), "")
	gate := filepath.Join(p.dir, "gate")
	p.handle.session.TranscriptProbeCommand += `; until [ -e ` + gate + ` ]; do sleep 0.01; done`
	done := make(chan error, 1)
	by := p.operator(t)
	go func() { done <- p.handle.Start(context.Background(), by) }()
	deadline := time.After(4 * time.Second)
	for p.asked() == "" {
		select {
		case err := <-done:
			t.Fatalf("Start returned %v before asking", err)
		case <-deadline:
			t.Fatal("the provider was not asked")
		default:
		}
	}
	if err := sessionpkg.WithSessionMutationLock(p.id, func() error { return p.store.SetMetadata(p.id, "session_key", "key-2") }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Start: %v", err)
	}
	if p.asked() != rotatedKey+" key-2" {
		t.Fatalf("asked %q, want the new key too", p.asked())
	}
	p.assertFreshUnderNewKey()
}

// An interrupt that may stop the runtime and start another asks first: past
// the stop, a start with no answer would leave the session down.
func TestInterruptNowAsksBeforeItMayStop(t *testing.T) {
	p := newProbedHandle(t)
	root := t.TempDir()
	writeKeyedTranscript(t, root, p.workDir)
	p.answers(root, "")
	if err := p.handle.Start(t.Context(), p.operator(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.handle.Message(t.Context(), p.operator(t), MessageRequest{Text: "now", Delivery: DeliveryIntentInterruptNow}); err != nil {
		t.Fatalf("Message(interrupt_now): %v", err)
	}
	if want := rotatedKey + " " + rotatedKey; p.asked() != want {
		t.Fatalf("asked %q, want %q", p.asked(), want)
	}
	restart, err := p.handle.restartOnFailure(t.Context(), &sessionpkg.Actor{}, p.id, InterruptOnFailureRestart)
	if err != nil || restart.KeyAnswer == nil || restart.KeyAnswer.Key != rotatedKey || restart.Hints.Env["ACCOUNT_HOME"] != "home-b" {
		t.Fatalf("restart on failure = %+v, %v: want the answer with it", restart, err)
	}
}
