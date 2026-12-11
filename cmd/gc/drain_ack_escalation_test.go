package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// The seven-seat specimen, built to the PRODUCTION shape.
//
// Seven live seats sat in state=draining / state_reason=drain-ack-stop-pending
// for two days. Their agents behaved correctly: `gc runtime drain-ack` wrote
// GC_DRAIN_ACK=1 and GC_DRAIN_ACK_SOURCE=agent on the pane, and each agent
// printed NO_ROUTED_WORK, acked, and ended its TURN — but not its RUNTIME.
//
// GC_DRAIN_ACK_SOURCE=agent is the load-bearing detail and the one an earlier
// revision of these tests got wrong. The reminder pass refuses to remind a pane
// that already carries an agent-authored ack (drainReminderAckPin), and
// correctly so, so drain_reminder_count can NEVER be written for this
// population. Any escalation gated solely on the reminder budget is therefore
// unreachable for exactly the seats it was written for. The fixture below
// carries source=agent for that reason; the reminder-budget arm is exercised as
// a control, not as the headline.
type escalationEnv struct {
	t        *testing.T
	sp       *runtime.Fake
	store    beads.Store
	clk      *clock.Fake
	bead     beads.Bead
	out      *synchronizedBuffer
	rec      *capturingRecorder
	cfg      *config.City
	cityPath string
	name     string
	now      time.Time
	// subreapers models the child subreapers (a `systemd --user` manager) this
	// session runs under; the empty set means a plain-init host.
	subreapers pidutil.Subreapers
	// poke counts controller pokes. It is a pointer so escalationEnv stays
	// copyable (the constructor assigns through *env).
	poke *callCounter
}

// callCounter counts calls made from the detached termination goroutine, which
// runs concurrently with the assertions.
type callCounter struct {
	mu    sync.Mutex
	calls int
}

func (c *callCounter) record() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
}

func (c *callCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func newEscalationEnv(t *testing.T) *escalationEnv {
	t.Helper()
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	sp := runtime.NewFake()
	store := beads.NewMemStore()
	name := "gc-city-worker-1"
	cityPath := t.TempDir()
	// Two days wedged, matching the incident.
	drainAt := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)

	bead, err := store.Create(beads.Bead{
		Title: "session",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			"session_name":   name,
			"template":       "worker",
			"generation":     "3",
			"state":          string(sessionpkg.StateDraining),
			"state_reason":   sessionpkg.DrainAckStopPendingReason,
			"drain_at":       drainAt,
			"instance_token": "tok-a",
			"pool_managed":   "true",
			"work_dir":       t.TempDir(),
			"provider":       "claude",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	// The live pane. GC_SESSION_ID/GC_CITY_PATH are what the process-table
	// scanner discovers by, and the city attribution is what keeps a forced
	// termination from reaching a sibling city.
	if err := sp.Start(context.Background(), name, runtime.Config{Env: map[string]string{
		"GC_SESSION_ID": bead.ID,
		"GC_CITY_PATH":  cityPath,
	}}); err != nil {
		t.Fatalf("start fake session: %v", err)
	}
	mustSetMeta(t, sp, name, reconcilerDrainAckSourceKey, drainAckSourceAgentValue)
	mustSetMeta(t, sp, name, "GC_DRAIN_ACK", "1")
	sp.SetActivity(name, now.Add(-30*time.Minute))
	// The defining property of the wedge: the ordinary provider stop does NOT
	// terminate this pane. That is why the pre-existing loop — which re-issues
	// exactly that stop every tick — never clears these rows, and it is why the
	// escalation has to reach for a different mechanism rather than the same one.
	sp.StopLeavesRunning = map[string]bool{name: true}

	env := &escalationEnv{}
	prevSubreapers := drainAckDetectSubreapers
	drainAckDetectSubreapers = func() (pidutil.Subreapers, error) { return env.subreapers, nil }
	t.Cleanup(func() { drainAckDetectSubreapers = prevSubreapers })

	// Keep the confirm-dead loop short; production bounds would add 6s per test.
	prevTimeout, prevPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll = 20*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll = prevTimeout, prevPoll
	})

	*env = escalationEnv{
		t: t, sp: sp, store: store, clk: &clock.Fake{Time: now},
		bead: bead, out: &synchronizedBuffer{}, rec: &capturingRecorder{},
		cfg:      &config.City{Agents: []config.Agent{{Name: "worker", StartCommand: "true"}}},
		cityPath: cityPath, name: name, now: now, poke: &callCounter{},
	}

	// The escalation pokes the controller on its outcome arms, exactly as the
	// ordinary async stop does. Swap the seam for every escalation test: left
	// un-swapped it dials the HOST's controller and then its supervisor socket
	// from inside `go test`, and it is also what lets a test assert the poke.
	// (Tests using this env therefore must not call t.Parallel.)
	prevPoke := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(string, reconcilekey.Key) error {
		env.poke.record()
		return nil
	}
	t.Cleanup(func() { drainAckAsyncStopPokeController = prevPoke })
	return env
}

func (e *escalationEnv) info() sessionpkg.Info {
	e.t.Helper()
	got, err := e.store.Get(e.bead.ID)
	if err != nil {
		e.t.Fatalf("read session bead: %v", err)
	}
	return seedSessionInfo(got)
}

func (e *escalationEnv) setMeta(kvs map[string]string) {
	e.t.Helper()
	if err := e.store.SetMetadataBatch(e.bead.ID, kvs); err != nil {
		e.t.Fatalf("set session metadata: %v", err)
	}
}

func (e *escalationEnv) status() string {
	e.t.Helper()
	got, err := e.store.Get(e.bead.ID)
	if err != nil {
		e.t.Fatalf("read session bead: %v", err)
	}
	return got.Status
}

