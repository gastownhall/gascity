package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
)

// primeHookPollerRecorder stands in for startNudgePoller so a test can assert
// whether a prime hook started a nudge poller.
type primeHookPollerRecorder struct {
	mu    sync.Mutex
	calls int
}

func (r *primeHookPollerRecorder) record(string, string, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return nil
}

func (r *primeHookPollerRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// primeHookIdentityFixture is a file-backed city with a live named worker
// session and two configured rigs, the shape the prime-hook identity guard
// tests need: one rig the inherited environment belongs to, one the provider
// cwd can disagree with.
type primeHookIdentityFixture struct {
	cityDir   string
	rigA      string
	rigB      string
	sessionID string
	poller    *primeHookPollerRecorder
}

func newPrimeHookIdentityFixture(t *testing.T) *primeHookIdentityFixture {
	t.Helper()
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_MAIL", "")
	t.Setenv("GC_INJECT_CONTEXT", "")

	cityDir := t.TempDir()
	writePrimeHookIdentityFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]

[beads]
provider = "file"

[[agent]]
name = "worker"
prompt_template = "prompts/worker.md"

[[rigs]]
name = "rig-a"

[[rigs]]
name = "rig-b"
`)
	writePrimeHookIdentityFile(t, filepath.Join(cityDir, ".gc", "site.toml"), `
workspace_name = "guard-city"

[[rig]]
name = "rig-a"
path = "./rigs/rig-a"

[[rig]]
name = "rig-b"
path = "./rigs/rig-b"
`)
	writePrimeHookIdentityFile(t, filepath.Join(cityDir, "prompts", "worker.md"), "GUARD-CITY-WORKER-PROMPT for {{ .AgentName }}\n")
	for _, dir := range []string{
		filepath.Join(cityDir, "rigs", "rig-a", "work"),
		filepath.Join(cityDir, "rigs", "rig-b", "work"),
		filepath.Join(cityDir, ".gc", "worktrees", "rig-b", "p1"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}

	f := &primeHookIdentityFixture{
		cityDir: cityDir,
		rigA:    filepath.Join(cityDir, "rigs", "rig-a"),
		rigB:    filepath.Join(cityDir, "rigs", "rig-b"),
	}
	f.poller = &primeHookPollerRecorder{}
	prevPoller := startNudgePoller
	startNudgePoller = f.poller.record
	t.Cleanup(func() { startNudgePoller = prevPoller })
	prevMail := mailInjectProbeClient
	mailInjectProbeClient = func(string) *api.Client { return nil }
	t.Cleanup(func() { mailInjectProbeClient = prevMail })
	prevStep := activeWorkStepAPIClient
	activeWorkStepAPIClient = func(string) (*api.Client, string) { return nil, "controller-down" }
	t.Cleanup(func() { activeWorkStepAPIClient = prevStep })

	// Identity A: fully managed, with a live session bead.
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_ALIAS", "worker")
	t.Setenv("GC_AGENT", "worker")
	t.Setenv("GC_TEMPLATE", "worker")
	t.Setenv("GC_SESSION_NAME", "guard-city--worker")
	f.sessionID = createPrimeHookIdentitySession(t, cityDir, "guard-city--worker", "worker")
	t.Setenv("GC_SESSION_ID", f.sessionID)
	t.Setenv(managedSessionHookEnv, "1")
	t.Setenv("GC_HOOK_SOURCE", "startup")
	return f
}

func writePrimeHookIdentityFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", path, err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// createPrimeHookIdentitySession is createPrimeHookSession with a provider
// stamp, so the stdin session id of a hook payload is one the provider-key
// write path accepts (claude accepts hook-stdin session ids).
func createPrimeHookIdentitySession(t *testing.T, cityDir, sessionName, template string) string {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%s): %v", cityDir, err)
	}
	created, err := store.Create(beads.Bead{
		Title:  sessionName,
		Status: "open",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:" + template},
		Metadata: map[string]string{
			"agent_name":   template,
			"session_name": sessionName,
			"state":        "active",
			"template":     template,
			"provider":     "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create(session %s): %v", sessionName, err)
	}
	if strings.TrimSpace(created.ID) == "" {
		t.Fatalf("Create(session %s) returned empty ID", sessionName)
	}
	resetHookBudgetProcessState(t)
	return created.ID
}

// primeHookIdentityPayload builds a hook payload whose cwd is the provider's
// attestation of where this session started, carrying a foreign provider
// session id the way a background session dispatched by another identity does.
func primeHookIdentityPayload(t *testing.T, cwd string) string {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"cwd": cwd, "session_id": "prov-b"})
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}

// decodePrimeHookCodexContext runs a codex-format hook prime and returns its
// additionalContext field.
func decodePrimeHookCodexContext(t *testing.T, stdout, stderr *bytes.Buffer) string {
	t.Helper()
	code := doPrimeWithHookFormat(nil, stdout, stderr, true, hookOutputFormatCodex, false)
	if code != 0 {
		t.Fatalf("doPrimeWithHookFormat() = %d, want 0; stderr=%q", code, stderr.String())
	}
	var out struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("hook output is not JSON: %v; stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
	return out.HookSpecificOutput.AdditionalContext
}

// TestPrimeHookIdentityMismatchWithholdsForeignIdentity covers AC-1 of the
// prime-hook identity guard (#5682): a managed hook environment whose GC_DIR
// is inside rig A's checkout, with a live session bead, whose payload cwd is
// inside rig B's checkout. The hook must exit 0 and its context must be the
// identity-mismatch notice — naming the environment identity, the cwd and
// both scopes — with no beacon, rendered prompt, mail or step-reminder text.
func TestPrimeHookIdentityMismatchWithholdsForeignIdentity(t *testing.T) {
	for _, shape := range []struct {
		name  string
		event string
	}{
		{name: "session_start", event: "SessionStart"},
		{name: "eventless", event: ""},
	} {
		t.Run(shape.name, func(t *testing.T) {
			f := newPrimeHookIdentityFixture(t)
			t.Setenv("GC_DIR", filepath.Join(f.rigA, "work"))
			if shape.event != "" {
				t.Setenv("GC_HOOK_EVENT_NAME", shape.event)
			}
			foreign := filepath.Join(f.rigB, "work")
			withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, foreign))

			var stdout, stderr bytes.Buffer
			context := decodePrimeHookCodexContext(t, &stdout, &stderr)

			// The notice names the identity, both directories and both scopes.
			for _, want := range []string{
				"withheld",
				"worker",
				filepath.Join(f.rigA, "work"),
				foreign,
				`rig "rig-a"`,
				`rig "rig-b"`,
			} {
				if !strings.Contains(context, want) {
					t.Fatalf("additionalContext = %q, want substring %q", context, want)
				}
			}
			// No identity-bound content: no role prompt, no beacon, no mail
			// or step-reminder block.
			for _, banned := range []string{
				"GUARD-CITY-WORKER-PROMPT",
				"[guard-city]",
				"<system-reminder>",
				"Your current active work assignment",
			} {
				if strings.Contains(context, banned) {
					t.Fatalf("additionalContext = %q, want no %q", context, banned)
				}
			}
			if !strings.Contains(stderr.String(), "identity mismatch") {
				t.Fatalf("stderr = %q, want the mismatch diagnostic", stderr.String())
			}
			// The guard runs before the nudge poller start, so a refused hook
			// must not have started one (asserted per side effect in AC-2's
			// test; pinned here as part of the refusal contract).
			if got := f.poller.count(); got != 0 {
				t.Fatalf("nudge poller started %d time(s) for a refused hook, want 0", got)
			}
		})
	}
}

// TestPrimeHookIdentityMismatchWithholdsSessionSideEffects covers AC-2: given
// the AC-1 mismatch, an empty session_key on A's session bead and an unread
// auto-handoff addressed to A, the hook — run as SessionStart and again as an
// event-less hook — must leave the bead's session_key empty, neither inject
// nor archive the handoff, and start no nudge poller.
func TestPrimeHookIdentityMismatchWithholdsSessionSideEffects(t *testing.T) {
	for _, shape := range []struct {
		name  string
		event string
	}{
		{name: "session_start", event: "SessionStart"},
		{name: "eventless", event: ""},
	} {
		t.Run(shape.name, func(t *testing.T) {
			f := newPrimeHookIdentityFixture(t)
			t.Setenv("GC_DIR", filepath.Join(f.rigA, "work"))
			if shape.event != "" {
				t.Setenv("GC_HOOK_EVENT_NAME", shape.event)
			}

			// An unread durable auto-handoff addressed to the environment
			// identity, the way a recycled successor would find one.
			var hOut, hErr bytes.Buffer
			if code := handoffForTest([]string{"context cycle"}, "", true, &hOut, &hErr); code != 0 {
				t.Fatalf("gc handoff --auto = %d; stderr=%s", code, hErr.String())
			}
			handoffIDs := openMessageIDs(t, f.cityDir)
			if len(handoffIDs) == 0 {
				t.Fatal("seeding the auto-handoff created no open message bead")
			}
			resetHookBudgetProcessState(t)

			foreign := filepath.Join(f.rigB, "work")
			withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, foreign))
			var stdout, stderr bytes.Buffer
			context := decodePrimeHookCodexContext(t, &stdout, &stderr)
			if strings.Contains(context, "context cycle") {
				t.Fatalf("additionalContext = %q, want the withheld handoff body absent", context)
			}

			if got := f.poller.count(); got != 0 {
				t.Fatalf("nudge poller started %d time(s) for a refused hook, want 0", got)
			}
			store, err := openCityStoreAt(f.cityDir)
			if err != nil {
				t.Fatalf("openCityStoreAt(%s): %v", f.cityDir, err)
			}
			bead, err := store.Get(f.sessionID)
			if err != nil {
				t.Fatalf("Get(%s): %v", f.sessionID, err)
			}
			if key := strings.TrimSpace(bead.Metadata["session_key"]); key != "" {
				t.Fatalf("session bead session_key = %q, want it left empty", key)
			}
			stillOpen := openMessageIDs(t, f.cityDir)
			for _, id := range handoffIDs {
				if !slices.Contains(stillOpen, id) {
					t.Fatalf("auto-handoff %s was archived by a refused hook; want it neither injected nor archived", id)
				}
			}
		})
	}
}

// openMessageIDs lists the ids of the city store's open message beads.
func openMessageIDs(t *testing.T, cityDir string) []string {
	t.Helper()
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%s): %v", cityDir, err)
	}
	all, err := store.List(beads.ListQuery{Status: "open", TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		t.Fatalf("List open beads: %v", err)
	}
	var ids []string
	for _, b := range all {
		if b.Type == "message" {
			ids = append(ids, b.ID)
		}
	}
	return ids
}
