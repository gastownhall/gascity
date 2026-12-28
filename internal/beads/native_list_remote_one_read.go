package beads

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	bdhttp "github.com/steveyegge/beads/backend/http"
	"github.com/steveyegge/beads/issueops"
)

// THE RAW-OPEN LIST ON A REMOTE STORE IS ONE REQUEST (#10321).
//
// The controller's demand pass reads every work store's raw-open set live
// (cmd/gc listOpenForControllerDemandLive): ListQuery{Status: "open", Live},
// unlimited. On a library-extension (http) store the request it sends carries
// Limit 0, and the beads http client answers an unlimited listing by walking
// the created-order wire in fixed 200-row pages (httpclient walkIssues), then
// sorting what it fetched. A hosted server whose sorted-list path is disabled
// re-reads the whole open set for every one of those pages and cuts 200 rows
// by cursor, so a city with ~2,000 open rows pays about ten full open-set
// reads per pass for one answer.
//
// The same client answers a BOUNDED request in its default order with ONE
// request (httpclient sortedPage: `sort=priority&limit=N`) when the server
// advertises issues.list.sort, and the /v0 list handler sets no maximum on N.
// So on such a store the raw-open request is sent with
// nativeListRemoteOneReadLimit: one gateway request and one open-set read.
// A server that does not advertise the capability answers the bounded request
// with the same walk as before, so it costs what today's request costs. Above
// 4,000 open rows such a walk returns a full page, which counts as an
// overflow, so the store walks twice (the bounded walk, then the unlimited
// one) once per cool-down, and once per read in between.
//
// SAME ROWS, SAME ORDER. Both client legs end in the same sortListRows over
// the rows they fetched, and the comparator is a total order (priority,
// created_at, id), so a page holding every row is the walk's answer in the
// walk's order. ApplyListQuery then runs over identical input.
//
// NEVER A TRUNCATED SET. The limit is one more than the largest open set the
// single request is trusted to answer. A page that comes back holding the
// full limit, or that the server says has more, may be cut, and the request
// is sent again unlimited: the walk, exactly as before this change
// (nativeListRemoteOneReadOverflowed). Only a page shorter than the limit and
// not marked as having more is answered from.
//
// NEVER WORSE THAN THE WALK, TWICE. A store whose open set overflows the
// bound would otherwise pay the bounded read and then the walk on every
// pass. So an overflow starts a cool-down (nativeListRemoteOneReadCooldown)
// during which that store sends the unlimited request directly; after it the
// bound is tried again, so a city whose open set shrank gets the one request
// back.
//
// A FAILED BOUNDED REQUEST NEVER WALKS IN THE SAME CALL. Its error is returned
// as before, and the controller's live-read backoff takes it like any other
// failed demand read: walking at once would double the load on a cell at the
// moment it is failing. What the failure decides is the NEXT read
// (nativeListRemoteOneReadCoolsDown). A failure of the request itself that is
// not a refusal the server described (a transport error, a connection the
// gateway aborted past its response cap, which arrives as "unexpected EOF"
// over an HTTP/1.1 hop and as a stream error over HTTP/2, a body the client
// refused as too large, a decode error, the client's request timeout) starts
// the cool-down, so the next read walks: a store whose open set grew past
// what one response can carry stops asking for it after one failed pass. So
// does a server refusal of the request's shape (*bdhttp.ProblemError 400, 422
// or 501): the walk is always correct, only costlier. A 429 or any other 5xx
// is the server refusing the read, not its shape, and starts nothing; the
// next read is bounded again.
//
// NOR IS IT RE-SENT BY GC. The beads client already re-sends a read whose
// response broke off, once. gc's own read retry would re-send it again until
// the 90 s read budget ran out, each send a full open-set read on a cell plus
// up to 32 MiB relayed, and a deterministic size abort would become a retry
// storm. So a failed bounded request whose failure starts the cool-down is
// marked not replayable (errNativeListOneReadNotReplayable, which
// classifyNativeDoltReadError honors): withReadRetry returns it at once, and
// the List fails with at most the client's own sends. The plan is also made
// once per List call, in listPlan, so no retry inside the call turns a
// bounded request into a walk.
//
// Two more failures start nothing. A dial failure (a
// *net.OpError whose Op is "dial") sent nothing and says nothing about the
// response's size; it stays retryable, as before, and is the one failure of a
// bounded request gc's read retry may re-send. Only Op "dial" is excluded: a
// reset mid-body (Op "read", "connection reset by peer") is the response
// failing and starts the cool-down. A TLS handshake failure also sent nothing
// but is not a dial error, so it starts the cool-down; that only costs
// walking for the window, which is always correct. An attempt that ends because
// its own context expired or was canceled (the read budget, the caller) says
// nothing about the request either.
//
// A bounded page that comes back whole clears the cool-down: a store whose
// bounded read recovered, here or in a concurrent List, is not held on the
// walk.
//
// The cool-down deadline is on the wall clock; a backwards clock step
// lengthens it by the step, which is harmless (the store walks a little
// longer). No monotonic clock is needed.
//
// GATED. Only the raw-open shape (nativeListRemoteOneReadShape) on a
// library-extension store takes it; every other listing, and every local
// Dolt, proxied, DoltLite, SQLite or bd-backed store, sends what it sent.
// GC_REMOTE_LIST_ONE_READ=off restores the walk for the process
// (nativeListRemoteOneReadEnabled): for a supervised city, in the
// supervisor's environment, which `gc start` persists into the service file,
// and the supervisor must be restarted with it. beads.native_transport="off"
// remains the whole-city escape, since it opens no native store at all.

