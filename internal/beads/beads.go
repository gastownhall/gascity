// Package beads provides the bead store abstraction — the universal persistence
// substrate for Gas City work units (tasks, messages, molecules, etc.).
package beads

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// ErrNotFound is returned when a bead ID does not exist in the store.
var ErrNotFound = errors.New("bead not found")

// ErrIDCollision is returned when bd's fuzzy/substring resolver returns a bead
// whose ID differs from the requested ID (e.g. "gcy-dv7" resolves to
// "gcy-wisp-dv78"). This is a distinct sub-case of not-found: the requested
// bead is absent AND bd silently matched a different one. errors.Is(err,
// ErrNotFound) remains true so existing not-found callers are unaffected;
// mutation guards that need to distinguish a genuine collision from a plain
// absent bead should check errors.Is(err, ErrIDCollision).
var ErrIDCollision = fmt.Errorf("bd resolved a different bead ID (substring collision): %w", ErrNotFound)

// ErrPinnedIDOutsideNamespace is returned by a namespace-fenced store when a
// create pins an id in a namespace that store does not serve. It is distinct
// from a duplicate-id error, which says the store DOES serve the namespace and
// already holds the row.
//
// A fenced store must wrap this rather than rely on its message: a provider
// contract cannot demand error prose of an out-of-tree store, only a sentinel
// it can wrap. See beadstest.RunPinnedIDFenceConformance.
var ErrPinnedIDOutsideNamespace = errors.New("pinned id outside this store's namespaces")

// ErrMetadataParse is returned when a bead exists but its stored metadata
// cannot be decoded into the Store object model.
var ErrMetadataParse = errors.New("bead metadata parse")

// ErrCacheUnavailable is returned by cache-only read handles when the cache
// cannot answer without consulting the backing store.
var ErrCacheUnavailable = errors.New("bead cache unavailable")

// ErrRowRefreshFenced is returned by CachingStore.RefreshRow when a local
// write, deletion or applied event newer than its backing read owns the row,
// or a reconcile or full Prime merged since the read began, so the read
// installed nothing. The caller may retry.
var ErrRowRefreshFenced = errors.New("bead cache row refresh fenced by newer state")

// ErrRowRefreshYielded is the ErrRowRefreshFenced a refresh asked to yield
// (RowRefreshOptions.YieldToLocalWrites) returns while a local write of the
// cache that may touch the row is in flight. It says nothing about the row;
// the caller retries once the write has returned.
var ErrRowRefreshYielded = fmt.Errorf("a local write is in flight: %w", ErrRowRefreshFenced)

// ErrReadyContextUnsupported reports that a store cannot guarantee a Ready
// projection stops when the caller's context is canceled.
var ErrReadyContextUnsupported = errors.New("context-aware ready unsupported")

// ErrStoreClosed is returned when a caller uses a bead store after its backing
// handle has been closed.
var ErrStoreClosed = errors.New("bead store closed")

// ErrSQLiteBusyExhausted marks a SQLiteStore write whose every attempt failed
// with SQLITE_BUSY, so it committed nothing: each attempt is one transaction,
// and SQLite applies no statement, and commits no transaction, that reports
// BUSY. The error's message stays the driver's.
var ErrSQLiteBusyExhausted = errors.New("sqlite busy retries exhausted")

// ErrStoreUnavailable marks a bead-store read whose answer is unknown because
// the store could not be reached, as distinct from a store that answered with
// no rows. Consumers must treat it as "unknown", never as "empty". Its producer
// today is gc hook's work-query classification, which wraps a failure that got
// no answer from the store (a connection error, a timeout, bd's breaker failing
// fast) and renders it as exit 2 instead of the exit-1 no-work answer, with or
// without --claim. Check with errors.Is. The control dispatcher's
// ClassifyControllerError (internal/dispatch) does not check it yet; the first
// producer whose error can reach the dispatcher adds it there as
// TierAvailability.
var ErrStoreUnavailable = errors.New("bead store unavailable")

// ErrWriteUnconfirmed marks a write the store reported committed whose
// read-back did not show it before the store stopped waiting. It is not a
// failed write: the write may well have landed and become visible a moment
// later, so the caller must neither report it as failed nor replay it blindly.
// Re-read the row to learn the outcome. When it wraps the error of a
// multi-write operation (a staged BdStore Tx), the operation may also be
// incomplete: the writes after the unconfirmed one did not run. Its producer
// is BdStore's staged Tx apply, which reads each update back before the next
// write (waitForUpdateProjection). Check with errors.Is.
var ErrWriteUnconfirmed = errors.New("bead write committed but its read-back was not confirmed")

// ErrParentProjectionSuperseded reports that a parent update was overtaken by a
// concurrent reparent before the caller's projection wait could converge.
var ErrParentProjectionSuperseded = errors.New("parent projection superseded by concurrent update")

// ErrConditionalReleaseUnsupported reports that a store cannot atomically
// release an assignment based on the current status and assignee.
var ErrConditionalReleaseUnsupported = errors.New("conditional assignment release unsupported")

// ErrConditionalWriteUnsupported reports that this store (or the bd behind it)
// cannot perform conditional writes. Latching it per store instance is the
// capability veto: no code path in internal/beads converts it into an
// unconditional write. See ConditionalWriter for the full contract.
var ErrConditionalWriteUnsupported = errors.New("conditional writes unsupported")

// ErrClaimUnsupported reports that a store cannot perform the two-argument
// compare-and-swap Claim(id, assignee) capability. It is the same shape as
// ErrConditionalReleaseUnsupported: a capability veto a forwarding wrapper
// (beadPolicyStore, CachingStore, the emitting class store) returns when its
// inner store does not implement the optional
// `Claim(id, assignee string) (Bead, bool, error)` interface, rather than a
// conflict or not-found outcome from an inner store that does.
var ErrClaimUnsupported = errors.New("claim unsupported")

// ErrBDSilentFallback reports that a bd-backed store operation saw bd exit
// successfully after falling back to on-disk JSONL auto-import mode. BdStore
// surfaces this as an error for reads and writes because the command may have
// observed or mutated an empty fallback database instead of the configured
// backend. Detection requires bd's paired fallback markers: "auto-importing"
// and "into empty database".
var ErrBDSilentFallback = errors.New("bd silent fallback to on-disk auto-import")

