package workspacesvc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/platform/filelock"
	"github.com/gastownhall/gascity/internal/runtime"
)

// TestReloadPortHelper records each launch, takes the optional exclusive lock
// that stands in for a fixed port, then serves as the standard helper does.
// Like a bound port, the lock is refused while another process holds it and is
// released when its holder exits.
func TestReloadPortHelper(t *testing.T) {
	var args []string
	for i, arg := range os.Args {
		if arg == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		return
	}
	if len(args) != 3 {
		t.Fatalf("helper arguments: %v", args)
	}
	f, err := os.OpenFile(args[1], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("start\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if args[2] == "fail" {
		t.Fatal("deliberate construction failure")
	}
	if args[0] != "" {
		port, err := os.OpenFile(args[0], os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer port.Close() //nolint:errcheck // test helper cleanup
		lock, err := filelock.Acquire(port, filelock.Options{Mode: filelock.Exclusive, NonBlocking: true})
		if err != nil {
			t.Fatalf("take fixed port: %v", err)
		}
		defer lock.Release() //nolint:errcheck // test helper cleanup
	}
	TestProxyProcessHelper(t)
}

type reloadAttemptCase struct {
	mode                      string
	old, fixedPort, wantReady bool
	wantAttempts              int
}

func TestReloadFixedPortReplacement(t *testing.T) {
	testReloadAttempts(t, reloadAttemptCase{old: true, fixedPort: true, wantReady: true, wantAttempts: 2})
}

func TestReloadReplacementFailureRetriesOnce(t *testing.T) {
	testReloadAttempts(t, reloadAttemptCase{old: true, mode: "fail", wantAttempts: 2})
}

func TestReloadFirstStartFailureTriesOnce(t *testing.T) {
	testReloadAttempts(t, reloadAttemptCase{mode: "fail", wantAttempts: 1})
}

func TestReloadOverlappingReplacementTriesOnce(t *testing.T) {
	testReloadAttempts(t, reloadAttemptCase{old: true, wantReady: true, wantAttempts: 1})
}

func testReloadAttempts(t *testing.T, tc reloadAttemptCase) {
	t.Helper()
	t.Setenv("GC_SERVICE_HELPER", "1")
	setHelperPassthrough(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	count := filepath.Join(dir, "starts")
	port := ""
	if tc.fixedPort {
		port = filepath.Join(dir, "port")
	}
	command := func(mode string) []string {
		return []string{exe, "-test.run=^TestReloadPortHelper$", "--", port, count, mode}
	}
	svc := config.Service{Name: "bridge", Kind: "proxy_process", Process: config.ServiceProcessConfig{Command: command("old"), HealthPath: "/healthz"}}
	rt := &testRuntime{cityPath: t.TempDir(), cityName: "test-city", cfg: &config.City{}, sp: runtime.NewFake(), store: beads.NewMemStore()}
	mgr := NewManager(rt)
	t.Cleanup(func() {
		if err := mgr.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	var oldDone <-chan struct{}
	if tc.old {
		rt.cfg.Services = []config.Service{svc}
		if err := mgr.Reload(); err != nil {
			t.Fatal(err)
		}
		old, ok := mgr.entries[svc.Name].inst.(*proxyProcessInstance)
		if !ok {
			t.Fatalf("initial service did not start: %+v", mgr.entries[svc.Name].status)
		}
		oldDone = old.doneCh
		if err := os.Remove(count); err != nil {
			t.Fatal(err)
		}
	}
	svc.Process.Command = command(tc.mode)
	rt.cfg.Services = []config.Service{svc}
	if err := mgr.Reload(); err != nil {
		t.Fatal(err)
	}
	if oldDone != nil {
		select {
		case <-oldDone:
		default:
			t.Fatal("old process has not exited")
		}
	}
	data, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "start\n"); got != tc.wantAttempts {
		t.Errorf("construction attempts = %d, want %d", got, tc.wantAttempts)
	}
	e := mgr.entries[svc.Name]
	if tc.wantReady {
		if e.inst == nil || e.status.LocalState != "ready" || !e.nextConstructionRetry.IsZero() {
			t.Fatalf("entry = %+v, want ready without retry", e)
		}
		rec := httptest.NewRecorder()
		if !mgr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/svc/bridge/check", nil)) || rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "GET /check" {
			t.Fatalf("proxy response = %d %q", rec.Code, rec.Body.String())
		}
	} else if e.inst != nil || e.status.LocalState != "config_error" || e.nextConstructionRetry.IsZero() {
		t.Fatalf("entry = %+v, want config_error with retry", e)
	}
}
