package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/orders"
)

// fakeHTTPTokenMinter stands in for the operator's token command.
type fakeHTTPTokenMinter struct {
	mu       sync.Mutex
	calls    int
	commands []string
	dirs     []string
	outputs  []string // one per call; the last repeats
	err      error
}

func (f *fakeHTTPTokenMinter) mint(_ context.Context, dir, command string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.commands = append(f.commands, command)
	f.dirs = append(f.dirs, dir)
	if f.err != nil {
		return nil, f.err
	}
	i := f.calls - 1
	if i >= len(f.outputs) {
		i = len(f.outputs) - 1
	}
	return []byte(f.outputs[i]), nil
}

func (f *fakeHTTPTokenMinter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// recordingBdBuild captures the env each spawned child would receive.
type recordingBdBuild struct {
	mu    sync.Mutex
	envs  []map[string]string
	args  [][]string
	reply func(env map[string]string, args []string) ([]byte, error)
}

func (r *recordingBdBuild) build(env map[string]string) beads.CommandRunner {
	return func(_, _ string, args ...string) ([]byte, error) {
		r.mu.Lock()
		copied := make(map[string]string, len(env))
		for k, v := range env {
			copied[k] = v
		}
		r.envs = append(r.envs, copied)
		r.args = append(r.args, append([]string(nil), args...))
		reply := r.reply
		r.mu.Unlock()
		if reply != nil {
			return reply(copied, args)
		}
		return []byte("[]"), nil
	}
}

func (r *recordingBdBuild) children() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.envs)
}

type httpTokenLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *httpTokenLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func installTestHTTPTokenBroker(t *testing.T, minter *fakeHTTPTokenMinter, clock *fakeClock) (*httpTokenBroker, *httpTokenLog) {
	t.Helper()
	t.Setenv(httpTokenReuseSwitch, "")
	broker := newHTTPTokenBroker(minter.mint, clock.now)
	logs := &httpTokenLog{}
	broker.logf = logs.logf
	prev := processHTTPTokens.Swap(broker)
	t.Cleanup(func() { processHTTPTokens.Store(prev) })
	return broker, logs
}

func newTestClock() *fakeClock { return &fakeClock{t: time.Unix(1_700_000_000, 0)} }

// makeHTTPScope writes an http scope connected to targetURL.
func makeHTTPScope(t *testing.T, targetURL string) string {
	t.Helper()
	scope := t.TempDir()
	writeHTTPScopeMetadata(t, scope)
	sidecar := fmt.Sprintf(`{"url":%q}`, targetURL)
	if err := os.WriteFile(filepath.Join(scope, ".beads", "http_target.json"), []byte(sidecar), 0o600); err != nil {
		t.Fatal(err)
	}
	return scope
}

const testTokenCommand = "mint-token --scope beads:all"

func httpScopeChildEnv(scope string) map[string]string {
	return map[string]string{
		"BEADS_DIR":                filepath.Join(scope, ".beads"),
		"BEADS_HTTP_TOKEN_COMMAND": "beads.example.com=" + testTokenCommand,
	}
}

func TestHTTPTokenReuseMintsOnceForManyChildren(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok-1","expires_in":90}`}}
	clock := newTestClock()
	broker, _ := installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	env := httpScopeChildEnv(scope)

	runner := withHTTPTokenReuse(context.Background(), env, rec.build)
	const children = 50
	var wg sync.WaitGroup
	for i := 0; i < children; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := runner(scope, "bd", "list", "--json"); err != nil {
				t.Errorf("child: %v", err)
			}
		}()
	}
	wg.Wait()
	for i := 0; i < children; i++ {
		clock.advance(time.Second)
		if _, err := runner(scope, "bd", "ready", "--json"); err != nil {
			t.Fatalf("child: %v", err)
		}
	}

	if got := minter.count(); got != 1 {
		t.Fatalf("token command ran %d times for %d children, want 1", got, 2*children)
	}
	if got := broker.Mints(); got != 1 {
		t.Fatalf("mint counter = %d, want 1", got)
	}
	if rec.children() != 2*children {
		t.Fatalf("children spawned = %d, want %d", rec.children(), 2*children)
	}
	for i, childEnv := range rec.envs {
		if got := childEnv["BEADS_HTTP_TOKEN"]; got != "beads.example.com=tok-1" {
			t.Fatalf("child %d BEADS_HTTP_TOKEN = %q, want host-scoped cached token", i, got)
		}
		if got := childEnv["BEADS_HTTP_TOKEN_COMMAND"]; got != env["BEADS_HTTP_TOKEN_COMMAND"] {
			t.Fatalf("child %d BEADS_HTTP_TOKEN_COMMAND changed to %q", i, got)
		}
		for _, arg := range rec.args[i] {
			if strings.Contains(arg, "tok-1") {
				t.Fatalf("child %d argv carries the token: %q", i, rec.args[i])
			}
		}
	}
	if minter.commands[0] != testTokenCommand || minter.dirs[0] != scope {
		t.Fatalf("minted %q in %q, want the command half in the child's dir", minter.commands[0], minter.dirs[0])
	}
	// The caller's map is never written: each child gets its own copy.
	if _, ok := env["BEADS_HTTP_TOKEN"]; ok {
		t.Fatal("the caller's env map was mutated")
	}
}

