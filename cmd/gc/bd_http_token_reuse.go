package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/telemetry"
)

// In-process token reuse for http scopes (gastownhall/gascity#10101 item 8).
//
// bd 1.4 runs BEADS_HTTP_TOKEN_COMMAND once per bd process, so every bd gc
// spawns for an http scope mints its own token. An idle city makes about 200
// mints a minute that way, and hosted STS allows 60 per key per minute.
//
// This REVERSES 1.5.3's "gc never resolves or caches a token": a gc process
// that spawns bd for an http scope (the controller and supervisor, and the
// short-lived gc processes orders and hooks run, such as `gc bd`) runs the
// operator's token command itself, holds the result in memory for the life of
// that process, and hands it to its own bd children as
// BEADS_HTTP_TOKEN=<host pattern>=<token>, the first rung of bd's ladder. The
// token goes into a bd child's environment only: never argv, a file, a log,
// or the environment of a script, agent session or gate. Sessions, exec-order
// scripts and gates keep the token command and pass it on unchanged; a gc
// process those start does its own reuse.
//
// Applies only when all of these hold for the child, else the child runs
// exactly as in 1.5.3:
//   - the child is bd, and reuse is not switched off
//     (GC_BEADS_HTTP_TOKEN_REUSE=off; carried explicitly into the gc
//     processes exec orders, condition checks, hooks, API slings and gates
//     start, reaching sessions through passthroughEnv, and kept by a
//     generated supervisor unit; see projectHTTPTokenReuseSwitch);
//   - it is not a `gc bd ... --watch`, which outlives the cached token;
//   - its scope (BEADS_DIR, else <dir>/.beads) selects the http backend;
//   - no static BEADS_HTTP_TOKEN is in its env map or gc's environment;
//   - BEADS_HTTP_TOKEN_COMMAND is a well-formed host[:port]=command whose
//     pattern names the scope's target (BEADS_SERVER_URL, else
//     .beads/http_target.json), matched as bd 1.4 does (caHostMatches; an
//     internationalized host is left to bd).
//
// Cache key: (child dir, host pattern, command). bd runs the command in the
// child's cwd, so different scopes may mint different tokens. The command runs
// through sh -c in the child's dir with gc's own environment (which carries
// the operator's BEADS_CLOUD_SCOPES and every other variable the command
// reads), with bd's 30 s timeout and the bd runner's process-tree kill. A
// token is reused until its reported expiry minus max(10 s, 10% of its
// lifetime); one that reports no expiry lives bd's default 60 s.
//
// A failed mint is logged (host pattern and exit status only; never the
// command, its output or a token) and remembered for httpTokenFailureBackoff:
// during it children run as in 1.5.3 and gc does not run the command.
//
// 401: a child whose bd output (stdout JSON or stderr) says "answered 401"
// drops the token it was given. A read-only bd command given a cached token is
// re-run once with a fresh one. A write, or a command given a freshly minted
// token, is not retried and fails as in 1.5.3, so nothing loops and no write is
// ever applied twice.

const (
	httpTokenEnvKey        = "BEADS_HTTP_TOKEN"
	httpTokenCommandEnvKey = "BEADS_HTTP_TOKEN_COMMAND"
	httpTokenReuseSwitch   = "GC_BEADS_HTTP_TOKEN_REUSE"

	// Mirrors bd 1.4 internal/creds: credCommandTimeout, credDefaultTTL and
	// credExpirySkew.
	httpTokenMintTimeout = 30 * time.Second
	httpTokenDefaultTTL  = 60 * time.Second
	httpTokenMinSkew     = 10 * time.Second

	// httpTokenFailureBackoff is how long a failed mint leaves the command to
	// bd before gc tries again.
	httpTokenFailureBackoff = 20 * time.Second
)

// errHTTPTokenBackoff reports a mint skipped because the last one failed.
var errHTTPTokenBackoff = errors.New("http token command failed recently")

// httpTokenMinter runs a token command in dir and returns its stdout.
type httpTokenMinter func(ctx context.Context, dir, command string) ([]byte, error)

type httpTokenKey struct {
	dir     string
	pattern string
	command string
}

