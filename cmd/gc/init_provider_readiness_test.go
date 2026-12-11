package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/bootstrap"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/packman"
)

func disableBootstrapForTests(t *testing.T) {
	t.Helper()
	old := bootstrap.BootstrapPacks
	bootstrap.BootstrapPacks = nil
	t.Cleanup(func() { bootstrap.BootstrapPacks = old })
}

// assertPlatformFindings verifies the platform-unavailable findings separately
// from binary and version findings, then returns the latter for exact-list
// assertions.
func assertPlatformFindings(t *testing.T, deps []missingDep, expectedNames ...string) []missingDep {
	t.Helper()

	expected := map[string]string{}
	for _, name := range expectedNames {
		if !platformBackendUnavailableForTest(name) {
			continue
		}
		reason, unavailable := backendUnavailableOnThisPlatform(name)
		if !unavailable {
			t.Fatalf("%q should be reported as unavailable on %s", name, runtime.GOOS)
		}
		if strings.TrimSpace(reason) == "" {
			t.Fatalf("%q platform-unavailable reason is empty", name)
		}
		expected[name] = reason
	}

	actual := map[string]missingDep{}
	kept := make([]missingDep, 0, len(deps))
	for _, dep := range deps {
		reason, unavailable := backendUnavailableOnThisPlatform(dep.name)
		if !unavailable {
			kept = append(kept, dep)
			continue
		}
		if strings.TrimSpace(reason) == "" {
			t.Fatalf("%q platform-unavailable reason is empty", dep.name)
		}
		if strings.TrimSpace(dep.installHint) == "" {
			t.Fatalf("%q platform-unavailable hint is empty", dep.name)
		}
		if dep.installHint != reason {
			t.Fatalf("%q platform-unavailable hint = %q, want platform reason %q", dep.name, dep.installHint, reason)
		}
		if _, ok := actual[dep.name]; ok {
			t.Fatalf("duplicate platform-unavailable finding %q in %v", dep.name, missingDepNames(deps))
		}
		actual[dep.name] = dep
	}
	if got, want := sortedPlatformFindingNames(actual), sortedExpectedPlatformFindingNames(expected); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("platform-unavailable findings = %v, want %v; all findings = %v", got, want, missingDepNames(deps))
	}
	return kept
}

func platformBackendUnavailableForTest(name string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	switch name {
	case "tmux", managedDoltLifecycleDep:
		return true
	default:
		return false
	}
}

