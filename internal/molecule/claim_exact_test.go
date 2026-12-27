package molecule

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

func strp(s string) *string { return &s }

func TestReserveContinuationDoesNotOverwriteChangedMembers(t *testing.T) {
	for _, change := range []string{"none", "owner", "root", "group", "status", "hold", "control"} {
		t.Run(change, func(t *testing.T) {
			store := beads.NewMemStore()
			observed := mustCreateExactClaimBead(t, store)
			update := beads.UpdateOpts{}
			switch change {
			case "owner":
				update.Assignee = strp("another-session")
			case "root":
				update.Metadata = map[string]string{beadmeta.RootBeadIDMetadataKey: "other-root"}
			case "group":
				update.Metadata = map[string]string{beadmeta.ContinuationGroupMetadataKey: "other-group"}
			case "status":
				update.Status = strp("closed")
			case "hold":
				observed.Labels = []string{beadmeta.HoldExternalLabel}
			case "control":
				observed.Metadata[beadmeta.KindMetadataKey] = "workflow-finalize"
			}
			if change != "none" && change != "hold" && change != "control" {
				if err := store.Update(observed.ID, update); err != nil {
					t.Fatal(err)
				}
			}
			reserved, err := ReserveContinuation(beadstest.GraphMolecule(store), observed, "session-a")
			if err != nil || reserved != (change == "none") {
				t.Fatalf("reserved=%v err=%v", reserved, err)
			}
			got, err := store.Get(observed.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if change == "none" {
				want = "session-a"
			}
			if change == "owner" {
				want = "another-session"
			}
			if got.Assignee != want {
				t.Fatalf("assignee=%q want %q", got.Assignee, want)
			}
		})
	}
}

func mustCreateExactClaimBead(t *testing.T, store *beads.MemStore) beads.Bead {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:  "exact claim target",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:        "root-77",
			beadmeta.ContinuationGroupMetadataKey: "cg-42",
			beadmeta.RoutedToMetadataKey:          "session-alpha",
		},
	})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}
	return b
}

func TestClaimExact_FirstClaimFromEmptyGeneration(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)

	want := ClaimExactPreconditions{
		Status:            strp("open"),
		RoutedTo:          strp("session-alpha"),
		RootBeadID:        strp("root-77"),
		ContinuationGroup: strp("cg-42"),
	}
	onSuccess := beads.UpdateOpts{
		Status:   strp("in_progress"),
		Assignee: strp("worker-9"),
	}

	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, want, "", onSuccess)
	if err != nil {
		t.Fatalf("ClaimExact: %v", err)
	}
	if outcome != ClaimExactClaimed {
		t.Fatalf("outcome = %q, want %q", outcome, ClaimExactClaimed)
	}
	if got.Status != "in_progress" {
		t.Fatalf("status = %q, want in_progress", got.Status)
	}
	if got.Assignee != "worker-9" {
		t.Fatalf("assignee = %q, want worker-9", got.Assignee)
	}
	gen := got.Metadata[beadmeta.ClaimGenerationMetadataKey]
	if gen != "1" {
		t.Fatalf("claim generation = %q, want %q", gen, "1")
	}
	// Onlooker fields untouched by onSuccess must survive the merge.
	if got.Metadata[beadmeta.RootBeadIDMetadataKey] != "root-77" {
		t.Fatalf("root bead id metadata clobbered: %q", got.Metadata[beadmeta.RootBeadIDMetadataKey])
	}
}

