package userscope

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	// InfraSliceEnv names the systemd user slice city infrastructure scopes
	// are created under, or turns that scoping off; see [InfraSlice].
	InfraSliceEnv = "GC_INFRA_SLICE"
	// DefaultInfraSlice is the slice used when InfraSliceEnv is unset.
	DefaultInfraSlice = "gascity-infra.slice"
)

// InfraSlice resolves GC_INFRA_SLICE: the slice city infrastructure scopes
// are created under, and whether the operator named it. Unset or empty is
// [DefaultInfraSlice], not named. "off", "0" or "false" in any case (as for
// the GC_INJECT_* switches) turns scoping off and returns "".
func InfraSlice() (slice string, named bool) {
	value := strings.TrimSpace(os.Getenv(InfraSliceEnv))
	switch strings.ToLower(value) {
	case "":
		return DefaultInfraSlice, false
	case "off", "0", "false":
		return "", false
	}
	return value, true
}

// Caller is where a process's cgroup sits relative to a user's systemd
// units.
type Caller int

const (
	// CallerElsewhere is any other cgroup: a system service or slice (a
	// supervisor run as a system service, whose agents share its cgroup), a
	// container's root cgroup, or a cgroup file that could not be read.
	CallerElsewhere Caller = iota
	// CallerLoginSession is a login session's scope,
	// user-<uid>.slice/session-<id>.scope.
	CallerLoginSession
	// CallerUserManager is anywhere under user@<uid>.service.
	CallerUserManager
)

// ReadCaller classifies the cgroup paths in the /proc/<pid>/cgroup file at
// path for the user uid. Of several hierarchies (cgroup v1), the one closest
// to the user manager decides.
func ReadCaller(path string, uid int) (Caller, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return CallerElsewhere, err
	}
	caller := CallerElsewhere
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		// hierarchy-ID:controller-list:cgroup-path
		if parts := strings.SplitN(sc.Text(), ":", 3); len(parts) == 3 {
			caller = max(caller, classifyCgroup(parts[2], uid))
		}
	}
	return caller, sc.Err()
}

// classifyCgroup places one cgroup path relative to the user uid's systemd
// units, matching whole path components: a session scope counts only
// directly under that user's user-<uid>.slice.
func classifyCgroup(cgroupPath string, uid int) Caller {
	components := strings.Split(cgroupPath, "/")
	if slices.Contains(components, "user@"+strconv.Itoa(uid)+".service") {
		return CallerUserManager
	}
	i := slices.Index(components, "user-"+strconv.Itoa(uid)+".slice")
	if i < 0 || i+1 >= len(components) {
		return CallerElsewhere
	}
	if next := components[i+1]; strings.HasPrefix(next, "session-") && strings.HasSuffix(next, ".scope") {
		return CallerLoginSession
	}
	return CallerElsewhere
}

// Host is where [Host.Suits] reads this host's linger facts. The zero value
// reads logind's.
type Host struct {
	// LingerDir is where logind records users whose user manager outlives
	// their sessions; empty means /var/lib/systemd/linger.
	LingerDir string
	// Username resolves this process's username for the linger marker; nil
	// means the passwd entry of the current user.
	Username func() (string, error)
}

// Suits reports nil when moving the process whose cgroup file is cgroupFile
// out of its cgroup into a user-manager scope cannot shorten its life and
// does not undo where the operator placed it. sliceEnv is the variable that
// names the scope's slice, and named whether the operator set it.
//
//   - Under user@<uid>.service (a GC_AGENT_SLICE pane scope, tmux's own pane
//     scopes, a launcher's user scope): always. The process already dies with
//     the user manager. Decided from the uid alone, so a uid without a
//     passwd entry (containers, sandboxes) qualifies.
//   - In a login session's scope: when the user lingers. Without lingering a
//     user-manager scope stops at logout, while the session scope can
//     outlive it (KillUserProcesses=no).
//   - Anywhere else: only when the operator named a slice and the user
//     lingers. Such a process has no per-session cgroup to escape, and the
//     move would trade the cgroup the operator chose, with its memory
//     protection, for a user slice that has none unless the operator
//     defines it.
func (h Host) Suits(cgroupFile, sliceEnv string, named bool) error {
	caller, cgroupErr := ReadCaller(cgroupFile, os.Getuid())
	if caller == CallerUserManager {
		return nil
	}
	if caller == CallerElsewhere && !named {
		if cgroupErr != nil {
			return fmt.Errorf("reading %s: %w", cgroupFile, cgroupErr)
		}
		return fmt.Errorf("%s is outside the user's login sessions and user manager, and %s names no slice", cgroupFile, sliceEnv)
	}
	if lingers, note := h.lingers(); !lingers {
		return fmt.Errorf("%s: a user scope would stop at logout", note)
	}
	return nil
}

// lingers reports whether logind's linger marker exists for the current
// user, with a note describing the outcome. A username that cannot be
// resolved counts as not lingering.
func (h Host) lingers() (bool, string) {
	resolve := h.Username
	if resolve == nil {
		resolve = func() (string, error) {
			u, err := user.Current()
			if err != nil {
				return "", err
			}
			return u.Username, nil
		}
	}
	username, err := resolve()
	if err != nil {
		return false, fmt.Sprintf("current user does not linger (username unresolvable: %v)", err)
	}
	dir := h.LingerDir
	if dir == "" {
		dir = "/var/lib/systemd/linger"
	}
	marker := filepath.Join(dir, username)
	if _, err := os.Stat(marker); err != nil {
		return false, fmt.Sprintf("user %q does not linger (%s)", username, marker)
	}
	return true, ""
}
