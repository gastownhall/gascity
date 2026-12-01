package main

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// TestReconcileSessionBeads_DrainAckNoWorkFreesSlotAndReallocates is the
// end-to-end regression guard for gastownhall/gascity#2520 ("pool over-counts
// supply when session drain-acks with no work and bead stays active").
//
// Scenario (min_active=0, max>=2 pool; two routed-ready beads; two sessions
// race to claim one): the winner takes bead-1 (in_progress), the loser gets
// "already claimed" and calls `gc runtime drain-ack` with NO work attached.
// The report claimed the loser's session bead lingers in state=active, the
// pool counts it as an occupied supply slot, and the next still-ready bead is
// never served until an operator runs `gc session close`.
//
// The maintainer classified #2520 as test-hardening: current main already
// behaves correctly (the drain-ack lands the loser in a terminal drained state,
// and a drained pool bead is excluded from the running-session supply count so
// the still-ready work is still served), but the full "no-work pool drain-ack
// PLUS replacement-allocation" path had no end-to-end coverage. Existing tests
// stop at the state transition or the pool-bead close; none then re-drives the
// supply probe to prove the drained loser is excluded AND a replacement slot is
// desired for the still-ready queue bead. This test locks in both halves.
//
// The second sub-test is the load-bearing regression assertion: it fails RED on
// the pre-#3419 revision (where poolSessionIsLive did not exclude drained pool
// beads, so a phantom drained bead counted toward runningSessions, forced
// isCold=false, suppressed the cold-wake probe, and stranded the ready bead —
// exactly #2520's over-count symptom) and passes on current main.
func TestReconcileSessionBeads_DrainAckNoWorkFreesSlotAndReallocates(t *testing.T) {
	// Part 1 — the real reconciler drains a no-work drain-acking loser to a
	// terminal state (it does NOT linger in state=active), which is the
	// precondition the #2520 report says was violated.
	t.Run("reconciler_drains_no_work_loser_to_terminal", func(t *testing.T) {
		now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
		cityDir := t.TempDir()
		writeCityTOML(t, cityDir, "trace-town", "worker")

		cfg := &config.City{
			Workspace: config.Workspace{Name: "trace-town"},
			Session:   config.SessionConfig{Provider: "fake"},
			Agents: []config.Agent{{
				Name:              "worker",
				Dir:               "repo",
				StartCommand:      "true",
				MinActiveSessions: intPtr(0),
				MaxActiveSessions: intPtr(2),
			}},
		}
		store := beads.NewMemStore()
		sp := runtime.NewFake()

		// Two routed-ready beads. bead-1 goes in_progress under the winner;
		// bead-2 stays ready in the queue.
		beadOne := createRoutedReadyBeadForReplacement(t, store, "repo/worker", "queued work 1")
		createRoutedReadyBeadForReplacement(t, store, "repo/worker", "queued work 2")

		// Winner: slot 1, active, holds bead-1 in_progress.
		winner := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 1)
		setPoolSessionActive(t, store, winner.ID)
		if err := sp.Start(context.Background(), winner.Metadata["session_name"], runtime.Config{}); err != nil {
			t.Fatalf("start winner runtime: %v", err)
		}
		statusInProgress := "in_progress"
		winnerAssignee := winner.ID
		if err := store.Update(beadOne.ID, beads.UpdateOpts{Status: &statusInProgress, Assignee: &winnerAssignee}); err != nil {
			t.Fatalf("assign bead-1 to winner: %v", err)
		}

		// Loser: slot 2, active, NO assigned work, agent-set drain-ack (the
		// #1425 stranded event never fires because hasAssignedWork=false).
		loser := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 2)
		setPoolSessionActive(t, store, loser.ID)
		loser, err := store.Get(loser.ID)
		if err != nil {
			t.Fatalf("reload loser: %v", err)
		}
		loserName := loser.Metadata["session_name"]
		if err := sp.Start(context.Background(), loserName, runtime.Config{}); err != nil {
			t.Fatalf("start loser runtime: %v", err)
		}
		dops := newFakeDrainOps()
		if err := dops.setDrainAck(loserName); err != nil {
			t.Fatalf("setDrainAck(loser): %v", err)
		}

		ds := buildDesiredState("trace-town", cityDir, now, cfg, sp, store, io.Discard)
		dt := newDrainTracker()
		clk := &clock.Fake{Time: now}

		// Tick 1: alive + agent-sourced drain-ack -> mark stop-pending and queue
		// the async provider stop.
		reconcileSessionBeadsAtPath(
			context.Background(), t.TempDir(), []beads.Bead{loser}, ds.State, map[string]bool{"repo/worker": true},
			cfg, sp, store, dops, nil, nil, nil, dt, ds.PoolDesiredCounts, false, nil, "trace-town",
			nil, clk, events.Discard, 0, 0, io.Discard, io.Discard,
		)
		waitForProviderStopped(t, sp, loserName)

		reloaded, err := store.Get(loser.ID)
		if err != nil {
			t.Fatalf("reload loser after tick 1: %v", err)
		}

		// Tick 2: runtime is gone -> finalize the stop-pending session to a
		// terminal drained state (pool-managed + no work -> close the bead).
		reconcileSessionBeadsAtPath(
			context.Background(), t.TempDir(), []beads.Bead{reloaded}, ds.State, map[string]bool{"repo/worker": true},
			cfg, sp, store, dops, nil, nil, nil, dt, ds.PoolDesiredCounts, false, nil, "trace-town",
			nil, clk, events.Discard, 0, 0, io.Discard, io.Discard,
		)

		got, err := store.Get(loser.ID)
		if err != nil {
			t.Fatalf("reload loser after tick 2: %v", err)
		}
		// #2520's precondition for the over-count is the loser lingering as a
		// live session. Assert it did NOT: it reached a terminal drained state.
		if got.Metadata["state"] == "active" && got.Status != "closed" {
			t.Fatalf("no-work drain-acked loser lingered as a live supply slot: state=%q status=%q metadata=%v",
				got.Metadata["state"], got.Status, got.Metadata)
		}
		if got.Metadata["state"] != "drained" {
			t.Fatalf("loser state = %q, want drained", got.Metadata["state"])
		}
		if poolSessionIsLiveInfo(sessiontest.SeedBead(t, got)) {
			t.Fatalf("drained loser still reports poolSessionIsLiveInfo=true; it would over-count supply: metadata=%v", got.Metadata)
		}
	})

	// Part 2 — replacement-allocation. A drained phantom pool session (the exact
	// terminal state Part 1 produces, but left open in the store as the report
	// describes it "lingering") must be excluded from the running-session supply
	// count, so a min=0 pool with still-ready cross-store work is NOT treated as
	// warm: its cold-wake probe fires and desires a replacement slot to serve the
	// stranded bead.
	//
	// This is the RED assertion: on the pre-#3419 revision the drained phantom
	// counts toward runningSessions -> isCold=false -> cold-wake probe suppressed
	// -> demand 0 and no desired slot (the ready bead is stranded). On current
	// main the phantom is excluded -> isCold=true -> demand 1 and one desired
	// slot. The parallel "active" sub-case is the control: a genuinely-live
	// session MUST still suppress the probe.
	t.Run("drained_phantom_excluded_from_supply_reallocates", func(t *testing.T) {
		cases := []struct {
			name          string
			meta          map[string]string
			wantDemand    int
			wantSlots     int
			wantStillLive bool
		}{
			{
				name:       "drained_phantom_frees_slot",
				meta:       map[string]string{"state": "drained"},
				wantDemand: 1, wantSlots: 1, wantStillLive: false,
			},
			{
				name:       "asleep_idle_phantom_frees_slot",
				meta:       map[string]string{"state": "asleep", "sleep_reason": "idle"},
				wantDemand: 1, wantSlots: 1, wantStillLive: false,
			},
			{
				name:       "active_session_still_suppresses_probe",
				meta:       map[string]string{"state": "active"},
				wantDemand: 0, wantSlots: 0, wantStillLive: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmpDir := t.TempDir()
				rigPath := tmpDir + "/rigs/rig-A"
				if err := os.MkdirAll(rigPath, 0o755); err != nil {
					t.Fatalf("mkdir rig path: %v", err)
				}
				maxSess := 5
				minSess := 0
				cfg := &config.City{
					Agents: []config.Agent{{
						Name:              "worker",
						MaxActiveSessions: &maxSess,
						MinActiveSessions: &minSess,
						ScaleCheck:        "printf 0", // custom check reports 0; only a cold-wake probe can raise demand
						Dir:               "rig-A",
						Provider:          "mock",
					}},
					Rigs:      []config.Rig{{Name: "rig-A", Path: rigPath}},
					Providers: map[string]config.ProviderSpec{"mock": {Command: "true"}},
				}
				cityStore := beads.NewMemStore()
				rigStore := beads.NewMemStore()
				rigStores := map[string]beads.Store{"rig-A": rigStore}
				qualifiedName := "rig-A/worker"

				meta := map[string]string{
					"template":     qualifiedName,
					"session_name": "worker-1",
					"pool_slot":    "1",
				}
				for k, v := range tc.meta {
					meta[k] = v
				}
				phantom, err := rigStore.Create(beads.Bead{
					ID: "session-loser", Status: "open", Type: sessionBeadType, Metadata: meta,
				})
				if err != nil {
					t.Fatalf("create phantom pool session: %v", err)
				}
				if live := poolSessionIsLiveInfo(sessiontest.SeedBead(t, phantom)); live != tc.wantStillLive {
					t.Fatalf("poolSessionIsLiveInfo(%s phantom) = %v, want %v", tc.name, live, tc.wantStillLive)
				}

				// Still-ready routed bead delivered cross-store to the city store
				// (the sleeping rig pool's own-store probe cannot see it, so only a
				// cold-wake probe over all stores serves it).
				if _, err := cityStore.Create(beads.Bead{
					ID: "bead-ready", Status: "open", Type: "task",
					Metadata: map[string]string{"gc.routed_to": qualifiedName},
				}); err != nil {
					t.Fatalf("create still-ready routed bead: %v", err)
				}

				result := buildDesiredStateWithSessionBeads(
					"test-city", tmpDir, time.Now(), cfg, &localMockProvider{},
					cityStore, rigStores, &sessionBeadSnapshot{}, nil, os.Stderr,
				)
				if demand := result.ScaleCheckCounts[qualifiedName]; demand != tc.wantDemand {
					t.Fatalf("ScaleCheckCounts[%s] = %d, want %d (drained/asleep phantom must not over-count supply; #2520)",
						qualifiedName, demand, tc.wantDemand)
				}
				workerSlots := 0
				for _, tp := range result.State {
					if tp.TemplateName == qualifiedName {
						workerSlots++
					}
				}
				if workerSlots != tc.wantSlots {
					t.Fatalf("desired %s slots = %d, want %d (replacement slot for the still-ready bead)",
						qualifiedName, workerSlots, tc.wantSlots)
				}
			})
		}
	})
}

