package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// TestFreshCycleOwnerScopeMatchesAllocatorRelation pins the permitting scope
// to the allocator's owner relation (ga-6685siv2, ga-7xk753ec). A disagreement
// needs an architecture ruling before the fresh-cycle guard can use it.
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
		{"configured named legacy binding", fallback, map[string]string{
			"session_name": fallbackName, "template": "old.worker", "agent_name": "worker", "configured_named_session": "true",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := sessionInfoFromBead(beads.Bead{ID: "gc-owner", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: tc.meta})
			awake := newAwakeInputFromSnapshot(tc.cfg, func(*config.Agent) bool { return false }, []session.Info{info}, nil, nil, nil, nil, nil, nil, nil, namedEffectNow)
			if len(awake.SessionBeads) != 1 {
				t.Fatalf("awake rows = %+v, want one session", awake.SessionBeads)
			}
			narrow := releaseScope(info, tc.cfg).scopeIDs()
			candidates := slices.Concat(narrow, refuseScope(info, tc.cfg).scopeIDs(), []string{
				"gc-other", "s-heal", "overseer", "nux", "morsov", "frontend/worker-1", "frontend/worker-0",
				requalifyBare, requalifyQualified, requalifyQualifiedRuntime, "test-city-" + requalifyQualifiedRuntime,
			})
			for _, ns := range awake.NamedSessions {
				candidates = append(candidates, ns.Identity)
			}
			slices.Sort(candidates)
			for _, candidate := range slices.Compact(candidates) {
				assignee := strings.TrimSpace(candidate)
				if assignee == "" {
					continue // released anchors are a separate refusing boundary
				}
				want := sessionAssigneeMatches(awake.NamedSessions, awake.SessionBeads[0], assignee)
				if got := slices.Contains(narrow, assignee); got != want {
					t.Errorf("assignee %q: ReleaseScope membership %t, allocator ownership %t; narrow=%v awake=%+v named=%+v", assignee, got, want, narrow, awake.SessionBeads[0], awake.NamedSessions)
				}
			}
		})
	}
}
