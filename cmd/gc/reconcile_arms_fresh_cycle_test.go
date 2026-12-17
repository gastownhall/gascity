package main

import (
	"context"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// freshCase is a live Wake row in fresh wake mode processing gw-old, which
// the allocation reassigned to gw-new, its runtime read current.
func freshCase(t *testing.T, meta ...string) *healCase {
	t.Helper()
	base := append([]string{"state", "active", "wake_mode", "fresh", session.CurrentBeadIDKey, "gw-old"}, meta...)
	c := newHealCase(t, livenessAlive, desireWake, base...)
	c.a.Snapshot.Entries[c.k].AssignedWork = &assignedWorkView{BeadID: "gw-new", RequiresFreshCycle: true}
	c.w.Now, c.w.ObsMaxAge = censusNow, observeMaxAge
	id := runtimeIdentity{Known: true, SessionID: c.k.ID, Epoch: "3", Token: "tok-3"}
	c.w.Obs = newObserveCache().publish(censusNow, map[string]InventoryAttrs{"s-heal": {DeadKnown: true, Identity: id}}, completeBackend("tmux", "s-heal"))
	c.w.Templates = &templateMemo{entries: map[templateMemoKey]templateResolution{templateMemoKeyOf(c.w.Census.Rows[c.k].Info): {TP: TemplateParams{TemplateName: "worker"}}}}
	return c
}

// TestArmFreshCycle (SESS-612; CONTRACT v5.10q): a live, own, Wake row in
// fresh wake mode whose assigned work needs a fresh cycle, and which has not
// claimed that work itself, gets A13's stop with the fresh-cycle finalize;
// any of those missing, or an operator-dormant row, decides no cycle.
func TestArmFreshCycle(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta []string
		set  func(*healCase)
		want bool
	}{
		{name: "reassigned", want: true},
		{name: "not fresh mode", meta: []string{"wake_mode", "resume"}},
		{name: "self-claimed", meta: []string{"current_claim_bead_id", "gw-new"}},
		{name: "no fresh cycle needed", set: func(c *healCase) { c.a.Snapshot.Entries[c.k].AssignedWork.RequiresFreshCycle = false }},
		{name: "not wanted awake", set: func(c *healCase) { c.a.Snapshot.Entries[c.k].Desired = desireKeep }},
		{name: "a runtime not its own", meta: []string{"instance_token", "tok-other"}},
		{name: "suspended by an operator", meta: []string{"state", "suspended", "sleep_intent", "user-hold"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := freshCase(t, tc.meta...)
			if tc.set != nil {
				tc.set(c)
			}
			it, ok := armRestartRequested(&rowFacts{w: c.w, k: c.k, entry: c.a.Snapshot.Entries[c.k], row: c.w.Census.Rows[c.k], found: true})
			if ok != tc.want || ok && (it.Kind != intentStop || it.Reason != decideFreshCycle || it.Finish == nil) {
				t.Fatalf("armRestartRequested = (%q, %q) %v, want a fresh cycle %t", it.Kind, it.Reason, ok, tc.want)
			}
		})
	}
}

// TestFreshCycleFinishes (SESS-612): the cycle's finalize is the restart
// handoff (the conversation reset, the row asleep, the key rotated or
// cleared), anchored to the new bead, and never a close.
func TestFreshCycleFinishes(t *testing.T) {
	f := finalizeFacts{Now: censusNow, CloseIfUnassigned: true, AssignedBead: "gw-new"}
	for name, c := range map[string]finalizeChoice{"mint": freshCycleMintKey(f), "clear": freshCycleClearKey(f)} {
		if c.CloseSeat || c.Patch[session.CurrentBeadIDKey] != "gw-new" || c.Patch["state"] != "asleep" || c.Patch["continuation_reset_pending"] != "true" {
			t.Fatalf("%s: %+v, want the asleep handoff anchored to gw-new", name, c)
		}
	}
	if k := freshCycleMintKey(f).Patch["session_key"]; k == "" {
		t.Fatal("mint: no new session key")
	}
	if k, ok := freshCycleClearKey(f).Patch["session_key"]; !ok || k != "" {
		t.Fatalf("clear: session_key %q (%t), want cleared", k, ok)
	}
}

