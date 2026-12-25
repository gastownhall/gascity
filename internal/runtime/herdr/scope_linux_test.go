package herdr

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/userscope"
)

// scopeLauncher supplies an argv-recording systemd-run, never a user manager.
// A successful invocation execs the stand-in server, preserving its argv/env.
func scopeLauncher(t *testing.T, fail bool) string {
	t.Helper()
	dir := t.TempDir()
	trace := filepath.Join(dir, "scope.argv")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + sq(trace) + "\n"
	if fail {
		script += "exit 41\n"
	} else {
		script += "while [ \"$#\" -gt 0 ] && [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return trace
}

func scopeTrace(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// The injected probe represents both caller suitability and user-manager
// availability, as infraScopeProbe does for managed infrastructure. No host
// /proc, linger marker or D-Bus service decides these unit-test scenarios.
func scopeProbe(c *client, probeErr error) *int {
	calls := new(int)
	c.scopeWrapper = &userscope.Wrapper{Probe: func(string) error {
		*calls++
		return probeErr
	}}
	return calls
}

func TestStartServerUsesItsOwnScope(t *testing.T) {
	for _, tc := range []struct {
		name, city, slice, unitCity string
	}{
		{"default_slice", "my-city", "", "my_city"},
		{"operator_slice", "my-city", "operator-infra.slice", "my_city"},
		{"mapped_name", "city/雪-${CITY}", "", "city_______CITY_"},
		{"bounded_name", strings.Repeat("a", 90), "", strings.Repeat("a", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_INFRA_SLICE", tc.slice)
			trace := scopeLauncher(t, false)
			c, f := newServerTestClient(t, tc.city, t.TempDir())
			probes := scopeProbe(c, nil)
			startFakeServer(t, c, f)
			argv := scopeTrace(t, trace)
			if len(argv) == 0 {
				t.Fatal("server launched without its own systemd scope")
			}
			separator := slices.Index(argv, "--")
			wantCommand := []string{c.bin, "--session", c.session, "server"}
			if separator < 0 || !slices.Equal(argv[separator+1:], wantCommand) {
				t.Fatalf("scoped server command = %q; want unchanged %q after --", argv, wantCommand)
			}
			slice := tc.slice
			if slice == "" {
				slice = "gascity-infra.slice"
			}
			for _, want := range []string{"--user", "--scope", "--collect", "--expand-environment=no", "--slice=" + slice} {
				if !slices.Contains(argv[:separator], want) {
					t.Errorf("scope argv %q missing %q", argv, want)
				}
			}
			unit := ""
			for _, arg := range argv[:separator] {
				if value, ok := strings.CutPrefix(arg, "--unit="); ok {
					unit = value
				}
				if strings.HasPrefix(arg, "--property") || arg == "-p" {
					t.Errorf("server scope passes host-owned resource properties: %q", argv)
				}
			}
			if !regexp.MustCompile(`^gc-herdr-server-` + regexp.QuoteMeta(tc.unitCity) + `-[0-9a-f]{8}\.scope$`).MatchString(unit) {
				t.Errorf("server unit = %q; want city prefix, bounded safe city name and fresh eight-hex suffix", unit)
			}
			// A new server incarnation cannot collide with a previous scope
			// that still contains a descendant of that server.
			if err := os.Remove(f.ready); err != nil {
				t.Fatal(err)
			}
			startFakeServer(t, c, f)
			if slices.Contains(scopeTrace(t, trace), "--unit="+unit) {
				t.Errorf("server restart reused live-scope name %q", unit)
			}
			if *probes != 1 {
				t.Errorf("availability probes = %d; want one", *probes)
			}
		})
	}
}

func TestStartServerScopeFallback(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		probeErr      error
		wantProbes    int
	}{
		{"off", "off", nil, 0},
		{"zero", "0", nil, 0},
		{"false", " FaLsE ", nil, 0},
		{"no_user_manager", "operator-infra.slice", errors.New("no user bus"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_INFRA_SLICE", tc.setting)
			trace := scopeLauncher(t, false)
			c, f := newServerTestClient(t, "fallback", t.TempDir())
			probes := scopeProbe(c, tc.probeErr)
			startFakeServer(t, c, f)
			if argv := scopeTrace(t, trace); len(argv) != 0 {
				t.Errorf("fallback unexpectedly invoked systemd-run: %q", argv)
			}
			if *probes != tc.wantProbes {
				t.Errorf("availability probes = %d; want %d", *probes, tc.wantProbes)
			}
		})
	}
}

func TestStartServerNeverScopesAnExistingServer(t *testing.T) {
	c, f := newServerTestClient(t, "already-live", "")
	probes := scopeProbe(c, nil)
	c.dialUnix = func(context.Context, string) (net.Conn, error) {
		a, b := net.Pipe()
		_ = b.Close()
		return a, nil
	}
	if err := c.startServer(); err != nil {
		t.Fatal(err)
	}
	if *probes != 0 || f.launched() {
		t.Fatalf("live server was touched: probes=%d launched=%v", *probes, f.launched())
	}
}

func TestStartServerScopeFailureNeverStartsAnUnwrappedReplacement(t *testing.T) {
	t.Setenv("GC_INFRA_SLICE", "operator-infra.slice")
	trace := scopeLauncher(t, true)
	c, f := newServerTestClient(t, "scope-fails", t.TempDir())
	// An unwrapped retry would fail cmd.Start synchronously with ENOENT,
	// rather than racing an asynchronously launched server's ready marker.
	c.bin = filepath.Join(t.TempDir(), "missing-herdr")
	scopeProbe(c, nil)
	beforeLaunch := f.dial(dialErr(syscall.ENOENT))
	c.dialUnix = func(ctx context.Context, path string) (net.Conn, error) {
		if _, err := os.Stat(trace); err == nil {
			return nil, endpointRefusal{errors.New("scoped server failed before readiness")}
		}
		return beforeLaunch(ctx, path)
	}
	if err := c.startServer(); !errors.Is(err, errEndpointRefused) {
		t.Fatalf("scoped startup failure was replaced by an unwrapped launch result: %v; want the scoped readiness refusal", err)
	}
	if len(scopeTrace(t, trace)) == 0 || f.launched() {
		t.Fatalf("want only the failed scope launch; scope argv=%q unwrapped server=%v", scopeTrace(t, trace), f.launched())
	}
}

func TestStartScopesThePaneBeforeAnyInput(t *testing.T) {
	for _, tc := range []struct {
		name, command, slice, session, unitSession string
	}{
		{"kind", "claude", "", "rig/worker-x", "rig_worker_x"},
		{"raw", "printf ready", "", "rig/worker-x", "rig_worker_x"},
		{"shell", "", "", "rig/worker-x", "rig_worker_x"},
		{"agent_slice", "claude", "operator-agents.slice", "rig/worker-x", "rig_worker_x"},
		{"bounded_session", "claude", "", strings.Repeat("x", 150), strings.Repeat("x", 128)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_AGENT_SLICE", tc.slice)
			t.Setenv("GC_INFRA_SLICE", "off") // Does not disable pane scopes.
			stubProcessIdentity(t, func(int) (string, error) { return "same-start", nil })
			f := newFakeHerdr(t, filepath.Join(t.TempDir(), "unused"))
			p := newFakeStartProvider(t, f)
			if tc.name == "raw" {
				// Report the typed raw launch as soon as it reaches the fake,
				// rather than spending the real launch-readiness timeout here.
				idle := `printf '{"result":{"process_info":{"shell_pid":4242,"foreground_processes":[]}}}'`
				launched := `printf '{"result":{"process_info":{"shell_pid":4242,"foreground_processes":[{"pid":4242,"name":"printf"}]}}}'`
				rewriteFake(t, p, idle, "if grep -q 'pane run .*exec /bin/sh -c ' "+sq(f.log)+"; then "+launched+"; else "+idle+"; fi")
			}
			scopeProbe(p.c, nil)
			moves := 0
			p.c.adoptScope = func(ctx context.Context, scope userscope.Scope, pids []int) error {
				moves++
				calls := f.logLines(t)
				if logIndex(calls, "workspace create") < 0 {
					t.Errorf("scope move preceded fresh pane placement: %q", calls)
				}
				if logIndex(calls, "pane run") >= 0 || logIndex(calls, "agent start") >= 0 {
					t.Errorf("pane received input before scope membership was confirmed: %q", calls)
				}
				if !slices.Contains(pids, 4242) {
					t.Errorf("adopted pids=%v; want pane root 4242", pids)
				}
				if scope.Slice != tc.slice {
					t.Errorf("pane slice=%q; want %q (empty leaves the user manager default)", scope.Slice, tc.slice)
				}
				pattern := `^gc-herdr-agent-teststart-` + regexp.QuoteMeta(tc.unitSession) + `-[0-9a-f]{8}\.scope$`
				if !regexp.MustCompile(pattern).MatchString(scope.Unit) || len(scope.Unit) > 255 {
					t.Errorf("pane unit=%q; want bounded per-city/per-session prefix and eight-hex suffix", scope.Unit)
				}
				if err := ctx.Err(); err != nil {
					t.Errorf("scope received ended start context: %v", err)
				}
				return nil // The adoption boundary has confirmed membership.
			}
			if err := p.start(context.Background(), tc.session, runtime.Config{
				WorkDir: t.TempDir(), Command: tc.command,
				Env: map[string]string{"ENV": "/session/bootstrap.sh"},
			}); err != nil {
				t.Fatal(err)
			}
			if moves != 1 {
				t.Fatalf("pane moves=%d; want one completed move before shell restoration or launch", moves)
			}
			if calls := f.logLines(t); logIndex(calls, "pane run") < 0 {
				t.Errorf("scoped pane never received its shell restoration/launch: %q", calls)
			}
		})
	}
}

