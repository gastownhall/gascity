package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/pathutil"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/worktree"
)

// gitProbe is the slice of internal/git.Git used by the worker-dir
// auto-prune path. Defined as an interface so tests can inject a fake
// without standing up real git worktrees.
type gitProbe interface {
	IsRepo() bool
	GitDir() (string, error)
	CurrentBranch() (string, error)
	HasUncommittedWork() bool
	WorktreeList() ([]git.Worktree, error)
	HasUnpushedCommitsResult() (bool, error)
	StatusPorcelain() (string, error)
	WorktreeRemove(path string, force bool) error
}

// newGitProbe returns a gitProbe scoped to the given directory. Indirected
// through a package-level var so tests can stub the git invocations.
var newGitProbe = func(workDir string) gitProbe { return git.New(workDir) }

// managedWorktreeRefusal reports why the prune must leave the worktree gp
// probes, or "" when the worktree is the closing session's own. A worktree
// whose private git directory holds the provenance a completed
// `gc worktree ensure` published is a managed worktree: the provenance names
// the one owner that provisioned it, and only that owner removes it, through
// `gc worktree cleanup` with the attempt id that created it. A closing
// session is never that owner, even when the controller started it inside the
// worktree because its work bead names one (verifiedPoolTriggerWorkDir). Only
// a record that does not exist makes the worktree the session's; a git dir or
// record that cannot be read keeps the worktree.
func managedWorktreeRefusal(gp gitProbe) string {
	gitDir, err := gp.GitDir()
	if err != nil {
		return fmt.Sprintf("cannot read its worktree provenance: %v", err)
	}
	provenance, err := worktree.ReadProvenanceAt(gitDir)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		return fmt.Sprintf("cannot read its worktree provenance: %v", err)
	}
	return fmt.Sprintf("managed worktree of bead %s owned by %q; only its owner removes it (gc worktree cleanup)", provenance.BeadID, provenance.Owner)
}

// nestedWorktreeRefusal checks registrations and nested Git metadata. Ignored
// checkouts are invisible to git status; registrations may outlive their paths.
// Failure to inspect either also keeps the home.
func nestedWorktreeRefusal(gp gitProbe, workerDir string) error {
	worktrees, err := gp.WorktreeList()
	if err != nil {
		return fmt.Errorf("listing worktrees: %w", err)
	}
	for _, wt := range worktrees {
		rel, relErr := filepath.Rel(workerDir, wt.Path)
		lexicallyNested := relErr == nil && rel != "." && !pathutil.IsOutsideDir(rel)
		if lexicallyNested || (!pathutil.SamePath(workerDir, wt.Path) && pathutil.PathWithin(workerDir, wt.Path)) {
			return fmt.Errorf("registered nested worktree %s", wt.Path)
		}
	}
	return filepath.WalkDir(workerDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("scanning %s: %w", path, err)
		}
		if path == workerDir || entry.Name() != ".git" {
			return nil
		}
		if filepath.Dir(path) == workerDir {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		return fmt.Errorf("nested git metadata at %s", path)
	})
}

// Reason codes recorded in a .worktree-stale marker's reason= header field
// by writeWorktreeStaleMarker; these are the worker_dir-reclaim gates.
const (
	worktreeStaleReasonUncommittedWork = "uncommitted-work"
	worktreeStaleReasonUnpushedCommits = "unpushed-commits"
	worktreeStaleReasonNestedWorktree  = "nested-worktree"
)

// writeWorktreeStaleMarker records why workerDir was left in place instead of
// pruned, so cleanupClosedBeadAgentHomeWorktrees (agent_home_worktree_cleanup.go)
// can later detect when it's safe to reclaim. Best-effort: write failures are
// logged but never alter the caller's control flow.
//
// The marker is a machine-readable header (branch=, worktree=, reason=,
// blocking=, at=, written-by=) census/recovery tooling can grep, followed by
// a blank line and self-contained prose for whoever finds the marker next.
func writeWorktreeStaleMarker(gp gitProbe, workerDir, reason string, stderr io.Writer) {
	branch, err := gp.CurrentBranch()
	if err != nil {
		branch = ""
	}
	var dirty string
	if reason == worktreeStaleReasonUncommittedWork {
		status, statusErr := gp.StatusPorcelain()
		if statusErr != nil {
			// The marker is still worth writing without the listing.
			fmt.Fprintf(stderr, "session reconciler: reading git status for %s marker in %s: %v\n", worktreeStaleFileName, workerDir, statusErr) //nolint:errcheck
		} else {
			dirty = status
		}
	}
	// blocking=no: the reconciler declined to prune an already-closed
	// worktree. It does not stop the live agent still working in it.
	header := fmt.Sprintf("branch=%s\nworktree=%s\nreason=%s\nblocking=no\nat=%s\nwritten-by=session-reconciler\n\n",
		branch, workerDir, reason, time.Now().UTC().Format(time.RFC3339))
	content := header + worktreeStaleGuidance(reason, dirty)
	if err := writeFileReplacing(filepath.Join(workerDir, worktreeStaleFileName), []byte(content)); err != nil {
		fmt.Fprintf(stderr, "session reconciler: writing %s marker for %s: %v\n", worktreeStaleFileName, workerDir, err) //nolint:errcheck
	}
}