// nativeListRemoteOneReadLimit is the row limit the raw-open request carries on
// a library-extension store: one past the largest open set it answers in one
// request (4,000 rows). The bound is set by the response cap, not by the
// server: the beads http client refuses a response body over 32 MiB
// (wire.DefaultMaxResponseBytes) and a hosted gateway aborts the connection
// past the same size. Measured rows average about 1.8 KB and reach 3.4-3.6 KB
// at p90, so 4,001 rows stay near 14 MB at p90, well inside the cap, where a
// 10,001-row page would not.
const nativeListRemoteOneReadLimit = 4001

// nativeListRemoteOneReadCooldown is how long a store sends its raw-open
// listing unlimited after the bounded request overflowed, or failed other
// than with a server refusal.
const nativeListRemoteOneReadCooldown = 10 * time.Minute

// RemoteListOneReadEnv names the kill switch: set to "off", a library-extension
// store sends its raw-open listing unlimited again, which the beads http
// client walks in 200-row pages.
const RemoteListOneReadEnv = "GC_REMOTE_LIST_ONE_READ"

// nativeListRemoteOneReadState is a store's one-request cool-down: the instant
// (UnixNano) until which the raw-open listing is sent unlimited, zero for
// none. It is atomic because List runs concurrently; two calls that both
// start a cool-down store nearly the same instant, and either is correct.
type nativeListRemoteOneReadState struct {
	until atomic.Int64
	// now is the clock the cool-down runs on; nil is time.Now. Tests set it
	// before the store is shared.
	now func() time.Time
}

func (st *nativeListRemoteOneReadState) clock() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

// coolingDown reports whether the raw-open listing is to be sent unlimited.
func (st *nativeListRemoteOneReadState) coolingDown() bool {
	until := st.until.Load()
	return until != 0 && st.clock().UnixNano() < until
}

// startCooldown sends the raw-open listing unlimited for the cool-down.
func (st *nativeListRemoteOneReadState) startCooldown() {
	st.until.Store(st.clock().Add(nativeListRemoteOneReadCooldown).UnixNano())
}

// nativeListRemoteOneReadEnabled reports whether the kill switch leaves the
// one-request raw-open listing on. It is read from the process environment on
// each listing; a supervised city's controller sees it only when the
// supervisor was started with it.
func nativeListRemoteOneReadEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv(RemoteListOneReadEnv)), "off")
}

// ControllerDemandRawOpenQuery is the query the controller's demand pass
// lists each work store's raw-open set with (cmd/gc
// listOpenForControllerDemandLive, through the Live handle, which adds Live
// and TierBoth). It is defined here, beside the one-request read that
// serves exactly its shape, so the two cannot drift apart.
func ControllerDemandRawOpenQuery() ListQuery {
	return ListQuery{Status: "open", AllowScan: true}
}

// nativeListRemoteOneReadShape reports whether query is the raw-open listing
// the one-request read serves: a Live "open" (nativeListPushesRawOpen) with
// no other filter, no caller limit and the default order. Its plan is one
// request whose only predicate is status=open. The tier mode is applied in
// Go over the whole answer, so it does not change the request.
func nativeListRemoteOneReadShape(query ListQuery) bool {
	if !nativeListPushesRawOpen(query) || query.Limit > 0 || query.Sort != SortDefault || len(query.ParentIDs) > 0 {
		return false
	}
	rest := query
	rest.Status = ""
	return !rest.HasFilter()
}