// finalize runs one reconcile tick's stop-pending pass and waits for any
// detached termination it queued, so assertions see a settled world.
func (e *escalationEnv) finalize() {
	e.t.Helper()
	tracker := &asyncStartTracker{}
	finalizeDrainAckStopPendingSessions(
		e.cityPath, e.cfg, e.sp, beads.SessionStore{Store: e.store}, testSeatWork(e.cityPath, e.cfg, beads.SessionStore{Store: e.store}, nil),
		[]sessionpkg.Info{e.info()}, nil, newDrainTracker(), tracker,
		e.clk, e.rec, e.out,
	)
	tracker.wait(10 * time.Second)
}

// finalizeOnTick runs the pass WITHOUT waiting, returning how long the
// synchronous tick itself took.
func (e *escalationEnv) finalizeOnTick() time.Duration {
	e.t.Helper()
	tracker := &asyncStartTracker{}
	start := time.Now()
	finalizeDrainAckStopPendingSessions(
		e.cityPath, e.cfg, e.sp, beads.SessionStore{Store: e.store}, testSeatWork(e.cityPath, e.cfg, beads.SessionStore{Store: e.store}, nil),
		[]sessionpkg.Info{e.info()}, nil, newDrainTracker(), tracker,
		e.clk, e.rec, e.out,
	)
	elapsed := time.Since(start)
	tracker.wait(10 * time.Second)
	return elapsed
}

func (e *escalationEnv) escalations() []events.Event {
	var out []events.Event
	for _, ev := range e.rec.events {
		if ev.Type == events.SessionDrainStopEscalated {
			out = append(out, ev)
		}
	}
	return out
}

// forcedEscalations are the escalation events of a row the pass forced, or
// tried to: every outcome but the report of a seat it would not force because
// it still owns work (drainAckEscalationHeldWork). A seat holding work must
// produce none of them.
func (e *escalationEnv) forcedEscalations() []events.Event {
	var out []events.Event
	for _, ev := range e.escalations() {
		if !strings.Contains(ev.Message, drainAckEscalationHeldWork) {
			out = append(out, ev)
		}
	}
	return out
}

// heldWorkReports are the escalation events that report a seat left alone
// because it still owns work.
func (e *escalationEnv) heldWorkReports() []events.Event {
	var out []events.Event
	for _, ev := range e.escalations() {
		if strings.Contains(ev.Message, drainAckEscalationHeldWork) {
			out = append(out, ev)
		}
	}
	return out
}

// terminatedPIDs returns the PIDs actually force-terminated, in call order. A
// session can produce several scan hits — its pane root plus anything that
// merely inherited GC_SESSION_ID — so WHICH pid was signaled is the assertion
// that matters, not how many.
func (e *escalationEnv) terminatedPIDs() []int {
	var out []int
	for _, c := range e.sp.SnapshotCalls() {
		if c.Method == "TerminateRuntime" {
			pid, err := strconv.Atoi(c.Value)
			if err != nil {
				e.t.Fatalf("TerminateRuntime call recorded a non-numeric pid %q", c.Value)
			}
			out = append(out, pid)
		}
	}
	return out
}

// seedInheritedEnvDaemon models a process that merely INHERITED the seat's
// GC_SESSION_ID: the managed-Dolt scope watchdog is the traced instance. It is
// re-exec'd with Setpgid and the agent's environment verbatim, so it carries the
// same session id and city, leads its own process group, and reparents to init.
// The real tmux scanner keys tracked-ness by SESSION ID, so it stamps IsTracked
// and this seat's ProviderName onto that process too.
func (e *escalationEnv) seedInheritedEnvDaemon(pid int, comm string) {
	e.seedInheritedEnvDaemonWithParent(pid, 1, comm)
}

// seedInheritedEnvDaemonWithParent is seedInheritedEnvDaemon with an explicit
// parent, so a test can model BOTH orphan topologies: reparent-to-init (ppid 1)
// and reparent-to-`systemd --user` (ppid = the user manager, a large live pid).
func (e *escalationEnv) seedInheritedEnvDaemonWithParent(pid, ppid int, comm string) {
	e.sp.ExtraRuntimes = append(e.sp.ExtraRuntimes, runtime.LiveRuntime{
		SessionID:    e.bead.ID,
		City:         e.cityPath,
		PID:          pid,
		PPID:         ppid,
		Name:         comm,
		ProviderName: e.name,
		IsTracked:    true,
	})
}

func (e *escalationEnv) terminateCalls() int {
	n := 0
	for _, c := range e.sp.SnapshotCalls() {
		if c.Method == "TerminateRuntime" {
			n++
		}
	}
	return n
}

// spendReminderBudget drives the reminder arm to exhaustion. Only reachable
// when the pane is NOT agent-acked, which is exactly the point.
func (e *escalationEnv) spendReminderBudget() {
	e.t.Helper()
	mustSetMeta(e.t, e.sp, e.name, reconcilerDrainAckSourceKey, reconcilerDrainAckSourceValue)
	for i := 0; i < drainReminderMaxAttempts; i++ {
		e.clk.Time = e.now.Add(time.Duration(i) * drainReminderInterval)
		if got := remindStopPendingDrain(e.sp, e.store, e.info(), e.clk, e.out); got != drainReminderDelivered {
			e.t.Fatalf("attempt %d outcome = %v, want delivered", i+1, got)
		}
	}
	e.clk.Time = e.now.Add(drainReminderMaxAttempts * drainReminderInterval)
}

