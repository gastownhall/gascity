package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// sessionInfosFromBeads projects raw session beads to session.Info through the
// session store front door (via the shared seedSessionInfo seeder), matching how
// the reconciler feeds snapshot.OpenInfos() into the pool-demand/session-wake
// filters. Every caller passes session-shaped fixtures and no consumer reads
// Info.Type, so the seeder's type-stamp is behavior-neutral here.
func sessionInfosFromBeads(bs []beads.Bead) []sessionpkg.Info {
	if bs == nil {
		return nil
	}
	infos := make([]sessionpkg.Info, len(bs))
	for i, b := range bs {
		infos[i] = seedSessionInfo(b)
	}
	return infos
}

// TestFilterAssignedWorkBeadsForSessionWakeKeepsOnlyReachableAssigneeSources
// pins the store scoping of the wake filter for a rig-scoped session.
//
// Two arms are reachable and one is not. Its OWN rig store is reachable, as it
// always was; the LEADING arm (ref "") is now reachable too, because that is
// where claim-time class routing writes an assignee on a split city and where
// the agent's own hook fan-out reads even on a single-store one
// (appendCityHookStore) — dropping a claim the session holds there is what left
// a live worker with no wake reason at all (ga-whzrt). Another rig's store stays
// unreachable, which is what keeps this a scoping rule rather than
// cross-store-for-everyone.
func TestFilterAssignedWorkBeadsForSessionWakeKeepsOnlyReachableAssigneeSources(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "riga", Path: filepath.Join(cityPath, "riga")},
			{Name: "rigb", Path: filepath.Join(cityPath, "rigb")},
		},
		Agents: []config.Agent{{
			Name: "worker",
			Dir:  "riga",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "worker",
			Dir:      "riga",
			Mode:     "on_demand",
		}},
	}
	sessions := []beads.Bead{{
		ID:     "session-1",
		Status: "open",
		Type:   sessionBeadType,
		Metadata: map[string]string{
			"template":                  "riga/worker",
			"session_name":              "worker-session",
			"configured_named_identity": "riga/worker",
		},
	}}
	work := []beads.Bead{
		{ID: "city-named", Status: "open", Assignee: "riga/worker"},
		{ID: "rig-named", Status: "open", Assignee: "riga/worker"},
		{ID: "city-session", Status: "in_progress", Assignee: "session-1"},
		{ID: "rig-session", Status: "in_progress", Assignee: "session-1"},
		{ID: "other-rig-session", Status: "in_progress", Assignee: "session-1"},
		{ID: "other-rig-named", Status: "open", Assignee: "riga/worker"},
	}
	storeRefs := []string{"", "riga", "", "riga", "rigb", "rigb"}

	got, gotRefs := filterAssignedWorkBeadsForSessionWake(cfg, cityPath, nil, sessionInfosFromBeads(sessions), work, storeRefs)

	wantIDs := []string{"city-named", "rig-named", "city-session", "rig-session"}
	wantRefs := []string{"", "riga", "", "riga"}
	if len(got) != len(wantIDs) {
		t.Fatalf("filtered work length = %d, want %d: %#v", len(got), len(wantIDs), got)
	}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Fatalf("filtered work IDs = %v, want %v", assignedWorkIDs(got), wantIDs)
		}
		if gotRefs[i] != wantRefs[i] {
			t.Fatalf("filtered store refs = %#v, want %#v aligned with beads", gotRefs, wantRefs)
		}
	}
}

func assignedWorkIDs(work []beads.Bead) []string {
	ids := make([]string, 0, len(work))
	for _, wb := range work {
		ids = append(ids, wb.ID)
	}
	return ids
}

func TestFilterAssignedWorkBeadsForPoolDemandAtDropsBudgetHeldBead(t *testing.T) {
	for _, tc := range budgetStampCases() {
		t.Run(tc.name, func(t *testing.T) {
			b := budgetDemandWork("assigned-budget-work", tc.stamp)
			b.Assignee = "worker"
			if tc.absent {
				delete(b.Metadata, beadmeta.BudgetDeferredUntilMetadataKey)
			}
			got, _ := filterAssignedWorkBeadsForPoolDemandAt(budgetDemandConfig(), "", nil, nil,
				[]beads.Bead{b}, []string{""}, budgetStampNow())
			if kept := len(got) == 1 && got[0].ID == b.ID; kept != !tc.held {
				t.Fatalf("assigned demand=%v, want kept=%v for stamp %q", assignedWorkIDs(got), !tc.held, tc.stamp)
			}
		})
	}
}

func TestFilterAssignedWorkBudgetStampControlsIdentityWake(t *testing.T) {
	for _, tc := range []struct {
		name, stamp string
		want        int
		cause       demandRowClaimability
	}{
		{name: "future stamp", stamp: "2999-01-01T00:00:00Z", cause: demandRowDeferred},
		{name: "expired stamp", stamp: "2000-01-01T00:00:00Z", want: 1, cause: demandRowClaimable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := budgetDemandConfig()
			b := budgetDemandWork("assigned-budget-work", tc.stamp)
			b.Assignee = "worker"
			unblocked := false
			b.IsBlocked = &unblocked
			filtered, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, []beads.Bead{b}, []string{""})
			var requests []SessionRequest
			for _, desired := range ComputePoolDesiredStates(cfg, filtered, nil, nil) {
				requests = append(requests, desired.Requests...)
			}
			t.Run("wake requests", func(t *testing.T) {
				if len(requests) != tc.want || (tc.want == 1 && requests[0].Tier != "wake-known-identity") {
					t.Fatalf("requests=%+v, want %d wake-known-identity", requests, tc.want)
				}
			})
			t.Run("classification", func(t *testing.T) {
				if got := classifyDemandRowClaimability(b, budgetStampNow()); got != tc.cause {
					t.Fatalf("classification=%q, want %q", got, tc.cause)
				}
			})
		})
	}
}

