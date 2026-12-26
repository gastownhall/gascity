package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

// rootProbe is a fake transcript_probe_command: it records each session key
// it is asked about, and answers with what the test last set.
type rootProbe struct {
	t        *testing.T
	dir      string
	provider *config.ResolvedProvider
}

const probedEnvValue = "account-home-that-is-never-logged"

func newRootProbe(t *testing.T) *rootProbe {
	t.Helper()
	p := &rootProbe{t: t, dir: t.TempDir(), provider: claudeResumeProvider()}
	p.provider.TranscriptProbeCommand = `if [ -e ` + p.dir + `/locked ]; then echo locked; else echo "$GC_PROBE_SESSION_KEY"; fi >> ` + p.dir + `/asked; cat ` + p.dir + `/answer`
	return p
}

// answers makes the probe answer with root and the old transcript path.
func (p *rootProbe) answers(root, oldPath string) {
	p.t.Helper()
	data, err := json.Marshal(map[string]any{"transcript_root": root, "transcript_path": oldPath, "env": map[string]string{"ACCOUNT_HOME": probedEnvValue}})
	if err != nil {
		p.t.Fatal(err)
	}
	p.write("answer", string(data))
}

// fails makes the probe print no JSON.
func (p *rootProbe) fails() { p.write("answer", "no answer "+probedEnvValue) }

func (p *rootProbe) write(name, text string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(text), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

// asked is the session keys the probe was asked about, in order.
func (p *rootProbe) asked() string {
	data, err := os.ReadFile(filepath.Join(p.dir, "asked"))
	if err != nil && !os.IsNotExist(err) {
		p.t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(data)), " ")
}

// captureLog is what the test logs through the log package.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

// claudeRoots is a root holding key k-1's transcript for workDir and one
// that does not. gc's own roots hold neither.
func claudeRoots(t *testing.T, workDir string) (holds, empty string) {
	t.Helper()
	return observedTranscript(t, workDir), t.TempDir()
}

