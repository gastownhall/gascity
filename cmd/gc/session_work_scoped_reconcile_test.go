package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// workScopedName is a work-scoped row's adhoc session name, as an API agent
// create on a multi-session template generates it.
const workScopedName = "worker-adhoc-0123456789"

// workScopedWorld is one reconciler mode driving a fixture: legacy's ticks or
// v2's passes, each with every effect released.
type workScopedWorld interface {
	step(t *testing.T)
	advance(d time.Duration)
	row(t *testing.T, id string) beads.Bead
	store() beads.Store
	running(name string) bool
	// draining reports a drain the mode holds on row id: legacy's drain
	// tracker, v2's stop request on the row.
	draining(t *testing.T, id string) bool
}

type workScopedLegacy struct{ w *legacyWorld }

func (l workScopedLegacy) step(t *testing.T)       { l.w.once(t) }
func (l workScopedLegacy) advance(d time.Duration) { l.w.clk.Advance(d) }
func (l workScopedLegacy) store() beads.Store      { return l.w.store }
func (l workScopedLegacy) running(name string) bool {
	return l.w.sp.IsRunning(name)
}

func (l workScopedLegacy) row(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := l.w.store.Get(id)
	if err != nil {
		t.Fatalf("legacy: get %s: %v", id, err)
	}
	return b
}

func (l workScopedLegacy) draining(_ *testing.T, id string) bool { return l.w.dt.get(id) != nil }

type workScopedV2 struct{ w *v2World }

func (v workScopedV2) step(t *testing.T)       { v.w.once(t) }
func (v workScopedV2) advance(d time.Duration) { v.w.s.advance(d) }
func (v workScopedV2) store() beads.Store      { return v.w.s.legs[0].cache }
func (v workScopedV2) running(name string) bool {
	return v.w.sp.IsRunning(name)
}

func (v workScopedV2) draining(t *testing.T, id string) bool {
	return v.row(t, id).Metadata[session.DrainIntentReasonKey] != ""
}

func (v workScopedV2) row(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := v.w.s.legs[0].backing.Get(id)
	if err != nil {
		t.Fatalf("v2: get %s: %v", id, err)
	}
	return b
}

// forEachReconcilerMode runs check against f in legacy and in v2, each from
// the same seeded rows.
func forEachReconcilerMode(t *testing.T, f parityFixture, check func(t *testing.T, w workScopedWorld)) {
	t.Helper()
	t.Run("legacy", func(t *testing.T) {
		check(t, workScopedLegacy{newLegacyWorld(t, f, t.TempDir(), f.beads())})
	})
	t.Run("v2", func(t *testing.T) {
		check(t, workScopedV2{newV2World(t, f, t.TempDir(), f.beads(), nil, "", nil)})
	})
}

// workScopedRow is the work-scoped session row gc-1 of the worker template,
// created by an API agent create, in state, with meta.
func workScopedRow(state string, meta ...string) beads.Bead {
	const id = "gc-1"
	base := []string{
		"template", "worker", "state", state, "session_name", workScopedName, "agent_name", workScopedName,
		"session_origin", "ephemeral", session.WorkScopedMetadataKey, "true", "generation", "1",
		"continuation_epoch", "1", "instance_token", "tok-" + id,
	}
	return sessionRow(id, append(base, meta...)...)
}

// workFor is a work bead routed to the worker template, assigned to assignee,
// in status.
func workFor(id, assignee, status string) beads.Bead {
	return beads.Bead{ID: id, Title: id, Type: "task", Status: status, Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}
}

// workScopedSibling is what else of the worker template is desired beside
// the work-scoped row gc-1: rows, work and runtimes added to a fixture, and
// the city when it is not workerCity(3).
type workScopedSibling struct {
	name     string
	rows     []parityRow
	work     []parityRow
	runtimes []simRuntime
	city     func() *config.City
}