// TestFilterAssignedWorkBeadsForSessionWakeWithStoresProjectsSurvivingStores
// pins the store projection where alignment is CONSTRUCTED. Every other test of
// this contract exercises a consumer that is handed an already-aligned slice;
// this one drops a bead in the MIDDLE and asserts the legs move with it.
//
// The assertion is store IDENTITY, not length. A projection that dropped the
// bead but not its store yields a same-length pair that every downstream length
// check accepts, and the orphan release then writes the surviving bead through
// the leg that belonged to the dropped one — the exact cross-leg write ga-b0o6a
// exists to prevent. Distinct MemStore handles per index are what make that
// detectable.
func TestFilterAssignedWorkBeadsForSessionWakeWithStoresProjectsSurvivingStores(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "riga", Path: filepath.Join(cityPath, "riga")},
			{Name: "rigb", Path: filepath.Join(cityPath, "rigb")},
		},
		Agents: []config.Agent{{
			Name: "worker",
			Dir:  "riga",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "worker",
			Dir:      "riga",
			Mode:     "on_demand",
		}},
	}
	sessions := []beads.Bead{{
		ID:     "session-1",
		Status: "open",
		Type:   sessionBeadType,
		Metadata: map[string]string{
			"template":                  "riga/worker",
			"session_name":              "worker-session",
			"configured_named_identity": "riga/worker",
		},
	}}
	work := []beads.Bead{
		{ID: "leading-keep", Status: "in_progress", Assignee: "session-1"},
		{ID: "other-rig-drop", Status: "in_progress", Assignee: "session-1"},
		{ID: "own-rig-keep", Status: "in_progress", Assignee: "session-1"},
	}
	storeRefs := []string{"", "rigb", "riga"}
	stores := []beads.Store{beads.NewMemStore(), beads.NewMemStore(), beads.NewMemStore()}

	got, gotRefs, gotStores := filterAssignedWorkBeadsForSessionWakeWithStores(
		cfg, cityPath, nil, sessionInfosFromBeads(sessions), work, storeRefs, stores,
	)

	wantIDs := []string{"leading-keep", "own-rig-keep"}
	if gotIDs := assignedWorkIDs(got); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("filtered work IDs = %v, want %v — the middle bead must drop", gotIDs, wantIDs)
	}
	wantRefs := []string{"", "riga"}
	if !slices.Equal(gotRefs, wantRefs) {
		t.Fatalf("filtered store refs = %#v, want %#v aligned with beads", gotRefs, wantRefs)
	}
	if len(gotStores) != len(wantIDs) {
		t.Fatalf("filtered stores length = %d, want %d — a store must drop with its bead", len(gotStores), len(wantIDs))
	}
	wantStores := []beads.Store{stores[0], stores[2]}
	for i, want := range wantStores {
		if gotStores[i] != want {
			t.Fatalf("filtered store at index %d is not the input store for %q; the projection is misordered, so a release would write through another bead's leg", i, wantIDs[i])
		}
	}
}

