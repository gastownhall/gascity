package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
)

// sharedBeadStoreCheck is gc doctor's view of the one-live-city-per-store
// rule: it reads the presence records in every store the city uses and
// reports another live city on one of them. A conflict (the same rig, or a
// city store on either side) is a blocking error, since gc start refuses the
// city while it lasts; a rig shared under another name, a live copy of this
// city, and a store doctor could not read are warnings. A suspended scope is
// not read, and a store doctor leaves cold (a stopped city's) is listed as not
// checked. A worker site is not checked at all: it shares the controller
// host's stores and its records, and has no identity of its own.
//
// It reads only: it never gives the city an identity, so on a city that has
// never run under this gc every record counts as another city's.
type sharedBeadStoreCheck struct {
	cityPath string
	cityName string
	targets  []presenceCheckTarget
	open     presenceCheckOpener
	now      func() time.Time
}

func newSharedBeadStoreCheck(cityPath, cityName string, targets []presenceCheckTarget, open presenceCheckOpener) *sharedBeadStoreCheck {
	return &sharedBeadStoreCheck{cityPath: cityPath, cityName: cityName, targets: targets, open: open, now: time.Now}
}

func (c *sharedBeadStoreCheck) Name() string { return "shared-bead-store" }

func (c *sharedBeadStoreCheck) CanFix() bool { return false }

// Fix is a no-op: the remedies (rename a rig, attach another store, stop the
// other city) are the operator's to choose.
func (c *sharedBeadStoreCheck) Fix(*doctor.CheckContext) error { return nil }

func (c *sharedBeadStoreCheck) WarmupEligible() bool { return false }

func (c *sharedBeadStoreCheck) Run(*doctor.CheckContext) *doctor.CheckResult {
	if onWorkerSite(c.cityPath) {
		return okCheck(c.Name(), "not checked on a worker site: the controller's host checks this city's bead stores")
	}
	self, err := cityPresenceSelf(c.cityPath, c.cityName, "", false)
	if err != nil {
		res := warnCheck(c.Name(), "could not check whether another city uses this city's bead stores", "", []string{err.Error()})
		res.Severity = doctor.SeverityAdvisory
		return res
	}
	now := c.now()
	report := collectSharedStoreReport(self, c.targets, c.open, now)
	var unchecked, notChecked []string
	for _, u := range report.unchecked {
		if errors.Is(u.err, errDoctorStoreNotRunning) || errors.Is(u.err, errDoctorStoreSuspended) {
			notChecked = append(notChecked, fmt.Sprintf("%s: not checked: %v", u.scope.Describe(), errors.Unwrap(u.err)))
			continue
		}
		unchecked = append(unchecked, u.String())
	}

	var details []string
	for _, f := range report.conflicts {
		details = append(details, describeSharedStoreFinding(f, now), "  fix: "+sharedStoreRemedy(f))
	}
	for _, f := range report.notices {
		details = append(details, sharedStoreNoticeText(f, now))
	}
	for _, u := range unchecked {
		details = append(details, "could not check "+u)
	}
	details = append(details, notChecked...)

	switch {
	case len(report.conflicts) > 0:
		return errorCheck(c.Name(),
			fmt.Sprintf("another live city uses a bead store of this city (%d conflicting record(s)); two cities on one store adopt each other's sessions and claim each other's work", len(report.conflicts)),
			"while it lasts, gc start refuses this city (a city already running keeps running and logs a warning): give one of the two cities its own store, or the rig another name, or stop the other city; a city that is no longer running stops counting when its record expires",
			details)
	case len(report.notices) > 0:
		res := warnCheck(c.Name(), "another live city shares a bead store of this city", "", details)
		res.Severity = doctor.SeverityAdvisory
		return res
	case len(unchecked) > 0:
		res := warnCheck(c.Name(), "could not check every bead store of this city for another live city", "", details)
		res.Severity = doctor.SeverityAdvisory
		return res
	case len(c.targets) > 0 && len(notChecked) == len(c.targets):
		res := okCheck(c.Name(), "not checked: every bead store of this city is left cold")
		res.Details = details
		return res
	default:
		res := okCheck(c.Name(), "no other live city uses this city's bead stores")
		res.Details = details
		return res
	}
}