// Bead is a single unit of work in Gas City. Everything is a bead: tasks,
// mail, molecules, convoys.
type Bead struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`     // "open", "in_progress", "closed"
	Type      string    `json:"issue_type"` // "task" default; matches bd wire format
	Priority  *int      `json:"priority,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is zero for legacy beads; UpdatedBefore falls back to CreatedAt.
	UpdatedAt time.Time `json:"updated_at,omitempty,omitzero"`
	Assignee  string    `json:"assignee,omitempty"`
	From      string    `json:"from,omitempty"`
	// ParentID is a CITY-SCOPED bead id held as a WEAK reference: step →
	// molecule, matching bd's wire format.
	//
	// City-scoped, not store-scoped. A split city routes by CLASS, so a parent
	// and its child are co-resident only when they classify the same way, and
	// the cases where they do not are ordinary: a graph.v2 workflow whose root
	// is a graph-class molecule in the binding hangs its steps off a work-class
	// bead in a rig ledger. Nothing reconciles the two ledgers, and nothing
	// should — a create that moved the child to reach its parent would mint it
	// under the wrong prefix, which is unfixable afterwards.
	//
	// Weak, therefore, is the contract and not an admission. A store persists
	// and filters this verbatim (Children and ListQuery.ParentID are string
	// matches), and for any id in a namespace it does not serve it must never
	// resolve, validate, rewrite, or place by it. A store that started
	// rejecting an id it cannot see would break every cross-store molecule at
	// once, and a store that started placing by it would strand the child in
	// the parent's namespace, where no later copy can move it.
	//
	// The boundary is drawn at the namespace, not at the field, because that is
	// where the backends can actually agree. A dangling id INSIDE a store's own
	// namespace is a row that store can see the absence of, and the strong
	// backends refuse it before writing anything; the weak ones cannot detect
	// it at all. Which ids count as inside is read off the STORE, not off the
	// child — a row carrying another ledger's prefix (a pinned id, a relic a
	// migration copied in) does not move the boundary — and, on a backend whose
	// library resolves same-prefix dependency targets itself, off the child's
	// prefix as well. What must never be resolved is an id in a namespace
	// neither of those names. That divergence is left explicit rather than
	// papered over — what the conformance suite pins, and what every provider
	// here owes except the one named next, is that a foreign parent is carried
	// without question.
	//
	// MemStore, FileStore, SQLiteStore and the script-backed exec provider
	// carry every parent verbatim, resolving none of them. NativeDoltStore
	// carries a foreign one the same way and additionally refuses a dangling id
	// inside the namespace it serves, before writing anything — the strong
	// reading, which its library forces (issueops resolves a same-prefix
	// dependency target itself, post-commit).
	//
	// The bd-CLI provider (BdStore) is the exception, and it is named rather
	// than implied. It hands this field to bd as --parent on Create and Update,
	// and bd resolves it unconditionally: an id bd cannot see fails the command
	// outright, and one it can see supplies the child's id, so placement follows
	// the parent's namespace instead of the child's class. That is bd's
	// contract, not something this package layers over it, and the provider is
	// left following the tool it drives. Nothing in CI can see the divergence
	// either — the only conformance run over a real bd is skipped (ga-e7z613).
	// ga-6od57 tracks making the provider comply or un-skipping that run; until
	// one of them lands, a caller pointing a bd-backed store at a parent in
	// another ledger gets a refusal, not a weak reference.
	ParentID    string   `json:"parent,omitempty"`
	Ref         string   `json:"ref,omitempty"`         // formula step ID or formula name
	Needs       []string `json:"needs,omitempty"`       // dependency step refs
	Description string   `json:"description,omitempty"` // step instructions
	Labels      []string `json:"labels,omitempty"`
	// Metadata uses StringMap (not map[string]string) so decode tolerates the
	// non-string JSON values the external bd CLI emits — `--set-metadata
	// key=true` is type-inferred to a JSON boolean, and a strict decode of a
	// single such bead used to poison the whole `gc hook --claim` work_query
	// batch, blocking every worker in the rig from claiming. StringMap coerces
	// bool/number values to their string form on decode and its underlying type
	// is map[string]string, so every read/write call site is unaffected and the
	// marshaled wire form is unchanged (still string-valued).
	Metadata     StringMap `json:"metadata,omitempty"`
	Dependencies []Dep     `json:"dependencies,omitempty"`
	// Ephemeral routes the bead to the wisps tier on Create. Wisps live in
	// a separate Dolt table, are not git-synced, and are eligible for TTL
	// garbage collection. Reads must opt in via ListQuery.TierMode (or the
	// WithEphemeral/WithBothTiers QueryOpts on the legacy label helpers).
	Ephemeral bool `json:"ephemeral,omitempty"`
	// NoHistory routes the bead to durable no-history storage on Create. These
	// rows are visible in normal durable reads but do not add Dolt history.
	NoHistory bool `json:"no_history,omitempty"`
	// DeferUntil hides the bead from ready/claimable views until this time,
	// mirroring bd's defer_until column (a future value means "not yet ready";
	// nil or past means ready — for a row the store does not record as
	// deferred: a store-recorded deferred status defers the bead through
	// IndefinitelyDeferred until the store itself lifts the deferral). Create
	// paths preserve it; UpdateOpts does not mutate it.
	DeferUntil *time.Time `json:"defer_until,omitempty"`
	// IsBlocked carries bd's denormalized dependency-ready projection. Nil
	// means the store did not provide it and cached ready falls back to
	// dependency-derived readiness for backward compatibility.
	IsBlocked *bool `json:"is_blocked,omitempty"`
	// CloseReason says why the bead was closed. It is empty while the bead is
	// not closed, and when the closer gave no reason. bd-backed stores read
	// bd's close_reason column (written by `bd close --reason`); stores that
	// hold the whole row record the trimmed metadata.close_reason a closer
	// stamped before closing, the same value BdStore and NativeDoltStore
	// forward to their close. Reopening clears it.
	CloseReason string `json:"close_reason,omitempty"`
	// IndefinitelyDeferred preserves bd's status-based deferral after richer
	// statuses normalize to Gas City's three-state model. It is set whenever
	// the store records bd's deferred status, dated or not: defer_until only
	// names when bd's own sweep may lift the deferral, and gc honors the lift
	// once the store records it (#6207). Cache notifications restore
	// status="deferred" on the event wire so another process can reconstruct
	// it; other JSON surfaces remain unchanged.
	//
	// No read surface exposes it, so the two projections of the same bead
	// disagree by design: a direct .gc/events.jsonl reader sees the
	// status="deferred" EncodeBeadEventPayload wrote, while the HTTP, SSE and
	// --json surfaces re-project through this struct and report status="open"
	// and is_blocked=false, with a defer_until that is null (a dateless
	// deferral) or already past (a dated one the store has not woken) — signals
	// that all read as "ready" for a bead ready deliberately excludes. An
	// operator asking why a bead is not being picked up has nothing to read;
	// giving the exclusion a derived read-only representation is a wire-design
	// decision, not a consequence of this tag.
	IndefinitelyDeferred bool `json:"-"`
	// CreatedBy and Owner mirror bd's created_by/owner columns. Together with
	// Notes, AwaitType and AwaitID they are the plain columns bd emits on its
	// JSON projections that this type did not model, so every store dropped
	// them and a bead read through gc showed less than the same bead read
	// through bd. Empty on stores whose schema predates them.
	//
	// READ-ONLY PROJECTION. No write path persists any of the five: they are
	// absent from Create's argument list, from UpdateOpts, and from every exec
	// create/update request shape. Setting one on a Bead handed to Create is
	// therefore silently dropped — populate them through bd (`bd gate create`,
	// `bd update --notes`, …) and read them back here.
	CreatedBy string `json:"created_by,omitempty"`
	Owner     string `json:"owner,omitempty"`
	// Notes mirrors bd's notes column. The three remaining fields of bd's
	// projection (comment_count, dependency_count, dependent_count) are
	// backend-computed over relations and comments rather than plain columns,
	// and are deliberately out of scope here.
	Notes string `json:"notes,omitempty"`
	// AwaitType and AwaitID are the condition a gate bead waits on, mirroring
	// bd's await_type/await_id columns: the type ("human", "timer", "gh:run",
	// "gh:pr", "mail") and the identifier it is scoped to (a run id, a PR
	// number, a "<rig>:<bead-id>" pair). bd renders a gate as the pair, so
	// carrying only the type would report that a gate waits on a PR without
	// saying which one. Both were absent from this type, so a gate bead served
	// from any store dropped its condition silently. Empty for every non-gate
	// bead.
	AwaitType string `json:"await_type,omitempty"`
	AwaitID   string `json:"await_id,omitempty"`
	// SourceStatus is the status the backing store recorded, as read, before
	// Status folded it into Gas City's three-state model: bd's blocked,
	// deferred, review, testing, hooked and pinned all read as "open". Empty
	// means the store did not report one, or an explicit status transition
	// (setBeadStatus) or an event-carried status superseded it. Like
	// IndefinitelyDeferred it is store-internal and json:"-". CachingStore
	// reads it to tell a row a Live read omits by design from one another
	// process changed: a NativeDoltStore Live "open" is bd's raw open
	// (nativeListPushesRawOpen), so a parked row is absent from that page
	// without being stale. It is also what keeps a row bd records as blocked,
	// hooked or pinned out of Ready: IsReadyCandidateForTier reads it, since
	// bd ready withholds those rows while Status and IsBlocked do not say so.
	SourceStatus string `json:"-"`
	// Revision is the store-internal optimistic-concurrency token for
	// ConditionalWriter. It is deliberately json:"-" so it stays off every HTTP
	// and SSE wire path (beads.Bead is both the Huma response type and the SSE
	// bead-event payload): the OpenAPI spec and generated clients are
	// byte-untouched until the Stage-4 wire promotion flips this tag to
	// json:"revision,omitempty". Because json:"-" also skips decode, stores are
	// responsible for populating it internally by their own means — BdStore
	// stamps it from bd's machine JSON via the bdIssue envelope (pre-#4682 bd
	// omits it, leaving 0); the native Mem/File stores maintain it per bead, and
	// FileStore must persist it out of band because json:"-" keeps it out of the
	// on-disk []Bead too. A revision observed through a caching layer may lag its
	// backing store until reconcile or CAS-failure eviction; callers read it only
	// through ConditionalWriter (equality-only; see the revision contract).
	Revision int64 `json:"-"`
	// ClaimFence is the store-internal ownership fence: a monotonic counter
	// bumped ONLY on ownership transitions — a claim/unclaim/release, an
	// assignee change, or a reopen (closed→open) — never by content mutations
	// (title, notes, metadata) or a close. It mirrors beads' claim_fence column
	// (migration 0055) so GC-side guarded-release paths and their unit tests are
	// non-vacuous: a guarded release compares it (bd --if-fence) and a stale
	// incarnation holding an old fence gets a typed conflict instead of
	// unclaiming a bead a fresh owner already re-claimed. Like Revision it is
	// json:"-" (off every HTTP/SSE wire path); the native Mem/File stores
	// maintain it per bead and FileStore persists it out of band. A bd-backed
	// store leaves it 0 until the pinned bd emits claim_fence.
	ClaimFence int64 `json:"-"`
}

