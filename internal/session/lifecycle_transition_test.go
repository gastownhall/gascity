package session

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLifecycleTransitionPatchesSetCompleteMetadata(t *testing.T) {
	now := time.Date(2026, 4, 15, 13, 0, 0, 0, time.UTC)
	resetNow := time.Date(2026, 4, 15, 6, 0, 0, 0, time.FixedZone("test", -7*60*60))

	tests := []struct {
		name  string
		patch MetadataPatch
		want  MetadataPatch
	}{
		{
			name:  "request explicit wake",
			patch: RequestExplicitWakePatch("explicit", now),
			want: MetadataPatch{
				"wake_request":      "explicit",
				"wake_requested_at": now.UTC().Format(time.RFC3339),
			},
		},
		{
			name:  "request wake",
			patch: RequestWakePatch("explicit", now),
			want: MetadataPatch{
				"state":                     string(StateStartPending),
				"state_reason":              "explicit",
				"pending_create_claim":      "true",
				"pending_create_started_at": now.UTC().Format(time.RFC3339),
				"sleep_reason":              "",
				"wake_attempts":             "0",
				"churn_count":               "0",
			},
		},
		{
			name: "pre wake resume mode",
			patch: PreWakePatch(PreWakePatchInput{
				Generation:        3,
				InstanceToken:     "token-3",
				ContinuationEpoch: 2,
				Now:               now,
				SleepReason:       "idle-timeout",
				FreshWake:         false,
			}),
			want: MetadataPatch{
				"instance_token":             "token-3",
				"continuation_epoch":         "2",
				"continuation_reset_pending": "",
				"detached_at":                "",
				"state":                      string(StateCreating),
				"pending_create_started_at":  now.UTC().Format(time.RFC3339),
				"last_woke_at":               now.UTC().Format(time.RFC3339),
				"sleep_reason":               "idle-timeout",
				"generation":                 "3",
				"wake_request":               "",
				"wake_requested_at":          "",
			},
		},
		{
			name: "pre wake fresh mode",
			patch: PreWakePatch(PreWakePatchInput{
				Generation:        4,
				InstanceToken:     "token-4",
				ContinuationEpoch: 5,
				Now:               now,
				FreshWake:         true,
			}),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"instance_token":             "token-4",
				"continuation_epoch":         "5",
				"continuation_reset_pending": "",
				"detached_at":                "",
				"state":                      string(StateCreating),
				"pending_create_started_at":  now.UTC().Format(time.RFC3339),
				"last_woke_at":               now.UTC().Format(time.RFC3339),
				"sleep_reason":               "",
				"generation":                 "4",
				"wake_request":               "",
				"wake_requested_at":          "",
				"session_key":                "",
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
			},
		},
		{
			name:  "continuation reset wake",
			patch: ContinuationResetWakePatch(now),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"state":                      string(StateStartPending),
				"state_reason":               "continuation-reset",
				"pending_create_claim":       "true",
				"pending_create_started_at":  now.UTC().Format(time.RFC3339),
				"sleep_reason":               "",
				"wake_attempts":              "0",
				"churn_count":                "0",
				"session_key":                "",
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          "",
			},
		},
		{
			name:  "confirm started",
			patch: ConfirmStartedPatch(now),
			want: MetadataPatch{
				"state":                     string(StateActive),
				"state_reason":              "creation_complete",
				"creation_complete_at":      now.UTC().Format(time.RFC3339),
				"awake_started_at":          now.UTC().Format(time.RFC3339),
				"pending_create_claim":      "",
				"pending_create_started_at": "",
				"sleep_reason":              "",
			},
		},
		{
			name:  "begin drain",
			patch: BeginDrainPatch(now, "config-drift"),
			want: MetadataPatch{
				"state":        string(StateDraining),
				"state_reason": "config-drift",
				"drain_at":     now.Format(time.RFC3339),
			},
		},
		{
			name:  "sleep",
			patch: SleepPatch(now, "idle-timeout"),
			want: MetadataPatch{
				"state":                     string(StateAsleep),
				"state_reason":              "",
				"sleep_reason":              "idle-timeout",
				"last_woke_at":              "",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
				"slept_at":                  now.Format(time.RFC3339),
			},
		},
		{
			name:  "acknowledge drain resume mode",
			patch: AcknowledgeDrainPatch(now, false),
			want: MetadataPatch{
				"state":                     "drained",
				"state_reason":              "",
				"last_woke_at":              "",
				"slept_at":                  now.UTC().Format(time.RFC3339),
				"pending_create_claim":      "",
				"pending_create_started_at": "",
			},
		},
		{
			name:  "acknowledge drain fresh mode",
			patch: AcknowledgeDrainPatch(now, true),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"state":                      "drained",
				"state_reason":               "",
				"last_woke_at":               "",
				"slept_at":                   now.UTC().Format(time.RFC3339),
				"pending_create_claim":       "",
				"pending_create_started_at":  "",
				"session_key":                "",
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          "",
			},
		},
		{
			name:  "complete drain fresh mode",
			patch: CompleteDrainPatch(now, "idle", true),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"state":                      string(StateAsleep),
				"state_reason":               "",
				"sleep_reason":               "idle",
				"last_woke_at":               "",
				"pending_create_claim":       "",
				"pending_create_started_at":  "",
				"slept_at":                   now.Format(time.RFC3339),
				"session_key":                "",
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          "",
			},
		},
		{
			name:  "restart request",
			patch: RestartRequestPatch("new-session-key", resetNow),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"restart_requested":          "",
				"started_config_hash":        "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          resetNow.UTC().Format(time.RFC3339),
				"last_woke_at":               "",
				"pending_create_claim":       "",
				"pending_create_started_at":  "",
				"session_key":                "new-session-key",
				// Priming markers share started_config_hash's lifetime (S19
				// Stage 2 C-7): a restart handoff forces a fresh re-prime.
				"primed_at":            "",
				"priming_attempted_at": "",
				"prompt_hash":          "",
			},
		},
		{
			name:  "restart request without rotated key",
			patch: RestartRequestPatch("", resetNow),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"restart_requested":          "",
				"started_config_hash":        "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          resetNow.UTC().Format(time.RFC3339),
				"last_woke_at":               "",
				"pending_create_claim":       "",
				"pending_create_started_at":  "",
				// Priming markers share started_config_hash's lifetime (S19
				// Stage 2 C-7): a restart handoff forces a fresh re-prime.
				"primed_at":            "",
				"priming_attempted_at": "",
				"prompt_hash":          "",
			},
		},
		{
			name:  "config drift reset to creating",
			patch: ConfigDriftResetPatch(StateCreating, "new-session-key", now),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"state":                      string(StateCreating),
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
				"last_woke_at":               "",
				"restart_requested":          "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          now.UTC().Format(time.RFC3339),
				"pending_create_claim":       "true",
				"pending_create_started_at":  now.UTC().Format(time.RFC3339),
				"session_key":                "new-session-key",
			},
		},
		{
			name:  "config drift reset to asleep",
			patch: ConfigDriftResetPatch(StateAsleep, "new-session-key", now),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"state":                      string(StateAsleep),
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
				"last_woke_at":               "",
				"restart_requested":          "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          "",
				"pending_create_claim":       "",
				"pending_create_started_at":  "",
				"session_key":                "new-session-key",
			},
		},
		{
			name:  "config drift reset to asleep without rotated key",
			patch: ConfigDriftResetPatch(StateAsleep, "", now),
			want: MetadataPatch{
				"resume_failures":            "",
				"resume_launch":              "",
				"state":                      string(StateAsleep),
				"started_config_hash":        "",
				"started_live_hash":          "",
				"live_hash":                  "",
				"startup_dialog_verified":    "",
				"primed_at":                  "",
				"priming_attempted_at":       "",
				"prompt_hash":                "",
				"last_woke_at":               "",
				"restart_requested":          "",
				"continuation_reset_pending": "true",
				ResetCommittedAtKey:          "",
				"pending_create_claim":       "",
				"pending_create_started_at":  "",
			},
		},
		{
			name:  "archive continuity eligible",
			patch: ArchivePatch(now, "drain_complete", true),
			want: MetadataPatch{
				"state":                     string(StateArchived),
				"state_reason":              "drain_complete",
				"archived_at":               now.Format(time.RFC3339),
				"continuity_eligible":       "true",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
			},
		},
		{
			name:  "archive historical only",
			patch: ArchivePatch(now, "duplicate-repair", false),
			want: MetadataPatch{
				"state":                     string(StateArchived),
				"state_reason":              "duplicate-repair",
				"archived_at":               now.Format(time.RFC3339),
				"continuity_eligible":       "false",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
			},
		},
		{
			name:  "close",
			patch: ClosePatch(now, "orphaned"),
			want: MetadataPatch{
				"state":                           "orphaned",
				"close_reason":                    "session orphaned: configured agent removed",
				"closed_at":                       now.Format(time.RFC3339),
				"synced_at":                       now.Format(time.RFC3339),
				"usage_close_pending":             "true",
				"usage_closed_at":                 now.Format(time.RFC3339Nano),
				"usage_closed_awake_started_at":   "",
				"usage_closed_session_key":        "",
				"usage_closed_copilot_transcript": "",
			},
		},
		{
			name:  "retire named session",
			patch: RetireNamedSessionPatch(now, "duplicate-repair", "worker"),
			want: MetadataPatch{
				"state":                     string(StateArchived),
				"state_reason":              "duplicate-repair",
				"archived_at":               now.Format(time.RFC3339),
				"continuity_eligible":       "false",
				"alias":                     "",
				"session_name":              "",
				"session_name_explicit":     "",
				"canonical_instance_name":   "",
				"canonical_pool_slot":       "",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
				"retired_named_identity":    "worker",
				"synced_at":                 now.Format(time.RFC3339),
				"sleep_reason":              "",
			},
		},
		{
			name:  "quarantine",
			patch: QuarantinePatch(3),
			want: MetadataPatch{
				"state":            string(StateQuarantined),
				"state_reason":     "crash-loop",
				"quarantine_cycle": "3",
				"last_woke_at":     "",
			},
		},
		{
			name:  "reactivate continuity eligible",
			patch: ReactivatePatch(true),
			want: MetadataPatch{
				"state":                     string(StateAsleep),
				"state_reason":              "reactivated",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
				"continuity_eligible":       "true",
				"crash_count":               "0",
				"archived_at":               "",
			},
		},
		{
			name:  "reactivate historical only",
			patch: ReactivatePatch(false),
			want: MetadataPatch{
				"state":                     string(StateAsleep),
				"state_reason":              "reactivated",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
				"continuity_eligible":       "false",
				"crash_count":               "0",
				"archived_at":               "",
			},
		},
		{
			name:  "clear expired user hold",
			patch: ClearExpiredHoldPatch("user-hold"),
			want: MetadataPatch{
				"sleep_reason": "",
			},
		},
		{
			name:  "clear expired non-hold timer",
			patch: ClearExpiredHoldPatch("idle"),
			want:  MetadataPatch{},
		},
		{
			name:  "clear expired quarantine",
			patch: ClearExpiredQuarantinePatch("quarantine"),
			want: MetadataPatch{
				"wake_attempts": "0",
				"churn_count":   "0",
				"sleep_reason":  "",
			},
		},
		{
			name:  "clear expired context churn",
			patch: ClearExpiredQuarantinePatch("context-churn"),
			want: MetadataPatch{
				"wake_attempts": "0",
				"churn_count":   "0",
				"sleep_reason":  "",
			},
		},
		{
			name:  "clear expired rate limit",
			patch: ClearExpiredQuarantinePatch("rate_limit"),
			want: MetadataPatch{
				"wake_attempts": "0",
				"churn_count":   "0",
				"sleep_reason":  "",
			},
		},
		{
			name:  "clear expired non-quarantine timer",
			patch: ClearExpiredQuarantinePatch("idle"),
			want: MetadataPatch{
				"wake_attempts": "0",
				"churn_count":   "0",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !reflect.DeepEqual(tt.patch, tt.want) {
				t.Fatalf("patch = %#v, want %#v", tt.patch, tt.want)
			}
		})
	}
}

