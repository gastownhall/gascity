package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	gascity "github.com/gastownhall/gascity"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// readNudgeStateFile is state.json's bytes, nil when the queue was never
// written.
func readNudgeStateFile(t *testing.T, cityPath string) []byte {
	t.Helper()
	data, err := os.ReadFile(nudgequeue.StatePath(cityPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading state.json: %v", err)
	}
	return data
}

// closeContentOpSession closes c's session row through the session manager.
func closeContentOpSession(t *testing.T, c *contentOpCity) {
	t.Helper()
	mgr := newSessionManagerWithConfig(c.dir, c.store, c.fake, nil)
	if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, c.dir), c.target.sessionID); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// decodeSessionNudgeLine decodes stdout, which must be exactly one JSON line.
func decodeSessionNudgeLine(t *testing.T, stdout string) sessionNudgeJSON {
	t.Helper()
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout = %q, want exactly one JSON line", stdout)
	}
	var got sessionNudgeJSON
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("decoding %q: %v", lines[0], err)
	}
	return got
}

// wantUndeliverableLine fails unless stdout is exactly one undeliverable
// line on the shared failure envelope (schemas/failure.schema.json, error
// code undeliverable, exit_code 1) with reason and state, and not a line the
// nudge's success schema would accept.
func wantUndeliverableLine(t *testing.T, stdout, reason, state string) sessionNudgeUndeliverableFailure {
	t.Helper()
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout = %q, want exactly one JSON line", stdout)
	}
	var got sessionNudgeUndeliverableFailure
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("decoding %q: %v", lines[0], err)
	}
	if got.OK || got.Error.Code != nudgeOutcomeUndeliverable || got.Error.ExitCode != 1 || !strings.Contains(got.Error.Message, "undeliverable: session "+got.SessionID+" is "+state) {
		t.Fatalf("JSON = %+v, want ok:false and error {code:%s exit_code:1} naming session %s as %s", got, nudgeOutcomeUndeliverable, got.SessionID, state)
	}
	if got.Queued || got.Outcome != nudgeOutcomeUndeliverable || got.Reason != reason || got.SessionState != state {
		t.Fatalf("JSON = %+v, want queued:false outcome:%s reason:%s session_state:%s", got, nudgeOutcomeUndeliverable, reason, state)
	}
	contentOpValidate(t, "schemas/failure.schema.json", stdout)
	wantSchemaRejects(t, "schemas/session/nudge/result.schema.json", stdout)
	return got
}

// wantSchemaRejects fails unless out does not validate against the embedded
// schema at path.
func wantSchemaRejects(t *testing.T, path, out string) {
	t.Helper()
	raw, err := gascity.BuiltinSchemas.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var doc any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &doc); err != nil {
		t.Fatalf("decoding JSON %q: %v", out, err)
	}
	if err := compileJSONSchema(t, "gc://"+path, raw).Validate(doc); err == nil {
		t.Fatalf("%s matches %s, want it rejected", out, path)
	}
}

// failingSessionGetStore fails every Get, as a degraded session store does.
type failingSessionGetStore struct {
	beads.Store
}

func (s failingSessionGetStore) Get(string) (beads.Bead, error) {
	return beads.Bead{}, errors.New("session store unavailable")
}