// TestReusablePoolSessionInfo_DrainAckStopPendingNotReusable is the regression
// guard for the drain-ack + min_sessions=1 replacement bug.
//
// A pool session in state=draining (set by drain-ack-stop-pending) must NOT be
// returned as reusable. Without this exclusion, the min-floor fires (draining
// doesn't consume demand via poolSessionConsumesNewDemandInfo), but
// selectOrPlanPoolSessionBead maps the draining bead as the desired slot via
// reusablePoolSessionInfos, so no replacement session is started until the
// draining bead is eventually closed — requiring another reload or several more
// patrol ticks.
func TestReusablePoolSessionInfo_DrainAckStopPendingNotReusable(t *testing.T) {
	t.Parallel()

	drainingInfo := session.Info{
		ID:                  "session-draining",
		Template:            "repo/worker",
		SessionNameMetadata: "worker-1",
		PoolManaged:         true,
		PoolSlot:            "1",
		MetadataState:       string(session.StateDraining),
	}

	bp := &agentBuildParams{}
	cfgAgent := &config.Agent{Name: "worker", Dir: "repo"}

	if got := reusablePoolSessionInfo(bp, cfgAgent, "repo/worker", drainingInfo, nil); got {
		t.Fatalf("reusablePoolSessionInfo(state=%q) = true; "+
			"a drain-ack-stop-pending session must not be reusable as the desired slot "+
			"(fixes min_sessions=1 replacement stall, #drain-ack-min1-bug)",
			drainingInfo.MetadataState)
	}
}

