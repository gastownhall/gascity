package session

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
	sessionexec "github.com/gastownhall/gascity/internal/runtime/exec"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
	"github.com/gastownhall/gascity/internal/runtime/tmux"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

func immediateStaleKeyDetectionWaiter(context.Context, string) error { return nil }

type manualStaleKeyDetectionWaiter struct {
	entered     chan string
	release     chan struct{}
	releaseOnce sync.Once
}

func newManualStaleKeyDetectionWaiter(t *testing.T) *manualStaleKeyDetectionWaiter {
	t.Helper()
	w := &manualStaleKeyDetectionWaiter{
		entered: make(chan string, 1),
		release: make(chan struct{}),
	}
	t.Cleanup(w.allow)
	return w
}

func (w *manualStaleKeyDetectionWaiter) wait(ctx context.Context, name string) error {
	select {
	case w.entered <- name:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *manualStaleKeyDetectionWaiter) allow() {
	w.releaseOnce.Do(func() { close(w.release) })
}

func awaitStaleKeyWaiterEntry(t *testing.T, waiter *manualStaleKeyDetectionWaiter, want string) {
	t.Helper()
	select {
	case got := <-waiter.entered:
		if got != want {
			t.Fatalf("stale-key waiter entered for %q, want %q", got, want)
		}
	case <-time.After(goroutineHangBudget):
		t.Fatalf("timed out waiting for stale-key waiter entry for %q", want)
	}
}

func awaitSessionOperation(t *testing.T, result <-chan error, description string) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(goroutineHangBudget):
		t.Fatalf("timed out waiting for %s", description)
		return nil
	}
}

type startOverrideProvider struct {
	*runtime.Fake
	startErr error
}

type noImmediateProvider struct {
	runtime.Provider
}

type providerWithoutProcessScanner struct {
	runtime.Provider
}

type orphanScanProvider struct {
	*runtime.Fake
	city         string // stamped on each result without one, as the process table reads GC_CITY
	results      []runtime.LiveRuntime
	findErr      error
	terminateErr error
	events       []string
	// afterTerminate lists, by PID, the roots a termination leaves behind: a
	// descendant whose parent carried the session too, and which the next scan
	// reports as a root of its own.
	afterTerminate map[int][]runtime.LiveRuntime
	terminatedPIDs []int
}

func (p *orphanScanProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	p.events = append(p.events, "start:"+cfg.Env["GC_SESSION_ID"])
	return p.Fake.Start(ctx, name, cfg)
}

func (p *orphanScanProvider) FindRuntimesBySessionID(id string) ([]runtime.LiveRuntime, error) {
	p.events = append(p.events, "find:"+id)
	out := make([]runtime.LiveRuntime, len(p.results))
	copy(out, p.results)
	for i := range out {
		if out[i].SessionID == "" {
			out[i].SessionID = id
		}
		if out[i].City == "" {
			out[i].City = p.city
		}
	}
	return out, p.findErr
}

// TerminateRuntime records the call and, when it succeeds, does what a real
// termination does to the next scan: the runtime is gone from it, and whatever
// it orphaned appears in its place.
func (p *orphanScanProvider) TerminateRuntime(r runtime.LiveRuntime) error {
	p.events = append(p.events, "terminate:"+r.SessionID)
	if p.terminateErr != nil {
		return p.terminateErr
	}
	p.terminatedPIDs = append(p.terminatedPIDs, r.PID)
	p.results = slices.DeleteFunc(p.results, func(live runtime.LiveRuntime) bool { return live.PID == r.PID })
	p.results = append(p.results, p.afterTerminate[r.PID]...)
	return nil
}

// orphanGateEvents is what the pre-start gate records around terminating one
// orphan: where terminating a root can surface new ones, a second scan
// confirms it surfaced none.
func orphanGateEvents(id string) []string {
	events := []string{"find:" + id, "terminate:" + id}
	if proctable.RescanAfterTermination {
		events = append(events, "find:"+id)
	}
	return events
}

type nonRunningStopRecorder struct {
	*runtime.Fake
	stopCalls int
	stopErr   error
}

func (p *nonRunningStopRecorder) IsRunning(string) bool {
	return false
}

func (p *nonRunningStopRecorder) Stop(name string) error {
	p.stopCalls++
	if p.stopErr != nil {
		return p.stopErr
	}
	return p.Fake.Stop(name)
}

func (p *startOverrideProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.startErr != nil {
		return p.startErr
	}
	return p.Fake.Start(ctx, name, cfg)
}

// failOnceStartProvider simulates a stale session key: the first Start
// after arming succeeds but the process immediately dies (IsRunning returns
// false). The second Start (fresh retry) succeeds and stays running.
type failOnceStartProvider struct {
	*runtime.Fake
	armed   bool
	dieOnce bool // set after armed Start to make IsRunning return false once
}

func (p *failOnceStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.armed {
		p.armed = false
		p.dieOnce = true
		// Start "succeeds" but process will appear dead on next IsRunning check.
		return p.Fake.Start(ctx, name, cfg)
	}
	p.dieOnce = false
	return p.Fake.Start(ctx, name, cfg)
}

func (p *failOnceStartProvider) IsRunning(name string) bool {
	if p.dieOnce {
		p.dieOnce = false
		// Simulate: process started but died immediately (stale key).
		_ = p.Stop(name) // actually kill it so state is consistent
		return false
	}
	return p.Fake.IsRunning(name)
}

// dieAndFailProvider: first Start succeeds but process dies immediately,
// second Start fails outright. Simulates stale key + provider unavailable.
type dieAndFailProvider struct {
	*runtime.Fake
	callCount int
}

func (p *dieAndFailProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	p.callCount++
	if p.callCount == 1 {
		// First call: start succeeds but process will appear dead.
		return p.Fake.Start(ctx, name, cfg)
	}
	// Second call (fresh retry): fail outright.
	return errors.New("provider unavailable")
}

func (p *dieAndFailProvider) IsRunning(name string) bool {
	if p.callCount == 1 {
		// After first Start: process died (stale key).
		_ = p.Stop(name)
		return false
	}
	return p.Fake.IsRunning(name) //nolint:staticcheck // intentional: IsRunning is not on Fake, it's on Provider
}

type startupDeathProvider struct {
	*runtime.Fake
	armed     bool
	failRetry bool
}

func (p *startupDeathProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.armed {
		p.armed = false
		return fmt.Errorf("%w: session %q", runtime.ErrSessionDiedDuringStartup, name)
	}
	if p.failRetry {
		return errors.New("provider unavailable")
	}
	return p.Fake.Start(ctx, name, cfg)
}

type lateSuccessStartProvider struct {
	*runtime.Fake
	startErr error
}

func (p *lateSuccessStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	if id := cfg.Env["GC_SESSION_ID"]; id != "" {
		_ = p.SetMeta(name, "GC_SESSION_ID", id)
	}
	if token := cfg.Env["GC_INSTANCE_TOKEN"]; token != "" {
		_ = p.SetMeta(name, "GC_INSTANCE_TOKEN", token)
	}
	if p.startErr != nil {
		return p.startErr
	}
	return nil
}

func createTestWait(t *testing.T, store beads.Store, sessionID string) beads.Bead {
	t.Helper()
	wait, err := store.Create(beads.Bead{
		Type:   WaitBeadType,
		Labels: []string{WaitBeadLabel, "session:" + sessionID},
		Metadata: map[string]string{
			"session_id": sessionID,
			"state":      "pending",
		},
	})
	if err != nil {
		t.Fatalf("create wait: %v", err)
	}
	return wait
}

type waitFailStore struct {
	*beads.MemStore
}

type failMetadataKeyStore struct {
	*beads.MemStore
	key string
}

func (s failMetadataKeyStore) SetMetadata(id, key, value string) error {
	if key == s.key {
		return errors.New("set metadata failed")
	}
	return s.MemStore.SetMetadata(id, key, value)
}

func (s waitFailStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == WaitBeadLabel || strings.HasPrefix(query.Label, "session:") {
		return nil, errors.New("wait list failed")
	}
	return s.MemStore.List(query)
}

func (s waitFailStore) ListByLabel(label string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if label == WaitBeadLabel || strings.HasPrefix(label, "session:") {
		return nil, errors.New("wait list failed")
	}
	return s.MemStore.ListByLabel(label, limit, opts...)
}

func TestCreate(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if info.Template != "helper" {
		t.Errorf("Template = %q, want %q", info.Template, "helper")
	}
	if info.Title != "my chat" {
		t.Errorf("Title = %q, want %q", info.Title, "my chat")
	}
	if info.State != StateActive {
		t.Errorf("State = %q, want %q", info.State, StateActive)
	}
	if info.ID == "" {
		t.Error("ID is empty")
	}

	// Verify the tmux session was started.
	if !sp.IsRunning(info.SessionName) {
		t.Error("runtime session not started")
	}

	// Verify bead was created with correct type and labels.
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Type != BeadType {
		t.Errorf("bead Type = %q, want %q", b.Type, BeadType)
	}
	if b.Status != "open" {
		t.Errorf("bead Status = %q, want %q", b.Status, "open")
	}
	hasLabel := false
	for _, l := range b.Labels {
		if l == LabelSession {
			hasLabel = true
		}
	}
	if !hasLabel {
		t.Errorf("bead missing label %q", LabelSession)
	}
	if b.Metadata["generation"] != "1" {
		t.Errorf("generation = %q, want 1", b.Metadata["generation"])
	}
	if b.Metadata["continuation_epoch"] != "1" {
		t.Errorf("continuation_epoch = %q, want 1", b.Metadata["continuation_epoch"])
	}
	if b.Metadata["instance_token"] == "" {
		t.Error("instance_token is empty")
	}
	var startCall runtime.Call
	foundStart := false
	for _, call := range sp.Calls {
		if call.Method == "Start" {
			startCall = call
			foundStart = true
			break
		}
	}
	if !foundStart {
		t.Fatalf("runtime calls = %v, want Start", sp.Calls)
	}
	if got := startCall.Config.Env["GC_SESSION_ID"]; got != info.ID {
		t.Errorf("GC_SESSION_ID = %q, want %q", got, info.ID)
	}
	if got := startCall.Config.Env["GC_CONTINUATION_EPOCH"]; got != "1" {
		t.Errorf("GC_CONTINUATION_EPOCH = %q, want 1", got)
	}
	if got := startCall.Config.Env["GC_RUNTIME_EPOCH"]; got != "1" {
		t.Errorf("GC_RUNTIME_EPOCH = %q, want 1", got)
	}
	if got := startCall.Config.Env["GC_INSTANCE_TOKEN"]; got == "" {
		t.Error("GC_INSTANCE_TOKEN is empty")
	}
	if got := startCall.Config.Env["GC_DIR"]; got != "/tmp" {
		t.Errorf("GC_DIR = %q, want %q", got, "/tmp")
	}
}

// TestRetireConfiguredNamedSessionIdentifiersFreesCanonicalIdentity pins that the
// Manager.Close named-session retirement path frees the durable canonical-identity
// record (canonical_instance_name / canonical_pool_slot) alongside the legacy
// identifiers, matching RetireNamedSessionPatch. Regression guard for the second
// retirement path that stranded canonical identity after the S19 stage-2 fix.
func TestRetireConfiguredNamedSessionIdentifiersFreesCanonicalIdentity(t *testing.T) {
	store := beads.NewMemStore()

	b, err := store.Create(beads.Bead{
		Type: BeadType,
		Metadata: map[string]string{
			NamedSessionMetadataKey:       "true",
			NamedSessionIdentityMetadata:  "myrig/worker",
			"session_name":                "test-city--myrig--worker",
			"session_name_explicit":       "true",
			CanonicalInstanceNameMetadata: "myrig/worker",
			CanonicalPoolSlotMetadata:     "3",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got := b
	got.Metadata = retiredIdentifiersPatch(b).Apply(b.Metadata)
	if v := got.Metadata[CanonicalInstanceNameMetadata]; v != "" {
		t.Errorf("%s = %q, want cleared", CanonicalInstanceNameMetadata, v)
	}
	if v := got.Metadata[CanonicalPoolSlotMetadata]; v != "" {
		t.Errorf("%s = %q, want cleared", CanonicalPoolSlotMetadata, v)
	}
	// Legacy identifiers stay cleared too (unchanged behavior).
	if v := got.Metadata["session_name"]; v != "" {
		t.Errorf("session_name = %q, want cleared", v)
	}
}

func TestCreateKillsUntrackedOrphanBeforeStart(t *testing.T) {
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city: t.TempDir(),
		Fake: runtime.NewFake(),
		results: []runtime.LiveRuntime{{
			PID:       1234,
			IsTracked: false,
		}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := append(orphanGateEvents(info.ID), "start:"+info.ID)
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

// setRootIsCityInfrastructure replaces the pre-start fence's classification
// for one test.
func setRootIsCityInfrastructure(t *testing.T, classify func(runtime.LiveRuntime) (bool, error)) {
	t.Helper()
	prev := rootIsCityInfrastructure
	rootIsCityInfrastructure = classify
	t.Cleanup(func() { rootIsCityInfrastructure = prev })
}

func TestCreateLeavesAnInfrastructureRootAloneAndStarts(t *testing.T) {
	setRootIsCityInfrastructure(t, func(runtime.LiveRuntime) (bool, error) { return true, nil })
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city:    t.TempDir(),
		Fake:    runtime.NewFake(),
		results: []runtime.LiveRuntime{{PID: 1234, StartIdentity: "7"}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := []string{"find:" + info.ID, "start:" + info.ID}
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

// TestCreateRefusesStartWhenAnOrphanCannotBeClassified is the regression test
// for a root whose command line could not be read passing the infrastructure
// fence as "not infrastructure". Where orphan scan errors refuse the start
// (Windows), it must be neither terminated nor passed over: the start is
// refused, as for an orphan that could not be confirmed dead.
func TestCreateRefusesStartWhenAnOrphanCannotBeClassified(t *testing.T) {
	if !orphanScanErrorsRefuseStart {
		t.Skip("orphan scan errors refuse the start only on Windows")
	}
	setRootIsCityInfrastructure(t, func(runtime.LiveRuntime) (bool, error) {
		return false, errors.New("command line unreadable")
	})
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city:    t.TempDir(),
		Fake:    runtime.NewFake(),
		results: []runtime.LiveRuntime{{PID: 1234, StartIdentity: "7"}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	_, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err == nil || !strings.Contains(err.Error(), "command line unreadable") {
		t.Fatalf("Create error = %v, want a refusal carrying the classification failure", err)
	}
	for _, e := range sp.events {
		if strings.HasPrefix(e, "terminate:") || strings.HasPrefix(e, "start:") {
			t.Fatalf("events = %v; a root that could not be classified must be neither terminated nor started beside", sp.events)
		}
	}
}

// TestCreateLeavesAnUnclassifiableRootRunningAndStarts is the same root where
// orphan scan errors do not refuse the start: the classification failure is
// logged, the root is left running rather than terminated on a command line
// nobody read, and the replacement starts.
func TestCreateLeavesAnUnclassifiableRootRunningAndStarts(t *testing.T) {
	if orphanScanErrorsRefuseStart {
		t.Skip("orphan scan errors refuse the start on this platform")
	}
	setRootIsCityInfrastructure(t, func(runtime.LiveRuntime) (bool, error) {
		return false, errors.New("command line unreadable")
	})
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city:    t.TempDir(),
		Fake:    runtime.NewFake(),
		results: []runtime.LiveRuntime{{PID: 1234, StartIdentity: "7"}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := []string{"find:" + info.ID, "start:" + info.ID}
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

// TestCreateStartsAfterAPartialOrphanScan pins a scan that returned a root and
// an error, where orphan scan errors do not refuse the start: the root the scan
// did surface is terminated, the error is logged, and the replacement starts.
func TestCreateStartsAfterAPartialOrphanScan(t *testing.T) {
	if orphanScanErrorsRefuseStart {
		t.Skip("orphan scan errors refuse the start on this platform")
	}
	setRootIsCityInfrastructure(t, func(runtime.LiveRuntime) (bool, error) { return false, nil })
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city:    t.TempDir(),
		Fake:    runtime.NewFake(),
		findErr: errors.New("partial scan failed"),
		results: []runtime.LiveRuntime{{PID: 1234, StartIdentity: "7"}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := append(orphanGateEvents(info.ID), "start:"+info.ID)
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

// TestCreateRefusesStartAfterAPartialOrphanScan is the same scan where orphan
// scan errors refuse the start (Windows): the root it did surface is still
// terminated, but the start is refused on the scan error.
func TestCreateRefusesStartAfterAPartialOrphanScan(t *testing.T) {
	if !orphanScanErrorsRefuseStart {
		t.Skip("orphan scan errors refuse the start only on Windows")
	}
	setRootIsCityInfrastructure(t, func(runtime.LiveRuntime) (bool, error) { return false, nil })
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city:    t.TempDir(),
		Fake:    runtime.NewFake(),
		findErr: errors.New("partial scan failed"),
		results: []runtime.LiveRuntime{{PID: 1234, StartIdentity: "7"}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	_, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err == nil || !strings.Contains(err.Error(), "partial scan failed") {
		t.Fatalf("Create error = %v, want a refusal carrying the scan error", err)
	}
	if !slices.Equal(sp.terminatedPIDs, []int{1234}) {
		t.Fatalf("terminated PIDs %v, want [1234]: the root a partial scan surfaced is still terminated; events = %v", sp.terminatedPIDs, sp.events)
	}
	if hasEventPrefix(sp.events, "start:") {
		t.Fatalf("Start was attempted after a partial scan; events = %v", sp.events)
	}
}

// TestCreateScansAgainForRootsItsTerminationsSurfaced is the orphan the gate
// never saw. While it scanned, the grandchild's parent carried the session's
// identity too, so the grandchild was no root; once that parent exited it was
// one, and no scan was left to find it. Where terminating a root can surface
// new ones, the gate scans until a pass terminates nothing.
func TestCreateScansAgainForRootsItsTerminationsSurfaced(t *testing.T) {
	sp := &orphanScanProvider{
		city:           t.TempDir(),
		Fake:           runtime.NewFake(),
		results:        []runtime.LiveRuntime{{PID: 1234, StartIdentity: "7"}},
		afterTerminate: map[int][]runtime.LiveRuntime{1234: {{PID: 5678, StartIdentity: "9"}}},
	}
	mgr := newTestManager(t, beads.NewMemStore(), sp, WithCityPath(sp.city))

	if _, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := []int{1234}
	if proctable.RescanAfterTermination {
		want = []int{1234, 5678}
	}
	if !slices.Equal(sp.terminatedPIDs, want) {
		t.Fatalf("terminated PIDs %v, want %v; events = %v", sp.terminatedPIDs, want, sp.events)
	}
}

// TestCreateRefusesWhileOrphansKeepSurfacing bounds those scans: a runtime
// whose every termination surfaces another is not confirmed gone.
func TestCreateRefusesWhileOrphansKeepSurfacing(t *testing.T) {
	if !proctable.RescanAfterTermination {
		t.Skip("terminating a root surfaces no new roots on this platform")
	}
	chain := map[int][]runtime.LiveRuntime{}
	for pid := 100; pid <= 100+maxOrphanPasses; pid++ {
		chain[pid] = []runtime.LiveRuntime{{PID: pid + 1, StartIdentity: "1"}}
	}
	sp := &orphanScanProvider{
		city:           t.TempDir(),
		Fake:           runtime.NewFake(),
		results:        []runtime.LiveRuntime{{PID: 100, StartIdentity: "1"}},
		afterTerminate: chain,
	}
	mgr := newTestManager(t, beads.NewMemStore(), sp, WithCityPath(sp.city))

	_, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err == nil || !strings.Contains(err.Error(), "still appearing") {
		t.Fatalf("Create error = %v, want a refusal while orphans keep surfacing", err)
	}
	if hasEventPrefix(sp.events, "start:") {
		t.Fatalf("Start was attempted while orphans kept surfacing; events = %v", sp.events)
	}
}

func TestCreateSkipsTrackedRuntimeBeforeStart(t *testing.T) {
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city: t.TempDir(),
		Fake: runtime.NewFake(),
		results: []runtime.LiveRuntime{{
			PID:       1234,
			IsTracked: true,
		}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := []string{"find:" + info.ID, "start:" + info.ID}
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

func TestCreateSkipsUntrackedRuntimeFromOtherCityBeforeStart(t *testing.T) {
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		Fake: runtime.NewFake(),
		results: []runtime.LiveRuntime{{
			PID:       1234,
			City:      "/tmp/other-city",
			IsTracked: false,
		}},
	}
	mgr := newTestManager(t, store, sp) // a city of its own, not /tmp/other-city

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := []string{"find:" + info.ID, "start:" + info.ID}
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

func TestCreateKillsUntrackedOrphanFromSameCityBeforeStartWithNormalizedPath(t *testing.T) {
	realCity := t.TempDir()
	aliasCity := filepath.Join(t.TempDir(), "city-link")
	if err := os.Symlink(realCity, aliasCity); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		Fake: runtime.NewFake(),
		results: []runtime.LiveRuntime{{
			PID:       1234,
			City:      realCity,
			IsTracked: false,
		}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(aliasCity))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := append(orphanGateEvents(info.ID), "start:"+info.ID)
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
}

// TestCreateRefusesStartWhenOrphanNotConfirmedDead pins the fail-closed
// contract: when an untracked same-session orphan cannot be confirmed dead
// (TerminateRuntime errors — e.g. it survived SIGKILL), Create must refuse to
// start a replacement rather than race the survivor for the same work bead. A
// concurrent scan error is logged and treated as fail-closed, so the orphan the
// scan did surface is still targeted. No Start is attempted.
func TestCreateRefusesStartWhenOrphanNotConfirmedDead(t *testing.T) {
	store := beads.NewMemStore()
	sp := &orphanScanProvider{
		city:         t.TempDir(),
		Fake:         runtime.NewFake(),
		findErr:      errors.New("partial scan failed"),
		terminateErr: errors.New("terminate failed"),
		results: []runtime.LiveRuntime{{
			PID:       1234,
			IsTracked: false,
		}},
	}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	_, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err == nil {
		t.Fatal("Create succeeded despite an orphan that could not be confirmed dead")
	}
	if !strings.Contains(err.Error(), "orphan cleanup") {
		t.Fatalf("Create error = %v, want pre-start orphan cleanup refusal", err)
	}
	for _, e := range sp.events {
		if strings.HasPrefix(e, "start:") {
			t.Fatalf("Start was attempted despite unconfirmed orphan; events = %v", sp.events)
		}
	}
	want := []string{"find:", "terminate:"}
	for i, prefix := range want {
		if i >= len(sp.events) || !strings.HasPrefix(sp.events[i], prefix) {
			t.Fatalf("events = %v, want prefixes %v", sp.events, want)
		}
	}
}

// acpOrphanScanProvider augments orphanScanProvider with ACP route bookkeeping
// so a resume that reserves an ACP route before the pre-start orphan gate can
// be observed unwinding that reservation when the gate refuses. RouteACP and
// Unroute record into the same events slice as the scan/start calls.
type acpOrphanScanProvider struct {
	*orphanScanProvider
}

func (p *acpOrphanScanProvider) RouteACP(name string) { p.events = append(p.events, "route:"+name) }
func (p *acpOrphanScanProvider) Unroute(name string)  { p.events = append(p.events, "unroute:"+name) }

// seedSuspendedResumeTarget creates a session backed by a clean orphan scanner
// and suspends it, so a subsequent Manager.Start/StartRuntimeOnly takes the
// resume path (stopped runtime, non-empty resume command) and reaches the
// pre-start orphan gate. It clears the recorded events after suspend so callers
// observe only the resume attempt, and returns the provider ready to be armed
// with an orphan.
func seedSuspendedResumeTarget(t *testing.T) (*Manager, *orphanScanProvider, Info) {
	t.Helper()
	store := beads.NewMemStore()
	sp := &orphanScanProvider{Fake: runtime.NewFake(), city: t.TempDir()}
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: t.TempDir(), Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	sp.events = nil
	return mgr, sp, info
}

func hasEventPrefix(events []string, prefix string) bool {
	for _, e := range events {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}

// armUnconfirmedOrphan makes killExistingOrphans surface a same-session
// untracked orphan whose termination fails, i.e. one that cannot be confirmed
// dead. This is the fixture shape TestCreateRefusesStartWhenOrphanNotConfirmedDead
// uses for the Create path.
func armUnconfirmedOrphan(sp *orphanScanProvider) {
	sp.results = []runtime.LiveRuntime{{PID: 1234, IsTracked: false}}
	sp.terminateErr = errors.New("terminate failed")
}

// armConfirmedDeadOrphan makes killExistingOrphans surface a same-session
// untracked orphan that terminates cleanly (confirmed dead), so the gate lets
// the Start proceed.
func armConfirmedDeadOrphan(sp *orphanScanProvider) {
	sp.results = []runtime.LiveRuntime{{PID: 1234, IsTracked: false}}
	sp.terminateErr = nil
}

// TestStartRefusesResumeWhenOrphanNotConfirmedDead drives the real
// Manager.Start -> ensureRunning path (chat.go ~388) with the same
// not-confirmed-dead orphan fixture the Create behavioral test uses, and pins
// the runtime behavior of the fix: Start returns a pre-start orphan cleanup
// error and no replacement runtime is started (sp.Start is never called). A
// regression that swallowed the gate error (e.g. `if orphanErr != nil { /*
// no-op */ }`) would pass errcheck and the structural scan but fail here.
func TestStartRefusesResumeWhenOrphanNotConfirmedDead(t *testing.T) {
	mgr, sp, info := seedSuspendedResumeTarget(t)
	armUnconfirmedOrphan(sp)

	err := mgr.Start(context.Background(), testActor(mgr, ActorOperator), info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir})
	if err == nil {
		t.Fatal("Start succeeded despite an orphan that could not be confirmed dead")
	}
	if !strings.Contains(err.Error(), "orphan cleanup") {
		t.Fatalf("Start error = %v, want pre-start orphan cleanup refusal", err)
	}
	if hasEventPrefix(sp.events, "start:") {
		t.Fatalf("Start was attempted despite unconfirmed orphan; events = %v", sp.events)
	}
	want := []string{"find:", "terminate:"}
	for i, prefix := range want {
		if i >= len(sp.events) || !strings.HasPrefix(sp.events[i], prefix) {
			t.Fatalf("events = %v, want prefixes %v", sp.events, want)
		}
	}
}

// TestStartRuntimeOnlyRefusesRespawnWhenOrphanNotConfirmedDead is the
// StartRuntimeOnly (reconciler respawn bridge, chat.go ~508) counterpart of
// TestStartRefusesResumeWhenOrphanNotConfirmedDead.
func TestStartRuntimeOnlyRefusesRespawnWhenOrphanNotConfirmedDead(t *testing.T) {
	mgr, sp, info := seedSuspendedResumeTarget(t)
	armUnconfirmedOrphan(sp)

	err := startRuntimeOnly(t, mgr, info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir})
	if err == nil {
		t.Fatal("StartRuntimeOnly succeeded despite an orphan that could not be confirmed dead")
	}
	if !strings.Contains(err.Error(), "orphan cleanup") {
		t.Fatalf("StartRuntimeOnly error = %v, want pre-start orphan cleanup refusal", err)
	}
	if hasEventPrefix(sp.events, "start:") {
		t.Fatalf("Start was attempted despite unconfirmed orphan; events = %v", sp.events)
	}
	want := []string{"find:", "terminate:"}
	for i, prefix := range want {
		if i >= len(sp.events) || !strings.HasPrefix(sp.events[i], prefix) {
			t.Fatalf("events = %v, want prefixes %v", sp.events, want)
		}
	}
}

// TestStartProceedsWhenOrphanConfirmedDead is the positive counterpart: when
// the same-session orphan IS confirmed dead, Manager.Start proceeds and starts
// the replacement runtime. It proves the gate does not over-refuse.
func TestStartProceedsWhenOrphanConfirmedDead(t *testing.T) {
	mgr, sp, info := seedSuspendedResumeTarget(t)
	armConfirmedDeadOrphan(sp)

	if err := mgr.Start(context.Background(), testActor(mgr, ActorOperator), info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := append(orphanGateEvents(info.ID), "start:"+info.ID)
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
	if !sp.IsRunning(info.SessionName) {
		t.Fatalf("runtime session %q not running after resume", info.SessionName)
	}
}

// TestStartRuntimeOnlyProceedsWhenOrphanConfirmedDead is the StartRuntimeOnly
// positive counterpart.
func TestStartRuntimeOnlyProceedsWhenOrphanConfirmedDead(t *testing.T) {
	mgr, sp, info := seedSuspendedResumeTarget(t)
	armConfirmedDeadOrphan(sp)

	if err := startRuntimeOnly(t, mgr, info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir}); err != nil {
		t.Fatalf("StartRuntimeOnly: %v", err)
	}
	want := append(orphanGateEvents(info.ID), "start:"+info.ID)
	if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", sp.events, want)
	}
	if !sp.IsRunning(info.SessionName) {
		t.Fatalf("runtime session %q not running after respawn", info.SessionName)
	}
}

// AC-7: an untracked root carrying this session's identity and city that the
// provider claims as a live runtime it does not list (LiveUnlisted: a pane of
// its socket on a server it cannot reach) is not an orphan: the start refuses
// with ErrRuntimeUnavailable naming the pid, terminating nothing, not even a
// reparented sibling, and starting nothing. The claim wins over the detached
// user-service fence (SESSION-START-028): a claimed root in a foreign service
// cgroup still refuses the start, and an unclaimed foreign service and an
// ordinary orphan ahead of it in the results are not terminated either.
func TestStartRefusesLiveUnlistedRoot(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		cgroups map[int]string
	}{
		{name: "plain"},
		{name: "service cgroup", cgroups: map[int]string{
			1236: "0::/user.slice/user-1000.slice/user@1000.service/app.slice/devserver.service",
			1235: "0::/user.slice/user-1000.slice/user@1000.service/app.slice/tmux-spawn-9.scope",
			1234: "0::/user.slice/user-1000.slice/user@1000.service/app.slice/agent-host.service",
		}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			root := t.TempDir()
			for pid, cgroup := range fixture.cgroups {
				dir := filepath.Join(root, strconv.Itoa(pid))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "cgroup"), []byte(cgroup+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			proctable.SetScanRootForTesting(t, root)
			testStartRefusesLiveUnlistedRoot(t, len(fixture.cgroups) > 0)
		})
	}
}

func testStartRefusesLiveUnlistedRoot(t *testing.T, withService bool) {
	t.Helper()
	for _, tc := range []struct {
		name  string
		start func(mgr *Manager, info Info) error
	}{
		{"Start", func(mgr *Manager, info Info) error {
			return mgr.Start(context.Background(), testActor(mgr, ActorOperator), info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir})
		}},
		{"StartRuntimeOnly", func(mgr *Manager, info Info) error {
			return startRuntimeOnly(t, mgr, info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, sp, info := seedSuspendedResumeTarget(t)
			sp.results = []runtime.LiveRuntime{
				{PID: 1235, PPID: 1},
				{PID: 1234, PPID: 4200, ParentIsProviderInfrastructure: true, LiveUnlisted: true},
			}
			if withService {
				sp.results = append([]runtime.LiveRuntime{{PID: 1236, PPID: 1}}, sp.results...)
			}

			err := tc.start(mgr, info)
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("%s error = %v, want it to wrap runtime.ErrRuntimeUnavailable", tc.name, err)
			}
			if !strings.Contains(err.Error(), "pid=1234") {
				t.Fatalf("%s error = %v, want it to name pid=1234", tc.name, err)
			}
			if hasEventPrefix(sp.events, "terminate:") || hasEventPrefix(sp.events, "start:") {
				t.Fatalf("events = %v, want no terminate and no start", sp.events)
			}
		})
	}
}

// AC-7: a LiveUnlisted claim the provider makes on a listing that failed
// (the scan returns a whole-scan failure: its tracking is unknown) refuses
// the start like any claim, and the refusal names that failure, since the
// provider could only not rule the root out. Without a scan error, or with
// only unreadable entries, which leave tracking known, it says the root is
// the provider's.
func TestStartRefusalNamesAFailedListing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		findErr error
		want    []string
		notWant string
	}{
		{"no scan error", nil, []string{"belongs to the provider but is not listed by it"}, "could not rule it out"},
		{"unreadable entry", &proctable.EntryError{PID: 77, Err: errors.New("reading environ of pid 77: permission denied")}, []string{"belongs to the provider but is not listed by it"}, "could not rule it out"},
		{"failed listing", errors.New("exec provider pack: tracking: exec provider pack inventory: context deadline exceeded"), []string{"could not rule it out", "inventory: context deadline exceeded"}, "belongs to the provider but"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, sp, info := seedSuspendedResumeTarget(t)
			sp.results = []runtime.LiveRuntime{{PID: 1234, PPID: 1, LiveUnlisted: true}}
			sp.findErr = tc.findErr

			err := mgr.Start(context.Background(), testActor(mgr, ActorOperator), info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir})
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("Start error = %v, want it to wrap runtime.ErrRuntimeUnavailable", err)
			}
			for _, want := range append([]string{"pid=1234"}, tc.want...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Start error = %v, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), tc.notWant) {
				t.Errorf("Start error = %v, want no %q", err, tc.notWant)
			}
			if hasEventPrefix(sp.events, "terminate:") || hasEventPrefix(sp.events, "start:") {
				t.Fatalf("events = %v, want no terminate and no start", sp.events)
			}
		})
	}
}

// AC-7: a root with no LiveUnlisted claim is an orphan whoever its parent is:
// one reparented to init, and one whose parent is tmux but which its provider
// does not claim (a subprocess or ACP provider, or a tmux server an agent
// started on a socket of its own) are terminated and the start proceeds.
func TestStartRuntimeOnlyTerminatesRootsTheProviderDoesNotClaim(t *testing.T) {
	for _, tc := range []struct {
		name string
		root runtime.LiveRuntime
	}{
		{name: "reparented", root: runtime.LiveRuntime{PID: 1234, PPID: 1}},
		{name: "tmux-parented", root: runtime.LiveRuntime{PID: 1234, PPID: 4200, ParentIsProviderInfrastructure: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, sp, info := seedSuspendedResumeTarget(t)
			sp.results = []runtime.LiveRuntime{tc.root}

			if err := startRuntimeOnly(t, mgr, info.ID, BuildResumeCommand(info), runtime.Config{WorkDir: info.WorkDir}); err != nil {
				t.Fatalf("StartRuntimeOnly: %v", err)
			}
			want := []string{"find:" + info.ID, "terminate:" + info.ID, "start:" + info.ID}
			if got := strings.Join(sp.events, ","); got != strings.Join(want, ",") {
				t.Fatalf("events = %v, want %v", sp.events, want)
			}
		})
	}
}

// TestStartUnwindsACPRouteWhenOrphanNotConfirmedDead pins the route-unwinding
// half of the fix: when the resume path reserved an ACP route before the
// pre-start orphan gate, a refusal must call unroute() so the reservation is
// released rather than leaked. It seeds an ACP-transport session bead directly
// (mirroring the legacy-ACP fixtures elsewhere in this file) so ensureRunning
// reserves a route via RouteACP, then arms a not-confirmed-dead orphan and
// asserts Unroute fires and no runtime Start is attempted.
func TestStartUnwindsACPRouteWhenOrphanNotConfirmedDead(t *testing.T) {
	store := beads.NewMemStore()
	sp := &acpOrphanScanProvider{orphanScanProvider: &orphanScanProvider{Fake: runtime.NewFake(), city: t.TempDir()}}
	armUnconfirmedOrphan(sp.orphanScanProvider)
	mgr := newTestManager(t, store, sp, WithCityPath(sp.city))

	b, err := store.Create(beads.Bead{
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"state":     string(StateSuspended),
			"provider":  "claude",
			"transport": "acp",
			"work_dir":  "/tmp",
			"command":   "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create bead: %v", err)
	}
	sessName := sessionNameFor(b.ID)
	if err := store.SetMetadata(b.ID, "session_name", sessName); err != nil {
		t.Fatalf("SetMetadata(session_name): %v", err)
	}
	sp.events = nil

	err = mgr.Start(context.Background(), testActor(mgr, ActorOperator), b.ID, "claude", runtime.Config{WorkDir: "/tmp"})
	if err == nil {
		t.Fatal("Start succeeded despite an orphan that could not be confirmed dead")
	}
	if !strings.Contains(err.Error(), "orphan cleanup") {
		t.Fatalf("Start error = %v, want pre-start orphan cleanup refusal", err)
	}
	if hasEventPrefix(sp.events, "start:") {
		t.Fatalf("Start was attempted despite unconfirmed orphan; events = %v", sp.events)
	}
	if !hasEventPrefix(sp.events, "route:") {
		t.Fatalf("expected an ACP route reservation before the gate; events = %v", sp.events)
	}
	if !hasEventPrefix(sp.events, "unroute:") {
		t.Fatalf("ACP route reservation was not unwound on refusal; events = %v", sp.events)
	}
}

func TestCreateWithProviderWithoutProcessScannerStillStarts(t *testing.T) {
	store := beads.NewMemStore()
	fake := runtime.NewFake()
	mgr := newTestManager(t, store, &providerWithoutProcessScanner{Provider: fake})

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !fake.IsRunning(info.SessionName) {
		t.Fatalf("runtime session %q was not started", info.SessionName)
	}
}

func TestRuntimeStartCallSitesCleanOrphansFirst(t *testing.T) {
	tests := []struct {
		file   string
		idExpr string
	}{
		{file: "manager.go", idExpr: "b.ID"},
		{file: "chat.go", idExpr: "id"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(".", tt.file))
			if err != nil {
				t.Fatalf("read %s: %v", tt.file, err)
			}
			lines := strings.Split(string(data), "\n")
			starts := 0
			for i, line := range lines {
				if !strings.Contains(line, "m.sp.Start(ctx, sessName, cfg)") {
					continue
				}
				starts++
				// The cleanup call may sit a few lines above the Start when its
				// result gates the Start (manager.go wraps it in an
				// `if orphanErr := …; orphanErr != nil` refusal), so scan a
				// short preceding window rather than only the immediate line.
				if !orphanCleanupPrecedes(lines, i, tt.idExpr) {
					t.Errorf("%s:%d Start is not preceded by orphan cleanup using %s", tt.file, i+1, tt.idExpr)
				}
			}
			if starts == 0 {
				t.Fatalf("%s contains no m.sp.Start(ctx, sessName, cfg) call sites", tt.file)
			}
		})
	}
}

// orphanCleanupPrecedes reports whether m.killExistingOrphans(ctx, idExpr)
// appears within the short window of non-blank lines preceding the Start at
// index before. The window keeps the "every Start is guarded by orphan
// cleanup" invariant while tolerating the gate wrapper that consumes the
// cleanup's error.
func orphanCleanupPrecedes(lines []string, before int, idExpr string) bool {
	needle := "m.killExistingOrphans(ctx, " + idExpr + ")"
	// The start's incarnation mint (and its env) sits between the orphan
	// kill and the Start (I-MINT), so the window spans it.
	const window = 24
	seen := 0
	for i := before - 1; i >= 0 && seen < window; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		seen++
		if strings.Contains(lines[i], needle) {
			return true
		}
	}
	return false
}

func TestUpdateTemplateOverridesRejectsRunningSessionUnderLock(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"}); !errors.Is(err, ErrSessionActive) {
		t.Fatalf("UpdateTemplateOverrides active error = %v, want ErrSessionActive", err)
	}
}

func TestUpdateTemplateOverridesRejectsLiveRuntimeEvenWhenStateLooksDormant(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetMetadataBatch(info.ID, map[string]string{"state": string(StateAsleep)}); err != nil {
		t.Fatalf("SetMetadataBatch: %v", err)
	}

	if _, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"}); !errors.Is(err, ErrSessionActive) {
		t.Fatalf("UpdateTemplateOverrides live-runtime error = %v, want ErrSessionActive", err)
	}
}

