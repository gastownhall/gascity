package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

func mustGateSandboxEnv(t *testing.T, cityPath string) []string {
	t.Helper()
	env, err := gateSandboxEnv(cityPath)
	if err != nil {
		t.Fatalf("gateSandboxEnv(%q): %v", cityPath, err)
	}
	return env
}

func gateSandboxEnvLookup(t *testing.T, cityPath string) map[string]string {
	t.Helper()
	lookup := make(map[string]string)
	for _, v := range mustGateSandboxEnv(t, cityPath) {
		if name, value, ok := strings.Cut(v, "="); ok {
			lookup[name] = value
		}
	}
	return lookup
}

// TestGateSandboxEnvMatchesTheGateContract pins what the probe simulates: the
// same HOME and explicit whitelist convergence hands a gate command.
func TestGateSandboxEnvMatchesTheGateContract(t *testing.T) {
	cityPath := t.TempDir()
	home := t.TempDir()
	credentials := filepath.Join(home, ".config", "beads", "credentials")
	if err := os.MkdirAll(filepath.Dir(credentials), 0o700); err != nil {
		t.Fatalf("mkdir credentials dir: %v", err)
	}
	if err := os.WriteFile(credentials, []byte("[127.0.0.1:3306]\npassword = secret\n"), 0o600); err != nil {
		t.Fatalf("write credentials: %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("BEADS_CREDENTIALS_FILE", "")

	lookup := gateSandboxEnvLookup(t, cityPath)

	if got := lookup["HOME"]; got != home {
		t.Errorf("HOME = %q, want the running process's HOME %q, not the city path %q (the probe must reproduce the gate env)", got, home, cityPath)
	}
	if got := lookup["BEADS_CREDENTIALS_FILE"]; got != credentials {
		t.Errorf("BEADS_CREDENTIALS_FILE = %q, want %q", got, credentials)
	}
	// A diagnostic must never start a Dolt server as a side effect.
	if got := lookup["BEADS_DOLT_AUTO_START"]; got != "0" {
		t.Errorf("BEADS_DOLT_AUTO_START = %q, want %q (the check must not mutate)", got, "0")
	}
}

// TestGateSandboxEnvResolvesCanonicalDoltTargetOverAmbientEnv is the
// regression for gastownhall/gascity#8418: the gate-sandbox probe must pin the
// CURRENT city's Dolt endpoint the way the controller's own preflight does,
// not inherit whatever BEADS_DOLT_SERVER_*/GC_DOLT_* the doctor process's own
// shell happens to carry (e.g. left over from a different city's env). A city
// with a resolvable canonical endpoint (city-db.example.com:4406) is set up;
// the ambient env is set to a DIFFERENT host/port, simulating a shell that
// sourced another city's connection env. The probe env must reflect the
// current city's own endpoint, not the ambient one.
func TestGateSandboxEnvResolvesCanonicalDoltTargetOverAmbientEnv(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityPath, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: city_canonical",
		"gc.endpoint_status: verified",
		"dolt.host: city-db.example.com",
		"dolt.port: 4406",
		"dolt.user: city-user",
		"",
	}, "\n"))

	// Simulate a shell that still carries a DIFFERENT city's connection env.
	t.Setenv("GC_DOLT_HOST", "other-city-db.example.com")
	t.Setenv("GC_DOLT_PORT", "9999")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "other-city-db.example.com")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "9999")

	lookup := gateSandboxEnvLookup(t, cityPath)

	if got := lookup["GC_DOLT_HOST"]; got != "city-db.example.com" {
		t.Errorf("GC_DOLT_HOST = %q, want the current city's resolved host %q, not the ambient one", got, "city-db.example.com")
	}
	if got := lookup["GC_DOLT_PORT"]; got != "4406" {
		t.Errorf("GC_DOLT_PORT = %q, want the current city's resolved port %q, not the ambient one", got, "4406")
	}
	if got := lookup["BEADS_DOLT_SERVER_HOST"]; got != "city-db.example.com" {
		t.Errorf("BEADS_DOLT_SERVER_HOST = %q, want the current city's resolved host %q, not the ambient one", got, "city-db.example.com")
	}
	if got := lookup["BEADS_DOLT_SERVER_PORT"]; got != "4406" {
		t.Errorf("BEADS_DOLT_SERVER_PORT = %q, want the current city's resolved port %q, not the ambient one", got, "4406")
	}
}