func TestPreWakePatchPreservesResetCommittedAt(t *testing.T) {
	committedAt := "2026-04-15T13:00:00Z"
	meta := map[string]string{
		ResetCommittedAtKey: committedAt,
	}

	got := PreWakePatch(PreWakePatchInput{
		Generation:        1,
		InstanceToken:     "token-1",
		ContinuationEpoch: 1,
		Now:               time.Date(2026, 4, 15, 13, 1, 0, 0, time.UTC),
		FreshWake:         true,
	}).Apply(meta)

	if got[ResetCommittedAtKey] != committedAt {
		t.Fatalf("PreWakePatch should preserve %s, got %q", ResetCommittedAtKey, got[ResetCommittedAtKey])
	}
}

// TestPreWakePatchKeepsEpisodePendingCreateStartedAt: the pre-wake commit runs
// before every start attempt, so re-stamping pending_create_started_at there
// reset the stale-create clock on each retry and the bound never expired. A
// wake that continues an episode keeps the episode's marker; a new episode, or
// an unreadable marker, gets a fresh stamp.
func TestPreWakePatchKeepsEpisodePendingCreateStartedAt(t *testing.T) {
	now := time.Date(2026, 9, 3, 1, 54, 51, 0, time.UTC)
	fresh := now.UTC().Format(time.RFC3339)
	episode := "2026-09-02T23:17:00Z"
	for _, tc := range []struct {
		name    string
		episode string
		want    string
	}{
		{name: "continuing episode keeps its start", episode: episode, want: episode},
		{name: "new episode stamps now", episode: "", want: fresh},
		{name: "unreadable marker stamps now", episode: "not-a-time", want: fresh},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := PreWakePatch(PreWakePatchInput{
				Generation:                    2,
				InstanceToken:                 "token-2",
				ContinuationEpoch:             1,
				Now:                           now,
				EpisodePendingCreateStartedAt: tc.episode,
			})
			if got["pending_create_started_at"] != tc.want {
				t.Fatalf("pending_create_started_at = %q, want %q", got["pending_create_started_at"], tc.want)
			}
			if got["last_woke_at"] != fresh {
				t.Fatalf("last_woke_at = %q, want %q: the per-attempt lease still renews", got["last_woke_at"], fresh)
			}
		})
	}
}