// TestFreshCycleAnchorsWorkflowRoot: the handoff anchors the new bead's
// workflow root with it, and clears the previous root (key present, empty)
// when the new work is standalone, so the next pass compares the right roots.
func TestFreshCycleAnchorsWorkflowRoot(t *testing.T) {
	for _, tc := range []struct{ name, root string }{{"molecule step", "root-B"}, {"standalone", ""}} {
		f := finalizeFacts{Now: censusNow, CloseIfUnassigned: true, AssignedBead: "gw-new", AssignedWorkflowRoot: tc.root}
		for name, c := range map[string]finalizeChoice{"mint": freshCycleMintKey(f), "clear": freshCycleClearKey(f)} {
			if got, ok := c.Patch[session.CurrentWorkflowRootKey]; !ok || got != tc.root {
				t.Fatalf("%s/%s: %s = %q (%t), want %q written", tc.name, name, session.CurrentWorkflowRootKey, got, ok, tc.root)
			}
		}
	}
}

// freshSim is a converged sim city whose live pool row gc-1, in fresh wake
// mode and awake since two hours ago, processes gw-old, while gc-1 is now
// assigned gw-new (open, unclaimed).
func freshSim(t *testing.T, old beads.Bead, extra ...beads.Bead) *sim {
	t.Helper()
	row := poolRow("gc-1", "worker", 1, "active", "instance_token", "tok-1", "session_key", "k-1", "last_woke_at", rowAt(-2*time.Hour),
		"wake_mode", "fresh", "awake_started_at", rowAt(-2*time.Hour), session.CurrentBeadIDKey, "gw-old")
	next := beads.Bead{ID: "gw-new", Title: "work", Type: "task", Status: "open", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker"}}
	s := scripted(t, []string{"gc-1"}, append([]beads.Bead{row, old, next}, extra...)...)
	s.cfg.Agents[0].WakeMode = "fresh" // the template's, which A7 keeps on the row
	s.settle()
	s.advance(simPatrol)
	s.settle()
	s.settle()
	return s
}

// TestSimFreshCycleOnReassign (SESS-612): the reassigned row whose previous
// bead closed after it woke is stopped once, handed off and started again
// as a new incarnation on a fresh conversation, anchored to the new bead,
// and is not cycled again.
func TestSimFreshCycleOnReassign(t *testing.T) {
	old := beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-time.Hour)}}
	s := freshSim(t, old)
	for range 6 {
		s.settle()
		s.advance(simPatrol)
	}
	b, err := s.legs[0].backing.Get("gc-1")
	if err != nil {
		t.Fatal(err)
	}
	s.sp.mu.Lock()
	kills := len(s.sp.kills)
	s.sp.mu.Unlock()
	if m := b.Metadata; kills != 1 || m[session.CurrentBeadIDKey] != "gw-new" || m["instance_token"] == "tok-1" || !s.livePane(b) {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new into a new incarnation", kills, m)
	}
	s.noViolations(t)
}

// TestSimFreshCycleDefersWhenWokenAfterPreviousClose (SESS-612): while this
// incarnation has woken since the previous bead closed, the cycle defers in
// the effect, writes nothing, stops nothing, and is not re-proposed every
// pass (its row backoff).
func TestSimFreshCycleDefersWhenWokenAfterPreviousClose(t *testing.T) {
	old := beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-3 * time.Hour)}} // closed before this incarnation woke
	s := freshSim(t, old)
	count := func() (cycles, deferred int) {
		for _, r := range s.round {
			if r.it.Reason == decideFreshCycle {
				cycles++
				if r.res.Outcome == settledRefused && r.res.Cause == causeFreshCycleDefer {
					deferred++
				}
			}
		}
		return cycles, deferred
	}
	before, _ := count()
	for range 4 { // within the defer's row backoff: no pass re-proposes it
		s.settle()
	}
	cycles, deferred := count()
	if before == 0 || cycles != before || deferred != cycles || len(s.sp.kills) != 0 || s.gc1()[session.CurrentBeadIDKey] != "gw-old" {
		t.Fatalf("cycles %d then %d (deferred %d), kills %d, row %v; want deferred cycles only, none re-proposed in the backoff, nothing stopped or written", before, cycles, deferred, len(s.sp.kills), s.gc1())
	}
	s.noViolations(t)
}

