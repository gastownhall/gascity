package beads

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

var (
	_ Tx = (*BdStore)(nil)
	_ Tx = (*CachingStore)(nil)
	_ Tx = (*FileStore)(nil)
	_ Tx = (*MemStore)(nil)
)

func TestIsContainerType(t *testing.T) {
	tests := []struct {
		typ  string
		want bool
	}{
		{"convoy", true},
		{"epic", false},
		{"task", false},
		{"message", false},
		{"", false},
		{"CONVOY", false}, // case-sensitive
	}
	for _, tt := range tests {
		if got := IsContainerType(tt.typ); got != tt.want {
			t.Errorf("IsContainerType(%q) = %v, want %v", tt.typ, got, tt.want)
		}
	}
}

func TestIsMoleculeType(t *testing.T) {
	tests := []struct {
		typ  string
		want bool
	}{
		{"molecule", true},
		{"wisp", true},
		{"task", false},
		{"convoy", false},
		{"step", false},
		{"", false},
		{"MOLECULE", false}, // case-sensitive
	}
	for _, tt := range tests {
		if got := IsMoleculeType(tt.typ); got != tt.want {
			t.Errorf("IsMoleculeType(%q) = %v, want %v", tt.typ, got, tt.want)
		}
	}
}

func TestIsReadyExcludedType(t *testing.T) {
	tests := []struct {
		typ  string
		want bool
	}{
		{"merge-request", true},
		{"gate", true},
		{"molecule", true},
		{"step", true},
		{"convoy", true}, // container type; never actionable Ready work (#3591)
		{"message", true},
		{"session", true},
		{"agent", true},
		{"role", true},
		{"rig", true},
		{"startup-health-episode", true}, // bookkeeping record; never actionable Ready work (ga-o04bfr.1.1)
		{"op", true},                     // conversation operation journal rows (internal/opjournal)
		{"stalled-bead-episode", true},   // stall bookkeeping record (internal/beadstall)
		{"task", false},
		{"wisp", false},
		{"", false},
		{"MOLECULE", false}, // case-sensitive
	}
	for _, tt := range tests {
		if got := IsReadyExcludedType(tt.typ); got != tt.want {
			t.Errorf("IsReadyExcludedType(%q) = %v, want %v", tt.typ, got, tt.want)
		}
	}
}

// A bookkeeping label excludes a bead from Ready whatever its type.
func TestHasReadyExcludedLabel(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		labels []string
		want   bool
	}{
		{"session continuity", []string{"gc:session"}, true},
		{"order tracking", []string{"gc:order-tracking"}, true},
		{"legacy order tracking", []string{"order-tracking"}, true},
		{"op journal op row", []string{"gc:op", "gc:op-conv:gc-7"}, true},       // internal/opjournal
		{"op journal fact row", []string{"gc:fact", "gc:fact-conv:gc-7"}, true}, // internal/opjournal
		{"op journal runtime row", []string{"gc:rt", "gc:rt-conv:gc-7"}, true},  // internal/opjournal
		{"op conversation label alone", []string{"gc:op-conv:gc-7"}, false},
		{"fact conversation label alone", []string{"gc:fact-conv:gc-7"}, false},
		{"runtime conversation label alone", []string{"gc:rt-conv:gc-7"}, false},
		{"unrelated label", []string{"priority:high"}, false},
		{"no labels", nil, false},
		{"case-sensitive", []string{"GC:OP"}, false},
	}
	for _, tt := range tests {
		b := Bead{Status: "open", Type: "task", Labels: tt.labels}
		if got := HasReadyExcludedLabel(b); got != tt.want {
			t.Errorf("%s: HasReadyExcludedLabel(%v) = %v, want %v", tt.name, tt.labels, got, tt.want)
		}
		if got := IsReadyExcludedBead(b); got != tt.want {
			t.Errorf("%s: IsReadyExcludedBead(task %v) = %v, want %v", tt.name, tt.labels, got, tt.want)
		}
		if got := IsReadyCandidate(b, now); got == tt.want {
			t.Errorf("%s: IsReadyCandidate(open task %v) = %v, want %v", tt.name, tt.labels, got, !tt.want)
		}
	}
}

