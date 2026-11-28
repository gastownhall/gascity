package main

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/session"
)

// releaseUnexecutedClaimsOnDrainAck is the drain-ack release as the
// controller runs it for another seat: releaseDrainAckClaims without the
// started refusal.
func releaseUnexecutedClaimsOnDrainAck(legs WorkLegs, sessionBead beads.Bead, budget time.Duration, stderr io.Writer) {
	releaseDrainAckClaims(legs, sessionBead, false, budget, stderr)
}

// drainAckSessionBead is the retiring worker every case below acknowledges
// drain for.
func drainAckSessionBead() beads.Bead {
	return beads.Bead{
		ID:   "sess-1",
		Type: session.BeadType,
		Metadata: map[string]string{
			"session_name": "worker-1",
			"template":     "worker",
		},
	}
}

// mustCreateDrainAckBead seeds one bead and then puts it in the requested
// status/assignee. The two steps are separate because Create always mints an
// open, unassigned bead — a claim is a later mutation, which is exactly how a
// real claim reaches the store.
func mustCreateDrainAckBead(t *testing.T, store beads.Store, bead beads.Bead, status, assignee string) beads.Bead {
	t.Helper()
	created, err := store.Create(bead)
	if err != nil {
		t.Fatalf("creating %q: %v", bead.Title, err)
	}
	if status == "" && assignee == "" {
		return created
	}
	opts := beads.UpdateOpts{}
	if status != "" {
		opts.Status = &status
	}
	if assignee != "" {
		opts.Assignee = &assignee
	}
	if err := store.Update(created.ID, opts); err != nil {
		t.Fatalf("setting %q to status=%q assignee=%q: %v", bead.Title, status, assignee, err)
	}
	got, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("reading %q back after seeding: %v", bead.Title, err)
	}
	if got.Status != status || got.Assignee != assignee {
		t.Fatalf("seeded %q as status=%q assignee=%q, want status=%q assignee=%q", bead.Title, got.Status, got.Assignee, status, assignee)
	}
	return created
}

func drainAckBeadStatus(t *testing.T, store beads.Store, id string) (status, assignee string) {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("reading %s back: %v", id, err)
	}
	return got.Status, got.Assignee
}

