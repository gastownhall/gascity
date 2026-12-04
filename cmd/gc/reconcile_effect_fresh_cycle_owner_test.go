package main

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// TestFreshCycleOwnerScopeMatchesAllocatorRelation pins the permitting scope
// to the allocator's owner relation (ga-6685siv2, ga-7xk753ec). The one ruled
// legacy-binding exception is characterized separately below.
func TestFreshCycleOwnerScopeMatchesAllocatorRelation(t *testing.T) {
	templated := requalifyCity("always")
	templated.Workspace.SessionTemplate = "{{.City}}-{{.Agent}}"
	renamedDefault := requalifyRenamedRowMeta()
	renamedDefault["session_name"] = requalifyBare
	bornQualified := requalifyRenamedRowMeta()
	bornQualified["session_name"] = requalifyQualifiedRuntime
	delete(bornQualified, "alias_history")
	namepool := freshWorkCfg()
	namepool.Agents[0].NamepoolNames = []string{"nux", "morsov"}
	fallback := freshWorkCfg()
	fallback.Agents[0].BindingName = "current"
	fallback.NamedSessions = []config.NamedSession{{Name: "overseer", Template: "worker", BindingName: "current"}}
	fallbackName := config.NamedSessionRuntimeName(fallback.EffectiveCityName(), fallback.Workspace, fallback.NamedSessions[0].QualifiedName())
	for _, tc := range []struct {
		name string
		cfg  *config.City
		meta map[string]string
	}{
		{"renamed under its template", templated, requalifyRenamedRowMeta()},
		{"renamed under default template", requalifyCity("always"), renamedDefault},
		{"leaf bound by second rig", requalifySecondRigCity("always"), renamedDefault},
		{"born qualified", requalifyCity("always"), bornQualified},
		{"template changed after rename", requalifyCity("always"), requalifyRenamedRowMeta()},
		{"leaf shadowed by top-level entry", requalifyShadowedCity("always"), renamedDefault},
		{"named", freshWorkCfg(), map[string]string{
			"session_name": "s-heal", "template": "worker", "configured_named_session": "true",
			"configured_named_identity": "overseer", "alias": "nux", "alias_history": "morsov",
		}},
		{"transient pool", freshWorkCfg(), map[string]string{
			"session_name": "s-heal", "template": "worker", "pool_managed": "true", "pool_slot": "1",
			"alias": "frontend/worker-1", "alias_history": "frontend/worker-0",
		}},
		{"namepool", namepool, map[string]string{
			"session_name": "s-heal", "template": "worker", "pool_managed": "true", "pool_slot": "1",
			"alias": "nux", "alias_history": "morsov",
		}},
		{"configured named fallback", fallback, map[string]string{
			"session_name": fallbackName, "template": "current.worker", "configured_named_session": "true",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for assignee, relation := range freshCycleOwnerRelations(t, tc.cfg, tc.meta) {
				if relation[0] != relation[1] {
					t.Errorf("assignee %q: ReleaseScope membership %t, allocator ownership %t", assignee, relation[0], relation[1])
				}
			}
		})
	}
}

// TestFreshCycleOwnerScopeCharacterizesLegacyBinding records the architect's
// 2026-12-04 amendment: only this runtime's own configured seat is narrow-only.
// The pin expires when ga-9m2zz0dj brings the allocator back into agreement.
func TestFreshCycleOwnerScopeCharacterizesLegacyBinding(t *testing.T) {
	cfg := freshWorkCfg()
	cfg.Agents[0].BindingName = "current"
	cfg.NamedSessions = []config.NamedSession{{Name: "overseer", Template: "worker", BindingName: "current"}}
	seat := cfg.NamedSessions[0].QualifiedName()
	meta := map[string]string{
		"session_name": config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, seat),
		"template":     "old.worker", "agent_name": "worker", "configured_named_session": "true",
	}
	sawException := false
	for assignee, relation := range freshCycleOwnerRelations(t, cfg, meta) {
		narrow, allocator := relation[0], relation[1]
		if allocator && !narrow {
			t.Errorf("allocator recognizes %q outside ReleaseScope", assignee)
		}
		if narrow && !allocator {
			if assignee != seat {
				t.Errorf("unexpected narrow-only identity %q; only this runtime's configured seat %q is allowed", assignee, seat)
			}
			sawException = sawException || assignee == seat
		}
	}
	if !sawException {
		t.Fatalf("ga-9m2zz0dj: legacy-binding exception for %q expired; promote this shape to the equality table", seat)
	}
}

