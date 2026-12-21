package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// wakeVerdictDeps are the reads wakeWillNotStart needs beyond the row.
type wakeVerdictDeps struct {
	cfg       *config.City
	cityPath  string
	sessFront *sessionpkg.Store // startup-health episodes
	sp        runtime.Provider  // the sleep policy's capability
	// work and rigStores (opened only when needed) read assigned work, which
	// overrides an idle latch. No work store never refuses on it.
	work      cityWorkLeg
	rigStores func() map[string]beads.Store
	// runsV2 reports the controller's latched mode, read only for a row whose
	// respawn circuit is open: v2 never reads or clears the circuit, so under
	// v2 a stale open circuit refuses nothing. Nil is legacy.
	runsV2 func() bool
}

// wakeWillNotStart is CONTRACT v5.9 D8 7(a)'s one will-not-start predicate,
// shared by `gc session wake` and the API wake (ARCH-RESTRUCTURE R3's
// WakeVerdict): why the controller will not start info's session on its
// recorded explicit wake, or "" when it will. info is the row after the wake
// was recorded. A row in a state the controller skips is refused first, with
// or without a city config (the wakes refuse such a row before recording
// anything; this answers a row whose state changed under the wake). It
// refuses only on gates that outlive the wake; a gate it cannot read (a work
// store, a dynamic provider or capacity gate) never refuses. certain is false
// when it does not refuse but cannot tell: a controller pool seat starts only
// for pool demand, which it cannot see (legacy drops a seat without demand
// whatever its pin).
func wakeWillNotStart(info sessionpkg.Info, d wakeVerdictDeps, now time.Time) (why string, certain bool) {
	if why := unknownStateRefusal(info); why != "" {
		return why, true
	}
	if d.cfg == nil {
		return "", true
	}
	agent := sessionWakeResolveAgentInfo(info, d.cfg)
	if agent == nil {
		return fmt.Sprintf("no configured agent runs its template %q", info.Template), true
	}
	pinned := strings.TrimSpace(info.PinAwake) != ""
	controllerPool := (info.PoolManaged || strings.TrimSpace(info.PoolSlot) != "") &&
		!isManualSessionInfoForAgent(info, agent) && !isNamedSessionInfo(info)
	certain = !controllerPool
	if why := wakeGateRefusal(info, d, agent, controllerPool); why != "" {
		return why, true
	}
	if name := info.SessionNameMetadata; name != "" && d.sessFront != nil {
		if ep, err := d.sessFront.LoadStartupHealthEpisode(startupHealthEpisodeKey(info, name)); err == nil {
			if why := startupHoldRefusal(ep, info, now); why != "" {
				return why, true
			}
		}
	}
	policy := resolveSessionSleepPolicyInfo(info, d.cfg, d.sp)
	// The idle latch yields to pin_awake, to the explicit wake just recorded
	// while no sleep intent outranks it (the reconciler's demand override,
	// wakeDemandOverridesSleepSuppression, starts the session on it), to
	// assigned work, and (for a non-interactive policy) to pool demand, which
	// this read cannot see.
	if pinned || d.work.store == nil || policy.Class == config.SessionSleepNonInteractive ||
		(explicitWakePendingInfo(info) && explicitSleepIntentInfo(info) == "") ||
		!configWakeSuppressedInfo(info, policy, d.sp, clock.Real{}) {
		return "", certain
	}
	legs := workLegsFromCensus(d.cityPath, d.cfg, d.work, d.rigStores())
	if work, err := sessionHasAwakeAssignedWorkForReachableStore(seatWorkFor(legs, releaseScope(info, d.cfg)), info); err != nil || work {
		return "", certain
	}
	return "its idle sleep policy holds it asleep until work or demand wakes it; send with `resume: true` (or `gc session attach`) to start it now", true
}

