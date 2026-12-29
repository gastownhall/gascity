package main

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/testutil"
)

func TestSessionWake_StateTransitionsAndMetadata(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	tests := []struct {
		name            string
		metadata        map[string]string
		wantState       string
		wantSleepReason string
		wantPending     string
		wantWakeRequest string
	}{
		{
			name: "suspended requests start",
			metadata: map[string]string{
				"template":     "worker",
				"state":        "suspended",
				"held_until":   future,
				"sleep_reason": "user-hold",
			},
			wantState:       "asleep",
			wantSleepReason: "",
			wantPending:     "",
			wantWakeRequest: "explicit",
		},
		{
			name: "drained requests start",
			metadata: map[string]string{
				"template":     "worker",
				"state":        "drained",
				"sleep_reason": "drained",
			},
			wantState:       "asleep",
			wantSleepReason: "",
			wantPending:     "",
			wantWakeRequest: "explicit",
		},
		{
			name: "creating clears quarantine but stays creating",
			metadata: map[string]string{
				"template":          "worker",
				"state":             "creating",
				"quarantined_until": future,
				"sleep_reason":      "quarantine",
				"wake_attempts":     "5",
			},
			wantState:       "creating",
			wantSleepReason: "",
			wantPending:     "",
			wantWakeRequest: "explicit",
		},
		{
			name: "active stays active",
			metadata: map[string]string{
				"template":     "worker",
				"state":        "active",
				"sleep_reason": "idle",
			},
			wantState:       "active",
			wantSleepReason: "idle",
			wantPending:     "",
			wantWakeRequest: "explicit",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			b, err := store.Create(beads.Bead{
				Type:     session.BeadType,
				Labels:   []string{session.LabelSession},
				Metadata: tt.metadata,
			})
			if err != nil {
				t.Fatalf("store.Create(): %v", err)
			}

			if _, err := session.NewStore(beads.SessionStore{Store: store}).WakeSession(b.ID, time.Now(), session.WakeOpts{}); err != nil {
				t.Fatalf("WakeSession: %v", err)
			}

			updated, err := store.Get(b.ID)
			if err != nil {
				t.Fatalf("store.Get(%s): %v", b.ID, err)
			}
			if got := updated.Metadata["state"]; got != tt.wantState {
				t.Fatalf("state = %q, want %q", got, tt.wantState)
			}
			if got := updated.Metadata["sleep_reason"]; got != tt.wantSleepReason {
				t.Fatalf("sleep_reason = %q, want %q", got, tt.wantSleepReason)
			}
			if got := updated.Metadata["pending_create_claim"]; got != tt.wantPending {
				t.Fatalf("pending_create_claim = %q, want %q", got, tt.wantPending)
			}
			if got := updated.Metadata["wake_request"]; got != tt.wantWakeRequest {
				t.Fatalf("wake_request = %q, want %q", got, tt.wantWakeRequest)
			}
			if got := updated.Metadata["held_until"]; got != "" {
				t.Fatalf("held_until = %q, want empty", got)
			}
			if got := updated.Metadata["quarantined_until"]; got != "" {
				t.Fatalf("quarantined_until = %q, want empty", got)
			}
			if got := updated.Metadata["wait_hold"]; got != "" {
				t.Fatalf("wait_hold = %q, want empty", got)
			}
			if got := updated.Metadata["sleep_intent"]; got != "" {
				t.Fatalf("sleep_intent = %q, want empty", got)
			}
			if got := updated.Metadata["wake_attempts"]; got != "0" {
				t.Fatalf("wake_attempts = %q, want 0", got)
			}
			if got := updated.Metadata["churn_count"]; got != "0" {
				t.Fatalf("churn_count = %q, want 0", got)
			}
		})
	}
}