// TestReusablePoolSessionInfo_OneShotAsleepFreeableIsReusable is the
// regression guard for the recurring one-shot pool-name-holder outage
// (EDGE-RECEIPT-asleep-holder): a one_shot pool session that finishes its
// bounded unit of work exits, and the generic heal path lands it in
// state=asleep with a freeable reason (idle, idle-timeout, ...) — not a
// crash, not a deliberate hold. Nothing in the reconciler closes that bead
// (the "reconciler closes orphaned asleep beads" comment on the caller is
// aspirational, not implemented), so it sits open forever holding the
// identity's runtime session_name. Because this function excluded EVERY
// asleep session from reuse, selectOrPlanPoolSessionBead fell through to a
// fresh create, which collided with the very name this bead still holds:
// derivePoolSessionName -> errPoolSessionNameUnavailable, and buildDesiredState
// refuses to mint ("pool session name unavailable ... session name already
// exists") on every tick until an operator runs `gc session close` by hand.
//
// A one_shot pool's own freeable-asleep exit must be reusable so the ordinary
// wake path (the same one that already handles this fine for other pool
// states, per the "Woke session" / outcome=success log lines) retires the
// exit and remints the identity — matching the reuse this function already
// grants a closed/swept slot with the pool markers intact.
func TestReusablePoolSessionInfo_OneShotAsleepFreeableIsReusable(t *testing.T) {
	t.Parallel()

	bp := &agentBuildParams{}
	cfgAgent := &config.Agent{Name: "claude-sonnet-one-shot", Dir: "fable-nomad", Lifecycle: config.AgentLifecycleOneShot}
	template := "fable-nomad/claude-sonnet-one-shot"

	asleepFreeable := session.Info{
		ID:                  "session-asleep-freeable",
		Template:            template,
		SessionNameMetadata: "fable-nomad--claude-sonnet-one-shot-1-pool",
		PoolManaged:         true,
		PoolSlot:            "1",
		MetadataState:       "asleep",
		SleepReason:         "idle",
	}
	if got := reusablePoolSessionInfo(bp, cfgAgent, template, asleepFreeable, nil); !got {
		t.Fatalf("reusablePoolSessionInfo(one_shot, asleep, sleep_reason=idle) = false; "+
			"want true — a freeable-asleep one_shot exit must be reusable or it blocks its own "+
			"identity name forever (session %s)", asleepFreeable.ID)
	}

	// Control: a deliberately held asleep one_shot session (e.g. quarantine)
	// must stay excluded — freeable-only, not asleep-blanket.
	asleepHeld := asleepFreeable
	asleepHeld.ID = "session-asleep-quarantine"
	asleepHeld.SleepReason = "quarantine"
	if got := reusablePoolSessionInfo(bp, cfgAgent, template, asleepHeld, nil); got {
		t.Fatalf("reusablePoolSessionInfo(one_shot, asleep, sleep_reason=quarantine) = true; " +
			"want false — a deliberately held sleep must still block reuse")
	}

	// Control: a persistent (non-one_shot) pool keeps today's behavior — an
	// asleep session is never reused, even when freeable, so a genuine crash
	// gets a fresh identity instead of resuming a possibly-corrupt conversation.
	persistentAgent := &config.Agent{Name: "claude-sonnet-one-shot", Dir: "fable-nomad"}
	if got := reusablePoolSessionInfo(bp, persistentAgent, template, asleepFreeable, nil); got {
		t.Fatalf("reusablePoolSessionInfo(persistent, asleep, sleep_reason=idle) = true; " +
			"want false — the freeable-asleep reuse carve-out is scoped to lifecycle=one_shot")
	}
}

