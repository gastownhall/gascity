package beads

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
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
// response broke off, once: an attempt whose connection was reset, or whose
// headers missed its 15s response-header timer, is abandoned and the request
// sent again on another connection, with no header timer and only what is
// left of its 60s overall timeout from the first send. That retry's answer is
// the request's, so a slow server costs an abandoned attempt, not the
// one-request read, and gc sees a failure only when both attempts miss. gc's
// own read retry would re-send it again until the 90 s read budget ran out,
// each send a full open-set read on a cell plus up to 32 MiB relayed, and a
// deterministic size abort would become a retry storm. So a failed bounded
// request whose failure starts the cool-down is marked not replayable
// (errNativeListOneReadNotReplayable, which classifyNativeDoltReadError
// honors): withReadRetry returns it at once, and the List fails with at most
// the client's own sends. The plan is also made once per List call, in
// listPlan, so no retry inside the call turns a bounded request into a walk.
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
// THE FULL SCAN IS ONE REQUEST TOO. Two readers name their read a full scan
// (ListFullScan): the infrastructure snapshot the storage-class containment
// census and the storage commands read (cmd/gc readInfraSnapshotRows:
// ListQuery{IncludeClosed, TierBoth, AllowScan}), the whole ledger with its
// closed rows, and the cache's prime and reconcile (cacheFullScanQuery), every
// row that is not closed. Both requests carry every status (AllFlag), every
// type and both planes, and no limit; the cache's also asks the server to
// leave closed rows out (native_list_remote_active_scan.go), and gc applies
// its IncludeClosed:false over the answer either way. On a server that
// re-reads the whole ledger for every page, each pays that read once per 200
// rows. Measured on an otherwise idle hosted 2-vCPU cell with a 4,867-row
// ledger, one request cost about 3.3 vCPU-s against about 78 for the 25-page
// walk: each page of the walk cost 75-95% of a full read, because the server
// reads the whole set for every page, so the walk's cost grows with pages
// times rows. Such a scan (nativeListRemoteFullScanShape) is bounded the same
// way, at nativeListRemoteFullScanOneReadLimit, under every rule above: the
// same rows in the same order, never a cut page, a cool-down after an overflow
// or a failure, no walk after a failed bounded request in the same call, and
// no re-send by gc. Only a scan its caller names as one takes it, as only such
// a scan runs to RemoteLedgerScanDeadline: a plain List of the same query
// sends what it sent.
//
// ONE COOL-DOWN PER SHAPE. The raw-open listing and the census's full scan
// bound different sets, the open rows and the whole ledger, so an overflow or
// a failure of one says nothing about the other, and each keeps its own
// cool-down: a ledger past the full-scan bound leaves the raw-open request
// bounded, and an open set past its bound leaves the full scan bounded. The
// raw-open cool-down is the store's own (its reader, the controller's demand
// pass, holds one store for the process's life). The full scan's is the
// process's, one per remote ledger (nativeListRemoteFullScanStateFor, keyed by
// the server URL and project the scope names): the census opens a fresh store
// for every census, so a cool-down kept on the store would be gone by the next
// one, and every census of an over-bound ledger would pay the bounded read and
// the walk. The cache's scan, which reads the active rows, keeps one of its
// own beside it (native_list_remote_active_scan.go), and shares the census's
// only when its server does not serve the exclusion, so that it reads the
// whole ledger too. A store opened without a key (one built directly over a
// storage value) keeps its own. A one-shot process starts with no memory, so
// its first full scan of an over-bound ledger sends the bounded request once
// before it walks.
//
// A LEDGER NEARING THE BOUND IS SAID SO. At most once an hour per ledger in a
// process (nativeListRemoteFullScanNearInterval), a full scan's bounded page
// is measured, rows and encoded bytes, and a ledger at 80% of the row bound or
// of the response cap, or past the bound, is logged as a warning
// (noteFullScanHeadroom). The cache's scan measures its active rows the same
// way, in its own words. `gc doctor` asks the same of the city's work store's
// whole ledger with one count request (FullScanHeadroomOf).
//
// GATED. Only those shapes on a library-extension store take it, and the cache
// scan's exclusion with it; every other listing, and every local Dolt,
// proxied, DoltLite, SQLite or bd-backed store, sends what it sent.
// GC_REMOTE_LIST_ONE_READ=off restores the walk for every shape, without the
// exclusion, in the process (nativeListRemoteOneReadEnabled): for a supervised
// city, in the supervisor's environment, which `gc start` persists into the
// service file, and the supervisor must be restarted with it.
// beads.native_transport="off" remains the whole-city escape, since it opens
// no native store at all.

