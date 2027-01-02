package boxchannel

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
)

func TestPreAuthBudgetEnforcesAndReleasesConfiguredConcurrency(t *testing.T) {
	budget := &preAuthBudget{clock: &clock.Fake{Time: time.Unix(100, 0)}, deadline: time.Minute, helloCap: 1024, maxConnections: 1}
	first, err := budget.admit()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := budget.admit(); err == nil {
		t.Fatal("accepted a second unauthenticated connection above the configured cap")
	}
	budget.release(first)
	budget.release(first) // Completion and disconnect cannot return the same slot twice.
	second, err := budget.admit()
	if err != nil {
		t.Fatalf("release leaked the pre-authentication slot: %v", err)
	}
	if first == second {
		t.Fatal("new connection reused an active release identity")
	}
	if _, err := budget.admit(); err == nil {
		t.Fatal("double release minted excess unauthenticated capacity")
	}
}

func TestPreAuthHelloCapAndWholeHandshakeDeadline(t *testing.T) {
	for _, size := range []int{1023, 1024, 1025} {
		fake := &clock.Fake{Time: time.Unix(100, 0)}
		budget := &preAuthBudget{clock: fake, deadline: time.Minute, helloCap: 1024, maxConnections: 1}
		id, err := budget.admit()
		if err != nil {
			t.Fatal(err)
		}
		if err := budget.checkHello(id, size); (err != nil) != (size > 1024) {
			t.Fatalf("hello size %d: err=%v", size, err)
		}
		if size <= 1024 {
			fake.Advance(time.Minute - time.Nanosecond)
			if err := budget.checkHello(id, size); err != nil {
				t.Fatalf("deadline expired early: %v", err)
			}
			fake.Advance(time.Nanosecond)
			if err := budget.checkHello(id, size); err == nil {
				t.Fatal("whole-handshake deadline was ignored at expiry")
			}
		}
	}
}

func TestPreAuthBudgetRejectsInvalidConfiguration(t *testing.T) {
	for _, name := range []string{"deadline", "hello cap", "concurrency"} {
		budget := &preAuthBudget{clock: &clock.Fake{}, deadline: time.Minute, helloCap: 1024, maxConnections: 1}
		switch name {
		case "deadline":
			budget.deadline = 0
		case "hello cap":
			budget.helloCap = 0
		case "concurrency":
			budget.maxConnections = 0
		}
		if _, err := budget.admit(); err == nil {
			t.Errorf("silently defaulted invalid %s configuration", name)
		}
	}
}