func TestUpdateTemplateOverridesAllowsSuspendedSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	overrides, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if err != nil {
		t.Fatalf("UpdateTemplateOverrides suspended: %v", err)
	}
	if got := overrides["permission_mode"]; got != "auto-edit" {
		t.Fatalf("permission_mode = %q, want auto-edit", got)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := b.Metadata["opt_permission_mode"]; got != "auto-edit" {
		t.Fatalf("opt_permission_mode = %q, want auto-edit", got)
	}
}

func TestUpdateTemplateOverridesRejectsRecentWakeInFlight(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := store.SetMetadata(info.ID, "last_woke_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("SetMetadata(last_woke_at): %v", err)
	}

	_, err = mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if !errors.Is(err, ErrSessionActive) {
		t.Fatalf("UpdateTemplateOverrides recent wake err = %v, want ErrSessionActive", err)
	}
}

func TestUpdateTemplateOverridesRejectsPendingCreateClaim(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := store.SetMetadata(info.ID, "pending_create_claim", "true"); err != nil {
		t.Fatalf("SetMetadata(pending_create_claim): %v", err)
	}

	_, err = mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if !errors.Is(err, ErrSessionActive) {
		t.Fatalf("UpdateTemplateOverrides pending create err = %v, want ErrSessionActive", err)
	}
}

func TestUpdateTemplateOverridesWakeInFlightGraceBoundary(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)
	mgr.clk = &clock.Fake{Time: time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	insideGrace := mgr.clk.Now().Add(-templateOverrideWakeInFlightGrace() + time.Second).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(info.ID, "last_woke_at", insideGrace); err != nil {
		t.Fatalf("SetMetadata(last_woke_at inside): %v", err)
	}
	_, err = mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if !errors.Is(err, ErrSessionActive) {
		t.Fatalf("UpdateTemplateOverrides inside grace err = %v, want ErrSessionActive", err)
	}

	outsideGrace := mgr.clk.Now().Add(-templateOverrideWakeInFlightGrace() - time.Second).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(info.ID, "last_woke_at", outsideGrace); err != nil {
		t.Fatalf("SetMetadata(last_woke_at outside): %v", err)
	}
	overrides, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if err != nil {
		t.Fatalf("UpdateTemplateOverrides outside grace: %v", err)
	}
	if got := overrides["permission_mode"]; got != "auto-edit" {
		t.Fatalf("permission_mode = %q, want auto-edit", got)
	}
}

func TestUpdateTemplateOverridesAllowsOldWakeTimestamp(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	oldWake := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	if err := store.SetMetadata(info.ID, "last_woke_at", oldWake); err != nil {
		t.Fatalf("SetMetadata(last_woke_at): %v", err)
	}

	overrides, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if err != nil {
		t.Fatalf("UpdateTemplateOverrides old wake: %v", err)
	}
	if got := overrides["permission_mode"]; got != "auto-edit" {
		t.Fatalf("permission_mode = %q, want auto-edit", got)
	}
}

func TestUpdateTemplateOverridesUsesManagerClockForWakeWindow(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)
	mgr.clk = &clock.Fake{Time: time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	oldForManagerClock := mgr.clk.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(info.ID, "last_woke_at", oldForManagerClock); err != nil {
		t.Fatalf("SetMetadata(last_woke_at): %v", err)
	}

	overrides, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if err != nil {
		t.Fatalf("UpdateTemplateOverrides old fake-clock wake: %v", err)
	}
	if got := overrides["permission_mode"]; got != "auto-edit" {
		t.Fatalf("permission_mode = %q, want auto-edit", got)
	}
}

func TestUpdateTemplateOverridesAllowsFailedCreateWithRecentWake(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)
	mgr.clk = &clock.Fake{Time: time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := store.SetMetadataBatch(info.ID, map[string]string{
		"state":        string(StateFailedCreate),
		"last_woke_at": mgr.clk.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("SetMetadataBatch: %v", err)
	}

	overrides, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if err != nil {
		t.Fatalf("UpdateTemplateOverrides failed-create recent wake: %v", err)
	}
	if got := overrides["permission_mode"]; got != "auto-edit" {
		t.Fatalf("permission_mode = %q, want auto-edit", got)
	}
}

func TestUpdateTemplateOverridesRepairsMalformedMetadata(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := store.SetMetadata(info.ID, "template_overrides", "{not-json"); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}

	overrides, err := mgr.UpdateTemplateOverrides(info.ID, map[string]string{"permission_mode": "auto-edit"})
	if err != nil {
		t.Fatalf("UpdateTemplateOverrides malformed metadata: %v", err)
	}
	if got := overrides["permission_mode"]; got != "auto-edit" {
		t.Fatalf("permission_mode = %q, want auto-edit", got)
	}
}

func TestCreateConfirmsStartedStateWithoutControllerDriftHash(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: map[string]string{"BEADS_DIR": "/tmp/beads"}, Resume: ProviderResume{}, Hints: runtime.Config{
			Env:              map[string]string{"GC_CITY": "test-city"},
			FingerprintExtra: map[string]string{"depends_on": "db"},
			SessionLive:      []string{"echo live"},
		}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Metadata["started_config_hash"]; got != "" {
		t.Fatalf("started_config_hash = %q, want empty so controller owns drift hashes", got)
	}
	if got := b.Metadata["started_live_hash"]; got != "" {
		t.Fatalf("started_live_hash = %q, want empty so controller owns drift hashes", got)
	}
	if got := b.Metadata["live_hash"]; got != "" {
		t.Fatalf("live_hash = %q, want empty so controller owns drift hashes", got)
	}
	if got := b.Metadata["state_reason"]; got != "creation_complete" {
		t.Fatalf("state_reason = %q, want creation_complete", got)
	}
	if got := b.Metadata["creation_complete_at"]; got == "" {
		t.Fatal("creation_complete_at is empty")
	}
}

func TestCreateDefaultsTitleToTemplate(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Title != "helper" {
		t.Errorf("Title = %q, want %q", b.Title, "helper")
	}
}

func TestCreateSessionBeadOnlyDefaultsTitleToTemplate(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Title != "helper" {
		t.Errorf("Title = %q, want %q", b.Title, "helper")
	}
}

func TestCreateSessionBeadOnly(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}
	if info.Template != "helper" {
		t.Errorf("Template = %q, want %q", info.Template, "helper")
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Metadata["generation"] != "1" {
		t.Errorf("generation = %q, want 1", b.Metadata["generation"])
	}
	if b.Metadata["continuation_epoch"] != "1" {
		t.Errorf("continuation_epoch = %q, want 1", b.Metadata["continuation_epoch"])
	}
	if b.Metadata["instance_token"] == "" {
		t.Error("instance_token is empty")
	}
	if info.ID == "" {
		t.Error("ID is empty")
	}

	// Verify the runtime session was NOT started.
	if sp.IsRunning(info.SessionName) {
		t.Error("runtime session should not be started in bead-only mode")
	}

	// Verify bead was created with state "start-pending" (not "active").
	if b.Metadata["state"] != string(StateStartPending) {
		t.Errorf("bead state = %q, want %q", b.Metadata["state"], StateStartPending)
	}
	if b.Metadata["session_name"] == "" {
		t.Error("bead missing session_name metadata")
	}
}

// TestCreateSessionBeadOnlyStampsPendingCreateStartedAtFromManagerClock pins
// that pending_create_started_at is read from the Manager's injected clock,
// not the real wall clock. The never-started pending-create lease
// (cmd/gc/session_reconciler.go pendingCreateNeverStartedLeaseExpiredInfo)
// anchors on this timestamp and compares it against clock.Fake in reconciler
// tests; if the stamp comes from real time instead, the anchor and the
// comparison live on different timelines and the lease can never expire in
// those tests, silently disabling the rollback safety net.
func TestCreateSessionBeadOnlyStampsPendingCreateStartedAtFromManagerClock(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)
	fakeNow := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	mgr.clk = &clock.Fake{Time: fakeNow}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	got, err := time.Parse(time.RFC3339, b.Metadata["pending_create_started_at"])
	if err != nil {
		t.Fatalf("pending_create_started_at = %q, not RFC3339: %v", b.Metadata["pending_create_started_at"], err)
	}
	if !got.Equal(fakeNow) {
		t.Errorf("pending_create_started_at = %v, want %v (manager clock, not real wall clock)", got, fakeNow)
	}
}

func TestGetSurfacesAgentNameMetadata(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}
	if err := store.SetMetadata(info.ID, "agent_name", "myrig/helper-adhoc-123"); err != nil {
		t.Fatalf("SetMetadata(agent_name): %v", err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.AgentName != "myrig/helper-adhoc-123" {
		t.Fatalf("AgentName = %q, want %q", got.AgentName, "myrig/helper-adhoc-123")
	}
}

// TestGetSurfacesLastNudgeDeliveredAtMetadata verifies that
// `metadata.last_nudge_delivered_at` (stamped by the nudge dispatcher on
// successful delivery) round-trips through Info.LastNudgeDeliveredAt so
// `gc session list` can render the "LAST NUDGE" column. The stamp lives
// on the session bead so operators can spot warm sessions whose delivery
// loop has stalled (queued items piling up while the timestamp stays old).
func TestGetSurfacesLastNudgeDeliveredAtMetadata(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}

	stamp := time.Date(2026, 5, 11, 12, 0, 0, 0, time.UTC)
	if err := store.SetMetadata(info.ID, MetadataLastNudgeDeliveredAt, stamp.Format(time.RFC3339)); err != nil {
		t.Fatalf("SetMetadata(%s): %v", MetadataLastNudgeDeliveredAt, err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.LastNudgeDeliveredAt.Equal(stamp) {
		t.Fatalf("LastNudgeDeliveredAt = %v, want %v", got.LastNudgeDeliveredAt, stamp)
	}
}

// TestGetIgnoresInvalidLastNudgeDeliveredAtMetadata ensures a malformed
// metadata value leaves Info.LastNudgeDeliveredAt zero rather than
// surfacing a parser error. The stamp is best-effort observability —
// any future schema drift must degrade gracefully instead of breaking
// the read path that powers `gc session list`.
func TestGetIgnoresInvalidLastNudgeDeliveredAtMetadata(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}
	if err := store.SetMetadata(info.ID, MetadataLastNudgeDeliveredAt, "not-a-timestamp"); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.LastNudgeDeliveredAt.IsZero() {
		t.Fatalf("LastNudgeDeliveredAt = %v, want zero (unparsable RFC3339 must not surface)", got.LastNudgeDeliveredAt)
	}
}

func TestCreateSessionNamedWithTransport_UsesExplicitSessionName(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "my chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("CreateSessionNamedWithTransport: %v", err)
	}
	if info.SessionName != "sky" {
		t.Fatalf("SessionName = %q, want sky", info.SessionName)
	}
	if !sp.IsRunning("sky") {
		t.Fatal("expected runtime session named sky to be running")
	}
}

func TestCreateSessionNamedWithTransport_RejectsReusedName(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	if _, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "first", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err != nil {
		t.Fatalf("first CreateSessionNamedWithTransport: %v", err)
	}
	if _, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "second", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err == nil {
		t.Fatal("expected session name conflict")
	} else if !errors.Is(err, ErrSessionNameExists) {
		t.Fatalf("expected ErrSessionNameExists, got %v", err)
	}
}

