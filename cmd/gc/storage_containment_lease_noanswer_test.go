package main

// Tests for the no-answer rule of the containment lease
// (containmentLease.RecheckFailureNoAnswer): on a remote work store, a lease
// whose recheck failed only because the work store refused or timed out the
// read (a 503 or 429, a deadline or timeout) stays acceptable within its cap;
// every other failure still makes it unacceptable; the bound on its age does
// not move; no lease ever stands for a verdict that was not serving; and a
// local work store and the kill switch are unchanged.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// readRetryBudgetExhausted is the error the native work store's census
// returns when a read it kept re-sending was still failing when its retry
// window ran out: the window's own deadline beside the last cause, built by
// the same constructor the native read uses. TestListFullScanRetryBudgetErrorShape
// pins that the real census read returns it.
func readRetryBudgetExhausted(last error) error {
	return beads.NewReadRetryBudgetError(context.DeadlineExceeded, last)
}

// besideAnotherDeadline is a failure some wrapper other than the native
// read's retry budget reports beside a deadline of its own, such as a client
// retry that gave up.
func besideAnotherDeadline(last error) error {
	return fmt.Errorf("request retry gave up (%w): %w", context.DeadlineExceeded, last)
}

// dialFailure is a dial to the hosted work store that failed with err.
func dialFailure(err error) error {
	return fmt.Errorf("listIssues: %w", &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 7), Port: 443}, Err: err})
}

// noAnswerRecheckFailures are reads of a remote work store that got no answer.
var noAnswerRecheckFailures = map[string]error{
	"503 admission refusal": errors.New(`list: bd serve at https://hosted-bd answered 503 UNAVAILABLE: request slots for this project are in use`),
	"429 rate limit":        errors.New(`list: bd serve at https://hosted-bd answered 429 RATE_LIMITED: slow down`),
	"typed 503":             fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 503, Code: "UNAVAILABLE"}),
	"typed 429":             fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 429, Code: "RATE_LIMITED"}),
	"deadline":              fmt.Errorf("list: %w", context.DeadlineExceeded),
	"i/o timeout":           errors.New(`Get "https://hosted-bd/v1/issues": dial tcp 10.0.0.1:443: i/o timeout`),
	"typed net timeout":     fmt.Errorf("list: %w", &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}),
	// The retry window's deadline beside a cause that is itself a no-answer.
	"i/o timeout, retried past the window": readRetryBudgetExhausted(errors.New(`dial tcp 10.0.0.1:443: i/o timeout`)),
	"slow walk, retried past the window":   readRetryBudgetExhausted(fmt.Errorf("listIssues page 24 of 25: %w", context.DeadlineExceeded)),
	"503, retried past the window":         readRetryBudgetExhausted(fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 503, Code: "UNAVAILABLE"})),
	// An answer's own status decides before a refusal its detail mentions.
	"503 whose detail mentions a reset":     fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 503, Code: "UNAVAILABLE", Detail: "upstream connection reset"}),
	"timeout retried inside a retried read": readRetryBudgetExhausted(readRetryBudgetExhausted(errors.New(`dial tcp 10.0.0.1:443: i/o timeout`))),
	"429, retried past the window":          readRetryBudgetExhausted(fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 429, Code: "RATE_LIMITED"})),
}

