package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
	"github.com/gastownhall/gascity/internal/sessionlog"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gastownhall/gascity/internal/worker"
)

type failingMetadataBatchStore struct {
	*beads.MemStore
	failBatch bool
}

func (s *failingMetadataBatchStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if s.failBatch {
		return errors.New("batch failed")
	}
	return s.MemStore.SetMetadataBatch(id, kvs)
}

// Tx overrides the promoted *beads.MemStore.Tx so callbacks observe the
// injected batch failure. Without this override, the embedded MemStore.Tx
// passes the raw *MemStore (not s) into fn, silently bypassing failBatch
// for any write routed through store.Tx(...).
func (s *failingMetadataBatchStore) Tx(_ string, fn func(beads.Tx) error) error {
	return fn(s)
}

// failingFencedMetadataStore is failingMetadataBatchStore on the conditional
// path: stamped auto (startCommitWriteArms), it fails the fenced metadata
// write too, so the injected failure fires on whichever arm a write takes.
type failingFencedMetadataStore struct{ *failingMetadataBatchStore }

func (s failingFencedMetadataStore) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	if s.failBatch && len(opts.Metadata) > 0 {
		return errors.New("fenced batch failed")
	}
	return s.MemStore.UpdateIfMatch(id, expectedRevision, opts)
}

// Tx hands fn the wrapper, as failingMetadataBatchStore.Tx does.
func (s failingFencedMetadataStore) Tx(_ string, fn func(beads.Tx) error) error { return fn(s) }

// startCommitWriteArms are the two arms a session metadata write takes over a
// store whose metadata batches fail: the unconditional batch (conditional
// writes off), and the fenced write (auto over a store that fences, which
// the default reaches since mc-dpo2b). Each builds the store; arm, called
// once the rows are seeded, selects the arm.
func startCommitWriteArms() map[string]func() (store beads.Store, arm func(*testing.T)) {
	return map[string]func() (beads.Store, func(*testing.T)){
		"unconditional": func() (beads.Store, func(*testing.T)) {
			return &failingMetadataBatchStore{MemStore: beads.NewMemStore(), failBatch: true}, func(*testing.T) {}
		},
		"conditional": func() (beads.Store, func(*testing.T)) {
			inner := &failingMetadataBatchStore{MemStore: beads.NewMemStore(), failBatch: true}
			store := failingFencedMetadataStore{inner}
			return store, func(t *testing.T) {
				t.Helper()
				if err := beads.StampOpenedStore(inner.MemStore, "MemStore", gate.Auto, false, nil, nil); err != nil {
					t.Fatalf("stamp: %v", err)
				}
				if w, _, err := beads.ResolveConditionalWriter(store); w == nil || err != nil {
					t.Fatalf("the conditional arm is not active: writer %T, err %v", w, err)
				}
			}
		},
	}
}

type failNthMetadataBatchStore struct {
	*beads.MemStore
	failOn int
	calls  int
}

func (s *failNthMetadataBatchStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.calls++
	if s.calls == s.failOn {
		return errors.New("batch failed")
	}
	return s.MemStore.SetMetadataBatch(id, kvs)
}

// failPostCloseSessionNameStore models a non-atomic Store.Tx backend
// (FileStore, or BdStore whose apply() splits the callback into separate bd
// writes) that fails ONLY the post-close session_name clear. The pre-close
// last_woke_at clear and the failed-create Close persist first, so the bead is
// genuinely left closed when the post-close SetMetadataBatch fails — the exact
// partial-close window rollbackPendingCreateClears must still clean up after.
type failPostCloseSessionNameStore struct {
	*beads.MemStore
}

func (s *failPostCloseSessionNameStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if _, ok := kvs["session_name"]; ok {
		return errors.New("post-close session_name batch failed")
	}
	return s.MemStore.SetMetadataBatch(id, kvs)
}

// Tx passes s (the wrapper) into the callback so the injected post-close
// failure is observed inside the Tx; the embedded MemStore.Tx would bind the
// raw store and bypass the override.
func (s *failPostCloseSessionNameStore) Tx(_ string, fn func(beads.Tx) error) error {
	return fn(s)
}

type failSetMetadataStore struct {
	*beads.MemStore
	failKey string
}

func (s *failSetMetadataStore) SetMetadata(id, key, value string) error {
	if key == s.failKey {
		return fmt.Errorf("set metadata %s failed", key)
	}
	return s.MemStore.SetMetadata(id, key, value)
}

type taskWorkDirLiveListCountingStore struct {
	beads.Store
	liveInProgressAssigneeLists int
}

func (s *taskWorkDirLiveListCountingStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Live && query.Status == "in_progress" && query.Assignee != "" {
		s.liveInProgressAssigneeLists++
	}
	return s.Store.List(query)
}

type panicMetadataBatchStore struct {
	*beads.MemStore
}

func (s *panicMetadataBatchStore) SetMetadataBatch(string, map[string]string) error {
	panic("metadata batch panic")
}

func TestSessionDemandSpawnEnv(t *testing.T) {
	env := sessionDemandSpawnEnv(sessionpkg.Info{
		TriggerBeadID:       "gp-59q",
		TriggerBeadStoreRef: "rig:gascity-packs",
	})
	if want := map[string]string{"GC_SPAWN_ORIGIN": "demand"}; !maps.Equal(env, want) {
		t.Fatalf("stamped env = %v, want only %v", env, want)
	}
	if env := sessionDemandSpawnEnv(sessionpkg.Info{TriggerBeadStoreRef: "rig:gascity-packs"}); env != nil {
		t.Fatalf("unstamped env = %v, want nil", env)
	}
}

// assertEnvWithholds fails unless env withholds each key: present and empty,
// never absent. A session env is an overlay on the environment the session
// already inherits, so an absent key lets the controller's own copy through.
func assertEnvWithholds(t *testing.T, label string, env map[string]string, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if value, ok := env[key]; !ok || value != "" {
			t.Errorf("%s: %s = (%q, present=%v), want withheld (present and empty)", label, key, value, ok)
		}
	}
}

// assertEnvWithholdsTriggerIDs fails unless env withholds every trigger id
// key and gives no GC_TRIGGER_* key a value: a session shell never learns a
// trigger id (gastownhall/gascity#5738).
func assertEnvWithholdsTriggerIDs(t *testing.T, label string, env map[string]string) {
	t.Helper()
	assertEnvWithholds(t, label, env, "GC_TRIGGER_BEAD_ID", "GC_TRIGGER_WORK_BEAD_ID", "GC_TRIGGER_BEAD_STORE_REF", "GC_TRIGGER_WORK_STORE_REF")
	for key, value := range env {
		if strings.HasPrefix(key, "GC_TRIGGER_") && value != "" {
			t.Errorf("%s: %s = %q, want no GC_TRIGGER_* value", label, key, value)
		}
	}
}

// setControllerDemandSpawnEnv gives this process, the controller, the
// demand-spawn keys of an agent pane it was started from, so a session env
// that omits a key rather than withholding it inherits a foreign value.
func setControllerDemandSpawnEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GC_SPAWN_ORIGIN", demandSpawnOriginValue)
	for _, key := range []string{"GC_TRIGGER_BEAD_ID", "GC_TRIGGER_WORK_BEAD_ID", "GC_TRIGGER_BEAD_STORE_REF", "GC_TRIGGER_WORK_STORE_REF"} {
		t.Setenv(key, "ga-foreign")
	}
}

type getErrorStore struct {
	*beads.MemStore
}

func (s *getErrorStore) Get(string) (beads.Bead, error) {
	return beads.Bead{}, fmt.Errorf("get failed")
}

type gatedStartProvider struct {
	*runtime.Fake
	mu            sync.Mutex
	inFlight      int
	maxInFlight   int
	started       []string
	startSignals  chan string
	releaseByName map[string]chan struct{}
}

func newGatedStartProvider() *gatedStartProvider {
	return &gatedStartProvider{
		Fake:          runtime.NewFake(),
		startSignals:  make(chan string, 32),
		releaseByName: make(map[string]chan struct{}),
	}
}

func (p *gatedStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	p.mu.Lock()
	p.inFlight++
	if p.inFlight > p.maxInFlight {
		p.maxInFlight = p.inFlight
	}
	p.started = append(p.started, name)
	ch := p.releaseByName[name]
	if ch == nil {
		ch = make(chan struct{})
		p.releaseByName[name] = ch
	}
	p.mu.Unlock()

	p.startSignals <- name

	select {
	case <-ch:
	case <-ctx.Done():
		p.mu.Lock()
		p.inFlight--
		p.mu.Unlock()
		return ctx.Err()
	}

	err := p.Fake.Start(ctx, name, cfg)
	p.mu.Lock()
	p.inFlight--
	p.mu.Unlock()
	return err
}

func (p *gatedStartProvider) release(name string) {
	p.mu.Lock()
	ch := p.releaseByName[name]
	p.mu.Unlock()
	if ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
}

func (p *gatedStartProvider) waitForStarts(t *testing.T, n int) []string {
	t.Helper()
	var names []string
	timeout := time.After(hangBudget)
	for len(names) < n {
		select {
		case name := <-p.startSignals:
			names = append(names, name)
		case <-timeout:
			t.Fatalf("timed out waiting for %d starts, got %v", n, names)
		}
	}
	return names
}

func (p *gatedStartProvider) ensureNoFurtherStart(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case name := <-p.startSignals:
		t.Fatalf("unexpected extra start signal: %s", name)
	case <-time.After(wait):
	}
}

// TestGatedStartProviderWaitForStartsSurvivesDelayPastOldFixedDeadline proves
// waitForStarts watches for hangBudget, not a fixed deadline: a start signal
// arriving after the old 3s literal (but well inside hangBudget) must still
// be observed rather than reported as a timeout.
func TestGatedStartProviderWaitForStartsSurvivesDelayPastOldFixedDeadline(t *testing.T) {
	t.Parallel()

	const oldFixedDeadline = 3 * time.Second
	if hangBudget <= oldFixedDeadline {
		t.Fatalf("hangBudget = %s, want > %s (the fixed deadline this helper replaced)", hangBudget, oldFixedDeadline)
	}

	p := newGatedStartProvider()
	go func() {
		<-time.After(oldFixedDeadline + time.Second)
		p.startSignals <- "late-start"
	}()

	got := p.waitForStarts(t, 1)
	if len(got) != 1 || got[0] != "late-start" {
		t.Fatalf("waitForStarts = %v, want [late-start]", got)
	}
}

type shutdownWaitProvider struct {
	*gatedStartProvider
	listCalled chan struct{}
	listOnce   sync.Once
}

func newShutdownWaitProvider() *shutdownWaitProvider {
	return &shutdownWaitProvider{
		gatedStartProvider: newGatedStartProvider(),
		listCalled:         make(chan struct{}),
	}
}

func (p *shutdownWaitProvider) ListRunning(prefix string) ([]string, error) {
	p.listOnce.Do(func() { close(p.listCalled) })
	return p.Fake.ListRunning(prefix)
}

// lateAsyncStartListProvider holds an async start open across the shutdown's
// first stop snapshot: its first ListRunning releases the gated start and waits
// for the runtime to come up, then returns the pre-start snapshot, so only a
// forced shutdown's SECOND ListRunning (the late relist) sees the runtime.
//
// With a readRow, its Start runs to its end through a canceled context, as a
// provider's Start that is launching the runtime does, and rowAtStop reports
// the row as the runtime's first stop found it.
type lateAsyncStartListProvider struct {
	*gatedStartProvider
	listCalls int
	readRow   func() map[string]string
	stopSeen  bool
	stopRow   map[string]string
}

func newLateAsyncStartListProvider(readRow func() map[string]string) *lateAsyncStartListProvider {
	return &lateAsyncStartListProvider{
		gatedStartProvider: newGatedStartProvider(),
		readRow:            readRow,
	}
}

func (p *lateAsyncStartListProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.readRow != nil {
		ctx = context.WithoutCancel(ctx)
	}
	return p.gatedStartProvider.Start(ctx, name, cfg)
}

func (p *lateAsyncStartListProvider) Stop(name string) error {
	if p.readRow != nil && name == "worker" {
		p.mu.Lock()
		first := !p.stopSeen
		p.stopSeen = true
		p.mu.Unlock()
		if first {
			row := p.readRow()
			p.mu.Lock()
			p.stopRow = row
			p.mu.Unlock()
		}
	}
	return p.gatedStartProvider.Stop(name)
}

// rowAtStop is the row as the runtime's first stop found it, and whether the
// runtime was stopped at all.
func (p *lateAsyncStartListProvider) rowAtStop() (map[string]string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopRow, p.stopSeen
}

func (p *lateAsyncStartListProvider) ListRunning(prefix string) ([]string, error) {
	p.mu.Lock()
	p.listCalls++
	call := p.listCalls
	p.mu.Unlock()

	running, err := p.Fake.ListRunning(prefix)
	if call == 1 {
		p.release("worker")
		deadline := time.Now().Add(2 * time.Second)
		for !p.IsRunning("worker") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	return running, err
}

func creatingMeta(meta map[string]string) map[string]string {
	cp := make(map[string]string, len(meta)+1)
	for key, value := range meta {
		cp[key] = value
	}
	cp["state"] = "creating"
	return cp
}

type gatedStopProvider struct {
	*runtime.Fake
	mu            sync.Mutex
	inFlight      int
	maxInFlight   int
	stopSignals   chan string
	interrupts    chan string
	releaseByName map[string]chan struct{}
	releaseInt    map[string]chan struct{}
}

func newGatedStopProvider() *gatedStopProvider {
	return &gatedStopProvider{
		Fake:          runtime.NewFake(),
		stopSignals:   make(chan string, 32),
		interrupts:    make(chan string, 32),
		releaseByName: make(map[string]chan struct{}),
		releaseInt:    make(map[string]chan struct{}),
	}
}

func (p *gatedStopProvider) Stop(name string) error {
	p.mu.Lock()
	p.inFlight++
	if p.inFlight > p.maxInFlight {
		p.maxInFlight = p.inFlight
	}
	ch := p.releaseByName[name]
	if ch == nil {
		ch = make(chan struct{})
		p.releaseByName[name] = ch
	}
	p.mu.Unlock()

	p.stopSignals <- name
	<-ch

	err := p.Fake.Stop(name)
	p.mu.Lock()
	p.inFlight--
	p.mu.Unlock()
	return err
}

func (p *gatedStopProvider) Interrupt(name string) error {
	p.mu.Lock()
	ch := p.releaseInt[name]
	if ch == nil {
		ch = make(chan struct{})
		p.releaseInt[name] = ch
	}
	p.mu.Unlock()

	p.interrupts <- name
	<-ch
	return p.Fake.Interrupt(name)
}

func (p *gatedStopProvider) release(name string) {
	p.mu.Lock()
	ch := p.releaseByName[name]
	p.mu.Unlock()
	if ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
}

func (p *gatedStopProvider) releaseInterrupt(name string) {
	p.mu.Lock()
	ch := p.releaseInt[name]
	p.mu.Unlock()
	if ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
}

func (p *gatedStopProvider) waitForStops(t *testing.T, n int) []string {
	t.Helper()
	var names []string
	timeout := time.After(hangBudget)
	for len(names) < n {
		select {
		case name := <-p.stopSignals:
			names = append(names, name)
		case <-timeout:
			t.Fatalf("timed out waiting for %d stops, got %v", n, names)
		}
	}
	return names
}

func (p *gatedStopProvider) ensureNoFurtherStop(t *testing.T) {
	t.Helper()
	select {
	case name := <-p.stopSignals:
		t.Fatalf("unexpected extra stop signal: %s", name)
	case <-time.After(150 * time.Millisecond):
	}
}

func (p *gatedStopProvider) waitForInterrupts(t *testing.T, n int) []string {
	t.Helper()
	var names []string
	timeout := time.After(hangBudget)
	for len(names) < n {
		select {
		case name := <-p.interrupts:
			names = append(names, name)
		case <-timeout:
			t.Fatalf("timed out waiting for %d interrupts, got %v", n, names)
		}
	}
	return names
}

func (p *gatedStopProvider) ensureNoFurtherInterrupt(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case name := <-p.interrupts:
		t.Fatalf("unexpected extra interrupt signal: %s", name)
	case <-time.After(wait):
	}
}

type interruptExitProvider struct {
	*runtime.Fake
}

func (p *interruptExitProvider) Interrupt(name string) error {
	if err := p.Fake.Interrupt(name); err != nil {
		return err
	}
	return p.Stop(name)
}

type staleIsRunningAfterInterruptProvider struct {
	*runtime.Fake
	mu          sync.Mutex
	interrupted map[string]bool
}

func newStaleIsRunningAfterInterruptProvider() *staleIsRunningAfterInterruptProvider {
	return &staleIsRunningAfterInterruptProvider{
		Fake:        runtime.NewFake(),
		interrupted: make(map[string]bool),
	}
}

func (p *staleIsRunningAfterInterruptProvider) Interrupt(name string) error {
	p.mu.Lock()
	p.interrupted[name] = true
	p.mu.Unlock()
	return p.Fake.Interrupt(name)
}

func (p *staleIsRunningAfterInterruptProvider) IsRunning(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.interrupted[name] {
		return false
	}
	return p.Fake.IsRunning(name)
}

type exitedArtifactAfterInterruptProvider struct {
	*runtime.Fake
	mu                     sync.Mutex
	exited                 map[string]bool
	stopCalls              map[string]int
	keepRunningOnInterrupt map[string]bool
	listExited             bool
	listErr                error
}

func newExitedArtifactAfterInterruptProvider() *exitedArtifactAfterInterruptProvider {
	return &exitedArtifactAfterInterruptProvider{
		Fake:                   runtime.NewFake(),
		exited:                 make(map[string]bool),
		stopCalls:              make(map[string]int),
		keepRunningOnInterrupt: make(map[string]bool),
	}
}

func (p *exitedArtifactAfterInterruptProvider) markExited(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.exited[name] = true
}

func (p *exitedArtifactAfterInterruptProvider) Interrupt(name string) error {
	if err := p.Fake.Interrupt(name); err != nil {
		return err
	}
	p.mu.Lock()
	keepRunning := p.keepRunningOnInterrupt[name]
	p.mu.Unlock()
	if keepRunning {
		return nil
	}
	p.markExited(name)
	return nil
}

func (p *exitedArtifactAfterInterruptProvider) IsRunning(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exited[name] {
		return false
	}
	return p.Fake.IsRunning(name)
}

func (p *exitedArtifactAfterInterruptProvider) ListRunning(prefix string) ([]string, error) {
	names, err := p.Fake.ListRunning(prefix)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	filtered := names[:0]
	for _, name := range names {
		if p.listExited || !p.exited[name] {
			filtered = append(filtered, name)
		}
	}
	return filtered, p.listErr
}

func (p *exitedArtifactAfterInterruptProvider) Stop(name string) error {
	p.mu.Lock()
	p.stopCalls[name]++
	p.mu.Unlock()
	return p.Fake.Stop(name)
}

type dropDependencyAfterNStartsProvider struct {
	*runtime.Fake
	mu        sync.Mutex
	starts    int
	dropAfter int
	depName   string
}

func (p *dropDependencyAfterNStartsProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	p.mu.Lock()
	p.starts++
	shouldDrop := p.starts == p.dropAfter
	p.mu.Unlock()
	if shouldDrop {
		_ = p.Stop(p.depName)
	}
	return nil
}

func (p *dropDependencyAfterNStartsProvider) waitForStarts(t *testing.T, want int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		p.mu.Lock()
		got := p.starts
		p.mu.Unlock()
		if got >= want {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %d starts, got %d", want, got)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

type panicStartProvider struct {
	*runtime.Fake
}

func (p *panicStartProvider) Start(context.Context, string, runtime.Config) error {
	panic("boom")
}

type multilineStopProvider struct {
	*runtime.Fake
}

func (p *multilineStopProvider) Stop(string) error {
	return fmt.Errorf("boom\nstack line")
}

func containsAll(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]int)
	for _, name := range got {
		seen[name]++
	}
	for _, name := range want {
		if seen[name] == 0 {
			return false
		}
		seen[name]--
	}
	return true
}

func TestReconcileSessionBeads_StartsIndependentWaveInParallelBeforeDependentWave(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"db", "cache"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
			{Name: "cache"},
		},
	}
	store := beads.NewMemStore()
	sp := newGatedStartProvider()
	rec := events.Discard
	clk := &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)}
	desired := map[string]TemplateParams{
		"db":     {Command: "db", SessionName: "db", TemplateName: "db"},
		"cache":  {Command: "cache", SessionName: "cache", TemplateName: "cache"},
		"worker": {Command: "worker", SessionName: "worker", TemplateName: "worker"},
	}
	db := makeBead("db-id", creatingMeta(map[string]string{
		"session_name": "db", "template": "db", "generation": "1", "instance_token": "tok-db",
	}))
	cache := makeBead("cache-id", creatingMeta(map[string]string{
		"session_name": "cache", "template": "cache", "generation": "1", "instance_token": "tok-cache",
	}))
	worker := makeBead("worker-id", creatingMeta(map[string]string{
		"session_name": "worker", "template": "worker", "generation": "1", "instance_token": "tok-worker",
	}))
	for _, bead := range []beads.Bead{db, cache, worker} {
		if _, err := store.Create(beads.Bead{
			ID:       bead.ID,
			Title:    bead.Metadata["session_name"],
			Type:     sessionBeadType,
			Labels:   []string{sessionBeadLabel},
			Metadata: bead.Metadata,
		}); err != nil {
			t.Fatal(err)
		}
	}
	sessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		done <- reconcileSessionBeadsAtPath(
			context.Background(), t.TempDir(), sessions, desired, configuredSessionNames(cfg, "", store),
			cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"db": 1, "cache": 1, "worker": 1}, false, nil, "",
			nil, clk, rec, 5*time.Second, 0, ioDiscard{}, ioDiscard{},
		)
	}()

	firstWave := sp.waitForStarts(t, 2)
	if !containsAll(firstWave, "db", "cache") {
		t.Fatalf("first wave = %v, want db+cache", firstWave)
	}
	sp.ensureNoFurtherStart(t, 150*time.Millisecond)
	sp.release("db")
	sp.release("cache")

	secondWave := sp.waitForStarts(t, 1)
	if !containsAll(secondWave, "worker") {
		t.Fatalf("second wave = %v, want worker", secondWave)
	}
	sp.release("worker")

	var woken int
	awaitCond(t, func() bool {
		select {
		case woken = <-done:
			return true
		default:
			return false
		}
	}, "reconcile finishing")
	if woken != 3 {
		t.Fatalf("woken = %d, want 3", woken)
	}

	if sp.maxInFlight != 2 {
		t.Fatalf("max in-flight starts = %d, want 2", sp.maxInFlight)
	}
}

func TestReconcileSessionBeads_FailedDependencyBlocksDependentButNotSibling(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
			{Name: "cache"},
		},
	}
	env.addDesired("worker", "worker", false)
	env.addDesired("db", "db", false)
	env.addDesired("cache", "cache", false)
	env.sp.StartErrors["db"] = context.DeadlineExceeded

	woken := env.reconcile([]beads.Bead{
		func() beads.Bead {
			b := env.createSessionBead("worker", "worker")
			env.markSessionCreating(&b)
			return b
		}(),
		func() beads.Bead { b := env.createSessionBead("db", "db"); env.markSessionCreating(&b); return b }(),
		func() beads.Bead { b := env.createSessionBead("cache", "cache"); env.markSessionCreating(&b); return b }(),
	})

	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}
	if env.sp.IsRunning("worker") {
		t.Fatal("worker should not be running when db failed to start")
	}
	if !env.sp.IsRunning("cache") {
		t.Fatal("cache should still start despite db failure")
	}
}

func TestPrepareStartCandidateRepairsConcretePoolTemplateWorkDir(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "repos", "aot-mobile")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		template      = "aot-mobile/gastown.polecat"
		concreteAlias = "aot-mobile/gastown.capable"
		sessionName   = "capable-session"
	)
	templateWorkDir := filepath.Join(cityPath, ".gc", "worktrees", "aot-mobile", "polecats", "gastown.polecat")
	concreteWorkDir := filepath.Join(cityPath, ".gc", "worktrees", "aot-mobile", "polecats", "gastown.capable")
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  concreteAlias,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:" + concreteAlias},
		Metadata: map[string]string{
			"template":                        template,
			"agent_name":                      concreteAlias,
			"alias":                           concreteAlias,
			"session_name":                    sessionName,
			"session_origin":                  "ephemeral",
			"pool_slot":                       "1",
			poolManagedMetadataKey:            boolMetadata(true),
			"state":                           string(sessionpkg.StateStartPending),
			beadmeta.WorkDirMetadataKey:       templateWorkDir,
			beadmeta.LegacyWorkDirMetadataKey: templateWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "aot"},
		Rigs:      []config.Rig{{Name: "aot-mobile", Path: rigPath}},
		Agents: []config.Agent{{
			Name:          "gastown.polecat",
			Dir:           "aot-mobile",
			Provider:      "test-agent",
			StartCommand:  "true",
			WorkDir:       ".gc/worktrees/{{.Rig}}/polecats/{{.AgentBase}}",
			NamepoolNames: []string{"gastown.capable", "gastown.furiosa"},
		}},
	}

	prepared, err := prepareStartCandidateForCity(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: template,
			InstanceName: concreteAlias,
			SessionName:  sessionName,
			WorkDir:      concreteWorkDir,
		},
	}, cityPath, "aot", cfg, nil, store, &clock.Fake{Time: time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)}, io.Discard, nil, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepareStartCandidateForCity: %v", err)
	}
	if prepared.cfg.WorkDir != concreteWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want concrete alias work_dir %q", prepared.cfg.WorkDir, concreteWorkDir)
	}
	persisted, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := persisted.Metadata[beadmeta.WorkDirMetadataKey]; got != concreteWorkDir {
		t.Fatalf("gc.work_dir = %q, want %q", got, concreteWorkDir)
	}
	if got := persisted.Metadata[beadmeta.LegacyWorkDirMetadataKey]; got != concreteWorkDir {
		t.Fatalf("work_dir = %q, want %q", got, concreteWorkDir)
	}
}

// TestPrepareStartCandidateRepairsConcretePoolTemplateWorkDir_SymlinkedCityPath
// is the symlink twin of the repair test above: the stale template work_dir is
// stamped on the bead through a symlinked spelling of the city path, so a
// lexical filepath.Clean comparison would miss it and the repair would
// silently no-op. Worktree roots reached through a symlink are exactly where
// this fix has to hold.
func TestPrepareStartCandidateRepairsConcretePoolTemplateWorkDir_SymlinkedCityPath(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("symlinked city paths are not exercised on Windows")
	}
	root := t.TempDir()
	cityPath := filepath.Join(root, "city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	linkedCityPath := filepath.Join(root, "city-link")
	if err := os.Symlink(cityPath, linkedCityPath); err != nil {
		t.Skipf("symlink unsupported here: %v", err)
	}
	rigPath := filepath.Join(cityPath, "repos", "aot-mobile")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		template      = "aot-mobile/gastown.polecat"
		concreteAlias = "aot-mobile/gastown.capable"
		sessionName   = "capable-session"
	)
	linkedTemplateWorkDir := filepath.Join(linkedCityPath, ".gc", "worktrees", "aot-mobile", "polecats", "gastown.polecat")
	concreteWorkDir := filepath.Join(cityPath, ".gc", "worktrees", "aot-mobile", "polecats", "gastown.capable")
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  concreteAlias,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:" + concreteAlias},
		Metadata: map[string]string{
			"template":                        template,
			"agent_name":                      concreteAlias,
			"alias":                           concreteAlias,
			"session_name":                    sessionName,
			"session_origin":                  "ephemeral",
			"pool_slot":                       "1",
			poolManagedMetadataKey:            boolMetadata(true),
			"state":                           string(sessionpkg.StateStartPending),
			beadmeta.WorkDirMetadataKey:       linkedTemplateWorkDir,
			beadmeta.LegacyWorkDirMetadataKey: linkedTemplateWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "aot"},
		Rigs:      []config.Rig{{Name: "aot-mobile", Path: rigPath}},
		Agents: []config.Agent{{
			Name:          "gastown.polecat",
			Dir:           "aot-mobile",
			Provider:      "test-agent",
			StartCommand:  "true",
			WorkDir:       ".gc/worktrees/{{.Rig}}/polecats/{{.AgentBase}}",
			NamepoolNames: []string{"gastown.capable", "gastown.furiosa"},
		}},
	}

	prepared, err := prepareStartCandidateForCity(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: template,
			InstanceName: concreteAlias,
			SessionName:  sessionName,
			WorkDir:      concreteWorkDir,
		},
	}, cityPath, "aot", cfg, nil, store, &clock.Fake{Time: time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)}, io.Discard, nil, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepareStartCandidateForCity: %v", err)
	}
	if prepared.cfg.WorkDir != concreteWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want concrete alias work_dir %q", prepared.cfg.WorkDir, concreteWorkDir)
	}
	persisted, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := persisted.Metadata[beadmeta.WorkDirMetadataKey]; got != concreteWorkDir {
		t.Fatalf("gc.work_dir = %q, want %q", got, concreteWorkDir)
	}
	if got := persisted.Metadata[beadmeta.LegacyWorkDirMetadataKey]; got != concreteWorkDir {
		t.Fatalf("work_dir = %q, want %q", got, concreteWorkDir)
	}
}

func TestBuildPreparedStartRejectsConcretePoolTemplateWorkDir(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "repos", "aot-mobile")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		template      = "aot-mobile/gastown.polecat"
		concreteAlias = "aot-mobile/gastown.capable"
		sessionName   = "capable-session"
	)
	templateWorkDir := filepath.Join(cityPath, ".gc", "worktrees", "aot-mobile", "polecats", "gastown.polecat")
	concreteWorkDir := filepath.Join(cityPath, ".gc", "worktrees", "aot-mobile", "polecats", "gastown.capable")
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  concreteAlias,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:" + concreteAlias},
		Metadata: map[string]string{
			"template":                        template,
			"agent_name":                      concreteAlias,
			"alias":                           concreteAlias,
			"session_name":                    sessionName,
			"session_origin":                  "ephemeral",
			"pool_slot":                       "1",
			poolManagedMetadataKey:            boolMetadata(true),
			"state":                           string(sessionpkg.StateStartPending),
			beadmeta.WorkDirMetadataKey:       concreteWorkDir,
			beadmeta.LegacyWorkDirMetadataKey: concreteWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "aot"},
		Rigs:      []config.Rig{{Name: "aot-mobile", Path: rigPath}},
		Agents: []config.Agent{{
			Name:          "gastown.polecat",
			Dir:           "aot-mobile",
			Provider:      "test-agent",
			StartCommand:  "true",
			WorkDir:       ".gc/worktrees/{{.Rig}}/polecats/{{.AgentBase}}",
			NamepoolNames: []string{"gastown.capable", "gastown.furiosa"},
		}},
	}

	_, _, err = buildPreparedStartWithWorkDirResolver(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: template,
			InstanceName: concreteAlias,
			SessionName:  sessionName,
			WorkDir:      concreteWorkDir,
		},
	}, cityPath, cfg, store, func(startCandidate, *config.City) string {
		return templateWorkDir
	}, dispatchOptionSources{})
	if err == nil {
		t.Fatal("buildPreparedStartWithWorkDirResolver error = nil, want template work_dir rejection")
	}
	if !strings.Contains(err.Error(), "resolved template work_dir") {
		t.Fatalf("error = %v, want template work_dir rejection", err)
	}
}

func TestPrepareStartCandidate_ConcretePoolIgnoresNamedClaimSnapshot(t *testing.T) {
	f := newPoolTaskWorkDirFixture(t)
	f.prepareAndLaunch(t, f.pool, f.concreteDir, true)
}

func TestPrepareStartCandidate_ConcretePoolIgnoresNamedClaimLiveStore(t *testing.T) {
	f := newPoolTaskWorkDirFixture(t)
	f.prepareAndLaunch(t, f.pool, f.concreteDir, false)
	if f.store.liveInProgressAssigneeLists == 0 {
		t.Fatal("no live assigned-work lookup occurred")
	}
}

func TestPrepareStartCandidate_OwnedTaskWorkDirPrecedence(t *testing.T) {
	for _, snapshot := range []bool{true, false} {
		path := "live_store"
		if snapshot {
			path = "snapshot"
		}
		for _, ownership := range []string{"named", "session_id", "runtime_name", "alias"} {
			t.Run(path+"/"+ownership, func(t *testing.T) {
				f := newPoolTaskWorkDirFixture(t)
				candidate := f.pool
				assignees := []string{f.pool.info.ID, f.pool.name(), f.pool.info.Alias}
				switch ownership {
				case "named":
					candidate = f.named
					assignees = []string{"worker"}
				case "runtime_name":
					assignees = assignees[1:]
				case "alias":
					assignees = assignees[2:]
				}
				// Later, lower-priority identities have newer claims and distinct
				// directories: neither recency nor the default can fake precedence.
				want := ""
				for i, assignee := range assignees {
					dir := filepath.Join(f.city, "claimed", strconv.Itoa(i))
					f.claim(t, assignee, dir)
					if i == 0 {
						want = dir
					}
				}
				f.prepareAndLaunch(t, candidate, want, snapshot)
				// The launch lists the claims of each identity live for the options they
				// ask for, once the candidate has a provider. The named one gets it from
				// the refresh of its template.
				optionReads := make(map[string]bool)
				if ownership == "named" {
					for _, identity := range taskWorkDirAssignees(candidate, f.cfg) {
						optionReads[identity] = true
					}
					delete(optionReads, "")
				}
				if snapshot && f.store.liveInProgressAssigneeLists != len(optionReads) {
					t.Fatalf("live in-progress assignee List calls = %d, want %d when snapshot answers", f.store.liveInProgressAssigneeLists, len(optionReads))
				}
				if !snapshot && f.store.liveInProgressAssigneeLists <= len(optionReads) {
					t.Fatal("no live assigned-work lookup occurred")
				}
			})
		}
	}
}

type poolTaskWorkDirFixture struct {
	city        string
	cfg         *config.City
	store       *taskWorkDirLiveListCountingStore
	named       startCandidate
	pool        startCandidate
	concreteDir string
	tasks       []beads.Bead
}

func newPoolTaskWorkDirFixture(t *testing.T) *poolTaskWorkDirFixture {
	t.Helper()
	f := &poolTaskWorkDirFixture{
		city:  t.TempDir(),
		store: &taskWorkDirLiveListCountingStore{Store: beads.NewMemStore()},
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Agents: []config.Agent{{
				Name: "worker", StartCommand: "true",
				WorkDir: ".gc/worktrees/{{.AgentBase}}", MaxActiveSessions: intPtr(3),
			}},
			NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
		},
	}
	namedDir := filepath.Join(f.city, ".gc", "worktrees", "worker")
	f.concreteDir = filepath.Join(f.city, ".gc", "worktrees", "worker-1")
	for _, dir := range []string{namedDir, f.concreteDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	namedRuntime := config.NamedSessionRuntimeName("test-city", f.cfg.Workspace, "worker")
	for _, spec := range []struct {
		alias, runtime, dir string
		named               bool
	}{
		{alias: "worker", runtime: namedRuntime, dir: namedDir, named: true},
		{alias: "worker-1", runtime: "concrete-worker-runtime", dir: f.concreteDir},
	} {
		meta := map[string]string{
			"template": "worker", "agent_name": spec.alias, "alias": spec.alias,
			"session_name": spec.runtime, "state": string(sessionpkg.StateStartPending),
			beadmeta.WorkDirMetadataKey: spec.dir, beadmeta.LegacyWorkDirMetadataKey: spec.dir,
		}
		if spec.named {
			meta[namedSessionMetadataKey] = "true"
			meta[namedSessionIdentityMetadata] = "worker"
			meta[namedSessionModeMetadata] = "on_demand"
			meta["session_origin"] = "named"
		} else {
			meta["session_origin"] = "ephemeral"
			meta["pool_slot"] = "1"
			meta[poolManagedMetadataKey] = boolMetadata(true)
		}
		session, err := f.store.Create(beads.Bead{
			Title: spec.alias, Type: sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:" + spec.alias}, Metadata: meta,
		})
		if err != nil {
			t.Fatal(err)
		}
		candidate := startCandidate{
			info: sessiontest.SeedBead(t, session),
			tp: TemplateParams{
				TemplateName: "worker", InstanceName: spec.alias, SessionName: spec.runtime,
				WorkDir: spec.dir, Command: "true",
			},
		}
		if spec.named {
			f.named = candidate
		} else {
			f.pool = candidate
		}
	}
	f.claim(t, "worker", namedDir)
	held := f.tasks[0]
	t.Cleanup(func() {
		after, err := f.store.Get(held.ID)
		if err != nil {
			t.Errorf("reading named session's held work: %v", err)
			return
		}
		if after.Assignee != held.Assignee || after.Status != held.Status || !reflect.DeepEqual(after.Metadata, held.Metadata) {
			t.Errorf("named session's held work changed: assignee=%q status=%q metadata=%v; want assignee=%q status=%q metadata=%v",
				after.Assignee, after.Status, after.Metadata, held.Assignee, held.Status, held.Metadata)
		}
	})
	return f
}