func TestCreateSessionNamedWithTransport_ClosedSessionStillReservesName(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "first", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("first CreateSessionNamedWithTransport: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "second", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err == nil {
		t.Fatal("expected closed session to keep reserving its explicit name")
	} else if !errors.Is(err, ErrSessionNameExists) {
		t.Fatalf("expected ErrSessionNameExists, got %v", err)
	}
}

func TestCreateSessionNamedWithTransport_FailedStartDoesNotBurnExplicitName(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	sp.StartErrors["sky"] = errors.New("boom")
	mgr := newTestManager(t, store, sp)

	if _, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "first", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err == nil {
		t.Fatal("expected start failure")
	}
	if err := ensureSessionNameAvailable(beadstest.Sessions(store), "sky"); err != nil {
		t.Fatalf("ensureSessionNameAvailable after failed start = %v, want nil", err)
	}

	delete(sp.StartErrors, "sky")
	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "second", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("retry CreateSessionNamedWithTransport: %v", err)
	}
	if info.SessionName != "sky" {
		t.Fatalf("SessionName = %q, want sky", info.SessionName)
	}
}

func TestCreateSessionNamedWithTransport_ConvergesLateSuccessStartError(t *testing.T) {
	store := beads.NewMemStore()
	sp := &lateSuccessStartProvider{
		Fake:     runtime.NewFake(),
		startErr: context.DeadlineExceeded,
	}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "first", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("CreateSessionNamedWithTransport: %v", err)
	}
	if info.SessionName != "sky" {
		t.Fatalf("SessionName = %q, want sky", info.SessionName)
	}
	if !sp.IsRunning("sky") {
		t.Fatal("runtime session should remain running after late-success convergence")
	}
	got, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatal("session bead should remain open after late-success convergence")
	}
}

func TestCreateSessionNamedWithTransport_ClearsACPRouteAfterDuplicateRuntimeFailure(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)
	mgr := newTestManager(t, store, autoSP)

	if err := acpSP.Start(context.Background(), "sky", runtime.Config{}); err != nil {
		t.Fatalf("seed acp start: %v", err)
	}
	if _, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "first", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "acp", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err == nil {
		t.Fatal("expected duplicate runtime failure")
	} else if !errors.Is(err, ErrSessionNameExists) {
		t.Fatalf("expected ErrSessionNameExists, got %v", err)
	}
	if err := acpSP.Stop("sky"); err != nil {
		t.Fatalf("seed acp stop: %v", err)
	}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "second", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("retry CreateSessionNamedWithTransport: %v", err)
	}
	if !defaultSP.IsRunning(info.SessionName) {
		t.Fatalf("default backend should own %q after ACP duplicate cleanup", info.SessionName)
	}
	if acpSP.IsRunning(info.SessionName) {
		t.Fatalf("ACP backend should not own %q after cleanup", info.SessionName)
	}
}

func TestCreateSessionBeadOnlyNamed_UsesExplicitSessionName(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, ExplicitName: "sky", Template: "helper", Title: "queued", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnlyNamed: %v", err)
	}
	if info.SessionName != "sky" {
		t.Fatalf("SessionName = %q, want sky", info.SessionName)
	}
	if sp.IsRunning("sky") {
		t.Fatal("runtime session should not be started in bead-only mode")
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want true", b.Metadata["pending_create_claim"])
	}
}

func TestCreateSessionAliasedBeadOnlyNamed_SetsPendingCreateMetadata(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Alias: "worker", ExplicitName: "test-city--worker", Template: "worker", Title: "queued", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionAliasedBeadOnlyNamed: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want true", got)
	}
	startedAt := b.Metadata["pending_create_started_at"]
	if startedAt == "" {
		t.Fatal("pending_create_started_at is empty")
	}
	if _, err := time.Parse(time.RFC3339, startedAt); err != nil {
		t.Fatalf("pending_create_started_at = %q, want RFC3339: %v", startedAt, err)
	}
}

func TestCreateSessionBeadOnly_SetsPendingCreateClaimForWakeSignal(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{BeadOnly: true, Template: "helper", Title: "queued", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Resume: ProviderResume{}})
	if err != nil {
		t.Fatalf("CreateSessionBeadOnly: %v", err)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want %q", b.Metadata["pending_create_claim"], "true")
	}
}

func TestCreateRoutesACPSessionsThroughAutoProvider(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	mgr := newTestManager(t, store, sessionauto.New(defaultSP, acpSP))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "acp chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "acp", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if defaultSP.IsRunning(info.SessionName) {
		t.Fatalf("default backend should not own ACP session %q", info.SessionName)
	}
	if !acpSP.IsRunning(info.SessionName) {
		t.Fatalf("ACP backend should own session %q", info.SessionName)
	}
}

func TestSuspendAndResume(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Suspend.
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	// Verify runtime session stopped.
	if sp.IsRunning(info.SessionName) {
		t.Error("runtime session should be stopped after suspend")
	}

	// Verify bead state updated.
	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateSuspended {
		t.Errorf("State = %q, want %q", got.State, StateSuspended)
	}

	// Suspend again is idempotent.
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend (idempotent): %v", err)
	}

	// Resume via Attach.
	err = mgr.Attach(context.Background(), testActor(mgr, ActorOperator), info.ID, "claude --resume", runtime.Config{})
	if err != nil {
		t.Fatalf("Attach (resume): %v", err)
	}

	// Verify runtime session restarted.
	if !sp.IsRunning(info.SessionName) {
		t.Error("runtime session should be running after resume")
	}

	// Verify state back to active.
	got, err = mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateActive {
		t.Errorf("State = %q, want %q", got.State, StateActive)
	}
}

func TestClose(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	wait := createTestWait(t, store, info.ID)

	// Close active session.
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Verify runtime stopped.
	if sp.IsRunning(info.SessionName) {
		t.Error("runtime session should be stopped after close")
	}

	// Verify bead closed.
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Status != "closed" {
		t.Errorf("bead Status = %q, want %q", b.Status, "closed")
	}
	wait, err = store.Get(wait.ID)
	if err != nil {
		t.Fatalf("store.Get(wait): %v", err)
	}
	if wait.Metadata["state"] != waitStateCanceled {
		t.Fatalf("wait state = %q, want %q", wait.Metadata["state"], waitStateCanceled)
	}

	// Close again is idempotent.
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close (idempotent): %v", err)
	}
}

func TestCloseRemovesRuntimeMCPSnapshot(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	cityPath := t.TempDir()
	mgr := newTestManager(t, store, sp, WithCityPath(cityPath))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := PersistRuntimeMCPServersSnapshot(cityPath, info.ID, []runtime.MCPServerConfig{{
		Name:      "identity",
		Transport: runtime.MCPTransportHTTP,
		URL:       "https://example.invalid/mcp",
	}}); err != nil {
		t.Fatalf("PersistRuntimeMCPServersSnapshot: %v", err)
	}
	if _, err := os.Stat(runtimeMCPServersSnapshotPath(cityPath, info.ID)); err != nil {
		t.Fatalf("Stat(runtime snapshot): %v", err)
	}

	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(runtimeMCPServersSnapshotPath(cityPath, info.ID)); !os.IsNotExist(err) {
		t.Fatalf("runtime snapshot still exists after close, stat err = %v", err)
	}
}

func TestClose_ConfiguredNamedSessionRetiresIdentifiers(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "mayor", ExplicitName: "test-city--mayor", Template: "mayor", Title: "Mayor", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{
			"configured_named_session":  "true",
			"configured_named_identity": "mayor",
		}})
	if err != nil {
		t.Fatalf("CreateSessionAliasedNamedWithTransportAndMetadata: %v", err)
	}

	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Status; got != "closed" {
		t.Fatalf("Status = %q, want closed", got)
	}
	if got := b.Metadata["alias"]; got != "" {
		t.Fatalf("alias = %q, want empty", got)
	}
	if got := b.Metadata["session_name"]; got != "" {
		t.Fatalf("session_name = %q, want empty", got)
	}
	if got := b.Metadata["session_name_explicit"]; got != "" {
		t.Fatalf("session_name_explicit = %q, want empty", got)
	}
	if got := b.Metadata["alias_history"]; got != "mayor" {
		t.Fatalf("alias_history = %q, want mayor", got)
	}
}

// TestClose_NamedSessionByIdentityRetiresIdentifiers covers ga-841: a
// configured named session recognized only by its configured_named_identity
// (the boolean configured_named_session flag absent — e.g. a legacy or
// partially-tagged bead) must still release its runtime name on close, and the
// freed name must be reusable for a fresh same-named session. This is the
// "create a named session, close it, assert its name is FREE" acceptance.
func TestClose_NamedSessionByIdentityRetiresIdentifiers(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "refinery", ExplicitName: "test-city--refinery", Template: "refinery", Title: "Refinery", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{
			"configured_named_identity": "refinery",
		}})
	if err != nil {
		t.Fatalf("CreateSessionAliasedNamedWithTransportAndMetadata: %v", err)
	}

	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Metadata["session_name"]; got != "" {
		t.Fatalf("session_name = %q, want empty after close", got)
	}
	if got := b.Metadata["alias"]; got != "" {
		t.Fatalf("alias = %q, want empty after close", got)
	}

	// The freed runtime name must be available for a fresh session.
	if err := ensureSessionNameAvailable(beadstest.Sessions(store), "test-city--refinery"); err != nil {
		t.Fatalf("ensureSessionNameAvailable after close = %v, want nil", err)
	}
}

func TestCreateInjectsUnifiedSessionRuntimeEnv(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "", ExplicitName: "test-city--mayor", Template: "reviewer", Title: "Mayor", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: map[string]string{"GC_AGENT": "stale"}, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{
			"configured_named_session":  "true",
			"configured_named_identity": "mayor",
			"session_origin":            "named",
		}})
	if err != nil {
		t.Fatalf("CreateSessionAliasedNamedWithTransportAndMetadata: %v", err)
	}

	var start *runtime.Call
	for i := range sp.Calls {
		if sp.Calls[i].Method == "Start" {
			start = &sp.Calls[i]
			break
		}
	}
	if start == nil {
		t.Fatalf("Start call not recorded: %#v", sp.Calls)
	}
	env := start.Config.Env
	for key, want := range map[string]string{
		"GC_SESSION_ID":     info.ID,
		"GC_SESSION_NAME":   "test-city--mayor",
		"GC_ALIAS":          "mayor",
		"GC_TEMPLATE":       "reviewer",
		"GC_SESSION_ORIGIN": "named",
		"GC_AGENT":          "mayor",
		"BEADS_ACTOR":       "mayor",
	} {
		if got := env[key]; got != want {
			t.Fatalf("Env[%s] = %q, want %q (env=%v)", key, got, want, env)
		}
	}
	if !strings.Contains(env["GIT_SSH_COMMAND"], "ServerAliveInterval") {
		t.Fatalf("GIT_SSH_COMMAND = %q, want SSH keepalive", env["GIT_SSH_COMMAND"])
	}
}

func TestCreateMergesSSHKeepaliveIntoExistingGitSSHCommand(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	_, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "", ExplicitName: "test-city--worker", Template: "worker", Title: "Worker", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: map[string]string{"GIT_SSH_COMMAND": "ssh -i /keys/id -o IdentitiesOnly=yes"}, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{
			"session_origin": "ephemeral",
		}})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	cfg := sp.LastStartConfig("test-city--worker")
	if cfg == nil {
		t.Fatalf("Start call not recorded: %#v", sp.Calls)
	}
	got := cfg.Env["GIT_SSH_COMMAND"]
	if !strings.Contains(got, "ServerAliveInterval") {
		t.Fatalf("GIT_SSH_COMMAND = %q, want keepalive", got)
	}
	if !strings.Contains(got, "-i /keys/id") {
		t.Fatalf("GIT_SSH_COMMAND = %q, want original key flags", got)
	}
}

// namedSessionCityConfigFixture returns a minimal city configuration in
// which the V2-bound named session has canonical identity "gastown.mayor"
// (bare alias "mayor"), backed by a matching agent template.
func namedSessionCityConfigFixture() *config.City {
	return &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:        "mayor",
			BindingName: "gastown",
		}},
		NamedSessions: []config.NamedSession{{
			Template:    "mayor",
			BindingName: "gastown",
		}},
	}
}

// unboundNamedSessionCityConfigFixture returns a city whose named session
// "mayor" has no binding, so its canonical identity is the bare "mayor".
func unboundNamedSessionCityConfigFixture() *config.City {
	return &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "mayor"}},
		NamedSessions: []config.NamedSession{{Template: "mayor"}},
	}
}

// createNamedStampMeta creates a session through createStarted
// (beadOnly=false) or createBeadOnly (beadOnly=true) on a Manager wired with
// cfg and returns the stored bead's metadata.
func createNamedStampMeta(t *testing.T, cfg *config.City, beadOnly bool, alias string, extra map[string]string) map[string]string {
	t.Helper()
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, runtime.NewFake(), WithCityConfig(cfg))
	info, err := mgr.CreateSession(context.Background(), CreateOptions{
		BeadOnly:     beadOnly,
		Alias:        alias,
		ExplicitName: "test-city--" + strings.ReplaceAll(alias, ".", "--"),
		Template:     "mayor",
		Title:        "Mayor",
		Command:      "claude",
		WorkDir:      "/tmp",
		Provider:     "claude",
		ExtraMeta:    extra,
	})
	if err != nil {
		t.Fatalf("CreateSession(beadOnly=%v, alias=%q): %v", beadOnly, alias, err)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	return b.Metadata
}

func assertNamedStamp(t *testing.T, meta map[string]string, wantIdentity string) {
	t.Helper()
	if wantIdentity == "" {
		if got := meta[NamedSessionMetadataKey]; got != "" {
			t.Errorf("%s = %q, want empty", NamedSessionMetadataKey, got)
		}
		if got := meta[NamedSessionIdentityMetadata]; got != "" {
			t.Errorf("%s = %q, want empty", NamedSessionIdentityMetadata, got)
		}
		return
	}
	if got := meta[NamedSessionMetadataKey]; got != "true" {
		t.Errorf("%s = %q, want %q", NamedSessionMetadataKey, got, "true")
	}
	if got := meta[NamedSessionIdentityMetadata]; got != wantIdentity {
		t.Errorf("%s = %q, want %q", NamedSessionIdentityMetadata, got, wantIdentity)
	}
}

// TestCreateStarted_DerivesConfiguredNamedSessionFromCityConfig covers
// ga-m42o8w: with a city config wired via WithCityConfig, createStarted
// stamps configured_named_session/configured_named_identity from the
// config's named-session spec table, even when ExtraMeta omits them. The
// stamped identity is the canonical qualified identity ("gastown.mayor").
func TestCreateStarted_DerivesConfiguredNamedSessionFromCityConfig(t *testing.T) {
	meta := createNamedStampMeta(t, namedSessionCityConfigFixture(), false, "gastown.mayor",
		map[string]string{"session_origin": "manual"})
	assertNamedStamp(t, meta, "gastown.mayor")
}

// TestCreateStarted_CityConfigOverridesFalseExtraMetaClaim: derivation is
// authoritative in both directions. An alias that names no configured named
// session gets no stamp even when ExtraMeta falsely claims one.
func TestCreateStarted_CityConfigOverridesFalseExtraMetaClaim(t *testing.T) {
	meta := createNamedStampMeta(t, namedSessionCityConfigFixture(), false, "not-a-configured-alias", map[string]string{
		"configured_named_session":  "true",
		"configured_named_identity": "not-a-configured-alias",
		"session_origin":            "manual",
	})
	assertNamedStamp(t, meta, "")
}

// TestCreateBeadOnly_DerivesConfiguredNamedSessionFromCityConfig mirrors the
// createStarted test for the deferred creation path.
func TestCreateBeadOnly_DerivesConfiguredNamedSessionFromCityConfig(t *testing.T) {
	meta := createNamedStampMeta(t, namedSessionCityConfigFixture(), true, "gastown.mayor",
		map[string]string{"session_origin": "ephemeral"})
	assertNamedStamp(t, meta, "gastown.mayor")
}

// TestCreate_BoundCityStampsOnlyCanonicalAlias pins SESSION-ID-015 in a
// V2-bound city (canonical identity "gastown.mayor"): the stamp is written
// only when the alias IS the canonical identity, and its identity value is
// the canonical one. The bare alias "mayor" is an ordinary alias, and any
// ExtraMeta claim sent with it is deleted. Both creation paths.
func TestCreate_BoundCityStampsOnlyCanonicalAlias(t *testing.T) {
	for _, beadOnly := range []bool{false, true} {
		path := "createStarted"
		if beadOnly {
			path = "createBeadOnly"
		}
		cases := []struct {
			name         string
			alias        string
			extra        map[string]string
			wantIdentity string
		}{
			{"canonical alias, empty ExtraMeta", "gastown.mayor", nil, "gastown.mayor"},
			{"canonical alias, false claim of bare identity", "gastown.mayor", map[string]string{
				"configured_named_session": "false", "configured_named_identity": "mayor",
			}, "gastown.mayor"},
			{"bare alias, empty ExtraMeta", "mayor", nil, ""},
			{"bare alias, qualified claim", "mayor", map[string]string{
				"configured_named_session": "true", "configured_named_identity": "gastown.mayor",
			}, ""},
			{"bare alias, bare claim", "mayor", map[string]string{
				"configured_named_session": "true", "configured_named_identity": "mayor",
			}, ""},
		}
		for _, tc := range cases {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				meta := createNamedStampMeta(t, namedSessionCityConfigFixture(), beadOnly, tc.alias, tc.extra)
				assertNamedStamp(t, meta, tc.wantIdentity)
			})
		}
	}
}

// TestCreate_UnboundCityStampsBareCanonicalAlias: where the configured
// identity is itself the bare name, that alias is canonical and is stamped,
// and a false claim of a different identity is corrected.
func TestCreate_UnboundCityStampsBareCanonicalAlias(t *testing.T) {
	for _, beadOnly := range []bool{false, true} {
		meta := createNamedStampMeta(t, unboundNamedSessionCityConfigFixture(), beadOnly, "mayor", map[string]string{
			"configured_named_session": "false", "configured_named_identity": "other",
		})
		assertNamedStamp(t, meta, "mayor")
	}
}

// TestCreate_ExtraMetaAliasOverrideGetsNoStamp pins SESSION-ID-015: when
// ExtraMeta replaces the persisted alias with one other than the reserved
// canonical alias, the row is not stamped as the configured named session.
// Both creation paths.
func TestCreate_ExtraMetaAliasOverrideGetsNoStamp(t *testing.T) {
	for _, beadOnly := range []bool{false, true} {
		meta := createNamedStampMeta(t, namedSessionCityConfigFixture(), beadOnly, "gastown.mayor", map[string]string{
			"alias": "other",
		})
		if got := meta["alias"]; got != "other" {
			t.Fatalf("beadOnly=%v: alias = %q, want other (ExtraMeta merge order unchanged)", beadOnly, got)
		}
		assertNamedStamp(t, meta, "")
	}
}

func TestCreateUsesBuiltinAncestorForGCProviderEnv(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "mayor", ExplicitName: "test-city--mayor", Template: "reviewer", Title: "Mayor", Command: "claude", WorkDir: "/tmp", Provider: "claude-max", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{
			"builtin_ancestor": "claude",
			"provider_kind":    "claude-max",
			"session_origin":   "named",
		}})
	if err != nil {
		t.Fatalf("CreateSessionAliasedNamedWithTransportAndMetadata: %v", err)
	}

	cfg := sp.LastStartConfig("test-city--mayor")
	if cfg == nil {
		t.Fatalf("Start call not recorded: %#v", sp.Calls)
	}
	if got := cfg.Env["GC_PROVIDER"]; got != "claude" {
		t.Fatalf("GC_PROVIDER = %q, want claude for %s", got, info.ID)
	}
}

func TestAttachUsesBuiltinAncestorForGCProviderEnv(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"session_name":     "test-city--worker",
			"state":            string(StateSuspended),
			"template":         "worker",
			"work_dir":         "/tmp",
			"provider":         "claude-max",
			"provider_kind":    "claude-max",
			"builtin_ancestor": "claude",
		},
	})
	if err != nil {
		t.Fatalf("creating session bead: %v", err)
	}

	if err := mgr.Attach(context.Background(), testActor(mgr, ActorOperator), b.ID, "claude --resume abc", runtime.Config{}); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	cfg := sp.LastStartConfig("test-city--worker")
	if cfg == nil {
		t.Fatalf("Start call not recorded: %#v", sp.Calls)
	}
	if got := cfg.Env["GC_PROVIDER"]; got != "claude" {
		t.Fatalf("GC_PROVIDER = %q, want claude", got)
	}
}

func TestCreateAliaslessMultiSessionUsesConcreteRuntimeIdentity(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "", ExplicitName: "ant-adhoc-123", Template: "demo/ant", Title: "Ant", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{
			"agent_name":     "demo/ant-adhoc-123",
			"session_origin": "manual",
		}})
	if err != nil {
		t.Fatalf("CreateSessionAliasedNamedWithTransportAndMetadata: %v", err)
	}

	var start *runtime.Call
	for i := range sp.Calls {
		if sp.Calls[i].Method == "Start" {
			start = &sp.Calls[i]
			break
		}
	}
	if start == nil {
		t.Fatalf("Start call not recorded: %#v", sp.Calls)
	}
	env := start.Config.Env
	for key, want := range map[string]string{
		"GC_SESSION_ID":     info.ID,
		"GC_SESSION_NAME":   "ant-adhoc-123",
		"GC_ALIAS":          "",
		"GC_TEMPLATE":       "demo/ant",
		"GC_SESSION_ORIGIN": "manual",
		"GC_AGENT":          "ant-adhoc-123",
		"BEADS_ACTOR":       "ant-adhoc-123",
	} {
		if got := env[key]; got != want {
			t.Fatalf("Env[%s] = %q, want %q (env=%v)", key, got, want, env)
		}
	}
}

func TestCloseSuspended(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	// Close suspended session.
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Status != "closed" {
		t.Errorf("bead Status = %q, want %q", b.Status, "closed")
	}
}

func TestClose_IgnoresWaitCancellationFailure(t *testing.T) {
	store := waitFailStore{MemStore: beads.NewMemStore()}
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close should succeed despite wait cancellation failure: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Status != "closed" {
		t.Fatalf("bead Status = %q, want closed", b.Status)
	}
}

func TestList(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Create two sessions with different templates.
	_, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "first", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create 1: %v", err)
	}
	info2, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "review", Title: "second", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create 2: %v", err)
	}

	// Suspend the second one.
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info2.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	// List all (default excludes closed).
	sessions, err := mgr.List("", "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("List returned %d sessions, want 2", len(sessions))
	}
	if sessions[0].ID != info2.ID {
		t.Fatalf("List order first ID = %q, want newest %q", sessions[0].ID, info2.ID)
	}

	// Filter by state.
	active, err := mgr.List("active", "")
	if err != nil {
		t.Fatalf("List active: %v", err)
	}
	if len(active) != 1 {
		t.Errorf("List active returned %d, want 1", len(active))
	}

	suspended, err := mgr.List("suspended", "")
	if err != nil {
		t.Fatalf("List suspended: %v", err)
	}
	if len(suspended) != 1 {
		t.Errorf("List suspended returned %d, want 1", len(suspended))
	}

	// Filter by template.
	helpers, err := mgr.List("", "helper")
	if err != nil {
		t.Fatalf("List template: %v", err)
	}
	if len(helpers) != 1 {
		t.Errorf("List template=helper returned %d, want 1", len(helpers))
	}
}

func TestListNormalizesLegacyDrainedToAsleep(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	bead, err := store.Create(beads.Bead{
		Title:  "legacy drained",
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"template":     "helper",
			"state":        "drained",
			"session_name": "legacy-drained",
		},
	})
	if err != nil {
		t.Fatalf("Create legacy drained session: %v", err)
	}

	got, err := mgr.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != State("asleep") {
		t.Fatalf("Get state = %q, want asleep", got.State)
	}

	sessions, err := mgr.List("asleep", "")
	if err != nil {
		t.Fatalf("List asleep: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("List asleep returned %d sessions, want 1", len(sessions))
	}
	if sessions[0].ID != bead.ID {
		t.Fatalf("List asleep returned %q, want %q", sessions[0].ID, bead.ID)
	}
}

func TestGetNormalizesAwakeToActive(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	bead, err := store.Create(beads.Bead{
		Title:  "awake session",
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"template":     "helper",
			"state":        "awake",
			"session_name": "live-awake",
		},
	})
	if err != nil {
		t.Fatalf("Create awake session: %v", err)
	}
	if err := sp.Start(context.Background(), "live-awake", runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	got, err := mgr.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateActive {
		t.Fatalf("Get state = %q, want %q", got.State, StateActive)
	}
}

func TestGetDowngradesStaleActiveStateToAsleep(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	bead, err := store.Create(beads.Bead{
		Title:  "stale awake session",
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"template":     "helper",
			"state":        "awake",
			"session_name": "stale-awake",
		},
	})
	if err != nil {
		t.Fatalf("Create stale awake session: %v", err)
	}

	got, err := mgr.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateAsleep {
		t.Fatalf("Get state = %q, want %q", got.State, StateAsleep)
	}
}

func TestPeek(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Set canned peek output on the session name.
	sp.SetPeekOutput(info.SessionName, "hello world")

	out, err := mgr.Peek(info.ID, 50)
	if err != nil {
		t.Fatalf("Peek: %v", err)
	}
	if out != "hello world" {
		t.Errorf("Peek output = %q, want %q", out, "hello world")
	}
}

