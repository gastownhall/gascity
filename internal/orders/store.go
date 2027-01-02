package orders

import (
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// This file is the order-class front-door skeleton per
// OBJECT-MODEL-FRONT-DOOR-DESIGN sec 3.4 / 6.4.
//
// Unlike session (Info), nudge (Item), and mail (Message), the order object has
// NO pre-existing domain type. OrderRun / RunOutcome / EventCursor are net-new
// and designed here. The dispatcher deliberately exploits bead mechanics, and
// the typed API NAMES them rather than hiding them:
//
//   - CreatedAt on the tracking bead is the COOLDOWN CLOCK (LastRun reads it).
//   - an OPEN tracking bead == an in-flight single-flight marker.
//   - created-then-closed-immediately == cooldown-advance-only.
//   - reads union the two tiers (wisps + issues) — TierBoth.
//
// The Store methods (CreateRun, CreateRunClosed, SetOutcome, SetCursor,
// CloseRun, RecentRuns) emit byte-identical bead writes to the raw ops they
// replace and are wired into order_dispatch.go / cmd_order.go. The cooldown
// clock (last-run) and event-cursor READS the dispatch gate uses go through the
// Store's mixed orders+graph reads (LastRun / Cursor / HasOpenWork, and the
// LastRunAcross / CursorAcross federation helpers), which the in-memory tracking
// index batches per store — see cmd/gc/order_dispatch.go and store_reads.go.

// Order-class label constants. These MUST stay in sync with the canonical
// declarations in cmd/gc/order_dispatch.go and the private mirrors in
// internal/coordclass (guarded by the coordclass drift test). They are
// re-declared here only so the codec edge can build label sets without
// importing package main (a layering inversion).
const (
	labelOrderTracking    = "order-tracking"
	labelOrderRunPrefix   = "order-run:"
	labelOrderTitlePrefix = "order:"
	labelSeqPrefix        = "seq:"

	labelExec           = "exec"
	labelExecFailed     = "exec-failed"
	labelExecEnvFailed  = "exec-env-failed"
	labelWisp           = "wisp"
	labelWispFailed     = "wisp-failed"
	labelWispCanceled   = "wisp-canceled"
	labelTriggerEnvFail = "trigger-env-failed"
)

// RunOutcome enumerates the terminal outcome of an order run. Each value maps
// to a fixed label set that the dispatcher stamps on the tracking bead. The
// zero value (RunOutcomeNone) means "no outcome stamped yet" (an open,
// in-flight run).
type RunOutcome int

const (
	// RunOutcomeNone is the zero value: no terminal outcome stamped (in-flight).
	RunOutcomeNone RunOutcome = iota
	// RunOutcomeExec — synchronous trigger executed successfully.
	RunOutcomeExec
	// RunOutcomeExecFailed — synchronous trigger ran but failed.
	RunOutcomeExecFailed
	// RunOutcomeExecEnvFailed — synchronous trigger failed building its env.
	RunOutcomeExecEnvFailed
	// RunOutcomeWisp — wisp dispatch succeeded.
	RunOutcomeWisp
	// RunOutcomeWispFailed — wisp dispatch failed.
	RunOutcomeWispFailed
	// RunOutcomeWispCanceled — wisp dispatch was canceled.
	RunOutcomeWispCanceled
	// RunOutcomeTriggerEnvFailed — pre-dispatch trigger env build failed.
	RunOutcomeTriggerEnvFailed
)

// Labels returns the exact label set the dispatcher stamps for this outcome,
// matching cmd/gc/order_dispatch.go verbatim. RunOutcomeNone returns nil.
func (o RunOutcome) Labels() []string {
	switch o {
	case RunOutcomeExec:
		return []string{labelExec}
	case RunOutcomeExecFailed:
		return []string{labelExecFailed}
	case RunOutcomeExecEnvFailed:
		return []string{labelExecEnvFailed}
	case RunOutcomeWisp:
		return []string{labelWisp}
	case RunOutcomeWispFailed:
		return []string{labelWisp, labelWispFailed}
	case RunOutcomeWispCanceled:
		return []string{labelWisp, labelWispCanceled}
	case RunOutcomeTriggerEnvFailed:
		return []string{labelTriggerEnvFail}
	default:
		return nil
	}
}

// IsExec reports whether the outcome belongs to the synchronous-exec family
// (Exec, ExecFailed, ExecEnvFailed). It is the typed replacement for the order
// feed's exec-label fallback (orderLabelsContainExec) used to derive an exec
// target/type for a run whose order definition is no longer registered.
func (o RunOutcome) IsExec() bool {
	switch o {
	case RunOutcomeExec, RunOutcomeExecFailed, RunOutcomeExecEnvFailed:
		return true
	default:
		return false
	}
}

// Display returns the human-facing outcome string the check/history API reports
// for a run: "" for no outcome yet, "success" for a clean exec or wisp dispatch,
// "failed" for any failure family (exec/env/trigger failure or a failed wisp),
// and "canceled" for a canceled wisp. It is the typed replacement for the API's
// lastRunOutcomeFromLabels label crack.
func (o RunOutcome) Display() string {
	switch o {
	case RunOutcomeExec, RunOutcomeWisp:
		return "success"
	case RunOutcomeExecFailed, RunOutcomeExecEnvFailed, RunOutcomeWispFailed, RunOutcomeTriggerEnvFailed:
		return "failed"
	case RunOutcomeWispCanceled:
		return "canceled"
	default:
		return ""
	}
}

// EventCursor is the per-order event-bus cursor, encoded on the tracking bead
// as the label pair ("order:<scoped>", "seq:<N>"). It is the high-water mark of
// events the order has already consumed.
type EventCursor uint64

// OrderRun is the net-new domain type for one order tracking record. It names
// the load-bearing bead mechanics the dispatcher relies on.
type OrderRun struct {
	// ID is the tracking bead id.
	ID string
	// Scoped is the scoped order name ("<rig>/<agent>" style).
	Scoped string
	// Outcome is the terminal outcome, or RunOutcomeNone for an in-flight run.
	Outcome RunOutcome
	// CreatedAt is the COOLDOWN CLOCK: the dispatcher reads the most recent
	// run's CreatedAt to decide whether the cooldown has elapsed.
	CreatedAt time.Time
	// UpdatedAt is the last-modified time of the tracking bead, or zero for
	// legacy beads that never recorded one. The closed-tracking retention prune
	// uses it (falling back to CreatedAt) as the reference time that orders the
	// recent-history floor — see order_dispatch.go orderTrackingClosedReferenceTime.
	UpdatedAt time.Time
	// Open reports whether the tracking bead is still open. An open run is the
	// in-flight single-flight marker that suppresses repeat dispatch.
	Open bool
	// Cursor is the decoded EventCursor (max seq across the run's labels).
	Cursor EventCursor
}

// State returns the feed-facing lifecycle status of the run: "failed" when the
// terminal outcome is a failure or cancellation, "active" for an open run with
// no failure, and "completed" for a closed run with no failure. It is the exact
// truth-table replacement for the order feed's orderTrackingStatus label crack.
func (r OrderRun) State() string {
	switch r.Outcome.Display() {
	case "failed", "canceled":
		return "failed"
	}
	if r.Open {
		return "active"
	}
	return "completed"
}

// RunOpts configures CreateRun.
type RunOpts struct {
	// Outcome, when non-None, is stamped on the created (open) bead — used by
	// the trigger-env-failed pre-dispatch path which creates an already-labeled
	// open bead so the open-work gate suppresses repeat ticks.
	Outcome RunOutcome
}

// Store is the order-class domain wrapper. It holds the strongly-typed
// beads.OrdersStore by value and confines the Title/label codec.
//
// It optionally carries a graph-class leg. The order-run:<scoped> and
// order:<scoped>+seq:<N> labels the dispatcher stamps ride BOTH order-tracking
// beads (orders class) AND the wisp/molecule roots created by instantiation
// (graph class). The single-flight and cooldown/cursor reads therefore span two
// classes, so the mixed reads (LastRun, Cursor, HasOpenWork) union order-run
// evidence across the orders leg and the graph leg. On a single-store city the
// two legs wrap the same underlying store and the union deduplicates to a single
// read, so the verdict is byte-identical to the pre-split behavior; under a
// graph-store split they are distinct physical stores and the union is what
// keeps the reads correct (never rebase them onto a single class store — that is
// the single-store-assumption bug the graph-store-split audit root-caused).
type Store struct {
	store beads.OrdersStore
	graph beads.GraphStore
}

// NewStore wraps a strongly-typed orders-class store as the order front door.
// The mixed orders+graph reads (LastRun/Cursor/HasOpenWork) fall back to the
// orders leg alone; on a single-store city that leg's TierBoth reads already see
// the colocated wisp roots, so this is byte-identical to the pre-split behavior.
// Use NewStoreWithGraph where the graph store is separately resolvable so the
// reads stay correct under a graph-store split.
func NewStore(store beads.OrdersStore) *Store {
	return &Store{store: store}
}

// NewStoreWithGraph wraps an orders-class store together with the graph-class
// store that owns its wisp/molecule roots, enabling the mixed orders+graph reads
// to union order-run evidence across both classes.
func NewStoreWithGraph(store beads.OrdersStore, graph beads.GraphStore) *Store {
	return &Store{store: store, graph: graph}
}

// mixedLegStores returns the distinct underlying stores the mixed orders+graph
// reads must union: the orders leg always, plus the graph leg when it is present
// and backed by a DIFFERENT underlying store. Deduplicating on the underlying
// store keeps the single-store city (where both legs wrap one store) at a single
// read — byte-identical to the pre-split behavior — while a real graph-store
// split contributes a second, distinct read.
func (s *Store) mixedLegStores() []beads.Store {
	var stores []beads.Store
	if s.store.Store != nil {
		stores = append(stores, s.store.Store)
	}
	if s.graph.Store != nil && s.graph.Store != s.store.Store {
		stores = append(stores, s.graph.Store)
	}
	return stores
}

// trackingTitle returns the canonical tracking-bead title for a scoped order.
func trackingTitle(scoped string) string { return labelOrderTitlePrefix + scoped }

// RunLabel returns the canonical label shared by order tracking records and
// graph roots for scoped.
func RunLabel(scoped string) string { return labelOrderRunPrefix + scoped }

// ScopedFromRunLabel returns the scoped order name a run label names, and
// reports whether label is a run label at all.
//
// It is RunLabel read backwards, and it exists so a caller that indexes a whole
// store's order-run evidence in one read — rather than one label-filtered query
// per order — parses the label with the function that wrote it. The prefix is
// otherwise spelled as a literal at a dozen call sites, and an index that
// disagreed with the writer about where the name starts would gate on nothing.
func ScopedFromRunLabel(label string) (string, bool) {
	if !strings.HasPrefix(label, labelOrderRunPrefix) {
		return "", false
	}
	scoped := strings.TrimPrefix(label, labelOrderRunPrefix)
	if scoped == "" {
		return "", false
	}
	return scoped, true
}

// IsTrackingBead reports whether b is an order tracking record.
func IsTrackingBead(b beads.Bead) bool { return beadLabelsContain(b.Labels, labelOrderTracking) }

// IsRunRecord reports a bead whose order-run:<scoped> label is evidence of an
// order's run: its tracking bead (IsTrackingBead), or the root the run poured,
// in any of a formula's three root shapes: a graph workflow root (gc.kind=
// workflow or gc.formula_contract=graph.v2, sourceworkflow.IsWorkflowRoot's
// marks; a test pins the two), a v1 molecule container or wisp root
// (beads.IsMoleculeType: type molecule or wisp) or a root-only wisp
// (gc.kind=wisp). Another bead carrying the label (a plain
// task's) is none: it moves no order's cooldown, cursor or single-flight
// (architecture B v2, mc-v8g4p). orders cannot import sourceworkflow, which
// reaches back through coordclass.
func IsRunRecord(b beads.Bead) bool {
	kind := strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey])
	return IsTrackingBead(b) ||
		strings.EqualFold(kind, beadmeta.KindWorkflow) || strings.EqualFold(kind, beadmeta.KindWisp) ||
		strings.EqualFold(strings.TrimSpace(b.Metadata[beadmeta.FormulaContractMetadataKey]), beadmeta.FormulaContractGraphV2) ||
		beads.IsMoleculeType(strings.ToLower(strings.TrimSpace(b.Type)))
}

