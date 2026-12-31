package beads

// The shape of the error a library-extension store's census returns when
// every read fails. cmd/gc's containment recheck classifies that error
// (workStoreGaveNoAnswer) and its tests build it with the same shape, so the
// shape is pinned here on the real read path: ListFullScan of a store with a
// reopen hook, as the store factory arms one.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
	"github.com/steveyegge/beads/issueops"
)

// failingCensusStore is a reopen-armed library-extension store whose every
// listing fails with failure, under a short read retry window.
func failingCensusStore(failure error) *NativeDoltStore {
	failing := closableReaderSpy{&nativeDoltReaderSpy{
		list: func(context.Context, issueops.ListRequest) (issueops.IssuePage, error) {
			return issueops.IssuePage{}, failure
		},
	}}
	store := newNativeDoltStoreForTest(failing)
	store.markLibraryExtensionStore()
	store.readRetryBudgetOverride = 50 * time.Millisecond
	store.reopen = func(context.Context) (beadslib.Storage, error) { return failing, nil }
	return store
}

// TestListFullScanRetryBudgetErrorShape: a refused connection the census
// keeps re-sending comes back as the retry window's deadline wrapped beside
// the last cause, both reachable through errors.Is, in exactly the text
// nativeReadRetryBudgetError renders. A problem answer from the server is not
// re-sent: it comes back as it was, its status intact.
func TestListFullScanRetryBudgetErrorShape(t *testing.T) {
	refused := fmt.Errorf("listIssues: %w", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})
	_, err := ListFullScan(failingCensusStore(refused), remoteScanCensusQuery)
	if err == nil {
		t.Fatal("a census whose every read was refused succeeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("census error %q: deadline in chain %v, refusal in chain %v; want both", err, errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.ECONNREFUSED))
	}
	if want := fmt.Sprintf("native Dolt read retry budget exhausted (%v), last error: %v", context.DeadlineExceeded, refused); err.Error() != want {
		t.Fatalf("census error = %q, want %q", err.Error(), want)
	}

	if cause := ReadRetryBudgetCause(err); !errors.Is(cause, refused) {
		t.Fatalf("ReadRetryBudgetCause(%q) = %v; want the refusal itself", err, cause)
	}

	for _, status := range []int{503, 500} {
		answer := fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: status, Code: "X"})
		_, err := ListFullScan(failingCensusStore(answer), remoteScanCensusQuery)
		var prob *bdhttp.ProblemError
		if !errors.As(err, &prob) || prob.Status != status || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("census error for a %d answer = %q, want the answer itself with no retry deadline", status, err)
		}
		if ReadRetryBudgetCause(err) != nil {
			t.Fatalf("census error for a %d answer = %q reads as a retried read", status, err)
		}
	}
}

// TestListFullScanRetriesEveryDialFailure: the census re-sends a dial that
// failed for any reason, not only a refusal (an unreachable host or network,
// a failed name lookup), and when its window runs out returns the same
// retry-budget error, whose last cause ReadRetryBudgetCause hands back.
func TestListFullScanRetriesEveryDialFailure(t *testing.T) {
	for name, dialErr := range map[string]error{
		"no route to host":    os.NewSyscallError("connect", syscall.EHOSTUNREACH),
		"network unreachable": os.NewSyscallError("connect", syscall.ENETUNREACH),
		"name lookup failed":  &net.DNSError{Err: "server misbehaving", Name: "hosted-bd", IsTemporary: true},
	} {
		failure := fmt.Errorf("listIssues: %w", &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 7), Port: 443}, Err: dialErr})
		_, err := ListFullScan(failingCensusStore(failure), remoteScanCensusQuery)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s: census error %q carries no retry deadline; the dial was not re-sent", name, err)
		}
		cause := ReadRetryBudgetCause(err)
		if !errors.Is(cause, failure) || !errors.Is(cause, dialErr) {
			t.Fatalf("%s: ReadRetryBudgetCause(%q) = %v; want the dial failure itself", name, err, cause)
		}
	}
}

// TestReadRetryBudgetCause pins the accessor: the last failure, found through
// wrappers and error trees, the deadline when no attempt failed, and nothing
// for an error that is not a retried read.
func TestReadRetryBudgetCause(t *testing.T) {
	last := errors.New("last failure")
	budget := NewReadRetryBudgetError(context.DeadlineExceeded, last)
	for name, err := range map[string]error{
		"bare":      budget,
		"wrapped":   fmt.Errorf("reading work store: %w", budget),
		"in a join": errors.Join(errors.New("other"), fmt.Errorf("census: %w", budget)),
	} {
		if cause := ReadRetryBudgetCause(err); !errors.Is(cause, last) || errors.Is(cause, context.DeadlineExceeded) {
			t.Errorf("%s: ReadRetryBudgetCause = %v; want the last failure", name, cause)
		}
	}
	if cause := ReadRetryBudgetCause(NewReadRetryBudgetError(context.DeadlineExceeded, nil)); !errors.Is(cause, context.DeadlineExceeded) {
		t.Errorf("no failed attempt: ReadRetryBudgetCause = %v; want the deadline", cause)
	}
	if ReadRetryBudgetCause(fmt.Errorf("x: %w", context.DeadlineExceeded)) != nil {
		t.Error("a bare deadline reads as a retried read")
	}
	if got, want := NewReadRetryBudgetError(context.DeadlineExceeded, nil).Error(), "native Dolt read retry budget exhausted: context deadline exceeded"; got != want {
		t.Errorf("no failed attempt: text %q, want %q", got, want)
	}
	if !errors.Is(budget, context.DeadlineExceeded) || !errors.Is(budget, last) {
		t.Error("the retry-budget error does not unwrap to both its deadline and its last failure")
	}
}
