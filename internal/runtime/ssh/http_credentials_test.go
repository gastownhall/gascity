package ssh

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// httpCredentialHostKeys are the Beads Cloud http credential-ladder pointers
// the controller projects into every session of an http city. On a remote box
// they name controller-host files, helpers and networks.
var httpCredentialHostKeys = []string{
	"BEADS_CREDENTIALS_FILE", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE", "BEADS_HTTP_ALLOW_INSECURE",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
}

const rawHTTPTokenSentinel = "raw-beads-bearer-SENTINEL"

func httpCredentialSessionConfig() runtime.Config {
	env := map[string]string{
		"GC_AGENT":                "mayor",
		"GC_CITY":                 "/cities/fixture",
		runtime.BeadsHTTPTokenEnv: rawHTTPTokenSentinel,
		// A secret that does stage, so the staged files are exercised too.
		"ANTHROPIC_AUTH_TOKEN": "sk-test-not-a-real-credential",
	}
	for _, key := range httpCredentialHostKeys {
		env[key] = "/HOST_ENV_SENTINEL/" + key
	}
	return runtime.Config{Command: "agent", WorkDir: "/w", Env: env, PreStart: []string{"prep"}, SessionSetup: []string{"setup"}}
}

// captureLog redirects the standard logger for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

// assertNothingReachedTheBox fails when the raw token or a controller host
// pointer appears in any remote argv or any stdin the box received (the
// staged env.sh and session.tmux bodies).
func assertNothingReachedTheBox(t *testing.T, f *fakeRunner) {
	t.Helper()
	for i, call := range f.calls {
		joined := strings.Join(call, "\x00") + "\x00" + string(f.stdins[i])
		if strings.Contains(joined, rawHTTPTokenSentinel) {
			t.Errorf("raw BEADS_HTTP_TOKEN reached the box: %q", call)
		}
		if strings.Contains(joined, runtime.BeadsHTTPTokenEnv+"=") {
			t.Errorf("a BEADS_HTTP_TOKEN entry reached the box: %q", call)
		}
		if strings.Contains(joined, "HOST_ENV_SENTINEL") {
			t.Errorf("a controller host credential pointer reached the box: %q", call)
		}
	}
}

func startingRunner() *fakeRunner {
	created := false
	return &fakeRunner{respond: answerStaging(func(argv []string) ([]byte, int, error) {
		switch {
		case isTmux("has-session")(argv):
			if created {
				return nil, 0, nil
			}
			return nil, 1, nil
		case isTmux("start-server")(argv):
			created = true
		}
		return nil, 0, nil
	})}
}

func TestProvider_StartKeepsHTTPCredentialProjectionOffTheBox(t *testing.T) {
	logs := captureLog(t)
	f := startingRunner()
	p := providerWith(f)
	if err := p.Start(context.Background(), "s", httpCredentialSessionConfig()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if firstCall(f, isStagingScript) == nil {
		t.Fatal("fixture must stage its other secret so the staged files are checked")
	}
	assertNothingReachedTheBox(t, f)
	if !strings.Contains(stdinFor(f, isStagingScript), "ANTHROPIC_AUTH_TOKEN=") {
		t.Error("unrelated secret env must still be staged")
	}
	got := logs.String()
	if !strings.Contains(got, `agent "mayor"`) || !strings.Contains(got, `city "/cities/fixture"`) || !strings.Contains(got, "BEADS_HTTP_TOKEN") {
		t.Errorf("dropping the raw token must warn naming the agent and city; log=%q", got)
	}
	if strings.Contains(got, rawHTTPTokenSentinel) {
		t.Error("the warning leaks the token")
	}

	// Once per city and agent: a second start does not warn again.
	logs.Reset()
	p.conn.run = startingRunner()
	if err := p.Start(context.Background(), "s2", httpCredentialSessionConfig()); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if strings.Contains(logs.String(), "BEADS_HTTP_TOKEN") {
		t.Errorf("warned twice for one agent: %q", logs.String())
	}
}

func TestProvider_RelaunchKeepsHTTPCredentialProjectionOffTheBox(t *testing.T) {
	captureLog(t)
	f := &fakeRunner{respond: answerStaging(nil)}
	if err := providerWith(f).Relaunch(context.Background(), "s", httpCredentialSessionConfig()); err != nil {
		t.Fatalf("Relaunch: %v", err)
	}
	if firstCall(f, isTmux("respawn-pane")) == nil {
		t.Fatal("Relaunch did not respawn the agent pane")
	}
	assertNothingReachedTheBox(t, f)
}

// An operator points the box at its own credentials file, helper or proxy by
// authoring the key in config; that value is the box's and is carried. An
// operator-authored raw token still never leaves the controller host.
func TestProvider_StartCarriesOperatorAuthoredHTTPPointersButNeverTheToken(t *testing.T) {
	captureLog(t)
	cfg := httpCredentialSessionConfig()
	cfg.OperatorEnv = map[string]string{runtime.BeadsHTTPTokenEnv: rawHTTPTokenSentinel}
	for _, key := range httpCredentialHostKeys {
		cfg.OperatorEnv[key] = "/box/configured/" + key
	}
	f := startingRunner()
	if err := providerWith(f).Start(context.Background(), "s", cfg); err != nil {
		t.Fatalf("Start: %v", err)
	}
	assertNothingReachedTheBox(t, f)
	var everything strings.Builder
	for i, call := range f.calls {
		everything.WriteString(strings.Join(call, "\x00") + "\x00" + string(f.stdins[i]))
	}
	for _, key := range httpCredentialHostKeys {
		if !strings.Contains(everything.String(), "/box/configured/"+key) {
			t.Errorf("operator-authored %s did not reach the box", key)
		}
	}
}