// nativeListRemoteOneReadLimit is the row limit the raw-open request carries on
// a library-extension store: one past the largest open set it answers in one
// request (4,000 rows). The bound is set by the response cap, not by the
// server: the beads http client refuses a response body over 32 MiB
// (wire.DefaultMaxResponseBytes) and a hosted gateway aborts the connection
// past the same size. Measured rows average about 1.8 KB and reach 3.4-3.6 KB
// at p90, so 4,001 rows stay near 14 MB at p90, well inside the cap, where a
// 10,001-row page would not.
const nativeListRemoteOneReadLimit = 4001

// nativeListRemoteFullScanOneReadLimit is the row limit a full scan carries on
// a library-extension store: one past the largest ledger it answers in one
// request (7,500 rows). Like the raw-open bound it is set by the 32 MiB
// response cap (33.55 MB), and a full scan's response is the whole ledger,
// closed rows included, so its size is the ledger's row count times its
// average row. A hosted ledger of 4,867 rows answered 15.44 MB (decimal) in
// one request, about 3.17 KB a row across all statuses; three ledgers served
// by bd serve averaged 1.4 to 2.8 KB. At 3.17 KB a row the bound's 7,501 rows
// are about 23.8 MB, 1.41x under the cap, and the cap itself is reached near
// 10,500 rows. A ledger with heavier rows reaches the cap sooner: its one
// request then fails (the client refuses a body past the cap, or the gateway
// aborts it), and like any failed bounded request it is answered by no rows,
// starts the cool-down, and the next full scan walks; never a cut set. A
// ledger past the bound overflows to the walk in the same call. Re-measure the
// row size before raising it; a ledger nearing it is warned about
// (nativeListRemoteFullScanNearRows, nativeListRemoteFullScanNearBytes).
const nativeListRemoteFullScanOneReadLimit = 7501

// nativeListRemoteResponseCap is the response cap a one-request read must fit
// under: the beads http client refuses a body past 32 MiB (its
// DefaultMaxResponseBytes), and a hosted gateway aborts one past the same size.
const nativeListRemoteResponseCap = 32 << 20

// nativeListRemoteFullScanNearRows and nativeListRemoteFullScanNearBytes are
// where a full scan's one request is said to near its bound: 80% of the rows
// it answers (6,000 of 7,500) or of the response cap. Both derive from the
// bound and the cap, so moving either moves them.
const (
	nativeListRemoteFullScanNearRows  = (nativeListRemoteFullScanOneReadLimit - 1) * 4 / 5
	nativeListRemoteFullScanNearBytes = nativeListRemoteResponseCap * 4 / 5
)

// nativeListRemoteFullScanNearInterval is how often at most a process
// measures one ledger's headroom, and so how often it warns about it.
const nativeListRemoteFullScanNearInterval = time.Hour

// nativeListRemoteOneReadCooldown is how long a listing is sent unlimited after
// its bounded request overflowed, or failed other than with a server refusal.
const nativeListRemoteOneReadCooldown = 10 * time.Minute

// RemoteListOneReadEnv names the kill switch: set to "off", a library-extension
// store sends its raw-open listing and its full scans unlimited again, which
// the beads http client walks in 200-row pages.
const RemoteListOneReadEnv = "GC_REMOTE_LIST_ONE_READ"