func TestMetadataPatchApplyReturnsMergedCopy(t *testing.T) {
	original := map[string]string{
		"state":        string(StateAsleep),
		"session_name": "s-worker",
	}
	patch := RequestWakePatch("pin", time.Date(2026, 4, 15, 13, 0, 0, 0, time.UTC))

	merged := patch.Apply(original)
	if merged["state"] != string(StateStartPending) {
		t.Fatalf("merged state = %q, want start-pending", merged["state"])
	}
	if merged["session_name"] != "s-worker" {
		t.Fatalf("merged session_name = %q, want preserved", merged["session_name"])
	}
	if original["state"] != string(StateAsleep) {
		t.Fatalf("original state = %q, want original map unchanged", original["state"])
	}
}

func TestCommitStartedPatchStampsFreshAwakeEpochOnlyForNewInterval(t *testing.T) {
	t0 := time.Date(2026, 4, 18, 12, 0, 0, 0, time.UTC)

	// A genuine start/wake opens a new awake interval and stamps a fresh epoch.
	startA := CommitStartedPatch(CommitStartedPatchInput{ConfirmState: true, StartsAwakeInterval: true, Now: t0})
	epochA := startA["awake_started_at"]
	if epochA == "" {
		t.Fatal("StartsAwakeInterval must stamp awake_started_at")
	}

	// A second start a few hundred ms later (e.g. a rapid drain/rewake on a
	// reused session bead) must get a distinct epoch, or the second awake
	// interval would be suppressed by the first interval's emit marker.
	startB := CommitStartedPatch(CommitStartedPatchInput{ConfirmState: true, StartsAwakeInterval: true, Now: t0.Add(250 * time.Millisecond)})
	if startB["awake_started_at"] == epochA {
		t.Fatalf("sub-second re-start reused epoch %q; intervals would collide", epochA)
	}

	// A recovery re-confirmation of an already-running runtime must not reset
	// the in-flight interval's epoch.
	recovered := CommitStartedPatch(CommitStartedPatchInput{ConfirmState: true, StartsAwakeInterval: false, Now: t0.Add(time.Hour)})
	if v, ok := recovered["awake_started_at"]; ok {
		t.Fatalf("recovery re-confirm must not stamp awake_started_at, got %q", v)
	}
}

