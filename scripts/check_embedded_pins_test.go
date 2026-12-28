package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// embeddedPinsFixture is a throwaway git repository shaped like the parts of
// gascity that scripts/check-embedded-pins reads.
type embeddedPinsFixture struct {
	t    *testing.T
	root string
	env  []string
}

func newEmbeddedPinsFixture(t *testing.T) *embeddedPinsFixture {
	t.Helper()
	f := &embeddedPinsFixture{
		t:    t,
		root: t.TempDir(),
		env: append(os.Environ(),
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL="+filepath.Join(t.TempDir(), "gitconfig"),
			"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
			"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.com",
		),
	}
	f.git("init", "--quiet", "--initial-branch=main")
	f.write("internal/bootstrap/packs/core/pack.toml", "[pack]\nname = \"core\"\n")
	f.write("examples/bd/pack.toml", "[pack]\nname = \"bd\"\n")
	f.write("examples/bd/dolt/pack.toml", "[pack]\nname = \"dolt\"\n")
	f.write("deps.env", "DOLT_VERSION=2.2.0\nBD_VERSION=v1.3.1\n")
	f.writePublicPacks("sha:" + strings.Repeat("0", 40))
	contentCommit := f.commit("bundled content")
	f.writePublicPacks("sha:" + contentCommit)
	f.commit("pin bundled content")
	return f
}

func (f *embeddedPinsFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.root}, args...)...)
	cmd.Env = f.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *embeddedPinsFixture) write(rel, content string) {
	f.t.Helper()
	path := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *embeddedPinsFixture) writePublicPacks(pin string) {
	f.write("internal/config/public_packs.go", `package config

const (
	BundledPackImportVersion = "`+pin+`"
)

var SupersededBundledPackImportVersions = []string{
	"sha:f895c0ff47d6ee9334ed282a416387eb5b084d24",
}

var SupersededPublicGastownPackVersions = []string{
	"sha:fa91a3b4f1fe5cc9d1ba9ffbdd2d26274680adf9",
}

var SupersededPublicGascityPackVersions = []string{
	"sha:99464ed9240b1f6e6b7ab1d351f67016e1a973ff",
}
`)
}

func (f *embeddedPinsFixture) commit(msg string) string {
	f.t.Helper()
	f.git("add", "-A")
	f.git("commit", "--quiet", "-m", msg)
	return f.git("rev-parse", "HEAD")
}

