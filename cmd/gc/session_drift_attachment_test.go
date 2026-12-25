package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

func newAttachmentDriftEnv(t *testing.T) (*reconcilerTestEnv, beads.Bead) {
	t.Helper()
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	b := env.createSessionBead("worker", "worker")
	env.markSessionActive(&b)
	env.setSessionMetadata(&b, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})
	return env, b
}

func advanceAttachmentDrift(env *reconcilerTestEnv, id string) {
	advanceSessionDrainsWithSessionsTraced(env.city, env.dt, env.sp, env.store,
		func(got string) (sessionpkg.Info, bool) { return env.sessionInfo(got), got == id },
		map[string]wakeEvaluation{}, env.cfg, env.clk, nil)
}

// Exercise the deadline owner directly: Phase 1 may have skipped the drift
// site because its runtime observation failed. Its earlier guard cannot
// authorize a later destructive stop on a different attachment reading.
func TestConfigDriftDeadlineRechecksAttachment(t *testing.T) {
	for _, probe := range []string{"attached", "unknown", "other_probe_error"} {
		for _, ack := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ack_%t", probe, ack), func(t *testing.T) {
				env, b := newAttachmentDriftEnv(t)
				if !beginSessionDrainInfo(env.sessionInfo(b.ID), env.sp, env.dt, "config-drift", env.clk, defaultDrainTimeout) {
					t.Fatal("failed to enqueue detached config-drift drain")
				}
				ds := env.dt.get(b.ID)
				if ack {
					if err := setReconcilerDrainAckMetadata(env.sp, "worker", ds); err != nil {
						t.Fatal(err)
					}
					ds.ackSet = true
				}
				switch probe {
				case "attached":
					env.sp.SetAttached("worker", true)
				case "unknown":
					env.sp.AttachedErrors["worker"] = fmt.Errorf("client view unknown: %w", runtime.ErrRuntimeUnavailable)
				default:
					env.sp.AttachedErrors["worker"] = fmt.Errorf("socket table unreadable")
				}
				env.clk.Time = ds.deadline.Add(time.Second)
				advanceAttachmentDrift(env, b.ID)
				if !env.sp.IsRunning("worker") {
					t.Error("deadline stopped a session whose attachment probe holds")
				}
				if n := env.sp.CountCalls("Stop", "worker"); n != 0 {
					t.Errorf("Stop calls = %d, want 0", n)
				}
				if env.dt.get(b.ID) != nil {
					t.Error("expired config-drift drain must be canceled on attachment hold")
				}
				if got, err := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); err != nil || got != "" {
					t.Errorf("controller ack after cancellation = %q, %v, want empty", got, err)
				}
				if got := env.sessionInfo(b.ID); got.SleepReason != "" {
					t.Errorf("held session acquired sleep reason %q", got.SleepReason)
				}
			})
		}
	}
}

func TestConfigDriftDeadlineDetachedAndOtherReasonsProceed(t *testing.T) {
	for _, reason := range []string{"config-drift", "orphaned", "suspended"} {
		t.Run(reason, func(t *testing.T) {
			env, b := newAttachmentDriftEnv(t)
			if !beginSessionDrainInfo(env.sessionInfo(b.ID), env.sp, env.dt, reason, env.clk, defaultDrainTimeout) {
				t.Fatal("drain not enqueued")
			}
			if reason != "config-drift" {
				env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
			}
			env.clk.Time = env.dt.get(b.ID).deadline.Add(time.Second)
			advanceAttachmentDrift(env, b.ID)
			if env.sp.IsRunning("worker") {
				t.Error("detached drift or explicit lifecycle drain must still complete")
			}
			if env.dt.get(b.ID) != nil {
				t.Error("completed drain remains tracked")
			}
		})
	}
}