// listPlan is the plan NativeDoltStore.List sends for query: nativeListPlan,
// with the raw-open request bounded at nativeListRemoteOneReadLimit on a
// library-extension store, unless the kill switch is off or the store is in
// its cool-down. oneRead reports that it bounded the plan's one request.
func (s *NativeDoltStore) listPlan(query ListQuery, pushableTypes map[string]bool) (plan []issueops.ListRequest, oneRead bool) {
	plan = nativeListPlan(query, pushableTypes)
	if !s.libraryExtension || len(plan) != 1 || !nativeListRemoteOneReadShape(query) || !nativeListRemoteOneReadEnabled() {
		return plan, false
	}
	if s.remoteOneRead.coolingDown() {
		return plan, false
	}
	if plan[0].Limit != nil && *plan[0].Limit != 0 {
		return plan, false
	}
	limit := nativeListRemoteOneReadLimit
	plan[0].Limit = &limit
	return plan, true
}

// nativeListRemoteOneReadOverflowed reports whether a one-request raw-open
// page may be missing rows: it holds the whole limit, or the server says
// there are more.
func nativeListRemoteOneReadOverflowed(page issueops.IssuePage) bool {
	return page.HasMore || len(page.Items) >= nativeListRemoteOneReadLimit
}

// nativeListRemoteOneReadCoolsDown reports whether a failed bounded request's
// error sends the store's next reads to the walk:
//
//   - a refusal the server described (*bdhttp.ProblemError) only when it
//     refuses the request's shape: 400, 422 or 501. The walk is always
//     correct, only costlier. A 429 or any other 5xx is the server refusing
//     the read, not its shape, and the next read is bounded again;
//   - a dial failure (a *net.OpError whose Op is "dial") never: it sent
//     nothing and says nothing about the response;
//   - every other failure of the request itself (a transport error, a body
//     the gateway aborted past its response cap, the client's own size
//     refusal, a decode error, the client's request timeout).
func nativeListRemoteOneReadCoolsDown(err error) bool {
	var prob *bdhttp.ProblemError
	if errors.As(err, &prob) {
		switch prob.Status {
		case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusNotImplemented:
			return true
		default:
			return false
		}
	}
	var op *net.OpError
	return !errors.As(err, &op) || op.Op != "dial"
}

// errNativeListOneReadNotReplayable marks a failed bounded raw-open request
// that withReadRetry must not re-send (classifyNativeDoltReadError).
var errNativeListOneReadNotReplayable = errors.New("native list: one-request read is not re-sent")

// nativeListOneReadFailure is a failed bounded raw-open request's error,
// marked not replayable. Its text and its chain are the failure's own.
type nativeListOneReadFailure struct{ err error }

func (e *nativeListOneReadFailure) Error() string { return e.err.Error() }
func (e *nativeListOneReadFailure) Unwrap() error { return e.err }

// Is matches errNativeListOneReadNotReplayable.
func (e *nativeListOneReadFailure) Is(target error) bool {
	return target == errNativeListOneReadNotReplayable
}

// listPlanRequestWhole sends one plan request and returns every row it
// selects. oneRead marks the request listPlan bounded. A bounded page that may
// be cut is answered by the unlimited request, the walk, in the same call,
// and starts the cool-down; a whole bounded page clears it. A bounded request
// that fails returns its error with no walk; a failure that
// nativeListRemoteOneReadCoolsDown counts starts the cool-down, so the
// store's next read walks, and is returned not replayable. Every send is
// counted. Every other request is listPlanRequest.
func (s *NativeDoltStore) listPlanRequestWhole(ctx context.Context, reader issueops.Reader, req issueops.ListRequest, oneRead bool, tally *nativeListTally) (issueops.IssuePage, error) {
	if !oneRead {
		return s.listPlanRequest(ctx, reader, req, tally)
	}
	page, err := s.listPlanRequest(ctx, reader, req, tally)
	switch {
	case err != nil && (ctx.Err() != nil || !nativeListRemoteOneReadCoolsDown(err)):
		return page, err
	case err != nil:
		s.remoteOneRead.startCooldown()
		s.listLogger().Warn("native bead store: the one-request open listing failed; the store walks it for the cool-down",
			"prefix", s.idPrefix, "limit", nativeListRemoteOneReadLimit, "cooldown", nativeListRemoteOneReadCooldown, "err", err)
		return page, &nativeListOneReadFailure{err: err}
	case !nativeListRemoteOneReadOverflowed(page):
		s.remoteOneRead.until.Store(0)
		return page, nil
	}
	s.remoteOneRead.startCooldown()
	s.listLogger().Debug("native bead store: the open set fills the one-request listing; walking it instead, and for the cool-down",
		"prefix", s.idPrefix, "rows", len(page.Items), "limit", nativeListRemoteOneReadLimit, "cooldown", nativeListRemoteOneReadCooldown)
	unlimited := req
	zero := 0
	unlimited.Limit = &zero
	return s.listPlanRequest(ctx, reader, unlimited, tally)
}