// THE PIN. An AGENT-ACKED seat past its bound must escalate. This is the
// population the fix exists for, and the arm that serves it cannot be the
// reminder budget: with source=agent, drain_reminder_count is never written, so
// a budget-only gate refuses forever and the row loops exactly as it did before.
func TestEscalationFiresForTheAgentAckedWedgedSeat(t *testing.T) {
	e := newEscalationEnv(t)

	// Precondition: the reminder budget is, and stays, unspendable here.
	bead, err := e.store.Get(e.bead.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if drainRemindersSpent(bead, e.clk.Time) {
		t.Fatal("fixture is not the agent-acked population: its reminder budget reads as spent")
	}

	e.finalize()

	evs := e.escalations()
	if len(evs) != 1 {
		t.Fatalf("escalation events = %d, want 1 — an agent-acked seat past its bound never escalates", len(evs))
	}
	if evs[0].SessionID != e.bead.ID {
		t.Errorf("event SessionID = %q, want %q", evs[0].SessionID, e.bead.ID)
	}
	if evs[0].Payload == nil {
		t.Error("escalation event carries no typed payload")
	}
	// The ordinary provider stop is what has already failed on this row every
	// tick, so the escalation must apply the force the ordinary path lacks.
	if e.terminateCalls() == 0 {
		t.Error("no process-table termination attempted; the escalation re-sent the same stop that has been failing")
	}
	got, err := e.store.Get(e.bead.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Metadata[drainAckEscalationAtKey] == "" {
		t.Error("no durable escalation attempt recorded; the attempt would be re-paid every tick")
	}
}

// Control for the pin above: the reminder-budget arm still serves the
// non-agent-acked population.
func TestEscalationFiresForTheReminderExhaustedSeat(t *testing.T) {
	e := newEscalationEnv(t)
	e.spendReminderBudget()

	e.finalize()

	if n := len(e.escalations()); n != 1 {
		t.Fatalf("escalation events = %d, want 1", n)
	}
	if e.terminateCalls() == 0 {
		t.Error("no process-table termination attempted")
	}
}

// The escalation must NOT close the bead. Closing is the finalizer's own
// fresh-observation arm on a later tick: confirmDrainAckRuntimeDead reports true
// on a definite token MISMATCH (meaning "another runtime owns this name now"),
// and closing on that would free the bead while a live pane still holds the
// runtime name — the pool's next create fails the same way, and the event would
// claim a kill that never happened.
func TestEscalationNeverClosesTheBeadItself(t *testing.T) {
	e := newEscalationEnv(t)

	e.finalize()

	if got := e.status(); got == "closed" {
		t.Error("the escalation closed the bead while its runtime was still alive; the name is not released and the pool cannot reuse it")
	}
}

// MAJOR: the kill must not run on the reconcile tick. The confirm-dead loop plus
// the process-table walk are seconds each; paid inline for N wedged rows they
// would stall every controller tick and starve the pool respawn, order dispatch
// and health patrol that the wedge is already starving.
func TestEscalationDoesNotBlockTheReconcileTick(t *testing.T) {
	e := newEscalationEnv(t)
	drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll = 3*time.Second, 50*time.Millisecond

	elapsed := e.finalizeOnTick()

	if elapsed > time.Second {
		t.Errorf("synchronous tick took %v; the kill and its confirm-dead loop must run off-tick", elapsed)
	}
}

// MAJOR: the attempt is durably recorded and paced, so a row that will never die
// costs a bounded number of escalations rather than one per tick forever.
func TestEscalationIsPacedAndNotRepaidEveryTick(t *testing.T) {
	e := newEscalationEnv(t)

	e.finalize()
	if n := len(e.escalations()); n != 1 {
		t.Fatalf("first tick escalations = %d, want 1", n)
	}
	// Same tick-adjacent time: the retry interval has not elapsed.
	e.finalize()
	if n := len(e.escalations()); n != 1 {
		t.Errorf("escalations after a second immediate tick = %d, want 1 — the attempt is being re-paid every tick", n)
	}

	// Past the retry interval it may try again.
	e.clk.Time = e.now.Add(drainAckEscalationRetryInterval + time.Minute)
	e.finalize()
	if n := len(e.escalations()); n != 2 {
		t.Errorf("escalations after the retry interval = %d, want 2", n)
	}
}

// NEGATIVE CONTROL (the class that bit the 7g review). A seat still holding work
// claimed under its ALIAS must never be terminated. The narrow identifier set
// cannot see an alias claim; the probe must use session.AssigneeIdentities.
func TestEscalationNeverTerminatesSeatHoldingAliasClaimedWork(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata map[string]string
		assignee string
	}{
		{"current alias", map[string]string{"alias": "nux"}, "nux"},
		{"prior alias in alias_history", map[string]string{"alias": "nux", "alias_history": "slit,morsov"}, "morsov"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEscalationEnv(t)
			e.setMeta(tc.metadata)
			if _, err := e.store.Create(beads.Bead{
				Title: "alias-claimed work", Status: "in_progress", Assignee: tc.assignee,
			}); err != nil {
				t.Fatalf("create work bead: %v", err)
			}

			e.finalize()

			if n := len(e.forcedEscalations()); n != 0 {
				t.Errorf("forced escalations = %d, want 0 — escalated over a live agent holding work claimed as %q", n, tc.assignee)
			}
			if e.terminateCalls() != 0 {
				t.Errorf("force-terminated a live agent that still held work claimed as %q (7g §3.5)", tc.assignee)
			}
			// The seat is past its bound and will not be forced: that is said
			// once, as the escalation's outcome, never left to the journal.
			if n := len(e.heldWorkReports()); n != 1 {
				t.Errorf("held-work reports = %d, want 1 — a wedged seat this pass will not force reaches nobody", n)
			}
			if got := e.status(); got == "closed" {
				t.Errorf("closed over work claimed as %q", tc.assignee)
			}
		})
	}
}

