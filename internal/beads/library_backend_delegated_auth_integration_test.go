//go:build integration

package beads

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/testutil/bdserve"
	beadsbackend "github.com/steveyegge/beads/backend"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// These tests prove that gc's in-process Beads Cloud (http) store needs no gc
// code to authenticate through bd 1.5's pluggable credentials-file methods,
// and that it shares bd's on-disk token cache with the bd processes gc and its
// agents run.
//
// Everything on the wire is real except the authorization server: a real
// `bd serve` (bd >= 1.5) over a real Dolt sql-server is the resource server,
// and accepts exactly the bearer tokens listed in its --auth-token-file. The
// scope is created by a real `bd connect`. gc opens it through
// OpenStoreAtForCity, the factory every gc store open goes through, with no
// per-open credential, so the linked library walks its ambient bearer ladder:
// BEADS_HTTP_TOKEN, BEADS_HTTP_TOKEN_COMMAND, then the credentials file's
// [host:port] section.
//
// The authorization server is an httptest server that checks RFC 6749 §2.3.1
// client_secret_basic exactly and counts every token it mints. Its mint count
// is the evidence. bd serve accepts only minted tokens plus one admin token,
// which only `bd connect` and the token-command case are ever given, and the
// env rungs are unset, so an accepted in-process request carried a minted
// token. One mint across gc and a bd subprocess can only mean they shared
// bd's disk cache (<credentials dir>/auth/cc); a control with the same section
// in another directory mints again.

// delegatedAuthClientID and delegatedAuthSecretPrefix are fixtures. Both
// carry characters (':', '/', '+', '%', '&', '=') that RFC 6749 §2.3.1's
// form-urlencoding changes, so a client that skipped the encoding, or encoded
// only one half, fails the token server's check.
const (
	delegatedAuthClientID     = "gc-a1:svc/key+1"
	delegatedAuthSecretPrefix = "a1-fixture-secret:/+%&="
	delegatedAuthScope        = "beads:issues.read beads:issues.create"
	delegatedAuthAudience     = "beads"
	delegatedAuthLifetime     = 90 // seconds, as the Beads Cloud STS issues
)

// Deadlines for everything the test waits on, so a hung bd or server fails
// the test fast instead of using up the shard's timeout.
const (
	delegatedAuthCommandTimeout = 2 * time.Minute // one bd subprocess
	delegatedAuthRequestTimeout = 5 * time.Second // one poll request
)

// delegatedAuthPollClient bounds every probe the test sends bd serve.
var delegatedAuthPollClient = &http.Client{Timeout: delegatedAuthRequestTimeout}

