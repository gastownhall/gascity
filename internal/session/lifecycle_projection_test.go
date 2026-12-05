package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beads"
)

func TestProjectLifecycleNormalizesCompatibilityStates(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		metadata  map[string]string
		wantBase  BaseState
		wantState State
	}{
		{
			name: "legacy awake state behaves as active",
			metadata: map[string]string{
				"state":        "awake",
				"session_name": "s-worker",
			},
			wantBase:  BaseStateActive,
			wantState: StateActive,
		},
		{
			name: "stored drained state remains a distinct projected base state",
			metadata: map[string]string{
				"state":        "drained",
				"session_name": "s-worker",
			},
			wantBase:  BaseStateDrained,
			wantState: StateAsleep,
		},
		{
			name: "failed-create projects as typed cleanup state",
			metadata: map[string]string{
				"state":        string(StateFailedCreate),
				"session_name": "s-worker",
			},
			wantBase:  BaseStateFailedCreate,
			wantState: StateFailedCreate,
		},
		{
			name: "asleep with drained sleep reason projects as drained",
			metadata: map[string]string{
				"state":        "asleep",
				"sleep_reason": "drained",
				"session_name": "s-worker",
			},
			wantBase:  BaseStateDrained,
			wantState: StateAsleep,
		},
		{
			name: "closed bead status wins over stale active metadata",
			metadata: map[string]string{
				"state":        "active",
				"session_name": "s-worker",
			},
			wantBase:  BaseStateClosed,
			wantState: State("closed"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := "open"
			if tt.wantBase == BaseStateClosed {
				status = "closed"
			}
			input := LifecycleInputFromMetadata(status, tt.metadata)
			input.Now = now
			view := ProjectLifecycle(input)

			if view.BaseState != tt.wantBase {
				t.Fatalf("BaseState = %q, want %q", view.BaseState, tt.wantBase)
			}
			if view.CompatState != tt.wantState {
				t.Fatalf("CompatState = %q, want %q", view.CompatState, tt.wantState)
			}
		})
	}
}

func TestProjectLifecycleDesiredStateAndBlockers(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	future := now.Add(30 * time.Minute).Format(time.RFC3339)

	tests := []struct {
		name         string
		input        LifecycleInput
		wantDesired  DesiredState
		wantBlockers []LifecycleBlocker
		wantCauses   []WakeCause
	}{
		{
			name: "pending create claim is a one-shot wake cause",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "creating",
				PendingCreateClaim: true,
				Now:                now,
			},
			wantDesired: DesiredStateRunning,
			wantCauses:  []WakeCause{WakeCausePendingCreate},
		},
		{
			name: "explicit wake request is a durable wake cause",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "asleep",
				WakeRequest: "explicit",
				Now:         now,
			},
			wantDesired: DesiredStateRunning,
			wantCauses:  []WakeCause{WakeCauseExplicit},
		},
		{
			name: "future hold blocks an otherwise runnable create claim",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "creating",
				PendingCreateClaim: true,
				HeldUntil:          future,
				Now:                now,
			},
			wantDesired:  DesiredStateBlocked,
			wantBlockers: []LifecycleBlocker{BlockerHeld},
			wantCauses:   []WakeCause{WakeCausePendingCreate},
		},
		{
			name: "future quarantine blocks pin wake",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "archived",
				PinAwake:           "true",
				QuarantinedUntil:   future,
				ContinuityEligible: "true",
				Now:                now,
			},
			wantDesired:  DesiredStateBlocked,
			wantBlockers: []LifecycleBlocker{BlockerQuarantined},
			wantCauses:   []WakeCause{WakeCausePinned},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := ProjectLifecycle(tt.input)
			if view.DesiredState != tt.wantDesired {
				t.Fatalf("DesiredState = %q, want %q", view.DesiredState, tt.wantDesired)
			}
			for _, blocker := range tt.wantBlockers {
				if !view.HasBlocker(blocker) {
					t.Fatalf("HasBlocker(%q) = false, blockers = %v", blocker, view.Blockers)
				}
			}
			for _, cause := range tt.wantCauses {
				if !view.HasWakeCause(cause) {
					t.Fatalf("HasWakeCause(%q) = false, causes = %v", cause, view.WakeCauses)
				}
			}
		})
	}
}

