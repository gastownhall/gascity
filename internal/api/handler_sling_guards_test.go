package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/sling"
)

// TestSlingGuardErrorMapping covers the API projection of the #8707 sling
// guards: a dispatch hold, a foreign owner and a held workflow replacement
// are conflicts with the bead's state (409), not malformed requests.
func TestSlingGuardErrorMapping(t *testing.T) {
	foreignOwner := "someone-else"
	for _, tc := range []struct {
		name   string
		update beads.UpdateOpts
		want   string
	}{
		{"dispatch hold", beads.UpdateOpts{Labels: []string{beadmeta.HoldExternalLabel}}, "dispatch hold"},
		{"foreign owner", beads.UpdateOpts{Assignee: &foreignOwner}, "--reassign"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, state, source := newGraphBindingSlingFixture(t)
			if err := state.stores["myrig"].Update(source.ID, tc.update); err != nil {
				t.Fatal(err)
			}
			rec := postGraphSling(t, srv, state, source.ID)
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("body = %s, want it to carry the refusal naming %q", rec.Body.String(), tc.want)
			}
			reloaded, err := state.stores["myrig"].Get(source.ID)
			if err != nil {
				t.Fatal(err)
			}
			if reloaded.Metadata["workflow_id"] != "" {
				t.Fatalf("source workflow_id = %q, want a refused launch to leave it untouched", reloaded.Metadata["workflow_id"])
			}
		})
	}

	t.Run("held workflow replacement", func(t *testing.T) {
		err := fmt.Errorf("sling: %w", &sling.WorkflowReplacementHeldError{BeadID: "BL-1", WorkflowID: "WF-1", HeldSteps: []string{"WF-2"}})
		if code, ok := slingGuardConflict(err); !ok || code != "workflow_held" {
			t.Fatalf("slingGuardConflict = %q, %v; want workflow_held, true", code, ok)
		}
	})
}
