package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/config"
)

// TestCmdRigSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort is
// AC-2 of PR #5696: for the same supervisor-managed shape (live controller
// socket of unknown hosting mode, no standalone [api] port, supervisor
// requiring no write grant), `gc rig suspend` and `gc rig resume` reach the
// supervisor (POST /v0/city/{name}/rig/{rig}/{action}) instead of taking the
// direct runtime-state write, which would also have to reload the controller
// for its rig store to pick up the changed background-refresh gate. No
// controller reload request is sent: the API mutation pokes the controller
// itself.
func TestCmdRigSuspendResumeRouteThroughSupervisorWithoutStandaloneAPIPort(t *testing.T) {
	t.Setenv("GC_NO_API", "")
	configureIsolatedRuntimeEnv(t)
	resetFlags(t)

	root := t.TempDir()
	cityPath := filepath.Join(root, "t")
	rigDir := filepath.Join(cityPath, "rigs", "rig1")
	if err := os.MkdirAll(filepath.Join(rigDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultCity("t")
	cfg.Rigs = []config.Rig{{Name: "rig1", Path: rigDir}}
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	// Test binaries refuse ambient cwd city discovery; name the city
	// explicitly so resolveContext targets it.
	t.Setenv("GC_CITY_PATH", cityPath)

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

	var reloads int
	origReload := sendReloadControlRequestHook
	t.Cleanup(func() { sendReloadControlRequestHook = origReload })
	sendReloadControlRequestHook = func(string, reloadControlRequest) (reloadControlReply, error) {
		mu.Lock()
		reloads++
		mu.Unlock()
		return reloadControlReply{}, errors.New("unexpected controller reload request")
	}

	var stdout, stderr bytes.Buffer
	if code := cmdRigSuspend([]string{"rig1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdRigSuspend code = %d; stderr: %s", code, stderr.String())
	}
	if code := cmdRigResume([]string{"rig1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdRigResume code = %d; stderr: %s", code, stderr.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("supervisor received %d requests, want 2 (rig suspend + resume POST); got %q — the CLI fell back to a direct runtime-state write", len(bodies), bodies)
	}
	want := []string{
		"POST /v0/city/t/rig/rig1/suspend",
		"POST /v0/city/t/rig/rig1/resume",
	}
	for i, w := range want {
		if got := strings.TrimSpace(bodies[i]); got != w {
			t.Fatalf("supervisor request %d = %q, want %q", i, got, w)
		}
	}
	if reloads != 0 {
		t.Fatalf("direct-write controller reload sent %d request(s), want 0 — the API mutation pokes the controller itself", reloads)
	}
}
