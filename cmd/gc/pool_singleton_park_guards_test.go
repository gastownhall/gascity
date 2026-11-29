package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// singletonParkFixture is the open row every guard case starts from: an open,
// pool-managed row of a persistent canonical singleton pool (max_active_
// sessions=1, no namepool), asleep after a clean city-stop park with no
// holds, no claims and no conflicting identities.
func singletonParkFixture() session.Info {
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

// TestReusablePoolSessionInfo_SingletonDirtyParksStayUnreusable pins the
// boundary of the #8364 carve-out: only a persistent singleton's CLEAN park
// is reusable. Killed rows (the killed-seat contract keeps close-and-remint),
// crash-like rows (a genuine crash resumes nothing), max-session-age rows
// (the age cap exists to end the conversation), config-drift rows (the
// restart/reset path owns them), deliberate holds, terminal states and
// convention conflicts all keep today's behavior.
func TestReusablePoolSessionInfo_SingletonDirtyParksStayUnreusable(t *testing.T) {
	t.Parallel()

	bp := &agentBuildParams{
		decisionTime: time.Date(2026, 11, 29, 4, 0, 0, 0, time.UTC),
	}
	cfgAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}
	template := cfgAgent.QualifiedName()

	killedFenceLifted := singletonParkFixture()
	killedFenceLifted.SleepReason = string(session.SleepReasonKilled)
	killedFenceLifted.SleptAt = bp.now().Add(-24 * time.Hour).Format(time.RFC3339)

	killedFencePending := killedFenceLifted
	killedFencePending.StateReason = session.KillPendingReason
	killedFencePending.SleptAt = bp.now().Add(-time.Minute).Format(time.RFC3339)

	for _, tc := range []struct {
		name string
		info session.Info
	}{
		// The killed-seat contract: killed rows retire through the orphan
		// close, which keeps and stamps their claims (TestKilledSingletonSeat*
		// below keeps the end-to-end leg).
		{"killed with fence lifted", killedFenceLifted},
		{"killed with fence pending", killedFencePending},
		// Crash policy for persistent pools: a possibly-corrupt conversation
		// is never resumed.
		{"runtime-missing", withReason(singletonParkFixture(), string(session.SleepReasonRuntimeMissing))},
		{"provider-terminal-error", withReason(singletonParkFixture(), string(session.SleepReasonProviderTerminalError))},
		// The age cap exists to end this conversation.
		{"max-session-age", withReason(singletonParkFixture(), string(session.SleepReasonMaxSessionAge))},
		// The restart/reset path owns config drift.
		{"config-drift", withReason(singletonParkFixture(), string(session.SleepReasonConfigDrift))},
		// Terminal states, rejected before the asleep block.
		{"failed-create", withState(singletonParkFixture(), string(session.StateFailedCreate))},
		{"drained", withReason(singletonParkFixture(), string(session.SleepReasonDrained))},
		{"draining", withState(singletonParkFixture(), string(session.StateDraining))},
		{"closed", func() session.Info { i := singletonParkFixture(); i.Closed = true; return i }()},
		// Deliberate holds keep their slot whatever the reason says.
		{"user-hold", withReason(singletonParkFixture(), string(session.SleepReasonUserHold))},
		{"wait-hold", withReason(singletonParkFixture(), string(session.SleepReasonWaitHold))},
		{"quarantine", withReason(singletonParkFixture(), string(session.SleepReasonQuarantine))},
		{"operator hold over a city-stop park", func() session.Info {
			i := singletonParkFixture()
			i.SleepIntent = string(session.SleepReasonUserHold)
			i.HeldUntil = bp.now().Add(time.Hour).Format(time.RFC3339)
			return i
		}()},
		// An explicit freeable reason is required: an empty reason without
		// slept_at is not a re-projected ordinary sleep.
		{"empty reason without slept_at", func() session.Info { i := singletonParkFixture(); i.SleepReason, i.SleptAt = "", ""; return i }()},
		// Later convention guards still apply to a clean park.
		{"template mismatch", func() session.Info { i := singletonParkFixture(); i.Template = "fable-nomad/other"; return i }()},
		{"manual row", func() session.Info { i := singletonParkFixture(); i.SessionOrigin = "manual"; return i }()},
		{"named row", func() session.Info { i := singletonParkFixture(); i.ConfiguredNamedSession = true; return i }()},
	} {
		if got := reusablePoolSessionInfo(bp, cfgAgent, template, tc.info, nil); got {
			t.Errorf("reusablePoolSessionInfo(singleton, %s) = true; want false", tc.name)
		}
	}

	// A clean park already bound to another request in this build is not
	// reusable again.
	if got := reusablePoolSessionInfo(bp, cfgAgent, template, singletonParkFixture(), map[string]bool{"seat": true}); got {
		t.Errorf("reusablePoolSessionInfo(singleton, clean park, used) = true; want false")
	}
}

func withReason(i session.Info, reason string) session.Info {
	i.SleepReason = reason
	return i
}

func withState(i session.Info, state string) session.Info {
	i.MetadataState = state
	return i
}
