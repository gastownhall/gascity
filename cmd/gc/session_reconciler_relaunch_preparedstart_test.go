package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// setupLaunchDriftResumeEnv builds a reconciler env whose alive "worker" session
// carries a session_key and a resume-capable provider, with a stored baseline
// that differs from the desired config in the launch half only (Command). This
// is the launch-only-drift shape that must relaunch the agent in the warm box
// rather than fully restart it. Returns the env, the desired TemplateParams, and
// the created session bead.
func setupLaunchDriftResumeEnv(t *testing.T) (*reconcilerTestEnv, TemplateParams, beads.Bead) {
	t.Helper()
	env := newReconcilerTestEnv(t)
	tp, session := seedLaunchDriftResumeSession(t, env, forkClaude(), nil)
	return env, tp, session
}

// seedLaunchDriftResumeSession seeds env with the launch-only-drift "worker"
// session setupLaunchDriftResumeEnv describes, on provider rp. sessionMeta is
// stamped before the baseline is taken, so it shapes the desired config the
// stored launch half drifts from.
func seedLaunchDriftResumeSession(t *testing.T, env *reconcilerTestEnv, rp *config.ResolvedProvider, sessionMeta map[string]string) (TemplateParams, beads.Bead) {
	t.Helper()
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := TemplateParams{
		Command:          "claude",
		SessionName:      "worker",
		TemplateName:     "worker",
		InstanceName:     "worker",
		Alias:            "worker",
		Prompt:           "do the work",
		ResolvedProvider: rp,
	}
	env.desiredState["worker"] = tp
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "claude"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, sessionMeta)

	// Desired (current) config and an old baseline that differs only in the
	// launch half (Command) → provision hash matches, launch hash differs. The
	// config is derived from the typed Info (sessionCoreConfigForHashInfo), the
	// sole drift-hash form on the store-domain-objects branch.
	agentCfg := sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID))
	oldCfg := agentCfg
	oldCfg.Command = "stale-" + agentCfg.Command
	env.setSessionMetadata(&session, map[string]string{
		"session_key":            "warm-conversation",
		"started_config_hash":    runtime.CoreFingerprint(oldCfg),
		"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
		"started_live_hash":      runtime.LiveFingerprint(agentCfg),
	})
	return tp, session
}

// TestReconcileSessionBeads_LaunchDriftRelaunchResumesTrackedConversation is the
// #3872 kill-shot: routing the drift-relaunch through buildPreparedStart means
// the Config handed to Relaunch is the same executable config the fresh-start /
// pending-create-recovery paths use. It resumes the tracked conversation
// (Command carries --resume <session_key>) and does not re-send the full startup
// prompt (PromptSuffix cleared, restart nudge + GC_STARTUP_PROMPT_DELIVERED set).
// The previous hash-form config handed Relaunch a bare command that started an
// untracked conversation and re-sent the prompt.
func TestReconcileSessionBeads_LaunchDriftRelaunchResumesTrackedConversation(t *testing.T) {
	env, tp, session := setupLaunchDriftResumeEnv(t)

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Fatalf("Relaunch calls = %d, want 1 (launch-only drift must relaunch); stderr=%s", got, env.stderr.String())
	}
	rc := env.sp.LastRelaunchConfig("worker")
	if rc == nil {
		t.Fatal("no Relaunch config recorded")
	}
	// The relaunch resumes the durable conversation instead of starting an
	// untracked one — this is exactly what a fresh resume-based wake would do.
	const wantResume = "--resume warm-conversation"
	if !strings.Contains(rc.Command, wantResume) {
		t.Errorf("Relaunch Command = %q, want it to contain %q", rc.Command, wantResume)
	}
	// The full startup prompt is NOT re-delivered on relaunch.
	if rc.PromptSuffix != "" {
		t.Errorf("Relaunch PromptSuffix = %q, want empty (no double prompt)", rc.PromptSuffix)
	}
	if got := rc.Env[startupPromptDeliveredEnv]; got != "1" {
		t.Errorf("Relaunch Env[%s] = %q, want %q", startupPromptDeliveredEnv, got, "1")
	}
	if want := restartPromptNudge(tp.Prompt, tp.Hints.Nudge); rc.Nudge != want {
		t.Errorf("Relaunch Nudge = %q, want restart nudge %q", rc.Nudge, want)
	}
	// The runtime env the durable hash-form config lacked is present.
	if got := rc.Env["GC_SESSION_ID"]; got == "" {
		t.Errorf("Relaunch Env[GC_SESSION_ID] empty, want session-context env merged")
	}
}

