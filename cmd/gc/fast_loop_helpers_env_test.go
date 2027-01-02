package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Regression for gastownhall/gascity#938:
// beads_provider_lifecycle_test.go test cases that run the real
// gc-beads-bd shell script did `append(os.Environ(), ...)` to build
// their subprocess env. That inherited any GC_*/BEADS_* vars the user
// had in their shell — crucially GC_CITY_RUNTIME_DIR, which makes the
// dolt runtime layout resolver write dolt-provider-state.json into the
// *real* user city rather than the test's t.TempDir(). Confirmed in a
// dev city: `.gc/runtime/packs/dolt/dolt-provider-state.json.corrupt-bak`
// contained a data_dir pointing at a deleted test tempdir.
//
// sanitizedBaseEnv is the escape hatch: it strips every GC_*/BEADS_*
// entry from os.Environ() before appending the test's own overrides, so
// even a shell where the user had been `gc session`'d into a real city
// can't leak into a lifecycle-test run.

func TestSanitizedBaseEnv_StripsGCPrefixed(t *testing.T) {
	t.Setenv("GC_CITY_RUNTIME_DIR", "/pretend/real/city/.gc/runtime")
	t.Setenv("GC_DOLT_STATE_FILE", "/pretend/real/city/.gc/runtime/packs/dolt/dolt-provider-state.json")
	t.Setenv("GC_PACK_STATE_DIR", "/pretend/real/city/.gc/runtime/packs/dolt")

	env := sanitizedBaseEnv()

	for _, kv := range env {
		if strings.HasPrefix(kv, "GC_") && !isSanitizedBaseEnvTestControl(kv) {
			t.Errorf("sanitizedBaseEnv leaked GC_* var: %q", kv)
		}
	}
	want := "GC_HOME=" + os.Getenv("GC_HOME")
	found := false
	for _, kv := range env {
		if kv == want {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("sanitizedBaseEnv did not forward the test GC_HOME %q", want)
	}
}

func TestSanitizedBaseEnv_StripsBEADSPrefixed(t *testing.T) {
	// BEADS_DIR / BEADS_DOLT_* get set by gc when it spawns agent shells.
	// A test running from inside such a shell would inherit them.
	t.Setenv("BEADS_DIR", "/pretend/real/city/.beads")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "28231")

	env := sanitizedBaseEnv()

	for _, kv := range env {
		if strings.HasPrefix(kv, "BEADS_") {
			t.Errorf("sanitizedBaseEnv leaked BEADS_* var: %q", kv)
		}
	}
}

func TestSanitizedBaseEnv_PreservesUnrelatedVars(t *testing.T) {
	// The child process typically still needs HOME, PATH, USER, etc.
	// We only filter the namespaces that drive gc path resolution.
	t.Setenv("MCDCLIENT_GASCITY_MARKER_FOR_TEST", "keepme")

	env := sanitizedBaseEnv()

	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "MCDCLIENT_GASCITY_MARKER_FOR_TEST=") {
			if kv != "MCDCLIENT_GASCITY_MARKER_FOR_TEST=keepme" {
				t.Errorf("unrelated var corrupted: %q", kv)
			}
			found = true
			break
		}
	}
	if !found {
		t.Error("sanitizedBaseEnv stripped an unrelated var; expected to keep MCDCLIENT_GASCITY_MARKER_FOR_TEST")
	}
}

// dolt forks a detached `dolt send-metrics` after every command unless
// DOLT_DISABLE_EVENT_FLUSH is present, and internal/testenv sets it once for
// the test process. sanitizedBaseEnv builds the env of every real bd/dolt
// lifecycle child from os.Environ(), so it must keep that default.
func TestSanitizedBaseEnv_CarriesDoltEventFlushDisable(t *testing.T) {
	var got []string
	for _, kv := range sanitizedBaseEnv() {
		if strings.HasPrefix(kv, "DOLT_DISABLE_EVENT_FLUSH=") {
			got = append(got, kv)
		}
	}

	if len(got) != 1 || got[0] != "DOLT_DISABLE_EVENT_FLUSH=1" {
		t.Fatalf("sanitizedBaseEnv DOLT_DISABLE_EVENT_FLUSH entries = %q, want exactly [DOLT_DISABLE_EVENT_FLUSH=1]", got)
	}
}

