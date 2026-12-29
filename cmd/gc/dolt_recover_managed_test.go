package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

func TestRecoverManagedDoltExistingObserveTimeout(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{
		{name: "zero defaults to 5s", timeout: 0, want: 5 * time.Second},
		{name: "negative defaults to 5s", timeout: -1, want: 5 * time.Second},
		{name: "below 5s returns input", timeout: 2 * time.Second, want: 2 * time.Second},
		{name: "exactly 5s returns 5s", timeout: 5 * time.Second, want: 5 * time.Second},
		{name: "above 5s capped at 5s", timeout: 30 * time.Second, want: 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := recoverManagedDoltExistingObserveTimeout(tt.timeout); got != tt.want {
				t.Errorf("recoverManagedDoltExistingObserveTimeout(%v) = %v, want %v", tt.timeout, got, tt.want)
			}
		})
	}
}

// TestRecoverManagedDoltRefusesProviderOwnedScopesBeforeLifecycleOps keeps
// the legacy managed-Dolt recovery path out of scopes whose lifecycle is
// already assigned to bd. The injected operations make any probe, health,
// stop, cleanup, start, or runtime publication observable.
func TestRecoverManagedDoltRefusesProviderOwnedScopesBeforeLifecycleOps(t *testing.T) {
	for _, tc := range []struct {
		name        string
		setup       func(t *testing.T, city string)
		wantBlocked bool
	}{
		{
			name: "initializing provider ownership",
			setup: func(t *testing.T, city string) {
				t.Helper()
				if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
					t.Fatal(err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "ready provider ownership",
			setup: func(t *testing.T, city string) {
				t.Helper()
				if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
					t.Fatal(err)
				}
				if err := markProviderScopeOwnershipReady(city, city); err != nil {
					t.Fatal(err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "corrupt provider ownership journal",
			setup: func(t *testing.T, city string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(providerScopeOwnershipPath(city), []byte("not json"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantBlocked: true,
		},
		{
			name: "legacy absent journal remains admitted",
			setup: func(t *testing.T, city string) {
				t.Helper()
				writeMinimalCityToml(t, city)
			},
			wantBlocked: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			tc.setup(t, city)
			var calls []string
			ops := managedDoltRecoveryOps{
				queryProbe: func(string, string, string) error { calls = append(calls, "query"); return errors.New("unavailable") },
				healthCheck: func(string, string, string) (managedDoltSQLHealthReport, error) {
					calls = append(calls, "health")
					return managedDoltSQLHealthReport{}, nil
				},
				stop: func(string, string) (managedDoltStopReport, error) {
					calls = append(calls, "stop")
					return managedDoltStopReport{}, nil
				},
				preflightCleanup: func(string) error { calls = append(calls, "preflight"); return errors.New("stop after admission") },
				start: func(string, string, string, string, string, time.Duration) (managedDoltStartReport, error) {
					calls = append(calls, "start")
					return managedDoltStartReport{}, nil
				},
				publish: func(string) error { calls = append(calls, "publish"); return nil },
				failedCleanup: func(_ string, _ managedDoltCleanupTarget, _ int, cause error) error {
					calls = append(calls, "failed-cleanup")
					return cause
				},
			}
			_, err := recoverManagedDoltProcessWithOps(city, "127.0.0.1", "3307", "root", "warning", time.Second, ops)
			if tc.wantBlocked {
				if err == nil || !strings.Contains(err.Error(), "provider scope ownership") {
					t.Fatalf("recover error = %v, want provider ownership refusal", err)
				}
				if len(calls) != 0 {
					t.Fatalf("provider-owned recovery invoked lifecycle operations: %v", calls)
				}
				return
			}
			if err == nil || strings.Contains(err.Error(), "provider scope ownership") {
				t.Fatalf("legacy recovery error = %v, want later recovery failure rather than ownership admission", err)
			}
			if len(calls) == 0 {
				t.Fatal("legacy recovery performed no lifecycle operation")
			}
		})
	}
}

func TestManagedDoltLifecycleOwnedDefersToProviderScopeOwnership(t *testing.T) {
	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"owned\"\n\n[beads]\nprovider = \"bd\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	owned, err := managedDoltLifecycleOwned(city)
	if err != nil || owned {
		t.Fatalf("managed lifecycle ownership with generic provider journal = (%t, %v), want (false, nil)", owned, err)
	}
	if err := os.WriteFile(providerScopeOwnershipPath(city), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := managedDoltLifecycleOwned(city); err == nil || !strings.Contains(err.Error(), "provider scope ownership") {
		t.Fatalf("corrupt provider ownership journal error = %v, want fail-closed ownership error", err)
	}
}

// TestManagedDoltLifecycleOwnedDefersToAnUnjournaledProxiedBinding covers the
// shape `gc beads city migrate-proxied` leaves behind: bd's proxied binding and
// no journal record, because the migration deliberately journals nothing. Asking
// the journal alone called that city gc-managed, so the controller forked a
// provider health op for the city and every rig on every reconcile tick while a
// freshly journaled proxied city — the default topology — got none.
func TestManagedDoltLifecycleOwnedDefersToAnUnjournaledProxiedBinding(t *testing.T) {
	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"migrated\"\n\n[beads]\nprovider = \"bd\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(city, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(city, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "proxied-server",
		DoltDatabase: "hq",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(providerScopeOwnershipPath(city)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture journaled ownership: %v", err)
	}
	if owned, err := cityScopeProviderOwned(city); err != nil || !owned {
		t.Fatalf("cityScopeProviderOwned = (%t, %v), want the binding classified as provider-owned", owned, err)
	}
	if owned, err := managedDoltLifecycleOwned(city); err != nil || owned {
		t.Fatalf("managedDoltLifecycleOwned = (%t, %v), want (false, nil)", owned, err)
	}

	// The tick consequence: no provider health fan-out for a city gc does not
	// own the Dolt runtime of.
	var health int
	ensureManagedDoltPublishedForRuntime(city, io.Discard, "test", func(string) error {
		health++
		return nil
	}, managedDoltLifecycleOwned, func(string) string { return "" })
	if health != 0 {
		t.Fatalf("controller ran %d provider health ops for a bd-owned proxied city, want 0", health)
	}
}

func TestRecoverManagedDoltShouldReuseExisting(t *testing.T) {
	tests := []struct {
		name          string
		existingPort  int
		requestedPort string
		want          bool
	}{
		{name: "zero port never reuses", existingPort: 0, requestedPort: "3306", want: false},
		{name: "negative port never reuses", existingPort: -1, requestedPort: "3306", want: false},
		{name: "empty requested always reuses", existingPort: 3306, requestedPort: "", want: true},
		{name: "whitespace requested always reuses", existingPort: 3306, requestedPort: "  ", want: true},
		{name: "different port reuses", existingPort: 3307, requestedPort: "3306", want: true},
		{name: "same port does not reuse", existingPort: 3306, requestedPort: "3306", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := recoverManagedDoltShouldReuseExisting(tt.existingPort, tt.requestedPort); got != tt.want {
				t.Errorf("recoverManagedDoltShouldReuseExisting(%d, %q) = %v, want %v",
					tt.existingPort, tt.requestedPort, got, tt.want)
			}
		})
	}
}

func TestManagedDoltRecoverFields(t *testing.T) {
	report := managedDoltRecoverReport{
		DiagnosedReadOnly: true,
		HadPID:            true,
		Forced:            false,
		Ready:             true,
		PID:               9876,
		Port:              3311,
		Healthy:           true,
		Restarted:         true,
	}
	fields := managedDoltRecoverFields(report)
	want := []string{
		"diagnosed_read_only\ttrue",
		"had_pid\ttrue",
		"forced\tfalse",
		"ready\ttrue",
		"ready_inconclusive\tfalse",
		"pid\t9876",
		"port\t3311",
		"healthy\ttrue",
		"restarted\ttrue",
	}
	if len(fields) != len(want) {
		t.Fatalf("got %d fields, want %d", len(fields), len(want))
	}
	for i, w := range want {
		if fields[i] != w {
			t.Errorf("fields[%d] = %q, want %q", i, fields[i], w)
		}
	}
}

func TestRecoverManagedDoltProcessWithOps(t *testing.T) {
	queryErr := errors.New("query unavailable")
	stopErr := errors.New("stop failed")
	preflightErr := errors.New("preflight failed")
	startErr := errors.New("start failed")
	healthErr := errors.New("health failed")
	publishErr := errors.New("publish failed")
	cleanupErr := errors.New("cleanup failed")

	type testCase struct {
		name         string
		stopReport   managedDoltStopReport
		stopErr      error
		preflightErr error
		startReport  managedDoltStartReport
		startErr     error
		healthReport managedDoltSQLHealthReport
		healthErr    error
		publishErr   error
		cleanupErr   error
		wantReport   managedDoltRecoverReport
		wantErrIs    error
		wantErrText  string
		wantOps      []string
	}

	const (
		cityToken = "$CITY"
		queryOp   = "query host=127.0.0.1 port=3306 user=root"
		stopOp    = "stop city=$CITY port=3306"
		preflight = "preflight city=$CITY"
		startOp   = "start city=$CITY host=127.0.0.1 port=3306 user=root log=warning timeout=2s"
		healthOp  = "health host=127.0.0.1 port=4407 user=root"
		publishOp = "publish city=$CITY"
	)
	baseStop := managedDoltStopReport{HadPID: true, PID: 111}
	baseStart := managedDoltStartReport{Ready: true, PID: 222, Port: 4407}
	baseReport := managedDoltRecoverReport{
		HadPID:    true,
		Ready:     true,
		PID:       222,
		Port:      4407,
		Healthy:   true,
		Restarted: true,
	}
	tests := []testCase{
		{
			name:         "unknown no-user final health succeeds",
			stopReport:   baseStop,
			startReport:  baseStart,
			healthReport: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "unknown"},
			wantReport:   baseReport,
			wantOps:      []string{queryOp, stopOp, preflight, startOp, healthOp, publishOp},
		},
		{
			name:         "writable final health succeeds",
			stopReport:   baseStop,
			startReport:  baseStart,
			healthReport: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "false"},
			wantReport:   baseReport,
			wantOps:      []string{queryOp, stopOp, preflight, startOp, healthOp, publishOp},
		},
		{
			name:         "stop error is ignored and report is retained",
			stopReport:   managedDoltStopReport{HadPID: true, PID: 111, Forced: true},
			stopErr:      stopErr,
			startReport:  baseStart,
			healthReport: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "false"},
			wantReport: managedDoltRecoverReport{
				HadPID: true, Forced: true, Ready: true, PID: 222, Port: 4407, Healthy: true, Restarted: true,
			},
			wantOps: []string{queryOp, stopOp, preflight, startOp, healthOp, publishOp},
		},
		{
			name:         "preflight failure cleans stopped process at requested port",
			stopReport:   baseStop,
			preflightErr: preflightErr,
			cleanupErr:   cleanupErr,
			wantReport: managedDoltRecoverReport{
				HadPID: true, PID: 111, Port: 3306,
			},
			wantErrIs:   cleanupErr,
			wantErrText: cleanupErr.Error(),
			wantOps: []string{
				queryOp, stopOp, preflight,
				"cleanup city=$CITY pid=111 port=3306 cause=preflight failed",
			},
		},
		{
			name:        "start failure returns start report without coordinator cleanup",
			stopReport:  baseStop,
			startReport: managedDoltStartReport{PID: 222, Port: 4407, AddressInUse: true, Attempts: 2},
			startErr:    startErr,
			wantReport: managedDoltRecoverReport{
				HadPID: true, PID: 222, Port: 4407, Restarted: true,
			},
			wantErrIs:   startErr,
			wantErrText: startErr.Error(),
			wantOps:     []string{queryOp, stopOp, preflight, startOp},
		},
		{
			name:        "final health error cleans replacement at resolved port",
			stopReport:  baseStop,
			startReport: baseStart,
			healthErr:   healthErr,
			cleanupErr:  cleanupErr,
			wantReport: managedDoltRecoverReport{
				HadPID: true, Ready: true, PID: 222, Port: 4407, Restarted: true,
			},
			wantErrIs:   cleanupErr,
			wantErrText: cleanupErr.Error(),
			wantOps: []string{
				queryOp, stopOp, preflight, startOp, healthOp,
				"cleanup city=$CITY pid=222 port=4407 cause=health failed",
			},
		},
		{
			name:         "still read-only cleans replacement",
			stopReport:   baseStop,
			startReport:  baseStart,
			healthReport: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "true"},
			wantReport: managedDoltRecoverReport{
				HadPID: true, Ready: true, PID: 222, Port: 4407, Restarted: true,
			},
			wantErrText: "dolt server on 127.0.0.1:4407 is still read-only after recovery",
			wantOps: []string{
				queryOp, stopOp, preflight, startOp, healthOp,
				"cleanup city=$CITY pid=222 port=4407 cause=dolt server on 127.0.0.1:4407 is still read-only after recovery",
			},
		},
		{
			name:         "query-not-ready cleans replacement",
			stopReport:   baseStop,
			startReport:  baseStart,
			healthReport: managedDoltSQLHealthReport{ReadOnly: "false"},
			wantReport: managedDoltRecoverReport{
				HadPID: true, Ready: true, PID: 222, Port: 4407, Restarted: true,
			},
			wantErrText: "dolt server on 127.0.0.1:4407 is not query-ready after recovery",
			wantOps: []string{
				queryOp, stopOp, preflight, startOp, healthOp,
				"cleanup city=$CITY pid=222 port=4407 cause=dolt server on 127.0.0.1:4407 is not query-ready after recovery",
			},
		},
		{
			name:         "publication failure cleans replacement",
			stopReport:   baseStop,
			startReport:  baseStart,
			healthReport: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "false"},
			publishErr:   publishErr,
			wantReport:   baseReport,
			wantErrIs:    publishErr,
			wantErrText:  "publish managed dolt runtime state: publish failed",
			wantOps: []string{
				queryOp, stopOp, preflight, startOp, healthOp, publishOp,
				"cleanup city=$CITY pid=222 port=4407 cause=publish managed dolt runtime state: publish failed",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cityPath := t.TempDir()
			writeMinimalCityToml(t, cityPath)
			var gotOps []string
			ops := managedDoltRecoveryOps{
				queryProbe: func(host, port, user string) error {
					gotOps = append(gotOps, fmt.Sprintf("query host=%s port=%s user=%s", host, port, user))
					return queryErr
				},
				healthCheck: func(host, port, user string) (managedDoltSQLHealthReport, error) {
					gotOps = append(gotOps, fmt.Sprintf("health host=%s port=%s user=%s", host, port, user))
					return tt.healthReport, tt.healthErr
				},
				stop: func(cityPath, port string) (managedDoltStopReport, error) {
					gotOps = append(gotOps, fmt.Sprintf("stop city=%s port=%s", cityPath, port))
					return tt.stopReport, tt.stopErr
				},
				preflightCleanup: func(cityPath string) error {
					gotOps = append(gotOps, "preflight city="+cityPath)
					return tt.preflightErr
				},
				start: func(cityPath, host, port, user, logLevel string, timeout time.Duration) (managedDoltStartReport, error) {
					gotOps = append(gotOps, fmt.Sprintf("start city=%s host=%s port=%s user=%s log=%s timeout=%s", cityPath, host, port, user, logLevel, timeout))
					return tt.startReport, tt.startErr
				},
				publish: func(cityPath string) error {
					gotOps = append(gotOps, "publish city="+cityPath)
					return tt.publishErr
				},
				failedCleanup: func(cityPath string, target managedDoltCleanupTarget, port int, cause error) error {
					gotOps = append(gotOps, fmt.Sprintf("cleanup city=%s pid=%d port=%d cause=%v", cityPath, target.PID, port, cause))
					if tt.cleanupErr != nil {
						return tt.cleanupErr
					}
					return cause
				},
			}

			gotReport, gotErr := recoverManagedDoltProcessWithOps(
				cityPath, "127.0.0.1", "3306", "root", "warning", 2*time.Second, ops,
			)
			if gotReport != tt.wantReport {
				t.Errorf("report = %+v, want %+v", gotReport, tt.wantReport)
			}
			switch {
			case tt.wantErrIs != nil && !errors.Is(gotErr, tt.wantErrIs):
				t.Errorf("error = %v, want errors.Is(_, %v)", gotErr, tt.wantErrIs)
			case tt.wantErrIs == nil && tt.wantErrText == "" && gotErr != nil:
				t.Errorf("error = %v, want nil", gotErr)
			}
			if tt.wantErrText != "" && (gotErr == nil || gotErr.Error() != tt.wantErrText) {
				t.Errorf("error = %v, want text %q", gotErr, tt.wantErrText)
			}
			wantOps := make([]string, len(tt.wantOps))
			for i, op := range tt.wantOps {
				wantOps[i] = strings.ReplaceAll(op, cityToken, cityPath)
			}
			if strings.Join(gotOps, "\n") != strings.Join(wantOps, "\n") {
				t.Errorf("operations:\n%s\nwant:\n%s", strings.Join(gotOps, "\n"), strings.Join(wantOps, "\n"))
			}
		})
	}
}

func TestCleanupFailedManagedDoltRecovery_NilCause(t *testing.T) {
	if err := cleanupFailedManagedDoltRecovery("/nonexistent", managedDoltCleanupTarget{}, 0, nil); err != nil {
		t.Errorf("cleanupFailedManagedDoltRecovery(nil cause) = %v, want nil", err)
	}
}

func TestCleanupFailedManagedDoltRecovery_ClearsRuntimeAndPublishedState(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`[workspace]
name = "cleanup-test"

[beads]
provider = "bd"
backend = "dolt"
`), 0o644); err != nil {
		t.Fatalf("write city config: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
		t.Fatalf("create beads dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "config.yaml"), []byte("issue_prefix: gc\ngc.endpoint_origin: managed_city\ngc.endpoint_status: verified\ndolt.auto-start: false\n"), 0o644); err != nil {
		t.Fatalf("write beads config: %v", err)
	}
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		t.Fatalf("managedDoltLifecycleOwned: %v", err)
	}
	if !owned {
		t.Fatal("managedDoltLifecycleOwned = false, want true for managed bd city")
	}

	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	const (
		pid  = 4242
		port = 33123
	)
	state := doltRuntimeState{
		Running:   true,
		PID:       pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: "2026-07-21T00:00:00Z",
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, state); err != nil {
		t.Fatalf("write provider runtime state: %v", err)
	}
	if err := os.WriteFile(layout.PIDFile, []byte("4242\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), state); err != nil {
		t.Fatalf("write published runtime state: %v", err)
	}

	cause := errors.New("preflight cleanup failed")
	err = cleanupFailedManagedDoltRecovery(cityPath, managedDoltCleanupTarget{}, port, cause)
	if !errors.Is(err, cause) {
		t.Fatalf("cleanupFailedManagedDoltRecovery error = %v, want sentinel cause", err)
	}

	got, err := readDoltRuntimeStateFile(layout.StateFile)
	if err != nil {
		t.Fatalf("read provider runtime state: %v", err)
	}
	if got.Running || got.PID != 0 || got.Port != port {
		t.Fatalf("provider runtime state = {Running:%v PID:%d Port:%d}, want {Running:false PID:0 Port:%d}", got.Running, got.PID, got.Port, port)
	}
	if _, err := os.Stat(layout.PIDFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pid file stat error = %v, want os.ErrNotExist", err)
	}
	if _, err := os.Stat(managedDoltStatePath(cityPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published runtime state stat error = %v, want os.ErrNotExist", err)
	}
}

func TestRecoverManagedDoltObservedRebindPossible(t *testing.T) {
	t.Run("empty port always possible", func(t *testing.T) {
		if !recoverManagedDoltObservedRebindPossible(t.TempDir(), "") {
			t.Error("empty requestedPort should return true")
		}
	})

	t.Run("no state files returns false", func(t *testing.T) {
		if recoverManagedDoltObservedRebindPossible(t.TempDir(), "3306") {
			t.Error("missing state files should return false")
		}
	})

	t.Run("state with different port returns true", func(t *testing.T) {
		cityPath := t.TempDir()
		statePath := providerManagedDoltStatePath(cityPath)
		if err := writeDoltRuntimeStateFile(statePath, doltRuntimeState{
			Running: true,
			PID:     1234,
			Port:    3307,
		}); err != nil {
			t.Fatalf("writeDoltRuntimeStateFile: %v", err)
		}
		if !recoverManagedDoltObservedRebindPossible(cityPath, "3306") {
			t.Error("different port should return true")
		}
	})

	t.Run("state with same port returns false", func(t *testing.T) {
		cityPath := t.TempDir()
		statePath := providerManagedDoltStatePath(cityPath)
		if err := writeDoltRuntimeStateFile(statePath, doltRuntimeState{
			Running: true,
			PID:     1234,
			Port:    3306,
		}); err != nil {
			t.Fatalf("writeDoltRuntimeStateFile: %v", err)
		}
		if recoverManagedDoltObservedRebindPossible(cityPath, "3306") {
			t.Error("same port should return false")
		}
	})
}

func TestRecoverManagedDoltObservedPortUsesAlternatePublishedState(t *testing.T) {
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	if err := writeDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath), doltRuntimeState{
		Running: true,
		PID:     1234,
		Port:    36267,
	}); err != nil {
		t.Fatalf("write provider state: %v", err)
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running: true,
		PID:     5678,
		Port:    36266,
	}); err != nil {
		t.Fatalf("write published state: %v", err)
	}

	if got := recoverManagedDoltObservedPort(cityPath, "36267"); got != "36266" {
		t.Fatalf("recoverManagedDoltObservedPort() = %q, want alternate published port 36266", got)
	}
}