func TestLibraryBackendDelegatedAuth(t *testing.T) {
	bd := requireDelegatedAuthBd(t)
	fx := startDelegatedAuthResourceServer(t, bd)
	registerDistributionHTTPBackendForTest(t)

	t.Run("client_credentials authenticates the in-process open, list and create, and bd reuses its disk entry", func(t *testing.T) {
		env := newDelegatedAuthEnv(t)
		ts := startDelegatedAuthTokenServer(t, fx)
		env.writeClientCredentialsSection(t, fx, ts)
		scope := fx.connectScope(t)

		store := openDelegatedAuthStore(t, scope)
		created := exerciseDelegatedAuthStore(t, store, "created in process through client_credentials")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("token server mints after gc's in-process open, list and create = %d, want 1", got)
		}
		ts.requireValidMints(t)
		// The cache entry was written by gc's own process: no bd process has
		// used this credentials file yet (bd connect ran with another one).
		requireDiskCacheEntry(t, env.credentialsDir)

		// bd's own view of the same ladder, which never mints: the file's
		// client_credentials method is the active rung and its disk cache
		// holds the token gc's process minted.
		status := fx.authStatus(t, scope, env)
		requireActiveRung(t, status, "credentials_file")
		if fileRung := status.rung("credentials_file"); fileRung.File == nil || fileRung.File.Method != "client_credentials" || fileRung.File.Path != env.credentialsFile {
			t.Fatalf("bd auth status credentials-file rung = %s, want method client_credentials from %s", fileRung, env.credentialsFile)
		} else if fileRung.Cache == nil || fileRung.Cache.Mode != "disk" || fileRung.Cache.State != "fresh" {
			t.Fatalf("bd auth status credentials-file rung = %s, want a fresh disk cache entry written by gc's in-process mint", fileRung)
		}

		// A bd subprocess naming the same absolute credentials file reuses
		// the entry: still one mint in total.
		out := fx.runBd(t, scope, env, "list", "--json", "--all")
		if !strings.Contains(out, created.ID) {
			t.Fatalf("bd list over the same scope does not show the bead gc created (%s):\n%s", created.ID, out)
		}
		fx.runBd(t, scope, env, "create", "created by a bd subprocess", "-t", "task", "--quiet")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("token server mints after a bd subprocess list and create = %d, want 1 (gc and bd share the disk cache)", got)
		}

		// Control: the same section in a credentials file in ANOTHER
		// directory, with the same HOME, has its own cache, so bd mints again.
		// The share above is keyed by the credentials file's directory, not
		// an artifact of the counter or of HOME.
		other := env.withOtherCredentialsDir(t)
		other.copyCredentialsFrom(t, env)
		fx.runBd(t, scope, other, "list", "--json")
		if got := ts.mintCount(); got != 2 {
			t.Fatalf("token server mints after bd ran with a credentials file in another directory = %d, want 2", got)
		}
		ts.requireValidMints(t)
	})

	t.Run("the in-process client names the file's client_credentials method as its source", func(t *testing.T) {
		env := newDelegatedAuthEnv(t)
		ts := startDelegatedAuthTokenServer(t, fx)
		env.writeClientCredentialsSection(t, fx, ts)
		scope := fx.connectScope(t)
		ts.mintUnaccepted(t)

		// gc's in-process client reports, in its own error, which rung and
		// method supplied the bearer bd serve refused.
		_, err := openDelegatedAuthStoreResult(t, scope)
		want := "(credential from the credentials file [" + fx.hostPort + "] (method client_credentials))"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("in-process open with a refused minted token: err = %v, want it to name %s", err, want)
		}
		// One mint, one re-mint after the 401, then the refusal: no loop.
		if got := ts.mintCount(); got != 2 {
			t.Fatalf("mints for an open whose every token is refused = %d, want 2", got)
		}
		ts.requireValidMints(t)
	})

	t.Run("a 401 on the cached token invalidates it and re-mints once", func(t *testing.T) {
		env := newDelegatedAuthEnv(t)
		ts := startDelegatedAuthTokenServer(t, fx)
		env.writeClientCredentialsSection(t, fx, ts)
		scope := fx.connectScope(t)

		store := openDelegatedAuthStore(t, scope)
		exerciseDelegatedAuthStore(t, store, "before the rotation")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("mints before the rotation = %d, want 1", got)
		}

		// Rotate: bd serve stops accepting the token gc holds and accepts
		// only the token the next mint returns.
		ts.rotate(t)
		created, err := store.Create(Bead{Title: "after the rotation", Type: "task"})
		if err != nil {
			t.Fatalf("create after the server refused the cached token: %v", err)
		}
		if got := ts.mintCount(); got != 2 {
			t.Fatalf("mints after one refused request = %d, want 2 (exactly one re-mint)", got)
		}
		if _, err := store.List(ListQuery{IDs: []string{created.ID}}); err != nil {
			t.Fatalf("list after the re-mint: %v", err)
		}
		if got := ts.mintCount(); got != 2 {
			t.Fatalf("mints after a request with the re-minted token = %d, want still 2", got)
		}
		// The refused token left the disk cache too: the one entry now holds
		// the re-minted token, and a bd subprocess uses it with no mint.
		requireDiskCacheToken(t, env.credentialsDir, ts.lastIssued())
		fx.runBd(t, scope, env, "list", "--json")
		if got := ts.mintCount(); got != 2 {
			t.Fatalf("mints after a bd subprocess following the re-mint = %d, want still 2", got)
		}
		ts.requireValidMints(t)
	})

	t.Run("BEADS_HTTP_TOKEN_COMMAND outranks the credentials file", func(t *testing.T) {
		env := newDelegatedAuthEnv(t)
		ts := startDelegatedAuthTokenServer(t, fx)
		env.writeClientCredentialsSection(t, fx, ts)
		scope := fx.connectScope(t)

		tokenFile := filepath.Join(env.root, "command-token")
		writePrivateFile(t, tokenFile, fx.adminToken+"\n")
		env.set(t, "BEADS_HTTP_TOKEN_COMMAND", fx.hostPort+"=cat "+tokenFile)

		store := openDelegatedAuthStore(t, scope)
		exerciseDelegatedAuthStore(t, store, "created through the token command")
		fx.runBd(t, scope, env, "list", "--json")
		if got := ts.mintCount(); got != 0 {
			t.Fatalf("token server mints with BEADS_HTTP_TOKEN_COMMAND set = %d, want 0", got)
		}
		status := fx.authStatus(t, scope, env)
		requireActiveRung(t, status, "env_command")
		if !status.rung("credentials_file").Shadowed {
			t.Fatalf("bd auth status does not report the credentials file as shadowed by the command: %s", status.rung("credentials_file"))
		}
	})

	t.Run("method = helper supplies the in-process bearer", func(t *testing.T) {
		env := newDelegatedAuthEnv(t)
		scope := fx.connectScope(t)
		helperToken := fx.newToken(t)
		fx.accept(t, []string{helperToken}, nil)
		helper := writeDelegatedAuthHelper(t, env.root, helperToken)
		env.writeCredentials(t, fmt.Sprintf("[%s]\nmethod = helper\nhelper = %s\n", fx.hostPort, helper.path))

		store := openDelegatedAuthStore(t, scope)
		exerciseDelegatedAuthStore(t, store, "created through a credential helper")
		requests := helper.requests(t)
		if len(requests) != 1 {
			t.Fatalf("the helper ran %d times for gc's open, list and create, want 1 (its token is reused in process)", len(requests))
		}
		req := requests[0]
		if req.APIVersion != "beads.credential/v1" || req.Kind != "CredentialRequest" || req.Action != "get" || req.Origin != fx.origin {
			t.Fatalf("helper request = %+v, want a beads.credential/v1 get for %s", req, fx.origin)
		}
	})

	t.Run("BD_NO_PERSONAL_REMOTES keeps a saved personal login out of gc's bd and the in-process client", func(t *testing.T) {
		requirePersonalRemotes(t, fx.bd)
		env := newDelegatedAuthEnv(t)
		ts := startDelegatedAuthTokenServer(t, fx)
		env.writeClientCredentialsSection(t, fx, ts)
		scope := fx.connectScope(t)
		minted := ts.lastIssued()
		if minted == "" {
			ts.mu.Lock()
			minted = ts.next
			ts.mu.Unlock()
		}

		// The user's own personal login for this server, saved with bd's own
		// command. --token-env keeps the bearer out of any keychain: the login
		// book records the variable, and bd reads it on every request. bd
		// serve accepts it as well as the token the file's method mints.
		personal := fx.newToken(t)
		fx.accept(t, []string{personal}, nil)
		env.set(t, "BD_TOKEN_A1_PERSONAL", personal)
		user := env.withoutExtra("BD_NO_PERSONAL_REMOTES")
		fx.runBd(t, scope, user, "remote", "login", fx.origin, "--token-env", "BD_TOKEN_A1_PERSONAL")
		t.Logf("saved a personal login for %s with `bd remote login --token-env BD_TOKEN_A1_PERSONAL` (HOME and XDG_CONFIG_HOME isolated); bd serve accepts it and the file's minted token", fx.origin)
		gc := env.withoutExtra("")
		gc.extra["BD_NO_PERSONAL_REMOTES"] = "1"

		// 1. The user's shell (no variable) uses the personal login: its
		// requests succeed and the file's method never mints.
		fx.runBd(t, scope, user, "remote", "whoami", fx.origin)
		fx.runBd(t, scope, user, "list", "--json")
		if got := ts.mintCount(); got != 0 {
			t.Fatalf("mints after the user's shell ran bd with a saved personal login = %d, want 0 (bd sends the personal login, not the credentials file)", got)
		}
		t.Logf("user shell, no BD_NO_PERSONAL_REMOTES: `bd remote whoami` and `bd list` succeed on the personal login; mints = %d", ts.mintCount())

		// 2. gc's bd (BD_NO_PERSONAL_REMOTES=1, as gc's bd children, sessions,
		// orders and gates carry it) ignores the login and authenticates
		// through the credentials file's client_credentials method.
		fx.runBd(t, scope, gc, "list", "--json")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("mints after gc's bd ran with BD_NO_PERSONAL_REMOTES=1 = %d, want 1 (the file's method, not the personal login)", got)
		}
		t.Logf("gc's bd, BD_NO_PERSONAL_REMOTES=1: `bd list` succeeds through the credentials file's client_credentials; mints = %d", ts.mintCount())

		// 3. Accept only the minted token: gc's bd keeps working on it (from
		// the disk cache), while the same bd without the variable still sends
		// the personal login, now refused. That is the hazard the variable
		// closes, and it shows the test tells the two apart.
		fx.accept(t, nil, []string{personal})
		fx.waitFor(t, minted, http.StatusOK)
		fx.runBd(t, scope, gc, "list", "--json")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("mints after gc's bd ran with only the minted token accepted = %d, want still 1", got)
		}
		if stderr, err := fx.runBdErr(t, scope, user, "list", "--json"); err == nil {
			t.Fatal("bd without BD_NO_PERSONAL_REMOTES succeeded once only the minted token was accepted; it should have sent the saved personal login, which bd serve now refuses")
		} else if !strings.Contains(stderr, "401") && !strings.Contains(strings.ToLower(stderr), "unauthenticated") {
			t.Fatalf("bd without BD_NO_PERSONAL_REMOTES failed, but not on a refused bearer: %v\n%s", err, stderr)
		}
		t.Logf("bd serve now accepts only the minted token: gc's bd (BD_NO_PERSONAL_REMOTES=1) succeeds, mints = %d; the same bd without the variable sends the personal login and is refused (401)", ts.mintCount())

		// 4. gc's in-process client never reads personal logins (only cmd/bd
		// registers that hook): with the variable unset in this process and
		// only the minted token accepted, it authenticates from the file.
		t.Setenv("BD_NO_PERSONAL_REMOTES", "")
		_ = os.Unsetenv("BD_NO_PERSONAL_REMOTES")
		store := openDelegatedAuthStore(t, scope)
		exerciseDelegatedAuthStore(t, store, "created in process beside a saved personal login")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("mints after gc's in-process open, list and create = %d, want still 1 (the shared disk entry)", got)
		}
		t.Logf("gc in-process (BD_NO_PERSONAL_REMOTES unset in this process): open, list and create succeed on the minted token from the shared disk entry; mints = %d", ts.mintCount())
		ts.requireValidMints(t)
	})

	t.Run("the default credentials file under HOME", func(t *testing.T) {
		env := newDelegatedAuthEnv(t)
		env.useHomeDefault(t)
		ts := startDelegatedAuthTokenServer(t, fx)
		env.writeClientCredentialsSection(t, fx, ts)
		scope := fx.connectScope(t)

		store := openDelegatedAuthStore(t, scope)
		exerciseDelegatedAuthStore(t, store, "created through the HOME default")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("mints through the HOME default = %d, want 1", got)
		}
		requireDiskCacheEntry(t, env.credentialsDir)
		fx.runBd(t, scope, env, "list", "--json")
		if got := ts.mintCount(); got != 1 {
			t.Fatalf("mints after a bd subprocess under the same HOME = %d, want 1", got)
		}
		ts.requireValidMints(t)
	})
}