// MaxEventCursor returns the largest event cursor encoded by the supplied
// order-run bead labels.
func MaxEventCursor(items []beads.Bead) EventCursor {
	labels := make([][]string, 0, len(items))
	for _, item := range items {
		labels = append(labels, item.Labels)
	}
	return EventCursor(MaxSeqFromLabels(labels))
}

// baseLabels returns the order-run + order-tracking labels every tracking bead
// carries, plus any outcome labels.
func baseLabels(scoped string, outcome RunOutcome) []string {
	labels := []string{labelOrderRunPrefix + scoped, labelOrderTracking}
	return append(labels, outcome.Labels()...)
}

// CreateRun creates an OPEN tracking bead for scoped (the in-flight marker
// whose CreatedAt advances the cooldown clock). It is the byte-identical
// replacement for the store.Create(beads.Bead{Title:"order:"+scoped, Labels:
// {order-run, order-tracking[, outcome]}, NoHistory:true}) sites in
// order_dispatch.go.
func (s *Store) CreateRun(scoped string, opts RunOpts) (OrderRun, error) {
	created, err := s.store.Create(beads.Bead{
		Title:     trackingTitle(scoped),
		Labels:    baseLabels(scoped, opts.Outcome),
		NoHistory: true,
	})
	if err != nil {
		return OrderRun{}, fmt.Errorf("creating order run for %q: %w", scoped, err)
	}
	return OrderRun{
		ID:        created.ID,
		Scoped:    scoped,
		Outcome:   opts.Outcome,
		CreatedAt: created.CreatedAt,
		Open:      true,
	}, nil
}

