package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
)

// guardedAssignmentStack is one store stack gc's production code builds over
// a scope's work engine, entered through the constructor that builds it.
type guardedAssignmentStack struct {
	name string
	// build wraps the engine the way production does and returns the store
	// callers hold.
	build func(t *testing.T, engine beads.Store, cityPath string) beads.Store
	// layers names, outermost first, the types between the held store and the
	// engine. The first one with a method of its own (emitter or cache) is the
	// guarded updater discovery must stop at; the layers above it declare a
	// resolve target and must resolve to it, never past it to the engine.
	layers []string
	// emits marks a stack whose writes the one-shot emitter announces.
	emits bool
	// cached marks a stack whose held store reads through a CachingStore.
	cached bool
}

func guardedAssignmentStacks() []guardedAssignmentStack {
	cfg := &config.City{}
	return []guardedAssignmentStack{
		{
			// The one-shot CLI's main store on a single-store city: the
			// bead-policy layer outermost, the emitter on the engine beneath it
			// (cliSessionStore -> withMainStoreEmission).
			name: "cli-main-store",
			build: func(_ *testing.T, engine beads.Store, cityPath string) beads.Store {
				return cliSessionStore(wrapStoreWithBeadPolicies(engine, cfg), cfg, cityPath)
			},
			layers: []string{"*main.beadPolicyGraphStore", "*main.emittingClassStore"},
			emits:  true,
		},
		{
			// The one-shot CLI's relocated class binding: the funnel's emitter
			// over the binding engine (withCLIEmission).
			name: "cli-relocated-class",
			build: func(_ *testing.T, engine beads.Store, cityPath string) beads.Store {
				return splitClassRoutes(engine).withCLIEmission(cityPath).stores[coordclass.ClassSessions]
			},
			layers: []string{"*main.emittingClassStore"},
			emits:  true,
		},
		{
			// The controller's city store: the bead-policy layer rebuilt over
			// the cache over the engine (wrapWithCachingStore).
			name: "controller-city-cache",
			build: func(_ *testing.T, engine beads.Store, _ string) beads.Store {
				return wrapWithCachingStore(context.Background(), wrapStoreWithBeadPolicies(engine, cfg), nil, true)
			},
			layers: []string{"*main.beadPolicyGraphStore", "*beads.CachingStore"},
			cached: true,
		},
		{
			// The controller's relocated class binding: one cache per binding
			// (withControllerCache).
			name: "controller-class-cache",
			build: func(_ *testing.T, engine beads.Store, _ string) beads.Store {
				return splitClassRoutes(engine).withControllerCache(context.Background(), nil).stores[coordclass.ClassSessions]
			},
			layers: []string{"*beads.CachingStore"},
			cached: true,
		},
	}
}

// guardedStackLayers walks held down to the engine through the layers gc
// stacks, outermost first, engine last.
func guardedStackLayers(t *testing.T, held beads.Store) []beads.Store {
	t.Helper()
	var out []beads.Store
	cur := held
	for range 8 {
		out = append(out, cur)
		switch s := cur.(type) {
		case *beadPolicyStore:
			cur = s.Store
		case *beadPolicyGraphStore:
			cur = s.Store
		case *emittingClassStore:
			cur = s.Store
		case *beads.CachingStore:
			cur = s.Backing()
		default:
			return out
		}
	}
	t.Fatalf("the stack over %T is deeper than any gc builds", held)
	return nil
}

func storeTypeName(s beads.Store) string { return fmt.Sprintf("%T", s) }

// withoutSplitStrictProjection pins the stacks as production builds them. The
// split-strict gate would otherwise swap a class view over the city store into
// the one-shot session route, hiding the work row these writes are about; the
// view is a test projection no production binary installs.
func withoutSplitStrictProjection(t *testing.T) {
	t.Helper()
	saved := splitStrictSeam
	splitStrictSeam = nil
	t.Cleanup(func() { splitStrictSeam = saved })
}