// The escalation's KILL gate is the wide one. The close gate deliberately stays
// narrow (transient pool slot aliases rebind and must never register as
// ownership — TestAssignmentGuardsIgnoreTransientPoolSlotAliases), so the wide
// set lives here, in front of the destructive act, where over-refusing is safe
// and under-refusing ends a live agent's turn.
func TestEscalationKillGateSeesAliasClaimedWork(t *testing.T) {
	e := newEscalationEnv(t)
	e.setMeta(map[string]string{"alias": "nux", "alias_history": "morsov"})
	if _, err := e.store.Create(beads.Bead{
		Title: "alias-claimed work", Status: "in_progress", Assignee: "nux",
	}); err != nil {
		t.Fatalf("create work bead: %v", err)
	}

	has, err := sessionHasOpenAssignedWorkForEscalation(testSeatWork(e.cityPath, e.cfg, e.store, nil), e.info())
	if err != nil {
		t.Fatalf("escalation work probe: %v", err)
	}
	if !has {
		t.Error("the escalation kill gate cannot see work claimed under the session's alias; it would authorize killing a live agent mid-turn")
	}
}

// NEGATIVE CONTROL. Inside the bound, nothing happens.
func TestEscalationLeavesInsideBoundSeatUntouched(t *testing.T) {
	e := newEscalationEnv(t)
	// Freshly stop-pending rather than two days wedged.
	e.setMeta(map[string]string{"drain_at": e.now.Add(-time.Minute).UTC().Format(time.RFC3339)})

	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0 — escalated before the grace elapsed", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated a seat inside its bound")
	}
}

// NEGATIVE CONTROL. A definite instance-token mismatch means the name belongs to
// a re-woken replacement; the seat we meant to stop is already gone.
func TestEscalationHonorsTheTokenFence(t *testing.T) {
	e := newEscalationEnv(t)
	mustSetMeta(t, e.sp, e.name, "GC_INSTANCE_TOKEN", "tok-replacement")

	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0 — escalated onto a live replacement", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated a live replacement holding the same name")
	}
}

// An empty token that came with a read error is not "cannot verify, proceed":
// neither the escalation gate nor the force-terminate re-check may pass it, and
// the ordinary stop the tick falls back to is fenced the same way.
func TestEscalationDefersOnUnverifiableToken(t *testing.T) {
	e := newEscalationEnv(t)
	e.sp.GetMetaErrors[e.name] = map[string]error{
		"GC_INSTANCE_TOKEN": fmt.Errorf("show-environment timed out: %w", runtime.ErrRuntimeUnavailable),
	}

	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0 — escalated on an unreadable instance token", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated a seat whose instance token could not be read")
	}
	if n := e.sp.CountCalls("Stop", e.name); n != 0 {
		t.Errorf("Stop calls = %d, want 0 — the ordinary stop passed an unreadable token", n)
	}
	if got := e.out.String(); !strings.Contains(got, "token_unverifiable") {
		t.Errorf("stderr = %q, want token_unverifiable diagnostic", got)
	}

	// The re-check immediately before the destructive act holds on its own.
	if got := terminateDrainAckRuntimeByProcessTable(e.cityPath, e.sp, e.bead.ID, e.name, "tok-a", pidutil.Subreapers{}, e.now, e.out); got != "token_unverifiable" {
		t.Fatalf("force-terminate outcome = %q, want token_unverifiable", got)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminate re-check passed an unreadable instance token")
	}
}

// NEGATIVE CONTROL. The /proc scan is supervisor-wide, so a runtime that is not
// positively attributed to THIS city must never be terminated — doing so would
// SIGKILL a sibling city's healthy session.
func TestEscalationNeverTerminatesAnotherCitysRuntime(t *testing.T) {
	e := newEscalationEnv(t)
	// Re-home the pane onto a DIFFERENT city: the /proc scan is supervisor-wide,
	// so city attribution is the only thing standing between this pass and a
	// sibling city's healthy session.
	e.sp.StopLeavesRunning = nil
	if err := e.sp.Stop(e.name); err != nil {
		t.Fatalf("reset session: %v", err)
	}
	if err := e.sp.Start(context.Background(), e.name, runtime.Config{Env: map[string]string{
		"GC_SESSION_ID": e.bead.ID,
		"GC_CITY_PATH":  t.TempDir(),
	}}); err != nil {
		t.Fatalf("restart fake session: %v", err)
	}
	mustSetMeta(t, e.sp, e.name, reconcilerDrainAckSourceKey, drainAckSourceAgentValue)
	e.sp.StopLeavesRunning = map[string]bool{e.name: true}

	e.finalize()

	if e.terminateCalls() != 0 {
		t.Error("force-terminated a runtime attributed to a different city")
	}
}

// NEGATIVE CONTROL. A non-pool row is outside this pass: closing it releases no
// pool name.
func TestEscalationSkipsNonPoolSeats(t *testing.T) {
	e := newEscalationEnv(t)
	e.setMeta(map[string]string{"pool_managed": "false"})

	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated a non-pool row")
	}
}

// Control for the whole pass: a row whose runtime is already gone takes the
// ordinary finalize arm — closed, with nothing escalated.
func TestDeadRuntimeStillFinalizesWithoutEscalation(t *testing.T) {
	e := newEscalationEnv(t)
	e.sp.StopLeavesRunning = nil
	if err := e.sp.Stop(e.name); err != nil {
		t.Fatalf("stop fake session: %v", err)
	}

	e.finalize()

	if got := e.status(); got != "closed" {
		t.Errorf("session bead status = %q, want closed", got)
	}
	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0; this row needed no escalation", n)
	}
}