// workScopedSiblings are the shapes a work-scoped row's lifecycle must not
// depend on: no other session of its template, a pool seat of it holding
// work, and an always named session the config keeps desired.
func workScopedSiblings() []workScopedSibling {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	return []workScopedSibling{
		{name: "no sibling"},
		{
			name: "working pool seat",
			rows: []parityRow{poolRow("gc-2", "worker", 1, "awake", "instance_token", "tok-gc-2",
				"last_woke_at", at(-time.Minute), "continuation_epoch", "1")},
			work:     []parityRow{workFor("gw-seat", "gc-2", "in_progress")},
			runtimes: []simRuntime{{id: "gc-2", epoch: "1", token: "tok-gc-2"}},
		},
		{
			name: "always named session",
			city: func() *config.City {
				cfg := workerCity(3)
				cfg.NamedSessions = []config.NamedSession{{Template: "worker", Mode: "always"}}
				return cfg
			},
		},
	}
}

// beside returns f with s added.
func (s workScopedSibling) beside(f parityFixture) parityFixture {
	f.Rows = append(slices.Clone(f.Rows), s.rows...)
	f.Work = append(slices.Clone(f.Work), s.work...)
	f.Runtimes = append(slices.Clone(f.Runtimes), s.runtimes...)
	if s.city != nil {
		f.City = s.city
	}
	return f
}

// Covers AC-2: a work-scoped row keeps its own identity through legacy's
// overlay and v2's pool-row and overlay selection, also when its identity is
// a client alias with a numeric suffix, which is not a pool slot.
func TestWorkScopedRowKeepsItsIdentity(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, tc := range []struct {
		name     string
		identity []string
	}{
		{"alias=", []string{"alias", ""}},
		{"alias=helper", []string{"alias", "helper"}},
		{"numbered alias worker-7", []string{"alias", "worker-7", "agent_name", "worker-7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := workScopedRow("awake", append([]string{"last_woke_at", at(-time.Minute)}, tc.identity...)...)
			f := parityFixture{
				Name:     "work-scoped identity",
				Rows:     []parityRow{row},
				Work:     []parityRow{workFor("gw-1", workScopedName, "in_progress")},
				Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
			}
			forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
				for range 3 {
					w.step(t)
				}
				got := w.row(t, "gc-1")
				for _, k := range []string{"session_name", "alias", "agent_name", "template"} {
					if got.Metadata[k] != row.Metadata[k] {
						t.Errorf("%s = %q, want %q", k, got.Metadata[k], row.Metadata[k])
					}
				}
				for _, k := range []string{"pool_slot", "pool_managed"} {
					if v := got.Metadata[k]; v != "" {
						t.Errorf("%s = %q, want none", k, v)
					}
				}
				if got.Status == "closed" {
					t.Errorf("row closed while it holds in_progress work")
				}
			})
		})
	}
}

// workScopedWakeGrace is how long after its last wake a work-scoped row with
// no work is kept (SESSION-RECON-015).
const workScopedWakeGrace = 5 * time.Minute

// Covers AC-3: a work-scoped pending create on a template with no scale
// demand for it starts, and is not drained while within its wake grace,
// whatever else of its template is desired.
func TestWorkScopedAsyncCreateStartsWithoutDemand(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, sib := range workScopedSiblings() {
		t.Run(sib.name, func(t *testing.T) {
			f := sib.beside(parityFixture{
				Name: "work-scoped pending create",
				Rows: []parityRow{workScopedRow("creating", "pending_create_claim", "true", "pending_create_started_at", at(0))},
			})
			forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
				for range 3 {
					w.step(t)
				}
				got := w.row(t, "gc-1")
				if !w.running(workScopedName) {
					t.Fatalf("work-scoped create never started; row state %q", got.Metadata["state"])
				}
				woke, err := time.Parse(time.RFC3339, got.Metadata["last_woke_at"])
				if err != nil {
					t.Fatalf("last_woke_at %q: %v", got.Metadata["last_woke_at"], err)
				}
				for _, k := range []string{"pool_managed", "pool_slot"} {
					if v := got.Metadata[k]; v != "" {
						t.Errorf("%s = %q, want none", k, v)
					}
				}
				if origin := got.Metadata["session_origin"]; origin != "ephemeral" {
					t.Errorf("session_origin = %q, want ephemeral", origin)
				}
				for elapsed := time.Duration(0); elapsed+time.Minute < workScopedWakeGrace; {
					w.advance(time.Minute)
					elapsed += time.Minute
					w.step(t)
					got = w.row(t, "gc-1")
					if !w.running(workScopedName) || got.Status == "closed" || w.draining(t, "gc-1") {
						t.Fatalf("drained %s after last_woke_at %s: running=%t status=%s state=%q draining=%t",
							elapsed, woke.Format(time.RFC3339), w.running(workScopedName), got.Status, got.Metadata["state"], w.draining(t, "gc-1"))
					}
				}
			})
		})
	}
}

