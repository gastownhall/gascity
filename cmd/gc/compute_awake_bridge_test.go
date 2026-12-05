package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

func TestBuildAwakeInputFromReconcilerUsesLifecycleProjectionForCompatibilityStates(t *testing.T) {
	now := time.Now().UTC()
	input := buildAwakeInputFromReconciler(
		&config.City{},
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, beads.Bead{
			ID:     "mc-session-1",
			Status: "open",
			Type:   "session",
			Metadata: map[string]string{
				"state":        "stopped",
				"session_name": "s-worker",
				"template":     "worker",
			},
		})},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
	)

	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	if got := input.SessionBeads[0].State; got != "asleep" {
		t.Fatalf("State = %q, want asleep-compatible projection for stopped", got)
	}
}

// TestBuildAwakeInputFromReconcilerReadsInfoSnapshot pins that the scan projects
// the typed session.Info it is handed rather than re-deriving any field: it sets a
// SleepReason on the Info that no raw bead projection would carry and asserts that
// value survives into the AwakeSessionBead.
func TestBuildAwakeInputFromReconcilerReadsInfoSnapshot(t *testing.T) {
	now := time.Now().UTC()
	b := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "s-worker",
			"template":     "worker",
			"sleep_reason": "from-bead",
		},
	}
	info := sessiontest.SeedBead(t, b)
	info.SleepReason = "from-snapshot"

	input := buildAwakeInputFromReconciler(
		&config.City{}, "", []session.Info{info},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, now,
	)

	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	if got := input.SessionBeads[0].SleepReason; got != "from-snapshot" {
		t.Fatalf("SleepReason = %q, want from-snapshot (scan must read the Info snapshot, not re-derive the raw bead)", got)
	}
}

func TestBuildAwakeInputFromReconcilerPrefersFreshCompletedPoolSession(t *testing.T) {
	decisionTime := time.Date(2026, 7, 28, 21, 0, 0, 0, time.UTC)
	const template = "hello-world/polecat"
	cfg := &config.City{
		Agents: []config.Agent{{Name: "polecat", Dir: "hello-world"}},
	}
	sessionInfo := func(id, name string, createdAt time.Time) session.Info {
		return sessiontest.SeedBead(t, beads.Bead{
			ID:        id,
			Status:    "open",
			Type:      sessionBeadType,
			CreatedAt: createdAt,
			Labels:    []string{sessionBeadLabel, "template:" + template},
			Metadata: map[string]string{
				"state":                "awake",
				"state_reason":         "creation_complete",
				"creation_complete_at": createdAt.Format(time.RFC3339),
				"session_name":         name,
				"template":             template,
				"session_origin":       "ephemeral",
				poolManagedMetadataKey: boolMetadata(true),
			},
		})
	}
	oldInfo := sessionInfo("mc-old", "polecat-old", decisionTime.Add(-time.Hour))
	freshInfo := sessionInfo("mc-fresh", "polecat-fresh", decisionTime.Add(-time.Minute))

	input := buildAwakeInputFromReconciler(
		cfg,
		"",
		[]session.Info{oldInfo, freshInfo},
		map[string]int{template: 1},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		runtime.NewFake(),
		decisionTime,
	)
	if input.SessionBeads[0].PostCreateProtected {
		t.Fatal("old session unexpectedly marked post-create protected")
	}
	if !input.SessionBeads[1].PostCreateProtected {
		t.Fatal("fresh session was not marked post-create protected")
	}

	decisions := ComputeAwakeSet(input)
	assertAsleep(t, decisions, "polecat-old")
	assertAwake(t, decisions, "polecat-fresh")
}

// TestBuildAwakeInputFromReconcilerCanonicalizesLegacyBoundTemplate pins the
// bridge-side identity normalization for adopted legacy-bound session beads.
// A bead persisted under a removed binding ("gascity-packs/gc.implementation-worker")
// must enter the awake engine keyed by the current unbound agent's canonical
// template, so explicit wake, suspension gates, and scale/min-active
// accounting all see the adopted session. Without normalization the raw
// stored template misses every agentsByName lookup and the explicit wake
// request lingers unhonored.
func TestBuildAwakeInputFromReconcilerCanonicalizesLegacyBoundTemplate(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{
		Agents: []config.Agent{{Name: "implementation-worker", Dir: "gascity-packs"}},
	}
	input := buildAwakeInputFromReconciler(
		cfg,
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, beads.Bead{
			ID:     "mc-session-1",
			Status: "open",
			Type:   "session",
			Metadata: map[string]string{
				"state":        "stopped",
				"session_name": "gc__implementation-worker-mc-1",
				"template":     "gascity-packs/gc.implementation-worker",
				"wake_request": "explicit",
			},
		})},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
	)

	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	if got := input.SessionBeads[0].Template; got != "gascity-packs/implementation-worker" {
		t.Fatalf("Template = %q, want canonical current template", got)
	}
	if !input.SessionBeads[0].ExplicitWake {
		t.Fatal("ExplicitWake = false, want true for wake_request=explicit")
	}

	decisions := ComputeAwakeSet(input)
	got := decisions["gc__implementation-worker-mc-1"]
	if !got.ShouldWake || got.Reason != "explicit-wake" {
		t.Fatalf("decision = %+v, want explicit-wake for adopted legacy-bound bead", got)
	}
}

// TestBuildAwakeInputFromReconcilerKeepsUnresolvableTemplateRaw guards the
// conservative half of the bridge normalization: a stored template that does
// not resolve to any configured agent must pass through unchanged rather
// than being rewritten or dropped.
func TestBuildAwakeInputFromReconcilerKeepsUnresolvableTemplateRaw(t *testing.T) {
	now := time.Now().UTC()
	input := buildAwakeInputFromReconciler(
		&config.City{Agents: []config.Agent{{Name: "other", Dir: "rig"}}},
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, beads.Bead{
			ID:     "mc-session-1",
			Status: "open",
			Type:   "session",
			Metadata: map[string]string{
				"state":        "stopped",
				"session_name": "s-orphan",
				"template":     "removed-rig/gone-worker",
			},
		})},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
	)

	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	if got := input.SessionBeads[0].Template; got != "removed-rig/gone-worker" {
		t.Fatalf("Template = %q, want raw stored template preserved", got)
	}
}

