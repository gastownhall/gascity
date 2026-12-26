package beads

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/steveyegge/beads/issueops"
)

// errCapabilityAbsentStandIn stands in for the beads http client's
// wire.ErrCapabilityAbsent, which gc cannot import.
var errCapabilityAbsentStandIn = errors.New("bd serve does not advertise the capability this operation needs")

// libraryCapabilityRefusal mirrors the beads http client's *wire.CapabilityError,
// the refusal gc's in-process http lane gets when a `bd connect` server does
// not advertise a capability an operation needs: it renders bd's text and
// unwraps to both the absent-capability sentinel and an
// issueops.ErrUnsupported naming the token. text, when set, replaces bd's
// rendering, so a test can prove the typed path does not read the text.
type libraryCapabilityRefusal struct {
	op, capability, text string
}

func (e *libraryCapabilityRefusal) Error() string {
	if e.text != "" {
		return e.text
	}
	return fmt.Sprintf("bd serve at https://hosted.example (bd_version 1.4.0-rc.4) does not advertise capability %q, which %s requires", e.capability, e.op)
}

func (e *libraryCapabilityRefusal) Unwrap() []error {
	return []error{errCapabilityAbsentStandIn, &issueops.ErrUnsupported{Op: e.op, Backend: "http", Capability: e.capability}}
}

func TestNativeApplyGraphPlanReportsAnUnadvertisedBatchApplyAsUnsupported(t *testing.T) {
	spy := newGraphApplyBatchSpy()
	spy.recorder.err = &libraryCapabilityRefusal{op: "applyBatch", capability: "issues.batchApply"}
	store := newNativeDoltStoreForTest(spy)

	_, err := store.ApplyGraphPlanWithStorage(context.Background(), &GraphApplyPlan{Nodes: []GraphApplyNode{{Key: "root", Title: "Root"}}}, StorageDefault)
	if !errors.Is(err, ErrGraphApplyUnsupported) {
		t.Fatalf("error = %v, want it to wrap ErrGraphApplyUnsupported", err)
	}
	if !IsGraphApplyUnsupported(err) {
		t.Fatalf("IsGraphApplyUnsupported(%v) = false, want true", err)
	}
	var unsupported *issueops.ErrUnsupported
	if !errors.As(err, &unsupported) || unsupported.Capability != "issues.batchApply" {
		t.Fatalf("error = %v, want the library's refusal kept in the chain", err)
	}
	if len(spy.recorder.requests) != 1 {
		t.Fatalf("ApplyBatch calls = %d, want 1", len(spy.recorder.requests))
	}
}

func TestNativeApplyGraphPlanKeepsOtherRefusalsSupported(t *testing.T) {
	for _, refusal := range []error{
		&libraryCapabilityRefusal{op: "applyBatch", capability: "issues.create.gates"},
		errors.New("validation failed: item 0: title is required"),
	} {
		spy := newGraphApplyBatchSpy()
		spy.recorder.err = refusal
		store := newNativeDoltStoreForTest(spy)

		_, err := store.ApplyGraphPlanWithStorage(context.Background(), &GraphApplyPlan{Nodes: []GraphApplyNode{{Key: "root", Title: "Root"}}}, StorageDefault)
		if err == nil {
			t.Fatalf("refusal %v: ApplyGraphPlanWithStorage error = nil", refusal)
		}
		if errors.Is(err, ErrGraphApplyUnsupported) || IsGraphApplyUnsupported(err) {
			t.Fatalf("error = %v classified as an unsupported graph apply, want an ordinary failure", err)
		}
	}
}

func TestIsGraphApplyUnsupportedReadsTheLibrarysTypedRefusal(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "batch apply token, unfamiliar text",
			err:  fmt.Errorf("native graph apply: %w", &libraryCapabilityRefusal{op: "applyBatch", capability: "issues.batchApply", text: "refused"}),
			want: true,
		},
		{
			name: "batch apply sub-capability",
			err:  &issueops.ErrUnsupported{Op: "BatchApplier.ApplyBatch", Backend: "http", Capability: "issues.batchApply.depAddLineage"},
			want: true,
		},
		{
			// An operation-only refusal names no capability the server lacks: in
			// beads 1.4 it is the http client's own refusal to encode a member,
			// against a server that may well serve batch apply. It is not a
			// fallback trigger.
			name: "the batch applier with no token",
			err:  fmt.Errorf("native graph apply: %w", &issueops.ErrUnsupported{Op: "BatchApplier.ApplyBatch", Backend: "http"}),
			want: false,
		},
		{
			// A server that caps a batch at 100 items lacks issues.batchApplyLarge;
			// the prefix covers it, so a large plan falls back too.
			name: "the large-batch token",
			err:  &issueops.ErrUnsupported{Op: "applyBatch", Backend: "http", Capability: "issues.batchApplyLarge"},
			want: true,
		},
		{
			name: "the library's own rendering",
			err:  errors.New(`native graph apply: operation "applyBatch" not supported by the http backend (capability "issues.batchApply" not advertised)`),
			want: true,
		},
		{
			name: "another operation",
			err:  &issueops.ErrUnsupported{Op: "Heartbeater.Heartbeat", Backend: "http", Capability: "issues.heartbeat"},
			want: false,
		},
		{
			name: "batch apply needing another capability",
			err:  &issueops.ErrUnsupported{Op: "applyBatch", Backend: "http", Capability: "issues.create.gates"},
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsGraphApplyUnsupported(tc.err); got != tc.want {
				t.Fatalf("IsGraphApplyUnsupported(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsCapabilityRefusal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		token string
		want  bool
	}{
		{name: "typed delete refusal", err: &issueops.ErrUnsupported{Op: "deleteIssues", Backend: "http", Capability: "issues.delete"}, token: "issues.delete", want: true},
		{name: "bd's delete refusal", err: errors.New(`exit status 1: bd serve at http://h:1 (bd_version 1.4.2) does not advertise capability "issues.delete", which deleteIssues requires`), token: "issues.delete", want: true},
		{name: "another token", err: &issueops.ErrUnsupported{Op: "deleteIssues", Backend: "http", Capability: "issues.delete"}, token: "issues.heartbeat", want: false},
		{name: "a delete failure that is not a refusal", err: errors.New("exit status 1: Error: delete e2e-1: 503 Service Unavailable"), token: "issues.delete", want: false},
		{name: "no token", err: &issueops.ErrUnsupported{Op: "deleteIssues", Backend: "http", Capability: "issues.delete"}, token: "", want: false},
		{name: "nil", err: nil, token: "issues.delete", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCapabilityRefusal(tc.err, tc.token); got != tc.want {
				t.Fatalf("IsCapabilityRefusal(%v, %q) = %v, want %v", tc.err, tc.token, got, tc.want)
			}
		})
	}
}