// MAJOR: an all-undeliverable budget must still earn its answer window. `failed`
// counts any sp.Nudge transport error (ssh/k8s exec, tmux send-keys), which is
// not evidence of an input-dead pane, and this gates a kill — so an undelivered
// reminder must not be treated more harshly than a refused one.
func TestUndeliverableReminderBudgetStillEarnsItsAnswerWindow(t *testing.T) {
	e := newEscalationEnv(t)
	mustSetMeta(t, e.sp, e.name, reconcilerDrainAckSourceKey, reconcilerDrainAckSourceValue)
	deaf := &nudgeFailingProvider{Fake: e.sp}

	for i := 0; i < drainReminderMaxAttempts; i++ {
		e.clk.Time = e.now.Add(time.Duration(i) * drainReminderInterval)
		maybeRemindDrainingSession(deaf, e.store, e.info(), e.clk, e.out)
	}
	bead, err := e.store.Get(e.bead.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	last := e.now.Add((drainReminderMaxAttempts - 1) * drainReminderInterval)
	if drainRemindersSpent(bead, last.Add(drainReminderInterval-time.Second)) {
		t.Error("an all-undeliverable budget authorized a kill with no answer window; a transport failure is not an input-dead pane")
	}
	if !drainRemindersSpent(bead, last.Add(drainReminderInterval)) {
		t.Error("an all-undeliverable budget never becomes spent even after its answer window")
	}
}

// THE MANDATORY NEGATIVE PIN (design v2, kill-safety invariant 4).
//
// GC_SESSION_ID and GC_CITY_PATH are ordinary environment variables inherited by
// every child of the agent's shell, and the proctable scan promotes any such
// process to an "agent root" once it reparents to init. So session-ID + city
// attribution proves ENV INHERITANCE, not runtime ownership.
//
// The traced counterexample is the managed-Dolt scope WATCHDOG: re-exec'd with
// Setpgid and the agent's env verbatim, orphaned to init, and its SIGTERM
// handler stops the city's SHARED dolt sql-server — the beads store for the
// controller and every other agent in that city. TerminateRuntime signals the
// process GROUP, so hitting it does not cost one process, it costs the group.
//
// Widening the fence back to session-ID + city alone must fail this test.
func TestEscalationNeverTerminatesAProcessThatMerelyInheritedTheSessionEnv(t *testing.T) {
	const watchdogPID = 9999
	e := newEscalationEnv(t)
	e.seedInheritedEnvDaemon(watchdogPID, "gc")

	e.finalize()

	for _, pid := range e.terminatedPIDs() {
		if pid == watchdogPID {
			t.Fatal("force-terminated the managed-Dolt scope watchdog: it only INHERITED the seat's GC_SESSION_ID. " +
				"Its SIGTERM handler stops the city's shared dolt sql-server, so this kills the beads store for the " +
				"whole city — and the signal goes to its entire process group")
		}
	}
	// Control: the seat's own runtime IS still terminated, so the pin is not
	// passing merely because nothing happened.
	if len(e.terminatedPIDs()) == 0 {
		t.Error("nothing was terminated at all; the pin cannot distinguish a working fence from a dead escalation")
	}
}

// Invariant 5 — attach hold. An operator attaching to a wedged seat to
// investigate why it will not exit is the documented response to this incident;
// the pass must not kill the pane under their cursor. The reminder subsystem
// already refuses to even MESSAGE an attached pane.
func TestEscalationHoldsWhileAnOperatorIsAttached(t *testing.T) {
	e := newEscalationEnv(t)
	e.sp.Attached = map[string]bool{e.name: true}

	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0 — killed a pane an operator is attached to", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated an attached pane")
	}
}

// Invariant 5 — activity hold. "No assigned work" is not "not working": a worker
// that follows the session-completion protocol acks the drain AFTER closing its
// last bead, then runs gates and pushes. It holds zero beads while genuinely
// busy. Unreadable activity holds too — "we cannot tell" is never "idle".
func TestEscalationHoldsOnRecentOrUnreadableActivity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*escalationEnv)
	}{
		{"recently active", func(e *escalationEnv) {
			e.sp.SetActivity(e.name, e.now.Add(-time.Minute))
		}},
		{"activity unreadable", func(e *escalationEnv) {
			e.sp.Activity = map[string]time.Time{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEscalationEnv(t)
			tc.setup(e)

			e.finalize()

			if n := len(e.escalations()); n != 0 {
				t.Errorf("escalations = %d, want 0", n)
			}
			if e.terminateCalls() != 0 {
				t.Error("force-terminated a pane that may still be mid-turn")
			}
		})
	}
}

// Invariant 5 — fail-closed pacing. The 15-minute pace lives entirely in bead
// metadata, so a discarded write turns this into a fresh kill and event on every
// tick forever. A store that goes read-only while still serving reads is a
// documented failure mode and is not otherwise fatal to the tick.
func TestEscalationRefusesWhenThePacingWriteCannotLand(t *testing.T) {
	e := newEscalationEnv(t)
	e.store = readOnlyMetadataStore{Store: e.store}

	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0 — escalated unpaced, which repeats every tick forever", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated without a durable pacing record")
	}
}

// Observability contract: the event reports an OUTCOME from the goroutine, not a
// decision made before anything was attempted. An escalation that found nothing
// attributable to kill must be distinguishable from one that freed the slot —
// that is the single condition this pass exists to surface.
func TestEscalationEventReportsOutcomeNotDecision(t *testing.T) {
	e := newEscalationEnv(t)
	// Every scan hit is a foreign-city process, so attribution refuses them all
	// and nothing is terminated.
	e.sp.ExtraRuntimes = append(e.sp.ExtraRuntimes, runtime.LiveRuntime{
		SessionID: e.bead.ID, City: t.TempDir(), PID: 8888, PPID: 4200,
		ProviderName: e.name, IsTracked: true,
	})

	e.finalize()

	evs := e.escalations()
	if len(evs) != 1 {
		t.Fatalf("escalation events = %d, want 1", len(evs))
	}
	if !strings.Contains(e.out.String(), "skipping pid=8888") {
		t.Errorf("the attribution skip was silent; journal was:\n%s", e.out.String())
	}
}

// readOnlyMetadataStore serves reads normally but refuses metadata writes,
// modeling a store that has gone read-only (sqlite query_only) while the tick
// otherwise continues to function.
type readOnlyMetadataStore struct {
	beads.Store
}

func (readOnlyMetadataStore) SetMetadataBatch(string, map[string]string) error {
	return fmt.Errorf("attempt to write a readonly database")
}

