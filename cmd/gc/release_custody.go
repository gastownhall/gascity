package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/pathutil"
)

// Why an orphan release left a salvage record on the claim it gave back.
const (
	salvageReasonDirty         = "dirty"         // uncommitted, staged or untracked changes
	salvageReasonUnpublished   = "unpublished"   // HEAD reaches a commit no remote-tracking ref reaches
	salvageReasonIndeterminate = "indeterminate" // the probe could not judge the work dir
)

// releaseCustodyBound bounds the custody probes of one release; tests
// shrink it.
var releaseCustodyBound = 5 * time.Second

// salvageRecord is one work dir an orphan release gave back at risk.
type salvageRecord struct {
	path   string // absolute work dir, as stamped in gc.salvage_work_dir
	reason string // salvageReason*
	detail string // why an indeterminate probe could not judge path
}

// custodyCheckouts are the shared checkouts a custody probe never judges: a
// work dir inside the city or a rig checkout is the shared tree, not the
// claim's own worktree, so its state says nothing about the claim's work.
type custodyCheckouts []string

// custodyCheckoutsFor lists the city path and every configured rig path,
// rig paths resolved against cityPath.
func custodyCheckoutsFor(cityPath string, cfg *config.City) custodyCheckouts {
	var out custodyCheckouts
	if cityPath != "" {
		out = append(out, cityPath)
	}
	if cfg == nil {
		return out
	}
	for _, rig := range cfg.Rigs {
		if path := resolveCustodyPath(cityPath, rig.Path); path != "" {
			out = append(out, path)
		}
	}
	return out
}

// releaseCustodyProbeFn judges one work dir; tests replace it. ok=false means
// path holds nothing a release must record.
var releaseCustodyProbeFn = probeWorkDirCustody

// Why an indeterminate record has no probe verdict.
const (
	custodyDetailBudgetSpent = "custody probe budget spent before this work dir"
	custodyDetailPastBound   = "custody probe ran past its bound"
)

// custodyBudget is the custody probe time the releases of one sweep share.
// Its first probe starts it; once spent, later work dirs are stamped
// indeterminate without a probe. A nil budget gives each release its own.
type custodyBudget struct {
	until time.Time
}

// deadline starts the budget at now when it has not started, and returns
// its end, capped by the release's own deadline when it has one.
func (b *custodyBudget) deadline(now, releaseDeadline time.Time) time.Time {
	until := now.Add(releaseCustodyBound)
	if b != nil {
		if b.until.IsZero() {
			b.until = until
		}
		until = b.until
	}
	if !releaseDeadline.IsZero() && releaseDeadline.Before(until) {
		until = releaseDeadline
	}
	return until
}

// releaseCustodyUntil runs releaseCustody under a deadline of until.
func releaseCustodyUntil(until time.Time, b beads.Bead, cityPath string, checkouts custodyCheckouts) []salvageRecord {
	ctx, cancel := context.WithDeadline(context.Background(), until)
	defer cancel()
	return releaseCustody(ctx, b, cityPath, checkouts)
}

// releaseCustody probes each distinct work dir b names, gc.work_dir first,
// then the legacy work_dir, and returns the ones at risk in that order. A
// work dir reached after ctx is done is stamped indeterminate unprobed.
func releaseCustody(ctx context.Context, b beads.Bead, cityPath string, checkouts custodyCheckouts) []salvageRecord {
	var out []salvageRecord
	seen := map[string]bool{}
	for _, key := range []string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey} {
		raw := strings.TrimSpace(b.Metadata[key])
		if raw == "" {
			continue
		}
		if !filepath.IsAbs(raw) && cityPath == "" {
			out = append(out, salvageRecord{path: raw, reason: salvageReasonIndeterminate, detail: "relative work dir with no city path"})
			continue
		}
		path := resolveCustodyPath(cityPath, raw)
		norm := pathutil.NormalizePathForCompare(path)
		if seen[norm] {
			continue
		}
		seen[norm] = true
		if ctx.Err() != nil {
			out = append(out, salvageRecord{path: path, reason: salvageReasonIndeterminate, detail: custodyDetailBudgetSpent})
			continue
		}
		if rec, ok := probeWorkDirWithin(ctx, path, checkouts); ok {
			out = append(out, rec)
		}
	}
	return out
}