// requireDelegatedAuthBd returns a bd that implements the credentials-file
// methods (bd >= 1.5.0) and serves HTTP, or skips: GC_TEST_BD_BIN first, then
// bd on PATH.
//
// Under Bazel, GC_TEST_BD_BIN is the pinned binary's $(rootpath), relative to
// the runfiles root rather than the test's working directory, so it resolves
// through bazeltest.DataPath; a declaration that does not resolve fails the
// test instead of skipping it. An absolute path (plain go test) is used as is.
//
// Skipping is only for a developer's plain go test that relies on bd from
// PATH. When a bd is declared (GC_TEST_BD_BIN) or the test runs under Bazel
// (TEST_SRCDIR), every reason it cannot run fails instead: a lane that
// declared what this test needs must never silently skip it.
func requireDelegatedAuthBd(t *testing.T) string {
	t.Helper()
	declared := strings.TrimSpace(os.Getenv("GC_TEST_BD_BIN"))
	strict := declared != "" || os.Getenv("TEST_SRCDIR") != ""
	cannotRun := func(format string, args ...any) {
		t.Helper()
		if strict {
			t.Fatalf(format+" (GC_TEST_BD_BIN or TEST_SRCDIR is set, so this fails rather than skips)", args...)
		}
		t.Skipf(format, args...)
	}
	if _, err := exec.LookPath("dolt"); err != nil {
		cannotRun("dolt not in PATH: bd serve needs a Dolt sql-server")
	}
	bd := declared
	if bd != "" && !filepath.IsAbs(bd) && os.Getenv("TEST_SRCDIR") != "" {
		bd = bazeltest.DataPath(t, "GC_TEST_BD_BIN")
	}
	if bd == "" {
		found, err := exec.LookPath("bd")
		if err != nil {
			cannotRun("bd not found: set GC_TEST_BD_BIN to a bd >= 1.5.0")
		}
		bd = found
	}
	out, err := delegatedAuthProbe(t, bd, "version")
	if err != nil {
		cannotRun("%s version failed (%v): set GC_TEST_BD_BIN to a bd >= 1.5.0", bd, err)
	}
	m := regexp.MustCompile(`bd version (\d+)\.(\d+)\.(\d+)`).FindStringSubmatch(string(out))
	if m == nil {
		cannotRun("cannot read the version of %s (%q): set GC_TEST_BD_BIN to a bd >= 1.5.0", bd, strings.TrimSpace(string(out)))
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 1 || (major == 1 && minor < 5) {
		cannotRun("%s is bd %s.%s.%s; the credentials-file methods need bd >= 1.5.0 (set GC_TEST_BD_BIN)", bd, m[1], m[2], m[3])
	}
	return bd
}

// registerDistributionHTTPBackendForTest registers the beads "http" backend
// exactly as gc's distribution wiring does: delegatedAuthGCHTTPOptions mirrors
// cmd/gc registerHTTPBackend (distribution_http_backend.go), a User-Agent of
// "gc/<version> " + bdhttp.UserAgentSuffix and nothing else, so every open
// walks the library's ambient ladder. This package cannot import cmd/gc.
// cmd/gc's TestRegisterHTTPBackendOptionsMatchTheDelegatedAuthMirror pins
// registerHTTPBackend's Options literal and names delegatedAuthGCHTTPOptions,
// so a change to gc's Options fails that test until the mirror here is
// updated too. It checks gc's side only: it does not read this mirror.
func registerDistributionHTTPBackendForTest(t *testing.T) {
	t.Helper()
	if beadsbackend.Registered("http") {
		t.Fatal(`the beads "http" backend is already registered; this test must install the distribution's registration itself`)
	}
	bdhttp.Register(delegatedAuthGCHTTPOptions("test"))
	t.Cleanup(func() { beadsbackend.Deregister("http") })
}

// delegatedAuthGCHTTPOptions is cmd/gc registerHTTPBackend's bdhttp.Options for
// a gc whose version is version.
func delegatedAuthGCHTTPOptions(version string) bdhttp.Options {
	return bdhttp.Options{
		UserAgent: "gc/" + version + " " + bdhttp.UserAgentSuffix,
	}
}

// delegatedAuthResourceServer is a bd serve over a Dolt sql-server, with a
// token file the test rewrites to rotate what it accepts.
type delegatedAuthResourceServer struct {
	bd         string
	origin     string // http://127.0.0.1:<port>
	hostPort   string // 127.0.0.1:<port>, the credentials-file section
	tokenFile  string
	adminToken string // accepted throughout; only bd connect and the command rung use it

	mu       sync.Mutex
	accepted []string
}

func startDelegatedAuthResourceServer(t *testing.T, bd string) *delegatedAuthResourceServer {
	t.Helper()
	doltPort := startTestDoltServer(t)
	root := privateTempDir(t)
	fx := &delegatedAuthResourceServer{bd: bd, tokenFile: filepath.Join(root, "serve-tokens")}
	fx.adminToken = fx.newToken(t)
	fx.writeTokenFile(t)

	home := privateTempDir(t)
	workspace := filepath.Join(root, "served")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	base := delegatedAuthBdEnv(home, filepath.Join(workspace, ".beads"))
	run := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), delegatedAuthCommandTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, bd, args...)
		cmd.Dir, cmd.Env = workspace, base
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bd %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "--prefix", "aa", "--quiet", "--skip-agents", "--skip-hooks", "--server", "--server-host", "127.0.0.1", "--server-port", strconv.Itoa(doltPort))

	// bd serve on a server-mode workspace starts a proxy child that outlives
	// it. Registered before any bd serve starts, so it runs after every
	// attempt has been killed, and fails the test if anything survives.
	bdserve.StopProxyChildrenAtCleanup(t, filepath.Join(workspace, ".beads", "dolt"), root)

	// The port is picked, released and then handed to bd serve, so another
	// process can take it in between; a bind failure retries on a new port.
	const attempts = 5
	for attempt := 1; ; attempt++ {
		port, err := pickUnreservedTestDoltPort()
		if err != nil {
			t.Fatal(err)
		}
		fx.hostPort = "127.0.0.1:" + strconv.Itoa(port)
		fx.origin = "http://" + fx.hostPort
		stderr, listening := fx.startServe(t, bd, workspace, base)
		if listening {
			break
		}
		if attempt == attempts || !strings.Contains(stderr, "address already in use") {
			t.Fatalf("bd serve exited before it listened on %s (attempt %d):\n%s", fx.hostPort, attempt, stderr)
		}
	}
	fx.waitFor(t, fx.adminToken, http.StatusOK)
	return fx
}

