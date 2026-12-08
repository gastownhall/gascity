package main

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

const unmetDemandTemplate = "worker"

// unmetDemandTestTracer returns an enabled tracer with a real arm store, so an
// auto-arm the demand pass triggers lands exactly as it does in the controller.
func unmetDemandTestTracer(t *testing.T, cityDir string) *SessionReconcilerTracer {
	t.Helper()
	tracer := newSessionReconcilerTracer(cityDir, "unmet-town", io.Discard)
	if !tracer.Enabled() {
		t.Fatal("tracer should be enabled")
	}
	return tracer
}

// unmetDemandCity is a pool whose demand either can never become a session
// (capped: the workspace cap is spent) or becomes one (open: there is headroom).
func unmetDemandCity(capped bool) *config.City {
	cfg := &config.City{
		Agents: []config.Agent{{
			Name:              unmetDemandTemplate,
			StartCommand:      "true",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(5),
		}},
	}
	if capped {
		workspaceMax := 0
		cfg.Workspace.MaxActiveSessions = &workspaceMax
	}
	return cfg
}

// unmetDemandStore holds one routed, unclaimed work bead for the pool, and a
// session bead still being created for it when inFlight is set.
func unmetDemandStore(t *testing.T, inFlight bool) *beads.MemStore {
	t.Helper()
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:    "queued work",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": unmetDemandTemplate},
	}); err != nil {
		t.Fatalf("create routed work: %v", err)
	}
	if inFlight {
		if _, err := store.Create(beads.Bead{
			Title:  unmetDemandTemplate,
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:worker-1"},
			Metadata: map[string]string{
				"template":                  unmetDemandTemplate,
				"session_name":              "worker-mc-starting",
				"agent_name":                "worker-1",
				"session_origin":            "ephemeral",
				"pool_managed":              boolMetadata(true),
				"pool_slot":                 "1",
				"pending_create_claim":      boolMetadata(true),
				"pending_create_started_at": time.Now().UTC().Format(time.RFC3339),
				"state":                     "creating",
			},
		}); err != nil {
			t.Fatalf("create session bead: %v", err)
		}
	}
	return store
}

// unmetDemandTick runs one controller demand pass over store at the given
// decision time, inside its own trace cycle.
func unmetDemandTick(t *testing.T, tracer *SessionReconcilerTracer, cfg *config.City, store beads.Store, at time.Time) DesiredStateResult {
	t.Helper()
	snapshot, err := loadSessionBeadSnapshot(store)
	if err != nil {
		t.Fatalf("load session snapshot: %v", err)
	}
	cycle := tracer.BeginCycle(TraceTickTriggerPatrol, "", at, cfg)
	if cycle == nil {
		t.Fatal("BeginCycle returned nil")
	}
	var stderr strings.Builder
	result := buildDesiredStateWithSessionBeadsAt("test-city", t.TempDir(), at, at, cfg, runtime.NewFake(), store, nil, snapshot, cycle, &stderr)
	if err := cycle.End(TraceCompletionCompleted, map[string]any{}); err != nil {
		t.Fatalf("End: %v\nstderr:\n%s", err, stderr.String())
	}
	return result
}

// unmetDemandAutoArm returns the auto arm held for the pool, if any.
func unmetDemandAutoArm(tracer *SessionReconcilerTracer) (TraceArm, bool) {
	tracer.mu.Lock()
	defer tracer.mu.Unlock()
	arm, ok := tracer.lastArms[traceScopeKey(TraceArmScopeTemplate, unmetDemandTemplate, TraceArmSourceAuto)]
	return arm, ok
}