func (f *poolTaskWorkDirFixture) claim(t *testing.T, assignee, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	task, err := f.store.Create(beads.Bead{
		Title: "held work", Type: "task",
		Metadata: map[string]string{
			beadmeta.LegacyWorkDirMetadataKey: dir,
			beadmeta.WorkDirMetadataKey:       filepath.Join(f.city, "observed-directory"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	if err := f.store.Update(task.ID, beads.UpdateOpts{Assignee: &assignee, Status: &status}); err != nil {
		t.Fatal(err)
	}
	task, err = f.store.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.tasks = append(f.tasks, task)
}

func (f *poolTaskWorkDirFixture) prepareAndLaunch(t *testing.T, candidate startCandidate, want string, snapshot bool) {
	t.Helper()
	var resolver taskWorkDirResolver
	if snapshot {
		resolver = newAssignedTaskWorkDirResolver(f.city, f.tasks)
	}
	lease, release, err := tryRuntimeLease(f.store, f.city, candidate.name(), candidate.info.ID, sessionpkg.RuntimeLeaseTTL(0))
	if err != nil {
		t.Fatalf("taking launch lease: %v", err)
	}
	defer release()
	candidate.lease = lease
	sp := runtime.NewFake()
	prepared, err := prepareStartCandidateForCity(candidate, f.city, "test-city", f.cfg, sp, f.store,
		&clock.Fake{Time: time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)}, io.Discard, resolver, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepare start for %q with its own directory %q: %v", candidate.info.Alias, want, err)
	}
	if prepared.cfg.WorkDir != want {
		t.Fatalf("prepared WorkDir = %q, want %q", prepared.cfg.WorkDir, want)
	}
	witness, err := startPreparedStartCandidate(context.Background(), context.Background(), *prepared,
		f.city, f.store, sp, f.cfg, &startPhaseTimings{}, nil, nil)
	if err != nil || witness != sessionpkg.StartRuntimeWitnessProviderStart {
		t.Fatalf("launch witness=%v error=%v, want successful Provider.Start", witness, err)
	}
	started := sp.LastStartConfig(candidate.name())
	if started == nil || !sp.IsRunning(candidate.name()) {
		t.Fatal("prepared session did not launch through the fake provider")
	}
	if started.WorkDir != want {
		t.Fatalf("provider WorkDir = %q, want %q", started.WorkDir, want)
	}
}

func TestPrepareStartCandidate_UsesSessionIDForTaskWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "custom-worker-1",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	task, err := store.Create(beads.Bead{
		Title: "task",
		Metadata: map[string]string{
			"work_dir": workDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	assignee := session.ID
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(workDir); err != nil || !info.IsDir() {
		t.Fatalf("temp workDir not available: %v", err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
		},
		order: 0,
	}, &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if prepared.cfg.WorkDir != workDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want %q", prepared.cfg.WorkDir, workDir)
	}
}

// configuredNamedWorkerCity is a city whose "worker" agent backs a configured
// [[named_session]] of the same name.
func configuredNamedWorkerCity() *config.City {
	return &config.City{
		Agents:        []config.Agent{{Name: "worker"}},
		NamedSessions: []config.NamedSession{{Template: "worker"}},
	}
}

// createConfiguredNamedWorkerSession creates the session bead of the
// configured named session "worker" with extra metadata.
func createConfiguredNamedWorkerSession(t *testing.T, store beads.Store, extra map[string]string) beads.Bead {
	t.Helper()
	meta := map[string]string{
		"template":                  "worker",
		"session_name":              "worker",
		"configured_named_session":  "true",
		"configured_named_identity": "worker",
	}
	maps.Copy(meta, extra)
	session, err := store.Create(beads.Bead{
		Title:    "worker",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel, "agent:worker"},
		Metadata: meta,
	})
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// A configured named session whose work_dir changed in config starts in the
// configured dir, not the stale dir its bead recorded at an earlier start.
func TestBuildPreparedStartPrefersConfiguredWorkDirOverSessionMetadata(t *testing.T) {
	for _, key := range []string{beadmeta.LegacyWorkDirMetadataKey, beadmeta.WorkDirMetadataKey} {
		t.Run(key, func(t *testing.T) {
			store := beads.NewMemStore()
			session := createConfiguredNamedWorkerSession(t, store, map[string]string{key: "/stale/workspace"})

			prepared, _, err := buildPreparedStart(startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					TemplateName: "worker",
					SessionName:  "worker",
					WorkDir:      "/configured/root",
				},
			}, configuredNamedWorkerCity(), store)
			if err != nil {
				t.Fatalf("buildPreparedStart: %v", err)
			}
			if prepared.cfg.WorkDir != "/configured/root" {
				t.Fatalf("prepared.cfg.WorkDir = %q, want configured workdir", prepared.cfg.WorkDir)
			}
		})
	}
}

// A task work_dir still wins over a configured named session's configured dir.
func TestBuildPreparedStartTaskWorkDirOverridesConfiguredWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	session := createConfiguredNamedWorkerSession(t, store, nil)
	taskWorkDir := t.TempDir()
	task, err := store.Create(beads.Bead{
		Title: "task",
		Metadata: map[string]string{
			"work_dir": taskWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	assignee := session.ID
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}

	prepared, _, err := buildPreparedStart(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "worker",
			SessionName:  "worker",
			WorkDir:      "/configured/root",
		},
	}, configuredNamedWorkerCity(), store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if prepared.cfg.WorkDir != taskWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want task workdir %q", prepared.cfg.WorkDir, taskWorkDir)
	}
}

// A configured named session that starts in its configured dir launches the
// PreStart its core hash was computed over: the generated PreStart rendered
// against the configured dir is not retargeted at the bead's stale dir, so
// the started hash describes what actually launched.
func TestBuildPreparedStartConfiguredNamedWorkDirKeepsHashedPreStart(t *testing.T) {
	store := beads.NewMemStore()
	session := createConfiguredNamedWorkerSession(t, store, map[string]string{beadmeta.WorkDirMetadataKey: "/stale/workspace"})
	info := sessiontest.SeedBead(t, session)
	preStart := []string{`"${GC_BIN:-gc}" internal materialize-skills --workdir ` + shellquote.Join([]string{"/configured/root"})}
	tp := TemplateParams{
		Command:      "test-cmd",
		TemplateName: "worker",
		SessionName:  "worker",
		WorkDir:      "/configured/root",
		Hints:        agent.StartupHints{PreStart: preStart},
	}

	prepared, _, err := buildPreparedStart(startCandidate{info: info, tp: tp}, configuredNamedWorkerCity(), store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if prepared.cfg.WorkDir != "/configured/root" {
		t.Fatalf("prepared.cfg.WorkDir = %q, want configured workdir", prepared.cfg.WorkDir)
	}
	if !reflect.DeepEqual(prepared.cfg.PreStart, preStart) {
		t.Fatalf("prepared.cfg.PreStart = %q, want the configured-dir PreStart %q", prepared.cfg.PreStart, preStart)
	}
	if want := runtime.CoreFingerprint(sessionCoreConfigForHashInfo(tp, info)); prepared.coreHash != want {
		t.Fatalf("prepared.coreHash = %q, want the drift hash %q", prepared.coreHash, want)
	}
}

// Sessions that are not configured named sessions keep the work dir their
// bead recorded over the template's: pool and allocator-bound seats record
// the dir they were bound to, and a named-session bead whose
// [[named_session]] entry is gone has no configured dir to defer to.
func TestBuildPreparedStartKeepsRecordedWorkDirOutsideConfiguredNamedSessions(t *testing.T) {
	cases := []struct {
		name string
		meta map[string]string
		cfg  *config.City
	}{
		{
			name: "plain session",
			meta: map[string]string{"template": "worker", "session_name": "worker"},
			cfg:  configuredNamedWorkerCity(),
		},
		{
			name: "pool seat",
			meta: map[string]string{"template": "worker", "session_name": "worker-1", "pool_slot": "1"},
			cfg:  &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(2)}}},
		},
		{
			name: "named bead without a named_session entry",
			meta: map[string]string{
				"template":                  "worker",
				"session_name":              "worker",
				"configured_named_session":  "true",
				"configured_named_identity": "worker",
			},
			cfg: &config.City{Agents: []config.Agent{{Name: "worker"}}},
		},
	}
	for _, tc := range cases {
		for _, key := range []string{beadmeta.LegacyWorkDirMetadataKey, beadmeta.WorkDirMetadataKey} {
			t.Run(tc.name+"/"+key, func(t *testing.T) {
				store := beads.NewMemStore()
				recorded := t.TempDir()
				meta := maps.Clone(tc.meta)
				meta[key] = recorded
				session, err := store.Create(beads.Bead{
					Title:    "worker",
					Type:     sessionBeadType,
					Labels:   []string{sessionBeadLabel, "agent:worker"},
					Metadata: meta,
				})
				if err != nil {
					t.Fatal(err)
				}
				info := sessiontest.SeedBead(t, session)
				tp := TemplateParams{
					TemplateName: "worker",
					SessionName:  meta["session_name"],
					WorkDir:      "/configured/root",
				}

				prepared, _, err := buildPreparedStart(startCandidate{info: info, tp: tp}, tc.cfg, store)
				if err != nil {
					t.Fatalf("buildPreparedStart: %v", err)
				}
				if prepared.cfg.WorkDir != recorded {
					t.Fatalf("prepared.cfg.WorkDir = %q, want the recorded workdir %q", prepared.cfg.WorkDir, recorded)
				}

				r := effectReads{legs: testWorkLegs("", tc.cfg, store, nil).readOnly(), city: store}
				w := &World{Env: &reconcileEnv{Cfg: tc.cfg}}
				if got := launchWorkDir(r, w, info, tp); got != recorded {
					t.Fatalf("v2 launchWorkDir = %q, want the recorded workdir %q", got, recorded)
				}
			})
		}
	}
}

// The v2 start effect's launch work dir (launchWorkDir, which picks the dir
// its transcript probe reads) follows prepare: a configured named session
// probes its configured dir, not its bead's stale dir.
func TestV2LaunchWorkDirPrefersConfiguredNamedWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	session := createConfiguredNamedWorkerSession(t, store, map[string]string{beadmeta.WorkDirMetadataKey: "/stale/workspace"})
	cfg := configuredNamedWorkerCity()
	tp := TemplateParams{TemplateName: "worker", SessionName: "worker", WorkDir: "/configured/root"}
	r := effectReads{legs: testWorkLegs("", cfg, store, nil).readOnly(), city: store}
	w := &World{Env: &reconcileEnv{Cfg: cfg}}
	if got := launchWorkDir(r, w, sessiontest.SeedBead(t, session), tp); got != "/configured/root" {
		t.Fatalf("v2 launchWorkDir = %q, want configured workdir", got)
	}
}

// TestPrepareStartCandidate_StampOnlyWorkDirDoesNotOverrideSessionID is the
// integration-level regression for the gc.work_dir feedback loop: gc.work_dir
// is an observability stamp reconciliation mirrors from observed cwd, not
// launch authority. A task bead assigned to the session ID that carries ONLY
// gc.work_dir (no legacy work_dir) must not redirect the session away from
// its own configured work dir.
func TestPrepareStartCandidate_StampOnlyWorkDirDoesNotOverrideSessionID(t *testing.T) {
	store := beads.NewMemStore()
	sessionWorkDir := t.TempDir()
	stampedWorkDir := t.TempDir()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "custom-worker-1",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.Create(beads.Bead{
		Title: "task",
		Metadata: map[string]string{
			beadmeta.WorkDirMetadataKey: stampedWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	assignee := session.ID
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
			WorkDir:      sessionWorkDir,
		},
		order: 0,
	}, &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if prepared.cfg.WorkDir != sessionWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want session work dir %q (must not follow gc.work_dir-only stamp %q)", prepared.cfg.WorkDir, sessionWorkDir, stampedWorkDir)
	}
}

// TestPrepareStartCandidate_StampOnlyWorkDirDoesNotOverrideRoleName is the
// same regression as TestPrepareStartCandidate_StampOnlyWorkDirDoesNotOverrideSessionID,
// but the stamped task bead is assigned to the bare logical template (role)
// name instead of the session ID. Fleet bd identity is role-level, so this
// covers the scope-widener path in taskWorkDirAssignees: an in_progress bead
// assigned to any session of the role must not be able to redirect this
// session's cwd via an observability-only stamp either.
func TestPrepareStartCandidate_StampOnlyWorkDirDoesNotOverrideRoleName(t *testing.T) {
	store := beads.NewMemStore()
	sessionWorkDir := t.TempDir()
	stampedWorkDir := t.TempDir()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "custom-worker-1",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.Create(beads.Bead{
		Title: "task",
		Metadata: map[string]string{
			beadmeta.WorkDirMetadataKey: stampedWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	assignee := "frontend/worker"
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
			WorkDir:      sessionWorkDir,
		},
		order: 0,
	}, &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if prepared.cfg.WorkDir != sessionWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want session work dir %q (must not follow gc.work_dir-only stamp %q via role-name assignment)", prepared.cfg.WorkDir, sessionWorkDir, stampedWorkDir)
	}
}

// TestPrepareStartCandidate_NoAssignedTaskKeepsSessionWorkDir is the no-task
// control for the two StampOnlyWorkDir tests above: with no assigned
// in_progress bead at all, the session's own configured work dir must win.
// This proves the session's dir was genuinely set and would have been lost
// to a real redirect, not just left untouched by an inert test setup.
func TestPrepareStartCandidate_NoAssignedTaskKeepsSessionWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	sessionWorkDir := t.TempDir()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "custom-worker-1",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
			WorkDir:      sessionWorkDir,
		},
		order: 0,
	}, &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if prepared.cfg.WorkDir != sessionWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want session work dir %q", prepared.cfg.WorkDir, sessionWorkDir)
	}
}

// TestPrepareStartCandidate_NonexistentStampedWorkDirKeepsSessionWorkDir is
// the nonexistent-stamp control: a gc.work_dir stamp naming a directory that
// does not exist on disk must not redirect the session either. The resolver
// stats the path, so only existing directories are even eligible to
// redirect — this proves that guard still holds after the fix.
func TestPrepareStartCandidate_NonexistentStampedWorkDirKeepsSessionWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	sessionWorkDir := t.TempDir()
	missingWorkDir := filepath.Join(t.TempDir(), "does-not-exist")
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "custom-worker-1",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.Create(beads.Bead{
		Title: "task",
		Metadata: map[string]string{
			beadmeta.WorkDirMetadataKey: missingWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	assignee := session.ID
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
			WorkDir:      sessionWorkDir,
		},
		order: 0,
	}, &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if prepared.cfg.WorkDir != sessionWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want session work dir %q (nonexistent stamp %q must not resolve)", prepared.cfg.WorkDir, sessionWorkDir, missingWorkDir)
	}
}

func TestPrepareStartCandidate_UsesTriggerBeadWorkDirBeforeClaim(t *testing.T) {
	store := beads.NewMemStore()
	sourceWorkDir := t.TempDir()
	launcherWorkDir := t.TempDir()
	source, err := store.Create(beads.Bead{
		Title: "implementation source anchor",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.LegacyWorkDirMetadataKey: sourceWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.Create(beads.Bead{
		Title: "drain item workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.DrainMemberIDMetadataKey: source.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	trigger, err := store.Create(beads.Bead{
		Title:  "unclaimed implementation step",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: root.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":                              "worker",
			"session_name":                          "custom-worker-1",
			"pool_slot":                             "1",
			beadmeta.TriggerBeadIDMetadataKey:       trigger.ID,
			beadmeta.TriggerBeadStoreRefMetadataKey: "rig:frontend",
			beadmeta.WorkDirMetadataKey:             launcherWorkDir,
			beadmeta.LegacyWorkDirMetadataKey:       launcherWorkDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
			WorkDir:      launcherWorkDir,
		},
	}, &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if prepared.cfg.WorkDir != sourceWorkDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want trigger source work dir %q", prepared.cfg.WorkDir, sourceWorkDir)
	}
}

func TestPrepareStartCandidate_UsesAssignedWorkSnapshotForTaskWorkDir(t *testing.T) {
	base := beads.NewMemStore()
	store := &taskWorkDirLiveListCountingStore{Store: base}
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "custom-worker-1",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	task, err := store.Create(beads.Bead{
		Title: "task",
		Metadata: map[string]string{
			"work_dir": workDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	assignee := session.ID
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}
	task, err = store.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidateForCity(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "frontend/worker",
			SessionName:  "custom-worker-1",
		},
		order: 0,
	}, "", "", &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
		},
	}, nil, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}, nil, newAssignedTaskWorkDirResolver("", []beads.Bead{task}), dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepareStartCandidateForCity: %v", err)
	}
	if prepared.cfg.WorkDir != workDir {
		t.Fatalf("prepared.cfg.WorkDir = %q, want %q", prepared.cfg.WorkDir, workDir)
	}
	if store.liveInProgressAssigneeLists != 0 {
		t.Fatalf("live in-progress assignee List calls = %d, want 0 with snapshot resolver", store.liveInProgressAssigneeLists)
	}
}

func TestPrepareStartCandidateReloadsOverridesBeforeWake(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"template":            "worker",
			"session_name":        "worker",
			"state":               "asleep",
			"session_key":         "abc-123",
			"started_config_hash": "previous-start",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(session.ID, "template_overrides", `{"permission_mode":"plan"}`); err != nil {
		t.Fatalf("SetMetadata(template_overrides): %v", err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "worker",
			SessionName:  "worker",
			Command:      "codex --ask-for-approval on-request",
			ResolvedProvider: &config.ResolvedProvider{
				Name:          "codex",
				ResumeFlag:    "resume",
				ResumeStyle:   "subcommand",
				ResumeCommand: "codex resume {{.SessionKey}} --ask-for-approval on-request",
				OptionsSchema: []config.ProviderOption{{
					Key: "permission_mode",
					Choices: []config.OptionChoice{
						{Value: "default", FlagArgs: []string{"--ask-for-approval", "on-request"}},
						{Value: "plan", FlagArgs: []string{"--ask-for-approval", "never"}},
					},
				}},
			},
		},
		order: 0,
	}, &config.City{}, store, &clock.Fake{Time: time.Date(2026, 5, 13, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if !strings.Contains(prepared.cfg.Command, "--ask-for-approval never") {
		t.Fatalf("prepared.cfg.Command = %q, want reloaded permission override", prepared.cfg.Command)
	}
	want := "codex resume --ask-for-approval never abc-123"
	if prepared.cfg.Command != want {
		t.Fatalf("prepared.cfg.Command = %q, want %q", prepared.cfg.Command, want)
	}
}

func TestExecutePlannedStarts_FreshWakeAfterDrainRetainsStartupContext(t *testing.T) {
	sp := runtime.NewFake()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 7, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{
		Agents: []config.Agent{{Name: "mayor"}},
	}
	tp := TemplateParams{
		Command:      "claude --dangerously-skip-permissions",
		SessionName:  "mayor",
		TemplateName: "mayor",
		Prompt:       "You are the mayor. Read the city state and coordinate next actions.",
		Hints: agent.StartupHints{
			Nudge: "Check mail and hook status, then act accordingly.",
		},
		ResolvedProvider: &config.ResolvedProvider{
			Name:          "claude",
			Command:       "claude",
			PromptMode:    "arg",
			ResumeFlag:    "--resume",
			ResumeStyle:   "flag",
			SessionIDFlag: "--session-id",
		},
	}
	overrides, err := json.Marshal(map[string]string{
		"initial_message": "Handoff context: check your mail before taking action.",
	})
	if err != nil {
		t.Fatalf("Marshal(template_overrides): %v", err)
	}
	session, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":        "mayor",
			"template":            "mayor",
			"state":               "asleep",
			"sleep_reason":        "drained",
			"wake_mode":           "fresh",
			"session_key":         "fresh-key-123",
			"started_config_hash": "previous-start",
			"template_overrides":  string(overrides),
			"generation":          "1",
			"instance_token":      "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}

	woken := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp, order: 0}},
		cfg,
		map[string]TemplateParams{"mayor": tp},
		sp,
		store,
		"",
		t.TempDir(),
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		ioDiscard{},
		nil,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
		withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter),
	)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}

	var startCfg *runtime.Config
	for _, call := range sp.Calls {
		if call.Method == "Start" && call.Name == "mayor" {
			cfgCopy := call.Config
			startCfg = &cfgCopy
			break
		}
	}
	if startCfg == nil {
		t.Fatalf("expected Start call for mayor, calls=%#v", sp.Calls)
	}
	if !strings.HasPrefix(startCfg.Command, "claude --dangerously-skip-permissions --session-id ") {
		t.Fatalf("Start command = %q, want fresh session-id launch", startCfg.Command)
	}
	gotSessionKey := strings.TrimPrefix(startCfg.Command, "claude --dangerously-skip-permissions --session-id ")
	if gotSessionKey == "" {
		t.Fatalf("Start command = %q, want non-empty generated session key", startCfg.Command)
	}
	if gotSessionKey == "fresh-key-123" {
		t.Fatalf("Start command reused stale session key %q", gotSessionKey)
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if updated.Metadata["session_key"] != gotSessionKey {
		t.Fatalf("stored session_key = %q, want generated key from command %q", updated.Metadata["session_key"], gotSessionKey)
	}
	if startCfg.Nudge != "Check mail and hook status, then act accordingly." {
		t.Fatalf("Start nudge = %q, want startup nudge preserved", startCfg.Nudge)
	}
	if startCfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should be present on fresh wake after drain")
	}
	parts := shellquote.Split(startCfg.PromptSuffix)
	if len(parts) != 1 {
		t.Fatalf("PromptSuffix parsed parts = %#v, want single prompt payload", parts)
	}
	if !strings.Contains(parts[0], "You are the mayor. Read the city state and coordinate next actions.") {
		t.Fatalf("prompt payload missing base prompt: %q", parts[0])
	}
	if !strings.Contains(parts[0], "Handoff context: check your mail before taking action.") {
		t.Fatalf("prompt payload missing initial_message on fresh wake: %q", parts[0])
	}
}

func TestPrepareStartCandidate_GeneratesMissingSessionKeyBeforeWake(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "wendy",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:wendy"},
		Metadata: map[string]string{
			"template":     "wendy",
			"session_name": "wendy",
			"wake_mode":    "fresh",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "wendy",
			SessionName:  "wendy",
			Command:      "aimux run claude --",
			ResolvedProvider: &config.ResolvedProvider{
				Name:          "claude",
				ResumeFlag:    "--resume",
				ResumeStyle:   "flag",
				SessionIDFlag: "--session-id",
			},
		},
		order: 0,
	}, &config.City{}, store, &clock.Fake{Time: time.Date(2026, 4, 9, 1, 26, 41, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	stored, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	sessionKey := stored.Metadata["session_key"]
	if sessionKey == "" {
		t.Fatal("session_key should be generated before wake")
	}
	if !strings.Contains(prepared.cfg.Command, "--session-id "+sessionKey) {
		t.Fatalf("prepared.cfg.Command = %q, want --session-id %s", prepared.cfg.Command, sessionKey)
	}
	if stored.Metadata["session_key"] != sessionKey {
		t.Fatalf("stored session_key = %q, want %q", stored.Metadata["session_key"], sessionKey)
	}
}

func TestPrepareStartCandidate_ResumeCapableWithoutSessionKeyKeepsStartupPrompt(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "codex-worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:codex-worker"},
		Metadata: map[string]string{
			"template":            "codex-worker",
			"session_name":        "codex-worker",
			"started_config_hash": "previous-start",
			"session_key":         "",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "codex-worker",
			SessionName:  "codex-worker",
			Command:      "aimux run codex -- --dangerously-bypass-approvals-and-sandbox",
			Prompt:       "You are a routed workflow lane. Run gc hook first.",
			ResolvedProvider: &config.ResolvedProvider{
				Name:          "codex",
				PromptMode:    "arg",
				ResumeFlag:    "resume",
				ResumeStyle:   "subcommand",
				ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
			},
		},
		order: 0,
	}, &config.City{}, store, &clock.Fake{Time: time.Date(2026, 5, 5, 4, 20, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	if prepared.cfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should be retained when there is no session_key to resume")
	}
	parts := shellquote.Split(prepared.cfg.PromptSuffix)
	if len(parts) != 1 {
		t.Fatalf("PromptSuffix parsed parts = %#v, want single prompt payload", parts)
	}
	if !strings.Contains(parts[0], "Run gc hook first") {
		t.Fatalf("prompt payload = %q, want startup workflow prompt", parts[0])
	}
	if strings.Contains(prepared.cfg.Command, "resume") {
		t.Fatalf("prepared.cfg.Command = %q, should not use resume without a session_key", prepared.cfg.Command)
	}
}

func TestPrepareStartCandidate_DoesNotAppendCLIResumeFlagForACP(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:mayor"},
		Metadata: map[string]string{
			"template":            "mayor",
			"session_name":        "mayor",
			"session_key":         "opencode-provider-session",
			"started_config_hash": "previous-start",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "mayor",
			SessionName:  "mayor",
			Command:      "opencode acp",
			IsACP:        true,
			ResolvedProvider: &config.ResolvedProvider{
				Name:        "opencode",
				ResumeFlag:  "--session",
				ResumeStyle: "flag",
			},
		},
		order: 0,
	}, &config.City{}, store, &clock.Fake{Time: time.Date(2026, 5, 3, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	if prepared.cfg.Command != "opencode acp" {
		t.Fatalf("prepared.cfg.Command = %q, want ACP command without CLI resume flag", prepared.cfg.Command)
	}
}

// TestPrepareStartCandidate_RecordedACPTransportKeepsACPLaunch covers a
// session recorded on ACP whose template now resolves the CLI transport: the
// prepared start keeps the template's ACP launch, its core hash matches the
// drift hash, and one notice names the session and "gc session close".
func TestPrepareStartCandidate_RecordedACPTransportKeepsACPLaunch(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"template":            "worker",
			"session_name":        "worker",
			"session_key":         "opencode-provider-session",
			"started_config_hash": "previous-start",
			"transport":           "acp",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	info := sessiontest.SeedBead(t, session)
	tp := cliTemplateWithACPLaunch()

	var logs bytes.Buffer
	prevOutput, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&logs)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOutput)
		log.SetFlags(prevFlags)
	})

	prepared, err := prepareStartCandidate(startCandidate{info: info, tp: tp, order: 0},
		&config.City{}, store, &clock.Fake{Time: time.Date(2026, 5, 3, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	if prepared.cfg.Command != "opencode acp" {
		t.Errorf("prepared.cfg.Command = %q, want the ACP launch %q without a CLI resume flag", prepared.cfg.Command, "opencode acp")
	}
	if want := runtime.CoreFingerprint(sessionCoreConfigForHashInfo(tp, info)); prepared.coreHash != want {
		t.Errorf("prepared.coreHash = %q, want the drift hash %q", prepared.coreHash, want)
	}
	var notices []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "recorded ACP transport") {
			notices = append(notices, line)
		}
	}
	if len(notices) != 1 {
		t.Fatalf("notices = %q, want exactly one", notices)
	}
	for _, want := range []string{`session "worker"`, `template "worker"`, `gc session close worker`} {
		if !strings.Contains(notices[0], want) {
			t.Errorf("notice %q missing %q", notices[0], want)
		}
	}
}

func TestReconcileSessionBeads_BlockedCandidatesDoNotConsumeWakeBudget(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "blocked", MaxActiveSessions: intPtr(1), DependsOn: []string{"missing-dep"}},
			{Name: "missing-dep"},
			{Name: "ready-1"},
			{Name: "ready-2"},
			{Name: "ready-3"},
			{Name: "ready-4"},
			{Name: "ready-5"},
		},
	}
	for _, name := range []string{"blocked", "ready-1", "ready-2", "ready-3", "ready-4", "ready-5"} {
		env.addDesired(name, name, false)
	}

	woken := env.reconcile([]beads.Bead{
		func() beads.Bead {
			b := env.createSessionBead("blocked", "blocked")
			env.markSessionCreating(&b)
			return b
		}(),
		func() beads.Bead {
			b := env.createSessionBead("ready-1", "ready-1")
			env.markSessionCreating(&b)
			return b
		}(),
		func() beads.Bead {
			b := env.createSessionBead("ready-2", "ready-2")
			env.markSessionCreating(&b)
			return b
		}(),
		func() beads.Bead {
			b := env.createSessionBead("ready-3", "ready-3")
			env.markSessionCreating(&b)
			return b
		}(),
		func() beads.Bead {
			b := env.createSessionBead("ready-4", "ready-4")
			env.markSessionCreating(&b)
			return b
		}(),
		func() beads.Bead {
			b := env.createSessionBead("ready-5", "ready-5")
			env.markSessionCreating(&b)
			return b
		}(),
	})

	if woken != defaultMaxWakesPerTick {
		t.Fatalf("woken = %d, want %d", woken, defaultMaxWakesPerTick)
	}
	if env.sp.IsRunning("blocked") {
		t.Fatal("blocked session should not have started")
	}
	for _, name := range []string{"ready-1", "ready-2", "ready-3", "ready-4", "ready-5"} {
		if !env.sp.IsRunning(name) {
			t.Fatalf("%s should have started despite blocked candidate ahead of it", name)
		}
	}
}

// TestReconcileSessionBeads_DaemonMaxWakesPerTickOverride covers the fix for
// issue #772: [daemon].max_wakes_per_tick = N raises (or lowers) the wake
// budget away from the 5-per-tick default. Cities with slow cold-starts
// need this to drain the candidate queue.
func TestReconcileSessionBeads_DaemonMaxWakesPerTickOverride(t *testing.T) {
	env := newReconcilerTestEnv(t)
	override := 8
	env.cfg = &config.City{
		Daemon: config.DaemonConfig{MaxWakesPerTick: &override},
		Agents: []config.Agent{
			{Name: "ready-1"},
			{Name: "ready-2"},
			{Name: "ready-3"},
			{Name: "ready-4"},
			{Name: "ready-5"},
			{Name: "ready-6"},
			{Name: "ready-7"},
			{Name: "ready-8"},
			{Name: "ready-9"},
		},
	}
	names := []string{"ready-1", "ready-2", "ready-3", "ready-4", "ready-5", "ready-6", "ready-7", "ready-8", "ready-9"}
	for _, name := range names {
		env.addDesired(name, name, false)
	}

	var seeded []beads.Bead
	for _, name := range names {
		b := env.createSessionBead(name, name)
		env.markSessionCreating(&b)
		seeded = append(seeded, b)
	}

	woken := env.reconcile(seeded)

	if woken != override {
		t.Fatalf("woken = %d, want %d (overridden wake budget)", woken, override)
	}
	// First 8 run, 9th is deferred_by_wake_budget.
	for _, name := range names[:override] {
		if !env.sp.IsRunning(name) {
			t.Fatalf("%s should have started under override=%d", name, override)
		}
	}
	if env.sp.IsRunning(names[override]) {
		t.Fatalf("%s should have been deferred once budget hit", names[override])
	}
}

// TestExecutePlannedStarts_WakeBudgetPrioritizesLeastRecentlyWoken proves the
// per-tick wake budget is FAIR. When the budget cannot cover every ready
// candidate, the least-recently-woken (longest-waiting) session must win a slot
// rather than being starved behind more-recently-woken siblings that sort ahead
// of it in the stable dependency/topo order. Without fairness the same
// back-of-order sessions are deferred_by_wake_budget every tick.
func TestExecutePlannedStarts_WakeBudgetPrioritizesLeastRecentlyWoken(t *testing.T) {
	sp := runtime.NewFake()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 6, 4, 3, 30, 0, 0, time.UTC)}
	budget := 2
	cfg := &config.City{Daemon: config.DaemonConfig{MaxWakesPerTick: &budget}}

	mkTP := func(name string) TemplateParams {
		return TemplateParams{
			Command:      "claude",
			SessionName:  name,
			TemplateName: name,
			ResolvedProvider: &config.ResolvedProvider{
				Name:          "claude",
				Command:       "claude",
				PromptMode:    "arg",
				ResumeFlag:    "--resume",
				ResumeStyle:   "flag",
				SessionIDFlag: "--session-id",
			},
		}
	}

	// "starved" is LAST in slice/topo order (the stable order would defer it),
	// but it was woken longest ago, so a fair budget must still wake it.
	specs := []struct{ name, lastWoke string }{
		{"front-1", "2026-06-04T03:29:00Z"},
		{"front-2", "2026-06-04T03:29:00Z"},
		{"starved", "2020-01-01T00:00:00Z"},
	}
	desired := map[string]TemplateParams{}
	var candidates []startCandidate
	for i, s := range specs {
		sess, err := store.Create(beads.Bead{
			Title:  s.name,
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"session_name":   s.name,
				"agent_name":     s.name,
				"template":       s.name,
				"state":          "creating",
				"generation":     "1",
				"instance_token": "test-token",
				"live_hash":      runtime.LiveFingerprint(runtime.Config{Command: "test-cmd"}),
				"last_woke_at":   s.lastWoke,
			},
		})
		if err != nil {
			t.Fatalf("Create(%s): %v", s.name, err)
		}
		sCopy := sess
		tp := mkTP(s.name)
		desired[s.name] = tp
		candidates = append(candidates, startCandidate{info: sessiontest.SeedBead(t, sCopy), tp: tp, order: i})
	}

	woken := executePlannedStartsTraced(
		context.Background(),
		candidates,
		cfg,
		desired,
		sp,
		store,
		"",
		t.TempDir(),
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		ioDiscard{},
		nil,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
		withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter),
	)
	if woken != budget {
		t.Fatalf("woken = %d, want %d", woken, budget)
	}
	if !sp.IsRunning("starved") {
		t.Fatal("least-recently-woken 'starved' was deferred behind recently-woken siblings — wake budget is not fair (starvation)")
	}
}

