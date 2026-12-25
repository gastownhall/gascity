package herdr

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/userscope"
)

func TestStartOffLinuxDoesNotProbeOrMovePaneScopes(t *testing.T) {
	f := newFakeHerdr(t, filepath.Join(t.TempDir(), "unused"))
	p := newFakeStartProvider(t, f)
	p.c.goos = "darwin"
	var warnings bytes.Buffer
	p.c.scopeStderr = &warnings
	p.c.scopeWrapper = &userscope.Wrapper{Probe: func(string) error {
		t.Error("systemd user-manager probe ran off Linux")
		return nil
	}}
	p.c.adoptScope = func(context.Context, userscope.Scope, []int) error {
		t.Error("systemd pane move ran off Linux")
		return nil
	}
	if err := p.start(context.Background(), "rig/session", runtime.Config{WorkDir: t.TempDir(), Command: "claude"}); err != nil {
		t.Fatalf("off-Linux launch changed: %v", err)
	}
	if calls := f.logLines(t); logIndex(calls, "agent start") < 0 {
		t.Errorf("off-Linux session did not launch: %q", calls)
	}
	if warnings.Len() != 0 {
		t.Errorf("off-Linux startup emitted a scope warning: %q", warnings.String())
	}
}

func TestServerArgvOffLinuxStaysUnwrapped(t *testing.T) {
	t.Setenv("GC_INFRA_SLICE", "")
	c := &client{session: "city", bin: "herdr", goos: "darwin"}
	c.scopeWrapper = &userscope.Wrapper{Probe: func(string) error {
		t.Error("systemd user-manager probe ran off Linux")
		return nil
	}}
	argv := []string{c.bin, "--session", c.session, "server"}
	if got := c.serverArgv(argv); !slices.Equal(got, argv) {
		t.Errorf("serverArgv off Linux = %q, want %q", got, argv)
	}
}
