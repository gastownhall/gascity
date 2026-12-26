package main

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/workladder"
)

// gascity#8661: an on_demand configured named session is not pool-managed,
// so no claim retry reached the work routed to it. The ladder paces such a
// seat's ready routed work (gc.routed_to its identity, open, unassigned):
// nudged only, never released or recycled.

// namedLadderIdentity is the named seat's identity, its agent's routing
// identity (agentutil.RoutedToIdentity).
const namedLadderIdentity = "worker"

// namedLadderCfg is an on_demand configured named session over a non-pool
// agent.
func namedLadderCfg() *config.City {
	return &config.City{
		Workspace:     config.Workspace{Name: "c"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", Nudge: "configured claim nudge"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
}

// namedLadderCity is a ladderCity whose seat is namedLadderCfg's named
// session, running and quiet at generation 7, with the planner's snapshot of
// the work routed to it (routed, keyed by the city store).
type namedLadderCity struct {
	*ladderCity
	name   string
	routed []beads.Bead
	// store is the lane-capable sessions store the ladder reads the seat's
	// row through, and a lane host serving the seat would too.
	store laneTestStore
	// unreadable fails every live read of the work store.
	unreadable bool
}

// newNamedLadderCity is a running, quiet on_demand named seat.
func newNamedLadderCity(t *testing.T) *namedLadderCity {
	t.Helper()
	return newNamedLadderCityWith(t, namedLadderCfg(), nil)
}

// newNamedLadderCityWith is newNamedLadderCity over cfg, with the row's
// metadata overridden by meta (an empty value deletes the key).
func newNamedLadderCityWith(t *testing.T, cfg *config.City, meta map[string]string) *namedLadderCity {
	t.Helper()
	lts := newLaneTestStore() // its ID prefix opens the ladder's op journal over it
	sessions := lts.MemStore
	stampedMemStore(t, sessions)
	name := config.NamedSessionRuntimeName("c", cfg.Workspace, namedLadderIdentity)
	m := map[string]string{
		"session_name": name, "template": "worker", "state": "active", "generation": "7", "instance_token": "tok-7",
		"provider": "claude", "session_origin": "named", namedSessionMetadataKey: "true",
		namedSessionIdentityMetadata: namedLadderIdentity, namedSessionModeMetadata: "on_demand",
	}
	for k, v := range meta {
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	row, err := sessions.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: m})
	if err != nil {
		t.Fatal(err)
	}
	name = m["session_name"]
	sp := runningIdleClaimFake(t, name)
	sp.SetActivity(name, stepsTestNow.Add(-time.Hour))
	cityPath := t.TempDir()
	work := beads.NewMemStore()
	c := &ladderCity{t: t, sessions: sessions, work: work, sp: sp, rec: events.NewFake(), now: stepsTestNow, start: stepsTestNow, seat: row.ID}
	nc := &namedLadderCity{ladderCity: c, name: name, store: lts}
	c.env = externalReadsEnv{
		CityPath: cityPath, CityName: "c", Cfg: cfg, CityStore: blindWriteRefusingStore{inner: lts}, SP: sp,
		WorkLegs: testWorkLegs(cityPath, cfg, getFailingStore{Store: work, fail: &nc.unreadable}, nil),
	}
	c.lane, _ = newPoolStepsTestLane(c.env, nc.summary, func(r executionStalledRequest) { c.posted = append(c.posted, r) })
	c.lane.now = func() time.Time { return c.now }
	c.lane.events = c.rec
	return nc
}

// summary is the planner's last allocation: the ladderCity's, with the
// snapshot of the seat's routed work as ready routed work.
func (nc *namedLadderCity) summary() *allocSummary {
	s := nc.ladderCity.summary()
	for _, b := range nc.routed {
		s.ReadyRouted, s.ReadyRoutedRefs = append(s.ReadyRouted, b), append(s.ReadyRoutedRefs, "")
	}
	return s
}

// route adds an open, unassigned bead routed to to, as the planner's snapshot
// lists it, returning its ID.
func (nc *namedLadderCity) route(title, to string) string {
	nc.t.Helper()
	b, err := nc.work.Create(beads.Bead{Title: title, Type: "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: to}})
	if err != nil {
		nc.t.Fatal(err)
	}
	nc.routed = append(nc.routed, b)
	return b.ID
}

// routedStep adds an open, unassigned bead routed to the seat.
func (nc *namedLadderCity) routedStep(title string) string {
	return nc.route(title, namedLadderIdentity)
}

func (nc *namedLadderCity) nudges() int { return nc.sp.CountCalls("Nudge", nc.name) }

// nudgeMessages are the texts the seat was nudged with, in order.
func (nc *namedLadderCity) nudgeMessages() []string {
	var out []string
	for _, call := range nc.sp.Calls {
		if call.Method == "Nudge" && call.Name == nc.name {
			out = append(out, call.Message)
		}
	}
	return out
}

// ladderPayloads are nc's events of typ, decoded.
func (nc *namedLadderCity) ladderPayloads(typ string) []events.WorkLadderPayload {
	nc.t.Helper()
	var out []events.WorkLadderPayload
	for _, e := range nc.events(typ) {
		var p events.WorkLadderPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			nc.t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// at passes the step once at d after the start.
func (nc *namedLadderCity) at(d time.Duration) {
	nc.now = nc.start.Add(d)
	nc.pass()
}

// AC-1. A quiet, running named seat with work routed to it is nudged at
// the grace deadline, with its agent's configured nudge or, with none, the
// ladder's claim line, and the nudge is reported as routed work's.
func TestWorkLadderNudgesANamedSeatsRoutedWork(t *testing.T) {
	for _, tc := range []struct{ name, configured, want string }{
		{"configured nudge", "configured claim nudge", "configured claim nudge"},
		{"no configured nudge", "", ladderClaimedNudge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nc := newNamedLadderCity(t)
			nc.env.Cfg.Agents[0].Nudge = tc.configured
			id := nc.routedStep("the routed step")
			nc.at(0)
			nc.at(workladder.DefaultGrace - time.Second)
			if got := nc.nudges(); got != 0 {
				t.Fatalf("nudges before the grace = %d, want 0", got)
			}
			nc.at(workladder.DefaultGrace)
			if got := nc.nudgeMessages(); len(got) != 1 || got[0] != tc.want {
				t.Fatalf("nudges at the grace = %q, want one %q", got, tc.want)
			}
			nudged := nc.ladderPayloads(events.WorkNudged)
			if len(nudged) != 1 || nudged[0].BeadID != id || nudged[0].Kind != "routed" || nudged[0].SessionID != nc.seat {
				t.Fatalf("work.nudged %+v, want one about %s of kind routed", nudged, id)
			}
			if e := nc.entry(id); e.Kind.String() != "routed" || e.Attempts != 1 {
				t.Fatalf("entry %+v, want routed work nudged once", e)
			}
		})
	}
}

// AC-2. Routed work its named seat never claims is nudged at a backoff that
// reaches the hourly cap and never stops, with one routed_unanswered alert
// past the threshold, and is never released, recycled or restarted fresh:
// the seat holds no claim to give back, and a recycle of a named session is
// not the ladder's to ask for.
func TestWorkLadderPacesANamedSeatsUnansweredRoutedWork(t *testing.T) {
	nc := newNamedLadderCity(t)
	id := nc.routedStep("never claimed")
	var at []time.Duration
	nc.run(6*time.Hour, 30*time.Second, func() {
		for len(at) < nc.nudges() {
			at = append(at, nc.now.Sub(nc.start))
		}
	})
	m := func(mins, secs int) time.Duration {
		return time.Duration(mins)*time.Minute + time.Duration(secs)*time.Second
	}
	want := []time.Duration{m(1, 30), m(4, 30), m(10, 30), m(22, 30)}
	for h := 1; h <= 5; h++ {
		want = append(want, time.Duration(h)*time.Hour+m(22, 30))
	}
	if !slices.Equal(at, want) {
		t.Fatalf("nudged at %v, want %v", at, want)
	}
	if got := escalations(nc.ladderCity); !slices.Equal(got, []string{"routed_unanswered"}) {
		t.Fatalf("escalations %v, want one routed_unanswered", got)
	}
	if alerts := nc.ladderPayloads(events.WorkEscalated); alerts[0].BeadID != id {
		t.Fatalf("alert %+v, want it about %s", alerts[0], id)
	}
	if len(nc.posted) != 0 || len(nc.events(events.WorkRecycleRequested)) != 0 || len(nc.events(events.WorkReleased)) != 0 {
		t.Fatalf("recycles %+v (%d requested), releases %d: routed work is only nudged", nc.posted, len(nc.events(events.WorkRecycleRequested)), len(nc.events(events.WorkReleased)))
	}
	row := nc.row()
	if row.Metadata["restart_requested"] != "" || row.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("restart_requested %q, continuation_reset_pending %q: a named seat is never restarted fresh",
			row.Metadata["restart_requested"], row.Metadata["continuation_reset_pending"])
	}
	if e := nc.entry(id); e.Rung != workladder.RungAssigned || !e.Escalated || e.Recycles != 0 {
		t.Fatalf("entry %+v, want assigned, alerted, never recycled", e)
	}
}

// hasEntry reports whether the seat's ladder holds an entry for bead.
func (nc *namedLadderCity) hasEntry(bead string) bool {
	return slices.ContainsFunc(nc.cell().Entries, func(e workladder.Entry) bool { return e.Key.Bead == bead })
}

// AC-3. Before a nudge is sent the routed work is re-read live: work the
// planner's snapshot still lists but that is gone, no longer open, claimed,
// routed elsewhere or held is not nudged and leaves the ladder; work whose
// read cannot tell is not nudged and keeps its count.
func TestWorkLadderRereadsANamedSeatsRoutedWork(t *testing.T) {
	held := []string{beadmeta.DispatchHoldLabels[0]}
	for _, tc := range []struct {
		name   string
		change func(nc *namedLadderCity, id string) error
	}{
		{"deleted", func(nc *namedLadderCity, id string) error { return nc.work.Delete(id) }},
		{"closed", func(nc *namedLadderCity, id string) error { return nc.work.Close(id) }},
		{"claimed", func(nc *namedLadderCity, id string) error {
			st, who := "in_progress", nc.seat
			return nc.work.Update(id, beads.UpdateOpts{Status: &st, Assignee: &who})
		}},
		{"assigned while open", func(nc *namedLadderCity, id string) error {
			who := "someone-else"
			return nc.work.Update(id, beads.UpdateOpts{Assignee: &who})
		}},
		{"rerouted", func(nc *namedLadderCity, id string) error {
			return nc.work.Update(id, beads.UpdateOpts{Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "elsewhere"}})
		}},
		{"held", func(nc *namedLadderCity, id string) error {
			return nc.work.Update(id, beads.UpdateOpts{Labels: held})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nc := newNamedLadderCity(t)
			id := nc.routedStep("changed after the snapshot")
			nc.at(0)
			if err := tc.change(nc, id); err != nil {
				t.Fatal(err)
			}
			nc.at(workladder.DefaultGrace)
			if got := nc.nudges(); got != 0 {
				t.Fatalf("nudges = %d, want none: the live read disproves the work", got)
			}
			if nc.hasEntry(id) {
				t.Fatalf("entry %+v kept, want it dropped", nc.entry(id))
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		nc := newNamedLadderCity(t)
		id := nc.routedStep("on a store that stops answering")
		nc.at(0)
		before := nc.entry(id)
		nc.unreadable = true
		nc.at(workladder.DefaultGrace)
		if got := nc.nudges(); got != 0 {
			t.Fatalf("nudges = %d, want none while the work cannot be read", got)
		}
		if e := nc.entry(id); e.Attempts != before.Attempts || e.Kind != workladder.KindRouted {
			t.Fatalf("entry %+v, want %+v kept", e, before)
		}
	})
}

// AC-4. A row a `gc rig add --adopt` requalification renamed in place keeps
// the bare runtime name it was renamed under (keepsRequalifiedRuntimeName),
// and the ladder keeps pacing its routed work: the rename moved identities,
// never the runtime.
func TestWorkLadderPacesARequalifiedNamedSeat(t *testing.T) {
	cfg := namedLadderCfg()
	cfg.Agents[0].BindingName = "support"
	cfg.NamedSessions[0].BindingName = "support"
	nc := newNamedLadderCityWith(t, cfg, map[string]string{
		namedSessionIdentityMetadata: "support." + namedLadderIdentity,
		"alias_history":              namedLadderIdentity,
	})
	if want := config.NamedSessionRuntimeName("c", cfg.Workspace, namedLadderIdentity); nc.name != want {
		t.Fatalf("runtime name %q, want the bare identity's %q", nc.name, want)
	}
	id := nc.route("the routed step", "support."+namedLadderIdentity)
	nc.at(0)
	nc.at(workladder.DefaultGrace)
	if got := nc.nudges(); got != 1 {
		t.Fatalf("nudges = %d, want the grace nudge for the renamed seat", got)
	}
	if e := nc.entry(id); e.Kind != workladder.KindRouted || e.Attempts != 1 {
		t.Fatalf("entry %+v, want routed pacing for the renamed seat", e)
	}
}

// AC-4. Only an eligible named seat's ready routed work is paced: an
// always-mode or pool-managed seat, one whose spec does not route under its
// identity, one running under another runtime name, a one-shot agent's, one
// whose spec the config removed or whose bare identity a binding requalified
// away gets no routed entry and no nudge, and neither does an eligible seat
// whose only work is assigned or only its trigger stamp.
func TestWorkLadderPacesOnlyAnEligibleNamedSeatsRoutedWork(t *testing.T) {
	withCfg := func(edit func(*config.City)) *config.City {
		cfg := namedLadderCfg()
		edit(cfg)
		return cfg
	}
	for _, tc := range []struct {
		name string
		cfg  *config.City
		meta map[string]string
		work func(nc *namedLadderCity) string
		want bool
	}{
		{name: "eligible", want: true},
		{name: "always mode", cfg: withCfg(func(c *config.City) { c.NamedSessions[0].Mode = "always" }), meta: map[string]string{namedSessionModeMetadata: "always"}},
		{name: "pool managed", meta: map[string]string{"pool_managed": "true"}},
		{name: "routes under another identity", cfg: withCfg(func(c *config.City) { c.Agents[0].PoolName = "pool" })},
		{name: "another runtime name", meta: map[string]string{"session_name": "worker-elsewhere"}},
		{name: "one-shot agent", cfg: withCfg(func(c *config.City) { c.Agents[0].Lifecycle = config.AgentLifecycleOneShot })},
		// the row keeps the runtime name its identity resolved to while the
		// spec still existed
		{name: "spec the config removed", cfg: withCfg(func(c *config.City) { c.NamedSessions = nil })},
		// the row still carries its pre-adoption bare identity and the
		// runtime name that identity resolved to; its demand now routes
		// under the binding's qualified name, not this row's bare one
		{name: "bare identity a binding requalified away", cfg: withCfg(func(c *config.City) {
			c.Agents[0].BindingName = "support"
			c.NamedSessions[0].BindingName = "support"
		})},
		{name: "only assigned work", work: func(nc *namedLadderCity) string {
			id := nc.routedStep("assigned to the seat")
			who := nc.name
			if err := nc.work.Update(id, beads.UpdateOpts{Assignee: &who}); err != nil {
				nc.t.Fatal(err)
			}
			nc.routed[len(nc.routed)-1].Assignee = who
			return id
		}},
		{name: "only a trigger stamp", work: func(nc *namedLadderCity) string {
			id := nc.route("the seat's trigger", "")
			nc.setRow(map[string]string{beadmeta.TriggerBeadIDMetadataKey: id})
			return id
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			if cfg == nil {
				cfg = namedLadderCfg()
			}
			nc := newNamedLadderCityWith(t, cfg, tc.meta)
			work := tc.work
			if work == nil {
				work = func(nc *namedLadderCity) string { return nc.routedStep("routed to the seat") }
			}
			id := work(nc)
			nc.at(0)
			nc.at(workladder.DefaultGrace)
			nc.at(3 * workladder.DefaultGrace)
			if got, entered := nc.nudges() > 0, nc.hasEntry(id); got != tc.want || entered != tc.want {
				t.Fatalf("nudged %v, entry %v: want both %v", got, entered, tc.want)
			}
		})
	}
}

// AC-5. A named seat whose rate-limit episode stands confirmed is never
// restarted fresh: a fresh conversation is not the ladder's to impose on a
// named session. The restart is held as named_session, with one held alert
// and one held move, and the seat's routed work stays paced paused.
func TestWorkLadderHoldsANamedSeatsFreshRestart(t *testing.T) {
	nc := newNamedLadderCity(t)
	id := nc.routedStep("routed during the episode")
	nc.at(0)
	nc.now = nc.start.Add(2 * time.Hour)
	delivered, since := nc.now.Add(-5*time.Minute), nc.now.Add(-workladder.DefaultPausedCap-time.Minute)
	r := nc.cell()
	r.Delivered, r.LastNudge = delivered, delivered
	r.RateLimit = workladder.RateLimit{Phase: workladder.RateLimitOpen, Since: since, Checked: since, Conv: rowConversation(nc.row().Metadata)}
	for i := range r.Entries {
		r.Entries[i].Attempts, r.Entries[i].Last = 2, delivered
	}
	nc.setRow(map[string]string{session.WorkLadderKey: workladder.EncodeLadder(r)})
	turns := &fakeLadderTurns{}
	turns.install(nc.ladderCity)
	refused := func(id string, ago time.Duration) runtime.EndedTurn {
		return runtime.EndedTurn{TurnID: id, EndedAt: nc.now.Add(-ago), Status: runtime.TurnStatusFailed, Failure: coolingRefusal}
	}
	turns.hist = runtime.TurnHistory{Recent: []runtime.EndedTurn{refused("t2", time.Minute), refused("t1", 2*time.Minute)}}
	before := nc.nudges()
	nc.run(time.Hour, 30*time.Second, nil)
	row := nc.row()
	if row.Metadata["restart_requested"] != "" || row.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("restart_requested %q, continuation_reset_pending %q: a named seat is never restarted fresh, moves %v",
			row.Metadata["restart_requested"], row.Metadata["continuation_reset_pending"], rateLimitedMoves(t, nc.ladderCity))
	}
	if got := rateLimitedMoves(t, nc.ladderCity); !slices.Equal(got, []string{"held(named_session)"}) {
		t.Fatalf("moves %v, want one held(named_session)", got)
	}
	if got := escalations(nc.ladderCity); !slices.Equal(got, []string{workladder.AlertRateLimitedHeld}) {
		t.Fatalf("escalations %v, want one held alert", got)
	}
	if rl := nc.cell().RateLimit; rl.Phase != workladder.RateLimitOpen || rl.Alerted != workladder.AlertRateLimitedHeld {
		t.Fatalf("episode %+v, want it open and alerted held", rl)
	}
	if nc.nudges() == before || nc.entry(id).Kind != workladder.KindRouted {
		t.Fatalf("nudges %d after %d, entry %+v: want the routed work still paced", nc.nudges(), before, nc.entry(id))
	}
}

// AC-6. A snapshot that did not list every store (partial) and omits the
// routed work neither drops its entry nor resets its count: the ladder
// carries it until a live re-read, when it falls due, proves it gone (the
// entry leaves) or still the seat's ready routed work (it is nudged and
// counted on); a read that cannot tell keeps it as it was.
func TestWorkLadderCarriesANamedSeatsRoutedWorkPastAPartialSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(nc *namedLadderCity, id string)
		nudged bool
		kept   bool
	}{
		{name: "still routed to the seat", nudged: true, kept: true},
		{name: "closed", change: func(nc *namedLadderCity, id string) {
			if err := nc.work.Close(id); err != nil {
				nc.t.Fatal(err)
			}
		}},
		{name: "unreadable", change: func(nc *namedLadderCity, _ string) { nc.unreadable = true }, kept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nc := newNamedLadderCity(t)
			id := nc.routedStep("on a store the snapshot missed")
			nc.at(0)
			nc.at(workladder.DefaultGrace)
			before := nc.entry(id)
			nc.partial, nc.routed = true, nil
			nc.at(halfPast(2)) // not yet due: carried as it was
			if e := nc.entry(id); e.Attempts != before.Attempts || e.Kind != workladder.KindRouted {
				t.Fatalf("entry %+v under a partial snapshot, want %+v carried", e, before)
			}
			if tc.change != nil {
				tc.change(nc, id)
			}
			nudges := nc.nudges()
			nc.at(halfPast(4)) // due: re-read live
			if got := nc.nudges() > nudges; got != tc.nudged {
				t.Fatalf("nudged %v at the due pass, want %v", got, tc.nudged)
			}
			if got := nc.hasEntry(id); got != tc.kept {
				t.Fatalf("entry kept %v, want %v", got, tc.kept)
			}
			want := before.Attempts
			if tc.nudged {
				want++
			}
			if tc.kept && nc.entry(id).Attempts != want {
				t.Fatalf("entry %+v, want %d attempts", nc.entry(id), want)
			}
		})
	}
}

