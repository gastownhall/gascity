package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/dispatch"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// One vocabulary for "the store did not answer". Two consumers read it, and
// they must not drift: gc hook's work-query classification
// (classifyWorkQueryStoreUnavailable: exit 2 and the store-unavailable token,
// not an empty queue) and the storage gate's transient faults
// (isTransientStoreFault: the drain fence fails open, the CLI does not
// memoize). A marker added for one classifies for the other.
//
// A third reader, workStoreGaveNoAnswer, is deliberately different and does
// not share these tables. It decides whether a failed containment recheck of
// the work store says anything about the ledger, so it counts a 429, which
// both consumers above treat as an answer, and does not count a refused or
// reset connection or a truncated reply, which both treat as no answer.

// storeNoAnswerMarkers extends the bd tables (bdTransportRetryableMarkers,
// bdConnectionErrorMarkers) with answers that mean "try again" rather than
// "no": a hosted bd serve that is busy, has lost its database, or sits behind
// a gateway that could not reach it; a client that cannot reach bd serve at
// all; a bd process killed under it; a process out of file descriptors. They
// are kept out of bdTransportRetryableMarkers because the managed retry reads
// that table and re-runs any bd command, writes included.
var storeNoAnswerMarkers = []string{
	"answered 502",
	"answered 503",
	"answered 504",
	"db_unavailable",
	"cannot reach bd serve",
	"signal: killed",
	"too many open files",
}

// storeGotNoAnswer reports whether err (with lowerText, the lowercased text a
// caller chose to scan) says the store gave no answer: typed timeouts and
// disconnects, the dispatch availability tier, and the marker tables.
func storeGotNoAnswer(err error, lowerText string) bool {
	if err == nil {
		return false
	}
	for _, sentinel := range []error{beads.ErrStoreUnavailable, context.DeadlineExceeded, os.ErrDeadlineExceeded, io.ErrUnexpectedEOF} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	for _, errno := range []syscall.Errno{syscall.ETIMEDOUT, syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.EMFILE} {
		if errors.Is(err, errno) {
			return true
		}
	}
	// A syscall.Errno is a net.Error too, and EAGAIN (EWOULDBLOCK) is a
	// timeout: the no-answer gc hook --help promises it.
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if dispatch.ClassifyControllerError(workQueryFailure{err: err, text: lowerText}) == dispatch.TierAvailability {
		return true
	}
	return messageHasMarker(lowerText, bdTransportRetryableMarkers) ||
		messageHasMarker(lowerText, bdConnectionErrorMarkers) ||
		messageHasMarker(lowerText, storeNoAnswerMarkers)
}

// workStoreNoAnswerMarkers are the renderings of a work store that refused to
// answer a read at all, or did not answer it in time: an admission refusal
// (503, its slots in use or its retry budget spent; 429, rate limited) or a
// deadline or timeout. They are what workStoreGaveNoAnswer reads.
var workStoreNoAnswerMarkers = []string{
	"answered 503",
	"answered 429",
	"context deadline exceeded",
	"i/o timeout",
}