func (readOnlyMetadataStore) SetMetadata(string, string, string) error {
	return fmt.Errorf("attempt to write a readonly database")
}

// Observability contract: a tick on which nothing was attempted must not cost
// the row its ordinary stop.
//
// The caller treats a true return as "handled" and skips queueDrainAckAsyncStop.
// So when the termination cannot even start — an escalation for the same key is
// still in flight, or the tracker is stopping during controller shutdown — the
// escalation must report false, or the row receives no stop of any kind that
// tick, which is strictly worse than the pre-change behavior.
//
// And it must not PACE that non-attempt. The pacing marker buys a 15-minute
// silence and increments drain_escalation_count, so writing it for an attempt
// that never ran costs the row a full retry interval and over-reports the
// counter. The claim therefore has to be taken before the marker is written.
func TestEscalationReportsNotHandledWhenTerminationCannotStart(t *testing.T) {
	e := newEscalationEnv(t)
	tracker := &asyncStartTracker{}

	// Occupy the escalation's key and never release it, modeling a termination
	// still in flight from an earlier tick.
	_, claimed := tracker.startDrainAckStop("escalate:" + drainAckAsyncStopKey(e.bead.ID, e.name))
	if !claimed {
		t.Fatal("could not claim the escalation key; the fixture does not model an in-flight termination")
	}

	handled := escalateWedgedDrainAckStopPending(
		e.cityPath, e.cfg, e.sp, e.store, testSeatWork(e.cityPath, e.cfg, e.store, nil), e.info(), e.name, nil,
		tracker, e.clk, e.rec, nil, e.out,
	)
	if handled {
		t.Error("reported handled while a termination was already in flight; the caller would skip this row's ordinary stop entirely")
	}
	if !strings.Contains(e.out.String(), "already in flight") {
		t.Errorf("the refusal was silent; journal was:\n%s", e.out.String())
	}
	bead, err := e.store.Get(e.bead.ID)
	if err != nil {
		t.Fatalf("read session bead: %v", err)
	}
	if at := bead.Metadata[drainAckEscalationAtKey]; at != "" {
		t.Errorf("%s = %q after an escalation that started nothing; the row now waits a full retry interval for an attempt that never ran",
			drainAckEscalationAtKey, at)
	}
	if count := bead.Metadata[drainAckEscalationCountKey]; count != "" {
		t.Errorf("%s = %q after an escalation that started nothing; the counter over-reports attempts",
			drainAckEscalationCountKey, count)
	}
}

// fakeUserSubreaperPID stands in for the `systemd --user` manager's pid: a
// large, live pid that is emphatically not 1.
const fakeUserSubreaperPID = 3117

// The subreaper topology of the mandatory watchdog pin.
//
// The plain pin above models reparent-to-INIT, which a `ppid <= 1` test catches.
// This fleet does not run that topology: under a user@UID.service,
// `systemd --user` sets PR_SET_CHILD_SUBREAPER, so an orphan reparents to the
// USER MANAGER and its ppid is a large LIVE pid. The repo already knows this —
// internal/workspacesvc's orphan sweep matches init or a detected subreaper
// for exactly this reason.
//
// So the watchdog's real production shape is: spawning `gc` exits, watchdog
// reparents to systemd --user (PPID > 1), the scan reports it as a root because
// its new parent carries no GC_SESSION_ID, and the tmux adapter stamps
// IsTracked/ProviderName onto it by session id. Every fence arm passes and a
// `<= 1` reparent test is FALSE — so it becomes a kill target, and its SIGTERM
// handler stops the city's shared dolt sql-server.
func TestEscalationNeverTerminatesASubreaperReparentedInheritedEnvDaemon(t *testing.T) {
	const watchdogPID = 9998
	e := newEscalationEnv(t)
	e.subreapers = pidutil.NewSubreapers(fakeUserSubreaperPID)
	e.seedInheritedEnvDaemonWithParent(watchdogPID, fakeUserSubreaperPID, "gc")

	e.finalize()

	for _, pid := range e.terminatedPIDs() {
		if pid == watchdogPID {
			t.Fatal("force-terminated a watchdog that reparented to `systemd --user` rather than to init. " +
				"Its ppid is a large LIVE pid, so a `ppid <= 1` reparent test does not see it as an orphan — " +
				"and this is the topology the fleet actually runs. Killing it signals its process group, whose " +
				"SIGTERM handler stops the city's shared dolt sql-server")
		}
	}
	if len(e.terminatedPIDs()) == 0 {
		t.Error("nothing was terminated at all; the pin cannot distinguish a working fence from a dead escalation")
	}
}

// The escalation goroutine is the ordinary stop's SUPERSET, and the caller
// proves it: a true return suppresses queueDrainAckAsyncStop for that tick. So
// everything the ordinary stop does for the row, this path must also do —
// including the poke. The bead is deliberately NOT closed here, so the pool slot
// NAME stays held until a later finalize tick closes it; without the poke that
// tick waits up to a full patrol interval, reintroducing exactly the latency
// ga-ryhnhd removed on the rows this pass exists to rescue.
func TestEscalationPokesTheControllerAfterTerminating(t *testing.T) {
	e := newEscalationEnv(t)

	e.finalize()

	if n := len(e.escalations()); n != 1 {
		t.Fatalf("escalation events = %d, want 1; the fixture did not escalate", n)
	}
	if got := e.poke.count(); got != 1 {
		t.Errorf("controller pokes = %d, want 1: the escalation suppressed the ordinary stop for this tick, so it also owns that stop's poke", got)
	}
}

