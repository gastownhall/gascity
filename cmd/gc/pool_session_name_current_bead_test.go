package main

import (
	"bytes"
	"context"
	"io"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// currentBeadPredecessor is the drained predecessor row the claim still names
// (#6362): closed, so no open session answers to the claim's assignee.
func currentBeadPredecessor() session.Info {
	return session.Info{
		ID:            "sess-predecessor",
		SessionName:   "worker-mc-gone",
		Template:      "worker",
		State:         session.StateAsleep,
		MetadataState: string(session.StateAsleep),
		Closed:        true,
		SessionOrigin: "ephemeral",
		PoolManaged:   true,
		PoolSlot:      "1",
	}
}

// currentBeadReplacement is an ephemeral pool row of template that reports
// bead as its currently_processing_bead_id without ever re-claiming it.
func currentBeadReplacement(id, template string, state session.State, bead string) session.Info {
	return session.Info{
		ID:                        id,
		SessionName:               "worker-mc-" + id,
		Template:                  template,
		State:                     state,
		MetadataState:             string(state),
		SessionOrigin:             "ephemeral",
		PoolManaged:               true,
		PoolSlot:                  "2",
		CurrentlyProcessingBeadID: bead,
	}
}

// seedCurrentBeadWork creates an in_progress bead routed to route in store,
// claimed by the drained predecessor.
func seedCurrentBeadWork(t *testing.T, store beads.Store, route string) beads.Bead {
	t.Helper()
	return seedCurrentBeadWorkWithStatus(t, store, route, "in_progress")
}

// seedCurrentBeadWorkWithStatus creates a bead with status routed to route in
// store, assigned to the drained predecessor.
func seedCurrentBeadWorkWithStatus(t *testing.T, store beads.Store, route, status string) beads.Bead {
	t.Helper()
	work, err := store.Create(beads.Bead{
		Title:    "work a replacement continued",
		Assignee: "worker-mc-gone",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: route},
	})
	if err != nil {
		t.Fatalf("create work: %v", err)
	}
	if status != "open" {
		if err := store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
			t.Fatalf("set %s: %v", status, err)
		}
	}
	work, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	return work
}

func requireCurrentBeadClaimKept(t *testing.T, store beads.Store, id string, released []releasedPoolAssignment) {
	t.Helper()
	if len(released) != 0 {
		t.Fatalf("released %v, want the claim on %s kept", released, id)
	}
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-mc-gone" {
		t.Fatalf("work %s = status %q assignee %q, want in_progress/worker-mc-gone", id, got.Status, got.Assignee)
	}
}

func requireCurrentBeadClaimReleased(t *testing.T, store beads.Store, id string, released []releasedPoolAssignment) {
	t.Helper()
	if len(released) != 1 || released[0].ID != id {
		t.Fatalf("released = %v, want exactly %s", released, id)
	}
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	if got.Status != "open" || got.Assignee != "" {
		t.Fatalf("work %s = status %q assignee %q, want open/unassigned", id, got.Status, got.Assignee)
	}
}

// currentBeadRigConfig is a city with two rigs, each with its own rig-scoped
// "worker" pool: repo/worker and other/worker.
func currentBeadRigConfig(t *testing.T) *config.City {
	return &config.City{
		Rigs: []config.Rig{
			{Name: "repo", Path: t.TempDir()},
			{Name: "other", Path: t.TempDir()},
		},
		Agents: []config.Agent{
			{Name: "worker", Dir: "repo", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)},
			{Name: "worker", Dir: "other", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)},
		},
	}
}

// currentBeadKeepLogged reports whether logs hold a keep the current-bead gate
// made, as opposed to a keep through an assignee-identity gate.
func currentBeadKeepLogged(logs string) bool {
	return strings.Contains(logs, "reports it as "+session.CurrentBeadIDKey)
}

// currentBeadKeepLines returns the keep-log lines that name bead id.
func currentBeadKeepLines(logs, id string) []string {
	var keeps []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "kept "+`"`+id+`"`) {
			keeps = append(keeps, line)
		}
	}
	return keeps
}

// AC-1: an awake replacement pool session of the routed agent that reports
// the claimed bead as its currently_processing_bead_id is still executing it,
// so the dead-assignee sweep keeps the claim although no open session answers
// to its assignee. Covers the flat (not store-ref-aware) sweep, the
// store-ref-aware city-store sweep, and a store-ref-aware sweep over
// rig-store work the replacement can reach.
func TestReleaseOrphanedPoolAssignments_KeepsAwakeSessionCurrentBead(t *testing.T) {
	cases := []struct {
		name      string
		state     session.State
		rigScoped bool // work under rig ref "repo" via agent Dir "repo"; else city ref ""
		flat      bool // no store refs: the sweep is not store-ref-aware
	}{
		{name: "active city work flat sweep", state: session.StateActive, flat: true},
		{name: "awake city work flat sweep", state: session.StateAwake, flat: true},
		{name: "active city work store-ref aware", state: session.StateActive},
		{name: "awake city work store-ref aware", state: session.StateAwake},
		{name: "active reachable rig work store-ref aware", state: session.StateActive, rigScoped: true},
		{name: "awake reachable rig work store-ref aware", state: session.StateAwake, rigScoped: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityStore := beads.NewMemStore()
			rigStore := beads.NewMemStore()
			cfg := &config.City{
				Rigs:   []config.Rig{{Name: "repo"}},
				Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
			}
			routedTo := "worker"
			var workStore beads.Store = cityStore
			var workStoreRef string
			var rigStores map[string]beads.Store
			if tc.rigScoped {
				cfg.Agents[0].Dir = "repo"
				workStore = rigStore
				routedTo = "repo/worker"
				workStoreRef = "repo"
				rigStores = map[string]beads.Store{"repo": rigStore}
			}
			work := seedCurrentBeadWork(t, workStore, routedTo)
			infos := []session.Info{
				currentBeadPredecessor(),
				currentBeadReplacement("sess-replacement", routedTo, tc.state, work.ID),
			}
			var refs []string
			if !tc.flat {
				refs = []string{workStoreRef}
			}

			released := releaseOrphanedPoolAssignments(
				cityStore, beads.SessionStore{Store: cityStore}, cfg, "", infos,
				[]beads.Bead{work}, []beads.Store{workStore}, refs, rigStores,
				nil, nil, nil,
			)
			requireCurrentBeadClaimKept(t, workStore, work.ID, released)
		})
	}
}

