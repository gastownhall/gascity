package beads

import (
	"context"
	"fmt"
	"log"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// MemStore is an in-memory Store implementation backed by a slice. It is
// exported for use as a test double in cross-package tests. It is safe for
// concurrent use.
type MemStore struct {
	condWritesStamp

	mu    sync.Mutex
	beads []Bead
	deps  []Dep
	seq   int

	// lastCreatedAt is the newest creation stamp this store has issued or
	// loaded; nextCreatedAtLocked stamps every create strictly after it.
	lastCreatedAt time.Time
	// farAheadCreatedAt is the newest stamp seen more than maxCreatedAtLead
	// ahead of the clock (a record from the future), which lastCreatedAt
	// does not follow.
	farAheadCreatedAt time.Time
	// now is the wall clock creation stamps read; nil reads memStoreWallClock.
	// Tests freeze it to model a clock too coarse to tell creates apart.
	now func() time.Time
	// warnf reports a creation stamp too far ahead of the clock; nil is
	// log.Printf. warnedCreatedAtLead keeps it to once per store.
	warnf               func(format string, args ...any)
	warnedCreatedAtLead bool

	// storageOnly marks a MemStore serving as another store's storage (the
	// native store's test double): it reports no session writes, which the
	// store above it reports, so each write is reported once.
	storageOnly bool

	// DisableConditionalWrites makes the ConditionalWriter methods return
	// ErrConditionalWriteUnsupported while leaving every other interface intact,
	// so tests can drive the auto-degrade / require-fail-closed resolver cells
	// against a store that reports incapable at runtime (no interface-stripping
	// wrapper — see the class_store optional-capability lesson).
	DisableConditionalWrites bool

	// IDPrefix replaces the "gc" prefix this store mints ids under. Two real
	// bead databases mint under different prefixes, which is how an operator
	// tells which store a bead came from; a test that stands two MemStores up
	// as different coordination-class bindings needs the same distinction.
	// Empty keeps the default, so every existing caller mints "gc-<n>".
	IDPrefix string

	// HonorExplicitIDs keeps a caller-supplied bead ID on Create instead of
	// clobbering it with the sequence id, matching SQLiteStore.Create (an
	// explicit id is honored verbatim) and bd's `--id`. It is the companion of
	// IDPrefix: IDPrefix decides what this store MINTS, HonorExplicitIDs
	// decides whether it also ACCEPTS. Without it no MemStore can model a
	// store that round-trips a pinned id — production wisps carry pinned
	// <prefix>-wisp-<suffix> ids, so a double that clobbers them cannot
	// express the wisp tier at all.
	//
	// Off by default, so every existing caller keeps minting over the id it
	// passed. A duplicate id is a hard error rather than a silent fallback to
	// the sequence id: SQLiteStore rejects it, and a double that quietly
	// renamed the bead would hide exactly the id collision the caller asked
	// about. A pinned "<prefix>-<n>" also consumes that suffix so a later mint
	// cannot re-issue it — the second half of SQLiteStore's contract, pinned
	// against SQLiteStore itself by
	// TestMemStoreHonorExplicitIDsMatchesSQLiteStore.
	HonorExplicitIDs bool

	// mintPrefixFor, when set, picks the prefix a store-minted id takes for
	// each bead ("" falls back to IDPrefix). One physical store then mints the
	// way a split city's stores do together: infrastructure beads under the
	// class binding's prefix, work beads under the work prefix. Guarded by mu;
	// set it with SetMintPrefixFunc.
	mintPrefixFor func(Bead) string

	// localStrings holds clone-local key-value data set via SetLocalString,
	// keyed by bead ID then key. Deliberately excluded from
	// restoreFrom/snapshot so FileStore's disk persistence never touches it.
	localStrings map[string]map[string]string
}

var _ ConditionalAssignmentReleaser = (*MemStore)(nil)

// MemStore projects readiness for a cache over it; losing the method reopens the
// missing-blocker and blocked-outcome gaps the ready-parity conformance closes.
var _ readyProjectionEnrichmentStore = (*MemStore)(nil)

// NewMemStore returns a new empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{}
}

// NewMemStoreFrom returns a MemStore seeded with existing beads, deps, and
// sequence counter. Used by FileStore to restore state from disk.
func NewMemStoreFrom(seq int, existing []Bead, deps []Dep) *MemStore {
	b := make([]Bead, len(existing))
	copy(b, existing)
	d := make([]Dep, len(deps))
	copy(d, deps)
	m := &MemStore{seq: seq, beads: b, deps: d}
	m.seedCreatedAtLocked(b)
	return m
}