// TestReusablePoolSessionInfo_OneShotAsleepFreeableWithOpenAssignedWorkNotReusable
// is the regression guard for the wake-reuse-orphans-work outage: a one_shot
// pool session lands asleep with a freeable reason (idle, ...) per the
// carve-out above, but the identity still has an open/in-progress assigned
// work bead attached from before the exit (the step never finished). The
// ordinary wake path (reusablePoolSessionInfo -> true) "reuses" the identity
// without giving the step a real execution turn: the reconciler logs
// `session lifecycle: op=start ... outcome=success`, then the reused session
// drains and lands `orphaned` ~45-55s later with no work done, and the step
// stays in_progress pinned to the now-dead name — retry control never
// re-attempts it because the step still looks claimed.
//
// A one_shot exit that still holds assigned work is not a clean exit: it must
// fall through to fresh-identity creation (the pre-6f1ee854b behavior for
// this case) instead of being reused. This mirrors the assigned-work
// visibility the caller already provides via bp.assignedWorkBeads (the same
// slice sessionBeadHasAssignedWorkInfo checks a few lines below the asleep
// carve-out), not a bypass around it.
func TestReusablePoolSessionInfo_OneShotAsleepFreeableWithOpenAssignedWorkNotReusable(t *testing.T) {
	t.Parallel()

	cfgAgent := &config.Agent{Name: "claude-sonnet-one-shot", Dir: "fable-nomad", Lifecycle: config.AgentLifecycleOneShot}
	template := "fable-nomad/claude-sonnet-one-shot"

	asleepFreeableWithWork := session.Info{
		ID:                  "session-asleep-freeable-with-work",
		Template:            template,
		SessionNameMetadata: "fable-nomad--claude-sonnet-one-shot-2-pool",
		Alias:               "fable-nomad/claude-sonnet-one-shot-2",
		PoolManaged:         true,
		PoolSlot:            "2",
		MetadataState:       "asleep",
		SleepReason:         "idle",
	}

	bp := &agentBuildParams{
		assignedWorkBeads: []beads.Bead{
			{
				// Claimed work is assigned under the session's actor identity
				// (Alias — GC_ALIAS/BEADS_ACTOR, per session.AssigneeIdentifier),
				// not necessarily the raw runtime SessionNameMetadata.
				ID:       "work-in-progress",
				Status:   "in_progress",
				Assignee: asleepFreeableWithWork.Alias,
			},
		},
	}

	if got := reusablePoolSessionInfo(bp, cfgAgent, template, asleepFreeableWithWork, nil); got {
		t.Fatalf("reusablePoolSessionInfo(one_shot, asleep, sleep_reason=idle, open assigned work) = true; "+
			"want false — an asleep one_shot exit that still holds in-progress assigned work must fall "+
			"through to fresh-identity creation, not be wake-reused (session %s)",
			asleepFreeableWithWork.ID)
	}
}

// restartHandedOffPoolInfoForTest folds the real restart handoff
// (restartHandoff, the clear-key finalize) over an awake persistent pool row,
// so the fixture tracks whatever the handoff writes.
func restartHandedOffPoolInfoForTest(t *testing.T, template string, now time.Time) session.Info {
	t.Helper()
	awake := session.Info{
		ID:                  "session-restart-handoff",
		Template:            template,
		SessionNameMetadata: "fable-nomad--worker-1-pool",
		Alias:               "fable-nomad/worker-1",
		PoolManaged:         true,
		PoolSlot:            "1",
		MetadataState:       "awake",
	}
	handedOff := awake.ApplyPatch(restartHandoff("", true, finalizeFacts{Now: now}))
	if handedOff.MetadataState != "asleep" {
		t.Fatalf("fixture: handoff state = %q, want asleep", handedOff.MetadataState)
	}
	if _, _, ok := resetPendingCommittedAtInfo(handedOff); !ok {
		t.Fatalf("fixture: handoff did not commit a reset (continuation_reset_pending=%q reset_committed_at=%q)",
			handedOff.ContinuationResetPending, handedOff.ResetCommittedAt)
	}
	if handedOff.SleepReason != "" {
		t.Fatalf("fixture: handoff sleep_reason = %q, want empty", handedOff.SleepReason)
	}
	return handedOff
}

