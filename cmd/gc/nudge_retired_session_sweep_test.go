package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// retiredNudgeTestCity builds a city dir with one worker session created,
// suspended and slept unheld (so a nudge would queue behind a managed wake),
// and returns its manager and store. The managed-reconciler and poke seams are
// pinned to the dir, as the triage repro does.
func retiredNudgeTestCity(t *testing.T) (string, *session.Manager, *runtime.Fake, session.Info) {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	store := openNudgeBeadStore(dir)
	fake := runtime.NewFake()
	mgr := newSessionManagerWithConfig(dir, store, fake, nil)
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{
		Template: "worker", Title: "Worker", Command: "claude", WorkDir: dir, Provider: "claude",
		ExtraMeta: map[string]string{"session_origin": "manual"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	sleepUnheld(t, store, info.ID)
	prevManaged := nudgeCityUsesManagedReconciler
	prevPoke := nudgePokeController
	nudgeCityUsesManagedReconciler = func(cityPath string) bool { return cityPath == dir }
	nudgePokeController = func(string, reconcilekey.Key) error { return nil }
	t.Cleanup(func() {
		nudgeCityUsesManagedReconciler = prevManaged
		nudgePokeController = prevPoke
	})
	return dir, mgr, fake, info
}

// createSweepRow creates one more worker session row in the city the manager
// serves, with extra metadata.
func createSweepRow(t *testing.T, mgr *session.Manager, dir string, extra map[string]string) session.Info {
	t.Helper()
	md := map[string]string{"session_origin": "manual"}
	for k, v := range extra {
		md[k] = v
	}
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{Template: "worker", Title: "worker", Command: "claude", WorkDir: dir, Provider: "claude", ExtraMeta: md})
	if err != nil {
		t.Fatalf("Create worker: %v", err)
	}
	return info
}

// closeSweepRow closes the session row id.
func closeSweepRow(t *testing.T, mgr *session.Manager, dir, id string) {
	t.Helper()
	if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), id); err != nil {
		t.Fatalf("Close(%s): %v", id, err)
	}
}

// wantSweepKeepsPending runs the sweep and fails unless it moved nothing and
// the queue still holds want pending items and nothing dead.
func wantSweepKeepsPending(t *testing.T, dir string, cfg *config.City, store beads.Store, want int) {
	t.Helper()
	moved, err := sweepRetiredSessionNudges(dir, cfg, beads.NudgesStore{Store: store}, beads.SessionStore{Store: store}, time.Now())
	if err != nil || moved != 0 {
		t.Fatalf("sweep = (%d, %v), want (0, nil)", moved, err)
	}
	pending, _, dead := sweepQueueBuckets(t, dir)
	if len(pending) != want || len(dead) != 0 {
		t.Fatalf("queue pending/dead = %d/%d, want %d/0", len(pending), len(dead), want)
	}
}

// sweepQueueBuckets reads the queue's raw state so a test can assert bucket
// membership without the maintaining list's own sweep running first.
func sweepQueueBuckets(t *testing.T, dir string) (pending, inFlight, dead []nudgequeue.Item) {
	t.Helper()
	state, err := nudgequeue.LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	return state.Pending, state.InFlight, state.Dead
}

// enqueueSweepItem queues one hand-keyed item fenced to sessionID, so a test
// can choose the queue key it is served by independently of the target that
// would have nudged it.
func enqueueSweepItem(t *testing.T, dir string, store beads.NudgesStore, key, sessionID, id string) {
	t.Helper()
	item := newQueuedNudgeWithOptions(key, "sweep me", "session", time.Now(), queuedNudgeOptions{ID: id, SessionID: sessionID})
	if err := enqueueQueuedNudgeWithStore(dir, store, item); err != nil {
		t.Fatalf("enqueueQueuedNudgeWithStore: %v", err)
	}
}

func assertShadowTerminated(t *testing.T, store beads.NudgesStore, item nudgequeue.Item) {
	t.Helper()
	if item.BeadID == "" {
		t.Fatalf("item %s has no shadow bead", item.ID)
	}
	shadow, err := store.Get(item.BeadID)
	if err != nil {
		t.Fatalf("reading shadow bead %s: %v", item.BeadID, err)
	}
	if shadow.Status != "closed" || shadow.Metadata["state"] != "failed" || shadow.Metadata["terminal_reason"] != "session-terminated" {
		t.Fatalf("shadow bead = status %q state %q terminal_reason %q, want closed/failed/session-terminated",
			shadow.Status, shadow.Metadata["state"], shadow.Metadata["terminal_reason"])
	}
}

