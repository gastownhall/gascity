package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/telemetry"
)

// Controller token reuse for http scopes (gastownhall/gascity#10101 item 8).
//
// bd 1.4 runs BEADS_HTTP_TOKEN_COMMAND once per bd process, so every bd the
// controller spawns for an http scope (order dispatch, sweeps, health checks,
// store reads) mints its own token. An idle city makes about 200 mints a
// minute that way, and hosted STS allows 60 per key per minute.
//
// This REVERSES 1.5.3's "gc never resolves or caches a token" for one lane
// only: a controller (gc start's controller or the supervisor) runs the
// operator's token command itself, in gc's own environment, holds the result
// in memory per (host pattern, command), and hands it to its own bd children
// as BEADS_HTTP_TOKEN=<host pattern>=<token>, the first rung of bd's ladder.
// The token goes into the child's environment only: never argv, a file or a
// log. Agent sessions, exec orders, gates and every non-controller gc process
// keep the token command and run it themselves, unchanged.
//
// Reuse window: until the command's reported expiry minus max(10 s, 10% of the
// lifetime). A command that reports no expiry gets bd's own default (60 s).
//
// 401: a bd child that the server answers 401 ("answered 401" in bd's error)
// drops the token it was given. When that token came from the cache, the
// controller mints a fresh one and runs that one child again, once. A token
// minted for this very call is never retried, so a server that refuses every
// token costs one mint and one bd per call, as in 1.5.3, and never loops.
//
// Left exactly as 1.5.3 had them: a Dolt scope, a child whose env carries a
// static BEADS_HTTP_TOKEN (the operator's token wins), a credentials-file-only
// setup (no command, nothing is minted), a malformed command value (bd reports
// it), and a token command that fails (bd runs it again and reports its own
// error).

const (
	httpTokenEnvKey        = "BEADS_HTTP_TOKEN"
	httpTokenCommandEnvKey = "BEADS_HTTP_TOKEN_COMMAND"

	// Mirrors bd 1.4 internal/creds: credCommandTimeout, credDefaultTTL and
	// credExpirySkew.
	httpTokenMintTimeout = 30 * time.Second
	httpTokenDefaultTTL  = 60 * time.Second
	httpTokenMinSkew     = 10 * time.Second
)

// httpTokenMinter runs a token command and returns its stdout.
type httpTokenMinter func(ctx context.Context, dir, command string) ([]byte, error)

type httpTokenKey struct {
	pattern string
	command string
}

type httpTokenEntry struct {
	mu         sync.Mutex // single-flights the mint for this key
	token      string
	reuseUntil time.Time
}

// httpTokenBroker is the controller's in-memory token cache.
type httpTokenBroker struct {
	mint httpTokenMinter
	now  func() time.Time

	mu      sync.Mutex
	entries map[httpTokenKey]*httpTokenEntry
	mints   atomic.Int64
}

func newHTTPTokenBroker(mint httpTokenMinter, now func() time.Time) *httpTokenBroker {
	return &httpTokenBroker{mint: mint, now: now, entries: map[httpTokenKey]*httpTokenEntry{}}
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
func (b *httpTokenBroker) token(ctx context.Context, dir string, key httpTokenKey) (token string, fresh bool, err error) {
	e := b.entry(key)
	e.mu.Lock()
	defer e.mu.Unlock()
	now := b.now()
	if e.token != "" && now.Before(e.reuseUntil) {
		return e.token, false, nil
	}
	e.token, e.reuseUntil = "", time.Time{}
	b.mints.Add(1)
	runCtx, cancel := context.WithTimeout(ctx, httpTokenMintTimeout)
	defer cancel()
	raw, err := b.mint(runCtx, dir, key.command)
	if err != nil {
		telemetry.RecordBeadsHTTPTokenMint(ctx, "error")
		return "", false, err
	}
	token, expiry, err := parseHTTPTokenCommandOutput(raw, now)
	if err != nil {
		telemetry.RecordBeadsHTTPTokenMint(ctx, "error")
		return "", false, err
	}
	telemetry.RecordBeadsHTTPTokenMint(ctx, "ok")
	skew := expiry.Sub(now) / 10
	if skew < httpTokenMinSkew {
		skew = httpTokenMinSkew
	}
	if until := expiry.Add(-skew); now.Before(until) {
		e.token, e.reuseUntil = token, until
	}
	return token, true, nil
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

// controllerHTTPTokens is non-nil only while this process hosts a controller.
var (
	controllerHTTPTokens     atomic.Pointer[httpTokenBroker]
	controllerHTTPTokensMu   sync.Mutex
	controllerHTTPTokensRefs int
)

// enableControllerHTTPTokenReuse turns the reuse on for this process's bd
// children. A controller calls it when it starts and the returned release when
// it stops; the cache dies with the last release.
func enableControllerHTTPTokenReuse() (release func()) {
	controllerHTTPTokensMu.Lock()
	defer controllerHTTPTokensMu.Unlock()
	controllerHTTPTokensRefs++
	if controllerHTTPTokens.Load() == nil {
		controllerHTTPTokens.Store(newHTTPTokenBroker(runHTTPTokenCommand, time.Now))
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			controllerHTTPTokensMu.Lock()
			defer controllerHTTPTokensMu.Unlock()
			controllerHTTPTokensRefs--
			if controllerHTTPTokensRefs <= 0 {
				controllerHTTPTokensRefs = 0
				controllerHTTPTokens.Store(nil)
			}
		})
	}
}

