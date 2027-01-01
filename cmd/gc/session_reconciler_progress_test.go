package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

type assignedWorkListErrorStore struct {
	beads.Store
	err error
}

func (s *assignedWorkListErrorStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Status == "open" || query.Status == "in_progress" {
		return nil, s.err
	}
	return s.Store.List(query)
}

type sessionObservationGetErrorStore struct {
	beads.Store
	id        string
	remaining int
	err       error
}

func (s *sessionObservationGetErrorStore) Get(id string) (beads.Bead, error) {
	if id == s.id && s.remaining > 0 {
		s.remaining--
		return beads.Bead{}, s.err
	}
	return s.Store.Get(id)
}

func newProgressStallTestEnv(t *testing.T) (*restartRequestTestEnv, beads.Bead, string) {
	t.Helper()

	env := newRestartRequestTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Session: config.SessionConfig{
			ProgressStallTimeout: "30m",
			StartupTimeout:       "60s",
		},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: restartRequestTestIntPtr(1)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:      "true",
		SessionName:  sessionName,
		TemplateName: "worker",
		ResolvedProvider: &config.ResolvedProvider{
			Name:          "zai",
			SessionIDFlag: "--session-id",
		},
	}

	session := env.createSessionBead(sessionName)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
		"state":                      "active",
		"session_key":                "original-key",
		"started_config_hash":        "hash-before-restart",
	})
	// The runtime runs the incarnation the row names, so input fenced to the
	// row reaches it.
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{
		Command: "true",
		Env:     map[string]string{runtime.InstanceTokenEnv: session.Metadata["instance_token"]},
	}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	if err := env.sp.SetMeta(sessionName, "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	env.sp.SetActivity(sessionName, env.clk.Now().Add(-time.Hour))

	return env, session, sessionName
}

func (e *restartRequestTestEnv) reconcileAtPath(cityPath string, sessions []beads.Bead) {
	e.reconcileAtPathWithProvider(cityPath, e.sp, sessions)
}

// reconcileAtPathWithDrainOps is reconcileAtPathWithProvider with an injected
// drainOps, so a test can seed a controller drain-ack (dops.isDrainAcked) — the
// gate on the two finalizeDrainAckStoppedSession call sites that live below the
// drain-ack-stop-pending fast path (the orphan drain-ack close and the
// reconciler-owned drain-ack close). Everything else matches reconcileAtPath.
func (e *restartRequestTestEnv) reconcileAtPathWithDrainOps(cityPath string, sessions []beads.Bead, dops drainOps) {
	poolDesired := make(map[string]int)
	for _, tp := range e.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(e.cfg, "", e.store)
	_ = reconcileSessionBeadsAtPath(
		context.Background(),
		cityPath,
		sessions,
		e.desiredState,
		cfgNames,
		e.cfg,
		e.sp,
		e.store,
		dops,
		nil,
		nil,
		nil,
		e.dt,
		poolDesired,
		false,
		nil,
		"",
		nil,
		e.clk,
		e.rec,
		0,
		0,
		&e.stdout,
		&e.stderr,
		e.startOptions...,
	)
}

func (e *restartRequestTestEnv) reconcileAtPathWithProvider(cityPath string, sp runtime.Provider, sessions []beads.Bead) {
	poolDesired := make(map[string]int)
	for _, tp := range e.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(e.cfg, "", e.store)
	_ = reconcileSessionBeadsAtPath(
		context.Background(),
		cityPath,
		sessions,
		e.desiredState,
		cfgNames,
		e.cfg,
		sp,
		e.store,
		nil,
		nil,
		nil,
		nil,
		e.dt,
		poolDesired,
		false,
		nil,
		"",
		nil,
		e.clk,
		e.rec,
		0,
		0,
		&e.stdout,
		&e.stderr,
		e.startOptions...,
	)
}

