package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
)

// stubStatableBD makes bd on PATH a stat-able binary (so the bd version cache
// applies) and returns a pointer to its fake file info and a clock.
func stubStatableBD(t *testing.T) (*fakeBDFileInfo, *time.Time) {
	t.Helper()
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	info := &fakeBDFileInfo{size: 100, modTime: time.Unix(1_700_000_000, 0)}
	oldStat := bdVersionStat
	bdVersionStat = func(string) (os.FileInfo, error) { return *info, nil }
	t.Cleanup(func() { bdVersionStat = oldStat })
	now := time.Unix(1_800_000_000, 0)
	oldNow := bdVersionNow
	bdVersionNow = func() time.Time { return now }
	t.Cleanup(func() { bdVersionNow = oldNow })
	return info, &now
}

// captureBDVersionWarnings records what gc would print as "gc: warning: ...".
func captureBDVersionWarnings(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var got []string
	old := bdVersionGuardWarn
	bdVersionGuardWarn = func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, msg)
	}
	t.Cleanup(func() { bdVersionGuardWarn = old })
	return &got
}

// S1: a hung `bd version` used to cost gc start three full probe budgets
// (checkHardDependencies read it twice, the store schema probe once more),
// about 108s, and then gc continued without saying the range and migration
// checks had been skipped.
func TestHungBDVersionIsReadOnceAndReportedOnce(t *testing.T) {
	stubBdRangeDeps(t, "", "dolt version 2.8.0")
	stubStatableBD(t)
	warnings := captureBDVersionWarnings(t)
	runs := 0
	inner := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		if binary == "bd" {
			runs++
			return "", fmt.Errorf("%w: bd version: no answer after 3 attempts", errInitProbeTimedOut)
		}
		return inner(binary, flags...)
	}

	city := t.TempDir()
	if missing := checkHardDependencies(city); len(missing) != 0 {
		t.Fatalf("missing = %#v, want none: an unreadable bd version is allowed, like an unrecognized one", missing)
	}
	res := probeCitySchemaStates(city, nil, schemaProbeOptions{})
	if res.Probed {
		t.Fatalf("probe ran without a bd version: %+v", res)
	}
	var sup bytes.Buffer
	if err := supervisorCheckBDRange(city, "c", &sup); err != nil {
		t.Fatalf("supervisorCheckBDRange = %v, want nil", err)
	}
	if missing := checkHardDependencies(city); len(missing) != 0 {
		t.Fatalf("second check missing = %#v, want none", missing)
	}

	if runs != 1 {
		t.Fatalf("bd version ran %d times across gc start's checks, want 1", runs)
	}
	if len(*warnings) != 1 {
		t.Fatalf("warnings = %q, want exactly one", *warnings)
	}
	for _, want := range []string{"could not read the bd version", "no answer after 3 attempts", "skipping the bd version range check", ">= 1.3.0 and < 1.5.0", "schema check"} {
		if !strings.Contains((*warnings)[0], want) {
			t.Fatalf("warning = %q, want it to contain %q", (*warnings)[0], want)
		}
	}
	if sup.Len() != 0 {
		t.Fatalf("supervisor repeated the warning: %q", sup.String())
	}
}

// A supervisor that meets an unreadable bd first says so once per binary.
func TestSupervisorBDRangeCheckReportsUnreadableBDOnce(t *testing.T) {
	stubBdRangeDeps(t, "", "dolt version 2.8.0")
	info, _ := stubStatableBD(t)
	inner := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		if binary == "bd" {
			return "", errors.New("bd version: exit status 2")
		}
		return inner(binary, flags...)
	}
	var stderr bytes.Buffer
	for range 3 {
		if err := supervisorCheckBDRange(t.TempDir(), "c", &stderr); err != nil {
			t.Fatalf("supervisorCheckBDRange = %v, want nil (an unreadable bd is allowed)", err)
		}
	}
	want := "gc supervisor: city 'c': warning: could not read the bd version (bd version: exit status 2); skipping"
	if got := stderr.String(); strings.Count(got, "could not read the bd version") != 1 || !strings.HasPrefix(got, want) {
		t.Fatalf("stderr = %q, want one line starting %q", got, want)
	}
	// A new bd binary is a new question.
	info.modTime = info.modTime.Add(time.Minute)
	if err := supervisorCheckBDRange(t.TempDir(), "c", &stderr); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(stderr.String(), "could not read the bd version"); got != 2 {
		t.Fatalf("warnings after a bd change = %d, want 2:\n%s", got, stderr.String())
	}
}