func TestDoSessionWake_PokesManagedControllerAfterStateChange(t *testing.T) {
	store := beads.NewMemStore()
	sessionBead, err := store.Create(beads.Bead{
		Title:  "managed wake session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "s-gc-managed",
			"template":     "worker",
			"state":        "suspended",
			"held_until":   "2026-07-16T01:00:00Z",
			"sleep_reason": "user-hold",
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	var calls []string
	deps := sessionWakeDeps{
		store:        store,
		cityPath:     "/city",
		cityResolved: true,
		now: func() time.Time {
			return time.Date(2026, 7, 16, 0, 0, 0, 0, time.UTC)
		},
		withdrawQueuedWaitNudges: func(cityPath string, nudgeIDs []string) error {
			if cityPath != "/city" {
				t.Fatalf("withdraw cityPath = %q, want /city", cityPath)
			}
			if len(nudgeIDs) != 0 {
				t.Fatalf("withdraw nudge IDs = %v, want none", nudgeIDs)
			}
			calls = append(calls, "withdraw")
			return nil
		},
		cityUsesManagedReconciler: func(cityPath string) bool {
			if cityPath != "/city" {
				t.Fatalf("managed-reconciler cityPath = %q, want /city", cityPath)
			}
			calls = append(calls, "managed")
			return true
		},
		pokeController: func(cityPath string, key reconcilekey.Key) error {
			if cityPath != "/city" {
				t.Fatalf("poke cityPath = %q, want /city", cityPath)
			}
			if want := reconcilekey.Session(sessionBead.ID); key != want {
				t.Fatalf("poke key = %v, want %v", key, want)
			}
			updated, getErr := store.Get(sessionBead.ID)
			if getErr != nil {
				t.Fatalf("store.Get(%s) during poke: %v", sessionBead.ID, getErr)
			}
			if got := updated.Metadata["state"]; got != "asleep" {
				t.Fatalf("state during poke = %q, want asleep", got)
			}
			if got := updated.Metadata["wake_requested_at"]; got != "2026-07-16T00:00:00Z" {
				t.Fatalf("wake_requested_at during poke = %q, want injected time", got)
			}
			calls = append(calls, "poke")
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	if code := doSessionWake(sessionBead.ID, &stdout, &stderr, false, deps); code != 0 {
		t.Fatalf("doSessionWake() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := strings.Join(calls, ","); got != "withdraw,managed,poke" {
		t.Fatalf("effect calls = %q, want withdraw,managed,poke", got)
	}
	if got := stdout.String(); !strings.Contains(got, "wake requested") {
		t.Fatalf("stdout = %q, want wake requested", got)
	}

	updated, err := store.Get(sessionBead.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", sessionBead.ID, err)
	}
	if got := updated.Metadata["state"]; got != "asleep" {
		t.Fatalf("state = %q, want asleep", got)
	}
	if got := updated.Metadata["held_until"]; got != "" {
		t.Fatalf("held_until = %q, want empty", got)
	}
	if got := updated.Metadata["sleep_reason"]; got != "" {
		t.Fatalf("sleep_reason = %q, want empty", got)
	}
}

func TestDoSessionWake_DoesNotPokeWithoutManagedController(t *testing.T) {
	store := beads.NewMemStore()
	sessionBead, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"template": "worker",
			"state":    "suspended",
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	poked := false
	deps := sessionWakeDeps{
		store:        store,
		cityPath:     "/city",
		cityResolved: true,
		now: func() time.Time {
			return time.Date(2026, 7, 16, 0, 0, 0, 0, time.UTC)
		},
		withdrawQueuedWaitNudges: func(string, []string) error {
			return nil
		},
		cityUsesManagedReconciler: func(string) bool {
			return false
		},
		pokeController: func(string, reconcilekey.Key) error {
			poked = true
			return nil
		},
	}

	if code := doSessionWake(sessionBead.ID, &bytes.Buffer{}, &bytes.Buffer{}, false, deps); code != 0 {
		t.Fatalf("doSessionWake() = %d, want 0", code)
	}
	if poked {
		t.Fatal("pokeController called for a city without a managed reconciler")
	}
}

func TestDoSessionWake_PokeFailureWarnsWithoutFailingWake(t *testing.T) {
	store := beads.NewMemStore()
	sessionBead, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"template": "worker",
			"state":    "suspended",
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	deps := sessionWakeDeps{
		store:        store,
		cityPath:     "/city",
		cityResolved: true,
		now: func() time.Time {
			return time.Date(2026, 7, 16, 0, 0, 0, 0, time.UTC)
		},
		withdrawQueuedWaitNudges: func(string, []string) error {
			return nil
		},
		cityUsesManagedReconciler: func(string) bool {
			return true
		},
		pokeController: func(string, reconcilekey.Key) error {
			return errors.New("dial failed")
		},
	}

	var stderr bytes.Buffer
	if code := doSessionWake(sessionBead.ID, &bytes.Buffer{}, &stderr, false, deps); code != 0 {
		t.Fatalf("doSessionWake() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := stderr.String(); !strings.Contains(got, "warning: poke failed: dial failed") || strings.Contains(got, "rolled back") {
		t.Fatalf("stderr = %q, want the poke failure warning with no rollback limit for a row with no pending create", got)
	}
	updated, err := store.Get(sessionBead.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", sessionBead.ID, err)
	}
	if got := updated.Metadata["state"]; got != "asleep" {
		t.Fatalf("state = %q, want asleep", got)
	}
}

// TestDoSessionWake_StuckInFlightAgeGate pins the age-gate on the
// hasRunnableTemplate/stuck-in-flight CLI arm: a session that is still
// healthily mid-create (fresh pending_create_started_at) must wake
// successfully, and only a create that has sat past
// staleCreatingStateTimeout should be rejected. Before the age gate, ANY
// creating/start-pending session with a runnable template failed wake with
// exit 1, even one a provider had just legitimately started.
//
// Every subtest — including the rejecting ones — also asserts that queued wait
// nudges are withdrawn. WakeSession cancels the waits and commits the batch
// before doSessionWake ever sees the result, so a reject arm that returns
// before the cleanup block strands those nudges in the queue with nothing left
// to withdraw them.
func TestDoSessionWake_StuckInFlightAgeGate(t *testing.T) {
	freshStart := time.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339)
	leasedStart := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	staleStart := time.Now().Add(-15 * time.Minute).UTC().Format(time.RFC3339)

	tests := []struct {
		name      string
		state     string
		claim     bool
		startedAt string
		wantCode  int
	}{
		{name: "fresh creating wakes normally", state: "creating", startedAt: freshStart, wantCode: 0},
		{name: "fresh start-pending wakes normally", state: "start-pending", startedAt: freshStart, wantCode: 0},
		{name: "stale creating rejects wake", state: "creating", startedAt: staleStart, wantCode: 1},
		{name: "stale start-pending rejects wake", state: "start-pending", startedAt: staleStart, wantCode: 1},
		// The window the sweep protects but a staleness-only gate would
		// reject: past staleCreatingStateTimeout (1m) yet still inside the
		// never-started lease (pendingCreateNeverStartedTimeout, 10m), with
		// no last_woke_at. The sweep skips this bead; the CLI must agree.
		{name: "leased never-started create wakes normally", state: "creating", claim: true, startedAt: leasedStart, wantCode: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			metadata := map[string]string{
				"template":                  "worker",
				"state":                     tt.state,
				"pending_create_started_at": tt.startedAt,
				"last_woke_at":              "",
			}
			if tt.claim {
				metadata["pending_create_claim"] = "true"
			}
			b, err := store.Create(beads.Bead{
				Type:     session.BeadType,
				Labels:   []string{session.LabelSession},
				Metadata: metadata,
			})
			if err != nil {
				t.Fatalf("store.Create(): %v", err)
			}

			withdrawCalled := false
			deps := sessionWakeDeps{
				store:        store,
				cityPath:     "/city",
				cityResolved: true,
				now:          time.Now,
				withdrawQueuedWaitNudges: func(string, []string) error {
					withdrawCalled = true
					return nil
				},
				cityUsesManagedReconciler: func(string) bool { return false },
			}

			var stdout, stderr bytes.Buffer
			code := doSessionWake(b.ID, &stdout, &stderr, false, deps)
			if code != tt.wantCode {
				t.Fatalf("doSessionWake() = %d, want %d; stderr=%s", code, tt.wantCode, stderr.String())
			}
			if !withdrawCalled {
				t.Fatalf("withdrawQueuedWaitNudges was not called (exit %d): WakeSession already canceled the waits, so their nudges are stranded", code)
			}
			if strings.Contains(stderr.String(), "no live runtime") {
				t.Fatalf("stderr = %q, message must state what was checked, not the old 'no live runtime' wording", stderr.String())
			}
			if tt.wantCode == 1 {
				want := `has been in state "` + tt.state + `" since`
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr = %q, want substring %q", stderr.String(), want)
				}
				updated, err := store.Get(b.ID)
				if err != nil {
					t.Fatalf("store.Get(%s): %v", b.ID, err)
				}
				if got := updated.Metadata["wake_request"]; got != "explicit" {
					t.Fatalf("wake_request = %q, want %q: the reject arm reports that wake cannot complete now, it does not roll the recorded wake back", got, "explicit")
				}
			}
		})
	}
}

// TestDoSessionWake_NoRunnableTemplateAgeGate pins the age-gate on the
// no-runnable-template CLI arm, the mirror of TestDoSessionWake_StuckInFlightAgeGate.
// When config has no agent matching the session's template, a session still
// healthily mid-create must be left alone: force-clearing its
// pending_create_claim/pending_create_started_at lease would yank the lease out
// from under a create a provider had just legitimately started. Only a create
// whose pending-create lease has expired AND which has sat past
// staleCreatingStateTimeout is healed to asleep — the same two-condition gate,
// in the same order, that the sweep applies in city_runtime.go. Either way the
// command succeeds — unlike the stuck-in-flight arm, there is no runnable
// template to report a failure against.
func TestDoSessionWake_NoRunnableTemplateAgeGate(t *testing.T) {
	freshStart := time.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339)
	leasedStart := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	staleStart := time.Now().Add(-15 * time.Minute).UTC().Format(time.RFC3339)

	tests := []struct {
		name      string
		state     string
		startedAt string
		wantState string
		wantHeal  bool
	}{
		{name: "fresh creating keeps its lease", state: "creating", startedAt: freshStart, wantState: "creating", wantHeal: false},
		{name: "fresh start-pending keeps its lease", state: "start-pending", startedAt: freshStart, wantState: "start-pending", wantHeal: false},
		// Mirror of the stuck-in-flight arm's leased case: stale by the
		// 1-minute bound, still leased by the 10-minute never-started bound.
		// The sweep protects this bead, so the mutating CLI arm must not
		// clear the lease out from under it.
		{name: "leased never-started create keeps its lease", state: "creating", startedAt: leasedStart, wantState: "creating", wantHeal: false},
		{name: "stale creating heals to asleep", state: "creating", startedAt: staleStart, wantState: "asleep", wantHeal: true},
		{name: "stale start-pending heals to asleep", state: "start-pending", startedAt: staleStart, wantState: "asleep", wantHeal: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			b, err := store.Create(beads.Bead{
				Type:   session.BeadType,
				Labels: []string{session.LabelSession},
				Metadata: map[string]string{
					"template":                  "worker",
					"state":                     tt.state,
					"pending_create_claim":      "true",
					"pending_create_started_at": tt.startedAt,
					"last_woke_at":              "",
				},
			})
			if err != nil {
				t.Fatalf("store.Create(): %v", err)
			}

			// An agent that deliberately does NOT match template "worker",
			// so sessionWakeHasRunnableTemplateInfo reports false. A nil cfg
			// would report true and route to the stuck-in-flight arm instead.
			cfg := &config.City{Agents: []config.Agent{{Name: "other"}}}
			if sessionWakeHasRunnableTemplateInfo(session.Info{Template: "worker"}, cfg) {
				t.Fatal("test setup: template \"worker\" must not be runnable under this config")
			}
			deps := sessionWakeDeps{store: store, cfg: cfg, cityPath: "/city", now: time.Now}

			// The wake is recorded (and a stale create healed), but no agent
			// runs the template: the shared will-not-start predicate says so
			// and the CLI exits 1, as the API answers 409.
			var stdout, stderr bytes.Buffer
			if code := doSessionWake(b.ID, &stdout, &stderr, false, deps); code != 1 || !strings.Contains(stderr.String(), "no configured agent runs its template") {
				t.Fatalf("doSessionWake() = %d, want 1 naming the missing template; stderr=%s", code, stderr.String())
			}

			updated, err := store.Get(b.ID)
			if err != nil {
				t.Fatalf("store.Get(%s): %v", b.ID, err)
			}
			if got := updated.Metadata["state"]; got != tt.wantState {
				t.Fatalf("state = %q, want %q", got, tt.wantState)
			}
			if tt.wantHeal {
				if got := updated.Metadata["pending_create_claim"]; got != "" {
					t.Fatalf("pending_create_claim = %q, want cleared", got)
				}
				if got := updated.Metadata["pending_create_started_at"]; got != "" {
					t.Fatalf("pending_create_started_at = %q, want cleared", got)
				}
				return
			}
			if got := updated.Metadata["pending_create_started_at"]; got != tt.startedAt {
				t.Fatalf("pending_create_started_at = %q, want %q (healthy in-flight create must keep its lease)", got, tt.startedAt)
			}
		})
	}
}

// TestDoSessionWake_SuspendedRigRejectsWake pins the fix for gastownhall/gascity#5785:
// waking a session whose owning rig is suspended must fail loudly with a
// rig-resume hint instead of printing the generic "wake requested" success
// line, since no reconciler will ever act on the wake. The non-suspended
// case is the regression guard -- the same session/agent/rig shape must
// still wake normally when the rig isn't suspended.
//
// Both legs of EffectiveRigSuspended are covered: the authored
// suspended_on_start default, and the runtime override `gc rig
// suspend`/`gc rig resume` writes to .gc/runtime/suspension-state.json,
// which must win over the authored default in either direction.
//
// The dirlessAgent rows run the same table for a rig-scoped agent with no
// dir (bare qualified name, rig-qualified template): the wake verdict
// resolves it the way the controller built the session, so a live rig wakes
// with wake_request=explicit recorded on the bead and a suspended rig
// still refuses with the rig-resume hint.
func TestDoSessionWake_SuspendedRigRejectsWake(t *testing.T) {
	suspendOverride, resumeOverride := true, false
	tests := []struct {
		name string
		// rigSuspended is the rig's authored suspended_on_start.
		rigSuspended bool
		// runtimeOverride, when non-nil, is seeded into the runtime
		// suspension state as an explicit `gc rig suspend`/`gc rig
		// resume` choice, which must beat rigSuspended.
		runtimeOverride *bool
		// dirlessAgent runs the case against a rig-scoped agent with no
		// dir instead of a dir-bound one.
		dirlessAgent     bool
		wantCode         int
		wantStderrSubstr string
	}{
		{
			name:             "suspended rig rejects wake",
			rigSuspended:     true,
			wantCode:         1,
			wantStderrSubstr: `rig "frontend" is suspended`,
		},
		{
			name:         "non-suspended rig wakes normally",
			rigSuspended: false,
			wantCode:     0,
		},
		{
			name:             "runtime suspend beats authored default",
			rigSuspended:     false,
			runtimeOverride:  &suspendOverride,
			wantCode:         1,
			wantStderrSubstr: `rig "frontend" is suspended`,
		},
		{
			name:            "runtime resume beats authored default",
			rigSuspended:    true,
			runtimeOverride: &resumeOverride,
			wantCode:        0,
		},
		{
			name:         "dirless rig-scoped agent wakes normally",
			rigSuspended: false,
			dirlessAgent: true,
			wantCode:     0,
		},
		{
			name:            "dirless rig-scoped agent, runtime resume beats authored default",
			rigSuspended:    true,
			runtimeOverride: &resumeOverride,
			dirlessAgent:    true,
			wantCode:        0,
		},
		{
			name:             "dirless rig-scoped agent on suspended rig rejects wake",
			rigSuspended:     true,
			dirlessAgent:     true,
			wantCode:         1,
			wantStderrSubstr: `rig "frontend" is suspended`,
		},
		{
			name:             "dirless rig-scoped agent, runtime suspend beats authored default",
			rigSuspended:     false,
			runtimeOverride:  &suspendOverride,
			dirlessAgent:     true,
			wantCode:         1,
			wantStderrSubstr: `rig "frontend" is suspended`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
			sessionBead, err := store.Create(beads.Bead{
				Title:  "rig-scoped wake session",
				Type:   session.BeadType,
				Labels: []string{session.LabelSession},
				Metadata: map[string]string{
					"session_name": "s-gc-frontend-worker",
					"template":     "frontend/worker",
					"state":        "suspended",
					"held_until":   future,
					"sleep_reason": "user-hold",
				},
			})
			if err != nil {
				t.Fatalf("store.Create(session bead): %v", err)
			}

			agent := config.Agent{Name: "worker", Dir: "frontend"}
			if tt.dirlessAgent {
				// Rig-scoped agent with no dir: its named session expands
				// with dir = rig, so the bead template is rig-qualified
				// while the agent's qualified name stays bare.
				agent = config.Agent{Name: "worker", Scope: "rig"}
			}
			cfg := &config.City{
				Agents: []config.Agent{agent},
				Rigs:   []config.Rig{{Name: "frontend", SuspendedOnStart: tt.rigSuspended}},
			}
			cityPath := "/city"
			if tt.runtimeOverride != nil {
				cityPath = t.TempDir()
				st := suspensionstate.State{}
				suspensionstate.SetRig(&st, "frontend", tt.runtimeOverride)
				if err := suspensionstate.Save(fsys.OSFS{}, cityPath, st); err != nil {
					t.Fatalf("suspensionstate.Save: %v", err)
				}
			}
			deps := sessionWakeDeps{
				store:        store,
				cfg:          cfg,
				cityPath:     cityPath,
				cityResolved: true,
				now:          time.Now,
				withdrawQueuedWaitNudges: func(string, []string) error {
					return nil
				},
				cityUsesManagedReconciler: func(string) bool {
					return false
				},
				pokeController: func(string, reconcilekey.Key) error {
					return nil
				},
			}

			var stdout, stderr bytes.Buffer
			code := doSessionWake(sessionBead.ID, &stdout, &stderr, false, deps)
			if code != tt.wantCode {
				t.Fatalf("doSessionWake() = %d, want %d; stdout=%s stderr=%s", code, tt.wantCode, stdout.String(), stderr.String())
			}
			if tt.wantStderrSubstr != "" {
				if got := stderr.String(); !strings.Contains(got, tt.wantStderrSubstr) {
					t.Fatalf("stderr = %q, want substring %q", got, tt.wantStderrSubstr)
				}
				if got := stderr.String(); !strings.Contains(got, "gc rig resume frontend") {
					t.Fatalf("stderr = %q, want rig-resume hint", got)
				}
				if got := stdout.String(); strings.Contains(got, "wake requested") {
					t.Fatalf("stdout = %q, must not report success for a dropped wake", got)
				}
				return
			}
			if got := stdout.String(); !strings.Contains(got, "wake requested") {
				t.Fatalf("stdout = %q, want wake requested", got)
			}
			updated, err := store.Get(sessionBead.ID)
			if err != nil {
				t.Fatalf("store.Get(%s): %v", sessionBead.ID, err)
			}
			if got := updated.Metadata["wake_request"]; got != "explicit" {
				t.Fatalf("wake_request = %q, want explicit", got)
			}
		})
	}
}