func TestClaimExact_PreconditionMismatchFailsClosedWithoutWrite(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)

	want := ClaimExactPreconditions{
		RoutedTo: strp("session-bravo"), // does not match "session-alpha"
	}
	onSuccess := beads.UpdateOpts{Assignee: strp("worker-9")}

	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, want, "", onSuccess)
	if err != nil {
		t.Fatalf("ClaimExact: %v", err)
	}
	if outcome != ClaimExactPreconditionFailed {
		t.Fatalf("outcome = %q, want %q", outcome, ClaimExactPreconditionFailed)
	}
	if got.Assignee != "" {
		t.Fatalf("assignee mutated on precondition failure: %q", got.Assignee)
	}
	if _, ok := got.Metadata[beadmeta.ClaimGenerationMetadataKey]; ok {
		t.Fatalf("claim generation written on precondition failure: %q", got.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

// TestClaimExact_EachPreconditionFieldMismatchesIndependently covers the three
// fields the original test suite left unexercised: a mismatch on any single
// field must fail closed on its own, not just when RoutedTo is wrong.
func TestClaimExact_EachPreconditionFieldMismatchesIndependently(t *testing.T) {
	cases := []struct {
		name string
		want ClaimExactPreconditions
	}{
		{"status", ClaimExactPreconditions{Status: strp("in_progress")}},
		{"routed_to", ClaimExactPreconditions{RoutedTo: strp("session-bravo")}},
		{"root_bead_id", ClaimExactPreconditions{RootBeadID: strp("root-99")}},
		{"continuation_group", ClaimExactPreconditions{ContinuationGroup: strp("cg-99")}},
		{"step_id", ClaimExactPreconditions{StepID: strp("test")}},
		{"assignee", ClaimExactPreconditions{Assignee: strp("old-worker")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			b := mustCreateExactClaimBead(t, store)

			got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, tc.want, "", beads.UpdateOpts{Assignee: strp("worker-9")})
			if err != nil {
				t.Fatalf("ClaimExact: %v", err)
			}
			if outcome != ClaimExactPreconditionFailed {
				t.Fatalf("outcome = %q, want %q", outcome, ClaimExactPreconditionFailed)
			}
			if got.Assignee != "" {
				t.Fatalf("assignee mutated on precondition failure: %q", got.Assignee)
			}
			if _, ok := got.Metadata[beadmeta.ClaimGenerationMetadataKey]; ok {
				t.Fatalf("claim generation written on precondition failure: %q", got.Metadata[beadmeta.ClaimGenerationMetadataKey])
			}
		})
	}
}

func TestClaimExact_ReservedGenerationKeyInOnSuccessIsRejected(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)

	onSuccess := beads.UpdateOpts{
		Assignee: strp("worker-9"),
		Metadata: map[string]string{beadmeta.ClaimGenerationMetadataKey: "999"},
	}

	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", onSuccess)
	if !errors.Is(err, ErrClaimGenerationReserved) {
		t.Fatalf("err = %v, want ErrClaimGenerationReserved", err)
	}
	if outcome != "" {
		t.Fatalf("outcome = %q, want empty on rejection", outcome)
	}
	if got.Assignee != "" {
		t.Fatalf("assignee mutated despite rejected call: %q", got.Assignee)
	}

	// Nothing was written: the bead in the store is untouched.
	fresh, getErr := store.Get(b.ID)
	if getErr != nil {
		t.Fatalf("get: %v", getErr)
	}
	if _, ok := fresh.Metadata[beadmeta.ClaimGenerationMetadataKey]; ok {
		t.Fatalf("claim generation written despite rejected call: %q", fresh.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

func TestClaimExact_NonPositiveStoredGenerationFailsClosed(t *testing.T) {
	for _, bad := range []string{"0", "-1", "not-a-number"} {
		t.Run(bad, func(t *testing.T) {
			store := beads.NewMemStore()
			b, err := store.Create(beads.Bead{
				Title:  "exact claim target",
				Type:   "task",
				Status: "open",
				Metadata: map[string]string{
					beadmeta.ClaimGenerationMetadataKey: bad,
				},
			})
			if err != nil {
				t.Fatalf("create bead: %v", err)
			}

			got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, bad, beads.UpdateOpts{Assignee: strp("worker-9")})
			if err == nil {
				t.Fatalf("expected an error for stored generation %q", bad)
			}
			if outcome != "" {
				t.Fatalf("outcome = %q, want empty on error", outcome)
			}
			if got.Assignee != "" {
				t.Fatalf("assignee mutated despite invalid generation: %q", got.Assignee)
			}
			if got.Metadata[beadmeta.ClaimGenerationMetadataKey] != bad {
				t.Fatalf("generation mutated: %q -> %q", bad, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
			}
		})
	}
}

func TestClaimExact_StaleGenerationFailsClosedWithoutFallback(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)

	first, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", beads.UpdateOpts{Assignee: strp("worker-1")})
	if err != nil || outcome != ClaimExactClaimed {
		t.Fatalf("setup claim failed: outcome=%q err=%v", outcome, err)
	}
	firstGen := first.Metadata[beadmeta.ClaimGenerationMetadataKey]
	if firstGen != "1" {
		t.Fatalf("first generation = %q, want 1", firstGen)
	}

	// Retry with the now-stale fromGeneration ("") instead of the current "1".
	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", beads.UpdateOpts{Assignee: strp("worker-2")})
	if err != nil {
		t.Fatalf("ClaimExact: %v", err)
	}
	if outcome != ClaimExactStale {
		t.Fatalf("outcome = %q, want %q", outcome, ClaimExactStale)
	}
	if got.Assignee != "worker-1" {
		t.Fatalf("stale claim must not overwrite the winner: assignee = %q", got.Assignee)
	}
	if got.Metadata[beadmeta.ClaimGenerationMetadataKey] != firstGen {
		t.Fatalf("stale claim bumped generation: %q -> %q", firstGen, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

// TestClaimExact_RetryAtLandedGenerationIsStaleNotReclaimed documents the
// deliberate tradeoff: ClaimExact cannot tell "I already won this" apart from
// "a different caller landed on the same next value", so a retry that finds
// its target generation already reached is always Stale, never a silent
// re-application of onSuccess. A caller doing crash recovery must inspect the
// returned bead itself (here: its own assignee survived) rather than lean on
// ClaimExact to re-apply effects.
func TestClaimExact_RetryAtLandedGenerationIsStaleNotReclaimed(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)

	onSuccess := beads.UpdateOpts{Assignee: strp("worker-1")}
	first, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", onSuccess)
	if err != nil || outcome != ClaimExactClaimed {
		t.Fatalf("setup claim failed: outcome=%q err=%v", outcome, err)
	}
	firstGen := first.Metadata[beadmeta.ClaimGenerationMetadataKey]

	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", onSuccess)
	if err != nil {
		t.Fatalf("ClaimExact retry: %v", err)
	}
	if outcome != ClaimExactStale {
		t.Fatalf("retry outcome = %q, want %q", outcome, ClaimExactStale)
	}
	if got.Metadata[beadmeta.ClaimGenerationMetadataKey] != firstGen {
		t.Fatalf("retry changed generation: %q -> %q", firstGen, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
	if got.Assignee != "worker-1" {
		t.Fatalf("assignee = %q, want worker-1 (the winning attempt's own effect, still visible)", got.Assignee)
	}
}

func TestClaimExact_UnsupportedStoreFailsClosedNoFallback(t *testing.T) {
	store := beads.NewMemStore()
	store.DisableConditionalWrites = true
	b := mustCreateExactClaimBead(t, store)

	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", beads.UpdateOpts{Assignee: strp("worker-9")})
	if err == nil {
		t.Fatal("expected an error when the store cannot support conditional writes")
	}
	if !beads.IsConditionalWriteUnsupported(err) {
		t.Fatalf("error = %v, want IsConditionalWriteUnsupported", err)
	}
	if outcome != "" {
		t.Fatalf("outcome = %q, want empty on error", outcome)
	}
	if got.Assignee != "" {
		t.Fatalf("assignee mutated despite unsupported store: %q", got.Assignee)
	}
}

func TestClaimExact_UnknownBeadReturnsError(t *testing.T) {
	store := beads.NewMemStore()
	_, _, err := ClaimExact(beadstest.GraphMolecule(store), "does-not-exist", ClaimExactPreconditions{}, "", beads.UpdateOpts{})
	if err == nil {
		t.Fatal("expected an error for an unknown bead id")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("error = %v, want wrapping beads.ErrNotFound", err)
	}
}

// TestClaimExact_ConcurrentExactClaimsExactlyOneWinner is the race regression
// this bead exists for: two scheduler-bound goroutines racing an exact claim
// on the same bead from the same observed generation must not both win.
func TestClaimExact_ConcurrentExactClaimsExactlyOneWinner(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)

	const attempts = 20
	var wg sync.WaitGroup
	claimed := make([]bool, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			assignee := "worker-" + strconv.Itoa(i)
			_, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, "", beads.UpdateOpts{Assignee: strp(assignee)})
			if err != nil {
				t.Errorf("attempt %d: ClaimExact: %v", i, err)
				return
			}
			claimed[i] = outcome == ClaimExactClaimed
		}(i)
	}
	wg.Wait()

	winners := 0
	for _, ok := range claimed {
		if ok {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("winners = %d, want exactly 1", winners)
	}

	final, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if final.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
		t.Fatalf("final generation = %q, want 1 (exactly one CAS should ever succeed from \"\")",
			final.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

// raceBeforeUpdateIfMatchStore wraps a *beads.MemStore and, on the first call
// to UpdateIfMatch for the watched bead, injects a second full claim (its own
// ClaimExact call, winning from the same fromGeneration this call observed)
// before letting the real caller's UpdateIfMatch proceed. It simulates a
// second, later claimant B racing in between this call's (A's) Get and its
// UpdateIfMatch.
type raceBeforeUpdateIfMatchStore struct {
	*beads.MemStore
	targetID     string
	racedFromGen string
	raced        bool
}

func (s *raceBeforeUpdateIfMatchStore) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	if !s.raced && id == s.targetID {
		s.raced = true
		_, outcome, err := ClaimExact(beadstest.GraphMolecule(s.MemStore), id, ClaimExactPreconditions{}, s.racedFromGen, beads.UpdateOpts{Assignee: strp("worker-B")})
		if err != nil {
			return fmt.Errorf("test setup: racer B claim: %w", err)
		}
		if outcome != ClaimExactClaimed {
			return fmt.Errorf("test setup: racer B claim did not win: %s", outcome)
		}
	}
	return s.MemStore.UpdateIfMatch(id, expectedRevision, opts)
}

// TestClaimExact_StaleWriterCannotOverwriteLaterWinnersEffects is the atomicity
// regression this fix exists for: a stale caller A observes fromGeneration,
// then before A's own UpdateIfMatch runs, a second caller B independently wins
// a full claim from that same fromGeneration (its ClaimExact call reads the
// bead, matches preconditions, and its own UpdateIfMatch commits first). A's
// UpdateIfMatch is fenced on the revision A observed at its own Get, so B's
// intervening commit must make A's write lose the fence (PreconditionFailed),
// not silently overwrite B's assignee/generation with A's stale effects.
func TestClaimExact_StaleWriterCannotOverwriteLaterWinnersEffects(t *testing.T) {
	inner := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, inner)

	racer := &raceBeforeUpdateIfMatchStore{
		MemStore:     inner,
		targetID:     b.ID,
		racedFromGen: "", // the generation both A and B observe before either writes
	}

	gotA, outcomeA, errA := ClaimExact(beadstest.GraphMolecule(racer), b.ID, ClaimExactPreconditions{}, "", beads.UpdateOpts{Assignee: strp("worker-A")})
	if errA != nil {
		t.Fatalf("ClaimExact (A): %v", errA)
	}
	if outcomeA != ClaimExactStale {
		t.Fatalf("A outcome = %q, want %q (B's commit must fence A out)", outcomeA, ClaimExactStale)
	}

	final, err := inner.Get(b.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if final.Assignee != "worker-B" {
		t.Fatalf("assignee = %q, want worker-B: A's stale write overwrote B's committed effects", final.Assignee)
	}
	if final.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
		t.Fatalf("generation = %q, want 1 (B's own advance, untouched by A)", final.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
	if gotA.Assignee != "worker-B" {
		t.Fatalf("A's returned bead assignee = %q, want worker-B (A must see B's committed state, not its own)", gotA.Assignee)
	}
}

func TestClaimExact_MaxInt64GenerationFailsClosed(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title:  "exact claim target",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.ClaimGenerationMetadataKey: strconv.FormatInt(math.MaxInt64, 10),
		},
	})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}

	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{}, strconv.FormatInt(math.MaxInt64, 10), beads.UpdateOpts{Assignee: strp("worker-9")})
	if err == nil {
		t.Fatal("expected an error advancing math.MaxInt64")
	}
	if outcome != "" {
		t.Fatalf("outcome = %q, want empty on error", outcome)
	}
	if got.Assignee != "" {
		t.Fatalf("assignee mutated despite overflow rejection: %q", got.Assignee)
	}
	if got.Metadata[beadmeta.ClaimGenerationMetadataKey] != strconv.FormatInt(math.MaxInt64, 10) {
		t.Fatalf("generation mutated: got %q", got.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

// TestClaimExact_MovedStepOrAssigneeIsRefused is the #8960 repro: a claim built
// from an observation whose step and assignee have since moved must be refused
// before any write, so the newer owner and step survive and no generation lands.
func TestClaimExact_MovedStepOrAssigneeIsRefused(t *testing.T) {
	store := beads.NewMemStore()
	observed, err := store.Create(beads.Bead{
		Title: "step", Type: "task", Status: "open", Assignee: "old-worker",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: "root-1",
			beadmeta.StepIDMetadataKey:     "build",
		},
	})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}
	if err := store.Update(observed.ID, beads.UpdateOpts{
		Assignee: strp("new-worker"),
		Metadata: map[string]string{beadmeta.StepIDMetadataKey: "test"},
	}); err != nil {
		t.Fatalf("moving the step: %v", err)
	}

	want, from := ObservedClaimPreconditions(observed)
	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), observed.ID, want, from,
		beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("old-worker")})
	if err != nil {
		t.Fatalf("ClaimExact: %v", err)
	}
	if outcome != ClaimExactPreconditionFailed {
		t.Fatalf("outcome = %q, want %q", outcome, ClaimExactPreconditionFailed)
	}
	current, err := store.Get(observed.ID)
	if err != nil {
		t.Fatalf("re-reading the bead: %v", err)
	}
	for _, b := range []beads.Bead{got, current} {
		if b.Assignee != "new-worker" || b.Metadata[beadmeta.StepIDMetadataKey] != "test" || b.Status != "open" {
			t.Fatalf("bead = status %q assignee %q step %q, want open new-worker test (unwritten)",
				b.Status, b.Assignee, b.Metadata[beadmeta.StepIDMetadataKey])
		}
		if gen, ok := b.Metadata[beadmeta.ClaimGenerationMetadataKey]; ok {
			t.Fatalf("claim generation %q written on a refused claim", gen)
		}
	}
}