// TestReusablePoolSessionInfo_PersistentRestartHandoffIsReusable guards the
// restart outage: restartHandoff stops a persistent pool row and marks it
// asleep with a committed continuation reset and no sleep reason. The row
// still holds the pool's runtime name, so unless reuse takes it back the
// floor's fresh create is refused on that name until the session sweep
// closes the row. The reset-pending wake starts it as a fresh conversation,
// so reusing it resumes nothing.
func TestReusablePoolSessionInfo_PersistentRestartHandoffIsReusable(t *testing.T) {
	t.Parallel()

	template := "fable-nomad/worker"
	persistentAgent := &config.Agent{Name: "worker", Dir: "fable-nomad"}
	handedOff := restartHandedOffPoolInfoForTest(t, template, time.Date(2026, 10, 30, 5, 0, 0, 0, time.UTC))

	if got := reusablePoolSessionInfo(&agentBuildParams{}, persistentAgent, template, handedOff, nil); !got {
		t.Fatalf("reusablePoolSessionInfo(persistent, restart handoff) = false; want true — "+
			"the handed-off row holds the pool's runtime name and must be taken back (session %s)", handedOff.ID)
	}

	// The same handoff under a one_shot pool is reusable too: with no sleep
	// reason it is not freeable, but it is a handoff, not an exit.
	oneShotAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", Lifecycle: config.AgentLifecycleOneShot}
	if got := reusablePoolSessionInfo(&agentBuildParams{}, oneShotAgent, template, handedOff, nil); !got {
		t.Fatalf("reusablePoolSessionInfo(one_shot, restart handoff) = false; want true (session %s)", handedOff.ID)
	}
}

// TestReusablePoolSessionInfo_PersistentAsleepNonHandoffNotReusable keeps the
// restart-handoff carve-out narrow: an asleep persistent pool row that is not
// a committed handoff with no sleep reason since, or a handoff that still
// holds assigned work, stays unreusable.
func TestReusablePoolSessionInfo_PersistentAsleepNonHandoffNotReusable(t *testing.T) {
	t.Parallel()

	template := "fable-nomad/worker"
	persistentAgent := &config.Agent{Name: "worker", Dir: "fable-nomad"}
	oneShotAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", Lifecycle: config.AgentLifecycleOneShot}
	now := time.Date(2026, 10, 30, 5, 0, 0, 0, time.UTC)
	handedOff := restartHandedOffPoolInfoForTest(t, template, now)

	plainAsleep := handedOff
	plainAsleep.ContinuationResetPending = ""
	plainAsleep.ResetCommittedAt = ""

	noCommit := handedOff
	noCommit.ResetCommittedAt = ""

	badCommit := handedOff
	badCommit.ResetCommittedAt = "not-a-time"

	freshWakeDrain := handedOff
	freshWakeDrain.ResetCommittedAt = ""
	freshWakeDrain.SleepReason = "drained"
	freshWakeDrain.SleptAt = now.Add(-time.Minute).Format(time.RFC3339)

	sleptAfter := handedOff
	sleptAfter.SleepReason = "idle"
	sleptAfter.SleptAt = now.Add(time.Minute).Format(time.RFC3339)

	withWork := &agentBuildParams{
		assignedWorkBeads: []beads.Bead{{
			ID:       "work-in-progress",
			Status:   "in_progress",
			Assignee: handedOff.Alias,
		}},
	}
	withSessionNameWork := &agentBuildParams{
		assignedWorkBeads: []beads.Bead{{
			ID:       "work-in-progress",
			Status:   "in_progress",
			Assignee: handedOff.SessionNameMetadata,
		}},
	}

	cases := []struct {
		name  string
		agent *config.Agent
		bp    *agentBuildParams
		info  session.Info
		used  map[string]bool
	}{
		{name: "asleep without reset markers", agent: persistentAgent, bp: &agentBuildParams{}, info: plainAsleep},
		{name: "reset pending without reset_committed_at", agent: persistentAgent, bp: &agentBuildParams{}, info: noCommit},
		{name: "reset pending with non-RFC3339 reset_committed_at", agent: persistentAgent, bp: &agentBuildParams{}, info: badCommit},
		{name: "fresh-wake drain sleep", agent: persistentAgent, bp: &agentBuildParams{}, info: freshWakeDrain},
		{name: "handoff with a sleep reason stamped after", agent: persistentAgent, bp: &agentBuildParams{}, info: sleptAfter},
		{name: "handoff holding assigned work under its alias", agent: persistentAgent, bp: withWork, info: handedOff},
		{name: "handoff holding assigned work under its session name", agent: persistentAgent, bp: withSessionNameWork, info: handedOff},
		{name: "one_shot handoff holding assigned work under its alias", agent: oneShotAgent, bp: withWork, info: handedOff},
		{name: "handoff already used", agent: persistentAgent, bp: &agentBuildParams{}, info: handedOff, used: map[string]bool{handedOff.ID: true}},
	}
	for _, tc := range cases {
		if got := reusablePoolSessionInfo(tc.bp, tc.agent, template, tc.info, tc.used); got {
			t.Errorf("%s: reusablePoolSessionInfo = true; want false", tc.name)
		}
	}
}

