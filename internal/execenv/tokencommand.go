package execenv

import (
	"strings"
)

// BEADS_HTTP_TOKEN_COMMAND support (#10101 item 7).
//
// bd runs the command half of a "host[:port]=command" BEADS_HTTP_TOKEN_COMMAND
// value with `sh -c` in its own environment (beads v1.4.0
// internal/creds/command.go), so the command's $NAME references and any ~ are
// resolved in whatever environment gc gave that bd. The Beads Cloud guide's
// recipe reads $HOME and $BEADS_CLOUD_SCOPES. gc's whitelisted child
// environments (gates, the supervisor unit, projected exec envs) carry neither
// by default, and a gate runs with HOME=<city>. The helpers below let gc:
//
//   - forward the variables a command references, by name, from gc's own
//     environment (TokenCommandForwardedEnv), excluding anything that steers
//     execution or that gc owns (TokenCommandForwardable), and excluding
//     secret-named variables, which gc never forwards implicitly;
//   - pin the operator's real HOME for the command alone where a child's HOME
//     differs (PinTokenCommandHome). The pin is a shell assignment prefixed to
//     the command text inside the same environment variable, so it reaches
//     only the token command's own shell, never the bd or gate around it, and
//     no value is added to any argv beyond the command text bd already passes
//     to `sh -c`. The HOME path is not a secret.

// TokenCommandReferencedVars returns the names of the shell variables value
// references as $NAME or ${NAME...}, deduplicated, in first-use order. Text in
// single quotes and backslash-escaped dollars are literal to the shell and are
// skipped. Special parameters ($1, $?, $$, ...) are not names.
func TokenCommandReferencedVars(value string) []string {
	var names []string
	seen := make(map[string]bool)
	inSingle, inDouble := false, false
	for i := 0; i < len(value); i++ {
		c := value[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = !inDouble
		case '\'':
			// A single quote inside double quotes is literal.
			inSingle = !inDouble
		case '\\':
			i++
		case '$':
			j := i + 1
			if j < len(value) && value[j] == '{' {
				j++
				if j < len(value) && value[j] == '#' {
					j++
				}
			}
			start := j
			for j < len(value) && isTokenCommandNameByte(value[j], j == start) {
				j++
			}
			if j > start {
				name := value[start:j]
				if !seen[name] {
					seen[name] = true
					names = append(names, name)
				}
				i = j - 1
			}
		}
	}
	return names
}

// TokenCommandReferencesHome reports whether value resolves anything from
// HOME: a $HOME/${HOME} reference or an unquoted ~ at the start of a word.
func TokenCommandReferencesHome(value string) bool {
	for _, name := range TokenCommandReferencedVars(value) {
		if name == "HOME" {
			return true
		}
	}
	inSingle, inDouble := false, false
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
		case c == '\\':
			i++
		case c == '"':
			inDouble = !inDouble
		case inDouble:
		case c == '\'':
			inSingle = true
		case c == '~':
			if i == 0 || strings.IndexByte(" \t\n;|&(=", value[i-1]) >= 0 {
				return true
			}
		}
	}
	return false
}

// tokenCommandBlockedPrefixes and tokenCommandBlockedNames are variables gc
// never forwards on a token command's behalf: loader and shell controls that
// would change what runs, and the namespaces gc projects itself (its own GC_*
// state and the bd backend/credential keys), which must keep the value gc
// chose for the child. HOME is handled by PinTokenCommandHome instead.
var (
	tokenCommandBlockedPrefixes = []string{"LD_", "DYLD_", "GC_", "BEADS_DOLT_", "BEADS_HTTP_", "BD_"}
	tokenCommandBlockedNames    = map[string]bool{
		"HOME": true, "PATH": true, "IFS": true, "ENV": true, "BASH_ENV": true,
		"CDPATH": true, "SHELLOPTS": true, "BASHOPTS": true, "PS4": true,
		"PWD": true, "OLDPWD": true, "TMPDIR": true, "SHELL": true, "USER": true,
		"LOGNAME": true, "BEADS_DIR": true, "BEADS_ACTOR": true,
		"BEADS_CREDENTIALS_FILE": true,
	}
)

// TokenCommandForwardable reports whether gc may forward the variable name
// because a token command references it. Secret-named variables
// (IsSensitiveKey) are refused: gc strips those from every inherited child
// environment and does not reopen that door implicitly; a command should read
// a secret from a file by absolute path instead.
func TokenCommandForwardable(name string) bool {
	if name == "" || !isTokenCommandNameByte(name[0], true) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isTokenCommandNameByte(name[i], false) {
			return false
		}
	}
	if tokenCommandBlockedNames[name] || IsSensitiveKey(name) {
		return false
	}
	for _, prefix := range tokenCommandBlockedPrefixes {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

// TokenCommandForwardedEnv returns the forwardable variables value references
// that getenv answers non-empty. A variable gc does not have is never
// synthesized.
func TokenCommandForwardedEnv(value string, getenv func(string) string) map[string]string {
	out := make(map[string]string)
	if strings.TrimSpace(value) == "" || getenv == nil {
		return out
	}
	for _, name := range TokenCommandReferencedVars(value) {
		if !TokenCommandForwardable(name) {
			continue
		}
		if v := getenv(name); v != "" {
			out[name] = v
		}
	}
	return out
}

// PinTokenCommandHome returns value with the command half prefixed by a
// HOME assignment, so the command resolves $HOME and ~ against home whatever
// HOME its bd runs with. An unscoped value (no "=") is returned unchanged:
// bd refuses it anyway. An empty home leaves value unchanged.
func PinTokenCommandHome(value, home string) string {
	if value == "" || home == "" {
		return value
	}
	host, command, ok := strings.Cut(value, "=")
	if !ok {
		return value
	}
	return host + "=HOME=" + shellSingleQuote(home) + "; export HOME; " + command
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isTokenCommandNameByte(c byte, first bool) bool {
	switch {
	case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		return true
	case c >= '0' && c <= '9':
		return !first
	}
	return false
}