// TestClaimExact_NilStepAndAssigneeAreDontCare keeps the nil-field contract for
// the two new preconditions: callers that do not set them claim as before.
func TestClaimExact_NilStepAndAssigneeAreDontCare(t *testing.T) {
	store := beads.NewMemStore()
	b := mustCreateExactClaimBead(t, store)
	if err := store.Update(b.ID, beads.UpdateOpts{Assignee: strp("someone"), Metadata: map[string]string{beadmeta.StepIDMetadataKey: "x"}}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	_, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{Status: strp("open")}, "",
		beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("worker-9")})
	if err != nil || outcome != ClaimExactClaimed {
		t.Fatalf("ClaimExact = (%q, %v), want claimed", outcome, err)
	}
}

// TestObservedClaimPreconditions_FencesObservedFields pins which observed facts
// fence a claim: absent keys fence absence and the generation comes back as
// the from-generation.
func TestObservedClaimPreconditions_FencesObservedFields(t *testing.T) {
	observed := beads.Bead{
		ID: "b-1", Status: "open", Assignee: "worker-1",
		Metadata: map[string]string{
			beadmeta.StepIDMetadataKey:          "build",
			beadmeta.RootBeadIDMetadataKey:      "root-1",
			beadmeta.ClaimGenerationMetadataKey: "4",
		},
	}
	want, from := ObservedClaimPreconditions(observed)
	if from != "4" {
		t.Fatalf("fromGeneration = %q, want 4", from)
	}
	checks := []struct {
		name string
		got  *string
		want string
	}{
		{"status", want.Status, "open"},
		{"assignee", want.Assignee, "worker-1"},
		{"step_id", want.StepID, "build"},
		{"root_bead_id", want.RootBeadID, "root-1"},
		{"routed_to", want.RoutedTo, ""},
		{"continuation_group", want.ContinuationGroup, ""},
	}
	for _, c := range checks {
		if c.got == nil {
			t.Fatalf("%s precondition is nil; an observed claim must fence every field", c.name)
		}
		if *c.got != c.want {
			t.Fatalf("%s precondition = %q, want %q", c.name, *c.got, c.want)
		}
	}
	if _, from := ObservedClaimPreconditions(beads.Bead{ID: "b-2", Status: "open"}); from != "" {
		t.Fatalf("fromGeneration for an unclaimed bead = %q, want empty", from)
	}
}