// TestDrainAckResolvesRuntimeNameToSessionBeadID covers pool sessions whose
// tmux name is metadata on a ci-wisp-* session bead rather than the bead ID.
// The runtime command receives the tmux name, so the release path must resolve
// that name before it can discover the identities holding work.
func TestDrainAckResolvesRuntimeNameToSessionBeadID(t *testing.T) {
	store := beads.NewMemStore()
	const runtimeName = "city--worker-3-pool"

	sessionBead := mustCreateDrainAckBead(t, store, beads.Bead{
		ID:    "ci-wisp-session-3",
		Title: "city/worker-3",
		Type:  session.BeadType,
		Metadata: map[string]string{
			"session_name": runtimeName,
			"template":     "worker",
		},
	}, "", "")
	held := mustCreateDrainAckBead(t, store, beads.Bead{
		Title: "claimed after the session's last executable turn",
		Type:  "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}, "in_progress", runtimeName)

	var stderr bytes.Buffer
	releaseUnexecutedClaimsForSessionStore("", servingCity("worker"), store, nil, runtimeName, drainAckCaller{}, &stderr)

	if sessionBead.ID == runtimeName {
		t.Fatalf("fixture session ID %q unexpectedly equals runtime name", sessionBead.ID)
	}
	status, assignee := drainAckBeadStatus(t, store, held.ID)
	if status != "open" || assignee != "" {
		t.Fatalf("held work is status=%q assignee=%q after drain-ack release, want open and unassigned; stderr=%s", status, assignee, stderr.String())
	}
}

// TestDrainAckReleasesWhenSessionBeadIDIsTheRuntimeName is the control for the
// case above: the non-pool shape, where the bead ID and the runtime name are the
// same string, must still release. The wrapper is now the only entry to both
// shapes, and resolution applies an IsSessionBeadOrRepairable acceptance check
// the old direct Get did not.
func TestDrainAckReleasesWhenSessionBeadIDIsTheRuntimeName(t *testing.T) {
	store := beads.NewMemStore()
	const runtimeName = "worker-1"

	mustCreateDrainAckBead(t, store, beads.Bead{
		ID:    runtimeName,
		Title: "city/worker-1",
		Type:  session.BeadType,
		Metadata: map[string]string{
			"session_name": runtimeName,
			"template":     "worker",
		},
	}, "", "")
	held := mustCreateDrainAckBead(t, store, beads.Bead{
		Title: "claimed after the session's last executable turn",
		Type:  "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}, "in_progress", runtimeName)

	var stderr bytes.Buffer
	releaseUnexecutedClaimsForSessionStore("", servingCity("worker"), store, nil, runtimeName, drainAckCaller{}, &stderr)

	status, assignee := drainAckBeadStatus(t, store, held.ID)
	if status != "open" || assignee != "" {
		t.Fatalf("held work is status=%q assignee=%q after drain-ack release, want open and unassigned; stderr=%s", status, assignee, stderr.String())
	}
}

// TestDrainAckReleasesUnexecutedClaims pins F-D: drain-ack means "I am done and
// I hold nothing." A session that reaches it still holding an in_progress claim
// never executed that claim, so the claim is given back — across the
// residency-correct leg set, so a claim class routing left in the relocated
// binding is released by the same pass that releases a rig-store one.
//
// A correct worker releases nothing here: the pool-worker contract orders
// drain-ack strictly after `gc bd close`.
func TestDrainAckReleasesUnexecutedClaims(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	binding := splittest.NewClassStore(t, config.BeadClassGraph)

	rigHeld := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "held in the work store", Type: "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}, "in_progress", "worker-1")
	bindingHeld := mustCreateDrainAckBead(t, binding, beads.Bead{
		Title: "held in the relocated binding", Type: "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}, "in_progress", "worker-1")

	// The binding is a leg of the sweep's own plan now, not an argument: the
	// city SERVES it, so the routes are what say so.
	cityPath := t.TempDir()
	seedSplitRoutes(t, cityPath, binding)

	var stderr bytes.Buffer
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs(cityPath, servingCity("worker"), work, nil), drainAckSessionBead(), drainAckReleaseBudget, &stderr)

	for _, tc := range []struct {
		name  string
		store beads.Store
		id    string
	}{
		{"work leg", work, rigHeld.ID},
		{"relocated binding leg", binding, bindingHeld.ID},
	} {
		status, assignee := drainAckBeadStatus(t, tc.store, tc.id)
		if status != "open" || assignee != "" {
			t.Errorf("%s: bead %s is status=%q assignee=%q after drain-ack, want open and unassigned; stderr=%s",
				tc.name, tc.id, status, assignee, stderr.String())
		}
	}
}

// TestDrainAckLeavesForeignClaimsAlone is the foreign-claim control: the release
// is compare-and-swap on THIS session's identity, so a bead another live session
// legitimately holds is untouched. A release that swept by status alone would
// destroy a working sibling's claim, and only this direction catches it.
func TestDrainAckLeavesForeignClaimsAlone(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	foreign := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "held by a different live session", Type: "task", Metadata: routedToWorker(),
	}, "in_progress", "worker-2")

	var stderr bytes.Buffer
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), drainAckSessionBead(), drainAckReleaseBudget, &stderr)

	status, assignee := drainAckBeadStatus(t, work, foreign.ID)
	if status != "in_progress" || assignee != "worker-2" {
		t.Fatalf("foreign claim %s became status=%q assignee=%q, want it untouched", foreign.ID, status, assignee)
	}
}

// TestDrainAckLeavesPreassignedOpenSiblingsAlone is the continuation control.
// Continuation preassignment writes an assignee onto OPEN siblings so they stay
// with the live context; F-D releases only in_progress rows. Sweeping open rows
// here would undo the preassignment the same claim just made.
func TestDrainAckLeavesPreassignedOpenSiblingsAlone(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	sibling := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "continuation sibling, preassigned but not started", Type: "task", Metadata: routedToWorker(),
	}, "open", "worker-1")

	var stderr bytes.Buffer
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), drainAckSessionBead(), drainAckReleaseBudget, &stderr)

	status, assignee := drainAckBeadStatus(t, work, sibling.ID)
	if status != "open" || assignee != "worker-1" {
		t.Fatalf("preassigned open sibling %s became status=%q assignee=%q, want its preassignment kept", sibling.ID, status, assignee)
	}
}

