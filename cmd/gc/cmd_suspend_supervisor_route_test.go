package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
)

// TestCmdSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort pins the
// supervisor-managed shape from PR #5696: a live per-city controller socket
// with no standalone [api] port, served by the supervisor. `gc suspend` and
// `gc resume` must reach the supervisor (PATCH /v0/city/{name}) so the
// controller sees the change, rather than falling back to a direct
// runtime-state write that cannot poke reconciliation.
func TestCmdSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort(t *testing.T) {
	t.Setenv("GC_NO_API", "")
	dir := newRealCityDir(t, "t")

	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.Method+" "+r.URL.Path+" "+string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)

	origIdentity, origSup := apiRouteControllerIdentityHook, apiRouteSupervisorClientHook
	origGrants, origWriteGrants := apiRouteSupervisorGrantsHook, apiRouteSupervisorWriteGrantsHook
	t.Cleanup(func() {
		apiRouteControllerIdentityHook = origIdentity
		apiRouteSupervisorClientHook = origSup
		apiRouteSupervisorGrantsHook = origGrants
		apiRouteSupervisorWriteGrantsHook = origWriteGrants
	})
	// Live controller socket whose hosting mode is not reported, and no
	// [api] port in city.toml: the supervisor is the only endpoint.
	apiRouteControllerIdentityHook = func(string) controllerIdentityReply {
		return controllerIdentityReply{PID: 4242, HostingMode: controllerHostingUnknown}
	}
	apiRouteSupervisorClientHook = func(string) *api.Client {
		return api.NewCityScopedClient(srv.URL, "t")
	}
	apiRouteSupervisorGrantsHook = func() bool { return false }
	apiRouteSupervisorWriteGrantsHook = func() bool { return false }

	// The API path pokes the controller itself: the direct-write wake hook
	// must never fire.
	origWake := citySuspensionWakeHook
	t.Cleanup(func() { citySuspensionWakeHook = origWake })
	citySuspensionWakeHook = func(string) error {
		t.Error("city suspension wake hook called on the API path")
		return nil
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSuspend([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSuspend code = %d; stderr: %s", code, stderr.String())
	}
	if code := cmdResume([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdResume code = %d; stderr: %s", code, stderr.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("supervisor received %d requests, want 2 (suspend + resume PATCH); got %q — the CLI fell back to a direct runtime-state write", len(bodies), bodies)
	}
	want := []string{
		"PATCH /v0/city/t " + `{"suspended":true}`,
		"PATCH /v0/city/t " + `{"suspended":false}`,
	}
	for i, w := range want {
		if bodies[i] != w {
			t.Fatalf("supervisor request %d = %q, want %q", i, bodies[i], w)
		}
	}
	// The API path owns the change: the CLI never writes the runtime state
	// file behind the controller's back.
	if _, err := os.Stat(filepath.Join(dir, ".gc", "runtime", "suspension-state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runtime state file written by the CLI: stat err = %v, want not-exist", err)
	}
}
