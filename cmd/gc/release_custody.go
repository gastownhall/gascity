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

// releaseCustodyBound is the custody probe time of one sweep (custodyBudget),
// or of one release that has no budget; tests shrink it.
var releaseCustodyBound = 5 * time.Second

// salvageRecord is one work dir an orphan release gave back at risk.
type salvageRecord struct {
	path   string // absolute work dir, as stamped in gc.salvage_work_dir
	reason string // salvageReason*
	detail string // why an indeterminate probe could not judge path
	// carried marks the claim's own gc.salvage_work_dir, still at risk: the
	// release that stamped it announced it, so this release keeps it as the
	// locator and announces only the work dirs it newly found at risk.
	carried bool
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

// releaseCustodyIdentityFn resolves a work dir to the path custody dedups
// on, symlinks resolved; tests replace it. It reads the filesystem, which on
// a hung mount blocks without limit, so only the bounded probe calls it
// (probeWorkDirWithin).
var releaseCustodyIdentityFn = pathutil.NormalizePathForCompare

// Why an indeterminate record has no probe verdict.
const (
	custodyDetailBudgetSpent = "custody probe budget spent before this work dir"
	custodyDetailPastBound   = "custody probe ran past its bound"
)

// custodyBudget is the custody probe time, releaseCustodyBound in all, that
// the releases of one sweep share. Only the time its probes run spends it:
// the sweep's other work between releases (store reads, release writes)
// leaves it whole. Once it is spent, later work dirs are stamped
// indeterminate without a probe. A nil budget gives each release its own.
// One sweep releases in turn, so a budget is never shared across goroutines.
type custodyBudget struct {
	spent time.Duration
}

// left is the probe time b has not spent.
func (b *custodyBudget) left() time.Duration {
	if b == nil {
		return releaseCustodyBound
	}
	return releaseCustodyBound - b.spent
}

// probe runs releaseCustody over claim for no longer than the probe time b
// has left, capped by the release's own deadline when it has one, and spends
// the time it ran.
func (b *custodyBudget) probe(claim beads.Bead, cityPath string, checkouts custodyCheckouts, releaseDeadline time.Time) []salvageRecord {
	start := time.Now()
	until := start.Add(b.left())
	if !releaseDeadline.IsZero() && releaseDeadline.Before(until) {
		until = releaseDeadline
	}
	ctx, cancel := context.WithDeadline(context.Background(), until)
	defer cancel()
	records := releaseCustody(ctx, claim, cityPath, checkouts)
	if b != nil {
		b.spent += time.Since(start)
	}
	return records
}

// custodyKeys are the metadata keys naming b's work dirs, in probe order:
// the gc.salvage_work_dir an earlier release stamped while b still requires
// salvage, then gc.work_dir, then the legacy work_dir.
func custodyKeys(b beads.Bead) []string {
	keys := []string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey}
	if strings.TrimSpace(b.Metadata[beadmeta.SalvageRequiredMetadataKey]) == "1" {
		keys = append([]string{beadmeta.SalvageWorkDirMetadataKey}, keys...)
	}
	return keys
}

// releaseCustody probes each distinct work dir b names (custodyKeys) and
// returns the ones at risk in that order. A still-at-risk gc.salvage_work_dir
// comes back first and carried, so the stamp keeps naming it: a later
// claimer's work dir never takes the place of a tree nobody has salvaged.
func releaseCustody(ctx context.Context, b beads.Bead, cityPath string, checkouts custodyCheckouts) []salvageRecord {
	var out []salvageRecord
	seen := map[string]bool{} // cleaned paths and resolved identities judged so far
	for _, key := range custodyKeys(b) {
		rec, ok := custodyOfWorkDir(ctx, b.Metadata[key], cityPath, checkouts, seen)
		if !ok {
			continue
		}
		rec.carried = key == beadmeta.SalvageWorkDirMetadataKey
		out = append(out, rec)
	}
	return out
}

