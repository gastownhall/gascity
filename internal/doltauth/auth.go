// Package doltauth resolves Dolt credentials from scoped files and env overrides.
package doltauth

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
)

// Resolved holds the effective Dolt auth values for a scope.
type Resolved struct {
	User                    string
	Password                string
	CredentialsFileOverride string
}

// AuthScopeRoot returns the scope root that owns credentials for the target.
func AuthScopeRoot(cityRoot, scopeRoot string, target contract.DoltConnectionTarget) string {
	if filepath.Clean(scopeRoot) == filepath.Clean(cityRoot) {
		return cityRoot
	}
	if target.EndpointOrigin == contract.EndpointOriginExplicit {
		return scopeRoot
	}
	return cityRoot
}

// Resolve returns the effective Dolt auth for a scope and target.
// Ambient BEADS_DOLT_PASSWORD is an intentional fallback for operators and
// non-bd callers, after scope-local .beads/.env and before credentials files.
func Resolve(scopeRoot, fallbackUser, host string, port int) Resolved {
	overridePath := strings.TrimSpace(os.Getenv("BEADS_CREDENTIALS_FILE"))
	return Resolved{
		User:                    resolveUser(fallbackUser),
		Password:                resolvePassword(scopeRoot, host, port, overridePath),
		CredentialsFileOverride: overridePath,
	}
}

// ResolveFromEnv returns effective Dolt auth using projected environment values.
// Projected BEADS_DOLT_PASSWORD is treated like an already-resolved fallback;
// callers that switch auth scopes must clear stale projected passwords first.
func ResolveFromEnv(scopeRoot, fallbackUser string, env map[string]string) Resolved {
	return resolveFromEnv(scopeRoot, fallbackUser, env, os.Getenv, true)
}

// ResolveScopedFromEnv returns effective Dolt auth for a GC-selected scope.
// Unlike ResolveFromEnv, it does not fall back to ambient BEADS_DOLT_PASSWORD;
// scoped GC projections must not let one external rig password contaminate
// another scope's managed city/HQ connection. ambientBeadsEnv reads the ambient
// BEADS_CREDENTIALS_FILE fallback: a caller that builds scope envs while native
// opens project BEADS_* keys into the process env passes a read that sees the
// ambient value rather than another scope's transient projection.
func ResolveScopedFromEnv(scopeRoot, fallbackUser string, env map[string]string, ambientBeadsEnv func(key string) string) Resolved {
	return resolveFromEnv(scopeRoot, fallbackUser, env, ambientBeadsEnv, false)
}

func resolveFromEnv(scopeRoot, fallbackUser string, env map[string]string, ambientBeadsEnv func(key string) string, allowAmbientBeadsPassword bool) Resolved {
	host := strings.TrimSpace(env["GC_DOLT_HOST"])
	port, ok := projectedPort(env)
	if host == "" && ok {
		host = "127.0.0.1"
	}
	if !ok {
		port = 0
	}
	overridePath := strings.TrimSpace(env["BEADS_CREDENTIALS_FILE"])
	if overridePath == "" {
		overridePath = strings.TrimSpace(ambientBeadsEnv("BEADS_CREDENTIALS_FILE"))
	}
	envPass := strings.TrimSpace(env["BEADS_DOLT_PASSWORD"])
	return Resolved{
		User:                    resolveUser(fallbackUser),
		Password:                resolvePasswordWithEnv(envPass, scopeRoot, host, port, overridePath, allowAmbientBeadsPassword),
		CredentialsFileOverride: overridePath,
	}
}

func resolveUser(fallbackUser string) string {
	if user := strings.TrimSpace(os.Getenv("GC_DOLT_USER")); user != "" {
		return user
	}
	return strings.TrimSpace(fallbackUser)
}

func resolvePassword(scopeRoot, host string, port int, overridePath string) string {
	return resolvePasswordWithEnv("", scopeRoot, host, port, overridePath, true)
}

