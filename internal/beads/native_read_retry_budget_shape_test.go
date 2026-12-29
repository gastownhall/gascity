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

	for _, status := range []int{503, 500} {
		answer := fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: status, Code: "X"})
		_, err := ListFullScan(failingCensusStore(answer), remoteScanCensusQuery)
		var prob *bdhttp.ProblemError
		if !errors.As(err, &prob) || prob.Status != status || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("census error for a %d answer = %q, want the answer itself with no retry deadline", status, err)
		}
	}
}
