package doctor

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// sessionRegistryFunc stubs for the session checks: a working registry mapping
// each runtime session name to the qualified name of the agent it runs, and an
// empty one that accounts for nothing.
func staticSessionRegistry(reg map[string]string) SessionRegistry {
	return func() (map[string]string, error) { return reg, nil }
}

func emptySessionRegistry() SessionRegistry {
	return staticSessionRegistry(map[string]string{})
}

func startRuntimeSessions(t *testing.T, sp *runtime.Fake, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
}

// AC-1: a pool-instance session and an s-<id> session the registry maps to a
// configured agent are accounted for even though the agent's legacy
// agent.SessionNameFor name is not running: orphan-sessions reports neither.
func TestOrphanSessionsCheck_RegisteredSessionsAreExpected(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	registry := staticSessionRegistry(map[string]string{
		"worker-gcg-7": "worker",
		"s-gcg-9":      "worker",
	})
	t.Run("registered pool and bead sessions are not orphans", func(t *testing.T) {
		sp := runtime.NewFake()
		startRuntimeSessions(t, sp, "worker-gcg-7", "s-gcg-9")
		r := NewOrphanSessionsCheck(cfg, "test", "", sp, registry).Run(&CheckContext{})
		if r.Status != StatusOK {
			t.Fatalf("status = %d, want OK; msg = %s, details = %v", r.Status, r.Message, r.Details)
		}
		if len(r.Details) != 0 {
			t.Fatalf("details = %v, want none: no registered session may be reported", r.Details)
		}
		if err := NewOrphanSessionsCheck(cfg, "test", "", sp, registry).Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
			t.Fatalf("Fix() error = %v, want nil", err)
		}
		for _, name := range []string{"worker-gcg-7", "s-gcg-9"} {
			if !sp.IsRunning(name) {
				t.Errorf("registered session %q stopped by Fix", name)
			}
		}
	})
	t.Run("a live pool session is not stopped by Fix", func(t *testing.T) {
		// The triage repro, adapted to this constructor: a pool worker runs
		// under its bead-scoped runtime name, not SessionNameFor of the
		// configured agent.
		sp := runtime.NewFake()
		startRuntimeSessions(t, sp, "worker-gc-abc12")
		poolCfg := &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(3)}}}
		poolRegistry := staticSessionRegistry(map[string]string{"worker-gc-abc12": "worker"})
		c := NewOrphanSessionsCheck(poolCfg, "test", "", sp, poolRegistry)
		if r := c.Run(&CheckContext{}); r.Status != StatusOK {
			t.Fatalf("Run status = %d, want OK; live pool session flagged: msg=%s details=%v", r.Status, r.Message, r.Details)
		}
		if err := c.Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
			t.Fatalf("Fix() error: %v", err)
		}
		if !sp.IsRunning("worker-gc-abc12") {
			t.Error("Fix stopped live pool session")
		}
	})
	t.Run("legacy name stays expected with an empty registry", func(t *testing.T) {
		sp := runtime.NewFake()
		legacy := agent.SessionNameFor("test", "worker", "")
		startRuntimeSessions(t, sp, legacy)
		r := NewOrphanSessionsCheck(cfg, "test", "", sp, emptySessionRegistry()).Run(&CheckContext{})
		if r.Status != StatusOK {
			t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
		}
	})
	t.Run("registry entry with an empty agent value is still expected", func(t *testing.T) {
		sp := runtime.NewFake()
		startRuntimeSessions(t, sp, "s-gcg-9")
		r := NewOrphanSessionsCheck(cfg, "test", "", sp, staticSessionRegistry(map[string]string{"s-gcg-9": ""})).Run(&CheckContext{})
		if r.Status != StatusOK {
			t.Fatalf("status = %d, want OK: registration alone accounts for a session; msg = %s, details = %v", r.Status, r.Message, r.Details)
		}
	})
}

// AC-2: with no controller running, Fix stops only the one session nothing
// accounts for — never the legacy name, the registered pool instance, or the
// registered s-<id> session.
func TestOrphanSessionsCheck_FixStopsOnlyUnaccounted(t *testing.T) {
	sp := runtime.NewFake()
	legacy := agent.SessionNameFor("test", "worker", "")
	startRuntimeSessions(t, sp, legacy, "worker-gcg-7", "s-gcg-9", "stray-session")
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	registry := staticSessionRegistry(map[string]string{"worker-gcg-7": "worker", "s-gcg-9": "worker"})
	c := NewOrphanSessionsCheck(cfg, "test", "", sp, registry)
	if err := c.Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
		t.Fatalf("Fix() error = %v, want nil", err)
	}
	if sp.IsRunning("stray-session") {
		t.Error("unaccounted session still running after Fix")
	}
	for _, name := range []string{legacy, "worker-gcg-7", "s-gcg-9"} {
		if n := sp.CountCalls("Stop", name); n != 0 {
			t.Errorf("Stop(%q) called %d times, want 0: an accounted-for session must not be stopped", name, n)
		}
		if !sp.IsRunning(name) {
			t.Errorf("accounted-for session %q stopped by Fix", name)
		}
	}
	if n := sp.CountCalls("Stop", "stray-session"); n != 1 {
		t.Errorf("Stop(stray-session) called %d times, want 1", n)
	}
}

