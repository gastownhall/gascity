package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

var drainAckRowNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

// drainAckRowStore returns a conditional-write store holding one awake
// session row at generation 3 with instance token tok-a.
func drainAckRowStore(t *testing.T) (*beads.MemStore, beads.Bead) {
	t.Helper()
	store := beads.NewMemStore()
	stampedMemStore(t, store)
	return store, createDrainAckRow(t, store)
}

func createDrainAckRow(t *testing.T, store beads.Store) beads.Bead {
	t.Helper()
	row, err := store.Create(beads.Bead{
		Title:  "session",
		Type:   sessionpkg.BeadType,
		Labels: []string{sessionpkg.LabelSession},
		Metadata: map[string]string{
			"session_name":   "worker",
			"state":          string(sessionpkg.StateAwake),
			"generation":     "3",
			"instance_token": "tok-a",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return row
}

func preWakeRow(t *testing.T, store beads.Store, id string) {
	t.Helper()
	patch := sessionpkg.PreWakePatch(sessionpkg.PreWakePatchInput{
		Now:           drainAckRowNow,
		InstanceToken: "tok-b",
		Generation:    4,
	})
	if err := store.SetMetadataBatch(id, patch); err != nil {
		t.Fatalf("PreWake: %v", err)
	}
}

// checkAndCommit runs checkDrainAckRow and its commit back to back.
func checkAndCommit(store beads.Store, id string, operator bool, envToken string) error {
	commit, err := checkDrainAckRow(store, id, operator, envToken, drainAckRowNow)
	if err != nil {
		return err
	}
	return commit()
}

func rowAck(t *testing.T, store beads.Store, id string) string {
	t.Helper()
	b := mustGetBead(t, store, id)
	return b.Metadata[sessionpkg.DrainAckIncarnationKey] + "@" + b.Metadata[sessionpkg.DrainAckAtKey]
}

const noRowAck = "@"

// TestDrainAckRowRefusesAfterPreWakeBetweenReadAndCAS pins I-ACK-1: a PreWake
// landing between the CLI's read and its CAS fails the revision check, and the
// re-read refuses instead of acking the next incarnation. Kills: a blind write,
// a retry that skips the token check (self), and a retry that binds to the
// fresh generation (operator).
func TestDrainAckRowRefusesAfterPreWakeBetweenReadAndCAS(t *testing.T) {
	for _, tc := range []struct {
		name     string
		operator bool
		envToken string
		want     string
	}{
		{name: "self", envToken: "tok-a", want: "does not match"},
		{name: "operator", operator: true, want: "restarted while the ack was being written"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem, row := drainAckRowStore(t)
			store := &interleavedStore{Store: mem, id: row.ID}
			store.between = func() { preWakeRow(t, mem, row.ID) }

			err := checkAndCommit(store, row.ID, tc.operator, tc.envToken)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ack = %v, want a refusal containing %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "tok-") {
				t.Fatalf("refusal %q leaks the instance token", err)
			}
			if got := rowAck(t, mem, row.ID); got != noRowAck {
				t.Fatalf("row ack = %q, want none", got)
			}
		})
	}
}

// TestDrainAckRowRefusesUnprovableSelfAck pins the self form's proof: a pane
// with no token, or a superseded one, is refused by the check, before any
// commit exists. Kills: dropping either token case.
func TestDrainAckRowRefusesUnprovableSelfAck(t *testing.T) {
	for _, tc := range []struct {
		name, envToken, want string
	}{
		{name: "no token", envToken: "  ", want: "GC_INSTANCE_TOKEN is not set"},
		{name: "stale token", envToken: "tok-old", want: "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, row := drainAckRowStore(t)
			commit, err := checkDrainAckRow(store, row.ID, false, tc.envToken, drainAckRowNow)
			if err == nil || !strings.Contains(err.Error(), tc.want) || commit != nil {
				t.Fatalf("check = (commit %v, %v), want a refusal containing %q", commit != nil, err, tc.want)
			}
		})
	}
}

// TestDrainAckRowBindsReadIncarnation pins the write: both forms name the
// generation read, the operator form needs no token, and a rekey between the
// read and the CAS (the token moves, the generation does not) does not void
// the ack. Kills: the token check on the operator form, binding to anything
// but the generation, and bounding retries by the token.
func TestDrainAckRowBindsReadIncarnation(t *testing.T) {
	rekey := func(t *testing.T, store beads.Store, id string) {
		if err := store.SetMetadata(id, "instance_token", "tok-rekeyed"); err != nil {
			t.Fatalf("rekey: %v", err)
		}
	}
	for _, tc := range []struct {
		name     string
		operator bool
		envToken string
		between  func(*testing.T, beads.Store, string)
	}{
		{name: "self", envToken: "tok-a"},
		{name: "operator without a token", operator: true},
		{name: "operator from another pane", operator: true, envToken: "tok-caller"},
		{name: "operator across a rekey", operator: true, between: rekey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem, row := drainAckRowStore(t)
			store := &interleavedStore{Store: mem, id: row.ID}
			if tc.between != nil {
				store.between = func() { tc.between(t, mem, row.ID) }
			}
			if err := checkAndCommit(store, row.ID, tc.operator, tc.envToken); err != nil {
				t.Fatalf("ack: %v", err)
			}
			if got := rowAck(t, mem, row.ID); got != "3@2026-10-06T12:00:00Z" {
				t.Errorf("row ack = %q, want the read generation 3 at 2026-10-06T12:00:00Z", got)
			}
		})
	}
}

// TestDrainAckRowPatchRefusesUnbindableRows covers the remaining guards of
// the pure decision. Kills: removing the closed, empty-generation or bound
// generation case.
func TestDrainAckRowPatchRefusesUnbindableRows(t *testing.T) {
	open := beads.Bead{ID: "gc-1", Status: "open", Metadata: map[string]string{"generation": "3", "instance_token": "tok-a"}}
	closed := open
	closed.Status = "closed"
	noGeneration := beads.Bead{ID: "gc-1", Status: "open", Metadata: map[string]string{"instance_token": "tok-a"}}
	for _, tc := range []struct {
		name  string
		row   beads.Bead
		bound string
		want  string
	}{
		{name: "closed", row: closed, want: "is closed"},
		{name: "no generation", row: noGeneration, want: "no generation"},
		{name: "generation moved since first read", row: open, bound: "2", want: "restarted while"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch, err := drainAckRowPatch(tc.row, true, "", tc.bound, drainAckRowNow)
			if err == nil || !strings.Contains(err.Error(), tc.want) || patch != nil {
				t.Fatalf("drainAckRowPatch = (%v, %v), want a refusal containing %q", patch, err, tc.want)
			}
		})
	}
}