func TestCommitStartedPatchBuildsAtomicStartMetadata(t *testing.T) {
	now := time.Date(2026, 4, 18, 12, 0, 0, 0, time.UTC)
	patch := CommitStartedPatch(CommitStartedPatchInput{
		CoreHash:                "core-hash",
		LiveHash:                "live-hash",
		ProvisionHash:           "provision-hash",
		LaunchHash:              "launch-hash",
		CoreBreakdown:           `{"command":"core-hash"}`,
		ConfirmState:            true,
		ClearSleepReason:        true,
		ClearPendingCreateClaim: true,
		Now:                     now,
	})

	want := MetadataPatch{
		"started_config_hash":        "core-hash",
		"live_hash":                  "live-hash",
		"started_live_hash":          "live-hash",
		"started_provision_hash":     "provision-hash",
		"started_launch_hash":        "launch-hash",
		"continuation_reset_pending": "",
		ResetCommittedAtKey:          "",
		"core_hash_breakdown":        `{"command":"core-hash"}`,
		"state":                      string(StateActive),
		"state_reason":               "creation_complete",
		"creation_complete_at":       now.Format(time.RFC3339),
		"sleep_reason":               "",
		"pending_create_claim":       "",
		"pending_create_started_at":  "",
	}
	if !reflect.DeepEqual(patch, want) {
		t.Fatalf("patch = %#v, want %#v", patch, want)
	}
}

func TestCommitStartedPatchClearsResetCommittedAt(t *testing.T) {
	committedAt := "2026-07-08T20:09:10Z"
	patch := CommitStartedPatch(CommitStartedPatchInput{
		CoreHash:     "core-hash",
		ConfirmState: true,
		Now:          time.Date(2026, 7, 8, 20, 10, 30, 0, time.UTC),
	})

	if got, ok := patch[ResetCommittedAtKey]; !ok || got != "" {
		t.Fatalf("successful start must clear %s after prior reset %s; got present=%v value=%q", ResetCommittedAtKey, committedAt, ok, got)
	}

	merged := patch.Apply(MetadataPatch{ResetCommittedAtKey: committedAt, "continuation_reset_pending": "true"})
	if merged[ResetCommittedAtKey] != "" {
		t.Fatalf("merged metadata kept stale %s = %q", ResetCommittedAtKey, merged[ResetCommittedAtKey])
	}
	if merged["continuation_reset_pending"] != "" {
		t.Fatalf("merged metadata kept continuation_reset_pending = %q", merged["continuation_reset_pending"])
	}
}

// Callers that set ClearPendingCreateClaim must see the claim cleared in the
// same batch as state/state_reason/creation_complete_at so the sweep never
// observes a transient state where the claim is gone but the post-create
// marker isn't set yet.
func TestCommitStartedPatchClearsPendingCreateClaimAtomicallyWithStateTransition(t *testing.T) {
	now := time.Date(2026, 4, 18, 12, 0, 0, 0, time.UTC)
	patch := CommitStartedPatch(CommitStartedPatchInput{
		CoreHash:                "c",
		LiveHash:                "l",
		ConfirmState:            true,
		ClearPendingCreateClaim: true,
		Now:                     now,
	})
	required := []string{"state", "state_reason", "creation_complete_at", "pending_create_claim", "pending_create_started_at"}
	for _, key := range required {
		if _, ok := patch[key]; !ok {
			t.Fatalf("patch missing %q — sweep-visibility atomicity broken: %#v", key, patch)
		}
	}
	if patch["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", patch["pending_create_claim"])
	}
	if patch["pending_create_started_at"] != "" {
		t.Fatalf("pending_create_started_at = %q, want cleared", patch["pending_create_started_at"])
	}
}

