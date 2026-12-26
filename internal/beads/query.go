package beads

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"
)

// ErrQueryRequiresScan reports that a query would require an explicit scan.
// Callers must opt into that behavior with ListQuery.AllowScan.
var ErrQueryRequiresScan = errors.New("bead query requires scan")

// SortOrder controls optional result ordering for List queries.
type SortOrder string

// List query sort orders.
const (
	// SortDefault leaves store-defined ordering unchanged.
	SortDefault     SortOrder = ""
	SortCreatedAsc  SortOrder = "created_asc"
	SortCreatedDesc SortOrder = "created_desc"
)

// TierMode selects which storage tier(s) a List query reads from.
// The zero value is TierIssues.
//
// TierIssues is the permanent logical tier and filters out Ephemeral rows when
// a store returns them to the caller. NoHistory rows remain visible to list
// filters in TierIssues because they are durable work without Dolt history.
// Raw bd ready defaults are narrower than the logical union surface. In bd
// 1.0.4, ready queries cannot expose no-history rows with the full ready
// filter semantics, so compatibility policy keeps claimable work history-backed
// in that mode. TierBoth is a logical union; implementations may satisfy it
// through a single backend query when the backing store exposes a supported
// union surface for the requested bead type.
type TierMode int

const (
	// TierIssues reads only the permanent (issues) tier. Default.
	TierIssues TierMode = iota
	// TierWisps reads only the wisp-backed tier, including ephemeral and
	// no-history rows.
	TierWisps
	// TierBoth unions the issues and wisps tiers, deduping by ID and
	// preserving the query's sort.
	TierBoth
)

// FederatedReadTier is the tier every leg of a CITY-WIDE FEDERATED read must be
// asked for explicitly, and it exists because the zero value cannot be trusted
// across a federation whose legs are wrapped differently.
//
// A city's work stores are wrapped in a bead-policy layer that rewrites a
// TierIssues read to TierBoth before it reaches the backend, so a work leg has
// always answered across both tiers no matter what the caller asked for. A
// relocated coordination-class store carries no such layer — the storage routes
// key the class map straight to the value the provider's engine opener returned
// — so it answers at exactly the tier in the query. A federation that leaves
// TierMode at its zero value therefore asks the work legs one question and the
// class leg a narrower one, and merges the two answers as if they were the same
// question. The class store's whole ephemeral tier drops out, silently: no leg
// errored, no flag was rejected, the rows are simply not there.
//
// That is not hypothetical. On a live split city `bd ready --include-ephemeral`
// against the relocated graph database returned 17 claimable beads, three of
// them wisps; the federated reader over the same store returned exactly the
// other 14, while still serving the work stores' own ephemeral rows. Ephemeral
// wisps are how orchestration steps run, so a molecule mid-execution reads as
// having no runnable frontier and is diagnosed as stalled when it is fine.
//
// Every federated reader therefore states this tier on every leg. It is TierBoth
// because that is the question the policy-wrapped legs have always answered, so
// stating it changes nothing for a city that relocates no class and makes the
// relocated leg answer the same question as its peers.
const FederatedReadTier = TierBoth

// TierModeFromOpts returns the tier mode implied by a slice of QueryOpts.
// WithBothTiers takes precedence over WithEphemeral.
func TierModeFromOpts(opts []QueryOpt) TierMode {
	switch {
	case HasOpt(opts, WithBothTiers):
		return TierBoth
	case HasOpt(opts, WithEphemeral):
		return TierWisps
	default:
		return TierIssues
	}
}

