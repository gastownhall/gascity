package dashboardbff

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestCleanEnvPath pins the subprocess PATH default (#7979): with ADMIN_PATH
// unset, the child gets the searchpath order the installed supervisor service
// PATH also uses. The user's own ~/.local/bin and ~/bin lead, the fixed system
// base follows, and the platform package-manager dirs come after it, so a
// Homebrew-installed dolt is found but never displaces a system binary of the
// same name. The goos argument covers every platform on any host.
func TestCleanEnvPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		goos string
		// noHome passes an empty home, as when HOME is unset.
		noHome bool
		// goBin creates $HOME/go/bin before building the PATH.
		goBin bool
		check func(t *testing.T, home string, dirs []string)
	}{
		{
			name: "darwin adds Homebrew after the system base",
			goos: "darwin",
			check: func(t *testing.T, home string, dirs []string) {
				requireOrder(t, dirs,
					filepath.Join(home, ".local", "bin"),
					filepath.Join(home, "bin"),
					"/usr/local/bin",
					"/usr/bin",
					"/bin",
					"/opt/homebrew/bin",
				)
				requireContains(t, dirs, "/opt/homebrew/sbin")
			},
		},
		{
			name: "linux adds linuxbrew and snap, not Homebrew",
			goos: "linux",
			check: func(t *testing.T, home string, dirs []string) {
				requireOrder(t, dirs,
					filepath.Join(home, ".local", "bin"),
					filepath.Join(home, "bin"),
					"/usr/local/bin",
					"/usr/bin",
					"/bin",
					"/home/linuxbrew/.linuxbrew/bin",
				)
				requireContains(t, dirs, "/snap/bin")
				if slices.Contains(dirs, "/opt/homebrew/bin") {
					t.Errorf("linux PATH %v contains /opt/homebrew/bin", dirs)
				}
			},
		},
		{
			name:   "unset home adds no home-derived dirs",
			goos:   "darwin",
			noHome: true,
			check: func(t *testing.T, _ string, dirs []string) {
				if got := strings.Join(dirs[:3], ":"); got != cleanEnvBasePath {
					t.Errorf("PATH begins %q, want %q", got, cleanEnvBasePath)
				}
				for _, dir := range dirs {
					if !filepath.IsAbs(dir) {
						t.Errorf("PATH %v contains %q; want only absolute dirs", dirs, dir)
					}
				}
				requireContains(t, dirs, "/opt/homebrew/bin")
			},
		},
		{
			name:  "existing user-managed dir follows the system base",
			goos:  "linux",
			goBin: true,
			check: func(t *testing.T, home string, dirs []string) {
				requireOrder(t, dirs, "/bin", filepath.Join(home, "go", "bin"))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if tt.goBin {
				if err := os.MkdirAll(filepath.Join(home, "go", "bin"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			arg := home
			if tt.noHome {
				arg = ""
			}
			path := cleanEnvPath("", arg, tt.goos)
			tt.check(t, home, filepath.SplitList(path))
		})
	}
}

// requireContains fails unless dirs holds want.
func requireContains(t *testing.T, dirs []string, want string) {
	t.Helper()
	if !slices.Contains(dirs, want) {
		t.Errorf("PATH %v does not contain %q", dirs, want)
	}
}

// requireOrder fails unless every entry of want is in dirs, in that relative
// order.
func requireOrder(t *testing.T, dirs []string, want ...string) {
	t.Helper()
	prev := -1
	for _, w := range want {
		i := slices.Index(dirs, w)
		if i < 0 {
			t.Errorf("PATH %v does not contain %q", dirs, w)
			return
		}
		if i <= prev {
			t.Errorf("PATH %v has %q out of order; want relative order %v", dirs, w, want)
			return
		}
		prev = i
	}
}

// TestCleanEnvPathAdminOverrideIsVerbatim pins the ADMIN_PATH contract: an
// operator override is the whole PATH, with nothing added, on every platform.
func TestCleanEnvPathAdminOverrideIsVerbatim(t *testing.T) {
	const admin = "/x/bin:/y/bin"
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "go", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, goos := range []string{"darwin", "linux"} {
		if got := cleanEnvPath(admin, home, goos); got != admin {
			t.Errorf("cleanEnvPath(%q, home, %q) = %q, want %q", admin, goos, got, admin)
		}
	}
	t.Setenv("ADMIN_PATH", admin)
	t.Setenv("HOME", home)
	if got := envValue(cleanEnv(), "PATH"); got != admin {
		t.Errorf("cleanEnv() PATH = %q, want %q", got, admin)
	}
}

// envValue returns the value of key in an os/exec style environment list.
func envValue(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// TestCleanEnvUnsetHomeSearchesNoTmpDirs pins the unset-HOME contract: the
// child's HOME falls back to /tmp, but its PATH is built from the raw, empty
// HOME, so no dir under /tmp (which any local user can create) is searched.
func TestCleanEnvUnsetHomeSearchesNoTmpDirs(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("ADMIN_PATH", "")
	env := cleanEnv()
	if got := envValue(env, "HOME"); got != "/tmp" {
		t.Errorf("cleanEnv() HOME = %q, want /tmp", got)
	}
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		if dir == "/tmp" || strings.HasPrefix(dir, "/tmp/") {
			t.Errorf("cleanEnv() PATH contains %q; the /tmp HOME fallback must not add search dirs", dir)
		}
	}
}

// TestExecBdPingChildGetsDeterministicSearchPath pins #7979 end to end: the bd
// child receives the searchpath default (existing user-managed dirs and the
// host's package-manager dir, where Homebrew's dolt lives), not the
// supervisor's own PATH.
func TestExecBdPingChildGetsDeterministicSearchPath(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	goBin := filepath.Join(home, "go", "bin")
	if err := os.MkdirAll(goBin, 0o755); err != nil {
		t.Fatal(err)
	}
	beadsPath := filepath.Join(root, ".beads")
	if err := os.Mkdir(beadsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	pathFile := filepath.Join(root, "child-path")
	script := "#!/bin/sh\nprintf '%s' \"$PATH\" > \"" + pathFile + "\"\nprintf '%s' '{\"status\":\"ok\"}'\n"
	if err := os.WriteFile(filepath.Join(bin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("ADMIN_PATH", "")
	// exec.Command resolves bd on the parent PATH; the child must not see it.
	t.Setenv("PATH", bin)

	res, err := newExecRunner().execBdPing(context.Background(), beadsPath)
	if err != nil {
		t.Fatalf("execBdPing() error = %v", err)
	}
	if res.exitCode != 0 {
		t.Fatalf("execBdPing() exit = %d stdout=%q stderr=%q", res.exitCode, res.stdout, res.stderr)
	}
	recorded, err := os.ReadFile(pathFile)
	if err != nil {
		t.Fatal(err)
	}
	dirs := filepath.SplitList(string(recorded))
	requireContains(t, dirs, goBin)
	if pm := map[string]string{
		"darwin": "/opt/homebrew/bin",
		"linux":  "/home/linuxbrew/.linuxbrew/bin",
	}[runtime.GOOS]; pm != "" {
		requireContains(t, dirs, pm)
	}
	if slices.Contains(dirs, bin) {
		t.Errorf("child PATH %v inherits the supervisor PATH entry %q", dirs, bin)
	}
}

// The dashboard's bd probes (bd ping on every rig) run under the operator's real
// HOME, so their clean env pins bd's personal-remote opt-out: bd never sends the
// user's saved login for a Beads Cloud rig's URL instead of the city's
// credential ladder.
func TestCleanEnvPinsBdPersonalRemotesOff(t *testing.T) {
	t.Setenv("BD_NO_PERSONAL_REMOTES", "0")
	var values []string
	for _, kv := range cleanEnv() {
		if v, ok := strings.CutPrefix(kv, "BD_NO_PERSONAL_REMOTES="); ok {
			values = append(values, v)
		}
	}
	if len(values) != 1 || values[0] != "1" {
		t.Fatalf("cleanEnv() BD_NO_PERSONAL_REMOTES = %q, want exactly one entry set to 1", values)
	}
}
