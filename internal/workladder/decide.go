package workladder

import (
	"slices"
	"time"
)

// Decide is one ladder pass for one seat (§6.3). It is pure: the same prev,
// obs and p give the same Decision (WL7).
//
// The steps, in order: reconcile the entries with obs.Outstanding (rungs only
// rise; a rise resets the count); reset counts on a new generation, and, on
// a pass that may act on the entry, on progress the seat made since its last
// nudge, whether or not the ladder saw it (a turn the provider failed is not
// progress); settle a pending release; then, only with the gate open, the
// runtime alive and the seat quiet, act on the due entries, earliest first:
// at most one Nudge per pass, and none within Base of the seat's last (WL3).
// An entry whose live read could not tell (obs.Hold) waits, kept as it is,
// and so does an entry whose last nudge's delivery is unsettled (a
// NoticeMark), which also holds the seat's nudge slot (WN1). A mark ends with its episode:
// a new generation, a rung rise and a progress reset clear it. Work whose
// seat waits on a person (Work.AwaitsHuman) is only ever nudged, a Cap after
// its wait began and a Cap apart after that, a WaitCap instead on a pass
// whose reading of the seat's turns shows the newest ended turn completed
// (dueOn). Its pending release is dropped, and the wait's start and its end
// each begin a new episode. A trigger still unclaimed when it is due after
// TriggerAlert counted nudges raises AlertTriggerUnanswered, once per entry,
// ahead of its recycle. A continuation or routed work past its threshold
// raises its unanswered alert once and keeps being nudged at Cap: neither is
// ever released or recycled.
//
// Before acting, on a pass that may act on the seat, the seat's rate-limit
// episode takes its step (rateLimit): it opens on an answered refusal, paces
// the seat paused while it stands, asks for at most one fresh restart and
// raises at most one alert, and closes on service, stale evidence or a
// changed conversation. A pass that restarts the seat fresh nudges nothing.
func Decide(prev Record, obs Observation, p Policy) Decision {
	p = p.withDefaults()
	now := obs.Now
	var acts []Action

	// 1-2. Reconcile entries; a new generation restarts every count.
	newGen := prev.V != 0 && prev.Gen != obs.Gen
	old := make(map[ClaimKey]Entry, len(prev.Entries))
	for _, e := range prev.Entries {
		old[e.Key] = clampEntry(e, now)
	}
	var entries []Entry
	for _, w := range outstanding(obs.Outstanding) {
		src, started := startedBy(obs, w)
		init := initialRung(w.Kind, started)
		e, ok := old[w.Key]
		switch {
		case !ok || e.Kind != w.Kind:
			ne := Entry{Key: w.Key, Kind: w.Kind, Rung: init, Since: now}
			if ok { // the same work under another kind keeps its recycle history
				ne.Recycles, ne.RecycleAt = e.Recycles, e.RecycleAt
			}
			if init == RungStarted {
				ne.Seed = src
			}
			e = ne
		default:
			if newGen {
				e.Attempts, e.Paused, e.Since, e.Unreleased, e.Refused, e.Notice = 0, 0, now, false, 0, NoticeMark{}
			}
			if init > e.Rung {
				e.Rung, e.Attempts, e.Paused, e.Since, e.Escalated, e.Unreleased, e.Refused, e.Notice = init, 0, 0, now, false, false, 0, NoticeMark{}
				if init == RungStarted {
					e.Seed = src
				}
			}
		}
		if e.AwaitsHuman != w.AwaitsHuman { // a wait on a person begins or ends: a new episode
			e.AwaitsHuman, e.Attempts, e.Paused, e.Since, e.Escalated, e.Unreleased, e.Refused, e.Notice = w.AwaitsHuman, 0, 0, now, false, false, 0, NoticeMark{}
			if e.AwaitsHuman {
				e.Last = now // the wait is paced from its start (dueAt)
			}
		}
		e = p.progressReset(e, obs)
		entries = append(entries, e)
	}
	next := Record{
		V: Version, Gen: obs.Gen, Entries: entries, LastNudge: minTime(prev.LastNudge, now), RecycledGen: prev.RecycledGen,
		Delivered: minTime(prev.Delivered, now), RateLimit: clampRateLimit(prev.RateLimit, now),
	}
	if newGen {
		next.Delivered = time.Time{}
	}
	idx := func(k ClaimKey) int { return slices.IndexFunc(next.Entries, func(e Entry) bool { return e.Key == k }) }

	// 3. A pending release: re-emit while the claim is still outstanding and
	// unstarted, clear it once it is gone or its seat waits on a person,
	// alarm if it raced a start.
	if r := prev.Release; r != nil {
		i := idx(r.Key)
		_, named := obs.Started[r.Key]
		switch {
		case obs.StartedRead && (named || (i >= 0 && next.Entries[i].Rung >= RungStarted)):
			acts = append(acts, Alert{Key: r.Key, Reason: AlertReleaseRacedStart})
		case i < 0 || next.Entries[i].Kind != KindClaim || next.Entries[i].AwaitsHuman:
		case !obs.StartedRead: // cannot re-prove unstarted; hold the mark, so the hook still refuses it
			next.Release = r
		default:
			next.Release = r
			acts = append(acts, Release{Key: r.Key})
		}
	}

	d := Decision{Next: next, Actions: acts}
	// 4. The seat's rate-limit episode, on a pass that may act on the seat.
	// A fresh restart ends the pass: the seat is restarted, not nudged.
	if p.rateLimit(&d, obs) {
		return p.settle(d, prev)
	}
	// 5-6. Held, not running, or not quiet: nothing more.
	if len(next.Entries) == 0 || !obs.seatActs() {
		return p.settle(d, prev)
	}

	// 7-8. Quiet: act on the due entries, earliest first. A degraded
	// provider or an open rate-limit episode paces the seat paused (WL4).
	paused := obs.Provider.Degraded || d.Next.RateLimit.Phase != RateLimitClear
	order := make([]int, 0, len(d.Next.Entries))
	for i, e := range d.Next.Entries {
		if obs.Hold[e.Key] || (d.Next.Release != nil && d.Next.Release.Key == e.Key) || !e.Notice.IsZero() {
			continue // a read that could not tell, being released, or its last nudge's delivery not yet settled
		}
		if !p.dueOn(e, obs, paused).After(now) {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return p.dueOn(d.Next.Entries[a], obs, paused).Compare(p.dueOn(d.Next.Entries[b], obs, paused))
	})
	// The seat's nudge slot: one per pass, none within Base of its last, and
	// none while a nudge's delivery is unsettled (a notice mark, WN1).
	nudged := anyMarked(d.Next) || (!d.Next.LastNudge.IsZero() && now.Sub(d.Next.LastNudge) < p.Base)
	for _, i := range order {
		e := &d.Next.Entries[i]
		nudge := func(paused bool) {
			if paused {
				e.Paused++
			} else {
				e.Attempts++
			}
			e.Last, d.Next.LastNudge = now, now
			nudged = true
			d.Actions = append(d.Actions, Nudge{Key: e.Key, Kind: e.Kind, Rung: e.Rung, Attempt: e.Attempts, Paused: paused})
		}
		t := p.threshold(e.Kind, e.Rung)
		switch {
		case paused: // WL4: deliver, never count, never escalate
			if !nudged {
				nudge(true)
			}
		case e.AwaitsHuman || e.Rung == RungEscalated || e.Attempts < t: // a wait on a person is only ever nudged
			if !nudged {
				if e.Kind == KindTrigger && !e.AwaitsHuman && !e.Escalated && e.Attempts >= p.TriggerAlert {
					e.Escalated = true
					d.Actions = append(d.Actions, Alert{Key: e.Key, Reason: AlertTriggerUnanswered})
				}
				nudge(false)
			}
		case e.Kind == KindTrigger:
			if nudged {
				continue
			}
			if !e.Escalated { // a cell from before the trigger alert, or a TriggerAlert at or past the threshold
				e.Escalated = true
				d.Actions = append(d.Actions, Alert{Key: e.Key, Reason: AlertTriggerUnanswered})
			}
			if e.RecycleAt.IsZero() || now.Sub(e.RecycleAt) >= p.RecycleRepost {
				e.RecycleAt, d.Next.RecycledGen = now, obs.Gen
				d.Actions = append(d.Actions, Recycle{Key: e.Key})
			}
			nudge(false)
		case e.Kind == KindContinuation || e.Kind == KindRouted: // only ever nudged: nothing to release or recycle
			if nudged {
				continue
			}
			if !e.Escalated {
				e.Escalated = true
				d.Actions = append(d.Actions, Alert{Key: e.Key, Reason: unansweredAlert(e.Kind)})
			}
			nudge(false)
		case e.Rung == RungClaimed:
			// WL2: the rung is claimed only while nothing names the key
			// started; the caller re-proves it by CAS before releasing.
			canRelease := d.Next.Release == nil && obs.StartedRead
			if _, named := obs.Started[e.Key]; named {
				canRelease = false
			}
			if !e.Unreleased {
				if !canRelease {
					continue
				}
				e.Last = now // a release that cannot finish is retried a backoff later
				d.Next.Release = &ReleaseMark{Key: e.Key, Gen: obs.Gen, At: now}
				d.Actions = append(d.Actions, Release{Key: e.Key})
				continue
			}
			// A release ran and did not finish: keep nudging at Cap, alert
			// once, and retry the release at the same pace.
			if nudged {
				continue
			}
			if canRelease {
				d.Next.Release = &ReleaseMark{Key: e.Key, Gen: obs.Gen, At: now}
				d.Actions = append(d.Actions, Release{Key: e.Key})
			}
			if !e.Escalated {
				e.Escalated = true
				d.Actions = append(d.Actions, Alert{Key: e.Key, Reason: AlertReleaseUnfinished})
			}
			nudge(false)
		case e.Recycles < p.MaxRecycles:
			e.Recycles++
			e.RecycleAt, e.Last, d.Next.RecycledGen = now, now, obs.Gen
			d.Actions = append(d.Actions, Recycle{Key: e.Key, KeepClaim: true}, Alert{Key: e.Key, Reason: AlertStartedRecycled})
		default:
			if nudged {
				continue
			}
			e.Rung, e.Escalated = RungEscalated, true
			d.Actions = append(d.Actions, Alert{Key: e.Key, Reason: AlertStartedUnanswered})
			nudge(false)
		}
	}
	return p.settle(d, prev)
}