type httpTokenEntry struct {
	mu          sync.Mutex // single-flights the mint for this key
	token       string
	reuseUntil  time.Time
	failedUntil time.Time
}

// httpTokenBroker is a process's in-memory token cache.
type httpTokenBroker struct {
	mint httpTokenMinter
	now  func() time.Time
	logf func(format string, args ...any)

	mu      sync.Mutex
	entries map[httpTokenKey]*httpTokenEntry
	mints   atomic.Int64
}

func newHTTPTokenBroker(mint httpTokenMinter, now func() time.Time) *httpTokenBroker {
	return &httpTokenBroker{mint: mint, now: now, logf: log.Printf, entries: map[httpTokenKey]*httpTokenEntry{}}
}

// Mints reports how many times this broker ran a token command.
func (b *httpTokenBroker) Mints() int64 { return b.mints.Load() }

func (b *httpTokenBroker) entry(key httpTokenKey) *httpTokenEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[key]
	if !ok {
		e = &httpTokenEntry{}
		b.entries[key] = e
	}
	return e
}

// token returns the cached token for key, or mints one. fresh reports that this
// call minted it.
func (b *httpTokenBroker) token(ctx context.Context, key httpTokenKey) (token string, fresh bool, err error) {
	e := b.entry(key)
	e.mu.Lock()
	defer e.mu.Unlock()
	now := b.now()
	if e.token != "" && now.Before(e.reuseUntil) {
		return e.token, false, nil
	}
	if now.Before(e.failedUntil) {
		return "", false, errHTTPTokenBackoff
	}
	e.token, e.reuseUntil = "", time.Time{}
	b.mints.Add(1)
	runCtx, cancel := context.WithTimeout(ctx, httpTokenMintTimeout)
	defer cancel()
	raw, err := b.mint(runCtx, key.dir, key.command)
	if err == nil {
		var expiry time.Time
		token, expiry, err = parseHTTPTokenCommandOutput(raw, now)
		if err == nil {
			telemetry.RecordBeadsHTTPTokenMint(ctx, "ok")
			skew := expiry.Sub(now) / 10
			if skew < httpTokenMinSkew {
				skew = httpTokenMinSkew
			}
			if until := expiry.Add(-skew); now.Before(until) {
				e.token, e.reuseUntil = token, until
			}
			e.failedUntil = time.Time{}
			return token, true, nil
		}
	}
	telemetry.RecordBeadsHTTPTokenMint(ctx, "error")
	e.failedUntil = now.Add(httpTokenFailureBackoff)
	if b.logf != nil {
		b.logf("gc: beads http token command for %s failed: %v; bd runs it itself for the next %s", key.pattern, err, httpTokenFailureBackoff)
	}
	return "", false, err
}

// invalidate drops key's cached token when it is still the one a child was
// refused with; a token another child already re-minted stays.
func (b *httpTokenBroker) invalidate(key httpTokenKey, token string) {
	e := b.entry(key)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.token == token {
		e.token, e.reuseUntil = "", time.Time{}
	}
}

// processHTTPTokens is this process's broker. Tests swap it.
var processHTTPTokens atomic.Pointer[httpTokenBroker]

func init() {
	processHTTPTokens.Store(newHTTPTokenBroker(runHTTPTokenCommand, time.Now))
}

func activeHTTPTokenBroker() *httpTokenBroker {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(httpTokenReuseSwitch)), "off") {
		return nil
	}
	return processHTTPTokens.Load()
}

// runHTTPTokenCommand runs the command the way bd 1.4 does (sh -c in the
// child's dir), in gc's own environment, with the bd runner's process-tree
// kill. Its stderr is discarded: a helper's diagnostics can carry secrets, and
// bd reports a failing command itself once gc steps aside.
func runHTTPTokenCommand(ctx context.Context, dir, command string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = processEnvSnapshotExcludingNativeDoltOpen()
	beads.PrepareCommandTreeKill(cmd)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("http token command: %w", ctxErr)
		}
		return nil, fmt.Errorf("http token command: %w", err)
	}
	return stdout.Bytes(), nil
}

