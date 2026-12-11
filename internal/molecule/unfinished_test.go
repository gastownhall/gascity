package molecule

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

const unfinishedTestKey = "graphv2-root:test"

// unfinishedChain is a keyed graph.v2 root with one ordinary step, created
// healthy; tests fence parts of it to model a killed instantiation.
type unfinishedChain struct {
	store  *beads.MemStore
	rootID string
	stepID string
}

func newUnfinishedChain(t *testing.T) unfinishedChain {
	t.Helper()
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{
		beadmeta.Graphv2RootKeyMetadataKey:  unfinishedTestKey,
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	step, err := store.Create(beads.Bead{Title: "step", Type: "task", Assignee: "rig/worker", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.RoutedToMetadataKey:   "rig/worker",
	}})
	if err != nil {
		t.Fatal(err)
	}
	return unfinishedChain{store: store, rootID: root.ID, stepID: step.ID}
}

func (c unfinishedChain) target() beads.MoleculeTarget {
	return beadstest.GraphMolecule(c.store)
}

func (c unfinishedChain) recover() error {
	return RecoverKeyedRoots(c.target(), beadmeta.Graphv2RootKeyMetadataKey, unfinishedTestKey, beads.WithBothTiers)
}

func (c unfinishedChain) get(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := c.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRecoverKeyedRootsLeavesAttachOwnedFencedBeadsUntouched (#6179 AC-5): an
// attached sub-DAG shares the root's gc.root_bead_id but has its own recovery,
// so a fenced bead owned by an attach does not make a healthy root unfinished
// and is never written by the keyed pass.
func TestRecoverKeyedRootsLeavesAttachOwnedFencedBeadsUntouched(t *testing.T) {
	for _, ownerKey := range []string{
		beadmeta.AttachRootIDMetadataKey,
		beadmeta.IdempotencyKeyMetadataKey,
		"idempotency_key",
	} {
		t.Run(ownerKey, func(t *testing.T) {
			c := newUnfinishedChain(t)
			attached, err := c.store.Create(beads.Bead{Title: "attached", Type: "task", Assignee: "rig/other", Metadata: map[string]string{
				beadmeta.RootBeadIDMetadataKey: c.rootID,
				ownerKey:                       "attach-owner",
			}})
			if err != nil {
				t.Fatal(err)
			}
			beadstest.FenceAsUnfinishedInstantiation(t, c.store, attached.ID)
			before := map[string]beads.Bead{}
			for _, id := range []string{c.rootID, c.stepID, attached.ID} {
				before[id] = c.get(t, id)
			}

			unfinished, err := FindUnfinishedInstantiation(c.target(), before[c.rootID])
			if err != nil {
				t.Fatal(err)
			}
			if unfinished != nil {
				t.Fatalf("FindUnfinishedInstantiation = %+v, want nil for a healthy root whose only fenced bead is attach-owned", unfinished)
			}
			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots: %v", err)
			}
			for id, want := range before {
				if got := c.get(t, id); !reflect.DeepEqual(got, want) {
					t.Fatalf("bead %s was written by the keyed pass:\n got  %+v\n want %+v", id, got, want)
				}
			}
		})
	}
}

var errInjectedRecoveryWrite = errors.New("injected store failure")

// recoveryWriteFailingStore refuses one kind of recovery write while armed.
type recoveryWriteFailingStore struct {
	beads.Store
	failUpdate, failStamp, failClose bool
}

func (s *recoveryWriteFailingStore) Update(id string, opts beads.UpdateOpts) error {
	if s.failUpdate {
		return errInjectedRecoveryWrite
	}
	return s.Store.Update(id, opts)
}

func (s *recoveryWriteFailingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if s.failStamp {
		return errInjectedRecoveryWrite
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *recoveryWriteFailingStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	if s.failClose {
		return 0, errInjectedRecoveryWrite
	}
	return s.Store.CloseAll(ids, metadata)
}

// TestRecoverKeyedRootsSurfacesStoreFailuresAndConverges (#6179 AC-6): a
// refused resume, stamp or close is returned wrapped and naming the root, and
// a rerun against a healthy store finishes the same recovery.
func TestRecoverKeyedRootsSurfacesStoreFailuresAndConverges(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fenceRoot bool
		arm       func(*recoveryWriteFailingStore)
	}{
		{name: "resume update refused", fenceRoot: false, arm: func(s *recoveryWriteFailingStore) { s.failUpdate = true }},
		{name: "abandoned stamp refused", fenceRoot: true, arm: func(s *recoveryWriteFailingStore) { s.failStamp = true }},
		{name: "abandoned close refused", fenceRoot: true, arm: func(s *recoveryWriteFailingStore) { s.failClose = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUnfinishedChain(t)
			if tc.fenceRoot {
				beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.rootID)
			}
			beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.stepID)
			failing := &recoveryWriteFailingStore{Store: c.store}
			tc.arm(failing)

			err := RecoverKeyedRoots(beadstest.GraphMolecule(failing), beadmeta.Graphv2RootKeyMetadataKey, unfinishedTestKey, beads.WithBothTiers)
			if !errors.Is(err, errInjectedRecoveryWrite) {
				t.Fatalf("RecoverKeyedRoots error = %v, want it to wrap the store failure", err)
			}
			if !strings.Contains(err.Error(), c.rootID) {
				t.Fatalf("RecoverKeyedRoots error %q does not name root %s", err, c.rootID)
			}

			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots on a healthy store: %v", err)
			}
			root, step := c.get(t, c.rootID), c.get(t, c.stepID)
			if tc.fenceRoot {
				if root.Status != "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || root.Metadata[beadmeta.FailureReasonMetadataKey] != InstantiationAbandonedReason {
					t.Fatalf("root after rerun = status %q metadata %v, want closed and marked abandoned", root.Status, root.Metadata)
				}
				if step.Status != "closed" {
					t.Fatalf("fenced step after rerun status = %q, want closed", step.Status)
				}
				return
			}
			if root.Status == "closed" || step.Status == "closed" {
				t.Fatalf("resumable chain was closed: root %q step %q", root.Status, step.Status)
			}
			if step.Metadata[InstantiatingMetadataKey] != "" || step.Type != "task" || step.Assignee != "rig/worker" || step.Metadata[beadmeta.RoutedToMetadataKey] != "rig/worker" {
				t.Fatalf("step after rerun = type %q assignee %q metadata %v, want the healthy activation", step.Type, step.Assignee, step.Metadata)
			}
		})
	}
}

