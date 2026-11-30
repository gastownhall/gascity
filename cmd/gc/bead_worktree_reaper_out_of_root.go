package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/sling"
)

// Why the reaper keeps a worktree outside the rig's .gc/worktrees/<rig>/ root
// before any reap gate runs.
const (
	reapReasonUnattributed      = "unattributed"       // the worktree's name carries no bead ID
	reapReasonLookupFailed      = "lookup failed"      // the rig's store did not return the named bead
	reapReasonOwnershipUnproven = "ownership unproven" // the closed bead's work-dir metadata does not name the worktree
	reapReasonForeignStore      = "foreign store"      // the bead belongs to a rig of another repository
)

// outOfRootVerdict is what the reaper does with one worktree outside the
// rig's .gc/worktrees/<rig>/ root.
type outOfRootVerdict struct {
	ignore bool   // leave the worktree alone without a report
	beadID string // the bead the worktree's name points at, when known
	reason string // non-empty: keep the worktree and report why
	detail string // what produced reason, for the log line only
}

// outOfRootWorktrees classifies, for one rig's reap pass, the worktrees its
// repository registers outside the rig's .gc/worktrees/<rig>/ root, such as
// the $AGENT_HOME/worktrees/<bead> trees the core formulas record in the
// legacy work_dir. A name match never authorizes removing such a tree: the
// closed bead's own work-dir metadata must name it.
type outOfRootWorktrees struct {
	cfg      *config.City
	cityPath string
	wtRoot   string // the city worktree root holding each rig's .gc/worktrees/<rig>/
	rigName  string // the rig whose pass this is
	repos    rigRepos
}

// rigRepos resolves, once per reap run, the repository identity (absolute
// git common dir) of each rig checkout. Rigs whose checkouts share a common
// dir list the same worktrees, and each judges its own.
type rigRepos struct {
	cityPath string
	byRig    map[string]string // rig name -> normalized common dir; "" when unresolved
}

func newRigRepos(cityPath string) rigRepos {
	return rigRepos{cityPath: cityPath, byRig: map[string]string{}}
}

// commonDir returns rig's normalized git common dir, or "" when it cannot be
// resolved.
func (r rigRepos) commonDir(rig *config.Rig) string {
	if dir, ok := r.byRig[rig.Name]; ok {
		return dir
	}
	dir := ""
	if path := resolveCustodyPath(r.cityPath, rig.Path); path != "" {
		if common, err := git.New(path).CommonDir(); err == nil {
			dir = pathutil.NormalizePathForCompare(common)
		}
	}
	r.byRig[rig.Name] = dir
	return dir
}

// shareRepo reports whether rigs a and b are checkouts of one repository. An
// unresolved identity never matches, so the tree is reported, not ignored.
func (r rigRepos) shareRepo(a, b *config.Rig) bool {
	dir := r.commonDir(a)
	return dir != "" && dir == r.commonDir(b)
}

// classify decides what the reaper does with path, looking beads up with get
// in the rig's store. A verdict that neither ignores nor keeps path names
// the closed bead that owns it: a reap candidate.
func (o outOfRootWorktrees) classify(path string, get func(id string) (beads.Bead, error)) outOfRootVerdict {
	if o.sharedCheckout(path) || o.inSiblingRoot(path) {
		return outOfRootVerdict{ignore: true}
	}
	// Attribution reads the leaf only: with no root to bound it, a parent
	// climb could name a bead from any ancestor directory.
	beadID := extractBeadIDFromWorktreeName(o.cfg, filepath.Base(path))
	if beadID == "" {
		return outOfRootVerdict{reason: reapReasonUnattributed}
	}
	if owner := o.prefixRig(beadID); owner != nil {
		if o.repos.shareRepo(o.rig(), owner) {
			return outOfRootVerdict{ignore: true}
		}
		return outOfRootVerdict{beadID: beadID, reason: reapReasonForeignStore, detail: "bead belongs to rig " + owner.Name}
	}
	b, err := get(beadID)
	switch {
	case err != nil:
		return outOfRootVerdict{beadID: beadID, reason: reapReasonLookupFailed, detail: err.Error()}
	case b.Status != "closed":
		return outOfRootVerdict{ignore: true}
	case !beadOwnsWorkDir(b, o.cityPath, path):
		return outOfRootVerdict{beadID: beadID, reason: reapReasonOwnershipUnproven}
	}
	return outOfRootVerdict{beadID: beadID}
}