func TestPrepareStartCandidate_NoneModeInitialMessageStaysInNudge(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		ID:     "gc-1",
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":       "mayor",
			"template":           "mayor",
			"generation":         "1",
			"instance_token":     "tok-mayor",
			"state":              "creating",
			"template_overrides": `{"initial_message":"hello from the user"}`,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := prepareStartCandidate(startCandidate{
		info: sessiontest.SeedBead(t, bead),
		tp: TemplateParams{
			TemplateName: "mayor",
			SessionName:  "mayor",
			Prompt:       "startup prompt",
			ResolvedProvider: &config.ResolvedProvider{
				Name:       "gemini",
				PromptMode: "none",
			},
		},
		order: 0,
	}, &config.City{
		Agents: []config.Agent{
			{Name: "mayor"},
		},
	}, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	if prepared.cfg.PromptSuffix != "" {
		t.Fatalf("prepared.cfg.PromptSuffix = %q, want empty for prompt_mode none", prepared.cfg.PromptSuffix)
	}
	wantNudge := "startup prompt\n\n---\n\nUser message:\nhello from the user"
	if prepared.cfg.Nudge != wantNudge {
		t.Fatalf("prepared.cfg.Nudge = %q, want %q", prepared.cfg.Nudge, wantNudge)
	}
}

func TestAppendInitialMessageToStartupNudgeAppendsAfterFullNudge(t *testing.T) {
	nudge := "startup prompt" + startupPromptNudgeSeparator + "base nudge"
	got := appendInitialMessageToStartupNudge(nudge, "hello from the user")
	want := nudge + startupPromptNudgeSeparator + "User message:\nhello from the user"
	if got != want {
		t.Fatalf("appendInitialMessageToStartupNudge() = %q, want %q", got, want)
	}
}

func TestAppendInitialMessageToStartupNudgeDoesNotSplitPromptSeparatorContent(t *testing.T) {
	startupPrompt := "startup line" + startupPromptNudgeSeparator + "still startup"
	nudge := startupPrompt + startupPromptNudgeSeparator + "base nudge"
	got := appendInitialMessageToStartupNudge(nudge, "hello from the user")
	want := nudge + startupPromptNudgeSeparator + "User message:\nhello from the user"
	if got != want {
		t.Fatalf("appendInitialMessageToStartupNudge() = %q, want %q", got, want)
	}
}

func TestAppendInitialMessageToStartupNudgeBranches(t *testing.T) {
	tests := []struct {
		name  string
		nudge string
		want  string
	}{
		{
			name:  "empty nudge",
			nudge: "",
			want:  "User message:\nhello",
		},
		{
			name:  "plain nudge",
			nudge: "base nudge",
			want:  "base nudge" + startupPromptNudgeSeparator + "User message:\nhello",
		},
		{
			name:  "startup plus nudge",
			nudge: "startup prompt" + startupPromptNudgeSeparator + "base nudge",
			want:  "startup prompt" + startupPromptNudgeSeparator + "base nudge" + startupPromptNudgeSeparator + "User message:\nhello",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := appendInitialMessageToStartupNudge(tt.nudge, "hello")
			if got != tt.want {
				t.Fatalf("appendInitialMessageToStartupNudge() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExecutePlannedStarts_RevalidatesDependenciesBetweenWaveBatches(t *testing.T) {
	maxWakes := 8
	dropAfter := 3
	sp := &dropDependencyAfterNStartsProvider{
		Fake:      runtime.NewFake(),
		dropAfter: dropAfter,
		depName:   "db",
	}
	if err := sp.Start(context.Background(), "db", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Daemon: config.DaemonConfig{MaxWakesPerTick: &maxWakes},
		Agents: []config.Agent{
			{Name: "app-1", DependsOn: []string{"db"}},
			{Name: "app-2", DependsOn: []string{"db"}},
			{Name: "app-3", DependsOn: []string{"db"}},
			{Name: "app-4", DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)}
	desired := map[string]TemplateParams{}
	var sessions []beads.Bead
	for _, name := range []string{"app-1", "app-2", "app-3", "app-4"} {
		desired[name] = TemplateParams{Command: name, SessionName: name, TemplateName: name}
		bead := makeBead(name+"-id", creatingMeta(map[string]string{
			"session_name":   name,
			"template":       name,
			"generation":     "1",
			"instance_token": "tok-" + name,
		}))
		created, err := store.Create(beads.Bead{
			ID:       bead.ID,
			Title:    name,
			Type:     sessionBeadType,
			Labels:   []string{sessionBeadLabel},
			Metadata: bead.Metadata,
		})
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, created)
	}

	poolDesired := map[string]int{"app-1": 1, "app-2": 1, "app-3": 1, "app-4": 1}
	var stderr bytes.Buffer
	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), sessions, desired, configuredSessionNames(cfg, "", store),
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), poolDesired, false, nil, "",
		nil, clk, events.Discard, 5*time.Second, 0, ioDiscard{}, &stderr,
	)

	if woken != dropAfter {
		t.Fatalf("woken = %d, want %d", woken, dropAfter)
	}
	for _, name := range []string{"app-1", "app-2", "app-3"} {
		if !sp.IsRunning(name) {
			t.Fatalf("%s should have started before dependency loss", name)
		}
	}
	if sp.IsRunning("app-4") {
		t.Fatal("app-4 should be blocked after db dies between wave batches")
	}
	gotLog := stderr.String()
	if !strings.Contains(gotLog, "session=app-4") || !strings.Contains(gotLog, "outcome=blocked_on_dependencies") {
		t.Fatalf("app-4 log = %q, want blocked_on_dependencies", gotLog)
	}
	if strings.Contains(gotLog, "session=app-4 template=app-4 outcome=deferred_by_wake_budget") {
		t.Fatalf("app-4 was deferred by wake budget instead of dependency recheck: %q", gotLog)
	}
}

// asyncStartCity is a city dir for a test whose starts run async, and the
// option that joins those starts to a tracker. The tracker's wait is
// registered right after the dir, so it runs after every later cleanup (a
// gated provider's release) and before the dir's removal (cleanups run LIFO):
// a released start still writing under <city>/.gc (its runtime lease's lock
// file) would otherwise race RemoveAll (mc-f9s2j). The wait is bounded; a
// start still running then is a leak the test reports.
func asyncStartCity(t *testing.T) (string, startExecutionOption) {
	t.Helper()
	city := t.TempDir()
	starts := &asyncStartTracker{}
	t.Cleanup(func() {
		if !starts.wait(5 * time.Second) {
			t.Error("async starts still running 5s into cleanup")
		}
	})
	return city, withAsyncStartTracker(starts)
}

func TestExecutePlannedStartsTraced_AsyncRevalidatesDependenciesBetweenBatches(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	maxWakes := 8
	dropAfter := 3
	sp := &dropDependencyAfterNStartsProvider{
		Fake:      runtime.NewFake(),
		dropAfter: dropAfter,
		depName:   "db",
	}
	if err := sp.Start(context.Background(), "db", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Daemon: config.DaemonConfig{MaxWakesPerTick: &maxWakes},
		Agents: []config.Agent{
			{Name: "app-1", DependsOn: []string{"db"}},
			{Name: "app-2", DependsOn: []string{"db"}},
			{Name: "app-3", DependsOn: []string{"db"}},
			{Name: "app-4", DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)}
	desired := map[string]TemplateParams{}
	candidates := make([]startCandidate, 0, 4)
	for _, name := range []string{"app-1", "app-2", "app-3", "app-4"} {
		tp := TemplateParams{Command: name, SessionName: name, TemplateName: name}
		desired[name] = tp
		created, err := store.Create(beads.Bead{
			ID:     name + "-id",
			Title:  name,
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: creatingMeta(map[string]string{
				"session_name":         name,
				"template":             name,
				"generation":           "1",
				"continuation_epoch":   "1",
				"instance_token":       "tok-" + name,
				"pending_create_claim": "true",
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		candidate := created
		candidates = append(candidates, startCandidate{info: sessiontest.SeedBead(t, candidate), tp: tp})
	}

	woken := executePlannedStartsTraced(
		context.Background(),
		candidates,
		cfg,
		desired,
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		trackStarts,
	)
	if woken != defaultStartDependencyRecheckBatchSize {
		t.Fatalf("first async woken = %d, want dependency-recheck batch size %d", woken, defaultStartDependencyRecheckBatchSize)
	}
	sp.waitForStarts(t, 1+defaultStartDependencyRecheckBatchSize)
	for _, name := range []string{"app-1", "app-2", "app-3"} {
		if !sp.IsRunning(name) {
			t.Fatalf("%s should have started before dependency loss was observed", name)
		}
	}
	if sp.IsRunning("db") {
		t.Fatal("db should have stopped after the dependency provider drop point")
	}
	if sp.IsRunning("app-4") {
		t.Fatal("app-4 should not be enqueued in the async batch after db dies")
	}

	var secondStderr bytes.Buffer
	woken = executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{candidates[3]},
		cfg,
		desired,
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		&secondStderr,
		nil,
		withAsyncStartExecution(),
		trackStarts,
	)
	if woken != 0 {
		t.Fatalf("second async woken = %d, want 0 after dependency loss", woken)
	}
	if sp.IsRunning("app-4") {
		t.Fatal("app-4 should remain blocked after dependency loss")
	}
	gotLog := secondStderr.String()
	if !strings.Contains(gotLog, "session=app-4") || !strings.Contains(gotLog, "outcome=blocked_on_dependencies") {
		t.Fatalf("app-4 log = %q, want blocked_on_dependencies", gotLog)
	}
}

func TestExecutePlannedStartsTraced_AsyncReturnsBeforeProviderStartCompletes(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := newGatedStartProvider()
	t.Cleanup(func() { sp.release("worker") })
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	tp := TemplateParams{
		Command:      "worker",
		SessionName:  "worker",
		TemplateName: "worker",
	}
	desired := map[string]TemplateParams{"worker": tp}

	done := make(chan int, 1)
	go func() {
		done <- executePlannedStartsTraced(
			context.Background(),
			[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
			cfg,
			desired,
			sp,
			store,
			"test-city",
			testCity,
			clk,
			events.Discard,
			time.Minute,
			ioDiscard{},
			ioDiscard{},
			nil,
			withAsyncStartExecution(),
			trackStarts,
		)
	}()

	select {
	case woken := <-done:
		if woken != 1 {
			t.Fatalf("woken = %d, want 1", woken)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("async planned start blocked waiting for provider Start to finish")
	}
	sp.waitForStarts(t, 1)

	inFlight, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inFlight.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want true until async start commits", inFlight.Metadata["pending_create_claim"])
	}
	if inFlight.Metadata["last_woke_at"] == "" {
		t.Fatal("last_woke_at was not stamped before async start")
	}

	sp.release("worker")
	deadline := time.After(2 * time.Second)
	for {
		updated, err := store.Get(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if updated.Metadata["state"] == "active" && updated.Metadata["pending_create_claim"] == "" {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("async start did not commit active state; metadata=%v", updated.Metadata)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestExecutePlannedStartsTraced_AsyncLimitsEnqueuedStartsPerTick(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 0, 0, time.UTC)}
	sp := newGatedStartProvider()
	maxWakes := 4
	cfg := &config.City{Daemon: config.DaemonConfig{MaxWakesPerTick: &maxWakes}}
	desired := map[string]TemplateParams{}
	var candidates []startCandidate
	for _, name := range []string{"worker-1", "worker-2", "worker-3", "worker-4", "worker-5"} {
		session, err := store.Create(beads.Bead{
			ID:     "gc-" + name,
			Title:  name,
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: creatingMeta(map[string]string{
				"session_name":         name,
				"template":             name,
				"generation":           "1",
				"continuation_epoch":   "1",
				"instance_token":       "tok-" + name,
				"pending_create_claim": "true",
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sp.release(name) })
		cfg.Agents = append(cfg.Agents, config.Agent{Name: name})
		tp := TemplateParams{Command: name, SessionName: name, TemplateName: name}
		desired[name] = tp
		candidates = append(candidates, startCandidate{info: sessiontest.SeedBead(t, session), tp: tp})
	}

	woken := executePlannedStartsTraced(
		context.Background(),
		candidates,
		cfg,
		desired,
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		trackStarts,
	)
	wantWoken := maxWakes
	if woken != wantWoken {
		t.Fatalf("woken = %d, want configured wake budget %d", woken, wantWoken)
	}
	sp.waitForStarts(t, wantWoken)
	sp.ensureNoFurtherStart(t, 100*time.Millisecond)
	if sp.maxInFlight > wantWoken {
		t.Fatalf("max in-flight starts = %d, want <= %d", sp.maxInFlight, wantWoken)
	}
}

func TestExecutePlannedStartsTraced_AsyncLimiterSharedAcrossTicks(t *testing.T) {
	testCity := t.TempDir()
	// The async starts finish, once released, before the city is removed.
	starts := &asyncStartTracker{}
	t.Cleanup(func() { starts.wait(5 * time.Second) })
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 15, 0, time.UTC)}
	sp := newGatedStartProvider()
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker-1"}, {Name: "worker-2"}},
	}
	desired := map[string]TemplateParams{}
	makeCandidate := func(name string) startCandidate {
		session, err := store.Create(beads.Bead{
			ID:     "gc-" + name,
			Title:  name,
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: creatingMeta(map[string]string{
				"session_name":         name,
				"template":             name,
				"generation":           "1",
				"continuation_epoch":   "1",
				"instance_token":       "tok-" + name,
				"pending_create_claim": "true",
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sp.release(name) })
		tp := TemplateParams{Command: name, SessionName: name, TemplateName: name}
		desired[name] = tp
		return startCandidate{info: sessiontest.SeedBead(t, session), tp: tp}
	}
	limiter := newAsyncStartLimiter(1)
	// released closes once the first start's goroutine has committed and
	// released its limiter slot (the follow-up runs right after the
	// release): the second start may wait for that, never for a state the
	// commit writes before the release (mc-no7bn).
	released := make(chan struct{})
	first := makeCandidate("worker-1")
	second := makeCandidate("worker-2")

	if got := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{first},
		cfg,
		desired,
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		withAsyncStartLimiter(limiter),
		withAsyncStartTracker(starts),
		withAsyncStartFollowUp(func() { close(released) }),
	); got != 1 {
		t.Fatalf("first woken = %d, want 1", got)
	}
	sp.waitForStarts(t, 1)
	if got := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{second},
		cfg,
		desired,
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		withAsyncStartLimiter(limiter),
		withAsyncStartTracker(starts),
	); got != 0 {
		t.Fatalf("second woken = %d, want 0 while shared limiter is full", got)
	}
	sp.ensureNoFurtherStart(t, 100*time.Millisecond)
	deferred, err := store.Get(second.info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := deferred.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("deferred last_woke_at = %q, want empty until limiter slot is reserved", got)
	}
	sp.release("worker-1")
	select {
	case <-released:
	case <-time.After(hangBudget):
		t.Fatal("the first async start never released its limiter slot")
	}
	if updated, err := store.Get(first.info.ID); err != nil || updated.Metadata["state"] != "active" {
		t.Fatalf("first async start did not commit active state before its release; metadata=%v err=%v", updated.Metadata, err)
	}
	if got := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{second},
		cfg,
		desired,
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		withAsyncStartLimiter(limiter),
		withAsyncStartTracker(starts),
	); got != 1 {
		t.Fatalf("second woken after release = %d, want 1", got)
	}
	started := sp.waitForStarts(t, 1)
	if len(started) != 1 || started[0] != "worker-2" {
		t.Fatalf("second start = %v, want [worker-2]", started)
	}
}

func TestExecutePlannedStartsTraced_AsyncLimiterDeferredStartDoesNotRunAfterCancel(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 20, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := newGatedStartProvider()
	t.Cleanup(func() { sp.release("worker") })
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}
	limiter := newAsyncStartLimiter(1)
	releaseLimiter, reserved, outcome := reserveAsyncStartSlot(context.Background(), limiter)
	if !reserved {
		t.Fatalf("reserve limiter = %s, want success", outcome)
	}
	ctx, cancel := context.WithCancel(context.Background())

	if got := executePlannedStartsTraced(
		ctx,
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		trackStarts,
		withAsyncStartLimiter(limiter),
	); got != 0 {
		t.Fatalf("woken = %d, want 0 while async limiter is full", got)
	}
	cancel()
	releaseLimiter()
	sp.ensureNoFurtherStart(t, 100*time.Millisecond)
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want empty because no async start was queued", got)
	}
}

func TestAsyncStartLimiterNilReceiverMethodsAreNoops(t *testing.T) {
	var limiter *asyncStartLimiter
	limiter.resize(5)
	if got := limiter.capacity(); got != 0 {
		t.Fatalf("nil limiter capacity = %d, want 0", got)
	}
	release, reserved, outcome := reserveAsyncStartSlot(context.Background(), limiter)
	if !reserved || outcome != "" {
		t.Fatalf("nil limiter reserve = reserved %v outcome %q, want success", reserved, outcome)
	}
	release()
}

func TestExecutePlannedStartsTracedCanceledContextDoesNotStart(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 5, 5, 12, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":       "worker",
			"template":           "worker",
			"state":              "asleep",
			"sleep_reason":       "idle",
			"wake_mode":          "fresh",
			"generation":         "1",
			"continuation_epoch": "1",
			"instance_token":     "tok-worker",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	sp := runtime.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	woken := executePlannedStartsTraced(
		ctx,
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		withAsyncStartTracker(&asyncStartTracker{}),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 after cancellation", woken)
	}
	for _, call := range sp.Calls {
		if call.Method == "Start" {
			t.Fatalf("unexpected Start after cancellation: calls=%+v", sp.Calls)
		}
	}
}

func TestReconcileSessionBeadsTracedCanceledContextDoesNotTouchProvider(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 5, 5, 12, 1, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":        "worker",
			"template":            "worker",
			"state":               "active",
			"started_config_hash": "hash",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	sp := runtime.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	woken := reconcileSessionBeadsTraced(
		ctx,
		testCity,
		[]beads.Bead{session},
		map[string]TemplateParams{"worker": tp},
		map[string]bool{"worker": true},
		cfg,
		sp,
		store,
		nil,
		nil,
		nil,
		nil,
		newDrainTracker(),
		map[string]int{"worker": 1},
		false,
		nil,
		"test-city",
		nil,
		clk,
		events.Discard,
		5*time.Second,
		time.Second,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		trackStarts,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 after cancellation", woken)
	}
	if len(sp.Calls) != 0 {
		t.Fatalf("provider calls after cancellation: %+v", sp.Calls)
	}
}

func TestCityRuntimeShutdownWaitsForTrackedAsyncStartsBeforeStopSnapshot(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 25, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := newShutdownWaitProvider()
	t.Cleanup(func() { sp.release("worker") })
	cfg := &config.City{
		Daemon: config.DaemonConfig{ShutdownTimeout: "500ms"},
		Agents: []config.Agent{{Name: "worker"}},
	}
	cr := &CityRuntime{
		cfg:                 cfg,
		sp:                  sp,
		rec:                 events.Discard,
		standaloneCityStore: store,
		asyncStartLimiter:   newAsyncStartLimiter(maxParallelStartsPerTick(cfg)),
		logPrefix:           "gc test",
		stdout:              ioDiscard{},
		stderr:              ioDiscard{},
	}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}
	if got := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		withAsyncStartLimiter(cr.ensureAsyncStartLimiter()),
		withAsyncStartTracker(&cr.asyncStarts),
	); got != 1 {
		t.Fatalf("woken = %d, want 1", got)
	}
	sp.waitForStarts(t, 1)

	shutdownDone := make(chan struct{})
	go func() {
		cr.shutdown()
		close(shutdownDone)
	}()
	select {
	case <-sp.listCalled:
		t.Fatal("shutdown listed running sessions before the async start completed")
	case <-shutdownDone:
		t.Fatal("shutdown returned before the async start completed")
	case <-time.After(100 * time.Millisecond):
	}

	sp.release("worker")
	awaitClose(t, shutdownDone, "shutdown finishing after the async start completed")
	select {
	case <-sp.listCalled:
	default:
		t.Fatal("shutdown did not list running sessions after waiting for async starts")
	}
	if sp.IsRunning("worker") {
		t.Fatal("shutdown should stop the runtime that the async start created")
	}
}

// lateAsyncStartShutdown is what forceShutdownLateAsyncStart leaves for its
// test to read.
type lateAsyncStartShutdown struct {
	sp     *lateAsyncStartListProvider
	cr     *CityRuntime
	cfg    *config.City
	store  beads.Store
	rowID  string
	city   string
	stderr *syncBuffer
}

// forceShutdownLateAsyncStart runs a forced controller shutdown over an async
// start of a row seeded with meta, whose runtime comes up after the first stop
// snapshot (a forced shutdown abandons its async-start wait and re-lists), and
// returns what it left, the shutdown's captured stderr with it, so a failure
// can print what the stop actually said.
//
// With cancelFirst, the start's context is canceled before the shutdown runs,
// as the supervisor cancels a city's context before its shutdown
// (stopManagedCity), and the provider records the row its stop finds
// (lateAsyncStartListProvider's readRow).
func forceShutdownLateAsyncStart(t *testing.T, meta map[string]string, cancelFirst bool) lateAsyncStartShutdown {
	t.Helper()
	testCity := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 26, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:       "gc-worker",
		Title:    "worker",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: meta,
	})
	if err != nil {
		t.Fatal(err)
	}
	var readRow func() map[string]string
	if cancelFirst {
		readRow = func() map[string]string {
			b, err := store.Get(session.ID)
			if err != nil {
				return map[string]string{"read_error": err.Error()}
			}
			return maps.Clone(b.Metadata)
		}
	}
	sp := newLateAsyncStartListProvider(readRow)
	cfg := &config.City{
		Daemon: config.DaemonConfig{ShutdownTimeout: "500ms"},
		Agents: []config.Agent{{Name: "worker"}},
	}
	forceStop := &atomic.Bool{}
	forceStop.Store(true)
	stderr := newSyncBuffer()
	cr := &CityRuntime{
		cfg:                 cfg,
		sp:                  sp,
		rec:                 events.Discard,
		standaloneCityStore: store,
		asyncStartLimiter:   newAsyncStartLimiter(maxParallelStartsPerTick(cfg)),
		forceStopShutdown:   forceStop,
		logPrefix:           "gc test",
		stdout:              ioDiscard{},
		stderr:              stderr,
	}
	startCtx, cancelStart := context.WithCancel(context.Background())
	t.Cleanup(cancelStart)
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}
	if got := executePlannedStartsTraced(
		startCtx,
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		withAsyncStartLimiter(cr.ensureAsyncStartLimiter()),
		withAsyncStartTracker(&cr.asyncStarts),
	); got != 1 {
		t.Fatalf("woken = %d, want 1", got)
	}
	sp.waitForStarts(t, 1)

	if cancelFirst {
		cancelStart()
	}
	cr.shutdown()
	return lateAsyncStartShutdown{sp: sp, cr: cr, cfg: cfg, store: store, rowID: session.ID, city: testCity, stderr: stderr}
}

func TestCityRuntimeForceShutdownRelistsLateAsyncStart(t *testing.T) {
	run := forceShutdownLateAsyncStart(t, creatingMeta(map[string]string{
		"session_name":         "worker",
		"template":             "worker",
		"generation":           "1",
		"continuation_epoch":   "1",
		"instance_token":       "tok-worker",
		"pending_create_claim": "true",
	}), false)

	if run.sp.IsRunning("worker") {
		t.Fatalf("force shutdown missed late async-started runtime; stderr:\n%s", run.stderr)
	}
	if run.sp.listCalls < 2 {
		t.Fatalf("ListRunning calls = %d, want a second snapshot for force async-start cleanup", run.sp.listCalls)
	}
}

// ga-fqdzdy in the stop's own order: the supervisor cancels the city's context
// before its shutdown runs, so a start whose provider Start launched the
// runtime never commits, and the forced shutdown's late relist reaches that
// runtime while its row still reads creating. Suspend refused that row before
// any teardown, so the stop errored and the live runtime survived it. The stop
// writes nothing to the row: the start leaves it creating with its in-flight
// marker, which the next start's stuck-creating reap keeps for the reconciler
// to relaunch (TestSweepStopOfAnAbandonedStartKeepsItForTheNextStart).
func TestCityRuntimeForceShutdownStopsALateStartItCanceled(t *testing.T) {
	run := forceShutdownLateAsyncStart(t, map[string]string{
		"session_name":       "worker",
		"template":           "worker",
		"session_origin":     "manual",
		"state":              "asleep",
		"generation":         "1",
		"continuation_epoch": "1",
		"instance_token":     "tok-worker",
	}, true)

	if run.sp.IsRunning("worker") {
		t.Fatalf("force shutdown missed the late started runtime; stderr:\n%s", run.stderr)
	}
	if msg := run.stderr.String(); strings.Contains(msg, "illegal transition") {
		t.Fatalf("force shutdown hit an illegal transition stopping a still-creating row; stderr:\n%s", msg)
	}
	row, stopped := run.sp.rowAtStop()
	if !stopped || row["state"] != "creating" || row["last_woke_at"] == "" {
		t.Fatalf("row as the late relist's stop found it = %v (stopped %v), want creating with its start's last_woke_at; stderr:\n%s", row, stopped, run.stderr)
	}
	if !run.cr.asyncStarts.wait(hangBudget) {
		t.Fatal("the canceled start did not settle")
	}
	if settled := mustGetBead(t, run.store, run.rowID).Metadata; !maps.Equal(settled, row) {
		t.Fatalf("row after the canceled start settled = %v, want it as the stop found it %v", settled, row)
	}
	reapClk := &clock.Fake{Time: time.Now().UTC().Add(2 * time.Minute)}
	var log bytes.Buffer
	if n := reapStaleSessionBeads(run.city, run.store, testSeatWork(run.city, run.cfg, run.store, nil), run.sp, newDrainTracker(), nil, reapClk, &log); n != 0 {
		t.Fatalf("the next start's reap closed %d row(s) the stop left creating: %s", n, log.String())
	}
}

func TestExecutePlannedStartsTraced_AsyncPrepareFailureClearsPreWakeLease(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	store := &failSetMetadataStore{MemStore: beads.NewMemStore(), failKey: "session_key"}
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 27, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := newGatedStartProvider()
	t.Cleanup(func() { sp.release("worker") })
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := TemplateParams{
		Command:          "worker",
		SessionName:      "worker",
		TemplateName:     "worker",
		ResolvedProvider: &config.ResolvedProvider{SessionIDFlag: "--session-id"},
	}
	if got := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		trackStarts,
	); got != 0 {
		t.Fatalf("woken = %d, want 0 when async preparation fails after preWake", got)
	}
	sp.ensureNoFurtherStart(t, 100*time.Millisecond)
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared after async preparation failure", got)
	}
}

func TestExecutePlannedStartsTraced_CircuitTripDoesNotCommitPreWakeMetadata(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 28, 0, time.UTC)}
	const identity = "test-city/worker"
	originalLastWokeAt := clk.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":               "worker",
			"template":                   "worker",
			"generation":                 "7",
			"continuation_epoch":         "3",
			"continuation_reset_pending": "true",
			"instance_token":             "tok-worker",
			"last_woke_at":               originalLastWokeAt,
			"pending_create_claim":       "true",
			"wake_mode":                  "fresh",
			"session_key":                "fresh-key-123",
			"started_config_hash":        "started-config-before-reset",
			"started_live_hash":          "started-live-before-reset",
			"live_hash":                  "live-before-reset",
			"startup_dialog_verified":    "true",
			namedSessionIdentityMetadata: identity,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	cb := newSessionCircuitBreaker(sessionCircuitBreakerConfig{
		Window:      10 * time.Minute,
		MaxRestarts: 1,
		ResetAfter:  20 * time.Minute,
	})
	setSessionCircuitBreakerForTest(t, cb)
	cb.RecordRestart(identity, clk.Now().Add(-time.Minute))
	sp := newGatedStartProvider()
	t.Cleanup(func() { sp.release("worker") })
	maxRestarts := 1
	cfg := &config.City{
		Daemon: config.DaemonConfig{
			SessionCircuitBreaker:            true,
			SessionCircuitBreakerMaxRestarts: &maxRestarts,
			SessionCircuitBreakerWindow:      "10m",
			SessionCircuitBreakerResetAfter:  "20m",
		},
		Agents: []config.Agent{{Name: "worker"}},
	}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}

	if got := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
	); got != 0 {
		t.Fatalf("woken = %d, want 0 when circuit trip suppresses start", got)
	}
	sp.ensureNoFurtherStart(t, 100*time.Millisecond)
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["generation"]; got != "7" {
		t.Fatalf("generation = %q, want unchanged", got)
	}
	if got := updated.Metadata["instance_token"]; got != "tok-worker" {
		t.Fatalf("instance_token = %q, want unchanged", got)
	}
	if got := updated.Metadata["continuation_epoch"]; got != "3" {
		t.Fatalf("continuation_epoch = %q, want unchanged", got)
	}
	if got := updated.Metadata["continuation_reset_pending"]; got != "true" {
		t.Fatalf("continuation_reset_pending = %q, want unchanged", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want unchanged", got)
	}
	if got := updated.Metadata["wake_mode"]; got != "fresh" {
		t.Fatalf("wake_mode = %q, want unchanged", got)
	}
	if got := updated.Metadata["last_woke_at"]; got != originalLastWokeAt {
		t.Fatalf("last_woke_at = %q, want unchanged %q", got, originalLastWokeAt)
	}
	if got := updated.Metadata["session_key"]; got != "fresh-key-123" {
		t.Fatalf("session_key = %q, want unchanged", got)
	}
	if got := updated.Metadata["started_config_hash"]; got != "started-config-before-reset" {
		t.Fatalf("started_config_hash = %q, want unchanged", got)
	}
	if got := updated.Metadata["started_live_hash"]; got != "started-live-before-reset" {
		t.Fatalf("started_live_hash = %q, want unchanged", got)
	}
	if got := updated.Metadata["live_hash"]; got != "live-before-reset" {
		t.Fatalf("live_hash = %q, want unchanged", got)
	}
	if got := updated.Metadata["startup_dialog_verified"]; got != "true" {
		t.Fatalf("startup_dialog_verified = %q, want unchanged", got)
	}
}

func TestExecutePlannedStartsTraced_AsyncRequestsFollowUpAfterCommit(t *testing.T) {
	testCity, trackStarts := asyncStartCity(t)
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 30, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := newGatedStartProvider()
	t.Cleanup(func() { sp.release("worker") })
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}
	followUp := make(chan struct{}, 1)

	woken := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp}},
		cfg,
		map[string]TemplateParams{"worker": tp},
		sp,
		store,
		"test-city",
		testCity,
		clk,
		events.Discard,
		time.Minute,
		ioDiscard{},
		ioDiscard{},
		nil,
		withAsyncStartExecution(),
		trackStarts,
		withAsyncStartFollowUp(func() {
			select {
			case followUp <- struct{}{}:
			default:
			}
		}),
	)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}
	sp.waitForStarts(t, 1)
	select {
	case <-followUp:
		t.Fatal("follow-up requested before async provider start finished")
	case <-time.After(100 * time.Millisecond):
	}

	sp.release("worker")
	awaitClose(t, followUp, "async completion follow-up arriving")
}