// UpdateOpts specifies which fields to change. Nil pointers are skipped.
type UpdateOpts struct {
	Title        *string // set title (nil = no change)
	Status       *string // set status (nil = no change)
	Type         *string // set issue type (nil = no change)
	Priority     *int    // set priority (nil = no change)
	Description  *string
	ParentID     *string
	Assignee     *string  // set assignee (nil = no change)
	Labels       []string // append these labels (nil = no change)
	RemoveLabels []string // remove these labels (nil = no change)
	Metadata     map[string]string
	// UnsetMetadata removes these metadata keys. It is bd's
	// `update --unset-metadata` and has bd's semantics: it is applied AFTER
	// every Metadata set (so a key named in both ends up absent), and removing
	// a key the bead does not carry is a no-op rather than an error.
	//
	// It is served by the unconditional Update of MemStore (and FileStore),
	// SQLiteStore (and its Tx), BdStore (and the ProxiedStore and
	// DoltliteReadStore that delegate to it), and a CachingStore over any of
	// them. Every revision-guarded path refuses it
	// (validateConditionalUpdateOpts). A write path that cannot remove a key
	// (NativeDoltStore, the BdStore Tx, the exec protocol) refuses it with
	// ErrUnsetMetadataUnsupported rather than silently keeping the key.
	UnsetMetadata []string
}

// ErrUnsetMetadataUnsupported reports an UpdateOpts.UnsetMetadata write on a
// path that cannot remove a metadata key. It is a refusal, never a partial
// write: the whole update is rejected before anything is applied.
var ErrUnsetMetadataUnsupported = errors.New("unsetting metadata keys is not supported on this write path")

// refuseUnsetMetadata is the fail-closed guard for write paths that do not
// implement UpdateOpts.UnsetMetadata. A path that ignored the field would
// report success while the key stayed set.
func refuseUnsetMetadata(path string, opts UpdateOpts) error {
	if len(opts.UnsetMetadata) == 0 {
		return nil
	}
	return fmt.Errorf("%s: %w", path, ErrUnsetMetadataUnsupported)
}

// unsetMetadataKeys deletes opts.UnsetMetadata from metadata in place. It runs
// after the Metadata sets, matching bd's set-then-unset order.
func unsetMetadataKeys(metadata map[string]string, keys []string) {
	for _, key := range keys {
		delete(metadata, key)
	}
}

// ConditionalAssignmentReleaser is implemented by stores that can release an
// in-progress assignment only when the current status and assignee still match
// the expected snapshot.
//
// FAMILY DIVERGENCE LEDGER (not pinned by any conformance suite today). The
// implementations do not agree on two edges, and both became visible when
// NativeDoltStore moved onto issueops.Releaser (ga-8tiw9). They are recorded
// rather than reconciled because deciding WHICH answer is right is a contract
// question with callers on both sides:
//
//   - RELEASABLE STATUS. MemStore, SQLiteStore and the pre-role NativeDoltStore
//     release only from in_progress; a row that is open but still carries an
//     assignee is a no-op for them. issueops.Releaser's transition is defined
//     over open ∪ in_progress, so the role-backed NativeDoltStore releases that
//     row. The role's answer is arguably the useful one — an open row bearing
//     an assignee is precisely the orphaned claim gc's reconcilers exist to
//     clear — but it is a widening, and no case in
//     storebindingtest's graph suite distinguishes the two.
//   - AN EMPTY EXPECTED HOLDER over an in_progress row whose assignee is empty.
//     MemStore and the pre-role NativeDoltStore report true (they compare "" to
//     "" and release). The role-backed NativeDoltStore reports (false, nil)
//     without dialing: the role refuses a non-nil expectation of "" as
//     ErrValidation, and a nil one would select the unconditional path whose
//     ownership fence's subject is the ACTOR — which for gc is the city, never
//     the holder. "Release a row nobody holds" describes no release, so the
//     role's own model calls this ErrNotClaimed.
//
// FOLLOW-UP QUESTION for the conformance suite, open as ga-0o6h8j: should
// RunConditionalWriterConformance (or storebindingtest's graph suite) pin one
// semantic for each? Until one does, NativeDoltStore's and MemStore's current
// answers are pinned side by side in
// TestReleaseIfCurrentPinsTheFamilyDivergenceEdges, so a flip in either store
// fails a test instead of passing silently.
type ConditionalAssignmentReleaser interface {
	ReleaseIfCurrent(id, expectedAssignee string) (bool, error)
}

// ConditionalAssigneeTransferer is implemented by stores that can move an
// in-progress assignment from one exact assignee spelling to another only
// while the bead still carries the expected holder -- the same capability
// family as ConditionalAssignmentReleaser, with the opposite terminal
// assignee (a new holder instead of none). See BdStore.TransferIfCurrent
// (bdstore_conditional_release.go) and NativeDoltStore.TransferIfCurrent
// (native_dolt_store_conditional.go) for the full per-store contract,
// including the reassignment-steal fence each skips because the CAS names
// the holder explicitly. A store that cannot atomically transfer reports
// ErrConditionalTransferUnsupported, discovered the same way as every other
// optional capability here: type-assert on the resolved store, never on a
// wrapper.
//
// GROUNDWORK: no production caller depends on this interface yet. Outside
// the forwarding wrappers, the only production TransferIfCurrent call is
// cmd/gc's hookClaimRestampWithBdStore, on a BdStore it constructs itself.
// CachingStore and cmd/gc's emitting class-store wrapper forward the
// capability. Wrappers that forward ReleaseIfCurrent but not this include
// ProxiedStore, the cmd/gc policy wrapper and splittest's StrictStore, so a
// type assertion on any of them fails even over a capable store. Wire them
// before the first caller relies on the capability through a wrapper.
type ConditionalAssigneeTransferer interface {
	TransferIfCurrent(id, fromAssignee, toAssignee string) (bool, error)
}

// AssignmentGuardedUpdater is implemented by stores whose backend can apply an
// update only while the bead still has an expected status and assignee,
// checked inside the same write. It fences an assignment change on the facts
// it was decided from where the store has no revision fence: BdStore without
// --if-revision answers it with `bd update --if-status --if-assignee`.
//
// An empty expectedAssignee means the bead must be unassigned. UpdateIfAssignment
// reports true when the update landed, and false with nothing written when the
// status or assignee no longer match or the id resolves to no bead. A store
// whose backend lacks the guard returns ErrConditionalWriteUnsupported, also
// with nothing written. opts follows the UpdateIfMatch shape: no labels and no
// parent, because the guard does not cover them.
type AssignmentGuardedUpdater interface {
	UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts UpdateOpts) (bool, error)
}

