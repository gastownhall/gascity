package reviewquorum

import (
	"encoding/hex"
	"io/fs"
	"slices"
	"strings"
)

const (
	// CoverageComplete requires two validated reviews from independent sessions.
	CoverageComplete = "complete"
	// CoverageIncomplete means quorum could not validate both reviews.
	CoverageIncomplete = "incomplete"
)

// ReviewScope identifies the immutable commits and literal repo-relative paths
// that both reviewers must inspect.
type ReviewScope struct {
	BaseRef string   `json:"base_ref"`
	HeadRef string   `json:"head_ref"`
	Paths   []string `json:"paths"`
}

// LaneResult binds a configured lane to its durable output and the session that
// produced it. The dispatcher supplies failure details when no output settled.
type LaneResult struct {
	Config        LaneConfig
	Output        *LaneOutput
	BeadID        string
	AttemptBeadID string
	SessionID     string
	FailureClass  string
	FailureReason string
}

// FinalizeReview synthesizes a one-pass quorum. Each lane must report the
// requested scope and match its configured identity and recorded session. A
// blocked lane preserves the other lane's verified findings and leaves coverage
// incomplete regardless of the graph's terminal state.
func FinalizeReview(subject string, scope ReviewScope, results [2]LaneResult) Summary {
	if reason := scopeFailure(scope); reason != "" {
		return incompleteReview(subject, scope, reason)
	}
	if strings.TrimSpace(subject) == "" {
		return incompleteReview(subject, scope, "summary_subject_missing")
	}
	if err := ValidateLaneConfigs([]LaneConfig{results[0].Config, results[1].Config}); err != nil {
		return incompleteReview(subject, scope, "invalid_lane_configuration: "+err.Error())
	}

	var complete, incomplete []LaneOutput
	for _, result := range results {
		class, reason := laneCoverageFailure(scope, result)
		if class == FailureClassNone && len(complete) != 0 && complete[0].SessionID == result.SessionID {
			class, reason = FailureClassHard, "reviewer_session_reused"
		}
		if class != FailureClassNone {
			blocked := LaneOutput{
				LaneID: result.Config.ID, Provider: result.Config.Provider, Model: result.Config.Model,
				BeadID: result.BeadID, AttemptBeadID: result.AttemptBeadID, SessionID: result.SessionID,
				Verdict:      VerdictBlocked,
				FailureClass: class, FailureReason: reason,
			}
			if output := result.Output; output != nil {
				blocked.ReadOnlyEnforcement = output.ReadOnlyEnforcement
				blocked.MutationsDelta = output.MutationsDelta
				blocked.Evidence = output.Evidence
			}
			incomplete = append(incomplete, blocked)
			continue
		}
		output := *result.Output
		output.BeadID, output.AttemptBeadID, output.SessionID = result.BeadID, result.AttemptBeadID, result.SessionID
		complete = append(complete, output)
	}

	summary := Finalize(subject, scope.BaseRef, complete)
	summary.Scope = durableScope(scope)
	summary.Coverage = CoverageComplete
	if len(incomplete) != 0 {
		sortLaneOutputs(incomplete)
		summary.Lanes = append(summary.Lanes, cloneLaneOutputs(incomplete)...)
		sortLaneOutputs(summary.Lanes)
		summary.ReadOnlyEnforcement = mergeReadOnly(summary.Lanes[0].ReadOnlyEnforcement, summary.Lanes[1].ReadOnlyEnforcement)
		class := FailureClassTransient
		var reasons []string
		if summary.FailureClass == FailureClassHard {
			class = FailureClassHard
			reasons = append(reasons, summary.FailureReason)
		}
		for _, lane := range incomplete {
			if lane.FailureClass == FailureClassHard {
				class = FailureClassHard
			}
			reasons = append(reasons, formatLaneFailure(lane.LaneID, lane.FailureReason))
		}
		markIncomplete(&summary, class, strings.Join(reasons, "; "))
	}
	return summary
}

func incompleteReview(subject string, scope ReviewScope, reason string) Summary {
	summary := Finalize(subject, scope.BaseRef, nil)
	summary.Scope = durableScope(scope)
	markIncomplete(&summary, FailureClassHard, reason)
	return summary
}

func markIncomplete(summary *Summary, class, reason string) {
	summary.Coverage = CoverageIncomplete
	summary.Verdict = VerdictBlocked
	summary.FailureClass = class
	summary.FailureReason = reason
	summary.ReadOnlyEnforcement.Passed = false
	summary.Summary = "review quorum blocked with incomplete coverage: " + reason
}