// guardOnlyClaimTarget is a store with no revision fence whose only conditional
// write is the status/assignee-guarded update, the shape of a released bd
// without --if-revision. beforeWrite runs between the claim's read and its
// guarded write. A non-nil afterWrite is the transport failure the guarded
// write reports once it has run, whether or not its guard let it commit.
type guardOnlyClaimTarget struct {
	store       *beads.MemStore
	beforeWrite func()
	afterWrite  error
	guarded     int
	// failReadsAfterWrite fails every read once a guarded write has landed.
	failReadsAfterWrite bool
}

func (g *guardOnlyClaimTarget) Get(id string) (beads.Bead, error) {
	if g.failReadsAfterWrite && g.guarded > 0 {
		return beads.Bead{}, errors.New("bd show: read tcp 127.0.0.1:3307: connection reset by peer")
	}
	return g.store.Get(id)
}

func (g *guardOnlyClaimTarget) UpdateIfMatch(string, int64, beads.UpdateOpts) error {
	return beads.ErrConditionalWriteUnsupported
}

func (g *guardOnlyClaimTarget) UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts beads.UpdateOpts) (bool, error) {
	if g.beforeWrite != nil {
		g.beforeWrite()
	}
	cur, err := g.store.Get(id)
	if err != nil {
		return false, err
	}
	if cur.Status != expectedStatus || cur.Assignee != expectedAssignee {
		return false, g.afterWrite
	}
	g.guarded++
	if err := g.store.Update(id, opts); err != nil {
		return false, err
	}
	if g.afterWrite != nil {
		return false, g.afterWrite
	}
	return true, nil
}

