package main

// The claims-stall guard (ga-ylpbsy.73).
//
// A pool seat exists to claim the routed work it was spawned for. When a
// template's seats stop claiming — its provider out of usage, an expired
// account, a CLI that starts and never reads its prompt — the controller keeps
// counting the waiting work as demand, and each seat it spawns idles until it
// is drained and is replaced by the next. On 2026-10-31 one template drew about
// 1,400 seats in ten hours, none claimed, 48 runs waited a median 412 minutes,
// and nothing told a person (formula-overhead-audit-6 §6.1).
//
// The guard is the mechanical backstop for that class, whatever the cause:
//
//   - Input, off the city's event journal (the delta lanes' feed). A seat is a
//     session bead of a template that names a trigger (gc.trigger_bead_id, the
//     routed work it was spawned for). It FAILS, once, when, while its trigger
//     still waits as the template's routed demand:
//   - its session bead closes failed-create;
//   - the work ladder escalates its trigger (work.escalated
//     trigger_unanswered: a nudge about it went unanswered a base later);
//   - it has been awake claimStallDeadline without claiming; or
//   - its session bead closes unclaimed after being awake that long.
//     A seat CLAIMED each time its session bead's work_started cell names a
//     newer claim, and each time a work bead it was waiting on moves to
//     in_progress under its session id. A claim answers the failures dated at
//     or before it: they leave the streak, and one counted later (an overdue
//     seat's is dated at its deadline) never enters it.
//     Which work waits is the template's default routed demand at the last
//     pass, less every bead the journal has since shown leave the open state
//     or wait for a person, as one does whose options refused its seat's start
//     (parkRefusedWork).
//   - Scope: a template, on the provider its seats run on now. A config change
//     that moves the template to another provider starts a new epoch: seats
//     created before it count for nothing, and a stall it ends is recorded as
//     resumed by the change.
//   - Trip: claimStallTrip seat failures in a row with no claim between,
//     within claimStallWindow, the first and the last at least
//     claimStallMinSpan apart: one tick's burst of failed creates cannot trip
//     a stall by itself, only failures that go on.
//   - Hold: the template's default routed-work demand stops counting, so no
//     seat is spawned for it, and agent.claims_stalled names the template, its
//     provider and the hold's end for the operator (the core pack mails it).
//     When the hold runs out, one probe seat is admitted: its bead counts,
//     pass after pass, until a seat created since wakes, and the claim
//     deadline then measures it. A probe that fails, or that has not woken
//     within claimStallProbeGrace, doubles the hold, up to claimStallHoldMax,
//     and raises the alert again in the same episode. One exception: a probe
//     that has not woken because its endpoint refused its starts for capacity
//     (the start paths report each start's outcome, observeStart) has not
//     failed. It is re-armed for another grace, with no new alert, while each
//     grace brings a refusal, none of its starts ends any other way and no
//     other seat of the template fails, for at most claimStallProbeRearmFor.
//   - Resume: a claim by any counted seat of the template ends the episode,
//     lifts the hold and records agent.claims_resumed.
//
// It holds no judgment: the thresholds are constants, the comparisons are
// counts and times, and it never touches a bead; only the controller's spawn
// count changes. It draws no conclusion about a provider: a pack that
// classifies provider errors says so through provider-health.json. Its state is
// in memory: a controller restart forgets it, and the guard re-learns after
// claimStallTrip more seats fail. Like the claim-loop guard, it withholds only
// default routed-work demand: a custom scale_check is a number with no beads
// behind it. Named sessions and seats no demand spawned are never counted.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/workladder"
)

// Thresholds are consts, not config, for the claim-loop guard's reason: each
// is a knob that could hide the outage it exists to report. They were chosen by
// replaying eleven days of maintainer-city seats (Oct 21 - Nov 1): three
// failures in a row trip only during real outages, two also trip on healthy
// lanes' blips, and five add about seven minutes to every alert.
const (
	// claimStallTrip is how many seat failures in a row trip a stall.
	claimStallTrip = 3
	// claimStallMinSpan is the least time between the first and the last
	// failure of a streak that trips: a burst of failed creates in one tick
	// (a restart, a runtime hiccup) is one event.
	claimStallMinSpan = 2 * time.Minute
	// claimStallWindow bounds a streak: a failure older than this drops out
	// of it. Three seats spawned one after another for a single waiting bead
	// fail within about 25 minutes.
	claimStallWindow = 30 * time.Minute
	// claimStallDeadline is how long a seat may be awake without claiming
	// before it counts as failed. A healthy seat claims within seconds of
	// waking (p99 under two minutes across every provider in the replay).
	claimStallDeadline = 3 * time.Minute
	// claimStallHoldBase is the first hold; each failed probe doubles it, up
	// to claimStallHoldMax.
	claimStallHoldBase = 5 * time.Minute
	claimStallHoldMax  = 30 * time.Minute
	// claimStallProbeGrace is how long a probe has to wake and report: its
	// spawn, its wake and the claim deadline, with room. One that has not
	// woken by then failed; one that woke and never reported (its work went
	// away) is replaced by a fresh probe.
	claimStallProbeGrace = 10 * time.Minute
	// claimStallProbeRearmFor bounds how long after its admission a probe
	// refused for capacity is re-armed. Past it the probe fails like any
	// other, so refusals that never end still raise the alert again.
	claimStallProbeRearmFor = 6 * time.Hour
	// claimStallForgetAfter drops a seat the journal has said nothing about
	// for this long.
	claimStallForgetAfter = 6 * time.Hour
)

