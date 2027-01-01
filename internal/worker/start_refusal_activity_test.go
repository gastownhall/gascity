package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// refusalActivityProvider separates healthy liveness from an unreadable clock.
// A probe may return a positive bit with an error; the error still holds input.
type refusalActivityProvider struct {
	*runtime.Fake
	livenessErr error
	activityErr error
}

func (p *refusalActivityProvider) ObserveLivenessWithError(name string, names []string) (runtime.Liveness, error) {
	return runtime.ObserveLiveness(p.Fake, name, names), p.livenessErr
}

func (p *refusalActivityProvider) GetLastActivity(name string) (time.Time, error) {
	if p.activityErr != nil {
		return time.Time{}, p.activityErr
	}
	return p.Fake.GetLastActivity(name)
}

func refusedActivityHandle(t *testing.T) (*SessionHandle, *beads.MemStore, *refusalActivityProvider, sessionpkg.Info, error) {
	t.Helper()
	h, store, fake, mgr := newTestSessionHandle(t, SessionSpec{
		Template: "probe", Command: "claude", Provider: "claude", WorkDir: t.TempDir(),
	})
	if err := h.Start(context.Background(), handleActor(t, h, sessionpkg.ActorOperator)); err != nil {
		t.Fatal(err)
	}
	info, err := mgr.Get(h.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	p := &refusalActivityProvider{Fake: fake, activityErr: fmt.Errorf("activity clock unreadable: %w", runtime.ErrRuntimeUnavailable)}
	h.manager = sessionpkg.NewManagerWithOptions(beadstest.Sessions(store), p, sessionpkg.WithCityPath(h.session.WorkDir))
	refusal := errors.New("permission settings prohibit starting this session")
	h.session.StartRefusal = refusal
	fake.Calls = nil
	return h, store, p, info, refusal
}

func callRefusedActivityInput(t *testing.T, h *SessionHandle, operation string) error {
	t.Helper()
	ctx := context.Background()
	by := handleActor(t, h, sessionpkg.ActorOperator)
	switch operation {
	case "Start":
		return h.Start(ctx, by)
	case "Attach":
		return h.Attach(ctx, by)
	case "Message":
		result, err := h.Message(ctx, by, MessageRequest{Text: "input during activity failure"})
		if err == nil && result.Queued {
			t.Error("message to the live session was queued")
		}
		return err
	case "Nudge":
		result, err := h.Nudge(ctx, by, NudgeRequest{Text: "input during activity failure", Delivery: NudgeDeliveryImmediate})
		if err == nil && !result.Delivered {
			t.Error("nudge to the live session was not delivered")
		}
		return err
	default:
		t.Fatalf("unknown operation %q", operation)
		return nil
	}
}

// SESSION-START-029: prohibiting starts must not block input to a live runtime
// just because its activity clock cannot be observed (ga-bvzvafv1).
func TestSessionHandleStartRefusalAllowsLiveInputWithUnavailableActivity(t *testing.T) {
	for _, operation := range []string{"Start", "Attach", "Message", "Nudge"} {
		t.Run(operation, func(t *testing.T) {
			h, _, p, info, _ := refusedActivityHandle(t)
			if err := callRefusedActivityInput(t, h, operation); err != nil {
				t.Errorf("%s refused a live session with unreadable activity: %v", operation, err)
			}
			for _, call := range p.Calls {
				if call.Method == "Start" || call.Method == "Stop" {
					t.Errorf("%s changed runtime lifecycle: %+v", operation, call)
				}
			}
			want := map[string]string{"Attach": "Attach", "Message": "Nudge", "Nudge": "NudgeNow"}[operation]
			if want != "" && lastCall(p.Calls, want) == nil {
				t.Errorf("%s did not reach the running runtime through %s", operation, want)
			}
			if !p.IsRunning(info.SessionName) {
				t.Error("live runtime was stopped")
			}
		})
	}
}

func TestSessionHandleStartRefusalStillHoldsWithoutKnownLiveness(t *testing.T) {
	for _, condition := range []string{"stopped", "unanswered", "missing name", "missing provider"} {
		t.Run(condition, func(t *testing.T) {
			h, store, p, info, refusal := refusedActivityHandle(t)
			switch condition {
			case "stopped":
				if err := p.Stop(info.SessionName); err != nil {
					t.Fatal(err)
				}
			case "unanswered":
				p.livenessErr = fmt.Errorf("liveness unanswered: %w", runtime.ErrRuntimeUnavailable)
			case "missing name":
				// Empty metadata gets a legacy generated name from the codec;
				// whitespace reaches the manager's missing-name guard instead.
				if err := store.SetMetadata(info.ID, "session_name", " \t "); err != nil {
					t.Fatal(err)
				}
			case "missing provider":
				h.manager = sessionpkg.NewManagerWithOptions(beadstest.Sessions(store), nil)
			}
			p.Calls = nil
			for _, operation := range []string{"Start", "Attach", "Message", "Nudge"} {
				if err := callRefusedActivityInput(t, h, operation); !errors.Is(err, refusal) || !strings.Contains(err.Error(), info.ID) {
					t.Errorf("%s with %s = %v, want start refusal for %s", operation, condition, err, info.ID)
				}
			}
			for _, method := range []string{"Start", "Stop", "Attach", "Nudge", "NudgeNow"} {
				if call := lastCall(p.Calls, method); call != nil {
					t.Errorf("refused input performed %s: %+v", method, call)
				}
			}
			if got := p.IsRunning(info.SessionName); got != (condition != "stopped") {
				t.Errorf("runtime running=%v after refused input for %s", got, condition)
			}
		})
	}
}

// Healthy reads prove the fixture and its entrypoint assertions independently
// of the regression: removing only the activity fault permits all four calls.
func TestSessionHandleStartRefusalHealthyActivityControl(t *testing.T) {
	for _, operation := range []string{"Start", "Attach", "Message", "Nudge"} {
		t.Run(operation, func(t *testing.T) {
			h, _, p, info, _ := refusedActivityHandle(t)
			p.activityErr = nil
			if err := callRefusedActivityInput(t, h, operation); err != nil {
				t.Fatalf("%s with healthy activity: %v", operation, err)
			}
			want := map[string]string{"Attach": "Attach", "Message": "Nudge", "Nudge": "NudgeNow"}[operation]
			if want != "" && lastCall(p.Calls, want) == nil {
				t.Errorf("%s did not reach runtime through %s", operation, want)
			}
			if lastCall(p.Calls, "Start") != nil || lastCall(p.Calls, "Stop") != nil || !p.IsRunning(info.SessionName) {
				t.Error("live input changed runtime lifecycle")
			}
		})
	}
}

func TestSessionHandleStartRefusalStillHoldsRestartsWithUnavailableActivity(t *testing.T) {
	for _, operation := range []string{"interrupt now", "interrupt with restart"} {
		t.Run(operation, func(t *testing.T) {
			h, _, p, info, refusal := refusedActivityHandle(t)
			by := handleActor(t, h, sessionpkg.ActorOperator)
			var err error
			if operation == "interrupt now" {
				_, err = h.Message(context.Background(), by, MessageRequest{Text: "replace", Delivery: DeliveryIntentInterruptNow})
			} else {
				p.WaitForIdleErrors = map[string]error{info.SessionName: errors.New("still busy")}
				_, err = h.InterruptAs(context.Background(), by, InterruptRequest{OnFailure: InterruptOnFailureRestart})
			}
			if !errors.Is(err, refusal) {
				t.Errorf("%s = %v, want start refusal", operation, err)
			}
			for _, method := range []string{"Start", "Stop", "SendKeys", "Interrupt", "Nudge", "NudgeNow"} {
				if call := lastCall(p.Calls, method); call != nil {
					t.Errorf("%s reached runtime before refusal: %+v", operation, call)
				}
			}
			if !p.IsRunning(info.SessionName) {
				t.Error("refused restart stopped the runtime")
			}
		})
	}
}