// rig returns the configured rig whose pass this is.
func (o outOfRootWorktrees) rig() *config.Rig {
	for i := range o.cfg.Rigs {
		if o.cfg.Rigs[i].Name == o.rigName {
			return &o.cfg.Rigs[i]
		}
	}
	return &config.Rig{Name: o.rigName}
}

// prefixRig returns the other rig whose store beadID's prefix routes to, or
// nil when the prefix is this rig's own or no other rig's.
func (o outOfRootWorktrees) prefixRig(beadID string) *config.Rig {
	prefix := sling.BeadPrefixForCity(o.cfg, beadID)
	if prefix == "" || strings.EqualFold(o.rig().EffectivePrefix(), prefix) {
		return nil
	}
	for i := range o.cfg.Rigs {
		rig := &o.cfg.Rigs[i]
		if rig.Name != o.rigName && strings.EqualFold(rig.EffectivePrefix(), prefix) {
			return rig
		}
	}
	return nil
}

// inSiblingRoot reports whether path lies under another rig's
// .gc/worktrees/<rig>/ root while that rig shares this rig's repository:
// that rig's own pass judges it.
func (o outOfRootWorktrees) inSiblingRoot(path string) bool {
	for i := range o.cfg.Rigs {
		rig := &o.cfg.Rigs[i]
		if rig.Name == o.rigName || !pathutil.PathWithin(filepath.Join(o.wtRoot, rig.Name), path) {
			continue
		}
		if o.repos.shareRepo(o.rig(), rig) {
			return true
		}
	}
	return false
}

// sharedCheckout reports whether path is the city, a configured rig checkout,
// or an ancestor of one: trees no bead owns, which the reaper never reports.
func (o outOfRootWorktrees) sharedCheckout(path string) bool {
	if o.cityPath != "" && pathutil.SamePath(o.cityPath, path) {
		return true
	}
	if o.cfg == nil {
		return false
	}
	for _, rig := range o.cfg.Rigs {
		if rigPath := resolveCustodyPath(o.cityPath, rig.Path); rigPath != "" && pathutil.PathWithin(path, rigPath) {
			return true
		}
	}
	return false
}

// protectOutOfRoot lists path in report as kept for v.reason and, when the
// skip is news to skips, logs it and emits bead.worktree.reap_skipped.
func protectOutOfRoot(report *reapReport, skips *reapSkipTracker, rec events.Recorder, stderr io.Writer, v outOfRootVerdict, path, rigName string) {
	if skips.shouldSurface(path, v.reason) {
		owner := "no bead"
		if v.beadID != "" {
			owner = "bead " + v.beadID
		}
		why := v.reason
		if v.detail != "" {
			why += ": " + v.detail
		}
		fmt.Fprintf(stderr, "reapClosedBeadWorktrees: protecting %s (%s: %s)\n", path, owner, why) //nolint:errcheck
		recordReapSkipped(rec, v.beadID, path, rigName, v.reason)
	}
	branch, _ := git.New(path).CurrentBranch()
	report.Protected = append(report.Protected, reapDecision{
		BeadID: v.beadID, Path: path, Rig: rigName, Branch: branch, Reason: v.reason,
	})
}

// beadOwnsWorkDir reports whether b's gc.work_dir, legacy work_dir or
// gc.salvage_work_dir, resolved against cityPath, names path.
func beadOwnsWorkDir(b beads.Bead, cityPath, path string) bool {
	for _, key := range [...]string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey, beadmeta.SalvageWorkDirMetadataKey} {
		raw := strings.TrimSpace(b.Metadata[key])
		if raw == "" || (!filepath.IsAbs(raw) && cityPath == "") {
			continue
		}
		if pathutil.SamePath(resolveCustodyPath(cityPath, raw), path) {
			return true
		}
	}
	return false
}