func TestBuildAwakeInputFromReconcilerCarriesResetPendingMetadata(t *testing.T) {
	now := time.Now().UTC()
	input := buildAwakeInputFromReconciler(
		&config.City{},
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, beads.Bead{
			ID:     "mc-session-1",
			Status: "open",
			Type:   "session",
			Metadata: map[string]string{
				"state":                      "stopped",
				"session_name":               "s-reset-target",
				"template":                   "build-agent",
				"restart_requested":          "true",
				"continuation_reset_pending": "true",
				session.ResetCommittedAtKey:  now.Format(time.RFC3339),
			},
		})},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
	)

	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	got := input.SessionBeads[0]
	if !got.RestartRequested {
		t.Fatalf("RestartRequested = false, want true")
	}
	if !got.ContinuationResetPending {
		t.Fatalf("ContinuationResetPending = false, want true")
	}
}

func TestBuildAwakeInputFromReconcilerCarriesDrainedResetPendingCombination(t *testing.T) {
	now := time.Now().UTC()
	metadata := func(withMarker bool) map[string]string {
		m := map[string]string{
			"state":                      "drained",
			"session_name":               "s-drained-reset",
			"template":                   "build-agent",
			"continuation_reset_pending": "true",
		}
		if withMarker {
			m[session.ResetCommittedAtKey] = now.Format(time.RFC3339)
		}
		return m
	}

	// A stalled reset (marker committed, start never happened) followed by a
	// drain-ack leaves drained + pending + marker. The bridge must surface
	// that combination, or the Drained guard on the reset-pending awake arm
	// can never observe the state it exists for.
	input := buildAwakeInputFromReconciler(
		&config.City{},
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, beads.Bead{
			ID:       "mc-session-1",
			Status:   "open",
			Type:     "session",
			Metadata: metadata(true),
		})},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
	)
	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	got := input.SessionBeads[0]
	if !got.Drained {
		t.Fatalf("Drained = false, want true")
	}
	if !got.ContinuationResetPending {
		t.Fatalf("ContinuationResetPending = false, want true")
	}

	// A drain-ack alone stamps continuation_reset_pending without
	// reset_committed_at; the bridge deliberately does not surface that
	// shape as reset-pending.
	input = buildAwakeInputFromReconciler(
		&config.City{},
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, beads.Bead{
			ID:       "mc-session-2",
			Status:   "open",
			Type:     "session",
			Metadata: metadata(false),
		})},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
	)
	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	got = input.SessionBeads[0]
	if !got.Drained {
		t.Fatalf("Drained = false, want true")
	}
	if got.ContinuationResetPending {
		t.Fatalf("ContinuationResetPending = true for drain-ack-only metadata, want false")
	}
}

func TestBuildAwakeInputFromReconcilerPopulatesPendingInteractions(t *testing.T) {
	now := time.Now().UTC()
	sp := runtime.NewFake()
	sp.SetPendingInteraction("s-worker", &runtime.PendingInteraction{
		RequestID: "req-1",
		Kind:      "question",
		Prompt:    "approve?",
	})
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "s-worker",
			"template":     "worker",
		},
	}

	input := buildAwakeInputFromReconciler(
		&config.City{Agents: []config.Agent{{Name: "worker"}}},
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		[]wakeTarget{{info: sessiontest.SeedBead(t, sessionBead), alive: true}},
		sp,
		now,
	)

	if !input.PendingSessions["s-worker"] {
		t.Fatalf("PendingSessions[s-worker] = false, want true")
	}
	decisions := ComputeAwakeSet(input)
	got := decisions["s-worker"]
	if !got.ShouldWake || got.Reason != "pending" {
		t.Fatalf("decision = %+v, want pending wake", got)
	}
}

// TestBuildAwakeInputFromReconciler_BlockedAssignedOpenBeadDoesNotKeepSessionAwake
// pins the reconciler readiness fix: a blocked open assigned bead arrives via
// the open-routed orphan-release pass with readyAssignedFlags[i]=false. It must
// NOT keep its owning session awake — neither via assigned-work nor via
// named-demand — so the session can sleep and the existing resume-on-ShouldWake
// path can later re-wake it once its blocker clears (graph-store hang).
func TestBuildAwakeInputFromReconciler_BlockedAssignedOpenBeadDoesNotKeepSessionAwake(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{Agents: []config.Agent{{Name: "gc.run-operator"}}}
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "gc__run-operator-mc-1",
			"template":     "gc.run-operator",
		},
	}
	blockedWork := beads.Bead{
		ID:       "ga-blocked",
		Status:   "open",
		Assignee: "gc__run-operator-mc-1",
		Metadata: map[string]string{"gc.routed_to": "gc.run-operator"},
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"",
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil,
		nil,
		nil,
		nil,
		nil,
		[]beads.Bead{blockedWork},
		[]bool{false}, // readyAssignedFlags: blocked bead is NOT ready
		nil,
		runtime.NewFake(),
		now,
	)

	if len(input.WorkBeads) != 1 {
		t.Fatalf("WorkBeads length = %d, want 1", len(input.WorkBeads))
	}
	if input.WorkBeads[0].Ready {
		t.Fatalf("WorkBeads[0].Ready = true, want false for a blocked open bead")
	}

	decisions := ComputeAwakeSet(input)
	got := decisions["gc__run-operator-mc-1"]
	if got.ShouldWake {
		t.Fatalf("session should sleep for blocked open work; got decision = %+v", got)
	}
}