func TestPeekSuspended(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	_, err = mgr.Peek(info.ID, 50)
	if err == nil {
		t.Error("Peek on suspended session should error")
	}
}

func TestAttachClosedErrors(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	err = mgr.Attach(context.Background(), testActor(mgr, ActorOperator), info.ID, "claude --resume", runtime.Config{})
	if err == nil {
		t.Error("Attach to closed session should error")
	}
}

func TestSessionNameFor(t *testing.T) {
	tests := []struct {
		beadID string
		want   string
	}{
		{"gc-1", "s-gc-1"},
		{"gc-42", "s-gc-42"},
	}
	for _, tt := range tests {
		got := sessionNameFor(tt.beadID)
		if got != tt.want {
			t.Errorf("sessionNameFor(%q) = %q, want %q", tt.beadID, got, tt.want)
		}
	}
}

func TestListExcludesClosedFromActiveFilter(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Filtering by "active" should NOT return the closed session.
	active, err := mgr.List("active", "")
	if err != nil {
		t.Fatalf("List active: %v", err)
	}
	if len(active) != 0 {
		t.Errorf("List active returned %d, want 0 (closed session leaked)", len(active))
	}
}

func TestAttachActiveReattach(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Attach to an active session — should reattach without restarting.
	err = mgr.Attach(context.Background(), testActor(mgr, ActorOperator), info.ID, "claude --resume", runtime.Config{})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}

	// Verify state is still active.
	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateActive {
		t.Errorf("State = %q, want %q", got.State, StateActive)
	}
}

func TestSuspendCrashedSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Simulate crash by stopping the runtime behind the manager's back.
	_ = sp.Stop(info.SessionName)

	// Suspend should succeed even though runtime is dead.
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend crashed session: %v", err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateSuspended {
		t.Errorf("State = %q, want %q", got.State, StateSuspended)
	}
}

func TestSuspendCleansDeadRuntimeArtifact(t *testing.T) {
	store := beads.NewMemStore()
	sp := &nonRunningStopRecorder{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	if sp.stopCalls != 1 {
		t.Fatalf("Stop calls = %d, want 1 to clean dead runtime artifact", sp.stopCalls)
	}
}

func TestSuspendKeepsNonRunningCleanupBestEffort(t *testing.T) {
	store := beads.NewMemStore()
	sp := &nonRunningStopRecorder{Fake: runtime.NewFake(), stopErr: errors.New("cleanup unavailable")}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if sp.stopCalls != 1 {
		t.Fatalf("Stop calls = %d, want 1", sp.stopCalls)
	}
	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateSuspended {
		t.Fatalf("State = %q, want %q", got.State, StateSuspended)
	}
}

// TestSuspend_DownedServerSucceeds pins suspend as a cleanup path: tmux
// Provider.Stop reports a missing server as ErrNoServer, and a long-lived
// process's state cache can still report the session running for its stale
// TTL. Without runtime.StopForCleanup, `gc suspend` and the `gc stop` sweep
// fail against a dead server with nothing left to stop. A real stop failure,
// alone or joined beside a missing-server answer, still fails the suspend. The
// fake has no runtime.ServerDeathConfirmer, so the missing server is taken as
// dead; TestSuspend_RealTmuxDeletedSocketFailsAndDeadServerSucceeds pins the
// confirmation against real tmux.
func TestSuspend_DownedServerSucceeds(t *testing.T) {
	stopFailed := errors.New("terminate: permission denied")
	for _, tc := range []struct {
		name    string
		stopErr error
		wantErr error
	}{
		{name: "downed server", stopErr: fmt.Errorf("killing session sky: %w", tmux.ErrNoServer)},
		{name: "stop failure", stopErr: stopFailed, wantErr: stopFailed},
		{name: "stop failure beside downed server", stopErr: errors.Join(stopFailed, tmux.ErrNoServer), wantErr: stopFailed},
	} {
		for _, entry := range []struct {
			name    string
			suspend func(*Manager, string) error
		}{
			{name: "Suspend", suspend: operatorSuspend},
			{name: "SuspendForShutdown", suspend: sweepSuspend},
		} {
			t.Run(tc.name+"/"+entry.name, func(t *testing.T) {
				store := beads.NewMemStore()
				sp := runtime.NewFake()
				mgr := newTestManager(t, store, sp)
				info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "test", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
				if err != nil {
					t.Fatalf("Create: %v", err)
				}
				// The fake keeps reporting the session running, as a stale cache does.
				sp.StopErrors[info.SessionName] = tc.stopErr

				err = entry.suspend(mgr, info.ID)
				if !providerSawStop(sp, info.SessionName) {
					t.Fatal("suspend did not ask the provider to stop the session")
				}
				got, getErr := mgr.Get(info.ID)
				if getErr != nil {
					t.Fatalf("Get: %v", getErr)
				}
				if tc.wantErr == nil {
					if err != nil {
						t.Fatalf("%s against a downed server: %v", entry.name, err)
					}
					if got.State != StateSuspended {
						t.Fatalf("State = %q, want %q", got.State, StateSuspended)
					}
					return
				}
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("%s with a real stop failure = %v, want %v", entry.name, err, tc.wantErr)
				}
				if got.State == StateSuspended {
					t.Fatal("suspend recorded the session suspended over a live runtime")
				}
			})
		}
	}
}

func TestCreateStoresCommand(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude --dangerously-skip-permissions", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Verify the command is stored in the bead metadata.
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Metadata["command"] != "claude --dangerously-skip-permissions" {
		t.Errorf("stored command = %q, want %q", b.Metadata["command"], "claude --dangerously-skip-permissions")
	}

	// Verify it's accessible via Info.
	if info.Command != "claude --dangerously-skip-permissions" {
		t.Errorf("Info.Command = %q, want %q", info.Command, "claude --dangerously-skip-permissions")
	}
}

func TestCreateWithSessionID(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	resume := ProviderResume{
		ResumeFlag:    "--resume",
		ResumeStyle:   "flag",
		SessionIDFlag: "--session-id",
	}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude --dangerously-skip-permissions", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Session key should be generated.
	if info.SessionKey == "" {
		t.Fatal("SessionKey is empty")
	}
	// Should look like a UUID.
	if len(info.SessionKey) != 36 {
		t.Errorf("SessionKey length = %d, want 36 (UUID)", len(info.SessionKey))
	}

	// Resume metadata should be stored.
	if info.ResumeFlag != "--resume" {
		t.Errorf("ResumeFlag = %q, want %q", info.ResumeFlag, "--resume")
	}
	if info.ResumeStyle != "flag" {
		t.Errorf("ResumeStyle = %q, want %q", info.ResumeStyle, "flag")
	}

	// The start command should include --session-id <uuid>.
	started := sp.LastStartConfig(info.SessionName)
	if started == nil {
		t.Fatal("session was not started")
	}
	if !strings.Contains(started.Command, "--session-id "+info.SessionKey) {
		t.Errorf("start command = %q, should contain --session-id %s", started.Command, info.SessionKey)
	}
}

func TestBuildResumeCommand(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{
			name: "provider with resume flag",
			info: Info{
				Command:     "claude --dangerously-skip-permissions",
				Provider:    "claude",
				SessionKey:  "abc-123",
				ResumeFlag:  "--resume",
				ResumeStyle: "flag",
			},
			want: "claude --dangerously-skip-permissions --resume abc-123",
		},
		{
			name: "provider with subcommand style",
			info: Info{
				Command:     "codex",
				Provider:    "codex",
				SessionKey:  "abc-123",
				ResumeFlag:  "resume",
				ResumeStyle: "subcommand",
			},
			want: "codex resume abc-123",
		},
		{
			name: "no resume flag falls back to command",
			info: Info{
				Command:    "claude --dangerously-skip-permissions",
				Provider:   "claude",
				SessionKey: "abc-123",
			},
			want: "claude --dangerously-skip-permissions",
		},
		{
			name: "no session key falls back to command",
			info: Info{
				Command:    "claude --dangerously-skip-permissions",
				Provider:   "claude",
				ResumeFlag: "--resume",
			},
			want: "claude --dangerously-skip-permissions",
		},
		{
			name: "no command falls back to provider",
			info: Info{
				Provider:   "claude",
				SessionKey: "abc-123",
				ResumeFlag: "--resume",
			},
			want: "claude --resume abc-123",
		},
		{
			name: "subcommand with flags in command",
			info: Info{
				Command:     "codex --model o3",
				Provider:    "codex",
				SessionKey:  "abc-123",
				ResumeFlag:  "resume",
				ResumeStyle: "subcommand",
			},
			want: "codex resume abc-123 --model o3",
		},
		{
			name: "explicit resume_command takes precedence",
			info: Info{
				Command:       "claude --dangerously-skip-permissions",
				Provider:      "claude",
				SessionKey:    "abc-123",
				ResumeFlag:    "--resume",
				ResumeCommand: "claude --resume {{.SessionKey}} --dangerously-skip-permissions",
			},
			want: "claude --resume abc-123 --dangerously-skip-permissions",
		},
		{
			name: "resume_command without session key falls back",
			info: Info{
				Command:       "claude --dangerously-skip-permissions",
				Provider:      "claude",
				ResumeFlag:    "--resume",
				ResumeCommand: "claude --resume {{.SessionKey}} --dangerously-skip-permissions",
			},
			want: "claude --dangerously-skip-permissions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildResumeCommand(tt.info)
			if got != tt.want {
				t.Errorf("BuildResumeCommand() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestBuildResumeCommandWarnsOnMissingSessionKey pins the observability half of
// the silent-fresh-restart fix: a resume-capable provider with no session key
// still falls back to the plain command (behavior unchanged), but that fallback
// must now say so. A provider with no resume flag at all is not a degraded
// resume and must stay silent.
func TestBuildResumeCommandWarnsOnMissingSessionKey(t *testing.T) {
	tests := []struct {
		name     string
		info     Info
		wantWarn bool
	}{
		{
			name: "resume capable but no key warns",
			info: Info{
				ID:         "gc-7",
				Command:    "claude --dangerously-skip-permissions",
				Provider:   "claude",
				ResumeFlag: "--resume",
			},
			wantWarn: true,
		},
		{
			name: "no resume flag stays silent",
			info: Info{
				ID:       "gc-8",
				Command:  "amp",
				Provider: "amp",
			},
			wantWarn: false,
		},
		{
			name: "resume flag with key stays silent",
			info: Info{
				ID:         "gc-9",
				Command:    "claude --dangerously-skip-permissions",
				Provider:   "claude",
				ResumeFlag: "--resume",
				SessionKey: "5f0d9c1e-6a2b-4c3d-8e4f-1a2b3c4d5e6f",
			},
			wantWarn: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf strings.Builder
			prevOut := log.Writer()
			prevFlags := log.Flags()
			log.SetOutput(&buf)
			log.SetFlags(0)
			t.Cleanup(func() {
				log.SetOutput(prevOut)
				log.SetFlags(prevFlags)
			})

			BuildResumeCommand(tt.info)

			logged := buf.String()
			gotWarn := strings.Contains(logged, "resume requested but no session key")
			if gotWarn != tt.wantWarn {
				t.Fatalf("warning logged = %v, want %v (log: %q)", gotWarn, tt.wantWarn, logged)
			}
			if tt.wantWarn {
				for _, want := range []string{tt.info.ID, tt.info.Provider, tt.info.ResumeFlag} {
					if !strings.Contains(logged, want) {
						t.Errorf("warning %q missing context %q", logged, want)
					}
				}
			}
		})
	}
}

func TestStripResumeFlagArgRoundTripsBuildResumeCommand(t *testing.T) {
	tests := []struct {
		name string
		info Info
	}{
		{
			name: "generated flag style",
			info: Info{
				Command:     "claude --dangerously-skip-permissions",
				Provider:    "claude",
				SessionKey:  "abc-123",
				ResumeFlag:  "--resume",
				ResumeStyle: "flag",
			},
		},
		{
			name: "generated subcommand style",
			info: Info{
				Command:     "codex --model o3",
				Provider:    "codex",
				SessionKey:  "abc-123",
				ResumeFlag:  "resume",
				ResumeStyle: "subcommand",
			},
		},
		{
			name: "single token subcommand style",
			info: Info{
				Command:     "codex",
				Provider:    "codex",
				SessionKey:  "abc-123",
				ResumeFlag:  "resume",
				ResumeStyle: "subcommand",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resume := BuildResumeCommand(tt.info)
			got := stripResumeFlagArg(resume, tt.info.ResumeFlag, tt.info.ResumeStyle)
			if got != tt.info.Command {
				t.Fatalf("stripResumeFlagArg(BuildResumeCommand()) = %q, want %q", got, tt.info.Command)
			}
		})
	}
}

func TestCreateWithResumeFlagNoSessionIDFlag(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Provider supports resume but NOT Generate & Pass (no SessionIDFlag).
	resume := ProviderResume{
		ResumeFlag:  "resume",
		ResumeStyle: "subcommand",
		// SessionIDFlag deliberately empty.
	}

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "codex --model o3", WorkDir: "/tmp", Provider: "codex", Env: nil, Resume: resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// No session key should be generated since SessionIDFlag is empty.
	if info.SessionKey != "" {
		t.Errorf("SessionKey = %q, want empty (no SessionIDFlag)", info.SessionKey)
	}

	// The start command should be the original command (no --session-id injection).
	started := sp.LastStartConfig(info.SessionName)
	if started == nil {
		t.Fatal("session was not started")
	}
	if started.Command != "codex --model o3" {
		t.Errorf("start command = %q, want %q", started.Command, "codex --model o3")
	}

	// BuildResumeCommand should fall back to stored command (no key to resume with).
	resumeCmd := BuildResumeCommand(info)
	if resumeCmd != "codex --model o3" {
		t.Errorf("BuildResumeCommand() = %q, want %q (fallback to stored command)", resumeCmd, "codex --model o3")
	}
}

func TestCreateFailsCleanup(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFailFake() // all operations fail
	mgr := newTestManager(t, store, sp)

	_, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err == nil {
		t.Fatal("Create should fail when provider fails")
	}

	// The bead should be closed (cleaned up).
	all, _ := store.ListOpen()
	for _, b := range all {
		if b.Type == BeadType && b.Status == "open" {
			t.Errorf("orphan session bead %s left open after failed create", b.ID)
		}
	}
}

func TestRename(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "old title", Command: "echo test", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	if err := mgr.Rename(info.ID, "new title"); err != nil {
		t.Fatalf("Rename: %v", err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "new title" {
		t.Errorf("Title = %q, want %q", got.Title, "new title")
	}
}

// TestUpdatePresentationRefusesBlankTitle guards the bead store's non-empty
// title rule at the boundary that takes the title from user input. Without it a
// blank rename either reaches the store and comes back as a storage validation
// error (bd: "title is required", surfaced as a 500 by the API) or, on stores
// that do not validate, silently blanks the session title.
func TestUpdatePresentationRefusesBlankTitle(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "old-alias", ExplicitName: "", Template: "helper", Title: "old title", Command: "echo test", WorkDir: "/tmp", Provider: "test", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	for _, blank := range []string{"", "   ", "\t\n"} {
		err := mgr.Rename(info.ID, blank)
		if !errors.Is(err, ErrInvalidSessionTitle) {
			t.Fatalf("Rename(%q) error = %v, want ErrInvalidSessionTitle", blank, err)
		}
		// A blank title must also refuse a combined presentation update, so the
		// alias half is not applied without the title half.
		nextAlias := "new-alias"
		err = mgr.UpdatePresentation(info.ID, &blank, &nextAlias)
		if !errors.Is(err, ErrInvalidSessionTitle) {
			t.Fatalf("UpdatePresentation(title=%q, alias) error = %v, want ErrInvalidSessionTitle", blank, err)
		}
	}

	bead, err := store.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bead.Title != "old title" {
		t.Fatalf("Title = %q, want the original title untouched", bead.Title)
	}
	if bead.Metadata["alias"] != "old-alias" {
		t.Fatalf("alias = %q, want the original alias untouched", bead.Metadata["alias"])
	}
}

func TestUpdatePresentationSyncsRuntimeAlias(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(
		context.Background(), CreateOptions{Alias: "old-alias", ExplicitName: "", Template: "helper", Title: "old title", Command: "echo test", WorkDir: "/tmp", Provider: "test", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	nextAlias := "new-alias"
	if err := mgr.UpdatePresentation(info.ID, nil, &nextAlias); err != nil {
		t.Fatalf("UpdatePresentation(alias): %v", err)
	}

	for _, key := range []string{"GC_ALIAS", "GC_AGENT", "BEADS_ACTOR"} {
		got, err := sp.GetMeta(info.SessionName, key)
		if err != nil {
			t.Fatalf("GetMeta(%s): %v", key, err)
		}
		if got != nextAlias {
			t.Fatalf("%s = %q, want %q", key, got, nextAlias)
		}
	}

	bead, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if bead.Metadata["alias"] != nextAlias {
		t.Fatalf("alias metadata = %q, want %q", bead.Metadata["alias"], nextAlias)
	}
	if bead.Metadata["alias_history"] != "old-alias" {
		t.Fatalf("alias_history = %q, want old-alias", bead.Metadata["alias_history"])
	}
}

func TestRenameNonSessionBead(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Create a plain bead (not a session).
	b, err := store.Create(beads.Bead{Title: "not a session", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}

	err = mgr.Rename(b.ID, "new title")
	if err == nil {
		t.Error("Rename on non-session bead should error")
	}
}

func TestLoadSessionBead_RepairsEmptyType(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Create a bead then corrupt its type to empty (simulates crash/migration).
	b, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"session_name": "mayor",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	emptyType := ""
	if err := store.Update(b.ID, beads.UpdateOpts{Type: &emptyType}); err != nil {
		t.Fatal(err)
	}

	// loadSessionBead should repair the type instead of returning ErrNotSession.
	got, _, err := mgr.loadSessionBead(b.ID, false)
	if err != nil {
		t.Fatalf("loadSessionBead should repair empty type, got error: %v", err)
	}
	if got.Type != BeadType {
		t.Errorf("type after repair = %q, want %q", got.Type, BeadType)
	}

	// Verify the store was updated.
	stored, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Type != BeadType {
		t.Errorf("stored type after repair = %q, want %q", stored.Type, BeadType)
	}
}

func TestLoadSessionBead_RepairsEmptyTypeByLabel(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Create a bead with gc:session label but NO session_name metadata,
	// then corrupt its type to empty. The label alone should be enough
	// to trigger repair.
	b, err := store.Create(beads.Bead{
		Title:  "worker-1",
		Type:   BeadType,
		Labels: []string{LabelSession},
		Metadata: map[string]string{
			"state": "active",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	emptyType := ""
	if err := store.Update(b.ID, beads.UpdateOpts{Type: &emptyType}); err != nil {
		t.Fatal(err)
	}

	got, _, err := mgr.loadSessionBead(b.ID, false)
	if err != nil {
		t.Fatalf("loadSessionBead should repair empty type via label, got error: %v", err)
	}
	if got.Type != BeadType {
		t.Errorf("type after repair = %q, want %q", got.Type, BeadType)
	}

	stored, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Type != BeadType {
		t.Errorf("stored type after repair = %q, want %q", stored.Type, BeadType)
	}
}

func TestRenameNotFound(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	if err := mgr.Rename("nonexistent", "title"); err == nil {
		t.Error("Rename should fail for nonexistent session")
	}
}

func TestPrune(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Create and suspend two sessions.
	s1, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "S1", Command: "echo s1", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "S2", Command: "echo s2", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), s1.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), s2.ID, false); err != nil {
		t.Fatal(err)
	}
	wait1 := createTestWait(t, store, s1.ID)
	wait2 := createTestWait(t, store, s2.ID)

	// Prune with cutoff in the future — should prune both.
	pruned, err := mgr.Prune(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if pruned != 2 {
		t.Errorf("pruned = %d, want 2", pruned)
	}

	// Both should be closed.
	sessions, err := mgr.List("all", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.ID == s1.ID || s.ID == s2.ID {
			if s.State != "" { // closed beads have empty state
				t.Errorf("session %s state = %q after prune, want empty (closed)", s.ID, s.State)
			}
		}
	}
	wait1, err = store.Get(wait1.ID)
	if err != nil {
		t.Fatalf("store.Get(wait1): %v", err)
	}
	if wait1.Metadata["state"] != waitStateCanceled {
		t.Fatalf("wait1 state = %q, want %q", wait1.Metadata["state"], waitStateCanceled)
	}
	wait2, err = store.Get(wait2.ID)
	if err != nil {
		t.Fatalf("store.Get(wait2): %v", err)
	}
	if wait2.Metadata["state"] != waitStateCanceled {
		t.Fatalf("wait2 state = %q, want %q", wait2.Metadata["state"], waitStateCanceled)
	}
}

func TestPruneDetailedReportsWaitNudges(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "S1", Command: "echo s1", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatal(err)
	}
	wait := createTestWait(t, store, info.ID)
	if err := store.SetMetadata(wait.ID, "nudge_id", "wait-1"); err != nil {
		t.Fatal(err)
	}

	result, err := mgr.PruneDetailed(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 {
		t.Fatalf("result.Count = %d, want 1", result.Count)
	}
	if len(result.SessionIDs) != 1 || result.SessionIDs[0] != info.ID {
		t.Fatalf("result.SessionIDs = %#v, want [%q]", result.SessionIDs, info.ID)
	}
	if len(result.WaitNudgeIDs) != 1 || result.WaitNudgeIDs[0] != "wait-1" {
		t.Fatalf("result.WaitNudgeIDs = %#v, want [wait-1]", result.WaitNudgeIDs)
	}
}

type falseNegativeRuntimeProvider struct {
	*runtime.Fake
	falseNames map[string]bool
}

type observationErrorRuntimeProvider struct {
	*runtime.Fake
	livenessErr error
	activityErr error
}

func (p *observationErrorRuntimeProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	if p.livenessErr != nil {
		return runtime.Liveness{}, p.livenessErr
	}
	return runtime.Liveness{Running: true, Alive: true}, nil
}

func (p *observationErrorRuntimeProvider) GetLastActivity(string) (time.Time, error) {
	return time.Time{}, p.activityErr
}

func TestObserveRuntimeForInfoPreservesObservationUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name        string
		livenessErr error
		activityErr error
		wantError   bool
	}{
		{name: "liveness unavailable", livenessErr: fmt.Errorf("liveness transport: %w", runtime.ErrRuntimeUnavailable), wantError: true},
		{name: "activity unavailable", activityErr: fmt.Errorf("activity transport: %w", runtime.ErrRuntimeUnavailable), wantError: true},
		{name: "ordinary activity error stays best effort", activityErr: errors.New("malformed activity"), wantError: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := newTestManager(t, beads.NewMemStore(), &observationErrorRuntimeProvider{
				Fake:        runtime.NewFake(),
				livenessErr: tc.livenessErr,
				activityErr: tc.activityErr,
			})
			obs, err := mgr.ObserveRuntimeForInfo(Info{SessionName: "runtime-worker"}, nil)
			if tc.wantError {
				if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
					t.Fatalf("ObserveRuntimeForInfo error = %v, want runtime unavailable", err)
				}
				if obs != (RuntimeObservation{}) {
					t.Fatalf("ObserveRuntimeForInfo observation = %#v, want zero with unknown result", obs)
				}
				return
			}
			if err != nil {
				t.Fatalf("ObserveRuntimeForInfo: %v", err)
			}
			if !obs.Running || !obs.Alive || !obs.LastActive.IsZero() {
				t.Fatalf("ObserveRuntimeForInfo observation = %#v, want live with unknown activity", obs)
			}
		})
	}
}

func (p *falseNegativeRuntimeProvider) IsRunning(name string) bool {
	if p.falseNames[name] {
		return false
	}
	return p.Fake.IsRunning(name)
}

func TestObserveRuntime_TreatsLiveProcessAsRunningWhenSessionProbeFalseNegatives(t *testing.T) {
	base := runtime.NewFake()
	mgr := newTestManager(t, beads.NewMemStore(), &falseNegativeRuntimeProvider{
		Fake:       base,
		falseNames: map[string]bool{"runtime-worker": true},
	})

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "runtime-worker", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	obs, err := mgr.ObserveRuntimeForInfo(info, []string{"claude"})
	if err != nil {
		t.Fatalf("ObserveRuntimeForInfo: %v", err)
	}
	if !obs.Running || !obs.Alive {
		t.Fatalf("ObserveRuntimeForInfo() = %#v, want running+alive true despite IsRunning false-negative", obs)
	}
}

func TestObserveRuntime_WithoutProcessNamesTreatsRunningSessionAsAlive(t *testing.T) {
	sp := runtime.NewFake()
	mgr := newTestManager(t, beads.NewMemStore(), sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "runtime-worker", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	obs, err := mgr.ObserveRuntimeForInfo(info, nil)
	if err != nil {
		t.Fatalf("ObserveRuntimeForInfo: %v", err)
	}
	if !obs.Running || !obs.Alive {
		t.Fatalf("ObserveRuntimeForInfo() = %#v, want running+alive true when no process names are configured", obs)
	}
}

func TestPruneDetailedContinuesAfterWaitLookupLimit(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "S1", Command: "echo s1", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < SessionWaitLookupLimit+1; i++ {
		if _, err := store.Create(beads.Bead{
			Title:  fmt.Sprintf("wait-%d", i),
			Type:   WaitBeadType,
			Labels: []string{WaitBeadLabel, "session:" + info.ID},
			Metadata: map[string]string{
				"session_id": info.ID,
				"state":      "pending",
				"nudge_id":   fmt.Sprintf("wait-nudge-%d", i),
			},
		}); err != nil {
			t.Fatalf("create wait %d: %v", i, err)
		}
	}

	result, err := mgr.PruneDetailed(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("PruneDetailed: %v", err)
	}
	if result.Count != 1 {
		t.Fatalf("result.Count = %d, want 1", result.Count)
	}
	if len(result.SessionIDs) != 1 || result.SessionIDs[0] != info.ID {
		t.Fatalf("result.SessionIDs = %#v, want [%q]", result.SessionIDs, info.ID)
	}
	if len(result.WaitNudgeIDs) != SessionWaitLookupLimit+1 {
		t.Fatalf("result.WaitNudgeIDs count = %d, want full capped count %d", len(result.WaitNudgeIDs), SessionWaitLookupLimit+1)
	}
	seen := map[string]bool{}
	for _, id := range result.WaitNudgeIDs {
		seen[id] = true
	}
	for _, id := range []string{"wait-nudge-0", fmt.Sprintf("wait-nudge-%d", SessionWaitLookupLimit)} {
		if !seen[id] {
			t.Fatalf("result.WaitNudgeIDs missing %q from first or later capped page", id)
		}
	}
	sessionBead, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if sessionBead.Status != "closed" {
		t.Fatalf("session status = %q, want closed", sessionBead.Status)
	}
	waits, err := store.List(beads.ListQuery{Label: "session:" + info.ID, IncludeClosed: true})
	if err != nil {
		t.Fatalf("list waits: %v", err)
	}
	for _, wait := range waits {
		if !IsWaitBead(wait) {
			continue
		}
		if wait.Status != "closed" || wait.Metadata["state"] != waitStateCanceled {
			t.Fatalf("wait %s status/state = %q/%q, want closed/canceled", wait.ID, wait.Status, wait.Metadata["state"])
		}
	}
}

func TestPruneUsesSuspendedAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Create two sessions and suspend them.
	old, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Old", Command: "echo old", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	recent, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Recent", Command: "echo recent", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), old.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), recent.ID, false); err != nil {
		t.Fatal(err)
	}

	// Backdate the "old" session's suspended_at to 10 days ago.
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(old.ID, "suspended_at", tenDaysAgo); err != nil {
		t.Fatal(err)
	}

	// Cutoff at 7 days ago should prune only the old one.
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	pruned, err := mgr.Prune(cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if pruned != 1 {
		t.Errorf("pruned = %d, want 1", pruned)
	}

	// Old should be closed, recent should still be suspended.
	gotOld, err := mgr.Get(old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOld.State != "" {
		t.Errorf("old session state = %q, want empty (closed)", gotOld.State)
	}

	gotRecent, err := mgr.Get(recent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotRecent.State != StateSuspended {
		t.Errorf("recent session state = %q, want %q", gotRecent.State, StateSuspended)
	}
}

func TestSuspendSetsSuspendedAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	before := time.Now().Add(-time.Second)
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatal(err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := b.Metadata["suspended_at"]
	if raw == "" {
		t.Fatal("suspended_at metadata not set")
	}
	ts, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatalf("suspended_at not valid RFC3339: %v", err)
	}
	if ts.Before(before) {
		t.Errorf("suspended_at = %v, expected after %v", ts, before)
	}
}

func TestPruneSkipsActive(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	s1, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Active", Command: "echo a", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	// Active session should not be pruned.
	pruned, err := mgr.Prune(time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if pruned != 0 {
		t.Errorf("pruned = %d, want 0 (active session should be skipped)", pruned)
	}

	got, err := mgr.Get(s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateActive {
		t.Errorf("active session state = %q, want %q", got.State, StateActive)
	}
}

func TestPruneDetailedSkipsAsleepByDefault(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Drained", Command: "echo d", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a drained-to-asleep session.
	if err := store.SetMetadata(info.ID, "state", string(StateAsleep)); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(info.ID, "sleep_reason", "drained"); err != nil {
		t.Fatal(err)
	}
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(info.ID, "slept_at", tenDaysAgo); err != nil {
		t.Fatal(err)
	}

	// Default prune (no states passed) targets only suspended — asleep stays put.
	result, err := mgr.PruneDetailed(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 0 {
		t.Errorf("default prune count = %d, want 0 (asleep should be skipped by default)", result.Count)
	}
	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateAsleep {
		t.Errorf("session state = %q, want %q (asleep should be untouched)", got.State, StateAsleep)
	}
}

func TestPruneDetailedAsleepOptIn(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Drained-to-asleep session, 10 days old per slept_at.
	drained, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Drained", Command: "echo d", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(drained.ID, "state", string(StateAsleep)); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(drained.ID, "sleep_reason", "drained"); err != nil {
		t.Fatal(err)
	}
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(drained.ID, "slept_at", tenDaysAgo); err != nil {
		t.Fatal(err)
	}

	// Suspended session, 10 days old per suspended_at.
	suspended, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Suspended", Command: "echo s", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), suspended.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(suspended.ID, "suspended_at", tenDaysAgo); err != nil {
		t.Fatal(err)
	}

	// Active session (no terminal state) — must always be skipped.
	active, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Active", Command: "echo a", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	result, err := mgr.PruneDetailed(cutoff, StateAsleep, StateSuspended)
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 2 {
		t.Errorf("prune count = %d, want 2 (drained + suspended)", result.Count)
	}
	seen := map[string]bool{}
	for _, id := range result.SessionIDs {
		seen[id] = true
	}
	if !seen[drained.ID] {
		t.Errorf("drained session %q not pruned; SessionIDs = %v", drained.ID, result.SessionIDs)
	}
	if !seen[suspended.ID] {
		t.Errorf("suspended session %q not pruned; SessionIDs = %v", suspended.ID, result.SessionIDs)
	}

	gotActive, err := mgr.Get(active.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotActive.State != StateActive {
		t.Errorf("active session state = %q, want %q (must never be pruned)", gotActive.State, StateActive)
	}
}

func TestPruneDetailedAsleepUsesSleptAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	// Asleep session whose slept_at is recent — must NOT be pruned even though CreatedAt is older.
	recent, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Recent", Command: "echo r", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(recent.ID, "state", string(StateAsleep)); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(recent.ID, "slept_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}

	// Asleep session whose slept_at is 10d old — must be pruned.
	old, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Old", Command: "echo o", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(old.ID, "state", string(StateAsleep)); err != nil {
		t.Fatal(err)
	}
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(old.ID, "slept_at", tenDaysAgo); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	result, err := mgr.PruneDetailed(cutoff, StateAsleep)
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 {
		t.Errorf("prune count = %d, want 1", result.Count)
	}
	if len(result.SessionIDs) != 1 || result.SessionIDs[0] != old.ID {
		t.Errorf("pruned %v, want [%s]", result.SessionIDs, old.ID)
	}
}

func TestPruneDetailedSkipsAsleepWithoutValidSleptAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	missing, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Missing SleptAt", Command: "echo m", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(missing.ID, "state", string(StateAsleep)); err != nil {
		t.Fatal(err)
	}

	malformed, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Malformed SleptAt", Command: "echo b", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(malformed.ID, "state", string(StateAsleep)); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(malformed.ID, "slept_at", "not-a-time"); err != nil {
		t.Fatal(err)
	}

	result, err := mgr.PruneDetailed(time.Now().Add(time.Hour), StateAsleep)
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 0 {
		t.Fatalf("prune count = %d, want 0; pruned=%v", result.Count, result.SessionIDs)
	}
}

