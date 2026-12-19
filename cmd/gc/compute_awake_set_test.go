package main

import (
	"strconv"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

var now = time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

func assertAwake(t *testing.T, result map[string]AwakeDecision, sessionName string) {
	t.Helper()
	d, ok := result[sessionName]
	if !ok {
		t.Errorf("session %q not in result", sessionName)
		return
	}
	if !d.ShouldWake {
		t.Errorf("session %q should be awake but isn't (reason: %s)", sessionName, d.Reason)
	}
}

func assertAsleep(t *testing.T, result map[string]AwakeDecision, sessionName string) {
	t.Helper()
	d, ok := result[sessionName]
	if !ok {
		return // not in result = not awake = correct
	}
	if d.ShouldWake {
		t.Errorf("session %q should be asleep but is awake (reason: %s)", sessionName, d.Reason)
	}
}

func assertReason(t *testing.T, result map[string]AwakeDecision, sessionName, wantReason string) {
	t.Helper()
	d, ok := result[sessionName]
	if !ok {
		t.Errorf("session %q not in result", sessionName)
		return
	}
	if d.Reason != wantReason {
		t.Errorf("session %q reason = %q, want %q", sessionName, d.Reason, wantReason)
	}
}

// ---------------------------------------------------------------------------
// Named session (always)
// ---------------------------------------------------------------------------

func TestNamedAlways_AsleepWakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep", NamedIdentity: "deacon"}},
		Now:           now,
	})
	assertAwake(t, result, "deacon")
}

func TestNamedAlways_DrainedCompatibilityStateStillWakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{{
			ID:            "mc-1",
			SessionName:   "deacon",
			Template:      "deacon",
			State:         "asleep",
			NamedIdentity: "deacon",
			Drained:       true,
		}},
		Now: now,
	})
	assertAwake(t, result, "deacon")
	assertReason(t, result, "deacon", "named-always")
}

func TestNamedAlways_ActiveStaysAwake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:          []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions:   []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads:    []AwakeSessionBead{{ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "active", NamedIdentity: "deacon"}},
		RunningSessions: map[string]bool{"deacon": true},
		Now:             now,
	})
	assertAwake(t, result, "deacon")
}

func TestNamedAlways_NoBead(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{},
		Now:           now,
	})
	if len(result) != 0 {
		t.Errorf("expected empty result (no beads), got %d", len(result))
	}
}

func TestNamedAlways_Quarantined(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep",
			NamedIdentity: "deacon", QuarantinedUntil: now.Add(5 * time.Minute),
		}},
		Now: now,
	})
	assertAsleep(t, result, "deacon")
}

// TestNamedAlways_MissingConfiguredIdentityWakesViaRuntimeNameFallback pins
// the #1493 fallback: a configured_named_session bead whose NamedIdentity is
// missing must still wake when its SessionName matches the deterministic
// runtime name AND its Template matches the configured ns.Template.
func TestNamedAlways_MissingConfiguredIdentityWakesViaRuntimeNameFallback(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{
			Identity:    "hello-world/refinery",
			Template:    "hello-world/refinery",
			Mode:        "always",
			RuntimeName: "hello-world--refinery",
		}},
		SessionBeads: []AwakeSessionBead{{
			ID:                     "mc-1",
			SessionName:            "hello-world--refinery",
			Template:               "hello-world/refinery",
			State:                  "asleep",
			ConfiguredNamedSession: true,
			// NamedIdentity intentionally empty — exercises the fallback path.
		}},
		Now: now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "named-always")
}

// TestNamedAlways_MissingConfiguredIdentityIgnoredForUnrelatedTemplate pins
// the guard rail on the #1493 fallback: it must NOT match a bead whose
// template diverges from the configured ns.Template (avoids surfacing
// unrelated beads as the named-session owner).
func TestNamedAlways_MissingConfiguredIdentityIgnoredForUnrelatedTemplate(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{
			Identity:    "hello-world/refinery",
			Template:    "hello-world/refinery",
			Mode:        "always",
			RuntimeName: "hello-world--refinery",
		}},
		SessionBeads: []AwakeSessionBead{{
			ID:                     "mc-1",
			SessionName:            "hello-world--refinery",
			Template:               "hello-world/something-else", // mismatched template
			State:                  "asleep",
			ConfiguredNamedSession: true,
		}},
		Now: now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

// TestNamedAlways_RequalifiedBareRowWakesAsTheNamedSession pins the #5957
// requalification fallback: after a top-level named session is requalified to
// dir/binding form, its live bead still carries the prior bare identity and
// session name, and neither matches the qualified identity or runtime name.
// The bead is the session's runtime — awake under its own session name, with
// no entry minted under the qualified runtime name.
func TestNamedAlways_RequalifiedBareRowWakesAsTheNamedSession(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "contentbuild/lane.golden-hon"}},
		NamedSessions: []AwakeNamedSession{{
			Identity:     "contentbuild/lane.golden-hon",
			Template:     "contentbuild/lane.golden-hon",
			Mode:         "always",
			RuntimeName:  "contentbuild--lane__golden-hon",
			BareIdentity: "golden-hon",
		}},
		SessionBeads: []AwakeSessionBead{{
			ID:                     "mc-1",
			SessionName:            "golden-hon",
			Template:               "golden-hon", // the pre-adopt template; requalification is what changed it
			State:                  "asleep",
			NamedIdentity:          "golden-hon",
			ConfiguredNamedSession: true,
		}},
		Now: now,
	})
	assertAwake(t, result, "golden-hon")
	assertReason(t, result, "golden-hon", "named-always")
	if _, ok := result["contentbuild--lane__golden-hon"]; ok {
		t.Errorf("an entry was added for %q beside the live bare row", "contentbuild--lane__golden-hon")
	}
}

// TestNamedAlways_AmbiguousLeafDoesNotResolveTheBareRow is the #5957
// ambiguity guard: when the bare leaf maps to two configured named sessions,
// the bridge leaves BareIdentity empty on both entries and the bare bead is
// resolved by neither — the config, not the awake set, decides uniqueness.
func TestNamedAlways_AmbiguousLeafDoesNotResolveTheBareRow(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "contentbuild/lane.golden-hon"}, {QualifiedName: "contentbuild/ops.golden-hon"}},
		NamedSessions: []AwakeNamedSession{
			{Identity: "contentbuild/lane.golden-hon", Template: "contentbuild/lane.golden-hon", Mode: "always", RuntimeName: "contentbuild--lane__golden-hon"},
			{Identity: "contentbuild/ops.golden-hon", Template: "contentbuild/ops.golden-hon", Mode: "always", RuntimeName: "contentbuild--ops__golden-hon"},
		},
		SessionBeads: []AwakeSessionBead{{
			ID:                     "mc-1",
			SessionName:            "golden-hon",
			Template:               "golden-hon",
			State:                  "asleep",
			NamedIdentity:          "golden-hon",
			ConfiguredNamedSession: true,
		}},
		Now: now,
	})
	assertAsleep(t, result, "golden-hon")
}

// TestNamedOnDemand_RequalifiedRowBareClaimVetoesIdleSleep pins the #5957
// ownership half: a row renamed in place still owns the work claimed under the
// bare identity it was renamed from (RequalifiedFrom). A blocked in_progress
// claim under that form keeps the running on_demand seat out of idle sleep —
// the veto a claim under the qualified identity gets — even under a
// session_template that keeps session_name off the bare form. A born-qualified
// row never claims the bare form, so the same claim does not hold it.
func TestNamedOnDemand_RequalifiedRowBareClaimVetoesIdleSleep(t *testing.T) {
	idleSince := now.Add(-(defaultOnDemandIdleTimeout + time.Minute))
	input := func(requalifiedFrom string) AwakeInput {
		return AwakeInput{
			Agents: []AwakeAgent{{QualifiedName: "contentbuild/lane.golden-hon"}},
			NamedSessions: []AwakeNamedSession{{
				Identity:     "contentbuild/lane.golden-hon",
				Template:     "contentbuild/lane.golden-hon",
				Mode:         "on_demand",
				RuntimeName:  "test-city-contentbuild--lane__golden-hon",
				BareIdentity: "golden-hon",
			}},
			SessionBeads: []AwakeSessionBead{{
				ID:                     "mc-1",
				SessionName:            "test-city-golden-hon",
				Template:               "contentbuild/lane.golden-hon",
				State:                  "active",
				NamedIdentity:          "contentbuild/lane.golden-hon",
				Alias:                  "contentbuild/lane.golden-hon",
				RequalifiedFrom:        requalifiedFrom,
				ConfiguredNamedSession: true,
				IdleSince:              idleSince,
			}},
			WorkBeads:       []AwakeWorkBead{{ID: "hw-1", Assignee: "golden-hon", Status: "in_progress", Blocked: true}},
			RunningSessions: map[string]bool{"test-city-golden-hon": true},
			Now:             now,
		}
	}
	renamed := computeAwakeSetChecked(t, input("golden-hon"))
	assertAwake(t, renamed, "test-city-golden-hon")
	assertReason(t, renamed, "test-city-golden-hon", "on-demand:running")
	assertAsleep(t, computeAwakeSetChecked(t, input("")), "test-city-golden-hon")
}

func TestNamedOnDemand_MissingConfiguredIdentityAssignedWorkVetoesIdleSleep(t *testing.T) {
	idleSince := now.Add(-(defaultOnDemandIdleTimeout + time.Minute))
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/worker"}},
		NamedSessions: []AwakeNamedSession{{
			Identity:    "hello-world/refinery",
			Template:    "hello-world/worker",
			Mode:        "on_demand",
			RuntimeName: "hello-world--refinery",
		}},
		SessionBeads: []AwakeSessionBead{{
			ID:                     "mc-1",
			SessionName:            "hello-world--refinery",
			Template:               "hello-world/worker",
			State:                  "active",
			ConfiguredNamedSession: true,
			IdleSince:              idleSince,
			// NamedIdentity intentionally empty — exercises the fallback path.
		}},
		WorkBeads:       []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "in_progress"}},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "assigned-work")
}

// TestConfiguredNamedSessionExcludedFromPoolCandidatesEvenWhenIdentityMissing
// guards the defensive fix from copilot review on PR #2034: a bead with
// ConfiguredNamedSession=true but NamedIdentity="" must NOT be treated as a
// generic pool candidate. The runtime-name fallback in namedSessionMatches
// already recognizes such beads as named, so the pool-candidate collectors
// (collectActiveBeads / collectCreatingBeads) must also exclude them — else
// a configured named session could be woken by template scale_check demand,
// re-introducing the #1493 failure shape from a different direction.
func TestConfiguredNamedSessionExcludedFromPoolCandidatesEvenWhenIdentityMissing(t *testing.T) {
	// Setup: an on_demand named session with a configured-but-identity-missing
	// bead in state=active. No work demand is signaled. The bead should not
	// be kept awake by template scale_check pressure.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{
			Identity:    "hello-world/refinery",
			Template:    "hello-world/refinery",
			Mode:        "on_demand",
			RuntimeName: "hello-world--refinery",
		}},
		SessionBeads: []AwakeSessionBead{{
			ID:                     "mc-1",
			SessionName:            "hello-world--refinery",
			Template:               "hello-world/refinery",
			State:                  "active",
			ConfiguredNamedSession: true,
			// NamedIdentity intentionally empty — the fallback case.
		}},
		// Template demand is set, but the bead should NOT satisfy it because
		// it's a configured named session, not a pool candidate.
		ScaleCheckCounts: map[string]int{"hello-world/refinery": 1},
		Now:              now,
	})
	// On-demand named session with no work demand should stay asleep.
	assertAsleep(t, result, "hello-world--refinery")
}

