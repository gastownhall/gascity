package main

import (
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/pathutil"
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

// classify returns the closed bead that owns path, looked up with get in the
// rig's store, when path is a reap candidate; ok is false when the reaper
// must leave path alone.
func (o outOfRootWorktrees) classify(path string, get func(id string) (beads.Bead, error)) (beadID string, ok bool) {
	// Attribution reads the leaf only: with no root to bound it, a parent
	// climb could name a bead from any ancestor directory.
	beadID = extractBeadIDFromWorktreeName(o.cfg, filepath.Base(path))
	if beadID == "" {
		return "", false
	}
	b, err := get(beadID)
	if err != nil || b.Status != "closed" {
		return "", false
	}
	if !beadOwnsWorkDir(b, o.cityPath, path) {
		return "", false
	}
	return beadID, true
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