// startServe starts bd serve on fx.hostPort and waits for /healthz. It
// reports false, with bd serve's stderr, when bd serve exited before it
// listened; any other failure fails the test.
func (fx *delegatedAuthResourceServer) startServe(t *testing.T, bd, workspace string, env []string) (string, bool) {
	t.Helper()
	serve := exec.Command(bd, "serve", "--addr", fx.hostPort, "--auth-token-file", fx.tokenFile)
	serve.Dir, serve.Env = workspace, env
	stdout, err := serve.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &lockedBuffer{}
	serve.Stderr = stderr
	if err := serve.Start(); err != nil {
		t.Fatalf("start bd serve: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, stdout)
		_ = serve.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = serve.Process.Kill()
		<-exited
	})
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := delegatedAuthPollClient.Get(fx.origin + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return "", true
			}
		}
		select {
		case <-exited:
			return stderr.String(), false
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("bd serve never answered /healthz on %s:\n%s", fx.hostPort, stderr.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// newToken returns a random fixture bearer token. Tokens are never logged.
func (fx *delegatedAuthResourceServer) newToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "a1-fixture-token-" + hex.EncodeToString(b)
}

func (fx *delegatedAuthResourceServer) writeTokenFile(t *testing.T) {
	t.Helper()
	fx.mu.Lock()
	lines := append([]string{fx.adminToken}, fx.accepted...)
	fx.mu.Unlock()
	tmp := fx.tokenFile + ".tmp"
	writePrivateFile(t, tmp, strings.Join(lines, "\n")+"\n")
	if err := os.Rename(tmp, fx.tokenFile); err != nil {
		t.Fatal(err)
	}
}

// accept adds tokens to, and drops tokens from, what bd serve accepts, then
// waits until bd serve has re-read its token file.
func (fx *delegatedAuthResourceServer) accept(t *testing.T, add, drop []string) {
	t.Helper()
	fx.mu.Lock()
	kept := fx.accepted[:0:0]
	for _, tok := range fx.accepted {
		dropped := false
		for _, d := range drop {
			dropped = dropped || tok == d
		}
		if !dropped {
			kept = append(kept, tok)
		}
	}
	kept = append(kept, add...)
	fx.accepted = kept
	fx.mu.Unlock()
	fx.writeTokenFile(t)
	for _, tok := range add {
		fx.waitFor(t, tok, http.StatusOK)
	}
	for _, tok := range drop {
		fx.waitFor(t, tok, http.StatusUnauthorized)
	}
}

// waitFor polls an authenticated read with token until bd serve answers want.
func (fx *delegatedAuthResourceServer) waitFor(t *testing.T, token string, want int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		req, err := http.NewRequest(http.MethodGet, fx.origin+"/v0/beads/context", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := delegatedAuthPollClient.Do(req)
		got := 0
		if err == nil {
			got = resp.StatusCode
			_ = resp.Body.Close()
		}
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("bd serve answers a fixture token with %d (err %v), want %d after the token file changed", got, err, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// connectScope runs `bd connect` in a fresh directory, as an operator does,
// and returns the scope root. The connect authenticates with the admin token
// and a credentials file of its own, so it neither mints nor touches the
// cache under test.
func (fx *delegatedAuthResourceServer) connectScope(t *testing.T) string {
	t.Helper()
	scope := privateTempDir(t)
	env := delegatedAuthBdEnv(privateTempDir(t), filepath.Join(scope, ".beads"))
	env = append(env,
		"BEADS_CREDENTIALS_FILE="+filepath.Join(privateTempDir(t), "credentials"),
		"BEADS_HTTP_TOKEN="+fx.hostPort+"="+fx.adminToken,
	)
	ctx, cancel := context.WithTimeout(context.Background(), delegatedAuthCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, fx.bd, "connect", fx.origin)
	cmd.Dir, cmd.Env = scope, env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bd connect %s: %v\n%s", fx.origin, err, out)
	}
	raw, err := os.ReadFile(filepath.Join(scope, ".beads", "metadata.json"))
	if err != nil || !strings.Contains(string(raw), `"backend": "http"`) {
		t.Fatalf("bd connect left metadata %s (%v), want backend http", raw, err)
	}
	return scope
}

// runBd runs bd in scope with the ladder environment env describes.
func (fx *delegatedAuthResourceServer) runBd(t *testing.T, scope string, env *delegatedAuthEnv, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), delegatedAuthCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, fx.bd, args...)
	cmd.Dir, cmd.Env = scope, env.bdEnv(filepath.Join(scope, ".beads"))
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("bd %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String()
}

// runBdErr is runBd for a command that may fail: it returns the error and
// stderr instead of failing the test.
func (fx *delegatedAuthResourceServer) runBdErr(t *testing.T, scope string, env *delegatedAuthEnv, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), delegatedAuthCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, fx.bd, args...)
	cmd.Dir, cmd.Env = scope, env.bdEnv(filepath.Join(scope, ".beads"))
	var stderr strings.Builder
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	err := cmd.Run()
	return stderr.String(), err
}

