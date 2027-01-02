package main

import (
	"maps"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
)

// Kills either reconciler dropping the conversation of a provider with
// transcript_probe_command on a rapid crash, and a kept one escaping the resume
// backstop. The row is a named mode=always one: every other row loses its
// continuation to the runtime-missing heal in both reconcilers, whatever its
// provider (TestAsleepHealPatchMatchesLegacy).
func TestRapidCrashTranscriptProbeRetention(t *testing.T) {
	now := gatherNow
	for _, tc := range []struct {
		name    string
		asks    bool
		crashes int
	}{
		{"probe", true, 1}, {"probe-backstop", true, maxResumeFailuresBeforeReset}, {"unprobeable", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := map[string]string{"session_name": "worker", "template": "worker", "configured_named_session": "true", "configured_named_mode": "always", "provider": "wrapper", "work_dir": "/work", "session_key": "k-1", "started_config_hash": "h-1", "wake_attempts": "0", "resume_launch": "true"}
			legacy := makeBead("b1", maps.Clone(base))
			store := newTestStore()
			city := t.TempDir()
			v2 := maps.Clone(base)
			for crash := 1; crash <= tc.crashes; crash++ {
				legacy.Metadata["last_woke_at"] = now.Add(-10 * time.Second).Format(time.RFC3339)
				store.persistRow(legacy)
				_, handled := checkStability(seedSessionInfo(legacy), nil, false, newDrainTracker(), sessionFrontDoor(store), city, &clock.Fake{Time: now}, nil, nil, nil, tc.asks)
				if !handled {
					t.Fatal("legacy did not classify rapid crash")
				}
				syncBeadFromStore(&legacy, store)
				v2["state"] = "active"
				v2["last_woke_at"] = rowAt(-10 * time.Second)
				args := flatten(v2)
				c := newHealCase(t, livenessDead, desireSleep, args...)
				row := c.w.Census.Rows[c.k]
				rp := &config.ResolvedProvider{}
				if tc.asks {
					rp.TranscriptProbeCommand = "must-not-run"
				}
				c.w.Templates = &templateMemo{entries: map[templateMemoKey]templateResolution{templateMemoKeyOf(row.Info): {TP: TemplateParams{ResolvedProvider: rp}}}}
				id := runtimeIdentity{Known: true, SessionID: c.k.ID, Epoch: "3", Token: "tok-3"}
				c.w.Observed = map[rowKey]rowObservation{c.k: {Liveness: livenessDead, Identity: id}}
				c.w.Classified = map[rowKey]classifiedRuntime{c.k: {Token: c.k.ID + "/tok-3"}}
				it := c.decide()
				if it.Reason != decideDeadRuntimeHeal {
					t.Fatalf("v2 did not take dead-runtime arm: %+v", it)
				}
				v2 = it.folded().Apply(maps.Clone(v2))
				reset := !tc.asks || crash == maxResumeFailuresBeforeReset
				for name, meta := range map[string]map[string]string{"legacy": legacy.Metadata, "v2": v2} {
					for key, original := range map[string]string{"session_key": "k-1", "started_config_hash": "h-1"} {
						want := original
						if reset {
							want = ""
						}
						if meta[key] != want {
							t.Errorf("%s crash %d: %s = %q, want %q", name, crash, key, meta[key], want)
						}
					}
				}
			}
		})
	}
}