func TestFilterAssignedWorkBeadsForSessionWakeCityScopedAgentIsCrossStoreEligible(t *testing.T) {
	// vp-kvp: a city-scoped singleton legitimately serves per-rig routed work.
	// Its assigned work may live in ANY store, so reachability must federate
	// across stores — gating it to its own configured rig is the cross-store
	// dead-drop this fixes. Rig-scoped agents stay single-store (unchanged).
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "riga")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "riga", Path: rigPath}},
		Agents: []config.Agent{{
			Name:  "auditor",
			Scope: "city",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "auditor",
			Scope:    "city",
			Mode:     "on_demand",
		}},
	}
	identity := cfg.NamedSessions[0].QualifiedName()
	work := []beads.Bead{
		{ID: "city-work", Status: "open", Assignee: identity},
		{ID: "rig-work", Status: "open", Assignee: identity},
	}
	storeRefs := []string{"", "riga"} // city store + rig store

	got, gotRefs := filterAssignedWorkBeadsForSessionWake(cfg, cityPath, nil, nil, work, storeRefs)

	if len(got) != 2 {
		t.Fatalf("city-scoped %q must be reachable from BOTH stores; got %d: %#v", identity, len(got), got)
	}
	if len(gotRefs) != len(got) || gotRefs[0] != "" || gotRefs[1] != "riga" {
		t.Fatalf("filtered store refs = %#v, want [\"\" riga] aligned with beads", gotRefs)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandKeepsDirectAssigneeAfterTemplateFallback(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{
			Name: "worker",
		}},
	}
	sessions := []beads.Bead{{
		ID:     "session-1",
		Status: "open",
		Type:   sessionBeadType,
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "worker-session",
		},
	}}
	work := []beads.Bead{{
		ID:       "direct-assigned",
		Status:   "in_progress",
		Assignee: "session-1",
		Metadata: map[string]string{},
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, sessionInfosFromBeads(sessions), work, []string{""})

	if len(got) != 1 || got[0].ID != "direct-assigned" {
		t.Fatalf("filtered work = %#v, want direct-assigned work preserved through template fallback", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandKeepsLegacyWorkflowRunTarget(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{
			Name: "worker",
		}},
	}
	work := []beads.Bead{{
		ID:       "legacy-workflow-root",
		Status:   "in_progress",
		Assignee: "worker-dead",
		Metadata: map[string]string{
			"gc.kind":       "workflow",
			"gc.run_target": "worker",
		},
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, []string{""})

	if len(got) != 1 || got[0].ID != "legacy-workflow-root" {
		t.Fatalf("filtered work = %#v, want legacy workflow root preserved through run_target fallback", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandKeepsPersistedBoundRoute(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "gascity-packs")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "gascity-packs", Path: rigPath}},
		Agents: []config.Agent{{
			Name: "implementation-worker",
			Dir:  "gascity-packs",
		}},
	}
	sessionName := "gc__implementation-worker-mc-xbvk5"
	sessions := []beads.Bead{{
		ID:     "mc-xbvk5",
		Status: "open",
		Type:   sessionBeadType,
		Metadata: map[string]string{
			"template":     "gascity-packs/gc.implementation-worker",
			"session_name": sessionName,
		},
	}}
	work := []beads.Bead{{
		ID:       "gp-qx0o",
		Status:   "in_progress",
		Assignee: sessionName,
		Metadata: map[string]string{
			"gc.routed_to": "gascity-packs/gc.implementation-worker",
		},
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, cityPath, nil, sessionInfosFromBeads(sessions), work, []string{"gascity-packs"})

	if len(got) != 1 || got[0].ID != "gp-qx0o" {
		t.Fatalf("filtered work = %#v, want persisted bound route preserved", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandNormalizesInstanceSuffixedRouteTarget(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{
			Name:              "worker",
			MinActiveSessions: intPtr(1),
			MaxActiveSessions: intPtr(3),
		}},
	}
	work := []beads.Bead{{
		ID:       "instance-routed",
		Status:   "in_progress",
		Assignee: "worker-dead",
		Metadata: map[string]string{
			"gc.routed_to": "worker-1",
		},
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, []string{""})

	if len(got) != 1 || got[0].ID != "instance-routed" {
		t.Fatalf("filtered work = %#v, want instance-suffixed route target normalized to the base template and kept", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandLeavesUnmatchedInstanceSuffixAlone(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{
			Name:              "worker",
			MinActiveSessions: intPtr(1),
			MaxActiveSessions: intPtr(3),
		}},
	}
	work := []beads.Bead{{
		ID:       "out-of-range-routed",
		Status:   "in_progress",
		Assignee: "worker-dead",
		Metadata: map[string]string{
			"gc.routed_to": "worker-99",
		},
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, []string{""})

	if len(got) != 0 {
		t.Fatalf("filtered work = %#v, want out-of-range instance suffix left unmatched and dropped", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandDropsDeferredRoutedBead(t *testing.T) {
	// A deferred bead retaining a stale gc.routed_to must not count as pool
	// demand. bd ready (and so scale_check) already hides it; the raw
	// List(status=open) pass this filter draws from does not. Without the
	// deferred exclusion it drives poolDesired=1 with no ready work behind it.
	cfg := &config.City{
		Agents: []config.Agent{{
			Name: "worker",
		}},
	}
	future := time.Now().UTC().Add(720 * time.Hour)
	work := []beads.Bead{
		{
			ID:       "deferred-routed-anchor",
			Status:   "open",
			Assignee: "worker-dead",
			Metadata: map[string]string{
				"gc.routed_to": "worker",
			},
			DeferUntil: &future,
		},
		{
			ID:       "live-routed-work",
			Status:   "in_progress",
			Assignee: "worker-dead",
			Metadata: map[string]string{
				"gc.routed_to": "worker",
			},
		},
	}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, []string{"", ""})

	if len(got) != 1 || got[0].ID != "live-routed-work" {
		t.Fatalf("filtered work = %#v, want only live-routed-work (deferred anchor dropped)", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandKeepsElapsedDeferRoutedBead(t *testing.T) {
	// A defer_until in the past is elapsed — the bead is ready again and must
	// still count as demand. Only a FUTURE defer_until parks it.
	cfg := &config.City{
		Agents: []config.Agent{{
			Name: "worker",
		}},
	}
	past := time.Now().UTC().Add(-1 * time.Hour)
	work := []beads.Bead{{
		ID:       "elapsed-defer-work",
		Status:   "open",
		Assignee: "worker-dead",
		Metadata: map[string]string{
			"gc.routed_to": "worker",
		},
		DeferUntil: &past,
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, []string{""})

	if len(got) != 1 || got[0].ID != "elapsed-defer-work" {
		t.Fatalf("filtered work = %#v, want elapsed-defer bead preserved as demand", got)
	}
}

// TestFilterAssignedWorkBeadsForPoolDemandDropsElapsedBdDeferredRoutedBead
// pins issue #6207: bd records the routed bead deferred with a defer_until that
// has passed, and its assignee resolves to no session. bd ready (the pool claim
// query) keeps hiding the row until the store itself wakes it, so pool demand
// must not request a worker for it. The row is decoded from the store's wire
// shape, as every production read builds it.
func TestFilterAssignedWorkBeadsForPoolDemandDropsElapsedBdDeferredRoutedBead(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{
			Name: "worker",
		}},
	}
	decode := func(t *testing.T, payload string) beads.Bead {
		t.Helper()
		b, ok := beads.DecodeBeadEventPayload([]byte(payload))
		if !ok {
			t.Fatalf("DecodeBeadEventPayload(%s) returned ok=false", payload)
		}
		return b
	}
	demandRequests := func(work []beads.Bead) []SessionRequest {
		filtered, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, make([]string, len(work)))
		var requests []SessionRequest
		for _, ds := range ComputePoolDesiredStates(cfg, filtered, nil, nil) {
			requests = append(requests, ds.Requests...)
		}
		return requests
	}

	// Control: the same routed row once the store has woken it (open, date
	// cleared) is demand the template-identity wake serves.
	woken := decode(t, `{"id":"routed-work","status":"open","issue_type":"task","assignee":"worker","metadata":{"gc.routed_to":"worker"}}`)
	if got := demandRequests([]beads.Bead{woken}); len(got) != 1 || got[0].Tier != "wake-known-identity" {
		t.Fatalf("woken row requests = %#v, want one wake-known-identity (control)", got)
	}

	parked := decode(t, `{"id":"routed-work","status":"deferred","defer_until":"2020-01-01T00:00:00Z","issue_type":"task","assignee":"worker","metadata":{"gc.routed_to":"worker"}}`)
	if got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, []beads.Bead{parked}, []string{""}); len(got) != 0 {
		t.Fatalf("filtered work = %#v, want the store-deferred row with an elapsed date dropped from pool demand", got)
	}
	if got := demandRequests([]beads.Bead{parked}); len(got) != 0 {
		t.Fatalf("parked row requests = %#v, want none: no worker can claim a row bd ready hides", got)
	}
	if got := classifyDemandRowClaimability(parked, time.Now()); got != demandRowDeferred {
		t.Fatalf("classifyDemandRowClaimability = %q, want %q", got, demandRowDeferred)
	}
}

// TestFilterAssignedWorkBeadsForPoolDemandDropsBdBlockedRoutedBead probes
// ga-1qz2dic ruling R6: bd records the routed bead blocked, which the store
// folds to status open with the raw status in SourceStatus. bd ready (the pool
// claim query) hides the row, so pool demand must not request a worker for it.
func TestFilterAssignedWorkBeadsForPoolDemandDropsBdBlockedRoutedBead(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	row := func(sourceStatus string) beads.Bead {
		return beads.Bead{
			ID:           "routed-work",
			Status:       "open",
			Type:         "task",
			Assignee:     "worker",
			SourceStatus: sourceStatus,
			Metadata:     map[string]string{"gc.routed_to": "worker"},
		}
	}
	demandRequests := func(work []beads.Bead) []SessionRequest {
		filtered, _ := filterAssignedWorkBeadsForPoolDemand(cfg, "", nil, nil, work, make([]string, len(work)))
		var requests []SessionRequest
		for _, ds := range ComputePoolDesiredStates(cfg, filtered, nil, nil) {
			requests = append(requests, ds.Requests...)
		}
		return requests
	}

	// Control: the same routed row recorded open is demand.
	if got := demandRequests([]beads.Bead{row("open")}); len(got) != 1 {
		t.Fatalf("open row requests = %#v, want one (control)", got)
	}
	if got := demandRequests([]beads.Bead{row("blocked")}); len(got) != 0 {
		t.Fatalf("blocked row requests = %#v, want none: no worker can claim a row bd ready hides", got)
	}
}

func TestFilterAssignedWorkBeadsForPoolDemandDropsDirectAssigneeFromUnreachableStore(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "riga")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "riga", Path: rigPath}},
		Agents: []config.Agent{{
			Name: "worker",
		}},
	}
	sessions := []beads.Bead{{
		ID:     "session-1",
		Status: "open",
		Type:   sessionBeadType,
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "worker-session",
		},
	}}
	work := []beads.Bead{{
		ID:       "rig-direct-assigned",
		Status:   "in_progress",
		Assignee: "session-1",
		Metadata: map[string]string{},
	}}

	got, _ := filterAssignedWorkBeadsForPoolDemand(cfg, cityPath, nil, sessionInfosFromBeads(sessions), work, []string{"riga"})

	if len(got) != 0 {
		t.Fatalf("filtered work = %#v, want unreachable rig-store direct assignment dropped", got)
	}
}

// A rig-bound seat's gate reads the census leg set, so its city-store claim
// holds it (mc-3ixn3.16 ruling: one leg set for gate and cascade); its rig claim
// does too.
func TestSessionHasOpenAssignedWorkCountsCityStoreWorkForARigBoundSeat(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "riga")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "riga", Path: rigPath}},
		Agents: []config.Agent{{
			Name: "worker",
			Dir:  "riga",
		}},
	}
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	session := beads.Bead{
		ID:     "session-1",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"template":     "riga/worker",
			"session_name": "worker-session",
		},
	}
	cityWork, err := cityStore.Create(beads.Bead{
		ID:       "city-work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create city work: %v", err)
	}

	has, err := sessionHasOpenAssignedWorkForReachableStore(testSeatWork(cityPath, cfg, cityStore, map[string]beads.Store{"riga": rigStore}), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("sessionHasOpenAssignedWorkForReachableStore: %v", err)
	}
	if !has {
		t.Fatal("city-store assigned work must count for a rig-bound seat")
	}
	if err := cityStore.Close(cityWork.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := rigStore.Create(beads.Bead{
		ID:       "rig-work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create rig work: %v", err)
	}
	has, err = sessionHasOpenAssignedWorkForReachableStore(testSeatWork(cityPath, cfg, cityStore, map[string]beads.Store{"riga": rigStore}), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("sessionHasOpenAssignedWorkForReachableStore: %v", err)
	}
	if !has {
		t.Fatal("rig-store assigned work should count for a rig-scoped session")
	}
}

