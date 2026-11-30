package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/sling"
)

// subtreeFailingGraph is a graph binding whose read of failRoot's subtree
// fails once failRoot is set.
type subtreeFailingGraph struct {
	beads.Store
	failRoot string
}

func (s *subtreeFailingGraph) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if s.failRoot != "" && filters[beadmeta.RootBeadIDMetadataKey] == s.failRoot {
		return nil, errors.New("subtree read refused")
	}
	return s.Store.ListByMetadata(filters, limit, opts...)
}

// TestSlingGuardErrorMapping covers the API projection of the #8707 sling
// guards: a dispatch hold, a foreign owner, a held workflow replacement and
// one whose store cannot fence it are conflicts with the bead's state (409),
// not malformed requests, while a workflow subtree the replacement cannot read
// is a store fault (500).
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

	t.Run("unfenced workflow replacement", func(t *testing.T) {
		err := fmt.Errorf("sling: %w", &sling.WorkflowReplacementUnfencedError{BeadID: "BL-1", WorkflowID: "WF-1", Err: beads.ErrConditionalWriteUnsupported})
		if code, ok := slingGuardConflict(err); !ok || code != "workflow_unfenced" {
			t.Fatalf("slingGuardConflict = %q, %v; want workflow_unfenced, true", code, ok)
		}
	})

	t.Run("unreadable workflow subtree", func(t *testing.T) {
		srv, state, source := newGraphBindingSlingFixture(t)
		graph := &subtreeFailingGraph{Store: beads.NewMemStore()}
		state.graphBeadStore = graph
		if rec := postGraphSling(t, srv, state, source.ID); rec.Code >= 300 {
			t.Fatalf("first sling: status %d body %s", rec.Code, rec.Body.String())
		}
		roots, err := graph.ListByMetadata(map[string]string{beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2}, 0, beads.WithBothTiers)
		if err != nil || len(roots) != 1 {
			t.Fatalf("graph roots = %+v, %v; want the first sling's one root", roots, err)
		}
		graph.failRoot = roots[0].ID

		body := `{"target":"myrig/worker","formula":"graph-work","attached_bead_id":"` + source.ID + `","force":true}`
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("forced sling over an unreadable subtree: status %d, want 500; body = %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "subtree read refused") {
			t.Fatalf("body = %s, want the read failure reported", rec.Body.String())
		}
		if root, err := graph.Get(roots[0].ID); err != nil || root.Status == "closed" {
			t.Fatalf("root %s = %+v, %v; want it left live", roots[0].ID, root, err)
		}
	})
}