// TestClaimExact_AssignmentGuardTier pins which entry points take the
// status/assignee guard: ClaimExactOn and ClaimExact keep the revision-only
// contract and refuse a store without a revision fence, and only
// ClaimExactOrGuardedOn, the caller's explicit acceptance of the weaker fence,
// claims through the guard.
func TestClaimExact_AssignmentGuardTier(t *testing.T) {
	open := ClaimExactPreconditions{Status: strp("open"), Assignee: strp("")}
	onSuccess := beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("worker-9")}

	t.Run("ClaimExactOn refuses a store without a revision fence", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		target := &guardOnlyClaimTarget{store: store}

		got, outcome, err := ClaimExactOn(target, b.ID, open, "", onSuccess)
		if !beads.IsConditionalWriteUnsupported(err) || outcome != "" {
			t.Fatalf("ClaimExactOn = (%q, %v), want the unsupported error: the revision-only contract never takes the guard", outcome, err)
		}
		if target.guarded != 0 {
			t.Fatalf("guarded writes = %d, want 0", target.guarded)
		}
		stored, err := store.Get(b.ID)
		if err != nil {
			t.Fatalf("re-reading the bead: %v", err)
		}
		for _, bead := range []beads.Bead{got, stored} {
			if bead.Status != "open" || bead.Assignee != "" || bead.Metadata[beadmeta.ClaimGenerationMetadataKey] != "" {
				t.Fatalf("bead = status %q assignee %q generation %q, want it open, unassigned and unwritten",
					bead.Status, bead.Assignee, bead.Metadata[beadmeta.ClaimGenerationMetadataKey])
			}
		}
	})
	t.Run("guard-only store claims and writes the generation", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		target := &guardOnlyClaimTarget{store: store}

		got, outcome, err := ClaimExactOrGuardedOn(target, b.ID, open, "", onSuccess)
		if err != nil || outcome != ClaimExactClaimed {
			t.Fatalf("ClaimExactOrGuardedOn = (%q, %v), want claimed", outcome, err)
		}
		if target.guarded != 1 {
			t.Fatalf("guarded writes = %d, want 1", target.guarded)
		}
		if got.Assignee != "worker-9" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
			t.Fatalf("claimed = assignee %q generation %q, want worker-9 and 1", got.Assignee, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	})
	t.Run("assignee moved before the write is stale with no write", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		target := &guardOnlyClaimTarget{store: store, beforeWrite: func() {
			if err := store.Update(b.ID, beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("rival")}); err != nil {
				t.Fatalf("rival claim: %v", err)
			}
		}}

		got, outcome, err := ClaimExactOrGuardedOn(target, b.ID, open, "", onSuccess)
		if err != nil || outcome != ClaimExactStale {
			t.Fatalf("ClaimExactOrGuardedOn = (%q, %v), want stale", outcome, err)
		}
		if target.guarded != 0 || got.Assignee != "rival" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "" {
			t.Fatalf("guarded=%d assignee=%q generation=%q, want no write over the rival", target.guarded, got.Assignee, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	})
	t.Run("no status or assignee to guard on keeps the unsupported error", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		target := &guardOnlyClaimTarget{store: store}

		_, _, err := ClaimExactOrGuardedOn(target, b.ID, ClaimExactPreconditions{Status: strp("open")}, "", onSuccess)
		if !beads.IsConditionalWriteUnsupported(err) {
			t.Fatalf("error = %v, want conditional writes unsupported", err)
		}
		if target.guarded != 0 {
			t.Fatalf("guarded writes = %d, want 0", target.guarded)
		}
	})
}

