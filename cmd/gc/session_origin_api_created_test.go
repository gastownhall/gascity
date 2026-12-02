package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// apiCreatedRowMetadata is the metadata the API create projections persist for
// an agent session, seeded through the same domain writer so the fixture
// cannot drift from the API.
func apiCreatedRowMetadata(agent config.Agent, identity string, extra map[string]string) map[string]string {
	meta := map[string]string{
		"template":     agent.QualifiedName(),
		"session_name": identity,
	}
	for k, v := range extra {
		meta[k] = v
	}
	return session.APIAgentCreateMetadata(meta, agent, identity)
}

// TestAPICreatedRowClassifiesAsPostTickManualRow pins the #6095 invariant: a
// marked row (session_origin=ephemeral + api_created) classifies identically
// to today's post-tick row (session_origin=manual, unmarked) in every
// lifecycle and ownership classifier, with the Bead and Info mirrors agreeing.
// Only the origin projection differs.
func TestAPICreatedRowClassifiesAsPostTickManualRow(t *testing.T) {
	agent := config.Agent{Name: "worker"}
	if !agent.SupportsMultipleSessions() {
		t.Fatal("fixture agent must be multi-session")
	}
	cfg := &config.City{Agents: []config.Agent{agent}}
	now := time.Now()

	for _, state := range []string{"active", string(session.StateStartPending)} {
		t.Run(state, func(t *testing.T) {
			marked := beads.Bead{
				ID: "ga-apimarked", Type: session.BeadType, Title: "worker",
				Labels:   []string{session.LabelSession},
				Metadata: apiCreatedRowMetadata(agent, "worker-adhoc-marked", map[string]string{"state": state}),
			}
			manual := beads.Bead{
				ID: "ga-apimanual", Type: session.BeadType, Title: "worker",
				Labels: []string{session.LabelSession},
				Metadata: map[string]string{
					"template":       "worker",
					"session_name":   "worker-adhoc-manual",
					"agent_name":     "worker-adhoc-manual",
					"session_origin": "manual",
					"state":          state,
				},
			}
			// A controller pool seat: the control that proves each probe
			// below can tell pool ownership apart at all.
			pool := beads.Bead{
				ID: "ga-poolseat", Type: session.BeadType, Title: "worker",
				Labels: []string{session.LabelSession},
				Metadata: map[string]string{
					"template":       "worker",
					"session_name":   "worker-1",
					"agent_name":     "worker-1",
					"session_origin": "ephemeral",
					"pool_managed":   "true",
					"pool_slot":      "1",
					"state":          state,
				},
			}
			if marked.Metadata[session.APICreatedMetadataKey] != "true" {
				t.Fatalf("seeded row lacks the api_created marker: %v", marked.Metadata)
			}

			type probe struct {
				bead func(beads.Bead) bool
				info func(session.Info) bool
			}
			probes := map[string]probe{
				"isManualSession":      {isManualSessionBead, isManualSessionInfo},
				"isEphemeralSession":   {isEphemeralSessionBead, isEphemeralSessionInfo},
				"isPoolManagedSession": {isPoolManagedSessionBead, isPoolManagedSessionInfo},
				"isLegacyManualSessionForAgent": {
					func(b beads.Bead) bool { return isLegacyManualSessionBeadForAgent(b, &agent) },
					func(i session.Info) bool { return isLegacyManualSessionInfoForAgent(i, &agent) },
				},
				"isManualSessionForAgent": {
					func(b beads.Bead) bool { return isManualSessionBeadForAgent(b, &agent) },
					func(i session.Info) bool { return isManualSessionInfoForAgent(i, &agent) },
				},
				"isEphemeralSessionForAgent": {
					func(b beads.Bead) bool { return isEphemeralSessionBeadForAgent(b, &agent) },
					func(i session.Info) bool { return isEphemeralSessionInfoForAgent(i, &agent) },
				},
				"isPoolExcess(zero demand)": {
					func(b beads.Bead) bool { return isPoolExcess(b, cfg, map[string]int{}) },
					nil,
				},
				"pool-sweep filter (liveEphemeralSessionForTemplate)": {
					nil,
					func(i session.Info) bool {
						return liveEphemeralSessionForTemplate([]session.Info{i}, cfg, "", &agent, "worker", "worker", "", false)
					},
				},
				"pool-request builder (poolNewDemandRequests)": {
					nil,
					func(i session.Info) bool {
						protected, inFlight := poolNewDemandRequests(cfg, []session.Info{i}, nil, now)
						return len(protected["worker"])+len(inFlight["worker"]) > 0
					},
				},
			}

			classify := func(b beads.Bead) map[string]bool {
				info := sessiontest.SeedBead(t, b)
				got := make(map[string]bool, len(probes))
				for name, p := range probes {
					switch {
					case p.bead != nil && p.info != nil:
						bv, iv := p.bead(b), p.info(info)
						if bv != iv {
							t.Errorf("%s on %s: bead=%v info=%v, mirrors disagree", name, b.ID, bv, iv)
						}
						got[name] = bv
					case p.bead != nil:
						got[name] = p.bead(b)
					default:
						got[name] = p.info(info)
					}
				}
				return got
			}

			markedGot, manualGot, poolGot := classify(marked), classify(manual), classify(pool)
			for name := range probes {
				if markedGot[name] != manualGot[name] {
					t.Errorf("%s: marked row = %v, post-tick manual row = %v; want identical", name, markedGot[name], manualGot[name])
				}
			}
			for _, name := range []string{"isPoolManagedSession", "isPoolExcess(zero demand)", "pool-sweep filter (liveEphemeralSessionForTemplate)"} {
				if !poolGot[name] {
					t.Errorf("control: %s on a pool seat = false; the probe cannot distinguish pool ownership", name)
				}
			}
			if state == string(session.StateStartPending) && !poolGot["pool-request builder (poolNewDemandRequests)"] {
				t.Errorf("control: a start_pending pool seat mints no pool request; the probe cannot distinguish pool ownership")
			}

			markedInfo, manualInfo := sessiontest.SeedBead(t, marked), sessiontest.SeedBead(t, manual)
			if got := sessionOriginInfo(markedInfo); got != "ephemeral" {
				t.Errorf("sessionOriginInfo(marked) = %q, want ephemeral", got)
			}
			if got := sessionOrigin(marked); got != "ephemeral" {
				t.Errorf("sessionOrigin(marked) = %q, want ephemeral", got)
			}
			if got := sessionOriginInfo(manualInfo); got != "manual" {
				t.Errorf("sessionOriginInfo(manual) = %q, want manual", got)
			}
		})
	}
}