// AssignmentGuardedUpdaterFor returns the guarded-update capability of store,
// following declared conditional-writes resolution targets exactly as
// MetadataCASWriterFor does. Like ConditionalWriterForTarget it applies no
// rollout mode.
//
// A wrapper that carries the method structurally whatever it wraps answers
// through AssignmentGuardedUpdaterHandleProvider, so discovery over it finds
// the capability only when its backing has one.
func AssignmentGuardedUpdaterFor(store Store) (AssignmentGuardedUpdater, bool) {
	if store == nil {
		return nil, false
	}
	store = followConditionalWritesResolveTarget(store)
	if provider, ok := store.(AssignmentGuardedUpdaterHandleProvider); ok {
		return provider.AssignmentGuardedUpdaterHandle()
	}
	updater, ok := store.(AssignmentGuardedUpdater)
	return updater, ok
}

// AssignmentGuardedUpdaterHandleProvider lets a wrapper expose the guarded
// update of its backing, still writing through itself, without claiming it
// when that backing cannot provide it.
type AssignmentGuardedUpdaterHandleProvider interface {
	AssignmentGuardedUpdaterHandle() (AssignmentGuardedUpdater, bool)
}

// ConditionalWriter is implemented by stores that can apply a write only when
// the caller's snapshot of the bead is still current. It is an optional store
// capability, discovered like ConditionalAssignmentReleaser: type-assert on the
// resolved store (or use ConditionalWriterFor), never on a wrapper.
//
// REVISION CONTRACT (normative — RunConditionalWriterConformance executes this
// table against every implementing store, including real bd under the
// integration build tag):
//
//   - Every mutated bead carries a nonzero opaque int64 revision. Callers may
//     test it only for equality; arithmetic, ordering across beads, and gap
//     inference are undefined. A token is never intentionally reused during one
//     bead's observed lifetime. A never-mutated bead may read back as zero (a
//     row an older binary inserted before its store minted a token on insert,
//     or a row seeded at zero). That zero is the row's real token, compared
//     exactly like any other: a fence at zero lands while the row is
//     unrewritten and is refused after any whole-row mutation below. A read
//     that omits the revision reads as zero too, so a fence on it fails
//     closed; re-read the row for its token.
//   - Every successful mutation of revision-guarded whole-row content —
//     conditional or unconditional — mints a fresh nonzero revision. This
//     covers row-backed Update fields, metadata writes, Close, and Reopen;
//     reads never change it. A same-value update (setting a field to what it
//     already holds) succeeds but may leave the revision unchanged.
//     Separate label/parent persistence and derived or heartbeat fields are
//     outside this guarantee.
//   - Denormalized/derived projection columns are OUTSIDE this guarantee. bd
//     maintains a denormalized is_blocked column on the issue row that other
//     beads' dependency/close/route writes recompute (the same reason bd pins
//     updated_at during that recompute); whether such a derived-state rewrite
//     bumps the revision is backend-dependent and callers must not rely on
//     either answer. This is why every consumer treats PreconditionFailedError
//     as a re-read trigger, never as a conclusion about what changed.
//   - The immediately prior token is stale after a whole-row mutation and is
//     rejected; concurrent writes with the same observed revision have exactly
//     one winner. Backends may generate either counters or random tokens.
//
// GRANULARITY CONTRACT: consumers may assume NEITHER value-level nor
// revision-level conflict semantics. Backends differ — sqlite and the native
// library implement CompareAndSetMetadataKey as server-side value-CAS (an
// unrelated-key write does not conflict); BdStore emulates it over --if-revision
// (an unrelated-key write CAN produce a spurious retry internally). Callers get
// the value-CAS RESULT either way, but must not build timing or interference
// assumptions on top of it.
type ConditionalWriter interface {
	// UpdateIfMatch applies row-backed opts only if the bead's revision equals
	// expectedRevision; otherwise it returns *PreconditionFailedError. A store
	// that persists ParentID through separate writes rejects it with
	// *ConditionalUpdateFieldUnsupportedError. Labels and RemoveLabels are
	// applied under the same revision check only by a store that guards them
	// (conditionalLabelsGuard: MemStore, SQLiteStore, NativeDoltStore, and a
	// CachingStore over one of those); bd-backed stores and FileStore reject
	// them the same way. Callers must therefore handle that error rather than
	// assume the fields applied.
	//
	// On NativeDoltStore the label guarantee runs one way. A label CAS mints a
	// revision (it advances beadmeta.LabelRevisionMetadataKey on the row), but
	// an unconditional label-only Update does not: upstream label writes touch
	// only the label and event tables. A CAS read before such an Update
	// therefore still succeeds after it. Label deltas commute, so both changes
	// survive, but a CAS cannot tell that the label set moved.
	UpdateIfMatch(id string, expectedRevision int64, opts UpdateOpts) error
	// CloseIfMatch closes the bead only if its revision equals expectedRevision;
	// otherwise it returns *PreconditionFailedError.
	CloseIfMatch(id string, expectedRevision int64) error
	// DeleteIfMatch deletes the bead only if its revision equals
	// expectedRevision; otherwise it returns *PreconditionFailedError.
	DeleteIfMatch(id string, expectedRevision int64) error

	// CompareAndSetMetadataKey atomically sets metadata[key] = next iff the
	// current value equals expected. expected == "" matches a key that is absent
	// OR present with the empty value (the two states are indistinguishable to
	// callers; release paths write "" to clear). Returns (true, nil) on swap,
	// (false, nil) on a genuine value mismatch (the caller lost), and (false,
	// err) for everything else.
	CompareAndSetMetadataKey(id, key, expected, next string) (bool, error)
}

// AtomicConditionalCloser closes a bead and merges metadata only when the
// bead's revision still equals expectedRevision. Implementations commit the
// metadata and close together, or neither change persists.
//
// This is deliberately narrower than ConditionalWriter: it is needed only by
// terminal-state writers that cannot tolerate a metadata/close split, and is
// exposed only by stores that can prove both operations share one transaction.
type AtomicConditionalCloser interface {
	CloseWithMetadataIfMatch(id string, expectedRevision int64, metadata map[string]string) (Bead, error)
}

// AtomicConditionalCloserHandleProvider lets a wrapper expose the atomic
// terminal-write capability of its resolved backing without claiming it when
// that backing cannot provide it.
type AtomicConditionalCloserHandleProvider interface {
	AtomicConditionalCloserHandle() (AtomicConditionalCloser, bool)
}

// AtomicConditionalCloserFor returns the atomic terminal-write capability when
// store implements it. Unlike ConditionalWriterFor, this is not a rollout
// policy seam: callers must refuse when the underlying store cannot provide
// this all-or-nothing operation.
func AtomicConditionalCloserFor(store Store) (AtomicConditionalCloser, bool) {
	if store == nil {
		return nil, false
	}
	store = followConditionalWritesResolveTarget(store)
	if provider, ok := store.(AtomicConditionalCloserHandleProvider); ok {
		return provider.AtomicConditionalCloserHandle()
	}
	closer, ok := store.(AtomicConditionalCloser)
	return closer, ok
}

// ErrEmptyConditionalUpdate reports an UpdateIfMatch with no fields to apply.
// The three in-tree implementations diverged here (bd cannot express an empty
// fenced update; the native stores validated-and-bumped), so the contract is
// pinned as invalid input: an empty fenced update neither evaluates the fence
// nor bumps the revision on ANY store.
var ErrEmptyConditionalUpdate = errors.New("conditional update: empty UpdateOpts (nothing to apply)")

// ConditionalUpdateFieldUnsupportedError reports an UpdateIfMatch option that
// is not row-backed across every ConditionalWriter implementation.
type ConditionalUpdateFieldUnsupportedError struct {
	Field string
}

// Error reports the conditional-update field that cannot be revision-guarded.
func (e *ConditionalUpdateFieldUnsupportedError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("conditional update: %s is not supported with revision matching", e.Field)
}

// conditionalLabelsGuard is implemented by stores whose UpdateIfMatch applies
// Labels and RemoveLabels inside its revision check and moves the revision
// with them, so the next revision read sees the label change.
type conditionalLabelsGuard interface {
	conditionalLabelsGuarded() bool
}

