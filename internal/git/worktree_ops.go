package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// validateRefArg rejects ref/branch/path arguments that could be parsed as
// git command-line options. All worktree-op helpers pass user-influenced
// strings positionally, so a leading "-" must fail closed.
func validateRefArg(kind, val string) error {
	if strings.TrimSpace(val) == "" {
		return fmt.Errorf("%s must not be empty", kind)
	}
	if strings.HasPrefix(val, "-") {
		return fmt.Errorf("%s %q must not start with '-'", kind, val)
	}
	return nil
}

// BranchExists reports whether a local branch with the given name exists.
// It fails closed: only git's documented "ref not found" exit status is
// reported as absence, and every other probe failure is returned as an
// error. Callers use this to decide whether a branch is theirs to create
// and later delete, so a transient probe failure reported as "absent"
// would authorize deleting a branch that already existed.
func (g *Git) BranchExists(branch string) (bool, error) {
	if err := validateRefArg("branch", branch); err != nil {
		return false, err
	}
	_, err := g.run("show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("probing branch %q: %w", branch, err)
}

// BaseRefMissing reports true only when g is a git repository in which ref
// resolves to no commit, either as the remote-tracking ref origin/<ref> or as
// the literal ref, and git said so with its "no such ref" exit status. Anything
// it cannot decide (not a repository, git unavailable, a probe that failed any
// other way) reports false, so a caller that refuses on true never blocks work
// it could not actually check. It reads local refs and never fetches.
func (g *Git) BaseRefMissing(ref string) bool {
	if !g.IsRepo() {
		return false
	}
	for _, candidate := range []string{"origin/" + ref, ref} {
		_, err := g.RevParseVerifyCommit(candidate)
		if err == nil {
			return false
		}
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return false
		}
	}
	return true
}

// RevParseVerifyCommit resolves ref to a full commit SHA, failing when the
// ref does not exist or does not point at a commit. The ref is resolved
// verbatim against the local repository — no remote fallback — so an
// explicit local base like "main" keeps its local meaning.
func (g *Git) RevParseVerifyCommit(ref string) (string, error) {
	return g.RevParseVerifyCommitCtx(context.Background(), ref)
}

// RevParseVerifyCommitCtx is RevParseVerifyCommit bounded by ctx.
func (g *Git) RevParseVerifyCommitCtx(ctx context.Context, ref string) (string, error) {
	if err := validateRefArg("ref", ref); err != nil {
		return "", err
	}
	// ^{commit} both peels tags and rejects non-commit objects. Append it
	// only for a plain ref; a caller-supplied peel (e.g. ref^{tree}) is
	// passed through verbatim to avoid double-peeling.
	appendedPeel := !strings.Contains(ref, "^{")
	spec := ref
	if appendedPeel {
		spec = ref + "^{commit}"
	}
	out, err := g.runCtx(ctx, "rev-parse", "--verify", "--quiet", spec)
	if err != nil {
		return "", fmt.Errorf("resolving ref %q: %w", ref, err)
	}
	sha := strings.TrimSpace(out)
	// Object-ID width is repository-dependent: SHA-1 repositories emit 40 hex
	// characters and SHA-256 repositories emit 64. Pinning either width would
	// reject every ref in the other kind of repository, so validate the shape
	// rather than one repository format's length.
	if !isHexObjectID(sha) {
		return "", fmt.Errorf("resolving ref %q: unexpected rev-parse output %q", ref, sha)
	}
	// When we appended ^{commit}, rev-parse already guaranteed a commit.
	// Only a caller-supplied peel can resolve to a ^{tree}/^{blob}, so
	// re-verify the object type only in that case.
	if !appendedPeel {
		typ, err := g.runCtx(ctx, "cat-file", "-t", sha)
		if err != nil {
			return "", fmt.Errorf("resolving ref %q: %w", ref, err)
		}
		if strings.TrimSpace(typ) != "commit" {
			return "", fmt.Errorf("ref %q resolves to a %s, not a commit", ref, strings.TrimSpace(typ))
		}
	}
	return sha, nil
}

// WorktreeAddOptions controls optional git worktree add behavior.
type WorktreeAddOptions struct {
	// SkipLFSSmudge leaves Git LFS files as pointers rather than downloading
	// their contents during checkout. Callers must run git lfs pull before
	// building or testing code that needs those contents.
	SkipLFSSmudge bool
}

// WorktreeAddNewBranch creates a worktree at path with a NEW branch created
// from base. It never detaches: the new worktree has branch checked out.
// Fails if the branch already exists.
func (g *Git) WorktreeAddNewBranch(path, branch, base string) error {
	return g.WorktreeAddNewBranchWithOptions(path, branch, base, WorktreeAddOptions{})
}

// WorktreeAddNewBranchWithOptions is WorktreeAddNewBranch with explicit
// checkout options for callers that need non-default git environment.
func (g *Git) WorktreeAddNewBranchWithOptions(path, branch, base string, opts WorktreeAddOptions) error {
	if err := validateRefArg("branch", branch); err != nil {
		return err
	}
	if err := validateRefArg("base", base); err != nil {
		return err
	}
	if err := validateRefArg("path", path); err != nil {
		return err
	}
	if _, err := g.runWorktreeAdd(opts, "worktree", "add", "-b", branch, path, base); err != nil {
		return fmt.Errorf("adding worktree %q on new branch %q from %q: %w", path, branch, base, err)
	}
	return nil
}