// claimStallSessionMarker is how a session bead's notification payload spells
// its type; a payload without it is not a session bead's, which spares every
// other bead's notification a decode.
var claimStallSessionMarker = []byte(`"issue_type":"` + session.BeadType + `"`)

// claimStallSeat is what the guard knows of one session bead.
type claimStallSeat struct {
	template string
	created  time.Time // the session bead's creation; zero when unknown
	awake    time.Time // creation_complete_at; zero until the seat woke
	trigger  string    // gc.trigger_bead_id; "" for a seat no demand spawned
	claimed  bool
	claimAt  time.Time // the newest claim of its work_started cell counted; a cell naming none newer repeats it
	settled  bool      // counted: as a failure, or by its claim
	closed   bool
	seen     time.Time
}

// claimStallTemplate is one template's streak, its routed demand and its
// episodes.
type claimStallTemplate struct {
	provider string    // the provider its seats run on now ("" when unknown)
	epoch    time.Time // when that provider took effect; zero: since the guard began
	streak   []time.Time
	// lastClaim is the newest claim counted in this epoch: a failure dated
	// at or before it is answered.
	lastClaim time.Time
	waiting   map[string]struct{} // its routed demand: the last pass's, less what has left the open state since
	// episodes are the open stalls, by the provider that stalled.
	episodes map[string]*claimStallEpisode
}

// claimStallEpisode is one stall, from its trip to the claim that ends it.
type claimStallEpisode struct {
	id       string
	provider string
	since    time.Time // the first failure of the streak that tripped it
	failures int       // seats failed in all
	holds    int
	until    time.Time // withheld until this time
	probing  bool      // a probe was admitted and has not reported
	probeAt  time.Time // when; only seats created since are its outcome
	// starts is how each session's start attempts ended since the probe was
	// admitted; only the probe's are read.
	starts      map[string]claimStallStarts
	otherFailed bool // a seat besides the probe failed since it was admitted
}

// claimStallStarts is how one session's start attempts ended.
type claimStallStarts struct {
	refused time.Time // the newest one its endpoint refused for capacity
	other   bool      // one ended any other way
}

// claimStallGuard is one city's guard. Its methods are safe for concurrent
// use: observe runs on the journal feed's goroutine, withhold on the demand
// pass's and configure on the reload's.
type claimStallGuard struct {
	mu        sync.Mutex
	now       func() time.Time
	record    func(events.Event)
	stderr    io.Writer
	providers map[string]string // template → the provider its seats run on now
	templates map[string]*claimStallTemplate
	seats     map[string]*claimStallSeat
	// waitedBy is the routed demand's reverse index: a waiting bead → the
	// templates whose demand lists it.
	waitedBy map[string]map[string]struct{}
	// left is the beads the journal showed leave the waiting work, and when:
	// a demand pass that still lists one read a snapshot from before, and
	// it does not wait again until claimStallLeftMemory has passed.
	left map[string]time.Time
}

// claimStallLeftMemory is how long a bead seen leaving the waiting work is kept
// out of a template's waiting work: longer than any demand snapshot is reused.
const claimStallLeftMemory = 10 * time.Minute

func newClaimStallGuard(record func(events.Event), stderr io.Writer) *claimStallGuard {
	if stderr == nil {
		stderr = io.Discard
	}
	return &claimStallGuard{
		now:       time.Now,
		record:    record,
		stderr:    stderr,
		providers: map[string]string{},
		templates: map[string]*claimStallTemplate{},
		seats:     map[string]*claimStallSeat{},
		waitedBy:  map[string]map[string]struct{}{},
		left:      map[string]time.Time{},
	}
}

// claimStallProviders is each agent template's provider in cfg, by qualified
// name: the agent's own, else the workspace default for an agent that runs a
// provider at all ("" for a start_command agent).
func claimStallProviders(cfg *config.City) map[string]string {
	out := map[string]string{}
	if cfg == nil {
		return out
	}
	for i := range cfg.Agents {
		a := &cfg.Agents[i]
		provider := strings.TrimSpace(a.Provider)
		if provider == "" && strings.TrimSpace(a.StartCommand) == "" {
			provider = strings.TrimSpace(cfg.Workspace.Provider)
		}
		out[a.QualifiedName()] = provider
	}
	return out
}