func TestCommitStartedPatchClearsCreateStartedAtWhenConfirmingNoClaimStart(t *testing.T) {
	now := time.Date(2026, 5, 19, 15, 0, 0, 0, time.UTC)
	patch := CommitStartedPatch(CommitStartedPatchInput{
		CoreHash:     "c",
		LiveHash:     "l",
		ConfirmState: true,
		Now:          now,
	})
	if got := patch["pending_create_started_at"]; got != "" {
		t.Fatalf("pending_create_started_at = %q, want cleared", got)
	}
	if _, ok := patch["pending_create_claim"]; ok {
		t.Fatalf("pending_create_claim should not be touched for a no-claim start: %#v", patch)
	}
}

func TestCommitStartedPatchCanPersistHashesWithoutRestampingState(t *testing.T) {
	patch := CommitStartedPatch(CommitStartedPatchInput{
		CoreHash:         "core-hash",
		LiveHash:         "live-hash",
		ProvisionHash:    "provision-hash",
		LaunchHash:       "launch-hash",
		ClearSleepReason: true,
	})

	want := MetadataPatch{
		"started_config_hash":        "core-hash",
		"live_hash":                  "live-hash",
		"started_live_hash":          "live-hash",
		"started_provision_hash":     "provision-hash",
		"started_launch_hash":        "launch-hash",
		"continuation_reset_pending": "",
		ResetCommittedAtKey:          "",
		"sleep_reason":               "",
	}
	if !reflect.DeepEqual(patch, want) {
		t.Fatalf("patch = %#v, want %#v", patch, want)
	}
}

func TestDrainAckStopPendingPatchOwnsDurableStopPendingMetadata(t *testing.T) {
	now := time.Date(2026, 5, 18, 4, 15, 0, 0, time.UTC)
	patch := DrainAckStopPendingPatch(now)

	want := MetadataPatch{
		"state":                     string(StateDraining),
		"state_reason":              DrainAckStopPendingReason,
		"drain_at":                  now.Format(time.RFC3339),
		"pending_create_claim":      "",
		"pending_create_started_at": "",
	}
	if !reflect.DeepEqual(patch, want) {
		t.Fatalf("patch = %#v, want %#v", patch, want)
	}
}

func TestDrainCompletionPatchesClearStopPendingReason(t *testing.T) {
	now := time.Date(2026, 5, 18, 4, 15, 0, 0, time.UTC)
	tests := []struct {
		name  string
		patch MetadataPatch
	}{
		{name: "acknowledge", patch: AcknowledgeDrainPatch(now, false)},
		{name: "complete", patch: CompleteDrainPatch(now, "idle", false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := tt.patch["state_reason"]; !ok || got != "" {
				t.Fatalf("state_reason = %q, present=%v; want explicit clear", got, ok)
			}
		})
	}
}

