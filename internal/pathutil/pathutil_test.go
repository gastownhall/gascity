package pathutil

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileURIKeepsPathAndQueryIndependent(t *testing.T) {
	for _, tc := range []struct{ name, path, uri string }{
		{"windows_backslashes", `C:\Users\Jim Wordelman\city\.gc\store\graph\beads.sqlite`, "file:///C:/Users/Jim%20Wordelman/city/.gc/store/graph/beads.sqlite"},
		{"windows_slashes", "C:/Users/Jim Wordelman/city/.gc/store/graph/beads.sqlite", "file:///C:/Users/Jim%20Wordelman/city/.gc/store/graph/beads.sqlite"},
		{"lowercase_reserved", `c:\city dir\a#b?c%d\beads.sqlite`, "file:///c:/city%20dir/a%23b%3Fc%25d/beads.sqlite"},
		{"posix_reserved", "/city dir/a#b?c%d/beads.sqlite", "file:///city%20dir/a%23b%3Fc%25d/beads.sqlite"},
		{"posix_drive_directory", "/C:/directory/beads.sqlite", "file:///C:/directory/beads.sqlite"},
	} {
		for _, q := range []struct {
			name  string
			value url.Values
		}{
			{"nil_query", nil},
			{"empty_query", url.Values{}},
			{"encoded_query", url.Values{"mode": {"ro"}, "z": {"two words", "x&y"}}},
		} {
			t.Run(tc.name+"/"+q.name, func(t *testing.T) {
				want := tc.uri
				if query := q.value.Encode(); query != "" {
					want += "?" + query
				}
				got := FileURI(tc.path, q.value)
				if got != want {
					t.Errorf("FileURI(%q, %v) = %q, want %q", tc.path, q.value, got, want)
				}
				parsed, err := url.Parse(got)
				if err != nil {
					t.Fatalf("parse %q: %v", got, err)
				}
				if parsed.Scheme != "file" || parsed.Host != "" || parsed.Fragment != "" || parsed.RawQuery != q.value.Encode() {
					t.Errorf("URI split = %#v, want file, empty authority/fragment and independent query", parsed)
				}
			})
		}
	}
}

func TestFileURIKeepsUnsupportedPathsAtTheirExistingSpelling(t *testing.T) {
	for _, path := range []string{"", "C:", `C:relative\db`, `1:\db`, `ab:\db`, `\\server\share\db`, `\\?\C:\db`} {
		want := (&url.URL{Scheme: "file", Path: path}).String()
		if got := FileURI(path, nil); got != want {
			t.Errorf("FileURI(%q) = %q, want unchanged spelling %q", path, got, want)
		}
	}
}