func TestNamedAlways_TemplateRemoved(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{},
		NamedSessions: []AwakeNamedSession{},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep", NamedIdentity: "deacon"}},
		Now:           now,
	})
	assertAsleep(t, result, "deacon")
}

func TestNamedAlways_AgentSuspended(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon", Suspended: true}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep", NamedIdentity: "deacon"}},
		Now:           now,
	})
	assertAsleep(t, result, "deacon")
}

func TestNamedAlways_AgentSuspended_NoBead(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon", Suspended: true}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{},
		Now:           now,
	})
	if len(result) != 0 {
		t.Errorf("expected empty result for suspended agent with no bead, got %d", len(result))
	}
}

func TestNamedAlways_AgentNotSuspended(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon", Suspended: false}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep", NamedIdentity: "deacon"}},
		Now:           now,
	})
	assertAwake(t, result, "deacon")
	assertReason(t, result, "deacon", "named-always")
}

// ---------------------------------------------------------------------------
// Named session (on_demand)
// ---------------------------------------------------------------------------

func TestNamedOnDemand_NoWork(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		Now:           now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

func TestNamedOnDemand_ResetPendingWakesWithoutDemand(t *testing.T) {
	template := "fixture/build-agent"
	identity := "fixture/reset-target"
	sessionName := "fixture--reset-target"

	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: template}},
		NamedSessions: []AwakeNamedSession{{Identity: identity, Template: template, Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:                       "mc-reset",
			SessionName:              sessionName,
			Template:                 template,
			State:                    "asleep",
			NamedIdentity:            identity,
			ContinuationResetPending: true,
		}},
		ScaleCheckCounts: map[string]int{template: 0},
		Now:              now,
	})

	assertAwake(t, result, sessionName)
	assertReason(t, result, sessionName, "reset-pending")
}

func TestNamedOnDemand_ResetPendingPreservesAssignedWorkDemand(t *testing.T) {
	template := "fixture/build-agent"
	identity := "fixture/reset-target"
	sessionName := "fixture--reset-target"

	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: template}},
		NamedSessions: []AwakeNamedSession{{Identity: identity, Template: template, Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:                       "mc-reset",
			SessionName:              sessionName,
			Template:                 template,
			State:                    "asleep",
			NamedIdentity:            identity,
			ContinuationResetPending: true,
		}},
		WorkBeads:        []AwakeWorkBead{{ID: "work-1", Assignee: identity, Status: "open", Ready: true}},
		ScaleCheckCounts: map[string]int{template: 0},
		Now:              now,
	})

	assertAwake(t, result, sessionName)
	assertReason(t, result, sessionName, "reset-pending")
	if !result[sessionName].HasAssignedWork {
		t.Fatalf("HasAssignedWork = false, want true")
	}
}

func TestNamedOnDemand_ResetPendingWaitHoldStaysAsleep(t *testing.T) {
	template := "fixture/build-agent"
	identity := "fixture/reset-target"
	sessionName := "fixture--reset-target"

	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: template}},
		NamedSessions: []AwakeNamedSession{{Identity: identity, Template: template, Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:                       "mc-reset",
			SessionName:              sessionName,
			Template:                 template,
			State:                    "asleep",
			NamedIdentity:            identity,
			ContinuationResetPending: true,
			WaitHold:                 true,
		}},
		ScaleCheckCounts: map[string]int{template: 0},
		Now:              now,
	})

	assertAsleep(t, result, sessionName)
}

func TestNamedOnDemand_ResetPendingWaitsForRestartRequestToClear(t *testing.T) {
	template := "fixture/build-agent"
	identity := "fixture/reset-target"
	sessionName := "fixture--reset-target"

	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: template}},
		NamedSessions: []AwakeNamedSession{{Identity: identity, Template: template, Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:                       "mc-reset",
			SessionName:              sessionName,
			Template:                 template,
			State:                    "asleep",
			NamedIdentity:            identity,
			RestartRequested:         true,
			ContinuationResetPending: true,
		}},
		ScaleCheckCounts: map[string]int{template: 0},
		Now:              now,
	})

	assertAsleep(t, result, sessionName)
}

func TestNamedOnDemand_ExactNamedIdentityAssigneeWakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		WorkBeads:     []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "open", Ready: true}},
		Now:           now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "assigned-work")
}

func TestNamedOnDemand_NamedSessionDemandWakesExistingIdentity(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:             []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:      []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:       []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		NamedSessionDemand: map[string]bool{"hello-world/refinery": true},
		Now:                now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "named-demand")
}

func TestNamedOnDemand_NamedSessionDemandWakesSingletonTemplateResolvedIdentity(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:             []AwakeAgent{{QualifiedName: "worker"}},
		NamedSessions:      []AwakeNamedSession{{Identity: "primary", Template: "worker", Mode: "on_demand"}},
		SessionBeads:       []AwakeSessionBead{{ID: "mc-1", SessionName: "primary", Template: "worker", State: "asleep", NamedIdentity: "primary"}},
		NamedSessionDemand: map[string]bool{"primary": true},
		Now:                now,
	})
	assertAwake(t, result, "primary")
	assertReason(t, result, "primary", "named-demand")
}

// TestNamedOnDemand_NamedSessionDemandWakesIdleAsleepSession is the #3413
// regression: an asleep on_demand named session (sleep_reason=idle) with
// routed/assigned demand must wake even when it has been idle past its
// timeout. Before the fix, the idle-sleep suppression below only exempted
// "assigned-work"/"min-active"/"reset-pending", so a session woken by
// "named-demand" that was idle got re-slept every tick — leaving the work
// wedged forever (reconciler emits reason_code=retained indefinitely).
// Being idle while routed work is pending is the stuck state, not a drain
// trigger.
func TestNamedOnDemand_NamedSessionDemandWakesIdleAsleepSession(t *testing.T) {
	idleSince := now.Add(-(defaultOnDemandIdleTimeout + time.Minute))
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:             []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:      []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:       []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", SleepReason: "idle", NamedIdentity: "hello-world/refinery", IdleSince: idleSince}},
		NamedSessionDemand: map[string]bool{"hello-world/refinery": true},
		Now:                now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "named-demand")
}

// TestNamedOnDemand_WorkQueryWakesIdleAsleepSession is the work-query variant
// of #3413: a named session whose backing template's work-query found pending
// work (NamedSessionWorkQ) must also wake despite being idle past timeout.
func TestNamedOnDemand_WorkQueryWakesIdleAsleepSession(t *testing.T) {
	idleSince := now.Add(-(defaultOnDemandIdleTimeout + time.Minute))
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:            []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:     []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:      []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", SleepReason: "idle", NamedIdentity: "hello-world/refinery", IdleSince: idleSince}},
		NamedSessionWorkQ: map[string]bool{"hello-world/refinery": true},
		Now:               now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "work-query")
}

// TestNamedOnDemand_RoutedDemandWakesDrainedSession is the ga-j4lqwa.1 fix:
// a Drained on-demand named session with live routed-but-unassigned demand
// must wake. Before the fix, the on_demand branch's desired[sn]=reason write
// was gated on !bead.Drained for every reason including "routed-demand",
// silently discarding the demand and stranding the work until some unrelated
// wake path happened to touch the session.
func TestNamedOnDemand_RoutedDemandWakesDrainedSession(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:                   []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:            []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:             []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "drained", Drained: true, NamedIdentity: "hello-world/refinery"}},
		NamedSessionRoutedDemand: map[string]bool{"hello-world/refinery": true},
		Now:                      now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "routed-demand")
}

// TestNamedOnDemand_DrainedSessionWithReadyAssignedWorkWakes pins that
// assignee-direct demand still wakes a drained on-demand named session: ready
// assigned work reaches it through the assigned-work pass, which is not gated
// on Drained, so named-demand needs no drained exemption of its own.
func TestNamedOnDemand_DrainedSessionWithReadyAssignedWorkWakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:             []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:      []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:       []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "drained", Drained: true, NamedIdentity: "hello-world/refinery"}},
		WorkBeads:          []AwakeWorkBead{{ID: "w-1", Assignee: "hello-world/refinery", Status: "open", Ready: true}},
		NamedSessionDemand: map[string]bool{"hello-world/refinery": true},
		Now:                now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "assigned-work")
}

// TestNamedOnDemand_NamedDemandDoesNotWakeDrainedSessionWithBlockedWork is the
// loop guard: NamedSessionDemand does not filter blocked in_progress work, so
// exempting named-demand from the Drained gate would re-wake a session that
// drain-acked on blocked work every tick. A drained session whose only
// assigned work is blocked must stay asleep.
func TestNamedOnDemand_NamedDemandDoesNotWakeDrainedSessionWithBlockedWork(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:             []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:      []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:       []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "drained", Drained: true, NamedIdentity: "hello-world/refinery"}},
		WorkBeads:          []AwakeWorkBead{{ID: "w-1", Assignee: "hello-world/refinery", Status: "in_progress", Blocked: true}},
		NamedSessionDemand: map[string]bool{"hello-world/refinery": true},
		Now:                now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

// TestNamedOnDemand_RoutedDemandWakesDrainedSessionDespiteBlockedNamedDemand
// pins the combined case: named-demand from blocked in_progress work wins the
// reason switch, but on a drained holder it must not mask live routed demand,
// or the ga-j4lqwa.1 strand survives whenever both signals are set.
func TestNamedOnDemand_RoutedDemandWakesDrainedSessionDespiteBlockedNamedDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:                   []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:            []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:             []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "drained", Drained: true, NamedIdentity: "hello-world/refinery"}},
		WorkBeads:                []AwakeWorkBead{{ID: "w-1", Assignee: "hello-world/refinery", Status: "in_progress", Blocked: true}},
		NamedSessionDemand:       map[string]bool{"hello-world/refinery": true},
		NamedSessionRoutedDemand: map[string]bool{"hello-world/refinery": true},
		Now:                      now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "routed-demand")
}

// TestNamedOnDemand_RoutedDemandLabelsAsleepHolderDespiteBlockedNamedDemand
// pins the same combined case on a holder that is asleep but NOT drained (the
// idle latch): the reason must still read routed-demand, because the
// reconciler's and the allocator's sleep-suppression override key off that
// label. A named-demand label from blocked work would leave the latched
// holder asleep while alias suppression keeps the standby at zero.
func TestNamedOnDemand_RoutedDemandLabelsAsleepHolderDespiteBlockedNamedDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:                   []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:            []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:             []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		WorkBeads:                []AwakeWorkBead{{ID: "w-1", Assignee: "hello-world/refinery", Status: "in_progress", Blocked: true}},
		NamedSessionDemand:       map[string]bool{"hello-world/refinery": true},
		NamedSessionRoutedDemand: map[string]bool{"hello-world/refinery": true},
		Now:                      now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "routed-demand")
}