func laneCoverageFailure(scope ReviewScope, result LaneResult) (string, string) {
	if result.Output == nil {
		if result.FailureClass == "" && result.FailureReason == "" {
			return FailureClassHard, "lane_missing"
		}
		return classifyIncompleteLane(result.FailureClass, result.FailureReason, "lane_failure_details_missing")
	}
	lane := *result.Output
	if lane.LaneID != result.Config.ID || lane.Provider != result.Config.Provider || lane.Model != result.Config.Model {
		return FailureClassHard, "lane_identity_mismatch"
	}
	if normalizeToken(lane.Verdict) == VerdictBlocked {
		if len(lane.MutationsDelta.Changed) > 0 {
			return FailureClassHard, "read_only_mutation_detected"
		}
		return classifyIncompleteLane(lane.FailureClass, lane.FailureReason, "blocked_lane_failure_missing")
	}
	if result.SessionID == "" {
		return FailureClassHard, "reviewer_session_missing"
	}
	if lane.Scope == nil || !sameScope(scope, *lane.Scope) {
		return FailureClassHard, "lane_scope_mismatch"
	}
	if failures := laneContractFailures(lane); len(failures) != 0 {
		return FailureClassHard, failures[0]
	}
	if reason := readOnlyContractFailure(lane); reason != "" {
		return FailureClassHard, reason
	}
	switch normalizeToken(lane.Verdict) {
	case VerdictPass, VerdictPassWithFindings, VerdictFail:
	default:
		return FailureClassHard, "unknown_verdict_value"
	}
	if class, _ := ClassifyFailure(lane.FailureClass, lane.FailureReason); class != FailureClassNone {
		return FailureClassHard, "completed_lane_failure_metadata_invalid"
	}
	if reason := pinnedReviewEvidenceFailure(scope, lane); reason != "" {
		return FailureClassHard, reason
	}
	return FailureClassNone, ""
}

func classifyIncompleteLane(failureClass, failureReason, fallback string) (string, string) {
	class, reason := ClassifyFailure(failureClass, failureReason)
	if class == FailureClassNone {
		return FailureClassHard, fallback
	}
	return class, reason
}

func pinnedReviewEvidenceFailure(scope ReviewScope, lane LaneOutput) string {
	if strings.TrimSpace(lane.Summary) == "" {
		return "lane_summary_missing"
	}
	if lane.Findings == nil {
		return "lane_findings_missing"
	}
	commitPair := scope.BaseRef + ".." + scope.HeadRef
	if !slices.ContainsFunc(lane.Evidence, func(evidence Evidence) bool {
		return evidence.Kind == "git_diff" && evidence.Value == commitPair
	}) {
		return "lane_diff_evidence_missing"
	}
	for _, finding := range lane.Findings {
		switch {
		case !slices.Contains(scope.Paths, finding.File):
			return "finding_outside_scope"
		case strings.TrimSpace(finding.Title) == "":
			return "finding_title_missing"
		case strings.TrimSpace(finding.Body) == "":
			return "finding_body_missing"
		}
		switch normalizeToken(finding.Severity) {
		case "blocker", "major", "minor", "nit":
		default:
			return "finding_severity_invalid"
		}
	}
	return ""
}

func scopeFailure(scope ReviewScope) string {
	if len(scope.BaseRef) != len(scope.HeadRef) || !fullCommitID(scope.BaseRef) || !fullCommitID(scope.HeadRef) {
		return "invalid_review_commit_ids"
	}
	if scope.BaseRef == scope.HeadRef {
		return "identical_review_commits"
	}
	if len(scope.Paths) == 0 {
		return "review_paths_missing"
	}
	seen := make(map[string]bool, len(scope.Paths))
	for _, path := range scope.Paths {
		if path == "." || !fs.ValidPath(path) || strings.ContainsRune(path, 0) {
			return "invalid_review_path"
		}
		if seen[path] {
			return "duplicate_review_path"
		}
		seen[path] = true
	}
	return ""
}

func fullCommitID(ref string) bool {
	if (len(ref) != 40 && len(ref) != 64) || ref != strings.ToLower(ref) {
		return false
	}
	_, err := hex.DecodeString(ref)
	return err == nil
}

func sameScope(expected, reported ReviewScope) bool {
	return expected.BaseRef == reported.BaseRef && expected.HeadRef == reported.HeadRef &&
		slices.Equal(durableScope(expected).Paths, durableScope(reported).Paths)
}

func durableScope(scope ReviewScope) *ReviewScope {
	scope.Paths = slices.Clone(scope.Paths)
	slices.Sort(scope.Paths)
	return &scope
}