// TestBuildAwakeInputFromReconciler_ReadyAssignedOpenBeadWakesSession is the
// positive companion: the same open assigned bead admitted via the Ready()/deps
// pass (readyAssignedFlags[i]=true) still wakes/holds its session.
func TestBuildAwakeInputFromReconciler_ReadyAssignedOpenBeadWakesSession(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{Agents: []config.Agent{{Name: "gc.run-operator"}}}
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "gc__run-operator-mc-1",
			"template":     "gc.run-operator",
		},
	}
	readyWork := beads.Bead{
		ID:       "ga-ready",
		Status:   "open",
		Assignee: "gc__run-operator-mc-1",
		Metadata: map[string]string{"gc.routed_to": "gc.run-operator"},
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"",
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil,
		nil,
		nil,
		nil,
		nil,
		[]beads.Bead{readyWork},
		[]bool{true}, // readyAssignedFlags: bead IS ready
		nil,
		runtime.NewFake(),
		now,
	)

	if len(input.WorkBeads) != 1 || !input.WorkBeads[0].Ready {
		t.Fatalf("WorkBeads = %+v, want one bead with Ready=true", input.WorkBeads)
	}

	decisions := ComputeAwakeSet(input)
	got := decisions["gc__run-operator-mc-1"]
	if !got.ShouldWake || got.Reason != "assigned-work" {
		t.Fatalf("ready assigned open bead should wake session; got decision = %+v", got)
	}
}

// TestBuildAwakeInputFromReconciler_InProgressAssignedBeadStillWakes is the
// regression guard: in-progress assigned work keeps its session awake
// regardless of readyAssignedFlags (workBeadHasAwakeDemand returns true for
// in_progress unconditionally).
func TestBuildAwakeInputFromReconciler_InProgressAssignedBeadStillWakes(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{Agents: []config.Agent{{Name: "gc.run-operator"}}}
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "gc__run-operator-mc-1",
			"template":     "gc.run-operator",
		},
	}
	inProgressWork := beads.Bead{
		ID:       "ga-active",
		Status:   "in_progress",
		Assignee: "gc__run-operator-mc-1",
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"",
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil,
		nil,
		nil,
		nil,
		nil,
		[]beads.Bead{inProgressWork},
		nil, // readyAssignedFlags omitted entirely: in_progress must still wake
		nil,
		runtime.NewFake(),
		now,
	)

	decisions := ComputeAwakeSet(input)
	got := decisions["gc__run-operator-mc-1"]
	if !got.ShouldWake || got.Reason != "assigned-work" {
		t.Fatalf("in-progress assigned bead should wake session; got decision = %+v", got)
	}
}

// TestBuildAwakeInputFromReconciler_BlockedInProgressBeadDoesNotWake pins the
// AwakeWorkBead.Blocked population expression, including its nil guard. Blocked
// is derived only for in_progress work — open work's blocker state is already
// folded into Ready — and a nil IsBlocked (what minimum-supported bd v1.0.4
// produces, and what any store that omits the projection produces) must fail
// open to not-blocked. That fail-open default is what makes the wake-side
// narrowing unable to over-suppress: absent an explicit blocked verdict, the
// session keeps waking exactly as it did before.
func TestBuildAwakeInputFromReconciler_BlockedInProgressBeadDoesNotWake(t *testing.T) {
	tests := []struct {
		name        string
		status      string
		isBlocked   *bool
		wantBlocked bool
		wantWake    bool
	}{
		{
			name:        "in_progress with is_blocked=true is blocked and does not wake",
			status:      "in_progress",
			isBlocked:   boolPtr(true),
			wantBlocked: true,
			wantWake:    false,
		},
		{
			name:        "in_progress with nil is_blocked fails open and still wakes",
			status:      "in_progress",
			isBlocked:   nil,
			wantBlocked: false,
			wantWake:    true,
		},
		{
			// Open work routes through Ready, so its blocker state must not be
			// double-counted into Blocked. With readyAssignedFlags omitted the
			// bead is not ready, so it does not wake — via Ready, not Blocked.
			name:        "open with is_blocked=true is not marked blocked",
			status:      "open",
			isBlocked:   boolPtr(true),
			wantBlocked: false,
			wantWake:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Now().UTC()
			cfg := &config.City{Agents: []config.Agent{{Name: "gc.run-operator"}}}
			sessionBead := beads.Bead{
				ID:     "mc-session-1",
				Status: "open",
				Type:   "session",
				Metadata: map[string]string{
					"state":        "active",
					"session_name": "gc__run-operator-mc-1",
					"template":     "gc.run-operator",
				},
			}
			work := beads.Bead{
				ID:        "ga-active",
				Status:    tt.status,
				Assignee:  "gc__run-operator-mc-1",
				IsBlocked: tt.isBlocked,
			}

			input := buildAwakeInputFromReconciler(
				cfg,
				"",
				[]session.Info{sessiontest.SeedBead(t, sessionBead)},
				nil,
				nil,
				nil,
				nil,
				nil,
				[]beads.Bead{work},
				nil, // readyAssignedFlags omitted entirely
				nil,
				runtime.NewFake(),
				now,
			)

			if len(input.WorkBeads) != 1 {
				t.Fatalf("WorkBeads = %+v, want exactly one bead", input.WorkBeads)
			}
			if got := input.WorkBeads[0].Blocked; got != tt.wantBlocked {
				t.Errorf("WorkBeads[0].Blocked = %v, want %v", got, tt.wantBlocked)
			}

			decisions := ComputeAwakeSet(input)
			got := decisions["gc__run-operator-mc-1"]
			if tt.wantWake {
				if !got.ShouldWake || got.Reason != "assigned-work" {
					t.Fatalf("session should wake on assigned-work; got decision = %+v", got)
				}
			} else if got.ShouldWake {
				t.Fatalf("session should stay asleep; got decision = %+v", got)
			}
		})
	}
}