func TestCachedBDVersionCachesAFailedReadPerBinary(t *testing.T) {
	stubBdRangeDeps(t, "", "dolt version 2.8.0")
	info, now := stubStatableBD(t)
	fail := true
	runs := 0
	oldRunVersion := initRunVersion
	initRunVersion = func(string, ...string) (string, error) {
		runs++
		if fail {
			return "", errors.New("timed out")
		}
		return "bd version 1.4.0", nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	for i := range 3 {
		if _, err := cachedBDVersion("bd"); err == nil {
			t.Fatalf("read %d: error = nil, want the cached failure", i)
		}
	}
	if runs != 1 {
		t.Fatalf("bd version ran %d times for one binary, want 1", runs)
	}

	// The binary changed: read again at once.
	fail = false
	info.modTime = info.modTime.Add(time.Second)
	if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.4.0" || runs != 2 {
		t.Fatalf("after a bd change = (%+v, %v) runs=%d, want a fresh 1.4.0", v, err, runs)
	}

	// A failure on an unchanged binary is retried only after
	// bdVersionFailureRetryAfter, so a long-lived supervisor recovers from a
	// transient hang.
	fail = true
	info.size++
	if _, err := cachedBDVersion("bd"); err == nil || runs != 3 {
		t.Fatalf("want a third read that fails, runs=%d err=%v", runs, err)
	}
	fail = false
	*now = now.Add(bdVersionFailureRetryAfter - time.Second)
	if _, err := cachedBDVersion("bd"); err == nil || runs != 3 {
		t.Fatalf("within the retry window: runs=%d err=%v, want the cached failure", runs, err)
	}
	*now = now.Add(2 * time.Second)
	if v, err := cachedBDVersion("bd"); err != nil || v.Version != "1.4.0" || runs != 4 {
		t.Fatalf("after the retry window = (%+v, %v) runs=%d, want a fresh 1.4.0", v, err, runs)
	}
}

// Without a stat-able binary the cache does not apply, but one dependency
// check still runs a failing `bd version` only once.
func TestCheckHardDependenciesReadsAFailingBdVersionOnce(t *testing.T) {
	stubBdRangeDeps(t, "", "dolt version 2.8.0")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	captureBDVersionWarnings(t)
	runs := 0
	inner := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		if binary == "bd" {
			runs++
			return "", errors.New("timed out")
		}
		return inner(binary, flags...)
	}
	checkHardDependencies(t.TempDir())
	if runs != 1 {
		t.Fatalf("bd version ran %d times in one dependency check, want 1", runs)
	}
}

// S7: only the exact value "warn" relaxes the guard, and any other value is
// called out once.
func TestBDVersionGuardAcceptsOnlyExactWarn(t *testing.T) {
	for _, value := range []string{"WARN", "Warn", " warn", "warn ", "warn\n", "off", "1"} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			stubBdRangeDeps(t, "bd version 1.5.0", "dolt version 2.8.0")
			resetBDVersionCache()
			t.Cleanup(resetBDVersionCache)
			t.Setenv(bdVersionGuardEnv, value)
			warnings := captureBDVersionWarnings(t)
			for range 2 {
				if missing := checkHardDependencies(t.TempDir()); len(missing) != 1 {
					t.Fatalf("missing = %#v, want the bd refusal: only %s=warn relaxes the guard", missing, bdVersionGuardEnv)
				}
			}
			if len(*warnings) != 1 {
				t.Fatalf("warnings = %q, want one notice that the value is ignored", *warnings)
			}
			want := fmt.Sprintf("%s=%q is not recognized and is ignored; only %s=warn relaxes the bd version guard", bdVersionGuardEnv, value, bdVersionGuardEnv)
			if (*warnings)[0] != want {
				t.Fatalf("warning = %q, want %q", (*warnings)[0], want)
			}
		})
	}
	t.Run("exact warn", func(t *testing.T) {
		stubBdRangeDeps(t, "bd version 1.5.0", "dolt version 2.8.0")
		t.Setenv(bdVersionGuardEnv, "warn")
		warnings := captureBDVersionWarnings(t)
		if missing := checkHardDependencies(t.TempDir()); len(missing) != 0 {
			t.Fatalf("missing = %#v, want none under %s=warn", missing, bdVersionGuardEnv)
		}
		if len(*warnings) != 1 || !strings.Contains((*warnings)[0], "continuing because "+bdVersionGuardEnv+"=warn") {
			t.Fatalf("warnings = %q, want the override warning", *warnings)
		}
	})
}