func TestLegacyPrepareAsksTheProviderForItsTranscriptRoot(t *testing.T) {
	workDir := t.TempDir()
	holds, empty := claudeRoots(t, workDir)
	const old = "/old/home/k-1.jsonl"
	prepare := func(t *testing.T, rp *config.ResolvedProvider, launch launchTranscript, meta ...string) (*preparedStart, map[string]string) {
		t.Helper()
		row := map[string]string{
			"session_name": "worker", "template": "worker", "state": "asleep", "provider": "claude", "work_dir": workDir, "instance_token": "tok",
			"session_key": "k-1", "started_config_hash": "h-1", "template_overrides": `{"initial_message":"hello"}`,
		}
		for i := 0; i+1 < len(meta); i += 2 {
			row[meta[i]] = meta[i+1]
		}
		store := beads.NewMemStore()
		b, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: row})
		if err != nil {
			t.Fatal(err)
		}
		candidate := startCandidate{info: sessiontest.SeedBead(t, b), tp: TemplateParams{
			TemplateName: "worker", SessionName: "worker", Command: "claude", Prompt: "the prompt", WorkDir: workDir, ResolvedProvider: rp,
		}}
		prepared, _, err := buildPreparedStartWithTranscript(candidate, "", &config.City{}, store, nil, dispatchOptionSources{}, launch)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		got, err := store.Get(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return prepared, got.Metadata
	}
	asking := func() launchTranscript { return askingLaunch(context.Background()) }

	t.Run("present", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(holds, old)
		prepared, meta := prepare(t, p.provider, asking())
		if !strings.Contains(prepared.cfg.Command, "--resume k-1") || !prepared.resumed || meta["session_key"] != "k-1" || meta["started_config_hash"] != "h-1" {
			t.Fatalf("command %q, metadata %v: want k-1 resumed", prepared.cfg.Command, meta)
		}
		if prepared.cfg.Env["ACCOUNT_HOME"] != probedEnvValue || prepared.cfg.Env["GC_INSTANCE_TOKEN"] != "tok" {
			t.Fatalf("env %v: want the answer's beside the launch's identity", prepared.cfg.Env)
		}
		if strings.Contains(prepared.cfg.PromptSuffix+prepared.cfg.Nudge, old) {
			t.Fatal("a resume names an old transcript")
		}
	})
	t.Run("absent", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(empty, old)
		prepared, meta := prepare(t, p.provider, asking())
		key := meta["session_key"]
		if key == "" || key == "k-1" || meta["started_config_hash"] != "" || meta["continuation_reset_pending"] != "true" ||
			!strings.Contains(prepared.cfg.Command, "--session-id "+key) || prepared.resumed {
			t.Fatalf("command %q, metadata %v: want a fresh start under a new key", prepared.cfg.Command, meta)
		}
		if prepared.cfg.Env["ACCOUNT_HOME"] != probedEnvValue {
			t.Fatalf("env %v: want the answer's", prepared.cfg.Env)
		}
		prompt := prepared.cfg.PromptSuffix
		if i, j := strings.Index(prompt, old+" (read only)"), strings.Index(prompt, "User message:"); i < 0 || j < i {
			t.Fatalf("prompt %q: want the old transcript, read only, before the initial message", prompt)
		}
		if len(prepared.transcriptRoots) != 1 || prepared.transcriptRoots[0] != empty {
			t.Fatalf("transcript roots %v, want the answered one alone", prepared.transcriptRoots)
		}
	})
	t.Run("failed", func(t *testing.T) {
		p := newRootProbe(t)
		p.fails()
		logged := captureLog(t)
		prepared, meta := prepare(t, p.provider, asking())
		if strings.Contains(prepared.cfg.Command, "k-1") || meta["session_key"] == "k-1" || prepared.resumed {
			t.Fatalf("command %q, metadata %v: want a fresh start", prepared.cfg.Command, meta)
		}
		if text := logged.String(); strings.Count(text, "transcript_probe_command") != 1 || !strings.Contains(text, "JSON") || strings.Contains(text, probedEnvValue) {
			t.Fatalf("log %q: want one line with the cause and no output", text)
		}
	})
	t.Run("asked on every attempt", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(holds, "")
		prepare(t, p.provider, asking())
		p.answers(empty, "")
		if prepared, _ := prepare(t, p.provider, asking()); prepared.resumed || p.asked() != "k-1 k-1" {
			t.Fatalf("resumed %v, asked %q: want the second attempt asked again", prepared.resumed, p.asked())
		}
	})
	t.Run("not asked", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(holds, old)
		if prepared, meta := prepare(t, p.provider, asking(), "session_key", "", "started_config_hash", ""); prepared.resumed || meta["session_key"] == "" {
			t.Fatalf("no key: resumed %v, metadata %v", prepared.resumed, meta)
		}
		prepare(t, p.provider, asking(), "wake_mode", "fresh")
		// A prepare that launches nothing reads the transcript as unknown.
		if _, meta := prepare(t, p.provider, launchTranscript{}); meta["session_key"] != "k-1" || meta["started_config_hash"] != "h-1" {
			t.Fatalf("no launch: metadata %v, want the conversation untouched", meta)
		}
		if got := p.asked(); got != "" {
			t.Fatalf("asked about %q, want no probe", got)
		}
	})
	t.Run("fingerprints", func(t *testing.T) {
		p := newRootProbe(t)
		// BEADS_DIR is a name the config fingerprint reads.
		p.write("answer", `{"transcript_root": "`+holds+`", "env": {"BEADS_DIR": "/answered"}}`)
		with, _ := prepare(t, p.provider, asking())
		without, _ := prepare(t, claudeResumeProvider(), asking())
		if with.cfg.Env["BEADS_DIR"] != "/answered" {
			t.Fatalf("env %v: want the answer's", with.cfg.Env)
		}
		if with.coreHash != without.coreHash || with.launchHash != without.launchHash || with.provisionHash != without.provisionHash || with.liveHash != without.liveHash {
			t.Fatal("the answered env changed a config fingerprint")
		}
	})
}