func TestIsReadyCandidate(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	future := now.Add(time.Minute)

	tests := []struct {
		name string
		bead Bead
		want bool
	}{
		{
			name: "open task",
			bead: Bead{Status: "open", Type: "task"},
			want: true,
		},
		{
			name: "closed task",
			bead: Bead{Status: "closed", Type: "task"},
			want: false,
		},
		{
			name: "empty status is not normalized here",
			bead: Bead{Type: "task"},
			want: false,
		},
		{
			name: "ephemeral task",
			bead: Bead{Status: "open", Type: "task", Ephemeral: true},
			want: false,
		},
		{
			name: "no-history task remains durable ready work",
			bead: Bead{Status: "open", Type: "task", NoHistory: true},
			want: true,
		},
		{
			name: "excluded type",
			bead: Bead{Status: "open", Type: "message"},
			want: false,
		},
		{
			name: "nil defer",
			bead: Bead{Status: "open", Type: "task", DeferUntil: nil},
			want: true,
		},
		{
			name: "past defer",
			bead: Bead{Status: "open", Type: "task", DeferUntil: &past},
			want: true,
		},
		{
			name: "future defer",
			bead: Bead{Status: "open", Type: "task", DeferUntil: &future},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsReadyCandidate(tt.bead, now); got != tt.want {
				t.Fatalf("IsReadyCandidate(%+v) = %v, want %v", tt.bead, got, tt.want)
			}
		})
	}
}