func TestStripFileURIDrivePrefix(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/C:/dir/db", "C:/dir/db"},
		{"/c:/dir/db", "c:/dir/db"},
		{"/Z:/other/db", "Z:/other/db"},
		{"", ""},
		{"/posix/dir", "/posix/dir"},
		{"/C:", "/C:"},
		{"/1:/dir", "/1:/dir"},
		{"/AB:/dir", "/AB:/dir"},
		{"//C:/dir", "//C:/dir"},
		{"//server/share", "//server/share"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if got := stripFileURIDrivePrefix(tc.path); got != tc.want {
				t.Errorf("stripFileURIDrivePrefix(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestFileURIWindowsRoundTripAtDriveCore(t *testing.T) {
	for _, path := range []string{`C:\Users\A User\db.sqlite`, "C:/Users/A User/db.sqlite", `c:\city # % ?\db.sqlite`} {
		parsed, err := url.Parse(FileURI(path, nil))
		if err != nil {
			t.Fatal(err)
		}
		want := strings.ReplaceAll(path, `\`, "/")
		if got := stripFileURIDrivePrefix(parsed.Path); got != want {
			t.Errorf("build/parse %q = %q, want %q", path, got, want)
		}
	}
}

func TestFileURIPathStripsDriveOnlyWhenTheHostRecognizesItsVolume(t *testing.T) {
	for _, tc := range []struct{ path, windows string }{
		{"/C:/dir/db", "C:/dir/db"},
		{"/c:/dir/db", "c:/dir/db"},
		{"/Z:/other/db", "Z:/other/db"},
		{"/posix/dir", "/posix/dir"},
		{"/C:", "/C:"},
		{"//server/share", "//server/share"},
		{"//C:/dir", "//C:/dir"},
		{"", ""},
	} {
		want := tc.path
		if runtime.GOOS == "windows" {
			want = tc.windows
		}
		if got := FileURIPath(tc.path); got != want {
			t.Errorf("FileURIPath(%q) = %q, want %q on %s", tc.path, got, want, runtime.GOOS)
		}
	}
}

func TestNormalizePathForCompare(t *testing.T) {
	dir := t.TempDir()
	got := NormalizePathForCompare(dir)
	if got == "" {
		t.Error("expected non-empty normalized path")
	}
	// Normalized path should be absolute and clean.
	if !filepath.IsAbs(got) {
		t.Errorf("expected absolute path, got %q", got)
	}
}

func TestNormalizePathForCompareEmpty(t *testing.T) {
	if got := NormalizePathForCompare(""); got != "" {
		t.Errorf("expected empty for empty input, got %q", got)
	}
}

func TestSamePath(t *testing.T) {
	dir := t.TempDir()
	if !SamePath(dir, dir) {
		t.Errorf("expected same path for identical inputs")
	}
}

func TestSamePathSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("symlinks not supported")
	}
	if !SamePath(dir, link) {
		t.Errorf("expected same path through symlink: %q vs %q", dir, link)
	}
}

func TestNormalizePathForCompareResolvesSymlinkAncestorForMissingLeaf(t *testing.T) {
	root := t.TempDir()
	realParent := filepath.Join(root, "real-parent")
	if err := os.MkdirAll(realParent, 0o755); err != nil {
		t.Fatal(err)
	}
	linkParent := filepath.Join(root, "link-parent")
	if err := os.Symlink(realParent, linkParent); err != nil {
		t.Skip("symlinks not supported")
	}

	got := NormalizePathForCompare(filepath.Join(linkParent, "missing", "gc-home"))
	want := filepath.Join(realParent, "missing", "gc-home")
	if got != want {
		t.Fatalf("NormalizePathForCompare() = %q, want %q", got, want)
	}
}

func TestResolveNearestExistingAncestorExistingPath(t *testing.T) {
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ResolveNearestExistingAncestor(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Fatalf("ResolveNearestExistingAncestor(%q) = %q, want %q", dir, got, want)
	}
}

func TestResolveNearestExistingAncestorMissingLeaf(t *testing.T) {
	root := t.TempDir()
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "missing", "leaf")
	got, err := ResolveNearestExistingAncestor(target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(resolvedRoot, "missing", "leaf")
	if got != want {
		t.Fatalf("ResolveNearestExistingAncestor(%q) = %q, want %q", target, got, want)
	}
}

func TestResolveNearestExistingAncestorSymlinkedAncestor(t *testing.T) {
	root := t.TempDir()
	realParent := filepath.Join(root, "real-parent")
	if err := os.MkdirAll(realParent, 0o755); err != nil {
		t.Fatal(err)
	}
	linkParent := filepath.Join(root, "link-parent")
	if err := os.Symlink(realParent, linkParent); err != nil {
		t.Skip("symlinks not supported")
	}
	// Resolve realParent as well, the way the missing-leaf case above does.
	// ResolveNearestExistingAncestor resolves the whole ancestor path, not
	// just the link-parent component, and t.TempDir() can itself sit under a
	// symlinked prefix — on macOS it returns /var/folders/... while /var is a
	// symlink to /private/var. Building want from the unresolved realParent
	// therefore compares a resolved path against an unresolved one.
	resolvedRealParent, err := filepath.EvalSymlinks(realParent)
	if err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(linkParent, "missing", "gc-home")
	got, err := ResolveNearestExistingAncestor(target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(resolvedRealParent, "missing", "gc-home")
	if got != want {
		t.Fatalf("ResolveNearestExistingAncestor(%q) = %q, want %q", target, got, want)
	}
}

func TestResolveNearestExistingAncestorErrorsOnSymlinkLoop(t *testing.T) {
	root := t.TempDir()
	loop := filepath.Join(root, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Skip("symlinks not supported")
	}

	if _, err := ResolveNearestExistingAncestor(filepath.Join(loop, "child")); err == nil {
		t.Fatal("expected an error resolving a symlink loop, got nil")
	}
}

func TestNormalizePathForCompareCollapsesDarwinPrivateVarAlias(t *testing.T) {
	got := NormalizePathForCompare("/private/var/folders/example/gc-home")
	want := filepath.Clean("/private/var/folders/example/gc-home")
	if runtime.GOOS == "darwin" {
		want = filepath.Clean("/var/folders/example/gc-home")
	}
	if got != want {
		t.Fatalf("NormalizePathForCompare() = %q, want %q", got, want)
	}
}

func TestNormalizePathForCompareCollapsesDarwinPrivateTmpAlias(t *testing.T) {
	got := NormalizePathForCompare("/private/tmp/gc-home")
	want := filepath.Clean("/private/tmp/gc-home")
	if runtime.GOOS == "darwin" {
		want = filepath.Clean("/tmp/gc-home")
	}
	if got != want {
		t.Fatalf("NormalizePathForCompare() = %q, want %q", got, want)
	}
}

func TestSamePathDifferent(t *testing.T) {
	a := t.TempDir()
	b := t.TempDir()
	if SamePath(a, b) {
		t.Errorf("expected different paths: %q vs %q", a, b)
	}
}

// IsOutsideDir is the post-Rel containment check used at every place
// that derives a relative path from a base and needs to refuse paths
// that would escape it. Cover all three branches: direct ".." escape,
// "../foo" prefix escape, and contained paths (".", "foo", "foo/bar").
func TestIsOutsideDir(t *testing.T) {
	sep := string(filepath.Separator)
	tests := []struct {
		rel  string
		want bool
	}{
		{"..", true},
		{".." + sep + "outside", true},
		{".." + sep + "deep" + sep + "escape", true},
		{".", false},
		{"foo", false},
		{"foo" + sep + "bar", false},
		{"", false},
		{"..foo", false},     // prefix-only — not an escape.
		{"..." + sep, false}, // three dots — not an escape.
	}
	for _, tt := range tests {
		if got := IsOutsideDir(tt.rel); got != tt.want {
			t.Errorf("IsOutsideDir(%q) = %v, want %v", tt.rel, got, tt.want)
		}
	}
}

func TestPathWithin(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "nested", "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if !PathWithin(root, child) {
		t.Fatalf("PathWithin(%q, %q) = false, want true", root, child)
	}
	if !PathWithin(root, root) {
		t.Fatalf("PathWithin(%q, %q) = false, want true for identical paths", root, root)
	}
}

func TestPathWithinSymlinkedMissingLeaf(t *testing.T) {
	root := t.TempDir()
	realPath := filepath.Join(root, "real")
	if err := os.MkdirAll(realPath, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(realPath, link); err != nil {
		t.Skip("symlinks not supported")
	}
	candidate := filepath.Join(link, "missing", "leaf")
	if !PathWithin(realPath, candidate) {
		t.Fatalf("PathWithin(%q, %q) = false, want true through symlink ancestor", realPath, candidate)
	}
}
