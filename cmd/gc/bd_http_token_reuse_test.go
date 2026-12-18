package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// fakeHTTPTokenMinter stands in for the operator's token command.
type fakeHTTPTokenMinter struct {
	mu       sync.Mutex
	calls    int
	commands []string
	outputs  []string // one per call; the last repeats
	err      error
}

func (f *fakeHTTPTokenMinter) mint(_ context.Context, _ string, command string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.commands = append(f.commands, command)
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

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

// recordingBdBuild captures the env each spawned child would receive.
type recordingBdBuild struct {
	mu    sync.Mutex
	envs  []map[string]string
	args  [][]string
	reply func(env map[string]string) ([]byte, error)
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
			return reply(copied)
		}
		return []byte("[]"), nil
	}
}

func installTestHTTPTokenBroker(t *testing.T, minter *fakeHTTPTokenMinter, clock *fakeClock) *httpTokenBroker {
	t.Helper()
	broker := newHTTPTokenBroker(minter.mint, clock.now)
	prev := controllerHTTPTokens.Swap(broker)
	t.Cleanup(func() { controllerHTTPTokens.Store(prev) })
	return broker
}

func httpScopeChildEnv() map[string]string {
	return map[string]string{
		"BEADS_DIR":                "/city/.beads",
		"BEADS_HTTP_TOKEN_COMMAND": "beads.example.com=mint-token --scope beads:all",
	}
}

func TestControllerHTTPTokenReuseMintsOnceForManyChildren(t *testing.T) {
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok-1","expires_in":90}`}}
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	broker := installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}

	runner := withControllerHTTPToken(context.Background(), httpScopeChildEnv(), rec.build)
	const children = 50
	var wg sync.WaitGroup
	for i := 0; i < children; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := runner("/city", "bd", "list", "--json"); err != nil {
				t.Errorf("child: %v", err)
			}
		}()
	}
	wg.Wait()
	// Sequential children inside the reuse window share the token too.
	for i := 0; i < children; i++ {
		clock.t = clock.t.Add(time.Second)
		if _, err := runner("/city", "bd", "ready", "--json"); err != nil {
			t.Fatalf("child: %v", err)
		}
	}

	if got := minter.count(); got != 1 {
		t.Fatalf("token command ran %d times for %d controller children, want 1", got, 2*children)
	}
	if got := broker.Mints(); got != 1 {
		t.Fatalf("mint counter = %d, want 1", got)
	}
	if len(rec.envs) != 2*children {
		t.Fatalf("children spawned = %d, want %d", len(rec.envs), 2*children)
	}
	for i, env := range rec.envs {
		if got := env["BEADS_HTTP_TOKEN"]; got != "beads.example.com=tok-1" {
			t.Fatalf("child %d BEADS_HTTP_TOKEN = %q, want host-scoped cached token", i, got)
		}
		// The command stays configured; the token rung simply wins bd's ladder.
		if got := env["BEADS_HTTP_TOKEN_COMMAND"]; got != httpScopeChildEnv()["BEADS_HTTP_TOKEN_COMMAND"] {
			t.Fatalf("child %d BEADS_HTTP_TOKEN_COMMAND changed to %q", i, got)
		}
		for _, arg := range rec.args[i] {
			if strings.Contains(arg, "tok-1") {
				t.Fatalf("child %d argv carries the token: %q", i, rec.args[i])
			}
		}
	}
	if minter.commands[0] != "mint-token --scope beads:all" {
		t.Fatalf("minted with %q, want the command half of the scoped value", minter.commands[0])
	}
}

