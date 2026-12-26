package doltauth

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/contract"
)

func TestAuthScopeRoot(t *testing.T) {
	tests := []struct {
		name      string
		cityRoot  string
		scopeRoot string
		target    contract.DoltConnectionTarget
		want      string
	}{
		{name: "city scope", cityRoot: "/city", scopeRoot: "/city", target: contract.DoltConnectionTarget{}, want: "/city"},
		{name: "explicit rig", cityRoot: "/city", scopeRoot: "/city/rig", target: contract.DoltConnectionTarget{EndpointOrigin: contract.EndpointOriginExplicit}, want: "/city/rig"},
		{name: "inherited rig", cityRoot: "/city", scopeRoot: "/city/rig", target: contract.DoltConnectionTarget{EndpointOrigin: contract.EndpointOriginInheritedCity}, want: "/city"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := AuthScopeRoot(tt.cityRoot, tt.scopeRoot, tt.target); got != tt.want {
				t.Fatalf("AuthScopeRoot() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolvePrefersProcessOverrides(t *testing.T) {
	scopeRoot := t.TempDir()
	writeStorePassword(t, scopeRoot, "store-secret")
	credentialsPath := writeCredentialsFile(t, "db.example.com", 3307, "credentials-secret")
	t.Setenv("GC_DOLT_USER", "override-user")
	t.Setenv("GC_DOLT_PASSWORD", "override-secret")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", credentialsPath)

	resolved := Resolve(scopeRoot, "fallback-user", "db.example.com", 3307)
	if resolved.User != "override-user" {
		t.Fatalf("User = %q, want override-user", resolved.User)
	}
	if resolved.Password != "override-secret" {
		t.Fatalf("Password = %q, want override-secret", resolved.Password)
	}
	if resolved.CredentialsFileOverride != credentialsPath {
		t.Fatalf("CredentialsFileOverride = %q, want %q", resolved.CredentialsFileOverride, credentialsPath)
	}
}

func TestResolveUsesStoreLocalPasswordBeforeCredentialsFile(t *testing.T) {
	scopeRoot := t.TempDir()
	writeStorePassword(t, scopeRoot, "store-secret")
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", writeCredentialsFile(t, "db.example.com", 3307, "credentials-secret"))

	resolved := Resolve(scopeRoot, "fallback-user", "db.example.com", 3307)
	if resolved.User != "fallback-user" {
		t.Fatalf("User = %q, want fallback-user", resolved.User)
	}
	if resolved.Password != "store-secret" {
		t.Fatalf("Password = %q, want store-secret", resolved.Password)
	}
}

func TestResolveUsesCredentialsFileFallback(t *testing.T) {
	scopeRoot := t.TempDir()
	credentialsPath := writeCredentialsFile(t, "db.example.com", 3307, "credentials-secret")
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", credentialsPath)

	resolved := Resolve(scopeRoot, "fallback-user", "db.example.com", 3307)
	if resolved.Password != "credentials-secret" {
		t.Fatalf("Password = %q, want credentials-secret", resolved.Password)
	}
}

func TestResolveReturnsNoCredentialsPasswordWithoutHostOrPort(t *testing.T) {
	scopeRoot := t.TempDir()
	credentialsPath := writeCredentialsFile(t, "db.example.com", 3307, "credentials-secret")
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", credentialsPath)

	resolved := Resolve(scopeRoot, "fallback-user", "", 0)
	if resolved.Password != "" {
		t.Fatalf("Password = %q, want empty without host/port", resolved.Password)
	}
}

func TestResolveFromEnvDefaultsLoopbackHostWhenOnlyPortIsPresent(t *testing.T) {
	scopeRoot := t.TempDir()
	credentialsPath := writeCredentialsFile(t, "127.0.0.1", 3307, "loopback-secret")
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", credentialsPath)

	resolved := ResolveFromEnv(scopeRoot, "fallback-user", map[string]string{"GC_DOLT_PORT": "3307"})
	if resolved.Password != "loopback-secret" {
		t.Fatalf("Password = %q, want loopback-secret", resolved.Password)
	}
}

func TestResolveFromEnvUsesAmbientBeadsDoltPassword(t *testing.T) {
	scopeRoot := t.TempDir()
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "operator-secret")
	t.Setenv("BEADS_CREDENTIALS_FILE", "")

	resolved := ResolveFromEnv(scopeRoot, "fallback-user", map[string]string{})
	if resolved.Password != "operator-secret" {
		t.Fatalf("Password = %q, want operator-secret", resolved.Password)
	}
}

func TestResolveScopedFromEnvIgnoresAmbientBeadsDoltPassword(t *testing.T) {
	scopeRoot := t.TempDir()
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "operator-secret")
	t.Setenv("BEADS_CREDENTIALS_FILE", "")

	resolved := ResolveScopedFromEnv(scopeRoot, "fallback-user", map[string]string{}, os.Getenv)
	if resolved.Password != "" {
		t.Fatalf("Password = %q, want empty without scoped secret", resolved.Password)
	}
}

// TestResolveScopedFromEnvReadsAmbientCredentialsFileThroughCaller pins that the
// scoped resolver takes its ambient BEADS_CREDENTIALS_FILE fallback from the
// caller's reader rather than os.Getenv: gc builds scope envs while a native
// open may hold another scope's credentials file in the process env, and passes
// a reader that sees the restored ambient value instead.
func TestResolveScopedFromEnvReadsAmbientCredentialsFileThroughCaller(t *testing.T) {
	scopeRoot := t.TempDir()
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", writeCredentialsFile(t, "127.0.0.1", 3307, "other-scope-secret"))
	ambientPath := writeCredentialsFile(t, "127.0.0.1", 3307, "operator-secret")

	resolved := ResolveScopedFromEnv(scopeRoot, "fallback-user", map[string]string{"GC_DOLT_PORT": "3307"}, func(key string) string {
		if key == "BEADS_CREDENTIALS_FILE" {
			return ambientPath
		}
		return ""
	})
	if resolved.CredentialsFileOverride != ambientPath {
		t.Fatalf("CredentialsFileOverride = %q, want the caller's ambient %q", resolved.CredentialsFileOverride, ambientPath)
	}
	if resolved.Password != "operator-secret" {
		t.Fatalf("Password = %q, want operator-secret from the caller's ambient credentials file", resolved.Password)
	}
}

func TestResolveFromEnvUsesProjectedBeadsDoltPassword(t *testing.T) {
	scopeRoot := t.TempDir()
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", "")

	resolved := ResolveFromEnv(scopeRoot, "fallback-user", map[string]string{
		"BEADS_DOLT_PASSWORD": "projected-secret",
	})
	if resolved.Password != "projected-secret" {
		t.Fatalf("Password = %q, want projected-secret", resolved.Password)
	}
}

func TestResolveFromEnvPrefersStoreLocalPasswordOverProjectedPassword(t *testing.T) {
	scopeRoot := t.TempDir()
	writeStorePassword(t, scopeRoot, "rig-secret")
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", "")

	resolved := ResolveFromEnv(scopeRoot, "fallback-user", map[string]string{
		"BEADS_DOLT_PASSWORD": "projected-city-secret",
	})
	if resolved.Password != "rig-secret" {
		t.Fatalf("Password = %q, want rig-secret", resolved.Password)
	}
}

func writeStorePassword(t *testing.T, scopeRoot, password string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scopeRoot, ".beads"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.beads): %v", err)
	}
	if err := os.WriteFile(filepath.Join(scopeRoot, ".beads", ".env"), []byte("BEADS_DOLT_PASSWORD="+password+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(.env): %v", err)
	}
}

//nolint:unparam // test helper keeps explicit host/port shape
func writeCredentialsFile(t *testing.T, host string, port int, password string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials")
	contents := "[" + host + ":" + strconv.Itoa(port) + "]\npassword=" + password + "\n"
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("WriteFile(credentials): %v", err)
	}
	return path
}