// TestBuildAwakeInputFromReconciler_CrossStoreSameIDReadinessIsStoreScoped pins
// the cross-store readiness fix: AssignedWorkBeads can carry the same bead ID
// from independent city and rig stores. A ready city bead must NOT mark a
// blocked open rig bead with the SAME ID as ready in the awake bridge — that
// store-blind leak (readiness keyed by bead ID alone) reintroduced the
// awake-demand hang. readyAssignedFlagsForBeads resolves readiness by
// (store ref, bead ID), so the blocked rig bead reaches the bridge Ready=false
// and its session sleeps while the ready city bead's session wakes.
func TestBuildAwakeInputFromReconciler_CrossStoreSameIDReadinessIsStoreScoped(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{Agents: []config.Agent{{Name: "gc.run-operator"}}}
	citySession := beads.Bead{
		ID:     "mc-session-city",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "gc__run-operator-city",
			"template":     "gc.run-operator",
		},
	}
	rigSession := beads.Bead{
		ID:     "mc-session-rig",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "active",
			"session_name": "gc__run-operator-rig",
			"template":     "gc.run-operator",
		},
	}
	// Same bead ID lives in two stores: the city copy is genuinely ready, the rig
	// copy is a blocked open bead admitted via the open-routed orphan-release pass.
	const sharedID = "ga-shared"
	cityWork := beads.Bead{
		ID:       sharedID,
		Status:   "open",
		Assignee: "gc__run-operator-city",
		Metadata: map[string]string{"gc.routed_to": "gc.run-operator"},
	}
	rigWork := beads.Bead{
		ID:       sharedID,
		Status:   "open",
		Assignee: "gc__run-operator-rig",
		Metadata: map[string]string{"gc.routed_to": "gc.run-operator"},
	}

	work := []beads.Bead{cityWork, rigWork}
	storeRefs := []string{"", "repo"}
	// Store-scoped readiness verdict: only the city copy (store ref "") is ready.
	readyAssigned := map[storeScopedBeadKey]bool{
		{StoreRef: "", ID: sharedID}: true,
	}
	flags := readyAssignedFlagsForBeads(readyAssigned, work, storeRefs)
	if len(flags) != 2 || !flags[0] || flags[1] {
		t.Fatalf("readyAssignedFlagsForBeads = %#v, want [true false] (city ready, rig blocked despite shared ID)", flags)
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"",
		[]session.Info{sessiontest.SeedBead(t, citySession), sessiontest.SeedBead(t, rigSession)},
		nil,
		nil,
		nil,
		nil,
		nil,
		work,
		flags,
		nil,
		runtime.NewFake(),
		now,
	)

	readyByAssignee := make(map[string]bool, len(input.WorkBeads))
	for _, wb := range input.WorkBeads {
		readyByAssignee[wb.Assignee] = wb.Ready
	}
	if !readyByAssignee["gc__run-operator-city"] {
		t.Fatal("city copy of the shared-ID bead must reach the bridge Ready=true")
	}
	if readyByAssignee["gc__run-operator-rig"] {
		t.Fatal("rig copy of the shared-ID bead must reach the bridge Ready=false (store-scoped readiness)")
	}

	decisions := ComputeAwakeSet(input)
	if got := decisions["gc__run-operator-rig"]; got.ShouldWake {
		t.Fatalf("rig session should sleep for its blocked same-ID bead; got decision = %+v", got)
	}
	if got := decisions["gc__run-operator-city"]; !got.ShouldWake || got.Reason != "assigned-work" {
		t.Fatalf("city session should wake for its ready bead; got decision = %+v", got)
	}
}

func TestAwakeSetToWakeEvalsPreservesDecisionReason(t *testing.T) {
	evals := awakeSetToWakeEvals(
		map[string]AwakeDecision{
			"s-worker": {ShouldWake: true, Reason: "assigned-work"},
		},
		[]AwakeSessionBead{{
			ID:          "mc-session-1",
			SessionName: "s-worker",
		}},
	)

	got := evals["mc-session-1"]
	if got.Reason != "assigned-work" {
		t.Fatalf("Reason = %q, want assigned-work", got.Reason)
	}
	if !containsWakeReason(got.Reasons, WakeWork) {
		t.Fatalf("Reasons = %v, want WakeWork", got.Reasons)
	}
}

func TestAwakeSetToWakeEvalsMapsRoutedDemandToWakeWork(t *testing.T) {
	evals := awakeSetToWakeEvals(
		map[string]AwakeDecision{
			"s-worker": {ShouldWake: true, Reason: "routed-demand"},
		},
		[]AwakeSessionBead{{
			ID:          "mc-session-1",
			SessionName: "s-worker",
		}},
	)

	got := evals["mc-session-1"]
	if got.Reason != "routed-demand" {
		t.Fatalf("Reason = %q, want routed-demand", got.Reason)
	}
	if !containsWakeReason(got.Reasons, WakeWork) {
		t.Fatalf("Reasons = %v, want WakeWork (routed demand is work, not config)", got.Reasons)
	}
	if containsWakeReason(got.Reasons, WakeConfig) {
		t.Fatalf("Reasons = %v, must not fall through to WakeConfig", got.Reasons)
	}
}

func TestAwakeSetToWakeEvalsMapsMinActiveToWakeConfig(t *testing.T) {
	evals := awakeSetToWakeEvals(
		map[string]AwakeDecision{
			"s-worker": {ShouldWake: true, Reason: "min-active"},
		},
		[]AwakeSessionBead{{
			ID:          "mc-session-1",
			SessionName: "s-worker",
		}},
	)

	got := evals["mc-session-1"]
	if got.Reason != "min-active" {
		t.Fatalf("Reason = %q, want min-active", got.Reason)
	}
	if !containsWakeReason(got.Reasons, WakeConfig) {
		t.Fatalf("Reasons = %v, want WakeConfig", got.Reasons)
	}
}