// TestRecoverKeyedRootsKeepsHealthyAndFailedRootBehavior (#6179 AC-7): a
// healthy chain gets no write, and a molecule_failed root is still closed with
// gc.outcome=skipped.
func TestRecoverKeyedRootsKeepsHealthyAndFailedRootBehavior(t *testing.T) {
	t.Run("healthy chain", func(t *testing.T) {
		c := newUnfinishedChain(t)
		before := map[string]beads.Bead{c.rootID: c.get(t, c.rootID), c.stepID: c.get(t, c.stepID)}
		unfinished, err := FindUnfinishedInstantiation(c.target(), before[c.rootID])
		if err != nil {
			t.Fatal(err)
		}
		if unfinished != nil {
			t.Fatalf("FindUnfinishedInstantiation = %+v, want nil for a healthy chain", unfinished)
		}
		if err := c.recover(); err != nil {
			t.Fatalf("RecoverKeyedRoots: %v", err)
		}
		for id, want := range before {
			if got := c.get(t, id); !reflect.DeepEqual(got, want) {
				t.Fatalf("healthy bead %s was written:\n got  %+v\n want %+v", id, got, want)
			}
		}
	})
	t.Run("molecule_failed root", func(t *testing.T) {
		c := newUnfinishedChain(t)
		if err := c.store.SetMetadata(c.rootID, beadmeta.MoleculeFailedMetadataKey, "true"); err != nil {
			t.Fatal(err)
		}
		if err := c.recover(); err != nil {
			t.Fatalf("RecoverKeyedRoots: %v", err)
		}
		for _, id := range []string{c.rootID, c.stepID} {
			b := c.get(t, id)
			if b.Status != "closed" || b.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
				t.Fatalf("bead %s = status %q outcome %q, want closed with %s", id, b.Status, b.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
			}
		}
	})
}