func TestUnmetPoolDemandAutoArmsPastWindow(t *testing.T) {
	cityDir := t.TempDir()
	tracer := unmetDemandTestTracer(t, cityDir)
	cfg := unmetDemandCity(true)
	store := unmetDemandStore(t, false)
	t0 := time.Now().UTC()

	if got := unmetDemandTick(t, tracer, cfg, store, t0).ScaleCheckCounts[unmetDemandTemplate]; got != 1 {
		t.Fatalf("ScaleCheckCounts[%s] = %d, want 1: the fixture must carry demand", unmetDemandTemplate, got)
	}
	unmetDemandTick(t, tracer, cfg, store, t0.Add(poolUnmetDemandTraceWindow-time.Second))
	if arm, ok := unmetDemandAutoArm(tracer); ok {
		t.Fatalf("auto arm %#v exists before the window elapsed", arm)
	}

	unmetDemandTick(t, tracer, cfg, store, t0.Add(poolUnmetDemandTraceWindow))
	arm, ok := unmetDemandAutoArm(tracer)
	if !ok {
		t.Fatal("no auto arm once unmet demand waited the full window")
	}
	if arm.TriggerReason != string(TraceReasonUnmetDemand) {
		t.Fatalf("arm trigger reason = %q, want %q", arm.TriggerReason, TraceReasonUnmetDemand)
	}
	if arm.Level != TraceModeDetail {
		t.Fatalf("arm level = %q, want %q", arm.Level, TraceModeDetail)
	}

	if err := tracer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Trace-control records name their template in scope_value, not Template, so
	// read everything and match each record type on its own field.
	records, err := ReadTraceRecords(traceCityRuntimeDir(cityDir), TraceFilter{})
	if err != nil {
		t.Fatalf("ReadTraceRecords: %v", err)
	}
	var decision *SessionReconcilerTraceRecord
	var started bool
	for i := range records {
		rec := &records[i]
		if rec.RecordType == TraceRecordTraceControl && rec.Fields["action"] == "start" &&
			rec.Fields["scope_value"] == unmetDemandTemplate && rec.ReasonCode == TraceReasonUnmetDemand {
			started = true
		}
		if rec.RecordType == TraceRecordDecision && rec.Template == unmetDemandTemplate && rec.ReasonCode == TraceReasonUnmetDemand {
			decision = rec
		}
	}
	if !started {
		t.Fatalf("no trace-control start record carrying %q; records=%#v", TraceReasonUnmetDemand, records)
	}
	if decision == nil {
		t.Fatalf("no unmet-demand decision record; records=%#v", records)
	}
	if decision.SiteCode != TraceSitePoolDemandCompute {
		t.Fatalf("decision site = %q, want %q", decision.SiteCode, TraceSitePoolDemandCompute)
	}
	if got := unmetDemandFieldInt(t, decision.Fields, "scale_check"); got != 1 {
		t.Fatalf("scale_check = %d, want 1", got)
	}
	if got, want := unmetDemandFieldInt(t, decision.Fields, "waiting_ms"), int(poolUnmetDemandTraceWindow.Milliseconds()); got != want {
		t.Fatalf("waiting_ms = %d, want %d", got, want)
	}
	if got, want := unmetDemandFieldInt(t, decision.Fields, "window_ms"), int(poolUnmetDemandTraceWindow.Milliseconds()); got != want {
		t.Fatalf("window_ms = %d, want %d", got, want)
	}
}

// Demand that goes away, or is served, ends the wait: unmet demand that returns
// later starts a fresh window rather than resuming the old one.
func TestUnmetPoolDemandWaitRestartsWhenDemandEnds(t *testing.T) {
	tracer := unmetDemandTestTracer(t, t.TempDir())
	t.Cleanup(func() { _ = tracer.Close() })
	cfg := unmetDemandCity(true)
	waiting := unmetDemandStore(t, false)
	idle := beads.NewMemStore()
	t0 := time.Now().UTC()

	unmetDemandTick(t, tracer, cfg, waiting, t0)
	unmetDemandTick(t, tracer, cfg, idle, t0.Add(poolUnmetDemandTraceWindow/2))
	// Past the window from t0, but not from the restart at the next tick.
	unmetDemandTick(t, tracer, cfg, waiting, t0.Add(poolUnmetDemandTraceWindow+time.Second))
	unmetDemandTick(t, tracer, cfg, waiting, t0.Add(poolUnmetDemandTraceWindow+2*time.Second))
	if arm, ok := unmetDemandAutoArm(tracer); ok {
		t.Fatalf("auto arm %#v exists although the unmet wait restarted", arm)
	}
}

