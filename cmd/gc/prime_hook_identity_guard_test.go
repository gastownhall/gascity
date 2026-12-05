package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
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

// primeHookBeaconTimestampRe matches the timestamp in the prime beacon line,
// the only legitimately volatile part of two otherwise equal hook outputs.
var primeHookBeaconTimestampRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`)

// primeHookNormalizeHookOutput scrubs the beacon timestamp and one fixture's
// city directory so hook outputs from two fixtures can be compared.
func primeHookNormalizeHookOutput(out, cityDir string) string {
	normalized := primeHookBeaconTimestampRe.ReplaceAllString(out, "<ts>")
	return strings.ReplaceAll(normalized, cityDir, "<city>")
}

// TestPrimeHookMatchingCwdPrimesLikeNoCwd covers AC-3: a payload cwd equal to
// the environment's GC_DIR — inside a rig checkout, under a rig worktree
// root, at the city root, or outside the city and its rigs — must prime
// exactly as the same invocation without a cwd field: same output (beacon
// timestamp and fixture paths aside), the provider session key persisted, and
// no mismatch diagnostic. A non-regression criterion: it pins today's
// behavior against a guard that compares paths naively instead of scopes.
func TestPrimeHookMatchingCwdPrimesLikeNoCwd(t *testing.T) {
	for _, tc := range []struct{ name string }{
		{name: "rig checkout"},
		{name: "rig worktree"},
		{name: "city root"},
		{name: "outside the city and its rigs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(withCwd bool) (context, stderrOut, sessionKey, cityDir string) {
				f := newPrimeHookIdentityFixture(t)
				var dir string
				switch tc.name {
				case "rig checkout":
					dir = filepath.Join(f.rigA, "work")
				case "rig worktree":
					dir = filepath.Join(f.cityDir, ".gc", "worktrees", "rig-b", "p1")
				case "city root":
					dir = f.cityDir
				default:
					dir = t.TempDir()
				}
				t.Setenv("GC_DIR", dir)
				t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
				payload := map[string]string{"session_id": "prov-b"}
				if withCwd {
					payload["cwd"] = dir
				}
				raw, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				withPrimeHookStdinPayload(t, string(raw))
				var stdout, stderr bytes.Buffer
				context = decodePrimeHookCodexContext(t, &stdout, &stderr)
				stderrOut = stderr.String()
				store, err := openCityStoreAt(f.cityDir)
				if err != nil {
					t.Fatalf("openCityStoreAt(%s): %v", f.cityDir, err)
				}
				bead, err := store.Get(f.sessionID)
				if err != nil {
					t.Fatalf("Get(%s): %v", f.sessionID, err)
				}
				return context, stderrOut, strings.TrimSpace(bead.Metadata["session_key"]), f.cityDir
			}
			withCtx, withErr, withKey, withCity := run(true)
			withoutCtx, withoutErr, withoutKey, withoutCity := run(false)

			if !strings.Contains(withCtx, "GUARD-CITY-WORKER-PROMPT") {
				t.Fatalf("additionalContext = %q, want the role prompt (primed normally)", withCtx)
			}
			for _, side := range []struct {
				name   string
				stderr string
			}{{"with", withErr}, {"without", withoutErr}} {
				if strings.Contains(side.stderr, "identity mismatch") {
					t.Fatalf("%s-cwd stderr = %q, want no mismatch for a matching cwd", side.name, side.stderr)
				}
			}
			if withKey != "prov-b" || withoutKey != "prov-b" {
				t.Fatalf("session_key = %q (with cwd) / %q (without), want prov-b persisted both times", withKey, withoutKey)
			}
			if got, want := primeHookNormalizeHookOutput(withCtx, withCity), primeHookNormalizeHookOutput(withoutCtx, withoutCity); got != want {
				t.Fatalf("hook output with a matching cwd differs from the same invocation without one:\nwith:    %q\nwithout: %q", got, want)
			}
		})
	}
}

// TestPrimeHookSymlinkedSelfDirNoMismatch covers AC-4: GC_DIR spelled through
// a symlinked path prefix with a payload cwd that is the physical path of the
// same directory — or the reverse — must not report an identity mismatch and
// must prime the agent normally. Non-regression criterion, like AC-3: the
// guard classifies scopes, not path spellings.
func TestPrimeHookSymlinkedSelfDirNoMismatch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		selfLink bool
	}{
		{name: "self through symlink, cwd physical", selfLink: true},
		{name: "self physical, cwd through symlink", selfLink: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPrimeHookIdentityFixture(t)
			physical := filepath.Join(f.rigA, "work")
			linkRoot := t.TempDir()
			link := filepath.Join(linkRoot, "rig-a-link")
			if err := os.Symlink(f.rigA, link); err != nil {
				t.Skipf("symlink: %v", err)
			}
			t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
			if tc.selfLink {
				t.Setenv("GC_DIR", filepath.Join(link, "work"))
				withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, physical))
			} else {
				t.Setenv("GC_DIR", physical)
				withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, filepath.Join(link, "work")))
			}
			var stdout, stderr bytes.Buffer
			context := decodePrimeHookCodexContext(t, &stdout, &stderr)
			if !strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") {
				t.Fatalf("additionalContext = %q, want the agent primed normally", context)
			}
			if strings.Contains(stderr.String(), "identity mismatch") {
				t.Fatalf("stderr = %q, want no mismatch for symlink spellings of one directory", stderr.String())
			}
			store, err := openCityStoreAt(f.cityDir)
			if err != nil {
				t.Fatalf("openCityStoreAt(%s): %v", f.cityDir, err)
			}
			bead, err := store.Get(f.sessionID)
			if err != nil {
				t.Fatalf("Get(%s): %v", f.sessionID, err)
			}
			if key := strings.TrimSpace(bead.Metadata["session_key"]); key != "prov-b" {
				t.Fatalf("session bead session_key = %q, want the provider key persisted", key)
			}
		})
	}
}

// TestPrimeHookCitySelfDirForeignRigCwdMismatch covers AC-5: an environment
// whose gc directory sits in a rig rooted at the city itself (a nested rig B
// declaring a longer path wins the cwd's scope), or at the city root, must
// refuse a hook whose cwd is inside rig B's checkout or one of rig B's
// worktrees.
func TestPrimeHookCitySelfDirForeignRigCwdMismatch(t *testing.T) {
	t.Run("rig a rooted at the city, rig b nested inside", func(t *testing.T) {
		f := newPrimeHookIdentityFixture(t)
		// Rebind rig-a to the city root and rig-b to a nested checkout, the
		// layout where one rig's checkout is the whole city.
		writePrimeHookIdentityFile(t, filepath.Join(f.cityDir, ".gc", "site.toml"), `