// withoutExtra is e minus one extra variable, for bd subprocesses only.
func (e *delegatedAuthEnv) withoutExtra(key string) *delegatedAuthEnv {
	other := *e
	other.extra = map[string]string{}
	for k, v := range e.extra {
		if k != key {
			other.extra[k] = v
		}
	}
	return &other
}

// delegatedAuthProbe runs a bd probe (a version or help query) isolated from
// the host: a fresh HOME and config dir, no inherited BEADS_/BD_ keys, and a
// working directory outside any checkout, so a user's own bd config or an
// enclosing workspace cannot change its answer.
func delegatedAuthProbe(t *testing.T, bd string, args ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), delegatedAuthCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bd, args...)
	cmd.Dir, cmd.Env = privateTempDir(t), delegatedAuthBdEnv(privateTempDir(t), "")
	return cmd.CombinedOutput()
}

// personalRemotesProbe is what `bd remote login --help` says about the bd
// under test: it has the personal remote commands of beads #8971 (ready), it
// predates them (absent: `bd remote` is an unknown command, as in
// v1.5.0-rc.1), or the probe failed some other way (broken).
type personalRemotesProbe int

const (
	personalRemotesReady personalRemotesProbe = iota
	personalRemotesAbsent
	personalRemotesBroken
)

func classifyPersonalRemotesProbe(out []byte, err error) personalRemotesProbe {
	switch {
	case strings.Contains(string(out), `unknown command "remote"`):
		return personalRemotesAbsent
	case err == nil && strings.Contains(string(out), "--token-env"):
		return personalRemotesReady
	default:
		return personalRemotesBroken
	}
}