// TestReconcileSessionBeads_LaunchDriftRelaunchAppliesRigResidentTriggerPins
// pins that a launch-only drift relaunch of an unclaimed seat reads its trigger
// bead through the pass's trigger resolver, as a fresh start does. The trigger
// lives in a rig store (effort=low) and the session store holds a same-id decoy
// (effort=high). Without the resolver the rig stamp fails closed, so the seat is
// relaunched, and rebaselined, on provider defaults that no later tick revisits.
func TestReconcileSessionBeads_LaunchDriftRelaunchAppliesRigResidentTriggerPins(t *testing.T) {
	const triggerID = "fe-42"
	env := newReconcilerTestEnv(t)
	env.store = &beads.MemStore{HonorExplicitIDs: true}
	rigStore := &beads.MemStore{HonorExplicitIDs: true}
	newTriggerOptionBead(t, rigStore, triggerID, map[string]string{"effort": "low"})
	newTriggerOptionBead(t, env.store, triggerID, map[string]string{"effort": "high"})
	rp := forkClaude()
	rp.OptionsSchema = optionSchemaProvider().OptionsSchema
	_, session := seedLaunchDriftResumeSession(t, env, rp, map[string]string{
		beadmeta.TriggerBeadIDMetadataKey:       triggerID,
		beadmeta.TriggerBeadStoreRefMetadataKey: "rig:frontend",
	})
	env.startOptions = append(env.startOptions, withTriggerBeadResolver(rigStore.Get))

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Fatalf("Relaunch calls = %d, want 1 (launch-only drift must relaunch); stderr=%s", got, env.stderr.String())
	}
	rc := env.sp.LastRelaunchConfig("worker")
	if rc == nil {
		t.Fatal("no Relaunch config recorded")
	}
	if !strings.Contains(rc.Command, "--effort low") {
		t.Errorf("Relaunch Command = %q, want rig-resident trigger pin --effort low", rc.Command)
	}
	if strings.Contains(rc.Command, "--effort high") {
		t.Errorf("Relaunch Command = %q, must not read the session-store decoy's --effort high", rc.Command)
	}
}

