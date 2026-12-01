package events

import (
	"context"
	"errors"
	"testing"
)

type stubHeadProvider struct {
	head uint64
	err  error
}

func (p *stubHeadProvider) Record(Event)                   {}
func (p *stubHeadProvider) List(_ Filter) ([]Event, error) { return nil, nil }
func (p *stubHeadProvider) Watch(context.Context, uint64) (Watcher, error) {
	return nil, nil
}

func (p *stubHeadProvider) LatestSeq() (uint64, error) {
	if p.err != nil {
		return 0, p.err
	}
	return p.head, nil
}
func (p *stubHeadProvider) Close() error { return nil }

func TestPlanResumeAt(t *testing.T) {
	cases := []struct {
		name       string
		afterSeq   uint64
		head       uint64
		wantAfter  uint64
		wantGap    bool
		wantReason ResumeGapReason
	}{
		{name: "zero cursor replays retained history", afterSeq: 0, head: 7, wantAfter: 0},
		{name: "cursor below head is honored", afterSeq: 3, head: 7, wantAfter: 3},
		{name: "cursor equal to head has no gap", afterSeq: 7, head: 7, wantAfter: 7},
		{name: "cursor above head is rebased", afterSeq: 50, head: 2, wantAfter: 2, wantGap: true, wantReason: ResumeGapCursorAhead},
		{name: "cursor above empty log resumes from zero", afterSeq: 5, head: 0, wantAfter: 0, wantGap: true, wantReason: ResumeGapCursorAhead},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := PlanResumeAt(tc.afterSeq, tc.head)
			if plan.AfterSeq != tc.wantAfter {
				t.Fatalf("AfterSeq = %d, want %d", plan.AfterSeq, tc.wantAfter)
			}
			if (plan.Gap != nil) != tc.wantGap {
				t.Fatalf("Gap = %+v, want gap=%v", plan.Gap, tc.wantGap)
			}
			if plan.Gap != nil {
				if plan.Gap.Reason != tc.wantReason {
					t.Fatalf("Gap.Reason = %q, want %q", plan.Gap.Reason, tc.wantReason)
				}
				if plan.Gap.RequestedSeq != tc.afterSeq {
					t.Fatalf("Gap.RequestedSeq = %d, want %d", plan.Gap.RequestedSeq, tc.afterSeq)
				}
				if plan.Gap.ResumeSeq != tc.wantAfter || plan.Gap.HeadSeq != tc.head {
					t.Fatalf("Gap.ResumeSeq = %d, HeadSeq = %d, want resume %d head %d",
						plan.Gap.ResumeSeq, plan.Gap.HeadSeq, tc.wantAfter, tc.head)
				}
			}
		})
	}
}

func TestPlanResume(t *testing.T) {
	plan, err := PlanResume(&stubHeadProvider{head: 2}, 50)
	if err != nil {
		t.Fatalf("PlanResume: %v", err)
	}
	if plan.AfterSeq != 2 || plan.Gap == nil || plan.Gap.Reason != ResumeGapCursorAhead {
		t.Fatalf("plan = %+v, want AfterSeq 2 with a cursor_ahead gap", plan)
	}

	plan, err = PlanResume(&stubHeadProvider{head: 9}, 4)
	if err != nil {
		t.Fatalf("PlanResume: %v", err)
	}
	if plan.AfterSeq != 4 || plan.Gap != nil {
		t.Fatalf("plan = %+v, want honored cursor 4 with no gap", plan)
	}

	wantErr := errors.New("head unreadable")
	if _, err := PlanResume(&stubHeadProvider{err: wantErr}, 4); !errors.Is(err, wantErr) {
		t.Fatalf("PlanResume error = %v, want %v", err, wantErr)
	}
}