// conditionalLabelsGuarded reports whether store guards labels in
// UpdateIfMatch. A store that does not say so refuses them.
func conditionalLabelsGuarded(store any) bool {
	guard, ok := store.(conditionalLabelsGuard)
	return ok && guard.conditionalLabelsGuarded()
}

// validateConditionalUpdateOpts rejects, before any store evaluates a revision
// fence or mutates state, the fields the store cannot fold into the guarded
// update: the parent always, and the labels unless labelsGuarded.
func validateConditionalUpdateOpts(o UpdateOpts, labelsGuarded bool) error {
	switch {
	case o.ParentID != nil:
		return &ConditionalUpdateFieldUnsupportedError{Field: "parent_id"}
	case len(o.UnsetMetadata) > 0:
		return &ConditionalUpdateFieldUnsupportedError{Field: "unset_metadata"}
	case !labelsGuarded && len(o.Labels) > 0:
		return &ConditionalUpdateFieldUnsupportedError{Field: "labels"}
	case !labelsGuarded && len(o.RemoveLabels) > 0:
		return &ConditionalUpdateFieldUnsupportedError{Field: "remove_labels"}
	case isEmptyUpdateOpts(o):
		return ErrEmptyConditionalUpdate
	default:
		return nil
	}
}

// isEmptyUpdateOpts reports whether opts carries no mutation at all.
func isEmptyUpdateOpts(o UpdateOpts) bool {
	return o.Title == nil && o.Status == nil && o.Type == nil && o.Priority == nil &&
		o.Description == nil && o.ParentID == nil && o.Assignee == nil &&
		len(o.Labels) == 0 && len(o.RemoveLabels) == 0 && len(o.Metadata) == 0
}

// ConditionalWriterHandleProvider exposes a conditional-write handle for stores
// whose capability depends on wrapped runtime state.
type ConditionalWriterHandleProvider interface {
	ConditionalWriterHandle() (ConditionalWriter, bool)
}

// ConditionalWriterFor returns the conditional-write capability for store when
// one is available. It preserves ordinary ConditionalWriter implementations and
// lets wrappers expose a delegated handle without claiming the interface
// globally — mirroring GraphApplyFor. It does NOT unwrap the class_store.go
// typed wrappers (WorkStore, GraphStore, …): those embed the Store interface, so
// optional capabilities are not promoted through them and a direct assertion on
// the wrapper fails. A caller holding a typed class wrapper reaches the
// capability with beads.As[ConditionalWriter], which sees through it; passing
// the unwrapped .Store field here is the older unwrap the storeclass lint
// baselines.
func ConditionalWriterFor(store Store) (ConditionalWriter, bool) {
	if store == nil {
		return nil, false
	}
	if writer, ok := store.(ConditionalWriter); ok {
		return writer, true
	}
	if provider, ok := store.(ConditionalWriterHandleProvider); ok {
		return provider.ConditionalWriterHandle()
	}
	return nil, false
}

// ConditionalWriterForTarget is ConditionalWriterFor on the store a wrapper
// declares as its conditional-writes resolution target
// (ConditionalWritesResolveTargeter), which is how MetadataCASWriterFor and
// AtomicConditionalCloserFor find their capabilities through the cmd/gc
// policy store and the typed class wrappers. Like them it applies no rollout
// mode: it serves effects that must fence whenever the store can, such as a
// destructive delete or an ownership release. A writer it returns can still
// answer ErrConditionalWriteUnsupported at call time (BdStore without
// --if-revision, a legacy SQLite layout), and the caller decides what that
// means.
func ConditionalWriterForTarget(store Store) (ConditionalWriter, bool) {
	if store == nil {
		return nil, false
	}
	return ConditionalWriterFor(followConditionalWritesResolveTarget(store))
}

// PreconditionFailedError reports that a conditional write was rejected because
// the bead's revision moved (bd exit 9 / the store's WHERE clause matched no
// row). Expected/Current come from the backend's machine JSON when parseable and
// are zero otherwise; Raw preserves the backend body for forensics.
type PreconditionFailedError struct {
	ID       string
	Expected int64
	Current  int64
	Raw      string
}

// Error reports the bead and the expected/current revisions.
func (e *PreconditionFailedError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("conditional write on %s: precondition failed (expected revision %d, current %d)",
		e.ID, e.Expected, e.Current)
}

// IsPreconditionFailed reports whether err is or wraps a *PreconditionFailedError.
func IsPreconditionFailed(err error) bool {
	var pfe *PreconditionFailedError
	return errors.As(err, &pfe)
}

// GateRefusalError reports that the backend refused THIS conditional write for a
// policy reason (e.g. bd's close-authority guard) rather than a revision
// mismatch. It is per-write and never latches the store incapable.
type GateRefusalError struct {
	ID   string
	Verb string
	Code string // machine body code, "" if absent
	Raw  string
}

// Error reports the refused verb, bead, and policy code.
func (e *GateRefusalError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("conditional %s on %s refused by gate (code %q)", e.Verb, e.ID, e.Code)
}

// IsGateRefusal reports whether err is or wraps a *GateRefusalError.
func IsGateRefusal(err error) bool {
	var gre *GateRefusalError
	return errors.As(err, &gre)
}

// CASRetriesExhaustedError reports that BdStore's bounded metadata-CAS emulation
// ran out of attempts under cross-key revision interference. It is distinct from
// PreconditionFailedError: the caller did NOT lose the value race; the store
// could not get a clean shot. Consumers back off and re-enter level-triggered.
type CASRetriesExhaustedError struct {
	ID, Key      string
	Attempts     int
	LastRevision int64
}

// Error reports the bead, key, attempt budget, and last revision observed.
func (e *CASRetriesExhaustedError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("conditional metadata CAS on %s[%s] exhausted %d attempts (last revision %d)",
		e.ID, e.Key, e.Attempts, e.LastRevision)
}

// IsCASRetriesExhausted reports whether err is or wraps a *CASRetriesExhaustedError.
func IsCASRetriesExhausted(err error) bool {
	var cre *CASRetriesExhaustedError
	return errors.As(err, &cre)
}

// IsRetryableConflict reports whether err is a store write conflict that is
// known not to have committed, so that repeating the request is safe: a
// Dolt/MySQL serialization conflict, or a *CASRetriesExhaustedError. Ambiguous
// connection failures (i/o timeout, invalid connection, an indeterminate
// commit) are deliberately not retryable: the write may have landed.
// A bare ErrVersionMismatch is the conditional writers' fence, not exhaustion,
// and is not retryable either.
func IsRetryableConflict(err error) bool {
	return isNativeDoltSerializationConflict(err) || IsCASRetriesExhausted(err)
}

// IsConditionalWriteUnsupported reports whether err is or wraps
// ErrConditionalWriteUnsupported.
func IsConditionalWriteUnsupported(err error) bool {
	return errors.Is(err, ErrConditionalWriteUnsupported)
}

// AtomicTxStore is implemented by stores whose Tx commits the whole callback
// atomically: when the callback returns an error, none of its writes persist.
// Stores that do not implement it (or whose AtomicTx returns false) may leave
// partial writes after a failed Tx — see the Store.Tx contract — so callers that
// need an all-or-nothing multi-write swap must either require such a store or
// sequence their writes so a partial failure stays recoverable on non-atomic
// backends.
type AtomicTxStore interface {
	// AtomicTx reports whether Store.Tx rolls the whole callback back on error.
	AtomicTx() bool
}

// StoreSupportsAtomicTx reports whether store's Tx provides atomic rollback. It
// returns false for any store that does not implement AtomicTxStore, matching
// the conservative Store.Tx contract for backends without native transactions.
func StoreSupportsAtomicTx(store Store) bool {
	a, ok := store.(AtomicTxStore)
	return ok && a.AtomicTx()
}

// Tx is the write surface available inside a Store.Tx callback.
// Keep this interface limited to methods needed by current transactional
// write pairs; do not add Store methods speculatively.
type Tx interface {
	Create(b Bead) (Bead, error)
	Update(id string, opts UpdateOpts) error
	SetMetadataBatch(id string, kvs map[string]string) error
	Close(id string) error
}

