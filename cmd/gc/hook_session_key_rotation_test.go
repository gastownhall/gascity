package main

import (
	"bytes"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

const (
	rotateOldKey   = "1314db65-0000-4000-8000-000000000000"
	rotateNewKey   = "2a7799d0-1111-4222-8333-444444444444"
	rotateInstance = "tok-live-1"
)

// rotateKeyFixture is a city with one session bead whose session_key is the
// pre-/clear conversation, running as the incarnation rotateInstance.
func rotateKeyFixture(t *testing.T) (cityDir, id string) {
	t.Helper()
	cityDir, store := primeCaptureTestStore(t)
	b, err := store.Create(beads.Bead{
		Title: "session",
		Type:  "session",
		Metadata: map[string]string{
			"provider_kind":  "claude",
			"session_key":    rotateOldKey,
			"instance_token": rotateInstance,
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	t.Setenv("GC_SESSION_ID", b.ID)
	t.Setenv("GC_INSTANCE_TOKEN", rotateInstance)
	t.Setenv(hookRotateKeyEnv, "1")
	return cityDir, b.ID
}

// After /clear the provider runs a new conversation; the next prompt hook
// carries its id, and the session's resume key follows it.
func TestReconcileHookSessionKeyFollowsTheLiveConversation(t *testing.T) {
	cityDir, id := rotateKeyFixture(t)
	var stderr bytes.Buffer
	reconcileHookSessionKey(hookStdinInput{SessionID: rotateNewKey}, &stderr)
	if got := reloadSessionKey(t, cityDir, id); got != rotateNewKey {
		t.Fatalf("session_key = %q, want the live conversation %q (stderr=%q)", got, rotateNewKey, stderr.String())
	}
}

func TestReconcileHookSessionKeyLeavesTheKeyAlone(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T)
		input hookStdinInput
	}{
		{name: "hook command does not opt in", setup: func(t *testing.T) { t.Setenv(hookRotateKeyEnv, "") }, input: hookStdinInput{SessionID: rotateNewKey}},
		{name: "another incarnation's hook", setup: func(t *testing.T) { t.Setenv("GC_INSTANCE_TOKEN", "tok-stale-0") }, input: hookStdinInput{SessionID: rotateNewKey}},
		{name: "no instance token", setup: func(t *testing.T) { t.Setenv("GC_INSTANCE_TOKEN", "") }, input: hookStdinInput{SessionID: rotateNewKey}},
		{name: "payload without a session id", input: hookStdinInput{}},
		{name: "payload id with a path separator", input: hookStdinInput{SessionID: "../" + rotateNewKey}},
		{name: "payload id equal to the gc session id", setup: nil, input: hookStdinInput{SessionID: "__GC_SESSION_ID__"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, id := rotateKeyFixture(t)
			if tc.setup != nil {
				tc.setup(t)
			}
			input := tc.input
			if input.SessionID == "__GC_SESSION_ID__" {
				input.SessionID = id
			}
			reconcileHookSessionKey(input, &bytes.Buffer{})
			if got := reloadSessionKey(t, cityDir, id); got != rotateOldKey {
				t.Fatalf("session_key = %q, want it unchanged at %q", got, rotateOldKey)
			}
		})
	}
}

// A payload naming the conversation the key already holds writes nothing.
func TestReconcileHookSessionKeySameKeyIsANoOp(t *testing.T) {
	cityDir, id := rotateKeyFixture(t)
	var stderr bytes.Buffer
	reconcileHookSessionKey(hookStdinInput{SessionID: rotateOldKey}, &stderr)
	if got := reloadSessionKey(t, cityDir, id); got != rotateOldKey {
		t.Fatalf("session_key = %q, want %q", got, rotateOldKey)
	}
	if stderr.Len() != 0 {
		t.Fatalf("a no-op reconcile wrote %q to the provider's input box", stderr.String())
	}
}

// The prompt hook's raw payload reaches the reconcile, which decodes it only
// when the hook opted in.
func TestReconcileHookSessionKeyFromPayload(t *testing.T) {
	cityDir, id := rotateKeyFixture(t)
	reconcileHookSessionKeyFromPayload([]byte(`{"session_id":"`+rotateNewKey+`","transcript_path":"/x/`+rotateNewKey+`.jsonl","hook_event_name":"UserPromptSubmit"}`), &bytes.Buffer{})
	if got := reloadSessionKey(t, cityDir, id); got != rotateNewKey {
		t.Fatalf("session_key = %q, want %q", got, rotateNewKey)
	}
	t.Setenv(hookRotateKeyEnv, "")
	reconcileHookSessionKeyFromPayload([]byte(`{"session_id":"`+rotateOldKey+`"}`), &bytes.Buffer{})
	if got := reloadSessionKey(t, cityDir, id); got != rotateNewKey {
		t.Fatalf("session_key = %q after a payload from a hook that did not opt in, want %q", got, rotateNewKey)
	}
	reconcileHookSessionKeyFromPayload([]byte(`not json`), &bytes.Buffer{})
}