// TestSessionAssignedWorkGuardsFederateForCityScopedSession is the cross-store
// regression for the reconciler guard path. A city-scoped (cross-store-eligible)
// session legitimately owns rig-store-routed work (vp-kvp), so every reachable-store
// guard the drain/close/recycle/stranded paths consult — the open-work check, the
// awake check, the stranded-bead lookup, and the stranded-work collector — must
// federate across the city store AND every rig store for it, exactly like
// openSessionReachableStoreRef's cross-store wildcard. Before the fix these guards
// resolved the city-scoped session to a single configured store and missed its
// rig-store work, so a live holder could be closed/drained/recycled or
// under-reported (#3453 re-regression). Rig-scoped sessions stay single-store
// (covered by TestSessionHasOpenAssignedWorkUsesOnlyReachableStore).
func TestSessionAssignedWorkGuardsFederateForCityScopedSession(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "riga")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "riga", Path: rigPath}},
		Agents: []config.Agent{{
			Name:  "auditor",
			Scope: "city",
		}},
	}
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	rigStores := map[string]beads.Store{"riga": rigStore}
	session := beads.Bead{
		ID:     "session-1",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"template":     "auditor",
			"session_name": "auditor-session",
		},
	}
	// Work lives ONLY in the rig store, assigned to the city-scoped session.
	rigWork, err := rigStore.Create(beads.Bead{
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create rig work: %v", err)
	}
	inProgress := "in_progress"
	if err := rigStore.Update(rigWork.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark rig work in progress: %v", err)
	}

	has, err := sessionHasOpenAssignedWorkForReachableStore(testSeatWork(cityPath, cfg, cityStore, rigStores), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("sessionHasOpenAssignedWorkForReachableStore: %v", err)
	}
	if !has {
		t.Fatal("city-scoped session must see its rig-store work across stores (close/drain guard)")
	}

	awake, err := sessionHasAwakeAssignedWorkForReachableStore(testSeatWork(cityPath, cfg, cityStore, rigStores), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("sessionHasAwakeAssignedWorkForReachableStore: %v", err)
	}
	if !awake {
		t.Fatal("city-scoped session's in-progress rig-store work must keep it awake (recycle guard)")
	}

	// The in_progress arm resolves the same cross-store reachability, so a
	// city-scoped session's in_progress rig-store row is found across legs.
	bead, found, err := firstInProgressAssignedWorkBeadForReachableStore(testSeatWork(cityPath, cfg, cityStore, rigStores), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("firstInProgressAssignedWorkBeadForReachableStore: %v", err)
	}
	if !found || bead.ID != rigWork.ID {
		t.Fatalf("in_progress lookup must find rig-store work for a city-scoped session; found=%v bead=%q want=%q", found, bead.ID, rigWork.ID)
	}

	stranded, err := collectSessionAssignedWorkInfo(testSeatWork(cityPath, cfg, cityStore, rigStores), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("collectSessionAssignedWorkInfo: %v", err)
	}
	if len(stranded) != 1 || stranded[0].bead.ID != rigWork.ID {
		t.Fatalf("stranded-work collector must include rig-store work for a city-scoped session; got %#v", stranded)
	}
}