func TestReconcileSessionBeads_ProgressStallRecyclesStaleClaimlessHealthySession(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; stale claim-less session should be recycled", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata["restart_requested"] != "" {
		t.Fatalf("restart_requested = %q, want cleared after restart handoff", got.Metadata["restart_requested"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	if !strings.Contains(env.stderr.String(), "progress-stalled") {
		t.Fatalf("stderr = %q, want progress-stalled diagnostic", env.stderr.String())
	}
}

func TestReconcileSessionBeads_ProgressStallRecyclesWithOpenAssignedWork(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	work, err := env.store.Create(beads.Bead{
		Title:    "ready work not yet claimed",
		Type:     "task",
		Assignee: sessionName,
	})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; open assigned work is not a held claim", sessionName)
	}
	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", work.ID, err)
	}
	if gotWork.Status != "open" {
		t.Fatalf("work status = %q, want open", gotWork.Status)
	}
	if gotWork.Assignee != sessionName {
		t.Fatalf("work assignee = %q, want %q", gotWork.Assignee, sessionName)
	}
}

func TestReconcileSessionBeads_ProgressStallDoesNotRecycleExemptOrSafeSessions(t *testing.T) {
	tests := []struct {
		name      string
		cityPath  func(t *testing.T) string
		configure func(t *testing.T, env *restartRequestTestEnv, session *beads.Bead, sessionName string)
		provider  func(env *restartRequestTestEnv) runtime.Provider
		wantLog   string
	}{
		{
			name: "attached session",
			configure: func(_ *testing.T, env *restartRequestTestEnv, _ *beads.Bead, sessionName string) {
				env.sp.SetAttached(sessionName, true)
			},
		},
		{
			name: "claim check error fails safe",
			configure: func(_ *testing.T, env *restartRequestTestEnv, _ *beads.Bead, _ string) {
				env.store = &assignedWorkListErrorStore{Store: env.store, err: errors.New("assigned work query failed")}
			},
			wantLog: "checking assigned work before progress-stall recycle",
		},
		{
			name: "attachment check error fails safe",
			configure: func(_ *testing.T, env *restartRequestTestEnv, session *beads.Bead, _ string) {
				env.store = &sessionObservationGetErrorStore{
					Store:     env.store,
					id:        session.ID,
					remaining: 1,
					err:       errors.New("attachment observation failed"),
				}
			},
			wantLog: "checking attachment before progress-stall recycle",
		},
		{
			name: "in-progress assigned work",
			configure: func(t *testing.T, env *restartRequestTestEnv, _ *beads.Bead, sessionName string) {
				t.Helper()
				work, err := env.store.Create(beads.Bead{
					Title:    "claimed work",
					Type:     "task",
					Assignee: sessionName,
				})
				if err != nil {
					t.Fatalf("Create(work): %v", err)
				}
				status := "in_progress"
				if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
					t.Fatalf("Update(work): %v", err)
				}
			},
		},
		{
			name: "provider health red",
			cityPath: func(t *testing.T) string {
				dir := t.TempDir()
				writeHealthCache(t, dir, "zai", "unhealthy", nowSecs())
				return dir
			},
		},
		{
			name: "recent provider activity",
			configure: func(_ *testing.T, env *restartRequestTestEnv, _ *beads.Bead, sessionName string) {
				env.sp.SetActivity(sessionName, env.clk.Now().Add(-time.Minute))
			},
		},
		{
			name: "unknown provider activity fails safe",
			provider: func(env *restartRequestTestEnv) runtime.Provider {
				return capabilityOverrideProvider{
					Provider: env.sp,
					caps: runtime.ProviderCapabilities{
						CanReportAttachment: true,
						CanReportActivity:   false,
					},
					sleepCap: runtime.SessionSleepCapabilityTimedOnly,
				}
			},
		},
		{
			name: "startup in-flight lease",
			configure: func(_ *testing.T, env *restartRequestTestEnv, session *beads.Bead, _ string) {
				env.setSessionMetadata(session, map[string]string{
					"pending_create_claim": "true",
					"state":                string(sessionpkg.StateCreating),
					"last_woke_at":         env.clk.Now().UTC().Format(time.RFC3339),
				})
			},
		},
		{
			name: "timeout below enforced minimum",
			configure: func(_ *testing.T, env *restartRequestTestEnv, _ *beads.Bead, sessionName string) {
				env.cfg.Session.ProgressStallTimeout = "30s"
				env.sp.SetActivity(sessionName, env.clk.Now().Add(-time.Minute))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env, session, sessionName := newProgressStallTestEnv(t)
			cityPath := t.TempDir()
			if tc.cityPath != nil {
				cityPath = tc.cityPath(t)
			}
			if tc.configure != nil {
				tc.configure(t, env, &session, sessionName)
			}
			sp := runtime.Provider(env.sp)
			if tc.provider != nil {
				sp = tc.provider(env)
			}

			env.reconcileAtPathWithProvider(cityPath, sp, []beads.Bead{session})

			if !env.sp.IsRunning(sessionName) {
				t.Fatalf("session %q was recycled; want it left running", sessionName)
			}
			got, err := env.store.Get(session.ID)
			if err != nil {
				t.Fatalf("store.Get(%s): %v", session.ID, err)
			}
			if got.Metadata["continuation_reset_pending"] != "" {
				t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
			}
			if strings.Contains(env.stderr.String(), "progress-stalled") {
				t.Fatalf("stderr = %q, want no progress-stalled diagnostic", env.stderr.String())
			}
			if tc.wantLog != "" && !strings.Contains(env.stderr.String(), tc.wantLog) {
				t.Fatalf("stderr = %q, want %q", env.stderr.String(), tc.wantLog)
			}
		})
	}
}

