package main

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
)

// unservedRig is a rig whose bead store init failed in a lifecycle run that
// otherwise succeeded. The lifecycle left it unserved and wrote nothing more
// into its scope.
type unservedRig struct {
	name string
	err  error
}

// report is the operator-facing line naming the rig and its init failure.
func (r unservedRig) report() string {
	return fmt.Sprintf("init rig %q beads: %v; leaving the rig unserved", r.name, r.err)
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