// run executes scripts/check-embedded-pins on the fixture with offline release
// answers (--latest-bd v1.3.1, --bd-qualified-dolt 2.2.0). argparse keeps the
// last occurrence of an option, so args can override either answer. Run the
// script through here: the resource census counts every exec.Command call site
// in this file, and its subprocess ceiling must not grow.
func (f *embeddedPinsFixture) run(args ...string) (string, error) {
	f.t.Helper()
	script := filepath.Join(repoRoot(f.t), "scripts", "check-embedded-pins")
	cmd := exec.Command(script, append([]string{"--repo-root", f.root, "--latest-bd", "v1.3.1", "--bd-qualified-dolt", "2.2.0"}, args...)...)
	cmd.Env = f.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestCheckEmbeddedPins pins the release-time guard that keeps the versions gc
// embeds from silently drifting behind the latest release: the bundled
// core/bd/dolt pin must name a commit with the embedded content, examples must
// not carry a superseded bundled pin, bd must match the latest beads release
// on its major.minor series, and Dolt must be at least the version the
// checked beads release qualifies.
func TestCheckEmbeddedPins(t *testing.T) {
	t.Run("current pins pass", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		if out, err := f.run(); err != nil {
			t.Fatalf("check-embedded-pins: %v\n%s", err, out)
		}
	})

	t.Run("bundled content moved past the pin", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("internal/bootstrap/packs/core/formulas/new.toml", "formula = \"new\"\n")
		f.commit("change core")
		out, err := f.run()
		if err == nil || !strings.Contains(out, "bundled core/bd/dolt content changed") {
			t.Fatalf("err = %v, want stale bundled pin failure:\n%s", err, out)
		}
		if out, err := f.run("--skip-bundled"); err != nil {
			t.Fatalf("--skip-bundled still failed: %v\n%s", err, out)
		}
	})

	t.Run("content-equal pin off this branch", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.git("checkout", "--quiet", "-b", "side", "HEAD~1")
		f.write("README.md", "side branch\n")
		side := f.commit("side commit with the same pack trees")
		f.git("checkout", "--quiet", "main")
		f.writePublicPacks("sha:" + side)
		f.commit("pin a commit that is not an ancestor")
		out, err := f.run()
		if err == nil || !strings.Contains(out, "is not an ancestor of HEAD") {
			t.Fatalf("err = %v, want non-ancestor pin failure:\n%s", err, out)
		}
	})

	t.Run("newer beads release is advisory with --bd-advisory", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		script := filepath.Join(repoRoot(t), "scripts", "check-embedded-pins")
		cmd := exec.Command(script, "--repo-root", f.root, "--skip-bundled", "--latest-bd", "v1.3.2", "--bd-qualified-dolt", "2.2.0", "--bd-advisory")
		cmd.Env = f.env
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "::warning title=bd pin behind latest beads release::") {
			t.Fatalf("err = %v, want a passing run with a bd warning:\n%s", err, out)
		}
		cmd = exec.Command(script, "--repo-root", f.root, "--skip-bundled", "--latest-bd", "v1.3.2", "--bd-qualified-dolt", "2.2.0")
		cmd.Env = f.env
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("strict mode passed with bd behind the latest release:\n%s", out)
		}
	})

	// The nightly runs the default mode. A beads release on a newer
	// major.minor series than BD_VERSION is advisory there: gc moves bd
	// series in a minor release (bridge policy), so the day beads tags a new
	// minor must not turn main's nightly red. Dolt is then checked against the
	// pinned bd, not the new series. A newer patch on the pinned series is
	// still an error ("take the patch").
	t.Run("newer beads series is advisory, Dolt checked against the pinned bd", func(t *testing.T) {
		for _, latest := range []string{"v1.4.0", "v2.0.0"} {
			f := newEmbeddedPinsFixture(t)
			out, err := f.run("--skip-bundled", "--latest-bd", latest)
			if err != nil {
				t.Fatalf("latest %s: newer beads series failed the default mode: %v\n%s", latest, err, out)
			}
			for _, want := range []string{
				"::warning title=bd pin on an older beads series::",
				"deps.env BD_VERSION=v1.3.1 is on the 1.3 series; beads " + latest + " is out",
				"gc moves bd series in a minor release",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("latest %s: output missing %q:\n%s", latest, want, out)
				}
			}
		}
	})

	t.Run("newer beads series still fails a newer patch on the pinned series", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		out, err := f.run("--skip-bundled", "--latest-bd", "v1.4.0", "--latest-bd-in-series", "v1.3.2")
		if err == nil || !strings.Contains(out, "BD_VERSION=v1.3.1, latest beads release on the 1.3 series is v1.3.2") {
			t.Fatalf("err = %v, want a same-series patch failure:\n%s", err, out)
		}
		if out, err := f.run("--skip-bundled", "--latest-bd", "v1.4.0", "--latest-bd-in-series", "v1.3.1"); err != nil {
			t.Fatalf("pin at the newest patch of its series failed: %v\n%s", err, out)
		}
	})

	t.Run("newer beads series still fails a Dolt below the pinned bd's", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("deps.env", "DOLT_VERSION=2.1.7\nBD_VERSION=v1.3.1\n")
		f.commit("old dolt")
		out, err := f.run("--skip-bundled", "--latest-bd", "v1.4.0")
		if err == nil || !strings.Contains(out, "DOLT_VERSION=2.1.7 is older than Dolt 2.2.0, which beads v1.3.1 qualifies") {
			t.Fatalf("err = %v, want a Dolt failure against the pinned bd v1.3.1:\n%s", err, out)
		}
	})

	t.Run("bd pin ahead of or not comparable to the latest release fails", func(t *testing.T) {
		for _, tc := range []struct{ bd, latest string }{
			{"v1.4.0", "v1.3.4"},
			{"main", "v1.3.4"},
			{"v1.4.0-beta.1", "v1.3.4"},
		} {
			f := newEmbeddedPinsFixture(t)
			f.write("deps.env", "DOLT_VERSION=2.2.0\nBD_VERSION="+tc.bd+"\n")
			f.commit("odd bd pin")
			out, err := f.run("--skip-bundled", "--latest-bd", tc.latest)
			if err == nil || !strings.Contains(out, "BD_VERSION="+tc.bd+", latest beads release is "+tc.latest) {
				t.Fatalf("bd %s latest %s: err = %v, want a bd pin failure:\n%s", tc.bd, tc.latest, err, out)
			}
		}
	})

	// main pins a beads prerelease while a gc minor is prepared against the next
	// beads series. No released version exists to move to, so the default mode
	// warns, and Dolt is checked against the pinned prerelease.
	t.Run("bd prerelease ahead of every release is advisory, Dolt checked against it", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("deps.env", "DOLT_VERSION=2.2.0\nBD_VERSION=v1.4.0-rc.1\n")
		f.commit("prerelease bd pin")
		out, err := f.run("--skip-bundled", "--latest-bd", "v1.3.4")
		if err != nil || !strings.Contains(out, "::warning title=bd pin is a beads prerelease::deps.env BD_VERSION=v1.4.0-rc.1") {
			t.Fatalf("err = %v, want a passing run with a prerelease warning:\n%s", err, out)
		}
		f.write("deps.env", "DOLT_VERSION=2.1.7\nBD_VERSION=v1.4.0-rc.1\n")
		f.commit("old dolt")
		out, err = f.run("--skip-bundled", "--latest-bd", "v1.3.4")
		if err == nil || !strings.Contains(out, "DOLT_VERSION=2.1.7 is older than Dolt 2.2.0, which beads v1.4.0-rc.1 qualifies") {
			t.Fatalf("err = %v, want a Dolt failure against the pinned prerelease:\n%s", err, out)
		}
	})

	t.Run("bd prerelease fails once its version or a later one is released", func(t *testing.T) {
		for _, tc := range []struct{ latest, inSeries, want string }{
			{"v1.4.0", "", "BD_VERSION=v1.4.0-rc.1, latest beads release is v1.4.0"},
			{"v1.4.1", "", "BD_VERSION=v1.4.0-rc.1, latest beads release is v1.4.1"},
			{"v1.5.0", "", "BD_VERSION=v1.4.0-rc.1, latest beads release is v1.5.0"},
			// A patch on an older series can be the latest release after v1.4.0 shipped.
			{"v1.3.5", "v1.4.0", "BD_VERSION=v1.4.0-rc.1 is a prerelease, and beads v1.4.0 is released"},
		} {
			f := newEmbeddedPinsFixture(t)
			f.write("deps.env", "DOLT_VERSION=2.2.0\nBD_VERSION=v1.4.0-rc.1\n")
			f.commit("prerelease bd pin")
			args := []string{"--skip-bundled", "--latest-bd", tc.latest}
			if tc.inSeries != "" {
				args = append(args, "--latest-bd-in-series", tc.inSeries)
			}
			out, err := f.run(args...)
			if err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("latest %s, in series %q: err = %v, want %q:\n%s", tc.latest, tc.inSeries, err, tc.want, out)
			}
		}
	})

	t.Run("example carries a superseded pin", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("examples/demo/pack.toml", "[imports.core]\nversion = \"sha:f895c0ff47d6ee9334ed282a416387eb5b084d24\"\n")
		f.commit("stale example")
		out, err := f.run()
		if err == nil || !strings.Contains(out, "examples/demo/pack.toml") {
			t.Fatalf("err = %v, want stale example failure:\n%s", err, out)
		}
	})

	t.Run("doc carries a superseded public pack pin", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("docs/guide.md", "version = \"sha:fa91a3b4f1fe5cc9d1ba9ffbdd2d26274680adf9\"\n")
		f.commit("stale doc")
		out, err := f.run()
		if err == nil || !strings.Contains(out, "docs/guide.md (fa91a3b4f1fe)") {
			t.Fatalf("err = %v, want stale doc failure:\n%s", err, out)
		}
	})

	t.Run("bd and dolt behind the latest release", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("deps.env", "DOLT_VERSION=2.1.7\nBD_VERSION=v1.3.0\n")
		f.commit("old deps")
		out, err := f.run("--skip-bundled")
		if err == nil {
			t.Fatalf("stale bd/dolt pins passed:\n%s", out)
		}
		for _, want := range []string{"BD_VERSION=v1.3.0, latest beads release is v1.3.1", "DOLT_VERSION=2.1.7 is older than Dolt 2.2.0, which beads v1.3.1 qualifies"} {
			if !strings.Contains(out, want) {
				t.Errorf("output missing %q:\n%s", want, out)
			}
		}
	})

	// Gas City's own Dolt floor (TestDoltVersionPins) can sit above the Dolt
	// beads qualifies: deps.env pins 2.6.0 while beads v1.3.4 qualifies 2.2.0.
	t.Run("a Dolt newer than beads qualifies passes", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("deps.env", "DOLT_VERSION=2.6.0\nBD_VERSION=v1.3.1\n")
		f.commit("newer dolt")
		if out, err := f.run("--skip-bundled"); err != nil {
			t.Fatalf("a Dolt above the qualified 2.2.0 failed: %v\n%s", err, out)
		}
	})

	t.Run("a Dolt that is not a release version fails", func(t *testing.T) {
		f := newEmbeddedPinsFixture(t)
		f.write("deps.env", "DOLT_VERSION=2.6.0-rc1\nBD_VERSION=v1.3.1\n")
		f.commit("pre-release dolt")
		out, err := f.run("--skip-bundled")
		if err == nil || !strings.Contains(out, "DOLT_VERSION=2.6.0-rc1 is not a release version") {
			t.Fatalf("err = %v, want a non-release Dolt failure:\n%s", err, out)
		}
	})
}

// TestRepoWritesNoSupersededPins runs the offline half of check-embedded-pins
// against this checkout: no example or doc may teach a superseded bundled,
// gastown or gascity pin.
func TestRepoWritesNoSupersededPins(t *testing.T) {
	root := repoRoot(t)
	for _, dir := range []string{"docs", "examples"} {
		if _, err := os.Stat(filepath.Join(root, dir)); err != nil {
			t.Skipf("%s not in this test's source tree: %v", dir, err)
		}
	}
	cmd := exec.Command(filepath.Join(root, "scripts", "check-embedded-pins"), "--repo-root", root, "--skip-bundled", "--skip-releases")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("check-embedded-pins: %v\n%s", err, out)
	}
}
