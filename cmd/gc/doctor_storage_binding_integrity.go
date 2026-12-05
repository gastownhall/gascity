package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// storageBindingIntegrityCheck is #9231's offline verdict on the binding's
// pages: a read-only, WAL-aware PRAGMA quick_check of the binding's SQLite
// database, on a stopped or running city alike. It is registered ungated —
// beside the bd split-store check, outside the store gate — because reading
// the binding's database starts no server, which is what lets doctor say
// anything at all on a stopped city, where every store check stands in as
// "not checked: store not running". The controller's boot gate proves the
// same pages at every boot; this check is the on-demand re-read that gate's
// refusal points the operator at.
type storageBindingIntegrityCheck struct {
	cfg      *config.City
	cityPath string
}

func newStorageBindingIntegrityCheck(cfg *config.City, cityPath string) *storageBindingIntegrityCheck {
	return &storageBindingIntegrityCheck{cfg: cfg, cityPath: cityPath}
}

func (c *storageBindingIntegrityCheck) Name() string                   { return "storage-binding-integrity" }
func (c *storageBindingIntegrityCheck) CanFix() bool                   { return false }
func (c *storageBindingIntegrityCheck) WarmupEligible() bool           { return false }
func (c *storageBindingIntegrityCheck) Fix(*doctor.CheckContext) error { return nil }

// Run reads the binding's pages and reports what they answer. The legs that
// do not apply (a remote stage, a city with no split, a split whose binding
// database was never created) stay OK saying so; a probe that cannot decide
// (busy, permission, I/O) is a warning, never an OK; damage is the blocking
// error, the same sentence the boot gate refuses with.
func (c *storageBindingIntegrityCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	if stage, staged, err := readRemoteStage(c.cityPath); err != nil {
		return errorCheck(c.Name(), fmt.Sprintf("reading the remote-stage record: %v", err), "", nil)
	} else if staged {
		return okCheck(c.Name(), fmt.Sprintf("remote stage of %s (%s): its controller serves the split; this stage's binding is not checked from here", stage.ControllerCity, stage.ControllerPath))
	}
	target, ok, err := resolveInfraBindingTarget(c.cityPath, c.cfg)
	if err != nil {
		return errorCheck(c.Name(), fmt.Sprintf("resolving the infrastructure binding: %v", err), "", nil)
	}
	if !ok {
		return okCheck(c.Name(), "not applicable: this city's [storage] leaves every class on the work binding")
	}
	info, err := os.Stat(target.Database)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// An unconverged city has no database to check, and the check
			// never creates one: the boot gate's absent-state refusal owns
			// that state.
			return okCheck(c.Name(), fmt.Sprintf("no binding database yet at %s", target.Database))
		}
		return errorCheck(c.Name(), fmt.Sprintf("stating %s: %v", target.Database, err), "", nil)
	}

	probeCtx := context.Background()
	if ctx != nil && ctx.Done != nil {
		var cancel context.CancelFunc
		probeCtx, cancel = context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-ctx.Done:
				cancel()
			case <-probeCtx.Done():
			}
		}()
	}
	started := time.Now()
	err = infraBindingQuickCheck(probeCtx, target.Database)
	elapsed := time.Since(started)
	switch {
	case err == nil:
		return okCheck(c.Name(), fmt.Sprintf("%s holds healthy pages (%d bytes, quick_check in %s)", target.Database, info.Size(), elapsed.Round(time.Millisecond)))
	case errors.Is(err, beads.ErrSQLiteCorrupt):
		return errorCheck(c.Name(), bindingCorruptSituation(target, err),
			"\"Snapshots and restoring the binding\" in docs/runbooks/split-storage-classes.md walks the repair", nil)
	default:
		return warnCheck(c.Name(), fmt.Sprintf("could not check %s: %v", target.Database, err), "", nil)
	}
}
