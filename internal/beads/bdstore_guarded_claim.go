package beads

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// WithBdStoreBeadsDir names the .beads directory the store's bd subprocesses
// are pinned to (the BEADS_DIR its runner exports), so the store judges its
// backend from the workspace bd will actually open rather than from the
// directory it runs in. A claim runs in the session's work directory, which
// may hold no .beads of its own. Empty leaves the store to bd's own discovery
// from its directory.
func WithBdStoreBeadsDir(beadsDir string) BdStoreOption {
	return func(s *BdStore) {
		s.beadsDir = strings.TrimSpace(beadsDir)
	}
}

// ClaimFor claims id for assignee.
//
// On a scope bd serves over http (`bd connect`, backend "http") it claims by
// guarded assignment (guarded_claim.go, D38):
//
//	bd update --json <id> --status in_progress --assignee <assignee> --if-status open --if-assignee ''
//
// retried once with --if-assignee <assignee> for a bead slung to assignee. The
// assignee rides in the nested patch, which the hosted gateway does not stamp,
// where `bd update --claim` would store the developer's verified subject as
// the holder of every agent's claim. A bd without the guard flags is
// ErrConditionalWriteUnsupported (never a blind `--claim`).
//
// A won claim returns the row the landed write printed (`bd update --json`),
// as Claim returns the row `bd update --claim --json` printed, so no second bd
// read stands between the committed claim and its caller: a read that failed
// there would report a claim that committed as an error, and the hook would
// skip a bead this session now holds. Only output that does not parse falls
// back to a read.
//
// On every other scope it is Claim(id), byte for byte: it claims as the bd
// subprocess's BEADS_ACTOR, so callers construct the store with that set to
// assignee.
func (s *BdStore) ClaimFor(id, assignee string) (Bead, bool, error) {
	if !s.servedOverHTTP() {
		return s.Claim(id)
	}
	opts := claimAssignmentOpts(assignee)
	assign := func(expectedAssignee string) (Bead, bool, error) {
		return s.updateIfAssignment(id, "open", expectedAssignee, opts)
	}
	return claimByGuardedAssignment(id, assignee, assign, s.Get)
}

// servedOverHTTP reports whether the workspace this store's bd opens is an
// http workspace (its metadata names backend "http").
func (s *BdStore) servedOverHTTP() bool {
	if s == nil {
		return false
	}
	return bdWorkspaceSelectsHTTPBackend(s.dir, s.beadsDir)
}

// bdWorkspaceSelectsHTTPBackend resolves the .beads directory bd would open
// and reports whether its metadata names the http backend. beadsDir (an
// explicit BEADS_DIR) wins; otherwise bd's discovery is followed: the nearest
// .beads at or above dir, through its redirect file when it has one. An
// unreadable or absent workspace is not http, which leaves the caller on bd's
// own claim.
func bdWorkspaceSelectsHTTPBackend(dir, beadsDir string) bool {
	if beadsDir == "" {
		beadsDir = nearestBeadsDir(dir)
	}
	if beadsDir == "" {
		return false
	}
	beadsDir = followBeadsRedirect(beadsDir)
	backend, ok, err := contract.ReadMetadataBackend(fsys.OSFS{}, filepath.Join(beadsDir, "metadata.json"))
	return err == nil && ok && contract.IsHTTPBackend(backend)
}

// nearestBeadsDir returns the first .beads directory at or above dir, or "".
func nearestBeadsDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for current := abs; ; current = filepath.Dir(current) {
		candidate := filepath.Join(current, ".beads")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
		if parent := filepath.Dir(current); parent == current {
			return ""
		}
	}
}

// followBeadsRedirect follows one .beads/redirect hop (a worktree's pointer at
// the workspace it shares) the way bd reads it: the first line that is neither
// blank nor a # comment, a relative target read against the directory holding
// .beads, and a target that is not a directory ignored.
func followBeadsRedirect(beadsDir string) string {
	raw, err := os.ReadFile(filepath.Join(beadsDir, "redirect"))
	if err != nil {
		return beadsDir
	}
	target := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			target = line
			break
		}
	}
	if target == "" {
		return beadsDir
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(beadsDir), target)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return beadsDir
	}
	return filepath.Clean(target)
}