// TestClassifyPersonalRemotesProbe pins which probe answers skip the
// personal-login subtest: only `bd remote` being an unknown command. A bd
// that has `bd remote` but no `login --token-env`, or a probe that failed for
// another reason, is broken, which strict mode fails on.
func TestClassifyPersonalRemotesProbe(t *testing.T) {
	exit1 := errors.New("exit status 1")
	for _, tc := range []struct {
		name string
		out  string
		err  error
		want personalRemotesProbe
	}{
		{"has the commands", "Flags:\n      --token-env string    Read a BD_TOKEN_ variable on every request\n", nil, personalRemotesReady},
		{"v1.5.0-rc.1", "Error: unknown command \"remote\" for \"bd\"\n\nDid you mean this?\n\tpromote\n", exit1, personalRemotesAbsent},
		{"remote without --token-env", "Flags:\n      --with-token    Read a token from stdin\n", nil, personalRemotesBroken},
		{"unknown login subcommand", "Error: unknown command \"login\" for \"bd remote\"\n", exit1, personalRemotesBroken},
		{"probe failed otherwise", "Error: reading config: yaml: line 3: did not find expected key\n", exit1, personalRemotesBroken},
		{"--token-env text but the probe failed", "      --token-env string\nError: something broke\n", exit1, personalRemotesBroken},
		{"no output, killed", "", errors.New("signal: killed"), personalRemotesBroken},
	} {
		if got := classifyPersonalRemotesProbe([]byte(tc.out), tc.err); got != tc.want {
			t.Errorf("%s: classify = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// requirePersonalRemotes skips only when the bd under test predates the
// personal remote commands of beads #8971 (`bd remote` is an unknown command):
// it then has no personal login to keep out, and a pinned bd that old
// (v1.5.0-rc.1) skips even in strict mode until the lane's bd has them. Any
// other probe result (`bd remote` without `login --token-env`, or a probe that
// fails for another reason) fails in strict mode, like requireDelegatedAuthBd.
func requirePersonalRemotes(t *testing.T, bd string) {
	t.Helper()
	out, err := delegatedAuthProbe(t, bd, "remote", "login", "--help")
	switch classifyPersonalRemotesProbe(out, err) {
	case personalRemotesReady:
		return
	case personalRemotesAbsent:
		t.Skipf("%s has no `bd remote` (beads #8971, after v1.5.0-rc.1), so it has no personal login to keep out", bd)
	default:
		msg := fmt.Sprintf("%s remote login --help did not offer --token-env (%v):\n%s", bd, err, out)
		if strings.TrimSpace(os.Getenv("GC_TEST_BD_BIN")) != "" || os.Getenv("TEST_SRCDIR") != "" {
			t.Fatal(msg + "\n(GC_TEST_BD_BIN or TEST_SRCDIR is set, so this fails rather than skips)")
		}
		t.Skip(msg)
	}
}

// delegatedAuthStatus is the part of `bd auth status --json` the test reads.
type delegatedAuthStatus struct {
	Active string              `json:"active"`
	Rungs  []delegatedAuthRung `json:"rungs"`
}

type delegatedAuthRung struct {
	Rung     string `json:"rung"`
	State    string `json:"state"`
	Shadowed bool   `json:"shadowed"`
	File     *struct {
		Path   string `json:"path"`
		Method string `json:"method"`
	} `json:"file"`
	Cache *struct {
		Mode  string `json:"mode"`
		State string `json:"state"`
	} `json:"cache"`
}

// String prints a rung's contents, not the addresses of its optional parts.
func (r delegatedAuthRung) String() string {
	out := fmt.Sprintf("{rung: %s, state: %s, shadowed: %t", r.Rung, r.State, r.Shadowed)
	if r.File != nil {
		out += fmt.Sprintf(", file: {path: %s, method: %s}", r.File.Path, r.File.Method)
	}
	if r.Cache != nil {
		out += fmt.Sprintf(", cache: {mode: %s, state: %s}", r.Cache.Mode, r.Cache.State)
	}
	return out + "}"
}

func (s delegatedAuthStatus) rungsString() string {
	parts := make([]string, len(s.Rungs))
	for i, r := range s.Rungs {
		parts[i] = r.String()
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func (s delegatedAuthStatus) rung(name string) delegatedAuthRung {
	for _, r := range s.Rungs {
		if r.Rung == name {
			return r
		}
	}
	return delegatedAuthRung{}
}

// authStatus is `bd auth status --json` for the scope: bd's own account of
// the ladder, which never runs a method or mints.
func (fx *delegatedAuthResourceServer) authStatus(t *testing.T, scope string, env *delegatedAuthEnv) delegatedAuthStatus {
	t.Helper()
	out := fx.runBd(t, scope, env, "auth", "status", "--json")
	var status delegatedAuthStatus
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatalf("decode bd auth status --json: %v\n%s", err, out)
	}
	return status
}

func requireActiveRung(t *testing.T, status delegatedAuthStatus, want string) {
	t.Helper()
	if status.Active != want {
		t.Fatalf("bd auth status active rung = %q, want %q (rungs %s)", status.Active, want, status.rungsString())
	}
}

// delegatedAuthEnv is one ladder configuration, applied both to this process
// (gc's in-process client reads the ambient environment) and to the bd
// subprocesses the test runs.
type delegatedAuthEnv struct {
	root            string
	home            string
	credentialsDir  string
	credentialsFile string
	homeDefault     bool
	extra           map[string]string
}

// newDelegatedAuthEnv isolates HOME and points BEADS_CREDENTIALS_FILE at an
// absolute path in a 0700 directory, with every env rung unset.
func newDelegatedAuthEnv(t *testing.T) *delegatedAuthEnv {
	t.Helper()
	root := privateTempDir(t)
	env := &delegatedAuthEnv{root: root, home: filepath.Join(root, "home"), credentialsDir: filepath.Join(root, "beads"), extra: map[string]string{}}
	env.credentialsFile = filepath.Join(env.credentialsDir, "credentials")
	for _, dir := range []string{env.home, env.credentialsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", env.home)
	t.Setenv("BEADS_CREDENTIALS_FILE", env.credentialsFile)
	for _, k := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE", "BEADS_HTTP_ALLOW_INSECURE"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	return env
}

// withOtherCredentialsDir is e with the credentials file in a fresh 0700
// directory and everything else (HOME, extra env) unchanged. It is for bd
// subprocesses only: it does not touch this process's environment.
func (e *delegatedAuthEnv) withOtherCredentialsDir(t *testing.T) *delegatedAuthEnv {
	t.Helper()
	other := *e
	other.homeDefault = false
	other.credentialsDir = filepath.Join(privateTempDir(t), "beads")
	other.credentialsFile = filepath.Join(other.credentialsDir, "credentials")
	if err := os.MkdirAll(other.credentialsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	other.extra = map[string]string{}
	for k, v := range e.extra {
		other.extra[k] = v
	}
	return &other
}

// useHomeDefault moves the credentials file to bd's default path under HOME
// and unsets BEADS_CREDENTIALS_FILE.
func (e *delegatedAuthEnv) useHomeDefault(t *testing.T) {
	t.Helper()
	e.homeDefault = true
	e.credentialsDir = filepath.Join(e.home, ".config", "beads")
	e.credentialsFile = filepath.Join(e.credentialsDir, "credentials")
	if err := os.MkdirAll(e.credentialsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Unsetenv("BEADS_CREDENTIALS_FILE")
}

func (e *delegatedAuthEnv) set(t *testing.T, key, value string) {
	t.Helper()
	e.extra[key] = value
	t.Setenv(key, value)
}

func (e *delegatedAuthEnv) writeCredentials(t *testing.T, content string) {
	t.Helper()
	writePrivateFile(t, e.credentialsFile, content)
}

// writeClientCredentialsSection writes the §4.2 section for bd serve's
// host:port, with the secret in its own 0600 file.
func (e *delegatedAuthEnv) writeClientCredentialsSection(t *testing.T, fx *delegatedAuthResourceServer, ts *delegatedAuthTokenServer) {
	t.Helper()
	secretFile := filepath.Join(e.root, "client-secret")
	writePrivateFile(t, secretFile, ts.secret+"\n")
	e.writeCredentials(t, fmt.Sprintf("[%s]\nmethod = client_credentials\ntoken_endpoint = %s\nclient_id = %s\nclient_secret_file = %s\nscope = %s\naudience = %s\n",
		fx.hostPort, ts.endpoint, delegatedAuthClientID, secretFile, delegatedAuthScope, delegatedAuthAudience))
}

// copyCredentialsFrom writes src's credentials file, unchanged, into this
// environment's directory.
func (e *delegatedAuthEnv) copyCredentialsFrom(t *testing.T, src *delegatedAuthEnv) {
	t.Helper()
	raw, err := os.ReadFile(src.credentialsFile)
	if err != nil {
		t.Fatal(err)
	}
	e.writeCredentials(t, string(raw))
}

// bdEnv is the environment of a bd subprocess under this configuration. It
// is built from scratch, not from os.Environ, so this process's env (which a
// later subtest may already have changed) cannot leak a rung into it.
func (e *delegatedAuthEnv) bdEnv(beadsDir string) []string {
	env := delegatedAuthBdEnv(e.home, beadsDir)
	if !e.homeDefault {
		env = append(env, "BEADS_CREDENTIALS_FILE="+e.credentialsFile)
	}
	for k, v := range e.extra {
		env = append(env, k+"="+v)
	}
	return env
}

// delegatedAuthBdEnv is a bd subprocess environment (BEADS_DIR=beadsDir
// unless beadsDir is "") with no inherited BEADS_ or BD_ keys: no ladder rung, CA or credentials file leaks in from the host.
func delegatedAuthBdEnv(home, beadsDir string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "BEADS_") || strings.HasPrefix(k, "BD_") || k == "HOME" || k == "DO_NOT_TRACK" || k == "XDG_CONFIG_HOME" || k == "DBUS_SESSION_BUS_ADDRESS" {
			continue
		}
		env = append(env, kv)
	}
	if beadsDir != "" {
		env = append(env, "BEADS_DIR="+beadsDir)
	}
	return append(env,
		"HOME="+home,
		// bd's personal login book and user config live under the config
		// dir; a session bus address that leads nowhere keeps any bd from
		// reaching the user's real keychain.
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(home, "no-session-bus"),
		"BD_NON_INTERACTIVE=1",
		"BD_BACKUP_ENABLED=false",
		"BD_EXPORT_AUTO=false",
		"BD_DISABLE_METRICS=1",
		"DO_NOT_TRACK=1",
		"BEADS_ACTOR=gc-test",
	)
}

// delegatedAuthTokenServer is the authorization server: one client, one
// secret, a 90 s Bearer per mint, every request checked and counted.
type delegatedAuthTokenServer struct {
	fx       *delegatedAuthResourceServer
	endpoint string
	secret   string

	mu    sync.Mutex
	mints int
	next  string // the token the next mint returns
	// unaccepted makes every mint return a fresh token bd serve never accepts.
	unaccepted bool
	issued     []string
	problems   []string
}

func startDelegatedAuthTokenServer(t *testing.T, fx *delegatedAuthResourceServer) *delegatedAuthTokenServer {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	ts := &delegatedAuthTokenServer{fx: fx, secret: delegatedAuthSecretPrefix + hex.EncodeToString(b), next: fx.newToken(t)}
	fx.accept(t, []string{ts.next}, nil)
	srv := httptest.NewServer(http.HandlerFunc(ts.serveToken))
	t.Cleanup(srv.Close)
	ts.endpoint = srv.URL + "/oauth2/token"
	return ts
}

// serveToken answers one token request. A request that breaks the contract is
// recorded (without any credential in the record) and refused, so it can never
// produce a token bd serve accepts.
func (ts *delegatedAuthTokenServer) serveToken(w http.ResponseWriter, r *http.Request) {
	refuse := func(problem string) {
		ts.mu.Lock()
		ts.problems = append(ts.problems, problem)
		ts.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
	}
	// Only the token path is the endpoint. Anything else on this loopback
	// port is not a token request (a probe from another process on the
	// host can reach any ephemeral port) and is neither counted nor judged.
	if r.URL.Path != "/oauth2/token" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		refuse("token request method " + r.Method)
		return
	}
	// RFC 6749 §2.3.1: Basic base64(urlencode(client_id) ":" urlencode(secret)).
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(delegatedAuthClientID)+":"+url.QueryEscape(ts.secret)))
	if r.Header.Get("Authorization") != want {
		refuse("the Authorization header is not client_secret_basic of the form-urlencoded client id and secret")
		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		refuse("content type " + ct)
		return
	}
	if err := r.ParseForm(); err != nil {
		refuse("unparseable form")
		return
	}
	switch {
	case r.PostForm.Get("grant_type") != "client_credentials":
		refuse("grant_type " + r.PostForm.Get("grant_type"))
		return
	case r.PostForm.Get("scope") != delegatedAuthScope:
		refuse("scope " + r.PostForm.Get("scope"))
		return
	case r.PostForm.Get("audience") != delegatedAuthAudience:
		refuse("audience " + r.PostForm.Get("audience"))
		return
	case r.PostForm.Has("client_secret") || r.PostForm.Has("client_id"):
		refuse("client credentials in the body as well as the Authorization header")
		return
	}
	ts.mu.Lock()
	ts.mints++
	token := ts.next
	if ts.unaccepted {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		token = "a1-fixture-refused-" + hex.EncodeToString(b)
	}
	ts.issued = append(ts.issued, token)
	ts.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": token,
		"token_type":   "Bearer",
		"expires_in":   delegatedAuthLifetime,
		"scope":        delegatedAuthScope,
	})
}

func (ts *delegatedAuthTokenServer) mintCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.mints
}