// TestRecoverKeyedRootsClosesFencedStragglersUnderClosedRoot (#6179 AC-8): a
// closed root whose member was left open and fenced gets that member closed as
// abandoned (a wisp-tier member included), while the root itself, and a
// closed root with no fenced member, get no write.
func TestRecoverKeyedRootsClosesFencedStragglersUnderClosedRoot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fenceStep  bool
		wantClosed bool
	}{
		{name: "open fenced member", fenceStep: true, wantClosed: true},
		{name: "no fenced member", fenceStep: false, wantClosed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUnfinishedChain(t)
			var wispID string
			if tc.fenceStep {
				beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.stepID)
				wisp, err := c.store.Create(beads.Bead{Title: "wisp step", Type: "task", Ephemeral: true, Metadata: map[string]string{
					beadmeta.RootBeadIDMetadataKey: c.rootID,
				}})
				if err != nil {
					t.Fatal(err)
				}
				beadstest.FenceAsUnfinishedInstantiation(t, c.store, wisp.ID)
				wispID = wisp.ID
			}
			if err := c.store.Close(c.rootID); err != nil {
				t.Fatal(err)
			}
			rootBefore, stepBefore := c.get(t, c.rootID), c.get(t, c.stepID)

			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots: %v", err)
			}
			if got := c.get(t, c.rootID); !reflect.DeepEqual(got, rootBefore) {
				t.Fatalf("closed root was written:\n got  %+v\n want %+v", got, rootBefore)
			}
			step := c.get(t, c.stepID)
			if !tc.wantClosed {
				if !reflect.DeepEqual(step, stepBefore) {
					t.Fatalf("unfenced member was written:\n got  %+v\n want %+v", step, stepBefore)
				}
				return
			}
			for _, id := range []string{c.stepID, wispID} {
				member := c.get(t, id)
				if member.Status != "closed" ||
					member.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped ||
					member.Metadata[beadmeta.FailureReasonMetadataKey] != InstantiationAbandonedReason {
					t.Fatalf("fenced member %s (ephemeral=%t) = status %q metadata %v, want closed skipped with %s", id, member.Ephemeral, member.Status, member.Metadata, InstantiationAbandonedReason)
				}
			}
		})
	}
}

// fenceRaceStore stands in for a peer of Instantiate's caller in another lock
// domain (another host, or a second drain processor): it runs a same-key
// recovery pass against the same ledger at one chosen point of an Instantiate.
type fenceRaceStore struct {
	*beads.MemStore
	// afterCreates runs the pass right after that many Creates; 0 never does.
	afterCreates int
	// beforeRootClaim runs the pass right before Instantiate clears its
	// root's fence, after the root's routing was restored.
	beforeRootClaim bool
	creates         int
	passes          int
	passErr         error
}

func (s *fenceRaceStore) recoverKey() {
	s.passes++
	s.passErr = RecoverKeyedRoots(beadstest.GraphMolecule(s.MemStore), beadmeta.Graphv2RootKeyMetadataKey, unfinishedTestKey, beads.WithBothTiers)
}

func (s *fenceRaceStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.MemStore.Create(b)
	if err == nil {
		s.creates++
		if s.creates == s.afterCreates {
			s.recoverKey()
		}
	}
	return created, err
}

func (s *fenceRaceStore) CompareAndSetMetadataKey(id, key, expected, next string) (bool, error) {
	if s.beforeRootClaim && key == InstantiatingMetadataKey && expected == instantiationFenced && next == "" {
		s.beforeRootClaim = false
		s.recoverKey()
	}
	return s.MemStore.CompareAndSetMetadataKey(id, key, expected, next)
}

// keyedRaceRecipe is a keyed graph.v2 recipe whose every step is assigned and
// routed, so any step left activated would be live work.
func keyedRaceRecipe() *formula.Recipe {
	return &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Assignee: "controller", Metadata: map[string]string{
				beadmeta.KindMetadataKey:           beadmeta.KindWorkflow,
				beadmeta.Graphv2RootKeyMetadataKey: unfinishedTestKey,
				beadmeta.RoutedToMetadataKey:       "gascity/control-dispatcher",
			}},
			{ID: "wf.body", Title: "Body", Type: "task", Assignee: "worker", Metadata: map[string]string{
				beadmeta.RoutedToMetadataKey: "gascity/worker",
			}},
			{ID: "wf.work", Title: "Work", Type: "task", Assignee: "worker", Metadata: map[string]string{
				beadmeta.RoutedToMetadataKey: "gascity/worker",
			}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.work", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.work", DependsOnID: "wf.body", Type: "blocks"},
		},
	}
}