// TestDrainAckLeavesClosedWorkAlone is the already-closed control: a worker that
// finished its bead and then acknowledged drain — the CORRECT sequence the
// pool-worker prompt mandates — must have nothing reopened under it.
func TestDrainAckLeavesClosedWorkAlone(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	done := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "finished before drain-ack", Type: "task", Metadata: routedToWorker(),
	}, "in_progress", "worker-1")
	if err := work.Close(done.ID); err != nil {
		t.Fatalf("closing %s: %v", done.ID, err)
	}

	var stderr bytes.Buffer
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), drainAckSessionBead(), drainAckReleaseBudget, &stderr)

	if status, _ := drainAckBeadStatus(t, work, done.ID); status != "closed" {
		t.Fatalf("closed bead %s became status=%q after drain-ack, want it left closed", done.ID, status)
	}
}

// TestDrainAckLeavesSessionAndMailBeadsAlone pins that the sweep stays scoped to
// WORK. A session bead assigned to its own runtime, and a mail message addressed
// to it, both carry the same assignee-matches-identity shape as real work; a
// release would corrupt the session's own lifecycle row (and destroy a mail
// wisp's only route to an inbox, ra-59207).
func TestDrainAckLeavesSessionAndMailBeadsAlone(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	sessionRow := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "worker-1", Type: session.BeadType, Labels: []string{"gc:session"},
	}, "in_progress", "worker-1")
	message := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "mail for worker-1", Type: "message", Metadata: routedToWorker(),
	}, "in_progress", "worker-1")

	var stderr bytes.Buffer
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), drainAckSessionBead(), drainAckReleaseBudget, &stderr)

	for _, id := range []string{sessionRow.ID, message.ID} {
		status, assignee := drainAckBeadStatus(t, work, id)
		if status != "in_progress" || assignee != "worker-1" {
			t.Errorf("non-work bead %s became status=%q assignee=%q, want it untouched", id, status, assignee)
		}
	}
}

// TestDrainAckReleaseHonorsItsBudget pins that the release pass is bounded.
//
// It runs BEFORE the ack — the signal the controller waits on to stop this
// session — and fans out over every work leg × every identity with only
// per-command ceilings underneath. Unbounded, a slow or contended store turns a
// safety net into a stall on the exact path a draining worker needs to be fast.
// Releasing some claims and acking beats releasing all of them late; the
// remainder is the dead-assignee sweep's to collect.
func TestDrainAckReleaseHonorsItsBudget(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	held := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "held while the budget is already spent", Type: "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}, "in_progress", "worker-1")

	var stderr bytes.Buffer
	// A budget that cannot admit even the first leg.
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), drainAckSessionBead(), -time.Second, &stderr)

	status, assignee := drainAckBeadStatus(t, work, held.ID)
	if status != "in_progress" || assignee != "worker-1" {
		t.Fatalf("bead %s became status=%q assignee=%q; a spent budget must stop the pass, not race it", held.ID, status, assignee)
	}
	if !strings.Contains(stderr.String(), "budget") {
		t.Fatalf("stderr = %q, want the exhausted-budget diagnostic; a silent stop is indistinguishable from finding nothing", stderr.String())
	}
}

// TestDrainAckReleaseWithinBudgetStillReleases is the control: the bound must
// not disable the release. It is the same store and the same claim, with a
// budget that comfortably admits the work.
func TestDrainAckReleaseWithinBudgetStillReleases(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	held := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "held with budget to spare", Type: "task", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}, "in_progress", "worker-1")

	var stderr bytes.Buffer
	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), drainAckSessionBead(), time.Minute, &stderr)

	status, assignee := drainAckBeadStatus(t, work, held.ID)
	if status != "open" || assignee != "" {
		t.Fatalf("bead %s is status=%q assignee=%q, want released; stderr=%s", held.ID, status, assignee, stderr.String())
	}
}