// ListQuery describes a filtered bead lookup.
//
// Queries are conjunctive: every populated field must match. A zero-value query
// is rejected unless AllowScan is true.
type ListQuery struct {
	Status   string
	Type     string
	Label    string
	Assignee string
	// Assignees matches beads assigned to any listed assignee.
	// It is mutually exclusive with Assignee; call Validate to enforce that contract.
	Assignees []string
	ParentID  string
	// ParentIDs matches beads whose parent_id is any of the listed ids — a
	// batched form of ParentID for graph/subtree walks. Backends that do not
	// recognize it should ignore it (returning a superset); callers that need
	// exact results must filter the returned beads by parent in memory.
	ParentIDs []string
	// IDs matches beads whose id is any of the listed ids — the IN-list form of
	// a batch of Gets. It exists so a lane that already knows WHICH beads it
	// needs pays one store round trip instead of one per bead: on a city whose
	// work ledger is remote, N sequential Gets is N x the round-trip latency and
	// is how the controller tick's route-repair leg came to cost minutes
	// (ga-l7jdg).
	//
	// Same backend contract as ParentIDs: a store that cannot push the IN-list
	// into its backend returns a superset, which ApplyListQuery/Matches then cut
	// exactly — so the RESULT is always exact and only the pushdown is
	// best-effort. It counts as a filter, so an IDs query needs no AllowScan.
	IDs           []string
	Metadata      map[string]string
	CreatedBefore time.Time
	// ExcludeTypes drops beads of these types. ExcludeUnassignedLabels drops
	// beads that carry one of these labels and have no assignee; an assigned
	// bead is kept. Both narrow what Matches accepts, so every store applies
	// them, pushing them to its backend where it can. They are not filters:
	// HasFilter and AllowScan ignore them.
	ExcludeTypes            []string
	ExcludeUnassignedLabels []string
	// UpdatedBefore matches beads whose UpdatedAt is before this timestamp.
	// Legacy beads with zero UpdatedAt fall back to CreatedAt. Purge callers
	// using CachingStore must also set Live: true to avoid stale cached timestamps.
	UpdatedBefore time.Time
	Limit         int
	IncludeClosed bool
	AllowScan     bool
	// SkipLabels tells backing stores and cache reconciliation that the
	// caller does not need labels for change detection. Stores that cannot
	// omit labels may ignore it.
	SkipLabels bool
	// Live bypasses CachingStore and reads from the backing store. Use it only
	// for lifecycle gates that must observe external mutations immediately.
	// A Live Status "open" is the backing's own answer, which on a bd-backed
	// store is bd's raw "open": a bead bd records as blocked, deferred or
	// another parked status reads as "open" but is not in it. NativeDoltStore
	// reads the flag to push that raw status (nativeListPushesRawOpen), and
	// SQLiteStore, which records a deferral as its defer_until alone, to leave
	// out a row deferred into the future (sqliteListLeavesOutDeferred); other
	// backing stores ignore it. A non-Live "open" through CachingStore is gc's
	// folded answer only while the cache serves it: the cache's fallback
	// re-issues the read Live, so a cold or dirty cache returns the raw answer.
	Live bool
	Sort SortOrder
	// AllowBackingCreatedLimit lets a backing store satisfy a bounded
	// SortCreatedDesc read with its own native row limit even though the backing
	// breaks created_at ties by id ASC while Gas City's canonical order
	// (sortBeadsForQuery) and cursor continuation (SeekBoundary.After) break them
	// by id DESC. A native desc limit can therefore keep the smaller-id tie
	// members at the boundary and drop the larger-id ties an exact or
	// cursor-paginated caller needs, so it is OFF by default: exact/paginated
	// reads fetch the full candidate set and let ApplyListQuery cut the exact
	// (created_at DESC, id DESC) prefix. Only a caller that folds the bounded rows
	// into a max over the created_at sort key ITSELF may set it true — every
	// dropped boundary tie shares the surviving rows' created_at, so the max is
	// unchanged (e.g. the order dispatcher's RecentRunsAll/LastRun, which reduce to
	// max(created_at)). A caller that reduces over a DIFFERENT column must NOT set
	// it: the order dispatcher's event cursor (Cursor/bdCursor) reduces to max(seq)
	// via MaxSeqFromLabels, and because seq is forward-only the max-seq run is the
	// newest largest-id row — exactly the tie member a bounded id-ASC read drops —
	// so a bounded backing read there would regress the cursor and replay events. It
	// has no effect on SortCreatedAsc (whose backing id ASC tie-break already
	// matches the canonical order, so bounded asc reads are exact) or on stores that
	// always resolve the limit Go-side.
	AllowBackingCreatedLimit bool
	// TierMode selects the storage tier(s) to read from. Zero value
	// (TierIssues) preserves the legacy single-tier behavior.
	TierMode TierMode
	// SeekAfter is an exclusive keyset boundary for cursor pagination: only
	// rows STRICTLY AFTER the boundary in the query's sort order match. It
	// requires an explicit Sort (Validate enforces this) because a seek
	// without a total order is meaningless. Every backend resolves the compound
	// (created_at, id) boundary Go-side via Matches to keep the tie-break
	// byte-identical to the in-memory sort — a SQL/CLI seek predicate is
	// expressible but risks collation/precision divergence. Because the filter
	// is Go-side, it must run BEFORE any native row limit — a limit applied
	// first silently drops page rows — so seeked reads fetch a superset and cut
	// the page in Go.
	SeekAfter *SeekBoundary
}