func TestProjectLifecycleCreatingStalenessUsesPendingCreateStartedAt(t *testing.T) {
	now := time.Date(2026, 5, 3, 9, 0, 0, 0, time.UTC)
	view := ProjectLifecycle(LifecycleInput{
		Status:                 "open",
		StoredState:            string(StateCreating),
		PendingCreateStartedAt: now.Add(-30 * time.Second).UTC().Format(time.RFC3339),
		Runtime:                RuntimeFacts{Observed: true, Alive: false},
		CreatedAt:              now.Add(-2 * time.Minute),
		StaleCreatingAfter:     time.Minute,
		Now:                    now,
	})

	if view.RuntimeProjection != RuntimeProjectionFreshCreating {
		t.Fatalf("RuntimeProjection = %q, want %q", view.RuntimeProjection, RuntimeProjectionFreshCreating)
	}
	if view.ReconciledState != StateCreating {
		t.Fatalf("ReconciledState = %q, want %q", view.ReconciledState, StateCreating)
	}
}

func TestProjectLifecycleNamedIdentityProjection(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		input        LifecycleInput
		wantIdentity IdentityProjection
		wantDesired  DesiredState
		wantBlocker  LifecycleBlocker
	}{
		{
			name: "configured named identity without a bead is reserved but not desired",
			input: LifecycleInput{
				NamedIdentity: NamedIdentityInput{
					Identity:         "worker",
					Configured:       true,
					HasCanonicalBead: false,
				},
				Now: now,
			},
			wantIdentity: IdentityReservedUnmaterialized,
			wantDesired:  DesiredStateUndesired,
		},
		{
			name: "always named identity without a bead is desired running",
			input: LifecycleInput{
				NamedIdentity: NamedIdentityInput{
					Identity:         "worker",
					Configured:       true,
					HasCanonicalBead: false,
				},
				WakeCauses: []WakeCause{WakeCauseNamedAlways},
				Now:        now,
			},
			wantIdentity: IdentityReservedUnmaterialized,
			wantDesired:  DesiredStateRunning,
		},
		{
			name: "configured named conflict blocks materialization",
			input: LifecycleInput{
				NamedIdentity: NamedIdentityInput{
					Identity:         "worker",
					Configured:       true,
					HasCanonicalBead: false,
					Conflict:         true,
				},
				WakeCauses: []WakeCause{WakeCauseNamedAlways},
				Now:        now,
			},
			wantIdentity: IdentityConflict,
			wantDesired:  DesiredStateBlocked,
			wantBlocker:  BlockerIdentityConflict,
		},
		{
			name: "materialized continuity eligible named bead is canonical",
			input: LifecycleInput{
				Status:                  "open",
				StoredState:             "asleep",
				ConfiguredNamedIdentity: "worker",
				ContinuityEligible:      "true",
				PreserveIdentity:        true,
				Now:                     now,
			},
			wantIdentity: IdentityCanonical,
			wantDesired:  DesiredStateAsleep,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := ProjectLifecycle(tt.input)
			if view.Identity != tt.wantIdentity {
				t.Fatalf("Identity = %q, want %q", view.Identity, tt.wantIdentity)
			}
			if view.DesiredState != tt.wantDesired {
				t.Fatalf("DesiredState = %q, want %q", view.DesiredState, tt.wantDesired)
			}
			if tt.wantBlocker != "" && !view.HasBlocker(tt.wantBlocker) {
				t.Fatalf("HasBlocker(%q) = false, blockers = %v", tt.wantBlocker, view.Blockers)
			}
		})
	}
}

func TestProjectLifecycleConflictIsBlockerOverlay(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		namedInput  NamedIdentityInput
		wantBlocker LifecycleBlocker
	}{
		{
			name: "canonical named bead with a live conflicting claimant",
			namedInput: NamedIdentityInput{
				Identity:         "worker",
				Configured:       true,
				HasCanonicalBead: true,
				Conflict:         true,
			},
			wantBlocker: BlockerIdentityConflict,
		},
		{
			name: "canonical named bead with duplicate open canonical bead",
			namedInput: NamedIdentityInput{
				Identity:           "worker",
				Configured:         true,
				HasCanonicalBead:   true,
				DuplicateCanonical: true,
			},
			wantBlocker: BlockerDuplicateCanonical,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := LifecycleInputFromMetadata("open", map[string]string{
				"state":                     "asleep",
				"session_name":              "s-worker",
				"configured_named_identity": "worker",
				"continuity_eligible":       "true",
			})
			input.NamedIdentity = tt.namedInput
			input.WakeCauses = []WakeCause{WakeCauseNamedAlways}
			input.Now = now
			view := ProjectLifecycle(input)

			if view.Identity != IdentityCanonical {
				t.Fatalf("Identity = %q, want canonical ownership with blocker overlay", view.Identity)
			}
			if !view.HasBlocker(tt.wantBlocker) {
				t.Fatalf("HasBlocker(%q) = false, blockers = %v", tt.wantBlocker, view.Blockers)
			}
			if view.DesiredState != DesiredStateBlocked {
				t.Fatalf("DesiredState = %q, want blocked", view.DesiredState)
			}
		})
	}
}