// unansweredAlert is the alert a continuation or routed work raises, once,
// when it is due past its threshold unanswered.
func unansweredAlert(k Kind) string {
	if k == KindRouted {
		return AlertRoutedUnanswered
	}
	return AlertContinuationUnanswered
}

// progressReset restarts e's count when the seat made progress at least
// ProgressReset after e's last nudge, observed now or not (an outage, a
// hold, the ladder off). Progress is judged only on a pass that may act on
// e (acts); its evidence is progressAt's. The entry's grace restarts from
// that progress.
func (p Policy) progressReset(e Entry, obs Observation) Entry {
	if !obs.acts(e.Key) || e.Last.IsZero() || (e.Attempts == 0 && e.Paused == 0 && !e.Unreleased) {
		return e
	}
	at := obs.progressAt()
	if at.Before(e.Last.Add(p.ProgressReset)) {
		return e
	}
	e.Attempts, e.Paused, e.Unreleased, e.Refused, e.Since, e.Notice = 0, 0, false, 0, minTime(at, obs.Now), NoticeMark{}
	return e
}

// acts reports whether the pass may act on the entry keyed k: the gate open,
// the runtime alive, the seat quiet, and k's live read told. A pass that
// cannot act judges no progress: a busy seat's newest activity may be a turn
// still running toward a failure.
func (obs Observation) acts(k ClaimKey) bool {
	return !obs.Gate.Held && obs.Runtime == TriTrue && obs.Quiet.State == Quiescent && !obs.Hold[k]
}