func TestClearWakeBlockersPatchClearsOnlyWakeBlockerMetadata(t *testing.T) {
	tests := []struct {
		name        string
		state       State
		sleepReason string
		want        MetadataPatch
	}{
		{
			name:        "wait hold asleep",
			state:       StateAsleep,
			sleepReason: "wait-hold",
			want: MetadataPatch{
				"wake_attempts":         "0",
				"wake_refused_event_at": "",
				"churn_count":           "0",
				"sleep_reason":          "",
			},
		},
		{
			name:        "drained compatibility becomes asleep",
			state:       StateDrained,
			sleepReason: "drained",
			want: MetadataPatch{
				"wake_attempts":         "0",
				"wake_refused_event_at": "",
				"churn_count":           "0",
				"state":                 string(StateAsleep),
				"sleep_reason":          "",
				"slept_at":              waitStoreNow.UTC().Format(time.RFC3339),
			},
		},
		{
			name:        "suspended compatibility becomes asleep",
			state:       StateSuspended,
			sleepReason: "user-hold",
			want: MetadataPatch{
				"wake_attempts":         "0",
				"wake_refused_event_at": "",
				"churn_count":           "0",
				"state":                 string(StateAsleep),
				"sleep_reason":          "",
				"slept_at":              waitStoreNow.UTC().Format(time.RFC3339),
			},
		},
		{
			name:        "idle reason is preserved",
			state:       StateAsleep,
			sleepReason: "idle",
			want: MetadataPatch{
				"wake_attempts":         "0",
				"wake_refused_event_at": "",
				"churn_count":           "0",
			},
		},
		{
			name:        "rate limit reason is cleared",
			state:       StateAsleep,
			sleepReason: "rate_limit",
			want: MetadataPatch{
				"wake_attempts":         "0",
				"wake_refused_event_at": "",
				"churn_count":           "0",
				"sleep_reason":          "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClearWakeBlockersPatch(tt.state, tt.sleepReason, waitStoreNow)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("patch = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestRequestWakePatchClearsStaleWakeBlockers(t *testing.T) {
	now := time.Date(2026, 4, 15, 13, 0, 0, 0, time.UTC)
	merged := RequestWakePatch("manual", now).Apply(map[string]string{
		"state":             string(StateAsleep),
		"held_until":        "9999-12-31T23:59:59Z",
		"quarantined_until": "9999-12-31T23:59:59Z",
		"sleep_reason":      "wait-hold",
		"wait_hold":         "true",
		"sleep_intent":      "idle-stop-pending",
		"wake_attempts":     "4",
		"churn_count":       "2",
	})

	if merged["sleep_reason"] != "" {
		t.Fatalf("sleep_reason = %q, want cleared", merged["sleep_reason"])
	}
	// The holds are the cells' (R7c): the builder leaves them.
	for _, key := range []string{"held_until", "quarantined_until", "wait_hold", "sleep_intent"} {
		if merged[key] == "" {
			t.Fatalf("%s cleared by the builder, want it left to its cell", key)
		}
	}
	for _, key := range []string{"wake_attempts", "churn_count"} {
		if merged[key] != "0" {
			t.Fatalf("%s = %q, want reset to 0", key, merged[key])
		}
	}
	if got, want := merged["pending_create_started_at"], now.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("pending_create_started_at = %q, want %q", got, want)
	}
}

func TestArchivePatchClearsStaleCreateClaim(t *testing.T) {
	now := time.Date(2026, 4, 15, 13, 0, 0, 0, time.UTC)
	merged := ArchivePatch(now, "failed-create", false).Apply(map[string]string{
		"state":                string(StateCreating),
		"pending_create_claim": "true",
	})

	if merged["state"] != string(StateArchived) {
		t.Fatalf("state = %q, want archived", merged["state"])
	}
	if merged["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", merged["pending_create_claim"])
	}
	if merged["pending_create_started_at"] != "" {
		t.Fatalf("pending_create_started_at = %q, want cleared", merged["pending_create_started_at"])
	}
}

func TestReactivatePatchDoesNotForceHistoricalBeadEligible(t *testing.T) {
	merged := ReactivatePatch(false).Apply(map[string]string{
		"state":               string(StateArchived),
		"continuity_eligible": "false",
	})

	if merged["state"] != string(StateAsleep) {
		t.Fatalf("state = %q, want asleep", merged["state"])
	}
	if merged["continuity_eligible"] != "false" {
		t.Fatalf("continuity_eligible = %q, want false", merged["continuity_eligible"])
	}
}

func TestSleepPatchClearsStaleStateReasonOnApply(t *testing.T) {
	merged := SleepPatch(time.Date(2026, 5, 14, 16, 0, 0, 0, time.UTC), "idle-timeout").Apply(map[string]string{
		"state":        string(StateDraining),
		"state_reason": "creation_complete",
	})
	if got := merged["state_reason"]; got != "" {
		t.Fatalf("state_reason = %q, want cleared", got)
	}
}

func TestAcknowledgeDrainPatchClearsStaleStateReasonOnApply(t *testing.T) {
	now := time.Date(2026, 5, 18, 4, 15, 0, 0, time.UTC)
	merged := AcknowledgeDrainPatch(now, false).Apply(map[string]string{
		"state":        string(StateDraining),
		"state_reason": "creation_complete",
	})
	if got := merged["state_reason"]; got != "" {
		t.Fatalf("state_reason = %q, want cleared", got)
	}
}

// TestFreshWakeReRearmClearsResetCommittedAt is a regression test for
// gascity#4067: a session that re-arms continuation_reset_pending on a later
// fresh-wake drain cycle must not inherit the reset_committed_at stamp of an
// earlier restart handoff. The re-arm is passive, so it clears the stamp;
// otherwise recordResetStallIfDue measures elapsed time against the stale
// first-cycle stamp and fires a false reset-stalled diagnostic.
func TestFreshWakeReRearmClearsResetCommittedAt(t *testing.T) {
	firstRestart := time.Date(2026, 5, 14, 10, 0, 0, 0, time.UTC)
	secondDrainComplete := firstRestart.Add(3 * time.Hour)

	info := Info{ID: "gc-1", SessionKey: "session-key-0"}.ApplyPatch(RestartRequestPatch("session-key-1", firstRestart))
	if want := firstRestart.UTC().Format(time.RFC3339); info.ResetCommittedAt != want {
		t.Fatalf("after the restart handoff ResetCommittedAt = %q, want %q", info.ResetCommittedAt, want)
	}

	info = info.ApplyPatch(CompleteDrainPatch(secondDrainComplete, "idle", true))
	if info.ResetCommittedAt != "" {
		t.Fatalf("after the fresh-wake re-arm ResetCommittedAt = %q, want empty (the first cycle's stamp must not survive)", info.ResetCommittedAt)
	}
	if info.ContinuationResetPending != "true" {
		t.Fatalf("after the fresh-wake re-arm ContinuationResetPending = %q, want %q", info.ContinuationResetPending, "true")
	}
}

func TestCanonicalCloseReasonMeetsValidatorThreshold(t *testing.T) {
	// bd's validation.on-close=error rejects close reasons under 20 chars.
	// Every short stateCode that ClosePatch may stamp must round-trip to a
	// reason >=20 chars; this guards against future additions falling back
	// to a too-short literal and reintroducing the reconciler-flap bug.
	stateCodes := []string{
		"gc_swept",
		"orphaned",
		"drained",
		"failed-create",
		"stale-session",
		"duplicate",
		"duplicate-repair",
		"reconfigured",
		"suspended",
	}
	for _, code := range stateCodes {
		got := CanonicalCloseReason(code)
		trimmed := strings.TrimSpace(got)
		if len(trimmed) < 20 {
			t.Errorf("CanonicalCloseReason(%q) = %q (%d trimmed chars); want >=20", code, got, len(trimmed))
		}
	}
}

func TestCanonicalCloseReasonUnknownCodeFallback(t *testing.T) {
	got := CanonicalCloseReason("xyz")
	if trimmed := strings.TrimSpace(got); len(trimmed) < 20 {
		t.Errorf("fallback for unknown short code = %q (%d trimmed chars); want >=20", got, len(trimmed))
	}
	empty := CanonicalCloseReason("")
	if trimmed := strings.TrimSpace(empty); len(trimmed) < 20 {
		t.Errorf("fallback for empty code = %q (%d trimmed chars); want >=20", empty, len(trimmed))
	}
	long := "an-already-long-state-code-of-thirty-plus-characters"
	if got := CanonicalCloseReason(long); got != long {
		t.Errorf("CanonicalCloseReason(%q) = %q; want passthrough", long, got)
	}
}

func TestClosePatchKeepsShortStateCode(t *testing.T) {
	// state must remain the short canonical code so reconciler logic and
	// closedNamedSessionReopenEligible (which switches on state) keep working.
	patch := ClosePatch(time.Now().UTC(), "orphaned")
	if patch["state"] != "orphaned" {
		t.Errorf("state = %q, want %q (short stateCode preserved)", patch["state"], "orphaned")
	}
	if trimmed := strings.TrimSpace(patch["close_reason"]); len(trimmed) < 20 {
		t.Errorf("close_reason = %q (%d trimmed chars); want >=20 to satisfy validator",
			patch["close_reason"], len(trimmed))
	}
}

// TestClosePatchStampsUsageCloseMarker pins the close-time usage marker: every
// close that ends a confirmed awake interval leaves usage_close_pending=true and
// usage_closed_at at the close time, so the usage lane can account an interval
// whose row left the open set in the same commit (#6672). A failed create never
// confirmed a start, so its close writes neither key and leaves any prior value
// untouched.
func TestClosePatchStampsUsageCloseMarker(t *testing.T) {
	now := time.Date(2026, 9, 24, 9, 57, 55, 123456789, time.UTC)
	for _, code := range []string{"drained", "dead-runtime", "orphaned", "stranded-repair", "gc_swept", "duplicate"} {
		patch := ClosePatch(now, code)
		if got := patch["usage_close_pending"]; got != "true" {
			t.Errorf("ClosePatch(%q) usage_close_pending = %q, want true", code, got)
		}
		if got := patch["usage_closed_at"]; got != now.Format(time.RFC3339Nano) {
			t.Errorf("ClosePatch(%q) usage_closed_at = %q, want %q", code, got, now.Format(time.RFC3339Nano))
		}
	}
	failed := ClosePatch(now, string(StateFailedCreate))
	for _, key := range []string{"usage_close_pending", "usage_closed_at", "usage_closed_awake_started_at", "usage_closed_session_key", "usage_closed_copilot_transcript"} {
		if v, ok := failed[key]; ok {
			t.Errorf("ClosePatch(failed-create) writes %s=%q, want the key absent", key, v)
		}
	}
}

// TestUsageClosedIntervalSurvivesTheReopen pins the interval a pending usage
// close names across its row's reopen: the reopen keeps the closed interval's
// awake_started_at and session_key once, the interval view reads them over a
// newer start's, and the row's next close drops them, since that close ended
// the row's current interval.
func TestUsageClosedIntervalSurvivesTheReopen(t *testing.T) {
	closeAt := time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)
	closed := map[string]string{"awake_started_at": "2026-09-24T09:50:00Z", "session_key": "key-1", "state": "drained"}
	if got := UsageReopenPatch(closed); got != nil {
		t.Fatalf("UsageReopenPatch with no pending close = %v, want nothing kept", got)
	}
	for k, v := range ClosePatch(closeAt, "drained") {
		closed[k] = v
	}
	kept := UsageReopenPatch(closed)
	want := MetadataPatch{"usage_closed_awake_started_at": "2026-09-24T09:50:00Z", "usage_closed_session_key": "key-1"}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("UsageReopenPatch = %v, want %v", kept, want)
	}

	// The reopened row starts a newer interval under a fresh key.
	reopened := map[string]string{}
	for k, v := range closed {
		reopened[k] = v
	}
	for k, v := range kept {
		reopened[k] = v
	}
	reopened["awake_started_at"] = "2026-09-24T10:05:00.123456789Z"
	reopened["session_key"] = "key-2"
	if got := UsageReopenPatch(reopened); got != nil {
		t.Fatalf("UsageReopenPatch over kept values = %v, want the first reopen's kept", got)
	}
	interval := UsageClosedIntervalMetadata(reopened)
	if interval["awake_started_at"] != "2026-09-24T09:50:00Z" || interval["session_key"] != "key-1" {
		t.Fatalf("interval view start/key = %q/%q, want the closed interval's 2026-09-24T09:50:00Z/key-1", interval["awake_started_at"], interval["session_key"])
	}
	if reopened["awake_started_at"] != "2026-09-24T10:05:00.123456789Z" || reopened["session_key"] != "key-2" {
		t.Fatal("UsageClosedIntervalMetadata modified the row's own metadata")
	}
	if end := UsageIntervalEnd(interval, time.Date(2026, 9, 24, 9, 50, 0, 0, time.UTC), closeAt.Add(time.Hour)); !end.Equal(closeAt) {
		t.Fatalf("closed interval ends at %s, want the close at %s", end, closeAt)
	}

	for k, v := range ClosePatch(closeAt.Add(30*time.Minute), "drained") {
		reopened[k] = v
	}
	if interval := UsageClosedIntervalMetadata(reopened); interval["awake_started_at"] != "2026-09-24T10:05:00.123456789Z" || interval["session_key"] != "key-2" {
		t.Fatalf("after a second close the interval view start/key = %q/%q, want the row's own", interval["awake_started_at"], interval["session_key"])
	}
	for k, v := range UsageCloseClearPatch() {
		if v != "" {
			t.Fatalf("UsageCloseClearPatch sets %s=%q, want it cleared", k, v)
		}
	}
	if len(UsageCloseClearPatch()) != 5 {
		t.Fatalf("UsageCloseClearPatch = %v, want the marker and the kept start, key and Copilot identity", UsageCloseClearPatch())
	}
}