func TestAllDependenciesAliveForTemplate_TreatsPendingCreateDependencyAsNotAlive(t *testing.T) {
	store := beads.NewMemStore()
	now := time.Now().UTC()
	dep, err := store.Create(beads.Bead{
		ID:     "gc-db",
		Title:  "db",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "db",
			"template":             "db",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "tok-db",
			"pending_create_claim": "true",
			"last_woke_at":         now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "db", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	desired := map[string]TemplateParams{
		"worker": {Command: "worker", SessionName: "worker", TemplateName: "worker"},
		"db":     {Command: "db", SessionName: "db", TemplateName: "db"},
	}

	if allDependenciesAliveForTemplate("worker", cfg, desired, sp, "test-city", store) {
		t.Fatal("worker dependency should stay blocked while db start is still in flight")
	}
	if err := store.SetMetadataBatch(dep.ID, map[string]string{
		"state":                string(sessionpkg.StateActive),
		"pending_create_claim": "",
		"creation_complete_at": now.Add(time.Second).Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if !allDependenciesAliveForTemplate("worker", cfg, desired, sp, "test-city", store) {
		t.Fatal("worker dependency should be alive after db start is committed")
	}
}

func TestDependencySessionStartInFlightIgnoresClosedMetadataMatches(t *testing.T) {
	now := time.Now().UTC()
	store := beads.NewMemStore()
	created, err := store.Create(beads.Bead{
		Title:  "db",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "db",
			"template":             "db",
			"pending_create_claim": "true",
			"last_woke_at":         now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	// Close it: a failed-create bead that never completed startup. The open-session
	// Info union excludes closed beads, so it must not count as an in-flight start.
	if err := store.Close(created.ID); err != nil {
		t.Fatalf("close session bead: %v", err)
	}

	if dependencySessionStartInFlight(store, "db", &config.City{}, clock.Real{}, newDependencyProbePass(context.Background(), "", io.Discard)) {
		t.Fatal("closed failed-create bead should not count as an in-flight dependency start")
	}
}

func TestDependencySessionStartInFlightFailsClosedOnSessionListError(t *testing.T) {
	store := &listErrorStore{Store: beads.NewMemStore()}
	if !dependencySessionStartInFlight(store, "db", &config.City{}, clock.Real{}, newDependencyProbePass(context.Background(), "", io.Discard)) {
		t.Fatal("session list errors should block dependent starts until the store recovers")
	}
}

func TestPendingCreateStartInFlight_ZeroStartupTimeoutUsesRecoveryLease(t *testing.T) {
	now := time.Date(2026, 4, 26, 12, 1, 40, 0, time.UTC)
	recent := sessionpkg.Info{
		PendingCreateClaim: true,
		LastWokeAt:         now.Add(-10 * time.Second).Format(time.RFC3339),
	}
	if !pendingCreateStartInFlightInfo(recent, &clock.Fake{Time: now}, 0) {
		t.Fatal("explicit zero startup timeout should still use a finite recovery lease while recent")
	}
	stale := sessionpkg.Info{
		PendingCreateClaim: true,
		LastWokeAt:         now.Add(-24 * time.Hour).Format(time.RFC3339),
	}
	if pendingCreateStartInFlightInfo(stale, &clock.Fake{Time: now}, 0) {
		t.Fatal("explicit zero startup timeout should not suppress recovery forever")
	}
}

func TestAsyncStartTrackerWaitZeroDoesNotBlock(t *testing.T) {
	var tracker asyncStartTracker
	done, ok := tracker.start()
	if !ok {
		t.Fatal("tracker should accept work before shutdown")
	}
	if tracker.wait(0) {
		t.Fatal("zero-timeout wait should not report completion while async work is still running")
	}
	done()
	if !tracker.wait(time.Second) {
		t.Fatal("tracker should report completion after async work finishes")
	}
}

func TestReconcileSessionBeads_RollsBackPendingCreateWhenRuntimeTokenMismatches(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 1, 45, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-new",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "tok-old"); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_RUNTIME_EPOCH", "1"); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := TemplateParams{Command: "worker", SessionName: "worker", TemplateName: "worker"}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		t.TempDir(),
		[]beads.Bead{session},
		map[string]TemplateParams{"worker": tp},
		configuredSessionNames(cfg, "test-city", store),
		cfg,
		sp,
		store,
		nil,
		nil,
		nil,
		nil,
		newDrainTracker(),
		map[string]int{"worker": 1},
		false,
		map[string]bool{"worker": true},
		"test-city",
		nil,
		clk,
		events.Discard,
		time.Minute,
		0,
		ioDiscard{},
		ioDiscard{},
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "closed" {
		t.Fatalf("status = %q, want closed so stale runtime is not recovered", updated.Status)
	}
}

func TestReconcileSessionBeads_SkipsPendingCreateStartAlreadyInFlight(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 0, 30, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	// The start in flight holds the row's runtime lease, as every start does
	// from before its PreWake through its commit (mc-5a1ma).
	city := t.TempDir()
	inFlight, err := sessionpkg.TryRuntimeLease(sessionFrontDoor(store), sessionpkg.RuntimeLeaseRequest{City: city, Name: "worker", ID: session.ID, TTL: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer inFlight.Release()
	session = mustGetBead(t, store, session.ID)
	sp := newGatedStartProvider()
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	tp := TemplateParams{
		Command:      "worker",
		SessionName:  "worker",
		TemplateName: "worker",
	}
	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		city,
		[]beads.Bead{session},
		map[string]TemplateParams{"worker": tp},
		configuredSessionNames(cfg, "", store),
		cfg,
		sp,
		store,
		nil,
		nil,
		nil,
		nil,
		newDrainTracker(),
		map[string]int{"worker": 1},
		false,
		map[string]bool{"worker": true},
		"test-city",
		nil,
		clk,
		events.Discard,
		time.Minute,
		0,
		ioDiscard{},
		ioDiscard{},
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 while start is already in flight", woken)
	}
	sp.ensureNoFurtherStart(t, 100*time.Millisecond)
}

func TestCommitAsyncStartResult_IgnoresStaleSessionSnapshot(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 2, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-old",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadataBatch(session.ID, map[string]string{
		"generation":     "3",
		"instance_token": "tok-new",
	}); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if commitAsyncStartResultWithContext(context.Background(), result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("stale async start result should not commit")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["state"]; got != "creating" {
		t.Fatalf("state = %q, want creating", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want true", got)
	}
	if got := updated.Metadata["instance_token"]; got != "tok-new" {
		t.Fatalf("instance_token = %q, want tok-new", got)
	}
}

func TestCommitAsyncStartResult_IgnoresClosedSessionSnapshot(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 2, 30, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(session.ID); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if commitAsyncStartResultWithContext(context.Background(), result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("closed async start result should not commit")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "closed" {
		t.Fatalf("status = %q, want closed", updated.Status)
	}
	if got := updated.Metadata["state"]; got != "creating" {
		t.Fatalf("state = %q, want creating", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want true", got)
	}
}

func TestCommitAsyncStartResult_StopsMatchingRuntimeForStaleSnapshot(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 2, 45, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-old",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadataBatch(session.ID, map[string]string{
		"generation":     "3",
		"instance_token": "tok-new",
	}); err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "tok-old"); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_RUNTIME_EPOCH", "2"); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if commitAsyncStartResultWithContext(context.Background(), result, sp, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("stale async start result should not commit")
	}
	if sp.IsRunning("worker") {
		t.Fatal("stale runtime with matching old session metadata should be stopped")
	}
}

func TestAsyncStartIdentityMatches(t *testing.T) {
	cases := []struct {
		name     string
		prepared map[string]string
		current  map[string]string
		want     bool
	}{
		{
			name:     "matching token wins over generation drift",
			prepared: map[string]string{"generation": "2", "instance_token": "tok-X"},
			current:  map[string]string{"generation": "5", "instance_token": "tok-X"},
			want:     true,
		},
		{
			name:     "token mismatch is stale",
			prepared: map[string]string{"generation": "2", "instance_token": "tok-old"},
			current:  map[string]string{"generation": "2", "instance_token": "tok-new"},
			want:     false,
		},
		{
			name:     "matching tokens with no generation",
			prepared: map[string]string{"instance_token": "tok-X"},
			current:  map[string]string{"instance_token": "tok-X"},
			want:     true,
		},
		{
			name:     "missing current token with prepared token is stale",
			prepared: map[string]string{"instance_token": "tok-X"},
			current:  map[string]string{},
			want:     false,
		},
		{
			name:     "no prepared token falls back to generation match",
			prepared: map[string]string{"generation": "2"},
			current:  map[string]string{"generation": "2"},
			want:     true,
		},
		{
			name:     "no prepared token falls back to generation mismatch",
			prepared: map[string]string{"generation": "2"},
			current:  map[string]string{"generation": "3"},
			want:     false,
		},
		{
			name:     "no prepared metadata at all matches anything",
			prepared: map[string]string{},
			current:  map[string]string{"generation": "9", "instance_token": "tok-Z"},
			want:     true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prepared := sessionpkg.Info{Generation: tc.prepared["generation"], InstanceToken: tc.prepared["instance_token"]}
			current := sessionpkg.Info{Generation: tc.current["generation"], InstanceToken: tc.current["instance_token"]}
			if got := asyncStartIdentityMatchesInfo(prepared, current); got != tc.want {
				t.Fatalf("asyncStartIdentityMatches = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAsyncStartSessionStillCurrent_GenerationDriftWithMatchingToken(t *testing.T) {
	// Regression test: a wave that runs longer than concurrent reconciler
	// phases will see the bead's generation bumped (e.g. healing writes)
	// before the async result returns. Generation drift alone must not
	// invalidate the result — the instance_token is the authoritative
	// session identity. Without this guarantee, pool sessions stay stuck
	// in state=creating with pending_create_claim=true forever.
	prepared := sessionpkg.Info{
		Generation:    "2",
		InstanceToken: "tok-X",
		MetadataState: "creating",
	}
	current := sessionpkg.Info{
		Generation:    "7",
		InstanceToken: "tok-X",
		MetadataState: "creating",
	}
	if !asyncStartSessionStillCurrentInfo(prepared, current) {
		t.Fatal("generation drift with matching instance_token must not be considered stale")
	}
	if asyncStartStaleRuntimeCleanupAllowedInfo(prepared, current) {
		t.Fatal("matching instance_token must protect the runtime from cleanup despite generation drift")
	}
}

func TestAsyncStartSessionStillCurrent_TokenMismatchIsStale(t *testing.T) {
	prepared := sessionpkg.Info{
		Generation:    "2",
		InstanceToken: "tok-old",
		MetadataState: "creating",
	}
	current := sessionpkg.Info{
		Generation:    "3",
		InstanceToken: "tok-new",
		MetadataState: "creating",
	}
	if asyncStartSessionStillCurrentInfo(prepared, current) {
		t.Fatal("instance_token mismatch must be detected as stale")
	}
	if !asyncStartStaleRuntimeCleanupAllowedInfo(prepared, current) {
		t.Fatal("instance_token mismatch must allow runtime cleanup")
	}
}

func TestAsyncStartSessionStillCurrent_PendingCreateClearedAfterAttachIsNotStale(t *testing.T) {
	// Regression test: confirmLiveSessionState (called by ensureRunning when
	// an attach finds the session already running) advances state to "active"
	// and clears pending_create_claim. If that race wins against the async
	// start result commit, the prepared bead still carries pcc="true" but
	// current has pcc="" and state="active". The previous logic rejected the
	// commit on the rollback drift check. The result was a stuck bead missing
	// creation_complete_at and other start metadata, even though the spawn
	// had succeeded.
	//
	// Fix: when current state has advanced to active or awake, the spawn
	// already succeeded; commit the start result regardless of pcc drift.
	prepared := sessionpkg.Info{
		InstanceToken:      "tok-Z",
		Generation:         "2",
		MetadataState:      "creating",
		PendingCreateClaim: true,
	}
	// pending_create_claim cleared by confirmLiveSessionState
	current := sessionpkg.Info{
		InstanceToken: "tok-Z",
		Generation:    "3",
		MetadataState: "active",
	}
	if !asyncStartSessionStillCurrentInfo(prepared, current) {
		t.Fatal("session that advanced to active mid-flight must not be considered stale even when pcc was cleared")
	}
	if asyncStartStaleRuntimeCleanupAllowedInfo(prepared, current) {
		t.Fatal("session that advanced to active must not allow runtime cleanup")
	}
}

func TestAsyncStartSessionStillCurrent_PendingCreateClearedAfterAwakeIsNotStale(t *testing.T) {
	prepared := sessionpkg.Info{
		InstanceToken:      "tok-awake",
		Generation:         "2",
		MetadataState:      "creating",
		PendingCreateClaim: true,
	}
	current := sessionpkg.Info{
		InstanceToken: "tok-awake",
		Generation:    "8",
		MetadataState: "awake",
	}
	if !asyncStartSessionStillCurrentInfo(prepared, current) {
		t.Fatal("session that advanced to awake mid-flight must not be considered stale even when pcc was cleared")
	}
	if asyncStartStaleRuntimeCleanupAllowedInfo(prepared, current) {
		t.Fatal("session that advanced to awake must not allow runtime cleanup")
	}
}

func TestAsyncStartSessionStillCurrent_RollbackPendingCreateStillWorksWhenNotActive(t *testing.T) {
	// Defensive: if pcc was cleared but state has NOT advanced to active/awake
	// (still creating/asleep), the original rollback drift check still fires.
	// This protects the prior intent: another phase decided to roll back the
	// spawn, our result must not stomp on that decision.
	prepared := sessionpkg.Info{
		InstanceToken:      "tok-Y",
		Generation:         "2",
		MetadataState:      "creating",
		PendingCreateClaim: true,
	}
	current := sessionpkg.Info{
		InstanceToken: "tok-Y",
		Generation:    "3",
		MetadataState: "creating",
	}
	if asyncStartSessionStillCurrentInfo(prepared, current) {
		t.Fatal("pcc cleared while state still creating must be treated as rollback (stale)")
	}
}

// TestRollbackPendingCreateUsesSingleTransactionForAllWrites pins ga-igcny0.1.1:
// the last_woke_at clear, the conditional session_name clear, and the
// failed-create terminal close must land inside exactly one store.Tx call,
// not as three independent direct writes that could observably split under
// a real transactional backend.
func TestRollbackPendingCreateUsesSingleTransactionForAllWrites(t *testing.T) {
	store := newTxSpyStore()
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":          "worker",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"last_woke_at":          now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	batch := rollbackPendingCreate(context.Background(), info, sessionFrontDoor(store), now, ioDiscard{})

	if store.txCalls != 1 {
		t.Fatalf("txCalls = %d, want 1", store.txCalls)
	}
	if store.directSetMetadataBatch != 0 {
		t.Fatalf("directSetMetadataBatch = %d, want 0 (all metadata writes must happen inside the Tx)", store.directSetMetadataBatch)
	}
	if store.directSetMetadata != 0 {
		t.Fatalf("directSetMetadata = %d, want 0 (last_woke_at/session_name clears must happen inside the Tx, not via a direct single-key write)", store.directSetMetadata)
	}
	if store.directClose != 0 {
		t.Fatalf("directClose = %d, want 0 (close must happen inside the Tx)", store.directClose)
	}
	if store.directUpdate != 0 {
		t.Fatalf("directUpdate = %d, want 0", store.directUpdate)
	}

	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "closed" {
		t.Fatalf("Status = %q, want closed", got.Status)
	}
	if got.Metadata["state"] != string(sessionpkg.StateFailedCreate) {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], sessionpkg.StateFailedCreate)
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared", got.Metadata["last_woke_at"])
	}
	if got.Metadata["session_name"] != "" {
		t.Fatalf("session_name = %q, want cleared", got.Metadata["session_name"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}

	if batch["last_woke_at"] != "" {
		t.Fatalf("returned batch last_woke_at = %q, want cleared", batch["last_woke_at"])
	}
	if batch["session_name"] != "" {
		t.Fatalf("returned batch session_name = %q, want cleared", batch["session_name"])
	}
}

// TestRollbackPendingCreateIsNoopOnAlreadyClosedBead pins ga-igcny0.1.1: once
// closeFailedCreateBeadInTx is folded directly into rollbackPendingCreate's
// own Tx, the implicit already-closed guard closeBead used to provide is no
// longer reached through — so rollbackPendingCreate must carry its own
// upfront guard, or a retried rollback against a terminal bead would still
// clear last_woke_at/session_name on every tick.
func TestRollbackPendingCreateIsNoopOnAlreadyClosedBead(t *testing.T) {
	store := newTxSpyStore()
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	wokeAt := now.Format(time.RFC3339)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name_explicit": "true",
			"last_woke_at":          wokeAt,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MemStore.Close(b.ID); err != nil {
		t.Fatal(err)
	}

	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	rollbackPendingCreate(context.Background(), info, sessionFrontDoor(store), now, ioDiscard{})

	if store.txCalls != 0 {
		t.Fatalf("txCalls = %d, want 0 (already-closed bead must be a no-op)", store.txCalls)
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["last_woke_at"] != wokeAt {
		t.Fatalf("last_woke_at = %q, want unchanged %q (guard must fire before any writes)", got.Metadata["last_woke_at"], wokeAt)
	}
}

// TestRollbackPendingCreateClearingClaimUsesSingleTransactionForAllWrites pins
// ga-igcny0.1.1 for the clearing-claim sibling (the configured-named-session
// rollback path reached via clearClaim=true). Its last_woke_at clear, the
// conditional session_name clear, and the failed-create terminal close must land
// inside exactly one store.Tx call, matching rollbackPendingCreate — never as
// independent direct writes that could leave an open creating bead with its
// runtime name already cleared when the close fails.
func TestRollbackPendingCreateClearingClaimUsesSingleTransactionForAllWrites(t *testing.T) {
	store := newTxSpyStore()
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":          "worker",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"last_woke_at":          now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	batch := rollbackPendingCreateClearingClaim(context.Background(), info, sessionFrontDoor(store), now, ioDiscard{})

	if store.txCalls != 1 {
		t.Fatalf("txCalls = %d, want 1", store.txCalls)
	}
	if store.directSetMetadataBatch != 0 {
		t.Fatalf("directSetMetadataBatch = %d, want 0 (all metadata writes must happen inside the Tx)", store.directSetMetadataBatch)
	}
	if store.directSetMetadata != 0 {
		t.Fatalf("directSetMetadata = %d, want 0 (last_woke_at/session_name clears must happen inside the Tx, not via a direct single-key write)", store.directSetMetadata)
	}
	if store.directClose != 0 {
		t.Fatalf("directClose = %d, want 0 (close must happen inside the Tx)", store.directClose)
	}
	if store.directUpdate != 0 {
		t.Fatalf("directUpdate = %d, want 0", store.directUpdate)
	}

	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "closed" {
		t.Fatalf("Status = %q, want closed", got.Status)
	}
	if got.Metadata["state"] != string(sessionpkg.StateFailedCreate) {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], sessionpkg.StateFailedCreate)
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared", got.Metadata["last_woke_at"])
	}
	if got.Metadata["session_name"] != "" {
		t.Fatalf("session_name = %q, want cleared", got.Metadata["session_name"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}

	// The clearing-claim sibling additionally folds the failed-create ClosePatch
	// and claim clears onto the snapshot (Step 6d write-returns-Info), matching
	// what closeFailedCreateBeadInTx wrote to the store.
	if batch["last_woke_at"] != "" {
		t.Fatalf("returned batch last_woke_at = %q, want cleared", batch["last_woke_at"])
	}
	if batch["session_name"] != "" {
		t.Fatalf("returned batch session_name = %q, want cleared", batch["session_name"])
	}
	if batch["state"] != string(sessionpkg.StateFailedCreate) {
		t.Fatalf("returned batch state = %q, want %q (ClosePatch fold missing)", batch["state"], sessionpkg.StateFailedCreate)
	}
	if _, ok := batch["closed_at"]; !ok {
		t.Fatal("returned batch missing closed_at (ClosePatch fold missing)")
	}
	if v, ok := batch["pending_create_claim"]; !ok || v != "" {
		t.Fatalf("returned batch pending_create_claim = %q present=%v, want empty-string clear", v, ok)
	}
	if v, ok := batch["pending_create_started_at"]; !ok || v != "" {
		t.Fatalf("returned batch pending_create_started_at = %q present=%v, want empty-string clear", v, ok)
	}
}

// TestRollbackPendingCreateClearingClaimIsNoopOnAlreadyClosedBead pins
// ga-igcny0.1.1: the clearing-claim sibling now shares rollbackPendingCreate's
// upfront already-closed guard, so a retried rollback against a terminal bead
// performs no Tx and leaves last_woke_at/session_name untouched instead of
// re-clearing them every tick.
func TestRollbackPendingCreateClearingClaimIsNoopOnAlreadyClosedBead(t *testing.T) {
	store := newTxSpyStore()
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	wokeAt := now.Format(time.RFC3339)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":          "worker",
			"session_name_explicit": "true",
			"last_woke_at":          wokeAt,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MemStore.Close(b.ID); err != nil {
		t.Fatal(err)
	}

	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	batch := rollbackPendingCreateClearingClaim(context.Background(), info, sessionFrontDoor(store), now, ioDiscard{})

	if batch != nil {
		t.Fatalf("returned batch = %v, want nil (already-closed bead must be a no-op)", batch)
	}
	if store.txCalls != 0 {
		t.Fatalf("txCalls = %d, want 0 (already-closed bead must be a no-op)", store.txCalls)
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["last_woke_at"] != wokeAt {
		t.Fatalf("last_woke_at = %q, want unchanged %q (guard must fire before any writes)", got.Metadata["last_woke_at"], wokeAt)
	}
	if got.Metadata["session_name"] != "worker" {
		t.Fatalf("session_name = %q, want unchanged %q (guard must fire before any writes)", got.Metadata["session_name"], "worker")
	}
}

// TestRollbackPendingCreateClearingClaimReturnsNilWhenTxFails pins
// ga-igcny0.1.1's partial-failure contract for the clearing-claim sibling: when
// the in-Tx metadata batch fails, the rollback reports failure (nil fold and a
// diagnostic) and does not report the bead closed, rather than mirroring a
// partial rollback whose still-open bead has its runtime name already cleared.
func TestRollbackPendingCreateClearingClaimReturnsNilWhenTxFails(t *testing.T) {
	store := &failingMetadataBatchStore{MemStore: beads.NewMemStore()}
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":          "worker",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"last_woke_at":          now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	store.failBatch = true

	var stderr bytes.Buffer
	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	batch := rollbackPendingCreateClearingClaim(context.Background(), info, sessionFrontDoor(store), now, &stderr)

	if batch != nil {
		t.Fatalf("returned batch = %v, want nil when the Tx metadata batch fails", batch)
	}
	if stderr.Len() == 0 {
		t.Fatal("expected a diagnostic on stderr when the Tx fails")
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == "closed" {
		t.Fatal("bead must not be reported closed when the rollback Tx failed")
	}
}

// TestRollbackPendingCreateClearingClaimKeepsSessionNameWhenCloseFails proves the
// non-atomic-store safety the adoption review asked for (ga-igcny0.1.1): the
// session_name clear is ordered AFTER the failed-create close, so when the close
// itself fails on a store whose Tx runs callbacks sequentially without rollback
// (here a failingCloseStore over a MemStore), the bead is never left OPEN with
// its runtime name cleared. The pending_create_claim clear still lands -- it
// rides inside closeFailedCreateBeadInTx before the close -- so a stale claim
// cannot ping-pong the reconciler.
func TestRollbackPendingCreateClearingClaimKeepsSessionNameWhenCloseFails(t *testing.T) {
	store := &failingCloseStore{MemStore: beads.NewMemStore()}
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":          "worker",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"last_woke_at":          now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	batch := rollbackPendingCreateClearingClaim(context.Background(), info, sessionFrontDoor(store), now, &stderr)
	if batch != nil {
		t.Fatalf("returned batch = %v, want nil when the failed-create close fails", batch)
	}
	if stderr.Len() == 0 {
		t.Fatal("expected a diagnostic on stderr when the close fails")
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == "closed" {
		t.Fatal("bead must not be reported closed when the close failed")
	}
	if got.Metadata["session_name"] != "worker" {
		t.Fatalf("session_name = %q, want \"worker\": a failed close must not strand an open bead with its runtime name cleared (ga-igcny0.1.1)", got.Metadata["session_name"])
	}
	// The claim clear rides inside the close (before it), so it lands even when
	// the close then fails -- preventing reconciler ping-pong, matching
	// TestCloseBeadClearsPendingCreateClaimEvenWhenCloseFails.
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared even on close failure", got.Metadata["pending_create_claim"])
	}
}

// TestRollbackPendingCreateClearingClaimRunsRetiredCleanupWhenPostCloseFails
// proves the non-atomic-store cleanup safety the attempt-3 adoption review asked
// for. On a store whose Tx runs callbacks sequentially without rollback, the
// pre-close last_woke_at clear and the failed-create Close can persist and then
// the post-close session_name clear can fail, leaving the bead genuinely closed.
// The failing tick must still run retired-session cleanup for that now-closed
// bead: the next rollback tick short-circuits on the already-closed guard and
// would otherwise leave the closed session's waits (and extmsg bindings)
// stranded. On the atomic production store a failed Tx rolls the close back, so
// the bead reads not-closed and this cleanup is correctly skipped there.
func TestRollbackPendingCreateClearingClaimRunsRetiredCleanupWhenPostCloseFails(t *testing.T) {
	store := &failPostCloseSessionNameStore{MemStore: beads.NewMemStore()}
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":          "worker",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"last_woke_at":          now.Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	// A pending wait attached to the session bead. Retired-session cleanup must
	// cancel it even though the rollback Tx reported failure.
	wait, err := store.Create(beads.Bead{
		Title:  "wait",
		Type:   waitBeadType,
		Labels: []string{waitBeadLabel, "session:" + b.ID},
		Metadata: map[string]string{
			"session_id": b.ID,
			"state":      waitStatePending,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	info := sessionpkg.Info{ID: b.ID, SessionNameExplicit: b.Metadata["session_name_explicit"]}
	batch := rollbackPendingCreateClearingClaim(context.Background(), info, sessionFrontDoor(store), now, &stderr)
	if batch != nil {
		t.Fatalf("returned batch = %v, want nil when the post-close write fails", batch)
	}
	if stderr.Len() == 0 {
		t.Fatal("expected a diagnostic on stderr when the post-close write fails")
	}

	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The non-atomic partial close: the failed-create Close landed (bead closed)
	// but the post-close session_name clear did not.
	if got.Status != "closed" {
		t.Fatalf("bead status = %q, want closed: the failed-create Close persists on a non-atomic store", got.Status)
	}
	if got.Metadata["session_name"] != "worker" {
		t.Fatalf("session_name = %q, want \"worker\": the post-close clear failed", got.Metadata["session_name"])
	}
	// The key assertion: retired-session cleanup ran for the now-closed bead, so
	// the pending wait was canceled rather than stranded. Without the txErr-branch
	// cleanup this wait stays pending because the next rollback tick returns on
	// the already-closed guard before cleanup.
	gotWait, err := store.Get(wait.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotWait.Status != "closed" || gotWait.Metadata["state"] != waitStateCanceled {
		t.Fatalf("wait status/state = %q/%q, want closed/%s: retired-session cleanup must run after a partial non-atomic close", gotWait.Status, gotWait.Metadata["state"], waitStateCanceled)
	}
}

func TestCommitAsyncStartResult_GenerationDriftWithMatchingTokenCommits(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-X",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Concurrent reconciler phase bumps the generation while the async
	// start is in flight. Token does not change.
	if err := store.SetMetadata(session.ID, "generation", "5"); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
			coreHash: "core-abc",
			liveHash: "live-xyz",
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if !commitAsyncStartResultWithContext(context.Background(), result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("generation drift with matching instance_token must commit; otherwise pool sessions stay stuck in creating")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["state"]; got != "active" {
		t.Fatalf("state = %q, want active (creating→active transition)", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after successful start", got)
	}
	if got := updated.Metadata["instance_token"]; got != "tok-X" {
		t.Fatalf("instance_token = %q, want preserved", got)
	}
}

func TestCommitAsyncStartResult_IgnoresCommandChangedDuringStartup(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 28, 13, 6, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-drifter",
		Title:  "drifter",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "drifter",
			"template":             "drifter",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-drifter",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
			"command":              "CUSTOM_VERSION=v1 report",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(session.ID, "command", "CUSTOM_VERSION=v2 report"); err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "drifter", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("drifter", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("drifter", "GC_INSTANCE_TOKEN", "tok-drifter"); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("drifter", "GC_RUNTIME_EPOCH", "2"); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "CUSTOM_VERSION=v1 report",
					SessionName:  "drifter",
					TemplateName: "drifter",
				},
			},
			coreHash: "core-v1",
			liveHash: "live-v1",
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if commitAsyncStartResultWithContext(context.Background(), result, sp, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("async start with stale command should not commit")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sp.IsRunning("drifter") {
		t.Fatal("stale runtime with old command should be stopped")
	}
	if got := updated.Metadata["started_config_hash"]; got != "" {
		t.Fatalf("started_config_hash = %q, want empty until fresh command starts", got)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared so the new command can retry next tick", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want true for pending-create retry", got)
	}
	if got := updated.Metadata["command"]; got != "CUSTOM_VERSION=v2 report" {
		t.Fatalf("command = %q, want current config preserved", got)
	}
}

func TestCommitAsyncStartResult_UnansweredLivenessRestoresPriorIdentityAfterRefreshDrift(t *testing.T) {
	store := beads.NewMemStore()
	if err := beads.StampOpenedStore(store, "MemStore", gate.Auto, false, nil, nil); err != nil {
		t.Fatalf("enabling conditional writes for async T1 restore: %v", err)
	}
	f := newLeaseStartFixture(t, store)
	lease, release, err := tryRuntimeLease(store, f.city, "worker", f.cand.info.ID, sessionpkg.RuntimeLeaseTTL(0))
	if err != nil {
		t.Fatalf("taking runtime lease: %v", err)
	}
	defer release()
	if err := store.SetMetadata(f.cand.info.ID, "command", "worker"); err != nil {
		t.Fatal(err)
	}
	clk := &clock.Fake{Time: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)}
	before, persisted, err := sessionFrontDoor(store).GetPersistedResponse(f.cand.info.ID)
	if err != nil {
		t.Fatalf("loading pre-wake session: %v", err)
	}
	_, _, fold, err := preWakeCommit(before, sessionFrontDoor(store), clk)
	if err != nil {
		t.Fatalf("pre-waking session: %v", err)
	}
	attempted := before.ApplyPatch(fold)
	undo := newPreWakeUndo(before, persisted.Metadata, fold)
	undo.token = attempted.InstanceToken
	if err := store.SetMetadata(f.cand.info.ID, "command", "worker-updated"); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate:                 startCandidate{info: attempted, tp: f.cand.tp, lease: lease},
			preWakeUndo:               undo,
			preWakeLivenessUnanswered: true,
		},
		outcome:                             TraceOutcomeDeferred,
		started:                             clk.Now(),
		finished:                            clk.Now(),
		restorePreWakeIdentity:              true,
		restorePreWakeIdentityRequiresFence: true,
		startBoundaryLivenessUnanswered:     true,
		storeOnly:                           true,
	}
	sp := runtime.NewFake()

	if commitAsyncStartResultWithContext(context.Background(), result, sp, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("unanswered-liveness result should not commit after command drift")
	}
	got := mustGetBead(t, store, f.cand.info.ID).Metadata
	if got["generation"] != before.Generation || got["instance_token"] != before.InstanceToken || got["continuation_epoch"] != before.ContinuationEpoch {
		t.Fatalf("async settle kept the attempted identity: %v, want prior fence (%q, %q, %q)", got, before.Generation, before.InstanceToken, before.ContinuationEpoch)
	}
	if got["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want the unanswered attempt's lease cleared", got["last_woke_at"])
	}
	if got["command"] != "worker-updated" {
		t.Fatalf("command = %q, want the concurrent command update preserved", got["command"])
	}
	if calls := sp.SnapshotCalls(); len(calls) != 0 {
		t.Fatalf("async settle touched the provider for an unanswered result: %#v", calls)
	}
}

func TestCommitStartResult_IdentityRestoreRefusesMovedLease(t *testing.T) {
	env := newReconcilerTestEnv(t)
	enableConditionalWritesForStartTest(t, env)
	candidate, bead, _ := identityPlannerCandidate(t, env, "active")
	lease, release, err := tryRuntimeLease(env.store, env.city, candidate.name(), bead.ID, startRuntimeLeaseTTL(time.Minute, 0))
	if err != nil {
		t.Fatalf("taking runtime lease: %v", err)
	}
	defer release()

	sessFront := sessionFrontDoor(env.store)
	before, persisted, err := sessFront.GetPersistedResponse(bead.ID)
	if err != nil {
		t.Fatalf("loading pre-wake session: %v", err)
	}
	_, fold, err := preWakeCommitUnder(before, sessFront, env.clk, lease)
	if err != nil {
		t.Fatalf("pre-waking session under lease: %v", err)
	}
	attempted := before.ApplyPatch(fold)
	undo := newPreWakeUndo(before, persisted.Metadata, fold)
	undo.token = attempted.InstanceToken
	candidate.info = attempted
	candidate.lease = lease

	if err := sessFront.ApplyPatch(bead.ID, sessionpkg.MetadataPatch{
		sessionpkg.RuntimeLeaseHolderKey: "successor/1/nonce",
		sessionpkg.RuntimeLeaseEpochKey:  "999",
	}); err != nil {
		t.Fatalf("moving runtime lease record: %v", err)
	}
	beforeRefusal := mustGetBead(t, env.store, bead.ID).Metadata
	sp := runtime.NewFake()
	result := startResult{
		prepared: preparedStart{
			candidate:                 candidate,
			preWakeUndo:               undo,
			preWakeLivenessUnanswered: true,
		},
		outcome:                             TraceOutcomeDeferred,
		started:                             env.clk.Now(),
		finished:                            env.clk.Now(),
		restorePreWakeIdentity:              true,
		restorePreWakeIdentityRequiresFence: true,
		storeOnly:                           true,
		provider:                            sp,
	}
	if verdict := commitStartResultTraced(result, sessFront, env.clk, events.Discard, 0, io.Discard, io.Discard, nil); verdict != startCommitFailed {
		t.Fatalf("commit verdict = %v, want failed store-only deferral", verdict)
	}
	after := mustGetBead(t, env.store, bead.ID).Metadata
	if !reflect.DeepEqual(after, beforeRefusal) {
		t.Fatalf("moved-lease restore changed the successor's row:\nbefore: %#v\nafter:  %#v", beforeRefusal, after)
	}
	if after[sessionpkg.RuntimeLeaseHolderKey] != "successor/1/nonce" || after[sessionpkg.RuntimeLeaseEpochKey] != "999" {
		t.Fatalf("runtime lease after refused restore = (%q, %q), want successor record", after[sessionpkg.RuntimeLeaseHolderKey], after[sessionpkg.RuntimeLeaseEpochKey])
	}
	if calls := sp.SnapshotCalls(); len(calls) != 0 {
		t.Fatalf("moved-lease store-only restore touched provider: %#v", calls)
	}
}

func TestCommitAsyncStartResult_PreservesRuntimeWhenRefreshFails(t *testing.T) {
	store := &getErrorStore{MemStore: beads.NewMemStore()}
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 2, 50, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "tok-worker"); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if commitAsyncStartResultWithContext(context.Background(), result, sp, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("async result should not commit when refresh fails")
	}
	if !sp.IsRunning("worker") {
		t.Fatal("refresh failure should not stop a runtime without proving staleness")
	}
	updated, err := store.MemStore.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared so the next tick can recover or retry", got)
	}
}

func TestCommitAsyncStartResult_RecoversCommitPanic(t *testing.T) {
	store := &panicMetadataBatchStore{MemStore: beads.NewMemStore()}
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 3, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}

	if commitAsyncStartResultWithContext(context.Background(), result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("async commit with panic should report not committed")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared after async commit panic", got)
	}
}

func TestCommitAsyncStartResultWithContext_SkipsCanceledCommit(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 4, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if commitAsyncStartResultWithContext(ctx, result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("canceled async commit should report not committed")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "closed" {
		t.Fatalf("status = %q, want closed so canceled create cannot strand a creating bead", updated.Status)
	}
}

func TestCommitAsyncStartResultWithContext_StopsCanceledSuccessfulPendingCreateRuntime(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 4, 15, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "tok-worker"); err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("worker", "GC_RUNTIME_EPOCH", "2"); err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:  "success",
		started:  clk.Now(),
		finished: clk.Now(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if commitAsyncStartResultWithContext(ctx, result, sp, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("canceled async success should report not committed")
	}
	if sp.IsRunning("worker") {
		t.Fatal("canceled async success should stop the runtime it started")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "closed" {
		t.Fatalf("status = %q, want closed so canceled create cannot strand a creating bead", updated.Status)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared so the next controller can retry", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "" {
		t.Fatalf("pending_create_claim = %q, want cleared on failed-create rollback", got)
	}
}

func TestCommitAsyncStartResultWithContext_RollsBackCanceledPendingCreateError(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 4, 30, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		err:             context.Canceled,
		outcome:         "canceled",
		started:         clk.Now(),
		finished:        clk.Now(),
		rollbackPending: true,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if commitAsyncStartResultWithContext(ctx, result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("canceled async error commit should report not committed")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "closed" {
		t.Fatalf("status = %q, want closed so pending-create can be retried by replacement bead", updated.Status)
	}
}

func TestCommitAsyncStartResultWithContext_RollsBackCanceledPendingCreateSuccess(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 5, 7, 4, 17, 11, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-control",
		Title:  "control",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "control",
			"template":             "control",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-control",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "control",
					SessionName:  "control",
					TemplateName: "control",
				},
			},
		},
		outcome:         "success",
		started:         clk.Now(),
		finished:        clk.Now(),
		rollbackPending: true,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if commitAsyncStartResultWithContext(ctx, result, nil, store, clk, events.Discard, 0, ioDiscard{}, ioDiscard{}, nil) {
		t.Fatal("canceled async success commit should report not committed")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "closed" {
		t.Fatalf("status = %q, want closed so canceled create cannot strand a creating bead", updated.Status)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "" {
		t.Fatalf("pending_create_claim = %q, want cleared on closed failed-create bead", got)
	}
	if pendingCreateStartInFlightInfo(sessiontest.SeedBead(t, updated), clk, 0) {
		t.Fatal("canceled async success left the pending-create bead leased")
	}
}

func TestCommitStartResult_SessionInitializingClearsInFlightLease(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 26, 12, 5, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "worker",
			"template":             "worker",
			"generation":           "2",
			"continuation_epoch":   "1",
			"instance_token":       "tok-worker",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "worker",
					SessionName:  "worker",
					TemplateName: "worker",
				},
			},
		},
		outcome:         "session_initializing",
		started:         clk.Now(),
		finished:        clk.Now(),
		rollbackPending: true,
	}

	if commitStartResult(result, sessionFrontDoor(store), clk, events.Discard, 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("session_initializing result should not count as committed")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "open" {
		t.Fatalf("status = %q, want open", updated.Status)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared for next-tick retry", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want true", got)
	}
}

func TestCommitStartResult_RollbackPendingErrorClearsInFlightLeaseWhenCloseFails(t *testing.T) {
	store := &failingCloseStore{MemStore: beads.NewMemStore()}
	clk := &clock.Fake{Time: time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-shortlived",
		Title:  "shortlived",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "shortlived",
			"template":             "shortlived",
			"generation":           "2",
			"instance_token":       "tok-shortlived",
			"pending_create_claim": "true",
			"last_woke_at":         clk.Now().Format(time.RFC3339),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					Command:      "exit 0",
					SessionName:  "shortlived",
					TemplateName: "shortlived",
				},
			},
		},
		err:             errors.New("session died during startup"),
		outcome:         "provider_error",
		started:         clk.Now(),
		finished:        clk.Now(),
		rollbackPending: true,
	}

	if commitStartResult(result, sessionFrontDoor(store), clk, events.Discard, 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("rollback-pending error should not count as committed")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "open" {
		t.Fatalf("status = %q, want open after injected close failure", updated.Status)
	}
	if got := updated.Metadata["last_woke_at"]; got != "" {
		t.Fatalf("last_woke_at = %q, want cleared so the next reconciler tick can retry", got)
	}
	if got := updated.Metadata["pending_create_claim"]; got != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after failed-create metadata lands", got)
	}
	if pendingCreateStartInFlightInfo(sessiontest.SeedBead(t, updated), clk, 0) {
		t.Fatal("rollback-pending error left the pending-create bead leased")
	}
}

// When the atomic start batch fails, NO state change lands: state stays
// "creating", pending_create_claim stays "true", and the post-create marker
// is absent. The reconciler's next tick retries via recoverRunningPendingCreate.
// This is the intentional consequence of folding the claim clear into the
// same SetMetadataBatch as the state/state_reason/creation_complete_at
// transition so the sweep never observes a transient state without either
// the claim or the marker.
//
// Both write arms keep the contract (startCommitWriteArms).
func TestCommitStartResult_AtomicBatchFailureLeavesClaimIntact(t *testing.T) {
	for name, newStore := range startCommitWriteArms() {
		t.Run(name, func(t *testing.T) {
			testCommitStartResultAtomicBatchFailureLeavesClaimIntact(t, newStore)
		})
	}
}

func testCommitStartResultAtomicBatchFailureLeavesClaimIntact(t *testing.T, newStore func() (beads.Store, func(*testing.T))) {
	store, arm := newStore()
	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"state":                 "creating",
			"last_woke_at":          "2026-03-18T12:00:00Z",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	arm(t)
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, bead),
				tp: TemplateParams{
					SessionName:  "sky",
					TemplateName: "helper",
				},
			},
			coreHash: "core",
			liveHash: "live",
		},
		outcome:  "success",
		started:  time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC),
		finished: time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC),
	}

	ok := commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)}, events.Discard, 0, ioDiscard{}, ioDiscard{})
	if ok {
		t.Fatal("commitStartResult returned true, want false when metadata batch fails (state transition lost)")
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want preserved (atomic batch failed, state unchanged)", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["state"] != "creating" {
		t.Fatalf("state = %q, want creating (atomic batch failed)", got.Metadata["state"])
	}
	if got.Metadata["creation_complete_at"] != "" {
		t.Fatalf("creation_complete_at = %q, want empty (atomic batch failed)", got.Metadata["creation_complete_at"])
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared so a failed metadata commit can retry", got.Metadata["last_woke_at"])
	}
}

// session.woke is the durable-commit notification: subscribers must never
// observe a wake whose metadata commit then fails (the reconciler reports
// failure and retries, so the "fact" the event announced never landed).
// When the atomic start batch fails no session.woke is emitted; on success
// exactly one is, on both write arms (startCommitWriteArms). Regression test
// for ga-kmoj9c.
func TestCommitStartResult_SessionWokeEmittedOnlyAfterDurableCommit(t *testing.T) {
	successResult := func(session *beads.Bead) startResult {
		return startResult{
			prepared: preparedStart{
				candidate: startCandidate{
					info: sessiontest.SeedBead(t, *session),
					tp: TemplateParams{
						SessionName:  "sky",
						TemplateName: "helper",
					},
				},
				coreHash: "core",
				liveHash: "live",
			},
			outcome:  "success",
			started:  time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC),
			finished: time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC),
		}
	}
	sessionMeta := func() map[string]string {
		return map[string]string{
			"session_name": "sky",
			"state":        "creating",
		}
	}
	clk := &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)}

	for name, newStore := range startCommitWriteArms() {
		t.Run("metadata batch failure suppresses the event/"+name, func(t *testing.T) {
			testCommitStartResultBatchFailureSuppressesSessionWoke(t, newStore, successResult, sessionMeta(), clk)
		})
	}

	t.Run("successful commit emits exactly one event", func(t *testing.T) {
		store := beads.NewMemStore()
		session, err := store.Create(beads.Bead{
			Title:    "helper",
			Type:     sessionBeadType,
			Labels:   []string{sessionBeadLabel},
			Metadata: sessionMeta(),
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := events.NewFake()
		if !commitStartResult(successResult(&session), sessionFrontDoor(store), clk, rec, 0, ioDiscard{}, ioDiscard{}) {
			t.Fatal("commitStartResult returned false for successful start")
		}
		woke, err := rec.List(events.Filter{Type: events.SessionWoke})
		if err != nil {
			t.Fatal(err)
		}
		if len(woke) != 1 {
			t.Fatalf("session.woke events = %d, want exactly 1 after the durable commit", len(woke))
		}
	})
}

func testCommitStartResultBatchFailureSuppressesSessionWoke(t *testing.T, newStore func() (beads.Store, func(*testing.T)), successResult func(*beads.Bead) startResult, meta map[string]string, clk *clock.Fake) {
	store, arm := newStore()
	session, err := store.Create(beads.Bead{
		Title:    "helper",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: meta,
	})
	if err != nil {
		t.Fatal(err)
	}
	arm(t)
	rec := events.NewFake()
	if commitStartResult(successResult(&session), sessionFrontDoor(store), clk, rec, 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("commitStartResult returned true, want false when metadata batch fails")
	}
	woke, err := rec.List(events.Filter{Type: events.SessionWoke})
	if err != nil {
		t.Fatal(err)
	}
	if len(woke) != 0 {
		t.Fatalf("session.woke events = %d, want 0 when the durable commit failed", len(woke))
	}
}

func TestRefreshConfiguredNamedStartCandidateAddsCurrentSkillFingerprint(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"named-refresh-test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(cityPath, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test skill\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace:     config.Workspace{Name: "test-city", Provider: "claude"},
		Session:       config.SessionConfig{Provider: "tmux"},
		PackSkillsDir: filepath.Join(cityPath, "skills"),
		Providers: map[string]config.ProviderSpec{
			"claude": {Command: "true", PromptMode: "none", SupportsACP: boolPtr(true)},
		},
		Agents: []config.Agent{{
			Name:     "mayor",
			Scope:    "city",
			Provider: "claude",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "mayor",
			Mode:     "always",
		}},
	}
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":               "mayor",
			"session_name_explicit":      boolMetadata(true),
			"template":                   "mayor",
			"agent_name":                 "mayor",
			"state":                      string(sessionpkg.StateCreating),
			"pending_create_claim":       "true",
			namedSessionMetadataKey:      boolMetadata(true),
			namedSessionIdentityMetadata: "mayor",
			namedSessionModeMetadata:     "always",
			"continuation_epoch":         "1",
			"generation":                 "1",
			"instance_token":             sessionpkg.NewInstanceToken(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	stale := TemplateParams{
		TemplateName: "mayor",
		SessionName:  "mayor",
		InstanceName: "mayor",
		Command:      "true",
		WorkDir:      cityPath,
	}
	candidate := startCandidate{info: sessiontest.SeedBead(t, bead), tp: stale}
	refreshed := refreshConfiguredNamedStartCandidate(
		candidate,
		cityPath,
		cfg.Workspace.Name,
		cfg,
		runtime.NewFake(),
		store,
		nil,
		&clock.Fake{Time: time.Date(2026, 4, 26, 12, 0, 0, 0, time.UTC)},
		ioDiscard{},
	)

	if _, ok := stale.FPExtra["skills:plan"]; ok {
		t.Fatal("test setup invalid: stale candidate already had skills fingerprint")
	}
	if got := refreshed.tp.FPExtra["skills:plan"]; got == "" {
		t.Fatalf("refreshed FPExtra missing skills:plan: %#v", refreshed.tp.FPExtra)
	}
	if refreshed.tp.ConfiguredNamedIdentity != "mayor" {
		t.Fatalf("ConfiguredNamedIdentity = %q, want mayor", refreshed.tp.ConfiguredNamedIdentity)
	}
	if runtime.CoreFingerprint(templateParamsToConfig(refreshed.tp)) == runtime.CoreFingerprint(templateParamsToConfig(stale)) {
		t.Fatal("refreshed candidate core fingerprint did not change after skill FPExtra refresh")
	}
}

func TestExecutePlannedStartsClearsLegacyDrainAckAfterProviderStartBeforeMetadataRetry(t *testing.T) {
	// Batch 1 is the runtime lease record, 2 PreWake, 3 the post-start commit.
	store := &failNthMetadataBatchStore{MemStore: beads.NewMemStore(), failOn: 3}
	sp := runtime.NewFake()
	clk := &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)}
	tp := TemplateParams{
		Command:      "echo ready",
		SessionName:  "sky",
		TemplateName: "helper",
	}
	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"template":              "helper",
			"state":                 "asleep",
			"generation":            "1",
			"instance_token":        "old-token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.SetMeta("sky", "GC_DRAIN_ACK", "1"); err != nil {
		t.Fatalf("SetMeta(GC_DRAIN_ACK): %v", err)
	}
	if err := sp.SetMeta("sky", "GC_DRAIN", "manual"); err != nil {
		t.Fatalf("SetMeta(GC_DRAIN): %v", err)
	}

	woken := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, bead), tp: tp, order: 0}},
		&config.City{Agents: []config.Agent{{Name: "helper"}}},
		map[string]TemplateParams{"sky": tp},
		sp,
		store,
		"",
		t.TempDir(),
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		ioDiscard{}, nil,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 after metadata batch retry", woken)
	}
	if !sp.IsRunning("sky") {
		t.Fatal("provider start should have succeeded before metadata retry")
	}
	if ack, _ := sp.GetMeta("sky", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK = %q, want cleared after provider start", ack)
	}
	if drain, _ := sp.GetMeta("sky", "GC_DRAIN"); drain != "manual" {
		t.Fatalf("GC_DRAIN = %q, want explicit drain preserved", drain)
	}
}

