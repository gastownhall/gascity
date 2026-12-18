//go:build integration

package beadstest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// StampingHop is a real bd serve, on a real Dolt server, behind a hop that
// applies the Beads Cloud gateway's actor stamping, with one client workspace
// attached to the hop by a real `bd connect` (D38).
//
// The hosted gateway overwrites the principal member of an issue or
// dependency write (top-level `actor`; `author` on a comment) with the
// verified subject of the caller's token before the request reaches bd serve.
// Nested members, such as an update's `patch.assignee` and its guards, pass
// through unchanged. Every agent of a local city shares the developer's token,
// so every agent's writes carry one subject. The hop maps each bearer token to
// a subject, refuses a request without a known token (401), stamps the body,
// and forwards to bd serve without the credential (bd serve runs
// unauthenticated on loopback).
type StampingHop struct {
	t      *testing.T
	bd     string
	root   string
	base   []string
	client string
	token  string
	host   string

	mu         sync.Mutex
	overridden []string
	writes     []StampedWrite
}

// StampedWrite is one stamped request as the hop forwarded it to bd serve:
// its route and its body after stamping, decoded one level deep.
type StampedWrite struct {
	Route string
	Body  map[string]json.RawMessage
}

// Member decodes the body member name into a string ("" when absent or not
// a string).
func (w StampedWrite) Member(name string) string {
	var value string
	_ = json.Unmarshal(w.Body[name], &value)
	return value
}