// WorktreeAddExistingBranch creates a worktree at path with an EXISTING
// branch checked out. It never detaches. Fails if the branch is already
// checked out in another worktree.
func (g *Git) WorktreeAddExistingBranch(path, branch string) error {
	return g.WorktreeAddExistingBranchWithOptions(path, branch, WorktreeAddOptions{})
}

// WorktreeAddExistingBranchWithOptions is WorktreeAddExistingBranch with
// explicit checkout options for callers that need non-default git environment.
func (g *Git) WorktreeAddExistingBranchWithOptions(path, branch string, opts WorktreeAddOptions) error {
	if err := validateRefArg("branch", branch); err != nil {
		return err
	}
	if err := validateRefArg("path", path); err != nil {
		return err
	}
	if _, err := g.runWorktreeAdd(opts, "worktree", "add", path, branch); err != nil {
		return fmt.Errorf("adding worktree %q on branch %q: %w", path, branch, err)
	}
	return nil
}

func (g *Git) runWorktreeAdd(opts WorktreeAddOptions, args ...string) (string, error) {
	var extraEnv []string
	if opts.SkipLFSSmudge {
		extraEnv = []string{"GIT_LFS_SKIP_SMUDGE=1"}
	}
	return g.runCtxExtraEnv(context.Background(), extraEnv, args...)
}

// BranchDeleteIfMerged deletes a local branch only when git can prove the
// deletion loses nothing, and returns an error when it cannot.
//
// It uses `git branch -d` rather than `-D` deliberately. Rollback paths reach
// here holding a branch an agent may have committed to, and a worktree with
// commits still has a clean status, so a working-tree check cannot see them.
// `-D` would delete the only ref reaching those commits and orphan them; `-d`
// refuses instead, which is the correct outcome for a rollback that would
// otherwise destroy work it did not create.
func (g *Git) BranchDeleteIfMerged(branch string) error {
	if err := validateRefArg("branch", branch); err != nil {
		return err
	}
	if _, err := g.run("branch", "-d", branch); err != nil {
		return fmt.Errorf("deleting branch %q: %w", branch, err)
	}
	return nil
}

// CommonDir returns the absolute path of the repository's common git dir.
// All worktrees of one repository share the same common dir, which makes it
// the repository-identity anchor for worktree verification.
func (g *Git) CommonDir() (string, error) {
	return g.CommonDirCtx(context.Background())
}

// CommonDirCtx is CommonDir bounded by ctx.
func (g *Git) CommonDirCtx(ctx context.Context) (string, error) {
	out, err := g.runCtx(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("resolving git common dir: %w", err)
	}
	common := strings.TrimSpace(out)
	if !filepath.IsAbs(common) {
		common = filepath.Join(g.workDir, common)
	}
	return filepath.Clean(common), nil
}

// GitDir returns the worktree-specific git directory as an absolute path.
// Unlike CommonDir, this identifies one registered worktree and is therefore
// suitable for per-worktree owner metadata.
func (g *Git) GitDir() (string, error) {
	return g.GitDirCtx(context.Background())
}

// GitDirCtx is GitDir bounded by ctx.
func (g *Git) GitDirCtx(ctx context.Context) (string, error) {
	out, err := g.runCtx(ctx, "rev-parse", "--git-dir")
	if err != nil {
		return "", fmt.Errorf("resolving git dir: %w", err)
	}
	dir := strings.TrimSpace(out)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(g.workDir, dir)
	}
	return filepath.Clean(dir), nil
}

// TopLevel returns the absolute path of the working-tree root containing
// the scoped directory.
func (g *Git) TopLevel() (string, error) {
	return g.TopLevelCtx(context.Background())
}

// TopLevelCtx is TopLevel bounded by ctx.
func (g *Git) TopLevelCtx(ctx context.Context) (string, error) {
	out, err := g.runCtx(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("resolving worktree top level: %w", err)
	}
	return filepath.Clean(strings.TrimSpace(out)), nil
}

// HeadSymbolicRef returns the full symbolic ref HEAD points at
// (e.g. "refs/heads/main"). It fails when HEAD is detached.
func (g *Git) HeadSymbolicRef() (string, error) {
	return g.HeadSymbolicRefCtx(context.Background())
}

// HeadSymbolicRefCtx is HeadSymbolicRef bounded by ctx.
func (g *Git) HeadSymbolicRefCtx(ctx context.Context) (string, error) {
	out, err := g.runCtx(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return "", fmt.Errorf("HEAD is not a symbolic ref (detached?): %w", err)
	}
	return strings.TrimSpace(out), nil
}

// isHexObjectID reports whether s is a full git object ID: lowercase hex at
// one of git's two object-format widths (SHA-1 is 40, SHA-256 is 64).
func isHexObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