// TestFirstOpenClaimableAssignedWorkBeadFederatesAcrossReachableStores is the
// cross-store regression for the drain-ack classifier's OPEN arm. Like its
// in_progress peer it must federate across every reachable leg for a city-scoped
// session (vp-kvp) — and because this arm SUPPRESSES provably-non-claimable rows,
// a suppressed row on one leg must never mask a genuine strand on another.
//
// Each case parks a deferred row on one store and the claimable strand on the
// other. The resolved plan visits the leading city store (Authority) before the
// rig federation tail, so the first case is the suppressed-row-first direction
// and the second is the control that the tail is not preferred; if that order
// ever flips the two simply swap roles and both assertions still hold.
//
// The strand is identified by TITLE, not ID: each MemStore mints its own "gc-N"
// sequence, so the two stores' first rows share an ID and an ID assertion here
// would pass no matter which store answered.
func TestFirstOpenClaimableAssignedWorkBeadFederatesAcrossReachableStores(t *testing.T) {
	session := beads.Bead{
		ID:     "session-1",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"template":     "auditor",
			"session_name": "auditor-session",
		},
	}
	for _, tc := range []struct {
		name        string
		strandInRig bool
	}{
		{name: "strand in rig store, deferred row in city store", strandInRig: true},
		{name: "strand in city store, deferred row in rig store", strandInRig: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			rigPath := filepath.Join(cityPath, "riga")
			cfg := &config.City{
				Rigs: []config.Rig{{Name: "riga", Path: rigPath}},
				Agents: []config.Agent{{
					Name:  "auditor",
					Scope: "city",
				}},
			}
			cityStore := beads.NewMemStore()
			rigStore := beads.NewMemStore()
			rigStores := map[string]beads.Store{"riga": rigStore}

			strandStore, deferredStore := rigStore, beads.Store(cityStore)
			if !tc.strandInRig {
				strandStore, deferredStore = cityStore, rigStore
			}
			// A FROZEN instant, threaded into the finder: the open arm's deferral
			// evaluation takes its `now` from the caller, so the boundary this row
			// sits on is fixed by the test rather than by whatever wall clock the
			// suite happens to run at.
			now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
			deferUntil := now.Add(time.Hour)
			if _, err := deferredStore.Create(beads.Bead{
				Title:      "deferred row",
				Type:       "task",
				Status:     "open",
				Assignee:   session.ID,
				DeferUntil: &deferUntil,
			}); err != nil {
				t.Fatalf("Create deferred work: %v", err)
			}
			strand, err := strandStore.Create(beads.Bead{
				Title:    "claimable strand",
				Type:     "task",
				Status:   "open",
				Assignee: session.ID,
			})
			if err != nil {
				t.Fatalf("Create strand: %v", err)
			}

			bead, found, err := firstOpenClaimableAssignedWorkBeadForReachableStore(testSeatWork(cityPath, cfg, cityStore, rigStores), sessiontest.SeedBead(t, session), now)
			if err != nil {
				t.Fatalf("firstOpenClaimableAssignedWorkBeadForReachableStore: %v", err)
			}
			if !found || bead.Title != strand.Title {
				t.Fatalf("open-arm lookup must federate across stores and look past the deferred row; found=%v bead=%q want=%q", found, bead.Title, strand.Title)
			}
		})
	}
}