func TestHTTPTokenReuseRemintsBeforeExpiry(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{
		`{"access_token":"tok-1","expires_in":90}`,
		`{"token":"tok-2","expirationTimestamp":"2099-01-01T00:00:00Z"}`,
	}}
	clock := newTestClock()
	installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	runner := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scope), rec.build)

	mustRun := func() {
		t.Helper()
		if _, err := runner(scope, "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	mustRun()
	// 90 s lifetime, margin max(10 s, 9 s) = 10 s: reused through 79 s.
	clock.advance(79 * time.Second)
	mustRun()
	if got := minter.count(); got != 1 {
		t.Fatalf("mints at 79 s = %d, want 1", got)
	}
	clock.advance(time.Second)
	mustRun()
	if got := minter.count(); got != 2 {
		t.Fatalf("mints at 80 s = %d, want 2 (inside the safety margin)", got)
	}
	if got := rec.envs[2]["BEADS_HTTP_TOKEN"]; got != "beads.example.com=tok-2" {
		t.Fatalf("after re-mint BEADS_HTTP_TOKEN = %q", got)
	}
}

func TestHTTPTokenReuseBareTokenUsesDefaultTTL(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"bare-token\n"}}
	clock := newTestClock()
	installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	runner := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scope), rec.build)
	for i := 0; i < 3; i++ {
		if _, err := runner(scope, "bd", "list"); err != nil {
			t.Fatal(err)
		}
		clock.advance(20 * time.Second)
	}
	// 60 s default lifetime, 10 s margin: children at 0, 20 and 40 s share it.
	if got := minter.count(); got != 1 {
		t.Fatalf("mints = %d, want 1", got)
	}
	if got := rec.envs[0]["BEADS_HTTP_TOKEN"]; got != "beads.example.com=bare-token" {
		t.Fatalf("BEADS_HTTP_TOKEN = %q", got)
	}
}

func TestHTTPTokenReuseCacheIsPerScopeDir(t *testing.T) {
	scopeA := makeHTTPScope(t, "https://beads.example.com")
	scopeB := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok-a", "tok-b"}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	recA, recB := &recordingBdBuild{}, &recordingBdBuild{}
	runA := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scopeA), recA.build)
	runB := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scopeB), recB.build)
	for i := 0; i < 3; i++ {
		if _, err := runA(scopeA, "bd", "list"); err != nil {
			t.Fatal(err)
		}
		if _, err := runB(scopeB, "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints = %d, want one per scope dir", got)
	}
	if recA.envs[2]["BEADS_HTTP_TOKEN"] != "beads.example.com=tok-a" || recB.envs[2]["BEADS_HTTP_TOKEN"] != "beads.example.com=tok-b" {
		t.Fatalf("scopes shared a token: %q / %q", recA.envs[2]["BEADS_HTTP_TOKEN"], recB.envs[2]["BEADS_HTTP_TOKEN"])
	}
}

const bdOtelNag = "warning: BD_OTEL_* environment variables are deprecated. Replace with BD_OTEL_ENABLED=true plus the standard OpenTelemetry SDK variables. Translated for this run: BD_OTEL_METRICS_URL -> OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"

