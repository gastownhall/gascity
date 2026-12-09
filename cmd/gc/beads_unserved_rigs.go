package main

import (
	"fmt"
	"strings"
)

// unservedRig records one rig the bead lifecycle could not initialize and
// deliberately carried on without: the rig is left unserved — no store
// handle, nothing written into its scope — while the city scope and every
// healthy rig keep running.
type unservedRig struct {
	name string
	err  error
}

// report is the operator-visible form: the rig's name, its init failure, and
// what gc did about it.
func (u unservedRig) report() string {
	return fmt.Sprintf("init rig %q beads: %v; leaving the rig unserved", u.name, u.err)
}

// unservedRigsError is what the bead lifecycle returns when every city-scope
// step succeeded but one or more rigs could not be initialized. It is a
// degradation report, not a refusal: boot prints it and still records the
// city's store binding, and reload turns each rig into a warning and still
// applies the config. Callers that do not know the type must treat it as a
// failure, which is why it implements error.
type unservedRigsError struct {
	rigs []unservedRig
}

func (e *unservedRigsError) Error() string {
	reports := make([]string, 0, len(e.rigs))
	for _, rig := range e.rigs {
		reports = append(reports, rig.report())
	}
	return strings.Join(reports, "; ")
}

// Unwrap exposes each rig's init failure to errors.Is/errors.As.
func (e *unservedRigsError) Unwrap() []error {
	errs := make([]error, 0, len(e.rigs))
	for _, rig := range e.rigs {
		errs = append(errs, rig.err)
	}
	return errs
}

// unservedRigsOnly reports whether err is exactly an unservedRigsError — a
// degradation the caller may carry on from — rather than any error that
// merely wraps one. Deliberately a direct type assertion, not errors.As: a
// caller that wraps its lifecycle error has added its own failure context
// and must stay on the failing path. Same rationale as
// runtime.IsRuntimeServerAbsent.
func unservedRigsOnly(err error) (*unservedRigsError, bool) {
	partial, ok := err.(*unservedRigsError) //nolint:errorlint // the non-traversing assertion is the point: see the doc comment above — errors.As would degrade any caller that wrapped its lifecycle error, and wrapped errors carry failure context that must stay fatal
	return partial, ok
}