func TestPruneDetailedAsleepDrainedMissingSleptAtUsesUpdatedAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	drained, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Drained Missing SleptAt", Command: "echo d", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadataBatch(drained.ID, map[string]string{
		"state":        string(StateAsleep),
		"sleep_reason": "drained",
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := store.Get(drained.ID)
	if err != nil {
		t.Fatal(err)
	}

	beforeUpdatedAt, err := mgr.PruneDetailed(updated.UpdatedAt, StateAsleep)
	if err != nil {
		t.Fatal(err)
	}
	if beforeUpdatedAt.Count != 0 {
		t.Fatalf("prune count at UpdatedAt cutoff = %d, want 0; pruned=%v", beforeUpdatedAt.Count, beforeUpdatedAt.SessionIDs)
	}

	afterUpdatedAt, err := mgr.PruneDetailed(updated.UpdatedAt.Add(time.Nanosecond), StateAsleep)
	if err != nil {
		t.Fatal(err)
	}
	if afterUpdatedAt.Count != 1 {
		t.Fatalf("prune count after UpdatedAt cutoff = %d, want 1; pruned=%v", afterUpdatedAt.Count, afterUpdatedAt.SessionIDs)
	}
	if len(afterUpdatedAt.SessionIDs) != 1 || afterUpdatedAt.SessionIDs[0] != drained.ID {
		t.Fatalf("pruned %v, want [%s]", afterUpdatedAt.SessionIDs, drained.ID)
	}
}

func TestPruneDetailedDrainedOptInIncludesAsleepDrainedMissingSleptAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	drained, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Legacy Drained Asleep", Command: "echo d", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadataBatch(drained.ID, map[string]string{
		"state":        string(StateAsleep),
		"sleep_reason": "drained",
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := store.Get(drained.ID)
	if err != nil {
		t.Fatal(err)
	}

	result, err := mgr.PruneDetailed(updated.UpdatedAt.Add(time.Nanosecond), StateDrained)
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 {
		t.Fatalf("prune count = %d, want 1; pruned=%v", result.Count, result.SessionIDs)
	}
	if len(result.SessionIDs) != 1 || result.SessionIDs[0] != drained.ID {
		t.Fatalf("pruned %v, want [%s]", result.SessionIDs, drained.ID)
	}
}

func TestPruneDetailedDrainedOptInUsesDrainAt(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	old, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Old Drained", Command: "echo o", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(old.ID, "state", string(StateDrained)); err != nil {
		t.Fatal(err)
	}
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := store.SetMetadata(old.ID, "drain_at", tenDaysAgo); err != nil {
		t.Fatal(err)
	}

	missing, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "default", Title: "Missing DrainAt", Command: "echo m", WorkDir: "/tmp", Provider: "test", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(missing.ID, "state", string(StateDrained)); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	result, err := mgr.PruneDetailed(cutoff, StateDrained)
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 {
		t.Fatalf("prune count = %d, want 1; pruned=%v", result.Count, result.SessionIDs)
	}
	if len(result.SessionIDs) != 1 || result.SessionIDs[0] != old.ID {
		t.Fatalf("pruned %v, want [%s]", result.SessionIDs, old.ID)
	}
}

func TestSendResumesSuspendedSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	if _, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume "+info.SessionKey, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateActive {
		t.Errorf("State = %q, want %q", got.State, StateActive)
	}
	if !sp.IsRunning(info.SessionName) {
		t.Fatal("session should be running after Send resumes it")
	}
	found := false
	for _, call := range sp.Calls {
		if call.Method == "Nudge" && call.Name == info.SessionName && call.Message == "hello" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("calls = %#v, want Nudge hello", sp.Calls)
	}
}

func TestSendImmediateUsesImmediateNudge(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	if _, err := mgr.SendImmediate(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume "+info.SessionKey, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("SendImmediate: %v", err)
	}

	found := false
	for _, call := range sp.Calls {
		if call.Method == "NudgeNow" && call.Name == info.SessionName && call.Message == "hello" {
			found = true
			break
		}
		if call.Method == "Nudge" && call.Name == info.SessionName {
			t.Fatalf("calls = %#v, want immediate nudge without fallback", sp.Calls)
		}
	}
	if !found {
		t.Fatalf("calls = %#v, want NudgeNow hello", sp.Calls)
	}
}

func TestSendImmediateFallsBackToDefaultNudge(t *testing.T) {
	store := beads.NewMemStore()
	fake := runtime.NewFake()
	mgr := newTestManager(t, store, &noImmediateProvider{Provider: fake})

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := mgr.SendImmediate(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "", runtime.Config{}); err != nil {
		t.Fatalf("SendImmediate: %v", err)
	}

	found := false
	for _, call := range fake.Calls {
		if call.Method == "Nudge" && call.Name == info.SessionName && call.Message == "hello" {
			found = true
		}
		if call.Method == "NudgeNow" && call.Name == info.SessionName {
			t.Fatalf("calls = %#v, want fallback Nudge only", fake.Calls)
		}
	}
	if !found {
		t.Fatalf("calls = %#v, want fallback Nudge hello", fake.Calls)
	}
}

func TestSendResumesSuspendedSession_SyncsGCDirFromBeadWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp/worktree", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume "+info.SessionKey, runtime.Config{
		Env: map[string]string{"GC_DIR": "/stale/worktree"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	starts := 0
	var resumed runtime.Config
	for _, call := range sp.Calls {
		if call.Method == "Start" && call.Name == info.SessionName {
			starts++
			resumed = call.Config
		}
	}
	if starts < 2 {
		t.Fatalf("expected create + resume Start calls, got %d", starts)
	}
	if resumed.WorkDir != "/tmp/worktree" {
		t.Fatalf("WorkDir = %q, want %q", resumed.WorkDir, "/tmp/worktree")
	}
	if got := resumed.Env["GC_DIR"]; got != "/tmp/worktree" {
		t.Fatalf("GC_DIR = %q, want %q", got, "/tmp/worktree")
	}
}

func TestSendResumesSuspendedSession_PersistsBackfilledInstanceToken(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := store.SetMetadata(info.ID, "instance_token", ""); err != nil {
		t.Fatalf("clear instance_token: %v", err)
	}

	if _, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume "+info.SessionKey, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Metadata["instance_token"] == "" {
		t.Fatal("instance_token should be persisted after backfill during resume")
	}
}

func TestSendResumesSuspendedACPSessionOnACPBackend(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	mgr := newTestManager(t, store, sessionauto.New(defaultSP, acpSP))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "acp", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	if _, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume", runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if defaultSP.IsRunning(info.SessionName) {
		t.Fatalf("default backend should not own resumed ACP session %q", info.SessionName)
	}
	if !acpSP.IsRunning(info.SessionName) {
		t.Fatalf("ACP backend should own resumed session %q", info.SessionName)
	}
	found := false
	for _, call := range acpSP.Calls {
		if call.Method == "Nudge" && call.Name == info.SessionName && call.Message == "hello" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ACP calls = %#v, want Nudge hello", acpSP.Calls)
	}
}

func TestSendReRoutesActiveACPSessionBeforeNudge(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)
	mgr := newTestManager(t, store, autoSP)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "acp", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	autoSP.Unroute(info.SessionName)

	if _, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello again", "claude --resume", runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if defaultSP.IsRunning(info.SessionName) {
		t.Fatalf("default backend should not own active ACP session %q", info.SessionName)
	}
	found := false
	for _, call := range acpSP.Calls {
		if call.Method == "Nudge" && call.Name == info.SessionName && call.Message == "hello again" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ACP calls = %#v, want rerouted Nudge", acpSP.Calls)
	}
}

func TestSendBackfillsTransportForLegacyACPSession(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)

	legacy, err := store.Create(beads.Bead{
		Title: "legacy acp",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template": "helper",
			"state":    string(StateActive),
			"provider": "claude",
			"work_dir": "/tmp",
			"command":  "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create legacy bead: %v", err)
	}
	sessName := sessionNameFor(legacy.ID)
	if err := store.SetMetadata(legacy.ID, "session_name", sessName); err != nil {
		t.Fatalf("SetMetadata(session_name): %v", err)
	}
	if err := acpSP.Start(context.Background(), sessName, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Start ACP session: %v", err)
	}

	mgr := newTestManager(t, store, autoSP, WithTransportResolver(func(template, _ string) string {
		if template == "helper" {
			return "acp"
		}
		return ""
	}))

	if _, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), legacy.ID, "hello from legacy", "", runtime.Config{}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if defaultSP.IsRunning(sessName) {
		t.Fatalf("default backend should not own legacy ACP session %q", sessName)
	}
	found := false
	for _, call := range acpSP.Calls {
		if call.Method == "Nudge" && call.Name == sessName && call.Message == "hello from legacy" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ACP calls = %#v, want Nudge for legacy session", acpSP.Calls)
	}

	updated, err := store.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get updated bead: %v", err)
	}
	if updated.Metadata["transport"] != "acp" {
		t.Fatalf("transport metadata = %q, want %q", updated.Metadata["transport"], "acp")
	}
}

func TestGetDoesNotPersistGuessedTransportForLegacySession(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)

	legacy, err := store.Create(beads.Bead{
		Title: "legacy acp",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template": "helper",
			"state":    string(StateActive),
			"provider": "claude",
			"work_dir": "/tmp",
			"command":  "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create legacy bead: %v", err)
	}

	mgr := newTestManager(t, store, autoSP, WithTransportResolver(func(template, _ string) string {
		if template == "helper" {
			return "acp"
		}
		return ""
	}))

	if _, err := mgr.Get(legacy.ID); err != nil {
		t.Fatalf("Get: %v", err)
	}

	updated, err := store.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get updated bead: %v", err)
	}
	if updated.Metadata["transport"] != "" {
		t.Fatalf("transport metadata = %q, want empty on read-only lookup", updated.Metadata["transport"])
	}
}

func TestGetUsesConfiguredTransportForPendingCreateWithoutRuntimeProbe(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()

	deferred, err := store.Create(beads.Bead{
		Title: "deferred acp",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template":             "helper",
			"state":                string(StateCreating),
			"pending_create_claim": "true",
			"provider":             "claude",
			"work_dir":             "/tmp",
			"command":              "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create deferred bead: %v", err)
	}

	mgr := newTestManager(t, store, sp, WithTransportResolver(func(template, _ string) string {
		if template == "helper" {
			return "acp"
		}
		return ""
	}))

	info, err := mgr.Get(deferred.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := info.Transport; got != "acp" {
		t.Fatalf("Transport = %q, want acp", got)
	}
	if len(sp.Calls) != 0 {
		t.Fatalf("runtime calls = %#v, want none for pending create", sp.Calls)
	}
}

func TestGetPrefersLiveTransportDetectionOverConfiguredTransportInference(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)

	legacy, err := store.Create(beads.Bead{
		Title: "legacy tmux",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template": "helper",
			"state":    string(StateActive),
			"provider": "claude",
			"work_dir": "/tmp",
			"command":  "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create legacy bead: %v", err)
	}
	sessName := sessionNameFor(legacy.ID)
	if err := store.SetMetadata(legacy.ID, "session_name", sessName); err != nil {
		t.Fatalf("SetMetadata(session_name): %v", err)
	}
	if err := defaultSP.Start(context.Background(), sessName, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Start default session: %v", err)
	}

	mgr := newTestManager(t, store, autoSP, WithTransportResolver(func(template, _ string) string {
		if template == "helper" {
			return "acp"
		}
		return ""
	}))

	info, err := mgr.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := info.Transport; got != "" {
		t.Fatalf("Transport = %q, want empty for live tmux session", got)
	}

	updated, err := store.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get updated bead: %v", err)
	}
	if got := updated.Metadata["transport"]; got != "" {
		t.Fatalf("transport metadata = %q, want empty for live tmux session", got)
	}
}

func TestGetDoesNotInferConfiguredTransportForStoppedLegacySession(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)

	legacy, err := store.Create(beads.Bead{
		Title: "legacy tmux",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template": "helper",
			"state":    string(StateAsleep),
			"provider": "claude",
			"work_dir": "/tmp",
			"command":  "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create legacy bead: %v", err)
	}
	sessName := sessionNameFor(legacy.ID)
	if err := store.SetMetadata(legacy.ID, "session_name", sessName); err != nil {
		t.Fatalf("SetMetadata(session_name): %v", err)
	}

	mgr := newTestManager(t, store, autoSP, WithTransportResolver(func(template, _ string) string {
		if template == "helper" {
			return "acp"
		}
		return ""
	}))

	info, err := mgr.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := info.Transport; got != "" {
		t.Fatalf("Transport = %q, want empty for stopped legacy session without stored transport", got)
	}

	updated, err := store.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get updated bead: %v", err)
	}
	if got := updated.Metadata["transport"]; got != "" {
		t.Fatalf("transport metadata = %q, want empty for read-only lookup", got)
	}
}

func TestGetDoesNotInferConfiguredTransportForStoppedLegacySessionWithPolicyFallback(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)

	legacy, err := store.Create(beads.Bead{
		Title: "legacy acp",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template": "helper",
			"state":    string(StateAsleep),
			"provider": "claude",
			"work_dir": "/tmp",
			"command":  "claude",
		},
	})
	if err != nil {
		t.Fatalf("Create legacy bead: %v", err)
	}
	sessName := sessionNameFor(legacy.ID)
	if err := store.SetMetadata(legacy.ID, "session_name", sessName); err != nil {
		t.Fatalf("SetMetadata(session_name): %v", err)
	}

	mgr := newTestManager(t, store, autoSP, WithCityPath(""), WithTransportPolicyResolver(func(template, _ string) (string, bool) {
		if template == "helper" {
			return "acp", true
		}
		return "", false
	}))

	info, err := mgr.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := info.Transport; got != "" {
		t.Fatalf("Transport = %q, want empty for stopped legacy session without stored evidence", got)
	}

	updated, err := store.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get updated bead: %v", err)
	}
	if got := updated.Metadata["transport"]; got != "" {
		t.Fatalf("transport metadata = %q, want empty for read-only lookup", got)
	}
}

func TestGetInfersACPTransportFromStoredMCPMetadata(t *testing.T) {
	store := beads.NewMemStore()
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	autoSP := sessionauto.New(defaultSP, acpSP)

	legacy, err := store.Create(beads.Bead{
		Title: "legacy acp",
		Type:  BeadType,
		Labels: []string{
			LabelSession,
			"template:helper",
		},
		Metadata: map[string]string{
			"template":                    "helper",
			"state":                       string(StateAsleep),
			"provider":                    "claude",
			"work_dir":                    "/tmp",
			"command":                     "claude",
			MCPServersSnapshotMetadataKey: `[{"name":"filesystem","transport":"stdio","command":"/bin/mcp"}]`,
		},
	})
	if err != nil {
		t.Fatalf("Create legacy bead: %v", err)
	}

	mgr := newTestManager(t, store, autoSP, WithTransportResolver(nil))
	info, err := mgr.Get(legacy.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := info.Transport; got != "acp" {
		t.Fatalf("Transport = %q, want acp from stored MCP metadata", got)
	}
}

func TestSendConvergesWhenSessionAlreadyResumed(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := sp.Start(context.Background(), info.SessionName, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("fake concurrent Start: %v", err)
	}

	if _, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume", runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	got, err := mgr.Get(info.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateActive {
		t.Errorf("State = %q, want %q", got.State, StateActive)
	}
	found := false
	for _, call := range sp.Calls {
		if call.Method == "Nudge" && call.Name == info.SessionName && call.Message == "hello" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("calls = %#v, want Nudge hello after converged resume", sp.Calls)
	}
}

func TestSendRequiresResumeCommandForSuspendedSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "", runtime.Config{})
	if !errors.Is(err, ErrResumeRequired) {
		t.Fatalf("Send error = %v, want ErrResumeRequired", err)
	}
}

func TestSendClosedSessionReturnsErrSessionClosed(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume", runtime.Config{WorkDir: "/tmp"})
	if !errors.Is(err, ErrSessionClosed) {
		t.Fatalf("Send error = %v, want ErrSessionClosed", err)
	}
}

// A Start's own failure is reported, not taken for a duplicate start, even
// while the provider reads the name running: here a pane whose agent died (a
// zombie), which a start replaces rather than converges on. (A runtime up
// with its agent alive is converged on before any Start: I-MINT.) The
// failed start withdraws its mint.
func TestSendDoesNotSuppressNonDuplicateResumeError(t *testing.T) {
	base := runtime.NewFake()
	sp := &startOverrideProvider{Fake: base}
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := sp.Fake.Start(context.Background(), info.SessionName, runtime.Config{WorkDir: "/tmp"}); err != nil {
		t.Fatalf("fake concurrent Start: %v", err)
	}
	base.Zombies[info.SessionName] = true
	sp.startErr = errors.New("out of memory")
	before, _ := store.Get(info.ID)

	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume", runtime.Config{WorkDir: "/tmp", ProcessNames: []string{"claude"}})
	if err == nil || !strings.Contains(err.Error(), "out of memory") {
		t.Fatalf("Send error = %v, want underlying non-duplicate start failure", err)
	}
	after, _ := store.Get(info.ID)
	if after.Metadata["generation"] != before.Metadata["generation"] || after.Metadata["instance_token"] != before.Metadata["instance_token"] {
		t.Fatalf("row after the failed start = gen %s token %s, want its incarnation (gen %s) kept", after.Metadata["generation"], after.Metadata["instance_token"], before.Metadata["generation"])
	}
}

func TestStopTurnInterruptsActiveSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.StopTurn(info.ID); err != nil {
		t.Fatalf("StopTurn: %v", err)
	}

	found := false
	for _, call := range sp.Calls {
		if call.Method == "Interrupt" && call.Name == info.SessionName {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected Interrupt call")
	}
}

func TestStopTurnAllowsPoolManagedSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "pool-worker", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Mark the session bead as pool-managed.
	if err := store.Update(info.ID, beads.UpdateOpts{
		Metadata: map[string]string{"pool_managed": "true"},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if err := mgr.StopTurn(info.ID); err != nil {
		t.Fatalf("StopTurn: %v", err)
	}

	found := false
	for _, call := range sp.Calls {
		if call.Method == "Interrupt" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected Interrupt call for pool-managed session")
	}
}

func TestStopTurnAllowsPoolSlotOnlySession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "pool-slot-worker", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Mark the session bead with pool_slot only (no pool_managed).
	if err := store.Update(info.ID, beads.UpdateOpts{
		Metadata: map[string]string{"pool_slot": "1"},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if err := mgr.StopTurn(info.ID); err != nil {
		t.Fatalf("StopTurn: %v", err)
	}

	found := false
	for _, call := range sp.Calls {
		if call.Method == "Interrupt" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected Interrupt call for pool-slot session")
	}
}

func TestPendingAndRespond(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	sp.SetPendingInteraction(info.SessionName, &runtime.PendingInteraction{
		RequestID: "req-1",
		Kind:      "approval",
		Prompt:    "approve?",
	})

	pending, supported, err := mgr.Pending(info.ID)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if !supported {
		t.Fatal("Pending should report supported for runtime.Fake")
	}
	if pending == nil || pending.RequestID != "req-1" {
		t.Fatalf("Pending = %#v, want req-1", pending)
	}

	if err := mgr.Respond(info.ID, runtime.InteractionResponse{Action: "approve"}); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	if got, _, err := mgr.Pending(info.ID); err != nil {
		t.Fatalf("Pending after Respond: %v", err)
	} else if got != nil {
		t.Fatalf("pending should be cleared after Respond, got %#v", got)
	}
}

// TestPendingByNameProbesProviderWithoutBeadLookup verifies the name-based
// probe path the city-wide pending aggregate uses: given an already-resolved
// runtime session name it returns the provider's interaction directly, and an
// unknown name yields no pending (still supported) — neither call requires the
// bead-store id->name resolution that Pending(id) performs.
func TestPendingByNameProbesProviderWithoutBeadLookup(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sp.SetPendingInteraction(info.SessionName, &runtime.PendingInteraction{
		RequestID: "req-1",
		Kind:      "approval",
		Prompt:    "approve?",
	})

	pending, supported, err := mgr.PendingByName(info.SessionName)
	if err != nil {
		t.Fatalf("PendingByName: %v", err)
	}
	if !supported {
		t.Fatal("PendingByName should report supported for runtime.Fake")
	}
	if pending == nil || pending.RequestID != "req-1" || pending.Kind != "approval" {
		t.Fatalf("PendingByName = %#v, want req-1/approval", pending)
	}

	// A name with no pending interaction is still a supported probe with no
	// result — the aggregate skips it rather than recording a partial error.
	none, supported, err := mgr.PendingByName("no-such-session")
	if err != nil {
		t.Fatalf("PendingByName(unknown): %v", err)
	}
	if !supported {
		t.Fatal("PendingByName(unknown) should still report supported")
	}
	if none != nil {
		t.Fatalf("PendingByName(unknown) = %#v, want nil", none)
	}
}

// TestProgramStatusByNameReadsTheRuntimeReading proves SESSION-RUNTIME-033:
// the manager passes the runtime's judged program-status reading through
// unchanged, reads Unread from a runtime without the capability, and returns
// a missing session's error rather than inventing a reading.
func TestProgramStatusByNameReadsTheRuntimeReading(t *testing.T) {
	sp := runtime.NewFake()
	mgr := newTestManager(t, beads.NewMemStore(), runtime.FullFake{Fake: sp})
	if err := sp.Start(context.Background(), "s", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	row := runtime.ProgramPaneRow{
		Mode: runtime.ProgramStatusShadow, CaptureGate: true, PaneID: "%1",
		PanePipe: true, Tap: "n.%1", TapLiveness: runtime.ProgramTapAlive,
		RecordForm: runtime.ProgramRecordDecoded,
		Record:     runtime.ProgramStatus{Nonce: "n.%1", State: runtime.ProgramBlocked, Kind: runtime.ProgramBlockAuth, Seq: 2, Progress: -1, Reported: true},
	}
	sp.SetProgramPane("s", row)
	got, err := mgr.ProgramStatusByName("s")
	if err != nil || got != runtime.JudgeProgramStatus(row) || !got.Blocked() || got.Decides() {
		t.Fatalf("ProgramStatusByName = %+v, %v; want the judged shadow blocked reading", got, err)
	}
	if _, err := mgr.ProgramStatusByName("gone"); !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("missing session: %v, want ErrSessionNotFound", err)
	}
	plain := newTestManager(t, beads.NewMemStore(), sp)
	if got, err := plain.ProgramStatusByName("s"); err != nil || got != (runtime.ProgramStatus{}) {
		t.Fatalf("runtime without the capability: %+v, %v; want Unread", got, err)
	}
}

type pendingSessionGoneProvider struct {
	*runtime.Fake
}

func (p *pendingSessionGoneProvider) Pending(_ string) (*runtime.PendingInteraction, error) {
	return nil, fmt.Errorf("capturing pane: %w", runtime.ErrSessionNotFound)
}

type pendingSessionErrorProvider struct {
	*runtime.Fake
	err error
}

func (p *pendingSessionErrorProvider) Pending(_ string) (*runtime.PendingInteraction, error) {
	return nil, p.err
}

type respondSessionGoneProvider struct {
	*runtime.Fake
}

func (p *respondSessionGoneProvider) Pending(_ string) (*runtime.PendingInteraction, error) {
	return &runtime.PendingInteraction{
		RequestID: "req-1",
		Kind:      "approval",
		Prompt:    "approve?",
	}, nil
}

func (p *respondSessionGoneProvider) Respond(_ string, _ runtime.InteractionResponse) error {
	return fmt.Errorf("send-keys failed: %w", runtime.ErrSessionNotFound)
}

func TestPendingAndRespondTreatMissingRuntimeSessionAsNoPending(t *testing.T) {
	store := beads.NewMemStore()
	sp := &pendingSessionGoneProvider{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	pending, supported, err := mgr.Pending(info.ID)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if !supported {
		t.Fatal("Pending should report supported when the provider supports interactions")
	}
	if pending != nil {
		t.Fatalf("Pending = %#v, want nil for missing runtime session", pending)
	}

	err = mgr.Respond(info.ID, runtime.InteractionResponse{Action: "approve"})
	if !errors.Is(err, ErrNoPendingInteraction) {
		t.Fatalf("Respond error = %v, want ErrNoPendingInteraction", err)
	}
}

func TestRespondTreatsRuntimeSessionGoneDuringResponseAsNoPending(t *testing.T) {
	store := beads.NewMemStore()
	sp := &respondSessionGoneProvider{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	err = mgr.Respond(info.ID, runtime.InteractionResponse{Action: "approve"})
	if !errors.Is(err, ErrNoPendingInteraction) {
		t.Fatalf("Respond error = %v, want ErrNoPendingInteraction", err)
	}
}

func TestPendingAndRespondDoNotSwallowUnrelatedNotFoundErrors(t *testing.T) {
	store := beads.NewMemStore()
	sp := &pendingSessionErrorProvider{
		Fake: runtime.NewFake(),
		err:  fmt.Errorf("loading config file: not found"),
	}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	pending, supported, err := mgr.Pending(info.ID)
	if err == nil {
		t.Fatalf("Pending err = nil, want unrelated provider error")
	}
	if !supported {
		t.Fatal("Pending should report supported when provider returned a non-session-gone error")
	}
	if pending != nil {
		t.Fatalf("Pending = %#v, want nil on provider error", pending)
	}
	if !strings.Contains(err.Error(), "loading config file: not found") {
		t.Fatalf("Pending err = %v, want original provider error", err)
	}

	err = mgr.Respond(info.ID, runtime.InteractionResponse{Action: "approve"})
	if err == nil {
		t.Fatalf("Respond err = nil, want unrelated provider error")
	}
	if errors.Is(err, ErrNoPendingInteraction) {
		t.Fatalf("Respond err = %v, must not downgrade unrelated provider errors to ErrNoPendingInteraction", err)
	}
	if !strings.Contains(err.Error(), "loading config file: not found") {
		t.Fatalf("Respond err = %v, want original provider error", err)
	}
}

// TestSendQueuesInsteadOfTypingIntoPendingInteraction: a default send never
// types into a pending prompt; it is queued for after the prompt is answered.
func TestSendQueuesInsteadOfTypingIntoPendingInteraction(t *testing.T) {
	stubSubmitPoller(t)
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	sp.SetPendingInteraction(info.SessionName, &runtime.PendingInteraction{
		RequestID: "req-1",
		Kind:      "approval",
		Prompt:    "approve?",
	})

	out, err := mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "", runtime.Config{})
	if err != nil || !out.Queued {
		t.Fatalf("Send = %+v, %v; want queued behind the pending interaction", out, err)
	}
	for _, call := range sp.Calls {
		if call.Method == "Nudge" && call.Name == info.SessionName {
			t.Fatalf("unexpected Nudge while pending interaction is active: %#v", sp.Calls)
		}
	}
}

func TestSendImmediateRejectsPendingInteraction(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	sp.SetPendingInteraction(info.SessionName, &runtime.PendingInteraction{
		RequestID: "req-1",
		Kind:      "approval",
		Prompt:    "approve?",
	})

	_, err = mgr.SendImmediate(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "", runtime.Config{})
	if !errors.Is(err, ErrPendingInteraction) {
		t.Fatalf("SendImmediate error = %v, want %v", err, ErrPendingInteraction)
	}
	for _, call := range sp.Calls {
		if (call.Method == "Nudge" || call.Method == "NudgeNow") && call.Name == info.SessionName {
			t.Fatalf("unexpected nudge while pending interaction is active: %#v", sp.Calls)
		}
	}
}

func TestTranscriptPathPrefersSessionKey(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	resume := ProviderResume{
		ResumeFlag:    "--resume",
		ResumeStyle:   "flag",
		SessionIDFlag: "--session-id",
	}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	searchBase := t.TempDir()
	slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
	if err := os.MkdirAll(slugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	keyPath := filepath.Join(slugDir, info.SessionKey+".jsonl")
	if err := os.WriteFile(keyPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(key): %v", err)
	}
	latestPath := filepath.Join(slugDir, "latest.jsonl")
	if err := os.WriteFile(latestPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(latest): %v", err)
	}

	path, err := mgr.TranscriptPath(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPath: %v", err)
	}
	if path != keyPath {
		t.Errorf("TranscriptPath = %q, want %q", path, keyPath)
	}
}

func TestTranscriptPathAllowsClosedSession(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	resume := ProviderResume{
		ResumeFlag:    "--resume",
		ResumeStyle:   "flag",
		SessionIDFlag: "--session-id",
	}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	searchBase := t.TempDir()
	slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
	if err := os.MkdirAll(slugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	keyPath := filepath.Join(slugDir, info.SessionKey+".jsonl")
	if err := os.WriteFile(keyPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	path, err := mgr.TranscriptPath(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPath: %v", err)
	}
	if path != keyPath {
		t.Errorf("TranscriptPath = %q, want %q for closed session", path, keyPath)
	}
}

func TestTranscriptPathSkipsAmbiguousWorkDirFallback(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	if _, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "one", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err != nil {
		t.Fatalf("Create one: %v", err)
	}
	info2, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "two", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create two: %v", err)
	}

	searchBase := t.TempDir()
	slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
	if err := os.MkdirAll(slugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	fallbackPath := filepath.Join(slugDir, "latest.jsonl")
	if err := os.WriteFile(fallbackPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	path, err := mgr.TranscriptPath(info2.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPath: %v", err)
	}
	if path != "" {
		t.Errorf("TranscriptPath = %q, want empty when workdir fallback is ambiguous", path)
	}
}

// TestTranscriptPathClassifiedDistinguishesAbsentFromAmbiguous pins the reason
// codes behind an empty transcript path. TranscriptPath returns ("", nil) for
// three unrelated situations, so a caller that treats every empty result the same
// way cannot tell a permanent refusal from a transcript that has not been written
// yet. TranscriptPathClassified separates them.
func TestTranscriptPathClassifiedDistinguishesAbsentFromAmbiguous(t *testing.T) {
	newManagerWithSession := func(t *testing.T, workDir string, titles ...string) (*Manager, []Info) {
		t.Helper()
		store := beads.NewMemStore()
		mgr := newTestManager(t, store, runtime.NewFake())
		infos := make([]Info, 0, len(titles))
		for _, title := range titles {
			info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: title, Command: "claude", WorkDir: workDir, Provider: "claude", Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
			if err != nil {
				t.Fatalf("Create %s: %v", title, err)
			}
			infos = append(infos, info)
		}
		return mgr, infos
	}

	t.Run("absent", func(t *testing.T) {
		workDir := t.TempDir()
		searchBase := t.TempDir()
		mgr, infos := newManagerWithSession(t, workDir, "only")

		// Sole session on the workdir, nothing written to disk yet.
		path, lookup, err := mgr.TranscriptPathClassified(infos[0].ID, []string{searchBase})
		if err != nil {
			t.Fatalf("TranscriptPathClassified: %v", err)
		}
		if path != "" {
			t.Fatalf("path = %q, want empty before any transcript is written", path)
		}
		if lookup != TranscriptAbsent {
			t.Fatalf("lookup = %v, want TranscriptAbsent", lookup)
		}

		slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
		if err := os.MkdirAll(slugDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		want := filepath.Join(slugDir, "latest.jsonl")
		if err := os.WriteFile(want, []byte("{}\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		path, lookup, err = mgr.TranscriptPathClassified(infos[0].ID, []string{searchBase})
		if err != nil {
			t.Fatalf("TranscriptPathClassified after write: %v", err)
		}
		if path != want {
			t.Fatalf("path = %q, want %q", path, want)
		}
		if lookup != TranscriptFound {
			t.Fatalf("lookup = %v, want TranscriptFound", lookup)
		}
	})

	t.Run("ambiguous", func(t *testing.T) {
		workDir := t.TempDir()
		searchBase := t.TempDir()
		mgr, infos := newManagerWithSession(t, workDir, "one")
		if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), infos[0].ID); err != nil {
			t.Fatalf("Kill(one): %v", err)
		}
		two, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "two", Command: "claude", WorkDir: workDir, Provider: "claude", Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
		if err != nil {
			t.Fatalf("Create two: %v", err)
		}

		slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
		if err := os.MkdirAll(slugDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(filepath.Join(slugDir, "latest.jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		// "one" was killed, not closed, while sharing the workdir with "two": the
		// refusal is deliberate, not a missing file — the transcript above exists
		// and is still not resolved.
		path, lookup, err := mgr.TranscriptPathClassified(two.ID, []string{searchBase})
		if err != nil {
			t.Fatalf("TranscriptPathClassified: %v", err)
		}
		if path != "" {
			t.Fatalf("path = %q, want empty when the workdir fallback is ambiguous", path)
		}
		if lookup != TranscriptAmbiguous {
			t.Fatalf("lookup = %v, want TranscriptAmbiguous", lookup)
		}
	})
}

func TestTranscriptPathCodexSessionKeyBeatsAmbiguousWorkDirFallback(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	if _, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "one", Command: "codex", WorkDir: workDir, Provider: "codex", Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err != nil {
		t.Fatalf("Create one: %v", err)
	}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "two", Command: "codex", WorkDir: workDir, Provider: "codex", Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create two: %v", err)
	}
	sessionID := "019d9845-abcd-7000-8000-000000000456"
	if err := store.SetMetadata(info.ID, "session_key", sessionID); err != nil {
		t.Fatalf("SetMetadata session_key: %v", err)
	}

	searchBase := t.TempDir()
	now := time.Now()
	dayDir := filepath.Join(searchBase, now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	keyedPath := filepath.Join(dayDir, "rollout-"+now.Format("2006-01-02T15-04-05")+"-"+sessionID+".jsonl")
	meta := `{"type":"session_meta","payload":{"id":"` + sessionID + `","cwd":"` + workDir + `"}}`
	if err := os.WriteFile(keyedPath, []byte(meta+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile keyed: %v", err)
	}

	path, err := mgr.TranscriptPath(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPath: %v", err)
	}
	if path != keyedPath {
		t.Errorf("TranscriptPath = %q, want keyed Codex transcript %q", path, keyedPath)
	}
}

func TestTranscriptPathClosedSessionSkipsAmbiguousHistoricalWorkDirFallback(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	info1, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "one", Command: "codex", WorkDir: workDir, Provider: "codex", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create one: %v", err)
	}
	info2, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "two", Command: "codex", WorkDir: workDir, Provider: "codex", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create two: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info1.ID); err != nil {
		t.Fatalf("Close one: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info2.ID); err != nil {
		t.Fatalf("Close two: %v", err)
	}

	searchBase := t.TempDir()
	dayDir := filepath.Join(searchBase, "2026", "05", "04")
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	codexPath := filepath.Join(dayDir, "rollout-current.jsonl")
	meta := `{"type":"session_meta","payload":{"cwd":"` + workDir + `"}}`
	if err := os.WriteFile(codexPath, []byte(meta+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	path, err := mgr.TranscriptPath(info1.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPath: %v", err)
	}
	if path != "" {
		t.Errorf("TranscriptPath = %q, want empty for ambiguous historical codex workdir", path)
	}
}

func TestTranscriptPathSameWorkDirDifferentProvidersUsesProviderSpecificFallback(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	if _, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "claude", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}); err != nil {
		t.Fatalf("Create claude: %v", err)
	}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "codex", Command: "codex", WorkDir: workDir, Provider: "codex", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create codex: %v", err)
	}

	searchBase := t.TempDir()
	dayDir := filepath.Join(searchBase, "2026", "03", "27")
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	codexPath := filepath.Join(dayDir, "rollout-current.jsonl")
	meta := `{"type":"session_meta","payload":{"cwd":"` + workDir + `"}}`
	if err := os.WriteFile(codexPath, []byte(meta+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	path, err := mgr.TranscriptPath(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPath: %v", err)
	}
	if path != codexPath {
		t.Errorf("TranscriptPath = %q, want %q", path, codexPath)
	}
}

func TestKill_ActiveState(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "test", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Kill active session: %v", err)
	}
}

func TestKill_AwakeState(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "test", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetMetadata(info.ID, "state", string(StateAwake)); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}
	if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Kill awake session: %v", err)
	}
}

func TestKill_StoppedState_NotRunning(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.FullFake{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)

	b, err := store.Create(beads.Bead{
		Title:    "helper",
		Type:     BeadType,
		Labels:   []string{LabelSession},
		Metadata: map[string]string{"session_name": "sky", "state": "stopped"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), b.ID); err == nil {
		t.Fatal("expected Kill to fail for stopped non-running session")
	}
}

func TestKill_UnknownState_ButRunning(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	_ = sp.Start(context.Background(), "sky", runtime.Config{Command: "claude"})
	mgr := newTestManager(t, store, sp)

	b, err := store.Create(beads.Bead{
		Title:    "helper",
		Type:     BeadType,
		Labels:   []string{LabelSession},
		Metadata: map[string]string{"session_name": "sky", "state": "some-future-state"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), b.ID); err != nil {
		t.Fatalf("Kill running session with unknown state: %v", err)
	}
}

// TestKill_DownedServerReportsSuccess pins Kill as a cleanup path: the caller
// asks for the session to stop, and a session that is already gone satisfies
// that request. tmux Provider.Stop reports a missing server as ErrNoServer, so
// without the runtime.StopForCleanup absorption, killing a session on an
// intentionally stopped city reports a failure the caller cannot act on. The
// error is wrapped to pin that the absorption survives wrapping.
func TestKill_DownedServerReportsSuccess(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "test", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sp.StopErrors[info.SessionName] = fmt.Errorf("killing session %s: %w", info.SessionName, tmux.ErrNoServer)

	if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Kill against a downed server: %v", err)
	}
	if !providerSawStop(sp, info.SessionName) {
		t.Fatal("Kill returned success without asking the provider to stop the session")
	}
}

// TestKill_StopFailurePropagates is the control for the absorption above: a
// stop failure that is not "the session is gone" is a real failure and must
// reach the caller. Without it, TestKill_DownedServerReportsSuccess would pass
// just as well against a blanket swallow.
func TestKill_StopFailurePropagates(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{ExplicitName: "sky", Template: "helper", Title: "test", Command: "claude", WorkDir: "/tmp", Provider: "claude", Transport: "", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	stopErr := errors.New("permission denied")
	sp.StopErrors[info.SessionName] = stopErr

	if err := mgr.Kill(context.Background(), testActor(mgr, ActorOperator), info.ID); !errors.Is(err, stopErr) {
		t.Fatalf("Kill with a real stop failure = %v, want %v", err, stopErr)
	}
}

// providerSawStop reports whether the fake provider recorded a Stop for name.
func providerSawStop(sp *runtime.Fake, name string) bool {
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == name {
			return true
		}
	}
	return false
}

// PR #203 — When ensureRunning resumes with --resume <key> and the
// process dies immediately (stale session key), it should clear the key and
// retry fresh without the --resume flag.
func TestEnsureRunning_RetriesWithoutStaleSessionKey(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &failOnceStartProvider{Fake: base}
	mgr := newTestManager(t, store, sp, WithStaleKeyDetectionWaiter(immediateStaleKeyDetectionWaiter))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead: %v", err)
	}
	sessionKey := b.Metadata["session_key"]
	if sessionKey == "" {
		t.Fatal("expected session_key in bead metadata after Create with ResumeFlag")
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	resumeCmd := "claude --dangerously --resume " + sessionKey
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCmd, runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should retry without stale resume flag but failed: %v", err)
	}

	if !base.IsRunning(info.SessionName) {
		t.Fatal("session should be running after fresh retry")
	}

	b, _ = store.Get(info.ID)
	if b.Metadata["session_key"] != "" {
		t.Errorf("session_key should be cleared after stale key retry, got %q", b.Metadata["session_key"])
	}
}

// TestEnsureRunning_StaleKeyRetryAlsoFails verifies that when the stale-key
// resume detects death and the fresh retry also fails, the error propagates.
func TestEnsureRunning_StaleKeyRetryAlsoFails(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &dieAndFailProvider{Fake: base}
	mgr := newTestManager(t, store, sp, WithStaleKeyDetectionWaiter(immediateStaleKeyDetectionWaiter))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead: %v", err)
	}
	if b.Metadata["session_key"] == "" {
		t.Fatal("expected session_key in bead metadata")
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.callCount = 0
	resumeCmd := "claude --dangerously --resume " + b.Metadata["session_key"]
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCmd, runtime.Config{WorkDir: "/tmp"})

	if err == nil {
		t.Fatal("Send should fail when both stale-key resume and fresh retry fail")
	}
	b, _ = store.Get(info.ID)
	if b.Metadata["session_key"] != "" {
		t.Errorf("session_key should be cleared even on retry failure, got %q", b.Metadata["session_key"])
	}
}

func TestEnsureRunning_StaleKeyDetectionWaitHonorsContextCancellation(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	waiter := newManualStaleKeyDetectionWaiter(t)
	mgr := newTestManager(t, store, sp, WithStaleKeyDetectionWaiter(waiter.wait))

	info, err := mgr.CreateSession(context.Background(), CreateOptions{
		Template: "worker",
		Command:  "claude",
		WorkDir:  "/tmp",
		Provider: "claude",
		Resume: ProviderResume{
			ResumeFlag:    "--resume",
			SessionIDFlag: "--session-id",
		},
		ExtraMeta: map[string]string{"session_origin": "manual"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := mgr.Send(ctx, testActor(mgr, ActorOperator), info.ID, "hello", "claude --resume "+info.SessionKey, runtime.Config{WorkDir: "/tmp"})
		result <- err
	}()
	awaitStaleKeyWaiterEntry(t, waiter, info.SessionName)
	cancel()
	if err := awaitSessionOperation(t, result, "canceled resume"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send error = %v, want context.Canceled", err)
	}
	if !sp.IsRunning(info.SessionName) {
		t.Fatal("runtime should remain started for the next reconciliation pass")
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	if got := State(b.Metadata["state"]); got != StateSuspended {
		t.Fatalf("state after canceled stability wait = %q, want %q", got, StateSuspended)
	}
}

func TestManagersUseIndependentStaleKeyDetectionWaiters(t *testing.T) {
	type resumable struct {
		mgr    *Manager
		sp     *runtime.Fake
		info   Info
		waiter *manualStaleKeyDetectionWaiter
	}
	store := beads.NewMemStore()
	newResumable := func(label string) resumable {
		t.Helper()
		sp := runtime.NewFake()
		waiter := newManualStaleKeyDetectionWaiter(t)
		mgr := newTestManager(t, store, sp, WithStaleKeyDetectionWaiter(waiter.wait))
		info, err := mgr.CreateSession(context.Background(), CreateOptions{
			Template: label,
			Command:  "claude",
			WorkDir:  "/tmp",
			Provider: "claude",
			Resume: ProviderResume{
				ResumeFlag:    "--resume",
				SessionIDFlag: "--session-id",
			},
			ExtraMeta: map[string]string{"session_origin": "manual"},
		})
		if err != nil {
			t.Fatalf("CreateSession(%s): %v", label, err)
		}
		if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
			t.Fatalf("Suspend(%s): %v", label, err)
		}
		return resumable{mgr: mgr, sp: sp, info: info, waiter: waiter}
	}

	first := newResumable("first")
	second := newResumable("second")
	resume := func(r resumable) <-chan error {
		result := make(chan error, 1)
		go func() {
			_, err := r.mgr.Send(context.Background(), testActor(r.mgr, ActorOperator), r.info.ID, "hello", "claude --resume "+r.info.SessionKey, runtime.Config{WorkDir: "/tmp"})
			result <- err
		}()
		return result
	}
	firstResult := resume(first)
	secondResult := resume(second)
	awaitStaleKeyWaiterEntry(t, first.waiter, first.info.SessionName)
	awaitStaleKeyWaiterEntry(t, second.waiter, second.info.SessionName)

	first.waiter.allow()
	if err := awaitSessionOperation(t, firstResult, "first independently released resume"); err != nil {
		t.Fatalf("first Send: %v", err)
	}
	select {
	case err := <-secondResult:
		t.Fatalf("second resume completed when only first waiter was released: %v", err)
	default:
	}
	if !first.sp.IsRunning(first.info.SessionName) {
		t.Fatal("first runtime should be running after its waiter release")
	}

	second.waiter.allow()
	if err := awaitSessionOperation(t, secondResult, "second independently released resume"); err != nil {
		t.Fatalf("second Send: %v", err)
	}
	if !second.sp.IsRunning(second.info.SessionName) {
		t.Fatal("second runtime should be running after its waiter release")
	}
}

func TestEnsureRunning_RetriesAfterStartupDeathError(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "ephemeral"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead: %v", err)
	}
	sessionKey := b.Metadata["session_key"]
	if sessionKey == "" {
		t.Fatal("expected session_key in bead metadata after Create with ResumeFlag")
	}
	if err := store.SetMetadata(info.ID, "started_config_hash", "hash-before"); err != nil {
		t.Fatalf("SetMetadata started_config_hash: %v", err)
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	resumeCmd := "claude --dangerously --resume " + sessionKey
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCmd, runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should retry after startup-death error but failed: %v", err)
	}

	if !base.IsRunning(info.SessionName) {
		t.Fatal("session should be running after fresh retry")
	}

	b, _ = store.Get(info.ID)
	if b.Metadata["session_key"] != "" {
		t.Errorf("session_key should be cleared after startup-death retry, got %q", b.Metadata["session_key"])
	}
	if b.Metadata["started_config_hash"] != "" {
		t.Errorf("started_config_hash should be cleared after startup-death retry, got %q", b.Metadata["started_config_hash"])
	}
	if b.Metadata["continuation_reset_pending"] != "true" {
		t.Errorf("continuation_reset_pending should be set after startup-death retry, got %q", b.Metadata["continuation_reset_pending"])
	}
}

// When a startup-death recovery's resume command carries no resume flag/key
// at all (it is already a fresh-start command), retryFreshStartAfterStaleKey
// must clear the stale metadata and start fresh successfully. Previously it
// hard-errored ("resume command could not be stripped") because the keyed
// strip was a no-op — but a command with no --resume token is already fresh,
// so failing only wedged the session. Same fragile-strip class of bug as the
// diverged-key case in TestEnsureRunning_RetriesWhenResumeKeyDiverged.
func TestEnsureRunning_StartupDeathWithoutStrippableResumeRecovers(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "ephemeral"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetMetadata(info.ID, "started_config_hash", "hash-before"); err != nil {
		t.Fatalf("SetMetadata started_config_hash: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead: %v", err)
	}
	if b.Metadata["session_key"] == "" {
		t.Fatal("expected session_key in bead metadata after Create with ResumeFlag")
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	// The resume command carries no --resume token, so it is already a valid
	// fresh-start command. Recovery must succeed rather than wedge.
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "claude --dangerously", runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should recover via fresh start when resume command has no key to strip, got: %v", err)
	}

	if !base.IsRunning(info.SessionName) {
		t.Fatal("session should be running after no-strippable-key fresh retry")
	}

	b, _ = store.Get(info.ID)
	if b.Metadata["session_key"] != "" {
		t.Errorf("session_key should be cleared after startup-death fallback, got %q", b.Metadata["session_key"])
	}
	if b.Metadata["started_config_hash"] != "" {
		t.Errorf("started_config_hash should be cleared after startup-death fallback, got %q", b.Metadata["started_config_hash"])
	}
	if b.Metadata["continuation_reset_pending"] != "true" {
		t.Errorf("continuation_reset_pending should be set after startup-death fallback, got %q", b.Metadata["continuation_reset_pending"])
	}
}

// A resume-capable session whose embedded resume key has diverged from the
// bead's current session_key (e.g. a concurrent fresh start minted a new key,
// or a stale store read returned a different one) must still recover with a
// fresh start. Previously retryFreshStartAfterStaleKey hard-errored with
// "resume command could not be stripped" because the keyed strip could not
// match the diverged key — wedging the session into a respawn/SIGTERM loop.
// The fix falls back to a value-agnostic strip so the fresh start proceeds.
func TestEnsureRunning_RetriesWhenResumeKeyDiverged(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// The bead's stored session_key is KEY_B...
	if err := store.SetMetadata(info.ID, "session_key", "key-B-current"); err != nil {
		t.Fatalf("SetMetadata session_key: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	// ...but the resume command was built with a DIVERGED key (KEY_A). The
	// keyed strip ("--resume key-B-current") is a no-op against this command;
	// only the value-agnostic fallback can produce a clean fresh start.
	resumeCommand := "claude --dangerously --resume key-A-diverged"
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCommand, runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should recover via fresh start when resume key diverged, got: %v", err)
	}

	if !base.IsRunning(info.SessionName) {
		t.Fatal("session should be running after diverged-key fresh retry")
	}

	b, _ := store.Get(info.ID)
	if b.Metadata["session_key"] != "" {
		t.Errorf("session_key should be cleared after diverged-key retry, got %q", b.Metadata["session_key"])
	}
	if b.Metadata["continuation_reset_pending"] != "true" {
		t.Errorf("continuation_reset_pending should be set after diverged-key retry, got %q", b.Metadata["continuation_reset_pending"])
	}
}

func TestEnsureRunning_RetriesWhenResumeKeyDivergedKeepsEarlierResumeText(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: `claude --label "--resume keep-me"`, WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		ResumeStyle:   "flag",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := store.SetMetadata(info.ID, "session_key", "key-B-current"); err != nil {
		t.Fatalf("SetMetadata session_key: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	resumeCommand := `claude --label "--resume keep-me" --resume key-A-diverged`
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCommand, runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should recover via fresh start when resume key diverged, got: %v", err)
	}

	var retryCommand string
	for _, call := range base.Calls {
		if call.Method == "Start" && call.Name == info.SessionName {
			retryCommand = call.Config.Command
		}
	}
	if retryCommand == "" {
		t.Fatalf("fresh retry Start call not recorded: %#v", base.Calls)
	}
	want := `claude --label "--resume keep-me"`
	if retryCommand != want {
		t.Fatalf("fresh retry command = %q, want %q", retryCommand, want)
	}
}

func TestEnsureRunning_RetriesExplicitResumeCommandWhenResumeKeyDiverged(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously-skip-permissions", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
		ResumeCommand: "claude --resume {{.SessionKey}} --dangerously-skip-permissions",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := store.SetMetadata(info.ID, "session_key", "key-B-current"); err != nil {
		t.Fatalf("SetMetadata session_key: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	resumeCommand := "claude --resume key-A-diverged --dangerously-skip-permissions"
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCommand, runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should recover via fresh start when explicit resume_command key diverged, got: %v", err)
	}

	var retryCommand string
	for _, call := range base.Calls {
		if call.Method == "Start" && call.Name == info.SessionName {
			retryCommand = call.Config.Command
		}
	}
	if retryCommand == "" {
		t.Fatalf("fresh retry Start call not recorded: %#v", base.Calls)
	}
	if want := "claude --dangerously-skip-permissions"; retryCommand != want {
		t.Fatalf("fresh retry command = %q, want %q", retryCommand, want)
	}
}

// A first-start session launched with "claude ... --session-id <key>" carries no
// resume flag, so the resume fallback in retryFreshStartAfterStaleKey never
// reaches it. When the embedded session id diverges from the bead's current
// session_key (a concurrent fresh start minted a new key, or a stale store
// read), the keyed stripSessionIDFlag is a no-op and — before the
// stripSessionIDFlagArg fallback — the retry replayed the dead
// "--session-id <oldkey>" verbatim into the same "id already in use" provider
// rejection the retry exists to escape. This pins the value-agnostic fallback:
// the retried Start command must drop the diverged session id.
func TestEnsureRunning_RetriesWhenSessionIDKeyDiverged(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously-skip-permissions", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := store.SetMetadata(info.ID, "session_key", "key-B-current"); err != nil {
		t.Fatalf("SetMetadata session_key: %v", err)
	}
	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	// A first-start command (no resume flag) whose --session-id carries a
	// DIVERGED key (KEY_A) while the bead's session_key is KEY_B. The keyed
	// strip ("--session-id key-B-current") cannot match it; only the
	// value-agnostic fallback produces a clean fresh start.
	resumeCommand := "claude --dangerously-skip-permissions --session-id key-A-diverged"
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCommand, runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should recover via fresh start when session id key diverged, got: %v", err)
	}

	var retryCommand string
	for _, call := range base.Calls {
		if call.Method == "Start" && call.Name == info.SessionName {
			retryCommand = call.Config.Command
		}
	}
	if retryCommand == "" {
		t.Fatalf("fresh retry Start call not recorded: %#v", base.Calls)
	}
	if want := "claude --dangerously-skip-permissions"; retryCommand != want {
		t.Fatalf("fresh retry command = %q, want %q (diverged --session-id must be stripped)", retryCommand, want)
	}
}

// Issue #1655 — a session created without resume capability
// (ProviderResume{} on Create → empty resume_flag in bead metadata)
// must still be able to recover from a stale session_key. The
// original report also named always-on conversations, which now retain
// their identity. Recyclable workers whose start command was
// never resume-capable may clear a stale key and start fresh
// rather than bail. Previously retryFreshStartAfterStaleKey refused
// the retry because stripResumeFlag is a no-op when resume_flag is
// empty, and the function misclassified that as a strip failure.
func TestEnsureRunning_RetriesWhenResumeFlagIsEmpty(t *testing.T) {
	store := beads.NewMemStore()
	base := runtime.NewFake()

	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	// Create a session without resume capability — ProviderResume{}
	// yields an empty resume_flag in bead metadata. The same shape
	// arises for recyclable workers whose start command lacks
	// a --resume-style flag. Committed conversations are tested separately.
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "fakecmd --follow worker", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "ephemeral"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead: %v", err)
	}
	if b.Metadata["resume_flag"] != "" {
		t.Fatalf("expected empty resume_flag for ProviderResume{}, got %q", b.Metadata["resume_flag"])
	}

	// Simulate the post-run state described in #1655: the session ran
	// once and a session_key landed in bead metadata even though the
	// start command never accepted a resume flag.
	if err := store.SetMetadata(info.ID, "session_key", "stale-key-1"); err != nil {
		t.Fatalf("SetMetadata session_key: %v", err)
	}
	if err := store.SetMetadata(info.ID, "started_config_hash", "hash-before"); err != nil {
		t.Fatalf("SetMetadata started_config_hash: %v", err)
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true

	// For a session without resume capability the "resume command"
	// passed to Send is just the original start command — there is no
	// --resume flag to add or strip.
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", "fakecmd --follow worker", runtime.Config{WorkDir: "/tmp"})
	if err != nil {
		t.Fatalf("Send should retry fresh when resume_flag is empty but failed: %v", err)
	}

	if !base.IsRunning(info.SessionName) {
		t.Fatal("session should be running after empty-resume_flag fresh retry")
	}

	b, _ = store.Get(info.ID)
	if b.Metadata["session_key"] != "" {
		t.Errorf("session_key should be cleared after empty-resume_flag retry, got %q", b.Metadata["session_key"])
	}
	if b.Metadata["started_config_hash"] != "" {
		t.Errorf("started_config_hash should be cleared after empty-resume_flag retry, got %q", b.Metadata["started_config_hash"])
	}
	if b.Metadata["continuation_reset_pending"] != "true" {
		t.Errorf("continuation_reset_pending should be set after empty-resume_flag retry, got %q", b.Metadata["continuation_reset_pending"])
	}
}

func TestEnsureRunning_StartupDeathClearMetadataFailurePropagates(t *testing.T) {
	store := failMetadataKeyStore{MemStore: beads.NewMemStore(), key: "session_key"}
	base := runtime.NewFake()
	sp := &startupDeathProvider{Fake: base}
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "worker", Title: "", Command: "claude --dangerously", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead: %v", err)
	}
	sessionKey := b.Metadata["session_key"]
	if sessionKey == "" {
		t.Fatal("expected session_key in bead metadata after Create with ResumeFlag")
	}

	if err := mgr.Suspend(context.Background(), testActor(mgr, ActorOperator), info.ID, false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}

	sp.armed = true
	resumeCmd := "claude --dangerously --resume " + sessionKey
	_, err = mgr.Send(context.Background(), testActor(mgr, ActorOperator), info.ID, "hello", resumeCmd, runtime.Config{WorkDir: "/tmp"})
	if err == nil {
		t.Fatal("Send should fail when stale resume metadata cannot be cleared")
	}
	if !strings.Contains(err.Error(), "clearing stale resume metadata session_key") {
		t.Fatalf("Send error = %v, want stale metadata clear failure", err)
	}

	b, err = store.Get(info.ID)
	if err != nil {
		t.Fatalf("Get bead after failure: %v", err)
	}
	if b.Metadata["session_key"] == "" {
		t.Fatal("session_key should remain set after failed metadata clear")
	}
}

// TestCloseDetailed_StopErrorLeavesBeadOpen verifies the secondary fix for the
// self-close wedge: when the runtime terminate genuinely fails, CloseDetailed
// must propagate the error and leave the bead open rather than reporting a
// "closed but still running" session. The previous code discarded the Stop
// error and closed the bead unconditionally.
func TestCloseDetailed_StopErrorLeavesBeadOpen(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Arm a non-idempotent terminate failure (not "session gone").
	sp.StopErrors[info.SessionName] = errors.New("kill failed")

	if _, err := mgr.CloseDetailed(context.Background(), testActor(mgr, ActorOperator), info.ID); err == nil {
		t.Fatal("CloseDetailed: expected error when runtime Stop fails, got nil")
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Status == "closed" {
		t.Error("bead was closed despite the runtime Stop failing")
	}
}

// TestCloseDetailed_DownedServerClosesBead pins the cleanup half of the
// missing-session/missing-server split: tmux Provider.Stop returns ErrNoServer
// when the whole server is down, and close must still retire the bead. Without
// the runtime.StopForCleanup absorption, session beads for an intentionally
// stopped city are unclosable until someone restarts a tmux server on that
// socket. The error is wrapped to pin that the absorption survives wrapping.
func TestCloseDetailed_DownedServerClosesBead(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	sp.StopErrors[info.SessionName] = fmt.Errorf("killing session %s: %w", info.SessionName, tmux.ErrNoServer)

	if _, err := mgr.CloseDetailed(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("CloseDetailed against a downed server: %v", err)
	}
	if !providerSawStop(sp, info.SessionName) {
		t.Fatal("CloseDetailed closed the bead without asking the provider to stop the session")
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Status != "closed" {
		t.Errorf("bead Status = %q, want closed", b.Status)
	}
}

// TestCloseDetailed_StopSuccessClosesBead is the happy-path companion: when the
// runtime terminate succeeds, the bead closes normally.
func TestCloseDetailed_StopSuccessClosesBead(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := mgr.CloseDetailed(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("CloseDetailed: %v", err)
	}

	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if b.Status != "closed" {
		t.Errorf("bead Status = %q, want closed", b.Status)
	}
}

func TestPersistInvocationUsageCursor(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "chat", Command: "claude", WorkDir: "/tmp", Provider: "claude", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := mgr.PersistInvocationUsageCursor(info.ID, "u1"); err != nil {
		t.Fatalf("PersistInvocationUsageCursor(u1): %v", err)
	}
	b, err := store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Metadata[MetadataKeyInvocationUsageCursor]; got != "u1" {
		t.Fatalf("cursor metadata = %q, want u1", got)
	}

	// Unlike PersistSessionKey, the cursor must overwrite on every call.
	if err := mgr.PersistInvocationUsageCursor(info.ID, "u2"); err != nil {
		t.Fatalf("PersistInvocationUsageCursor(u2): %v", err)
	}
	b, err = store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Metadata[MetadataKeyInvocationUsageCursor]; got != "u2" {
		t.Fatalf("cursor metadata after overwrite = %q, want u2", got)
	}

	// Empty id or cursor is a no-op, not an error.
	if err := mgr.PersistInvocationUsageCursor("", "u3"); err != nil {
		t.Fatalf("PersistInvocationUsageCursor(empty id): %v", err)
	}
	if err := mgr.PersistInvocationUsageCursor(info.ID, "  "); err != nil {
		t.Fatalf("PersistInvocationUsageCursor(blank cursor): %v", err)
	}
	b, err = store.Get(info.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := b.Metadata[MetadataKeyInvocationUsageCursor]; got != "u2" {
		t.Fatalf("cursor metadata after no-ops = %q, want u2", got)
	}
}

// TestTranscriptPathZCodeResolvesEachSeatByBeadID pins the wiring that keys a
// zcode transcript by the seat. Two seats can share session_name and
// continuation_epoch (a pool slot re-seated within one run), and the adapter's
// mirror scope tells them apart only by the session bead id gc exports to it
// as GC_SESSION_ID — so that is what the lookup must carry, with the name-only
// scope kept as the fallback for mirrors written before the seat was part of
// the key.
func TestTranscriptPathZCodeResolvesEachSeatByBeadID(t *testing.T) {
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, runtime.NewFake())
	workDir := t.TempDir()
	const sharedName = "beads--gc__implementation-reviewer-1-pool"

	var infos []Info
	for _, title := range []string{"seat-a", "seat-b", "seat-c"} {
		info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: title, Command: "zcode-repl", WorkDir: workDir, Provider: "zcode", Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
		if err != nil {
			t.Fatalf("Create %s: %v", title, err)
		}
		if err := store.SetMetadataBatch(info.ID, map[string]string{"session_name": sharedName, "continuation_epoch": "1"}); err != nil {
			t.Fatalf("SetMetadataBatch %s: %v", title, err)
		}
		infos = append(infos, info)
	}

	searchBase := t.TempDir()
	write := func(scope, id string) string {
		dir := filepath.Join(searchBase, scope)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		path := filepath.Join(dir, id+".json")
		body := `{"info":{"id":"` + id + `","directory":"` + filepath.ToSlash(workDir) + `"},"messages":[]}`
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		return path
	}
	seatA := write(sessionlog.ZCodeSeatMirrorScope(sharedName, infos[0].ID, "1"), "sess_a")
	seatB := write(sessionlog.ZCodeSeatMirrorScope(sharedName, infos[1].ID, "1"), "sess_b")
	legacy := write(sessionlog.ZCodeMirrorScope(sharedName, "1"), "sess_legacy")

	for i, want := range []string{seatA, seatB, legacy} {
		got, err := mgr.TranscriptPath(infos[i].ID, []string{searchBase})
		if err != nil {
			t.Fatalf("TranscriptPath(%s): %v", infos[i].ID, err)
		}
		if got != want {
			t.Fatalf("TranscriptPath(%s) = %q, want %q", infos[i].ID, got, want)
		}
	}
}

// An attachment probe that cannot tell must reach the observation as an error,
// never as "not attached", and must not fail the liveness answer it rides on.
func TestObserveRuntimeForInfoCarriesAttachError(t *testing.T) {
	probeErr := fmt.Errorf("attach probe timed out: %w", runtime.ErrRuntimeUnavailable)
	notFoundText := fmt.Errorf("exec: \"tmux\": executable file not found in $PATH: %w", runtime.ErrRuntimeUnavailable)
	for _, tc := range []struct {
		name         string
		attached     bool
		attachErr    error
		wantAttached bool
		wantErr      error
	}{
		{name: "probe unavailable", attachErr: probeErr, wantErr: probeErr},
		{name: "session vanished is not attached", attachErr: fmt.Errorf("gone: %w", runtime.ErrSessionNotFound)},
		{name: "unavailable text that IsSessionGone matches", attachErr: notFoundText, wantErr: notFoundText},
		{name: "attached", attached: true, wantAttached: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := runtime.NewFake()
			sp.SetAttached("runtime-worker", tc.attached)
			if tc.attachErr != nil {
				sp.AttachedErrors["runtime-worker"] = tc.attachErr
			}
			mgr := newTestManager(t, beads.NewMemStore(), &observationErrorRuntimeProvider{Fake: sp})

			obs, err := mgr.ObserveRuntimeForInfo(Info{SessionName: "runtime-worker"}, nil)
			if err != nil {
				t.Fatalf("ObserveRuntimeForInfo: %v, want the attach error carried in the observation", err)
			}
			if !obs.Running || !obs.Alive {
				t.Fatalf("ObserveRuntimeForInfo = %#v, want running+alive unaffected by the attach probe", obs)
			}
			if obs.Attached != tc.wantAttached || !errors.Is(obs.AttachedErr, tc.wantErr) || (tc.wantErr == nil) != (obs.AttachedErr == nil) {
				t.Fatalf("Attached, AttachedErr = %v, %v; want %v, %v", obs.Attached, obs.AttachedErr, tc.wantAttached, tc.wantErr)
			}
		})
	}
}

func TestTranscriptPathWaitsForKnownClaudeKey(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	workDir := t.TempDir()
	resume := ProviderResume{
		ResumeFlag:    "--resume",
		ResumeStyle:   "flag",
		SessionIDFlag: "--session-id",
	}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	searchBase := t.TempDir()
	slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
	if err := os.MkdirAll(slugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	latestPath := filepath.Join(slugDir, "latest.jsonl")
	if err := os.WriteFile(latestPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(latest): %v", err)
	}

	path, lookup, err := mgr.TranscriptPathClassified(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPathClassified: %v", err)
	}
	if path != "" || lookup != TranscriptAbsent {
		t.Fatalf("new keyed session read another conversation: path=%q classification=%v; want absent", path, lookup)
	}

	keyPath := filepath.Join(slugDir, info.SessionKey+".jsonl")
	if err := os.WriteFile(keyPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(key): %v", err)
	}
	path, lookup, err = mgr.TranscriptPathClassified(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPathClassified(after write): %v", err)
	}
	if path != keyPath || lookup != TranscriptFound {
		t.Fatalf("path=%q classification=%v, want exact keyed transcript", path, lookup)
	}
}

// A start commits the new continuation epoch, and on a fresh wake clears
// session_key, before it writes the key a session-id-flag provider launches
// under. In that window the newest work-dir transcript is the conversation the
// start replaces, so the lookup withholds it, as absent even beside another
// session in the work directory. Outside a start, or for a provider without a
// session-id flag, the work-dir fallback still serves it, and another session
// in the work directory makes it ambiguous.
func TestTranscriptPathWithholdsWorkDirFallbackWhileStartHasNoKey(t *testing.T) {
	keyed := ProviderResume{ResumeFlag: "--resume", ResumeStyle: "flag", SessionIDFlag: "--session-id"}
	keyless := ProviderResume{ResumeFlag: "--resume", ResumeStyle: "flag"}
	cases := []struct {
		name    string
		resume  ProviderResume
		state   State
		sibling bool
		want    TranscriptLookup
	}{
		{name: "keyed start before its key is minted", resume: keyed, state: StateCreating, want: TranscriptAbsent},
		{name: "keyed start beside another session in its work dir", resume: keyed, state: StateCreating, sibling: true, want: TranscriptAbsent},
		{name: "keyed session asleep with its key cleared", resume: keyed, state: StateAsleep, want: TranscriptFound},
		{name: "keyed session asleep beside another session in its work dir", resume: keyed, state: StateAsleep, sibling: true, want: TranscriptAmbiguous},
		{name: "start of a provider without a session-id flag", resume: keyless, state: StateCreating, want: TranscriptFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			mgr := newTestManager(t, store, runtime.NewFake())
			workDir := t.TempDir()
			opts := CreateOptions{Template: "helper", Title: "", Command: "claude", WorkDir: workDir, Provider: "claude", Env: nil, Resume: tc.resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}}
			info, err := mgr.CreateSession(context.Background(), opts)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if tc.sibling {
				if _, err := mgr.CreateSession(context.Background(), opts); err != nil {
					t.Fatalf("Create(sibling): %v", err)
				}
			}
			if err := store.SetMetadataBatch(info.ID, map[string]string{"session_key": "", "state": string(tc.state)}); err != nil {
				t.Fatalf("SetMetadataBatch: %v", err)
			}

			searchBase := t.TempDir()
			slugDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
			if err := os.MkdirAll(slugDir, 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			previousPath := filepath.Join(slugDir, "previous.jsonl")
			if err := os.WriteFile(previousPath, []byte("{}\n"), 0o644); err != nil {
				t.Fatalf("WriteFile(previous): %v", err)
			}

			path, lookup, err := mgr.TranscriptPathClassified(info.ID, []string{searchBase})
			if err != nil {
				t.Fatalf("TranscriptPathClassified: %v", err)
			}
			wantPath := ""
			if tc.want == TranscriptFound {
				wantPath = previousPath
			}
			if path != wantPath || lookup != tc.want {
				t.Fatalf("path=%q classification=%v, want %q/%v", path, lookup, wantPath, tc.want)
			}
		})
	}
}

// testActor is an Actor of kind on m's city, the city its Manager leased in
// before R10; a city path that names no directory gives no City.
func testActor(m *Manager, kind ActorKind) Actor {
	city, _ := NewCityDir(m.cityPath)
	return Actor{Kind: kind, City: city}
}

// operatorSuspend is an operator's Suspend of id, as a method value.
func operatorSuspend(m *Manager, id string) error {
	return m.Suspend(context.Background(), testActor(m, ActorOperator), id, false)
}

// sweepSuspend is the city stop sweep's Suspend of id, as a method value.
func sweepSuspend(m *Manager, id string) error {
	return m.Suspend(context.Background(), testActor(m, ActorSweep), id, false)
}

// runtimeOnlyActor is the controller on m's city carrying the lease on
// session id's runtime, as the legacy start holds it across its runtime-only
// start (StartRuntimeOnly).
func runtimeOnlyActor(t testing.TB, m *Manager, id string) Actor {
	t.Helper()
	info, err := m.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	by := testActor(m, ActorController)
	l, err := TryRuntimeLease(nil, RuntimeLeaseRequest{City: by.City.Path(), Name: info.SessionName})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Release)
	by.Lease = l
	return by
}

// TestCloseIsOneTerminalClose: an operator's close lands the Retire cell's
// clears and the wake pin with the closed status (op.close).
func TestCloseIsOneTerminalClose(t *testing.T) {
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, runtime.NewFake())
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Command: "claude", WorkDir: "/tmp", Provider: "claude", ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetMetadataBatch(info.ID, map[string]string{"pin_awake": "true", "wait_hold": "true", "sleep_intent": "wait-hold"}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	b, _ := store.Get(info.ID)
	if b.Status != "closed" || b.Metadata["pin_awake"] != "" || b.Metadata["wait_hold"] != "" || b.Metadata["sleep_intent"] != "" {
		t.Fatalf("row = %s %v, want closed with its pin and holds cleared", b.Status, b.Metadata)
	}
}

// stopHookFake runs onStop as a runtime stops.
type stopHookFake struct {
	*runtime.Fake
	onStop func()
}

func (f stopHookFake) Stop(name string) error {
	f.onStop()
	return f.Fake.Stop(name)
}

// TestCloseRefusesANewIncarnation: an operator's close that a new
// incarnation overtook after its read closes nothing and says so (op.close).
func TestCloseRefusesANewIncarnation(t *testing.T) {
	store := beads.NewMemStore()
	sp := stopHookFake{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Command: "claude", WorkDir: "/tmp", Provider: "claude", ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sp.onStop = func() { _ = store.SetMetadata(info.ID, "instance_token", "a-new-one") }
	mgr = newTestManager(t, store, sp)
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); !errors.Is(err, ErrSessionCloseSuperseded) {
		t.Fatalf("Close = %v, want ErrSessionCloseSuperseded", err)
	}
	if b, _ := store.Get(info.ID); b.Status != "open" {
		t.Fatalf("status = %s, want the new incarnation's row open", b.Status)
	}
}

// TestCloseLandsPastAKillFence: an operator's close of a row a fresh `gc
// session kill` fence holds (a kill CLI that died mid-kill, or one racing the
// close) closes it, on both store kinds, as it did before CommitClose.
func TestCloseLandsPastAKillFence(t *testing.T) {
	for name, store := range map[string]beads.Store{"memstore": beads.NewMemStore(), "atomic": beads.NewAtomicCloseMemStore()} {
		mgr := newTestManager(t, store, runtime.NewFake())
		info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Command: "claude", WorkDir: "/tmp", Provider: "claude", ExtraMeta: map[string]string{"session_origin": "manual"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SetMetadataBatch(info.ID, map[string]string{"state": "asleep", "state_reason": KillPendingReason, "sleep_reason": "killed", "slept_at": time.Now().UTC().Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
			t.Fatalf("%s: Close under a kill fence = %v", name, err)
		}
		if b, _ := store.Get(info.ID); b.Status != "closed" {
			t.Fatalf("%s: status %s, want closed", name, b.Status)
		}
	}
}

// TestCloseRidesALifecycleWrite: an operator's close rests on the incarnation
// alone (op.close), so a heartbeat's held_until or a wake request written
// while it stops the runtime does not refuse it.
func TestCloseRidesALifecycleWrite(t *testing.T) {
	store := beads.NewMemStore()
	sp := stopHookFake{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Command: "claude", WorkDir: "/tmp", Provider: "claude", ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sp.onStop = func() {
		_ = store.SetMetadataBatch(info.ID, map[string]string{"held_until": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "wake_request": "explicit"})
	}
	mgr = newTestManager(t, store, sp)
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close over a lifecycle write = %v, want it to land", err)
	}
	if b, _ := store.Get(info.ID); b.Status != "closed" {
		t.Fatalf("status %s, want closed", b.Status)
	}
}

// TestManagerCloseStampsUsageCloseMarker: an operator close does not build its
// terminal patch from ClosePatch, so it merges the usage close marker itself;
// without it an operator-closed interval would never be accounted (#6672).
func TestManagerCloseStampsUsageCloseMarker(t *testing.T) {
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, runtime.NewFake())
	closeAt := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	mgr.clk = &clock.Fake{Time: closeAt}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Command: "codex", WorkDir: "/tmp", Provider: "codex", ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := mgr.Close(context.Background(), testActor(mgr, ActorOperator), info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed, err := store.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.Status != "closed" {
		t.Fatalf("status = %q, want closed", closed.Status)
	}
	if got := closed.Metadata["usage_close_pending"]; got != "true" {
		t.Errorf("usage_close_pending = %q, want true", got)
	}
	if got := closed.Metadata["usage_closed_at"]; got != closeAt.Format(time.RFC3339Nano) {
		t.Errorf("usage_closed_at = %q, want %q", got, closeAt.Format(time.RFC3339Nano))
	}
}

// seedSessionRecordedActive stores one open session bead recorded active over
// sp and returns its manager, the bead id and the runtime name.
func seedSessionRecordedActive(t *testing.T, sp runtime.Provider) (*Manager, string, string) {
	t.Helper()
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, sp)
	b, err := store.Create(beads.Bead{Type: BeadType, Labels: []string{LabelSession}, Metadata: map[string]string{
		"state": string(StateActive), "provider": "claude", "work_dir": "/tmp", "command": "claude --dangerously",
	}})
	if err != nil {
		t.Fatalf("Create bead: %v", err)
	}
	sessName := sessionNameFor(b.ID)
	if err := store.SetMetadata(b.ID, "session_name", sessName); err != nil {
		t.Fatalf("SetMetadata(session_name): %v", err)
	}
	return mgr, b.ID, sessName
}

// unobservedLivenessProvider cannot vouch for any session: IsRunning reads
// false and the error-aware liveness read fails with an observation error, as
// a tmux state cache past its stale TTL does.
type unobservedLivenessProvider struct {
	*runtime.Fake
	observed int
}

func (p *unobservedLivenessProvider) IsRunning(string) bool { return false }

func (p *unobservedLivenessProvider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	p.observed++
	return runtime.Liveness{}, fmt.Errorf("reading session %s's snapshot: %w", name, runtime.ErrRuntimeUnavailable)
}

// TestEnrichInfoReportsUnobservedRuntime pins the read-path half of
// SESSION-RUNTIME-009's rule for the Info projection: a session recorded
// active whose runtime cannot be observed is downgraded to asleep as today,
// but Info.Liveness says the runtime could not tell, and the overlay reads no
// attachment or activity for it.
func TestEnrichInfoReportsUnobservedRuntime(t *testing.T) {
	sp := &unobservedLivenessProvider{Fake: runtime.NewFake()}
	mgr, id, sessName := seedSessionRecordedActive(t, sp)

	info, err := mgr.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if info.Liveness != LivenessUnobserved {
		t.Errorf("Liveness = %q, want %q", info.Liveness, LivenessUnobserved)
	}
	if info.State != StateAsleep {
		t.Errorf("State = %q, want %q", info.State, StateAsleep)
	}
	if n := sp.CountCalls("IsAttached", sessName); n != 0 {
		t.Errorf("IsAttached calls = %d, want 0: an unobserved runtime gets no overlay read", n)
	}
	if n := sp.CountCalls("GetLastActivity", sessName); n != 0 {
		t.Errorf("GetLastActivity calls = %d, want 0: an unobserved runtime gets no overlay read", n)
	}
}

// runningProbeCountingProvider runs its sessions (IsRunning inherited from the
// embedded Fake) and counts error-aware liveness reads, so a code path that
// takes one on a vouched runtime is visible.
type runningProbeCountingProvider struct {
	*runtime.Fake
	probed int
}

func (p *runningProbeCountingProvider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	p.probed++
	return runtime.Liveness{}, fmt.Errorf("unexpected error-aware read for %s", name)
}

// TestEnrichInfoRunningRuntimeSkipsErrorAwareProbe pins the running arm of the
// liveness classification: a session recorded active whose provider's
// IsRunning vouches for it reads LivenessRunning, keeps its active state and
// its attachment/last-active overlay, and takes no error-aware liveness read
// on top of the vouch.
func TestEnrichInfoRunningRuntimeSkipsErrorAwareProbe(t *testing.T) {
	sp := &runningProbeCountingProvider{Fake: runtime.NewFake()}
	mgr, id, sessName := seedSessionRecordedActive(t, sp)
	activeAt := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	if err := sp.Start(context.Background(), sessName, runtime.Config{}); err != nil {
		t.Fatalf("start fake session: %v", err)
	}
	sp.SetAttached(sessName, true)
	sp.SetActivity(sessName, activeAt)

	info, err := mgr.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if info.Liveness != LivenessRunning {
		t.Errorf("Liveness = %q, want %q", info.Liveness, LivenessRunning)
	}
	if info.State != StateActive {
		t.Errorf("State = %q, want %q (a vouched runtime keeps active)", info.State, StateActive)
	}
	if !info.Attached || !info.LastActive.Equal(activeAt) {
		t.Errorf("Attached = %v, LastActive = %v, want true and %v from the provider", info.Attached, info.LastActive, activeAt)
	}
	if sp.probed != 0 {
		t.Errorf("ObserveLivenessWithError calls = %d, want 0: the IsRunning vouch takes no second read", sp.probed)
	}
}

// startedBetweenReadsProvider's fast IsRunning read is stale-false while its
// error-aware read sees the session running: the session started between the
// two reads.
type startedBetweenReadsProvider struct {
	*runtime.Fake
}

func (p *startedBetweenReadsProvider) IsRunning(string) bool { return false }

func (p *startedBetweenReadsProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	return runtime.Liveness{Running: true, Alive: true}, nil
}

// TestEnrichInfoSessionStartedBetweenReadsStaysActive pins the richer-read
// arm of the liveness classification: when the error-aware liveness read says
// the session is running after IsRunning said otherwise, the overlay trusts
// the richer read — LivenessRunning, the active state kept, and the
// attachment/last-active overlay applied.
func TestEnrichInfoSessionStartedBetweenReadsStaysActive(t *testing.T) {
	sp := &startedBetweenReadsProvider{Fake: runtime.NewFake()}
	mgr, id, sessName := seedSessionRecordedActive(t, sp)
	activeAt := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	sp.SetAttached(sessName, true)
	sp.SetActivity(sessName, activeAt)

	info, err := mgr.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if info.Liveness != LivenessRunning {
		t.Errorf("Liveness = %q, want %q", info.Liveness, LivenessRunning)
	}
	if info.State != StateActive {
		t.Errorf("State = %q, want %q (the richer read vouches for the runtime)", info.State, StateActive)
	}
	if !info.Attached || !info.LastActive.Equal(activeAt) {
		t.Errorf("Attached = %v, LastActive = %v, want true and %v from the overlay", info.Attached, info.LastActive, activeAt)
	}
}

// absenceReadBackend is a runtime backend whose IsRunning reads false for
// every session and whose liveness reads answer obs (with obsErr on the
// error-aware read) whatever runs, as a read that folds an observation failure
// into "not running" does: herdr's agent query, an exec pack's is-running
// without observe.v1. Its listing answers as scripted: listErr fails it,
// listsName names the session it is asked about, and listings, when set,
// counts the calls.
type absenceReadBackend struct {
	runtime.FullFake
	obs       runtime.Liveness
	obsErr    error
	listErr   error
	listsName bool
	listings  *int
}

func (absenceReadBackend) IsRunning(string) bool { return false }

func (b absenceReadBackend) ObserveLiveness(string, []string) runtime.Liveness { return b.obs }

func (b absenceReadBackend) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	return b.obs, b.obsErr
}

func (b absenceReadBackend) ListRunning(prefix string) ([]string, error) {
	if b.listings != nil {
		*b.listings++
	}
	if b.listErr != nil {
		return nil, b.listErr
	}
	if b.listsName {
		return []string{prefix}, nil
	}
	return nil, nil
}

// errListingFailed is a runtime listing that could not be read.
var errListingFailed = fmt.Errorf("listing sessions: %w", runtime.ErrRuntimeUnavailable)

// absenceReadProfile returns b as backend p over a fresh fake.
func absenceReadProfile(p runtime.Profile, b absenceReadBackend) runtime.Provider {
	b.FullFake = runtime.FullFake{Fake: runtime.NewFake()}
	return runtime.NewFakeProfile(p, b)
}

// seededAuto returns an auto provider over defaultSP and an idle ACP backend
// whose route table is seeded, so a session without an ACP route is known to
// be served by defaultSP.
func seededAuto(defaultSP runtime.Provider) runtime.Provider {
	sp := sessionauto.New(defaultSP, runtime.NewFakeProfile(runtime.ProfileACP, runtime.FullFake{Fake: runtime.NewFake()}))
	sp.SeedRoutes(nil)
	return sp
}

// TestEnrichInfoReportsNotRunningForObservedAbsence pins the observed-absence
// arm of the liveness classification: every way a provider confirms that a
// session recorded active is not running reads LivenessNotRunning, with the
// state downgrade to asleep unchanged. A routed leaf whose error-aware read
// reports its own failures (runtime.ReportsLivenessFailures: tmux, an exec
// pack with observe.v1, k8s, ssh, t3bridge) answers absence itself, so its
// listing is not read even when it would fail: k8s pays no apiserver LIST
// per row. A dead pane (Corpse) and an error wrapping ErrSessionNotFound
// alone are absences only an observation reports, even where the listing
// still names the pane. Without a known route, the absence counts once the
// provider's attested listing answers without error and without the session.
func TestEnrichInfoReportsNotRunningForObservedAbsence(t *testing.T) {
	cases := []struct {
		name         string
		sp           func(listings *int) runtime.Provider
		wantListings int
	}{
		{name: "tmux nil-error absence", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{listErr: errListingFailed, listings: n})
		}},
		{name: "exec with observe.v1 nil-error absence", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileExecV2, absenceReadBackend{listErr: errListingFailed, listings: n})
		}},
		{name: "k8s nil-error absence", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileK8s, absenceReadBackend{listErr: errListingFailed, listings: n})
		}},
		{name: "ssh nil-error absence", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileSSH, absenceReadBackend{listErr: errListingFailed, listings: n})
		}},
		{name: "t3bridge nil-error absence", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileT3Bridge, absenceReadBackend{listErr: errListingFailed, listings: n})
		}},
		{name: "auto routing to tmux", sp: func(n *int) runtime.Provider {
			return seededAuto(absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{listErr: errListingFailed, listings: n}))
		}},
		{name: "auto routing to ssh", sp: func(n *int) runtime.Provider {
			return seededAuto(absenceReadProfile(runtime.ProfileSSH, absenceReadBackend{listErr: errListingFailed, listings: n}))
		}},
		{name: "dead pane the listing still names", sp: func(n *int) runtime.Provider {
			// An unseeded auto route is a guess, so the routed tmux leaf does
			// not answer for itself; its listing names the corpse.
			return sessionauto.New(
				absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{obs: runtime.Liveness{Corpse: true}, listsName: true, listings: n}),
				runtime.NewFakeProfile(runtime.ProfileACP, runtime.FullFake{Fake: runtime.NewFake()}))
		}},
		{name: "session not found", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileK8s, absenceReadBackend{obsErr: fmt.Errorf("%w: gc-1", runtime.ErrSessionNotFound), listErr: errListingFailed, listings: n})
		}},
		{name: "auto guessing the tmux route, attested listing without the session", sp: func(n *int) runtime.Provider {
			// The guessed leaf does not answer for itself; both backends
			// attest their listings, so the merged listing decides.
			return sessionauto.New(
				absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{listings: n}),
				runtime.NewFakeProfile(runtime.ProfileACP, runtime.FullFake{Fake: runtime.NewFake()}))
		}, wantListings: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var listings int
			mgr, id, _ := seedSessionRecordedActive(t, tc.sp(&listings))
			info, err := mgr.Get(id)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if info.Liveness != LivenessNotRunning {
				t.Errorf("Liveness = %q, want %q", info.Liveness, LivenessNotRunning)
			}
			if info.State != StateAsleep {
				t.Errorf("State = %q, want %q", info.State, StateAsleep)
			}
			if listings != tc.wantListings {
				t.Errorf("ListRunning calls = %d, want %d", listings, tc.wantListings)
			}
		})
	}
}