// restoreFrom replaces the in-memory state with the given snapshot.
// Used by FileStore to roll back mutations when a disk flush fails.
func (m *MemStore) restoreFrom(seq int, beads []Bead, deps []Dep) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq = seq
	m.beads = beads
	m.deps = deps
	m.seedCreatedAtLocked(beads)
}

// snapshot returns the current sequence counter, a deep copy of all beads, and
// a copy of all deps. Used by FileStore for serialization. Caller must hold m.mu.
func (m *MemStore) snapshot() (int, []Bead, []Dep) {
	b := make([]Bead, len(m.beads))
	for i, bead := range m.beads {
		b[i] = cloneBead(bead)
	}
	d := make([]Dep, len(m.deps))
	copy(d, m.deps)
	return m.seq, b, d
}

// cloneBead returns a deep copy of a bead, cloning reference fields
// (Metadata, Labels, Needs) to prevent shared-state races between callers
// and the store.
//
// The copy does not vouch for its edges (Bead.DependenciesComplete). That mark
// describes the one read that returned the row, and a copy a store keeps or
// serves from its own state is not that read: a store that keeps a row's edges
// beside it (a CachingStore, MemStore) moves them without touching the row's
// Dependencies.
func cloneBead(b Bead) Bead {
	b.DependenciesComplete = false
	b.Priority = cloneIntPtr(b.Priority)
	b.DeferUntil = cloneTimePtr(b.DeferUntil)
	b.IsBlocked = cloneBoolPtr(b.IsBlocked)
	b.Metadata = maps.Clone(b.Metadata)
	b.Labels = slices.Clone(b.Labels)
	b.Needs = slices.Clone(b.Needs)
	b.Dependencies = slices.Clone(b.Dependencies)
	return b
}

// Create persists a new bead in memory with a sequential ID, or with the
// caller's own ID when HonorExplicitIDs is set and the ID is free.
func (m *MemStore) Create(b Bead) (Bead, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.storageOnly {
		noteSessionCreate(b)
	}

	explicit := strings.TrimSpace(b.ID)
	if m.HonorExplicitIDs && explicit != "" {
		if m.beadExistsLocked(explicit) {
			return Bead{}, fmt.Errorf("creating bead %q: duplicate id", explicit)
		}
		// Honoring a pinned "<prefix>-<n>" consumes that suffix, exactly as
		// SQLiteStore.normalizeCreate's ensureSequenceAtLeast does: without it
		// the very next store-minted id re-issues the pinned one.
		prefix := m.IDPrefix
		if prefix == "" {
			prefix = "gc"
		}
		// A suffix past math.MaxInt is out of mintIDLocked's reach, so skip it
		// instead of letting int(n) wrap seq negative on a 32-bit int (CodeQL
		// go/incorrect-integer-conversion).
		if n, ok := parseSQLiteAutoIDSuffix(prefix, explicit); ok && n > 0 && n <= math.MaxInt && n > int64(m.seq) {
			m.seq = int(n)
		}
		b.ID = explicit
	} else {
		b.ID = m.mintIDLocked(m.mintPrefixLocked(b))
	}
	// Set directly rather than through setBeadStatus: create is not a status
	// transition over an existing bead, so a caller-supplied
	// IndefinitelyDeferred must survive into the store instead of being cleared.
	b.Status = "open"
	if b.Type == "" {
		b.Type = "task"
	}
	b.CreatedAt = m.nextCreatedAtLocked()
	b.UpdatedAt = b.CreatedAt
	b.Revision = 1   // first version; every subsequent mutation bumps it
	b.ClaimFence = 0 // no ownership history yet; the first claim bumps it to 1

	stored := cloneBead(b)
	m.beads = append(m.beads, stored)
	for _, need := range stored.Needs {
		depType := "blocks"
		dependsOnID := need
		if strings.Contains(need, ":") {
			parts := strings.SplitN(need, ":", 2)
			if parts[0] != "" && parts[1] != "" {
				depType = parts[0]
				dependsOnID = parts[1]
			}
		}
		m.deps = append(m.deps, Dep{
			IssueID:     stored.ID,
			DependsOnID: dependsOnID,
			Type:        depType,
		})
	}
	return cloneBead(stored), nil
}