func runSequentialTx(tx Tx, fn func(Tx) error) error {
	if fn == nil {
		return errors.New("beads tx: nil callback")
	}
	return fn(tx)
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	cloned := *v
	return &cloned
}

func cloneTimePtr(v *time.Time) *time.Time {
	if v == nil {
		return nil
	}
	cloned := *v
	return &cloned
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	cloned := *v
	return &cloned
}

// containerTypes enumerates bead types that group child beads for
// batch expansion during dispatch.
var containerTypes = map[string]bool{
	"convoy": true,
}

// IsContainerType reports whether the bead type groups child beads
// that should be expanded during dispatch.
func IsContainerType(t string) bool {
	return containerTypes[t]
}

// moleculeTypes enumerates bead types that represent attached or
// standalone molecules (wisps, full molecules).
var moleculeTypes = map[string]bool{
	"molecule": true,
	"wisp":     true,
}

// IsMoleculeType reports whether the bead type represents a molecule
// or wisp attached to a parent bead.
func IsMoleculeType(t string) bool {
	return moleculeTypes[t]
}

// readyExcludeTypes enumerates bead types that Ready() excludes by
// default. These are infrastructure or workflow-container types that
// represent internal bookkeeping rather than actionable work. This is a
// superset of the exclusion list in the bd CLI's GetReadyWork query: bd
// natively excludes only merge-request, gate, molecule, message, agent, role
// and rig, so a raw `bd ready` still returns step, convoy, session,
// startup-health-episode, op and stalled-bead-episode. gc's stores re-filter
// bd's rows through IsReadyCandidateForTier, which is what keeps those six out
// of gc's Ready(). The bd side is pinned by
// TestBdBasicCRUD/ReadyNativeTypeExclusion in test/acceptance (a type added to
// this map needs adding to one of that test's two lists too); bd is pinned
// in lockstep with gc's linked beads (ga-drlztz), so do not bump it to close
// the gap.
var readyExcludeTypes = map[string]bool{
	"merge-request":          true, // processed by automation
	"gate":                   true, // async wait conditions
	"molecule":               true, // workflow containers
	"step":                   true, // non-root formula steps; parent molecule is the actionable unit (#1039)
	"convoy":                 true, // sling-minted container; groups child beads, never actionable Ready work (#3591)
	"message":                true, // mail/communication items
	"session":                true, // runtime/session continuity beads, never actionable work
	"agent":                  true, // identity/state tracking beads
	"role":                   true, // agent role definitions
	"rig":                    true, // rig identity beads
	"startup-health-episode": true, // per-session-name bookkeeping record, never actionable Ready work (ga-o04bfr.1.1)
	"op":                     true, // conversation operation journal op, fact and runtime rows; lanes execute them, never Ready (internal/opjournal)
	"stalled-bead-episode":   true, // per-target-bead stall bookkeeping record, never actionable Ready work (internal/beadstall)
}

var readyBlockingDependencyTypes = map[string]bool{
	"blocks":             true,
	"waits-for":          true,
	"conditional-blocks": true,
}

// IsReadyBlockingDependencyType reports whether a dependency type blocks a
// bead from Ready() until the dependency target closes.
func IsReadyBlockingDependencyType(t string) bool {
	return readyBlockingDependencyTypes[t]
}

// DependencySatisfied reports whether a blocking dependency's current state
// satisfies the dependent, given the dependency's status and its
// gc.work_outcome metadata value (ga-a7v0ex).
//
// A dependency that has not closed never satisfies. A closed dependency
// satisfies unless it was explicitly typed blocked: most closed beads carry
// no gc.work_outcome yet (work_record_gate.go is warn-only), so the empty
// value stays backward-compatible, and an unrecognized future value fails
// open rather than newly stalling dependents it doesn't understand.
//
// Callers pass ReadinessWorkOutcome(dep.Metadata), not the raw gc.work_outcome,
// so a dependency whose control-plane step passed is never vetoed.
func DependencySatisfied(depStatus, depWorkOutcome string) bool {
	if depStatus != "closed" {
		return false
	}
	return depWorkOutcome != beadmeta.WorkOutcomeBlocked
}

// ReadinessWorkOutcome is the gc.work_outcome value readiness should judge a
// closed dependency by. gc.outcome is the control-plane step result that
// internal/dispatch sequences a workflow on, and gc.work_outcome the worker's
// work-record disposition (ADR-0009); the two vocabularies are disjoint and can
// disagree. A step that closed with gc.outcome=pass has already been advanced
// past by dispatch, so letting gc.work_outcome=blocked veto its dependents
// strands them: the graph waits on work that readiness never offers to any
// worker. When the step passed, its work outcome does not gate readiness.
//
// The override applies only to formula step beads (those carrying
// gc.step_ref). A plain work bead can also carry gc.outcome=pass — the core
// mol-do-work formula stamps it on the work bead it closes, blocked or not —
// and there gc.outcome is not a dispatch verdict, so its blocked work outcome
// keeps withholding dependents.
func ReadinessWorkOutcome(metadata map[string]string) string {
	if metadata[beadmeta.StepRefMetadataKey] != "" && metadata[beadmeta.OutcomeMetadataKey] == beadmeta.OutcomePass {
		return ""
	}
	return metadata[beadmeta.WorkOutcomeMetadataKey]
}

// IsReadyExcludedType reports whether the bead type is excluded from
// Ready() results by default.
func IsReadyExcludedType(t string) bool {
	return readyExcludeTypes[t]
}

// IsReadyCandidate reports whether a bead passes the store-independent default
// Ready filters: open status, main tier, actionable type, and no future
// defer_until. Dependency and assignee checks are store-specific and happen
// separately.
func IsReadyCandidate(b Bead, now time.Time) bool {
	return IsReadyCandidateForTier(b, now, TierIssues)
}

// IsReadyCandidateForTier reports whether a bead passes the store-independent
// Ready filters for the requested storage tier: open status, the tier, an
// actionable type, no deferral, and no recorded status bd ready withholds
// (see isRecordedNonReadyStatus).
func IsReadyCandidateForTier(b Bead, now time.Time, tier TierMode) bool {
	switch tier {
	case TierWisps:
		if !b.Ephemeral && !b.NoHistory {
			return false
		}
	case TierBoth:
		// no tier filter
	default: // TierIssues
		if b.Ephemeral {
			return false
		}
	}
	return b.Status == "open" &&
		!IsReadyExcludedBead(b) &&
		!IsDeferred(b, now) &&
		!isRecordedNonReadyStatus(b)
}

// IsReadyExcludedBead reports whether a bead is infrastructure rather than
// actionable Ready work.
func IsReadyExcludedBead(b Bead) bool {
	return IsReadyExcludedType(b.Type) || HasReadyExcludedLabel(b)
}

// HasReadyExcludedLabel reports whether a bead carries a label that marks it
// as infrastructure bookkeeping (session continuity, order tracking,
// conversation operation journal rows) rather than actionable Ready work.
// Distinct from IsReadyExcludedType: a bead may be label-excluded regardless
// of its type. Callers that have already constrained the bead's type (e.g.
// iterating known-convoy beads) use this to test only the label dimension.
func HasReadyExcludedLabel(b Bead) bool {
	for _, label := range b.Labels {
		switch label {
		case "gc:session", "gc:order-tracking", "order-tracking",
			"gc:op", "gc:fact", "gc:rt": // op, fact and runtime rows; canonical: internal/opjournal
			return true
		}
	}
	return false
}

// IsDeferred reports whether a bead is hidden by bd's deferred status (dated
// or not, until the store itself lifts the deferral) or by a future
// defer_until on a row the store does not record as deferred.
// cmd_hook's filterUnreadyHookCandidates mirrors both halves on raw bd JSON,
// before this normalization: isStoreDeferredHookCandidate reads the raw
// status and isFutureDeferredHookCandidate the date.
func IsDeferred(b Bead, now time.Time) bool {
	return b.IndefinitelyDeferred ||
		(b.DeferUntil != nil && b.DeferUntil.After(now))
}