// runHTTPTokenCommand runs the command the way bd 1.4 does (sh -c), in gc's own
// environment. Its stderr is not echoed: a helper's diagnostics can carry
// secrets, and bd reports a failing command itself on the fallback run.
func runHTTPTokenCommand(ctx context.Context, dir, command string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = processEnvSnapshotExcludingNativeDoltOpen()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("http token command failed: %w", err)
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

// controllerHTTPTokenKeyFor reports the (host pattern, command) a child env
// would make bd run, or false when the reuse does not apply to it.
func controllerHTTPTokenKeyFor(env map[string]string) (httpTokenKey, bool) {
	if strings.TrimSpace(env[httpTokenEnvKey]) != "" {
		return httpTokenKey{}, false
	}
	if _, explicit := env[httpTokenEnvKey]; !explicit && strings.TrimSpace(ambientNativeDoltOpenEnv(httpTokenEnvKey)) != "" {
		return httpTokenKey{}, false
	}
	raw := strings.TrimSpace(env[httpTokenCommandEnvKey])
	pattern, command, ok := strings.Cut(raw, "=")
	pattern, command = strings.TrimSpace(pattern), strings.TrimSpace(command)
	if !ok || pattern == "" || command == "" || strings.HasSuffix(pattern, ":") {
		return httpTokenKey{}, false
	}
	return httpTokenKey{pattern: pattern, command: command}, true
}

// bdChildAnswered401 reports bd's refused-credential error (beads v1.4
// wire.ProblemError: "bd serve at <url> answered 401").
func bdChildAnswered401(err error) bool {
	return err != nil && strings.Contains(err.Error(), "answered 401")
}

// withControllerHTTPToken returns build(env), extended so that in a controller
// process each bd child of an http scope with a token command receives the
// cached token. Every other child runs exactly build(env).
func withControllerHTTPToken(ctx context.Context, env map[string]string, build func(map[string]string) beads.CommandRunner) beads.CommandRunner {
	base := build(env)
	broker := controllerHTTPTokens.Load()
	if broker == nil {
		return base
	}
	key, ok := controllerHTTPTokenKeyFor(env)
	if !ok {
		return base
	}
	withToken := func(token string) beads.CommandRunner {
		child := maps.Clone(env)
		child[httpTokenEnvKey] = key.pattern + "=" + token
		return build(child)
	}
	return func(dir, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return base(dir, name, args...)
		}
		token, fresh, err := broker.token(ctx, dir, key)
		if err != nil {
			return base(dir, name, args...)
		}
		out, runErr := withToken(token)(dir, name, args...)
		if !bdChildAnswered401(runErr) {
			return out, runErr
		}
		broker.invalidate(key, token)
		if fresh || ctx.Err() != nil {
			return out, runErr
		}
		retryToken, _, err := broker.token(ctx, dir, key)
		if err != nil || retryToken == token {
			return out, runErr
		}
		return withToken(retryToken)(dir, name, args...)
	}
}
