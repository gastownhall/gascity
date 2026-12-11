package session

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
)

// retainedCreateIdentityProvider models startup sidecars that remain readable
// after Start fails. A running-looking runtime and its identity are observations,
// not proof that the provider completed its startup handshake.
type retainedCreateIdentityProvider struct {
	*runtime.Fake
	startErr        error
	identityKey     string
	foreignIdentity bool
}

func (p *retainedCreateIdentityProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	identity := cfg.Env[p.identityKey]
	if identity == "" {
		return fmt.Errorf("test startup missing %s", p.identityKey)
	}
	if p.foreignIdentity {
		identity = "foreign-" + identity
	}
	if err := p.SetMeta(name, p.identityKey, identity); err != nil {
		return err
	}
	return p.startErr
}

type createRollbackCloseErrorStore struct {
	*beads.MemStore
	closeErr error
}

func (s *createRollbackCloseErrorStore) Close(string) error { return s.closeErr }

func retainedIdentityCreateOptions() CreateOptions {
	return CreateOptions{
		ExplicitName: "sky",
		Template:     "helper",
		Title:        "unconfirmed startup",
		Command:      "claude",
		WorkDir:      "/tmp",
		Provider:     "claude",
		ExtraMeta:    map[string]string{"session_origin": "manual"},
	}
}

// createdAttempt reads the actual row launched by this provider, including after
// failure clears its explicit name. It also detects caller attempts to restart,
// stop, or reap the provider-owned runtime to convert uncertainty into success.
func createdAttempt(t *testing.T, store *beads.MemStore, sp *retainedCreateIdentityProvider) beads.Bead {
	t.Helper()
	var start runtime.Call
	starts := 0
	for _, call := range sp.SnapshotCalls() {
		switch call.Method {
		case "Start":
			starts++
			start = call
		case "Stop", "Relaunch", "TerminateRuntime", "RemoveMeta":
			t.Errorf("CreateSession issued unexpected %s for %q", call.Method, call.Name)
		}
	}
	if starts != 1 {
		t.Fatalf("Start calls = %d, want exactly one attempt", starts)
	}
	id, token := start.Config.Env["GC_SESSION_ID"], start.Config.Env["GC_INSTANCE_TOKEN"]
	if id == "" || token == "" {
		t.Fatalf("Start identity = (%q, %q), want session ID and instance token", id, token)
	}
	row, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get attempted row %q: %v", id, err)
	}
	if row.Metadata["instance_token"] != token {
		t.Errorf("attempt token = %q, want launched token %q", row.Metadata["instance_token"], token)
	}
	if !sp.IsRunning(start.Name) {
		t.Error("caller changed the provider-owned running-looking runtime")
	}
	wantIdentity := start.Config.Env[sp.identityKey]
	if sp.foreignIdentity {
		wantIdentity = "foreign-" + wantIdentity
	}
	if got, err := sp.GetMeta(start.Name, sp.identityKey); err != nil || got != wantIdentity {
		t.Errorf("retained %s = %q, %v; want %q, nil", sp.identityKey, got, err, wantIdentity)
	}
	return row
}

func assertCreateNotConfirmed(t *testing.T, row beads.Bead) {
	t.Helper()
	// state=active is provisional at row creation. These fields distinguish a
	// completed ConfirmStartedPatch from a row that never completed its start.
	for _, key := range []string{"creation_complete_at", "awake_started_at"} {
		if got := row.Metadata[key]; got != "" {
			t.Errorf("failed attempt %s persisted %s=%q", row.ID, key, got)
		}
	}
	if row.Metadata["state_reason"] == "creation_complete" {
		t.Errorf("failed attempt %s was confirmed creation_complete", row.ID)
	}
}

