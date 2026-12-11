package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// stuckCreatingSessionsCheck reports session beads wedged mid-create that the
// sweep and `gc session wake` already judge abandoned: the pending-create
// lease has lapsed and the attempt is past the staleness bound. That judgement
// was computed and discarded (sessionStartRequestedInfo returns on
// PendingCreateClaim before staleness is consulted), so nothing told an
// operator that a session had held its pool slot, and the work routed behind
// it, for days.
//
// Detection only: releasing the slot is `gc session close`, an operator call.
type stuckCreatingSessionsCheck struct {
	cfg      *config.City
	cityPath string
	// openStores mints the city's typed handles with a leg for each of rigs,
	// naming in rigErrs every rig whose store did not open (cliCityStores).
	openStores func(rigs []config.Rig, canceled func() bool) (stores storeref.Stores, rigErrs map[string]error, err error)
}

func newStuckCreatingSessionsCheck(cfg *config.City, cityPath string, openStores func(rigs []config.Rig, canceled func() bool) (storeref.Stores, map[string]error, error)) *stuckCreatingSessionsCheck {
	return &stuckCreatingSessionsCheck{cfg: cfg, cityPath: cityPath, openStores: openStores}
}

func (c *stuckCreatingSessionsCheck) Name() string { return "stuck-creating-sessions" }

// CanFix returns false: closing a session releases its slot, which only an
// operator who knows the runtime is gone can decide.
func (c *stuckCreatingSessionsCheck) CanFix() bool { return false }

// Fix is a no-op. Detection only: it never closes a session or touches a bead.
func (c *stuckCreatingSessionsCheck) Fix(_ *doctor.CheckContext) error { return nil }

func (c *stuckCreatingSessionsCheck) WarmupEligible() bool { return false }

// stuckCreatingFinding is one abandoned in-flight create.
type stuckCreatingFinding struct {
	id            string
	template      string
	state         string
	since         time.Time // zero when neither pending_create_started_at nor CreatedAt is recorded
	routed        int
	routedErr     error // non-nil means routed is unmeasured, never a zero
	countsAgainst bool
	maxSessions   *int
}

func (f stuckCreatingFinding) age(now time.Time) string {
	if f.since.IsZero() {
		return "an unknown time"
	}
	return formatDuration(now.Sub(f.since))
}

func (f stuckCreatingFinding) routedText() string {
	if f.routedErr != nil {
		return "routed beads unknown"
	}
	return fmt.Sprintf("%d unclaimed routed bead(s)", f.routed)
}

// summary is the form carried in the Message, which doctor always prints.
func (f stuckCreatingFinding) summary(now time.Time) string {
	return fmt.Sprintf("%s stuck in %s for %s (%s)", f.id, f.state, f.age(now), f.routedText())
}

// describe is the verbose per-session line carried in Details.
func (f stuckCreatingFinding) describe(now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "session %s (template %s) stuck in %s for %s", f.id, f.template, f.state, f.age(now))
	if !f.since.IsZero() {
		fmt.Fprintf(&b, " (since %s)", f.since.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "; %s", f.routedText())
	if f.routedErr != nil {
		fmt.Fprintf(&b, ": %v", f.routedErr)
	}
	if f.countsAgainst {
		b.WriteString("; counts against capacity")
		if f.maxSessions != nil {
			fmt.Fprintf(&b, " (max_active_sessions=%d)", *f.maxSessions)
		}
	}
	return b.String()
}

// Run puts the id, age and routed-work count in the Message because doctor
// prints Details only under -v and a stuck session should be loud without it.
func (c *stuckCreatingSessionsCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	if c.cfg == nil || c.openStores == nil {
		return warnCheck(c.Name(), "stuck-creating check could not run: no config or bead store available",
			"fix city.toml and bead store access, then rerun gc doctor", nil)
	}
	now := time.Now()
	findings, skipped := c.collect(ctx)
	if len(findings) == 0 && len(skipped) == 0 {
		return okCheck(c.Name(), "no session is stuck in creating")
	}
	details := make([]string, 0, len(findings)+len(skipped))
	summaries := make([]string, 0, len(findings))
	for _, f := range findings {
		details = append(details, f.describe(now))
		summaries = append(summaries, f.summary(now))
	}
	details = append(details, skipped...)
	if len(findings) == 0 {
		return warnCheck(c.Name(),
			fmt.Sprintf("stuck-creating check skipped %d scope(s)", len(skipped)),
			"fix bead store access, then rerun gc doctor",
			details)
	}
	msg := fmt.Sprintf("%d session(s) with an abandoned create: %s", len(findings), strings.Join(summaries, "; "))
	if len(skipped) > 0 {
		msg = fmt.Sprintf("%s; %d scope(s) skipped", msg, len(skipped))
	}
	return warnCheck(c.Name(),
		msg,
		"if a session's runtime is gone, release its slot with gc session close <session-id>; gc session wake cannot complete a stuck create",
		details)
}

// doctorInScopeRigs is the rigs a doctor check reads: every non-suspended rig
// that has a path. err is the suspension-state read error; the rigs returned
// with it are judged on config alone, so a caller that cannot tell what is
// suspended says so in its report.
func doctorInScopeRigs(cfg *config.City, cityPath string) (rigs []config.Rig, err error) {
	suspState, err := loadSuspensionState(fsys.OSFS{}, cityPath)
	for _, rig := range cfg.Rigs {
		if suspensionstate.EffectiveRigSuspended(suspState, rig.Name, rig.EffectiveSuspendedOnStart()) || strings.TrimSpace(rig.Path) == "" {
			continue
		}
		rigs = append(rigs, rig)
	}
	return rigs, err
}