func TestProjectLifecycleRuntimeLivenessProjection(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name                string
		input               LifecycleInput
		wantRuntime         RuntimeProjection
		wantReconciledState State
		wantReset           bool
		wantHeld            bool
	}{
		{
			name: "alive runtime heals advisory state to awake",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "asleep",
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
		},
		{
			name: "dead active runtime heals to asleep and resets stale resume identity",
			input: LifecycleInput{
				Status:            "open",
				StoredState:       "active",
				SessionKey:        "old-provider-conversation",
				StartedConfigHash: "old-config",
				Runtime:           RuntimeFacts{Observed: true, Alive: false},
				Now:               now,
			},
			wantRuntime:         RuntimeProjectionMissing,
			wantReconciledState: StateAsleep,
			wantReset:           true,
		},
		{
			name: "dead active runtime with rate-limit reason preserves resume identity",
			input: LifecycleInput{
				Status:            "open",
				StoredState:       "active",
				SessionKey:        "provider-conversation",
				StartedConfigHash: "config",
				SleepReason:       "rate_limit",
				Runtime:           RuntimeFacts{Observed: true, Alive: false},
				Now:               now,
			},
			wantRuntime:         RuntimeProjectionMissing,
			wantReconciledState: StateAsleep,
		},
		{
			name: "dead active runtime with runtime-missing reason preserves resume identity",
			input: LifecycleInput{
				Status:            "open",
				StoredState:       "active",
				SessionKey:        "provider-conversation",
				StartedConfigHash: "config",
				SleepReason:       "runtime-missing",
				Runtime:           RuntimeFacts{Observed: true, Alive: false},
				Now:               now,
			},
			wantRuntime:         RuntimeProjectionMissing,
			wantReconciledState: StateAsleep,
		},
		{
			name: "dead active runtime with killed reason preserves resume identity",
			input: LifecycleInput{
				Status:            "open",
				StoredState:       "active",
				SessionKey:        "provider-conversation",
				StartedConfigHash: "config",
				SleepReason:       string(SleepReasonKilled),
				Runtime:           RuntimeFacts{Observed: true, Alive: false},
				Now:               now,
			},
			wantRuntime:         RuntimeProjectionMissing,
			wantReconciledState: StateAsleep,
		},
		{
			name: "fresh creating state stays creating after restart",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "creating",
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				CreatedAt:          now.Add(-30 * time.Second),
				StaleCreatingAfter: time.Minute,
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionFreshCreating,
			wantReconciledState: StateCreating,
		},
		{
			name: "stale creating state heals to asleep and resets stale resume identity",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "creating",
				SessionKey:         "old-provider-conversation",
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				CreatedAt:          now.Add(-2 * time.Minute),
				StaleCreatingAfter: time.Minute,
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionStaleCreating,
			wantReconciledState: StateAsleep,
			wantReset:           true,
		},
		{
			// Regression for #1460: a pending_create_claim left behind by a
			// crashed creator must not protect a stale-creating bead forever.
			// Once the lease window (StaleCreatingAfter) elapses with no live
			// runtime, the bead heals to asleep and the claim no longer wins.
			name: "stale creating heals to asleep even with pending_create_claim",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "creating",
				SessionKey:         "old-provider-conversation",
				PendingCreateClaim: true,
				LastWokeAt:         now.Add(-2 * time.Minute).UTC().Format(time.RFC3339),
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				CreatedAt:          now.Add(-2 * time.Minute),
				StaleCreatingAfter: time.Minute,
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionStaleCreating,
			wantReconciledState: StateAsleep,
			wantReset:           true,
		},
		{
			name: "start-pending with pending_create_claim stays start-pending",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        string(StateStartPending),
				PendingCreateClaim: true,
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				CreatedAt:          now.Add(-2 * time.Minute),
				StaleCreatingAfter: time.Minute,
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionStartRequested,
			wantReconciledState: StateStartPending,
		},
		{
			// Counterpart: while the lease is still fresh, pending_create_claim
			// continues to short-circuit so an in-flight create attempt is not
			// raced.
			name: "fresh creating with pending_create_claim stays in creating",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "creating",
				PendingCreateClaim: true,
				LastWokeAt:         now.Add(-30 * time.Second).UTC().Format(time.RFC3339),
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				CreatedAt:          now.Add(-30 * time.Second),
				StaleCreatingAfter: time.Minute,
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionStartRequested,
			wantReconciledState: StateCreating,
		},
		{
			name: "failed-create with pending_create_claim stays failed-create",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        string(StateFailedCreate),
				PendingCreateClaim: true,
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				CreatedAt:          now.Add(-30 * time.Second),
				StaleCreatingAfter: time.Minute,
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionMissing,
			wantReconciledState: StateFailedCreate,
		},
		{
			name: "non-creating pending_create_claim remains start requested",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "active",
				PendingCreateClaim: true,
				Runtime:            RuntimeFacts{Observed: true, Alive: false},
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionStartRequested,
			wantReconciledState: StateStartPending,
		},
		{
			// An operator suspend leaves the runtime up until the user-hold
			// drain stops it; healing the row to awake in that window would
			// rewrite the suspend as awake until the drain lands (PR #9355).
			name: "alive suspended runtime under an active hold stays suspended",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "suspended",
				HeldUntil:   now.Add(time.Hour).Format(time.RFC3339),
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateSuspended,
			wantHeld:            true,
		},
		{
			name: "alive suspended runtime with a lapsed hold heals to awake",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "suspended",
				HeldUntil:   now.Add(-time.Minute).Format(time.RFC3339),
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
		},
		{
			name: "alive suspended runtime without a hold heals to awake",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "suspended",
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
		},
		{
			name: "alive suspended runtime whose hold ends now heals to awake",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "suspended",
				HeldUntil:   now.Format(time.RFC3339),
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
		},
		{
			name: "alive suspended runtime with an unparseable hold heals to awake",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "suspended",
				HeldUntil:   "not-a-time",
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
		},
		{
			// A suspend that landed mid-start keeps the awake projection
			// that recoverRunningPendingCreate rolls the start back through.
			name: "alive suspended runtime mid-start under an active hold heals to awake",
			input: LifecycleInput{
				Status:             "open",
				StoredState:        "suspended",
				HeldUntil:          now.Add(time.Hour).Format(time.RFC3339),
				PendingCreateClaim: true,
				Runtime:            RuntimeFacts{Observed: true, Alive: true},
				Now:                now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
			wantHeld:            true,
		},
		{
			name: "alive asleep runtime under an active hold heals to awake",
			input: LifecycleInput{
				Status:      "open",
				StoredState: "asleep",
				HeldUntil:   now.Add(time.Hour).Format(time.RFC3339),
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			},
			wantRuntime:         RuntimeProjectionAlive,
			wantReconciledState: StateAwake,
			wantHeld:            true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := ProjectLifecycle(tt.input)
			if got := view.HasBlocker(BlockerHeld); got != tt.wantHeld {
				t.Fatalf("HasBlocker(held) = %v, want %v (blockers %v)", got, tt.wantHeld, view.Blockers)
			}
			if view.RuntimeProjection != tt.wantRuntime {
				t.Fatalf("RuntimeProjection = %q, want %q", view.RuntimeProjection, tt.wantRuntime)
			}
			if view.ReconciledState != tt.wantReconciledState {
				t.Fatalf("ReconciledState = %q, want %q", view.ReconciledState, tt.wantReconciledState)
			}
			if view.ResetContinuation != tt.wantReset {
				t.Fatalf("ResetContinuation = %v, want %v", view.ResetContinuation, tt.wantReset)
			}
		})
	}
}