// TestSimFreshCycleHoldsWhileASessionClaimIsHeld (ga-pvjbx3 Q1; F1): a
// session that holds an in_progress claim on a bead that is neither the
// previous bead nor the anchor is not cycled, however many passes go by;
// once the claim closes the cycle runs once, onto the new bead.
func TestSimFreshCycleHoldsWhileASessionClaimIsHeld(t *testing.T) {
	old := beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-time.Hour)}}
	held := beads.Bead{ID: "gw-held", Title: "claimed", Type: "task", Status: "in_progress", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker"}}
	s := freshSim(t, old, held)
	kills := func() int {
		s.sp.mu.Lock()
		defer s.sp.mu.Unlock()
		return len(s.sp.kills)
	}
	for range 8 {
		s.settle()
		s.advance(simPatrol)
	}
	deferred := false
	for _, r := range s.round {
		deferred = deferred || r.it.Reason == decideFreshCycle && r.res.Outcome == settledRefused && r.res.Cause == causeFreshCycleDefer
	}
	if !deferred || kills() != 0 || s.gc1()[session.CurrentBeadIDKey] != "gw-old" {
		t.Fatalf("deferred %t, kills %d, row %v; want the cycle deferred over the held claim, nothing stopped", deferred, kills(), s.gc1())
	}
	if err := s.legs[0].backing.Close("gw-held"); err != nil {
		t.Fatal(err)
	}
	for range 40 { // past the defer's backoff (10s doubling to 5m)
		s.settle()
		s.advance(simPatrol)
		if kills() > 0 {
			break
		}
	}
	for range 3 {
		s.settle()
	}
	if got := s.gc1(); kills() != 1 || got[session.CurrentBeadIDKey] != "gw-new" {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new after the claim closed", kills(), got)
	}
	s.noViolations(t)
}

// TestFreshCycleProbeReadsOnlyForTheCycle (SESS-612): the stop verb's first
// section reads the previous bead only for the fresh cycle; any other stop
// reads nothing, so a stop never waits on, or refuses over, a work read it
// does not decide on.
func TestFreshCycleProbeReadsOnlyForTheCycle(t *testing.T) {
	row := session.Info{CurrentlyProcessingBeadID: "gw-old"}
	got, err := freshCycleProbe(context.Background(), effectReads{}, txView{It: intent{Reason: decideStopVerb + "idle"}, Row: row})
	if err != nil || got.none || got.found || got.bead.ID != "" {
		t.Fatalf("another stop's probe = %+v, %v; want no read", got, err)
	}
	if _, err := freshCycleProbe(context.Background(), effectReads{}, txView{It: intent{Reason: decideFreshCycle}, Row: row}); err == nil {
		t.Fatal("the cycle's probe read nothing over unusable legs, want the read's error")
	}
}

// TestFreshCycleBackoffHoldsOnlyTheCycle (the #7879 review): the cycle
// settles on its own backoff key, and while that record is live A13 falls
// through past the cycle (so the row's later arms decide), and is decided
// again when it releases.
func TestFreshCycleBackoffHoldsOnlyTheCycle(t *testing.T) {
	c := freshCase(t)
	if got := settledBackoffKey(intentStop, decideFreshCycle, c.k); got != freshCycleBackoffKey(c.k) || got == rowBackoffKey(c.k) {
		t.Fatalf("the cycle settles on %q, want its own key", got)
	}
	c.w.Backoff = map[string]backoffRecord{freshCycleBackoffKey(c.k): {Consecutive: 1, Until: censusNow.Add(time.Minute), Cause: causeFreshCycleDefer}}
	r := &rowFacts{w: c.w, k: c.k, entry: c.a.Snapshot.Entries[c.k], row: c.w.Census.Rows[c.k], found: true}
	if it, ok := armRestartRequested(r); ok {
		t.Fatalf("armRestartRequested = (%q, %q) under a live cycle backoff, want a fall-through", it.Kind, it.Reason)
	}
	if !r.next.Equal(censusNow.Add(time.Minute)) {
		t.Fatalf("next %v, want the backoff's release %v", r.next, censusNow.Add(time.Minute))
	}
	c.w.Backoff[freshCycleBackoffKey(c.k)] = backoffRecord{Consecutive: 1, Until: censusNow.Add(-time.Second)}
	if _, ok := armRestartRequested(&rowFacts{w: c.w, k: c.k, entry: c.a.Snapshot.Entries[c.k], row: c.w.Census.Rows[c.k], found: true}); !ok {
		t.Fatal("no cycle once the backoff released")
	}
}