// TestReadinessWorkOutcomeDefersToATerminalStep pins which closed
// dependencies have their gc.work_outcome masked for readiness: a formula step
// (gc.step_ref) whose close dispatch reads as a verdict reports no work
// outcome, so the controls that consume the close are offered. That is a step
// with a terminal gc.outcome (pass, fail, skipped, canceled, trimmed as
// dispatch trims it), an attempt root, or a gc.on_fail=abort_scope member,
// whatever gc.outcome either closed with. Everything else reports its
// recorded gc.work_outcome verbatim.
func TestReadinessWorkOutcomeDefersToATerminalStep(t *testing.T) {
	tests := []struct {
		name     string
		metadata map[string]string
		want     string
	}{
		{"no metadata", nil, ""},
		{"work outcome alone", map[string]string{beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"passed step ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"failed step ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"skipped step ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"canceled step ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeCanceled, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"step without an outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"step with an empty outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"step with none outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "none", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"step with missing_root outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeMissingRoot, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"step with unknown outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "unknown", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		// Dispatch trims gc.outcome before it compares it (classifyRetryAttempt,
		// beadOutcomeFailed), so a padded terminal verdict is still a verdict.
		{"step with padded fail outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: " fail ", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"step with tab and newline padded canceled outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "\tcanceled\n", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"step with unicode-space padded pass outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "\u00a0pass\u3000", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		// Dispatch compares verdicts case-sensitively: FAIL is no verdict for
		// a step that is neither an attempt root nor an abort_scope member.
		{"step with upper-case fail outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "FAIL", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		// A retry attempt's control judges every close: it retries a missing
		// or unrecognized gc.outcome (missing_outcome, invalid_outcome_value).
		{"retry attempt without an outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review.attempt.1", beadmeta.LogicalBeadIDMetadataKey: "gc-1", beadmeta.AttemptMetadataKey: "1", beadmeta.RetryAttemptMetadataKey: "1", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"retry attempt with an unrecognized outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review.attempt.1", beadmeta.LogicalBeadIDMetadataKey: "gc-1", beadmeta.AttemptMetadataKey: "1", beadmeta.OutcomeMetadataKey: "blocked", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"retry attempt with upper-case fail outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review.attempt.1", beadmeta.LogicalBeadIDMetadataKey: "gc-1", beadmeta.RetryAttemptMetadataKey: "2", beadmeta.OutcomeMetadataKey: "FAIL", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"v1 retry-run attempt without an outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review.run.1", beadmeta.LogicalBeadIDMetadataKey: "gc-1", beadmeta.KindMetadataKey: beadmeta.KindRetryRun, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		// A store without graph apply creates a compiled attempt before its
		// control, so gc.control_for is the attempt's only lineage stamp.
		{"compiled attempt naming only its control ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review.attempt.1", beadmeta.ControlForMetadataKey: "review", beadmeta.AttemptMetadataKey: "1", beadmeta.RetryAttemptMetadataKey: "1", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"control naming the step it serves keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review-scope-check", beadmeta.ControlForMetadataKey: "review", beadmeta.KindMetadataKey: beadmeta.KindScopeCheck, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"step with a logical bead id but no attempt keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.LogicalBeadIDMetadataKey: "gc-1", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"step with attempt counters but no logical bead id keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.AttemptMetadataKey: "1", beadmeta.RetryAttemptMetadataKey: "1", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		// An abort_scope member's scope-check fails the scope on any close but
		// pass, skipped or canceled.
		{"abort_scope member without an outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OnFailMetadataKey: beadmeta.OnFailAbortScope, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"abort_scope member with unknown outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OnFailMetadataKey: beadmeta.OnFailAbortScope, beadmeta.OutcomeMetadataKey: "unknown", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"padded abort_scope member without an outcome ignores blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OnFailMetadataKey: " abort_scope\t", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, ""},
		{"member with another on_fail and no outcome keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OnFailMetadataKey: "continue", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"failed step with abandoned outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeAbandoned}, ""},
		{"unknown-outcome step keeps a nonblocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: "unknown", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeShipped}, beadmeta.WorkOutcomeShipped},
		{"passed step with shipped outcome", map[string]string{beadmeta.StepRefMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeShipped}, ""},
		// A plain work bead (no gc.step_ref) is not a control-plane step: the
		// core mol-do-work formula stamps gc.outcome=pass on the work bead
		// itself, including blocked/abandoned closes, so gc.outcome must not
		// mask its blocked work outcome.
		{"work bead with pass keeps blocked work outcome", map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"work bead with fail keeps blocked work outcome", map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"work bead with skipped keeps blocked work outcome", map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"work bead with canceled keeps blocked work outcome", map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomeCanceled, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"work bead with empty step ref keeps blocked work outcome", map[string]string{beadmeta.StepRefMetadataKey: "", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"work bead with only a step id keeps blocked work outcome", map[string]string{beadmeta.StepIDMetadataKey: "review", beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"attempt-shaped work bead keeps blocked work outcome", map[string]string{beadmeta.LogicalBeadIDMetadataKey: "gc-1", beadmeta.AttemptMetadataKey: "1", beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
		{"abort_scope work bead keeps blocked work outcome", map[string]string{beadmeta.OnFailMetadataKey: beadmeta.OnFailAbortScope, beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, beadmeta.WorkOutcomeBlocked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReadinessWorkOutcome(tt.metadata); got != tt.want {
				t.Fatalf("ReadinessWorkOutcome(%v) = %q, want %q", tt.metadata, got, tt.want)
			}
			if tt.want == "" && !DependencySatisfied("closed", ReadinessWorkOutcome(tt.metadata)) {
				t.Fatalf("a closed formula step whose close dispatch reads as a verdict must satisfy its dependents (%v)", tt.metadata)
			}
		})
	}
}

// TestDependencySatisfied pins the exact truth table a blocking dependency
// must satisfy before its dependent can be considered ready: a dependency
// that is still open never satisfies (regardless of any work_outcome value
// left over from a prior close/reopen cycle), and a closed dependency
// satisfies unless it was explicitly closed as gc.work_outcome=blocked. A
// closed dependency carrying no work_outcome at all (the legacy/pre-ADR-0009
// case) must still satisfy — that's the backward-compat guarantee.
func TestDependencySatisfied(t *testing.T) {
	tests := []struct {
		name           string
		depStatus      string
		depWorkOutcome string
		want           bool
	}{
		{"open dependency never satisfies", "open", "", false},
		{"open dependency with shipped outcome still never satisfies", "open", beadmeta.WorkOutcomeShipped, false},
		{"in_progress dependency never satisfies", "in_progress", beadmeta.WorkOutcomeBlocked, false},
		{"closed with no work_outcome satisfies (legacy backward-compat)", "closed", "", true},
		{"closed shipped satisfies", "closed", beadmeta.WorkOutcomeShipped, true},
		{"closed no-op satisfies", "closed", beadmeta.WorkOutcomeNoOp, true},
		{"closed abandoned satisfies", "closed", beadmeta.WorkOutcomeAbandoned, true},
		{"closed blocked does NOT satisfy", "closed", beadmeta.WorkOutcomeBlocked, false},
		{"closed with unrecognized work_outcome satisfies", "closed", "some-future-value", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DependencySatisfied(tt.depStatus, tt.depWorkOutcome); got != tt.want {
				t.Fatalf("DependencySatisfied(%q, %q) = %v, want %v", tt.depStatus, tt.depWorkOutcome, got, tt.want)
			}
		})
	}
}

func TestTierWispsIncludesNoHistoryRows(t *testing.T) {
	items := []Bead{
		{ID: "issue", Title: "issue", Status: "open", Type: "task"},
		{ID: "no-history", Title: "no-history", Status: "open", Type: "task", NoHistory: true},
		{ID: "ephemeral", Title: "ephemeral", Status: "open", Type: "task", Ephemeral: true},
	}

	wisps := ApplyListQuery(items, ListQuery{TierMode: TierWisps, AllowScan: true})
	if got := idsOf(wisps); got != "no-history,ephemeral" {
		t.Fatalf("TierWisps IDs = %s, want no-history,ephemeral", got)
	}

	issues := ApplyListQuery(items, ListQuery{TierMode: TierIssues, AllowScan: true})
	if got := idsOf(issues); got != "issue,no-history" {
		t.Fatalf("TierIssues IDs = %s, want issue,no-history", got)
	}
}

func idsOf(items []Bead) string {
	out := ""
	for i, item := range items {
		if i > 0 {
			out += ","
		}
		out += item.ID
	}
	return out
}

func TestListQueryCreatedBeforeFiltersBeforeLimit(t *testing.T) {
	base := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	items := []Bead{
		{ID: "newer-2", Title: "newer 2", Status: "closed", CreatedAt: base.Add(2 * time.Minute), Labels: []string{"order-run:digest"}},
		{ID: "newer-1", Title: "newer 1", Status: "closed", CreatedAt: base.Add(time.Minute), Labels: []string{"order-run:digest"}},
		{ID: "older-2", Title: "older 2", Status: "closed", CreatedAt: base.Add(-2 * time.Minute), Labels: []string{"order-run:digest"}},
		{ID: "older-1", Title: "older 1", Status: "closed", CreatedAt: base.Add(-time.Minute), Labels: []string{"order-run:digest"}},
	}

	got := ApplyListQuery(items, ListQuery{
		Label:         "order-run:digest",
		CreatedBefore: base,
		Limit:         1,
		IncludeClosed: true,
		Sort:          SortCreatedDesc,
	})

	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1: %+v", len(got), got)
	}
	if got[0].ID != "older-1" {
		t.Fatalf("got[0].ID = %q, want older-1", got[0].ID)
	}
}

func TestListQueryHasFilterIncludesUpdatedBefore(t *testing.T) {
	query := ListQuery{UpdatedBefore: time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)}

	if !query.HasFilter() {
		t.Fatal("HasFilter() = false, want true for UpdatedBefore")
	}
}

func TestListQueryHasFilterIncludesAssignees(t *testing.T) {
	query := ListQuery{Assignees: []string{"rig/builder", "rig/validator"}}

	if !query.HasFilter() {
		t.Fatal("HasFilter() = false, want true for Assignees")
	}
}

func TestListQueryMatchesAnyAssignee(t *testing.T) {
	query := ListQuery{Assignees: []string{"rig/builder", "rig/validator"}}

	if !query.Matches(Bead{ID: "match", Assignee: "rig/validator"}) {
		t.Fatal("Matches() = false, want true for listed assignee")
	}
	if query.Matches(Bead{ID: "miss", Assignee: "rig/reviewer"}) {
		t.Fatal("Matches() = true, want false for unlisted assignee")
	}
}

func TestListQueryValidateRejectsAssigneeAndAssignees(t *testing.T) {
	query := ListQuery{
		Assignee:  "rig/builder",
		Assignees: []string{"rig/validator"},
	}

	err := query.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want error")
	}
	if got, want := err.Error(), "ListQuery: Assignee and Assignees are mutually exclusive"; got != want {
		t.Fatalf("Validate() error = %q, want %q", got, want)
	}
}

func TestListQueryUpdatedBeforeMatchesReferenceTimestampBoundaries(t *testing.T) {
	cutoff := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		bead Bead
		want bool
	}{
		{
			name: "updated before cutoff matches",
			bead: Bead{
				ID:        "updated-before",
				Status:    "open",
				CreatedAt: cutoff.Add(-time.Hour),
				UpdatedAt: cutoff.Add(-time.Nanosecond),
			},
			want: true,
		},
		{
			name: "updated equal cutoff is excluded",
			bead: Bead{
				ID:        "updated-equal",
				Status:    "open",
				CreatedAt: cutoff.Add(-time.Hour),
				UpdatedAt: cutoff,
			},
			want: false,
		},
		{
			name: "updated after cutoff is excluded even when created before",
			bead: Bead{
				ID:        "updated-after",
				Status:    "open",
				CreatedAt: cutoff.Add(-time.Hour),
				UpdatedAt: cutoff.Add(time.Nanosecond),
			},
			want: false,
		},
		{
			name: "zero updated falls back to created before cutoff",
			bead: Bead{
				ID:        "created-before",
				Status:    "open",
				CreatedAt: cutoff.Add(-time.Nanosecond),
			},
			want: true,
		},
		{
			name: "zero updated falls back to created equal cutoff",
			bead: Bead{
				ID:        "created-equal",
				Status:    "open",
				CreatedAt: cutoff,
			},
			want: false,
		},
		{
			name: "zero updated falls back to created after cutoff",
			bead: Bead{
				ID:        "created-after",
				Status:    "open",
				CreatedAt: cutoff.Add(time.Nanosecond),
			},
			want: false,
		},
	}

	query := ListQuery{UpdatedBefore: cutoff}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := query.Matches(tt.bead); got != tt.want {
				t.Fatalf("Matches() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestListQueryMatchesIgnoresUpdatedAtWhenUpdatedBeforeZero(t *testing.T) {
	bead := Bead{
		ID:        "future-update",
		Status:    "open",
		CreatedAt: time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 4, 21, 12, 0, 0, 0, time.UTC),
	}

	if !(ListQuery{}).Matches(bead) {
		t.Fatal("Matches() = false, want true when UpdatedBefore is zero")
	}
}

// TestConditionalWriterErrorIdentity pins the errors.As/Is identity of the four
// ConditionalWriter error classes. The load-bearing case: exhaustion (the store
// could not get a clean shot) must be distinguishable from a genuine precondition
// failure (the caller lost the race) — the C6 self-win contract depends on it.
func TestConditionalWriterErrorIdentity(t *testing.T) {
	pfe := &PreconditionFailedError{ID: "gc-1", Expected: 4, Current: 7, Raw: `{"code":"precondition_failed"}`}
	cas := &CASRetriesExhaustedError{ID: "gc-1", Key: "gc.exclusive_drain_reservation", Attempts: 4, LastRevision: 12}
	gre := &GateRefusalError{ID: "gc-1", Verb: "close", Code: "close-authority", Raw: `{"code":"close-authority"}`}

	var asPFE *PreconditionFailedError
	if !errors.As(error(pfe), &asPFE) {
		t.Fatal("errors.As did not match *PreconditionFailedError")
	}
	if asPFE.Expected != 4 || asPFE.Current != 7 {
		t.Fatalf("Expected/Current = %d/%d, want 4/7", asPFE.Expected, asPFE.Current)
	}
	if s := pfe.Error(); !strings.Contains(s, "gc-1") || !strings.Contains(s, "4") || !strings.Contains(s, "7") {
		t.Fatalf("PreconditionFailedError.Error() = %q, want ID+Expected+Current", s)
	}

	// Exhaustion is a DISTINCT type from precondition-failed, both directions.
	var pfeFromCAS *PreconditionFailedError
	if errors.As(error(cas), &pfeFromCAS) {
		t.Fatal("CASRetriesExhaustedError must NOT match *PreconditionFailedError")
	}
	var casFromPFE *CASRetriesExhaustedError
	if errors.As(error(pfe), &casFromPFE) {
		t.Fatal("PreconditionFailedError must NOT match *CASRetriesExhaustedError")
	}
	var asCAS *CASRetriesExhaustedError
	if !errors.As(error(cas), &asCAS) {
		t.Fatal("errors.As did not match *CASRetriesExhaustedError")
	}

	// Gate refusal is distinct and is NOT the unsupported sentinel (a policy
	// refusal must never latch the store incapable).
	var asGRE *GateRefusalError
	if !errors.As(error(gre), &asGRE) {
		t.Fatal("errors.As did not match *GateRefusalError")
	}
	if errors.Is(error(gre), ErrConditionalWriteUnsupported) {
		t.Fatal("GateRefusalError must not be ErrConditionalWriteUnsupported")
	}

	// The unsupported sentinel matches itself and no structured class.
	if !errors.Is(ErrConditionalWriteUnsupported, ErrConditionalWriteUnsupported) {
		t.Fatal("ErrConditionalWriteUnsupported must match itself")
	}
	var pfeFromSentinel *PreconditionFailedError
	if errors.As(ErrConditionalWriteUnsupported, &pfeFromSentinel) {
		t.Fatal("ErrConditionalWriteUnsupported must not match *PreconditionFailedError")
	}

	// IsX helpers mirror the IsPartialResult convention (bdstore.go).
	if !IsConditionalWriteUnsupported(ErrConditionalWriteUnsupported) {
		t.Fatal("IsConditionalWriteUnsupported(sentinel) = false")
	}
	if !IsPreconditionFailed(error(pfe)) || IsPreconditionFailed(error(cas)) {
		t.Fatal("IsPreconditionFailed misclassified")
	}
	if !IsCASRetriesExhausted(error(cas)) || IsCASRetriesExhausted(error(pfe)) {
		t.Fatal("IsCASRetriesExhausted misclassified")
	}
	if !IsGateRefusal(error(gre)) || IsGateRefusal(error(pfe)) {
		t.Fatal("IsGateRefusal misclassified")
	}
}

// TestBeadRevisionWireInvisible proves the store-internal Revision field stays
// off every JSON wire path (json:"-"), so TestOpenAPISpecInSync and the bd
// decode corpus are byte-untouched until the S4 wire promotion flips the tag.
func TestBeadRevisionWireInvisible(t *testing.T) {
	data, err := json.Marshal(Bead{ID: "gc-1", Revision: 99})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "revision") {
		t.Fatalf("Bead JSON leaked the revision field: %s", data)
	}
	var b Bead
	if err := json.Unmarshal([]byte(`{"id":"gc-1","revision":42}`), &b); err != nil {
		t.Fatal(err)
	}
	if b.Revision != 0 {
		t.Fatalf("Bead.Revision decoded from wire = %d, want 0 (field is json:%q)", b.Revision, "-")
	}
}

// TestBdIssueDecodesRevision proves the store-internal revision is carried
// losslessly by the bd decode envelope (bdIssue) and stamped onto Bead by
// toBead — the population path that survives Bead's json:"-" wire tag.
func TestBdIssueDecodesRevision(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want int64
	}{
		{name: "decimal string beyond JS safe integer", raw: `"9007199254740993"`, want: 9007199254740993},
		{name: "maximum signed decimal string", raw: `"9223372036854775807"`, want: math.MaxInt64},
		{name: "minimum signed decimal string", raw: `"-9223372036854775808"`, want: math.MinInt64},
		{name: "legacy integer", raw: `7`, want: 7},
		{name: "json null is the no-revision sentinel", raw: `null`, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var issue bdIssue
			if err := json.Unmarshal([]byte(`{"id":"gc-1","revision":`+tt.raw+`}`), &issue); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if got := issue.toBead().Revision; got != tt.want {
				t.Fatalf("toBead().Revision = %d, want %d", got, tt.want)
			}
		})
	}

	var absent bdIssue
	if err := json.Unmarshal([]byte(`{"id":"gc-1"}`), &absent); err != nil {
		t.Fatal(err)
	}
	if got := absent.toBead().Revision; got != 0 {
		t.Fatalf("toBead().Revision (absent) = %d, want 0", got)
	}
}

func TestBdIssueRejectsInvalidRevision(t *testing.T) {
	for _, raw := range []string{
		`"not-a-revision"`,
		`"1.5"`,
		`1.5`,
		`"9223372036854775808"`,
		`"-9223372036854775809"`,
	} {
		t.Run(raw, func(t *testing.T) {
			var issue bdIssue
			if err := json.Unmarshal([]byte(`{"id":"gc-1","revision":`+raw+`}`), &issue); err == nil {
				t.Fatalf("json.Unmarshal revision %s succeeded, want error", raw)
			}
		})
	}
}

// TestTerminalFormulaStepReleasesDependentsDespiteBlockedWorkOutcome pins
// issue #8153: a formula step (gc.step_ref) that closed with a terminal
// gc.outcome must release the control beads that depend on it, even when the
// worker recorded gc.work_outcome=blocked. Otherwise the retry/scope control
// that has to consume the verdict is never ready and the workflow root
// strands.
func TestTerminalFormulaStepReleasesDependentsDespiteBlockedWorkOutcome(t *testing.T) {
	for _, outcome := range []string{beadmeta.OutcomePass, beadmeta.OutcomeFail, beadmeta.OutcomeSkipped, beadmeta.OutcomeCanceled} {
		t.Run(outcome, func(t *testing.T) {
			step := map[string]string{
				beadmeta.StepRefMetadataKey:     "review",
				beadmeta.OutcomeMetadataKey:     outcome,
				beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
			}
			if !DependencySatisfied("closed", ReadinessWorkOutcome(step)) {
				t.Fatalf("closed formula step with gc.outcome=%s and gc.work_outcome=blocked does not satisfy its dependents (ReadinessWorkOutcome=%q): the control consuming the verdict is never ready", outcome, ReadinessWorkOutcome(step))
			}
			if DependencySatisfied("open", ReadinessWorkOutcome(step)) {
				t.Fatalf("an open formula step with gc.outcome=%s must still withhold its dependents", outcome)
			}
			if step[beadmeta.WorkOutcomeMetadataKey] != beadmeta.WorkOutcomeBlocked {
				t.Fatalf("ReadinessWorkOutcome mutated the step metadata: %v", step)
			}
		})
	}
}