func TestProjectLifecycleMissingConfigBlocksWake(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name  string
		input LifecycleInput
	}{
		{
			name: "orphaned continuity eligible named bead keeps identity but blocks wake",
			input: LifecycleInput{
				Status:                  "open",
				StoredState:             "orphaned",
				ConfiguredNamedIdentity: "worker",
				ContinuityEligible:      "true",
				PinAwake:                "true",
				Now:                     now,
			},
		},
		{
			name: "known missing config blocks otherwise active materialized identity",
			input: LifecycleInput{
				Status:        "open",
				StoredState:   "asleep",
				PinAwake:      "true",
				ConfigMissing: true,
				Now:           now,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := ProjectLifecycle(tt.input)
			if !view.HasBlocker(BlockerMissingConfig) {
				t.Fatalf("HasBlocker(%q) = false, blockers = %v", BlockerMissingConfig, view.Blockers)
			}
			if view.DesiredState != DesiredStateBlocked {
				t.Fatalf("DesiredState = %q, want blocked", view.DesiredState)
			}
		})
	}
}

func TestLifecycleDisplayReasonUsesOnlyActiveLifecycleReasons(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour).Format(time.RFC3339)
	future := now.Add(time.Hour).Format(time.RFC3339)

	tests := []struct {
		name string
		meta map[string]string
		want string
	}{
		{
			name: "circuit open wins",
			meta: map[string]string{
				SessionCircuitStateMetadataKey: SessionCircuitStateOpen,
				"sleep_reason":                 "user-hold",
			},
			want: LifecycleReasonCircuitOpen,
		},
		{
			name: "sleep reason wins",
			meta: map[string]string{
				"sleep_reason":      "wait-hold",
				"quarantined_until": future,
				"held_until":        future,
			},
			want: "wait-hold",
		},
		{
			name: "future quarantine is visible",
			meta: map[string]string{
				"quarantined_until": future,
			},
			want: "quarantine",
		},
		{
			name: "expired quarantine is not visible",
			meta: map[string]string{
				"quarantined_until": past,
			},
			want: "",
		},
		{
			name: "expired production quarantine reason is not visible",
			meta: map[string]string{
				"sleep_reason":      "quarantine",
				"quarantined_until": past,
			},
			want: "",
		},
		{
			name: "expired production context churn reason is not visible",
			meta: map[string]string{
				"sleep_reason":      "context-churn",
				"quarantined_until": past,
			},
			want: "",
		},
		{
			name: "expired rate-limit reason is not visible",
			meta: map[string]string{
				"sleep_reason":      "rate_limit",
				"quarantined_until": past,
			},
			want: "",
		},
		{
			name: "wait hold is visible",
			meta: map[string]string{
				"wait_hold": "true",
			},
			want: "wait-hold",
		},
		{
			name: "future user hold is visible",
			meta: map[string]string{
				"held_until": future,
			},
			want: "user-hold",
		},
		{
			name: "expired user hold is not visible",
			meta: map[string]string{
				"held_until": past,
			},
			want: "",
		},
		{
			name: "expired production user hold reason is not visible",
			meta: map[string]string{
				"sleep_reason": "user-hold",
				"held_until":   past,
			},
			want: "",
		},
		{
			name: "historical archived bead suppresses stale blocker reason",
			meta: map[string]string{
				"state":               "archived",
				"continuity_eligible": "false",
				"sleep_reason":        "user-hold",
				"held_until":          future,
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LifecycleDisplayReason("open", tt.meta, now); got != tt.want {
				t.Fatalf("LifecycleDisplayReason = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLifecycleDisplayReasonSuppressesTerminalStatus(t *testing.T) {
	if got := LifecycleDisplayReason("closed", map[string]string{
		"state":        "active",
		"sleep_reason": "user-hold",
	}, time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)); got != "" {
		t.Fatalf("LifecycleDisplayReason = %q, want empty for closed status", got)
	}
}

func TestLifecycleDisplayReasonWithLivenessShowsResetPending(t *testing.T) {
	got := LifecycleDisplayReasonWithLiveness("open", map[string]string{
		"restart_requested": "true",
		"session_name":      "worker-live",
		"sleep_reason":      "user-hold",
	}, time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC), "", func(name string) bool {
		return name == "worker-live"
	})
	if got != "reset-pending" {
		t.Fatalf("LifecycleDisplayReasonWithLiveness = %q, want reset-pending", got)
	}
}

func TestLifecycleDisplayReasonWithLivenessShowsCircuitOpenBeforeLifecycleReason(t *testing.T) {
	got := LifecycleDisplayReasonWithLiveness("open", map[string]string{
		SessionCircuitStateMetadataKey: SessionCircuitStateOpen,
		"sleep_reason":                 "user-hold",
	}, time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC), "", nil)
	if got != LifecycleReasonCircuitOpen {
		t.Fatalf("LifecycleDisplayReasonWithLiveness = %q, want circuit-open", got)
	}
}

func TestLifecycleDisplayReasonWithLivenessShowsContinuationResetPending(t *testing.T) {
	got := LifecycleDisplayReasonWithLiveness("open", map[string]string{
		"continuation_reset_pending": "true",
		"session_name":               "worker-live",
		"sleep_reason":               "user-hold",
	}, time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC), "", func(name string) bool {
		return name == "worker-live"
	})
	if got != "reset-pending" {
		t.Fatalf("LifecycleDisplayReasonWithLiveness = %q, want reset-pending", got)
	}
}

