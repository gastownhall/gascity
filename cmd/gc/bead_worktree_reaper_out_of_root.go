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
)

// Why the reaper keeps a worktree outside the rig's .gc/worktrees/<rig>/ root
// before any reap gate runs.
const (
	reapReasonUnattributed = "unattributed" // the worktree's name carries no bead ID
)

// outOfRootWorktrees classifies, for one rig's reap pass, the worktrees its
// repository registers outside the rig's .gc/worktrees/<rig>/ root, such as
// the $AGENT_HOME/worktrees/<bead> trees the core formulas record in the
// legacy work_dir. A name match never authorizes removing such a tree: the
// closed bead's own work-dir metadata must name it.
type outOfRootWorktrees struct {
	cfg      *config.City
	cityPath string
}

// classify decides what the reaper does with path, looking beads up with get
// in the rig's store. ok is false when the reaper leaves path alone without
// a report; a non-empty reason means it keeps path and reports why;
// otherwise beadID is the closed bead that owns path, a reap candidate.
func (o outOfRootWorktrees) classify(path string, get func(id string) (beads.Bead, error)) (beadID, reason string, ok bool) {
	if o.sharedCheckout(path) {
		return "", "", false
	}
	// Attribution reads the leaf only: with no root to bound it, a parent
	// climb could name a bead from any ancestor directory.
	beadID = extractBeadIDFromWorktreeName(o.cfg, filepath.Base(path))
	if beadID == "" {
		return "", reapReasonUnattributed, true
	}
	b, err := get(beadID)
	if err != nil || b.Status != "closed" {
		return "", "", false
	}
	if !beadOwnsWorkDir(b, o.cityPath, path) {
		return "", "", false
	}
	return beadID, "", true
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

// reportProtected lists d in report as kept and, when the skip is news to
// skips, logs it and emits bead.worktree.reap_skipped.
func reportProtected(report *reapReport, skips *reapSkipTracker, rec events.Recorder, stderr io.Writer, d reapDecision) {
	if skips.shouldSurface(d.Path, d.Reason) {
		owner := "no bead"
		if d.BeadID != "" {
			owner = "bead " + d.BeadID
		}
		fmt.Fprintf(stderr, "reapClosedBeadWorktrees: protecting %s (%s: %s)\n", d.Path, owner, d.Reason) //nolint:errcheck
		recordReapSkipped(rec, d.BeadID, d.Path, d.Rig, d.Reason)
	}
	report.Protected = append(report.Protected, d)
}

// protectOutOfRoot keeps path for reason, recording the branch it holds.
func protectOutOfRoot(report *reapReport, skips *reapSkipTracker, rec events.Recorder, stderr io.Writer, beadID, path, rigName, reason string) {
	branch, _ := git.New(path).CurrentBranch()
	reportProtected(report, skips, rec, stderr, reapDecision{BeadID: beadID, Path: path, Rig: rigName, Branch: branch, Reason: reason})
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