// configure adopts cfg's templates. A template that moved to another provider
// starts a new epoch on it: the move may have been the fix, so its stall ends
// (agent.claims_resumed, cause config_changed) and its streak is dropped. A
// template gone from the config is forgotten.
func (g *claimStallGuard) configure(cfg *config.City) {
	if g == nil {
		return
	}
	providers := claimStallProviders(cfg)
	now := g.now()
	var alerts []events.Event
	g.mu.Lock()
	g.providers = providers
	for name, t := range g.templates {
		provider, ok := providers[name]
		if ok && provider == t.provider {
			continue
		}
		for _, ep := range t.episodes {
			fmt.Fprintf(g.stderr, "claims-stall guard: %s's stall on %s ends with a config change\n", name, claimStallProviderLabel(ep.provider)) //nolint:errcheck // best-effort stderr
			alerts = append(alerts, g.resumedEvent(name, ep, events.AgentClaimsCauseConfigChanged, now))
		}
		if !ok {
			delete(g.templates, name)
			continue
		}
		t.provider, t.epoch, t.streak, t.lastClaim, t.episodes = provider, now, nil, time.Time{}, nil
	}
	g.mu.Unlock()
	g.emit(alerts)
}

// templateFor is name's state, created on first use. Caller holds g.mu.
func (g *claimStallGuard) templateFor(name string) *claimStallTemplate {
	t := g.templates[name]
	if t == nil {
		t = &claimStallTemplate{provider: g.providers[name]}
		g.templates[name] = t
	}
	return t
}

// counts reports whether seat counts toward t: created in t's epoch. A seat
// whose creation the guard never learned counts only while t has had one
// epoch since the guard began.
func (t *claimStallTemplate) counts(seat *claimStallSeat) bool {
	if t.epoch.IsZero() {
		return true
	}
	return !seat.created.IsZero() && !seat.created.Before(t.epoch)
}

// waits reports whether trigger is in t's routed demand.
func (t *claimStallTemplate) waits(trigger string) bool {
	if trigger == "" {
		return false
	}
	_, ok := t.waiting[trigger]
	return ok
}

// stalled is t's open episode on the provider its seats run on now, or nil.
func (t *claimStallTemplate) stalled() *claimStallEpisode {
	return t.episodes[t.provider]
}

// observe folds one journal event into the guard.
func (g *claimStallGuard) observe(evt events.Event) {
	if g == nil {
		return
	}
	var alerts []events.Event
	switch evt.Type {
	case events.BeadCreated, events.BeadUpdated, events.BeadClosed:
		if bytes.Contains(evt.Payload, claimStallSessionMarker) {
			b, ok := beads.DecodeBeadEventPayload(evt.Payload)
			if !ok || b.Type != session.BeadType {
				return
			}
			alerts = g.observeSeat(b, evt.Type == events.BeadClosed, g.eventTime(evt))
			break
		}
		alerts = g.observeWork(evt)
	case events.WorkEscalated:
		var p events.WorkLadderPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil || p.Reason != workladder.AlertTriggerUnanswered {
			return
		}
		alerts = g.observeUnanswered(firstNonEmpty(p.SessionID, evt.SessionID), p.Template, firstNonEmpty(p.BeadID, evt.Subject), g.eventTime(evt))
	}
	g.emit(alerts)
}

func (g *claimStallGuard) eventTime(evt events.Event) time.Time {
	if evt.Ts.IsZero() {
		return g.now()
	}
	return evt.Ts
}

// emit records alerts outside the lock.
func (g *claimStallGuard) emit(alerts []events.Event) {
	if g.record == nil {
		return
	}
	for _, e := range alerts {
		g.record(e)
	}
}