// SetOutcome stamps the outcome label set on an existing tracking bead. It is
// the byte-identical replacement for the store.Update(id, {Labels: outcome})
// sites in order_dispatch.go / cmd_order.go.
func (s *Store) SetOutcome(runID string, outcome RunOutcome) error {
	if err := s.store.Update(runID, beads.UpdateOpts{Labels: outcome.Labels()}); err != nil {
		return fmt.Errorf("setting order run outcome on %q: %w", runID, err)
	}
	return nil
}

// FinishRun records a finished run in one write: the outcome labels, the
// close_reason metadata CloseRun and CloseRuns stamp, and the close itself. On a
// bd-backed store that is one bd process, where SetOutcome followed by CloseRuns
// is three. A failed write leaves the run open, so the caller can still stamp
// the outcome and close it with those two.
func (s *Store) FinishRun(runID string, outcome RunOutcome, reason string) error {
	closed := "closed"
	if err := s.store.Update(runID, beads.UpdateOpts{
		Status:   &closed,
		Labels:   outcome.Labels(),
		Metadata: map[string]string{"close_reason": reason},
	}); err != nil {
		return fmt.Errorf("finishing order run %q: %w", runID, err)
	}
	return nil
}

// SetCursor stamps the event cursor as the label pair (order:<scoped>,
// seq:<N>) on an existing tracking bead. Replaces the cursor-persist Update
// sites in order_dispatch.go.
func (s *Store) SetCursor(runID, scoped string, cursor EventCursor) error {
	labels := []string{
		labelOrderTitlePrefix + scoped,
		fmt.Sprintf("%s%d", labelSeqPrefix, uint64(cursor)),
	}
	if err := s.store.Update(runID, beads.UpdateOpts{Labels: labels}); err != nil {
		return fmt.Errorf("setting order run cursor on %q: %w", runID, err)
	}
	return nil
}

