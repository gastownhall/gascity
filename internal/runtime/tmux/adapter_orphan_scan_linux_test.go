package tmux

import (
	"errors"
	"testing"
)

// An absent tmux server tracks no sessions, so the orphan scan must succeed
// with an empty tracked set. Failing here refuses the first start of every
// city, because nothing would ever bring the server up. The scan finds one
// root: with none, the scan never asks tmux (see
// TestFindRuntimesBySessionIDWithNoRootsAsksTmuxNothing).
func TestFindRuntimesBySessionIDTreatsAbsentServerAsNoTrackedSessions(t *testing.T) {
	writeTrackingProcRoot(t)
	p := NewProviderWithConfig(Config{SocketName: "x"})
	p.tm.exec = &fakeExecutor{err: ErrNoServer}

	found, err := p.FindRuntimesBySessionID("gc-1")
	if err != nil {
		t.Fatalf("FindRuntimesBySessionID err = %v, want nil when the tmux server is absent", err)
	}
	if len(found) != 1 || found[0].IsTracked {
		t.Fatalf("FindRuntimesBySessionID found = %+v, want the one root, untracked", found)
	}
}

// The scan finds one root, so tracking has something to classify; with no
// root it never asks tmux, and a list error cannot arise.
func TestFindRuntimesBySessionIDFailsClosedOnTmuxListError(t *testing.T) {
	writeTrackingProcRoot(t)
	sentinel := errors.New("tmux exploded")
	p := NewProviderWithConfig(Config{SocketName: "x"})
	p.tm.exec = &fakeExecutor{err: sentinel}

	if _, err := p.FindRuntimesBySessionID("gc-1"); !errors.Is(err, sentinel) {
		t.Fatalf("FindRuntimesBySessionID err = %v, want the tmux list error", err)
	}
}