workspace_name = "guard-city"

[[rig]]
name = "rig-a"
path = "."

[[rig]]
name = "rig-b"
path = "./nested/rig-b"
`)
		for _, dir := range []string{
			filepath.Join(f.cityDir, "nested", "rig-b", "w"),
			filepath.Join(f.cityDir, "docs"),
		} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%s): %v", dir, err)
			}
		}
		selfDir := filepath.Join(f.cityDir, "docs")
		foreign := filepath.Join(f.cityDir, "nested", "rig-b", "w")
		t.Setenv("GC_DIR", selfDir)
		t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
		withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, foreign))

		var stdout, stderr bytes.Buffer
		context := decodePrimeHookCodexContext(t, &stdout, &stderr)
		for _, want := range []string{
			"withheld",
			selfDir,
			foreign,
			`rig "rig-a"`,
			`rig "rig-b"`,
		} {
			if !strings.Contains(context, want) {
				t.Fatalf("additionalContext = %q, want substring %q", context, want)
			}
		}
		if strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") {
			t.Fatalf("additionalContext = %q, want the role prompt withheld", context)
		}
		if !strings.Contains(stderr.String(), "identity mismatch") {
			t.Fatalf("stderr = %q, want the mismatch diagnostic", stderr.String())
		}
	})
	for _, tc := range []struct {
		name    string
		foreign func(f *primeHookIdentityFixture) string
	}{
		{name: "self at city root, cwd in rig b checkout", foreign: func(f *primeHookIdentityFixture) string {
			return filepath.Join(f.rigB, "work")
		}},
		{name: "self at city root, cwd in rig b worktree", foreign: func(f *primeHookIdentityFixture) string {
			return filepath.Join(f.cityDir, ".gc", "worktrees", "rig-b", "p1")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPrimeHookIdentityFixture(t)
			foreign := tc.foreign(f)
			t.Setenv("GC_DIR", f.cityDir)
			t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
			withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, foreign))

			var stdout, stderr bytes.Buffer
			context := decodePrimeHookCodexContext(t, &stdout, &stderr)
			for _, want := range []string{
				"withheld",
				f.cityDir,
				foreign,
				"the city directory",
				`rig "rig-b"`,
			} {
				if !strings.Contains(context, want) {
					t.Fatalf("additionalContext = %q, want substring %q", context, want)
				}
			}
			if strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") {
				t.Fatalf("additionalContext = %q, want the role prompt withheld", context)
			}
			if !strings.Contains(stderr.String(), "identity mismatch") {
				t.Fatalf("stderr = %q, want the mismatch diagnostic", stderr.String())
			}
		})
	}
}

// TestPrimeHookCityCwdOutsideRigsMismatch covers AC-6: an environment whose
// gc directory is inside rig A must refuse a hook whose cwd is inside the
// city but outside every rig checkout, worktree root and beads redirect —
// those city-only directories belong to the city identity, not rig A's.
func TestPrimeHookCityCwdOutsideRigsMismatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		cwd  func(f *primeHookIdentityFixture) string
	}{
		{name: "cwd in a city-only directory", cwd: func(f *primeHookIdentityFixture) string {
			return filepath.Join(f.cityDir, "docs")
		}},
		{name: "cwd in the city's agent state", cwd: func(f *primeHookIdentityFixture) string {
			return filepath.Join(f.cityDir, ".gc", "agents", "worker-1")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPrimeHookIdentityFixture(t)
			foreign := tc.cwd(f)
			if err := os.MkdirAll(foreign, 0o755); err != nil {
				t.Fatalf("MkdirAll(%s): %v", foreign, err)
			}
			selfDir := filepath.Join(f.rigA, "work")
			t.Setenv("GC_DIR", selfDir)
			t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
			withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, foreign))

			var stdout, stderr bytes.Buffer
			context := decodePrimeHookCodexContext(t, &stdout, &stderr)
			for _, want := range []string{
				"withheld",
				selfDir,
				foreign,
				`rig "rig-a"`,
				"the city directory",
			} {
				if !strings.Contains(context, want) {
					t.Fatalf("additionalContext = %q, want substring %q", context, want)
				}
			}
			if strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") {
				t.Fatalf("additionalContext = %q, want the role prompt withheld", context)
			}
			if !strings.Contains(stderr.String(), "identity mismatch") {
				t.Fatalf("stderr = %q, want the mismatch diagnostic", stderr.String())
			}
		})
	}
}

// TestPrimeHookIdentityGuardNoOpCases covers AC-7: the rows where the guard
// must have no opinion — no cwd in the payload, a cwd outside the city and
// its rigs, no self-dir signal in the environment, an unresolvable or
// unloadable city — plus the explicit gc prime invocation, which never runs
// the guard. Behavior in every row is unchanged from before the guard
// existed (non-regression criteria).
func TestPrimeHookIdentityGuardNoOpCases(t *testing.T) {
	t.Run("payload without a cwd primes normally", func(t *testing.T) {
		f := newPrimeHookIdentityFixture(t)
		t.Setenv("GC_DIR", filepath.Join(f.rigA, "work"))
		t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
		withPrimeHookStdinPayload(t, `{"session_id":"prov-b"}`)
		var stdout, stderr bytes.Buffer
		context := decodePrimeHookCodexContext(t, &stdout, &stderr)
		if !strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") || !strings.Contains(context, "[guard-city]") {
			t.Fatalf("additionalContext = %q, want the beacon and role prompt", context)
		}
		if strings.Contains(stderr.String(), "identity mismatch") {
			t.Fatalf("stderr = %q, want no mismatch without a payload cwd", stderr.String())
		}
	})
	t.Run("cwd outside the city and its rigs primes normally", func(t *testing.T) {
		f := newPrimeHookIdentityFixture(t)
		t.Setenv("GC_DIR", filepath.Join(f.rigA, "work"))
		t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
		withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, filepath.Join(t.TempDir(), "elsewhere")))
		var stdout, stderr bytes.Buffer
		context := decodePrimeHookCodexContext(t, &stdout, &stderr)
		if !strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") {
			t.Fatalf("additionalContext = %q, want the role prompt", context)
		}
		if strings.Contains(stderr.String(), "identity mismatch") {
			t.Fatalf("stderr = %q, want no mismatch for a cwd outside every root", stderr.String())
		}
	})
	t.Run("no self-dir signal leaves the guard permissive", func(t *testing.T) {
		// Neither GC_DIR nor GC_RIG_ROOT is set (the fixture clears both),
		// so the environment offers no self scope to compare the cwd
		// against. Documented permissive gap: identity pinning is opt-in
		// through the launch template's environment.
		f := newPrimeHookIdentityFixture(t)
		t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
		withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, filepath.Join(f.rigB, "work")))
		var stdout, stderr bytes.Buffer
		context := decodePrimeHookCodexContext(t, &stdout, &stderr)
		if !strings.Contains(context, "GUARD-CITY-WORKER-PROMPT") {
			t.Fatalf("additionalContext = %q, want the role prompt", context)
		}
		if strings.Contains(stderr.String(), "identity mismatch") {
			t.Fatalf("stderr = %q, want no mismatch without a self-dir signal", stderr.String())
		}
	})
	t.Run("explicit gc prime without --hook ignores the payload cwd", func(t *testing.T) {
		f := newPrimeHookIdentityFixture(t)
		t.Setenv("GC_DIR", filepath.Join(f.rigA, "work"))
		withPrimeHookStdinPayload(t, primeHookIdentityPayload(t, filepath.Join(f.rigB, "work")))
		var stdout, stderr bytes.Buffer
		code := doPrimeWithHookFormat(nil, &stdout, &stderr, false, hookOutputFormatCodex, false)
		if code != 0 {
			t.Fatalf("doPrimeWithHookFormat(hookMode=false) = %d, want 0; stderr=%q", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "GUARD-CITY-WORKER-PROMPT") {
			t.Fatalf("stdout = %q, want the role prompt printed for an explicit prime", stdout.String())
		}
		if strings.Contains(stderr.String(), "identity mismatch") {
			t.Fatalf("stderr = %q, want no mismatch outside hook mode", stderr.String())
		}
	})
	for _, tc := range []struct {
		name      string
		breakCity func(t *testing.T, f *primeHookIdentityFixture)
	}{
		{name: "unresolvable city", breakCity: func(t *testing.T, _ *primeHookIdentityFixture) {
			// Drop the env pin and point the self dir at a tree with no
			// city above it (below the test ceiling), so both the guard's
			// and the prime flow's city resolution fail.
			t.Setenv("GC_CITY", "")
			nowhere := t.TempDir()
			if err := os.MkdirAll(filepath.Join(nowhere, "work"), 0o755); err != nil {
				t.Fatalf("MkdirAll(%s): %v", nowhere, err)
			}
			t.Setenv("GC_DIR", filepath.Join(nowhere, "work"))
		}},
		{name: "unloadable city", breakCity: func(t *testing.T, f *primeHookIdentityFixture) {
			writePrimeHookIdentityFile(t, filepath.Join(f.cityDir, "city.toml"), "not [ valid toml")
		}},
	} {
		t.Run(tc.name+" changes nothing", func(t *testing.T) {
			run := func(withCwd bool) (int, string, string, string, string) {
				f := newPrimeHookIdentityFixture(t)
				t.Setenv("GC_DIR", filepath.Join(f.rigA, "work"))
				t.Setenv("GC_HOOK_EVENT_NAME", "SessionStart")
				tc.breakCity(t, f)
				payload := map[string]string{"session_id": "prov-b"}
				if withCwd {
					payload["cwd"] = filepath.Join(f.rigB, "work")
				}
				raw, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				withPrimeHookStdinPayload(t, string(raw))
				var stdout, stderr bytes.Buffer
				code := doPrimeWithHookFormat(nil, &stdout, &stderr, true, hookOutputFormatCodex, false)
				return code, stdout.String(), stderr.String(), f.cityDir, os.Getenv("GC_DIR")
			}
			norm := func(out, cityDir, selfDir string) string {
				return strings.ReplaceAll(primeHookNormalizeHookOutput(out, cityDir), selfDir, "<self>")
			}
			withCode, withOut, withErr, withCity, withSelf := run(true)
			withoutCode, withoutOut, withoutErr, withoutCity, withoutSelf := run(false)
			if withCode != withoutCode {
				t.Fatalf("exit code = %d with cwd vs %d without; the broken city must fail identically", withCode, withoutCode)
			}
			if got, want := norm(withOut, withCity, withSelf), norm(withoutOut, withoutCity, withoutSelf); got != want {
				t.Fatalf("stdout with cwd differs from without:\nwith:    %q\nwithout: %q", got, want)
			}
			if got, want := norm(withErr, withCity, withSelf), norm(withoutErr, withoutCity, withoutSelf); got != want {
				t.Fatalf("stderr with cwd differs from without:\nwith:    %q\nwithout: %q", got, want)
			}
		})
	}
}
