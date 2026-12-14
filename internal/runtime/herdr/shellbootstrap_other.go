//go:build !windows

package herdr

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// Neutral shell bootstrap for herdr-launched panes.
//
// herdr starts every pane in $SHELL as an interactive shell, so an operator's
// zsh would source its rc files and share the operator's launch history with
// every agent. gc therefore starts its own herdr server with SHELL=/bin/sh and
// ENV removed, and withholds SHELL and ENV from the per-pane --env pairs, so
// each pane boots a bare /bin/sh. The agent's own SHELL and ENV are then typed
// back into the pane as one `unset HISTFILE; export ...` line before the agent
// launches. That line is visible in pane scrollback, so it carries SHELL and ENV
// only and never a secret. A running server keeps the environment it started
// with, and a hand-made pane in it still follows the server's default shell.

// neutralBootstrapEnv returns env for the herdr server: ENV entries dropped and
// the first SHELL entry replaced in place by /bin/sh (later SHELL entries
// dropped). It adds no SHELL when env had none and never mutates env.
func neutralBootstrapEnv(env []string) []string {
	out := make([]string, 0, len(env))
	seenShell := false
	for _, entry := range env {
		switch {
		case strings.HasPrefix(entry, "ENV="):
		case strings.HasPrefix(entry, "SHELL="):
			if !seenShell {
				out = append(out, "SHELL=/bin/sh")
				seenShell = true
			}
		default:
			out = append(out, entry)
		}
	}
	return out
}

// paneCreateEnv returns a copy of env without SHELL and ENV, which the typed
// restoration line carries instead.
func paneCreateEnv(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for key, value := range env {
		if key != "SHELL" && key != "ENV" {
			out[key] = value
		}
	}
	return out
}

// ambientBootstrapEnv reads the SHELL and ENV the operator launched gc with,
// keeping an empty value distinct from an absent one.
func ambientBootstrapEnv() map[string]string {
	env := make(map[string]string)
	for _, key := range []string{"SHELL", "ENV"} {
		if value, ok := execenv.LookupEnv(key); ok {
			env[key] = value
		}
	}
	return env
}

// restoreShellLine is the line typed into a neutral pane before its agent
// launches: it drops the pane's history file and exports SHELL then ENV, each
// taken from cfgEnv when present there (even empty), else from ambient. A value
// holding a control character (Unicode category Cc: a line break, NUL, tab,
// escape or any other C0, DEL or C1 control) is refused with an error naming
// only the key. The line is typed, so the pane's tty and the shell's line
// editor see it before the shell parses the quotes, and a control character in
// a value could edit it.
func restoreShellLine(cfgEnv, ambient map[string]string) (string, error) {
	line := "unset HISTFILE"
	for _, key := range []string{"SHELL", "ENV"} {
		value, ok := cfgEnv[key]
		if !ok {
			value, ok = ambient[key]
		}
		if !ok {
			continue
		}
		if strings.ContainsFunc(value, unicode.IsControl) {
			return "", fmt.Errorf("%s holds a control character and cannot be typed into a pane", key)
		}
		line += "; export " + key + "=" + shellquote.Quote(value)
	}
	return line, nil
}

// bareShellLine is restoreShellLine's line for a session whose pane shell is
// the session: it then execs the resolved SHELL when that is non-empty.
func bareShellLine(cfgEnv, ambient map[string]string) (string, error) {
	line, err := restoreShellLine(cfgEnv, ambient)
	if err != nil {
		return "", err
	}
	shell, ok := cfgEnv["SHELL"]
	if !ok {
		shell = ambient["SHELL"]
	}
	if shell != "" {
		line += "; exec " + shellquote.Quote(shell)
	}
	return line, nil
}