// TestGuardedAssignmentStacks_ReachTheNativeGuardedUpdate is the production
// wiring for the in-process http work store: every release and reassign that
// must land as ONE status/assignee-guarded write reaches
// NativeDoltStore.UpdateIfAssignment through each stack gc builds over it, and
// the guarded-update capability is discoverable at every layer, resolving to
// the outermost layer that writes (so the emitter still announces the write
// and the cache still absorbs it) rather than past it to the engine.
func TestGuardedAssignmentStacks_ReachTheNativeGuardedUpdate(t *testing.T) {
	withoutSplitStrictProjection(t)
	for _, stack := range guardedAssignmentStacks() {
		for _, c := range guardedAssignmentCalls() {
			t.Run(stack.name+"/"+c.name, func(t *testing.T) {
				native, storage := openGuardedHTTPNative(t, c)
				cityPath := t.TempDir()
				held := stack.build(t, native, cityPath)

				layers := guardedStackLayers(t, held)
				var got []string
				for _, layer := range layers[:len(layers)-1] {
					got = append(got, storeTypeName(layer))
				}
				if strings.Join(got, " > ") != strings.Join(stack.layers, " > ") {
					t.Fatalf("stack layers = %v, want %v over the engine", got, stack.layers)
				}
				if engine := layers[len(layers)-1]; engine != beads.Store(native) {
					t.Fatalf("stack bottoms out at %T, want the native engine", engine)
				}

				// The first layer with a method of its own is where discovery
				// must land, from the typed work handle and from every layer.
				var writer beads.Store
				for _, layer := range layers {
					if _, ok := layer.(beads.AssignmentGuardedUpdater); ok {
						writer = layer
						break
					}
				}
				if writer == nil {
					t.Fatal("no layer of the stack carries UpdateIfAssignment")
				}
				if _, isEngine := writer.(*beads.NativeDoltStore); isEngine && len(layers) > 1 {
					t.Fatalf("the outermost layer carrying UpdateIfAssignment is the engine; every wrapper above it drops the capability: %v", got)
				}
				discoverFrom := append([]beads.Store{beads.WorkStore{Store: held}}, layers...)
				for _, layer := range discoverFrom {
					updater, ok := beads.AssignmentGuardedUpdaterFor(layer)
					if !ok {
						t.Fatalf("AssignmentGuardedUpdaterFor(%T) found no guarded update", layer)
					}
					want := writer
					if layer == writer || isBelow(layers, layer, writer) {
						want = layer
						if _, own := layer.(beads.AssignmentGuardedUpdater); !own {
							t.Fatalf("%T is a writing layer without UpdateIfAssignment", layer)
						}
					}
					if updater != asGuarded(want) {
						t.Fatalf("AssignmentGuardedUpdaterFor(%T) = %T, want %T: discovery skips a layer that must see the write", layer, updater, want)
					}
				}

				wb, err := held.Get("gc-7")
				if err != nil {
					t.Fatalf("Get: %v", err)
				}
				var logs bytes.Buffer
				restore := captureLogOutput(&logs)
				landed, err := c.call(held, wb)
				restore()
				if err != nil || !landed {
					t.Fatalf("call = (landed %v, err %v), want it to land; log %q", landed, err, logs.String())
				}

				row, writes := storage.state()
				if string(row.Status) != c.wantStatus || row.Assignee != c.wantAssignee {
					t.Fatalf("row = status %q assignee %q, want %q/%q", row.Status, row.Assignee, c.wantStatus, c.wantAssignee)
				}
				updates := storage.lifecycleUpdates()
				if writes != 1 || len(updates) != 1 {
					t.Fatalf("writes = %d (lifecycle updates %d), want exactly one guarded update", writes, len(updates))
				}
				update := updates[0]
				if update.ExpectedStatus == nil || string(*update.ExpectedStatus) != c.status ||
					update.ExpectedAssignee == nil || *update.ExpectedAssignee != c.assignee {
					t.Fatalf("update guards = status %v assignee %v, want the snapshot's %q/%q", update.ExpectedStatus, update.ExpectedAssignee, c.status, c.assignee)
				}
				if update.ExpectedVersion != nil {
					t.Fatalf("update carries a revision fence %v; the in-process http store withholds them", *update.ExpectedVersion)
				}

				if stack.emits {
					announced := 0
					for _, evt := range beadEvents(readCityJournal(t, cityPath)) {
						if evt.Subject == "gc-7" {
							if evt.Type != events.BeadUpdated {
								t.Errorf("the guarded write announced %s, want %s", evt.Type, events.BeadUpdated)
							}
							announced++
						}
					}
					if announced != 1 {
						t.Fatalf("the guarded write appended %d bead.* row(s) for gc-7, want exactly 1: it went around the emitter", announced)
					}
				}
				if stack.cached {
					cached, err := held.Get("gc-7")
					if err != nil || cached.Status != c.wantStatus || cached.Assignee != c.wantAssignee {
						t.Fatalf("cached Get = status %q assignee %q (err %v), want %q/%q: the write went around the cache", cached.Status, cached.Assignee, err, c.wantStatus, c.wantAssignee)
					}
				}
			})
		}
	}
}