// S2: one stuck store must not hold the probe for bd's 120s read timeout plus
// a managed-recovery retry. The read is stopped at its deadline, not
// abandoned: it has ended when the probe returns.
func TestProbeCitySchemaStatesBoundsAStuckScope(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.4.0", nil, nil)
	old := schemaProbeScopeDeadline
	schemaProbeScopeDeadline = 50 * time.Millisecond
	t.Cleanup(func() { schemaProbeScopeDeadline = old })
	oldRunner := schemaProbeRunner
	t.Cleanup(func() { schemaProbeRunner = oldRunner })
	var stuckEnded atomic.Bool
	schemaProbeRunner = func(ctx context.Context, _ string, _ *config.City, _ schemaProbeScope, _ bool) beads.CommandRunner {
		return func(dir, _ string, _ ...string) ([]byte, error) {
			if dir != "/srv/rigs/frontend" {
				return []byte(`{"count":1}`), nil
			}
			defer stuckEnded.Store(true)
			// bd hangs until the read's context kills it, as the bd runner
			// reports that kill. The fallback ends a read whose context
			// never ends, and the checks below then fail instead of hanging
			// the test binary.
			select {
			case <-ctx.Done():
				return nil, errors.New("bd count --json: timed out after 50ms (caller deadline)")
			case <-time.After(5 * time.Second):
				return []byte(`{"count":1}`), nil
			}
		}
	}

	start := time.Now()
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("probe took %s, want it bounded by the per-scope deadline", elapsed)
	}
	if !stuckEnded.Load() {
		t.Fatal("the probe returned while the stuck scope's read was still running")
	}
	byRoot := map[string]scopeSchemaState{}
	for _, s := range res.Scopes {
		byRoot[s.Root] = s
	}
	stuck := byRoot["/srv/rigs/frontend"]
	if stuck.State != schemaUnknown || !strings.Contains(stuck.Detail, "did not answer") || !strings.Contains(stuck.Detail, "50ms") {
		t.Fatalf("stuck scope = %+v, want unknown with the deadline in its detail", stuck)
	}
	if byRoot["/srv/city"].State != schemaCurrent || byRoot["/srv/rigs/backend"].State != schemaCurrent {
		t.Fatalf("scopes = %+v, want the answering scopes current", res.Scopes)
	}
	if len(res.blocking()) != 0 {
		t.Fatalf("a stuck scope blocks the start: %+v", res.blocking())
	}
	// gc start reads stopped stores, so the default deadline must outlast a
	// proxied store's cold start (about 45s).
	if old != providerOwnedProxiedOpMinTimeout || old < 60*time.Second {
		t.Fatalf("default per-scope deadline = %s, want the proxied cold-start budget %s", old, providerOwnedProxiedOpMinTimeout)
	}
}

// Under bd 1.3.x a proxied store's schema is read as its cursor (`bd sql`),
// and that read is bounded like the `bd count` above: stopped at its
// deadline, and ended when the probe returns. A cursor read that does not
// answer proves nothing about the store, so its scope is unverified, which
// blocks the start, not unknown.
func TestProbeCitySchemaStatesBoundsAStuckCursorRead(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.3.4 (Build: release/1.3.4@1a2b3c)", nil, nil)
	stubSchemaScopeProxied(t, map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true})
	old := schemaProbeScopeDeadline
	schemaProbeScopeDeadline = 50 * time.Millisecond
	t.Cleanup(func() { schemaProbeScopeDeadline = old })
	oldRunner := schemaProbeRunner
	t.Cleanup(func() { schemaProbeRunner = oldRunner })
	var stuckEnded atomic.Bool
	var stuckVerb atomic.Value
	schemaProbeRunner = func(ctx context.Context, _ string, _ *config.City, _ schemaProbeScope, _ bool) beads.CommandRunner {
		return func(dir, _ string, args ...string) ([]byte, error) {
			verb := ""
			if len(args) > 0 {
				verb = args[0]
			}
			if dir != "/srv/rigs/frontend" {
				if verb == "sql" {
					return []byte("schema_cursor\n66\n"), nil
				}
				return []byte(`{"count":1}`), nil
			}
			stuckVerb.Store(verb)
			defer stuckEnded.Store(true)
			// As in TestProbeCitySchemaStatesBoundsAStuckScope: bd hangs
			// until the read's context kills it, and the fallback fails the
			// checks below instead of hanging the test binary.
			select {
			case <-ctx.Done():
				return nil, errors.New("bd sql: timed out after 50ms (caller deadline)")
			case <-time.After(5 * time.Second):
				return []byte("schema_cursor\n66\n"), nil
			}
		}
	}

	start := time.Now()
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("probe took %s, want the cursor read bounded by the per-scope deadline", elapsed)
	}
	if !stuckEnded.Load() {
		t.Fatal("the probe returned while the stuck cursor read was still running")
	}
	if verb, _ := stuckVerb.Load().(string); verb != "sql" {
		t.Fatalf("stuck proxied scope ran bd %q, want the schema cursor read (sql)", verb)
	}
	byRoot := map[string]scopeSchemaState{}
	for _, s := range res.Scopes {
		byRoot[s.Root] = s
	}
	stuck := byRoot["/srv/rigs/frontend"]
	if stuck.State != schemaUnverified || !strings.Contains(stuck.Detail, "did not answer") || !strings.Contains(stuck.Detail, "50ms") {
		t.Fatalf("stuck proxied scope = %+v, want unverified with the deadline in its detail", stuck)
	}
	if byRoot["/srv/city"].State != schemaCurrent || byRoot["/srv/rigs/backend"].State != schemaCurrent {
		t.Fatalf("scopes = %+v, want the answering scopes current", res.Scopes)
	}
	if blocking := res.blocking(); len(blocking) != 1 || blocking[0].Root != "/srv/rigs/frontend" {
		t.Fatalf("blocking = %+v, want only the unverified proxied scope", blocking)
	}
}

