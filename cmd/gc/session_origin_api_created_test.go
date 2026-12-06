package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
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
	// manual seeds a manual row (as `gc session new` or a provider-kind
	// create writes it) instead of the API agent-create metadata.
	manual bool
	// unmarked seeds the API agent-create metadata without the api_created
	// marker, as rows created before the marker existed carry it.
	unmarked bool
	// createdUnder, when set, is the template as it was configured when the
	// API created the row; cfg is the config the tick runs under.
	createdUnder *config.Agent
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
	if tc.manual {
		meta["agent_name"] = tc.identity
		meta["session_origin"] = "manual"
	} else {
		createAgent := agent
		if tc.createdUnder != nil {
			createAgent = *tc.createdUnder
		}
		meta = session.APIAgentCreateMetadata(meta, createAgent, tc.identity)
	}
	if tc.unmarked {
		delete(meta, session.APICreatedMetadataKey)
	}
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
	cases := apiCreatedTickCases(t)
	// A row created on a multi-session template stays user-owned capacity
	// after the template's config shrinks to a single session.
	shrunk := cases[0]
	shrunk.name = "config shrinks to single session"
	createdUnder := shrunk.cfg.Agents[0]
	shrunkAgent := createdUnder
	shrunkAgent.MaxActiveSessions = intPtr(1)
	shrunk.cfg = &config.City{Workspace: shrunk.cfg.Workspace, Agents: []config.Agent{shrunkAgent}}
	shrunk.createdUnder = &createdUnder
	cases = append(cases, shrunk)
	for _, tc := range cases {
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

// TestAPICreatedAgentSessionPostTickEnvAdmitsRoutedDemand runs the work-query
// origin gate (the TestCmdHookPoolDemandOriginGate harness) under the start
// env built from an API-created row after one sync tick: with a ready,
// unassigned bead routed to the template's base identity, the gate proceeds to
// the routed-demand probe instead of exiting.
func TestAPICreatedAgentSessionPostTickEnvAdmitsRoutedDemand(t *testing.T) {
	tick := runAPICreatedSyncTick(t, apiCreatedTickCases(t)[0])
	env := session.RuntimeEnvWithSessionContext(tick.info, 0, 0, "")

	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
max_active_sessions = 3
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"pool-work","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`, logPath)
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_BEADS", "exec:"+filepath.Join(fakeBin, "bd"))
	t.Setenv("GC_CITY", cityDir)
	for _, key := range []string{"GC_SESSION_ID", "GC_SESSION_NAME", "GC_ALIAS", "GC_TEMPLATE", "GC_SESSION_ORIGIN", "GC_AGENT"} {
		t.Setenv(key, env[key])
	}

	var stdout, stderr bytes.Buffer
	if code := cmdHook(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdHook() = %d, want 0 (GC_SESSION_ORIGIN=%q, GC_ALIAS=%q); stdout=%q stderr=%s", code, env["GC_SESSION_ORIGIN"], env["GC_ALIAS"], stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"pool-work"`) {
		t.Fatalf("routed work not visible; stdout=%q", stdout.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logData), "--metadata-field gc.routed_to=worker") {
		t.Fatalf("routed-demand probe did not run; bd log:\n%s", logData)
	}
}

// TestAPICreatedAgentSessionMouseOffAcrossSyncTick pins the MouseOn rider of
// #6095 on the reconciler-start seam: an API-created agent row with mouse_mode
// unset resolves MouseOn=false before and after a sync tick, so the
// core-fingerprint field never flips. A manual row still resolves true.
func TestAPICreatedAgentSessionMouseOffAcrossSyncTick(t *testing.T) {
	apiCase := apiCreatedTickCases(t)[0]
	tick := runAPICreatedSyncTick(t, apiCase)
	if templateParamsToConfig(tick.before).MouseOn {
		t.Errorf("pre-tick MouseOn = true for an API-created agent row, want false")
	}
	if templateParamsToConfig(tick.after).MouseOn {
		t.Errorf("post-tick MouseOn = true for an API-created agent row, want false")
	}

	manualCase := apiCase
	manualCase.manual = true
	manual := runAPICreatedSyncTick(t, manualCase)
	if !templateParamsToConfig(manual.before).MouseOn || !templateParamsToConfig(manual.after).MouseOn {
		t.Errorf("manual row MouseOn = false (pre-tick %v, post-tick %v), want true on both",
			templateParamsToConfig(manual.before).MouseOn, templateParamsToConfig(manual.after).MouseOn)
	}
}

// TestUnmarkedEphemeralAgentRowMigratesToManualAcrossSyncTick pins AC-6 of
// #6095: an unmarked row with session_origin=ephemeral and no pool markers on
// a multi-session template is still read as a legacy manual session and
// migrated to session_origin=manual by a sync tick, exactly as before the
// api_created marker existed.
func TestUnmarkedEphemeralAgentRowMigratesToManualAcrossSyncTick(t *testing.T) {
	for _, tc := range apiCreatedTickCases(t) {
		tc.unmarked = true
		t.Run(tc.name, func(t *testing.T) {
			tick := runAPICreatedSyncTick(t, tc)
			for when, tp := range map[string]TemplateParams{"pre-tick": tick.before, "post-tick": tick.after} {
				if !tp.ManualSession || tp.APICreated {
					t.Errorf("%s desired[%q] ManualSession=%v APICreated=%v, want a manual session", when, tick.sessionName, tp.ManualSession, tp.APICreated)
				}
			}
			if got := tick.row.Metadata["session_origin"]; got != "manual" {
				t.Errorf("persisted session_origin = %q after the sync tick, want manual", got)
			}
			if got, ok := tick.row.Metadata[session.APICreatedMetadataKey]; ok {
				t.Errorf("sync tick stamped api_created=%q on an unmarked row, want none", got)
			}
		})
	}
}

// TestFindSessionNameByTemplateSkipsAPICreatedRow: an API-created row is an
// extra instance of its multi-session template, never the template's own
// session, so neither the snapshot's template hint nor the store lookup
// resolves the template to it (a configured named session of the template
// would otherwise take the row's session_name). Its own identity still
// resolves to it.
func TestFindSessionNameByTemplateSkipsAPICreatedRow(t *testing.T) {
	store := beads.NewMemStore()
	meta := session.APIAgentCreateMetadata(map[string]string{"template": "worker", "session_name": "test-city--worker-adhoc"},
		config.Agent{Name: "worker"}, "worker-adhoc")
	if _, err := store.Create(beads.Bead{Title: "adhoc worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel, "template:worker"}, Metadata: meta}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := loadSessionBeadSnapshot(store)
	if err != nil {
		t.Fatal(err)
	}
	for lookup, find := range map[string]func(string) string{
		"store":    func(q string) string { return findSessionNameByTemplate(store, q) },
		"snapshot": snapshot.FindSessionNameByTemplate,
	} {
		if got := find("worker"); got != "" {
			t.Errorf("%s lookup of template worker = %q, want none", lookup, got)
		}
		if got := find("worker-adhoc"); got != "test-city--worker-adhoc" {
			t.Errorf("%s lookup of worker-adhoc = %q, want test-city--worker-adhoc", lookup, got)
		}
	}
}

// TestAPICreatedAgentSessionKeepsProviderPersona pins the implicit-provider
// edge of #6095: an API-created row keeps origin=ephemeral, so a provider's
// implicit agent keeps its worker persona for it. isClientProviderChat strips
// the persona only from manual provider chats, so an api_created row is never
// mistaken for one.
func TestAPICreatedAgentSessionKeepsProviderPersona(t *testing.T) {
	agent := &config.Agent{Name: "claude", Implicit: true}
	if isClientProviderChat(agent, "ephemeral", "worker-adhoc") {
		t.Errorf("isClientProviderChat(origin=ephemeral) = true for an API-created agent row, want false")
	}
	if !isClientProviderChat(agent, "manual", "someone-elses-chat") {
		t.Errorf("isClientProviderChat(origin=manual, foreign alias) = false, want true: a manual provider chat outside its own queue identity loses the persona")
	}
}
