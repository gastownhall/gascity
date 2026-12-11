package runtime

import (
	"errors"
	"fmt"
	"testing"
)

// A capacity refusal is still a startup death: consumers that already branch
// on ErrSessionDiedDuringStartup (the lifecycle's post-start death check, the
// stale-key recovery) must keep seeing it, and the message must stay exactly
// the provider's so logs and pane excerpts are unchanged.
func TestCapacityError_MatchesSentinelAndCausePreservesMessage(t *testing.T) {
	cause := fmt.Errorf("%w: session %q; last pane output:\ntunnel down", ErrSessionDiedDuringStartup, "worker-1")
	capErr := &CapacityError{ExitCode: ExitCodeTempFail, Source: CapacitySourceExitStatus, Err: cause}

	if got, want := capErr.Error(), cause.Error(); got != want {
		t.Fatalf("Error() = %q, want the cause's message %q", got, want)
	}
	wrapped := fmt.Errorf("resuming session: %w", fmt.Errorf("starting %q: %w", "worker-1", capErr))
	for _, target := range []error{ErrProviderCapacity, ErrSessionDiedDuringStartup} {
		if !errors.Is(wrapped, target) {
			t.Errorf("errors.Is(wrapped, %v) = false, want true", target)
		}
	}
	if !IsProviderCapacity(wrapped) {
		t.Error("IsProviderCapacity(wrapped) = false, want true")
	}
	var got *CapacityError
	if !errors.As(wrapped, &got) || got.ExitCode != ExitCodeTempFail {
		t.Fatalf("errors.As(*CapacityError) = %v (%+v), want ExitCode %d", got != nil, got, ExitCodeTempFail)
	}
	if IsProviderCapacity(cause) {
		t.Error("IsProviderCapacity(plain startup death) = true, want false")
	}
}

// A start postponed by the session's own launch command is a startup death
// scoped to that session: it matches its own sentinel and the provider's
// cause, keeps the cause's message, and is never endpoint capacity evidence.
func TestStartPostponedError_MatchesSentinelAndCauseButNotCapacity(t *testing.T) {
	cause := fmt.Errorf("%w: session %q; last pane output:\nwaiting for lease", ErrSessionDiedDuringStartup, "worker-1")
	postponed := &StartPostponedError{ExitCode: ExitCodeStartPostponed, Err: cause}

	if got, want := postponed.Error(), cause.Error(); got != want {
		t.Fatalf("Error() = %q, want the cause's message %q", got, want)
	}
	wrapped := fmt.Errorf("resuming session: %w", fmt.Errorf("starting %q: %w", "worker-1", postponed))
	for _, target := range []error{ErrStartPostponed, ErrSessionDiedDuringStartup} {
		if !errors.Is(wrapped, target) {
			t.Errorf("errors.Is(wrapped, %v) = false, want true", target)
		}
	}
	if !IsStartPostponed(wrapped) {
		t.Error("IsStartPostponed(wrapped) = false, want true")
	}
	if IsProviderCapacity(wrapped) || errors.Is(wrapped, ErrProviderCapacity) {
		t.Error("a postponed start matches ErrProviderCapacity, want it scoped to the session")
	}
	if !IsDeclaredStartRefusal(wrapped) {
		t.Error("IsDeclaredStartRefusal(postponed) = false, want true")
	}
	var got *StartPostponedError
	if !errors.As(wrapped, &got) || got.ExitCode != ExitCodeStartPostponed {
		t.Fatalf("errors.As(*StartPostponedError) = %v (%+v), want ExitCode %d", got != nil, got, ExitCodeStartPostponed)
	}
	if IsStartPostponed(cause) || IsDeclaredStartRefusal(cause) {
		t.Error("a plain startup death reads as a declared refusal, want neither")
	}
	capErr := &CapacityError{ExitCode: ExitCodeTempFail, Source: CapacitySourceExitStatus, Err: cause}
	if IsStartPostponed(capErr) || !IsDeclaredStartRefusal(capErr) {
		t.Error("a capacity refusal must be a declared refusal and never a postponement")
	}
}