func TestV2StartAsksTheProviderForItsTranscriptRoot(t *testing.T) {
	workDir := t.TempDir()
	holds, empty := claudeRoots(t, workDir)
	const old = "/old/home/k-1.jsonl"
	launch := func(t *testing.T, p *rootProbe, meta ...string) (*txKit, runtime.Config) {
		t.Helper()
		k, leaf := launchKit(t, "asleep", append([]string{"continuation_epoch", "5"}, meta...)...)
		k.p.Clock.(*fakePlannerClock).auto = true // the stale-key wait
		row := k.p.World.Census.Rows[k.it.Key]
		tp := TemplateParams{TemplateName: "worker", Command: "claude", Prompt: "the prompt", WorkDir: workDir, ResolvedProvider: p.provider}
		k.p.World.Templates = &templateMemo{entries: map[templateMemoKey]templateResolution{templateMemoKeyOf(row.Info): {TP: tp}}}
		// The probe records "locked" if it runs inside the row's mutation lock.
		orig := withRowMutationLock
		withRowMutationLock = func(id string, fn func() error) error {
			return orig(id, func() error {
				p.write("locked", "")
				defer os.Remove(filepath.Join(p.dir, "locked")) //nolint:errcheck // the next probe would say so
				return fn()
			})
		}
		t.Cleanup(func() { withRowMutationLock = orig })
		if s := k.runKind(); s.Outcome != settledLanded || len(leaf.cfgs) != 1 {
			t.Fatalf("settlement %+v, %d starts: want one landed", s, len(leaf.cfgs))
		}
		return k, leaf.cfgs[0]
	}
	committed := []string{"session_key", "k-1", "started_config_hash", "h-1"}

	t.Run("present", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(holds, old)
		k, cfg := launch(t, p, committed...)
		if !strings.Contains(cfg.Command, "--resume k-1") || k.meta("session_key") != "k-1" || k.meta("continuation_epoch") != "5" || cfg.Env["ACCOUNT_HOME"] != probedEnvValue {
			t.Fatalf("command %q, key %q, env %v: want k-1 resumed with the answer's env", cfg.Command, k.meta("session_key"), cfg.Env)
		}
		if p.asked() != "k-1" {
			t.Fatalf("asked %q, want k-1 once, outside the mutation lock", p.asked())
		}
	})
	t.Run("absent", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(empty, old)
		k, cfg := launch(t, p, committed...)
		key := k.meta("session_key")
		if key == "" || key == "k-1" || k.meta("continuation_epoch") != "6" || !strings.Contains(cfg.Command, "--session-id "+key) {
			t.Fatalf("command %q, key %q, epoch %q: want a fresh start under a new key", cfg.Command, key, k.meta("continuation_epoch"))
		}
		if !strings.Contains(cfg.PromptSuffix, old+" (read only)") || cfg.Env["ACCOUNT_HOME"] != probedEnvValue {
			t.Fatalf("prompt %q, env %v: want the old transcript and the answer's env", cfg.PromptSuffix, cfg.Env)
		}
	})
	t.Run("failed", func(t *testing.T) {
		p := newRootProbe(t)
		p.fails()
		captureLog(t)
		if k, cfg := launch(t, p, committed...); strings.Contains(cfg.Command, "k-1") || k.meta("session_key") == "k-1" {
			t.Fatalf("command %q, key %q: want a fresh start", cfg.Command, k.meta("session_key"))
		}
	})
	t.Run("no key", func(t *testing.T) {
		p := newRootProbe(t)
		p.answers(holds, old)
		if _, cfg := launch(t, p); strings.Contains(cfg.Command, "--resume") || p.asked() != "" {
			t.Fatalf("command %q, asked %q: want a fresh start with no probe", cfg.Command, p.asked())
		}
	})
}

func TestV2RelaunchAsksTheProviderForItsTranscriptRoot(t *testing.T) {
	workDir := t.TempDir()
	holds, empty := claudeRoots(t, workDir)
	for name, root := range map[string]string{"present": holds, "absent": empty} {
		t.Run(name, func(t *testing.T) {
			p := newRootProbe(t)
			p.answers(root, "")
			tp := TemplateParams{TemplateName: "worker", Command: "claude", WorkDir: workDir, ResolvedProvider: p.provider}
			first, _ := baselineCase(t, livenessAlive, desireKeep, nil, "state", "active")
			cfg := sessionCoreConfigForHashInfo(tp, first.w.Census.Rows[first.k].Info)
			c, _ := baselineCase(t, livenessAlive, desireKeep, nil, "state", "active", "session_key", "k-1",
				"started_config_hash", runtime.FingerprintVersion+":stale", "started_provision_hash", runtime.ProvisionFingerprint(cfg), "started_launch_hash", runtime.FingerprintVersion+":old-launch")
			row := c.w.Census.Rows[c.k].Info
			leaf := runtime.NewFake()
			if err := leaf.Start(t.Context(), "s-heal", runtime.Config{}); err != nil {
				t.Fatal(err)
			}
			c.w.Env = &reconcileEnv{Cfg: workerCity(1)}
			work := beads.NewMemStore()
			reads := effectReads{city: c.store, legs: testWorkLegs(workDir, c.w.Env.Cfg, work, nil).readOnly()}
			out, err := relaunchCall(t.Context(), txCaps{reads: reads}, relaunchPlan{w: c.w, row: row, tp: tp, hash: sessionCoreConfigForHashInfo(tp, row), name: "s-heal", leaf: leaf, now: gatherNow})
			if err != nil || out.OK != (root == holds) || p.asked() != "k-1" {
				t.Fatalf("relaunched %+v (%v), asked %q: want a warm relaunch only where the conversation is", out, err, p.asked())
			}
			if out.OK {
				if rc := leaf.LastRelaunchConfig("s-heal"); !strings.Contains(rc.Command, "--resume k-1") || rc.Env["ACCOUNT_HOME"] != probedEnvValue {
					t.Fatalf("relaunch command %q env %v", rc.Command, rc.Env)
				}
			}
		})
	}
}

