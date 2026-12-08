package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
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
// a managed-recovery retry.
func TestProbeCitySchemaStatesBoundsAStuckScope(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.4.0", nil, nil)
	old := schemaProbeScopeDeadline
	schemaProbeScopeDeadline = 50 * time.Millisecond
	t.Cleanup(func() { schemaProbeScopeDeadline = old })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	oldRunner := schemaProbeRunner
	schemaProbeRunner = func(_ string, _ *config.City, _ schemaProbeScope, _ bool) beads.CommandRunner {
		return func(dir, _ string, _ ...string) ([]byte, error) {
			if dir == "/srv/rigs/frontend" {
				<-release
			}
			return []byte(`{"count":1}`), nil
		}
	}
	t.Cleanup(func() { schemaProbeRunner = oldRunner })

	start := time.Now()
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("probe took %s, want it bounded by the per-scope deadline", elapsed)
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
	if old != 30*time.Second {
		t.Fatalf("default per-scope deadline = %s, want 30s", old)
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
	startSchemaProbe = func(string, bool) schemaProbeResult {
		time.Sleep(200 * time.Millisecond)
		return schemaProbeResult{}
	}
	var slow bytes.Buffer
	if refuseStartForPendingMigration(t.TempDir(), &slow, false) {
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