// TestNamedOnDemand_WorkQueryDoesNotWakeDrainedSession is the negative/
// regression guard for the same fix: "work-query" is deliberately NOT
// exempted from the Drained gate (ga-j4lqwa.1 acceptance criteria) because it
// lacks NamedSessionRoutedDemand's UsesCanonicalSingletonPoolIdentity()
// scoping, and widening it risks a herd-wake on multi-instance pools. This
// pins the intentional scope boundary so a future change can't silently widen
// the exemption to work-query.
func TestNamedOnDemand_WorkQueryDoesNotWakeDrainedSession(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:            []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:     []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:      []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "drained", Drained: true, NamedIdentity: "hello-world/refinery"}},
		NamedSessionWorkQ: map[string]bool{"hello-world/refinery": true},
		Now:               now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

func TestNamedOnDemand_PendingCreateWakesWithoutDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:            "mc-1",
			SessionName:   "hello-world--refinery",
			Template:      "hello-world/refinery",
			State:         "stopped",
			PendingCreate: true,
			NamedIdentity: "hello-world/refinery",
		}},
		Now: now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "pending-create")
}

func TestNamedOnDemand_ExplicitWakeWakesWithoutDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:                    "mc-1",
			SessionName:           "hello-world--refinery",
			Template:              "hello-world/refinery",
			State:                 "asleep",
			ExplicitWake:          true,
			ExplicitWakeStartable: true,
			NamedIdentity:         "hello-world/refinery",
			WaitHold:              true,
		}},
		Now: now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "explicit-wake")
}

func TestNamedOnDemand_ExplicitWakeNotResleptByIdleSuppression(t *testing.T) {
	// City-stop leaves IdleSince at the detach time. Without an explicit-wake
	// exemption, the on_demand default idle window immediately flips the
	// operator-approved wake back to idle-sleep.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:                    "mc-1",
			SessionName:           "hello-world--refinery",
			Template:              "hello-world/refinery",
			State:                 "asleep",
			SleepReason:           "city-stop",
			ExplicitWake:          true,
			ExplicitWakeStartable: true,
			NamedIdentity:         "hello-world/refinery",
			IdleSince:             now.Add(-24 * time.Hour),
		}},
		Now: now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "explicit-wake")
}

// TestNamedOnDemand_ExplicitWakeWhoseAgentCannotStartStaysAsleep pins that
// the explicit-wake arm acts on the bridge's verdict on the row's agent
// (ExplicitWakeStartable: resolved as the session was built, its rig's
// suspension included), not on the agent list: neither an unsuspended agent
// of the template's exact name nor one of its base name wakes a row whose
// agent cannot start, such as a rig's session of a scope="rig" agent with no
// dir on a suspended rig, or a template whose rig is not configured.
func TestNamedOnDemand_ExplicitWakeWhoseAgentCannotStartStaysAsleep(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "rig-a/worker"}, {QualifiedName: "worker"}},
		NamedSessions: []AwakeNamedSession{{Identity: "rig-a/worker", Template: "rig-a/worker", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID:            "mc-1",
			SessionName:   "rig-a--worker",
			Template:      "rig-a/worker",
			State:         "asleep",
			ExplicitWake:  true,
			NamedIdentity: "rig-a/worker",
		}},
		Now: now,
	})
	assertAsleep(t, result, "rig-a--worker")
}

func TestNamedOnDemand_WorkDone_StaysAwakeUntilIdle(t *testing.T) {
	// On-demand session with work done: still running, no demand.
	// Stays awake via on-demand:running override — drains only after
	// idle timeout (default 5 min).
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:          []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:   []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:    []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "active", NamedIdentity: "hello-world/refinery"}},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	assertAwake(t, result, "hello-world--refinery")
	if d := result["hello-world--refinery"]; d.Reason != "on-demand:running" {
		t.Errorf("reason = %q, want %q", d.Reason, "on-demand:running")
	}
}

func TestNamedOnDemand_WorkDone_DrainsAfterDefaultIdle(t *testing.T) {
	// Same scenario but idle for 6 min. Default 5 min timeout drains it.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery",
			State: "active", NamedIdentity: "hello-world/refinery", IdleSince: now.Add(-6 * time.Minute),
		}},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

func TestNamedOnDemand_Attached_StaysAwake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:           []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:    []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:     []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "active", NamedIdentity: "hello-world/refinery"}},
		RunningSessions:  map[string]bool{"hello-world--refinery": true},
		AttachedSessions: map[string]bool{"hello-world--refinery": true},
		Now:              now,
	})
	assertAwake(t, result, "hello-world--refinery")
}

func TestNamedOnDemand_ScaleCheckDoesNotWake(t *testing.T) {
	// On-demand named sessions do not wake from generic scale_check demand.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:           []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:    []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:     []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		ScaleCheckCounts: map[string]int{"hello-world/refinery": 1},
		Now:              now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

func TestNamedOnDemand_ScaleCheckZeroStaysAsleep(t *testing.T) {
	// ScaleCheckCounts of 0 should not wake the session.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:           []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions:    []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:     []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		ScaleCheckCounts: map[string]int{"hello-world/refinery": 0},
		Now:              now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

func TestNamedOnDemand_AgentSuspended_WithWork(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery", Suspended: true}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		WorkBeads:     []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "open", Ready: true}},
		Now:           now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

// ---------------------------------------------------------------------------
// Agent template (scaled)
// ---------------------------------------------------------------------------

func TestScaled_NoDemand_NoBeads(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:           []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		Now:              now,
	})
	if len(result) != 0 {
		t.Errorf("expected no decisions, got %d", len(result))
	}
}

func TestScaled_Demand1_NoBeads(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:           []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	if len(result) != 0 {
		t.Errorf("expected no decisions (no beads yet), got %d", len(result))
	}
}

func TestScaled_Demand2_OneActive(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-2", SessionName: "polecat-mc-2", Template: "hello-world/polecat", State: "asleep"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 2},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertAsleep(t, result, "polecat-mc-2") // asleep ephemerals not reused
}

func TestScaled_AssignedSessionsFillScaleSlotsBeforeCreatingSessions(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-assigned-1", SessionName: "polecat-assigned-1", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-assigned-2", SessionName: "polecat-assigned-2", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-assigned-3", SessionName: "polecat-assigned-3", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-assigned-4", SessionName: "polecat-assigned-4", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-assigned-5", SessionName: "polecat-assigned-5", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-new-1", SessionName: "polecat-new-1", Template: "hello-world/polecat", State: "creating"},
			{ID: "mc-new-2", SessionName: "polecat-new-2", Template: "hello-world/polecat", State: "creating"},
			{ID: "mc-new-3", SessionName: "polecat-new-3", Template: "hello-world/polecat", State: "creating"},
			{ID: "mc-new-4", SessionName: "polecat-new-4", Template: "hello-world/polecat", State: "creating"},
			{ID: "mc-new-5", SessionName: "polecat-new-5", Template: "hello-world/polecat", State: "creating"},
		},
		WorkBeads: []AwakeWorkBead{
			{ID: "w-assigned-1", Assignee: "mc-assigned-1", Status: "in_progress"},
			{ID: "w-assigned-2", Assignee: "mc-assigned-2", Status: "in_progress"},
			{ID: "w-assigned-3", Assignee: "mc-assigned-3", Status: "in_progress"},
			{ID: "w-assigned-4", Assignee: "mc-assigned-4", Status: "in_progress"},
			{ID: "w-assigned-5", Assignee: "mc-assigned-5", Status: "in_progress"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 5},
		RunningSessions: map[string]bool{
			"polecat-assigned-1": true,
			"polecat-assigned-2": true,
			"polecat-assigned-3": true,
			"polecat-assigned-4": true,
			"polecat-assigned-5": true,
		},
		Now: now,
	})

	for i := 1; i <= 5; i++ {
		suffix := strconv.Itoa(i)
		assertAwake(t, result, "polecat-assigned-"+suffix)
		assertReason(t, result, "polecat-assigned-"+suffix, "assigned-work")
		assertAsleep(t, result, "polecat-new-"+suffix)
	}
}

func TestScaled_DemandCountsStartPendingAsCreating(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-pending-1", SessionName: "polecat-pending-1", Template: "hello-world/polecat", State: string(sessionpkg.StateStartPending)},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAwake(t, result, "polecat-pending-1")
	assertReason(t, result, "polecat-pending-1", "scaled:creating")
}

func TestScaled_Demand1_TwoActive(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-2", SessionName: "polecat-mc-2", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-1": true, "polecat-mc-2": true},
		Now:              now,
	})
	awake := 0
	for _, d := range result {
		if d.ShouldWake {
			awake++
		}
	}
	if awake != 1 {
		t.Errorf("expected 1 awake (capped), got %d", awake)
	}
}

func TestScaled_PostCreateProtectedPreferredOverOlderActive(t *testing.T) {
	const template = "hello-world/polecat"
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: template}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-old", SessionName: "polecat-old", Template: template,
				State: "active", CreatedAt: now.Add(-time.Hour),
			},
			{
				ID: "mc-fresh", SessionName: "polecat-fresh", Template: template,
				State: "active", CreatedAt: now.Add(-time.Minute), PostCreateProtected: true,
			},
		},
		ScaleCheckCounts: map[string]int{template: 1},
		Now:              now,
	})

	assertAsleep(t, result, "polecat-old")
	assertAwake(t, result, "polecat-fresh")
	assertReason(t, result, "polecat-fresh", "scaled:demand")
}

func TestScaled_BlockedPostCreateProtectedDoesNotConsumeSlot(t *testing.T) {
	const template = "hello-world/polecat"
	tests := []struct {
		name   string
		mutate func(*AwakeSessionBead)
	}{
		{
			name: "wait hold",
			mutate: func(bead *AwakeSessionBead) {
				bead.WaitHold = true
			},
		},
		{
			name: "held",
			mutate: func(bead *AwakeSessionBead) {
				bead.HeldUntil = now.Add(time.Minute)
			},
		},
		{
			name: "quarantined",
			mutate: func(bead *AwakeSessionBead) {
				bead.QuarantinedUntil = now.Add(time.Minute)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fresh := AwakeSessionBead{
				ID: "mc-fresh", SessionName: "polecat-fresh", Template: template,
				State: "active", CreatedAt: now.Add(-time.Minute), PostCreateProtected: true,
			}
			tt.mutate(&fresh)
			result := computeAwakeSetChecked(t, AwakeInput{
				Agents: []AwakeAgent{{QualifiedName: template}},
				SessionBeads: []AwakeSessionBead{
					{
						ID: "mc-runnable", SessionName: "polecat-runnable", Template: template,
						State: "active", CreatedAt: now.Add(-time.Hour),
					},
					fresh,
				},
				ScaleCheckCounts: map[string]int{template: 1},
				Now:              now,
			})

			assertAwake(t, result, "polecat-runnable")
			assertAsleep(t, result, "polecat-fresh")
		})
	}
}

func TestScaled_Demand0_OneActive(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestScaled_CreatingBead(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "creating"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
}

func TestScaled_AsleepEphemeral_NotReused(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-old", SessionName: "polecat-mc-old", Template: "hello-world/polecat", State: "asleep"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-old")
}

