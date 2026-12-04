package session

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
)

// postponeRefusal is the typed error a start's launch command returns when it
// exits 81: this session's own declared wait, never endpoint capacity.
func postponeRefusal(sessName string) error {
	return &runtime.StartPostponedError{
		ExitCode: runtime.ExitCodeStartPostponed,
		Err:      fmt.Errorf("%w: session %q; last pane output:\nwaiting for the trust grant", runtime.ErrSessionDiedDuringStartup, sessName),
	}
}

// assertPostponementKeptConversation fails unless a postponed resume launched
// once, left the resume metadata exactly as it was, released its ACP route,
// and reported the typed postponement.
func assertPostponementKeptConversation(t *testing.T, err error, sp *routeRecordingFake, store beads.Store, id, sessName string) {
	t.Helper()
	if !runtime.IsStartPostponed(err) {
		t.Fatalf("error = %v, want the typed start postponement", err)
	}
	if got := startCallCount(sp); got != 1 {
		t.Fatalf("Start called %d times, want 1: a postponed start must not get a fresh-start relaunch", got)
	}
	b, getErr := store.Get(id)
	if getErr != nil {
		t.Fatalf("Get bead: %v", getErr)
	}
	if got := b.Metadata["session_key"]; got != capacityTestSessionKey {
		t.Errorf("session_key = %q, want %q kept (a postponement is not a stale key)", got, capacityTestSessionKey)
	}
	if got := b.Metadata["started_config_hash"]; got != capacityTestConfigHash {
		t.Errorf("started_config_hash = %q, want %q kept", got, capacityTestConfigHash)
	}
	if got := b.Metadata["continuation_reset_pending"]; got != "" {
		t.Errorf("continuation_reset_pending = %q, want unset (no conversation reset)", got)
	}
	if got := b.Metadata[PrimedAtMetadataKey]; got != capacityTestPrimedAt {
		t.Errorf("%s = %q, want %q kept (priming markers share the resume identity)", PrimedAtMetadataKey, got, capacityTestPrimedAt)
	}
	if !slices.Contains(sp.unrouted, sessName) {
		t.Errorf("unrouted = %v, want the ACP route for %q released", sp.unrouted, sessName)
	}
}

// The reconciler's start bridge (StartRuntimeOnly) must not treat a start its
// own launch command postponed as a stale resume key: that relaunched inside
// the declared wait and threw away the conversation handle.
func TestEnsureRunningRuntimeOnly_PostponementSkipsFreshRetryAndKeepsKey(t *testing.T) {
	mgr, sp, store, id, sessName := seedResumableACPSession(t, postponeRefusal)

	err := startRuntimeOnly(t, mgr, id, capacityTestResumeCmd, runtime.Config{WorkDir: "/tmp"})

	assertPostponementKeptConversation(t, err, sp, store, id, sessName)
}

// The same rule holds on the manager's own bring-up path (Start/Send).
func TestEnsureRunning_PostponementSkipsFreshRetryAndKeepsKey(t *testing.T) {
	mgr, sp, store, id, sessName := seedResumableACPSession(t, postponeRefusal)

	err := mgr.Start(context.Background(), testActor(mgr, ActorOperator), id, capacityTestResumeCmd, runtime.Config{WorkDir: "/tmp"})

	assertPostponementKeptConversation(t, err, sp, store, id, sessName)
}