func setupRecoveryTestCity(t *testing.T) string {
	t.Helper()
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	packStateDir := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt")
	if err := os.MkdirAll(packStateDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads", "dolt"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	t.Setenv("GC_DOLT_PASSWORD", "test")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	return cityPath
}

func writeRecoveryRuntimeState(t *testing.T, cityPath string, pid, port int) {
	t.Helper()
	if err := writeDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath), doltRuntimeState{
		Running:   true,
		PID:       pid,
		Port:      port,
		DataDir:   filepath.Join(cityPath, ".beads", "dolt"),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
}

func TestRecoverManagedDolt_SkipsRestartWhenProbeHealthy(t *testing.T) {
	cityPath := setupRecoveryTestCity(t)
	writeRecoveryRuntimeState(t, cityPath, 4321, 3306)

	oldProbe := managedDoltQueryProbeDirectFn
	oldReadOnly := managedDoltReadOnlyStateDirectFn
	oldConnCount := managedDoltConnectionCountDirectFn
	t.Cleanup(func() {
		managedDoltQueryProbeDirectFn = oldProbe
		managedDoltReadOnlyStateDirectFn = oldReadOnly
		managedDoltConnectionCountDirectFn = oldConnCount
	})

	managedDoltQueryProbeDirectFn = func(_, _, _ string) error { return nil }
	managedDoltReadOnlyStateDirectFn = func(_, _, _, _ string) (string, error) { return "false", nil }
	managedDoltConnectionCountDirectFn = func(_, _, _ string) (string, error) { return "5", nil }

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", "3306", "root", "warning", 10*time.Second)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !report.Ready {
		t.Error("expected Ready=true when probe succeeds")
	}
	if !report.Healthy {
		t.Error("expected Healthy=true when probe succeeds")
	}
	if report.DiagnosedReadOnly {
		t.Error("expected DiagnosedReadOnly=false for healthy server")
	}
	if !report.HadPID {
		t.Error("expected HadPID=true from runtime state")
	}
	if report.PID != 4321 {
		t.Errorf("expected PID=4321 from runtime state, got %d", report.PID)
	}
	if report.Port != 3306 {
		t.Errorf("expected Port=3306 from runtime state, got %d", report.Port)
	}
	if report.Restarted {
		t.Error("expected Restarted=false when healthy server is reused")
	}
}