// isRecordedNonReadyStatus reports whether the store recorded b with a
// built-in status bd ready withholds although Status folds it to "open":
// blocked, hooked or pinned. bd ready admits status open and any custom status
// in the active category, so only these three built-in non-active statuses are
// excluded; "deferred" is IsDeferred's. This city configures no custom
// statuses, and the set is closed because a custom status cannot reuse a
// built-in name. A custom status that is not active therefore still reads as a
// candidate here, deliberately. An empty SourceStatus means the store reported
// none, so nothing is excluded.
func isRecordedNonReadyStatus(b Bead) bool {
	switch b.SourceStatus {
	case "blocked", "hooked", "pinned":
		return true
	}
	return false
}

// setBeadStatus applies an explicit Gas City status transition. Any such
// transition supersedes richer source status that was normalized on read. A
// bead that is not closed has no close reason, so leaving closed drops it, as
// bd's reopen clears its close_reason column.
func setBeadStatus(b *Bead, status string) {
	b.Status = status
	b.IndefinitelyDeferred = false
	b.SourceStatus = ""
	if status != "closed" {
		b.CloseReason = ""
	}
}

// dropCloseReasonMetadata removes metadata.close_reason from a bead a
// whole-row store is reopening. That key is the input to the bead's next close
// (recordCloseReason, BdStore's and NativeDoltStore's --reason forwarding), so a
// reopened bead that kept it handed the old reason to a later close made
// without one. The metadata map is replaced, never mutated in place, since
// callers may share it.
//
// The stores that clear the key before reopening (BdStore, NativeDoltStore,
// exec; staleCloseReasonToClear) set it to "" rather than removing it.
// CachingStore's Reopen fallback patch removes it over any backing, so over
// those three the next reconcile reads the backing's "" as a metadata change
// and announces a bead.updated that no write made (ga-et1toc).
func dropCloseReasonMetadata(b *Bead) {
	if _, ok := b.Metadata[closeReasonMetadataKey]; !ok {
		return
	}
	md := make(map[string]string, len(b.Metadata)-1)
	for k, v := range b.Metadata {
		if k != closeReasonMetadataKey {
			md[k] = v
		}
	}
	b.Metadata = md
}

// closeReasonMetadataKey is the metadata key a closer stamps with its reason
// before closing (bd close --reason's input on stores that forward it).
const closeReasonMetadataKey = "close_reason"

// staleCloseReasonToClear reports whether b, about to be reopened, carries a
// metadata.close_reason that must be cleared first. Stores whose reopen cannot
// edit metadata in the same write (BdStore, NativeDoltStore, exec) clear it
// BEFORE reopening, so a reopen replayed afterwards still finds it cleared. A
// closed bead reports CloseReason from the store's own close_reason column,
// which the clear leaves alone, but a reader of the key itself sees the clear
// while the bead is still closed, and keeps seeing it if the reopen fails: a
// retention-swept message (beadmail's isRemovedMessageBead) then reads as
// removed by its user.
func staleCloseReasonToClear(b Bead) bool {
	return b.Status != "open" && strings.TrimSpace(b.Metadata[closeReasonMetadataKey]) != ""
}

// recordCloseReason stamps CloseReason on a bead a whole-row store (MemStore,
// FileStore, SQLiteStore) has just moved from not-closed to closed. The reason
// is the trimmed metadata.close_reason its closer stamped first, which is what
// BdStore and NativeDoltStore forward to their close as well.
func recordCloseReason(b *Bead) {
	b.CloseReason = strings.TrimSpace(b.Metadata["close_reason"])
}

// forgetCloseReason drops the metadata.close_reason recordCloseReason reads,
// on a bead a whole-row store has just moved from closed to not closed. That
// reason belonged to the close the move undoes, as bd's reopen clears its
// close_reason column; kept, the bead's next close would record it again. A
// reason the same write sets is merged after this, so it survives.
func forgetCloseReason(b *Bead) {
	delete(b.Metadata, "close_reason")
}

func isReadyBlockingDependencyType(t string) bool {
	return IsReadyBlockingDependencyType(t)
}

// Dep represents a dependency relationship between two beads. The IssueID
// depends on (is blocked by) DependsOnID. Type describes the relationship
// kind (e.g. "blocks", "tracks", "relates-to").
type Dep struct {
	IssueID     string `json:"issue_id"`
	DependsOnID string `json:"depends_on_id"`
	Type        string `json:"type"` // "blocks", "tracks", "relates-to", etc.
}

// QueryOpt controls query behavior for list methods.
type QueryOpt int

const (
	// IncludeClosed extends the query to include closed beads.
	// Without this, cached queries only return non-closed beads.
	IncludeClosed QueryOpt = iota + 1
	// WithEphemeral routes the legacy label helpers (ListByLabel,
	// ListByMetadata) at the wisps tier instead of the default issues tier.
	WithEphemeral
	// WithBothTiers unions the issues and wisps tiers in a single query.
	// Mutually exclusive with WithEphemeral; if both are passed,
	// WithBothTiers wins.
	WithBothTiers
)

// HasOpt returns true if opts contains the given option.
func HasOpt(opts []QueryOpt, want QueryOpt) bool {
	for _, o := range opts {
		if o == want {
			return true
		}
	}
	return false
}