func TestSanitizedBaseEnv_AppendsExtras(t *testing.T) {
	// Also: extras that happen to start with GC_/BEADS_ are allowed — this
	// is the mechanism the caller uses to set GC_CITY_PATH=<tempdir>.
	env := sanitizedBaseEnv(
		"GC_CITY_PATH=/tmp/explicit/city",
		"PATH=/opt/bin:/usr/bin",
	)

	gotCity := ""
	gotPath := ""
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "GC_CITY_PATH="):
			gotCity = kv
		case strings.HasPrefix(kv, "PATH="):
			gotPath = kv
		}
	}
	if gotCity != "GC_CITY_PATH=/tmp/explicit/city" {
		t.Errorf("GC_CITY_PATH extra not appended: got %q", gotCity)
	}
	if gotPath != "PATH=/opt/bin:/usr/bin" {
		t.Errorf("PATH extra not appended: got %q", gotPath)
	}
}

func TestSanitizedBaseEnv_ExtrasOverrideInheritedLastWins(t *testing.T) {
	// If the helper ever regresses to NOT filter a var and the extras
	// also set it, the caller still hands exec.Cmd an env slice whose last
	// entry is the intended override. Otherwise the leak reappears silently.
	t.Setenv("SOMETHING_UNFILTERED", "inherited")
	env := sanitizedBaseEnv("SOMETHING_UNFILTERED=override")

	// Find the last occurrence — this test only verifies the helper's
	// slice ordering, not child-process environment lookup semantics.
	last := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "SOMETHING_UNFILTERED=") {
			last = kv
		}
	}
	if last != "SOMETHING_UNFILTERED=override" {
		t.Errorf("override ordering violated; got final %q, want SOMETHING_UNFILTERED=override", last)
	}
}

func TestSanitizedBaseEnv_AllowsExplicitEmptyFilteredOverride(t *testing.T) {
	t.Setenv("GC_BIN", "/pretend/inherited/gc")

	env := sanitizedBaseEnv("GC_BIN=")

	got := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "GC_BIN=") {
			got = kv
		}
	}
	if got != "GC_BIN=" {
		t.Fatalf("explicit empty GC_BIN override missing: got %q", got)
	}
}

// Sanity: the filter matches the prefixes we actually care about and
// nothing else. Guards against a future refactor that tightens the
// matcher too far.
func TestSanitizedBaseEnv_MatchesExactlyGCAndBEADSPrefixes(t *testing.T) {
	for _, kv := range []string{
		"GC_=empty_key",
		"GC_FOO=1",
		"BEADS_=empty_key",
		"BEADS_BAR=2",
	} {
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed test env entry %q", kv)
		}
		t.Setenv(key, val)
	}

	env := sanitizedBaseEnv()
	for _, kv := range env {
		if strings.HasPrefix(kv, "BEADS_") {
			t.Errorf("sanitizedBaseEnv kept %q; BEADS_* must be filtered", kv)
		}
		if strings.HasPrefix(kv, "GC_") && !isSanitizedBaseEnvTestControl(kv) {
			t.Errorf("sanitizedBaseEnv kept %q; both GC_* and BEADS_* must be filtered", kv)
		}
	}
	want := "GC_HOME=" + os.Getenv("GC_HOME")
	gcHomeFound := false
	for _, kv := range env {
		if kv == want {
			gcHomeFound = true
			break
		}
	}
	if !gcHomeFound {
		t.Errorf("sanitizedBaseEnv did not forward the test GC_HOME %q", want)
	}

	// Defensive: a var that merely contains "GC_" mid-name must pass through.
	t.Setenv("HMM_GC_LIKE", "mid-token-not-a-prefix")
	env = sanitizedBaseEnv()
	found := false
	for _, kv := range env {
		if kv == "HMM_GC_LIKE=mid-token-not-a-prefix" {
			found = true
			break
		}
	}
	if !found {
		t.Error("sanitizedBaseEnv stripped a var whose key merely contained GC_ as a substring")
	}
}

func TestSanitizedBaseEnv_AddsManagedDoltTestControl(t *testing.T) {
	env := sanitizedBaseEnv()
	values := map[string]string{}
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		if ok {
			values[key] = value
		}
	}

	if got := values[managedDoltTestModeEnv]; got != "1" {
		t.Fatalf("%s = %q, want 1", managedDoltTestModeEnv, got)
	}
	if got := values[managedDoltTestParentPIDEnv]; got == "" {
		t.Fatalf("%s missing from sanitizedBaseEnv", managedDoltTestParentPIDEnv)
	}
}

func isSanitizedBaseEnvTestControl(kv string) bool {
	return strings.HasPrefix(kv, managedDoltTestModeEnv+"=") ||
		strings.HasPrefix(kv, managedDoltTestParentPIDEnv+"=") ||
		strings.HasPrefix(kv, "GC_DOLT_INIT_LOCK_DIR=") ||
		strings.HasPrefix(kv, "GC_HOME=")
}