// freshCycleOwnerRelations compares both relations over the same candidate
// construction for the equality table and the characterized exception.
func freshCycleOwnerRelations(t *testing.T, cfg *config.City, meta map[string]string) map[string][2]bool {
	t.Helper()
	info := sessionInfoFromBead(beads.Bead{ID: "gc-owner", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: meta})
	awake := newAwakeInputFromSnapshot(cfg, func(*config.Agent) bool { return false }, []session.Info{info}, nil, nil, nil, nil, nil, nil, nil, namedEffectNow)
	if len(awake.SessionBeads) != 1 {
		t.Fatalf("awake rows = %+v, want one session", awake.SessionBeads)
	}
	narrow := releaseScope(info, cfg).scopeIDs()
	candidates := slices.Concat(narrow, refuseScope(info, cfg).scopeIDs(), []string{
		"gc-other", "s-heal", "overseer", "nux", "morsov", "frontend/worker-1", "frontend/worker-0",
		requalifyBare, requalifyQualified, requalifyQualifiedRuntime, "test-city-" + requalifyQualifiedRuntime,
	})
	for _, ns := range awake.NamedSessions {
		candidates = append(candidates, ns.Identity)
	}
	slices.Sort(candidates)
	result := make(map[string][2]bool)
	for _, candidate := range slices.Compact(candidates) {
		if assignee := strings.TrimSpace(candidate); assignee != "" {
			result[assignee] = [2]bool{slices.Contains(narrow, assignee), sessionAssigneeMatches(awake.NamedSessions, awake.SessionBeads[0], assignee)}
		}
	}
	return result
}

// TestFreshCycleAnchorOwnerScope checks permitting ownership separately from
// Q1/Q3's wide refusal scope. Every row reaches the single live anchor read;
// the previous bead closed during this incarnation and no claim masks it.
func TestFreshCycleAnchorOwnerScope(t *testing.T) {
	namepool := freshWorkCfg()
	namepool.Agents[0].NamepoolNames = []string{"nux", "morsov"}
	singleton := freshWorkCfg()
	singleton.Agents[0].MaxActiveSessions = intPtr(1)
	legacy := freshWorkCfg()
	legacy.Agents[0].BindingName = "current"
	legacy.NamedSessions = []config.NamedSession{{Name: "overseer", Template: "worker", BindingName: "current"}}
	legacySeat := legacy.NamedSessions[0].QualifiedName()
	legacyName := config.NamedSessionRuntimeName(legacy.EffectiveCityName(), legacy.Workspace, legacySeat)
	for _, seat := range []struct {
		name string
		cfg  *config.City
		meta []string
		in   []string
		out  []string
	}{
		{
			"named", freshWorkCfg(),
			[]string{"configured_named_session", "true", "configured_named_identity", "overseer", "alias", "nux", "alias_history", "morsov"},
			[]string{"s-heal", "overseer", "nux", "  overseer \n"},
			[]string{"morsov", "gc-other", "", " \t\n"},
		},
		{
			"transient pool", freshWorkCfg(),
			[]string{"pool_managed", "true", "pool_slot", "1", "alias", "frontend/worker-1", "alias_history", "frontend/worker-0"},
			[]string{"s-heal"},
			[]string{"frontend/worker-1", "frontend/worker-0", "gc-other", ""},
		},
		{
			"namepool", namepool,
			[]string{"pool_managed", "true", "pool_slot", "1", "alias", "nux", "alias_history", "morsov"},
			[]string{"s-heal", "nux"},
			[]string{"morsov", "gc-other", ""},
		},
		{
			"canonical singleton", singleton,
			[]string{"pool_managed", "true", "pool_slot", "1", "alias", "worker", "alias_history", "retired"},
			[]string{"s-heal", "worker"},
			[]string{"retired", "gc-other", ""},
		},
		{
			"pool without slot", freshWorkCfg(),
			[]string{"pool_managed", "true", "alias", "nux", "alias_history", "morsov"},
			[]string{"s-heal", "nux"},
			[]string{"morsov", "gc-other", ""},
		},
		// The architect's 2026-12-04 ruling permits the legacy seat's own
		// configured identity even while the allocator mirror lacks it.
		{
			"configured named legacy binding", legacy,
			[]string{"session_name", legacyName, "template", "old.worker", "agent_name", "worker", "configured_named_session", "true"},
			[]string{legacyName, legacySeat},
			[]string{"gc-other", "", " \t\n", "overseer", "current.worker"},
		},
	} {
		t.Run(seat.name, func(t *testing.T) {
			t.Run("session ID", func(t *testing.T) {
				f := newFreshWork(t, seat.meta...)
				freshCycleOwnerConfig(f, seat.cfg)
				assertFreshCycleOwner(t, f, f.id(), false)
			})
			for _, group := range []struct {
				name   string
				owners []string
				refuse bool
			}{{"owned", seat.in, false}, {"released or reassigned", seat.out, true}} {
				for _, owner := range group.owners {
					t.Run(group.name+"/"+owner, func(t *testing.T) {
						f := newFreshWork(t, seat.meta...)
						freshCycleOwnerConfig(f, seat.cfg)
						assertFreshCycleOwner(t, f, owner, group.refuse)
					})
				}
			}
		})
	}
	for _, tc := range []struct {
		name string
		cfg  *config.City
	}{{"nil config", nil}, {"unresolvable agent", &config.City{}}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFreshWork(t, "pool_managed", "true", "pool_slot", "1", "alias", "frontend/worker-1")
			freshCycleOwnerConfig(f, tc.cfg)
			assertFreshCycleOwner(t, f, "frontend/worker-1", true)
		})
	}
}