func TestLifecycleDisplayReasonWithLivenessSuppressesTerminalResetPending(t *testing.T) {
	got := LifecycleDisplayReasonWithLiveness("closed", map[string]string{
		"restart_requested": "true",
		"session_name":      "worker-live",
		"sleep_reason":      "user-hold",
	}, time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC), "", func(string) bool {
		return true
	})
	if got != "" {
		t.Fatalf("LifecycleDisplayReasonWithLiveness = %q, want empty for closed status", got)
	}
}

// livenessInfoBead builds an open (or closed) session bead from a metadata map,
// so the InfoFromPersistedBead projection the twin consumes carries the same
// fields LifecycleDisplayReasonWithLiveness reads off the raw map.
func livenessInfoBead(status string, meta map[string]string) beads.Bead {
	return beads.Bead{ID: "gc-liveness", Type: "session", Status: status, Labels: []string{"gc:session"}, Metadata: meta}
}

// TestLifecycleDisplayReasonWithLivenessInfoEquivalence is the load-bearing
// oracle for LifecycleDisplayReasonWithLivenessInfo. It (1) asserts the exact
// reason for each non-trivial branch directly — so a mutation of the twin's
// circuit-open or reset-pending branch fails without depending on the raw form —
// and (2) sweeps the same corpus through the raw LifecycleDisplayReasonWithLiveness
// to pin byte-identity (the display path feeds the twin Info.SessionName as the
// sessionName the raw form would receive).
func TestLifecycleDisplayReasonWithLivenessInfoEquivalence(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour).Format(time.RFC3339)
	future := now.Add(time.Hour).Format(time.RFC3339)
	isRunning := func(name string) bool { return name == "worker-live" }

	cases := []struct {
		name   string
		status string
		meta   map[string]string
		want   string
	}{
		{
			name:   "circuit open wins over sleep reason",
			status: "open",
			meta:   map[string]string{SessionCircuitStateMetadataKey: SessionCircuitStateOpen, "sleep_reason": "user-hold"},
			want:   LifecycleReasonCircuitOpen,
		},
		{
			name:   "reset-pending via restart_requested wins over circuit open",
			status: "open",
			meta: map[string]string{
				"restart_requested":            "true",
				"session_name":                 "worker-live",
				SessionCircuitStateMetadataKey: SessionCircuitStateOpen,
			},
			want: LifecycleReasonResetPending,
		},
		{
			name:   "reset-pending via continuation_reset_pending",
			status: "open",
			meta:   map[string]string{"continuation_reset_pending": "true", "session_name": "worker-live", "sleep_reason": "user-hold"},
			want:   LifecycleReasonResetPending,
		},
		{
			name:   "restart requested but runtime dead falls through",
			status: "open",
			meta:   map[string]string{"restart_requested": "true", "session_name": "worker-dead", SessionCircuitStateMetadataKey: SessionCircuitStateOpen},
			want:   LifecycleReasonCircuitOpen,
		},
		{
			name:   "sleep reason visible",
			status: "open",
			meta:   map[string]string{"sleep_reason": "wait-hold", "quarantined_until": future, "held_until": future},
			want:   "wait-hold",
		},
		{
			name:   "future quarantine visible",
			status: "open",
			meta:   map[string]string{"quarantined_until": future},
			want:   "quarantine",
		},
		{
			name:   "expired quarantine not visible",
			status: "open",
			meta:   map[string]string{"quarantined_until": past},
			want:   "",
		},
		{
			name:   "wait hold visible",
			status: "open",
			meta:   map[string]string{"wait_hold": "true"},
			want:   "wait-hold",
		},
		{
			name:   "future user hold visible",
			status: "open",
			meta:   map[string]string{"held_until": future},
			want:   "user-hold",
		},
		{
			name:   "closed suppresses reset-pending and circuit open",
			status: "closed",
			meta: map[string]string{
				"restart_requested":            "true",
				"session_name":                 "worker-live",
				SessionCircuitStateMetadataKey: SessionCircuitStateOpen,
			},
			want: "",
		},
		{
			name:   "empty",
			status: "open",
			meta:   map[string]string{},
			want:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bead := livenessInfoBead(tc.status, tc.meta)
			info := infoFromPersistedBead(bead)
			got := LifecycleDisplayReasonWithLivenessInfo(info, now, isRunning)
			if got != tc.want {
				t.Fatalf("LifecycleDisplayReasonWithLivenessInfo = %q, want %q", got, tc.want)
			}
			// Byte-identity against the raw form the display path replaces, fed the
			// same sessionName (Info.SessionName) it supplies.
			raw := LifecycleDisplayReasonWithLiveness(bead.Status, bead.Metadata, now, info.SessionName, isRunning)
			if got != raw {
				t.Fatalf("twin %q diverged from raw LifecycleDisplayReasonWithLiveness %q", got, raw)
			}
		})
	}
}