func TestRecoverManagedDolt_ProceedsWhenReadOnly(t *testing.T) {
	cityPath := setupRecoveryTestCity(t)

	oldProbe := managedDoltQueryProbeDirectFn
	oldReadOnly := managedDoltReadOnlyStateDirectFn
	oldConnCount := managedDoltConnectionCountDirectFn
	oldPreflight := managedDoltPreflightCleanupFn
	t.Cleanup(func() {
		managedDoltQueryProbeDirectFn = oldProbe
		managedDoltReadOnlyStateDirectFn = oldReadOnly
		managedDoltConnectionCountDirectFn = oldConnCount
		managedDoltPreflightCleanupFn = oldPreflight
	})

	managedDoltQueryProbeDirectFn = func(_, _, _ string) error { return nil }
	managedDoltReadOnlyStateDirectFn = func(_, _, _, _ string) (string, error) { return "true", nil }
	managedDoltConnectionCountDirectFn = func(_, _, _ string) (string, error) { return "5", nil }
	managedDoltPreflightCleanupFn = func(_ string) error {
		return fmt.Errorf("stop: expected — no real dolt process")
	}

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", "3306", "root", "warning", 10*time.Second)
	if err == nil {
		t.Fatal("expected error when read-only server recovery proceeds to stop/start")
	}
	if !report.DiagnosedReadOnly {
		t.Error("expected DiagnosedReadOnly=true for read-only server")
	}
	if report.Ready {
		t.Error("expected Ready=false when recovery proceeds past probe")
	}
}

