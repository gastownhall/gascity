package api

import (
	"encoding/json"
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

// requireSlingConflict asserts rec is the 409 conflict-wrong-state answer of
// a sling the bead's state refused, naming code in errors[] (body.conflict)
// and carrying the refusal's remedy text want.
func requireSlingConflict(t *testing.T, rec *httptest.ResponseRecorder, code, want string) {
	t.Helper()
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
	}
	var problem struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
		Errors []struct {
			Location string `json:"location"`
			Value    any    `json:"value"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decoding the problem body %s: %v", rec.Body.String(), err)
	}
	if problem.Code != "conflict-wrong-state" || len(problem.Errors) != 1 || problem.Errors[0].Location != "body.conflict" || problem.Errors[0].Value != code {
		t.Fatalf("problem = %+v, want conflict-wrong-state naming %s at body.conflict", problem, code)
	}
	if !strings.Contains(problem.Detail, want) {
		t.Fatalf("detail = %q, want it to carry the refusal naming %q", problem.Detail, want)
	}
}

// TestSlingGuardErrorMapping covers the API projection of the #8707 sling
// guards: a dispatch hold, a foreign owner, a held workflow replacement and
// one whose store cannot fence it are conflicts with the bead's state (409),
// not malformed requests, and errors[] names which, while a workflow subtree
// the replacement cannot read is a store fault (500).
func TestSlingGuardErrorMapping(t *testing.T) {
	foreignOwner := "someone-else"
	for _, tc := range []struct {
		name   string
		update beads.UpdateOpts
		code   string
		want   string
	}{
		{"dispatch hold", beads.UpdateOpts{Labels: []string{beadmeta.HoldExternalLabel}}, "dispatch_hold", "dispatch hold"},
		{"foreign owner", beads.UpdateOpts{Assignee: &foreignOwner}, "foreign_owner", "--reassign"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, state, source := newGraphBindingSlingFixture(t)
			if err := state.stores["myrig"].Update(source.ID, tc.update); err != nil {
				t.Fatal(err)
			}
			requireSlingConflict(t, postGraphSling(t, srv, state, source.ID), tc.code, tc.want)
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
		srv, state, source := newGraphBindingSlingFixture(t)
		graph := beads.NewMemStore()
		state.graphBeadStore = graph
		if rec := postGraphSling(t, srv, state, source.ID); rec.Code >= 300 {
			t.Fatalf("first sling: status %d body %s", rec.Code, rec.Body.String())
		}
		steps, err := graph.List(beads.ListQuery{Status: "open", TierMode: beads.TierBoth})
		if err != nil {
			t.Fatal(err)
		}
		held := ""
		for _, step := range steps {
			if step.Metadata[beadmeta.RootBeadIDMetadataKey] != "" {
				held = step.ID
				break
			}
		}
		if held == "" {
			t.Fatalf("graph beads = %+v, want an open step of the first sling's root", steps)
		}
		inProgress, worker := "in_progress", "worker-1"
		if err := graph.Update(held, beads.UpdateOpts{Status: &inProgress, Assignee: &worker}); err != nil {
			t.Fatal(err)
		}

		body := `{"target":"myrig/worker","formula":"graph-work","attached_bead_id":"` + source.ID + `","force":true}`
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
		requireSlingConflict(t, rec, "workflow_held", held)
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