// TestDrainAckReleasesBeforeAcknowledging pins the ORDER. Setting the ack first
// lets the controller stop the session between the two writes, stranding exactly
// the claim this release exists to clear.
func TestDrainAckReleasesBeforeAcknowledging(t *testing.T) {
	originalRelease := drainAckReleaseHeldClaims
	originalPoke := drainAckPokeController
	t.Cleanup(func() {
		drainAckReleaseHeldClaims = originalRelease
		drainAckPokeController = originalPoke
	})
	drainAckPokeController = func(string, reconcilekey.Key) error { return nil }

	dops := newFakeDrainOps()
	releaseRan := false
	ackedWhenReleaseRan := true
	drainAckReleaseHeldClaims = func(string, string, drainAckCaller, io.Writer) string {
		releaseRan = true
		acked, err := dops.isDrainAcked("worker-1")
		if err != nil {
			t.Errorf("isDrainAcked during release: %v", err)
		}
		ackedWhenReleaseRan = acked
		return ""
	}

	var stdout, stderr bytes.Buffer
	if code := doRuntimeDrainAck(dops, t.TempDir(), "worker-1", "worker-1", "", drainAckCaller{}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("doRuntimeDrainAck = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !releaseRan {
		t.Fatal("drain-ack did not release held claims")
	}
	if ackedWhenReleaseRan {
		t.Fatal("drain-ack was already set when the release ran; the controller can stop the session in that window and strand the claim")
	}
	if acked, _ := dops.isDrainAcked("worker-1"); !acked {
		t.Fatal("drain-ack was never set")
	}
}

// TestRequestRestartReleasesNothing is the continuation control at the command
// level: `gc runtime request-restart` is context-exhaustion continuation, a
// different verb that deliberately KEEPS its claims for the successor session.
// Only drain-ack means "I hold nothing."
func TestRequestRestartReleasesNothing(t *testing.T) {
	testCity := t.TempDir()
	originalRelease := drainAckReleaseHeldClaims
	t.Cleanup(func() { drainAckReleaseHeldClaims = originalRelease })
	released := false
	drainAckReleaseHeldClaims = func(string, string, drainAckCaller, io.Writer) string { released = true; return "" }

	var stdout, stderr bytes.Buffer
	restart := testRowFirstRestart("gc runtime request-restart", "worker-1", newFakeDrainOps(), &stderr)
	restart.cityPath = testCity
	doRuntimeRequestRestart(restart, events.Discard, &stdout)

	if released {
		t.Fatal("gc runtime request-restart released the session's claims; only drain-ack may")
	}
}

// routedToWorker routes a drain-ack fixture to the served worker lane, so a
// bead kept is kept by the filter under test, not the route guard.
func routedToWorker() map[string]string {
	return map[string]string{beadmeta.RoutedToMetadataKey: "worker"}
}

// TestDrainAckKeepsClaimsTheSeatStarted (T8; mc-ilr3b, PHASE1-2 §6.5): the
// drain-ack release keeps every in_progress claim the seat's started records
// name, its work_started cell or its execution_claim_started stamp
// (whichever incarnation wrote it), and gives back the rest. A cell it cannot
// read names every claim. A claim on a dispatch hold (hold:mayor,
// hold:external) goes back whatever names it, as before (gas-kg6). A claim
// named only by current_claim_bead_id or currently_processing_bead_id goes
// back too: those stamp a hand-out, not a started turn, and the keep follows
// the design's two records. Kills dropping the keep or either record,
// keeping held claims, and widening the keep to the current stamps.
func TestDrainAckKeepsClaimsTheSeatStarted(t *testing.T) {
	names := []string{"cell", "stamp", "unstarted", "mayor", "external", "current", "processing"}
	for _, c := range []struct {
		name string
		cell func(ids map[string]string) string
		kept []string
	}{
		{"named", func(ids map[string]string) string {
			w := session.WorkStarted{}
			for _, n := range []string{"cell", "mayor", "external"} {
				w = w.With(session.WorkStartedEntry{Store: "city", Bead: ids[n], Via: session.WorkStartedViaClaim})
			}
			return session.EncodeWorkStarted(w)
		}, []string{"cell", "stamp"}},
		{"cell unreadable", func(map[string]string) string { return "{" }, []string{"cell", "stamp", "unstarted", "current", "processing"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := splittest.NewWorkStore(t, "gc")
			ids := map[string]string{}
			for _, name := range names {
				b := beads.Bead{Title: name, Type: "task", Metadata: routedToWorker()}
				switch name {
				case "mayor":
					b.Labels = []string{beadmeta.HoldMayorLabel}
				case "external":
					b.Labels = []string{beadmeta.HoldExternalLabel}
				}
				ids[name] = mustCreateDrainAckBead(t, work, b, "in_progress", "worker-1").ID
			}
			seat := drainAckSessionBead()
			seat.Metadata[session.WorkStartedKey] = c.cell(ids)
			seat.Metadata[executionClaimStartedKey] = "tok-old|" + ids["stamp"]
			seat.Metadata[beadmeta.CurrentClaimBeadIDMetadataKey] = ids["current"]
			seat.Metadata[session.CurrentBeadIDKey] = ids["processing"]

			var stderr bytes.Buffer
			releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), seat, drainAckReleaseBudget, &stderr)

			for _, name := range names {
				status, assignee := drainAckBeadStatus(t, work, ids[name])
				kept := status == "in_progress" && assignee == "worker-1"
				if want := slices.Contains(c.kept, name); kept != want {
					t.Errorf("%s claim %s: status=%q assignee=%q, kept=%v want %v; stderr=%s", name, ids[name], status, assignee, kept, want, stderr.String())
				}
			}
		})
	}
}