// nativeListRemoteOneReadState is one listing's one-request cool-down: the
// instant (UnixNano) until which the listing is sent unlimited, zero for none.
// It is atomic because List runs concurrently; two calls that both start a
// cool-down store nearly the same instant, and either is correct.
type nativeListRemoteOneReadState struct {
	until atomic.Int64
	// headroomAt is the instant (UnixNano) before which the listing's
	// headroom is not measured again (claimHeadroomCheck); zero for now.
	headroomAt atomic.Int64
	// now is the clock the cool-down runs on; nil is time.Now. Tests set it
	// before the state is shared.
	now func() time.Time
}

func (st *nativeListRemoteOneReadState) clock() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

// coolingDown reports whether the listing is to be sent unlimited.
func (st *nativeListRemoteOneReadState) coolingDown() bool {
	until := st.until.Load()
	return until != 0 && st.clock().UnixNano() < until
}

// startCooldown sends the listing unlimited for the cool-down.
func (st *nativeListRemoteOneReadState) startCooldown() {
	st.until.Store(st.clock().Add(nativeListRemoteOneReadCooldown).UnixNano())
}

// claimHeadroomCheck reports whether the listing's headroom may be measured
// now, and if so holds the next measurement off for
// nativeListRemoteFullScanNearInterval. Of concurrent callers one wins.
func (st *nativeListRemoteOneReadState) claimHeadroomCheck() bool {
	now := st.clock()
	next := st.headroomAt.Load()
	if now.UnixNano() < next {
		return false
	}
	return st.headroomAt.CompareAndSwap(next, now.Add(nativeListRemoteFullScanNearInterval).UnixNano())
}

// nativeListRemoteFullScanStates is the process's full-scan cool-downs, one
// per remote ledger key (see NativeDoltStore.remoteLedgerKey). It only grows
// by one entry per remote ledger the process reads.
var nativeListRemoteFullScanStates sync.Map // string -> *nativeListRemoteOneReadState

// nativeListRemoteFullScanStateFor is the process's full-scan cool-down for the
// remote ledger keyed key.
func nativeListRemoteFullScanStateFor(key string) *nativeListRemoteOneReadState {
	if state, ok := nativeListRemoteFullScanStates.Load(key); ok {
		return state.(*nativeListRemoteOneReadState)
	}
	state, _ := nativeListRemoteFullScanStates.LoadOrStore(key, &nativeListRemoteOneReadState{})
	return state.(*nativeListRemoteOneReadState)
}

// nativeListRemoteOneReadEnabled reports whether the kill switch leaves the
// one-request listings on. It is read from the process environment on each
// listing; a supervised city's controller sees it only when the supervisor
// was started with it.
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

// nativeListRemoteFullScanShape reports whether query is a full scan the
// one-request read serves: IsFullScan (no filter, no parents, no caller
// limit) in the default order. Its plan is one request with no predicate at
// all. The tier mode, the closed-row exclusion and SkipLabels are applied in
// Go over the whole answer, so none of them changes the request.
func nativeListRemoteFullScanShape(query ListQuery) bool {
	return IsFullScan(query) && query.Sort == SortDefault
}

// nativeListOneRead is the one-request read a List call's plan carries: the
// limit its one request was sent with, and the cool-down it reports to. The
// zero value is none: every request is sent as nativeListPlan made it.
type nativeListOneRead struct {
	limit int
	state *nativeListRemoteOneReadState
	// failed and overflowed are the log lines for a failed and an
	// overflowing bounded request.
	failed, overflowed string
	// headroom says the listing's pages are measured against the bound
	// (noteFullScanHeadroom): the full scans'. nearMsg and pastMsg are its
	// warnings.
	headroom         bool
	nearMsg, pastMsg string
}

func (o nativeListOneRead) active() bool { return o.limit > 0 }

