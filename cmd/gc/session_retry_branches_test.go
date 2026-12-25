package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/opjournal/legacyop"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

func TestSessionWakeRetryWithdrawsFirstRoundWaitNudges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		newCLIOpHarness(t, cliOpsOffEnv())
		store, id := newConflictSessionStore(t, "metadata", errors.New("Error 1213 (40001): serialization failure"), false)
		wait, err := store.Create(beads.Bead{
			Type: session.WaitBeadType, Labels: []string{session.WaitBeadLabel, "session:" + id},
			Metadata: map[string]string{"session_id": id, "state": "ready", "nudge_id": "queued-before-conflict"},
		})
		if err != nil {
			t.Fatal(err)
		}
		var withdrawn []string
		withdrawCalls := 0
		var out, errOut bytes.Buffer
		code := doSessionWake(id, &out, &errOut, true, sessionWakeDeps{
			store: store, cityPath: "/city", cityResolved: true, now: func() time.Time { return cliOpT0 },
			withdrawQueuedWaitNudges: func(_ string, ids []string) error {
				withdrawCalls++
				withdrawn = append(withdrawn, ids...)
				return nil
			},
			cityUsesManagedReconciler: func(string) bool { return false },
		})
		if code != 0 || store.writes != 2 {
			t.Fatalf("wake = %d, writes = %d; stderr=%s", code, store.writes, errOut.String())
		}
		if withdrawCalls != 1 || !reflect.DeepEqual(withdrawn, []string{"queued-before-conflict"}) {
			t.Errorf("withdrawals = %d calls, %v; want the first round's nudge once", withdrawCalls, withdrawn)
		}
		if got := cliOpJSON(t, out.Bytes())["wait_nudges_withdrawn"]; got != float64(1) {
			t.Errorf("wait_nudges_withdrawn = %v, want 1", got)
		}
		row, err := store.Get(wait.ID)
		if err != nil || row.Status != "closed" || row.Metadata["state"] != "canceled" {
			t.Fatalf("wait after retry = %+v, %v; want closed/canceled", row, err)
		}
	})
}

type wakeResetConflictStore struct {
	beads.Store
	resets int
}

func (s *wakeResetConflictStore) SetMetadataBatch(id string, patch map[string]string) error {
	if _, reset := patch["pending_create_claim"]; reset && patch["wake_request"] == "" {
		s.resets++
		if s.resets == 1 {
			return errors.New("Error 1213 (40001): serialization failure")
		}
	}
	return s.Store.SetMetadataBatch(id, patch)
}

func TestSessionWakeRetryCompletesOrphanReset(t *testing.T) {
	for _, state := range []string{"suspended", "drained"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				newCLIOpHarness(t, cliOpsOffEnv())
				store := &wakeResetConflictStore{Store: beads.NewMemStore()}
				row, err := store.Create(beads.Bead{
					Type: session.BeadType, Labels: []string{session.LabelSession},
					Metadata: map[string]string{
						"state": state, "template": "removed-template", "pending_create_claim": "true",
						"pending_create_started_at": cliOpT0.Format(time.RFC3339),
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				var out, errOut bytes.Buffer
				code := doSessionWake(row.ID, &out, &errOut, false, sessionWakeDeps{
					store: store, cfg: &config.City{}, now: func() time.Time { return cliOpT0 },
				})
				// The missing template still refuses start, after completing the
				// reset the first round could not persist.
				if code != 1 || !strings.Contains(errOut.String(), "no configured agent runs its template") || strings.Contains(errOut.String(), "session store busy") {
					t.Fatalf("wake = %d; stderr=%s, want missing-template refusal after reset", code, errOut.String())
				}
				if store.resets != 2 {
					t.Errorf("reset attempts = %d, want 2 even though the first wake moved the row to asleep", store.resets)
				}
				got, err := store.Get(row.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.Metadata["state"] != "asleep" {
					t.Errorf("state = %q, want asleep", got.Metadata["state"])
				}
				for _, key := range []string{"pending_create_claim", "pending_create_started_at", "wake_request", "wake_requested_at"} {
					if got.Metadata[key] != "" {
						t.Errorf("%s = %q, want cleared by the retried reset", key, got.Metadata[key])
					}
				}
			})
		})
	}
}

// wakeResolutionConflictStore models contention throughout the first target
// resolution, including its reopen-to-create fallback. The next resolution
// reads the target afresh and can reopen it. A separate wake-write error lets
// the test distinguish a per-command allowance from a per-step allowance.
type wakeResolutionConflictStore struct {
	beads.Store
	target          string
	rounds          int
	resolveFailures int
	wakeWrites      int
	wakeErr         error
}

func (s *wakeResolutionConflictStore) Get(id string) (beads.Bead, error) {
	if id == s.target {
		s.rounds++
	}
	return s.Store.Get(id)
}

func (s *wakeResolutionConflictStore) Tx(msg string, fn func(beads.Tx) error) error {
	if s.rounds == 1 && strings.HasPrefix(msg, "gc: reopen configured named session ") {
		s.resolveFailures++
		return errors.New("Error 1213 (40001): serialization failure")
	}
	return s.Store.Tx(msg, fn)
}