// gc's managed-retry runner bound to a context starts nothing once that
// context has ended: a read killed at its deadline gets no managed-Dolt
// recovery and no retry, and a recovery already under way when it ends runs
// but no retry follows. With the context live the same read is recovered and
// retried (the control), so the zeros are not vacuous.
func TestManagedRetryRunnerStartsNothingAfterItsContextEnds(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	origExec, origRecover, origSleep := beadsExecCommandRunnerWithEnvContext, recoverManagedBDCommand, bdCommandRetrySleep
	t.Cleanup(func() {
		beadsExecCommandRunnerWithEnvContext, recoverManagedBDCommand, bdCommandRetrySleep = origExec, origRecover, origSleep
	})
	bdCommandRetrySleep = func(time.Duration) {}
	transportErr := errors.New("server unreachable at 127.0.0.1:3307")
	envFn := func(string) (map[string]string, error) { return map[string]string{"GC_DOLT_PORT": "3307"}, nil }
	for _, tt := range []struct {
		name                         string
		endDuringRead, endDuringRecv bool
		wantAttempts, wantRecoveries int
	}{
		{name: "context live", wantAttempts: 2, wantRecoveries: 1},
		{name: "context ends during the read", endDuringRead: true, wantAttempts: 1},
		{name: "context ends during the recovery", endDuringRecv: true, wantAttempts: 1, wantRecoveries: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempts, recoveries := 0, 0
			beadsExecCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
				return func(string, string, ...string) ([]byte, error) {
					attempts++
					if tt.endDuringRead {
						cancel()
					}
					return nil, transportErr
				}
			}
			recoverManagedBDCommand = func(string) error {
				recoveries++
				if tt.endDuringRecv {
					cancel()
				}
				return nil
			}
			cityPath := t.TempDir()
			_, err := bdCommandRunnerWithManagedRetryErrContext(ctx, cityPath, envFn)(cityPath, "bd", "count", "--json")
			if !errors.Is(err, transportErr) {
				t.Fatalf("err = %v, want the transport error", err)
			}
			if attempts != tt.wantAttempts || recoveries != tt.wantRecoveries {
				t.Fatalf("attempts=%d recoveries=%d, want %d and %d", attempts, recoveries, tt.wantAttempts, tt.wantRecoveries)
			}
		})
	}
}