// writeFakeBd writes a bd that answers like bd 1.4.0 against a server that
// refuses every bearer listed in <dir>/revoked: a --json command prints the
// 401 only in its stdout JSON envelope, and stderr carries just the BD_OTEL
// deprecation nag. Every run appends its first argument to <dir>/runs.
func writeFakeBd(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/bin/sh
echo '` + bdOtelNag + `' >&2
echo "$1" >> '` + filepath.Join(dir, "runs") + `'
tok=${BEADS_HTTP_TOKEN#*=}
if grep -qx "$tok" '` + filepath.Join(dir, "revoked") + `' 2>/dev/null; then
  printf '{\n  "error": "getContext: bd serve at https://beads.example.com answered 401 unauthorized: a valid bearer token is required (credential from BEADS_HTTP_TOKEN)",\n  "schema_version": 1\n}\n'
  exit 1
fi
echo '[]'
`
	path := filepath.Join(dir, "fakebd")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func revokeToken(t *testing.T, dir, token string) {
	t.Helper()
	path := filepath.Join(dir, "revoked")
	existing, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(existing, []byte(token+"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fakeBdRuns(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "runs"))
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "\n")
}

func TestHTTPTokenReuseRetriesReadOnce401InStdoutJSON(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	env := httpScopeChildEnv(scope)
	env["BD_BIN"] = writeFakeBd(t, scope)
	minter := &fakeHTTPTokenMinter{outputs: []string{
		`{"access_token":"tok-1","expires_in":3600}`,
		`{"access_token":"tok-2","expires_in":3600}`,
	}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	runner := withHTTPTokenReuse(context.Background(), env, beads.ExecCommandRunnerWithEnv)

	if _, err := runner(scope, "bd", "ready", "--json"); err != nil {
		t.Fatalf("first child: %v", err)
	}
	// The server revokes tok-1 well inside its lifetime.
	revokeToken(t, scope, "tok-1")
	if _, err := runner(scope, "bd", "ready", "--json"); err != nil {
		t.Fatalf("a read given a cached token refused with 401 should re-mint and retry once: %v", err)
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints = %d, want 2", got)
	}
	if got := fakeBdRuns(t, scope); got != 3 {
		t.Fatalf("bd runs = %d, want 3 (ok, 401, retry)", got)
	}
	// The re-minted token is cached for later children.
	if _, err := runner(scope, "bd", "list", "--json"); err != nil {
		t.Fatal(err)
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints after recovery = %d, want 2", got)
	}
}

func TestHTTPTokenReuseNeverRetriesAWriteAfter401(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	env := httpScopeChildEnv(scope)
	env["BD_BIN"] = writeFakeBd(t, scope)
	minter := &fakeHTTPTokenMinter{outputs: []string{
		`{"access_token":"tok-1","expires_in":3600}`,
		`{"access_token":"tok-2","expires_in":3600}`,
	}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	runner := withHTTPTokenReuse(context.Background(), env, beads.ExecCommandRunnerWithEnv)

	if _, err := runner(scope, "bd", "list", "--json"); err != nil {
		t.Fatal(err)
	}
	revokeToken(t, scope, "tok-1")
	_, err := runner(scope, "bd", "create", "--json", "title")
	if err == nil {
		t.Fatal("a write refused with 401 must fail as in 1.5.3")
	}
	if got := fakeBdRuns(t, scope); got != 2 {
		t.Fatalf("bd runs = %d, want 2: a write is never re-run", got)
	}
	if got := minter.count(); got != 1 {
		t.Fatalf("mints = %d, want 1 (no re-mint for the write itself)", got)
	}
	// The refused token was dropped, so the next child gets a fresh one.
	if _, err := runner(scope, "bd", "update", "--json", "x"); err != nil {
		t.Fatalf("next child: %v", err)
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints = %d, want 2", got)
	}
}

func TestHTTPTokenReuseDoesNotLoopOnPersistent401(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok","expires_in":3600}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	// stderr-shaped 401 (a non --json command): the runner folds it into err.
	rec := &recordingBdBuild{reply: func(map[string]string, []string) ([]byte, error) {
		return nil, errors.New("exit status 1: " + bdOtelNag + "\nError: list: bd serve at https://beads.example.com answered 401 unauthenticated (credential from BEADS_HTTP_TOKEN)")
	}}
	runner := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scope), rec.build)

	_, err := runner(scope, "bd", "list")
	if err == nil || !strings.Contains(err.Error(), "answered 401") {
		t.Fatalf("err = %v, want the child's 401", err)
	}
	if got := rec.children(); got != 1 {
		t.Fatalf("children after fresh-token 401 = %d, want 1", got)
	}
	_, err = runner(scope, "bd", "list")
	if err == nil {
		t.Fatal("want 401")
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints = %d, want 2", got)
	}
	if got := rec.children(); got != 2 {
		t.Fatalf("children = %d, want 2", got)
	}
}

func TestHTTPTokenReuseLeavesOtherChildrenUnchanged(t *testing.T) {
	httpScope := makeHTTPScope(t, "https://beads.example.com:8443")
	doltScope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(doltScope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(doltScope, ".beads", "metadata.json"), []byte(`{"backend":"dolt"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(doltScope, ".beads", "http_target.json"), []byte(`{"url":"https://beads.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	noSidecar := t.TempDir()
	writeHTTPScopeMetadata(t, noSidecar)
	withDir := func(scope string, kv ...string) map[string]string {
		env := map[string]string{"BEADS_DIR": filepath.Join(scope, ".beads")}
		for i := 0; i+1 < len(kv); i += 2 {
			env[kv[i]] = kv[i+1]
		}
		return env
	}
	cmd := "BEADS_HTTP_TOKEN_COMMAND"
	cases := map[string]struct {
		dir string
		env map[string]string
	}{
		"dolt scope without command": {doltScope, withDir(doltScope, "GC_DOLT_PORT", "3307")},
		"dolt scope with command":    {doltScope, withDir(doltScope, cmd, "beads.example.com=mint")},
		"http scope without sidecar": {noSidecar, withDir(noSidecar, cmd, "beads.example.com=mint")},
		"static token wins":          {httpScope, withDir(httpScope, "BEADS_HTTP_TOKEN", "beads.example.com=static", cmd, "beads.example.com=mint")},
		"credentials file only":      {httpScope, withDir(httpScope, "BEADS_CREDENTIALS_FILE", "/home/op/.config/beads/credentials")},
		"unscoped command":           {httpScope, withDir(httpScope, cmd, "mint-token")},
		"pattern with empty port":    {httpScope, withDir(httpScope, cmd, "beads.example.com:=mint")},
		"pattern not a host":         {httpScope, withDir(httpScope, cmd, "beads example=mint")},
		"pattern for another host":   {httpScope, withDir(httpScope, cmd, "other.example.com=mint")},
		"pattern for another port":   {httpScope, withDir(httpScope, cmd, "beads.example.com:443=mint")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
			installTestHTTPTokenBroker(t, minter, newTestClock())
			rec := &recordingBdBuild{}
			runner := withHTTPTokenReuse(context.Background(), tc.env, rec.build)
			if _, err := runner(tc.dir, "bd", "list"); err != nil {
				t.Fatal(err)
			}
			if minter.count() != 0 {
				t.Fatalf("token command ran %d times", minter.count())
			}
			if fmt.Sprint(rec.envs[0]) != fmt.Sprint(tc.env) {
				t.Fatalf("child env = %v, want unchanged %v", rec.envs[0], tc.env)
			}
		})
	}
}

func TestHTTPTokenReusePortPatternsMatchLikeBd(t *testing.T) {
	cases := []struct {
		target, pattern string
		want            bool
	}{
		{"https://beads.example.com", "beads.example.com", true},
		{"https://beads.example.com", "beads.example.com:443", true},
		{"https://beads.example.com:8443", "beads.example.com", true},
		{"https://beads.example.com:8443", "beads.example.com:8443", true},
		{"https://beads.example.com:8443", "beads.example.com:443", false},
		{"http://127.0.0.1:7777", "127.0.0.1:7777", true},
		{"http://[::1]:7777", "[::1]:7777", true},
		{"https://Beads.Example.com.", "beads.example.com", true},
		{"https://beads.example.com", "evil.example.com", false},
	}
	for _, tc := range cases {
		scope := makeHTTPScope(t, tc.target)
		env := map[string]string{"BEADS_HTTP_TOKEN_COMMAND": tc.pattern + "=mint"}
		_, got := httpTokenKeyFor(scope, env)
		if got != tc.want {
			t.Errorf("target %s pattern %s: eligible = %v, want %v", tc.target, tc.pattern, got, tc.want)
		}
	}
}

func TestHTTPTokenReuseHonorsAmbientStaticToken(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	t.Setenv("BEADS_HTTP_TOKEN", "beads.example.com=static")
	rec := &recordingBdBuild{}
	env := httpScopeChildEnv(scope)
	runner := withHTTPTokenReuse(context.Background(), env, rec.build)
	if _, err := runner(scope, "bd", "list"); err != nil {
		t.Fatal(err)
	}
	if minter.count() != 0 {
		t.Fatal("minted although gc's environment carries a static BEADS_HTTP_TOKEN")
	}
	if _, ok := rec.envs[0]["BEADS_HTTP_TOKEN"]; ok {
		t.Fatal("overrode the operator's static token")
	}
}

func TestHTTPTokenReuseSwitchOff(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	t.Setenv(httpTokenReuseSwitch, "off")
	rec := &recordingBdBuild{}
	runner := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scope), rec.build)
	if _, err := runner(scope, "bd", "list"); err != nil {
		t.Fatal(err)
	}
	if minter.count() != 0 {
		t.Fatal("minted with GC_BEADS_HTTP_TOKEN_REUSE=off")
	}
}

func TestHTTPTokenReuseOnlyForBd(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	rec := &recordingBdBuild{}
	runner := withHTTPTokenReuse(context.Background(), httpScopeChildEnv(scope), rec.build)
	if _, err := runner(scope, "sh", "-c", "true"); err != nil {
		t.Fatal(err)
	}
	if minter.count() != 0 {
		t.Fatal("a non-bd child minted a token")
	}
	if _, ok := rec.envs[0]["BEADS_HTTP_TOKEN"]; ok {
		t.Fatal("a non-bd child received the token")
	}
}

func TestHTTPTokenReuseMintFailureBacksOffToBd(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{err: errors.New("exit status 2")}
	clock := newTestClock()
	_, logs := installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	env := httpScopeChildEnv(scope)
	runner := withHTTPTokenReuse(context.Background(), env, rec.build)
	for i := 0; i < 5; i++ {
		if _, err := runner(scope, "bd", "list"); err != nil {
			t.Fatal(err)
		}
		clock.advance(time.Second)
	}
	// One attempt, then the backoff: bd runs the command itself, exactly as
	// 1.5.3, and gc does not.
	if got := minter.count(); got != 1 {
		t.Fatalf("mint attempts inside the backoff = %d, want 1", got)
	}
	for i, childEnv := range rec.envs {
		if fmt.Sprint(childEnv) != fmt.Sprint(env) {
			t.Fatalf("child %d env = %v, want unchanged", i, childEnv)
		}
	}
	clock.advance(httpTokenFailureBackoff)
	if _, err := runner(scope, "bd", "list"); err != nil {
		t.Fatal(err)
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mint attempts after the backoff = %d, want 2", got)
	}
	if len(logs.lines) != 2 {
		t.Fatalf("logged %d failures, want 2: %q", len(logs.lines), logs.lines)
	}
	for _, line := range logs.lines {
		if strings.Contains(line, "mint-token") || !strings.Contains(line, "beads.example.com") {
			t.Fatalf("failure log %q must name the host pattern and never the command", line)
		}
	}
}

func TestHTTPTokenReuseRealCommandRunsOnce(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	counter := filepath.Join(t.TempDir(), "mints")
	t.Setenv("GC_TEST_TOKEN_SUFFIX", "from-gc-env")
	t.Setenv(httpTokenReuseSwitch, "")
	command := fmt.Sprintf(`echo "$PWD" >> %q; printf '{"access_token":"tok-%%s","expires_in":90}' "$GC_TEST_TOKEN_SUFFIX"`, counter)
	broker := newHTTPTokenBroker(runHTTPTokenCommand, time.Now)
	prev := processHTTPTokens.Swap(broker)
	t.Cleanup(func() { processHTTPTokens.Store(prev) })

	rec := &recordingBdBuild{}
	env := httpScopeChildEnv(scope)
	env["BEADS_HTTP_TOKEN_COMMAND"] = "beads.example.com=" + command
	runner := withHTTPTokenReuse(context.Background(), env, rec.build)
	for i := 0; i < 10; i++ {
		if _, err := runner(scope, "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "\n"); got != 1 {
		t.Fatalf("token command ran %d times for 10 children, want 1", got)
	}
	if got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(data))); got != mustEvalSymlinks(t, scope) {
		t.Fatalf("token command ran in %q, want the child's dir %q", got, scope)
	}
	if got := rec.envs[9]["BEADS_HTTP_TOKEN"]; got != "beads.example.com=tok-from-gc-env" {
		t.Fatalf("BEADS_HTTP_TOKEN = %q", got)
	}
}

func mustEvalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// A pipeline helper cannot outlive the mint timeout: the whole process group
// is killed and the pipes are not waited on past WaitDelay.
func TestRunHTTPTokenCommandKillsPipelineOnTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := runHTTPTokenCommand(ctx, t.TempDir(), "sleep 30 | cat")
	if err == nil {
		t.Fatal("want a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("runHTTPTokenCommand returned after %s; the pipeline outlived its context", elapsed)
	}
}

// The three store-runner funnels every gc bd store goes through all carry the
// reuse, exercised with a real exec of a fake bd.
func TestHostedCityRunnerFunnelsCarryHTTPToken(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	seen := filepath.Join(t.TempDir(), "seen")
	fake := filepath.Join(t.TempDir(), "fakebd")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"${BEADS_HTTP_TOKEN#*=}\" >> '"+seen+"'\necho '[]'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	envFor := func() map[string]string {
		env := httpScopeChildEnv(scope)
		env["BD_BIN"] = fake
		return env
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r1, err := beadsCommandRunnerForHostedCity(scope, envFor())
	if err != nil {
		t.Fatal(err)
	}
	r2, err := beadsCommandRunnerForHostedCityContext(ctx, scope, envFor())
	if err != nil {
		t.Fatal(err)
	}
	r3, err := beadsCommandRunnerWithContextForHostedCity(ctx, scope, envFor())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []beads.CommandRunner{r1, r2, r3} {
		if _, err := r(scope, "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	if minter.count() != 1 {
		t.Fatalf("mints = %d, want 1", minter.count())
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(data)); len(got) != 3 || got[0] != "tok" || got[1] != "tok" || got[2] != "tok" {
		t.Fatalf("funnel children saw tokens %q, want tok from all three", got)
	}
}

func TestHTTPTokenEnvForBdCommand(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	environ := []string{"PATH=/usr/bin", "BEADS_DIR=" + filepath.Join(scope, ".beads"), "BEADS_HTTP_TOKEN_COMMAND=beads.example.com=mint"}

	got := httpTokenEnvForBdCommand(context.Background(), scope, environ)
	if !containsString(got, "BEADS_HTTP_TOKEN=beads.example.com=tok") {
		t.Fatalf("passthrough env = %q, want the cached token", got)
	}
	if len(environ) != 3 {
		t.Fatal("caller's slice was modified")
	}
	_ = httpTokenEnvForBdCommand(context.Background(), scope, environ)
	if minter.count() != 1 {
		t.Fatalf("mints = %d, want 1", minter.count())
	}

	static := append(append([]string(nil), environ...), "BEADS_HTTP_TOKEN=beads.example.com=static")
	if got := httpTokenEnvForBdCommand(context.Background(), scope, static); fmt.Sprint(got) != fmt.Sprint(static) {
		t.Fatalf("static token env changed: %q", got)
	}
	dolt := t.TempDir()
	doltEnv := []string{"BEADS_DIR=" + filepath.Join(dolt, ".beads"), "BEADS_HTTP_TOKEN_COMMAND=beads.example.com=mint"}
	if got := httpTokenEnvForBdCommand(context.Background(), dolt, doltEnv); fmt.Sprint(got) != fmt.Sprint(doltEnv) {
		t.Fatalf("non-http scope env changed: %q", got)
	}
}

func TestBdCommandIsReadOnly(t *testing.T) {
	cases := map[string]bool{
		"list --json":                     true,
		"ready --json":                    true,
		"--readonly config get --json x":  true,
		"show x":                          true,
		"dep tree x":                      true,
		"gate list":                       true,
		"types --json":                    true,
		"create --json title":             false,
		"update --json x":                 false,
		"close x":                         false,
		"config set types.custom a":       false,
		"dep add a b":                     false,
		"gate check":                      false,
		"sql --csv select 1":              false,
		"":                                false,
		"label add x y":                   false,
		"label list x":                    true,
		"--json mol pour formula --var x": false,
		"ready --claim":                   false,
		"ready --json --claim":            false,
		"ready --claim=true --json":       false,
		"--actor show update x":           false,
		"-C list close x":                 false,
		"--actor bob show x":              true,
		"--unknown-flag show x":           false,
		"dep --json add a b":              false,
		"config --json get x":             false,
	}
	for args, want := range cases {
		if got := bdCommandIsReadOnly(strings.Fields(args)); got != want {
			t.Errorf("bdCommandIsReadOnly(%q) = %v, want %v", args, got, want)
		}
	}
}

func TestParseHTTPTokenCommandOutput(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name    string
		raw     string
		token   string
		expiry  time.Time
		wantErr bool
	}{
		{name: "oauth", raw: `{"access_token":"a","expires_in":90}`, token: "a", expiry: now.Add(90 * time.Second)},
		{name: "exec credential", raw: `{"token":"b","expirationTimestamp":"2026-12-18T10:00:00Z"}`, token: "b", expiry: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)},
		{name: "token preferred", raw: `{"token":"t","access_token":"a"}`, token: "t", expiry: now.Add(httpTokenDefaultTTL)},
		{name: "bare", raw: "  bare\n", token: "bare", expiry: now.Add(httpTokenDefaultTTL)},
		{name: "empty", raw: " \n", wantErr: true},
		{name: "bare with space", raw: "not a token", wantErr: true},
		{name: "json without token", raw: `{"expires_in":90}`, wantErr: true},
		{name: "bad json", raw: `{`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, expiry, err := parseHTTPTokenCommandOutput([]byte(tc.raw), now)
			if tc.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				if strings.TrimSpace(tc.raw) != "" && strings.Contains(err.Error(), tc.raw) {
					t.Fatalf("error echoes the command output: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if token != tc.token || !expiry.Equal(tc.expiry) {
				t.Fatalf("got (%q, %v), want (%q, %v)", token, expiry, tc.token, tc.expiry)
			}
		})
	}
}

// Startup custom-type registration on an http scope makes three or four bd
// calls; they share one token.
func TestRegisterCustomTypesSharesOneHTTPToken(t *testing.T) {
	city, bdLog := writeConnectedHTTPCity(t, "")
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "127.0.0.1=mint-token")
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())

	registerProviderOwnedScopeCustomTypes(city, city)

	if calls := readBdCalls(t, bdLog); len(calls) < 3 {
		t.Fatalf("bd calls = %q, want the reads and the write", calls)
	}
	if got := minter.count(); got != 1 {
		t.Fatalf("mints = %d, want 1 for the whole registration", got)
	}
}

// The hosted-provider branch of each funnel (a city whose storage binding
// selects the beads-workspace credential provider) carries the reuse too.
func TestHostedProviderRunnerFunnelsCarryHTTPToken(t *testing.T) {
	resetHostedCredentialProbeCache()
	t.Cleanup(resetHostedCredentialProbeCache)
	hostedCity := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostedCity, "city.toml"), []byte(hostedBeadsCityTOML("https://beads.example", "gasworks", false)), 0o600); err != nil {
		t.Fatal(err)
	}
	if selected, err := citySelectsHostedBeadsCredentialProvider(hostedCity); err != nil || !selected {
		t.Fatalf("hosted city not selected: selected=%v err=%v", selected, err)
	}
	scope := makeHTTPScope(t, "https://beads.example.com")
	seen := filepath.Join(t.TempDir(), "seen")
	fake := filepath.Join(t.TempDir(), "fakebd")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"${BEADS_HTTP_TOKEN#*=}\" >> '"+seen+"'\necho '[]'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	envFor := func() map[string]string {
		env := httpScopeChildEnv(scope)
		env["BD_BIN"] = fake
		return env
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r1, err := beadsCommandRunnerForHostedCity(hostedCity, envFor())
	if err != nil {
		t.Fatal(err)
	}
	r2, err := beadsCommandRunnerForHostedCityContext(ctx, hostedCity, envFor())
	if err != nil {
		t.Fatal(err)
	}
	r3, err := beadsCommandRunnerWithContextForHostedCity(ctx, hostedCity, envFor())
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range []beads.CommandRunner{r1, r2, r3} {
		if _, err := r(scope, "bd", "list"); err != nil {
			t.Fatalf("funnel %d: %v", i+1, err)
		}
	}
	if minter.count() != 1 {
		t.Fatalf("mints = %d, want 1", minter.count())
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(data)); len(got) != 3 || got[0] != "tok" || got[1] != "tok" || got[2] != "tok" {
		t.Fatalf("hosted funnel children saw %d tokens (%v), want the cached one from all three", len(got), got)
	}
}

// The passthrough's command env is complete: a static BEADS_HTTP_TOKEN in
// gc's own environment that the command env does not carry does not veto
// the reuse (bd never sees it).
func TestHTTPTokenEnvForBdCommandIgnoresAmbientStaticTokenItDoesNotCarry(t *testing.T) {
	scope := makeHTTPScope(t, "https://beads.example.com")
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
	installTestHTTPTokenBroker(t, minter, newTestClock())
	t.Setenv("BEADS_HTTP_TOKEN", "beads.example.com=ambient-static")
	environ := []string{"BEADS_DIR=" + filepath.Join(scope, ".beads"), "BEADS_HTTP_TOKEN_COMMAND=beads.example.com=mint"}

	got := httpTokenEnvForBdCommand(context.Background(), scope, environ)
	if !containsString(got, "BEADS_HTTP_TOKEN=beads.example.com=tok") {
		t.Fatalf("passthrough env lacks the cached token (mints=%d)", minter.count())
	}
}

// connectedHTTPCityForDoBd is an http city whose bd records, per call, its
// first argument and the bearer it was handed.
func connectedHTTPCityForDoBd(t *testing.T) (seen string) {
	t.Helper()
	city, _ := writeConnectedHTTPCity(t, "")
	seen = filepath.Join(t.TempDir(), "seen")
	script := "#!/bin/sh\necho \"$1 tok=${BEADS_HTTP_TOKEN#*=}\" >> '" + seen + "'\necho '[]'\n"
	binDir := t.TempDir()
	for _, path := range []string{filepath.Join(binDir, "bd"), filepath.Join(city, "bd-stub")} {
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY_PATH", city)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "127.0.0.1=mint-token")
	origCityFlag, origRigFlag := cityFlag, rigFlag
	t.Cleanup(func() { cityFlag, rigFlag = origCityFlag, origRigFlag })
	cityFlag, rigFlag = "", ""
	return seen
}

func readSeenLines(t *testing.T, seen string) []string {
	t.Helper()
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// `gc bd` on an http scope hands its bd the cached token.
func TestDoBdPassthroughCarriesHTTPToken(t *testing.T) {
	seen := connectedHTTPCityForDoBd(t)
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok-gcbd","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())

	var stdout, stderr bytes.Buffer
	if code := doBd([]string{"list", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("doBd list = %d; stderr=%q", code, stderr.String())
	}
	lines := readSeenLines(t, seen)
	if last := lines[len(lines)-1]; last != "list tok=tok-gcbd" {
		t.Fatalf("passthrough bd ran as %q, want list with the cached token", last)
	}
	if minter.count() != 1 {
		t.Fatalf("mints = %d, want 1", minter.count())
	}
}

// `gc bd show <id> --watch` outlives a cached token and bd 1.4 cannot refresh
// a fixed one, so it keeps the token command and gets no token.
func TestDoBdWatchKeepsTheTokenCommand(t *testing.T) {
	seen := connectedHTTPCityForDoBd(t)
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok-gcbd","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())

	var stdout, stderr bytes.Buffer
	if code := doBd([]string{"show", "demo-1", "--watch"}, &stdout, &stderr); code != 0 {
		t.Fatalf("doBd show --watch = %d; stderr=%q", code, stderr.String())
	}
	lines := readSeenLines(t, seen)
	if last := lines[len(lines)-1]; last != "show tok=" {
		t.Fatalf("watch bd ran as %q, want show with no token", last)
	}
	if minter.count() != 0 {
		t.Fatalf("mints = %d, want 0 for a watch", minter.count())
	}
}

// `gc bd events tail --follow` is a long poll and gets no fixed token either.
func TestDoBdFollowKeepsTheTokenCommand(t *testing.T) {
	seen := connectedHTTPCityForDoBd(t)
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok-gcbd","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, newTestClock())

	var stdout, stderr bytes.Buffer
	if code := doBd([]string{"events", "tail", "--follow"}, &stdout, &stderr); code != 0 {
		t.Fatalf("doBd events tail --follow = %d; stderr=%q", code, stderr.String())
	}
	lines := readSeenLines(t, seen)
	if last := lines[len(lines)-1]; last != "events tok=" {
		t.Fatalf("follow bd ran as %q, want events with no token", last)
	}
	if minter.count() != 0 {
		t.Fatalf("mints = %d, want 0 for a follow", minter.count())
	}
}

func TestBdArgsRequestWatch(t *testing.T) {
	cases := map[string]bool{
		"show x --watch":         true,
		"show x -w":              true,
		"--json show x --watch":  true,
		"show --watch=true x":    true,
		"list --watch":           true,
		"show x --watch=false":   false,
		"show x":                 false,
		"show -- --watch":        false,
		"update x --claim":       false,
		"events tail --follow":   true,
		"events tail --follow=1": true,
		"list -rw":               true,
		"list -wr":               true,
		"show x -qw":             true,
		"--json list -vw":        true,
		"-w=false show x":        false,
		"show x -q":              false,
		"list --wide":            false,
	}
	for args, want := range cases {
		if got := bdArgsRequestWatch(strings.Fields(args)); got != want {
			t.Errorf("bdArgsRequestWatch(%q) = %v, want %v", args, got, want)
		}
	}
}

// GC_BEADS_HTTP_TOKEN_REUSE carries a TOKEN marker, so FilterInherited would
// strip it. A gc process an exec order or hook starts must still see it.
func TestHTTPTokenReuseSwitchReachesExecOrderChildren(t *testing.T) {
	t.Setenv(httpTokenReuseSwitch, "off")
	out, err := shellExecRunner(context.Background(), `printf '%s' "${GC_BEADS_HTTP_TOKEN_REUSE-unset}"`, t.TempDir(), []string{"GC_ORDER_PROBE=1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "off" {
		t.Fatalf("exec-order child saw GC_BEADS_HTTP_TOKEN_REUSE=%q, want off", out)
	}
	if !containsString(mergeRuntimeEnv(os.Environ(), map[string]string{"GC_CITY": "/c"}), "GC_BEADS_HTTP_TOKEN_REUSE=off") {
		t.Fatal("mergeRuntimeEnv dropped the switch")
	}
	if !containsString(mergeRuntimeEnv(os.Environ(), map[string]string{httpTokenReuseSwitch: "on"}), "GC_BEADS_HTTP_TOKEN_REUSE=on") {
		t.Fatal("an explicit override of the switch did not win")
	}
}

// resolveHTTPCitySessionEnv resolves an agent session's env in an http city.
func resolveHTTPCitySessionEnv(t *testing.T, city string, agentEnv map[string]string) map[string]string {
	t.Helper()
	params := &agentBuildParams{
		cityName:   "city",
		cityPath:   city,
		workspace:  &config.Workspace{Provider: "test"},
		providers:  map[string]config.ProviderSpec{"test": {Command: "echo", PromptMode: "none"}},
		lookPath:   func(string) (string, error) { return "/bin/echo", nil },
		fs:         fsys.OSFS{},
		beaconTime: time.Unix(0, 0),
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}
	agent := &config.Agent{Name: "runner", Env: agentEnv}
	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	return tp.Env
}

// A session's gc honors the switch: it arrives through passthroughEnv, the
// lowest layer, so an operator's [env] value still wins.
func TestHTTPTokenReuseSwitchReachesSessionEnv(t *testing.T) {
	t.Run("ambient", func(t *testing.T) {
		city, _ := writeConnectedHTTPCity(t, "")
		t.Setenv(httpTokenReuseSwitch, "")
		if value, ok := resolveHTTPCitySessionEnv(t, city, nil)[httpTokenReuseSwitch]; ok && value != "" {
			t.Fatalf("session env switch = %q though the operator set none", value)
		}
		t.Setenv(httpTokenReuseSwitch, "off")
		env := resolveHTTPCitySessionEnv(t, city, nil)
		if env[httpTokenReuseSwitch] != "off" {
			t.Fatalf("session env switch = %q, want off", env[httpTokenReuseSwitch])
		}
	})
	t.Run("agent env wins", func(t *testing.T) {
		city, _ := writeConnectedHTTPCity(t, "")
		t.Setenv(httpTokenReuseSwitch, "off")
		env := resolveHTTPCitySessionEnv(t, city, map[string]string{httpTokenReuseSwitch: "on"})
		if env[httpTokenReuseSwitch] != "on" {
			t.Fatalf("session env switch = %q, want the agent's on", env[httpTokenReuseSwitch])
		}
	})
}

// The backend env layer, which sits above the operator's [env], never sets
// the switch, for a Dolt city or an http one.
func TestSessionBackendEnvNeverProjectsHTTPTokenReuseSwitch(t *testing.T) {
	t.Run("dolt", func(t *testing.T) {
		city, _ := proxiedEnvTestCity(t)
		t.Setenv(httpTokenReuseSwitch, "off")
		env, _ := sessionBackendEnvWithError(city, "", nil)
		if value, ok := env[httpTokenReuseSwitch]; ok {
			t.Fatalf("dolt session backend env has the switch %q", value)
		}
	})
	t.Run("http", func(t *testing.T) {
		city, _ := writeConnectedHTTPCity(t, "")
		t.Setenv(httpTokenReuseSwitch, "off")
		env, err := sessionBackendEnvWithError(city, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if value, ok := env[httpTokenReuseSwitch]; ok {
			t.Fatalf("http session backend env has the switch %q; it would override the operator's [env]", value)
		}
	})
}

func TestProjectHTTPTokenReuseSwitchKeepsAnExplicitValue(t *testing.T) {
	t.Setenv(httpTokenReuseSwitch, "off")
	env := map[string]string{httpTokenReuseSwitch: "on"}
	projectHTTPTokenReuseSwitch(env)
	if env[httpTokenReuseSwitch] != "on" {
		t.Fatalf("switch = %q, want the explicit on", env[httpTokenReuseSwitch])
	}
	env = map[string]string{}
	projectHTTPTokenReuseSwitch(env)
	if env[httpTokenReuseSwitch] != "off" {
		t.Fatalf("switch = %q, want the ambient off", env[httpTokenReuseSwitch])
	}
}

// An order's condition check runs through a runner that filters inherited
// TOKEN-named keys; the switch still reaches it, and [order.env] wins.
func TestOrderConditionCheckSeesHTTPTokenReuseSwitch(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv(httpTokenReuseSwitch, "off")
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	target := execStoreTarget{ScopeRoot: city, ScopeKind: "city", Prefix: "gc"}
	check := func(a orders.Order) orders.TriggerResult {
		t.Helper()
		opts, err := orderTriggerOptionsForTarget(city, &config.City{}, target, a)
		if err != nil {
			t.Fatal(err)
		}
		return orders.CheckTriggerWithOptions(a, time.Now(), nil, nil, nil, opts)
	}
	if res := check(orders.Order{Name: "probe", Trigger: "condition", Check: `test "${GC_BEADS_HTTP_TOKEN_REUSE-unset}" = off`}); !res.Due {
		t.Fatalf("condition check did not see the switch off: %q", res.Reason)
	}
	explicit := orders.Order{
		Name: "probe", Trigger: "condition",
		Check: `test "${GC_BEADS_HTTP_TOKEN_REUSE-unset}" = on`,
		Env:   map[string]string{httpTokenReuseSwitch: "on"},
	}
	if res := check(explicit); !res.Due {
		t.Fatalf("[order.env] did not win over the ambient switch: %q", res.Reason)
	}
}

func TestSupervisorUnitKeepsHTTPTokenReuseSwitch(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv(httpTokenReuseSwitch, "off")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv)[httpTokenReuseSwitch]; got != "off" {
		t.Fatalf("unit env %s = %q, want off without a GC_SUPERVISOR_ENV opt-in", httpTokenReuseSwitch, got)
	}
}