// collect lists the city's sessions once and measures the unclaimed routed
// work behind each abandoned create. A session bead lives in the city's
// sessions store whichever scope its agent runs in, so the sessions are read
// from the city-level handle and never per rig: a per-scope listing would
// report one stuck session once for every scope. Routed work can sit in the
// city store or a rig store, so those are read through the same Stores, with
// a leg for every in-scope rig.
//
// "Abandoned" is sessionWakeCreateAbandonedInfo, the predicate `gc session
// wake` and the sweep already use: it checks the pending-create lease before
// staleness, so a create the reconciler still protects is not reported.
func (c *stuckCreatingSessionsCheck) collect(ctx *doctor.CheckContext) (findings []stuckCreatingFinding, skipped []string) {
	rigs, err := doctorInScopeRigs(c.cfg, c.cityPath)
	if err != nil {
		skipped = append(skipped, fmt.Sprintf("suspension state unreadable, so no rig was treated as suspended: %v", err))
	}
	stores, rigErrs, err := c.openStores(rigs, ctx.Canceled)
	if err != nil {
		return nil, append(skipped, fmt.Sprintf("city skipped: opening bead store: %v", err))
	}
	for _, rig := range rigs {
		if rigErr, failed := rigErrs[rig.Name]; failed {
			skipped = append(skipped, fmt.Sprintf("rig %s skipped: %v", rig.Name, rigErr))
		}
	}
	sessions, err := sessionpkg.NewStore(stores.Sessions()).List("", "")
	if err != nil {
		return nil, append(skipped, fmt.Sprintf("city skipped: listing sessions: %v", err))
	}
	startupTimeout := c.cfg.Session.StartupTimeoutDuration()

	seen := make(map[string]bool, len(sessions))
	for _, info := range sessions {
		if seen[info.ID] || !sessionWakeCreateAbandonedInfo(info, startupTimeout) {
			continue
		}
		seen[info.ID] = true
		if ctx.Canceled() {
			return findings, append(skipped, "check abandoned at its timeout: later sessions were not examined")
		}
		f := stuckCreatingFinding{
			id:            info.ID,
			template:      normalizedSessionTemplateInfo(info, c.cfg),
			state:         strings.TrimSpace(info.MetadataState),
			since:         stuckCreatingSinceInfo(info),
			countsAgainst: sessionpkg.ProjectLifecycle(sessionpkg.LifecycleInputFromInfo(info)).CountsAgainstCap,
		}
		if agent := sessionWakeResolveAgentInfo(info, c.cfg); agent != nil {
			f.maxSessions = agent.EffectiveMaxActiveSessions()
		}
		f.routed, f.routedErr = c.routedWorkCount(ctx, stores, rigErrs, f.template)
		findings = append(findings, f)
	}
	sort.Slice(findings, func(i, j int) bool { return findings[i].id < findings[j].id })
	return findings, skipped
}

// routedWorkCount counts the unclaimed work routed to template, reading every
// store that can hold it, by the rule poolIdleRoutedWorkCheck uses: the city
// store (HQ beads may be routed to any template), the template's own rig
// store, and, for a city-scoped template, every in-scope rig store. A store
// that could not be read makes the count unknown, never zero: the caller
// reports the error instead of a number.
//
// A metadata filter with an empty value matches every bead that lacks the
// key, so a session with no template has no measurable lane: that is an error
// rather than all unrouted work counted against it.
func (c *stuckCreatingSessionsCheck) routedWorkCount(ctx *doctor.CheckContext, stores storeref.Stores, rigErrs map[string]error, template string) (int, error) {
	if template == "" {
		return 0, errors.New("session has no template")
	}
	ids := map[string]bool{}
	var errs []error
	read := func(label string, work beads.WorkStore) {
		got, err := unclaimedRoutedWork(work, template, ctx.Canceled)
		if err != nil {
			errs = append(errs, fmt.Errorf("listing routed work for %s in %s: %w", template, label, err))
			return
		}
		for _, id := range got {
			ids[id] = true
		}
	}
	read("the city store", stores.Work())
	if rig := c.templateRig(template); rig != "" {
		if work, ok := stores.Rig(rig); ok {
			read("rig "+rig, work)
		} else {
			errs = append(errs, unreadRigErr(rig, rigErrs))
		}
	} else {
		for _, rw := range stores.Rigs() {
			read("rig "+rw.Name, rw.Work)
		}
		for _, name := range slices.Sorted(maps.Keys(rigErrs)) {
			errs = append(errs, unreadRigErr(name, rigErrs))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// unreadRigErr says why rig's store contributed nothing to a routed-work count.
func unreadRigErr(rig string, rigErrs map[string]error) error {
	if err, failed := rigErrs[rig]; failed {
		return fmt.Errorf("rig %s was not read: %w", rig, err)
	}
	return fmt.Errorf("rig %s was not read: it is suspended or not in the city's rig list", rig)
}

// templateRig is the rig a configured template runs in, and "" for a
// city-scoped template or one the config no longer names (which may route
// work from any scope, so it is read like a city-scoped one).
func (c *stuckCreatingSessionsCheck) templateRig(template string) string {
	for i := range c.cfg.Agents {
		if agent := &c.cfg.Agents[i]; agent.QualifiedName() == template {
			return configuredRigName(c.cityPath, agent, c.cfg.Rigs)
		}
	}
	return ""
}