// CloseRun closes a tracking bead, stamping close_reason so validation.on-close
// cities accept it. Replaces the defer-Close / immediate-close sites in
// cmd_order.go.
func (s *Store) CloseRun(runID, reason string) error {
	if reason != "" {
		if err := s.store.SetMetadata(runID, "close_reason", reason); err != nil {
			return fmt.Errorf("stamping close reason on order run %q: %w", runID, err)
		}
	}
	if err := s.store.Close(runID); err != nil {
		return fmt.Errorf("closing order run %q: %w", runID, err)
	}
	return nil
}

// DeleteRun removes one tracking record. Retention owns the selection policy;
// this method only confines the persistence operation to the orders front door.
func (s *Store) DeleteRun(runID string) error { return s.store.Delete(runID) }

// CreateRunClosed creates a tracking bead, optionally stamps an event cursor and
// outcome, then closes it — the cooldown-advance-only path used by manual
// `gc order run`. The bead's CreatedAt advances the cooldown clock, and it is
// closed immediately so a lingering open bead is not read as in-flight work
// (ga-jra/ga-lo8c). It emits byte-identical bead writes to the prior raw
// Create + (cursor Update) + (outcome Update) + (close_reason SetMetadata) +
// Close sequence in cmd_order.go. The returned OrderRun is closed (Open=false).
func (s *Store) CreateRunClosed(scoped string, outcome RunOutcome, cursor *EventCursor, closeReason string) (OrderRun, error) {
	created, err := s.store.Create(beads.Bead{
		Title:     trackingTitle(scoped),
		Labels:    baseLabels(scoped, RunOutcomeNone),
		NoHistory: true,
	})
	if err != nil {
		return OrderRun{}, fmt.Errorf("creating closed order run for %q: %w", scoped, err)
	}
	run := OrderRun{ID: created.ID, Scoped: scoped, CreatedAt: created.CreatedAt}
	if cursor != nil {
		if err := s.SetCursor(created.ID, scoped, *cursor); err != nil {
			return run, err
		}
		run.Cursor = *cursor
	}
	if outcome != RunOutcomeNone {
		if err := s.SetOutcome(created.ID, outcome); err != nil {
			return run, err
		}
		run.Outcome = outcome
	}
	if err := s.CloseRun(created.ID, closeReason); err != nil {
		return run, err
	}
	return run, nil
}