// TestRetiredSessionNudgeSweepDeadLettersOrphans covers AC-4 of
// gastownhall/gascity#4534: a pending item fenced to a retired session moves
// to Dead with LastError session-terminated and its gc:nudge shadow closed
// failed — through the sweep itself and through the controller's
// nudge-maintenance watchdog that wires it (the same call in legacy and
// supervisor dispatcher modes; the watchdog runs off the orders lane in
// both).
func TestRetiredSessionNudgeSweepDeadLettersOrphans(t *testing.T) {
	t.Run("direct-sweep", func(t *testing.T) {
		dir, mgr, fake, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		target := nudgeTarget{
			cityPath: dir, cfg: cfg, sessionID: info.ID, sessionName: info.SessionName,
			identity: "worker", agent: cfg.Agents[0],
		}
		var stdout, stderr bytes.Buffer
		if code := deliverSessionNudgeWithWorker(target, store, fake, nudgeDeliveryImmediate, &stdout, &stderr); code != 0 {
			t.Fatalf("deliverSessionNudgeWithWorker = %d, want 0 (queued); stderr: %s", code, stderr.String())
		}
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err != nil {
			t.Fatalf("sweepRetiredSessionNudges: %v", err)
		}
		if moved != 1 {
			t.Fatalf("sweep moved %d items, want 1", moved)
		}
		pending, inFlight, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 0 || len(inFlight) != 0 || len(dead) != 1 {
			t.Fatalf("queue pending/inFlight/dead = %d/%d/%d, want 0/0/1", len(pending), len(inFlight), len(dead))
		}
		if dead[0].LastError != "session-terminated" {
			t.Fatalf("dead item LastError = %q, want session-terminated", dead[0].LastError)
		}
		assertShadowTerminated(t, store, dead[0])
		// The sweep is idempotent: a second pass moves nothing.
		if moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now()); err != nil || moved != 0 {
			t.Fatalf("second sweep = (%d, %v), want (0, nil)", moved, err)
		}
	})

	for _, dispatcher := range []string{"legacy", "supervisor"} {
		t.Run("watchdog-wiring/"+dispatcher, func(t *testing.T) {
			dir, mgr, fake, info := retiredNudgeTestCity(t)
			store := openNudgeBeadStore(dir)
			cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
			cfg.Daemon.NudgeDispatcher = dispatcher
			target := nudgeTarget{
				cityPath: dir, cfg: cfg, sessionID: info.ID, sessionName: info.SessionName,
				identity: "worker", agent: cfg.Agents[0],
			}
			var stdout, stderr bytes.Buffer
			if code := deliverSessionNudgeWithWorker(target, store, fake, nudgeDeliveryImmediate, &stdout, &stderr); code != 0 {
				t.Fatalf("deliverSessionNudgeWithWorker = %d, want 0 (queued); stderr: %s", code, stderr.String())
			}
			if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID); err != nil {
				t.Fatalf("Close: %v", err)
			}
			var controllerStderr bytes.Buffer
			cr := &CityRuntime{
				cityName:            "test-city",
				cfg:                 cfg,
				cityPath:            dir,
				standaloneCityStore: store,
				stdout:              io.Discard,
				stderr:              &controllerStderr,
				logPrefix:           "gc test",
			}
			cr.runNudgeMailSweepWatchdog(cfg, time.Now())
			pending, inFlight, dead := sweepQueueBuckets(t, dir)
			if len(pending) != 0 || len(inFlight) != 0 || len(dead) != 1 {
				t.Fatalf("queue pending/inFlight/dead = %d/%d/%d, want 0/0/1; controller stderr: %s",
					len(pending), len(inFlight), len(dead), controllerStderr.String())
			}
			if dead[0].LastError != "session-terminated" {
				t.Fatalf("dead item LastError = %q, want session-terminated", dead[0].LastError)
			}
			if !strings.Contains(controllerStderr.String(), "dead-lettered 1 nudge(s) whose session terminated") {
				t.Fatalf("controller stderr = %q, want the dead-letter line", controllerStderr.String())
			}
			if strings.Contains(controllerStderr.String(), "retired-session sweep:") {
				t.Fatalf("controller stderr = %q, want no sweep error", controllerStderr.String())
			}
			assertShadowTerminated(t, store, dead[0])
		})
	}
}