// Kills a wake failure that reads the roots gc knows for a provider that
// names its own: the conversation is there for the next start to ask about.
func TestWakeFailureKeepsAKeyItsProviderAnswersFor(t *testing.T) {
	info := session.Info{ID: "gc-1", SessionKey: "k-1", StartedConfigHash: "h-1", Provider: "claude", WorkDir: t.TempDir()}
	t.Setenv("HOME", t.TempDir())
	for _, asks := range []bool{true, false} {
		store := beads.NewMemStoreFrom(0, []beads.Bead{poolRow("gc-1", "worker", 1, "creating")}, nil)
		got := recordWakeFailure(info, nil, sessionFrontDoor(store), &clock.Fake{Time: gatherNow}, "worker", resumeFailure{asks: asks}, nil)
		if kept := got.SessionKey == "k-1"; kept != asks {
			t.Fatalf("asks %v: key kept %v", asks, kept)
		}
		tp := TemplateParams{TemplateName: "worker", ResolvedProvider: claudeResumeProvider()}
		if asks {
			tp.ResolvedProvider.TranscriptProbeCommand = "true"
		}
		if read := readStartFailure(context.Background(), txCaps{}, startFailure{cause: causeStartError, row: info, launch: tp}); read.keeps != asks {
			t.Fatalf("asks %v: v2 keeps %v", asks, read.keeps)
		}
	}
}

// The legacy launch-drift relaunch asks too: it keeps the conversation only
// where the answered root holds it, and otherwise relaunches under a new key
// and names the old transcript.
func TestLegacyRelaunchAsksTheProviderForItsTranscriptRoot(t *testing.T) {
	const old = "/old/home/warm-conversation.jsonl"
	workDir := t.TempDir()
	holds, empty := claudeRoots(t, workDir)
	dir := filepath.Join(holds, sessionlog.ProjectSlug(workDir))
	if err := os.Rename(filepath.Join(dir, "k-1.jsonl"), filepath.Join(dir, "warm-conversation.jsonl")); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"present": holds, "absent": empty} {
		t.Run(name, func(t *testing.T) {
			p := newRootProbe(t)
			p.answers(root, old)
			env := newReconcilerTestEnv(t)
			tp, row := seedLaunchDriftResumeSession(t, env, p.provider, nil)
			tp.WorkDir = workDir
			env.desiredState["worker"] = tp
			env.reconcile([]beads.Bead{row})

			rc := env.sp.LastRelaunchConfig("worker")
			if rc == nil || p.asked() != "warm-conversation" {
				t.Fatalf("relaunch %v, asked %q; stderr=%s", rc, p.asked(), env.stderr.String())
			}
			got, err := env.store.Get(row.ID)
			if err != nil {
				t.Fatal(err)
			}
			key, resumed := got.Metadata["session_key"], strings.Contains(rc.Command, "--resume warm-conversation")
			fresh := key != "" && key != "warm-conversation" && strings.Contains(rc.Command, "--session-id "+key) && strings.Contains(rc.PromptSuffix, old+" (read only)")
			if rc.Env["ACCOUNT_HOME"] != probedEnvValue || resumed != (root == holds) || fresh != (root == empty) {
				t.Fatalf("relaunch command %q prompt %q env %v, stored key %q", rc.Command, rc.PromptSuffix, rc.Env, key)
			}
		})
	}
}