// TestClaimExactOrGuardedOn_GuardFencesOnlyStatusAndAssignee pins what the
// assignment-guard tier does NOT promise, as its doc states: the step, route
// and generation are checked on the claim's read, not inside its write. A
// move of only those fields between the read and the guarded write, or a
// rival's claim and release in that window, does not refuse the claim. These
// rows fail the day a store gives the guard a stronger fence; that is the day
// to tighten the doc with them.
func TestClaimExactOrGuardedOn_GuardFencesOnlyStatusAndAssignee(t *testing.T) {
	onSuccess := beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("worker-9")}
	for _, tc := range []struct {
		name, key, moved string
	}{
		{name: "step moved after the read", key: beadmeta.StepIDMetadataKey, moved: "test"},
		{name: "route moved after the read", key: beadmeta.RoutedToMetadataKey, moved: "session-bravo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			observed := mustCreateExactClaimBead(t, store)
			want, from := ObservedClaimPreconditions(observed)
			target := &guardOnlyClaimTarget{store: store, beforeWrite: func() {
				if err := store.SetMetadata(observed.ID, tc.key, tc.moved); err != nil {
					t.Fatalf("moving %s: %v", tc.key, err)
				}
			}}

			got, outcome, err := ClaimExactOrGuardedOn(target, observed.ID, want, from, onSuccess)
			if err != nil || outcome != ClaimExactClaimed {
				t.Fatalf("ClaimExactOrGuardedOn = (%q, %v), want claimed: the guard does not fence %s", outcome, err, tc.key)
			}
			if got.Metadata[tc.key] != tc.moved || got.Assignee != "worker-9" {
				t.Fatalf("claimed bead = %s %q assignee %q, want the moved %q claimed by worker-9", tc.key, got.Metadata[tc.key], got.Assignee, tc.moved)
			}
		})
	}
	t.Run("a claim released in the window shares the generation", func(t *testing.T) {
		store := beads.NewMemStore()
		observed := mustCreateExactClaimBead(t, store)
		want, from := ObservedClaimPreconditions(observed)
		rivalGeneration := ""
		target := &guardOnlyClaimTarget{store: store, beforeWrite: func() {
			rival, outcome, err := ClaimExactOrGuardedOn(&guardOnlyClaimTarget{store: store}, observed.ID, want, from,
				beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("rival")})
			if err != nil || outcome != ClaimExactClaimed {
				t.Fatalf("rival claim = (%q, %v), want claimed", outcome, err)
			}
			rivalGeneration = rival.Metadata[beadmeta.ClaimGenerationMetadataKey]
			if err := store.Update(observed.ID, beads.UpdateOpts{Status: strp("open"), Assignee: strp("")}); err != nil {
				t.Fatalf("rival release: %v", err)
			}
		}}

		got, outcome, err := ClaimExactOrGuardedOn(target, observed.ID, want, from, onSuccess)
		if err != nil || outcome != ClaimExactClaimed {
			t.Fatalf("ClaimExactOrGuardedOn = (%q, %v), want claimed: the released bead matches the guard again", outcome, err)
		}
		if rivalGeneration != "1" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != rivalGeneration {
			t.Fatalf("generations = rival %q, this claim %q, want both 1: the guard does not fence the generation",
				rivalGeneration, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	})
}

// errConnectionReset is the ambiguous transport failure a fenced bd write
// reports when its connection drops: the write may or may not have committed.
var errConnectionReset = errors.New("bd update: read tcp 127.0.0.1:3307: connection reset by peer")

// unacknowledgedWriteTarget is a revision-fenced store whose claim write
// reports a transport failure after it has run. commit says whether the write
// committed before the failure; rival, when set, is another claimant whose
// claim landed instead; failReadsAfterWrite fails every read after the write.
type unacknowledgedWriteTarget struct {
	*beads.MemStore
	commit              bool
	rival               string
	failReadsAfterWrite bool
	wrote               bool
}

func (u *unacknowledgedWriteTarget) Get(id string) (beads.Bead, error) {
	if u.wrote && u.failReadsAfterWrite {
		return beads.Bead{}, errors.New("bd show: read tcp 127.0.0.1:3307: connection reset by peer")
	}
	return u.MemStore.Get(id)
}

func (u *unacknowledgedWriteTarget) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	u.wrote = true
	switch {
	case u.commit:
		if err := u.MemStore.UpdateIfMatch(id, expectedRevision, opts); err != nil {
			return err
		}
	case u.rival != "":
		rival := opts
		rival.Assignee = &u.rival
		if err := u.MemStore.UpdateIfMatch(id, expectedRevision, rival); err != nil {
			return err
		}
	}
	return errConnectionReset
}