func TestBuildAwakeInputFromReconcilerCarriesNamedSessionDemand(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker"}},
		NamedSessions: []config.NamedSession{
			{Name: "primary", Template: "worker", Mode: "on_demand"},
		},
	}
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":                     "asleep",
			"session_name":              "primary",
			"template":                  "worker",
			"configured_named_identity": "primary",
			"configured_named_mode":     "on_demand",
		},
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		map[string]int{"worker": 1},
		map[string]bool{"primary": true},
		map[string]bool{"routed": true},
		nil,
		map[string]bool{"waiter": true},
		nil,
		nil,
		nil,
		runtime.NewFake(),
		now,
	)

	if !input.NamedSessionDemand["primary"] {
		t.Fatalf("NamedSessionDemand[primary] = false, want true")
	}
	if !input.NamedSessionRoutedDemand["routed"] {
		t.Fatal("NamedSessionRoutedDemand[routed] = false, want true")
	}
	if !input.ReadyWaitSet["waiter"] {
		t.Fatal("ReadyWaitSet[waiter] = false, want true")
	}
	decisions := ComputeAwakeSet(input)
	got := decisions["primary"]
	if !got.ShouldWake || got.Reason != "named-demand" {
		t.Fatalf("decision = %+v, want named-demand wake", got)
	}
}

func TestBuildAwakeInputFromReconciler_RigNamedWorkQueryDemandWakesCanonicalSession(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{
		ResolvedWorkspaceName: "gc-test",
		Agents: []config.Agent{
			{Name: "worker", Scope: "rig", WorkQuery: "echo 1"},
		},
		NamedSessions: []config.NamedSession{
			{Name: "refinery", Template: "worker", Mode: "on_demand", Scope: "rig", Dir: "rig-a"},
		},
	}
	identity := "rig-a/refinery"
	runtimeName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, identity)
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"configured_named_session":  "true",
			"state":                     "asleep",
			"session_name":              runtimeName,
			"template":                  "rig-a/worker",
			"configured_named_identity": identity,
			"configured_named_mode":     "on_demand",
		},
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil,
		nil,
		nil,
		map[string]bool{"rig-a/worker": true},
		nil,
		nil,
		nil,
		nil,
		runtime.NewFake(),
		now,
	)

	decisions := ComputeAwakeSet(input)
	got, ok := decisions[runtimeName]
	if !ok {
		t.Fatal("decision for rig named session missing from awake set")
	}
	if !got.ShouldWake {
		t.Fatalf("decision = %+v, want wake", got)
	}
	if got.Reason != "work-query" {
		t.Fatalf("Reason = %q, want work-query", got.Reason)
	}
}

// TestBuildAwakeInputFromReconciler_RigNamedSessionExplicitWakeResolvesDirlessRigAgent
// pins an explicit wake on a rig's named session backed by a scope="rig"
// agent with no dir: the bead template is rig-qualified ("rig-a/worker")
// while the agent's qualified name is bare ("worker"), and the wake must
// still start the session.
func TestBuildAwakeInputFromReconciler_RigNamedSessionExplicitWakeResolvesDirlessRigAgent(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{
		ResolvedWorkspaceName: "gc-test",
		Rigs:                  []config.Rig{{Name: "rig-a"}},
		Agents:                []config.Agent{{Name: "worker", Scope: "rig"}},
		NamedSessions: []config.NamedSession{
			{Template: "worker", Mode: "on_demand", Scope: "rig", Dir: "rig-a"},
		},
	}
	identity := "rig-a/worker"
	runtimeName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, identity)
	sessionBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"configured_named_session":  "true",
			"state":                     "asleep",
			"session_name":              runtimeName,
			"template":                  "rig-a/worker",
			"configured_named_identity": identity,
			"configured_named_mode":     "on_demand",
			"wake_request":              "explicit",
		},
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		runtime.NewFake(),
		now,
	)

	decisions := ComputeAwakeSet(input)
	got, ok := decisions[runtimeName]
	if !ok {
		t.Fatal("decision for rig named session missing from awake set")
	}
	if !got.ShouldWake {
		t.Fatalf("decision = %+v, want wake", got)
	}
	if got.Reason != "explicit-wake" {
		t.Fatalf("Reason = %q, want explicit-wake", got.Reason)
	}
}

