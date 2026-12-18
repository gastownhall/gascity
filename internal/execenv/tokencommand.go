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
//   - forward the operator-chosen BEADS_* variables a command references, by
//     name, from gc's own environment (TokenCommandForwardedEnv, an allow-list:
//     TokenCommandForwardable), never a bd-owned or secret-named one;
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

// Forwarding is an allow-list. gc forwards a referenced variable only when it
// is an operator-chosen BEADS_* name: the documented Beads Cloud recipe's
// $BEADS_CLOUD_SCOPES is the case this exists for. Every other name a command
// references (HTTPS_PROXY, NODE_OPTIONS, an operator's AWS_* or curl config
// variable, ...) is never forwarded; gc doctor's http-token-command check
// names each one so the operator can make the command literal instead.
//
// Within BEADS_*, gc still refuses:
//   - the names bd v1.4.0 itself reads (tokenCommandBdOwnedNames and
//     tokenCommandBdOwnedPrefixes): its own credential, command, redirect,
//     output and Dolt/http keys must keep the value gc chose for the child,
//     and an operator variable must not silently redirect or reconfigure
//     the bd that runs the command;
//   - secret-named variables, by execenv.IsSensitiveKey and by a secret-shaped
//     name segment, compared upper-cased: one that contains KEY, PASS, CRED,
//     SECRET, TOKEN, JWT, BEARER, AUTH, SESSION or COOKIE
//     (tokenCommandSecretSubstrings: BEADS_CLOUD_KEY, BEADS_APIKEY,
//     BEADS_CREDS, BEADS_cloud_key), or is exactly PW, PIN, OTP, PRIV,
//     PRIVATE, ... (tokenCommandSecretSegments). gc strips secrets from every inherited child
//     environment and does not reopen that door implicitly; a command should
//     read a secret from a 0600 file by absolute path instead.
//
// HOME is handled by PinTokenCommandHome, never forwarded.
var (
	tokenCommandBdOwnedPrefixes = []string{
		"BEADS_DOLT_", "BEADS_HTTP_", "BEADS_TEST_", "BEADS_PROXIED_",
		"BEADS_BENCH_", "BEADS_MEM_", "BEADS_MIGRATION_", "BEADS_GATE_",
		"BEADS_COMPACT_", "BEADS_SHARED_", "BEADS_SERVE_",
	}
	tokenCommandBdOwnedNames = map[string]bool{
		"BEADS_ACTOR": true, "BEADS_ALLOW_INSECURE_CA_FILE_PERMISSIONS": true,
		"BEADS_CEILING_DIRECTORIES": true, "BEADS_CENTRAL_CONFIG": true,
		"BEADS_CLI_TRANSFER_TIMEOUT": true, "BEADS_CREDENTIALS_FILE": true,
		"BEADS_DB": true, "BEADS_DIR": true, "BEADS_FSCK_TIMEOUT": true,
		"BEADS_IDENTITY": true, "BEADS_INIT_GATE_TIMEOUT": true,
		"BEADS_MAIL_DELEGATE": true, "BEADS_MAX_ROWS": true,
		"BEADS_METRICS_ENDPOINT": true, "BEADS_NODE_ID": true,
		"BEADS_PRIME_TIMEOUT": true, "BEADS_PRODUCTION_PORT": true,
		"BEADS_SKIP_IDENTITY_CHECK": true, "BEADS_TIP_SEED": true,
	}
	// tokenCommandSecretSubstrings refuse a name any of whose upper-cased
	// segments CONTAINS one of them (BEADS_APIKEY, BEADS_CREDS, BEADS_JWT).
	tokenCommandSecretSubstrings = []string{
		"KEY", "PASS", "CRED", "SECRET", "TOKEN", "JWT", "BEARER", "AUTH",
		"SESSION", "COOKIE",
	}
	// tokenCommandSecretSegments refuse a name with one of these exact
	// upper-cased segments; they are too short to match as substrings.
	tokenCommandSecretSegments = map[string]bool{
		"PW": true, "PWD": true, "PIN": true, "OTP": true, "PRIV": true,
		"PRIVATE": true, "PAT": true, "CERT": true, "SIGNATURE": true,
	}
)

// TokenCommandForwardable reports whether gc may forward the variable name
// because a token command references it (see the allow-list rules above).
func TokenCommandForwardable(name string) bool {
	if !strings.HasPrefix(name, "BEADS_") || len(name) == len("BEADS_") {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isTokenCommandNameByte(name[i], i == 0) {
			return false
		}
	}
	if tokenCommandBdOwnedNames[name] || IsSensitiveKey(name) {
		return false
	}
	for _, prefix := range tokenCommandBdOwnedPrefixes {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	for _, segment := range strings.Split(strings.ToUpper(name), "_") {
		if tokenCommandSecretSegments[segment] {
			return false
		}
		for _, secret := range tokenCommandSecretSubstrings {
			if strings.Contains(segment, secret) {
				return false
			}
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
