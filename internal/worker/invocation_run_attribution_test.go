package worker

import (
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/usage"
)

// A model fact is attributed to the run of the session's acting bead, and only
// when the invocation is recent enough for the pointer read now to be evidence
// about it. run_id and session_id stay the session on every fact, so the
// attribution never takes part in the dedup key. These tests drive the two
// telemetry seams against that contract.

// runAttributionFields is the attribution a model fact carries.
type runAttributionFields struct {
	runRootID string
	stepID    string
	formula   string
}

// seedStepRun is seedRun with a gc.step_id on the acting bead.
func seedStepRun(t *testing.T, store beads.Store, formula, stepID string) (root, step beads.Bead) {
	t.Helper()
	root, step = seedRun(t, store, formula)
	if err := store.SetMetadata(step.ID, beadmeta.StepIDMetadataKey, stepID); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}
	return root, step
}

func createBead(t *testing.T, store beads.Store, meta map[string]string) beads.Bead {
	t.Helper()
	b, err := store.Create(beads.Bead{Title: "bead", Metadata: meta})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return b
}

// wantAttributions checks the attribution of every recorded fact, in sink
// order, and the identity every fact carries whatever its attribution.
func (r *formulaRig) wantAttributions(want ...runAttributionFields) {
	r.t.Helper()
	facts := r.facts()
	if len(facts) != len(want) {
		r.t.Fatalf("facts = %d, want %d: %+v", len(facts), len(want), facts)
	}
	for i, f := range facts {
		got := runAttributionFields{runRootID: f.RunRootID, stepID: f.StepID, formula: f.FormulaName}
		if got != want[i] {
			r.t.Errorf("fact %d attribution = %+v, want %+v", i, got, want[i])
		}
		if f.RunID != r.sessionID || f.SessionID != r.sessionID {
			r.t.Errorf("fact %d run_id=%q session_id=%q, want both the session %q", i, f.RunID, f.SessionID, r.sessionID)
		}
		if f.IdentityVersion != usage.IdentityVersion {
			r.t.Errorf("fact %d identity_version = %d, want %d", i, f.IdentityVersion, usage.IdentityVersion)
		}
		if want := usage.ModelIdempotencyKey(r.sessionID, f.UpstreamReqID); f.IdempotencyKey != want {
			r.t.Errorf("fact %d idempotency_key = %q, want the session-scoped %q", i, f.IdempotencyKey, want)
		}
	}
}