// A read past its deadline is stopped before gc start's supervisor-mode gate
// lets the controller lock go: a read left running could restart gc's managed
// Dolt server behind a gc stop or another start. bd here answers the stuck
// read only when its deadline kills it, and with a transport error that gc's
// runner answers with managed-Dolt recovery and a retry while its context is
// live (the control). Past the deadline neither runs, the read ends while the
// start still holds the lock, the store is named as unread, and another
// caller can take the lock once the gate returns.
func TestSupervisorStartGateStopsAReadPastItsDeadlineUnderTheLock(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "bd")
	// No provider health run while the env is built: the recovering env
	// builder would otherwise ask the provider script to start Dolt.
	t.Setenv("GC_DOLT", "skip")
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubSchemaProbeScopes(t, "bd version 1.4.0 (x)", nil)
	oldDeadline := schemaProbeScopeDeadline
	schemaProbeScopeDeadline = 50 * time.Millisecond
	t.Cleanup(func() { schemaProbeScopeDeadline = oldDeadline })

	transportErr := errors.New("server unreachable at 127.0.0.1:3307")
	var mu sync.Mutex
	attempts, recoveries, stall := 0, 0, false
	counts := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return attempts, recoveries
	}
	origExec, origCtxExec, origRecover, origSleep := beadsExecCommandRunnerWithEnv, beadsExecCommandRunnerWithEnvContext, recoverManagedBDCommand, bdCommandRetrySleep
	t.Cleanup(func() {
		beadsExecCommandRunnerWithEnv, beadsExecCommandRunnerWithEnvContext, recoverManagedBDCommand, bdCommandRetrySleep = origExec, origCtxExec, origRecover, origSleep
	})
	beadsExecCommandRunnerWithEnv = func(map[string]string) beads.CommandRunner {
		return func(string, string, ...string) ([]byte, error) {
			t.Error("the probe ran bd unbound to its deadline")
			return nil, transportErr
		}
	}
	beadsExecCommandRunnerWithEnvContext = func(ctx context.Context, _ map[string]string) beads.CommandRunner {
		return func(string, string, ...string) ([]byte, error) {
			mu.Lock()
			attempts++
			stalled := stall
			mu.Unlock()
			if stalled {
				// The fallback ends a read whose deadline never comes, and
				// the checks below then fail instead of hanging the test
				// binary.
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}
			return nil, transportErr
		}
	}
	recoverManagedBDCommand = func(string) error {
		mu.Lock()
		recoveries++
		mu.Unlock()
		return nil
	}
	bdCommandRetrySleep = func(time.Duration) {}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cityScope := schemaProbeScope{Kind: "city", Root: cityPath}
	if _, err := schemaProbeRunner(ctx, cityPath, nil, cityScope, false)(cityPath, "bd", "count", "--json"); !errors.Is(err, transportErr) {
		t.Fatalf("control: err = %v, want the transport error", err)
	}
	if a, r := counts(); a != 2 || r != 1 {
		t.Fatalf("control: attempts=%d recoveries=%d, want one recovery and a retry", a, r)
	}

	mu.Lock()
	attempts, recoveries, stall = 0, 0, true
	mu.Unlock()
	lockedDuringReads := stubSchemaProbeLockWitness(t, cityPath)
	var stderr bytes.Buffer
	if refuseSupervisorStartForPendingMigration(cityPath, &stderr) {
		t.Fatalf("refused a start with no store known to need the operator; stderr=%q", stderr.String())
	}
	if a, r := counts(); a != 1 || r != 0 {
		t.Fatalf("attempts=%d recoveries=%d, want the one read and nothing after its deadline", a, r)
	}
	witnessed := lockedDuringReads()
	if len(witnessed) != 2 {
		t.Fatalf("lock witnessed %d times, want when the read started and when it ended", len(witnessed))
	}
	for _, locked := range witnessed {
		if !locked {
			t.Fatal("the read ran while this start did not hold the controller lock")
		}
	}
	lock, err := acquireControllerLock(cityPath)
	if err != nil {
		t.Fatalf("the controller lock is not free after the gate: %v", err)
	}
	lock.Close() //nolint:errcheck // test probe
	want := "gc start: warning: bd 1.4 migration check: could not read the schema of city (" + cityPath + "): bd did not answer the store schema read within 50ms"
	if got := stderr.String(); !strings.Contains(got, want) || !strings.Contains(got, `run "gc doctor" to check it once the city is up`) {
		t.Fatalf("stderr = %q, want the unread store named with the deadline and the doctor pointer", got)
	}
}