// TestReconcileSessionBeads_LaunchDriftRebaselineNoReDrift proves the rebaseline
// uses buildPreparedStart's pre-rewrite fingerprints, so the very next tick's
// drift comparison (which uses the hash-form sessionCoreConfigForHashInfo) sees no
// Core drift and does NOT relaunch again — no drift loop. Guards against the
// class of bug where the executed config (carrying the --resume rewrite / env)
// leaks into the persisted baseline and never matches the next comparison.
func TestReconcileSessionBeads_LaunchDriftRebaselineNoReDrift(t *testing.T) {
	env, tp, session := setupLaunchDriftResumeEnv(t)
	preLive := session.Metadata["started_live_hash"]

	// Tick 1: launch-only drift → relaunch + rebaseline.
	env.reconcile([]beads.Bead{session})
	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Fatalf("tick 1 Relaunch calls = %d, want 1; stderr=%s", got, env.stderr.String())
	}
	b, _ := env.store.Get(session.ID)

	// The rebaselined started_config_hash equals what the next tick's drift
	// comparison recomputes for the unchanged config (invariant 1).
	wantCore := runtime.CoreFingerprint(sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID)))
	if got := b.Metadata["started_config_hash"]; got != wantCore {
		t.Errorf("started_config_hash = %q, want next-tick comparison hash %q", got, wantCore)
	}
	wantLaunch := runtime.LaunchFingerprint(sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID)))
	if got := b.Metadata["started_launch_hash"]; got != wantLaunch {
		t.Errorf("started_launch_hash = %q, want %q", got, wantLaunch)
	}
	// The relaunch does not re-run SessionLive, so started_live_hash is untouched.
	if got := b.Metadata["started_live_hash"]; got != preLive {
		t.Errorf("started_live_hash = %q, want left unchanged %q", got, preLive)
	}

	// Tick 2: config is unchanged → no second relaunch, no drain, no re-drift.
	env.reconcile([]beads.Bead{b})
	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Errorf("tick 2 Relaunch calls = %d, want still 1 (no re-drift loop); stderr=%s", got, env.stderr.String())
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("tick 2 expected no drain, got reason=%q", ds.reason)
	}
	b2, _ := env.store.Get(session.ID)
	if got := b2.Metadata["started_config_hash"]; got != wantCore {
		t.Errorf("tick 2 started_config_hash = %q, want stable %q", got, wantCore)
	}
}