// TestRigQualifiedExplicitWakeVerdictAgreesWithAwakeSet pins the wake
// verdict `gc session wake` and the API wake give (WakeStartRefusal) to the
// controller's decision on the wake they record (the awake set, built as the
// reconciler builds it), for an asleep named session of rig "rig-a" with a
// pending explicit wake. Both resolve the row's template the way the session
// was built (findSessionAgentByTemplate), so a scope="rig" agent with no dir
// backs "rig-a/worker" through its rig-stamped copy and its rig's suspension
// holds the session; both refuse a template whose rig is not configured; and
// a rig-bound agent of the same base name neither hides the generic agent
// nor stands in for another rig's session.
// Kills an awake set that resolved the template by base name: it woke the
// session on a suspended rig (the verdict refuses, so the legacy controller
// retried a refused start every tick), and left it asleep beside a same-named
// rig-bound agent (the verdict says it starts, so the wake stranded silently).
func TestRigQualifiedExplicitWakeVerdictAgreesWithAwakeSet(t *testing.T) {
	generic := config.Agent{Name: "worker", Scope: "rig"}
	suspendedGeneric := config.Agent{Name: "worker", Scope: "rig", Suspended: true}
	bound := config.Agent{Name: "worker", Dir: "rig-a"}
	liveRig := config.Rig{Name: "rig-a"}
	suspendedRig := config.Rig{Name: "rig-a", SuspendedOnStart: true}
	for _, tc := range []struct {
		name     string
		agents   []config.Agent
		rigs     []config.Rig
		template string
		wake     bool
	}{
		{name: "rig-bound agent on a live rig", agents: []config.Agent{bound}, rigs: []config.Rig{liveRig}, template: "rig-a/worker", wake: true},
		{name: "rig-bound agent on a suspended rig", agents: []config.Agent{bound}, rigs: []config.Rig{suspendedRig}, template: "rig-a/worker"},
		{name: "dirless rig agent on a live rig", agents: []config.Agent{generic}, rigs: []config.Rig{liveRig}, template: "rig-a/worker", wake: true},
		{name: "dirless rig agent on a suspended rig", agents: []config.Agent{generic}, rigs: []config.Rig{suspendedRig}, template: "rig-a/worker"},
		{name: "suspended dirless rig agent", agents: []config.Agent{suspendedGeneric}, rigs: []config.Rig{liveRig}, template: "rig-a/worker"},
		{
			name:   "dirless rig agent beside a rig-bound agent of the same name",
			agents: []config.Agent{generic, {Name: "worker", Dir: "rig-b"}}, rigs: []config.Rig{liveRig, {Name: "rig-b"}},
			template: "rig-a/worker", wake: true,
		},
		{name: "dirless rig agent under a rig that is not configured", agents: []config.Agent{generic}, rigs: []config.Rig{liveRig}, template: "r9/worker"},
		{
			name:   "only rig-bound agents of the name, under a third rig",
			agents: []config.Agent{bound, {Name: "worker", Dir: "rig-b"}}, rigs: []config.Rig{liveRig, {Name: "rig-b"}, {Name: "rig-c"}},
			template: "rig-c/worker",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			cfg := &config.City{
				ResolvedWorkspaceName: "gc-test",
				Rigs:                  tc.rigs,
				Agents:                tc.agents,
				NamedSessions:         []config.NamedSession{{Template: "worker", Mode: "on_demand", Scope: "rig", Dir: "rig-a"}},
			}
			name := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, tc.template)
			info := sessiontest.SeedBead(t, beads.Bead{
				ID:     "mc-session-1",
				Status: "open",
				Type:   "session",
				Metadata: map[string]string{
					"configured_named_session":  "true",
					"state":                     "asleep",
					"session_name":              name,
					"template":                  tc.template,
					"configured_named_identity": tc.template,
					"configured_named_mode":     "on_demand",
					"wake_request":              "explicit",
				},
			})

			cs := &controllerState{cityPath: cityPath, cfg: cfg, cityBeadStore: beads.NewMemStore(), sp: runtime.NewFake()}
			refusal, _ := cs.WakeStartRefusal(info)
			if willStart := refusal == ""; willStart != tc.wake {
				t.Errorf("wake verdict: refusal %q, want will-start %t", refusal, tc.wake)
			}

			input := buildAwakeInputFromReconciler(cfg, cityPath, []session.Info{info},
				nil, nil, nil, nil, nil, nil, nil, nil, runtime.NewFake(), time.Now().UTC())
			got := ComputeAwakeSet(input)[name]
			if woke := got.ShouldWake && got.Reason == "explicit-wake"; woke != tc.wake {
				t.Errorf("awake decision = %+v, want an explicit-wake wake %t", got, tc.wake)
			}
		})
	}
}

// TestBuildAwakeInputFromReconcilerNamedAlwaysPostChurnRewakes pins the
// contract for a mode=always named session that was put to sleep after churn:
// if named-session metadata survives, the next awake-set pass must re-wake it.
func TestBuildAwakeInputFromReconcilerNamedAlwaysPostChurnRewakes(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker"}},
		NamedSessions: []config.NamedSession{
			{Name: "worker", Template: "worker", Mode: "always"},
		},
	}
	postChurnBead := beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":                      "asleep",
			"sleep_reason":               "",
			"state_reason":               "creation_complete",
			"last_woke_at":               "",
			"wake_attempts":              "0",
			"churn_count":                "1",
			"session_key":                "",
			"continuation_reset_pending": "",
			"pending_create_claim":       "",
			"pin_awake":                  "",
			"session_name":               "worker",
			"template":                   "worker",
			"configured_named_identity":  "worker",
			"configured_named_mode":      "always",
		},
	}

	input := buildAwakeInputFromReconciler(
		cfg,
		"", // cityPath: empty exercises zero suspension state
		[]session.Info{sessiontest.SeedBead(t, postChurnBead)},
		nil, nil, nil, nil, nil, nil, nil, nil,
		runtime.NewFake(),
		now,
	)

	if len(input.SessionBeads) != 1 {
		t.Fatalf("SessionBeads length = %d, want 1", len(input.SessionBeads))
	}
	bead := input.SessionBeads[0]
	if bead.NamedIdentity != "worker" {
		t.Errorf("projected NamedIdentity = %q, want worker (configured_named_identity should survive churn)", bead.NamedIdentity)
	}
	if bead.State != "asleep" {
		t.Errorf("projected State = %q, want asleep", bead.State)
	}

	decisions := ComputeAwakeSet(input)
	got, ok := decisions["worker"]
	if !ok {
		t.Fatal("decision for 'worker' missing from awake set")
	}
	if !got.ShouldWake {
		t.Fatalf("post-churn named-always session should wake; got decision = %+v", got)
	}
	if got.Reason != "named-always" {
		t.Errorf("wake reason = %q, want named-always", got.Reason)
	}
}

func pendingProbeAwakeBead() beads.Bead {
	return beads.Bead{
		ID:     "mc-session-1",
		Status: "open",
		Type:   "session",
		Metadata: map[string]string{
			"state":        "asleep",
			"session_name": "s-worker",
			"template":     "worker",
		},
	}
}

