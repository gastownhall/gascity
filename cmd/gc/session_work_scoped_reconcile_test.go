package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// workScopedName is a work-scoped row's adhoc session name, as an API agent
// create on a multi-session template generates it.
const workScopedName = "worker-adhoc-0123456789"

// workScopedWorld is one reconciler mode driving a fixture: legacy's ticks or
// v2's passes, each with every effect released.
type workScopedWorld interface {
	step(t *testing.T)
	advance(d time.Duration)
	row(t *testing.T, id string) beads.Bead
	store() beads.Store
	running(name string) bool
	// draining reports a drain the mode holds on row id: legacy's drain
	// tracker, v2's stop request on the row.
	draining(t *testing.T, id string) bool
}

type workScopedLegacy struct{ w *legacyWorld }

func (l workScopedLegacy) step(t *testing.T)       { l.w.once(t) }
func (l workScopedLegacy) advance(d time.Duration) { l.w.clk.Advance(d) }
func (l workScopedLegacy) store() beads.Store      { return l.w.store }
func (l workScopedLegacy) running(name string) bool {
	return l.w.sp.IsRunning(name)
}

func (l workScopedLegacy) row(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := l.w.store.Get(id)
	if err != nil {
		t.Fatalf("legacy: get %s: %v", id, err)
	}
	return b
}

func (l workScopedLegacy) draining(_ *testing.T, id string) bool { return l.w.dt.get(id) != nil }

type workScopedV2 struct{ w *v2World }

func (v workScopedV2) step(t *testing.T)       { v.w.once(t) }
func (v workScopedV2) advance(d time.Duration) { v.w.s.advance(d) }
func (v workScopedV2) store() beads.Store      { return v.w.s.legs[0].cache }
func (v workScopedV2) running(name string) bool {
	return v.w.sp.IsRunning(name)
}

func (v workScopedV2) draining(t *testing.T, id string) bool {
	return v.row(t, id).Metadata[session.DrainIntentReasonKey] != ""
}

func (v workScopedV2) row(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := v.w.s.legs[0].backing.Get(id)
	if err != nil {
		t.Fatalf("v2: get %s: %v", id, err)
	}
	return b
}

// forEachReconcilerMode runs check against f in legacy and in v2, each from
// the same seeded rows.
func forEachReconcilerMode(t *testing.T, f parityFixture, check func(t *testing.T, w workScopedWorld)) {
	t.Helper()
	t.Run("legacy", func(t *testing.T) {
		check(t, workScopedLegacy{newLegacyWorld(t, f, t.TempDir(), f.beads())})
	})
	t.Run("v2", func(t *testing.T) {
		check(t, workScopedV2{newV2World(t, f, t.TempDir(), f.beads(), nil, "", nil)})
	})
}

// workScopedRow is the work-scoped session row gc-1 of the worker template,
// created by an API agent create, in state, with meta.
func workScopedRow(state string, meta ...string) beads.Bead {
	const id = "gc-1"
	base := []string{
		"template", "worker", "state", state, "session_name", workScopedName, "agent_name", workScopedName,
		"session_origin", "ephemeral", session.WorkScopedMetadataKey, "true", "generation", "1",
		"continuation_epoch", "1", "instance_token", "tok-" + id,
	}
	return sessionRow(id, append(base, meta...)...)
}

// workFor is a work bead routed to the worker template, assigned to assignee,
// in status.
func workFor(id, assignee, status string) beads.Bead {
	return beads.Bead{ID: id, Title: id, Type: "task", Status: status, Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}
}

// Covers AC-2: a work-scoped row keeps its own identity through legacy's
// overlay and v2's pool-row and overlay selection.
func TestWorkScopedRowKeepsItsIdentity(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, alias := range []string{"", "helper"} {
		t.Run("alias="+alias, func(t *testing.T) {
			row := workScopedRow("awake", "last_woke_at", at(-time.Minute), "alias", alias)
			f := parityFixture{
				Name:     "work-scoped identity",
				Rows:     []parityRow{row},
				Work:     []parityRow{workFor("gw-1", workScopedName, "in_progress")},
				Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
			}
			forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
				for range 3 {
					w.step(t)
				}
				got := w.row(t, "gc-1")
				for _, k := range []string{"session_name", "alias", "agent_name", "template"} {
					if got.Metadata[k] != row.Metadata[k] {
						t.Errorf("%s = %q, want %q", k, got.Metadata[k], row.Metadata[k])
					}
				}
				for _, k := range []string{"pool_slot", "pool_managed"} {
					if v := got.Metadata[k]; v != "" {
						t.Errorf("%s = %q, want none", k, v)
					}
				}
				if got.Status == "closed" {
					t.Errorf("row closed while it holds in_progress work")
				}
			})
		})
	}
}

// workScopedWakeGrace is how long after its last wake a work-scoped row with
// no work is kept (SESSION-RECON-015).
const workScopedWakeGrace = 5 * time.Minute