// writeFileReplacing writes data to path through a temp file in the same
// directory and renames it into place, so a reader never sees a torn file
// and a symlink planted at path is replaced rather than followed.
func writeFileReplacing(path string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// worktreeStaleGuidance returns the self-contained WHAT HAPPENED / WHAT TO
// DO / NEVER prose for a .worktree-stale marker. An agent recovering
// from a marker reads this text and nothing else, so every reason code —
// including one this function doesn't recognize — must produce guidance
// rather than leave the reader with nothing. Commands are written bare
// (no "git -C"), since the reader is standing in the worktree the marker
// lives in. The prune that writes these markers is attempted once, when the
// session bead closes, and nothing re-enters it afterwards, so the guidance
// must not promise an automatic retry: it states what was found, how to
// resolve it, that the marker is advisory (blocking=no), and that nothing
// re-checks it, so the reader removes it once resolved.
func worktreeStaleGuidance(reason, dirtyPaths string) string {
	switch reason {
	case worktreeStaleReasonUncommittedWork:
		return fmt.Sprintf(`WHAT HAPPENED
  This worktree still has uncommitted changes, so the session reconciler
  left it in place instead of removing it. Nothing was discarded. This
  marker is advisory (blocking=no): it does not stop you working here.
%s
WHAT TO DO
  1. Look before you touch anything. These changes may belong to an
     earlier session, not to you:
       git status --porcelain
       git diff
  2. Keep what is worth keeping by naming its paths (git prints paths
     with special characters in quotes):
       git add <path>... && git commit -m "..."
  3. Discard only changes you are sure are yours and do not need, one
     named path at a time:
       git restore <path>
     "??" entries are untracked: git restore leaves them alone. Commit one
     by naming it (git add <path>), or delete it by name (rm <path>) once
     you are sure it is yours.
  4. When nothing other than this marker is left dirty (the marker
     itself shows as ?? .worktree-stale), remove it. The session
     reconciler does not re-check it, so it stays until you do:
       rm .worktree-stale

NEVER
  Do not delete this worktree by hand with rm -rf. That destroys
  uncommitted work before you've had a chance to look at it.
  Do not run git restore ., git reset --hard or git clean here. They
  discard everything at once, and the changes may belong to an
  earlier session.
`, formatDirtyBlock(dirtyPaths))

	case worktreeStaleReasonUnpushedCommits:
		return `WHAT HAPPENED
  This worktree has commits that haven't been pushed to origin, so the
  session reconciler left it in place instead of removing it. Nothing
  was discarded. This marker is advisory (blocking=no): it does not stop
  you working here.

WHAT TO DO
  1. See what hasn't been pushed:
       git log HEAD --oneline --not --remotes
  2. Push the branch so the commits are safe on the remote. Do not add
     -u: a role or session branch must never gain an upstream.
       git push origin HEAD
     If this rig has no origin, or this branch must not be pushed,
     cherry-pick the commits onto the feature branch that owns the work,
     or sling the work to the agent that does.
  3. Once the commits are safe, remove this marker. The session
     reconciler does not re-check it, so it stays until you do:
       rm .worktree-stale

NEVER
  Do not delete this worktree by hand with rm -rf. That destroys commits
  that exist nowhere else.
`

	default:
		return fmt.Sprintf(`WHAT HAPPENED
  The session reconciler left this worktree marked as needing attention,
  with reason=%s. Nothing was discarded -- these markers never remove
  work on their own. This marker is advisory (blocking=no): it does not
  stop you working here.

WHAT TO DO
  1. Inspect the state before changing anything:
       git status
       git log --oneline -5
  2. Once you understand what's blocking cleanup, resolve it.
  3. Then remove this marker. The session reconciler does not re-check
     it, so it stays until you do:
       rm .worktree-stale

NEVER
  Do not delete this worktree by hand with rm -rf, and do not run
  git reset --hard to force past this without understanding why it's
  here.
`, reason)
	}
}

// maxDirtyPathsListed bounds the dirty-path listing in a marker: agents read
// the whole marker at session start.
const maxDirtyPathsListed = 50

// formatDirtyBlock renders git status --porcelain output as the marker's
// "Dirty paths" section, or "" when there is nothing to list. Each entry
// keeps its two-column status code (TrimRight, not TrimSpace, so " M" and
// "M " stay distinguishable), the list is capped at maxDirtyPathsListed, and
// a legend explains the codes.
func formatDirtyBlock(dirtyPaths string) string {
	trimmed := strings.TrimRight(dirtyPaths, "\n")
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	var b strings.Builder
	b.WriteString("\nDirty paths:\n")
	for i, line := range lines {
		if i == maxDirtyPathsListed {
			fmt.Fprintf(&b, "  ... and %d more; run git status --porcelain\n", len(lines)-maxDirtyPathsListed)
			break
		}
		b.WriteString("  ")
		b.WriteString(strings.TrimRight(line, " \t\r"))
		b.WriteString("\n")
	}
	b.WriteString("  Codes: ?? untracked, first letter staged, second letter unstaged (M modified,\n" +
		"  A added, D deleted). The first entry may be missing its leading space.\n")
	return b.String()
}

// pruneAgentHomeWorktreeIfSafe removes the worktree at the closed session's
// worker_dir, after applying doctor's NestedWorktreePruneCheck safety gates
// minus its repo-global stash probe (refs/stash is shared across worktrees
// and survives `git worktree remove`; ga-pyp2oh). Returns true when the
// removal actually happened.
//
// The decision is mechanical, never role-coupled: any pool-managed agent
// worktree that lives under the configured worktrees root
// (workdir.WorktreesRoot), is a git worktree no provisioner owns, and
// probes clean is safe to reclaim. Pool sessions are transient by design —
// their own worktrees were never meant to outlive the session bead.
//
// No-op when:
//   - cfg.Daemon.AutoPruneWorkerDir is false
//   - the session bead has no worker_dir metadata
//   - the worker_dir does not live under the configured worktrees root
//     (workdir.WorktreesRoot)
//   - the worker_dir is missing on disk or has no .git pointer
//   - the worker_dir is a managed worktree, or its provenance cannot be read
//     (managedWorktreeRefusal)
//   - a nested worktree or Git metadata exists, or its safety scan fails
//   - the worktree has uncommitted changes or unpushed commits
//   - the rig that owns the session cannot be resolved to a filesystem path
//
// Removal failures are logged but never surfaced — an orphaned worktree
// still shows up via `gc doctor` later, which is the operator's existing
// reclaim path.
func pruneAgentHomeWorktreeIfSafe(session beads.Bead, cityPath string, cfg *config.City, stderr io.Writer) bool {
	if cfg == nil || !cfg.Daemon.AutoPruneWorkerDirEnabled() {
		return false
	}
	workerDir := strings.TrimSpace(contract.WorkerDirFromMetadata(session.Metadata))
	if workerDir == "" {
		return false
	}
	if !filepath.IsAbs(workerDir) {
		return false
	}

	wtRoot := workdir.WorktreesRoot(cityPath)
	if !pathutil.PathWithin(wtRoot, workerDir) || pathutil.SamePath(wtRoot, workerDir) {
		return false
	}

	if _, err := os.Stat(filepath.Join(workerDir, ".git")); err != nil {
		// Already gone, or never a worktree — nothing to do.
		return false
	}

	gp := newGitProbe(workerDir)
	if !gp.IsRepo() {
		return false
	}
	if reason := managedWorktreeRefusal(gp); reason != "" {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: %s\n", workerDir, reason) //nolint:errcheck
		return false
	}
	if err := nestedWorktreeRefusal(gp, workerDir); err != nil {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: %v\n", workerDir, err) //nolint:errcheck
		writeWorktreeStaleMarker(gp, workerDir, worktreeStaleReasonNestedWorktree, stderr)
		return false
	}
	if gp.HasUncommittedWork() {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: has uncommitted changes\n", workerDir) //nolint:errcheck
		writeWorktreeStaleMarker(gp, workerDir, worktreeStaleReasonUncommittedWork, stderr)
		return false
	}
	hasUnpushed, err := gp.HasUnpushedCommitsResult()
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: unpushed probe failed: %v\n", workerDir, err) //nolint:errcheck
		return false
	}
	if hasUnpushed {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: has unpushed commits\n", workerDir) //nolint:errcheck
		writeWorktreeStaleMarker(gp, workerDir, worktreeStaleReasonUnpushedCommits, stderr)
		return false
	}

	// Run `git worktree remove` from the rig root rather than from the
	// worktree being removed: git refuses to remove a worktree whose path
	// equals cwd in some configurations, and operating from cwd of a
	// directory we are about to delete is fragile in general.
	rigRoot := lookupRigRootForSession(session, cfg)
	if rigRoot == "" {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: rig path unresolved\n", workerDir) //nolint:errcheck
		return false
	}
	if err := newGitProbe(rigRoot).WorktreeRemove(workerDir, true); err != nil {
		fmt.Fprintf(stderr, "session reconciler: pruning worker_dir %s: %v\n", workerDir, err) //nolint:errcheck
		return false
	}
	fmt.Fprintf(stderr, "session reconciler: pruned worker_dir %s (session %s)\n", workerDir, session.Metadata["session_name"]) //nolint:errcheck
	return true
}