// TestGateSandboxEnvWithNoResolvableScopeLeavesAmbientEnvUntouched pins the
// no-op case: a city with no resolvable canonical scope config (the common
// case in the existing tests above, a bare t.TempDir()) must not have its
// ambient Dolt env disturbed by the #8418 fix, since there is nothing to
// resolve it against.
func TestGateSandboxEnvWithNoResolvableScopeLeavesAmbientEnvUntouched(t *testing.T) {
	t.Setenv("GC_DOLT_HOST", "ambient-host.example.com")
	t.Setenv("GC_DOLT_PORT", "1234")

	lookup := gateSandboxEnvLookup(t, t.TempDir())

	if got := lookup["GC_DOLT_HOST"]; got != "ambient-host.example.com" {
		t.Errorf("GC_DOLT_HOST = %q, want the ambient value %q preserved when the scope has no resolvable canonical config", got, "ambient-host.example.com")
	}
	if got := lookup["GC_DOLT_PORT"]; got != "1234" {
		t.Errorf("GC_DOLT_PORT = %q, want the ambient value %q preserved when the scope has no resolvable canonical config", got, "1234")
	}
}

// TestGateSandboxEnvOverridesAmbientDoltAutoStart pins the one deliberate
// divergence from the gate contract: a gate inherits the controller's
// auto-start setting, but a diagnostic must never start a Dolt server, and the
// override must replace the inherited value rather than sit beside it.
func TestGateSandboxEnvOverridesAmbientDoltAutoStart(t *testing.T) {
	t.Setenv("BEADS_DOLT_AUTO_START", "1")

	occurrences := 0
	for _, entry := range mustGateSandboxEnv(t, t.TempDir()) {
		if strings.HasPrefix(entry, "BEADS_DOLT_AUTO_START=") {
			occurrences++
			if entry != "BEADS_DOLT_AUTO_START=0" {
				t.Errorf("BEADS_DOLT_AUTO_START entry = %q, want %q", entry, "BEADS_DOLT_AUTO_START=0")
			}
		}
	}
	if occurrences != 1 {
		t.Fatalf("BEADS_DOLT_AUTO_START appears %d times, want exactly 1", occurrences)
	}
}

func TestGateSandboxReadCheckOK(t *testing.T) {
	check := &gateSandboxReadCheck{
		cityPath: t.TempDir(),
		probe:    func(string, []string) error { return nil },
	}

	res := check.Run(&doctor.CheckContext{CityPath: check.cityPath})
	if res.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK (message %q)", res.Status, res.Message)
	}
	// A passing probe has no cause to attribute, so it reports the four
	// whitelisted values and nothing else; the controller-only key list belongs
	// to the blind branch (see gateSandboxBlindDetails) and would be noise in
	// every healthy report.
	if strings.Contains(strings.Join(res.Details, "\n"), "not threaded into the gate env") {
		t.Errorf("details = %v, want no blind-result attribution on a passing probe", res.Details)
	}
	if check.CanFix() {
		t.Error("CanFix() = true, want false (the remedy is controller-side env threading)")
	}
	if check.WarmupEligible() {
		t.Error("WarmupEligible() = true, want false (the probe forks bd)")
	}
}

// TestGateSandboxReadCheckReportsBlindGate is the operator-facing half of
// ga-pqlgh: when a bd read works for the controller but not inside the gate
// sandbox, doctor must say so and name the remedy.
func TestGateSandboxReadCheckReportsBlindGate(t *testing.T) {
	check := &gateSandboxReadCheck{
		cityPath: t.TempDir(),
		probe: func(string, []string) error {
			return errors.New("native_store_unavailable: no credentials reached the store")
		},
	}

	res := check.Run(&doctor.CheckContext{CityPath: check.cityPath})
	if res.Status != doctor.StatusError {
		t.Fatalf("status = %v, want Error", res.Status)
	}
	if res.Severity != doctor.SeverityAdvisory {
		t.Errorf("severity = %v, want advisory (a forked probe must not gate dispatch)", res.Severity)
	}
	if !strings.Contains(res.Message, "native_store_unavailable") {
		t.Errorf("message = %q, want it to carry the probe failure", res.Message)
	}
	if !strings.Contains(res.FixHint, "BEADS_CREDENTIALS_FILE") {
		t.Errorf("fix hint = %q, want it to name the credentials env var threaded into the gate env", res.FixHint)
	}
	// Gates run the http token command with a narrow PATH, and bd stops at a
	// configured rung that fails, so the hint must say how to write a helper
	// that works there.
	if !strings.Contains(res.FixHint, "BEADS_HTTP_TOKEN_COMMAND") || !strings.Contains(res.FixHint, "absolute") {
		t.Errorf("fix hint = %q, want it to say BEADS_HTTP_TOKEN_COMMAND needs an absolute helper path", res.FixHint)
	}
	// Gates run with the controller's HOME, so the hint must not send the
	// operator after a city HOME that no gate has.
	if strings.Contains(res.FixHint, "HOME=<city>") {
		t.Errorf("fix hint = %q, still says gates run with HOME=<city>", res.FixHint)
	}
	// The blind branch must use the attributing details, not the plain four:
	// those four are only part of the controller/gate env delta.
	if !strings.Contains(strings.Join(res.Details, "\n"), "not threaded into the gate env: ") {
		t.Errorf("details = %v, want the controller-only keys named as candidate causes", res.Details)
	}
}

