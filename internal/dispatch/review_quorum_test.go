package dispatch

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/bootstrap/packs/core"
	"github.com/gastownhall/gascity/internal/formulatest"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/reviewquorum"
)

func TestReviewQuorumWorkflow(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	const formulaName = "mol-review-quorum"
	formulaFile := formulaName + ".toml"
	rawFormula, err := fs.ReadFile(core.PackFS, "formulas/"+formulaFile)
	if err != nil {
		t.Fatal(err)
	}
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, formulaFile), rawFormula, 0o600); err != nil {
		t.Fatal(err)
	}
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const paths = `["a.go","path with spaces/b.go"]`
	const codexModel = "gpt-6.2-sol"
	requestedPaths := []string{"a.go", "path with spaces/b.go"}
	vars := map[string]string{
		"base_ref": base, "head_ref": head, "review_paths": paths,
		"lane_one_id": "correctness", "lane_one_provider": "codex", "lane_one_model": codexModel, "lane_one_target": "review-correctness",
		"lane_two_id": "regressions", "lane_two_provider": "codex", "lane_two_model": codexModel, "lane_two_target": "review-regressions",
	}

	for _, tc := range []struct {
		name          string
		verdict       string
		failureClass  string
		failureReason string
	}{
		{name: "complete", verdict: "pass_with_findings", failureClass: "none"},
		{name: "missing lane", verdict: "blocked", failureClass: "hard", failureReason: "lane_missing"},
		{name: "missing output", verdict: "blocked", failureClass: "hard", failureReason: "lane_output_missing"},
		{name: "unavailable provider", verdict: "blocked", failureClass: "transient", failureReason: "provider_unavailable"},
		{name: "hard failure", verdict: "blocked", failureClass: "hard", failureReason: "review_input_invalid"},
		{name: "blocked output", verdict: "blocked", failureClass: "transient", failureReason: "rate_limited"},
		{name: "wrong head", verdict: "blocked", failureClass: "hard", failureReason: "lane_scope_mismatch"},
		{name: "wrong paths", verdict: "blocked", failureClass: "hard", failureReason: "lane_scope_mismatch"},
		{name: "wrong provider", verdict: "blocked", failureClass: "hard", failureReason: "lane_identity_mismatch"},
		{name: "wrong model", verdict: "blocked", failureClass: "hard", failureReason: "lane_identity_mismatch"},
		{name: "out-of-scope finding", verdict: "blocked", failureClass: "hard", failureReason: "finding_outside_scope"},
		{name: "review rejected", verdict: "fail", failureClass: "hard", failureReason: "lane_failed"},
		{name: "shared session", verdict: "blocked", failureClass: "hard", failureReason: "reviewer_session_reused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			graph := beadstest.Graph(store)
			opts := ProcessOptions{Work: beadstest.Work(store)}
			run, err := molecule.Cook(t.Context(), beadstest.GraphMolecule(store), formulaName, []string{formulaDir}, molecule.Options{Vars: vars})
			if err != nil {
				t.Fatalf("cook quorum: %v", err)
			}
			stepID := func(step string) string {
				t.Helper()
				id := run.IDMapping[formulaName+"."+step]
				if id == "" {
					t.Fatalf("missing step %s in %+v", step, run.IDMapping)
				}
				return id
			}
			synthesisID := stepID("synthesize-review-quorum")
			if _, err := ProcessControl(graph, mustGetBead(t, store, synthesisID), opts); !errors.Is(err, ErrControlPending) {
				t.Fatalf("synthesis with live workers: %v, want pending", err)
			}
			for i, lane := range []string{"one", "two"} {
				step := "review-lane-" + lane
				attempt := mustGetBead(t, store, stepID(step+".attempt.1"))
				session := "session-" + lane
				laneOutput := reviewquorum.LaneOutput{
					LaneID: vars["lane_"+lane+"_id"], Provider: vars["lane_"+lane+"_provider"], Model: vars["lane_"+lane+"_model"],
					Scope:   &reviewquorum.ReviewScope{BaseRef: base, HeadRef: head, Paths: requestedPaths},
					Verdict: "pass_with_findings", FailureClass: "none", FindingsCount: 1,
					Findings: []reviewquorum.Finding{{Title: "Off-by-one", File: "a.go", Start: 3, Severity: "major"}},
					ReadOnlyEnforcement: reviewquorum.ReadOnlyEnforcement{
						Observed: true, Enabled: true, Passed: true,
						BaselineCommand: "git status --porcelain=v1 -z", AfterCommand: "git status --porcelain=v1 -z",
					},
				}
				metadata := map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
				if i == 1 {
					laneOutput.Scope.Paths = []string{"path with spaces/b.go", "a.go"}
					switch tc.name {
					case "wrong head":
						laneOutput.Scope.HeadRef = strings.Repeat("c", 40)
					case "wrong paths":
						laneOutput.Scope.Paths = []string{"a.go"}
					case "wrong provider":
						laneOutput.Provider = "unexpected-provider"
					case "wrong model":
						laneOutput.Model = "unexpected-model"
					case "out-of-scope finding":
						laneOutput.Findings[0].File = "outside.go"
					case "review rejected":
						laneOutput.Verdict = "fail"
					case "blocked output":
						laneOutput.Verdict, laneOutput.FailureClass, laneOutput.FailureReason = "blocked", "transient", "rate_limited"
					case "shared session":
						session = "session-one"
					case "hard failure", "unavailable provider":
						metadata[beadmeta.OutcomeMetadataKey] = beadmeta.OutcomeFail
						metadata[beadmeta.FailureClassMetadataKey] = tc.failureClass
						metadata[beadmeta.FailureReasonMetadataKey] = tc.failureReason
						if tc.name == "unavailable provider" {
							// Model the last attempt of the configured retry budget.
							metadata[beadmeta.RetryAttemptMetadataKey] = "3"
						}
					}
				}
				output, err := json.Marshal(laneOutput)
				if err != nil {
					t.Fatal(err)
				}
				metadata[beadmeta.OutputJSONMetadataKey] = string(output)
				metadata[beadmeta.SessionIDMetadataKey] = session
				if err := updateMetadataAndClose(graph, attempt.ID, metadata); err != nil {
					t.Fatal(err)
				}
				logicalID := stepID(step)
				if result, err := ProcessControl(graph, mustGetBead(t, store, logicalID), opts); err != nil || !result.Processed {
					t.Fatalf("settling %s: result %+v, error %v", lane, result, err)
				}
				if i == 1 {
					switch tc.name {
					case "missing lane":
						if err := store.DepRemove(synthesisID, logicalID); err != nil {
							t.Fatal(err)
						}
					case "missing output":
						if err := store.SetMetadata(logicalID, beadmeta.OutputJSONMetadataKey, ""); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if result, err := ProcessControl(graph, mustGetBead(t, store, synthesisID), opts); err != nil || !result.Processed {
				t.Fatalf("synthesis: result %+v, error %v", result, err)
			}
			synthesis := mustGetBead(t, store, synthesisID)
			var summary reviewquorum.Summary
			if err := json.Unmarshal([]byte(synthesis.Metadata[beadmeta.OutputJSONMetadataKey]), &summary); err != nil {
				t.Fatalf("decode durable summary: %v", err)
			}
			if summary.Verdict != tc.verdict || summary.FailureClass != tc.failureClass || !strings.Contains(summary.FailureReason, tc.failureReason) {
				t.Fatalf("summary verdict/class/reason = %q/%q/%q, want %q/%q/%q", summary.Verdict, summary.FailureClass, summary.FailureReason, tc.verdict, tc.failureClass, tc.failureReason)
			}
			wantOutcome, wantCoverage := beadmeta.OutcomeFail, "incomplete"
			if tc.verdict != reviewquorum.VerdictBlocked {
				wantCoverage = reviewquorum.CoverageComplete
				if len(summary.Findings) != 1 || !slices.Equal(summary.Findings[0].Lanes, []string{"correctness", "regressions"}) {
					t.Fatalf("findings lack deduplicated lane provenance: %+v", summary.Findings)
				}
				if len(summary.Lanes) != 2 {
					t.Fatalf("got %d lane records, want 2", len(summary.Lanes))
				}
				for i, session := range []string{"session-one", "session-two"} {
					lane := summary.Lanes[i]
					if lane.Provider != "codex" || lane.Model != codexModel || lane.SessionID != session {
						t.Fatalf("lane %s provenance = %s/%s/%s, want codex/%s/%s", lane.LaneID, lane.Provider, lane.Model, lane.SessionID, codexModel, session)
					}
				}
			}
			if tc.name == "complete" {
				wantOutcome = beadmeta.OutcomePass
			}
			if summary.Scope == nil || summary.Scope.BaseRef != base || summary.Scope.HeadRef != head || !slices.Equal(summary.Scope.Paths, requestedPaths) {
				t.Fatalf("summary scope = %+v, want %s..%s %v", summary.Scope, base, head, requestedPaths)
			}
			if summary.Coverage != wantCoverage || synthesis.Status != "closed" || synthesis.Metadata[beadmeta.OutcomeMetadataKey] != wantOutcome {
				t.Fatalf("coverage/status/outcome = %q/%q/%q, want %q/closed/%q", summary.Coverage, synthesis.Status, synthesis.Metadata[beadmeta.OutcomeMetadataKey], wantCoverage, wantOutcome)
			}
			finalizer := mustGetBead(t, store, stepID("workflow-finalize"))
			if result, err := ProcessControl(graph, finalizer, opts); err != nil || !result.Processed {
				t.Fatalf("workflow finalizer: result %+v, error %v", result, err)
			}
			root := mustGetBead(t, store, run.RootID)
			if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != wantOutcome {
				t.Fatalf("root status/outcome = %q/%q, want closed/%q", root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], wantOutcome)
			}
		})
	}
}