func TestScaled_MultipleCapped(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-2", SessionName: "polecat-mc-2", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-3", SessionName: "polecat-mc-3", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 2},
		RunningSessions:  map[string]bool{"polecat-mc-1": true, "polecat-mc-2": true, "polecat-mc-3": true},
		Now:              now,
	})
	awake := 0
	for _, d := range result {
		if d.ShouldWake {
			awake++
		}
	}
	if awake != 2 {
		t.Errorf("expected 2 awake (capped by scaleCheck), got %d", awake)
	}
}

// ---------------------------------------------------------------------------
// Manual session
// ---------------------------------------------------------------------------

func TestManual_ImplicitAgent(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:       []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "creating", ManualSession: true}},
		Now:          now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestManual_ExplicitAgent(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:       []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{{ID: "mc-1", SessionName: "s-mc-1", Template: "hello-world/polecat", State: "creating", ManualSession: true}},
		Now:          now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestManual_NoDemand_StaysAwake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:           []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads:     []AwakeSessionBead{{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active", ManualSession: true}},
		ScaleCheckCounts: map[string]int{"gascity/claude": 0},
		RunningSessions:  map[string]bool{"s-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestManual_Closed(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:       []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "closed", ManualSession: true}},
		Now:          now,
	})
	assertAsleep(t, result, "s-mc-1")
}

func TestManual_PendingInteraction(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:          []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads:    []AwakeSessionBead{{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active", ManualSession: true}},
		RunningSessions: map[string]bool{"s-mc-1": true},
		PendingSessions: map[string]bool{"s-mc-1": true},
		Now:             now,
	})
	assertAwake(t, result, "s-mc-1")
}

// ---------------------------------------------------------------------------
// Drained beads
// ---------------------------------------------------------------------------

func TestDrained_NotWokenByDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep", Drained: true},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestDrained_WokenByAttach(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep", Drained: true},
		},
		AttachedSessions: map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
}

func TestDrained_WokenByPending(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep", Drained: true},
		},
		PendingSessions: map[string]bool{"polecat-mc-1": true},
		Now:             now,
	})
	assertAwake(t, result, "polecat-mc-1")
}

func TestDrained_ManualNotWoken(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:       []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "asleep", ManualSession: true, Drained: true}},
		Now:          now,
	})
	assertAsleep(t, result, "s-mc-1")
}

func TestDrained_WithAssignedWork_Wakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep", Drained: true},
		},
		WorkBeads: []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-1", Status: "in_progress"}},
		Now:       now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "assigned-work")
}

func TestScaleDemandCountsAssignedSessionBeforeKeepingIdlePoolSibling(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/gc.run-operator"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-old", SessionName: "gc__run-operator-mc-old", Template: "gascity/gc.run-operator", State: "active"},
			{ID: "mc-new", SessionName: "gc__run-operator-mc-new", Template: "gascity/gc.run-operator", State: "active"},
		},
		WorkBeads: []AwakeWorkBead{{
			ID: "ga-work", Assignee: "gc__run-operator-mc-new", Status: "in_progress",
		}},
		ScaleCheckCounts: map[string]int{"gascity/gc.run-operator": 1},
		RunningSessions:  map[string]bool{"gc__run-operator-mc-old": true, "gc__run-operator-mc-new": true},
		Now:              now,
	})

	assertAsleep(t, result, "gc__run-operator-mc-old")
	assertAwake(t, result, "gc__run-operator-mc-new")
	assertReason(t, result, "gc__run-operator-mc-new", "assigned-work")
}

func TestScaleDemandCountsAssignedSessionBeforeKeepingStartPendingPoolSibling(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/gc.run-operator"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-pending", SessionName: "gc__run-operator-mc-pending", Template: "gascity/gc.run-operator", State: string(sessionpkg.StateStartPending)},
			{ID: "mc-new", SessionName: "gc__run-operator-mc-new", Template: "gascity/gc.run-operator", State: "active"},
		},
		WorkBeads: []AwakeWorkBead{{
			ID: "ga-work", Assignee: "gc__run-operator-mc-new", Status: "in_progress",
		}},
		ScaleCheckCounts: map[string]int{"gascity/gc.run-operator": 1},
		RunningSessions:  map[string]bool{"gc__run-operator-mc-new": true},
		Now:              now,
	})

	assertAsleep(t, result, "gc__run-operator-mc-pending")
	assertAwake(t, result, "gc__run-operator-mc-new")
	assertReason(t, result, "gc__run-operator-mc-new", "assigned-work")
}

func TestDrained_PinnedStaysAsleepUntilUndrained(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep", Drained: true, Pinned: true},
		},
		Now: now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

// TestDrained_ResetPendingStaysAsleep reproduces the wake/drain oscillation
// (production P1): a wake_mode=fresh session that drain-acks while it only
// has blocked assigned work gets state=drained + continuation_reset_pending=
// true from AcknowledgeDrainPatch (internal/session/lifecycle_transition.go).
// continuation_reset_pending alone must NOT re-desire a drained session — that
// reopens it every reconcile tick (~30-60s), forever, each cycle paying for a
// full fresh model boot. The pin arm already guards Drained; the reset-pending
// arm did not. An assigned-but-blocked (open, not Ready) work bead is included
// to prove the assigned-work path isn't what's keeping this asleep — it is
// legitimately blocked, matching the production precondition.
func TestDrained_ResetPendingStaysAsleep(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat",
				State: "drained", Drained: true, ContinuationResetPending: true,
			},
		},
		WorkBeads: []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-1", Status: "open", Ready: false}},
		Now:       now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

// ---------------------------------------------------------------------------
// Hold
// ---------------------------------------------------------------------------

func TestHeld_SuppressesEverything(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "active",
			NamedIdentity: "deacon", HeldUntil: now.Add(10 * time.Minute),
		}},
		RunningSessions:  map[string]bool{"deacon": true},
		AttachedSessions: map[string]bool{"deacon": true},
		Now:              now,
	})
	assertAsleep(t, result, "deacon")
	assertReason(t, result, "deacon", "held")
}

func TestHeld_Expired_Wakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep",
			NamedIdentity: "deacon", HeldUntil: now.Add(-1 * time.Minute),
		}},
		Now: now,
	})
	assertAwake(t, result, "deacon")
}

// ---------------------------------------------------------------------------
// Wait hold + ready wait
// ---------------------------------------------------------------------------

func TestWaitHold_SuppressesAttachAndPending(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "asleep",
			ManualSession: true, WaitHold: true,
		}},
		AttachedSessions: map[string]bool{"s-mc-1": true},
		PendingSessions:  map[string]bool{"s-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "s-mc-1")
}

func TestWaitHold_SuppressesNamedAlwaysDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "deacon"}},
		NamedSessions: []AwakeNamedSession{{Identity: "deacon", Template: "deacon", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "deacon", Template: "deacon", State: "asleep",
			NamedIdentity: "deacon", WaitHold: true,
		}},
		Now: now,
	})
	assertAsleep(t, result, "deacon")
}

func TestWaitHold_SuppressesAssignedWorkDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "asleep",
			WaitHold: true,
		}},
		WorkBeads: []AwakeWorkBead{{
			ID: "hw-1", Assignee: "mc-p1", Status: "in_progress",
		}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-p1")
}

func TestWaitHold_PendingCreateStillWakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "creating",
			PendingCreate: true, WaitHold: true,
		}},
		Now: now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "pending-create")
}

func TestWaitHold_PendingCreateStillWakesWithManualDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "creating",
			PendingCreate: true, ManualSession: true, WaitHold: true,
		}},
		Now: now,
	})
	assertAwake(t, result, "s-mc-1")
	assertReason(t, result, "s-mc-1", "manual")
}

func TestReadyWait_Wakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "asleep",
			WaitHold: true,
		}},
		ReadyWaitSet: map[string]bool{"mc-1": true},
		Now:          now,
	})
	assertAwake(t, result, "s-mc-1")
	assertReason(t, result, "s-mc-1", "wait-ready")
}

func TestReadyWait_NotReady_StaysAsleep(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "asleep",
			WaitHold: true,
		}},
		ReadyWaitSet: map[string]bool{}, // not ready
		Now:          now,
	})
	assertAsleep(t, result, "s-mc-1")
}

// A ready wait relabels an attached wake "wait-ready" but keeps the attach on
// the decision, where the idle latch's override reads it. A wait hold blocks
// the attached wake, so a held waiter's ready wait carries no attach.
func TestReadyWait_KeepsAttach(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active"},
			{ID: "mc-2", SessionName: "s-mc-2", Template: "gascity/claude", State: "asleep", WaitHold: true},
		},
		AttachedSessions: map[string]bool{"s-mc-1": true, "s-mc-2": true},
		ReadyWaitSet:     map[string]bool{"mc-1": true, "mc-2": true},
		Now:              now,
	})
	assertReason(t, result, "s-mc-1", "wait-ready")
	if !result["s-mc-1"].Attached {
		t.Error("attached session whose wait turned ready lost its attach")
	}
	assertReason(t, result, "s-mc-2", "wait-ready")
	if result["s-mc-2"].Attached {
		t.Error("wait-held session whose wait turned ready reads as attached")
	}
}

// ---------------------------------------------------------------------------
// Dependency only
// ---------------------------------------------------------------------------

func TestDependencyOnly_NotWokenByDemand(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep", DependencyOnly: true},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

// ---------------------------------------------------------------------------
// Dependencies
// ---------------------------------------------------------------------------

func TestDependency_DepRunning(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{
			{QualifiedName: "hello-world/witness"},
			{QualifiedName: "hello-world/polecat", DependsOn: []string{"hello-world/witness"}},
		},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-w", SessionName: "hello-world--witness", Template: "hello-world/witness", State: "active"},
			{ID: "mc-p", SessionName: "polecat-mc-p", Template: "hello-world/polecat", State: "creating"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"hello-world--witness": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-p")
}

func TestDependency_DepNotRunning_StillDesired(t *testing.T) {
	// Dependency ordering is handled by the reconciler's wave-based
	// executePlannedStarts, not ComputeAwakeSet. A session whose
	// dependency isn't running yet should still be marked ShouldWake
	// so it reaches the start candidate list.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{
			{QualifiedName: "hello-world/witness"},
			{QualifiedName: "hello-world/polecat", DependsOn: []string{"hello-world/witness"}},
		},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-w", SessionName: "hello-world--witness", Template: "hello-world/witness", State: "asleep"},
			{ID: "mc-p", SessionName: "polecat-mc-p", Template: "hello-world/polecat", State: "creating"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-p")
}

// ---------------------------------------------------------------------------
// Idle sleep
// ---------------------------------------------------------------------------

func TestIdleSleep_ManualSession_Sleeps(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
				ManualSession: true, IdleSince: now.Add(-20 * time.Minute),
			},
		},
		RunningSessions: map[string]bool{"s-mc-1": true},
		ChatIdleTimeout: 15 * time.Minute,
		Now:             now,
	})
	assertAsleep(t, result, "s-mc-1")
}

