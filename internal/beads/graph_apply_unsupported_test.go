package beads_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// bdBatchApplyRefusal is the failure gc's bd runner returns for `bd create
// --graph --json` in a `bd connect` workspace whose server does not advertise
// issues.batchApply, as a hosted server with no atomic multi-record write does not: bd's exit
// status, then the error of its --json envelope. Captured from bd 1.4.2 (bd
// 1.4.0 prints the same text) against bd serve behind a proxy that withholds
// the capabilities such a server lacks. bd checks the advertised capabilities before
// it dials, so nothing was written.
const bdBatchApplyRefusal = `exit status 1: graph create: bd serve at http://127.0.0.1:53235 (bd_version 1.4.2) does not advertise capability "issues.batchApply", which applyBatch requires`

// refusingGraphRunner fails every bd call with err and counts the calls.
func refusingGraphRunner(err error) (beads.CommandRunner, *int) {
	calls := 0
	return func(string, string, ...string) ([]byte, error) {
		calls++
		return nil, err
	}, &calls
}

func oneNodeGraphPlan() *beads.GraphApplyPlan {
	return &beads.GraphApplyPlan{Nodes: []beads.GraphApplyNode{{Key: "root", Title: "Root"}}}
}

func TestBdStoreApplyGraphPlanReportsAnUnadvertisedBatchApplyAsUnsupported(t *testing.T) {
	runner, calls := refusingGraphRunner(errors.New(bdBatchApplyRefusal))
	s := beads.NewBdStore(t.TempDir(), runner)

	_, err := s.ApplyGraphPlan(t.Context(), oneNodeGraphPlan())
	if !errors.Is(err, beads.ErrGraphApplyUnsupported) {
		t.Fatalf("error = %v, want it to wrap ErrGraphApplyUnsupported", err)
	}
	if !beads.IsGraphApplyUnsupported(err) {
		t.Fatalf("IsGraphApplyUnsupported(%v) = false, want true", err)
	}
	if !strings.HasPrefix(err.Error(), "bd create --graph: ") {
		t.Fatalf("error = %q, want prefix %q", err.Error(), "bd create --graph: ")
	}
	if !strings.Contains(err.Error(), `does not advertise capability "issues.batchApply"`) {
		t.Fatalf("error = %q, want bd's refusal kept for operators", err.Error())
	}
	if *calls != 1 {
		t.Fatalf("runner calls = %d, want exactly 1 (a capability refusal is not retried)", *calls)
	}
}

func TestBdStoreApplyGraphPlanKeepsOtherFailuresSupported(t *testing.T) {
	for _, msg := range []string{
		"exit status 1: Error: invalid graph plan: missing node key",
		"exit status 1: timed out after 45s",
		`exit status 1: graph create: bd serve at http://127.0.0.1:1 (bd_version 1.4.2) does not advertise capability "issues.create.gates", which applyBatch requires`,
	} {
		t.Run(msg, func(t *testing.T) {
			runner, _ := refusingGraphRunner(errors.New(msg))
			s := beads.NewBdStore(t.TempDir(), runner)

			_, err := s.ApplyGraphPlan(t.Context(), oneNodeGraphPlan())
			if err == nil {
				t.Fatal("ApplyGraphPlan error = nil, want the bd failure")
			}
			if errors.Is(err, beads.ErrGraphApplyUnsupported) || beads.IsGraphApplyUnsupported(err) {
				t.Fatalf("error = %v classified as an unsupported graph apply, want it kept as a failure", err)
			}
		})
	}
}

func TestIsGraphApplyUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "sentinel", err: fmt.Errorf("applying: %w", beads.ErrGraphApplyUnsupported), want: true},
		// A wrapper that renders the store's error as text loses the sentinel
		// but keeps bd's words.
		{name: "bd capability refusal text", err: errors.New("applying: bd create --graph: " + bdBatchApplyRefusal), want: true},
		{
			name: "bd refusal of a batch-apply sub-capability",
			err:  errors.New(`exit status 1: graph create: operation "BatchApplier.ApplyBatch" not supported by the http backend (capability "issues.batchApply.depAddLineage" not advertised by bd serve at http://127.0.0.1:1)`),
			want: true,
		},
		{
			name: "bd command-level capability refusal",
			err:  errors.New(`exit status 1: bd create --graph requires server capability "issues.batchApply"; bd serve at http://127.0.0.1:1 does not advertise it`),
			want: true,
		},
		{
			name: "another capability",
			err:  errors.New(`exit status 1: bd serve at http://127.0.0.1:1 (bd_version 1.4.2) does not advertise capability "issues.create.gates", which createIssue requires`),
			want: false,
		},
		{
			name: "batch apply failure that is not a refusal",
			err:  errors.New(`exit status 1: graph create: issues.batchApply: item 2: validation failed: title is required`),
			want: false,
		},
		{name: "timeout", err: errors.New("bd create --graph: timed out after 45s"), want: false},
		{name: "connection reset", err: errors.New("bd create --graph: exit status 1: connection reset by peer"), want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := beads.IsGraphApplyUnsupported(tc.err); got != tc.want {
				t.Fatalf("IsGraphApplyUnsupported(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
