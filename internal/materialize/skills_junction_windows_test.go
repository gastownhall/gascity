//go:build windows

package materialize

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
	"golang.org/x/sys/windows"
)

// withoutSymlinkPrivilege makes atomicSymlink fail the way it does on
// Windows without Developer Mode or elevation, with a git that is safe with
// junctions.
func withoutSymlinkPrivilege(t *testing.T) {
	old, oldCheck := symlinkFunc, junctionGitCheck
	t.Cleanup(func() { symlinkFunc, junctionGitCheck = old, oldCheck })
	junctionGitCheck = func() error { return nil }
	symlinkFunc = func(oldname, newname string) error {
		return &os.LinkError{Op: "symlink", Old: oldname, New: newname, Err: windows.ERROR_PRIVILEGE_NOT_HELD}
	}
}

func checkJunction(t *testing.T, link, wantTarget string) {
	t.Helper()
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat %q: %v", link, err)
	}
	if !fsys.IsDirJunction(link, info) {
		t.Fatalf("%q is not a junction (mode %v)", link, info.Mode())
	}
	if tgt, err := os.Readlink(link); err != nil || tgt != wantTarget {
		t.Fatalf("%q -> %q (%v), want %q", link, tgt, err, wantTarget)
	}
}

func mustJunction(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fsys.CreateDirJunction(target, link); err != nil {
		t.Fatal(err)
	}
}

// Without the symlink privilege, skills are linked with junctions, and the
// ownership rules treat a junction exactly like a symlink: kept when
// correct, replaced on drift, deleted when undesired or dangling, and left
// alone when it points outside the owned roots. No skill is copied.
func TestRunLinksSkillsWithJunctionsWithoutSymlinkPrivilege(t *testing.T) {
	withoutSymlinkPrivilege(t)
	src := t.TempDir()
	for _, name := range []string{"fresh", "keep", "drift-to", "drift-from", "external-name"} {
		mkSkill(t, src, name)
	}
	external := t.TempDir()
	mkSkill(t, external, "external-target")

	sink := filepath.Join(t.TempDir(), "skills")
	mustJunction(t, filepath.Join(src, "keep"), filepath.Join(sink, "keep"))
	mustJunction(t, filepath.Join(src, "drift-from"), filepath.Join(sink, "drift"))
	mustJunction(t, filepath.Join(src, "drift-from"), filepath.Join(sink, "orphan"))
	gone := filepath.Join(src, "removed")
	mkSkill(t, src, "removed")
	mustJunction(t, gone, filepath.Join(sink, "dangling"))
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	mustJunction(t, filepath.Join(external, "external-target"), filepath.Join(sink, "external-name"))

	req := Request{
		SinkDir: sink,
		Desired: []SkillEntry{
			{Name: "fresh", Source: filepath.Join(src, "fresh"), Origin: "city"},
			{Name: "keep", Source: filepath.Join(src, "keep"), Origin: "city"},
			{Name: "drift", Source: filepath.Join(src, "drift-to"), Origin: "city"},
			{Name: "external-name", Source: filepath.Join(src, "external-name"), Origin: "city"},
		},
		OwnedRoots: []string{src},
	}
	for pass := 0; pass < 2; pass++ {
		res, err := Run(req)
		if err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
		if want := []string{"drift", "fresh", "keep"}; !reflect.DeepEqual(res.Materialized, want) {
			t.Fatalf("pass %d materialized = %v, want %v", pass, res.Materialized, want)
		}
		if got := skippedToNames(res.Skipped); !reflect.DeepEqual(got, []string{"external-name"}) {
			t.Fatalf("pass %d skipped = %v", pass, got)
		}
		if len(res.Warnings) != 0 {
			t.Fatalf("pass %d warnings = %v", pass, res.Warnings)
		}
	}

	checkJunction(t, filepath.Join(sink, "fresh"), filepath.Join(src, "fresh"))
	checkJunction(t, filepath.Join(sink, "keep"), filepath.Join(src, "keep"))
	checkJunction(t, filepath.Join(sink, "drift"), filepath.Join(src, "drift-to"))
	checkJunction(t, filepath.Join(sink, "external-name"), filepath.Join(external, "external-target"))
	for _, name := range []string{"orphan", "dangling"} {
		if _, err := os.Lstat(filepath.Join(sink, name)); !os.IsNotExist(err) {
			t.Errorf("%s junction still present (err=%v)", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(sink, "fresh", "SKILL.md")); err != nil {
		t.Fatalf("skill not readable through its junction: %v", err)
	}
	entries, err := os.ReadDir(sink)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == ownershipManifestFile {
			continue
		}
		info, err := os.Lstat(filepath.Join(sink, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if !fsys.IsSymlinkOrJunction(filepath.Join(sink, e.Name()), info) {
			t.Errorf("%s is a copy (mode %v), want a link", e.Name(), info.Mode())
		}
	}
}

// A desired name occupied by a real directory stays the user's: the
// junction fallback never removes anything but a link.
func TestRunJunctionFallbackLeavesUserDirectoryAlone(t *testing.T) {
	withoutSymlinkPrivilege(t)
	src := t.TempDir()
	mkSkill(t, src, "mine")
	sink := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(filepath.Join(sink, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sink, "mine", "note.md"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "mine", Source: filepath.Join(src, "mine"), Origin: "city"}},
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := skippedToNames(res.Skipped); !reflect.DeepEqual(got, []string{"mine"}) {
		t.Fatalf("skipped = %v, want [mine]", got)
	}
	if body, err := os.ReadFile(filepath.Join(sink, "mine", "note.md")); err != nil || string(body) != "user" {
		t.Fatalf("user directory modified: %q %v", body, err)
	}
}

// A junction alias for an owned root names the same skills as the
// physical path, so an entry linked through one spelling is owned when
// the request uses the other.
func TestRunTreatsJunctionAliasesOfOwnedRootsAsOwned(t *testing.T) {
	withoutSymlinkPrivilege(t)
	physical := t.TempDir()
	mkSkill(t, physical, "mine")
	mkSkill(t, physical, "gone")
	alias := filepath.Join(t.TempDir(), "alias")
	mustJunction(t, physical, alias)

	sink := filepath.Join(t.TempDir(), "skills")
	mustJunction(t, filepath.Join(physical, "mine"), filepath.Join(sink, "mine"))
	mustJunction(t, filepath.Join(physical, "gone"), filepath.Join(sink, "orphan"))

	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "mine", Source: filepath.Join(alias, "mine"), Origin: "city"}},
		OwnedRoots: []string{alias},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"mine"}; !reflect.DeepEqual(res.Materialized, want) {
		t.Fatalf("materialized = %v, want %v (skipped %+v)", res.Materialized, want, res.Skipped)
	}
	if len(res.Skipped) != 0 || len(res.Warnings) != 0 {
		t.Fatalf("skipped = %+v, warnings = %v", res.Skipped, res.Warnings)
	}
	if _, err := os.Lstat(filepath.Join(sink, "orphan")); !os.IsNotExist(err) {
		t.Fatalf("orphan reached through the alias was not removed (err=%v)", err)
	}
	for _, target := range []string{filepath.Join(physical, "mine"), filepath.Join(physical, "missing", "tail")} {
		if !TargetUnderManagedRoot(target, []string{alias}) {
			t.Errorf("TargetUnderManagedRoot(%q, [alias]) = false", target)
		}
		if !TargetUnderManagedRoot(filepath.Join(alias, strings.TrimPrefix(target, physical)), []string{physical}) {
			t.Errorf("TargetUnderManagedRoot(alias of %q, [physical]) = false", target)
		}
	}
	if TargetUnderManagedRoot(t.TempDir(), []string{alias}) {
		t.Error("an unrelated directory counted as under the alias root")
	}
}