// PatchAssignee is the nested `patch.assignee` the write carried to bd serve,
// and whether it carried one.
func (w StampedWrite) PatchAssignee() (string, bool) {
	var patch map[string]json.RawMessage
	if json.Unmarshal(w.Body["patch"], &patch) != nil {
		return "", false
	}
	raw, ok := patch["assignee"]
	if !ok {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

// StampingHopSubject is the verified subject of the developer token every
// agent of the client workspace writes with.
const StampingHopSubject = "usr_d38developer"

// RequireStampingHopTools returns the bd under test when it can run the hop:
// preferred (the caller's GC_TEST_BD_BIN, read in the test itself), else bd
// on PATH, at bd 1.4 or later (bd serve and bd connect), with dolt on PATH.
// Otherwise the test is skipped.
func RequireStampingHopTools(t *testing.T, preferred string) string {
	t.Helper()
	bd := strings.TrimSpace(preferred)
	if bd == "" {
		found, err := exec.LookPath("bd")
		if err != nil {
			t.Skip("bd not found (set GC_TEST_BD_BIN to a bd 1.4.x)")
		}
		bd = found
	}
	if _, err := exec.LookPath("dolt"); err != nil {
		t.Skip("dolt not found")
	}
	out, err := exec.Command(bd, "version").Output()
	if err != nil {
		t.Skipf("bd version: %v", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 3 {
		t.Skipf("bd version printed %q", out)
	}
	parts := strings.SplitN(fields[2], ".", 3)
	major, _ := strconv.Atoi(parts[0])
	minor := 0
	if len(parts) > 1 {
		minor, _ = strconv.Atoi(parts[1])
	}
	if major < 1 || (major == 1 && minor < 4) {
		t.Skipf("bd %s has no bd serve / bd connect (needs 1.4 or later)", fields[2])
	}
	return bd
}

// StartStampingHop starts Dolt, bd serve, the stamping hop, and attaches a
// fresh client workspace to the hop. Everything is torn down at test end.
func StartStampingHop(t *testing.T, bd string) *StampingHop {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	for _, dir := range []string{home, filepath.Join(home, ".dolt"), filepath.Join(root, "dolt"), filepath.Join(root, "server"), filepath.Join(root, "client")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".dolt", "config_global.json"), []byte(`{"user.name":"d38 hop","user.email":"d38-hop@example.invalid","metrics.disabled":"true","versioncheck.disabled":"true"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	gitConfig := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(gitConfig, []byte("[user]\n\tname = d38 hop\n\temail = d38-hop@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &StampingHop{
		t:      t,
		bd:     bd,
		root:   root,
		client: filepath.Join(root, "client"),
		token:  "d38-developer-token",
		base: []string{
			"HOME=" + home,
			"PATH=" + os.Getenv("PATH"),
			"TMPDIR=" + os.TempDir(),
			"LANG=C.UTF-8",
			"DOLT_ROOT_PATH=" + home,
			"BD_NON_INTERACTIVE=1",
			"BD_DISABLE_METRICS=1",
			"DO_NOT_TRACK=1",
			"GIT_CONFIG_GLOBAL=" + gitConfig,
			"GIT_CONFIG_NOSYSTEM=1",
		},
	}

	doltPort := freeLoopbackPort(t)
	h.startDaemon("dolt", filepath.Join(root, "dolt"), nil, "dolt", "sql-server", "--host", "127.0.0.1", "--port", strconv.Itoa(doltPort), "--data-dir", filepath.Join(root, "dolt"))
	waitForPort(t, doltPort, 30*time.Second)

	server := filepath.Join(root, "server")
	h.mustRun(server, nil, "git", "init", "-q")
	h.mustRun(server, nil, bd, "init", "-p", "d38", "--skip-hooks", "--server", "--server-host", "127.0.0.1", "--server-port", strconv.Itoa(doltPort))

	servePort := freeLoopbackPort(t)
	h.startDaemon("bd serve", server, nil, bd, "serve", "--addr", "127.0.0.1:"+strconv.Itoa(servePort))
	waitForPort(t, servePort, 30*time.Second)

	target, err := url.Parse("http://127.0.0.1:" + strconv.Itoa(servePort))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		subject, ok := h.subjectFor(r.Header.Get("Authorization"))
		if !ok {
			http.Error(w, `{"error":"unauthenticated"}`, http.StatusUnauthorized)
			return
		}
		r.Header.Del("Authorization")
		if err := h.stamp(r, subject); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(hop.Close)
	hopURL, err := url.Parse(hop.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.host = hopURL.Host

	h.mustRun(h.client, []string{"BEADS_HTTP_TOKEN=" + h.host + "=" + h.token}, bd, "connect", hop.URL)
	return h
}

// ClientDir is the workspace attached to the hop (its .beads names backend
// "http").
func (h *StampingHop) ClientDir() string { return h.client }

// Env is the environment a bd child of the client workspace runs with: the
// hermetic base plus the developer's token for the hop.
func (h *StampingHop) Env() []string {
	return append(append([]string(nil), h.base...), "BEADS_HTTP_TOKEN="+h.host+"="+h.token)
}

// EnvMap is Env as a map, plus BEADS_ACTOR=actor when actor is set and
// BD_BIN pinned to the bd under test.
func (h *StampingHop) EnvMap(actor string) map[string]string {
	out := map[string]string{"BD_BIN": h.bd}
	for _, entry := range h.Env() {
		key, value, _ := strings.Cut(entry, "=")
		out[key] = value
	}
	if actor != "" {
		out["BEADS_ACTOR"] = actor
	}
	return out
}

// Bd runs the bd under test in the client workspace as actor and returns
// stdout, stderr and the exit code.
func (h *StampingHop) Bd(actor string, args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	env := h.Env()
	if actor != "" {
		env = append(env, "BEADS_ACTOR="+actor)
	}
	cmd := exec.Command(h.bd, args...)
	cmd.Dir = h.client
	cmd.Env = env
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code = 0
	if err != nil {
		code = -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		}
	}
	return out.String(), errOut.String(), code
}

// Create creates an open task as the developer and returns its id.
func (h *StampingHop) Create(title string) string {
	h.t.Helper()
	out, errOut, code := h.Bd("", "create", title, "--type", "task", "--json")
	if code != 0 {
		h.t.Fatalf("bd create %q: exit %d: %s", title, code, errOut)
	}
	var row struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &row); err != nil || row.ID == "" {
		h.t.Fatalf("bd create %q printed %q (%v)", title, out, err)
	}
	return row.ID
}

// Row is the status and assignee of id as the server stores them.
func (h *StampingHop) Row(id string) (status, assignee string) {
	h.t.Helper()
	out, errOut, code := h.Bd("", "show", id, "--json")
	if code != 0 {
		h.t.Fatalf("bd show %s: exit %d: %s", id, code, errOut)
	}
	var rows []struct {
		Status   string `json:"status"`
		Assignee string `json:"assignee"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 {
		h.t.Fatalf("bd show %s printed %q (%v)", id, out, err)
	}
	return rows[0].Status, rows[0].Assignee
}

// Writes returns every stamped request the hop forwarded, in order.
func (h *StampingHop) Writes() []StampedWrite {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]StampedWrite(nil), h.writes...)
}

// Overrides returns the caller-sent principals the hop overwrote, in order:
// "<route> <member>: <caller value>".
func (h *StampingHop) Overrides() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.overridden...)
}

func (h *StampingHop) subjectFor(authorization string) (string, bool) {
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || strings.TrimSpace(token) != h.token {
		return "", false
	}
	return StampingHopSubject, true
}

// stampMember mirrors the gateway's op table for the requests that carry a
// body: the top-level member the gateway overwrites with the verified
// subject. A read is never stamped (GET, and batchGet, a read sent as POST),
// and neither is a write that names no principal.
func stampMember(method, route string) string {
	switch {
	case method == http.MethodGet, method == http.MethodDelete:
		return ""
	case route == "/v0/beads/issues:batchGet":
		return ""
	case strings.HasPrefix(route, "/v0/beads/issues/") && strings.HasSuffix(route, "/comments"):
		return "author"
	case strings.HasPrefix(route, "/v0/beads/issues"),
		route == "/v0/beads/dependencies:add", route == "/v0/beads/dependencies:remove":
		return "actor"
	}
	return ""
}

func (h *StampingHop) stamp(r *http.Request, subject string) error {
	member := stampMember(r.Method, r.URL.Path)
	if member == "" || r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	_ = r.Body.Close()
	if len(bytes.TrimSpace(data)) > 0 {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(data, &body); err == nil {
			if prior, ok := body[member]; ok {
				var priorValue string
				if json.Unmarshal(prior, &priorValue) != nil || priorValue != subject {
					h.mu.Lock()
					h.overridden = append(h.overridden, r.URL.Path+" "+member+": "+string(prior))
					h.mu.Unlock()
				}
			}
			body[member], _ = json.Marshal(subject)
			data, _ = json.Marshal(body)
			h.mu.Lock()
			h.writes = append(h.writes, StampedWrite{Route: r.URL.Path, Body: body})
			h.mu.Unlock()
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
	r.Header.Set("Content-Length", strconv.Itoa(len(data)))
	return nil
}

func (h *StampingHop) mustRun(dir string, extraEnv []string, name string, args ...string) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), h.base...), extraEnv...)
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