// recoverRunningPendingCreate heals an already-active bead whose runtime
// is alive but whose pending_create_claim flag was left set (typically
// after a partial write on a prior tick). The heal MUST stamp a fresh
// creation_complete_at alongside the claim clear, otherwise the sweep's
// post-create guard treats the healed bead as stale and the bead can be
// closed on the next tick if the runtime briefly dies — re-opening the
// spin loop this PR is meant to close.
func TestRecoverRunningPendingCreate_StampsCreationCompleteAtForAlreadyActive(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         "sky",
			"pending_create_claim": "true",
			"state":                "active",
			"state_reason":         "creation_complete",
			// No creation_complete_at from the original start — the
			// exact legacy shape recovery needs to heal.
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	tp := TemplateParams{SessionName: "sky", TemplateName: "helper"}
	clkTime := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)

	if ok, _ := recoverRunningPendingCreate(testCity, sessiontest.SeedBead(t, bead), tp, cfg, store, nil, &clock.Fake{Time: clkTime}, io.Discard, nil); !ok {
		t.Fatal("recoverRunningPendingCreate returned false, want true")
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["creation_complete_at"] != clkTime.Format(time.RFC3339) {
		t.Fatalf("creation_complete_at = %q, want %q — sweep guard would treat healed bead as stale without this stamp",
			got.Metadata["creation_complete_at"], clkTime.Format(time.RFC3339))
	}
}

// A bead heal marked awake while its start was in flight has no awake interval
// of its own when that start's commit never landed, so recovery must stamp one.
// Without it the live usage lane, which requires awake_started_at, never sweeps
// the session. An interval that is still open keeps its epoch.
func TestRecoverRunningPendingCreate_StampsAwakeEpochOnlyWhenNoIntervalIsOpen(t *testing.T) {
	prior := time.Date(2026, 3, 18, 9, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	clkTime := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)
	fresh := clkTime.Format(time.RFC3339Nano)
	cases := []struct {
		name      string
		epoch     string
		emittedAt string
		want      string
	}{
		{name: "no epoch", want: fresh},
		{name: "previous interval already accounted", epoch: prior, emittedAt: prior, want: fresh},
		{name: "open interval", epoch: prior, want: prior},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testCity := t.TempDir()
			store := beads.NewMemStore()
			meta := map[string]string{
				"session_name":         "sky",
				"pending_create_claim": "true",
				"state":                "awake",
				poolManagedMetadataKey: "true",
			}
			if tc.epoch != "" {
				meta["awake_started_at"] = tc.epoch
			}
			if tc.emittedAt != "" {
				meta[usageComputeEmittedAtKey] = tc.emittedAt
			}
			bead, err := store.Create(beads.Bead{
				Title:    "helper",
				Type:     sessionBeadType,
				Labels:   []string{sessionBeadLabel},
				Metadata: meta,
			})
			if err != nil {
				t.Fatal(err)
			}
			cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
			tp := TemplateParams{SessionName: "sky", TemplateName: "helper"}

			if ok, _ := recoverRunningPendingCreate(testCity, sessiontest.SeedBead(t, bead), tp, cfg, store, nil, &clock.Fake{Time: clkTime}, io.Discard, nil); !ok {
				t.Fatal("recoverRunningPendingCreate returned false, want true")
			}

			got, err := store.Get(bead.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata["awake_started_at"] != tc.want {
				t.Fatalf("awake_started_at = %q, want %q", got.Metadata["awake_started_at"], tc.want)
			}
		})
	}
}

// recoverRunningPendingCreate's buildPreparedStart mints a fresh instance_token
// onto the store when the bead carried none — a residue OUTSIDE CommitStartedPatch.
// The reconciler folds the returned batch onto its infoByID snapshot, and the
// Phase-2 drain scan reads info.InstanceToken (verifiedStop, Step 2b). If the mint
// were left out of the returned batch, the snapshot token would stay "" this tick,
// verifiedStop would skip the incarnation check, and a re-woken runtime the old
// raw-bead read spared would be killed. The returned batch MUST carry the mint.
func TestRecoverRunningPendingCreate_ReturnsMintedInstanceTokenForSnapshotFold(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         "sky",
			"pending_create_claim": "true",
			"state":                "active",
			"state_reason":         "creation_complete",
			// No instance_token — buildPreparedStart mints one during recovery.
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	tp := TemplateParams{SessionName: "sky", TemplateName: "helper"}
	clkTime := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)

	ok, batch := recoverRunningPendingCreate(testCity, sessiontest.SeedBead(t, bead), tp, cfg, store, nil, &clock.Fake{Time: clkTime}, io.Discard, nil)
	if !ok {
		t.Fatal("recoverRunningPendingCreate returned false, want true")
	}
	persisted, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	mintedToken := persisted.Metadata["instance_token"]
	if mintedToken == "" {
		t.Fatal("recovery did not mint an instance_token; test cannot exercise the residue fold")
	}
	if batch["instance_token"] != mintedToken {
		t.Fatalf("returned fold batch instance_token = %q, want %q (the persisted mint) — the reconciler snapshot would go stale and verifiedStop would kill a re-woken runtime",
			batch["instance_token"], mintedToken)
	}
}

// TestRecoverRunningPendingCreate_StampsPrimingPairWhenDelivered pins the B2
// write-only stamp (S19 Stage 2): the crash-recovery re-confirmation of an
// already-running runtime stamps the primed_at/prompt_hash confirmation pair
// when the rebuilt prepared start would have delivered the prompt (the
// pre-commit crash left started_config_hash="" so firstStart=true and
// promptDelivered mirrors the original launch), and stamps NOTHING for an empty
// prompt (the P5 gate). Nothing reads the pair in Stage 2 — this pins the write.
func TestRecoverRunningPendingCreate_StampsPrimingPairWhenDelivered(t *testing.T) {
	testCity := t.TempDir()
	const prompt = "do the work"
	clkTime := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)

	newRecoveryBead := func(store *beads.MemStore) beads.Bead {
		bead, err := store.Create(beads.Bead{
			Title:  "helper",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"session_name":         "sky",
				"pending_create_claim": "true",
				"state":                "active",
				"state_reason":         "creation_complete",
				// No started_config_hash — the pre-commit crash shape, so the
				// rebuild classifies firstStart=true and mirrors delivery.
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return bead
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}

	t.Run("delivered prompt stamps the pair", func(t *testing.T) {
		store := beads.NewMemStore()
		bead := newRecoveryBead(store)
		tp := TemplateParams{SessionName: "sky", TemplateName: "helper", Command: "claude", Prompt: prompt}
		if ok, _ := recoverRunningPendingCreate(testCity, sessiontest.SeedBead(t, bead), tp, cfg, store, nil, &clock.Fake{Time: clkTime}, io.Discard, nil); !ok {
			t.Fatal("recoverRunningPendingCreate returned false, want true")
		}
		got, err := store.Get(bead.ID)
		if err != nil {
			t.Fatal(err)
		}
		if want := clkTime.UTC().Format(time.RFC3339); got.Metadata[sessionpkg.PrimedAtMetadataKey] != want {
			t.Errorf("primed_at = %q, want %q", got.Metadata[sessionpkg.PrimedAtMetadataKey], want)
		}
		if want := sessionpkg.PromptHash(prompt); got.Metadata[sessionpkg.PromptHashMetadataKey] != want {
			t.Errorf("prompt_hash = %q, want %q", got.Metadata[sessionpkg.PromptHashMetadataKey], want)
		}
	})

	t.Run("empty prompt stamps nothing (P5)", func(t *testing.T) {
		store := beads.NewMemStore()
		bead := newRecoveryBead(store)
		tp := TemplateParams{SessionName: "sky", TemplateName: "helper", Command: "claude", Prompt: ""}
		if ok, _ := recoverRunningPendingCreate(testCity, sessiontest.SeedBead(t, bead), tp, cfg, store, nil, &clock.Fake{Time: clkTime}, io.Discard, nil); !ok {
			t.Fatal("recoverRunningPendingCreate returned false, want true")
		}
		got, err := store.Get(bead.ID)
		if err != nil {
			t.Fatal(err)
		}
		if v := got.Metadata[sessionpkg.PrimedAtMetadataKey]; v != "" {
			t.Errorf("primed_at = %q, want empty for empty prompt", v)
		}
		if v := got.Metadata[sessionpkg.PromptHashMetadataKey]; v != "" {
			t.Errorf("prompt_hash = %q, want empty for empty prompt", v)
		}
	})
}

// TestPendingCreateResidueFold_CarriesStaleResumeStartedConfigHashClear pins the
// Step-5a fix: buildPreparedStart's stale-resume guard (clearStaleResumeKeyMetadata)
// clears started_config_hash on the raw bead + store outside any folded batch. On the
// recoverRunningPendingCreate abort paths, the fold must carry that clear so the
// reconciler snapshot's Info.StartedConfigHash matches the raw bead — otherwise the
// forward-pass config-drift gate (which now reads Info.StartedConfigHash) would see a
// stale non-empty hash and wrongly enter the drift block (#127 startup-window skip).
func TestPendingCreateResidueFold_CarriesStaleResumeStartedConfigHashClear(t *testing.T) {
	// A session whose started_config_hash was just cleared by the stale-resume guard.
	session := sessionpkg.Info{
		InstanceToken:     "tok",
		StartedConfigHash: "", // cleared
	}
	fold := pendingCreateResidueFold(session)
	if v, ok := fold["started_config_hash"]; !ok || v != "" {
		t.Fatalf("fold[started_config_hash] = %q, present=%v; want present and empty (carry the clear)", v, ok)
	}
	if fold["instance_token"] != "tok" {
		t.Fatalf("fold[instance_token] = %q, want tok", fold["instance_token"])
	}

	// A session the guard did NOT clear: the fold carries the current hash verbatim (a
	// no-op fold against a coherent snapshot).
	kept := sessionpkg.Info{StartedConfigHash: "H"}
	if v := pendingCreateResidueFold(kept)["started_config_hash"]; v != "H" {
		t.Fatalf("fold[started_config_hash] = %q, want H (current value carried verbatim)", v)
	}
}

// A successful atomic start batch must land state=active, state_reason,
// creation_complete_at, AND the pending_create_claim clear together —
// downstream readers (e.g. the pool bead sweep) rely on this atomicity so
// they never observe state=active without either the claim or the
// creation_complete_at marker that the post-create guard keys on.
func TestCommitStartResult_AtomicBatchLandsStateAndClaimClearTogether(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         "sky",
			"pending_create_claim": "true",
			"state":                "creating",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, bead),
				tp: TemplateParams{
					SessionName:  "sky",
					TemplateName: "helper",
				},
			},
			coreHash: "core",
			liveHash: "live",
		},
		outcome:  "success",
		started:  time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC),
		finished: time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC),
	}

	clkTime := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)
	ok := commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: clkTime}, events.Discard, 0, ioDiscard{}, ioDiscard{})
	if !ok {
		t.Fatal("commitStartResult returned false for successful start")
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["state"] != "active" {
		t.Fatalf("state = %q, want active", got.Metadata["state"])
	}
	if got.Metadata["state_reason"] != "creation_complete" {
		t.Fatalf("state_reason = %q, want creation_complete", got.Metadata["state_reason"])
	}
	if got.Metadata["creation_complete_at"] == "" {
		t.Fatal("creation_complete_at empty — sweep guard would not key on post-create window")
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared atomically with state transition", got.Metadata["pending_create_claim"])
	}
}

// TestCommitStartResult_HealedAwakeBeforeCommitStillConfirmsCreation pins the
// Tier C first-run race: the async start is enqueued while the bead is
// "creating", the reconciler's heal pass sees the live runtime and projects
// "awake" onto the bead, and only then does the start commit land. The commit
// must still stamp state_reason=creation_complete — that marker is what
// poolSessionWithinPostCreateProtection keys the post-create demand floor on,
// and without it the fresh pool worker was drained as "orphaned" seconds after
// claiming its first step. Heal never writes awake_started_at, so the seeded
// epoch stands for an interval the compute lane has not accounted yet: an open
// interval keeps its epoch (startOpensAwakeInterval, which
// recoverRunningPendingCreate shares).
func TestCommitStartResult_HealedAwakeBeforeCommitStillConfirmsCreation(t *testing.T) {
	store := beads.NewMemStore()
	healedAwakeAt := "2026-03-18T11:59:58Z"
	bead, err := store.Create(beads.Bead{
		Title:  "claude",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         "claude-w1",
			"template":             "claude",
			"pool_managed":         "true",
			"pending_create_claim": "true",
			// The heal pass already rewrote creating -> awake.
			"state":            "awake",
			"awake_started_at": healedAwakeAt,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := startResult{
		prepared: preparedStart{
			candidate: startCandidate{
				info: sessiontest.SeedBead(t, bead),
				tp: TemplateParams{
					SessionName:  "claude-w1",
					TemplateName: "claude",
				},
			},
			coreHash: "core",
			liveHash: "live",
		},
		outcome:  "success",
		started:  time.Date(2026, 3, 18, 11, 59, 57, 0, time.UTC),
		finished: time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC),
	}
	commitAt := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)
	if !commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: commitAt}, events.Discard, 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("commitStartResult returned false for a successful start onto a healed-awake bead")
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["state"] != "active" {
		t.Errorf("state = %q, want active", got.Metadata["state"])
	}
	if got.Metadata["state_reason"] != "creation_complete" {
		t.Errorf("state_reason = %q, want creation_complete: a start committed after the heal pass wrote awake lost its post-create protection", got.Metadata["state_reason"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Errorf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["awake_started_at"] != healedAwakeAt {
		t.Errorf("awake_started_at = %q, want the open interval's epoch %q kept (an open, not yet accounted, interval keeps its epoch; see startOpensAwakeInterval)", got.Metadata["awake_started_at"], healedAwakeAt)
	}
	if info := sessiontest.SeedBead(t, got); !poolSessionWithinPostCreateProtection(info, commitAt.Add(30*time.Second)) {
		t.Error("fresh pool worker is not within post-create protection after its start committed onto a healed-awake bead")
	}
}

// TestConfirmStartCommitState pins the shared start-commit confirm predicate
// used by both commitStartResultTraced and recoverRunningPendingCreate.
func TestConfirmStartCommitState(t *testing.T) {
	for state, want := range map[string]bool{
		"":              true,
		"start-pending": true,
		"creating":      true,
		"asleep":        true,
		"drained":       true,
		"awake":         true,
		"active":        false,
		"draining":      false,
		"archived":      false,
		"quarantined":   false,
	} {
		if got := confirmStartCommitState(state); got != want {
			t.Errorf("confirmStartCommitState(%q) = %v, want %v", state, got, want)
		}
		if confirmPendingStart(state) && !confirmStartCommitState(state) {
			t.Errorf("confirmStartCommitState(%q) must be a superset of confirmPendingStart", state)
		}
	}
	if confirmPendingStart("awake") {
		t.Error("confirmPendingStart(awake) = true; startOpensAwakeInterval would then restamp an awake bead whose interval is still open")
	}
}

func TestExecutePlannedStarts_UsesLogicalTemplateForDependencyRechecks(t *testing.T) {
	maxWakes := 8
	dropAfter := 3
	sp := &dropDependencyAfterNStartsProvider{
		Fake:      runtime.NewFake(),
		dropAfter: dropAfter,
		depName:   "db",
	}
	if err := sp.Start(context.Background(), "db", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Daemon: config.DaemonConfig{MaxWakesPerTick: &maxWakes},
		Agents: []config.Agent{
			{Name: "app-1", DependsOn: []string{"db"}},
			{Name: "app-2", DependsOn: []string{"db"}},
			{Name: "app-3", DependsOn: []string{"db"}},
			{Name: "app-4", DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)}
	desired := map[string]TemplateParams{}
	candidates := make([]startCandidate, 0, 4)
	for idx, name := range []string{"app-1", "app-2", "app-3", "app-4"} {
		tp := TemplateParams{Command: name, SessionName: name, TemplateName: name}
		desired[name] = tp
		bead := makeBead(name+"-id", map[string]string{
			"session_name":   name,
			"template":       "stale-" + name,
			"generation":     "1",
			"instance_token": "tok-" + name,
			"state":          "asleep",
		})
		created, err := store.Create(beads.Bead{
			ID:       bead.ID,
			Title:    name,
			Type:     sessionBeadType,
			Labels:   []string{sessionBeadLabel},
			Metadata: bead.Metadata,
		})
		if err != nil {
			t.Fatal(err)
		}
		candidate := created
		candidates = append(candidates, startCandidate{
			info:  sessiontest.SeedBead(t, candidate),
			tp:    tp,
			order: idx,
		})
	}

	var stderr bytes.Buffer
	woken := executePlannedStartsTraced(
		context.Background(), candidates, cfg, desired, sp, store, "",
		t.TempDir(),
		clk, events.Discard, 5*time.Second, ioDiscard{}, &stderr, nil,
	)

	if woken != dropAfter {
		t.Fatalf("woken = %d, want %d", woken, dropAfter)
	}
	for _, name := range []string{"app-1", "app-2", "app-3"} {
		if !sp.IsRunning(name) {
			t.Fatalf("%s should have started before dependency loss", name)
		}
	}
	if sp.IsRunning("app-4") {
		t.Fatal("app-4 should be blocked after db dies between batches even when bead template is stale")
	}
	gotLog := stderr.String()
	if !strings.Contains(gotLog, "session=app-4") || !strings.Contains(gotLog, "template=app-4") || !strings.Contains(gotLog, "outcome=blocked_on_dependencies") {
		t.Fatalf("app-4 log = %q, want logical template dependency block", gotLog)
	}
	if strings.Contains(gotLog, "session=app-4 template=app-4 outcome=deferred_by_wake_budget") {
		t.Fatalf("app-4 was deferred by wake budget instead of dependency recheck: %q", gotLog)
	}
}

func TestStopSessionsBounded_StopsDependentsBeforeDependencies(t *testing.T) {
	sp := newGatedStopProvider()
	for _, name := range []string{"db", "api", "worker", "audit"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"api"}},
			{Name: "audit", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "api", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- stopSessionsBounded([]string{"db", "api", "worker", "audit"}, cfg, nil, sp, rec, "gc", &stdout, &stderr)
	}()

	firstWave := sp.waitForStops(t, 1)
	if !containsAll(firstWave, "worker") {
		t.Fatalf("first stop wave = %v, want worker", firstWave)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("worker")

	secondWave := sp.waitForStops(t, 2)
	if !containsAll(secondWave, "api", "audit") {
		t.Fatalf("second stop wave = %v, want api+audit", secondWave)
	}
	sp.release("api")
	sp.release("audit")

	thirdWave := sp.waitForStops(t, 1)
	if !containsAll(thirdWave, "db") {
		t.Fatalf("third stop wave = %v, want db", thirdWave)
	}
	sp.release("db")

	var stopped int
	awaitCond(t, func() bool {
		select {
		case stopped = <-done:
			return true
		default:
			return false
		}
	}, "stopSessionsBounded finishing")
	if stopped != 4 {
		t.Fatalf("stopped = %d, want 4", stopped)
	}
}

func TestStopSessionsBounded_UsesSessionBeadTemplateForCustomSessionNames(t *testing.T) {
	sp := newGatedStopProvider()
	store := beads.NewMemStore()
	cfg := &config.City{
		Workspace: config.Workspace{SessionTemplate: "{{.City}}-{{.Agent}}"},
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	for _, bead := range []beads.Bead{
		{
			Title:  "db",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "db",
				"session_name": "custom-db",
			},
		},
		{
			Title:  "worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "worker",
				"session_name": "custom-worker",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"custom-db", "custom-worker"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- stopSessionsBounded([]string{"custom-db", "custom-worker"}, cfg, store, sp, rec, "gc", &stdout, &stderr)
	}()

	firstWave := sp.waitForStops(t, 1)
	if !containsAll(firstWave, "custom-worker") {
		t.Fatalf("first stop wave = %v, want custom-worker", firstWave)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("custom-worker")

	secondWave := sp.waitForStops(t, 1)
	if !containsAll(secondWave, "custom-db") {
		t.Fatalf("second stop wave = %v, want custom-db", secondWave)
	}
	sp.release("custom-db")

	var stopped int
	awaitCond(t, func() bool {
		select {
		case stopped = <-done:
			return true
		default:
			return false
		}
	}, "stopSessionsBounded finishing")
	if stopped != 2 {
		t.Fatalf("stopped = %d, want 2", stopped)
	}
}

func TestStopSessionsBounded_UsesLegacyAgentLabelTemplateForOrdering(t *testing.T) {
	sp := newGatedStopProvider()
	store := beads.NewMemStore()
	cfg := &config.City{
		Workspace: config.Workspace{SessionTemplate: "{{.Agent}}"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", DependsOn: []string{"frontend/db"}, MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
			{Name: "db", Dir: "frontend", MaxActiveSessions: intPtr(1)},
		},
	}
	for _, bead := range []beads.Bead{
		{
			Title:  "db",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:frontend/db"},
			Metadata: map[string]string{
				"template":     "frontend/db",
				"session_name": "custom-db",
			},
		},
		{
			Title:  "worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
			Metadata: map[string]string{
				"template":     "worker",
				"session_name": "custom-worker-1",
				"pool_slot":    "1",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"custom-db", "custom-worker-1"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- stopSessionsBounded([]string{"custom-db", "custom-worker-1"}, cfg, store, sp, rec, "gc", &stdout, &stderr)
	}()

	firstWave := sp.waitForStops(t, 1)
	if !containsAll(firstWave, "custom-worker-1") {
		t.Fatalf("first stop wave = %v, want custom-worker-1", firstWave)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("custom-worker-1")

	secondWave := sp.waitForStops(t, 1)
	if !containsAll(secondWave, "custom-db") {
		t.Fatalf("second stop wave = %v, want custom-db", secondWave)
	}
	sp.release("custom-db")

	var stopped int
	awaitCond(t, func() bool {
		select {
		case stopped = <-done:
			return true
		default:
			return false
		}
	}, "stopSessionsBounded finishing")
	if stopped != 2 {
		t.Fatalf("stopped = %d, want 2", stopped)
	}
}

func TestInterruptSessionsBounded_BroadcastsAllTargets(t *testing.T) {
	sp := newGatedStopProvider()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"api"}},
			{Name: "audit", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "api", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	done := make(chan int, 1)
	go func() {
		done <- interruptSessionsBounded([]string{"db", "api", "worker", "audit"}, cfg, nil, sp, ioDiscard{})
	}()

	firstBatch := sp.waitForInterrupts(t, 4)
	if !containsAll(firstBatch, "db", "api", "worker", "audit") {
		t.Fatalf("interrupt batch = %v, want all targets", firstBatch)
	}
	sp.ensureNoFurtherInterrupt(t, 150*time.Millisecond)
	for _, name := range firstBatch {
		sp.releaseInterrupt(name)
	}

	var interrupted int
	awaitCond(t, func() bool {
		select {
		case interrupted = <-done:
			return true
		default:
			return false
		}
	}, "interruptSessionsBounded finishing")
	if interrupted != 4 {
		t.Fatalf("interrupted = %d, want 4", interrupted)
	}
}

func TestGracefulStopAll_UsesLogicalSubjectForGracefulExit(t *testing.T) {
	sp := &interruptExitProvider{Fake: runtime.NewFake()}
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "frontend/worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/worker",
			"agent_name":   "frontend/worker",
			"session_name": "custom-worker",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := sp.Start(context.Background(), "custom-worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFake()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(1)}}}
	var stdout, stderr bytes.Buffer

	gracefulStopAll([]string{"custom-worker"}, sp, 50*time.Millisecond, rec, cfg, beads.SessionStore{Store: store}, &stdout, &stderr)

	if len(rec.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(rec.Events))
	}
	if rec.Events[0].Subject != "frontend/worker" {
		t.Fatalf("event subject = %q, want %q", rec.Events[0].Subject, "frontend/worker")
	}
}

func TestGracefulStopAll_ReconstructsPoolSubjectFromLegacyBead(t *testing.T) {
	sp := &interruptExitProvider{Fake: runtime.NewFake()}
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "frontend/worker-2",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/worker",
			"pool_slot":    "2",
			"session_name": "custom-worker-2",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := sp.Start(context.Background(), "custom-worker-2", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFake()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(3)}}}
	var stdout, stderr bytes.Buffer

	gracefulStopAll([]string{"custom-worker-2"}, sp, 50*time.Millisecond, rec, cfg, beads.SessionStore{Store: store}, &stdout, &stderr)

	if len(rec.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(rec.Events))
	}
	if rec.Events[0].Subject != "frontend/worker-2" {
		t.Fatalf("event subject = %q, want %q", rec.Events[0].Subject, "frontend/worker-2")
	}
}

func TestGracefulStopAll_UsesLegacyAgentLabelForPoolSubject(t *testing.T) {
	sp := &interruptExitProvider{Fake: runtime.NewFake()}
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-4"},
		Metadata: map[string]string{
			"template":     "worker",
			"pool_slot":    "4",
			"session_name": "custom-worker-4",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := sp.Start(context.Background(), "custom-worker-4", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFake()
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(5)}}}
	var stdout, stderr bytes.Buffer

	gracefulStopAll([]string{"custom-worker-4"}, sp, 50*time.Millisecond, rec, cfg, beads.SessionStore{Store: store}, &stdout, &stderr)

	if len(rec.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(rec.Events))
	}
	if rec.Events[0].Subject != "frontend/worker-4" {
		t.Fatalf("event subject = %q, want %q", rec.Events[0].Subject, "frontend/worker-4")
	}
}

func TestGracefulStopAll_UsesListRunningToStopLingeringSessions(t *testing.T) {
	sp := newStaleIsRunningAfterInterruptProvider()
	if err := sp.Start(context.Background(), "custom-worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}

	rec := events.NewFake()
	var stdout, stderr bytes.Buffer

	gracefulStopAll([]string{"custom-worker"}, sp, 20*time.Millisecond, rec, nil, beads.SessionStore{}, &stdout, &stderr)

	var stopCalls int
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == "custom-worker" {
			stopCalls++
		}
	}
	if stopCalls == 0 {
		t.Fatalf("expected gracefulStopAll to force-stop lingering session, calls=%+v", sp.Calls)
	}
	if !strings.Contains(stdout.String(), "Stopped agent 'custom-worker'") {
		t.Fatalf("stdout = %q, want forced stop message", stdout.String())
	}
}

func TestGracefulStopAll_CleansExitedRuntimeArtifact(t *testing.T) {
	sp := newExitedArtifactAfterInterruptProvider()
	if err := sp.Start(context.Background(), "custom-worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}

	rec := events.NewFake()
	var stdout, stderr bytes.Buffer

	gracefulStopAll([]string{"custom-worker"}, sp, 20*time.Millisecond, rec, nil, beads.SessionStore{}, &stdout, &stderr)

	if sp.stopCalls["custom-worker"] == 0 {
		t.Fatalf("expected gracefulStopAll to cleanup exited runtime artifact, calls=%+v", sp.Calls)
	}
	if !strings.Contains(stdout.String(), "Agent 'custom-worker' exited gracefully") {
		t.Fatalf("stdout = %q, want graceful exit message", stdout.String())
	}
}

func TestGracefulStopAll_CleansExitedRuntimeArtifactAlongsideLiveSurvivor(t *testing.T) {
	sp := newExitedArtifactAfterInterruptProvider()
	for _, name := range []string{"corpse-worker", "live-worker"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatalf("Start(%s): %v", name, err)
		}
	}
	sp.keepRunningOnInterrupt["live-worker"] = true

	rec := events.NewFake()
	var stdout, stderr bytes.Buffer

	gracefulStopAll([]string{"corpse-worker", "live-worker"}, sp, 20*time.Millisecond, rec, nil, beads.SessionStore{}, &stdout, &stderr)

	if sp.stopCalls["corpse-worker"] == 0 {
		t.Fatalf("expected cleanup Stop for exited runtime artifact, calls=%+v", sp.Calls)
	}
	if sp.stopCalls["live-worker"] == 0 {
		t.Fatalf("expected forced Stop for live survivor, calls=%+v", sp.Calls)
	}
	if !strings.Contains(stdout.String(), "Agent 'corpse-worker' exited gracefully") {
		t.Fatalf("stdout = %q, want corpse graceful-exit message", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Stopped agent 'live-worker'") {
		t.Fatalf("stdout = %q, want live forced-stop message", stdout.String())
	}
}

func TestDoStopCleansExitedRuntimeArtifact(t *testing.T) {
	sp := newExitedArtifactAfterInterruptProvider()
	if err := sp.Start(context.Background(), "custom-worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	sp.markExited("custom-worker")
	sp.listExited = true

	var stdout, stderr bytes.Buffer

	doStop([]string{"custom-worker"}, sp, nil, nil, 20*time.Millisecond, events.Discard, &stdout, &stderr)

	if sp.stopCalls["custom-worker"] == 0 {
		t.Fatalf("expected doStop to cleanup exited runtime artifact, calls=%+v", sp.Calls)
	}
}

func TestDoStopCleansVisibleExitedRuntimeArtifactWithPartialListError(t *testing.T) {
	sp := newExitedArtifactAfterInterruptProvider()
	if err := sp.Start(context.Background(), "custom-worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	sp.markExited("custom-worker")
	sp.listExited = true
	sp.listErr = &runtime.PartialListError{Err: errors.New("remote backend down")}

	var stdout, stderr bytes.Buffer

	doStop([]string{"custom-worker"}, sp, nil, nil, 20*time.Millisecond, events.Discard, &stdout, &stderr)

	if sp.stopCalls["custom-worker"] == 0 {
		t.Fatalf("expected doStop to cleanup exited runtime artifact despite partial list error, calls=%+v", sp.Calls)
	}
	if !strings.Contains(stderr.String(), "listing sessions partially failed") {
		t.Fatalf("stderr = %q, want partial-list warning", stderr.String())
	}
}

func TestDoStopSkipsExplicitNameThatIsNeitherAliveNorVisible(t *testing.T) {
	sp := newExitedArtifactAfterInterruptProvider()
	var stdout, stderr bytes.Buffer

	doStop([]string{"absent-worker"}, sp, nil, nil, 20*time.Millisecond, events.Discard, &stdout, &stderr)

	if sp.stopCalls["absent-worker"] != 0 {
		t.Fatalf("Stop calls for absent-worker = %d, want 0", sp.stopCalls["absent-worker"])
	}
}

func TestStopWaveOrder_HandlesUnknownTemplateWithoutSerialFallback(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	targets := []stopTarget{
		{name: "removed-worker", template: "removed-worker", order: 0},
		{name: "worker", template: "worker", order: 1},
		{name: "db", template: "db", order: 2},
	}

	waves, ok := stopWaveOrder(targets, cfg)
	if !ok {
		t.Fatal("unexpected serial fallback for unknown template")
	}
	if waves[0] != 1 || waves[1] != 0 || waves[2] != 1 {
		t.Fatalf("waves = %#v, want worker in wave 0 and unknown+db in wave 1", waves)
	}
}

func TestStopTargetsBounded_FallsBackToSerialWhenTemplateUnresolved(t *testing.T) {
	sp := newGatedStopProvider()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	for _, name := range []string{"db", "worker", "custom"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- stopTargetsBounded([]stopTarget{
			{name: "db", template: "db", subject: "db", order: 0, resolved: true},
			{name: "worker", template: "worker", subject: "worker", order: 1, resolved: true},
			{name: "custom", template: "custom-session", subject: "custom", order: 2, resolved: false},
		}, cfg, nil, sp, rec, "gc", &stdout, &stderr)
	}()

	first := sp.waitForStops(t, 1)
	if !containsAll(first, "db") {
		t.Fatalf("first serial stop = %v, want db", first)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("db")

	second := sp.waitForStops(t, 1)
	if !containsAll(second, "worker") {
		t.Fatalf("second serial stop = %v, want worker", second)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("worker")

	third := sp.waitForStops(t, 1)
	if !containsAll(third, "custom") {
		t.Fatalf("third serial stop = %v, want custom", third)
	}
	sp.release("custom")

	var stopped int
	awaitCond(t, func() bool {
		select {
		case stopped = <-done:
			return true
		default:
			return false
		}
	}, "stopTargetsBounded finishing")
	if stopped != 3 {
		t.Fatalf("stopped = %d, want 3", stopped)
	}

	if !strings.Contains(stderr.String(), "falling back to serial stop order") {
		t.Fatalf("stderr = %q, want fallback diagnostic", stderr.String())
	}
	if !strings.Contains(stderr.String(), "op=stop") || !strings.Contains(stderr.String(), "outcome=success") {
		t.Fatalf("stderr = %q, want successful stop lifecycle log", stderr.String())
	}
}

func TestStopTargetsBounded_AllUnresolvedFallsBackToSerial(t *testing.T) {
	sp := newGatedStopProvider()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker"},
		},
	}
	for _, name := range []string{"orphan-a", "orphan-b", "orphan-c", "orphan-d"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- stopTargetsBounded([]stopTarget{
			{name: "orphan-a", subject: "orphan-a", order: 0},
			{name: "orphan-b", subject: "orphan-b", order: 1},
			{name: "orphan-c", subject: "orphan-c", order: 2},
			{name: "orphan-d", subject: "orphan-d", order: 3},
		}, cfg, nil, sp, rec, "gc", &stdout, &stderr)
	}()

	first := sp.waitForStops(t, 1)
	if !containsAll(first, "orphan-a") {
		t.Fatalf("first serial stop = %v, want orphan-a", first)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("orphan-a")

	second := sp.waitForStops(t, 1)
	if !containsAll(second, "orphan-b") {
		t.Fatalf("second serial stop = %v, want orphan-b", second)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("orphan-b")

	third := sp.waitForStops(t, 1)
	if !containsAll(third, "orphan-c") {
		t.Fatalf("third serial stop = %v, want orphan-c", third)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("orphan-c")

	fourth := sp.waitForStops(t, 1)
	if !containsAll(fourth, "orphan-d") {
		t.Fatalf("fourth serial stop = %v, want orphan-d", fourth)
	}
	sp.release("orphan-d")

	var stopped int
	awaitCond(t, func() bool {
		select {
		case stopped = <-done:
			return true
		default:
			return false
		}
	}, "stopTargetsBounded finishing")
	if stopped != 4 {
		t.Fatalf("stopped = %d, want 4", stopped)
	}

	if sp.maxInFlight != 1 {
		t.Fatalf("max in-flight stops = %d, want 1", sp.maxInFlight)
	}
	if !strings.Contains(stderr.String(), "falling back to serial stop order") {
		t.Fatalf("stderr = %q, want serial fallback diagnostic", stderr.String())
	}
}

func TestCommitStartResult_LogsSuccessOutcome(t *testing.T) {
	store := beads.NewMemStoreFrom(1, []beads.Bead{{ID: "b1", Type: sessionBeadType, Status: "open"}}, nil)
	candidate := startCandidate{
		info: sessionpkg.Info{
			ID:                  "b1",
			Template:            "worker",
			SessionName:         "worker",
			SessionNameMetadata: "worker",
		},
		tp: TemplateParams{TemplateName: "worker", InstanceName: "worker"},
	}
	result := startResult{
		prepared: preparedStart{
			candidate: candidate,
			coreHash:  "core-hash",
			liveHash:  "live-hash",
		},
		outcome:  "success",
		started:  time.Unix(1, 0),
		finished: time.Unix(2, 0),
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	ok := commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: time.Unix(3, 0)}, rec, 0, &stdout, &stderr)
	if !ok {
		t.Fatal("commitStartResult returned false for success")
	}
	if !strings.Contains(stderr.String(), "op=start") || !strings.Contains(stderr.String(), "outcome=success") {
		t.Fatalf("stderr = %q, want successful start lifecycle log", stderr.String())
	}
}

func TestCommitStartResult_SanitizesMultilineError(t *testing.T) {
	store := newTestStore()
	candidate := startCandidate{
		info: sessionpkg.Info{
			ID:                  "b1",
			Template:            "worker",
			SessionName:         "worker",
			SessionNameMetadata: "worker",
		},
		tp: TemplateParams{TemplateName: "worker", InstanceName: "worker"},
	}
	result := startResult{
		prepared: preparedStart{candidate: candidate},
		err:      fmt.Errorf("boom\nstack line"),
		outcome:  "panic_recovered",
	}
	var stderr bytes.Buffer
	ok := commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: time.Unix(3, 0)}, events.NewFake(), 0, ioDiscard{}, &stderr)
	if ok {
		t.Fatal("commitStartResult returned true for error result")
	}
	got := stderr.String()
	if strings.Contains(got, "boom\nstack line") {
		t.Fatalf("stderr = %q, want escaped multiline error", got)
	}
	if !strings.Contains(got, "boom\\nstack line") {
		t.Fatalf("stderr = %q, want escaped multiline error", got)
	}
}

func TestCommitStartResult_TerminalProviderErrorMarksUnhealthy(t *testing.T) {
	store := newTestStore()
	session := makeBead("b1", map[string]string{
		"template":     "worker",
		"session_name": "worker",
		"state":        "active",
		"last_woke_at": "2026-05-27T12:00:00Z",
	})
	session.Type = sessionBeadType
	session.Labels = []string{sessionBeadLabel}
	session.Title = "worker"
	candidate := startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp:   TemplateParams{TemplateName: "worker", InstanceName: "worker"},
	}
	result := startResult{
		prepared: preparedStart{candidate: candidate},
		err:      fmt.Errorf("model_not_found: gpt-5.3-codex-spark"),
		outcome:  "provider_error",
	}

	if commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: time.Unix(3, 0)}, events.NewFake(), 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("commitStartResult returned true for terminal provider error")
	}
	got := store.metadata[session.ID]
	if got[sessionHealthStateMetadataKey] != "unhealthy" {
		t.Fatalf("session health = %q, want unhealthy", got[sessionHealthStateMetadataKey])
	}
	if got[sessionHealthReasonMetadataKey] != "model_not_found" {
		t.Fatalf("health reason = %q, want model_not_found", got[sessionHealthReasonMetadataKey])
	}
	if got[sessionDrainableMetadataKey] != boolMetadata(true) {
		t.Fatalf("drainable = %q, want true", got[sessionDrainableMetadataKey])
	}
	if got["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared", got["last_woke_at"])
	}
}

func seedTerminalPendingCreate(t *testing.T, store beads.Store) beads.Bead {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":             "worker",
			"session_name":         "worker",
			"state":                "creating",
			"pending_create_claim": "true",
			"generation":           "1",
			"instance_token":       "tok-1",
			"last_woke_at":         "2026-05-27T12:00:00Z",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func terminalPendingCreateResult(t *testing.T, store beads.Store, id string, now time.Time) startResult {
	t.Helper()
	info, err := sessionFrontDoor(store).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return startResult{
		prepared:        preparedStart{candidate: startCandidate{info: info, tp: TemplateParams{TemplateName: "worker", SessionName: "worker"}}},
		err:             errors.New("model_not_found: gpt-5.3-codex-spark"),
		outcome:         "provider_error",
		started:         now,
		finished:        now,
		rollbackPending: true,
	}
}

// A pending create whose first start hits a terminal provider error closes as
// failed-create and keeps the terminal record (ga-z8yi2j: marking first cleared
// the claim the fenced rollback requires, so the row stayed open and asleep).
func TestCommitStartResult_TerminalProviderErrorRollsBackPendingCreate(t *testing.T) {
	store := beads.NewMemStore()
	b := seedTerminalPendingCreate(t, store)
	now := time.Unix(3, 0).UTC()
	result := terminalPendingCreateResult(t, store, b.ID, now)
	var stderr bytes.Buffer
	if commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: now}, events.NewFake(), 0, &stderr, &stderr) {
		t.Fatal("commitStartResult returned true for a terminal provider error")
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed (stderr %q)", got.Status, stderr.String())
	}
	for key, want := range map[string]string{
		"state":                                 "failed-create",
		"pending_create_claim":                  "",
		"sleep_reason":                          "provider-terminal-error",
		sessionProviderTerminalErrorMetadataKey: "model_not_found",
		sessionHealthStateMetadataKey:           "unhealthy",
	} {
		if got.Metadata[key] != want {
			t.Errorf("%s = %q, want %q", key, got.Metadata[key], want)
		}
	}
}