// wakeGateRefusal is wakeWillNotStart's arm for the gates on the session, its
// agent and its city that outlive the wake: why one holds the session (a
// dependency-only session, a suspended city, rig or agent, a demand-only
// singleton, a drained seat of a controller pool, an abandoned create, or an
// open respawn circuit under legacy), or "" when none does.
func wakeGateRefusal(info sessionpkg.Info, d wakeVerdictDeps, agent *config.Agent, controllerPool bool) string {
	switch scope, name, suspended := agentSuspensionCauseWith(d.cfg, d.cityPath, agent, loadSuspensionStateBestEffort(d.cityPath)); {
	case info.DependencyOnly:
		return "it is a dependency-only session; it starts with its dependents"
	case suspended && scope == "city":
		return "the city is suspended; run `gc resume`"
	case suspended:
		if scope == "agent" {
			name = resumableAgentName(d.cfg, agent)
		}
		return fmt.Sprintf("%s %q is suspended; run `gc %s resume %s`", scope, name, scope, name)
	case sessionpkg.DemandOnlySingletonWakeRefused(d.cfg, agent, info):
		return sessionpkg.DemandOnlySingletonExplanation(agent.QualifiedName())
	case controllerPool && isDrainedSessionInfo(info):
		return "it is a drained pool seat; the pool restarts seats only for demand"
	case sessionWakeCreateAbandonedInfo(info, d.cfg.Session.StartupTimeoutDuration()):
		return "its create never completed; use `gc session close` to release the slot"
	case info.SessionCircuitState == sessionpkg.SessionCircuitStateOpen && (d.runsV2 == nil || !d.runsV2()):
		return fmt.Sprintf("its respawn circuit breaker is open; `gc session reset %s` clears it", info.ID)
	}
	return ""
}

// startupHoldRefusal is wakeWillNotStart's arm for the session's
// startup-health episode ep: why the episode's hold, as both reconcilers'
// start gates read it for info (startupHoldUntil), keeps the session from
// starting at now, naming the quarantine or the retry backoff, whichever ends
// later, or "" when no hold applies.
func startupHoldRefusal(ep sessionpkg.StartupHealthEpisode, info sessionpkg.Info, now time.Time) string {
	hold := startupHoldUntil(ep, info)
	if !hold.After(now) {
		return ""
	}
	what := "quarantine"
	if ep.BackoffUntil.After(ep.QuarantinedUntil) {
		what = "retry backoff"
	}
	return fmt.Sprintf("its startup-health %s holds it until %s", what, hold.UTC().Format(time.RFC3339))
}

// resumableAgentName is the agent `gc agent resume` resumes for agent, a
// session's agent as sessionWakeResolveAgentInfo resolves it: its qualified
// name, or, for the rig-stamped copy of a generic scope="rig" agent, which no
// configured agent matches, the generic agent's, the template that serves
// every rig. The API names a per-rig instance's template the same way
// (rigTemplateInstance) and refuses to edit the instance.
func resumableAgentName(cfg *config.City, agent *config.Agent) string {
	name := agent.QualifiedName()
	if findAgentByTemplate(cfg, name) != nil {
		return name
	}
	template := *agent
	template.Dir = ""
	return template.QualifiedName()
}

// WakeStartRefusal is api.WakeStartRefuser over wakeWillNotStart.
func (cs *controllerState) WakeStartRefusal(info sessionpkg.Info) (string, bool) {
	return wakeWillNotStart(info, wakeVerdictDeps{
		cfg: cs.Config(), cityPath: cs.CityPath(), sessFront: sessionpkg.NewStore(cs.Stores().Sessions()),
		sp: cs.SessionProvider(), work: cityWorkLegOf(cs.cityWorkStore()), rigStores: cs.wakeRigStores,
		runsV2: cs.wakeOf().runsV2,
	}, time.Now())
}

// wakeRigStores is the controller's rig stores without the city's, as
// CityRuntime.rigBeadStores hands the reconciler's assigned-work read.
//
// residency:allow — returns a copy of the controller's own snapshot; it opens
// no store and resolves no bead.
func (cs *controllerState) wakeRigStores() map[string]beads.Store {
	stores := cs.BeadStores() // residency:allow — the controller's own snapshot, handed to workLegsFromCensus, which plans the legs
	delete(stores, cs.cityName)
	return stores
}

var _ api.WakeStartRefuser = (*controllerState)(nil)