// This is the single real CLI/config/file-store/controller-socket composition
// proof for session wake. Lower-level wake behavior belongs in doSessionWake
// unit tests; managed-Dolt consistency has its own provider boundary owner.
func TestCmdSessionWake_PokesManagedControllerAndRequestsSuspendedStart(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-wake-")
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig(%q): %v", cityDir, err)
	}
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	// Session resolution and session-row writes go through the session-class
	// store, as the CLI's own callers do (cliSessionStore): the fixture now
	// matches the production path.
	store = cliSessionStore(store, cfg, cityDir)
	sessionID, err := resolveSessionIDMaterializingNamed(cityDir, cfg, store, "mayor", nil)
	if err != nil {
		t.Fatalf("resolveSessionIDMaterializingNamed(mayor): %v", err)
	}
	if err := store.SetMetadataBatch(sessionID, map[string]string{
		"state":        "suspended",
		"held_until":   time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"sleep_reason": "user-hold",
	}); err != nil {
		t.Fatalf("SetMetadataBatch(%s): %v", sessionID, err)
	}

	sockPath := filepath.Join(cityDir, ".gc", "controller.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	defer lis.Close() //nolint:errcheck

	commands := make(chan string, 2)
	errCh := make(chan error, 1)
	go func() {
		defer close(commands)
		for range 2 {
			conn, err := lis.Accept()
			if err != nil {
				errCh <- err
				return
			}
			buf := make([]byte, 64)
			n, err := conn.Read(buf)
			if err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			reply := "ok\n"
			if cmd == "ping\n" {
				reply = "123\n"
			}
			if _, err := conn.Write([]byte(reply)); err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			conn.Close() //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := cmdSessionWake([]string{"mayor"}, "", &stdout, &stderr, false); code != 0 {
		t.Fatalf("cmdSessionWake() = %d, want 0; stderr=%s", code, stderr.String())
	}

	gotCommands := make([]string, 0, 2)
	deadline := time.After(testutil.GoroutineRaceTimeout)
	for len(gotCommands) < 2 {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("controller socket: %v", err)
			}
		case cmd, ok := <-commands:
			if !ok {
				t.Fatalf("controller commands = %v, want ping plus poke", gotCommands)
			}
			gotCommands = append(gotCommands, cmd)
		case <-deadline:
			t.Fatalf("timed out waiting for controller commands, got %v", gotCommands)
		}
	}
	// The wake carries its session key (a key-aware controller acks it, so
	// no plain "poke" fallback follows).
	wantCommands := []string{"ping\n", keyedPokeCommand(reconcilekey.Session(sessionID)) + "\n"}
	for i, want := range wantCommands {
		if gotCommands[i] != want {
			t.Fatalf("controller command %d = %q, want %q", i, gotCommands[i], want)
		}
	}

	freshStore, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	updated, err := freshStore.Get(sessionID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", sessionID, err)
	}
	if got := updated.Metadata["state"]; got != "asleep" {
		t.Fatalf("state = %q, want asleep", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "" {
		t.Fatalf("pending_create_claim = %q, want empty", got)
	}
	if got := updated.Metadata["wake_request"]; got != "explicit" {
		t.Fatalf("wake_request = %q, want explicit", got)
	}
	if got := updated.Metadata["held_until"]; got != "" {
		t.Fatalf("held_until = %q, want empty", got)
	}
	if got := updated.Metadata["sleep_reason"]; got != "" {
		t.Fatalf("sleep_reason = %q, want empty", got)
	}
}

func TestCmdSessionWake_RejectsArchivedHistoricalSessionID(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	rootDir, err := os.MkdirTemp("", "gcw-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rootDir) })
	cityDir := filepath.Join(rootDir, "city")
	if err := os.MkdirAll(cityDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", cityDir, err)
	}
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig(%q): %v", cityDir, err)
	}
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	// Session resolution and session-row writes go through the session-class
	// store, as the CLI's own callers do (cliSessionStore): the fixture now
	// matches the production path.
	store = cliSessionStore(store, cfg, cityDir)
	sessionID, err := resolveSessionIDMaterializingNamed(cityDir, cfg, store, "mayor", nil)
	if err != nil {
		t.Fatalf("resolveSessionIDMaterializingNamed(mayor): %v", err)
	}
	if err := store.SetMetadataBatch(sessionID, map[string]string{
		"state":               "archived",
		"continuity_eligible": "false",
		"alias":               "",
		"session_name":        "",
	}); err != nil {
		t.Fatalf("SetMetadataBatch(%s): %v", sessionID, err)
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSessionWake([]string{sessionID}, "", &stdout, &stderr, false); code == 0 {
		t.Fatalf("cmdSessionWake() = %d, want rejection; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	// Pin the CLI wake-conflict artifact: the fused WakeSession returns a
	// WakeConflictError the CLI renders as "session <id> is <state>".
	if want := "gc session wake: session " + sessionID + " is archived"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr missing %q:\n%s", want, stderr.String())
	}
}

// TestCmdSessionWake_RefusesContinuityEligibleArchivedSessionID: a
// continuity-eligible archived row passes the wake's conflict check, but
// archived is a state the controller skips, so the wake is refused before it
// writes anything, naming the close that releases the row: the archive stamp,
// the continuity flag and the wake blockers stay as they were, and no wake is
// recorded. Kills a "wake requested" success for a row no reconciler ever
// starts, and a refusal that clears the row's archive stamp or blockers first.
func TestCmdSessionWake_RefusesContinuityEligibleArchivedSessionID(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	rootDir, err := os.MkdirTemp("", "gcw-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rootDir) })
	cityDir := filepath.Join(rootDir, "city")
	if err := os.MkdirAll(cityDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", cityDir, err)
	}
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig(%q): %v", cityDir, err)
	}
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	// Session resolution and session-row writes go through the session-class
	// store, as the CLI's own callers do (cliSessionStore): the fixture now
	// matches the production path.
	store = cliSessionStore(store, cfg, cityDir)
	sessionID, err := resolveSessionIDMaterializingNamed(cityDir, cfg, store, "mayor", nil)
	if err != nil {
		t.Fatalf("resolveSessionIDMaterializingNamed(mayor): %v", err)
	}
	if err := store.SetMetadataBatch(sessionID, map[string]string{
		"state":               "archived",
		"continuity_eligible": "true",
		"archived_at":         time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		"wake_attempts":       "3",
		"churn_count":         "2",
	}); err != nil {
		t.Fatalf("SetMetadataBatch(%s): %v", sessionID, err)
	}
	archived, err := store.Get(sessionID)
	if err != nil {
		t.Fatalf("Get(%s): %v", sessionID, err)
	}
	before := maps.Clone(archived.Metadata)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionWake([]string{sessionID}, "", &stdout, &stderr, false); code != 1 {
		t.Fatalf("cmdSessionWake() = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"gc session wake: session " + sessionID + " cannot be woken: ",
		`"archived"`,
		"gc session close " + sessionID,
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}

	updated, err := openCitySessionStoreForTest(t, cityDir).Get(sessionID)
	if err != nil {
		t.Fatalf("Get(%s): %v", sessionID, err)
	}
	if !maps.Equal(updated.Metadata, before) {
		t.Fatalf("metadata = %v, want it unchanged: %v", updated.Metadata, before)
	}
}

// TestDoSessionWake_RefusesUnknownStateRow: a wake of a row in a state the
// controller skips exits 1 naming the raw state and the close that releases
// it, before anything is written: the row is left exactly as it was, no op
// is recorded, no queued nudge is withdrawn and the controller is not poked.
// A wake of a row it manages, under the same op gate, records its op. Kills a
// wake that reports success for a row the reconciler never starts, and one
// that records the wake (or clears its blockers) before refusing it.
func TestDoSessionWake_RefusesUnknownStateRow(t *testing.T) {
	h := newCLIOpHarness(t, map[string]string{"GC_OPS_LIFECYCLE": "auto"})
	h.opStore = &beads.MemStore{IDPrefix: "gc", HonorExplicitIDs: true}
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{Title: "worker", Type: session.BeadType, Labels: []string{session.LabelSession}, Metadata: map[string]string{
		"template": "worker", "session_name": "worker-1", "state": "future-state", "wake_attempts": "3", "churn_count": "2",
	}})
	if err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(b.Metadata)
	withdrawn, pokes := 0, 0
	deps := sessionWakeDeps{
		store: store, cfg: &config.City{Agents: []config.Agent{{Name: "worker"}}}, cityPath: t.TempDir(), cityResolved: true, now: time.Now,
		withdrawQueuedWaitNudges:  func(string, []string) error { withdrawn++; return nil },
		cityUsesManagedReconciler: func(string) bool { return true },
		pokeController:            func(string, reconcilekey.Key) error { pokes++; return nil },
	}
	var stdout, stderr bytes.Buffer
	if code := doSessionWake(b.ID, &stdout, &stderr, false, deps); code != 1 {
		t.Fatalf("doSessionWake() = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"gc session wake: session " + b.ID + " cannot be woken: ",
		`"future-state"`,
		"gc session close " + b.ID,
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got.Metadata, before) {
		t.Fatalf("metadata = %v, want it unchanged: %v", got.Metadata, before)
	}
	if ops := cliOpRows(t, h.opStore); len(ops) != 0 || withdrawn != 0 || pokes != 0 {
		t.Fatalf("op rows = %+v, withdrawals = %d, pokes = %d; want none", ops, withdrawn, pokes)
	}

	managed, err := store.Create(beads.Bead{Title: "worker", Type: session.BeadType, Labels: []string{session.LabelSession}, Metadata: map[string]string{
		"template": "worker", "session_name": "worker-2", "state": "asleep",
	}})
	if err != nil {
		t.Fatal(err)
	}
	doSessionWake(managed.ID, &bytes.Buffer{}, &bytes.Buffer{}, false, deps)
	if ops := cliOpRows(t, h.opStore); len(ops) != 1 {
		t.Fatalf("op rows after a managed row's wake = %+v, want its op", ops)
	}
}

// TestDoSessionWake_JudgesThePostWakeRow: an explicit wake of a drained pool
// seat moves it to asleep, so the shared will-not-start predicate, reading
// the row after the wake, does not report it as a drained seat. Kills a
// predicate fed the pre-wake row.
func TestDoSessionWake_JudgesThePostWakeRow(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{Title: "worker", Type: session.BeadType, Labels: []string{session.LabelSession}, Metadata: map[string]string{
		"template": "worker", "session_name": "worker-1", "state": "drained", "pool_managed": "true", "session_origin": "ephemeral",
	}})
	if err != nil {
		t.Fatal(err)
	}
	deps := sessionWakeDeps{
		store: store, cfg: &config.City{Agents: []config.Agent{{Name: "worker"}}}, cityPath: t.TempDir(), cityResolved: true, now: time.Now,
		withdrawQueuedWaitNudges:  func(string, []string) error { return nil },
		cityUsesManagedReconciler: func(string) bool { return false },
		pokeController:            func(string, reconcilekey.Key) error { return nil },
	}
	var stdout, stderr bytes.Buffer
	if code := doSessionWake(b.ID, &stdout, &stderr, false, deps); code != 0 || strings.Contains(stderr.String(), "drained pool seat") {
		t.Fatalf("doSessionWake() = %d, stderr=%s; want the woken (asleep) seat not refused as drained", code, stderr.String())
	}
}

// On a city whose sessions live on their own binding, the CLI wake's
// will-not-start predicate reads assigned work from the work store: a claim
// there overrides the idle latch, as in the API (B4).
func TestDoSessionWakeReadsTheWorkStoreOnASplitCity(t *testing.T) {
	work, binding := beads.NewMemStore(), beads.NewMemStore()
	cityPath := t.TempDir()
	seedCLIStorageRoutes(t, cityPath, splitRoutes(binding))
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", SleepAfterIdle: "1m"}}}
	sp := runtime.NewFake()
	info := session.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"}
	seat, err := binding.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
		"template": "worker", "session_name": "worker", "state": "asleep", "sleep_reason": "idle",
		"sleep_policy_fingerprint": resolveSessionSleepPolicyInfo(info, cfg, sp).Fingerprint,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := work.Create(beads.Bead{Title: "task", Type: "task", Status: "in_progress", Assignee: seat.ID}); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := doSessionWake(seat.ID, &bytes.Buffer{}, &stderr, false, sessionWakeDeps{
		store: work, cfg: cfg, cityPath: cityPath, sp: sp, now: time.Now,
	}); code != 0 || strings.Contains(stderr.String(), "will not start") {
		t.Fatalf("doSessionWake = %d, stderr %q; want the work store's claim to override the latch", code, stderr.String())
	}
}

// TestDoSessionWake_OpenCircuitRefusesOnlyUnderLegacy: the CLI wake refuses a
// session whose respawn circuit is open only when the city's controller runs
// legacy, the one reconciler that reads the circuit; under v2 the open circuit
// is stale state. The mode is the running controller's latch. Kills the
// circuit refusal applied under v2.
func TestDoSessionWake_OpenCircuitRefusesOnlyUnderLegacy(t *testing.T) {
	original := controllerLatchedReconcilerMode
	t.Cleanup(func() { controllerLatchedReconcilerMode = original })
	for _, mode := range []reconcilerMode{reconcilerLegacy, reconcilerV2} {
		t.Run(mode.String(), func(t *testing.T) {
			controllerLatchedReconcilerMode = func(string, *config.City) (reconcilerMode, bool) { return mode, true }
			store := beads.NewMemStore()
			b, err := store.Create(beads.Bead{Title: "worker", Type: session.BeadType, Labels: []string{session.LabelSession}, Metadata: map[string]string{
				"template": "worker", "session_name": "worker", "state": "asleep",
				session.SessionCircuitStateMetadataKey: session.SessionCircuitStateOpen,
			}})
			if err != nil {
				t.Fatal(err)
			}
			deps := sessionWakeDeps{
				store: store, cfg: &config.City{Agents: []config.Agent{{Name: "worker"}}}, cityPath: t.TempDir(), cityResolved: true, now: time.Now,
				withdrawQueuedWaitNudges:  func(string, []string) error { return nil },
				cityUsesManagedReconciler: func(string) bool { return false },
				pokeController:            func(string, reconcilekey.Key) error { return nil },
			}
			var stderr bytes.Buffer
			code := doSessionWake(b.ID, &bytes.Buffer{}, &stderr, false, deps)
			refused := code != 0 && strings.Contains(stderr.String(), "circuit breaker is open")
			if refused != (mode == reconcilerLegacy) {
				t.Fatalf("doSessionWake = %d, stderr %q; want refused=%v under %s", code, stderr.String(), mode == reconcilerLegacy, mode)
			}
		})
	}
}

// TestCmdSessionWakeRegisteredCitySupervisorDownDefersNamedStart wakes a
// configured named session with no bead yet in a registered city whose
// supervisor is down, through cmdSessionWake's production wiring: the
// materialized row is left for the reconciler, and one warning says so.
func TestCmdSessionWakeRegisteredCitySupervisorDownDefersNamedStart(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionWake([]string{"mayor"}, "", &stdout, &stderr, false); code != 0 {
		t.Fatalf("cmdSessionWake(registered, supervisor down) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "wake requested") {
		t.Fatalf("stdout = %q, want it to report the wake requested", stdout.String())
	}
	b := onlySessionBead(t, cityDir)
	assertDeferredSessionBead(t, b)
	errText := stderr.String()
	if n := strings.Count(errText, "gc session wake: warning: poke failed:"); n != 1 {
		t.Fatalf("poke-failed warnings = %d, want 1; stderr=%s", n, errText)
	}
	if n := strings.Count(errText, "poke failed"); n != 1 {
		t.Fatalf("poke-failed lines of any command = %d, want 1; stderr=%s", n, errText)
	}
	if want := "rolled back if none has started it by " + neverStartedDeadlineForTest(t, b); !strings.Contains(errText, want) {
		t.Fatalf("stderr = %q, want it to state the limit for the row it created: %q", errText, want)
	}
}

// TestDoSessionWake_RefusedWakeWithFailedPokePromisesNoStart: a wake refused
// as one that cannot complete, in a city whose controller owns the start but
// does not answer the poke, reports only the failed poke. It does not say the
// session will start, nor state a rollback limit: nothing starts it.
func TestDoSessionWake_RefusedWakeWithFailedPokePromisesNoStart(t *testing.T) {
	staleStart := time.Now().Add(-15 * time.Minute).UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name       string
		meta       map[string]string
		cfg        *config.City
		wantRefuse string
	}{
		{
			name: "stale pending create",
			meta: map[string]string{
				"template":                  "worker",
				"state":                     string(session.StateStartPending),
				"pending_create_claim":      "true",
				"pending_create_started_at": staleStart,
			},
			wantRefuse: "cannot complete now",
		},
		{
			name: "suspended rig",
			meta: map[string]string{
				"session_name": "s-gc-frontend-worker",
				"template":     "frontend/worker",
				"state":        string(session.StateAsleep),
			},
			cfg: &config.City{
				Agents: []config.Agent{{Name: "worker", Dir: "frontend"}},
				Rigs:   []config.Rig{{Name: "frontend", SuspendedOnStart: true}},
			},
			wantRefuse: "it will not start",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			b, err := store.Create(beads.Bead{
				Type:     session.BeadType,
				Labels:   []string{session.LabelSession},
				Metadata: tc.meta,
			})
			if err != nil {
				t.Fatalf("store.Create(): %v", err)
			}
			deps := sessionWakeDeps{
				store:                     store,
				cfg:                       tc.cfg,
				cityPath:                  "/city",
				cityResolved:              true,
				now:                       time.Now,
				withdrawQueuedWaitNudges:  func(string, []string) error { return nil },
				cityUsesManagedReconciler: func(string) bool { return true },
				pokeController: func(string, reconcilekey.Key) error {
					return errors.New("dial failed")
				},
			}

			var stdout, stderr bytes.Buffer
			if code := doSessionWake(b.ID, &stdout, &stderr, false, deps); code != 1 {
				t.Fatalf("doSessionWake() = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			errText := stderr.String()
			for _, want := range []string{tc.wantRefuse, "gc session wake: warning: poke failed: dial failed\n"} {
				if !strings.Contains(errText, want) {
					t.Fatalf("stderr = %q, want it to contain %q", errText, want)
				}
			}
			for _, unwanted := range []string{"will start", "rolled back"} {
				if strings.Contains(errText, unwanted) {
					t.Fatalf("stderr = %q, want no %q for a refused wake", errText, unwanted)
				}
			}
		})
	}
}

// TestDoSessionWake_RefusedWakeOfAPendingSuspendPromisesNoRunningRuntime: a
// wake that cancels a managed suspend whose drain is still pending, and is
// then refused as one that will not start (a suspended rig), says it canceled
// the suspend and does not say the runtime keeps running: under that gate
// the controller stops it.
func TestDoSessionWake_RefusedWakeOfAPendingSuspendPromisesNoRunningRuntime(t *testing.T) {
	const name = "s-gc-frontend-worker"
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": name,
			"template":     "frontend/worker",
			"state":        string(session.StateSuspended),
		},
	})
	if err != nil {
		t.Fatalf("store.Create(): %v", err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
		t.Fatalf("sp.Start(): %v", err)
	}
	deps := sessionWakeDeps{
		store: store,
		cfg: &config.City{
			Agents: []config.Agent{{Name: "worker", Dir: "frontend"}},
			Rigs:   []config.Rig{{Name: "frontend", SuspendedOnStart: true}},
		},
		cityPath:                  "/city",
		cityResolved:              true,
		now:                       time.Now,
		withdrawQueuedWaitNudges:  func(string, []string) error { return nil },
		cityUsesManagedReconciler: func(string) bool { return true },
		pokeController:            func(string, reconcilekey.Key) error { return nil },
		sp:                        sp,
	}

	var stdout, stderr bytes.Buffer
	if code := doSessionWake(b.ID, &stdout, &stderr, false, deps); code != 1 {
		t.Fatalf("doSessionWake() = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	errText := stderr.String()
	for _, want := range []string{"it will not start", "this wake canceled the pending suspend\n"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	}
	if strings.Contains(errText, "keeps running") {
		t.Fatalf("stderr = %q, want no promise that the runtime keeps running for a refused wake", errText)
	}
}

// TestDoSessionWake_AcceptedWakeStatesRollbackDeadline: an accepted wake of
// a pending create whose poke failed states the reconciler's rollback
// deadline, counted from the row's pending-create anchor rather than from the
// wake.
func TestDoSessionWake_AcceptedWakeStatesRollbackDeadline(t *testing.T) {
	started := time.Now().Add(-5 * time.Second).UTC().Truncate(time.Second)
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"template":                  "worker",
			"state":                     string(session.StateStartPending),
			"pending_create_claim":      "true",
			"pending_create_started_at": started.Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("store.Create(): %v", err)
	}
	deps := sessionWakeDeps{
		store:                     store,
		cityPath:                  "/city",
		cityResolved:              true,
		now:                       time.Now,
		withdrawQueuedWaitNudges:  func(string, []string) error { return nil },
		cityUsesManagedReconciler: func(string) bool { return true },
		pokeController: func(string, reconcilekey.Key) error {
			return errors.New("dial failed")
		},
	}

	var stdout, stderr bytes.Buffer
	if code := doSessionWake(b.ID, &stdout, &stderr, false, deps); code != 0 {
		t.Fatalf("doSessionWake() = %d, want 0; stderr=%s", code, stderr.String())
	}
	want := "session " + b.ID + " will start when the city's controller next reconciles, and is rolled back if none has started it by " + started.Add(pendingCreateNeverStartedTimeout).Format(time.RFC3339)
	if got := stderr.String(); !strings.Contains(got, want) {
		t.Fatalf("stderr = %q, want it to contain %q", got, want)
	}
}

// A wake recorded on an expired create only protects a named session that
// still exists in config (or whose config could not be read).
func TestDoSessionWake_ExpiredNamedCreate(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		configured, unavailable, queued bool
		want                            int
	}{
		{name: "removed", want: 1},
		{name: "configured", configured: true, want: 0},
		{name: "config unavailable", unavailable: true, want: 0},
		{name: "removed with queued wake", queued: true, want: 1},
		{name: "configured with queued wake", configured: true, queued: true, want: 0},
		{name: "config unavailable with queued wake", unavailable: true, queued: true, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			b, err := store.Create(beads.Bead{Type: session.BeadType, Labels: []string{session.LabelSession}, Metadata: map[string]string{
				"template": "chat", "state": "creating", "session_name": "chat", "configured_named_session": "true", "configured_named_identity": "chat", "configured_named_mode": "on_demand", "pending_create_claim": "true", "pending_create_started_at": time.Now().Add(-15 * time.Minute).UTC().Format(time.RFC3339),
			}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.queued {
				if err := store.SetMetadataBatch(b.ID, map[string]string{"wake_request": "explicit", "wake_requested_at": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)}); err != nil {
					t.Fatal(err)
				}
			}
			cfg := chatCity("on_demand")
			if !tc.configured {
				cfg.NamedSessions = nil
			}
			if tc.unavailable {
				cfg = nil
			}
			var out, stderr bytes.Buffer
			code := doSessionWake(b.ID, &out, &stderr, false, sessionWakeDeps{store: store, cfg: cfg, cityPath: t.TempDir(), now: time.Now})
			if code != tc.want {
				t.Fatalf("wake = %d, want %d; stdout=%s stderr=%s", code, tc.want, &out, &stderr)
			}
		})
	}
}