// TestRelaunchAgentForLaunchDrift_AbortClearsSpeculativeResumeKey is the #4038
// correctness guard for the launch-drift relaunch fallback. When a launch-only
// drift routes through buildPreparedStart on a bead that has a stored baseline
// (started_config_hash) but no session_key, buildPreparedStart mints a fresh
// session_key so it can build the relaunch command. Because started_config_hash
// is set, firstStart is false and resolveSessionCommand builds
// `--resume <minted-key>` for a conversation the relaunch has never created.
//
// Two invariants protect against that phantom key:
//   - It must never be EXECUTED: the minted-speculative-key guard refuses the
//     relaunch before Relaunch is called (even when the provider would report
//     success), so a rebaseline can never persist the minted key.
//   - It must never SURVIVE an abort: every fallback path (no-prior-key,
//     anti-skew, prepare error, relaunch failure) clears the speculative key so
//     resetConfiguredNamedSessionForConfigDrift's preserve-resume gate cannot see
//     a non-empty session_key plus the stale baseline and --resume a conversation
//     that never existed. A REAL prior key is left intact for the fallback to
//     resume.
//
// This exercises relaunchAgentForLaunchDrift directly rather than a full
// reconcile because the reconcile's start-pending fall-through restarts the
// session in the same tick, which re-stamps the metadata and masks the transient
// reset state the bug lives in. The fix is observable only at the fallback
// boundary, before that restart. On the typed contract the function operates on
// the session's front-door store (not a raw bead), so the clear is asserted on
// the store — the single source of truth — plus the returned abort residue fold.
func TestRelaunchAgentForLaunchDrift_AbortClearsSpeculativeResumeKey(t *testing.T) {
	// newDriftEnv builds a launch-only-drift ("Command" changed, provision half
	// unchanged) worker session on a resume-capable provider. priorSessionKey is
	// the bead's session_key before preparation ("" to model the phantom scenario
	// where buildPreparedStart must mint one). When injectRelaunchErr is set the
	// provider fails Relaunch, driving the relaunch-failure abort/fallback path.
	// Returns the drift hashes the caller passes through.
	newDriftEnv := func(t *testing.T, priorSessionKey string, injectRelaunchErr bool) (*reconcilerTestEnv, TemplateParams, beads.Bead, string, string, string, string) {
		t.Helper()
		env := newReconcilerTestEnv(t)
		env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
		tp := TemplateParams{
			Command:          "claude",
			SessionName:      "worker",
			TemplateName:     "worker",
			InstanceName:     "worker",
			Alias:            "worker",
			Prompt:           "do the work",
			ResolvedProvider: forkClaude(), // SessionIDFlag set → mints a key when none exists
		}
		env.desiredState["worker"] = tp
		if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "claude"}); err != nil {
			t.Fatalf("Start: %v", err)
		}
		session := env.createSessionBead("worker", "worker")
		env.markSessionActive(&session)
		agentCfg := sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID))
		oldCfg := agentCfg
		oldCfg.Command = "stale-" + agentCfg.Command
		md := map[string]string{
			"started_config_hash":    runtime.CoreFingerprint(oldCfg),
			"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
			"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
			"started_live_hash":      runtime.LiveFingerprint(agentCfg),
		}
		if priorSessionKey != "" {
			md["session_key"] = priorSessionKey
		}
		env.setSessionMetadata(&session, md)
		if injectRelaunchErr {
			env.sp.RelaunchErrors["worker"] = fmt.Errorf("warm box vanished")
		}
		return env, tp, session,
			runtime.CoreFingerprint(oldCfg), runtime.CoreFingerprint(agentCfg),
			runtime.ProvisionFingerprint(oldCfg), runtime.LaunchFingerprint(oldCfg)
	}

	// callRelaunch invokes the function under test on the typed contract: the
	// session is read through the front door (env.sessionInfo) into the Info the
	// signature now takes, and buildPreparedStart is fed the env's store/cfg so its
	// mint/clear side effects land on the store the assertions read back. Returns
	// the relaunched verdict and the abort residue fold.
	var sources dispatchOptionSources
	callRelaunch := func(env *reconcilerTestEnv, tp TemplateParams, session *beads.Bead, storedHash, currentHash, storedProvision, storedLaunch string) (bool, map[string]string) {
		return relaunchAgentForLaunchDrift(
			context.Background(), env.sp, sessionFrontDoor(env.store), env.sessionInfo(session.ID), "worker",
			tp, env.city, env.cfg, env.store, sources, storedHash, currentHash, storedProvision, storedLaunch,
			[]string{"Command"}, env.rec, nil, &env.stdout, &env.stderr,
		)
	}

	// assertSpeculativeKeyCleared verifies the fallback wiped the minted key and
	// the stale baseline on the store, so the downstream reset cannot preserve a
	// phantom resume, and that the abort residue fold carries the cleared
	// started_config_hash onto the reconciler's snapshot (#127 same-tick gate).
	assertSpeculativeKeyCleared := func(t *testing.T, env *reconcilerTestEnv, session *beads.Bead, fold map[string]string) {
		t.Helper()
		b, _ := env.store.Get(session.ID)
		if got := strings.TrimSpace(b.Metadata["session_key"]); got != "" {
			t.Errorf("stored session_key = %q, want cleared (no phantom resume)", got)
		}
		if got := strings.TrimSpace(b.Metadata["started_config_hash"]); got != "" {
			t.Errorf("stored started_config_hash = %q, want cleared (fresh restart)", got)
		}
		if got, present := fold["started_config_hash"]; !present || strings.TrimSpace(got) != "" {
			t.Errorf("abort fold started_config_hash = %q (present=%v), want cleared \"\"", got, present)
		}
	}

	// Major #4038 guard: a no-prior-key launch-drift relaunch must NOT execute
	// `--resume <minted-key>` even when the provider would succeed. A successful
	// relaunch would rebaseline and persist the speculative key, tying future
	// starts to a conversation that was never created. The relaunch is refused
	// before Relaunch is called and the speculative key is cleared for the full
	// restart. No relaunch error is injected: the provider WOULD succeed, so this
	// proves the guard, not a failing relaunch, prevents the phantom.
	t.Run("no prior key is refused before relaunch on the success path", func(t *testing.T) {
		env, tp, session, storedHash, currentHash, storedProvision, storedLaunch := newDriftEnv(t, "", false)
		if got := strings.TrimSpace(env.sessionInfo(session.ID).SessionKey); got != "" {
			t.Fatalf("precondition: session_key = %q, want empty", got)
		}
		relaunched, fold := callRelaunch(env, tp, &session, storedHash, currentHash, storedProvision, storedLaunch)
		if relaunched {
			t.Fatalf("relaunched = true, want false (no prior key → full restart); stderr=%s", env.stderr.String())
		}
		if got := env.sp.CountCalls("Relaunch", "worker"); got != 0 {
			t.Errorf("Relaunch calls = %d, want 0 (must not --resume a speculative key); stderr=%s", got, env.stderr.String())
		}
		assertSpeculativeKeyCleared(t, env, &session, fold)
	})

	// Non-gating coverage for the anti-skew fallback, which shares the
	// speculative-key cleanup fold with the other aborts but had no direct test.
	// Trip the gate by leaving storedLaunch equal to the prepared launch hash
	// (launch-unchanged) so it falls back to a full restart before Relaunch, and
	// assert it clears the speculative key.
	t.Run("anti-skew abort clears speculative key", func(t *testing.T) {
		env, tp, session, storedHash, currentHash, storedProvision, _ := newDriftEnv(t, "", false)
		// prepared.launchHash == storedLaunchHash → launch-unchanged skew → abort.
		preparedLaunch := runtime.LaunchFingerprint(sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID)))
		relaunched, fold := callRelaunch(env, tp, &session, storedHash, currentHash, storedProvision, preparedLaunch)
		if relaunched {
			t.Fatalf("relaunched = true, want false (anti-skew → full restart); stderr=%s", env.stderr.String())
		}
		if got := env.sp.CountCalls("Relaunch", "worker"); got != 0 {
			t.Errorf("Relaunch calls = %d, want 0 (anti-skew aborts before Relaunch); stderr=%s", got, env.stderr.String())
		}
		assertSpeculativeKeyCleared(t, env, &session, fold)
	})

	// A real resume key that predated preparation names an actual prior
	// conversation, so a relaunch-failure abort must leave it intact for the
	// fallback to resume (hadResumeKeyBeforePrepare is true → no clear).
	t.Run("real prior resume key is preserved when relaunch fails", func(t *testing.T) {
		const priorKey = "warm-conversation"
		env, tp, session, storedHash, currentHash, storedProvision, storedLaunch := newDriftEnv(t, priorKey, true)
		relaunched, _ := callRelaunch(env, tp, &session, storedHash, currentHash, storedProvision, storedLaunch)
		if relaunched {
			t.Fatalf("relaunched = true, want false; stderr=%s", env.stderr.String())
		}
		if got := strings.TrimSpace(env.sessionInfo(session.ID).SessionKey); got != priorKey {
			t.Errorf("stored session_key = %q, want preserved %q", got, priorKey)
		}
	})

	// The full restart could not read the work either, and would leave the
	// session stopped until somebody can.
	t.Run("work that cannot be read defers the relaunch", func(t *testing.T) {
		env, tp, session, storedHash, currentHash, storedProvision, storedLaunch := newDriftEnv(t, "warm-conversation", false)
		sources.claimedWork = reachableClaimedWorkProbe(testSeatWork(t.TempDir(), env.cfg, &listErrorStore{Store: env.store}, nil))
		relaunched, fold := callRelaunch(env, tp, &session, storedHash, currentHash, storedProvision, storedLaunch)
		if !relaunched || fold != nil || env.sp.CountCalls("Relaunch", "worker") != 0 || !env.sp.IsRunning("worker") {
			t.Fatalf("relaunched = %v with fold %v and %d Relaunch calls, want it deferred and nothing touched; stderr=%s", relaunched, fold, env.sp.CountCalls("Relaunch", "worker"), env.stderr.String())
		}
	})
}