func createRoutedReadyBeadForReplacement(t *testing.T, store beads.Store, template, title string) beads.Bead {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:    title,
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": template},
	})
	if err != nil {
		t.Fatalf("create routed ready bead %q: %v", title, err)
	}
	return b
}

func setPoolSessionActive(t *testing.T, store beads.Store, id string) {
	t.Helper()
	for k, v := range map[string]string{
		"state":                     "active",
		"pending_create_claim":      "",
		"pending_create_started_at": "",
	} {
		if err := store.SetMetadata(id, k, v); err != nil {
			t.Fatalf("SetMetadata(%s=%s): %v", k, v, err)
		}
	}
}

// canonicalSingletonParkedInfo is the only session row of a persistent
// canonical singleton pool (max_active_sessions=1, no namepool), parked asleep
// with the given sleep reason.
func canonicalSingletonParkedInfo(template, reason string) session.Info {
	return session.Info{
		ID:                  "session-parked-" + reason,
		Template:            template,
		SessionNameMetadata: "fable-nomad--worker",
		AgentName:           template,
		PoolManaged:         true,
		MetadataState:       "asleep",
		SleepReason:         reason,
		SleptAt:             "2026-11-29T03:00:00Z",
	}
}

// TestReusablePoolSessionInfo_CanonicalSingletonCleanParkIsReusable covers
// gastownhall/gascity#8364: a persistent canonical singleton has one identity,
// and claimFreshPoolSlotInfo counts its parked row as the canonical holder, so
// a cleanly parked row must be reusable, or every request for the pool fails
// closed on that row for as long as it stays open.
func TestReusablePoolSessionInfo_CanonicalSingletonCleanParkIsReusable(t *testing.T) {
	t.Parallel()

	cfgAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}
	template := "fable-nomad/worker"
	for _, reason := range []session.SleepReason{
		session.SleepReasonCityStop,
		session.SleepReasonIdle,
		session.SleepReasonIdleTimeout,
		"", // ordinary sleep: empty reason with slept_at stamped
	} {
		info := canonicalSingletonParkedInfo(template, string(reason))
		if got := reusablePoolSessionInfo(&agentBuildParams{}, cfgAgent, template, info, nil); !got {
			t.Errorf("reusablePoolSessionInfo(canonical singleton, asleep sleep_reason=%q slept_at=%q) = false; want true",
				reason, info.SleptAt)
		}
	}
}

// TestSelectOrPlanPoolSessionBead_CanonicalSingletonParkedRowIsSelected is the
// selection-level face of gastownhall/gascity#8364: with the singleton's
// cleanly parked row the only open row of a complete snapshot, an anonymous
// request selects that row in slot 0 instead of planning a fresh create that
// fails closed on the row as the canonical holder.
func TestSelectOrPlanPoolSessionBead_CanonicalSingletonParkedRowIsSelected(t *testing.T) {
	t.Parallel()

	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}}}
	cfgAgent := &cfg.Agents[0]
	template := cfgAgent.QualifiedName()
	parked := canonicalSingletonParkedInfo(template, string(session.SleepReasonCityStop))
	bp := freshSlotTestParams(cfg, parked)

	got, slot, plan, err := selectOrPlanPoolSessionBead(bp, cfgAgent, template, nil, SessionRequest{}, time.Time{}, map[string]bool{}, map[int]bool{})
	if err != nil {
		t.Fatalf("selectOrPlanPoolSessionBead: %v; want the parked canonical row %s selected", err, parked.ID)
	}
	if got.ID != parked.ID || slot != 0 || plan != nil {
		t.Fatalf("selectOrPlanPoolSessionBead = (%q, slot %d, plan %v); want (%q, slot 0, nil plan)", got.ID, slot, plan, parked.ID)
	}
}