// progressAt is the seat's newest progress. A turn the provider failed is
// not progress: when this conversation's reading shows the newest ended turn
// failed, it is the newest turn the provider completed (zero when none).
// Otherwise it is the activity clock: a family whose turns carry no outcome
// (Gemini records no turn end), a read that failed, or no read at all.
func (obs Observation) progressAt() time.Time {
	if t := obs.Turns; t.Read && t.Conv == obs.Conv && t.LastFailed {
		return t.ServedAt
	}
	return obs.LastActivity
}

// waitRedrive reports whether a wait on a person keeps the hourly pace (Cap)
// on this pass. It is left alone longer, a WaitCap (dueOn), only on
// positive evidence that its seat is fine: this conversation's reading
// shows the newest ended turn completed. Any other reading keeps the hourly
// pace: the newest turn failed (the turn the person's answer started may
// have died before it cleared the wait), was canceled or ended with no
// status (an end inferred after its CLI went idle or died), a turn open (the
// caller reads only a quiet seat's turns, so the turn may have died with no
// end recorded, or stopped at a dialog its idle read cannot classify), no
// turn at all, a reading of another conversation, or none (a family that
// records no turn outcomes, a read that failed, no turn source).
func (obs Observation) waitRedrive() bool {
	t := obs.Turns
	return !t.Read || t.Conv != obs.Conv || !t.LastCompleted
}