// RecentRuns lists the tracking/order-run beads for scoped newest-first
// (including closed), decoded into OrderRun values. It is the typed face of the
// `gc order history` read (cmd_order.go): it confines the order-run-label List
// and the bead->OrderRun decode. It reads through the raw store with TierMode
// TierBoth (unioning wisp + issue tiers), byte-identical to the `gc order
// history` loop. A non-positive limit reads every retained run.
//
// The limit is pushed to the backing (AllowBackingCreatedLimit): this read
// projects a newest-first listing, so the bound is over created_at — the very
// column the sort key uses — and a bounded backing read returns the same prefix
// the client-side cut would, up to which of two runs sharing a `created_at`
// lands on the last row. Fetching the full retained corpus and trimming
// afterwards is what made `gc order history` cost 22s on a city with 11k+
// order-run rows (ga-klv). At the limit boundary the backing breaks created_at
// ties by id ASC rather than the canonical id DESC, so which of two runs sharing
// a timestamp lands on the last row can differ; for a history listing that is
// cosmetic, unlike the Cursor read (store_reads.go), whose max-seq reduction is
// over a different column and therefore must NOT opt in.
func (s *Store) RecentRuns(scoped string, limit int) ([]OrderRun, error) {
	if s.store == (beads.OrdersStore{}) {
		return nil, nil
	}
	beadsList, err := s.store.List(beads.ListQuery{
		Label:                    labelOrderRunPrefix + scoped,
		Limit:                    limit,
		IncludeClosed:            true,
		Sort:                     beads.SortCreatedDesc,
		TierMode:                 beads.TierBoth,
		AllowBackingCreatedLimit: true,
	})
	if err != nil {
		return decodeRuns(scoped, beadsList), err
	}
	return decodeRuns(scoped, beadsList), nil
}

// ListTracking lists every order tracking bead across both tiers, newest-first,
// decoded into OrderRun values. It is the typed face of the /v0/orders/feed read
// it replaces: it confines the order-tracking List and the tracking-bead decode
// the feed previously performed inline. Beads with no order-run label (which
// RunFromTrackingBead rejects) are skipped. Decoded rows and any list error are
// returned together (the RecentRuns pattern) so callers keep the feed's
// err-branch semantics.
//
// limit is pushed to the backing (AllowBackingCreatedLimit) rather than
// applied client-side, matching RecentRuns's ga-klv fix: slicing after an
// unbounded fetch still pays the full scan cost on a city with a large
// retained tracking-bead corpus. IncludeClosed is always true -- unlike
// LatestOpenRun's deliberate open-only narrowing, the feed lists completed
// runs alongside in-flight ones. A non-positive limit means unlimited.
func (s *Store) ListTracking(limit int) ([]OrderRun, error) {
	if s.store == (beads.OrdersStore{}) {
		return nil, nil
	}
	list, err := s.store.List(trackingListQuery(limit))
	return trackingRuns(list), err
}