// freshCycleOwnerConfig preserves freshCase's live-own-runtime premise for
// a configured named seat with a different runtime name.
func freshCycleOwnerConfig(f *freshWork, cfg *config.City) {
	f.cfg = cfg
	f.wire()
	name := f.c.w.Census.Rows[f.c.k].Info.SessionName
	id := runtimeIdentity{Known: true, SessionID: f.id(), Epoch: "3", Token: "tok-3"}
	f.c.w.Obs = newObserveCache().publish(censusNow, map[string]InventoryAttrs{name: {DeadKnown: true, Identity: id}}, completeBackend("tmux", name))
}

func assertFreshCycleOwner(t *testing.T, f *freshWork, owner string, refuse bool) {
	t.Helper()
	f.set("gw-new", beads.UpdateOpts{Assignee: ptr(owner)})
	got := noPanic(t, owner, f.verdict())
	if got.refused != refuse || got.err != nil {
		t.Errorf("anchor owner %q: step %+v, probe err %v; want refused %t", owner, got.step, got.err, refuse)
	}
	if calls := f.log.all(); freshCycleReadKinds(calls) != "previous,scan,anchor" {
		t.Fatalf("reads %v, want previous,scan,anchor exactly once", calls)
	}
}

// TestFreshCycleAnchorOwnerChangesAfterView keeps the same allocation and
// reads across release, reassignment, and reacquisition on both topologies.
func TestFreshCycleAnchorOwnerChangesAfterView(t *testing.T) {
	for _, shape := range workShapes {
		t.Run(shape, func(t *testing.T) {
			f := newFreshWork(t)
			if shape == "split" {
				registerWorkShapeWith(t, f.c.w.CityPath, shape, f.c.store, loggedStore{Store: f.work, log: f.log})
			}
			f.wire()
			v, reads := f.view()
			for _, tc := range []struct {
				name, owner string
				refuse      bool
			}{{"still owned", f.id(), false}, {"released", "", true}, {"reassigned", "gc-other", true}, {"reacquired", f.id(), false}} {
				t.Run(tc.name, func(t *testing.T) {
					f.set("gw-new", beads.UpdateOpts{Assignee: ptr(tc.owner)})
					mark := len(f.log.all())
					got := noPanic(t, tc.name, decideFresh(v, reads))
					if got.refused != tc.refuse || got.err != nil {
						t.Errorf("step %+v, probe err %v; want refused %t", got.step, got.err, tc.refuse)
					}
					if calls := f.log.all()[mark:]; freshCycleReadKinds(calls) != "previous,scan,anchor" {
						t.Fatalf("reads %v, want previous,scan,anchor exactly once", calls)
					}
				})
			}
		})
	}
}

// ownerReleaseOnGet releases the backing anchor just before the single live
// anchor read. Releasing before the probe lets Q1's live open scan refresh
// the cache, which would hide a cached-anchor regression in this fixture.
type ownerReleaseOnGet struct {
	beads.Store
	release func()
}

// Get releases the anchor immediately before reading its backing row.
func (s ownerReleaseOnGet) Get(id string) (beads.Bead, error) {
	if id == "gw-new" {
		s.release()
	}
	return s.Store.Get(id)
}