func TestBuildDoctorChecksRegistersGateSandboxReadCheck(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_DOLT", "skip")
	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}

	old := doctorBeadStorePreflight
	doctorBeadStorePreflight = func(string, func(string) (beads.Store, error)) error { return nil }
	t.Cleanup(func() { doctorBeadStorePreflight = old })

	names := doctorCheckNames(buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{
		SkipCityDoltCheck:    true,
		SkipManagedDoltCheck: true,
	}))
	if doctorCheckIndex(names, "gate-sandbox-reads") < 0 {
		t.Fatalf("gate-sandbox-reads check missing: %v", names)
	}
}

// TestBuildDoctorChecksOmitsGateSandboxReadCheckOnStoreOutage keeps the control
// intact: the probe only distinguishes a blind sandbox from a dead store
// because the store preflight already proved the store reachable with the
// controller's own environment. On an outage there is nothing to differentiate,
// so the check must be omitted with the other store-dependent checks.
func TestBuildDoctorChecksOmitsGateSandboxReadCheckOnStoreOutage(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_DOLT", "skip")
	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}

	old := doctorBeadStorePreflight
	doctorBeadStorePreflight = func(string, func(string) (beads.Store, error)) error {
		return errors.New("dolt circuit breaker is open: server appears down, failing fast")
	}
	t.Cleanup(func() { doctorBeadStorePreflight = old })

	names := doctorCheckNames(buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{
		SkipCityDoltCheck:    true,
		SkipManagedDoltCheck: true,
	}))
	if doctorCheckIndex(names, "gate-sandbox-reads") >= 0 {
		t.Fatalf("gate-sandbox-reads registered during a store outage: %v", names)
	}
}

// TestBuildDoctorChecksOmitsGateSandboxReadCheckOnNonOutagePreflightFailure
// covers the other way the control can be absent. isBeadStoreUnreachable
// deliberately matches only live outages, so a missing or uninitialized store
// leaves storeOK true with the controller's own read still failing. Registering
// the probe there would print "the same read succeeded for the controller" when
// it did not, sending the operator after a sandbox problem that is really a
// store-shape problem.
func TestBuildDoctorChecksOmitsGateSandboxReadCheckOnNonOutagePreflightFailure(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_DOLT", "skip")
	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}

	probeErr := errors.New("no bead store found: .beads is not initialized")
	if isBeadStoreUnreachable(probeErr) {
		t.Fatalf("premise broken: %v is now outage-shaped, pick another non-outage error", probeErr)
	}

	old := doctorBeadStorePreflight
	doctorBeadStorePreflight = func(string, func(string) (beads.Store, error)) error { return probeErr }
	t.Cleanup(func() { doctorBeadStorePreflight = old })

	names := doctorCheckNames(buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{
		SkipCityDoltCheck:    true,
		SkipManagedDoltCheck: true,
	}))
	// The control is gone but the store is not declared down, so the other
	// store-dependent checks stay registered; only the differential is dropped.
	if doctorCheckIndex(names, "beads-store") < 0 {
		t.Fatalf("store checks omitted on a non-outage preflight failure: %v", names)
	}
	if doctorCheckIndex(names, "gate-sandbox-reads") >= 0 {
		t.Fatalf("gate-sandbox-reads registered without a passing control: %v", names)
	}
}