// observeSeat folds one session bead's snapshot.
func (g *claimStallGuard) observeSeat(b beads.Bead, closed bool, at time.Time) []events.Event {
	template := strings.TrimSpace(b.Metadata["template"])
	if template == "" || b.ID == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sweep(at)
	_, known := g.seats[b.ID]
	seat := g.seatFor(b.ID, template)
	seat.seen = at
	if !b.CreatedAt.IsZero() {
		seat.created = b.CreatedAt
	}
	if trigger := strings.TrimSpace(b.Metadata[beadmeta.TriggerBeadIDMetadataKey]); trigger != "" {
		seat.trigger = trigger
	}
	if seat.awake.IsZero() {
		if woke, err := time.Parse(time.RFC3339, strings.TrimSpace(b.Metadata["creation_complete_at"])); err == nil {
			seat.awake = woke
		}
	}
	var alerts []events.Event
	// Every later write to the session bead carries its cell again: only a
	// cell that names a claim newer than the last one counted is news.
	if claimedAt, claimed := claimStallNewestClaim(b.Metadata[session.WorkStartedKey]); claimed && (!seat.claimed || claimedAt.After(seat.claimAt)) {
		seat.claimAt = claimStallLater(seat.claimAt, claimedAt)
		if known || claimedAt.After(at) {
			// A seat the guard watched claim: the claim is news now, on
			// the controller's clock, whatever the hook's clock says. No
			// claim is newer than the notification that carries it.
			claimedAt = at
		}
		alerts = append(alerts, g.claimedLocked(seat, claimedAt)...)
	}
	if closed && !seat.closed {
		seat.closed = true
		failedCreate := strings.TrimSpace(b.Metadata["state"]) == "failed-create"
		awakeLongEnough := !seat.awake.IsZero() && at.Sub(seat.awake) >= claimStallDeadline
		if !seat.claimed && (failedCreate || awakeLongEnough) && g.templateFor(template).waits(seat.trigger) {
			alerts = append(alerts, g.failedLocked(seat, at)...)
		}
	}
	return alerts
}

// observeWork folds a notification about a bead some template's demand waits
// on: one that left the open state no longer waits (a seat took it, or it was
// closed), nor does one labeled for a person, which no worker is served; and one
// that moved to in_progress under a seat's session id is that seat's claim. Only
// waiting beads are decoded.
func (g *claimStallGuard) observeWork(evt events.Event) []events.Event {
	id := strings.TrimSpace(evt.Subject)
	if id == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	templates, ok := g.waitedBy[id]
	if !ok {
		return nil
	}
	b, ok := beads.DecodeBeadEventPayload(evt.Payload)
	if !ok || (evt.Type != events.BeadClosed && b.Status == "open" && !beadmeta.HasHumanLabel(b.Labels)) {
		return nil
	}
	for name := range templates {
		if t := g.templates[name]; t != nil {
			delete(t.waiting, id)
		}
	}
	delete(g.waitedBy, id)
	g.left[id] = g.eventTime(evt)
	if b.Status != "in_progress" {
		return nil
	}
	// The claim's first write sets the assignee to the seat's session id;
	// gc.session_id follows in a second write, and a release leaves the
	// previous claimer's there, so the assignee is asked first.
	for _, id := range []string{b.Assignee, b.Metadata[beadmeta.SessionIDMetadataKey], evt.SessionID} {
		if seat := g.seats[strings.TrimSpace(id)]; seat != nil {
			return g.claimedLocked(seat, g.eventTime(evt))
		}
	}
	return nil
}

// claimStallNewestClaim is when the newest claim a work_started cell names
// was handed to a turn, and whether it names one. The cell keeps a row's
// claims across its restarts, so a seat first seen after a controller restart
// can carry claims from long before: only the claim's own time says whether
// it answers a failure. An unreadable cell names none: the guard's fail-safe is
// to keep counting, and a claim always rewrites the cell.
func claimStallNewestClaim(raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	cell, err := session.DecodeWorkStarted(raw)
	if err != nil || len(cell.Claims) == 0 {
		return time.Time{}, false
	}
	var newest time.Time
	for _, c := range cell.Claims {
		newest = claimStallLater(newest, c.At)
	}
	return newest, true
}

// observeUnanswered folds the work ladder's escalation of a seat's trigger:
// a failure while the trigger still waits as the template's routed demand.
func (g *claimStallGuard) observeUnanswered(sessionID, template, trigger string, at time.Time) []events.Event {
	sessionID, template = strings.TrimSpace(sessionID), strings.TrimSpace(template)
	if sessionID == "" || template == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sweep(at)
	seat := g.seatFor(sessionID, template)
	seat.seen = at
	if seat.trigger == "" {
		seat.trigger = strings.TrimSpace(trigger)
	}
	if seat.claimed || !g.templateFor(template).waits(seat.trigger) {
		return nil
	}
	return g.failedLocked(seat, at)
}

// seatFor is id's seat, created on first sight. Caller holds g.mu.
func (g *claimStallGuard) seatFor(id, template string) *claimStallSeat {
	seat := g.seats[id]
	if seat == nil {
		seat = &claimStallSeat{template: template}
		g.seats[id] = seat
	}
	return seat
}