// TestSimSuspendDuringADeferredFreshCycle (the #7879 review): an operator's
// suspend of a row whose fresh cycle is deferred stops its runtime on the
// first pass after it: the deferral holds nothing but the cycle.
func TestSimSuspendDuringADeferredFreshCycle(t *testing.T) {
	old := beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-3 * time.Hour)}} // closed before this incarnation woke
	s := freshSim(t, old)
	deferred := false
	for _, r := range s.round {
		deferred = deferred || r.it.Reason == decideFreshCycle && r.res.Cause == causeFreshCycleDefer
	}
	if !deferred {
		t.Fatal("the cycle was not deferred, so the probe proves nothing")
	}
	s.ask("state", "suspended", "sleep_intent", "user-hold")
	s.settle()
	if len(s.sp.kills) != 1 {
		t.Fatalf("kills %d after the suspend's first pass, want its runtime stopped", len(s.sp.kills))
	}
	s.noViolations(t)
}

// TestPinnedRuntimeMarkerHoldsNoCycle (the #7879 review): a pinned
// configured named row with no explicit reset ignores its runtime's
// restart marker, so the marker is no pending restart: the pass clears it
// (mc-nm6yt), and SESS-612's cycle decides once it is gone.
func TestPinnedRuntimeMarkerHoldsNoCycle(t *testing.T) {
	c := freshCase(t, "configured_named_session", "true", "configured_named_identity", "worker", "pin_awake", "true")
	id := runtimeIdentity{Known: true, SessionID: c.k.ID, Epoch: "3", Token: "tok-3"}
	c.w.Obs = newObserveCache().publish(censusNow, map[string]InventoryAttrs{"s-heal": {DeadKnown: true, Identity: id, RestartRequested: true}}, completeBackend("tmux", "s-heal"))
	r := &rowFacts{w: c.w, k: c.k, entry: c.a.Snapshot.Entries[c.k], row: c.w.Census.Rows[c.k], found: true}
	if r.restartPending() {
		t.Fatal("a pinned row's runtime marker reads as a pending restart")
	}
	if it, ok := armRestartRequested(r); !ok || it.Kind != intentMarkerClear {
		t.Fatalf("armRestartRequested = (%q, %q) %v, want the marker cleared first (mc-nm6yt)", it.Kind, it.Reason, ok)
	}
	c.w.Obs = newObserveCache().publish(censusNow, map[string]InventoryAttrs{"s-heal": {DeadKnown: true, Identity: id}}, completeBackend("tmux", "s-heal"))
	r = &rowFacts{w: c.w, k: c.k, entry: c.a.Snapshot.Entries[c.k], row: c.w.Census.Rows[c.k], found: true}
	if it, ok := armRestartRequested(r); !ok || it.Reason != decideFreshCycle {
		t.Fatalf("armRestartRequested = (%q, %q) %v, want the fresh cycle once the marker is gone", it.Kind, it.Reason, ok)
	}
}

// freshCycleIdleLeaf scripts the runtime's point-in-time turn boundary.
type freshCycleIdleLeaf struct {
	runtime.FullFake
	idle          bool
	err           error
	background    bool
	backgroundErr error
}

func (l *freshCycleIdleLeaf) SnapshotIdle(string) (bool, error) { return l.idle, l.err }

func (l *freshCycleIdleLeaf) HasBackgroundWork(string) (bool, error) {
	return l.background, l.backgroundErr
}