func TestUnmetPoolDemandDoesNotArmWhileSessionIsCreatedForDemand(t *testing.T) {
	tests := []struct {
		name     string
		inFlight bool
	}{
		{name: "demand becomes a new session request"},
		{name: "demand reuses a session already being created", inFlight: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracer := unmetDemandTestTracer(t, t.TempDir())
			t.Cleanup(func() { _ = tracer.Close() })
			cfg := unmetDemandCity(false)
			t0 := time.Now().UTC()

			// A fresh store each tick: the pass's own creates must not feed the
			// next tick, so every tick faces the same demand and the same cap.
			unmetDemandTick(t, tracer, cfg, unmetDemandStore(t, tt.inFlight), t0)
			result := unmetDemandTick(t, tracer, cfg, unmetDemandStore(t, tt.inFlight), t0.Add(2*poolUnmetDemandTraceWindow))
			if got := result.ScaleCheckCounts[unmetDemandTemplate]; got != 1 {
				t.Fatalf("ScaleCheckCounts[%s] = %d, want 1: the fixture must carry demand", unmetDemandTemplate, got)
			}
			if arm, ok := unmetDemandAutoArm(tracer); ok {
				t.Fatalf("auto arm %#v exists although a session is being created for the demand", arm)
			}
		})
	}
}

func TestUnmetPoolDemandNeverArmsWithoutDemand(t *testing.T) {
	tracer := unmetDemandTestTracer(t, t.TempDir())
	t.Cleanup(func() { _ = tracer.Close() })
	cfg := unmetDemandCity(true)
	idle := beads.NewMemStore()
	t0 := time.Now().UTC()

	unmetDemandTick(t, tracer, cfg, idle, t0)
	unmetDemandTick(t, tracer, cfg, idle, t0.Add(2*poolUnmetDemandTraceWindow))
	if arm, ok := unmetDemandAutoArm(tracer); ok {
		t.Fatalf("auto arm %#v exists for a pool with no demand", arm)
	}
}

// A template whose canonical singleton alias a live session holds has its
// demand served by that session, however long the demand waits.
func TestRecordUnmetPoolDemandSkipsAliasHeldTemplate(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{poolAgent("mayor", "", intPtr(1), 0)}}
	holder := beads.Bead{
		ID:     "sess-holder",
		Status: "open",
		Type:   sessionBeadType,
		Metadata: map[string]string{
			"session_name":   "mayor",
			"template":       "mayor",
			"alias":          "mayor",
			"session_origin": "named",
			"state":          "active",
		},
	}
	counts := map[string]int{"mayor": 2}

	for _, tt := range []struct {
		name     string
		sessions []beads.Bead
		wantArm  bool
	}{
		{name: "alias held", sessions: []beads.Bead{holder}},
		{name: "alias free", wantArm: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tracer := unmetDemandTestTracer(t, t.TempDir())
			t.Cleanup(func() { _ = tracer.Close() })
			t0 := time.Now().UTC()
			for _, at := range []time.Time{t0, t0.Add(poolUnmetDemandTraceWindow)} {
				cycle := tracer.BeginCycle(TraceTickTriggerPatrol, "", at, cfg)
				recordUnmetPoolDemand(cycle, cfg, sessionInfosFromBeads(tt.sessions), nil, counts, nil, at)
				if err := cycle.End(TraceCompletionCompleted, map[string]any{}); err != nil {
					t.Fatalf("End: %v", err)
				}
			}
			tracer.mu.Lock()
			_, armed := tracer.lastArms[traceScopeKey(TraceArmScopeTemplate, "mayor", TraceArmSourceAuto)]
			tracer.mu.Unlock()
			if armed != tt.wantArm {
				t.Fatalf("auto arm held = %v, want %v", armed, tt.wantArm)
			}
		})
	}
}

func TestShouldAutoArmForTraceUnmetDemand(t *testing.T) {
	if !shouldAutoArmForTrace(TraceReasonUnmetDemand, TraceOutcomeDeferred) {
		t.Fatalf("%q must auto-arm detail tracing", TraceReasonUnmetDemand)
	}
}

// unmetDemandFieldInt reads an integer field from a record that was
// round-tripped through the JSONL store, where numbers decode as float64.
func unmetDemandFieldInt(t *testing.T, fields map[string]any, key string) int {
	t.Helper()
	switch v := fields[key].(type) {
	case int:
		return v
	case float64:
		return int(v)
	default:
		t.Fatalf("trace field %s = %#v, want a number", key, fmt.Sprint(fields[key]))
		return 0
	}
}