// The terminal mark shares the rollback's fence: a result whose observed
// incarnation was superseded must neither close nor mark the newer one.
func TestCommitStartResult_TerminalProviderErrorLeavesSupersededPendingCreateUntouched(t *testing.T) {
	store := beads.NewMemStore()
	b := seedTerminalPendingCreate(t, store)
	now := time.Unix(3, 0).UTC()
	result := terminalPendingCreateResult(t, store, b.ID, now)
	if err := store.SetMetadata(b.ID, "instance_token", "tok-2"); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: now}, events.NewFake(), 0, &stderr, &stderr)
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == "closed" {
		t.Fatal("a superseded incarnation was closed by a stale terminal-error result")
	}
	if got.Metadata["pending_create_claim"] != "true" || got.Metadata["state"] != "creating" || got.Metadata[sessionProviderTerminalErrorMetadataKey] != "" {
		t.Fatalf("superseded row claim/state/terminal = %q/%q/%q, want true/creating/empty",
			got.Metadata["pending_create_claim"], got.Metadata["state"], got.Metadata[sessionProviderTerminalErrorMetadataKey])
	}
}

func TestInterruptTargetsBounded_LogsSuccessOutcome(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	sent := interruptTargetsBounded([]stopTarget{{name: "worker", template: "worker", resolved: true}}, nil, nil, sp, &stderr)
	if sent != 1 {
		t.Fatalf("sent = %d, want 1", sent)
	}
	if !strings.Contains(stderr.String(), "op=interrupt") || !strings.Contains(stderr.String(), "outcome=success") {
		t.Fatalf("stderr = %q, want successful interrupt lifecycle log", stderr.String())
	}
}

func TestInterruptTargetsBounded_BroadcastsAllTargetsConcurrently(t *testing.T) {
	sp := newGatedStopProvider()
	targets := []stopTarget{
		{name: "db", template: "db", resolved: true},
		{name: "api", template: "api", resolved: true},
		{name: "worker", template: "worker", resolved: true},
		{name: "audit", template: "audit", resolved: true},
	}
	for _, target := range targets {
		if err := sp.Start(context.Background(), target.name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}

	done := make(chan int, 1)
	go func() {
		done <- interruptTargetsBounded(targets, nil, nil, sp, ioDiscard{})
	}()

	first := sp.waitForInterrupts(t, len(targets))
	if !containsAll(first, "db", "api", "worker", "audit") {
		t.Fatalf("interrupt wave = %v, want all targets", first)
	}
	sp.ensureNoFurtherInterrupt(t, 150*time.Millisecond)
	for _, name := range first {
		sp.releaseInterrupt(name)
	}

	var sent int
	awaitCond(t, func() bool {
		select {
		case sent = <-done:
			return true
		default:
			return false
		}
	}, "interruptTargetsBounded finishing")
	if sent != len(targets) {
		t.Fatalf("sent = %d, want %d", sent, len(targets))
	}
}

func TestInterruptTargetsBounded_RespectsInterruptCap(t *testing.T) {
	sp := newGatedStopProvider()
	targets := make([]stopTarget, 0, defaultMaxParallelInterrupts+1)
	for i := 0; i < defaultMaxParallelInterrupts+1; i++ {
		name := fmt.Sprintf("worker-%d", i+1)
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, stopTarget{name: name, template: name, resolved: true})
	}

	done := make(chan int, 1)
	go func() {
		done <- interruptTargetsBounded(targets, nil, nil, sp, ioDiscard{})
	}()

	first := sp.waitForInterrupts(t, defaultMaxParallelInterrupts)
	sp.ensureNoFurtherInterrupt(t, 150*time.Millisecond)
	for _, name := range first {
		sp.releaseInterrupt(name)
	}

	second := sp.waitForInterrupts(t, 1)
	sp.releaseInterrupt(second[0])

	var sent int
	awaitCond(t, func() bool {
		select {
		case sent = <-done:
			return true
		default:
			return false
		}
	}, "interruptTargetsBounded finishing")
	if sent != len(targets) {
		t.Fatalf("sent = %d, want %d", sent, len(targets))
	}
}

func TestInterruptTargetsBounded_StopsPoolManagedSessions(t *testing.T) {
	sp := runtime.NewFake()
	for _, name := range []string{"human-worker", "pool-worker"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	targets := []stopTarget{
		{name: "human-worker", template: "worker", resolved: true, poolManaged: false},
		{name: "pool-worker", template: "pool", resolved: true, poolManaged: true},
	}
	var stderr bytes.Buffer
	sent := interruptTargetsBounded(targets, nil, nil, sp, &stderr)
	if sent != 1 {
		t.Fatalf("sent = %d, want 1 (only human-worker)", sent)
	}
	if !strings.Contains(stderr.String(), "stopped_pool_managed") {
		t.Fatalf("stderr = %q, want stopped_pool_managed log entry", stderr.String())
	}
	// Pool-managed session should have been stopped, not interrupted.
	if sp.IsRunning("pool-worker") {
		t.Fatal("pool-worker should have been stopped")
	}
	// Human worker should still be running (only interrupted, not stopped).
	if !sp.IsRunning("human-worker") {
		t.Fatal("human-worker should still be running (only interrupted)")
	}
}

func TestExecutePreparedStartWave_PanicIncludesStackTrace(t *testing.T) {
	city := t.TempDir()
	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{{
			candidate: startCandidate{info: sessionpkg.Info{SessionName: "worker", SessionNameMetadata: "worker"}},
			cfg:       runtime.Config{Command: "panic-provider"},
		}},
		city,
		&panicStartProvider{Fake: runtime.NewFake()},
		nil,
		nil,
		time.Second,
		1,
	)
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].outcome != "panic_recovered" {
		t.Fatalf("outcome = %q, want panic_recovered", results[0].outcome)
	}
	if results[0].err == nil || !strings.Contains(results[0].err.Error(), "goroutine") {
		t.Fatalf("err = %v, want stack trace", results[0].err)
	}
}

func TestExecuteTargetWave_PanicIncludesStackTrace(t *testing.T) {
	results := executeTargetWave([]stopTarget{{name: "worker"}}, 1, time.Second, func(stopTarget) error {
		panic("boom")
	})
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].outcome != "panic_recovered" {
		t.Fatalf("outcome = %q, want panic_recovered", results[0].outcome)
	}
	if results[0].err == nil || !strings.Contains(results[0].err.Error(), "goroutine") {
		t.Fatalf("err = %v, want stack trace", results[0].err)
	}
}

func TestStopTargetsBounded_SanitizesMultilineStopError(t *testing.T) {
	sp := &multilineStopProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer
	stopped := stopTargetsBounded([]stopTarget{{name: "worker", template: "worker", subject: "worker", resolved: true}}, &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}, nil, sp, rec, "gc", &stdout, &stderr)
	if stopped != 0 {
		t.Fatalf("stopped = %d, want 0", stopped)
	}
	got := stderr.String()
	if strings.Contains(got, "boom\nstack line") {
		t.Fatalf("stderr = %q, want escaped multiline error", got)
	}
	if !strings.Contains(got, "boom\\nstack line") {
		t.Fatalf("stderr = %q, want escaped multiline error", got)
	}
}

func TestLogLifecycleOutcome_SanitizesMultilineErrors(t *testing.T) {
	var stderr bytes.Buffer
	logLifecycleOutcome(&stderr, "stop", 0, "worker", "worker", "panic_recovered",
		time.Unix(1, 0), time.Unix(2, 0), fmt.Errorf("boom\nstack line"))
	got := stderr.String()
	if strings.Contains(got, "boom\nstack line") {
		t.Fatalf("stderr = %q, want escaped newline in error text", got)
	}
	if !strings.Contains(got, "err=boom\\nstack line") {
		t.Fatalf("stderr = %q, want escaped multiline error", got)
	}
}

func TestStopWaveOrder_PreservesTransitiveSubsetOrdering(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "api", MaxActiveSessions: intPtr(1), DependsOn: []string{"cache"}},
			{Name: "cache", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1)},
		},
	}
	targets := []stopTarget{
		{name: "api", template: "api", order: 0},
		{name: "db", template: "db", order: 1},
	}

	waves, ok := stopWaveOrder(targets, cfg)
	if !ok {
		t.Fatal("unexpected serial fallback for transitive subset")
	}
	if waves[0] != 0 || waves[1] != 1 {
		t.Fatalf("waves = %#v, want api before db via transitive dependency", waves)
	}
}

func TestStopWaveOrder_FallsBackToSerialOnCycle(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "api", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1), DependsOn: []string{"api"}},
		},
	}
	targets := []stopTarget{
		{name: "api", template: "api", order: 0},
		{name: "db", template: "db", order: 1},
	}

	waves, ok := stopWaveOrder(targets, cfg)
	if ok {
		t.Fatal("expected serial fallback for cycle")
	}
	if waves[0] != 0 || waves[1] != 1 {
		t.Fatalf("waves = %#v, want strict serial fallback", waves)
	}
}

func TestCandidateWaveOrder_FallsBackToSerialOnCycle(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "api", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db", MaxActiveSessions: intPtr(1), DependsOn: []string{"api"}},
		},
	}
	candidates := []startCandidate{
		{
			info:  sessionpkg.Info{SessionName: "api", SessionNameMetadata: "api", Template: "api"},
			tp:    TemplateParams{TemplateName: "api"},
			order: 0,
		},
		{
			info:  sessionpkg.Info{SessionName: "db", SessionNameMetadata: "db", Template: "db"},
			tp:    TemplateParams{TemplateName: "db"},
			order: 1,
		},
	}

	waves, ok := candidateWaveOrder(candidates, cfg, map[string]TemplateParams{}, runtime.NewFake(), "city", nil, clock.Real{}, newDependencyProbePass(context.Background(), "", io.Discard))
	if ok {
		t.Fatal("expected serial fallback for cycle")
	}
	if waves[0] != 0 || waves[1] != 1 {
		t.Fatalf("waves = %#v, want strict serial fallback", waves)
	}
}

func TestCandidateWaveOrder_UsesLegacyAgentLabelTemplate(t *testing.T) {
	store := beads.NewMemStore()
	for _, bead := range []beads.Bead{
		{
			Title:  "db",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:frontend/db"},
			Metadata: map[string]string{
				"template":     "frontend/db",
				"session_name": "custom-db",
			},
		},
		{
			Title:  "worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
			Metadata: map[string]string{
				"template":     "worker",
				"session_name": "custom-worker-1",
				"pool_slot":    "1",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.City{
		Workspace: config.Workspace{SessionTemplate: "{{.Agent}}"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", DependsOn: []string{"frontend/db"}, MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
			{Name: "db", Dir: "frontend", MaxActiveSessions: intPtr(1)},
		},
	}
	candidates := []startCandidate{
		{
			info: sessionpkg.Info{
				Labels:              []string{sessionBeadLabel, "agent:frontend/worker-1"},
				Template:            "worker",
				SessionName:         "custom-worker-1",
				SessionNameMetadata: "custom-worker-1",
				PoolSlot:            "1",
			},
			tp:    TemplateParams{TemplateName: "frontend/worker"},
			order: 0,
		},
		{
			info: sessionpkg.Info{
				Template:            "frontend/db",
				SessionName:         "custom-db",
				SessionNameMetadata: "custom-db",
			},
			tp:    TemplateParams{TemplateName: "frontend/db"},
			order: 1,
		},
	}

	waves, ok := candidateWaveOrder(candidates, cfg, map[string]TemplateParams{}, runtime.NewFake(), "city", store, clock.Real{}, newDependencyProbePass(context.Background(), "", io.Discard))
	if !ok {
		t.Fatal("unexpected serial fallback")
	}
	if waves[0] != 1 || waves[1] != 0 {
		t.Fatalf("waves = %#v, want legacy worker after db", waves)
	}
}

// dieAfterStartProvider starts the session successfully, then immediately
// removes it so IsRunning returns false. This simulates a session that
// dies immediately after start (e.g., stale resume key).
type dieAfterStartProvider struct {
	*runtime.Fake
}

func (p *dieAfterStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	// Simulate the pane dying immediately.
	_ = p.Stop(name)
	return nil
}

func (p *dieAfterStartProvider) IsRunning(name string) bool {
	return p.Fake.IsRunning(name)
}

// zombieAfterStartProvider leaves the runtime container/pane present but marks
// the actual agent process dead. This matches wrappers that keep tmux alive
// after the CLI exits with a stale resume-session error.
type zombieAfterStartProvider struct {
	*runtime.Fake
}

func (p *zombieAfterStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	p.Zombies[name] = true
	return nil
}

type alreadyRunningThenFalseProvider struct {
	*runtime.Fake
	isRunning map[string][]bool
}

func (p *alreadyRunningThenFalseProvider) IsRunning(name string) bool {
	sequence := p.isRunning[name]
	if len(sequence) == 0 {
		return p.Fake.IsRunning(name)
	}
	current := sequence[0]
	p.isRunning[name] = sequence[1:]
	return current
}

type falseNegativeAfterStartProvider struct {
	*runtime.Fake
	falseAfterStart map[string]bool
}

func (p *falseNegativeAfterStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	if p.falseAfterStart == nil {
		p.falseAfterStart = make(map[string]bool)
	}
	p.falseAfterStart[name] = true
	return nil
}

func (p *falseNegativeAfterStartProvider) IsRunning(name string) bool {
	if p.falseAfterStart[name] {
		_ = p.Fake.IsRunning(name)
		return false
	}
	return p.Fake.IsRunning(name)
}

type falseNegativeExistingProvider struct {
	*runtime.Fake
}

func (p *falseNegativeExistingProvider) IsRunning(name string) bool {
	_ = p.Fake.IsRunning(name)
	return false
}

type existingProcessAliveSequenceProvider struct {
	*runtime.Fake
	alive map[string][]bool
}

func (p *existingProcessAliveSequenceProvider) IsRunning(name string) bool {
	_ = p.Fake.IsRunning(name)
	return false
}

func (p *existingProcessAliveSequenceProvider) ProcessAlive(name string, processNames []string) bool {
	if len(processNames) == 0 {
		return p.Fake.ProcessAlive(name, processNames)
	}
	sequence := p.alive[name]
	if len(sequence) == 0 {
		return p.Fake.ProcessAlive(name, processNames)
	}
	current := sequence[0]
	p.alive[name] = sequence[1:]
	_ = p.Fake.ProcessAlive(name, processNames)
	return current
}

func fakeRuntimeCallCount(fake *runtime.Fake, method string) int {
	count := 0
	for _, call := range fake.Calls {
		if call.Method == method {
			count++
		}
	}
	return count
}

type manualStartStabilityGate struct {
	entered      chan struct{}
	released     chan struct{}
	exited       chan struct{}
	enteredOnce  sync.Once
	releasedOnce sync.Once
	exitedOnce   sync.Once
}

type manualStartStabilityWaiter struct {
	mu     sync.Mutex
	gates  map[string]*manualStartStabilityGate
	closed bool
}

func newManualStartStabilityWaiter(t *testing.T) *manualStartStabilityWaiter {
	t.Helper()
	waiter := &manualStartStabilityWaiter{gates: make(map[string]*manualStartStabilityGate)}
	t.Cleanup(waiter.close)
	return waiter
}

func (w *manualStartStabilityWaiter) wait(ctx context.Context, name string) bool {
	gate := w.gate(name)
	gate.enteredOnce.Do(func() { close(gate.entered) })
	defer gate.exitedOnce.Do(func() { close(gate.exited) })
	select {
	case <-gate.released:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *manualStartStabilityWaiter) gate(name string) *manualStartStabilityGate {
	w.mu.Lock()
	defer w.mu.Unlock()
	if gate := w.gates[name]; gate != nil {
		return gate
	}
	gate := &manualStartStabilityGate{
		entered:  make(chan struct{}),
		released: make(chan struct{}),
		exited:   make(chan struct{}),
	}
	if w.closed {
		gate.releasedOnce.Do(func() { close(gate.released) })
	}
	w.gates[name] = gate
	return gate
}

func (w *manualStartStabilityWaiter) release(name string) {
	gate := w.gate(name)
	gate.releasedOnce.Do(func() { close(gate.released) })
}

func (w *manualStartStabilityWaiter) close() {
	w.mu.Lock()
	w.closed = true
	gates := make([]*manualStartStabilityGate, 0, len(w.gates))
	for _, gate := range w.gates {
		gates = append(gates, gate)
	}
	w.mu.Unlock()
	for _, gate := range gates {
		gate.releasedOnce.Do(func() { close(gate.released) })
	}
}

func awaitStartStabilitySignal(t *testing.T, signal <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatalf("timed out waiting for %s", description)
	}
}

func immediateStartStabilityWaiter(context.Context, string) bool {
	return true
}

func immediateSessionStaleKeyDetectionWaiter(context.Context, string) error {
	return nil
}

func TestExecutePreparedStartWave_ParallelStabilitySignalsAreSessionScoped(t *testing.T) {
	city := t.TempDir()
	sp := runtime.NewFake()
	newItem := func(id, name string) preparedStart {
		return preparedStart{
			candidate: startCandidate{
				info: sessionpkg.Info{
					ID:                  id,
					SessionName:         name,
					SessionNameMetadata: name,
					SessionKey:          "resume-key",
					Template:            "worker",
				},
				tp: TemplateParams{
					Command:      "claude --resume resume-key",
					SessionName:  name,
					TemplateName: "worker",
				},
			},
			cfg: runtime.Config{Command: "claude --resume resume-key"},
		}
	}
	waiter := newManualStartStabilityWaiter(t)
	resultsCh := make(chan []startResult, 1)
	go func() {
		resultsCh <- executePreparedStartWaveForCity(
			context.Background(),
			[]preparedStart{
				newItem("gc-first", "first-agent"),
				newItem("gc-second", "second-agent"),
			},
			city,
			sp,
			nil,
			nil,
			10*time.Second,
			2,
			withStartStabilityWaiter(waiter.wait),
		)
	}()

	firstGate := waiter.gate("first-agent")
	secondGate := waiter.gate("second-agent")
	awaitStartStabilitySignal(t, firstGate.entered, "first-agent stability entry")
	awaitStartStabilitySignal(t, secondGate.entered, "second-agent stability entry")
	isRunningCallsBeforeProbe := fakeRuntimeCallCount(sp, "IsRunning")

	waiter.release("first-agent")
	awaitStartStabilitySignal(t, firstGate.exited, "first-agent stability exit")
	select {
	case <-secondGate.exited:
		t.Fatal("releasing first-agent also released second-agent")
	default:
	}
	select {
	case results := <-resultsCh:
		t.Fatalf("parallel wave completed while second-agent remained gated: %+v", results)
	default:
	}

	waiter.release("second-agent")
	var results []startResult
	select {
	case results = <-resultsCh:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("timed out waiting for independently released start wave")
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	for i, result := range results {
		if result.err != nil || result.outcome != TraceOutcomeSuccess {
			t.Fatalf("result[%d] = {outcome:%q err:%v}, want successful start", i, result.outcome, result.err)
		}
	}
	if got := fakeRuntimeCallCount(sp, "IsRunning"); got != isRunningCallsBeforeProbe+2 {
		t.Fatalf("IsRunning calls after both stability signals = %d, want %d", got, isRunningCallsBeforeProbe+2)
	}
}

func TestExecutePreparedStartWave_ThreadsInnerStabilitySignalThroughWorkerBoundary(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := sessionpkg.NewManagerWithOptions(beadstest.Sessions(store), sp, sessionpkg.WithCityPath(t.TempDir()))
	info, err := mgr.CreateSession(context.Background(), sessionpkg.CreateOptions{
		BeadOnly: true,
		Template: "worker",
		Command:  "claude",
		WorkDir:  "/tmp",
		Provider: "claude",
		Resume: sessionpkg.ProviderResume{
			ResumeFlag:    "--resume",
			SessionIDFlag: "--session-id",
		},
		ExtraMeta: map[string]string{"session_origin": "named"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	item := preparedStart{
		candidate: startCandidate{
			info: info,
			tp: TemplateParams{
				Command:      "claude --resume " + info.SessionKey,
				SessionName:  info.SessionName,
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{Command: "claude --resume " + info.SessionKey},
	}
	waiter := newManualStartStabilityWaiter(t)
	city := t.TempDir()
	item, release := leasedStart(t, city, item)
	defer release()
	resultsCh := make(chan []startResult, 1)
	go func() {
		resultsCh <- executePreparedStartWaveForCity(
			context.Background(),
			[]preparedStart{item},
			city,
			sp,
			store,
			nil,
			10*time.Second,
			1,
			withStartStabilityWaiter(immediateStartStabilityWaiter),
			withSessionStaleKeyDetectionWaiter(func(ctx context.Context, name string) error {
				if waiter.wait(ctx, name) {
					return nil
				}
				return ctx.Err()
			}),
		)
	}()

	gate := waiter.gate(info.SessionName)
	awaitStartStabilitySignal(t, gate.entered, "inner session stability entry")
	select {
	case results := <-resultsCh:
		t.Fatalf("start wave completed before inner stability release: %+v", results)
	default:
	}
	waiter.release(info.SessionName)
	select {
	case results := <-resultsCh:
		if len(results) != 1 || results[0].err != nil || results[0].outcome != TraceOutcomeSuccess {
			t.Fatalf("results = %+v, want one successful start", results)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("timed out waiting for worker-boundary start after inner stability release")
	}
}

func TestExecutePreparedStartWave_StaleSessionKeyDetected(t *testing.T) {
	city := t.TempDir()
	sp := &dieAfterStartProvider{Fake: runtime.NewFake()}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-99",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				SessionKey:          "stale-key-abc",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude --resume stale-key-abc",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{Command: "claude --resume stale-key-abc"},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err == nil {
		t.Fatal("expected error for session that died during startup with stale key")
	}
	if !strings.Contains(r.err.Error(), "died during startup") {
		t.Fatalf("unexpected error: %v", r.err)
	}
}

func TestExecutePreparedStartWave_StaleSessionKeyDetectedWhenPaneSurvives(t *testing.T) {
	city := t.TempDir()
	sp := &zombieAfterStartProvider{Fake: runtime.NewFake()}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-99",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				SessionKey:          "stale-key-abc",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude --resume stale-key-abc",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude --resume stale-key-abc",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err == nil {
		t.Fatal("expected error for dead agent process left behind in a live pane")
	}
	if !strings.Contains(r.err.Error(), "died during startup") {
		t.Fatalf("unexpected error: %v", r.err)
	}
}

// startCtxDieProvider starts the session, kills it at once unless keepAlive is
// set, and hands the test the context Start ran under. With overrun set, Start
// returns only after that context has ended, as a provider that ignores its
// start deadline does.
type startCtxDieProvider struct {
	*runtime.Fake
	keepAlive bool
	overrun   bool
	startCtx  chan context.Context
}

func (p *startCtxDieProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	if !p.keepAlive {
		_ = p.Stop(name)
	}
	p.startCtx <- ctx
	if p.overrun {
		<-ctx.Done()
	}
	return nil
}

// TestExecutePreparedStartWave_PostStartLivenessOutlastsStartupTimeout pins
// that the post-start liveness check gets its whole stability window even when
// Start used most of startupTimeout. The window used to run on the start's
// timeout context, so a Start that returned with less than the window left
// skipped the check, and a session dead right after Start counted as started.
// A session still alive after such a window counts as started: the window
// running past startupTimeout is not a startup timeout.
//
// A Start that overran startupTimeout is a startup timeout whether or not its
// session lived, so it skips the check: it fails with a deadline error at
// once, and a pending create is not rolled back but records a wake failure
// and stays open for the next attempt.
func TestExecutePreparedStartWave_PostStartLivenessOutlastsStartupTimeout(t *testing.T) {
	type gatedStart struct {
		name string
		info sessionpkg.Info
		tp   TemplateParams
		cfg  runtime.Config
	}
	cases := []gatedStart{{
		name: "resumed with a session key",
		info: sessionpkg.Info{ID: "gc-99", SessionName: "test-agent", SessionNameMetadata: "test-agent", SessionKey: "stale-key-abc", Template: "worker"},
		tp:   TemplateParams{Command: "claude --resume stale-key-abc", SessionName: "test-agent", TemplateName: "worker"},
		cfg:  runtime.Config{Command: "claude --resume stale-key-abc"},
	}}
	if initialMessageRidesStartupPrompt(true) {
		cases = append(cases, gatedStart{
			name: "ACP start with a startup prompt",
			info: sessionpkg.Info{ID: "gc-98", SessionName: "test-agent", SessionNameMetadata: "test-agent", Template: "worker"},
			tp:   TemplateParams{Command: "agent --acp", SessionName: "test-agent", TemplateName: "worker", IsACP: true},
			cfg:  runtime.Config{Command: "agent --acp", Nudge: "startup prompt"},
		})
	}
	for _, tc := range cases {
		for _, overrun := range []bool{false, true} {
			// Only the ACP startup-prompt gate skips the check after an
			// overrun; a resumed session key is checked either way.
			if overrun && !tc.tp.IsACP {
				continue
			}
			for _, alive := range []bool{false, true} {
				name := tc.name
				if overrun {
					name += ", Start overran startupTimeout"
				}
				if alive {
					name += ", alive"
				} else {
					name += ", dead"
				}
				t.Run(name, func(t *testing.T) {
					if overrun {
						runOverranStartupTimeout(t, tc.info, tc.tp, tc.cfg, alive)
						return
					}
					runPostStartLivenessOutlastsStartupTimeout(t, tc.info, tc.tp, tc.cfg, alive)
				})
			}
		}
	}
}

// runPostStartLivenessOutlastsStartupTimeout runs one gated start whose Start
// returns inside startupTimeout and whose stability window ends after it.
func runPostStartLivenessOutlastsStartupTimeout(t *testing.T, info sessionpkg.Info, tp TemplateParams, cfg runtime.Config, alive bool) {
	sp := &startCtxDieProvider{Fake: runtime.NewFake(), keepAlive: alive, startCtx: make(chan context.Context, 1)}
	// The window ends only after the start's timeout has passed;
	// like waitForStartStability, it reports false when its own
	// context ended first.
	windowOutlastsStartupTimeout := func(ctx context.Context, _ string) bool {
		var startCtx context.Context
		select {
		case startCtx = <-sp.startCtx:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("timed out waiting for Start")
			return false
		}
		select {
		case <-startCtx.Done():
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("timed out waiting for the startup timeout")
			return false
		}
		return ctx.Err() == nil
	}
	item := preparedStart{candidate: startCandidate{info: info, tp: tp}, cfg: cfg}

	results := executePreparedStartWaveForCity(context.Background(), []preparedStart{item}, t.TempDir(), sp, nil, nil, 250*time.Millisecond, 1,
		withStartStabilityWaiter(windowOutlastsStartupTimeout))
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	r := results[0]
	if alive {
		if r.err != nil || r.outcome != TraceOutcomeSuccess || r.diedDuringStartup {
			t.Fatalf("result = err %v, outcome %s, diedDuringStartup %v; want the live session started", r.err, r.outcome, r.diedDuringStartup)
		}
		return
	}
	if r.err == nil || !strings.Contains(r.err.Error(), "died during startup") || !r.diedDuringStartup {
		t.Fatalf("result = err %v, outcome %s, diedDuringStartup %v; want the dead session reported as dying during startup", r.err, r.outcome, r.diedDuringStartup)
	}
}

// runOverranStartupTimeout runs one gated start of a pending create whose
// Start returns only after startupTimeout has passed, then commits the failure
// as the reconciler does.
func runOverranStartupTimeout(t *testing.T, info sessionpkg.Info, tp TemplateParams, cfg runtime.Config, alive bool) {
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	meta := map[string]string{
		"session_name":              info.SessionName,
		"template":                  info.Template,
		"state":                     "creating",
		"pending_create_claim":      "true",
		"pending_create_started_at": now.Format(time.RFC3339),
	}
	if info.SessionKey != "" {
		meta["session_key"] = info.SessionKey
	}
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{Title: info.SessionName, Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	pending := sessiontest.SeedBead(t, bead)
	if !pending.PendingCreateClaim || pending.SessionKey != info.SessionKey {
		t.Fatalf("seeded info = pending %v, session key %q; want a pending create with session key %q", pending.PendingCreateClaim, pending.SessionKey, info.SessionKey)
	}

	sp := &startCtxDieProvider{Fake: runtime.NewFake(), keepAlive: alive, overrun: true, startCtx: make(chan context.Context, 1)}
	var windows atomic.Int32
	countWindow := func(context.Context, string) bool {
		windows.Add(1)
		return true
	}
	item := preparedStart{candidate: startCandidate{info: pending, tp: tp}, cfg: cfg}

	results := executePreparedStartWaveForCity(context.Background(), []preparedStart{item}, t.TempDir(), sp, nil, nil, 50*time.Millisecond, 1,
		withStartStabilityWaiter(countWindow))
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}
	r := results[0]
	if n := windows.Load(); n != 0 {
		t.Errorf("stability window ran %d times, want none after a Start that overran startupTimeout", n)
	}
	if r.outcome != TraceOutcomeDeadlineExceeded || !errors.Is(r.err, context.DeadlineExceeded) || r.diedDuringStartup || r.rollbackPending {
		t.Errorf("result = err %v, outcome %s, diedDuringStartup %v, rollbackPending %v; want a startup timeout that keeps the pending create",
			r.err, r.outcome, r.diedDuringStartup, r.rollbackPending)
	}
	if r.err == nil {
		t.Fatal("the overran start reported no error")
	}

	commitStartFailure(r, sessionFrontDoor(store), &clock.Fake{Time: now}, events.Discard, 0, io.Discard, nil)
	after, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status == "closed" || after.Metadata["wake_attempts"] != "1" {
		t.Fatalf("bead after commit = status %s, wake_attempts %q, close_reason %q; want it open with one wake failure for the next attempt",
			after.Status, after.Metadata["wake_attempts"], after.Metadata["close_reason"])
	}
}

func TestExecutePreparedStartWave_NoStaleCheckWithoutSessionKey(t *testing.T) {
	city := t.TempDir()
	sp := &dieAfterStartProvider{Fake: runtime.NewFake()}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-99",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{Command: "claude"},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("session without session_key should not get stale key error, got: %v", r.err)
	}
}

func TestExecutePreparedStartWave_SkipsStaleKeyProbeWhenSessionAlreadyRunning(t *testing.T) {
	sp := &alreadyRunningThenFalseProvider{
		Fake: runtime.NewFake(),
		isRunning: map[string][]bool{
			"test-agent": {true, false},
		},
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-100",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				SessionKey:          "still-valid-key",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude --resume still-valid-key",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{Command: "claude --resume still-valid-key"},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		t.TempDir(),
		sp,
		nil,
		nil,
		10*time.Second, 1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("already-running session should not fail stale-key detection, got: %v", r.err)
	}
	if got := fakeRuntimeCallCount(sp.Fake, "Start"); got != 0 {
		t.Fatalf("Start calls = %d, want 0", got)
	}
	if remaining := len(sp.isRunning["test-agent"]); remaining != 1 {
		t.Fatalf("remaining scripted IsRunning results = %d, want 1", remaining)
	}
}

func TestExecutePreparedStartWave_AlreadyRunningRequiresLiveProcess(t *testing.T) {
	city := t.TempDir()
	sp := &zombieAfterStartProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{ProcessNames: []string{"claude"}}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-101",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				SessionKey:          "still-valid-key",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude --resume still-valid-key",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude --resume still-valid-key",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	// The dead agent process must not be silently adopted as alive: the
	// stale session is recycled (stop + fresh start), and because the
	// recycled start dies again with the same stale resume key, the
	// post-start probe still reports the death so recordWakeFailure can
	// clear the key for the next attempt.
	if got := fakeRuntimeCallCount(sp.Fake, "Stop"); got != 1 {
		t.Fatalf("Stop calls = %d, want 1 (zombie recycle)", got)
	}
	if got := fakeRuntimeCallCount(sp.Fake, "Start"); got != 2 {
		t.Fatalf("Start calls = %d, want 2 (setup + recycled start)", got)
	}
	if r.err == nil {
		t.Fatal("expected recycled start that dies again to fail liveness validation")
	}
	if !strings.Contains(r.err.Error(), "died during startup") {
		t.Fatalf("unexpected error: %v", r.err)
	}
}

func TestExecutePreparedStartWave_RecyclesZombieSession(t *testing.T) {
	city := t.TempDir()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{ProcessNames: []string{"claude"}}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	// Simulate a session that survived a supervisor restart with its pane
	// alive but its agent process gone (e.g. the CLI exited to the shell).
	sp.Zombies["test-agent"] = true
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-102",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("zombie session should be recycled, not wedge the start: %v", r.err)
	}
	if r.outcome != "success" {
		t.Fatalf("outcome = %q, want success", r.outcome)
	}
	if got := fakeRuntimeCallCount(sp, "Stop"); got != 1 {
		t.Fatalf("Stop calls = %d, want 1 (zombie recycle)", got)
	}
	if got := fakeRuntimeCallCount(sp, "Start"); got != 2 {
		t.Fatalf("Start calls = %d, want 2 (setup + recycled start)", got)
	}
}

func TestExecutePreparedStartWave_RecyclesZombieSessionDespitePendingCreateMismatch(t *testing.T) {
	city := t.TempDir()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{ProcessNames: []string{"claude"}}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	// The surviving session carries a previous incarnation's identity and
	// its agent process is dead. Identity mismatch must not preempt the
	// recycle: rolling the pending create back would just recreate the
	// bead next tick and hit the same zombie forever.
	if err := sp.SetMeta("test-agent", "GC_SESSION_ID", "gc-previous-incarnation"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	sp.Zombies["test-agent"] = true
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                         "gc-103",
				SessionName:                "test-agent",
				SessionNameMetadata:        "test-agent",
				Template:                   "worker",
				InstanceToken:              "tok-current",
				PendingCreateClaim:         true,
				PendingCreateClaimMetadata: "true",
			},
			tp: TemplateParams{
				Command:      "claude",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("zombie session should be recycled despite identity mismatch: %v", r.err)
	}
	if r.outcome != "success" {
		t.Fatalf("outcome = %q, want success", r.outcome)
	}
	if got := fakeRuntimeCallCount(sp, "Stop"); got != 1 {
		t.Fatalf("Stop calls = %d, want 1 (zombie recycle)", got)
	}
	if got := fakeRuntimeCallCount(sp, "Start"); got != 2 {
		t.Fatalf("Start calls = %d, want 2 (setup + recycled start)", got)
	}
}

func TestExecutePreparedStartWave_AlreadyRunningFalseNegativeUsesProcessAliveFallback(t *testing.T) {
	sp := &falseNegativeExistingProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{ProcessNames: []string{"claude"}}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-102",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				SessionKey:          "still-valid-key",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude --resume still-valid-key",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude --resume still-valid-key",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		t.TempDir(),
		sp,
		nil,
		nil,
		10*time.Second, 1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("process liveness fallback should recover already-running IsRunning false negative, got: %v", r.err)
	}
	if got := fakeRuntimeCallCount(sp.Fake, "Start"); got != 1 {
		t.Fatalf("Start calls = %d, want 1 existing setup call only", got)
	}
}

func TestExecutePreparedStartWave_ErrSessionExistsRecoveryUsesProcessAliveFallback(t *testing.T) {
	city := t.TempDir()
	sp := &existingProcessAliveSequenceProvider{
		Fake: runtime.NewFake(),
		alive: map[string][]bool{
			"test-agent": {false, true},
		},
	}
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{ProcessNames: []string{"claude"}}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-103",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("process liveness fallback should converge ErrSessionExists recovery, got: %v", r.err)
	}
	if r.outcome != "session_exists" {
		t.Fatalf("outcome = %q, want session_exists", r.outcome)
	}
	if got := fakeRuntimeCallCount(sp.Fake, "Start"); got != 2 {
		t.Fatalf("Start calls = %d, want setup plus recovery attempt", got)
	}
}

func TestExecutePreparedStartWave_AlreadyRunningRejectsPendingCreateIdentityMismatch(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	if err := sp.SetMeta("test-agent", "GC_INSTANCE_TOKEN", "tok-old"); err != nil {
		t.Fatalf("SetMeta token: %v", err)
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                         "gc-creating",
				SessionName:                "test-agent",
				SessionNameMetadata:        "test-agent",
				Template:                   "worker",
				InstanceToken:              "tok-new",
				PendingCreateClaim:         true,
				PendingCreateClaimMetadata: "true",
			},
			tp: TemplateParams{
				Command:      "claude",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{Command: "claude"},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		t.TempDir(),
		sp,
		nil,
		nil,
		10*time.Second, 1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err == nil {
		t.Fatal("expected pending-create identity mismatch to reject existing runtime")
	}
	if r.outcome != "session_exists" {
		t.Fatalf("outcome = %q, want session_exists", r.outcome)
	}
	if !r.rollbackPending {
		t.Fatal("rollbackPending = false, want true")
	}
}

func TestExecutePreparedStartWave_AlreadyRunningRejectsPendingCreateSessionIDMismatch(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	if err := sp.SetMeta("test-agent", "GC_SESSION_ID", "gc-different"); err != nil {
		t.Fatalf("SetMeta session ID: %v", err)
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                         "gc-creating",
				SessionName:                "test-agent",
				SessionNameMetadata:        "test-agent",
				Template:                   "worker",
				InstanceToken:              "tok-new",
				PendingCreateClaim:         true,
				PendingCreateClaimMetadata: "true",
			},
			tp: TemplateParams{
				Command:      "claude",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{Command: "claude"},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		t.TempDir(),
		sp,
		nil,
		nil,
		10*time.Second, 1,
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err == nil {
		t.Fatal("expected pending-create session ID mismatch to reject existing runtime")
	}
	if r.outcome != "session_exists" {
		t.Fatalf("outcome = %q, want session_exists", r.outcome)
	}
	if !r.rollbackPending {
		t.Fatal("rollbackPending = false, want true")
	}
}

type existingSessionInitializingAfterDeadlineProvider struct {
	*runtime.Fake
	startCalls int
}

func (p *existingSessionInitializingAfterDeadlineProvider) Start(ctx context.Context, _ string, _ runtime.Config) error {
	p.startCalls++
	<-ctx.Done()
	return runtime.ErrExistingSessionInitializing
}

// A start boundary that ended before Provider.Start must report an unanswered
// observation and never start a runtime: the caller can no longer judge it.
func TestStartPreparedStartCandidate_ExpiredBoundaryNeverReachesProviderStart(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name               string
		observation, start context.Context
	}{
		{name: "observation context ended", observation: canceled, start: context.Background()},
		{name: "start context ended", observation: context.Background(), start: canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := runtime.NewFake()
			item := preparedStart{
				candidate: startCandidate{
					info: sessionpkg.Info{ID: "gc-creating", SessionName: "test-agent", SessionNameMetadata: "test-agent", Template: "worker"},
					tp:   TemplateParams{Command: "worker", SessionName: "test-agent", TemplateName: "worker"},
				},
				cfg: runtime.Config{Command: "worker"},
			}
			witness, err := startPreparedStartCandidate(tc.observation, tc.start, item, t.TempDir(), nil, sp, nil, &startPhaseTimings{}, nil, nil)
			if !errors.Is(err, worker.ErrObservationUnanswered) || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("error = %v, want unanswered observation and unavailable runtime", err)
			}
			if witness != sessionpkg.StartRuntimeWitnessUnknown {
				t.Fatalf("witness = %v, want unknown", witness)
			}
			if got := sp.CountCalls("Start", "test-agent"); got != 0 {
				t.Fatalf("Provider.Start calls = %d, want 0", got)
			}
		})
	}
}

func TestRunPreparedStartCandidate_ForeignOtherEpochDefersAfterRestoringPreWakeIdentity(t *testing.T) {
	sp := &existingSessionInitializingAfterDeadlineProvider{Fake: runtime.NewFake()}
	for key, value := range map[string]string{
		"GC_SESSION_ID":     "gc-creating",
		"GC_INSTANCE_TOKEN": "tok-old",
		"GC_RUNTIME_EPOCH":  "1",
	} {
		if err := sp.SetMeta("test-agent", key, value); err != nil {
			t.Fatalf("SetMeta %s: %v", key, err)
		}
	}

	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                         "gc-creating",
				SessionName:                "test-agent",
				SessionNameMetadata:        "test-agent",
				Template:                   "worker",
				Generation:                 "2",
				ContinuationEpoch:          "2",
				InstanceToken:              "tok-new",
				PendingCreateClaim:         true,
				PendingCreateClaimMetadata: "true",
			},
			tp: TemplateParams{Command: "worker", SessionName: "test-agent", TemplateName: "worker"},
		},
		cfg: runtime.Config{Command: "worker"},
		preWakeUndo: preWakeUndo{
			before: map[string]string{
				"generation":         "1",
				"instance_token":     "tok-old",
				"continuation_epoch": "1",
			},
			written: sessionpkg.MetadataPatch{"instance_token": "tok-new"},
		},
	}

	got := runPreparedStartCandidate(context.Background(), item, t.TempDir(), sp, nil, nil, 20*time.Millisecond, immediateStartStabilityWaiter, nil, nil)
	if sp.startCalls != 1 {
		t.Fatalf("provider Start calls = %d, want 1", sp.startCalls)
	}
	if got.outcome != TraceOutcomeDeferred {
		t.Fatalf("outcome = %q, want deferred for the live other-epoch runtime", got.outcome)
	}
	if got.err != nil {
		t.Fatalf("deferred result error = %v, want nil", got.err)
	}
	if !got.restorePreWakeIdentity {
		t.Fatal("restorePreWakeIdentity = false, want the prior runtime token to be recognized")
	}
	if got.rollbackPending {
		t.Fatal("rollbackPending = true, want the other epoch's live runtime to keep the pending create")
	}
	if !errors.Is(got.unattributedErr, runtime.ErrExistingSessionInitializing) {
		t.Fatalf("unattributedErr = %v, want the initializing start error retained for the lifecycle trace", got.unattributedErr)
	}
}

func TestExecutePreparedStartWave_AlreadyRunningRejectsPendingCreateSameIDTokenMismatch(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "test-agent", runtime.Config{}); err != nil {
		t.Fatalf("Start existing session: %v", err)
	}
	for key, value := range map[string]string{
		"GC_SESSION_ID":     "gc-creating",
		"GC_INSTANCE_TOKEN": "tok-old",
		"GC_RUNTIME_EPOCH":  "2",
	} {
		if err := sp.SetMeta("test-agent", key, value); err != nil {
			t.Fatalf("SetMeta %s: %v", key, err)
		}
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                         "gc-creating",
				SessionName:                "test-agent",
				SessionNameMetadata:        "test-agent",
				Template:                   "worker",
				Generation:                 "2",
				InstanceToken:              "tok-new",
				PendingCreateClaim:         true,
				PendingCreateClaimMetadata: "true",
			},
			tp: TemplateParams{Command: "claude", SessionName: "test-agent", TemplateName: "worker"},
		},
		cfg: runtime.Config{Command: "claude"},
	}

	results := executePreparedStartWaveForCity(context.Background(), []preparedStart{item}, t.TempDir(), sp, nil, nil, 10*time.Second, 1)
	if len(results) != 1 {
		t.Fatalf("results = %d, want one", len(results))
	}
	got := results[0]
	if !errors.Is(got.err, runtime.ErrSessionExists) {
		t.Fatalf("result error = %v, want ErrSessionExists for the mismatched live incarnation", got.err)
	}
	if !got.rollbackPending {
		t.Fatal("rollbackPending = false, want the create rejected without adopting the same-ID runtime")
	}
	if got.outcome != TraceOutcomeSessionExists {
		t.Fatalf("outcome = %q, want session_exists", got.outcome)
	}
}

