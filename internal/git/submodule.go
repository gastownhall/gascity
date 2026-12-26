package git

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SubmoduleState describes what removing a worktree would do to the
// submodule repositories it owns.
//
// A worktree's submodules keep their repositories inside the worktree's
// private git directory:
//
//	<repo>/.git/worktrees/<name>/            the worktree's git dir
//	                    └── modules/<sub>/   repository of submodule <sub>
//	                        └── modules/<n>/ repository of a nested submodule
//
// `git worktree remove` deletes that git dir, repositories included, so any
// commit or stash that lives only there is lost. Git therefore refuses to
// remove such a worktree at all unless --force is given.
type SubmoduleState struct {
	// Present reports whether the worktree owns submodule repositories, in
	// which case `git worktree remove` refuses to act without --force.
	Present bool
	// AtRisk names the submodule repositories holding work that no remote
	// reaches: commits on HEAD, a local branch or a tag outside every
	// remote-tracking ref, or a stash. Names are relative to the worktree's
	// modules directory (for example "lib" or "lib/modules/nested"), or
	// absolute paths for a repository kept outside it. Sorted.
	AtRisk []string
}

// SubmoduleStateResult inspects every submodule repository this worktree
// owns, initialized or not, and reports which of them hold work that
// removing the worktree would destroy. A repository is found either under
// the worktree's modules directory (absorbed, the layout `git submodule
// update` creates) or through `git submodule foreach --recursive` (a
// submodule whose .git is a directory inside the checkout). Probe errors are
// returned as-is so callers can fail closed with a reason.
func (g *Git) SubmoduleStateResult() (SubmoduleState, error) {
	out, err := g.run("rev-parse", "--absolute-git-dir")
	if err != nil {
		return SubmoduleState{}, fmt.Errorf("locating git dir: %w", err)
	}
	modulesDir := filepath.Join(strings.TrimSpace(out), "modules")

	repos := map[string]struct{}{}
	modulesPresent, err := dirExists(modulesDir)
	if err != nil {
		return SubmoduleState{}, fmt.Errorf("inspecting %s: %w", modulesDir, err)
	}
	if modulesPresent {
		if err := collectModuleRepos(modulesDir, repos); err != nil {
			return SubmoduleState{}, fmt.Errorf("scanning submodule repositories: %w", err)
		}
	}

	checkedOut, err := g.run("submodule", "foreach", "--recursive", "--quiet", "git rev-parse --absolute-git-dir")
	if err != nil {
		return SubmoduleState{}, fmt.Errorf("listing checked-out submodules: %w", err)
	}
	for _, line := range strings.Split(checkedOut, "\n") {
		if dir := strings.TrimSpace(line); dir != "" {
			repos[filepath.Clean(dir)] = struct{}{}
		}
	}

	state := SubmoduleState{Present: modulesPresent || len(repos) > 0}
	for repo := range repos {
		atRisk, err := g.repoHoldsUnpushedWork(repo)
		if err != nil {
			return SubmoduleState{}, err
		}
		if atRisk {
			state.AtRisk = append(state.AtRisk, submoduleDisplayName(modulesDir, repo))
		}
	}
	sort.Strings(state.AtRisk)
	return state, nil
}

// repoHoldsUnpushedWork reports whether the repository at gitDir has commits
// on HEAD, a local branch or a tag that no remote-tracking ref reaches, or a
// stash. Local branches and tags do not count as a safe home here: the whole
// repository is deleted along with the worktree that owns it. A fetched tag
// that no remote-tracking branch reaches also counts, which keeps a worktree
// that could have gone rather than risk losing one that could not.
func (g *Git) repoHoldsUnpushedWork(gitDir string) (bool, error) {
	gitDirArg := "--git-dir=" + gitDir
	unpushed, err := g.run(gitDirArg, "log", "--oneline", "-1", "HEAD", "--branches", "--tags", "--not", "--remotes")
	if err != nil {
		return false, fmt.Errorf("checking unpushed commits in submodule repository %s: %w", gitDir, err)
	}
	if strings.TrimSpace(unpushed) != "" {
		return true, nil
	}
	stash, err := g.run(gitDirArg, "for-each-ref", "--count=1", "refs/stash")
	if err != nil {
		return false, fmt.Errorf("checking stashes in submodule repository %s: %w", gitDir, err)
	}
	return strings.TrimSpace(stash) != "", nil
}

// collectModuleRepos adds every git repository under dir to repos. A
// submodule name may contain slashes, so a directory that is not itself a
// repository is searched further; inside a repository only its own modules
// directory, which holds nested submodules, is searched.
func collectModuleRepos(dir string, repos map[string]struct{}) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		isRepo, err := isGitDir(path)
		if err != nil {
			return err
		}
		if !isRepo {
			if err := collectModuleRepos(path, repos); err != nil {
				return err
			}
			continue
		}
		repos[path] = struct{}{}
		nested := filepath.Join(path, "modules")
		hasNested, err := dirExists(nested)
		if err != nil {
			return err
		}
		if hasNested {
			if err := collectModuleRepos(nested, repos); err != nil {
				return err
			}
		}
	}
	return nil
}

// isGitDir reports whether dir has the HEAD file and objects directory that
// every git repository directory carries.
func isGitDir(dir string) (bool, error) {
	head, err := os.Stat(filepath.Join(dir, "HEAD"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !head.Mode().IsRegular() {
		return false, nil
	}
	return dirExists(filepath.Join(dir, "objects"))
}

// dirExists reports whether path is a directory. A path that does not exist
// is not an error; any other stat failure is.
func dirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

// submoduleDisplayName names a submodule repository relative to the
// worktree's modules directory, or by its absolute path when it lives
// elsewhere.
func submoduleDisplayName(modulesDir, repo string) string {
	rel, err := filepath.Rel(modulesDir, repo)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return repo
	}
	return filepath.ToSlash(rel)
}