// parseHTTPTokenCommandOutput reads bd 1.4's token-command contract
// (internal/creds parseCredential): a JSON envelope with token or access_token
// and expirationTimestamp (RFC 3339) or expires_in (seconds), or a bare token.
// An envelope with no expiry, or a bare token, lives httpTokenDefaultTTL. No
// error echoes the output.
func parseHTTPTokenCommandOutput(raw []byte, now time.Time) (string, time.Time, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", time.Time{}, errors.New("http token command produced no output")
	}
	expiry := now.Add(httpTokenDefaultTTL)
	if trimmed[0] == '{' {
		var env struct {
			Token               string `json:"token"`
			AccessToken         string `json:"access_token"` //nolint:gosec // wire field name, not a secret
			ExpirationTimestamp string `json:"expirationTimestamp"`
			ExpiresIn           int64  `json:"expires_in"`
		}
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return "", time.Time{}, errors.New("http token command returned unparseable JSON")
		}
		token := env.Token
		if token == "" {
			token = env.AccessToken
		}
		if token == "" {
			return "", time.Time{}, errors.New("http token command JSON has no token/access_token field")
		}
		switch {
		case env.ExpirationTimestamp != "":
			if t, err := time.Parse(time.RFC3339, env.ExpirationTimestamp); err == nil {
				expiry = t
			}
		case env.ExpiresIn > 0:
			expiry = now.Add(time.Duration(env.ExpiresIn) * time.Second)
		}
		return token, expiry, nil
	}
	bare := string(trimmed)
	if strings.ContainsAny(bare, " \t\r\n") {
		return "", time.Time{}, errors.New("http token command output is not a bare token")
	}
	return bare, expiry, nil
}

// httpTokenKeyFor reports the token command a bd child in dir with env would
// run, or false when the reuse does not apply to that child.
func httpTokenKeyFor(dir string, env map[string]string) (httpTokenKey, bool) {
	if strings.TrimSpace(env[httpTokenEnvKey]) != "" {
		return httpTokenKey{}, false
	}
	if _, explicit := env[httpTokenEnvKey]; !explicit && strings.TrimSpace(ambientNativeDoltOpenEnv(httpTokenEnvKey)) != "" {
		return httpTokenKey{}, false
	}
	pattern, command, ok := parseHTTPTokenCommandValue(env[httpTokenCommandEnvKey])
	if !ok {
		return httpTokenKey{}, false
	}
	beadsDir := strings.TrimSpace(env["BEADS_DIR"])
	if beadsDir == "" {
		beadsDir = filepath.Join(dir, ".beads")
	} else if !filepath.IsAbs(beadsDir) {
		beadsDir = filepath.Join(dir, beadsDir)
	}
	backend, found, err := contract.ReadMetadataBackend(fsys.OSFS{}, filepath.Join(beadsDir, "metadata.json"))
	if err != nil || !found || !contract.IsHTTPBackend(backend) {
		return httpTokenKey{}, false
	}
	target, ok := httpScopeTargetURL(beadsDir, env)
	if !ok || !httpTokenPatternMatches(pattern, target) {
		return httpTokenKey{}, false
	}
	return httpTokenKey{dir: dir, pattern: pattern, command: command}, true
}

// parseHTTPTokenCommandValue splits "host[:port]=command" on its first "=" and
// validates the pattern as bd 1.4 parseScopedEnv does. A value bd would refuse
// is left to bd, which reports it.
func parseHTTPTokenCommandValue(raw string) (pattern, command string, ok bool) {
	pattern, command, found := strings.Cut(strings.TrimSpace(raw), "=")
	pattern, command = strings.TrimSpace(pattern), strings.TrimSpace(command)
	if !found || pattern == "" || command == "" || strings.HasSuffix(pattern, ":") {
		return "", "", false
	}
	if _, _, valid := splitHTTPTokenHostPort(pattern, ""); !valid {
		return "", "", false
	}
	return pattern, command, true
}

// httpScopeTargetURL is the server bd would dial for the scope: BEADS_SERVER_URL
// when set, else the url in the scope's http_target.json.
func httpScopeTargetURL(beadsDir string, env map[string]string) (*url.URL, bool) {
	raw := strings.TrimSpace(env["BEADS_SERVER_URL"])
	if _, explicit := env["BEADS_SERVER_URL"]; !explicit && raw == "" {
		raw = strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_SERVER_URL"))
	}
	if raw == "" {
		data, err := os.ReadFile(filepath.Join(beadsDir, "http_target.json"))
		if err != nil {
			return nil, false
		}
		var sidecar struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(data, &sidecar) != nil {
			return nil, false
		}
		raw = strings.TrimSpace(sidecar.URL)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, false
	}
	return u, true
}