func TestStartWarnsAndLaunchesAfterPaneScopeFailure(t *testing.T) {
	t.Setenv("GC_AGENT_SLICE", "operator-agents.slice")
	stubProcessIdentity(t, func(int) (string, error) { return "same-start", nil })
	f := newFakeHerdr(t, filepath.Join(t.TempDir(), "unused"))
	p := newFakeStartProvider(t, f)
	scopeProbe(p.c, nil)
	var warnings bytes.Buffer
	p.c.scopeStderr = &warnings
	moves := 0
	p.c.adoptScope = func(context.Context, userscope.Scope, []int) error {
		moves++
		return errors.New("scope membership not confirmed")
	}
	if err := p.start(context.Background(), "rig/session", runtime.Config{WorkDir: t.TempDir(), Command: "claude"}); err != nil {
		t.Fatalf("best-effort scope failure blocked the session: %v", err)
	}
	if moves != 1 {
		t.Fatalf("pane moves=%d; want one attempted move", moves)
	}
	for _, want := range []string{"rig/session", "gc-herdr-agent-teststart-rig_session-", "4242", "scope membership not confirmed"} {
		if !strings.Contains(warnings.String(), want) {
			t.Errorf("uncapped-session warning %q missing %q", warnings.String(), want)
		}
	}
	if strings.Count(warnings.String(), "scope membership not confirmed") != 1 {
		t.Errorf("want one scope warning for this session, got %q", warnings.String())
	}
	if calls := f.logLines(t); logIndex(calls, "agent start") < 0 {
		t.Errorf("scope failure suppressed agent launch: %q", calls)
	}
}