func sortedExpectedPlatformFindingNames(expected map[string]string) []string {
	names := make([]string, 0, len(expected))
	for name := range expected {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedPlatformFindingNames(actual map[string]missingDep) []string {
	names := make([]string, 0, len(actual))
	for name := range actual {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// configureInitRemoteImportsForTests makes finalizeInit's remote-import
// install a no-op for every test in this package. TestMain calls it, so a
// test that runs a real init stays hermetic without opting in.
//
// The default template's imports are all served from the binary's embedded
// packs since ga-73eoo (gascity/roles is a bundled subpack of the gascity
// pack; TestInstallInitRemoteImportsGascityTemplateNeedsNoNetwork pins that),
// so a real install no longer clones. The no-op still keeps tests whose
// subject is not the install from materializing the synthetic caches, and
// from taking the machine-wide repo-cache write lock (ga-r0epd).
//
// Tests whose subject is import installation must opt back in with
// useRealInitRemoteImports, against a local file:// remote, or stub
// ensureInitRemoteImportsInstalled directly with the behavior they mean to
// exercise, the way TestFinalizeInitReportsRemoteImportInstallFailure does.
func configureInitRemoteImportsForTests() {
	ensureInitRemoteImportsInstalled = func(string) error { return nil }
}

// useRealInitRemoteImports opts a test back in to the production
// remote-import installer for the rest of the test. Only use it with remotes
// the test owns (file:// fixtures); a github.com source would clone over the
// network.
func useRealInitRemoteImports(t *testing.T) {
	t.Helper()
	prev := ensureInitRemoteImportsInstalled
	t.Cleanup(func() { ensureInitRemoteImportsInstalled = prev })
	ensureInitRemoteImportsInstalled = installInitRemoteImports
}

// stubInitRemoteImports makes finalizeInit's remote-import install a no-op for
// the rest of the test. configureInitRemoteImportsForTests already does this
// package-wide; the explicit call remains valid and documents intent.
func stubInitRemoteImports(t *testing.T) {
	t.Helper()
	prev := ensureInitRemoteImportsInstalled
	t.Cleanup(func() { ensureInitRemoteImportsInstalled = prev })
	ensureInitRemoteImportsInstalled = func(string) error { return nil }
}

func stubInitDependencyChecks(t *testing.T) {
	t.Helper()
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdFreshProviderMinVersion, nil
		case "dolt":
			return "dolt version " + doltMinVersion, nil
		default:
			return binary + " version", nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
}

func stubInitDoltAuthorIdentity(t *testing.T, values map[string]string) {
	t.Helper()
	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(_ context.Context, key string) (string, error) {
		value := strings.TrimSpace(values[key])
		if value == "" {
			return "", errDoltConfigKeyMissing
		}
		return value, nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })
}

func writeBootstrappedManagedBdCity(t *testing.T) string {
	t.Helper()
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`[workspace]
name = "bright-lights"

[beads]
provider = "bd"

[providers.claude]
base = "builtin:claude"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityPath
}

func TestMaybePrintWizardProviderGuidanceNeedsAuth(t *testing.T) {
	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if fresh {
			t.Fatal("wizard guidance should use cached probe mode")
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	var stdout bytes.Buffer
	maybePrintWizardProviderGuidance(wizardConfig{
		interactive: true,
		provider:    "claude",
	}, &stdout)

	out := stdout.String()
	if !strings.Contains(out, "Claude Code is not signed in yet") {
		t.Fatalf("stdout = %q, want readiness note", out)
	}
}

func TestProviderReadinessProbeNameOrdinaryAliasFallsBackToBuiltinAncestor(t *testing.T) {
	cfg := config.DefaultCity("alias-city")
	cfg.Providers = map[string]config.ProviderSpec{
		"claude-fast": {Base: strPtr("builtin:claude")},
	}
	if err := config.BuildResolvedProviderCache(&cfg); err != nil {
		t.Fatalf("BuildResolvedProviderCache: %v", err)
	}

	if got := providerReadinessProbeName("claude-fast", &cfg); got != "claude" {
		t.Fatalf("providerReadinessProbeName(%q) = %q, want %q", "claude-fast", got, "claude")
	}
}

func TestProviderReadinessProbeNameRespectsCommandOverride(t *testing.T) {
	cfg := config.DefaultCity("kiro-city")
	cfg.Providers = map[string]config.ProviderSpec{
		"kiro": {
			Base:    strPtr("builtin:claude"),
			Command: "kiro-cli",
		},
	}
	if err := config.BuildResolvedProviderCache(&cfg); err != nil {
		t.Fatalf("BuildResolvedProviderCache: %v", err)
	}

	if got := providerReadinessProbeName("kiro", &cfg); got != "" {
		t.Fatalf("providerReadinessProbeName(%q) = %q, want empty: a command override to a non-probeable CLI must not fall back to the builtin ancestor", "kiro", got)
	}
}

func TestProviderReadinessProbeNameCanonicalNameCommandOverrideNotMisattributed(t *testing.T) {
	cfg := config.DefaultCity("kiro-as-claude-city")
	cfg.Providers = map[string]config.ProviderSpec{
		"claude": {
			Base:    strPtr("builtin:claude"),
			Command: "kiro-cli",
		},
	}
	if err := config.BuildResolvedProviderCache(&cfg); err != nil {
		t.Fatalf("BuildResolvedProviderCache: %v", err)
	}

	if got := providerReadinessProbeName("claude", &cfg); got != "" {
		t.Fatalf("providerReadinessProbeName(%q) = %q, want empty: a canonical provider name whose command is overridden to a non-probeable CLI must not be probed under its own name", "claude", got)
	}
}

// TestProviderReadinessProbeNameFollowsEffectiveLaunchBinary pins attribution
// to the binary a provider's resolved chain actually launches. A provider
// that merely carries a probe-supported name, or inherits from a provider
// that does, is not that CLI when its effective command is something else.
func TestProviderReadinessProbeNameFollowsEffectiveLaunchBinary(t *testing.T) {
	tests := []struct {
		name       string
		providers  map[string]config.ProviderSpec
		ref        string
		want       string
		skipCache  bool
		wantReason string
	}{
		{
			name:       "builtin alias",
			providers:  map[string]config.ProviderSpec{"claude-fast": {Base: strPtr("builtin:claude")}},
			ref:        "claude-fast",
			want:       "claude",
			wantReason: "an alias whose command comes from the built-in is that built-in's CLI",
		},
		{
			name:       "canonical name with explicit builtin base",
			providers:  map[string]config.ProviderSpec{"claude": {Base: strPtr("builtin:claude")}},
			ref:        "claude",
			want:       "claude",
			wantReason: "a canonical entry that still launches the built-in command stays probed",
		},
		{
			name:       "canonical name without a declared base",
			providers:  map[string]config.ProviderSpec{"claude": {DisplayName: "Claude"}},
			ref:        "claude",
			want:       "claude",
			wantReason: "a canonical entry with no command inherits the built-in it shadows",
		},
		{
			name:       "builtin whose binary differs from its probe name",
			providers:  map[string]config.ProviderSpec{"agy-fast": {Base: strPtr("builtin:antigravity")}},
			ref:        "agy-fast",
			want:       "antigravity",
			wantReason: "the antigravity built-in launches agy but is probed as antigravity",
		},
		{
			name:       "explicit known builtin command",
			providers:  map[string]config.ProviderSpec{"work-claude": {Command: "claude"}},
			ref:        "work-claude",
			want:       "claude",
			wantReason: "an explicit command naming a probe-supported CLI is that CLI",
		},
		{
			name:       "path override to a known builtin",
			providers:  map[string]config.ProviderSpec{"pinned": {Base: strPtr("builtin:claude"), Command: "/opt/tools/claude"}},
			ref:        "pinned",
			want:       "claude",
			wantReason: "a path to a probe-supported CLI is attributed by its file name",
		},
		{
			name:       "single word override",
			providers:  map[string]config.ProviderSpec{"claude": {Base: strPtr("builtin:claude"), Command: "kiro-cli"}},
			ref:        "claude",
			want:       "",
			wantReason: "a canonical name overriding its command to another CLI is not that CLI",
		},
		{
			name:       "multiword override on the canonical name",
			providers:  map[string]config.ProviderSpec{"claude": {Command: "kiro-cli chat"}},
			ref:        "claude",
			want:       "",
			wantReason: "a multiword command is attributed by its first token, not by the provider name",
		},
		{
			name: "command inherited from a custom ancestor",
			providers: map[string]config.ProviderSpec{
				"kiro-wrapper": {Base: strPtr("builtin:claude"), Command: "kiro-cli"},
				"claude":       {Base: strPtr("provider:kiro-wrapper")},
			},
			ref:        "claude",
			want:       "",
			wantReason: "a canonical name inheriting a non-probeable command from a custom ancestor is not that CLI",
		},
		{
			name: "multiword command inherited from a custom ancestor",
			providers: map[string]config.ProviderSpec{
				"kiro-wrapper": {Base: strPtr("builtin:claude"), Command: "kiro-cli chat"},
				"claude":       {Base: strPtr("provider:kiro-wrapper")},
			},
			ref:        "claude",
			want:       "",
			wantReason: "an inherited multiword command is attributed by its first token",
		},
		{
			name: "leaf inheriting a probeable command through a custom ancestor",
			providers: map[string]config.ProviderSpec{
				"team-claude": {Base: strPtr("builtin:claude")},
				"claude-fast": {Base: strPtr("provider:team-claude")},
			},
			ref:        "claude-fast",
			want:       "claude",
			wantReason: "an alias chain that reaches the built-in command stays probed",
		},
		{
			name:       "unrecognized custom command",
			providers:  map[string]config.ProviderSpec{"mine": {Command: "my-agent"}},
			ref:        "mine",
			want:       "",
			wantReason: "a standalone provider with no probe is not probed",
		},
		{
			name:       "resolved cache not built",
			providers:  map[string]config.ProviderSpec{"claude": {Command: "kiro-cli chat"}},
			ref:        "claude",
			want:       "",
			skipCache:  true,
			wantReason: "attribution resolves the chain itself when the cache is absent",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultCity("probe-name-city")
			cfg.Providers = tt.providers
			if !tt.skipCache {
				if err := config.BuildResolvedProviderCache(&cfg); err != nil {
					t.Fatalf("BuildResolvedProviderCache: %v", err)
				}
				if _, ok := cfg.ResolvedProviders[tt.ref]; !ok {
					t.Fatalf("resolved cache has no entry for %q; the fixture must reach the resolver", tt.ref)
				}
			}
			if got := providerReadinessProbeName(tt.ref, &cfg); got != tt.want {
				t.Fatalf("providerReadinessProbeName(%q) = %q, want %q: %s", tt.ref, got, tt.want, tt.wantReason)
			}
		})
	}
}

func TestProviderStatusFixHintIncludesClaudeOAuthToken(t *testing.T) {
	got := providerStatusFixHint("claude", api.ProbeStatusInvalidConfiguration)
	for _, want := range []string{"`claude.ai`", "`oauth_token`", "`firstParty`"} {
		if !strings.Contains(got, want) {
			t.Fatalf("providerStatusFixHint = %q, want %s", got, want)
		}
	}
}

func TestProviderStatusFixHintIncludesClaudeSetupTokenForNeedsAuth(t *testing.T) {
	got := providerStatusFixHint("claude", api.ProbeStatusNeedsAuth)
	for _, want := range []string{"`claude auth login`", "`claude setup-token`", "`CLAUDE_CODE_OAUTH_TOKEN`"} {
		if !strings.Contains(got, want) {
			t.Fatalf("providerStatusFixHint = %q, want %s", got, want)
		}
	}
}

func TestFinalizeInitBlocksProviderReadinessBeforeSupervisorRegistration(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName: "gc init",
	})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	if calledRegister {
		t.Fatal("registerCityWithSupervisor should not be called when provider readiness blocks init")
	}
	if !strings.Contains(stderr.String(), "startup is blocked by provider readiness") {
		t.Fatalf("stderr = %q, want provider readiness block message", stderr.String())
	}
	if !strings.Contains(stderr.String(), "run `claude auth login`") {
		t.Fatalf("stderr = %q, want Claude fix hint", stderr.String())
	}
	if !strings.Contains(stderr.String(), "`claude setup-token`") {
		t.Fatalf("stderr = %q, want Claude setup-token hint", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Override: gc init --skip-provider-readiness") {
		t.Fatalf("stderr = %q, want init override hint", stderr.String())
	}
}

func TestFinalizeInitWarnsForUnprobeableCustomProviderAndContinues(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureCityScaffold(cityPath); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultCity("bright-lights")
	cfg.Workspace.Provider = "wrapper"
	cfg.Providers = map[string]config.ProviderSpec{
		"wrapper": {
			DisplayName: "Wrapper Agent",
			Command:     "sh",
		},
	}
	content, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), content, 0o644); err != nil {
		t.Fatal(err)
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, providers []string, _ bool) (map[string]api.ReadinessItem, error) {
		t.Fatalf("unexpected readiness probe for unprobeable provider: %v", providers)
		return nil, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName: "gc init",
	})
	if code != 0 {
		t.Fatalf("finalizeInit = %d, want 0: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Wrapper Agent is referenced, but Gas City cannot verify its login state automatically yet.") {
		t.Fatalf("stdout = %q, want unprobeable-provider warning", stdout.String())
	}
}

func TestFinalizeInitFetchesRemotePacksBeforeProviderReadiness(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureCityScaffold(cityPath); err != nil {
		t.Fatal(err)
	}

	remote := initBareProviderPackRepo(t, "remote-pack", "claude")
	configText := strings.Join([]string{
		"[workspace]",
		`name = "bright-lights"`,
		`includes = ["remote-pack"]`,
		"",
		"[providers.claude]",
		`base = "builtin:claude"`,
		"",
		"[packs.remote-pack]",
		`source = "` + remote + `"`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}

	probeCalls := 0
	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, providers []string, fresh bool) (map[string]api.ReadinessItem, error) {
		probeCalls++
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		if len(providers) != 1 || providers[0] != "claude" {
			t.Fatalf("providers = %v, want [claude]", providers)
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusConfigured,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName: "gc init",
	})
	if code != 0 {
		t.Fatalf("finalizeInit = %d, want 0: %s", code, stderr.String())
	}
	if probeCalls != 1 {
		t.Fatalf("readiness probe calls = %d, want 1", probeCalls)
	}

	cacheDir := config.PackCachePath(cityPath, "remote-pack", config.PackSource{Source: remote})
	if _, err := os.Stat(filepath.Join(cacheDir, "pack.toml")); err != nil {
		t.Fatalf("expected fetched pack cache at %s: %v", cacheDir, err)
	}
}

func TestFinalizeInitChecksRemoteImportProvidersAfterInstall(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("HOME", t.TempDir())
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	stubInitDependencyChecks(t)
	// The subject is the real install of a local file:// import.
	useRealInitRemoteImports(t)

	remote := initImportBarePackRepo(t, "remote-pack", "", strings.Join([]string{
		"[pack]",
		`name = "remote-pack"`,
		`version = "1.0.0"`,
		"schema = 1",
		"",
		"[providers.claude]",
		`base = "builtin:claude"`,
		"",
		"[[agent]]",
		`name = "worker"`,
		`provider = "claude"`,
		"",
	}, "\n"))
	commit := gitOutputImport(t, remote, "rev-parse", "HEAD")

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureCityScaffold(cityPath); err != nil {
		t.Fatal(err)
	}
	writeCityToml(t, cityPath, `[workspace]
name = "bright-lights"
`)
	writePackToml(t, cityPath, strings.Join([]string{
		"[pack]",
		`name = "bright-lights"`,
		"schema = 1",
		"",
		"[imports.remote]",
		`source = "file://` + filepath.ToSlash(remote) + `"`,
		`version = "sha:` + commit + `"`,
		"",
	}, "\n"))

	probeCalls := 0
	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, providers []string, fresh bool) (map[string]api.ReadinessItem, error) {
		probeCalls++
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		if len(providers) != 1 || providers[0] != "claude" {
			t.Fatalf("providers = %v, want [claude]", providers)
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		t.Fatal("registerCityWithSupervisor should not run when imported provider readiness blocks init")
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName: "gc init",
	})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1; stderr=%s", code, stderr.String())
	}
	if probeCalls != 1 {
		t.Fatalf("readiness probe calls = %d, want 1", probeCalls)
	}
	if !strings.Contains(stderr.String(), "startup is blocked by provider readiness") {
		t.Fatalf("stderr = %q, want provider readiness block", stderr.String())
	}
}

func TestFinalizeInitDoesNotWriteImplicitImportState(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	stubInitRemoteImports(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, defaultWizardConfig(), "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName:           "gc init",
		skipProviderReadiness: true,
	})
	if code != 0 {
		t.Fatalf("finalizeInit = %d, want 0: %s", code, stderr.String())
	}

	implicitPath := filepath.Join(os.Getenv("GC_HOME"), "implicit-import.toml")
	if _, err := os.Stat(implicitPath); !os.IsNotExist(err) {
		t.Fatalf("implicit-import.toml should not be created during finalizeInit, stat err = %v", err)
	}
}

func TestInstallInitRemoteImportsSyncsRemoteImports(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	writeCityToml(t, cityDir, "[workspace]\nname = \"demo\"\n")
	writePackToml(t, cityDir, `[pack]
name = "demo"
schema = 1

[imports.gastown]
source = "https://github.com/gastownhall/gascity-packs/tree/main/gastown"
version = "`+config.PublicGastownPackVersion+`"
`)

	prevSync := syncImports
	prevInstall := installLockedImports
	t.Cleanup(func() {
		syncImports = prevSync
		installLockedImports = prevInstall
	})

	lock := &packman.Lockfile{
		Schema: packman.LockfileSchema,
		Packs: map[string]packman.LockedPack{
			config.PublicGastownPackSource: {
				Version: config.PublicGastownPackVersion,
				Commit:  strings.TrimPrefix(config.PublicGastownPackVersion, "sha:"),
			},
		},
	}
	syncImports = func(cityRoot string, imports map[string]config.Import, mode packman.InstallMode) (*packman.Lockfile, error) {
		if cityRoot != cityDir {
			t.Fatalf("sync cityRoot = %q, want %q", cityRoot, cityDir)
		}
		if mode != packman.InstallResolveIfNeeded {
			t.Fatalf("sync mode = %v, want InstallResolveIfNeeded", mode)
		}
		if got := imports["pack:gastown"]; got.Source != config.PublicGastownPackSource {
			t.Fatalf("pack:gastown import = %+v, want public gastown source", got)
		}
		return lock, nil
	}
	installLockedImports = func(cityRoot string) (*packman.Lockfile, error) {
		if cityRoot != cityDir {
			t.Fatalf("install cityRoot = %q, want %q", cityRoot, cityDir)
		}
		return lock, nil
	}

	if err := installInitRemoteImports(cityDir); err != nil {
		t.Fatalf("installInitRemoteImports: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cityDir, packman.LockfileName)); err != nil {
		t.Fatalf("expected %s to be written: %v", packman.LockfileName, err)
	}
}

func TestInstallInitRemoteImportsSkipsLocalOnlyImports(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	writeCityToml(t, cityDir, "[workspace]\nname = \"demo\"\n")
	writePackToml(t, cityDir, `[pack]
name = "demo"
schema = 1

[imports.local]
source = "./packs/local"
`)

	prevSync := syncImports
	t.Cleanup(func() { syncImports = prevSync })
	syncImports = func(string, map[string]config.Import, packman.InstallMode) (*packman.Lockfile, error) {
		t.Fatal("syncImports should not run for local-only imports")
		return nil, nil
	}

	if err := installInitRemoteImports(cityDir); err != nil {
		t.Fatalf("installInitRemoteImports: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cityDir, packman.LockfileName)); !os.IsNotExist(err) {
		t.Fatalf("%s should not be written for local-only imports, stat err = %v", packman.LockfileName, err)
	}
}

func TestFinalizeInitReportsRemoteImportInstallFailure(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	stubInitDependencyChecks(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, defaultWizardConfig(), "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	prevInstall := ensureInitRemoteImportsInstalled
	t.Cleanup(func() { ensureInitRemoteImportsInstalled = prevInstall })
	ensureInitRemoteImportsInstalled = func(string) error {
		return errors.New("sync failed")
	}

	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		t.Fatal("registerCityWithSupervisor should not run when import install fails")
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName:           "gc init",
		skipProviderReadiness: true,
	})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "installing imports: sync failed") {
		t.Fatalf("stderr = %q, want import install failure", stderr.String())
	}
}

func TestFinalizeInitReportsConfigLoadErrorDuringProviderPreflight(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureCityScaffold(cityPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n[broken"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName: "gc init",
	})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "startup is blocked by configuration loading") {
		t.Fatalf("stderr = %q, want configuration loading message", stderr.String())
	}
	if !strings.Contains(stderr.String(), "loading config for provider readiness") {
		t.Fatalf("stderr = %q, want config load detail", stderr.String())
	}
}

func TestFinalizeInitRecordsProviderOwnershipBeforeReadinessPreflight(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts initFinalizeOptions
		want providerScopeIntent
	}{
		{name: "default", opts: initFinalizeOptions{commandName: "gc init"}, want: providerScopeIntent{Transport: freshScopeTransportDefault, Target: "local"}},
		{name: "direct external", opts: initFinalizeOptions{commandName: "gc init", hostedDolt: hostedDoltInitOptions{Host: "127.0.0.1", Port: "3306", Database: "new_city", ProjectID: "new-city", Transport: "direct", Target: "external"}}, want: providerScopeIntent{Transport: "direct", Target: "external"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			t.Setenv("GC_BEADS", "bd")
			t.Setenv("GC_DOLT", "skip")
			disableBootstrapForTests(t)
			stubInitDependencyChecks(t)
			stubInitDoltAuthorIdentity(t, map[string]string{"user.name": "Test", "user.email": "test@example.test"})
			stubInitRemoteImports(t)

			cityPath := writeBootstrappedManagedBdCity(t)
			if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`[workspace]
name = "bright-lights"
provider = "claude"

[beads]
provider = "bd"

[providers.claude]
base = "builtin:claude"
`), 0o644); err != nil {
				t.Fatal(err)
			}
			probeCalled := false
			oldProbe := initProbeProvidersReadiness
			initProbeProvidersReadiness = func(context.Context, []string, bool) (map[string]api.ReadinessItem, error) {
				probeCalled = true
				return nil, errors.New("provider unavailable")
			}
			t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

			var stdout, stderr bytes.Buffer
			if code := finalizeInit(cityPath, &stdout, &stderr, tt.opts); code != 1 {
				t.Fatalf("finalizeInit = %d, want 1: %s", code, stderr.String())
			}
			if !probeCalled || !strings.Contains(stderr.String(), "provider unavailable") {
				t.Fatalf("readiness preflight did not reach its probe: called=%t stderr=%s", probeCalled, stderr.String())
			}
			entry, owned, err := providerScopeOwnership(cityPath, cityPath)
			if err != nil || !owned || entry.State != providerScopeInitializing || entry.Intent != tt.want {
				t.Fatalf("pending ownership = (%+v, %t, %v), want %+v; stderr=%s", entry, owned, err, tt.want, stderr.String())
			}
			if _, err := os.Stat(filepath.Join(cityPath, ".beads", "config.yaml")); !os.IsNotExist(err) {
				t.Fatalf("provider-owned preflight seeded legacy config.yaml: %v", err)
			}
		})
	}
}

func TestFinalizeInitRecordsProviderOwnershipBeforeDependencyFailure(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeBootstrappedManagedBdCity(t)
	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { initLookPath = oldLookPath })

	var stdout, stderr bytes.Buffer
	if code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init"}); code != 1 {
		t.Fatalf("finalizeInit = %d, want dependency failure: %s", code, stderr.String())
	}
	entry, owned, err := providerScopeOwnership(cityPath, cityPath)
	if err != nil || !owned || entry.State != providerScopeInitializing || entry.Intent != (providerScopeIntent{Transport: freshScopeTransportDefault, Target: "local"}) {
		t.Fatalf("pending ownership after dependency failure = (%+v, %t, %v)", entry, owned, err)
	}
}

// A pending provider-owned scope is held to the same supported range as
// every other scope.
func TestCheckHardDependenciesRequiresTheBdRangeForPendingProviderScope(t *testing.T) {
	city := writeBootstrappedManagedBdCity(t)
	t.Setenv("GC_BEADS", "bd")
	if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	oldLookPath := initLookPath
	initLookPath = func(string) (string, error) { return "/usr/bin/tool", nil }
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		if binary == "bd" {
			return "bd version 1.3.4", nil
		}
		if binary == "dolt" {
			return "dolt version " + doltMinVersion, nil
		}
		return binary + " version", nil
	}
	t.Cleanup(func() { initRunVersion = oldVersion })
	missing := assertPlatformFindings(t, checkHardDependencies(city))
	if len(missing) != 1 || !strings.Contains(missing[0].name, "found v1.3.4; this gc supports bd >= "+bdFreshProviderMinVersion) {
		t.Fatalf("pending provider dependencies = %#v, want bd %s floor", missing, bdFreshProviderMinVersion)
	}
}

// A ready city and a pending provider-owned rig share the supported range,
// so bd 1.3.4 is refused either way, and the refusal names the 1.4.0 floor.
func TestCheckHardDependenciesRequiresTheBdRangeForPendingProviderRig(t *testing.T) {
	for _, tc := range []struct {
		name           string
		pendingRig     bool
		wantFreshFloor bool
	}{
		{name: "ready city is refused at the range floor", wantFreshFloor: true},
		{name: "ready city with pending rig requires provider floor", pendingRig: true, wantFreshFloor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			rig := filepath.Join(city, "rigs", "fresh")
			if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(rig, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"deps\"\n\n[beads]\nprovider = \"bd\"\n\n[[rigs]]\nname = \"fresh\"\npath = \"rigs/fresh\"\nprefix = \"fr\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
				t.Fatal(err)
			}
			if err := markProviderScopeOwnershipReady(city, city); err != nil {
				t.Fatal(err)
			}
			if tc.pendingRig {
				if err := persistProviderScopeOwnership(city, rig, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
					t.Fatal(err)
				}
			}
			oldLookPath := initLookPath
			initLookPath = func(string) (string, error) { return "/usr/bin/tool", nil }
			t.Cleanup(func() { initLookPath = oldLookPath })
			oldVersion := initRunVersion
			initRunVersion = func(binary string, _ ...string) (string, error) {
				if binary == "bd" {
					return "bd version 1.3.4", nil
				}
				if binary == "dolt" {
					return "dolt version " + doltMinVersion, nil
				}
				return binary + " version", nil
			}
			t.Cleanup(func() { initRunVersion = oldVersion })
			missing := assertPlatformFindings(t, checkHardDependencies(city))
			gotFreshFloor := false
			for _, dep := range missing {
				gotFreshFloor = gotFreshFloor || strings.Contains(dep.name, "this gc supports bd >= "+bdFreshProviderMinVersion)
			}
			if gotFreshFloor != tc.wantFreshFloor {
				t.Fatalf("pending rig=%t dependencies=%#v, fresh floor=%t want %t", tc.pendingRig, missing, gotFreshFloor, tc.wantFreshFloor)
			}
		})
	}
}

func TestBdRangeFloorAcceptsReleaseCandidateAndRelease(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    bool
	}{{"1.3.4", false}, {"1.4.0-rc.1", true}, {"1.4.0", true}} {
		t.Run(tt.version, func(t *testing.T) {
			got := classifyBDVersionLine("bd version " + tt.version).Supported()
			if got != tt.want {
				t.Fatalf("bd %s accepted=%t, want %t", tt.version, got, tt.want)
			}
		})
	}
}

func TestFinalizeInitWithoutProgressSkipsStepCounter(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusConfigured,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return true, "", true },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{
		commandName:  "gc init",
		showProgress: false,
	})
	if code != 0 {
		t.Fatalf("finalizeInit = %d, want 0: %s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "[9/9]") {
		t.Fatalf("stdout = %q, want no progress counter", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Waiting for supervisor to start city...") {
		t.Fatalf("stdout = %q, want plain wait message", stdout.String())
	}
}

func TestCmdInitResumesFinalizeForExistingCity(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "gastown",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, providers []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("cmdInit resume should force a fresh readiness probe")
		}
		if len(providers) != 1 || providers[0] != "claude" {
			t.Fatalf("providers = %v, want [claude]", providers)
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code = cmdInit([]string{cityPath}, "", "", &stdout, &stderr)
	if code != 1 {
		t.Fatalf("cmdInit = %d, want 1", code)
	}
	if calledRegister {
		t.Fatal("registerCityWithSupervisor should not run when provider readiness blocks resumed init")
	}
	if strings.Contains(stderr.String(), "already initialized") {
		t.Fatalf("stderr = %q, want resumed readiness guidance instead of already initialized", stderr.String())
	}
	if !strings.Contains(stdout.String(), "resuming startup checks") {
		t.Fatalf("stdout = %q, want resume notice", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Referenced providers not ready:") {
		t.Fatalf("stderr = %q, want provider readiness guidance", stderr.String())
	}
}

func TestLoadInitProviderPreflightConfigFallsBackForUninstalledRemoteImports(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "gastown",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	cfg, err := loadInitProviderPreflightConfig(cityPath)
	if err != nil {
		t.Fatalf("loadInitProviderPreflightConfig: %v", err)
	}
	if got := cfg.Workspace.Provider; got != "claude" {
		t.Fatalf("Workspace.Provider = %q, want claude", got)
	}
}

func TestCmdInitSkipProviderReadinessBypassesBlockedProvider(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	probeCalled := false
	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, _ bool) (map[string]api.ReadinessItem, error) {
		probeCalled = true
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code = cmdInitWithOptions([]string{cityPath}, "", "", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("cmdInitWithOptions = %d, want 0: %s", code, stderr.String())
	}
	if probeCalled {
		t.Fatal("provider readiness probe should be skipped")
	}
	if !calledRegister {
		t.Fatal("registerCityWithSupervisor should run when readiness is skipped")
	}
	if !strings.Contains(stdout.String(), "Skipping provider readiness checks") {
		t.Fatalf("stdout = %q, want skip readiness progress", stdout.String())
	}
}

// TestCmdInitSkipProviderReadinessAllowsBuiltinWithoutProbe verifies that
// --skip-provider-readiness lets --default-provider select any builtin
// provider, not just the subset with a readiness probe. "omp" (Oh My Pi) is
// a real builtin (internal/worker/builtin/profiles.go) with no readiness
// probe registered, so normalizeInitProvider's readiness-only allowlist
// rejects it even when the caller explicitly asked to skip readiness checks
// (#4392). ("pi" was the original exemplar but now has a probe of its own;
// swap in another probe-less builtin if omp ever gains one too.)
func TestCmdInitSkipProviderReadinessAllowsBuiltinWithoutProbe(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	stubInitRemoteImports(t)

	if api.SupportsProviderReadiness("omp") {
		t.Fatal("test assumption broken: \"omp\" now has a readiness probe, pick a different probe-less builtin")
	}
	found := false
	for _, name := range config.BuiltinProviderOrder() {
		if name == "omp" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("test assumption broken: \"omp\" is no longer a builtin provider")
	}

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--default-provider", "omp", "--skip-provider-readiness", "--no-start", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gc init --default-provider omp --skip-provider-readiness = %d, want 0; stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	if strings.Contains(stderr.String(), "unknown provider") {
		t.Fatalf("stderr = %q, want no unknown-provider rejection for a skipped-readiness builtin", stderr.String())
	}
}

// TestNormalizeInitProviderAcceptsPiWithoutSkip locks in the payoff of
// probePi: now that pi has a readiness probe, --default-provider pi is
// accepted by the readiness-aware allowlist on its own, so `gc init
// --default-provider pi` stops needing --skip-provider-readiness.
func TestNormalizeInitProviderAcceptsPiWithoutSkip(t *testing.T) {
	got, err := normalizeInitProvider("pi", false)
	if err != nil {
		t.Fatalf("normalizeInitProvider(pi, false) = %q, %v; want %q, nil", got, err, "pi")
	}
	if got != "pi" {
		t.Fatalf("normalizeInitProvider(pi, false) = %q, want %q", got, "pi")
	}
}

func TestCmdInitNoStartSkipsSupervisorRegistration(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	stubInitRemoteImports(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--provider", "claude", "--skip-provider-readiness", "--no-start", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gc init --no-start = %d, want 0; stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	if calledRegister {
		t.Fatal("registerCityWithSupervisor should not run when --no-start is set")
	}
	if !strings.Contains(stdout.String(), "Skipping supervisor startup") {
		t.Fatalf("stdout = %q, want no-start progress", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Next: cd ") {
		t.Fatalf("stdout = %q, want next start command", stdout.String())
	}
}

func TestShellQuotePathQuotesMetacharacters(t *testing.T) {
	got := shellQuotePathForOS("/tmp/test&dir", "linux")
	want := "'/tmp/test&dir'"
	if got != want {
		t.Fatalf("shellQuotePathForOS = %q, want %q", got, want)
	}
}

func TestShellQuotePathForOSEmptyString(t *testing.T) {
	got := shellQuotePathForOS("", "linux")
	if got != "''" {
		t.Fatalf("shellQuotePathForOS empty = %q, want %q", got, "''")
	}
}

func TestShellQuotePathForOSWindows(t *testing.T) {
	got := shellQuotePathForOS(`C:\my city`, "windows")
	want := `"C:\my city"`
	if got != want {
		t.Fatalf("shellQuotePathForOS windows = %q, want %q", got, want)
	}
}

func TestInitRunVersionTimesOutHungVersionCommand(t *testing.T) {
	oldCommandContext := initRunVersionCommandContext
	stubInitProbeBudgets(t, []time.Duration{50 * time.Millisecond, 50 * time.Millisecond})
	initRunVersionCommandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcessInitRunVersionHang", "--")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd
	}
	t.Cleanup(func() {
		initRunVersionCommandContext = oldCommandContext
	})

	start := time.Now()
	line, err := initRunVersion("hung-binary")
	if err == nil {
		t.Fatal("initRunVersion error = nil, want timeout")
	}
	if line != "" {
		t.Fatalf("initRunVersion line = %q, want empty on timeout", line)
	}
	if !errors.Is(err, errInitProbeTimedOut) {
		t.Fatalf("initRunVersion error = %v, want errInitProbeTimedOut", err)
	}
	if !strings.Contains(err.Error(), "hung-binary version probe timed out after") {
		t.Fatalf("initRunVersion error = %q, want probe name and attempt count", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("initRunVersion elapsed = %v, want timeout-bound execution", elapsed)
	}
}

func stubInitProbeBudgets(t *testing.T, budgets []time.Duration) {
	t.Helper()
	oldBudgets := initProbeAttemptTimeouts
	oldBackoff := initProbeRetryBackoff
	initProbeAttemptTimeouts = budgets
	initProbeRetryBackoff = 0
	oldNotice := initProbeNotice
	initProbeNotice = io.Discard
	t.Cleanup(func() {
		initProbeAttemptTimeouts = oldBudgets
		initProbeRetryBackoff = oldBackoff
		initProbeNotice = oldNotice
	})
}

func TestRunInitProbeWithRetryPrintsNoticeOnEachSlowRetry(t *testing.T) {
	stubInitProbeBudgets(t, []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, time.Second})
	var notices bytes.Buffer
	initProbeNotice = &notices

	attempts := 0
	err := runInitProbeWithRetry(context.Background(), "dolt identity", func(ctx context.Context) error {
		attempts++
		if attempts < 3 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("runInitProbeWithRetry error = %v", err)
	}
	want := "dolt identity probe slow, retrying (attempt 2, 20ms)\n" +
		"dolt identity probe slow, retrying (attempt 3, 1s)\n"
	if notices.String() != want {
		t.Fatalf("notices = %q, want %q", notices.String(), want)
	}
}

func TestRunInitProbeWithRetryStopsAtParentDeadline(t *testing.T) {
	stubInitProbeBudgets(t, []time.Duration{time.Hour, time.Hour, time.Hour})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	attempts := 0
	err := runInitProbeWithRetry(ctx, "dolt identity", func(ctx context.Context) error {
		attempts++
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, errInitProbeTimedOut) {
		t.Fatalf("error = %v, want errInitProbeTimedOut", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1 (the overall deadline ends the probe)", attempts)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("elapsed = %v, want bounded by the parent deadline", elapsed)
	}
}

// A hung dolt must not stall the identity preflight beyond the shared cap:
// both keys together stay within initDoltIdentityProbeTotal.
func TestCheckDoltAuthorIdentityCapsTotalProbeTime(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "bd")
	stubInitDependencyChecks(t)
	stubInitProbeBudgets(t, []time.Duration{time.Hour})
	oldTotal := initDoltIdentityProbeTotal
	initDoltIdentityProbeTotal = 150 * time.Millisecond
	t.Cleanup(func() { initDoltIdentityProbeTotal = oldTotal })

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(ctx context.Context, _ string) (string, error) {
		return "", runInitProbeWithRetry(ctx, "dolt identity", func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		})
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	start := time.Now()
	status := checkDoltAuthorIdentity(t.TempDir())
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("identity preflight took %v, want it capped near %v", elapsed, initDoltIdentityProbeTotal)
	}
	if len(status.probeErrors) != 2 {
		t.Fatalf("probe errors = %#v, want both keys reported as timed out", status.probeErrors)
	}
}

func TestRunInitProbeWithRetryRetriesOnlyTimedOutAttempts(t *testing.T) {
	stubInitProbeBudgets(t, []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, time.Second})

	attempts := 0
	err := runInitProbeWithRetry(context.Background(), "slow probe", func(ctx context.Context) error {
		attempts++
		if attempts < 3 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("runInitProbeWithRetry error = %v, want success on third attempt", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

func TestRunInitProbeWithRetryDoesNotRetryRealFailures(t *testing.T) {
	stubInitProbeBudgets(t, []time.Duration{time.Second, time.Second})

	attempts := 0
	realErr := errors.New("exit status 2")
	err := runInitProbeWithRetry(context.Background(), "broken probe", func(context.Context) error {
		attempts++
		return realErr
	})
	if !errors.Is(err, realErr) {
		t.Fatalf("runInitProbeWithRetry error = %v, want the attempt's own error", err)
	}
	if errors.Is(err, errInitProbeTimedOut) {
		t.Fatalf("runInitProbeWithRetry error = %v, must not be reported as a timeout", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1 (real failures are not retried)", attempts)
	}
}

func TestInitRunDoltConfigGetRetriesSlowProbeOnLoadedHost(t *testing.T) {
	stubInitProbeBudgets(t, []time.Duration{300 * time.Millisecond, 10 * time.Second})
	binDir := t.TempDir()
	marker := filepath.Join(binDir, "first-call-done")
	doltPath := filepath.Join(binDir, "dolt")
	script := "#!/bin/sh\n" +
		"if [ ! -e " + shellQuotePOSIXPath(marker) + " ]; then\n" +
		"  : > " + shellQuotePOSIXPath(marker) + "\n" +
		"  exec sleep 30\n" +
		"fi\n" +
		"echo 'Test User'\n"
	if err := os.WriteFile(doltPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	value, err := initRunDoltConfigGet(context.Background(), "user.name")
	if err != nil {
		t.Fatalf("initRunDoltConfigGet error = %v, want success after retry", err)
	}
	if value != "Test User" {
		t.Fatalf("value = %q, want %q", value, "Test User")
	}
}

func TestInitRunDoltConfigGetReportsTimeoutAfterAllAttempts(t *testing.T) {
	stubInitProbeBudgets(t, []time.Duration{100 * time.Millisecond, 100 * time.Millisecond})
	binDir := t.TempDir()
	doltPath := filepath.Join(binDir, "dolt")
	if err := os.WriteFile(doltPath, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, err := initRunDoltConfigGet(context.Background(), "user.name")
	if !errors.Is(err, errInitProbeTimedOut) {
		t.Fatalf("initRunDoltConfigGet error = %v, want errInitProbeTimedOut", err)
	}
	if errors.Is(err, errDoltConfigKeyMissing) {
		t.Fatalf("initRunDoltConfigGet error = %v, timeout must not read as missing key", err)
	}
	if !strings.Contains(err.Error(), "dolt identity probe timed out after") {
		t.Fatalf("initRunDoltConfigGet error = %q, want attempt detail", err)
	}
}

func TestHelperProcessInitRunVersionHang(_ *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	time.Sleep(10 * time.Second)
	os.Exit(0)
}

func initBareProviderPackRepo(t *testing.T, name, provider string) string {
	t.Helper()

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	bareDir := filepath.Join(root, name+".git")

	mustGit(t, "", "init", workDir)
	packToml := strings.Join([]string{
		"[pack]",
		`name = "` + name + `"`,
		`version = "1.0.0"`,
		"schema = 1",
		"",
		"[providers." + provider + "]",
		`base = "builtin:` + provider + `"`,
		"",
		"[[agent]]",
		`name = "worker"`,
		`provider = "` + provider + `"`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(workDir, "pack.toml"), []byte(packToml), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, workDir, "add", "-A")
	mustGit(t, workDir, "commit", "-m", "initial")
	mustGit(t, workDir, "clone", "--bare", workDir, bareDir)
	return bareDir
}

func TestCheckHardDependenciesTreatsExecGcBeadsBdAsBdContract(t *testing.T) {
	t.Setenv("GC_BEADS", "exec:/tmp/gc-beads-bd")

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if name == "dolt" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "flock", "tmux", "jq", "git", "pgrep", "lsof":
			return binary + " version", nil
		default:
			return binary + " version " + doltMinVersion, nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	missing := assertPlatformFindings(t, checkHardDependencies(t.TempDir()), managedDoltLifecycleDep)
	if len(missing) != 1 {
		t.Fatalf("missing deps = %#v, want only dolt", missing)
	}
	if missing[0].name != "dolt" {
		t.Fatalf("missing dep = %#v, want dolt", missing[0])
	}
}

func TestCheckHardDependenciesRequiresBoundedRunnerForBdContract(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		switch name {
		case "timeout", "gtimeout", "python3":
			return "", os.ErrNotExist
		default:
			return "/usr/bin/" + name, nil
		}
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "flock", "tmux", "jq", "git", "pgrep", "lsof":
			return binary + " version", nil
		default:
			return binary + " version " + doltMinVersion, nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	missing := assertPlatformFindings(t, checkHardDependencies(t.TempDir()), managedDoltLifecycleDep)
	if !posixShellAutomationEnabled() {
		// The bounded runner exists for the POSIX shell automation. Where that
		// automation does not run, requiring it would block a city on a tool
		// nothing will invoke.
		if len(missing) != 0 {
			t.Fatalf("missing deps = %#v, want none where the POSIX shell automation is disabled", missing)
		}
		return
	}
	if len(missing) != 1 {
		t.Fatalf("missing deps = %#v, want only bounded runner", missing)
	}
	if missing[0].name != "timeout/gtimeout/python3" {
		t.Fatalf("missing dep = %#v, want timeout/gtimeout/python3", missing[0])
	}
}

func TestCheckHardDependenciesAcceptsPythonFallbackForBdContract(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		switch name {
		case "timeout", "gtimeout":
			return "", os.ErrNotExist
		default:
			return "/usr/bin/" + name, nil
		}
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "flock", "tmux", "jq", "git", "pgrep", "lsof":
			return binary + " version", nil
		default:
			return binary + " version " + doltMinVersion, nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	if missing := assertPlatformFindings(t, checkHardDependencies(t.TempDir()), managedDoltLifecycleDep); len(missing) != 0 {
		t.Fatalf("missing deps = %#v, want python3 fallback to satisfy bounded runner", missing)
	}
}

// TestCheckHardDependenciesEnforcesTheBd140Floor pins the minimum supported bd.
// bd 1.4.0 is the series gc links (PHASE3 OD-P3-2): a bd 1.3.x cannot serve a
// store the 1.4 library migrated. Every older line is refused with the found
// version and the supported range; 1.4.0 itself passes.
func TestCheckHardDependenciesEnforcesTheBd140Floor(t *testing.T) {
	if bdMinVersion != "1.4.0" {
		t.Fatalf("bdMinVersion = %q, want 1.4.0", bdMinVersion)
	}
	for _, tc := range []struct {
		bd     string
		refuse bool
	}{
		{bd: "1.0.3", refuse: true},
		{bd: "1.0.4", refuse: true},
		{bd: "1.1.2", refuse: true},
		{bd: "1.2.2", refuse: true},
		{bd: "1.3.0", refuse: true},
		{bd: "1.3.4", refuse: true},
		{bd: "1.4.0", refuse: false},
		{bd: "1.4.1", refuse: false},
	} {
		t.Run(tc.bd, func(t *testing.T) {
			t.Setenv("GC_BEADS", "bd")

			oldLookPath := initLookPath
			initLookPath = func(name string) (string, error) {
				return "/usr/bin/" + name, nil
			}
			t.Cleanup(func() { initLookPath = oldLookPath })

			oldRunVersion := initRunVersion
			initRunVersion = func(binary string, _ ...string) (string, error) {
				switch binary {
				case "bd":
					return "bd version " + tc.bd, nil
				case "dolt":
					return "dolt version " + doltMinVersion, nil
				case "flock", "tmux", "jq", "git", "pgrep", "lsof":
					return binary + " version", nil
				default:
					return binary + " version " + doltMinVersion, nil
				}
			}
			t.Cleanup(func() { initRunVersion = oldRunVersion })

			missing := assertPlatformFindings(t, checkHardDependencies(t.TempDir()), managedDoltLifecycleDep)
			if !tc.refuse {
				if len(missing) != 0 {
					t.Fatalf("missing deps = %#v, want bd %s accepted", missing, tc.bd)
				}
				return
			}
			if len(missing) != 1 {
				t.Fatalf("missing deps = %#v, want only the bd version rejection", missing)
			}
			if want := "bd (found v" + tc.bd + "; this gc supports bd >= 1.4.0 and < 1.5.0)"; missing[0].name != want {
				t.Fatalf("missing dep = %q, want %q", missing[0].name, want)
			}
		})
	}
}

func TestCheckHardDependenciesRejectsDoltPreReleaseAtFloor(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "dolt":
			return "dolt version 2.0.7-rc1", nil
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "flock", "tmux", "jq", "git", "pgrep", "lsof":
			return binary + " version", nil
		default:
			return binary + " version " + doltMinVersion, nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	missing := assertPlatformFindings(t, checkHardDependencies(t.TempDir()), managedDoltLifecycleDep)
	if len(missing) != 1 {
		t.Fatalf("missing deps = %#v, want only dolt prerelease rejection", missing)
	}
	if !strings.Contains(missing[0].name, "dolt") || !strings.Contains(missing[0].name, "2.0.7-rc1") {
		t.Fatalf("missing dep = %#v, want dolt prerelease version in dependency name", missing[0])
	}
}

func TestCheckHardDependenciesRequiresBdToolsForBdRigUnderFileCity(t *testing.T) {
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(`[workspace]
name = "demo"

[beads]
provider = "file"

[[rigs]]
name = "frontend"
path = "frontend"
prefix = "fe"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rigDir, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"fe"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if name == "dolt" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "flock", "tmux", "jq", "git", "pgrep", "lsof":
			return binary + " version", nil
		default:
			return binary + " version " + doltMinVersion, nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	missing := assertPlatformFindings(t, checkHardDependencies(cityDir), managedDoltLifecycleDep)
	if len(missing) != 1 || missing[0].name != "dolt" {
		t.Fatalf("missing deps = %#v, want only dolt for bd-backed rig", missing)
	}
}

func TestCheckHardDependenciesRequiresBdToolsForSiteBoundBdRigUnderFileCity(t *testing.T) {
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(`[workspace]
name = "demo"

[beads]
provider = "file"

[[rigs]]
name = "frontend"
prefix = "fe"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".gc", "site.toml"), []byte(`[[rig]]
name = "frontend"
path = "frontend"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rigDir, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"fe"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if name == "dolt" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "flock", "tmux", "jq", "git", "pgrep", "lsof":
			return binary + " version", nil
		default:
			return binary + " version " + doltMinVersion, nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	missing := assertPlatformFindings(t, checkHardDependencies(cityDir), managedDoltLifecycleDep)
	if len(missing) != 1 || missing[0].name != "dolt" {
		t.Fatalf("missing deps = %#v, want only dolt for site-bound bd-backed rig", missing)
	}
}

func TestFinalizeInitCanonicalizesBdStoreBeforeProviderReadinessBlock(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	stubInitDependencyChecks(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		entry, owned, err := providerScopeOwnership(cityPath, cityPath)
		if err != nil || !owned || entry.State != providerScopeInitializing {
			t.Fatalf("pending provider ownership before readiness block = (%+v, %t, %v)", entry, owned, err)
		}
		for _, name := range []string{"metadata.json", "config.yaml"} {
			if _, err := os.Stat(filepath.Join(cityPath, ".beads", name)); !os.IsNotExist(err) {
				t.Fatalf("provider-owned preflight seeded legacy %s: %v", name, err)
			}
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init"})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	if calledRegister {
		t.Fatal("registerCityWithSupervisor should not run when provider readiness blocks init")
	}
	entry, owned, err := providerScopeOwnership(cityPath, cityPath)
	if err != nil || !owned || entry.State != providerScopeInitializing {
		t.Fatalf("pending provider ownership after readiness block = (%+v, %t, %v)", entry, owned, err)
	}
	for _, name := range []string{"metadata.json", "config.yaml"} {
		if _, err := os.Stat(filepath.Join(cityPath, ".beads", name)); !os.IsNotExist(err) {
			t.Fatalf("provider-owned readiness block seeded legacy %s: %v", name, err)
		}
	}
}

func TestFinalizeInitBlocksManagedBdWhenDoltIdentityMissing(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "")
	disableBootstrapForTests(t)
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{})

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(context.Context, []string, bool) (map[string]api.ReadinessItem, error) {
		t.Fatal("provider readiness should not run before Dolt identity is configured")
		return nil, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init"})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	text := stderr.String()
	for _, want := range []string{
		"startup is blocked by Dolt author identity",
		"user.name",
		"user.email",
		`dolt config --global --add user.name "Your Name"`,
		`dolt config --global --add user.email "you@example.com"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
}

func TestDoStartBlocksManagedBdWhenDoltIdentityMissingBeforeSupervisorRegistration(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{})

	cityPath := writeBootstrappedManagedBdCity(t)

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code := doStart([]string{cityPath}, false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doStart code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if calledRegister {
		t.Fatal("registerCityWithSupervisor should not run before Dolt identity is configured")
	}
	text := stderr.String()
	for _, want := range []string{
		"gc start: city created, but startup is blocked by Dolt author identity",
		"user.name",
		"user.email",
		`dolt config --global --add user.name "Your Name"`,
		`dolt config --global --add user.email "you@example.com"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
}

func TestDoStartForegroundBlocksManagedBdWhenDoltIdentityMissingBeforeLifecycle(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{})

	cityPath := writeBootstrappedManagedBdCity(t)

	var stdout, stderr bytes.Buffer
	code := doStart([]string{cityPath}, true, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doStart --foreground code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	text := stderr.String()
	for _, want := range []string{
		"gc start: city created, but startup is blocked by Dolt author identity",
		"user.name",
		"user.email",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, `hint: run "gc doctor"`) {
		t.Fatalf("stderr shows lifecycle failure instead of identity preflight:\n%s", text)
	}
}

func TestDoStartForegroundReportsHardDependenciesBeforeDoltIdentity(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if name == "bd" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, _ ...string) (string, error) {
		switch binary {
		case "bd":
			return "bd version " + bdMinVersion, nil
		case "dolt":
			return "dolt version " + doltMinVersion, nil
		default:
			return binary + " version", nil
		}
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })

	oldDoltConfigGet := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("Dolt identity should not be probed before hard dependency failures are reported")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = oldDoltConfigGet })

	cityPath := writeBootstrappedManagedBdCity(t)

	var stdout, stderr bytes.Buffer
	code := doStart([]string{cityPath}, true, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doStart --foreground code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	text := stderr.String()
	for _, want := range []string{
		"gc start: missing required dependencies:",
		"bd",
		"gc start: install the missing dependencies, then try again",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "startup is blocked by Dolt author identity") {
		t.Fatalf("stderr reports identity before hard dependencies:\n%s", text)
	}
}

func TestCheckDoltAuthorIdentitySkipsWhenGCDoltSkip(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", " skip ")
	stubInitDependencyChecks(t)

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("Dolt identity should not be probed when GC_DOLT=skip")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	if status := checkDoltAuthorIdentity(t.TempDir()); status.blocked() {
		t.Fatalf("checkDoltAuthorIdentity blocked with GC_DOLT=skip: %#v", status)
	}
}

func TestGCDoltSkipTrimsWhitespace(t *testing.T) {
	t.Setenv("GC_DOLT", " skip ")

	if !gcDoltSkip() {
		t.Fatal("gcDoltSkip() = false, want true for whitespace-padded skip")
	}
}

func TestCheckDoltAuthorIdentityReportsPartialMissingKey(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "bd")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{"user.name": "Test User"})

	status := checkDoltAuthorIdentity(t.TempDir())
	if len(status.probeErrors) != 0 {
		t.Fatalf("probe errors = %#v, want none", status.probeErrors)
	}
	if got, want := strings.Join(status.missingKeys, ","), "user.email"; got != want {
		t.Fatalf("missing keys = %q, want %q", got, want)
	}
}

func TestCheckDoltAuthorIdentitySkipsWhenDoltMissing(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "bd")

	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) {
		if name == "dolt" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { initLookPath = oldLookPath })

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("Dolt identity should not be probed when dolt is not on PATH")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	if status := checkDoltAuthorIdentity(t.TempDir()); status.blocked() {
		t.Fatalf("checkDoltAuthorIdentity blocked without dolt on PATH: %#v", status)
	}
}

func TestCheckDoltAuthorIdentitySkipsRigExternalDoltUnderFileCity(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "file")
	stubInitDependencyChecks(t)

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(`[workspace]
name = "demo"

[beads]
provider = "file"

[[rigs]]
name = "frontend"
path = "frontend"
prefix = "fe"
dolt_host = "rig-db.example.com"
dolt_port = "3307"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rigDir, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"fe"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("rig-only external Dolt should not require local identity")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	if status := checkDoltAuthorIdentity(cityDir); status.blocked() {
		t.Fatalf("checkDoltAuthorIdentity blocked for rig external Dolt: %#v", status)
	}
}

func TestCheckDoltAuthorIdentitySkipsCityExternalDoltFromConfig(t *testing.T) {
	clearInheritedBeadsEnv(t)
	stubInitDependencyChecks(t)

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(`[workspace]
name = "demo"

[beads]
provider = "bd"

[dolt]
host = "city-db.example.com"
port = 3307
`), 0o644); err != nil {
		t.Fatal(err)
	}

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("city external Dolt should not require local identity")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	if status := checkDoltAuthorIdentity(cityDir); status.blocked() {
		t.Fatalf("checkDoltAuthorIdentity blocked for city external Dolt: %#v", status)
	}
}

func TestCheckDoltAuthorIdentitySkipsABoundCityWithManagedDoltConfig(t *testing.T) {
	clearInheritedBeadsEnv(t)
	stubInitDependencyChecks(t)

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(`[workspace]
name = "demo"

[beads]
provider = "bd"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: gc
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeOpaqueBindingScopeFixture(t, cityDir)

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) {
		t.Fatal("a city gc does not serve must not require a local Dolt identity")
		return "", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	if status := checkDoltAuthorIdentity(cityDir); status.blocked() {
		t.Fatalf("checkDoltAuthorIdentity blocked for a city gc does not serve: %#v", status)
	}
}

func TestCheckDoltAuthorIdentityUsesCanonicalManagedCityOverStaleExternalConfig(t *testing.T) {
	clearInheritedBeadsEnv(t)
	stubInitDependencyChecks(t)

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(`[workspace]
name = "demo"

[beads]
provider = "bd"

[dolt]
host = "stale-db.example.com"
port = 3307
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: gc
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}
	stubInitDoltAuthorIdentity(t, map[string]string{})

	status := checkDoltAuthorIdentity(cityDir)
	if got, want := strings.Join(status.missingKeys, ","), "user.name,user.email"; got != want {
		t.Fatalf("missing keys = %q, want %q", got, want)
	}
	if len(status.probeErrors) != 0 {
		t.Fatalf("probe errors = %#v, want none", status.probeErrors)
	}
}

func TestCheckDoltAuthorIdentityReportsProbeErrorsSeparately(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "bd")
	stubInitDependencyChecks(t)

	old := initRunDoltConfigGet
	initRunDoltConfigGet = func(_ context.Context, key string) (string, error) {
		if key == "user.name" {
			return "", fmt.Errorf("dolt config probe timed out after 2s")
		}
		return "test@example.com", nil
	}
	t.Cleanup(func() { initRunDoltConfigGet = old })

	status := checkDoltAuthorIdentity(t.TempDir())
	if len(status.missingKeys) != 0 {
		t.Fatalf("missing keys = %#v, want none", status.missingKeys)
	}
	if len(status.probeErrors) != 1 || status.probeErrors[0].key != "user.name" {
		t.Fatalf("probe errors = %#v, want user.name probe error", status.probeErrors)
	}

	var stderr bytes.Buffer
	printDoltAuthorIdentityBlock(&stderr, "gc init", status)
	text := stderr.String()
	for _, want := range []string{
		"Could not verify Dolt identity:",
		"user.name: dolt config probe timed out after 2s",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Missing Dolt config:") {
		t.Fatalf("stderr misreported probe error as missing config:\n%s", text)
	}
}

func TestInitRunDoltConfigGetReportsExitStderrAsProbeError(t *testing.T) {
	binDir := t.TempDir()
	doltPath := filepath.Join(binDir, "dolt")
	if err := os.WriteFile(doltPath, []byte("#!/bin/sh\necho 'unreadable global config' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	value, err := initRunDoltConfigGet(context.Background(), "user.name")
	if value != "" {
		t.Fatalf("value = %q, want empty", value)
	}
	if err == nil {
		t.Fatal("initRunDoltConfigGet error = nil, want probe error")
	}
	if errors.Is(err, errDoltConfigKeyMissing) {
		t.Fatalf("initRunDoltConfigGet error = %v, want probe error not missing-key sentinel", err)
	}
	if !strings.Contains(err.Error(), "unreadable global config") {
		t.Fatalf("initRunDoltConfigGet error = %v, want stderr detail", err)
	}
}

func TestInitRunDoltConfigGetTreatsSilentEmptyExitAsMissingKey(t *testing.T) {
	binDir := t.TempDir()
	doltPath := filepath.Join(binDir, "dolt")
	if err := os.WriteFile(doltPath, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	value, err := initRunDoltConfigGet(context.Background(), "user.name")
	if value != "" {
		t.Fatalf("value = %q, want empty", value)
	}
	if !errors.Is(err, errDoltConfigKeyMissing) {
		t.Fatalf("initRunDoltConfigGet error = %v, want missing-key sentinel", err)
	}
}

func TestFinalizeInitCanonicalizesBdStoreBeforeProviderReadinessBlockWithoutSkip(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	configureIsolatedRuntimeEnv(t)
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{
		"user.name":  "gc-test",
		"user.email": "gc-test@test.local",
	})

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		entry, owned, err := providerScopeOwnership(cityPath, cityPath)
		if err != nil || !owned || entry.State != providerScopeInitializing {
			t.Fatalf("pending provider ownership before readiness block = (%+v, %t, %v)", entry, owned, err)
		}
		for _, name := range []string{"metadata.json", "config.yaml"} {
			if _, err := os.Stat(filepath.Join(cityPath, ".beads", name)); !os.IsNotExist(err) {
				t.Fatalf("provider-owned preflight seeded legacy %s: %v", name, err)
			}
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init"})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	entry, owned, err := providerScopeOwnership(cityPath, cityPath)
	if err != nil || !owned || entry.State != providerScopeInitializing {
		t.Fatalf("pending provider ownership after readiness block = (%+v, %t, %v)", entry, owned, err)
	}
	for _, name := range []string{"metadata.json", "config.yaml"} {
		if _, err := os.Stat(filepath.Join(cityPath, ".beads", name)); !os.IsNotExist(err) {
			t.Fatalf("provider-owned readiness block seeded legacy %s: %v", name, err)
		}
	}
}

func TestFinalizeInitDoesNotRunBdProviderBeforeProviderReadinessBlock(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_DOLT", "")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{
		"user.name":  "gc-test",
		"user.email": "gc-test@test.local",
	})

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "", &initStdout, &initStderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	spyDir := t.TempDir()
	callLog := filepath.Join(spyDir, "gc-beads-bd.calls")
	spy := filepath.Join(spyDir, "gc-beads-bd")
	scriptBody := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\nexit 0\n", callLog)
	if err := os.WriteFile(spy, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", "")
	cityConfigPath := filepath.Join(cityPath, "city.toml")
	cityConfig, err := os.ReadFile(cityConfigPath)
	if err != nil {
		t.Fatalf("ReadFile(city.toml): %v", err)
	}
	cityConfig = append(cityConfig, []byte(fmt.Sprintf("\n[beads]\nprovider = %q\n", "exec:"+spy))...)
	if err := os.WriteFile(cityConfigPath, cityConfig, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}

	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, _ []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("finalizeInit should force a fresh readiness probe")
		}
		return map[string]api.ReadinessItem{
			"claude": {
				Name:        "claude",
				Kind:        api.ProbeKindProvider,
				DisplayName: "Claude Code",
				Status:      api.ProbeStatusNeedsAuth,
			},
		}, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })

	var stdout, stderr bytes.Buffer
	code = finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init"})
	if code != 1 {
		t.Fatalf("finalizeInit = %d, want 1", code)
	}
	if data, err := os.ReadFile(callLog); err == nil && strings.TrimSpace(string(data)) != "" {
		t.Fatalf("gc-beads-bd should not run before provider readiness passes, got:\n%s", data)
	}
}

func TestCmdInitResumePreservesPreparedExternalSelector(t *testing.T) {
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{"user.name": "test", "user.email": "test@example.com"})
	stubInitRemoteImports(t)
	disableBootstrapForTests(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "")

	newPendingCity := func(t *testing.T, intent providerScopeIntent) (string, string) {
		t.Helper()
		city := filepath.Join(t.TempDir(), "resume-city")
		var stdout, stderr bytes.Buffer
		if code := doInit(fsys.OSFS{}, city, wizardConfig{configName: "minimal", provider: "claude"}, "", &stdout, &stderr, false); code != 0 {
			t.Fatalf("doInit = %d: %s", code, stderr.String())
		}
		t.Setenv("GC_BEADS", "") // use the configured test provider for the resumed lifecycle
		logPath := filepath.Join(city, "provider.log")
		script := filepath.Join(city, "gc-beads-bd.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|%s|%s|%s|%s\\n' \"$1\" \"${GC_BEADS_TRANSPORT:-}\" \"${GC_BEADS_TARGET:-}\" \"${GC_DOLT_HOST:-}\" \"${GC_DOLT_PORT:-}\" >> \"$GC_TEST_PROVIDER_LOG\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"resume-city\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := persistProviderScopeOwnership(city, city, intent); err != nil {
			t.Fatal(err)
		}
		return city, logPath
	}

	t.Run("matching selector reaches provider", func(t *testing.T) {
		city, logPath := newPendingCity(t, providerScopeIntent{Transport: "direct", Target: "external"})
		t.Setenv("GC_TEST_PROVIDER_LOG", logPath)
		opts := hostedDoltInitOptions{Transport: "direct", Target: "external", Host: "db.retry.example", Port: "4406", Database: "bd_retry", ProjectID: "retry"}
		var stdout, stderr bytes.Buffer
		if code := cmdInitWithPreparedWizardInternal([]string{city}, wizardConfig{hostedDolt: opts}, true, "", &stdout, &stderr, true, false, false, true); code != 0 {
			t.Fatalf("resumed gc init = %d: %s", code, stderr.String())
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) < 2 || lines[0] != "init|direct|external|db.retry.example|4406" || lines[1] != "health|direct|external|db.retry.example|4406" {
			t.Fatalf("provider calls = %q", string(data))
		}
	})

	t.Run("absent selector retains pending intent", func(t *testing.T) {
		city, logPath := newPendingCity(t, providerScopeIntent{Transport: "direct", Target: "external"})
		t.Setenv("GC_TEST_PROVIDER_LOG", logPath)
		var stdout, stderr bytes.Buffer
		if code := cmdInitWithPreparedWizardInternal([]string{city}, wizardConfig{}, false, "", &stdout, &stderr, true, false, false, true); code != 1 || !strings.Contains(stderr.String(), "endpoint is unavailable") {
			t.Fatalf("selector-free resumed gc init = %d, stderr=%q", code, stderr.String())
		}
		entry, owned, err := providerScopeOwnership(city, city)
		if err != nil || !owned || entry.State != providerScopeInitializing || entry.Intent != (providerScopeIntent{Transport: "direct", Target: "external"}) {
			t.Fatalf("pending ownership after selector-free retry = (%+v, %t, %v)", entry, owned, err)
		}
		if _, err := os.Stat(logPath); !os.IsNotExist(err) {
			t.Fatalf("selector-free retry invoked provider: %v", err)
		}
	})

	t.Run("conflicting selector refuses before provider", func(t *testing.T) {
		city, logPath := newPendingCity(t, providerScopeIntent{Transport: "direct", Target: "external"})
		t.Setenv("GC_TEST_PROVIDER_LOG", logPath)
		opts := hostedDoltInitOptions{Transport: "proxied", Target: "external", Host: "db.retry.example", Port: "4406", Database: "bd_retry", ProjectID: "retry"}
		var stdout, stderr bytes.Buffer
		if code := cmdInitWithPreparedWizardInternal([]string{city}, wizardConfig{hostedDolt: opts}, true, "", &stdout, &stderr, true, false, false, true); code != 1 || !strings.Contains(stderr.String(), "conflicting provider initialization intent") {
			t.Fatalf("conflicting resumed gc init = %d, stderr=%q", code, stderr.String())
		}
		if _, err := os.Stat(logPath); !os.IsNotExist(err) {
			t.Fatalf("conflicting selector invoked provider: %v", err)
		}
	})
}

// TestInstallInitRemoteImportsGascityTemplateNeedsNoNetwork is the ga-73eoo
// regression test. A real install of the default (gascity) template's remote
// imports — core, the gascity pack and its gascity/roles default rig import —
// is served entirely from the binary's embedded packs. git is replaced by a
// stub that fails every invocation, so the clone gascity/roles used to take
// fails this test instead of reaching github.com.
func TestInstallInitRemoteImportsGascityTemplateNeedsNoNetwork(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	stubInitDependencyChecks(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var initStdout, initStderr bytes.Buffer
	if code := doInit(fsys.OSFS{}, cityPath, defaultWizardConfig(), "", &initStdout, &initStderr, false); code != 0 {
		t.Fatalf("doInit = %d, want 0: %s", code, initStderr.String())
	}

	binDir := t.TempDir()
	stub := "#!/bin/sh\necho \"git $*: the default template must install without git\" >&2\nexit 97\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := installInitRemoteImports(cityPath); err != nil {
		t.Fatalf("installInitRemoteImports: %v", err)
	}
	lock, err := packman.ReadLockfile(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("reading packs.lock: %v", err)
	}
	roles, ok := lock.Packs[config.PublicGascityRolesPackSource]
	if !ok {
		t.Fatalf("packs.lock = %v, want the gascity/roles default rig import", lock.Packs)
	}
	if want := strings.TrimPrefix(config.PublicGascityPackVersion, "sha:"); roles.Commit != want {
		t.Fatalf("roles locked at %q, want the gascity pin %q", roles.Commit, want)
	}
	cachePath, err := packman.RepoCachePath(config.PublicGascityRolesPackSource, roles.Commit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cachePath, "gascity", "roles", "pack.toml")); err != nil {
		t.Fatalf("roles pack not materialized from embedded content: %v", err)
	}
}
