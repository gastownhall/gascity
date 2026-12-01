package events

import (
	"errors"
	"testing"
)

// latestSeqProvider is a Provider stub whose LatestSeq answers head or err.
type latestSeqProvider struct {
	Provider
	head uint64
	err  error
}

func (p latestSeqProvider) LatestSeq() (uint64, error) { return p.head, p.err }

func TestPlanResume(t *testing.T) {
	tests := []struct {
		name     string
		afterSeq uint64
		head     uint64
		want     ResumePlan
	}{
		{name: "cursor zero replays history", afterSeq: 0, head: 7, want: ResumePlan{AfterSeq: 0}},
		{name: "cursor below head", afterSeq: 3, head: 7, want: ResumePlan{AfterSeq: 3}},
		{name: "cursor equal to head", afterSeq: 7, head: 7, want: ResumePlan{AfterSeq: 7}},
		{
			name: "cursor above head", afterSeq: 50, head: 2,
			want: ResumePlan{AfterSeq: 2, Gap: &ResumeGap{Reason: ResumeGapCursorAhead, RequestedSeq: 50, ResumeSeq: 2, HeadSeq: 2}},
		},
		{
			name: "empty log with cursor", afterSeq: 5, head: 0,
			want: ResumePlan{AfterSeq: 0, Gap: &ResumeGap{Reason: ResumeGapCursorAhead, RequestedSeq: 5, ResumeSeq: 0, HeadSeq: 0}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PlanResume(latestSeqProvider{head: tt.head}, tt.afterSeq)
			if err != nil {
				t.Fatalf("PlanResume: %v", err)
			}
			assertResumePlan(t, got, tt.want)
			assertResumePlan(t, PlanResumeAt(tt.afterSeq, tt.head), tt.want)
		})
	}

	t.Run("latest seq error is returned", func(t *testing.T) {
		boom := errors.New("boom")
		if _, err := PlanResume(latestSeqProvider{err: boom}, 50); !errors.Is(err, boom) {
			t.Fatalf("PlanResume error = %v, want %v", err, boom)
		}
	})
}

func assertResumePlan(t *testing.T, got, want ResumePlan) {
	t.Helper()
	if got.AfterSeq != want.AfterSeq {
		t.Fatalf("AfterSeq = %d, want %d", got.AfterSeq, want.AfterSeq)
	}
	switch {
	case got.Gap == nil && want.Gap == nil:
	case got.Gap == nil || want.Gap == nil:
		t.Fatalf("Gap = %+v, want %+v", got.Gap, want.Gap)
	case *got.Gap != *want.Gap:
		t.Fatalf("Gap = %+v, want %+v", *got.Gap, *want.Gap)
	}
}