// otherRecheckFailures are reads of the work store that failed some other way.
var otherRecheckFailures = map[string]error{
	"truncated reply":       fmt.Errorf("decode bd json: %w", io.ErrUnexpectedEOF),
	"connection refused":    errors.New(`dial tcp 10.0.0.1:443: connection refused`),
	"500 answer":            errors.New(`list: bd serve at https://hosted-bd answered 500 INTERNAL: boom`),
	"typed 500":             fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 500, Code: "INTERNAL"}),
	"refused credential":    errors.New(`list: bd serve at https://hosted-bd answered 401 UNAUTHENTICATED`),
	"503 behind a bad cert": errors.New(`cannot reach bd serve: answered 503: tls: certificate expired`),
	// A refused, reset or cut-off read the native store retried until its
	// window's deadline: the cause decides, not the deadline.
	"refused, retried past the window": readRetryBudgetExhausted(fmt.Errorf("listIssues: %w",
		&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})),
	"reset, retried past the window": readRetryBudgetExhausted(fmt.Errorf("listIssues: %w",
		&net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)})),
	"broken pipe, retried past the window": readRetryBudgetExhausted(fmt.Errorf("listIssues: %w",
		&net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.EPIPE)})),
	"truncated, retried past the window": readRetryBudgetExhausted(fmt.Errorf("decode page: %w", io.ErrUnexpectedEOF)),
	// Each half of the refused/reset/truncated check on its own: a cause
	// whose text does not say so but whose chain does, and a rendered cause
	// that lost its typed error on the way.
	"refused, typed only, retried past the window":  readRetryBudgetExhausted(opaqueCause{err: syscall.ECONNREFUSED}),
	"reset, rendered only, retried past the window": readRetryBudgetExhausted(errors.New(`listIssues: read tcp 10.0.0.1:443: read: connection reset by peer`)),
	// Every other dial failure the native read re-sends until its window
	// runs out: the last cause decides, and none of these is a no-answer.
	"no route to host, retried past the window":       readRetryBudgetExhausted(dialFailure(os.NewSyscallError("connect", syscall.EHOSTUNREACH))),
	"network unreachable, retried past the window":    readRetryBudgetExhausted(dialFailure(os.NewSyscallError("connect", syscall.ENETUNREACH))),
	"name lookup failed, retried past the window":     readRetryBudgetExhausted(dialFailure(&net.DNSError{Err: "server misbehaving", Name: "hosted-bd", IsTemporary: true})),
	"retried inside a retried read, last refused":     readRetryBudgetExhausted(readRetryBudgetExhausted(dialFailure(os.NewSyscallError("connect", syscall.ECONNREFUSED)))),
	"retried inside a retried read, last unreachable": readRetryBudgetExhausted(readRetryBudgetExhausted(dialFailure(os.NewSyscallError("connect", syscall.EHOSTUNREACH)))),
	// A refusal, reset or cut-off reply beside some other wrapper's deadline
	// is still not a no-answer (workStoreReadBrokeOff), typed or rendered.
	"refused, typed only, beside another deadline":  besideAnotherDeadline(opaqueCause{err: syscall.ECONNREFUSED}),
	"reset, rendered only, beside another deadline": besideAnotherDeadline(errors.New(`read tcp 10.0.0.1:443: read: connection reset by peer`)),
	"truncated, beside another deadline":            besideAnotherDeadline(fmt.Errorf("decode page: %w", io.ErrUnexpectedEOF)),
	// An answer's own status decides before any deadline beside it.
	"500, retried past the window": readRetryBudgetExhausted(fmt.Errorf("list: %w", &bdhttp.ProblemError{Status: 500, Code: "INTERNAL"})),
}

// opaqueCause wraps err under text that names none of it.
type opaqueCause struct{ err error }

func (opaqueCause) Error() string   { return "listIssues: transport failure" }
func (c opaqueCause) Unwrap() error { return c.err }

// failWorkStoreListWith makes every work-store List fail with err for the
// rest of the test (or until it is set again).
func failWorkStoreListWith(t *testing.T, err error) {
	t.Helper()
	setInfraMigrationSourceForTest(t, func(string) (beads.Store, error) {
		return rv2FailingListStore{Store: beads.NewMemStore(), err: err}, nil
	})
}

// remoteRecheckFixture is workStoreStickyFixture on a remote work store.
func remoteRecheckFixture(t *testing.T, remote bool) (cityPath string, target infraBindingTarget, s *strandRecheck) {
	t.Helper()
	cityPath, target, s = workStoreStickyFixture(t)
	s.remote = remote
	return cityPath, target, s
}

func TestWorkStoreGaveNoAnswer(t *testing.T) {
	if text := noAnswerRecheckFailures["503 whose detail mentions a reset"].Error(); !strings.Contains(text, "connection reset") {
		t.Fatalf("fixture: the 503's rendering %q does not mention the reset", text)
	}
	for name, err := range noAnswerRecheckFailures {
		if !workStoreGaveNoAnswer(infraWorkStoreFault{err: err}) {
			t.Errorf("%s from the work store: not a no-answer", name)
		}
		if workStoreGaveNoAnswer(err) {
			t.Errorf("%s from somewhere other than the work store: a no-answer", name)
		}
	}
	for name, err := range otherRecheckFailures {
		if workStoreGaveNoAnswer(infraWorkStoreFault{err: err}) {
			t.Errorf("%s from the work store: a no-answer", name)
		}
	}
	if workStoreGaveNoAnswer(nil) {
		t.Error("nil is a no-answer")
	}
}

// TestNoAnswerRecheckFailureKeepsTheLeaseAcceptable: on a remote work store,
// a recheck that got no answer keeps the last good lease, flagged, and a
// caller accepts it over the wire.
func TestNoAnswerRecheckFailureKeepsTheLeaseAcceptable(t *testing.T) {
	for name, cause := range noAnswerRecheckFailures {
		t.Run(name, func(t *testing.T) {
			cityPath, target, s := remoteRecheckFixture(t, true)
			before := s.routes.lease.Load()
			failWorkStoreListWith(t, cause)
			s.tick()
			l := s.routes.lease.Load()
			if l == nil || !l.RecheckFailing || !l.RecheckFailureFromWorkStore || !l.RecheckFailureNoAnswer {
				t.Fatalf("lease after a %s = %+v, want the last good one kept and flagged as a no-answer", name, l)
			}
			if !l.wire(time.Now()).RecheckFailingNoAnswer {
				t.Fatal("the no-answer flag is not on the wire")
			}
			if !l.TakenAt.Equal(before.TakenAt) {
				t.Fatalf("the kept lease's taken_at moved from %s to %s", before.TakenAt, l.TakenAt)
			}
			if !acceptsOverTheWire(t, cityPath, target, l) {
				t.Fatalf("a caller rejected a lease whose recheck got a %s", name)
			}
		})
	}
}