// SeekBoundary identifies the last row a pagination client has seen, in the
// (created_at, id) total order (#3208). The boundary row itself is excluded.
type SeekBoundary struct {
	CreatedAt time.Time
	ID        string
}

// Validate returns an error when the query contains contradictory selectors.
func (q ListQuery) Validate() error {
	if q.Assignee != "" && len(q.Assignees) > 0 {
		return errors.New("ListQuery: Assignee and Assignees are mutually exclusive")
	}
	if q.SeekAfter != nil && q.Sort != SortCreatedAsc && q.Sort != SortCreatedDesc {
		return errors.New("ListQuery: SeekAfter requires an explicit created_at sort order")
	}
	return nil
}

// ReadyQuery describes optional filters for ready-work lookup. A zero-value
// query preserves Ready's historical behavior: all open, unblocked actionable
// work.
type ReadyQuery struct {
	Assignee string
	Limit    int
	// TierMode selects the storage tier(s) to read from. Zero value
	// (TierIssues) preserves raw Ready's historical main-tier behavior.
	// Policy-aware callers should use the policy store wrapper, which expands
	// default Ready reads to TierBoth so no-history and ephemeral policy rows
	// remain reachable under bd 1.0.4.
	TierMode TierMode

	// Unassigned and MetadataEquals are ADVISORY narrowing predicates, the
	// same contract ListQuery.ParentIDs carries: a store MAY apply them to
	// narrow its answer, and a store that does not recognize them ignores them
	// and returns a superset. A store that applies one must apply it exactly —
	// never drop a row that satisfies it — so a caller that needs the exact
	// answer re-applies the predicates to what comes back, and pays for the
	// pushdown only in rows it does not have to read.
	//
	// Unassigned keeps beads whose assignee is empty, as `bd ready
	// --unassigned` matches.
	Unassigned bool
	// MetadataEquals keeps beads whose metadata carries every key with exactly
	// that value, as `bd ready --metadata-field key=value` matches. Keys and
	// values are passed as given; a caller that cannot vouch for a pair's
	// equality semantics on every backend (a value that is a JSON literal, a
	// key outside bd's key grammar) must not push it.
	MetadataEquals map[string]string
}

// IsZero reports whether q selects nothing beyond Ready's historical default:
// every open, unblocked, main-tier bead.
func (q ReadyQuery) IsZero() bool {
	return q.Assignee == "" && q.Limit == 0 && q.TierMode == TierIssues &&
		!q.Unassigned && len(q.MetadataEquals) == 0
}

func readyQueryFromArgs(queries []ReadyQuery) ReadyQuery {
	if len(queries) == 0 {
		return ReadyQuery{}
	}
	return queries[0]
}

// HasFilter reports whether the query includes at least one indexed selector.
func (q ListQuery) HasFilter() bool {
	return q.Status != "" ||
		q.Type != "" ||
		q.Label != "" ||
		q.Assignee != "" ||
		len(q.Assignees) > 0 ||
		q.ParentID != "" ||
		len(q.IDs) > 0 ||
		len(q.Metadata) > 0 ||
		!q.CreatedBefore.IsZero() ||
		!q.UpdatedBefore.IsZero() ||
		q.SeekAfter != nil
}