// clampEntry pulls e's times from a clock that ran ahead back to now, so a
// skewed stamp cannot hold the entry back by its skew.
func clampEntry(e Entry, now time.Time) Entry {
	e.Since, e.Last, e.RecycleAt, e.Notice.At = minTime(e.Since, now), minTime(e.Last, now), minTime(e.RecycleAt, now), minTime(e.Notice.At, now)
	return e
}

func minTime(t, now time.Time) time.Time {
	if t.After(now) {
		return now
	}
	return t
}

// dueAt is when a quiet seat's entry is next due: a grace after the entry
// (or its generation, or its last progress) started, else the backoff after
// its last nudge. While the seat is paced paused (a degraded provider, an
// open rate-limit episode) the backoff is PausedCap, both floor and cap:
// delivery goes on, at a steady pace. While the seat refuses nudges
// (Refused) PausedCap is the floor. A wait on a person is due a Cap after it
// began or after its last nudge (Last holds either), whatever a rung rise, a
// new generation, the seat's progress, the provider's health or a rate-limit
// episode do meanwhile: it paces a person, not the seat or the provider.
// That is the earliest it is due: on a pass whose reading shows its seat's
// newest turn completed, it is due a WaitCap after instead (dueOn).
func (p Policy) dueAt(e Entry, paused bool) time.Time {
	if e.AwaitsHuman {
		return e.Last.Add(p.Cap)
	}
	if e.Attempts == 0 && e.Paused == 0 && !e.Unreleased {
		return e.Since.Add(p.Grace)
	}
	iv := p.backoff(e)
	switch {
	case paused:
		iv = p.PausedCap
	case e.Refused > 0:
		iv = max(iv, p.PausedCap)
	}
	return e.Last.Add(iv)
}

// dueOn is when entry e is due on the pass that observes obs, paced paused
// or not: dueAt, except that a wait on a person whose seat's reading shows
// its newest turn completed (waitRedrive false) is due a WaitCap after it
// began or after its last nudge. That reading says the seat is fine, but
// not that the person's answer reached it: an answer that started no turn
// (a reply that asks for none, a wake that failed) leaves the asking turn
// the newest, completed, and only this nudge takes it up.
func (p Policy) dueOn(e Entry, obs Observation, paused bool) time.Time {
	if e.AwaitsHuman && !obs.waitRedrive() {
		return e.Last.Add(p.WaitCap)
	}
	return p.dueAt(e, paused)
}

