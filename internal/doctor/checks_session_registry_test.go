package doctor

import (
	"context"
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
