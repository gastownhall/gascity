package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/formulatest"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/processgroup/processgrouptest"
)

func trackingBeads(t *testing.T, store beads.Store, label string) []beads.Bead {
	t.Helper()
	// Tracking beads dispatched by the production order dispatcher live in
	// the ephemeral (wisps) tier; seeded test beads typically live in the
	// issues tier. Query both so tests covering either path stay green.
	all, err := store.ListByLabel(label, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatalf("ListByLabel(%q): %v", label, err)
	}
	return all
}

func workBeadByOrderLabel(t *testing.T, store beads.Store, label string) beads.Bead {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		all := trackingBeads(t, store, label)
		for _, b := range all {
			if !strings.HasPrefix(b.Title, "order:") {
				return b
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no non-tracking bead found for %q", label)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type selectiveUpdateFailStore struct {
	beads.Store
}

type execLabelUpdateFailStore struct {
	beads.Store
}

type eventCursorUpdateFailStore struct {
	beads.Store
}

type latestSeqFailProvider struct {
	events.Provider
}

type triggerEvaluationFailStore struct {
	beads.Store

	lastRunOrder string
	cursorOrder  string
}

type countingListStore struct {
	beads.Store

	includeClosedLists int
}

func TestScanOrderSetSnapshotFSTracksAddChangeRemove(t *testing.T) {
	fs := fsys.NewFake()
	fs.Dirs["/city/orders"] = true
	cfg := &config.City{}

	fs.Files["/city/orders/tick.toml"] = []byte(`
[order]
exec = "true"
trigger = "cron"
schedule = "* * * * *"
`)
	first, err := scanOrderSetSnapshotFS(fs, "/city", cfg, io.Discard, "test")
	if err != nil {
		t.Fatalf("scanOrderSetSnapshotFS(first): %v", err)
	}
	if first.Signature == "" {
		t.Fatal("first signature is empty")
	}
	if got := orderSnapshotByName(first.Orders, "tick").Schedule; got != "* * * * *" {
		t.Fatalf("tick schedule = %q, want every minute", got)
	}

	fs.Files["/city/orders/tick.toml"] = []byte(`
[order]
exec = "true"
trigger = "cron"
schedule = "0 * * * *"
`)
	changed, err := scanOrderSetSnapshotFS(fs, "/city", cfg, io.Discard, "test")
	if err != nil {
		t.Fatalf("scanOrderSetSnapshotFS(changed): %v", err)
	}
	if changed.Signature == first.Signature {
		t.Fatal("signature did not change after order content changed")
	}
	if got := orderSnapshotByName(changed.Orders, "tick").Schedule; got != "0 * * * *" {
		t.Fatalf("tick schedule after change = %q, want hourly", got)
	}

	fs.Files["/city/orders/new-order.toml"] = []byte(`
[order]
exec = "true"
trigger = "cooldown"
interval = "1m"
`)
	added, err := scanOrderSetSnapshotFS(fs, "/city", cfg, io.Discard, "test")
	if err != nil {
		t.Fatalf("scanOrderSetSnapshotFS(added): %v", err)
	}
	if added.Signature == changed.Signature {
		t.Fatal("signature did not change after order add")
	}
	if got := orderSnapshotByName(added.Orders, "new-order").Interval; got != "1m" {
		t.Fatalf("new-order interval = %q, want 1m", got)
	}

	delete(fs.Files, "/city/orders/tick.toml")
	removed, err := scanOrderSetSnapshotFS(fs, "/city", cfg, io.Discard, "test")
	if err != nil {
		t.Fatalf("scanOrderSetSnapshotFS(removed): %v", err)
	}
	if removed.Signature == added.Signature {
		t.Fatal("signature did not change after order removal")
	}
	if orderSnapshotHasName(removed.Orders, "tick") {
		t.Fatalf("removed snapshot still contains tick: %#v", removed.Orders)
	}
}

func orderSnapshotByName(aa []orders.Order, name string) orders.Order {
	for _, a := range aa {
		if a.Name == name {
			return a
		}
	}
	return orders.Order{}
}

func orderSnapshotHasName(aa []orders.Order, name string) bool {
	return orderSnapshotByName(aa, name).Name != ""
}

type createdAtOverrideStore struct {
	beads.Store

	createdAt map[string]time.Time
}

type strictCloseReasonStore struct {
	beads.Store
}

func (s selectiveUpdateFailStore) Update(id string, opts beads.UpdateOpts) error {
	for _, label := range opts.Labels {
		if strings.HasPrefix(label, "order-run:") {
			return fmt.Errorf("label failed")
		}
	}
	return s.Store.Update(id, opts)
}

func (s execLabelUpdateFailStore) Update(id string, opts beads.UpdateOpts) error {
	for _, label := range opts.Labels {
		if label == "exec" {
			return fmt.Errorf("exec label failed")
		}
	}
	return s.Store.Update(id, opts)
}

func (s eventCursorUpdateFailStore) Update(id string, opts beads.UpdateOpts) error {
	for _, label := range opts.Labels {
		if strings.HasPrefix(label, "order:") {
			return fmt.Errorf("event cursor label failed")
		}
	}
	return s.Store.Update(id, opts)
}

func (p latestSeqFailProvider) LatestSeq() (uint64, error) {
	return 0, fmt.Errorf("latest seq failed")
}

func (s triggerEvaluationFailStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == "order-run:"+s.lastRunOrder && query.IncludeClosed {
		return nil, fmt.Errorf("last-run lookup should be skipped while trigger env failure is open")
	}
	if query.Label == "order:"+s.cursorOrder {
		return nil, fmt.Errorf("event cursor lookup should be skipped while trigger env failure is open")
	}
	return s.Store.List(query)
}

func (s *countingListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.IncludeClosed || query.Status == "closed" {
		s.includeClosedLists++
	}
	return s.Store.List(query)
}

func (s *countingListStore) reset() {
	s.includeClosedLists = 0
}

func (s *createdAtOverrideStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.Store.Create(b)
	if err != nil {
		return beads.Bead{}, err
	}
	if !b.CreatedAt.IsZero() {
		if s.createdAt == nil {
			s.createdAt = make(map[string]time.Time)
		}
		s.createdAt[created.ID] = b.CreatedAt
		created.CreatedAt = b.CreatedAt
	}
	return created, nil
}

func (s *createdAtOverrideStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	results, err := s.Store.List(query)
	if err != nil {
		return nil, err
	}
	for i := range results {
		if created, ok := s.createdAt[results[i].ID]; ok {
			results[i].CreatedAt = created
		}
	}
	return results, nil
}

func (s strictCloseReasonStore) Close(id string) error {
	return fmt.Errorf("strict close validation rejected reasonless close for %s", id)
}

func (s strictCloseReasonStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	reason := strings.TrimSpace(metadata["close_reason"])
	if len(reason) < 20 {
		return 0, fmt.Errorf("strict close validation rejected close_reason %q", reason)
	}
	// bd is spawned with the reason as an argv word: Go refuses a NUL byte in
	// argv (EINVAL), and a reason that is not valid UTF-8 does not survive the
	// round trip, so a close carrying either never lands.
	if strings.ContainsRune(reason, 0) || !utf8.ValidString(reason) {
		return 0, fmt.Errorf("strict close validation rejected unspawnable close_reason %q", reason)
	}
	return s.Store.CloseAll(ids, metadata)
}

func TestOrderDispatcherNil(t *testing.T) {
	ad := buildOrderDispatcher(nil, t.TempDir(), &config.City{}, events.Discard, &bytes.Buffer{})
	if ad != nil {
		t.Error("expected nil dispatcher for empty orders")
	}
}

func TestBuildOrderDispatcherNoOrders(t *testing.T) {
	// City with formula layers that exist but contain no orders.
	dir := t.TempDir()
	cfg := &config.City{}
	ad := buildOrderDispatcher(nil, dir, cfg, events.Discard, &bytes.Buffer{})
	if ad != nil {
		t.Error("expected nil dispatcher when no orders exist")
	}
}

func TestOrderDispatchManualFiltered(t *testing.T) {
	ad := buildOrderDispatcherFromList(
		[]orders.Order{{Name: "manual-only", Trigger: "manual", Formula: "noop"}},
		beads.NewMemStore(), nil,
	)
	if ad != nil {
		t.Error("expected nil dispatcher — manual orders should be filtered out")
	}
}

func TestOrderDispatchCooldownDue(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:         "test-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Pool:         "worker",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// Verify tracking bead was created.
	all := trackingBeads(t, store, "order-run:test-order")
	if len(all) == 0 {
		t.Fatal("expected tracking bead to be created")
	}
	found := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "order-run:test-order" {
				found = true
			}
		}
	}
	if !found {
		t.Error("tracking bead missing order-run:test-order label")
	}

	work := workBeadByOrderLabel(t, store, "order-run:test-order")
	if !slicesContain(work.Labels, "order-run:test-order") {
		t.Errorf("work bead missing order-run:test-order label, got %v", work.Labels)
	}
	if work.Metadata["gc.routed_to"] != "worker" {
		t.Errorf("gc.routed_to = %q, want %q", work.Metadata["gc.routed_to"], "worker")
	}
}

// TestOrderDispatchResolvesPackBindingForPool reproduces issue #1268: a
// pack-imported agent has BindingName set, so its qualified name is
// "binding.name". A city-level order with pool="<name>" must resolve to the
// binding-qualified value at dispatch so the wisp's gc.routed_to matches what
// the scaler queries via Agent.QualifiedName().
func TestOrderDispatchResolvesPackBindingForPool(t *testing.T) {
	store := beads.NewMemStore()

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "dog", BindingName: "maintenance"},
		},
	}

	aa := []orders.Order{{
		Name:         "mol-dog-doctor",
		Trigger:      "cooldown",
		Interval:     "5m",
		Formula:      "test-formula",
		Pool:         "dog",
		FormulaLayer: sharedTestFormulaDir,
	}}

	m := &memoryOrderDispatcher{
		aa: aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun: shellExecRunner,
		rec:     events.Discard,
		stderr:  &bytes.Buffer{},
		cfg:     cfg,
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	work := workBeadByOrderLabel(t, store, "order-run:mol-dog-doctor")
	if got := work.Metadata["gc.routed_to"]; got != "maintenance.dog" {
		t.Errorf("gc.routed_to = %q, want %q (pack binding must qualify pool target)", got, "maintenance.dog")
	}
	assertNoDeprecatedPoolDemandMetadata(t, work.Metadata)
}

func TestOrderDispatchPoolLegacyFormulaWarnsWhenRootIsNotReadyVisible(t *testing.T) {
	formulaDir := t.TempDir()
	writeFile(t, filepath.Join(formulaDir, "mol-legacy-cleanup.toml"), `
formula = "mol-legacy-cleanup"
version = 1

[[steps]]
id = "work"
title = "Do legacy cleanup"
description = "Do the cleanup."
`)
	store := beads.NewMemStore()
	var stderr bytes.Buffer

	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         "legacy-cleanup",
			Trigger:      "cooldown",
			Interval:     "5m",
			Formula:      "mol-legacy-cleanup",
			Pool:         "dog",
			FormulaLayer: formulaDir,
		}},
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun: shellExecRunner,
		rec:     events.Discard,
		stderr:  &stderr,
		cfg:     &config.City{},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	if !strings.Contains(stderr.String(), "scale-from-zero pools will not wake") {
		t.Fatalf("stderr = %q, want pool visibility warning", stderr.String())
	}
	work := workBeadByOrderLabel(t, store, "order-run:legacy-cleanup")
	if work.Type != "molecule" {
		t.Fatalf("legacy root Type = %q, want molecule", work.Type)
	}
}

const legacyPoolOrderFormula = `
formula = "mol-legacy-cleanup"
version = 1

[[steps]]
id = "work"
title = "Do legacy cleanup"
description = "Do the cleanup."
`

const rootOnlyPoolOrderFormula = `
formula = "root-only-cleanup"
version = 1
phase = "vapor"

[[steps]]
id = "work"
title = "Do root-only cleanup"
description = "Do the cleanup."
`

// dispatchPoolOrderForRouteVisibility dispatches one cooldown order for
// formulaName (defined by formulaTOML) to a "dog" pool with the given session
// floor, with [orders] strict_pool_route_visibility set to strict.
func dispatchPoolOrderForRouteVisibility(t *testing.T, orderName, formulaName, formulaTOML string, minActive int, strict bool) (*beads.MemStore, *memRecorder, *bytes.Buffer) {
	t.Helper()
	formulaDir := t.TempDir()
	writeFile(t, filepath.Join(formulaDir, formulaName+".toml"), formulaTOML)
	store := beads.NewMemStore()
	rec := &memRecorder{}
	stderr := &bytes.Buffer{}
	maxOne := 1

	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         orderName,
			Trigger:      "cooldown",
			Interval:     "5m",
			Formula:      formulaName,
			Pool:         "dog",
			FormulaLayer: formulaDir,
		}},
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun: shellExecRunner,
		rec:     rec,
		stderr:  stderr,
		cfg: &config.City{
			Orders: config.OrdersConfig{StrictPoolRouteVisibility: strict},
			Agents: []config.Agent{{
				Name:              "dog",
				MinActiveSessions: &minActive,
				MaxActiveSessions: &maxOne,
			}},
		},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())
	return store, rec, stderr
}

func TestOrderDispatchPoolLegacyFormulaFailsFastWhenStrictScaleFromZeroRootIsNotReadyVisible(t *testing.T) {
	store, rec, _ := dispatchPoolOrderForRouteVisibility(t, "legacy-cleanup", "mol-legacy-cleanup", legacyPoolOrderFormula, 0, true)

	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event for scale-from-zero pool route visibility failure")
	}
	all := trackingBeads(t, store, "order-run:legacy-cleanup")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label = %d, want 1", len(all))
	}
	if !strings.HasPrefix(all[0].Title, "order:") {
		t.Fatalf("created bead title = %q, want only the tracking bead", all[0].Title)
	}
	if !containsString(all[0].Labels, "wisp-failed") {
		t.Fatalf("tracking bead labels = %v, want wisp-failed marker", all[0].Labels)
	}
}

func TestOrderDispatchPoolLegacyFormulaOnlyWarnsForScaleFromZeroPoolByDefault(t *testing.T) {
	store, rec, stderr := dispatchPoolOrderForRouteVisibility(t, "legacy-cleanup", "mol-legacy-cleanup", legacyPoolOrderFormula, 0, false)

	if rec.hasType(events.OrderFailed) {
		t.Fatal("unexpected order.failed event without strict_pool_route_visibility")
	}
	if !strings.Contains(stderr.String(), "scale-from-zero pools will not wake") {
		t.Fatalf("stderr = %q, want pool visibility warning", stderr.String())
	}
	work := workBeadByOrderLabel(t, store, "order-run:legacy-cleanup")
	if work.Type != "molecule" {
		t.Fatalf("legacy root Type = %q, want molecule", work.Type)
	}
}

func TestOrderDispatchPoolLegacyFormulaStillWarnsWhenStrictFloorPoolRootIsNotReadyVisible(t *testing.T) {
	store, rec, stderr := dispatchPoolOrderForRouteVisibility(t, "legacy-cleanup", "mol-legacy-cleanup", legacyPoolOrderFormula, 1, true)

	if rec.hasType(events.OrderFailed) {
		t.Fatal("unexpected order.failed event for floor pool route visibility warning")
	}
	if !strings.Contains(stderr.String(), "scale-from-zero pools will not wake") {
		t.Fatalf("stderr = %q, want pool visibility warning", stderr.String())
	}
	work := workBeadByOrderLabel(t, store, "order-run:legacy-cleanup")
	if work.Type != "molecule" {
		t.Fatalf("legacy root Type = %q, want molecule", work.Type)
	}
}

func TestOrderDispatchPoolRootOnlyFormulaDoesNotWarnOrFailForStrictScaleFromZeroPool(t *testing.T) {
	store, rec, stderr := dispatchPoolOrderForRouteVisibility(t, "root-only-cleanup", "root-only-cleanup", rootOnlyPoolOrderFormula, 0, true)

	if rec.hasType(events.OrderFailed) {
		t.Fatal("unexpected order.failed event for Ready-visible formula")
	}
	if strings.Contains(stderr.String(), "scale-from-zero pools will not wake") {
		t.Fatalf("stderr = %q, want no pool visibility warning", stderr.String())
	}
	work := workBeadByOrderLabel(t, store, "order-run:root-only-cleanup")
	if work.Type != "task" {
		t.Fatalf("root-only wisp Type = %q, want task", work.Type)
	}
}

func TestOrderDispatchPrefersCityShadowForPool(t *testing.T) {
	store := beads.NewMemStore()

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "dog"},
			{Name: "dog", BindingName: "maintenance", SourceDir: "/city/packs/maintenance"},
		},
	}

	aa := []orders.Order{{
		Name:         "mol-dog-doctor",
		Trigger:      "cooldown",
		Interval:     "5m",
		Formula:      "test-formula",
		Pool:         "dog",
		FormulaLayer: sharedTestFormulaDir,
	}}

	m := &memoryOrderDispatcher{
		aa: aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun: shellExecRunner,
		rec:     events.Discard,
		stderr:  &bytes.Buffer{},
		cfg:     cfg,
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	work := workBeadByOrderLabel(t, store, "order-run:mol-dog-doctor")
	if got := work.Metadata["gc.routed_to"]; got != "dog" {
		t.Errorf("gc.routed_to = %q, want %q (city-local shadow should stay local)", got, "dog")
	}
}

func TestOrderDispatchRejectsAmbiguousPackPool(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "dog", BindingName: "gastown"},
			{Name: "dog", BindingName: "maintenance"},
		},
	}

	aa := []orders.Order{{
		Name:         "mol-dog-doctor",
		Trigger:      "cooldown",
		Interval:     "5m",
		Formula:      "test-formula",
		Pool:         "dog",
		FormulaLayer: sharedTestFormulaDir,
	}}

	m := &memoryOrderDispatcher{
		aa: aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun: shellExecRunner,
		rec:     &rec,
		stderr:  &stderr,
		cfg:     cfg,
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event for ambiguous pool")
	}
	if !strings.Contains(stderr.String(), `ambiguous pool "dog"`) {
		t.Fatalf("stderr = %q, want ambiguity error", stderr.String())
	}
	all := trackingBeads(t, store, "order-run:mol-dog-doctor")
	var workCount int
	for _, bead := range all {
		if !strings.HasPrefix(bead.Title, "order:") {
			workCount++
		}
	}
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label = %d, want 1", len(all))
	}
	if workCount != 0 {
		t.Fatalf("work bead count = %d, want 0", workCount)
	}

	// An ambiguous failure should still count as the authoritative last run,
	// so the next patrol tick within the cooldown interval must not create a
	// second tracking bead or emit another order.failed event.
	failedEvents := 0
	for _, event := range rec.events {
		if event.Type == events.OrderFailed && event.Subject == "mol-dog-doctor" {
			failedEvents++
		}
	}
	if failedEvents != 1 {
		t.Fatalf("order.failed count after first dispatch = %d, want 1", failedEvents)
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now().Add(10*time.Second))
	m.drain(context.Background())

	all = trackingBeads(t, store, "order-run:mol-dog-doctor")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after second dispatch = %d, want 1", len(all))
	}
	failedEvents = 0
	for _, event := range rec.events {
		if event.Type == events.OrderFailed && event.Subject == "mol-dog-doctor" {
			failedEvents++
		}
	}
	if failedEvents != 1 {
		t.Fatalf("order.failed count after second dispatch = %d, want 1", failedEvents)
	}
}

func TestOrderDispatchRejectsAmbiguousEventPoolOncePerEvent(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "dog", BindingName: "gastown"},
			{Name: "dog", BindingName: "maintenance"},
		},
	}

	eventLog := events.NewFake()

	aa := []orders.Order{{
		Name:         "release-watch",
		Trigger:      "event",
		On:           events.BeadClosed,
		Formula:      "test-formula",
		Pool:         "dog",
		FormulaLayer: sharedTestFormulaDir,
	}}

	m := &memoryOrderDispatcher{
		aa: aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		ep:      eventLog,
		execRun: shellExecRunner,
		rec:     &rec,
		stderr:  &stderr,
		cfg:     cfg,
	}

	startEventOrdersAtTheHead(t, m)
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	headSeq, err := eventLog.LatestSeq()
	if err != nil {
		t.Fatalf("LatestSeq(): %v", err)
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	all := trackingBeads(t, store, "order-run:release-watch")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after first dispatch = %d, want 1", len(all))
	}
	if !slicesContain(all[0].Labels, "order:release-watch") {
		t.Fatalf("tracking bead labels = %v, want order cursor label", all[0].Labels)
	}
	if !slicesContain(all[0].Labels, fmt.Sprintf("seq:%d", headSeq)) {
		t.Fatalf("tracking bead labels = %v, want seq:%d", all[0].Labels, headSeq)
	}

	failedEvents := 0
	for _, event := range rec.events {
		if event.Type == events.OrderFailed && event.Subject == "release-watch" {
			failedEvents++
		}
	}
	if failedEvents != 1 {
		t.Fatalf("order.failed count after first dispatch = %d, want 1", failedEvents)
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now().Add(10*time.Second))
	m.drain(context.Background())

	all = trackingBeads(t, store, "order-run:release-watch")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after second dispatch = %d, want 1", len(all))
	}
	failedEvents = 0
	for _, event := range rec.events {
		if event.Type == events.OrderFailed && event.Subject == "release-watch" {
			failedEvents++
		}
	}
	if failedEvents != 1 {
		t.Fatalf("order.failed count after second dispatch = %d, want 1", failedEvents)
	}
}

func TestOrderDispatchEventExecAdvancesCursor(t *testing.T) {
	store := beads.NewMemStore()
	eventLog := events.NewFake()

	var calls int
	execRun := func(context.Context, string, string, []string) ([]byte, error) {
		calls++
		return []byte("ok"), nil
	}

	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:    "release-exec",
		Trigger: "event",
		On:      events.BeadClosed,
		Exec:    "scripts/release.sh",
	}}, store, eventLog, execRun, events.Discard)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	startEventOrdersAtTheHead(t, ad)
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	headSeq, err := eventLog.LatestSeq()
	if err != nil {
		t.Fatalf("LatestSeq(): %v", err)
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after first dispatch = %d, want 1", len(all))
	}
	if !slicesContain(all[0].Labels, "order:release-exec") {
		t.Fatalf("tracking bead labels = %v, want order cursor label", all[0].Labels)
	}
	if !slicesContain(all[0].Labels, fmt.Sprintf("seq:%d", headSeq)) {
		t.Fatalf("tracking bead labels = %v, want seq:%d", all[0].Labels, headSeq)
	}
	if calls != 1 {
		t.Fatalf("exec calls after first dispatch = %d, want 1", calls)
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now().Add(10*time.Second))
	ad.drain(context.Background())

	all = trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after second dispatch = %d, want 1", len(all))
	}
	if calls != 1 {
		t.Fatalf("exec calls after second dispatch = %d, want 1", calls)
	}
}

func TestOrderDispatchEventExecFailureAdvancesCursor(t *testing.T) {
	store := beads.NewMemStore()
	eventLog := events.NewFake()

	var calls int
	execRun := func(context.Context, string, string, []string) ([]byte, error) {
		calls++
		return []byte("failed"), fmt.Errorf("exit status 1")
	}

	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:    "release-exec",
		Trigger: "event",
		On:      events.BeadClosed,
		Exec:    "scripts/release.sh",
	}}, store, eventLog, execRun, events.Discard)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	startEventOrdersAtTheHead(t, ad)
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	headSeq, err := eventLog.LatestSeq()
	if err != nil {
		t.Fatalf("LatestSeq(): %v", err)
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after first dispatch = %d, want 1", len(all))
	}
	for _, want := range []string{"order:release-exec", fmt.Sprintf("seq:%d", headSeq), "exec-failed"} {
		if !slicesContain(all[0].Labels, want) {
			t.Fatalf("tracking bead labels = %v, want %s", all[0].Labels, want)
		}
	}
	if calls != 1 {
		t.Fatalf("exec calls after first dispatch = %d, want 1", calls)
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all = trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after second dispatch = %d, want 1", len(all))
	}
	if calls != 1 {
		t.Fatalf("exec calls after second dispatch = %d, want 1", calls)
	}
}

func TestOrderDispatchEventExecLatestSeqErrorDoesNotRunExec(t *testing.T) {
	store := beads.NewMemStore()
	tracking, err := store.Create(beads.Bead{
		Title:  "order:release-exec",
		Labels: []string{"order-run:release-exec", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	var calls int
	execRun := func(context.Context, string, string, []string) ([]byte, error) {
		calls++
		return []byte("ok"), nil
	}
	var rec memRecorder
	var stderr bytes.Buffer
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:    "release-exec",
		Trigger: "event",
		On:      events.BeadClosed,
		Exec:    "scripts/release.sh",
	}}, store, events.NewFailFake(), execRun, &rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	logs := captureCmdOrderLogs(t, func() {
		mad.dispatchExec(context.Background(), orders.NewStore(beads.OrdersStore{Store: store}), execStoreTarget{ScopeRoot: t.TempDir()}, mad.aa[0], t.TempDir(), tracking.ID, nil)
	})

	if calls != 0 {
		t.Fatalf("exec calls = %d, want 0", calls)
	}
	all := trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads = %d, want 1", len(all))
	}
	if !slicesContain(all[0].Labels, "exec-failed") {
		t.Fatalf("tracking bead labels = %v, want exec-failed", all[0].Labels)
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}
	combined := logs + "\n" + stderr.String()
	if !strings.Contains(combined, "reading event cursor for release-exec") {
		t.Fatalf("logs = %q, want event cursor read failure", combined)
	}

	eventLog := events.NewFake()
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	mad.ep = eventLog
	mad.dispatchExec(context.Background(), orders.NewStore(beads.OrdersStore{Store: store}), execStoreTarget{ScopeRoot: t.TempDir()}, mad.aa[0], t.TempDir(), tracking.ID, nil)

	if calls != 1 {
		t.Fatalf("exec calls after cursor read recovers = %d, want 1", calls)
	}
	all = trackingBeads(t, store, "order-run:release-exec")
	headSeq, err := eventLog.LatestSeq()
	if err != nil {
		t.Fatalf("LatestSeq(): %v", err)
	}
	for _, want := range []string{"order:release-exec", fmt.Sprintf("seq:%d", headSeq), "exec"} {
		if !slicesContain(all[0].Labels, want) {
			t.Fatalf("tracking bead labels after retry = %v, want %s", all[0].Labels, want)
		}
	}
}

func TestOrderDispatchEventExecLabelFailureRecordsOrderFailure(t *testing.T) {
	store := beads.NewMemStore()
	eventLog := events.NewFake()

	var calls int
	execRun := func(context.Context, string, string, []string) ([]byte, error) {
		calls++
		return []byte("ok"), nil
	}
	var rec memRecorder
	var stderr bytes.Buffer
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:    "release-exec",
		Trigger: "event",
		On:      events.BeadClosed,
		Exec:    "scripts/release.sh",
	}}, execLabelUpdateFailStore{Store: store}, eventLog, execRun, &rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr
	startEventOrdersAtTheHead(t, ad)
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	headSeq, err := eventLog.LatestSeq()
	if err != nil {
		t.Fatalf("LatestSeq(): %v", err)
	}

	logs := captureCmdOrderLogs(t, func() {
		ad.dispatch(context.Background(), t.TempDir(), time.Now())
		ad.drain(context.Background())
	})

	if calls != 1 {
		t.Fatalf("exec calls = %d, want 1", calls)
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}
	if rec.hasType(events.OrderCompleted) {
		t.Fatal("unexpected order.completed event")
	}
	all := trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after first dispatch = %d, want 1", len(all))
	}
	for _, want := range []string{"order:release-exec", fmt.Sprintf("seq:%d", headSeq)} {
		if !slicesContain(all[0].Labels, want) {
			t.Fatalf("tracking bead labels = %v, want %s", all[0].Labels, want)
		}
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now().Add(10*time.Second))
	ad.drain(context.Background())

	all = trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label after second dispatch = %d, want 1", len(all))
	}
	if calls != 1 {
		t.Fatalf("exec calls after second dispatch = %d, want 1", calls)
	}
	combined := logs + "\n" + stderr.String()
	if !strings.Contains(combined, "failed to label exec tracking bead") {
		t.Fatalf("logs = %q, want tracking label failure", combined)
	}
}

func TestOrderDispatchEventExecCursorLabelFailureMarksExecFailed(t *testing.T) {
	store := beads.NewMemStore()
	eventLog := events.NewFake()

	var calls int
	execRun := func(context.Context, string, string, []string) ([]byte, error) {
		calls++
		return []byte("ok"), nil
	}
	var rec memRecorder
	var stderr bytes.Buffer
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:    "release-exec",
		Trigger: "event",
		On:      events.BeadClosed,
		Exec:    "scripts/release.sh",
	}}, eventCursorUpdateFailStore{Store: store}, eventLog, execRun, &rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr
	startEventOrdersAtTheHead(t, ad)
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})

	logs := captureCmdOrderLogs(t, func() {
		ad.dispatch(context.Background(), t.TempDir(), time.Now())
		ad.drain(context.Background())
	})

	if calls != 0 {
		t.Fatalf("exec calls = %d, want 0", calls)
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}
	if rec.hasType(events.OrderCompleted) {
		t.Fatal("unexpected order.completed event")
	}
	all := trackingBeads(t, store, "order-run:release-exec")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label = %d, want 1", len(all))
	}
	if !slicesContain(all[0].Labels, "exec-failed") {
		t.Fatalf("tracking bead labels = %v, want exec-failed", all[0].Labels)
	}
	combined := logs + "\n" + stderr.String()
	if !strings.Contains(combined, "failed to label exec event cursor") {
		t.Fatalf("logs = %q, want cursor label failure", combined)
	}
}

func TestOrderDispatchEventWispLatestSeqErrorDoesNotInstantiate(t *testing.T) {
	store := beads.NewMemStore()
	tracking, err := store.Create(beads.Bead{
		Title:  "order:release-watch",
		Labels: []string{"order-run:release-watch", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	var rec memRecorder
	var stderr bytes.Buffer
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:         "release-watch",
		Trigger:      "event",
		On:           events.BeadClosed,
		Formula:      "test-formula",
		FormulaLayer: sharedTestFormulaDir,
	}}, store, latestSeqFailProvider{Provider: events.NewFake()}, successfulExec, &rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	mad.dispatchWisp(context.Background(), store, execStoreTarget{}, mad.aa[0], t.TempDir(), tracking.ID, nil)

	all := trackingBeads(t, store, "order-run:release-watch")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label = %d, want only tracking bead", len(all))
	}
	if !slicesContain(all[0].Labels, "wisp-failed") {
		t.Fatalf("tracking bead labels = %v, want wisp-failed", all[0].Labels)
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}
	if !strings.Contains(stderr.String(), "reading event cursor for release-watch") {
		t.Fatalf("stderr = %q, want event cursor read failure", stderr.String())
	}
}

func TestOrderDispatchGraphV2ConvoyReferenceFailsBeforeInstantiate(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	formulaBody := `
formula = "graph-needs-convoy"
version = 1
contract = "graph.v2"
type = "workflow"

[[steps]]
id = "step"
title = "Do work"
description = "Inspect convoy {{convoy_id}}"
`
	if err := os.WriteFile(filepath.Join(dir, "graph-needs-convoy.formula.toml"), []byte(strings.TrimSpace(formulaBody)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := beads.NewMemStore()
	tracking, err := store.Create(beads.Bead{
		Title:  "order:convoy-patrol",
		Labels: []string{"order-run:convoy-patrol", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rec memRecorder
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:         "convoy-patrol",
		Trigger:      "cooldown",
		Interval:     "15m",
		Formula:      "graph-needs-convoy",
		FormulaLayer: dir,
	}}, store, nil, successfulExec, &rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	mad := ad.(*memoryOrderDispatcher)

	mad.dispatchWisp(context.Background(), store, execStoreTarget{}, mad.aa[0], t.TempDir(), tracking.ID, nil)

	all := trackingBeads(t, store, "order-run:convoy-patrol")
	if len(all) != 1 {
		t.Fatalf("tracking beads with order-run label = %d, want only tracking bead", len(all))
	}
	if !slicesContain(all[0].Labels, "wisp-failed") {
		t.Fatalf("tracking bead labels = %v, want wisp-failed", all[0].Labels)
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}
}

func TestOrderDispatchGraphWorkflowWithoutPoolUsesRigStoreScope(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "fixture")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, "rig-order.toml"), []byte(`
formula = "rig-order"
version = 2
contract = "graph.v2"

[[steps]]
id = "work"
title = "Rig work"
metadata = { "gc.run_target" = "worker" }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	maxOne, maxTwo := 1, 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "fixture", Path: rigPath}},
		Agents: []config.Agent{
			{Name: "worker", Dir: "fixture", MaxActiveSessions: &maxTwo},
			{Name: config.ControlDispatcherAgentName, MaxActiveSessions: &maxOne},
			{Name: config.ControlDispatcherAgentName, Dir: "fixture", MaxActiveSessions: &maxOne},
		},
	}
	a := orders.Order{Name: "rig-patrol", Rig: "fixture", Formula: "rig-order", Trigger: "cooldown", Interval: "15m", FormulaLayer: formulaDir}
	store := beads.NewMemStore()
	var rec memRecorder
	dispatchCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var gotTargets []execStoreTarget
	m := &memoryOrderDispatcher{
		aa: []orders.Order{a},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			gotTargets = append(gotTargets, target)
			return store, nil
		},
		cfg:                  cfg,
		cityName:             "test-city",
		cityPath:             cityPath,
		rec:                  &rec,
		stderr:               io.Discard,
		maxDispatchesPerTick: 1,
		dispatchCtx:          dispatchCtx,
		dispatchCancel:       cancel,
	}
	m.dispatch(context.Background(), cityPath, time.Now())
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer drainCancel()
	if !m.drain(drainCtx) {
		t.Fatal("order dispatch did not drain")
	}
	foundRigTarget := false
	for _, gotTarget := range gotTargets {
		if gotTarget.ScopeKind == "rig" && gotTarget.RigName == "fixture" && samePath(gotTarget.ScopeRoot, rigPath) {
			foundRigTarget = true
		}
	}
	if !foundRigTarget {
		t.Fatalf("resolved targets = %+v, want fixture rig store", gotTargets)
	}

	all, err := store.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	var foundWork, foundControl bool
	for _, bead := range all {
		if got := bead.Metadata[beadmeta.RootStoreRefMetadataKey]; got != "rig:fixture" {
			t.Fatalf("%s gc.root_store_ref = %q, want rig:fixture", bead.Title, got)
		}
		if bead.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow {
			if got := bead.Metadata[beadmeta.ScopeKindMetadataKey]; got != "rig" {
				t.Fatalf("workflow root gc.scope_kind = %q, want rig", got)
			}
			if got := bead.Metadata[beadmeta.ScopeRefMetadataKey]; got != "fixture" {
				t.Fatalf("workflow root gc.scope_ref = %q, want fixture", got)
			}
		}
		if bead.Title == "Rig work" {
			if got := bead.Metadata[beadmeta.RoutedToMetadataKey]; got != "fixture/worker" {
				t.Fatalf("work gc.routed_to = %q, want fixture/worker", got)
			}
			foundWork = true
		}
		if bead.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
			if got := bead.Metadata[beadmeta.RoutedToMetadataKey]; got != "fixture/control-dispatcher" {
				t.Fatalf("finalize gc.routed_to = %q, want fixture/control-dispatcher", got)
			}
			foundControl = true
		}
	}
	if !foundWork || !foundControl {
		t.Fatalf("found work=%v control=%v; beads=%+v", foundWork, foundControl, all)
	}
	if !rec.hasType(events.OrderCompleted) || rec.hasType(events.OrderFailed) {
		t.Fatalf("events = %+v, want completed without failure", rec.events)
	}
	if !rec.hasType(events.ExecutionStepDefined) {
		t.Fatalf("events = %+v, want initial execution step-definition snapshot", rec.events)
	}
}

func TestOrderDispatchRigOwnedGraphKeepsOwnerStoreWhenPoolRunsOnAnotherRig(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	cityPath := t.TempDir()
	ownerPath := filepath.Join(cityPath, "owner")
	executorPath := filepath.Join(cityPath, "executor")
	for _, path := range []string{ownerPath, executorPath} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, "cross-rig-order.toml"), []byte(`
formula = "cross-rig-order"
version = 2
contract = "graph.v2"

[[steps]]
id = "work"
title = "Cross-rig work"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	maxOne, maxTwo := 1, 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs: []config.Rig{
			{Name: "owner", Path: ownerPath},
			{Name: "executor", Path: executorPath},
		},
		Agents: []config.Agent{
			{Name: "worker", Dir: "executor", MaxActiveSessions: &maxTwo},
			{Name: config.ControlDispatcherAgentName, MaxActiveSessions: &maxOne},
			{Name: config.ControlDispatcherAgentName, Dir: "owner", MaxActiveSessions: &maxOne},
		},
	}
	a := orders.Order{
		Name:         "cross-rig-patrol",
		Rig:          "owner",
		Formula:      "cross-rig-order",
		Pool:         "executor/worker",
		Trigger:      "cooldown",
		Interval:     "15m",
		FormulaLayer: formulaDir,
	}
	cityStore := beads.NewMemStore()
	ownerStore := beads.NewMemStore()
	executorStore := beads.NewMemStore()
	var rec memRecorder
	dispatchCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &memoryOrderDispatcher{
		aa: []orders.Order{a},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			switch {
			case target.ScopeKind == "city":
				return cityStore, nil
			case target.RigName == "owner":
				return ownerStore, nil
			case target.RigName == "executor":
				return executorStore, nil
			default:
				return nil, fmt.Errorf("unexpected order store target: %+v", target)
			}
		},
		cfg:                  cfg,
		cityName:             "test-city",
		cityPath:             cityPath,
		rec:                  &rec,
		stderr:               io.Discard,
		maxDispatchesPerTick: 1,
		dispatchCtx:          dispatchCtx,
		dispatchCancel:       cancel,
	}
	m.dispatch(context.Background(), cityPath, time.Now())
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer drainCancel()
	if !m.drain(drainCtx) {
		t.Fatal("order dispatch did not drain")
	}

	executorBeads, err := executorStore.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	if len(executorBeads) != 0 {
		t.Fatalf("executor store beads = %+v, want graph to remain in owner store", executorBeads)
	}
	all, err := ownerStore.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	var foundWork, foundControl bool
	for _, bead := range all {
		if got := bead.Metadata[beadmeta.RootStoreRefMetadataKey]; got != "rig:owner" {
			t.Fatalf("%s gc.root_store_ref = %q, want rig:owner", bead.Title, got)
		}
		if bead.Title == "Cross-rig work" {
			if got := bead.Metadata[beadmeta.RoutedToMetadataKey]; got != "executor/worker" {
				t.Fatalf("worker gc.routed_to = %q, want executor/worker", got)
			}
			foundWork = true
		}
		if bead.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
			if got := bead.Metadata[beadmeta.RoutedToMetadataKey]; got != "owner/control-dispatcher" {
				t.Fatalf("finalize gc.routed_to = %q, want owner/control-dispatcher", got)
			}
			if got := bead.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != "executor/worker" {
				t.Fatalf("finalize execution route = %q, want executor/worker", got)
			}
			foundControl = true
		}
	}
	if !foundWork || !foundControl {
		t.Fatalf("found work=%v control=%v; owner beads=%+v", foundWork, foundControl, all)
	}
	if !rec.hasType(events.OrderCompleted) || rec.hasType(events.OrderFailed) {
		t.Fatalf("events = %+v, want completed without failure", rec.events)
	}
}

func TestOrderDispatchMissingRigDispatcherFailsBeforeInstantiate(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "fixture")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, "rig-order.toml"), []byte(`
formula = "rig-order"
version = 2
contract = "graph.v2"

[[steps]]
id = "work"
title = "Rig work"
metadata = { "gc.run_target" = "worker" }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	maxOne, maxTwo := 1, 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "fixture", Path: rigPath}},
		Agents: []config.Agent{
			{Name: "worker", Dir: "fixture", MaxActiveSessions: &maxTwo},
			{Name: config.ControlDispatcherAgentName, MaxActiveSessions: &maxOne},
		},
	}
	a := orders.Order{Name: "rig-patrol", Rig: "fixture", Formula: "rig-order", Trigger: "cooldown", Interval: "15m", FormulaLayer: formulaDir}
	target, err := resolveOrderStoreTarget(cityPath, cfg, a)
	if err != nil {
		t.Fatal(err)
	}
	store := beads.NewMemStore()
	tracking, err := store.Create(beads.Bead{Title: "order:rig-patrol", Labels: []string{"order-run:rig-patrol", labelOrderTracking}})
	if err != nil {
		t.Fatal(err)
	}
	var rec memRecorder
	m := &memoryOrderDispatcher{cfg: cfg, cityName: "test-city", rec: &rec, stderr: io.Discard}
	m.dispatchWisp(context.Background(), store, target, a, cityPath, tracking.ID, nil)

	all, err := store.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != tracking.ID {
		t.Fatalf("open beads = %+v, want only tracking bead", all)
	}
	if !rec.hasType(events.OrderFailed) || rec.hasType(events.OrderCompleted) {
		t.Fatalf("events = %+v, want failed without completed", rec.events)
	}
	if !slicesContain(all[0].Labels, "wisp-failed") {
		t.Fatalf("tracking labels = %v, want wisp-failed", all[0].Labels)
	}
}

func TestApplyOrderRecipeRoutingNoPoolRejectsMissingAndUnknownStepTargets(t *testing.T) {
	cityPath := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityPath, ScopeKind: "city"}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents:    []config.Agent{{Name: config.ControlDispatcherAgentName}},
	}
	for _, tt := range []struct {
		name       string
		runTarget  string
		wantErrSub string
	}{
		{name: "missing", wantErrSub: `has no routing target`},
		{name: "unknown", runTarget: "unknown-worker", wantErrSub: `unknown formulas v2 target "unknown-worker"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			metadata := map[string]string{}
			if tt.runTarget != "" {
				metadata[beadmeta.RunTargetMetadataKey] = tt.runTarget
			}
			recipe := &formula.Recipe{
				Name: "order-graph",
				Steps: []formula.RecipeStep{
					{ID: "order-graph", IsRoot: true, Metadata: map[string]string{
						beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
						beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
					}},
					{ID: "order-graph.work", Title: "Work", Metadata: metadata},
				},
			}
			err := applyOrderRecipeRouting(recipe, "", nil, target, beads.NewMemStore(), "test-city", cityPath, cfg)
			if err == nil || !strings.Contains(err.Error(), tt.wantErrSub) {
				t.Fatalf("applyOrderRecipeRouting error = %v, want %q", err, tt.wantErrSub)
			}
		})
	}
}

func TestOrderDispatchResolvesImportedPackPoolAgainstCityShadow(t *testing.T) {
	cityDir := t.TempDir()
	writeImportedDogOrderFixture(t, cityDir, true)
	cfg, aa := loadImportedDogOrders(t, cityDir)
	store := beads.NewMemStore()
	digest := orders.Order{}
	for _, order := range aa {
		if order.Name == "digest" {
			digest = order
			break
		}
	}
	if digest.Name == "" {
		t.Fatal("missing digest order")
	}
	dispatchCtx, dispatchCancel := context.WithCancel(context.Background())

	m := &memoryOrderDispatcher{
		aa: []orders.Order{digest},
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun:        successfulExec,
		rec:            events.Discard,
		stderr:         &bytes.Buffer{},
		cfg:            cfg,
		dispatchCtx:    dispatchCtx,
		dispatchCancel: dispatchCancel,
	}
	t.Cleanup(func() {
		m.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		m.drain(ctx)
	})

	m.dispatch(context.Background(), cityDir, time.Now())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !m.drain(ctx) {
		t.Fatal("drain timed out waiting for imported-pack dispatch to finish")
	}

	work := workBeadByOrderLabel(t, store, "order-run:digest")
	if got := work.Metadata["gc.routed_to"]; got != "maintenance.dog" {
		t.Fatalf("gc.routed_to = %q, want maintenance.dog", got)
	}
}

func TestOrderDispatchResolvesImportedPackPoolAgainstSiblingImportCollision(t *testing.T) {
	cityDir := t.TempDir()
	writeImportedDogOrderFixture(t, cityDir, false, "gastown")
	cfg, aa := loadImportedDogOrders(t, cityDir)
	store := beads.NewMemStore()
	digest := orders.Order{}
	for _, order := range aa {
		if order.Name == "digest" {
			digest = order
			break
		}
	}
	if digest.Name == "" {
		t.Fatal("missing digest order")
	}
	dispatchCtx, dispatchCancel := context.WithCancel(context.Background())

	m := &memoryOrderDispatcher{
		aa: []orders.Order{digest},
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		execRun:        successfulExec,
		rec:            events.Discard,
		stderr:         &bytes.Buffer{},
		cfg:            cfg,
		dispatchCtx:    dispatchCtx,
		dispatchCancel: dispatchCancel,
	}
	t.Cleanup(func() {
		m.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		m.drain(ctx)
	})

	m.dispatch(context.Background(), cityDir, time.Now())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !m.drain(ctx) {
		t.Fatal("drain timed out waiting for imported-pack dispatch to finish")
	}

	work := workBeadByOrderLabel(t, store, "order-run:digest")
	if got := work.Metadata["gc.routed_to"]; got != "maintenance.dog" {
		t.Fatalf("gc.routed_to = %q, want maintenance.dog", got)
	}
}

func TestDoltPackDogOrdersResolveWithNonGastownMaintenanceBinding(t *testing.T) {
	cityDir := t.TempDir()
	opsDir := filepath.Join(cityDir, "packs", "ops")
	if err := os.MkdirAll(opsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "portable-city"
`)
	writeFile(t, filepath.Join(opsDir, "pack.toml"), `
[pack]
name = "ops"
schema = 2

[[agent]]
name = "dog"
scope = "city"
`)
	doltDir, err := filepath.Abs(filepath.Join("..", "..", "examples", "bd", "dolt"))
	if err != nil {
		t.Fatalf("Abs(examples/bd/dolt): %v", err)
	}
	writeFile(t, filepath.Join(cityDir, "pack.toml"), `
[pack]
name = "portable-city"
schema = 2

[imports.ops]
source = "./packs/ops"

[imports.dolt]
source = "`+doltDir+`"
`)

	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}
	var stderr bytes.Buffer
	aa, err := scanAllOrders(cityDir, cfg, &stderr, "gc order list")
	if err != nil {
		t.Fatalf("scanAllOrders: %v; stderr: %s", err, stderr.String())
	}

	wantExecDogOrders := map[string]string{
		"mol-dog-backup":     "$PACK_DIR/assets/scripts/mol-dog-backup.sh",
		"mol-dog-compactor":  "gc dolt compact",
		"mol-dog-doctor":     "$PACK_DIR/assets/scripts/mol-dog-doctor.sh",
		"mol-dog-phantom-db": "$PACK_DIR/assets/scripts/mol-dog-phantom-db.sh",
	}
	gotExecDogOrders := map[string]bool{}
	const wantFormulaDogOrders = 1
	var gotFormulaDogOrders int
	for _, a := range aa {
		if !strings.HasPrefix(a.Name, "mol-dog-") {
			continue
		}
		if a.Exec != "" {
			wantExec, ok := wantExecDogOrders[a.Name]
			if !ok {
				t.Fatalf("unexpected exec dog order %q", a.Name)
			}
			if a.Pool != "" {
				t.Fatalf("%s exec order pool = %q, want empty", a.Name, a.Pool)
			}
			if a.Exec != wantExec {
				t.Fatalf("%s exec = %q, want %q", a.Name, a.Exec, wantExec)
			}
			const packScriptPrefix = "$PACK_DIR/assets/scripts/"
			if scriptName := strings.TrimPrefix(wantExec, packScriptPrefix); scriptName != wantExec {
				packDir := orderPoolSourceDirHint(a)
				if packDir == "" {
					t.Fatalf("%s pack dir hint is empty for script-backed exec order", a.Name)
				}
				scriptPath := filepath.Join(packDir, "assets", "scripts", scriptName)
				if _, err := os.Stat(scriptPath); err != nil {
					t.Fatalf("%s exec script missing: %v", a.Name, err)
				}
				if _, err := exec.LookPath("bash"); err == nil {
					if out, err := exec.Command("bash", "-n", scriptPath).CombinedOutput(); err != nil {
						t.Fatalf("%s bash -n failed: %v\n%s", a.Name, err, out)
					}
				}
			}
			gotExecDogOrders[a.Name] = true
			continue
		}
		gotFormulaDogOrders++
		if a.Pool != "dog" {
			t.Fatalf("%s pool = %q, want portable bare dog", a.Name, a.Pool)
		}
		got, err := qualifyOrderPool(a, cfg)
		if err != nil {
			t.Fatalf("qualifyOrderPool(%s): %v", a.Name, err)
		}
		if got != "dolt.dog" {
			t.Fatalf("qualifyOrderPool(%s) = %q, want Dolt-local dog", a.Name, got)
		}
	}
	if gotFormulaDogOrders != wantFormulaDogOrders {
		t.Fatalf("Dolt formula-based dog order count = %d, want %d", gotFormulaDogOrders, wantFormulaDogOrders)
	}
	if len(gotExecDogOrders) != len(wantExecDogOrders) {
		t.Fatalf("Dolt exec dog orders = %v, want %v", gotExecDogOrders, wantExecDogOrders)
	}
}

func TestOrderDispatchCooldownNotDue(t *testing.T) {
	store := beads.NewMemStore()

	// Seed a recent order-run bead.
	_, err := store.Create(beads.Bead{
		Title:  "order run",
		Labels: []string{"order-run:test-order"},
	})
	if err != nil {
		t.Fatal(err)
	}

	aa := []orders.Order{{
		Name:     "test-order",
		Trigger:  "cooldown",
		Interval: "1h", // 1 hour — far in the future
		Formula:  "test-formula",
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// Should still have only the seed bead.
	all, _ := store.ListOpen()
	if len(all) != 1 {
		t.Errorf("expected 1 bead (seed only), got %d", len(all))
	}
}

// cooldownEventFallbackOrders returns the single city-level cooldown order the
// event-fallback dispatcher tests share. Pool and FormulaLayer are set so a due
// order genuinely materializes beads — otherwise the "cooldown held" assertion
// below would pass for the wrong reason.
func cooldownEventFallbackOrders() []orders.Order {
	return []orders.Order{{
		Name:         "test-order",
		Trigger:      "cooldown",
		Interval:     "24h",
		Formula:      "test-formula",
		Pool:         "worker",
		FormulaLayer: sharedTestFormulaDir,
	}}
}

// TestOrderDispatchCooldownHonoursEventFallbackAfterBeadPrune pins the wiring
// in memoryOrderDispatcher.dispatch that hands m.ep to
// orders.LastRunFuncWithEventFallback: with every order-run tracking bead
// compacted away, a recent order.fired event must still hold the cooldown
// closed.
func TestOrderDispatchCooldownHonoursEventFallbackAfterBeadPrune(t *testing.T) {
	store := beads.NewMemStore() // no order-run:test-order bead — pruned

	ep := events.NewFake()
	ep.Record(events.Event{
		Type:    events.OrderFired,
		Subject: "test-order", // city-level order: ScopedName() == Name
		Ts:      time.Now().Add(-10 * time.Minute),
	})

	ad := buildOrderDispatcherFromList(cooldownEventFallbackOrders(), store, ep)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if all := trackingBeads(t, store, "order-run:test-order"); len(all) != 0 {
		t.Fatalf("expected no dispatch (event fallback should hold the cooldown), got %d bead(s)", len(all))
	}
}

// TestOrderDispatchCooldownDispatchesWhenEventFallbackIsStale is the negative
// half of the test above: same pruned store and same order, but the only
// order.fired event is older than the interval, so the order must dispatch.
// Without this, a dispatch broken for any unrelated reason would let the
// cooldown-held assertion pass vacuously.
func TestOrderDispatchCooldownDispatchesWhenEventFallbackIsStale(t *testing.T) {
	store := beads.NewMemStore() // no order-run:test-order bead — pruned

	ep := events.NewFake()
	ep.Record(events.Event{
		Type:    events.OrderFired,
		Subject: "test-order",
		Ts:      time.Now().Add(-48 * time.Hour),
	})

	ad := buildOrderDispatcherFromList(cooldownEventFallbackOrders(), store, ep)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if all := trackingBeads(t, store, "order-run:test-order"); len(all) == 0 {
		t.Fatal("expected dispatch (last order.fired is older than the interval), got no beads")
	}
}

// rigCooldownEventFallbackOrders is the rig-scoped sibling of
// cooldownEventFallbackOrders: ScopedName() is "db-health:rig:demo-repo", not
// Name, so the event fallback only works if the dispatcher asks the event bus
// for the scoped subject it recorded.
func rigCooldownEventFallbackOrders() []orders.Order {
	return []orders.Order{{
		Name:         "db-health",
		Trigger:      "cooldown",
		Interval:     "24h",
		Formula:      "mol-db-health",
		Pool:         "polecat",
		Rig:          "demo-repo",
		FormulaLayer: sharedTestFormulaDir,
	}}
}

// TestOrderDispatchRigCooldownHonoursEventFallbackAfterBeadPrune is the
// rig-scoped half of the city-level fallback test above: the order.fired the
// dispatcher records carries Subject: ScopedName(), and the fallback's exact
// Subject match must hold the rig order's cooldown closed on it.
func TestOrderDispatchRigCooldownHonoursEventFallbackAfterBeadPrune(t *testing.T) {
	store := beads.NewMemStore() // no order-run:db-health:rig:demo-repo bead — pruned

	ep := events.NewFake()
	ep.Record(events.Event{
		Type:    events.OrderFired,
		Subject: "db-health:rig:demo-repo",
		Ts:      time.Now().Add(-10 * time.Minute),
	})

	ad := buildOrderDispatcherFromList(rigCooldownEventFallbackOrders(), store, ep)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if all := trackingBeads(t, store, "order-run:db-health:rig:demo-repo"); len(all) != 0 {
		t.Fatalf("expected no dispatch (event fallback should hold the rig order's cooldown), got %d bead(s)", len(all))
	}
}

// TestOrderDispatchRigCooldownIgnoresOtherScopesEventFallback is the negative
// half: a recent order.fired for the same order Name under a different scope —
// the city-level "db-health" and another rig's "db-health:rig:other-repo" —
// must not hold demo-repo's cooldown. Subject is an exact match, so only the
// order's own scoped name can. It also keeps the held case above from passing
// vacuously: the same pruned store and order dispatch when no matching event
// exists.
func TestOrderDispatchRigCooldownIgnoresOtherScopesEventFallback(t *testing.T) {
	store := beads.NewMemStore() // no order-run:db-health:rig:demo-repo bead — pruned

	ep := events.NewFake()
	for _, subject := range []string{"db-health", "db-health:rig:other-repo"} {
		ep.Record(events.Event{
			Type:    events.OrderFired,
			Subject: subject,
			Ts:      time.Now().Add(-10 * time.Minute),
		})
	}

	ad := buildOrderDispatcherFromList(rigCooldownEventFallbackOrders(), store, ep)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if all := trackingBeads(t, store, "order-run:db-health:rig:demo-repo"); len(all) == 0 {
		t.Fatal("expected dispatch (the recent order.fired events belong to other scopes), got no beads")
	}
}

// TestOrderDispatchCityCooldownIgnoresRigScopedEventFallback is the converse of
// the rig-scoped negative test above: a city-level order has ScopedName() ==
// Name, so an order.fired recorded for the same Name under a rig scope
// ("db-health:rig:demo-repo") must not hold its cooldown closed. Subject is an
// exact match, so the rig's event belongs to the rig's order alone. On a pruned
// store a city order's own recent event holds its cooldown closed
// (TestOrderDispatchCooldownHonoursEventFallbackAfterBeadPrune), so dispatching
// here can only come from the Subject mismatch.
func TestOrderDispatchCityCooldownIgnoresRigScopedEventFallback(t *testing.T) {
	store := beads.NewMemStore() // no order-run:db-health bead — pruned

	ep := events.NewFake()
	ep.Record(events.Event{
		Type:    events.OrderFired,
		Subject: "db-health:rig:demo-repo",
		Ts:      time.Now().Add(-10 * time.Minute),
	})

	cityOrders := rigCooldownEventFallbackOrders()
	cityOrders[0].Rig = "" // the same order Name at city scope: ScopedName() == "db-health"

	ad := buildOrderDispatcherFromList(cityOrders, store, ep)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if all := trackingBeads(t, store, "order-run:db-health"); len(all) == 0 {
		t.Fatal("expected dispatch (the recent order.fired belongs to the rig-scoped order), got no beads")
	}
}

type strictOpenWorkListCountingStore struct {
	beads.Store

	strictOpenWorkLists int
}

func (s *strictOpenWorkListCountingStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if strings.HasPrefix(query.Label, "order-run:") && !query.IncludeClosed && query.Limit == 0 {
		s.strictOpenWorkLists++
		return nil, fmt.Errorf("strict open-work scan should only run for due orders")
	}
	return s.Store.List(query)
}

func TestOrderDispatchCooldownNotDueSkipsStrictOpenWorkScan(t *testing.T) {
	store := &strictOpenWorkListCountingStore{Store: beads.NewMemStore()}
	now := time.Date(2026, 6, 3, 4, 40, 0, 0, time.UTC)

	if _, err := store.Create(beads.Bead{
		Title:     "recent run",
		Labels:    []string{"order-run:test-order"},
		CreatedAt: now.Add(-5 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	aa := []orders.Order{{
		Name:     "test-order",
		Trigger:  "cooldown",
		Interval: "1h",
		Exec:     "true",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, successfulExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), now)
	ad.drain(context.Background())

	if store.strictOpenWorkLists != 0 {
		t.Fatalf("strict open-work scans = %d, want 0 for not-due order", store.strictOpenWorkLists)
	}
}

func TestOrderDispatchMultiple(t *testing.T) {
	store := beads.NewMemStore()

	// Seed a recent run for order-b so only order-a is due.
	_, err := store.Create(beads.Bead{
		Title:  "recent run",
		Labels: []string{"order-run:order-b"},
	})
	if err != nil {
		t.Fatal(err)
	}

	aa := []orders.Order{
		{Name: "order-a", Trigger: "cooldown", Interval: "1m", Formula: "formula-a"},
		{Name: "order-b", Trigger: "cooldown", Interval: "1h", Formula: "formula-b"},
	}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// Should have the seed bead + 1 tracking bead for order-a.
	all := trackingBeads(t, store, "order-run:order-a")
	trackingCount := 0
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "order-run:order-a" {
				trackingCount++
			}
		}
	}
	if trackingCount != 1 {
		t.Errorf("expected 1 tracking bead for order-a, got %d", trackingCount)
	}
}

func TestOrderDispatchRespectsMaxDispatchesPerTick(t *testing.T) {
	store := beads.NewMemStore()
	var aa []orders.Order
	for i := 0; i < 5; i++ {
		aa = append(aa, orders.Order{
			Name:     fmt.Sprintf("order-%d", i),
			Trigger:  "cooldown",
			Interval: "1m",
			Exec:     "true",
		})
	}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, func(context.Context, string, string, []string) ([]byte, error) {
		return []byte("ok\n"), nil
	}, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	m := ad.(*memoryOrderDispatcher)
	m.maxDispatchesPerTick = 2

	now := time.Date(2026, 5, 19, 2, 30, 0, 0, time.UTC)
	ad.dispatch(context.Background(), t.TempDir(), now)
	ad.drain(context.Background())

	if got := countOrderTrackingRuns(t, store); got != 2 {
		t.Fatalf("tracking runs after first tick = %d, want 2", got)
	}

	ad.dispatch(context.Background(), t.TempDir(), now.Add(time.Second))
	ad.drain(context.Background())
	if got := countOrderTrackingRuns(t, store); got != 4 {
		t.Fatalf("tracking runs after second tick = %d, want 4", got)
	}
}

// TestOrderDispatchBudgetRotatesAcrossAlwaysDueOrders pins the rotation: a
// budget smaller than the due set must hand every order a turn across
// consecutive ticks rather than replaying the head of the list.
//
// The orders are cooldown, not condition. Condition orders no longer consult
// the budget at all (see TestDispatchFiresDueConditionOrderOutsideTheRotation-
// Budget), so building the corpus out of them would make this pass on the
// first tick and stop measuring the cursor. A 1ms interval against ticks a
// second apart is the always-due shape on the budgeted path.
func TestOrderDispatchBudgetRotatesAcrossAlwaysDueOrders(t *testing.T) {
	store := beads.NewMemStore()
	var aa []orders.Order
	for i := 0; i < 5; i++ {
		aa = append(aa, orders.Order{
			Name:     fmt.Sprintf("cooldown-%d", i),
			Trigger:  "cooldown",
			Interval: "1ms",
			Exec:     "true",
		})
	}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, func(context.Context, string, string, []string) ([]byte, error) {
		return []byte("ok\n"), nil
	}, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	m := ad.(*memoryOrderDispatcher)
	m.maxDispatchesPerTick = 2

	// Anchored to wall clock: a tracking bead's CreatedAt is real time, so a
	// fixed fake 'now' in the past would leave every fired order's cooldown
	// clock reading negative and never due again.
	now := time.Now()
	for i := 0; i < 3; i++ {
		ad.dispatch(context.Background(), t.TempDir(), now.Add(time.Duration(i)*time.Second))
		ad.drain(context.Background())
	}

	for i := 0; i < 5; i++ {
		label := fmt.Sprintf("order-run:cooldown-%d", i)
		if got := len(trackingBeads(t, store, label)); got == 0 {
			t.Fatalf("%s did not dispatch under a rotating budget", label)
		}
	}
}

func countOrderTrackingRuns(t *testing.T, store beads.Store) int {
	t.Helper()
	all, err := store.ListByLabel(labelOrderTracking, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatalf("ListByLabel(%q): %v", labelOrderTracking, err)
	}
	count := 0
	for _, b := range all {
		if strings.HasPrefix(b.Title, "order:") {
			count++
		}
	}
	return count
}

func TestOrderDispatchCachesLastRunBetweenDispatches(t *testing.T) {
	store := &countingListStore{Store: beads.NewMemStore()}

	if _, err := store.Create(beads.Bead{
		Title:  "recent run",
		Type:   "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels: []string{"order-run:test-order"},
	}); err != nil {
		t.Fatal(err)
	}

	aa := []orders.Order{{
		Name:     "test-order",
		Trigger:  "cooldown",
		Interval: "1h",
		Formula:  "test-formula",
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	cityPath := t.TempDir()
	now := time.Now()
	ad.dispatch(context.Background(), cityPath, now)
	if store.includeClosedLists == 0 {
		t.Fatal("first dispatch did not read persisted order history")
	}

	store.reset()
	ad.dispatch(context.Background(), cityPath, now.Add(time.Second))
	if store.includeClosedLists != 0 {
		t.Fatalf("second dispatch performed %d closed-history reads, want cached last-run result", store.includeClosedLists)
	}

	all, _ := store.ListOpen()
	if len(all) != 1 {
		t.Errorf("expected only seed bead, got %d", len(all))
	}
}

func TestOrderDispatchRefreshesCachedLastRunBeforeDueDispatch(t *testing.T) {
	baseStore := &createdAtOverrideStore{Store: beads.NewMemStore()}
	store := &countingListStore{Store: baseStore}
	now := time.Date(2026, 4, 27, 12, 0, 0, 0, time.UTC)

	if _, err := store.Create(beads.Bead{
		Title:     "recent run",
		Type:      "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels:    []string{"order-run:test-order"},
		CreatedAt: now.Add(-30 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	aa := []orders.Order{{
		Name:     "test-order",
		Trigger:  "cooldown",
		Interval: "1h",
		Exec:     "true",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, successfulExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	cityPath := t.TempDir()
	ad.dispatch(context.Background(), cityPath, now)
	if store.includeClosedLists == 0 {
		t.Fatal("first dispatch did not read persisted order history")
	}

	store.reset()
	if _, err := store.Create(beads.Bead{
		Title:     "manual run",
		Type:      "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels:    []string{"order-run:test-order"},
		CreatedAt: now.Add(20 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	ad.dispatch(context.Background(), cityPath, now.Add(31*time.Minute))
	if store.includeClosedLists == 0 {
		t.Fatal("due cached dispatch did not refresh persisted order history")
	}

	all := trackingBeads(t, store, "order-run:test-order")
	if len(all) != 2 {
		t.Fatalf("order-run beads = %d, want only seed plus manual run", len(all))
	}
}

func TestOrderDispatchCachesAutoTrackingBeadCreatedAt(t *testing.T) {
	store := &countingListStore{Store: beads.NewMemStore()}
	now := time.Now()

	aa := []orders.Order{{
		Name:     "test-order",
		Trigger:  "cooldown",
		Interval: "1h",
		Exec:     "true",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, successfulExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	cityPath := t.TempDir()
	ad.dispatch(context.Background(), cityPath, now)
	all := trackingBeads(t, store, "order-run:test-order")
	if len(all) != 1 {
		t.Fatalf("order-run beads after first dispatch = %d, want 1", len(all))
	}

	store.reset()
	ad.dispatch(context.Background(), cityPath, now.Add(time.Second))
	if store.includeClosedLists != 0 {
		t.Fatalf("second dispatch performed %d closed-history reads, want cached tracking bead timestamp", store.includeClosedLists)
	}
	all = trackingBeads(t, store, "order-run:test-order")
	if len(all) != 1 {
		t.Fatalf("order-run beads after second dispatch = %d, want cached cooldown suppression", len(all))
	}
}

// TestOrderDispatchDoesNotReparseConfigPerTick is the ga-237xpr regression
// test: dispatch()'s per-tick store-open must reuse the dispatcher's own
// cached *config.City instead of re-parsing city.toml (and all pack
// includes) on every tick for every scope target. Unlike the other dispatch
// tests in this file, this one drives the REAL storeFn built by
// newMemoryOrderDispatcher rather than buildOrderDispatcherFromListExec's
// fixed-store stub, so the dispatcher's cached cfg actually reaches a store
// open instead of stopping at a stub.
//
// Scope, stated exactly, because a test that overstates its coverage stops
// the next reader from looking: this city declares provider = "file", so it
// covers the dispatcher -> openStoreAtForCityWithConfig -> OpenFileStore
// path and nothing else. It does NOT exercise the exec: or native bd store
// paths. Per-provider coverage of the same config-reuse invariant lives in
// store_rollout_test.go — TestOpenStoreResultWithConfigSkipsLoad for the
// file path and TestOpenStoreResultWithConfigSkipsLoad_ExecProvider for the
// exec: path, which is where the reparse hole actually was.
func TestOrderDispatchDoesNotReparseConfigPerTick(t *testing.T) {
	cityDir := t.TempDir()
	toml := "[workspace]\nname = \"t\"\n\n[beads]\nprovider = \"file\"\n"
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadCityConfig(cityDir, io.Discard)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}

	aa := []orders.Order{{
		Name:     "perf-test-order",
		Trigger:  "cooldown",
		Interval: "1h",
		Exec:     "true",
	}}
	ad := newMemoryOrderDispatcher(nil, aa, cityDir, cfg, events.Discard, io.Discard)

	before := loadCityConfigCalls.Load()
	now := time.Now()
	for i := 0; i < 10; i++ {
		ad.dispatch(context.Background(), cityDir, now.Add(time.Duration(i)*time.Millisecond))
	}
	ad.drain(context.Background())
	if grew := loadCityConfigCalls.Load() - before; grew != 0 {
		t.Fatalf("dispatch() re-parsed city config %d times across 10 ticks; want 0 — every tick's store open must reuse the dispatcher's cached config instead of reloading city.toml from disk", grew)
	}
}

// --- exec order dispatch tests ---

func TestOrderDispatchExecDue(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return []byte("ok\n"), nil
	}

	aa := []orders.Order{{
		Name:     "wasteland-poll",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "$ORDER_DIR/scripts/poll.sh",
		Source:   "/city/orders/wasteland-poll.toml",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, &rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if !ran {
		t.Error("exec runner was not called")
	}

	// Check tracking bead exists with exec label.
	all := trackingBeads(t, store, "order-run:wasteland-poll")
	found := false
	hasExec := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "order-run:wasteland-poll" {
				found = true
			}
			if l == "exec" {
				hasExec = true
			}
		}
	}
	if !found {
		t.Error("tracking bead missing order-run label")
	}
	if !hasExec {
		t.Error("tracking bead missing exec label")
	}

	// Check events.
	if !rec.hasType(events.OrderFired) {
		t.Error("missing order.fired event")
	}
	if !rec.hasType(events.OrderCompleted) {
		t.Error("missing order.completed event")
	}
}

func TestOrderDispatchExecFailure(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer
	tracking, err := store.Create(beads.Bead{
		Title:  "order:fail-exec",
		Labels: []string{"order-run:fail-exec", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		return []byte("error output\n"), fmt.Errorf("exit status 1")
	}

	aa := []orders.Order{{
		Name:     "fail-exec",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "scripts/fail.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	logs := captureCmdOrderLogs(t, func() {
		mad.dispatchExec(context.Background(), orders.NewStore(beads.OrdersStore{Store: store}), execStoreTarget{ScopeRoot: t.TempDir()}, aa[0], t.TempDir(), tracking.ID, nil)
	})

	// Check tracking bead has exec-failed label.
	all := trackingBeads(t, store, "order-run:fail-exec")
	hasFailed := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "exec-failed" {
				hasFailed = true
			}
		}
	}
	if !hasFailed {
		t.Error("tracking bead missing exec-failed label")
	}

	// Check order.failed event.
	if !rec.hasType(events.OrderFailed) {
		t.Error("missing order.failed event")
	}
	if !strings.Contains(logs, "order exec fail-exec failed") {
		t.Fatalf("logs = %q, want exec failure warning", logs)
	}
}

func TestOrderDispatchExecEnvFailureUsesEnvFailureLabel(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer
	tracking, err := store.Create(beads.Bead{
		Title:  "order:pg-env",
		Labels: []string{"order-run:pg-env", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	cityDir := t.TempDir()
	writeUnregisteredBackendMetadata(t, cityDir)
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := orders.Order{Name: "pg-env", Trigger: "cooldown", Interval: "1m", Exec: "true"}
	ad := buildOrderDispatcherFromListExec([]orders.Order{a}, store, nil, successfulExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	logs := captureCmdOrderLogs(t, func() {
		mad.dispatchExec(context.Background(), orders.NewStore(beads.OrdersStore{Store: store}), execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "ct"}, a, cityDir, tracking.ID, nil)
	})

	all := trackingBeads(t, store, "order-run:pg-env")
	if len(all) != 1 {
		t.Fatalf("tracking bead count = %d, want 1", len(all))
	}
	if !slicesContain(all[0].Labels, "exec-env-failed") {
		t.Fatalf("tracking bead labels = %v, want exec-env-failed", all[0].Labels)
	}
	if slicesContain(all[0].Labels, "exec-failed") {
		t.Fatalf("tracking bead labels = %v, want no exec-failed for env-build failure", all[0].Labels)
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}
	combined := logs + "\n" + stderr.String()
	if !strings.Contains(combined, "order exec pg-env env failed") {
		t.Fatalf("logs = %q, want env failure warning", combined)
	}
}

func TestOrderDispatchExecFailureRedactsSecrets(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghs_order_secret")
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer
	tracking, err := store.Create(beads.Bead{
		Title:  "order:leaky-exec",
		Labels: []string{"order-run:leaky-exec", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		return []byte("GITHUB_TOKEN=ghs_order_secret\n--password hunter2\n"), fmt.Errorf("token=ghs_order_secret password=hunter2")
	}

	aa := []orders.Order{{
		Name:     "leaky-exec",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "scripts/fail.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	logs := captureCmdOrderLogs(t, func() {
		mad.dispatchExec(context.Background(), orders.NewStore(beads.OrdersStore{Store: store}), execStoreTarget{ScopeRoot: t.TempDir()}, aa[0], t.TempDir(), tracking.ID, nil)
	})

	combined := logs + "\n" + stderr.String()
	for _, secret := range []string{"ghs_order_secret", "hunter2"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("order exec logs leaked %q:\n%s", secret, combined)
		}
	}
	if !strings.Contains(combined, "[redacted]") {
		t.Fatalf("order exec logs = %q, want redaction marker", combined)
	}
	for _, event := range rec.events {
		if strings.Contains(event.Message, "ghs_order_secret") || strings.Contains(event.Message, "hunter2") {
			t.Fatalf("order failed event leaked secret: %#v", event)
		}
	}
}

// TestOrderDispatchExecFailureRedactsProjectedGitHubToken pins the controller
// dispatch path for the specific tokens projectGitHubTokenExecEnv injects. The
// exec env now projects the controller's ambient GH_TOKEN/GITHUB_TOKEN into
// every exec order, so a failing order that echoes one must have it redacted
// from both the logged output and the OrderFailed event message. The general
// TestOrderDispatchExecFailureRedactsSecrets covers an order-scoped secret;
// this one is scoped to the newly projected GitHub auth keys.
func TestOrderDispatchExecFailureRedactsProjectedGitHubToken(t *testing.T) {
	const secret = "ghp_projectedControllerToken0123456789"
	t.Setenv("GH_TOKEN", secret)
	t.Setenv("GITHUB_TOKEN", secret)
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer
	tracking, err := store.Create(beads.Bead{
		Title:  "order:leaky-exec",
		Labels: []string{"order-run:leaky-exec", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Echo the projected token to combined output and the error, then fail so the
	// controller failure branch redacts both against the projected env.
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		return []byte("GITHUB_TOKEN=" + secret + "\n"), fmt.Errorf("auth failed for token=%s", secret)
	}

	aa := []orders.Order{{
		Name:     "leaky-exec",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "scripts/fail.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	logs := captureCmdOrderLogs(t, func() {
		mad.dispatchExec(context.Background(), orders.NewStore(beads.OrdersStore{Store: store}), execStoreTarget{ScopeRoot: t.TempDir()}, aa[0], t.TempDir(), tracking.ID, nil)
	})

	combined := logs + "\n" + stderr.String()
	if strings.Contains(combined, secret) {
		t.Fatalf("order exec logs leaked projected GitHub token:\n%s", combined)
	}
	if !strings.Contains(combined, "[redacted]") {
		t.Fatalf("order exec logs = %q, want redaction marker", combined)
	}
	sawFailed := false
	for _, event := range rec.events {
		if event.Type == events.OrderFailed {
			sawFailed = true
		}
		if strings.Contains(event.Message, secret) {
			t.Fatalf("order failed event leaked projected GitHub token: %#v", event)
		}
	}
	if !sawFailed {
		t.Fatalf("expected an OrderFailed event; got %#v", rec.events)
	}
}

func TestOrderDispatchFormulaCookFailureLabelsTrackingBead(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder

	aa := []orders.Order{{
		Name:         "fail-formula",
		Trigger:      "cooldown",
		Interval:     "2m",
		Formula:      "missing-formula",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	mad := ad.(*memoryOrderDispatcher)
	mad.rec = &rec

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:fail-formula")
	hasFailed := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "wisp-failed" {
				hasFailed = true
			}
		}
	}
	if !hasFailed {
		t.Error("tracking bead missing wisp-failed label after cook failure")
	}
	if !rec.hasType(events.OrderFailed) {
		t.Error("missing order.failed event")
	}
}

func TestOrderDispatchReportsAllMissingRequiredVarsAtOnce(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder

	formulaDir := t.TempDir()
	writeFile(t, filepath.Join(formulaDir, "order-required-vars.toml"), `
formula = "order-required-vars"
version = 1

[vars.target_id]
description = "Bead being worked on"
required = true

[vars.workspace]
description = "Workspace path"
required = true

[[steps]]
id = "do-work"
title = "Do work for {{target_id}}"
description = "Target: {{target_id}}, workspace: {{workspace}}"
`)

	aa := []orders.Order{{
		Name:         "fail-formula-vars",
		Trigger:      "cooldown",
		Interval:     "2m",
		Formula:      "order-required-vars",
		FormulaLayer: formulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	mad := ad.(*memoryOrderDispatcher)
	mad.rec = &rec

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:fail-formula-vars")
	hasFailed := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "wisp-failed" {
				hasFailed = true
			}
		}
	}
	if !hasFailed {
		t.Error("tracking bead missing wisp-failed label after validation failure")
	}
	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event")
	}

	var failedMessage string
	for _, event := range rec.events {
		if event.Type == events.OrderFailed && event.Subject == "fail-formula-vars" {
			failedMessage = event.Message
			break
		}
	}
	if failedMessage == "" {
		t.Fatal("missing order.failed message for formula validation failure")
	}
	if !strings.Contains(failedMessage, `variable "target_id" is required`) {
		t.Fatalf("order.failed message = %q, want missing target_id reported", failedMessage)
	}
	if !strings.Contains(failedMessage, `variable "workspace" is required`) {
		t.Fatalf("order.failed message = %q, want missing workspace reported", failedMessage)
	}
	if strings.Contains(failedMessage, "bead title contains unresolved variable(s)") {
		t.Fatalf("order.failed message = %q, want consolidated required-var validation instead of title-only failure", failedMessage)
	}
}

func TestOrderDispatchConditionTriggerEnvFailureRecordsOrderFailure(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	cityDir := t.TempDir()
	writeUnregisteredBackendMetadata(t, cityDir)
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}

	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer
	a := orders.Order{Name: "pg-condition", Trigger: "condition", Check: "true", Exec: "true"}
	ad := buildOrderDispatcherFromListExec([]orders.Order{a}, store, nil, successfulExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	now := time.Now()
	mad.dispatch(context.Background(), cityDir, now)
	mad.drain(context.Background())

	if !rec.hasType(events.OrderFailed) {
		t.Fatal("missing order.failed event for trigger env failure")
	}
	rec.mu.Lock()
	eventsSnapshot := append([]events.Event(nil), rec.events...)
	rec.mu.Unlock()
	if len(eventsSnapshot) != 1 {
		t.Fatalf("recorded events = %#v, want one order.failed event", eventsSnapshot)
	}
	if eventsSnapshot[0].Subject != "pg-condition" {
		t.Fatalf("order.failed subject = %q, want pg-condition", eventsSnapshot[0].Subject)
	}
	if !strings.Contains(eventsSnapshot[0].Message, "building trigger env") {
		t.Fatalf("order.failed message = %q, want trigger env context", eventsSnapshot[0].Message)
	}
	all := trackingBeads(t, store, "order-run:pg-condition")
	if len(all) != 1 {
		t.Fatalf("tracking beads = %#v, want one trigger env failure marker", all)
	}
	for _, want := range []string{labelOrderTracking, labelTriggerEnvFailed} {
		if !slicesContain(all[0].Labels, want) {
			t.Fatalf("tracking bead labels = %v, want %s", all[0].Labels, want)
		}
	}

	mad.dispatch(context.Background(), cityDir, now.Add(10*time.Second))
	mad.drain(context.Background())

	rec.mu.Lock()
	eventsSnapshot = append([]events.Event(nil), rec.events...)
	rec.mu.Unlock()
	failedEvents := 0
	for _, event := range eventsSnapshot {
		if event.Type == events.OrderFailed && event.Subject == "pg-condition" {
			failedEvents++
		}
	}
	if failedEvents != 1 {
		t.Fatalf("order.failed count after second dispatch = %d, want 1", failedEvents)
	}
	all = trackingBeads(t, store, "order-run:pg-condition")
	if len(all) != 1 {
		t.Fatalf("tracking beads after second dispatch = %#v, want original failure marker only", all)
	}
}

func TestOrderDispatchTriggerEnvFailuresRespectMaxDispatchesPerTick(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	cityDir := t.TempDir()
	writeUnregisteredBackendMetadata(t, cityDir)
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}

	store := beads.NewMemStore()
	var rec memRecorder
	var aa []orders.Order
	for i := 0; i < 5; i++ {
		aa = append(aa, orders.Order{
			Name:    fmt.Sprintf("pg-condition-%d", i),
			Trigger: "condition",
			Check:   "true",
			Exec:    "true",
		})
	}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, successfulExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.maxDispatchesPerTick = 2

	now := time.Date(2026, 5, 19, 2, 30, 0, 0, time.UTC)
	mad.dispatch(context.Background(), cityDir, now)
	mad.drain(context.Background())

	if got := countOrderTrackingRuns(t, store); got != 2 {
		t.Fatalf("tracking runs after first tick = %d, want 2", got)
	}
	if got := countRecordedOrderFailedEvents(t, &rec); got != 2 {
		t.Fatalf("order.failed events after first tick = %d, want 2", got)
	}

	mad.dispatch(context.Background(), cityDir, now.Add(time.Second))
	mad.drain(context.Background())
	if got := countOrderTrackingRuns(t, store); got != 4 {
		t.Fatalf("tracking runs after second tick = %d, want 4", got)
	}
	if got := countRecordedOrderFailedEvents(t, &rec); got != 4 {
		t.Fatalf("order.failed events after second tick = %d, want 4", got)
	}

	mad.dispatch(context.Background(), cityDir, now.Add(2*time.Second))
	mad.drain(context.Background())
	if got := countOrderTrackingRuns(t, store); got != 5 {
		t.Fatalf("tracking runs after third tick = %d, want 5", got)
	}
	if got := countRecordedOrderFailedEvents(t, &rec); got != 5 {
		t.Fatalf("order.failed events after third tick = %d, want 5", got)
	}
	for i := 0; i < 5; i++ {
		label := fmt.Sprintf("order-run:pg-condition-%d", i)
		if got := len(trackingBeads(t, store, label)); got != 1 {
			t.Fatalf("%s tracking markers = %d, want 1", label, got)
		}
	}
}

func countRecordedOrderFailedEvents(t *testing.T, rec *memRecorder) int {
	t.Helper()

	rec.mu.Lock()
	defer rec.mu.Unlock()

	count := 0
	for _, event := range rec.events {
		if event.Type == events.OrderFailed {
			count++
		}
	}
	return count
}

func TestOrderDispatchTriggerEnvFailureTrackingSuppressesNonConditionBeforeEvaluation(t *testing.T) {
	tests := []struct {
		name          string
		order         orders.Order
		ep            events.Provider
		lastRunOrder  string
		cursorOrder   string
		dispatchAfter time.Duration
	}{
		{
			name:          "cooldown",
			order:         orders.Order{Name: "pg-cooldown", Trigger: "cooldown", Interval: "1s", Exec: "true"},
			lastRunOrder:  "pg-cooldown",
			dispatchAfter: 2 * time.Second,
		},
		{
			name:        "event",
			order:       orders.Order{Name: "pg-event", Trigger: "event", On: events.BeadClosed, Exec: "true"},
			ep:          events.NewFake(),
			cursorOrder: "pg-event",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseStore := beads.NewMemStore()
			if _, err := baseStore.Create(beads.Bead{
				Title:     "order:" + tt.order.Name,
				Labels:    []string{"order-run:" + tt.order.Name, labelOrderTracking, labelTriggerEnvFailed},
				Ephemeral: true,
			}); err != nil {
				t.Fatal(err)
			}
			if fake, ok := tt.ep.(*events.Fake); ok {
				fake.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
			}

			var rec memRecorder
			rec.Record(events.Event{Type: events.OrderFailed, Subject: tt.order.Name, Message: "building trigger env: previous failure"})
			var stderr bytes.Buffer
			store := triggerEvaluationFailStore{
				Store:        baseStore,
				lastRunOrder: tt.lastRunOrder,
				cursorOrder:  tt.cursorOrder,
			}
			ad := buildOrderDispatcherFromListExec([]orders.Order{tt.order}, store, tt.ep, successfulExec, &rec)
			mad := ad.(*memoryOrderDispatcher)
			mad.stderr = &stderr

			mad.dispatch(context.Background(), t.TempDir(), time.Now().Add(tt.dispatchAfter))
			mad.drain(context.Background())

			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want open trigger-env failure to suppress trigger evaluation", stderr.String())
			}
			all := trackingBeads(t, baseStore, "order-run:"+tt.order.Name)
			if len(all) != 1 {
				t.Fatalf("tracking beads after second dispatch = %#v, want original failure marker only", all)
			}
			failedEvents := 0
			rec.mu.Lock()
			eventsSnapshot := append([]events.Event(nil), rec.events...)
			rec.mu.Unlock()
			for _, event := range eventsSnapshot {
				if event.Type == events.OrderFailed && event.Subject == tt.order.Name {
					failedEvents++
				}
			}
			if failedEvents != 1 {
				t.Fatalf("order.failed count after second dispatch = %d, want 1", failedEvents)
			}
		})
	}
}

func TestRedactOrderEnvErrorUsesProcessEnv(t *testing.T) {
	t.Setenv("GC_ORDER_SECRET", "super-secret-token")

	got := redactOrderEnvError(fmt.Errorf("projection leaked super-secret-token"), os.Environ())
	if strings.Contains(got, "super-secret-token") {
		t.Fatalf("redacted error = %q, want secret removed", got)
	}
	if !strings.Contains(got, "projection leaked") {
		t.Fatalf("redacted error = %q, want non-secret context preserved", got)
	}
}

func TestOrderDispatchFormulaLabelFailureLabelsTrackingBead(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer

	aa := []orders.Order{{
		Name:         "fail-label",
		Trigger:      "cooldown",
		Interval:     "2m",
		Formula:      "test-formula",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, selectiveUpdateFailStore{Store: store}, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	mad := ad.(*memoryOrderDispatcher)
	mad.rec = &rec
	mad.stderr = &stderr

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:fail-label")
	hasFailed := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "wisp-failed" {
				hasFailed = true
			}
		}
	}
	if !hasFailed {
		t.Error("tracking bead missing wisp-failed label after label failure")
	}
	if !rec.hasType(events.OrderFailed) {
		t.Error("missing order.failed event")
	}
}

func TestOrderDispatchExecCooldown(t *testing.T) {
	store := beads.NewMemStore()

	// Seed a recent exec run.
	_, err := store.Create(beads.Bead{
		Title:  "order:wasteland-poll",
		Type:   "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels: []string{"order-run:wasteland-poll"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "wasteland-poll",
		Trigger:  "cooldown",
		Interval: "1h",
		Exec:     "scripts/poll.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if ran {
		t.Error("exec should not have run — cooldown not elapsed")
	}
}

func TestOrderDispatchExecOrderDir(t *testing.T) {
	store := beads.NewMemStore()
	var gotEnv []string

	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		gotEnv = env
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "poll",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "$ORDER_DIR/scripts/poll.sh",
		Source:   "/city/orders/poll.toml",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), "/city-root", time.Now())
	ad.drain(context.Background())

	foundDir := false
	foundCity := false
	foundCityPath := false
	foundRuntime := false
	for _, e := range gotEnv {
		if e == "ORDER_DIR=/city/orders" {
			foundDir = true
		}
		if e == "GC_CITY=/city-root" {
			foundCity = true
		}
		if e == "GC_CITY_PATH=/city-root" {
			foundCityPath = true
		}
		if e == "GC_CITY_RUNTIME_DIR=/city-root/.gc/runtime" {
			foundRuntime = true
		}
	}
	if !foundDir {
		t.Errorf("ORDER_DIR not set correctly, got env: %v", gotEnv)
	}
	if !foundCity {
		t.Errorf("GC_CITY not set correctly, got env: %v", gotEnv)
	}
	if !foundCityPath {
		t.Errorf("GC_CITY_PATH not set correctly, got env: %v", gotEnv)
	}
	if !foundRuntime {
		t.Errorf("GC_CITY_RUNTIME_DIR not set correctly, got env: %v", gotEnv)
	}
}

func TestOrderDispatchExecPackDir(t *testing.T) {
	store := beads.NewMemStore()
	var gotEnv []string

	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		gotEnv = env
		return nil, nil
	}

	aa := []orders.Order{{
		Name:         "gate-sweep",
		Trigger:      "cooldown",
		Interval:     "1m",
		Exec:         "$PACK_DIR/scripts/gate-sweep.sh",
		Source:       "/city/packs/maintenance/orders/gate-sweep.toml",
		FormulaLayer: "/city/packs/maintenance/formulas",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), "/city-root", time.Now())
	ad.drain(context.Background())

	foundPackDir := false
	foundAutoDir := false
	foundPackName := false
	foundPackState := false
	for _, e := range gotEnv {
		if e == "PACK_DIR=/city/packs/maintenance" {
			foundPackDir = true
		}
		if e == "ORDER_DIR=/city/packs/maintenance/orders" {
			foundAutoDir = true
		}
		if e == "GC_PACK_NAME=maintenance" {
			foundPackName = true
		}
		if e == "GC_PACK_STATE_DIR=/city-root/.gc/runtime/packs/maintenance" {
			foundPackState = true
		}
	}
	if !foundPackDir {
		t.Errorf("PACK_DIR not set correctly, got env: %v", gotEnv)
	}
	if !foundAutoDir {
		t.Errorf("ORDER_DIR not set correctly, got env: %v", gotEnv)
	}
	if !foundPackName {
		t.Errorf("GC_PACK_NAME not set correctly, got env: %v", gotEnv)
	}
	if !foundPackState {
		t.Errorf("GC_PACK_STATE_DIR not set correctly, got env: %v", gotEnv)
	}
}

func TestOrderDispatchExecManagedDoltPreservesOrderPackStateDir(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := t.TempDir()
	dataDir := filepath.Join(cityDir, ".beads", "dolt")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, "city.toml"), `[workspace]
name = "test-city"
prefix = "ct"
`)
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: managed_city",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"",
	}, "\n"))
	writeFile(t, filepath.Join(cityDir, ".beads", "metadata.json"), `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"ct"}`)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Fatalf("Close listener: %v", err)
		}
	}()
	stateDir := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "dolt-state.json"), fmt.Sprintf(
		`{"running":true,"pid":%d,"port":%d,"data_dir":%q}`,
		os.Getpid(),
		listener.Addr().(*net.TCPAddr).Port,
		dataDir,
	))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:         "gate-sweep",
		Trigger:      "cooldown",
		Interval:     "1m",
		Exec:         "$PACK_DIR/scripts/gate-sweep.sh",
		Source:       filepath.Join(cityDir, "packs", "maintenance", "orders", "gate-sweep.toml"),
		FormulaLayer: filepath.Join(cityDir, "packs", "maintenance", "formulas"),
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	wantPackState := filepath.Join(cityDir, ".gc", "runtime", "packs", "maintenance")
	if got["GC_PACK_STATE_DIR"] != wantPackState {
		t.Fatalf("GC_PACK_STATE_DIR = %q, want order pack state %q; env=%v", got["GC_PACK_STATE_DIR"], wantPackState, got)
	}
	wantDoltState := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt", "dolt-state.json")
	if got["GC_DOLT_STATE_FILE"] != wantDoltState {
		t.Fatalf("GC_DOLT_STATE_FILE = %q, want %q; env=%v", got["GC_DOLT_STATE_FILE"], wantDoltState, got)
	}
}

func TestOrderDispatchExecManagedDoltUsesTrustedCityRuntimeDir(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := t.TempDir()
	dataDir := filepath.Join(cityDir, ".beads", "dolt")
	customRuntimeDir := filepath.Join(t.TempDir(), "runtime-root")
	packStateDir := filepath.Join(customRuntimeDir, "packs", "dolt")
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_CITY_RUNTIME_DIR", customRuntimeDir)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(packStateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, "city.toml"), `[workspace]
name = "test-city"
prefix = "ct"

[beads]
provider = "bd"
`)
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: managed_city",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"",
	}, "\n"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Fatalf("Close listener: %v", err)
		}
	}()
	writeFile(t, filepath.Join(packStateDir, "dolt-state.json"), fmt.Sprintf(
		`{"running":true,"pid":%d,"port":%d,"data_dir":%q}`,
		os.Getpid(),
		listener.Addr().(*net.TCPAddr).Port,
		dataDir,
	))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "dolt-test-cooldown",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo test",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	if got["GC_CITY_RUNTIME_DIR"] != customRuntimeDir {
		t.Fatalf("GC_CITY_RUNTIME_DIR = %q, want %q; env=%v", got["GC_CITY_RUNTIME_DIR"], customRuntimeDir, got)
	}
	wantControlTrace := filepath.Join(customRuntimeDir, "control-dispatcher-trace.log")
	if got["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"] != wantControlTrace {
		t.Fatalf("GC_CONTROL_DISPATCHER_TRACE_DEFAULT = %q, want %q; env=%v", got["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"], wantControlTrace, got)
	}
	wantStateFile := filepath.Join(packStateDir, "dolt-state.json")
	if got["GC_DOLT_STATE_FILE"] != wantStateFile {
		t.Fatalf("GC_DOLT_STATE_FILE = %q, want %q; env=%v", got["GC_DOLT_STATE_FILE"], wantStateFile, got)
	}
}

func TestOrderDispatchExecManagedDoltCoercesInCityRuntimeDirForControlTraceDefault(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := t.TempDir()
	dataDir := filepath.Join(cityDir, ".beads", "dolt")
	unsafeRuntimeDir := filepath.Join(cityDir, "runtime-outside-gc")
	packStateDir := filepath.Join(unsafeRuntimeDir, "packs", "dolt")
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_CITY_RUNTIME_DIR", unsafeRuntimeDir)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(packStateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, "city.toml"), `[workspace]
name = "test-city"
prefix = "ct"

[beads]
provider = "bd"
`)
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: managed_city",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"",
	}, "\n"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Fatalf("Close listener: %v", err)
		}
	}()
	writeFile(t, filepath.Join(packStateDir, "dolt-state.json"), fmt.Sprintf(
		`{"running":true,"pid":%d,"port":%d,"data_dir":%q}`,
		os.Getpid(),
		listener.Addr().(*net.TCPAddr).Port,
		dataDir,
	))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "dolt-test-cooldown",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo test",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	if got["GC_CITY_RUNTIME_DIR"] != unsafeRuntimeDir {
		t.Fatalf("GC_CITY_RUNTIME_DIR = %q, want %q; env=%v", got["GC_CITY_RUNTIME_DIR"], unsafeRuntimeDir, got)
	}
	wantControlTrace := filepath.Join(cityDir, ".gc", "runtime", "control-dispatcher-trace.log")
	if got["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"] != wantControlTrace {
		t.Fatalf("GC_CONTROL_DISPATCHER_TRACE_DEFAULT = %q, want %q; env=%v", got["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"], wantControlTrace, got)
	}
}

func TestOrderDispatchExecPackDirEmpty(t *testing.T) {
	// When FormulaLayer is empty, PACK_DIR should not be in env.
	store := beads.NewMemStore()
	var gotEnv []string

	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		gotEnv = env
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "no-layer",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/test.sh",
		Source:   "/city/orders/no-layer.toml",
		// FormulaLayer intentionally empty.
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), "/city-root", time.Now())
	ad.drain(context.Background())

	for _, e := range gotEnv {
		if strings.HasPrefix(e, "PACK_DIR=") {
			t.Errorf("PACK_DIR should not be set when FormulaLayer is empty, got: %s", e)
		}
		if strings.HasPrefix(e, "GC_PACK_STATE_DIR=") {
			t.Errorf("GC_PACK_STATE_DIR should not be set when FormulaLayer is empty, got: %s", e)
		}
	}
}

func TestOrderDispatchExecRigUsesScopedWorkdirAndStoreEnv(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var gotDir string
	var gotEnv []string

	fakeExec := func(_ context.Context, _, dir string, env []string) ([]byte, error) {
		gotDir = dir
		gotEnv = env
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "poll",
		Rig:      "frontend",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "$ORDER_DIR/scripts/poll.sh",
		Source:   "/city/orders/poll.toml",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	mad := ad.(*memoryOrderDispatcher)
	mad.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city", Prefix: "ct"},
		Rigs: []config.Rig{{
			Name:   "frontend",
			Path:   "frontend",
			Prefix: "fe",
		}},
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	if gotDir != rigDir {
		t.Fatalf("exec dir = %q, want %q", gotDir, rigDir)
	}
	checks := map[string]string{
		"GC_CITY":         cityDir,
		"GC_CITY_PATH":    cityDir,
		"BEADS_DIR":       filepath.Join(rigDir, ".beads"),
		"GC_STORE_ROOT":   rigDir,
		"GC_STORE_SCOPE":  "rig",
		"GC_BEADS_PREFIX": "fe",
		"GC_RIG":          "frontend",
		"GC_RIG_ROOT":     rigDir,
		"ORDER_DIR":       "/city/orders",
	}
	for key, want := range checks {
		entry := key + "=" + want
		if !slicesContain(gotEnv, entry) {
			t.Fatalf("missing %s in env: %v", entry, gotEnv)
		}
	}
}

func TestOrderDispatchExecMarksExternalDoltTargetForManagedLocalOnlyOrders(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := t.TempDir()
	t.Setenv("GC_PACK_STATE_DIR", filepath.Join(t.TempDir(), "poison-pack-state"))
	t.Setenv("GC_DOLT_DATA_DIR", filepath.Join(t.TempDir(), "poison-dolt-data"))
	t.Setenv("GC_DOLT_CONFIG_FILE", filepath.Join(t.TempDir(), "poison-dolt-config.yaml"))
	t.Setenv("GC_DOLT_STATE_FILE", filepath.Join(t.TempDir(), "poison-state.json"))
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: city_canonical",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"dolt.host: external.example.internal",
		"dolt.port: 4406",
		"",
	}, "\n"))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "dolt-test-cooldown",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo test",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	externalRoot := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt", "external-target")
	checks := map[string]string{
		"GC_DOLT_MANAGED_LOCAL": "0",
		"GC_DOLT_HOST":          "external.example.internal",
		"GC_DOLT_PORT":          "4406",
		"GC_DOLT_DATA_DIR":      externalRoot,
		"GC_DOLT_CONFIG_FILE":   filepath.Join(externalRoot, "dolt-config.yaml"),
		"GC_DOLT_STATE_FILE":    filepath.Join(externalRoot, "dolt-state.json"),
	}
	for key, want := range checks {
		if got[key] != want {
			t.Fatalf("%s = %q, want %q; env=%v", key, got[key], want, got)
		}
	}
}

func TestOrderDispatchExecPropagatesManagedDoltLayout(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := normalizePathForCompare(t.TempDir())
	dataDir := normalizePathForCompare(filepath.Join(t.TempDir(), "managed-dolt"))
	configFile := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt", "dolt-config.yaml")
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: managed_city",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"",
	}, "\n"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Fatalf("Close listener: %v", err)
		}
	}()
	port := fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	stateDir := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "dolt-state.json"), fmt.Sprintf(
		`{"running":true,"pid":%d,"port":%s,"data_dir":%q}`,
		os.Getpid(),
		port,
		dataDir,
	))
	t.Setenv("GC_DOLT_DATA_DIR", filepath.Join(t.TempDir(), "poison-dolt-data"))
	t.Setenv("GC_DOLT_CONFIG_FILE", filepath.Join(t.TempDir(), "poison-dolt-config.yaml"))
	t.Setenv("GC_PACK_STATE_DIR", filepath.Join(t.TempDir(), "poison-pack-state"))
	t.Setenv("GC_DOLT_STATE_FILE", filepath.Join(t.TempDir(), "poison-state.json"))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "dolt-test-cooldown",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo test",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	checks := map[string]string{
		"GC_DOLT_MANAGED_LOCAL": "1",
		"GC_DOLT_PORT":          port,
		"GC_DOLT_DATA_DIR":      dataDir,
		"GC_DOLT_CONFIG_FILE":   configFile,
	}
	for key, want := range checks {
		if got[key] != want {
			t.Fatalf("%s = %q, want %q; env=%v", key, got[key], want, got)
		}
	}
}

func TestOrderDispatchExecPropagatesLegacyManagedDoltDataDir(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := normalizePathForCompare(t.TempDir())
	dataDir := normalizePathForCompare(filepath.Join(cityDir, ".gc", "dolt-data"))
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: managed_city",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"",
	}, "\n"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Fatalf("Close listener: %v", err)
		}
	}()
	port := fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	stateDir := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "dolt-state.json"), fmt.Sprintf(
		`{"running":true,"pid":%d,"port":%s,"data_dir":%q}`,
		os.Getpid(),
		port,
		dataDir,
	))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "dolt-test-cooldown",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo test",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	checks := map[string]string{
		"GC_DOLT_MANAGED_LOCAL": "1",
		"GC_DOLT_PORT":          port,
		"GC_DOLT_DATA_DIR":      dataDir,
	}
	for key, want := range checks {
		if got[key] != want {
			t.Fatalf("%s = %q, want %q; env=%v", key, got[key], want, got)
		}
	}
}

func TestOrderDispatchExecIgnoresPublishedRunningDataDirWithUnreachablePort(t *testing.T) {
	store := beads.NewMemStore()
	cityDir := t.TempDir()
	staleDataDir := filepath.Join(t.TempDir(), "stale-published-dolt")
	defaultDataDir := filepath.Join(cityDir, ".beads", "dolt")
	if err := os.MkdirAll(defaultDataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(staleDataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: managed_city",
		"gc.endpoint_status: verified",
		"dolt.auto-start: false",
		"",
	}, "\n"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	port := fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	if err := listener.Close(); err != nil {
		t.Fatalf("Close listener: %v", err)
	}
	stateDir := filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "dolt-state.json"), fmt.Sprintf(
		`{"running":true,"pid":%d,"port":%s,"data_dir":%q}`,
		os.Getpid(),
		port,
		staleDataDir,
	))

	envCh := make(chan []string, 1)
	fakeExec := func(_ context.Context, _, _ string, env []string) ([]byte, error) {
		envCh <- env
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "dolt-test-cooldown",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo test",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	ad.dispatch(context.Background(), cityDir, time.Now())

	got := orderDispatchTestEnv(t, envCh)
	if got["GC_DOLT_DATA_DIR"] != defaultDataDir {
		t.Fatalf("GC_DOLT_DATA_DIR = %q, want default %q; env=%v", got["GC_DOLT_DATA_DIR"], defaultDataDir, got)
	}
}

func TestOrderExecManagedDoltFallbackSkipsInheritedExternalCity(t *testing.T) {
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: city_canonical",
		"gc.endpoint_status: verified",
		"dolt.host: external.example.internal",
		"dolt.port: 4406",
		"",
	}, "\n"))
	writeFile(t, filepath.Join(rigDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: fe",
		"gc.endpoint_origin: inherited_city",
		"gc.endpoint_status: verified",
		"dolt.host: external.example.internal",
		"dolt.port: 4406",
		"",
	}, "\n"))

	env := map[string]string{
		"GC_DOLT_HOST": "external.example.internal",
		"GC_DOLT_PORT": "4406",
	}
	if applyOrderExecManagedDoltFallback(cityDir, rigDir, env, fmt.Errorf("simulated target error")) {
		t.Fatal("managed fallback applied to inherited external city endpoint")
	}
	if env["GC_DOLT_MANAGED_LOCAL"] == "1" {
		t.Fatalf("GC_DOLT_MANAGED_LOCAL = %q, want not managed-local; env=%v", env["GC_DOLT_MANAGED_LOCAL"], env)
	}
}

func TestApplyOrderExecCanonicalDoltEnvClearsProjectedPasswordForExplicitRig(t *testing.T) {
	t.Setenv("GC_DOLT_HOST", "")
	t.Setenv("GC_DOLT_PORT", "")
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cityDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: ct",
		"gc.endpoint_origin: city_canonical",
		"gc.endpoint_status: verified",
		"dolt.host: city-db.example.com",
		"dolt.port: 4406",
		"dolt.user: city-user",
		"",
	}, "\n"))
	writeFile(t, filepath.Join(cityDir, ".beads", ".env"), "BEADS_DOLT_PASSWORD=city-secret\n")
	writeFile(t, filepath.Join(rigDir, ".beads", "config.yaml"), strings.Join([]string{
		"issue_prefix: fe",
		"gc.endpoint_origin: explicit",
		"gc.endpoint_status: verified",
		"dolt.host: rig-db.example.com",
		"dolt.port: 5506",
		"dolt.user: rig-user",
		"",
	}, "\n"))
	credentialsPath := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(credentialsPath, []byte("[rig-db.example.com:5506]\npassword=rig-credentials-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", credentialsPath)

	env := map[string]string{
		"GC_DOLT_HOST":           "city-db.example.com",
		"GC_DOLT_PORT":           "4406",
		"GC_DOLT_PASSWORD":       "city-secret",
		"BEADS_DOLT_PASSWORD":    "city-secret",
		"BEADS_CREDENTIALS_FILE": credentialsPath,
	}
	applyOrderExecCanonicalDoltEnv(cityDir, rigDir, env)
	if got := env["GC_DOLT_HOST"]; got != "rig-db.example.com" {
		t.Fatalf("GC_DOLT_HOST = %q, want %q", got, "rig-db.example.com")
	}
	if got := env["GC_DOLT_PASSWORD"]; got != "rig-credentials-secret" {
		t.Fatalf("GC_DOLT_PASSWORD = %q, want %q", got, "rig-credentials-secret")
	}
	if got := env["BEADS_DOLT_PASSWORD"]; got != "rig-credentials-secret" {
		t.Fatalf("BEADS_DOLT_PASSWORD = %q, want %q", got, "rig-credentials-secret")
	}
}

func TestOrderDispatchExecTimeout(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder

	fakeExec := func(ctx context.Context, _, _ string, _ []string) ([]byte, error) {
		// Simulate a command that blocks until context is canceled.
		<-ctx.Done()
		return nil, ctx.Err()
	}

	aa := []orders.Order{{
		Name:     "slow-exec",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/slow.sh",
		Timeout:  "100ms",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, &rec)

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// Should have failed due to timeout.
	if !rec.hasType(events.OrderFailed) {
		t.Error("missing order.failed event after timeout")
	}
}

// A run its order timeout stopped used to fail with the runner's error alone:
// "context deadline exceeded" from a runner that reports the deadline (the
// production one does), "signal: killed" from one that reports the kill.
// Neither says the order timed out, or after how long. The order.failed event
// and the log now name the timeout, and keep the runner's own error.
func TestOrderDispatchExecTimeoutFailureNamesTheTimeout(t *testing.T) {
	const wantTimeout = "order timeout of 100ms exceeded"
	tests := []struct {
		name string
		// runErr is what the runner returns once the timeout has stopped it.
		runErr  func(ctx context.Context) error
		wantMsg func(t *testing.T, msg string)
	}{
		{
			name:   "runner returns the context error",
			runErr: func(ctx context.Context) error { return ctx.Err() },
			wantMsg: func(t *testing.T, msg string) {
				if !strings.Contains(msg, wantTimeout) || !strings.Contains(msg, "context deadline exceeded") {
					t.Fatalf("order.failed message = %q, want the timeout named and the runner's error kept", msg)
				}
			},
		},
		{
			name:   "runner reports the kill signal",
			runErr: func(context.Context) error { return errors.New("signal: killed") },
			wantMsg: func(t *testing.T, msg string) {
				if !strings.Contains(msg, wantTimeout) || !strings.Contains(msg, "signal: killed") {
					t.Fatalf("order.failed message = %q, want the timeout named and the runner's error kept", msg)
				}
			},
		},
		{
			name:   "runner returns the context cause",
			runErr: context.Cause,
			wantMsg: func(t *testing.T, msg string) {
				if msg != wantTimeout {
					t.Fatalf("order.failed message = %q, want exactly %q (named once)", msg, wantTimeout)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			var rec memRecorder
			var stderr bytes.Buffer
			m := &memoryOrderDispatcher{
				aa: []orders.Order{{
					Name:     "slow-exec",
					Trigger:  "cooldown",
					Interval: "1m",
					Exec:     "scripts/slow.sh",
					Timeout:  "100ms",
				}},
				storeFn: func(_ execStoreTarget) (beads.Store, error) { return store, nil },
				execRun: func(ctx context.Context, _, _ string, _ []string) ([]byte, error) {
					<-ctx.Done()
					return nil, tt.runErr(ctx)
				},
				rec:    &rec,
				stderr: lockedStderr(&stderr),
				cfg:    &config.City{},
			}
			m.dispatch(context.Background(), t.TempDir(), time.Now())
			m.drain(context.Background())

			tt.wantMsg(t, orderFailedMessage(t, &rec, "slow-exec"))
			if !strings.Contains(stderr.String(), wantTimeout) {
				t.Fatalf("dispatch log = %q, want the timeout named", stderr.String())
			}
		})
	}
}

// Only the order's own timeout is reported as one: a run the controller
// cancels (shutdown, config reload) keeps reporting the cancellation.
func TestOrderDispatchExecCanceledFailureDoesNotClaimATimeout(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	started := make(chan struct{})
	dispatchCtx, dispatchCancel := context.WithCancel(context.Background())
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:     "long-exec",
			Trigger:  "cooldown",
			Interval: "1m",
			Exec:     "scripts/long.sh",
			Timeout:  "1h",
		}},
		storeFn: func(_ execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: func(ctx context.Context, _, _ string, _ []string) ([]byte, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		rec:            &rec,
		stderr:         lockedStderr(&bytes.Buffer{}),
		cfg:            &config.City{},
		dispatchCtx:    dispatchCtx,
		dispatchCancel: dispatchCancel,
	}
	m.dispatch(context.Background(), t.TempDir(), time.Now())
	awaitClose(t, started, "exec runner start")
	m.cancel()
	m.drain(context.Background())

	msg := orderFailedMessage(t, &rec, "long-exec")
	if strings.Contains(msg, "order timeout") {
		t.Fatalf("order.failed message = %q, a canceled run must not be reported as a timeout", msg)
	}
	if !strings.Contains(msg, context.Canceled.Error()) {
		t.Fatalf("order.failed message = %q, want the cancellation reported", msg)
	}
}

// stalledGraphApplyStore is a MemStore whose graph apply runs until the
// caller's context ends, as a graph apply against a wedged server does.
type stalledGraphApplyStore struct {
	*beads.MemStore
}

func (s stalledGraphApplyStore) ApplyGraphPlan(ctx context.Context, _ *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) { //nolint:unparam // interface compliance; a stalled apply never produces a result
	<-ctx.Done()
	return nil, ctx.Err()
}

// A formula order's timeout bounds the wisp it writes, and a wisp the timeout
// stops fails the order with the timeout named, the same as an exec order.
func TestOrderDispatchWispTimeoutFailureNamesTheTimeout(t *testing.T) {
	prevGraphApply := molecule.IsGraphApplyEnabled()
	molecule.SetGraphApplyEnabled(true)
	t.Cleanup(func() { molecule.SetGraphApplyEnabled(prevGraphApply) })

	store := stalledGraphApplyStore{MemStore: beads.NewMemStore()}
	var rec memRecorder
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         "slow-wisp",
			Trigger:      "cooldown",
			Interval:     "1m",
			Formula:      "test-formula",
			FormulaLayer: sharedTestFormulaDir,
			Timeout:      "100ms",
		}},
		storeFn: func(_ execStoreTarget) (beads.Store, error) { return store, nil },
		rec:     &rec,
		stderr:  lockedStderr(&bytes.Buffer{}),
		cfg:     &config.City{},
	}
	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	msg := orderFailedMessage(t, &rec, "slow-wisp")
	if !strings.Contains(msg, "order timeout of 100ms exceeded") {
		t.Fatalf("order.failed message = %q, want the order timeout named", msg)
	}
}

// orderFailedMessage returns the message of the last order.failed event rec
// holds for subject, failing the test when there is none.
func orderFailedMessage(t *testing.T, rec *memRecorder, subject string) string {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	msg, found := "", false
	for _, e := range rec.events {
		if e.Type == events.OrderFailed && e.Subject == subject {
			msg, found = e.Message, true
		}
	}
	if !found {
		t.Fatalf("no order.failed event for %s; events = %+v", subject, rec.events)
	}
	return msg
}

func TestShellExecRunnerDoesNotStartWhenContextCanceled(t *testing.T) {
	workDir := t.TempDir()
	markerPath := filepath.Join(workDir, "started")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	command := fmt.Sprintf("printf started > %q; sleep 10", markerPath)
	_, err := shellExecRunner(ctx, command, workDir, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("shellExecRunner() error = %v, want %v", err, context.Canceled)
	}
	if _, err := os.Stat(markerPath); err == nil {
		t.Fatalf("shellExecRunner started command after context cancellation; marker exists at %s", markerPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat marker %s: %v", markerPath, err)
	}
}

func TestShellExecRunnerKillsProcessGroupOnTimeout(t *testing.T) {
	processgrouptest.RequireRealProcessSignals(t)

	workDir := t.TempDir()
	heartbeatPath := filepath.Join(workDir, "heartbeat")
	childPIDPath := filepath.Join(workDir, "child.pid")
	t.Cleanup(func() { processgrouptest.KillFromPIDFile(t, childPIDPath) })
	oldSignalGrace := shellExecSignalGrace
	shellExecSignalGrace = 100 * time.Millisecond
	t.Cleanup(func() { shellExecSignalGrace = oldSignalGrace })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	command := fmt.Sprintf("sh -c 'printf \"%%s\\n\" \"$$\" > %q; trap \"\" TERM; while :; do printf . >> %q; sleep 0.05; done' & wait", childPIDPath, heartbeatPath)
	_, err := shellExecRunner(ctx, command, workDir, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shellExecRunner() error = %v, want %v", err, context.DeadlineExceeded)
	}

	size := processgrouptest.WaitForFileSize(t, heartbeatPath)
	processgrouptest.AssertFileSizeStable(t, heartbeatPath, size, 300*time.Millisecond)
}

func TestShellExecRunnerStopsDescendantsThatLeftItsProcessGroup(t *testing.T) {
	processgrouptest.RequireRealProcessSignals(t)

	workDir := t.TempDir()
	heartbeatPath := filepath.Join(workDir, "heartbeat")
	childPIDPath := filepath.Join(workDir, "child.pid")
	t.Cleanup(func() { processgrouptest.KillFromPIDFile(t, childPIDPath) })
	oldWaitDelay := shellExecPostCancelWaitDelay
	oldSignalGrace := shellExecSignalGrace
	shellExecPostCancelWaitDelay = 100 * time.Millisecond
	shellExecSignalGrace = 100 * time.Millisecond
	t.Cleanup(func() {
		shellExecPostCancelWaitDelay = oldWaitDelay
		shellExecSignalGrace = oldSignalGrace
	})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	// GNU timeout makes itself the leader of a new process group, so what it
	// bounds runs outside the group the runner signals on cancel.
	command := fmt.Sprintf("command -v timeout >/dev/null 2>&1 || { echo no-timeout; exit 0; }; timeout 60 sh -c 'printf \"%%s\\n\" \"$$\" > %q; trap \"\" TERM; while :; do printf . >> %q; sleep 0.05; done'", childPIDPath, heartbeatPath)
	out, err := shellExecRunner(ctx, command, workDir, nil)
	if strings.Contains(string(out), "no-timeout") {
		t.Skip("needs a coreutils timeout on PATH")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shellExecRunner() error = %v, want %v", err, context.DeadlineExceeded)
	}

	size := processgrouptest.WaitForFileSize(t, heartbeatPath)
	processgrouptest.AssertFileSizeStable(t, heartbeatPath, size, 300*time.Millisecond)
}

func TestShellExecRunnerKillsProcessGroupAfterWaitDelay(t *testing.T) {
	processgrouptest.RequireRealProcessSignals(t)

	workDir := t.TempDir()
	heartbeatPath := filepath.Join(workDir, "heartbeat")
	childPIDPath := filepath.Join(workDir, "child.pid")
	t.Cleanup(func() { processgrouptest.KillFromPIDFile(t, childPIDPath) })
	oldWaitDelay := shellExecPostCancelWaitDelay
	oldSignalGrace := shellExecSignalGrace
	shellExecPostCancelWaitDelay = 100 * time.Millisecond
	shellExecSignalGrace = 100 * time.Millisecond
	t.Cleanup(func() {
		shellExecPostCancelWaitDelay = oldWaitDelay
		shellExecSignalGrace = oldSignalGrace
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	command := fmt.Sprintf("sh -c 'printf \"%%s\\n\" \"$$\" > %q; trap \"\" TERM; while :; do printf . >> %q; sleep 0.05; done' &", childPIDPath, heartbeatPath)
	_, err := shellExecRunner(ctx, command, workDir, nil)
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("shellExecRunner() error = %v, want %v", err, exec.ErrWaitDelay)
	}

	size := processgrouptest.WaitForFileSize(t, heartbeatPath)
	processgrouptest.AssertFileSizeStable(t, heartbeatPath, size, 300*time.Millisecond)
}

func TestShellExecRunnerReturnsPartialOutputOnTimeout(t *testing.T) {
	workDir := t.TempDir()
	timeout := 100 * time.Millisecond
	if goruntime.GOOS == "windows" {
		timeout = 5 * time.Second // PowerShell takes most of a second to start
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	output, err := shellExecRunner(ctx, platformCommand("while :; do printf .; sleep 0.01; done", "while ($true) { [Console]::Out.Write('.'); Start-Sleep -Milliseconds 10 }"), workDir, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shellExecRunner() error = %v, want %v", err, context.DeadlineExceeded)
	}
	if !bytes.Contains(output, []byte(".")) {
		t.Fatalf("shellExecRunner() output = %q, want partial command output", string(output))
	}
}

func TestEffectiveTimeout(t *testing.T) {
	tests := []struct {
		name       string
		a          orders.Order
		maxTimeout time.Duration
		want       time.Duration
	}{
		{"exec default", orders.Order{Exec: "x.sh"}, 0, 300 * time.Second},
		{"formula default", orders.Order{Formula: "mol-x"}, 0, 30 * time.Second},
		{"custom timeout", orders.Order{Exec: "x.sh", Timeout: "90s"}, 0, 90 * time.Second},
		{"capped by max", orders.Order{Exec: "x.sh", Timeout: "120s"}, 60 * time.Second, 60 * time.Second},
		{"not capped under max", orders.Order{Exec: "x.sh", Timeout: "30s"}, 60 * time.Second, 30 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := effectiveTimeout(tt.a, tt.maxTimeout)
			if got != tt.want {
				t.Errorf("effectiveTimeout() = %v, want %v", got, tt.want)
			}
		})
	}
}

// --- suspended rig tests ---

func TestOrderDispatchSkipsSuspendedRig(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:         "rig-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Rig:          "demo",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	// Mark the rig as suspended.
	mad := ad.(*memoryOrderDispatcher)
	mad.cfg = &config.City{
		Rigs: []config.Rig{{Name: "demo", Path: "/tmp/demo", SuspendedOnStart: true}},
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// No tracking bead should be created for a suspended rig.
	all := trackingBeads(t, store, "order-run:rig-order:rig:demo")
	if len(all) != 0 {
		t.Errorf("expected 0 tracking beads for suspended rig, got %d", len(all))
	}
}

func TestOrderDispatchSkipsSuspendedRigQualifiedPool(t *testing.T) {
	store := beads.NewMemStore()

	// City-level order with a qualified pool targeting a suspended rig.
	aa := []orders.Order{{
		Name:         "city-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Pool:         "demo/polecat",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	mad := ad.(*memoryOrderDispatcher)
	mad.cfg = &config.City{
		Rigs: []config.Rig{{Name: "demo", Path: "/tmp/demo", SuspendedOnStart: true}},
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:city-order")
	if len(all) != 0 {
		t.Errorf("expected 0 tracking beads for suspended rig pool, got %d", len(all))
	}
}

func TestOrderDispatchAllowsNonSuspendedRig(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:         "rig-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Rig:          "demo",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	// Rig exists but is NOT suspended.
	mad := ad.(*memoryOrderDispatcher)
	mad.cfg = &config.City{
		Rigs: []config.Rig{{Name: "demo", Path: "/tmp/demo", Suspended: false}},
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:rig-order:rig:demo")
	if len(all) == 0 {
		t.Error("expected tracking bead for non-suspended rig")
	}
}

func TestOrderDispatchSkipsCitySuspended(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:         "city-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Pool:         "polecat",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	// Suspend the entire workspace.
	mad := ad.(*memoryOrderDispatcher)
	mad.cfg = &config.City{
		Workspace: config.Workspace{SuspendedOnStart: true},
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:city-order")
	if len(all) != 0 {
		t.Errorf("expected 0 tracking beads for suspended city, got %d", len(all))
	}
}

func TestOrderDispatchSkipsSuspendedRigExec(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:     "exec-order",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "echo hello",
		Rig:      "demo",
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	mad := ad.(*memoryOrderDispatcher)
	mad.cfg = &config.City{
		Rigs: []config.Rig{{Name: "demo", Path: "/tmp/demo", SuspendedOnStart: true}},
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:exec-order:rig:demo")
	if len(all) != 0 {
		t.Errorf("expected 0 tracking beads for exec order on suspended rig, got %d", len(all))
	}
}

func TestOrderRigSuspended(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "active", Path: "/tmp/active", Suspended: false},
			{Name: "frozen", Path: "/tmp/frozen", SuspendedOnStart: true},
		},
	}
	m := &memoryOrderDispatcher{cfg: cfg}

	tests := []struct {
		name string
		a    orders.Order
		want bool
	}{
		{"rig-scoped suspended", orders.Order{Rig: "frozen"}, true},
		{"rig-scoped active", orders.Order{Rig: "active"}, false},
		{"rig-scoped unknown", orders.Order{Rig: "unknown"}, false},
		{"qualified pool suspended", orders.Order{Pool: "frozen/polecat"}, true},
		{"qualified pool active", orders.Order{Pool: "active/polecat"}, false},
		{"unqualified pool", orders.Order{Pool: "polecat"}, false},
		{"cross-rig qualified pool", orders.Order{Rig: "active", Pool: "frozen/polecat"}, true},
		{"no rig no pool", orders.Order{}, false},
		{"nil cfg", orders.Order{Rig: "frozen"}, false}, // handled separately
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := m
			if tt.name == "nil cfg" {
				target = &memoryOrderDispatcher{}
			}
			if got := target.orderRigSuspended(tt.a); got != tt.want {
				t.Errorf("orderRigSuspended() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOrderRigSuspendedFallsBackToOrderRigOnPoolResolutionError(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "frozen", Path: "/tmp/frozen", SuspendedOnStart: true},
		},
		Agents: []config.Agent{
			{Name: "dog", Dir: "frozen", BindingName: "alpha"},
			{Name: "dog", Dir: "frozen", BindingName: "beta"},
		},
	}
	m := &memoryOrderDispatcher{cfg: cfg}

	if got := m.orderRigSuspended(orders.Order{Rig: "frozen", Pool: "dog"}); !got {
		t.Fatal("orderRigSuspended() = false, want true for suspended rig when pool resolution fails")
	}
}

// --- orphaned tracking bead sweep tests (#520) ---

func TestSweepOrphanedOrderTracking_ClosesOpenTrackingBeads(t *testing.T) {
	store := beads.NewMemStore()

	// Create some open ephemeral tracking beads (simulating goroutines killed on restart).
	for _, name := range []string{"dolt-health", "gate-sweep", "beads-health"} {
		_, err := store.Create(beads.Bead{
			Title:     "order:" + name,
			Labels:    []string{"order-run:" + name, labelOrderTracking},
			Ephemeral: true,
		})
		if err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
	}
	_, err := store.Create(beads.Bead{
		Title:  "order:legacy-issues-tier",
		Labels: []string{"order-run:legacy-issues-tier", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(legacy-issues-tier): %v", err)
	}

	// Create one that's already closed (should be left alone).
	b, err := store.Create(beads.Bead{
		Title:     "order:old-sweep",
		Labels:    []string{"order-run:old-sweep", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(old-sweep): %v", err)
	}
	if err := store.Close(b.ID); err != nil {
		t.Fatalf("Close(old-sweep): %v", err)
	}

	// Create a non-tracking bead that happens to be open (should not be touched).
	_, err = store.Create(beads.Bead{
		Title:  "real work",
		Labels: []string{"order-run:dolt-health"},
	})
	if err != nil {
		t.Fatalf("Create(real work): %v", err)
	}

	closed, err := sweepOrphanedOrderTracking(store)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTracking: %v", err)
	}
	if closed != 4 {
		t.Fatalf("closed = %d, want 4", closed)
	}

	// Verify the open tracking beads in both tiers are now closed.
	all := trackingBeads(t, store, labelOrderTracking)
	for _, b := range all {
		if b.Status != "closed" {
			t.Errorf("tracking bead %s (%s) still open", b.ID, b.Title)
		}
	}

	// Verify the non-tracking work bead is still open.
	work, err := store.ListByLabel("order-run:dolt-health", 0)
	if err != nil {
		t.Fatalf("ListByLabel: %v", err)
	}
	for _, b := range work {
		if b.Title == "real work" && b.Status != "open" {
			t.Errorf("non-tracking bead %s should still be open, got %s", b.ID, b.Status)
		}
	}
}

func TestSweepOrphanedOrderTrackingLimit_ClosesAtMostBudget(t *testing.T) {
	store := beads.NewMemStore()

	ids := make([]string, 0, 5)
	for _, name := range []string{"one", "two", "three", "four", "five"} {
		b, err := store.Create(beads.Bead{
			Title:     "order:" + name,
			Labels:    []string{"order-run:" + name, labelOrderTracking},
			Ephemeral: true,
		})
		if err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
		ids = append(ids, b.ID)
	}

	closed, err := sweepOrphanedOrderTrackingLimit(store, 2)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTrackingLimit: %v", err)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2", closed)
	}

	closedCount := 0
	for _, id := range ids {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status == "closed" {
			closedCount++
			if got.Metadata["close_reason"] != orphanedOrderTrackingCloseReason {
				t.Fatalf("close_reason for %s = %q, want %q", id, got.Metadata["close_reason"], orphanedOrderTrackingCloseReason)
			}
		}
	}
	if closedCount != 2 {
		t.Fatalf("closed tracking beads = %d, want 2", closedCount)
	}
}

func TestSweepOrphanedOrderTrackingRetryLimitSpendsRemainingBudget(t *testing.T) {
	inner := beads.NewMemStore()
	for _, name := range []string{"one", "two", "three", "four"} {
		_, err := inner.Create(beads.Bead{
			Title:  "order:" + name,
			Labels: []string{"order-run:" + name, labelOrderTracking},
		})
		if err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
	}

	fs := &closeFailStore{Store: inner, closeN: 1}
	n, err := sweepOrphanedOrderTrackingRetryLimit(fs, 3, time.Millisecond, 2)
	if err == nil {
		t.Fatal("expected error from partial close failure")
	}
	if n != 2 {
		t.Fatalf("n = %d, want 2", n)
	}
	if fs.listCalls != 1 {
		t.Fatalf("order-tracking list calls = %d, want 1 (budget exhaustion should stop retries)", fs.listCalls)
	}
}

func TestSweepOrphanedOrderTracking_NoOrphans(t *testing.T) {
	store := beads.NewMemStore()

	closed, err := sweepOrphanedOrderTracking(store)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTracking: %v", err)
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
}

func TestSweepOrphanedOrderTracking_OnlyClosedBeads(t *testing.T) {
	store := beads.NewMemStore()

	b, err := store.Create(beads.Bead{
		Title:  "order:dolt-health",
		Labels: []string{"order-run:dolt-health", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Close(b.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	closed, err := sweepOrphanedOrderTracking(store)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTracking: %v", err)
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
}

func TestSweepStaleOrderTracking_ClosesOnlyOldOpenTrackingBeads(t *testing.T) {
	store := beads.NewMemStore()

	old, err := store.Create(beads.Bead{
		Title:  "order:old-sweep",
		Labels: []string{"order-run:old-sweep", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(old): %v", err)
	}
	oldEphemeral, err := store.Create(beads.Bead{
		Title:     "order:old-sweep-wisp-tier",
		Labels:    []string{"order-run:old-sweep-wisp-tier", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(old ephemeral): %v", err)
	}
	oldWork, err := store.Create(beads.Bead{
		Title:  "real work",
		Labels: []string{"order-run:old-sweep"},
	})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}

	time.Sleep(150 * time.Millisecond)

	fresh, err := store.Create(beads.Bead{
		Title:  "order:fresh-sweep",
		Labels: []string{"order-run:fresh-sweep", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(fresh): %v", err)
	}

	const expectedClosedTrackingBeads = 2 // issues-tier legacy bead + wisps-tier tracking bead
	closed, err := sweepStaleOrderTracking(store, time.Now(), 100*time.Millisecond, nil, orderTrackingSweepMetadataInitiator)
	if err != nil {
		t.Fatalf("sweepStaleOrderTracking: %v", err)
	}
	if closed != expectedClosedTrackingBeads {
		t.Fatalf("closed = %d, want %d", closed, expectedClosedTrackingBeads)
	}

	gotOld, err := store.Get(old.ID)
	if err != nil {
		t.Fatalf("Get(old): %v", err)
	}
	if gotOld.Status != "closed" {
		t.Fatalf("old tracking status = %s, want closed", gotOld.Status)
	}
	gotOldEphemeral, err := store.Get(oldEphemeral.ID)
	if err != nil {
		t.Fatalf("Get(old ephemeral): %v", err)
	}
	if gotOldEphemeral.Status != "closed" {
		t.Fatalf("old ephemeral tracking status = %s, want closed", gotOldEphemeral.Status)
	}
	gotFresh, err := store.Get(fresh.ID)
	if err != nil {
		t.Fatalf("Get(fresh): %v", err)
	}
	if gotFresh.Status != "open" {
		t.Fatalf("fresh tracking status = %s, want open", gotFresh.Status)
	}
	gotWork, err := store.Get(oldWork.ID)
	if err != nil {
		t.Fatalf("Get(work): %v", err)
	}
	if gotWork.Status != "open" {
		t.Fatalf("non-tracking work status = %s, want open", gotWork.Status)
	}
}

func TestOrderTrackingRetentionPolicyDefaultsToSevenDays(t *testing.T) {
	policy := orderTrackingRetentionPolicyForConfig(&config.City{})

	if policy.deleteAfterClose != 7*24*time.Hour {
		t.Fatalf("deleteAfterClose = %v, want 7d", policy.deleteAfterClose)
	}
	if policy.retainLast != minClosedOrderTrackingRetained {
		t.Fatalf("retainLast = %d, want %d", policy.retainLast, minClosedOrderTrackingRetained)
	}
}

func TestOrderTrackingRetentionPolicyUsesConfiguredDeleteAfterClose(t *testing.T) {
	cfg := &config.City{
		Beads: config.BeadsConfig{
			Policies: map[string]config.BeadPolicyConfig{
				orderTrackingBeadPolicyName: {DeleteAfterClose: "36h"},
			},
		},
	}

	policy := orderTrackingRetentionPolicyForConfig(cfg)

	if policy.deleteAfterClose != 36*time.Hour {
		t.Fatalf("deleteAfterClose = %v, want 36h", policy.deleteAfterClose)
	}
	if policy.retainLast != minClosedOrderTrackingRetained {
		t.Fatalf("retainLast = %d, want %d", policy.retainLast, minClosedOrderTrackingRetained)
	}
}

type orderTrackingRetentionDeleteStore struct {
	*beads.MemStore
	deleteCalls int
}

func (s *orderTrackingRetentionDeleteStore) Delete(id string) error {
	s.deleteCalls++
	return s.MemStore.Delete(id)
}

type orderTrackingRetentionBatchStore struct {
	*orderTrackingRetentionDeleteStore
	batches [][]string
}

func (s *orderTrackingRetentionBatchStore) DeleteBatch(ids []string) error {
	s.batches = append(s.batches, slices.Clone(ids))
	for _, id := range ids {
		if err := s.MemStore.Delete(id); err != nil {
			return err
		}
	}
	return nil
}

func newOrderTrackingRetentionDeleteStore(now time.Time, count int, openRoot string) *orderTrackingRetentionDeleteStore {
	var seed []beads.Bead
	for i := range count {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("alpha-%02d", i),
			Title:     "order:alpha",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:alpha", labelOrderTracking},
			Ephemeral: i%2 == 0,
		})
	}
	if openRoot != "" {
		seed = append(seed, beads.Bead{
			ID: "open-step", Title: "live step", Status: "open", Type: "task",
			CreatedAt: now.Add(-48 * time.Hour), Ephemeral: true,
			Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: openRoot},
		})
	}
	return &orderTrackingRetentionDeleteStore{MemStore: beads.NewMemStoreFrom(100, seed, nil)}
}

func TestOrderTrackingRetentionDeletesExpiredRunsInOneBatch(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	store := &orderTrackingRetentionBatchStore{
		orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+12, ""),
	}
	deleted, _, err := sweepClosedOrderTrackingRetention(store, now, orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}, nil, 0)
	if err != nil || deleted != 12 {
		t.Fatalf("sweep = (%d, %v), want (12, nil)", deleted, err)
	}
	if len(store.batches) != 1 || store.deleteCalls != 0 {
		t.Fatalf("DeleteBatch calls = %d, Delete calls = %d, want 1 and 0", len(store.batches), store.deleteCalls)
	}
	var want []string
	for i := 11; i >= 0; i-- {
		want = append(want, fmt.Sprintf("alpha-%02d", i))
	}
	if !slices.Equal(store.batches[0], want) {
		t.Fatalf("batch = %v, want %v", store.batches[0], want)
	}
	for i := range minClosedOrderTrackingRetained + 12 {
		id := fmt.Sprintf("alpha-%02d", i)
		_, err := store.Get(id)
		if i < 12 && !errors.Is(err, beads.ErrNotFound) || i >= 12 && err != nil {
			t.Fatalf("Get(%q) = %v, want only the latest ten retained", id, err)
		}
	}
}

// retentionKilledStore ends a sweep the way the order's timeout does: the
// process stops in the middle of its stranding checks. It panics on the
// membership read after checksLeft of them.
type retentionKilledStore struct {
	*orderTrackingRetentionBatchStore
	checksLeft int
}

var errRetentionSweepKilled = errors.New("sweep killed")

func (s *retentionKilledStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if _, membership := q.Metadata[beadmeta.RootBeadIDMetadataKey]; membership {
		if s.checksLeft == 0 {
			panic(errRetentionSweepKilled)
		}
		s.checksLeft--
	}
	return s.orderTrackingRetentionBatchStore.List(q)
}

// TestOrderTrackingRetentionDeletesAsItGoes is the progress rule for the
// retention sweep: the expired runs are deleted a chunk at a time as their
// stranding checks clear, not all at once after the last check. The sweep runs
// as an exec order with a timeout; checking every expired run before deleting
// any means a backlog too large to check inside that timeout is never reduced,
// and every later run starts the same checks over while the backlog grows.
func TestOrderTrackingRetentionDeletesAsItGoes(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	// A frozen sweep clock keeps every chunk to its count: on the real clock a
	// stall of a minute under a loaded run would also close one by its span.
	clock := now
	withOrderTrackingRetentionClock(t, &clock)
	policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
	expired := 2*orderTrackingRetentionDeleteChunk + 50

	t.Run("a whole sweep deletes every expired run, a chunk at a time", func(t *testing.T) {
		store := &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+expired, ""),
		}
		deleted, cutShort, err := sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
		if err != nil || deleted != expired || cutShort {
			t.Fatalf("sweep = (%d, cut short %t, %v), want (%d, false, nil)", deleted, cutShort, err, expired)
		}
		var sizes []int
		for _, batch := range store.batches {
			sizes = append(sizes, len(batch))
		}
		if want := []int{orderTrackingRetentionDeleteChunk, orderTrackingRetentionDeleteChunk, 50}; !slices.Equal(sizes, want) {
			t.Fatalf("delete batches = %v, want %v", sizes, want)
		}
		left, err := store.List(beads.ListQuery{Label: labelOrderTracking, IncludeClosed: true, TierMode: beads.TierBoth})
		if err != nil || len(left) != minClosedOrderTrackingRetained {
			t.Fatalf("%d tracking beads left (%v), want the %d latest", len(left), err, minClosedOrderTrackingRetained)
		}
	})

	t.Run("a sweep cut off mid-check keeps what it already deleted", func(t *testing.T) {
		store := &retentionKilledStore{
			orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
				orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+expired, ""),
			},
			// Two full chunks, each checked per run and again as a set, then
			// part of the third.
			checksLeft: 4*orderTrackingRetentionDeleteChunk + 30,
		}
		func() {
			defer func() {
				if err, _ := recover().(error); !errors.Is(err, errRetentionSweepKilled) {
					t.Fatalf("the sweep ended with %v, want it cut off mid-check", err)
				}
			}()
			_, _, _ = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
		}()
		left, err := store.orderTrackingRetentionBatchStore.List(beads.ListQuery{Label: labelOrderTracking, IncludeClosed: true, TierMode: beads.TierBoth})
		if err != nil {
			t.Fatal(err)
		}
		if gone := minClosedOrderTrackingRetained + expired - len(left); gone != 2*orderTrackingRetentionDeleteChunk {
			t.Fatalf("a sweep cut off after two chunks' checks deleted %d run(s), want %d: a backlog it cannot finish checking must still shrink", gone, 2*orderTrackingRetentionDeleteChunk)
		}
	})
}

// orderTrackingRetentionFailSecondBatchStore fails its second DeleteBatch
// call and leaves the store otherwise untouched by it (the first chunk's
// batch, and any chunk before the failing one, still goes through).
type orderTrackingRetentionFailSecondBatchStore struct {
	*orderTrackingRetentionBatchStore
	calls int
}

func (s *orderTrackingRetentionFailSecondBatchStore) DeleteBatch(ids []string) error {
	s.calls++
	if s.calls == 2 {
		return errOrderTrackingRetentionDelete
	}
	return s.orderTrackingRetentionBatchStore.DeleteBatch(ids)
}

// TestOrderTrackingRetentionChunkFailureKeepsEarlierChunks pins that a later
// chunk's delete failure does not undo an earlier chunk's: the sweep reports
// what it had already deleted, not 0. Before chunking, the single batch at
// the end meant any failure reported (0, err) however much had actually
// cleared its stranding checks; main (one delete at the end) still gives
// (0, err) here, since nothing is chunked to survive the failure.
func TestOrderTrackingRetentionChunkFailureKeepsEarlierChunks(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	// A frozen sweep clock keeps every chunk to its count (see
	// TestOrderTrackingRetentionDeletesAsItGoes).
	clock := now
	withOrderTrackingRetentionClock(t, &clock)
	expired := 2*orderTrackingRetentionDeleteChunk + 50
	store := &orderTrackingRetentionFailSecondBatchStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+expired, ""),
		},
	}
	policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
	deleted, _, err := sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
	if deleted != orderTrackingRetentionDeleteChunk || !errors.Is(err, errOrderTrackingRetentionDelete) {
		t.Fatalf("sweep = (%d, %v), want (%d, %v)", deleted, err, orderTrackingRetentionDeleteChunk, errOrderTrackingRetentionDelete)
	}
	if store.calls != 2 {
		t.Fatalf("DeleteBatch calls = %d, want 2 (the second call is the one that fails)", store.calls)
	}
}

// orderTrackingRetentionFakeClockStore advances a shared clock by step every
// time it is listed by gc.root_bead_id (the per-run and per-batch stranding
// reads), so a test can stand in for a membership listing slow enough that
// chunking by count alone would let one chunk's checks run past the sweep's
// own timeout.
type orderTrackingRetentionFakeClockStore struct {
	*orderTrackingRetentionBatchStore
	clock *time.Time
	step  time.Duration
}

func (s *orderTrackingRetentionFakeClockStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if _, membership := q.Metadata[beadmeta.RootBeadIDMetadataKey]; membership {
		*s.clock = s.clock.Add(s.step)
	}
	return s.orderTrackingRetentionBatchStore.List(q)
}

// withOrderTrackingRetentionClock points orderTrackingRetentionNow at clock
// for the duration of a test, restoring it on cleanup.
func withOrderTrackingRetentionClock(t *testing.T, clock *time.Time) {
	t.Helper()
	orig := orderTrackingRetentionNow
	orderTrackingRetentionNow = func() time.Time { return *clock }
	t.Cleanup(func() { orderTrackingRetentionNow = orig })
}

// TestOrderTrackingRetentionChunkSpanBoundsAChunk pins the wall-time half of
// the chunk bound: a membership listing slow enough (about 25s here) fills a
// chunk's time span well before it fills the chunk's count, so a chunk
// bounded by count alone would stall — every chunk's checks would still run
// past the sweep's own timeout before its first delete.
func TestOrderTrackingRetentionChunkSpanBoundsAChunk(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	clock := now
	withOrderTrackingRetentionClock(t, &clock)
	store := &orderTrackingRetentionFakeClockStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+7, ""),
		},
		clock: &clock,
		step:  25 * time.Second,
	}
	policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
	deleted, cutShort, err := sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
	if err != nil || deleted != 7 || cutShort {
		t.Fatalf("sweep = (%d, cut short %t, %v), want (7, false, nil)", deleted, cutShort, err)
	}
	var sizes []int
	for _, batch := range store.batches {
		sizes = append(sizes, len(batch))
	}
	if want := []int{3, 3, 1}; !slices.Equal(sizes, want) {
		t.Fatalf("delete batches = %v, want %v: each chunk's span fills before its count does", sizes, want)
	}
}

// TestOrderTrackingRetentionStopsAtTheCheckBudget pins the check budget: the
// sweep stops checking further candidates once checkUntil has passed,
// reporting what it has deleted so far with a nil error — a budget stop is
// not a failure — and that it was cut short, so the stop can be reported.
func TestOrderTrackingRetentionStopsAtTheCheckBudget(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	clock := now
	withOrderTrackingRetentionClock(t, &clock)
	expired := 7
	store := &orderTrackingRetentionFakeClockStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+expired, ""),
		},
		clock: &clock,
		step:  25 * time.Second,
	}
	policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour, checkUntil: now.Add(160 * time.Second)}
	deleted, cutShort, err := sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
	if err != nil || deleted != 4 || !cutShort {
		t.Fatalf("sweep = (%d, cut short %t, %v), want (4, true, nil)", deleted, cutShort, err)
	}
	left, err := store.List(beads.ListQuery{Label: labelOrderTracking, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatal(err)
	}
	if want := minClosedOrderTrackingRetained + expired - 4; len(left) != want {
		t.Fatalf("%d tracking beads left, want %d (3 left unchecked past the budget)", len(left), want)
	}
}

// orderTrackingRetentionListCountingStore counts List calls so a test can
// assert a store was never read.
type orderTrackingRetentionListCountingStore struct {
	*orderTrackingRetentionBatchStore
	listCalls int
}

func (s *orderTrackingRetentionListCountingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.listCalls++
	return s.orderTrackingRetentionBatchStore.List(q)
}

// TestOrderTrackingRetentionBudgetSpansStores pins that the check budget is
// shared across every store sweepClosedOrderTrackingRetentionAcrossStores
// sweeps, not reset per store: once the budget is spent on the first store,
// the second store is never listed at all, let alone checked. Both stores are
// reported cut short, the one never reached included, and neither counts as
// swept.
func TestOrderTrackingRetentionBudgetSpansStores(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	clock := now
	withOrderTrackingRetentionClock(t, &clock)
	store1 := &orderTrackingRetentionFakeClockStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+7, ""),
		},
		clock: &clock,
		step:  25 * time.Second,
	}
	store2 := &orderTrackingRetentionListCountingStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+5, ""),
		},
	}
	policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour, checkUntil: now.Add(80 * time.Second)}
	result, err := sweepClosedOrderTrackingRetentionAcrossStores([]beads.Store{store1, store2}, now, policy, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if store2.listCalls != 0 {
		t.Fatalf("store2 was listed %d time(s), want 0: the budget spent on store1 must stop the sweep before store2's own read", store2.listCalls)
	}
	if want := []string{"store 1", "store 2"}; !slices.Equal(result.cutShort, want) || result.storesSwept != 0 {
		t.Fatalf("cut short = %v, stores swept = %d, want %v and 0", result.cutShort, result.storesSwept, want)
	}
}

// TestOrderTrackingRetentionPolicyForSweepSetsTheBudget pins that
// orderTrackingRetentionPolicyForSweep is orderTrackingRetentionPolicyForConfig
// plus a checkUntil of the given start plus a positive budget, not a clock
// read inside the policy or the sweep, and that a zero budget sets no limit:
// a sweep-tracking run without --check-budget runs to completion.
func TestOrderTrackingRetentionPolicyForSweepSetsTheBudget(t *testing.T) {
	start := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	policy := orderTrackingRetentionPolicyForSweep(nil, start, 3*time.Minute)
	if want := start.Add(3 * time.Minute); !policy.checkUntil.Equal(want) {
		t.Fatalf("checkUntil = %v, want %v", policy.checkUntil, want)
	}
	plain := orderTrackingRetentionPolicyForConfig(nil)
	if policy.deleteAfterClose != plain.deleteAfterClose || policy.retainLast != plain.retainLast {
		t.Fatalf("policy %+v does not otherwise match orderTrackingRetentionPolicyForConfig %+v", policy, plain)
	}
	if unbudgeted := orderTrackingRetentionPolicyForSweep(nil, start, 0); !unbudgeted.checkUntil.IsZero() {
		t.Fatalf("checkUntil with no budget = %v, want zero (no limit)", unbudgeted.checkUntil)
	}
}

// TestOrderTrackingRetentionBudgetStopBehindLiveRootsIsReported covers a
// protected prefix. Expired runs that still own open steps are retained, and
// every sweep checks them again first, newest first. Once checking them alone
// spends the check budget, a budgeted sweep never reaches the deletable run
// behind them. Every such sweep must report that it was cut short, never read
// as a store fully swept, and a sweep without a budget (the manual command)
// must still reach that run and delete it.
func TestOrderTrackingRetentionBudgetStopBehindLiveRootsIsReported(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	clock := now
	withOrderTrackingRetentionClock(t, &clock)
	// The latest ten runs are retained by count. Of the nine expired ones
	// behind them, alpha-01 to alpha-08 each own an open step; alpha-00, the
	// oldest, is the only deletable run.
	const liveRoots = 8
	inner := newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+liveRoots+1, "")
	var live []string
	for i := 1; i <= liveRoots; i++ {
		root := fmt.Sprintf("alpha-%02d", i)
		step := beads.Bead{Title: "live step", Ephemeral: true, Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root}}
		if _, err := inner.Create(step); err != nil {
			t.Fatalf("Create(step of %s): %v", root, err)
		}
		live = append(live, root)
	}
	store := &orderTrackingRetentionFakeClockStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{orderTrackingRetentionDeleteStore: inner},
		clock:                            &clock,
		step:                             25 * time.Second,
	}
	stores := []beads.Store{store}

	// Checking the eight live runs takes 200s, past a 3-minute budget, on
	// every run.
	for run := 1; run <= 3; run++ {
		policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour, checkUntil: clock.Add(3 * time.Minute)}
		result, err := sweepClosedOrderTrackingRetentionAcrossStores(stores, now, policy, nil, 0)
		if err != nil {
			t.Fatalf("budgeted sweep %d: %v", run, err)
		}
		if result.deleted != 0 || !slices.Equal(result.cutShort, []string{"store 1"}) || result.storesSwept != 0 {
			t.Fatalf("budgeted sweep %d = %+v, want nothing deleted, store 1 reported cut short, and no store swept", run, result)
		}
	}

	result, err := sweepClosedOrderTrackingRetentionAcrossStores(stores, now, orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}, nil, 0)
	if err != nil {
		t.Fatalf("unbudgeted sweep: %v", err)
	}
	if result.deleted != 1 || len(result.cutShort) != 0 || result.storesSwept != 1 {
		t.Fatalf("unbudgeted sweep = %+v, want alpha-00 deleted and the store swept", result)
	}
	if _, err := store.Get("alpha-00"); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get(alpha-00) = %v, want ErrNotFound", err)
	}
	for _, root := range live {
		if _, err := store.Get(root); err != nil {
			t.Fatalf("Get(%s) = %v: a run that owns an open step must survive", root, err)
		}
	}
}

func TestOrderTrackingRetentionBatchKeepsRunWithOpenStep(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			store := &orderTrackingRetentionBatchStore{
				orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+3, "alpha-02"),
			}
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 2)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if err != nil || deleted != 2 {
				t.Fatalf("sweep = (%d, %v), want (2, nil)", deleted, err)
			}
			for _, id := range []string{"alpha-02", "open-step"} {
				if _, err := store.Get(id); err != nil {
					t.Fatalf("Get(%q): %v", id, err)
				}
			}
			for _, id := range []string{"alpha-00", "alpha-01"} {
				if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
					t.Fatalf("Get(%q) = %v, want ErrNotFound", id, err)
				}
			}
		})
	}
}

func TestOrderTrackingRetentionBoundedBatchHonorsLimit(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	store := &orderTrackingRetentionBatchStore{
		orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+4, ""),
	}
	deleted, err := sweepClosedOrderTrackingRetentionBounded(store, now, orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}, nil, 2)
	if err != nil || deleted != 2 {
		t.Fatalf("sweep = (%d, %v), want (2, nil)", deleted, err)
	}
	if len(store.batches) != 1 || store.deleteCalls != 0 {
		t.Fatalf("DeleteBatch calls = %d, Delete calls = %d, want 1 and 0", len(store.batches), store.deleteCalls)
	}
	if want := []string{"alpha-03", "alpha-02"}; !slices.Equal(store.batches[0], want) {
		t.Fatalf("batch = %v, want %v", store.batches[0], want)
	}
	for _, id := range []string{"alpha-00", "alpha-01", "alpha-04"} {
		if _, err := store.Get(id); err != nil {
			t.Fatalf("Get(%q): %v", id, err)
		}
	}
}

var errOrderTrackingRetentionDelete = errors.New("delete refused")

type orderTrackingRetentionFailingBatchStore struct {
	*orderTrackingRetentionDeleteStore
}

func (s *orderTrackingRetentionFailingBatchStore) DeleteBatch(ids []string) error {
	if err := s.MemStore.Delete(ids[0]); err != nil {
		return err
	}
	return errOrderTrackingRetentionDelete
}

type orderTrackingRetentionFailingDeleteStore struct {
	*orderTrackingRetentionDeleteStore
}

func (s *orderTrackingRetentionFailingDeleteStore) Delete(string) error {
	s.deleteCalls++
	return errOrderTrackingRetentionDelete
}

func TestOrderTrackingRetentionBatchFailureCountsNothingDeleted(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			store := &orderTrackingRetentionFailingBatchStore{
				orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+3, ""),
			}
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 3)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if deleted != 0 || !errors.Is(err, errOrderTrackingRetentionDelete) {
				t.Fatalf("sweep = (%d, %v), want (0, %v)", deleted, err, errOrderTrackingRetentionDelete)
			}
			if want := "deleting 3 closed order-tracking beads"; !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q does not name the batch size, want %q", err, want)
			}
		})
	}
}

func TestOrderTrackingRetentionFallbackStopsAtFirstDeleteFailure(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			store := &orderTrackingRetentionFailingDeleteStore{
				orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+3, ""),
			}
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 3)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if deleted != 0 || !errors.Is(err, errOrderTrackingRetentionDelete) {
				t.Fatalf("sweep = (%d, %v), want (0, %v)", deleted, err, errOrderTrackingRetentionDelete)
			}
			if store.deleteCalls != 1 {
				t.Fatalf("Delete calls = %d, want 1 (the first failure stops the batch)", store.deleteCalls)
			}
		})
	}
}

// orderTrackingRetentionLateStepStore seeds an open step under lateRoot right
// after the first gc.root_bead_id query for it (the per-run screen), so only a
// set-level re-check immediately before the batch delete can see it.
type orderTrackingRetentionLateStepStore struct {
	*orderTrackingRetentionBatchStore
	lateRoot    string
	rootQueries int
}

func (s *orderTrackingRetentionLateStepStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	got, err := s.MemStore.List(q)
	if err != nil || q.Metadata[beadmeta.RootBeadIDMetadataKey] != s.lateRoot {
		return got, err
	}
	s.rootQueries++
	if s.rootQueries == 1 {
		if _, cerr := s.Create(beads.Bead{
			Title: "late step", Status: "open", Type: "task", Ephemeral: true,
			Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: s.lateRoot},
		}); cerr != nil {
			return nil, cerr
		}
	}
	return got, nil
}

func TestOrderTrackingRetentionBatchRechecksStrandsBeforeDelete(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			store := &orderTrackingRetentionLateStepStore{
				orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
					orderTrackingRetentionDeleteStore: newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+3, ""),
				},
				lateRoot: "alpha-00",
			}
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 3)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if deleted != 0 || !errors.Is(err, errWorkflowDeleteLiveDescendants) {
				t.Fatalf("sweep = (%d, %v), want (0, %v)", deleted, err, errWorkflowDeleteLiveDescendants)
			}
			if store.rootQueries < 2 {
				t.Fatalf("root-bead-id queries for %s = %d, want the per-run screen and the set-level re-check", store.lateRoot, store.rootQueries)
			}
			if len(store.batches) != 0 || store.deleteCalls != 0 {
				t.Fatalf("DeleteBatch calls = %d, Delete calls = %d, want 0 and 0", len(store.batches), store.deleteCalls)
			}
			for i := range 3 {
				id := fmt.Sprintf("alpha-%02d", i)
				if _, err := store.Get(id); err != nil {
					t.Fatalf("Get(%q): %v, want the expired run kept", id, err)
				}
			}
		})
	}
}

func TestOrderTrackingRetentionFallsBackWithoutBatchDeleter(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			store := newOrderTrackingRetentionDeleteStore(now, minClosedOrderTrackingRetained+2, "")
			if _, ok := any(store).(beads.BatchDeleter); ok {
				t.Fatal("fallback store unexpectedly implements BatchDeleter")
			}
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 2)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if err != nil || deleted != 2 || store.deleteCalls != 2 {
				t.Fatalf("sweep = (%d, %v), Delete calls = %d, want (2, nil) and 2", deleted, err, store.deleteCalls)
			}
			for _, id := range []string{"alpha-00", "alpha-01"} {
				if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
					t.Fatalf("Get(%q) = %v, want ErrNotFound", id, err)
				}
			}
		})
	}
}

// orderTrackingRetentionReadCountStore counts the strand guards' reads per
// bead id: each List by gc.root_bead_id or ParentID, each Get and each DepList.
// The prune's own read of the closed runs filters by label and isn't counted.
type orderTrackingRetentionReadCountStore struct {
	*orderTrackingRetentionBatchStore
	strandReads map[string]int
}

func (s *orderTrackingRetentionReadCountStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if id := q.Metadata[beadmeta.RootBeadIDMetadataKey]; id != "" {
		s.strandReads[id]++
	}
	if q.ParentID != "" {
		s.strandReads[q.ParentID]++
	}
	return s.MemStore.List(q)
}

func (s *orderTrackingRetentionReadCountStore) Get(id string) (beads.Bead, error) {
	s.strandReads[id]++
	return s.MemStore.Get(id)
}

func (s *orderTrackingRetentionReadCountStore) DepList(id, direction string) ([]beads.Dep, error) {
	s.strandReads[id]++
	return s.MemStore.DepList(id, direction)
}

// newOrderTrackingRetentionOutcomeStore seeds closed runs alpha-00 (oldest)
// upward, run i stamped with outcomes[i] (none past the list's end), and an
// open step under openRoot when it isn't empty.
func newOrderTrackingRetentionOutcomeStore(now time.Time, count int, outcomes []string, openRoot string) *orderTrackingRetentionReadCountStore {
	var seed []beads.Bead
	for i := range count {
		labels := []string{"order-run:alpha", labelOrderTracking}
		if i < len(outcomes) {
			labels = append(labels, outcomes[i])
		}
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("alpha-%02d", i),
			Title:     "order:alpha",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
			Labels:    labels,
			Ephemeral: i%2 == 0,
		})
	}
	if openRoot != "" {
		seed = append(seed, beads.Bead{
			ID: "open-step", Title: "live step", Status: "open", Type: "task",
			CreatedAt: now.Add(-48 * time.Hour), Ephemeral: true,
			Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: openRoot},
		})
	}
	return &orderTrackingRetentionReadCountStore{
		orderTrackingRetentionBatchStore: &orderTrackingRetentionBatchStore{
			orderTrackingRetentionDeleteStore: &orderTrackingRetentionDeleteStore{MemStore: beads.NewMemStoreFrom(100, seed, nil)},
		},
		strandReads: map[string]int{},
	}
}

// An exec run owns no workflow, so the prune deletes expired exec runs without
// the strand guards' reads, which cost about six bd calls a run.
func TestOrderTrackingRetentionClearsExecRunsWithoutStrandReads(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			outcomes := []string{"exec", "exec-failed", "exec-env-failed", "exec", "exec-failed", "exec"}
			store := newOrderTrackingRetentionOutcomeStore(now, minClosedOrderTrackingRetained+len(outcomes), outcomes, "")
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 100)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if err != nil || deleted != len(outcomes) {
				t.Fatalf("sweep = (%d, %v), want (%d, nil)", deleted, err, len(outcomes))
			}
			if len(store.strandReads) != 0 {
				t.Fatalf("strand-guard reads = %v, want none for exec runs", store.strandReads)
			}
			if len(store.batches) != 1 || len(store.batches[0]) != len(outcomes) {
				t.Fatalf("DeleteBatch calls = %v, want one of %d", store.batches, len(outcomes))
			}
		})
	}
}

// Every other run keeps both guards: a wisp run that still owns an open step
// stays, and one that owns none is deleted with the exec runs.
func TestOrderTrackingRetentionStillGuardsNonExecRuns(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	for _, bounded := range []bool{false, true} {
		t.Run(fmt.Sprintf("bounded=%t", bounded), func(t *testing.T) {
			outcomes := []string{"exec", "wisp", "wisp", "exec-failed"}
			store := newOrderTrackingRetentionOutcomeStore(now, minClosedOrderTrackingRetained+len(outcomes), outcomes, "alpha-02")
			policy := orderTrackingRetentionPolicy{deleteAfterClose: 24 * time.Hour}
			var deleted int
			var err error
			if bounded {
				deleted, err = sweepClosedOrderTrackingRetentionBounded(store, now, policy, nil, 100)
			} else {
				deleted, _, err = sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			}
			if err != nil || deleted != 3 {
				t.Fatalf("sweep = (%d, %v), want (3, nil)", deleted, err)
			}
			for id := range store.strandReads {
				if id != "alpha-01" && id != "alpha-02" {
					t.Fatalf("strand-guard reads = %v, want reads only for the wisp runs", store.strandReads)
				}
			}
			if store.strandReads["alpha-01"] == 0 || store.strandReads["alpha-02"] == 0 {
				t.Fatalf("strand-guard reads = %v, want both wisp runs checked", store.strandReads)
			}
			for _, id := range []string{"alpha-02", "open-step"} {
				if _, err := store.MemStore.Get(id); err != nil {
					t.Fatalf("Get(%q): %v, want it kept", id, err)
				}
			}
			for _, id := range []string{"alpha-00", "alpha-01", "alpha-03"} {
				if _, err := store.MemStore.Get(id); !errors.Is(err, beads.ErrNotFound) {
					t.Fatalf("Get(%q) = %v, want ErrNotFound", id, err)
				}
			}
		})
	}
}

func TestSweepClosedOrderTrackingRetentionKeepsLatestTenPerOrderAcrossTiers(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	beadTime := now.Add(-48 * time.Hour)
	seed := make([]beads.Bead, 0, 36)
	for i := 0; i < 12; i++ {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("alpha-%02d", i),
			Title:     "order:alpha",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime.Add(time.Duration(i) * time.Minute),
			Labels:    []string{"order-run:alpha", labelOrderTracking},
			Ephemeral: i%2 == 0,
		})
	}
	for i := 0; i < 9; i++ {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("beta-%02d", i),
			Title:     "order:beta",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime.Add(time.Duration(i) * time.Minute),
			Labels:    []string{"order-run:beta", labelOrderTracking},
			Ephemeral: i%2 == 0,
		})
	}
	for i := 0; i < 12; i++ {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("fresh-%02d", i),
			Title:     "order:fresh",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-time.Hour).Add(time.Duration(i) * time.Minute),
			Labels:    []string{"order-run:fresh", labelOrderTracking},
			Ephemeral: i%2 == 0,
		})
	}
	seed = append(seed,
		beads.Bead{
			ID:        "open-old",
			Title:     "order:alpha",
			Status:    "open",
			Type:      "task",
			CreatedAt: beadTime,
			Labels:    []string{"order-run:alpha", labelOrderTracking},
			Ephemeral: true,
		},
		beads.Bead{
			ID:        "unscoped-old",
			Title:     "tracking without order scope",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime,
			Labels:    []string{labelOrderTracking},
			Ephemeral: true,
		},
		beads.Bead{
			ID:        "title-only-old",
			Title:     "order:title-only",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime,
			Labels:    []string{labelOrderTracking},
			Ephemeral: true,
		},
	)
	store := beads.NewMemStoreFrom(100, seed, nil)

	deleted, _, err := sweepClosedOrderTrackingRetention(store, now, orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}, nil, 0)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetention: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}

	for _, id := range []string{"alpha-00", "alpha-01"} {
		if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
			t.Fatalf("Get(%s) err = %v, want ErrNotFound", id, err)
		}
	}
	for _, prefixAndCount := range []struct {
		prefix string
		start  int
		end    int
	}{
		{prefix: "alpha", start: 2, end: 12},
		{prefix: "beta", start: 0, end: 9},
		{prefix: "fresh", start: 0, end: 12},
	} {
		for i := prefixAndCount.start; i < prefixAndCount.end; i++ {
			id := fmt.Sprintf("%s-%02d", prefixAndCount.prefix, i)
			if _, err := store.Get(id); err != nil {
				t.Fatalf("%s should be preserved: %v", id, err)
			}
		}
	}
	for _, id := range []string{"open-old", "unscoped-old", "title-only-old"} {
		if _, err := store.Get(id); err != nil {
			t.Fatalf("%s should be preserved: %v", id, err)
		}
	}
}

// TestSweepClosedOrderTrackingRetentionRetainsRootsThatStillOwnOpenSteps is the
// ga-ejwo1q regression: the retention prune deleted an expired CLOSED tracking
// root without looking at its descendants, leaving live steps rootless. A
// rootless step is unworkable by construction — it can only fail
// an out-of-vocabulary failure class and mail an escalation — so the prune manufactured noise
// out of live work (ga-033u0e).
//
// The guard is descendant-state-sensitive, not a blanket "never delete a root":
// alpha-00 owns an OPEN step and is retained, while alpha-01 owns only a CLOSED
// step and still prunes on the same sweep.
func TestSweepClosedOrderTrackingRetentionRetainsRootsThatStillOwnOpenSteps(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	beadTime := now.Add(-48 * time.Hour)
	seed := make([]beads.Bead, 0, 14)
	for i := 0; i < 12; i++ {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("alpha-%02d", i),
			Title:     "order:alpha",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime.Add(time.Duration(i) * time.Minute),
			Labels:    []string{"order-run:alpha", labelOrderTracking},
		})
	}
	seed = append(seed,
		beads.Bead{
			ID: "alpha-00-step", Title: "live step", Status: "open", Type: "task",
			CreatedAt: beadTime, Ephemeral: true,
			Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "alpha-00"},
		},
		beads.Bead{
			ID: "alpha-01-step", Title: "finished step", Status: "closed", Type: "task",
			CreatedAt: beadTime, Ephemeral: true,
			Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "alpha-01"},
		},
	)
	store := beads.NewMemStoreFrom(100, seed, nil)

	var (
		deleted int
		err     error
	)
	logOutput := captureWispGCLog(t, func() {
		deleted, _, err = sweepClosedOrderTrackingRetention(store, now, orderTrackingRetentionPolicy{
			deleteAfterClose: 24 * time.Hour,
			retainLast:       minClosedOrderTrackingRetained,
		}, nil, 0)
	})
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetention: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (alpha-01 only; alpha-00 still owns an open step)", deleted)
	}
	// A retained root is only actionable if the log says WHICH root: a count
	// alone leaves the operator to re-derive it from the store.
	if !strings.Contains(logOutput, "alpha-00") {
		t.Fatalf("retention log = %q, want the retained root alpha-00 named", logOutput)
	}
	if strings.Contains(logOutput, "alpha-01") {
		t.Fatalf("retention log = %q, names alpha-01, which was pruned, not retained", logOutput)
	}

	// Assert the ROOT/STEP PAIR, not just the root's survival: the defect is
	// the step outliving its root, so read the step's own pointer back and
	// require it to still resolve.
	step, err := store.Get("alpha-00-step")
	if err != nil {
		t.Fatalf("open step must not be deleted: %v", err)
	}
	if _, err := store.Get(step.Metadata[beadmeta.RootBeadIDMetadataKey]); err != nil {
		t.Fatalf("open step left rootless — this is the ga-ejwo1q defect: %v", err)
	}

	if _, err := store.Get("alpha-01"); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("alpha-01 owns only closed steps and must still prune: err = %v", err)
	}
}

func TestSweepClosedOrderTrackingRetentionBoundedRetainsRootsThatStillOwnOpenSteps(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	beadTime := now.Add(-48 * time.Hour)
	seed := make([]beads.Bead, 0, 14)
	for i := 0; i < 12; i++ {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("alpha-%02d", i),
			Title:     "order:alpha",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime.Add(time.Duration(i) * time.Minute),
			Labels:    []string{"order-run:alpha", labelOrderTracking},
		})
	}
	seed = append(seed, beads.Bead{
		ID: "alpha-00-step", Title: "live step", Status: "open", Type: "task",
		CreatedAt: beadTime, Ephemeral: true,
		Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "alpha-00"},
	})
	store := beads.NewMemStoreFrom(100, seed, nil)

	deleted, err := sweepClosedOrderTrackingRetentionBounded(store, now, orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}, nil, 10)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetentionBounded: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (alpha-01 only)", deleted)
	}
	if _, err := store.Get("alpha-00"); err != nil {
		t.Fatalf("alpha-00 owns an open step and must be retained: %v", err)
	}
	if _, err := store.Get("alpha-00-step"); err != nil {
		t.Fatalf("open step must not be stranded: %v", err)
	}
}

func TestSweepClosedOrderTrackingRetentionPrunesLegacyUnscopedTracking(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	beadTime := now.Add(-48 * time.Hour)
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+2)
	for i := range minClosedOrderTrackingRetained + 2 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("legacy-%02d", i),
			Title:     "legacy tracking bead",
			Status:    "closed",
			Type:      "task",
			CreatedAt: beadTime.Add(time.Duration(i) * time.Minute),
			Labels:    []string{labelOrderTracking},
			Ephemeral: i%2 == 0,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	deleted, _, err := sweepClosedOrderTrackingRetention(store, now, orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}, nil, 0)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetention: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	for _, id := range []string{"legacy-00", "legacy-01"} {
		if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
			t.Fatalf("Get(%s) err = %v, want ErrNotFound", id, err)
		}
	}
	for i := 2; i < minClosedOrderTrackingRetained+2; i++ {
		id := fmt.Sprintf("legacy-%02d", i)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("%s should be preserved by legacy retain floor: %v", id, err)
		}
	}
}

func TestSweepClosedOrderTrackingRetentionRanksLatestByClosedReferenceTime(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+2)
	for i := range minClosedOrderTrackingRetained + 2 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("ranked-%02d", i),
			Title:     "order:ranked",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-72*time.Hour + time.Duration(i)*time.Minute),
			UpdatedAt: now.Add(-72*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:ranked", labelOrderTracking},
			Ephemeral: i%2 == 0,
		})
	}
	seed[0].UpdatedAt = now.Add(-25 * time.Hour)
	store := beads.NewMemStoreFrom(100, seed, nil)

	deleted, _, err := sweepClosedOrderTrackingRetention(store, now, orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}, nil, 0)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetention: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	if _, err := store.Get("ranked-00"); err != nil {
		t.Fatalf("ranked-00 should be preserved as a recent close: %v", err)
	}
	for _, id := range []string{"ranked-01", "ranked-02"} {
		if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
			t.Fatalf("Get(%s) err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestSweepClosedOrderTrackingRetentionAcrossStoresTracksSuccessfulStores(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+1)
	for i := range minClosedOrderTrackingRetained + 1 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("failed-%02d", i),
			Title:     "order:failed",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:failed", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := &failingDeleteStore{
		MemStore: beads.NewMemStoreFrom(100, seed, nil),
		failID:   "failed-00",
	}

	result, err := sweepClosedOrderTrackingRetentionAcrossStores([]beads.Store{store}, now, orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}, nil, 0)
	if err == nil {
		t.Fatal("sweepClosedOrderTrackingRetentionAcrossStores err = nil, want delete failure")
	}
	if result.storesSwept != 0 {
		t.Fatalf("storesSwept = %d, want 0 when retention prune failed", result.storesSwept)
	}
	if result.deleted != 0 {
		t.Fatalf("deleted = %d, want 0 after failed delete", result.deleted)
	}
}

func TestSweepClosedOrderTrackingRetentionDeletesForAnyConfiguredStorageTarget(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	storages := []string{
		config.BeadStorageHistory,
		config.BeadStorageNoHistory,
		config.BeadStorageEphemeral,
	}

	for _, storage := range storages {
		t.Run(storage, func(t *testing.T) {
			cfg := &config.City{
				Beads: config.BeadsConfig{
					Policies: map[string]config.BeadPolicyConfig{
						orderTrackingBeadPolicyName: {
							Storage:          storage,
							DeleteAfterClose: "1h",
						},
					},
				},
			}
			policy := orderTrackingRetentionPolicyForConfig(cfg)
			seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+2)
			for i := range minClosedOrderTrackingRetained + 2 {
				seed = append(seed, beads.Bead{
					ID:        fmt.Sprintf("%s-%02d", storage, i),
					Title:     "order:" + storage,
					Status:    "closed",
					Type:      "task",
					CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
					Labels:    []string{"order-run:" + storage, labelOrderTracking},
					Ephemeral: storage == config.BeadStorageEphemeral,
				})
			}
			store := beads.NewMemStoreFrom(100, seed, nil)

			deleted, _, err := sweepClosedOrderTrackingRetention(store, now, policy, nil, 0)
			if err != nil {
				t.Fatalf("sweepClosedOrderTrackingRetention: %v", err)
			}
			if deleted != 2 {
				t.Fatalf("deleted = %d, want 2", deleted)
			}
			for _, id := range []string{fmt.Sprintf("%s-00", storage), fmt.Sprintf("%s-01", storage)} {
				if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
					t.Fatalf("Get(%s) err = %v, want ErrNotFound", id, err)
				}
			}
			remaining, err := store.List(beads.ListQuery{
				Status:   "closed",
				Label:    labelOrderTracking,
				TierMode: beads.TierBoth,
			})
			if err != nil {
				t.Fatalf("List(remaining): %v", err)
			}
			if len(remaining) != minClosedOrderTrackingRetained {
				t.Fatalf("remaining = %d, want %d", len(remaining), minClosedOrderTrackingRetained)
			}
		})
	}
}

type noopCloseAllStore struct {
	beads.Store
	closeCalls int
}

func (s *noopCloseAllStore) CloseAll(_ []string, _ map[string]string) (int, error) {
	s.closeCalls++
	return 1, nil
}

func TestCloseOrderTrackingBeadErrorsWhenVerificationStillOpen(t *testing.T) {
	base := beads.NewMemStore()
	tracking, err := base.Create(beads.Bead{
		Title:     "order:stuck",
		Labels:    []string{"order-run:stuck", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(tracking): %v", err)
	}
	store := &noopCloseAllStore{Store: base}

	err = closeOrderTrackingBead(context.Background(), store, tracking.ID, completedOrderTrackingCloseReason)
	if err == nil {
		t.Fatal("closeOrderTrackingBead err = nil, want read-after-close verification error")
	}
	if !strings.Contains(err.Error(), tracking.ID) {
		t.Fatalf("err = %q, want stuck tracking bead id %q", err, tracking.ID)
	}
	if store.closeCalls < 2 {
		t.Fatalf("CloseAll calls = %d, want retry before verification failure", store.closeCalls)
	}
}

type flakyCloseAllStore struct {
	beads.Store
	failuresRemaining int
	closeCalls        int
}

func (s *flakyCloseAllStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	s.closeCalls++
	if s.failuresRemaining > 0 {
		s.failuresRemaining--
		return 0, fmt.Errorf("transient close conflict")
	}
	return s.Store.CloseAll(ids, metadata)
}

func TestCloseOrderTrackingBeadRetriesTransientCloseConflict(t *testing.T) {
	base := beads.NewMemStore()
	tracking, err := base.Create(beads.Bead{
		Title:     "order:retry",
		Labels:    []string{"order-run:retry", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(tracking): %v", err)
	}
	store := &flakyCloseAllStore{Store: base, failuresRemaining: 1}

	if err := closeOrderTrackingBead(context.Background(), store, tracking.ID, completedOrderTrackingCloseReason); err != nil {
		t.Fatalf("closeOrderTrackingBead: %v", err)
	}
	if store.closeCalls != 2 {
		t.Fatalf("CloseAll calls = %d, want 2", store.closeCalls)
	}
	got, err := base.Get(tracking.ID)
	if err != nil {
		t.Fatalf("Get(tracking): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("tracking status = %q, want closed", got.Status)
	}
}

func TestSweepStaleOrderTrackingAcrossStoresClosesRigStoreAndUnblocksDispatch(t *testing.T) {
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rigStore := beads.NewMemStore()
	legacyStore := beads.NewMemStore()
	ran := false
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:     "rig-digest",
			Rig:      "frontend",
			Trigger:  "cooldown",
			Interval: "1m",
			Exec:     "true",
			Timeout:  "1m",
		}},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			if target.ScopeKind == "city" {
				return legacyStore, nil
			}
			return rigStore, nil
		},
		execRun: func(context.Context, string, string, []string) ([]byte, error) {
			ran = true
			return nil, nil
		},
		rec:    events.Discard,
		stderr: &bytes.Buffer{},
		cfg: &config.City{
			Rigs: []config.Rig{{
				Name: "frontend",
				Path: rigDir,
			}},
		},
	}
	stale, err := rigStore.Create(beads.Bead{
		Title:     "order:rig-digest:rig:frontend",
		Labels:    []string{"order-run:rig-digest:rig:frontend", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(stale): %v", err)
	}

	m.dispatch(context.Background(), cityDir, stale.CreatedAt.Add(time.Hour))
	m.drain(context.Background())
	if ran {
		t.Fatal("dispatch ran before stale rig tracking bead was cleaned")
	}

	result, err := sweepStaleOrderTrackingAcrossStores(
		[]beads.Store{rigStore, legacyStore},
		nil,
		stale.CreatedAt.Add(time.Hour),
		time.Minute,
		orderFilterForTest("rig-digest:rig:frontend"),
		false,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingAcrossStores: %v", err)
	}
	if result.trackingClosed != 1 {
		t.Fatalf("trackingClosed = %d, want 1", result.trackingClosed)
	}

	m.dispatch(context.Background(), cityDir, stale.CreatedAt.Add(2*time.Hour))
	m.drain(context.Background())
	if !ran {
		t.Fatal("dispatch did not run after stale rig tracking bead was closed")
	}
}

type failingListOrderTrackingStore struct {
	beads.Store
	err error
}

func (s *failingListOrderTrackingStore) ListByLabel(label string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if label == labelOrderTracking {
		return nil, s.err
	}
	return s.Store.ListByLabel(label, limit, opts...)
}

func (s *failingListOrderTrackingStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == labelOrderTracking {
		return nil, s.err
	}
	return s.Store.List(query)
}

func TestSweepStaleOrderTrackingAcrossStoresContinuesAfterStoreError(t *testing.T) {
	failingStore := &failingListOrderTrackingStore{
		Store: beads.NewMemStore(),
		err:   fmt.Errorf("store unavailable"),
	}
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	cityStale, err := cityStore.Create(beads.Bead{
		Title:     "order:cleanup",
		Labels:    []string{"order-run:cleanup", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(city stale): %v", err)
	}
	rigStale, err := rigStore.Create(beads.Bead{
		Title:     "order:cleanup:rig:frontend",
		Labels:    []string{"order-run:cleanup:rig:frontend", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(rig stale): %v", err)
	}

	result, err := sweepStaleOrderTrackingAcrossStores(
		[]beads.Store{failingStore, cityStore, rigStore},
		nil,
		cityStale.CreatedAt.Add(time.Hour),
		time.Minute,
		nil,
		false,
	)
	if err == nil {
		t.Fatal("sweepStaleOrderTrackingAcrossStores err = nil, want aggregate store error")
	}
	if result.trackingClosed != 2 {
		t.Fatalf("trackingClosed = %d, want 2", result.trackingClosed)
	}
	if result.storesSwept != 2 {
		t.Fatalf("storesSwept = %d, want 2", result.storesSwept)
	}
	for _, tc := range []struct {
		name  string
		store beads.Store
		id    string
	}{
		{name: "city", store: cityStore, id: cityStale.ID},
		{name: "rig", store: rigStore, id: rigStale.ID},
	} {
		got, err := tc.store.Get(tc.id)
		if err != nil {
			t.Fatalf("%s Get(%s): %v", tc.name, tc.id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s stale tracking status = %q, want closed", tc.name, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingClosesTriggerEnvFailedBeadsAndUnblocksDispatch(t *testing.T) {
	store := beads.NewMemStore()
	failed, err := store.Create(beads.Bead{
		Title:     "order:pg-cooldown",
		Labels:    []string{"order-run:pg-cooldown", labelOrderTracking, labelTriggerEnvFailed},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(trigger-env failed): %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	normal, err := store.Create(beads.Bead{
		Title:     "order:pg-cooldown",
		Labels:    []string{"order-run:pg-cooldown", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(normal tracking): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		normal.CreatedAt.Add(time.Hour),
		nil,
		false,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.trackingClosed != 2 {
		t.Fatalf("trackingClosed = %d, want 2", result.trackingClosed)
	}
	gotFailed, err := store.Get(failed.ID)
	if err != nil {
		t.Fatalf("Get(trigger-env failed): %v", err)
	}
	if gotFailed.Status != "closed" {
		t.Fatalf("trigger-env failed status = %s, want closed", gotFailed.Status)
	}
	gotNormal, err := store.Get(normal.ID)
	if err != nil {
		t.Fatalf("Get(normal tracking): %v", err)
	}
	if gotNormal.Status != "closed" {
		t.Fatalf("normal tracking status = %s, want closed", gotNormal.Status)
	}

	ran := false
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:     "pg-cooldown",
		Trigger:  "cooldown",
		Interval: "1s",
		Exec:     "true",
	}}, store, nil, func(context.Context, string, string, []string) ([]byte, error) {
		ran = true
		return nil, nil
	}, nil)
	ad.dispatch(context.Background(), t.TempDir(), normal.CreatedAt.Add(2*time.Hour))
	ad.drain(context.Background())
	if !ran {
		t.Fatal("dispatch did not run after stale trigger-env marker was closed")
	}
}

func TestCloseAndVerifyOrderTrackingBeadsStopsRetryOnContextCancel(t *testing.T) {
	base := beads.NewMemStore()
	tracking, err := base.Create(beads.Bead{
		Title:     "order:canceled",
		Labels:    []string{"order-run:canceled", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(tracking): %v", err)
	}
	store := &noopCloseAllStore{Store: base}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = closeAndVerifyOrderTrackingBeads(ctx, store, []string{tracking.ID}, map[string]string{
		"close_reason": completedOrderTrackingCloseReason,
	})
	if err == nil {
		t.Fatal("closeAndVerifyOrderTrackingBeads err = nil, want context cancellation")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if store.closeCalls != 1 {
		t.Fatalf("CloseAll calls = %d, want 1", store.closeCalls)
	}
}

func orderFilterForTest(names ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, name := range names {
		out[name] = struct{}{}
	}
	return out
}

type parentLastCloseStore struct {
	beads.Store
}

func (s parentLastCloseStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	closed := 0
	for _, id := range ids {
		bead, err := s.Get(id)
		if err != nil {
			return closed, err
		}
		if bead.Status == "closed" {
			continue
		}
		children, err := s.List(beads.ListQuery{ParentID: id, TierMode: beads.TierBoth})
		if err != nil {
			return closed, err
		}
		for _, child := range children {
			if child.Status != "closed" {
				return closed, fmt.Errorf("cannot close %s before open child %s", id, child.ID)
			}
		}
		n, err := s.Store.CloseAll([]string{id}, metadata)
		closed += n
		if err != nil {
			return closed, err
		}
	}
	return closed, nil
}

type depListFailStore struct {
	beads.Store
	failID string
}

func (s depListFailStore) DepList(id, direction string) ([]beads.Dep, error) {
	if id == s.failID {
		return nil, fmt.Errorf("dependency list unavailable for %s", id)
	}
	return s.Store.DepList(id, direction)
}

func TestSweepStaleOrderTrackingWithWispsRequiresOrderFilter(t *testing.T) {
	store := beads.NewMemStore()

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		time.Now(),
		nil,
		true,
	)
	if err == nil {
		t.Fatal("sweepStaleOrderTrackingWithOptions err = nil, want order-filter error")
	}
	if !strings.Contains(err.Error(), "requires at least one order name") {
		t.Fatalf("err = %q, want order-filter context", err)
	}
	if result.trackingClosed != 0 || result.wispClosed != 0 {
		t.Fatalf("result = %+v, want no partial closes", result)
	}
}

func TestSweepStaleOrderTrackingWithWispsClosesOldOpenWispSubtree(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	closedChild, err := store.Create(beads.Bead{
		Title:    "prepare-submolecule",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(closed child): %v", err)
	}
	if err := store.Close(closedChild.ID); err != nil {
		t.Fatalf("Close(closed child): %v", err)
	}
	grandchild, err := store.Create(beads.Bead{
		Title:    "nested-step-still-running",
		ParentID: closedChild.ID,
	})
	if err != nil {
		t.Fatalf("Create(grandchild): %v", err)
	}
	otherRoot, err := store.Create(beads.Bead{
		Title:  "mol-other-order",
		Type:   "molecule",
		Labels: []string{"order-run:other"},
	})
	if err != nil {
		t.Fatalf("Create(other root): %v", err)
	}
	otherChild, err := store.Create(beads.Bead{
		Title:    "other-step",
		ParentID: otherRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(other child): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("digest"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.trackingClosed != 0 {
		t.Fatalf("trackingClosed = %d, want 0", result.trackingClosed)
	}
	if result.wispClosed != 3 {
		t.Fatalf("wispClosed = %d, want 3", result.wispClosed)
	}

	for _, id := range []string{wispRoot.ID, child.ID, grandchild.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
		if got.Metadata["close_reason"] != staleOrderWispCloseReason {
			t.Fatalf("%s close_reason = %q, want %q", id, got.Metadata["close_reason"], staleOrderWispCloseReason)
		}
		if got.Metadata["order_tracking_sweep"] != orderTrackingSweepMetadataReason {
			t.Fatalf("%s order_tracking_sweep = %q, want %q", id, got.Metadata["order_tracking_sweep"], orderTrackingSweepMetadataReason)
		}
	}
	for _, id := range []string{otherRoot.ID, otherChild.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("unscoped wisp %s status = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsClosesGraphDependentSubtreeViaTrackingSweep(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	step, err := store.Create(beads.Bead{
		Title: "Infrastructure patrol",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.patrol",
		},
	})
	if err != nil {
		t.Fatalf("Create(step): %v", err)
	}
	if err := store.DepAdd(step.ID, wispRoot.ID, "tracks"); err != nil {
		t.Fatalf("DepAdd(tracks): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2", result.wispClosed)
	}

	for _, id := range []string{wispRoot.ID, step.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
		if got.Metadata["close_reason"] != staleOrderWispCloseReason {
			t.Fatalf("%s close_reason = %q, want %q", id, got.Metadata["close_reason"], staleOrderWispCloseReason)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsClosesMetadataGraphSubtreeWithoutCloseOrdering(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:     "mol-seth-patrol",
		Type:      "task",
		Labels:    []string{"order-run:seth-patrol"},
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	step, err := base.Create(beads.Bead{
		Title:     "Infrastructure patrol",
		Type:      "task",
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.patrol",
		},
	})
	if err != nil {
		t.Fatalf("Create(step): %v", err)
	}
	store := depListFailStore{Store: base, failID: wispRoot.ID}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2", result.wispClosed)
	}

	for _, id := range []string{wispRoot.ID, step.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
		if got.Metadata["close_reason"] != staleOrderWispCloseReason {
			t.Fatalf("%s close_reason = %q, want %q", id, got.Metadata["close_reason"], staleOrderWispCloseReason)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsMixedLegacyGraphClosesOnlyOwnedSubtree(t *testing.T) {
	store := beads.NewMemStore()

	metadataRoot, err := store.Create(beads.Bead{
		Title:     "mol-seth-patrol",
		Type:      "task",
		Labels:    []string{"order-run:seth-patrol"},
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(metadata root): %v", err)
	}
	metadataStep, err := store.Create(beads.Bead{
		Title:     "Metadata-backed step",
		Type:      "task",
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.root_bead_id": metadataRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.metadata",
		},
	})
	if err != nil {
		t.Fatalf("Create(metadata step): %v", err)
	}

	legacyRoot, err := store.Create(beads.Bead{
		Title:     "mol-seth-patrol",
		Type:      "task",
		Labels:    []string{"order-run:seth-patrol"},
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(legacy root): %v", err)
	}
	legacyStep, err := store.Create(beads.Bead{
		Title:     "Legacy graph step",
		Type:      "task",
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.step_ref": "mol-seth-patrol.legacy",
		},
	})
	if err != nil {
		t.Fatalf("Create(legacy step): %v", err)
	}
	if err := store.DepAdd(legacyStep.ID, legacyRoot.ID, "tracks"); err != nil {
		t.Fatalf("DepAdd(legacy tracks): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		metadataRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2", result.wispClosed)
	}
	for _, id := range []string{metadataRoot.ID, metadataStep.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
	}
	// Dep-linked beads without gc.root_bead_id ownership metadata are outside
	// the sweep's close authority (orderWispGraphDependentOwnedByRoot), so the
	// legacy subtree is conservatively left open for dep-edge reaping.
	for _, id := range []string{legacyRoot.ID, legacyStep.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("unowned legacy wisp %s status = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingDryRunCountsGraphSubtreeWithoutClosing(t *testing.T) {
	store := beads.NewMemStore()

	tracking, err := store.Create(beads.Bead{
		Title:     "order:seth-patrol",
		Labels:    []string{"order-run:seth-patrol", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(tracking): %v", err)
	}
	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	step, err := store.Create(beads.Bead{
		Title: "Infrastructure patrol",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.patrol",
		},
	})
	if err != nil {
		t.Fatalf("Create(step): %v", err)
	}
	if err := store.DepAdd(step.ID, wispRoot.ID, "tracks"); err != nil {
		t.Fatalf("DepAdd(tracks): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptionsLimitDryRun(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		time.Minute,
		orderFilterForTest("seth-patrol"),
		orderTrackingSweepMetadataInitiator,
		true,
		0,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptionsLimitDryRun: %v", err)
	}
	if result.trackingClosed != 1 {
		t.Fatalf("trackingClosed = %d, want 1 dry-run candidate", result.trackingClosed)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2 dry-run candidates", result.wispClosed)
	}

	for _, id := range []string{tracking.ID, wispRoot.ID, step.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status after dry-run = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingDryRunSkipsCloseOrdering(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	child, err := base.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	store := depListFailStore{Store: base, failID: child.ID}

	result, err := sweepStaleOrderTrackingWithOptionsLimitDryRun(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		time.Minute,
		orderFilterForTest("digest"),
		orderTrackingSweepMetadataInitiator,
		true,
		0,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptionsLimitDryRun: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2 dry-run candidates", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, child.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status after dry-run = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingDryRunUsesRootMetadataDescendants(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:     "mol-seth-patrol",
		Type:      "task",
		Labels:    []string{"order-run:seth-patrol"},
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	step, err := base.Create(beads.Bead{
		Title:     "Infrastructure patrol",
		Type:      "task",
		Ephemeral: true,
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.patrol",
		},
	})
	if err != nil {
		t.Fatalf("Create(step): %v", err)
	}
	store := depListFailStore{Store: base, failID: wispRoot.ID}

	result, err := sweepStaleOrderTrackingWithOptionsLimitDryRun(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		time.Minute,
		orderFilterForTest("seth-patrol"),
		orderTrackingSweepMetadataInitiator,
		true,
		0,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptionsLimitDryRun: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2 dry-run candidates", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, step.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status after dry-run = %q, want open", id, got.Status)
		}
	}
}

// Partial-stamp molecules carry gc.root_bead_id on some steps while sibling
// ParentID-only steps are un-stamped. The four tests below pin that such
// un-stamped children take part in both the freshness veto and the close set
// on the walk path (stamped sibling closed, so the batch path declines) and
// on the batch path (stamped sibling open, batch handles the store).

func TestSweepStaleOrderTrackingWithWispsPartialStampFreshChildVetoesClose(t *testing.T) {
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	stampedStep, err := store.Create(beads.Bead{
		Title: "Stamped finished step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.done",
		},
	})
	if err != nil {
		t.Fatalf("Create(stamped step): %v", err)
	}
	if err := store.Close(stampedStep.ID); err != nil {
		t.Fatalf("Close(stamped step): %v", err)
	}
	now := wispRoot.CreatedAt.Add(time.Hour)
	unstampedChild, err := store.Create(beads.Bead{
		Title:     "Un-stamped live step",
		Type:      "task",
		ParentID:  wispRoot.ID,
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("Create(unstamped child): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		now,
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 0 {
		t.Fatalf("wispClosed = %d, want 0 (fresh un-stamped child must veto)", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, unstampedChild.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsPartialStampClosesStaleChildWithSubtree(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	stampedStep, err := store.Create(beads.Bead{
		Title: "Stamped finished step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.done",
		},
	})
	if err != nil {
		t.Fatalf("Create(stamped step): %v", err)
	}
	if err := store.Close(stampedStep.ID); err != nil {
		t.Fatalf("Close(stamped step): %v", err)
	}
	unstampedChild, err := store.Create(beads.Bead{
		Title:    "Un-stamped stale step",
		Type:     "task",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(unstamped child): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2 (root and un-stamped child)", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, unstampedChild.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed (un-stamped child must not be stranded)", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingBatchPartialStampFreshChildVetoesClose(t *testing.T) {
	base := &createdAtOverrideStore{Store: beads.NewMemStore()}

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	stampedStep, err := base.Create(beads.Bead{
		Title: "Stamped open step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.open",
		},
	})
	if err != nil {
		t.Fatalf("Create(stamped step): %v", err)
	}
	now := wispRoot.CreatedAt.Add(time.Hour)
	unstampedChild, err := base.Create(beads.Bead{
		Title:     "Un-stamped live step",
		Type:      "task",
		ParentID:  wispRoot.ID,
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("Create(unstamped child): %v", err)
	}

	// depListFailStore pins that the batch path handles this store: any
	// fallback to the walk would DepList the root and fail the sweep.
	store := depListFailStore{Store: base, failID: wispRoot.ID}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		now,
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 0 {
		t.Fatalf("wispClosed = %d, want 0 (fresh un-stamped child must veto)", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, stampedStep.ID, unstampedChild.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingBatchPartialStampClosesStaleChildWithSubtree(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	stampedStep, err := base.Create(beads.Bead{
		Title: "Stamped open step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.open",
		},
	})
	if err != nil {
		t.Fatalf("Create(stamped step): %v", err)
	}
	unstampedChild, err := base.Create(beads.Bead{
		Title:    "Un-stamped stale step",
		Type:     "task",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(unstamped child): %v", err)
	}
	// depListFailStore pins that the batch path handles this store without
	// close ordering: a walk fallback or closeorder pass would DepList the
	// root and fail the sweep.
	store := depListFailStore{Store: base, failID: wispRoot.ID}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 3 {
		t.Fatalf("wispClosed = %d, want 3 (root, stamped step, un-stamped child)", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, stampedStep.ID, unstampedChild.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed (un-stamped child must not be stranded)", id, got.Status)
		}
	}
}

// The two tests below pin the closed-intermediate shape on the batch path:
// an open un-stamped grandchild reachable only through a closed ParentID
// intermediate (the production instance is a lingering nudge/mail chore
// parented under an already-closed step). The batch path must traverse the
// closed intermediate exactly like the walk path's IncludeClosed queries do,
// so a fresh grandchild vetoes the close and a stale one drains with the
// subtree instead of being stranded.

func TestSweepStaleOrderTrackingBatchFreshGrandchildBehindClosedIntermediateVetoesClose(t *testing.T) {
	base := &createdAtOverrideStore{Store: beads.NewMemStore()}

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	stampedStep, err := base.Create(beads.Bead{
		Title: "Stamped open step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.open",
		},
	})
	if err != nil {
		t.Fatalf("Create(stamped step): %v", err)
	}
	intermediate, err := base.Create(beads.Bead{
		Title:    "Un-stamped finished step",
		Type:     "task",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(intermediate): %v", err)
	}
	now := wispRoot.CreatedAt.Add(time.Hour)
	grandchild, err := base.Create(beads.Bead{
		Title:     "Un-stamped live chore",
		Type:      "task",
		ParentID:  intermediate.ID,
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("Create(grandchild): %v", err)
	}
	if err := base.Close(intermediate.ID); err != nil {
		t.Fatalf("Close(intermediate): %v", err)
	}

	// depListFailStore pins that the batch path handles this store: any
	// fallback to the walk would DepList the root and fail the sweep.
	store := depListFailStore{Store: base, failID: wispRoot.ID}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		now,
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 0 {
		t.Fatalf("wispClosed = %d, want 0 (fresh grandchild behind closed intermediate must veto)", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, stampedStep.ID, grandchild.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingBatchClosesStaleGrandchildBehindClosedIntermediate(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	stampedStep, err := base.Create(beads.Bead{
		Title: "Stamped open step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.open",
		},
	})
	if err != nil {
		t.Fatalf("Create(stamped step): %v", err)
	}
	intermediate, err := base.Create(beads.Bead{
		Title:    "Un-stamped finished step",
		Type:     "task",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(intermediate): %v", err)
	}
	grandchild, err := base.Create(beads.Bead{
		Title:    "Un-stamped stale chore",
		Type:     "task",
		ParentID: intermediate.ID,
	})
	if err != nil {
		t.Fatalf("Create(grandchild): %v", err)
	}
	if err := base.Close(intermediate.ID); err != nil {
		t.Fatalf("Close(intermediate): %v", err)
	}

	// depListFailStore pins that the batch path handles this store without
	// close ordering: a walk fallback or closeorder pass would DepList the
	// root and fail the sweep.
	store := depListFailStore{Store: base, failID: wispRoot.ID}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 3 {
		t.Fatalf("wispClosed = %d, want 3 (root, stamped step, grandchild behind closed intermediate)", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, stampedStep.ID, grandchild.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed (grandchild must not be stranded)", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingBatchIgnoresTitleOnlyOrderRoots(t *testing.T) {
	base := beads.NewMemStore()

	labeledRoot, err := base.Create(beads.Bead{
		Title:  "mol-seth-patrol",
		Type:   "task",
		Labels: []string{"order-run:seth-patrol"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(labeled root): %v", err)
	}
	labeledStep, err := base.Create(beads.Bead{
		Title: "Stamped open step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": labeledRoot.ID,
			"gc.step_ref":     "mol-seth-patrol.open",
		},
	})
	if err != nil {
		t.Fatalf("Create(labeled step): %v", err)
	}
	// A workflow root that was never order-poured: no order-run label, but a
	// title that collides with the swept order name.
	titleRoot, err := base.Create(beads.Bead{
		Title: "order:seth-patrol",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatalf("Create(title root): %v", err)
	}
	titleStep, err := base.Create(beads.Bead{
		Title: "Unrelated workflow step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": titleRoot.ID,
		},
	})
	if err != nil {
		t.Fatalf("Create(title step): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		base,
		labeledRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("seth-patrol"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 2 {
		t.Fatalf("wispClosed = %d, want 2 (labeled subtree only)", result.wispClosed)
	}
	for _, id := range []string{labeledRoot.ID, labeledStep.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
	}
	for _, id := range []string{titleRoot.ID, titleStep.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("title-only root subtree %s status = %q, want open (never order-poured)", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingWithoutWispsLeavesOpenWispSubtree(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		nil,
		false,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 0 {
		t.Fatalf("wispClosed = %d, want 0", result.wispClosed)
	}
	gotChild, err := store.Get(child.ID)
	if err != nil {
		t.Fatalf("Get(child): %v", err)
	}
	if gotChild.Status != "open" {
		t.Fatalf("child status = %q, want open", gotChild.Status)
	}
}

func sweepStaleOrderTrackingWithOptions(store beads.Store, now time.Time, onlyOrders map[string]struct{}, includeWispSubtrees bool) (orderTrackingSweepResult, error) {
	return sweepStaleOrderTrackingWithOptionsLimit(store, now, time.Minute, onlyOrders, orderTrackingSweepMetadataInitiator, includeWispSubtrees, 0)
}

func TestSweepStaleOrderTrackingWithWispsClosesDeepestFirst(t *testing.T) {
	base := beads.NewMemStore()
	store := parentLastCloseStore{Store: base}

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	child, err := base.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	grandchild, err := base.Create(beads.Bead{
		Title:    "nested-step-still-running",
		ParentID: child.ID,
	})
	if err != nil {
		t.Fatalf("Create(grandchild): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("digest"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 3 {
		t.Fatalf("wispClosed = %d, want 3", result.wispClosed)
	}

	for _, id := range []string{wispRoot.ID, child.ID, grandchild.ID} {
		got, err := base.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingLimitOnlyAppliesToTrackingBeads(t *testing.T) {
	store := beads.NewMemStore()

	for _, name := range []string{"digest", "digest-retry"} {
		_, err := store.Create(beads.Bead{
			Title:     "order:" + name,
			Labels:    []string{"order-run:" + name, labelOrderTracking},
			Ephemeral: true,
		})
		if err != nil {
			t.Fatalf("Create(tracking %s): %v", name, err)
		}
	}
	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	grandchild, err := store.Create(beads.Bead{
		Title:    "nested-step-still-running",
		ParentID: child.ID,
	})
	if err != nil {
		t.Fatalf("Create(grandchild): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptionsLimit(
		store,
		time.Now().Add(time.Hour),
		time.Minute,
		orderFilterForTest("digest", "digest-retry"),
		orderTrackingSweepMetadataInitiator,
		true,
		1,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptionsLimit: %v", err)
	}
	if result.trackingClosed != 1 {
		t.Fatalf("trackingClosed = %d, want 1", result.trackingClosed)
	}
	if result.wispClosed != 3 {
		t.Fatalf("wispClosed = %d, want 3", result.wispClosed)
	}
	for _, id := range []string{wispRoot.ID, child.ID, grandchild.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsClosesRootOnlyWisp(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "vapor-order-root",
		Type:   "task",
		Labels: []string{"order-run:digest"},
		Metadata: map[string]string{
			"gc.kind": "wisp",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}

	result, err := sweepStaleOrderTrackingWithOptions(
		store,
		wispRoot.CreatedAt.Add(time.Hour),
		orderFilterForTest("digest"),
		true,
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingWithOptions: %v", err)
	}
	if result.wispClosed != 1 {
		t.Fatalf("wispClosed = %d, want 1", result.wispClosed)
	}
	got, err := store.Get(wispRoot.ID)
	if err != nil {
		t.Fatalf("Get(wisp root): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("wisp root status = %q, want closed", got.Status)
	}
}

func TestSweepStaleOrderTrackingWithWispsSkipsFreshOpenDescendant(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	child, err := store.Create(beads.Bead{
		Title:    "fresh-step",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	cutoff := wispRoot.CreatedAt.Add(child.CreatedAt.Sub(wispRoot.CreatedAt) / 2)

	closed, err := sweepStaleOrderWispSubtrees(store, cutoff, orderFilterForTest("digest"))
	if err != nil {
		t.Fatalf("sweepStaleOrderWispSubtrees: %v", err)
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	for _, id := range []string{wispRoot.ID, child.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "open" {
			t.Fatalf("%s status = %q, want open", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsClosesGraphDependentSubtree(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "graph-workflow-digest",
		Type:   "task",
		Labels: []string{"order-run:digest"},
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	step, err := store.Create(beads.Bead{
		Title: "draft-digest",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "draft",
		},
	})
	if err != nil {
		t.Fatalf("Create(graph step): %v", err)
	}
	if err := store.DepAdd(step.ID, wispRoot.ID, "tracks"); err != nil {
		t.Fatalf("DepAdd(tracks): %v", err)
	}

	closed, err := sweepStaleOrderWispSubtrees(
		store,
		step.CreatedAt.Add(time.Minute),
		orderFilterForTest("digest"),
	)
	if err != nil {
		t.Fatalf("sweepStaleOrderWispSubtrees: %v", err)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want root and graph step closed", closed)
	}
	for _, id := range []string{wispRoot.ID, step.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
	}
}

func TestSweepStaleOrderTrackingWithWispsClosesSameWorkflowGraphDependencyTypes(t *testing.T) {
	for _, depType := range []string{"blocks", "parent-child"} {
		t.Run(depType, func(t *testing.T) {
			store := beads.NewMemStore()

			wispRoot, err := store.Create(beads.Bead{
				Title:  "graph-workflow-digest",
				Type:   "task",
				Labels: []string{"order-run:digest"},
				Metadata: map[string]string{
					"gc.kind":             "workflow",
					"gc.formula_contract": "graph.v2",
				},
			})
			if err != nil {
				t.Fatalf("Create(wisp root): %v", err)
			}
			step, err := store.Create(beads.Bead{
				Title: "draft-digest",
				Metadata: map[string]string{
					"gc.root_bead_id": wispRoot.ID,
					"gc.step_ref":     "draft",
				},
			})
			if err != nil {
				t.Fatalf("Create(graph step): %v", err)
			}
			if err := store.DepAdd(step.ID, wispRoot.ID, depType); err != nil {
				t.Fatalf("DepAdd(%s): %v", depType, err)
			}

			closed, err := sweepStaleOrderWispSubtrees(
				store,
				step.CreatedAt.Add(time.Minute),
				orderFilterForTest("digest"),
			)
			if err != nil {
				t.Fatalf("sweepStaleOrderWispSubtrees: %v", err)
			}
			if closed != 2 {
				t.Fatalf("closed = %d, want root and graph step closed", closed)
			}
			for _, id := range []string{wispRoot.ID, step.ID} {
				got, err := store.Get(id)
				if err != nil {
					t.Fatalf("Get(%s): %v", id, err)
				}
				if got.Status != "closed" {
					t.Fatalf("%s status = %q, want closed", id, got.Status)
				}
			}
		})
	}
}

func TestSweepStaleOrderTrackingWithWispsIgnoresForeignGraphDependents(t *testing.T) {
	tests := []struct {
		name     string
		depType  string
		metadata map[string]string
	}{
		{
			name:    "external convoy tracks edge",
			depType: "tracks",
		},
		{
			name:    "unrelated downstream blocks edge",
			depType: "blocks",
			metadata: map[string]string{
				"gc.root_bead_id": "other-workflow-root",
				"gc.step_ref":     "external",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()

			wispRoot, err := store.Create(beads.Bead{
				Title:  "graph-workflow-digest",
				Type:   "task",
				Labels: []string{"order-run:digest"},
				Metadata: map[string]string{
					"gc.kind":             "workflow",
					"gc.formula_contract": "graph.v2",
				},
			})
			if err != nil {
				t.Fatalf("Create(wisp root): %v", err)
			}
			external, err := store.Create(beads.Bead{
				Title:    "external-dependent",
				Metadata: tt.metadata,
			})
			if err != nil {
				t.Fatalf("Create(external): %v", err)
			}
			if err := store.DepAdd(external.ID, wispRoot.ID, tt.depType); err != nil {
				t.Fatalf("DepAdd(%s): %v", tt.depType, err)
			}

			closed, err := sweepStaleOrderWispSubtrees(
				store,
				external.CreatedAt.Add(time.Minute),
				orderFilterForTest("digest"),
			)
			if err != nil {
				t.Fatalf("sweepStaleOrderWispSubtrees: %v", err)
			}
			if closed != 0 {
				t.Fatalf("closed = %d, want foreign dependent ignored", closed)
			}
			for _, id := range []string{wispRoot.ID, external.ID} {
				got, err := store.Get(id)
				if err != nil {
					t.Fatalf("Get(%s): %v", id, err)
				}
				if got.Status != "open" {
					t.Fatalf("%s status = %q, want open", id, got.Status)
				}
			}
		})
	}
}

func TestSweepStaleOrderTrackingWithWispsPropagatesDescendantListError(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	store := parentListFailStore{
		Store:        base,
		failParentID: wispRoot.ID,
		err:          fmt.Errorf("child list unavailable"),
	}

	closed, err := sweepStaleOrderWispSubtrees(
		store,
		wispRoot.CreatedAt.Add(time.Minute),
		orderFilterForTest("digest"),
	)
	if err == nil {
		t.Fatal("sweepStaleOrderWispSubtrees err = nil, want descendant-list error")
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if !strings.Contains(err.Error(), "checking stale wisp descendants") {
		t.Fatalf("err = %q, want descendant context", err)
	}
}

func TestSweepStaleOrderTrackingWithWispsPropagatesCloseOrderError(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatalf("Create(wisp root): %v", err)
	}
	child, err := base.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	store := depListFailStore{Store: base, failID: child.ID}

	closed, err := sweepStaleOrderWispSubtrees(
		store,
		wispRoot.CreatedAt.Add(time.Minute),
		orderFilterForTest("digest"),
	)
	if err == nil {
		t.Fatal("sweepStaleOrderWispSubtrees err = nil, want close-order error")
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if !strings.Contains(err.Error(), "ordering stale order wisp closes") {
		t.Fatalf("err = %q, want close-order context", err)
	}
}

func TestSweepStaleOrderTrackingLimit_ClosesAtMostBudget(t *testing.T) {
	store := beads.NewMemStore()
	now := time.Now()

	ids := make([]string, 0, 4)
	for _, name := range []string{"one", "two", "three", "four"} {
		b, err := store.Create(beads.Bead{
			Title:     "order:" + name,
			Labels:    []string{"order-run:" + name, labelOrderTracking},
			Ephemeral: true,
		})
		if err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
		ids = append(ids, b.ID)
	}

	closed, err := sweepStaleOrderTrackingLimit(store, now.Add(time.Hour), time.Minute, nil, orderTrackingWatchdogMetadataInitiator, 3)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingLimit: %v", err)
	}
	if closed != 3 {
		t.Fatalf("closed = %d, want 3", closed)
	}

	closedCount := 0
	for _, id := range ids {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status == "closed" {
			closedCount++
			if got.Metadata["close_reason"] != staleOrderTrackingCloseReason {
				t.Fatalf("close_reason for %s = %q, want %q", id, got.Metadata["close_reason"], staleOrderTrackingCloseReason)
			}
			if got.Metadata["order_tracking_sweep_by"] != orderTrackingWatchdogMetadataInitiator {
				t.Fatalf("order_tracking_sweep_by for %s = %q, want %q", id, got.Metadata["order_tracking_sweep_by"], orderTrackingWatchdogMetadataInitiator)
			}
		}
	}
	if closedCount != 3 {
		t.Fatalf("closed tracking beads = %d, want 3", closedCount)
	}
}

func TestStartupSweepThenBuildDispatcher(t *testing.T) {
	store := beads.NewMemStore()

	// Pre-create an orphaned tracking bead (simulating a crashed controller).
	_, err := store.Create(beads.Bead{
		Title:  "order:test-order",
		Labels: []string{"order-run:test-order", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Production startup sequence: sweep first, then build dispatcher.
	// This mirrors newCityRuntime which calls sweepOrphanedOrderTrackingRetry
	// before buildOrderDispatcher. The sweep is intentionally NOT inside
	// buildOrderDispatcher so config reloads don't close in-flight beads.
	closed, err := sweepOrphanedOrderTrackingRetry(store, 3, time.Millisecond)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTrackingRetry: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}

	aa := []orders.Order{{
		Name:     "test-order",
		Trigger:  "cooldown",
		Interval: "1m",
		Formula:  "test-formula",
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	// The orphaned bead should have been closed before dispatcher construction.
	all := trackingBeads(t, store, labelOrderTracking)
	for _, b := range all {
		if b.Status != "closed" {
			t.Errorf("orphaned tracking bead %s still open after startup sweep", b.ID)
		}
	}
}

func TestStartupSweepPreservesTriggerEnvFailureMarker(t *testing.T) {
	store := beads.NewMemStore()

	marker, err := store.Create(beads.Bead{
		Title:     "order:pg-cooldown",
		Labels:    []string{"order-run:pg-cooldown", labelOrderTracking, labelTriggerEnvFailed},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	closed, err := sweepOrphanedOrderTrackingRetry(store, 3, time.Millisecond)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTrackingRetry: %v", err)
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	gotMarker, err := store.Get(marker.ID)
	if err != nil {
		t.Fatalf("Get(marker): %v", err)
	}
	if gotMarker.Status != "open" {
		t.Fatalf("trigger env failure marker status = %q, want open", gotMarker.Status)
	}

	order := orders.Order{Name: "pg-cooldown", Trigger: "cooldown", Interval: "1s", Exec: "true"}
	rec := memRecorder{}
	rec.Record(events.Event{Type: events.OrderFailed, Subject: order.Name, Message: "building trigger env: previous failure"})
	var stderr bytes.Buffer
	ad := buildOrderDispatcherFromListExec([]orders.Order{order}, triggerEvaluationFailStore{
		Store:        store,
		lastRunOrder: order.Name,
	}, nil, successfulExec, &rec)
	mad := ad.(*memoryOrderDispatcher)
	mad.stderr = &stderr

	mad.dispatch(context.Background(), t.TempDir(), time.Now().Add(2*time.Second))
	mad.drain(context.Background())

	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want preserved trigger-env marker to suppress trigger evaluation", stderr.String())
	}
	rec.mu.Lock()
	eventsSnapshot := append([]events.Event(nil), rec.events...)
	rec.mu.Unlock()
	failedEvents := 0
	for _, event := range eventsSnapshot {
		if event.Type == events.OrderFailed && event.Subject == order.Name {
			failedEvents++
		}
	}
	if failedEvents != 1 {
		t.Fatalf("order.failed count after restart-like sweep and dispatch = %d, want 1", failedEvents)
	}
}

// TestSweepOrphanedOrderTracking_StampsCloseReason verifies that the
// startup-time orphan sweep also stamps close_reason. The original
// callsite passed nil metadata; under validation.on-close=error this
// silently failed and left orphaned tracking beads open.
func TestSweepOrphanedOrderTracking_StampsCloseReason(t *testing.T) {
	if got := len(orphanedOrderTrackingCloseReason); got < 20 {
		t.Fatalf("orphanedOrderTrackingCloseReason = %q (%d chars), want >=20", orphanedOrderTrackingCloseReason, got)
	}

	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title:  "order:dolt-health",
		Labels: []string{"order-run:dolt-health", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	closed, err := sweepOrphanedOrderTracking(store)
	if err != nil {
		t.Fatalf("sweepOrphanedOrderTracking: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}

	final, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "closed" {
		t.Fatalf("status = %q, want closed", final.Status)
	}
	if got := final.Metadata["close_reason"]; got != orphanedOrderTrackingCloseReason {
		t.Errorf("close_reason = %q, want %q", got, orphanedOrderTrackingCloseReason)
	}
}

// TestSweepStaleOrderTracking_StampsCloseReason verifies that the
// runtime stale sweep (called every tick by the order-tracking-sweep
// order AND every 30s by the controller's runtime watchdog) stamps
// close_reason. The pre-fix callsite stamped order_tracking_sweep
// metadata but no close_reason; under validation.on-close=error every
// close was rejected, the watchdog retried indefinitely, and order
// firing silently wedged.
func TestSweepStaleOrderTracking_StampsCloseReason(t *testing.T) {
	if got := len(staleOrderTrackingCloseReason); got < 20 {
		t.Fatalf("staleOrderTrackingCloseReason = %q (%d chars), want >=20", staleOrderTrackingCloseReason, got)
	}

	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title:  "order:dolt-health",
		Labels: []string{"order-run:dolt-health", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Push the bead's CreatedAt into the past so it's outside the
	// staleAfter window. MemStore stamps CreatedAt at Create time, but
	// callers expose UpdateMetadata; we round-trip via direct field
	// access on the returned bead by re-creating with the desired
	// timestamp via the underlying clock isn't available, so we set
	// staleAfter to a negative duration relative to the bead and pass
	// a future "now" that's well past CreatedAt.
	now := b.CreatedAt.Add(time.Hour)

	closed, err := sweepStaleOrderTracking(store, now, time.Minute, nil, orderTrackingWatchdogMetadataInitiator)
	if err != nil {
		t.Fatalf("sweepStaleOrderTracking: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}

	final, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "closed" {
		t.Fatalf("status = %q, want closed", final.Status)
	}
	if got := final.Metadata["close_reason"]; got != staleOrderTrackingCloseReason {
		t.Errorf("close_reason = %q, want %q", got, staleOrderTrackingCloseReason)
	}
	// Pre-fix metadata (order_tracking_sweep + initiator) must still be
	// stamped — the new close_reason is additive, not a replacement.
	if got := final.Metadata["order_tracking_sweep"]; got != orderTrackingSweepMetadataReason {
		t.Errorf("order_tracking_sweep = %q, want %q", got, orderTrackingSweepMetadataReason)
	}
	if got := final.Metadata["order_tracking_sweep_by"]; got != orderTrackingWatchdogMetadataInitiator {
		t.Errorf("order_tracking_sweep_by = %q, want %q", got, orderTrackingWatchdogMetadataInitiator)
	}
}

func TestSweepOrphanedOrderTracking_RetryOnTransientError(t *testing.T) {
	inner := beads.NewMemStore()
	_, err := inner.Create(beads.Bead{
		Title:  "order:test",
		Labels: []string{"order-run:test", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Fail the first 2 ListByLabel calls, succeed on the 3rd.
	fs := &countFailStore{Store: inner, failCount: 2}
	closed, err := sweepOrphanedOrderTrackingRetry(fs, 3, time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error after retry: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
	if fs.calls != 3 {
		t.Fatalf("order-tracking list calls = %d, want 3", fs.calls)
	}
}

func TestSweepOrphanedOrderTracking_RetryExhausted(t *testing.T) {
	inner := beads.NewMemStore()
	_, err := inner.Create(beads.Bead{
		Title:  "order:test",
		Labels: []string{"order-run:test", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Fail all 3 attempts.
	fs := &countFailStore{Store: inner, failCount: 3}
	_, err = sweepOrphanedOrderTrackingRetry(fs, 3, time.Millisecond)
	if err == nil {
		t.Fatal("expected error when retries exhausted")
	}
	if fs.calls != 3 {
		t.Fatalf("order-tracking list calls = %d, want 3", fs.calls)
	}
}

func TestSweepOrphanedOrderTracking_RetryOnPartialClose(t *testing.T) {
	inner := beads.NewMemStore()
	_, err := inner.Create(beads.Bead{
		Title:  "order:test",
		Labels: []string{"order-run:test", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// closeFailStore returns (1, err) from every CloseAll call — simulating
	// a partial close that keeps erroring. The retry loop MUST retry because
	// beads.Store.CloseAll skips already-closed beads, so retrying after a
	// partial close is safe. We verify the total count accumulates across
	// attempts and the final error is wrapped with the attempt count.
	fs := &closeFailStore{Store: inner, closeN: 1}
	n, err := sweepOrphanedOrderTrackingRetry(fs, 3, time.Millisecond)
	if err == nil {
		t.Fatal("expected error from CloseAll failure")
	}
	if !strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("error = %q, want attempt count in message", err.Error())
	}
	// Each of 3 attempts closes 1 bead → total = 3.
	if n != 3 {
		t.Fatalf("n = %d, want 3 (accumulated across retries)", n)
	}
	if fs.listCalls != 3 {
		t.Fatalf("order-tracking list calls = %d, want 3 (retry on partial close)", fs.listCalls)
	}
}

// countFailStore wraps a Store and fails the first N order-tracking list
// reads. The fault sits on List because the sweep reads through
// beads.HandlesFor(store).Live.List; an override on ListByLabel never fires.
type countFailStore struct {
	beads.Store
	failCount int
	calls     int
}

func (f *countFailStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label != labelOrderTracking {
		return f.Store.List(query)
	}
	f.calls++
	if f.calls <= f.failCount {
		return nil, fmt.Errorf("connection refused")
	}
	return f.Store.List(query)
}

// closeFailStore wraps a Store and always fails CloseAll with a
// configurable partial-close count.
type closeFailStore struct {
	beads.Store
	listCalls int
	closeN    int // number of beads "closed" before error
}

// List counts the sweep's order-tracking reads, which go through
// beads.HandlesFor(store).Live.List.
func (f *closeFailStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == labelOrderTracking {
		f.listCalls++
	}
	return f.Store.List(query)
}

func (f *closeFailStore) CloseAll(_ []string, _ map[string]string) (int, error) {
	return f.closeN, fmt.Errorf("close failed")
}

type labelFailListStore struct {
	beads.Store
	failLabel string
}

func (s labelFailListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == s.failLabel {
		return nil, fmt.Errorf("list failed for %s", query.Label)
	}
	return s.Store.List(query)
}

// openWorkFailListStore is a store that cannot answer the OPEN-WORK question,
// whichever read the gate uses to ask it.
//
// The gate used to ask with one `order-run:<scoped>` list per order and now asks
// once per store, unlabeled, through the per-tick index (ga-l7jdg). A fixture
// pinned to only one of those two spellings stops simulating the outage the
// moment the other one is the live path, and the order under test quietly
// dispatches instead of failing closed — which is what this store exists to
// prevent.
type openWorkFailListStore struct {
	beads.Store
}

func (s openWorkFailListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if strings.HasPrefix(query.Label, "order-run:") || isOrderGateIndexQuery(query) {
		return nil, fmt.Errorf("list failed for open work")
	}
	return s.Store.List(query)
}

// --- helpers ---

func successfulExec(context.Context, string, string, []string) ([]byte, error) {
	return nil, nil
}

// buildOrderDispatcherFromList builds a dispatcher from pre-scanned orders,
// bypassing the filesystem scan. Returns nil if no auto-dispatchable orders.
func buildOrderDispatcherFromList(aa []orders.Order, store beads.Store, ep events.Provider) orderDispatcher { //nolint:unparam // ep is nil in most tests; the event-gate and event-fallback tests pass a provider
	return buildOrderDispatcherFromListExec(aa, store, ep, nil, nil)
}

// buildOrderDispatcherFromListExec builds a dispatcher with exec runner support.
func buildOrderDispatcherFromListExec(aa []orders.Order, store beads.Store, ep events.Provider, execRun ExecRunner, rec events.Recorder) orderDispatcher {
	var auto []orders.Order
	cfg := &config.City{}
	seenRigs := make(map[string]bool)
	for _, a := range aa {
		if a.Trigger != "manual" {
			auto = append(auto, a)
		}
		if a.Rig != "" && !seenRigs[a.Rig] {
			cfg.Rigs = append(cfg.Rigs, config.Rig{Name: a.Rig, Path: a.Rig})
			seenRigs[a.Rig] = true
		}
	}
	if len(auto) == 0 {
		return nil
	}
	if rec == nil {
		rec = events.Discard
	}
	if execRun == nil {
		execRun = shellExecRunner
	}
	dispatchCtx, dispatchCancel := context.WithCancel(context.Background())
	m := &memoryOrderDispatcher{
		aa: auto,
		storeFn: func(_ execStoreTarget) (beads.Store, error) {
			return store, nil
		},
		ep:                   ep,
		execRun:              execRun,
		rec:                  rec,
		stderr:               lockedStderr(&bytes.Buffer{}),
		maxDispatchesPerTick: defaultMaxOrderDispatchesPerTick,
		cfg:                  cfg,
		dispatchCtx:          dispatchCtx,
		dispatchCancel:       dispatchCancel,
	}
	m.watchEventOrders()
	return m
}

func slicesContain(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func orderDispatchTestEnv(t *testing.T, envCh <-chan []string) map[string]string {
	t.Helper()
	var entries []string
	awaitCond(t, func() bool {
		select {
		case entries = <-envCh:
			return true
		default:
			return false
		}
	}, "order exec env")
	env := map[string]string{}
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	return env
}

// --- rig-scoped dispatch tests ---

func TestBuildOrderDispatcherWithRigs(t *testing.T) {
	// Build a config with rig formula layers that include orders.
	rigDir := t.TempDir()
	rigLayer := filepath.Join(rigDir, "formulas")
	// Create an order in the rig-exclusive layer.
	orderDir := filepath.Join(rigDir, "orders")
	for _, dir := range []string{rigLayer, orderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(orderDir, "rig-health.toml"), `[order]
formula = "mol-rig-health"
trigger = "cooldown"
interval = "5m"
pool = "polecat"
`)

	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{"/nonexistent/city-layer"}, // no city orders
			Rigs: map[string][]string{
				"demo": {"/nonexistent/city-layer", rigLayer},
			},
		},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, t.TempDir(), cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	mad := ad.(*memoryOrderDispatcher)
	if len(mad.aa) != 1 {
		t.Fatalf("got %d orders, want 1", len(mad.aa))
	}
	if mad.aa[0].Rig != "demo" {
		t.Errorf("order Rig = %q, want %q", mad.aa[0].Rig, "demo")
	}
	if mad.aa[0].Name != "rig-health" {
		t.Errorf("order Name = %q, want %q", mad.aa[0].Name, "rig-health")
	}
}

func TestOrderDispatchRigScoped(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:         "db-health",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "mol-db-health",
		Pool:         "polecat",
		Rig:          "demo-repo",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	work := workBeadByOrderLabel(t, store, "order-run:db-health:rig:demo-repo")
	if !slicesContain(work.Labels, "order-run:db-health:rig:demo-repo") {
		t.Errorf("missing scoped order-run label, got %v", work.Labels)
	}
	if work.Metadata["gc.routed_to"] != "demo-repo/polecat" {
		t.Errorf("gc.routed_to = %q, want %q", work.Metadata["gc.routed_to"], "demo-repo/polecat")
	}
}

func TestOrderDispatchRigCooldownIndependent(t *testing.T) {
	store := beads.NewMemStore()

	// Seed a recent run for rig-A's order (scoped name).
	_, err := store.Create(beads.Bead{
		Title:  "order run",
		Type:   "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels: []string{"order-run:db-health:rig:rig-a"},
	})
	if err != nil {
		t.Fatal(err)
	}

	aa := []orders.Order{
		{Name: "db-health", Trigger: "cooldown", Interval: "1h", Formula: "mol-db-health", Rig: "rig-a"},
		{Name: "db-health", Trigger: "cooldown", Interval: "1h", Formula: "mol-db-health", Rig: "rig-b"},
	}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// rig-b should have a tracking bead, rig-a should not.
	all := trackingBeads(t, store, "order-run:db-health:rig:rig-b")
	rigBTracked := false
	rigATracked := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "order-run:db-health:rig:rig-b" {
				rigBTracked = true
			}
			// Check that no NEW bead was created for rig-a (only the seed).
			// The seed bead is the only one with rig-a label.
		}
	}
	if !rigBTracked {
		t.Error("missing tracking bead for rig-b")
	}

	// Count rig-a beads — should be exactly 1 (the seed).
	rigAAll := trackingBeads(t, store, "order-run:db-health:rig:rig-a")
	rigACount := 0
	for _, b := range rigAAll {
		for _, l := range b.Labels {
			if l == "order-run:db-health:rig:rig-a" {
				rigACount++
			}
		}
	}
	if rigACount != 1 {
		t.Errorf("rig-a bead count = %d, want 1 (seed only)", rigACount)
	}
	_ = rigATracked
}

func TestRigExclusiveLayers(t *testing.T) {
	city := []string{"/city/topo", "/city/local"}
	rig := []string{"/city/topo", "/city/local", "/rig/topo", "/rig/local"}

	got := rigExclusiveLayers(rig, city)
	if len(got) != 2 {
		t.Fatalf("got %d layers, want 2", len(got))
	}
	if got[0] != "/rig/topo" || got[1] != "/rig/local" {
		t.Errorf("got %v, want [/rig/topo /rig/local]", got)
	}
}

func TestRigExclusiveLayersNoCityPrefix(t *testing.T) {
	// Rig shorter than city → no exclusive layers.
	got := rigExclusiveLayers([]string{"/x"}, []string{"/a", "/b"})
	if got != nil {
		t.Errorf("got %v, want nil", got)
	}
}

func TestQualifyPool(t *testing.T) {
	cityBindingCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "maintenance"},
	}}
	cityNoBindingCfg := &config.City{Agents: []config.Agent{
		{Name: "dog"},
	}}
	rigBindingCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "foo", Dir: "api"},
	}}
	ambiguousCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "gastown"},
		{Name: "dog", BindingName: "maintenance"},
	}}
	importedOnlyCollisionCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "maintenance", SourceDir: "/city/packs/maintenance"},
		{Name: "dog", BindingName: "gastown", SourceDir: "/city/packs/gastown"},
	}}
	importedShadowCfg := &config.City{Agents: []config.Agent{
		{Name: "dog"},
		{Name: "dog", BindingName: "maintenance", SourceDir: "/city/packs/maintenance"},
		{Name: "dog", BindingName: "gastown", SourceDir: "/city/packs/gastown"},
	}}
	materializedPackCfg := &config.City{Agents: []config.Agent{
		{Name: "dog"},
		{Name: "dog", BindingName: "dolt", PackName: "dolt", SourceDir: "/city/.gc/system/packs/bd/dolt"},
	}}
	transitiveNestedPackCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "wrapper", PackName: "gastown", SourceDir: "/repo/examples/gastown/packs/gastown"},
		{Name: "dog", BindingName: "dolt", PackName: "dolt", SourceDir: "/city/.gc/system/packs/bd/dolt"},
	}}
	transitiveClosureCfg := &config.City{Agents: []config.Agent{
		{Name: "mayor", BindingName: "wrapper", PackName: "gastown", SourceDir: "/repo/examples/gastown/packs/gastown"},
		{Name: "dog", BindingName: "wrapper", PackName: "maintenance", SourceDir: "/repo/examples/gastown/packs/maintenance"},
		{Name: "dog", BindingName: "dolt", PackName: "dolt", SourceDir: "/city/.gc/system/packs/bd/dolt"},
	}}
	sameTailShadowForkCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "fork", PackName: "gastown", SourceDir: "/city/packs/gastown"},
		{Name: "dog", BindingName: "gastown", PackName: "gastown", SourceDir: "/city/.gc/system/packs/gastown"},
	}}
	rigWithCityFallbackCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "maintenance"},
	}}
	rigShadowCfg := &config.City{Agents: []config.Agent{
		{Name: "dog", BindingName: "maintenance"},
		{Name: "dog", BindingName: "foo", Dir: "api"},
	}}

	tests := []struct {
		name          string
		cfg           *config.City
		pool, rig     string
		sourceDirHint string
		want          string
		wantErr       string
	}{
		// Existing behavior preserved when cfg is nil (call sites that
		// don't have a loaded city, e.g. TestOrderRun fixtures).
		{"nil cfg city order", nil, "dog", "", "", "dog", ""},
		{"nil cfg rig order", nil, "polecat", "demo-repo", "", "demo-repo/polecat", ""},
		{"nil cfg pre-rig-qualified", nil, "demo-repo/polecat", "demo-repo", "", "demo-repo/polecat", ""},

		// Already-qualified passthroughs.
		{"already rig-qualified passthrough", cityBindingCfg, "demo-repo/dog", "", "", "demo-repo/dog", ""},
		{"already binding-qualified passthrough", cityBindingCfg, "maintenance.dog", "", "", "maintenance.dog", ""},
		{"binding-qualified gets rig prefix", rigBindingCfg, "foo.dog", "api", "", "api/foo.dog", ""},

		// City-order binding lookup (the bug fix).
		{"city order resolves binding", cityBindingCfg, "dog", "", "", "maintenance.dog", ""},
		{"city order no binding agent", cityNoBindingCfg, "dog", "", "", "dog", ""},
		{"city order miss falls through", cityBindingCfg, "wolf", "", "", "wolf", ""},
		{"city local shadow wins without hint", importedShadowCfg, "dog", "", "", "dog", ""},
		{"no hint stays ambiguous", importedOnlyCollisionCfg, "dog", "", "", "", `ambiguous pool "dog" for city order: matches maintenance.dog, gastown.dog`},
		{"source hint beats city shadow", importedShadowCfg, "dog", "", "/city/packs/maintenance", "maintenance.dog", ""},
		{"source hint beats sibling import collision", importedShadowCfg, "dog", "", "/city/packs/gastown", "gastown.dog", ""},
		{"source checkout hint matches materialized same pack", materializedPackCfg, "dog", "", "/repo/examples/bd/dolt", "dolt.dog", ""},
		{"source hint ignores unrelated nested materialized pack", transitiveNestedPackCfg, "dog", "", "/repo/examples/gastown/packs/gastown", "wrapper.dog", ""},
		{"source hint carries transitive import binding context", transitiveClosureCfg, "dog", "", "/repo/examples/gastown/packs/gastown", "wrapper.dog", ""},

		// Distinct packs sharing the same two-component source tail (a
		// city-local fork plus the builtin pack materialized under
		// .gc/system) must resolve by exact SourceDir, not go ambiguous
		// because the other pack tail-matches.
		{"same-tail distinct packs prefer exact fork source", sameTailShadowForkCfg, "dog", "", "/city/packs/gastown", "fork.dog", ""},
		{"same-tail distinct packs prefer exact materialized source", sameTailShadowForkCfg, "dog", "", "/city/.gc/system/packs/gastown", "gastown.dog", ""},

		// Rig-order binding lookup.
		{"rig order resolves binding", rigBindingCfg, "dog", "api", "", "api/foo.dog", ""},
		{"rig order falls back to city binding", rigWithCityFallbackCfg, "dog", "api", "", "maintenance.dog", ""},
		{"rig order binding-qualified city fallback", rigWithCityFallbackCfg, "maintenance.dog", "api", "", "maintenance.dog", ""},
		{"rig order local binding shadows city fallback", rigShadowCfg, "dog", "api", "", "api/foo.dog", ""},

		// Ambiguity is a hard failure — dispatch must not recreate the
		// original bare-name route/scaler mismatch.
		{"ambiguous bindings fail", ambiguousCfg, "dog", "", "", "", `ambiguous pool "dog" for city order: matches gastown.dog, maintenance.dog`},

		// Unresolved dotted pools preserve the legacy pass-through behavior.
		{"unresolved dotted pool passes through", cityBindingCfg, "team.alpha", "", "", "team.alpha", ""},

		// Empty/edge cases.
		{"empty cfg agents", &config.City{}, "dog", "", "", "dog", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := qualifyPool(tt.pool, tt.rig, tt.cfg, tt.sourceDirHint)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("qualifyPool(%q, %q, cfg) error = nil, want %q", tt.pool, tt.rig, tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Fatalf("qualifyPool(%q, %q, cfg) error = %q, want %q", tt.pool, tt.rig, err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("qualifyPool(%q, %q, cfg) error = %v", tt.pool, tt.rig, err)
			}
			if got != tt.want {
				t.Errorf("qualifyPool(%q, %q, cfg) = %q, want %q", tt.pool, tt.rig, got, tt.want)
			}
		})
	}
}

// --- city pack layer tests ---

func TestBuildOrderDispatcherUsesProviderAwareFileStore(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")

	cityDir := t.TempDir()
	layerDir := filepath.Join(cityDir, "formulas")
	orderDir := filepath.Join(cityDir, "orders")
	for _, dir := range []string{layerDir, orderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(orderDir, "file-order.toml"), `[order]
formula = "test-formula"
trigger = "cooldown"
interval = "1m"
pool = "worker"
`)
	formulaText, err := os.ReadFile(filepath.Join(sharedTestFormulaDir, "test-formula.toml"))
	if err != nil {
		t.Fatalf("ReadFile(test-formula): %v", err)
	}
	writeFile(t, filepath.Join(layerDir, "test-formula.toml"), string(formulaText))

	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{layerDir},
		},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, cityDir, cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity: %v", err)
	}
	work := workBeadByOrderLabel(t, store, "order-run:file-order")
	if work.Metadata["gc.routed_to"] != "worker" {
		t.Errorf("gc.routed_to = %q, want %q", work.Metadata["gc.routed_to"], "worker")
	}
}

func TestBuildOrderDispatcherRigOrderUsesRigFileStore(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	cityLayer := filepath.Join(cityDir, "formulas")
	rigLayer := filepath.Join(rigDir, "formulas")
	orderDir := filepath.Join(rigDir, "orders")
	for _, dir := range []string{cityLayer, rigLayer, orderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(orderDir, "rig-digest.toml"), `[order]
formula = "test-formula"
trigger = "cooldown"
interval = "1m"
pool = "worker"
`)
	formulaText, err := os.ReadFile(filepath.Join(sharedTestFormulaDir, "test-formula.toml"))
	if err != nil {
		t.Fatalf("ReadFile(test-formula): %v", err)
	}
	writeFile(t, filepath.Join(rigLayer, "test-formula.toml"), string(formulaText))
	if err := ensureScopedFileStoreLayout(cityDir); err != nil {
		t.Fatal(err)
	}
	if err := ensurePersistedScopeLocalFileStore(cityDir); err != nil {
		t.Fatal(err)
	}
	if err := ensurePersistedScopeLocalFileStore(rigDir); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "demo", Prefix: "ct"},
		FormulaLayers: config.FormulaLayers{
			City: []string{cityLayer},
			Rigs: map[string][]string{
				"frontend": {cityLayer, rigLayer},
			},
		},
		Rigs: []config.Rig{{
			Name:   "frontend",
			Path:   "frontend",
			Prefix: "fe",
		}},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, cityDir, cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	cityStore, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity(city): %v", err)
	}
	cityRuns := trackingBeads(t, cityStore, "order-run:rig-digest:rig:frontend")
	if len(cityRuns) != 0 {
		t.Fatalf("city store has %d rig order bead(s), want 0", len(cityRuns))
	}

	rigStore, err := openStoreAtForCity(rigDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity(rig): %v", err)
	}
	work := workBeadByOrderLabel(t, rigStore, "order-run:rig-digest:rig:frontend")
	if work.Metadata["gc.routed_to"] != "frontend/worker" {
		t.Errorf("gc.routed_to = %q, want %q", work.Metadata["gc.routed_to"], "frontend/worker")
	}
}

func TestBuildOrderDispatcherRigOrderCityPoolUsesCityFileStore(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	cityLayer := filepath.Join(cityDir, "formulas")
	rigLayer := filepath.Join(rigDir, "formulas")
	orderDir := filepath.Join(rigDir, "orders")
	for _, dir := range []string{cityLayer, rigLayer, orderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(orderDir, "rig-digest.toml"), `[order]
formula = "test-formula"
trigger = "cooldown"
interval = "1m"
pool = "dog"
`)
	formulaText, err := os.ReadFile(filepath.Join(sharedTestFormulaDir, "test-formula.toml"))
	if err != nil {
		t.Fatalf("ReadFile(test-formula): %v", err)
	}
	writeFile(t, filepath.Join(rigLayer, "test-formula.toml"), string(formulaText))
	if err := ensureScopedFileStoreLayout(cityDir); err != nil {
		t.Fatal(err)
	}
	if err := ensurePersistedScopeLocalFileStore(cityDir); err != nil {
		t.Fatal(err)
	}
	if err := ensurePersistedScopeLocalFileStore(rigDir); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "demo", Prefix: "ct"},
		Agents: []config.Agent{{
			Name:        "dog",
			BindingName: "maintenance",
		}},
		FormulaLayers: config.FormulaLayers{
			City: []string{cityLayer},
			Rigs: map[string][]string{
				"frontend": {cityLayer, rigLayer},
			},
		},
		Rigs: []config.Rig{{
			Name:   "frontend",
			Path:   "frontend",
			Prefix: "fe",
		}},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, cityDir, cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	cityStore, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity(city): %v", err)
	}
	work := workBeadByOrderLabel(t, cityStore, "order-run:rig-digest:rig:frontend")
	if work.Metadata["gc.routed_to"] != "maintenance.dog" {
		t.Errorf("city work gc.routed_to = %q, want maintenance.dog", work.Metadata["gc.routed_to"])
	}

	rigStore, err := openStoreAtForCity(rigDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity(rig): %v", err)
	}
	rigRuns := trackingBeads(t, rigStore, "order-run:rig-digest:rig:frontend")
	if len(rigRuns) != 0 {
		t.Fatalf("rig store has %d city-pool order bead(s), want 0", len(rigRuns))
	}
}

func TestBuildOrderDispatcherRigOrderHonorsLegacyCityRunHistory(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	cityLayer := filepath.Join(cityDir, "formulas")
	rigLayer := filepath.Join(rigDir, "formulas")
	orderDir := filepath.Join(rigDir, "orders")
	for _, dir := range []string{cityLayer, rigLayer, orderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(orderDir, "rig-digest.toml"), `[order]
formula = "test-formula"
trigger = "cooldown"
interval = "24h"
pool = "worker"
`)
	formulaText, err := os.ReadFile(filepath.Join(sharedTestFormulaDir, "test-formula.toml"))
	if err != nil {
		t.Fatalf("ReadFile(test-formula): %v", err)
	}
	writeFile(t, filepath.Join(rigLayer, "test-formula.toml"), string(formulaText))
	if err := ensureScopedFileStoreLayout(cityDir); err != nil {
		t.Fatal(err)
	}
	if err := ensurePersistedScopeLocalFileStore(cityDir); err != nil {
		t.Fatal(err)
	}
	if err := ensurePersistedScopeLocalFileStore(rigDir); err != nil {
		t.Fatal(err)
	}

	cityStore, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity(city): %v", err)
	}
	if _, err := cityStore.Create(beads.Bead{
		Title:  "legacy rig digest run",
		Type:   "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels: []string{"order-run:rig-digest:rig:frontend"},
	}); err != nil {
		t.Fatalf("Create(legacy city run): %v", err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "demo", Prefix: "ct"},
		FormulaLayers: config.FormulaLayers{
			City: []string{cityLayer},
			Rigs: map[string][]string{
				"frontend": {cityLayer, rigLayer},
			},
		},
		Rigs: []config.Rig{{
			Name:   "frontend",
			Path:   "frontend",
			Prefix: "fe",
		}},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, cityDir, cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	rigStore, err := openStoreAtForCity(rigDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity(rig): %v", err)
	}
	rigRuns := trackingBeads(t, rigStore, "order-run:rig-digest:rig:frontend")
	if len(rigRuns) != 0 {
		t.Fatalf("rig store has %d new run bead(s), want 0 because legacy city run is still inside cooldown", len(rigRuns))
	}
}

func TestOrderDispatchSkipsRigOrderWhenLegacyCityFallbackUnavailable(t *testing.T) {
	rigStore := beads.NewMemStore()
	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         "rig-digest",
			Rig:          "frontend",
			Trigger:      "cooldown",
			Interval:     "1m",
			Formula:      "test-formula",
			Pool:         "worker",
			FormulaLayer: sharedTestFormulaDir,
		}},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			if target.ScopeKind == "city" {
				return nil, fmt.Errorf("legacy city store unavailable")
			}
			return rigStore, nil
		},
		execRun:    shellExecRunner,
		rec:        events.Discard,
		stderr:     stderr,
		maxTimeout: time.Minute,
		cfg: &config.City{
			Rigs: []config.Rig{{
				Name: "frontend",
				Path: "frontend",
			}},
		},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	rigRuns := trackingBeads(t, rigStore, "order-run:rig-digest:rig:frontend")
	if len(rigRuns) != 0 {
		t.Fatalf("rig store has %d new run bead(s), want 0 when legacy city fallback cannot be checked", len(rigRuns))
	}
	if !strings.Contains(stderr.String(), "legacy city store") {
		t.Fatalf("stderr missing legacy fallback error:\n%s", stderr.String())
	}
}

func TestOrderDispatchSkipsRigEventWhenLegacyCursorReadFails(t *testing.T) {
	rigStore := beads.NewMemStore()
	legacyStore := labelFailListStore{
		Store:     beads.NewMemStore(),
		failLabel: "order-run:release-watch:rig:frontend",
	}
	eventLog := events.NewFake()
	eventLog.Record(events.Event{Type: events.BeadClosed, Actor: "test"})

	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:    "release-watch",
			Rig:     "frontend",
			Trigger: "event",
			On:      events.BeadClosed,
			Exec:    "true",
			Pool:    "worker",
			Timeout: "1m",
		}},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			if target.ScopeKind == "city" {
				return legacyStore, nil
			}
			return rigStore, nil
		},
		ep:      eventLog,
		execRun: successfulExec,
		rec:     events.Discard,
		stderr:  stderr,
		cfg: &config.City{
			Rigs: []config.Rig{{
				Name: "frontend",
				Path: "frontend",
			}},
		},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	rigRuns := trackingBeads(t, rigStore, "order-run:release-watch:rig:frontend")
	if len(rigRuns) != 0 {
		t.Fatalf("rig store has %d new run bead(s), want 0 when legacy event cursor cannot be read", len(rigRuns))
	}
	if !strings.Contains(stderr.String(), "event cursor") {
		t.Fatalf("stderr missing event cursor error:\n%s", stderr.String())
	}
}

func TestOrderDispatchSkipsRigConditionWhenLegacyOpenWorkReadFails(t *testing.T) {
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rigStore := beads.NewMemStore()
	legacyStore := openWorkFailListStore{Store: beads.NewMemStore()}

	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:    "rig-digest",
			Rig:     "frontend",
			Trigger: "condition",
			Check:   "true",
			Exec:    "true",
			Pool:    "worker",
			Timeout: "1m",
		}},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			if target.ScopeKind == "city" {
				return legacyStore, nil
			}
			return rigStore, nil
		},
		execRun: successfulExec,
		rec:     events.Discard,
		stderr:  stderr,
		cfg: &config.City{
			Rigs: []config.Rig{{
				Name: "frontend",
				Path: rigDir,
			}},
		},
	}

	m.dispatch(context.Background(), cityDir, time.Now())
	m.drain(context.Background())

	rigRuns := trackingBeads(t, rigStore, "order-run:rig-digest:rig:frontend")
	if len(rigRuns) != 0 {
		t.Fatalf("rig store has %d new run bead(s), want 0 when legacy open-work state cannot be read", len(rigRuns))
	}
	if !strings.Contains(stderr.String(), "open work") {
		t.Fatalf("stderr missing open-work error:\n%s", stderr.String())
	}
}

func TestOrderDispatchConditionUsesScopedEnv(t *testing.T) {
	cityDir := normalizePathForCompare(t.TempDir())
	store := beads.NewMemStore()
	if err := os.WriteFile(filepath.Join(cityDir, "scoped-marker"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check := platformCommand(
		fmt.Sprintf(
			`test "$GC_CITY_PATH" = '%s' && test "$GC_STORE_ROOT" = '%s' && test "$GC_STORE_SCOPE" = city && test "$(pwd -P)" = "$(cd '%s' && pwd -P)" && test -f scoped-marker`,
			cityDir,
			cityDir,
			cityDir,
		),
		fmt.Sprintf(
			`if ($env:GC_CITY_PATH -eq %s -and $env:GC_STORE_ROOT -eq %s -and $env:GC_STORE_SCOPE -eq 'city' -and (Get-Location).ProviderPath -eq (Resolve-Path -LiteralPath %s).ProviderPath -and (Test-Path -LiteralPath 'scoped-marker' -PathType Leaf)) { exit 0 }; exit 1`,
			psLiteral(cityDir),
			psLiteral(cityDir),
			psLiteral(cityDir),
		),
	)
	ran := make(chan struct{}, 1)
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran <- struct{}{}
		return nil, nil
	}
	aa := []orders.Order{{
		Name:    "scoped-check",
		Trigger: "condition",
		Check:   check,
		Exec:    "true",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), cityDir, time.Now())

	awaitClose(t, ran, "condition order dispatching with scoped cwd/env")
}

func TestOrderDispatchSkipsRigCooldownWhenLegacyOpenWorkReadFails(t *testing.T) {
	rigStore := beads.NewMemStore()
	// The LAST-RUN read is what fails here, so the fixture fails only the
	// `order-run:` label query LastRunAcross issues. The gate's own index read
	// succeeds — that is the point: this test pins the last-run path, and its
	// sibling above pins the gate path.
	legacyStore := labelFailListStore{
		Store:     beads.NewMemStore(),
		failLabel: "order-run:rig-digest:rig:frontend",
	}

	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         "rig-digest",
			Rig:          "frontend",
			Trigger:      "cooldown",
			Interval:     "1m",
			Formula:      "test-formula",
			Pool:         "worker",
			FormulaLayer: sharedTestFormulaDir,
		}},
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			if target.ScopeKind == "city" {
				return legacyStore, nil
			}
			return rigStore, nil
		},
		execRun:    shellExecRunner,
		rec:        events.Discard,
		stderr:     stderr,
		maxTimeout: time.Minute,
		cfg: &config.City{
			Rigs: []config.Rig{{
				Name: "frontend",
				Path: "frontend",
			}},
		},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	rigRuns := trackingBeads(t, rigStore, "order-run:rig-digest:rig:frontend")
	if len(rigRuns) != 0 {
		t.Fatalf("rig store has %d new run bead(s), want 0 when legacy last-run state cannot be read", len(rigRuns))
	}
	if !strings.Contains(stderr.String(), "reading last run") {
		t.Fatalf("stderr missing last-run gate error:\n%s", stderr.String())
	}
}

func TestBuildOrderDispatcherReopensStoreForScopedFileReads(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")

	cityDir := t.TempDir()
	layerDir := filepath.Join(cityDir, "formulas")
	orderDir := filepath.Join(cityDir, "orders")
	for _, dir := range []string{layerDir, orderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(orderDir, "file-order.toml"), `[order]
formula = "test-formula"
trigger = "cooldown"
interval = "1m"
pool = "worker"
`)
	formulaText, err := os.ReadFile(filepath.Join(sharedTestFormulaDir, "test-formula.toml"))
	if err != nil {
		t.Fatalf("ReadFile(test-formula): %v", err)
	}
	writeFile(t, filepath.Join(layerDir, "test-formula.toml"), string(formulaText))

	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{layerDir},
		},
	}

	ad := buildOrderDispatcher(nil, cityDir, cfg, events.Discard, &bytes.Buffer{})
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity: %v", err)
	}
	if _, err := store.Create(beads.Bead{
		Title:  "existing work",
		Type:   "molecule", // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels: []string{"order-run:file-order"},
	}); err != nil {
		t.Fatalf("Create(existing work): %v", err)
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	results := trackingBeads(t, store, "order-run:file-order")
	tracking := 0
	for _, b := range results {
		if b.Title == "order:file-order" {
			tracking++
		}
	}
	if tracking != 0 {
		t.Fatalf("dispatcher created %d tracking bead(s) despite existing open work", tracking)
	}
}

func TestBuildOrderDispatcherCityPackLayers(t *testing.T) {
	// Simulate system formulas + pack formulas as two city layers.
	sysDir := t.TempDir()
	topoDir := t.TempDir()
	sysLayer := filepath.Join(sysDir, "formulas")
	topoLayer := filepath.Join(topoDir, "formulas")
	for _, dir := range []string{sysLayer, topoLayer} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}

	// System dir: beads-health order.
	sysOrderDir := filepath.Join(sysDir, "orders")
	if err := mkdirAll(sysOrderDir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(sysOrderDir, "beads-health.toml"), `[order]
exec = "scripts/beads-health"
trigger = "cooldown"
interval = "30s"
`)

	// Pack dir: wasteland-poll order.
	topoOrderDir := filepath.Join(topoDir, "orders")
	if err := mkdirAll(topoOrderDir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(topoOrderDir, "wasteland-poll.toml"), `[order]
exec = "scripts/wasteland-poll"
trigger = "cooldown"
interval = "2m"
`)

	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{sysLayer, topoLayer},
		},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, t.TempDir(), cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	mad := ad.(*memoryOrderDispatcher)
	if len(mad.aa) != 2 {
		t.Fatalf("got %d orders, want 2; stderr: %s", len(mad.aa), stderr.String())
	}

	names := map[string]bool{}
	for _, a := range mad.aa {
		names[a.Name] = true
	}
	if !names["beads-health"] {
		t.Error("missing beads-health order")
	}
	if !names["wasteland-poll"] {
		t.Error("missing wasteland-poll order")
	}
}

func TestBuildOrderDispatcherCityPackWithOverride(t *testing.T) {
	// Same two-layer setup, plus a config override on wasteland-poll interval.
	sysDir := t.TempDir()
	topoDir := t.TempDir()
	sysLayer := filepath.Join(sysDir, "formulas")
	topoLayer := filepath.Join(topoDir, "formulas")
	for _, dir := range []string{sysLayer, topoLayer} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}

	sysOrderDir := filepath.Join(sysDir, "orders")
	if err := mkdirAll(sysOrderDir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(sysOrderDir, "beads-health.toml"), `[order]
exec = "scripts/beads-health"
trigger = "cooldown"
interval = "30s"
`)

	topoOrderDir := filepath.Join(topoDir, "orders")
	if err := mkdirAll(topoOrderDir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(topoOrderDir, "wasteland-poll.toml"), `[order]
exec = "scripts/wasteland-poll"
trigger = "cooldown"
interval = "2m"
`)

	tenSec := "10s"
	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{sysLayer, topoLayer},
		},
		Orders: config.OrdersConfig{
			Overrides: []config.OrderOverride{
				{Name: "wasteland-poll", Interval: &tenSec},
			},
		},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, t.TempDir(), cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	mad := ad.(*memoryOrderDispatcher)
	if len(mad.aa) != 2 {
		t.Fatalf("got %d orders, want 2", len(mad.aa))
	}

	// Verify wasteland-poll interval was overridden to 10s.
	for _, a := range mad.aa {
		if a.Name == "wasteland-poll" {
			if a.Interval != "10s" {
				t.Errorf("wasteland-poll interval = %q, want %q", a.Interval, "10s")
			}
			return
		}
	}
	t.Error("wasteland-poll not found in dispatcher orders")
}

// TestBuildOrderDispatcherOverrideDisablesDropsFromDispatcher is the
// regression test for gastownhall/gascity#2191's post-override
// filterEnabledOrders behavior. Without filtering after overrides are
// applied, an order whose enabled flag is flipped to false via
// [orders.overrides] survived to the dispatcher and was treated as
// runnable — the bug that #2191 closed. See gastownhall/gascity#2202.
func TestBuildOrderDispatcherOverrideDisablesDropsFromDispatcher(t *testing.T) {
	// Two on-disk orders, both enabled by default. The config overrides
	// wasteland-poll to enabled=false; only beads-health should reach
	// the dispatcher's auto-set.
	sysDir := t.TempDir()
	topoDir := t.TempDir()

	sysFormulaDir := sysDir + "/formulas"
	sysOrdersDir := sysDir + "/orders"
	if err := mkdirAll(sysFormulaDir); err != nil {
		t.Fatal(err)
	}
	if err := mkdirAll(sysOrdersDir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, sysOrdersDir+"/beads-health.toml", `[order]
exec = "scripts/beads-health"
trigger = "cooldown"
interval = "30s"
`)

	topoFormulaDir := topoDir + "/formulas"
	topoOrdersDir := topoDir + "/orders"
	if err := mkdirAll(topoFormulaDir); err != nil {
		t.Fatal(err)
	}
	if err := mkdirAll(topoOrdersDir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, topoOrdersDir+"/wasteland-poll.toml", `[order]
exec = "scripts/wasteland-poll"
trigger = "cooldown"
interval = "2m"
`)

	disabled := false
	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{sysFormulaDir, topoFormulaDir},
		},
		Orders: config.OrdersConfig{
			Overrides: []config.OrderOverride{
				{Name: "wasteland-poll", Enabled: &disabled},
			},
		},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, t.TempDir(), cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}

	mad := ad.(*memoryOrderDispatcher)
	if len(mad.aa) != 1 {
		var names []string
		for _, a := range mad.aa {
			names = append(names, a.Name)
		}
		t.Fatalf("dispatcher orders = %d (%v), want 1 (override-disabled wasteland-poll must be filtered)", len(mad.aa), names)
	}
	if got := mad.aa[0].Name; got != "beads-health" {
		t.Fatalf("dispatcher order = %q, want %q", got, "beads-health")
	}
	for _, a := range mad.aa {
		if a.Name == "wasteland-poll" {
			t.Fatalf("wasteland-poll reached the dispatcher despite enabled=false override (this is the #2191 bug)")
		}
	}
}

func TestBuildOrderDispatcherOverrideNotFoundNonFatal(t *testing.T) {
	// Single formula layer with beads-health only.
	// Override targets wasteland-poll (nonexistent).
	// Verify beads-health is still dispatched and stderr contains warning.
	sysDir := t.TempDir()
	sysLayer := filepath.Join(sysDir, "formulas")
	sysOrderDir := filepath.Join(sysDir, "orders")
	for _, dir := range []string{sysLayer, sysOrderDir} {
		if err := mkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(sysOrderDir, "beads-health.toml"), `[order]
exec = "scripts/beads-health"
trigger = "cooldown"
interval = "30s"
`)

	tenSec := "10s"
	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{sysLayer},
		},
		Orders: config.OrdersConfig{
			Overrides: []config.OrderOverride{
				{Name: "wasteland-poll", Interval: &tenSec},
			},
		},
	}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, t.TempDir(), cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher (beads-health should still be found); stderr: %s", stderr.String())
	}

	mad := ad.(*memoryOrderDispatcher)
	if len(mad.aa) != 1 {
		t.Fatalf("got %d orders, want 1", len(mad.aa))
	}
	if mad.aa[0].Name != "beads-health" {
		t.Errorf("order name = %q, want %q", mad.aa[0].Name, "beads-health")
	}

	// Verify stderr contains the "not found" warning from ApplyOverrides.
	if !strings.Contains(stderr.String(), "not found") {
		t.Errorf("expected stderr to contain 'not found' warning, got: %s", stderr.String())
	}
}

// --- helpers ---

func mkdirAll(path string) error {
	return os.MkdirAll(path, 0o755)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeImportedDogOrderFixture(t *testing.T, cityDir string, includeCityDog bool, extraBindings ...string) {
	t.Helper()

	const orderBinding = "maintenance"
	packRoot := filepath.Join(cityDir, "packs")
	if err := os.MkdirAll(packRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	cityToml := `
[workspace]
name = "test-city"
`
	if includeCityDog {
		cityToml += `

[[agent]]
name = "dog"
scope = "city"
`
	}
	writeFile(t, filepath.Join(cityDir, "city.toml"), cityToml)

	formulaText, err := os.ReadFile(filepath.Join(sharedTestFormulaDir, "test-formula.toml"))
	if err != nil {
		t.Fatalf("ReadFile(test-formula): %v", err)
	}

	allBindings := append([]string{orderBinding}, extraBindings...)
	var packToml strings.Builder
	packToml.WriteString(`
[pack]
name = "test-city"
schema = 1
`)

	for _, binding := range allBindings {
		packDir := filepath.Join(packRoot, binding)
		if err := os.MkdirAll(filepath.Join(packDir, "orders"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(packDir, "formulas"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(packDir, "pack.toml"), `
[pack]
name = "`+binding+`"
schema = 1

[[agent]]
name = "dog"
scope = "city"
`)
		if binding == orderBinding {
			writeFile(t, filepath.Join(packDir, "orders", "digest.toml"), `
[order]
formula = "test-formula"
trigger = "cooldown"
interval = "24h"
pool = "dog"
`)
			writeFile(t, filepath.Join(packDir, "formulas", "test-formula.toml"), string(formulaText))
		}
		packToml.WriteString(`
[imports.` + binding + `]
source = "./packs/` + binding + `"
`)
	}

	writeFile(t, filepath.Join(cityDir, "pack.toml"), packToml.String())
}

func loadImportedDogOrders(t *testing.T, cityDir string) (*config.City, []orders.Order) {
	t.Helper()

	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}

	var stderr bytes.Buffer
	aa, err := scanAllOrders(cityDir, cfg, &stderr, "gc order list")
	if err != nil {
		t.Fatalf("scanAllOrders: %v; stderr: %s", err, stderr.String())
	}
	found := false
	for _, order := range aa {
		if order.Name == "digest" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("scanAllOrders() missing digest order (%#v)", aa)
	}
	return cfg, aa
}

// memRecorder records events in memory for test assertions.
// mu guards events against concurrent Record/hasType/hasSubject calls from
// dispatchOne goroutines and the test goroutine.
type memRecorder struct {
	mu     sync.Mutex
	events []events.Event
}

func (r *memRecorder) Record(e events.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *memRecorder) hasType(typ string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Type == typ {
			return true
		}
	}
	return false
}

func (r *memRecorder) hasSubject(subject string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Subject == subject {
			return true
		}
	}
	return false
}

// --- dedup / tracking bead lifecycle tests ---

func TestOrderDispatchClosesTrackingBead(t *testing.T) {
	store := strictCloseReasonStore{Store: beads.NewMemStore()}
	var rec memRecorder

	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		return []byte("ok\n"), nil
	}

	aa := []orders.Order{{
		Name:     "health-check",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/health.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, &rec)

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	// Tracking bead should be closed after dispatch completes.
	all := trackingBeads(t, store, "order-run:health-check")
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "order-run:health-check" {
				if b.Status != "closed" {
					t.Errorf("tracking bead status = %q, want %q", b.Status, "closed")
				}
				if got := b.Metadata["close_reason"]; got != completedOrderTrackingCloseReason {
					t.Errorf("close_reason = %q, want %q", got, completedOrderTrackingCloseReason)
				}
				return
			}
		}
	}
	t.Error("tracking bead not found")
}

// A failed exec order still closes its tracking bead, but the close_reason must
// say it failed and why. Before, every close carried the success sentence, so a
// failing order and a healthy one read the same in the dispatch history.
func TestOrderDispatchFailedExecClosesTrackingBeadWithFailureReason(t *testing.T) {
	tests := []struct {
		name  string
		order orders.Order
		run   ExecRunner
		// wantInReason are the fragments the close_reason must carry.
		wantInReason []string
	}{
		{
			name:  "non-zero exit names the status and the output tail",
			order: orders.Order{Name: "exits-nonzero", Trigger: "cooldown", Interval: "1m", Exec: "scripts/fail.sh"},
			run: func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
				return []byte("disk full\n"), errors.New("exit status 3")
			},
			wantInReason: []string{"failed", "exit status 3", "disk full"},
		},
		{
			name:  "failure to start names the start error",
			order: orders.Order{Name: "cannot-start", Trigger: "cooldown", Interval: "1m", Exec: "scripts/missing.sh"},
			run: func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
				return nil, errors.New("fork/exec scripts/missing.sh: no such file or directory")
			},
			wantInReason: []string{"failed", "no such file or directory"},
		},
		{
			// A script's output is arbitrary bytes. A NUL byte or a rune cut in
			// half in the tail must not keep the tracking bead from closing.
			name:  "output with a NUL byte and a half rune still closes the bead",
			order: orders.Order{Name: "binary-output", Trigger: "cooldown", Interval: "1m", Exec: "scripts/binary.sh"},
			run: func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
				return []byte("disk\x00 full \xe2\x82"), errors.New("exit status 4")
			},
			wantInReason: []string{"failed", "exit status 4", "disk", "full"},
		},
		{
			name:  "timeout names the timeout",
			order: orders.Order{Name: "times-out", Trigger: "cooldown", Interval: "1m", Exec: "scripts/slow.sh", Timeout: "100ms"},
			run: func(ctx context.Context, _, _ string, _ []string) ([]byte, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
			wantInReason: []string{"failed", "order timeout of 100ms exceeded"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := strictCloseReasonStore{Store: beads.NewMemStore()}
			ad := buildOrderDispatcherFromListExec([]orders.Order{tt.order}, store, nil, tt.run, &memRecorder{})

			ad.dispatch(context.Background(), t.TempDir(), time.Now())
			ad.drain(context.Background())

			all := trackingBeads(t, store, "order-run:"+tt.order.Name)
			if len(all) != 1 {
				t.Fatalf("tracking beads = %d, want 1", len(all))
			}
			got := all[0]
			if got.Status != "closed" {
				t.Errorf("tracking bead status = %q, want closed", got.Status)
			}
			reason := got.Metadata["close_reason"]
			if reason == completedOrderTrackingCloseReason {
				t.Errorf("close_reason = %q, the success sentence, for a failed order", reason)
			}
			for _, want := range tt.wantInReason {
				if !strings.Contains(reason, want) {
					t.Errorf("close_reason = %q, want it to contain %q", reason, want)
				}
			}
		})
	}
}

func TestOrderDispatchSkipsOpenWork(t *testing.T) {
	store := beads.NewMemStore()

	// Seed an open wisp (non-tracking bead) for this order.
	_, err := store.Create(beads.Bead{
		Title:  "mol-do-work", // not "order:my-auto" → counts as real work
		Type:   "molecule",    // the run's pour root: an order-run label alone is no run (mc-v8g4p)
		Labels: []string{"order-run:my-auto"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "my-auto",
		Trigger:  "cooldown",
		Interval: "1s", // short cooldown — would fire if not deduped
		Exec:     "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if ran {
		t.Error("exec should not have run — open work exists")
	}

	// No new beads should have been created (only the seed).
	all, _ := store.ListOpen()
	if len(all) != 1 {
		t.Errorf("expected 1 bead (seed only), got %d", len(all))
	}
}

func TestOrderDispatchSkipsOpenTrackingBeadForConditionOrder(t *testing.T) {
	store := beads.NewMemStore()

	_, err := store.Create(beads.Bead{
		Title:  "order:my-auto",
		Labels: []string{"order-run:my-auto", labelOrderTracking},
	})
	if err != nil {
		t.Fatal(err)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:    "my-auto",
		Trigger: "condition",
		Check:   "true",
		Exec:    "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	if ran {
		t.Error("exec should not have run while an order-tracking bead is open")
	}
}

func TestOrderDispatchFiresAfterWorkClosed(t *testing.T) {
	store := beads.NewMemStore()

	// Seed a CLOSED wisp — should not block new dispatch.
	b, err := store.Create(beads.Bead{
		Title:  "mol-do-work",
		Labels: []string{"order-run:my-auto"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(b.ID); err != nil {
		t.Fatal(err)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "my-auto",
		Trigger:  "cooldown",
		Interval: "1s",
		Exec:     "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	// Use a future "now" so cooldown trigger sees the seed bead as old enough.
	ad.dispatch(context.Background(), t.TempDir(), time.Now().Add(5*time.Second))
	ad.drain(context.Background())

	if !ran {
		t.Error("exec should have run — all previous work is closed")
	}
}

// TestOrderDispatchOpenWispRootDoesNotBlockRedispatch reproduces the
// formula+pool auto-dispatch failure tracked by ga-lo8c (continuation of
// closed ga-jra). After a city restart, the wisp root bead from a previous
// formula+pool dispatch persists in the store with status="open" and the
// "order-run:<scoped>" label (stamped by dispatchWisp at order_dispatch.go:706).
// Molecule roots are never auto-closed when their step beads complete, so
// the leftover open root permanently tripped hasOpenWorkStrict and starved
// the order's cooldown gate.
//
// In-flight dispatch is signaled by the tracking bead (carries both
// "order-run:<scoped>" AND labelOrderTracking). Wisp roots carry only the
// former — distinguishing the two is the fix.
func TestOrderDispatchOpenWispRootDoesNotBlockRedispatch(t *testing.T) {
	store := beads.NewMemStore()

	// Simulate post-restart state: an open wisp root from the prior
	// formula+pool dispatch. The tracking bead from that dispatch was
	// already closed by dispatchOne's deferred Close, but the molecule
	// root remains open because nothing in the dispatch path closes it.
	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-formula-pool-work",
		Type:   "molecule",
		Labels: []string{"order-run:my-pool-order"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wispRoot.Status == "closed" {
		t.Fatalf("seed wisp root should be open, got status=%q", wispRoot.Status)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "my-pool-order",
		Trigger:  "cooldown",
		Interval: "1s",
		Exec:     "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	// Future "now" so cooldown evaluates Due=true (LastRun = wispRoot.CreatedAt).
	ad.dispatch(context.Background(), t.TempDir(), time.Now().Add(5*time.Second))
	ad.drain(context.Background())

	if !ran {
		t.Fatal("exec should have run — an open wisp root (no labelOrderTracking) " +
			"is leftover state, not in-flight work, and must not block re-dispatch")
	}
}

// listIncludingClosedStore forces List to include closed beads regardless of
// the caller's IncludeClosed setting. Production stores honor IncludeClosed:
// false, but hasOpenWorkStrict's defensive status check must still skip closed
// beads if a store implementation (or a stale cache) returns them.
type listIncludingClosedStore struct {
	beads.Store
}

func (s listIncludingClosedStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	q.IncludeClosed = true
	return s.Store.List(q)
}

// TestHasOpenWorkStrictSkipsClosedTrackingBead covers the defensive
// status-closed branch in hasOpenWorkStrict (cmd/gc/order_dispatch.go:802-803).
// The standard query passes IncludeClosed: false, so closed beads normally
// don't reach the loop — but a misbehaving store (or a stale CachingStore
// view) could leak one through. If hasOpenWorkStrict didn't skip closed
// beads, a completed tracking bead would permanently block re-dispatch — the
// same failure shape ga-lo8c hit with leftover wisp roots.
func TestHasOpenWorkStrictSkipsClosedTrackingBead(t *testing.T) {
	base := beads.NewMemStore()
	store := listIncludingClosedStore{Store: base}

	b, err := store.Create(beads.Bead{
		Title:  "order:my-order",
		Labels: []string{"order-run:my-order", labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("seed bead: %v", err)
	}
	if err := store.Close(b.ID); err != nil {
		t.Fatalf("close seed bead: %v", err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "my-order", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if has {
		t.Fatal("closed tracking bead must not count as in-flight work; " +
			"the defensive status filter at order_dispatch.go:802 should skip it")
	}
}

// TestHasOpenWorkStrictBlocksOnWispWithOpenChildren is the regression guard
// for tr-kds01: the deacon's cooldown gate fired a new digest wisp every 24h
// even when the prior wisp's step beads had never been picked up by the pool
// agent. The leftover open wisp root (no labelOrderTracking) is normally
// treated as orphan state (ga-jra/ga-lo8c). But when the wisp's child step
// beads are still open, the wisp is in-flight work — the pool agent simply
// hasn't completed it yet — and the gate must block.
func TestHasOpenWorkStrictBlocksOnWispWithOpenChildren(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Step bead still open — pool agent hasn't picked it up yet.
	if _, err := store.Create(beads.Bead{
		Title:    "determine-period",
		ParentID: wispRoot.ID,
	}); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("wisp root with open child step beads must count as in-flight; " +
			"the gate ignored them and the next cooldown tick poured a duplicate wisp (tr-kds01)")
	}
}

// TestStoreHasOpenDescendantsUsesMembershipFastPath proves the #2893
// optimization: an open descendant reachable ONLY by its gc.root_bead_id
// membership metadata (no ParentID, no dependency edge) is found in a single
// metadata-filtered List, without the O(tree) per-node ParentID/DepList walk.
// Because the descendant has no walkable edge to the root, a true result can
// only come from the membership fast path.
func TestStoreHasOpenDescendantsUsesMembershipFastPath(t *testing.T) {
	store := beads.NewMemStore()

	root, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Open member tied to the root only by membership metadata.
	if _, err := store.Create(beads.Bead{
		Title:    "determine-period",
		Metadata: map[string]string{"gc.root_bead_id": root.ID},
	}); err != nil {
		t.Fatal(err)
	}

	has, err := storeHasOpenDescendants(store, root.ID, nil)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants: %v", err)
	}
	if !has {
		t.Fatal("open member carrying gc.root_bead_id must count as in-flight via the membership fast path")
	}
}

// TestStoreHasOpenDescendantsMembershipOrphanAllClosed guards against false
// positives: when every member carries gc.root_bead_id but all are closed, the
// root is an orphan (ga-jra/ga-lo8c) and must NOT count as in-flight work, so a
// later cooldown tick can re-dispatch.
func TestStoreHasOpenDescendantsMembershipOrphanAllClosed(t *testing.T) {
	store := beads.NewMemStore()

	root, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "determine-period",
		Metadata: map[string]string{"gc.root_bead_id": root.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(child.ID); err != nil {
		t.Fatalf("close member: %v", err)
	}

	has, err := storeHasOpenDescendants(store, root.ID, nil)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants: %v", err)
	}
	if has {
		t.Fatal("all-closed membership is an orphan root and must not count as in-flight work")
	}
}

// TestStoreHasOpenDescendantsFallsBackWithoutMembershipMetadata proves the
// fallback: a descendant materialized before gc.root_bead_id stamping is linked
// only by ParentID and carries no membership metadata. The metadata List
// returns nothing, so the gate must fall back to the authoritative tree walk
// and still find the open child — behavior is byte-identical to the historical
// implementation for un-stamped data.
func TestStoreHasOpenDescendantsFallsBackWithoutMembershipMetadata(t *testing.T) {
	store := beads.NewMemStore()

	root, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Open child linked only by ParentID — no gc.root_bead_id (pre-stamp data).
	if _, err := store.Create(beads.Bead{
		Title:    "determine-period",
		ParentID: root.ID,
	}); err != nil {
		t.Fatal(err)
	}

	has, err := storeHasOpenDescendants(store, root.ID, nil)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants: %v", err)
	}
	if !has {
		t.Fatal("ParentID-linked open child without membership metadata must be found via the walk fallback")
	}
}

// TestStoreHasOpenDescendantsFallsBackOnPartialStampMembership guards the
// single-flight safety of a partial-stamp molecule: some steps carry
// gc.root_bead_id (a nested sub-molecule) while sibling ParentID-only steps do
// not. When every stamped member is closed but an un-stamped sibling is still
// open, the membership set is non-empty yet has no open member — the gate must
// still fall back to the walk and report in-flight work, not declare the root
// idle (which would re-dispatch while work is in flight).
func TestStoreHasOpenDescendantsFallsBackOnPartialStampMembership(t *testing.T) {
	base := beads.NewMemStore()
	store := listIncludingClosedStore{Store: base}

	root, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A stamped member (e.g. a nested sub-molecule) that is CLOSED.
	stamped, err := store.Create(beads.Bead{
		Title:    "sub-molecule",
		Metadata: map[string]string{"gc.root_bead_id": root.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(stamped.ID); err != nil {
		t.Fatalf("close stamped member: %v", err)
	}
	// A sibling step linked only by ParentID, NOT stamped, still OPEN.
	if _, err := store.Create(beads.Bead{
		Title:    "unstamped-step",
		ParentID: root.ID,
	}); err != nil {
		t.Fatal(err)
	}

	has, err := storeHasOpenDescendants(store, root.ID, nil)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants: %v", err)
	}
	if !has {
		t.Fatal("partial-stamp molecule with a closed stamped member and an open un-stamped ParentID sibling must still report in-flight via the walk fallback (single-flight false negative otherwise)")
	}
}

// TestStoreHasOpenDescendantsMembershipSkipsTransientNotification proves the
// #3102 skip predicate composes with the #2893 membership fast path: an OPEN
// stamped transient-notification bead (a nudge or mail/message chore reaped on
// its own TTL) carries gc.root_bead_id and so is returned by the membership
// List, but it must NOT wedge the single-flight gate. With skip =
// isTransientNotificationBead the fast path skips it, finds no other open
// member, and the walk fallback (which also honors skip) likewise reports the
// root idle so the order can re-dispatch.
func TestStoreHasOpenDescendantsMembershipSkipsTransientNotification(t *testing.T) {
	store := beads.NewMemStore()

	root, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// An OPEN stamped transient chore (a mail/message) tied to the root by
	// membership metadata. Without skip it would be reported as in-flight work.
	if _, err := store.Create(beads.Bead{
		Title:    "delivery-mail",
		Type:     "message",
		Metadata: map[string]string{"gc.root_bead_id": root.ID},
	}); err != nil {
		t.Fatal(err)
	}

	// Without a skip predicate the open transient member counts as in-flight.
	has, err := storeHasOpenDescendants(store, root.ID, nil)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants(nil): %v", err)
	}
	if !has {
		t.Fatal("open stamped member must count as in-flight when skip is nil")
	}

	// With isTransientNotificationBead the transient chore is skipped on the
	// membership fast path and must NOT wedge the gate.
	has, err = storeHasOpenDescendants(store, root.ID, isTransientNotificationBead)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants(skip): %v", err)
	}
	if has {
		t.Fatal("open stamped transient-notification bead must not count as in-flight on the membership fast path when skip=isTransientNotificationBead")
	}
}

func TestHasOpenWorkStrictFindsOlderInFlightWispBehindOrphanRoots(t *testing.T) {
	const formerOpenWorkProbeLimit = 50

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rows := []beads.Bead{{
		ID:        "gc-inflight-root",
		Title:     "older in-flight wisp",
		Status:    "open",
		Type:      "molecule",
		CreatedAt: base,
		UpdatedAt: base,
		Labels:    []string{"order-run:digest"},
	}, {
		ID:        "gc-inflight-child",
		Title:     "still running",
		Status:    "open",
		Type:      "task",
		ParentID:  "gc-inflight-root",
		CreatedAt: base.Add(time.Second),
		UpdatedAt: base.Add(time.Second),
	}}
	for i := 0; i < formerOpenWorkProbeLimit+1; i++ {
		created := base.Add(time.Duration(i+2) * time.Second)
		rows = append(rows, beads.Bead{
			ID:        fmt.Sprintf("gc-orphan-root-%02d", i),
			Title:     "newer orphan wisp root",
			Status:    "open",
			Type:      "molecule",
			CreatedAt: created,
			UpdatedAt: created,
			Labels:    []string{"order-run:digest"},
		})
	}
	store := beads.NewMemStoreFrom(len(rows), rows, nil)

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("older wisp with open descendants must block even after newer orphan roots exceed the old probe window")
	}
}

func TestHasOpenWorkStrictBlocksOnWispWithPartiallyClosedChildren(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	closedChild, err := store.Create(beads.Bead{
		Title:    "determine-period",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(closedChild.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "draft-digest",
		ParentID: wispRoot.ID,
	}); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("wisp root with a remaining open child step must count as in-flight work")
	}
}

func TestHasOpenWorkStrictBlocksOnWispWithOpenDescendant(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	closedChild, err := store.Create(beads.Bead{
		Title:    "prepare-submolecule",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(closedChild.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "nested-step-still-running",
		ParentID: closedChild.ID,
	}); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("wisp root with an open nested descendant must count as in-flight work")
	}
}

func TestHasOpenWorkStrictBlocksOnGraphWorkflowWispWithOpenDescendant(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "graph-workflow-digest",
		Type:   "task",
		Labels: []string{"order-run:digest"},
		Metadata: map[string]string{
			"gc.kind": "workflow",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	closedChild, err := store.Create(beads.Bead{
		Title:    "prepare-graph-step",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(closedChild.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "graph-step-still-running",
		ParentID: closedChild.ID,
	}); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("graph workflow wisp with an open nested descendant must count as in-flight work")
	}
}

func TestHasOpenWorkStrictBlocksOnGraphWorkflowTracksDependent(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "graph-workflow-digest",
		Type:   "task",
		Labels: []string{"order-run:digest"},
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	step, err := store.Create(beads.Bead{
		Title: "draft-digest",
		Metadata: map[string]string{
			"gc.root_bead_id": wispRoot.ID,
			"gc.step_ref":     "draft",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DepAdd(step.ID, wispRoot.ID, "tracks"); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("graph workflow wisp with an open tracks dependent must count as in-flight work")
	}
}

func TestHasOpenWorkStrictBlocksOnSameWorkflowGraphDependencyTypes(t *testing.T) {
	for _, depType := range []string{"blocks", "parent-child"} {
		t.Run(depType, func(t *testing.T) {
			store := beads.NewMemStore()

			wispRoot, err := store.Create(beads.Bead{
				Title:  "graph-workflow-digest",
				Type:   "task",
				Labels: []string{"order-run:digest"},
				Metadata: map[string]string{
					"gc.kind":             "workflow",
					"gc.formula_contract": "graph.v2",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			step, err := store.Create(beads.Bead{
				Title: "draft-digest",
				Metadata: map[string]string{
					"gc.root_bead_id": wispRoot.ID,
					"gc.step_ref":     "draft",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.DepAdd(step.ID, wispRoot.ID, depType); err != nil {
				t.Fatal(err)
			}

			ad := &memoryOrderDispatcher{}
			has, err := ad.hasOpenWorkStrict(store, "digest", nil)
			if err != nil {
				t.Fatalf("hasOpenWorkStrict: %v", err)
			}
			if !has {
				t.Fatalf("graph workflow wisp with an open %s dependent must count as in-flight work", depType)
			}
		})
	}
}

func TestHasOpenWorkStrictIgnoresForeignGraphDependents(t *testing.T) {
	tests := []struct {
		name     string
		depType  string
		metadata map[string]string
	}{
		{
			name:    "external convoy tracks edge",
			depType: "tracks",
		},
		{
			name:    "unrelated downstream blocks edge",
			depType: "blocks",
			metadata: map[string]string{
				"gc.root_bead_id": "other-workflow-root",
				"gc.step_ref":     "external",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()

			wispRoot, err := store.Create(beads.Bead{
				Title:  "graph-workflow-digest",
				Type:   "task",
				Labels: []string{"order-run:digest"},
				Metadata: map[string]string{
					"gc.kind":             "workflow",
					"gc.formula_contract": "graph.v2",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			external, err := store.Create(beads.Bead{
				Title:    "external-dependent",
				Metadata: tt.metadata,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.DepAdd(external.ID, wispRoot.ID, tt.depType); err != nil {
				t.Fatal(err)
			}

			ad := &memoryOrderDispatcher{}
			has, err := ad.hasOpenWorkStrict(store, "digest", nil)
			if err != nil {
				t.Fatalf("hasOpenWorkStrict: %v", err)
			}
			if has {
				t.Fatalf("foreign %s dependent must not count as in-flight order work", tt.depType)
			}
		})
	}
}

func TestHasOpenWorkStrictBlocksOnRootOnlyWisp(t *testing.T) {
	store := beads.NewMemStore()

	if _, err := store.Create(beads.Bead{
		Title:  "vapor-order-root",
		Type:   "task",
		Labels: []string{"order-run:digest"},
		Metadata: map[string]string{
			"gc.kind": "wisp",
		},
	}); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("open root-only gc.kind=wisp bead must count as in-flight order work")
	}
}

// TestHasOpenWorkStrictAllowsWispWithAllChildrenClosed protects the
// ga-jra/ga-lo8c invariant after the tr-kds01 fix. A wisp root whose step
// beads are ALL closed represents work that completed (or was hand-cleaned)
// but whose root was never auto-closed — molecule roots never close
// themselves. Such a root must not permanently block re-dispatch.
func TestHasOpenWorkStrictAllowsWispWithAllChildrenClosed(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "determine-period",
		ParentID: wispRoot.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(child.ID); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if has {
		t.Fatal("wisp root with all children closed is leftover state, not in-flight work; " +
			"counting it would permanently block re-dispatch (ga-jra/ga-lo8c)")
	}
}

type parentListFailStore struct {
	beads.Store
	failParentID string
	err          error
}

func (s parentListFailStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if q.ParentID == s.failParentID {
		return nil, s.err
	}
	return s.Store.List(q)
}

func TestHasOpenWorkStrictPropagatesWispChildListError(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:digest"},
	})
	if err != nil {
		t.Fatal(err)
	}

	store := parentListFailStore{
		Store:        base,
		failParentID: wispRoot.ID,
		err:          fmt.Errorf("children tier unavailable"),
	}
	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", nil)
	if err == nil {
		t.Fatal("hasOpenWorkStrict err = nil, want child-list error")
	}
	if has {
		t.Fatal("hasOpenWorkStrict returned true with child-list error; caller must fail closed on the error")
	}
	if !strings.Contains(err.Error(), "checking open descendants of wisp") {
		t.Fatalf("hasOpenWorkStrict err = %q, want wisp descendant context", err)
	}
}

func TestStoreHasOpenDescendantsShortCircuitsOpenParentChildBeforeGraphReads(t *testing.T) {
	base := beads.NewMemStore()

	wispRoot, err := base.Create(beads.Bead{
		Title: "graph-workflow-digest",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := base.Create(beads.Bead{
		Title:    "direct-open-step",
		ParentID: wispRoot.ID,
	}); err != nil {
		t.Fatal(err)
	}

	store := depListFailStore{Store: base, failID: wispRoot.ID}
	has, err := storeHasOpenDescendants(store, wispRoot.ID, nil)
	if err != nil {
		t.Fatalf("storeHasOpenDescendants: %v", err)
	}
	if !has {
		t.Fatal("direct open ParentID child must count as an open descendant")
	}
}

// TestOrderDispatchOpenWispWithOpenStepsBlocksRedispatch is the
// integration-level guard for tr-kds01. The scenario: a periodic
// formula+pool order whose first dispatch's step beads were never picked
// up by the pool agent. The wisp root and its step beads sit open. The
// next cooldown tick MUST NOT fire another wisp.
func TestOrderDispatchOpenWispWithOpenStepsBlocksRedispatch(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:my-pool-order"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Step bead still open — pool never picked up the prior wisp's work.
	if _, err := store.Create(beads.Bead{
		Title:    "determine-period",
		ParentID: wispRoot.ID,
	}); err != nil {
		t.Fatal(err)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "my-pool-order",
		Trigger:  "cooldown",
		Interval: "1s",
		Exec:     "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), time.Now().Add(5*time.Second))
	ad.drain(context.Background())

	if ran {
		t.Fatal("exec must NOT run — prior wisp has open step beads, " +
			"the cooldown gate must treat it as in-flight (tr-kds01)")
	}
}

func TestOrderDispatchClosedTrackingHistoryStillChecksOpenWispWork(t *testing.T) {
	store := beads.NewMemStore()

	wispRoot, err := store.Create(beads.Bead{
		Title:  "mol-digest-generate",
		Type:   "molecule",
		Labels: []string{"order-run:my-pool-order"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "determine-period",
		ParentID: wispRoot.ID,
	}); err != nil {
		t.Fatal(err)
	}
	tracking, err := store.Create(beads.Bead{
		Title:     "order:my-pool-order",
		Labels:    []string{"order-run:my-pool-order", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(tracking.ID); err != nil {
		t.Fatal(err)
	}

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "my-pool-order",
		Trigger:  "cooldown",
		Interval: "1s",
		Exec:     "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), tracking.CreatedAt.Add(5*time.Second))
	ad.drain(context.Background())

	if ran {
		t.Fatal("exec must NOT run — closed order-tracking history must not bypass " +
			"the strict open-wisp check while prior step work is still open")
	}
}

// Unused but keep for future event assertion tests.
var (
	_ = (*memRecorder).hasSubject
	_ = strings.Contains
)

func TestResolveOrderExecTarget_UnboundRigErrors(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{{
			Name: "frontend",
			Path: "", // unbound — no site binding
		}},
	}
	_, err := resolveOrderExecTarget("/city", cfg, orders.Order{Name: "deploy", Rig: "frontend"})
	if err == nil {
		t.Fatal("resolveOrderExecTarget: expected error for unbound rig, got nil")
	}
	if !strings.Contains(err.Error(), "frontend") {
		t.Errorf("error = %q, want mention of rig name 'frontend'", err)
	}
	if !strings.Contains(err.Error(), "no path binding") {
		t.Errorf("error = %q, want mention of 'no path binding'", err)
	}
}

func TestResolveOrderExecTarget_BoundRigDispatchesNormally(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{{
			Name: "frontend",
			Path: "/home/user/frontend",
		}},
	}
	target, err := resolveOrderExecTarget("/city", cfg, orders.Order{Name: "deploy", Rig: "frontend"})
	if err != nil {
		t.Fatalf("resolveOrderExecTarget: unexpected error: %v", err)
	}
	if target.ScopeKind != "rig" {
		t.Errorf("ScopeKind = %q, want %q", target.ScopeKind, "rig")
	}
	if target.RigName != "frontend" {
		t.Errorf("RigName = %q, want %q", target.RigName, "frontend")
	}
	if target.ScopeRoot != "/home/user/frontend" {
		t.Errorf("ScopeRoot = %q, want %q", target.ScopeRoot, "/home/user/frontend")
	}
}

// --- drain tests (#991) ---

// TestOrderDispatcherDrainWaitsForInFlightDispatch confirms drain blocks
// until all in-flight dispatchOne goroutines finish, so the tracking bead
// outcome label is written before the controller exit path returns.
func TestOrderDispatcherDrainWaitsForInFlightDispatch(t *testing.T) {
	store := beads.NewMemStore()
	release := make(chan struct{})
	execStarted := make(chan struct{})

	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		close(execStarted)
		<-release
		return []byte("ok\n"), nil
	}

	aa := []orders.Order{{
		Name:     "drain-test",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "scripts/drain.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	<-execStarted

	drainDone := make(chan struct{})
	go func() {
		ad.drain(context.Background())
		close(drainDone)
	}()

	select {
	case <-drainDone:
		t.Fatal("drain returned before in-flight dispatch completed")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	awaitClose(t, drainDone, "drain returning after in-flight dispatch released")

	all := trackingBeads(t, store, "order-run:drain-test")
	hasExec := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "exec" {
				hasExec = true
			}
		}
	}
	if !hasExec {
		t.Fatalf("tracking bead missing exec outcome label after drain; beads=%+v", all)
	}
}

// TestOrderDispatcherDrainRespectsContext verifies drain returns when the
// provided context expires, so shutdown remains bounded even when a
// dispatch goroutine is wedged. Compensating control: startup sweep closes
// any orphaned tracking beads on the next boot.
func TestOrderDispatcherDrainRespectsContext(t *testing.T) {
	store := beads.NewMemStore()
	release := make(chan struct{})
	defer close(release)
	execStarted := make(chan struct{})

	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		close(execStarted)
		<-release
		return nil, nil
	}

	aa := []orders.Order{{
		Name:     "wedged",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "scripts/wedged.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	<-execStarted

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	ad.drain(ctx)
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("drain exceeded context deadline by too much: %v", elapsed)
	}
	if ctx.Err() == nil {
		t.Fatal("expected context to be expired after drain returned")
	}
}

// TestOrderDispatcherDrainIdleReturnsImmediately verifies drain is a no-op
// when no dispatchOne goroutines are in flight.
func TestOrderDispatcherDrainIdleReturnsImmediately(t *testing.T) {
	aa := []orders.Order{{Name: "noop", Trigger: "cooldown", Interval: "2m", Exec: "true"}}
	ad := buildOrderDispatcherFromListExec(aa, beads.NewMemStore(), nil, successfulExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	done := make(chan struct{})
	go func() {
		ad.drain(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("drain on idle dispatcher did not return promptly")
	}
}

// TestOrderDispatcherCancelTerminatesInFlight verifies cancel() propagates
// to in-flight dispatchOne goroutines via context, so a follow-up drain
// returns promptly without waiting out the per-order timeout. Without
// this, shutdown can race t.TempDir cleanup against subprocesses still
// holding files inside .gc/ open.
func TestOrderDispatcherCancelTerminatesInFlight(t *testing.T) {
	store := beads.NewMemStore()
	execStarted := make(chan struct{})

	// Exec respects ctx — returns when canceled. This mirrors the
	// production runner's forced subprocess teardown on ctx.Done.
	fakeExec := func(ctx context.Context, _, _ string, _ []string) ([]byte, error) {
		close(execStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	aa := []orders.Order{{
		Name:     "cancel-test",
		Trigger:  "cooldown",
		Interval: "2m",
		Exec:     "scripts/cancel.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	m, ok := ad.(*memoryOrderDispatcher)
	if !ok {
		t.Fatalf("expected *memoryOrderDispatcher, got %T", ad)
	}

	// Use Background so the only ctx that can cancel the dispatchOne is
	// the one cancel() controls — proves the hookup works.
	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	<-execStarted

	m.cancel()

	drainDone := make(chan struct{})
	go func() {
		ad.drain(context.Background())
		close(drainDone)
	}()

	select {
	case <-drainDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("drain did not return promptly after cancel()")
	}
}

// lockedWriter must serialize concurrent Write calls so log lines emitted
// from parallel dispatchOne goroutines do not interleave. Run under -race
// to also catch the underlying data race on the shared writer.
func TestLockedWriterSerializesConcurrentWrites(t *testing.T) {
	var buf bytes.Buffer
	lw := &lockedWriter{w: &buf}
	const goroutines = 16
	const writesPerG = 100
	line := []byte("dispatch err line\n")

	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < writesPerG; j++ {
				if _, err := lw.Write(line); err != nil {
					t.Errorf("Write: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	wantBytes := goroutines * writesPerG * len(line)
	if got := buf.Len(); got != wantBytes {
		t.Fatalf("buffer length: got %d, want %d (suggests torn or lost writes)", got, wantBytes)
	}
	wantLine := bytes.TrimRight(line, "\n")
	for i, l := range bytes.Split(bytes.TrimRight(buf.Bytes(), "\n"), []byte{'\n'}) {
		if !bytes.Equal(l, wantLine) {
			t.Fatalf("line %d: got %q, want %q (interleaved bytes)", i, l, wantLine)
		}
	}
}

// TestOrderExecEnvSetsBeadsActorToOrderName verifies that exec orders
// spawned by the controller carry an order-scoped BEADS_ACTOR into their
// subprocess env, so any bd shell-out from inside the order's command
// (e.g., `gc order sweep-tracking` → `bd close`) is audit-logged as
// "order:<name>" rather than an ambient identity. This is what gives
// the dashboard fine-grained attribution per order.
func TestOrderExecEnvSetsBeadsActorToOrderName(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	_ = os.Unsetenv("BEADS_ACTOR")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{Name: "order-tracking-sweep", Trigger: "cooldown", Interval: "1m", Exec: "true"}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}

	want := "BEADS_ACTOR=order:order-tracking-sweep"
	found := false
	for _, entry := range envSlice {
		if entry == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("orderExecEnv missing %q; env=%v", want, envSlice)
	}
}

// TestOrderExecEnvScrubsAmbientDoltEnvForCityWithoutDoltTarget pins the
// projection contract the core maintenance scripts' no-Dolt guard relies
// on: for a city without a canonical Dolt target (e.g. `[beads] provider =
// "file"`), the order exec env defines every projected GC_DOLT_* key as
// explicitly empty, so mergeOrderExecEnv drops ambient operator values and
// Dolt-dependent core orders cannot be aimed at a server outside the city.
func TestOrderExecEnvScrubsAmbientDoltEnvForCityWithoutDoltTarget(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT_HOST", "ambient.example.internal")
	t.Setenv("GC_DOLT_PORT", "4406")
	_ = os.Unsetenv("BEADS_ACTOR")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{Name: "jsonl-export", Trigger: "cooldown", Interval: "15m", Exec: "true"}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	overrides := map[string]string{}
	for _, entry := range envSlice {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			overrides[key] = value
		}
	}
	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT"} {
		value, defined := overrides[key]
		if !defined {
			t.Fatalf("order env does not define %s; ambient controller env would leak through: %v", key, envSlice)
		}
		if value != "" {
			t.Fatalf("%s = %q, want explicitly empty for a city without a dolt target", key, value)
		}
	}

	merged := mergeOrderExecEnv([]string{"GC_DOLT_HOST=ambient.example.internal", "GC_DOLT_PORT=4406"}, envSlice)
	for _, entry := range merged {
		if entry == "GC_DOLT_PORT=4406" || entry == "GC_DOLT_HOST=ambient.example.internal" {
			t.Fatalf("ambient dolt env survived merge: %q in %v", entry, merged)
		}
	}
}

// TestOrderExecEnvAppliesOrderEnvOverrides verifies that env entries
// declared in `[order.env]` on the order TOML reach the dispatched
// subprocess. This is the per-order tuning knob for threshold env vars
// (GC_DOCTOR_LATENCY_WARN_S, GC_JSONL_SPIKE_THRESHOLD, etc.) that would
// otherwise require editing the controller's parent environment.
func TestOrderExecEnvAppliesOrderEnvOverrides(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	_ = os.Unsetenv("BEADS_ACTOR")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{
		Name:     "doctor",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "true",
		Env: map[string]string{
			"GC_DOCTOR_LATENCY_WARN_S": "5",
			"CUSTOM_ORDER_FLAG":        "yes",
		},
	}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}

	wants := []string{
		"GC_DOCTOR_LATENCY_WARN_S=5",
		"CUSTOM_ORDER_FLAG=yes",
	}
	for _, want := range wants {
		found := false
		for _, entry := range envSlice {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("orderExecEnv missing %q; env=%v", want, envSlice)
		}
	}
}

// TestOrderExecEnvProjectsGitHubToken verifies that the controller's ambient
// GitHub CLI auth tokens reach an exec order's subprocess env. Merge orders
// shell out to `gh` (via the workflows pack), which authenticates from GH_TOKEN
// / GITHUB_TOKEN; both keys are execenv.IsSensitiveKey so the curated exec env
// would otherwise strip them and every merge order's `gh` call would fail auth.
func TestOrderExecEnvProjectsGitHubToken(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GH_TOKEN", "ghs_controller_token")
	t.Setenv("GITHUB_TOKEN", "github_pat_controller")
	_ = os.Unsetenv("BEADS_ACTOR")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{Name: "pr-merge", Trigger: "cooldown", Interval: "1m", Exec: "gh pr merge"}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	for _, want := range []string{
		"GH_TOKEN=ghs_controller_token",
		"GITHUB_TOKEN=github_pat_controller",
	} {
		found := false
		for _, entry := range envSlice {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("orderExecEnv missing %q; every `gh` call in the order would fail auth. env=%v", want, envSlice)
		}
	}

	// Prove the projection survives the final mergeOrderExecEnv boundary, where
	// FilterInherited strips inherited sensitive keys before overrides are
	// appended. That boundary is where the bug lived: an ambient token inherited
	// from the parent env is dropped, so only the projected override keeps the
	// child's `gh` calls authenticated. Mirrors the Dolt-scrub merge-boundary
	// assertion in TestOrderExecEnvScrubsAmbientDoltEnvForCityWithoutDoltTarget.
	merged := mergeOrderExecEnv([]string{
		"GH_TOKEN=ambient_inherited",
		"GITHUB_TOKEN=ambient_inherited",
	}, envSlice)
	for _, want := range []string{
		"GH_TOKEN=ghs_controller_token",
		"GITHUB_TOKEN=github_pat_controller",
	} {
		found := false
		for _, entry := range merged {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("projected %q did not survive mergeOrderExecEnv; the sensitive-key filter would silently re-break the order's `gh` auth. merged=%v", want, merged)
		}
	}
	for _, unwanted := range []string{
		"GH_TOKEN=ambient_inherited",
		"GITHUB_TOKEN=ambient_inherited",
	} {
		for _, entry := range merged {
			if entry == unwanted {
				t.Errorf("ambient inherited token survived mergeOrderExecEnv: %q in %v", unwanted, merged)
			}
		}
	}
}

// TestOrderExecEnvGitHubTokenOrderEnvOverrideWins verifies an explicit
// [order.env] GH_TOKEN beats the controller's ambient token, so an order can
// scope its own credential when needed.
func TestOrderExecEnvGitHubTokenOrderEnvOverrideWins(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GH_TOKEN", "ghs_ambient")
	_ = os.Unsetenv("BEADS_ACTOR")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{
		Name:     "pr-merge",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "gh pr merge",
		Env:      map[string]string{"GH_TOKEN": "ghs_order_scoped"},
	}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	var gotScoped, gotAmbient bool
	for _, entry := range envSlice {
		switch entry {
		case "GH_TOKEN=ghs_order_scoped":
			gotScoped = true
		case "GH_TOKEN=ghs_ambient":
			gotAmbient = true
		}
	}
	if gotAmbient {
		t.Fatalf("ambient GH_TOKEN leaked past the order.env override; env=%v", envSlice)
	}
	if !gotScoped {
		t.Fatalf("order.env GH_TOKEN override missing; env=%v", envSlice)
	}
}

// TestOrderExecEnvRejectsReservedOrderEnvKeys verifies that `[order.env]`
// cannot shadow controller-owned routing and identity variables after the
// store target has already been resolved.
func TestOrderExecEnvRejectsReservedOrderEnvKeys(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	for _, key := range []string{
		"GC_STORE_SCOPE",
		"ORDER_DIR",
		"PACK_DIR",
		"BD_EXPORT_AUTO",
		"GC_BEADS",
		"GC_BEADS_SCOPE_ROOT",
	} {
		t.Run(key, func(t *testing.T) {
			a := orders.Order{
				Name:     "scoped-order",
				Trigger:  "cooldown",
				Interval: "1m",
				Exec:     "true",
				Env: map[string]string{
					key: "overridden",
				},
			}

			_, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
			if err == nil {
				t.Fatal("orderExecEnvWithError() succeeded; want reserved env key error")
			}
			if !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "controller-owned") {
				t.Fatalf("error = %q, want controller-owned %s diagnostic", err, key)
			}
		})
	}
}

// TestOrderExecEnvReservedKeysCoverProjectedEnv catches a key that the exec-env
// projection emits but nobody added to the reserved guard. Such a key is
// controller-owned in practice while `[order.env]` can still silently shadow it.
//
// The invariant is "reserved, or deliberately overridable" rather than plain
// "reserved". projectGitHubTokenExecEnv projects the controller's ambient `gh`
// credentials, and those keys are deliberately kept out of the reserved guard so
// an order can scope its own token; TestOrderExecEnvGitHubTokenOrderEnvOverrideWins
// asserts that capability. Reading the exception straight from the production
// githubTokenExecEnvKeys list keeps the two halves from drifting apart, which is
// how this guard went stale in the first place: it was written when every
// projected key really was reserved, and the token projection later added the
// first projected-but-overridable keys without updating it.
//
// Both tokens are pinned with t.Setenv so the projected key set never depends on
// the ambient environment. Without that pin this test passed in CI, which
// carries no `gh` token, and failed for every developer and agent authenticated
// with gh.
func TestOrderExecEnvReservedKeysCoverProjectedEnv(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GH_TOKEN", "ghs_controller_token")
	t.Setenv("GITHUB_TOKEN", "github_pat_controller")

	cityDir := t.TempDir()
	packDir := filepath.Join(cityDir, "packs", "maintenance")
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{
		Name:         "scoped-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Exec:         "true",
		Source:       filepath.Join(packDir, "orders", "scoped-order.toml"),
		FormulaLayer: filepath.Join(packDir, "formulas"),
	}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}

	// bdPinExecEnvKeys are the other deliberately-overridable keys. BD_BIN
	// carries the workspace bd pin and, since ga-weekw, is projected even when
	// empty so a stale inherited value is masked. It has never been reserved:
	// [order.env] BD_BIN already overrode a configured pin before ga-weekw,
	// and that fix deliberately does not change what an order may override.
	bdPinExecEnvKeys := []string{"BD_BIN"}
	deliberatelyOverridable := append(append([]string{}, githubTokenExecEnvKeys...), bdPinExecEnvKeys...)
	overridable := make(map[string]bool, len(deliberatelyOverridable))
	for _, key := range deliberatelyOverridable {
		overridable[key] = true
	}

	var unreserved []string
	projectedOverridable := 0
	projectedBdPin := false
	for _, entry := range envSlice {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if overridable[key] {
			if slices.Contains(bdPinExecEnvKeys, key) {
				projectedBdPin = true
			} else {
				projectedOverridable++
			}
			continue
		}
		if !isReservedOrderExecEnvKey(key) {
			unreserved = append(unreserved, key)
		}
	}
	if len(unreserved) > 0 {
		t.Fatalf("projected order exec env keys missing from reserved guard: %v", unreserved)
	}
	// The exception above is only sound while those keys really are projected.
	// Assert they were, so that dropping the projection surfaces as a failure
	// here instead of being absorbed by the allowlist as an empty set.
	//
	// Two different mistakes land here. Either the projection stopped emitting a
	// key it used to emit, or a key joined githubTokenExecEnvKeys without a
	// matching t.Setenv at the top of this test, so it was never in the ambient
	// environment to project. The env dump below tells them apart.
	if projectedOverridable != len(githubTokenExecEnvKeys) {
		t.Fatalf("projected %d of %d deliberately-overridable keys %v; either the projection dropped one, which the allowlist would otherwise mask, or a key was added to that list without a t.Setenv in this test. env=%v",
			projectedOverridable, len(githubTokenExecEnvKeys), githubTokenExecEnvKeys, envSlice)
	}
	// Same soundness check for the bd pin: with no workspace pin configured
	// here, BD_BIN must still be projected (empty) to mask an inherited value.
	if !projectedBdPin {
		t.Fatalf("BD_BIN not projected into order exec env; the empty pin must mask an inherited BD_BIN (ga-weekw). env=%v", envSlice)
	}
}

// TestOrderExecEnvSkipsBeadsActorForUnnamedOrder guards against accidentally
// emitting "BEADS_ACTOR=order:" (empty suffix) when an order has no name.
// The conditional in orderExecEnv prevents that — verified here so future
// edits don't regress.
func TestOrderExecEnvSkipsBeadsActorForUnnamedOrder(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	_ = os.Unsetenv("BEADS_ACTOR")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{Trigger: "cooldown", Interval: "1m", Exec: "true"} // no Name

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}

	for _, entry := range envSlice {
		if entry == "BEADS_ACTOR=order:" {
			t.Fatalf("orderExecEnv emitted bare order: prefix for unnamed order; env=%v", envSlice)
		}
	}
}

func TestOrderExecEnvWithError_RefusesAnUnregisteredBackend(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	cityDir := t.TempDir()
	writeUnregisteredBackendMetadata(t, cityDir)
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{Name: "pg-order", Trigger: "cooldown", Interval: "1m", Exec: "true"}

	_, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	assertRefusesUnregisteredBackend(t, err)
}

// TestOrderExecEnvWithError_BoundCityClearsDoltOverlay proves an exec order in
// a city gc does not serve inherits no managed-Dolt overlay, even when a
// reachable managed Dolt runtime is published beside it.
func TestOrderExecEnvWithError_BoundCityClearsDoltOverlay(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	writeOpaqueBindingScopeFixture(t, cityDir)
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = writeReachableManagedDoltState(t, cityDir)

	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "ct"}
	a := orders.Order{Name: "pg-city-order", Trigger: "cooldown", Interval: "1m", Exec: "true"}

	env, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	got := listToMap(env)

	assertNoDoltOrderEnv(t, got)
}

// TestOrderTriggerOptionsForTarget_BoundRigClearsDoltOverlay is the condition-
// trigger half of the same guarantee, for a rig bound under a managed city.
func TestOrderTriggerOptionsForTarget_BoundRigClearsDoltOverlay(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".beads", "config.yaml"), []byte(`issue_prefix: city
gc.endpoint_origin: managed_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = writeReachableManagedDoltState(t, cityDir)

	rigDir := filepath.Join(cityDir, "rigs", "pg")
	writeOpaqueBindingScopeFixture(t, rigDir)
	if err := os.WriteFile(filepath.Join(rigDir, ".beads", "config.yaml"), []byte(`issue_prefix: pg
gc.endpoint_origin: inherited_city
gc.endpoint_status: verified
dolt.auto-start: false
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Rigs: []config.Rig{{Name: "pg", Path: "rigs/pg", Prefix: "pg"}}}
	resolveRigPaths(cityDir, cfg.Rigs)
	target := execStoreTarget{ScopeRoot: rigDir, ScopeKind: "rig", Prefix: "pg", RigName: "pg"}
	a := orders.Order{Name: "pg-rig-order", Rig: "pg", Trigger: "condition", Check: "bd ready --json", Exec: "true"}

	opts, err := orderTriggerOptionsForTarget(cityDir, cfg, target, a)
	if err != nil {
		t.Fatalf("orderTriggerOptionsForTarget() error = %v", err)
	}
	got := listToMap(opts.ConditionEnv)

	if opts.ConditionDir != rigDir {
		t.Fatalf("ConditionDir = %q, want %q", opts.ConditionDir, rigDir)
	}
	assertNoDoltOrderEnv(t, got)
}

// TestOrderTriggerOptionsForTargetSetsCheckTimeout pins the wiring that carries
// an order's check_timeout into the condition trigger's deadline: a custom
// check_timeout must reach TriggerOptions.ConditionTimeout, and an unset one
// must fall back to the 10s default. This is the store->dispatch half of the
// check_timeout feature that the unit tests for CheckTimeoutOrDefault do not
// cover on their own.
func TestOrderTriggerOptionsForTargetSetsCheckTimeout(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}

	custom := orders.Order{Name: "pr-merge-queue", Trigger: "condition", Check: "queue-pending", Exec: "true", CheckTimeout: "60s"}
	opts, err := orderTriggerOptionsForTarget(cityDir, nil, target, custom)
	if err != nil {
		t.Fatalf("orderTriggerOptionsForTarget() error = %v", err)
	}
	if opts.ConditionTimeout != custom.CheckTimeoutOrDefault() {
		t.Errorf("ConditionTimeout = %v, want CheckTimeoutOrDefault() %v", opts.ConditionTimeout, custom.CheckTimeoutOrDefault())
	}
	if opts.ConditionTimeout != 60*time.Second {
		t.Errorf("ConditionTimeout = %v, want 60s", opts.ConditionTimeout)
	}

	unset := orders.Order{Name: "pr-merge-queue", Trigger: "condition", Check: "queue-pending", Exec: "true"}
	opts, err = orderTriggerOptionsForTarget(cityDir, nil, target, unset)
	if err != nil {
		t.Fatalf("orderTriggerOptionsForTarget() error = %v", err)
	}
	if opts.ConditionTimeout != 10*time.Second {
		t.Errorf("default ConditionTimeout = %v, want 10s", opts.ConditionTimeout)
	}
}

// TestOrderDispatchConditionTimeoutLogsRaiseCheckTimeout pins the operator-
// visibility half of the check_timeout fix (PR #4190, ga-ocypq2): a condition
// check killed by its deadline never proves its condition, so the order
// silently never fires. The dispatch tick must turn that into a distinct
// "raise check_timeout" diagnostic instead of leaving the starvation invisible.
func TestOrderDispatchConditionTimeoutLogsRaiseCheckTimeout(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStore()
	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         "slow-check",
			Trigger:      "condition",
			Check:        "sleep 2",
			CheckTimeout: "200ms",
			Exec:         "true",
		}},
		storeFn: func(execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: func(context.Context, string, string, []string) ([]byte, error) {
			t.Error("exec ran; a condition killed by its check_timeout must not dispatch")
			return nil, nil
		},
		rec:    events.Discard,
		stderr: stderr,
		cfg:    &config.City{},
	}

	m.dispatch(context.Background(), cityDir, time.Now())

	out := stderr.String()
	if !strings.Contains(out, orders.ConditionCheckTimedOutMarker) {
		t.Fatalf("stderr missing timeout marker %q:\n%s", orders.ConditionCheckTimedOutMarker, out)
	}
	if !strings.Contains(out, "raise check_timeout") {
		t.Fatalf("stderr missing raise check_timeout diagnostic:\n%s", out)
	}
}

// TestOrderDispatchCancelsConditionCheckOnContextCancel proves the dispatch tick
// threads its own context into the condition check (PR #4190 major finding):
// once check_timeout is operator-configurable, a slow check must not outlive a
// canceled tick / shutdown / reload. Cancel the dispatch context as soon as the
// check is observably running and assert dispatch returns promptly instead of
// blocking for the full 30s check_timeout. Before the fix the check ran under
// context.Background(), so canceling ctx had no effect and dispatch blocked for
// the whole deadline.
func TestOrderDispatchCancelsConditionCheckOnContextCancel(t *testing.T) {
	dir := t.TempDir()
	startedPath := filepath.Join(dir, "check-started")
	store := beads.NewMemStore()
	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:         "slow-check",
			Trigger:      "condition",
			Check:        fmt.Sprintf("touch %q; sleep 60", startedPath),
			CheckTimeout: "30s",
			Exec:         "true",
		}},
		storeFn: func(execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: func(context.Context, string, string, []string) ([]byte, error) {
			t.Error("exec ran; a condition check canceled mid-flight must not dispatch")
			return nil, nil
		},
		rec:    events.Discard,
		stderr: stderr,
		cfg:    &config.City{},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// Cancel once the check is observably running so this exercises the
		// running-check cancel path, not a pre-canceled gate skip. Poll with a
		// ticker (no direct time.Sleep) and cancel unconditionally after a
		// generous deadline so the goroutine can never leak.
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		limit := time.After(10 * time.Second)
		for {
			select {
			case <-limit:
				cancel()
				return
			case <-tick.C:
				if _, err := os.Stat(startedPath); err == nil {
					cancel()
					return
				}
			}
		}
	}()

	done := make(chan struct{})
	go func() {
		m.dispatch(ctx, dir, time.Now())
		close(done)
	}()

	select {
	case <-done:
	// Latency assertion, not a generic hang guard: asserts prompt return well
	// under the documented 30s check_timeout constant. hangBudget would be the
	// wrong tool — it could mask a real cancellation-promptness regression.
	case <-time.After(20 * time.Second):
		t.Fatal("dispatch did not return within 20s of ctx cancel; want prompt return well under the 30s check_timeout")
	}
}

// TestOrderDispatchConditionFalseStaysQuiet is the negative half: a normal
// "condition false" tick must not emit the timeout diagnostic, or every idle
// condition order would spam the dispatch log every tick.
func TestOrderDispatchConditionFalseStaysQuiet(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStore()
	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:    "quiet-check",
			Trigger: "condition",
			Check:   "false",
			Exec:    "true",
		}},
		storeFn: func(execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: successfulExec,
		rec:     events.Discard,
		stderr:  stderr,
		cfg:     &config.City{},
	}

	m.dispatch(context.Background(), cityDir, time.Now())

	if out := stderr.String(); strings.Contains(out, "raise check_timeout") {
		t.Fatalf("a normal false condition must not log the timeout diagnostic:\n%s", out)
	}
}

func TestOrderDispatchConditionFailureMentioningTimedOutStaysQuiet(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStore()
	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:    "failed-check",
			Trigger: "condition",
			Check:   "echo 'connection timed out' >&2; exit 1",
			Exec:    "true",
		}},
		storeFn: func(execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: successfulExec,
		rec:     events.Discard,
		stderr:  stderr,
		cfg:     &config.City{},
	}

	m.dispatch(context.Background(), cityDir, time.Now())

	if out := stderr.String(); strings.Contains(out, "raise check_timeout") {
		t.Fatalf("ordinary stderr mentioning timed out must not log the timeout diagnostic:\n%s", out)
	}
}

func assertNoDoltOrderEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, key := range projectedDoltEnvKeys {
		if value, ok := env[key]; ok && value != "" {
			t.Errorf("env[%q] = %q, want empty/absent for an order gc does not serve", key, value)
		}
	}
	for _, key := range []string{
		"GC_DOLT_MANAGED_LOCAL",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_LOG_FILE",
		"GC_DOLT_STATE_FILE",
		"GC_DOLT_PID_FILE",
		"GC_DOLT_LOCK_FILE",
		"GC_DOLT_CONFIG_FILE",
	} {
		if value, ok := env[key]; ok && value != "" {
			t.Errorf("env[%q] = %q, want empty/absent for an order gc does not serve", key, value)
		}
	}
}

func TestLockedStderrPreservesNil(t *testing.T) {
	if got := lockedStderr(nil); got != nil {
		t.Fatalf("lockedStderr(nil): got %v, want nil", got)
	}
}

func TestLockedStderrWrapsNonNil(t *testing.T) {
	var buf bytes.Buffer
	w := lockedStderr(&buf)
	if _, ok := w.(*lockedWriter); !ok {
		t.Fatalf("lockedStderr(non-nil): got %T, want *lockedWriter", w)
	}
}

// TestOrderDispatchTrackingBeadIsNoHistory asserts the dispatcher routes the
// tracking bead to the no-history tier, so each cooldown cycle avoids a full
// Dolt commit while remaining visible to normal issue-tier reads.
func TestOrderDispatchTrackingBeadIsNoHistory(t *testing.T) {
	store := beads.NewMemStore()

	aa := []orders.Order{{
		Name:         "wisp-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Pool:         "worker",
		FormulaLayer: sharedTestFormulaDir,
	}}
	ad := buildOrderDispatcherFromList(aa, store, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:wisp-order")
	var tb *beads.Bead
	for i := range all {
		if strings.HasPrefix(all[i].Title, "order:") {
			tb = &all[i]
			break
		}
	}
	if tb == nil {
		t.Fatal("no tracking bead found")
	}
	if tb.Ephemeral || !tb.NoHistory {
		t.Errorf("tracking bead storage = Ephemeral:%v NoHistory:%v, want no-history only", tb.Ephemeral, tb.NoHistory)
	}
	// No-history beads remain visible to issue-tier reads, which keeps
	// bd 1.0.4 ready/list compatibility while avoiding Dolt history pressure.
	issuesOnly, err := store.ListByLabel("order-run:wisp-order", 0, beads.IncludeClosed)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range issuesOnly {
		if strings.HasPrefix(b.Title, "order:") {
			found = true
			if b.Ephemeral || !b.NoHistory {
				t.Errorf("issue-tier tracking bead storage = Ephemeral:%v NoHistory:%v, want no-history only", b.Ephemeral, b.NoHistory)
			}
		}
	}
	if !found {
		t.Errorf("no-history tracking bead was not visible to issues-tier query")
	}
}

// TestOrderDispatchSingleFlightLockSeesNoHistoryTracker is the regression
// guard for the single-flight lock (`hasOpenWorkInStoresStrict`) after the
// tracking bead moved out of history. If the lock query were not
// tier-aware, the dispatcher would re-fire the same cooldown order on the
// next tick.
func TestOrderDispatchSingleFlightLockSeesNoHistoryTracker(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:     "order:double-fire",
		Labels:    []string{"order-run:double-fire", labelOrderTracking},
		NoHistory: true,
	}); err != nil {
		t.Fatal(err)
	}

	m := &memoryOrderDispatcher{}
	hasOpen, err := m.hasOpenWorkStrict(store, "double-fire", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasOpen {
		t.Fatal("single-flight lock missed no-history tracking bead; would dispatch again")
	}
}

func TestOrderDispatchSingleFlightLockSeesBackingOnlyCachedTracker(t *testing.T) {
	backing := beads.NewMemStore()
	store := beads.NewCachingStoreForTest(backing, nil)
	if err := store.PrimeActive(); err != nil {
		t.Fatalf("prime cache: %v", err)
	}
	if _, err := backing.Create(beads.Bead{
		Title:     "order:double-fire",
		Labels:    []string{"order-run:double-fire", labelOrderTracking},
		NoHistory: true,
	}); err != nil {
		t.Fatal(err)
	}

	m := &memoryOrderDispatcher{}
	hasOpen, err := m.hasOpenWorkStrict(store, "double-fire", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasOpen {
		t.Fatal("single-flight lock missed backing-only tracking bead behind a primed cache")
	}
}

func TestOrderDispatchSingleFlightLockFailsClosedOnPartialTierError(t *testing.T) {
	store := &partialListStore{
		Store: beads.NewMemStore(),
		rows: []beads.Bead{{
			ID:     "tracker-1",
			Title:  "order:double-fire",
			Status: "open",
			Labels: []string{"order-run:double-fire", labelOrderTracking},
		}},
		err: fmt.Errorf("wisps tier unavailable"),
	}

	m := &memoryOrderDispatcher{}
	hasOpen, err := m.hasOpenWorkStrict(store, "double-fire", nil)
	if err == nil {
		t.Fatal("hasOpenWorkStrict err = nil, want conservative failure on partial tier error")
	}
	if hasOpen {
		t.Fatal("hasOpenWorkStrict returned true with partial tier error; caller must fail closed instead")
	}
}

// --- dispatch() store-handle close regression tests (ga-anio6p) ---
//
// dispatch() must close every store handle it opens each pass via
// closeBeadStoreHandle, which type-asserts for interface{ CloseStore() error }.
// The close is deferred to a detached closer goroutine that runs once the
// in-flight dispatchOne goroutines launched that tick have released the handles
// (gascity#3157) — closing inline would race those goroutines on a native
// store's one-way close latch. These tests therefore drain and then poll for
// the close rather than asserting it synchronously at dispatch() return.

// dispatchCloseStoreSpy wraps MemStore and counts CloseStore() calls. CloseStore
// runs on dispatch()'s detached closer goroutine, so access to the counter is
// serialized through closeCount.
type dispatchCloseStoreSpy struct {
	*beads.MemStore
	mu       sync.Mutex
	closed   int
	closeErr error
}

func (s *dispatchCloseStoreSpy) CloseStore() error {
	s.mu.Lock()
	s.closed++
	s.mu.Unlock()
	return s.closeErr
}

// closeCount returns how many times CloseStore has been called, synchronized
// against the detached closer goroutine.
func (s *dispatchCloseStoreSpy) closeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// newDispatchCloseStoreSpyFn returns an orderStoreFunc that appends a fresh
// dispatchCloseStoreSpy to *spies on each call and returns it as a Store.
func newDispatchCloseStoreSpyFn(spies *[]*dispatchCloseStoreSpy) orderStoreFunc {
	return func(_ execStoreTarget) (beads.Store, error) {
		spy := &dispatchCloseStoreSpy{MemStore: beads.NewMemStore()}
		*spies = append(*spies, spy)
		return spy, nil
	}
}

// waitForDispatchCloseCounts drains the in-flight dispatchOne goroutines, then
// waits for dispatch()'s detached closer to close every spied handle exactly
// `want` times. The close lands shortly after drain() returns (gascity#3157),
// so this polls with a deadline rather than asserting synchronously.
func waitForDispatchCloseCounts(t *testing.T, m *memoryOrderDispatcher, spies []*dispatchCloseStoreSpy, want int) {
	t.Helper()
	drainCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !m.drain(drainCtx) {
		t.Fatal("drain timed out waiting for in-flight dispatchOne to finish")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		reached := true
		for _, spy := range spies {
			if spy.closeCount() < want {
				reached = false
				break
			}
		}
		if reached || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	for i, spy := range spies {
		if got := spy.closeCount(); got != want {
			t.Errorf("store[%d]: CloseStore() called %d times, want %d", i, got, want)
		}
	}
}

func TestDispatchClosesEveryOpenedStoreHandle(t *testing.T) {
	var spies []*dispatchCloseStoreSpy
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:     "noop",
			Trigger:  "cooldown",
			Interval: "1m",
			Exec:     "true",
		}},
		storeFn: newDispatchCloseStoreSpyFn(&spies),
		execRun: func(_ context.Context, _, _ string, _ []string) ([]byte, error) { return nil, nil },
		rec:     events.Discard,
		stderr:  &bytes.Buffer{},
		cfg:     &config.City{},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())

	if len(spies) == 0 {
		t.Fatal("storeFn never called: expected at least one store to be opened")
	}
	waitForDispatchCloseCounts(t, m, spies, 1)
}

func TestDispatchClosesRigAndLegacyCityStoreHandles(t *testing.T) {
	var spies []*dispatchCloseStoreSpy
	cityPath := t.TempDir()
	rigPath := t.TempDir()

	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:     "rig-noop",
			Rig:      "worker",
			Trigger:  "cooldown",
			Interval: "1m",
			Exec:     "true",
		}},
		storeFn: newDispatchCloseStoreSpyFn(&spies),
		execRun: func(_ context.Context, _, _ string, _ []string) ([]byte, error) { return nil, nil },
		rec:     events.Discard,
		stderr:  &bytes.Buffer{},
		cfg: &config.City{
			Rigs: []config.Rig{{Name: "worker", Path: rigPath}},
		},
	}

	m.dispatch(context.Background(), cityPath, time.Now())

	if len(spies) != 2 {
		t.Fatalf("storeFn called %d times, want 2 (rig + legacy city fallback)", len(spies))
	}
	waitForDispatchCloseCounts(t, m, spies, 1)
}

func TestDispatchDeduplicatesStoreHandlesAcrossOrders(t *testing.T) {
	var spies []*dispatchCloseStoreSpy
	m := &memoryOrderDispatcher{
		aa: []orders.Order{
			{Name: "order-a", Trigger: "cooldown", Interval: "1m", Exec: "true"},
			{Name: "order-b", Trigger: "cooldown", Interval: "1m", Exec: "true"},
		},
		storeFn: newDispatchCloseStoreSpyFn(&spies),
		execRun: func(_ context.Context, _, _ string, _ []string) ([]byte, error) { return nil, nil },
		rec:     events.Discard,
		stderr:  &bytes.Buffer{},
		cfg:     &config.City{},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())

	if len(spies) != 1 {
		t.Fatalf("storeFn called %d times, want 1 (same target deduped across orders)", len(spies))
	}
	waitForDispatchCloseCounts(t, m, spies, 1)
}

func TestDispatchClosesNoStoresWhenCitySuspended(t *testing.T) {
	var spies []*dispatchCloseStoreSpy
	m := &memoryOrderDispatcher{
		aa: []orders.Order{{
			Name:     "noop",
			Trigger:  "cooldown",
			Interval: "1m",
			Exec:     "true",
		}},
		storeFn: newDispatchCloseStoreSpyFn(&spies),
		execRun: func(_ context.Context, _, _ string, _ []string) ([]byte, error) { return nil, nil },
		rec:     events.Discard,
		stderr:  &bytes.Buffer{},
		cfg:     &config.City{Workspace: config.Workspace{Suspended: true}},
	}

	m.dispatch(context.Background(), t.TempDir(), time.Now())

	if len(spies) != 0 {
		t.Errorf("storeFn called %d times, want 0 when city is suspended", len(spies))
	}
}

func TestSweepClosedOrderTrackingRetentionAcrossStoresBounded_HonorsBudgetAcrossStores(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	policy := orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}
	// Each store gets minClosedOrderTrackingRetained+3 beads (48h old, past 24h TTL), so 3 are eligible per store.
	makeStore := func(prefix string) *beads.MemStore {
		seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+3)
		for i := range minClosedOrderTrackingRetained + 3 {
			seed = append(seed, beads.Bead{
				ID:        fmt.Sprintf("%s-%02d", prefix, i),
				Title:     "order:" + prefix,
				Status:    "closed",
				Type:      "task",
				CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
				Labels:    []string{"order-run:" + prefix, labelOrderTracking},
				Ephemeral: true,
			})
		}
		return beads.NewMemStoreFrom(100, seed, nil)
	}
	storeA := makeStore("alpha")
	storeB := makeStore("beta")

	// limit=4: budget spans both stores (3 eligible each = 6 total), stops at 4.
	deleted, err := sweepClosedOrderTrackingRetentionAcrossStoresBounded(
		[]beads.Store{storeA, storeB}, now, policy, nil, 4)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetentionAcrossStoresBounded: %v", err)
	}
	if deleted != 4 {
		t.Fatalf("deleted = %d, want 4 (budget limit)", deleted)
	}
}

func TestSweepClosedOrderTrackingRetentionAcrossStoresBounded_ReturnsPartialCountWithNilErrorOnBudgetExhaustion(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	policy := orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+5)
	for i := range minClosedOrderTrackingRetained + 5 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("ga-%02d", i),
			Title:     "order:ga",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:ga", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	// limit=2, 5 eligible: returns 2 with nil error.
	deleted, err := sweepClosedOrderTrackingRetentionAcrossStoresBounded(
		[]beads.Store{store}, now, policy, nil, 2)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetentionAcrossStoresBounded: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2 (budget limit)", deleted)
	}
}

func TestSweepClosedOrderTrackingRetentionAcrossStoresBounded_DoesNotBypassRetainFloor(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	policy := orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}
	// Exactly minClosedOrderTrackingRetained beads — all at the floor, none eligible.
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained)
	for i := range minClosedOrderTrackingRetained {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("floor-%02d", i),
			Title:     "order:floor",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:floor", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	deleted, err := sweepClosedOrderTrackingRetentionAcrossStoresBounded(
		[]beads.Store{store}, now, policy, nil, 100)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetentionAcrossStoresBounded: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0 (retain-10 floor must hold)", deleted)
	}
}

func TestSweepClosedOrderTrackingRetentionAcrossStoresBounded_ZeroLimitDeletesNothing(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	policy := orderTrackingRetentionPolicy{
		deleteAfterClose: 24 * time.Hour,
		retainLast:       minClosedOrderTrackingRetained,
	}
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+3)
	for i := range minClosedOrderTrackingRetained + 3 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("zero-%02d", i),
			Title:     "order:zero",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-48*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:zero", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	deleted, err := sweepClosedOrderTrackingRetentionAcrossStoresBounded(
		[]beads.Store{store}, now, policy, nil, 0)
	if err != nil {
		t.Fatalf("sweepClosedOrderTrackingRetentionAcrossStoresBounded: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0 (limit=0 means no budget)", deleted)
	}
}

// TestLastRunFuncGatesFallbackOnIndexMiss pins #3201: the per-order fallback
// (a serial bd-query) must fire only on a genuine index miss. An index hit must
// return the indexed time without consulting the fallback — otherwise every
// cooldown/cron order pays the query on each cold-cache dispatch and hangs
// gc reload/gc doctor.
func TestLastRunFuncGatesFallbackOnIndexMiss(t *testing.T) {
	store := beads.NewMemStore()
	const storeKey = "city"
	idx := newOrderDispatchTrackingIndex(io.Discard)
	indexed := time.Now().Add(-time.Hour)
	// Pre-seed the history index so lastRunForStore reads it without listing
	// the store. The "\x00history" suffix matches historyEntriesForStore's key.
	idx.entries[storeKey+"\x00history"] = map[string]orderTrackingSummary{
		"order-hit": {lastRun: indexed},
	}

	fallbackCalls := 0
	fallbackTime := time.Now() // deliberately newer than the indexed entry
	fallback := func(string) (time.Time, error) {
		fallbackCalls++
		return fallbackTime, nil
	}
	fn := idx.lastRunFunc([]beads.Store{store}, []string{storeKey}, fallback)

	got, err := fn("order-hit")
	if err != nil {
		t.Fatalf("lastRunFunc(order-hit): %v", err)
	}
	if !got.Equal(indexed) {
		t.Errorf("index hit returned %v, want indexed %v", got, indexed)
	}
	if fallbackCalls != 0 {
		t.Errorf("index hit invoked fallback %d times, want 0 (the cold-cache storm)", fallbackCalls)
	}

	got, err = fn("order-miss")
	if err != nil {
		t.Fatalf("lastRunFunc(order-miss): %v", err)
	}
	if !got.Equal(fallbackTime) {
		t.Errorf("index miss returned %v, want fallback %v", got, fallbackTime)
	}
	if fallbackCalls != 1 {
		t.Errorf("index miss invoked fallback %d times, want 1", fallbackCalls)
	}
}

// TestCarryLastRunCacheFrom pins the #3201 complement: a rebuilt dispatcher
// inherits warm last-run entries (forward-only) from its predecessor, and a
// nil/empty predecessor is a no-op.
func TestCarryLastRunCacheFrom(t *testing.T) {
	keys := []string{"city"}
	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-time.Hour)

	prev := &memoryOrderDispatcher{}
	prev.rememberLastRun("order-a", keys, newer)
	prev.rememberLastRun("order-b", keys, older)

	next := &memoryOrderDispatcher{}
	next.rememberLastRun("order-a", keys, older) // stale; carry must advance it
	next.carryLastRunCacheFrom(prev)

	if got := next.lastRunCache[orderHistoryCacheKey("order-a", keys)]; !got.Equal(newer) {
		t.Errorf("order-a = %v, want newer %v (forward-only carry)", got, newer)
	}
	if got := next.lastRunCache[orderHistoryCacheKey("order-b", keys)]; !got.Equal(older) {
		t.Errorf("order-b = %v, want %v", got, older)
	}

	next.carryLastRunCacheFrom(&memoryOrderDispatcher{}) // empty source
	next.carryLastRunCacheFrom(nil)                      // nil source
	if len(next.lastRunCache) != 2 {
		t.Errorf("cache size = %d after no-op carries, want 2", len(next.lastRunCache))
	}
}

// A panic inside a detached dispatch goroutine must be contained by
// runDispatchGuarded, not crash the supervisor (the webhook fast-ACK path has
// already returned its HTTP response past any recovery middleware). A nil
// recorder makes dispatchOne panic at its OrderFired emit; the guard must
// recover and log it rather than let the panic escape the goroutine.
func TestRunDispatchGuardedRecoversPanic(t *testing.T) {
	var logs bytes.Buffer
	m := &memoryOrderDispatcher{stderr: &logs} // rec is nil → dispatchOne panics on Record

	order := orders.Order{Name: "boom", Trigger: "webhook", Formula: "f"}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.runDispatchGuarded(context.Background(), beads.NewMemStore(), execStoreTarget{}, order, "/city", "track-x", nil, nil)
	}()

	awaitClose(t, done, "runDispatchGuarded returning after a recovered panic")
	if !strings.Contains(logs.String(), "panic") {
		t.Errorf("expected the recovered panic to be logged, got %q", logs.String())
	}
}

func TestCountClosedOrderTrackingRetentionEligible(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)

	t.Run("returns correct eligible count without deleting", func(t *testing.T) {
		seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+3)
		for i := range minClosedOrderTrackingRetained + 3 {
			seed = append(seed, beads.Bead{
				ID:        fmt.Sprintf("count-%02d", i),
				Title:     "order:count",
				Status:    "closed",
				Type:      "task",
				CreatedAt: now.Add(-8*24*time.Hour + time.Duration(i)*time.Minute),
				Labels:    []string{"order-run:count", labelOrderTracking},
				Ephemeral: true,
			})
		}
		store := beads.NewMemStoreFrom(100, seed, nil)
		policy := orderTrackingRetentionPolicyForConfig(nil)

		count, err := countClosedOrderTrackingRetentionEligible([]beads.Store{store}, now, policy, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// 3 beads exceed the retain-10 floor and are past the 7d TTL.
		if count != 3 {
			t.Fatalf("count = %d, want 3", count)
		}
		// Store must be unchanged — count does not delete.
		for i := range minClosedOrderTrackingRetained + 3 {
			id := fmt.Sprintf("count-%02d", i)
			if _, err := store.Get(id); err != nil {
				t.Fatalf("%s should still exist after count: %v", id, err)
			}
		}
	})

	t.Run("returns 0 when nothing is eligible", func(t *testing.T) {
		store := beads.NewMemStore()
		policy := orderTrackingRetentionPolicyForConfig(nil)
		count, err := countClosedOrderTrackingRetentionEligible([]beads.Store{store}, now, policy, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if count != 0 {
			t.Fatalf("count = %d, want 0 for empty store", count)
		}
	})
}

func TestOrderDispatchMaxDispatchesPerTickConfig(t *testing.T) {
	aa := []orders.Order{{
		Name:         "cap-order",
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      "test-formula",
		Pool:         "worker",
		FormulaLayer: sharedTestFormulaDir,
	}}

	// Unset (zero) preserves the historical default of 4.
	cfgDefault := &config.City{}
	adDefault := buildOrderDispatcherFromOrderSet(nil, t.TempDir(), cfgDefault, aa, events.Discard, &bytes.Buffer{})
	mDefault, ok := adDefault.(*memoryOrderDispatcher)
	if !ok {
		t.Fatalf("expected *memoryOrderDispatcher, got %T", adDefault)
	}
	if mDefault.maxDispatchesPerTick != defaultMaxOrderDispatchesPerTick {
		t.Errorf("default maxDispatchesPerTick = %d, want %d", mDefault.maxDispatchesPerTick, defaultMaxOrderDispatchesPerTick)
	}

	// Configured value of 1 overrides the default.
	one := 1
	cfgOne := &config.City{}
	cfgOne.Orders.MaxDispatchesPerTick = &one
	adOne := buildOrderDispatcherFromOrderSet(nil, t.TempDir(), cfgOne, aa, events.Discard, &bytes.Buffer{})
	mOne, ok := adOne.(*memoryOrderDispatcher)
	if !ok {
		t.Fatalf("expected *memoryOrderDispatcher, got %T", adOne)
	}
	if mOne.maxDispatchesPerTick != 1 {
		t.Errorf("configured maxDispatchesPerTick = %d, want 1", mOne.maxDispatchesPerTick)
	}

	// Zero or negative values fall back to the default rather than passing
	// through: inside the dispatch loop a cap <= 0 means UNCAPPED, so honoring
	// them would silently disable the cap entirely.
	for _, bad := range []int{0, -3} {
		v := bad
		cfgBad := &config.City{}
		cfgBad.Orders.MaxDispatchesPerTick = &v
		adBad := buildOrderDispatcherFromOrderSet(nil, t.TempDir(), cfgBad, aa, events.Discard, &bytes.Buffer{})
		mBad, ok := adBad.(*memoryOrderDispatcher)
		if !ok {
			t.Fatalf("expected *memoryOrderDispatcher, got %T", adBad)
		}
		if mBad.maxDispatchesPerTick != defaultMaxOrderDispatchesPerTick {
			t.Errorf("maxDispatchesPerTick with configured %d = %d, want default %d", bad, mBad.maxDispatchesPerTick, defaultMaxOrderDispatchesPerTick)
		}
	}
}

// A failing exec order recorded only the Go error string — "exit status 1" —
// while the command's own diagnostic went to the controller log and no further.
// Live proof: pr-intake-sweep failed 94/94 across three cities for two days and
// every order.failed event said "exit status 1".
func TestOrderDispatchExecFailureEventCarriesTheCommandsOutput(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer

	const diagnostic = "actor evidence is stale: regenerate the canary"
	aa := []orders.Order{{
		Name:     "sweep",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     `printf '%s\n' "` + diagnostic + `" >&2; exit 1`,
	}}

	m := &memoryOrderDispatcher{
		aa:      aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: shellExecRunner,
		rec:     &rec,
		stderr:  &stderr,
		cfg:     &config.City{},
	}
	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	var msg string
	for _, e := range rec.events {
		if e.Type == events.OrderFailed && e.Subject == "sweep" {
			msg = e.Message
		}
	}
	if msg == "" {
		t.Fatalf("no order.failed event for sweep; stderr = %q", stderr.String())
	}
	if !strings.Contains(msg, diagnostic) {
		t.Fatalf("order.failed dropped the command's own reason; message = %q", msg)
	}
	// The exit status still has to survive alongside it.
	if !strings.Contains(msg, "exit status 1") {
		t.Fatalf("order.failed lost the exit status; message = %q", msg)
	}
}

// The output now rides the event bus into events.jsonl and SSE, so a secret the
// command echoes must be scrubbed on the way in, exactly as the log path does.
func TestOrderDispatchExecFailureEventRedactsSecretsInOutput(t *testing.T) {
	const secret = "ghp_projectedControllerToken0123456789"
	t.Setenv("GITHUB_TOKEN", secret)
	t.Setenv("GH_TOKEN", secret)

	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer

	aa := []orders.Order{{
		Name:     "leaky",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     `printf '%s\n' "$GITHUB_TOKEN" >&2; exit 1`,
	}}

	m := &memoryOrderDispatcher{
		aa:      aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: shellExecRunner,
		rec:     &rec,
		stderr:  &stderr,
		cfg:     &config.City{},
	}
	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	for _, e := range rec.events {
		if e.Type == events.OrderFailed && strings.Contains(e.Message, secret) {
			t.Fatalf("order.failed leaked a projected token onto the event bus: %q", e.Message)
		}
	}
}

// Output is unbounded — a chatty failing order must not push a megabyte of log
// into every subscriber's event stream.
func TestOrderDispatchExecFailureEventBoundsTheOutputItCarries(t *testing.T) {
	store := beads.NewMemStore()
	var rec memRecorder
	var stderr bytes.Buffer

	aa := []orders.Order{{
		Name:     "chatty",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     `awk 'BEGIN{for(i=0;i<20000;i++) print "noise line " i}' >&2; exit 1`,
	}}

	m := &memoryOrderDispatcher{
		aa:      aa,
		storeFn: func(_ execStoreTarget) (beads.Store, error) { return store, nil },
		execRun: shellExecRunner,
		rec:     &rec,
		stderr:  &stderr,
		cfg:     &config.City{},
	}
	m.dispatch(context.Background(), t.TempDir(), time.Now())
	m.drain(context.Background())

	for _, e := range rec.events {
		if e.Type == events.OrderFailed && len(e.Message) > maxOrderFailureOutputBytes*2 {
			t.Fatalf("order.failed message = %d bytes, want bounded near %d", len(e.Message), maxOrderFailureOutputBytes)
		}
	}
}

// TestDispatchWispSubstitutesCallerVarsIntoBeadText is the regression guard for
// #4668: dispatchWisp must thread the caller's runtime vars into
// molecule.Instantiate so a caller `--var` renders into the instantiated bead
// TEXT (Title/Description), not just into compile-time control flow. The var
// carries a non-empty default ("DEFAULT"), so the pre-fix path — which passed
// an empty molecule.Options and fell back to defaults — rendered "DEFAULT"
// instead of the caller value. This test fails on exactly that bug.
func TestDispatchWispSubstitutesCallerVarsIntoBeadText(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "e-var-text.toml"), `
formula = "e-var-text"
version = 1

[vars.subject]
description = "subject to work on"
default = "DEFAULT"

[[steps]]
id = "work"
title = "Work on {{subject}}"
description = "Handle {{subject}} now."
`)

	store := beads.NewMemStore()
	a := orders.Order{Name: "text-order", Trigger: "manual", Formula: "e-var-text", FormulaLayer: dir}

	m := &memoryOrderDispatcher{
		rec:      events.Discard,
		stderr:   lockedStderr(&bytes.Buffer{}),
		cfg:      &config.City{},
		cityName: "test-city",
	}
	m.dispatchWisp(context.Background(), store, execStoreTarget{}, a, t.TempDir(), "gc-tracking", map[string]string{"subject": "widgets"})

	// The wisp root is a legacy molecule container; the substituted text lives
	// on the "work" step bead. Find it by its rendered title prefix.
	all, err := store.List(beads.ListQuery{IncludeClosed: true, AllowScan: true})
	if err != nil {
		t.Fatalf("store.List: %v", err)
	}
	var work *beads.Bead
	for i := range all {
		if strings.HasPrefix(all[i].Title, "Work on") {
			work = &all[i]
			break
		}
	}
	if work == nil {
		var titles []string
		for _, b := range all {
			titles = append(titles, b.Title)
		}
		t.Fatalf("no step bead with title prefix %q created; titles=%v", "Work on", titles)
	}

	if !strings.Contains(work.Description, "widgets") {
		t.Fatalf("step description = %q, want it to contain caller var value \"widgets\"", work.Description)
	}
	if !strings.Contains(work.Title, "widgets") {
		t.Fatalf("step title = %q, want it to contain caller var value \"widgets\"", work.Title)
	}
	if strings.Contains(work.Description, "DEFAULT") {
		t.Fatalf("step description = %q still shows the var default; caller --var did not reach molecule.Instantiate (the #4668 bug)", work.Description)
	}
	if strings.Contains(work.Description, "{{subject}}") {
		t.Fatalf("step description = %q left the placeholder unresolved", work.Description)
	}
}

// TestDispatchWispResolvesFormulaFromAnyConfiguredLayer is the controller-path
// regression for #4378: dispatchWisp must resolve an order's formula from every
// layer the order's scope configures, not just the layer the ORDER FILE was
// found in. This is the controller/webhook dispatch path — the one the issue was
// filed against. Pre-fix, searchPaths was []string{a.FormulaLayer}, so an order
// whose own layer does not ship the formula could never dispatch.
func TestDispatchWispResolvesFormulaFromAnyConfiguredLayer(t *testing.T) {
	packFormulaDir := t.TempDir()
	orderOwnLayer := t.TempDir() // deliberately EMPTY: does not ship the formula
	writeFile(t, filepath.Join(packFormulaDir, "pack-formula.toml"), `
formula = "pack-formula"
version = 1

[[steps]]
id = "work"
title = "Do work"
`)

	store := beads.NewMemStore()
	a := orders.Order{
		Name:         "cross-layer-order",
		Trigger:      "manual",
		Formula:      "pack-formula",
		FormulaLayer: orderOwnLayer,
	}

	m := &memoryOrderDispatcher{
		rec:      events.Discard,
		stderr:   lockedStderr(&bytes.Buffer{}),
		cfg:      &config.City{FormulaLayers: config.FormulaLayers{City: []string{packFormulaDir}}},
		cityName: "test-city",
	}
	m.dispatchWisp(context.Background(), store, execStoreTarget{}, a, t.TempDir(), "gc-tracking", nil)

	all, err := store.List(beads.ListQuery{IncludeClosed: true, AllowScan: true})
	if err != nil {
		t.Fatalf("store.List: %v", err)
	}
	for i := range all {
		if all[i].Title == "Do work" {
			return
		}
	}
	var titles []string
	for _, b := range all {
		titles = append(titles, b.Title)
	}
	t.Fatalf("dispatchWisp created no step bead from a formula shipped by a non-own layer (the #4378 bug); titles=%v", titles)
}

// TestHasOpenWorkStrictIgnoresAForgedOrderRunLabel (architecture B v2,
// mc-v8g4p): a plain task carrying an order's order-run label, even with an
// open child, is no run of the order (orders.IsRunRecord) and holds no
// single-flight, through the per-tick index and its live fallback alike; the
// real molecule root of the same shape still does
// (TestHasOpenWorkStrictBlocksOnWispWithOpenChildren).
func TestHasOpenWorkStrictIgnoresAForgedOrderRunLabel(t *testing.T) {
	store := beads.NewMemStore()
	forged, err := store.Create(beads.Bead{Title: "forged", Type: "task", Labels: []string{"order-run:digest"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{Title: "step", ParentID: forged.ID}); err != nil {
		t.Fatal(err)
	}
	ad := &memoryOrderDispatcher{}
	if has, err := ad.hasOpenWorkStrict(store, "digest", nil); err != nil || has {
		t.Fatalf("hasOpenWorkStrict = %t (%v), want no open work from a plain task", has, err)
	}
	idx := newOrderDispatchTrackingIndex(io.Discard)
	entries, err := idx.entriesForStore(store, "s")
	if err != nil {
		t.Fatal(err)
	}
	if summary := entries["digest"]; summary.openWorkTracking || len(summary.openRoots) != 0 {
		t.Fatalf("index summary %+v, want no run of digest", summary)
	}
}

func TestShellExecRunnerDoesNotInheritSessionIdentity(t *testing.T) {
	t.Setenv("GC_SESSION_ID", "gc-seat-123")
	t.Setenv("GC_ALIAS", "some-seat")
	t.Setenv("GC_AGENT", "some-seat")

	out, err := shellExecRunner(context.Background(),
		`printf 'sid=%s alias=%s agent=%s' "${GC_SESSION_ID:-unset}" "${GC_ALIAS:-unset}" "${GC_AGENT:-unset}"`,
		t.TempDir(), nil)
	if err != nil {
		t.Fatalf("shellExecRunner() error = %v, output = %q", err, out)
	}
	if got, want := string(out), "sid=unset alias=unset agent=unset"; got != want {
		t.Fatalf("order exec inherited the dispatcher's session identity: got %q, want %q", got, want)
	}
}

// TestShellExecRunnerScrubsSessionScopedEnv drives the scrub from
// managedDoltSessionScopedEnvKeys so a session-scoped key added to that list
// later is covered for exec orders too.
func TestShellExecRunnerScrubsSessionScopedEnv(t *testing.T) {
	for _, key := range managedDoltSessionScopedEnvKeys {
		t.Setenv(key, "leak-"+key)
	}

	out, err := shellExecRunner(context.Background(), "env", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("shellExecRunner() error = %v, output = %q", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, _, ok := strings.Cut(line, "=")
		if ok && containsString(managedDoltSessionScopedEnvKeys, key) {
			t.Errorf("order exec env carries session-scoped %q", line)
		}
	}
}

func TestMergeOrderExecEnvExplicitAndUnrelatedKeysSurvive(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin",
		"HOME=/h",
		"FOO=bar",
		"GC_SESSION_ID=gc-seat-123",
		"GC_ALIAS=seat",
		"BEADS_ACTOR=seat",
	}
	env := []string{"GC_ALIAS=reporter", "BEADS_ACTOR=order:x"}

	merged := mergeOrderExecEnv(environ, env)

	counts := map[string]int{}
	for _, entry := range merged {
		counts[entry]++
		if key, _, _ := strings.Cut(entry, "="); key == "GC_SESSION_ID" {
			t.Errorf("seat identity survived merge: %q in %v", entry, merged)
		}
	}
	for _, want := range []string{"GC_ALIAS=reporter", "BEADS_ACTOR=order:x"} {
		if counts[want] != 1 {
			t.Errorf("%q appears %d times, want once: %v", want, counts[want], merged)
		}
	}
	for _, unwanted := range []string{"GC_ALIAS=seat", "BEADS_ACTOR=seat"} {
		if counts[unwanted] != 0 {
			t.Errorf("inherited %q survived alongside the explicit value: %v", unwanted, merged)
		}
	}
	for _, want := range []string{"PATH=/usr/bin", "HOME=/h", "FOO=bar"} {
		if counts[want] != 1 {
			t.Errorf("unrelated %q appears %d times, want once: %v", want, counts[want], merged)
		}
	}
}

func TestOrderExecEnvMergeDropsSeatIdentityKeepsCuratedValues(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("BEADS_ACTOR", "some-seat")

	cityDir := t.TempDir()
	target := execStoreTarget{ScopeRoot: cityDir, ScopeKind: "city", Prefix: "pc"}
	a := orders.Order{Name: "digest", Trigger: "cooldown", Interval: "1m", Exec: "true"}

	envSlice, err := orderExecEnvWithError(cityDir, nil, target, a, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}

	merged := mergeOrderExecEnv([]string{
		"PATH=/usr/bin",
		"HOME=/h",
		"FOO=bar",
		"GC_SESSION_ID=gc-seat-123",
		"GC_ALIAS=some-seat",
		"GC_AGENT=some-seat",
		"BEADS_ACTOR=some-seat",
	}, envSlice)

	got := map[string][]string{}
	for _, entry := range merged {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			got[key] = append(got[key], value)
		}
	}
	for key, want := range map[string]string{
		"PATH":          "/usr/bin",
		"HOME":          "/h",
		"FOO":           "bar",
		"BEADS_ACTOR":   "order:digest",
		"GC_STORE_ROOT": cityDir,
		"GC_RIG":        "",
	} {
		if values := got[key]; len(values) != 1 || values[0] != want {
			t.Errorf("%s = %q, want exactly [%q]", key, values, want)
		}
	}
	for _, key := range []string{"GC_SESSION_ID", "GC_ALIAS", "GC_AGENT"} {
		if values, present := got[key]; present {
			t.Errorf("seat identity %s=%q reached the order env", key, values)
		}
	}
}

// writeOrderRoutingVarsCity writes a city that imports pack ops (which ships
// a worker agent, a manual city order "sweep", and a graph.v2 formula whose
// step targets {{binding_prefix}}worker) once per binding, plus an unrelated
// pack tools that also exports a worker so the bare name is ambiguous.
func writeOrderRoutingVarsCity(t *testing.T, cityDir string, bindings []string) {
	t.Helper()
	writeFile(t, filepath.Join(cityDir, "city.toml"), "\n[workspace]\nname = \"test-city\"\n")
	packDir := filepath.Join(cityDir, "packs", "ops")
	for _, d := range []string{filepath.Join(packDir, "orders"), filepath.Join(packDir, "formulas"), filepath.Join(cityDir, "packs", "tools")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(packDir, "pack.toml"), `
[pack]
name = "ops"
schema = 1

[[agent]]
name = "worker"
scope = "city"
`)
	writeFile(t, filepath.Join(packDir, "orders", "sweep.toml"), `
[order]
formula = "routed-sweep"
trigger = "manual"
scope = "city"
`)
	writeFile(t, filepath.Join(packDir, "formulas", "routed-sweep.toml"), `
formula = "routed-sweep"
version = 2
contract = "graph.v2"

[[steps]]
id = "work"
title = "Sweep"
metadata = { "gc.run_target" = "{{binding_prefix}}worker" }
`)
	writeFile(t, filepath.Join(cityDir, "packs", "tools", "pack.toml"), `
[pack]
name = "tools"
schema = 1

[[agent]]
name = "worker"
scope = "city"
`)
	var packToml strings.Builder
	packToml.WriteString("\n[pack]\nname = \"test-city\"\nschema = 1\n")
	for _, b := range bindings {
		packToml.WriteString("\n[imports." + b + "]\nsource = \"./packs/ops\"\n")
	}
	packToml.WriteString("\n[imports.tools]\nsource = \"./packs/tools\"\n")
	writeFile(t, filepath.Join(cityDir, "pack.toml"), packToml.String())
}

// findScannedOrder scans a city's orders and returns the named one.
func findScannedOrder(t *testing.T, cityDir string, cfg *config.City, name string) (orders.Order, []orders.Order) {
	t.Helper()
	var scanErr bytes.Buffer
	aa, err := scanAllOrders(cityDir, cfg, &scanErr, "gc order list")
	if err != nil {
		t.Fatalf("scanAllOrders: %v (%s)", err, scanErr.String())
	}
	for _, a := range aa {
		if a.Name == name {
			return a, aa
		}
	}
	t.Fatalf("order %q not discovered: %+v", name, aa)
	return orders.Order{}, nil
}

func dispatchRoutingVarsSweep(t *testing.T, bindings []string) (*memRecorder, *bytes.Buffer, beads.Store) {
	t.Helper()
	formulatest.EnableV2ForTest(t)
	cityDir := t.TempDir()
	writeOrderRoutingVarsCity(t, cityDir, bindings)
	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}
	addTestControlDispatcherAgents(cfg, "")
	order, _ := findScannedOrder(t, cityDir, cfg, "sweep")
	target, err := resolveOrderStoreTarget(cityDir, cfg, order)
	if err != nil {
		t.Fatal(err)
	}
	store := beads.NewMemStore()
	tracking, err := store.Create(beads.Bead{Title: "order:sweep", Labels: []string{"order-run:sweep", labelOrderTracking}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &memRecorder{}
	stderr := &bytes.Buffer{}
	m := &memoryOrderDispatcher{cfg: cfg, cityName: "test-city", rec: rec, stderr: stderr}
	m.dispatchWisp(context.Background(), store, target, order, cityDir, tracking.ID, nil)
	return rec, stderr, store
}

func TestOrderDispatchV2BindingPrefixTargetRoutesToOrderPackBinding(t *testing.T) {
	rec, stderr, store := dispatchRoutingVarsSweep(t, []string{"ops"})
	if !rec.hasType(events.OrderCompleted) {
		t.Fatalf("want order.completed; stderr=%s events=%+v", stderr.String(), rec.events)
	}
	all, err := store.List(beads.ListQuery{IncludeClosed: true, AllowScan: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		if b.Title == "Sweep" {
			if got := b.Metadata["gc.routed_to"]; got != "ops.worker" {
				t.Fatalf("step gc.routed_to = %q, want ops.worker", got)
			}
			return
		}
	}
	t.Fatalf("step bead %q not poured; beads=%+v", "Sweep", all)
}

func TestOrderDispatchPackImportedTwiceGetsNoBindingVars(t *testing.T) {
	rec, stderr, _ := dispatchRoutingVarsSweep(t, []string{"ops", "ops2"})
	if !rec.hasType(events.OrderFailed) {
		t.Fatalf("want order.failed for a pack with two bindings; events=%+v", rec.events)
	}
	if !strings.Contains(stderr.String(), `{{binding_prefix}}worker`) {
		t.Fatalf("stderr = %q, want the unresolved binding_prefix target", stderr.String())
	}
}

// writeRigSweepFormula writes a v1 formula rig-sweep whose step title is
// title and whose cmd var defaults to default-cmd.
func writeRigSweepFormula(t *testing.T, formulaDir, title string) {
	t.Helper()
	writeFile(t, filepath.Join(formulaDir, "rig-sweep.toml"), `
formula = "rig-sweep"
description = "root {{cmd}}"

[vars.cmd]
default = "default-cmd"

[[steps]]
id = "work"
title = "`+title+`"
`)
}

func requireBeadTitled(t *testing.T, store beads.Store, want string) {
	t.Helper()
	all, err := store.List(beads.ListQuery{IncludeClosed: true, AllowScan: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		if b.Title == want {
			return
		}
	}
	titles := make([]string, 0, len(all))
	for _, b := range all {
		titles = append(titles, b.Title)
	}
	t.Fatalf("no bead titled %q; titles=%q", want, titles)
}

func TestOrderDispatchRigOrderGetsRigNameAndFormulaVars(t *testing.T) {
	for _, tc := range []struct {
		name  string
		title string
		args  map[string]string
		want  string
	}{
		{name: "rig formula_vars beat formula default", title: "Run {{cmd}}", want: "Run rig-cmd"},
		{name: "rig_name renders", title: "Sweep {{rig_name}}", want: "Sweep frontend"},
		{name: "dispatch args win", title: "Run {{cmd}} in {{rig_name}}", args: map[string]string{"cmd": "arg-cmd", "rig_name": "other"}, want: "Run arg-cmd in other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			rigPath := filepath.Join(cityPath, "frontend")
			if err := os.MkdirAll(rigPath, 0o755); err != nil {
				t.Fatal(err)
			}
			formulaDir := t.TempDir()
			writeRigSweepFormula(t, formulaDir, tc.title)
			cfg := &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Rigs:      []config.Rig{{Name: "frontend", Path: rigPath, FormulaVars: map[string]string{"cmd": "rig-cmd"}}},
				Agents:    []config.Agent{{Name: "worker", Dir: "frontend"}},
			}
			a := orders.Order{Name: "rig-sweep", Rig: "frontend", Formula: "rig-sweep", Trigger: "manual", FormulaLayer: formulaDir}
			target, err := resolveOrderStoreTarget(cityPath, cfg, a)
			if err != nil {
				t.Fatal(err)
			}
			store := beads.NewMemStore()
			tracking, err := store.Create(beads.Bead{Title: "order:rig-sweep", Labels: []string{"order-run:rig-sweep:rig:frontend", labelOrderTracking}})
			if err != nil {
				t.Fatal(err)
			}
			var rec memRecorder
			var stderr bytes.Buffer
			m := &memoryOrderDispatcher{cfg: cfg, cityName: "test-city", rec: &rec, stderr: &stderr}
			m.dispatchWisp(context.Background(), store, target, a, cityPath, tracking.ID, tc.args)
			if !rec.hasType(events.OrderCompleted) {
				t.Fatalf("want order.completed; events=%+v stderr=%s", rec.events, stderr.String())
			}
			requireBeadTitled(t, store, tc.want)
		})
	}
}

func TestOrderFormulaVars(t *testing.T) {
	packDir := filepath.Join("/city", "packs", "ops")
	order := orders.Order{Name: "sweep", Rig: "frontend", FormulaLayer: filepath.Join(packDir, "formulas")}
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "frontend", FormulaVars: map[string]string{"cmd": "rig-cmd", "rig_name": "rig-var"}},
			{Name: "backend", FormulaVars: map[string]string{"cmd": "backend-cmd"}},
		},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", BindingName: "ops", SourceDir: packDir},
			{Name: "worker", Dir: "frontend", BindingName: "tools", SourceDir: filepath.Join("/city", "packs", "tools")},
		},
	}

	t.Run("precedence", func(t *testing.T) {
		args := map[string]string{"cmd": "arg-cmd"}
		got := orderFormulaVars(cfg, order, args)
		want := map[string]string{"cmd": "arg-cmd", "rig_name": "rig-var", "binding_name": "ops", "binding_prefix": "ops."}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("orderFormulaVars = %v, want %v", got, want)
		}
		if len(args) != 1 {
			t.Fatalf("args mutated: %v", args)
		}
	})

	t.Run("rig order without formula_vars gets rig_name", func(t *testing.T) {
		got := orderFormulaVars(&config.City{Rigs: []config.Rig{{Name: "frontend"}}}, orders.Order{Name: "sweep", Rig: "frontend"}, nil)
		want := map[string]string{"rig_name": "frontend"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("orderFormulaVars = %v, want %v", got, want)
		}
	})

	t.Run("nil cfg copies args", func(t *testing.T) {
		args := map[string]string{"cmd": "arg-cmd"}
		got := orderFormulaVars(nil, order, args)
		got["extra"] = "x"
		if fmt.Sprint(got) != fmt.Sprint(map[string]string{"cmd": "arg-cmd", "extra": "x"}) || len(args) != 1 {
			t.Fatalf("orderFormulaVars(nil) = %v (args %v), want an independent copy", got, args)
		}
	})

	t.Run("city order gets empty rig_name and root binding", func(t *testing.T) {
		rootDir := "/city"
		cityCfg := &config.City{Agents: []config.Agent{{Name: "worker", SourceDir: rootDir}}}
		got := orderFormulaVars(cityCfg, orders.Order{Name: "sweep", FormulaLayer: filepath.Join(rootDir, "formulas")}, nil)
		want := map[string]string{"rig_name": "", "binding_name": "", "binding_prefix": ""}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("orderFormulaVars = %v, want %v", got, want)
		}
	})

	t.Run("ambiguous binding leaves binding vars unset", func(t *testing.T) {
		twice := &config.City{Agents: []config.Agent{
			{Name: "worker", BindingName: "ops", SourceDir: packDir},
			{Name: "worker", BindingName: "ops2", SourceDir: packDir},
		}}
		got := orderFormulaVars(twice, orders.Order{Name: "sweep", FormulaLayer: filepath.Join(packDir, "formulas")}, nil)
		if _, ok := got["binding_name"]; ok {
			t.Fatalf("binding_name set for a pack with two bindings: %v", got)
		}
		if _, ok := got["binding_prefix"]; ok {
			t.Fatalf("binding_prefix set for a pack with two bindings: %v", got)
		}
	})
}
