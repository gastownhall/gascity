package beadstest

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// FenceAsUnfinishedInstantiation rewrites the live bead id into the state
// molecule.Instantiate leaves on a bead its activation loop never reached,
// as when the client is killed mid-instantiation: a readiness-excluded type,
// gc.instantiating set, and the type, assignee and routing parked under
// gc.deferred_*. No molecule_failed mark is written.
func FenceAsUnfinishedInstantiation(t testing.TB, store beads.Store, id string) {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("loading %s to fence: %v", id, err)
	}
	meta := map[string]string{beadmeta.InstantiatingMetadataKey: "true"}
	update := beads.UpdateOpts{Metadata: meta}
	if !beads.IsReadyExcludedBead(b) {
		typ := b.Type
		if typ == "" {
			typ = "task"
		}
		meta[beadmeta.DeferredTypeMetadataKey] = typ
		gate := "gate"
		update.Type = &gate
	}
	if b.Assignee != "" {
		meta[beadmeta.DeferredAssigneeMetadataKey] = b.Assignee
		empty := ""
		update.Assignee = &empty
	}
	for source, deferred := range map[string]string{
		beadmeta.RoutedToMetadataKey:          beadmeta.DeferredRoutedToMetadataKey,
		beadmeta.ExecutionRoutedToMetadataKey: beadmeta.DeferredExecutionRoutedToMetadataKey,
	} {
		if v := b.Metadata[source]; v != "" {
			meta[deferred] = v
			meta[source] = ""
		}
	}
	if err := store.Update(id, update); err != nil {
		t.Fatalf("fencing %s: %v", id, err)
	}
}