// TestInstantiateYieldsToARecoveryPassThatRetiresItsRoot: a same-key recovery
// pass from another lock domain retires a chain whose creator is still
// writing it. The creator must find its root retired before activating
// anything, so no bead of the retired chain is left open, let alone live
// work: on a store with a metadata compare-and-set, on one whose conditional
// writes are off, and on one with no compare-and-set at all.
func TestInstantiateYieldsToARecoveryPassThatRetiresItsRoot(t *testing.T) {
	for _, tc := range []struct {
		name            string
		casOff          bool
		hideCAS         bool
		afterCreates    int
		beforeRootClaim bool
	}{
		{name: "retired after the second create", afterCreates: 2},
		{name: "retired after every create", afterCreates: 3},
		{name: "retired right before the root claim", beforeRootClaim: true},
		{name: "conditional writes off: retired after the second create", casOff: true, afterCreates: 2},
		{name: "conditional writes off: retired after every create", casOff: true, afterCreates: 3},
		{name: "no compare-and-set: retired after the second create", hideCAS: true, afterCreates: 2},
		{name: "no compare-and-set: retired after every create", hideCAS: true, afterCreates: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := beads.NewMemStore()
			mem.DisableConditionalWrites = tc.casOff
			race := &fenceRaceStore{MemStore: mem, afterCreates: tc.afterCreates, beforeRootClaim: tc.beforeRootClaim}
			var target beads.Store = race
			if tc.hideCAS {
				target = struct{ beads.Store }{race}
			}

			res, err := Instantiate(context.Background(), beadstest.GraphMolecule(target), keyedRaceRecipe(), Options{})
			if !errors.Is(err, ErrInstantiationRetired) {
				t.Fatalf("Instantiate = (%+v, %v), want an error wrapping ErrInstantiationRetired", res, err)
			}
			if race.passes != 1 || race.passErr != nil {
				t.Fatalf("recovery pass ran %d time(s), last error %v; want one clean pass", race.passes, race.passErr)
			}

			roots, err := mem.ListByMetadata(map[string]string{beadmeta.Graphv2RootKeyMetadataKey: unfinishedTestKey}, 0, beads.IncludeClosed, beads.WithBothTiers)
			if err != nil {
				t.Fatal(err)
			}
			if len(roots) != 1 {
				t.Fatalf("roots under the key = %d, want the one retired root", len(roots))
			}
			root := roots[0]
			if root.Status != "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || root.Metadata[beadmeta.FailureReasonMetadataKey] != InstantiationAbandonedReason {
				t.Fatalf("root %s = status %q metadata %v, want closed, molecule_failed and %s", root.ID, root.Status, root.Metadata, InstantiationAbandonedReason)
			}
			members, err := mem.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}, 0, beads.IncludeClosed, beads.WithBothTiers)
			if err != nil {
				t.Fatal(err)
			}
			if len(members) != 2 {
				t.Fatalf("members of root %s = %d, want both steps", root.ID, len(members))
			}
			for _, m := range members {
				if m.Status != "closed" || m.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
					t.Fatalf("member %s (%s) = status %q type %q assignee %q metadata %v, want closed and skipped", m.ID, m.Ref, m.Status, m.Type, m.Assignee, m.Metadata)
				}
			}
			ready, err := mem.Ready()
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range ready {
				if b.ID == root.ID || b.Metadata[beadmeta.RootBeadIDMetadataKey] == root.ID {
					t.Fatalf("bead %s of the retired chain is ready work", b.ID)
				}
			}
		})
	}
}

// fenceClearFaultStore refuses the compare-and-set that clears a root's fence
// with a store fault.
type fenceClearFaultStore struct {
	*beads.MemStore
}

func (s fenceClearFaultStore) CompareAndSetMetadataKey(id, key, expected, next string) (bool, error) {
	if key == InstantiatingMetadataKey && next == "" {
		return false, errInjectedRecoveryWrite
	}
	return s.MemStore.CompareAndSetMetadataKey(id, key, expected, next)
}