// A store that misses the deadline cannot block the start, so gc start names
// it: here three stores bd 1.4 refuses as pending migration answer only after
// the deadline, each read is stopped, and the start goes on with one line per
// store saying it was not read and where to check it. The same stores
// answering in time are refused with the steps (the control). A dry run names
// them too.
func TestRefuseStartNamesEachStoreWhoseReadOutlivedTheDeadline(t *testing.T) {
	scopes := []struct{ label, root string }{
		{"city", "/srv/city"},
		{"rig frontend", "/srv/rigs/frontend"},
		{"rig backend", "/srv/rigs/backend"},
	}
	for _, tt := range []struct {
		name         string
		late, dryRun bool
		wantPrefix   string
		wantRefused  bool
	}{
		{name: "stores answer in time", wantRefused: true},
		{name: "stores answer after the deadline", late: true, wantPrefix: "gc start: warning:"},
		{name: "dry run, stores answer after the deadline", late: true, dryRun: true, wantPrefix: "gc start: --dry-run:"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubSchemaProbeScopes(t, "bd version 1.4.0 (x)", nil)
			oldDeadline := schemaProbeScopeDeadline
			schemaProbeScopeDeadline = 50 * time.Millisecond
			t.Cleanup(func() { schemaProbeScopeDeadline = oldDeadline })
			oldProbe := startSchemaProbe
			startSchemaProbe = func(cityPath string, _ bool) schemaProbeResult {
				return probeCitySchemaStates(cityPath, twoRigCity(), schemaProbeOptions{})
			}
			t.Cleanup(func() { startSchemaProbe = oldProbe })
			oldRunner := schemaProbeRunner
			schemaProbeRunner = func(ctx context.Context, _ string, _ *config.City, _ schemaProbeScope, _ bool) beads.CommandRunner {
				return func(string, string, ...string) ([]byte, error) {
					if tt.late {
						// The refusal would come after the deadline; the
						// read is killed first, as the bd runner reports it.
						select {
						case <-ctx.Done():
							return nil, errors.New("bd count --json: timed out after 50ms (caller deadline)")
						case <-time.After(5 * time.Second):
						}
					}
					return nil, errors.New(bd14ServerRead)
				}
			}
			t.Cleanup(func() { schemaProbeRunner = oldRunner })

			var stderr bytes.Buffer
			refused := refuseStartForPendingMigration("/srv/city", &stderr, tt.dryRun)
			got := stderr.String()
			if refused != tt.wantRefused {
				t.Fatalf("refused = %t, want %t; stderr=%q", refused, tt.wantRefused, got)
			}
			if !tt.late {
				if !strings.Contains(got, "refusing to start") || strings.Contains(got, "could not read the schema") {
					t.Fatalf("control: stderr = %q, want the refusal and no unread store", got)
				}
				return
			}
			for _, s := range scopes {
				line := tt.wantPrefix + " bd 1.4 migration check: could not read the schema of " + s.label + " (" + s.root + "): bd did not answer the store schema read within 50ms"
				if !strings.Contains(got, line) {
					t.Errorf("stderr missing %q:\n%s", line, got)
				}
			}
			if pointer := strings.Contains(got, `run "gc doctor" to check it once the city is up`); pointer == tt.dryRun {
				t.Errorf("doctor pointer = %t, want %t (a real start only):\n%s", pointer, !tt.dryRun, got)
			}
		})
	}
}

func TestRefuseStartForPendingMigrationSaysWhenTheProbeIsSlow(t *testing.T) {
	oldAfter := schemaProbeSlowNoticeAfter
	t.Cleanup(func() { schemaProbeSlowNoticeAfter = oldAfter })
	oldProbe := startSchemaProbe
	t.Cleanup(func() { startSchemaProbe = oldProbe })
	if oldAfter != 2*time.Second {
		t.Fatalf("default slow-notice delay = %s, want 2s", oldAfter)
	}

	schemaProbeSlowNoticeAfter = 10 * time.Millisecond
	slow := newSyncBuffer()
	startSchemaProbe = func(string, bool) schemaProbeResult {
		// The probe stays slow until the notice is written. The fallback
		// ends a probe whose notice never comes, and the check below then
		// fails.
		select {
		case <-slow.changed:
		case <-time.After(10 * time.Second):
		}
		return schemaProbeResult{}
	}
	if refuseStartForPendingMigration(t.TempDir(), slow, false) {
		t.Fatal("refused a start with nothing blocking")
	}
	if got := slow.String(); got != schemaProbeSlowNotice+"\n" {
		t.Fatalf("stderr = %q, want exactly %q", got, schemaProbeSlowNotice+"\n")
	}

	schemaProbeSlowNoticeAfter = time.Hour
	startSchemaProbe = func(string, bool) schemaProbeResult { return schemaProbeResult{} }
	var fast bytes.Buffer
	refuseStartForPendingMigration(t.TempDir(), &fast, false)
	if fast.Len() != 0 {
		t.Fatalf("a fast probe printed %q", fast.String())
	}
}

// writeBDCity writes a city whose city.toml is a [workspace] table followed by
// body, with no BD_BIN inherited from the test's environment.
func writeBDCity(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("BD_BIN", "")
	cityPath := t.TempDir()
	cityTOML := "[workspace]\nname = \"pinned\"\n\n" + body
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityPath
}

