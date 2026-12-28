package contract

import (
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// scriptDials replaces contractDial with one that returns the given errors in
// order (nil means the connection is accepted) and records each attempt's budget.
func scriptDials(t *testing.T, results ...error) *[]time.Duration {
	t.Helper()
	original := contractDial
	t.Cleanup(func() { contractDial = original })
	var budgets []time.Duration
	contractDial = func(_, _ string, timeout time.Duration) (net.Conn, error) {
		budgets = append(budgets, timeout)
		if len(budgets) > len(results) {
			t.Fatalf("unexpected dial attempt %d", len(budgets))
		}
		if err := results[len(budgets)-1]; err != nil {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
		}
		client, server := net.Pipe()
		t.Cleanup(func() { _ = server.Close() })
		return client, nil
	}
	return &budgets
}

func TestContractPortReachableRetriesLocalDialTimeout(t *testing.T) {
	budgets := scriptDials(t, os.ErrDeadlineExceeded, nil)

	if !contractPortReachable("127.0.0.1", "3307") {
		t.Fatal("a server that answers on the second attempt was reported unreachable")
	}
	if len(*budgets) != 2 || (*budgets)[1] <= (*budgets)[0] {
		t.Fatalf("dial budgets = %v, want two attempts, the second one longer", *budgets)
	}
}

func TestContractPortReachableAcceptsAnswerOnLastAttempt(t *testing.T) {
	budgets := scriptDials(t, os.ErrDeadlineExceeded, os.ErrDeadlineExceeded, os.ErrDeadlineExceeded, nil)

	if !contractPortReachable("127.0.0.1", "3307") {
		t.Fatal("a server that answers on the last attempt was reported unreachable")
	}
	if len(*budgets) != 4 {
		t.Fatalf("dial attempts = %d, want 4", len(*budgets))
	}
}

func TestContractPortReachableGivesUpAfterEveryAttemptTimesOut(t *testing.T) {
	budgets := scriptDials(t, os.ErrDeadlineExceeded, os.ErrDeadlineExceeded, os.ErrDeadlineExceeded, os.ErrDeadlineExceeded)

	if contractPortReachable("127.0.0.1", "3307") {
		t.Fatal("a port that never answered was reported reachable")
	}
	if len(*budgets) != len(contractDialTimeouts) {
		t.Fatalf("dial attempts = %d, want %d", len(*budgets), len(contractDialTimeouts))
	}
}

func TestContractPortReachableDoesNotRetryRefusedDial(t *testing.T) {
	budgets := scriptDials(t, os.NewSyscallError("connect", syscall.ECONNREFUSED))

	if contractPortReachable("127.0.0.1", "3307") {
		t.Fatal("a refused port was reported reachable")
	}
	if len(*budgets) != 1 {
		t.Fatalf("dial attempts = %d, want 1", len(*budgets))
	}
}

func TestContractPortReachableDialsRemoteHostOnce(t *testing.T) {
	budgets := scriptDials(t, os.ErrDeadlineExceeded)

	if contractPortReachable("db.example.com", "3307") {
		t.Fatal("a remote host that timed out was reported reachable")
	}
	if len(*budgets) != 1 {
		t.Fatalf("dial attempts = %d, want 1", len(*budgets))
	}
}