// rotate makes bd serve refuse every token minted so far and accept only the
// one the next mint returns.
func (ts *delegatedAuthTokenServer) rotate(t *testing.T) {
	t.Helper()
	next := ts.fx.newToken(t)
	ts.mu.Lock()
	ts.next = next
	old := append([]string(nil), ts.issued...)
	ts.mu.Unlock()
	ts.fx.accept(t, []string{next}, old)
}

// mintUnaccepted makes bd serve refuse the token the next mint would have
// returned, and every later mint return a token it never accepts.
func (ts *delegatedAuthTokenServer) mintUnaccepted(t *testing.T) {
	t.Helper()
	ts.mu.Lock()
	ts.unaccepted = true
	next := ts.next
	ts.mu.Unlock()
	ts.fx.accept(t, nil, []string{next})
}

// lastIssued is the token the most recent mint returned.
func (ts *delegatedAuthTokenServer) lastIssued() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.issued) == 0 {
		return ""
	}
	return ts.issued[len(ts.issued)-1]
}

// requireValidMints fails on any token request that broke the contract.
func (ts *delegatedAuthTokenServer) requireValidMints(t *testing.T) {
	t.Helper()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.problems) > 0 {
		t.Fatalf("the token server refused %d request(s): %s", len(ts.problems), strings.Join(ts.problems, "; "))
	}
}

