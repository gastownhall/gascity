package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/storebinding"
	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// The ga-ylpbsy.30 split city, end to end: the work store is a remote bd serve
// whose answer to a claim of a bead it does not hold is the wire's not_found
// problem, and the bead lives only in the relocated infra binding the federated
// reader served it from. Two work legs reach that answer. An in-process native
// door keeps the problem's typed sentinel, so the claim's own observation read
// proves the absence before any write is armed. The bd subprocess
// `gc hook --claim` claims through in production gets only its text, so the
// settling read of the same leg proves it.

// wireNotFoundProblem renders a bd serve 404 the way the beads http client does:
// its own text, with the canonical sentinel kept in the chain.
type wireNotFoundProblem struct{ op string }

func (e wireNotFoundProblem) Error() string {
	return e.op + ": bd serve at https://bdserve.example.test:30635 answered 404 not_found: no issue or wisp with that id"
}

func (e wireNotFoundProblem) Unwrap() error { return issueops.ErrNotFound }

// wireMissStorage is a remote work store that holds no row at all: its claimer
// and its reader both answer with the wire's not_found. Every other storage
// method is the embedded nil interface, so a claim that reaches past these two
// roles panics rather than passing by accident.
type wireMissStorage struct {
	beadslib.Storage
	claims, gets int
}

func (s *wireMissStorage) IssueClaimer() (issueops.Claimer, error) { return wireMissClaimer{s}, nil }

func (s *wireMissStorage) IssueReader() (issueops.Reader, error) { return wireMissReader{s: s}, nil }

type wireMissClaimer struct{ s *wireMissStorage }

func (c wireMissClaimer) Claim(context.Context, issueops.ClaimRequest) (issueops.ClaimResult, error) {
	c.s.claims++
	return issueops.ClaimResult{}, wireNotFoundProblem{op: "claimIssue"}
}

type wireMissReader struct {
	issueops.Reader
	s *wireMissStorage
}

func (r wireMissReader) Get(context.Context, issueops.GetRequest) (*issueops.IssueDetails, error) {
	r.s.gets++
	return nil, wireNotFoundProblem{op: "getIssue"}
}

// TestClassRoutedClaimTakesAnInfraBindingWispOverAWireWorkStore is the
// incident's shape through an in-process native door: before the fix the
// door's claim error was unclassified, the class route never escalated, and
// the seat skipped the wisp and drained claims_errored while the controller
// kept counting it as demand.
func TestClassRoutedClaimTakesAnInfraBindingWispOverAWireWorkStore(t *testing.T) {
	const wisp = "gcg--9223372036838841776"
	class := newClaimRouteClassStore(t)
	mintClaimRouteBead(t, class, wisp, map[string]string{"gc.routed_to": "bd.dog"})

	storage := &wireMissStorage{}
	work := beads.NewNativeDoltStoreOverStorageForTest(storage)
	workDoor, err := storebinding.NewBeadsGraphStore(work)
	if err != nil {
		t.Fatalf("opening the work-store claim door: %v", err)
	}
	ops := classRoutedHookClaimOps(hookClaimOps{
		Claim: hookClaimByID(func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			// The production work-leg claim observes through the door before
			// writing, so the leg's miss is the claim's own observation read —
			// the typed proof the fence needs before any write can run.
			observed, err := workDoor.Get(beadID)
			if err != nil {
				return beads.Bead{}, false, err
			}
			return hookClaimExactOnStore(workDoor, hookClaimRequest{Observed: observed, Actor: assignee})
		}),
		ReadWorkMeta: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, error) {
			return work.Get(beadID)
		},
	}, newClaimRouteFor(t, class))

	// The request carries the observation the federated reader served the wisp
	// from — the binding's own leg, since no work store holds the row.
	observed, err := class.Get(wisp)
	if err != nil {
		t.Fatalf("observing %s in the binding: %v", wisp, err)
	}
	claimed, ok, err := ops.Claim(context.Background(), "/data/projects/maintainer-city", nil, hookClaimRequest{Observed: observed, Actor: "bd.dog-1"})
	if err != nil || !ok {
		t.Fatalf("claim of %s = (ok=%v err=%v), want it claimed through the infra binding the reader served it from", wisp, ok, err)
	}
	if strings.TrimSpace(claimed.Assignee) != "bd.dog-1" {
		t.Fatalf("claimed assignee = %q, want bd.dog-1", claimed.Assignee)
	}
	held, err := class.Get(wisp)
	if err != nil || strings.TrimSpace(held.Assignee) != "bd.dog-1" || !strings.EqualFold(held.Status, "in_progress") {
		t.Fatalf("infra binding holds %s as status=%q assignee=%q (err=%v), want in_progress owned by bd.dog-1", wisp, held.Status, held.Assignee, err)
	}
	if storage.claims != 0 {
		t.Fatalf("the work store's claimer ran %d times, want 0: the fenced claim refuses on its own observation read before any write is armed", storage.claims)
	}
	// The typed not-found of the claim's observation read is the proof, so the
	// claimer never runs and no settling read is paid beyond that one miss.
	if storage.gets != 1 {
		t.Fatalf("the work store was read %d times, want 1 (the claim's own observation read)", storage.gets)
	}
}