// TestGuardedAssignmentStacks_ALostGuardWritesAndAnnouncesNothing is the
// guard doing its job through each stack: a claim lands after the caller's
// snapshot, the guarded update misses, nothing is written, the emitter
// announces nothing, and the release is skipped rather than clobbering it.
func TestGuardedAssignmentStacks_ALostGuardWritesAndAnnouncesNothing(t *testing.T) {
	withoutSplitStrictProjection(t)
	c := guardedAssignmentCalls()[1] // in_progress, continuation group
	for _, stack := range guardedAssignmentStacks() {
		t.Run(stack.name, func(t *testing.T) {
			native, storage := openGuardedHTTPNative(t, c)
			cityPath := t.TempDir()
			held := stack.build(t, native, cityPath)
			wb, err := held.Get("gc-7")
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			storage.mu.Lock()
			storage.row.Assignee = "worker-live"
			storage.row.RowVersion++
			storage.mu.Unlock()

			var logs bytes.Buffer
			restore := captureLogOutput(&logs)
			err = workAssignmentForStore(beads.WorkStore{Store: held}).ReleaseWorkBead(wb, "")
			restore()
			if err != nil {
				t.Fatalf("ReleaseWorkBead = %v, want nil: a release lost to a claim is skipped", err)
			}
			row, writes := storage.state()
			if writes != 0 || string(row.Status) != "in_progress" || row.Assignee != "worker-live" {
				t.Fatalf("row = status %q assignee %q writes %d, want the claim untouched", row.Status, row.Assignee, writes)
			}
			if len(storage.lifecycleUpdates()) != 0 {
				t.Fatal("a guarded update was recorded as applied")
			}
			if !strings.Contains(logs.String(), "assignment changed") {
				t.Fatalf("log output = %q, want the lost race logged as a skip", logs.String())
			}
			if rows := beadEvents(readCityJournal(t, cityPath)); len(rows) != 0 {
				t.Fatalf("a guard miss announced %d bead.* row(s), want none", len(rows))
			}
		})
	}
}