// TestEnrichInfoReportsUnobservedForUnconfirmedAbsence pins the #5762 rule
// for runtimes whose liveness read cannot report its own failure: herdr
// folds a failed agent query into "not running", and an exec pack without
// observe.v1 answers with its is-running, so a nil-error not-running read
// from them is not an observed absence. Their listings prove none either
// (runtime.ListRunningAttested is false: herdr's omits a bound session whose
// agent or pane lookup failed while its agent list answered, and a pack's
// list-running lists nothing when unimplemented), so the row reads
// LivenessUnobserved, downgraded to asleep as before, and the listing is not
// read. The leaf an auto provider routes the session to decides, not the
// composite, whose own read claims to report failures, and only through a
// known route: before the route table is seeded the leaf is a guess, so the
// composite's attested listing decides, and one that fails or still names
// the session confirms nothing. A failure that a leaf reporting its failures
// reports stays unknown, and so does an error that wraps
// ErrRuntimeUnavailable even when it also wraps ErrSessionNotFound
// (SESSION-RUNTIME-009).
func TestEnrichInfoReportsUnobservedForUnconfirmedAbsence(t *testing.T) {
	cases := []struct {
		name         string
		sp           func(listings *int) runtime.Provider
		wantListings int
	}{
		{name: "herdr listing without the session", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileHerdr, absenceReadBackend{listings: n})
		}},
		{name: "exec without observe.v1 listing without the session", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileExec, absenceReadBackend{listings: n})
		}},
		{name: "auto routing to herdr listing without the session", sp: func(n *int) runtime.Provider {
			return seededAuto(absenceReadProfile(runtime.ProfileHerdr, absenceReadBackend{listings: n}))
		}},
		{name: "auto guessing the tmux route listing fails", sp: func(n *int) runtime.Provider {
			return sessionauto.New(
				absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{listErr: errListingFailed, listings: n}),
				runtime.NewFakeProfile(runtime.ProfileACP, runtime.FullFake{Fake: runtime.NewFake()}))
		}, wantListings: 1},
		{name: "auto guessing the tmux route listing still names the session", sp: func(n *int) runtime.Provider {
			return sessionauto.New(
				absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{listsName: true, listings: n}),
				runtime.NewFakeProfile(runtime.ProfileACP, runtime.FullFake{Fake: runtime.NewFake()}))
		}, wantListings: 1},
		{name: "ssh box unreachable", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileSSH, absenceReadBackend{obsErr: fmt.Errorf("ssh observe gc-1: %w", runtime.ErrRuntimeUnavailable), listings: n})
		}},
		{name: "not found and unavailable", sp: func(n *int) runtime.Provider {
			return absenceReadProfile(runtime.ProfileTmux, absenceReadBackend{
				obsErr: errors.Join(runtime.ErrSessionNotFound, runtime.ErrRuntimeUnavailable), listings: n,
			})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var listings int
			mgr, id, _ := seedSessionRecordedActive(t, tc.sp(&listings))
			info, err := mgr.Get(id)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if info.Liveness != LivenessUnobserved {
				t.Errorf("Liveness = %q, want %q: the runtime did not confirm the absence", info.Liveness, LivenessUnobserved)
			}
			if info.State != StateAsleep {
				t.Errorf("State = %q, want %q", info.State, StateAsleep)
			}
			if listings != tc.wantListings {
				t.Errorf("ListRunning calls = %d, want %d", listings, tc.wantListings)
			}
		})
	}
}