func TestReconcileSessionBeads_ClaimHolderStallRecyclesConfirmedHolder(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Session.ProgressStallTimeout = ""
	env.cfg.Session.ClaimHolderStallTimeout = "20m"

	work, err := env.store.Create(beads.Bead{Title: "claimed work", Type: "task", Assignee: sessionName})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	status := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update(work): %v", err)
	}

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; stale claim-holder should be recycled", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	if !strings.Contains(env.stderr.String(), "claim-holder-stalled") {
		t.Fatalf("stderr = %q, want claim-holder-stalled diagnostic", env.stderr.String())
	}
}

func TestReconcileSessionBeads_ClaimHolderStallFailsSafeWhenClaimIsUnknown(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Session.ProgressStallTimeout = ""
	env.cfg.Session.ClaimHolderStallTimeout = "20m"
	env.store = &assignedWorkListErrorStore{Store: env.store, err: errors.New("assigned work query failed")}

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q was recycled although claim ownership was unreadable", sessionName)
	}
	if strings.Contains(env.stderr.String(), "claim-holder-stalled") {
		t.Fatalf("stderr = %q, want no claim-holder stall diagnostic", env.stderr.String())
	}
	if !strings.Contains(env.stderr.String(), "checking assigned work before progress-stall recycle") {
		t.Fatalf("stderr = %q, want claim-read failure diagnostic", env.stderr.String())
	}
}

func TestReconcileSessionBeads_ClaimHolderStallDoesNotRestartIntoRedProvider(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Session.ProgressStallTimeout = ""
	env.cfg.Session.ClaimHolderStallTimeout = "20m"

	work, err := env.store.Create(beads.Bead{Title: "claimed work", Type: "task", Assignee: sessionName})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	status := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update(work): %v", err)
	}
	cityPath := t.TempDir()
	writeHealthCache(t, cityPath, "zai", "unhealthy", nowSecs())

	env.reconcileAtPath(cityPath, []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q was restarted into a known-unhealthy provider", sessionName)
	}
	if strings.Contains(env.stderr.String(), "claim-holder-stalled") {
		t.Fatalf("stderr = %q, want no claim-holder stall diagnostic", env.stderr.String())
	}
}