func TestSessionNudgeToRetiredSessionIsUndeliverable(t *testing.T) {
	modes := []nudgeDeliveryMode{nudgeDeliveryImmediate, nudgeDeliveryWaitIdle, nudgeDeliveryQueue}
	for _, mode := range modes {
		for _, asJSON := range []bool{false, true} {
			name := string(mode) + "/text"
			if asJSON {
				name = string(mode) + "/json"
			}
			t.Run("closed pool row/"+name, func(t *testing.T) {
				c := newContentOpCity(t, "auto")
				closeContentOpSession(t, c)
				before := readNudgeStateFile(t, c.dir)

				code, stdout, stderr := c.nudge(mode, "", asJSON)
				if code != 1 {
					t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
				}
				if asJSON {
					got := wantUndeliverableLine(t, stdout, cliOpRefusedSessionClosed, "closed")
					if got.SessionID != c.target.sessionID || got.Delivery != string(mode) {
						t.Fatalf("JSON = %+v, want session %s delivery %s", got, c.target.sessionID, mode)
					}
				} else if stdout != "" {
					t.Fatalf("stdout = %q, want empty in text mode", stdout)
				}
				if !strings.Contains(stderr, "undeliverable: session "+c.target.sessionID+" is closed") || !strings.Contains(stderr, "nothing was queued") {
					t.Fatalf("stderr = %q, want the undeliverable line", stderr)
				}
				if after := readNudgeStateFile(t, c.dir); !bytes.Equal(before, after) {
					t.Fatalf("state.json changed:\nbefore=%s\nafter=%s", before, after)
				}
				if n := len(c.delivered()); n != 0 {
					t.Fatalf("deliveries = %d, want none", n)
				}
				op := cliOpOnly(t, c.h.opStore)
				cliOpWantOutcome(t, op, opjournal.ArmFailed, opjournal.RefusedReasonPrefix+cliOpRefusedSessionClosed, "")
			})
		}
	}

	t.Run("closed named row whose identity left config", func(t *testing.T) {
		c := newContentOpCity(t, "auto")
		if err := c.store.SetMetadata(c.target.sessionID, session.NamedSessionIdentityMetadata, "lead"); err != nil {
			t.Fatalf("SetMetadata: %v", err)
		}
		closeContentOpSession(t, c)
		before := readNudgeStateFile(t, c.dir)
		code, stdout, stderr := c.nudge(nudgeDeliveryQueue, "", true)
		if code != 1 {
			t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
		}
		wantUndeliverableLine(t, stdout, cliOpRefusedSessionClosed, "closed")
		if after := readNudgeStateFile(t, c.dir); !bytes.Equal(before, after) {
			t.Fatalf("state.json changed:\nbefore=%s\nafter=%s", before, after)
		}
	})

	// A retired row's nudge is refused only as an orphan: the send-time check
	// judges the queued item's key against the open-session census exactly
	// as the retired-fence sweep later would.
	for _, tc := range []struct {
		name      string
		successor bool
	}{
		{name: "closed row whose alias an open successor holds still queues", successor: true},
		{name: "closed row whose alias no seat serves is refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newContentOpCity(t, "auto")
			if err := c.store.SetMetadata(c.target.sessionID, "alias", "review"); err != nil {
				t.Fatalf("SetMetadata(alias): %v", err)
			}
			c.target.alias = "review"
			closeContentOpSession(t, c)
			if tc.successor {
				mgr := newSessionManagerWithConfig(c.dir, c.store, c.fake, nil)
				if _, err := mgr.CreateSession(context.Background(), session.CreateOptions{
					Template: "worker", Title: "Successor", Command: "codex", WorkDir: c.dir, Provider: "codex",
					ExtraMeta: map[string]string{"session_origin": "manual", "alias": "review"},
				}); err != nil {
					t.Fatalf("CreateSession(successor): %v", err)
				}
			}
			code, stdout, stderr := c.nudge(nudgeDeliveryQueue, "", true)
			if !tc.successor {
				if code != 1 {
					t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
				}
				wantUndeliverableLine(t, stdout, cliOpRefusedSessionClosed, "closed")
				return
			}
			if code != 0 {
				t.Fatalf("nudge = %d, want 0 (queued for the successor); stdout=%s stderr=%s", code, stdout, stderr)
			}
			if got := decodeSessionNudgeLine(t, stdout); !got.OK || !got.Queued || got.Outcome != "queued" {
				t.Fatalf("JSON = %+v, want ok:true queued:true outcome:queued", got)
			}
			pending, _, dead := sweepQueueBuckets(t, c.dir)
			if len(pending) != 1 || pending[0].Agent != "review" || pending[0].SessionID != c.target.sessionID || len(dead) != 0 {
				t.Fatalf("queue pending %+v dead %+v, want one item keyed review fenced to %s", pending, dead, c.target.sessionID)
			}
			moved, err := sweepRetiredSessionNudges(c.dir, c.target.cfg, beads.NudgesStore{Store: c.store}, beads.SessionStore{Store: c.store}, time.Now())
			if err != nil || moved != 0 {
				t.Fatalf("sweep = (%d, %v), want (0, nil): the sweep keeps what the send-time check let through", moved, err)
			}
		})
	}

	t.Run("same-key rerun answers on the same failure envelope", func(t *testing.T) {
		c := newContentOpCity(t, "auto")
		closeContentOpSession(t, c)
		code, stdout, stderr := c.nudge(nudgeDeliveryQueue, "k-retired-1", true)
		if code != 1 {
			t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
		}
		first := wantUndeliverableLine(t, stdout, cliOpRefusedSessionClosed, "closed")
		if first.OpID == "" || first.Key != "k-retired-1" {
			t.Fatalf("JSON = %+v, want the recorded op under key k-retired-1", first)
		}
		code, stdout, stderr = c.nudge(nudgeDeliveryQueue, "k-retired-1", true)
		if code != 1 {
			t.Fatalf("rerun = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
		}
		if got := cliOpFailureCode(t, []byte(stdout)); got != cliOpCodeAlreadyFailed {
			t.Fatalf("rerun failure code = %q, want %q; stdout=%s", got, cliOpCodeAlreadyFailed, stdout)
		}
		if m := cliOpJSON(t, []byte(stdout)); m["op_id"] != first.OpID {
			t.Fatalf("rerun op_id = %v, want the first run's %s", m["op_id"], first.OpID)
		}
	})

	t.Run("session store read error", func(t *testing.T) {
		c := newContentOpCity(t, "")
		before := readNudgeStateFile(t, c.dir)
		var stdout, stderr bytes.Buffer
		code := deliverSessionNudgeKeyed(c.target, failingSessionGetStore{Store: c.store}, c.fake, testNudgeMessage, nudgeDeliveryQueue, "", false, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "checking session \""+c.target.sessionID+"\" before nudge") || !strings.Contains(stderr.String(), "session store unavailable") {
			t.Fatalf("stderr = %q, want the wrapped read error", stderr.String())
		}
		if strings.Contains(stderr.String(), nudgeOutcomeUndeliverable) {
			t.Fatalf("stderr = %q: a read error must not read as undeliverable", stderr.String())
		}
		if after := readNudgeStateFile(t, c.dir); !bytes.Equal(before, after) {
			t.Fatalf("state.json changed:\nbefore=%s\nafter=%s", before, after)
		}
	})
}