// TestFreshCycleAnchorOwnerBypassesPrimedCache releases after Q1's scan so
// the cache is still stale when the anchor is read. A cached read cannot
// reach the release seam; a second live read appears twice in the log.
func TestFreshCycleAnchorOwnerBypassesPrimedCache(t *testing.T) {
	for _, shape := range workShapes {
		t.Run(shape, func(t *testing.T) {
			f := newFreshWork(t)
			released := false
			backing := ownerReleaseOnGet{Store: f.work, release: func() {
				f.set("gw-new", beads.UpdateOpts{Assignee: ptr("")})
				released = true
			}}
			cache := beads.NewCachingStoreForTest(loggedStore{Store: backing, log: f.log}, nil)
			if err := cache.Prime(context.Background()); err != nil {
				t.Fatal(err)
			}
			if shape == "split" {
				registerWorkShapeWith(t, f.c.w.CityPath, shape, f.c.store, cache)
			}
			// Keep the cache outermost: logging above it hides Handles/LiveFor.
			f.c.w.WorkLegs = testWorkLegs(f.c.w.CityPath, f.cfg, cache, nil)
			v, reads := f.view()
			cached, err := cache.Get("gw-new")
			if err != nil || cached.Assignee != f.id() {
				t.Fatalf("cache precondition: owner %q, err %v; want stale owner %q", cached.Assignee, err, f.id())
			}
			mark := len(f.log.all())
			got := noPanic(t, "backing release", decideFresh(v, reads))
			if !released {
				t.Error("anchor read never reached the backing release seam")
			}
			if !got.refused || got.err != nil {
				t.Errorf("step %+v, probe err %v; want %s", got.step, got.err, causeFreshCycleDefer)
			}
			if calls := f.log.all()[mark:]; freshCycleReadKinds(calls) != "previous,scan,anchor" {
				t.Fatalf("backing reads %v, want previous,scan,anchor exactly once", calls)
			}
			if cached, err := cache.Get("gw-new"); err != nil || cached.Assignee != f.id() {
				t.Fatalf("cache no longer stale at the ownership read: owner %q, err %v", cached.Assignee, err)
			}
		})
	}
}

// TestFreshCycleAnchorOwnerRefusalHasNoEffects pairs each refusal with a
// live owned control that actually stops. A refusal changes no session key
// and makes no runtime mutation, including before the decision.
func TestFreshCycleAnchorOwnerRefusalHasNoEffects(t *testing.T) {
	for _, tc := range []struct {
		name, owner string
		refuse      bool
	}{{name: "owned control"}, {"released", "", true}, {"reassigned", "gc-other", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFreshWork(t, "session_key", "keep-key")
			owner := tc.owner
			if !tc.refuse {
				owner = f.id()
			}
			sp := runtime.NewFake()
			startRuntime(t, sp, "s-heal", map[string]string{"GC_SESSION_ID": f.id(), "GC_INSTANCE_TOKEN": "tok-3", "GC_RUNTIME_EPOCH": "3"})
			provider := runtime.NewFakeProfile(runtime.ProfileTmux, runtime.FullFake{Fake: sp})
			mark := len(sp.SnapshotCalls())
			before := withoutLeaseKeys(maps.Clone(f.c.meta(t)))
			// Release after the pass decides, leaving its assigned snapshot.
			f.c.before = func() { f.set("gw-new", beads.UpdateOpts{Assignee: ptr(owner)}) }
			it, settled := f.c.run(t, provider, nil)
			if it.Reason != decideFreshCycle {
				t.Fatalf("intent %+v, want fresh cycle", it)
			}
			if !tc.refuse {
				if settled.Outcome != settledLanded || sp.CountCalls("Stop", "s-heal") != 1 {
					t.Fatalf("control: settlement %+v, calls %+v; want one landed Stop", settled, sp.SnapshotCalls()[mark:])
				}
				return
			}
			if settled.Outcome != settledRefused || settled.Cause != causeFreshCycleDefer {
				t.Errorf("settlement %+v; want refused %s", settled, causeFreshCycleDefer)
			}
			for _, call := range sp.SnapshotCalls()[mark:] {
				switch call.Method {
				case "GetMeta", "GetAllEnvironment", "IsRunning", "IsAttached", "IsAttachedWithError", "ProcessAlive", "Pending", "ObserveLivenessSince", "ObserveLivenessWithError":
				default:
					t.Errorf("runtime mutation during refusal: %+v", call)
				}
			}
			after := f.c.meta(t)
			// Taking/releasing the existing runtime lease advances its epoch.
			// Every domain key must match, and no lease holder may leak.
			for k, value := range after {
				if strings.HasPrefix(k, "runtime_lease_") && k != session.RuntimeLeaseEpochKey && value != "" {
					t.Errorf("lease key %q still held: %q", k, value)
				}
			}
			if domain := withoutLeaseKeys(after); !maps.Equal(before, domain) {
				t.Errorf("session metadata changed: before %v, after %v", before, domain)
			}
			if calls := f.log.all(); freshCycleReadKinds(calls) != "previous,scan,anchor" {
				t.Errorf("reads %v, want previous,scan,anchor exactly once", calls)
			}
		})
	}
}