// reclaimWorkScoped runs w until its row gc-1 closes, at most ticks steps,
// each a minute apart, and reports whether it closed.
func reclaimWorkScoped(t *testing.T, w workScopedWorld, ticks int) bool {
	t.Helper()
	for range ticks {
		w.step(t)
		if w.row(t, "gc-1").Status == "closed" {
			return true
		}
		w.advance(time.Minute)
	}
	return false
}

// Covers AC-4: a running work-scoped row past its create and wake-grace
// windows, with no work under any of its identities and no hold, is drained,
// stopped and closed by the controller alone, with no drain-ack, whatever
// else of its template is desired.
func TestSessionDifferential_WorkScopedIdleRowReclaimed(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, sib := range workScopedSiblings() {
		for _, alias := range []string{"", "helper"} {
			t.Run(sib.name+"/alias="+alias, func(t *testing.T) {
				f := sib.beside(parityFixture{
					Name:     "work-scoped idle row",
					Rows:     []parityRow{workScopedRow("awake", "alias", alias, "last_woke_at", at(-time.Hour))},
					Work:     []parityRow{workFor("gw-done", workScopedName, "closed")},
					Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
				})
				forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
					if !reclaimWorkScoped(t, w, 12) {
						got := w.row(t, "gc-1")
						t.Fatalf("%s: idle work-scoped row not reclaimed: status=%s state=%q origin=%q running=%t draining=%t",
							t.Name(), got.Status, got.Metadata["state"], got.Metadata["session_origin"], w.running(workScopedName), w.draining(t, "gc-1"))
					}
					if w.running(workScopedName) {
						t.Errorf("row closed with its runtime still running")
					}
				})
			})
		}
	}
}

// Covers AC-5: a work-scoped row past its windows that holds in_progress work,
// or ready open work assigned to it, is neither drained nor closed; once that
// work closes it is reclaimed as an idle one, whatever else of its template
// is desired.
func TestWorkScopedRowWithWorkIsKeptUntilTheWorkCloses(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, sib := range workScopedSiblings() {
		for _, tc := range []struct{ name, status, assignee string }{
			{"in_progress by session name", "in_progress", workScopedName},
			{"ready open by session name", "open", workScopedName},
			{"in_progress by bead id", "in_progress", "gc-1"},
			{"ready open by alias", "open", "helper"},
		} {
			t.Run(sib.name+"/"+tc.name, func(t *testing.T) {
				f := sib.beside(parityFixture{
					Name:     "work-scoped row with work",
					Rows:     []parityRow{workScopedRow("awake", "alias", "helper", "last_woke_at", at(-time.Hour))},
					Work:     []parityRow{workFor("gw-1", tc.assignee, tc.status)},
					Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
				})
				forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
					for range 6 {
						w.step(t)
						got := w.row(t, "gc-1")
						if got.Status == "closed" || !w.running(workScopedName) || w.draining(t, "gc-1") {
							t.Fatalf("row holding %s work reclaimed: status=%s running=%t draining=%t",
								tc.status, got.Status, w.running(workScopedName), w.draining(t, "gc-1"))
						}
						w.advance(time.Minute)
					}
					if err := w.store().Close("gw-1"); err != nil {
						t.Fatalf("close work: %v", err)
					}
					if !reclaimWorkScoped(t, w, 12) {
						got := w.row(t, "gc-1")
						t.Fatalf("row not reclaimed after its work closed: status=%s running=%t draining=%t",
							got.Status, w.running(workScopedName), w.draining(t, "gc-1"))
					}
				})
			})
		}
	}
}

