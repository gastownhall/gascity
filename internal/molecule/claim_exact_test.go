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

// TestClaimExact_EachPreconditionFieldMismatchesIndependently covers every
// precondition field one at a time: a mismatch on any single field must fail
// closed on its own, not just when RoutedTo is wrong. The minted bead carries
// no gc.step_id and no assignee, so the step_id and assignee rows fence the
// absence of exactly those facts.
func TestClaimExact_EachPreconditionFieldMismatchesIndependently(t *testing.T) {
	cases := []struct {
		name string
		want ClaimExactPreconditions
	}{
		{"status", ClaimExactPreconditions{Status: strp("in_progress")}},
		{"routed_to", ClaimExactPreconditions{RoutedTo: strp("session-bravo")}},
		{"root_bead_id", ClaimExactPreconditions{RootBeadID: strp("root-99")}},
		{"continuation_group", ClaimExactPreconditions{ContinuationGroup: strp("cg-99")}},
		{"step_id", ClaimExactPreconditions{StepID: strp("deploy")}},
		{"assignee", ClaimExactPreconditions{Assignee: strp("interloper")}},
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

// TestClaimExact_MovedStepOrAssigneeIsRefused is the #8960 repro: a bead
// observed at assignee old-worker and gc.step_id=build that moved to
// new-worker / gc.step_id=test before the claim must be refused before any
// write.
func TestClaimExact_MovedStepOrAssigneeIsRefused(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title: "step", Type: "task", Status: "open", Assignee: "old-worker",
		Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "root-1", beadmeta.StepIDMetadataKey: "build"},
	})
	if err != nil {
		t.Fatal(err)
	}
	observed := b
	if err := store.Update(b.ID, beads.UpdateOpts{Assignee: strp("new-worker"), Metadata: map[string]string{beadmeta.StepIDMetadataKey: "test"}}); err != nil {
		t.Fatal(err)
	}
	want, fromGeneration := ObservedClaimPreconditions(observed)
	if fromGeneration != "" {
		t.Fatalf("observed generation = %q, want the empty generation the bead was created with", fromGeneration)
	}
	_, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, want, fromGeneration,
		beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("old-worker")})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != ClaimExactPreconditionFailed {
		t.Fatalf("outcome = %q, want precondition_failed: the claim landed on a stale observation", outcome)
	}
	final, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.Assignee != "new-worker" || final.Metadata[beadmeta.StepIDMetadataKey] != "test" {
		t.Fatalf("stale claim mutated the bead: assignee=%q step=%q", final.Assignee, final.Metadata[beadmeta.StepIDMetadataKey])
	}
	if final.Metadata[beadmeta.ClaimGenerationMetadataKey] != "" {
		t.Fatalf("stale claim wrote a generation: %q", final.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

// TestObservedClaimPreconditions_FencesObservedFields pins the derivation: the
// fence covers status, assignee, step, root, route and continuation group of
// exactly the observation (an absent key fences absence), and the observed
// generation comes back as the claim's starting generation.
func TestObservedClaimPreconditions_FencesObservedFields(t *testing.T) {
	observed := beads.Bead{
		Status:   "open",
		Assignee: "worker-1",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:        "root-9",
			beadmeta.RoutedToMetadataKey:          "lane-2",
			beadmeta.ContinuationGroupMetadataKey: "cg-3",
			beadmeta.StepIDMetadataKey:            "build",
			beadmeta.ClaimGenerationMetadataKey:   "4",
		},
	}
	want, fromGeneration := ObservedClaimPreconditions(observed)
	for name, field := range map[string]*string{
		"status":             want.Status,
		"assignee":           want.Assignee,
		"root_bead_id":       want.RootBeadID,
		"routed_to":          want.RoutedTo,
		"continuation_group": want.ContinuationGroup,
		"step_id":            want.StepID,
	} {
		if field == nil {
			t.Fatalf("%s precondition = nil, want the observed value fenced", name)
		}
	}
	if *want.Status != "open" || *want.Assignee != "worker-1" || *want.RootBeadID != "root-9" ||
		*want.RoutedTo != "lane-2" || *want.ContinuationGroup != "cg-3" || *want.StepID != "build" {
		t.Fatalf("fence = %+v, want the observed field values", want)
	}
	if fromGeneration != "4" {
		t.Fatalf("fromGeneration = %q, want the observed generation", fromGeneration)
	}

	// An absent metadata key fences absence: a bead whose route moved in after
	// a bare observation is refused, not claimed with the new route.
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title: "routed after the read", Type: "task", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "lane-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	absentWant, _ := ObservedClaimPreconditions(beads.Bead{Status: "open"})
	if absentWant.RoutedTo == nil || *absentWant.RoutedTo != "" {
		t.Fatalf("absent routed_to fenced as %v, want an empty-string fence", absentWant.RoutedTo)
	}
	if _, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, absentWant, "", beads.UpdateOpts{Assignee: strp("worker-9")}); err != nil || outcome != ClaimExactPreconditionFailed {
		t.Fatalf("claim of a bead that gained a route after the observation = (%s, %v), want precondition_failed without error", outcome, err)
	}
}