// SetMintPrefixFunc installs fn as the per-bead mint prefix: a store-minted id
// takes the prefix fn returns for the bead being created, and IDPrefix when fn
// returns "" (or fn is nil, which removes the hook). Pinned ids are untouched.
// It takes the store's lock, so it is safe on a store other goroutines are
// already using; the split-strict test gate installs it that way to mint
// infrastructure beads under the class binding's prefix.
func (m *MemStore) SetMintPrefixFunc(fn func(Bead) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mintPrefixFor = fn
}

// mintPrefixLocked returns the prefix the mint hook picks for b, or "" for the
// store's own. The caller must hold m.mu.
func (m *MemStore) mintPrefixLocked(b Bead) string {
	if m.mintPrefixFor == nil {
		return ""
	}
	return m.mintPrefixFor(b)
}

// mintIDLocked returns a store-generated ID under prefix ("" for IDPrefix)
// that is free in this store, advancing past any suffix already taken.
// SQLiteStore's mintUniqueIDTx does the same re-check on every auto-minted id,
// because a sequence that lags the rows
// actually present — a store seeded by NewMemStoreFrom, or one that honored a
// pinned id — would otherwise re-issue an id that is already there, and MemStore
// is slice-backed, so a duplicate aliases rather than conflicts. The caller must
// hold m.mu.
func (m *MemStore) mintIDLocked(prefix string) string {
	if prefix == "" {
		prefix = m.IDPrefix
	}
	if prefix == "" {
		prefix = "gc"
	}
	for {
		m.seq++
		candidate := fmt.Sprintf("%s-%d", prefix, m.seq)
		if !m.beadExistsLocked(candidate) {
			return candidate
		}
	}
}

// indexOfLocked returns the slice index of the bead with the given ID, or -1 if
// no bead matches. The caller must hold m.mu.
func (m *MemStore) indexOfLocked(id string) int {
	for i := range m.beads {
		if m.beads[i].ID == id {
			return i
		}
	}
	return -1
}

// isOwnershipTransition reports whether an update changes a bead's ownership
// context — an assignee change, or a reopen (closed→open, after which a fresh
// claim starts a new ownership generation). It mirrors beads'
// issueops.IsOwnershipTransition so the ClaimFence bump discipline matches the
// bd-backed store. Deliberate exclusions: a close is not a transition (guarded
// verbs reject closed rows anyway, and bumping on close would invalidate a
// legitimate ownership snapshot for no gain); an in_progress→open change that
// keeps the assignee is not one either — the row stays claimable only by the
// same owner, and the eventual release bumps at the real boundary.
func isOwnershipTransition(oldStatus, oldAssignee string, opts UpdateOpts) bool {
	if opts.Assignee != nil && *opts.Assignee != oldAssignee {
		return true
	}
	// A reopen is closed→a real non-closed status. An empty status string is not
	// a status write beads recognizes (its IsOwnershipTransition short-circuits
	// on statusStr == ""), so exclude it here too to keep the predicates literally
	// aligned.
	if opts.Status != nil && *opts.Status != "" && oldStatus == "closed" && *opts.Status != "closed" {
		return true
	}
	return false
}

// applyUpdateLocked applies the non-nil fields of opts to the bead at index i,
// stamps UpdatedAt, bumps the revision, and — when the update is an ownership
// transition (assignee change or reopen) — bumps the ownership fence. The
// caller must hold m.mu. It is shared by Update and UpdateIfMatch so both bump
// identically.
func (m *MemStore) applyUpdateLocked(i int, opts UpdateOpts) {
	m.noteSession(m.beads[i], opts.Metadata)
	oldStatus, oldAssignee := m.beads[i].Status, m.beads[i].Assignee
	if opts.Title != nil {
		m.beads[i].Title = *opts.Title
	}
	if opts.Status != nil {
		setBeadStatus(&m.beads[i], *opts.Status)
	}
	if oldStatus == "closed" && m.beads[i].Status != "closed" {
		forgetCloseReason(&m.beads[i])
	}
	if opts.Description != nil {
		m.beads[i].Description = *opts.Description
	}
	if opts.Priority != nil {
		m.beads[i].Priority = cloneIntPtr(opts.Priority)
	}
	if opts.ParentID != nil {
		m.beads[i].ParentID = *opts.ParentID
	}
	if opts.Assignee != nil {
		m.beads[i].Assignee = *opts.Assignee
	}
	if opts.Type != nil {
		m.beads[i].Type = *opts.Type
	}
	if len(opts.Metadata) > 0 {
		if m.beads[i].Metadata == nil {
			m.beads[i].Metadata = make(map[string]string, len(opts.Metadata))
		}
		for k, v := range opts.Metadata {
			m.beads[i].Metadata[k] = v
		}
	}
	unsetMetadataKeys(m.beads[i].Metadata, opts.UnsetMetadata)
	if len(opts.Labels) > 0 {
		m.beads[i].Labels = append(m.beads[i].Labels, opts.Labels...)
	}
	if len(opts.RemoveLabels) > 0 {
		remove := make(map[string]bool, len(opts.RemoveLabels))
		for _, rl := range opts.RemoveLabels {
			remove[rl] = true
		}
		filtered := m.beads[i].Labels[:0]
		for _, l := range m.beads[i].Labels {
			if !remove[l] {
				filtered = append(filtered, l)
			}
		}
		m.beads[i].Labels = filtered
	}
	if oldStatus != "closed" && m.beads[i].Status == "closed" {
		recordCloseReason(&m.beads[i])
	}
	m.beads[i].UpdatedAt = m.updatedAtLocked(i)
	m.beads[i].Revision++
	if isOwnershipTransition(oldStatus, oldAssignee, opts) {
		m.beads[i].ClaimFence++
	}
}