// managedNudgeRowFixture is a managed session row (suspended first when
// suspend is set) with metadata md, whose city routes nudges through the
// managed reconciler and whose runtime reads not running. pokes counts
// controller pokes.
type managedNudgeRowFixture struct {
	dir    string
	store  beads.Store
	fake   *runtime.Fake
	target nudgeTarget
	pokes  *int
}

func newManagedNudgeRowFixture(t *testing.T, suspend bool, md map[string]string) managedNudgeRowFixture {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	store := openNudgeBeadStore(dir)
	fake := runtime.NewFake()
	mgr := newSessionManagerWithConfig(dir, store, fake, nil)
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{Template: "worker", Title: "Worker", Command: "claude", WorkDir: dir, Provider: "claude", ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if suspend {
		if err := mgr.Suspend(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID, false); err != nil {
			t.Fatalf("Suspend: %v", err)
		}
	}
	if len(md) > 0 {
		if err := store.SetMetadataBatch(info.ID, md); err != nil {
			t.Fatalf("SetMetadataBatch: %v", err)
		}
	}

	prevManaged, prevPoke, prevObserve := nudgeCityUsesManagedReconciler, nudgePokeController, nudgeObserveTarget
	pokes := 0
	nudgeCityUsesManagedReconciler = func(cityPath string) bool { return cityPath == dir }
	nudgePokeController = func(string, reconcilekey.Key) error {
		pokes++
		return nil
	}
	nudgeObserveTarget = func(nudgeTarget, beads.Store, runtime.Provider) (worker.LiveObservation, error) {
		return worker.LiveObservation{Running: false}, nil
	}
	t.Cleanup(func() {
		nudgeCityUsesManagedReconciler, nudgePokeController, nudgeObserveTarget = prevManaged, prevPoke, prevObserve
	})
	return managedNudgeRowFixture{
		dir:   dir,
		store: store,
		fake:  fake,
		target: nudgeTarget{
			cityPath:    dir,
			cfg:         &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}},
			sessionID:   info.ID,
			sessionName: info.SessionName,
			identity:    "worker",
			agent:       config.Agent{Name: "worker", Provider: "claude"},
		},
		pokes: &pokes,
	}
}

