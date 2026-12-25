package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/worktree"
)

// installHangingGit puts a git first on PATH that sleeps instead of answering,
// for longer than any deadline these tests pass in. It returns a func that
// puts the real git back.
func installHangingGit(t *testing.T) func() {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("shell-script fake git is not portable to windows")
	}
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte("#!/bin/sh\nexec sleep 10\n"), 0o755); err != nil {
		t.Fatalf("write hanging fake git: %v", err)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+path)
	return func() { t.Setenv("PATH", path) }
}

// verifyDeadlineRequest is pool demand for the work whose managed worktree is
// spec.
func verifyDeadlineRequest(spec *worktree.Spec) SessionRequest {
	return SessionRequest{Template: "worker", Tier: "new", WorkBeadID: spec.BeadID, WorkStoreRef: "rig:r1", WorktreeSpec: spec}
}

// realizeWithProbeDeadline runs one legacy realization of requests with a
// short git probe deadline, and returns the desired set and stderr.
func realizeWithProbeDeadline(t *testing.T, store beads.Store, cfg *config.City, sp *runtime.Fake, cityPath string, requests []SessionRequest) (map[string]TemplateParams, string) {
	t.Helper()
	snapshot, err := loadSessionBeadSnapshot(store)
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	bp := newAgentBuildParams("test-city", cityPath, cfg, sp, time.Now().UTC(), store, &stderr)
	bp.sessionBeads = snapshot
	bp.gitProbeDeadline = 200 * time.Millisecond
	desired := map[string]TemplateParams{}
	realizePoolDesiredSessions(bp, &cfg.Agents[0], PoolDesiredState{Template: "worker", Requests: requests}, desired, &stderr)
	return desired, stderr.String()
}

func requireDeadlineSkip(t *testing.T, stderr string) {
	t.Helper()
	for _, want := range []string{errPoolTriggerWorktreeEvidence.Error(), "git probe did not complete", context.DeadlineExceeded.Error(), "(skipping)"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr, want)
		}
	}
}

// A worktree probe that does not answer is unusable evidence that also reads
// as a missed deadline.
func TestVerifiedPoolTriggerWorkDirBoundsAHangingGit(t *testing.T) {
	spec, _ := liveSeatManagedSpec(t, "gc-a")
	installHangingGit(t)
	bp := &agentBuildParams{gitProbeDeadline: 200 * time.Millisecond}

	_, err := verifiedPoolTriggerWorkDir(bp, &config.Agent{Name: "worker"}, "worker-1", verifyDeadlineRequest(&spec))

	if !errors.Is(err, errPoolTriggerWorktreeEvidence) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want errPoolTriggerWorktreeEvidence and context.DeadlineExceeded", err)
	}
}

// Nil build params verify under the default deadline.
func TestVerifiedPoolTriggerWorkDirNilBuildParamsReportsAMissingWorktree(t *testing.T) {
	spec, path := liveSeatManagedSpec(t, "gc-a")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}

	_, err := verifiedPoolTriggerWorkDir(nil, &config.Agent{Name: "worker"}, "worker-1", verifyDeadlineRequest(&spec))

	if !errors.Is(err, errPoolTriggerWorktreeEvidence) || !errors.Is(err, worktree.ErrWorktreeMissing) {
		t.Fatalf("err = %v, want errPoolTriggerWorktreeEvidence and ErrWorktreeMissing", err)
	}
}

// The bind of a reused seat whose worktree probe hangs skips that seat only:
// realization returns and the other seat stays desired.
func TestLegacyBindSkipsOnlyTheSeatWhoseWorktreeProbeHangs(t *testing.T) {
	spec, path := liveSeatManagedSpec(t, "gc-b")
	cfg := liveSeatAgent(t, 0, 3)
	city := liveSeatCity{store: beads.NewMemStore(), sp: runtime.NewFake(), cityPath: t.TempDir(), cfg: cfg}
	poolDir := cfg.Agents[0].WorkDir
	// The seat already sits in the new work's worktree, so it is re-pointed by
	// the bind itself rather than by live-seat reuse.
	blocked := city.addSeat(t, "worker-1", 1, path, "gc-a")
	healthy := city.addSeat(t, "worker-2", 2, poolDir, "gc-c")
	bound := verifyDeadlineRequest(&spec)
	bound.Tier, bound.SessionBeadID = "resume", blocked
	installHangingGit(t)

	desired, stderr := realizeWithProbeDeadline(t, city.store, cfg, city.sp, city.cityPath, []SessionRequest{
		bound,
		{Template: "worker", Tier: "resume", SessionBeadID: healthy, WorkBeadID: "gc-c"},
	})

	if _, ok := desired["worker-1"]; ok {
		t.Errorf("seat with the hanging probe stayed desired; stderr=%s", stderr)
	}
	if _, ok := desired["worker-2"]; !ok {
		t.Errorf("unaffected seat left desired=%v; stderr=%s", mapKeys(desired), stderr)
	}
	requireDeadlineSkip(t, stderr)
	row, err := city.store.Get(blocked)
	if err != nil {
		t.Fatal(err)
	}
	if got := row.Metadata[beadmeta.TriggerBeadIDMetadataKey]; got != "gc-a" {
		t.Errorf("trigger = %q, want gc-a left unbound", got)
	}
}

// A fresh create whose worktree probe hangs frees its slot for the next
// request, and the next build retries it.
func TestLegacyFreshCreateWithAHangingWorktreeProbeFreesItsSlotAndRetries(t *testing.T) {
	spec, _ := liveSeatManagedSpec(t, "gc-b")
	cfg := liveSeatAgent(t, 0, 3)
	store, sp, cityPath := beads.NewMemStore(), runtime.NewFake(), t.TempDir()
	restoreGit := installHangingGit(t)

	desired, stderr := realizeWithProbeDeadline(t, store, cfg, sp, cityPath, []SessionRequest{
		verifyDeadlineRequest(&spec),
		{Template: "worker", Tier: "new", WorkBeadID: "gc-c"},
	})

	requireDeadlineSkip(t, stderr)
	rows := poolRowsByTrigger(t, store)
	if _, ok := rows["gc-b"]; ok {
		t.Fatalf("a session was created for the unverified work; rows=%v stderr=%s", rows, stderr)
	}
	if got := rows["gc-c"].Metadata["pool_slot"]; got != "1" || len(desired) != 1 {
		t.Fatalf("other request: pool_slot = %q, desired = %v; want the freed slot 1 and one session; stderr=%s", got, mapKeys(desired), stderr)
	}

	restoreGit()
	desired, stderr = realizeWithProbeDeadline(t, store, cfg, sp, cityPath, []SessionRequest{verifyDeadlineRequest(&spec)})

	row, ok := poolRowsByTrigger(t, store)["gc-b"]
	if !ok || len(desired) == 0 {
		t.Fatalf("the next build did not retry: desired=%v stderr=%s", mapKeys(desired), stderr)
	}
	if got := row.Metadata[beadmeta.WorkDirMetadataKey]; got == "" {
		t.Errorf("retried session has no work dir: %v", row.Metadata)
	}
}

// poolRowsByTrigger indexes the store's session rows by their trigger bead.
func poolRowsByTrigger(t *testing.T, store beads.Store) map[string]beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{Type: sessionBeadType})
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]beads.Bead{}
	for _, row := range all {
		rows[row.Metadata[beadmeta.TriggerBeadIDMetadataKey]] = row
	}
	return rows
}