// The effect must recheck activity after allocation: a nudge may have started
// another turn while the fresh cycle was pending.
func TestFreshCycleEffectWaitsForIdle(t *testing.T) {
	for _, tc := range []struct {
		name string
		idle bool
		err  error
	}{
		{name: "busy"},
		{name: "indeterminate", err: runtime.ErrIdleIndeterminate},
		{name: "unavailable", err: runtime.ErrRuntimeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, it, store, leaf := admittedBeginOn(t, []string{
				"wake_mode", "fresh", "configured_named_session", "true", "configured_named_identity", "worker", "pin_awake", "true",
				session.CurrentBeadIDKey, "gw-old", "session_key", "conversation-A",
			}, func(e *selectionEntry) {
				e.Desired = desireWake
				e.AssignedWork = &assignedWorkView{BeadID: "gw-new", RequiresFreshCycle: true}
			})
			if it.Reason != decideFreshCycle {
				t.Fatalf("decided %+v, want a fresh cycle", it)
			}
			anchor, err := store.Create(beads.Bead{Type: "task", Status: "open", Assignee: it.Key.ID})
			if err != nil {
				t.Fatal(err)
			}
			p.Alloc.Snapshot.Entries[it.Key].AssignedWork.BeadID = anchor.ID
			boundary := &freshCycleIdleLeaf{FullFake: runtime.FullFake{Fake: leaf.Fake}, idle: tc.idle, err: tc.err}
			p.Runtime = runtime.NewFakeProfile(runtime.ProfileTmux, boundary)
			s := runBegin(p, it)
			got, err := store.Get(it.Key.ID)
			if err != nil {
				t.Fatal(err)
			}
			if s.Outcome != settledRefused || stops(leaf) != 0 || got.Metadata[session.CurrentBeadIDKey] != "gw-old" || got.Metadata["session_key"] != "conversation-A" || got.Metadata["continuation_reset_pending"] == "true" {
				t.Fatalf("unsafe cycle: settlement=%+v stops=%d metadata=%v", s, stops(leaf), got.Metadata)
			}
			boundary.idle, boundary.err = true, nil
			s = runBegin(p, it)
			got, err = store.Get(it.Key.ID)
			if err != nil {
				t.Fatal(err)
			}
			if s.Outcome != settledLanded || stops(leaf) != 1 || got.Metadata[session.CurrentBeadIDKey] != anchor.ID || got.Metadata["continuation_reset_pending"] != "true" {
				t.Fatalf("idle cycle failed: settlement=%+v stops=%d metadata=%v", s, stops(leaf), got.Metadata)
			}
		})
	}
}

// A provider-reported background task holds a fresh cycle until it finishes.
func TestFreshCycleEffectBackgroundWork(t *testing.T) {
	for _, tc := range []struct {
		name        string
		background  bool
		err         error
		held        bool
		unsupported bool
	}{
		{name: "running", background: true, held: true},
		{name: "finished"},
		{name: "read error", background: true, err: runtime.ErrRuntimeUnavailable},
		{name: "unsupported", unsupported: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, it, store, leaf := admittedBeginOn(t, []string{"wake_mode", "fresh", "configured_named_session", "true", "configured_named_identity", "worker", "pin_awake", "true", session.CurrentBeadIDKey, "gw-old", "session_key", "conversation-A"}, func(e *selectionEntry) {
				e.Desired = desireWake
				e.AssignedWork = &assignedWorkView{BeadID: "gw-new", RequiresFreshCycle: true}
			})
			anchor, err := store.Create(beads.Bead{Type: "task", Status: "open", Assignee: it.Key.ID})
			if err != nil {
				t.Fatal(err)
			}
			p.Alloc.Snapshot.Entries[it.Key].AssignedWork.BeadID = anchor.ID
			boundary := &freshCycleIdleLeaf{FullFake: runtime.FullFake{Fake: leaf.Fake}, idle: true, background: tc.background, backgroundErr: tc.err}
			p.Runtime = runtime.NewFakeProfile(runtime.ProfileTmux, boundary)
			if tc.unsupported {
				p.Runtime = runtime.NewFakeProfile(runtime.ProfileACP, boundary)
			}
			result := runBegin(p, it)
			got, err := store.Get(it.Key.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.held {
				if result.Outcome != settledRefused || stops(leaf) != 0 || got.Metadata[session.CurrentBeadIDKey] != "gw-old" || got.Metadata["session_key"] != "conversation-A" {
					t.Fatalf("background work lost: result=%+v metadata=%v", result, got.Metadata)
				}
				boundary.background = false
				result = runBegin(p, it)
				got, err = store.Get(it.Key.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			if result.Outcome != settledLanded || stops(leaf) != 1 || got.Metadata[session.CurrentBeadIDKey] != anchor.ID {
				t.Fatalf("cycle did not land: result=%+v metadata=%v", result, got.Metadata)
			}
		})
	}
}

// TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle (ga-pvjbx3 Q1; E1, F1): the
// cycle refused over a held claim settles on the cycle's own backoff record
// with the defer cause and puts it on no record of the row's, so no pass
// re-proposes the cycle inside the window and nothing is stopped or written;
// once the claim closes and the record releases, the row is cycled once onto
// the new bead into a new incarnation, on a live runtime.
func TestSimFreshCycleClaimRefusalHoldsOnlyTheCycle(t *testing.T) {
	old := beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-time.Hour)}}
	held := beads.Bead{ID: "gw-held", Title: "claimed", Type: "task", Status: "in_progress", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker"}}
	s := freshSim(t, old, held)
	kills := func() int {
		s.sp.mu.Lock()
		defer s.sp.mu.Unlock()
		return len(s.sp.kills)
	}
	count := func() (cycles, deferred int, key rowKey) {
		for _, r := range s.round {
			if r.it.Reason == decideFreshCycle {
				cycles++
				key = r.it.Key
				if r.res.Outcome == settledRefused && r.res.Cause == causeFreshCycleDefer {
					deferred++
				}
			}
		}
		return cycles, deferred, key
	}
	before, deferredBefore, key := count()
	if before == 0 || deferredBefore != before {
		t.Fatalf("cycles %d, deferred %d; want every proposed cycle refused over the held claim", before, deferredBefore)
	}
	now, records := s.clk.Now(), s.p.backoff.Snapshot()
	if rec, ok := records[freshCycleBackoffKey(key)]; !ok || !rec.live(now) || rec.Cause != causeFreshCycleDefer {
		t.Fatalf("the cycle's backoff record is %+v (present %t) at %v; want it live with cause %s", rec, ok, now, causeFreshCycleDefer)
	}
	if rec, ok := records[rowBackoffKey(key)]; ok && rec.Cause == causeFreshCycleDefer {
		t.Fatalf("the row's backoff record %+v carries the cycle's defer; want it held on the cycle's own key alone", rec)
	}
	for range 4 { // inside the window: no pass re-proposes the cycle
		s.settle()
	}
	if cycles, deferred, _ := count(); cycles != before || deferred != cycles || kills() != 0 || s.gc1()[session.CurrentBeadIDKey] != "gw-old" {
		t.Fatalf("cycles %d then %d (deferred %d), kills %d, row %v; want none re-proposed in the window, nothing stopped or written", before, cycles, deferred, kills(), s.gc1())
	}
	if err := s.legs[0].backing.Close("gw-held"); err != nil {
		t.Fatal(err)
	}
	for range 40 { // past the window (10s doubling to 5m)
		s.settle()
		s.advance(simPatrol)
		if kills() > 0 {
			break
		}
	}
	for range 3 {
		s.settle()
	}
	b, err := s.legs[0].backing.Get("gc-1")
	if err != nil {
		t.Fatal(err)
	}
	if m := b.Metadata; kills() != 1 || m[session.CurrentBeadIDKey] != "gw-new" || m["instance_token"] == "tok-1" || !s.livePane(b) {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new into a new incarnation once the claim closed", kills(), m)
	}
	s.noViolations(t)
}