// trackingListQuery is ListTracking's read: every tracking bead, both tiers,
// closed included, newest first, limit pushed to the backing. ListTrackingOn
// reads the same query over a leg.
func trackingListQuery(limit int) beads.ListQuery {
	return beads.ListQuery{
		Label:                    labelOrderTracking,
		Limit:                    limit,
		IncludeClosed:            true,
		Sort:                     beads.SortCreatedDesc,
		TierMode:                 beads.TierBoth,
		AllowBackingCreatedLimit: true,
	}
}

// trackingRuns decodes a tracking list, skipping a bead with no order-run
// label.
func trackingRuns(list []beads.Bead) []OrderRun {
	runs := make([]OrderRun, 0, len(list))
	for _, b := range list {
		if run, ok := RunFromTrackingBead(b); ok {
			runs = append(runs, run)
		}
	}
	return runs
}

// LatestOpenRun returns the newest OPEN order-run bead for scoped, if any. The
// query deliberately omits IncludeClosed: the order feed uses the most recent
// OPEN run as the freshness signal for a tracking row's UpdatedAt, so a closed
// run must not advance it. It is byte-identical to the feed's prior raw
// order-run:<scoped> lookup (limit 1, created-desc, both tiers). The decoded
// row, a found flag, and any list error are returned together; found can be true
// alongside a partial-tier error, mirroring the feed's prior handling.
func (s *Store) LatestOpenRun(scoped string) (OrderRun, bool, error) {
	if s.store == (beads.OrdersStore{}) {
		return OrderRun{}, false, nil
	}
	list, err := s.store.List(latestOpenRunQuery(scoped))
	return latestOpenRun(scoped, list, err)
}

// latestOpenRunQuery is LatestOpenRun's read: the newest open bead carrying
// scoped's run label, both tiers. LatestOpenRunOn reads the same query over a
// leg.
func latestOpenRunQuery(scoped string) beads.ListQuery {
	return beads.ListQuery{
		Label:    labelOrderRunPrefix + scoped,
		Limit:    1,
		Sort:     beads.SortCreatedDesc,
		TierMode: beads.TierBoth,
	}
}

// latestOpenRun decodes LatestOpenRun's list: the newest row and found, with
// the list error passed through, rows or not.
func latestOpenRun(scoped string, list []beads.Bead, err error) (OrderRun, bool, error) {
	if len(list) == 0 {
		return OrderRun{}, false, err
	}
	return decodeRun(scoped, list[0]), true, err
}

// RunFromTrackingBead projects an order tracking/run bead onto an OrderRun and
// is the exported decode entry other front-door callers (the API feed/history
// edges) use; decodeRun stays private. It is pure, side-effect-free, and
// backend-invariant (reads only bead fields), mirroring decodeRun and
// session.InfoFromPersistedBead. The scoped order name is taken from the first
// non-empty "order-run:<scoped>" label (identical to the feed's former
// orderTrackingScopedName scan); a bead with no such label is not an order
// tracking record, so ok=false.
func RunFromTrackingBead(b beads.Bead) (OrderRun, bool) {
	for _, label := range b.Labels {
		if scoped, ok := strings.CutPrefix(label, labelOrderRunPrefix); ok {
			if scoped = strings.TrimSpace(scoped); scoped != "" {
				return decodeRun(scoped, b), true
			}
		}
	}
	return OrderRun{}, false
}

// decodeRun projects an order tracking/run bead onto an OrderRun. It is pure,
// side-effect-free, and backend-invariant (reads only bead fields), matching the
// projection-invariance invariant. The cooldown clock (CreatedAt), open flag,
// outcome (from labels), and event cursor (max seq from labels) are decoded here.
func decodeRun(scoped string, b beads.Bead) OrderRun {
	return OrderRun{
		ID:        b.ID,
		Scoped:    scoped,
		Outcome:   outcomeFromLabels(b.Labels),
		CreatedAt: b.CreatedAt,
		UpdatedAt: b.UpdatedAt,
		Open:      b.Status != "closed",
		Cursor:    EventCursor(MaxSeqFromLabels([][]string{b.Labels})),
	}
}