// TestDrainAckRowWithoutConditionalWriter pins the capability rule: the
// incarnation is still checked, and a match reports errDrainAckRowUnfenced
// with nothing to commit. Kills: a blind fallback write, and skipping the
// check on such a store.
func TestDrainAckRowWithoutConditionalWriter(t *testing.T) {
	store := beads.NewMemStore()
	row := createDrainAckRow(t, store)
	if _, err := checkDrainAckRow(store, row.ID, false, "tok-old", drainAckRowNow); err == nil || errors.Is(err, errDrainAckRowUnfenced) {
		t.Fatalf("check = %v, want a token refusal on a store without a conditional writer", err)
	}
	commit, err := checkDrainAckRow(store, row.ID, false, "tok-a", drainAckRowNow)
	if !errors.Is(err, errDrainAckRowUnfenced) || commit != nil {
		t.Fatalf("check = (commit %v, %v), want errDrainAckRowUnfenced and no commit", commit != nil, err)
	}
	if got := rowAck(t, store, row.ID); got != noRowAck {
		t.Fatalf("row ack = %q, want none", got)
	}
}

// preE3DoRuntimeDrainAck is doRuntimeDrainAck as it was before E3, frozen as
// the legacy oracle.
func preE3DoRuntimeDrainAck(dops drainOps, cityPath, targetName, sn, sessionID string, jsonOutput bool, stdout, stderr io.Writer) int {
	drainAckReleaseHeldClaims(cityPath, sn, drainAckCaller{}, stderr)
	if err := dops.setDrainAck(sn); err != nil {
		fmt.Fprintf(stderr, "gc runtime drain-ack: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := drainAckPokeController(cityPath, reconcilekey.SessionRef(sessionID, sn)); err != nil {
		fmt.Fprintf(stderr, "gc runtime drain-ack: warning: poke failed: %v\n", err) //nolint:errcheck // best-effort stderr
	}
	if jsonOutput {
		if err := writeCLIJSONLine(stdout, runtimeActionJSON{
			SchemaVersion: "1",
			OK:            true,
			Command:       "runtime drain-ack",
			Action:        "drain-ack",
			Session:       sn,
			Target:        targetName,
			Status:        "acknowledged",
		}); err != nil {
			fmt.Fprintf(stderr, "gc runtime drain-ack: writing JSON: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	fmt.Fprintln(stdout, "Drain acknowledged. Controller poked for immediate stop.") //nolint:errcheck // best-effort stdout
	return 0
}

// drainAckCity is a temp city on a file store with conditional writes
// required, holding the awake session row "worker" (generation 3, token
// tok-a). reconciler is its [daemon] session_reconciler.
// freshDrainAckRow reads row id of drainAckCity's city through a freshly
// opened store handle.
func freshDrainAckRow(t *testing.T, city, id string) beads.Bead {
	t.Helper()
	cfg, err := loadCityConfigWithoutBuiltinPackRefresh(city, io.Discard)
	if err != nil {
		t.Fatalf("load city: %v", err)
	}
	store, err := openCityStoreAtWithConfig(city, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return b
}

func drainAckCity(t *testing.T, reconciler string) (string, beads.Store, string) {
	t.Helper()
	return drainAckCityWith(t, reconciler, "")
}

// drainAckCityWith is drainAckCity with extra [daemon] lines.
func drainAckCityWith(t *testing.T, reconciler, daemonExtra string) (string, beads.Store, string) {
	t.Helper()
	city := t.TempDir()
	// One configured agent, "worker": the lane a released claim routes to.
	toml := "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\nconditional_writes = \"require\"\n\n[[agent]]\nname = \"worker\"\nstart_command = \"true\"\n"
	if reconciler != "" {
		toml += "\n[daemon]\nsession_reconciler = \"" + reconciler + "\"\n" + daemonExtra
	}
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = nil // no GC_SESSION: the config alone decides
	cfg, err := loadCityConfigWithoutBuiltinPackRefresh(city, io.Discard)
	if err != nil {
		t.Fatalf("load city: %v", err)
	}
	store, err := openCityStoreAtWithConfig(city, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	store = cliSessionStore(store, cfg, city)
	return city, store, createDrainAckRow(t, store).ID
}

// drainAckRun is everything a drain-ack does that a caller or legacy can see.
type drainAckRun struct {
	code           int
	stdout, stderr string
	calls          []runtime.Call
	releases       []string
	pokes          int
}

// runDrainAck runs ack with the release and poke seams recorded. Each
// release records its city path and session name, and the row ack visible at
// that moment.
func runDrainAck(t *testing.T, store beads.Store, id string, ack func(drainOps, io.Writer, io.Writer) int) drainAckRun {
	t.Helper()
	originalRelease, originalPoke := drainAckReleaseHeldClaims, drainAckPokeController
	t.Cleanup(func() { drainAckReleaseHeldClaims, drainAckPokeController = originalRelease, originalPoke })
	var run drainAckRun
	drainAckReleaseHeldClaims = func(cityPath, sessionName string, _ drainAckCaller, _ io.Writer) string {
		run.releases = append(run.releases, cityPath+"|"+sessionName+"|"+rowAck(t, store, id))
		return ""
	}
	drainAckPokeController = func(string, reconcilekey.Key) error { run.pokes++; return nil }
	sp := runtime.NewFake()
	var stdout, stderr bytes.Buffer
	run.code = ack(newDrainOps(sp), &stdout, &stderr)
	run.stdout, run.stderr, run.calls = stdout.String(), stderr.String(), sp.Calls
	return run
}

// TestRuntimeDrainAckModeSwitch drives the real entry point (runtimeDrainAck:
// mode, checkDrainAckRowAt's open and check, the claim pass, the row CAS, the
// env ack) over temp cities. A legacy city, including one naming v2 that this
// build will not latch, is the frozen pre-E3 drain-ack followed by the read-back
// of GC_DRAIN_ACK in every case and writes no row. A v2 city runs its claim
// pass before the row ack lands and is otherwise the oracle (whose pass ran on
// the unacked row, with the city path and the session name, never the display
// alias), or refuses with nothing written. Kills: strict-always and
// legacy-always mode mutants, a legacy row write, a row ack before the claim
// pass, a pass over the wrong city or name, and a refused v2 ack that runs the
// claim pass, sets env keys or pokes.
func TestRuntimeDrainAckModeSwitch(t *testing.T) {
	type ackCase struct {
		name        string
		sessionName string
		display     string // "" = sessionName
		operator    bool
		envToken    string
		v2Refusal   string // "" = the v2 ack lands
	}
	cases := []ackCase{
		{name: "self, token matches", sessionName: "worker", envToken: "tok-a"},
		{name: "self, display alias", sessionName: "worker", display: "worker-alias", envToken: "tok-a"},
		{name: "self, no token", sessionName: "worker", v2Refusal: "GC_INSTANCE_TOKEN is not set"},
		{name: "self, stale token", sessionName: "worker", envToken: "tok-old", v2Refusal: "does not match"},
		{name: "operator", sessionName: "worker", operator: true},
		{name: "target without a row", sessionName: "ghost", operator: true, v2Refusal: `resolving session "ghost"`},
	}
	for _, city := range []struct {
		name       string
		reconciler string
		extra      string
		strict     bool
	}{
		{name: "legacy default"},
		{name: "v2 refused by the latch", reconciler: "v2", extra: "\n[chat_sessions]\nidle_timeout = \"30m\"\n"},
		{name: "v2", reconciler: "v2", strict: true},
	} {
		for _, tc := range cases {
			t.Run(city.name+"/"+tc.name, func(t *testing.T) {
				cityPath, store, id := drainAckCityWith(t, city.reconciler, city.extra)
				display := tc.display
				if display == "" {
					display = tc.sessionName
				}
				target := sessionRuntimeTarget{cityPath: cityPath, display: display, sessionName: tc.sessionName}
				oracle := runDrainAck(t, store, id, func(dops drainOps, stdout, stderr io.Writer) int {
					return preE3DoRuntimeDrainAck(dops, cityPath, tc.sessionName, tc.sessionName, "", false, stdout, stderr)
				})
				got := runDrainAck(t, store, id, func(dops drainOps, stdout, stderr io.Writer) int {
					return runtimeDrainAck(dops, target, tc.operator, tc.envToken, false, stdout, stderr)
				})
				ack := rowAck(t, store, id)

				switch {
				case !city.strict:
					want := oracle
					want.calls = append(slices.Clone(oracle.calls), runtime.Call{Method: "GetMeta", Name: tc.sessionName, Key: "GC_DRAIN_ACK"})
					if !reflect.DeepEqual(got, want) || ack != noRowAck {
						t.Fatalf("legacy drain-ack diverged from pre-E3 plus its read-back or wrote the row (%q):\n got %+v\nwant %+v", ack, got, want)
					}
				case tc.v2Refusal != "":
					if got.code != drainAckRefused || len(got.releases)+len(got.calls)+got.pokes != 0 || ack != noRowAck ||
						!strings.Contains(got.stderr, "refused, nothing acknowledged: ") || !strings.Contains(got.stderr, tc.v2Refusal) {
						t.Fatalf("v2 refusal wrote or misreported (row %q): %+v", ack, got)
					}
				default:
					if !strings.HasPrefix(ack, "3@") {
						t.Fatalf("v2 row ack = %q, want generation 3", ack)
					}
					if !reflect.DeepEqual(got, oracle) {
						t.Fatalf("v2 drain-ack after the row ack diverged from pre-E3:\n got %+v\nwant %+v", got, oracle)
					}
				}
			})
		}
	}
}

// preWakeInCASStore lands a PreWake inside the first UpdateIfMatch, after the
// commit read the row, so the conditional write meets a moved revision and
// the retry re-reads a new generation.
type preWakeInCASStore struct {
	*beads.MemStore
	t    *testing.T
	once sync.Once
}

func (s *preWakeInCASStore) UpdateIfMatch(id string, rev int64, opts beads.UpdateOpts) error {
	s.once.Do(func() { preWakeRow(s.t, s.MemStore, id) })
	return s.MemStore.UpdateIfMatch(id, rev, opts)
}

// contendedStore moves the row's revision after every read, so every CAS
// loses.
type contendedStore struct {
	beads.Store
	reads int
}

func (s *contendedStore) Get(id string) (beads.Bead, error) {
	b, err := s.Store.Get(id)
	s.reads++
	if err == nil {
		err = s.SetMetadata(id, "synced_at", fmt.Sprint(s.reads))
	}
	return b, err
}

func (s *contendedStore) ConditionalWritesResolveTarget() beads.Store { return s.Store }

// TestRuntimeDrainAckV2StoreOutcomes runs the v2 flow against a PreWake
// landing inside UpdateIfMatch and a CAS that loses every attempt (both pass
// the check, so the claim pass has run; both then refuse with no row ack, env
// key or poke, and say the claims are held, not released), and against a
// store with no conditional writer (a warning, then the pre-E3 ack). Kills:
// retries that reuse the first decision instead of re-deciding on the fresh
// row, ignoring a failed commit, and refusing on a writer-less store.
func TestRuntimeDrainAckV2StoreOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func(*testing.T) (beads.Store, *beads.MemStore, string)
		want  string
		acked bool
	}{
		{name: "PreWake inside UpdateIfMatch", want: "held claims stay assigned, marked for the stop; row ack not written, nothing acknowledged (safe to re-run): GC_INSTANCE_TOKEN does not match", store: func(t *testing.T) (beads.Store, *beads.MemStore, string) {
			mem, row := drainAckRowStore(t)
			return &preWakeInCASStore{MemStore: mem, t: t}, mem, row.ID
		}},
		{name: "persistent contention", want: "held claims stay assigned, marked for the stop; row ack not written, nothing acknowledged (safe to re-run): conditional write kept losing", store: func(t *testing.T) (beads.Store, *beads.MemStore, string) {
			mem, row := drainAckRowStore(t)
			return &contendedStore{Store: mem}, mem, row.ID
		}},
		{name: "no conditional writer", want: "warning: the session store has no conditional writer", acked: true, store: func(t *testing.T) (beads.Store, *beads.MemStore, string) {
			mem := beads.NewMemStore()
			return mem, mem, createDrainAckRow(t, mem).ID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, _, _ := drainAckCity(t, "v2")
			store, mem, id := tc.store(t)
			original := drainAckOpenSessionRow
			t.Cleanup(func() { drainAckOpenSessionRow = original })
			drainAckOpenSessionRow = func(string, *config.City, string, string) (beads.Store, string, error) { return store, id, nil }

			target := sessionRuntimeTarget{cityPath: cityPath, display: "worker-alias", sessionName: "worker"}
			got := runDrainAck(t, mem, id, func(dops drainOps, stdout, stderr io.Writer) int {
				return runtimeDrainAck(dops, target, false, "tok-a", false, stdout, stderr)
			})
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("stderr = %q, want %q", got.stderr, tc.want)
			}
			switch {
			case tc.acked:
				if got.code != 0 || !reflect.DeepEqual(got.releases, []string{cityPath + "|worker|" + noRowAck}) || len(got.calls) == 0 || got.pokes != 1 {
					t.Fatalf("writer-less v2 ack = %+v, want the pre-E3 ack", got)
				}
			case got.code != drainAckRefused || !reflect.DeepEqual(got.releases, []string{cityPath + "|worker|" + noRowAck}) || len(got.calls)+got.pokes != 0:
				t.Fatalf("commit refusal = %+v, want drainAckRefused after one claim pass, with no env write or poke", got)
			}
			if ack := rowAck(t, mem, id); ack != noRowAck {
				t.Fatalf("row ack = %q, want none", ack)
			}
		})
	}
}

// orderSpyStore logs every conditional write of the row ack to a shared
// effect log.
type orderSpyStore struct {
	*beads.MemStore
	log *[]string
}

func (s *orderSpyStore) UpdateIfMatch(id string, rev int64, opts beads.UpdateOpts) error {
	*s.log = append(*s.log, "cas")
	return s.MemStore.UpdateIfMatch(id, rev, opts)
}

// orderSpyDrainOps logs the env ack to the same effect log.
type orderSpyDrainOps struct {
	drainOps
	log *[]string
}

func (d orderSpyDrainOps) setDrainAck(sn string) error {
	*d.log = append(*d.log, "env")
	return d.drainOps.setDrainAck(sn)
}

// TestRuntimeDrainAckV2EffectOrder pins CONTRACT v5.7 D5's order with one
// effect log across the claim-pass seam, the row store, the env ack and the
// poke: check (no writes) → claim pass → row CAS → env ack → poke. A refused
// check logs nothing, and a claim pass that refuses (the seat holds started
// work, PHASE1-2 §6.5) stops the ack there: no row CAS, no env ack, no poke.
// (A CAS that loses after the pass is TestRuntimeDrainAckV2StoreOutcomes.)
// Kills: E3 as merged (row CAS before the claim pass), a pass before the
// check, and an ack past a refusal.
func TestRuntimeDrainAckV2EffectOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		envToken string
		refusal  string
		wantCode int
		want     []string
	}{
		{name: "match", envToken: "tok-a", want: []string{"claims worker", "cas", "env", "poke"}},
		{name: "refused check", envToken: "tok-old", wantCode: drainAckRefused, want: nil},
		{name: "claim pass refuses", envToken: "tok-a", refusal: "this session holds g-1", wantCode: drainAckRefused, want: []string{"claims worker"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, _, _ := drainAckCity(t, "v2")
			mem, row := drainAckRowStore(t)
			var log []string
			store := &orderSpyStore{MemStore: mem, log: &log}
			originalOpen, originalRelease, originalPoke := drainAckOpenSessionRow, drainAckReleaseHeldClaims, drainAckPokeController
			t.Cleanup(func() {
				drainAckOpenSessionRow, drainAckReleaseHeldClaims, drainAckPokeController = originalOpen, originalRelease, originalPoke
			})
			drainAckOpenSessionRow = func(string, *config.City, string, string) (beads.Store, string, error) { return store, row.ID, nil }
			drainAckReleaseHeldClaims = func(_, sessionName string, _ drainAckCaller, _ io.Writer) string {
				log = append(log, "claims "+sessionName)
				return tc.refusal
			}
			drainAckPokeController = func(string, reconcilekey.Key) error { log = append(log, "poke"); return nil }

			dops := orderSpyDrainOps{drainOps: newDrainOps(runtime.NewFake()), log: &log}
			target := sessionRuntimeTarget{cityPath: cityPath, display: "worker-alias", sessionName: "worker"}
			var stdout, stderr bytes.Buffer
			code := runtimeDrainAck(dops, target, false, tc.envToken, false, &stdout, &stderr)
			if code != tc.wantCode || !reflect.DeepEqual(log, tc.want) {
				t.Fatalf("drain-ack = %d with effects %q, want %d with %q; stderr=%s", code, log, tc.wantCode, tc.want, stderr.String())
			}
			if got := rowAck(t, mem, row.ID); strings.HasPrefix(got, "3@") != (tc.wantCode == 0) || (tc.wantCode != 0 && got != noRowAck) {
				t.Fatalf("row ack = %q, want generation 3 only on success", got)
			}
		})
	}
}

// casReadSpyStore calls atCAS on the row read that the CAS loop takes just
// before its UpdateIfMatch (the second read of the row: the first is the
// check). The conditional writer resolves through to the wrapped store.
type casReadSpyStore struct {
	beads.Store
	id    string
	reads int
	atCAS func()
}

func (s *casReadSpyStore) Get(id string) (beads.Bead, error) {
	if id == s.id {
		if s.reads++; s.reads == 2 {
			s.atCAS()
		}
	}
	return s.Store.Get(id)
}

func (s *casReadSpyStore) ConditionalWritesResolveTarget() beads.Store { return s.Store }

// TestRuntimeDrainAckV2HoldsItsClaimThroughTheRowCAS runs the real claim pass
// over drainAckCity's file store. By the time the row CAS runs, an
// in_progress bead assigned to the row is marked gc.release_on_stop, and it is
// still in progress and assigned to the row, there and once the ack has
// landed, with no move written on it: the seat's runtime still runs, and the
// stop effect's confirmed stop is what gives the claim back
// (TestSimAckedSeatKeepsItsClaimUntilItsStopIsConfirmed). Kills: a v2 ack
// that releases its claim under a running seat, E3 as merged (the claim is
// unmarked at the CAS), and a claim pass given the wrong city path or the
// display alias.
func TestRuntimeDrainAckV2HoldsItsClaimThroughTheRowCAS(t *testing.T) {
	cityPath, store, id := drainAckCity(t, "v2")
	held := mustCreateDrainAckBead(t, store, beads.Bead{Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"}, Title: "claimed, never executed", Type: "task"}, "in_progress", id)
	// The claim as a fresh handle reads it: its status, its assignee, the
	// session it is held for, and the session a release moved it from.
	claim := func() string {
		got := freshDrainAckRow(t, cityPath, held.ID)
		return strings.Join([]string{got.Status, got.Assignee, got.Metadata[beadmeta.ReleaseOnStopMetadataKey], got.Metadata[beadmeta.ReleasedFromMetadataKey]}, "|")
	}
	heldForTheStop := "in_progress|" + id + "|" + id + "|"

	var atCAS []string
	original, originalPoke := drainAckOpenSessionRow, drainAckPokeController
	t.Cleanup(func() { drainAckOpenSessionRow, drainAckPokeController = original, originalPoke })
	drainAckOpenSessionRow = func(cityPath string, cfg *config.City, sessionName, sessionID string) (beads.Store, string, error) {
		rowStore, rowID, err := original(cityPath, cfg, sessionName, sessionID)
		return &casReadSpyStore{Store: rowStore, id: rowID, atCAS: func() { atCAS = append(atCAS, claim()) }}, rowID, err
	}
	drainAckPokeController = func(string, reconcilekey.Key) error { return nil }

	target := sessionRuntimeTarget{cityPath: cityPath, display: "worker-alias", sessionName: "worker"}
	var stdout, stderr bytes.Buffer
	if code := runtimeDrainAck(newDrainOps(runtime.NewFake()), target, false, "tok-a", false, &stdout, &stderr); code != 0 {
		t.Fatalf("drain-ack = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !reflect.DeepEqual(atCAS, []string{heldForTheStop}) {
		t.Fatalf("held bead at the row CAS = %q, want %q (in progress, assigned to the seat and marked for its stop); stderr=%s", atCAS, heldForTheStop, stderr.String())
	}
	if ack := rowAck(t, store, id); !strings.HasPrefix(ack, "3@") {
		t.Fatalf("row ack = %q, want generation 3", ack)
	}
	if got := claim(); got != heldForTheStop {
		t.Fatalf("held bead after the ack = %q, want %q: the ack released a claim whose seat still runs; stderr=%s", got, heldForTheStop, stderr.String())
	}
}

// TestRuntimeDrainAckV2AsksForTheHold: the v2 command runs its claim pass
// with holdForStop set, as the legacy one does
// (TestLegacyDrainAckCommandAsksForTheHold), whoever the caller is, and a pass
// that refuses stops the ack with no row ack written. Kills: a v2 ack whose
// pass releases at the ack.
func TestRuntimeDrainAckV2AsksForTheHold(t *testing.T) {
	for _, operator := range []bool{false, true} {
		t.Run(map[bool]string{false: "self", true: "operator"}[operator], func(t *testing.T) {
			cityPath, store, id := drainAckCity(t, "v2")
			var seen []drainAckCaller
			original := drainAckReleaseHeldClaims
			t.Cleanup(func() { drainAckReleaseHeldClaims = original })
			drainAckReleaseHeldClaims = func(_, _ string, caller drainAckCaller, _ io.Writer) string {
				seen = append(seen, caller)
				return "refused, so the test needs no runtime"
			}

			target := sessionRuntimeTarget{cityPath: cityPath, display: "worker", sessionName: "worker"}
			var stdout, stderr bytes.Buffer
			if code := runtimeDrainAck(newDrainOps(runtime.NewFake()), target, operator, "tok-a", false, &stdout, &stderr); code != drainAckRefused {
				t.Fatalf("drain-ack = %d, want the stubbed refusal %d; stderr=%s", code, drainAckRefused, stderr.String())
			}
			if len(seen) != 1 || !seen[0].holdForStop || seen[0].operator != operator {
				t.Fatalf("the claim pass ran as %+v, want one pass that holds for the stop", seen)
			}
			if ack := rowAck(t, store, id); ack != noRowAck {
				t.Fatalf("row ack = %q after a refused claim pass, want none", ack)
			}
		})
	}
}

// TestRuntimeDrainAckReleasesARoutelessClaimInBothModes (mc-sca8r, J29 Z):
// the agent's drain-ack, in a legacy city and in a v2 city, gives back an
// unexecuted claim with no route into the seat's own lane (run_target = its
// template) and a routed one as it is; only a claim routed to a lane nothing
// serves stays assigned. In both cities the ack holds them on the seat, marked
// gc.release_on_stop, while the seat's runtime still runs, and the release at
// the confirmed stop gives them back the same way: the legacy finalize's
// (releaseHeldForStop) and the v2 stop effect's (releaseHeldClaims). Kills:
// drain-ack without the seat's route (the routeless claim kept, the seat
// asleep holding it), an ack that releases under a running seat in either
// city, and a release at the stop that drops the seat's route.
func TestRuntimeDrainAckReleasesARoutelessClaimInBothModes(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "v2"}[v2], func(t *testing.T) {
			reconciler := ""
			if v2 {
				reconciler = "v2"
			}
			cityPath, store, id := drainAckCity(t, reconciler)
			if err := store.SetMetadata(id, "template", "worker"); err != nil {
				t.Fatal(err)
			}
			claim := func(title string, meta map[string]string) beads.Bead {
				return mustCreateDrainAckBead(t, store, beads.Bead{Title: title, Type: "task", Metadata: meta}, "in_progress", id)
			}
			plain := claim("plain, never executed", nil)
			routed := claim("routed, never executed", map[string]string{beadmeta.RoutedToMetadataKey: "worker"})
			ghost := claim("routed to no configured agent", map[string]string{beadmeta.RoutedToMetadataKey: "ghost"})
			original := drainAckPokeController
			t.Cleanup(func() { drainAckPokeController = original })
			drainAckPokeController = func(string, reconcilekey.Key) error { return nil }

			target := sessionRuntimeTarget{cityPath: cityPath, display: "worker", sessionName: "worker"}
			var stdout, stderr bytes.Buffer
			if code := runtimeDrainAck(newDrainOps(runtime.NewFake()), target, false, "tok-a", false, &stdout, &stderr); code != 0 {
				t.Fatalf("drain-ack = %d, want 0; stderr=%s", code, stderr.String())
			}
			// A fresh handle: the file store opened above may not see the
			// CLI's writes.
			cfg, err := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			fresh, err := openCityStoreAtWithConfig(cityPath, cfg)
			if err != nil {
				t.Fatal(err)
			}
			// The ack released nothing: the two claims it gives up are still
			// the seat's, marked for its stop, and the claim no lane serves
			// carries no mark.
			for _, c := range []struct {
				bead beads.Bead
				mark string
			}{{plain, id}, {routed, id}, {ghost, ""}} {
				got := mustGetBead(t, fresh, c.bead.ID)
				if got.Status != "in_progress" || got.Assignee != id || got.Metadata[beadmeta.ReleaseOnStopMetadataKey] != c.mark || got.Metadata[beadmeta.RunTargetMetadataKey] != "" {
					t.Errorf("%s after the ack: status=%q assignee=%q %s=%q run_target=%q, want in_progress, %q, mark %q and no route yet; stderr=%s", c.bead.Title,
						got.Status, got.Assignee, beadmeta.ReleaseOnStopMetadataKey, got.Metadata[beadmeta.ReleaseOnStopMetadataKey], got.Metadata[beadmeta.RunTargetMetadataKey], id, c.mark, stderr.String())
				}
			}
			// The seat's runtime is stopped: the release its reconciler makes
			// at the confirmed stop.
			info, err := sessionFrontDoor(cliSessionStore(fresh, cfg, cityPath)).Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if v2 {
				releaseHeldClaims(&closeReleases{legs: testWorkLegs(cityPath, cfg, fresh, nil), cfg: cfg, stderr: &stderr}, info, drainAckRowNow)
			} else {
				releaseHeldForStop(testSeatWork(cityPath, cfg, fresh, nil), info, drainAckRowNow, &stderr)
			}
			for _, c := range []struct {
				bead                              beads.Bead
				status, assignee, runTarget, from string
			}{
				{plain, "open", "", "worker", id},
				{routed, "open", "", "", id},
				{ghost, "in_progress", id, "", ""},
			} {
				got := mustGetBead(t, fresh, c.bead.ID)
				if got.Status != c.status || got.Assignee != c.assignee || got.Metadata[beadmeta.RunTargetMetadataKey] != c.runTarget || got.Metadata[beadmeta.ReleasedFromMetadataKey] != c.from {
					t.Errorf("%s: status=%q assignee=%q run_target=%q %s=%q, want %q %q %q %q; stderr=%s", c.bead.Title,
						got.Status, got.Assignee, got.Metadata[beadmeta.RunTargetMetadataKey], beadmeta.ReleasedFromMetadataKey, got.Metadata[beadmeta.ReleasedFromMetadataKey], c.status, c.assignee, c.runTarget, c.from, stderr.String())
				}
			}
		})
	}
}

// TestRuntimeUndrainModeSwitch drives runtimeUndrain over temp cities: a
// legacy city is doRuntimeUndrain's output and also clears the row ack (a
// v2 run's leftover, PAR-FLOORACK round 3); a v2 city clears it too. Kills: mode mutants on undrain, and a v2 undrain
// that leaves the row ack behind.
func TestRuntimeUndrainModeSwitch(t *testing.T) {
	for _, city := range []struct {
		name       string
		reconciler string
		wantAck    bool
	}{
		{name: "legacy"},
		{name: "v2", reconciler: "v2"},
	} {
		t.Run(city.name, func(t *testing.T) {
			cityPath, store, id := drainAckCity(t, city.reconciler)
			if err := store.SetMetadataBatch(id, map[string]string{sessionpkg.DrainAckIncarnationKey: "3", sessionpkg.DrainAckAtKey: "2026-10-06T12:00:00Z"}); err != nil {
				t.Fatalf("seed ack: %v", err)
			}
			undrain := func(run func(drainOps, runtime.Provider, events.Recorder, io.Writer, io.Writer) int) (int, string, string, []events.Event) {
				dops := newFakeDrainOps()
				dops.draining["worker"] = true
				sp := runtime.NewFake()
				if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "echo"}); err != nil {
					t.Fatal(err)
				}
				rec := events.NewFake()
				var stdout, stderr bytes.Buffer
				code := run(dops, sp, rec, &stdout, &stderr)
				if dops.draining["worker"] {
					t.Error("env drain flag still set")
				}
				return code, stdout.String(), stderr.String(), rec.Events
			}
			wantCode, wantOut, wantErr, wantEvents := undrain(func(d drainOps, sp runtime.Provider, rec events.Recorder, o, e io.Writer) int {
				return doRuntimeUndrain(d, sp, rec, "worker", "worker", false, o, e)
			})
			code, out, errOut, evs := undrain(func(d drainOps, sp runtime.Provider, rec events.Recorder, o, e io.Writer) int {
				return runtimeUndrain(d, sp, rec, sessionRuntimeTarget{cityPath: cityPath, display: "worker", sessionName: "worker"}, false, o, e)
			})
			if code != wantCode || out != wantOut || errOut != wantErr || len(evs) != len(wantEvents) {
				t.Errorf("undrain = (%d, %q, %q, %d events), want doRuntimeUndrain's (%d, %q, %q, %d)", code, out, errOut, len(evs), wantCode, wantOut, wantErr, len(wantEvents))
			}
			if got := freshDrainAckRow(t, cityPath, id).Metadata[sessionpkg.DrainAckIncarnationKey] != ""; got != city.wantAck {
				t.Errorf("row ack present = %v, want %v", got, city.wantAck)
			}
		})
	}
}

