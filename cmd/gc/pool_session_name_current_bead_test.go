package main

import (
	"bytes"
	"maps"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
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
		Closed:        true,
		SessionOrigin: "ephemeral",
		PoolManaged:   true,
		PoolSlot:      "1",
	}
}

// currentBeadReplacement is a replacement row of the routed agent that reports
// bead as its currently_processing_bead_id without ever re-claiming it.
func currentBeadReplacement(id, template string, state session.State, bead string) session.Info {
	return session.Info{
		ID:                        id,
		SessionName:               "worker-mc-" + id,
		Template:                  template,
		State:                     state,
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
	work, err := store.Create(beads.Bead{
		Title:    "work a replacement continued",
		Assignee: "worker-mc-gone",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: route},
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

// currentBeadRigConfig is a city with one rig whose rig-scoped "worker" pool
// serves repo/worker work; the city-level "worker" lets city-routed work
// resolve too.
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

// AC-1: an awake replacement row that reports the claimed bead as its
// currently_processing_bead_id is still executing it, so the dead-assignee
// sweep keeps the claim although no open session answers to its assignee.
// Covers the flat (not store-ref-aware) sweep, the store-ref-aware city-store
// sweep, and a store-ref-aware sweep over rig-store work the replacement can
// reach.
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

// A row whose template resolves to no configured agent keeps for any work
// store ref, preserving the keep-on-match fail-safe the assignee-identity
// index already has. The keep log proves the keep came through the
// current-bead gate.
func TestReleaseOrphanedPoolAssignments_UnresolvedTemplateRowKeepsAnyStoreRef(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	cfg := &config.City{
		Rigs:   []config.Rig{{Name: "rig"}},
		Agents: []config.Agent{{Name: "worker", Dir: "rig", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
	}
	work := seedCurrentBeadWork(t, rigStore, "rig/worker")
	infos := []session.Info{
		currentBeadReplacement("sess-replacement", "ghost-unknown", session.StateActive, work.ID),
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
// matches assignee identities.
func TestReleaseOrphanedPoolAssignments_CurrentBeadUnscopedWithoutStoreRefs(t *testing.T) {
	cityStore := beads.NewMemStore()
	otherStore := beads.NewMemStore()
	work := seedCurrentBeadWork(t, otherStore, "other/worker")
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

// AC-2: a row that is asleep, drained or still creating keeps its last
// pointer, but it is not running anything, so that pointer protects nothing
// and the sweep releases the claim exactly as it does without the gate. An
// awake row keeps its own bead in the same sweep, the positive control that
// proves the gate is live in the run.
func TestReleaseOrphanedPoolAssignments_DormantCurrentBeadDoesNotKeep(t *testing.T) {
	for _, state := range []session.State{session.StateAsleep, session.StateDrained, session.StateCreating} {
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
// its row can reach, never a same-ID bead in another rig's store.
func TestReleaseOrphanedPoolAssignments_CurrentBeadDoesNotCrossStores(t *testing.T) {
	t.Run("work outside the row's refs", func(t *testing.T) {
		cityStore := beads.NewMemStore()
		otherStore := beads.NewMemStore()
		work := seedCurrentBeadWork(t, otherStore, "other/worker")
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
		otherWork := seedCurrentBeadWork(t, otherStore, "other/worker")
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
	if !strings.Contains(keeps[0], "awake session sess-a, sess-b reports it as "+session.CurrentBeadIDKey) {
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