// TestClassRoutedClaimTakesAnInfraBindingWispOverABdSubprocessWorkLeg is the
// incident on its production path: the hook's own bd seams
// (hookClaimWithBdStore, hookReadClaimedBeadWithBdStore) over bd's real
// replies. The fenced claim observes the bead before it writes, so the work
// leg's miss is the claim's own `bd show` — which BdStore maps to the typed
// beads.ErrNotFound the not-found predicate recognizes — and no write may run
// against a leg that does not hold the row. The escalation proves the binding
// holds it and lands the claim there. Without that proof every seat spawned
// for the wisp skips it and drains.
func TestClassRoutedClaimTakesAnInfraBindingWispOverABdSubprocessWorkLeg(t *testing.T) {
	const wisp = "gcg--9223372036838841776"
	class := newClaimRouteClassStore(t)
	mintClaimRouteBead(t, class, wisp, map[string]string{"gc.routed_to": "bd.dog"})

	showCmd := "show --json " + wisp
	wispQueryCmd := "query --json ephemeral=true AND id=" + wisp + " --all --limit 1"
	// bd show's miss over the work leg: stderr naming the bead, the not-found
	// envelope on stdout. No claim-shaped update is armed: the fence refuses
	// to write before the observation succeeds, so one never runs. The miss
	// sends the store's wisp disambiguation after it.
	replies := map[string]struct{ out, err string }{
		showCmd:      {out: `{"error": "no issues found matching the provided IDs", "schema_version": 1}`, err: "exit status 1: Issue " + wisp + " not found"},
		wispQueryCmd: {out: "[]"},
	}
	var ran []string
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
		return func(_, name string, args ...string) ([]byte, error) {
			cmd := strings.Join(args, " ")
			ran = append(ran, cmd)
			reply, ok := replies[cmd]
			if name != "bd" || !ok {
				t.Errorf("unexpected command: %s %s", name, cmd)
				return nil, fmt.Errorf("unexpected command: %s %s", name, cmd)
			}
			if reply.err != "" {
				return []byte(reply.out), errors.New(reply.err)
			}
			return []byte(reply.out), nil
		}
	}
	cityDir := t.TempDir()
	if _, ok, err := hookClaimWithBdStore(context.Background(), cityDir, nil, hookClaimReqFor(wisp, "bd.dog-1")); ok || err == nil || !hookClaimBeadIsElsewhere(err) {
		t.Fatalf("fixture: the subprocess claim answered (ok=%v err=%v), want a miss the claim itself proves typed, so no write ever runs against a leg that holds no row", ok, err)
	}
	if want := []string{showCmd, wispQueryCmd}; !slices.Equal(ran, want) {
		t.Fatalf("bd ran %q over the fixture claim, want the observation read and the miss's wisp disambiguation %q", ran, want)
	}
	ran = nil

	ops := classRoutedHookClaimOps(hookClaimOps{Claim: hookClaimWithBdStore, ReadWorkMeta: hookReadClaimedBeadWithBdStore}, newClaimRouteFor(t, class))
	observed, err := class.Get(wisp)
	if err != nil {
		t.Fatalf("observing %s in the binding: %v", wisp, err)
	}
	claimed, ok, err := ops.Claim(context.Background(), cityDir, nil, hookClaimRequest{Observed: observed, Actor: "bd.dog-1"})
	if err != nil || !ok || strings.TrimSpace(claimed.Assignee) != "bd.dog-1" {
		t.Fatalf("claim of %s = (%+v ok=%v err=%v), want it claimed through the infra binding the reader served it from", wisp, claimed, ok, err)
	}
	held, err := class.Get(wisp)
	if err != nil || strings.TrimSpace(held.Assignee) != "bd.dog-1" || !strings.EqualFold(held.Status, "in_progress") {
		t.Fatalf("infra binding holds %s as status=%q assignee=%q (err=%v), want in_progress owned by bd.dog-1", wisp, held.Status, held.Assignee, err)
	}
	if want := []string{showCmd, wispQueryCmd}; !slices.Equal(ran, want) {
		t.Fatalf("bd ran %q, want the observation read, then the binding's wisp disambiguation %q", ran, want)
	}
}