// TestRuntimeDrainModeSwitch drives runtimeDrain over temp cities: a legacy
// city is doRuntimeDrain and writes no row key; a v2 city also writes the
// operator's drain mark on the row (CONTRACT v5.9p), which a v2 undrain
// clears. Kills: a v2 drain that leaves the row bare (A11 would
// cancel the agent's ack on a floor seat), a legacy drain that writes it,
// and an undrain that leaves it.
func TestRuntimeDrainModeSwitch(t *testing.T) {
	for _, city := range []struct {
		name       string
		reconciler string
		want       string
	}{
		{name: "legacy"},
		{name: "v2", reconciler: "v2", want: "3"},
	} {
		t.Run(city.name, func(t *testing.T) {
			cityPath, store, id := drainAckCity(t, city.reconciler)
			sp := runtime.NewFake()
			if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "echo"}); err != nil {
				t.Fatal(err)
			}
			dops := newFakeDrainOps()
			target := sessionRuntimeTarget{cityPath: cityPath, display: "worker", sessionName: "worker"}
			var stdout, stderr bytes.Buffer
			if code := runtimeDrain(dops, sp, events.NewFake(), target, false, &stdout, &stderr); code != 0 || !dops.draining["worker"] {
				t.Fatalf("drain = %d (draining %v), want 0 with the env flag; stderr=%s", code, dops.draining["worker"], stderr.String())
			}
			_ = store // the long-lived handle can miss the CLI's write (FileStore skips a reload on an unchanged size and mtime)
			b := freshDrainAckRow(t, cityPath, id)
			if got := b.Metadata[sessionpkg.OperatorDrainKey]; got != city.want || b.Metadata[sessionpkg.DrainIntentReasonKey] != "" {
				t.Fatalf("row mark = %q (request %q), want %q and no request", got, b.Metadata[sessionpkg.DrainIntentReasonKey], city.want)
			}
			if code := runtimeUndrain(dops, sp, events.NewFake(), target, false, &stdout, &stderr); code != 0 {
				t.Fatalf("undrain = %d; stderr=%s", code, stderr.String())
			}
			if b := freshDrainAckRow(t, cityPath, id); b.Metadata[sessionpkg.OperatorDrainKey] != "" {
				t.Fatalf("after undrain: row mark %q, want none", b.Metadata[sessionpkg.OperatorDrainKey])
			}
		})
	}
}

