//go:build integration && unix

package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/shellquote"
)

// A provider whose launcher chooses the CLI at start has a name that maps to
// no family, so the launcher publishes the family on the tmux session. This
// test runs that launcher on a tmux server of its own: the published family
// gives the pane the submit check (a nudge whose submit is never confirmed is
// an error the queue retries, not a delivery it deletes), a relaunch in the
// same session clears the family before the next command starts, and a new
// session on the same server does not inherit it.
func TestPublishedProviderFamilyOnRealTmux(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	cfg := DefaultConfig()
	cfg.SocketName = privateSocketName("fam")
	tm := NewTmuxWithConfig(cfg)

	dir := t.TempDir()
	fake := buildBusyOnEnterBinary(t, dir, "fakeclaude-family")
	launcher := dir + "/launcher.sh"
	script := "#!/bin/sh\n" +
		`tmux -L "$1" set-environment -t "=$2" GC_PROVIDER_FAMILY claude \; wait-for -S published || exit 1` + "\n" +
		`exec "$3"` + "\n"
	if err := os.WriteFile(launcher, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile(launcher): %v", err)
	}

	sessionName := fmt.Sprintf("gt-test-family-%d", time.Now().UnixNano()%100000)
	command := shellquote.Join([]string{launcher, cfg.SocketName, sessionName, fake})
	if err := tm.NewSessionWithCommandAndEnv(sessionName, dir, command, map[string]string{
		"GC_PROVIDER": "my-launcher",
		// Busy is never observed within the confirm budget.
		"GC_TEST_BUSY_AFTER": "100",
	}); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}
	t.Cleanup(func() { _ = tm.KillSession(sessionName) })

	// The launcher signals the channel once it has published; tmux keeps a
	// signal that arrives before the wait.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := tm.runCtx(ctx, "wait-for", "published"); err != nil {
		t.Fatalf("waiting for the launcher to publish: %v", err)
	}
	if family, err := tm.GetEnvironment(sessionName, "GC_PROVIDER_FAMILY"); err != nil || family != "claude" {
		t.Fatalf("published family = %q, %v; want claude", family, err)
	}

	if err := tm.NudgeSession(sessionName, "hello-family"); !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Errorf("NudgeSession = %v, want ErrNudgeSubmitUnconfirmed: a nil here deletes a nudge still in the composer", err)
	}

	if err := (&tmuxStartOps{tm: tm}).respawnAgent(sessionName, dir, "sleep 300", nil); err != nil {
		t.Fatalf("respawnAgent: %v", err)
	}
	if family, err := tm.GetEnvironment(sessionName, "GC_PROVIDER_FAMILY"); !errors.Is(err, errEnvUnset) {
		t.Errorf("family after a relaunch = %q, %v; want unset", family, err)
	}
	if provider, err := tm.GetEnvironment(sessionName, "GC_PROVIDER"); err != nil || provider != "my-launcher" {
		t.Errorf("provider name after a relaunch = %q, %v; want my-launcher", provider, err)
	}

	if err := tm.SetEnvironment(sessionName, "GC_PROVIDER_FAMILY", "codex"); err != nil {
		t.Fatalf("SetEnvironment: %v", err)
	}
	other := sessionName + "-other"
	if err := tm.NewSessionWithCommandAndEnv(other, dir, "sleep 300", map[string]string{"GC_PROVIDER": "my-launcher"}); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv(other): %v", err)
	}
	t.Cleanup(func() { _ = tm.KillSession(other) })
	if family, err := tm.GetEnvironment(other, "GC_PROVIDER_FAMILY"); !errors.Is(err, errEnvUnset) {
		t.Errorf("family in a new session on the same server = %q, %v; want unset", family, err)
	}
}