// A warm relaunch passes what the seat was launched with before while another rig's
// store, which may hold the claim it is from, does not answer. While its own rig's
// does not, the running session is left alone.
func TestLaunchDriftRelaunchKeepsTheRecordedPermissions(t *testing.T) {
	const record = `{"sandbox":"read-only"}`
	for name, tt := range map[string]struct {
		rig  string
		want []string
	}{
		"a seat of the city": {want: []string{readOnlyCodex}},
		"a seat of the rig":  {rig: "frontend"},
	} {
		t.Run(name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = declaredRigsConfigWith(&config.City{Agents: []config.Agent{{Name: "worker"}}}, "frontend")
			tp := permissionTemplate(t, config.ProviderSpec{})
			tp.InstanceName, tp.Alias, tp.RigName = "worker", "worker", tt.rig
			env.desiredState["worker"] = tp
			if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "codex"}); err != nil {
				t.Fatal(err)
			}
			session := env.createSessionBead("worker", "worker")
			env.markSessionActive(&session)
			current := sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID))
			old := current
			old.Command = "stale-" + current.Command
			env.setSessionMetadata(&session, map[string]string{
				"started_config_hash": runtime.CoreFingerprint(old), "started_provision_hash": runtime.ProvisionFingerprint(old),
				"started_launch_hash": runtime.LaunchFingerprint(old), sessionpkg.WorkPermissionsMetadataKey: record,
			})
			dark := map[string]beads.Store{"frontend": &listErrorStore{Store: beads.NewMemStore()}}
			relaunched, _ := relaunchAgentForLaunchDrift(
				context.Background(), env.sp, sessionFrontDoor(env.store), env.sessionInfo(session.ID), "worker",
				tp, env.city, env.cfg, env.store, dispatchOptionSources{claimedWork: reachableClaimedWorkProbe(testSeatWork(env.city, env.cfg, env.store, dark))},
				runtime.CoreFingerprint(old), runtime.CoreFingerprint(current), runtime.ProvisionFingerprint(old), runtime.LaunchFingerprint(old),
				[]string{"Command"}, env.rec, nil, &env.stdout, &env.stderr,
			)
			var got []string
			for _, call := range env.sp.SnapshotCalls() {
				if call.Method == "Relaunch" {
					got = append(got, call.Config.Command)
				}
			}
			if !relaunched || !slices.Equal(got, tt.want) || !env.sp.IsRunning("worker") {
				t.Errorf("relaunched = %v with %q, want %q and the session running; stderr=%s", relaunched, got, tt.want, env.stderr.String())
			}
			if b, _ := env.store.Get(session.ID); b.Metadata[sessionpkg.WorkPermissionsMetadataKey] != record {
				t.Errorf("the session records %q, want %q", b.Metadata[sessionpkg.WorkPermissionsMetadataKey], record)
			}
		})
	}
}