// custodyOfWorkDir judges one work-dir value: ok=false when it is empty,
// names a path an earlier key named (seen), or holds nothing at risk. It
// makes no filesystem call itself: it compares cleaned paths before the
// probe, and drops a work dir after it when the identity the bounded probe
// resolved is one an earlier key named. A work dir reached after ctx is done
// is stamped indeterminate unprobed.
func custodyOfWorkDir(ctx context.Context, raw, cityPath string, checkouts custodyCheckouts, seen map[string]bool) (salvageRecord, bool) {
	raw = strings.TrimSpace(raw)
	switch {
	case raw == "":
		return salvageRecord{}, false
	case !filepath.IsAbs(raw) && cityPath == "":
		return salvageRecord{path: raw, reason: salvageReasonIndeterminate, detail: "relative work dir with no city path"}, true
	}
	path := resolveCustodyPath(cityPath, raw)
	if seen[path] {
		return salvageRecord{}, false
	}
	seen[path] = true
	if ctx.Err() != nil {
		return salvageRecord{path: path, reason: salvageReasonIndeterminate, detail: custodyDetailBudgetSpent}, true
	}
	v := probeWorkDirWithin(ctx, path, checkouts)
	if id := v.identity; id != "" && id != path {
		if seen[id] {
			return salvageRecord{}, false
		}
		seen[id] = true
	}
	return v.rec, v.ok
}

// custodyVerdict is what the bounded probe of one work dir answers.
type custodyVerdict struct {
	// identity is the work dir with its symlinks resolved
	// (releaseCustodyIdentityFn); "" when the release stopped waiting before
	// the probe answered.
	identity string
	rec      salvageRecord
	ok       bool
}

// probeWorkDirWithin resolves path's identity and runs the custody probe on
// a goroutine of their own, since both read the filesystem, and stops
// waiting for them when ctx is done: a probe that has not answered by then,
// or that answered nothing at risk only because ctx ended, leaves the work
// dir indeterminate. A probe or resolution that ignores ctx runs on in the
// background, but the release no longer waits on it.
func probeWorkDirWithin(ctx context.Context, path string, checkouts custodyCheckouts) custodyVerdict {
	done := make(chan custodyVerdict, 1)
	identify, probe := releaseCustodyIdentityFn, releaseCustodyProbeFn
	go func() {
		identity := identify(path)
		rec, ok := probe(ctx, path, checkouts)
		done <- custodyVerdict{identity: identity, rec: rec, ok: ok}
	}()
	pastBound := custodyVerdict{rec: salvageRecord{path: path, reason: salvageReasonIndeterminate, detail: custodyDetailPastBound}, ok: true}
	select {
	case v := <-done:
		if !v.ok && ctx.Err() != nil {
			pastBound.identity = v.identity
			return pastBound
		}
		return v
	case <-ctx.Done():
		return pastBound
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
// path: the carried locator while that tree is still at risk, else the first
// work dir newly found at risk. salvageRequiredEvents announces the new ones.
func salvageStampMetadata(records []salvageRecord) map[string]string {
	if len(records) == 0 {
		return nil
	}
	return map[string]string{
		beadmeta.SalvageRequiredMetadataKey: "1",
		beadmeta.SalvageWorkDirMetadataKey:  records[0].path,
	}
}

// salvageRequiredEvents are the bead.worktree.salvage_required events of a
// claim an orphan release gave back: one per record, but for the carried
// locator, which the release that stamped it announced.
func salvageRequiredEvents(beadID string, records []salvageRecord, now time.Time) []events.Event {
	var out []events.Event
	for _, r := range records {
		if r.carried {
			continue
		}
		raw, err := json.Marshal(events.BeadWorktreeSalvageRequiredPayload{
			BeadID: beadID,
			Path:   r.path,
			Reason: r.reason,
			Detail: r.detail,
		})
		if err != nil {
			log.Printf("salvageRequiredEvents: encoding payload for %s: %v", beadID, err)
			continue
		}
		out = append(out, events.Event{
			Type:    events.BeadWorktreeSalvageRequired,
			Ts:      now.UTC(),
			Actor:   "gc",
			Subject: beadID,
			Message: "released " + beadID + " with " + r.reason + " work dir " + r.path + "; salvage it before reuse",
			Payload: raw,
		})
	}
	return out
}

// recordSalvageRequired records the salvageRequiredEvents of a claim an
// orphan release gave back.
func recordSalvageRequired(rec events.Recorder, beadID string, records []salvageRecord, now time.Time) {
	for _, e := range salvageRequiredEvents(beadID, records, now) {
		rec.Record(e)
	}
}