// settle stamps each entry's Next and decides whether the cell changed:
// exactly when its stored text differs. Two empty cells are equal whatever
// their generations, so a seat with nothing outstanding and no rate-limit
// state never writes.
func (p Policy) settle(d Decision, prev Record) Decision {
	for i := range d.Next.Entries {
		d.Next.Entries[i].Next = p.dueAt(d.Next.Entries[i], false)
	}
	empty := func(r Record) bool { return len(r.Entries) == 0 && r.Release == nil && r.RateLimit.IsZero() }
	switch {
	case empty(d.Next) && (prev.V == 0 || empty(prev)):
		d.Changed = false
	default:
		d.Changed = !sameRecord(prev, d.Next)
	}
	return d
}

// sameRecord reports whether a and b store the same cell text (sameText),
// so no field the codec writes can be missed.
func sameRecord(a, b Record) bool { return sameText(a, b) }

// outstanding is ws deduplicated by key (the first wins) in key order.
func outstanding(ws []Work) []Work {
	out := make([]Work, 0, len(ws))
	seen := make(map[ClaimKey]bool, len(ws))
	for _, w := range ws {
		if w.Key.Bead == "" || seen[w.Key] {
			continue
		}
		seen[w.Key] = true
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b Work) int { return a.Key.compare(b.Key) })
	return out
}

// startedBy reports whether a claim is started and by what. An unreadable
// agent cell names every claim (fail safe). Triggers and continuations are
// never started: nothing has been handed out.
func startedBy(obs Observation, w Work) (StartSource, bool) {
	if w.Kind != KindClaim {
		return 0, false
	}
	if !obs.StartedRead {
		return SrcAgent, true
	}
	src, ok := obs.Started[w.Key]
	return src, ok
}

func initialRung(k Kind, started bool) Rung {
	switch {
	case k != KindClaim:
		return RungAssigned
	case started:
		return RungStarted
	default:
		return RungClaimed
	}
}

// ClearRelease is r without its pending release, when that release names key
// at generation gen: the lane's last step of a release that released the
// claim (§6.5 step 3). ok is false when r holds no such release.
func ClearRelease(r Record, key ClaimKey, gen int64) (Record, bool) {
	if r.Release == nil || r.Release.Key != key || r.Release.Gen != gen {
		return r, false
	}
	r.Release = nil
	return r, true
}

// ReleaseUnfinished is r after a release of key at gen ran to an outcome
// that did not release the claim (kept: no lane serves its route, or no
// single live hit; or failed): the release cleared, and the entry marked so
// it is nudged at Cap, with one alert, and the release retried at Cap.
func ReleaseUnfinished(r Record, key ClaimKey, gen int64, now time.Time) (Record, bool) {
	r, ok := ClearRelease(r, key, gen)
	if !ok {
		return r, false
	}
	r.Entries = slices.Clone(r.Entries)
	if i := slices.IndexFunc(r.Entries, func(e Entry) bool { return e.Key == key }); i >= 0 {
		r.Entries[i].Unreleased, r.Entries[i].Last = true, now
	}
	return r, true
}

// ReleaseFoundStarted is r after the release of key at gen found, on its
// live read, that the claim was handed to a turn of the seat (by src): the
// release cleared, and the entry started, with a fresh count. As a rung rise
// does, the new episode drops the old one's notice mark and refusals: the
// caller proposes no notice for that mark and withdraws one it proposed.
func ReleaseFoundStarted(r Record, key ClaimKey, gen int64, src StartSource, now time.Time) (Record, bool) {
	r, ok := ClearRelease(r, key, gen)
	if !ok {
		return r, false
	}
	r.Entries = slices.Clone(r.Entries)
	if i := slices.IndexFunc(r.Entries, func(e Entry) bool { return e.Key == key }); i >= 0 && r.Entries[i].Rung < RungStarted {
		e := &r.Entries[i]
		e.Rung, e.Attempts, e.Paused, e.Since, e.Escalated, e.Unreleased, e.Refused, e.Notice, e.Seed = RungStarted, 0, 0, now, false, false, 0, NoticeMark{}, src
	}
	return r, true
}