// A whitespace-padded pointer names the same bead.
func TestReleaseOrphanedPoolAssignments_CurrentBeadPointerIsTrimmed(t *testing.T) {
	store := beads.NewMemStore()
	work := seedCurrentBeadWork(t, store, "worker")
	infos := []session.Info{
		currentBeadReplacement("sess-replacement", "worker", session.StateActive, "  "+work.ID+"\n"),
	}

	released := releaseOrphanedPoolAssignments(
		store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
		[]beads.Bead{work}, []beads.Store{store}, nil, nil,
		nil, nil, nil,
	)
	requireCurrentBeadClaimKept(t, store, work.ID, released)
}

// A closed row's pointer is history, not execution.
func TestReleaseOrphanedPoolAssignments_ClosedRowCurrentBeadDoesNotKeep(t *testing.T) {
	store := beads.NewMemStore()
	work := seedCurrentBeadWork(t, store, "worker")
	closed := currentBeadReplacement("sess-replacement", "worker", session.StateActive, work.ID)
	closed.Closed = true

	released := releaseOrphanedPoolAssignments(
		store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", []session.Info{closed},
		[]beads.Bead{work}, []beads.Store{store}, nil, nil,
		nil, nil, nil,
	)
	requireCurrentBeadClaimReleased(t, store, work.ID, released)
}

// The empty-assignee in_progress arm carries no claim identity and stays out
// of scope: a reporting row does not stop it from reopening the bead.
func TestReleaseOrphanedPoolAssignments_CurrentBeadLeavesEmptyAssigneeArm(t *testing.T) {
	store := beads.NewMemStore()
	work, err := store.Create(beads.Bead{
		Title:    "unassigned in_progress work",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	})
	if err != nil {
		t.Fatalf("create work: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("set in_progress: %v", err)
	}
	work, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	infos := []session.Info{
		currentBeadReplacement("sess-replacement", "worker", session.StateActive, work.ID),
	}

	released := releaseOrphanedPoolAssignments(
		store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
		[]beads.Bead{work}, []beads.Store{store}, nil, nil,
		nil, nil, nil,
	)
	if len(released) != 1 || released[0].ID != work.ID {
		t.Fatalf("released = %v, want the empty-assignee bead %s reopened", released, work.ID)
	}
}

// Only in_progress work has a holder. An open bead left on a dead assignee
// (the #2793 graph.v2 step shape) is no session's current work, so a pointer
// naming it keeps nothing. The in_progress bead another row reports is kept in
// the same sweep, the positive control that proves the gate is live.
func TestReleaseOrphanedPoolAssignments_CurrentBeadKeepsOnlyInProgressWork(t *testing.T) {
	store := beads.NewMemStore()
	open := seedCurrentBeadWorkWithStatus(t, store, "worker", "open")
	running := seedCurrentBeadWork(t, store, "worker")
	control := currentBeadReplacement("sess-control", "worker", session.StateActive, running.ID)
	control.PoolSlot = "3"
	infos := []session.Info{
		currentBeadPredecessor(),
		currentBeadReplacement("sess-open", "worker", session.StateActive, open.ID),
		control,
	}

	released := releaseOrphanedPoolAssignments(
		store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
		[]beads.Bead{open, running}, []beads.Store{store, store}, nil, nil,
		nil, nil, nil,
	)
	requireCurrentBeadClaimReleased(t, store, open.ID, released)
	requireCurrentBeadClaimKept(t, store, running.ID, nil)
}

// A pointer counts only from an ephemeral pool session of the agent the work
// is routed to. A pool session of another agent never ran this agent's work
// under the claim's identity. A named session claims under a durable identity
// its replacement answers to, and a manual session has no replacement; both
// are long-lived, so their stale pointers would hold a handed-off claim
// indefinitely. A legacy manual row, persisted with session_origin=ephemeral
// and no pool marker, is manual too, although its origin alone reads as
// ephemeral. The bead an eligible row reports is kept in the same sweep, the
// positive control that proves the gate is live.
func TestReleaseOrphanedPoolAssignments_CurrentBeadOfAnotherAgentOrSessionKindDoesNotKeep(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  func(bead string) session.Info
		// legacyManual marks a fixture that must be the legacy overlap shape:
		// ephemeral by its origin and manual by isManualSessionInfoForAgent.
		legacyManual bool
	}{
		{
			name: "pool session of another agent",
			row: func(bead string) session.Info {
				return currentBeadReplacement("sess-reviewer", "reviewer", session.StateActive, bead)
			},
		},
		{
			name: "named session of the routed agent",
			row: func(bead string) session.Info {
				named := currentBeadReplacement("sess-named", "worker", session.StateActive, bead)
				named.SessionOrigin = "named"
				named.PoolManaged = false
				named.PoolSlot = ""
				named.ConfiguredNamedSession = true
				named.ConfiguredNamedIdentity = "lead"
				return named
			},
		},
		{
			name: "manual session of the routed agent",
			row: func(bead string) session.Info {
				manual := currentBeadReplacement("sess-manual", "worker", session.StateActive, bead)
				manual.SessionOrigin = "manual"
				manual.PoolManaged = false
				manual.PoolSlot = ""
				return manual
			},
		},
		{
			name: "legacy manual session of the routed agent",
			row: func(bead string) session.Info {
				legacy := currentBeadReplacement("sess-legacy-manual", "worker", session.StateActive, bead)
				legacy.PoolManaged = false
				legacy.PoolSlot = ""
				return legacy
			},
			legacyManual: true,
		},
		{
			name: "legacy manual session with the manual_session marker",
			row: func(bead string) session.Info {
				legacy := currentBeadReplacement("sess-legacy-marked", "worker", session.StateActive, bead)
				legacy.PoolManaged = false
				legacy.PoolSlot = ""
				legacy.ManualSessionMetadata = boolMetadata(true)
				return legacy
			},
			legacyManual: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			cfg := &config.City{Agents: []config.Agent{
				{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)},
				{Name: "reviewer", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)},
			}}
			x := seedCurrentBeadWork(t, store, "worker")
			y := seedCurrentBeadWork(t, store, "worker")
			control := currentBeadReplacement("sess-control", "worker", session.StateActive, y.ID)
			control.PoolSlot = "3"
			row := tc.row(x.ID)
			if tc.legacyManual {
				agentCfg := findAgentByTemplate(cfg, "worker")
				if !isEphemeralSessionInfoForAgent(row, agentCfg) || !isManualSessionInfoForAgent(row, agentCfg) {
					t.Fatalf("fixture is not the legacy overlap shape: ephemeral=%v manual=%v",
						isEphemeralSessionInfoForAgent(row, agentCfg), isManualSessionInfoForAgent(row, agentCfg))
				}
			}
			infos := []session.Info{currentBeadPredecessor(), row, control}

			released := releaseOrphanedPoolAssignments(
				store, beads.SessionStore{Store: store}, cfg, "", infos,
				[]beads.Bead{x, y}, []beads.Store{store, store}, nil, nil,
				nil, nil, nil,
			)
			requireCurrentBeadClaimReleased(t, store, x.ID, released)
			requireCurrentBeadClaimKept(t, store, y.ID, nil)
		})
	}
}