// TestInstantiateFailsTheMintWhenTheRootFenceClearFaults: a store fault on
// the compare-and-set that claims the root is a failed mint, not a lost race:
// the error carries the fault, every bead is stamped molecule_failed for the
// same-key cleanup, and no step is activated.
func TestInstantiateFailsTheMintWhenTheRootFenceClearFaults(t *testing.T) {
	mem := beads.NewMemStore()
	res, err := Instantiate(context.Background(), beadstest.GraphMolecule(fenceClearFaultStore{MemStore: mem}), keyedRaceRecipe(), Options{})
	if !errors.Is(err, errInjectedRecoveryWrite) || errors.Is(err, ErrInstantiationRetired) {
		t.Fatalf("Instantiate = (%+v, %v), want the store fault and not ErrInstantiationRetired", res, err)
	}
	all, err := mem.ListByMetadata(map[string]string{beadmeta.Graphv2RootKeyMetadataKey: unfinishedTestKey}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("roots under the key = %d, want 1", len(all))
	}
	members, err := mem.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: all[0].ID}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range append(all, members...) {
		if b.Status == "closed" || b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || b.Metadata[InstantiatingMetadataKey] != "" {
			t.Fatalf("bead %s = status %q metadata %v, want open, molecule_failed and unfenced", b.ID, b.Status, b.Metadata)
		}
	}
	for _, m := range members {
		if m.Type != "gate" || m.Assignee != "" || m.Metadata[beadmeta.RoutedToMetadataKey] != "" {
			t.Fatalf("step %s = type %q assignee %q metadata %v, want it never activated", m.ID, m.Type, m.Assignee, m.Metadata)
		}
	}
}

// creatorWinsStore lets a live creator in another lock domain claim the root
// right before the recovery pass tries to: it activates the root on the same
// ledger just ahead of the pass's compare-and-set on the root's fence.
type creatorWinsStore struct {
	*beads.MemStore
	rootID string
}

func (s *creatorWinsStore) CompareAndSetMetadataKey(id, key, expected, next string) (bool, error) {
	if id == s.rootID && key == InstantiatingMetadataKey && next == instantiationAbandoned {
		if err := activateFencedRoot(beadstest.GraphMolecule(s.MemStore), id); err != nil {
			return false, err
		}
	}
	return s.MemStore.CompareAndSetMetadataKey(id, key, expected, next)
}

// TestRecoverKeyedRootsYieldsARootItsCreatorClaimed: when the creator clears
// the root's fence between the listing and the retire's claim, the retire
// loses, writes nothing terminal, and settles the root again from a fresh
// read: the chain is resumed, not closed.
func TestRecoverKeyedRootsYieldsARootItsCreatorClaimed(t *testing.T) {
	c := newUnfinishedChain(t)
	beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.rootID)
	beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.stepID)
	race := &creatorWinsStore{MemStore: c.store, rootID: c.rootID}

	if err := RecoverKeyedRoots(beadstest.GraphMolecule(race), beadmeta.Graphv2RootKeyMetadataKey, unfinishedTestKey, beads.WithBothTiers); err != nil {
		t.Fatalf("RecoverKeyedRoots: %v", err)
	}
	root, step := c.get(t, c.rootID), c.get(t, c.stepID)
	if root.Status == "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "" || root.Metadata[InstantiatingMetadataKey] != "" || root.Type != "task" {
		t.Fatalf("root = status %q type %q metadata %v, want the creator's open, activated root", root.Status, root.Type, root.Metadata)
	}
	if step.Status == "closed" || step.Metadata[InstantiatingMetadataKey] != "" || step.Type != "task" || step.Assignee != "rig/worker" || step.Metadata[beadmeta.RoutedToMetadataKey] != "rig/worker" {
		t.Fatalf("step = status %q type %q assignee %q metadata %v, want it resumed", step.Status, step.Type, step.Assignee, step.Metadata)
	}
}

// TestRecoverKeyedRootsFinishesARetireInterruptedAfterItsClaim: a retire that
// claimed the root's fence and stopped before its stamp and close is finished
// by the next pass, which finds its own claim already in place.
func TestRecoverKeyedRootsFinishesARetireInterruptedAfterItsClaim(t *testing.T) {
	for _, noCAS := range []bool{false, true} {
		t.Run(fmt.Sprintf("noCAS=%t", noCAS), func(t *testing.T) {
			c := newUnfinishedChain(t)
			c.store.DisableConditionalWrites = noCAS
			beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.rootID)
			beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.stepID)
			if err := c.store.SetMetadata(c.rootID, InstantiatingMetadataKey, instantiationAbandoned); err != nil {
				t.Fatal(err)
			}

			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots: %v", err)
			}
			root, step := c.get(t, c.rootID), c.get(t, c.stepID)
			if root.Status != "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || root.Metadata[beadmeta.FailureReasonMetadataKey] != InstantiationAbandonedReason {
				t.Fatalf("root = status %q metadata %v, want closed and marked abandoned", root.Status, root.Metadata)
			}
			if step.Status != "closed" {
				t.Fatalf("fenced step status = %q, want closed", step.Status)
			}
		})
	}
}