// TestDrainAckKeepsConfiguredNamedIdentityClaims: a configured named session
// (a refinery) holds its work bead under its configured_named_identity, and
// the next incarnation resumes that claim through the awake set's assigned
// anchor. A drain-ack that gave the claim back would strand the work bead
// open and unassigned, so the release leaves a claim assigned to the seat's
// configured named identity alone: status, assignee and routed_to unchanged.
//
// The exemption is exactly that identity. A claim the same named seat holds
// under its session_name is released as before, and a seat with no
// configured_named_identity (an ordinary pool worker) releases its claim. Kills
// dropping the keep, widening it to session_name, and keying it on anything
// but the seat's own metadata.
func TestDrainAckKeepsConfiguredNamedIdentityClaims(t *testing.T) {
	const namedIdentity = "frontend/refinery"
	for _, c := range []struct {
		name         string
		seatIdentity string // the seat's configured_named_identity metadata
		assignee     string // who holds the claim
		labels       []string
		wantKept     bool
	}{
		{"claim under the configured named identity is kept", namedIdentity, namedIdentity, nil, true},
		{"claim under the named seat's session_name is released", namedIdentity, "worker-1", nil, false},
		{"pool worker without a named identity is released", "", "worker-1", nil, false},
		{"dispatch-held claim under the named identity is released", namedIdentity, namedIdentity, []string{beadmeta.HoldMayorLabel}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := splittest.NewWorkStore(t, "gc")
			claim := mustCreateDrainAckBead(t, work, beads.Bead{
				Title: "claimed work", Type: "task", Metadata: routedToWorker(), Labels: c.labels,
			}, "in_progress", c.assignee)

			seat := drainAckSessionBead()
			if c.seatIdentity != "" {
				seat.Metadata[session.NamedSessionIdentityMetadata] = c.seatIdentity
			}

			var stderr bytes.Buffer
			releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), work, nil), seat, drainAckReleaseBudget, &stderr)

			got, err := work.Get(claim.ID)
			if err != nil {
				t.Fatalf("reading %s back: %v", claim.ID, err)
			}
			if c.wantKept {
				if got.Status != "in_progress" || got.Assignee != c.assignee || got.Metadata[beadmeta.RoutedToMetadataKey] != "worker" {
					t.Errorf("claim %s: status=%q assignee=%q routed_to=%q after drain-ack, want in_progress, %q and worker unchanged; stderr=%s",
						claim.ID, got.Status, got.Assignee, got.Metadata[beadmeta.RoutedToMetadataKey], c.assignee, stderr.String())
				}
				return
			}
			if got.Status != "open" || got.Assignee != "" {
				t.Errorf("claim %s: status=%q assignee=%q after drain-ack, want open and unassigned; stderr=%s",
					claim.ID, got.Status, got.Assignee, stderr.String())
			}
		})
	}
}