func TestRecoverManagedDolt_ProceedsWhenProbeUnreachable(t *testing.T) {
	cityPath := setupRecoveryTestCity(t)
	preflightErr := errors.New("preflight cleanup failed")

	oldProbe := managedDoltQueryProbeDirectFn
	oldPreflight := managedDoltPreflightCleanupFn
	t.Cleanup(func() {
		managedDoltQueryProbeDirectFn = oldProbe
		managedDoltPreflightCleanupFn = oldPreflight
	})

	managedDoltQueryProbeDirectFn = func(_, _, _ string) error {
		return fmt.Errorf("connection refused")
	}
	managedDoltPreflightCleanupFn = func(_ string) error {
		return preflightErr
	}

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", "3306", "root", "warning", 10*time.Second)
	if !errors.Is(err, preflightErr) {
		t.Fatalf("recoverManagedDoltProcess error = %v, want preflight cleanup sentinel", err)
	}
	if report.Ready {
		t.Error("expected Ready=false when probe fails")
	}
}

func TestRecoverManagedDolt_ProceedsWhenReadOnlyUnknown(t *testing.T) {
	cityPath := setupRecoveryTestCity(t)

	oldProbe := managedDoltQueryProbeDirectFn
	oldReadOnly := managedDoltReadOnlyStateDirectFn
	oldConnCount := managedDoltConnectionCountDirectFn
	oldPreflight := managedDoltPreflightCleanupFn
	t.Cleanup(func() {
		managedDoltQueryProbeDirectFn = oldProbe
		managedDoltReadOnlyStateDirectFn = oldReadOnly
		managedDoltConnectionCountDirectFn = oldConnCount
		managedDoltPreflightCleanupFn = oldPreflight
	})

	managedDoltQueryProbeDirectFn = func(_, _, _ string) error { return nil }
	managedDoltReadOnlyStateDirectFn = func(_, _, _, _ string) (string, error) {
		return "unknown", errManagedDoltNoUserDatabase
	}
	managedDoltConnectionCountDirectFn = func(_, _, _ string) (string, error) { return "5", nil }
	managedDoltPreflightCleanupFn = func(_ string) error {
		return fmt.Errorf("stop: expected - no real dolt process")
	}

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", "3306", "root", "warning", 10*time.Second)
	if err == nil {
		t.Fatal("expected error when read-only state is unknown and recovery proceeds to stop/start")
	}
	if report.DiagnosedReadOnly {
		t.Error("expected DiagnosedReadOnly=false for unknown read-only state")
	}
	if report.Ready {
		t.Error("expected Ready=false when recovery proceeds past unknown read-only health")
	}
}