func TestConfigDriftDeadlinePreservesAgentAck(t *testing.T) {
	env, b := newAttachmentDriftEnv(t)
	if !beginSessionDrainInfo(env.sessionInfo(b.ID), env.sp, env.dt, "config-drift", env.clk, defaultDrainTimeout) {
		t.Fatal("drain not enqueued")
	}
	// The agent replaced the acknowledgement after the controller signaled.
	// Cancellation owns the tracked drain, never the agent's request.
	env.dt.get(b.ID).ackSet = true
	if err := env.sp.SetMeta("worker", "GC_DRAIN_ACK", "1"); err != nil {
		t.Fatal(err)
	}
	env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
	env.clk.Time = env.dt.get(b.ID).deadline.Add(time.Second)
	advanceAttachmentDrift(env, b.ID)
	if !env.sp.IsRunning("worker") {
		t.Error("config-drift deadline stopped a held session")
	}
	if env.dt.get(b.ID) != nil {
		t.Error("held config-drift drain was not canceled")
	}
	if ack, err := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); err != nil || ack != "1" {
		t.Errorf("agent ack = %q, %v, want 1", ack, err)
	}
}

func TestConfigDriftUnknownHoldExpiresAfterDetach(t *testing.T) {
	env, b := newAttachmentDriftEnv(t)
	env.reconcile([]beads.Bead{b})
	if env.dt.get(b.ID) == nil {
		t.Fatal("detached drift did not queue a drain")
	}
	env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
	env.clk.Time = env.dt.get(b.ID).deadline.Add(time.Second)
	fresh, err := env.store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{fresh}, map[string]int{"worker": 1}, newDrainOps(env.sp))
	if !env.sp.IsRunning("worker") || env.dt.get(b.ID) != nil {
		t.Fatal("unknown attachment at deadline must cancel the drain and retain the runtime")
	}
	delete(env.sp.AttachedErrors, "worker")
	env.clk.Time = env.clk.Now().Add(sessionAttachedConfigDriftFalseNegativeLimit + time.Second)
	fresh, err = env.store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.reconcile([]beads.Bead{fresh})
	if ds := env.dt.get(b.ID); ds == nil || ds.reason != "config-drift" {
		t.Fatal("detached session did not resume config-drift reconciliation after guard expiry")
	}
	fresh, err = env.store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{fresh}, map[string]int{"worker": 1}, newDrainOps(env.sp))
	waitAsyncStopsForTest(t, env.stops)
	if env.sp.IsRunning("worker") {
		t.Error("resumed drift drain did not stop after detachment")
	}
}

func TestConfigDriftUnknownBeforeDeadlineRetainsDrain(t *testing.T) {
	env, b := newAttachmentDriftEnv(t)
	env.reconcile([]beads.Bead{b})
	ds := env.dt.get(b.ID)
	if ds == nil {
		t.Fatal("detached drift did not queue a drain")
	}
	env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
	env.clk.Time = ds.deadline.Add(-time.Second)
	advanceAttachmentDrift(env, b.ID)
	if env.dt.get(b.ID) != ds || !env.sp.IsRunning("worker") {
		t.Fatal("pre-deadline uncertainty must retain the queued drain")
	}
	delete(env.sp.AttachedErrors, "worker")
	fresh, err := env.store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{fresh}, map[string]int{"worker": 1}, newDrainOps(env.sp))
	waitAsyncStopsForTest(t, env.stops)
	if env.sp.IsRunning("worker") {
		t.Error("detachment before deadline did not allow the queued drain to stop")
	}
}

func TestConfigDriftUnknownHoldsAllDriftModes(t *testing.T) {
	for _, named := range []bool{false, true} {
		for _, launchOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("named_%t/launch_only_%t", named, launchOnly), func(t *testing.T) {
				env, b := newAttachmentDriftEnv(t)
				if named {
					env.setSessionMetadata(&b, map[string]string{
						namedSessionMetadataKey: "true", namedSessionIdentityMetadata: "worker", namedSessionModeMetadata: "on_demand",
					})
				}
				if launchOnly {
					old := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(b.ID))
					old.Command = "stale-command"
					env.setSessionMetadata(&b, map[string]string{
						"started_config_hash":    runtime.CoreFingerprint(old),
						"started_provision_hash": runtime.ProvisionFingerprint(old),
						"started_launch_hash":    runtime.LaunchFingerprint(old),
					})
				}
				starts := env.sp.CountCalls("Start", "worker")
				env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
				env.reconcile([]beads.Bead{b})
				if !env.sp.IsRunning("worker") || env.dt.get(b.ID) != nil {
					t.Error("unknown attachment must retain the session without a config-drift drain")
				}
				if env.sp.CountCalls("Stop", "worker") != 0 || env.sp.CountCalls("Relaunch", "worker") != 0 || env.sp.CountCalls("Start", "worker") != starts {
					t.Error("unknown attachment restarted or relaunched the session")
				}
			})
		}
	}
}