func (h *StampingHop) startDaemon(label, dir string, extraEnv []string, name string, args ...string) {
	h.t.Helper()
	logPath := filepath.Join(h.root, strings.ReplaceAll(label, " ", "-")+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		h.t.Fatal(err)
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), h.base...), extraEnv...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		h.t.Fatalf("starting %s: %v", label, err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	h.t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		_ = logFile.Close()
		if h.t.Failed() {
			if f, err := os.Open(logPath); err == nil {
				scanner := bufio.NewScanner(f)
				for scanner.Scan() {
					h.t.Logf("%s: %s", label, scanner.Text())
				}
				_ = f.Close()
			}
		}
	})
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func waitForPort(t *testing.T, port int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("port %d never answered: %v", port, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// LocalBdWorkspace creates a local (embedded Dolt) bd workspace with the bd
// under test and returns its directory and the hermetic environment its bd
// children run with (BD_BIN pinned). It is the local-scope control for the
// D38 tests: nothing about it is http.
func LocalBdWorkspace(t *testing.T, bd string) (dir string, env map[string]string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	dir = filepath.Join(root, "ws")
	for _, d := range []string{home, filepath.Join(home, ".dolt"), dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".dolt", "config_global.json"), []byte(`{"user.name":"d38 local","user.email":"d38-local@example.invalid","metrics.disabled":"true","versioncheck.disabled":"true"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	gitConfig := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(gitConfig, []byte("[user]\n\tname = d38 local\n\temail = d38-local@example.invalid\n[init]\n\tdefaultBranch = main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env = map[string]string{
		"HOME":                home,
		"PATH":                os.Getenv("PATH"),
		"TMPDIR":              os.TempDir(),
		"LANG":                "C.UTF-8",
		"DOLT_ROOT_PATH":      home,
		"BD_NON_INTERACTIVE":  "1",
		"BD_DISABLE_METRICS":  "1",
		"DO_NOT_TRACK":        "1",
		"GIT_CONFIG_GLOBAL":   gitConfig,
		"GIT_CONFIG_NOSYSTEM": "1",
		"BD_BIN":              bd,
	}
	envList := make([]string, 0, len(env))
	for key, value := range env {
		envList = append(envList, key+"="+value)
	}
	for _, args := range [][]string{{"git", "init", "-q"}, {bd, "init", "-p", "loc", "--skip-hooks"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = envList
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	return dir, env
}