func TestReconcileSessionBeads_ClaimHolderStallKeepsPoolClaimForFreshWorker(t *testing.T) {
	env := newRestartRequestTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Session: config.SessionConfig{
			ClaimHolderStallTimeout: "20m",
			StartupTimeout:          "60s",
		},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "true",
			MinActiveSessions: restartRequestTestIntPtr(1),
			MaxActiveSessions: restartRequestTestIntPtr(1),
		}},
	}
	const sessionName = "worker-1"
	env.desiredState[sessionName] = TemplateParams{
		Command: "true", SessionName: sessionName, TemplateName: "worker",
		ResolvedProvider: &config.ResolvedProvider{Name: "zai", SessionIDFlag: "--session-id"},
	}
	session := env.createSessionBead(sessionName)
	env.setSessionMetadata(&session, map[string]string{
		"pool_slot":           "1",
		"state":               "active",
		"session_key":         "original-key",
		"started_config_hash": "hash-before-restart",
	})
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	if err := env.sp.SetMeta(sessionName, "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	env.sp.SetActivity(sessionName, env.clk.Now().Add(-time.Hour))

	work, err := env.store.Create(beads.Bead{Title: "claimed pool work", Type: "task", Assignee: session.ID})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	status := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update(work): %v", err)
	}

	// First pass performs the fresh-restart handoff. The worker is its pool's
	// minimum-floor member, proving that the idle-floor exemption cannot hide a
	// real claim. The handoff must leave the claim attached to the canonical
	// pool-session bead rather than silently reopen it.
	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})
	if env.sp.IsRunning(sessionName) {
		t.Fatalf("pool session %q still running after claim-holder restart request", sessionName)
	}
	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get(work): %v", err)
	}
	if gotWork.Status != "in_progress" || gotWork.Assignee != session.ID {
		t.Fatalf("work after stop = status=%q assignee=%q, want in_progress assigned to session %q", gotWork.Status, gotWork.Assignee, session.ID)
	}

	// The next reconciliation wakes the same pool-session bead. This is the
	// re-adoption guarantee: a fresh process resumes responsibility for the
	// existing claim instead of creating a replacement that cannot see it.
	restarted, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	env.reconcileAtPath(t.TempDir(), []beads.Bead{restarted})
	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("pool session %q was not re-woken to re-adopt its claim; stderr=%s", sessionName, env.stderr.String())
	}
	gotWork, err = env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get(work) after wake: %v", err)
	}
	if gotWork.Status != "in_progress" || gotWork.Assignee != session.ID {
		t.Fatalf("work after fresh pool wake = status=%q assignee=%q, want unchanged claim on %q", gotWork.Status, gotWork.Assignee, session.ID)
	}
}

func TestReconcileSessionBeads_ClaimHolderStallUsesItsOwnThreshold(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Session.ProgressStallTimeout = "30m"
	env.cfg.Session.ClaimHolderStallTimeout = "45m"
	env.sp.SetActivity(sessionName, env.clk.Now().Add(-35*time.Minute))

	work, err := env.store.Create(beads.Bead{Title: "claimed work", Type: "task", Assignee: sessionName})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	status := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update(work): %v", err)
	}
	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q recycled before its claim-holder threshold", sessionName)
	}
}

// TestReconcileSessionBeads_ProgressStallExemptsMinFloorIdleWorker drives the
// reconciler's pool-counting branch (not just the extracted predicate): a stale,
// claimless, healthy session whose pool is at its configured floor
// (min_active_sessions == open == 1) must be left running. The floor worker is
// waiting for routed work, not parked on an error, so it is exempt from the
// progress-stall recycler.
func TestReconcileSessionBeads_ProgressStallExemptsMinFloorIdleWorker(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Agents[0].MinActiveSessions = restartRequestTestIntPtr(1)

	// Pool at floor: this single open session is the entire always-warm
	// contingent (open == min == 1).
	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q was recycled; floor worker at pool floor must be exempt", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata["restart_requested"] != "" {
		t.Fatalf("restart_requested = %q, want empty for exempt floor worker", got.Metadata["restart_requested"])
	}
	if got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
	}
	if strings.Contains(env.stderr.String(), "progress-stalled") {
		t.Fatalf("stderr = %q, want no progress-stalled diagnostic", env.stderr.String())
	}
}