func TestIdleSleep_ManualSession_NotLongEnough(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
				ManualSession: true, IdleSince: now.Add(-5 * time.Minute),
			},
		},
		RunningSessions: map[string]bool{"s-mc-1": true},
		ChatIdleTimeout: 15 * time.Minute,
		Now:             now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestIdleSleep_ManualSession_Attached_NeverSleeps(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
				ManualSession: true, IdleSince: now.Add(-1 * time.Hour),
			},
		},
		RunningSessions:  map[string]bool{"s-mc-1": true},
		AttachedSessions: map[string]bool{"s-mc-1": true},
		ChatIdleTimeout:  15 * time.Minute,
		Now:              now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestIdleSleep_Disabled_NeverSleeps(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
				ManualSession: true, IdleSince: now.Add(-24 * time.Hour),
			},
		},
		RunningSessions: map[string]bool{"s-mc-1": true},
		ChatIdleTimeout: 0,
		Now:             now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestIdleSleep_AgentSleepAfterIdle(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: 2 * time.Hour}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-3 * time.Hour),
			},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestIdleSleep_PendingInteractionSuppressesAgentSleepAfterIdle(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: 2 * time.Hour}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-3 * time.Hour),
			},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		PendingSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "pending")
}

func TestIdleSleep_AgentNotIdleEnough(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: 2 * time.Hour}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-30 * time.Minute),
			},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
}

func TestIdleSleep_OnDemandNamedReadyAssignedWorkStaysAwake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery", SleepAfterIdle: 30 * time.Minute}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "active",
				NamedIdentity: "hello-world/refinery", IdleSince: now.Add(-1 * time.Hour),
			},
		},
		// Ready open assigned work is actionable demand for the assignee,
		// not queued template backlog to defer until a later on-demand wake.
		// Blocked open assigned work is filtered out before ComputeAwakeSet.
		WorkBeads:       []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "open", Ready: true}},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "assigned-work")
}

func TestIdleSleep_OnDemandNamedNoDemandWorkSleeps(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery", SleepAfterIdle: 30 * time.Minute}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "active",
				NamedIdentity: "hello-world/refinery", IdleSince: now.Add(-1 * time.Hour),
			},
		},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

// ---------------------------------------------------------------------------
// Bug regressions
// ---------------------------------------------------------------------------

func TestRegression_PoolManagedCreatingBead(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "creating"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
}

func TestRegression_ManualSessionNotDrained(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active", ManualSession: true},
		},
		ScaleCheckCounts: map[string]int{"gascity/claude": 0},
		RunningSessions:  map[string]bool{"s-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestRegression_OnDemandRefineryExactNamedIdentityAssigneeWakes(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		WorkBeads:     []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "open", Ready: true}},
		Now:           now,
	})
	assertAwake(t, result, "hello-world--refinery")
}

func TestRegression_PolecatWithInProgressWork_StaysAwake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "active"},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-p1", Status: "in_progress"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-p1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-p1")
}

// TestRegression_PolecatWithBlockedInProgressWork_DoesNotWake covers the
// WakeWork/hook disagreement: an in_progress bead that carries an open
// ready-blocking dependency or gate is not dispatchable by the hook (see
// upstream #4726, which taught the hook's crash-recovery tier to skip it),
// but ComputeAwakeSet fired assigned-work demand from the bead's mere
// presence, regardless of blocked state. That mismatch re-wakes the session
// every reconcile tick while the hook returns no_work every cycle.
func TestRegression_PolecatWithBlockedInProgressWork_DoesNotWake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "asleep"},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-p1", Status: "in_progress", Blocked: true}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-p1")
}

// TestBlockedInProgressWorkDoesNotFillScaleSlot pins the second-order effect of
// the blocked-work narrowing: workBeadHasAwakeDemand also feeds
// countAssignedScaleSlots, so a session parked on blocked in_progress work no
// longer occupies a scale slot. This is intended, not incidental — a session
// that cannot progress should not hold a pool slot hostage — but it means the
// change is not purely suppressive: releasing the slot lets a *different*
// session wake as scaled:demand.
//
// mc-p1 is asleep holding blocked work, so it is not a scaled candidate itself
// (collectActiveBeads requires state=active) but is still counted by
// countAssignedScaleSlots. With scale_check=1, mc-p2 wakes only if mc-p1's
// blocked bead released the slot.
func TestBlockedInProgressWorkDoesNotFillScaleSlot(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "asleep"},
			{ID: "mc-p2", SessionName: "polecat-mc-p2", Template: "hello-world/polecat", State: "active"},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-p1", Status: "in_progress", Blocked: true}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-p1")
	assertAwake(t, result, "polecat-mc-p2")
	assertReason(t, result, "polecat-mc-p2", "scaled:demand")
}

func TestRegression_SessionWithOpenWorkByBeadID_StaysAwake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "active"},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-p1", Status: "open", Ready: true}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-p1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-p1")
}

func TestRegression_PoolReadyOpenWorkVetoesIdleSleep(t *testing.T) {
	idleTimeout := 10 * time.Minute
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: idleTimeout}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-(idleTimeout + time.Minute)),
			},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-p1", Status: "open", Ready: true}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-p1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-p1")
	assertReason(t, result, "polecat-mc-p1", "assigned-work")
}

func TestRegression_ClaimedInProgressWorkVetoesIdleSleep(t *testing.T) {
	idleTimeout := 10 * time.Minute
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: idleTimeout}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-(idleTimeout + time.Minute)),
			},
		},
		WorkBeads: []AwakeWorkBead{{
			ID: "hw-1", Assignee: "mc-p1", Status: "in_progress", Blocked: true,
		}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-p1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-p1")
	assertReason(t, result, "polecat-mc-p1", "scaled:demand")
}

func TestRegression_OpenAssignedWorkWithoutReadySignalDoesNotWake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "asleep"},
		},
		WorkBeads: []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-p1", Status: "open", Ready: false}},
		Now:       now,
	})
	assertAsleep(t, result, "polecat-mc-p1")
}

func TestRegression_SessionWithWorkByAlias_DoesNotWake(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-p1", SessionName: "polecat-mc-p1", Template: "hello-world/polecat", State: "active"},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/polecat", Status: "in_progress"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-p1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-p1")
}

// ---------------------------------------------------------------------------
// Asleep ephemeral with assigned work (e2e regression)
// ---------------------------------------------------------------------------

// TestRegression_IdleSleepDoesNotOverrideNamedIdentityAssignedWork covers issue #1427:
// a session that holds an in_progress work bead by named identity must not be flipped
// to ShouldWake=false / Reason="idle-sleep" by the idle-sleep gate, even
// when its IdleSince is past the agent's SleepAfterIdle threshold.
//
// Production scenario: a pool worker is mid-task, blocked on a slow
// upstream API response between two of its own bd writes. From the
// outside, IdleSince walks past the threshold while the underlying CLI
// process is still very much alive. The assigned-work gate marked it
// "must stay awake because it owns active work"; the idle-sleep gate
// then over-rode that and labeled the session asleep.
func TestRegression_IdleSleepDoesNotOverrideNamedIdentityAssignedWork(t *testing.T) {
	idleTimeout := 10 * time.Minute
	idleSince := now.Add(-(idleTimeout + time.Minute)) // 11 min ago: past threshold

	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{
			QualifiedName:  "hello-world/worker",
			SleepAfterIdle: idleTimeout,
		}},
		NamedSessions: []AwakeNamedSession{{
			Identity: "hello-world/refinery",
			Template: "hello-world/worker",
			Mode:     "on_demand",
		}},
		SessionBeads: []AwakeSessionBead{{
			ID:            "mc-sctve",
			SessionName:   "hello-world--refinery",
			Template:      "hello-world/worker",
			State:         "active",
			NamedIdentity: "hello-world/refinery",
			IdleSince:     idleSince,
		}},
		WorkBeads: []AwakeWorkBead{
			{ID: "hw-8lb", Assignee: "hello-world/refinery", Status: "in_progress"},
		},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})

	assertAwake(t, result, "hello-world--refinery")
	if got := result["hello-world--refinery"].Reason; got == "idle-sleep" {
		t.Errorf("reason = %q, want non-idle-sleep — assigned-work must veto idle-sleep override", got)
	}
}

func TestRegression_AsleepEphemeralWithAssignedWork_WakesViaAssignedWork(t *testing.T) {
	// An asleep polecat that has in_progress work assigned to its bead ID
	// must wake via the assigned-work path, even though scaleCheck alone
	// would not wake it. This is the production path after a city restart:
	// the polecat claimed work, went to asleep, resume tier puts it in
	// desired, and ComputeAwakeSet must mark it ShouldWake=true.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-sctve", SessionName: "polecat-mc-sctve", Template: "hello-world/polecat", State: "asleep"},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-8lb", Assignee: "mc-sctve", Status: "in_progress"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-sctve")
	if result["polecat-mc-sctve"].Reason != "assigned-work" {
		t.Errorf("reason = %q, want assigned-work", result["polecat-mc-sctve"].Reason)
	}
}

func TestRegression_SessionNameAssignedWorkSuppressesIdleSleep(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: 2 * time.Hour}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-sctve", SessionName: "polecat-mc-sctve", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-3 * time.Hour),
			},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-8lb", Assignee: "polecat-mc-sctve", Status: "in_progress"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-sctve": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-sctve")
	assertReason(t, result, "polecat-mc-sctve", "assigned-work")
}

func TestRegression_BeadIDAssignedWorkSuppressesIdleSleep(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: 2 * time.Hour}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-sctve", SessionName: "polecat-mc-sctve", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-3 * time.Hour),
			},
		},
		WorkBeads:        []AwakeWorkBead{{ID: "hw-8lb", Assignee: "mc-sctve", Status: "in_progress"}},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		RunningSessions:  map[string]bool{"polecat-mc-sctve": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-sctve")
	assertReason(t, result, "polecat-mc-sctve", "assigned-work")
}

func TestIdleSleep_SuspendedTemplateAssignedWorkDoesNotVetoWaitReadySleep(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", Suspended: true, SleepAfterIdle: 2 * time.Hour}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-sctve", SessionName: "polecat-mc-sctve", Template: "hello-world/polecat", State: "active",
				IdleSince: now.Add(-3 * time.Hour),
			},
		},
		WorkBeads:       []AwakeWorkBead{{ID: "hw-8lb", Assignee: "mc-sctve", Status: "in_progress"}},
		RunningSessions: map[string]bool{"polecat-mc-sctve": true},
		ReadyWaitSet:    map[string]bool{"mc-sctve": true},
		Now:             now,
	})
	assertAsleep(t, result, "polecat-mc-sctve")
	assertReason(t, result, "polecat-mc-sctve", "idle-sleep")
	if result["polecat-mc-sctve"].HasAssignedWork {
		t.Fatal("suspended-template work must not set HasAssignedWork")
	}
}

func TestSessionHasAssignedWorkMatchesNamedIdentity(t *testing.T) {
	bead := AwakeSessionBead{
		ID:            "mc-named",
		SessionName:   "hello-world--refinery",
		Template:      "hello-world/worker",
		NamedIdentity: "hello-world/refinery",
	}
	work := []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "in_progress"}}
	if !sessionHasAssignedWork(work, nil, bead, now) {
		t.Fatal("expected named-identity assignment to count as assigned work")
	}
}