// TestSimFreshCycleGoesOnOverAnotherIdentitysPreviousBead (ga-pvjbx3 Q3; F2):
// a previous bead still open, or in progress, under another assignee is not
// this session's work: the cycle is never deferred, the first pass that
// proposes it lands it, and the row ends on the new bead in a new incarnation.
func TestSimFreshCycleGoesOnOverAnotherIdentitysPreviousBead(t *testing.T) {
	for _, status := range []string{"open", "in_progress"} {
		t.Run(status, func(t *testing.T) {
			old := beads.Bead{ID: "gw-old", Title: status, Type: "task", Status: status, Assignee: "gc-other", Metadata: map[string]string{"gc.routed_to": "worker"}}
			s := freshSim(t, old)
			for range 6 {
				s.settle()
				s.advance(simPatrol)
			}
			var first simResult
			proposed, deferred := 0, false
			for _, r := range s.round {
				if r.it.Reason != decideFreshCycle {
					continue
				}
				if proposed++; proposed == 1 {
					first = r
				}
				deferred = deferred || r.res.Cause == causeFreshCycleDefer
			}
			b, err := s.legs[0].backing.Get("gc-1")
			if err != nil {
				t.Fatal(err)
			}
			s.sp.mu.Lock()
			kills := len(s.sp.kills)
			s.sp.mu.Unlock()
			if m := b.Metadata; proposed == 0 || first.res.Outcome != settledLanded || deferred || kills != 1 || m[session.CurrentBeadIDKey] != "gw-new" || m["instance_token"] == "tok-1" || !s.livePane(b) {
				t.Fatalf("cycles proposed %d, first settled %+v, deferred %t, kills %d, row %v; want the first cycle landed onto gw-new into a new incarnation", proposed, first.res, deferred, kills, m)
			}
			s.noViolations(t)
		})
	}
}