// TestReconcileSessionBeads_ProgressStallExemptsPinnedNamedSession pins the
// exemption for an operator-pinned named session. The restart-request guard
// never lets the recycler stop one, so requesting a restart for it every tick
// only mints a marker the same tick clears again.
func TestReconcileSessionBeads_ProgressStallExemptsPinnedNamedSession(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.setSessionMetadata(&session, map[string]string{"pin_awake": "true"})

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q was recycled; a pinned named session must be exempt", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata["restart_requested"] != "" {
		t.Fatalf("restart_requested = %q, want empty for exempt pinned session", got.Metadata["restart_requested"])
	}
	if got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
	}
	for _, diagnostic := range []string{"progress-stalled", "skipping abrupt restart-requested kill"} {
		if strings.Contains(env.stderr.String(), diagnostic) {
			t.Fatalf("stderr = %q, want no %q diagnostic", env.stderr.String(), diagnostic)
		}
	}
}

// TestReconcileSessionBeads_ProgressStallDoesNotHidePinnedConfigDrift guards the
// drift observability a pinned named session is owed. Its config drift is
// deferred, never applied, so the recorded deferral is the only sign that a
// restart is pending. An idle pinned session is stalled on every tick: if the
// recycler still requested a restart for it, the pinned guard would end the
// tick before the config-drift gate and the deferral would never be recorded.
func TestReconcileSessionBeads_ProgressStallDoesNotHidePinnedConfigDrift(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	priorStartedConfigHash := runtime.CoreFingerprint(runtime.Config{Command: "old-cmd"})
	if currentHash := runtime.CoreFingerprint(templateParamsToConfig(env.desiredState[sessionName])); priorStartedConfigHash == currentHash {
		t.Fatalf("test setup error: stored hash %q should differ from current %q", priorStartedConfigHash, currentHash)
	}
	env.setSessionMetadata(&session, map[string]string{
		"pin_awake":           "true",
		"started_config_hash": priorStartedConfigHash,
	})

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("pinned named session %q was stopped", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata["started_config_hash"] != priorStartedConfigHash {
		t.Fatalf("started_config_hash = %q, want preserved while pinned drift is deferred", got.Metadata["started_config_hash"])
	}
	if got.Metadata[namedSessionConfigDriftDeferredAtMetadata] == "" {
		t.Fatal("config_drift_deferred_at = empty, want pinned deferral recorded for a stalled session")
	}
	if got.Metadata[namedSessionConfigDriftDeferredKeyMetadata] == "" {
		t.Fatal("config_drift_deferred_key = empty, want pinned deferral recorded for a stalled session")
	}
	if !strings.Contains(env.stderr.String(), "config-drift "+sessionName) {
		t.Fatalf("stderr = %q, want config-drift diagnostic for the stalled pinned session", env.stderr.String())
	}
}

// TestReconcileSessionBeads_ProgressStallRecyclesAboveFloorWorker is the
// counter-case proving the floor exemption is floor-bounded, not blanket: with
// the same min_active_sessions floor of 1 but two open sessions in the pool
// (open == 2 > min == 1), a stale claimless session is above the always-warm
// contingent and IS recycled.
func TestReconcileSessionBeads_ProgressStallRecyclesAboveFloorWorker(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Agents[0].MinActiveSessions = restartRequestTestIntPtr(1)
	env.cfg.Agents[0].MaxActiveSessions = restartRequestTestIntPtr(2)

	// A second open worker session lifts the pool above its floor (open == 2 >
	// min == 1), so the stale session under test is no longer floor-protected.
	companion := env.createSessionBead("worker-floor-companion")

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session, companion})

	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; above-floor stale claimless session should be recycled", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	if !strings.Contains(env.stderr.String(), "progress-stalled") {
		t.Fatalf("stderr = %q, want progress-stalled diagnostic", env.stderr.String())
	}
}

// scriptedIdleSnapshotProvider is a runtime whose point-in-time idle snapshot
// the test scripts per tick, as the tmux provider's pane scan would report it.
type scriptedIdleSnapshotProvider struct {
	*runtime.Fake
	idle func() (bool, error)
}

func (p *scriptedIdleSnapshotProvider) SnapshotIdle(string) (bool, error) { return p.idle() }

