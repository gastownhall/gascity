package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/config"
)

// unservedRig is a rig whose bead store init failed in a lifecycle run that
// otherwise succeeded. The lifecycle left it unserved and wrote nothing more
// into its scope. So is a rig a run served again whose reopened store does
// not answer (reopenRigStores); err says which.
type unservedRig struct {
	name string
	err  error
}

// report is the operator-facing line naming the rig and its init failure.
func (r unservedRig) report() string {
	return unservedRigReport(r.name, fmt.Sprint(r.err))
}

// unservedRigReport is the operator-facing line naming an unserved rig and the
// init failure that left it so.
func unservedRigReport(name, reason string) string {
	return fmt.Sprintf("init rig %q beads: %s; leaving the rig unserved", name, reason)
}

// unservedRigReply names, in a reload reply, a rig the city's bead lifecycle
// has left unserved, with the init failure that left it so.
type unservedRigReply struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// report is the operator-facing line the reload gave for the rig.
func (r unservedRigReply) report() string {
	return unservedRigReport(r.Name, r.Reason)
}

// unservedRigReplies renders rigs for a reload reply; none is nil.
func unservedRigReplies(rigs []unservedRig) []unservedRigReply {
	if len(rigs) == 0 {
		return nil
	}
	replies := make([]unservedRigReply, 0, len(rigs))
	for _, r := range rigs {
		replies = append(replies, unservedRigReply{Name: r.name, Reason: fmt.Sprint(r.err)})
	}
	return replies
}

// unservedRigNamed returns the reply entry for the rig called name, if rigs
// names it.
func unservedRigNamed(rigs []unservedRigReply, name string) (unservedRigReply, bool) {
	for _, r := range rigs {
		if r.Name == name {
			return r, true
		}
	}
	return unservedRigReply{}, false
}

// unservedRigsError is the bead lifecycle's partial result: the city scope
// and every other rig were served, and the listed rigs were not. It is an
// error so that a caller that does not check for it fails closed.
type unservedRigsError struct {
	rigs []unservedRig
}

func (e *unservedRigsError) Error() string {
	reports := make([]string, 0, len(e.rigs))
	for _, r := range e.rigs {
		reports = append(reports, r.report())
	}
	return strings.Join(reports, "; ")
}

// Unwrap returns each unserved rig's init failure.
func (e *unservedRigsError) Unwrap() []error {
	errs := make([]error, 0, len(e.rigs))
	for _, r := range e.rigs {
		errs = append(errs, r.err)
	}
	return errs
}

// unservedRigsOnly reports whether err is exactly the lifecycle's partial
// result, with nothing else wrong.
//
// It deliberately does NOT unwrap: a fatal error that wraps or joins a
// partial result is still fatal, and a traversing check would accept it.
func unservedRigsOnly(err error) (*unservedRigsError, bool) {
	partial, ok := err.(*unservedRigsError) //nolint:errorlint // the non-traversing assertion is the point: see the doc comment above — errors.As would accept a fatal error that merely wraps or joins a partial result
	return partial, ok
}

// acceptUnservedRigs reads a bead lifecycle result. A partial result is
// reported rig by rig and returned as the rigs left unserved, with no error;
// any other result is returned as is, with no rigs.
func acceptUnservedRigs(err error, report func(unservedRig)) ([]unservedRig, error) {
	partial, ok := unservedRigsOnly(err)
	if !ok {
		return nil, err
	}
	for _, rig := range partial.rigs {
		report(rig)
	}
	return partial.rigs, nil
}

// transientUnservedRigs reports whether err is a partial result in which a
// rig lost a transient managed-Dolt startup race, which another run may win.
func transientUnservedRigs(err error) bool {
	_, partial := unservedRigsOnly(err)
	return partial && isRetryableManagedDoltLifecycleError(err)
}

