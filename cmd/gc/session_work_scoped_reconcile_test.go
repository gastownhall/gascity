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

type workScopedV2 struct{ w *v2World }

func (v workScopedV2) step(t *testing.T)       { v.w.once(t) }
func (v workScopedV2) advance(d time.Duration) { v.w.s.advance(d) }
func (v workScopedV2) store() beads.Store      { return v.w.s.legs[0].cache }
func (v workScopedV2) running(name string) bool {
	return v.w.sp.IsRunning(name)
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

// workScopedRow is a work-scoped session row of the worker template, created
// by an API agent create, in state, with meta.
func workScopedRow(id, state string, meta ...string) beads.Bead {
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
			row := workScopedRow("gc-1", "awake", "last_woke_at", at(-time.Minute), "alias", alias)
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