// TestUndrainRuntimeRowClearFailure pins a failed v2 row clear: the env clear
// and its event stand, and undrain exits 1. Kills: ignoring the failure, and
// a row clear that gates the legacy clear.
func TestUndrainRuntimeRowClearFailure(t *testing.T) {
	dops := newFakeDrainOps()
	dops.draining["worker"] = true
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "echo"}); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	code := undrainRuntime(dops, func() error { return errors.New("store down") }, sp, rec, "worker", "worker", false, &stdout, &stderr)
	if code != 1 || dops.draining["worker"] || len(rec.Events) != 1 || !strings.Contains(stderr.String(), "clearing the row drain-ack: store down") {
		t.Fatalf("undrain = %d (draining %v, events %v, stderr %q), want 1 after the env clear", code, dops.draining["worker"], rec.Events, stderr.String())
	}
}

// TestDrainAckStrictConfig pins mode detection: only a config the controller
// would latch as v2 is strict, from config alone since C9. Kills: treating
// the default, an alias or an unknown value as v2, a v2 the latch refuses
// (a deferred feature) as v2, and an admissible v2 as legacy.
func TestDrainAckStrictConfig(t *testing.T) {
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = nil
	for _, tc := range []struct {
		value   string
		refused bool // a feature v2 defers
		want    bool
	}{
		{value: ""},
		{value: "legacy"},
		{value: "auto"},
		{value: "bogus"},
		{value: "v2", refused: true},
		{value: "v2", want: true},
	} {
		cfg := &config.City{}
		cfg.Daemon.SessionReconciler = tc.value
		if tc.refused {
			cfg.ChatSessions.IdleTimeout = "30m"
		}
		if got := drainAckStrictConfig(cfg, ""); got != tc.want {
			t.Errorf("drainAckStrictConfig(%q, refused %v) = %v, want %v", tc.value, tc.refused, got, tc.want)
		}
	}
	// An unset key that resolves to v2 (mc-dpo2b) is as strict as "v2".
	if cfg := v2DefaultCity(nil); !drainAckStrictConfig(cfg, "") {
		t.Error("drainAckStrictConfig(unset, resolving to v2) = false, want true")
	}
	if _, strict := drainAckCityMode(t.TempDir()); strict {
		t.Error("a directory without city.toml is strict")
	}
}