// TestReleaseSeatReadsNamedIdentity: a release seat built off the session
// bead and one built off the row's Info read the same configured named
// identity, so a path that holds only the row keeps the same claims as the
// drain-ack path that holds the bead. Kills either reader dropping the field.
func TestReleaseSeatReadsNamedIdentity(t *testing.T) {
	const namedIdentity = "frontend/refinery"
	bead := drainAckSessionBead()
	bead.Metadata[session.NamedSessionIdentityMetadata] = " " + namedIdentity + " "
	for name, seat := range map[string]releaseSeat{
		"Info": releaseSeatOfInfo(sessionInfoFromBead(bead)),
		"bead": releaseSeatOfBead(bead),
	} {
		if !seat.keepsNamedIdentity(beads.Bead{Assignee: namedIdentity}) {
			t.Errorf("%s seat does not keep a claim assigned to %q", name, namedIdentity)
		}
		if seat.keepsNamedIdentity(beads.Bead{Assignee: "worker-1"}) {
			t.Errorf("%s seat keeps a claim assigned to its session_name", name)
		}
	}
}

// TestSelfDrainAckIsNotRefusedByNamedIdentityClaim: a named seat acking its
// own drain (refuseStarted) while it holds only a claim under its configured
// named identity, with no work_started cell or execution_claim_started stamp,
// is not refused, and the claim is still kept in place. Kills the keep being
// folded into keepsStarted, which would refuse the named seat's own ack.
func TestSelfDrainAckIsNotRefusedByNamedIdentityClaim(t *testing.T) {
	const namedIdentity = "frontend/refinery"
	work := splittest.NewWorkStore(t, "gc")
	claim := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "identity claim", Type: "task", Metadata: routedToWorker(),
	}, "in_progress", namedIdentity)

	seat := drainAckSessionBead()
	seat.Metadata[session.NamedSessionIdentityMetadata] = namedIdentity

	var stderr bytes.Buffer
	held := releaseDrainAckClaims(testWorkLegs("", servingCity("worker"), work, nil), seat, true, drainAckReleaseBudget, &stderr)
	if len(held) != 0 {
		t.Fatalf("self drain-ack refused, held=%v; want not refused; stderr=%s", held, stderr.String())
	}

	got, err := work.Get(claim.ID)
	if err != nil {
		t.Fatalf("reading %s back: %v", claim.ID, err)
	}
	if got.Status != "in_progress" || got.Assignee != namedIdentity || got.Metadata[beadmeta.RoutedToMetadataKey] != "worker" {
		t.Errorf("claim %s: status=%q assignee=%q routed_to=%q after self drain-ack, want in_progress, %q and worker unchanged; stderr=%s",
			claim.ID, got.Status, got.Assignee, got.Metadata[beadmeta.RoutedToMetadataKey], namedIdentity, stderr.String())
	}
}

// TestDrainAckParksAGateBlockedStartedClaim (ga-k9lrit): a started claim a
// plain blocks gate ties to an open gate bead does not refuse the seat's own
// drain-ack. The gate is the declaration that the claim waits on a person, so
// the ack proceeds and releaseListed keeps the claim parked in place — still
// in_progress, still assigned — until the person resolves the gate. Kills both
// the refusal ignoring the gate and the fall-through releasing the parked
// claim.
func TestDrainAckParksAGateBlockedStartedClaim(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	claim := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "started claim behind an open gate", Type: "task", Metadata: routedToWorker(),
	}, "in_progress", "worker-1")
	gate := mustCreateDrainAckBead(t, work, beads.Bead{
		Title: "open gate bead", Type: "task", Metadata: map[string]string{"await_type": "human"},
	}, "open", "")
	if err := work.DepAdd(claim.ID, gate.ID, "blocks"); err != nil {
		t.Fatalf("adding blocks edge %s<- %s: %v", claim.ID, gate.ID, err)
	}

	seat := drainAckSessionBead()
	seat.Metadata[session.WorkStartedKey] = session.EncodeWorkStarted(session.WorkStarted{}.With(session.WorkStartedEntry{Store: "city", Bead: claim.ID, Via: session.WorkStartedViaClaim}))

	var stderr bytes.Buffer
	held := releaseDrainAckClaims(testWorkLegs("", servingCity("worker"), work, nil), seat, true, drainAckReleaseBudget, &stderr)
	if len(held) != 0 {
		t.Fatalf("self drain-ack refused, held=%v; want the gated started claim parked, not holding the ack; stderr=%s", held, stderr.String())
	}

	got, err := work.Get(claim.ID)
	if err != nil {
		t.Fatalf("reading %s back: %v", claim.ID, err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-1" {
		t.Errorf("parked claim %s: status=%q assignee=%q after drain-ack, want in_progress and worker-1 unchanged; stderr=%s",
			claim.ID, got.Status, got.Assignee, stderr.String())
	}
}