// Update modifies fields of an existing bead. Only non-nil fields in opts
// are applied. Returns a wrapped ErrNotFound if the ID does not exist.
func (m *MemStore) Update(id string, opts UpdateOpts) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfLocked(id)
	if i < 0 {
		return fmt.Errorf("updating bead %q: %w", id, ErrNotFound)
	}
	m.applyUpdateLocked(i, opts)
	return nil
}

// ReleaseIfCurrent clears an in-progress assignment only when the bead still
// has the expected assignee.
func (m *MemStore) ReleaseIfCurrent(id, expectedAssignee string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.beads {
		if m.beads[i].ID != id {
			continue
		}
		if m.beads[i].Status != "in_progress" || m.beads[i].Assignee != expectedAssignee {
			return false, nil
		}
		setBeadStatus(&m.beads[i], "open")
		m.beads[i].Assignee = ""
		m.beads[i].UpdatedAt = m.updatedAtLocked(i)
		m.beads[i].Revision++
		m.beads[i].ClaimFence++ // clearing an owner is an ownership transition
		return true, nil
	}
	return false, nil
}

// Close sets a bead's status to "closed". Returns a wrapped ErrNotFound if
// the ID does not exist. Closing an already-closed bead is a no-op.
func (m *MemStore) Close(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.beads {
		if m.beads[i].ID == id {
			if m.beads[i].Status == "closed" {
				return nil
			}
			setBeadStatus(&m.beads[i], "closed")
			recordCloseReason(&m.beads[i])
			m.beads[i].UpdatedAt = m.updatedAtLocked(i)
			m.beads[i].Revision++
			return nil
		}
	}
	return fmt.Errorf("closing bead %q: %w", id, ErrNotFound)
}

// Reopen sets a bead's status to "open". Returns a wrapped ErrNotFound if the
// ID does not exist.
func (m *MemStore) Reopen(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.beads {
		if m.beads[i].ID == id {
			if m.beads[i].Status == "open" && !m.beads[i].IndefinitelyDeferred {
				return nil
			}
			wasClosed := m.beads[i].Status == "closed"
			setBeadStatus(&m.beads[i], "open")
			dropCloseReasonMetadata(&m.beads[i])
			m.beads[i].UpdatedAt = m.updatedAtLocked(i)
			m.beads[i].Revision++
			if wasClosed {
				forgetCloseReason(&m.beads[i])
				// closed→open starts a new ownership generation; an
				// in_progress→open reopen keeps the same owner and is not a
				// transition.
				m.beads[i].ClaimFence++
			}
			return nil
		}
	}
	return fmt.Errorf("reopening bead %q: %w", id, ErrNotFound)
}

// CloseAll closes multiple beads in a single batch and sets metadata on each.
func (m *MemStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	closed := 0
	for i := range m.beads {
		if !idSet[m.beads[i].ID] || m.beads[i].Status == "closed" {
			continue
		}
		m.noteSession(m.beads[i], metadata)
		setBeadStatus(&m.beads[i], "closed")
		m.beads[i].UpdatedAt = m.updatedAtLocked(i)
		m.beads[i].Revision++
		if m.beads[i].Metadata == nil {
			m.beads[i].Metadata = make(map[string]string, len(metadata))
		}
		for k, v := range metadata {
			m.beads[i].Metadata[k] = v
		}
		recordCloseReason(&m.beads[i])
		closed++
	}
	return closed, nil
}