// workStoreGaveNoAnswer reports whether err is a read of the WORK STORE
// (faultFromWorkStore) that got no answer about its contents: a 503 or 429
// admission refusal, or a deadline or timeout. It is not storeGotNoAnswer:
// it counts a 429, which that does not, and it counts no other failure: not
// a refused or reset connection, a broken pipe, a truncated reply, an
// unreachable host or network, a failed name lookup, a killed process, nor
// anything else. Nor does it count any error that also carries a standing
// marker (storeStandingMarkers).
//
// It decides in this order:
//
//  1. a standing marker anywhere in err: not a no-answer;
//  2. a read the native store retried until its retry budget ran out
//     (beads.ReadRetryBudgetCause): only the last failure it gave up on is
//     classified from here on, never the budget's own deadline, which is the
//     retry loop's and says nothing about what the store answered;
//  3. an answer's own status: a 503 or 429 problem is a no-answer, any other
//     status is not;
//  4. a refused, reset or truncated read (workStoreReadBrokeOff): not a
//     no-answer, whatever deadline some other wrapper puts beside it;
//  5. a deadline or timeout: a no-answer. Anything else is not.
//
// A containment recheck that failed with a no-answer learned nothing about
// the ledger, so the lease it could not refresh may still be accepted within
// its cap (containmentLease.RecheckFailureNoAnswer).
func workStoreGaveNoAnswer(err error) bool {
	if err == nil || !faultFromWorkStore(err) {
		return false
	}
	if messageHasMarker(strings.ToLower(err.Error()), storeStandingMarkers) {
		return false
	}
	// A cause may itself be a retried read (a reconnect that ran out of
	// budget inside another): follow it to the innermost last failure. Each
	// step goes one retried read deeper, so the bound is never reached by a
	// real chain; it only stops a malformed one.
	for range 16 {
		cause := beads.ReadRetryBudgetCause(err)
		if cause == nil {
			break
		}
		err = cause
	}
	text := strings.ToLower(err.Error())
	var prob *bdhttp.ProblemError
	if errors.As(err, &prob) {
		return prob.Status == 503 || prob.Status == 429
	}
	if workStoreReadBrokeOff(err, text) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, syscall.ETIMEDOUT) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return messageHasMarker(text, workStoreNoAnswerMarkers)
}

// workStoreBrokeOffMarkers are the renderings of a read whose connection was
// refused, reset or cut short (workStoreReadBrokeOff).
var workStoreBrokeOffMarkers = []string{
	"connection refused",
	"connection reset",
	"broken pipe",
	"unexpected eof",
}

// workStoreReadBrokeOff reports whether err carries a refused, reset or
// truncated read anywhere in its chain, typed or rendered: the store was
// reached, or meant to be, and the exchange broke off. Such a failure is not a
// no-answer (workStoreGaveNoAnswer), whatever deadline it also carries. The
// native store's own retry deadline is already set aside by then
// (beads.ReadRetryBudgetCause); this covers an error that carries a refusal
// beside a deadline some other way, such as a client's own retry wrapper.
func workStoreReadBrokeOff(err error, lowerText string) bool {
	for _, sentinel := range []error{io.ErrUnexpectedEOF, syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EPIPE} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return messageHasMarker(lowerText, workStoreBrokeOffMarkers)
}

// storeStandingMarkers are answers that hold until an operator acts, even when
// a no-answer marker also appears in the text (they take precedence in the
// gate; gc hook does not read them, so a hook's work query that hits one still
// gets the store-unavailable token, as it did before this table existed): a host name that does not
// resolve (a typo in config, which "dial tcp" would otherwise match), refused
// credentials, a full or failing disk, a corrupt database.
var storeStandingMarkers = []string{
	"no such host",
	"answered 401",
	"answered 403",
	"unauthenticated",
	"disk i/o error",
	"database disk image is malformed",
	"no space left on device",
	// A TLS or URL misconfiguration (an expired or untrusted certificate, a
	// mistyped scheme) reaches gc as "cannot reach bd serve", a no-answer
	// marker, but holds until an operator fixes it.
	"x509:",
	"tls:",
	"unsupported protocol scheme",
}

// isTransientStoreFault reports whether a read the storage gate made failed
// for a reason that may clear on its own: store I/O that got no answer
// (storeGotNoAnswer). It is deliberately narrow on the other side. A decode
// error on a local file (a malformed manifest annotation, an undecodable
// note), a permission error, a corrupt database, a misconfigured store, a
// store without conditional writes and a busy mount point are standing facts
// about the city that hold until an operator acts, so they are not transient
// and the drain fence stays closed on them.
func isTransientStoreFault(err error) bool {
	if err == nil {
		return false
	}
	// EBUSY (a busy mount point) needs no guard: nothing in storeGotNoAnswer
	// reads it, so it is standing by default, and the table test pins it.
	if errors.Is(err, os.ErrPermission) || errors.Is(err, beads.ErrConditionalWriteUnsupported) ||
		errors.Is(err, syscall.ENOSPC) {
		return false
	}
	text := strings.ToLower(err.Error())
	if messageHasMarker(text, storeStandingMarkers) {
		return false
	}
	return storeGotNoAnswer(err, text)
}
