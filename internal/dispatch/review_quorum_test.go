package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/reviewquorum"
	"github.com/gastownhall/gascity/internal/session"
)

func TestReviewQuorumWorkflow(t *testing.T) {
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
		retries       int
	}{
		{name: "clean", verdict: "pass", failureClass: "none"},
		{name: "complete", verdict: "pass_with_findings", failureClass: "none"},
		{name: "transient retry recovers", verdict: "pass_with_findings", failureClass: "none", retries: 1},
		{name: "missing lane", verdict: "blocked", failureClass: "hard", failureReason: "lane_missing"},
		{name: "missing output", verdict: "blocked", failureClass: "hard", failureReason: "lane_output_missing"},
		{name: "unavailable provider", verdict: "blocked", failureClass: "transient", failureReason: "provider_unavailable", retries: 2},
		{name: "hard failure", verdict: "blocked", failureClass: "hard", failureReason: "review_runtime_unverified"},
		{name: "blocked output", verdict: "blocked", failureClass: "transient", failureReason: "rate_limited"},
		{name: "blocked with mutation", verdict: "blocked", failureClass: "hard", failureReason: "read_only_mutation_detected"},
		{name: "rejected with blocked peer", verdict: "blocked", failureClass: "hard", failureReason: "lane=correctness reason=lane_failed; lane=regressions reason=provider_unavailable", retries: 2},
		{name: "blocked without failure", verdict: "blocked", failureClass: "hard", failureReason: "blocked_lane_failure_missing"},
		{name: "settled without failure details", verdict: "blocked", failureClass: "hard", failureReason: "lane_failure_details_missing"},
		{name: "wrong head", verdict: "blocked", failureClass: "hard", failureReason: "lane_scope_mismatch"},
		{name: "wrong paths", verdict: "blocked", failureClass: "hard", failureReason: "lane_scope_mismatch"},
		{name: "wrong provider", verdict: "blocked", failureClass: "hard", failureReason: "lane_identity_mismatch"},
		{name: "wrong model", verdict: "blocked", failureClass: "hard", failureReason: "lane_identity_mismatch"},
		{name: "wrong session provider", verdict: "blocked", failureClass: "hard", failureReason: "lane_session_provider_mismatch"},
		{name: "missing session record", verdict: "blocked", failureClass: "hard", failureReason: "lane_session_unverified"},
		{name: "out-of-scope finding", verdict: "blocked", failureClass: "hard", failureReason: "finding_outside_scope"},
		{name: "missing finding body", verdict: "blocked", failureClass: "hard", failureReason: "finding_body_missing"},
		{name: "missing findings array", verdict: "blocked", failureClass: "hard", failureReason: "lane_findings_missing"},
		{name: "missing summary", verdict: "blocked", failureClass: "hard", failureReason: "lane_summary_missing"},
		{name: "missing diff evidence", verdict: "blocked", failureClass: "hard", failureReason: "lane_diff_evidence_missing"},
		{name: "stale diff evidence", verdict: "blocked", failureClass: "hard", failureReason: "lane_diff_evidence_missing"},
		{name: "missing mutation delta", verdict: "blocked", failureClass: "hard", failureReason: "lane_mutations_delta_missing"},
		{name: "unknown mutation field", verdict: "blocked", failureClass: "hard", failureReason: "lane_mutations_delta_invalid"},
		{name: "reported mutation", verdict: "blocked", failureClass: "hard", failureReason: "read_only_mutation_detected"},
		{name: "review rejected", verdict: "fail", failureClass: "hard", failureReason: "lane_failed"},
		{name: "rejection with transient metadata", verdict: "blocked", failureClass: "hard", failureReason: "completed_lane_failure_metadata_invalid"},
		{name: "shared session", verdict: "blocked", failureClass: "hard", failureReason: "reviewer_session_reused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			graph := beadstest.Graph(store)
			opts := ProcessOptions{Work: beadstest.Work(store), Sessions: beadstest.Sessions(store)}
			firstSession := mustCreate(t, store, beads.Bead{Title: "Correctness reviewer", Type: session.BeadType, Metadata: map[string]string{"provider": "codex"}})
			secondProvider := "codex"
			if tc.name == "wrong session provider" {
				secondProvider = "other-provider"
			}
			secondSession := mustCreate(t, store, beads.Bead{
				Title: "Regression reviewer", Type: session.BeadType,
				Metadata: map[string]string{"provider": "review-target-alias", "builtin_ancestor": secondProvider},
			})
			sessions := [2]string{firstSession.ID, secondSession.ID}
			run, err := molecule.Cook(t.Context(), beadstest.GraphMolecule(store), formulaName, []string{formulaDir}, molecule.Options{Vars: vars})
			if err != nil {
				t.Fatalf("cook quorum: %v", err)
			}
			if !run.GraphWorkflow {
				t.Fatal("quorum did not cook as a graph workflow")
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
			var terminalAttemptIDs [2]string
			for i, lane := range []string{"one", "two"} {
				step := "review-lane-" + lane
				logicalID := stepID(step)
				attempt := mustGetBead(t, store, stepID(step+".attempt.1"))
				sessionID := sessions[i]
				laneOutput := reviewquorum.LaneOutput{
					LaneID: vars["lane_"+lane+"_id"], Provider: vars["lane_"+lane+"_provider"], Model: vars["lane_"+lane+"_model"],
					Scope:   &reviewquorum.ReviewScope{BaseRef: base, HeadRef: head, Paths: requestedPaths},
					Verdict: "pass_with_findings", FailureClass: "none", FindingsCount: 1,
					Summary: "Found an indexing error in the pinned diff.",
					Findings: []reviewquorum.Finding{{
						Title: "Off-by-one", Body: "The final element is skipped.", File: "a.go", Start: 3, Severity: "major",
					}},
					Evidence: []reviewquorum.Evidence{{Kind: "git_diff", Value: base + ".." + head}},
					ReadOnlyEnforcement: reviewquorum.ReadOnlyEnforcement{
						Observed: true, Enabled: true, Passed: true,
						BaselineCommand: "git status --porcelain=v1 -z", AfterCommand: "git status --porcelain=v1 -z",
					},
				}
				if tc.name == "clean" {
					laneOutput.Verdict = "pass"
					laneOutput.Summary = "Reviewed the pinned diff and found no defects."
					laneOutput.FindingsCount = 0
					laneOutput.Findings = []reviewquorum.Finding{}
				}
				if tc.name == "rejected with blocked peer" && i == 0 {
					laneOutput.Verdict = "fail"
				}
				metadata := map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
				if i == 1 {
					for retry := range tc.retries {
						if err := updateMetadataAndClose(graph, attempt.ID, map[string]string{
							beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
							beadmeta.FailureClassMetadataKey:  reviewquorum.FailureClassTransient,
							beadmeta.FailureReasonMetadataKey: "provider_unavailable",
							beadmeta.SessionIDMetadataKey:     fmt.Sprintf("session-two-transient-%d", retry+1),
						}); err != nil {
							t.Fatal(err)
						}
						result, err := ProcessControl(graph, mustGetBead(t, store, logicalID), opts)
						if err != nil || !result.Processed || result.Action != "retry" {
							t.Fatalf("retry %d: result %+v, error %v", retry+1, result, err)
						}
						if _, err := ProcessControl(graph, mustGetBead(t, store, synthesisID), opts); !errors.Is(err, ErrControlPending) {
							t.Fatalf("synthesis during retry %d: %v, want pending", retry+1, err)
						}
						ref := fmt.Sprintf("%s.%s.attempt.%d", formulaName, step, retry+2)
						attempt = findAttemptByRef(t, store, run.RootID, ref)
						if attempt.ID == "" || attempt.Status == "closed" {
							t.Fatalf("retry %d did not create an open attempt %s", retry+1, ref)
						}
						for _, pin := range []string{base, head, paths} {
							if !strings.Contains(attempt.Description, pin) {
								t.Fatalf("retry %s lost scope pin %q", ref, pin)
							}
						}
					}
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
					case "missing finding body":
						laneOutput.Findings[0].Body = ""
					case "missing findings array":
						laneOutput.Verdict, laneOutput.FindingsCount, laneOutput.Findings = "pass", 0, nil
					case "missing summary":
						laneOutput.Summary = ""
					case "missing diff evidence":
						laneOutput.Evidence = nil
					case "stale diff evidence":
						laneOutput.Evidence[0].Value = base + ".." + strings.Repeat("c", 40)
					case "reported mutation":
						laneOutput.MutationsDelta.Changed = []reviewquorum.StatusEntry{{Path: "a.go", Status: "M"}}
					case "review rejected":
						laneOutput.Verdict = "fail"
					case "rejection with transient metadata":
						laneOutput.Verdict, laneOutput.FailureClass, laneOutput.FailureReason = "fail", "transient", "rate_limited"
					case "blocked output":
						laneOutput.Verdict, laneOutput.FailureClass, laneOutput.FailureReason = "blocked", "transient", "rate_limited"
					case "blocked with mutation":
						laneOutput.Verdict, laneOutput.FailureClass, laneOutput.FailureReason = "blocked", "transient", "rate_limited"
						laneOutput.MutationsDelta.Changed = []reviewquorum.StatusEntry{{Path: "a.go", Status: "M"}}
					case "blocked without failure":
						laneOutput.Verdict = "blocked"
					case "shared session":
						sessionID = sessions[0]
					case "missing session record":
						sessionID = "missing-session-record"
					case "hard failure":
						metadata[beadmeta.OutcomeMetadataKey] = beadmeta.OutcomeFail
						metadata[beadmeta.FailureClassMetadataKey] = tc.failureClass
						metadata[beadmeta.FailureReasonMetadataKey] = tc.failureReason
					case "unavailable provider", "rejected with blocked peer":
						metadata[beadmeta.OutcomeMetadataKey] = beadmeta.OutcomeFail
						metadata[beadmeta.FailureClassMetadataKey] = reviewquorum.FailureClassTransient
						metadata[beadmeta.FailureReasonMetadataKey] = "provider_unavailable"
					}
				}
				output, err := json.Marshal(laneOutput)
				if err != nil {
					t.Fatal(err)
				}
				outputJSON := string(output)
				if i == 1 {
					switch tc.name {
					case "missing mutation delta":
						outputJSON = strings.Replace(outputJSON, `"mutations_delta":{},`, "", 1)
					case "unknown mutation field":
						outputJSON = strings.Replace(outputJSON, `"mutations_delta":{}`, `"mutations_delta":{"changes":[{"path":"a.go","status":"M"}]}`, 1)
					}
				}
				metadata[beadmeta.OutputJSONMetadataKey] = outputJSON
				metadata[beadmeta.SessionIDMetadataKey] = sessionID
				terminalAttemptIDs[i] = attempt.ID
				if err := updateMetadataAndClose(graph, attempt.ID, metadata); err != nil {
					t.Fatal(err)
				}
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
					case "settled without failure details":
						if err := store.SetMetadataBatch(logicalID, map[string]string{
							beadmeta.FailureClassMetadataKey:  "none",
							beadmeta.FailureReasonMetadataKey: " ",
						}); err != nil {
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
			if tc.verdict == reviewquorum.VerdictBlocked && summary.ReadOnlyEnforcement.Passed {
				t.Fatal("incomplete coverage cannot prove read-only enforcement")
			}
			if tc.name == "reported mutation" || tc.name == "blocked with mutation" {
				lane := summary.Lanes[1]
				wantChanges := []reviewquorum.StatusEntry{{Path: "a.go", Status: "M"}}
				if !slices.Equal(lane.MutationsDelta.Changed, wantChanges) || !lane.ReadOnlyEnforcement.Observed || len(lane.Evidence) == 0 {
					t.Fatalf("blocked lane lost its reported mutation evidence: %+v", lane)
				}
				if len(lane.Findings) != 0 {
					t.Fatalf("blocked lane contributed unverified findings: %+v", lane.Findings)
				}
			}
			if tc.name == "rejected with blocked peer" &&
				(len(summary.Findings) != 1 || !slices.Equal(summary.Findings[0].Lanes, []string{"correctness"})) {
				t.Fatalf("verified rejection findings lost their provenance: %+v", summary.Findings)
			}
			if tc.name == "hard failure" || tc.name == "unavailable provider" {
				if len(summary.Lanes) != 2 || summary.Lanes[1].AttemptBeadID != terminalAttemptIDs[1] || summary.Lanes[1].SessionID != sessions[1] {
					t.Fatalf("failed lane missing terminal attempt and session provenance: %+v", summary.Lanes)
				}
			}
			wantOutcome, wantCoverage := beadmeta.OutcomeFail, "incomplete"
			if tc.verdict != reviewquorum.VerdictBlocked {
				wantCoverage = reviewquorum.CoverageComplete
				if tc.verdict == reviewquorum.VerdictPass {
					if len(summary.Findings) != 0 {
						t.Fatalf("clean review returned findings: %+v", summary.Findings)
					}
				} else if len(summary.Findings) != 1 || !slices.Equal(summary.Findings[0].Lanes, []string{"correctness", "regressions"}) {
					t.Fatalf("findings lack deduplicated lane provenance: %+v", summary.Findings)
				}
				if len(summary.Lanes) != 2 {
					t.Fatalf("got %d lane records, want 2", len(summary.Lanes))
				}
				for i, session := range sessions {
					lane := summary.Lanes[i]
					if lane.Provider != "codex" || lane.Model != codexModel || lane.SessionID != session || lane.AttemptBeadID != terminalAttemptIDs[i] {
						t.Fatalf("lane %s provenance = %s/%s/%s/%s, want codex/%s/%s/%s", lane.LaneID, lane.Provider, lane.Model, lane.SessionID, lane.AttemptBeadID, codexModel, session, terminalAttemptIDs[i])
					}
				}
			}
			if tc.verdict == reviewquorum.VerdictPass || tc.verdict == reviewquorum.VerdictPassWithFindings {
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