// runUpdaterFlashTicks drives the legacy reconciler every tick for total, with
// the idle tracker the controller keeps across ticks. Each tick it reports the
// session's raw pane activity as the Claude Code updater flash leaves it: the
// pane is touched every flashEvery, so the raw clock is never older than that
// however long the session has been idle at its prompt. It returns how long
// after the first tick the progress-stall recycle first fired, or -1.
func runUpdaterFlashTicks(t *testing.T, env *restartRequestTestEnv, session beads.Bead, sessionName string, idle func(elapsed time.Duration) (bool, error), tick, flashEvery, total time.Duration) time.Duration {
	t.Helper()
	env.setSessionMetadata(&session, map[string]string{"provider": "claude"})
	it := buildIdleTracker(env.cfg, env.cfg.Workspace.Name, "", env.sp)
	if it == nil {
		t.Fatal("buildIdleTracker returned nil for a progress-stall-only config")
	}
	var elapsed time.Duration
	sp := &scriptedIdleSnapshotProvider{Fake: env.sp, idle: func() (bool, error) { return idle(elapsed) }}
	start := env.clk.Now()
	lastFlash := start.Add(-time.Minute) // the turn that just ended
	nextFlash := start.Add(flashEvery)
	for ; elapsed <= total; elapsed += tick {
		env.clk.Time = start.Add(elapsed)
		for !env.clk.Now().Before(nextFlash) {
			lastFlash = nextFlash
			nextFlash = nextFlash.Add(flashEvery)
		}
		env.sp.SetActivity(sessionName, lastFlash)
		got, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatalf("store.Get(%s): %v", session.ID, err)
		}
		poolDesired := map[string]int{"worker": 1}
		_ = reconcileSessionBeadsAtPath(context.Background(), t.TempDir(), []beads.Bead{got}, env.desiredState,
			configuredSessionNames(env.cfg, "", env.store), env.cfg, sp, env.store, nil, nil, nil, nil,
			env.dt, poolDesired, false, nil, "", it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, env.startOptions...)
		if strings.Contains(env.stderr.String(), "progress-stalled") {
			return elapsed
		}
	}
	return -1
}

// A Claude session idle at its prompt is recycled once its content has been
// idle past progress_stall_timeout, even though the updater flash touches the
// pane every 29 minutes and keeps the raw activity clock fresh (ga-g9n7ov).
func TestReconcileSessionBeads_ProgressStallRecyclesContentIdleClaudeDespiteUpdaterFlash(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)

	got := runUpdaterFlashTicks(t, env, session, sessionName,
		func(time.Duration) (bool, error) { return true, nil },
		5*time.Minute, 29*time.Minute, 2*time.Hour)

	if got < 0 {
		t.Fatalf("no progress-stalled recycle in 2h of content-idle ticks; stderr = %q", env.stderr.String())
	}
	if got <= 30*time.Minute {
		t.Fatalf("recycled after %s, want only once content was idle for more than the 30m threshold", got)
	}
	if got > 45*time.Minute {
		t.Fatalf("recycled after %s, want within a few ticks of the 30m threshold", got)
	}
}

// A busy observation resets the content-idle anchor: a session that worked at
// 25m is not recycled until it has been idle for the full threshold again.
func TestReconcileSessionBeads_ProgressStallBusyObservationResetsContentAnchor(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)

	got := runUpdaterFlashTicks(t, env, session, sessionName,
		func(elapsed time.Duration) (bool, error) { return elapsed != 25*time.Minute, nil },
		5*time.Minute, 29*time.Minute, 2*time.Hour)

	if got < 0 {
		t.Fatalf("no progress-stalled recycle after the session went idle again; stderr = %q", env.stderr.String())
	}
	if got <= 55*time.Minute {
		t.Fatalf("recycled after %s, want more than 30m after the busy observation at 25m", got)
	}
}

// A snapshot error is unknown, not idle: with the raw clock held fresh by the
// updater flash, the session is not recycled.
func TestReconcileSessionBeads_ProgressStallSnapshotErrorDoesNotRecycle(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)

	got := runUpdaterFlashTicks(t, env, session, sessionName,
		func(time.Duration) (bool, error) { return false, errors.New("capture-pane failed") },
		5*time.Minute, 29*time.Minute, 2*time.Hour)

	if got >= 0 {
		t.Fatalf("recycled after %s on an erroring snapshot; unknown must never recycle", got)
	}
}

