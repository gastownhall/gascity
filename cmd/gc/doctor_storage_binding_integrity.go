package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// storageBindingIntegrityCheck runs the controller boot's page probe (PRAGMA
// quick_check) over the split city's binding database, so an operator learns
// the binding is damaged without starting the city. It reads the binding's
// convergence state as the boot does first: only a converged (marked) binding
// is probed, and a stale one is reported as the boot refuses it. It opens only
// the binding's files, the database read-only, and so is registered outside
// doctor's store gate: it never starts the work store's proxy or server.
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

func (c *storageBindingIntegrityCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	switch stage, staged, err := readRemoteStage(c.cityPath); {
	case err != nil:
		return errorCheck(c.Name(), err.Error(), "", nil)
	case staged:
		return okCheck(c.Name(), fmt.Sprintf("not applicable: remote stage of %s (%s), whose controller probes the binding", stage.ControllerCity, stage.ControllerPath))
	}
	target, ok, err := resolveInfraBindingTarget(c.cityPath, c.cfg)
	switch {
	case err != nil:
		return errorCheck(c.Name(), err.Error(), "run `"+storageStatusInstruction()+"`", nil)
	case !ok:
		return okCheck(c.Name(), "not applicable: the city does not split its infrastructure classes onto a SQLite binding")
	}
	switch state, err := readInfraConvergenceState(target); {
	case err != nil:
		return warnCheck(c.Name(), fmt.Sprintf("binding %q: could not check %s: %v", target.Binding, target.Database, err), "", nil)
	case state == infraConvergenceAbsent:
		return okCheck(c.Name(), fmt.Sprintf("binding %q has not converged (no marker at %s), so nothing is served from %s yet", target.Binding, target.MarkerPath(), target.Database))
	case state == infraConvergenceStale:
		result := errorCheck(c.Name(),
			fmt.Sprintf("binding %q: %s claims convergence but %s, so the controller refuses to boot the city", target.Binding, target.MarkerPath(), infraStaleCause(target)),
			"`"+infraStaleBindingRemedy(target)+"`", nil)
		result.Severity = doctor.SeverityBlocking
		return result
	}
	info, err := os.Stat(target.Database)
	if err != nil {
		return warnCheck(c.Name(), fmt.Sprintf("binding %q: could not check %s: %v", target.Binding, target.Database, err), "", nil)
	}

	probeCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ctx != nil && ctx.Done != nil {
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
	elapsed := time.Since(started).Round(time.Millisecond)
	switch {
	case err == nil:
		return okCheck(c.Name(), fmt.Sprintf("binding %q database %s passed PRAGMA quick_check (%d bytes in %s)", target.Binding, target.Database, info.Size(), elapsed))
	case errors.Is(err, beads.ErrSQLiteCorrupt):
		result := errorCheck(c.Name(),
			infraBindingCorruptAdvice(infraBindingCorruptReport(c.cityPath, target, err), "gc doctor", "the controller refuses to boot the city"),
			infraBindingRestoreHint(), nil)
		result.Severity = doctor.SeverityBlocking
		return result
	default:
		return warnCheck(c.Name(), fmt.Sprintf("binding %q: could not check %s: %v", target.Binding, target.Database, err), "", nil)
	}
}