// Covers AC-3: a work-scoped pending create on a template with no scale
// demand starts, and is not drained while within its wake grace.
func TestWorkScopedAsyncCreateStartsWithoutDemand(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	f := parityFixture{
		Name: "work-scoped pending create",
		Rows: []parityRow{workScopedRow("creating", "pending_create_claim", "true", "pending_create_started_at", at(0))},
	}
	forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
		for range 3 {
			w.step(t)
		}
		got := w.row(t, "gc-1")
		if !w.running(workScopedName) {
			t.Fatalf("work-scoped create never started; row state %q", got.Metadata["state"])
		}
		woke, err := time.Parse(time.RFC3339, got.Metadata["last_woke_at"])
		if err != nil {
			t.Fatalf("last_woke_at %q: %v", got.Metadata["last_woke_at"], err)
		}
		for _, k := range []string{"pool_managed", "pool_slot"} {
			if v := got.Metadata[k]; v != "" {
				t.Errorf("%s = %q, want none", k, v)
			}
		}
		if origin := got.Metadata["session_origin"]; origin != "ephemeral" {
			t.Errorf("session_origin = %q, want ephemeral", origin)
		}
		for elapsed := time.Duration(0); elapsed+time.Minute < workScopedWakeGrace; {
			w.advance(time.Minute)
			elapsed += time.Minute
			w.step(t)
			got = w.row(t, "gc-1")
			if !w.running(workScopedName) || got.Status == "closed" || w.draining(t, "gc-1") {
				t.Fatalf("drained %s after last_woke_at %s: running=%t status=%s state=%q draining=%t",
					elapsed, woke.Format(time.RFC3339), w.running(workScopedName), got.Status, got.Metadata["state"], w.draining(t, "gc-1"))
			}
		}
	})
}

// reclaimWorkScoped runs w until its row gc-1 closes, at most ticks steps,
// each a minute apart, and reports whether it closed.
func reclaimWorkScoped(t *testing.T, w workScopedWorld, ticks int) bool {
	t.Helper()
	for range ticks {
		w.step(t)
		if w.row(t, "gc-1").Status == "closed" {
			return true
		}
		w.advance(time.Minute)
	}
	return false
}

// Covers AC-4: a running work-scoped row past its create and wake-grace
// windows, with no work under any of its identities and no hold, is drained,
// stopped and closed by the controller alone, with no drain-ack.
func TestSessionDifferential_WorkScopedIdleRowReclaimed(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, alias := range []string{"", "helper"} {
		t.Run("alias="+alias, func(t *testing.T) {
			f := parityFixture{
				Name:     "work-scoped idle row",
				Rows:     []parityRow{workScopedRow("awake", "alias", alias, "last_woke_at", at(-time.Hour))},
				Work:     []parityRow{workFor("gw-done", workScopedName, "closed")},
				Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
			}
			forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
				if !reclaimWorkScoped(t, w, 12) {
					got := w.row(t, "gc-1")
					t.Fatalf("%s: idle work-scoped row not reclaimed: status=%s state=%q origin=%q running=%t draining=%t",
						t.Name(), got.Status, got.Metadata["state"], got.Metadata["session_origin"], w.running(workScopedName), w.draining(t, "gc-1"))
				}
				if w.running(workScopedName) {
					t.Errorf("row closed with its runtime still running")
				}
			})
		})
	}
}

// Covers AC-5: a work-scoped row past its windows that holds in_progress work,
// or ready open work assigned to it, is neither drained nor closed; once that
// work closes it is reclaimed as an idle one.
func TestWorkScopedRowWithWorkIsKeptUntilTheWorkCloses(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, tc := range []struct{ name, status, assignee string }{
		{"in_progress by session name", "in_progress", workScopedName},
		{"ready open by session name", "open", workScopedName},
		{"in_progress by bead id", "in_progress", "gc-1"},
		{"ready open by alias", "open", "helper"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := parityFixture{
				Name:     "work-scoped row with work",
				Rows:     []parityRow{workScopedRow("awake", "alias", "helper", "last_woke_at", at(-time.Hour))},
				Work:     []parityRow{workFor("gw-1", tc.assignee, tc.status)},
				Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
			}
			forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
				for range 6 {
					w.step(t)
					got := w.row(t, "gc-1")
					if got.Status == "closed" || !w.running(workScopedName) || w.draining(t, "gc-1") {
						t.Fatalf("row holding %s work reclaimed: status=%s running=%t draining=%t",
							tc.status, got.Status, w.running(workScopedName), w.draining(t, "gc-1"))
					}
					w.advance(time.Minute)
				}
				if err := w.store().Close("gw-1"); err != nil {
					t.Fatalf("close work: %v", err)
				}
				if !reclaimWorkScoped(t, w, 12) {
					got := w.row(t, "gc-1")
					t.Fatalf("row not reclaimed after its work closed: status=%s running=%t draining=%t",
						got.Status, w.running(workScopedName), w.draining(t, "gc-1"))
				}
			})
		})
	}
}