// TestClaimExact_UnacknowledgedWriteIsSettledByReRead pins how a fenced claim
// write that fails without a refusal is decided on both tiers: the write may
// have committed, so the call re-reads the bead and reports the claim as won
// only when the bead carries every effect the write applies, and as an unknown
// outcome (ErrClaimOutcomeUnknown) when that re-read fails too.
func TestClaimExact_UnacknowledgedWriteIsSettledByReRead(t *testing.T) {
	onSuccess := beads.UpdateOpts{
		Status:   strp("in_progress"),
		Assignee: strp("worker-9"),
		Metadata: map[string]string{beadmeta.SessionIDMetadataKey: "sess-9"},
	}
	claimed := func(t *testing.T, got beads.Bead, outcome ClaimExactOutcome, err error) {
		t.Helper()
		if err != nil || outcome != ClaimExactClaimed {
			t.Fatalf("claim = (%q, %v), want claimed: the write committed before its transport failed", outcome, err)
		}
		if got.Status != "in_progress" || got.Assignee != "worker-9" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
			t.Fatalf("claimed bead = status %q assignee %q generation %q, want the committed claim",
				got.Status, got.Assignee, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	}
	notClaimed := func(t *testing.T, outcome ClaimExactOutcome, err error) {
		t.Helper()
		if !errors.Is(err, errConnectionReset) || outcome != "" {
			t.Fatalf("claim = (%q, %v), want the transport failure: the bead does not carry this claim", outcome, err)
		}
		if errors.Is(err, ErrClaimOutcomeUnknown) {
			t.Fatalf("error = %v, want no ErrClaimOutcomeUnknown: the re-read answered, so the claim is known not to have landed", err)
		}
	}
	outcomeUnknown := func(t *testing.T, observed, got beads.Bead, outcome ClaimExactOutcome, err error) {
		t.Helper()
		if !errors.Is(err, ErrClaimOutcomeUnknown) || !errors.Is(err, errConnectionReset) || outcome != "" {
			t.Fatalf("claim = (%q, %v), want ErrClaimOutcomeUnknown with the transport failure: the write may have landed and the re-read failed", outcome, err)
		}
		if errors.Is(err, ErrClaimReadbackFailed) {
			t.Fatalf("error = %v, want no ErrClaimReadbackFailed: nothing proves the write committed", err)
		}
		if got.ID != observed.ID || got.Status != "open" {
			t.Fatalf("returned bead = %+v, want the observation the claim was fenced to", got)
		}
	}

	t.Run("revision fence: committed write is claimed", func(t *testing.T) {
		target := &unacknowledgedWriteTarget{MemStore: beads.NewMemStore(), commit: true}
		b := mustCreateExactClaimBead(t, target.MemStore)
		want, from := ObservedClaimPreconditions(b)
		got, outcome, err := ClaimExactOn(target, b.ID, want, from, onSuccess)
		claimed(t, got, outcome, err)
	})
	t.Run("revision fence: write that never landed keeps the error", func(t *testing.T) {
		target := &unacknowledgedWriteTarget{MemStore: beads.NewMemStore()}
		b := mustCreateExactClaimBead(t, target.MemStore)
		want, from := ObservedClaimPreconditions(b)
		got, outcome, err := ClaimExactOn(target, b.ID, want, from, onSuccess)
		notClaimed(t, outcome, err)
		if got.Status != "open" || got.Assignee != "" {
			t.Fatalf("returned bead = status %q assignee %q, want the unwritten re-read", got.Status, got.Assignee)
		}
	})
	t.Run("revision fence: a rival's claim at the same generation is not this claim", func(t *testing.T) {
		target := &unacknowledgedWriteTarget{MemStore: beads.NewMemStore(), rival: "worker-2"}
		b := mustCreateExactClaimBead(t, target.MemStore)
		want, from := ObservedClaimPreconditions(b)
		got, outcome, err := ClaimExactOn(target, b.ID, want, from, onSuccess)
		notClaimed(t, outcome, err)
		if got.Assignee != "worker-2" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
			t.Fatalf("returned bead = assignee %q generation %q, want the rival's claim at generation 1", got.Assignee, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	})
	t.Run("revision fence: an unreadable bead leaves the outcome unknown", func(t *testing.T) {
		target := &unacknowledgedWriteTarget{MemStore: beads.NewMemStore(), commit: true, failReadsAfterWrite: true}
		b := mustCreateExactClaimBead(t, target.MemStore)
		want, from := ObservedClaimPreconditions(b)
		got, outcome, err := ClaimExactOn(target, b.ID, want, from, onSuccess)
		outcomeUnknown(t, b, got, outcome, err)
	})
	t.Run("assignment guard: committed write is claimed", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		want, from := ObservedClaimPreconditions(b)
		target := &guardOnlyClaimTarget{store: store, afterWrite: errConnectionReset}
		got, outcome, err := ClaimExactOrGuardedOn(target, b.ID, want, from, onSuccess)
		claimed(t, got, outcome, err)
	})
	t.Run("assignment guard: write the guard refused keeps the error", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		want, from := ObservedClaimPreconditions(b)
		target := &guardOnlyClaimTarget{store: store, afterWrite: errConnectionReset, beforeWrite: func() {
			if err := store.Update(b.ID, beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("worker-2")}); err != nil {
				t.Fatalf("rival claim: %v", err)
			}
		}}
		_, outcome, err := ClaimExactOrGuardedOn(target, b.ID, want, from, onSuccess)
		notClaimed(t, outcome, err)
		if target.guarded != 0 {
			t.Fatalf("guarded writes = %d, want 0 over the rival", target.guarded)
		}
	})
	t.Run("assignment guard: an unreadable bead leaves the outcome unknown", func(t *testing.T) {
		store := beads.NewMemStore()
		b := mustCreateExactClaimBead(t, store)
		want, from := ObservedClaimPreconditions(b)
		target := &guardOnlyClaimTarget{store: store, afterWrite: errConnectionReset, failReadsAfterWrite: true}
		got, outcome, err := ClaimExactOrGuardedOn(target, b.ID, want, from, onSuccess)
		outcomeUnknown(t, b, got, outcome, err)
		if target.guarded != 1 {
			t.Fatalf("guarded writes = %d, want the one write whose answer was lost", target.guarded)
		}
	})
}