// TestNoAnswerLeaseIsAcceptedThroughTheFunnel is the same end to end: a real
// socket, the CLI funnel, and no work-store read by the caller.
func TestNoAnswerLeaseIsAcceptedThroughTheFunnel(t *testing.T) {
	cityPath, cfg, target, _ := convergedCityWithRecheckLease(t)
	s := newStrandRecheckFixture(cityPath, target)
	s.remote = true
	s.tick()
	serveContainmentLeaseOverARealSocket(t, cityPath, s.routes)
	failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
	s.tick()

	var opens atomic.Int64
	setInfraMigrationSourceForTest(t, func(string) (beads.Store, error) { opens.Add(1); return beads.NewMemStore(), nil })
	var log bytes.Buffer
	if r := checkInfraClassConvergenceWith(cityPath, cfg, "gc", &log, storageBootGateOpts{lease: true}); !r.serving() {
		t.Fatalf("the funnel behind a no-answer lease = %s\n%s", r.Outcome, log.String())
	}
	if opens.Load() != 0 {
		t.Fatalf("the funnel opened the work store %d time(s); the no-answer lease was not accepted", opens.Load())
	}
}

// TestOtherRecheckFailuresStillRejectTheLease: every other failure reading
// the work store, and a panic, leaves no lease a caller accepts.
func TestOtherRecheckFailuresStillRejectTheLease(t *testing.T) {
	for name, cause := range otherRecheckFailures {
		t.Run(name, func(t *testing.T) {
			cityPath, target, s := remoteRecheckFixture(t, true)
			failWorkStoreListWith(t, cause)
			s.tick()
			l := s.routes.lease.Load()
			if l != nil && l.RecheckFailureNoAnswer {
				t.Fatalf("a %s was flagged as a no-answer: %+v", name, l)
			}
			if acceptsOverTheWire(t, cityPath, target, l) {
				t.Fatalf("a caller accepted a lease whose recheck failed with a %s", name)
			}
		})
	}
	t.Run("panic", func(t *testing.T) {
		cityPath, target, s := remoteRecheckFixture(t, true)
		setInfraMigrationSourceForTest(t, func(string) (beads.Store, error) {
			return stickyPanicListStore{Store: beads.NewMemStore()}, nil
		})
		s.tick()
		if l := s.routes.lease.Load(); l == nil || l.RecheckFailureNoAnswer || acceptsOverTheWire(t, cityPath, target, l) {
			t.Fatalf("after a panicked recheck the lease = %+v, want it kept but unacceptable", l)
		}
	})
}

// TestNoAnswerFlagNeedsEveryWorkStoreFailureInTheStreak: one work-store
// failure of another kind in a failing streak makes the lease unacceptable
// until a definitive tick, however many no-answers follow; a failure outside
// the work store does not.
func TestNoAnswerFlagNeedsEveryWorkStoreFailureInTheStreak(t *testing.T) {
	cityPath, target, s := remoteRecheckFixture(t, true)
	failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
	s.tick()
	if !acceptsOverTheWire(t, cityPath, target, s.routes.lease.Load()) {
		t.Fatal("fixture: the no-answer lease is not accepted")
	}
	s.extendLeaseOnTransientFailure(time.Now(), false, false)
	if !acceptsOverTheWire(t, cityPath, target, s.routes.lease.Load()) {
		t.Fatal("a failure outside the work store made a no-answer lease unacceptable")
	}
	failWorkStoreListWith(t, otherRecheckFailures["truncated reply"])
	s.tick()
	failWorkStoreListWith(t, noAnswerRecheckFailures["deadline"])
	s.tick()
	if l := s.routes.lease.Load(); l == nil || l.RecheckFailureNoAnswer || acceptsOverTheWire(t, cityPath, target, l) {
		t.Fatalf("after a truncated reply and a later no-answer the lease = %+v, want it unacceptable", l)
	}
	setInfraMigrationSourceForTest(t, func(string) (beads.Store, error) { return beads.NewMemStore(), nil })
	s.tick()
	if l := s.routes.lease.Load(); l == nil || l.RecheckFailing || l.RecheckFailureNoAnswer {
		t.Fatalf("a definitive tick did not republish a clean lease: %+v", l)
	}
}

