package supervisor

import (
	"errors"
	"os"
	osuser "os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/loopbackport"
)

func TestLoadConfigMissing(t *testing.T) {
	cfg, err := LoadConfig("/nonexistent/supervisor.toml")
	if err != nil {
		t.Fatal(err)
	}
	// Defaults should apply.
	if cfg.Supervisor.PortOrDefault() != 8372 {
		t.Errorf("expected default port 8372, got %d", cfg.Supervisor.PortOrDefault())
	}
	if cfg.Supervisor.BindOrDefault() != "127.0.0.1" {
		t.Errorf("expected default bind 127.0.0.1, got %s", cfg.Supervisor.BindOrDefault())
	}
	if cfg.Supervisor.PatrolIntervalDuration() != 10*time.Second {
		t.Errorf("expected default patrol 10s, got %v", cfg.Supervisor.PatrolIntervalDuration())
	}
}

func TestLoadConfigSeedsIsolatedGCHomeConfig(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	path := ConfigPath()
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Supervisor.Port <= 0 {
		t.Fatalf("expected seeded supervisor port, got %d", cfg.Supervisor.Port)
	}
	if cfg.Supervisor.Port == 8372 {
		t.Fatalf("expected isolated GC_HOME to avoid global default port 8372")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "port = ") {
		t.Fatalf("seeded config missing port stanza:\n%s", string(data))
	}

	reloaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Supervisor.Port != cfg.Supervisor.Port {
		t.Fatalf("reloaded supervisor port = %d, want %d", reloaded.Supervisor.Port, cfg.Supervisor.Port)
	}
}

func TestShouldSeedIsolatedSupervisorConfigFalseForCanonicalDefaultUnderSymlinkedHome(t *testing.T) {
	setProgramName(t, "gc")

	root := t.TempDir()
	realHome := filepath.Join(root, "real-home")
	if err := os.MkdirAll(realHome, 0o755); err != nil {
		t.Fatal(err)
	}
	linkHome := filepath.Join(root, "home-link")
	if err := os.Symlink(realHome, linkHome); err != nil {
		t.Skip("symlinks not supported")
	}

	t.Setenv("HOME", linkHome)
	t.Setenv("GC_HOME", filepath.Join(realHome, ".gc"))
	t.Setenv("GC_ISOLATED", "")
	if shouldSeedIsolatedSupervisorConfig(ConfigPath()) {
		t.Fatal("shouldSeedIsolatedSupervisorConfig() = true, want false for canonical default GC_HOME under symlinked HOME")
	}
}

func TestShouldSeedIsolatedSupervisorConfigFalseForNonTestBinaryWithoutGCIsolated(t *testing.T) {
	setProgramName(t, "gc")

	t.Setenv("GC_ISOLATED", "")
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), ".gc"))

	if shouldSeedIsolatedSupervisorConfig(ConfigPath()) {
		t.Fatal("shouldSeedIsolatedSupervisorConfig() = true, want false for non-test binary without GC_ISOLATED=1")
	}
}

func TestShouldSeedIsolatedSupervisorConfigTrueForNonTestBinaryWithGCIsolated(t *testing.T) {
	setProgramName(t, "gc")

	t.Setenv("GC_ISOLATED", "1")
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), ".gc"))

	if !shouldSeedIsolatedSupervisorConfig(ConfigPath()) {
		t.Fatal("shouldSeedIsolatedSupervisorConfig() = false, want true for non-test binary with GC_ISOLATED=1")
	}
}

func setProgramName(t *testing.T, name string) {
	t.Helper()
	// Bazel test binaries are detected via TEST_SRCDIR rather than the
	// program name; clear it so non-test-binary simulations hold there too.
	t.Setenv("TEST_SRCDIR", "")
	oldArgs := os.Args
	os.Args = append([]string{name}, oldArgs[1:]...)
	t.Cleanup(func() {
		os.Args = oldArgs
	})
}