// TestReusablePoolSessionInfo_CanonicalSingletonUncleanParkNotReusable guards
// the edges of the canonical singleton carve-out: only a clean park is
// reused. A killed seat keeps the killed-seat contract (the orphan close
// retires it and keeps its stranded claims), crash-like and capped rows keep
// the persistent close-and-remint policy, deliberate holds keep their slot,
// and the row-state guards that apply to every pool still refuse.
func TestReusablePoolSessionInfo_CanonicalSingletonUncleanParkNotReusable(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 29, 4, 0, 0, 0, time.UTC)
	cfgAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}
	template := "fable-nomad/worker"
	withReason := func(reason session.SleepReason) func(*session.Info) {
		return func(i *session.Info) { i.SleepReason = string(reason) }
	}
	cases := []struct {
		name   string
		mutate func(*session.Info)
		used   bool
	}{
		{name: "killed, kill fence lifted", mutate: withReason(session.SleepReasonKilled)},
		{name: "killed, kill fence pending", mutate: func(i *session.Info) {
			i.SleepReason = string(session.SleepReasonKilled)
			i.StateReason = session.KillPendingReason
			i.SleptAt = now.Add(-time.Minute).Format(time.RFC3339)
		}},
		{name: "runtime-missing", mutate: withReason(session.SleepReasonRuntimeMissing)},
		{name: "provider-terminal-error", mutate: withReason(session.SleepReasonProviderTerminalError)},
		{name: "max-session-age", mutate: withReason(session.SleepReasonMaxSessionAge)},
		{name: "config-drift", mutate: withReason(session.SleepReasonConfigDrift)},
		{name: "failed-create", mutate: withReason(session.SleepReasonFailedCreate)},
		{name: "drained", mutate: withReason(session.SleepReasonDrained)},
		{name: "user-hold", mutate: withReason(session.SleepReasonUserHold)},
		{name: "wait-hold", mutate: withReason(session.SleepReasonWaitHold)},
		{name: "quarantine", mutate: withReason(session.SleepReasonQuarantine)},
		{name: "empty reason without slept_at", mutate: func(i *session.Info) { i.SleepReason, i.SleptAt = "", "" }},
		{name: "city-stop under an operator suspend", mutate: func(i *session.Info) { i.SleepIntent = string(session.SleepReasonUserHold) }},
		{name: "draining", mutate: func(i *session.Info) { i.MetadataState = string(session.StateDraining) }},
		{name: "closed", mutate: func(i *session.Info) { i.Closed = true }},
		{name: "already used", used: true},
		{name: "template mismatch", mutate: func(i *session.Info) { i.Template, i.AgentName = "fable-nomad/other", "fable-nomad/other" }},
		{name: "manual", mutate: func(i *session.Info) { i.SessionOrigin = "manual" }},
		{name: "named", mutate: func(i *session.Info) { i.ConfiguredNamedSession = true }},
	}
	for _, tc := range cases {
		info := canonicalSingletonParkedInfo(template, string(session.SleepReasonCityStop))
		if tc.mutate != nil {
			tc.mutate(&info)
		}
		var used map[string]bool
		if tc.used {
			used = map[string]bool{info.ID: true}
		}
		bp := &agentBuildParams{decisionTime: now}
		if got := reusablePoolSessionInfo(bp, cfgAgent, template, info, used); got {
			t.Errorf("%s: reusablePoolSessionInfo(canonical singleton) = true; want false", tc.name)
		}
	}
}

// TestReusablePoolSessionInfo_CanonicalSingletonCleanParkWithFilteredClaimNotReusable
// covers a claim pool demand filters out (deferred, or routed to a lane no
// agent serves): it is absent from bp.assignedWorkBeads but still held by the
// parked row. Selecting the row would hand the claim to the desired-row path:
// a min_active floor's revival wakes the seat in place still holding it, and
// without a floor the seat takes the stranded branch, staying open until the
// stranded repair releases the claim. Left unselected, the row stays on the
// orphan close, which retires it and keeps the claim, stamped stranded.
func TestReusablePoolSessionInfo_CanonicalSingletonCleanParkWithFilteredClaimNotReusable(t *testing.T) {
	t.Parallel()

	cfgAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}
	template := "fable-nomad/worker"
	info := canonicalSingletonParkedInfo(template, string(session.SleepReasonCityStop))
	bp := &agentBuildParams{
		rawAssignedWorkBeads: []beads.Bead{{ID: "work-unserved", Status: "open", Assignee: info.ID}},
	}
	if got := reusablePoolSessionInfo(bp, cfgAgent, template, info, nil); got {
		t.Fatalf("reusablePoolSessionInfo(canonical singleton, city-stop, holding a claim pool demand filtered out) = true; want false")
	}
}

// TestReusablePoolSessionInfo_CityStopParkOutsideCanonicalSingleton pins the
// scope of the canonical singleton carve-out: a persistent pool that can mint
// another identity (max >= 2, unlimited, or max 1 with a namepool) still never
// reuses an asleep city-stop row, and a one_shot pool still always does.
func TestReusablePoolSessionInfo_CityStopParkOutsideCanonicalSingleton(t *testing.T) {
	t.Parallel()

	template := "fable-nomad/worker"
	cases := []struct {
		name  string
		agent config.Agent
		want  bool
	}{
		{"persistent max 2", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(2)}, false},
		{"persistent unlimited", config.Agent{Name: "worker", Dir: "fable-nomad"}, false},
		{"persistent max 1 with namepool_names", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1), NamepoolNames: []string{"ada"}}, false},
		{"persistent max 1 with namepool", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1), Namepool: "names.txt"}, false},
		{"one_shot max 1", config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1), Lifecycle: config.AgentLifecycleOneShot}, true},
		{"one_shot unlimited", config.Agent{Name: "worker", Dir: "fable-nomad", Lifecycle: config.AgentLifecycleOneShot}, true},
	}
	for _, tc := range cases {
		info := canonicalSingletonParkedInfo(template, string(session.SleepReasonCityStop))
		info.SessionNameMetadata = "fable-nomad--worker-1"
		info.PoolSlot = "1"
		if got := reusablePoolSessionInfo(&agentBuildParams{}, &tc.agent, template, info, nil); got != tc.want {
			t.Errorf("%s: reusablePoolSessionInfo(asleep city-stop) = %v; want %v", tc.name, got, tc.want)
		}
	}
}