// Store is the interface for bead persistence. Implementations must assign
// unique non-empty IDs, default Status to "open", default Type to "task",
// and set CreatedAt on Create. The ID format is implementation-specific
// (e.g. "gc-1" for FileStore, "bd-XXXX" for BdStore).
type Store interface {
	// Create persists a new bead. The caller provides Title and optionally
	// Type; the store fills in ID, Status, and CreatedAt. Returns the
	// complete bead.
	Create(b Bead) (Bead, error)

	// Get retrieves a bead by ID. Returns ErrNotFound (possibly wrapped)
	// if the ID does not exist.
	Get(id string) (Bead, error)

	// Update modifies fields of an existing bead. Only non-nil fields in opts
	// are applied. Returns ErrNotFound if the bead does not exist.
	Update(id string, opts UpdateOpts) error

	// Close sets a bead's status to "closed". Returns ErrNotFound if the ID
	// does not exist. Closing an already-closed bead is a no-op.
	Close(id string) error

	// Reopen sets a closed bead's status back to "open". Returns ErrNotFound
	// if the ID does not exist.
	Reopen(id string) error

	// CloseAll closes multiple beads in a single batch operation and sets
	// the given metadata on each bead it closes. An already-closed bead stays
	// closed and is not an error. Past that, what happens to it is NOT part
	// of this contract: stores that read each status first skip it, stores
	// that batch without that read (bd, exec, the native Dolt store) write the
	// metadata onto it, and bd and exec count it as closed. A caller that must
	// leave a finished bead's metadata alone, or needs an exact count, drops
	// its closed ids before calling. Returns the number of beads closed.
	CloseAll(ids []string, metadata map[string]string) (int, error)

	// List returns beads matching the query. Queries must include at least
	// one filter unless AllowScan is set explicitly.
	List(query ListQuery) ([]Bead, error)

	// Legacy helper; prefer List with ListQuery in new code.
	// ListOpen returns non-closed beads by default. With a status argument
	// (e.g., "in_progress" or "closed"), returns only beads matching that
	// status. In-process stores return creation order; external stores may not
	// guarantee order.
	ListOpen(status ...string) ([]Bead, error)

	// Ready returns open, unblocked beads representing actionable work.
	// Infrastructure types (molecule, message, gate, etc.) are excluded
	// to match the bd CLI's GetReadyWork semantics. Same ordering note
	// as List. Pass ReadyQuery to constrain the ready lookup.
	Ready(query ...ReadyQuery) ([]Bead, error)

	// Legacy helper; prefer List with ListQuery in new code.
	// Children returns all beads whose ParentID matches the given ID,
	// in creation order. Pass IncludeClosed to include closed children.
	//
	// The match is a string comparison against THIS store's rows, and
	// parentID's own row is never read. A parent that lives in another store
	// is neither an error nor an empty answer: its children here still come
	// back, because ParentID is a weak city-scoped reference (see Bead.ParentID)
	// and the alternative — resolving the parent first — would make every
	// cross-store molecule's step list depend on a lookup the store cannot do.
	// The corollary is that a caller wanting EVERY child of a city-scoped
	// parent must ask every store, which is the residency resolver's job, not
	// this method's.
	Children(parentID string, opts ...QueryOpt) ([]Bead, error)

	// Legacy helper; prefer List with ListQuery in new code.
	// ListByLabel returns beads matching an exact label string.
	// Limit controls max results (0 = unlimited). Results are ordered
	// newest first where supported; in-process stores return creation order.
	// Pass IncludeClosed to include closed beads.
	ListByLabel(label string, limit int, opts ...QueryOpt) ([]Bead, error)

	// Legacy helper; prefer List with ListQuery in new code.
	// ListByAssignee returns beads assigned to the given agent with the
	// specified status. Limit controls max results (0 = unlimited).
	ListByAssignee(assignee, status string, limit int) ([]Bead, error)

	// Legacy helper; prefer List with ListQuery in new code.
	// ListByMetadata returns beads whose metadata contains all key-value pairs
	// in filters. Limit controls max results (0 = unlimited). Pass
	// IncludeClosed to include closed beads.
	ListByMetadata(filters map[string]string, limit int, opts ...QueryOpt) ([]Bead, error)

	// SetMetadata sets a key-value metadata pair on a bead. Returns
	// ErrNotFound if the bead does not exist.
	SetMetadata(id, key, value string) error

	// SetMetadataBatch sets multiple key-value metadata pairs on a bead.
	// In-memory stores (MemStore, FileStore) apply all writes atomically.
	// External stores (BdStore, exec) apply writes sequentially; partial
	// application is possible on mid-batch failure. Callers should design
	// batch contents to be idempotent and tolerate partial writes.
	// Returns ErrNotFound if the bead does not exist.
	SetMetadataBatch(id string, kvs map[string]string) error

	// SetLocalString sets a clone-local string value for a bead, keyed by an
	// arbitrary string key. Unlike SetMetadata, values written here are never
	// synced through Dolt/git and are never visible in Bead.Metadata — they
	// live only in this store's local clone (in-memory, or a local sidecar
	// file for on-disk stores). Setting value to "" clears the key.
	//
	// A key is single-home: durable or clone-local, never both. A local write
	// touches nothing durable — not the bead row, its Revision, or its
	// UpdatedAt (that field is Dolt-synced, so a clone-local write must not
	// appear as a durable change to other clones) — so a revision fence cannot
	// see it. Likewise a durable write of the same key (SetMetadata, or a
	// clear) leaves the local value as it was, and the two are not merged.
	//
	// The sidecar is a per-process cache: it reads its file on first use and
	// never re-reads it, and every save rewrites the whole file. Two
	// processes, or two Store instances, over one file diverge for their
	// lifetime and the later save drops the other's keys (see "H2" in
	// proxied_store.go, which patches it for one process only).
	//
	// That makes few keys suitable. Move a key here only if a durable write or
	// Dolt commit removed on a named hot path was measured (a key written
	// only inside a batch that is committed anyway saves nothing); nothing
	// durable reads, writes, clears or fences on it; its writers and readers
	// share one process; every reader goes through GetLocalString; and it is
	// not cleared in the same patch that records an action.
	//
	// Implementations that already hold the bead set in process (MemStore,
	// FileStore) return ErrNotFound for an unknown id, matching SetMetadata.
	// Implementations backed by an external process (BdStore, NativeDoltStore)
	// do not perform that check here: doing so would require exactly the
	// synchronous round-trip this method exists to avoid for high-churn
	// writes. Callers must not rely on this method to validate bead
	// existence; validate via Get first if that matters.
	SetLocalString(id, key, value string) error

	// GetLocalString returns the clone-local string value previously set by
	// SetLocalString for the given bead and key, scoped to this store's
	// local clone. Returns "" with a nil error if the key was never set, was
	// cleared, or was set by a different clone — not ErrNotFound — mirroring
	// the empty-string-means-absent convention SetLocalString uses for
	// clearing. It reads only the local value: it never falls back to a
	// durable Metadata entry of the same key, and it does not see a value
	// another process or Store instance wrote to the same sidecar file after
	// this store first loaded it (see SetLocalString). As with SetLocalString,
	// only in-process implementations additionally return ErrNotFound for an
	// unknown bead id; external-store implementations return "", nil instead.
	// Callers must not rely on this method to validate bead existence.
	GetLocalString(id, key string) (string, error)

	// Tx executes fn inside a single logical transaction identified by
	// commitMsg. Implementations without native transaction support may execute
	// writes sequentially or stage them until fn returns; outside observers
	// should not depend on seeing partial writes before Tx returns. fn must not
	// retain the Tx after it returns.
	Tx(commitMsg string, fn func(tx Tx) error) error

	// Delete permanently removes a bead from the store. The bead should be
	// closed first. Returns ErrNotFound if the bead does not exist.
	Delete(id string) error

	// Ping verifies that the store is operational. Returns nil on success,
	// or an error describing why the store is unavailable.
	Ping() error

	// DepAdd records a dependency: issueID depends on (is blocked by)
	// dependsOnID. The depType describes the relationship ("blocks",
	// "tracks", "relates-to", etc.).
	DepAdd(issueID, dependsOnID, depType string) error

	// DepRemove removes a dependency between two beads.
	DepRemove(issueID, dependsOnID string) error

	// DepList returns dependencies for a bead. Direction controls the
	// query: "down" returns what this bead depends on (default),
	// "up" returns what depends on this bead.
	DepList(id, direction string) ([]Dep, error)
}

// ContextReadyReader is an optional Ready capability for deadline-sensitive
// callers. Implementations must stop all work started by ReadyContext before
// returning after ctx cancellation; callers may treat ErrCacheUnavailable as a
// partial read and ErrReadyContextUnsupported as a capability veto.
type ContextReadyReader interface {
	ReadyContext(ctx context.Context, query ...ReadyQuery) ([]Bead, error)
}

// StorageClass selects the physical bead storage tier for adapters that
// support table-specific creates. It is adapter plumbing, not a domain-level
// behavior knob; normal callers should use Store.Create and let the policy
// wrapper classify semantic beads from config.
type StorageClass string

const (
	// StorageDefault lets the concrete store use its normal create behavior.
	StorageDefault StorageClass = ""
	// StorageHistory stores a bead in the normal history-tracked issues table.
	StorageHistory StorageClass = "history"
	// StorageNoHistory stores a bead in durable no-history storage.
	StorageNoHistory StorageClass = "no_history"
	// StorageEphemeral stores a bead in ephemeral wisp storage.
	StorageEphemeral StorageClass = "ephemeral"
)

// StorageCreateStore is an optional adapter capability for create calls whose
// physical storage tier has already been selected by policy middleware.
type StorageCreateStore interface {
	CreateWithStorage(b Bead, storage StorageClass) (Bead, error)
}

// StorageGraphApplyStore is an optional adapter capability for graph creates
// whose physical storage tier has already been selected by policy middleware.
type StorageGraphApplyStore interface {
	ApplyGraphPlanWithStorage(ctx context.Context, plan *GraphApplyPlan, storage StorageClass) (*GraphApplyResult, error)
}

// ParentProjectionWaiter is an optional capability for stores whose
// parent-child listing path may lag a successful parent update. Callers that
// need strict read-after-write semantics for parent projections can type-assert
// this interface after a successful Update.
type ParentProjectionWaiter interface {
	// WaitForParentProjection blocks until the store's parent-child listing
	// view reflects a reparent from oldParentID to newParentID for id, or
	// returns an error if the projection does not converge. The error wraps
	// ErrParentProjectionSuperseded when another writer moved id to a
	// different parent, and ErrNotFound when id was deleted. When the wait
	// stops because ctx ended, the error's chain holds ctx.Err() and no other
	// context error, so errors.Is reports why the wait stopped even if a
	// backend read failed earlier with its own timeout.
	WaitForParentProjection(ctx context.Context, id, oldParentID, newParentID string) error
}