// probeWorkDirWithin runs the custody probe and stops waiting for it when
// ctx is done: a probe that has not answered by then, or that answered
// nothing at risk only because ctx ended, leaves the work dir
// indeterminate. A probe that ignores ctx runs on in the background, but the
// release no longer waits on it.
func probeWorkDirWithin(ctx context.Context, path string, checkouts custodyCheckouts) (salvageRecord, bool) {
	type verdict struct {
		rec salvageRecord
		ok  bool
	}
	done := make(chan verdict, 1)
	probe := releaseCustodyProbeFn
	go func() {
		rec, ok := probe(ctx, path, checkouts)
		done <- verdict{rec, ok}
	}()
	pastBound := salvageRecord{path: path, reason: salvageReasonIndeterminate, detail: custodyDetailPastBound}
	select {
	case v := <-done:
		if !v.ok && ctx.Err() != nil {
			return pastBound, true
		}
		return v.rec, v.ok
	case <-ctx.Done():
		return pastBound, true
	}
}

// resolveCustodyPath resolves a work dir against cityPath: an absolute path
// is cleaned, a relative one joined to cityPath.
func resolveCustodyPath(cityPath, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return filepath.Join(cityPath, raw)
}

// probeWorkDirCustody judges whether path holds work a release would strand.
// A missing path, a path outside any repository, and a path inside a shared
// checkout hold nothing of the claim's. A path that is not its repository's
// top level is a subdirectory of a tree the claim does not name, so it is not
// judged clean. It reads local state only and never fetches.
func probeWorkDirCustody(ctx context.Context, path string, checkouts custodyCheckouts) (salvageRecord, bool) {
	indeterminate := func(detail string) (salvageRecord, bool) {
		return salvageRecord{path: path, reason: salvageReasonIndeterminate, detail: detail}, true
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return salvageRecord{}, false
	case err != nil:
		return indeterminate(err.Error())
	case !info.IsDir():
		return salvageRecord{}, false
	}
	g := git.New(path)
	top, err := g.ToplevelCtx(ctx)
	switch {
	case errors.Is(err, git.ErrNotRepository):
		return salvageRecord{}, false
	case err != nil:
		return indeterminate(err.Error())
	}
	for _, shared := range checkouts {
		if pathutil.PathWithin(top, shared) {
			return salvageRecord{}, false
		}
	}
	if !pathutil.SamePath(top, path) {
		return indeterminate("inside " + top)
	}
	dirty, err := g.HasUncommittedWorkCtx(ctx)
	switch {
	case err != nil:
		return indeterminate(err.Error())
	case dirty:
		return salvageRecord{path: path, reason: salvageReasonDirty}, true
	}
	unpublished, err := g.HasUnpublishedHeadCtx(ctx)
	switch {
	case err != nil:
		return indeterminate(err.Error())
	case unpublished:
		return salvageRecord{path: path, reason: salvageReasonUnpublished}, true
	}
	return salvageRecord{}, false
}

// salvageStampMetadata is the custody stamp a release writes with the claim
// it gives back: nil when nothing is at risk. It names the first record's
// path; every record is also an event.
func salvageStampMetadata(records []salvageRecord) map[string]string {
	if len(records) == 0 {
		return nil
	}
	return map[string]string{
		beadmeta.SalvageRequiredMetadataKey: "1",
		beadmeta.SalvageWorkDirMetadataKey:  records[0].path,
	}
}

// recordSalvageRequired emits one bead.worktree.salvage_required event per
// record of a claim an orphan release gave back.
func recordSalvageRequired(rec events.Recorder, beadID string, records []salvageRecord, now time.Time) {
	for _, r := range records {
		raw, err := json.Marshal(events.BeadWorktreeSalvageRequiredPayload{
			BeadID: beadID,
			Path:   r.path,
			Reason: r.reason,
			Detail: r.detail,
		})
		if err != nil {
			log.Printf("recordSalvageRequired: encoding payload for %s: %v", beadID, err)
			continue
		}
		rec.Record(events.Event{
			Type:    events.BeadWorktreeSalvageRequired,
			Ts:      now.UTC(),
			Actor:   "gc",
			Subject: beadID,
			Message: "released " + beadID + " with " + r.reason + " work dir " + r.path + "; salvage it before reuse",
			Payload: raw,
		})
	}
}