func TestRecoverManagedDolt_ProceedsWhenHealthCheckErrors(t *testing.T) {
	cityPath := setupRecoveryTestCity(t)

	oldProbe := managedDoltQueryProbeDirectFn
	oldReadOnly := managedDoltReadOnlyStateDirectFn
	oldPreflight := managedDoltPreflightCleanupFn
	t.Cleanup(func() {
		managedDoltQueryProbeDirectFn = oldProbe
		managedDoltReadOnlyStateDirectFn = oldReadOnly
		managedDoltPreflightCleanupFn = oldPreflight
	})

	managedDoltQueryProbeDirectFn = func(_, _, _ string) error { return nil }
	managedDoltReadOnlyStateDirectFn = func(_, _, _, _ string) (string, error) {
		return "", fmt.Errorf("broken pipe")
	}
	managedDoltPreflightCleanupFn = func(_ string) error {
		return fmt.Errorf("stop: expected — no real dolt process")
	}

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", "3306", "root", "warning", 10*time.Second)
	if err == nil {
		t.Fatal("expected error when health check fails and recovery proceeds to stop/start")
	}
	if report.Ready {
		t.Error("expected Ready=false when health check errors")
	}
}

// A single timed-out SQL probe against an owned, live, listening managed Dolt
// server must not stop that server: recovery defers within the unresponsive
// window instead of falling through to stop-and-start (gastownhall/gascity#8669).
func TestRecoverManagedDolt_DefersStopOfLiveListeningServerOnSingleProbeTimeout(t *testing.T) {
	cityPath := setupRecoveryTestCity(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	portText := fmt.Sprint(port)
	writeRecoveryRuntimeState(t, cityPath, os.Getpid(), port)

	var stopCalls, startCalls int
	ops := managedDoltRecoveryOps{
		queryProbe: func(_, _, _ string) error {
			return errors.New("dolt query probe: context deadline exceeded after 5s")
		},
		healthCheck: func(_, _, _ string) (managedDoltSQLHealthReport, error) {
			return managedDoltSQLHealthReport{}, errors.New("health: context deadline exceeded")
		},
		stop: func(_, _ string) (managedDoltStopReport, error) {
			stopCalls++
			return managedDoltStopReport{HadPID: true, PID: os.Getpid()}, nil
		},
		preflightCleanup: func(_ string) error { return nil },
		start: func(_, _, _, _, _ string, _ time.Duration) (managedDoltStartReport, error) {
			startCalls++
			return managedDoltStartReport{}, errors.New("start must not run")
		},
		publish:       func(_ string) error { return nil },
		failedCleanup: func(_ string, _ managedDoltCleanupTarget, _ int, cause error) error { return cause },
	}

	report, err := recoverManagedDoltProcessWithOps(cityPath, "127.0.0.1", portText, "root", "warning", 2*time.Second, ops)
	if stopCalls != 0 || startCalls != 0 || report.Restarted {
		t.Fatalf("single probe timeout on a live listening owned server: stop calls=%d start calls=%d Restarted=%v, want no stop/start (deferral)", stopCalls, startCalls, report.Restarted)
	}
	var deferred *managedDoltRecoveryDeferredError
	if !errors.As(err, &deferred) {
		t.Fatalf("recover error = %v, want *managedDoltRecoveryDeferredError", err)
	}
	if deferred.Identity.PID != os.Getpid() || deferred.Identity.Port != port {
		t.Fatalf("deferral identity = %+v, want the listener this test holds (pid %d, port %d)", deferred.Identity, os.Getpid(), port)
	}
}

// TestRecoverManagedDoltProcessWithOps_CleanupCarriesProcessIdentity pins that
// every failedCleanup call receives the start identity of the process whose PID
// it carries, so the recovery-cleanup SIGKILL route can refuse a reused PID.
// The pre-start failure cleans the OLD process (stop report identity); every
// post-start failure cleans the replacement (start report identity); a start
// that reports no PID leaves the old process and its identity in place.
func TestRecoverManagedDoltProcessWithOps_CleanupCarriesProcessIdentity(t *testing.T) {
	oldTarget := managedDoltCleanupTarget{PID: 111, StartTimeTicks: 1001, StartIdentity: "old-ident"}
	newTarget := managedDoltCleanupTarget{PID: 222, StartTimeTicks: 2002, StartIdentity: "new-ident"}
	stopReport := managedDoltStopReport{HadPID: true, PID: oldTarget.PID, StartTimeTicks: oldTarget.StartTimeTicks, StartIdentity: oldTarget.StartIdentity}
	startReport := managedDoltStartReport{Ready: true, PID: newTarget.PID, Port: 4407, StartTimeTicks: newTarget.StartTimeTicks, StartIdentity: newTarget.StartIdentity}

	tests := []struct {
		name         string
		preflightErr error
		startReport  managedDoltStartReport
		health       managedDoltSQLHealthReport
		healthErr    error
		publishErr   error
		want         managedDoltCleanupTarget
	}{
		{name: "preflight failure cleans the old process", preflightErr: errors.New("preflight failed"), startReport: startReport, want: oldTarget},
		{name: "health failure cleans the replacement", startReport: startReport, healthErr: errors.New("health failed"), want: newTarget},
		{name: "read-only cleans the replacement", startReport: startReport, health: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "true"}, want: newTarget},
		{name: "not query-ready cleans the replacement", startReport: startReport, health: managedDoltSQLHealthReport{ReadOnly: "false"}, want: newTarget},
		{name: "publish failure cleans the replacement", startReport: startReport, health: managedDoltSQLHealthReport{QueryReady: true, ReadOnly: "false"}, publishErr: errors.New("publish failed"), want: newTarget},
		{name: "start without a pid keeps the old identity", startReport: managedDoltStartReport{Ready: true, Port: 4407}, healthErr: errors.New("health failed"), want: oldTarget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []managedDoltCleanupTarget
			ops := managedDoltRecoveryOps{
				queryProbe:       func(string, string, string) error { return errors.New("query unavailable") },
				healthCheck:      func(string, string, string) (managedDoltSQLHealthReport, error) { return tt.health, tt.healthErr },
				stop:             func(string, string) (managedDoltStopReport, error) { return stopReport, nil },
				preflightCleanup: func(string) error { return tt.preflightErr },
				start: func(string, string, string, string, string, time.Duration) (managedDoltStartReport, error) {
					return tt.startReport, nil
				},
				publish: func(string) error { return tt.publishErr },
				failedCleanup: func(_ string, target managedDoltCleanupTarget, _ int, cause error) error {
					got = append(got, target)
					return cause
				},
			}
			cityPath := t.TempDir()
			writeMinimalCityToml(t, cityPath)
			if _, err := recoverManagedDoltProcessWithOps(cityPath, "127.0.0.1", "3306", "root", "warning", 2*time.Second, ops); err == nil {
				t.Fatal("recover error = nil, want the injected failure")
			}
			if len(got) != 1 || got[0] != tt.want {
				t.Fatalf("failedCleanup targets = %+v, want exactly [%+v]", got, tt.want)
			}
		})
	}
}

