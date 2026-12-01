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

func TestStreamCursorRebase(t *testing.T) {
	t.Run("lowers a live position", func(t *testing.T) {
		c := NewStreamCursor(map[string]uint64{"alpha": 10, "beta": 4})
		c.Rebase("alpha", 2)
		if got := c.Format(); got != "alpha:2,beta:4" {
			t.Fatalf("Format = %q, want alpha:2,beta:4", got)
		}
		if !c.Advance("alpha", 3) {
			t.Fatal("Advance(alpha, 3) rejected a seq above the rebased position")
		}
	})

	t.Run("forgets a departed position", func(t *testing.T) {
		c := NewStreamCursor(map[string]uint64{"alpha": 10, "beta": 4})
		c.Retain(map[string]Provider{"beta": nil})
		c.Rebase("alpha", 1)
		if n := c.departedLen(); n != 0 {
			t.Fatalf("departedLen = %d, want 0 after Rebase", n)
		}
		// A later Attach at a higher seq keeps the rebased position, since the
		// city is live again.
		c.Attach(map[string]uint64{"alpha": 10})
		if seq, ok := c.Resume("alpha"); !ok || seq != 1 {
			t.Fatalf("Resume(alpha) = %d, %v; want 1, true", seq, ok)
		}
		if got := c.Format(); got != "alpha:1,beta:4" {
			t.Fatalf("Format = %q, want alpha:1,beta:4", got)
		}
		if !c.Advance("alpha", 2) {
			t.Fatal("Advance(alpha, 2) rejected the recreated log's next seq")
		}
		// Departing again remembers the rebased position, not the old one.
		c.Retain(map[string]Provider{"beta": nil})
		c.Attach(map[string]uint64{"alpha": 0})
		if seq, _ := c.Resume("alpha"); seq != 2 {
			t.Fatalf("Resume(alpha) after a second departure = %d, want 2", seq)
		}
	})
}