// NameFromOrderRunLabel resolves the scoped order name from a bead's
// order-run:<scoped> label ONLY. Paths that select beads for destructive action
// (force-close wisp-root matching) must use this rather than NameFromTrackingBead
// so a bead can never be selected on its title alone. It is the orders-class
// codec that absorbs order_dispatch.go's orderNameFromOrderRunLabel.
func NameFromOrderRunLabel(b beads.Bead) (string, bool) {
	for _, label := range b.Labels {
		if name, ok := strings.CutPrefix(label, labelOrderRunPrefix); ok && name != "" {
			return name, true
		}
	}
	return "", false
}

// NameFromTrackingBead resolves the scoped order name from the order-run:<scoped>
// label, falling back to the legacy order:<scoped> title prefix used by old
// tracking beads. The title fallback is for tracking-bead selection, cooldown
// history folding, and retention bucketing only; force-close root matching uses
// NameFromOrderRunLabel. It absorbs order_dispatch.go's orderNameFromTrackingBead.
func NameFromTrackingBead(b beads.Bead) (string, bool) {
	if name, ok := NameFromOrderRunLabel(b); ok {
		return name, true
	}
	if name, ok := strings.CutPrefix(b.Title, labelOrderTitlePrefix); ok && name != "" {
		return name, true
	}
	return "", false
}

// decodeTrackingRun projects a tracking bead onto an OrderRun using the
// tracking-bead name resolution (order-run label with the legacy order:<title>
// fallback), matching the dispatcher's cooldown/sweep index folding. ok is false
// when the bead is neither order-run-labeled nor order:-titled.
func decodeTrackingRun(b beads.Bead) (OrderRun, bool) {
	name, ok := NameFromTrackingBead(b)
	if !ok {
		return OrderRun{}, false
	}
	return decodeRun(name, b), true
}

// decodeTrackingRuns decodes a list of tracking beads, skipping any bead with no
// resolvable order name (the same skip the dispatcher's index fold performs).
func decodeTrackingRuns(list []beads.Bead) []OrderRun {
	out := make([]OrderRun, 0, len(list))
	for _, b := range list {
		if run, ok := decodeTrackingRun(b); ok {
			out = append(out, run)
		}
	}
	return out
}

func decodeRuns(scoped string, list []beads.Bead) []OrderRun {
	out := make([]OrderRun, 0, len(list))
	for _, b := range list {
		out = append(out, decodeRun(scoped, b))
	}
	return out
}

// outcomeFromLabels reverses RunOutcome.Labels, reporting the terminal outcome a
// tracking bead's labels encode, or RunOutcomeNone for an in-flight run.
//
// This relies on the invariant that a tracking bead is stamped with exactly ONE
// outcome family: either a single RunOutcome via SetOutcome, or the fixed
// {wisp, wisp-failed} pair from the failure path. Given that, the decode order
// (wisp family before exec/trigger) is unambiguous. A future writer that
// double-stamps mixed families (e.g. {wisp, exec-failed}) would be silently
// reclassified by this precedence; such a case must instead be modeled
// explicitly as its own RunOutcome rather than allowed to fall through here.
func outcomeFromLabels(labels []string) RunOutcome {
	wisp := beadLabelsContain(labels, labelWisp)
	switch {
	case beadLabelsContain(labels, labelWispCanceled):
		return RunOutcomeWispCanceled
	case beadLabelsContain(labels, labelWispFailed):
		return RunOutcomeWispFailed
	case wisp:
		return RunOutcomeWisp
	case beadLabelsContain(labels, labelExecEnvFailed):
		return RunOutcomeExecEnvFailed
	case beadLabelsContain(labels, labelExecFailed):
		return RunOutcomeExecFailed
	case beadLabelsContain(labels, labelExec):
		return RunOutcomeExec
	case beadLabelsContain(labels, labelTriggerEnvFail):
		return RunOutcomeTriggerEnvFailed
	default:
		return RunOutcomeNone
	}
}

func beadLabelsContain(labels []string, want string) bool {
	for _, l := range labels {
		if l == want {
			return true
		}
	}
	return false
}