func TestControllerHTTPTokenReuseRemintsBeforeExpiry(t *testing.T) {
	minter := &fakeHTTPTokenMinter{outputs: []string{
		`{"access_token":"tok-1","expires_in":90}`,
		`{"token":"tok-2","expirationTimestamp":"2099-01-01T00:00:00Z"}`,
	}}
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	runner := withControllerHTTPToken(context.Background(), httpScopeChildEnv(), rec.build)

	mustRun := func() {
		t.Helper()
		if _, err := runner("/city", "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	mustRun()
	// 90 s lifetime, margin max(10 s, 9 s) = 10 s: reused through 79 s.
	clock.t = clock.t.Add(79 * time.Second)
	mustRun()
	if got := minter.count(); got != 1 {
		t.Fatalf("mints at 79 s = %d, want 1", got)
	}
	clock.t = clock.t.Add(time.Second)
	mustRun()
	if got := minter.count(); got != 2 {
		t.Fatalf("mints at 80 s = %d, want 2 (inside the safety margin)", got)
	}
	if got := rec.envs[2]["BEADS_HTTP_TOKEN"]; got != "beads.example.com=tok-2" {
		t.Fatalf("after re-mint BEADS_HTTP_TOKEN = %q", got)
	}
}

func TestControllerHTTPTokenReuseBareTokenUsesDefaultTTL(t *testing.T) {
	minter := &fakeHTTPTokenMinter{outputs: []string{"bare-token\n"}}
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	runner := withControllerHTTPToken(context.Background(), httpScopeChildEnv(), rec.build)
	for i := 0; i < 3; i++ {
		if _, err := runner("/city", "bd", "list"); err != nil {
			t.Fatal(err)
		}
		clock.t = clock.t.Add(20 * time.Second)
	}
	// 60 s default lifetime, 10 s margin: children at 0, 20 and 40 s share it.
	if got := minter.count(); got != 1 {
		t.Fatalf("mints = %d, want 1", got)
	}
	if got := rec.envs[0]["BEADS_HTTP_TOKEN"]; got != "beads.example.com=bare-token" {
		t.Fatalf("BEADS_HTTP_TOKEN = %q", got)
	}
}

func answered401(map[string]string) ([]byte, error) {
	return nil, errors.New("exit status 1: Error: list: bd serve at https://beads.example.com answered 401 unauthenticated (credential from BEADS_HTTP_TOKEN)")
}

func TestControllerHTTPTokenReuseRemintsOnceAfterChild401(t *testing.T) {
	minter := &fakeHTTPTokenMinter{outputs: []string{
		`{"access_token":"tok-1","expires_in":3600}`,
		`{"access_token":"tok-2","expires_in":3600}`,
	}}
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{}
	runner := withControllerHTTPToken(context.Background(), httpScopeChildEnv(), rec.build)

	if _, err := runner("/city", "bd", "list"); err != nil {
		t.Fatal(err)
	}
	// The server revokes tok-1 well inside its lifetime.
	rec.reply = func(env map[string]string) ([]byte, error) {
		if env["BEADS_HTTP_TOKEN"] == "beads.example.com=tok-1" {
			return answered401(env)
		}
		return []byte("[]"), nil
	}
	if _, err := runner("/city", "bd", "list"); err != nil {
		t.Fatalf("a cached token refused with 401 should re-mint and retry once: %v", err)
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints = %d, want 2", got)
	}
	if len(rec.envs) != 3 {
		t.Fatalf("children = %d, want 3 (ok, 401, retry)", len(rec.envs))
	}
	// The re-minted token is cached for later children.
	if _, err := runner("/city", "bd", "list"); err != nil {
		t.Fatal(err)
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints after recovery = %d, want 2", got)
	}
}

func TestControllerHTTPTokenReuseDoesNotLoopOnPersistent401(t *testing.T) {
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok","expires_in":3600}`}}
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	installTestHTTPTokenBroker(t, minter, clock)
	rec := &recordingBdBuild{reply: answered401}
	runner := withControllerHTTPToken(context.Background(), httpScopeChildEnv(), rec.build)

	// A freshly minted token that is refused is not retried.
	_, err := runner("/city", "bd", "list")
	if err == nil || !strings.Contains(err.Error(), "answered 401") {
		t.Fatalf("err = %v, want the child's 401", err)
	}
	if got, want := len(rec.envs), 1; got != want {
		t.Fatalf("children after fresh-token 401 = %d, want %d", got, want)
	}
	if got := minter.count(); got != 1 {
		t.Fatalf("mints = %d, want 1", got)
	}
	// The refused token was dropped: the next child mints again, once, and is
	// not retried either because its token is fresh.
	_, err = runner("/city", "bd", "list")
	if err == nil {
		t.Fatal("want 401")
	}
	if got := minter.count(); got != 2 {
		t.Fatalf("mints = %d, want 2", got)
	}
	if got := len(rec.envs); got != 2 {
		t.Fatalf("children = %d, want 2", got)
	}
}

func TestControllerHTTPTokenReuseUnchangedWithoutBroker(t *testing.T) {
	prev := controllerHTTPTokens.Swap(nil)
	t.Cleanup(func() { controllerHTTPTokens.Store(prev) })
	rec := &recordingBdBuild{}
	env := httpScopeChildEnv()
	runner := withControllerHTTPToken(context.Background(), env, rec.build)
	if _, err := runner("/city", "bd", "list"); err != nil {
		t.Fatal(err)
	}
	if _, ok := rec.envs[0]["BEADS_HTTP_TOKEN"]; ok {
		t.Fatal("a non-controller process injected a token")
	}
}

func TestControllerHTTPTokenReuseLeavesOtherChildrenUnchanged(t *testing.T) {
	cases := map[string]map[string]string{
		"dolt scope": {
			"BEADS_DIR":     "/city/.beads",
			"GC_DOLT_PORT":  "3307",
			"BEADS_BACKEND": "dolt",
		},
		"static token wins": {
			"BEADS_HTTP_TOKEN":         "beads.example.com=static",
			"BEADS_HTTP_TOKEN_COMMAND": "beads.example.com=mint-token",
		},
		"credentials file only": {
			"BEADS_CREDENTIALS_FILE": "/home/op/.config/beads/credentials",
		},
		"malformed command left to bd": {
			"BEADS_HTTP_TOKEN_COMMAND": "mint-token",
		},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
			installTestHTTPTokenBroker(t, minter, &fakeClock{t: time.Unix(1, 0)})
			rec := &recordingBdBuild{}
			runner := withControllerHTTPToken(context.Background(), env, rec.build)
			if _, err := runner("/city", "bd", "list"); err != nil {
				t.Fatal(err)
			}
			if minter.count() != 0 {
				t.Fatalf("token command ran %d times", minter.count())
			}
			if fmt.Sprint(rec.envs[0]) != fmt.Sprint(env) {
				t.Fatalf("child env = %v, want unchanged %v", rec.envs[0], env)
			}
		})
	}
}