// rawOpenOneRead is the raw-open listing's one-request read, on the store's
// own cool-down.
func (s *NativeDoltStore) rawOpenOneRead() nativeListOneRead {
	return nativeListOneRead{
		limit:      nativeListRemoteOneReadLimit,
		state:      &s.remoteOneRead,
		failed:     "native bead store: the one-request open listing failed; the store walks it for the cool-down",
		overflowed: "native bead store: the open set fills the one-request listing; walking it instead, and for the cool-down",
	}
}

// fullScanOneRead is a full scan's one-request read, on the process's
// cool-down for the store's remote ledger, or the store's own when it was
// opened without a key.
func (s *NativeDoltStore) fullScanOneRead() nativeListOneRead {
	limit := nativeListRemoteFullScanOneReadLimit
	if s.fullScanOneReadLimitOverride > 0 {
		limit = s.fullScanOneReadLimitOverride
	}
	state := &s.remoteFullScanOneRead
	if s.remoteLedgerKey != "" {
		state = nativeListRemoteFullScanStateFor(s.remoteLedgerKey)
	}
	return nativeListOneRead{
		limit:      limit,
		state:      state,
		failed:     "native bead store: the one-request full scan failed; the ledger is walked for the cool-down",
		overflowed: "native bead store: the ledger fills the one-request full scan; walking it instead, and for the cool-down",
		headroom:   true,
		nearMsg:    "native bead store: the ledger nears the one-request full-scan bound; past it, full scans read it in 200-row pages",
		pastMsg:    "native bead store: the ledger is past the one-request full-scan bound; full scans read it in 200-row pages",
	}
}

// listPlan is the plan NativeDoltStore.List sends for query: nativeListPlan,
// with its one request bounded on a library-extension store when it is the
// raw-open listing, or a full scan its caller named as one (fullScan), unless
// the kill switch is off or that listing is in its cool-down. A full scan that
// leaves closed rows out also asks the server to leave them out
// (native_list_remote_active_scan.go), cool-down or not. A store this process
// reads itself leaves them out of such a scan too, named by its caller or not:
// its own library runs the query, so there is no server vocabulary to ask
// about. one is the one-request read it bounded the plan with, if any.
func (s *NativeDoltStore) listPlan(query ListQuery, pushableTypes map[string]bool, fullScan bool) (plan []issueops.ListRequest, one nativeListOneRead) {
	plan = nativeListPlan(query, pushableTypes)
	if !s.libraryExtension && nativeListRemoteActiveScanShape(query) {
		plan[0].ExcludeStatus = []string{nativeListActiveScanExcludedStatus}
	}
	if !s.libraryExtension || len(plan) != 1 || !nativeListRemoteOneReadEnabled() {
		return plan, nativeListOneRead{}
	}
	activeScan := fullScan && nativeListRemoteActiveScanShape(query) && !s.closedExclusionOff.Load()
	if activeScan {
		plan[0].ExcludeStatus = []string{nativeListActiveScanExcludedStatus}
	}
	switch {
	case nativeListRemoteOneReadShape(query):
		one = s.rawOpenOneRead()
	case activeScan:
		one = s.activeScanOneRead()
	case fullScan && nativeListRemoteFullScanShape(query):
		one = s.fullScanOneRead()
	default:
		return plan, nativeListOneRead{}
	}
	if one.state.coolingDown() {
		return plan, nativeListOneRead{}
	}
	if plan[0].Limit != nil && *plan[0].Limit != 0 {
		return plan, nativeListOneRead{}
	}
	limit := one.limit
	plan[0].Limit = &limit
	return plan, one
}

// nativeListRemoteOneReadOverflowed reports whether a one-request page sent
// with limit may be missing rows: it holds the whole limit, or the server says
// there are more.
func nativeListRemoteOneReadOverflowed(page issueops.IssuePage, limit int) bool {
	return page.HasMore || len(page.Items) >= limit
}

// nativeListRemoteOneReadCoolsDown reports whether a failed bounded request's
// error sends the listing's next reads to the walk:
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

