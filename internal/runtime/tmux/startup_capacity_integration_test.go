//go:build integration && unix

package tmux

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// A launch command that decides and exits at once (a self-hold's exit 81, a
// refusal's exit 75) is gone before any tmux call after new-session lands. On
// a real server its start still classifies by that exit status, because the
// create's own command list kept the dead pane (remain-on-exit), and the
// failed start's corpse is torn down.
func TestProvider_InstantExitStartClassifiesByExitStatus(t *testing.T) {
	p := newObjectServer(t)
	for _, tc := range []struct {
		name      string
		code      int
		postponed bool
	}{
		{"exit 81 postpones the session", runtime.ExitCodeStartPostponed, true},
		{"exit 75 is an endpoint capacity refusal", runtime.ExitCodeTempFail, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("gc-instant-%d", tc.code)
			err := p.Start(context.Background(), name, runtime.Config{
				Command: fmt.Sprintf("sh -c 'exit %d'", tc.code),
				WorkDir: t.TempDir(),
				// Managed startup hints: Start reads the pane's fate.
				ReadyDelayMs: 1,
			})

			if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
				t.Fatalf("Start = %v, want a startup death", err)
			}
			if runtime.IsStartPostponed(err) != tc.postponed || runtime.IsProviderCapacity(err) == tc.postponed {
				t.Fatalf("Start = %v: postponed=%v capacity=%v, want postponed=%v", err, runtime.IsStartPostponed(err), runtime.IsProviderCapacity(err), tc.postponed)
			}
			has, hasErr := p.tm.HasSession(name)
			if hasErr != nil || has {
				t.Fatalf("HasSession(%s) = %v, %v after the failed start, want the corpse torn down", name, has, hasErr)
			}
		})
	}
}