// TestBuildDoctorChecksOmitsGateSandboxReadCheckWhenPreflightSkipped: the
// `gc start` warmup path skips the probe entirely, so there is no control at
// all. The check is WarmupEligible() == false and would be filtered out of
// warmup output anyway; this pins that it is never registered rather than
// relying on the downstream filter.
func TestBuildDoctorChecksOmitsGateSandboxReadCheckWhenPreflightSkipped(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_DOLT", "skip")
	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}

	names := doctorCheckNames(buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{
		SkipCityDoltCheck:    true,
		SkipManagedDoltCheck: true,
		SkipStorePreflight:   true,
	}))
	if doctorCheckIndex(names, "gate-sandbox-reads") >= 0 {
		t.Fatalf("gate-sandbox-reads registered with the preflight skipped: %v", names)
	}
}

// TestGateSandboxRunnerIsTheExactEnvRunner pins the binding the whole check
// rests on. Every other test here injects probe, so swapping the layered
// ExecCommandRunnerWithEnvContext back in would hand the probe the controller's
// own environment — reporting a healthy sandbox while gates stay blind — with
// the suite still green. Mirrors TestHookClaimRunnerIsTheExactEnvRunner.
func TestGateSandboxRunnerIsTheExactEnvRunner(t *testing.T) {
	got := reflect.ValueOf(gateSandboxCommandRunnerWithEnvContext).Pointer()
	want := reflect.ValueOf(beads.ExecCommandRunnerWithExactEnvContext).Pointer()
	if got != want {
		t.Fatal("gateSandboxCommandRunnerWithEnvContext must be beads.ExecCommandRunnerWithExactEnvContext; " +
			"the layering runners merge the controller's own process env onto the probe, which is the exact asymmetry this check exists to detect (ga-pqlgh)")
	}
}

func TestDoctorClipGateOutput(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		if got := doctorClipGateOutput(""); got != "" {
			t.Fatalf("clip(%q) = %q, want empty", "", got)
		}
	})

	t.Run("short output collapses whitespace and is not clipped", func(t *testing.T) {
		t.Parallel()
		got := doctorClipGateOutput("bd list failed:\n  Error 1045\t(28000)\n")
		want := "bd list failed: Error 1045 (28000)"
		if got != want {
			t.Fatalf("clip = %q, want %q", got, want)
		}
	})

	t.Run("long ascii output is clipped with an ellipsis", func(t *testing.T) {
		t.Parallel()
		got := doctorClipGateOutput(strings.Repeat("a", 500))
		if want := strings.Repeat("a", 300) + "…"; got != want {
			t.Fatalf("clip len = %d, want the 300-byte prefix plus an ellipsis", len(got))
		}
	})

	t.Run("a multibyte rune across the cut is not split", func(t *testing.T) {
		t.Parallel()
		// 299 ASCII bytes, then a 3-byte rune straddling byte 300.
		got := doctorClipGateOutput(strings.Repeat("a", 299) + "世" + strings.Repeat("b", 50))
		if !utf8.ValidString(got) {
			t.Fatalf("clip produced invalid UTF-8: %q", got)
		}
		if want := strings.Repeat("a", 299) + "…"; got != want {
			t.Fatalf("clip = %q, want the straddling rune dropped entirely", got)
		}
	})
}

// TestGateSandboxBlindDetailsNameTheControllerOnlyKeys is the attribution half
// of the check: the four HOME-derived values are not the whole delta between
// the controller's read and the gate's, so a blind result must also name the
// keys the gate env structurally cannot carry.
func TestGateSandboxBlindDetailsNameTheControllerOnlyKeys(t *testing.T) {
	env := mustGateSandboxEnv(t, t.TempDir())
	details := gateSandboxBlindDetails(env)

	joined := strings.Join(details, "\n")
	for _, want := range []string{"HOME=", "GC_HOME=", "BEADS_DIR=", "BEADS_CREDENTIALS_FILE="} {
		if !strings.Contains(joined, want) {
			t.Errorf("details %v missing %q", details, want)
		}
	}
	if !strings.Contains(joined, "not threaded into the gate env: ") {
		t.Fatalf("details %v do not name the controller-only keys", details)
	}
	// BD_BIN and the hosted credential passthrough are set by
	// bdRuntimeEnvWithErrorRecoveryContext and never by ConditionEnv.Environ.
	for _, want := range append([]string{"BD_BIN"}, hostedBeadsCredentialPassthroughKeys...) {
		if !strings.Contains(joined, want) {
			t.Errorf("details %v missing controller-only key %q", details, want)
		}
	}

	// The healthy branch stays quiet: a passing probe has no cause to
	// attribute, and nine absent key names would be noise in every report.
	if healthy := strings.Join(gateSandboxDetails(env), "\n"); strings.Contains(healthy, "not threaded into the gate env") {
		t.Errorf("healthy details %q must not carry the blind-result attribution line", healthy)
	}
}