func TestLoadConfigExplicit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "supervisor.toml")
	if err := os.WriteFile(path, []byte(`
[supervisor]
port = 9090
bind = "0.0.0.0"
patrol_interval = "5s"
allowed_hosts = ["city-admin.local", "192.168.1.58"]

[publication]
provider = "hosted"
tenant_slug = "acme"
public_base_domain = "apps.example.com"

[publication.tenant_auth]
policy_ref = "platform-sso"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Supervisor.PortOrDefault() != 9090 {
		t.Errorf("expected port 9090, got %d", cfg.Supervisor.PortOrDefault())
	}
	if cfg.Supervisor.BindOrDefault() != "0.0.0.0" {
		t.Errorf("expected bind 0.0.0.0, got %s", cfg.Supervisor.BindOrDefault())
	}
	if cfg.Supervisor.PatrolIntervalDuration() != 5*time.Second {
		t.Errorf("expected patrol 5s, got %v", cfg.Supervisor.PatrolIntervalDuration())
	}
	if got := cfg.Supervisor.AllowedHosts; len(got) != 2 || got[0] != "city-admin.local" || got[1] != "192.168.1.58" {
		t.Errorf("Supervisor.AllowedHosts = %#v, want city-admin.local and 192.168.1.58", got)
	}
	if cfg.Publication.ProviderOrDefault() != "hosted" {
		t.Errorf("Publication.ProviderOrDefault() = %q, want hosted", cfg.Publication.ProviderOrDefault())
	}
	if cfg.Publication.TenantSlugOrDefault() != "acme" {
		t.Errorf("Publication.TenantSlugOrDefault() = %q, want acme", cfg.Publication.TenantSlugOrDefault())
	}
	if cfg.Publication.BaseDomainForVisibility("public") != "apps.example.com" {
		t.Errorf("Publication.BaseDomainForVisibility(public) = %q, want apps.example.com", cfg.Publication.BaseDomainForVisibility("public"))
	}
	if cfg.Publication.TenantAuth.PolicyRef != "platform-sso" {
		t.Errorf("Publication.TenantAuth.PolicyRef = %q, want platform-sso", cfg.Publication.TenantAuth.PolicyRef)
	}
}

func TestLoadConfigEventExportCities(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		wantNil  bool
		want     []string
	}{
		{
			name: "omitted preserves all-city default",
			contents: `
[events.export]
endpoint = "https://example.invalid/ingest"
`,
			wantNil: true,
		},
		{
			name: "explicit empty is retained",
			contents: `
[events.export]
endpoint = "https://example.invalid/ingest"
cities = []
`,
			want: []string{},
		},
		{
			name: "configured names retain exact spelling and order",
			contents: `
[events.export]
endpoint = "https://example.invalid/ingest"
cities = ["north", " south "]
`,
			want: []string{"north", " south "},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "supervisor.toml")
			if err := os.WriteFile(path, []byte(tt.contents), 0o644); err != nil {
				t.Fatal(err)
			}

			cfg, err := LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if (cfg.Events.Export.Cities == nil) != tt.wantNil {
				t.Fatalf("Cities nil = %t, want %t", cfg.Events.Export.Cities == nil, tt.wantNil)
			}
			if got := cfg.Events.Export.Cities; !slices.Equal(got, tt.want) {
				t.Fatalf("Cities = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestDefaultHomeWithEnv(t *testing.T) {
	t.Setenv("GC_HOME", "/custom/gc")
	if got := DefaultHome(); got != "/custom/gc" {
		t.Errorf("expected /custom/gc, got %s", got)
	}
}

func TestDefaultHomeCanonicalizesSymlinkOverride(t *testing.T) {
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(homeDir, "canonical-gc")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkHome := filepath.Join(homeDir, "gc-link")
	if err := os.Symlink(canonicalHome, symlinkHome); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_HOME", symlinkHome)
	if got := DefaultHome(); got != canonicalHome {
		t.Fatalf("DefaultHome() = %q, want canonical %q", got, canonicalHome)
	}
}

func TestDefaultHomeCanonicalizesRelativeOverride(t *testing.T) {
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(homeDir, "relative-gc")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(homeDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	})
	t.Setenv("GC_HOME", "relative-gc")
	if got := DefaultHome(); got != canonicalHome {
		t.Fatalf("DefaultHome() = %q, want canonical %q", got, canonicalHome)
	}
}

func TestRuntimeDirWithXDG(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if got := RuntimeDir(); got != "/run/user/1000/gc" {
		t.Errorf("expected /run/user/1000/gc, got %s", got)
	}
}

func TestRuntimeDirUsesIsolatedGCHomeWhenOverrideDiffersFromDefault(t *testing.T) {
	homeDir := runtimeAccountHome(t)
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	for _, home := range []string{homeDir, t.TempDir()} {
		t.Setenv("HOME", home)
		if !UsesIsolatedGCHomeOverride() {
			t.Error("explicit nondefault GC_HOME must remain isolated across HOME changes")
		}
		if got := RuntimeDir(); got != gcHome {
			t.Errorf("RuntimeDir() = %q, want isolated GC_HOME %q", got, gcHome)
		}
	}
}

func TestRuntimeDirUsesXDGWhenGCHomeMatchesDefaultHome(t *testing.T) {
	homeDir := runtimeAccountHome(t)
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if got := RuntimeDir(); got != "/run/user/1000/gc" {
		t.Fatalf("RuntimeDir() = %q, want /run/user/1000/gc", got)
	}
}

func TestRuntimeDirStableAcrossLauncherHOMEOverride(t *testing.T) {
	accountHome := runtimeAccountHome(t)
	xdg := t.TempDir()
	launcherHome := t.TempDir()
	t.Setenv("GC_HOME", filepath.Join(accountHome, ".gc"))
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	for _, tc := range []struct{ name, home string }{
		{"supervisor", accountHome},
		{"launcher", launcherHome},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", tc.home)
			if UsesIsolatedGCHomeOverride() {
				t.Error("account-default GC_HOME must not become isolated when HOME changes")
			}
			if got, want := RuntimeDir(), filepath.Join(xdg, "gc"); got != want {
				t.Errorf("RuntimeDir() = %q, want shared runtime directory %q", got, want)
			}
		})
	}
}

func runtimeAccountHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	stubAccountHomeLookup(t, home, nil)
	return home
}

func stubAccountHomeLookup(t *testing.T, home string, err error) {
	t.Helper()
	old := accountHomeLookup
	t.Cleanup(func() { accountHomeLookup = old })
	accountHomeLookup = func() (string, error) { return home, err }
}

func TestAccountHomeForTestRestoresPreviousAccount(t *testing.T) {
	previous, temporary := runtimeAccountHome(t), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	restore := SetAccountHomeForTest(temporary)
	t.Cleanup(restore)
	t.Setenv("GC_HOME", filepath.Join(temporary, ".gc"))
	if UsesIsolatedGCHomeOverride() {
		t.Error("test account override must classify its default GC_HOME as shared")
	}
	restore()
	t.Setenv("GC_HOME", filepath.Join(previous, ".gc"))
	if UsesIsolatedGCHomeOverride() {
		t.Error("restoring the account must restore its default GC_HOME classification")
	}
}

func TestAccountHomeLookupMatchesProcessAccount(t *testing.T) {
	account, err := osuser.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(account.HomeDir) == "" {
		t.Skipf("supplementary account lookup smoke: account unavailable: %v", err)
	}
	if accountHomeLookup == nil {
		t.Error("production account lookup must be initialized")
		return
	}
	if home, err := accountHomeLookup(); err != nil || home != account.HomeDir {
		t.Errorf("production lookup = (%q, %v), want (%q, nil)", home, err, account.HomeDir)
	}
}

func TestUsesIsolatedGCHomeOverrideTrueForThrowawayHomeDefault(t *testing.T) {
	runtimeAccountHome(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	if !UsesIsolatedGCHomeOverride() {
		t.Error("throwaway HOME must not make its GC_HOME the account default")
	}
}

func TestUsesIsolatedGCHomeOverrideWhenAccountLookupUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name, home string
		err        error
	}{
		{"error", t.TempDir(), errors.New("account unavailable")},
		{"blank", "", nil},
		{"whitespace", " \t", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubAccountHomeLookup(t, tc.home, tc.err)
			home, xdg := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_RUNTIME_DIR", xdg)
			for _, isolated := range []bool{false, true} {
				name, gcHome, want := "legacy_default", filepath.Join(home, ".gc"), filepath.Join(xdg, "gc")
				if isolated {
					name, gcHome = "explicit_isolated", t.TempDir()
					want = gcHome
				}
				t.Run(name, func(t *testing.T) {
					t.Setenv("GC_HOME", gcHome)
					if got := UsesIsolatedGCHomeOverride(); got != isolated {
						t.Errorf("UsesIsolatedGCHomeOverride() = %v, want %v", got, isolated)
					}
					if got := RuntimeDir(); got != want {
						t.Errorf("RuntimeDir() = %q, want %q", got, want)
					}
				})
			}
		})
	}
}

func TestUsesIsolatedGCHomeOverride(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), "isolated-home"))
	if !UsesIsolatedGCHomeOverride() {
		t.Fatal("UsesIsolatedGCHomeOverride() = false, want true")
	}
}

func TestUsesIsolatedGCHomeOverrideFalseForDefaultHome(t *testing.T) {
	homeDir := runtimeAccountHome(t)
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	if UsesIsolatedGCHomeOverride() {
		t.Fatal("UsesIsolatedGCHomeOverride() = true, want false")
	}
}

func TestUsesIsolatedGCHomeOverrideFalseForEmptyOverride(t *testing.T) {
	t.Setenv("GC_HOME", "")
	if UsesIsolatedGCHomeOverride() {
		t.Fatal("UsesIsolatedGCHomeOverride() = true, want false without an override")
	}
}

func TestUsesIsolatedGCHomeOverrideFalseForSymlinkedDefaultHome(t *testing.T) {
	homeDir := runtimeAccountHome(t)
	symlinkHome := filepath.Join(t.TempDir(), "account-home-link")
	if err := os.Symlink(homeDir, symlinkHome); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(symlinkHome, ".gc"))
	if UsesIsolatedGCHomeOverride() {
		t.Fatal("UsesIsolatedGCHomeOverride() = true, want false for symlinked default home")
	}
}

func TestUsesIsolatedGCHomeOverrideFalseForRelativeDefaultHome(t *testing.T) {
	homeDir := runtimeAccountHome(t)
	workingDir := t.TempDir()
	relativeHome, err := filepath.Rel(workingDir, filepath.Join(homeDir, ".gc"))
	if err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workingDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	})
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", relativeHome)
	if UsesIsolatedGCHomeOverride() {
		t.Fatal("UsesIsolatedGCHomeOverride() = true, want false for relative default home")
	}
}

func TestRuntimeDirFallback(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("GC_HOME", t.TempDir())
	got := RuntimeDir()
	expected := DefaultHome()
	if got != expected {
		t.Errorf("expected %s, got %s", expected, got)
	}
}

func TestPublicationsPath(t *testing.T) {
	t.Setenv("GC_HOME", "/custom/gc")
	if got := PublicationsPath("/tmp/demo-city"); got != "/tmp/demo-city/.gc/supervisor/publications.json" {
		t.Errorf("PublicationsPath(city) = %q, want /tmp/demo-city/.gc/supervisor/publications.json", got)
	}
	if got := PublicationsPath(""); got != "/custom/gc/supervisor/publications.json" {
		t.Errorf("PublicationsPath(\"\") = %q, want /custom/gc/supervisor/publications.json", got)
	}
}

func TestDefaultHomePanicsWithoutGCHome(t *testing.T) {
	// Verify the test guard fires when GC_HOME is unset in a test binary.
	t.Setenv("GC_HOME", "")
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic when GC_HOME is unset in test binary")
		}
		msg, ok := r.(string)
		if !ok || !strings.Contains(msg, "GC_HOME must be set during tests") {
			t.Fatalf("unexpected panic message: %v", r)
		}
	}()
	DefaultHome()
}

func TestRegistryRegisterPanicsOnHostPath(t *testing.T) {
	// Verify the registry guard fires when path points to real ~/.gc.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("cannot determine home dir")
	}
	hostRegistry := filepath.Join(home, ".gc", "cities.toml")
	reg := NewRegistry(hostRegistry)
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic when writing to host registry in test")
		}
		msg, ok := r.(string)
		if !ok || !strings.Contains(msg, "refusing to write to host registry") {
			t.Fatalf("unexpected panic message: %v", r)
		}
	}()
	_ = reg.Register(t.TempDir(), "test-city")
}

// The seeded port is outside the kernel's ephemeral range, so no bind(":0")
// or outgoing connect in the network namespace is handed it, and on Linux,
// where ports are leased, two isolated homes seeded at once get different
// ports. A listen-then-close reservation on ":0" let concurrent isolated
// supervisors seed the same port and the loser exit on "address already in
// use" (ga-96smfk.87).
func TestLoadConfigSeedsAPortOutsideTheEphemeralRange(t *testing.T) {
	lo, hi := loopbackport.EphemeralPortRange()
	if lo <= 10000 && hi == 65535 {
		t.Skipf("the kernel's ephemeral range [%d, %d] covers every port from 10000 up, where loopbackport.Reserve draws", lo, hi)
	}
	seen := map[int]bool{}
	for i := 0; i < 20; i++ {
		t.Setenv("GC_HOME", t.TempDir())
		cfg, err := LoadConfig(ConfigPath())
		if err != nil {
			t.Fatal(err)
		}
		port := cfg.Supervisor.Port
		if port >= lo && port <= hi {
			t.Fatalf("seeded port %d is in the kernel's ephemeral range [%d, %d]", port, lo, hi)
		}
		// Ports are leased only on Linux (loopbackport), so elsewhere two homes
		// seeded in one process can be handed the same port.
		if runtime.GOOS == "linux" && seen[port] {
			t.Fatalf("seeded port %d twice", port)
		}
		seen[port] = true
	}
}