// pruneAgentHomeWorktreeIfSafeInfo is the session.Info form of
// pruneAgentHomeWorktreeIfSafe: the worker_dir read routes through
// session.WorkerDirFromInfo (the canonical→legacy Info fallback equivalent to
// contract.WorkerDirFromMetadata), the rig-root lookup reads Info.Template via
// lookupRigRootForSessionInfo, and the log line reads Info.SessionNameMetadata —
// every safety gate and the removal itself are unchanged. Byte-identical to the
// raw form, which survives for its test callers.
func pruneAgentHomeWorktreeIfSafeInfo(info sessionpkg.Info, cityPath string, cfg *config.City, stderr io.Writer) {
	if cfg == nil || !cfg.Daemon.AutoPruneWorkerDirEnabled() {
		return
	}
	workerDir := strings.TrimSpace(sessionpkg.WorkerDirFromInfo(info))
	if workerDir == "" {
		return
	}
	if !filepath.IsAbs(workerDir) {
		return
	}

	wtRoot := workdir.WorktreesRoot(cityPath)
	if !pathutil.PathWithin(wtRoot, workerDir) || pathutil.SamePath(wtRoot, workerDir) {
		return
	}

	if _, err := os.Stat(filepath.Join(workerDir, ".git")); err != nil {
		return
	}

	gp := newGitProbe(workerDir)
	if !gp.IsRepo() {
		return
	}
	if reason := managedWorktreeRefusal(gp); reason != "" {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: %s\n", workerDir, reason) //nolint:errcheck
		return
	}
	if err := nestedWorktreeRefusal(gp, workerDir); err != nil {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: %v\n", workerDir, err) //nolint:errcheck
		writeWorktreeStaleMarker(gp, workerDir, worktreeStaleReasonNestedWorktree, stderr)
		return
	}
	if gp.HasUncommittedWork() {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: has uncommitted changes\n", workerDir) //nolint:errcheck
		writeWorktreeStaleMarker(gp, workerDir, worktreeStaleReasonUncommittedWork, stderr)
		return
	}
	hasUnpushed, err := gp.HasUnpushedCommitsResult()
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: unpushed probe failed: %v\n", workerDir, err) //nolint:errcheck
		return
	}
	if hasUnpushed {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: has unpushed commits\n", workerDir) //nolint:errcheck
		writeWorktreeStaleMarker(gp, workerDir, worktreeStaleReasonUnpushedCommits, stderr)
		return
	}

	rigRoot := lookupRigRootForSessionInfo(info, cfg)
	if rigRoot == "" {
		fmt.Fprintf(stderr, "session reconciler: not pruning worker_dir %s: rig path unresolved\n", workerDir) //nolint:errcheck
		return
	}
	if err := newGitProbe(rigRoot).WorktreeRemove(workerDir, true); err != nil {
		fmt.Fprintf(stderr, "session reconciler: pruning worker_dir %s: %v\n", workerDir, err) //nolint:errcheck
		return
	}
	fmt.Fprintf(stderr, "session reconciler: pruned worker_dir %s (session %s)\n", workerDir, info.SessionNameMetadata) //nolint:errcheck
}

// lookupRigRootForSession returns the filesystem path of the rig that owns
// the given session bead, derived from the qualified template metadata
// ("<rig>/<template>"). Returns "" when the rig cannot be identified or
// has no configured path.
func lookupRigRootForSession(session beads.Bead, cfg *config.City) string {
	qt := strings.TrimSpace(session.Metadata["template"])
	slash := strings.IndexByte(qt, '/')
	if slash <= 0 {
		return ""
	}
	rigName := qt[:slash]
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name == rigName {
			return strings.TrimSpace(cfg.Rigs[i].Path)
		}
	}
	return ""
}

// lookupRigRootForSessionInfo is the session.Info form of
// lookupRigRootForSession: it reads the qualified template off Info.Template (the
// verbatim raw mirror of b.Metadata["template"]), so the rig resolution is
// byte-identical to the raw form.
func lookupRigRootForSessionInfo(info sessionpkg.Info, cfg *config.City) string {
	qt := strings.TrimSpace(info.Template)
	slash := strings.IndexByte(qt, '/')
	if slash <= 0 {
		return ""
	}
	rigName := qt[:slash]
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name == rigName {
			return strings.TrimSpace(cfg.Rigs[i].Path)
		}
	}
	return ""
}