func TestExecutePreparedStartWave_RuntimeOnlyStaleKeyUsesProcessAliveFallback(t *testing.T) {
	city := t.TempDir()
	sp := &falseNegativeAfterStartProvider{
		Fake:            runtime.NewFake(),
		falseAfterStart: make(map[string]bool),
	}
	item := preparedStart{
		candidate: startCandidate{
			info: sessionpkg.Info{
				ID:                  "gc-runtime-only",
				SessionName:         "test-agent",
				SessionNameMetadata: "test-agent",
				SessionKey:          "still-valid-key",
				Template:            "worker",
			},
			tp: TemplateParams{
				Command:      "claude --resume still-valid-key",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude --resume still-valid-key",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		nil,
		10*time.Second,
		1,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
	)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if r.err != nil {
		t.Fatalf("process liveness fallback should recover IsRunning false negative, got: %v", r.err)
	}
}

func TestExecutePreparedStartWave_RateLimitStartupDeathQuarantinesWithoutWakeFailure(t *testing.T) {
	city := t.TempDir()
	sp := &zombieAfterStartProvider{Fake: runtime.NewFake()}
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-99",
		Title:  "test-agent",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":              "test-agent",
			"session_key":               "stale-key-abc",
			"template":                  "worker",
			"state":                     "active",
			"last_woke_at":              clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
			"wake_attempts":             "2",
			"started_config_hash":       "keep-hash",
			"test_continuation_command": "resume",
		},
	})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	sp.SetPeekOutput("test-agent", "You've hit your limit, Pro plan\n\n/rate-limit-options")
	item := preparedStart{
		candidate: startCandidate{
			info: sessiontest.SeedBead(t, session),
			tp: TemplateParams{
				Command:      "claude --resume stale-key-abc",
				SessionName:  "test-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude --resume stale-key-abc",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		&config.City{},
		10*time.Second,
		1,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
	)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].err == nil {
		t.Fatal("expected startup-death error")
	}

	if commitStartResult(results[0], sessionFrontDoor(store), clk, events.Discard, 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("startup rate-limit hold should not count as a committed wake")
	}
	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["wake_attempts"] != "2" {
		t.Fatalf("wake_attempts = %q, want 2", got.Metadata["wake_attempts"])
	}
	if got.Metadata["sleep_reason"] != "rate_limit" {
		t.Fatalf("sleep_reason = %q, want rate_limit", got.Metadata["sleep_reason"])
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep", got.Metadata["state"])
	}
	if got.Metadata["session_key"] != "stale-key-abc" {
		t.Fatalf("session_key = %q, want preserved", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "keep-hash" {
		t.Fatalf("started_config_hash = %q, want preserved", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared after rate-limit hold", got.Metadata["last_woke_at"])
	}
	qUntil, err := time.Parse(time.RFC3339, got.Metadata["quarantined_until"])
	if err != nil {
		t.Fatalf("quarantined_until parse: %v", err)
	}
	if want := clk.Now().Add(defaultRateLimitQuarantineDuration); !qUntil.Equal(want) {
		t.Fatalf("quarantined_until = %s, want %s", qUntil.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestExecutePreparedStartWave_RateLimitPendingCreateDeathClearsClaim(t *testing.T) {
	city := t.TempDir()
	sp := &zombieAfterStartProvider{Fake: runtime.NewFake()}
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 28, 12, 30, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		ID:     "gc-creating",
		Title:  "creating-agent",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: creatingMeta(map[string]string{
			"session_name":         "creating-agent",
			"session_key":          "resume-key",
			"template":             "worker",
			"last_woke_at":         clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
			"wake_attempts":        "2",
			"started_config_hash":  "keep-hash",
			"pending_create_claim": "true",
		}),
	})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	sp.SetPeekOutput("creating-agent", "You've hit your limit, Pro plan\n\n/rate-limit-options")
	item := preparedStart{
		candidate: startCandidate{
			info: sessiontest.SeedBead(t, session),
			tp: TemplateParams{
				Command:      "claude --resume resume-key",
				SessionName:  "creating-agent",
				TemplateName: "worker",
			},
		},
		cfg: runtime.Config{
			Command:      "claude --resume resume-key",
			ProcessNames: []string{"claude"},
		},
	}

	results := executePreparedStartWaveForCity(
		context.Background(),
		[]preparedStart{item},
		city,
		sp,
		nil,
		&config.City{},
		10*time.Second,
		1,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
	)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].err == nil {
		t.Fatal("expected startup-death error")
	}
	if !results[0].rateLimitScreen {
		t.Fatal("pending-create startup death should still classify provider rate-limit screen")
	}

	if commitStartResult(results[0], sessionFrontDoor(store), clk, events.Discard, 0, ioDiscard{}, ioDiscard{}) {
		t.Fatal("startup rate-limit hold should not count as a committed wake")
	}
	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "open" {
		t.Fatalf("status = %q, want open", got.Status)
	}
	if got.Metadata["close_reason"] != "" {
		t.Fatalf("close_reason = %q, want empty", got.Metadata["close_reason"])
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep", got.Metadata["state"])
	}
	if got.Metadata["sleep_reason"] != "rate_limit" {
		t.Fatalf("sleep_reason = %q, want rate_limit", got.Metadata["sleep_reason"])
	}
	if got.Metadata["wake_attempts"] != "2" {
		t.Fatalf("wake_attempts = %q, want 2", got.Metadata["wake_attempts"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared by rate-limit hold", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["session_key"] != "resume-key" {
		t.Fatalf("session_key = %q, want preserved", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "keep-hash" {
		t.Fatalf("started_config_hash = %q, want preserved", got.Metadata["started_config_hash"])
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared after rate-limit hold", got.Metadata["last_woke_at"])
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func TestPrepareStartCandidate_PreservesRuntimeConfigAndProviderEnv(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title: "mayor",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			"session_name": "s-gc-test",
			"provider":     "gemini",
			"alias":        "mayor",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	tp := TemplateParams{
		Command: "aimux run gemini -- --approval-mode yolo",
		Prompt:  "system prompt",
		Env: map[string]string{
			"BASE":    "1",
			"GC_HOME": "/tmp/gc-home",
		},
		Hints: agent.StartupHints{
			ReadyPromptPrefix:      "> ",
			ReadyDelayMs:           17,
			ProcessNames:           []string{"gemini", "node"},
			EmitsPermissionWarning: true,
			Nudge:                  "hello",
			PreStart:               []string{"echo pre"},
			SessionSetup:           []string{"echo setup"},
			SessionSetupScript:     "/tmp/setup.sh",
			SessionLive:            []string{"echo live"},
			PackOverlayDirs:        []string{"/tmp/pack"},
			OverlayDir:             "/tmp/overlay",
			CopyFiles:              []runtime.CopyEntry{{Src: "/tmp/src", RelDst: "dst"}},
		},
		WorkDir:          t.TempDir(),
		SessionName:      "s-gc-test",
		Alias:            "mayor",
		FPExtra:          map[string]string{"pool": "1"},
		ResolvedProvider: &config.ResolvedProvider{Name: "gemini", PromptMode: "none"},
		TemplateName:     "mayor",
		InstanceName:     "mayor",
	}

	prepared, err := prepareStartCandidate(
		startCandidate{
			info: sessiontest.SeedBead(t, bead),
			tp:   tp,
		},
		&config.City{},
		store,
		clock.Real{},
	)
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	stored, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	generation, err := strconv.Atoi(stored.Metadata["generation"])
	if err != nil {
		t.Fatalf("generation metadata = %q: %v", stored.Metadata["generation"], err)
	}
	continuationEpoch, err := strconv.Atoi(stored.Metadata["continuation_epoch"])
	if err != nil {
		t.Fatalf("continuation_epoch metadata = %q: %v", stored.Metadata["continuation_epoch"], err)
	}

	expectedInfo := sessiontest.SeedBead(t, stored)
	expectedInfo.SessionName = tp.SessionName
	expected := templateParamsToConfig(tp)
	expected.Env = mergeEnv(expected.Env, sessionpkg.RuntimeEnvWithSessionContext(
		expectedInfo,
		generation,
		continuationEpoch,
		stored.Metadata["instance_token"],
	))
	expected.Env = mergeEnv(expected.Env, map[string]string{"GC_PROVIDER": "gemini"})
	expected.Env = git.ApplySSHKeepaliveEnv(expected.Env)
	expected = runtime.SyncWorkDirEnv(expected)
	expected.FreshCommand = expected.Command

	if !reflect.DeepEqual(prepared.cfg, expected) {
		t.Fatalf("prepared cfg mismatch\n got: %#v\nwant: %#v", prepared.cfg, expected)
	}
	if got := prepared.cfg.Env["GC_HOME"]; got != "/tmp/gc-home" {
		t.Fatalf("GC_HOME = %q, want %q", got, "/tmp/gc-home")
	}
}

func TestPrepareStartCandidateUsesBuiltinAncestorForGCProviderEnv(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title: "mayor",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			"session_name":       "s-gc-test",
			"template":           "mayor",
			"session_origin":     "manual",
			"provider":           "claude-max",
			"provider_kind":      "claude-max",
			"builtin_ancestor":   "claude",
			"generation":         "1",
			"continuation_epoch": "1",
			"instance_token":     "tok",
		},
	})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}
	tp := TemplateParams{
		Command:     "claude",
		WorkDir:     t.TempDir(),
		SessionName: "s-gc-test",
		Alias:       "mayor",
		ResolvedProvider: &config.ResolvedProvider{
			Name:            "claude-max",
			BuiltinAncestor: "claude",
		},
		TemplateName: "mayor",
		InstanceName: "mayor",
	}

	prepared, err := prepareStartCandidate(
		startCandidate{
			info: sessiontest.SeedBead(t, bead),
			tp:   tp,
		},
		&config.City{},
		store,
		clock.Real{},
	)
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}
	if got := prepared.cfg.Env["GC_PROVIDER"]; got != "claude" {
		t.Fatalf("GC_PROVIDER = %q, want claude", got)
	}
}

func TestPrepareStartCandidate_EmptyPoolBeadAliasScrubsStampedTemplateIdentity(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title: "ants-ant-1",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			"session_name":        "ants-pool-gc123",
			"provider":            "claude",
			"state":               "creating",
			"template":            "ants",
			"session_origin":      "ephemeral",
			"pool_managed":        "true",
			"pool_slot":           "1",
			"pool_alias_conflict": "ants-ant-1",
		},
	})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	tp := TemplateParams{
		Command: "claude",
		// Shape matches a stale setTemplateEnvIdentity output from an earlier
		// build. The persisted bead alias is authoritative; an empty alias must
		// scrub this contested template identity before runtime launch.
		Env:                map[string]string{"GC_ALIAS": "ants-ant-1", "GC_AGENT": "ants-ant-1", "TEMPLATE_KEY": "keep"},
		WorkDir:            t.TempDir(),
		SessionName:        "ants-pool-gc123",
		InstanceName:       "ants-ant-1",
		PoolSlot:           1,
		EnvIdentityStamped: true,
		ResolvedProvider:   &config.ResolvedProvider{Name: "claude", PromptMode: "none"},
		TemplateName:       "ants",
	}

	prepared, err := prepareStartCandidate(
		startCandidate{info: sessiontest.SeedBead(t, bead), tp: tp},
		&config.City{},
		store,
		clock.Real{},
	)
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	if got, ok := prepared.cfg.Env["GC_ALIAS"]; !ok {
		t.Fatalf("GC_ALIAS should be present with empty value so tmux emits `env -u GC_ALIAS`; got absent")
	} else if got != "" {
		t.Fatalf("GC_ALIAS = %q, want empty because the pool alias is deferred", got)
	}
	if got := prepared.cfg.Env["GC_AGENT"]; got != bead.ID {
		t.Fatalf("GC_AGENT = %q, want the unaliased pool session bead id %q", got, bead.ID)
	}
	if got := prepared.cfg.Env["TEMPLATE_KEY"]; got != "keep" {
		t.Fatalf("TEMPLATE_KEY = %q, want %q (unrelated template env must survive merge)", got, "keep")
	}
}

func TestPrepareStartCandidate_EmptyAliasEverywhereKeepsEmptyForTmuxScrub(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title: "s-gc-test",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			"session_name": "s-gc-test",
			"provider":     "claude",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	tp := TemplateParams{
		Command: "claude",
		// Shape matches resolveTemplate output: GC_ALIAS is unconditionally
		// seeded with qualifiedName on every session, pool or not. The guard
		// must distinguish identity-stamped templates from the resolver's
		// default stamping so that the empty runtime value still wins here
		// and tmux emits `env -u GC_ALIAS`.
		Env:              map[string]string{"GC_ALIAS": "s-gc-test", "GC_AGENT": "s-gc-test", "BASE": "1"},
		WorkDir:          t.TempDir(),
		SessionName:      "s-gc-test",
		InstanceName:     "s-gc-test",
		ResolvedProvider: &config.ResolvedProvider{Name: "claude", PromptMode: "none"},
		TemplateName:     "s",
		// EnvIdentityStamped is false — setTemplateEnvIdentity was not called.
	}

	prepared, err := prepareStartCandidate(
		startCandidate{info: sessiontest.SeedBead(t, bead), tp: tp},
		&config.City{},
		store,
		clock.Real{},
	)
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	got, ok := prepared.cfg.Env["GC_ALIAS"]
	if !ok {
		t.Fatalf("GC_ALIAS should be present with empty value so tmux emits `env -u GC_ALIAS`; got absent")
	}
	if got != "" {
		t.Fatalf("GC_ALIAS = %q, want empty (tmux env -u scrub)", got)
	}
}

func TestPrepareStartCandidate_NonEmptyBeadAliasOverridesTemplate(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title: "mayor",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			"session_name": "s-mayor",
			"provider":     "claude",
			"alias":        "mayor",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	tp := TemplateParams{
		Command:          "claude",
		Env:              map[string]string{"GC_ALIAS": "stale-from-template"},
		WorkDir:          t.TempDir(),
		SessionName:      "s-mayor",
		InstanceName:     "mayor",
		ResolvedProvider: &config.ResolvedProvider{Name: "claude", PromptMode: "none"},
		TemplateName:     "mayor",
	}

	prepared, err := prepareStartCandidate(
		startCandidate{info: sessiontest.SeedBead(t, bead), tp: tp},
		&config.City{},
		store,
		clock.Real{},
	)
	if err != nil {
		t.Fatalf("prepareStartCandidate: %v", err)
	}

	if got := prepared.cfg.Env["GC_ALIAS"]; got != "mayor" {
		t.Fatalf("GC_ALIAS = %q, want %q (runtime alias must override stale template value)", got, "mayor")
	}
}

func TestConfirmPendingStart(t *testing.T) {
	// commitStartResultTraced must transition freshly-spawned pool
	// session beads from the pending states ("", creating, asleep,
	// drained) to active. Running states ("awake", "active") are left
	// alone to avoid wasteful metadata rewrites on every reconcile
	// cycle; terminal and transitional states ("draining", "archived",
	// "quarantined", "suspended") are likewise ignored so we don't
	// resurrect a session the reconciler deliberately wound down.
	cases := []struct {
		name  string
		state string
		want  bool
	}{
		{"<empty>", "", true},
		{"creating", "creating", true},
		{"asleep", "asleep", true},
		{"drained", "drained", true},
		{"creating_with_whitespace", "  creating  ", true},
		{"active", "active", false},
		{"awake", "awake", false},
		{"draining", "draining", false},
		{"archived", "archived", false},
		{"quarantined", "quarantined", false},
		{"suspended", "suspended", false},
		{"unknown-future-state", "unknown-future-state", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := confirmPendingStart(tc.state); got != tc.want {
				t.Errorf("confirmPendingStart(%q) = %v, want %v", tc.state, got, tc.want)
			}
		})
	}
}

func TestCommitStartResult_TransitionsCreatingToActive(t *testing.T) {
	// Verify that commitStartResult persists state=active and
	// state_reason=creation_complete when the session starts in
	// "creating" state. This is the critical integration seam for
	// the creating→active fix.
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker-session",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":            "worker",
			"session_name":        "worker-1",
			"state":               "creating",
			"template_overrides":  `{"effort":"high","permission_mode":"plan"}`,
			"opt_permission_mode": "plan",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	candidate := startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp:   TemplateParams{TemplateName: "worker", InstanceName: "worker-1"},
	}
	result := startResult{
		prepared: preparedStart{
			candidate: candidate,
			coreHash:  "core-abc",
			liveHash:  "live-xyz",
		},
		outcome:  "success",
		started:  time.Unix(100, 0),
		finished: time.Unix(101, 0),
	}
	rec := events.NewFake()
	ok := commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: time.Unix(102, 0)}, rec, 0, ioDiscard{}, ioDiscard{})
	if !ok {
		t.Fatal("commitStartResult returned false for successful start")
	}
	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["state"] != "active" {
		t.Errorf("state = %q, want %q", got.Metadata["state"], "active")
	}
	if got.Metadata["state_reason"] != "creation_complete" {
		t.Errorf("state_reason = %q, want %q", got.Metadata["state_reason"], "creation_complete")
	}
	if got.Metadata["started_config_hash"] != "core-abc" {
		t.Errorf("started_config_hash = %q, want %q", got.Metadata["started_config_hash"], "core-abc")
	}
	var overrides map[string]string
	if err := json.Unmarshal([]byte(got.Metadata["template_overrides"]), &overrides); err != nil {
		t.Fatalf("unmarshal template_overrides: %v", err)
	}
	if overrides["permission_mode"] != "plan" {
		t.Fatalf("permission_mode override = %q, want plan", overrides["permission_mode"])
	}
	if overrides["effort"] != "high" {
		t.Fatalf("effort override = %q, want high", overrides["effort"])
	}
	if got.Metadata["opt_permission_mode"] != "plan" {
		t.Fatalf("opt_permission_mode = %q, want plan", got.Metadata["opt_permission_mode"])
	}
}

func TestStartOpensAwakeInterval(t *testing.T) {
	const epoch = "2026-03-18T09:00:00Z"
	cases := []struct {
		name string
		info sessionpkg.Info
		want bool
	}{
		{name: "start out of creating", info: sessionpkg.Info{MetadataState: "creating"}, want: true},
		{name: "wake from asleep with a prior epoch", info: sessionpkg.Info{MetadataState: "asleep", AwakeStartedAt: epoch}, want: true},
		{name: "awake with no epoch", info: sessionpkg.Info{MetadataState: "awake"}, want: true},
		{name: "active with no epoch", info: sessionpkg.Info{MetadataState: "active"}, want: true},
		{name: "awake with an accounted epoch", info: sessionpkg.Info{MetadataState: "awake", AwakeStartedAt: epoch, UsageComputeEmittedAt: epoch}, want: true},
		{name: "awake with an open epoch", info: sessionpkg.Info{MetadataState: "awake", AwakeStartedAt: epoch}, want: false},
		{name: "active with an open epoch", info: sessionpkg.Info{MetadataState: "active", AwakeStartedAt: epoch, UsageComputeEmittedAt: "2026-03-18T08:00:00Z"}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := startOpensAwakeInterval(tc.info); got != tc.want {
				t.Fatalf("startOpensAwakeInterval(%+v) = %v, want %v", tc.info, got, tc.want)
			}
		})
	}
}

// Heal projects awake as soon as a runtime is observed, so an async start can
// commit onto a bead that already reads awake. A pool bead in that state has no
// epoch yet, and without one the live usage lane never sweeps it. The commit
// must stamp one, restamp a previous interval the compute lane already
// accounted, and leave an open interval's epoch alone.
func TestCommitStartResult_StampsAwakeEpochWhenHealedAwakeMidStart(t *testing.T) {
	prior := time.Date(2026, 3, 18, 9, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	commitAt := time.Date(2026, 3, 18, 12, 0, 1, 0, time.UTC)
	fresh := commitAt.Format(time.RFC3339Nano)
	cases := []struct {
		name      string
		epoch     string
		emittedAt string
		want      string
	}{
		{name: "pool bead with no epoch", want: fresh},
		{name: "previous interval already accounted", epoch: prior, emittedAt: prior, want: fresh},
		{name: "open interval", epoch: prior, want: prior},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			meta := map[string]string{
				"template":             "worker",
				"session_name":         "worker-1",
				"state":                "awake",
				"pending_create_claim": "true",
				poolManagedMetadataKey: "true",
			}
			if tc.epoch != "" {
				meta["awake_started_at"] = tc.epoch
			}
			if tc.emittedAt != "" {
				meta[usageComputeEmittedAtKey] = tc.emittedAt
			}
			session, err := store.Create(beads.Bead{
				Title:    "worker-session",
				Type:     sessionBeadType,
				Labels:   []string{sessionBeadLabel},
				Metadata: meta,
			})
			if err != nil {
				t.Fatal(err)
			}
			result := startResult{
				prepared: preparedStart{
					candidate: startCandidate{
						info: sessiontest.SeedBead(t, session),
						tp:   TemplateParams{TemplateName: "worker", InstanceName: "worker-1"},
					},
					coreHash: "core-abc",
					liveHash: "live-xyz",
				},
				outcome:  "success",
				started:  commitAt.Add(-10 * time.Second),
				finished: commitAt,
			}
			if !commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: commitAt}, events.NewFake(), 0, ioDiscard{}, ioDiscard{}) {
				t.Fatal("commitStartResult returned false for successful start")
			}
			got, err := store.Get(session.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata["awake_started_at"] != tc.want {
				t.Fatalf("awake_started_at = %q, want %q", got.Metadata["awake_started_at"], tc.want)
			}
			if got.Metadata["pending_create_claim"] != "" {
				t.Fatalf("pending_create_claim = %q, want cleared by the commit", got.Metadata["pending_create_claim"])
			}
		})
	}
}

func TestCommitStartResult_PersistsMCPIdentityForACPStart(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker-session",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "worker",
			"agent_name":   "myrig/worker-adhoc-123",
			"session_name": "worker-1",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	candidate := startCandidate{
		info: sessiontest.SeedBead(t, session),
		tp: TemplateParams{
			TemplateName: "worker",
			InstanceName: "worker-1",
			IsACP:        true,
		},
	}
	result := startResult{
		prepared: preparedStart{
			candidate: candidate,
			cfg: runtime.Config{
				MCPServers: []runtime.MCPServerConfig{{
					Name:      "filesystem",
					Transport: runtime.MCPTransportStdio,
					Command:   "/bin/mcp",
				}},
			},
			coreHash: "core-abc",
			liveHash: "live-xyz",
		},
		outcome:  "success",
		started:  time.Unix(100, 0),
		finished: time.Unix(101, 0),
	}
	rec := events.NewFake()
	ok := commitStartResult(result, sessionFrontDoor(store), &clock.Fake{Time: time.Unix(102, 0)}, rec, 0, ioDiscard{}, ioDiscard{})
	if !ok {
		t.Fatal("commitStartResult returned false for successful start")
	}
	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata[sessionpkg.MCPIdentityMetadataKey] != "myrig/worker-adhoc-123" {
		t.Fatalf("mcp_identity = %q, want %q", got.Metadata[sessionpkg.MCPIdentityMetadataKey], "myrig/worker-adhoc-123")
	}
	if got.Metadata[sessionpkg.MCPServersSnapshotMetadataKey] == "" {
		t.Fatal("mcp_servers_snapshot = empty, want persisted snapshot")
	}
}

func TestStopTargetThroughWorkerBoundary_CityStopLeavesSessionAsleep(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	session, err := store.Create(beads.Bead{
		Title:  "control-dispatcher",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name": "control-dispatcher",
			"template":     "control-dispatcher",
			"state":        "active",
			"sleep_reason": string(sessionpkg.SleepReasonCityStop),
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sp.Start(context.Background(), "control-dispatcher", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	err = stopTargetThroughWorkerBoundary(stopTarget{
		sessionID: session.ID,
		name:      "control-dispatcher",
		resolved:  true,
	}, store, sp, &config.City{})
	if err != nil {
		t.Fatalf("stopTargetThroughWorkerBoundary: %v", err)
	}

	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Metadata["state"] != string(sessionpkg.StateAsleep) {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], sessionpkg.StateAsleep)
	}
	if got.Metadata["sleep_reason"] != string(sessionpkg.SleepReasonCityStop) {
		t.Fatalf("sleep_reason = %q, want %q", got.Metadata["sleep_reason"], string(sessionpkg.SleepReasonCityStop))
	}
	if got.Metadata["suspended_at"] != "" {
		t.Fatalf("suspended_at = %q, want empty", got.Metadata["suspended_at"])
	}
}

func TestClearStaleResumeKeyMetadata(t *testing.T) {
	store := beads.NewMemStore()
	seed := beads.Bead{
		Metadata: map[string]string{
			"session_key":         "11111111-2222-3333-4444-555555555555",
			"started_config_hash": "v1:deadbeef",
			"resume_flag":         "--resume",
		},
	}
	created, err := store.Create(seed)
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}
	bead := &beads.Bead{
		ID:       created.ID,
		Metadata: map[string]string{},
	}
	for k, v := range seed.Metadata {
		bead.Metadata[k] = v
	}
	// Seed the same metadata into the store so the read-back assertion isn't
	// purely about the in-memory bead.
	if err := store.SetMetadataBatch(bead.ID, bead.Metadata); err != nil {
		t.Fatalf("seed metadata: %v", err)
	}

	clearStaleResumeKeyMetadata(bead.ID, sessionFrontDoor(store))

	// The helper no longer mirrors its clear onto the in-memory bead; it
	// persists through the store front door. Assert the durable result.
	persisted, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got := persisted.Metadata["session_key"]; got != "" {
		t.Fatalf("persisted session_key = %q, want empty", got)
	}
	if got := persisted.Metadata["started_config_hash"]; got != "" {
		t.Fatalf("persisted started_config_hash = %q, want empty", got)
	}
	if got := persisted.Metadata["continuation_reset_pending"]; got != "true" {
		t.Fatalf("persisted continuation_reset_pending = %q, want true", got)
	}
	// resume_flag should be untouched — it's a provider property, not stale state.
	if got := persisted.Metadata["resume_flag"]; got != "--resume" {
		t.Fatalf("persisted resume_flag = %q, want preserved", got)
	}
}

func TestClearStaleResumeKeyMetadataNilSafety(t *testing.T) {
	// Should not panic on an empty handle or a nil store.
	clearStaleResumeKeyMetadata("", nil)

	// With a nil store the helper still returns the clear patch it would have
	// persisted, so callers can fold it onto their own snapshot.
	patch := clearStaleResumeKeyMetadata("ch-nilmeta", nil)
	if got := patch["continuation_reset_pending"]; got != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got)
	}
}

func TestSessionTranscriptProvider(t *testing.T) {
	cases := []struct {
		name     string
		rp       *config.ResolvedProvider
		metadata map[string]string
		want     string
	}{
		{
			name: "builtin ancestor wins",
			rp:   &config.ResolvedProvider{BuiltinAncestor: "claude", Command: "claude-wrapper"},
			want: "claude",
		},
		{
			name: "command base name fallback",
			rp:   &config.ResolvedProvider{Command: "/usr/local/bin/claude --dangerously-skip-permissions"},
			want: "claude",
		},
		{
			name:     "metadata provider_kind fallback",
			rp:       &config.ResolvedProvider{},
			metadata: map[string]string{"provider_kind": "kimi"},
			want:     "kimi",
		},
		{
			name:     "metadata provider fallback",
			rp:       nil,
			metadata: map[string]string{"provider": "codex"},
			want:     "codex",
		},
		{
			name: "empty when nothing resolves",
			rp:   nil,
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sessionTranscriptProvider(tc.rp, sessionpkg.Info{ProviderKind: tc.metadata["provider_kind"], Provider: tc.metadata["provider"]})
			if got != tc.want {
				t.Fatalf("sessionTranscriptProvider() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStaleResumeKeyProbe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	// os.UserHomeDir consults USERPROFILE first on some platforms; clear it so
	// the test is reproducible.
	t.Setenv("USERPROFILE", "")

	workDir := "/tmp/projects/example_one"
	key := "11111111-2222-3333-4444-555555555555"

	// Missing transcript: claude is probeable and reports absent, so the guard
	// would treat the resume key as stale.
	if present, probeable := staleResumeKeyProbe(sessionTranscriptSearchPaths(nil), "claude", workDir, key); !probeable || present {
		t.Fatalf("missing claude transcript: probeable=%v present=%v, want probeable && !present", probeable, present)
	}

	// Create the keyed transcript where claude would store it (canonical slug:
	// '/' and '.' map to '-', '_' is preserved).
	slug := sessionlog.ProjectSlug(workDir)
	projDir := filepath.Join(home, ".claude", "projects", slug)
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projDir, key+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if present, probeable := staleResumeKeyProbe(sessionTranscriptSearchPaths(nil), "claude", workDir, key); !probeable || !present {
		t.Fatalf("present claude transcript: probeable=%v present=%v, want probeable && present", probeable, present)
	}

	// Codex resolves transcripts by cwd/date, not a keyed file, so it is never
	// probeable and the guard leaves its metadata untouched.
	if _, probeable := staleResumeKeyProbe(sessionTranscriptSearchPaths(nil), "codex", workDir, key); probeable {
		t.Fatal("codex probeable = true, want false")
	}
	// Empty inputs are not probeable.
	if _, probeable := staleResumeKeyProbe(sessionTranscriptSearchPaths(nil), "claude", "", key); probeable {
		t.Fatal("empty workDir probeable = true, want false")
	}
	if _, probeable := staleResumeKeyProbe(sessionTranscriptSearchPaths(nil), "claude", workDir, ""); probeable {
		t.Fatal("empty key probeable = true, want false")
	}
	// Configured observe paths add to the default root, never replace it, and
	// no roots at all mean the defaults, not nothing (the #7699 review).
	observed := &config.City{}
	observed.Daemon.ObservePaths = []string{t.TempDir()}
	for name, roots := range map[string][]string{"with observe_paths": sessionTranscriptSearchPaths(observed), "no roots": nil} {
		if present, probeable := staleResumeKeyProbe(roots, "claude", workDir, key); !probeable || !present {
			t.Fatalf("%s: a transcript under the default root: probeable=%v present=%v, want both", name, probeable, present)
		}
	}
}

// Kills observe_paths reaching a probe that is not claude-family, which pi
// walks recursively, and an empty root list that searches nothing (the #7699
// review, ruling 4).
func TestKeyedProbeRoots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", "")
	defaults, roots := sessionTranscriptSearchPaths(nil), []string{"/observed"}
	for _, c := range []struct {
		provider string
		roots    []string
		want     []string
	}{
		{"claude", roots, roots},
		{"claude-max", roots, roots},
		{"claude", nil, defaults},
		{"pi", roots, defaults},
		{"kimi", roots, defaults},
	} {
		if got := keyedProbeRoots(c.roots, c.provider); !reflect.DeepEqual(got, c.want) {
			t.Errorf("keyedProbeRoots(%v, %q) = %v, want %v", c.roots, c.provider, got, c.want)
		}
	}
}

// observedTranscript puts the claude transcript of key k-1 for workDir under
// a fresh root that is not a default one, with an empty HOME, and returns the
// root: only a probe that searches the configured [daemon] observe_paths
// finds it.
func observedTranscript(t *testing.T, workDir string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", "")
	root := filepath.Join(t.TempDir(), "projects")
	dir := filepath.Join(root, sessionlog.ProjectSlug(workDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "k-1.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// claudeResumeProvider is a claude provider that resumes by --resume.
func claudeResumeProvider() *config.ResolvedProvider {
	return &config.ResolvedProvider{Name: "claude", Command: "claude", SessionIDFlag: "--session-id", ResumeFlag: "--resume", ResumeStyle: "flag"}
}

// Kills a legacy stale-resume guard blind to [daemon] observe_paths
// (mc-zmg7h): a claude conversation kept only under a configured root
// resumes with its key and hash untouched, and the start hands those roots to
// its failure's probe; without the root the guard resets the conversation.
func TestBuildPreparedStartReadsObservePaths(t *testing.T) {
	workDir := t.TempDir()
	root := observedTranscript(t, workDir)
	for _, observed := range []bool{true, false} {
		store := beads.NewMemStore()
		row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
			"session_name": "worker", "template": "worker", "state": "asleep", "provider": "claude", "work_dir": workDir,
			"session_key": "k-1", "started_config_hash": "h-1",
		}})
		if err != nil {
			t.Fatal(err)
		}
		cfg := &config.City{}
		if observed {
			cfg.Daemon.ObservePaths = []string{root}
		}
		candidate := startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{
			TemplateName: "worker", SessionName: "worker", Command: "claude", WorkDir: workDir, ResolvedProvider: claudeResumeProvider(),
		}}
		prepared, info, err := buildPreparedStart(candidate, cfg, store)
		if err != nil {
			t.Fatalf("observed %v: buildPreparedStart: %v", observed, err)
		}
		got, _ := store.Get(row.ID)
		kept := info.SessionKey == "k-1" && got.Metadata["session_key"] == "k-1" && got.Metadata["started_config_hash"] == "h-1" && got.Metadata["continuation_reset_pending"] == ""
		resumed := strings.Contains(prepared.cfg.Command, "--resume k-1")
		if kept != observed || resumed != observed {
			t.Fatalf("observed %v: kept %v resumed %v (metadata %v, command %q)", observed, kept, resumed, got.Metadata, prepared.cfg.Command)
		}
		if found, _ := staleResumeKeyProbe(prepared.transcriptRoots, "claude", workDir, "k-1"); found != observed {
			t.Fatalf("observed %v: the start's transcript roots %v find the transcript: %v", observed, prepared.transcriptRoots, found)
		}
	}
	// A warm arm's fork parent k-0, its transcript under the configured root
	// only, forks when the root is observed and fails loud when it is not.
	if err := os.WriteFile(filepath.Join(root, sessionlog.ProjectSlug(workDir), "k-0.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, observed := range []bool{true, false} {
		store := beads.NewMemStore()
		row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
			"session_name": "worker", "template": "worker", "state": "asleep", "provider": "claude", "work_dir": workDir,
			beadmeta.BrainParentSIDMetadataKey: "k-0",
		}})
		if err != nil {
			t.Fatal(err)
		}
		cfg := &config.City{}
		if observed {
			cfg.Daemon.ObservePaths = []string{root}
		}
		candidate := startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{
			TemplateName: "worker", SessionName: "worker", Command: "claude", WorkDir: workDir, ResolvedProvider: forkClaude(),
		}}
		prepared, _, err := buildPreparedStart(candidate, cfg, store)
		if forked := err == nil && strings.Contains(prepared.cfg.Command, "--resume k-0 --fork-session"); forked != observed || (err != nil) == observed {
			t.Fatalf("fork parent, observed %v: err %v, prepared %+v; want it forked=%v", observed, err, prepared, observed)
		}
	}
}