// The truth table of one swept invocation: what the pointer names, what the
// acting bead and its root answer, and how old the invocation is.
func TestSweepModelAttributionTruthTable(t *testing.T) {
	boom := errors.New("backend unavailable")
	cases := []struct {
		name string
		// arrange seeds the beads, sets the pointer, and returns the wanted
		// attribution.
		arrange func(t *testing.T, rig *formulaRig, resolver *countingResolver) runAttributionFields
		// invokedAt is the invocation time relative to the sweep's clock.
		invokedAt func(now time.Time) time.Time
		wantWarns int
	}{
		{
			name: "fresh pointer at a resolvable acting bead",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				root, step := seedStepRun(t, rig.store, attrFormulaA, "implement")
				rig.point(step.ID)
				return runAttributionFields{root.ID, "implement", attrFormulaA}
			},
		},
		{
			name: "acting bead without a step id",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				root, step := seedRun(t, rig.store, attrFormulaA)
				rig.point(step.ID)
				return runAttributionFields{runRootID: root.ID, formula: attrFormulaA}
			},
		},
		{
			name: "acting bead with no chain keys is its own run root",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				b := createBead(t, rig.store, map[string]string{beadmeta.StepIDMetadataKey: "solo"})
				rig.point(b.ID)
				return runAttributionFields{runRootID: b.ID, stepID: "solo"}
			},
		},
		{
			name: "run root follows the shared run id chain",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				molecule := createBead(t, rig.store, map[string]string{beadmeta.FormulaNameMetadataKey: attrFormulaA})
				nesting := createBead(t, rig.store, map[string]string{beadmeta.FormulaNameMetadataKey: attrFormulaB})
				b := createBead(t, rig.store, map[string]string{
					beadmeta.MoleculeIDMetadataKey: molecule.ID,
					beadmeta.RootBeadIDMetadataKey: nesting.ID,
				})
				rig.point(b.ID)
				return runAttributionFields{runRootID: molecule.ID, formula: attrFormulaA}
			},
		},
		{
			name: "epic root keeps the run root and has no formula",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				epic := createBead(t, rig.store, nil)
				step := createBead(t, rig.store, map[string]string{
					beadmeta.RootBeadIDMetadataKey: epic.ID,
					beadmeta.StepIDMetadataKey:     "build",
				})
				rig.point(step.ID)
				return runAttributionFields{runRootID: epic.ID, stepID: "build"}
			},
		},
		{
			name: "purged run root empties only the formula",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				step := createBead(t, rig.store, map[string]string{
					beadmeta.RootBeadIDMetadataKey: "vanished-root",
					beadmeta.StepIDMetadataKey:     "build",
				})
				rig.point(step.ID)
				return runAttributionFields{runRootID: "vanished-root", stepID: "build"}
			},
		},
		{
			name: "unreadable run root empties only the formula and warns once",
			arrange: func(t *testing.T, rig *formulaRig, resolver *countingResolver) runAttributionFields {
				root, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				resolver.failWith(root.ID, boom)
				rig.point(step.ID)
				return runAttributionFields{runRootID: root.ID, stepID: "build"}
			},
			wantWarns: 1,
		},
		{
			name: "closed acting bead still attributes",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				root, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				rig.point(step.ID)
				if err := rig.store.Close(step.ID); err != nil {
					t.Fatal(err)
				}
				return runAttributionFields{root.ID, "build", attrFormulaA}
			},
		},
		{
			name: "acting bead not found is empty and quiet",
			arrange: func(_ *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				rig.point("gone-1")
				return runAttributionFields{}
			},
		},
		{
			name: "acting bead read error is empty and warns once",
			arrange: func(t *testing.T, rig *formulaRig, resolver *countingResolver) runAttributionFields {
				_, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				resolver.failWith(step.ID, boom)
				rig.point(step.ID)
				return runAttributionFields{}
			},
			wantWarns: 1,
		},
		{
			name: "no pointer is empty",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				seedStepRun(t, rig.store, attrFormulaA, "build")
				return runAttributionFields{}
			},
		},
		{
			name: "invocation exactly at the freshness window attributes",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				root, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				rig.point(step.ID)
				return runAttributionFields{root.ID, "build", attrFormulaA}
			},
			invokedAt: func(now time.Time) time.Time { return now.Add(-AttributionFreshnessWindow) },
		},
		{
			name: "invocation older than the freshness window is empty",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				_, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				rig.point(step.ID)
				return runAttributionFields{}
			},
			invokedAt: func(now time.Time) time.Time { return now.Add(-AttributionFreshnessWindow - time.Nanosecond) },
		},
		{
			name: "invocation stamped after the sweep clock attributes",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				root, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				rig.point(step.ID)
				return runAttributionFields{root.ID, "build", attrFormulaA}
			},
			invokedAt: func(now time.Time) time.Time { return now.Add(time.Second) },
		},
		{
			name: "invocation without a timestamp is empty",
			arrange: func(t *testing.T, rig *formulaRig, _ *countingResolver) runAttributionFields {
				_, step := seedStepRun(t, rig.store, attrFormulaA, "build")
				rig.point(step.ID)
				return runAttributionFields{}
			},
			invokedAt: func(time.Time) time.Time { return time.Time{} },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			var resolver *countingResolver
			rig := newFormulaRig(t, FactoryConfig{ResolveBead: func(id string) (beads.Bead, error) {
				return resolver.get(id)
			}})
			resolver = newCountingResolver(rig.store)
			want := tc.arrange(t, rig, resolver)
			invokedAt := rig.now
			if tc.invokedAt != nil {
				invokedAt = tc.invokedAt(rig.now)
			}
			rig.addUsageAt("msg-1", invokedAt)
			rig.addUsageAt("msg-2", invokedAt)
			if got := rig.sweep(); got != 2 {
				t.Fatalf("emitted = %d, want 2: attribution must never drop a fact", got)
			}
			rig.wantAttributions(want, want)
			if warns := logs.warningsMentioning("usage attribution"); len(warns) != tc.wantWarns {
				t.Fatalf("warnings = %d, want %d: %q", len(warns), tc.wantWarns, warns)
			}
		})
	}
}

