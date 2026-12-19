package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// finalizerProbe is a SessionSpec whose FinalizeStartEnv counts its calls,
// adds SCOPE=projected and fails with failWith when that is set.
type finalizerProbe struct {
	calls    int
	failWith error
}

func (p *finalizerProbe) spec(t *testing.T) SessionSpec {
	return SessionSpec{
		Profile:  ProfileClaudeTmuxCLI,
		Template: "probe",
		Title:    "Probe",
		Command:  "claude",
		WorkDir:  t.TempDir(),
		Provider: "claude",
		Env:      map[string]string{"BASE": "kept"},
		FinalizeStartEnv: func(env map[string]string) (map[string]string, error) {
			p.calls++
			if p.failWith != nil {
				return nil, p.failWith
			}
			env["SCOPE"] = "projected"
			return env, nil
		},
	}
}

// TestSessionHandleFinalizesStartEnvOnlyForStarts pins the boundary of
// SessionSpec.FinalizeStartEnv: every handle operation that can start or
// resume the runtime calls it exactly once, and operations that only build,
// read or reach a live runtime never call it. A path that went back to the
// unfinalized hints would launch without the session's storage scope.
func TestSessionHandleFinalizesStartEnvOnlyForStarts(t *testing.T) {
	type op func(t *testing.T, h *SessionHandle) error
	nudge := func(delivery NudgeDelivery, wake NudgeWakePolicy) op {
		return func(t *testing.T, h *SessionHandle) error {
			_, err := h.Nudge(context.Background(), handleActor(t, h, sessionpkg.ActorAgent),
				NudgeRequest{Text: "status?", Delivery: delivery, Wake: wake})
			return err
		}
	}
	cases := []struct {
		name string
		// fresh runs the operation on a handle that has not been started;
		// otherwise the handle is started first and the count reset.
		fresh bool
		run   op
		want  int
	}{
		{name: "Start", fresh: true, want: 1, run: func(t *testing.T, h *SessionHandle) error {
			return h.Start(context.Background(), handleActor(t, h, sessionpkg.ActorAgent))
		}},
		{name: "StartResolved without a command", fresh: true, want: 1, run: func(t *testing.T, h *SessionHandle) error {
			return startResolved(t, h, "claude", runtime.Config{})
		}},
		{name: "StartResolved with caller hints", fresh: true, want: 0, run: func(t *testing.T, h *SessionHandle) error {
			return startResolved(t, h, "claude", runtime.Config{Command: "claude", WorkDir: t.TempDir()})
		}},
		{name: "Attach", want: 1, run: func(t *testing.T, h *SessionHandle) error {
			return h.Attach(context.Background(), handleActor(t, h, sessionpkg.ActorOperator))
		}},
		{name: "Message", want: 1, run: func(t *testing.T, h *SessionHandle) error {
			_, err := h.Message(context.Background(), handleActor(t, h, sessionpkg.ActorAgent), MessageRequest{Text: "hello"})
			return err
		}},
		{name: "Nudge default waking", want: 1, run: nudge(NudgeDeliveryDefault, NudgeWakeIfNeeded)},
		{name: "Nudge immediate waking", want: 1, run: nudge(NudgeDeliveryImmediate, NudgeWakeIfNeeded)},
		{name: "Nudge wait-idle waking", want: 1, run: nudge(NudgeDeliveryWaitIdle, NudgeWakeIfNeeded)},
		{name: "Interrupt restarting on failure", want: 1, run: func(t *testing.T, h *SessionHandle) error {
			_, err := h.InterruptAs(context.Background(), handleActor(t, h, sessionpkg.ActorController),
				InterruptRequest{OnFailure: InterruptOnFailureRestart})
			return err
		}},
		{name: "Peek", want: 0, run: func(_ *testing.T, h *SessionHandle) error {
			_, err := h.Peek(context.Background(), 10)
			return err
		}},
		{name: "State", want: 0, run: func(_ *testing.T, h *SessionHandle) error {
			_, err := h.State(context.Background())
			return err
		}},
		{name: "Kill", want: 0, run: func(t *testing.T, h *SessionHandle) error {
			return h.Kill(context.Background(), handleActor(t, h, sessionpkg.ActorOperator))
		}},
		{name: "Nudge default live-only", want: 0, run: nudge(NudgeDeliveryDefault, NudgeWakeLiveOnly)},
		{name: "Nudge immediate live-only", want: 0, run: nudge(NudgeDeliveryImmediate, NudgeWakeLiveOnly)},
		{name: "Nudge wait-idle live-only", want: 0, run: nudge(NudgeDeliveryWaitIdle, NudgeWakeLiveOnly)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := &finalizerProbe{}
			handle, _, _, _ := newTestSessionHandle(t, probe.spec(t))
			if !tc.fresh {
				if err := handle.Start(context.Background(), handleActor(t, handle, sessionpkg.ActorAgent)); err != nil {
					t.Fatalf("Start: %v", err)
				}
				probe.calls = 0
			}
			if err := tc.run(t, handle); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if probe.calls != tc.want {
				t.Errorf("finalizer calls for %s = %d, want %d", tc.name, probe.calls, tc.want)
			}
		})
	}
}

// TestSessionHandleStartLaunchesFinalizedEnv checks that the environment
// FinalizeStartEnv returns is what Provider.Start launches with, over the
// handle's own, and that its error stops a start before the provider
// launches anything.
func TestSessionHandleStartLaunchesFinalizedEnv(t *testing.T) {
	probe := &finalizerProbe{}
	handle, _, sp, _ := newTestSessionHandle(t, probe.spec(t))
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

	probe.failWith = errors.New("scope projection unavailable")
	starts := countFinalizerTestCalls(sp.SnapshotCalls(), "Start")
	if err := handle.Start(ctx, actor); !errors.Is(err, probe.failWith) {
		t.Fatalf("Start with a failing finalizer = %v, want %v", err, probe.failWith)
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