// TestClaimExact_NewPreconditionFieldsNilKeepDontCare pins the don't-care
// contract the new fields inherit: nil StepID and nil Assignee keep today's
// behavior over a bead whose step and assignee the caller never observed.
func TestClaimExact_NewPreconditionFieldsNilKeepDontCare(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title: "step", Type: "task", Status: "open", Assignee: "someone-else",
		Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "root-1", beadmeta.StepIDMetadataKey: "build"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, outcome, err := ClaimExact(beadstest.GraphMolecule(store), b.ID, ClaimExactPreconditions{Status: strp("open"), RootBeadID: strp("root-1")}, "",
		beads.UpdateOpts{Status: strp("in_progress"), Assignee: strp("worker-9")})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != ClaimExactClaimed {
		t.Fatalf("outcome = %q, want claimed: nil step/assignee preconditions must keep the don't-care behavior", outcome)
	}
	if got.Assignee != "worker-9" {
		t.Fatalf("claim did not apply its effects: assignee = %q", got.Assignee)
	}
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

// guardedClaimCall records one assignment-guarded write a target applied.
type guardedClaimCall struct {
	id, status, assignee string
	opts                 beads.UpdateOpts
}

// assignmentGuardedClaimTarget is a ClaimTarget whose revision fence is
// unavailable — the shape of a bd behind BdStore that lacks --if-revision —
// but whose assignment guard applies writes only while the observed status and
// assignee still hold. reject makes every guard write lose, the way a rival
// claimant that took the bead between the read and the write does.
type assignmentGuardedClaimTarget struct {
	bead          beads.Bead
	reject        bool
	revisionCalls int
	guardCalls    []guardedClaimCall
}

func (t *assignmentGuardedClaimTarget) Get(id string) (beads.Bead, error) {
	if id != t.bead.ID {
		return beads.Bead{}, fmt.Errorf("get %q: %w", id, beads.ErrNotFound)
	}
	return t.bead, nil
}

func (t *assignmentGuardedClaimTarget) UpdateIfMatch(_ string, _ int64, _ beads.UpdateOpts) error {
	t.revisionCalls++
	return beads.ErrConditionalWriteUnsupported
}

func (t *assignmentGuardedClaimTarget) UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts beads.UpdateOpts) (bool, error) {
	t.guardCalls = append(t.guardCalls, guardedClaimCall{id: id, status: expectedStatus, assignee: expectedAssignee, opts: opts})
	if t.reject {
		return false, nil
	}
	if expectedStatus != t.bead.Status || expectedAssignee != t.bead.Assignee {
		return false, nil
	}
	if opts.Status != nil {
		t.bead.Status = *opts.Status
	}
	if opts.Assignee != nil {
		t.bead.Assignee = *opts.Assignee
	}
	for k, v := range opts.Metadata {
		if t.bead.Metadata == nil {
			t.bead.Metadata = map[string]string{}
		}
		t.bead.Metadata[k] = v
	}
	t.bead.Revision++
	return true, nil
}

// revisionOnlyClaimTarget answers the unsupported sentinel and carries NO
// assignment guard, so neither tier can fence a write.
type revisionOnlyClaimTarget struct {
	bead          beads.Bead
	revisionCalls int
}

func (t *revisionOnlyClaimTarget) Get(id string) (beads.Bead, error) {
	if id != t.bead.ID {
		return beads.Bead{}, fmt.Errorf("get %q: %w", id, beads.ErrNotFound)
	}
	return t.bead, nil
}

func (t *revisionOnlyClaimTarget) UpdateIfMatch(_ string, _ int64, _ beads.UpdateOpts) error {
	t.revisionCalls++
	return beads.ErrConditionalWriteUnsupported
}