// The same contract on the cheap arm: when the pane answers the re-issued
// ordinary stop, no force is needed — but the row still needs its finalize tick.
func TestEscalationPokesTheControllerWhenTheOrdinaryStopSucceeds(t *testing.T) {
	e := newEscalationEnv(t)
	// Not the wedge: this pane dies to the ordinary provider stop.
	e.sp.StopLeavesRunning = nil

	e.finalize()

	evs := e.escalations()
	if len(evs) != 1 {
		t.Fatalf("escalation events = %d, want 1", len(evs))
	}
	if !strings.Contains(evs[0].Message, "stopped_without_force") {
		t.Fatalf("outcome = %q, want stopped_without_force", evs[0].Message)
	}
	if got := e.poke.count(); got != 1 {
		t.Errorf("controller pokes = %d, want 1 on the stopped_without_force arm", got)
	}
}

// An unrecovered panic in a detached goroutine takes down the whole controller
// process — every city it reconciles, not just this row. The sibling detached
// stop recovers for exactly this reason, and this goroutine runs a strictly
// larger body: a provider stop, a confirm-dead loop, a supervisor-wide /proc
// walk, and raw PID signaling.
//
// Without the recover this test does not fail, it CRASHES the test binary.
func TestEscalationRecoversAPanicInTheDetachedTermination(t *testing.T) {
	store := beads.NewMemStore()
	sp := newPanicStopProvider()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	done, claimed := tracker.startDrainAckStop("escalate:id:sess-1")
	if !claimed {
		t.Fatal("could not claim the termination slot")
	}

	d := drainAckStopPendingForTest(t, store, "sess-1", "worker", "")
	queueDrainAckForcedTermination(
		t.TempDir(), store, sp, &config.City{}, d.Info(), "worker",
		"agent_acked_runtime_survived", 1, time.Now(), nil, pidutil.Subreapers{}, done, nil, &stderr,
	)

	select {
	case <-sp.stopStarted:
	case <-time.After(time.Second):
		t.Fatal("the forced termination did not start")
	}
	if !tracker.wait(time.Second) {
		t.Fatal("the termination slot was never released after the panic: done() must stay in the same deferred " +
			"closure as the recover, or the escalation key is held forever and every later tick refuses this row")
	}
	got := stderr.String()
	if !strings.Contains(got, "forced termination for worker panicked: stop exploded") {
		t.Fatalf("stderr = %q, want a panic diagnostic", got)
	}
	if !strings.Contains(got, "goroutine ") {
		t.Fatalf("stderr = %q, want a stack trace", got)
	}
}

// The watchdog pin, with subreaper DETECTION FAILING.
//
// drainAckDetectSubreapers observes where the CONTROLLER's own orphans go, as a
// proxy for the target's reparent destination. The two diverge whenever the controller was
// (re)started outside the `systemd --user` tree — an ssh shell, a system unit —
// while the tmux server and its agents descend from the user manager. Detection
// then answers nothing, the orphaned watchdog carries a large LIVE ppid that matches
// no known subreaper, and every reparent test phrased as "is this ppid a
// subreaper I recognize" says no.
//
// The fence must not depend on that detection succeeding, so it is stated
// positively: the parent must be provider infrastructure. This daemon's is not.
func TestEscalationNeverTerminatesAnOrphanWhoseSubreaperWentUndetected(t *testing.T) {
	const watchdogPID = 9997
	e := newEscalationEnv(t)
	// Detection failed — this is the whole point of the case.
	e.subreapers = pidutil.Subreapers{}
	e.seedInheritedEnvDaemonWithParent(watchdogPID, fakeUserSubreaperPID, "gc")

	e.finalize()

	for _, pid := range e.terminatedPIDs() {
		if pid == watchdogPID {
			t.Fatal("force-terminated a watchdog whose subreaper was not detected. The reparent test cannot be the " +
				"only fence: it compares ppid against a subreaper pid derived from the CONTROLLER's ancestry, which " +
				"is empty on a split topology. Killing this signals its process group, whose SIGTERM handler stops " +
				"the city's shared dolt sql-server")
		}
	}
	if len(e.terminatedPIDs()) == 0 {
		t.Error("nothing was terminated at all; the pin cannot distinguish a working fence from a dead escalation")
	}
}

// assignedWorkProbeStore counts the WORK query the assigned-work fan-out makes,
// so a test can prove which gate ran first.
type assignedWorkProbeStore struct {
	beads.Store
	probes *callCounter
}

func (s assignedWorkProbeStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if strings.TrimSpace(q.Assignee) != "" {
		s.probes.record()
	}
	return s.Store.List(q)
}

// Gate ordering is a cost contract, not a style preference. The quiet hold has
// no bound — an attached operator (the documented incident response) or a
// provider whose activity signal cannot be read refuses this row on every tick
// for as long as it lasts — and a refused row is never paced, because pacing is
// only written for a row about to be forced. So a fan-out that runs before the
// hold is re-paid on every reconcile tick, indefinitely.
func TestEscalationQuietHoldRefusesBeforeTheAssignedWorkFanOut(t *testing.T) {
	e := newEscalationEnv(t)
	e.sp.Attached = map[string]bool{e.name: true}
	probes := &callCounter{}

	escalated := escalateWedgedDrainAckStopPending(
		e.cityPath, e.cfg, e.sp, assignedWorkProbeStore{Store: e.store, probes: probes}, testSeatWork(e.cityPath, e.cfg, assignedWorkProbeStore{Store: e.store, probes: probes}, nil),
		e.info(), e.name, nil, &asyncStartTracker{}, e.clk, e.rec, nil, e.out,
	)

	if escalated {
		t.Fatal("escalated a row an operator is attached to")
	}
	if got := probes.count(); got != 0 {
		t.Errorf("assigned-work probes = %d, want 0: this row is held and never paced, so paying the only expensive "+
			"probe ahead of the hold re-pays it every reconcile tick forever", got)
	}
}

