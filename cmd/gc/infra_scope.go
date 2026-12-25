package main

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"os/exec"
	"os/user"
	"strings"

	"github.com/gastownhall/gascity/internal/userscope"
)

// The managed Dolt server (directly or through its scope watchdog) that a gc
// command run from inside an agent session spawns would otherwise inherit
// that session's cgroup: a GC_AGENT_SLICE pane scope or a runtime launcher's
// scope. A cgroup-wide kill of the agent then takes the city's store down
// with it. Such spawns get a transient systemd user scope of their own
// instead, when that scope suits the caller (infraScopeSuitsCaller). Every
// other caller (the supervisor, a CLI run from a login shell, a provider
// script the supervisor launched) spawns exactly as before. The supervisor
// itself is never scoped: every session it starts would follow it into the
// slice.
const (
	// infraSliceEnv names the systemd user slice infrastructure scopes are
	// created under, or turns scoping off; see userscope.InfraSlice.
	infraSliceEnv = userscope.InfraSliceEnv
	// defaultInfraSlice is the slice used when infraSliceEnv is unset.
	defaultInfraSlice = userscope.DefaultInfraSlice
	// infraSessionIdentityEnv is the session identity gc gives every agent
	// session (one of execenv.SessionScopedEnvKeys); a gc process carrying
	// it was started from inside that session.
	infraSessionIdentityEnv = "GC_SESSION_ID"
)

// infraScope decides once per process whether infrastructure spawns from a
// session can be scoped. The fallback is silent unless the operator named a
// slice explicitly. Tests replace it.
var infraScope = newInfraScope()

// newInfraScope returns the production infrastructure scope wrapper.
func newInfraScope() *userscope.Wrapper {
	return &userscope.Wrapper{
		Probe: infraScopeProbe,
		Unavailable: func(slice string, err error) {
			if _, named := infraSlice(); !named {
				return
			}
			log.Printf("gc: %s=%q set but city infrastructure cannot be scoped; it runs in the caller's cgroup: %v", infraSliceEnv, slice, err)
		},
	}
}

// infraLingerDir is where logind records users whose user manager outlives
// their sessions. Tests replace it.
var infraLingerDir = "/var/lib/systemd/linger"

// infraCurrentUsername resolves this process's username for the linger
// marker. Tests replace it.
var infraCurrentUsername = func() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

// infraProcCgroupPath is this process's cgroup membership. Tests replace it.
var infraProcCgroupPath = "/proc/self/cgroup"

// infraScopeProbe accepts user scopes for infrastructure only when they suit
// the caller, then checks that systemd-run and the user manager respond. A
// caller they do not suit never runs the probe.
func infraScopeProbe(slice string) error {
	if err := infraScopeSuitsCaller(); err != nil {
		return err
	}
	return userscope.Probe(slice)
}

// infraScopeSuitsCaller reports nil when moving a spawn out of this gc
// process's cgroup into a user-manager scope suits it (userscope.Host.Suits).
func infraScopeSuitsCaller() error {
	_, named := infraSlice()
	host := userscope.Host{LingerDir: infraLingerDir, Username: infraCurrentUsername}
	return host.Suits(infraProcCgroupPath, infraSliceEnv, named)
}

// infraSlice is userscope.InfraSlice, the GC_INFRA_SLICE verdict.
func infraSlice() (slice string, named bool) {
	return userscope.InfraSlice()
}

// infraUnitPrefix starts the name of every transient scope unit city
// infrastructure is spawned in, so its journal records stay recognizable
// after --collect removes the unit.
const infraUnitPrefix = "gascity-infra-"

// infraUnitName returns a fresh scope unit name. It is unique per spawn: a
// fixed name would collide with a previous spawn's scope that is still
// active.
func infraUnitName() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return infraUnitPrefix + hex.EncodeToString(b[:]) + ".scope"
}

// infraArgv returns argv wrapped in a transient user scope under the infra
// slice, described by description, when this gc process runs inside an
// agent session, GC_INFRA_SLICE does not turn scoping off and the scope
// suits the caller (infraScopeSuitsCaller), with the scope unit's name;
// otherwise argv unchanged and "".
func infraArgv(description string, argv []string) ([]string, string) {
	slice, _ := infraSlice()
	if slice == "" || strings.TrimSpace(os.Getenv(infraSessionIdentityEnv)) == "" {
		return argv, ""
	}
	scope := userscope.Scope{Slice: slice, Unit: infraUnitName(), Description: description}
	wrapped, ok := infraScope.WrapScope(scope, argv)
	if !ok {
		return argv, ""
	}
	return wrapped, scope.Unit
}

// infraCommand is exec.Command for a city infrastructure process, with the
// name of the scope unit it runs in ("" when unscoped); see infraArgv. A
// name that does not resolve stays unwrapped: wrapped, exec would resolve
// systemd-run instead and the missing executable would surface only as a
// later readiness timeout rather than at Start.
func infraCommand(description, name string, args ...string) (*exec.Cmd, string) {
	if _, err := exec.LookPath(name); err != nil {
		return exec.Command(name, args...), ""
	}
	argv, unit := infraArgv(description, append([]string{name}, args...))
	return exec.Command(argv[0], argv[1:]...), unit
}

// managedDoltInfraDescription is the scope description of a managed Dolt
// spawn; the user manager's journal records repeat it.
func managedDoltInfraDescription(cityPath string) string {
	const base = "gascity infra: managed dolt"
	if strings.TrimSpace(cityPath) == "" {
		return base
	}
	return base + " for city " + cityPath
}
