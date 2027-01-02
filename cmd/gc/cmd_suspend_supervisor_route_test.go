package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/citylayout"
)

// supervisorRouteRecorder is an httptest supervisor that records each request
// as "METHOD path body" and answers every one with success.
type supervisorRouteRecorder struct {
	mu       sync.Mutex
	requests []string
	srv      *httptest.Server
}

func newSupervisorRouteRecorder(t *testing.T) *supervisorRouteRecorder {
	t.Helper()
	r := &supervisorRouteRecorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.requests = append(r.requests, req.Method+" "+req.URL.Path+" "+string(b))
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *supervisorRouteRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

// stubUnknownHostingSupervisorRoute makes the API route see a live controller
// socket whose hosting mode is not reported (no [api] port in the test city),
// served by a supervisor at srvURL for cityName that requires no write grant.
func stubUnknownHostingSupervisorRoute(t *testing.T, srvURL, cityName string) {
	t.Helper()
	origIdentity, origSup := apiRouteControllerIdentityHook, apiRouteSupervisorClientHook
	origGrants, origWriteGrants := apiRouteSupervisorGrantsHook, apiRouteSupervisorWriteGrantsHook
	t.Cleanup(func() {
		apiRouteControllerIdentityHook = origIdentity
		apiRouteSupervisorClientHook = origSup
		apiRouteSupervisorGrantsHook = origGrants
		apiRouteSupervisorWriteGrantsHook = origWriteGrants
	})
	apiRouteControllerIdentityHook = func(string) controllerIdentityReply {
		return controllerIdentityReply{PID: 4242, HostingMode: controllerHostingUnknown}
	}
	apiRouteSupervisorClientHook = func(string) *api.Client {
		return api.NewCityScopedClient(srvURL, cityName)
	}
	apiRouteSupervisorGrantsHook = func() bool { return false }
	apiRouteSupervisorWriteGrantsHook = func() bool { return false }
}

// TestCmdSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort pins the
// supervisor-managed shape from PR #5696: a live per-city controller socket
// with no standalone [api] port, served by the supervisor. `gc suspend` and
// `gc resume` must reach the supervisor (PATCH /v0/city/{name}) so the
// controller sees the change, rather than falling back to a direct
// runtime-state write that cannot poke reconciliation.
func TestCmdSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort(t *testing.T) {
	t.Setenv("GC_NO_API", "")
	dir := newRealCityDir(t, "t")
	sup := newSupervisorRouteRecorder(t)
	stubUnknownHostingSupervisorRoute(t, sup.srv.URL, "t")

	origWake := citySuspensionWakeHook
	t.Cleanup(func() { citySuspensionWakeHook = origWake })
	wakes := 0
	citySuspensionWakeHook = func(string) error {
		wakes++
		return nil
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSuspend([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSuspend code = %d; stderr: %s", code, stderr.String())
	}
	if code := cmdResume([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdResume code = %d; stderr: %s", code, stderr.String())
	}

	got := sup.got()
	want := []string{
		`PATCH /v0/city/t {"suspended":true}`,
		`PATCH /v0/city/t {"suspended":false}`,
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("supervisor received %q, want %q — the CLI fell back to a direct runtime-state write", got, want)
	}
	if wakes != 0 {
		t.Fatalf("city wake hook called %d times, want 0 on the API path", wakes)
	}
	if _, err := os.Stat(citylayout.SuspensionStateFile(dir)); !os.IsNotExist(err) {
		t.Fatalf("runtime state file stat err = %v, want not-exist: the API path must not write it directly", err)
	}
}

// TestCmdRigSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort is the
// rig form of the supervisor-managed shape: `gc rig suspend` and `gc rig
// resume` reach the supervisor's rig actions instead of writing runtime state
// directly and reloading the controller.
func TestCmdRigSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort(t *testing.T) {
	t.Setenv("GC_NO_API", "")
	dir := filepath.Join(t.TempDir(), "t")
	rigDir := filepath.Join(dir, "frontend")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSchema2RigCity(t, dir, "t", "[workspace]\n\n[[rigs]]\nname = \"frontend\"\n",
		"workspace_name = \"t\"\n\n[[rig]]\nname = \"frontend\"\npath = "+strconv.Quote(rigDir)+"\n")
	t.Setenv("GC_CITY", dir)
	sup := newSupervisorRouteRecorder(t)
	stubUnknownHostingSupervisorRoute(t, sup.srv.URL, "t")

	origReload := sendReloadControlRequestHook
	t.Cleanup(func() { sendReloadControlRequestHook = origReload })
	reloads := 0
	sendReloadControlRequestHook = func(string, reloadControlRequest) (reloadControlReply, error) {
		reloads++
		return reloadControlReply{}, os.ErrNotExist
	}

	var stdout, stderr bytes.Buffer
	if code := cmdRigSuspend([]string{"frontend"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdRigSuspend code = %d; stderr: %s", code, stderr.String())
	}
	if code := cmdRigResume([]string{"frontend"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdRigResume code = %d; stderr: %s", code, stderr.String())
	}

	got := sup.got()
	want := []string{
		"POST /v0/city/t/rig/frontend/suspend ",
		"POST /v0/city/t/rig/frontend/resume ",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("supervisor received %q, want %q — the CLI fell back to a direct runtime-state write", got, want)
	}
	if reloads != 0 {
		t.Fatalf("controller reload requested %d times, want 0 on the API path", reloads)
	}
}