// cityTick runs one legacy pass as the city runtime's bead reconcile tick
// does: over every open session bead, with the build's assigned work and
// pool-desired counts.
func (e *killedSeatEnv) cityTick(t *testing.T, storeQueryPartial bool, opts ...startExecutionOption) {
	t.Helper()
	ds := buildDesiredState("kill-town", e.city, e.now, e.cfg, e.sp, e.mem, io.Discard)
	e.reconcile(t, ds, e.openWorkerSeats(t), ds.AssignedWorkBeads, storeQueryPartial, opts...)
}

// parkCanonicalSingletonSeat turns the env's seat into a persistent canonical
// singleton's city-stop park (max_active_sessions=1, no namepool, runtime
// gone) and returns its runtime session name.
func parkCanonicalSingletonSeat(t *testing.T, e *killedSeatEnv) string {
	t.Helper()
	if !e.cfg.Agents[0].UsesCanonicalSingletonPoolIdentity() {
		t.Fatal("precondition: the seat's agent must use the canonical singleton pool identity")
	}
	if err := e.mem.SetMetadata(e.seat.ID, "sleep_reason", string(session.SleepReasonCityStop)); err != nil {
		t.Fatalf("park seat city-stop: %v", err)
	}
	return e.seat.Metadata["session_name"]
}

// TestCanonicalSingletonParkRetiredOnDeferredClosePass is the legacy tick-level
// face of gastownhall/gascity#8364. A pass that defers the orphan close (a
// partial store read, or the boot pass) leaves an unselected park open
// holding the singleton's one identity, so every fresh create fails closed on
// it and the pool stalls for as long as such passes last. Selected for the
// routed demand instead, the park reaches the desired-row pool-slot close,
// which those passes still run: nothing wakes an asleep row for scaled
// demand, so the park is retired unstarted on the first pass and the next
// pass starts a fresh row.
func TestCanonicalSingletonParkRetiredOnDeferredClosePass(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partial bool
		opts    []startExecutionOption
	}{
		{name: "partial store read", partial: true},
		{name: "boot pass", opts: []startExecutionOption{withDeferSessionClosesOnBoot()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := persistentWorker()
			agent.MinActiveSessions, agent.MaxActiveSessions = intPtr(0), intPtr(1)
			e := newKilledSeatEnv(t, agent)
			parkName := parkCanonicalSingletonSeat(t, e)
			createRoutedReadyBeadForReplacement(t, e.mem, agent.QualifiedName(), "queued work")

			e.cityTick(t, tc.partial, tc.opts...)
			park := e.reload(t, e.seat.ID)
			wantReason := session.CanonicalCloseReason(string(session.SleepReasonCityStop))
			if park.Status != "closed" || park.Metadata["close_reason"] != wantReason || e.sp.CountCalls("Start", parkName) != 0 {
				t.Fatalf("tick 1: park status %q close_reason %q, %d Start calls on %q; want it closed (%q) unstarted",
					park.Status, park.Metadata["close_reason"], e.sp.CountCalls("Start", parkName), parkName, wantReason)
			}

			e.cityTick(t, tc.partial, tc.opts...)
			open := e.openWorkerSeats(t)
			if len(open) != 1 || open[0].ID == e.seat.ID || !e.sp.IsRunning(open[0].Metadata["session_name"]) {
				var got []string
				for _, b := range open {
					got = append(got, b.ID+"/"+b.Metadata["state"]+"/"+b.Metadata["session_name"])
				}
				t.Fatalf("tick 2: open seats %v; want one fresh seat (not %s) running", got, e.seat.ID)
			}
		})
	}
}

// TestCanonicalSingletonCityStopParkWokenInPlaceForFloor: a canonical
// singleton with min_active_sessions=1 has its city-stop park selected for the
// floor's request, and the min-active revival (#2739), the only wake cause an
// asleep selected row has, wakes it in place: the same bead and runtime name
// start once, and no fresh row is minted.
func TestCanonicalSingletonCityStopParkWokenInPlaceForFloor(t *testing.T) {
	agent := persistentWorker()
	agent.MaxActiveSessions = intPtr(1)
	e := newKilledSeatEnv(t, agent)
	parkName := parkCanonicalSingletonSeat(t, e)

	e.cityTick(t, false)
	park := e.reload(t, e.seat.ID)
	if park.Status == "closed" || park.Metadata["state"] != string(session.StateActive) ||
		e.sp.CountCalls("Start", parkName) != 1 || len(e.openWorkerSeats(t)) != 1 {
		t.Fatalf("park status %q state %q, %d Start calls on %q, %d open seats; want the park woken in place, started once, alone",
			park.Status, park.Metadata["state"], e.sp.CountCalls("Start", parkName), parkName, len(e.openWorkerSeats(t)))
	}
}