// TestRefusedDrainAckNamesTheParkRoute (ga-k9lrit): a started claim with no
// open plain blocks blocker — no dependency, a closed gate, or only tracks or
// relates-to edges onto open beads — still refuses the seat's own drain-ack,
// and the runtime door's refusal names the park route, so the agent holding
// the claim knows how to park it on a person instead of finishing it.
func TestRefusedDrainAckNamesTheParkRoute(t *testing.T) {
	const runtimeName = "worker-1"
	for _, c := range []struct {
		name string
		seed func(t *testing.T, work beads.Store, claim string)
	}{
		{"no dependency", nil},
		{"closed gate", func(t *testing.T, work beads.Store, claim string) {
			gate := mustCreateDrainAckBead(t, work, beads.Bead{Title: "resolved gate", Type: "task"}, "", "")
			if err := work.Close(gate.ID); err != nil {
				t.Fatalf("closing the gate: %v", err)
			}
			if err := work.DepAdd(claim, gate.ID, "blocks"); err != nil {
				t.Fatalf("adding blocks edge: %v", err)
			}
		}},
		{"tracks edge onto an open bead", func(t *testing.T, work beads.Store, claim string) {
			other := mustCreateDrainAckBead(t, work, beads.Bead{Title: "tracked bead", Type: "task"}, "", "")
			if err := work.DepAdd(claim, other.ID, "tracks"); err != nil {
				t.Fatalf("adding tracks edge: %v", err)
			}
		}},
		{"relates-to edge onto an open bead", func(t *testing.T, work beads.Store, claim string) {
			other := mustCreateDrainAckBead(t, work, beads.Bead{Title: "related bead", Type: "task"}, "", "")
			if err := work.DepAdd(claim, other.ID, "relates-to"); err != nil {
				t.Fatalf("adding relates-to edge: %v", err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// A plain MemStore, like the name-resolution tests above: the
			// seat resolves by its session_name metadata, and the strict
			// work store would police the shapes below.
			work := beads.NewMemStore()
			sess := mustCreateDrainAckBead(t, work, beads.Bead{
				Title: "city/worker-1", Type: session.BeadType,
				Metadata: map[string]string{"session_name": runtimeName, "template": "worker"},
			}, "", "")
			claim := mustCreateDrainAckBead(t, work, beads.Bead{
				Title: "started claim nothing parks", Type: "task", Metadata: routedToWorker(),
			}, "in_progress", runtimeName)
			if c.seed != nil {
				c.seed(t, work, claim.ID)
			}
			// The seat's own started record: the pass reads the session bead
			// from the store, and the cell is CASOnly.
			cell := session.EncodeWorkStarted(session.WorkStarted{}.With(session.WorkStartedEntry{Store: "city", Bead: claim.ID, Via: session.WorkStartedViaClaim}))
			casSetRow(t, work, sess.ID, map[string]string{
				"session_name": runtimeName, "template": "worker", session.WorkStartedKey: cell,
			})

			var stderr bytes.Buffer
			refusal := releaseUnexecutedClaimsForSessionStore("", servingCity("worker"), work, nil, runtimeName, drainAckCaller{}, &stderr)
			if refusal == "" {
				t.Fatalf("the ack was not refused; stderr=%s", stderr.String())
			}
			if !strings.Contains(refusal, claim.ID) || !strings.Contains(refusal, "this session holds") {
				t.Fatalf("refusal %q: want it to name the held claim %s", refusal, claim.ID)
			}
			if !strings.Contains(refusal, "gc bd gate create --type=human --blocks") {
				t.Fatalf("refusal %q: want the park route named", refusal)
			}
			if status, assignee := drainAckBeadStatus(t, work, claim.ID); status != "in_progress" || assignee != runtimeName {
				t.Fatalf("claim is %s/%q; want it kept started on the seat", status, assignee)
			}
		})
	}
}

// TestRefusedDrainAckNamesAFailedLegRead (F2): a seat's own drain-ack is
// refused because it holds started work, and a second leg could not be read.
// The refusal releases nothing, but the failed read is still reported. Kills
// a refused pass that drops the read error.
func TestRefusedDrainAckNamesAFailedLegRead(t *testing.T) {
	cfg := servingRigsCity(declaredRigsConfig("frontend"), "worker")
	work := splittest.NewWorkStore(t, "gc")
	started := mustCreateDrainAckBead(t, work, beads.Bead{Title: "started", Type: "task", Metadata: routedToWorker()}, "in_progress", "worker-1")
	legs := testWorkLegs("", cfg, work, map[string]beads.Store{"frontend": failingListStore{Store: beads.NewMemStore()}})
	seat := drainAckSessionBead()
	seat.Metadata[session.WorkStartedKey] = session.EncodeWorkStarted(session.WorkStarted{}.With(session.WorkStartedEntry{Store: "city", Bead: started.ID, Via: session.WorkStartedViaClaim}))

	var stderr bytes.Buffer
	held := releaseDrainAckClaims(legs, seat, true, drainAckReleaseBudget, &stderr)
	if len(held) != 1 || held[0] != started.ID {
		t.Fatalf("held %v; want the started claim %s, so the ack is refused (stderr=%s)", held, started.ID, stderr.String())
	}
	if !strings.Contains(stderr.String(), errDarkLeg{}.Error()) {
		t.Fatalf("stderr %q; want the failed leg read named on the refused path", stderr.String())
	}
	if status, assignee := drainAckBeadStatus(t, work, started.ID); status != "in_progress" || assignee != "worker-1" {
		t.Fatalf("started claim is %s/%q; want it kept on the seat", status, assignee)
	}
}

// TestKilledSeatReadsWorkStarted (B1, E18): the killed-seat release keeps all
// of a seat's work when any of it is started, and a claim its work_started
// cell or its execution_claim_started stamp names counts, read off the row's
// Info and off its bead alike. Kills either reader dropping either record.
func TestKilledSeatReadsWorkStarted(t *testing.T) {
	work := splittest.NewWorkStore(t, "gc")
	open := mustCreateDrainAckBead(t, work, beads.Bead{Title: "open, handed to a turn", Type: "task", Metadata: routedToWorker()}, "open", "worker-1")
	cell := session.EncodeWorkStarted(session.WorkStarted{}.With(session.WorkStartedEntry{Bead: open.ID, Via: session.WorkStartedViaAdopt}))
	stamp := "tok-old|" + open.ID
	for record, meta := range map[string]map[string]string{
		"cell":  {session.WorkStartedKey: cell},
		"stamp": {executionClaimStartedKey: stamp},
	} {
		bead := drainAckSessionBead()
		for k, v := range meta {
			bead.Metadata[k] = v
		}
		for name, seat := range map[string]releaseSeat{
			"Info": releaseSeatOfInfo(sessionInfoFromBead(bead)), // the row codec's projection
			"bead": releaseSeatOfBead(bead),
		} {
			got, err := work.Get(open.ID)
			if err != nil {
				t.Fatal(err)
			}
			out := releaseListed([]seatWorkHit{{store: work, bead: got}}, releaseKilledSeat, seat, servingCity("worker"), ReleaseOpts{})
			if len(out.Kept) != 1 || out.Why[open.ID] != keptStarted || len(out.Released) != 0 {
				t.Errorf("%s via %s: B1 outcome %+v; want the claim kept as started", record, name, out)
			}
		}
	}
}