// TestGateSandboxEnvPinsManagedDirectCityOverAmbientEnv is the managed-city
// shape from gastownhall/gascity#8418: `gc init --beads-transport direct` writes
// an EMPTY .beads/config.yaml. That scope resolves as legacy-minimal, not
// authoritative, so the canonical projection skips it and the ambient
// BEADS_DOLT_SERVER_* of another city would survive into the probe. The city's
// own store is gc-managed, so the probe must reach the city's managed port.
func TestGateSandboxEnvPinsManagedDirectCityOverAmbientEnv(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityPath, ".beads", "config.yaml"), "")
	port := strconv.Itoa(writeReachableManagedDoltState(t, cityPath))

	t.Setenv("GC_DOLT_HOST", "other-city-db.example.com")
	t.Setenv("GC_DOLT_PORT", "9999")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "other-city-db.example.com")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "9999")

	lookup := gateSandboxEnvLookup(t, cityPath)

	if got := lookup["BEADS_DOLT_SERVER_PORT"]; got != port {
		t.Errorf("BEADS_DOLT_SERVER_PORT = %q, want the city's managed port %q", got, port)
	}
	if got := lookup["GC_DOLT_PORT"]; got != port {
		t.Errorf("GC_DOLT_PORT = %q, want the city's managed port %q", got, port)
	}
	// The managed layout clears GC_DOLT_HOST, so mirrorBeadsDoltEnv drops
	// BEADS_DOLT_SERVER_HOST and bd defaults to loopback.
	if got, ok := lookup["BEADS_DOLT_SERVER_HOST"]; ok && got != "127.0.0.1" {
		t.Errorf("BEADS_DOLT_SERVER_HOST = %q, want it absent or loopback for a managed city", got)
	}
	if got, ok := lookup["GC_DOLT_HOST"]; ok {
		t.Errorf("GC_DOLT_HOST = %q, want it cleared for a managed city", got)
	}
}

// TestGateSandboxEnvLegacyCityWithCityTomlDoltKeepsConfiguredEndpoint pins the
// guard on the managed projection above: a legacy-minimal city whose endpoint
// comes from city.toml [dolt] host/port is not gc-managed, so the probe env
// must keep that endpoint rather than be rewritten to the managed layout.
func TestGateSandboxEnvLegacyCityWithCityTomlDoltKeepsConfiguredEndpoint(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityPath, ".beads", "config.yaml"), "")
	registerCityDoltConfig(cityPath, config.DoltConfig{Host: "compat-db.example.com", Port: 4406})
	t.Cleanup(func() { clearCityDoltConfig(cityPath) })

	// Simulate a shell that still carries a DIFFERENT city's connection env.
	t.Setenv("GC_DOLT_HOST", "other-city-db.example.com")
	t.Setenv("GC_DOLT_PORT", "9999")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "other-city-db.example.com")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "9999")

	lookup := gateSandboxEnvLookup(t, cityPath)

	for _, key := range []string{"GC_DOLT_HOST", "BEADS_DOLT_SERVER_HOST"} {
		if got := lookup[key]; got != "compat-db.example.com" {
			t.Errorf("%s = %q, want the city.toml [dolt] host %q, not the ambient one", key, got, "compat-db.example.com")
		}
	}
	for _, key := range []string{"GC_DOLT_PORT", "BEADS_DOLT_SERVER_PORT"} {
		if got := lookup[key]; got != "4406" {
			t.Errorf("%s = %q, want the city.toml [dolt] port %q, not the ambient one", key, got, "4406")
		}
	}
	if got, ok := lookup["GC_DOLT_MANAGED_LOCAL"]; ok && got == "1" {
		t.Errorf("GC_DOLT_MANAGED_LOCAL = %q, want no managed projection for a city.toml [dolt] endpoint", got)
	}
}

// TestGateSandboxEnvIsSorted pins a stable env order for the probe.
func TestGateSandboxEnvIsSorted(t *testing.T) {
	env := mustGateSandboxEnv(t, t.TempDir())
	if !slices.IsSorted(env) {
		t.Errorf("gateSandboxEnv() = %v, want sorted entries", env)
	}
}
