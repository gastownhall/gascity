package scripts_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bazelignoreGCDirs are the directories gc creates inside a role worktree and
// leaves untracked and git-ignored. They can hold nested checkouts that carry
// their own BUILD files, so `bazel test //...` run from the worktree root must
// not walk them: the stale maintainer-pr-review checkouts under .gc turned
// make check, lint and vet red on targets outside the repo (ga-8a4cwvm6).
var bazelignoreGCDirs = []string{".gc"}

// bazelignoreEntries returns the directories .bazelignore names, with blank
// lines, comments and a trailing slash dropped.
func bazelignoreEntries(t *testing.T) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), ".bazelignore"))
	if err != nil {
		t.Fatalf("read .bazelignore: %v", err)
	}
	entries := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entries[strings.TrimSuffix(line, "/")] = true
	}
	return entries
}

func TestBazelignoreListsDirectoriesGCCreatesInWorktrees(t *testing.T) {
	entries := bazelignoreEntries(t)
	for _, dir := range bazelignoreGCDirs {
		if !entries[dir] {
			t.Errorf(".bazelignore does not list %q: bazel //... run from a gc worktree walks the BUILD files of any checkout nested under it (ga-8a4cwvm6)", dir)
		}
	}
}
