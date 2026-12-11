package main

import (
	"bytes"
	"os"
	"os/user"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A routing-class provider name (base URL or model selector) that exists only
// in the calling shell must not be persisted into the supervisor service env.
// Credential-class names from the same shell keep their existing behavior.
// Refs gastownhall/gascity#9257.
func TestSupervisorServiceExtraEnvRefusesShellOnlyRoutingNames(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "credential-test-value")
	t.Setenv("ANTHROPIC_BASE_URL", "https://routing.example.test")
	t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", "routing-test-model")

	got := make(map[string]string)
	entries, _ := supervisorServiceExtraEnv()
	for _, entry := range entries {
		got[entry.Name] = entry.Value
	}

	if _, ok := got["ANTHROPIC_AUTH_TOKEN"]; !ok {
		t.Errorf("ANTHROPIC_AUTH_TOKEN (credential, shell-only) was not persisted; want it persisted")
	}
	for _, name := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_DEFAULT_OPUS_MODEL"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s (routing, shell-only) was persisted; want it refused", name)
		}
	}
}

// The explicit opt-in: a routing-class name from the calling shell is persisted
// when it is listed in GC_SUPERVISOR_ENV. Refs gastownhall/gascity#9257.
func TestSupervisorServiceExtraEnvPersistsOptedInRoutingName(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("GC_SUPERVISOR_ENV", "ANTHROPIC_BASE_URL")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "credential-test-value")
	t.Setenv("ANTHROPIC_BASE_URL", "https://routing.example.test")

	got := make(map[string]string)
	entries, _ := supervisorServiceExtraEnv()
	for _, entry := range entries {
		got[entry.Name] = entry.Value
	}

	if got["ANTHROPIC_BASE_URL"] != "https://routing.example.test" {
		t.Errorf("ANTHROPIC_BASE_URL listed in GC_SUPERVISOR_ENV was not persisted; got %q", got["ANTHROPIC_BASE_URL"])
	}
}

func TestSupervisorServiceDataReportsRefusedShellRoutingNames(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("ANTHROPIC_BASE_URL", "https://routing.example.test")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	// The list holds every routing name in the caller's shell, so check that
	// this one is present instead of requiring the list to be exactly it.
	if !slices.Contains(data.RefusedRoutingEnv, "ANTHROPIC_BASE_URL") {
		t.Fatalf("RefusedRoutingEnv = %v, want it to contain ANTHROPIC_BASE_URL", data.RefusedRoutingEnv)
	}
}

func TestSupervisorInstallPrintsRefusedRoutingNoticeOnStderr(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("install stubs below are linux-only")
	}
	// Install refuses a HOME that differs from the user's real home, so use it.
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		t.Skip("user lookup home unavailable")
	}
	t.Setenv("HOME", lookup.HomeDir)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv("ANTHROPIC_BASE_URL", "https://routing.example.test")
	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 0 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })
	stubSupervisorSystemctlUserAvailable(t, false)
	// Install's stale-unit sweep runs under the real home and would act on
	// real gascity-supervisor units. A non-platform GOOS skips that path.
	oldGOOS := supervisorRuntimeGOOS
	supervisorRuntimeGOOS = "test-nonplatform"
	t.Cleanup(func() { supervisorRuntimeGOOS = oldGOOS })

	var stdout, stderr bytes.Buffer
	code := doSupervisorInstall(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("doSupervisorInstall code = %d, want 1 (no user systemd)", code)
	}
	if !strings.Contains(stderr.String(), "not saving ANTHROPIC_BASE_URL from the calling shell") {
		t.Fatalf("install stderr missing the unsaved-routing notice:\n%s", stderr.String())
	}
}
