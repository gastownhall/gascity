package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/doctor"
)

// v2DemandReadyDoctorCheck reports, from the running controller's watch of
// its live demand Ready reads (demand_ready_watch.go), each store whose read
// keeps failing: what that stops, how many times in a row it failed, and for
// how long. It opens no store and asks the controller only over its socket
// (demandReadyStatusCommand), so it is cheap and safe while the city is
// stopped: a controller that does not answer, or that has not started its
// demand reads, leaves the state unknown, and a legacy controller does not
// watch; each is OK. A read that keeps failing is a warning, not an error:
// the cause is the store's load or health, which no exit code repairs. It is
// never fixable; the repairs the controller skips meanwhile are
// v2-demand-migrations' fix.
type v2DemandReadyDoctorCheck struct {
	// query asks the city's controller for its watch
	// (queryDemandReadyStatus).
	query func(cityPath string) (demandReadyStatus, error)
}

func newV2DemandReadyDoctorCheck(query func(cityPath string) (demandReadyStatus, error)) *v2DemandReadyDoctorCheck {
	return &v2DemandReadyDoctorCheck{query: query}
}

// Name implements doctor.Check.
func (*v2DemandReadyDoctorCheck) Name() string { return "v2-demand-ready" }

// CanFix implements doctor.Check.
func (*v2DemandReadyDoctorCheck) CanFix() bool { return false }

// WarmupEligible implements doctor.Check: the watch is the running
// controller's, which a starting city does not have yet.
func (*v2DemandReadyDoctorCheck) WarmupEligible() bool { return false }

// Fix implements doctor.Check.
func (*v2DemandReadyDoctorCheck) Fix(_ *doctor.CheckContext) error { return nil }

// Run implements doctor.Check: a Warning naming each store whose live Ready
// read keeps failing, with the count, the duration and what it stops; else
// OK, with the state unknown when the controller does not answer or has not
// started its demand reads, not watched under the legacy reconciler, or none
// failing. Every store with a failure since its last success is a detail,
// with its last failure.
func (c *v2DemandReadyDoctorCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name(), Status: doctor.StatusOK}
	st, err := c.ask(ctx)
	switch {
	case err != nil:
		r.Message = "v2 demand Ready reads: state unknown (controller not answering, or a gc that predates the demand-ready status)"
		r.Details = append(r.Details, err.Error())
		return r
	case !st.Started:
		r.Message = "v2 demand Ready reads: state unknown (the controller has not started its demand reads)"
		return r
	case !st.Watched:
		r.Message = "v2 demand Ready reads: not watched (the controller runs the legacy reconciler)"
		return r
	}
	var failing []string
	for _, s := range st.Stores {
		r.Details = append(r.Details, demandReadyStoreDetail(s, st.WarnAfter))
		if s.KeepsFailing {
			failing = append(failing, fmt.Sprintf("store %s (%d consecutive failures over %s)", s.Store, s.Failures, laneAge(s.FailingForMS)))
		}
	}
	if len(failing) == 0 {
		r.Message = "v2 demand Ready reads: none keeps failing"
		return r
	}
	subject, keep := "that store", "it keeps"
	if len(failing) > 1 {
		subject, keep = "those stores", "they keep"
	}
	r.Status = doctor.StatusWarning
	r.Message = fmt.Sprintf("the live Ready read keeps failing on %s; while %s failing, %s",
		strings.Join(failing, ", "), keep, demandReadyConsequences(subject))
	r.Details = append(r.Details, demandReadyConsequencesDetail)
	r.FixHint = demandReadyRepairsHint + "; each store's last failure (`gc doctor --check v2-demand-ready --verbose`) says why its read fails"
	return r
}

// demandReadyConsequencesDetail is the full account of what a failing live
// Ready read stops, and from when.
const demandReadyConsequencesDetail = "while a store's live Ready read fails, the controller serves its last good rows for three patrols and skips the demand repairs from the first failure; past those rows, templates whose default scale_check reads the store count no demand and start no fresh pool session, and the city's allocation reads partial, so orphan release and stranded-claim detection are skipped and the work ladder holds its fresh restarts"

// demandReadyStoreDetail is one store's run as a detail line: whether it
// keeps failing (warnAfter failures or more), and its last failure.
func demandReadyStoreDetail(s demandReadyStoreStatus, warnAfter int) string {
	state := "keeps failing"
	if !s.KeepsFailing {
		state = fmt.Sprintf("below the %d that raise the warning", warnAfter)
	}
	return fmt.Sprintf("store %s: %d consecutive failure(s) over %s, the last %s ago (%s): %s",
		s.Store, s.Failures, laneAge(s.FailingForMS), laneAge(s.LastFailureAgeMS), state, s.LastFailure)
}

// ask is the watch status of ctx's city's controller.
func (c *v2DemandReadyDoctorCheck) ask(ctx *doctor.CheckContext) (demandReadyStatus, error) {
	if ctx == nil || ctx.CityPath == "" || c.query == nil {
		return demandReadyStatus{}, errors.New("no city to ask")
	}
	return c.query(ctx.CityPath)
}