// List returns beads matching the query.
func (m *MemStore) List(query ListQuery) ([]Bead, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !query.HasFilter() && !query.AllowScan {
		return nil, fmt.Errorf("listing beads: %w", ErrQueryRequiresScan)
	}
	var result []Bead
	for _, b := range m.beads {
		if !query.Matches(b) {
			continue
		}
		result = append(result, cloneBead(b))
	}
	sortBeadsForQuery(result, query.Sort)
	if query.Limit > 0 && len(result) > query.Limit {
		result = result[:query.Limit]
	}
	return result, nil
}

// ListOpen returns non-closed beads in creation order by default.
func (m *MemStore) ListOpen(status ...string) ([]Bead, error) {
	query := ListQuery{AllowScan: true}
	if len(status) > 0 {
		query.Status = status[0]
	}
	return m.List(query)
}

// Ready returns all open beads with no open blocking dependencies, in
// canonical (priority, created_at, id) order.
func (m *MemStore) Ready(query ...ReadyQuery) ([]Bead, error) {
	q := readyQueryFromArgs(query)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readyLocked(context.Background(), q)
}

// ReadyContext implements ContextReadyReader for the in-memory store. Lock
// acquisition and the projection scan both observe ctx, so a status request
// never abandons a goroutine behind a concurrent in-memory writer.
func (m *MemStore) ReadyContext(ctx context.Context, query ...ReadyQuery) ([]Bead, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !m.mu.TryLock() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for !m.mu.TryLock() {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-ticker.C:
			}
		}
	}
	defer m.mu.Unlock()
	return m.readyLocked(ctx, readyQueryFromArgs(query))
}

// readyLocked lists the ready candidates in canonical (priority, created_at,
// id) order and applies Limit to that ordered set, so a bounded read cuts the
// same prefix as the SQL-backed ready readers and a cache built over this store.
func (m *MemStore) readyLocked(ctx context.Context, q ReadyQuery) ([]Bead, error) {
	statusByID, workOutcomeByID, err := m.readyBlockerIndexLocked(ctx)
	if err != nil {
		return nil, err
	}

	var result []Bead
	now := time.Now().UTC()
	for _, b := range m.beads {
		if err := readyContextErr(ctx); err != nil {
			return nil, err
		}
		if !IsReadyCandidateForTier(b, now, q.TierMode) {
			continue
		}
		if q.Assignee != "" && b.Assignee != q.Assignee {
			continue
		}
		blocked, err := m.readyBlockedLocked(ctx, b.ID, statusByID, workOutcomeByID)
		if err != nil {
			return nil, err
		}
		if !blocked {
			result = append(result, b)
		}
	}
	if err := sortBeadsReadyOrderContext(ctx, result); err != nil {
		return nil, err
	}
	if q.Limit > 0 && len(result) > q.Limit {
		result = result[:q.Limit]
	}
	for i := range result {
		result[i] = cloneBead(result[i])
	}
	return result, nil
}

// enrichReadyProjectionForCache stamps IsBlocked on every non-closed item with
// the verdict readyLocked reaches for it, so a CachingStore over this store
// answers readiness as Ready does, including for a blocker the cache does not
// hold (missing or foreign) and a closed blocker with gc.work_outcome=blocked.
// An id the store no longer holds keeps its current value, matching the SQLite,
// bd and native projections.
func (m *MemStore) enrichReadyProjectionForCache(items []Bead) ([]Bead, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	statusByID, workOutcomeByID, err := m.readyBlockerIndexLocked(context.Background())
	if err != nil {
		return items, err
	}
	enriched := make([]Bead, len(items))
	copy(enriched, items)
	for i := range enriched {
		if enriched[i].Status == "closed" {
			continue
		}
		if _, held := statusByID[enriched[i].ID]; !held {
			continue
		}
		blocked, err := m.readyBlockedLocked(context.Background(), enriched[i].ID, statusByID, workOutcomeByID)
		if err != nil {
			return items, err
		}
		enriched[i].IsBlocked = cloneBoolPtr(&blocked)
	}
	return enriched, nil
}