// A pin (gc session pin, POST /session/{id}/pin) keeps a work-scoped row past
// its windows with no work: it stays running and undrained, whatever else of
// its template is desired. Once unpinned it is reclaimed as an idle one.
func TestWorkScopedPinnedRowIsKeptUntilUnpinned(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, sib := range workScopedSiblings() {
		t.Run(sib.name, func(t *testing.T) {
			f := sib.beside(parityFixture{
				Name:     "pinned work-scoped row",
				Rows:     []parityRow{workScopedRow("awake", "last_woke_at", at(-time.Hour), "pin_awake", "true")},
				Work:     []parityRow{workFor("gw-done", workScopedName, "closed")},
				Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}},
			})
			forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
				for range 12 {
					w.step(t)
					got := w.row(t, "gc-1")
					if got.Status == "closed" || !w.running(workScopedName) || w.draining(t, "gc-1") {
						t.Fatalf("pinned row reclaimed: status=%s state=%q close_reason=%q running=%t draining=%t",
							got.Status, got.Metadata["state"], got.Metadata["close_reason"], w.running(workScopedName), w.draining(t, "gc-1"))
					}
					w.advance(time.Minute)
				}
				if err := sessionFrontDoor(w.store()).SetPinAwake("gc-1", false); err != nil {
					t.Fatalf("unpin: %v", err)
				}
				if !reclaimWorkScoped(t, w, 12) {
					got := w.row(t, "gc-1")
					t.Fatalf("row not reclaimed after its unpin: status=%s state=%q running=%t draining=%t",
						got.Status, got.Metadata["state"], w.running(workScopedName), w.draining(t, "gc-1"))
				}
				if w.running(workScopedName) {
					t.Errorf("row closed with its runtime still running")
				}
			})
		})
	}
}

// A pin also wakes a work-scoped row that went to sleep past its windows with
// no work (a max-session-age restart, an idle sleep) instead of letting the
// controller reclaim it.
func TestWorkScopedPinnedAsleepRowIsWoken(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	for _, sib := range workScopedSiblings() {
		for _, sleepReason := range []string{string(session.SleepReasonMaxSessionAge), string(session.SleepReasonIdle)} {
			t.Run(sib.name+"/"+sleepReason, func(t *testing.T) {
				f := sib.beside(parityFixture{
					Name: "pinned asleep work-scoped row",
					Rows: []parityRow{workScopedRow("asleep", "last_woke_at", at(-time.Hour), "slept_at", at(-30*time.Minute),
						"sleep_reason", sleepReason, "pin_awake", "true")},
				})
				forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
					for tick := range 6 {
						w.step(t)
						got := w.row(t, "gc-1")
						if got.Status == "closed" || w.draining(t, "gc-1") || (tick >= 2 && !w.running(workScopedName)) {
							t.Fatalf("tick %d: pinned asleep row not woken: status=%s state=%q sleep_reason=%q close_reason=%q running=%t draining=%t",
								tick, got.Status, got.Metadata["state"], got.Metadata["sleep_reason"], got.Metadata["close_reason"], w.running(workScopedName), w.draining(t, "gc-1"))
						}
						w.advance(time.Minute)
					}
				})
			})
		}
	}
}

// A pin keeps a work-scoped session, not its conversation: the row is not a
// committed manual conversation (SESSION-LIFE-MANUAL-LOSS), so when its
// process is lost the dead-runtime heal resets its conversation in both modes
// and the pin starts it again in a new one (SESSION-RECON-025). Beside it, a
// manual row holding the same conversation, the shape such an API create had
// before the marker, keeps it through the heal; it is quarantined, so that the
// heal, not its resume, is what it shows.
func TestWorkScopedPinnedRowStartsANewConversationAfterItsProcessIsLost(t *testing.T) {
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	const manualName = "worker-adhoc-manual"
	const conversation = "conversation-1"
	committed := []string{
		"last_woke_at", at(-time.Hour), "pin_awake", "true",
		"session_key", conversation, "started_config_hash", "v6:abc",
	}
	f := parityFixture{
		Name: "pinned work-scoped and manual rows whose process is lost",
		Rows: []parityRow{
			workScopedRow("awake", committed...),
			sessionRow("gc-2", append([]string{
				"template", "worker", "state", "awake", "session_name", manualName,
				"agent_name", manualName, "session_origin", "manual", "generation", "1", "continuation_epoch", "1",
				"instance_token", "tok-gc-2", "quarantined_until", at(time.Hour),
			}, committed...)...),
		},
	}
	forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
		for range 3 {
			w.step(t)
			w.advance(time.Minute)
		}
		got := w.row(t, "gc-1")
		if got.Status == "closed" || !w.running(workScopedName) {
			t.Fatalf("pinned work-scoped row not started again after its process was lost: status=%s state=%q close_reason=%q running=%t",
				got.Status, got.Metadata["state"], got.Metadata["close_reason"], w.running(workScopedName))
		}
		if got.Metadata["session_key"] == conversation {
			t.Errorf("pinned work-scoped row resumed %q after its process was lost, want a new conversation", conversation)
		}
		manual := w.row(t, "gc-2")
		if manual.Status == "closed" || manual.Metadata["session_key"] != conversation || manual.Metadata["started_config_hash"] == "" {
			t.Errorf("manual control after the heal: status=%s state=%q session_key=%q started_config_hash=%q, want it open with %q and its hash kept",
				manual.Status, manual.Metadata["state"], manual.Metadata["session_key"], manual.Metadata["started_config_hash"], conversation)
		}
	})
}

