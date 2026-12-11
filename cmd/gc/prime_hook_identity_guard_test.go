package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/mail"
)

// primeIdentityAgent is the qualified identity the guard fixtures run as: a
// worker agent scoped to the rig named primeIdentityAgentRig.
const (
	primeIdentityAgentRig = "alpha"
	primeIdentityAgent    = primeIdentityAgentRig + "/worker"
	primeIdentitySession  = "alpha--worker"
	primeIdentityPrompt   = "ALPHA-ROLE-PROMPT"
)

// primeIdentityCity is a file-backed city with configured rigs, one live
// session for primeIdentityAgent, and the hook environment that session's
// launch projects. GC_DIR is left to each test. sessions is the session-class
// store the hook reads that session's row through.
type primeIdentityCity struct {
	cityDir   string
	rigDirs   map[string]string
	sessionID string
	sessions  beads.Store
	pollers   *primeIdentityPollerRecorder
}

// primeIdentityPollerRecorder counts nudge-poller starts.
type primeIdentityPollerRecorder struct {
	mu    sync.Mutex
	calls int
}

// newPrimeIdentityCity builds the city. rigPaths maps each rig name to its
// path relative to the city root ("." is the city root itself).
func newPrimeIdentityCity(t *testing.T, rigPaths map[string]string) primeIdentityCity {
	t.Helper()
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_MAIL", "")
	t.Setenv("GC_INJECT_CONTEXT", "")

	cityDir := t.TempDir()
	write := func(rel, data string) {
		t.Helper()
		path := filepath.Join(cityDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	names := make([]string, 0, len(rigPaths))
	for name := range rigPaths {
		names = append(names, name)
	}
	sort.Strings(names)
	var cityTOML, siteTOML strings.Builder
	cityTOML.WriteString("[workspace]\nname = \"prompt-city\"\n\n[beads]\nprovider = \"file\"\n")
	siteTOML.WriteString("workspace_name = \"prompt-city\"\n")
	rigDirs := make(map[string]string, len(rigPaths))
	for _, name := range names {
		rel := rigPaths[name]
		fmt.Fprintf(&cityTOML, "\n[[rigs]]\nname = %q\n", name)
		fmt.Fprintf(&siteTOML, "\n[[rig]]\nname = %q\npath = %q\n", name, rel)
		dir := filepath.Join(cityDir, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(rig %s): %v", name, err)
		}
		rigDirs[name] = dir
	}
	write("pack.toml", "[pack]\nname = \"prompt-city\"\nschema = 2\n")
	write("city.toml", cityTOML.String())
	write(".gc/site.toml", siteTOML.String())
	// start_command resolves the agent's provider, which the hook needs before
	// it starts the session's nudge poller: the poller start is a real side
	// effect of these hooks too.
	write("agents/worker/agent.toml", fmt.Sprintf("dir = %q\nprompt_template = \"agents/worker/prompt.template.md\"\nstart_command = \"true\"\n", primeIdentityAgentRig))
	write("agents/worker/prompt.template.md", primeIdentityPrompt+" for {{ .AgentName }}\n")

	// The session row is seeded, reset and read back through the session-class
	// store, where the hook reads and writes it (cliSessionStore); a city that
	// splits its sessions out keeps no session row in the work store
	// openCityStoreAt returns.
	sessions := openCitySessionStoreForTest(t, cityDir)
	session, err := sessions.Create(beads.Bead{
		Title:  primeIdentitySession,
		Status: "open",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:" + primeIdentityAgent},
		Metadata: map[string]string{
			"agent_name":   primeIdentityAgent,
			"session_name": primeIdentitySession,
			"state":        "active",
			"template":     primeIdentityAgent,
			// A codex session takes its provider key from the hook payload,
			// so the key write is a real side effect of every hook these
			// fixtures run.
			"provider_kind": "codex",
		},
	})
	if err != nil {
		t.Fatalf("Create(session %s): %v", primeIdentitySession, err)
	}
	sessionID := session.ID
	t.Setenv("GC_PROVIDER_SESSION_ID", "")
	t.Setenv("GEMINI_SESSION_ID", "")

	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_ALIAS", primeIdentityAgent)
	t.Setenv("GC_AGENT", primeIdentityAgent)
	t.Setenv("GC_TEMPLATE", primeIdentityAgent)
	t.Setenv("GC_SESSION_NAME", primeIdentitySession)
	t.Setenv("GC_SESSION_ID", sessionID)
	t.Setenv("GC_RIG", primeIdentityAgentRig)
	t.Setenv("GC_RIG_ROOT", rigDirs[primeIdentityAgentRig])
	t.Setenv(managedSessionHookEnv, "1")

	prevAPI := mailInjectProbeClient
	mailInjectProbeClient = func(string) *api.Client { return nil }
	t.Cleanup(func() { mailInjectProbeClient = prevAPI })
	prevStepAPI := activeWorkStepAPIClient
	activeWorkStepAPIClient = func(string) (*api.Client, string) { return nil, "controller-down" }
	t.Cleanup(func() { activeWorkStepAPIClient = prevStepAPI })
	pollers := &primeIdentityPollerRecorder{}
	prevPoller := startNudgePoller
	startNudgePoller = func(string, string, string) error {
		pollers.mu.Lock()
		pollers.calls++
		pollers.mu.Unlock()
		return nil
	}
	t.Cleanup(func() { startNudgePoller = prevPoller })

	return primeIdentityCity{cityDir: cityDir, rigDirs: rigDirs, sessionID: sessionID, sessions: sessions, pollers: pollers}
}

func (r *primeIdentityPollerRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// sessionKey reads the provider key on the identity's session row back
// through a newly opened session-class store, the store the hook writes it to.
func (c primeIdentityCity) sessionKey(t *testing.T) string {
	t.Helper()
	b, err := openCitySessionStoreForTest(t, c.cityDir).Get(c.sessionID)
	if err != nil {
		t.Fatalf("Get(session %s): %v", c.sessionID, err)
	}
	return strings.TrimSpace(b.Metadata["session_key"])
}

// mkdir creates a directory under the city and returns its absolute path.
func (c primeIdentityCity) mkdir(t *testing.T, rel string) string {
	t.Helper()
	dir := filepath.Join(c.cityDir, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", dir, err)
	}
	return dir
}

// primeIdentityHookPayload is one provider hook payload line.
func primeIdentityHookPayload(t *testing.T, event, cwd string) string {
	t.Helper()
	payload := map[string]string{"session_id": "prov-b"}
	if event != "" {
		payload["hook_event_name"] = event
		payload["source"] = "startup"
	}
	if cwd != "" {
		payload["cwd"] = cwd
	}
	line, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("Marshal payload: %v", err)
	}
	return string(line)
}

// runPrimeIdentityHook runs `gc prime --hook --hook-format codex` with one
// payload and returns the exit code, the decoded additionalContext (empty when
// the hook wrote nothing) and stderr.
func runPrimeIdentityHook(t *testing.T, payload string) (int, string, string) {
	t.Helper()
	resetHookBudgetProcessState(t)
	withPrimeHookStdinPayload(t, payload)
	var stdout, stderr bytes.Buffer
	code := doPrimeWithHookFormat(nil, &stdout, &stderr, true, hookOutputFormatCodex, false)
	if code != 0 || stdout.Len() == 0 {
		return code, "", stderr.String()
	}
	var got struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("hook output is not JSON: %v; stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
	return code, got.HookSpecificOutput.AdditionalContext, stderr.String()
}

// assertPrimeIdentityRefused checks that a hook context is the mismatch
// notice for hookCwd and carries none of the identity's prompt. The notice
// warns that later hooks may still deliver the identity's nudges and mail,
// since only this hook checks the scope.
func assertPrimeIdentityRefused(t *testing.T, code int, context, stderr, hookCwd string) {
	t.Helper()
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%q", code, stderr)
	}
	if strings.Contains(context, primeIdentityPrompt) {
		t.Fatalf("hook rendered %s's role prompt for a cwd in another scope:\n%s", primeIdentityAgent, context)
	}
	if strings.Contains(context, "[prompt-city]") {
		t.Fatalf("hook wrote %s's beacon for a cwd in another scope:\n%s", primeIdentityAgent, context)
	}
	for _, want := range []string{primeIdentityAgent, hookCwd, "identity mismatch", "may still deliver " + primeIdentityAgent + "'s queued nudges and mail", "should be stopped"} {
		if !strings.Contains(context, want) {
			t.Fatalf("hook context does not carry %q; want the identity-mismatch notice:\n%s", want, context)
		}
	}
	if !strings.Contains(stderr, "gc prime --hook: identity mismatch") {
		t.Fatalf("stderr = %q, want the identity-mismatch diagnostic", stderr)
	}
}

// TestPrimeHookIdentityMismatchRefusesForeignRigCwd covers AC-1: a managed,
// live identity whose GC_DIR is in rig alpha receives a hook payload whose cwd
// is in rig bravo — the shape of a shared provider daemon handing alpha's
// environment to bravo's background session (#5682). The hook must answer
// with the mismatch notice, not alpha's prompt.
func TestPrimeHookIdentityMismatchRefusesForeignRigCwd(t *testing.T) {
	c := newPrimeIdentityCity(t, map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"})
	t.Setenv("GC_DIR", c.rigDirs["alpha"])
	bravoCwd := c.mkdir(t, "rigs/bravo/work")

	code, context, stderr := runPrimeIdentityHook(t, primeIdentityHookPayload(t, "SessionStart", bravoCwd))
	assertPrimeIdentityRefused(t, code, context, stderr, bravoCwd)
	for _, want := range []string{`rig "alpha"`, `rig "bravo"`} {
		if !strings.Contains(context, want) {
			t.Fatalf("notice does not name scope %s:\n%s", want, context)
		}
	}
}

// TestPrimeHookIdentityMismatchWithholdsSessionSideEffects covers AC-2: on the
// AC-1 mismatch, neither a SessionStart nor an event-less hook writes the
// provider key onto the identity's session bead, consumes its handoff mail or
// starts its nudge poller. The same SessionStart hook from GC_DIR's own scope
// then does all three, so the checks read where the hook writes.
func TestPrimeHookIdentityMismatchWithholdsSessionSideEffects(t *testing.T) {
	c := newPrimeIdentityCity(t, map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"})
	t.Setenv("GC_DIR", c.rigDirs["alpha"])
	bravoCwd := c.mkdir(t, "rigs/bravo/work")
	// The handoff goes where `gc handoff` puts it and the hook reads it: the
	// mail-class store, addressed through the session-class store.
	mailStore := openCityMailStoreForTest(t, c.cityDir)
	handoff, ok := createHandoffMail(mailStore, c.sessions, events.Discard, c.sessionID, c.sessionID,
		[]string{"context cycle", "continue the durable task"}, "context cycle",
		[]string{mail.AutoHandoffLabel, mail.ArchiveAfterInjectLabel}, &bytes.Buffer{})
	if !ok {
		t.Fatal("createHandoffMail(auto) failed")
	}
	handoffState := func(label string) beads.Bead {
		t.Helper()
		b, err := mailStore.Get(handoff.ID)
		if err != nil {
			t.Fatalf("%s: Get(handoff): %v", label, err)
		}
		return b
	}

	for _, event := range []string{"SessionStart", ""} {
		code, context, stderr := runPrimeIdentityHook(t, primeIdentityHookPayload(t, event, bravoCwd))
		assertPrimeIdentityRefused(t, code, context, stderr, bravoCwd)
		if strings.Contains(context, handoff.ID) {
			t.Fatalf("event %q: hook injected %s's handoff %s:\n%s", event, primeIdentityAgent, handoff.ID, context)
		}
		if got := c.sessionKey(t); got != "" {
			t.Fatalf("event %q: session_key = %q, want empty: the foreign session's provider key was written onto %s's bead", event, got, primeIdentityAgent)
		}
		if b := handoffState("event " + event); b.Status != "open" || b.Metadata[mail.ReadMetadataKey] == "true" {
			t.Fatalf("event %q: handoff status=%q read=%q, want open and unread", event, b.Status, b.Metadata[mail.ReadMetadataKey])
		}
		if n := c.pollers.count(); n != 0 {
			t.Fatalf("event %q: started %d nudge pollers, want none", event, n)
		}
	}

	code, context, stderr := runPrimeIdentityHook(t, primeIdentityHookPayload(t, "SessionStart", c.rigDirs["alpha"]))
	if code != 0 || !strings.Contains(context, handoff.ID) {
		t.Fatalf("exit=%d stderr=%q: the hook from GC_DIR's scope did not inject the handoff %s:\n%s", code, stderr, handoff.ID, context)
	}
	if got := c.sessionKey(t); got != "prov-b" {
		t.Fatalf("hook from GC_DIR's scope: session_key = %q, want prov-b", got)
	}
	if b := handoffState("hook from GC_DIR's scope"); b.Status == "open" && b.Metadata[mail.ReadMetadataKey] != "true" {
		t.Fatalf("hook from GC_DIR's scope left the handoff open and unread, want it consumed")
	}
	if n := c.pollers.count(); n == 0 {
		t.Fatal("hook from GC_DIR's scope started no nudge poller")
	}
}

// primeIdentityBeaconTime matches the hook beacon's timestamp, the one part of
// a prime hook's output that differs between two otherwise equal runs.
var primeIdentityBeaconTime = regexp.MustCompile(` • \S+`)

// primeIdentityOutcome is what one prime hook run produced: its context with
// the beacon timestamp blanked, and the side effects it left behind.
type primeIdentityOutcome struct {
	code       int
	context    string
	sessionKey string
	pollers    int
}

// runPrimeIdentityOutcome runs one hook from a clean side-effect slate and
// records its outcome.
func (c primeIdentityCity) runPrimeIdentityOutcome(t *testing.T, payload string) primeIdentityOutcome {
	t.Helper()
	if err := c.sessions.SetMetadata(c.sessionID, "session_key", ""); err != nil {
		t.Fatalf("clear session_key: %v", err)
	}
	c.pollers.mu.Lock()
	c.pollers.calls = 0
	c.pollers.mu.Unlock()
	code, context, stderr := runPrimeIdentityHook(t, payload)
	if strings.Contains(stderr, "identity mismatch") {
		t.Fatalf("hook reported an identity mismatch: %s", stderr)
	}
	return primeIdentityOutcome{
		code:       code,
		context:    primeIdentityBeaconTime.ReplaceAllString(context, " • <time>"),
		sessionKey: c.sessionKey(t),
		pollers:    c.pollers.count(),
	}
}

// assertPrimeIdentityCwdUnchanged checks that a hook whose payload cwd is cwd
// behaves exactly like the same hook without a cwd field, as SessionStart and
// as an event-less hook, and returns the outcomes it compared.
func (c primeIdentityCity) assertPrimeIdentityCwdUnchanged(t *testing.T, cwd string) []primeIdentityOutcome {
	t.Helper()
	var outcomes []primeIdentityOutcome
	for _, event := range []string{"SessionStart", ""} {
		without := c.runPrimeIdentityOutcome(t, primeIdentityHookPayload(t, event, ""))
		with := c.runPrimeIdentityOutcome(t, primeIdentityHookPayload(t, event, cwd))
		if with != without {
			t.Fatalf("event %q, cwd %s: outcome with cwd differs from the same hook without one:\nwith:    %+v\nwithout: %+v", event, cwd, with, without)
		}
		outcomes = append(outcomes, with)
	}
	return outcomes
}

// assertPrimeIdentityCwdInert checks that a hook whose payload cwd is cwd
// behaves exactly like the same hook without a cwd field, and primes the
// identity.
func (c primeIdentityCity) assertPrimeIdentityCwdInert(t *testing.T, cwd string) {
	t.Helper()
	for _, with := range c.assertPrimeIdentityCwdUnchanged(t, cwd) {
		if !strings.Contains(with.context, primeIdentityPrompt) || with.sessionKey != "prov-b" {
			t.Fatalf("cwd %s: hook did not prime %s (session_key %q):\n%s", cwd, primeIdentityAgent, with.sessionKey, with.context)
		}
	}
}

// TestPrimeHookIdentityMatchingCwdIsInert covers AC-3: a payload cwd naming
// GC_DIR's own directory — a rig checkout, a rig worktree, the city root, or a
// directory outside the city — changes nothing about the hook.
func TestPrimeHookIdentityMatchingCwdIsInert(t *testing.T) {
	outside := t.TempDir()
	cases := []struct {
		name string
		dir  func(c primeIdentityCity) string
	}{
		{name: "rig checkout", dir: func(c primeIdentityCity) string { return c.rigDirs["alpha"] }},
		{name: "rig worktree", dir: func(c primeIdentityCity) string { return c.mkdir(t, ".gc/worktrees/alpha/worker-1") }},
		{name: "city root", dir: func(c primeIdentityCity) string { return c.cityDir }},
		{name: "outside the city", dir: func(primeIdentityCity) string { return outside }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newPrimeIdentityCity(t, map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"})
			dir := tc.dir(c)
			t.Setenv("GC_DIR", dir)
			c.assertPrimeIdentityCwdInert(t, dir)
		})
	}
}

// TestPrimeHookIdentitySymlinkedSpellingIsInert covers AC-4: GC_DIR spelled
// through a symlinked prefix and a payload cwd naming the same directory by its
// physical path, or the reverse, is no mismatch.
func TestPrimeHookIdentitySymlinkedSpellingIsInert(t *testing.T) {
	for _, tc := range []struct {
		name           string
		gcDirViaLink   bool
		hookCwdViaLink bool
	}{
		{name: "GC_DIR via symlink", gcDirViaLink: true},
		{name: "hook cwd via symlink", hookCwdViaLink: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newPrimeIdentityCity(t, map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"})
			link := filepath.Join(t.TempDir(), "city-link")
			if err := os.Symlink(c.cityDir, link); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			physical := c.mkdir(t, "rigs/alpha/src")
			viaLink := filepath.Join(link, "rigs", "alpha", "src")
			gcDir, hookCwd := physical, physical
			if tc.gcDirViaLink {
				gcDir = viaLink
			}
			if tc.hookCwdViaLink {
				hookCwd = viaLink
			}
			t.Setenv("GC_DIR", gcDir)
			c.assertPrimeIdentityCwdInert(t, hookCwd)
		})
	}
}

// TestPrimeHookIdentityNestedRigCwdRefused covers AC-5: a city-level identity
// — one whose rig's checkout is the city root, or whose GC_DIR is the city
// root — cannot launder a nested rig's checkout or that rig's worktrees.
func TestPrimeHookIdentityNestedRigCwdRefused(t *testing.T) {
	for _, tc := range []struct {
		name     string
		alphaDir string
		gcDir    string
		cwd      string
	}{
		{name: "rig at city root, nested rig checkout", alphaDir: ".", gcDir: "src", cwd: "rigs/bravo/work"},
		{name: "rig at city root, nested rig worktree", alphaDir: ".", gcDir: "src", cwd: ".gc/worktrees/bravo/p1"},
		{name: "GC_DIR at city root, rig checkout", alphaDir: "rigs/alpha", gcDir: ".", cwd: "rigs/bravo/work"},
		{name: "GC_DIR at city root, rig worktree", alphaDir: "rigs/alpha", gcDir: ".", cwd: ".gc/worktrees/bravo/p1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newPrimeIdentityCity(t, map[string]string{"alpha": tc.alphaDir, "bravo": "rigs/bravo"})
			t.Setenv("GC_DIR", c.mkdir(t, tc.gcDir))
			cwd := c.mkdir(t, tc.cwd)
			code, context, stderr := runPrimeIdentityHook(t, primeIdentityHookPayload(t, "SessionStart", cwd))
			assertPrimeIdentityRefused(t, code, context, stderr, cwd)
			if !strings.Contains(context, `rig "bravo"`) {
				t.Fatalf("notice does not attribute the cwd to rig bravo:\n%s", context)
			}
		})
	}
}

// TestPrimeHookIdentityCityCwdRefusedForRigIdentity covers AC-6: an identity
// whose GC_DIR is in rig alpha is refused for a cwd inside the city but outside
// every rig checkout, rig worktree root and redirect-bound directory. A
// directory whose .beads redirect binds it to rig alpha is alpha's, not the
// city's, so it primes normally.
func TestPrimeHookIdentityCityCwdRefusedForRigIdentity(t *testing.T) {
	t.Run("city directory", func(t *testing.T) {
		c := newPrimeIdentityCity(t, map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"})
		t.Setenv("GC_DIR", c.rigDirs["alpha"])
		cwd := c.mkdir(t, ".gc/agents/helper")
		code, context, stderr := runPrimeIdentityHook(t, primeIdentityHookPayload(t, "SessionStart", cwd))
		assertPrimeIdentityRefused(t, code, context, stderr, cwd)
		if !strings.Contains(context, "the city outside its rigs") {
			t.Fatalf("notice does not attribute the cwd to the city:\n%s", context)
		}
	})
	t.Run("redirect-bound directory", func(t *testing.T) {
		c := newPrimeIdentityCity(t, map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"})
		t.Setenv("GC_DIR", c.rigDirs["alpha"])
		bound := c.mkdir(t, "tools/.beads")
		if err := os.WriteFile(filepath.Join(bound, "redirect"), []byte(filepath.Join(c.rigDirs["alpha"], ".beads")+"\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(redirect): %v", err)
		}
		c.assertPrimeIdentityCwdInert(t, c.mkdir(t, "tools/helper"))
	})
}

// TestPrimeHookIdentityGuardWithoutOpinionIsInert covers AC-7: without a
// payload cwd, with a cwd outside the city and its rigs, with an empty GC_DIR,
// or with a city that cannot be resolved or loaded, the hook behaves as it does
// without the guard; explicit `gc prime` never consults the payload.
func TestPrimeHookIdentityGuardWithoutOpinionIsInert(t *testing.T) {
	rigs := map[string]string{"alpha": "rigs/alpha", "bravo": "rigs/bravo"}
	t.Run("no payload cwd", func(t *testing.T) {
		c := newPrimeIdentityCity(t, rigs)
		t.Setenv("GC_DIR", c.rigDirs["alpha"])
		code, context, stderr := runPrimeIdentityHook(t, primeIdentityHookPayload(t, "SessionStart", ""))
		if code != 0 || !strings.Contains(context, primeIdentityPrompt) || strings.Contains(stderr, "identity mismatch") {
			t.Fatalf("exit=%d stderr=%q: hook without a cwd did not prime %s:\n%s", code, stderr, primeIdentityAgent, context)
		}
	})
	t.Run("cwd outside the city", func(t *testing.T) {
		c := newPrimeIdentityCity(t, rigs)
		t.Setenv("GC_DIR", c.rigDirs["alpha"])
		c.assertPrimeIdentityCwdInert(t, t.TempDir())
	})
	t.Run("empty GC_DIR", func(t *testing.T) {
		c := newPrimeIdentityCity(t, rigs)
		t.Setenv("GC_DIR", "")
		c.assertPrimeIdentityCwdInert(t, c.mkdir(t, "rigs/bravo/work"))
	})
	t.Run("city cannot be loaded", func(t *testing.T) {
		c := newPrimeIdentityCity(t, rigs)
		t.Setenv("GC_DIR", c.rigDirs["alpha"])
		bravoCwd := c.mkdir(t, "rigs/bravo/work")
		if err := os.WriteFile(filepath.Join(c.cityDir, "city.toml"), []byte("[workspace\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(city.toml): %v", err)
		}
		c.assertPrimeIdentityCwdUnchanged(t, bravoCwd)
	})
	t.Run("city cannot be resolved", func(t *testing.T) {
		c := newPrimeIdentityCity(t, rigs)
		bravoCwd := c.mkdir(t, "rigs/bravo/work")
		t.Setenv("GC_DIR", t.TempDir())
		for _, key := range []string{"GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_RIG", "GC_RIG_ROOT"} {
			t.Setenv(key, "")
		}
		if resolved, err := resolveCity(); err == nil {
			t.Fatalf("test requires city resolution to fail, resolved %q", resolved)
		}
		c.assertPrimeIdentityCwdUnchanged(t, bravoCwd)
	})
	t.Run("explicit gc prime", func(t *testing.T) {
		c := newPrimeIdentityCity(t, rigs)
		t.Setenv("GC_DIR", c.rigDirs["alpha"])
		withPrimeHookStdinPayload(t, primeIdentityHookPayload(t, "SessionStart", c.mkdir(t, "rigs/bravo/work")))
		var stdout, stderr bytes.Buffer
		if code := doPrimeWithHookFormat(nil, &stdout, &stderr, false, "", false); code != 0 {
			t.Fatalf("gc prime = %d; stderr=%q", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), primeIdentityPrompt) || strings.Contains(stderr.String(), "identity mismatch") {
			t.Fatalf("explicit gc prime did not render %s's prompt; stderr=%q\n%s", primeIdentityAgent, stderr.String(), stdout.String())
		}
	})
}