func TestSessionHasOpenAssignedWorkMatchesConfiguredNamedSessionRuntimeFallback(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:        "worker",
			BindingName: "pack",
		}},
		NamedSessions: []config.NamedSession{{
			Template:    "worker",
			BindingName: "pack",
			Mode:        "on_demand",
		}},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "pack.worker")
	store := beads.NewMemStore()
	session := beads.Bead{
		ID:     "session-1",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"template":                   "pack.worker",
			"session_name":               sessionName,
			namedSessionMetadataKey:      "true",
			namedSessionModeMetadata:     "on_demand",
			namedSessionIdentityMetadata: "",
		},
	}
	if _, err := store.Create(beads.Bead{
		ID:       "named-work",
		Type:     "task",
		Status:   "open",
		Assignee: "pack.worker",
	}); err != nil {
		t.Fatalf("Create named work: %v", err)
	}

	has, err := sessionHasOpenAssignedWorkForReachableStore(testSeatWork("", cfg, store, nil), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("sessionHasOpenAssignedWorkForReachableStore: %v", err)
	}
	if !has {
		t.Fatal("configured named-session runtime-name fallback assignment should count as open assigned work")
	}
}

func TestSessionAssignmentIdentifiersForConfigConfiguredNamedSessionFallbackIsConservative(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:        "worker",
			BindingName: "pack",
		}},
		NamedSessions: []config.NamedSession{{
			Template:    "worker",
			BindingName: "pack",
			Mode:        "on_demand",
		}},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "pack.worker")

	tests := []struct {
		name    string
		session beads.Bead
	}{
		{
			name: "identity metadata already present",
			session: beads.Bead{
				ID: "session-with-identity",
				Metadata: map[string]string{
					"template":                   "pack.worker",
					"session_name":               sessionName,
					namedSessionMetadataKey:      "true",
					namedSessionIdentityMetadata: "pack.other",
				},
			},
		},
		{
			name: "template mismatch",
			session: beads.Bead{
				ID: "session-template-mismatch",
				Metadata: map[string]string{
					"template":                   "pack.other",
					"session_name":               sessionName,
					namedSessionMetadataKey:      "true",
					namedSessionIdentityMetadata: "",
				},
			},
		},
		{
			name: "runtime name mismatch",
			session: beads.Bead{
				ID: "session-runtime-mismatch",
				Metadata: map[string]string{
					"template":                   "pack.worker",
					"session_name":               "different-session",
					namedSessionMetadataKey:      "true",
					namedSessionIdentityMetadata: "",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, identifier := range sessionAssignmentIdentifiersForConfig(tt.session, cfg) {
				if identifier == "pack.worker" {
					t.Fatalf("identifiers include configured identity %q for conservative mismatch case: %v", identifier, sessionAssignmentIdentifiersForConfig(tt.session, cfg))
				}
			}
		})
	}
}

func TestAgentReachesWorkflowStore(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "alpha")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "alpha", Path: rigPath}},
	}
	hqAgent := &config.Agent{Name: "mayor"}
	rigAgent := &config.Agent{Name: "polecat", Dir: "alpha"}

	cases := []struct {
		name     string
		storeRef string
		agent    *config.Agent
		want     bool
	}{
		{name: "hq agent reaches city store", storeRef: "city:test-city", agent: hqAgent, want: true},
		{name: "hq agent cannot reach rig store", storeRef: "rig:alpha", agent: hqAgent, want: false},
		{name: "rig agent reaches own rig store", storeRef: "rig:alpha", agent: rigAgent, want: true},
		{name: "rig agent cannot reach city store", storeRef: "city:test-city", agent: rigAgent, want: false},
		{name: "rig agent cannot reach a different rig", storeRef: "rig:beta", agent: rigAgent, want: false},
		{name: "empty storeRef is unreachable for rig agent", storeRef: "", agent: rigAgent, want: false},
		{name: "empty storeRef is unreachable for hq agent", storeRef: "", agent: hqAgent, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := agentutil.AgentReachesWorkflowStore(tc.storeRef, tc.agent, cityPath, cfg); got != tc.want {
				t.Fatalf("AgentReachesWorkflowStore(%q, %q) = %v, want %v", tc.storeRef, tc.agent.Name, got, tc.want)
			}
		})
	}

	if !agentutil.AgentReachesWorkflowStore("city:test-city", nil, cityPath, cfg) {
		t.Fatal("nil agent should permissively reach any store")
	}
	if !agentutil.AgentReachesWorkflowStore("rig:alpha", rigAgent, cityPath, nil) {
		t.Fatal("nil cfg should permissively reach any store")
	}
}

func TestAgentReachableStoreLabel(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "alpha")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "alpha", Path: rigPath}},
	}
	hqAgent := &config.Agent{Name: "mayor"}
	rigAgent := &config.Agent{Name: "polecat", Dir: "alpha"}

	if got := agentutil.AgentReachableStoreLabel(hqAgent, cityPath, "test-city", cfg); got != "city:test-city" {
		t.Errorf("hq agent label = %q, want city:test-city", got)
	}
	if got := agentutil.AgentReachableStoreLabel(rigAgent, cityPath, "test-city", cfg); got != "rig:alpha" {
		t.Errorf("rig agent label = %q, want rig:alpha", got)
	}
	if got := agentutil.AgentReachableStoreLabel(hqAgent, cityPath, "", cfg); got != "city:city" {
		t.Errorf("hq agent label with empty cityName = %q, want city:city", got)
	}
	if got := agentutil.AgentReachableStoreLabel(nil, cityPath, "test-city", cfg); got != "" {
		t.Errorf("nil agent label = %q, want empty", got)
	}
	if got := agentutil.AgentReachableStoreLabel(hqAgent, cityPath, "test-city", nil); got != "" {
		t.Errorf("nil cfg label = %q, want empty", got)
	}
}