// A long-lived named session serves run A and then run B: one session id, two
// run roots, and the session-scoped key on both.
func TestSweepPointerMoveAttributesEachRunUnderOneSession(t *testing.T) {
	rig := newFormulaRig(t, FactoryConfig{FormulaMemo: NewFormulaNameMemo()})
	rootA, stepA := seedStepRun(t, rig.store, attrFormulaA, "design")
	rootB, stepB := seedStepRun(t, rig.store, attrFormulaB, "review")

	rig.point(stepA.ID)
	rig.addUsage("msg-1")
	rig.sweep()
	rig.point(stepB.ID)
	rig.addUsage("msg-2")
	rig.sweep()

	rig.wantAttributions(
		runAttributionFields{rootA.ID, "design", attrFormulaA},
		runAttributionFields{rootB.ID, "review", attrFormulaB},
	)
}

// A work bead keeps its id when a sling burns its molecule and attaches another,
// so usage recorded afterwards belongs to the new run even though the pointer
// and a long-lived memo are unchanged.
func TestReslungBeadIsAttributedToItsNewRun(t *testing.T) {
	seams := map[string]func(*formulaRig){
		"sweep":     func(r *formulaRig) { r.sweep() },
		"prompt op": func(r *formulaRig) { r.message() },
	}
	attach := func(t *testing.T, store beads.Store, beadID, moleculeID string) {
		t.Helper()
		if err := store.SetMetadata(beadID, beadmeta.MoleculeIDMetadataKey, moleculeID); err != nil {
			t.Fatalf("SetMetadata: %v", err)
		}
	}
	for name, record := range seams {
		t.Run(name+"/molecule replaced", func(t *testing.T) {
			rig := newFormulaRig(t, FactoryConfig{FormulaMemo: NewFormulaNameMemo()})
			molA := createBead(t, rig.store, map[string]string{beadmeta.FormulaNameMetadataKey: attrFormulaA})
			molB := createBead(t, rig.store, map[string]string{beadmeta.FormulaNameMetadataKey: attrFormulaB})
			work := createBead(t, rig.store, map[string]string{beadmeta.MoleculeIDMetadataKey: molA.ID})
			rig.point(work.ID)
			rig.addUsage("msg-1")
			record(rig)

			attach(t, rig.store, work.ID, molB.ID)
			rig.addUsage("msg-2")
			record(rig)

			rig.wantAttributions(
				runAttributionFields{runRootID: molA.ID, formula: attrFormulaA},
				runAttributionFields{runRootID: molB.ID, formula: attrFormulaB},
			)
		})
		t.Run(name+"/molecule attached later", func(t *testing.T) {
			rig := newFormulaRig(t, FactoryConfig{FormulaMemo: NewFormulaNameMemo()})
			mol := createBead(t, rig.store, map[string]string{beadmeta.FormulaNameMetadataKey: attrFormulaA})
			work := createBead(t, rig.store, nil)
			rig.point(work.ID)
			rig.addUsage("msg-1")
			record(rig)

			attach(t, rig.store, work.ID, mol.ID)
			rig.addUsage("msg-2")
			record(rig)

			rig.wantAttributions(
				runAttributionFields{runRootID: work.ID},
				runAttributionFields{runRootID: mol.ID, formula: attrFormulaA},
			)
		})
	}
}