// nudge sends testNudgeMessage to f's session in mode.
func (f managedNudgeRowFixture) nudge(mode nudgeDeliveryMode, asJSON bool) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := deliverSessionNudgeKeyed(f.target, f.store, f.fake, testNudgeMessage, mode, "", asJSON, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestSessionNudgeWakeConflictIsStructuredUndeliverable(t *testing.T) {
	cases := []struct {
		name  string
		md    map[string]string
		state string
	}{
		{name: "closing", md: map[string]string{"state": "closing"}, state: "closing"},
		{name: "archived without continuity", md: map[string]string{"state": string(session.StateArchived), "continuity_eligible": "false"}, state: string(session.StateArchived)},
	}
	for _, tc := range cases {
		for _, asJSON := range []bool{false, true} {
			name := tc.name + "/text"
			if asJSON {
				name = tc.name + "/json"
			}
			t.Run(name, func(t *testing.T) {
				f := newManagedNudgeRowFixture(t, true, tc.md)
				code, stdout, stderr := f.nudge(nudgeDeliveryImmediate, asJSON)
				if code != 1 {
					t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
				}
				if asJSON {
					wantUndeliverableLine(t, stdout, cliOpWakeConflictReason(tc.state), tc.state)
				} else if stdout != "" {
					t.Fatalf("stdout = %q, want empty in text mode", stdout)
				}
				if !strings.Contains(stderr, "undeliverable: session "+f.target.sessionID+" is "+tc.state) || !strings.Contains(stderr, "dead-lettered as "+nudgeDeadReasonSessionTerminated) {
					t.Fatalf("stderr = %q, want the dead-lettered undeliverable line", stderr)
				}
				if *f.pokes != 0 {
					t.Fatalf("pokes = %d, want 0", *f.pokes)
				}
				pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, time.Now())
				if err != nil {
					t.Fatalf("listQueuedNudgesForTarget: %v", err)
				}
				if len(pending) != 0 || len(inFlight) != 0 || len(dead) != 1 {
					t.Fatalf("pending/inFlight/dead = %d/%d/%d, want 0/0/1", len(pending), len(inFlight), len(dead))
				}
				if dead[0].LastError != nudgeDeadReasonSessionTerminated {
					t.Fatalf("dead LastError = %q, want %q", dead[0].LastError, nudgeDeadReasonSessionTerminated)
				}
				shadow, ok, err := nudgeFrontDoor(openNudgeBeadStore(f.dir)).FindIncludingTerminal(dead[0].ID)
				if err != nil || !ok {
					t.Fatalf("FindIncludingTerminal(%s) = ok %v, err %v; want the shadow", dead[0].ID, ok, err)
				}
				if shadow.State != "failed" || shadow.TerminalReason != nudgeDeadReasonSessionTerminated {
					t.Fatalf("shadow state/reason = %q/%q, want failed/%s", shadow.State, shadow.TerminalReason, nudgeDeadReasonSessionTerminated)
				}
			})
		}
	}

	t.Run("a closed named row the reconciler may reopen keeps the raw wake failure", func(t *testing.T) {
		f := newManagedNudgeRowFixture(t, true, map[string]string{session.NamedSessionIdentityMetadata: "lead"})
		f.target.cfg = &config.City{
			Agents:        []config.Agent{{Name: "worker", Provider: "claude"}},
			NamedSessions: []config.NamedSession{{Name: "lead", Template: "worker"}},
		}
		mgr := newSessionManagerWithConfig(f.dir, f.store, f.fake, nil)
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, f.dir), f.target.sessionID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		code, stdout, stderr := f.nudge(nudgeDeliveryWaitIdle, false)
		if code != 1 {
			t.Fatalf("nudge = %d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
		}
		wakeErr := "session " + f.target.sessionID + " is closed"
		if strings.Contains(stderr, nudgeOutcomeUndeliverable) || !strings.Contains(stderr, wakeErr) {
			t.Fatalf("stderr = %q, want the raw wake failure %q and no undeliverable report", stderr, wakeErr)
		}
		state, err := nudgequeue.LoadState(f.dir)
		if err != nil {
			t.Fatalf("LoadState: %v", err)
		}
		if len(state.Pending) != 0 || len(state.Dead) != 1 || state.Dead[0].LastError != "managed wake failed: "+wakeErr {
			t.Fatalf("pending %+v dead %+v, want the item dead with the managed-wake-failed reason", state.Pending, state.Dead)
		}
	})

	t.Run("a non-conflict wake error stays raw", func(t *testing.T) {
		f := newManagedNudgeRowFixture(t, true, nil)
		item := newQueuedNudgeWithOptions(f.target.agentKey(), testNudgeMessage, "session", time.Now(), queuedNudgeOptionsFromTarget(f.target))
		f.target.sessionID = "gc-missing"
		_, err := enqueueManagedNudgeThenWake(f.target, f.store, item)
		if err == nil {
			t.Fatal("enqueueManagedNudgeThenWake to a missing row = nil, want an error")
		}
		if got := undeliverableWakeConflict(err); !errors.Is(got, err) || got.Error() != err.Error() {
			t.Fatalf("undeliverableWakeConflict(%v) = %v, want the raw error", err, got)
		}
		var undeliverable *nudgeUndeliverableError
		if errors.As(err, &undeliverable) {
			t.Fatalf("err = %v, a non-conflict wake error must not read as undeliverable", err)
		}
		state, loadErr := nudgequeue.LoadState(f.dir)
		if loadErr != nil {
			t.Fatalf("LoadState: %v", loadErr)
		}
		if len(state.Pending) != 0 || len(state.Dead) != 1 || state.Dead[0].ID != item.ID || !strings.HasPrefix(state.Dead[0].LastError, "managed wake failed: ") {
			t.Fatalf("pending %+v dead %+v, want only item %s dead with the managed-wake-failed reason", state.Pending, state.Dead, item.ID)
		}
	})
}