// TestNoAnswerLeaseKeepsItsStalenessBound: a no-answer lease is fresh for the
// cap counted from its last definitive check, however recently it failed, so
// accepting it serves nothing older than a lease already could be.
func TestNoAnswerLeaseKeepsItsStalenessBound(t *testing.T) {
	cityPath, target, s := remoteRecheckFixture(t, true)
	failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
	for range 3 {
		s.tick()
	}
	l := *s.routes.lease.Load()
	if l.FreshMS != strandRecheckFreshCap.Milliseconds() {
		t.Fatalf("fresh_ms = %d, want the cap %d", l.FreshMS, strandRecheckFreshCap.Milliseconds())
	}
	l.TakenAt = time.Now().Add(-strandRecheckFreshCap + 5*time.Second)
	l.LastAttemptAt = time.Now()
	if !acceptsOverTheWire(t, cityPath, target, &l) {
		t.Fatal("a no-answer lease inside its cap was rejected")
	}
	l.TakenAt = time.Now().Add(-strandRecheckFreshCap - time.Second)
	if acceptsOverTheWire(t, cityPath, target, &l) {
		t.Fatal("a no-answer lease past its cap, counted from its last definitive check, was accepted because its last attempt was recent")
	}
	l.FreshMS = 2 * strandRecheckFreshCap.Milliseconds()
	if acceptsOverTheWire(t, cityPath, target, &l) {
		t.Fatal("a no-answer lease past the caller's own cap was accepted on its fresh_ms")
	}
}

// TestNoAnswerLeaseNeverStandsForAFailedVerdict: the rule keeps a lease only
// for the verdict it already carried. A lease whose last definitive verdict
// did not serve is rejected with the flag set; a standing fault withdraws the
// lease, and a no-answer after it brings none back.
func TestNoAnswerLeaseNeverStandsForAFailedVerdict(t *testing.T) {
	cityPath, target, s := remoteRecheckFixture(t, true)
	failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
	s.tick()
	refusing := *s.routes.lease.Load()
	refusing.Outcome = infraMigrationStranded.String()
	refusing.Serving, refusing.ServesDegraded = false, false
	refusing.Stranded = []string{"gc-held"}
	if acceptsOverTheWire(t, cityPath, target, &refusing) {
		t.Fatal("a no-answer lease for a refusing verdict was accepted")
	}

	failWorkStoreListWith(t, otherRecheckFailures["500 answer"])
	s.tick()
	if l := s.routes.lease.Load(); l != nil {
		t.Fatalf("a standing fault left a lease: %+v", l)
	}
	failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
	s.tick()
	if l := s.routes.lease.Load(); l != nil {
		t.Fatalf("a no-answer after a standing fault brought a lease back: %+v", l)
	}
}

// TestNoAnswerRuleLeavesLocalStoresAndTheKillSwitchAlone: a local work store's
// no-answer failure keeps today's rejection, and a 429 there still withdraws
// the lease; with the kill switch set no lease carries the flag and none is
// fetched.
func TestNoAnswerRuleLeavesLocalStoresAndTheKillSwitchAlone(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		cityPath, target, s := remoteRecheckFixture(t, false)
		failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
		s.tick()
		l := s.routes.lease.Load()
		if l == nil || !l.RecheckFailureFromWorkStore || l.RecheckFailureNoAnswer || acceptsOverTheWire(t, cityPath, target, l) {
			t.Fatalf("local lease after a 503 = %+v, want it kept, flagged from the work store, and unacceptable", l)
		}
		_, _, s = remoteRecheckFixture(t, false)
		failWorkStoreListWith(t, noAnswerRecheckFailures["429 rate limit"])
		s.tick()
		if l := s.routes.lease.Load(); l != nil {
			t.Fatalf("local lease after a 429 = %+v, want it withdrawn as before", l)
		}
	})
	t.Run("kill switch", func(t *testing.T) {
		cityPath, _, s := remoteRecheckFixture(t, true)
		t.Setenv(containmentLeaseKillSwitchEnv, "off")
		resetContainmentLeaseKillSwitchForTest(t)
		failWorkStoreListWith(t, noAnswerRecheckFailures["503 admission refusal"])
		s.tick()
		if l := s.routes.lease.Load(); l != nil && l.RecheckFailureNoAnswer {
			t.Fatalf("with the kill switch set a lease carries the no-answer flag: %+v", l)
		}
		serveContainmentLeaseOverARealSocket(t, cityPath, s.routes)
		if _, ok := fetchContainmentLease(cityPath); ok {
			t.Fatal("with the kill switch set a lease was fetched")
		}
	})
}