// IncludesClosed reports whether the query may return closed beads.
func (q ListQuery) IncludesClosed() bool {
	return q.IncludeClosed || q.Status == "closed"
}

// matchesTier reports whether the bead is in the storage tier(s) the query
// selects. TierIssues (the zero value) excludes ephemeral wisps; TierWisps
// keeps only ephemeral or no-history rows; TierBoth applies no tier filter.
func (q ListQuery) matchesTier(b Bead) bool {
	switch q.TierMode {
	case TierWisps:
		return b.Ephemeral || b.NoHistory
	case TierBoth:
		return true
	default: // TierIssues
		return !b.Ephemeral
	}
}

// HasExclusions reports whether the query drops rows beyond its filters. A
// store that filters or limits in its backend must apply the exclusions there,
// or keep the limit client-side and let Matches apply them.
func (q ListQuery) HasExclusions() bool {
	return len(q.ExcludeTypes) > 0 || len(q.ExcludeUnassignedLabels) > 0
}

// excludes reports whether the query's exclusions drop b.
func (q ListQuery) excludes(b Bead) bool {
	if slices.Contains(q.ExcludeTypes, b.Type) {
		return true
	}
	return b.Assignee == "" && slices.ContainsFunc(q.ExcludeUnassignedLabels, func(label string) bool {
		return beadHasLabel(b, label)
	})
}