// laneCity is nc with a lane host serving its seat, so the ladder's nudges
// to the named seat are conversation-lane notices, as a served seat's are
// (W5): no keystroke is typed while the notice sits queued.
func (nc *namedLadderCity) laneCity() *ladderLaneCity {
	nc.t.Helper()
	lc := &ladderLaneCity{ladderCity: nc.ladderCity, f: &laneFixture{
		dir: nc.env.CityPath, cfg: nc.env.Cfg, store: nc.store, sp: nc.sp, clk: &laneTestClock{now: nc.now},
		id: nc.seat, name: nc.name, token: "tok-7", started: true,
	}}
	lc.register("message")
	return lc
}

// AC-7. A named seat's ladder notice does not outlive the ladder: turning
// work_ladder off stands the seat down through the same fenced notice path
// as a pool seat's. A notice still pending is canceled by the ladder and
// folded out of the cell (re-counted paused, never counted refused); one
// already in flight keeps the cancel as a request until the lane closes it,
// then settles; and no further named claim retry is issued.
func TestWorkLadderOffStandsDownANamedSeat(t *testing.T) {
	// marked routes one step and runs past the grace: the nudge the ladder
	// decides is one queued notice, not a typed keystroke.
	marked := func(t *testing.T) (*namedLadderCity, *ladderLaneCity, string) {
		t.Helper()
		nc := newNamedLadderCity(t)
		lc := nc.laneCity()
		id := nc.routedStep("routed when the ladder went off")
		nc.run(2*time.Minute, 30*time.Second, nil)
		op := lc.onlyOp()
		if got := nc.nudges(); got != 0 {
			t.Fatalf("typed nudges = %d, want the grace nudge queued as a notice", got)
		}
		if e := nc.entry(id); e.Notice.Op != op.ID {
			t.Fatalf("entry %+v, want its notice %s marked", e, op.ID)
		}
		return nc, lc, id
	}
	off := func(nc *namedLadderCity) {
		nc.env.Cfg.Daemon.WorkLadder = "off"
		nc.pass()
	}
	withdrawn := func(t *testing.T, nc *namedLadderCity, lc *ladderLaneCity, id, op string) {
		t.Helper()
		if got := lc.op(op); got.Status != opjournal.StatusClosed || got.Outcome.Arm != opjournal.ArmCanceled || got.Cancel.By != ladderNoticePrincipal {
			t.Fatalf("op %s %s outcome %+v cancel %+v, want canceled by the ladder", op, got.Status, got.Outcome, got.Cancel)
		}
		if e := nc.entry(id); !e.Notice.IsZero() || e.Attempts != 0 || e.Paused != 1 || e.Refused != 0 {
			t.Fatalf("entry %+v, want the mark withdrawn: re-counted paused, never counted refused", e)
		}
	}
	t.Run("never proposed", func(t *testing.T) {
		nc := newNamedLadderCity(t)
		id := nc.routedStep("routed when the ladder went off")
		nc.at(0)
		e := nc.entry(id)
		e.Attempts, e.Last = 1, nc.now
		e.Notice = workladder.NoticeMark{Op: "gc-op-neverproposed", At: nc.now}
		nc.setRow(map[string]string{session.WorkLadderKey: workladder.EncodeLadder(workladder.Record{V: 1, Gen: 7, Entries: []workladder.Entry{e}})})
		nc.env.Cfg.Daemon.WorkLadder = "off"
		nc.at(time.Minute)
		if e := nc.entry(id); !e.Notice.IsZero() || e.Attempts != 0 || e.Paused != 1 || e.Refused != 0 {
			t.Fatalf("entry %+v, want the notice withdrawn, not refused", e)
		}
		if got := nc.nudges(); got != 0 {
			t.Fatalf("nudges = %d with the ladder off, want none", got)
		}
	})
	t.Run("pending", func(t *testing.T) {
		nc, lc, id := marked(t)
		op := lc.onlyOp()
		off(nc)
		withdrawn(t, nc, lc, id, op.ID)
		// Off means off: no further notice is proposed and nothing is typed.
		nc.run(5*time.Minute, 30*time.Second, nil)
		if got := nc.nudges(); got != 0 {
			t.Fatalf("typed nudges = %d with the ladder off", got)
		}
		if ops := lc.ladderOps(); len(ops) != 0 {
			t.Fatalf("open ladder notices %+v with the ladder off", ops)
		}
	})
	t.Run("in flight", func(t *testing.T) {
		nc, lc, id := marked(t)
		op := lc.onlyOp()
		lc.startOp(op.ID)
		off(nc)
		if got := lc.op(op.ID); got.Status != opjournal.StatusExecuting || got.Cancel.By != ladderNoticePrincipal {
			t.Fatalf("op %s cancel %+v, want the cancel requested while the lane delivers", got.Status, got.Cancel)
		}
		if e := nc.entry(id); e.Notice.Op != op.ID {
			t.Fatalf("entry %+v, want the mark kept while the lane decides", e)
		}
		lc.closeOp(op.ID, opjournal.Outcome{Arm: opjournal.ArmCanceled})
		nc.run(30*time.Second, 30*time.Second, nil)
		withdrawn(t, nc, lc, id, op.ID)
		if ops := lc.ladderOps(); len(ops) != 0 || nc.nudges() != 0 {
			t.Fatalf("open ladder notices %+v, typed nudges %d after the stand-down", ops, nc.nudges())
		}
	})
}