func TestSessionHasOpenAssignedWorkIncludesReachableAssignedWisp(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "riga")
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "riga", Path: rigPath}},
		Agents: []config.Agent{{
			Name: "worker",
			Dir:  "riga",
		}},
	}
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	session := beads.Bead{
		ID:     "session-1",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"template":     "riga/worker",
			"session_name": "worker-session",
		},
	}
	wisp, err := rigStore.Create(beads.Bead{
		ID:        "rig-wisp-work",
		Title:     "active workflow step",
		Type:      "task",
		Status:    "in_progress",
		Assignee:  session.Metadata["session_name"],
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create rig wisp work: %v", err)
	}
	inProgress := "in_progress"
	if err := rigStore.Update(wisp.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark rig wisp in progress: %v", err)
	}

	has, err := sessionHasOpenAssignedWorkForReachableStore(testSeatWork(cityPath, cfg, cityStore, map[string]beads.Store{"riga": rigStore}), sessiontest.SeedBead(t, session))
	if err != nil {
		t.Fatalf("sessionHasOpenAssignedWorkForReachableStore: %v", err)
	}
	if !has {
		t.Fatal("reachable assigned wisp work should count before closing a session")
	}
}

func TestFirstInProgressAssignedWorkBeadIncludesAssignedWisp(t *testing.T) {
	store := beads.NewMemStore()
	wisp, err := store.Create(beads.Bead{
		Title:     "active workflow step",
		Type:      "task",
		Assignee:  "worker-session",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create wisp work: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(wisp.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark wisp in progress: %v", err)
	}

	// An in_progress wisp assigned to the seat is surfaced for session diagnostics.
	got, found, err := firstInProgressAssignedWorkBeadForReachableStore(testSeatWork("", nil, store, nil), sessionpkg.Info{ID: "worker-session"})
	if err != nil {
		t.Fatalf("firstInProgressAssignedWorkBeadForReachableStore: %v", err)
	}
	if !found {
		t.Fatal("assigned wisp work should be found for session diagnostics")
	}
	if got.ID != wisp.ID {
		t.Fatalf("first assigned work ID = %q, want %q", got.ID, wisp.ID)
	}
}

func TestResolveTaskWorkDirIncludesAssignedWisp(t *testing.T) {
	workDir := t.TempDir()
	store := beads.NewMemStore()
	wisp, err := store.Create(beads.Bead{
		Title:     "active workflow step",
		Type:      "task",
		Assignee:  "worker-session",
		Metadata:  map[string]string{"work_dir": workDir},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create wisp work: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(wisp.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark wisp in progress: %v", err)
	}

	if got := resolveTaskWorkDir("", store, "worker-session"); got != workDir {
		t.Fatalf("resolveTaskWorkDir = %q, want assigned wisp work_dir %q", got, workDir)
	}
}

func TestResolveTaskWorkDirPrefersPreparedDrainSourceAnchor(t *testing.T) {
	sourceWorkDir := t.TempDir()
	launcherWorkDir := t.TempDir()
	store := beads.NewMemStore()
	source, err := store.Create(beads.Bead{
		Title: "implementation source anchor",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.LegacyWorkDirMetadataKey: sourceWorkDir,
		},
	})
	if err != nil {
		t.Fatalf("Create source anchor: %v", err)
	}
	root, err := store.Create(beads.Bead{
		Title: "drain item workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.DrainMemberIDMetadataKey: source.ID,
			beadmeta.LegacyWorkDirMetadataKey: launcherWorkDir,
		},
	})
	if err != nil {
		t.Fatalf("Create item root: %v", err)
	}
	step, err := store.Create(beads.Bead{
		Title:    "implementation step",
		Type:     "task",
		Assignee: "worker-session",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:    root.ID,
			beadmeta.WorkDirMetadataKey:       launcherWorkDir,
			beadmeta.LegacyWorkDirMetadataKey: launcherWorkDir,
		},
	})
	if err != nil {
		t.Fatalf("Create implementation step: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(step.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark implementation step in progress: %v", err)
	}

	if got := resolveTaskWorkDir("", store, "worker-session"); got != sourceWorkDir {
		t.Fatalf("resolveTaskWorkDir = %q, want prepared source work dir %q", got, sourceWorkDir)
	}
}

// TestResolveTaskWorkDirPrefersCreatorWorkDirOverStampedCanonical pins the
// key precedence for non-drain beads: legacy `work_dir` is written by the
// worktree creator, while `gc.work_dir` is an observability stamp
// reconciliation mirrors from an observed cwd and is never launch authority.
// The creator's record wins when present; a bare stamp with no legacy key
// must not resolve at all (the launcher's own dir wins by default instead).
func TestResolveTaskWorkDirPrefersCreatorWorkDirOverStampedCanonical(t *testing.T) {
	creatorDir := t.TempDir()
	observedDir := t.TempDir()
	store := beads.NewMemStore()
	task, err := store.Create(beads.Bead{
		Title:    "assigned task",
		Type:     "task",
		Assignee: "worker-session",
		Metadata: map[string]string{
			beadmeta.WorkDirMetadataKey: observedDir,
		},
	})
	if err != nil {
		t.Fatalf("Create assigned task: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark assigned task in progress: %v", err)
	}

	if got := resolveTaskWorkDir("", store, "worker-session"); got != "" {
		t.Fatalf("resolveTaskWorkDir = %q, want empty: a bare gc.work_dir stamp (no legacy work_dir) must not resolve (stamped dir was %q)", got, observedDir)
	}

	if err := store.Update(task.ID, beads.UpdateOpts{Metadata: map[string]string{
		beadmeta.LegacyWorkDirMetadataKey: creatorDir,
		beadmeta.WorkDirMetadataKey:       observedDir,
	}}); err != nil {
		t.Fatalf("add creator work_dir: %v", err)
	}

	if got := resolveTaskWorkDir("", store, "worker-session"); got != creatorDir {
		t.Fatalf("resolveTaskWorkDir = %q, want creator work_dir %q (not stamped %q)", got, creatorDir, observedDir)
	}
}

// TestFilterAssignedWorkBeadsForPoolDemandReturnsAlignedStoreRefs pins that
// the pool-demand filter returns each kept row's own store ref, in kept order,
// so readiness resolves per (store ref, bead ID). Dropped deferred and
// unroutable rows take their refs with them; a row beyond a short ref slice is
// unreachable and dropped; no input refs pass the rows through unresolved.
func TestFilterAssignedWorkBeadsForPoolDemandReturnsAlignedStoreRefs(t *testing.T) {
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Scope: "city"}}}
	routed := func(id string) beads.Bead {
		return beads.Bead{ID: id, Status: "open", Assignee: "worker", Metadata: map[string]string{"gc.routed_to": "worker"}}
	}
	deferred := routed("deferred")
	deferred.DeferUntil = &future
	unroutable := beads.Bead{ID: "unroutable", Status: "open", Assignee: "nobody", Metadata: map[string]string{}}

	t.Run("interleaved kept and dropped rows", func(t *testing.T) {
		work := []beads.Bead{routed("a"), deferred, routed("b"), unroutable, routed("c")}
		refs := []string{"", "riga", "riga", "rigb", "rigb"}
		got, gotRefs := filterAssignedWorkBeadsForPoolDemandAt(cfg, "", nil, nil, work, refs, now)
		if ids := beadIDs(got); !slices.Equal(ids, []string{"a", "b", "c"}) {
			t.Fatalf("kept IDs = %v, want [a b c]", ids)
		}
		if !slices.Equal(gotRefs, []string{"", "riga", "rigb"}) {
			t.Fatalf("kept refs = %q, want [\"\" riga rigb]", gotRefs)
		}
	})
	t.Run("short refs drop the uncovered row", func(t *testing.T) {
		got, gotRefs := filterAssignedWorkBeadsForPoolDemandAt(cfg, "", nil, nil, []beads.Bead{routed("a"), routed("b")}, []string{"riga"}, now)
		if ids := beadIDs(got); !slices.Equal(ids, []string{"a"}) || !slices.Equal(gotRefs, []string{"riga"}) {
			t.Fatalf("kept = %v refs %q, want [a] [riga]", ids, gotRefs)
		}
	})
	t.Run("no refs pass rows through unresolved", func(t *testing.T) {
		work := []beads.Bead{routed("a")}
		got, gotRefs := filterAssignedWorkBeadsForPoolDemandAt(cfg, "", nil, nil, work, nil, now)
		if len(got) != 1 || len(gotRefs) != 0 {
			t.Fatalf("kept = %v refs %q, want the row with no refs", beadIDs(got), gotRefs)
		}
		ready := map[storeScopedBeadKey]bool{{StoreRef: "", ID: "a"}: true}
		if flags := readyAssignedFlagsForBeads(ready, got, gotRefs); !slices.Equal(flags, []bool{false}) {
			t.Fatalf("flags = %v, want [false]: a missing ref is never the city store", flags)
		}
	})
}

