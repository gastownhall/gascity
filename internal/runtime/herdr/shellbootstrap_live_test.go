//go:build !windows

package herdr

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// Tier Z is owned by the lab operator. Neither validator nor builder runs it;
// its opt-in result is never substituted for Tier P or a real-agent kind test.
func TestShellIsolationLiveHerdr(t *testing.T) {
	requireLiveHerdr(t)
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Fatalf("Tier Z requires real zsh: %v", err)
	}
	herdr, err := exec.LookPath("herdr")
	if err != nil {
		t.Fatal(err)
	}
	f := newBootstrapFixture(t)
	shortHome(t)
	t.Setenv("HOME", f.home)
	t.Setenv("SHELL", zsh)
	t.Setenv("ENV", f.rc)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("ZDOTDIR", f.home)
	withCross := bootstrapRead(t, filepath.Join(f.home, ".env")) + "export GC_AGENT=crossed GC_SESSION_ID=crossed\n"
	if err := os.WriteFile(filepath.Join(f.home, ".env"), []byte(withCross), 0o600); err != nil {
		t.Fatal(err)
	}
	wait := func(description string, ready func() bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", description, ctx.Err())
			case <-ticker.C:
			}
		}
	}
	owned := func() *Provider {
		session, _ := kindPathNames()
		p := New(session, t.TempDir(), f.home, 0, 0)
		p.c.bin = herdr
		t.Cleanup(func() {
			if p.c.serverAlive() {
				if err := p.TeardownServer(); err != nil {
					t.Errorf("stop owned session %s: %v", session, err)
				}
				wait("owned server stop", func() bool { return !p.c.serverAlive() })
			}
		})
		return p
	}
	control, neutral := owned(), owned()
	envFor := func(identity string) map[string]string {
		return map[string]string{"GC_AGENT": identity, "GC_SESSION_ID": "session-" + identity, "GC_F5_OUT": t.TempDir(), "GC_F5_WAIT": "1", "SHELL": zsh, "ENV": f.rc}
	}
	readAgent := func(out string) map[string]string {
		wait("fixture agent output", func() bool { _, err := os.Stat(filepath.Join(out, "done")); return err == nil })
		return bootstrapEnvMap(bootstrapRead(t, filepath.Join(out, "env")))
	}
	if !t.Run("status_quo_control", func(t *testing.T) {
		// Intentionally bypass gc's NEW bootstrap for the negative control only.
		// All addresses, HOME, histories and descendants belong to this test.
		env := f.env()
		env["SHELL"] = zsh
		env["ENV"] = f.rc
		env["ZDOTDIR"] = f.home
		env["XDG_CONFIG_HOME"] = os.Getenv("XDG_CONFIG_HOME")
		launch := shellquote.Quote(herdr) + " --session " + shellquote.Quote(control.c.session) + " server >/dev/null 2>&1 &"
		bootstrapProcess(t, env, "/bin/sh", []string{"-c", launch}, "")
		wait("control server", control.c.serverAlive)
		cfg := envFor("control-alpha")
		_, pane, err := control.c.workspaceCreate(t.Context(), "control", f.home, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := control.c.paneRunCommand(t.Context(), pane, "exec "+shellquote.Quote(f.agent)); err != nil {
			t.Fatal(err)
		}
		got := readAgent(cfg["GC_F5_OUT"])
		if got["GC_F5_CANARY_ONE"] != "sentinel-one" || got["GC_F5_CANARY_TWO"] != "sentinel-two" {
			t.Fatal("status quo control did not source fixture env; H1/H3 unproved")
		}
		history := bootstrapRead(t, filepath.Join(f.home, ".zsh_history"))
		if history == f.histories[".zsh_history"] || !strings.Contains(history, "fixture-agent") {
			t.Fatal("SAVEHIST/SHARE_HISTORY control did not append actual launch")
		}
		if err := control.TeardownServer(); err != nil {
			t.Fatal(err)
		}
		wait("control stop", func() bool { return !control.c.serverAlive() })
		// Reset only this fixture's histories before measuring the neutral server.
		for name, text := range f.histories {
			if err := os.WriteFile(filepath.Join(f.home, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}) {
		t.Fatal("status quo control failed; architecture hypotheses remain unproved")
	}
	if err := neutral.ConfigureServer(); err != nil {
		t.Fatal(err)
	}
	records := map[string]map[string]string{}
	for _, identity := range []string{"alpha", "beta"} {
		cfg := envFor(identity)
		if err := neutral.Start(t.Context(), identity, runtime.Config{Command: shellquote.Quote(f.agent), WorkDir: f.home, Env: maps.Clone(cfg)}); err != nil {
			t.Fatal(err)
		}
		records[identity] = readAgent(cfg["GC_F5_OUT"])
		records[identity+"-tool"] = bootstrapEnvMap(bootstrapRead(t, filepath.Join(cfg["GC_F5_OUT"], "tool-env")))
	}
	t.Run("neutral_launch_zero_canaries", func(t *testing.T) {
		for _, id := range []string{"alpha", "beta"} {
			bootstrapAssertClean(t, records[id])
			if strings.HasPrefix(records[id]["PATH"], f.home+"/.local/bin:") {
				t.Error("operator rc prepended PATH")
			}
		}
	})
	t.Run("history_untouched", func(t *testing.T) { f.assertHistories(t) })
	t.Run("shell_restored_in_agent_env", func(t *testing.T) {
		for _, id := range []string{"alpha", "beta"} {
			if records[id]["SHELL"] != zsh || records[id+"-tool"]["SHELL"] != zsh {
				t.Errorf("%s agent/tool SHELL was not restored", id)
			}
			if _, ok := records[id]["HISTFILE"]; ok {
				t.Error("HISTFILE leaked to agent")
			}
		}
	})
	t.Run("two_session_identity_shape", func(t *testing.T) {
		for _, id := range []string{"alpha", "beta"} {
			if records[id]["GC_AGENT"] != id || records[id]["GC_SESSION_ID"] != "session-"+id {
				t.Errorf("%s identity crossed; hypothesis-only #8934, no cause/resolution inferred", id)
			}
		}
	})
	t.Run("no_client_side_spawn", func(t *testing.T) {
		p := owned()
		if p.c.serverAlive() {
			t.Fatal("fresh owned session already has a server")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, _ = p.c.run(ctx, "workspace", "list")
		if p.c.serverAlive() {
			t.Fatal("read-only client auto-spawned a server: H6 false; stop and return to architect")
		}
	})
	t.Logf("H5: Raw fixture launches use zero kind-start retries; real-agent kind timing remains lab-operator evidence; owned sessions %s and %s", control.c.session, neutral.c.session)
}