// Once symlink creation succeeds again (Developer Mode enabled or an
// elevated shell), a drifted junction is still replaced: Windows refuses
// to rename a new link onto an existing junction.
func TestRunReplacesJunctionWhenLinkCreationSucceeds(t *testing.T) {
	old := symlinkFunc
	t.Cleanup(func() { symlinkFunc = old })
	// A junction stands in for a privileged symlink: the rename onto the
	// existing junction is what fails.
	symlinkFunc = fsys.CreateDirJunction

	src := t.TempDir()
	mkSkill(t, src, "old")
	mkSkill(t, src, "new")
	sink := filepath.Join(t.TempDir(), "skills")
	mustJunction(t, filepath.Join(src, "old"), filepath.Join(sink, "mine"))

	req := Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "mine", Source: filepath.Join(src, "new"), Origin: "city"}},
		OwnedRoots: []string{src},
	}
	res, err := Run(req)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"mine"}; !reflect.DeepEqual(res.Materialized, want) || len(res.Warnings) != 0 || len(res.Skipped) != 0 {
		t.Fatalf("materialized = %v, skipped = %+v, warnings = %v", res.Materialized, res.Skipped, res.Warnings)
	}
	checkJunction(t, filepath.Join(sink, "mine"), filepath.Join(src, "new"))
}

// With a git that deletes through junctions, no junction is created, and a
// drifted one is left as it was rather than removed.
func TestRunRefusesJunctionsOnUnsafeGit(t *testing.T) {
	withoutSymlinkPrivilege(t)
	unsafeGit := errors.New("found Git 2.53.0.windows.4")
	junctionGitCheck = func() error { return unsafeGit }
	src := t.TempDir()
	mkSkill(t, src, "old")
	mkSkill(t, src, "new")
	run := func(sink string) (Result, error) {
		return Run(Request{
			SinkDir:    sink,
			Desired:    []SkillEntry{{Name: "mine", Source: filepath.Join(src, "new"), Origin: "city"}},
			OwnedRoots: []string{src},
		})
	}

	t.Run("fresh", func(t *testing.T) {
		sink := filepath.Join(t.TempDir(), "skills")
		if _, err := run(sink); !errors.Is(err, unsafeGit) {
			t.Fatalf("Run = %v, want the git error", err)
		}
		if _, err := os.Lstat(filepath.Join(sink, "mine")); !os.IsNotExist(err) {
			t.Fatalf("a link was created (err=%v)", err)
		}
	})

	t.Run("drifted", func(t *testing.T) {
		sink := filepath.Join(t.TempDir(), "skills")
		mustJunction(t, filepath.Join(src, "old"), filepath.Join(sink, "mine"))
		res, err := run(sink)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Materialized) != 0 || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], unsafeGit.Error()) {
			t.Fatalf("materialized = %v, warnings = %v, want one warning naming git", res.Materialized, res.Warnings)
		}
		checkJunction(t, filepath.Join(sink, "mine"), filepath.Join(src, "old"))
	})
}

// A target no junction can point to is refused before the old link is
// removed, so the skill stays linked.
func TestReplaceWithJunctionKeepsLinkOnUnsupportedTarget(t *testing.T) {
	src := t.TempDir()
	mkSkill(t, src, "old")
	link := filepath.Join(t.TempDir(), "skills", "mine")
	mustJunction(t, filepath.Join(src, "old"), link)

	if err := replaceWithJunction(`\\server\share\skill`, link); err == nil {
		t.Fatal("replaceWithJunction accepted a UNC target")
	}
	checkJunction(t, link, filepath.Join(src, "old"))
}