// failedLocked counts seat's failure, dated at, once, and trips its
// template's stall on the claimStallTrip-th in a row. A failure dated at or
// before the template's newest claim is answered by it and counts for nothing.
// Inside an episode a failure trips nothing: it is the probe's report when the
// probe seat failed. Caller holds g.mu.
func (g *claimStallGuard) failedLocked(seat *claimStallSeat, at time.Time) []events.Event {
	if seat.settled {
		return nil
	}
	t := g.templateFor(seat.template)
	if !t.counts(seat) {
		return nil
	}
	seat.settled = true
	if !at.After(t.lastClaim) {
		return nil
	}
	if ep := t.stalled(); ep != nil {
		ep.failures++
		if !ep.probes(seat) {
			// A seat from before the probe neither lengthens the hold nor
			// ends it, but its failure since the admission is one that is
			// not a capacity refusal: the probe is not re-armed past it.
			ep.otherFailed = ep.otherFailed || (ep.probing && at.After(ep.probeAt))
			return nil
		}
		return g.probeFailedLocked(seat.template, ep, "failed to claim too", at)
	}
	// An overdue seat's failure is dated at its deadline, so failures arrive
	// out of order: the window is the newest failure's.
	newest := at
	for _, f := range t.streak {
		newest = claimStallLater(newest, f)
	}
	streak := t.streak[:0]
	for _, f := range append(t.streak, at) {
		if newest.Sub(f) <= claimStallWindow {
			streak = append(streak, f)
		}
	}
	t.streak = streak
	n := len(t.streak)
	if n < claimStallTrip {
		return nil
	}
	// The failures arrive about in time order, not exactly (an overdue
	// seat's is dated at its deadline): the span is the streak's range.
	first, last := t.streak[0], t.streak[0]
	for _, f := range t.streak {
		first, last = claimStallEarlier(first, f), claimStallLater(last, f)
	}
	if last.Sub(first) < claimStallMinSpan {
		return nil
	}
	t.streak = nil
	return g.tripLocked(seat.template, t, n, first, at)
}

func claimStallEarlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func claimStallLater(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// tripLocked opens template's episode on its current provider and holds its
// routed demand. Caller holds g.mu.
func (g *claimStallGuard) tripLocked(template string, t *claimStallTemplate, seats int, since, at time.Time) []events.Event {
	ep := &claimStallEpisode{
		id:       claimStallEpisodeID(template, t.provider, since),
		provider: t.provider,
		since:    since,
		failures: seats,
		holds:    1,
		until:    claimStallLater(at, g.now()).Add(claimStallHold(1)),
	}
	if t.episodes == nil {
		t.episodes = map[string]*claimStallEpisode{}
	}
	t.episodes[t.provider] = ep
	fmt.Fprintf(g.stderr, "claims-stall guard: %s on %s: %d seats in a row failed to claim the work routed to them since %s; holding its routed demand until %s\n", //nolint:errcheck // best-effort stderr
		template, claimStallProviderLabel(t.provider), seats, since.UTC().Format(time.RFC3339), ep.until.UTC().Format(time.RFC3339))
	what := fmt.Sprintf("%d of its seats in a row failed to claim the work routed to them while it waited", seats)
	return []events.Event{g.stalledEvent(template, ep, events.AgentClaimsCauseSeats, what, seats, at)}
}

// probeFailedLocked ends ep's probe as failed (what says how): the hold
// doubles, up to claimStallHoldMax, and the alert is raised again. Caller
// holds g.mu.
func (g *claimStallGuard) probeFailedLocked(template string, ep *claimStallEpisode, what string, at time.Time) []events.Event {
	ep.probing = false
	ep.holds++
	ep.until = claimStallLater(at, g.now()).Add(claimStallHold(ep.holds))
	fmt.Fprintf(g.stderr, "claims-stall guard: the probe seat of %s on %s %s (%d seats in all); holding its routed demand until %s\n", //nolint:errcheck // best-effort stderr
		template, claimStallProviderLabel(ep.provider), what, ep.failures, ep.until.UTC().Format(time.RFC3339))
	what = fmt.Sprintf("its probe seat %s (%d seats in all)", what, ep.failures)
	return []events.Event{g.stalledEvent(template, ep, events.AgentClaimsCauseProbe, what, ep.failures, at)}
}

// probes reports whether seat is the probe ep admitted: spawned for routed
// work, and created since the admission. A store may keep a creation time to
// the second only, so the admission's is compared to the second too.
func (ep *claimStallEpisode) probes(seat *claimStallSeat) bool {
	return ep.probing && seat.trigger != "" && !seat.created.IsZero() && !seat.created.Before(ep.probeAt.Truncate(time.Second))
}

// claimedLocked counts seat's claim, made at claimedAt. It answers every
// failure dated at or before it: those leave the streak, and the template's
// watermark keeps one counted later out of it (an overdue seat's failure is
// dated at its deadline but counted at the next demand pass). A failure newer
// than the claim stays: a claim reported late answers only what preceded it.
// One newer than the stall's start ends the stall on the provider that
// stalled; an older claim (a seat first seen after a controller restart,
// carrying claims from before) does not. Caller holds g.mu.
func (g *claimStallGuard) claimedLocked(seat *claimStallSeat, claimedAt time.Time) []events.Event {
	seat.claimed, seat.settled = true, true
	t := g.templateFor(seat.template)
	if !t.counts(seat) || claimedAt.IsZero() {
		return nil
	}
	t.lastClaim = claimStallLater(t.lastClaim, claimedAt)
	streak := t.streak[:0]
	for _, f := range t.streak {
		if f.After(claimedAt) {
			streak = append(streak, f)
		}
	}
	t.streak = streak
	ep := t.stalled()
	if ep == nil || claimedAt.Before(ep.since) {
		return nil
	}
	delete(t.episodes, t.provider)
	fmt.Fprintf(g.stderr, "claims-stall guard: %s claims its work again on %s; its routed demand counts again\n", seat.template, claimStallProviderLabel(ep.provider)) //nolint:errcheck // best-effort stderr
	return []events.Event{g.resumedEvent(seat.template, ep, events.AgentClaimsCauseClaimed, claimedAt)}
}

// observeStart folds how one start attempt of a session of template ended, as
// the start path committed it: refused for capacity by its endpoint, which is
// no failure of the session, or any other way. Only attempts made while the
// template's probe is out matter. The start paths call it directly because no
// event carries the typed outcome.
func (g *claimStallGuard) observeStart(template, sessionID string, capacityRefused bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.templates[strings.TrimSpace(template)]
	if t == nil {
		return
	}
	ep := t.stalled()
	if ep == nil || !ep.probing {
		return
	}
	if ep.starts == nil {
		ep.starts = map[string]claimStallStarts{}
	}
	s := ep.starts[sessionID]
	if capacityRefused {
		s.refused = g.now()
	} else {
		s.other = true
	}
	ep.starts[sessionID] = s
}

// claimStallHold is how long the holds-th hold of an episode lasts.
func claimStallHold(holds int) time.Duration {
	hold := claimStallHoldBase
	for i := 1; i < holds && hold < claimStallHoldMax; i++ {
		hold *= 2
	}
	return min(hold, claimStallHoldMax)
}

// claimStallEpisodeID names an episode stably: its template, its provider and
// when its first failure happened.
func claimStallEpisodeID(template, provider string, since time.Time) string {
	return fmt.Sprintf("%s@%s@%s", template, provider, since.UTC().Format(time.RFC3339))
}

func claimStallProviderLabel(provider string) string {
	if provider == "" {
		return "its configured command"
	}
	return provider
}

// stalledEvent is the agent.claims_stalled alert for ep; what says what the
// seats did.
func (g *claimStallGuard) stalledEvent(template string, ep *claimStallEpisode, cause, what string, seats int, at time.Time) events.Event {
	until := ep.until.UTC()
	payload, _ := json.Marshal(events.AgentClaimsPayload{ //nolint:errchkjson // a struct of strings, ints and times always marshals
		Template: template,
		Provider: ep.provider,
		Episode:  ep.id,
		Action:   events.AgentClaimsHeld,
		Cause:    cause,
		Seats:    seats,
		Since:    ep.since.UTC(),
		Until:    &until,
	})
	return events.Event{
		Type:    events.AgentClaimsStalled,
		Ts:      claimStallLater(at, g.now()).UTC(),
		Actor:   "controller",
		Subject: template,
		Message: fmt.Sprintf("Agent %s stopped claiming its work on %s: %s (since %s). No new seats are spawned for its routed work until %s, then one probe seat; a claim ends the stall (a custom scale_check count is not withheld).",
			template, claimStallProviderLabel(ep.provider), what, ep.since.UTC().Format(time.RFC3339), until.Format(time.RFC3339)),
		Payload: payload,
	}
}

// resumedEvent is the agent.claims_resumed record that ends ep, by a claim or
// by a config change.
func (g *claimStallGuard) resumedEvent(template string, ep *claimStallEpisode, cause string, at time.Time) events.Event {
	payload, _ := json.Marshal(events.AgentClaimsPayload{ //nolint:errchkjson // a struct of strings, ints and times always marshals
		Template: template,
		Provider: ep.provider,
		Episode:  ep.id,
		Cause:    cause,
		Seats:    ep.failures,
		Since:    ep.since.UTC(),
	})
	how := "claims its work again on " + claimStallProviderLabel(ep.provider)
	if cause == events.AgentClaimsCauseConfigChanged {
		how = "was moved off " + claimStallProviderLabel(ep.provider) + " by a config change"
	}
	return events.Event{
		Type:    events.AgentClaimsResumed,
		Ts:      claimStallLater(at, g.now()).UTC(),
		Actor:   "controller",
		Subject: template,
		Message: fmt.Sprintf("Agent %s %s; the stall that began %s (%d seats failed) is over and its routed work counts as demand again.",
			template, how, ep.since.UTC().Format(time.RFC3339), ep.failures),
		Payload: payload,
	}
}

// sweep forgets seats the journal has gone quiet about, and beads that left
// the open state long enough ago. Caller holds g.mu.
func (g *claimStallGuard) sweep(now time.Time) {
	for id, seat := range g.seats {
		if now.Sub(seat.seen) > claimStallForgetAfter {
			delete(g.seats, id)
		}
	}
	for id, at := range g.left {
		if now.Sub(at) > claimStallLeftMemory {
			delete(g.left, id)
		}
	}
}

// withhold records each template's default routed demand, counts the seats
// that have been awake past the claim deadline without claiming it, and
// removes the demand of every held template from one pass: all of it while
// the hold stands, all but one bead (the probe's) from when it runs out until
// the probe wakes. It never edits its arguments; with nothing held it returns
// them unchanged.
func (g *claimStallGuard) withhold(counts map[string]int, demand map[string]scaleCheckDemand) (map[string]int, map[string]scaleCheckDemand) {
	if g == nil {
		return counts, demand
	}
	now := g.now()
	g.mu.Lock()
	g.sweep(now)
	g.recordDemandLocked(counts, demand)
	alerts := g.overdueLocked(now)
	var outCounts map[string]int
	var outDemand map[string]scaleCheckDemand
	for _, name := range sortedDemandTemplates(demand) {
		t := g.templates[name]
		if t == nil {
			continue
		}
		ep := t.stalled()
		if ep == nil {
			continue
		}
		entry := demand[name]
		if len(entry.WorkBeadIDs) == 0 {
			continue // nothing to spawn for: a probe admitted now would be spent on nothing
		}
		keep, probe := g.admittedLocked(name, ep, now)
		alerts = append(alerts, probe...)
		if keep >= len(entry.WorkBeadIDs) {
			continue
		}
		if outDemand == nil {
			outDemand = cloneScaleCheckDemandMap(demand)
			outCounts = make(map[string]int, len(counts))
			for k, v := range counts {
				outCounts[k] = v
			}
		}
		withheld := len(entry.WorkBeadIDs) - keep
		entry.WorkBeadIDs = append([]string(nil), entry.WorkBeadIDs[:keep]...)
		entry.Count = max(entry.Count-withheld, 0)
		outDemand[name] = entry
		outCounts[name] = max(outCounts[name]-withheld, 0)
	}
	g.mu.Unlock()
	g.emit(alerts)
	if outDemand == nil {
		return counts, demand
	}
	return outCounts, outDemand
}

// recordDemandLocked replaces the waiting work of every template this pass
// probed (a key of counts) with its default routed demand, less the beads the
// journal showed leave the open state since the snapshot was read, and
// rebuilds the reverse index. A template the pass did not probe keeps its
// waiting work: a pass that builds one template's demand (the control
// dispatcher's) says nothing about the others. Caller holds g.mu.
func (g *claimStallGuard) recordDemandLocked(counts map[string]int, demand map[string]scaleCheckDemand) {
	probed := make(map[string]struct{}, len(counts)+len(demand))
	for name := range counts {
		probed[name] = struct{}{}
	}
	for name := range demand {
		probed[name] = struct{}{}
	}
	for name := range probed {
		t := g.templateFor(name)
		entry := demand[name]
		t.waiting = make(map[string]struct{}, len(entry.WorkBeadIDs))
		for _, id := range entry.WorkBeadIDs {
			if _, gone := g.left[id]; gone {
				continue
			}
			t.waiting[id] = struct{}{}
		}
	}
	clear(g.waitedBy)
	for name, t := range g.templates {
		for id := range t.waiting {
			by := g.waitedBy[id]
			if by == nil {
				by = map[string]struct{}{}
				g.waitedBy[id] = by
			}
			by[name] = struct{}{}
		}
	}
}

// sortedDemandTemplates is demand's templates in a stable order, so a pass's
// probe admissions do not depend on map order.
func sortedDemandTemplates(demand map[string]scaleCheckDemand) []string {
	names := make([]string, 0, len(demand))
	for name := range demand {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// overdueLocked counts every live, unclaimed seat awake for the claim
// deadline whose trigger still waits. Caller holds g.mu.
func (g *claimStallGuard) overdueLocked(now time.Time) []events.Event {
	ids := make([]string, 0, len(g.seats))
	for id, seat := range g.seats {
		if seat.settled || seat.closed || seat.claimed || seat.awake.IsZero() || now.Sub(seat.awake) < claimStallDeadline {
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return g.seats[ids[i]].awake.Before(g.seats[ids[j]].awake) })
	var alerts []events.Event
	for _, id := range ids {
		seat := g.seats[id]
		if !g.templateFor(seat.template).waits(seat.trigger) {
			continue
		}
		alerts = append(alerts, g.failedLocked(seat, seat.awake.Add(claimStallDeadline))...)
	}
	return alerts
}

// admittedLocked is how many of the held template's beads this pass counts,
// and the alert a probe that never woke raises. None while the hold stands.
// When it runs out, one: the probe's bead counts pass after pass until a seat
// created since is seen awake, because the v2 allocator writes the probe's row
// in one pass and starts it only in a later one that still wants it. Then
// none again, while the claim deadline measures the probe: counting its bead
// on would spawn a second seat once the probe's post-create protection
// lapses. A probe that has not woken within claimStallProbeGrace failed (its
// row never started), unless probeRefusedLocked: then the same probe gets
// another grace. One that woke and never reported (its work went away) is
// replaced by a fresh probe. Caller holds g.mu.
func (g *claimStallGuard) admittedLocked(template string, ep *claimStallEpisode, now time.Time) (int, []events.Event) {
	if ep.probing {
		woke := g.probeWokeLocked(template, ep)
		switch {
		case now.Before(ep.until) && woke:
			return 0, nil
		case now.Before(ep.until):
			return 1, nil
		case !woke && g.probeRefusedLocked(template, ep, now):
			ep.until = now.Add(claimStallProbeGrace)
			fmt.Fprintf(g.stderr, "claims-stall guard: the probe seat of %s on %s was refused for capacity; keeping it until %s\n", //nolint:errcheck // best-effort stderr
				template, claimStallProviderLabel(ep.provider), ep.until.UTC().Format(time.RFC3339))
			return 1, nil
		case !woke:
			return 0, g.probeFailedLocked(template, ep, fmt.Sprintf("did not start within %s", claimStallProbeGrace), now)
		}
	} else if now.Before(ep.until) {
		return 0, nil
	}
	ep.probing = true
	ep.probeAt = now
	ep.until = now.Add(claimStallProbeGrace)
	ep.starts, ep.otherFailed = nil, false
	fmt.Fprintf(g.stderr, "claims-stall guard: admitting one probe seat for %s on %s\n", template, claimStallProviderLabel(ep.provider)) //nolint:errcheck // best-effort stderr
	return 1, nil
}

// probeRefusedLocked reports whether ep's probe, not woken at the end of its
// grace, is to be re-armed: a start of it was refused for capacity within that
// grace, none of its starts ended any other way, no other seat of template
// failed since it was admitted, and that was less than claimStallProbeRearmFor
// ago. Caller holds g.mu.
func (g *claimStallGuard) probeRefusedLocked(template string, ep *claimStallEpisode, now time.Time) bool {
	if ep.otherFailed || now.Sub(ep.probeAt) >= claimStallProbeRearmFor {
		return false
	}
	grace := ep.until.Add(-claimStallProbeGrace) // when this grace began
	refused := false
	for id, s := range ep.starts {
		seat := g.seats[id]
		if seat == nil || seat.template != template || !ep.probes(seat) {
			continue
		}
		if s.other {
			return false
		}
		refused = refused || !s.refused.Before(grace)
	}
	return refused
}

// probeWokeLocked reports whether ep's probe has woken: a seat of template it
// admitted carries its wake. Caller holds g.mu.
func (g *claimStallGuard) probeWokeLocked(template string, ep *claimStallEpisode) bool {
	for _, seat := range g.seats {
		if seat.template == template && !seat.awake.IsZero() && ep.probes(seat) {
			return true
		}
	}
	return false
}

// claimStallGuards maps a normalized city path to its controller's guard, as
// claimLoopGuards does for the claim-loop guard: both demand passes reach it by
// city path, and a process that runs no controller registers none.
var claimStallGuards sync.Map // normalized city path → *claimStallGuard

// registerClaimStallGuard publishes g for cityPath until ctx ends, as
// registerClaimLoopGuard does.
func registerClaimStallGuard(ctx context.Context, cityPath string, g *claimStallGuard) (unregister func()) {
	key := normalizePathForCompare(cityPath)
	claimStallGuards.Store(key, g)
	unregister = func() { claimStallGuards.CompareAndDelete(key, g) }
	if ctx != nil {
		context.AfterFunc(ctx, unregister)
	}
	return unregister
}

// claimStallGuardFor is cityPath's registered guard, or nil.
func claimStallGuardFor(cityPath string) *claimStallGuard {
	if strings.TrimSpace(cityPath) == "" {
		return nil
	}
	g, ok := claimStallGuards.Load(normalizePathForCompare(cityPath))
	if !ok {
		return nil
	}
	return g.(*claimStallGuard)
}
