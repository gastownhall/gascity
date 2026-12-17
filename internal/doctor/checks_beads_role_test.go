package doctor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testGit is the one git subprocess construction site in this file; the
// resource census pins call sites per file, so every test goes through it.
func testGit(args ...string) ([]byte, error) {
	return exec.Command("git", args...).Output()
}

// setupFakeGitConfig returns a HOME override that points to an empty temp dir,
// so git config --global reads/writes go there without touching the real user
// config. The check also reads the repository config of its working directory,
// so inherited GIT_* overrides are cleared, a discovery ceiling is set, and
// callers pass a CityPath under t.TempDir() rather than the checkout.
func setupFakeGitConfig(t *testing.T) string {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	// Windows / macOS also respect GIT_CONFIG_GLOBAL:
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// t.TempDir does not stop git from discovering a parent repository when
	// TMPDIR sits inside one. Every fixture of the test shares this parent, so
	// a ceiling there keeps discovery inside the fixture.
	ceiling, err := filepath.EvalSymlinks(filepath.Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", ceiling)
	return home
}

func TestBeadsRoleCheck_NotSet(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	setupFakeGitConfig(t)

	c := &BeadsRoleCheck{}
	r := c.Run(&CheckContext{CityPath: t.TempDir()})
	if r.Status != StatusError {
		t.Fatalf("status = %v, want StatusError (beads.role unset)", r.Status)
	}
	if !strings.Contains(r.Message, "beads.role") {
		t.Errorf("message %q should mention beads.role", r.Message)
	}
	if r.FixHint == "" {
		t.Error("FixHint should be set when beads.role is missing")
	}
}

func TestBeadsRoleCheck_Set(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	home := setupFakeGitConfig(t)

	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte("[beads]\n\trole = maintainer\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := &BeadsRoleCheck{}
	r := c.Run(&CheckContext{CityPath: t.TempDir()})
	if r.Status != StatusOK {
		t.Fatalf("status = %v, want StatusOK (beads.role = maintainer)", r.Status)
	}
	if !strings.Contains(r.Message, "maintainer") {
		t.Errorf("message %q should include the role value", r.Message)
	}
}

func TestBeadsRoleCheck_CanFix(t *testing.T) {
	c := &BeadsRoleCheck{}
	if !c.CanFix() {
		t.Fatal("CanFix should return true")
	}
}

func TestBeadsRoleCheck_Fix_SetsRole(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	setupFakeGitConfig(t)

	c := &BeadsRoleCheck{}
	if err := c.Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
		t.Fatalf("Fix returned error: %v", err)
	}
	// After Fix, Run should pass.
	r := c.Run(&CheckContext{CityPath: t.TempDir()})
	if r.Status != StatusOK {
		t.Fatalf("after Fix: status = %v, want StatusOK", r.Status)
	}
	if !strings.Contains(r.Message, "maintainer") {
		t.Errorf("after Fix: message %q should contain 'maintainer'", r.Message)
	}
}

func TestBeadsRoleCheck_Fix_PreservesExistingRole(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	home := setupFakeGitConfig(t)

	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte("[beads]\n\trole = contributor\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := &BeadsRoleCheck{}
	if err := c.Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
		t.Fatalf("Fix returned error: %v", err)
	}
	// Should not have overwritten the existing "contributor" value.
	out, err := testGit("config", "--global", "beads.role")
	if err != nil {
		t.Fatalf("git config --global beads.role: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "contributor" {
		t.Errorf("beads.role = %q, want %q (Fix should preserve existing value)", got, "contributor")
	}
}

func TestBeadsRoleCheck_Fix_PreservesReadFailureContext(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	home := setupFakeGitConfig(t)
	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte("not valid\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := &BeadsRoleCheck{}
	err := c.Fix(&CheckContext{CityPath: t.TempDir()})
	if err == nil {
		t.Fatal("Fix error = nil, want read failure context")
	}
	if !strings.Contains(err.Error(), "bad config line 1") {
		t.Fatalf("Fix error = %q, want preserved git read failure", err)
	}
}

// writeIncludedRoleConfig writes a global gitconfig that only includes another
// file holding beads.role, the layout used by dotfiles repos that keep
// machine-local settings in ~/.gitconfig.local. It returns the global config
// path and its original contents.
func writeIncludedRoleConfig(t *testing.T, home string) (string, string) {
	t.Helper()
	local := filepath.Join(home, ".gitconfig.local")
	if err := os.WriteFile(local, []byte("[beads]\n\trole = maintainer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, ".gitconfig")
	body := "[include]\n\tpath = .gitconfig.local\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg, body
}

func TestBeadsRoleCheck_Set_ViaInclude(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	home := setupFakeGitConfig(t)
	writeIncludedRoleConfig(t, home)

	c := &BeadsRoleCheck{}
	r := c.Run(&CheckContext{CityPath: t.TempDir()})
	if r.Status != StatusOK {
		t.Fatalf("status = %v (%s), want StatusOK (beads.role set via include.path)", r.Status, r.Message)
	}
	if !strings.Contains(r.Message, "maintainer") {
		t.Errorf("message %q should include the role value", r.Message)
	}
}

func TestBeadsRoleCheck_Fix_SkipsRoleSetViaInclude(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	home := setupFakeGitConfig(t)
	cfg, want := writeIncludedRoleConfig(t, home)

	c := &BeadsRoleCheck{}
	if err := c.Fix(&CheckContext{CityPath: t.TempDir()}); err != nil {
		t.Fatalf("Fix returned error: %v", err)
	}
	got, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("global gitconfig changed by Fix:\n%s\nwant unchanged:\n%s", got, want)
	}
}

// makeFakeRepo creates a minimal git repository (no subprocess) at a fresh
// temp dir, optionally with one remote URL, and returns its symlink-resolved
// path so gitdir: conditions match.
func makeFakeRepo(t *testing.T, remoteURL string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitDir := filepath.Join(dir, ".git")
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(gitDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "[core]\n\trepositoryformatversion = 0\n"
	if remoteURL != "" {
		cfg += fmt.Sprintf("[remote \"origin\"]\n\turl = %s\n", remoteURL)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeConditionalRoleConfig writes a global gitconfig whose only content is an
// includeIf with the given condition pointing at a file that sets beads.role.
func writeConditionalRoleConfig(t *testing.T, home, condition, role string) (string, string) {
	t.Helper()
	local := filepath.Join(home, ".gitconfig.cond")
	if err := os.WriteFile(local, []byte("[beads]\n\trole = "+role+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, ".gitconfig")
	// The path is relative to the including file, so a TMPDIR containing '#'
	// or ';' cannot be read as a config comment.
	body := fmt.Sprintf("[includeIf %q]\n\tpath = %s\n", condition, filepath.Base(local))
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg, body
}

// requireGit2AtLeast skips the test unless git is 2.<minor> or newer.
func requireGit2AtLeast(t *testing.T, minor int) {
	t.Helper()
	// Isolate the probe too: a malformed ambient git config would otherwise
	// make --version fail and skip the test as "git not available".
	setupFakeGitConfig(t)
	out, err := testGit("--version")
	if err != nil {
		t.Skip("git not available")
	}
	var gotMajor, gotMinor int
	if _, err := fmt.Sscanf(string(out), "git version %d.%d", &gotMajor, &gotMinor); err != nil {
		t.Skipf("cannot parse git version %q", out)
	}
	if gotMajor < 2 || (gotMajor == 2 && gotMinor < minor) {
		t.Skipf("git %d.%d < 2.%d", gotMajor, gotMinor, minor)
	}
}

func TestBeadsRoleCheck_ConditionalInclude_UsesCityPath(t *testing.T) {
	requireGit2AtLeast(t, 13)
	home := setupFakeGitConfig(t)
	city := makeFakeRepo(t, "")
	other := makeFakeRepo(t, "")
	writeConditionalRoleConfig(t, home, "gitdir:"+filepath.ToSlash(city)+"/", "contributor")

	c := &BeadsRoleCheck{}
	// The test process cwd is outside the city; only CityPath can match.
	r := c.Run(&CheckContext{CityPath: city})
	if r.Status != StatusOK || !strings.Contains(r.Message, "contributor") {
		t.Fatalf("matching city: status = %v (%s), want StatusOK with contributor", r.Status, r.Message)
	}
	r = c.Run(&CheckContext{CityPath: other})
	if r.Status != StatusError {
		t.Fatalf("non-matching city: status = %v (%s), want StatusError", r.Status, r.Message)
	}
}

func TestBeadsRoleCheck_Fix_SkipsRoleSetViaConditionalInclude(t *testing.T) {
	requireGit2AtLeast(t, 36)
	cases := map[string]struct {
		remote    string
		condition func(city string) string
	}{
		"gitdir":        {"", func(city string) string { return "gitdir:" + filepath.ToSlash(city) + "/" }},
		"hasconfig_url": {"https://example.com/org/repo.git", func(string) string { return "hasconfig:remote.*.url:https://example.com/**" }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			home := setupFakeGitConfig(t)
			city := makeFakeRepo(t, tc.remote)
			cfg, want := writeConditionalRoleConfig(t, home, tc.condition(city), "contributor")

			c := &BeadsRoleCheck{}
			if r := c.Run(&CheckContext{CityPath: city}); r.Status != StatusOK {
				t.Fatalf("Run status = %v (%s), want StatusOK", r.Status, r.Message)
			}
			if err := c.Fix(&CheckContext{CityPath: city}); err != nil {
				t.Fatalf("Fix returned error: %v", err)
			}
			got, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("global gitconfig changed by Fix:\n%s\nwant unchanged:\n%s", got, want)
			}
		})
	}
}

// writeRepoConfig replaces the repository-local config of a makeFakeRepo repo.
func writeRepoConfig(t *testing.T, repo, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, ".git", "config"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A read failure that is not "key missing" must not be mistaken for a missing
// key: here the global value is valid but the city's local config is malformed,
// so a write would silently replace the user's role.
func TestBeadsRoleCheck_ReadFailureIsNotMissingKey(t *testing.T) {
	requireGit2AtLeast(t, 13)
	home := setupFakeGitConfig(t)
	global := "[beads]\n\trole = contributor\n"
	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	city := makeFakeRepo(t, "")
	writeRepoConfig(t, city, "not valid\n")

	c := &BeadsRoleCheck{}
	ctx := &CheckContext{CityPath: city}
	r := c.Run(ctx)
	if r.Status != StatusError || !strings.Contains(r.Message, "bad config") || strings.Contains(r.Message, "not set") {
		t.Errorf("Run = %v %q, want error carrying git's read failure", r.Status, r.Message)
	}
	err := c.Fix(ctx)
	if err == nil || !strings.Contains(err.Error(), "bad config") {
		t.Fatalf("Fix error = %v, want git's read failure", err)
	}
	if got := readFileString(t, cfg); got != global {
		t.Errorf("global gitconfig rewritten after read failure:\n%s", got)
	}
}

// A blank value in a higher-priority scope stays effective whatever global
// holds, so Fix must refuse, name where the blank is set, and leave global
// alone instead of reporting a success that Run then contradicts.
func TestBeadsRoleCheck_BlankHigherScopeValue(t *testing.T) {
	requireGit2AtLeast(t, 13)
	home := setupFakeGitConfig(t)
	global := "[beads]\n\trole = contributor\n"
	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	city := makeFakeRepo(t, "")
	writeRepoConfig(t, city, "[beads]\n\trole =\n")
	const repoCfg = ".git/config" // git prints the origin relative to the city

	c := &BeadsRoleCheck{}
	ctx := &CheckContext{CityPath: city}
	r := c.Run(ctx)
	if r.Status != StatusError || !strings.Contains(r.Message, "blank") || !strings.Contains(r.Message, repoCfg) {
		t.Errorf("Run = %v %q, want error naming blank value in %s", r.Status, r.Message, repoCfg)
	}
	err := c.Fix(ctx)
	if err == nil || !strings.Contains(err.Error(), repoCfg) {
		t.Fatalf("Fix error = %v, want error naming %s", err, repoCfg)
	}
	if got := readFileString(t, cfg); got != global {
		t.Errorf("global gitconfig rewritten despite blank higher-scope value:\n%s", got)
	}
}

// Fix has always repaired a blank beads.role in the global file itself, and
// still does; nothing else is written. The blank-in-global case is repaired
// and verified effective; a blank set in a higher-priority scope is not
// repaired by a global write, so global (valid here) stays untouched.
func TestBeadsRoleCheck_Fix_BlankInGlobalIsRepaired(t *testing.T) {
	requireGit2AtLeast(t, 13)
	home := setupFakeGitConfig(t)
	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte("[beads]\n\trole =\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &BeadsRoleCheck{}
	ctx := &CheckContext{CityPath: t.TempDir()}
	if err := c.Fix(ctx); err != nil {
		t.Fatalf("Fix returned error: %v", err)
	}
	if r := c.Run(ctx); r.Status != StatusOK || !strings.Contains(r.Message, "maintainer") {
		t.Fatalf("after Fix: Run = %v %q, want StatusOK with maintainer", r.Status, r.Message)
	}
}

func TestBeadsRoleCheck_Fix_BlankInGlobalAndHigherScopeStaysBlank(t *testing.T) {
	requireGit2AtLeast(t, 13)
	home := setupFakeGitConfig(t)
	cfg := filepath.Join(home, ".gitconfig")
	const global = "[beads]\n\trole =\n"
	if err := os.WriteFile(cfg, []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	city := makeFakeRepo(t, "")
	writeRepoConfig(t, city, "[beads]\n\trole =\n")

	err := (&BeadsRoleCheck{}).Fix(&CheckContext{CityPath: city})
	if err == nil || !strings.Contains(err.Error(), ".git/config") {
		t.Fatalf("Fix error = %v, want blank-origin error naming .git/config", err)
	}
	if got := readFileString(t, cfg); got != global {
		t.Errorf("global gitconfig rewritten despite blank higher-scope value:\n%s", got)
	}
}

// A blank in the global file that an included file overrides with another
// blank is not repaired by a global write either, so global stays unchanged.
func TestBeadsRoleCheck_Fix_BlankInGlobalAndIncludeStaysBlank(t *testing.T) {
	requireGit2AtLeast(t, 13)
	home := setupFakeGitConfig(t)
	local := filepath.Join(home, ".gitconfig.local")
	if err := os.WriteFile(local, []byte("[beads]\n\trole =\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, ".gitconfig")
	const global = "[beads]\n\trole =\n[include]\n\tpath = .gitconfig.local\n"
	if err := os.WriteFile(cfg, []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}

	err := (&BeadsRoleCheck{}).Fix(&CheckContext{CityPath: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), ".gitconfig.local") {
		t.Fatalf("Fix error = %v, want blank-origin error naming .gitconfig.local", err)
	}
	if got := readFileString(t, cfg); got != global {
		t.Errorf("global gitconfig rewritten despite blank included value:\n%s", got)
	}
}