func TestConfigDriftUnknownAlsoProtectsStallRecycle(t *testing.T) {
	env, b, name := newProgressStallTestEnv(t)
	env.sp.AttachedErrors[name] = runtime.ErrRuntimeUnavailable
	env.reconcileAtPath(t.TempDir(), []beads.Bead{b})
	if !env.sp.IsRunning(name) || env.sp.CountCalls("Stop", name) != 0 {
		t.Fatal("unknown attachment recycled a stalled session")
	}
}

func TestConfigDriftUnknownAlsoProtectsPoolIdleDrain(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued_%t", queued), func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			noAttach := false
			env.cfg = &config.City{
				SessionSleep: config.SessionSleepConfig{NonInteractive: "60s"},
				Agents:       []config.Agent{{Name: "worker", Attach: &noAttach}},
			}
			env.sp.SleepCapabilityValue = runtime.SessionSleepCapabilityTimedOnly
			env.addDesired("worker", "worker", true)
			b := env.createSessionBead("worker", "worker")
			env.markSessionActive(&b)
			env.setSessionMetadata(&b, map[string]string{"last_woke_at": env.clk.Now().Add(-2 * time.Minute).Format(time.RFC3339)})
			if queued {
				env.setSessionMetadata(&b, map[string]string{"sleep_intent": sleepIntentIdle})
				if !beginSessionDrainInfo(env.sessionInfo(b.ID), env.sp, env.dt, "idle", env.clk, defaultDrainTimeout) {
					t.Fatal("idle drain not enqueued")
				}
			}
			env.sp.SetActivity("worker", env.clk.Now().Add(-2*time.Minute))
			env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
			runAttachedSessionPasses(t, env, b.ID, map[string]int{"worker": 1}, nil)
			if ds := env.dt.get(b.ID); ds != nil {
				t.Errorf("unknown attachment left an idle drain: %+v", ds)
			}
			if !env.sp.IsRunning("worker") || env.sp.CountCalls("Stop", "worker") != 0 {
				t.Error("unknown attachment stopped the idle pool session")
			}
			if got := env.sessionInfo(b.ID).SleepReason; got != "" {
				t.Errorf("unknown attachment recorded sleep reason %q", got)
			}
		})
	}
}

func TestConfigDriftAttachmentUnknownLogsOncePerEpisode(t *testing.T) {
	for _, site := range []string{"lifecycle", "config_drift"} {
		t.Run(site, func(t *testing.T) {
			env, b := newAttachmentDriftEnv(t)
			line := "observing config-drift attachment for worker:"
			if site == "lifecycle" {
				env.cfg.SessionSleep.InteractiveResume = "60s"
				line = "after attachment observation failure:"
			}
			current := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(b.ID))
			for episode := 0; episode < 2; episode++ {
				hash := runtime.CoreFingerprint(current)
				if site == "config_drift" {
					old := current
					old.Command = "old-command"
					hash = runtime.CoreFingerprint(old)
				}
				env.setSessionMetadata(&b, map[string]string{"started_config_hash": hash})
				env.sp.AttachedErrors["worker"] = runtime.ErrRuntimeUnavailable
				for tick := 0; tick < 3; tick++ {
					fresh, err := env.store.Get(b.ID)
					if err != nil {
						t.Fatal(err)
					}
					env.reconcile([]beads.Bead{fresh})
				}
				if n := strings.Count(env.stderr.String(), line); n != episode+1 {
					t.Errorf("deferral lines after episode %d = %d, want %d; stderr=%s", episode+1, n, episode+1, env.stderr.String())
				}
				if n := env.sp.CountCalls("Stop", "worker"); n != 0 {
					t.Errorf("unknown attachment caused %d stops", n)
				}
				delete(env.sp.AttachedErrors, "worker")
				env.setSessionMetadata(&b, map[string]string{"started_config_hash": runtime.CoreFingerprint(current)})
				fresh, err := env.store.Get(b.ID)
				if err != nil {
					t.Fatal(err)
				}
				env.reconcile([]beads.Bead{fresh})
			}
		})
	}
}