func (s *wakeResolutionConflictStore) Create(b beads.Bead) (beads.Bead, error) {
	if s.rounds == 1 && b.Type == session.BeadType {
		s.resolveFailures++
		return beads.Bead{}, errors.New("Error 1213 (40001): serialization failure")
	}
	return s.Store.Create(b)
}

func (s *wakeResolutionConflictStore) SetMetadataBatch(id string, patch map[string]string) error {
	if patch["wake_request"] == "explicit" {
		s.wakeWrites++
		if s.wakeErr != nil {
			return s.wakeErr
		}
	}
	return s.Store.SetMetadataBatch(id, patch)
}

func TestSessionWakeResolutionRetryKeepsAdmissionAndBudget(t *testing.T) {
	for _, writeConflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("wake_write_conflict=%t", writeConflict), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newCLIOpHarness(t, map[string]string{"GC_OPS_LIFECYCLE": "require"})
				c := newCLIOpCity(t, h, nil)
				c.closeForReopen(t)
				cfg, err := loadCityConfig(c.dir, io.Discard)
				if err != nil {
					t.Fatal(err)
				}
				store := &wakeResolutionConflictStore{Store: c.reloadSessions(t), target: killPokeSessionIdentity}
				wantCode := 0
				if writeConflict {
					store.wakeErr = errors.New("Error 1213 (40001): serialization failure")
					wantCode = 1
				}
				var out, errOut bytes.Buffer
				code := doSessionWake(store.target, &out, &errOut, true, sessionWakeDeps{
					store: store, cfg: cfg, cityPath: c.dir, opKey: "retry-reopen", now: func() time.Time { return cliOpT0 },
				})
				if code != wantCode || store.rounds != 2 || store.resolveFailures == 0 || store.wakeWrites != 1 {
					t.Fatalf("wake = %d, resolution rounds = %d, conflicts = %d, wake writes = %d; stdout=%s stderr=%s", code, store.rounds, store.resolveFailures, store.wakeWrites, out.String(), errOut.String())
				}
				op := cliOpOnly(t, h.opStore)
				if op.Conversation != c.bead.ID || op.Kind != opjournal.KindWake {
					t.Fatalf("op = %+v, want the original named row's single wake", op)
				}
				if writeConflict {
					cliOpWantOutcome(t, op, opjournal.ArmFailed, opjournal.ReasonOther, "")
					want := fmt.Sprintf("gc session wake: session store busy (concurrent update, retried once): %s; run the command again\ngc session wake: op %s (key retry-reopen): failed{other}\n", store.wakeErr, op.ID)
					if errOut.String() != want {
						t.Errorf("stderr = %q, want %q", errOut.String(), want)
					}
					return
				}
				cliOpWantOutcome(t, op, opjournal.ArmSucceeded, "", legacyop.ViaLegacy)
				if got := cliOpJSON(t, out.Bytes()); got["session_id"] != c.bead.ID || got["op_id"] != op.ID || got["replayed"] == true {
					t.Errorf("wake JSON = %v, want the admitted wake of %s", got, c.bead.ID)
				}
				if row := c.row(t); row.Status == "closed" || row.Metadata["wake_request"] != "explicit" {
					t.Errorf("row = %+v, want reopened with explicit wake", row)
				}
			})
		})
	}
}

type suspendRestoreConflictStore struct {
	beads.Store
	restores int
}

func (s *suspendRestoreConflictStore) Update(id string, opts beads.UpdateOpts) error {
	if opts.Metadata["state"] == "active" {
		s.restores++
		return errors.New("Error 1213 (40001): serialization failure")
	}
	return s.Store.Update(id, opts)
}

func TestSessionSuspendFailedRestoreIsNotRetried(t *testing.T) {
	newCLIOpHarness(t, cliOpsOffEnv())
	store := &suspendRestoreConflictStore{Store: beads.NewMemStore()}
	row, err := store.Create(beads.Bead{
		Type: session.BeadType, Labels: []string{session.LabelSession},
		Metadata: map[string]string{"state": "active", "session_name": "failed-stop"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "failed-stop", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	sp.StopErrors["failed-stop"] = errors.New("runtime stop refused")
	var out, errOut bytes.Buffer
	code := doSessionSuspend(row.ID, &out, &errOut, false, sessionSuspendDeps{
		store: beads.SessionStore{Store: store}, provider: sp, cityPath: t.TempDir(),
	})
	if code != 1 || store.restores != 1 || out.Len() != 0 {
		t.Fatalf("suspend = %d, restore attempts = %d; stdout=%s stderr=%s", code, store.restores, out.String(), errOut.String())
	}
	for _, text := range []string{"runtime stop refused", "restoring the row", "Error 1213 (40001): serialization failure"} {
		if !strings.Contains(errOut.String(), text) {
			t.Errorf("stderr = %q, want original diagnostic %q", errOut.String(), text)
		}
	}
	if strings.Contains(errOut.String(), "session store busy") || !sp.IsRunning("failed-stop") {
		t.Errorf("failed stop must stay an error over a running runtime; stderr=%s", errOut.String())
	}
	stops := 0
	for _, call := range sp.SnapshotCalls() {
		if call.Method == "Stop" {
			stops++
		}
	}
	if stops != 1 {
		t.Errorf("runtime stop attempts = %d, want 1", stops)
	}
}