// Fix re-reads the registry: a session registered between Run and Fix (a
// session row is written before its runtime starts) is not stopped by Fix even
// though Run flagged it.
func TestOrphanSessionsCheck_FixRereadsRegistry(t *testing.T) {
	sp := runtime.NewFake()
	startRuntimeSessions(t, sp, "worker-gcg-7")
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	calls := 0
	registry := func() (map[string]string, error) {
		calls++
		if calls == 1 {
			return map[string]string{}, nil // Run: nothing registered yet
		}
		return map[string]string{"worker-gcg-7": "worker"}, nil // Fix: the row landed
	}
	c := NewOrphanSessionsCheck(cfg, "test", "", sp, registry)
	if r := c.Run(&CheckContext{}); r.Status != StatusWarning {
		t.Fatalf("Run status = %d, want Warning naming the unregistered session; msg = %s", r.Status, r.Message)
	}
	if err := c.Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
		t.Fatalf("Fix() error = %v, want nil", err)
	}
	if !sp.IsRunning("worker-gcg-7") {
		t.Error("session registered after Run was stopped by Fix: Fix must re-read the registry")
	}
}

// AC-3: a registry that is nil or unreadable leaves both session checks unable
// to tell which sessions the city accounts for: they report a blocking error
// carrying the registry failure, with no Details, so gc doctor exits non-zero.
func TestSessionChecks_UnreadableRegistryIsAnError(t *testing.T) {
	registryErr := errors.New("session store unavailable")
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	newAgent := func(reg SessionRegistry) *AgentSessionsCheck {
		return NewAgentSessionsCheck(cfg, "test", "", runtime.NewFake(), reg)
	}
	newOrphan := func(reg SessionRegistry) *OrphanSessionsCheck {
		return NewOrphanSessionsCheck(cfg, "test", "", runtime.NewFake(), reg)
	}
	for _, tc := range []struct {
		check   string
		kind    string
		run     func() *CheckResult
		wantMsg string
	}{
		{"agent-sessions", "nil registry", func() *CheckResult { return newAgent(nil).Run(&CheckContext{}) }, errSessionRegistryNotConfigured.Error()},
		{"agent-sessions", "unreadable registry", func() *CheckResult {
			return newAgent(func() (map[string]string, error) { return nil, registryErr }).Run(&CheckContext{})
		}, registryErr.Error()},
		{"orphan-sessions", "nil registry", func() *CheckResult { return newOrphan(nil).Run(&CheckContext{}) }, errSessionRegistryNotConfigured.Error()},
		{"orphan-sessions", "unreadable registry", func() *CheckResult {
			return newOrphan(func() (map[string]string, error) { return nil, registryErr }).Run(&CheckContext{})
		}, registryErr.Error()},
	} {
		t.Run(tc.check+" "+tc.kind, func(t *testing.T) {
			r := tc.run()
			if r.Status != StatusError {
				t.Fatalf("status = %d, want Error; msg = %s", r.Status, r.Message)
			}
			if r.Severity != SeverityBlocking {
				t.Fatalf("severity = %d, want SeverityBlocking: a registry the check cannot read gates gc doctor", r.Severity)
			}
			if !strings.Contains(r.Message, tc.wantMsg) {
				t.Fatalf("message = %q, want it to carry the registry failure %q", r.Message, tc.wantMsg)
			}
			if len(r.Details) != 0 {
				t.Fatalf("details = %v, want none: an unreadable registry names no session", r.Details)
			}
		})
	}
	t.Run("orphan-sessions partial list and registry error is still an error", func(t *testing.T) {
		sp := &partialListDoctorProvider{
			Fake:    runtime.NewFake(),
			listErr: &runtime.PartialListError{Err: errors.New("remote backend down")},
		}
		c := NewOrphanSessionsCheck(cfg, "test", "", sp, func() (map[string]string, error) { return nil, registryErr })
		r := c.Run(&CheckContext{})
		if r.Status != StatusError {
			t.Fatalf("status = %d, want Error: a registry failure is not downgraded by a partial listing; msg = %s", r.Status, r.Message)
		}
		if r.Severity != SeverityBlocking {
			t.Fatalf("severity = %d, want SeverityBlocking: a partial listing does not downgrade the registry failure", r.Severity)
		}
		if !strings.Contains(r.Message, registryErr.Error()) {
			t.Fatalf("message = %q, want it to carry the registry failure %q", r.Message, registryErr.Error())
		}
		if len(r.Details) != 0 {
			t.Fatalf("details = %v, want none", r.Details)
		}
	})
}