// Only a live runtime can raise an interaction. Probing a dead target lets an
// outage (a failing probe reads as "unknown", which counts as pending) turn an
// asleep session into a wake candidate.
func TestAwakeInputSkipsPendingProbeForNonAliveTargets(t *testing.T) {
	sp := runtime.NewFake()
	sp.PendingErrors["s-worker"] = fmt.Errorf("capture-pane timed out: %w", runtime.ErrRuntimeUnavailable)
	sessionBead := pendingProbeAwakeBead()

	input, observationErrors := buildAwakeInputFromReconcilerWithObservationErrors(
		&config.City{Agents: []config.Agent{{Name: "worker"}}},
		"",
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil, nil, nil, nil, nil, nil, nil,
		[]wakeTarget{{info: sessiontest.SeedBead(t, sessionBead), alive: false}},
		sp,
		time.Now().UTC(),
	)

	if input.PendingSessions["s-worker"] {
		t.Fatal("PendingSessions[s-worker] = true for a dead target, want false")
	}
	if err, ok := observationErrors["s-worker"]; ok {
		t.Fatalf("observationErrors[s-worker] = %v for a dead target, want none", err)
	}
	if n := sp.CountCalls("Pending", "s-worker"); n != 0 {
		t.Fatalf("Pending probed %d times for a dead target, want 0", n)
	}
}

// An unknown pending answer on a live target marks the session pending and
// records an observation error, so its lifecycle is deferred this tick.
func TestAwakeInputDefersLifecycleOnPendingUnknown(t *testing.T) {
	sp := runtime.NewFake()
	sp.PendingErrors["s-worker"] = errors.New("capture-pane: fork failed")
	sessionBead := pendingProbeAwakeBead()
	sessionBead.Metadata["state"] = "active"

	input, observationErrors := buildAwakeInputFromReconcilerWithObservationErrors(
		&config.City{Agents: []config.Agent{{Name: "worker"}}},
		"",
		[]session.Info{sessiontest.SeedBead(t, sessionBead)},
		nil, nil, nil, nil, nil, nil, nil,
		[]wakeTarget{{info: sessiontest.SeedBead(t, sessionBead), alive: true}},
		sp,
		time.Now().UTC(),
	)

	if !input.PendingSessions["s-worker"] {
		t.Fatal("PendingSessions[s-worker] = false on an unknown pending answer, want true")
	}
	if err := observationErrors["s-worker"]; !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("observationErrors[s-worker] = %v, want an error wrapping ErrRuntimeUnavailable", err)
	}
}

// TestBuildAwakeInputFromReconciler_GateBlockedInProgressWithoutProjectionDoesNotWake
// (ga-k9lrit AC-4): an asleep seat's only work is an in_progress claim that a
// plain blocks edge ties to an open human gate, read from a store that carries
// no is_blocked projection (IsBlocked nil, as on native DoltLite snapshots and
// bd before 1.0.5). The assigned-work read derives the gate from the claim's
// dependencies, so the seat is not desired for assigned work while the person
// decides; once the gate closes it is desired with reason assigned-work. It
// runs over the raw store and over the primed CachingStore a controller reads
// through, whose reconcile keeps no closed row, so the closed gate is a
// backing read.
func TestBuildAwakeInputFromReconciler_GateBlockedInProgressWithoutProjectionDoesNotWake(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%v", cached), func(t *testing.T) {
			mem := beads.NewMemStore()
			claim := mustCreateDrainAckBead(t, mem, beads.Bead{Title: "step waiting on a person", Type: "task", Metadata: routedToWorker()}, "in_progress", "worker-1")
			gate := mustCreateDrainAckBead(t, mem, beads.Bead{Title: "human gate", Type: "gate"}, "", "")
			if err := mem.DepAdd(claim.ID, gate.ID, "blocks"); err != nil {
				t.Fatalf("tying %s to gate %s: %v", claim.ID, gate.ID, err)
			}
			var store beads.Store = mem
			if cached {
				store = cachedWorkStore(t, mem)
			}

			if got := asleepSeatAssignedWorkDecision(t, store); got.ShouldWake || got.HasAssignedWork {
				t.Fatalf("gate-blocked in_progress claim with no projection woke its seat; decision = %+v", got)
			}
			if err := store.Close(gate.ID); err != nil {
				t.Fatalf("closing gate %s: %v", gate.ID, err)
			}
			if got := asleepSeatAssignedWorkDecision(t, store); !got.ShouldWake || got.Reason != "assigned-work" {
				t.Fatalf("closed gate: decision = %+v; want the seat desired with reason assigned-work", got)
			}
		})
	}
}

// asleepSeatAssignedWorkDecision is the awake decision for an asleep worker-1
// seat over one assigned-work read of store, which must not be partial.
func asleepSeatAssignedWorkDecision(t *testing.T, store beads.Store) AwakeDecision {
	t.Helper()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	seat := sessiontest.SeedBead(t, beads.Bead{
		ID: "mc-session-1", Status: "open", Type: "session",
		Metadata: map[string]string{"state": "asleep", "session_name": "worker-1", "template": "worker"},
	})
	work, _, refs, ready, partial := collectAssignedWorkBeadsWithStores("", cfg, store, nil, nil, nil)
	if partial {
		t.Fatal("assigned-work read reported partial")
	}
	input := buildAwakeInputFromReconciler(cfg, "", []session.Info{seat}, nil, nil, nil, nil, nil,
		work, readyAssignedFlagsForBeads(ready, work, refs), nil, runtime.NewFake(), time.Now().UTC())
	return ComputeAwakeSet(input)["worker-1"]
}