func TestSessionHasAssignedWorkMatchesConfiguredNamedSessionFallback(t *testing.T) {
	named := []AwakeNamedSession{{
		Identity:    "hello-world/refinery",
		Template:    "hello-world/worker",
		Mode:        "on_demand",
		RuntimeName: "hello-world--refinery",
	}}
	bead := AwakeSessionBead{
		ID:                     "mc-named",
		SessionName:            "hello-world--refinery",
		Template:               "hello-world/worker",
		ConfiguredNamedSession: true,
	}
	work := []AwakeWorkBead{{ID: "hw-1", Assignee: "hello-world/refinery", Status: "open", Ready: true}}
	if !sessionHasAssignedWork(work, named, bead, now) {
		t.Fatal("expected configured named-session fallback assignment to count as assigned work")
	}
}

// ---------------------------------------------------------------------------
// WakeBackoffUntil — agent-judged backoff suppression (ga-7fldxz.2)
// ---------------------------------------------------------------------------

func TestAssignedWork_WakeBackoffSuppressesDemand(t *testing.T) {
	result := ComputeAwakeSet(AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep"},
		},
		WorkBeads: []AwakeWorkBead{
			{ID: "hw-1", Assignee: "mc-1", Status: "in_progress", WakeBackoffUntil: now.Add(10 * time.Minute)},
		},
		Now: now,
	})
	assertAsleep(t, result, "polecat-mc-1")
	if result["polecat-mc-1"].HasAssignedWork {
		t.Fatal("backed-off work bead must not count as assigned work")
	}
}

func TestAssignedWork_WakeBackoffPastDoesNotSuppress(t *testing.T) {
	result := ComputeAwakeSet(AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep"},
		},
		WorkBeads: []AwakeWorkBead{
			{ID: "hw-1", Assignee: "mc-1", Status: "in_progress", WakeBackoffUntil: now.Add(-10 * time.Minute)},
		},
		Now: now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "assigned-work")
}

func TestAssignedWork_WakeBackoffOneOfTwoBeadsStillWakes(t *testing.T) {
	result := ComputeAwakeSet(AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "asleep"},
		},
		WorkBeads: []AwakeWorkBead{
			{ID: "hw-1", Assignee: "mc-1", Status: "in_progress", WakeBackoffUntil: now.Add(10 * time.Minute)},
			{ID: "hw-2", Assignee: "mc-1", Status: "in_progress"},
		},
		Now: now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "assigned-work")
	if got := result["polecat-mc-1"].AssignedWorkBeadID; got != "hw-2" {
		t.Fatalf("expected anchor to skip backed-off bead and land on hw-2, got %q", got)
	}
}

func TestSessionHasAssignedWorkExcludesBackedOffBead(t *testing.T) {
	bead := AwakeSessionBead{ID: "mc-1", SessionName: "polecat-mc-1"}
	work := []AwakeWorkBead{{ID: "hw-1", Assignee: "mc-1", Status: "in_progress", WakeBackoffUntil: now.Add(10 * time.Minute)}}
	if sessionHasAssignedWork(work, nil, bead, now) {
		t.Fatal("backed-off work bead must not count as assigned work")
	}
}

// ---------------------------------------------------------------------------
// WorkSet — work_query demand signal (defense-in-depth alongside ScaleCheck)
// ---------------------------------------------------------------------------

func TestWorkSet_WakesOneSession_WhenScaleCheckZero(t *testing.T) {
	// work_query sees work but scale_check hasn't caught up (count=0).
	// WorkSet should wake exactly one active session.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-2", SessionName: "polecat-mc-2", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		WorkSet:          map[string]bool{"hello-world/polecat": true},
		RunningSessions:  map[string]bool{"polecat-mc-1": true, "polecat-mc-2": true},
		Now:              now,
	})
	awake := 0
	for _, d := range result {
		if d.ShouldWake {
			awake++
		}
	}
	if awake != 1 {
		t.Errorf("WorkSet should wake exactly 1 session, got %d", awake)
	}
}

func TestWorkSet_ReasonIsWorkQuery(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		WorkSet:          map[string]bool{"hello-world/polecat": true},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "work-query")
}

func TestWorkSet_NoOpWhenScaleCheckCovers(t *testing.T) {
	// When ScaleCheckCounts already covers the template, WorkSet shouldn't
	// add extra sessions — ScaleCheck is the authoritative count.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
			{ID: "mc-2", SessionName: "polecat-mc-2", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		WorkSet:          map[string]bool{"hello-world/polecat": true},
		RunningSessions:  map[string]bool{"polecat-mc-1": true, "polecat-mc-2": true},
		Now:              now,
	})
	awake := 0
	for _, d := range result {
		if d.ShouldWake {
			awake++
		}
	}
	if awake != 1 {
		t.Errorf("ScaleCheck=1 should cap to 1, WorkSet should not add more, got %d awake", awake)
	}
	// The awake session should have reason "scaled:demand", not "work-query"
	assertReason(t, result, "polecat-mc-1", "scaled:demand")
}

func TestWorkSet_SkipsDependencyOnly(t *testing.T) {
	// dependency_only sessions should NOT be woken by WorkSet.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active", DependencyOnly: true},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		WorkSet:          map[string]bool{"hello-world/polecat": true},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestWorkSet_SkipsDrained(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active", Drained: true},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		WorkSet:          map[string]bool{"hello-world/polecat": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestWorkSet_SkipsSuspendedAgent(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", Suspended: true}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		WorkSet:          map[string]bool{"hello-world/polecat": true},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestWorkSet_DoesNotWakeNamedSessionFromTemplateKey(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/worker"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/worker", Mode: "on_demand"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/worker", State: "asleep", NamedIdentity: "hello-world/refinery"}},
		WorkSet:       map[string]bool{"hello-world/worker": true},
		Now:           now,
	})
	assertAsleep(t, result, "hello-world--refinery")
}

func TestWorkSet_DoesNotWakeRigScopedNamedSessionFromQualifiedTemplateKey(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "rig-a/worker"}},
		NamedSessions: []AwakeNamedSession{{Identity: "rig-a/refinery", Template: "rig-a/worker", Mode: "on_demand"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "gc-test--rig-a--refinery", Template: "rig-a/worker", State: "asleep", NamedIdentity: "rig-a/refinery"}},
		WorkSet:       map[string]bool{"rig-a/worker": true},
		Now:           now,
	})
	assertAsleep(t, result, "gc-test--rig-a--refinery")
}

func TestWorkSet_SkipsOrdinarySiblingForNamedTemplate(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/worker"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/worker", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-ordinary", SessionName: "worker-pool-1", Template: "hello-world/worker", State: "active"},
			{ID: "mc-named", SessionName: "hello-world--refinery", Template: "hello-world/worker", State: "active", NamedIdentity: "hello-world/refinery"},
		},
		WorkSet:         map[string]bool{"hello-world/worker": true},
		RunningSessions: map[string]bool{"worker-pool-1": true, "hello-world--refinery": true},
		Now:             now,
	})
	assertAsleep(t, result, "worker-pool-1")
	assertAwake(t, result, "hello-world--refinery")
	assertReason(t, result, "hello-world--refinery", "on-demand:running")
}

func TestScaleCheck_WakesOrdinarySiblingForNamedTemplate(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/worker"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/worker", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-ordinary", SessionName: "worker-pool-1", Template: "hello-world/worker", State: "active"},
			{ID: "mc-named", SessionName: "hello-world--refinery", Template: "hello-world/worker", State: "asleep", NamedIdentity: "hello-world/refinery"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/worker": 1},
		RunningSessions:  map[string]bool{"worker-pool-1": true},
		Now:              now,
	})
	assertAwake(t, result, "worker-pool-1")
	assertReason(t, result, "worker-pool-1", "scaled:demand")
	assertAsleep(t, result, "hello-world--refinery")
}

func TestScaleCheck_WakesOrdinarySiblingForRigScopedNamedTemplate(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "rig-a/worker"}},
		NamedSessions: []AwakeNamedSession{{Identity: "rig-a/refinery", Template: "rig-a/worker", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-ordinary", SessionName: "worker-pool-1", Template: "rig-a/worker", State: "active"},
			{ID: "mc-named", SessionName: "gc-test--rig-a--refinery", Template: "rig-a/worker", State: "asleep", NamedIdentity: "rig-a/refinery"},
		},
		ScaleCheckCounts: map[string]int{"rig-a/worker": 1},
		RunningSessions:  map[string]bool{"worker-pool-1": true},
		Now:              now,
	})
	assertAwake(t, result, "worker-pool-1")
	assertReason(t, result, "worker-pool-1", "scaled:demand")
	assertAsleep(t, result, "gc-test--rig-a--refinery")
}

func TestWorkSet_FallsBackToCreating(t *testing.T) {
	// When no active sessions exist, WorkSet should wake a creating one.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "creating"},
		},
		WorkSet: map[string]bool{"hello-world/polecat": true},
		Now:     now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "work-query")
}

func TestWorkSet_FallsBackToStartPending(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: string(sessionpkg.StateStartPending)},
		},
		WorkSet: map[string]bool{"hello-world/polecat": true},
		Now:     now,
	})
	assertAwake(t, result, "polecat-mc-1")
	assertReason(t, result, "polecat-mc-1", "work-query")
}

func TestWorkSet_FalseValue_NoEffect(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		WorkSet:          map[string]bool{"hello-world/polecat": false},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestWorkSet_NilMap_NoEffect(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestWorkSet_SuppressedByHeldUntil(t *testing.T) {
	// HeldUntil suppresses all wake reasons including WorkSet
	// (step 5 hold override in ComputeAwakeSet).
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active",
				HeldUntil: now.Add(5 * time.Minute),
			},
		},
		WorkSet:         map[string]bool{"hello-world/polecat": true},
		RunningSessions: map[string]bool{"polecat-mc-1": true},
		Now:             now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestRegression_AsleepEphemeralWithoutWork_StaysAsleep(t *testing.T) {
	// An asleep polecat WITHOUT assigned work should NOT wake, even with
	// scaleCheck demand. A fresh session should be created instead.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-old", SessionName: "polecat-mc-old", Template: "hello-world/polecat", State: "asleep"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 1},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-old")
}

// --- On-demand running override tests ---

func TestOnDemand_RunningStaysAwake(t *testing.T) {
	// On-demand named session is running but has no demand (scale=0,
	// no assigned work). Should stay awake via "on-demand:running".
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "gascity--quinn", Template: "gascity/quinn", State: "active", NamedIdentity: "gascity/quinn"},
		},
		RunningSessions: map[string]bool{"gascity--quinn": true},
		Now:             now,
	})
	assertAwake(t, result, "gascity--quinn")
	if d := result["gascity--quinn"]; d.Reason != "on-demand:running" {
		t.Errorf("reason = %q, want %q", d.Reason, "on-demand:running")
	}
}

func TestOnDemand_AsleepNotForced(t *testing.T) {
	// On-demand named session is NOT running. Should stay asleep.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "gascity--quinn", Template: "gascity/quinn", State: "asleep", NamedIdentity: "gascity/quinn"},
		},
		RunningSessions: map[string]bool{},
		Now:             now,
	})
	assertAsleep(t, result, "gascity--quinn")
}