// A row whose template resolves to no configured agent counts for nothing,
// in any store, although the assignee-identity index lets such a row match
// every store ref. The bead a resolving row reports is kept in the same
// sweep, the positive control that proves the gate is live.
func TestReleaseOrphanedPoolAssignments_UnresolvedTemplateRowDoesNotKeep(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	cfg := &config.City{
		Rigs:   []config.Rig{{Name: "rig"}},
		Agents: []config.Agent{{Name: "worker", Dir: "rig", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
	}
	x := seedCurrentBeadWork(t, rigStore, "rig/worker")
	y := seedCurrentBeadWork(t, rigStore, "rig/worker")
	control := currentBeadReplacement("sess-control", "rig/worker", session.StateActive, y.ID)
	control.PoolSlot = "3"
	infos := []session.Info{
		currentBeadReplacement("sess-ghost", "ghost-unknown", session.StateActive, x.ID),
		control,
	}

	released := releaseOrphanedPoolAssignments(
		cityStore, beads.SessionStore{Store: cityStore}, cfg, "", infos,
		[]beads.Bead{x, y}, []beads.Store{rigStore, rigStore}, []string{"rig", "rig"}, map[string]beads.Store{"rig": rigStore},
		nil, nil, nil,
	)
	requireCurrentBeadClaimReleased(t, rigStore, x.ID, released)
	requireCurrentBeadClaimKept(t, rigStore, y.ID, nil)
}

// A cross-store-eligible (city-scoped) row federates across every store, so
// its pointer keeps rig-stored work in any ref, exactly as its assignee
// identity does. The keep log proves the keep came through the current-bead
// gate.
func TestReleaseOrphanedPoolAssignments_CrossStoreRowKeepsAnyStoreRef(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	cfg := &config.City{
		Rigs:   []config.Rig{{Name: "rig"}},
		Agents: []config.Agent{{Name: "worker", Scope: "city", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
	}
	// Routed by the agent's bare qualified name (it has no Dir), stored in a
	// rig store the census reports under ref "rig".
	work := seedCurrentBeadWork(t, rigStore, "worker")
	infos := []session.Info{
		currentBeadReplacement("sess-replacement", "worker", session.StateActive, work.ID),
	}

	var logs bytes.Buffer
	restore := captureLogOutput(&logs)
	defer restore()
	released := releaseOrphanedPoolAssignments(
		cityStore, beads.SessionStore{Store: cityStore}, cfg, "", infos,
		[]beads.Bead{work}, []beads.Store{rigStore}, []string{"rig"}, map[string]beads.Store{"rig": rigStore},
		nil, nil, nil,
	)
	restore()
	requireCurrentBeadClaimKept(t, rigStore, work.ID, released)
	if !currentBeadKeepLogged(logs.String()) {
		t.Fatalf("keep did not come from the current-bead gate:\n%s", logs.String())
	}
}

// A sweep that is not store-ref aware matches the pointer unscoped, as it
// matches assignee identities: repo/worker's row keeps a repo/worker claim
// the census read from the other rig's store, which a store-ref-aware sweep
// releases (TestReleaseOrphanedPoolAssignments_CurrentBeadDoesNotCrossStores).
func TestReleaseOrphanedPoolAssignments_CurrentBeadUnscopedWithoutStoreRefs(t *testing.T) {
	cityStore := beads.NewMemStore()
	otherStore := beads.NewMemStore()
	work := seedCurrentBeadWork(t, otherStore, "repo/worker")
	infos := []session.Info{
		currentBeadReplacement("sess-repo", "repo/worker", session.StateActive, work.ID),
	}

	released := releaseOrphanedPoolAssignments(
		cityStore, beads.SessionStore{Store: cityStore}, currentBeadRigConfig(t), t.TempDir(), infos,
		[]beads.Bead{work}, []beads.Store{otherStore}, nil,
		map[string]beads.Store{"other": otherStore},
		nil, nil, nil,
	)
	requireCurrentBeadClaimKept(t, otherStore, work.ID, released)
}

// AC-2: a row that is not awake keeps its last pointer, but it is not running
// anything, so that pointer protects nothing and the sweep releases the claim
// exactly as it does without the gate. An awake row keeps its own bead in the
// same sweep, the positive control that proves the gate is live.
func TestReleaseOrphanedPoolAssignments_DormantCurrentBeadDoesNotKeep(t *testing.T) {
	for _, state := range []session.State{
		session.StateAsleep, session.StateDrained, session.StateDraining, session.StateCreating,
		session.StateSuspended, session.StateQuarantined,
	} {
		t.Run(string(state), func(t *testing.T) {
			store := beads.NewMemStore()
			x := seedCurrentBeadWork(t, store, "worker")
			y := seedCurrentBeadWork(t, store, "worker")
			dormant := currentBeadReplacement("sess-dormant", "worker", state, x.ID)
			dormant.PoolSlot = "3"
			infos := []session.Info{
				currentBeadPredecessor(),
				dormant,
				currentBeadReplacement("sess-replacement", "worker", session.StateActive, y.ID),
			}

			released := releaseOrphanedPoolAssignments(
				store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
				[]beads.Bead{x, y}, []beads.Store{store, store}, nil, nil,
				nil, nil, nil,
			)
			requireCurrentBeadClaimReleased(t, store, x.ID, released)
			requireCurrentBeadClaimKept(t, store, y.ID, nil)
		})
	}
}

// AC-3: awake rows that report another bead, or no bead at all, are no
// evidence that this claim is alive. A bead an awake row does report is kept
// in the same sweep, the positive control that proves the gate is live.
func TestReleaseOrphanedPoolAssignments_CurrentBeadOfOtherBeadDoesNotKeep(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pointer string
	}{
		{name: "different bead", pointer: "gc-elsewhere"},
		{name: "empty pointer", pointer: ""},
		{name: "blank pointer", pointer: "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			x := seedCurrentBeadWork(t, store, "worker")
			y := seedCurrentBeadWork(t, store, "worker")
			control := currentBeadReplacement("sess-control", "worker", session.StateActive, y.ID)
			control.PoolSlot = "3"
			infos := []session.Info{
				currentBeadPredecessor(),
				currentBeadReplacement("sess-active", "worker", session.StateActive, tc.pointer),
				currentBeadReplacement("sess-awake", "worker", session.StateAwake, tc.pointer),
				control,
			}

			released := releaseOrphanedPoolAssignments(
				store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
				[]beads.Bead{x, y}, []beads.Store{store, store}, nil, nil,
				nil, nil, nil,
			)
			requireCurrentBeadClaimReleased(t, store, x.ID, released)
			requireCurrentBeadClaimKept(t, store, y.ID, nil)
		})
	}
}

// AC-4: a pointer is a bare bead ID. It protects the claim only in a store
// its row can reach, never a same-ID bead in another rig's store, even when
// the bead there is routed to the row's own agent.
func TestReleaseOrphanedPoolAssignments_CurrentBeadDoesNotCrossStores(t *testing.T) {
	t.Run("work outside the row's refs", func(t *testing.T) {
		cityStore := beads.NewMemStore()
		otherStore := beads.NewMemStore()
		work := seedCurrentBeadWork(t, otherStore, "repo/worker")
		infos := []session.Info{
			currentBeadReplacement("sess-repo", "repo/worker", session.StateActive, work.ID),
		}

		released := releaseOrphanedPoolAssignments(
			cityStore, beads.SessionStore{Store: cityStore}, currentBeadRigConfig(t), t.TempDir(), infos,
			[]beads.Bead{work}, []beads.Store{otherStore}, []string{"other"},
			map[string]beads.Store{"other": otherStore},
			nil, nil, nil,
		)
		requireCurrentBeadClaimReleased(t, otherStore, work.ID, released)
	})
	t.Run("same-ID collision keeps only the reachable claim", func(t *testing.T) {
		cityStore := beads.NewMemStore()
		repoStore := beads.NewMemStore()
		otherStore := beads.NewMemStore()
		repoWork := seedCurrentBeadWork(t, repoStore, "repo/worker")
		otherWork := seedCurrentBeadWork(t, otherStore, "repo/worker")
		if repoWork.ID != otherWork.ID {
			t.Fatalf("fixture: want colliding IDs, got %s and %s", repoWork.ID, otherWork.ID)
		}
		infos := []session.Info{
			currentBeadReplacement("sess-repo", "repo/worker", session.StateActive, repoWork.ID),
		}

		released := releaseOrphanedPoolAssignments(
			cityStore, beads.SessionStore{Store: cityStore}, currentBeadRigConfig(t), t.TempDir(), infos,
			[]beads.Bead{repoWork, otherWork}, []beads.Store{repoStore, otherStore}, []string{"repo", "other"},
			map[string]beads.Store{"repo": repoStore, "other": otherStore},
			nil, nil, nil,
		)
		if len(released) != 1 || released[0].Index != 1 {
			t.Fatalf("released = %v, want only the unreachable claim at index 1", released)
		}
		requireCurrentBeadClaimKept(t, repoStore, repoWork.ID, nil)
		requireCurrentBeadClaimReleased(t, otherStore, otherWork.ID, released)
	})
}

// The keep reason names only the rows that hold the claim it kept. Two rigs'
// stores hold a bead with the same bare ID, and each rig's pool session
// reports that ID: each claim is kept by, and logged under, its own rig's
// session alone. A cross-store (city-scoped) agent's rows reach every store,
// so each of them holds, and is named for, both claims.
func TestReleaseOrphanedPoolAssignments_CurrentBeadKeepReasonNamesOnlyTheClaimsHolders(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		cfg                   func(t *testing.T) *config.City
		repoRoute, otherRoute string
		repoRow, otherRow     session.Info
		wantRepo, wantOther   string
	}{
		{
			name:      "rig-scoped agents",
			cfg:       currentBeadRigConfig,
			repoRoute: "repo/worker", otherRoute: "other/worker",
			repoRow:  currentBeadReplacement("sess-repo", "repo/worker", session.StateActive, ""),
			otherRow: currentBeadReplacement("sess-other", "other/worker", session.StateActive, ""),
			wantRepo: "awake pool session sess-repo reports", wantOther: "awake pool session sess-other reports",
		},
		{
			name: "cross-store agent",
			cfg: func(t *testing.T) *config.City {
				return &config.City{
					Rigs:   []config.Rig{{Name: "repo", Path: t.TempDir()}, {Name: "other", Path: t.TempDir()}},
					Agents: []config.Agent{{Name: "worker", Scope: "city", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
				}
			},
			repoRoute: "worker", otherRoute: "worker",
			repoRow:  currentBeadReplacement("sess-repo", "worker", session.StateActive, ""),
			otherRow: currentBeadReplacement("sess-other", "worker", session.StateActive, ""),
			wantRepo: "awake pool session sess-other, sess-repo reports", wantOther: "awake pool session sess-other, sess-repo reports",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityStore := beads.NewMemStore()
			repoStore := beads.NewMemStore()
			otherStore := beads.NewMemStore()
			repoWork := seedCurrentBeadWork(t, repoStore, tc.repoRoute)
			otherWork := seedCurrentBeadWork(t, otherStore, tc.otherRoute)
			if repoWork.ID != otherWork.ID {
				t.Fatalf("fixture: want colliding IDs, got %s and %s", repoWork.ID, otherWork.ID)
			}
			repoRow, otherRow := tc.repoRow, tc.otherRow
			repoRow.CurrentlyProcessingBeadID = repoWork.ID
			otherRow.CurrentlyProcessingBeadID = otherWork.ID
			otherRow.PoolSlot = "3"

			var logs bytes.Buffer
			restore := captureLogOutput(&logs)
			defer restore()
			released := releaseOrphanedPoolAssignments(
				cityStore, beads.SessionStore{Store: cityStore}, tc.cfg(t), t.TempDir(), []session.Info{repoRow, otherRow},
				[]beads.Bead{repoWork, otherWork}, []beads.Store{repoStore, otherStore}, []string{"repo", "other"},
				map[string]beads.Store{"repo": repoStore, "other": otherStore},
				nil, nil, nil,
			)
			restore()
			requireCurrentBeadClaimKept(t, repoStore, repoWork.ID, released)
			requireCurrentBeadClaimKept(t, otherStore, otherWork.ID, nil)

			keeps := currentBeadKeepLines(logs.String(), repoWork.ID)
			if len(keeps) != 2 {
				t.Fatalf("keep log lines for %s = %q, want one per claim\nfull log:\n%s", repoWork.ID, keeps, logs.String())
			}
			if !strings.Contains(keeps[0], tc.wantRepo) {
				t.Fatalf("repo claim's keep = %q, want it to say %q", keeps[0], tc.wantRepo)
			}
			if !strings.Contains(keeps[1], tc.wantOther) {
				t.Fatalf("other claim's keep = %q, want it to say %q", keeps[1], tc.wantOther)
			}
		})
	}
}

// AC-5: the keep is read-only and observable. Two sweeps over unchanged state
// leave the claim and the reporting row untouched, and the deduplicating keep
// log records the keep once, naming the reporting row.
func TestReleaseOrphanedPoolAssignments_CurrentBeadKeepIsReadOnlyAndLogged(t *testing.T) {
	store := beads.NewMemStore()
	work := seedCurrentBeadWork(t, store, "worker")
	if err := store.SetMetadata(work.ID, beadmeta.SessionIDMetadataKey, "sess-predecessor"); err != nil {
		t.Fatalf("stamp gc.session_id: %v", err)
	}
	work, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	row, err := store.Create(beads.Bead{
		Title:  "replacement session",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"session_name":           "worker-mc-replacement",
			"template":               "worker",
			"state":                  string(session.StateActive),
			session.CurrentBeadIDKey: work.ID,
			poolManagedMetadataKey:   boolMetadata(true),
		},
	})
	if err != nil {
		t.Fatalf("create session row: %v", err)
	}
	rowBefore := maps.Clone(row.Metadata)
	infos := []session.Info{
		currentBeadPredecessor(),
		currentBeadReplacement(row.ID, "worker", session.StateActive, work.ID),
	}

	var logs bytes.Buffer
	restore := captureLogOutput(&logs)
	defer restore()
	keepLog := &deadAssigneeKeepLog{}
	for tick := 0; tick < 2; tick++ {
		current, err := store.Get(work.ID)
		if err != nil {
			t.Fatalf("tick %d: re-read work: %v", tick, err)
		}
		released := releaseOrphanedPoolAssignments(
			store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
			[]beads.Bead{current}, []beads.Store{store}, nil, nil,
			nil, nil, keepLog,
		)
		requireCurrentBeadClaimKept(t, store, work.ID, released)
	}
	restore()

	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	if sid := got.Metadata[beadmeta.SessionIDMetadataKey]; sid != "sess-predecessor" {
		t.Fatalf("gc.session_id = %q, want sess-predecessor (the keep must not rebind the claim)", sid)
	}
	if !maps.Equal(work.Metadata, got.Metadata) {
		t.Fatalf("claim metadata rewritten: got %v, want %v", got.Metadata, work.Metadata)
	}
	rowAfter, err := store.Get(row.ID)
	if err != nil {
		t.Fatalf("re-read session row: %v", err)
	}
	if !maps.Equal(rowBefore, rowAfter.Metadata) || rowAfter.Status != "open" {
		t.Fatalf("session row changed: status=%q metadata=%v, want open %v", rowAfter.Status, rowAfter.Metadata, rowBefore)
	}

	keeps := currentBeadKeepLines(logs.String(), work.ID)
	if len(keeps) != 1 {
		t.Fatalf("keep log lines for %s = %q, want exactly one across two ticks\nfull log:\n%s", work.ID, keeps, logs.String())
	}
	if !strings.Contains(keeps[0], row.ID) || !strings.Contains(keeps[0], session.CurrentBeadIDKey) {
		t.Fatalf("keep log %q does not name reporting row %s and %s", keeps[0], row.ID, session.CurrentBeadIDKey)
	}
}

// AC-5: with several reporting rows the reason lists them in a stable order,
// so a snapshot that orders the rows differently on the next tick does not
// re-log the same keep.
func TestReleaseOrphanedPoolAssignments_CurrentBeadKeepReasonIsStableAcrossRowOrder(t *testing.T) {
	store := beads.NewMemStore()
	work := seedCurrentBeadWork(t, store, "worker")
	first := currentBeadReplacement("sess-b", "worker", session.StateActive, work.ID)
	second := currentBeadReplacement("sess-a", "worker", session.StateAwake, work.ID)
	second.PoolSlot = "3"

	var logs bytes.Buffer
	restore := captureLogOutput(&logs)
	defer restore()
	keepLog := &deadAssigneeKeepLog{}
	for tick, infos := range [][]session.Info{{first, second}, {second, first}} {
		current, err := store.Get(work.ID)
		if err != nil {
			t.Fatalf("tick %d: re-read work: %v", tick, err)
		}
		released := releaseOrphanedPoolAssignments(
			store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
			[]beads.Bead{current}, []beads.Store{store}, nil, nil,
			nil, nil, keepLog,
		)
		requireCurrentBeadClaimKept(t, store, work.ID, released)
	}
	restore()

	keeps := currentBeadKeepLines(logs.String(), work.ID)
	if len(keeps) != 1 {
		t.Fatalf("keep log lines for %s = %q, want exactly one across two ticks\nfull log:\n%s", work.ID, keeps, logs.String())
	}
	if !strings.Contains(keeps[0], "awake pool session sess-a, sess-b reports it as "+session.CurrentBeadIDKey) {
		t.Fatalf("keep log %q does not list the reporting rows sorted", keeps[0])
	}
}

// A claim an assignee-identity gate already keeps is not a pointer keep, so
// it logs nothing.
func TestReleaseOrphanedPoolAssignments_IdentityKeepLogsNoCurrentBeadKeep(t *testing.T) {
	store := beads.NewMemStore()
	work := seedCurrentBeadWork(t, store, "worker")
	holder := currentBeadReplacement("sess-holder", "worker", session.StateActive, work.ID)
	holder.SessionNameMetadata = "worker-mc-gone"

	var logs bytes.Buffer
	restore := captureLogOutput(&logs)
	defer restore()
	released := releaseOrphanedPoolAssignments(
		store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", []session.Info{holder},
		[]beads.Bead{work}, []beads.Store{store}, nil, nil,
		nil, nil, &deadAssigneeKeepLog{},
	)
	restore()
	requireCurrentBeadClaimKept(t, store, work.ID, released)
	if strings.Contains(logs.String(), session.CurrentBeadIDKey) {
		t.Fatalf("identity-owned claim logged a pointer keep:\n%s", logs.String())
	}
}

// The sweep's phase record counts the claims the current-bead gate kept, so a
// keep shows up in a trace, not only in the deduplicated keep log. A claim an
// identity gate keeps is not counted.
func TestReleaseOrphanedPoolAssignments_CountsCurrentBeadKeeps(t *testing.T) {
	store := beads.NewMemStore()
	pointerKept := seedCurrentBeadWork(t, store, "worker")
	identityKept := seedCurrentBeadWork(t, store, "worker")
	if err := store.Update(identityKept.ID, beads.UpdateOpts{Assignee: stringPtr("worker-mc-holder")}); err != nil {
		t.Fatalf("assign to holder: %v", err)
	}
	identityKept, err := store.Get(identityKept.ID)
	if err != nil {
		t.Fatalf("re-read work: %v", err)
	}
	holder := currentBeadReplacement("sess-holder", "worker", session.StateActive, identityKept.ID)
	holder.SessionNameMetadata = "worker-mc-holder"
	holder.PoolSlot = "3"
	infos := []session.Info{
		currentBeadPredecessor(),
		currentBeadReplacement("sess-replacement", "worker", session.StateActive, pointerKept.ID),
		holder,
	}

	var captured []capturedTracePhase
	recordPhase := func(site TraceSiteCode, name string, _ time.Time, fields map[string]any) {
		captured = append(captured, capturedTracePhase{site: site, name: name, fields: fields})
	}
	released := releaseOrphanedPoolAssignments(
		store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
		[]beads.Bead{pointerKept, identityKept}, []beads.Store{store, store}, nil, nil,
		nil, recordPhase, nil,
	)
	if len(released) != 0 {
		t.Fatalf("released %v, want both claims kept", released)
	}
	phase := findCapturedTracePhase(t, captured, "bead_reconcile.release_orphaned_pool_assignments.release_sweep")
	if got := phase.fields["current_bead_keep_count"]; got != 1 {
		t.Fatalf("current_bead_keep_count = %v, want 1 (the identity keep is not a pointer keep)", got)
	}
}

// The pointer keep cannot tell #6362 from a stale pointer, so this test pins
// the case it accepts, reached through the real wake stamp. The stamp records
// only work whose assignee matches the row, so through it an awake row comes
// to name a bead claimed by a closed row only after the claim moved off the
// row: the hand-off here, or, in #6362's shape, a claim that names the
// drained predecessor again. The row runs X under its own claim and the
// reconciler stamps X. X is then handed to another session of the same
// agent, which dies holding it. The sweep keeps the dead claim while the row
// stays awake with no assigned work of its own. Once the row is anchored to
// other work, the stamp moves its pointer and the next sweep releases X.
func TestReleaseOrphanedPoolAssignments_HandedOffPointerKeepsUntilTheRowMovesOn(t *testing.T) {
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	cityDir := t.TempDir()
	writeCityTOML(t, cityDir, "stamp-town", "worker")
	cfg := &config.City{
		Workspace: config.Workspace{Name: "stamp-town"},
		Session:   config.SessionConfig{Provider: "fake"},
		Agents: []config.Agent{{
			Name: "worker", Dir: "repo", StartCommand: "true",
			MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2),
		}},
	}
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	row := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 1)
	setPoolSessionActive(t, store, row.ID)
	if err := sp.Start(context.Background(), row.Metadata["session_name"], runtime.Config{}); err != nil {
		t.Fatalf("start row runtime: %v", err)
	}
	peer := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 2)
	if err := store.Close(peer.ID); err != nil {
		t.Fatalf("close peer: %v", err)
	}

	reload := func(id string) beads.Bead {
		t.Helper()
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		return b
	}
	createWork := func(title, assignee string) beads.Bead {
		t.Helper()
		work, err := store.Create(beads.Bead{
			Title: title, Type: "task", Assignee: assignee,
			Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "repo/worker"},
		})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		inProgress := "in_progress"
		if err := store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
			t.Fatalf("set %s in_progress: %v", title, err)
		}
		return reload(work.ID)
	}
	// tick runs one legacy reconcile pass over the row, with assigned as the
	// tick's assigned-work snapshot: the pass that stamps the pointer.
	tick := func(assigned ...beads.Bead) {
		t.Helper()
		ds := buildDesiredState("stamp-town", cityDir, now, cfg, sp, store, io.Discard)
		stops := &asyncStartTracker{}
		reconcileSessionBeadsAtPath(
			context.Background(), cityDir, []beads.Bead{reload(row.ID)}, ds.State, map[string]bool{"repo/worker": true},
			cfg, sp, store, newFakeDrainOps(), assigned, nil, nil, newDrainTracker(), ds.PoolDesiredCounts, false, nil, "stamp-town",
			nil, &clock.Fake{Time: now}, events.Discard, 0, 0, io.Discard, io.Discard, withAsyncDrainAckStopTracker(stops),
		)
		waitAsyncStopsForTest(t, stops)
	}
	// sweep runs the dead-assignee sweep over the store's open session rows.
	sweep := func(work ...beads.Bead) []releasedPoolAssignment {
		t.Helper()
		snapshot, err := loadSessionBeadSnapshot(store)
		if err != nil {
			t.Fatalf("load session snapshot: %v", err)
		}
		stores := make([]beads.Store, len(work))
		for i := range stores {
			stores[i] = store
		}
		return releaseOrphanedPoolAssignments(
			store, beads.SessionStore{Store: store}, cfg, cityDir, snapshot.OpenInfos(),
			work, stores, nil, nil, nil, nil, nil,
		)
	}
	pointer := func() string {
		t.Helper()
		return reload(row.ID).Metadata[session.CurrentBeadIDKey]
	}

	x := createWork("handed-off work", row.ID)
	tick(x)
	if got := pointer(); got != x.ID {
		t.Fatalf("%s = %q after the row's wake, want %s stamped", session.CurrentBeadIDKey, got, x.ID)
	}

	if err := store.Update(x.ID, beads.UpdateOpts{Assignee: stringPtr(peer.ID)}); err != nil {
		t.Fatalf("hand X to the peer: %v", err)
	}
	if released := sweep(reload(x.ID)); len(released) != 0 {
		t.Fatalf("released %v, want the handed-off claim kept while the row still reports X", released)
	}
	if got := reload(x.ID); got.Status != "in_progress" || got.Assignee != peer.ID {
		t.Fatalf("X = status %q assignee %q, want in_progress/%s", got.Status, got.Assignee, peer.ID)
	}

	y := createWork("the row's next work", row.ID)
	tick(reload(x.ID), y)
	if got := pointer(); got != y.ID {
		t.Fatalf("%s = %q after the row took Y, want %s stamped", session.CurrentBeadIDKey, got, y.ID)
	}
	released := sweep(reload(x.ID), reload(y.ID))
	if len(released) != 1 || released[0].ID != x.ID {
		t.Fatalf("released = %v, want exactly the dead claim on %s", released, x.ID)
	}
	if got := reload(x.ID); got.Status != "open" || got.Assignee != "" {
		t.Fatalf("X = status %q assignee %q, want open/unassigned", got.Status, got.Assignee)
	}
	if got := reload(y.ID); got.Status != "in_progress" || got.Assignee != row.ID {
		t.Fatalf("Y = status %q assignee %q, want in_progress/%s", got.Status, got.Assignee, row.ID)
	}
}