// The hold has to survive the window it was written for. It is evaluated on the
// reconcile tick, but force lands an ordinary stop plus a confirm-dead loop
// later — and attaching to a wedged seat to investigate is exactly what an
// operator does during that window.
func TestEscalationHoldsWhenAnOperatorAttachesAfterTheOrdinaryStop(t *testing.T) {
	e := newEscalationEnv(t)
	// Unattached for the tick's gate, attached by the time force would land.
	// The escalation is driven directly rather than through a full tick so the
	// scripted sequence lines up with its two IsAttached reads exactly; the
	// reminder pass ahead of it in a real tick has a quiet hold of its own.
	e.sp.AttachedSequence = map[string][]bool{e.name: {false, true}}
	tracker := &asyncStartTracker{}

	if !escalateWedgedDrainAckStopPending(
		e.cityPath, e.cfg, e.sp, e.store, testSeatWork(e.cityPath, e.cfg, e.store, nil), e.info(), e.name, nil,
		tracker, e.clk, e.rec, nil, e.out,
	) {
		t.Fatal("the escalation was refused on the tick itself; the fixture does not reach the late hold")
	}
	if !tracker.wait(10 * time.Second) {
		t.Fatal("the detached termination did not finish")
	}

	if e.terminateCalls() != 0 {
		t.Error("force-terminated a pane an operator attached to after the ordinary stop, under their cursor")
	}
	evs := e.escalations()
	if len(evs) != 1 {
		t.Fatalf("escalation events = %d, want 1: the non-kill must still be explained", len(evs))
	}
	if !strings.Contains(evs[0].Message, "held_late") {
		t.Errorf("outcome = %q, want held_late so the event stream distinguishes this from a failed kill", evs[0].Message)
	}
}

// Invariant 5 — an attachment probe that cannot tell is not "detached". The
// operator this hold protects is exactly the one a failing probe may hide, so
// the force-terminate must not proceed on the error.
func TestDrainAckEscalationQuietHoldHoldsOnAttachProbeError(t *testing.T) {
	e := newEscalationEnv(t)
	e.sp.AttachedErrors[e.name] = fmt.Errorf("attach probe timed out: %w", runtime.ErrRuntimeUnavailable)

	if hold, held := drainAckEscalationQuietHold(e.sp, e.name, e.now); !held || hold != "attach_unknown" {
		t.Fatalf("drainAckEscalationQuietHold = (%q, %v), want (attach_unknown, true)", hold, held)
	}
	e.finalize()

	if n := len(e.escalations()); n != 0 {
		t.Errorf("escalations = %d, want 0 — an attach probe error was read as detached", n)
	}
	if e.terminateCalls() != 0 {
		t.Error("force-terminated a pane whose attachment could not be read")
	}
}

// The escalation's kill gate reads the seat live, never the tick's read: work
// claimed under a prior alias after the tick's read was loaded still keeps a
// live agent from being force-terminated.
func TestEscalationKillGateReadsTheSeatLiveNotTheTickRead(t *testing.T) {
	e := newEscalationEnv(t)
	e.setMeta(map[string]string{"alias": "nux", "alias_history": "morsov"})
	sw := testSeatWork(e.cityPath, e.cfg, beads.SessionStore{Store: e.store}, nil)
	// An earlier gate loads the tick's read: no work yet.
	if has, err := sessionHasOpenAssignedWorkForReachableStore(sw, e.info()); has || err != nil {
		t.Fatalf("tick read before the claim = %v, %v", has, err)
	}
	if _, err := e.store.Create(beads.Bead{Title: "claimed after the tick's read", Status: "in_progress", Assignee: "morsov"}); err != nil {
		t.Fatal(err)
	}

	tracker := &asyncStartTracker{}
	finalizeDrainAckStopPendingSessions(e.cityPath, e.cfg, e.sp, beads.SessionStore{Store: e.store}, sw,
		[]sessionpkg.Info{e.info()}, nil, newDrainTracker(), tracker, e.clk, e.rec, e.out)
	tracker.wait(10 * time.Second)

	if e.terminateCalls() != 0 || len(e.forcedEscalations()) != 0 {
		t.Fatalf("force-terminated (%d) or escalated (%d) over work claimed since the tick's read", e.terminateCalls(), len(e.forcedEscalations()))
	}
}

// A legacy pool bead that still carries its transient slot alias claims work
// under that alias: AssigneeIdentifier is alias-first, and that is the
// BEADS_ACTOR its agent runs as. Wedged in drain-ack stop-pending while it
// holds in_progress work under the alias, the escalation must not kill it:
// RefuseScope keeps a transient slot seat's current alias (O4).
func TestEscalationKeepsALegacySlotAliasOwnClaim(t *testing.T) {
	for _, tc := range []struct {
		name, assignee string
		meta           map[string]string
	}{
		{"own claim under its current slot alias", "worker-1", map[string]string{"pool_slot": "1", "alias": "worker-1"}},
		{"own claim under its bead-id actor (control)", "", map[string]string{"pool_slot": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEscalationEnv(t)
			e.setMeta(tc.meta)
			actor := sessionpkg.AssigneeIdentifier(e.info())
			assignee := tc.assignee
			if assignee == "" {
				assignee = actor
			}
			if tc.assignee != "" && actor != tc.assignee {
				t.Fatalf("fixture: the agent's actor is %q, want its slot alias %q", actor, tc.assignee)
			}
			b, err := e.store.Create(beads.Bead{Title: "the agent's own step", Type: "task", Assignee: assignee})
			if err != nil {
				t.Fatal(err)
			}
			ip := "in_progress"
			if err := e.store.Update(b.ID, beads.UpdateOpts{Status: &ip}); err != nil {
				t.Fatal(err)
			}
			e.finalize()
			if e.terminateCalls() != 0 || len(e.forcedEscalations()) != 0 {
				t.Fatalf("force-terminated (%d) or escalated (%d) an agent holding its own claim under %q", e.terminateCalls(), len(e.forcedEscalations()), assignee)
			}
		})
	}
}