// TestRetiredSessionSweepSkipsUnfencedAndConfigless asserts the sweep's
// cheap-exit paths: a queue with no fenced pending item never opens a store
// (moved 0, no error), and a nil config sweep is a no-op.
func TestRetiredSessionSweepSkipsUnfencedAndConfigless(t *testing.T) {
	dir, _, _, _ := retiredNudgeTestCity(t)
	store := openNudgeBeadStore(dir)
	enqueueSweepItem(t, dir, store, "worker", "", "n-unfenced")
	if moved, err := sweepRetiredSessionNudges(dir, nil, store, beads.SessionStore{Store: store}, time.Now()); err != nil || moved != 0 {
		t.Fatalf("nil-config sweep = (%d, %v), want (0, nil)", moved, err)
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
	if moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now()); err != nil || moved != 0 {
		t.Fatalf("unfenced sweep = (%d, %v), want (0, nil)", moved, err)
	}
}

// TestRetiredSessionNudgeSweepKeepsSeatedItems covers AC-5 of
// gastownhall/gascity#4534: a pending item whose fenced session is not
// retired, or whose key a configured named session, a configured agent
// template, or an open session answers, stays Pending whatever its fence.
func TestRetiredSessionNudgeSweepKeepsSeatedItems(t *testing.T) {
	t.Run("fence-not-retired-open-session", func(t *testing.T) {
		dir, _, _, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		enqueueSweepItem(t, dir, store, info.ID, info.ID, "n-open-fence")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err != nil || moved != 0 {
			t.Fatalf("sweep = (%d, %v), want (0, nil)", moved, err)
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
	t.Run("named-session-key", func(t *testing.T) {
		dir, mgr, _, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{
			Agents:        []config.Agent{{Name: "worker", Provider: "claude"}},
			NamedSessions: []config.NamedSession{{Name: "reviewer", Template: "worker"}},
		}
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		enqueueSweepItem(t, dir, store, "reviewer", info.ID, "n-named-key")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err != nil || moved != 0 {
			t.Fatalf("sweep = (%d, %v), want (0, nil)", moved, err)
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
	t.Run("agent-template-key", func(t *testing.T) {
		dir, mgr, _, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		enqueueSweepItem(t, dir, store, "worker", info.ID, "n-template-key")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err != nil || moved != 0 {
			t.Fatalf("sweep = (%d, %v), want (0, nil)", moved, err)
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
	t.Run("open-session-answers-key", func(t *testing.T) {
		// The fence's session closed, but another open session holds the
		// item's key: a successor seat serves it through Leg B.
		dir, mgr, _, closed := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), closed.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		successor, err := mgr.CreateSession(context.Background(), session.CreateOptions{
			Template: "worker", Title: "Successor", Command: "claude", WorkDir: dir, Provider: "claude",
			ExtraMeta: map[string]string{"session_origin": "manual", "alias": "review"},
		})
		if err != nil {
			t.Fatalf("Create successor: %v", err)
		}
		enqueueSweepItem(t, dir, store, "review", closed.ID, "n-successor-key")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err != nil || moved != 0 {
			t.Fatalf("sweep = (%d, %v), want (0, nil)", moved, err)
		}
		if successor.ID == "" {
			t.Fatal("successor session missing")
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
}

// TestRetiredSessionNudgeSweepKeepsServedSeatsAcrossSuccession covers the
// AC-5 seat cases that turn on the row lifecycle rather than the key alone: a
// closed named row the reconciler may still reopen, an open drained row, and a
// named identity whose retired predecessor already has an open successor.
func TestRetiredSessionNudgeSweepKeepsServedSeatsAcrossSuccession(t *testing.T) {
	t.Run("closed-reopen-eligible-named-row-still-in-config", func(t *testing.T) {
		dir, mgr, _, _ := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{
			Agents:        []config.Agent{{Name: "worker", Provider: "claude"}},
			NamedSessions: []config.NamedSession{{Name: "lead", Template: "worker"}},
		}
		row := createSweepRow(t, mgr, dir, map[string]string{session.NamedSessionIdentityMetadata: "lead"})
		closeSweepRow(t, mgr, dir, row.ID)
		enqueueSweepItem(t, dir, store, "lead", row.ID, "n-lead-key")
		enqueueSweepItem(t, dir, store, row.ID, row.ID, "n-lead-id")
		wantSweepKeepsPending(t, dir, cfg, store, 2)
	})
	t.Run("open-drained-row", func(t *testing.T) {
		dir, mgr, _, _ := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		row := createSweepRow(t, mgr, dir, map[string]string{"pool_slot": "7"})
		if err := store.SetMetadata(row.ID, "state", string(session.StateDrained)); err != nil {
			t.Fatalf("SetMetadata: %v", err)
		}
		enqueueSweepItem(t, dir, store, row.ID, row.ID, "n-drained")
		wantSweepKeepsPending(t, dir, cfg, store, 1)
	})
	t.Run("named-identity-whose-retired-predecessor-has-an-open-successor", func(t *testing.T) {
		dir, mgr, _, _ := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{
			Agents:        []config.Agent{{Name: "worker", Provider: "claude"}},
			NamedSessions: []config.NamedSession{{Name: "lead", Template: "worker"}},
		}
		prev := createSweepRow(t, mgr, dir, map[string]string{session.NamedSessionIdentityMetadata: "lead", "continuity_eligible": "false"})
		closeSweepRow(t, mgr, dir, prev.ID)
		enqueueSweepItem(t, dir, store, "lead", prev.ID, "n-lead-successor")
		createSweepRow(t, mgr, dir, map[string]string{session.NamedSessionIdentityMetadata: "lead"})
		wantSweepKeepsPending(t, dir, cfg, store, 1)
	})
}

// TestRetiredSessionNudgeSweepFailuresLeaveItemsAlone covers AC-6 of
// gastownhall/gascity#4534: an unreadable or missing fence row, or a fence
// that changed between the snapshot and the locked run, leaves the item
// exactly where it is — the read failure is returned for the controller's
// stderr, never read as a retirement — and an InFlight item is not a
// candidate at all.
func TestRetiredSessionNudgeSweepFailuresLeaveItemsAlone(t *testing.T) {
	t.Run("fence-row-not-found", func(t *testing.T) {
		dir, _, _, _ := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		enqueueSweepItem(t, dir, store, "ghost", "gc-no-such-session", "n-missing-row")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err == nil || !strings.Contains(err.Error(), `reading session "gc-no-such-session"`) {
			t.Fatalf("sweep err = %v, want the named read error", err)
		}
		if moved != 0 {
			t.Fatalf("sweep moved %d items, want 0", moved)
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
	t.Run("census-fails", func(t *testing.T) {
		dir, mgr, _, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		enqueueSweepItem(t, dir, store, info.ID, info.ID, "n-census-down")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: failingListStore{Store: store}}, time.Now())
		if err == nil || !strings.Contains(err.Error(), "open-session census") {
			t.Fatalf("sweep err = %v, want the census error", err)
		}
		if moved != 0 {
			t.Fatalf("sweep moved %d items, want 0", moved)
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
	t.Run("in-flight-not-touched", func(t *testing.T) {
		dir, mgr, _, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		target := nudgeTarget{
			cityPath: dir, cfg: cfg, sessionID: info.ID, sessionName: info.SessionName,
			identity: "worker", agent: cfg.Agents[0],
		}
		enqueueSweepItem(t, dir, store, info.ID, info.ID, "n-inflight")
		claimed, err := openNudgeQueue(dir, beads.NudgesStore{}).Queue.ClaimBatch(target.claimTarget(dir, nil), time.Now())
		if err != nil || len(claimed) != 1 || claimed[0].ID != "n-inflight" {
			t.Fatalf("ClaimBatch = (%d, %v), want the item", len(claimed), err)
		}
		if err := mgr.Close(context.Background(), testActorIn(t, session.ActorOperator, dir), info.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: store}, time.Now())
		if err != nil || moved != 0 {
			t.Fatalf("sweep = (%d, %v), want (0, nil)", moved, err)
		}
		pending, inFlight, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 0 || len(inFlight) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/inFlight/dead = %d/%d/%d, want 0/1/0", len(pending), len(inFlight), len(dead))
		}
	})
	t.Run("fence-row-read-error", func(t *testing.T) {
		dir, mgr, _, info := retiredNudgeTestCity(t)
		store := openNudgeBeadStore(dir)
		cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
		closeSweepRow(t, mgr, dir, info.ID)
		enqueueSweepItem(t, dir, store, "worker-7", info.ID, "n-read-error")
		moved, err := sweepRetiredSessionNudges(dir, cfg, store, beads.SessionStore{Store: failingSessionGetStore{Store: store}}, time.Now())
		if moved != 0 || err == nil || !strings.Contains(err.Error(), `reading session "`+info.ID+`"`) || !strings.Contains(err.Error(), "session store unavailable") {
			t.Fatalf("sweep = (%d, %v), want (0, the read error naming %s)", moved, err, info.ID)
		}
		pending, _, dead := sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
		var controllerStderr bytes.Buffer
		cr := &CityRuntime{cityName: "test-city", cityPath: dir, cfg: cfg, standaloneCityStore: failingSessionGetStore{Store: store}, stdout: io.Discard, stderr: &controllerStderr, logPrefix: "gc test"}
		cr.runNudgeMailSweepWatchdog(cfg, time.Now())
		if !strings.Contains(controllerStderr.String(), `retired-session sweep: reading session "`+info.ID+`"`) {
			t.Fatalf("controller stderr = %q, want the row read error", controllerStderr.String())
		}
		pending, _, dead = sweepQueueBuckets(t, dir)
		if len(pending) != 1 || len(dead) != 0 {
			t.Fatalf("after watchdog queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
		}
	})
	for _, tc := range []struct {
		name      string
		sessionID func(closedID string) string
	}{
		{name: "re-fenced-to-another-session", sessionID: func(string) string { return "gc-successor" }},
		{name: "re-fenced-to-a-new-epoch", sessionID: func(closedID string) string { return closedID }},
	} {
		t.Run(tc.name+"-between-the-snapshot-and-the-locked-run", func(t *testing.T) {
			dir, mgr, _, info := retiredNudgeTestCity(t)
			store := openNudgeBeadStore(dir)
			cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
			closeSweepRow(t, mgr, dir, info.ID)
			enqueueSweepItem(t, dir, store, "worker-7", info.ID, "n-refenced")
			prev := retiredSweepBeforeLock
			t.Cleanup(func() { retiredSweepBeforeLock = prev })
			retiredSweepBeforeLock = func() {
				if err := updateNudgeQueueState(dir, "test-refence", func(state *nudgeQueueState) error {
					for i := range state.Pending {
						if state.Pending[i].ID == "n-refenced" {
							state.Pending[i].SessionID = tc.sessionID(info.ID)
							state.Pending[i].ContinuationEpoch = "2"
						}
					}
					return nil
				}); err != nil {
					t.Errorf("re-fencing: %v", err)
				}
			}
			wantSweepKeepsPending(t, dir, cfg, store, 1)
		})
	}
	t.Run("fence-changed-under-the-lock", func(t *testing.T) {
		// The plan came from the snapshot; the locked run must only move the
		// item whose fence still matches it.
		now := time.Now().UTC()
		planned := map[string]queuedNudge{
			"n-same":  {ID: "n-same", SessionID: "gc-1", ContinuationEpoch: "5"},
			"n-moved": {ID: "n-moved", SessionID: "gc-1", ContinuationEpoch: "5"},
		}
		state := &nudgeQueueState{Pending: []queuedNudge{
			{ID: "n-same", SessionID: "gc-1", ContinuationEpoch: "5"},
			{ID: "n-moved", SessionID: "gc-1", ContinuationEpoch: "6"},
		}}
		ledger := newNudgeShadowLedger(now)
		if moved := deadLetterRetiredFencePlan(state, planned, ledger, now); moved != 1 {
			t.Fatalf("moved %d items, want 1 (only the unchanged fence)", moved)
		}
		if len(state.Pending) != 1 || state.Pending[0].ID != "n-moved" {
			t.Fatalf("pending = %v, want the re-fenced item", state.Pending)
		}
		if len(state.Dead) != 1 || state.Dead[0].ID != "n-same" || state.Dead[0].LastError != "session-terminated" {
			t.Fatalf("dead = %v, want n-same with session-terminated", state.Dead)
		}
	})
}

// sweepSessionRow is a session row for a MemStore sessions handle: open
// unless closed, on the wisp (ephemeral) tier when wisp.
func sweepSessionRow(id string, closed, wisp bool, meta map[string]string) beads.Bead {
	status := "open"
	if closed {
		status = "closed"
	}
	return beads.Bead{ID: id, Title: id, Type: session.BeadType, Labels: []string{session.LabelSession}, Status: status, Ephemeral: wisp, Metadata: meta}
}

// seedSweepItems appends items to dir's pending queue in one locked write,
// without shadow beads, for fixtures too large to enqueue one by one.
func seedSweepItems(t *testing.T, dir string, items ...queuedNudge) {
	t.Helper()
	if err := updateNudgeQueueState(dir, "test-seed", func(state *nudgeQueueState) error {
		state.Pending = append(state.Pending, items...)
		return nil
	}); err != nil {
		t.Fatalf("seeding the nudge queue: %v", err)
	}
}

// sweepItem is a pending item keyed to key and fenced to fence.
func sweepItem(id, key, fence string) queuedNudge {
	return newQueuedNudgeWithOptions(key, "sweep me", "session", time.Now(), queuedNudgeOptions{ID: id, SessionID: fence})
}

// TestRetiredSessionNudgeSweepCensusReadsTheWispTier covers the census half of
// AC-5 on a relocated sessions binding: the open successor holding the item's
// alias lives on the wisp (ephemeral) tier, which such a binding serves only
// to a beads.FederatedReadTier read, so the item fenced to the retired
// predecessor keeps its seat and stays pending. A census at the store's
// default tier misses the successor and dead-letters a deliverable nudge.
func TestRetiredSessionNudgeSweepCensusReadsTheWispTier(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
	sessions := beads.NewMemStoreFrom(0, []beads.Bead{
		sweepSessionRow("gc-pred", true, false, map[string]string{"template": "worker", "alias": "review", "session_name": "s-pred"}),
		sweepSessionRow("gc-succ", false, true, map[string]string{"template": "worker", "alias": "review", "session_name": "s-succ", "state": "active"}),
	}, nil)
	seedSweepItems(t, dir, sweepItem("n-wisp-successor", "review", "gc-pred"))

	moved, err := sweepRetiredSessionNudges(dir, cfg, openNudgeBeadStore(dir), beads.SessionStore{Store: sessions}, time.Now())
	if err != nil || moved != 0 {
		t.Fatalf("sweep = (%d, %v), want (0, nil): the wisp-tier successor holds the item's alias", moved, err)
	}
	pending, _, dead := sweepQueueBuckets(t, dir)
	if len(pending) != 1 || len(dead) != 0 {
		t.Fatalf("queue pending/dead = %d/%d, want 1/0", len(pending), len(dead))
	}
}

// TestRetiredSessionNudgeSweepSpendsNoReadOnSeatedItems covers the first half
// of the per-pass read budget: an item a seat serves is kept without its
// fence row being read, so more than a pass's budget of seated items ahead of
// an orphan neither fail reads (their rows are gone) nor starve the orphan.
func TestRetiredSessionNudgeSweepSpendsNoReadOnSeatedItems(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
	sessions := beads.NewMemStoreFrom(0, []beads.Bead{sweepSessionRow("gc-zz-orphan", true, false, nil)}, nil)
	items := make([]queuedNudge, 0, nudgeRetiredSweepRowReadBudget+2)
	for i := range nudgeRetiredSweepRowReadBudget + 1 {
		fence := fmt.Sprintf("gc-seated-%03d", i)
		items = append(items, sweepItem("n-"+fence, "worker", fence))
	}
	items = append(items, sweepItem("n-orphan", "gc-zz-orphan", "gc-zz-orphan"))
	seedSweepItems(t, dir, items...)

	moved, err := sweepRetiredSessionNudges(dir, cfg, openNudgeBeadStore(dir), beads.SessionStore{Store: sessions}, time.Now())
	if err != nil || moved != 1 {
		t.Fatalf("sweep = (%d, %v), want (1, nil): seated items cost no row read", moved, err)
	}
	pending, _, dead := sweepQueueBuckets(t, dir)
	if len(pending) != nudgeRetiredSweepRowReadBudget+1 || len(dead) != 1 || dead[0].ID != "n-orphan" {
		t.Fatalf("queue pending/dead = %d/%v, want %d/[n-orphan]", len(pending), dead, nudgeRetiredSweepRowReadBudget+1)
	}
}

// TestRetiredSessionNudgeSweepResumesPastTheReadBudget covers the second half
// of the per-pass read budget: when more unseated fences than one pass may
// read precede an orphan, the next pass resumes after the last fence the
// previous one read, so the orphan is judged then instead of at its TTL. A
// pass's read failures are reported on one line that still unwraps to each.
func TestRetiredSessionNudgeSweepResumesPastTheReadBudget(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
	sessions := beads.NewMemStoreFrom(0, []beads.Bead{sweepSessionRow("gc-zz-orphan", true, false, nil)}, nil)
	items := make([]queuedNudge, 0, nudgeRetiredSweepRowReadBudget+1)
	for i := range nudgeRetiredSweepRowReadBudget {
		fence := fmt.Sprintf("gc-gone-%03d", i)
		items = append(items, sweepItem("n-"+fence, fence, fence))
	}
	items = append(items, sweepItem("n-orphan", "gc-zz-orphan", "gc-zz-orphan"))
	seedSweepItems(t, dir, items...)
	nudges, sessStore := openNudgeBeadStore(dir), beads.SessionStore{Store: sessions}

	moved, err := sweepRetiredSessionNudges(dir, cfg, nudges, sessStore, time.Now())
	if moved != 0 || err == nil {
		t.Fatalf("first sweep = (%d, %v), want (0, the budget's read failures)", moved, err)
	}
	more := fmt.Sprintf("; and %d more of %d session row reads failed", nudgeRetiredSweepRowReadBudget-nudgeRetiredSweepReadErrorsShown, nudgeRetiredSweepRowReadBudget)
	if text := err.Error(); strings.Contains(text, "\n") || !strings.HasPrefix(text, `reading session "gc-gone-000"`) || !strings.HasSuffix(text, more) {
		t.Fatalf("first sweep err = %q, want one line naming the first failures and ending %q", text, more)
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("first sweep err = %v, want it to unwrap to beads.ErrNotFound", err)
	}
	if pending, _, dead := sweepQueueBuckets(t, dir); len(pending) != nudgeRetiredSweepRowReadBudget+1 || len(dead) != 0 {
		t.Fatalf("after the first sweep pending/dead = %d/%d, want %d/0", len(pending), len(dead), nudgeRetiredSweepRowReadBudget+1)
	}

	moved, _ = sweepRetiredSessionNudges(dir, cfg, nudges, sessStore, time.Now())
	if moved != 1 {
		t.Fatalf("second sweep moved %d items, want the orphan the first pass's budget did not reach", moved)
	}
	if _, _, dead := sweepQueueBuckets(t, dir); len(dead) != 1 || dead[0].ID != "n-orphan" || dead[0].LastError != nudgeDeadReasonSessionTerminated {
		t.Fatalf("dead = %v, want only n-orphan, session-terminated", dead)
	}
}

// TestRetiredSessionSweepWatchdogReportsCountAndErrors covers the watchdog's
// report of a partial pass: one that dead-letters an orphan and also fails a
// row read prints the dead-letter count and the read failure, each on its
// own line.
func TestRetiredSessionSweepWatchdogReportsCountAndErrors(t *testing.T) {
	dir, mgr, _, info := retiredNudgeTestCity(t)
	store := openNudgeBeadStore(dir)
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Provider: "claude"}}}
	closeSweepRow(t, mgr, dir, info.ID)
	enqueueSweepItem(t, dir, store, info.ID, info.ID, "n-orphan")
	enqueueSweepItem(t, dir, store, "gc-no-such-session", "gc-no-such-session", "n-unreadable")

	var controllerStderr bytes.Buffer
	cr := &CityRuntime{cityName: "test-city", cfg: cfg, cityPath: dir, standaloneCityStore: store, stdout: io.Discard, stderr: &controllerStderr, logPrefix: "gc test"}
	cr.runNudgeMailSweepWatchdog(cfg, time.Now())
	out := controllerStderr.String()
	if !strings.Contains(out, "gc test: nudge-mail-sweep watchdog: dead-lettered 1 nudge(s) whose session terminated\n") ||
		!strings.Contains(out, `gc test: nudge-mail-sweep watchdog: retired-session sweep: reading session "gc-no-such-session"`) {
		t.Fatalf("controller stderr = %q, want both the dead-letter count and the read failure", out)
	}
	pending, _, dead := sweepQueueBuckets(t, dir)
	if len(pending) != 1 || pending[0].ID != "n-unreadable" || len(dead) != 1 || dead[0].ID != "n-orphan" {
		t.Fatalf("queue pending %v dead %v, want n-unreadable pending and n-orphan dead", pending, dead)
	}
}
