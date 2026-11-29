package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// parkedSessionInfo is an open, pool-managed row asleep after a clean
// city-stop park, the shape the #8364 carve-out is scoped against.
func parkedSessionInfo() session.Info {
	return session.Info{
		ID:                  "seat",
		Template:            "fable-nomad/worker",
		SessionNameMetadata: "fable-nomad--worker",
		AgentName:           "fable-nomad/worker",
		PoolManaged:         true,
		MetadataState:       "asleep",
		SleepReason:         string(session.SleepReasonCityStop),
		SleptAt:             "2026-11-29T00:00:00Z",
	}
}

// TestReusablePoolSessionInfo_CleanParkReuseStaysSingletonScoped pins AC-5 of
// gastownhall/gascity#8364: the clean-park reuse carve-out is a persistent
// CANONICAL SINGLETON's carve-out only. Persistent pools that can mint another
// identity (max_active_sessions >= 2, unlimited, or 1 with a namepool) keep
// today's behavior — an asleep row is never reused, and the ordinary close
// path retires it — while one_shot pools keep the reuse their own carve-out
// already grants.
func TestReusablePoolSessionInfo_CleanParkReuseStaysSingletonScoped(t *testing.T) {
	t.Parallel()

	bp := &agentBuildParams{}
	template := "fable-nomad/worker"

	for _, tc := range []struct {
		name   string
		agent  config.Agent
		reused bool
	}{
		{"two-slot persistent pool", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(2)}, false},
		{"unlimited persistent pool", config.Agent{Name: "worker", Dir: "fable-nomad"}, false},
		{"singleton with a namepool", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1), NamepoolNames: []string{"ada"}}, false},
		{"canonical singleton", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}, true},
		{"one_shot pool", config.Agent{Name: "worker", Dir: "fable-nomad", Lifecycle: config.AgentLifecycleOneShot, MaxActiveSessions: intPtr(1)}, true},
	} {
		cfgAgent := &tc.agent
		if got, want := reusablePoolSessionInfo(bp, cfgAgent, template, parkedSessionInfo(), nil), tc.reused; got != want {
			t.Errorf("reusablePoolSessionInfo(%s, asleep, city-stop) = %v; want %v",
				tc.name, got, want)
		}
	}
}