// A pool slot has no processing pointer: the trigger bead the controller bound
// it to attributes it.
func TestSweepPoolSessionAttributesThroughTheTriggerBead(t *testing.T) {
	rig := newFormulaRig(t, FactoryConfig{})
	root, step := seedStepRun(t, rig.store, attrFormulaA, "build")
	rig.addUsage("msg-1")
	rig.sweepWith(map[string]string{beadmeta.TriggerBeadIDMetadataKey: step.ID})
	rig.wantAttributions(runAttributionFields{root.ID, "build", attrFormulaA})
}

// A backlog recorded late must not be stamped with where the session is now:
// only the invocations inside the window take the pointer.
func TestSweepStaleBacklogIsNotStampedWithTheCurrentPointer(t *testing.T) {
	rig := newFormulaRig(t, FactoryConfig{})
	root, step := seedStepRun(t, rig.store, attrFormulaB, "review")
	rig.addUsageAt("msg-1", rig.now.Add(-time.Hour))
	rig.addUsageAt("msg-2", rig.now.Add(-3*time.Minute))
	rig.addUsageAt("msg-3", rig.now.Add(-10*time.Second))
	rig.point(step.ID)
	if got := rig.sweep(); got != 3 {
		t.Fatalf("emitted = %d, want 3", got)
	}
	rig.wantAttributions(
		runAttributionFields{},
		runAttributionFields{},
		runAttributionFields{root.ID, "review", attrFormulaB},
	)
}

// The pointer is resolved only when some invocation can use it.
func TestSweepWhollyStaleBatchReadsNoBead(t *testing.T) {
	backend := beads.NewMemStore()
	resolver := newCountingResolver(backend)
	rig := newFormulaRig(t, FactoryConfig{ResolveBead: resolver.get})
	_, step := seedStepRun(t, backend, attrFormulaA, "build")
	rig.point(step.ID)
	rig.addUsageAt("msg-1", rig.now.Add(-time.Hour))
	rig.sweep()
	if got := resolver.count(); got != 0 {
		t.Fatalf("reads for a wholly stale batch = %d, want 0", got)
	}
	rig.wantAttributions(runAttributionFields{})
}

// Run chain keys on the SESSION bead say nothing about which run an invocation
// served: without an acting bead the fact is unattributed and still session
// keyed.
func TestSweepSessionBeadRunKeysAreNotAttribution(t *testing.T) {
	rig := newFormulaRig(t, FactoryConfig{})
	rig.addUsage("msg-1")
	rig.sweepWith(map[string]string{
		"workflow_id":                  "workflow-A",
		beadmeta.MoleculeIDMetadataKey: "molecule-B",
		beadmeta.RootBeadIDMetadataKey: "root-C",
		beadmeta.StepIDMetadataKey:     "session-step",
	})
	rig.wantAttributions(runAttributionFields{})
}

// The prompt-op seam applies the same rules as the sweep. Its first pass
// records only the newest invocation, so a first prompt sets the cursor and the
// second sees a stale and a fresh invocation together.
func TestMessageAttributesOnlyFreshInvocations(t *testing.T) {
	rig := newFormulaRig(t, FactoryConfig{})
	root, step := seedStepRun(t, rig.store, attrFormulaA, "build")
	rig.point(step.ID)
	rig.addUsage("msg-1")
	rig.message()
	rig.addUsageAt("msg-2", rig.now.Add(-time.Hour))
	rig.addUsage("msg-3")
	rig.message()
	attributed := runAttributionFields{root.ID, "build", attrFormulaA}
	rig.wantAttributions(attributed, runAttributionFields{}, attributed)
}