// TestCleanupFailedManagedDoltRecoverySkipsReusedPID is the ga-4tsarc
// regression: the recovery-cleanup route used to terminate by bare PID, so a
// replacement that died and had its PID reused would have the stranger
// SIGTERMed (and SIGKILLed). With the captured identity in hand the guarded
// termination must be skipped and logged.
func TestCleanupFailedManagedDoltRecoverySkipsReusedPID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal semantics required")
	}
	victim := exec.Command("sleep", "60")
	if err := victim.Start(); err != nil {
		t.Fatalf("start victim: %v", err)
	}
	victimPID := victim.Process.Pid
	t.Cleanup(func() {
		_ = victim.Process.Kill()
		_ = victim.Wait()
	})

	// Captured at start: ticks=1111. The live PID now re-reads as 2222, a
	// different process incarnation.
	oldTicks := managedDoltTestReadStartTimeTicks
	managedDoltTestReadStartTimeTicks = func(int) uint64 { return 2222 }
	t.Cleanup(func() { managedDoltTestReadStartTimeTicks = oldTicks })

	oldLog := managedDoltCleanupLogf
	var logged []string
	managedDoltCleanupLogf = func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	}
	t.Cleanup(func() { managedDoltCleanupLogf = oldLog })

	cause := errors.New("replacement failed")
	err := cleanupFailedManagedDoltRecovery(t.TempDir(), managedDoltCleanupTarget{PID: victimPID, StartTimeTicks: 1111}, 33124, cause)
	if !errors.Is(err, cause) {
		t.Fatalf("cleanup error = %v, want the original cause", err)
	}

	// terminateManagedDoltPIDGuarded is synchronous: an erroneous SIGTERM would
	// already have landed (it waits until the PID is dead), so assert at once.
	if !pidAlive(victimPID) {
		t.Fatalf("recovery cleanup signaled reused PID %d; identity guard not enforced", victimPID)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "start identity changed (PID reused)") || !strings.Contains(logged[0], fmt.Sprint(victimPID)) {
		t.Fatalf("expected one 'start identity changed (PID reused)' log naming pid %d, got %v", victimPID, logged)
	}
}