// TestEnrichInfoReadsALegacyExecPackOutageUnobserved pins #5762 on a real exec
// pack without observe.v1 whose backend cannot be read: its is-running fails,
// which the provider reads as "not running", and its listing cannot prove a
// box gone (an unimplemented list-running exits 2 and lists nothing, as can
// a backend it could not read), so a session recorded active reads
// LivenessUnobserved whatever list-running would answer, and reading it
// never runs list-running.
func TestEnrichInfoReadsALegacyExecPackOutageUnobserved(t *testing.T) {
	for _, c := range []struct{ name, listRunning string }{
		{"list-running unimplemented", "exit 2"},
		{"list-running lists nothing", "exit 0"},
		{"list-running fails", `echo "backend unreachable" >&2; exit 1`},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ops := filepath.Join(dir, "ops")
			script := filepath.Join(dir, "pack")
			body := fmt.Sprintf(`#!/bin/sh
echo "$1" >> %q
case "$1" in
  is-running) echo "backend unreachable" >&2; exit 1 ;;
  list-running) %s ;;
  *) exit 2 ;;
esac
`, ops, c.listRunning)
			if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			mgr, id, _ := seedSessionRecordedActive(t, sessionexec.NewSeamBacked(script))
			info, err := mgr.Get(id)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if info.Liveness != LivenessUnobserved {
				t.Errorf("Liveness = %q, want %q: the pack could not read its backend", info.Liveness, LivenessUnobserved)
			}
			if info.State != StateAsleep {
				t.Errorf("State = %q, want %q", info.State, StateAsleep)
			}
			ran, err := os.ReadFile(ops)
			if err != nil {
				t.Fatalf("reading the pack's op log: %v", err)
			}
			if !slices.Contains(strings.Fields(string(ran)), "is-running") {
				t.Errorf("pack ops = %q, want an is-running read", ran)
			}
			if slices.Contains(strings.Fields(string(ran)), "list-running") {
				t.Errorf("pack ops = %q, want no list-running: its listing cannot prove a box gone", ran)
			}
		})
	}
}

// handshakeRecoveringProvider is an exec pack that declares observe.v1 and
// whose failed handshake recovers while the error-aware liveness read runs.
// That read answers as the legacy is-running does, with a nil-error "not
// running" for a backend it could not read, and the recovery turns the
// capability on: from then on LivenessReadsFresh and the listing's
// attestation read true. The listing fails, since the backend still cannot
// be read.
type handshakeRecoveringProvider struct {
	*runtime.Fake
	ready    bool
	listings int
}

func (p *handshakeRecoveringProvider) IsRunning(string) bool { return false }

func (p *handshakeRecoveringProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	p.ready = true
	return runtime.Liveness{}, nil
}

func (p *handshakeRecoveringProvider) LivenessReadsFresh() bool { return p.ready }

func (p *handshakeRecoveringProvider) ListRunningComplete() bool { return p.ready }

func (p *handshakeRecoveringProvider) ListRunning(string) ([]string, error) {
	p.listings++
	return nil, errListingFailed
}

// TestEnrichInfoReadsTheLeafCapabilityBeforeTheRead pins the order of
// SESSION-RUNTIME-041's leaf rule: whether the routed leaf reports its read
// failures is read before the error-aware read it would vouch for. An exec
// pack's capability turns on when its failed handshake recovers, which can
// happen while that read runs, and the read was then the legacy is-running,
// so its nil-error "not running" is not an observed absence. Read before the
// read, the capability does not vouch for it; the pack's listing, attested
// by then, decides, and it fails, so the row reads LivenessUnobserved.
func TestEnrichInfoReadsTheLeafCapabilityBeforeTheRead(t *testing.T) {
	sp := &handshakeRecoveringProvider{Fake: runtime.NewFake()}
	mgr, id, _ := seedSessionRecordedActive(t, sp)

	info, err := mgr.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if info.Liveness != LivenessUnobserved {
		t.Errorf("Liveness = %q, want %q: the capability turned on during the read it would vouch for", info.Liveness, LivenessUnobserved)
	}
	if info.State != StateAsleep {
		t.Errorf("State = %q, want %q", info.State, StateAsleep)
	}
	if sp.listings != 1 {
		t.Errorf("ListRunning calls = %d, want 1: the listing, attested once the handshake recovered, decides", sp.listings)
	}
}

// TestEnrichInfoLeavesLivenessEmptyWhenNotChecked pins the "not checked" zero
// value: rows not recorded active, closed rows and a nil provider get an empty
// Liveness and no error-aware liveness read.
func TestEnrichInfoLeavesLivenessEmptyWhenNotChecked(t *testing.T) {
	store := beads.NewMemStore()
	sp := &runningProbeCountingProvider{Fake: runtime.NewFake()}
	mgr := newTestManager(t, store, sp)
	for _, state := range []string{"asleep", "suspended"} {
		b, err := store.Create(beads.Bead{
			Title:  "liveness s-" + state,
			Type:   BeadType,
			Labels: []string{LabelSession},
			Metadata: map[string]string{
				"template":     "helper",
				"state":        state,
				"session_name": "s-" + state,
			},
		})
		if err != nil {
			t.Fatalf("Create session %q: %v", state, err)
		}
		got, err := mgr.Get(b.ID)
		if err != nil {
			t.Fatalf("Get %s: %v", state, err)
		}
		if got.Liveness != "" {
			t.Errorf("%s row: Liveness = %q, want empty", state, got.Liveness)
		}
	}
	closed := mgr.EnrichInfo(Info{ID: "s-closed", SessionName: "s-closed", State: StateActive, Closed: true})
	if closed.Liveness != "" {
		t.Errorf("closed row: Liveness = %q, want empty", closed.Liveness)
	}
	if sp.probed != 0 {
		t.Errorf("ObserveLivenessWithError called %d times for rows not checked, want 0", sp.probed)
	}
	noProvider := newTestManager(t, beads.NewMemStore(), nil)
	if got := noProvider.EnrichInfo(Info{ID: "s-nil", SessionName: "s-nil", State: StateActive}); got.Liveness != "" {
		t.Errorf("nil provider: Liveness = %q, want empty", got.Liveness)
	}
}