// envDeliveredTP is a "worker" template whose agent got an operator-authored
// env value and a serving upstream, as resolveTemplate projects them.
func envDeliveredTP() TemplateParams {
	return TemplateParams{
		Command:          "claude",
		SessionName:      "worker",
		TemplateName:     "worker",
		InstanceName:     "worker",
		Alias:            "worker",
		Prompt:           "do the work",
		ResolvedProvider: forkClaude(),
		Env:              map[string]string{"GC_GATE_REMOTE_ENABLED": "1", "GC_GATE_DELTA": "shadow"},
		OperatorEnv:      map[string]string{"GC_GATE_REMOTE_ENABLED": "1", "GC_GATE_DELTA": "shadow"},
		Upstream:         "bedrock",
	}
}

// seedEnvDeliveredSession seeds env with an alive "worker" session on
// envDeliveredTP and returns it with the config the reconciler desires for it.
func seedEnvDeliveredSession(t *testing.T, env *reconcilerTestEnv) (runtime.Config, beads.Bead) {
	t.Helper()
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := envDeliveredTP()
	env.desiredState["worker"] = tp
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "claude"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{"session_key": "warm-conversation"})
	return sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID)), session
}

// An operator env edit on an alive session restarts it: a Relaunch carrier that
// does not deliver process env would drop the edit and record it applied
// (#8072).
func TestReconcileSessionBeads_OperatorEnvDriftRestartsInsteadOfRelaunching(t *testing.T) {
	env := newReconcilerTestEnv(t)
	agentCfg, session := seedEnvDeliveredSession(t, env)
	oldCfg := agentCfg
	oldCfg.Env = maps.Clone(agentCfg.Env)
	delete(oldCfg.Env, "GC_GATE_DELTA")
	oldCfg.OperatorEnv = map[string]string{"GC_GATE_REMOTE_ENABLED": "1"}
	oldCore := runtime.CoreFingerprint(oldCfg)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash":    oldCore,
		"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
		"started_live_hash":      runtime.LiveFingerprint(agentCfg),
	})

	env.reconcile([]beads.Bead{session})

	if n := env.sp.CountCalls("Relaunch", "worker"); n != 0 {
		t.Fatalf("operator env drift took the warm-box relaunch (%d call(s)), which never delivers env", n)
	}
	if ds := env.dt.get(session.ID); ds == nil || ds.reason != "config-drift" {
		t.Fatalf("drain = %+v, want a config-drift drain; stderr=%s", ds, env.stderr.String())
	}
	if got := env.sessionInfo(session.ID).StartedConfigHash; got != oldCore {
		t.Fatalf("started_config_hash = %q, want %q kept until the restart", got, oldCore)
	}
}