// errNativeListOneReadNotReplayable marks a failed bounded request that
// withReadRetry must not re-send (classifyNativeDoltReadError).
var errNativeListOneReadNotReplayable = errors.New("native list: one-request read is not re-sent")

// nativeListOneReadFailure is a failed bounded request's error, marked not
// replayable. Its text and its chain are the failure's own.
type nativeListOneReadFailure struct{ err error }

func (e *nativeListOneReadFailure) Error() string { return e.err.Error() }
func (e *nativeListOneReadFailure) Unwrap() error { return e.err }

// Is matches errNativeListOneReadNotReplayable.
func (e *nativeListOneReadFailure) Is(target error) bool {
	return target == errNativeListOneReadNotReplayable
}

// listPlanRequestWhole sends one plan request and returns every row it
// selects. one is the one-request read listPlan bounded it with, if any. A
// bounded page that may be cut is answered by the unlimited request, the
// walk, in the same call, and starts that listing's cool-down; a whole
// bounded page clears it. A bounded request that fails returns its error with
// no walk; a failure that nativeListRemoteOneReadCoolsDown counts starts the
// cool-down, so the listing's next read walks, and is returned not
// replayable. Every send is counted. Every other request is listPlanRequest.
func (s *NativeDoltStore) listPlanRequestWhole(ctx context.Context, reader issueops.Reader, req issueops.ListRequest, one nativeListOneRead, tally *nativeListTally) (issueops.IssuePage, error) {
	if !one.active() {
		return s.listPlanRequest(ctx, reader, req, tally)
	}
	page, err := s.listPlanRequest(ctx, reader, req, tally)
	if err == nil && one.headroom {
		s.noteFullScanHeadroom(page, one)
	}
	switch {
	case err != nil && (ctx.Err() != nil || !nativeListRemoteOneReadCoolsDown(err)):
		return page, err
	case err != nil:
		one.state.startCooldown()
		s.listLogger().Warn(one.failed,
			"prefix", s.idPrefix, "limit", one.limit, "cooldown", nativeListRemoteOneReadCooldown, "err", err)
		return page, &nativeListOneReadFailure{err: err}
	case !nativeListRemoteOneReadOverflowed(page, one.limit):
		one.state.until.Store(0)
		return page, nil
	}
	one.state.startCooldown()
	s.listLogger().Debug(one.overflowed,
		"prefix", s.idPrefix, "rows", len(page.Items), "limit", one.limit, "cooldown", nativeListRemoteOneReadCooldown)
	unlimited := req
	zero := 0
	unlimited.Limit = &zero
	return s.listPlanRequest(ctx, reader, unlimited, tally)
}

// noteFullScanHeadroom measures a full scan's bounded page, at most once per
// nativeListRemoteFullScanNearInterval for its ledger, and warns when the
// ledger nears the bound (80% of the rows the request answers, or of the
// response cap) or is past it. It never changes the read.
func (s *NativeDoltStore) noteFullScanHeadroom(page issueops.IssuePage, one nativeListOneRead) {
	if !one.state.claimHeadroomCheck() {
		return
	}
	rows, bytes := len(page.Items), nativeListEncodedSize(page.Items)
	bound := one.limit - 1
	past := nativeListRemoteOneReadOverflowed(page, one.limit)
	if !past && rows < bound*4/5 && bytes < nativeListRemoteFullScanNearBytes {
		return
	}
	msg := one.nearMsg
	if past {
		msg = one.pastMsg
	}
	s.listLogger().Warn(msg,
		"prefix", s.idPrefix, "rows", rows, "row_bound", bound, "bytes", bytes, "byte_cap", nativeListRemoteResponseCap)
}

// nativeListEncodedSize is rows' size encoded as JSON, which is their size on
// the v0 wire within a few bytes: the client decodes each row into the type
// the server encodes it from.
func nativeListEncodedSize(rows []*issueops.IssueWithCounts) int {
	size := 0
	for _, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			continue
		}
		size += len(raw) + 1 // the separator
	}
	return size
}
