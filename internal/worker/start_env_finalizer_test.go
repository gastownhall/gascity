package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// TestSessionHandleFinalizesStartEnvOnlyForStarts pins the boundary of
// SessionSpec.FinalizeStartEnv: the environment it completes reaches
// Provider.Start, observing a handle and a live-only nudge never call it, and
// its error stops a start before the provider launches anything.
func TestSessionHandleFinalizesStartEnvOnlyForStarts(t *testing.T) {
	calls := 0
	var failWith error
	handle, _, sp, _ := newTestSessionHandle(t, SessionSpec{
		Profile:  ProfileClaudeTmuxCLI,
		Template: "probe",
		Title:    "Probe",
		Command:  "claude",
		WorkDir:  t.TempDir(),
		Provider: "claude",
		Env:      map[string]string{"BASE": "kept"},
		FinalizeStartEnv: func(env map[string]string) (map[string]string, error) {
			calls++
			if failWith != nil {
				return nil, failWith
			}
			env["SCOPE"] = "projected"
			return env, nil
		},
	})
	ctx := context.Background()
	actor := handleActor(t, handle, sessionpkg.ActorAgent)

	if err := handle.Start(ctx, actor); err != nil {
		t.Fatalf("Start: %v", err)
	}
	start := lastCall(sp.SnapshotCalls(), "Start")
	if start == nil {
		t.Fatal("Provider.Start was not called")
	}
	if start.Config.Env["SCOPE"] != "projected" || start.Config.Env["BASE"] != "kept" {
		t.Errorf("Provider.Start env SCOPE=%q BASE=%q, want the finalized environment over the handle's", start.Config.Env["SCOPE"], start.Config.Env["BASE"])
	}
	if calls != 1 {
		t.Fatalf("finalizer calls after Start = %d, want 1", calls)
	}

	calls = 0
	if _, err := handle.State(ctx); err != nil {
		t.Fatalf("State: %v", err)
	}
	if _, err := handle.Nudge(ctx, actor, NudgeRequest{Text: "status?", Wake: NudgeWakeLiveOnly}); err != nil {
		t.Fatalf("live-only Nudge: %v", err)
	}
	if calls != 0 {
		t.Errorf("finalizer calls for State and a live-only nudge = %d, want 0", calls)
	}

	failWith = errors.New("scope projection unavailable")
	starts := countFinalizerTestCalls(sp.SnapshotCalls(), "Start")
	if err := handle.Start(ctx, actor); !errors.Is(err, failWith) {
		t.Fatalf("Start with a failing finalizer = %v, want %v", err, failWith)
	}
	if got := countFinalizerTestCalls(sp.SnapshotCalls(), "Start"); got != starts {
		t.Errorf("Provider.Start calls = %d after a failed finalizer, want %d", got, starts)
	}
}

func countFinalizerTestCalls(calls []runtime.Call, method string) int {
	n := 0
	for _, call := range calls {
		if call.Method == method {
			n++
		}
	}
	return n
}