func TestLifecycleWakeConflictStateUsesProjectedTerminalStates(t *testing.T) {
	tests := []struct {
		name   string
		status string
		meta   map[string]string
		want   string
		wantOK bool
	}{
		{
			name:   "closed bead status wins over active metadata",
			status: "closed",
			meta: map[string]string{
				"state": "active",
			},
			want:   "closed",
			wantOK: true,
		},
		{
			name:   "closing metadata blocks wake",
			status: "open",
			meta: map[string]string{
				"state": "closing",
			},
			want:   "closing",
			wantOK: true,
		},
		{
			name:   "archived metadata blocks direct wake",
			status: "open",
			meta: map[string]string{
				"state":               "archived",
				"continuity_eligible": "false",
			},
			want:   "archived",
			wantOK: true,
		},
		{
			name:   "continuity eligible archived metadata does not block direct wake",
			status: "open",
			meta: map[string]string{
				"state":               "archived",
				"continuity_eligible": "true",
			},
			wantOK: false,
		},
		{
			name:   "active metadata does not block wake",
			status: "open",
			meta: map[string]string{
				"state": "active",
			},
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := LifecycleWakeConflictState(tt.status, tt.meta)
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("LifecycleWakeConflictState = %q/%v, want %q/%v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestLifecycleIdentityReleasedUsesProjectedHistoryState(t *testing.T) {
	tests := []struct {
		name string
		meta map[string]string
		want bool
	}{
		{
			name: "archived historical bead is released",
			meta: map[string]string{
				"state":                 "archived",
				"continuity_eligible":   "false",
				"alias":                 "",
				"session_name":          "",
				"session_name_explicit": "",
			},
			want: true,
		},
		{
			name: "archived historical bead still holding identifiers is not released",
			meta: map[string]string{
				"state":               "archived",
				"continuity_eligible": "false",
				"alias":               "worker",
				"session_name":        "s-worker",
			},
			want: false,
		},
		{
			name: "continuity eligible archived bead still owns identity",
			meta: map[string]string{
				"state":               "archived",
				"continuity_eligible": "true",
				"alias":               "worker",
				"session_name":        "s-worker",
			},
			want: false,
		},
		{
			name: "continuity ineligible bead with released identifiers is retired",
			meta: map[string]string{
				"state":               "asleep",
				"continuity_eligible": "false",
				"alias":               "",
				"session_name":        "",
			},
			want: true,
		},
		{
			name: "continuity eligible bead with released identifiers is not retired",
			meta: map[string]string{
				"state":               "asleep",
				"continuity_eligible": "true",
				"alias":               "",
				"session_name":        "",
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LifecycleIdentityReleased("open", tt.meta); got != tt.want {
				t.Fatalf("LifecycleIdentityReleased = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLifecycleUserFacingConsumersStayOnProjectionHelpers(t *testing.T) {
	root := lifecycleRepoRoot(t)
	tests := []struct {
		file      string
		forbidden string
	}{
		{
			file:      "internal/api/handler_sessions.go",
			forbidden: `b.Metadata["sleep_reason"]`,
		},
		{
			file:      "internal/api/handler_sessions.go",
			forbidden: `strings.TrimSpace(b.Metadata["state"])`,
		},
		{
			file:      "cmd/gc/cmd_session.go",
			forbidden: `if sr := b.Metadata["sleep_reason"]; sr != ""`,
		},
		{
			file:      "cmd/gc/doctor_session_model.go",
			forbidden: `strings.TrimSpace(b.Metadata["state"])`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(root, tt.file))
			if err != nil {
				t.Fatalf("read %s: %v", tt.file, err)
			}
			if strings.Contains(string(body), tt.forbidden) {
				t.Fatalf("%s still contains ad hoc lifecycle read %q; use session lifecycle projection helpers", tt.file, tt.forbidden)
			}
		})
	}
}

func TestLifecycleHighRiskWritersStayOnPatchHelpers(t *testing.T) {
	root := lifecycleRepoRoot(t)
	tests := []struct {
		file      string
		required  []string
		forbidden []string
	}{
		{
			file: "cmd/gc/session_reconcile.go",
			required: []string{
				`sessionpkg.ClearExpiredHoldPatch(reason)`,
				`sessionpkg.ClearExpiredQuarantinePatch(reason)`,
			},
			forbidden: []string{
				`batch := map[string]string{"held_until": ""}`,
				`session.Metadata["sleep_reason"] == "user-hold"`,
			},
		},
		{
			file: "cmd/gc/session_beads.go",
			required: []string{
				`session.RetireNamedSessionPatch(now, "removed-configured-named-session", identity)`,
			},
			forbidden: []string{
				`openBeads[idx].Metadata["state"] = "archived"`,
				`openBeads[idx].Metadata["continuity_eligible"] = "false"`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(root, tt.file))
			if err != nil {
				t.Fatalf("read %s: %v", tt.file, err)
			}
			text := string(body)
			for _, required := range tt.required {
				if !strings.Contains(text, required) {
					t.Fatalf("%s no longer contains required lifecycle helper %q", tt.file, required)
				}
			}
			for _, forbidden := range tt.forbidden {
				if strings.Contains(text, forbidden) {
					t.Fatalf("%s still contains direct lifecycle mutation %q; use session lifecycle transition helpers", tt.file, forbidden)
				}
			}
		})
	}
}

func lifecycleRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	if root := bazeltest.OverrideRoot(); root != "" {
		file = filepath.Join(root, "internal", "session", "lifecycle_projection_test.go")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestPreserveConversationOnRuntimeLoss(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want bool
	}{
		{"manual started", Info{SessionOrigin: "manual", SessionKey: "native", StartedConfigHash: "config"}, true},
		{"legacy manual started", Info{ManualSessionMetadata: "true", SessionKey: "native", StartedConfigHash: "config"}, true},
		{"manual never started", Info{SessionOrigin: "manual", SessionKey: "allocated"}, false},
		{"manual missing key", Info{SessionOrigin: "manual", StartedConfigHash: "config"}, false},
		{"pool started", Info{SessionOrigin: "pool", SessionKey: "native", StartedConfigHash: "config"}, false},
		{"named always", Info{ConfiguredNamedSession: true, ConfiguredNamedMode: "always"}, true},
		{"named on demand", Info{ConfiguredNamedSession: true, ConfiguredNamedMode: "on-demand", SessionKey: "native", StartedConfigHash: "config"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PreserveConversationOnRuntimeLoss(tt.info); got != tt.want {
				t.Fatalf("preserve = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestProjectLifecycleAliveSuspendedFollowsHeldBlocker pins the alive
// suspended guard to the BlockerHeld window: across held_until values, an
// alive, suspended, unclaimed row reconciles to suspended exactly when the
// projection reports the held blocker.
func TestProjectLifecycleAliveSuspendedFollowsHeldBlocker(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		heldUntil string
		wantHeld  bool
	}{
		{name: "empty", heldUntil: ""},
		{name: "unparseable", heldUntil: "not-a-time"},
		{name: "past", heldUntil: now.Add(-time.Minute).Format(time.RFC3339)},
		{name: "exactly now", heldUntil: now.Format(time.RFC3339)},
		{name: "just after now", heldUntil: now.Add(time.Second).Format(time.RFC3339), wantHeld: true},
		{name: "far future", heldUntil: now.AddDate(100, 0, 0).Format(time.RFC3339), wantHeld: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := ProjectLifecycle(LifecycleInput{
				Status:      "open",
				StoredState: "suspended",
				HeldUntil:   tt.heldUntil,
				Runtime:     RuntimeFacts{Observed: true, Alive: true},
				Now:         now,
			})
			held := view.HasBlocker(BlockerHeld)
			if held != tt.wantHeld {
				t.Fatalf("HasBlocker(held) = %v, want %v", held, tt.wantHeld)
			}
			if suspended := view.ReconciledState == StateSuspended; suspended != held {
				t.Fatalf("ReconciledState = %q while HasBlocker(held) = %v; want suspended exactly when held", view.ReconciledState, held)
			}
			var wantHeldUntil time.Time
			if parsed, err := time.Parse(time.RFC3339, tt.heldUntil); err == nil {
				wantHeldUntil = parsed
			}
			if !view.HeldUntil.Equal(wantHeldUntil) {
				t.Fatalf("HeldUntil = %v, want %v", view.HeldUntil, wantHeldUntil)
			}
		})
	}
}