func TestStartWithoutAUserManagerSkipsPaneMovesAndProbesOnce(t *testing.T) {
	t.Setenv("GC_AGENT_SLICE", "operator-agents.slice")
	stubProcessIdentity(t, func(int) (string, error) { return "same-start", nil })
	f := newFakeHerdr(t, filepath.Join(t.TempDir(), "unused"))
	p := newFakeStartProvider(t, f)
	probes := scopeProbe(p.c, errors.New("user manager unavailable"))
	p.c.adoptScope = func(context.Context, userscope.Scope, []int) error {
		t.Error("pane move attempted without a usable user manager")
		return nil
	}
	for _, name := range []string{"rig/first", "rig/second"} {
		if err := p.start(context.Background(), name, runtime.Config{WorkDir: t.TempDir(), Command: "claude"}); err != nil {
			t.Fatalf("unavailable user manager blocked %q: %v", name, err)
		}
	}
	if *probes != 1 {
		t.Fatalf("user-manager probes across two starts=%d; want one cached negative probe", *probes)
	}
	starts := 0
	for _, call := range f.logLines(t) {
		if strings.HasPrefix(call, "agent start ") {
			starts++
		}
	}
	if starts != 2 {
		t.Errorf("agent launches=%d; want both unscoped sessions to start", starts)
	}
}