// The #6362 regression through the production snapshot decode: session beads
// stored in the work store and loaded through loadSessionBeadSnapshot, not
// hand-built session.Info values. The claim names the closed drained
// predecessor's session bead id — the form hookClaimAssigneeIdentity stamps for
// an unaliased pool worker — and the replacement reports the bead as its
// currently_processing_bead_id without ever re-claiming it. A replacement whose
// stored state projects to awake keeps the claim; one in any other state does
// not, because such a row keeps its last pointer without running it. Both sweep
// modes run: flat (no store refs) and store-ref aware.
func TestReleaseOrphanedPoolAssignments_DecodedPoolReplacementCurrentBead(t *testing.T) {
	cases := []struct {
		name        string
		state       string // stored state metadata on the replacement bead
		sleepReason string // stored sleep_reason metadata, when non-empty
		keep        bool
	}{
		{name: "awake replacement keeps", state: string(session.StateAwake), keep: true},
		{name: "active replacement keeps", state: string(session.StateActive), keep: true},
		{name: "drained replacement releases", state: string(session.StateAsleep), sleepReason: "drained"},
		{name: "creating replacement releases", state: string(session.StateCreating)},
	}
	modes := []struct {
		name string
		flat bool // no store refs: the sweep is not store-ref-aware
	}{
		{name: "flat sweep", flat: true},
		{name: "store-ref aware sweep"},
	}
	for _, mode := range modes {
		for _, tc := range cases {
			t.Run(mode.name+": "+tc.name, func(t *testing.T) {
				store := beads.NewMemStore()
				createSessionBead := func(sessionName, slot, state, sleepReason string, extra map[string]string) beads.Bead {
					t.Helper()
					metadata := map[string]string{
						"session_name":   sessionName,
						"template":       "worker",
						"state":          state,
						"session_origin": "ephemeral",
						"pool_managed":   "true",
						"pool_slot":      slot,
					}
					if sleepReason != "" {
						metadata["sleep_reason"] = sleepReason
					}
					maps.Copy(metadata, extra)
					bead, err := store.Create(beads.Bead{
						Title: sessionName, Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: metadata,
					})
					if err != nil {
						t.Fatalf("create session bead %s: %v", sessionName, err)
					}
					return bead
				}

				predecessor := createSessionBead("worker-mc-predecessor", "1", string(session.StateAsleep), "drained", nil)
				if err := store.Close(predecessor.ID); err != nil {
					t.Fatalf("close predecessor: %v", err)
				}
				work, err := store.Create(beads.Bead{
					Title:    "work the replacement continued",
					Assignee: predecessor.ID,
					Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
				})
				if err != nil {
					t.Fatalf("create work: %v", err)
				}
				inProgress := "in_progress"
				if err := store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
					t.Fatalf("set work in_progress: %v", err)
				}
				if work, err = store.Get(work.ID); err != nil {
					t.Fatalf("re-read work: %v", err)
				}
				replacement := createSessionBead("worker-mc-replacement", "2", tc.state, tc.sleepReason,
					map[string]string{session.CurrentBeadIDKey: work.ID})

				snapshot, err := loadSessionBeadSnapshot(store)
				if err != nil {
					t.Fatalf("load session snapshot: %v", err)
				}
				infos := snapshot.OpenInfos()
				if len(infos) != 1 || infos[0].ID != replacement.ID {
					t.Fatalf("open rows = %+v, want exactly the replacement %s", infos, replacement.ID)
				}
				if got := infos[0].CurrentlyProcessingBeadID; got != work.ID {
					t.Fatalf("decoded %s = %q, want %q", session.CurrentBeadIDKey, got, work.ID)
				}

				var refs []string
				if !mode.flat {
					refs = []string{""}
				}
				var logs bytes.Buffer
				restore := captureLogOutput(&logs)
				defer restore()
				released := releaseOrphanedPoolAssignments(
					store, beads.SessionStore{Store: store}, testPoolReleaseConfig(), "", infos,
					[]beads.Bead{work}, []beads.Store{store}, refs, nil,
					nil, nil, &deadAssigneeKeepLog{},
				)
				restore()

				got, err := store.Get(work.ID)
				if err != nil {
					t.Fatalf("re-read work: %v", err)
				}
				if tc.keep {
					if len(released) != 0 {
						t.Fatalf("released %v, want the claim on %s kept", released, work.ID)
					}
					if got.Status != "in_progress" || got.Assignee != predecessor.ID {
						t.Fatalf("work = status %q assignee %q, want in_progress/%s", got.Status, got.Assignee, predecessor.ID)
					}
					if !maps.Equal(got.Metadata, work.Metadata) {
						t.Fatalf("work metadata = %v, want unchanged %v", got.Metadata, work.Metadata)
					}
					keeps := currentBeadKeepLines(logs.String(), work.ID)
					if len(keeps) != 1 || !strings.Contains(keeps[0], replacement.ID) || !strings.Contains(keeps[0], session.CurrentBeadIDKey) {
						t.Fatalf("keep lines = %q, want exactly one naming the replacement %s and %s\nfull log:\n%s", keeps, replacement.ID, session.CurrentBeadIDKey, logs.String())
					}
					return
				}
				if len(released) != 1 || released[0].ID != work.ID {
					t.Fatalf("released = %v, want exactly %s", released, work.ID)
				}
				if got.Status != "open" || got.Assignee != "" {
					t.Fatalf("work = status %q assignee %q, want open/unassigned", got.Status, got.Assignee)
				}
				if currentBeadKeepLogged(logs.String()) {
					t.Fatalf("logs hold a current-bead keep:\n%s", logs.String())
				}
			})
		}
	}
}