func TestResolveCredentialsFileMakesOverrideAbsolute(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	got := ResolveCredentialsFile(" " + filepath.Join("conf", "credentials") + " ")
	if !filepath.IsAbs(got) || filepath.Base(filepath.Dir(got)) != "conf" {
		t.Fatalf("ResolveCredentialsFile(relative) = %q, want it absolute under the cwd", got)
	}
	abs := filepath.Join(cwd, "explicit")
	if got := ResolveCredentialsFile(abs); got != abs {
		t.Fatalf("ResolveCredentialsFile(%q) = %q, want it unchanged", abs, got)
	}
}

func TestResolveCredentialsFileNamesDefaultOnlyWhenItExists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("default path resolves from APPDATA on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := ResolveCredentialsFile(""); got != "" {
		t.Fatalf("ResolveCredentialsFile(\"\") = %q with no default file, want empty", got)
	}
	path := filepath.Join(home, ".config", "beads", "credentials")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[h:1]\npassword = p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCredentialsFile(""); got != path {
		t.Fatalf("ResolveCredentialsFile(\"\") = %q, want the existing default %q", got, path)
	}
}

func TestAbsoluteHostScopedPath(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	abs := filepath.Join(cwd, "ca.pem")
	for _, tc := range []struct{ in, want string }{
		{in: "", want: ""},
		{in: "beads.example.test=" + abs, want: "beads.example.test=" + abs},
		{in: "beads.example.test:8443=ca.pem", want: "beads.example.test:8443=" + abs},
		{in: "ca.pem", want: "ca.pem"},
		{in: "=ca.pem", want: "=ca.pem"},
		{in: "beads.example.test=", want: "beads.example.test="},
	} {
		got := AbsoluteHostScopedPath(tc.in)
		if tc.in == "beads.example.test:8443=ca.pem" {
			if host, path, _ := strings.Cut(got, "="); host != "beads.example.test:8443" || !filepath.IsAbs(path) || filepath.Base(path) != "ca.pem" {
				t.Fatalf("AbsoluteHostScopedPath(%q) = %q, want the path made absolute", tc.in, got)
			}
			continue
		}
		if got != tc.want {
			t.Fatalf("AbsoluteHostScopedPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