// TestFreshWakeDemandUsesEachRowsOwnStoreReadiness pins store-scoped readiness
// through the filter and the fresh-wake planner: the same bead ID in the city
// store and a rig store is two rows, and only the row whose own store proved it
// ready may plan a clean session for a wake_mode="fresh" agent's asleep
// assignee. A ready row in one store never makes its namesake in another
// eligible.
func TestFreshWakeDemandUsesEachRowsOwnStoreReadiness(t *testing.T) {
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	agent := poolAgent("claude", "", intPtr(5), 0)
	agent.WakeMode = "fresh"
	agent.Scope = "city"
	cfg := &config.City{Agents: []config.Agent{agent}}
	sessions := sessionInfosFromBeads([]beads.Bead{poolSessionBeadWithState("sess-1", "asleep", "")})
	row := func(title string) beads.Bead {
		b := workBead("step-1", "claude", "sess-1", "open", 2)
		b.Title = title
		return b
	}
	cases := []struct {
		name      string
		work      []beads.Bead
		refs      []string
		readyRef  string
		wantFlags []bool
		wantTitle string
	}{
		{
			name:      "rig row ready, city row blocked",
			work:      []beads.Bead{row("city"), row("rig")},
			refs:      []string{"", "riga"},
			readyRef:  "riga",
			wantFlags: []bool{false, true},
			wantTitle: "rig",
		},
		{
			name:      "city row ready, rig row blocked",
			work:      []beads.Bead{row("rig"), row("city")},
			refs:      []string{"riga", ""},
			readyRef:  "",
			wantFlags: []bool{false, true},
			wantTitle: "city",
		},
		{
			name:      "readiness in an absent store makes nothing eligible",
			work:      []beads.Bead{row("city")},
			refs:      []string{""},
			readyRef:  "riga",
			wantFlags: []bool{false},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			readyAssigned := map[storeScopedBeadKey]bool{{StoreRef: tc.readyRef, ID: "step-1"}: true}
			kept, keptRefs := filterAssignedWorkBeadsForPoolDemandAt(cfg, "", nil, sessions, tc.work, tc.refs, now)
			flags := readyAssignedFlagsForBeads(readyAssigned, kept, keptRefs)
			if !slices.Equal(flags, tc.wantFlags) {
				t.Fatalf("flags = %v, want %v", flags, tc.wantFlags)
			}
			var reqs []SessionRequest
			for _, ds := range computePoolDesiredStatesParkedAt(cfg, kept, flags, sessions, nil, nil, now, nil, nil) {
				reqs = append(reqs, ds.Requests...)
			}
			if tc.wantTitle == "" {
				if len(reqs) != 0 {
					t.Fatalf("requests = %+v, want none", reqs)
				}
				return
			}
			if len(reqs) != 1 || reqs[0].Tier != "wake-known-identity" || reqs[0].SessionBeadID != "" || reqs[0].WorkBeadTitle != tc.wantTitle {
				t.Fatalf("requests = %+v, want one clean wake-known-identity for the %s row", reqs, tc.wantTitle)
			}
		})
	}
}