// poolDemandHookCity is a city whose worker template is multi-session and
// whose bd answers only the routed pool query, with routed work: it reports
// the city directory and the bd log.
func poolDemandHookCity(t *testing.T) (cityDir, fakeBin, logPath string) {
	t.Helper()
	cityDir, fakeBin = t.TempDir(), t.TempDir()
	logPath = filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := "[workspace]\nname = \"test-city\"\n\n[[agent]]\nname = \"worker\"\nmax_active_sessions = 3\n"
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"pool-work","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`, logPath)
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return cityDir, fakeBin, logPath
}

// Covers AC-7: after the controller has reconciled a running work-scoped row
// and a running manual adhoc row of one template, the pool-demand hook run
// under each row's runtime environment admits the work-scoped session to the
// routed pool work and refuses the manual one.
func TestWorkScopedSessionClaimsRoutedPoolWork(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	at := func(d time.Duration) string { return parityNow.Add(d).UTC().Format(time.RFC3339) }
	const manualName = "worker-adhoc-manual"
	f := parityFixture{
		Name: "work-scoped and manual rows",
		Rows: []parityRow{
			workScopedRow("awake", "last_woke_at", at(-time.Minute)),
			sessionRow("gc-2", "template", "worker", "state", "awake", "session_name", manualName, "agent_name", manualName,
				"session_origin", "manual", "generation", "1", "continuation_epoch", "1", "instance_token", "tok-gc-2",
				"last_woke_at", at(-time.Minute)),
		},
		Runtimes: []simRuntime{{id: "gc-1", epoch: "1", token: "tok-gc-1"}, {id: "gc-2", epoch: "1", token: "tok-gc-2"}},
	}
	forEachReconcilerMode(t, f, func(t *testing.T, w workScopedWorld) {
		for range 3 {
			w.step(t)
		}
		infos := map[string]session.Info{}
		for _, info := range sessionRows(t, w.store()) {
			infos[info.ID] = info
		}
		cityDir, fakeBin, logPath := poolDemandHookCity(t)
		for _, tc := range []struct {
			id        string
			wantClaim bool
		}{
			{"gc-1", true},
			{"gc-2", false},
		} {
			info, ok := infos[tc.id]
			if !ok {
				t.Fatalf("row %s not listed after reconciling", tc.id)
			}
			env := session.RuntimeEnvWithSessionContext(info, 1, 1, "tok-"+tc.id)
			clearGCEnv(t)
			clearInheritedCityRoutingEnv(t)
			t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GC_BEADS", "exec:"+filepath.Join(fakeBin, "bd"))
			t.Setenv("GC_CITY", cityDir)
			for _, k := range []string{"GC_TEMPLATE", "GC_ALIAS", "GC_SESSION_ID", "GC_SESSION_NAME", "GC_SESSION_ORIGIN"} {
				t.Setenv(k, env[k])
			}
			if err := os.WriteFile(logPath, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := cmdHook(nil, &stdout, &stderr)
			logData, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			claimed := code == 0 && strings.Contains(stdout.String(), `"pool-work"`) &&
				strings.Contains(string(logData), "--metadata-field gc.routed_to=worker")
			if claimed != tc.wantClaim {
				t.Errorf("%s (GC_SESSION_ORIGIN=%q GC_ALIAS=%q): admitted to routed pool work = %t, want %t; code=%d stdout=%q stderr=%s",
					tc.id, env["GC_SESSION_ORIGIN"], env["GC_ALIAS"], claimed, tc.wantClaim, code, stdout.String(), stderr.String())
			}
		}
	})
}
