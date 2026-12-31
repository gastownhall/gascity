//go:build windows

package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// Skills linked with junctions (Windows without the symlink privilege)
// dangle like symlinks when their pack leaves the cache; the check flags
// them and its fix removes the gc-owned ones.
func TestSkillDanglingSinkCheckHandlesJunctions(t *testing.T) {
	t.Parallel()
	sink := t.TempDir()
	cacheRoot := filepath.Join(t.TempDir(), ".gc", "cache", "repos")
	target := filepath.Join(cacheRoot, "be555", "skills", "gc-work")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(sink, "core.gc-work")
	if err := fsys.CreateDirJunction(target, link); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(cacheRoot, "be555")); err != nil {
		t.Fatal(err)
	}

	c := NewSkillDanglingSinkCheck([]string{sink}, []string{cacheRoot}, nil)
	if r := c.Run(&CheckContext{}); r.Status != StatusWarning || !strings.Contains(r.Message, "1 gc-owned") {
		t.Fatalf("run = %v %q, want the gc-owned dangling junction flagged", r.Status, r.Message)
	}
	if err := c.Fix(&CheckContext{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("dangling junction survived fix (err=%v)", err)
	}
}