// writePinnedBDCity writes a city whose city.toml pins bd through
// workspace.env BD_BIN, followed by extraTOML, and the pinned executable, in
// a directory whose name has a space. The pin is never run: tests answer
// `<pin> version` through initRunVersion.
func writePinnedBDCity(t *testing.T, extraTOML string) (cityPath, pinned string) {
	t.Helper()
	pinned = filepath.Join(t.TempDir(), "pinned bd", "bd")
	if err := os.MkdirAll(filepath.Dir(pinned), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pinned, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return writeBDCity(t, "[workspace.env]\nBD_BIN = "+strconv.Quote(pinned)+"\n"+extraTOML), pinned
}

// uninstalledRemoteImportTOML imports a remote pack that is not bundled and
// has no packs.lock, so the city's composed config does not load until `gc
// import install` (or gc init, after its dependency gate) installs it.
const uninstalledRemoteImportTOML = "\n[imports.tools]\nsource = \"https://example.com/tools.git\"\n"

// answerPinnedBDVersion answers `<pinned> version` with line and counts the
// reads of the bd on PATH, which a pinned city must never classify.
func answerPinnedBDVersion(t *testing.T, pinned string, line *string) *int {
	t.Helper()
	ambientReads := 0
	inner := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		switch binary {
		case pinned:
			return *line, nil
		case "bd":
			ambientReads++
		}
		return inner(binary, flags...)
	}
	t.Cleanup(func() { initRunVersion = inner })
	return &ambientReads
}

// The guard classifies the city's bd while the city's remote imports are not
// installed yet. gc init runs its dependency gate before it installs them, and
// gc start before it fetches legacy packs, so the composed config does not
// load there. The pin is read from city.toml alone, and the range check still
// runs: on the pin when there is one, else on bd on PATH.
func TestBDVersionGuardClassifiesTheCityBDBeforeItsImportsAreInstalled(t *testing.T) {
	for _, tt := range []struct {
		name, ambient, pinned string
		refused               bool
	}{
		{name: "bd 1.5 on PATH, no pin", ambient: "bd version 1.5.0", refused: true},
		{name: "bd 1.4 on PATH, pinned 1.5", ambient: "bd version 1.4.0", pinned: "bd version 1.5.0", refused: true},
		{name: "bd 1.5 on PATH, pinned 1.4", ambient: "bd version 1.5.0", pinned: "bd version 1.4.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubBdRangeDeps(t, tt.ambient, "dolt version 2.8.0")
			resetBDVersionCache()
			t.Cleanup(resetBDVersionCache)
			warnings := captureBDVersionWarnings(t)
			city, ambientReads := writeBDCity(t, uninstalledRemoteImportTOML), new(int)
			if tt.pinned != "" {
				var pinned string
				city, pinned = writePinnedBDCity(t, uninstalledRemoteImportTOML)
				ambientReads = answerPinnedBDVersion(t, pinned, &tt.pinned)
			}
			if _, err := loadCityConfigWithoutBuiltinPackRefresh(city, io.Discard); err == nil || !strings.Contains(err.Error(), "not installed") {
				t.Fatalf("composed config load error = %v, want the uninstalled remote import this test is about", err)
			}

			missing := checkHardDependencies(city)
			switch {
			case tt.refused && (len(missing) != 1 || !strings.Contains(missing[0].name, "found v1.5.0")):
				t.Fatalf("gc init missing = %#v, want the city's bd 1.5.0 refused", missing)
			case !tt.refused && len(missing) != 0:
				t.Fatalf("gc init missing = %#v, want none: the city runs its pinned bd 1.4.0", missing)
			}
			if err := supervisorCheckBDRange(city, "pinned", &bytes.Buffer{}); (err != nil) != tt.refused {
				t.Fatalf("supervisorCheckBDRange = %v, want refused=%t", err, tt.refused)
			}
			want := doctor.StatusOK
			if tt.refused {
				want = doctor.StatusError
			}
			if res := newBDVersionRangeDoctorCheck(city).Run(&doctor.CheckContext{CityPath: city}); res.Status != want {
				t.Fatalf("gc doctor bd-version-range = %+v, want %v", res, want)
			}
			if res := probeCitySchemaStates(city, nil, schemaProbeOptions{}); res.BDVersionErr != nil {
				t.Fatalf("schema probe = %+v, want it to classify the city's bd", res)
			}
			if len(*warnings) != 0 {
				t.Fatalf("warnings = %q, want none: the city's bd was classified", *warnings)
			}
			if *ambientReads != 0 {
				t.Fatalf("the bd on PATH was read %d times for a city pinned to another bd", *ambientReads)
			}
		})
	}
}