// readbackFailingTarget is a ClaimTarget whose read fails once the claim write
// has committed: the pre-claim Get answers, the fenced update succeeds, and the
// post-claim re-read — the one that confirms the claim's final state — fails.
type readbackFailingTarget struct {
	bead beads.Bead
	// failReadsAfter is the number of Gets that answer; reads past it fail.
	failReadsAfter int
	reads          int
}

func (t *readbackFailingTarget) Get(string) (beads.Bead, error) {
	t.reads++
	if t.reads > t.failReadsAfter {
		return beads.Bead{}, errors.New("ledger readback: connection reset by peer")
	}
	return t.bead, nil
}

func (t *readbackFailingTarget) UpdateIfMatch(string, int64, beads.UpdateOpts) error {
	// The write committed; the bead it produced is gone from this target's view.
	t.bead = beads.Bead{}
	return nil
}

// TestClaimExact_ReadbackFailureWrapsSentinel pins the outcome contract of the
// one unrecoverable error a claim can hit: the fenced write committed, but the
// read that would confirm the claim's final state failed. That error must carry
// ErrClaimReadbackFailed so callers such as `gc hook --claim` stop terminally
// instead of retrying into a race with their own committed claim, and the
// returned bead must be the pre-write snapshot this call last held.
func TestClaimExact_ReadbackFailureWrapsSentinel(t *testing.T) {
	observed := beads.Bead{ID: "gcg-readback-1", Status: "open", Revision: 3}
	want, fromGeneration := ObservedClaimPreconditions(observed)
	target := &readbackFailingTarget{
		bead:           observed,
		failReadsAfter: 1,
	}

	inProgress := "in_progress"
	final, outcome, err := ClaimExactOn(target, observed.ID, want, fromGeneration,
		beads.UpdateOpts{Status: &inProgress, Assignee: strp("worker-9")})
	if err == nil {
		t.Fatal("ClaimExactOn err = nil, want the post-claim read failure wrapped")
	}
	if !errors.Is(err, ErrClaimReadbackFailed) {
		t.Fatalf("ClaimExactOn err = %v, want it to wrap ErrClaimReadbackFailed", err)
	}
	if errors.Is(err, ErrClaimOutcomeUnknown) {
		t.Fatalf("ClaimExactOn err = %v, want no ErrClaimOutcomeUnknown: the write committed, so the outcome is known", err)
	}
	if outcome != "" {
		t.Fatalf("outcome = %q, want empty: a readback failure is not a claim and not a refusal", outcome)
	}
	if final.ID != observed.ID || final.Status != "open" || final.Revision != 3 {
		t.Fatalf("returned bead = %+v, want the pre-write snapshot this call last held", final)
	}
}

// TestClaimExact_ConcurrentSameObservation is #8960's race at the primitive: two
// claimants build their fences from the SAME observation of an open, unassigned
// bead. Exactly one fenced write can commit the generation transition; the
// loser must be refused without writing, and the bead must end up owned by the
// winner at generation 1 with no trace of the loser.
func TestClaimExact_ConcurrentSameObservation(t *testing.T) {
	store := beads.NewMemStore()
	created, err := store.Create(beads.Bead{
		Title: "raced claim target",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.StepIDMetadataKey: "step-build",
		},
	})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}
	observed, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("observe bead: %v", err)
	}
	want, fromGeneration := ObservedClaimPreconditions(observed)

	const claimants = 2
	var wg sync.WaitGroup
	type result struct {
		actor   string
		outcome ClaimExactOutcome
		err     error
	}
	results := make(chan result, claimants)
	for i := range claimants {
		actor := fmt.Sprintf("worker-%d", i+1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			inProgress := "in_progress"
			_, outcome, err := ClaimExact(beadstest.GraphMolecule(store), observed.ID, want, fromGeneration,
				beads.UpdateOpts{Status: &inProgress, Assignee: &actor})
			results <- result{actor: actor, outcome: outcome, err: err}
		}()
	}
	wg.Wait()
	close(results)

	winners := 0
	winner := ""
	for r := range results {
		if r.err != nil {
			t.Fatalf("claim by %s errored: %v", r.actor, r.err)
		}
		switch r.outcome {
		case ClaimExactClaimed:
			winners++
			winner = r.actor
		case ClaimExactPreconditionFailed, ClaimExactStale:
			// The refused claimant: no write ran, nothing to assert beyond the
			// final state below.
		default:
			t.Fatalf("claim by %s outcome = %q, want a definitive claimed or refused verdict", r.actor, r.outcome)
		}
	}
	if winners != 1 {
		t.Fatalf("claims won = %d, want exactly one winner of the same observation", winners)
	}

	final, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("re-read claimed bead: %v", err)
	}
	if final.Status != "in_progress" || final.Assignee != winner {
		t.Fatalf("final bead = status %q assignee %q, want in_progress owned by the winner %q", final.Status, final.Assignee, winner)
	}
	if gen := final.Metadata[beadmeta.ClaimGenerationMetadataKey]; gen != "1" {
		t.Fatalf("claim generation = %q, want exactly one committed transition to 1", gen)
	}
}
