//go:build windows

package fsys

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateDirJunction(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := CreateDirJunction(target, link); err != nil {
		t.Fatalf("CreateDirJunction: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if !IsDirJunction(link, info) || !IsSymlinkOrJunction(link, info) {
		t.Fatalf("junction not recognized (mode %v)", info.Mode())
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Fatalf("Readlink = %q, %v; want %q", got, err, target)
	}
	if data, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(data) != "x" {
		t.Fatalf("reading through junction = %q, %v", data, err)
	}
	if err := CreateDirJunction(target, link); err == nil {
		t.Fatal("CreateDirJunction over an existing path succeeded")
	}

	// A junction whose target is gone still Lstats as a junction and fails
	// to Stat, like a dangling symlink.
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat(link)
	if err != nil || !IsDirJunction(link, info) {
		t.Fatalf("dangling junction not recognized: %v", err)
	}
	if _, err := os.Stat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat dangling junction = %v, want not-exist", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatalf("removing dangling junction: %v", err)
	}
}

func TestCreateDirJunctionRefusesARelativeTarget(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	if err := CreateDirJunction("relative", link); err == nil {
		t.Fatal("CreateDirJunction accepted a relative target")
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused junction left %q behind: %v", link, err)
	}
}

func TestCreateDirJunctionRefusesATargetOffADriveLetter(t *testing.T) {
	for _, target := range []string{
		`\\server\share\skill`,
		`\\?\UNC\server\share\skill`,
	} {
		link := filepath.Join(t.TempDir(), "link")
		if err := CreateDirJunction(target, link); err == nil || !strings.Contains(err.Error(), "local drive path") {
			t.Errorf("CreateDirJunction(%q) = %v, want a local drive path error", target, err)
		}
		if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("refused junction to %q left %q behind: %v", target, link, err)
		}
	}
}

func TestIsDirJunctionIgnoresPlainEntries(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, file} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if IsDirJunction(path, info) || IsSymlinkOrJunction(path, info) {
			t.Errorf("%s classified as a link", path)
		}
	}
}

func TestResolveDirJunctions(t *testing.T) {
	root := t.TempDir()
	physical := filepath.Join(root, "physical")
	if err := os.MkdirAll(filepath.Join(physical, "inner", "skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	outer := filepath.Join(root, "outer")
	if err := CreateDirJunction(physical, outer); err != nil {
		t.Fatal(err)
	}
	// A junction reached through another junction resolves too.
	nested := filepath.Join(outer, "nested")
	if err := CreateDirJunction(filepath.Join(outer, "inner"), nested); err != nil {
		t.Fatal(err)
	}
	cycle := filepath.Join(root, "cycle")
	if err := CreateDirJunction(cycle, cycle); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ in, want string }{
		{filepath.Join(outer, "inner", "skill"), filepath.Join(physical, "inner", "skill")},
		{filepath.Join(nested, "skill"), filepath.Join(physical, "inner", "skill")},
		{filepath.Join(outer, "missing", "tail"), filepath.Join(physical, "missing", "tail")},
		{filepath.Join(physical, "inner"), filepath.Join(physical, "inner")},
		{filepath.Join(root, "absent", "x"), filepath.Join(root, "absent", "x")},
	} {
		got, err := ResolveDirJunctions(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ResolveDirJunctions(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := ResolveDirJunctions(filepath.Join(cycle, "x")); err == nil {
		t.Error("a junction cycle resolved without error")
	}
}