// readyBlockerIndexLocked maps every held bead to the status and readiness
// work outcome a dependent judges it by.
func (m *MemStore) readyBlockerIndexLocked(ctx context.Context) (statusByID, workOutcomeByID map[string]string, err error) {
	statusByID = make(map[string]string, len(m.beads))
	workOutcomeByID = make(map[string]string, len(m.beads))
	for _, bead := range m.beads {
		if err := readyContextErr(ctx); err != nil {
			return nil, nil, err
		}
		statusByID[bead.ID] = bead.Status
		workOutcomeByID[bead.ID] = ReadinessWorkOutcome(bead.Metadata)
	}
	return statusByID, workOutcomeByID, nil
}

// readyBlockedLocked reports whether any blocking edge of issueID points at a
// bead that is not a satisfied dependency. A target the store does not hold has
// no status, so it blocks.
func (m *MemStore) readyBlockedLocked(ctx context.Context, issueID string, statusByID, workOutcomeByID map[string]string) (bool, error) {
	for _, dep := range m.deps {
		if err := readyContextErr(ctx); err != nil {
			return false, err
		}
		if dep.IssueID != issueID {
			continue
		}
		switch dep.Type {
		case "blocks", "waits-for", "conditional-blocks":
		default:
			continue
		}
		if !DependencySatisfied(statusByID[dep.DependsOnID], workOutcomeByID[dep.DependsOnID]) {
			return true, nil
		}
	}
	return false, nil
}

// readyContextErr reports ctx's error only for a cancellable context, so the
// scans stay free of per-iteration work for a plain Background read.
func readyContextErr(ctx context.Context) error {
	if ctx == nil || ctx.Done() == nil {
		return nil
	}
	return ctx.Err()
}

// Get retrieves a bead by ID. Returns a wrapped ErrNotFound if the ID does
// not exist.
func (m *MemStore) Get(id string) (Bead, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, b := range m.beads {
		if b.ID == id {
			return cloneBead(b), nil
		}
	}
	return Bead{}, fmt.Errorf("getting bead %q: %w", id, ErrNotFound)
}

// Children returns all non-closed beads whose ParentID matches the given ID,
// in creation order by default.
func (m *MemStore) Children(parentID string, opts ...QueryOpt) ([]Bead, error) {
	return m.List(ListQuery{
		ParentID:      parentID,
		IncludeClosed: HasOpt(opts, IncludeClosed),
		Sort:          SortCreatedAsc,
		TierMode:      TierModeFromOpts(opts),
	})
}

// ListByLabel returns non-closed beads matching an exact label string by
// default. Results are returned in reverse creation order (newest first).
// Limit controls max results (0 = unlimited).
func (m *MemStore) ListByLabel(label string, limit int, opts ...QueryOpt) ([]Bead, error) {
	return m.List(ListQuery{
		Label:         label,
		Limit:         limit,
		IncludeClosed: HasOpt(opts, IncludeClosed),
		Sort:          SortCreatedDesc,
		TierMode:      TierModeFromOpts(opts),
	})
}

// ListByAssignee returns beads assigned to the given agent with the specified
// status. Limit controls max results (0 = unlimited).
func (m *MemStore) ListByAssignee(assignee, status string, limit int) ([]Bead, error) {
	return m.List(ListQuery{
		Assignee: assignee,
		Status:   status,
		Limit:    limit,
		Sort:     SortCreatedDesc,
	})
}

// ListByMetadata returns non-closed beads whose metadata contains all
// key-value pairs in filters by default. Limit controls max results
// (0 = unlimited).
func (m *MemStore) ListByMetadata(filters map[string]string, limit int, opts ...QueryOpt) ([]Bead, error) {
	return m.List(ListQuery{
		Metadata:      filters,
		Limit:         limit,
		IncludeClosed: HasOpt(opts, IncludeClosed),
		Sort:          SortCreatedDesc,
		TierMode:      TierModeFromOpts(opts),
	})
}

// SetMetadata sets a key-value metadata pair on a bead. Returns a wrapped
// ErrNotFound if the bead does not exist.
func (m *MemStore) SetMetadata(id, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, b := range m.beads {
		if b.ID == id {
			m.noteSession(b, map[string]string{key: value})
			if b.Metadata == nil {
				m.beads[i].Metadata = make(map[string]string)
			}
			m.beads[i].Metadata[key] = value
			m.beads[i].UpdatedAt = m.updatedAtLocked(i)
			m.beads[i].Revision++
			return nil
		}
	}
	return fmt.Errorf("setting metadata on %q: %w", id, ErrNotFound)
}

