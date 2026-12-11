package session

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestWorkScopedCreateMetadata: the create stamp marks the row ephemeral and
// work-scoped, keeps the create's other keys, and projects to
// Info.WorkScoped; an unmarked row projects WorkScoped=false.
func TestWorkScopedCreateMetadata(t *testing.T) {
	meta := WorkScopedCreateMetadata(map[string]string{"agent_name": "rig/worker"})
	if meta["session_origin"] != "ephemeral" || meta[WorkScopedMetadataKey] != "true" || meta["agent_name"] != "rig/worker" {
		t.Fatalf("WorkScopedCreateMetadata = %v, want session_origin=ephemeral, work_scoped=true and agent_name kept", meta)
	}
	if got := WorkScopedCreateMetadata(nil); got[WorkScopedMetadataKey] != "true" {
		t.Fatalf("WorkScopedCreateMetadata(nil) = %v, want an allocated, marked map", got)
	}
	marked := infoFromPersistedBead(beads.Bead{ID: "gc-1", Type: BeadType, Metadata: meta})
	if !marked.WorkScoped || marked.SessionOrigin != "ephemeral" {
		t.Fatalf("marked row Info = WorkScoped %v origin %q, want true, ephemeral", marked.WorkScoped, marked.SessionOrigin)
	}
	plain := infoFromPersistedBead(beads.Bead{ID: "gc-2", Type: BeadType, Metadata: map[string]string{"session_origin": "ephemeral"}})
	if plain.WorkScoped {
		t.Fatal("unmarked ephemeral row projects WorkScoped=true, want false")
	}
	if f, ok := LookupField(WorkScopedMetadataKey); !ok || f.Class != ClassAssignmentIdentity {
		t.Fatalf("LookupField(%q) = %+v, %v; want a registered assignment-identity key", WorkScopedMetadataKey, f, ok)
	}
}
