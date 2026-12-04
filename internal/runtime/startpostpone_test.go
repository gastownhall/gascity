package runtime

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// A start postponement is a declared refusal of this one session's start, not
// endpoint evidence: it matches its own sentinel and the provider's cause
// (a startup death included, as tmux reports it), keeps the cause's message,
// and never matches ErrProviderCapacity. IsDeclaredStartRefusal names both
// declared refusals, the sites that ask whether a launch command declined
// rather than crashed.
func TestStartPostponedError_MatchesSentinelAndCauseNotCapacity(t *testing.T) {
	cause := fmt.Errorf("%w: session %q; last pane output:\nwaiting for trust grant", ErrSessionDiedDuringStartup, "worker-1")
	postErr := &StartPostponedError{ExitCode: ExitCodeStartPostponed, Err: cause}

	if got, want := postErr.Error(), cause.Error(); got != want {
		t.Fatalf("Error() = %q, want the cause's message %q", got, want)
	}
	wrapped := fmt.Errorf("resuming session: %w", fmt.Errorf("starting %q: %w", "worker-1", postErr))
	for _, target := range []error{ErrStartPostponed, ErrSessionDiedDuringStartup} {
		if !errors.Is(wrapped, target) {
			t.Errorf("errors.Is(wrapped, %v) = false, want true", target)
		}
	}
	if errors.Is(wrapped, ErrProviderCapacity) || IsProviderCapacity(wrapped) {
		t.Error("a postponement matches ErrProviderCapacity; it would trip the endpoint breaker")
	}
	if !IsStartPostponed(wrapped) {
		t.Error("IsStartPostponed(wrapped) = false, want true")
	}
	if IsStartPostponed(cause) || IsStartPostponed(fmt.Errorf("quota: %w", ErrProviderCapacity)) {
		t.Error("IsStartPostponed matches a plain startup death or a capacity refusal")
	}
	var got *StartPostponedError
	if !errors.As(wrapped, &got) || got.ExitCode != ExitCodeStartPostponed {
		t.Fatalf("errors.As(*StartPostponedError) = %v (%+v), want ExitCode %d", got != nil, got, ExitCodeStartPostponed)
	}
	var capErr *CapacityError
	if errors.As(wrapped, &capErr) {
		t.Fatalf("errors.As(*CapacityError) = %+v, want none", capErr)
	}
}

// IsDeclaredStartRefusal is exactly the two typed launch-command refusals:
// endpoint capacity (75) and this session's postponement (81).
func TestIsDeclaredStartRefusalCoversBothRefusals(t *testing.T) {
	capacity := &CapacityError{ExitCode: ExitCodeTempFail, Source: CapacitySourceExitStatus, Err: errors.New("endpoint full")}
	postponed := &StartPostponedError{ExitCode: ExitCodeStartPostponed, Err: errors.New("waiting on trust")}
	for name, err := range map[string]error{
		"capacity":  fmt.Errorf("start: %w", capacity),
		"postponed": fmt.Errorf("start: %w", postponed),
	} {
		if !IsDeclaredStartRefusal(err) {
			t.Errorf("IsDeclaredStartRefusal(%s) = false, want true", name)
		}
	}
	for name, err := range map[string]error{
		"plain error":    errors.New("boom"),
		"startup death":  fmt.Errorf("%w: died", ErrSessionDiedDuringStartup),
		"deadline":       fmt.Errorf("start: %w", context.DeadlineExceeded),
		"session exists": fmt.Errorf("start: %w", ErrSessionExists),
		"runtime absent": fmt.Errorf("start: %w", ErrRuntimeUnavailable),
		"untyped exit":   errors.New("exited 75"),
	} {
		if IsDeclaredStartRefusal(err) {
			t.Errorf("IsDeclaredStartRefusal(%s) = true, want false", name)
		}
	}
}