func TestControllerHTTPTokenReuseOnlyForBd(t *testing.T) {
	minter := &fakeHTTPTokenMinter{outputs: []string{"tok"}}
	installTestHTTPTokenBroker(t, minter, &fakeClock{t: time.Unix(1, 0)})
	rec := &recordingBdBuild{}
	runner := withControllerHTTPToken(context.Background(), httpScopeChildEnv(), rec.build)
	if _, err := runner("/city", "sh", "-c", "true"); err != nil {
		t.Fatal(err)
	}
	if minter.count() != 0 {
		t.Fatal("a non-bd child minted a token")
	}
	if _, ok := rec.envs[0]["BEADS_HTTP_TOKEN"]; ok {
		t.Fatal("a non-bd child received the token")
	}
}

func TestControllerHTTPTokenReuseFallsBackToBdOnMintFailure(t *testing.T) {
	minter := &fakeHTTPTokenMinter{err: errors.New("exit status 2")}
	installTestHTTPTokenBroker(t, minter, &fakeClock{t: time.Unix(1, 0)})
	rec := &recordingBdBuild{}
	env := httpScopeChildEnv()
	runner := withControllerHTTPToken(context.Background(), env, rec.build)
	if _, err := runner("/city", "bd", "list"); err != nil {
		t.Fatal(err)
	}
	// bd runs the command itself and reports its own failure, exactly as 1.5.3.
	if fmt.Sprint(rec.envs[0]) != fmt.Sprint(env) {
		t.Fatalf("child env = %v, want unchanged", rec.envs[0])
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
				if strings.Contains(err.Error(), tc.raw) && strings.TrimSpace(tc.raw) != "" {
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

// The three store-runner funnels the controller's bd children go through all
// carry the reuse.
func TestHostedCityRunnerFunnelsCarryControllerHTTPToken(t *testing.T) {
	cityPath := t.TempDir()
	minter := &fakeHTTPTokenMinter{outputs: []string{`{"access_token":"tok","expires_in":90}`}}
	installTestHTTPTokenBroker(t, minter, &fakeClock{t: time.Unix(1, 0)})

	var mu sync.Mutex
	var seen []string
	capture := func(env map[string]string) beads.CommandRunner {
		return func(string, string, ...string) ([]byte, error) {
			mu.Lock()
			seen = append(seen, env["BEADS_HTTP_TOKEN"])
			mu.Unlock()
			return nil, nil
		}
	}
	oldEnv, oldCtx := beadsExecCommandRunnerWithEnv, beadsExecCommandRunnerWithEnvContext
	beadsExecCommandRunnerWithEnv = capture
	beadsExecCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner { return capture(env) }
	t.Cleanup(func() {
		beadsExecCommandRunnerWithEnv, beadsExecCommandRunnerWithEnvContext = oldEnv, oldCtx
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r1, err := beadsCommandRunnerForHostedCity(cityPath, httpScopeChildEnv())
	if err != nil {
		t.Fatal(err)
	}
	r2, err := beadsCommandRunnerForHostedCityContext(ctx, cityPath, httpScopeChildEnv())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []beads.CommandRunner{r1, r2} {
		if _, err := r(cityPath, "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	if minter.count() != 1 {
		t.Fatalf("mints = %d, want 1", minter.count())
	}
	for i, got := range seen {
		if got != "beads.example.com=tok" {
			t.Fatalf("funnel %d BEADS_HTTP_TOKEN = %q", i, got)
		}
	}
}

func TestEnableControllerHTTPTokenReuseIsScopedToTheController(t *testing.T) {
	prev := controllerHTTPTokens.Swap(nil)
	t.Cleanup(func() { controllerHTTPTokens.Store(prev) })
	release := enableControllerHTTPTokenReuse()
	if controllerHTTPTokens.Load() == nil {
		t.Fatal("not enabled")
	}
	release2 := enableControllerHTTPTokenReuse()
	release()
	if controllerHTTPTokens.Load() == nil {
		t.Fatal("released while another controller still holds it")
	}
	release2()
	if controllerHTTPTokens.Load() != nil {
		t.Fatal("still enabled after the last controller released it")
	}
}

// The real minter runs the operator's command through sh in gc's own
// environment, and the controller runs it once for many children.
func TestControllerHTTPTokenReuseRealCommandRunsOnce(t *testing.T) {
	dir := t.TempDir()
	counter := filepath.Join(dir, "mints")
	t.Setenv("GC_TEST_TOKEN_SUFFIX", "from-gc-env")
	command := fmt.Sprintf(`echo x >> %q; printf '{"access_token":"tok-%%s","expires_in":90}' "$GC_TEST_TOKEN_SUFFIX"`, counter)
	broker := newHTTPTokenBroker(runHTTPTokenCommand, time.Now)
	prev := controllerHTTPTokens.Swap(broker)
	t.Cleanup(func() { controllerHTTPTokens.Store(prev) })

	rec := &recordingBdBuild{}
	env := map[string]string{"BEADS_HTTP_TOKEN_COMMAND": "beads.example.com=" + command}
	runner := withControllerHTTPToken(context.Background(), env, rec.build)
	for i := 0; i < 10; i++ {
		if _, err := runner(dir, "bd", "list"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "x"); got != 1 {
		t.Fatalf("token command ran %d times for 10 children, want 1", got)
	}
	if got := rec.envs[9]["BEADS_HTTP_TOKEN"]; got != "beads.example.com=tok-from-gc-env" {
		t.Fatalf("BEADS_HTTP_TOKEN = %q", got)
	}
}