func TestOnDemand_RunningDrainsAfterIdleTimeout(t *testing.T) {
	// On-demand running but idle past explicit timeout. Idle sleep overrides.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn", SleepAfterIdle: 5 * time.Minute}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "gascity--quinn", Template: "gascity/quinn", State: "active", NamedIdentity: "gascity/quinn",
				IdleSince: now.Add(-6 * time.Minute),
			},
		},
		RunningSessions: map[string]bool{"gascity--quinn": true},
		Now:             now,
	})
	assertAsleep(t, result, "gascity--quinn")
}

func TestOnDemand_DefaultIdleTimeoutDrains(t *testing.T) {
	// No explicit idle_timeout. Default 5min should drain after 6min idle.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "gascity--quinn", Template: "gascity/quinn", State: "active", NamedIdentity: "gascity/quinn",
				IdleSince: now.Add(-6 * time.Minute),
			},
		},
		RunningSessions: map[string]bool{"gascity--quinn": true},
		Now:             now,
	})
	assertAsleep(t, result, "gascity--quinn")
}

func TestOnDemand_DefaultIdleTimeoutKeepsAlive(t *testing.T) {
	// No explicit idle_timeout. Default 5min, only 2min idle. Stays awake.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "gascity--quinn", Template: "gascity/quinn", State: "active", NamedIdentity: "gascity/quinn",
				IdleSince: now.Add(-2 * time.Minute),
			},
		},
		RunningSessions: map[string]bool{"gascity--quinn": true},
		Now:             now,
	})
	assertAwake(t, result, "gascity--quinn")
}

func TestOnDemand_IdleTimeoutSleepSuppressesStaleRunningOverride(t *testing.T) {
	// After an idle-timeout stop, a stale running snapshot from the same tick
	// must not immediately re-wake the asleep session.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn", SleepAfterIdle: 5 * time.Second}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID:            "mc-1",
				SessionName:   "gascity--quinn",
				Template:      "gascity/quinn",
				State:         "asleep",
				SleepReason:   "idle-timeout",
				NamedIdentity: "gascity/quinn",
			},
		},
		RunningSessions: map[string]bool{"gascity--quinn": true},
		Now:             now,
	})
	assertAsleep(t, result, "gascity--quinn")
}

func TestOnDemand_RunningNotIdleYet(t *testing.T) {
	// On-demand running, idle 2min, explicit timeout 5min. Stays awake.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/quinn", SleepAfterIdle: 5 * time.Minute}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/quinn", Template: "gascity/quinn", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "gascity--quinn", Template: "gascity/quinn", State: "active", NamedIdentity: "gascity/quinn",
				IdleSince: now.Add(-2 * time.Minute),
			},
		},
		RunningSessions: map[string]bool{"gascity--quinn": true},
		Now:             now,
	})
	assertAwake(t, result, "gascity--quinn")
}

func TestAlwaysNamed_IgnoresIdleTimeout(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "mayor", SleepAfterIdle: 5 * time.Second}},
		NamedSessions: []AwakeNamedSession{{Identity: "mayor", Template: "mayor", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{
			{
				ID: "mc-1", SessionName: "mayor", Template: "mayor", State: "active", NamedIdentity: "mayor",
				IdleSince: now.Add(-10 * time.Second),
			},
		},
		RunningSessions: map[string]bool{"mayor": true},
		Now:             now,
	})
	assertAwake(t, result, "mayor")
	assertReason(t, result, "mayor", "named-always")
}

func TestAlwaysNamed_NotAffectedByRunningOverride(t *testing.T) {
	// Always-mode uses desired set, not on-demand override.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "mayor"}},
		NamedSessions: []AwakeNamedSession{{Identity: "mayor", Template: "mayor", Mode: "always"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "mayor", Template: "mayor", State: "active", NamedIdentity: "mayor"},
		},
		RunningSessions: map[string]bool{"mayor": true},
		Now:             now,
	})
	assertAwake(t, result, "mayor")
	if d := result["mayor"]; d.Reason != "named-always" {
		t.Errorf("reason = %q, want %q", d.Reason, "named-always")
	}
}

// ---------------------------------------------------------------------------
// Named session suspension (ga-40x)
//
// ComputeAwakeSet sees a pre-collapsed Suspended bool. The rig/agent/city
// distinction is resolved upstream in isAgentEffectivelySuspended (tested in
// cmd_suspend_test.go). Tests here verify the pure-function guard; the
// bridge test below verifies source-specific propagation end-to-end.
// ---------------------------------------------------------------------------

func TestNamedAlways_Suspended_Sleeps(t *testing.T) {
	// Effective suspension (regardless of source: rig, agent, or city) →
	// named-always should NOT wake.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "monorepo/witness", Suspended: true}},
		NamedSessions: []AwakeNamedSession{{Identity: "monorepo/witness", Template: "witness", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "witness", Template: "monorepo/witness", State: "active", NamedIdentity: "monorepo/witness"}},
		Now:           now,
	})
	assertAsleep(t, result, "witness")
}

func TestNamedAlways_CitySuspended_AllSleep(t *testing.T) {
	// Multiple agents all effectively suspended → no named sessions wake.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{
			{QualifiedName: "monorepo/witness", Suspended: true},
			{QualifiedName: "monorepo/refinery", Suspended: true},
		},
		NamedSessions: []AwakeNamedSession{
			{Identity: "monorepo/witness", Template: "witness", Mode: "always"},
			{Identity: "monorepo/refinery", Template: "refinery", Mode: "always"},
		},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "witness", Template: "monorepo/witness", State: "active", NamedIdentity: "monorepo/witness"},
			{ID: "mc-2", SessionName: "refinery", Template: "monorepo/refinery", State: "active", NamedIdentity: "monorepo/refinery"},
		},
		Now: now,
	})
	assertAsleep(t, result, "witness")
	assertAsleep(t, result, "refinery")
}

func TestNamedAlways_NotSuspended_StillWakes(t *testing.T) {
	// Regression guard: not suspended → named-always still wakes.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "monorepo/witness", Suspended: false}},
		NamedSessions: []AwakeNamedSession{{Identity: "monorepo/witness", Template: "witness", Mode: "always"}},
		SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "witness", Template: "monorepo/witness", State: "active", NamedIdentity: "monorepo/witness"}},
		Now:           now,
	})
	assertAwake(t, result, "witness")
	assertReason(t, result, "witness", "named-always")
}

// TestNamedAlways_SuspensionPropagation verifies the end-to-end path from
// each suspension source (rig, agent, city) through isAgentEffectivelySuspended
// into ComputeAwakeSet. This bridges the unit tests in cmd_suspend_test.go
// with the pure-function tests above.
func TestNamedAlways_SuspensionPropagation(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.City
	}{
		{
			name: "rig_suspended",
			cfg: config.City{
				Workspace: config.Workspace{Name: "test"},
				Agents:    []config.Agent{{Name: "witness", Dir: "myrig"}},
				Rigs:      []config.Rig{{Name: "myrig", Path: "/tmp/myrig", SuspendedOnStart: true}},
				NamedSessions: []config.NamedSession{
					{Template: "witness", Dir: "myrig", Mode: "always"},
				},
			},
		},
		{
			name: "agent_suspended",
			cfg: config.City{
				Workspace: config.Workspace{Name: "test"},
				Agents:    []config.Agent{{Name: "witness", Suspended: true}},
				NamedSessions: []config.NamedSession{
					{Template: "witness", Mode: "always"},
				},
			},
		},
		{
			name: "city_suspended",
			cfg: config.City{
				Workspace: config.Workspace{Name: "test", SuspendedOnStart: true},
				Agents:    []config.Agent{{Name: "witness"}},
				NamedSessions: []config.NamedSession{
					{Template: "witness", Mode: "always"},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &tt.cfg.Agents[0]
			if !isAgentEffectivelySuspendedWith(&tt.cfg, "", a, suspensionstate.State{}) {
				t.Fatalf("expected agent to be effectively suspended")
			}
			qn := a.QualifiedName()
			result := computeAwakeSetChecked(t, AwakeInput{
				Agents:        []AwakeAgent{{QualifiedName: qn, Suspended: true}},
				NamedSessions: []AwakeNamedSession{{Identity: qn, Template: qn, Mode: "always"}},
				SessionBeads:  []AwakeSessionBead{{ID: "mc-1", SessionName: "witness", Template: qn, State: "active", NamedIdentity: qn}},
				Now:           now,
			})
			assertAsleep(t, result, "witness")
		})
	}
}

// ---------------------------------------------------------------------------
// Ad-hoc session grace period (ga-dr4)
// ---------------------------------------------------------------------------

func TestGracePeriod_ProtectsManualFromIdleSleep(t *testing.T) {
	// A manual session created 3 min ago with ChatIdleTimeout=2min should
	// normally be idle-slept. But the 10-min grace period protects it.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
			ManualSession: true, IdleSince: now.Add(-3 * time.Minute),
			CreatedAt: now.Add(-3 * time.Minute),
		}},
		RunningSessions:   map[string]bool{"s-mc-1": true},
		ChatIdleTimeout:   2 * time.Minute,
		ManualGracePeriod: 10 * time.Minute,
		Now:               now,
	})
	assertAwake(t, result, "s-mc-1")
}

func TestGracePeriod_Expired_IdleSleepApplies(t *testing.T) {
	// A manual session created 15 min ago, idle for 3 min, with
	// ChatIdleTimeout=2min. Grace period (10m) has expired → idle sleep.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
			ManualSession: true, IdleSince: now.Add(-3 * time.Minute),
			CreatedAt: now.Add(-15 * time.Minute),
		}},
		RunningSessions:   map[string]bool{"s-mc-1": true},
		ChatIdleTimeout:   2 * time.Minute,
		ManualGracePeriod: 10 * time.Minute,
		Now:               now,
	})
	assertAsleep(t, result, "s-mc-1")
}

func TestGracePeriod_ZeroDisabled_IdleSleepApplies(t *testing.T) {
	// ManualGracePeriod=0 disables the grace period. Normal idle sleep applies.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
			ManualSession: true, IdleSince: now.Add(-3 * time.Minute),
			CreatedAt: now.Add(-3 * time.Minute),
		}},
		RunningSessions:   map[string]bool{"s-mc-1": true},
		ChatIdleTimeout:   2 * time.Minute,
		ManualGracePeriod: 0,
		Now:               now,
	})
	assertAsleep(t, result, "s-mc-1")
}

func TestGracePeriod_NonManualSession_NoEffect(t *testing.T) {
	// Grace period should NOT protect non-manual (ephemeral) sessions.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat", SleepAfterIdle: 2 * time.Minute}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active",
			IdleSince: now.Add(-3 * time.Minute),
			CreatedAt: now.Add(-3 * time.Minute),
		}},
		ScaleCheckCounts:  map[string]int{"hello-world/polecat": 1},
		RunningSessions:   map[string]bool{"polecat-mc-1": true},
		ManualGracePeriod: 10 * time.Minute,
		Now:               now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