// TestCollectAssignedWorkGateDerivationReadsOnlyBlockersItsStoreHolds: the
// assigned-work read's gate derivation answers as bd does for a blocks edge
// whose target the claim's store does not hold (an "external:" ref, a
// cross-prefix or relocated id) and for a pinned blocker: none of them gates
// the claim, so it stays unblocked wake demand, and none fails the read, so
// the pass is not partial. An open gate beside such a target gates the claim
// in either edge order. Kills the derivation failing the whole pass on one
// such edge (every tick retain-only, city-wide), a pinned blocker silencing a
// runnable claim, and an edge-order verdict.
func TestCollectAssignedWorkGateDerivationReadsOnlyBlockersItsStoreHolds(t *testing.T) {
	const capability = "external:other-rig:capability"
	for _, c := range []struct {
		name    string
		targets []string // the claim's blocks edges, in order (residentBlocker)
		gated   bool
	}{
		{name: "external capability ref", targets: []string{capability}},
		{name: "cross-prefix target", targets: []string{"zz-404"}},
		{name: "relocated graph bead", targets: []string{"gcg-relocated-1"}},
		{name: "pinned open blocker", targets: []string{residentPinned}},
		{name: "gate before an external ref", targets: []string{residentOpenGate, capability}, gated: true},
		{name: "gate after an external ref", targets: []string{capability, residentOpenGate}, gated: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			mem := beads.NewMemStore()
			claim := mustCreateDrainAckBead(t, mem, beads.Bead{Title: "started", Type: "task", Metadata: routedToWorker()}, "in_progress", "worker-1")
			for _, target := range c.targets {
				id := residentBlocker(t, mem, target)
				if err := mem.DepAdd(claim.ID, id, "blocks"); err != nil {
					t.Fatalf("tying %s to %s: %v", claim.ID, id, err)
				}
			}

			work, _, _, _, partial := collectAssignedWorkBeadsWithStores("", &config.City{}, mem, nil, nil, nil)
			if partial {
				t.Fatal("assigned-work read reported partial")
			}
			row := assignedWorkRow(t, work, claim.ID)
			if blocked := row.IsBlocked != nil && *row.IsBlocked; blocked != c.gated {
				t.Fatalf("claim %s derived blocked = %v; want %v", claim.ID, blocked, c.gated)
			}
			got := asleepSeatAssignedWorkDecision(t, mem)
			if woke := got.ShouldWake && got.Reason == "assigned-work"; woke == c.gated {
				t.Fatalf("decision = %+v; want the seat woken for assigned work = %v", got, !c.gated)
			}
		})
	}
}

// TestCollectAssignedWorkDerivesEachClaimsGateInItsOwnStore (split city): each
// in_progress claim's gate is read through the leg that read the claim. A
// graph step the class binding holds, tied there to an open gate, is blocked.
// A work-store claim whose blocks edge names that gate, a bead only the
// binding holds, is not: its own store does not hold the target, which bd
// never blocks on either, so the claim stays unblocked and the pass is not
// partial. Kills a derivation that reads every row through one store, and one
// that fails the pass on a target its row's store does not hold.
func TestCollectAssignedWorkDerivesEachClaimsGateInItsOwnStore(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}}
	binding := newClaimRouteClassStore(t)
	work := beads.NewMemStore()
	registerWorkShapeWith(t, cityPath, "split", binding, work)

	graphMeta := map[string]string{"gc.root_bead_id": "gcg-root", "gc.routed_to": "kill-town/worker"}
	gate := mustCreateDrainAckBead(t, binding, beads.Bead{Title: "human gate", Type: "gate", Metadata: graphMeta}, "", "")
	step := mustCreateDrainAckBead(t, binding, beads.Bead{Title: "graph step", Type: "task", Metadata: graphMeta}, "in_progress", "kill-town/worker-1")
	if err := binding.DepAdd(step.ID, gate.ID, "blocks"); err != nil {
		t.Fatalf("tying %s to gate %s: %v", step.ID, gate.ID, err)
	}
	claim := mustCreateDrainAckBead(t, work, beads.Bead{Title: "work claim", Type: "task", Metadata: routedToWorker()}, "in_progress", "kill-town/worker-1")
	if err := work.DepAdd(claim.ID, gate.ID, "blocks"); err != nil {
		t.Fatalf("tying %s to %s: %v", claim.ID, gate.ID, err)
	}

	rows, _, _, _, partial := collectAssignedWorkBeadsWithStores(cityPath, cfg, work, nil, nil, nil)
	if partial {
		t.Fatal("assigned-work read reported partial")
	}
	if got := assignedWorkRow(t, rows, step.ID); got.IsBlocked == nil || !*got.IsBlocked {
		t.Fatalf("graph step %s IsBlocked = %v; want it derived blocked by its gate in the binding", step.ID, got.IsBlocked)
	}
	if got := assignedWorkRow(t, rows, claim.ID); got.IsBlocked != nil {
		t.Fatalf("work claim %s IsBlocked = %v; want it left unset: its store does not hold %s", claim.ID, *got.IsBlocked, gate.ID)
	}
}

// assignedWorkRow is the row of work with id.
func assignedWorkRow(t *testing.T, work []beads.Bead, id string) beads.Bead {
	t.Helper()
	for _, b := range work {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("%s missing from the assigned-work read %+v", id, work)
	return beads.Bead{}
}

// gateReadFailingStore is a store whose dependency reads fail.
type gateReadFailingStore struct{ beads.Store }

func (gateReadFailingStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, errors.New("dependency read unavailable")
}

// TestCollectAssignedWorkGateCheckReadFailureIsPartial (ga-k9lrit AC-4): the
// assigned-work read cannot read an in_progress claim's dependencies, so it
// cannot tell whether a gate parks it. The claim stays unblocked wake demand,
// as before, and the pass is partial so nothing downstream parks on it.
func TestCollectAssignedWorkGateCheckReadFailureIsPartial(t *testing.T) {
	mem := beads.NewMemStore()
	claim := mustCreateDrainAckBead(t, mem, beads.Bead{Title: "started", Type: "task", Metadata: routedToWorker()}, "in_progress", "worker-1")
	work, _, _, _, partial := collectAssignedWorkBeadsWithStores("", &config.City{}, gateReadFailingStore{Store: mem}, nil, nil, nil)
	if !partial {
		t.Fatal("a failed blocker read must mark the assigned-work pass partial")
	}
	for _, b := range work {
		if b.ID == claim.ID {
			if b.IsBlocked != nil {
				t.Fatalf("claim %s IsBlocked = %v after a failed blocker read; want it left unset (unblocked)", b.ID, *b.IsBlocked)
			}
			return
		}
	}
	t.Fatalf("claim %s missing from the assigned-work read %+v", claim.ID, work)
}