// A session whose stored sub-hashes hash operator env and upstream into the
// launch half is left alone while its core hash is current: nothing restarts
// when a binary that classifies them as provision takes over.
func TestReconcileSessionBeads_OtherPartitionSubHashesWithCurrentCoreDoNothing(t *testing.T) {
	env := newReconcilerTestEnv(t)
	agentCfg, session := seedEnvDeliveredSession(t, env)
	cleared := agentCfg
	cleared.OperatorEnv, cleared.Upstream = nil, ""
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(agentCfg),
		"started_provision_hash": runtime.ProvisionFingerprint(cleared),
		"started_launch_hash":    runtime.FingerprintVersion + ":other-launch",
		"started_live_hash":      runtime.LiveFingerprint(agentCfg),
		"live_hash":              runtime.LiveFingerprint(agentCfg),
	})
	before, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	stops := env.sp.CountCalls("Stop", "worker")

	env.reconcile([]beads.Bead{session})

	if n := env.sp.CountCalls("Relaunch", "worker"); n != 0 {
		t.Fatalf("Relaunch calls = %d, want 0", n)
	}
	if n := env.sp.CountCalls("Stop", "worker"); n != stops {
		t.Fatalf("Stop calls = %d, want %d", n, stops)
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("drain = %+v, want none; stderr=%s", ds, env.stderr.String())
	}
	after, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if was, is := driftMetadata(before.Metadata), driftMetadata(after.Metadata); !maps.Equal(was, is) {
		t.Fatalf("drift metadata written:\nbefore %v\nafter  %v", was, is)
	}
}

// driftMetadata is the part of a session row a config-drift decision writes:
// the baselines, the deferral stamps and the conversation identity.
func driftMetadata(meta map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range meta {
		if strings.HasPrefix(key, "started_") || strings.Contains(key, "drift") ||
			slices.Contains([]string{"live_hash", "core_hash_breakdown", "session_key", "continuation_reset_pending"}, key) {
			out[key] = value
		}
	}
	return out
}

// oldPartitionBaselines is the metadata a binary that hashed OperatorEnv and
// Upstream into the launch half stored for a session started on cfg. The two
// fields add no bytes to the provision hash when empty, so clearing them gives
// that binary's provision digest; its launch digest matches nothing computed
// now.
func oldPartitionBaselines(t *testing.T, cfg runtime.Config) map[string]string {
	t.Helper()
	cleared := cfg
	cleared.OperatorEnv, cleared.Upstream = nil, ""
	breakdown, err := json.Marshal(runtime.CoreFingerprintBreakdown(cfg))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(cfg),
		"started_provision_hash": runtime.ProvisionFingerprint(cleared),
		"started_launch_hash":    runtime.FingerprintVersion + ":old-launch",
		"started_live_hash":      runtime.LiveFingerprint(cfg),
		"live_hash":              runtime.LiveFingerprint(cfg),
		"core_hash_breakdown":    string(breakdown),
	}
}