func TestSessionNudgeToResumableSessionStillQueues(t *testing.T) {
	cases := []struct {
		name     string
		md       map[string]string
		wantNote bool
	}{
		{name: "asleep", md: map[string]string{"state": string(session.StateAsleep)}},
		{name: "drained", md: map[string]string{"state": string(session.StateDrained)}},
		{name: "draining", md: map[string]string{"state": string(session.StateDraining)}, wantNote: true},
		{name: "quarantined", md: map[string]string{"state": string(session.StateQuarantined)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newManagedNudgeRowFixture(t, false, tc.md)

			code, stdout, stderr := f.nudge(nudgeDeliveryImmediate, true)
			if code != 0 {
				t.Fatalf("nudge --json = %d, want 0; stdout=%s stderr=%s", code, stdout, stderr)
			}
			got := decodeSessionNudgeLine(t, stdout)
			if !got.OK || !got.Queued || got.Outcome != "queued" {
				t.Fatalf("JSON = %+v, want ok:true queued:true outcome:queued", got)
			}
			contentOpValidate(t, "schemas/session/nudge/result.schema.json", stdout)
			if strings.Contains(stderr, nudgeOutcomeUndeliverable) {
				t.Fatalf("stderr = %q, a resumable session's nudge must not read as undeliverable", stderr)
			}

			code, stdout, stderr = f.nudge(nudgeDeliveryImmediate, false)
			if code != 0 {
				t.Fatalf("nudge = %d, want 0; stdout=%s stderr=%s", code, stdout, stderr)
			}
			if !strings.HasPrefix(stdout, "Queued nudge for "+f.target.agentKey()) {
				t.Fatalf("stdout = %q, want the queued line", stdout)
			}
			note := "session " + f.target.sessionID + " is " + string(session.StateDraining) + "; no wake was requested"
			if got := strings.Contains(stdout, note); got != tc.wantNote {
				t.Fatalf("stdout = %q, draining note present = %v, want %v", stdout, got, tc.wantNote)
			}
			if tc.wantNote && !strings.Contains(stdout, "dead-lettered as "+nudgeDeadReasonSessionTerminated+" if it closes for good") {
				t.Fatalf("stdout = %q, want the close-for-good clause of the draining note", stdout)
			}

			now := time.Now()
			pending, inFlight, dead, err := listQueuedNudgesForTarget(f.dir, f.target, now)
			if err != nil {
				t.Fatalf("listQueuedNudgesForTarget: %v", err)
			}
			if len(pending) != 2 || len(inFlight) != 0 || len(dead) != 0 {
				t.Fatalf("pending/inFlight/dead = %d/%d/%d, want 2/0/0", len(pending), len(inFlight), len(dead))
			}
			claimed, err := claimDueQueuedNudgesForTarget(f.dir, f.target, nil, now.Add(time.Minute))
			if err != nil {
				t.Fatalf("claimDueQueuedNudgesForTarget: %v", err)
			}
			if len(claimed) != 2 {
				t.Fatalf("claimed = %d, want both nudges claimable by session %s", len(claimed), f.target.sessionID)
			}
		})
	}
}