// sessionLimitChooserScreen is the provider session-limit chooser as the
// active bottom block of a pane, the screen runtime.MidSessionDialogShowing
// recognizes.
const sessionLimitChooserScreen = "You've hit your session limit · resets 8:40am\n❯ 1. Stop and wait for limit to reset\n  2. Upgrade"

func countRuntimeCalls(calls []runtime.Call, method string) int {
	n := 0
	for _, c := range calls {
		if c.Method == method {
			n++
		}
	}
	return n
}

func dialogDismissedEvents(rec *events.Fake) []events.Event {
	var out []events.Event
	for _, e := range rec.Events {
		if e.Type == events.SessionDialogDismissed {
			out = append(out, e)
		}
	}
	return out
}

// A progress-stalled session parked on a known blocking dialog has the dialog
// dismissed through the runtime's mid-session dismissal (which sends the
// dialog's own keys under the nudge lock) instead of being recycled, and the
// startup dialog chain is never run against it.
func TestReconcileSessionBeads_ProgressStallDismissesDialogInsteadOfRecycling(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q recycled; a session at a known blocking dialog must have it dismissed, not be recycled", sessionName)
	}
	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 1 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 1", got)
	}
	if got := countRuntimeCalls(env.sp.Calls, "DismissKnownDialogs"); got != 0 {
		t.Fatalf("DismissKnownDialogs calls = %d, want 0: the startup chain picks Upgrade on this menu", got)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata[dialogDismissAttemptsMetadataKey] != "1" {
		t.Fatalf("%s = %q, want 1", dialogDismissAttemptsMetadataKey, got.Metadata[dialogDismissAttemptsMetadataKey])
	}
	if got.Metadata["restart_requested"] != "" || got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("restart markers = %q/%q, want none after a dismissal", got.Metadata["restart_requested"], got.Metadata["continuation_reset_pending"])
	}
	evs := dialogDismissedEvents(rec)
	if len(evs) != 1 {
		t.Fatalf("%s events = %d, want 1", events.SessionDialogDismissed, len(evs))
	}
	if evs[0].Subject == "" {
		t.Fatalf("%s event has no subject", events.SessionDialogDismissed)
	}
}

// A dismissal that fails sends the session on through the ordinary gates: a
// claim-less session is recycled as before, and the failure is logged.
func TestReconcileSessionBeads_ProgressStallRecyclesWhenDialogDismissFails(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)
	env.sp.MidSessionDialogErrors[sessionName] = errors.New("nudge lock timeout")

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; a failed dismissal must fall through to the recycle", sessionName)
	}
	if !strings.Contains(env.stderr.String(), "dismissing blocking dialog on progress-stalled session") {
		t.Fatalf("stderr = %q, want the dismissal failure diagnostic", env.stderr.String())
	}
}

// A claim-holder at a blocking dialog is the case the recycle cannot recover
// losslessly: dismissal does, so it runs ahead of the claim-holder recycle.
func TestReconcileSessionBeads_ClaimHolderStallDismissesDialogInsteadOfRecycling(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Session.ClaimHolderStallTimeout = "20m"
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)
	if _, err := env.store.Create(beads.Bead{
		Title:    "held in-progress work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: sessionName,
	}); err != nil {
		t.Fatalf("Create(work): %v", err)
	}

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q recycled; a claim-holder at a known dialog must have it dismissed", sessionName)
	}
	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 1 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 1", got)
	}
	if strings.Contains(env.stderr.String(), "claim-holder-stalled") {
		t.Fatalf("stderr = %q, want no claim-holder recycle", env.stderr.String())
	}
}

