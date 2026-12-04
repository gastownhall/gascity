package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// Releasing a dead holder's claim must still release the bead, but when the
// bead's gc.work_dir holds unpublished work (commits reachable from no origin
// ref and an uncommitted change) the release must record that custody was
// dropped: gc.salvage_required=1 on the bead (issue #5760, AC1).
func TestReleaseOrphanedPoolAssignments_StampsSalvageRequiredForUnpublishedWorktree(t *testing.T) {
	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q")
	runGit(t, workDir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "unpushed work")
	if err := os.WriteFile(filepath.Join(workDir, "dirty.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}

	sessionStore := beads.NewMemStore()
	workStore := beads.NewMemStore()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}

	work := seedHumanLabelSweepWork(t, workStore, "pool work with an unpublished worktree", "alice", "in_progress")
	if err := workStore.SetMetadata(work.ID, beadmeta.WorkDirMetadataKey, workDir); err != nil {
		t.Fatalf("set work_dir: %v", err)
	}
	work, err := workStore.Get(work.ID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}

	released := releaseOrphanedPoolAssignments(
		workStore,
		beads.SessionStore{Store: sessionStore},
		cfg,
		"",
		nil,
		[]beads.Bead{work},
		[]beads.Store{workStore},
		nil, nil, nil, nil, nil,
	)
	if len(released) != 1 || released[0].ID != work.ID {
		t.Fatalf("released = %v, want [%s]: release must not be held hostage to worktree custody", released, work.ID)
	}
	got, err := workStore.Get(work.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Assignee != "" {
		t.Fatalf("assignee = %q, want released", got.Assignee)
	}
	if got.Metadata["gc.salvage_required"] != "1" {
		t.Fatalf("gc.salvage_required = %q, want \"1\": released bead's work_dir %s holds unpushed commits and uncommitted changes, but the release left no custody record (metadata %v)", got.Metadata["gc.salvage_required"], workDir, got.Metadata)
	}
}