// TestGuardedAssignmentStacks_EmitterOverSQLiteAnswersAsItsAbsence pins
// the emitter's over-claim over the engine without the capability: discovery
// over the wrapper finds no guarded update, as over the bare engine; a direct
// call answers beads.ErrConditionalWriteUnsupported with nothing written or
// announced; and a release through the emitter ends exactly as it does
// through the bare engine.
func TestGuardedAssignmentStacks_EmitterOverSQLiteAnswersAsItsAbsence(t *testing.T) {
	open := func(t *testing.T) (beads.Store, beads.Bead) {
		t.Helper()
		engine, err := beads.OpenSQLiteStore(t.TempDir())
		if err != nil {
			t.Fatalf("OpenSQLiteStore: %v", err)
		}
		t.Cleanup(func() { _ = closeBeadStoreHandle(engine) })
		bead, err := engine.Create(beads.Bead{Title: "assigned work", Type: "task", Status: "open", Assignee: "worker-dead"})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return engine, bead
	}
	status := "open"
	release := beads.UpdateOpts{Status: &status, Assignee: new(string)}

	engine, bead := open(t)
	cityPath := t.TempDir()
	emitter := &emittingClassStore{Store: engine, cityPath: cityPath}
	if _, bare := beads.AssignmentGuardedUpdaterFor(engine); bare {
		t.Fatal("the SQLite engine grew UpdateIfAssignment; this row pins the emitter's over-claim over an engine that lacks it")
	}
	if found, ok := beads.AssignmentGuardedUpdaterFor(emitter); ok {
		t.Fatalf("AssignmentGuardedUpdaterFor(emitter over SQLite) = %T: discovery over the wrapper must answer as over the bare engine", found)
	}
	over, ok := beads.Store(emitter).(beads.AssignmentGuardedUpdater)
	if !ok {
		t.Fatal("the emitter does not carry UpdateIfAssignment over SQLite; the over-claim pin names it")
	}
	updated, err := over.UpdateIfAssignment(bead.ID, "open", "worker-dead", release)
	if updated || !errors.Is(err, beads.ErrConditionalWriteUnsupported) {
		t.Fatalf("UpdateIfAssignment over SQLite = (%v, %v), want (false, ErrConditionalWriteUnsupported)", updated, err)
	}
	if row, err := engine.Get(bead.ID); err != nil || row.Assignee != "worker-dead" {
		t.Fatalf("row assignee = %q (err %v), want it untouched", row.Assignee, err)
	}
	if rows := beadEvents(readCityJournal(t, cityPath)); len(rows) != 0 {
		t.Fatalf("an unsupported guarded update announced %d bead.* row(s), want none", len(rows))
	}

	viaEmitter, errEmitter := releaseAssignmentFenced(emitter, bead, release)
	bareEngine, bareBead := open(t)
	viaBare, errBare := releaseAssignmentFenced(bareEngine, bareBead, release)
	if viaEmitter != viaBare || (errEmitter == nil) != (errBare == nil) {
		t.Fatalf("release through the emitter = (%v, %v), through the bare engine = (%v, %v): the over-claim changed the outcome", viaEmitter, errEmitter, viaBare, errBare)
	}
}

// TestGuardedAssignmentOnARefusedClassReportsTheRefusal: a release through a
// class store this build must not serve fails with the refusal that names the
// remedy, not with a claim that the store cannot fence the write.
func TestGuardedAssignmentOnARefusedClassReportsTheRefusal(t *testing.T) {
	refusal := standingStorageRefusal{err: errStorageRefusedForTest{}}
	store := refusedClassStore{err: refusal}
	if _, ok := beads.AssignmentGuardedUpdaterFor(store); !ok {
		t.Fatal("the refusing class store does not carry UpdateIfAssignment")
	}
	wb := beads.Bead{ID: "gc-7", Status: "open", Assignee: "worker-dead"}
	err := workAssignmentForStore(beads.WorkStore{Store: store}).ReleaseWorkBead(wb, "")
	if !errors.Is(err, refusal) && (err == nil || !strings.Contains(err.Error(), refusal.Error())) {
		t.Fatalf("ReleaseWorkBead on a refused class = %v, want the standing refusal", err)
	}
	if beads.IsConditionalWriteUnsupported(err) {
		t.Fatalf("ReleaseWorkBead on a refused class = %v, want the refusal, not a capability verdict", err)
	}
}

func isBelow(layers []beads.Store, layer, writer beads.Store) bool {
	seenWriter := false
	for _, l := range layers {
		if l == writer {
			seenWriter = true
			continue
		}
		if l == layer {
			return seenWriter
		}
	}
	return false
}

func asGuarded(s beads.Store) beads.AssignmentGuardedUpdater {
	updater, _ := s.(beads.AssignmentGuardedUpdater)
	return updater
}