// httpTokenPatternMatches is bd 1.4's caHostMatches: a pattern with no port
// names the host on any port, one with a port names that host:port, with the
// target's port defaulted from its scheme.
func httpTokenPatternMatches(pattern string, target *url.URL) bool {
	pHost, pPort, ok := splitHTTPTokenHostPort(pattern, "")
	if !ok || target == nil {
		return false
	}
	tHost, tPort, ok := splitHTTPTokenHostPort(target.Host, target.Scheme)
	if !ok || pHost == "" || pHost != tHost {
		return false
	}
	return pPort == "" || pPort == tPort
}

// splitHTTPTokenHostPort is bd 1.4's splitCAHostPort restricted to ASCII
// hosts: an internationalized name is reported invalid here, so gc leaves that
// child to bd instead of guessing its IDNA form.
func splitHTTPTokenHostPort(hostport, scheme string) (host, port string, ok bool) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", "", false
	}
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		host, port = h, p
	} else if strings.HasPrefix(hostport, "[") && strings.HasSuffix(hostport, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
	} else {
		host = hostport
	}
	host = strings.TrimSuffix(host, ".")
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return "", "", false
	}
	if net.ParseIP(host) == nil {
		for _, r := range host {
			valid := r == '-' || r == '.' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
			if !valid {
				return "", "", false
			}
		}
	}
	host = strings.ToLower(host)
	if port == "" {
		switch strings.ToLower(scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return host, port, true
}

// bdChildAnswered401 reports bd's refused-credential error (beads v1.4
// wire.ProblemError: "bd serve at <url> answered 401"). A --json command puts
// it only in its stdout JSON; others put it on stderr, which the runner folds
// into err.
func bdChildAnswered401(out []byte, err error) bool {
	if err == nil {
		return false
	}
	const marker = "answered 401"
	return bytes.Contains(out, []byte(marker)) || strings.Contains(err.Error(), marker)
}

// bdReadOnlyCommands are the bd subcommands safe to re-run after a 401: they
// change nothing on the server. Anything else is treated as a write.
var bdReadOnlyCommands = map[string]bool{
	"list": true, "ready": true, "show": true, "query": true, "search": true,
	"count": true, "stats": true, "status": true, "blocked": true, "info": true,
	"version": true, "types": true,
	"dep tree": true, "dep list": true, "gate list": true, "config get": true,
	"label list": true, "label list-all": true,
}

// bdCommandIsReadOnly reports whether args name a read-only bd subcommand.
// The verb is found past bd's global flags (bdRelocatedClassVerb), so a global
// flag's value is never read as the verb. An unrecognized bare flag before the
// verb (one with no =value, whose value it cannot tell from the verb) makes the
// command a write; an unrecognized --flag=value is stepped over. A compound verb's second word must follow it
// directly. `ready --claim` claims the work it lists, so it is a write.
func bdCommandIsReadOnly(args []string) bool {
	verb, rest, ok := bdRelocatedClassVerb(args)
	if !ok {
		return false
	}
	switch verb {
	case "dep", "gate", "config", "label":
		return len(rest) > 0 && bdReadOnlyCommands[verb+" "+rest[0]]
	case "ready":
		for _, arg := range rest {
			if arg == "--" {
				break
			}
			// Recognizes the claim flag only to refuse a retry; it never
			// builds one (TestClaimCASStaysOnTheWorkerPullPath).
			name, _, _ := strings.Cut(arg, "=")
			if flag, long := strings.CutPrefix(name, "--"); long && flag == "claim" {
				return false
			}
		}
	}
	return bdReadOnlyCommands[verb]
}

// bdArgsRequestWatch reports whether a bd command asks to keep running and
// re-read: --watch, -w (alone or in a bundle of shorthands such as -rw), or
// --follow (`bd events tail --follow`, a long poll). Such a command outlives a
// cached token, which bd 1.4 cannot refresh when it arrives as a fixed
// BEADS_HTTP_TOKEN, so it keeps the token command and refreshes on its own.
// Over-matching only costs the reuse, so any single-dash token holding a w
// counts.
func bdArgsRequestWatch(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		name, value, hasValue := strings.Cut(arg, "=")
		switch {
		case name == "--watch" || name == "--follow" || name == "-w":
			if !hasValue {
				return true
			}
			if on, err := strconv.ParseBool(value); err != nil || on {
				return true
			}
		case len(arg) > 1 && arg[0] == '-' && arg[1] != '-' && strings.ContainsRune(arg[1:], 'w'):
			return true
		}
	}
	return false
}

