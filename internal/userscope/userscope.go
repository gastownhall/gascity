// Package userscope runs commands in transient systemd user scopes.
//
// A transient scope created with
//
//	systemd-run --user --scope --slice=<slice> --collect --quiet --expand-environment=no -- <argv>
//
// --expand-environment=no keeps ${VAR} and $$ in argv literal: newer
// systemd-run otherwise expands them the way ExecStart= does. A systemd older
// than 254 rejects the option, and [Wrapper] scopes commands without it there.
//
// moves the command's process tree into its own cgroup under <slice>, so a
// cgroup-wide kill of whatever scope the caller runs in does not reach it.
// systemd-run in scope mode registers its own PID and then execs argv, so
// the spawned PID is the command's PID.
//
// When no systemd user manager is reachable (no systemd-run, no user bus,
// non-Linux hosts), wrapping is a no-op: commands run unwrapped exactly as
// they would without this package.
package userscope

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// probeTimeout bounds the availability probe. Test-overridable.
var probeTimeout = 5 * time.Second

// literalArgsOption stops systemd-run expanding ${VAR} and $$ in the
// command's arguments. systemd added it in 254.
const literalArgsOption = "--expand-environment=no"

// errNoLiteralArgsOption is [Probe]'s report that systemd-run rejects
// literalArgsOption but creates scopes without it.
var errNoLiteralArgsOption = errors.New("systemd-run does not support " + literalArgsOption + " (systemd older than 254)")

// Scope describes the transient user scope a command is wrapped in.
type Scope struct {
	// Slice is the systemd user slice the scope is created under.
	Slice string
	// Unit, when set, names the scope unit (systemd-run --unit). A named
	// scope's journal records can be found by that name after the unit
	// itself is collected. It must not collide with a live unit.
	Unit string
	// Description, when set, is the scope's description (systemd-run
	// --description), which the user manager's journal records repeat.
	Description string
}

// Argv returns argv prefixed with the systemd-run invocation that places it
// in a transient user scope under slice. It does not probe availability or
// whether systemd-run supports --expand-environment; use [Wrapper.Wrap] for
// the guarded form.
func Argv(slice string, argv []string) []string {
	return ScopeArgv(Scope{Slice: slice}, argv)
}

// ScopeArgv is [Argv] for a scope that may also carry a unit name and a
// description.
func ScopeArgv(s Scope, argv []string) []string {
	return scopeArgv(s, argv, true)
}

// scopeArgv is [ScopeArgv], leaving literalArgsOption out unless literalArgs.
func scopeArgv(s Scope, argv []string, literalArgs bool) []string {
	out := make([]string, 0, 10+len(argv))
	out = append(out, "systemd-run", "--user", "--scope", "--slice="+s.Slice, "--collect", "--quiet")
	if literalArgs {
		out = append(out, literalArgsOption)
	}
	if s.Unit != "" {
		out = append(out, "--unit="+s.Unit)
	}
	if s.Description != "" {
		out = append(out, "--description="+s.Description)
	}
	out = append(out, "--")
	return append(out, argv...)
}

// Probe verifies that systemd-run exists and the systemd user manager
// responds by running a no-op command in a transient scope on slice. The
// probe runs in the calling process's environment, so it is representative
// of spawns that inherit that environment.
//
// Where only --expand-environment is unsupported, Probe still returns an
// error; [Wrapper] recognizes it and scopes commands without the option.
func Probe(slice string) error {
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return fmt.Errorf("systemd-run not found: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	noop := []string{"true"}
	msg, err := runProbe(ctx, Argv(slice, noop))
	if err == nil {
		return nil
	}
	// Match the option name only: getopt's sentence around it is translated.
	if strings.Contains(msg, "expand-environment") {
		if msg, err = runProbe(ctx, scopeArgv(Scope{Slice: slice}, noop, false)); err == nil {
			return errNoLiteralArgsOption
		}
	}
	if msg != "" {
		return fmt.Errorf("systemd user manager probe failed: %w: %s", err, msg)
	}
	return fmt.Errorf("systemd user manager probe failed: %w", err)
}

// runProbe runs argv and returns its trimmed combined output.
func runProbe(ctx context.Context, argv []string) (string, error) {
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Wrapper decides once whether commands are wrapped in a transient user
// scope. The availability probe runs at most once per Wrapper, on the first
// call with a non-empty slice; on failure Unavailable is told once and all
// subsequent commands run unwrapped (graceful fallback). The zero value is
// ready to use and falls back silently.
type Wrapper struct {
	// Probe checks availability for a slice; nil means [Probe].
	Probe func(slice string) error
	// Unavailable is called once when the probe fails; nil means the
	// fallback is silent.
	Unavailable func(slice string, err error)

	once          sync.Once
	ok            bool
	noLiteralArgs bool
}

// Active reports whether commands are wrapped for slice: it is non-empty
// and transient user scopes are available on this host. The first
// non-empty slice decides availability for the Wrapper's lifetime.
func (w *Wrapper) Active(slice string) bool {
	if slice == "" {
		return false
	}
	w.once.Do(func() {
		probe := w.Probe
		if probe == nil {
			probe = Probe
		}
		err := probe(slice)
		w.noLiteralArgs = errors.Is(err, errNoLiteralArgsOption)
		if err != nil && !w.noLiteralArgs {
			if w.Unavailable != nil {
				w.Unavailable(slice, err)
			}
			return
		}
		w.ok = true
	})
	return w.ok
}

// Wrap returns argv wrapped in a transient user scope under slice, or argv
// unchanged when argv or slice is empty or user scopes are unavailable.
func (w *Wrapper) Wrap(slice string, argv []string) []string {
	wrapped, _ := w.WrapScope(Scope{Slice: slice}, argv)
	return wrapped
}

// WrapScope is [Wrapper.Wrap] for a scope that may carry a unit name and a
// description. It also reports whether argv was wrapped.
func (w *Wrapper) WrapScope(s Scope, argv []string) ([]string, bool) {
	if len(argv) == 0 || !w.Active(s.Slice) {
		return argv, false
	}
	return scopeArgv(s, argv, !w.noLiteralArgs), true
}