// A rig on gc's managed Dolt server is sent to `gc bd --city <city> --rig
// <name> migrate schema`, and in a pinned city that command must run the bd the probe
// classified, not the bd on PATH: with bd 1.5 there, the printed one-way step
// would run on a bd this gc was never qualified against. The rig is written by
// gc's own metadata and endpoint writers, so its metadata.json names the dolt
// backend, as every Dolt scope gc manages does.
func TestPinnedCityDirectRigMigrationRunsTheClassifiedBD(t *testing.T) {
	stubBdRangeDeps(t, "bd version 1.5.0", "dolt version 2.8.0")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	ambientDir := t.TempDir()
	ambient := filepath.Join(ambientDir, "bd")
	writeExecutable(t, ambient, "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", ambientDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	rigRoot := filepath.Join(t.TempDir(), "fe")
	city, pinned := writePinnedBDCity(t, "\n[[rigs]]\nname = \"fe\"\npath = "+strconv.Quote(rigRoot)+"\n")
	if err := ensureCanonicalScopeMetadata(fsys.OSFS{}, rigRoot, "fe", "server", false); err != nil {
		t.Fatal(err)
	}
	managedCity := contract.ConfigState{EndpointOrigin: contract.EndpointOriginManagedCity, DoltMode: "server"}
	if err := normalizeScopeDoltConfig(rigRoot, inheritedRigDoltConfigState(rigRoot, "fe", managedCity)); err != nil {
		t.Fatal(err)
	}
	line := "bd version 1.4.0"
	ambientReads := answerPinnedBDVersion(t, pinned, &line)
	oldEligible := schemaMigrationScopeEligible
	schemaMigrationScopeEligible = func(_, scopeRoot string) bool { return samePath(scopeRoot, rigRoot) }
	t.Cleanup(func() { schemaMigrationScopeEligible = oldEligible })
	oldRunner := schemaProbeRunner
	schemaProbeRunner = func(context.Context, string, *config.City, schemaProbeScope, bool) beads.CommandRunner {
		return func(string, string, ...string) ([]byte, error) { return nil, errors.New(bd14ServerRead) }
	}
	t.Cleanup(func() { schemaProbeRunner = oldRunner })
	cfg, err := loadCityConfig(city, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	res := probeCitySchemaStates(city, cfg, schemaProbeOptions{})
	if !res.Probed || res.BDVersion != "1.4.0" || len(res.Scopes) != 1 || res.Scopes[0].State != schemaPending || !res.Scopes[0].ViaGC {
		t.Fatalf("probe = %+v, want a bd 1.4.0 probe with the rig on gc's managed Dolt server pending migration", res)
	}
	rig := res.Scopes[0]
	if rig.BDBinary != pinned {
		t.Fatalf("the probe classified %q, want the city's pin %q", rig.BDBinary, pinned)
	}
	wantCommand := "cd " + shellQuoteIfNeeded(city) + " && gc bd --city " + shellQuoteIfNeeded(city) + " --rig fe migrate schema"
	if got := migrationCommandFor(rig); got != wantCommand {
		t.Fatalf("migration command = %q, want %q", got, wantCommand)
	}
	got, err := resolveBdBinaryForScope(city, rig.Root)
	if err != nil {
		t.Fatalf("resolveBdBinaryForScope(city, rig) error = %v", err)
	}
	if got != rig.BDBinary {
		t.Fatalf("`gc bd --rig fe` runs %q, want the bd the probe classified, %q (the bd on PATH is %q)", got, rig.BDBinary, ambient)
	}
	if *ambientReads != 0 {
		t.Fatalf("the bd on PATH was read %d times for a city pinned to another bd", *ambientReads)
	}
}

// gc doctor does not report the schema check green when it never ran: a bd
// whose version cannot be read leaves every store unchecked, and doctor says
// so.
func TestBeadsSchemaMigrationDoctorCheckWarnsWhenBDVersionIsUnreadable(t *testing.T) {
	stubBdRangeDeps(t, "", "dolt version 2.8.0")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	inner := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		if binary == "bd" {
			return "", fmt.Errorf("%w: bd version: no answer after 3 attempts", errInitProbeTimedOut)
		}
		return inner(binary, flags...)
	}
	city := t.TempDir()
	res := newBeadsSchemaMigrationDoctorCheck(city, nil, nil, nil).Run(&doctor.CheckContext{CityPath: city})
	if res.Status != doctor.StatusWarning || !strings.Contains(res.Message, "could not read the bd version") || !strings.Contains(res.Message, "no answer after 3 attempts") {
		t.Fatalf("doctor = %+v, want a warning that the schema was not checked because bd's version could not be read", res)
	}
}