// TestUsageClosedIntervalKeepsCopilotTranscript pins the Copilot conversation a
// pending usage close ended across its row's reopen. The reopened row's fresh
// wake mints a new generation and captures a new conversation before the usage
// lane settles the closed interval; the interval view must still name the
// closed conversation, and must never lend it the newer one.
func TestUsageClosedIntervalKeepsCopilotTranscript(t *testing.T) {
	closeAt := time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)
	reopen := func(closed map[string]string) map[string]string {
		reopened := map[string]string{}
		for k, v := range closed {
			reopened[k] = v
		}
		for k, v := range UsageReopenPatch(closed) {
			reopened[k] = v
		}
		// The fresh wake: a new interval, generation and captured conversation.
		reopened["awake_started_at"] = "2026-09-24T10:05:00Z"
		reopened["generation"] = "3"
		reopened[MetadataKeyCopilotTranscript] = "3:conv-new"
		return reopened
	}

	closed := map[string]string{"awake_started_at": "2026-09-24T09:50:00Z", "generation": "2", "state": "drained", MetadataKeyCopilotTranscript: "2:conv-old"}
	for k, v := range ClosePatch(closeAt, "drained") {
		closed[k] = v
	}
	if got := UsageReopenPatch(closed)[MetadataKeyUsageClosedCopilotTranscript]; got != "2:conv-old" {
		t.Fatalf("UsageReopenPatch kept Copilot identity %q, want 2:conv-old", got)
	}
	reopened := reopen(closed)
	if got := CopilotTranscriptID(reopened); got != "conv-new" {
		t.Fatalf("the reopened row's own identity = %q, want conv-new", got)
	}
	interval := UsageClosedIntervalMetadata(reopened)
	if got := CopilotTranscriptID(interval); got != "conv-old" {
		t.Fatalf("interval view identity = %q, want the closed conversation conv-old", got)
	}
	if reopened[MetadataKeyCopilotTranscript] != "3:conv-new" || reopened["generation"] != "3" {
		t.Fatal("UsageClosedIntervalMetadata modified the row's own metadata")
	}

	// A closed interval that never captured an identity must not be handed the
	// newer interval's.
	bare := map[string]string{"awake_started_at": "2026-09-24T09:50:00Z", "generation": "2", "state": "drained"}
	for k, v := range ClosePatch(closeAt, "drained") {
		bare[k] = v
	}
	if got := CopilotTranscriptID(UsageClosedIntervalMetadata(reopen(bare))); got != "" {
		t.Fatalf("interval without an identity read %q from the newer conversation", got)
	}

	// An earlier generation's identity is ineligible before close and must stay
	// ineligible after reopen, even if the new interval captures a conversation.
	stale := map[string]string{"awake_started_at": "2026-09-24T09:50:00Z", "generation": "2", "state": "active", MetadataKeyCopilotTranscript: "1:conv-earlier"}
	if got := CopilotTranscriptID(stale); got != "" {
		t.Fatalf("generation 2 read stale identity %q before close", got)
	}
	for k, v := range ClosePatch(closeAt, "drained") {
		stale[k] = v
	}
	if got := UsageReopenPatch(stale)[MetadataKeyUsageClosedCopilotTranscript]; got != "" {
		t.Fatalf("UsageReopenPatch kept stale Copilot identity %q", got)
	}
	if got := CopilotTranscriptID(UsageClosedIntervalMetadata(reopen(stale))); got != "" {
		t.Fatalf("interval without a current-generation identity read %q after reopen", got)
	}

	// The row's next close ended its current interval and drops what the earlier
	// reopen kept.
	for k, v := range ClosePatch(closeAt.Add(time.Hour), "drained") {
		reopened[k] = v
	}
	if got := CopilotTranscriptID(UsageClosedIntervalMetadata(reopened)); got != "conv-new" {
		t.Fatalf("after a second close the interval view identity = %q, want the row's own conv-new", got)
	}
}
