package herdr

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/userscope"
)

// A herdr server started by exec stays in its starter's cgroup, and so does
// every pane it spawns. On Linux with a usable systemd user manager the
// server is started in a transient scope of its own, and each session's pane
// shell is moved into one before anything runs in it, so the host can cap
// them by unit-name prefix. gc sets no resource property, and a failure to
// scope never blocks a start.
const (
	// agentSliceEnv names the slice pane scopes are made under, as for tmux;
	// unset leaves the user manager's default.
	agentSliceEnv = "GC_AGENT_SLICE"

	serverUnitPrefix = "gc-herdr-server"
	agentUnitPrefix  = "gc-herdr-agent"
	// unitCityBytes and unitSessionBytes keep a unit name within systemd's
	// 255 bytes.
	unitCityBytes    = 64
	unitSessionBytes = 128
)

// hostScopeProbe checks that this host's user manager makes transient
// scopes. Unit tests replace it, so they touch no real systemd.
var hostScopeProbe = userscope.Probe

// newServerScopes decides once whether the server c launches gets a scope:
// the move has to suit gc's own cgroup, as for managed Dolt
// (RUNTIME-RPP-036).
func (c *client) newServerScopes() *userscope.Wrapper {
	return &userscope.Wrapper{Probe: func(slice string) error {
		_, named := userscope.InfraSlice()
		if err := (userscope.Host{}).Suits("/proc/self/cgroup", userscope.InfraSliceEnv, named); err != nil {
			c.scopeWarning("server for session %q runs in the caller's cgroup: %v", c.session, err)
			return err
		}
		if err := c.probeHost(slice); err != nil {
			return err
		}
		c.noExpandUnknown = !userscope.KnowsNoExpand()
		return nil
	}}
}

// newPaneScopes decides once whether this host can scope panes at all; each
// pane's own cgroup is judged when it is moved.
func (c *client) newPaneScopes() *userscope.Wrapper {
	return &userscope.Wrapper{Probe: c.probeHost}
}

// probeHost is hostScopeProbe with a failure remembered, so a host without a
// user manager is asked, and reported, once for the server and panes alike.
func (c *client) probeHost(slice string) error {
	c.hostMu.Lock()
	defer c.hostMu.Unlock()
	if c.hostErr == nil {
		if c.hostErr = hostScopeProbe(slice); c.hostErr != nil {
			c.scopeWarning("no transient scopes, so the server and sessions of %q stay in the caller's cgroup: %v", c.session, c.hostErr)
		}
	}
	return c.hostErr
}

func (c *client) scopeWarning(format string, args ...any) {
	var w io.Writer = os.Stderr
	if c.scopeStderr != nil {
		w = c.scopeStderr
	}
	fmt.Fprintf(w, "herdr: "+format+"\n", args...) //nolint:errcheck // best-effort diagnostic
}

// scopes returns own, unless a test installed one verdict for both.
func (c *client) scopes(own *userscope.Wrapper) *userscope.Wrapper {
	if c.scopeWrapper != nil {
		return c.scopeWrapper
	}
	return own
}

// onLinux reports whether this is a host scopes can exist on.
func (c *client) onLinux() bool { return cmp.Or(c.goos, goruntime.GOOS) == "linux" }

// serverArgv returns argv, the herdr server's, wrapped in a transient scope
// under the infra slice when this host and caller allow one. systemd-run
// execs argv, so the server keeps the spawned pid, stdio and environment;
// systemd-run resolves argv[0] to an absolute path and passes the other words
// unchanged.
func (c *client) serverArgv(argv []string) []string {
	slice, _ := userscope.InfraSlice()
	scopes := c.scopes(c.serverScopes)
	if !c.onLinux() || slice == "" || scopes == nil || !scopes.Active(slice) {
		return argv
	}
	return userscope.ScopeArgv(userscope.Scope{
		Slice:       slice,
		Unit:        userscope.UnitName(serverUnitPrefix, userscope.UnitPart(c.session, unitCityBytes)),
		Description: "gascity: herdr server for city " + c.cityRoot,
		NoExpand:    !c.noExpandUnknown,
	}, argv)
}

// scopePane moves the shell of the fresh pane paneID into a scope of the
// session's own. Start calls it before anything is typed or launched there,
// so the agent is born inside the scope. A session that cannot be moved is
// reported and launches where it is.
func (p *Provider) scopePane(ctx context.Context, name, paneID string) {
	slice := os.Getenv(agentSliceEnv)
	scopes := p.c.scopes(p.c.paneScopes)
	if !p.c.onLinux() || scopes == nil || !scopes.Available(slice) {
		return
	}
	scope := userscope.Scope{
		Slice:       slice,
		Unit:        userscope.UnitName(agentUnitPrefix, userscope.UnitPart(p.c.session, unitCityBytes), userscope.UnitPart(name, unitSessionBytes)),
		Description: "gascity: herdr session " + name + " of city " + p.c.cityRoot,
	}
	pid, err := p.paneRootPID(ctx, paneID)
	if err == nil {
		err = p.c.adoptScope(ctx, scope, []int{pid})
	}
	if err != nil {
		cgroup, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup") // empty when there is no such process
		p.c.scopeWarning("session %q stays uncapped: moving pane pid %d (cgroup %q) into %s: %v", name, pid, strings.TrimSpace(string(cgroup)), scope.Unit, err)
	}
}

// paneRootPID returns the pane's shell pid, asking again while herdr has not
// reported one.
func (p *Provider) paneRootPID(ctx context.Context, paneID string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, paneShellReadyWait)
	defer cancel()
	for {
		pid, _, err := p.c.processInfo(ctx, paneID)
		if err == nil && pid > 1 {
			return pid, nil
		}
		if err == nil {
			err = errors.New("herdr reports no shell pid")
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("finding the shell of pane %s: %w", paneID, err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// adoptPaneRoot moves the pane root pids[0] into s when the move suits the
// root's cgroup. A root in a login session's scope is left there: moving a
// running process out of one is unproven.
func adoptPaneRoot(ctx context.Context, s userscope.Scope, pids []int) error {
	cgroup := "/proc/" + strconv.Itoa(pids[0]) + "/cgroup"
	if caller, err := userscope.ReadCaller(cgroup, os.Getuid()); err == nil && caller == userscope.CallerLoginSession {
		return fmt.Errorf("%s is in a login session's scope", cgroup)
	}
	if err := (userscope.Host{}).Suits(cgroup, agentSliceEnv, s.Slice != ""); err != nil {
		return err
	}
	return userscope.Adopter{}.Adopt(ctx, s, pids)
}