// envRemovalCases are edits to a session stamped with oldPartitionBaselines.
// wantRelaunch is whether a warm-box relaunch delivers the edit: it never
// does when the edit removes env the box was built with.
var envRemovalCases = []struct {
	name            string
	started, edited func(*TemplateParams)
	wantRelaunch    bool
}{
	{
		name:    "last operator env removed",
		started: func(tp *TemplateParams) { tp.Upstream = "" },
		edited:  func(tp *TemplateParams) { tp.Env, tp.OperatorEnv, tp.Upstream = nil, nil, "" },
	},
	{
		name:    "upstream cleared",
		started: func(tp *TemplateParams) { tp.Env, tp.OperatorEnv = nil, nil },
		edited:  func(tp *TemplateParams) { tp.Env, tp.OperatorEnv, tp.Upstream = nil, nil, "" },
	},
	{
		name:    "operator env and upstream removed with a command edit",
		started: func(*TemplateParams) {},
		edited: func(tp *TemplateParams) {
			tp.Env, tp.OperatorEnv, tp.Upstream, tp.Command = nil, nil, "", "claude --verbose"
		},
	},
	{
		name:    "command edit on a session without env",
		started: func(tp *TemplateParams) { tp.Env, tp.OperatorEnv, tp.Upstream = nil, nil, "" },
		edited: func(tp *TemplateParams) {
			tp.Env, tp.OperatorEnv, tp.Upstream, tp.Command = nil, nil, "", "claude --verbose"
		},
		wantRelaunch: true,
	},
}

// Removing the last operator env var or upstream from a session stamped by the
// old partition leaves the provision sub-hash matching and the launch sub-hash
// differing. A relaunch would keep the box env and record the removal applied
// (#8072), so it restarts instead.
func TestReconcileSessionBeads_EnvRemovalOnOldPartitionRowRestarts(t *testing.T) {
	for _, tc := range envRemovalCases {
		t.Run(tc.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
			startedTP, editedTP := envDeliveredTP(), envDeliveredTP()
			tc.started(&startedTP)
			tc.edited(&editedTP)
			env.desiredState["worker"] = editedTP
			if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "claude"}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			session := env.createSessionBead("worker", "worker")
			env.markSessionActive(&session)
			env.setSessionMetadata(&session, map[string]string{"session_key": "warm-conversation"})
			startedCfg := sessionCoreConfigForHashInfo(startedTP, env.sessionInfo(session.ID))
			env.setSessionMetadata(&session, oldPartitionBaselines(t, startedCfg))

			env.reconcile([]beads.Bead{session})

			relaunches := env.sp.CountCalls("Relaunch", "worker")
			if tc.wantRelaunch {
				if relaunches != 1 {
					t.Fatalf("Relaunch calls = %d, want 1; stderr=%s", relaunches, env.stderr.String())
				}
				return
			}
			if relaunches != 0 {
				t.Errorf("Relaunch calls = %d, want 0: a warm relaunch keeps the removed env", relaunches)
			}
			if ds := env.dt.get(session.ID); ds == nil || ds.reason != "config-drift" {
				t.Errorf("drain = %+v, want a config-drift drain; stderr=%s", ds, env.stderr.String())
			}
			if got, want := env.sessionInfo(session.ID).StartedConfigHash, runtime.CoreFingerprint(startedCfg); got != want {
				t.Errorf("started_config_hash = %q, want %q kept until the restart", got, want)
			}
		})
	}
}