// Matches reports whether the bead satisfies the query.
func (q ListQuery) Matches(b Bead) bool {
	if !q.matchesTier(b) || q.excludes(b) {
		return false
	}
	if q.Status != "" {
		if b.Status != q.Status {
			return false
		}
	} else if !q.IncludeClosed && b.Status == "closed" {
		return false
	}
	if q.Type != "" && b.Type != q.Type {
		return false
	}
	if q.Label != "" && !beadHasLabel(b, q.Label) {
		return false
	}
	if q.Assignee != "" && b.Assignee != q.Assignee {
		return false
	}
	if len(q.Assignees) > 0 {
		matched := false
		for _, assignee := range q.Assignees {
			if b.Assignee == assignee {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if q.ParentID != "" && b.ParentID != q.ParentID {
		return false
	}
	if len(q.IDs) > 0 {
		matched := false
		for _, id := range q.IDs {
			if b.ID == id {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(q.Metadata) > 0 && !matchesMetadata(b, q.Metadata) {
		return false
	}
	if !q.CreatedBefore.IsZero() && !b.CreatedAt.Before(q.CreatedBefore) {
		return false
	}
	if !q.UpdatedBefore.IsZero() && !beadUpdatedReferenceTime(b).Before(q.UpdatedBefore) {
		return false
	}
	if q.SeekAfter != nil && !q.SeekAfter.After(b, q.Sort) {
		return false
	}
	return true
}

// After reports whether the bead sorts strictly after the boundary in the
// given order — i.e. it belongs on a page that resumes from the boundary.
// The comparison mirrors sortBeadsForQuery's (created_at, id) total order
// exactly, id tie-break included, so a page boundary can never skip or
// duplicate a row.
func (sb *SeekBoundary) After(b Bead, sort SortOrder) bool {
	switch sort {
	case SortCreatedAsc:
		if b.CreatedAt.After(sb.CreatedAt) {
			return true
		}
		return b.CreatedAt.Equal(sb.CreatedAt) && b.ID > sb.ID
	case SortCreatedDesc:
		if b.CreatedAt.Before(sb.CreatedAt) {
			return true
		}
		return b.CreatedAt.Equal(sb.CreatedAt) && b.ID < sb.ID
	default:
		// Validate rejects this shape; match nothing rather than guess.
		return false
	}
}

func beadUpdatedReferenceTime(b Bead) time.Time {
	if !b.UpdatedAt.IsZero() {
		return b.UpdatedAt
	}
	return b.CreatedAt
}

func beadHasLabel(b Bead, want string) bool {
	for _, label := range b.Labels {
		if label == want {
			return true
		}
	}
	return false
}

// ApplyListQuery filters, sorts, and limits an in-memory bead slice.
func ApplyListQuery(items []Bead, q ListQuery) []Bead {
	filtered := make([]Bead, 0, len(items))
	for _, b := range items {
		if q.Matches(b) {
			filtered = append(filtered, b)
		}
	}
	sortBeadsForQuery(filtered, q.Sort)
	if q.Limit > 0 && len(filtered) > q.Limit {
		filtered = filtered[:q.Limit]
	}
	return filtered
}

func applyListQuery(items []Bead, q ListQuery) []Bead {
	return ApplyListQuery(items, q)
}

// SortBeads sorts items into the canonical (created_at, id) total order for
// the given direction. SortDefault leaves the slice order unchanged. Callers
// that merge results across stores use this to impose one deterministic
// global order on the merged set (#3208).
func SortBeads(items []Bead, order SortOrder) {
	sortBeadsForQuery(items, order)
}

// SortBeadsReadyOrder sorts ready results into the canonical
// (priority, created_at, id) ascending order used by the SQL-backed ready
// readers, matching CachedReady's own ordering (#3208). Callers that assemble
// a ready-shaped result from a source other than CachedReady/Ready (e.g. a
// single batched bd ready fallback) use this to match that canonical order.
func SortBeadsReadyOrder(items []Bead) {
	sortBeadsReadyOrder(items)
}

// sortBeadsReadyOrder sorts ready results into the canonical
// (priority, created_at, id) ascending order used by the SQL-backed ready
// readers (a nil priority sorts as 2, matching their COALESCE(i.priority, 2)),
// so a bounded ready read cuts the same deterministic prefix regardless of
// which store path served it (#3208).
func sortBeadsReadyOrder(items []Bead) {
	sort.Slice(items, func(i, j int) bool {
		return beadReadyLess(items[i], items[j])
	})
}

// sortBeadsReadyOrderContext is the cancellation-aware form used by
// deadline-sensitive cache projections. A local merge sort keeps cancellation
// checks inside both comparison and copy work instead of abandoning an
// uninterruptible sort goroutine when ctx expires.
func sortBeadsReadyOrderContext(ctx context.Context, items []Bead) error {
	if ctx == nil || ctx.Done() == nil {
		sortBeadsReadyOrder(items)
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(items) < 2 {
		return nil
	}

	scratch := make([]Bead, len(items))
	var mergeSort func(int, int) error
	mergeSort = func(lo, hi int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if hi-lo < 2 {
			return nil
		}
		mid := lo + (hi-lo)/2
		if err := mergeSort(lo, mid); err != nil {
			return err
		}
		if err := mergeSort(mid, hi); err != nil {
			return err
		}

		i, j := lo, mid
		for k := lo; k < hi; k++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			switch {
			case i == mid:
				scratch[k] = items[j]
				j++
			case j == hi:
				scratch[k] = items[i]
				i++
			case beadReadyLess(items[j], items[i]):
				scratch[k] = items[j]
				j++
			default:
				scratch[k] = items[i]
				i++
			}
		}
		for k := lo; k < hi; k++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			items[k] = scratch[k]
		}
		return nil
	}
	return mergeSort(0, len(items))
}

func beadReadyLess(a, b Bead) bool {
	pa, pb := readySortPriority(a), readySortPriority(b)
	if pa != pb {
		return pa < pb
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.ID < b.ID
}

func readySortPriority(b Bead) int {
	if b.Priority == nil {
		return 2
	}
	return *b.Priority
}

func sortBeadsForQuery(items []Bead, order SortOrder) {
	switch order {
	case SortCreatedAsc:
		sort.Slice(items, func(i, j int) bool {
			if items[i].CreatedAt.Equal(items[j].CreatedAt) {
				return items[i].ID < items[j].ID
			}
			return items[i].CreatedAt.Before(items[j].CreatedAt)
		})
	case SortCreatedDesc:
		sort.Slice(items, func(i, j int) bool {
			if items[i].CreatedAt.Equal(items[j].CreatedAt) {
				return items[i].ID > items[j].ID
			}
			return items[i].CreatedAt.After(items[j].CreatedAt)
		})
	}
}