func TestCreateSession_UnconfirmedDeathIsNotLateSuccess(t *testing.T) {
	for _, tc := range []struct {
		name        string
		identityKey string
		startErr    error
	}{
		{"session_id_bare", "GC_SESSION_ID", runtime.ErrProcessNotConfirmedDead},
		{"session_id_wrapped", "GC_SESSION_ID", fmt.Errorf("reap timeout: %w", runtime.ErrProcessNotConfirmedDead)},
		{"token_fallback_bare", "GC_INSTANCE_TOKEN", runtime.ErrProcessNotConfirmedDead},
		{"token_fallback_wrapped", "GC_INSTANCE_TOKEN", fmt.Errorf("reap timeout: %w", runtime.ErrProcessNotConfirmedDead)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			sp := &retainedCreateIdentityProvider{
				Fake: runtime.NewFake(), startErr: tc.startErr, identityKey: tc.identityKey,
			}
			mgr := newTestManager(t, store, sp)

			info, err := mgr.CreateSession(context.Background(), retainedIdentityCreateOptions())
			if !errors.Is(err, runtime.ErrProcessNotConfirmedDead) {
				t.Errorf("CreateSession error = %v, want ErrProcessNotConfirmedDead", err)
			}
			if info.ID != "" {
				t.Errorf("CreateSession returned successful Info for failed start: %+v", info)
			}
			row := createdAttempt(t, store, sp)
			assertCreateNotConfirmed(t, row)
			view := ProjectLifecycle(LifecycleInputFromMetadata(row.Status, row.Metadata))
			if view.BaseState != BaseStateClosed {
				t.Errorf("failed attempt projects %s, want closed after rollback", view.BaseState)
			}
		})
	}
}

func TestCreateSession_UnconfirmedDeathPreservesCauseWhenRollbackFails(t *testing.T) {
	closeErr := errors.New("session ledger close unavailable")
	store := &createRollbackCloseErrorStore{MemStore: beads.NewMemStore(), closeErr: closeErr}
	sp := &retainedCreateIdentityProvider{
		Fake:        runtime.NewFake(),
		startErr:    fmt.Errorf("reap timeout: %w", runtime.ErrProcessNotConfirmedDead),
		identityKey: "GC_SESSION_ID",
	}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), retainedIdentityCreateOptions())
	if !errors.Is(err, runtime.ErrProcessNotConfirmedDead) || !errors.Is(err, closeErr) {
		t.Errorf("CreateSession error = %v, want both unconfirmed death and rollback close error", err)
	}
	if info.ID != "" {
		t.Errorf("CreateSession returned successful Info for failed start: %+v", info)
	}
	row := createdAttempt(t, store.MemStore, sp)
	assertCreateNotConfirmed(t, row)
}

func TestCreateSession_RetainedIdentityStartControls(t *testing.T) {
	for _, tc := range []struct {
		name            string
		identityKey     string
		startErr        error
		foreignIdentity bool
	}{
		{name: "ordinary_success", identityKey: "GC_SESSION_ID"},
		{name: "late_success_session_id", identityKey: "GC_SESSION_ID", startErr: context.DeadlineExceeded},
		{name: "late_success_token_fallback", identityKey: "GC_INSTANCE_TOKEN", startErr: context.DeadlineExceeded},
		{name: "foreign_session_id", identityKey: "GC_SESSION_ID", startErr: context.DeadlineExceeded, foreignIdentity: true},
		{name: "foreign_token", identityKey: "GC_INSTANCE_TOKEN", startErr: context.DeadlineExceeded, foreignIdentity: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			sp := &retainedCreateIdentityProvider{
				Fake: runtime.NewFake(), startErr: tc.startErr, identityKey: tc.identityKey, foreignIdentity: tc.foreignIdentity,
			}
			mgr := newTestManager(t, store, sp)

			info, err := mgr.CreateSession(context.Background(), retainedIdentityCreateOptions())
			row := createdAttempt(t, store, sp)
			view := ProjectLifecycle(LifecycleInputFromMetadata(row.Status, row.Metadata))
			if tc.foreignIdentity {
				if !errors.Is(err, tc.startErr) || info.ID != "" {
					t.Errorf("CreateSession = (%+v, %v), want no Info and original start error", info, err)
				}
				assertCreateNotConfirmed(t, row)
				if view.BaseState != BaseStateClosed {
					t.Errorf("nonmatching start projects %s, want closed", view.BaseState)
				}
				return
			}
			if err != nil || info.ID != row.ID || info.SessionName != "sky" {
				t.Errorf("CreateSession = (%+v, %v), want successful Info for %s", info, err, row.ID)
			}
			if view.BaseState != BaseStateActive || row.Metadata["state_reason"] != "creation_complete" {
				t.Errorf("successful start not confirmed: view=%s metadata=%v", view.BaseState, row.Metadata)
			}
			for _, key := range []string{"creation_complete_at", "awake_started_at"} {
				if row.Metadata[key] == "" {
					t.Errorf("successful start missing %s", key)
				}
			}
		})
	}
}