// transientFailureReport describes a lifecycle result that is about to be
// retried. A partial result names each rig and its init failure without
// saying the rig is left unserved, since the next run may serve it.
func transientFailureReport(err error) string {
	partial, ok := unservedRigsOnly(err)
	if !ok {
		return fmt.Sprint(err)
	}
	reports := make([]string, 0, len(partial.rigs))
	for _, r := range partial.rigs {
		reports = append(reports, fmt.Sprintf("init rig %q beads: %v", r.name, r.err))
	}
	return strings.Join(reports, "; ")
}

// withUnservedRigs keeps the rigs a lifecycle run already left unserved in a
// fatal error that ends the run after them, so the error names them too. The
// result stays fatal: unservedRigsOnly does not look inside a join.
func withUnservedRigs(err error, rigs []unservedRig) error {
	if err == nil || len(rigs) == 0 {
		return err
	}
	return errors.Join(err, &unservedRigsError{rigs: rigs})
}

// bootUnservedRigs holds, per city path, the rigs the last successful boot
// lifecycle left unserved, for the runtime constructed after it (as
// bootCityStores holds the city's store binding).
var bootUnservedRigs sync.Map

// recordBootUnservedRigs records the rigs a successful boot lifecycle left
// unserved, replacing an earlier boot's record.
func recordBootUnservedRigs(cityPath string, rigs []unservedRig) {
	bootUnservedRigs.Store(filepath.Clean(cityPath), rigs)
}

// bootUnservedRigsFor returns the rigs the city's boot lifecycle left
// unserved: none when no boot lifecycle ran in this process.
func bootUnservedRigsFor(cityPath string) []unservedRig {
	if v, ok := bootUnservedRigs.Load(filepath.Clean(cityPath)); ok {
		return v.([]unservedRig)
	}
	return nil
}

// rigsServedAgain names the rigs of cfg that previous, the rigs an earlier
// lifecycle run left unserved, lists and unserved, those a run over cfg left
// unserved, does not. It leaves out an unbound rig, which has no store
// handle, and every suspended rig, whose store gc leaves cold because any
// read of it, a reopen's ping included, wakes its proxy and Dolt
// (beadsScopeSuspension). That holds whether or not the run inited the
// suspended rig: the lifecycle skips one only once its provider-owned store
// is ready.
func rigsServedAgain(cityPath string, cfg *config.City, previous, unserved []unservedRig) []string {
	if len(previous) == 0 {
		return nil
	}
	suspended := suspendedBeadsScopes(cityPath, cfg)
	var names []string
	for _, rig := range cityRigs(cfg) {
		if !listsRig(previous, rig.Name) || listsRig(unserved, rig.Name) ||
			strings.TrimSpace(rig.Path) == "" || suspended.Suspended(rig.Path) {
			continue
		}
		names = append(names, rig.Name)
	}
	return names
}

// listsRig reports whether rigs names the rig called name.
func listsRig(rigs []unservedRig, name string) bool {
	return slices.ContainsFunc(rigs, func(r unservedRig) bool { return r.name == name })
}

// rigsNamed returns the rigs of cfg, in cfg's order, that names lists.
func rigsNamed(cfg *config.City, names []string) []config.Rig {
	var rigs []config.Rig
	for _, rig := range cityRigs(cfg) {
		if slices.Contains(names, rig.Name) {
			rigs = append(rigs, rig)
		}
	}
	return rigs
}

// withoutUnservedRigs returns a shallow copy of cfg whose Rigs leave out the
// unserved rigs, for the lifecycle steps that write into each rig's scope.
func withoutUnservedRigs(cfg *config.City, unserved []unservedRig) *config.City {
	if len(unserved) == 0 {
		return cfg
	}
	skip := make(map[string]bool, len(unserved))
	for _, r := range unserved {
		skip[r.name] = true
	}
	served := *cfg
	served.Rigs = make([]config.Rig, 0, len(cfg.Rigs))
	for _, rig := range cfg.Rigs {
		if !skip[rig.Name] {
			served.Rigs = append(served.Rigs, rig)
		}
	}
	return &served
}