// TestCleanupFailedManagedDoltRecoveryTerminatesMatchingProcess is the
// happy-path companion: when the start identity still matches, the failed
// replacement is terminated exactly as before.
func TestCleanupFailedManagedDoltRecoveryTerminatesMatchingProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal semantics required")
	}
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	childPID := child.Process.Pid
	go func() { _ = child.Wait() }()
	t.Cleanup(func() { _ = child.Process.Kill() })

	oldTicks := managedDoltTestReadStartTimeTicks
	managedDoltTestReadStartTimeTicks = func(int) uint64 { return 5555 }
	t.Cleanup(func() { managedDoltTestReadStartTimeTicks = oldTicks })

	cause := errors.New("replacement failed")
	err := cleanupFailedManagedDoltRecovery(t.TempDir(), managedDoltCleanupTarget{PID: childPID, StartTimeTicks: 5555}, 33125, cause)
	if !errors.Is(err, cause) {
		t.Fatalf("cleanup error = %v, want the original cause", err)
	}
	// The guarded termination returns only once the PID is dead (the goroutine
	// above reaps the child, and pidAlive counts a zombie as dead), so one
	// assertion after the call is enough.
	if pidAlive(childPID) {
		t.Fatalf("recovery cleanup did not terminate matching PID %d; identity guard wrongly skipped it", childPID)
	}
}
