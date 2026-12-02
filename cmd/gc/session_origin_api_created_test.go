package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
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

// apiCreatedTickCase is one API-created agent row the legacy-reconciler tick
// tests seed: the template, the identity the API minted, and the row's extra
// metadata.
type apiCreatedTickCase struct {
	name     string
	cfg      *config.City
	identity string
	extra    map[string]string
}

func apiCreatedTickCases(t *testing.T) []apiCreatedTickCase {
	rigRoot := t.TempDir()
	multi := config.Agent{Name: "worker", StartCommand: "true", WorkQuery: "printf ''"}
	namepool := multi
	namepool.NamepoolNames = []string{"fenrir", "odin"}
	rigScoped := multi
	rigScoped.Dir = "demo"
	city := func(agent config.Agent) *config.City {
		return &config.City{Workspace: config.Workspace{Name: "test-city"}, Agents: []config.Agent{agent}}
	}
	rigCity := city(rigScoped)
	rigCity.Rigs = []config.Rig{{Name: "demo", Path: rigRoot}}
	return []apiCreatedTickCase{
		{name: "unaliased", cfg: city(multi), identity: "worker-adhoc", extra: map[string]string{"state": "active"}},
		{name: "aliased", cfg: city(multi), identity: "worker-adhoc", extra: map[string]string{"state": "active", "alias": "worker-adhoc"}},
		{name: "start pending", cfg: city(multi), identity: "worker-adhoc", extra: map[string]string{"state": string(session.StateStartPending)}},
		{name: "namepool template", cfg: city(namepool), identity: "worker-adhoc", extra: map[string]string{"state": "active"}},
		{name: "rig-scoped template", cfg: rigCity, identity: "demo/worker-adhoc", extra: map[string]string{"state": "active"}},
	}
}

// apiCreatedTick is what one legacy-reconciler tick over an API-created row
// observed: the desired entry before and after, and the row it persisted.
type apiCreatedTick struct {
	sessionName   string
	before, after TemplateParams
	row           beads.Bead
	info          session.Info
}

// runAPICreatedSyncTick seeds an API-created agent row with zero pool demand
// and runs one legacy-reconciler tick over it: a desired-state build,
// syncSessionBeads, then a second build over the re-read store.
func runAPICreatedSyncTick(t *testing.T, tc apiCreatedTickCase) apiCreatedTick {
	t.Helper()
	agent := tc.cfg.Agents[0]
	sessionName := "test-city--" + strings.ReplaceAll(tc.identity, "/", "--")
	meta := map[string]string{"template": agent.QualifiedName(), "session_name": sessionName}
	for k, v := range tc.extra {
		meta[k] = v
	}
	meta = session.APIAgentCreateMetadata(meta, agent, tc.identity)
	store := beads.NewMemStore()
	created, err := store.Create(beads.Bead{
		Title:    "adhoc worker",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel, "template:" + agent.QualifiedName()},
		Metadata: meta,
	})
	if err != nil {
		t.Fatal(err)
	}
	cityPath := t.TempDir()
	sp := runtime.NewFake()
	clk := &clock.Fake{Time: time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer

	ds := buildDesiredState("test-city", cityPath, clk.Now(), tc.cfg, sp, store, &stderr)
	before, ok := ds.State[sessionName]
	if !ok {
		t.Fatalf("API-created session %q missing from desired state, got keys %v; stderr=%s", sessionName, mapKeys(ds.State), stderr.String())
	}
	syncSessionBeads(cityPath, store, ds.State, sp, allConfiguredDS(ds.State), tc.cfg, clk, &stderr, false)
	row, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", created.ID, err)
	}
	ds2 := buildDesiredState("test-city", cityPath, clk.Now(), tc.cfg, sp, store, &stderr)
	after, ok := ds2.State[sessionName]
	if !ok {
		t.Fatalf("API-created session %q missing from post-tick desired state, got keys %v; stderr=%s", sessionName, mapKeys(ds2.State), stderr.String())
	}
	return apiCreatedTick{sessionName: sessionName, before: before, after: after, row: row, info: sessiontest.SeedBead(t, row)}
}

// TestAPICreatedAgentSessionKeepsEphemeralOriginAcrossSyncTick reproduces
// #6095 across the API create -> desired state -> sync tick seam: an
// API-created agent row on a multi-session template with zero pool demand
// stays desired as a user-owned, non-manual session, keeps its ephemeral
// origin, gains no pool ownership, and starts with GC_SESSION_ORIGIN=ephemeral.
func TestAPICreatedAgentSessionKeepsEphemeralOriginAcrossSyncTick(t *testing.T) {
	for _, tc := range apiCreatedTickCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			tick := runAPICreatedSyncTick(t, tc)
			for when, tp := range map[string]TemplateParams{"pre-tick": tick.before, "post-tick": tick.after} {
				if tp.ManualSession {
					t.Errorf("%s desired[%q].ManualSession = true, want false", when, tick.sessionName)
				}
				if !tp.APICreated {
					t.Errorf("%s desired[%q].APICreated = false, want true", when, tick.sessionName)
				}
			}
			if got := tick.row.Metadata["session_origin"]; got != "ephemeral" {
				t.Errorf("persisted session_origin = %q after the sync tick, want ephemeral", got)
			}
			for _, key := range []string{"pool_managed", "pool_slot"} {
				if got := tick.row.Metadata[key]; got != "" {
					t.Errorf("sync tick wrote %s=%q on an API-created row, want none", key, got)
				}
			}
			if got := tick.row.Metadata[session.APICreatedMetadataKey]; got != "true" {
				t.Errorf("api_created = %q after the sync tick, want true", got)
			}
			env := session.RuntimeEnvWithSessionContext(tick.info, 0, 0, "")
			if got := env["GC_SESSION_ORIGIN"]; got != "ephemeral" {
				t.Errorf("start env GC_SESSION_ORIGIN = %q, want ephemeral", got)
			}
		})
	}
}
