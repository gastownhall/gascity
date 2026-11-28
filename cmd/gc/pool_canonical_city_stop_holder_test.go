package main

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// canonicalCityStopHolderInfo is a persistent canonical-singleton pool row
// left asleep by a city stop: it still names the pool's canonical identity,
// so a fresh create of that identity is refused while it stays open.
func canonicalCityStopHolderInfo(template string) session.Info {
	return session.Info{
		ID:                  "session-city-stop-holder",
		Template:            template,
		AgentName:           template,
		SessionNameMetadata: strings.ReplaceAll(template, "/", "--"),
		PoolManaged:         true,
		MetadataState:       "asleep",
		SleepReason:         string(session.SleepReasonCityStop),
	}
}

// Covers AC-1: a persistent canonical-singleton pool's city-stop sleeper is
// reusable, so selection takes the identity back instead of planning a fresh
// create the canonical claim refuses. Every other exclusion still applies.
func TestReusablePoolSessionInfo_PersistentCanonicalCityStopHolderIsReusable(t *testing.T) {
	t.Parallel()

	singleton := &config.Agent{Name: "worker", Dir: "repo", MaxActiveSessions: intPtr(1)}
	template := singleton.QualifiedName()
	holder := canonicalCityStopHolderInfo(template)

	if !reusablePoolSessionInfo(&agentBuildParams{}, singleton, template, holder, nil) {
		t.Fatalf("persistent canonical city-stop holder not reusable; its identity stays held forever (session %s)", holder.ID)
	}
	for label, ident := range map[string]func(*session.Info){
		"alias": func(i *session.Info) { i.AgentName, i.Alias = "", template },
		"title": func(i *session.Info) { i.AgentName, i.Title = "", template },
		"label": func(i *session.Info) { i.AgentName, i.Labels = "", []string{"agent:" + template} },
	} {
		row := holder
		ident(&row)
		if !reusablePoolSessionInfo(&agentBuildParams{}, singleton, template, row, nil) {
			t.Errorf("%s-identified canonical city-stop holder not reusable", label)
		}
	}

	refused := map[string]struct {
		agent *config.Agent
		row   func(session.Info) session.Info
		bp    *agentBuildParams
	}{
		"expanding pool": {
			agent: &config.Agent{Name: "worker", Dir: "repo", MaxActiveSessions: intPtr(3)},
			row:   func(i session.Info) session.Info { return i },
		},
		"unlimited pool": {
			agent: &config.Agent{Name: "worker", Dir: "repo"},
			row:   func(i session.Info) session.Info { return i },
		},
		"namepool singleton": {
			agent: &config.Agent{Name: "worker", Dir: "repo", MaxActiveSessions: intPtr(1), NamepoolNames: []string{"furiosa"}},
			row:   func(i session.Info) session.Info { return i },
		},
		"noncanonical row": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.AgentName = template + "-1"
				return i
			},
		},
		"idle sleeper": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SleepReason = string(session.SleepReasonIdle)
				return i
			},
		},
		"idle-timeout sleeper": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SleepReason = string(session.SleepReasonIdleTimeout)
				return i
			},
		},
		"drained": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SleepReason = "drained"
				return i
			},
		},
		"manual": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SessionOrigin = "manual"
				return i
			},
		},
		"named": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.ConfiguredNamedIdentity = template
				i.ConfiguredNamedSession = true
				return i
			},
		},
		"assigned work under alias": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.Alias = template
				return i
			},
			bp: &agentBuildParams{assignedWorkBeads: []beads.Bead{{ID: "w-1", Status: "in_progress", Assignee: template}}},
		},
		"assigned work under session name": {
			agent: singleton,
			row:   func(i session.Info) session.Info { return i },
			bp:    &agentBuildParams{assignedWorkBeads: []beads.Bead{{ID: "w-1", Status: "open", Assignee: holder.SessionNameMetadata}}},
		},
	}
	for label, tc := range refused {
		bp := tc.bp
		if bp == nil {
			bp = &agentBuildParams{}
		}
		if reusablePoolSessionInfo(bp, tc.agent, tc.agent.QualifiedName(), tc.row(holder), nil) {
			t.Errorf("%s: reusable, want refused: the carve-out is the canonical singleton's no-work city-stop sleeper only", label)
		}
	}
	if reusablePoolSessionInfo(&agentBuildParams{}, singleton, template, holder, map[string]bool{holder.ID: true}) {
		t.Errorf("used holder reusable, want refused")
	}
}

// Covers AC-1: v2 realization of a persistent canonical singleton with
// positive demand selects its city-stop sleeper rather than planning a fresh
// create that the canonical claim refuses as name-unavailable.
func TestAllocator_CanonicalCityStopHolderSelectedNotReminted(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{allocPoolAgent("worker", 1)}}
	name := singletonRuntimeName(t, cfg, "worker")
	holder := sessionRow("gc-1", "template", "worker", "state", "asleep", "sleep_reason", "city-stop",
		"pool_managed", "true", "session_name", name, "agent_name", "worker", "generation", "1")
	d := newAllocFixture(t, cfg).sessions(holder).demand("worker", "w-1").decide()
	if len(d.Plans) != 0 {
		t.Fatalf("plans = %+v, want none: the holder keeps the canonical identity", d.Plans)
	}
	if traceHas(d, gateNoSlot) {
		t.Fatalf("trace %v: the holder was refused as a fresh-name collision", d.Trace)
	}
	if e := entryOf(t, d, "gc-1"); !e.InDesired {
		t.Fatalf("holder = %s/%s indesired=%v, want selected (entries %v, trace %v)", e.Desired, e.Reason, e.InDesired, entryIDs(d), d.Trace)
	}
}