// AC-4: with no controller running, Fix refuses and stops nothing — not even a
// session nothing accounts for — when the registry is nil or unreadable. Every
// bead-named session would look orphaned against the legacy names alone.
func TestOrphanSessionsCheck_FixRefusesWithoutRegistry(t *testing.T) {
	registryErr := errors.New("session store unavailable")
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	legacy := agent.SessionNameFor("test", "worker", "")
	for _, tc := range []struct {
		name string
		reg  SessionRegistry
		err  error
	}{
		{"nil registry", nil, nil},
		{"erroring registry", func() (map[string]string, error) { return nil, registryErr }, registryErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := runtime.NewFake()
			startRuntimeSessions(t, sp, legacy, "worker-gcg-7", "stray-session")
			err := NewOrphanSessionsCheck(cfg, "test", "", sp, tc.reg).Fix(&CheckContext{CityPath: t.TempDir()})
			if err == nil {
				t.Fatal("Fix() error = nil, want refusal")
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Fatalf("Fix() error = %v, want it to wrap %v", err, tc.err)
			}
			for _, name := range []string{legacy, "worker-gcg-7", "stray-session"} {
				if n := sp.CountCalls("Stop", name); n != 0 {
					t.Errorf("Stop(%q) called %d times, want 0: Fix must stop nothing when the registry cannot be read", name, n)
				}
				if !sp.IsRunning(name) {
					t.Errorf("session %q stopped despite Fix refusal", name)
				}
			}
		})
	}
}

// AC-5: a running session the registry maps to a non-suspended agent gives
// that agent a session — a pool instance, and a named session backed by that
// agent's template — while an agent with nothing running is still reported.
func TestAgentSessionsCheck_RegisteredPoolAndNamedSessionsCount(t *testing.T) {
	for _, tc := range []struct {
		name      string
		session   string
		agentName string
	}{
		{"pool instance", "worker-gcg-7", "worker"},
		{"named session backed by the agent", "solo-gcg-boss", "solo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := runtime.NewFake()
			startRuntimeSessions(t, sp, tc.session)
			cfg := &config.City{Agents: []config.Agent{{Name: tc.agentName}, {Name: "probe"}}}
			registry := staticSessionRegistry(map[string]string{tc.session: tc.agentName})
			r := NewAgentSessionsCheck(cfg, "test", "", sp, registry).Run(&CheckContext{})
			if want := []string{"probe"}; !reflect.DeepEqual(r.Details, want) {
				t.Fatalf("details = %v, want %v: the registered session's agent must not be missing; result = %d %q", r.Details, want, r.Status, r.Message)
			}
			if n := sp.CountCalls("IsRunning", tc.session); n != 1 {
				t.Errorf("IsRunning(%q) called %d times, want 1 to confirm the running registered session", tc.session, n)
			}
		})
	}
}

// AC-6: a registry entry only credits an agent whose runtime is actually
// running; a registered-but-stopped session still leaves the agent missing,
// with the existing warning and fix hint.
func TestAgentSessionsCheck_RegisteredSessionMustBeRunning(t *testing.T) {
	sp := runtime.NewFake()
	cfg := &config.City{Agents: []config.Agent{{Name: "probe"}}}
	registry := staticSessionRegistry(map[string]string{"s-gcg-9": "probe"})
	r := NewAgentSessionsCheck(cfg, "test", "", sp, registry).Run(&CheckContext{})
	if r.Status != StatusWarning {
		t.Fatalf("status = %d, want Warning; msg = %s", r.Status, r.Message)
	}
	if want := []string{"probe"}; !reflect.DeepEqual(r.Details, want) {
		t.Fatalf("details = %v, want %v", r.Details, want)
	}
	if want := "1 agent(s) without sessions"; r.Message != want {
		t.Fatalf("message = %q, want %q", r.Message, want)
	}
	if want := "run gc start to reconcile sessions"; r.FixHint != want {
		t.Fatalf("fix hint = %q, want %q", r.FixHint, want)
	}
}
