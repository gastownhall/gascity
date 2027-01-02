package dispatch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/reviewquorum"
	"github.com/gastownhall/gascity/internal/session"
)

func processReviewQuorumFinalize(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	meta := bead.Metadata
	rootID := meta[beadmeta.RootBeadIDMetadataKey]
	subject := strings.TrimSpace(meta[beadmeta.ReviewQuorumSubjectMetadataKey])
	if subject == "" {
		subject = rootID
	}
	scope := reviewquorum.ReviewScope{
		BaseRef: meta[beadmeta.ReviewQuorumBaseRefMetadataKey],
		HeadRef: meta[beadmeta.ReviewQuorumHeadRefMetadataKey],
	}
	if raw := meta[beadmeta.ReviewQuorumPathsMetadataKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &scope.Paths); err != nil {
			opts.tracef("review-quorum-finalize bead=%s invalid review_paths: %v", bead.ID, err)
			scope.Paths = nil
		}
	}
	lanes := [2]reviewquorum.LaneResult{
		{Config: reviewquorum.LaneConfig{
			ID: meta[beadmeta.ReviewQuorumLaneOneIDMetadataKey], Provider: meta[beadmeta.ReviewQuorumLaneOneProviderMetadataKey],
			Model: meta[beadmeta.ReviewQuorumLaneOneModelMetadataKey],
		}},
		{Config: reviewquorum.LaneConfig{
			ID: meta[beadmeta.ReviewQuorumLaneTwoIDMetadataKey], Provider: meta[beadmeta.ReviewQuorumLaneTwoProviderMetadataKey],
			Model: meta[beadmeta.ReviewQuorumLaneTwoModelMetadataKey],
		}},
	}
	laneByID := map[string]*reviewquorum.LaneResult{lanes[0].Config.ID: &lanes[0], lanes[1].Config.ID: &lanes[1]}
	deps, err := store.DepList(bead.ID, "down")
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: reading quorum dependencies: %w", bead.ID, err)
	}
	for _, dep := range deps {
		if dep.Type != "blocks" || isExternalDependencyRef(dep.DependsOnID) {
			continue
		}
		blocker, err := store.Get(dep.DependsOnID)
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: reading quorum blocker %s: %w", bead.ID, dep.DependsOnID, err)
		}
		if blocker.Status != "closed" {
			return ControlResult{}, ErrControlPending
		}
		if rootID == "" || blocker.Metadata[beadmeta.RootBeadIDMetadataKey] != rootID || blocker.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindRetry {
			continue
		}
		laneID := blocker.Metadata[beadmeta.ReviewQuorumLaneMetadataKey]
		lane := laneByID[laneID]
		if laneID == "" || lane == nil {
			continue
		}
		if lane.BeadID != "" {
			lane.Output = nil
			lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "duplicate_lane_beads"
			continue
		}
		if err := readReviewQuorumLane(store, blocker, lane, opts); err != nil {
			return ControlResult{}, fmt.Errorf("%s: reading quorum lane %s: %w", bead.ID, blocker.ID, err)
		}
	}

	summary := reviewquorum.FinalizeReview(subject, scope, lanes)
	output, err := json.Marshal(summary)
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: encoding review quorum summary: %w", bead.ID, err)
	}
	outcome := beadmeta.OutcomeFail
	if summary.Coverage == reviewquorum.CoverageComplete && (summary.Verdict == reviewquorum.VerdictPass || summary.Verdict == reviewquorum.VerdictPassWithFindings) {
		outcome = beadmeta.OutcomePass
	}
	closeMeta := controlCompletionMetadata(bead, outcome, beadmeta.FailureClassMetadataKey, beadmeta.FailureReasonMetadataKey)
	closeMeta[beadmeta.OutputJSONMetadataKey] = string(output)
	if outcome == beadmeta.OutcomeFail {
		closeMeta[beadmeta.FailureClassMetadataKey] = summary.FailureClass
		closeMeta[beadmeta.FailureReasonMetadataKey] = summary.FailureReason
	}
	return closeScopedControl(store, bead.ID, closeMeta, "review-quorum-"+summary.Verdict, opts)
}

func readReviewQuorumLane(store beads.GraphStore, logical beads.Bead, lane *reviewquorum.LaneResult, opts ProcessOptions) error {
	lane.BeadID = logical.ID
	attempt, err := findLatestAttemptInView(store, logical, opts)
	if err != nil {
		return err
	}
	if attempt.Status == "closed" {
		lane.AttemptBeadID = attempt.ID
		lane.SessionID = strings.TrimSpace(attempt.Metadata[beadmeta.SessionIDMetadataKey])
	}

	meta := logical.Metadata
	// A soft-failed retry deliberately closes as pass at the graph layer.
	// Classify the terminal retry receipt before looking at any stale output.
	if meta[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass ||
		(meta[beadmeta.FinalDispositionMetadataKey] != "" && meta[beadmeta.FinalDispositionMetadataKey] != beadmeta.DispositionPass) ||
		meta[beadmeta.FailureClassMetadataKey] != "" || meta[beadmeta.FailureReasonMetadataKey] != "" {
		lane.FailureClass = meta[beadmeta.FailureClassMetadataKey]
		lane.FailureReason = meta[beadmeta.FailureReasonMetadataKey]
		if lane.FailureReason == "" {
			lane.FailureReason = "lane_execution_failed"
		}
		return nil
	}
	raw := meta[beadmeta.OutputJSONMetadataKey]
	if strings.TrimSpace(raw) == "" {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "lane_output_missing"
		return nil
	}
	if attempt.Status != "closed" || attempt.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass ||
		attempt.Metadata[beadmeta.OutputJSONMetadataKey] != raw {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "lane_attempt_unverified"
		return nil
	}
	var output *struct {
		reviewquorum.LaneOutput
		MutationsDelta json.RawMessage `json:"mutations_delta"`
	}
	if err := json.Unmarshal([]byte(raw), &output); err != nil || output == nil {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "lane_output_invalid"
		return nil
	}
	if len(output.MutationsDelta) == 0 {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "lane_mutations_delta_missing"
		return nil
	}
	var delta *reviewquorum.MutationsDelta
	mutations := json.NewDecoder(bytes.NewReader(output.MutationsDelta))
	mutations.DisallowUnknownFields()
	if err := mutations.Decode(&delta); err != nil {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "lane_mutations_delta_invalid"
		return nil
	}
	if delta == nil {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, "lane_mutations_delta_missing"
		return nil
	}
	failure, err := verifyReviewQuorumProvider(opts.Sessions, lane.SessionID, lane.Config.Provider)
	if err != nil {
		return err
	}
	if failure != "" {
		lane.FailureClass, lane.FailureReason = reviewquorum.FailureClassHard, failure
		return nil
	}
	output.LaneOutput.MutationsDelta = *delta
	lane.Output = &output.LaneOutput
	return nil
}

func verifyReviewQuorumProvider(sessions beads.SessionStore, sessionID, expected string) (string, error) {
	if sessions == (beads.SessionStore{}) || sessionID == "" {
		return "lane_session_unverified", nil
	}
	sessionRow, err := sessions.Get(sessionID)
	if errors.Is(err, beads.ErrNotFound) {
		return "lane_session_unverified", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading reviewer session %s: %w", sessionID, err)
	}
	if sessionRow.Type != session.BeadType {
		return "lane_session_unverified", nil
	}
	provider := session.ProviderFamilyFromMetadata(sessionRow.Metadata, "")
	if provider == "" {
		return "lane_session_unverified", nil
	}
	if provider != expected {
		return "lane_session_provider_mismatch", nil
	}
	return "", nil
}