// TestClassRoutedClaimKeepsAWorkLegStatusRefusalAsALostClaim pins the split-city
// path for a bead the work store holds whose status changed after the reader
// served it (here it was closed). The fenced claim observes the closed row and
// refuses before writing anything: that is the work store's answer about a row
// it holds, so the claim is lost there and the binding is never probed or
// written.
//
// The binding holds an open, unassigned copy of the same id, the co-residence a
// migrated city keeps (`gc storage migrate` copies and never deletes back). A
// refusal that opened the escalation would find that copy resident and claim
// it, so the copy is what makes a probe or a binding write observable.
func TestClassRoutedClaimKeepsAWorkLegStatusRefusalAsALostClaim(t *testing.T) {
	const id = "ga-closedrace"
	class := newClaimRouteClassStore(t)
	mintClaimRouteBead(t, class, id, map[string]string{"gc.routed_to": "worker"})

	showCmd := "show --json " + id
	replies := map[string]struct{ out, err string }{
		showCmd: {out: `[{"id":"` + id + `","title":"work","status":"closed","issue_type":"task","created_at":"2026-10-31T00:00:00Z","metadata":{"gc.routed_to":"worker"}}]`},
	}
	var ran []string
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
		return func(_, name string, args ...string) ([]byte, error) {
			cmd := strings.Join(args, " ")
			ran = append(ran, cmd)
			reply, ok := replies[cmd]
			if name != "bd" || !ok {
				t.Errorf("unexpected command: %s %s", name, cmd)
				return nil, fmt.Errorf("unexpected command: %s %s", name, cmd)
			}
			if reply.err != "" {
				return []byte(reply.out), errors.New(reply.err)
			}
			return []byte(reply.out), nil
		}
	}

	route := newClaimRouteFor(t, class)
	ops := classRoutedHookClaimOps(hookClaimOps{Claim: hookClaimWithBdStore, ReadWorkMeta: hookReadClaimedBeadWithBdStore}, route)
	_, ok, err := ops.Claim(context.Background(), t.TempDir(), nil, hookClaimReqFor(id, "worker-1"))
	if err != nil || ok {
		t.Fatalf("claim of %s = (ok=%v err=%v), want a lost claim (ok=false, nil error)", id, ok, err)
	}
	if route.knownResident(id) {
		t.Fatalf("the route probed the binding for %s: the refusal is the work store's answer about a row it holds, so it must not open the escalation", id)
	}
	twin, err := class.Get(id)
	if err != nil {
		t.Fatalf("binding Get(%s): %v", id, err)
	}
	if twin.Status != "open" || strings.TrimSpace(twin.Assignee) != "" {
		t.Fatalf("the binding's copy of %s is status=%q assignee=%q, want open and unassigned: a work-leg refusal must not reach the binding", id, twin.Status, twin.Assignee)
	}
	if want := []string{showCmd}; !slices.Equal(ran, want) {
		t.Fatalf("bd ran %q, want only the observation read of the same leg %q", ran, want)
	}
}