func resolvePasswordWithEnv(envPass, scopeRoot, host string, port int, overridePath string, allowAmbientBeadsPassword bool) string {
	if pass := strings.TrimSpace(os.Getenv("GC_DOLT_PASSWORD")); pass != "" {
		return pass
	}
	if pass := ReadStoreLocalPassword(scopeRoot); pass != "" {
		return pass
	}
	if envPass != "" {
		return envPass
	}
	if allowAmbientBeadsPassword {
		if pass := strings.TrimSpace(os.Getenv("BEADS_DOLT_PASSWORD")); pass != "" {
			return pass
		}
	}
	host = strings.TrimSpace(host)
	if host == "" || port <= 0 {
		return ""
	}
	lookupPath := overridePath
	if lookupPath == "" {
		lookupPath = DefaultCredentialsPath()
	}
	if lookupPath == "" {
		return ""
	}
	return ReadCredentialsPassword(lookupPath, host, port)
}

// ReadStoreLocalPassword returns the BEADS_DOLT_PASSWORD from a scope-local .beads/.env file.
func ReadStoreLocalPassword(scopeRoot string) string {
	if strings.TrimSpace(scopeRoot) == "" {
		return ""
	}
	return readSimpleEnvValue(filepath.Join(scopeRoot, ".beads", ".env"), "BEADS_DOLT_PASSWORD")
}

func readSimpleEnvValue(path, key string) string {
	f, err := os.Open(path) //nolint:gosec // path is derived from scope roots
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	value := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		name, raw, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}
		value = strings.TrimSpace(raw)
		if len(value) >= 2 {
			if (value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"') {
				if unquoted, err := strconv.Unquote(value); err == nil {
					value = unquoted
				} else {
					value = value[1 : len(value)-1]
				}
			}
		}
	}
	return value
}

func projectedPort(env map[string]string) (int, bool) {
	port := strings.TrimSpace(env["GC_DOLT_PORT"])
	if port == "" {
		return 0, false
	}
	value, err := strconv.Atoi(port)
	if err != nil || value <= 0 {
		return 0, false
	}
	return value, true
}

// ResolveCredentialsFile returns the absolute beads credentials file a child
// process gc starts must name, given the operator's BEADS_CREDENTIALS_FILE
// (override). A non-empty override is made absolute against the current
// working directory. Otherwise bd's default path (DefaultCredentialsPath) is
// returned, but only when that file exists: exporting a path that does not
// resolve would only mask bd's own fallback. It returns "" when there is
// nothing to name.
//
// The path must be absolute because the child may run elsewhere (a gate runs
// with HOME=<city> in the store directory) and because bd keeps its
// client_credentials token cache beside the credentials file and disables it
// for a relative path.
func ResolveCredentialsFile(override string) string {
	if path := strings.TrimSpace(override); path != "" {
		return absPath(path)
	}
	path := DefaultCredentialsPath()
	if path == "" {
		return ""
	}
	path = absPath(path)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return ""
	}
	return path
}

// AbsoluteHostScopedPath makes the path of a host-scoped "host[:port]=path"
// value (bd's BEADS_HTTP_CA_FILE syntax) absolute against the current working
// directory. A value that is empty or not host-scoped is returned trimmed and
// otherwise unchanged, so bd still refuses a malformed value itself.
func AbsoluteHostScopedPath(raw string) string {
	raw = strings.TrimSpace(raw)
	host, path, ok := strings.Cut(raw, "=")
	host, path = strings.TrimSpace(host), strings.TrimSpace(path)
	if !ok || host == "" || path == "" {
		return raw
	}
	return host + "=" + absPath(path)
}

func absPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// DefaultCredentialsPath returns the default beads credentials file path for the current OS.
func DefaultCredentialsPath() string {
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			return filepath.Join(appData, "beads", "credentials")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "beads", "credentials")
}

// ReadCredentialsPassword returns the password for the given host:port from a beads credentials file.
func ReadCredentialsPassword(path, host string, port int) string {
	f, err := os.Open(path) //nolint:gosec // path comes from env or os.UserHomeDir
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	sectionKey := host + ":" + strconv.Itoa(port)
	inSection := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := line[1 : len(line)-1]
			if section == sectionKey {
				inSection = true
			} else if inSection {
				break
			}
			continue
		}
		if !inSection {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(key) == "password" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
