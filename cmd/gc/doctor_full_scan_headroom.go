package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/doctor"
)

// fullScanHeadroomCheck reports how near the city's hosted (http) work
// store's whole ledger is to the most rows one full-scan request reads
// (internal/beads native_list_remote_one_read.go). The storage containment
// census reads that ledger as a full scan: in one request up to the bound, and
// in 200-row pages past it, where a hosted server reads the whole ledger again
// for every page and the census slows with the square of the ledger. (The
// bead cache reads the ledger's active beads alone, against a bound of its
// own, from a server that serves exclude_status, and the whole ledger from one
// that does not.) The check warns from 80% of the bound, while there is still
// time to prune closed history or to re-measure the bound.
//
// It sends one count request (beads.FullScanHeadroomOf) and writes nothing. A
// work store that is not an http store is not bounded and passes. It never
// gates (SeverityAdvisory).
type fullScanHeadroomCheck struct {
	cityPath string
	// headroom counts the city work store's ledger against the bound:
	// beads.FullScanHeadroomOf over the doctor run's city store (the
	// registration in buildDoctorChecks).
	headroom func(context.Context) (beads.FullScanHeadroom, bool, error)
}

func newFullScanHeadroomCheck(cityPath string, headroom func(context.Context) (beads.FullScanHeadroom, bool, error)) *fullScanHeadroomCheck {
	return &fullScanHeadroomCheck{cityPath: cityPath, headroom: headroom}
}

func (c *fullScanHeadroomCheck) Name() string { return "work-store-full-scan" }

func (c *fullScanHeadroomCheck) CanFix() bool { return false }

func (c *fullScanHeadroomCheck) Fix(_ *doctor.CheckContext) error { return nil }

func (c *fullScanHeadroomCheck) WarmupEligible() bool { return false }

// fullScanHeadroomPayload is the check's structured evidence in `gc doctor
// --json`.
type fullScanHeadroomPayload struct {
	Rows     int `json:"rows"`
	Bound    int `json:"bound"`
	NearRows int `json:"near_rows"`
}

func (c *fullScanHeadroomCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	res := &doctor.CheckResult{Name: c.Name(), Severity: doctor.SeverityAdvisory}
	if c.headroom == nil || strings.TrimSpace(c.cityPath) == "" {
		res.Status = doctor.StatusWarning
		res.Message = "work store full scan not checked: no city bead store configured"
		return res
	}
	// The count is abandoned with the check: the runner closes ctx.Done at
	// its per-check timeout.
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ctx != nil && ctx.Done != nil {
		go func() {
			select {
			case <-ctx.Done:
				cancel()
			case <-runCtx.Done():
			}
		}()
	}
	h, ok, err := c.headroom(runCtx)
	switch {
	case err != nil:
		res.Status = doctor.StatusWarning
		res.Message = fmt.Sprintf("work store full scan not checked: %v", err)
		return res
	case !ok:
		res.Status = doctor.StatusOK
		res.Message = "the city work store is not read in process as an http store; its full scans are not bounded"
		return res
	}
	res.Payload = fullScanHeadroomPayload{Rows: h.Rows, Bound: h.Bound, NearRows: h.NearRows}
	switch {
	case h.Past():
		res.Status = doctor.StatusWarning
		res.Message = fmt.Sprintf("the city work store's ledger holds %d beads, past the %d one full-scan request reads: the containment census reads it in 200-row pages, and a hosted server reads the whole ledger for every page", h.Rows, h.Bound)
		res.FixHint = "prune closed history from the work store, or re-measure the one-request bound before raising it"
	case h.Near():
		res.Status = doctor.StatusWarning
		res.Message = fmt.Sprintf("the city work store's ledger holds %d beads, %d%% of the %d one full-scan request reads; past %d the containment census reads it in 200-row pages", h.Rows, h.Rows*100/h.Bound, h.Bound, h.Bound)
		res.FixHint = "prune closed history from the work store before it passes the bound, or re-measure the bound"
	default:
		res.Status = doctor.StatusOK
		res.Message = fmt.Sprintf("the city work store's ledger holds %d beads of the %d one full-scan request reads", h.Rows, h.Bound)
	}
	return res
}