// SetMetadataBatch atomically sets multiple key-value metadata pairs on a bead.
func (m *MemStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if len(kvs) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, b := range m.beads {
		if b.ID == id {
			m.noteSession(b, kvs)
			if b.Metadata == nil {
				m.beads[i].Metadata = make(map[string]string)
			}
			for k, v := range kvs {
				m.beads[i].Metadata[k] = v
			}
			m.beads[i].UpdatedAt = m.updatedAtLocked(i)
			m.beads[i].Revision++
			return nil
		}
	}
	return fmt.Errorf("setting metadata batch on %q: %w", id, ErrNotFound)
}

// beadExistsLocked reports whether id is present. Caller must hold m.mu.
func (m *MemStore) beadExistsLocked(id string) bool {
	for _, b := range m.beads {
		if b.ID == id {
			return true
		}
	}
	return false
}

// SetLocalString sets a clone-local string value for a bead. See
// Store.SetLocalString. Never touches Bead.Metadata or UpdatedAt.
func (m *MemStore) SetLocalString(id, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.beadExistsLocked(id) {
		return fmt.Errorf("setting local string on %q: %w", id, ErrNotFound)
	}
	if value == "" {
		delete(m.localStrings[id], key)
		return nil
	}
	if m.localStrings == nil {
		m.localStrings = make(map[string]map[string]string)
	}
	if m.localStrings[id] == nil {
		m.localStrings[id] = make(map[string]string)
	}
	m.localStrings[id][key] = value
	return nil
}

// GetLocalString returns the clone-local string value for a bead. See
// Store.GetLocalString.
func (m *MemStore) GetLocalString(id, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.beadExistsLocked(id) {
		return "", fmt.Errorf("getting local string on %q: %w", id, ErrNotFound)
	}
	return m.localStrings[id][key], nil
}

// Tx executes fn sequentially against the MemStore.
func (m *MemStore) Tx(_ string, fn func(Tx) error) error {
	return runSequentialTx(m, fn)
}

// Delete removes a bead from the in-memory store.
func (m *MemStore) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, b := range m.beads {
		if b.ID == id {
			m.beads = append(m.beads[:i], m.beads[i+1:]...)
			delete(m.localStrings, id)
			return nil
		}
	}
	return fmt.Errorf("deleting bead %q: %w", id, ErrNotFound)
}

// Ping always succeeds for MemStore (in-memory, always available).
func (m *MemStore) Ping() error {
	return nil
}

// DepAdd records a dependency: issueID depends on dependsOnID.
func (m *MemStore) DepAdd(issueID, dependsOnID, depType string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, d := range m.deps {
		if d.IssueID == issueID && d.DependsOnID == dependsOnID && d.Type == depType {
			return nil
		}
		if d.IssueID == issueID && d.DependsOnID == dependsOnID && d.Type != "parent-child" && depType != "parent-child" {
			m.deps[i].Type = depType
			return nil
		}
	}
	m.deps = append(m.deps, Dep{
		IssueID:     issueID,
		DependsOnID: dependsOnID,
		Type:        depType,
	})
	return nil
}

// DepRemove removes a dependency between two beads.
func (m *MemStore) DepRemove(issueID, dependsOnID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, d := range m.deps {
		if d.IssueID == issueID && d.DependsOnID == dependsOnID {
			m.deps = append(m.deps[:i], m.deps[i+1:]...)
			return nil
		}
	}
	return nil // removing nonexistent dep is a no-op
}

// DepList returns dependencies for a bead. Direction "down" (default)
// returns what this bead depends on; "up" returns what depends on this bead.
func (m *MemStore) DepList(id, direction string) ([]Dep, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []Dep
	for _, d := range m.deps {
		switch direction {
		case "up":
			if d.DependsOnID == id {
				result = append(result, d)
			}
		default: // "down" or empty
			if d.IssueID == id {
				result = append(result, d)
			}
		}
	}
	return result, nil
}

// DepMetadata reports that no edge of this store carries a payload.
//
// That is a fact about MemStore, not a stub: its only edge-writing paths are
// DepAdd and the Needs field, both of which carry the pair and the type alone,
// and it implements no GraphApply. So there is no way to put a payload in and
// nothing to lose by saying so.
//
// It is implemented rather than omitted because a reader that CANNOT be asked
// and one that answers "nothing here" mean different things to a caller that
// refuses on uncertainty — the infra-class migration is one. Anything that
// teaches MemStore to store an edge payload has to teach this to read it.
func (m *MemStore) DepMetadata(_, _ string) (string, bool, error) {
	return "", false, nil
}