// openDelegatedAuthStore opens scope through gc's store factory and its
// library-extension arm, with no per-open credential, as gc opens an http
// scope. gc's own OpenNativeStore also projects the scope's native-store env
// and adds a reopen hook; neither changes an http open, which reads the
// ambient ladder outside the env window and has no Dolt connection to reopen,
// so the factory's default opener stands in for it.
func openDelegatedAuthStore(t *testing.T, scope string) Store {
	t.Helper()
	result, err := openDelegatedAuthStoreResult(t, scope)
	if err != nil {
		t.Fatalf("OpenStoreAtForCity(%s): %v", scope, err)
	}
	if result.Diagnostic.Store != BeadsStoreNameLibraryBackendStore {
		t.Fatalf("store = %s, want %s (the in-process library client)", result.Diagnostic.Store, BeadsStoreNameLibraryBackendStore)
	}
	if closer, ok := result.Store.(interface{ CloseStore() error }); ok {
		t.Cleanup(func() { _ = closer.CloseStore() })
	}
	return result.Store
}

func openDelegatedAuthStoreResult(t *testing.T, scope string) (StoreOpenResult, error) {
	t.Helper()
	t.Setenv(nativeForceFallbackEnv, "")
	return OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot: scope,
		Provider:  "bd",
		OpenBdStore: func() (Store, error) {
			t.Fatal("gc fell back to the bd front door for an http scope")
			return nil, nil
		},
	})
}

// exerciseDelegatedAuthStore lists and creates through store, then reads the
// created bead back, and returns it.
func exerciseDelegatedAuthStore(t *testing.T, store Store, title string) Bead {
	t.Helper()
	if _, err := store.List(ListQuery{Status: "open"}); err != nil {
		t.Fatalf("in-process list: %v", err)
	}
	created, err := store.Create(Bead{Title: title, Type: "task"})
	if err != nil {
		t.Fatalf("in-process create: %v", err)
	}
	got, err := store.List(ListQuery{IDs: []string{created.ID}})
	if err != nil || len(got) != 1 || got[0].Title != title {
		t.Fatalf("in-process list of the created bead = %+v, %v; want %q", got, err, title)
	}
	return created
}

// requireDiskCacheEntry checks bd's shared token cache under dir: auth/cc at
// 0700 holding exactly one 0600 entry.
func requireDiskCacheEntry(t *testing.T, dir string) {
	t.Helper()
	cc := filepath.Join(dir, "auth", "cc")
	info, err := os.Stat(cc)
	if err != nil {
		t.Fatalf("bd's disk token cache %s: %v", cc, err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("%s mode = %o, want 700", cc, perm)
	}
	entries, err := filepath.Glob(filepath.Join(cc, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%s holds %d token entries, want 1", cc, len(entries))
	}
	entry, err := os.Stat(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if perm := entry.Mode().Perm(); perm != 0o600 {
		t.Fatalf("%s mode = %o, want 600", entries[0], perm)
	}
}

// requireDiskCacheToken checks that bd's disk cache under dir holds exactly
// one entry and that it carries want. Neither token is ever printed.
func requireDiskCacheToken(t *testing.T, dir, want string) {
	t.Helper()
	requireDiskCacheEntry(t, dir)
	entries, err := filepath.Glob(filepath.Join(dir, "auth", "cc", "*.json"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("disk cache entries = %d (%v), want 1", len(entries), err)
	}
	raw, err := os.ReadFile(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatalf("decode the disk cache entry: %v", err)
	}
	if want == "" || entry.AccessToken != want {
		t.Fatalf("the disk cache entry does not hold the re-minted token (it holds %s)", map[bool]string{true: "no token", false: "another token"}[entry.AccessToken == ""])
	}
}

// delegatedAuthHelper is a beads.credential/v1 helper: a shell script that
// records each request bd sends it and answers a 90 s Bearer.
type delegatedAuthHelper struct {
	path string
	log  string
}

type delegatedAuthHelperRequest struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Action     string `json:"action"`
	Origin     string `json:"origin"`
}

func writeDelegatedAuthHelper(t *testing.T, dir, token string) delegatedAuthHelper {
	t.Helper()
	h := delegatedAuthHelper{path: filepath.Join(dir, "bd-credential-a1"), log: filepath.Join(dir, "helper-requests")}
	// The request arrives in BEADS_CREDENTIAL_REQUEST, the action in argv;
	// the script uses shell builtins only, since bd runs it with a scrubbed
	// environment.
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$BEADS_CREDENTIAL_REQUEST" >> '%s'
if [ "$1" != get ]; then
  printf '%%s\n' '{"apiVersion":"beads.credential/v1","kind":"CredentialError","error":"unsupported_action"}'
  exit 1
fi
printf '%%s\n' '{"apiVersion":"beads.credential/v1","kind":"Credential","access_token":"%s","token_type":"Bearer","expires_in":%d}'
`, h.log, token, delegatedAuthLifetime)
	if err := os.WriteFile(h.path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h delegatedAuthHelper) requests(t *testing.T) []delegatedAuthHelperRequest {
	t.Helper()
	f, err := os.Open(h.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []delegatedAuthHelperRequest
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var req delegatedAuthHelperRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			t.Fatalf("decode a helper request: %v", err)
		}
		out = append(out, req)
	}
	return out
}

// privateTempDir is a 0700 temp dir: bd refuses a credentials directory, and
// a secret file, that grants anything to group or other.
func privateTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writePrivateFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}