func TestGracePeriod_ReasonIsGracePeriod(t *testing.T) {
	// When grace period protects a session from idle sleep, the reason
	// should remain "manual" (the desired-set reason), not change.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "gascity/claude"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "s-mc-1", Template: "gascity/claude", State: "active",
			ManualSession: true, IdleSince: now.Add(-3 * time.Minute),
			CreatedAt: now.Add(-3 * time.Minute),
		}},
		RunningSessions:   map[string]bool{"s-mc-1": true},
		ChatIdleTimeout:   2 * time.Minute,
		ManualGracePeriod: 10 * time.Minute,
		Now:               now,
	})
	assertReason(t, result, "s-mc-1", "manual")
}

func TestScaledPool_NotAffectedByRunningOverride(t *testing.T) {
	// Pool with scale=0 and running session. Override must NOT
	// keep pool sessions alive — scale-down must work.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "hello-world/polecat"}},
		SessionBeads: []AwakeSessionBead{
			{ID: "mc-1", SessionName: "polecat-mc-1", Template: "hello-world/polecat", State: "active"},
		},
		ScaleCheckCounts: map[string]int{"hello-world/polecat": 0},
		RunningSessions:  map[string]bool{"polecat-mc-1": true},
		Now:              now,
	})
	assertAsleep(t, result, "polecat-mc-1")
}

// ---------------------------------------------------------------------------
// currently_processing_bead_id divergence (#1893)
// ---------------------------------------------------------------------------

func TestAssignedWork_RecordsAnchorBeadID(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery",
			State: "active", NamedIdentity: "hello-world/refinery",
		}},
		WorkBeads:       []AwakeWorkBead{{ID: "wb-77", Assignee: "hello-world/refinery", Status: "in_progress"}},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	d := result["hello-world--refinery"]
	if d.AssignedWorkBeadID != "wb-77" {
		t.Fatalf("AssignedWorkBeadID = %q, want %q", d.AssignedWorkBeadID, "wb-77")
	}
	if d.RequiresFreshCycle {
		t.Fatalf("RequiresFreshCycle = true, want false (no recorded current bead)")
	}
}

func TestAssignedWork_SameAsCurrentBead_NoFreshCycle(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "hello-world/refinery"}},
		NamedSessions: []AwakeNamedSession{{Identity: "hello-world/refinery", Template: "hello-world/refinery", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "hello-world--refinery", Template: "hello-world/refinery",
			State: "active", NamedIdentity: "hello-world/refinery",
			CurrentlyProcessingBeadID: "wb-77",
		}},
		WorkBeads:       []AwakeWorkBead{{ID: "wb-77", Assignee: "hello-world/refinery", Status: "in_progress"}},
		RunningSessions: map[string]bool{"hello-world--refinery": true},
		Now:             now,
	})
	d := result["hello-world--refinery"]
	if d.AssignedWorkBeadID != "wb-77" {
		t.Fatalf("AssignedWorkBeadID = %q, want %q", d.AssignedWorkBeadID, "wb-77")
	}
	if d.RequiresFreshCycle {
		t.Fatalf("RequiresFreshCycle = true, want false — recorded bead still anchors")
	}
}

func TestAssignedWork_DifferentBead_EmitsFreshCycle(t *testing.T) {
	// Patrol formula reassigned the witness from wb-1 to wb-2. Only wb-2 is
	// visible to the reconciler (wb-1 was burned/closed). The recorded
	// current bead no longer appears among the assigned work, so the new
	// bead becomes the anchor and the divergence fires fresh-cycle.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/witness"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/witness", Template: "gascity/witness", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "gascity--witness", Template: "gascity/witness",
			State: "active", NamedIdentity: "gascity/witness",
			CurrentlyProcessingBeadID: "wb-1",
		}},
		WorkBeads:       []AwakeWorkBead{{ID: "wb-2", Assignee: "gascity/witness", Status: "in_progress"}},
		RunningSessions: map[string]bool{"gascity--witness": true},
		Now:             now,
	})
	d := result["gascity--witness"]
	if d.AssignedWorkBeadID != "wb-2" {
		t.Fatalf("AssignedWorkBeadID = %q, want %q", d.AssignedWorkBeadID, "wb-2")
	}
	if !d.RequiresFreshCycle {
		t.Fatal("RequiresFreshCycle = false, want true — assigned bead differs from recorded current")
	}
}

func TestAssignedWork_PrefersRecordedCurrentBeadOverOthers(t *testing.T) {
	// Crash recovery: two work beads are assigned to the same session, and
	// the bead recorded as the current one is among them. ComputeAwakeSet
	// must pick the recorded bead as the anchor — otherwise the agent
	// would restart on whichever bead happened to be listed first and
	// abandon the work it was last actively processing.
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/witness"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/witness", Template: "gascity/witness", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "gascity--witness", Template: "gascity/witness",
			State: "asleep", NamedIdentity: "gascity/witness",
			CurrentlyProcessingBeadID: "wb-current",
		}},
		WorkBeads: []AwakeWorkBead{
			{ID: "wb-other", Assignee: "gascity/witness", Status: "open", Ready: true},
			{ID: "wb-current", Assignee: "gascity/witness", Status: "open", Ready: true},
		},
		Now: now,
	})
	d := result["gascity--witness"]
	if d.AssignedWorkBeadID != "wb-current" {
		t.Fatalf("AssignedWorkBeadID = %q, want wb-current — recorded current bead must win the anchor selection", d.AssignedWorkBeadID)
	}
	if d.RequiresFreshCycle {
		t.Fatal("RequiresFreshCycle = true, want false — recorded bead still in assigned set")
	}
}

func TestAssignedWork_NoRecordedCurrent_FirstMatchAnchors(t *testing.T) {
	result := computeAwakeSetChecked(t, AwakeInput{
		Agents:        []AwakeAgent{{QualifiedName: "gascity/witness"}},
		NamedSessions: []AwakeNamedSession{{Identity: "gascity/witness", Template: "gascity/witness", Mode: "on_demand"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "mc-1", SessionName: "gascity--witness", Template: "gascity/witness",
			State: "asleep", NamedIdentity: "gascity/witness",
		}},
		WorkBeads: []AwakeWorkBead{
			{ID: "wb-a", Assignee: "gascity/witness", Status: "in_progress"},
			{ID: "wb-b", Assignee: "gascity/witness", Status: "in_progress"},
		},
		Now: now,
	})
	d := result["gascity--witness"]
	if d.AssignedWorkBeadID != "wb-a" {
		t.Fatalf("AssignedWorkBeadID = %q, want wb-a (first match when no current bead recorded)", d.AssignedWorkBeadID)
	}
	if d.RequiresFreshCycle {
		t.Fatal("RequiresFreshCycle = true, want false — no recorded current means no divergence")
	}
}

// ---------------------------------------------------------------------------
// Fresh-cycle divergence compares workflow roots, not anchor bead ids
// (sys-by2243.118): advancing to the next step of the same molecule is not a
// reassignment; being pointed at another workflow or a standalone bead is.
// ---------------------------------------------------------------------------

// All cases anchor on the closed step-1; only the recorded root and the
// remaining assigned work vary.
func freshCycleInput(recordedRoot string, work []AwakeWorkBead) AwakeInput {
	return AwakeInput{
		Agents: []AwakeAgent{{QualifiedName: "rig/hudson"}},
		SessionBeads: []AwakeSessionBead{{
			ID: "gc-1", SessionName: "hudson-gc-1", Template: "rig/hudson",
			State:                           "active",
			CurrentlyProcessingBeadID:       "step-1",
			CurrentlyProcessingWorkflowRoot: recordedRoot,
		}},
		WorkBeads:       work,
		RunningSessions: map[string]bool{"hudson-gc-1": true},
		Now:             now,
	}
}

func TestAssignedWork_NextStepOfSameWorkflow_NoFreshCycle(t *testing.T) {
	// Step 1 (recorded) was closed, so it is no longer among the assigned work;
	// steps 2 and 3 of the same molecule remain assigned to the session.
	d := ComputeAwakeSet(freshCycleInput("root-A", []AwakeWorkBead{
		{ID: "step-2", Assignee: "hudson-gc-1", Status: "open", Ready: true, WorkflowRoot: "root-A"},
		{ID: "step-3", Assignee: "hudson-gc-1", Status: "open", Ready: true, WorkflowRoot: "root-A"},
	}))["hudson-gc-1"]
	if d.AssignedWorkBeadID != "step-2" || d.AssignedWorkflowRoot != "root-A" {
		t.Fatalf("anchor = %q root %q, want step-2 / root-A", d.AssignedWorkBeadID, d.AssignedWorkflowRoot)
	}
	if d.RequiresFreshCycle {
		t.Fatal("RequiresFreshCycle = true, want false — next step of the same workflow is not a reassignment")
	}
}

func TestAssignedWork_PrefersSiblingStepOverUnrelatedCandidate(t *testing.T) {
	d := ComputeAwakeSet(freshCycleInput("root-A", []AwakeWorkBead{
		{ID: "other", Assignee: "hudson-gc-1", Status: "in_progress", WorkflowRoot: "root-B"},
		{ID: "step-2", Assignee: "hudson-gc-1", Status: "open", Ready: true, WorkflowRoot: "root-A"},
	}))["hudson-gc-1"]
	if d.AssignedWorkBeadID != "step-2" {
		t.Fatalf("anchor = %q, want the sibling step-2 over the first candidate", d.AssignedWorkBeadID)
	}
	if d.RequiresFreshCycle {
		t.Fatal("RequiresFreshCycle = true, want false")
	}
}

func TestAssignedWork_DifferentWorkflow_EmitsFreshCycle(t *testing.T) {
	d := ComputeAwakeSet(freshCycleInput("root-A", []AwakeWorkBead{
		{ID: "step-9", Assignee: "hudson-gc-1", Status: "open", Ready: true, WorkflowRoot: "root-B"},
	}))["hudson-gc-1"]
	if !d.RequiresFreshCycle || d.AssignedWorkBeadID != "step-9" {
		t.Fatalf("decision = %+v, want fresh cycle onto step-9 (different workflow)", d)
	}
}

func TestAssignedWork_StandaloneReassign_EmitsFreshCycle(t *testing.T) {
	// The #1893 case: an operator points the alive session at a standalone bead.
	d := ComputeAwakeSet(freshCycleInput("root-A", []AwakeWorkBead{
		{ID: "wb-solo", Assignee: "hudson-gc-1", Status: "in_progress"},
	}))["hudson-gc-1"]
	if !d.RequiresFreshCycle || d.AssignedWorkBeadID != "wb-solo" || d.AssignedWorkflowRoot != "" {
		t.Fatalf("decision = %+v, want fresh cycle onto standalone wb-solo", d)
	}
}

func TestAssignedWork_LegacySessionWithoutRecordedRoot_KeepsIDRule(t *testing.T) {
	// A session that recorded an anchor before roots existed keeps the id-only
	// divergence until its next wake stamps a root.
	d := ComputeAwakeSet(freshCycleInput("", []AwakeWorkBead{
		{ID: "step-2", Assignee: "hudson-gc-1", Status: "open", Ready: true, WorkflowRoot: "root-A"},
	}))["hudson-gc-1"]
	if !d.RequiresFreshCycle {
		t.Fatal("RequiresFreshCycle = false, want true — no recorded root to compare")
	}
}