// refusedAlertAt is how many nudges in a row a seat refuses before its first
// nudge_refused alert, and refusedRealertEvery how many more it refuses
// before each repeat while the refusals go on (refusalAlerts). Refused
// nudges are paced at PausedCap or slower, so the repeat comes about every
// Cap at the default policy: hourly, the ladder's own steady pace.
const (
	refusedAlertAt      = 3
	refusedRealertEvery = int(DefaultCap / DefaultPausedCap)
)

// refusalAlerts reports whether refused, a seat's refusals in a row, is a
// count that raises the nudge_refused alert: the refusedAlertAt-th, then
// every refusedRealertEvery-th after it, so a seat that keeps refusing is
// re-alerted, never silenced after one alert.
func refusalAlerts(refused int) bool {
	return refused >= refusedAlertAt && (refused-refusedAlertAt)%refusedRealertEvery == 0
}

// NudgeRefused is r after the seat could not take the nudge of attempt
// about key that landed at now (a permission prompt, the runtime
// unavailable): the attempt is re-counted as paused, so it moves nothing
// toward escalation, and the entry backs off to PausedCap until a nudge is
// taken. alert is true when the refusals reach a count refusalAlerts names:
// the caller raises a nudge_refused alert. ok is false when r no longer
// holds that attempt.
func NudgeRefused(r Record, key ClaimKey, attempt int, now time.Time) (out Record, alert, ok bool) {
	i := slices.IndexFunc(r.Entries, func(e Entry) bool { return e.Key == key })
	if i < 0 || !r.Entries[i].Last.Equal(now) || r.Entries[i].Attempts != attempt {
		return r, false, false
	}
	r.Entries = slices.Clone(r.Entries)
	return r, recountPaused(&r.Entries[i], true), true
}

// NudgeDeferred is r after the runtime deferred the nudge of attempt about
// key that landed at now, typing nothing (a turn its keys would interrupt is
// running, runtime.ErrSessionBusy): the attempt is re-counted as paused, as
// a nudge that never reached the seat, and no refusal is counted, so it
// raises no nudge_refused alert. ok is false when r no longer holds that
// attempt.
func NudgeDeferred(r Record, key ClaimKey, attempt int, now time.Time) (out Record, ok bool) {
	i := slices.IndexFunc(r.Entries, func(e Entry) bool { return e.Key == key })
	if i < 0 || !r.Entries[i].Last.Equal(now) || r.Entries[i].Attempts != attempt {
		return r, false
	}
	r.Entries = slices.Clone(r.Entries)
	recountPaused(&r.Entries[i], false)
	return r, true
}

// NudgeDelivered is r after a direct nudge about key reached the seat at at
// (the caller's clock at the delivery attempt's start: a refusal answering
// the nudge may end before the delivery returns), in generation gen:
// the entry's refusals end, and the seat's Delivered moves to at when r is
// gen's cell and at is newer. A zero at moves nothing. ok is false when
// nothing changed (no write needed). The caller stamps every delivery that
// reached the seat, paused or not, one whose turn it never saw start
// included: an open rate-limit episode is confirmed only by a refusal of a
// nudge delivered after it opened, so an unstamped delivery confirms nothing.
func NudgeDelivered(r Record, key ClaimKey, gen int64, at time.Time) (Record, bool) {
	changed := false
	if r.V != 0 && r.Gen == gen {
		changed = noteDelivered(&r, at)
	}
	if i := slices.IndexFunc(r.Entries, func(e Entry) bool { return e.Key == key }); i >= 0 && r.Entries[i].Refused != 0 {
		r.Entries = slices.Clone(r.Entries)
		r.Entries[i].Refused = 0
		changed = true
	}
	return r, changed
}