// Kills a stale-resume clear of an allocated key (mc-keie0), and a gate on
// the probe instead of the clear: with its transcript absent, a key no start
// committed (no started_config_hash) is kept, with no continuation reset, and
// launched with --session-id; with its transcript present it resumes; a
// committed key, or any key of a provider with no session_id_flag, is cleared
// and the start runs fresh.
func TestBuildPreparedStartKeepsAnAllocatedKey(t *testing.T) {
	resumeOnly := claudeResumeProvider()
	resumeOnly.SessionIDFlag = ""
	for _, c := range []struct {
		name      string
		committed bool
		present   bool
		rp        *config.ResolvedProvider
		kept      bool
		want      string // a command substring
	}{
		{"an allocated key, transcript absent", false, false, claudeResumeProvider(), true, "--session-id k-1"},
		{"an allocated key, transcript present", false, true, claudeResumeProvider(), true, "--resume k-1"},
		{"a committed key, transcript absent", true, false, claudeResumeProvider(), false, "--session-id "},
		{"a resume-only provider's allocated key, transcript absent", false, false, resumeOnly, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			prev := staleResumeKeyProbe
			staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return c.present, true }
			t.Cleanup(func() { staleResumeKeyProbe = prev })
			workDir := t.TempDir()
			store := beads.NewMemStore()
			meta := map[string]string{"session_name": "worker", "template": "worker", "state": "asleep", "provider": "claude", "work_dir": workDir, "session_key": "k-1"}
			if c.committed {
				meta["started_config_hash"] = "h-1"
			}
			row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: meta})
			if err != nil {
				t.Fatal(err)
			}
			candidate := startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{
				TemplateName: "worker", SessionName: "worker", Command: "claude", WorkDir: workDir, ResolvedProvider: c.rp,
			}}
			prepared, info, err := buildPreparedStart(candidate, &config.City{}, store)
			if err != nil {
				t.Fatalf("buildPreparedStart: %v", err)
			}
			got, _ := store.Get(row.ID)
			kept := info.SessionKey == "k-1" && got.Metadata["session_key"] == "k-1" && got.Metadata["continuation_reset_pending"] == ""
			if kept != c.kept || !strings.Contains(prepared.cfg.Command, c.want) || (!c.kept && strings.Contains(prepared.cfg.Command, "k-1")) {
				t.Fatalf("key %q (stored %q, reset pending %q), command %q; want kept=%v and a command with %q", info.SessionKey, got.Metadata["session_key"], got.Metadata["continuation_reset_pending"], prepared.cfg.Command, c.kept, c.want)
			}
		})
	}
}

// Kills a probe that reads every observed root for a launch whose Claude
// config dir the operator names (mc-bm1af, ruling A): with CLAUDE_CONFIG_DIR
// in the operator env, only that dir's projects is searched, so after an
// agent moves to a new config dir its old conversation, still under an
// observed root, reads gone and the start runs fresh instead of a resume the
// provider will refuse; the old dir named, or none, it resumes. An ambient
// CLAUDE_CONFIG_DIR (passthrough, not the operator's) is searched beside the
// observed roots, never instead of them (#6677).
func TestBuildPreparedStartProbesTheLaunchConfigDir(t *testing.T) {
	workDir := t.TempDir()
	root := observedTranscript(t, workDir) // k-1's transcript, under an observed root
	moved := t.TempDir()
	for _, c := range []struct {
		name       string
		operator   map[string]string
		ambient    map[string]string
		unobserved bool // no [daemon] observe_paths covers root
		resumed    bool
	}{
		{"no config dir named: the observed roots", nil, nil, false, true},
		{"the old config dir named", map[string]string{"CLAUDE_CONFIG_DIR": filepath.Dir(root)}, nil, false, true},
		{"moved to a new config dir", map[string]string{"CLAUDE_CONFIG_DIR": moved}, nil, false, false},
		{"an ambient config dir only", nil, map[string]string{"CLAUDE_CONFIG_DIR": moved}, false, true},
		{"a passed-through config dir holding the transcript", nil, map[string]string{"CLAUDE_CONFIG_DIR": filepath.Dir(root)}, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := beads.NewMemStore()
			row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
				"session_name": "worker", "template": "worker", "state": "asleep", "provider": "claude", "work_dir": workDir,
				"session_key": "k-1", "started_config_hash": "h-1",
			}})
			if err != nil {
				t.Fatal(err)
			}
			cfg := &config.City{}
			if !c.unobserved {
				cfg.Daemon.ObservePaths = []string{root}
			}
			env := maps.Clone(c.ambient)
			if env == nil {
				env = map[string]string{}
			}
			maps.Copy(env, c.operator)
			candidate := startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{
				TemplateName: "worker", SessionName: "worker", Command: "claude", WorkDir: workDir, ResolvedProvider: claudeResumeProvider(),
				Env: env, OperatorEnv: c.operator,
			}}
			prepared, _, err := buildPreparedStart(candidate, cfg, store)
			if err != nil {
				t.Fatalf("buildPreparedStart: %v", err)
			}
			got, _ := store.Get(row.ID)
			if resumed := got.Metadata["session_key"] == "k-1" && strings.Contains(prepared.cfg.Command, "--resume k-1"); resumed != c.resumed {
				t.Fatalf("stored key %q, command %q; want resumed=%v", got.Metadata["session_key"], prepared.cfg.Command, c.resumed)
			}
			if c.resumed && (got.Metadata["started_config_hash"] != "h-1" || got.Metadata["continuation_reset_pending"] != "") {
				t.Fatalf("metadata %v; want no stale-key clear (started_config_hash h-1, no continuation reset)", got.Metadata)
			}
		})
	}
}

// Kills launchTranscriptRoots pinning a value the probe cannot resolve as the
// provider does: only an absolute CLAUDE_CONFIG_DIR pins it; a relative or ~
// one, or none, falls back to the city roots. An absolute one the launch is
// only handed (tp.Env) adds its projects after the city roots, never instead
// of them (#6677); gc's own environment is not read.
func TestLaunchTranscriptRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", "")
	observed := &config.City{}
	observed.Daemon.ObservePaths = []string{"/observed"}
	for _, c := range []struct {
		dir  string
		want []string
	}{
		{"", sessionTranscriptSearchPaths(observed)},
		{"  ", sessionTranscriptSearchPaths(observed)},
		{"/cfg/claude-b", []string{"/cfg/claude-b/projects"}},
		{"~/.claude-b", sessionTranscriptSearchPaths(observed)}, // the provider resolves it, not the probe
		{"cfg/claude-b", sessionTranscriptSearchPaths(observed)},
	} {
		if got := launchTranscriptRoots(observed, TemplateParams{OperatorEnv: map[string]string{"CLAUDE_CONFIG_DIR": c.dir}}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("CLAUDE_CONFIG_DIR %q: roots %v, want %v", c.dir, got, c.want)
		}
	}

	t.Setenv("CLAUDE_CONFIG_DIR", "/ambient/a") // gc's own env: never read
	dir := func(d string) map[string]string { return map[string]string{"CLAUDE_CONFIG_DIR": d} }
	city := sessionTranscriptSearchPaths(observed)
	for _, c := range []struct {
		name     string
		cfg      *config.City
		env      map[string]string
		operator map[string]string
		want     []string
	}{
		{"an absolute passed-through dir", observed, dir("/cfg/claude-a"), nil, append(sessionTranscriptSearchPaths(observed), "/cfg/claude-a/projects")},
		{"the default root's own dir", observed, dir(filepath.Join(home, ".claude")), nil, city},
		{"no city", nil, dir("/cfg/claude-a"), nil, append(sessionTranscriptSearchPaths(nil), "/cfg/claude-a/projects")},
		{"no passed-through dir", observed, map[string]string{}, nil, city},
		{"the operator's absolute dir over a passed-through one", observed, dir("/cfg/claude-a"), dir("/cfg/claude-b"), []string{"/cfg/claude-b/projects"}},
		{"a blank passed-through dir", observed, dir(""), nil, city},
		{"a spaces-only passed-through dir", observed, dir("  "), nil, city},
		{"a ~ passed-through dir", observed, dir("~/.claude-a"), nil, city}, // the provider resolves it, not the probe
		{"a relative passed-through dir", observed, dir("cfg/claude-a"), nil, city},
		{"the operator's ~ dir written over an ambient one", observed, dir("~/.claude-b"), dir("~/.claude-b"), city},
	} {
		if got := launchTranscriptRoots(c.cfg, TemplateParams{Env: c.env, OperatorEnv: c.operator}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: roots %v, want %v", c.name, got, c.want)
		}
	}
	if want := []string{"/observed"}; !reflect.DeepEqual(observed.Daemon.ObservePaths, want) {
		t.Errorf("observe_paths after resolving = %v, want %v untouched", observed.Daemon.ObservePaths, want)
	}
}

// conversationResets counts evs' session.conversation_reset events for id,
// each checked for the agent as Subject and template and the stale-key reason
// in its payload.
func conversationResets(t *testing.T, evs []events.Event, id string, tp TemplateParams) int {
	t.Helper()
	n := 0
	for _, e := range evs {
		if e.Type != events.SessionConversationReset {
			continue
		}
		var p api.SessionLifecyclePayload
		if err := json.Unmarshal(e.Payload, &p); err != nil || e.SessionID != id || e.Subject != tp.DisplayName() || p.SessionID != id || p.Template != tp.TemplateName || p.Reason != "stale-key" {
			t.Fatalf("event %+v (payload %+v, err %v), want session %s, subject %q, template %q, reason stale-key", e, p, err, id, tp.DisplayName(), tp.TemplateName)
		}
		n++
	}
	return n
}

// Kills a legacy stale-resume clear that starts a committed manual
// conversation fresh silently (mc-v9xzh): it records one
// session.conversation_reset{reason:stale-key}; a committed pool row's
// clear and an allocated manual key's start record none.
func TestLegacyStaleKeyClearRecordsConversationReset(t *testing.T) {
	prev := staleResumeKeyProbe
	staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return false, true }
	t.Cleanup(func() { staleResumeKeyProbe = prev })
	for _, c := range []struct {
		name string
		meta map[string]string
		want int
	}{
		{"a committed manual conversation", map[string]string{"session_origin": "manual", "session_key": "k-1", "started_config_hash": "h-1"}, 1},
		{"the legacy manual marker", map[string]string{"manual_session": "true", "session_key": "k-1", "started_config_hash": "h-1"}, 1},
		{"a committed row that is not manual", map[string]string{"session_key": "k-1", "started_config_hash": "h-1"}, 0},
		{"an allocated manual key", map[string]string{"session_origin": "manual", "session_key": "k-1"}, 0},
	} {
		env := newReconcilerTestEnv(t)
		session := env.createSessionBead("mayor", "mayor")
		c.meta["work_dir"] = t.TempDir()
		env.setSessionMetadata(&session, c.meta)
		tp := driftResumeSessionIDCapableTemplateParams()
		tp.WorkDir = c.meta["work_dir"]
		rec := events.NewFake()
		executePlannedStartsTraced(context.Background(), []startCandidate{{info: env.sessionInfo(session.ID), tp: tp}},
			&config.City{Agents: []config.Agent{{Name: "mayor"}}}, map[string]TemplateParams{"mayor": tp}, env.sp, env.store, "test-city", env.city,
			&clock.Fake{Time: time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)}, rec, 10*time.Second, &env.stdout, &env.stderr, nil,
			withStartStabilityWaiter(immediateStartStabilityWaiter), withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter))
		if got := conversationResets(t, rec.Events, session.ID, tp); got != c.want {
			t.Errorf("%s: %d session.conversation_reset events, want %d (stderr %s)", c.name, got, c.want, env.stderr.String())
		}
	}
}

// Kills a launch-drift relaunch that starts a committed manual conversation
// fresh silently (mc-v9xzh): once the warm relaunch succeeds it records one
// session.conversation_reset{reason:stale-key}; a row that is not manual
// records none.
func TestLaunchDriftRelaunchRecordsConversationReset(t *testing.T) {
	prev := staleResumeKeyProbe
	staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return false, true }
	t.Cleanup(func() { staleResumeKeyProbe = prev })
	for _, manual := range []bool{true, false} {
		env := newReconcilerTestEnv(t)
		env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
		rec := events.NewFake()
		tp := TemplateParams{Command: "claude", SessionName: "worker", TemplateName: "worker"}
		if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "claude"}); err != nil {
			t.Fatal(err)
		}
		b := env.createSessionBead("worker", "worker")
		env.markSessionActive(&b)
		meta := map[string]string{"provider": "claude", "work_dir": t.TempDir(), "session_key": "k-1"}
		if manual {
			meta["session_origin"] = "manual"
		}
		env.setSessionMetadata(&b, meta)
		agentCfg := sessionCoreConfigForHashInfo(tp, env.sessionInfo(b.ID))
		oldCfg := agentCfg
		oldCfg.Command = "stale-" + agentCfg.Command
		env.setSessionMetadata(&b, map[string]string{
			"started_config_hash":    runtime.CoreFingerprint(agentCfg),
			"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
			"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
		})
		ok, _ := relaunchAgentForLaunchDrift(context.Background(), env.sp, sessionFrontDoor(env.store), env.sessionInfo(b.ID), "worker",
			tp, t.TempDir(), env.cfg, env.store, dispatchOptionSources{}, runtime.CoreFingerprint(agentCfg), runtime.CoreFingerprint(agentCfg),
			runtime.ProvisionFingerprint(oldCfg), runtime.LaunchFingerprint(oldCfg), []string{"Command"}, rec, nil, &env.stdout, &env.stderr)
		if !ok || env.sp.CountCalls("Relaunch", "worker") != 1 {
			t.Fatalf("manual %v: relaunch = %v, relaunches %d; stderr %q", manual, ok, env.sp.CountCalls("Relaunch", "worker"), env.stderr.String())
		}
		want := 0
		if manual {
			want = 1
		}
		if got := conversationResets(t, rec.Events, b.ID, tp); got != want {
			t.Errorf("manual %v: %d session.conversation_reset events, want %d", manual, got, want)
		}
	}
}

// Kills a prepare that misreports whether its launch resumes: a committed
// key whose transcript is present resumes; an allocated key, a committed one
// whose transcript is gone (cleared, a fresh start), and wake_mode=fresh do
// not.
func TestBuildPreparedStartRecordsAResume(t *testing.T) {
	for _, c := range []struct {
		name             string
		meta             map[string]string
		present, resumed bool
	}{
		{"a committed key, transcript present", map[string]string{"started_config_hash": "h-1"}, true, true},
		{"a committed key, transcript gone", map[string]string{"started_config_hash": "h-1"}, false, false},
		{"an allocated key", nil, false, false},
		{"wake_mode fresh", map[string]string{"started_config_hash": "h-1", "wake_mode": "fresh"}, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			prev := staleResumeKeyProbe
			staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return c.present, true }
			t.Cleanup(func() { staleResumeKeyProbe = prev })
			workDir := t.TempDir()
			meta := map[string]string{"session_name": "worker", "template": "worker", "state": "asleep", "provider": "claude", "work_dir": workDir, "session_key": "k-1"}
			maps.Copy(meta, c.meta)
			store := beads.NewMemStore()
			row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: meta})
			if err != nil {
				t.Fatal(err)
			}
			prepared, _, err := buildPreparedStart(startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{
				TemplateName: "worker", SessionName: "worker", Command: "claude", WorkDir: workDir, ResolvedProvider: claudeResumeProvider(),
			}}, &config.City{}, store)
			if err != nil {
				t.Fatal(err)
			}
			if prepared.resumed != c.resumed {
				t.Fatalf("resumed %v (command %q), want %v", prepared.resumed, prepared.cfg.Command, c.resumed)
			}
		})
	}
}

// Kills legacy's failed start bypassing the resume backstop (mc-bm1af):
// commitStartFailure classifies its error, so a resume launch the provider
// refused resets the conversation on its first failure and records the reset.
func TestCommitStartFailureFeedsTheResumeBackstop(t *testing.T) {
	prev := staleResumeKeyProbe
	staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return true, true }
	t.Cleanup(func() { staleResumeKeyProbe = prev })
	for _, resumed := range []bool{true, false} {
		store := beads.NewMemStore()
		row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
			"session_name": "worker", "template": "worker", "state": "asleep", "session_origin": "manual", "provider": "claude", "work_dir": "/work",
			"session_key": "k-1", "started_config_hash": "h-1",
		}})
		if err != nil {
			t.Fatal(err)
		}
		rec := events.NewFake()
		commitStartFailure(startResult{
			prepared: preparedStart{candidate: startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{SessionName: "worker", TemplateName: "worker"}}, resumed: resumed},
			err:      fmt.Errorf("%w; last pane output: No conversation found with session ID: k-1", runtime.ErrSessionDiedDuringStartup),
			outcome:  TraceOutcomeProviderError,
		}, sessionFrontDoor(store), &clock.Fake{Time: time.Now()}, rec, 0, io.Discard, nil)
		got, _ := store.Get(row.ID)
		if reset := got.Metadata["session_key"] == ""; reset != resumed || (len(rec.Events) == 1) != resumed {
			t.Fatalf("resumed %v: key %q events %+v; want the refusal to reset and record it only for a resume launch", resumed, got.Metadata["session_key"], rec.Events)
		}
	}
}

// Kills a retained conversation that hides its refusal from legacy's resume
// backstop (SESSION-LIFE-MANUAL-LOSS composed with mc-bm1af): the session
// layer keeps a committed manual conversation whose resume launch died, as a
// failed Start or an exit right after it, and legacy's failed start, which
// classifies from that error alone, still resets a refused resume on its
// first failure and records the reset, and counts any other death once and
// keeps the conversation.
func TestLegacyFailedStartClassifiesARetainedConversation(t *testing.T) {
	prev := staleResumeKeyProbe
	staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return true, true }
	t.Cleanup(func() { staleResumeKeyProbe = prev })
	tp := TemplateParams{Command: "claude", SessionName: "worker", TemplateName: "worker", ResolvedProvider: &config.ResolvedProvider{
		Name: "claude", Command: "claude", ResumeFlag: "--resume", ResumeStyle: "flag", SessionIDFlag: "--session-id",
	}}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	for _, exitsAfterStart := range []bool{false, true} {
		for _, c := range []struct {
			name  string
			pane  string
			reset bool
			count string // resume_failures after it
		}{
			{"a refused resume", "> claude --resume k-1\nNo conversation found with session ID: k-1", true, ""},
			{"another death", "> claude --resume k-1\nkilled: out of memory", false, "1"},
		} {
			t.Run(fmt.Sprintf("%s, exits after start %v", c.name, exitsAfterStart), func(t *testing.T) {
				env := newReconcilerTestEnv(t)
				session := env.createSessionBead("worker", "worker")
				env.setSessionMetadata(&session, map[string]string{
					"session_origin": "manual", "session_key": "k-1", "started_config_hash": "h-1", "resume_flag": "--resume", "resume_style": "flag",
				})
				waiter := immediateSessionStaleKeyDetectionWaiter
				if exitsAfterStart {
					env.sp.SetPeekOutput("worker", c.pane)
					waiter = func(_ context.Context, name string) error { return env.sp.Stop(name) }
				} else {
					env.sp.StartErrors["worker"] = fmt.Errorf("%w: session %q; last pane output:\n%s", runtime.ErrSessionDiedDuringStartup, "worker", c.pane)
				}
				prepared, err := prepareStartCandidateForCity(startCandidate{info: env.sessionInfo(session.ID), tp: tp}, "", "", cfg, env.sp, env.store, env.clk, io.Discard, nil, dispatchOptionSources{})
				if err != nil {
					t.Fatalf("prepareStartCandidateForCity: %v", err)
				}
				leased, release := leasedStart(t, env.city, *prepared)
				result := runPreparedStartCandidate(context.Background(), leased, env.city, env.sp, env.store, cfg, 0, immediateStartStabilityWaiter, waiter, nil)
				release()
				if !result.prepared.resumed || !errors.Is(result.err, sessionpkg.ErrConversationRetained) {
					t.Fatalf("resumed %v, err %v; want a resume launch whose conversation the session layer retained", result.prepared.resumed, result.err)
				}

				rec := events.NewFake()
				commitStartFailure(result, sessionFrontDoor(env.store), env.clk, rec, 0, io.Discard, nil)
				got, err := env.store.Get(session.ID)
				if err != nil {
					t.Fatal(err)
				}
				if reset := got.Metadata["session_key"] == ""; reset != c.reset || got.Metadata["resume_failures"] != c.count {
					t.Fatalf("key %q resume_failures %q, want reset %v and resume_failures %q", got.Metadata["session_key"], got.Metadata["resume_failures"], c.reset, c.count)
				}
				want := 0
				if c.reset {
					want = 1
				}
				if n := resumeFailedEvents(t, rec.Events); n != want {
					t.Fatalf("recorded %d resume-failed resets, want %d", n, want)
				}
			})
		}
	}
}

// Kills a refusal that legacy's own post-start probe hides from the resume
// backstop (SESSION-LIFE-MANUAL-LOSS composed with mc-bm1af): the session
// layer saw a committed manual conversation's resume launch running, and the
// reconciler's probe then found its pane gone or its agent process dead.
// Legacy's failed start reads that launch's last pane output, redacted, so a
// refused resume still resets on its first failure and records the reset, and
// any other death counts once and keeps the conversation.
func TestLegacyPostStartDeathClassifiesARefusedResume(t *testing.T) {
	prev := staleResumeKeyProbe
	staleResumeKeyProbe = func([]string, string, string, string) (bool, bool) { return true, true }
	t.Cleanup(func() { staleResumeKeyProbe = prev })
	cfg := &config.City{
		Providers: map[string]config.ProviderSpec{"agent-cli": {Command: "claude", ProcessNames: []string{"claude"}}},
		Agents:    []config.Agent{{Name: "worker", Provider: "agent-cli"}},
	}
	for _, agentProcessDies := range []bool{false, true} {
		for _, c := range []struct {
			name  string
			pane  string
			reset bool
			count string // resume_failures after it
		}{
			{"a refused resume", "> claude --resume k-1\nNo conversation found with session ID: k-1", true, ""},
			{"another death", "> claude --resume k-1\nkilled: out of memory", false, "1"},
		} {
			t.Run(fmt.Sprintf("%s, agent process dies %v", c.name, agentProcessDies), func(t *testing.T) {
				env := newReconcilerTestEnv(t)
				session := env.createSessionBead("worker", "worker")
				env.setSessionMetadata(&session, map[string]string{
					"session_origin": "manual", "session_key": "k-1", "started_config_hash": "h-1", "resume_flag": "--resume", "resume_style": "flag",
				})
				const secret = "s3cr3t-worker-service-token"
				tp := TemplateParams{Command: "claude", SessionName: "worker", TemplateName: "worker", Env: map[string]string{"WORKER_SERVICE_TOKEN": secret}, ResolvedProvider: &config.ResolvedProvider{
					Name: "claude", Command: "claude", ResumeFlag: "--resume", ResumeStyle: "flag", SessionIDFlag: "--session-id",
				}}
				// The launch echoed its own credential before it died.
				env.sp.SetPeekOutput("worker", "export WORKER_SERVICE_TOKEN="+secret+"\n"+c.pane)
				var sp runtime.Provider = env.sp
				// The pane is gone by the probe, its last screen still readable
				// (a remain-on-exit corpse).
				stability := func(_ context.Context, name string) bool { return env.sp.Stop(name) == nil }
				if agentProcessDies {
					// The pane outlives the agent process it ran.
					sp = &zombieAfterStartProvider{Fake: env.sp}
					stability = immediateStartStabilityWaiter
				}
				prepared, err := prepareStartCandidateForCity(startCandidate{info: env.sessionInfo(session.ID), tp: tp}, "", "", cfg, sp, env.store, env.clk, io.Discard, nil, dispatchOptionSources{})
				if err != nil {
					t.Fatalf("prepareStartCandidateForCity: %v", err)
				}
				leased, release := leasedStart(t, env.city, *prepared)
				result := runPreparedStartCandidate(context.Background(), leased, env.city, sp, env.store, cfg, 0, stability, immediateSessionStaleKeyDetectionWaiter, nil)
				release()
				if !result.prepared.resumed || !result.diedDuringStartup || errors.Is(result.err, sessionpkg.ErrConversationRetained) {
					t.Fatalf("resumed %v, died %v, err %v; want a resume launch the session layer saw start and the post-start probe found dead", result.prepared.resumed, result.diedDuringStartup, result.err)
				}
				if result.prepared.cfg.Env["WORKER_SERVICE_TOKEN"] != secret {
					t.Fatalf("launch env %v, want it to carry the credential its pane echoed", result.prepared.cfg.Env)
				}
				if strings.Contains(result.diedPane, secret) || !strings.Contains(result.diedPane, c.pane) {
					t.Fatalf("dead pane %q, want its last output with the launch's credential redacted", result.diedPane)
				}

				rec := events.NewFake()
				commitStartFailure(result, sessionFrontDoor(env.store), env.clk, rec, 0, io.Discard, nil)
				got, err := env.store.Get(session.ID)
				if err != nil {
					t.Fatal(err)
				}
				if reset := got.Metadata["session_key"] == ""; reset != c.reset || got.Metadata["resume_failures"] != c.count {
					t.Fatalf("key %q resume_failures %q, want reset %v and resume_failures %q", got.Metadata["session_key"], got.Metadata["resume_failures"], c.reset, c.count)
				}
				want := 0
				if c.reset {
					want = 1
				}
				if n := resumeFailedEvents(t, rec.Events); n != want {
					t.Fatalf("recorded %d resume-failed resets, want %d", n, want)
				}
			})
		}
	}
}

// TestPrepareStartCandidateForCity_ClearsStaleNamedTriggerEnv is the
// launch-layer assertion for gascity#4373. resolvePreservedConfiguredNamedSessionTemplate
// clearing the stamp is not enough on its own: buildPreparedStartWithWorkDirResolver
// re-derives the demand marker from candidate.info via sessionDemandSpawnEnv,
// so unless refreshConfiguredNamedStartCandidate folds the resolver's Info back
// onto the candidate, the seat starting on the clearing tick still launches
// marked demand-spawned for the parked bead. Asserting on the resolved
// TemplateParams cannot catch that; only prepared.cfg.Env can.
func TestPrepareStartCandidateForCity_ClearsStaleNamedTriggerEnv(t *testing.T) {
	// The controller carries a launching pane's demand-spawn keys too: the
	// seat withholds them rather than inheriting that pane's marker.
	setControllerDemandSpawnEnv(t)
	store := beads.NewMemStore()
	cfg := &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	// The production shape of a parked target: real stores fold bd's raw
	// `blocked` into "open" and report the park via the IsBlocked projection.
	blocked := true
	work, err := store.Create(beads.Bead{Title: "parked work", Status: "open", IsBlocked: &blocked})
	if err != nil {
		t.Fatalf("create work bead: %v", err)
	}
	sessionName := config.NamedSessionRuntimeName(cfg.Workspace.Name, cfg.Workspace, "worker")
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":                        "worker",
			"session_name":                    sessionName,
			namedSessionMetadataKey:           "true",
			namedSessionIdentityMetadata:      "worker",
			namedSessionModeMetadata:          "on_demand",
			beadmeta.TriggerBeadIDMetadataKey: work.ID,
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	prepared, err := prepareStartCandidateForCity(startCandidate{
		info:  sessiontest.SeedBead(t, session),
		tp:    TemplateParams{TemplateName: "worker", SessionName: sessionName},
		order: 0,
	}, ".", cfg.Workspace.Name, cfg, nil, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}, io.Discard, nil, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepareStartCandidateForCity: %v", err)
	}
	assertEnvWithholdsTriggerIDs(t, "launch env for a parked target", prepared.cfg.Env)
	assertEnvWithholds(t, "launch env once the stamp is cleared", prepared.cfg.Env, "GC_SPAWN_ORIGIN")
	after, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session bead after prepare: %v", err)
	}
	if v := after.Metadata[beadmeta.TriggerBeadIDMetadataKey]; v != "" {
		t.Errorf("durable trigger stamp = %q, want cleared", v)
	}
}

// Kills a legacy named-session start that hands the shell the trigger id a
// surviving stamp names, or the controller's own copy of one: the launch env
// carries only the demand marker, and the durable stamp stays
// (gastownhall/gascity#5738).
func TestPrepareStartCandidateForCity_SurvivingNamedTriggerLaunchesWithOnlyTheDemandMarker(t *testing.T) {
	setControllerDemandSpawnEnv(t)
	store := beads.NewMemStore()
	cfg := &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	blocked := false
	work, err := store.Create(beads.Bead{Title: "workable work", Status: "open", IsBlocked: &blocked})
	if err != nil {
		t.Fatalf("create work bead: %v", err)
	}
	sessionName := config.NamedSessionRuntimeName(cfg.Workspace.Name, cfg.Workspace, "worker")
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":                        "worker",
			"session_name":                    sessionName,
			namedSessionMetadataKey:           "true",
			namedSessionIdentityMetadata:      "worker",
			namedSessionModeMetadata:          "on_demand",
			beadmeta.TriggerBeadIDMetadataKey: work.ID,
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	prepared, err := prepareStartCandidateForCity(startCandidate{
		info:  sessiontest.SeedBead(t, session),
		tp:    TemplateParams{TemplateName: "worker", SessionName: sessionName},
		order: 0,
	}, ".", cfg.Workspace.Name, cfg, nil, store, &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}, io.Discard, nil, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepareStartCandidateForCity: %v", err)
	}
	assertEnvWithholdsTriggerIDs(t, "launch env for a workable target", prepared.cfg.Env)
	if got := prepared.cfg.Env["GC_SPAWN_ORIGIN"]; got != demandSpawnOriginValue {
		t.Errorf("launched GC_SPAWN_ORIGIN = %q, want %q while the stamp survives", got, demandSpawnOriginValue)
	}
	after, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session bead after prepare: %v", err)
	}
	if v := after.Metadata[beadmeta.TriggerBeadIDMetadataKey]; v != work.ID {
		t.Errorf("durable trigger stamp = %q, want kept as %q", v, work.ID)
	}
}

// budgetExhaustingStartProvider is a runtime whose Start outlives the start
// budget: it waits for the start context to end, optionally cancels the
// controller context first, and then reports a successful launch.
type budgetExhaustingStartProvider struct {
	*runtime.Fake
	// cancelParent, when set, is called before Start waits, standing in for
	// the controller canceling the start.
	cancelParent context.CancelFunc
}

func (p *budgetExhaustingStartProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.cancelParent != nil {
		p.cancelParent()
	}
	<-ctx.Done()
	return p.Fake.Start(context.Background(), name, cfg)
}

// recordingStabilityWaiter records the context each stability wait received.
type recordingStabilityWaiter struct {
	mu     sync.Mutex
	calls  int
	ctxErr error
	// after runs once the wait is recorded, before it reports.
	after func(name string)
}

func (w *recordingStabilityWaiter) wait(ctx context.Context, name string) bool {
	w.mu.Lock()
	w.calls++
	w.ctxErr = ctx.Err()
	w.mu.Unlock()
	if w.after != nil {
		w.after(name)
	}
	return ctx.Err() == nil
}

func (w *recordingStabilityWaiter) snapshot() (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls, w.ctxErr
}

func runBudgetExhaustingStart(ctx context.Context, t *testing.T, sp *budgetExhaustingStartProvider, waiter *recordingStabilityWaiter) startResult {
	t.Helper()
	city := t.TempDir()
	item, release := leasedStart(t, city, storelessPostStartItem(t.TempDir()))
	defer release()
	done := make(chan startResult, 1)
	go func() {
		done <- runPreparedStartCandidate(ctx, item, city, sp, nil, nil, 10*time.Millisecond, waiter.wait, immediateSessionStaleKeyDetectionWaiter, nil)
	}()
	select {
	case result := <-done:
		return result
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("runPreparedStartCandidate did not return after the start budget ran out")
		return startResult{}
	}
}

// A keyed fresh start whose provider.Start used up the whole startup budget
// still runs the stale-resume-key liveness check: the stability wait runs on
// the controller context, not the spent start context, so a session that died
// right after launch is recorded as a startup death.
func TestRunPreparedStartCandidateStabilityWaitSurvivesExhaustedStartupBudget(t *testing.T) {
	sp := &budgetExhaustingStartProvider{Fake: runtime.NewFake()}
	waiter := &recordingStabilityWaiter{
		// The session dies during the stability window.
		after: func(name string) { _ = sp.Stop(name) },
	}

	result := runBudgetExhaustingStart(context.Background(), t, sp, waiter)

	calls, ctxErr := waiter.snapshot()
	if calls != 1 {
		t.Fatalf("stability waiter calls = %d, want 1 (the post-start liveness branch did not run)", calls)
	}
	if ctxErr != nil {
		t.Fatalf("stability waiter ctx.Err() = %v, want a live context after the start budget ran out", ctxErr)
	}
	if !result.diedDuringStartup {
		t.Fatalf("diedDuringStartup = false (outcome %q, err %v), want the post-start liveness check to record the death", result.outcome, result.err)
	}
	if result.err == nil || result.outcome == TraceOutcomeSuccess {
		t.Fatalf("result = {outcome:%q err:%v}, want a failed start, not a success", result.outcome, result.err)
	}
}

// A controller cancel still ends the stability wait: the waiter sees a done
// context and the start returns instead of hanging.
func TestRunPreparedStartCandidateStabilityWaitHonoursControllerCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sp := &budgetExhaustingStartProvider{Fake: runtime.NewFake(), cancelParent: cancel}
	waiter := &recordingStabilityWaiter{}

	result := runBudgetExhaustingStart(ctx, t, sp, waiter)

	calls, ctxErr := waiter.snapshot()
	if calls != 1 {
		t.Fatalf("stability waiter calls = %d, want 1", calls)
	}
	if !errors.Is(ctxErr, context.Canceled) {
		t.Fatalf("stability waiter ctx.Err() = %v, want context.Canceled from the controller", ctxErr)
	}
	if result.outcome == TraceOutcomeSuccess {
		t.Fatalf("result = {outcome:%q err:%v}, want a canceled start, not a success", result.outcome, result.err)
	}
}