// A stale chooser left above a live prompt is no active dialog: the runtime
// dismisses nothing, so the stall is not answered and the session is
// recycled as before, with no event and no attempt spent.
func TestReconcileSessionBeads_ProgressStallRecyclesWhenNoActiveDialog(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen+"\n● resumed; continuing\n❯ ")

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; a stall with no active dialog must recycle", sessionName)
	}
	if evs := dialogDismissedEvents(rec); len(evs) != 0 {
		t.Fatalf("%s events = %d, want 0", events.SessionDialogDismissed, len(evs))
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if v := got.Metadata[dialogDismissAttemptsMetadataKey]; v != "" {
		t.Fatalf("%s = %q, want unset", dialogDismissAttemptsMetadataKey, v)
	}
}

// A session a human is attached to gets no keys, dialog or not.
func TestReconcileSessionBeads_ProgressStallDoesNotDismissDialogUnderAttachedHuman(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)
	env.sp.SetAttached(sessionName, true)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 0 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 0 under an attached human", got)
	}
}

// A pinned named session is never recycled, but a dialog it is parked on is
// still dismissed: the dismissal is lossless.
func TestReconcileSessionBeads_ProgressStallDismissesDialogOnPinnedNamedSession(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.setSessionMetadata(&session, map[string]string{"pin_awake": "true"})
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 1 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 1", got)
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q recycled; a pinned named session is never recycled", sessionName)
	}
}

// The attempt budget bounds the dismissals of one stall: once it is spent
// the reconciler sends no more keys and the ordinary gates decide, so a
// session whose dialog keeps coming back is not parked forever.
func TestReconcileSessionBeads_ProgressStallSpentDialogBudgetFallsThroughToRecycle(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.setSessionMetadata(&session, map[string]string{
		dialogDismissAttemptsMetadataKey: strconv.Itoa(stalledSessionDialogDismissMaxAttempts),
	})
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 0 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 0 once the budget is spent", got)
	}
	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q still running; a spent budget must let the recycle proceed", sessionName)
	}
}

// The budget resets once the session progresses again, so a later, unrelated
// dialog stall gets the whole budget, not what an earlier one left.
func TestReconcileSessionBeads_ProgressStallResetsDialogBudgetOnProgress(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.setSessionMetadata(&session, map[string]string{
		dialogDismissAttemptsMetadataKey: strconv.Itoa(stalledSessionDialogDismissMaxAttempts),
	})
	env.sp.SetActivity(sessionName, env.clk.Now().Add(-time.Minute))

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q recycled; a progressing session must be left running", sessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", session.ID, err)
	}
	if got.Metadata[dialogDismissAttemptsMetadataKey] != "0" {
		t.Fatalf("%s = %q, want 0 once the session progresses", dialogDismissAttemptsMetadataKey, got.Metadata[dialogDismissAttemptsMetadataKey])
	}
}

// The dismissal is fenced to the incarnation the session row names: keys
// meant for a session that has since been replaced never reach the new one.
func TestReconcileSessionBeads_ProgressStallDialogDismissIsFenced(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.setSessionMetadata(&session, map[string]string{"instance_token": "row-token"})
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 0 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 0: the runtime's incarnation does not match the row's", got)
	}
	var fenced bool
	for _, c := range env.sp.Calls {
		if c.Method == "FenceMismatch" && c.Name == sessionName && c.Fence.Token == "row-token" {
			fenced = true
		}
	}
	if !fenced {
		t.Fatalf("no fence check with the row's token in calls %v", env.sp.Calls)
	}
}

// A min-floor idle worker is never recycled by the claim-less recycler, but a
// dialog it is parked on is still dismissed: a worker frozen at a chooser
// cannot take the work it is kept warm for.
func TestReconcileSessionBeads_ProgressStallDismissesDialogOnMinFloorWorker(t *testing.T) {
	env, session, sessionName := newProgressStallTestEnv(t)
	env.cfg.Agents[0].MinActiveSessions = restartRequestTestIntPtr(1)
	env.sp.SetPeekOutput(sessionName, sessionLimitChooserScreen)

	env.reconcileAtPath(t.TempDir(), []beads.Bead{session})

	if got := countRuntimeCalls(env.sp.Calls, "DismissMidSessionDialog"); got != 1 {
		t.Fatalf("DismissMidSessionDialog calls = %d, want 1", got)
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q recycled; a floor worker at a known dialog must have it dismissed", sessionName)
	}
}