// projectHTTPTokenReuseSwitch carries the operator's GC_BEADS_HTTP_TOKEN_REUSE
// from gc's own environment into env when env sets none. The name contains
// TOKEN, so execenv.FilterInherited strips it from every child that does not
// carry it explicitly, and a gc process an order or its condition check starts
// would keep minting with the switch off. An explicit value in env wins.
// Agent sessions need no projection: passthroughEnv carries every GC_* key at
// the lowest layer, so a workspace or agent [env] value overrides it.
func projectHTTPTokenReuseSwitch(env map[string]string) {
	if env == nil || strings.TrimSpace(env[httpTokenReuseSwitch]) != "" {
		return
	}
	if value := strings.TrimSpace(os.Getenv(httpTokenReuseSwitch)); value != "" {
		env[httpTokenReuseSwitch] = value
	}
}

// withHTTPTokenReuse returns build(env), extended so each bd child of an http
// scope with a token command receives this process's cached token. Every
// other child runs exactly build(env).
func withHTTPTokenReuse(ctx context.Context, env map[string]string, build func(map[string]string) beads.CommandRunner) beads.CommandRunner {
	base := build(env)
	if strings.TrimSpace(env[httpTokenCommandEnvKey]) == "" {
		return base
	}
	withToken := func(key httpTokenKey, token string) beads.CommandRunner {
		child := maps.Clone(env)
		child[httpTokenEnvKey] = key.pattern + "=" + token
		return build(child)
	}
	return func(dir, name string, args ...string) ([]byte, error) {
		broker := activeHTTPTokenBroker()
		if name != "bd" || broker == nil {
			return base(dir, name, args...)
		}
		key, ok := httpTokenKeyFor(dir, env)
		if !ok {
			return base(dir, name, args...)
		}
		token, fresh, err := broker.token(ctx, key)
		if err != nil {
			return base(dir, name, args...)
		}
		out, runErr := withToken(key, token)(dir, name, args...)
		if !bdChildAnswered401(out, runErr) {
			return out, runErr
		}
		broker.invalidate(key, token)
		if fresh || ctx.Err() != nil || !bdCommandIsReadOnly(args) {
			return out, runErr
		}
		retryToken, _, err := broker.token(ctx, key)
		if err != nil || retryToken == token {
			return out, runErr
		}
		return withToken(key, retryToken)(dir, name, args...)
	}
}

// httpTokenEnvForBdCommand adds this process's cached token to the environment
// of a bd command gc runs directly (the `gc bd` passthrough), under the same
// conditions as withHTTPTokenReuse. The passthrough streams bd's output to the
// caller, so it is never retried; its process exits with it, and the cache
// with it.
func httpTokenEnvForBdCommand(ctx context.Context, dir string, environ []string) []string {
	broker := activeHTTPTokenBroker()
	if broker == nil {
		return environ
	}
	env := make(map[string]string, len(environ))
	for _, entry := range environ {
		if key, value, ok := strings.Cut(entry, "="); ok {
			env[key] = value
		}
	}
	if _, set := env[httpTokenEnvKey]; !set {
		// The command's env is complete: an absent key is absent for bd too,
		// so gc's own environment must not veto the reuse here.
		env[httpTokenEnvKey] = ""
	}
	key, ok := httpTokenKeyFor(dir, env)
	if !ok {
		return environ
	}
	token, _, err := broker.token(ctx, key)
	if err != nil {
		return environ
	}
	return withEnvValue(environ, httpTokenEnvKey, key.pattern+"="+token)
}