// TestClaimExact_AssignmentGuardTier pins the second-tier fence (#8960): a
// claim store whose backend cannot fence on revision (released bd, which has
// no --if-revision) but can guard on status and assignee (--if-status /
// --if-assignee) still claims — with the same effects, generation included, in
// the one guarded write — and a store with neither capability still fails
// closed.
func TestClaimExact_AssignmentGuardTier(t *testing.T) {
	t.Run("guarded claim applies the effects with the generation in one write", func(t *testing.T) {
		target := &assignmentGuardedClaimTarget{bead: beads.Bead{
			ID:     "work-1",
			Status: "open",
			Metadata: map[string]string{
				beadmeta.RootBeadIDMetadataKey: "root-1",
				beadmeta.StepIDMetadataKey:     "build",
			},
		}}
		inProgress := "in_progress"
		got, outcome, err := ClaimExactOn(target, "work-1",
			ClaimExactPreconditions{
				Status:     strp("open"),
				Assignee:   strp(""),
				RootBeadID: strp("root-1"),
				StepID:     strp("build"),
			}, "",
			beads.UpdateOpts{Status: &inProgress, Assignee: strp("worker-1"), Metadata: map[string]string{"gc.session_id": "sess-1"}})
		if err != nil || outcome != ClaimExactClaimed {
			t.Fatalf("ClaimExactOn = outcome %q err %v, want claimed/nil", outcome, err)
		}
		if target.revisionCalls != 1 {
			t.Fatalf("revision-fenced writes attempted = %d, want exactly 1 (the refused first tier)", target.revisionCalls)
		}
		if len(target.guardCalls) != 1 {
			t.Fatalf("guarded writes = %d, want exactly 1", len(target.guardCalls))
		}
		call := target.guardCalls[0]
		if call.id != "work-1" || call.status != "open" || call.assignee != "" {
			t.Fatalf("guard = id %q status %q assignee %q, want the observed open/empty pair", call.id, call.status, call.assignee)
		}
		if gen := call.opts.Metadata[beadmeta.ClaimGenerationMetadataKey]; gen != "1" {
			t.Fatalf("guarded write generation = %q, want the fence's own next generation 1", gen)
		}
		if got.Status != "in_progress" || got.Assignee != "worker-1" {
			t.Fatalf("claimed bead = %q/%q, want in_progress/worker-1", got.Status, got.Assignee)
		}
		if got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
			t.Fatalf("claimed bead generation = %q, want 1", got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	})

	t.Run("a lost guard is stale, not an error", func(t *testing.T) {
		target := &assignmentGuardedClaimTarget{bead: beads.Bead{ID: "work-1", Status: "open"}, reject: true}
		inProgress := "in_progress"
		_, outcome, err := ClaimExactOn(target, "work-1",
			ClaimExactPreconditions{Status: strp("open"), Assignee: strp("")}, "",
			beads.UpdateOpts{Status: &inProgress, Assignee: strp("worker-1")})
		if err != nil {
			t.Fatalf("ClaimExactOn: %v", err)
		}
		if outcome != ClaimExactStale {
			t.Fatalf("outcome = %q, want %q for a guard the bead no longer satisfies", outcome, ClaimExactStale)
		}
		if target.bead.Status != "open" || target.bead.Assignee != "" {
			t.Fatalf("lost guard mutated the bead: %q/%q", target.bead.Status, target.bead.Assignee)
		}
	})

	t.Run("a store with no guard fails closed", func(t *testing.T) {
		target := &revisionOnlyClaimTarget{bead: beads.Bead{ID: "work-1", Status: "open"}}
		inProgress := "in_progress"
		_, outcome, err := ClaimExactOn(target, "work-1",
			ClaimExactPreconditions{Status: strp("open"), Assignee: strp("")}, "",
			beads.UpdateOpts{Status: &inProgress, Assignee: strp("worker-1")})
		if err == nil {
			t.Fatal("expected an error when the store can neither fence nor guard")
		}
		if !beads.IsConditionalWriteUnsupported(err) {
			t.Fatalf("error = %v, want the conditional-write-unsupported sentinel", err)
		}
		if outcome != "" {
			t.Fatalf("outcome = %q, want empty on error", outcome)
		}
		if target.bead.Status != "open" {
			t.Fatalf("bead mutated despite no conditional write: %q", target.bead.Status)
		}
	})

	t.Run("a fence that does not pin status and assignee never uses the guard", func(t *testing.T) {
		target := &assignmentGuardedClaimTarget{bead: beads.Bead{ID: "work-1", Status: "open"}}
		_, outcome, err := ClaimExactOn(target, "work-1",
			ClaimExactPreconditions{Assignee: strp("")}, "",
			beads.UpdateOpts{Assignee: strp("worker-1")})
		if err == nil {
			t.Fatal("expected an error: the assignment guard cannot express a don't-care status")
		}
		if !beads.IsConditionalWriteUnsupported(err) {
			t.Fatalf("error = %v, want the conditional-write-unsupported sentinel", err)
		}
		if outcome != "" {
			t.Fatalf("outcome = %q, want empty on error", outcome)
		}
		if len(target.guardCalls) != 0 {
			t.Fatalf("guarded writes = %d, want none: the guard cannot fence what the claim did not observe", len(target.guardCalls))
		}
	})
}