// TestDrainAckStrictConfigReadsTheProcessEnv pins that drain-ack resolves
// the mode under reconcilerModeLookupEnv, as gc start latches it: a
// GC_BEADS_CONDITIONAL_WRITES=off in the caller's environment turns a
// default-v2 city legacy. Kills: resolving with a nil env.
func TestDrainAckStrictConfigReadsTheProcessEnv(t *testing.T) {
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = envOf(nil)
	if !drainAckStrictConfig(v2DefaultCity(nil), "") {
		t.Fatal("drainAckStrictConfig(default-v2 city, empty env) = false, want true")
	}
	reconcilerModeLookupEnv = envOf(map[string]string{"GC_BEADS_CONDITIONAL_WRITES": "off"})
	if drainAckStrictConfig(v2DefaultCity(nil), "") {
		t.Error("drainAckStrictConfig(default-v2 city, GC_BEADS_CONDITIONAL_WRITES=off) = true, want the legacy fallback")
	}
}

// TestDrainAckStrictFollowsTheRunningController pins that the drain and hook
// commands take the mode the running controller latched, which a config
// edit cannot change until it restarts, and fall back to the config only
// when no controller answers. Kills: re-resolving the on-disk config while a
// controller runs, and an identify reply that misreports the latch.
func TestDrainAckStrictFollowsTheRunningController(t *testing.T) {
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = envOf(nil)
	legacyCfg := &config.City{Daemon: config.DaemonConfig{SessionReconciler: config.SessionReconcilerLegacy}}
	v2Cfg := v2DefaultCity(nil)

	for _, tc := range []struct {
		name string
		wake *controllerWake
		cfg  *config.City
		want bool
	}{
		{name: "no controller: legacy config", cfg: legacyCfg, want: false},
		{name: "no controller: default-v2 config", cfg: v2Cfg, want: true},
		{name: "v2 controller over a legacy config", wake: &controllerWake{planner: &planner{}}, cfg: legacyCfg, want: true},
		{name: "legacy controller over a default-v2 config", wake: newLegacyWake(nil, nil), cfg: v2Cfg, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			if tc.wake != nil {
				_, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				lis, err := startControllerSocket(cityPath, controllerHostingStandalone, cancel, nil, &atomic.Bool{}, nil, nil, tc.wake)
				if err != nil {
					t.Fatalf("startControllerSocket: %v", err)
				}
				t.Cleanup(func() {
					lis.Close()                               //nolint:errcheck
					os.Remove(controllerSocketPath(cityPath)) //nolint:errcheck
				})
				mode, ok := controllerLatchedReconcilerMode(cityPath, tc.cfg)
				if !ok || (mode == reconcilerV2) != tc.want {
					t.Fatalf("controllerLatchedReconcilerMode = %v, %v; want the controller's latch", mode, ok)
				}
			} else if _, ok := controllerLatchedReconcilerMode(cityPath, tc.cfg); ok {
				t.Fatal("controllerLatchedReconcilerMode answered with no controller")
			}
			if got := cityRunsV2(cityPath, tc.cfg); got != tc.want {
				t.Errorf("cityRunsV2 = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestHookDrainAckToleranceCallSites pins which hook drains tolerate a v2
// refusal: stale-session, missing-registration and drain-pending complete the
// drain without drain_acknowledged and exit 0; the suspension and no-work
// drains still fail, and no drain tolerates another failure. The drain-pending
// hint names --operator only under v2. Kills: an untolerant call site, a
// tolerant suspension or no-work site, a tolerated refusal reported as
// acknowledged, the tolerant wrapper swallowing every failure, and the
// --operator hint leaking into legacy.
func TestHookDrainAckToleranceCallSites(t *testing.T) {
	if drainAckRefused == 0 || drainAckRefused == 1 {
		t.Fatalf("drainAckRefused = %d must differ from success (0) and failure (1), or the hook tolerates failures", drainAckRefused)
	}
	refused := func(io.Writer) error { return errDrainAckRefused }
	failed := func(io.Writer) error { return errors.New("tmux borked") }
	type drainFn func(ack hookDrainAckFunc, stdout, stderr io.Writer) int
	stale := func(ack hookDrainAckFunc, stdout, stderr io.Writer) int {
		return writeHookClaimStaleSessionDrain(hookCommandOptions{DrainAck: true, JSON: true, DrainAckFn: ack}, stdout, stderr)
	}
	missing := func(ack hookDrainAckFunc, stdout, stderr io.Writer) int {
		return writeHookClaimMissingSessionRegistrationDrain(hookCommandOptions{DrainAck: true, JSON: true, DrainAckFn: ack}, stdout, stderr)
	}
	pending := func(strict bool) drainFn {
		return func(ack hookDrainAckFunc, stdout, stderr io.Writer) int {
			return writeHookClaimDrainPending(hookClaimLabel, "gc-7", hookClaimOptions{DrainAck: true, JSON: true, StrictDrainAck: func() bool { return strict }}, hookClaimOps{DrainAck: ack}, "", stdout, stderr)
		}
	}
	// claimsErrored reaches the same writeHookClaimDrain call as an idle store
	// without the post-drain divergence read.
	noWork := func(ack hookDrainAckFunc, stdout, stderr io.Writer) int {
		return writeHookClaimNoWork(hookClaimOptions{DrainAck: true, JSON: true}, hookClaimOps{DrainAck: ack}, true, "", stdout, stderr)
	}
	suspended := func(ack hookDrainAckFunc, stdout, stderr io.Writer) int {
		return writeHookClaimSuspensionDrain(hookClaimReasonRigSuspended, hookCommandOptions{DrainAck: true, JSON: true, DrainAckFn: ack}, stdout, stderr)
	}
	for _, tc := range []struct {
		name     string
		drain    drainFn
		ack      hookDrainAckFunc
		wantCode int
	}{
		{name: "stale session, refused", drain: stale, ack: refused},
		{name: "missing registration, refused", drain: missing, ack: refused},
		{name: "drain pending (v2), refused", drain: pending(true), ack: refused},
		{name: "suspension, refused", drain: suspended, ack: refused, wantCode: 1},
		{name: "no work, refused", drain: noWork, ack: refused, wantCode: 1},
		{name: "stale session, failed", drain: stale, ack: failed, wantCode: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := tc.drain(tc.ack, &stdout, &stderr); code != tc.wantCode {
				t.Fatalf("code = %d, want %d; stderr=%s", code, tc.wantCode, stderr.String())
			}
			var result hookClaimJSONResult
			if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
				t.Fatalf("stdout is not a JSON drain record: %v\n%s", err, stdout.String())
			}
			if result.Action != "drain" || result.DrainAcknowledged {
				t.Errorf("record = %+v, want action=drain without drain_acknowledged", result)
			}
			if tolerated := strings.Contains(stderr.String(), "drain-ack refused for this seat"); tolerated != (tc.wantCode == 0) {
				t.Errorf("stderr = %q, want the tolerated refusal logged %v", stderr.String(), tc.wantCode == 0)
			}
		})
	}

	for strict, want := range map[bool]string{
		false: "gc hook --claim: drain pending for this session; run: gc runtime drain-ack gc-7 — then exit\n",
		true:  "gc hook --claim: drain pending for this session; run: gc runtime drain-ack gc-7 — then exit (an operator acking it from outside the session adds --operator)\n",
	} {
		var stdout, stderr bytes.Buffer
		pending(strict)(func(io.Writer) error { return nil }, &stdout, &stderr)
		if got := stderr.String(); got != want {
			t.Errorf("hint (strict %v) = %q, want %q", strict, got, want)
		}
	}
}

// TestCmdRuntimeDrainAckOperatorNeedsTarget pins the explicit operator form:
// --operator without a target is refused before anything is resolved. Kills:
// dropping the guard, which would ack the caller's own session unchecked.
func TestCmdRuntimeDrainAckOperatorNeedsTarget(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cmdRuntimeDrainAck(nil, false, true, &stdout, &stderr); code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if got, want := stderr.String(), "gc runtime drain-ack: --operator requires a session alias or ID\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

// TestDrainAckRowKeysAreInertToLegacy pins rollback safety. Legacy's lifecycle
// projection is identical with and without the row-ack keys, and a legacy
// PreWake, which never clears them, leaves an ack that no longer names the
// row's incarnation. Kills: a key legacy reads, and binding the ack to a
// field PreWake does not move.
func TestDrainAckRowKeysAreInertToLegacy(t *testing.T) {
	store, row := drainAckRowStore(t)
	before := mustGetBead(t, store, row.ID)
	if err := checkAndCommit(store, row.ID, false, "tok-a"); err != nil {
		t.Fatalf("ack: %v", err)
	}
	after := mustGetBead(t, store, row.ID)

	project := func(b beads.Bead) sessionpkg.LifecycleView {
		input := sessionpkg.LifecycleInputFromMetadata(b.Status, b.Metadata)
		input.Now = drainAckRowNow
		return sessionpkg.ProjectLifecycle(input)
	}
	if got, want := project(after), project(before); !reflect.DeepEqual(got, want) {
		t.Errorf("legacy projection changed by the row ack:\n got %+v\nwant %+v", got, want)
	}
	if got, want := sessionpkg.LifecycleDisplayReason(after.Status, after.Metadata, drainAckRowNow),
		sessionpkg.LifecycleDisplayReason(before.Status, before.Metadata, drainAckRowNow); got != want {
		t.Errorf("legacy display reason = %q, want %q", got, want)
	}

	preWakeRow(t, store, row.ID)
	woken := mustGetBead(t, store, row.ID)
	if woken.Metadata[sessionpkg.DrainAckIncarnationKey] == woken.Metadata["generation"] {
		t.Fatalf("after a legacy PreWake the leftover ack still names generation %q", woken.Metadata["generation"])
	}
}

// TestCityRunsV2ReadsAPrePRControllerAsLegacy pins the upgrade window: a
// controller whose identify reply carries no session_reconciler predates both
// the field and the v2 default, so over an unset key it latched legacy, not
// the v2 the new default would resolve. Only an explicit v2 is left to the
// config. Kills reading such a controller as "no controller".
func TestCityRunsV2ReadsAPrePRControllerAsLegacy(t *testing.T) {
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = envOf(nil)
	cityPath := t.TempDir()
	startFakeControllerSocket(t, cityPath, fmt.Sprintf(`{"pid":%d,"hosting_mode":"standalone"}`+"\n", os.Getpid()))

	if cityRunsV2(cityPath, v2DefaultCity(nil)) {
		t.Error("cityRunsV2(pre-PR controller, unset key resolving to v2) = true, want legacy: that controller latched legacy")
	}
	explicit := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = config.SessionReconcilerV2 })
	if !cityRunsV2(cityPath, explicit) {
		t.Error("cityRunsV2(pre-PR controller, explicit v2) = false, want the config's v2")
	}
}

// TestCityRunsV2FallsBackToConfigWhenOnlyPingAnswers pins that only an
// identify reply that parsed can show a controller predates the mode field.
// A current controller whose identify fails (a deadline missed under load, a
// short read, a body that does not parse) still answers the ping fallback,
// so a ping alone leaves the mode to the config, and a default-v2 city keeps
// the row path its v2 reconciler reads. Kills promoting a ping PID into the
// pre-PR legacy answer.
func TestCityRunsV2FallsBackToConfigWhenOnlyPingAnswers(t *testing.T) {
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = envOf(nil)
	legacyCfg := &config.City{Daemon: config.DaemonConfig{SessionReconciler: config.SessionReconcilerLegacy}}
	pid := os.Getpid()
	for _, tc := range []struct {
		name     string
		identify string
	}{
		{name: "identify closes without a reply", identify: ""},
		{name: "identify reply does not parse", identify: "unknown command\n"},
		{name: "identify reply names no known hosting mode", identify: fmt.Sprintf(`{"pid":%d,"hosting_mode":"embedded"}`+"\n", pid)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			startFakeUnixSocket(t, controllerSocketPath(cityPath), func(line string) string {
				if line == "ping" {
					return fmt.Sprintf("%d\n", pid)
				}
				return tc.identify
			})
			if got := controllerAlive(cityPath); got != pid {
				t.Fatalf("controllerAlive = %d, want the fake's ping PID %d: without it this test cannot tell the cases apart", got, pid)
			}
			if mode, ok := controllerLatchedReconcilerMode(cityPath, v2DefaultCity(nil)); ok {
				t.Errorf("controllerLatchedReconcilerMode = %v, true from a ping alone; want no answer", mode)
			}
			if !cityRunsV2(cityPath, v2DefaultCity(nil)) {
				t.Error("cityRunsV2(identify failed, ping answered, default-v2 config) = false, want the config's v2")
			}
			if cityRunsV2(cityPath, legacyCfg) {
				t.Error("cityRunsV2(identify failed, ping answered, legacy config) = true, want the config's legacy")
			}
		})
	}
}

// TestDrainAckCityModeFollowsTheRunningControllerOverCityTOML pins
// drainAckCityMode end to end over a city.toml on disk: a v2 controller over
// a session_reconciler = "legacy" file is strict, and a legacy controller
// over a "v2" file is not. Kills drainAckCityMode resolving the file alone.
func TestDrainAckCityModeFollowsTheRunningControllerOverCityTOML(t *testing.T) {
	original := reconcilerModeLookupEnv
	t.Cleanup(func() { reconcilerModeLookupEnv = original })
	reconcilerModeLookupEnv = envOf(nil)
	for _, tc := range []struct {
		onDisk string
		wake   *controllerWake
		want   bool
	}{
		{onDisk: "legacy", wake: &controllerWake{planner: &planner{}}, want: true},
		{onDisk: "v2", wake: newLegacyWake(nil, nil), want: false},
	} {
		t.Run("on disk "+tc.onDisk, func(t *testing.T) {
			cityPath := t.TempDir()
			toml := "[workspace]\nname = \"test-city\"\n\n[daemon]\nsession_reconciler = \"" + tc.onDisk + "\"\n"
			if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(toml), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, strict := drainAckCityMode(cityPath); strict == tc.want {
				t.Fatalf("drainAckCityMode with no controller = %v; the file alone must resolve the other way for this test to mean anything", strict)
			}
			_, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			lis, err := startControllerSocket(cityPath, controllerHostingStandalone, cancel, nil, &atomic.Bool{}, nil, nil, tc.wake)
			if err != nil {
				t.Fatalf("startControllerSocket: %v", err)
			}
			t.Cleanup(func() {
				lis.Close()                               //nolint:errcheck
				os.Remove(controllerSocketPath(cityPath)) //nolint:errcheck
			})
			if _, strict := drainAckCityMode(cityPath); strict != tc.want {
				t.Errorf("drainAckCityMode = %v, want the running controller's %v", strict, tc.want)
			}
		})
	}
}