// sanitizedBaseEnv forwards GC_HOME when it is non-empty so the generated
// gc-beads-bd shim resolves its target under the hermetic test gc home, and
// leaves it absent when it is empty or whitespace-only.
func TestSanitizedBaseEnv_ForwardsNonEmptyGCHomeOnly(t *testing.T) {
	gcHomeEntries := func(env []string) []string {
		var got []string
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, "GC_HOME="); ok {
				got = append(got, v)
			}
		}
		return got
	}

	t.Run("non_empty_forwarded", func(t *testing.T) {
		t.Setenv("GC_HOME", "/tmp/hermetic-gc-home")
		got := gcHomeEntries(sanitizedBaseEnv())
		if len(got) != 1 || got[0] != "/tmp/hermetic-gc-home" {
			t.Fatalf("GC_HOME entries = %q, want exactly [/tmp/hermetic-gc-home]", got)
		}
	})

	for _, tc := range []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"whitespace_only", "   "},
	} {
		t.Run(tc.name+"_absent", func(t *testing.T) {
			t.Setenv("GC_HOME", tc.value)
			if got := gcHomeEntries(sanitizedBaseEnv()); len(got) != 0 {
				t.Fatalf("GC_HOME entries = %q, want none for %q", got, tc.value)
			}
		})
	}

	t.Run("extra_overrides_forwarded", func(t *testing.T) {
		t.Setenv("GC_HOME", "/tmp/hermetic-gc-home")
		got := gcHomeEntries(sanitizedBaseEnv("GC_HOME=/tmp/explicit-gc-home"))
		if len(got) == 0 || got[len(got)-1] != "/tmp/explicit-gc-home" {
			t.Fatalf("last GC_HOME entry = %q, want /tmp/explicit-gc-home", got)
		}
	})
}

// sanitizedBaseEnv strips GC_*, which would hand every init child the script's
// default lock directory: a per-user directory in /tmp shared with the host's
// own initializers and every other test binary. The helper must put the run's
// private directory back, or such a test queues on a real initializer's lock.
func TestSanitizedBaseEnv_PinsInitLockDirToThePerRunDirectory(t *testing.T) {
	const key = "GC_DOLT_INIT_LOCK_DIR"
	// A value from the caller's shell must not decide where the lock lives.
	t.Setenv(key, "/pretend/shell/lock-dir")

	values := func(env []string) []string {
		var got []string
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, key+"="); ok {
				got = append(got, v)
			}
		}
		return got
	}

	got := values(sanitizedBaseEnv())
	if len(got) != 1 {
		t.Fatalf("sanitizedBaseEnv carries %d %s entries %q, want exactly 1", len(got), key, got)
	}
	dir := got[0]
	if dir == "" || !filepath.IsAbs(dir) {
		t.Fatalf("%s = %q, want a non-empty absolute path", key, dir)
	}
	hostDefault := "/tmp/gc-beads-bd-init-locks-" + strconv.Itoa(os.Geteuid())
	if dir == hostDefault || strings.HasPrefix(dir, hostDefault+string(filepath.Separator)) {
		t.Fatalf("%s = %q is the host's real init-lock directory (%s)", key, dir, hostDefault)
	}
	if dir == "/pretend/shell/lock-dir" {
		t.Fatalf("%s = %q came from the caller's environment, not from the test run", key, dir)
	}
	if dir != testInitLockDir {
		t.Fatalf("%s = %q, want TestMain's per-run directory %q", key, dir, testInitLockDir)
	}
	if again := values(sanitizedBaseEnv()); len(again) != 1 || again[0] != dir {
		t.Fatalf("second call: %s = %q, want %q", key, again, dir)
	}

	over := values(sanitizedBaseEnv(key + "=/explicit/dir"))
	if len(over) == 0 || over[len(over)-1] != "/explicit/dir" {
		t.Fatalf("an explicit extra must be the last %s value, got %q", key, over)
	}
	empty := values(sanitizedBaseEnv(key + "="))
	if len(empty) == 0 || empty[len(empty)-1] != "" {
		t.Fatalf("an explicit empty extra must be the last %s value, got %q", key, empty)
	}
}

// The TestMain export reaches children built from os.Environ(), which never
// pass through sanitizedBaseEnv.
func TestMainExportsThePerRunInitLockDir(t *testing.T) {
	if got := os.Getenv("GC_DOLT_INIT_LOCK_DIR"); got == "" || got != testInitLockDir {
		t.Fatalf("GC_DOLT_INIT_LOCK_DIR = %q, want TestMain's per-run directory %q", got, testInitLockDir)
	}
}