// DepListBatch returns "down" dependencies for multiple beads from memory.
func (m *MemStore) DepListBatch(ids []string) (map[string][]Dep, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idSet := make(map[string]struct{}, len(ids))
	result := make(map[string][]Dep, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	for _, d := range m.deps {
		if _, ok := idSet[d.IssueID]; ok {
			result[d.IssueID] = append(result[d.IssueID], d)
		}
	}
	return result, nil
}

// noteSession reports a write to the session hooks unless m is another
// store's storage.
func (m *MemStore) noteSession(b Bead, kvs map[string]string) {
	if !m.storageOnly {
		noteSessionKeys(b, kvs)
	}
}

// maxCreatedAtLead bounds how far ahead of the clock a creation stamp may run
// to stay after the newest stamp.
const maxCreatedAtLead = time.Minute

// memStoreWallClock is the clock a MemStore without its own now reads.
var memStoreWallClock = time.Now

// clockLocked reads the store's wall clock, without a monotonic reading.
func (m *MemStore) clockLocked() time.Time {
	clock := memStoreWallClock
	if m.now != nil {
		clock = m.now
	}
	return clock().Round(0)
}

// nextCreatedAtLocked returns the creation stamp for a new bead: the wall
// clock, or one nanosecond past the newest stamp when the clock has not moved
// past it. Readers order beads by (CreatedAt, ID) and take that as creation
// order, but a wall clock ties for creates in one tick (macOS reads
// microseconds) and neither minted ids (gc-10 < gc-9) nor pinned ids sort by
// creation, so the stamps themselves must be strictly increasing.
//
// A stamp runs ahead of the clock by less than maxCreatedAtLead. Within a
// tick that is one nanosecond per create; a newest stamp further ahead is not
// a tie but a record from the future (a corrupt or foreign bead, or a clock
// that stepped back by more than the lead). Following it would push every
// later create into the future with it, where purge cutoffs, grace periods
// and ages read it wrong, so creates take the clock instead, sorting before
// that record, and the store warns once. The caller holds m.mu.
func (m *MemStore) nextCreatedAtLocked() time.Time {
	now := m.clockLocked()
	if m.lastCreatedAt.Sub(now) >= maxCreatedAtLead {
		m.noteFarAheadLocked(m.lastCreatedAt)
		m.lastCreatedAt = time.Time{}
	}
	stamp := now
	if !now.After(m.lastCreatedAt) {
		stamp = m.lastCreatedAt.Add(time.Nanosecond)
	}
	m.lastCreatedAt = stamp
	if lead := m.farAheadCreatedAt.Sub(now); lead >= maxCreatedAtLead && !m.warnedCreatedAtLead {
		m.warnedCreatedAtLead = true
		warnf := m.warnf
		if warnf == nil {
			warnf = log.Printf
		}
		warnf("beads: a bead's creation stamp %s is %s ahead of the clock (more than %s); new beads take the clock and sort before it",
			m.farAheadCreatedAt.Format(time.RFC3339Nano), lead, maxCreatedAtLead)
	}
	return stamp
}

// seedCreatedAtLocked raises lastCreatedAt to the newest of beads' stamps, so
// a store loaded from (or reloaded to) persisted beads stamps its next create
// after all of them, including ones another process wrote in the same tick.
// A stamp maxCreatedAtLead or more ahead of the clock is noted, not followed
// (see nextCreatedAtLocked). The caller holds m.mu, or owns m.
func (m *MemStore) seedCreatedAtLocked(beads []Bead) {
	now := m.clockLocked()
	for _, b := range beads {
		if b.CreatedAt.Sub(now) >= maxCreatedAtLead {
			m.noteFarAheadLocked(b.CreatedAt)
			continue
		}
		if b.CreatedAt.After(m.lastCreatedAt) {
			m.lastCreatedAt = b.CreatedAt
		}
	}
}

func (m *MemStore) noteFarAheadLocked(stamp time.Time) {
	if stamp.After(m.farAheadCreatedAt) {
		m.farAheadCreatedAt = stamp
	}
}

// updatedAtLocked returns the stamp for an update of the bead at index i: the
// wall clock, but never before the bead's own CreatedAt, which a same-tick
// burst can hold a few nanoseconds ahead of the clock. The caller holds m.mu.
func (m *MemStore) updatedAtLocked(i int) time.Time {
	now := m.clockLocked()
	if created := m.beads[i].CreatedAt; now.Before(created) {
		return created
	}
	return now
}
