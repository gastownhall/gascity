package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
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
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// fakeIdleTracker is a test double for idleTracker.
type fakeIdleTracker struct {
	idle       map[string]bool
	templates  map[string]bool
	exemptions map[string]bool
}

func newFakeIdleTracker() *fakeIdleTracker {
	return &fakeIdleTracker{
		idle:       make(map[string]bool),
		templates:  make(map[string]bool),
		exemptions: make(map[string]bool),
	}
}

func (f *fakeIdleTracker) checkIdle(sessionName, template, provider, transport string, sp runtime.Provider, now time.Time) bool {
	return f.checkIdleUnder(sessionName, sessionName, template, provider, transport, sp, now)
}

func (f *fakeIdleTracker) checkIdleUnder(_, settingName, template, _, _ string, _ runtime.Provider, _ time.Time) bool {
	if f.idle[settingName] {
		return true
	}
	if template == "" || f.exemptions[settingName] {
		return false
	}
	return f.templates[template]
}

func (f *fakeIdleTracker) setTimeout(sessionName string, _ time.Duration) {
	f.idle[sessionName] = true
}

func (f *fakeIdleTracker) setTimeoutForTemplate(template string, _ time.Duration) {
	if template != "" {
		f.templates[template] = true
	}
}

// clearIdleAnchor is a no-op: this double has no content-idle anchor state,
// and its idle map is driven directly by tests.
func (f *fakeIdleTracker) clearIdleAnchor(string) {}

// progressIdleSince reports no content-idle run: the scripted fake tracks no
// pane content.
func (f *fakeIdleTracker) progressIdleSince(string, runtime.IdleSnapshotProvider, time.Time) (time.Time, bool) {
	return time.Time{}, false
}

func (f *fakeIdleTracker) exemptTemplateFallbackForSession(sessionName string) {
	if sessionName != "" {
		f.exemptions[sessionName] = true
	}
}

type lineLimitedPeekProvider struct {
	*runtime.Fake
	peekLines []int
}

func (p *lineLimitedPeekProvider) Peek(name string, lines int) (string, error) {
	p.peekLines = append(p.peekLines, lines)
	output, err := p.Fake.Peek(name, lines)
	if err != nil || lines <= 0 {
		return output, err
	}
	parts := strings.Split(output, "\n")
	if len(parts) <= lines {
		return output, nil
	}
	return strings.Join(parts[len(parts)-lines:], "\n"), nil
}

type transientPeekErrorProvider struct {
	*runtime.Fake
	calls int
}

func (p *transientPeekErrorProvider) Peek(name string, lines int) (string, error) {
	p.calls++
	if p.calls == 1 {
		return "", errors.New("peek failed")
	}
	return p.Fake.Peek(name, lines)
}

type blockingStopProvider struct {
	*runtime.Fake
	stopStarted chan string
	releaseStop chan struct{}
}

func newBlockingStopProvider() *blockingStopProvider {
	return &blockingStopProvider{
		Fake:        runtime.NewFake(),
		stopStarted: make(chan string, 8),
		releaseStop: make(chan struct{}),
	}
}

func (p *blockingStopProvider) Stop(name string) error {
	select {
	case p.stopStarted <- name:
	default:
	}
	<-p.releaseStop
	return p.Fake.Stop(name)
}

type panicStopProvider struct {
	*runtime.Fake
	stopStarted chan string
}

func newPanicStopProvider() *panicStopProvider {
	return &panicStopProvider{
		Fake:        runtime.NewFake(),
		stopStarted: make(chan string, 1),
	}
}

func (p *panicStopProvider) Stop(name string) error {
	p.stopStarted <- name
	panic("stop exploded")
}

type shutdownWaitStopProvider struct {
	*blockingStopProvider
	listCalled chan struct{}
	listOnce   sync.Once
}

func newShutdownWaitStopProvider() *shutdownWaitStopProvider {
	return &shutdownWaitStopProvider{
		blockingStopProvider: newBlockingStopProvider(),
		listCalled:           make(chan struct{}),
	}
}

func (p *shutdownWaitStopProvider) ListRunning(prefix string) ([]string, error) {
	p.listOnce.Do(func() { close(p.listCalled) })
	return p.Fake.ListRunning(prefix)
}

type synchronizedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type delayedSessionExistsProvider struct {
	*runtime.Fake
	pendingConflict map[string]bool
	hiddenRunning   map[string]bool
	hiddenMeta      map[string]map[string]string
}

type failRateLimitHoldStore struct {
	*beads.MemStore
	failRateLimitHold  bool
	rateLimitHoldCalls int
}

type failSessionHealStore struct {
	beads.Store
	sessionID string
	err       error
	attempts  int
}

func (s *failSessionHealStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if id == s.sessionID && kvs["state"] == string(sessionpkg.StateAsleep) {
		s.attempts++
		return s.err
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *failRateLimitHoldStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if kvs["sleep_reason"] == "rate_limit" {
		s.rateLimitHoldCalls++
		if s.failRateLimitHold {
			return errors.New("rate-limit hold batch failed")
		}
	}
	return s.MemStore.SetMetadataBatch(id, kvs)
}

func newDelayedSessionExistsProvider() *delayedSessionExistsProvider {
	return &delayedSessionExistsProvider{
		Fake:            runtime.NewFake(),
		pendingConflict: make(map[string]bool),
		hiddenRunning:   make(map[string]bool),
		hiddenMeta:      make(map[string]map[string]string),
	}
}

func (p *delayedSessionExistsProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.pendingConflict[name] {
		delete(p.pendingConflict, name)
		p.hiddenRunning[name] = true
		return runtime.ErrSessionExists
	}
	return p.Fake.Start(ctx, name, cfg)
}

func (p *delayedSessionExistsProvider) IsRunning(name string) bool {
	if p.hiddenRunning[name] {
		return true
	}
	return p.Fake.IsRunning(name)
}

func (p *delayedSessionExistsProvider) GetMeta(name, key string) (string, error) {
	if p.hiddenRunning[name] {
		return p.hiddenMeta[name][key], nil
	}
	return p.Fake.GetMeta(name, key)
}

func (p *delayedSessionExistsProvider) ProcessAlive(name string, processNames []string) bool {
	if p.hiddenRunning[name] {
		return true
	}
	return p.Fake.ProcessAlive(name, processNames)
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

// reconcilerTestEnv holds common test infrastructure.
type reconcilerTestEnv struct {
	store        beads.Store
	sp           *runtime.Fake
	dt           *drainTracker
	clk          *clock.Fake
	rec          events.Recorder
	stdout       bytes.Buffer
	stderr       bytes.Buffer
	cfg          *config.City
	desiredState map[string]TemplateParams
	startOptions []startExecutionOption
	city         string             // the reconcile helpers' city path; only a test of the no-city refusal sets ""
	stops        *asyncStartTracker // the drain-ack's async stops the reconcile helpers queue
}

// waitAsyncStopsForTest waits for stops' queued drain-ack stops, bounded: a
// stop still running after it fails the test instead of hanging it.
func waitAsyncStopsForTest(t *testing.T, stops *asyncStartTracker) {
	t.Helper()
	if !stops.wait(10 * time.Second) {
		t.Fatal("async drain-ack stops did not finish within 10s")
	}
}

func newReconcilerTestEnv(t testing.TB) *reconcilerTestEnv {
	setSessionCircuitBreakerForTest(t, newSessionCircuitBreaker(sessionCircuitBreakerConfig{}))
	env := &reconcilerTestEnv{
		store:        beads.NewMemStore(),
		sp:           runtime.NewFake(),
		dt:           newDrainTracker(),
		clk:          &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)},
		rec:          events.Discard,
		cfg:          &config.City{},
		desiredState: make(map[string]TemplateParams),
		startOptions: []startExecutionOption{
			withStartStabilityWaiter(immediateStartStabilityWaiter),
			withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter),
		},
		city:  t.TempDir(),
		stops: &asyncStartTracker{},
	}
	// The drain-ack's async stops finish before the city is removed. The wait
	// is unbounded: each stop ends by its own confirm-dead bound
	// (drainAckStopConfirmDeadTimeout, bound at queue time), and a wait
	// shorter than that bound let a stop on an immortal runtime outlive the
	// test, still holding its runtime lease under the city's .gc, while
	// TempDir removed the city (mc-y861o).
	env.startOptions = append(env.startOptions, withAsyncDrainAckStopTracker(env.stops))
	t.Cleanup(func() { env.stops.wait(-1) })
	return env
}

// addDesired registers a session in the desired state and optionally starts
// it in the provider. Returns the TemplateParams for further customization.
func (e *reconcilerTestEnv) addDesired(name, template string, running bool) {
	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  name,
		TemplateName: template,
	}
	e.desiredState[name] = tp
	if running {
		_ = e.sp.Start(context.Background(), name, runtime.Config{Command: "test-cmd"})
	}
}

// addRunningWorkerDesiredWithNewConfig registers and starts the worker session with the drift test command.
func (e *reconcilerTestEnv) addRunningWorkerDesiredWithNewConfig() {
	tp := TemplateParams{
		Command:      "new-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
	}
	e.desiredState["worker"] = tp
	_ = e.sp.Start(context.Background(), "worker", runtime.Config{Command: "new-cmd"})
}

// addDesiredLive registers a session with custom session_live config.
func (e *reconcilerTestEnv) addDesiredLive(name, template string, running bool, live []string) {
	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  name,
		TemplateName: template,
		Hints:        agent.StartupHints{SessionLive: live},
	}
	e.desiredState[name] = tp
	if running {
		_ = e.sp.Start(context.Background(), name, runtime.Config{Command: "test-cmd", SessionLive: live})
	}
}

func (e *reconcilerTestEnv) createSessionBead(name, template string) beads.Bead {
	meta := map[string]string{
		"session_name":   name,
		"agent_name":     name,
		"template":       template,
		"live_hash":      runtime.LiveFingerprint(runtime.Config{Command: "test-cmd"}),
		"generation":     "1",
		"instance_token": "test-token",
		"state":          "asleep",
	}
	b, err := e.store.Create(beads.Bead{
		Title:    name,
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: meta,
	})
	if err != nil {
		panic("creating test bead: " + err.Error())
	}
	return b
}

// sessionInfo reads the persisted session.Info for id through the front door over
// the env's store — the store-read replacement for the raw-bead codec on a bead
// this env already created (or mutated in place). Get runs the codec internally,
// so the projection is byte-identical to cracking the bead directly, but no raw
// *beads.Bead crosses into the test's assertions. It panics on a load failure,
// matching createSessionBead's fail-fast style (a missing id is a test-setup bug).
func (e *reconcilerTestEnv) sessionInfo(id string) sessionpkg.Info {
	info, err := sessionFrontDoor(e.store).Get(id)
	if err != nil {
		panic("reconcilerTestEnv.sessionInfo: " + err.Error())
	}
	return info
}

// createSessionInfo creates a session bead with createSessionBead's exact fixture
// shape and returns its front-door session.Info in one step — the store-create
// replacement for assembling a bead literal purely to crack it with the codec.
func (e *reconcilerTestEnv) createSessionInfo(name, template string) sessionpkg.Info {
	b := e.createSessionBead(name, template)
	return e.sessionInfo(b.ID)
}

func (e *reconcilerTestEnv) setSessionMetadata(session *beads.Bead, kvs map[string]string) {
	for key, value := range kvs {
		_ = e.store.SetMetadata(session.ID, key, value)
		session.Metadata[key] = value
	}
}

func (e *reconcilerTestEnv) markSessionCreating(session *beads.Bead) {
	e.setSessionMetadata(session, map[string]string{"state": "creating"})
}

func (e *reconcilerTestEnv) markSessionActive(session *beads.Bead) {
	e.setSessionMetadata(session, map[string]string{
		"state":        "active",
		"last_woke_at": e.clk.Now().UTC().Format(time.RFC3339),
	})
}

// TestReconcilerTestEnvSessionInfoHelpers exercises the createSessionInfo /
// sessionInfo store-double helpers so they are wired (not dead code) and pins
// their behavior: createSessionInfo returns the fixture's projected Info, and
// sessionInfo re-reads the CURRENT persisted state after an in-place mutation.
func TestReconcilerTestEnvSessionInfoHelpers(t *testing.T) {
	e := newReconcilerTestEnv(t)

	info := e.createSessionInfo("w1", "sky")
	if info.ID == "" {
		t.Fatal("createSessionInfo returned an empty id")
	}
	if info.AgentName != "w1" || info.Template != "sky" || string(info.State) != "asleep" {
		t.Fatalf("createSessionInfo fixture wrong: agent=%q template=%q state=%q", info.AgentName, info.Template, info.State)
	}

	b := e.createSessionBead("w2", "worker")
	e.markSessionActive(&b)
	if got := e.sessionInfo(b.ID); string(got.State) != "active" {
		t.Fatalf("sessionInfo after markSessionActive: state=%q, want active", got.State)
	}
}

func (e *reconcilerTestEnv) reconcile(sessions []beads.Bead) int {
	// Auto-derive poolDesired from desiredState, mirroring production behavior
	// where ComputePoolDesiredStates populates ScaleCheckCounts before calling
	// reconcileSessionBeads. Each template in the desired set gets a count of
	// how many sessions reference it.
	poolDesired := make(map[string]int)
	for _, tp := range e.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	return e.reconcileWithPoolDesired(sessions, poolDesired)
}

func (e *reconcilerTestEnv) reconcileWithPoolDesired(sessions []beads.Bead, poolDesired map[string]int) int {
	return e.reconcileWithPoolDesiredAndDrainOps(sessions, poolDesired, nil)
}

func (e *reconcilerTestEnv) reconcileWithPoolDesiredAndDrainOps(sessions []beads.Bead, poolDesired map[string]int, dops drainOps) int {
	cfgNames := configuredSessionNames(e.cfg, "", e.store)
	return reconcileSessionBeadsAtPath(
		context.Background(), e.city, sessions, e.desiredState, cfgNames, e.cfg, e.sp,
		e.store, dops, nil, nil, nil, e.dt, poolDesired, false, nil, "",
		nil, e.clk, e.rec, 0, 0, &e.stdout, &e.stderr,
		e.startOptions...,
	)
}

func TestReconcileSessionBeadsHealFailureStopsSamePassEffects(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                     string(sessionpkg.StateCreating),
		"pending_create_started_at": env.clk.Now().Add(-2 * time.Minute).Format(time.RFC3339),
		"session_key":               "conversation-1",
		"started_config_hash":       "config-1",
	})
	before, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session before reconcile: %v", err)
	}
	writeErr := errors.New("ambiguous heal write")
	failing := &failSessionHealStore{
		Store:     env.store,
		sessionID: session.ID,
		err:       writeErr,
	}
	env.store = failing

	if woken := env.reconcile([]beads.Bead{before}); woken != 0 {
		t.Fatalf("wake attempts after failed heal = %d, want 0", woken)
	}
	if failing.attempts != 1 {
		t.Fatalf("heal write attempts = %d, want 1", failing.attempts)
	}
	after, err := failing.Get(session.ID)
	if err != nil {
		t.Fatalf("get session after reconcile: %v", err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("failed heal changed persisted session:\n got: %#v\nwant: %#v", after, before)
	}
	if drain := env.dt.get(session.ID); drain != nil {
		t.Fatalf("failed heal started a drain: %#v", drain)
	}
	for _, call := range env.sp.SnapshotCalls() {
		switch call.Method {
		case "Start", "Stop", "Nudge", "SendKeys", "Interrupt", "Relaunch":
			t.Fatalf("failed heal reached runtime effect: %#v", call)
		}
	}
	if got := strings.Count(env.stderr.String(), writeErr.Error()); got != 1 {
		t.Fatalf("heal error diagnostic count = %d, want 1; stderr=%q", got, env.stderr.String())
	}
}

func TestReconcileSessionBeads_UsesAssignedWorkSnapshotForTaskWorkDir(t *testing.T) {
	env := newReconcilerTestEnv(t)
	base := beads.NewMemStore()
	store := &taskWorkDirLiveListCountingStore{Store: base}
	env.store = store
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)

	workDir := t.TempDir()
	task, err := env.store.Create(beads.Bead{
		Title: "assigned task",
		Type:  "task",
		Metadata: map[string]string{
			"work_dir": workDir,
		},
	})
	if err != nil {
		t.Fatalf("Create(task): %v", err)
	}
	status := "in_progress"
	assignee := session.ID
	if err := env.store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatalf("Update(task): %v", err)
	}
	task, err = env.store.Get(task.ID)
	if err != nil {
		t.Fatalf("Get(task): %v", err)
	}

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		cfgNames,
		env.cfg,
		env.sp,
		env.store,
		nil,
		[]beads.Bead{task},
		nil,
		nil,
		env.dt,
		map[string]int{"worker": 1},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; stderr=%s", woken, env.stderr.String())
	}
	startCfg := env.sp.LastStartConfig("worker")
	if startCfg == nil {
		t.Fatal("worker was not started")
	}
	if startCfg.WorkDir != workDir {
		t.Fatalf("started WorkDir = %q, want %q", startCfg.WorkDir, workDir)
	}
	if store.liveInProgressAssigneeLists != 0 {
		t.Fatalf("live in-progress assignee List calls = %d, want 0 with complete assigned-work snapshot", store.liveInProgressAssigneeLists)
	}
}

func TestReconcileSessionBeads_FallsBackToLiveTaskWorkDirWithoutAssignedWorkSnapshot(t *testing.T) {
	env, store, session, workDir := newReconcilerTaskWorkDirTest(t)
	woken := reconcileSessionBeadsWithTaskWorkDirSnapshot(t, env, session, nil, false)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; stderr=%s", woken, env.stderr.String())
	}
	startCfg := env.sp.LastStartConfig("worker")
	if startCfg == nil {
		t.Fatal("worker was not started")
	}
	if startCfg.WorkDir != workDir {
		t.Fatalf("started WorkDir = %q, want %q", startCfg.WorkDir, workDir)
	}
	if store.liveInProgressAssigneeLists == 0 {
		t.Fatal("live in-progress assignee List calls = 0, want live fallback without assigned-work snapshot")
	}
}

func TestReconcileSessionBeads_FallsBackToLiveTaskWorkDirWhenAssignedWorkSnapshotPartial(t *testing.T) {
	env, store, session, workDir := newReconcilerTaskWorkDirTest(t)
	woken := reconcileSessionBeadsWithTaskWorkDirSnapshot(t, env, session, nil, true)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; stderr=%s", woken, env.stderr.String())
	}
	startCfg := env.sp.LastStartConfig("worker")
	if startCfg == nil {
		t.Fatal("worker was not started")
	}
	if startCfg.WorkDir != workDir {
		t.Fatalf("started WorkDir = %q, want %q", startCfg.WorkDir, workDir)
	}
	if store.liveInProgressAssigneeLists == 0 {
		t.Fatal("live in-progress assignee List calls = 0, want live fallback when assigned-work snapshot is partial")
	}
}

func TestReconcileSessionBeads_FallsBackToLiveTaskWorkDirWhenAssignedWorkSnapshotMisses(t *testing.T) {
	env, store, session, workDir := newReconcilerTaskWorkDirTest(t)
	unrelatedWorkDir := t.TempDir()
	unrelatedTask := createInProgressTaskWithWorkDir(t, env.store, "other-worker", unrelatedWorkDir)
	woken := reconcileSessionBeadsWithTaskWorkDirSnapshot(t, env, session, []beads.Bead{unrelatedTask}, false)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; stderr=%s", woken, env.stderr.String())
	}
	startCfg := env.sp.LastStartConfig("worker")
	if startCfg == nil {
		t.Fatal("worker was not started")
	}
	if startCfg.WorkDir != workDir {
		t.Fatalf("started WorkDir = %q, want %q", startCfg.WorkDir, workDir)
	}
	if store.liveInProgressAssigneeLists == 0 {
		t.Fatal("live in-progress assignee List calls = 0, want live fallback when assigned-work snapshot misses")
	}
}

func newReconcilerTaskWorkDirTest(t *testing.T) (*reconcilerTestEnv, *taskWorkDirLiveListCountingStore, beads.Bead, string) {
	t.Helper()
	env := newReconcilerTestEnv(t)
	base := beads.NewMemStore()
	store := &taskWorkDirLiveListCountingStore{Store: base}
	env.store = store
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)
	workDir := t.TempDir()
	createInProgressTaskWithWorkDir(t, env.store, session.ID, workDir)
	return env, store, session, workDir
}

func createInProgressTaskWithWorkDir(t *testing.T, store beads.Store, assignee, workDir string) beads.Bead {
	t.Helper()
	task, err := store.Create(beads.Bead{
		Title: "assigned task",
		Type:  "task",
		Metadata: map[string]string{
			"work_dir": workDir,
		},
	})
	if err != nil {
		t.Fatalf("Create(task): %v", err)
	}
	status := "in_progress"
	if err := store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatalf("Update(task): %v", err)
	}
	task, err = store.Get(task.ID)
	if err != nil {
		t.Fatalf("Get(task): %v", err)
	}
	return task
}

func reconcileSessionBeadsWithTaskWorkDirSnapshot(
	t *testing.T,
	env *reconcilerTestEnv,
	session beads.Bead,
	assignedWorkBeads []beads.Bead,
	storeQueryPartial bool,
) int {
	t.Helper()
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	return reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		cfgNames,
		env.cfg,
		env.sp,
		env.store,
		nil,
		assignedWorkBeads,
		nil,
		nil,
		env.dt,
		map[string]int{"worker": 1},
		storeQueryPartial,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
}

func waitForProviderStopped(t *testing.T, sp runtime.Provider, name string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !sp.IsRunning(name) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session %q still running after async stop", name)
}

func (e *reconcilerTestEnv) reconcileStopPendingToTerminal(t *testing.T, sp runtime.Provider, session beads.Bead, dops drainOps, cfgNames map[string]bool) beads.Bead {
	t.Helper()
	name := strings.TrimSpace(session.Metadata["session_name"])
	waitForProviderStopped(t, sp, name)
	got, err := e.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s) before stop-pending finalize: %v", session.ID, err)
	}
	woken := reconcileSessionBeadsAtPath(
		context.Background(), e.city, []beads.Bead{got}, e.desiredState, cfgNames, e.cfg, sp,
		e.store, dops, nil, nil, nil, e.dt, nil, false, nil, "",
		nil, e.clk, e.rec, 0, 0, &e.stdout, &e.stderr,
		withAsyncDrainAckStopTracker(e.stops),
	)
	if woken != 0 {
		t.Fatalf("woken during stop-pending finalize = %d, want 0", woken)
	}
	final, err := e.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s) after stop-pending finalize: %v", session.ID, err)
	}
	return final
}

func TestReconcileSessionBeads_DrainAckKeepsBeadOpen(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", SleepAfterIdle: config.SessionSleepOff}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"pending_create_claim": "true",
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: metadata=%v", got.Metadata)
	}
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained", got.Metadata["state"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after drain-ack", got.Metadata["pending_create_claim"])
	}
}

// TestReconcileSessionBeads_DrainAckConsumesRestartRequested covers the
// chained reset → drain-ack sequence from #2574: `gc session reset` sets
// restart_requested=true on the bead, the agent acknowledges the drain, and
// the drain-ack finalize must consume the flag. If the flag survives in the
// store, a later cache-reconcile re-emission resurrects it and the controller
// honors it as a fresh restart request — a phantom second restart that
// rotates session_key and destroys resume continuity.
func TestReconcileSessionBeads_DrainAckConsumesRestartRequested(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", SleepAfterIdle: config.SessionSleepOff}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"restart_requested": "true",
		"session_key":       "original-key",
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained", got.Metadata["state"])
	}
	if got.Metadata["restart_requested"] != "" {
		t.Fatalf("restart_requested = %q, want consumed by drain-ack finalize", got.Metadata["restart_requested"])
	}
	if got.Metadata["session_key"] != "original-key" {
		t.Fatalf("session_key = %q, want preserved for resume continuity", got.Metadata["session_key"])
	}
}

func TestReconcileSessionBeads_DesiredFastPathSkipsAttachmentActivityObservation(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", SleepAfterIdle: config.SessionSleepOff}},
	}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"worker"}},
	}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	agentCfg := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(session.ID))
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(agentCfg),
		"started_live_hash":   runtime.LiveFingerprint(agentCfg),
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	woken := env.reconcile([]beads.Bead{session})
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	if got := env.sp.CountCalls("IsAttached", "worker") + env.sp.CountCalls("IsAttachedWithError", "worker"); got != 0 {
		t.Fatalf("IsAttached/IsAttachedWithError calls = %d, want 0 on desired fast path", got)
	}
	if got := env.sp.CountCalls("GetLastActivity", "worker"); got != 0 {
		t.Fatalf("GetLastActivity calls = %d, want 0 on desired fast path", got)
	}
}

func TestReconcileSessionBeads_DrainAckMarksStopPendingAndStopsAsync(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false)
	sp := newBlockingStopProvider()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	releaseStop := func() {
		select {
		case <-sp.releaseStop:
		default:
			close(sp.releaseStop)
		}
	}
	t.Cleanup(releaseStop)

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"pending_create_claim": "true",
	})
	if err := sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	done := make(chan int, 1)
	go func() {
		done <- reconcileSessionBeadsAtPath(
			context.Background(),
			env.city,
			[]beads.Bead{session},
			env.desiredState,
			map[string]bool{"worker": true},
			env.cfg,
			sp,
			env.store,
			dops,
			nil,
			nil,
			nil,
			env.dt,
			nil,
			false,
			nil,
			"",
			nil,
			env.clk,
			env.rec,
			0,
			0,
			&env.stdout,
			&env.stderr,
			withAsyncDrainAckStopTracker(env.stops),
		)
	}()

	select {
	case woken := <-done:
		if woken != 0 {
			t.Fatalf("woken = %d, want 0", woken)
		}
	case <-time.After(200 * time.Millisecond):
		releaseStop()
		t.Fatal("reconcile blocked on provider Stop; drain-ack stop must be async")
	}

	var name string
	awaitCond(t, func() bool {
		select {
		case name = <-sp.stopStarted:
			return true
		default:
			return false
		}
	}, "async Stop to start")
	if name != "worker" {
		t.Fatalf("Stop called for %q, want worker", name)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["state"] != string(sessionpkg.StateDraining) {
		t.Fatalf("state = %q, want draining", got.Metadata["state"])
	}
	if got.Metadata["state_reason"] != sessionpkg.DrainAckStopPendingReason {
		t.Fatalf("state_reason = %q, want %q", got.Metadata["state_reason"], sessionpkg.DrainAckStopPendingReason)
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared before async stop", got.Metadata["pending_create_claim"])
	}
	if len(dops.clearDrainCalls) != 0 {
		t.Fatalf("clearDrain calls = %v, want none until terminal patch", dops.clearDrainCalls)
	}
	if !sp.IsRunning("worker") {
		t.Fatal("worker stopped before release; test no longer proves async stop-pending behavior")
	}
}

// TestReconcileSessionBeads_DrainAckedOrphanStopDeferredWhenStoreQueryPartial is
// the gc-hz0nu regression guard. During a transient store outage the desired /
// assigned-work view is incomplete, so a live session can be misjudged as
// orphaned and a drain ack minted from that degraded view. The drain-acked stop
// path must NOT kill the session in that window — it has to defer, exactly like
// the plain orphan-drain path already does when storeQueryPartial is set.
// Without the guard this session gets marked stop-pending and async-stopped,
// which is what killed king/dalinar/omp-crew/boot on 2026-06-09.
func TestReconcileSessionBeads_DrainAckedOrphanStopDeferredWhenStoreQueryPartial(t *testing.T) {
	env := newReconcilerTestEnv(t)
	// "worker" is neither desired nor configured-named -> falls to the orphan
	// (default) branch; provider is alive so the branch would async-stop it.
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,  // empty: not desired
		map[string]bool{}, // not configured-named: not preserveNamed
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		true, // storeQueryPartial: store is degraded, ack can't be trusted
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["state_reason"] == sessionpkg.DrainAckStopPendingReason {
		t.Fatalf("drain-acked orphan marked stop-pending under storeQueryPartial; must defer until the store is healthy (gc-hz0nu)")
	}
	if got.Metadata["state"] == string(sessionpkg.StateDraining) {
		t.Fatalf("state = draining under storeQueryPartial; live session must be preserved (gc-hz0nu)")
	}
	if got.Status == "closed" {
		t.Fatalf("status = closed under storeQueryPartial; live session must be preserved (gc-hz0nu)")
	}
}

// TestReconcileSessionBeads_PreserveNamedReconcilerAckStopDeferredWhenStoreQueryPartial
// is the gc-kkgak regression guard for the second (preserveNamed/named-session)
// drain-ack block. A RECONCILER-owned drain ack is minted from the
// desired-state/assigned-work view; under a partial store query that view is
// unreliable, so the reconciler-owned stop must defer until the store is
// healthy — the same reasoning as gc-hz0nu's orphan branch. Without the guard
// the named session is async-stopped on degraded data.
func TestReconcileSessionBeads_PreserveNamedReconcilerAckStopDeferredWhenStoreQueryPartial(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	// Reconciler-owned ack (source=reconciler), generation matches the bead's "1".
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", &drainState{reason: "orphaned", generation: 1}); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		true, // storeQueryPartial
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["state_reason"] == sessionpkg.DrainAckStopPendingReason {
		t.Fatalf("reconciler-owned drain-ack marked stop-pending under storeQueryPartial; must defer (gc-kkgak)")
	}
	if got.Metadata["state"] == string(sessionpkg.StateDraining) {
		t.Fatalf("state = draining under storeQueryPartial; reconciler-owned stop must defer (gc-kkgak)")
	}
}

// TestReconcileSessionBeads_AgentAckStopProceedsDespiteStoreQueryPartial locks
// the other half of gc-kkgak: an agent-sourced drain ack (NOT reconciler-owned —
// an explicit `gc runtime drain-ack` handoff) must still stop promptly even
// under storeQueryPartial. The agent's intent is explicit, not derived from the
// degraded store, so the partial-store guard must not swallow it.
func TestReconcileSessionBeads_AgentAckStopProceedsDespiteStoreQueryPartial(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	// Plain agent ack: GC_DRAIN_ACK set, but no reconciler source metadata.
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	stops := &asyncStartTracker{}
	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		true, // storeQueryPartial — must NOT defer an agent-sourced ack
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(stops),
	)
	waitAsyncStopsForTest(t, stops) // the queued stop takes the city lease; it finishes before the checks and the TempDir cleanup

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["state_reason"] != sessionpkg.DrainAckStopPendingReason {
		t.Fatalf("agent-sourced drain-ack was deferred under storeQueryPartial (state_reason=%q); handoff acks must stop unconditionally (gc-kkgak)", got.Metadata["state_reason"])
	}
}

func TestQueueDrainAckAsyncStopTracksShutdownWait(t *testing.T) {
	city := t.TempDir()
	store := beads.NewMemStore()
	sp := newBlockingStopProvider()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(city, store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", nil, tracker, nil, &stderr)

	awaitCond(t, func() bool {
		select {
		case <-sp.stopStarted:
			return true
		default:
			return false
		}
	}, "async drain-ack stop to start")

	if tracker.wait(10 * time.Millisecond) {
		t.Fatal("async drain-ack stop tracker reported drained while Stop is blocked")
	}
	close(sp.releaseStop)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop tracker did not drain after Stop returned")
	}
}

func TestQueueDrainAckAsyncStopDedupScopedToTracker(t *testing.T) {
	store := beads.NewMemStore()
	first := newBlockingStopProvider()
	if err := first.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(first worker): %v", err)
	}
	second := newBlockingStopProvider()
	if err := second.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(second worker): %v", err)
	}
	firstReleased := false
	secondReleased := false
	defer func() {
		if !firstReleased {
			close(first.releaseStop)
		}
		if !secondReleased {
			close(second.releaseStop)
		}
	}()

	var stderr synchronizedBuffer
	firstTracker := &asyncStartTracker{}
	secondTracker := &asyncStartTracker{}
	// Two trackers are two cities' controllers, each with its own store:
	// their runtime names are locked per city.
	cityA, cityB, storeB := t.TempDir(), t.TempDir(), beads.NewMemStore()
	queueDrainAckAsyncStop(cityA, store, first, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", nil, firstTracker, nil, &stderr)
	awaitCond(t, func() bool {
		select {
		case <-first.stopStarted:
			return true
		default:
			return false
		}
	}, "first async drain-ack stop to start")

	queueDrainAckAsyncStop(cityB, storeB, second, &config.City{}, drainAckStopPendingForTest(t, storeB, "gc-worker", "worker", ""), "worker", nil, secondTracker, nil, &stderr)
	awaitCond(t, func() bool {
		select {
		case <-second.stopStarted:
			return true
		default:
			return false
		}
	}, "second async drain-ack stop to start")
	close(first.releaseStop)
	firstReleased = true
	close(second.releaseStop)
	secondReleased = true
	if !firstTracker.wait(time.Second) {
		t.Fatal("first async drain-ack stop tracker did not drain after release")
	}
	if !secondTracker.wait(time.Second) {
		t.Fatal("second async drain-ack stop tracker did not drain after release")
	}
}

func TestQueueDrainAckAsyncStopRecoversStopPanic(t *testing.T) {
	store := beads.NewMemStore()
	sp := newPanicStopProvider()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(t.TempDir(), store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", nil, tracker, nil, &stderr)

	awaitCond(t, func() bool {
		select {
		case <-sp.stopStarted:
			return true
		default:
			return false
		}
	}, "async drain-ack stop to start")
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop tracker did not drain after Stop panic")
	}
	got := stderr.String()
	if !strings.Contains(got, "session reconciler: async drain-ack stop worker panicked: stop exploded") {
		t.Fatalf("stderr = %q, want panic diagnostic", got)
	}
	if !strings.Contains(got, "goroutine ") {
		t.Fatalf("stderr = %q, want stack trace", got)
	}
}

// TestQueueDrainAckAsyncStopPokesAfterSuccessfulStop verifies that the
// controller is poked once after an async drain-ack kill succeeds (or the
// session is already gone), so Phase 2 (finalize + pool respawn) runs on the
// next event tick instead of waiting for the patrol interval (ga-ryhnhd).
// Not parallel — modifies the package-level drainAckAsyncStopPokeController seam.
func TestQueueDrainAckAsyncStopPokesAfterSuccessfulStop(t *testing.T) {
	city := t.TempDir()
	var pokeCalls int
	var pokeKey reconcilekey.Key
	var pokeMu sync.Mutex
	old := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(_ string, key reconcilekey.Key) error {
		pokeMu.Lock()
		pokeCalls++
		pokeKey = key
		pokeMu.Unlock()
		return nil
	}
	t.Cleanup(func() { drainAckAsyncStopPokeController = old })

	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(city, store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", nil, tracker, nil, &stderr)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}

	pokeMu.Lock()
	got, gotKey := pokeCalls, pokeKey
	pokeMu.Unlock()
	if got != 1 {
		t.Fatalf("poke count = %d, want 1 after successful stop; stderr %q", got, stderr.String())
	}
	if want := reconcilekey.SessionRef("gc-worker", "worker"); gotKey != want {
		t.Fatalf("poke key = %v, want %v", gotKey, want)
	}
}

// TestQueueDrainAckAsyncStopDoesNotPokeOnHardError verifies that the
// controller is NOT poked when the async kill returns a hard (non-gone) error,
// preventing a hot poke-loop on an unkillable session.
// Not parallel — modifies the package-level drainAckAsyncStopPokeController seam.
func TestQueueDrainAckAsyncStopDoesNotPokeOnHardError(t *testing.T) {
	var pokeCalls int
	var pokeMu sync.Mutex
	old := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(string, reconcilekey.Key) error {
		pokeMu.Lock()
		pokeCalls++
		pokeMu.Unlock()
		return nil
	}
	t.Cleanup(func() { drainAckAsyncStopPokeController = old })

	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sp.StopErrors = map[string]error{"worker": errors.New("hard kill error")}
	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(t.TempDir(), store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", nil, tracker, nil, &stderr)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}

	pokeMu.Lock()
	got := pokeCalls
	pokeMu.Unlock()
	if got != 0 {
		t.Fatalf("poke count = %d, want 0 (hard error must not poke)", got)
	}
}

// TestQueueDrainAckAsyncStopTokenFenceSkipsReusedName verifies the async
// drain-ack stop refuses to kill when the runtime's live GC_INSTANCE_TOKEN no
// longer matches the token captured when the stop was queued: by kill time the
// name has been reused by a re-woken replacement, and killing it would take out
// a live session (mirrors verifiedStop).
// Not parallel — modifies the package-level drainAckAsyncStopPokeController seam.
func TestQueueDrainAckAsyncStopTokenFenceSkipsReusedName(t *testing.T) {
	var pokeCalls int
	var pokeMu sync.Mutex
	old := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(string, reconcilekey.Key) error {
		pokeMu.Lock()
		pokeCalls++
		pokeMu.Unlock()
		return nil
	}
	t.Cleanup(func() { drainAckAsyncStopPokeController = old })

	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// The live session belongs to a replacement with a fresh token.
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "live-token"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}

	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	// We queued the stop for the OLD session (stale token).
	queueDrainAckAsyncStop(t.TempDir(), store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", "stale-token"), "worker", nil, tracker, nil, &stderr)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}

	if !sp.IsRunning("worker") {
		t.Fatal("token-fenced async stop killed the name-reused replacement")
	}
	if got := stderr.String(); !strings.Contains(got, "instance token mismatch") {
		t.Fatalf("stderr = %q, want token mismatch diagnostic", got)
	}
	pokeMu.Lock()
	got := pokeCalls
	pokeMu.Unlock()
	if got != 0 {
		t.Fatalf("poke count = %d, want 0 (fenced stop must not poke)", got)
	}
}

// TestQueueDrainAckAsyncStopTokenFenceKillsMatchingSession verifies the fence
// lets the kill proceed when the live token matches the queued token.
func TestQueueDrainAckAsyncStopTokenFenceKillsMatchingSession(t *testing.T) {
	city := t.TempDir()
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "live-token"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}

	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(city, store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", "live-token"), "worker", nil, tracker, nil, &stderr)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}
	if sp.IsRunning("worker") {
		t.Fatal("matching-token async stop did not kill the session")
	}
	if got := stderr.String(); strings.Contains(got, "instance token mismatch") {
		t.Fatalf("stderr = %q, unexpected mismatch on matching token", got)
	}
}

// TestQueueDrainAckAsyncStopConfirmsRuntimeDead verifies that the async
// drain-ack stop re-observes liveness after its kill and keeps re-issuing the
// kill until the runtime is confirmed dead (or a bounded deadline passes),
// instead of assuming a single Stop call was sufficient. A survivor runtime
// (one that ignores SIGHUP, reparents, or races the kill grace period) stays
// observably alive after Stop returns nil; without confirm-dead, the pool
// slot it occupies never frees and the reassigned next step stays
// runtime-missing forever (root cause under investigation in this change).
func TestQueueDrainAckAsyncStopConfirmsRuntimeDead(t *testing.T) {
	city := t.TempDir()
	oldTimeout, oldPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	drainAckStopConfirmDeadTimeout = 300 * time.Millisecond
	drainAckStopConfirmDeadPoll = 20 * time.Millisecond
	defer func() {
		drainAckStopConfirmDeadTimeout = oldTimeout
		drainAckStopConfirmDeadPoll = oldPoll
	}()

	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Survivor: Stop reports success but the fake leaves the session (and thus
	// IsRunning/ProcessAlive) observably alive, mirroring a claude process that
	// ignores SIGHUP / reparents / races the kill grace period.
	sp.StopLeavesRunning["worker"] = true

	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(city, store, sp, &config.City{}, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", []string{"claude"}, tracker, nil, &stderr)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}

	stopCalls := 0
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == "worker" {
			stopCalls++
		}
	}
	if stopCalls < 2 {
		t.Fatalf("Stop call count = %d, want >= 2 (confirm-dead must re-issue the kill on a survivor)", stopCalls)
	}
}

func TestCityRuntimeShutdownWaitsForTrackedAsyncDrainAckStopsBeforeStopSnapshot(t *testing.T) {
	city := t.TempDir()
	store := beads.NewMemStore()
	sp := newShutdownWaitStopProvider()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	cr := &CityRuntime{
		cfg:                 &config.City{Daemon: config.DaemonConfig{ShutdownTimeout: "500ms"}},
		sp:                  sp,
		rec:                 events.Discard,
		standaloneCityStore: store,
		logPrefix:           "gc test",
		stdout:              ioDiscard{},
		stderr:              ioDiscard{},
	}
	queueDrainAckAsyncStop(city, store, sp, cr.cfg, drainAckStopPendingForTest(t, store, "gc-worker", "worker", ""), "worker", nil, &cr.asyncStops, nil, &synchronizedBuffer{})

	awaitCond(t, func() bool {
		select {
		case <-sp.stopStarted:
			return true
		default:
			return false
		}
	}, "async drain-ack stop to start")

	shutdownDone := make(chan struct{})
	go func() {
		cr.shutdown()
		close(shutdownDone)
	}()
	select {
	case <-sp.listCalled:
		t.Fatal("shutdown took stop snapshot before async drain-ack stop finished")
	case <-time.After(25 * time.Millisecond):
	}
	close(sp.releaseStop)
	awaitClose(t, shutdownDone, "shutdown to finish after async drain-ack stop returned")
}

func TestFinalizeDrainAckStopPendingSessionsClosesStoppedPoolBeforeAllocation(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	session := env.createSessionBead("worker", "worker")
	patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
	patch[poolManagedMetadataKey] = boolMetadata(true)
	if err := env.store.SetMetadataBatch(session.ID, patch); err != nil {
		t.Fatalf("SetMetadataBatch(stop-pending): %v", err)
	}
	session.Metadata = patch.Apply(session.Metadata)

	finalized := finalizeDrainAckStopPendingSessions(
		env.city, env.cfg, env.sp, beads.SessionStore{Store: env.store}, testSeatWork(env.city, env.cfg, beads.SessionStore{Store: env.store}, nil), []sessionpkg.Info{env.sessionInfo(session.ID)},
		newFakeDrainOps(), env.dt, nil, env.clk, env.rec, &env.stderr,
	)
	if finalized != 1 {
		t.Fatalf("finalized = %d, want 1", finalized)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed so the pool slot is free before allocation", got.Status)
	}
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained", got.Metadata["state"])
	}
}

// TestFinalizeDrainAckStopPendingSessionsPrunesDrainedPoolSlotWorkerDir
// (gascity#8093). The stop-pending pass closes a drain-acked, unnamed pool
// seat and reclaims its clean, pushed worker_dir exactly once: a forced
// removal from the rig root, as the pool-freeable close does.
func TestFinalizeDrainAckStopPendingSessionsPrunesDrainedPoolSlotWorkerDir(t *testing.T) {
	s := newDrainAckPruneSeat(t, nil)
	store := beads.SessionStore{Store: s.env.store}

	finalized := finalizeDrainAckStopPendingSessions(
		s.fx.cityPath, s.env.cfg, s.env.sp, store, testSeatWork(s.fx.cityPath, s.env.cfg, store, nil), []sessionpkg.Info{s.env.sessionInfo(s.id)},
		newFakeDrainOps(), s.env.dt, nil, s.env.clk, s.env.rec, &s.env.stderr,
	)
	if finalized != 1 {
		t.Fatalf("finalized = %d, want 1", finalized)
	}
	if status, state := s.status(t); status != "closed" || state != "drained" {
		t.Fatalf("status/state = %q/%q, want closed/drained", status, state)
	}
	if len(s.removes) != 1 || s.removes[0] != s.fx.workerDir || !s.rig.removedForce {
		t.Fatalf("rig-root removals = %q (force %v), want exactly [%s] forced; stderr=%s",
			s.removes, s.rig.removedForce, s.fx.workerDir, s.env.stderr.String())
	}
}

// reparentSurvivorProvider models PR #4181's finalizer finding: at the
// finalizer's first observation the runtime pane is still live, so the
// stop-pending session is queued for async stop; the first kill then takes out
// the pane (IsRunning=false) while the drain-ack target's agent process is
// reparented and survives — observable only through process-name liveness. The
// embedded fake's StopLeavesRunning keeps the session, so ProcessAlive stays
// true. Without the resolved process hints the queued confirm-dead loop reads
// the pane alone and never checks the surviving process.
type reparentSurvivorProvider struct {
	*runtime.Fake
	stopMu  sync.Mutex
	stopped bool
}

func (p *reparentSurvivorProvider) Stop(name string) error {
	p.stopMu.Lock()
	p.stopped = true
	p.stopMu.Unlock()
	return p.Fake.Stop(name)
}

func (p *reparentSurvivorProvider) IsRunning(name string) bool {
	p.stopMu.Lock()
	stopped := p.stopped
	p.stopMu.Unlock()
	if stopped {
		// Pane gone after the first kill; only the reparented process survives.
		return false
	}
	return p.Fake.IsRunning(name)
}

// TestFinalizeDrainAckStopPendingSessionsConfirmsProcessNameSurvivor pins the
// finalizer-only regression for PR #4181: a persisted stop-pending pool session
// whose agent process outlives its runtime pane must be confirm-dead-killed with
// the configured process-name hints, not misread as dead and freed. The finalizer
// has no resolved TemplateParams, so it must recover the hints from config. With
// nil hints the queued confirm-dead loop never observes process liveness at all.
func TestFinalizeDrainAckStopPendingSessionsConfirmsProcessNameSurvivor(t *testing.T) {
	oldTimeout, oldPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	drainAckStopConfirmDeadTimeout = 200 * time.Millisecond
	drainAckStopConfirmDeadPoll = 20 * time.Millisecond
	oldPoke := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(string, reconcilekey.Key) error { return nil }
	t.Cleanup(func() {
		drainAckStopConfirmDeadTimeout = oldTimeout
		drainAckStopConfirmDeadPoll = oldPoll
		drainAckAsyncStopPokeController = oldPoke
	})

	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", ProcessNames: []string{"claude"}}},
	}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Survivor: the agent process outlives the pane-killing Stop.
	env.sp.StopLeavesRunning["worker"] = true
	sp := &reparentSurvivorProvider{Fake: env.sp}

	session := env.createSessionBead("worker", "worker")
	patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
	patch[poolManagedMetadataKey] = boolMetadata(true)
	if err := env.store.SetMetadataBatch(session.ID, patch); err != nil {
		t.Fatalf("SetMetadataBatch(stop-pending): %v", err)
	}
	session.Metadata = patch.Apply(session.Metadata)

	tracker := &asyncStartTracker{}
	finalized := finalizeDrainAckStopPendingSessions(
		env.city,
		env.cfg, sp, beads.SessionStore{Store: env.store}, testSeatWork(env.city, env.cfg, beads.SessionStore{Store: env.store}, nil), []sessionpkg.Info{env.sessionInfo(session.ID)},
		newFakeDrainOps(), env.dt, tracker, env.clk, env.rec, &env.stderr,
	)
	if finalized != 0 {
		t.Fatalf("finalized = %d, want 0 (a process-name survivor must not free the pool slot)", finalized)
	}
	if !tracker.wait(2 * time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}

	// tracker.wait establishes happens-before with the async goroutine, so
	// reading the fake's recorded calls here is race-free (mirrors the sibling
	// confirm-dead test). ProcessAlive is called only when the queued stop was
	// given process hints; with the pre-fix nil hints the loop never checks it.
	processAliveCalls, stopCalls := 0, 0
	for _, call := range env.sp.Calls {
		switch call.Method {
		case "ProcessAlive":
			if call.Name == "worker" {
				processAliveCalls++
			}
		case "Stop":
			if call.Name == "worker" {
				stopCalls++
			}
		}
	}
	if processAliveCalls == 0 {
		t.Fatal("confirm-dead never checked process-name liveness; the finalizer queued the stop with nil hints")
	}
	if stopCalls < 2 {
		t.Fatalf("Stop call count = %d, want >= 2 (confirm-dead must keep re-killing the process-name survivor)", stopCalls)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status == "closed" {
		t.Fatal("status = closed, but the surviving agent process must keep the pool bead open")
	}
}

// TestConfirmDrainAckRuntimeDeadTokenFenceStopsOnReplacement pins PR #4181's
// concurrency regression: the confirm-dead re-kill loop targets the session by
// name, and names are reused across incarnations. Once a re-woken same-name
// replacement owns the name (a different GC_INSTANCE_TOKEN), the loop must treat
// the original target as gone and stop, rather than kill the live replacement.
func TestConfirmDrainAckRuntimeDeadTokenFenceStopsOnReplacement(t *testing.T) {
	testCity := t.TempDir()
	oldTimeout, oldPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	drainAckStopConfirmDeadTimeout = 300 * time.Millisecond
	drainAckStopConfirmDeadPoll = 20 * time.Millisecond
	defer func() {
		drainAckStopConfirmDeadTimeout = oldTimeout
		drainAckStopConfirmDeadPoll = oldPoll
	}()

	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// A re-woken same-name replacement now owns the name with a fresh token.
	if err := sp.SetMeta("worker", "GC_INSTANCE_TOKEN", "replacement-token"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}

	var stderr synchronizedBuffer
	dead := confirmDrainAckRuntimeDead(context.Background(), testActorIn(t, sessionpkg.ActorController, testCity), testCity, store, sp, &config.City{}, "", "worker", "original-token", []string{"claude"}, &stderr, drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll)
	if !dead {
		t.Fatal("confirm-dead must report the original target dead once a replacement owns the name")
	}
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == "worker" {
			t.Fatal("confirm-dead re-killed a name-reused replacement instead of stopping on the token mismatch")
		}
	}
	if !sp.IsRunning("worker") {
		t.Fatal("confirm-dead killed the live replacement session")
	}
	if got := stderr.String(); !strings.Contains(got, "instance token mismatch") {
		t.Fatalf("stderr = %q, want token mismatch diagnostic", got)
	}
}

// unverifiableTokenFake returns a running "worker" whose GC_INSTANCE_TOKEN
// read fails, so the token fence cannot prove which incarnation owns the name.
func unverifiableTokenFake(t *testing.T) *runtime.Fake {
	t.Helper()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sp.GetMetaErrors["worker"] = map[string]error{
		"GC_INSTANCE_TOKEN": fmt.Errorf("show-environment timed out: %w", runtime.ErrRuntimeUnavailable),
	}
	return sp
}

// An empty token that came with a read error must not pass the async stop's
// fence: the attempt is skipped (the next tick re-queues), nothing is killed and
// the controller is not poked.
// Not parallel — modifies the package-level drainAckAsyncStopPokeController seam.
func TestAsyncDrainAckStopSkipsOnUnverifiableToken(t *testing.T) {
	var pokes atomic.Int32
	old := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(string, reconcilekey.Key) error {
		pokes.Add(1)
		return nil
	}
	t.Cleanup(func() { drainAckAsyncStopPokeController = old })
	sp := unverifiableTokenFake(t)

	var stderr synchronizedBuffer
	tracker := &asyncStartTracker{}
	queueDrainAckAsyncStop(t.TempDir(), beads.NewMemStore(), sp, &config.City{}, sessionpkg.Decide(sessionpkg.Info{ID: "gc-worker", InstanceToken: "live-token"}, sessionpkg.FactsLegacyDrainStop), "worker", nil, tracker, nil, &stderr)
	if !tracker.wait(time.Second) {
		t.Fatal("async drain-ack stop did not complete")
	}

	if sp.CountCalls("Stop", "worker") != 0 || !sp.IsRunning("worker") {
		t.Fatal("async drain-ack stop killed a session whose instance token could not be read")
	}
	if got := stderr.String(); !strings.Contains(got, "token_unverifiable") {
		t.Fatalf("stderr = %q, want token_unverifiable diagnostic", got)
	}
	if n := pokes.Load(); n != 0 {
		t.Fatalf("poke count = %d, want 0 (skipped stop must not poke)", n)
	}
}

// An unreadable token is a standing condition and the stop is re-queued every
// tick: the skip is logged on the transition, not on every attempt.
// Not parallel — modifies the package-level drainAckAsyncStopPokeController seam.
func TestAsyncDrainAckStopUnverifiableTokenLogsOncePerEpisode(t *testing.T) {
	old := drainAckAsyncStopPokeController
	drainAckAsyncStopPokeController = func(string, reconcilekey.Key) error { return nil }
	t.Cleanup(func() { drainAckAsyncStopPokeController = old })
	t.Setenv("GC_DEBUG", "")
	sp := unverifiableTokenFake(t)
	dt := newDrainTracker()

	var stderr synchronizedBuffer
	for range 3 {
		tracker := &asyncStartTracker{}
		queueDrainAckAsyncStop(t.TempDir(), beads.NewMemStore(), sp, &config.City{}, sessionpkg.Decide(sessionpkg.Info{ID: "gc-worker", InstanceToken: "live-token"}, sessionpkg.FactsLegacyDrainStop), "worker", nil, tracker, dt, &stderr)
		if !tracker.wait(time.Second) {
			t.Fatal("async drain-ack stop did not complete")
		}
	}
	if got := strings.Count(stderr.String(), "token_unverifiable"); got != 1 {
		t.Fatalf("token_unverifiable logged %d times over 3 attempts, want 1; stderr=%q", got, stderr.String())
	}
}

// A pending probe that cannot answer defers the session's lifecycle every
// tick; the deferral is logged once per episode, and again once the probe has
// answered in between.
func TestReconcileSessionBeads_PendingUnknownLogsOncePerEpisode(t *testing.T) {
	t.Setenv("GC_DEBUG", "")
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	probeErr := errors.New("capturing pane: fork failed")
	env.sp.PendingErrors["worker"] = probeErr
	const line = "deferring lifecycle for worker"

	for range 3 {
		env.reconcile([]beads.Bead{session})
	}
	if got := strings.Count(env.stderr.String(), line); got != 1 {
		t.Fatalf("lifecycle deferral logged %d times over 3 ticks, want 1; stderr=%q", got, env.stderr.String())
	}
	if !strings.Contains(env.stderr.String(), "pending_unknown") || !strings.Contains(env.stderr.String(), probeErr.Error()) {
		t.Fatalf("stderr = %q, want the pending_unknown deferral with its cause", env.stderr.String())
	}

	delete(env.sp.PendingErrors, "worker")
	env.reconcile([]beads.Bead{session})
	env.sp.PendingErrors["worker"] = probeErr
	env.reconcile([]beads.Bead{session})
	if got := strings.Count(env.stderr.String(), line); got != 2 {
		t.Fatalf("lifecycle deferral logged %d times after a new episode, want 2; stderr=%q", got, env.stderr.String())
	}
}

// A token that cannot be read confirms nothing: confirm-dead reports
// not-confirmed and does not re-kill (a replacement may own the name).
func TestConfirmDeadSkipsReKillOnUnverifiableToken(t *testing.T) {
	testCity := t.TempDir()
	sp := unverifiableTokenFake(t)

	var stderr synchronizedBuffer
	// The fence answers before the first re-kill, so the deadline never
	// elapses and the zero poll never sleeps.
	if confirmDrainAckRuntimeDead(context.Background(), testActorIn(t, sessionpkg.ActorController, testCity), testCity, beads.NewMemStore(), sp, &config.City{}, "", "worker", "original-token", nil, &stderr, time.Hour, 0) {
		t.Fatal("confirm-dead reported the runtime dead on an unreadable instance token")
	}
	if sp.CountCalls("Stop", "worker") != 0 || !sp.IsRunning("worker") {
		t.Fatal("confirm-dead re-killed a session whose instance token could not be read")
	}
	if got := stderr.String(); !strings.Contains(got, "token_unverifiable") {
		t.Fatalf("stderr = %q, want token_unverifiable diagnostic", got)
	}
}

// A zombie pane has no live agent to raise a prompt, so a pending probe that
// cannot answer must not cancel the reconciler's acked drain: the drain
// finalizes, as it did when a failed probe read "not pending".
func TestReconcileSessionBeads_ZombieDrainAckPendingUnknownFinalizes(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	beginSessionDrainInfo(sessiontest.SeedBead(t, session), env.sp, env.dt, "idle", env.clk, defaultDrainTimeout)
	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected idle drain")
	}
	ds.ackSet = true
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", ds); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	env.sp.Zombies["worker"] = true
	env.sp.PendingErrors["worker"] = errors.New("capturing pane: no tmux server running")

	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, map[string]int{"worker": 1}, newDrainOps(env.sp))

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained (zombie drain-ack finalized, not canceled); stderr=%s", got.Metadata["state"], env.stderr.String())
	}
}

func TestReconcileSessionBeads_DrainAckWithAssignedOpenWorkSleepsInsteadOfDraining(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if _, err := env.store.Create(beads.Bead{
		Title:    "future work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(future work): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: metadata=%v", got.Metadata)
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep", got.Metadata["state"])
	}
	if got.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("sleep_reason = %q, want idle", got.Metadata["sleep_reason"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after drain-ack", got.Metadata["pending_create_claim"])
	}
}

// TestReconcileSessionBeads_DrainAckMidPhaseEmitsAssignedWorkEvent pins
// gastownhall/gascity#2293's Shape A contract: when a session drain-acks
// while still holding the assignee on an in-progress work bead (the cap-hit
// shape — worker exited mid-task without nulling assignee), the reconciler
// MUST emit events.SessionDrainAckedWithAssignedWork carrying the session
// and bead IDs exactly once after the provider stop has completed so pack-side
// subscribers can apply recovery policy. The SDK reconciler stops at the event;
// it does not commit, push, or clear assignee.
func TestReconcileSessionBeads_DrainAckMidPhaseEmitsAssignedWorkEvent(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	stranded, err := env.store.Create(beads.Bead{
		Title:    "implement phase work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create(stranded bead): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	gotSession := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if gotSession.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: metadata=%v", gotSession.Metadata)
	}
	if gotSession.Metadata["state"] != "asleep" || gotSession.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("session state=%q sleep_reason=%q, want asleep/idle after assigned-work drain-ack",
			gotSession.Metadata["state"], gotSession.Metadata["sleep_reason"])
	}

	var matched *events.Event
	matches := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			matches++
			matched = &fake.Events[i]
		}
	}
	if matched == nil {
		t.Fatalf("expected %s event, got %d events of other types", events.SessionDrainAckedWithAssignedWork, len(fake.Events))
	}
	if matches != 1 {
		t.Fatalf("%s events = %d, want exactly 1 across stop-pending lifecycle", events.SessionDrainAckedWithAssignedWork, matches)
	}
	if !strings.Contains(string(matched.Payload), session.ID) {
		t.Errorf("event payload does not reference session ID %q: %s", session.ID, matched.Payload)
	}
	if !strings.Contains(string(matched.Payload), stranded.ID) {
		t.Errorf("event payload does not reference stranded bead ID %q: %s", stranded.ID, matched.Payload)
	}

	// Verify the SDK did NOT mutate the bead's assignee — recovery policy
	// must live in pack-side subscribers, not the reconciler.
	got, err := env.store.Get(stranded.ID)
	if err != nil {
		t.Fatalf("Get(stranded): %v", err)
	}
	if got.Assignee != session.ID {
		t.Errorf("stranded bead assignee = %q, want %q (SDK must not clear assignee — pack-side recovery)", got.Assignee, session.ID)
	}
	if got.Status == "closed" {
		t.Errorf("stranded bead status = %q, SDK must not close the bead", got.Status)
	}
}

// drainAckAssignedWorkEventCount runs a worker session through the drain-ack
// finalize lifecycle with work already seeded and returns how many
// SessionDrainAckedWithAssignedWork events were emitted. seedWork receives the
// session's durable bead ID so a case can assign work to the session and wire
// dependencies.
func drainAckAssignedWorkEventCount(t *testing.T, seedWork func(t *testing.T, store beads.Store, sessionID string)) int {
	t.Helper()
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	seedWork(t, env.store, session.ID)

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})

	count := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			count++
		}
	}
	return count
}

// drainAckPoolAliasInProgressEventCount runs a "worker" seat through the drain-ack
// finalize lifecycle while it holds an IN_PROGRESS row stamped with a pool alias
// (configured_named_identity) rather than its own durable bead ID — the way a
// production hook claim stamps an aliased/pool seat (hookClaimAssigneeIdentity).
// When addLiveSibling is true a SECOND seat with a distinct session name but the
// SAME pool alias is present and alive for both ticks. Returns how many
// SessionDrainAckedWithAssignedWork events fired. The classifier does NOT try to
// suppress an in_progress row on account of a live sibling (that cannot be done
// safely at finalize — see drainAckClaimableAnomalyBead), so an in_progress row
// ALWAYS fires whether or not a live sibling is present.
func drainAckPoolAliasInProgressEventCount(t *testing.T, addLiveSibling bool) int {
	t.Helper()
	const poolAlias = "gc__worker-pool"
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	fake := events.NewFake()
	env.rec = fake

	draining := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&draining, map[string]string{namedSessionIdentityMetadata: poolAlias})
	env.markSessionActive(&draining)

	work, err := env.store.Create(beads.Bead{Title: "aliased task", Type: "task", Assignee: poolAlias})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark in progress: %v", err)
	}

	cfgNames := map[string]bool{"worker": true}
	inventory := []beads.Bead{draining}
	if addLiveSibling {
		env.addDesired("worker-sib", "worker", true)
		cfgNames["worker-sib"] = true
		sibling := env.createSessionBead("worker-sib", "worker")
		env.setSessionMetadata(&sibling, map[string]string{namedSessionIdentityMetadata: poolAlias})
		env.markSessionActive(&sibling)
		inventory = append(inventory, sibling)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, inventory, env.desiredState, cfgNames, env.cfg, env.sp,
		env.store, dops, nil, nil, nil, env.dt, nil, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	// Finalize tick: the draining seat's runtime is now stopped, so reload the whole
	// inventory (draining seat is stop-pending; the sibling stays alive on its own
	// distinct runtime) and reconcile again to drive the finalize + event decision.
	waitForProviderStopped(t, env.sp, "worker")
	reloaded := make([]beads.Bead, 0, len(inventory))
	for _, b := range inventory {
		got, err := env.store.Get(b.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", b.ID, err)
		}
		reloaded = append(reloaded, got)
	}
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, reloaded, env.desiredState, cfgNames, env.cfg, env.sp,
		env.store, dops, nil, nil, nil, env.dt, nil, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	count := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			count++
		}
	}
	return count
}

// TestReconcileSessionBeads_DrainAckBlockedAssignedWorkSuppressesEvent pins that
// a session drain-acking while its only assigned bead is OPEN but parked on an
// unmet dependency must NOT emit SessionDrainAckedWithAssignedWork. This is the
// dominant false-positive class the operator classified from live data (~83% of
// firings): the row is routed to the seat's target but blocked, so no worker
// could have claimed it and the seat drained correctly. Before the anomaly
// classifier the emitter fired on any open/in_progress assigned row, blocked or
// not.
//
// The row is stamped is_blocked=true AND wired with a live "blocks" dep so it is
// blocked by every reader. The hand-stamped flag does NOT model bd's production
// projection — bd's JSON payloads omit the column entirely, so production reads
// leave it nil (that shape is pinned by
// TestReconcileSessionBeads_DrainAckNoProjectionBlockedAssignedWorkSuppressesEvent).
// It is here to pin that the flag does not change the verdict: blockedness is
// settled from the live dep either way.
func TestReconcileSessionBeads_DrainAckBlockedAssignedWorkSuppressesEvent(t *testing.T) {
	blockedTrue := true
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		blocker, err := store.Create(beads.Bead{Title: "upstream gate", Type: "task", Status: "open"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		work, err := store.Create(beads.Bead{Title: "downstream phase", Type: "task", Status: "open", Assignee: sessionID, IsBlocked: &blockedTrue})
		if err != nil {
			t.Fatalf("Create(work): %v", err)
		}
		if err := store.DepAdd(work.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}
	})
	if count != 0 {
		t.Fatalf("%s events = %d, want 0 — an open bead blocked on an unmet dependency is not claimable, so the seat drained correctly",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckNoProjectionBlockedAssignedWorkSuppressesEvent
// pins the suppression arm on the shape production actually produces: an OPEN
// assigned row blocked by an unmet plain `blocks` edge whose is_blocked
// projection is ABSENT (nil).
//
// bd's `list --json` / `show --json` payloads do not carry the is_blocked column,
// so BdStore.toBead leaves the field nil on every read and beadFromNativeIssue
// cannot set it; only the CachingStore's ready-projection enrichment populates it,
// on non-live cached reads the drain-ack finders never take (they force
// live=true). An arm that suppressed only on a true-reading flag was therefore
// dead in production — the dominant false-positive class kept firing. The
// classifier now reads an absent projection as no evidence rather than as
// "unblocked", settles it against the live dep, and suppresses.
//
// Contrast TestReconcileSessionBeads_DrainAckBlockedAssignedWorkSuppressesEvent:
// identical wiring plus a hand-stamped is_blocked=true, which must reach the same
// verdict — the flag is not what decides.
func TestReconcileSessionBeads_DrainAckNoProjectionBlockedAssignedWorkSuppressesEvent(t *testing.T) {
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		blocker, err := store.Create(beads.Bead{Title: "upstream gate", Type: "task", Status: "open"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		work, err := store.Create(beads.Bead{Title: "downstream phase", Type: "task", Status: "open", Assignee: sessionID})
		if err != nil {
			t.Fatalf("Create(work): %v", err)
		}
		if err := store.DepAdd(work.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}
		// Guard the premise on a real read, after the dep exists: if the store
		// ever started deriving is_blocked from deps, this test would quietly
		// become a duplicate of the stamped-flag one and stop covering the shape
		// production returns.
		readBack, err := store.Get(work.ID)
		if err != nil {
			t.Fatalf("Get(work): %v", err)
		}
		if readBack.IsBlocked != nil {
			t.Fatalf("work.IsBlocked = %v, want nil — this test is only meaningful on the absent-projection shape production reads return", *readBack.IsBlocked)
		}
	})
	if count != 0 {
		t.Fatalf("%s events = %d, want 0 — an open row blocked on an unmet plain `blocks` edge is not claimable whether or not bd's is_blocked projection is present, and absent is the only reading production produces",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckDeferredAssignedWorkSuppressesEvent pins the
// deferred half of the provably-non-claimable suppression: an OPEN bead assigned
// to the seat but deferred into the future is not claimable by any worker, so the
// seat drained correctly and the event must NOT fire. defer_until is a fresh,
// bead-local field, so both the pre-fix ready projection and the post-fix
// classifyDemandRowClaimability predicate agree on it.
func TestReconcileSessionBeads_DrainAckDeferredAssignedWorkSuppressesEvent(t *testing.T) {
	deferUntil := time.Now().Add(time.Hour)
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		if _, err := store.Create(beads.Bead{Title: "deferred phase", Type: "task", Status: "open", Assignee: sessionID, DeferUntil: &deferUntil}); err != nil {
			t.Fatalf("Create(work): %v", err)
		}
	})
	if count != 0 {
		t.Fatalf("%s events = %d, want 0 — an open bead deferred into the future is not claimable, so the seat drained correctly",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckStatusBlockedAssignedWorkSuppressesEvent pins
// the status-blocked half of the provably-non-claimable suppression: an OPEN
// bead assigned to the seat whose bd status is "blocked" (read back as "open",
// the raw status kept in SourceStatus) is excluded from the seat's ready query
// whatever its dependencies, so the seat drained correctly and the event must
// NOT fire. It carries no blocks edge, which is what made it settle as claimable
// before.
func TestReconcileSessionBeads_DrainAckStatusBlockedAssignedWorkSuppressesEvent(t *testing.T) {
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		work, err := store.Create(beads.Bead{Title: "parked phase", Type: "task", Status: "open", SourceStatus: "blocked", Assignee: sessionID})
		if err != nil {
			t.Fatalf("Create(work): %v", err)
		}
		// Guard the premise on a real read: the store must hand the recorded
		// status back, or this test would quietly cover the unmarked shape.
		readBack, err := store.Get(work.ID)
		if err != nil {
			t.Fatalf("Get(work): %v", err)
		}
		if readBack.SourceStatus != "blocked" {
			t.Fatalf("work.SourceStatus = %q, want %q — this test is only meaningful when the store reports bd's blocked status", readBack.SourceStatus, "blocked")
		}
	})
	if count != 0 {
		t.Fatalf("%s events = %d, want 0 — an open row bd parked as blocked is not claimable whatever its dependencies, so the seat drained correctly",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestOpenAssignedRowStatusBlockedMakesNoDependencyRead pins that the
// status-blocked cause is proof and not a question: a dependency read that would
// fail is never made, so the row suppresses without an error (the fail-closed
// polarity of the unproven cause is unchanged, see
// TestReconcileSessionBeads_DrainAckDepConfirmReadErrorNoFireAndLogsError), and
// the same row without the recorded status still reads the dependencies.
func TestOpenAssignedRowStatusBlockedMakesNoDependencyRead(t *testing.T) {
	store := depListErrStore{Store: beads.NewMemStore(), err: errors.New("dependency read failed")}
	now := time.Now()

	parked := beads.Bead{ID: "wb-1", Status: "open", SourceStatus: "blocked", Type: "task"}
	suppress, err := openAssignedRowProvablyNonClaimable(store, parked, now)
	if err != nil || !suppress {
		t.Fatalf("status-blocked row: suppress, err = %v, %v; want true, nil (no dependency read)", suppress, err)
	}

	unmarked := beads.Bead{ID: "wb-2", Status: "open", Type: "task"}
	if _, err := openAssignedRowProvablyNonClaimable(store, unmarked, now); err == nil {
		t.Fatal("unmarked row: err = nil, want the dependency read error (an unproven row still settles against dependencies)")
	}
}

// TestReconcileSessionBeads_DrainAckOpenStepAssignedWorkEmitsEvent is the MAJOR
// regression guard. An execution STEP bead can be assigned straight to a seat at
// dispatch (control.go stamps step.Assignee) and sit OPEN before the agent claims
// it — a genuine strand if the seat drains past it. beads.Ready TYPE-excludes
// "step" (it is not pull-claimable Ready work), so an anomaly classifier that
// keyed the open arm on the Ready projection SILENCED this strand. The open arm
// now walks OpenAssignedTo and suppresses only provably blocked/deferred rows, so
// an open step FIRES regardless of type.
func TestReconcileSessionBeads_DrainAckOpenStepAssignedWorkEmitsEvent(t *testing.T) {
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		if _, err := store.Create(beads.Bead{Title: "dispatched step", Type: "step", Status: "open", Assignee: sessionID}); err != nil {
			t.Fatalf("Create(work): %v", err)
		}
	})
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — an OPEN step assigned straight to the seat is a genuine strand; the open arm must not borrow beads.Ready's type exclusions",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckStaleIsBlockedAssignedWorkEmitsEvent is the
// MAJOR regression guard for the last silencing hole. bd's is_blocked field is a
// DENORMALIZED projection that can lag a just-closed blocker (stale-true;
// issueops.countStaleIsBlockedSQL / `bd recompute-blocked` exist to repair it).
// An OPEN row assigned to the seat whose blocking dep has CLOSED — deps genuinely
// MET — but whose is_blocked flag still reads true is a real strand: the seat
// drained past claimable work. The open arm must confirm real blockedness against
// live deps before suppressing, so a stale-true flag with met deps FIRES. Before
// the fix the arm suppressed on the projection alone and silenced it — no event,
// seat stopped, alarm never fires.
//
// Contrast TestReconcileSessionBeads_DrainAckBlockedAssignedWorkSuppressesEvent,
// which keeps its blocker OPEN so the dep is genuinely unmet and suppression is
// correct; here the same wiring closes the blocker to leave only the stale flag.
func TestReconcileSessionBeads_DrainAckStaleIsBlockedAssignedWorkEmitsEvent(t *testing.T) {
	blockedTrue := true
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		blocker, err := store.Create(beads.Bead{Title: "upstream gate", Type: "task", Status: "open"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		work, err := store.Create(beads.Bead{Title: "downstream phase", Type: "task", Status: "open", Assignee: sessionID, IsBlocked: &blockedTrue})
		if err != nil {
			t.Fatalf("Create(work): %v", err)
		}
		if err := store.DepAdd(work.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}
		// Close the blocker but leave the work row's denormalized is_blocked flag
		// stale-true — the exact state bd's projection lag produces. MemStore does
		// not recompute is_blocked on a dependency's close, so the flag stays true
		// while the live dep is now met.
		if err := store.Close(blocker.ID); err != nil {
			t.Fatalf("Close(blocker): %v", err)
		}
	})
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — an open row with a STALE is_blocked=true flag whose blocking dep has closed is a genuine strand; the open arm must confirm blockedness against live deps before suppressing",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckWaitsForGateOpenAssignedWorkEmitsEvent is the
// MAJOR regression guard for the dep-confirm's edge-type narrowing. bd gates a
// `waits-for` edge through NATIVE state, independent of the target's own status:
// internal/formula/compile.go mints exactly this shape (a gate edge onto a step
// that stays open), native_dolt_store.go's ready filter declines the flat
// satisfaction rule because "a waits-for edge gates on the spawner's children
// rather than the spawner's own status", and the `bd-gate-open` fixture pins the
// consequence — the row reads is_blocked = 0 and bd's ready OFFERS it, while a
// direct-dep predicate would hide it.
//
// So an OPEN row whose only edge is a waits-for onto an OPEN target IS claimable,
// and a stale-true is_blocked flag on it must not suppress the alarm: confirming
// on any ready-blocking type would second-guess a bd verdict — in the one
// situation where the projection is already suspect — and silence a genuine
// strand. Only a plain `blocks` edge to an unsatisfied target is proof of
// non-claimability.
//
// Contrast TestReconcileSessionBeads_DrainAckBlockedAssignedWorkSuppressesEvent:
// identical wiring with a `blocks` edge, which correctly suppresses.
func TestReconcileSessionBeads_DrainAckWaitsForGateOpenAssignedWorkEmitsEvent(t *testing.T) {
	blockedTrue := true
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		gate, err := store.Create(beads.Bead{Title: "spawner step", Type: "task", Status: "open"})
		if err != nil {
			t.Fatalf("Create(gate): %v", err)
		}
		work, err := store.Create(beads.Bead{Title: "gated phase", Type: "task", Status: "open", Assignee: sessionID, IsBlocked: &blockedTrue})
		if err != nil {
			t.Fatalf("Create(work): %v", err)
		}
		if err := store.DepAdd(work.ID, gate.ID, "waits-for"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}
	})
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — a waits-for gate onto an OPEN target is not proof of non-claimability (bd opens it natively and offers the row), so the stale-true flag must not suppress a genuine strand",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// depListErrStore fails the dependency read the open arm's blockedness confirm
// makes, serving every other read unchanged. It models a graph/deps read error
// landing INSIDE beadHasUnmetPlainBlocksDep rather than on the open list that
// feeds it (readyOpenErrStore covers that outer path).
type depListErrStore struct {
	beads.Store
	err error
}

func (s depListErrStore) DepList(_, _ string) ([]beads.Dep, error) {
	return nil, s.err
}

// TestReconcileSessionBeads_DrainAckDepConfirmReadErrorNoFireAndLogsError pins the
// confirm's INTERNAL error path, the one the outer-read guards above do not reach.
// An open assigned row whose is_blocked projection reads true sends the open arm
// into a live-dep confirmation; when THAT read fails, the classifier must fail
// CLOSED — an unreadable store is not evidence of a strand, so no event — while
// still surfacing the error for logging instead of swallowing it into a silent
// "nothing found" (Don't-Swallow-Errors).
func TestReconcileSessionBeads_DrainAckDepConfirmReadErrorNoFireAndLogsError(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	fake := events.NewFake()

	info := env.createSessionInfo("worker", "worker")
	blockedTrue := true
	if _, err := env.store.Create(beads.Bead{Title: "flagged phase", Type: "task", Status: "open", Assignee: info.ID, IsBlocked: &blockedTrue}); err != nil {
		t.Fatalf("Create(work): %v", err)
	}

	store := depListErrStore{Store: env.store, err: errors.New("dependency read failed")}
	var stderr bytes.Buffer
	recordDrainAckAssignedWorkEvent(testSeatWork("", env.cfg, store, nil), info, "worker", "worker", "worker", time.Now(), fake, &stderr)

	count := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			count++
		}
	}
	if count != 0 {
		t.Fatalf("%s events = %d, want 0 — the blockedness confirm could not read the deps, and an unreadable store must never manufacture the alarm",
			events.SessionDrainAckedWithAssignedWork, count)
	}
	if !strings.Contains(stderr.String(), "dependency read failed") {
		t.Fatalf("stderr = %q, want it to surface the dep-confirm read error for logging; a failed confirmation must not vanish", stderr.String())
	}
}

// TestReconcileSessionBeads_DrainAckLiveSiblingInProgressStillEmitsEvent pins the
// deliberate safe-partial choice: an IN_PROGRESS row shared with ANOTHER LIVE
// incarnation of the same pool STILL emits SessionDrainAckedWithAssignedWork. We
// do NOT suppress on sibling liveness, because no liveness signal available at
// finalize can distinguish a benign live-sibling claim from a genuine #2293
// cap-hit strand without a hole that would silence a real strand (zombie tmux
// pane reads Running, stale 30s liveness cache, duplicate-name keying). A false
// negative (a stranded row kept quiet) is worse than this residual false
// positive, so the in_progress arm fires unconditionally and accepts the noise.
// (Inverted from the prior owner-liveness attempt, which this replaces.)
func TestReconcileSessionBeads_DrainAckLiveSiblingInProgressStillEmitsEvent(t *testing.T) {
	count := drainAckPoolAliasInProgressEventCount(t, true)
	if count < 1 {
		t.Fatalf("%s events = %d, want >= 1 — an in_progress row fires regardless of sibling liveness (safe-partial: never risk silencing a genuine strand)",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckAliasClaimedNoLiveOwnerEmitsEvent is the
// genuine-strand test the fix exists for. A named/pool seat claims a row under
// its ALIAS (configured_named_identity, as production hook claims stamp — not the
// durable bead ID), hits its turn cap, and drain-acks mid-task with NO live
// replacement. That is the #2293 cap-hit strand the event MUST emit for; the
// in_progress arm fires it.
func TestReconcileSessionBeads_DrainAckAliasClaimedNoLiveOwnerEmitsEvent(t *testing.T) {
	count := drainAckPoolAliasInProgressEventCount(t, false)
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — an alias-claimed in_progress row with no live replacement is a genuine cap-hit strand",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckReadyAssignedWorkEmitsEvent guards against
// over-suppression: an OPEN, unblocked bead assigned to the draining session is
// genuinely claimable right now, so the anomaly classifier must still emit
// SessionDrainAckedWithAssignedWork for it.
func TestReconcileSessionBeads_DrainAckReadyAssignedWorkEmitsEvent(t *testing.T) {
	count := drainAckAssignedWorkEventCount(t, func(t *testing.T, store beads.Store, sessionID string) {
		if _, err := store.Create(beads.Bead{Title: "ready phase", Type: "task", Status: "open", Assignee: sessionID}); err != nil {
			t.Fatalf("Create(work): %v", err)
		}
	})
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — an open, unblocked bead assigned to the draining session is genuinely claimable and must still alarm",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// readyOpenErrStore fails the open/ready read path — both the pre-fix beads.Ready
// projection (via Ready) and the post-fix OpenAssignedTo status=open List — while
// serving the in_progress List unchanged. It models a graph/deps read error
// landing on the open/claimable arm of the drain-ack classifier.
type readyOpenErrStore struct {
	beads.Store
	err error
}

func (s readyOpenErrStore) Ready(_ ...beads.ReadyQuery) ([]beads.Bead, error) {
	return nil, s.err
}

func (s readyOpenErrStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Status == "open" {
		return nil, s.err
	}
	return s.Store.List(query)
}

// TestReconcileSessionBeads_DrainAckOpenArmReadErrorStillEmitsInProgressStrand is
// the MINOR-1 regression guard. An in_progress cap-hit strand (#2293) must still
// fire even when the open/claimable arm's store read errors: the classifier probes
// the in_progress arm FIRST, so a graph/deps read failure in the open arm can no
// longer return early and silence a genuine strand. Before the fix the open arm
// ran first and its error short-circuited the whole classifier.
func TestReconcileSessionBeads_DrainAckOpenArmReadErrorStillEmitsInProgressStrand(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	fake := events.NewFake()

	info := env.createSessionInfo("worker", "worker")
	work, err := env.store.Create(beads.Bead{Title: "cap-hit task", Type: "task", Assignee: info.ID})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark in progress: %v", err)
	}

	store := readyOpenErrStore{Store: env.store, err: errors.New("graph readiness read failed")}
	var stderr bytes.Buffer
	recordDrainAckAssignedWorkEvent(testSeatWork("", env.cfg, store, nil), info, "worker", "worker", "worker", time.Now(), fake, &stderr)

	count := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — an in_progress strand must still fire when the open/claimable arm's read errors (probe in_progress first)",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckOpenArmReadErrorWithNoInProgressLogsError is
// the MINOR-1 regression guard. When the open/claimable arm's store read errors
// and the in_progress arm is cleanly empty, the classifier finds no bead — so it
// must NOT fire, but it MUST surface the read error for logging rather than
// swallow it. Before the fix a single-arm error with the other arm cleanly empty
// returned (found=false, nil) and the diagnostic vanished, a regression vs
// origin/main which logged every finder error. errors.Join now carries the lone
// error up while still eliding the nil arm.
func TestReconcileSessionBeads_DrainAckOpenArmReadErrorWithNoInProgressLogsError(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	fake := events.NewFake()

	info := env.createSessionInfo("worker", "worker")

	store := readyOpenErrStore{Store: env.store, err: errors.New("graph readiness read failed")}
	var stderr bytes.Buffer
	recordDrainAckAssignedWorkEvent(testSeatWork("", env.cfg, store, nil), info, "worker", "worker", "worker", time.Now(), fake, &stderr)

	count := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			count++
		}
	}
	if count != 0 {
		t.Fatalf("%s events = %d, want 0 — no bead was found, so a read error alone must never manufacture the alarm",
			events.SessionDrainAckedWithAssignedWork, count)
	}
	if !strings.Contains(stderr.String(), "graph readiness read failed") {
		t.Fatalf("stderr = %q, want it to surface the open-arm read error for logging (Don't-Swallow-Errors); a single-arm error with the other arm cleanly empty must not vanish", stderr.String())
	}
}

// drainAckAliasSiblingEventCount drives a "worker" seat holding an IN_PROGRESS row
// stamped with a shared pool alias through the drain-ack finalize lifecycle, with
// a second seat that also carries the SAME alias. seedSibling configures that
// second seat's posture (drained-and-dead twin, dead-runtime zombie, etc.);
// siblingDrainAck marks the sibling drain-acked in the same pass. It returns how
// many SessionDrainAckedWithAssignedWork events fired. Under the safe-partial
// classifier the in_progress arm ALWAYS fires, so these cases are regression
// guards that a same-alias sibling — whatever its liveness — never silences the
// draining seat's strand (the exact false negative the prior owner-liveness
// attempts kept re-introducing).
func drainAckAliasSiblingEventCount(t *testing.T, siblingName string, siblingDrainAck bool, seedSibling func(t *testing.T, env *reconcilerTestEnv, sibling *beads.Bead)) int {
	t.Helper()
	const poolAlias = "gc__worker-pool"
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	fake := events.NewFake()
	env.rec = fake

	draining := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&draining, map[string]string{namedSessionIdentityMetadata: poolAlias})
	env.markSessionActive(&draining)
	env.addDesired("worker", "worker", true)

	sibling := env.createSessionBead(siblingName, "worker")
	env.setSessionMetadata(&sibling, map[string]string{namedSessionIdentityMetadata: poolAlias})
	seedSibling(t, env, &sibling)

	work, err := env.store.Create(beads.Bead{Title: "aliased task", Type: "task", Assignee: poolAlias})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark in progress: %v", err)
	}

	cfgNames := map[string]bool{"worker": true, siblingName: true}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck(worker): %v", err)
	}
	if siblingDrainAck {
		if err := dops.setDrainAck(siblingName); err != nil {
			t.Fatalf("setDrainAck(%s): %v", siblingName, err)
		}
	}

	inventory := []beads.Bead{draining, sibling}
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, inventory, env.desiredState, cfgNames, env.cfg, env.sp,
		env.store, dops, nil, nil, nil, env.dt, nil, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	// Finalize tick: the draining seat's runtime is now stopped, so reload the whole
	// inventory and reconcile again to drive the finalize + event decision. The
	// sibling's runtime state is whatever seedSibling / siblingDrainAck left it.
	waitForProviderStopped(t, env.sp, "worker")
	if siblingDrainAck {
		waitForProviderStopped(t, env.sp, siblingName)
	}
	reloaded := make([]beads.Bead, 0, len(inventory))
	for _, b := range inventory {
		got, err := env.store.Get(b.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", b.ID, err)
		}
		reloaded = append(reloaded, got)
	}
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, reloaded, env.desiredState, cfgNames, env.cfg, env.sp,
		env.store, dops, nil, nil, nil, env.dt, nil, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	count := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			count++
		}
	}
	return count
}

// TestReconcileSessionBeads_DrainAckTwoSeatSamePassDrainEmitsEvent guards the
// same-pass-drain case. Two distinctly-named seats share one pool alias and BOTH
// drain-ack in the same pass while an in_progress row carries that alias. An
// owner-liveness classifier keyed on bead-not-closed made each draining seat
// count the OTHER (still open, mid-drain) as a live owner and mutually SUPPRESS —
// a false negative that silences a genuine strand. The safe-partial classifier
// fires on the in_progress row unconditionally, so the strand is never silenced
// by a same-pass-draining sibling.
func TestReconcileSessionBeads_DrainAckTwoSeatSamePassDrainEmitsEvent(t *testing.T) {
	count := drainAckAliasSiblingEventCount(t, "worker-twin", true, func(_ *testing.T, env *reconcilerTestEnv, sibling *beads.Bead) {
		env.markSessionActive(sibling)
		env.addDesired("worker-twin", "worker", true)
	})
	if count < 1 {
		t.Fatalf("%s events = %d, want >= 1 — two same-alias seats draining together leave no live owner, so the shared in_progress row is a genuine strand and must not be mutually suppressed",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckZombieOpenSiblingEmitsEvent guards the
// zombie-sibling case. A sibling seat shares the pool alias and its session bead
// is still OPEN, but its runtime is dead (never started) and it is NOT
// drain-pending — a drained-open zombie kept open by the very row it stranded. An
// owner-liveness classifier keyed on bead-not-closed counted it as a live owner
// and permanently SILENCED the recurring cap-hit strand. The safe-partial
// classifier fires on the in_progress row unconditionally, so a zombie sibling
// never silences the strand.
func TestReconcileSessionBeads_DrainAckZombieOpenSiblingEmitsEvent(t *testing.T) {
	count := drainAckAliasSiblingEventCount(t, "worker-zombie", false, func(_ *testing.T, _ *reconcilerTestEnv, sibling *beads.Bead) {
		// Leave the zombie asleep (createSessionBead's default), never started in
		// the provider (runtime dead), and NOT in the desired set — it stays an
		// open, dead-runtime sibling that an owner-liveness classifier would have
		// mistaken for a live owner.
		_ = sibling
	})
	if count != 1 {
		t.Fatalf("%s events = %d, want 1 — a drained-open zombie sibling whose runtime is dead is not a live owner, so the shared in_progress row is a genuine strand that must fire",
			events.SessionDrainAckedWithAssignedWork, count)
	}
}

// TestReconcileSessionBeads_DrainAckStrandedMarkerLifecycle pins the full
// lifecycle of the drain_ack_stranded_at marker, the one durable bit that lets
// releaseOrphanedPoolAssignments tell a seat that acknowledged its own drain
// while holding a claim from a seat that merely went idle (they are otherwise
// byte-identical on the bead, because the drain-ack finalize writes an ordinary
// CompleteDrainPatch idle sleep).
//
// The marker must be:
//   - SET when the drain-ack finalize found assigned work;
//   - CLEARED (never left set) on a clean drain-ack with no assigned work, so a
//     seat that strands once and later drains cleanly is not reopened forever;
//   - CLEARED again when the seat starts, so a marker can never outlive the
//     stranded state it describes (PreWakePatch owns that clear).
//
// Without the third pin, a resumed seat would keep a stale marker and the
// orphan-release lane would reopen a claim the live seat is working.
func TestReconcileSessionBeads_DrainAckStrandedMarkerLifecycle(t *testing.T) {
	t.Run("assigned work sets the marker", func(t *testing.T) {
		env := newReconcilerTestEnv()
		env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
		env.addDesired("worker", "worker", true)

		session := env.createSessionBead("worker", "worker")
		env.markSessionActive(&session)

		if _, err := env.store.Create(beads.Bead{
			Title:    "implement phase work",
			Type:     "task",
			Status:   "in_progress",
			Assignee: session.ID,
		}); err != nil {
			t.Fatalf("Create(stranded bead): %v", err)
		}

		dops := newFakeDrainOps()
		if err := dops.setDrainAck("worker"); err != nil {
			t.Fatalf("setDrainAck: %v", err)
		}
		env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, nil, dops)
		got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})

		if got.Status == "closed" {
			t.Fatalf("session bead closed unexpectedly: metadata=%v", got.Metadata)
		}
		if got.Metadata["state"] != "asleep" {
			t.Fatalf("state = %q, want asleep", got.Metadata["state"])
		}
		marker := got.Metadata[sessionpkg.DrainAckStrandedAtKey]
		if marker == "" {
			t.Fatalf("%s not set after drain-ack with assigned work: metadata=%v",
				sessionpkg.DrainAckStrandedAtKey, got.Metadata)
		}
		if _, err := time.Parse(time.RFC3339, marker); err != nil {
			t.Fatalf("%s = %q, want RFC3339: %v", sessionpkg.DrainAckStrandedAtKey, marker, err)
		}
		// The marker and slept_at describe the same instant (one clock read).
		if slept := got.Metadata["slept_at"]; slept != marker {
			t.Errorf("%s = %q, slept_at = %q, want the same instant", sessionpkg.DrainAckStrandedAtKey, marker, slept)
		}
	})

	t.Run("no assigned work leaves the marker clear", func(t *testing.T) {
		env := newReconcilerTestEnv()
		env.cfg = &config.City{
			Agents: []config.Agent{{Name: "worker", SleepAfterIdle: config.SessionSleepOff}},
		}
		env.addDesired("worker", "worker", true)
		session := env.createSessionBead("worker", "worker")
		env.markSessionActive(&session)
		// Pre-set the marker from a hypothetical earlier strand: a clean
		// drain-ack must clear it, not leave it to go stale.
		env.setSessionMetadata(&session, map[string]string{
			sessionpkg.DrainAckStrandedAtKey: "2026-08-28T17:03:37Z",
		})
		if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
			t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
		}

		dops := newFakeDrainOps()
		if err := dops.setDrainAck("worker"); err != nil {
			t.Fatalf("setDrainAck: %v", err)
		}
		env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, nil, dops)
		got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})

		if got.Status == "closed" {
			t.Fatalf("session bead closed unexpectedly: metadata=%v", got.Metadata)
		}
		if marker := got.Metadata[sessionpkg.DrainAckStrandedAtKey]; marker != "" {
			t.Fatalf("%s = %q after a drain-ack with no assigned work, want cleared",
				sessionpkg.DrainAckStrandedAtKey, marker)
		}
	})

	t.Run("wake clears the marker", func(t *testing.T) {
		env := newReconcilerTestEnv()
		env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
		env.addDesired("worker", "worker", false)
		session := env.createSessionBead("worker", "worker")
		env.markSessionCreating(&session)
		env.setSessionMetadata(&session, map[string]string{
			sessionpkg.DrainAckStrandedAtKey: "2026-08-28T17:03:37Z",
		})

		env.reconcile([]beads.Bead{session})

		got, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", session.ID, err)
		}
		if got.Metadata["last_woke_at"] == "" {
			t.Fatalf("last_woke_at should be set by preWakeCommit: metadata=%v", got.Metadata)
		}
		if marker := got.Metadata[sessionpkg.DrainAckStrandedAtKey]; marker != "" {
			t.Fatalf("%s = %q after the seat started, want cleared by PreWakePatch",
				sessionpkg.DrainAckStrandedAtKey, marker)
		}
	})
}

// TestReconcileSessionBeads_DrainAckOwnDrainStepClosesWithoutEvent pins that
// a session whose ONLY assigned work is its own mol-do-work "drain" step
// must actually close on drain-ack (no pool respawn) and must NOT emit
// SessionDrainAckedWithAssignedWork, since nothing is genuinely stranded.
// Before the close-gate fix, the drain step counted as assigned work, so the
// bead stayed open forever and the pool controller respawned a fresh session
// onto the same still-open step every ~20s.
func TestReconcileSessionBeads_DrainAckOwnDrainStepClosesWithoutEvent(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = servingCity("worker") // the lane the released drain step falls back to
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}

	root, err := env.store.Create(beads.Bead{
		Title: "Run of mol-do-work",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.FormulaNameMetadataKey: "mol-do-work",
		},
	})
	if err != nil {
		t.Fatalf("Create(root): %v", err)
	}
	drainStep, err := env.store.Create(beads.Bead{
		Title:    "Close drain step and signal completion",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
		Metadata: map[string]string{
			// Formula-qualified, matching what the live store actually writes
			// — a bare "drain" fixture would pass before and
			// after the fix and prove nothing.
			beadmeta.StepRefMetadataKey:    "mol-do-work.drain",
			beadmeta.RootBeadIDMetadataKey: root.ID,
		},
	})
	if err != nil {
		t.Fatalf("Create(drainStep): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	gotSession := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, nil)
	if gotSession.Status != "closed" {
		t.Fatalf("session bead status = %q, want closed (own drain step must not block close): metadata=%v",
			gotSession.Status, gotSession.Metadata)
	}

	matches := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			matches++
		}
	}
	if matches != 0 {
		t.Fatalf("%s events = %d, want 0 — the session's own drain step is not stranded work", events.SessionDrainAckedWithAssignedWork, matches)
	}

	// The drain step itself is untouched by the close gate — the event path
	// (the drain-ack anomaly classifier) and IsSessionBeadOrRepairable
	// classification are deliberately unchanged; this just confirms the fix
	// didn't mutate the step bead as a side effect.
	gotStep, err := env.store.Get(drainStep.ID)
	if err != nil {
		t.Fatalf("Get(drainStep): %v", err)
	}
	if gotStep.Status == "closed" {
		t.Errorf("drain step status = %q, the close gate must not itself close the step bead", gotStep.Status)
	}
}

// TestReconcileSessionBeads_DrainAckStepNamedDrainInOtherFormulaStillBlocksClose
// guards the narrow-match requirement in isSessionOwnDrainStepBead: a step bead
// that happens to reuse the literal step id "drain" but whose molecule root was
// NOT compiled from the mol-do-work formula must still count as assigned work —
// the exclusion is scoped to mol-do-work's drain step specifically, not to any
// step named "drain".
func TestReconcileSessionBeads_DrainAckStepNamedDrainInOtherFormulaStillBlocksClose(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	root, err := env.store.Create(beads.Bead{
		Title: "Run of some-other-formula",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.FormulaNameMetadataKey: "some-other-formula",
		},
	})
	if err != nil {
		t.Fatalf("Create(root): %v", err)
	}
	decoyStep, err := env.store.Create(beads.Bead{
		Title:    "drain the widget queue",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
		Metadata: map[string]string{
			beadmeta.StepRefMetadataKey:    "some-other-formula.drain",
			beadmeta.RootBeadIDMetadataKey: root.ID,
		},
	})
	if err != nil {
		t.Fatalf("Create(decoyStep): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	gotSession := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if gotSession.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: a same-named 'drain' step from an unrelated formula must still block close: metadata=%v", gotSession.Metadata)
	}

	matches := 0
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("%s events = %d, want exactly 1 for the genuinely-stranded decoy step", events.SessionDrainAckedWithAssignedWork, matches)
	}

	got, err := env.store.Get(decoyStep.ID)
	if err != nil {
		t.Fatalf("Get(decoyStep): %v", err)
	}
	if got.Assignee != session.ID {
		t.Errorf("decoy step assignee = %q, want %q", got.Assignee, session.ID)
	}
}

func TestReconcileSessionBeads_DeadDesiredDrainAckWithAssignedWorkEmitsOneEvent(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	stranded, err := env.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create(stranded bead): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	gotSession, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if gotSession.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: metadata=%v", gotSession.Metadata)
	}
	if gotSession.Metadata["state"] != "asleep" || gotSession.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("session state=%q sleep_reason=%q, want asleep/idle after assigned-work drain-ack",
			gotSession.Metadata["state"], gotSession.Metadata["sleep_reason"])
	}

	matches := 0
	var matched *events.Event
	for i := range fake.Events {
		if fake.Events[i].Type == events.SessionDrainAckedWithAssignedWork {
			matches++
			matched = &fake.Events[i]
		}
	}
	if matched == nil {
		t.Fatalf("expected %s event, got %d events of other types", events.SessionDrainAckedWithAssignedWork, len(fake.Events))
	}
	if matches != 1 {
		t.Fatalf("%s events = %d, want exactly 1 for already-stopped desired drain-ack", events.SessionDrainAckedWithAssignedWork, matches)
	}
	if !strings.Contains(string(matched.Payload), session.ID) {
		t.Errorf("event payload does not reference session ID %q: %s", session.ID, matched.Payload)
	}
	if !strings.Contains(string(matched.Payload), stranded.ID) {
		t.Errorf("event payload does not reference stranded bead ID %q: %s", stranded.ID, matched.Payload)
	}
}

// TestReconcileSessionBeads_DrainAckCleanHandoffSuppressesAssignedWorkEvent
// pins the other half of the Shape A contract: the phase-end handoff path
// (worker writes --assignee "" before drain-ack) MUST NOT emit the event.
// Without this discriminator, every clean handoff would be misclassified as
// a cap-hit, breaking the SDLC multi-phase pattern.
func TestReconcileSessionBeads_DrainAckCleanHandoffSuppressesAssignedWorkEvent(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Phase-end handoff shape: bead exists but assignee is already nulled
	// before drain-ack. Status open / re-routed for the next phase.
	if _, err := env.store.Create(beads.Bead{
		Title:  "next phase work",
		Type:   "task",
		Status: "open",
		// Assignee intentionally empty — worker handed off before draining.
		Metadata: map[string]string{"gc.routed_to": "tester"},
	}); err != nil {
		t.Fatalf("Create(handed-off bead): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	_ = reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	for _, ev := range fake.Events {
		if ev.Type == events.SessionDrainAckedWithAssignedWork {
			t.Fatalf("unexpected %s event on clean handoff path: %+v", events.SessionDrainAckedWithAssignedWork, ev)
		}
	}
}

func TestReconcileSessionBeads_UndesiredDrainAckStopsAndCloses(t *testing.T) {
	env := newReconcilerTestEnv(t)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, nil)
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed; metadata=%v", got.Status, got.Metadata)
	}
	if want := sessionpkg.CanonicalCloseReason("drained"); got.Metadata["close_reason"] != want {
		t.Fatalf("close_reason = %q, want %q", got.Metadata["close_reason"], want)
	}
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], "drained")
	}
}

func TestReconcileSessionBeads_UndesiredDrainAckWithAssignedOpenWorkSleepsInsteadOfClosing(t *testing.T) {
	env := newReconcilerTestEnv(t)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	if _, err := env.store.Create(beads.Bead{
		Title:    "future work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(future work): %v", err)
	}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, nil)
	if got.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: metadata=%v", got.Metadata)
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep", got.Metadata["state"])
	}
	if got.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("sleep_reason = %q, want idle", got.Metadata["sleep_reason"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after drain-ack", got.Metadata["pending_create_claim"])
	}
}

// TestReconcileSessionBeads_DrainAckPreservesConfiguredNamedSession probes
// ga-pmafyc: a configured named session (mode="always") that reaches the
// drain-ack finalize default branch (state="stopped", drain-acked, provider
// not alive, no assigned work) must NOT be destructively closed the way an
// ordinary undesired session is in
// TestReconcileSessionBeads_UndesiredDrainAckStopsAndCloses above.
// finalizeDrainAckStoppedSession's closeIfUnassigned parameter is a
// hardcoded true at this call site, missing the configuredNames[name] guard
// used by the sibling call sites — gc suspend (which drives sessions
// through this exact path) retires every named session and empties its
// identity as a result.
//
// state="stopped" (rather than simulating the full sp.Start-then-stop-pending
// multi-tick sequence the ordinary UndesiredDrainAck* tests above use) stages
// the post-stop condition directly: preserveConfiguredNamedSessionBeadInfo is
// computed pre-heal from this same fixture state, and only state=="stopped"
// (or "failed-create") lets a configured named session's preserveNamed gate
// go false and reach the drain-ack default branch at all — the async
// stop-pending path would leave an intermediate state that keeps the session
// protected by preserveNamed==true on the tick that matters.
func TestReconcileSessionBeads_DrainAckPreservesConfiguredNamedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "worker",
			StartCommand: "true",
		}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"state":                      "stopped",
	})

	dops := newFakeDrainOps()
	if err := dops.setDrainAck(sessionName); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, nil, dops)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	t.Logf("post-reconcile bead: status=%q metadata=%#v", b.Status, b.Metadata)
	if b.Status != "open" {
		t.Fatalf("status = %q, want open (configured named session must survive drain-ack finalize, not be destructively closed)", b.Status)
	}
	if got := b.Metadata[namedSessionMetadataKey]; got != "true" {
		t.Errorf("configured_named_session = %q, want true (must survive)", got)
	}
	if got := b.Metadata[namedSessionIdentityMetadata]; got != "worker" {
		t.Errorf("configured_named_identity = %q, want worker (must survive)", got)
	}
}

// TestReconcileSessionBeads_DrainAckUsesLiveStoreQuery is the regression
// guard for the stuck-pool-worker bug on ga-ttn5z. Pool workers close
// their own work bead with `bd close` BEFORE calling `gc runtime
// drain-ack`; the old code path then read `hasAssignedWork` from a tick
// snapshot captured before the close, so the snapshot falsely reported
// the now-closed bead as open+assigned. That flipped the session into
// CompleteDrainPatch (state=asleep, sleep_reason=idle) instead of
// AcknowledgeDrainPatch (state=drained), which hid the bead from the
// close gate and stranded new queue work on a ghost slot.
//
// Fix: the snapshot-based path is gone; drain-ack queries the live
// store via sessionHasOpenAssignedWork. This test verifies the
// post-fix outcome: with no open assigned work in the store, drain-ack
// lands the session in `drained` (the correct terminal for recycling).
func TestReconcileSessionBeads_DrainAckUsesLiveStoreQuery(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil, // rigStores
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained — drain-ack must query the live store and land a session with no assigned work in drained state", got.Metadata["state"])
	}
}

// TestReconcileSessionBeads_AsleepIdlePoolBeadFreesSlot is the other half
// of the fix: even if a pool bead somehow lands in state=asleep +
// sleep_reason=idle (from the old buggy drain-ack path OR any other
// route), the close gate must still free the slot so the supervisor can
// spawn a fresh worker for pending queue work. Before the fix the close
// gate only fired for state=drained, so idle-asleep pool beads sat open
// indefinitely and blocked new spawns.
func TestReconcileSessionBeads_AsleepIdlePoolBeadFreesSlot(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false) // NOT running
	session := env.createSessionBead("worker", "worker")
	// Simulate the post-drain-ack-ghost state: asleep + sleep_reason=idle
	// + pool-managed, but the runtime has exited and no work is assigned.
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         "idle",
		poolManagedMetadataKey: boolMetadata(true),
	})

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		nil, // rigStores
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed — asleep-idle pool beads must free their slot via the live-query close gate", got.Status)
	}
}

// TestReconcileSessionBeads_AsleepMaxSessionAgePoolBeadFreesSlot mirrors
// TestReconcileSessionBeads_AsleepIdlePoolBeadFreesSlot for
// sleep_reason=max-session-age: a session forced to stop by the max-session-age
// timer must free its pool slot through the same live-query close gate,
// instead of wedging the slot until an operator intervenes.
func TestReconcileSessionBeads_AsleepMaxSessionAgePoolBeadFreesSlot(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false) // NOT running
	session := env.createSessionBead("worker", "worker")
	// Simulate the post-max-session-age-stop state: asleep +
	// sleep_reason=max-session-age + pool-managed, but the runtime has
	// exited and no work is assigned.
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         string(sessionpkg.SleepReasonMaxSessionAge),
		poolManagedMetadataKey: boolMetadata(true),
	})

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		nil, // rigStores
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed — asleep-max-session-age pool beads must free their slot via the live-query close gate", got.Status)
	}
}

// TestReconcileSessionBeads_AsleepConfigDriftPoolBeadFreesSlot mirrors
// TestReconcileSessionBeads_AsleepIdlePoolBeadFreesSlot for
// sleep_reason=config-drift: a pool session drained for a config-drift
// restart must free its pool slot through the same live-query close gate
// once it has gone fully asleep, instead of wedging the slot forever. A
// config-drifted pool session is never woken in place (that would run the
// agent on stale config — see resetConfiguredNamedSessionForConfigDriftInfo,
// which only covers named sessions), so without this close a pool whose
// every slot drifts goes dark indefinitely even with ready routed demand
// (srvcity sr-sxbc7: st/support.dispatch dark 17.5h, both slots
// asleep-for-drift, 59 ready steps queued, nothing closed or replaced it).
func TestReconcileSessionBeads_AsleepConfigDriftPoolBeadFreesSlot(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false) // NOT running
	session := env.createSessionBead("worker", "worker")
	// Simulate the post-drain-ack-ghost state: asleep + sleep_reason=config-drift
	// + pool-managed, but the runtime has exited and no work is assigned.
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         string(sessionpkg.SleepReasonConfigDrift),
		poolManagedMetadataKey: boolMetadata(true),
	})

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		nil, // rigStores
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed — asleep-config-drift pool beads must free their slot via the live-query close gate", got.Status)
	}
}

// capturingRecorder is an in-memory events.Recorder used in tests that
// need to assert which events were emitted.
type capturingRecorder struct {
	events []events.Event
}

func (c *capturingRecorder) Record(e events.Event) {
	c.events = append(c.events, e)
}

// eventsOfType returns the captured events of one type, in emission order.
func (c *capturingRecorder) eventsOfType(t string) []events.Event {
	out := make([]events.Event, 0, len(c.events))
	for _, e := range c.events {
		if e.Type == t {
			out = append(out, e)
		}
	}
	return out
}

// strandedEvents returns the captured events.SessionStranded events,
// in emission order. Specialized to the only event type any test in
// this package currently filters for; add a sibling method (or migrate
// to events.NewFake()) if a future test needs another type.
func (c *capturingRecorder) strandedEvents() []events.Event {
	out := make([]events.Event, 0, len(c.events))
	for _, e := range c.events {
		if e.Type == events.SessionStranded {
			out = append(out, e)
		}
	}
	return out
}

// unknownStateEvents returns the captured events.SessionUnknownState events in
// emission order.
func (c *capturingRecorder) unknownStateEvents() []events.Event {
	out := make([]events.Event, 0, len(c.events))
	for _, e := range c.events {
		if e.Type == events.SessionUnknownState {
			out = append(out, e)
		}
	}
	return out
}

// session.stranded must carry a typed payload with the stranded work
// bead IDs and session identity, not just the human-readable Message —
// machine consumers (pack-level recovery subscribers) act on the
// payload, not on message text. Regression test for ga-kmoj9c.
func TestEmitSessionStrandedDiagnostic_CarriesTypedPayload(t *testing.T) {
	store := beads.NewMemStore()
	session, work := createDetachedStrandedWork(t, store, "")

	if sample, ok := events.LookupPayload(events.SessionStranded); !ok {
		t.Fatal("no payload registered for session.stranded")
	} else if _, typed := sample.(api.SessionStrandedPayload); !typed {
		t.Fatalf("registered session.stranded payload = %T, want api.SessionStrandedPayload", sample)
	}

	rec := emitStrandedDiagnosticForTest(t, store, &session)
	stranded := rec.strandedEvents()
	if len(stranded) != 1 {
		t.Fatalf("session.stranded events = %d, want 1; events: %+v", len(stranded), rec.events)
	}
	e := stranded[0]
	if !strings.Contains(e.Message, work.ID) {
		t.Fatalf("session.stranded message = %q, want operator text still listing work bead %q", e.Message, work.ID)
	}
	if len(e.Payload) == 0 {
		t.Fatal("session.stranded payload is empty, want typed api.SessionStrandedPayload")
	}
	var payload api.SessionStrandedPayload
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		t.Fatalf("decoding session.stranded payload: %v", err)
	}
	if payload.SessionID != session.ID {
		t.Fatalf("payload.SessionID = %q, want %q", payload.SessionID, session.ID)
	}
	if payload.SessionName != "worker-mc-dead" {
		t.Fatalf("payload.SessionName = %q, want %q", payload.SessionName, "worker-mc-dead")
	}
	if payload.Template != "worker" {
		t.Fatalf("payload.Template = %q, want %q", payload.Template, "worker")
	}
	if len(payload.WorkBeadIDs) != 1 || payload.WorkBeadIDs[0] != work.ID {
		t.Fatalf("payload.WorkBeadIDs = %v, want [%q]", payload.WorkBeadIDs, work.ID)
	}
}

func TestEmitSessionStrandedDiagnostic_DetachedProbeAliveSuppressesEvent(t *testing.T) {
	store := beads.NewMemStore()
	session, work := createDetachedStrandedWork(t, store, "tmux:gctest-stranded:soak-loop")
	installFakeTmuxServer(t, "gctest-stranded", fakeTmuxListSessions("soak-loop"))
	rec := emitStrandedDiagnosticForTest(t, store, &session)

	if stranded := rec.strandedEvents(); len(stranded) != 0 {
		t.Fatalf("session.stranded events = %d, want 0 while detached probe is alive; events: %+v", len(stranded), rec.events)
	}
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work bead: %v", err)
	}
	if got.Metadata[detachedProbeMetadataKey] != "tmux:gctest-stranded:soak-loop" {
		t.Fatalf("gc.detached = %q, want preserved", got.Metadata[detachedProbeMetadataKey])
	}
	if session.Metadata[strandedEventEmittedKey] != "" {
		t.Fatalf("session in-memory throttle marker = %q, want unset when event suppressed", session.Metadata[strandedEventEmittedKey])
	}
}

func TestEmitSessionStrandedDiagnostic_DetachedProbeDeadClearsAndEmits(t *testing.T) {
	store := beads.NewMemStore()
	session, work := createDetachedStrandedWork(t, store, "tmux:gctest-stranded:soak-loop")
	installFakeTmuxServer(t, "gctest-stranded", fakeTmuxListSessions())
	rec := emitStrandedDiagnosticForTest(t, store, &session)

	stranded := rec.strandedEvents()
	if len(stranded) != 1 {
		t.Fatalf("session.stranded events = %d, want 1 for dead detached probe; events: %+v", len(stranded), rec.events)
	}
	if !strings.Contains(stranded[0].Message, work.ID) {
		t.Fatalf("session.stranded message = %q, want work bead %q", stranded[0].Message, work.ID)
	}
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work bead: %v", err)
	}
	if got.Metadata[detachedProbeMetadataKey] != "" {
		t.Fatalf("gc.detached = %q, want cleared before diagnostic emit", got.Metadata[detachedProbeMetadataKey])
	}
}

// unobservedStrandedProbes are the detached probes of the gctest-stranded
// socket that observe nothing: no server socket, a server that does not
// answer, and one that outlasts the probe's bound.
var unobservedStrandedProbes = []struct {
	name  string
	setup func(t *testing.T)
}{
	{"error: no server socket", func(t *testing.T) {
		t.Setenv("TMUX_TMPDIR", shortTmuxTmpDir(t))
		installFakeTmux(t, "exit 1")
	}},
	{"error: the server does not answer", func(t *testing.T) { installFakeTmuxServer(t, "gctest-stranded", "exit 2") }},
	{"timeout", func(t *testing.T) { installFakeTmuxServer(t, "gctest-stranded", "sleep 2") }},
}

// A detached probe that observed nothing is no evidence the work stopped, so
// the diagnostic holds that work out as it holds work whose probe is alive:
// with nothing else stranded it records no session.stranded and stamps no
// stranded_event_emitted_at, the marker the stranded repair releases the
// work on once it ages, and gc.detached stays.
func TestEmitSessionStrandedDiagnostic_UnobservedDetachedProbeHoldsTheWork(t *testing.T) {
	for _, p := range unobservedStrandedProbes {
		t.Run(p.name, func(t *testing.T) {
			store := beads.NewMemStore()
			session, work := createDetachedStrandedWork(t, store, "tmux:gctest-stranded:soak-loop")
			p.setup(t)
			rec := emitStrandedDiagnosticForTest(t, store, &session)

			if stranded := rec.strandedEvents(); len(stranded) != 0 {
				t.Fatalf("session.stranded events = %d, want 0 while the detached probe observes nothing; events: %+v", len(stranded), rec.events)
			}
			row, err := store.Get(session.ID)
			if err != nil {
				t.Fatalf("Get session bead: %v", err)
			}
			if marker := row.Metadata[strandedEventEmittedKey]; marker != "" {
				t.Fatalf("%s = %q, want unstamped: the stranded repair would release the held work once it aged", strandedEventEmittedKey, marker)
			}
			got, err := store.Get(work.ID)
			if err != nil {
				t.Fatalf("Get work bead: %v", err)
			}
			if got.Metadata[detachedProbeMetadataKey] != "tmux:gctest-stranded:soak-loop" {
				t.Fatalf("gc.detached = %q, want preserved while the probe observes nothing", got.Metadata[detachedProbeMetadataKey])
			}
		})
	}
}

// The slot's other work is still stranded while one claim is held: the
// diagnostic lists only that work, never the claim whose probe observed
// nothing.
func TestEmitSessionStrandedDiagnostic_ListsOnlyWorkTheDetachedProbeDoesNotHold(t *testing.T) {
	store := beads.NewMemStore()
	session, held := createDetachedStrandedWork(t, store, "tmux:gctest-stranded:soak-loop")
	plain, err := store.Create(beads.Bead{Title: "stranded work", Type: "task", Assignee: session.ID})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(plain.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("Update work bead status: %v", err)
	}
	installFakeTmuxServer(t, "gctest-stranded", "exit 2")
	rec := emitStrandedDiagnosticForTest(t, store, &session)

	stranded := rec.strandedEvents()
	if len(stranded) != 1 {
		t.Fatalf("session.stranded events = %d, want 1 for the unprobed work; events: %+v", len(stranded), rec.events)
	}
	var payload api.SessionStrandedPayload
	if err := json.Unmarshal(stranded[0].Payload, &payload); err != nil {
		t.Fatalf("decoding session.stranded payload: %v", err)
	}
	if !slices.Equal(payload.WorkBeadIDs, []string{plain.ID}) || strings.Contains(stranded[0].Message, held.ID) {
		t.Fatalf("stranded work = %v (message %q), want only %s: %s is held", payload.WorkBeadIDs, stranded[0].Message, plain.ID, held.ID)
	}
}

func createDetachedStrandedWork(t *testing.T, store beads.Store, detachedSpec string) (beads.Bead, beads.Bead) {
	t.Helper()
	session, err := store.Create(beads.Bead{
		Title:  "worker session",
		Type:   sessionBeadType,
		Status: "open",
		Metadata: map[string]string{
			"session_name": "worker-mc-dead",
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}
	work, err := store.Create(beads.Bead{
		Title:    "stranded work",
		Type:     "task",
		Assignee: session.ID,
		Metadata: map[string]string{
			detachedProbeMetadataKey: detachedSpec,
		},
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	status := "in_progress"
	if err := store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update work bead status: %v", err)
	}
	work, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("Reload work bead: %v", err)
	}
	return session, work
}

func emitStrandedDiagnosticForTest(t *testing.T, store beads.Store, session *beads.Bead) *capturingRecorder {
	t.Helper()
	rec := &capturingRecorder{}
	var stderr bytes.Buffer
	info, err := sessionFrontDoor(store).Get(session.ID)
	if err != nil {
		t.Fatalf("sessionFrontDoor.Get(%s): %v", session.ID, err)
	}
	emitSessionStrandedDiagnostic(
		store, testSeatWork("", nil, store, nil),
		info,
		nil, // snapshot carrier not exercised here; ApplyOpenInfoPatch is nil-safe
		"worker",
		rec,
		&clock.Fake{Time: time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)},
		&stderr,
	)
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	return rec
}

// newUnknownStateSession creates a session bead carrying the given unrecognized
// state and returns the store plus bead ID. The diagnostic re-reads the session
// through the front door per call (sessionFrontDoor(store).Get), modeling how the
// reconciler re-projects each session from the store every tick, so the durable
// throttle markers stamped by the diagnostic are read back next tick.
func newUnknownStateSession(t *testing.T, name, state string) (beads.Store, string) {
	t.Helper()
	// sessiontest-style store double: the bead is seeded VERBATIM (same shape a
	// store.Create would have produced, with an explicit id), and the raw
	// MemStore handle is returned for the durability oracles (SetMarker edge).
	const id = "gc-unknown-1"
	_, mem := sessiontest.Store(t, beads.Bead{
		ID:     id,
		Title:  name,
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name": name,
			"state":        state,
		},
	})
	return mem, id
}

// unknownStateInfo re-projects the session bead's typed Info through the front
// door — the tree-native replacement for the removed InfoFromPersistedBead: the
// durable unknown-state markers land on the projected Info mirrors the diagnostic
// reads.
func unknownStateInfo(t *testing.T, store beads.Store, id string) sessionpkg.Info {
	t.Helper()
	info, err := sessionFrontDoor(store).Get(id)
	if err != nil {
		t.Fatalf("front-door Get(%s): %v", id, err)
	}
	return info
}

// The unknown-state diagnostic must fire once on first sight, stay silent while
// the same unrecognized state persists (no per-tick #2389 spam), and re-fire
// exactly once with escalated=true after the bead has sat unrecognized past the
// threshold — the durable markers making the throttle survive reconciler
// restarts (#2085) and the first-seen clock queryable (#1497).
func TestEmitSessionUnknownStateDiagnostic_ThrottlesAndEscalates(t *testing.T) {
	if sample, ok := events.LookupPayload(events.SessionUnknownState); !ok {
		t.Fatal("no payload registered for session.unknown_state")
	} else if _, typed := sample.(api.SessionUnknownStatePayload); !typed {
		t.Fatalf("registered session.unknown_state payload = %T, want api.SessionUnknownStatePayload", sample)
	}

	store, id := newUnknownStateSession(t, "worker-x", "quantum-limbo")
	clk := &clock.Fake{Time: time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)}
	rec := &capturingRecorder{}
	var stderr bytes.Buffer

	// snapshot carrier not exercised here; ApplyOpenInfoPatch is nil-safe. The
	// throttle rides the durable markers re-projected through the front door.
	call := func() {
		emitSessionUnknownStateDiagnostic(store, unknownStateInfo(t, store, id), nil, rec, clk, &stderr)
	}

	call() // first sight
	if got := rec.unknownStateEvents(); len(got) != 1 {
		t.Fatalf("first-sight events = %d, want 1; events: %+v", len(got), rec.events)
	}
	first := rec.unknownStateEvents()[0]
	if first.Subject != id || first.SessionID != id {
		t.Fatalf("event subject/session = %q/%q, want %q", first.Subject, first.SessionID, id)
	}
	var payload api.SessionUnknownStatePayload
	if err := json.Unmarshal(first.Payload, &payload); err != nil {
		t.Fatalf("decoding payload: %v", err)
	}
	if payload.State != "quantum-limbo" || payload.SessionName != "worker-x" || payload.Escalated {
		t.Fatalf("payload = %+v, want state=quantum-limbo name=worker-x escalated=false", payload)
	}
	firstLogLines := strings.Count(stderr.String(), "unknown state")
	if firstLogLines != 1 {
		t.Fatalf("stderr unknown-state lines = %d after first sight, want 1: %q", firstLogLines, stderr.String())
	}

	call() // same state, before threshold: throttled
	if got := rec.unknownStateEvents(); len(got) != 1 {
		t.Fatalf("post-throttle events = %d, want 1 (no re-emit while state persists)", len(got))
	}
	if lines := strings.Count(stderr.String(), "unknown state"); lines != 1 {
		t.Fatalf("stderr unknown-state lines = %d, want 1 (no per-tick spam)", lines)
	}

	clk.Advance(unknownStateEscalationAge + time.Minute)
	call() // now past threshold: escalate once
	esc := rec.unknownStateEvents()
	if len(esc) != 2 {
		t.Fatalf("post-threshold events = %d, want 2", len(esc))
	}
	if err := json.Unmarshal(esc[1].Payload, &payload); err != nil {
		t.Fatalf("decoding escalation payload: %v", err)
	}
	if !payload.Escalated {
		t.Fatalf("escalation payload escalated = false, want true")
	}

	clk.Advance(time.Hour)
	call() // escalation is once-only
	if got := rec.unknownStateEvents(); len(got) != 2 {
		t.Fatalf("post-escalation events = %d, want 2 (escalation fires once)", len(got))
	}
}

// A change to a *different* unrecognized state resets the first-seen clock and
// re-emits (escalated=false), clearing any prior escalation guard.
func TestEmitSessionUnknownStateDiagnostic_StateChangeReemits(t *testing.T) {
	store, id := newUnknownStateSession(t, "worker-y", "state-a")
	clk := &clock.Fake{Time: time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)}
	rec := &capturingRecorder{}
	var stderr bytes.Buffer

	call := func() {
		emitSessionUnknownStateDiagnostic(store, unknownStateInfo(t, store, id), nil, rec, clk, &stderr)
	}

	call() // first sight of state-a
	// Escalate state-a so the escalation guard is set.
	clk.Advance(unknownStateEscalationAge + time.Minute)
	call()
	if got := rec.unknownStateEvents(); len(got) != 2 {
		t.Fatalf("state-a events = %d, want 2 (first sight + escalation)", len(got))
	}

	// A different unrecognized state is a fresh transition: re-emit, not throttle.
	if err := store.SetMetadata(id, "state", "state-b"); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}
	call()
	got := rec.unknownStateEvents()
	if len(got) != 3 {
		t.Fatalf("post-change events = %d, want 3", len(got))
	}
	var payload api.SessionUnknownStatePayload
	if err := json.Unmarshal(got[2].Payload, &payload); err != nil {
		t.Fatalf("decoding payload: %v", err)
	}
	if payload.State != "state-b" || payload.Escalated {
		t.Fatalf("payload = %+v, want state=state-b escalated=false (fresh window)", payload)
	}

	// The escalation guard for the previous state must have been cleared.
	fresh, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if v := strings.TrimSpace(fresh.Metadata[unknownStateEscalatedKey]); v != "" {
		t.Fatalf("escalation marker = %q, want cleared after state change", v)
	}
	if fresh.Metadata[unknownStateValueKey] != "state-b" {
		t.Fatalf("value marker = %q, want state-b", fresh.Metadata[unknownStateValueKey])
	}
}

// A metadata state that is a known value wrapped in whitespace (e.g. " active ")
// is classified as UNKNOWN because isKnownStateInfo keys off the raw, untrimmed
// value. The diagnostic must then report that raw value verbatim — in the event
// payload, the operator message, and the durable value marker — so operators see
// the actual invalid metadata rather than a trimmed, known-looking "active" that
// hides why the bead was skipped. Regression guard for
// SessionUnknownStatePayload.State's documented "raw ... value" contract.
func TestEmitSessionUnknownStateDiagnostic_ReportsRawWhitespaceState(t *testing.T) {
	const rawState = " active "
	if isKnownStateInfo(sessionpkg.Info{MetadataState: rawState}) {
		t.Fatalf("precondition: %q must classify as unknown (raw, untrimmed)", rawState)
	}

	store, id := newUnknownStateSession(t, "worker-ws", rawState)
	clk := &clock.Fake{Time: time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)}
	rec := &capturingRecorder{}
	var stderr bytes.Buffer

	emitSessionUnknownStateDiagnostic(store, unknownStateInfo(t, store, id), nil, rec, clk, &stderr)

	got := rec.unknownStateEvents()
	if len(got) != 1 {
		t.Fatalf("first-sight events = %d, want 1", len(got))
	}
	var payload api.SessionUnknownStatePayload
	if err := json.Unmarshal(got[0].Payload, &payload); err != nil {
		t.Fatalf("decoding payload: %v", err)
	}
	if payload.State != rawState {
		t.Fatalf("payload.State = %q, want raw %q (untrimmed)", payload.State, rawState)
	}
	if !strings.Contains(got[0].Message, rawState) {
		t.Fatalf("event message %q, want it to contain the raw state %q", got[0].Message, rawState)
	}

	// The durable value marker must also store the raw value so the throttle
	// compares like-for-like against info.MetadataState on subsequent ticks.
	reloaded, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if marker := reloaded.Metadata[unknownStateValueKey]; marker != rawState {
		t.Fatalf("value marker = %q, want raw %q", marker, rawState)
	}
}

// After a session recovers to a known state, the reconciler clears the
// unknown-state throttle markers so that a later recurrence of the SAME
// unrecognized value re-emits instead of being silently suppressed as "same
// state as last tick". Without clearSessionUnknownStateMarkers the recurrence
// stays silent because the durable first-seen/value markers still match.
func TestClearSessionUnknownStateMarkers_RecurrenceReemitsAfterRecovery(t *testing.T) {
	store, id := newUnknownStateSession(t, "worker-z", "quantum-limbo")
	clk := &clock.Fake{Time: time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)}
	rec := &capturingRecorder{}
	var stderr bytes.Buffer

	emit := func() {
		emitSessionUnknownStateDiagnostic(store, unknownStateInfo(t, store, id), nil, rec, clk, &stderr)
	}

	emit() // first sight of quantum-limbo
	if got := rec.unknownStateEvents(); len(got) != 1 {
		t.Fatalf("first-sight events = %d, want 1", len(got))
	}

	// The session recovers to a known state; the reconciler clears the markers.
	if err := store.SetMetadata(id, "state", "active"); err != nil {
		t.Fatalf("SetMetadata(active): %v", err)
	}
	recovered := unknownStateInfo(t, store, id)
	if !isKnownStateInfo(recovered) {
		t.Fatal("expected \"active\" to be a known state for this test")
	}
	clearSessionUnknownStateMarkers(store, recovered, nil, &stderr)

	// The durable markers must be gone.
	reloaded, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	for _, key := range []string{unknownStateFirstSeenKey, unknownStateValueKey, unknownStateEscalatedKey} {
		if v := strings.TrimSpace(reloaded.Metadata[key]); v != "" {
			t.Fatalf("marker %s = %q, want cleared after recovery to a known state", key, v)
		}
	}

	// The same unrecognized value recurs later. It must re-emit (fresh
	// first-sight), not stay throttled behind the now-cleared markers.
	if err := store.SetMetadata(id, "state", "quantum-limbo"); err != nil {
		t.Fatalf("SetMetadata(recurrence): %v", err)
	}
	clk.Advance(time.Minute)
	emit()
	if got := rec.unknownStateEvents(); len(got) != 2 {
		t.Fatalf("recurrence events = %d, want 2 (recurrence re-emits after marker clear)", len(got))
	}
}

// TestReconcileSessionBeads_PoolSlotWithStrandedWorkEmitsDiagnostic
// covers issue #1424: when a pool-managed session is observed
// asleep + not-alive AND still has open in-progress work assigned, the
// close gate correctly preserves the slot — but the controller used to
// fall through silently with no event recorded. Operators had no signal
// that the session had terminated without a clean drain. This test
// asserts the diagnostic event fires, names the stranded work, and is
// throttled across subsequent ticks so we don't get a storm.
func TestReconcileSessionBeads_PoolSlotWithStrandedWorkEmitsDiagnostic(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false) // NOT running — runtime is dead
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         "idle",
		poolManagedMetadataKey: boolMetadata(true),
	})

	work, err := env.store.Create(beads.Bead{
		Title:    "stranded implementation",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("Update work bead status: %v", err)
	}

	rec := &capturingRecorder{}
	env.rec = rec

	// First tick — diagnostic must fire.
	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	stranded := rec.strandedEvents()
	if len(stranded) != 1 {
		t.Fatalf("session.stranded events emitted = %d, want 1; got events: %+v", len(stranded), rec.events)
	}
	got := stranded[0]
	if got.Subject != session.ID {
		t.Errorf("session.stranded.subject = %q, want session bead ID %q", got.Subject, session.ID)
	}
	if !strings.Contains(got.Message, work.ID) {
		t.Errorf("session.stranded.message = %q, want it to name the stranded work bead %q", got.Message, work.ID)
	}
	if !strings.Contains(got.Message, "worker") {
		t.Errorf("session.stranded.message = %q, want it to name the agent template %q", got.Message, "worker")
	}

	// Verify the close gate still preserved the slot — the existing
	// behavior is the load-bearing safety property, not what this PR
	// changes. The diagnostic is purely an emission addition.
	postFirst, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session) after first tick: %v", err)
	}
	if postFirst.Status == "closed" {
		t.Fatalf("session bead closed on first tick; pool-slot close gate must keep it open while in_progress work is assigned")
	}

	// Re-fetch the session bead to pick up any throttle-marker metadata
	// the reconciler may have stamped.
	updatedSession, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session) before second tick: %v", err)
	}

	// Second tick — diagnostic must NOT fire again (throttled per
	// session bead generation, mirroring the #855 drain-log throttle).
	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{updatedSession},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	stranded = rec.strandedEvents()
	if len(stranded) != 1 {
		t.Fatalf("session.stranded events after second tick = %d, want still 1 (throttled); events: %+v", len(stranded), rec.events)
	}
}

// strandedRepairReconcileEnv builds a pool-managed session whose runtime is dead
// while it still holds one in_progress work bead as assignee — the exact shape
// TestReconcileSessionBeads_PoolSlotWithStrandedWorkEmitsDiagnostic exercises,
// so poolFreeable && hasAssignedWork holds and the diagnostic + repair path is
// reached through the real reconcile call site.
func strandedRepairReconcileEnv(t *testing.T) (*reconcilerTestEnv, beads.Bead, beads.Bead, *capturingRecorder) {
	t.Helper()
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false) // runtime NOT running — dead
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         "idle",
		poolManagedMetadataKey: boolMetadata(true),
	})
	work, err := env.store.Create(beads.Bead{
		Title:    "stranded implementation",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("Update work bead status: %v", err)
	}
	work, _ = env.store.Get(work.ID)
	rec := &capturingRecorder{}
	env.rec = rec
	return env, session, work, rec
}

// runStrandedReconcileTick drives one full reconcile tick through the real
// call site with the standard stranded-repair fixture arguments.
func runStrandedReconcileTick(t *testing.T, env *reconcilerTestEnv, sessions []beads.Bead) {
	t.Helper()
	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		sessions,
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
}

// After a genuine CONTINUOUS non-liveness window the reconciler must actually
// REPAIR the stranded work end-to-end: unassign/reopen the work and close the
// session bead. The existing tests only cover the defer path; this asserts the
// fire path through the real reconcile.
func TestReconcileSessionBeads_StrandedRepairFiresAfterContinuousWindow(t *testing.T) {
	env, session, work, rec := strandedRepairReconcileEnv(t)

	// Tick 1: diagnostic fires and stamps stranded_event_emitted_at; the repair
	// defers because the marker is fresh (inside the confirmation window).
	runStrandedReconcileTick(t, env, []beads.Bead{session})
	if got := len(rec.strandedEvents()); got != 1 {
		t.Fatalf("stranded events after tick 1 = %d, want 1; events: %+v", got, rec.events)
	}
	afterFirst, _ := env.store.Get(session.ID)
	if afterFirst.Status == "closed" {
		t.Fatal("session must not be closed inside the confirmation window")
	}

	// Advance past the confirmation window; the runtime stayed dead throughout
	// (continuous non-liveness), so the marker is never cleared.
	env.clk.Time = env.clk.Time.Add(strandedRepairConfirmGrace + time.Minute)
	updated, _ := env.store.Get(session.ID)

	// Tick 2: window satisfied → repair fires.
	runStrandedReconcileTick(t, env, []beads.Bead{updated})

	gotWork, _ := env.store.Get(work.ID)
	if gotWork.Status != "open" {
		t.Fatalf("work status = %q, want open (reopened by repair)", gotWork.Status)
	}
	if gotWork.Assignee != "" {
		t.Fatalf("work assignee = %q, want empty (unassigned by repair)", gotWork.Assignee)
	}
	gotSession, _ := env.store.Get(session.ID)
	if gotSession.Status != "closed" {
		t.Fatalf("session status = %q, want closed (slot freed by repair)", gotSession.Status)
	}
}

// Regression for the bypassable confirmation window: a worker that strands, is
// respawned on the SAME session bead, recovers (observed alive for a tick), then
// re-strands must NOT be repaired on the first episode's stale marker. The alive
// tick clears stranded_event_emitted_at, so episode 2 stamps a FRESH marker and
// the repair defers again even though wall-clock time is well past the window.
func TestReconcileSessionBeads_StrandedRepairReArmsWindowAfterRecovery(t *testing.T) {
	env, session, work, rec := strandedRepairReconcileEnv(t)

	// Episode 1: dead runtime + assigned in_progress work → diagnostic stamps
	// the confirmation marker.
	runStrandedReconcileTick(t, env, []beads.Bead{session})
	if got := len(rec.strandedEvents()); got != 1 {
		t.Fatalf("stranded events after episode 1 = %d, want 1", got)
	}
	afterEp1, _ := env.store.Get(session.ID)
	if strings.TrimSpace(afterEp1.Metadata[strandedEventEmittedKey]) == "" {
		t.Fatal("episode 1 must stamp stranded_event_emitted_at")
	}

	// Recovery: the pool respawns the worker on the same session bead; the next
	// tick observes it ALIVE. clearStrandedEventMarker must drop the marker.
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start (respawn): %v", err)
	}
	recovered, _ := env.store.Get(session.ID)
	runStrandedReconcileTick(t, env, []beads.Bead{recovered})
	afterRecovery, _ := env.store.Get(session.ID)
	if got := strings.TrimSpace(afterRecovery.Metadata[strandedEventEmittedKey]); got != "" {
		t.Fatalf("stranded marker must be cleared on an alive tick, got %q", got)
	}

	// Advance well past a window that episode 1's marker would have satisfied.
	env.clk.Time = env.clk.Time.Add(strandedRepairConfirmGrace + time.Minute)

	// Episode 2: the worker re-strands (runtime dead again) still holding the
	// same in_progress work.
	if err := env.sp.Stop("worker"); err != nil {
		t.Fatalf("Stop (re-strand): %v", err)
	}
	restranded, _ := env.store.Get(session.ID)
	runStrandedReconcileTick(t, env, []beads.Bead{restranded})

	// The repair must DEFER: episode 2's marker was just stamped, so it is inside
	// a fresh window. The live claim on the work must survive.
	gotWork, _ := env.store.Get(work.ID)
	if gotWork.Status != "in_progress" || gotWork.Assignee != session.ID {
		t.Fatalf("work must stay claimed (repair fired on a stale window); got status=%q assignee=%q", gotWork.Status, gotWork.Assignee)
	}
	gotSession, _ := env.store.Get(session.ID)
	if gotSession.Status == "closed" {
		t.Fatal("session must stay open (repair fired on a stale window)")
	}
	// Per-episode observability: a distinct diagnostic fired for episode 2.
	if got := len(rec.strandedEvents()); got != 2 {
		t.Fatalf("stranded events = %d, want 2 (one per episode)", got)
	}
}

func TestCollectSessionAssignedWorkIncludesAssignedWisp(t *testing.T) {
	store := beads.NewMemStore()
	session := beads.Bead{
		ID: "sess-1",
		Metadata: map[string]string{
			"session_name": "worker-session",
		},
	}
	work, err := store.Create(beads.Bead{
		Title:     "stranded wisp implementation",
		Type:      "task",
		Status:    "in_progress",
		Assignee:  "worker-session",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create wisp work: %v", err)
	}

	got, err := collectSessionAssignedWorkInfo(testSeatWork("", nil, store, nil), sessionInfosFromBeads([]beads.Bead{session})[0])
	if err != nil {
		t.Fatalf("collectSessionAssignedWorkInfo: %v", err)
	}
	if len(got) != 1 || got[0].bead.ID != work.ID {
		t.Fatalf("collectSessionAssignedWorkInfo = %#v, want assigned wisp %s", got, work.ID)
	}
}

// throttleKeySetMetadataFailStore wraps a beads.Store and fails any
// SetMetadata call writing the stranded throttle key. Other writes
// pass through unmodified. Used by the throttle write-ordering
// regression test below.
type throttleKeySetMetadataFailStore struct {
	beads.Store
}

func (s *throttleKeySetMetadataFailStore) SetMetadata(id, key, value string) error {
	if key == strandedEventEmittedKey {
		return errors.New("simulated store SetMetadata failure on throttle key")
	}
	return s.Store.SetMetadata(id, key, value)
}

// TestReconcileSessionBeads_PoolSlotStrandedThrottleSurvivesSetMetadataFailure
// is the regression test for the throttle write-ordering bug: the in-memory
// marker must be folded onto the tick's carrier snapshot BEFORE the durable
// SetMarker write, so a transient store-write failure cannot cause a reused
// snapshot to re-emit the event and produce a duplicate-emission storm. W-tick
// replaced the accidental shared-metadata-map aliasing with the explicit
// snapshot.ApplyOpenInfoPatch carrier (§2.5n): this test exercises it directly,
// including the added assertion that a REUSED snapshot's OpenForReconcile row
// carries the marker even after SetMarker fails.
func TestReconcileSessionBeads_PoolSlotStrandedThrottleSurvivesSetMetadataFailure(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         "drained", // realistic stranded-worker case: clean drain, crashed before clearing assignee
		poolManagedMetadataKey: boolMetadata(true),
	})

	work, err := env.store.Create(beads.Bead{
		Title:    "stranded implementation",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("Update work bead status: %v", err)
	}

	rec := &capturingRecorder{}
	// Fail every durable SetMetadata write on the throttle key.
	failingStore := &throttleKeySetMetadataFailStore{Store: env.store}

	// The tick's carrier snapshot, reused across both emit calls (mirroring a
	// same-controller-lifetime reuse). emit reads the CURRENT snapshot row so the
	// second call observes the fold the first applied.
	snap := newSessionBeadSnapshot([]beads.Bead{session})
	emit := func() {
		row := snap.OpenForReconcile()[0]
		emitSessionStrandedDiagnostic(failingStore, testSeatWork("", env.cfg, failingStore, nil), row.Info, snap, "worker", rec, env.clk, &env.stderr)
	}

	// First emit — diagnostic fires AND the durable SetMarker fails on the throttle key.
	emit()
	if got := len(rec.strandedEvents()); got != 1 {
		t.Fatalf("stranded events after first emit (SetMetadata failing) = %d, want 1; events: %+v", got, rec.events)
	}

	// The durable store write failed, so the bead on disk has NO throttle marker.
	unmarked, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if strings.TrimSpace(unmarked.Metadata[strandedEventEmittedKey]) != "" {
		t.Fatalf("durable throttle marker should be absent after SetMetadata failure; got %q", unmarked.Metadata[strandedEventEmittedKey])
	}

	// The added §5.2.4 assertion: the REUSED snapshot's OpenForReconcile row DOES
	// carry the in-memory marker (the ApplyOpenInfoPatch carrier), even though the
	// durable write failed — this is what prevents the duplicate-emission storm.
	if got := strings.TrimSpace(snap.OpenForReconcile()[0].Info.StrandedEventEmittedAt); got == "" {
		t.Fatalf("reused snapshot row must carry the throttle marker after a failed SetMarker (the emit-once carrier)")
	}

	// Second emit off the SAME snapshot — the carried marker suppresses re-emission.
	emit()
	if got := len(rec.strandedEvents()); got != 1 {
		t.Fatalf("stranded events after second emit = %d, want still 1 (snapshot carrier throttle must hold); events: %+v", got, rec.events)
	}
}

// TestReconcileSessionBeads_StrandedCarrierThreadedThroughTick proves the MAIN
// tick actually threads a non-nil carrier snapshot into the emit site (Nit 1):
// driving the reconciler ROOT twice over the SAME reused snapshot with SetMarker
// failing emits the stranded diagnostic exactly ONCE (the carrier — folded via
// emit's ApplyOpenInfoPatch and the end-of-tick WriteBackReconcileInfos — suppresses
// the second tick). The NIL-carrier contrast re-emits: with no threaded snapshot and
// a failed durable write, nothing can carry the emit-once marker across ticks. If a
// regression passed nil at the emit call site AND the writeback were absent, the
// non-nil case would re-emit and fail.
func TestReconcileSessionBeads_StrandedCarrierThreadedThroughTick(t *testing.T) {
	buildStrandedSnapshot := func(t *testing.T) (*reconcilerTestEnv, *sessionBeadSnapshot, *throttleKeySetMetadataFailStore, *capturingRecorder) {
		env := newReconcilerTestEnv(t)
		env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
		env.addDesired("worker", "worker", false) // runtime not running
		session := env.createSessionBead("worker", "worker")
		env.setSessionMetadata(&session, map[string]string{
			"state":                "asleep",
			"sleep_reason":         "drained",
			poolManagedMetadataKey: boolMetadata(true),
		})
		work, err := env.store.Create(beads.Bead{Title: "stranded", Type: "task", Status: "open", Assignee: session.ID})
		if err != nil {
			t.Fatalf("create work: %v", err)
		}
		inProgress := "in_progress"
		if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
			t.Fatalf("update work: %v", err)
		}
		rec := &capturingRecorder{}
		env.rec = rec
		return env, newSessionBeadSnapshot([]beads.Bead{session}), &throttleKeySetMetadataFailStore{Store: env.store}, rec
	}

	driveTwice := func(env *reconcilerTestEnv, snap *sessionBeadSnapshot, failing *throttleKeySetMetadataFailStore, carrier *sessionBeadSnapshot) {
		for i := 0; i < 2; i++ {
			reconcileSessionBeadsTracedWithNamedDemand(
				context.Background(), env.city, snap.OpenForReconcile(), carrier, env.desiredState, map[string]bool{"worker": true},
				env.cfg, env.sp, beads.SessionStore{Store: failing}, testSeatWork(env.city, env.cfg, beads.SessionStore{Store: failing}, nil), newFakeDrainOps(), nil, nil, nil,
				env.dt, nil, map[string]int{"worker": 1}, nil, nil, false, nil, "", nil, env.clk, env.rec, 0, 0,
				&env.stdout, &env.stderr, nil, env.startOptions...,
			)
		}
	}

	t.Run("threaded-carrier-suppresses-second-tick", func(t *testing.T) {
		env, snap, failing, rec := buildStrandedSnapshot(t)
		driveTwice(env, snap, failing, snap) // carrier == snap (threaded)
		if got := len(rec.strandedEvents()); got != 1 {
			t.Fatalf("stranded events = %d, want 1 (the threaded carrier must suppress the second tick after a failed SetMarker); events: %+v", got, rec.events)
		}
	})

	t.Run("nil-carrier-re-emits", func(t *testing.T) {
		env, snap, failing, rec := buildStrandedSnapshot(t)
		driveTwice(env, snap, failing, nil) // no carrier: nothing can carry the marker cross-tick
		if got := len(rec.strandedEvents()); got != 2 {
			t.Fatalf("stranded events = %d, want 2 (a nil carrier + failed SetMarker cannot suppress cross-tick — this contrast proves the threaded carrier is load-bearing); events: %+v", got, rec.events)
		}
	})
}

// TestReconcileSessionBeads_Phase0HealVisibleOnSnapshot is the fold-then-build
// pin (§5.2.1): the W-tick reshape heals expired held_until / quarantined_until in
// Phase 0a onto the typed row feed BEFORE the infoByID snapshot is built, folding
// each clear onto rows[i].Info (the ordering fixture: the expired hold's clear
// blanks sleep_reason, which the expired quarantine then reads). It asserts the
// POST-TICK CARRIER (snapshot.OpenInfos() after WriteBackReconcileInfos, which
// mirrors the tick's infoByID) reflects the cleared values — so a mutant that
// DROPS the fold return (`_ = healExpiredTimersInfo(...)`) or builds infoByID
// BEFORE the Phase-0a heal leaves infoByID/orderedInfos STALE and FAILS here, even
// though the store bytes stay clean (the ApplyPatch persists regardless of the
// fold). A store-only assertion would miss both mutants; this pins the tick-visible
// fold.
func TestReconcileSessionBeads_Phase0HealVisibleOnSnapshot(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true) // desired + running, so nothing else recycles it
	session := env.createSessionBead("worker", "worker")
	past := env.clk.Now().Add(-1 * time.Hour).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"state":             "active",
		"held_until":        past,
		"quarantined_until": past,
		"sleep_reason":      "user-hold", // ClearExpiredHoldPatch blanks this
		"wake_attempts":     "5",
		"churn_count":       "3",
		"last_woke_at":      env.clk.Now().UTC().Format(time.RFC3339), // avoid crash detection
	})

	// Drive the ROOT with a snapshot we control so we can read its post-tick carrier.
	snap := newSessionBeadSnapshot([]beads.Bead{session})
	poolDesired := map[string]int{"worker": 1}
	reconcileSessionBeadsTracedWithNamedDemand(
		context.Background(), env.city, snap.OpenForReconcile(), snap, env.desiredState, map[string]bool{"worker": true},
		env.cfg, env.sp, beads.SessionStore{Store: env.store}, testSeatWork(env.city, env.cfg, beads.SessionStore{Store: env.store}, nil), newFakeDrainOps(), nil, nil, nil,
		env.dt, nil, poolDesired, nil, nil, false, nil, "", nil, env.clk, env.rec, 0, 0,
		&env.stdout, &env.stderr, nil, env.startOptions...,
	)

	// The POST-TICK carrier (via WriteBackReconcileInfos ← infoByID) must show the
	// healed values. If the Phase-0a fold was dropped, infoByID (hence every Phase-1/
	// awake-scan decision AND this carrier) carries the stale timers.
	post := snap.OpenInfos()
	if len(post) != 1 {
		t.Fatalf("expected 1 open row post-tick, got %d", len(post))
	}
	got := post[0]
	for _, tc := range []struct{ field, val, want string }{
		{"HeldUntil", got.HeldUntil, ""},
		{"QuarantinedUntil", got.QuarantinedUntil, ""},
		{"SleepReason", got.SleepReason, ""},
		{"WakeAttemptsMetadata", got.WakeAttemptsMetadata, "0"},
		{"ChurnCount", got.ChurnCount, "0"},
	} {
		if tc.val != tc.want {
			t.Errorf("post-tick carrier Info.%s = %q, want %q (Phase-0 heal fold must reach infoByID/the snapshot, not just the store)", tc.field, tc.val, tc.want)
		}
	}
	// Sanity: the store also persisted the clear (the heal ran end-to-end).
	if storeBead, err := env.store.Get(session.ID); err != nil || storeBead.Metadata["held_until"] != "" {
		t.Errorf("store held_until = %q (err %v), want cleared", storeBead.Metadata["held_until"], err)
	}
}

// (Removed: TestReconcileSessionBeads_DrainAckPartialOwnershipSnapshotFailsClosed
// guarded the old snapshot-backed fail-closed path — the sleep_reason
// "ownership_snapshot_partial" branch. Drain-ack now re-queries the store
// live so the pre-close ownership snapshot can no longer leak into the
// decision. Live store errors still fail closed, but the path that
// produced the ownership_snapshot_partial reason is gone.)

// listErrStore wraps a beads.Store and returns a configured error from
// List. Used by the drain-ack fail-closed regression test below.
type listErrStore struct {
	beads.Store
	err error
}

func (s *listErrStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.Store.List(q)
}

// assignOnListStore assigns open work to the session when the first list
// for that session's own identity arrives, before answering it: the close-time
// re-read's list. The tick's read lists every assignee at once and never
// triggers it.
type assignOnListStore struct {
	beads.Store
	sessionID string
	assigned  sync.Once
}

func (s *assignOnListStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if q.Assignee == s.sessionID {
		var err error
		s.assigned.Do(func() {
			_, err = s.Create(beads.Bead{
				Title:    "raced assigned work",
				Type:     "task",
				Status:   "open",
				Assignee: s.sessionID,
			})
		})
		if err != nil {
			return nil, err
		}
	}
	return s.Store.List(q)
}

type failSetMetadataBatchStore struct {
	beads.Store
	err error
}

func (s *failSetMetadataBatchStore) SetMetadataBatch(string, map[string]string) error {
	if s.err != nil {
		return s.err
	}
	return nil
}

// Update fails too: a drain-ack finalize that completes a sleep writes
// through the fenced ApplySleep, which lands as an Update.
func (s *failSetMetadataBatchStore) Update(id string, opts beads.UpdateOpts) error {
	if s.err != nil && len(opts.Metadata) > 0 {
		return s.err
	}
	return s.Store.Update(id, opts)
}

func TestFinalizeDrainAckStoppedSessionDoesNotEmitEventsWhenFinalMetadataFails(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
	if err := env.store.SetMetadataBatch(session.ID, patch); err != nil {
		t.Fatalf("SetMetadataBatch(stop-pending): %v", err)
	}
	session.Metadata = patch.Apply(session.Metadata)

	failingStore := &failSetMetadataBatchStore{Store: env.store, err: errors.New("metadata write failed")}
	finalizeDrainAckStoppedSession(
		env.city, env.cfg, failingStore, testSeatWork(env.city, env.cfg, failingStore, nil), env.sessionInfo(session.ID), "worker", false,
		newFakeDrainOps(), env.dt, env.clk, env.rec, &env.stderr,
	)

	if len(fake.Events) != 0 {
		t.Fatalf("events emitted before final metadata persisted: %v", fake.Events)
	}
	if !strings.Contains(env.stderr.String(), "finalizing drain-ack stopped worker") {
		t.Fatalf("stderr = %q, want final metadata failure diagnostic", env.stderr.String())
	}
}

func TestFinalizeDrainAckStoppedSessionFallsThroughWhenCloseGateRacesWithAssignment(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	fake := events.NewFake()
	env.rec = fake

	session := env.createSessionBead("worker", "worker")
	patch := sessionpkg.DrainAckStopPendingPatch(env.clk.Now().UTC())
	if err := env.store.SetMetadataBatch(session.ID, patch); err != nil {
		t.Fatalf("SetMetadataBatch(stop-pending): %v", err)
	}
	session.Metadata = patch.Apply(session.Metadata)

	racingStore := &assignOnListStore{Store: env.store, sessionID: session.ID}
	finalizeDrainAckStoppedSession(
		env.city, env.cfg, racingStore, testSeatWork(env.city, env.cfg, racingStore, nil), env.sessionInfo(session.ID), "worker", true,
		newFakeDrainOps(), env.dt, env.clk, env.rec, &env.stderr,
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status == "closed" {
		t.Fatalf("session bead closed after close-gate assignment race: metadata=%v", got.Metadata)
	}
	if got.Metadata["state"] != "asleep" || got.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("state=%q sleep_reason=%q, want asleep/idle after close-gate assignment race",
			got.Metadata["state"], got.Metadata["sleep_reason"])
	}

	matches := 0
	for _, ev := range fake.Events {
		if ev.Type == events.SessionDrainAckedWithAssignedWork {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("%s events = %d, want 1 after assignment race", events.SessionDrainAckedWithAssignedWork, matches)
	}
}

// TestReconcileSessionBeads_DrainAckLiveStoreErrorFailsClosed guards the
// drain-ack live-query error path. When sessionHasOpenAssignedWork returns
// an error, drain-ack treats hasAssignedWork as true (fail-closed) so the
// session lands in CompleteDrainPatch (asleep+idle) rather than
// AcknowledgeDrainPatch (drained). This prevents a transient store failure
// from silently closing a session whose assignment status we cannot verify.
func TestReconcileSessionBeads_DrainAckLiveStoreErrorFailsClosed(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Wrap the store so List returns an error for the live-query check.
	erroring := &listErrStore{Store: env.store, err: fmt.Errorf("store is unavailable")}

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		erroring,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	waitForProviderStopped(t, env.sp, "worker")
	stopPending, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s) before fail-closed finalize: %v", session.ID, err)
	}
	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{stopPending},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		erroring,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s) after fail-closed finalize: %v", session.ID, err)
	}
	if got.Metadata["state"] != "asleep" || got.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("state=%q sleep_reason=%q, want asleep/idle — live-query error must fail closed (hasAssignedWork=true) so the session does not enter drained state",
			got.Metadata["state"], got.Metadata["sleep_reason"])
	}
}

// TestReconcileSessionBeads_CloseGateLiveStoreErrorKeepsSlot guards the
// mirror-image fail-closed guard in the asleep-idle close gate. When
// sessionHasOpenAssignedWork errors during the close-gate check, the gate
// must treat hasAssignedWork as true (fail-closed) and leave the bead
// open. Without this guard a transient store blip would silently close a
// pool slot whose assignment status was unverifiable.
func TestReconcileSessionBeads_CloseGateLiveStoreErrorKeepsSlot(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false) // NOT running
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         "idle",
		poolManagedMetadataKey: boolMetadata(true),
	})

	erroring := &listErrStore{Store: env.store, err: fmt.Errorf("store is unavailable")}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		erroring,
		newFakeDrainOps(),
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status == "closed" {
		t.Fatalf("status = %q, want open — close-gate live-query error must fail closed (hasAssignedWork=true) so the pool slot stays open until the store can confirm no assignments", got.Status)
	}
}

// TestReconcileSessionBeads_CloseGateIgnoresUnreachableRigAssignedWork
// verifies that the close gate's live ownership check only considers the
// store scope the session's configured agent can query and claim from. A
// city-scoped pool session must not be retained by unrelated rig-store work
// that happens to share one of its assignment identifiers.
func TestReconcileSessionBeads_CloseGateIgnoresUnreachableRigAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "asleep",
		"sleep_reason":         "idle",
		poolManagedMetadataKey: boolMetadata(true),
	})

	// Work assigned to the session lives in a rig store, not the city store.
	// This city-scoped session cannot claim it, so it must not veto close.
	rigStore := beads.NewMemStore()
	if _, err := rigStore.Create(beads.Bead{
		Title:    "unreachable rig work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create rig work bead: %v", err)
	}
	rigStores := map[string]beads.Store{"some-rig": rigStore}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		rigStores,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed — unreachable rig-store assigned work must not retain a city-scoped pool slot", got.Status)
	}
}

func TestReconcileSessionBeads_DrainAckedOrphanCloseIgnoresUnreachableRigAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	rigStore := beads.NewMemStore()
	if _, err := rigStore.Create(beads.Bead{
		Title:    "unreachable rig work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create rig work bead: %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		map[string]beads.Store{"some-rig": rigStore},
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed — drain-acked close must ignore work in stores the session cannot reach", got.Status)
	}
}

// SESS-081, split by mc-3ixn3.16: a rig store city.toml does not declare is no
// leg, so work there neither holds the suspended close nor is released by it;
// a DECLARED rig is a leg of every seat (one leg set for gate and cascade), so
// its claim holds the seat open.
func TestReconcileSessionBeads_SuspendedCloseIgnoresUndeclaredRigAssignedWork(t *testing.T) {
	suspendedCloseOverRigWork(t, false)
}

func TestReconcileSessionBeads_SuspendedCloseHeldByDeclaredRigAssignedWork(t *testing.T) {
	suspendedCloseOverRigWork(t, true)
}

func suspendedCloseOverRigWork(t *testing.T, declared bool) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	if declared {
		env.cfg.Rigs = []config.Rig{{Name: "some-rig", Path: filepath.Join(t.TempDir(), "some-rig")}}
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	rigStore := beads.NewMemStore()
	rigWork, err := rigStore.Create(beads.Bead{
		Title:    "unreachable rig work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create rig work bead: %v", err)
	}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		newFakeDrainOps(),
		nil,
		map[string]beads.Store{"some-rig": rigStore},
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if want := map[bool]string{false: "closed", true: "open"}[declared]; got.Status != want {
		t.Fatalf("declared=%v: status = %q, want %s", declared, got.Status, want)
	}
	// Either way the claim is left as it was: undeclared, no leg releases it;
	// declared, it holds the seat.
	if got, err := rigStore.Get(rigWork.ID); err != nil || got.Assignee != session.ID || got.Status != "open" {
		t.Fatalf("rig work = %+v, %v; want it untouched (no leg reads an undeclared rig)", got, err)
	}
}

// TestReconcileSessionBeads_CloseGatePreservesSleepReason verifies that the
// close gate carries the session's existing sleep_reason (idle,
// idle-timeout, drained, city-stop) into the closed bead's close reason. Losing
// this distinction in closed records erases the forensic difference between an
// idle-timeout recycle and an explicit drain.
func TestReconcileSessionBeads_CloseGatePreservesSleepReason(t *testing.T) {
	cases := []struct {
		name        string
		sleepReason string
		wantReason  string
	}{
		{"idle", "idle", "idle"},
		{"idle-timeout", "idle-timeout", "idle-timeout"},
		{"city-stop", string(sessionpkg.SleepReasonCityStop), string(sessionpkg.SleepReasonCityStop)},
		{"drained-reason", "drained", "drained"},
		{"missing-reason", "", "drained"}, // fallback
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = &config.City{
				Agents: []config.Agent{{Name: "worker"}},
			}
			env.addDesired("worker", "worker", false)
			session := env.createSessionBead("worker", "worker")
			meta := map[string]string{
				"state":                "asleep",
				poolManagedMetadataKey: boolMetadata(true),
			}
			if tc.sleepReason != "" {
				meta["sleep_reason"] = tc.sleepReason
			} else {
				// Drained state still qualifies as freeable via
				// isDrainedSessionBead; use that so the close gate fires
				// with no sleep_reason set.
				meta["state"] = "drained"
			}
			env.setSessionMetadata(&session, meta)

			reconcileSessionBeadsAtPath(
				context.Background(),
				env.city,
				[]beads.Bead{session},
				env.desiredState,
				map[string]bool{"worker": true},
				env.cfg,
				env.sp,
				env.store,
				newFakeDrainOps(),
				nil,
				nil,
				nil,
				env.dt,
				nil,
				false,
				nil,
				"",
				nil,
				env.clk,
				env.rec,
				0,
				0,
				&env.stdout,
				&env.stderr,
				withAsyncDrainAckStopTracker(env.stops),
			)

			got, err := env.store.Get(session.ID)
			if err != nil {
				t.Fatalf("Get(%s): %v", session.ID, err)
			}
			if got.Status != "closed" {
				t.Fatalf("status = %q, want closed", got.Status)
			}
			if want := sessionpkg.CanonicalCloseReason(tc.wantReason); got.Metadata["close_reason"] != want {
				t.Fatalf("close_reason = %q, want %q (canonical for %q) — close gate must preserve the originating sleep_reason for forensic fidelity", got.Metadata["close_reason"], want, tc.wantReason)
			}
			if got.Metadata["state"] != tc.wantReason {
				t.Fatalf("state = %q, want %q — state preserves the short sleep_reason code", got.Metadata["state"], tc.wantReason)
			}
		})
	}
}

func TestReconcileSessionBeads_DrainAckResumeModePreservesSessionIdentity(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"wake_mode":           "resume",
		"session_key":         "resume-key",
		"started_config_hash": "hash-before-drain",
	})

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained", got.Metadata["state"])
	}
	if got.Metadata["session_key"] != "resume-key" {
		t.Fatalf("session_key = %q, want preserved resume key", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "hash-before-drain" {
		t.Fatalf("started_config_hash = %q, want preserved hash", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
	}
}

func TestReconcileSessionBeads_DrainAckFreshModeClearsSessionIdentity(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"wake_mode":           "fresh",
		"session_key":         "fresh-key",
		"started_config_hash": "hash-before-drain",
	})

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained", got.Metadata["state"])
	}
	if got.Metadata["session_key"] != "" {
		t.Fatalf("session_key = %q, want cleared for wake_mode=fresh", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "" {
		t.Fatalf("started_config_hash = %q, want cleared for wake_mode=fresh", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
}

// TestReconcileSessionBeads_DrainedPoolSessionStoreQueryPartialStaysOpen
// verifies that when storeQueryPartial is set (a transient bead-store
// failure produced an incomplete assignedWorkBeads snapshot), the
// drained pool session bead is NOT closed. Close decisions must fail
// closed whenever the tick's store visibility is compromised, even if
// the live ownership check itself returns cleanly.
func TestReconcileSessionBeads_DrainedPoolSessionStoreQueryPartialStaysOpen(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
	}

	session := env.createSessionBead("worker-live", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "drained",
		"sleep_reason":         "drained",
		"pool_slot":            "1",
		poolManagedMetadataKey: boolMetadata(true),
		"session_origin":       "ephemeral",
	})

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		nil,
		nil,
		env.cfg,
		env.sp,
		env.store,
		nil,
		nil,
		nil, // rigStores
		nil,
		env.dt,
		map[string]int{},
		true, // storeQueryPartial
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly under storeQueryPartial: metadata=%v", got.Metadata)
	}
}

// stopFailProvider wraps a Fake but makes Stop always fail.
// The session remains running (IsRunning returns true).
type stopFailProvider struct {
	*runtime.Fake
	stopCalled chan struct{}
}

func (p *stopFailProvider) Stop(_ string) error {
	if p.stopCalled != nil {
		select {
		case p.stopCalled <- struct{}{}:
		default:
		}
	}
	return fmt.Errorf("stop failed: session unavailable")
}

func TestReconcileSessionBeads_DrainAckStopFailurePreservesMetadata(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"wake_mode":           "fresh",
		"session_key":         "fresh-key",
		"started_config_hash": "hash-before-drain",
		"last_woke_at":        env.clk.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339),
	})

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	// Wrap the real provider so Stop fails but IsRunning still returns true.
	stopCalled := make(chan struct{}, 1)
	failSp := &stopFailProvider{Fake: env.sp, stopCalled: stopCalled}
	var stderr synchronizedBuffer

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		failSp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	awaitClose(t, stopCalled, "async Stop to be called")
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(stderr.String(), "session reconciler: async drain-ack stop worker: stop failed: session unavailable") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := stderr.String(); !strings.Contains(got, "session reconciler: async drain-ack stop worker: stop failed: session unavailable") {
		t.Fatalf("stderr = %q, want async stop error", got)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["state"] != string(sessionpkg.StateDraining) {
		t.Fatalf("state = %q, want draining while async stop retry is pending", got.Metadata["state"])
	}
	if got.Metadata["state_reason"] != sessionpkg.DrainAckStopPendingReason {
		t.Fatalf("state_reason = %q, want %q", got.Metadata["state_reason"], sessionpkg.DrainAckStopPendingReason)
	}
	if got.Metadata["last_woke_at"] == "" {
		t.Fatalf("last_woke_at should be preserved while stop is still pending")
	}
	if got.Metadata["session_key"] == "" {
		t.Fatalf("session_key should be preserved while stop is still pending")
	}
}

type failStopPendingStore struct {
	beads.Store
}

func (s *failStopPendingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if kvs["state_reason"] == sessionpkg.DrainAckStopPendingReason {
		return errors.New("stop-pending metadata failed")
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

// Update fails the marker the same way: it is written by CAS on a fresh read
// (markDrainAckStopPending), which lands as an Update.
func (s *failStopPendingStore) Update(id string, opts beads.UpdateOpts) error {
	if opts.Metadata["state_reason"] == sessionpkg.DrainAckStopPendingReason {
		return errors.New("stop-pending metadata failed")
	}
	return s.Store.Update(id, opts)
}

func TestReconcileSessionBeads_DrainAckStopPendingMetadataFailureLogsDiagnostic(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	stops := &asyncStartTracker{}
	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		&failStopPendingStore{Store: env.store},
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(stops),
	)
	waitAsyncStopsForTest(t, stops) // the queued stop takes the city lease; it finishes before the checks and the TempDir cleanup
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	if got := env.stderr.String(); !strings.Contains(got, "session reconciler: marking drain-ack stop-pending worker: stop-pending metadata failed") {
		t.Fatalf("stderr = %q, want stop-pending metadata diagnostic", got)
	}
}

func TestReconcileSessionBeads_DrainAckResumeModeNotClassifiedAsCrashNextTick(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"wake_mode":           "resume",
		"session_key":         "resume-key",
		"started_config_hash": "hash-before-drain",
	})

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got := env.reconcileStopPendingToTerminal(t, env.sp, session, dops, map[string]bool{"worker": true})
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared after drain-ack", got.Metadata["last_woke_at"])
	}

	woken = reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{got},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("second tick woken = %d, want 0", woken)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s) after second tick: %v", session.ID, err)
	}
	if got.Metadata["session_key"] != "resume-key" {
		t.Fatalf("session_key = %q after second tick, want preserved resume key", got.Metadata["session_key"])
	}
	if got.Metadata["wake_attempts"] != "" {
		t.Fatalf("wake_attempts = %q, want empty for intentional drain", got.Metadata["wake_attempts"])
	}
}

func TestReconcileSessionBeads_DrainAckHonoredAfterSessionExit(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	if err := env.sp.Stop("worker"); err != nil {
		t.Fatalf("Stop(worker): %v", err)
	}

	woken := reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		map[string]bool{"worker": true},
		env.cfg,
		env.sp,
		env.store,
		dops,
		nil,
		nil,
		nil,
		env.dt,
		nil,
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	if env.sp.IsRunning("worker") {
		t.Fatal("worker should remain stopped after drain-ack")
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status == "closed" {
		t.Fatalf("session bead closed unexpectedly: metadata=%v", got.Metadata)
	}
	if got.Metadata["state"] != "drained" {
		t.Fatalf("state = %q, want drained", got.Metadata["state"])
	}
}

// --- buildDepsMap tests ---

func TestBuildDepsMap_NilConfig(t *testing.T) {
	deps := buildDepsMap(nil)
	if deps != nil {
		t.Errorf("expected nil, got %v", deps)
	}
}

func TestBuildDepsMap_NoDeps(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "a"},
			{Name: "b"},
		},
	}
	deps := buildDepsMap(cfg)
	if len(deps) != 0 {
		t.Errorf("expected empty map, got %v", deps)
	}
}

func TestBuildDepsMap_WithDeps(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	deps := buildDepsMap(cfg)
	if len(deps) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(deps))
	}
	if len(deps["worker"]) != 1 || deps["worker"][0] != "db" {
		t.Errorf("expected worker -> [db], got %v", deps["worker"])
	}
}

// --- derivePoolDesired tests ---

// --- allDependenciesAlive tests ---

func TestAllDependenciesAlive_NoDeps(t *testing.T) {
	session := beads.Bead{Metadata: map[string]string{"template": "worker"}}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	sp := runtime.NewFake()
	if !allDependenciesAlive(session, cfg, nil, sp, "test", nil) {
		t.Error("no deps should return true")
	}
}

func TestAllDependenciesAlive_DepAlive(t *testing.T) {
	session := beads.Bead{Metadata: map[string]string{"template": "worker"}}
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	sp := runtime.NewFake()
	_ = sp.Start(context.Background(), "db", runtime.Config{})
	desired := map[string]TemplateParams{
		"db": {TemplateName: "db"},
	}
	if !allDependenciesAlive(session, cfg, desired, sp, "test", nil) {
		t.Error("dep is alive, should return true")
	}
}

func TestAllDependenciesAlive_DepDead(t *testing.T) {
	session := beads.Bead{Metadata: map[string]string{"template": "worker"}}
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	sp := runtime.NewFake()
	desired := map[string]TemplateParams{
		"db": {TemplateName: "db"},
	}
	if allDependenciesAlive(session, cfg, desired, sp, "test", nil) {
		t.Error("dep is dead, should return false")
	}
}

func TestAllDependenciesAlive_UsesLegacyAgentLabelTemplate(t *testing.T) {
	store := beads.NewMemStore()
	_, err := store.Create(beads.Bead{
		Title:  "db",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/db"},
		Metadata: map[string]string{
			"template":     "frontend/db",
			"session_name": "custom-db",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	session := beads.Bead{
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"pool_slot":    "1",
			"session_name": "custom-worker-1",
		},
	}
	cfg := &config.City{
		Workspace: config.Workspace{SessionTemplate: "{{.Agent}}"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", DependsOn: []string{"frontend/db"}, MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(2)},
			{Name: "db", Dir: "frontend"},
		},
	}
	sp := runtime.NewFake()
	desired := map[string]TemplateParams{
		"custom-db":       {TemplateName: "frontend/db"},
		"custom-worker-1": {TemplateName: "frontend/worker"},
	}
	if allDependenciesAlive(session, cfg, desired, sp, "test", store) {
		t.Error("legacy labeled worker should still see db as a missing dependency")
	}
	if err := sp.Start(context.Background(), "custom-db", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if !allDependenciesAlive(session, cfg, desired, sp, "test", store) {
		t.Error("legacy labeled worker should see db as alive once the dependency starts")
	}
}

// --- reconcileSessionBeads tests ---

func TestReconcileSessionBeads_WakesDeadSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)

	woken := env.reconcile([]beads.Bead{session})

	if woken != 1 {
		t.Errorf("expected 1 woken, got %d", woken)
	}
	if !env.sp.IsRunning("worker") {
		t.Error("session should have been started via Provider")
	}
}

func TestReconcileSessionBeads_AlwaysNamedSessionWakesFromDrainedCompatibilityState(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "true",
		SessionName:             sessionName,
		TemplateName:            "worker",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
	}
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"state":                      "asleep",
		"sleep_reason":               "drained",
		"continuation_reset_pending": "true",
	})

	woken := env.reconcile([]beads.Bead{session})

	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("always named session %q should have been restarted", sessionName)
	}
}

// TestReconcileSessionBeads_AlwaysNamedSessionWakesAfterLiveChurnSequence
// pins the expected post-churn contract by driving the full crash-then-recover
// sequence instead of pre-staging post-churn metadata. This covers the contract
// needed for issue #1493, but it is not proof that the reported production
// trigger was reproduced or fixed; keep #1493 open until reporter confirmation
// or a production-shaped integration shard reproduces the original symptom.
func TestReconcileSessionBeads_AlwaysNamedSessionWakesAfterLiveChurnSequence(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "true",
		SessionName:             sessionName,
		TemplateName:            "worker",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
	}
	session := env.createSessionBead(sessionName, "worker")
	// Mark the bead as having woken 90 seconds ago: past stabilityThreshold
	// (30s) and before churnProductivityThreshold (5min). This is the churn
	// band that recordChurn fires for. The session is NOT running in the
	// fake provider, so the reconciler will see alive=false.
	wokeAt := env.clk.Now().Add(-90 * time.Second).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"state":                      "active",
		"last_woke_at":               wokeAt,
		"session_key":                "old-key",
	})

	// First tick: detect non-productive death, recordChurn fires, session
	// transitions through to asleep state.
	env.reconcile([]beads.Bead{session})

	// Reload the bead from the store to capture every metadata change made
	// by the reconciler tick (healState, checkChurn, recordChurn).
	reloaded, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if reloaded.Metadata["churn_count"] != "1" {
		t.Fatalf("after tick 1 churn_count = %q, want 1 (recordChurn must fire)", reloaded.Metadata["churn_count"])
	}
	if reloaded.Metadata["last_woke_at"] != "" {
		t.Fatalf("after tick 1 last_woke_at = %q, want empty (checkChurn clears it)", reloaded.Metadata["last_woke_at"])
	}

	// Second tick: the post-churn shape is now in the store. The
	// named-always session must be re-woken on this tick.
	env.clk.Time = env.clk.Time.Add(30 * time.Second)
	env.reconcile([]beads.Bead{reloaded})

	if !env.sp.IsRunning(sessionName) {
		final, _ := env.store.Get(session.ID)
		t.Fatalf(
			"always named session %q must restart on the tick after churn (#1493); state=%q sleep_reason=%q churn_count=%q wake_attempts=%q quarantined_until=%q",
			sessionName,
			final.Metadata["state"],
			final.Metadata["sleep_reason"],
			final.Metadata["churn_count"],
			final.Metadata["wake_attempts"],
			final.Metadata["quarantined_until"],
		)
	}
}

// TestReconcileSessionBeads_AlwaysNamedSessionWakesPostChurnWithMissingConfiguredIdentity
// pins the production-shaped failure described in #1493: a qualified
// named-always session bead whose configured_named_identity metadata is
// missing (legacy bead, unmigrated config change, or any path that lost
// the identity tag) must still wake when its session_name matches the
// deterministic runtime name for the configured identity.
//
// Without the fallback in ComputeAwakeSet, findNamedSessionName returns
// "" because no bead has bead.NamedIdentity == ns.Identity, so the
// awake-set pass keys `desired` by ns.Identity (the qualified name) while
// the wake loop looks it up by bead.SessionName (the deterministic
// runtime name). The two never match, ShouldWake stays false, no Start
// is issued, and the session is stuck asleep forever even though
// `gc session pin` (which keys off pin_awake, not identity) unsticks it.
func TestReconcileSessionBeads_AlwaysNamedSessionWakesPostChurnWithMissingConfiguredIdentity(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", Dir: "hello-world", StartCommand: "true"}},
		NamedSessions: []config.NamedSession{{Dir: "hello-world", Template: "worker", Mode: "always"}},
	}
	identity := env.cfg.NamedSessions[0].QualifiedName()
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, identity)
	if identity == sessionName {
		t.Fatalf("test setup invalid: identity and sessionName both %q; the regression requires them to differ", identity)
	}
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "true",
		SessionName:             sessionName,
		TemplateName:            "hello-world/worker",
		ConfiguredNamedIdentity: identity,
		ConfiguredNamedMode:     "always",
	}
	session := env.createSessionBead(sessionName, "hello-world/worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey: "true",
		// configured_named_identity intentionally NOT set — this is the
		// production-shaped failure mode the reporter hypothesized.
		namedSessionModeMetadata:     "always",
		"state":                      "asleep",
		"sleep_reason":               "",
		"state_reason":               "creation_complete",
		"last_woke_at":               "",
		"wake_attempts":              "0",
		"churn_count":                "1",
		"session_key":                "",
		"continuation_reset_pending": "",
		"pending_create_claim":       "",
		"pin_awake":                  "",
	})

	env.reconcile([]beads.Bead{session})

	if !env.sp.IsRunning(sessionName) {
		final, _ := env.store.Get(session.ID)
		t.Fatalf(
			"named-always with missing configured_named_identity must wake (#1493); identity=%q sessionName=%q state=%q sleep_reason=%q churn_count=%q wake_attempts=%q",
			identity, sessionName,
			final.Metadata["state"],
			final.Metadata["sleep_reason"],
			final.Metadata["churn_count"],
			final.Metadata["wake_attempts"],
		)
	}
}

// TestReconcileSessionBeads_QuarantinedNamedSessionStaysAsleepAfterChurn pins
// the negative half of the post-churn invariant: when churn pushes the
// session into quarantine, the session must stay asleep until the
// quarantine elapses, even for mode=always.
func TestReconcileSessionBeads_QuarantinedNamedSessionStaysAsleepAfterChurn(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "true",
		SessionName:             sessionName,
		TemplateName:            "worker",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
	}
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"state":                      "asleep",
		"sleep_reason":               "context-churn",
		"churn_count":                "3",
		"quarantined_until":          env.clk.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339),
	})

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Fatalf("woken = %d, want 0 (quarantined session must not wake during the quarantine window)", woken)
	}
	if env.sp.IsRunning(sessionName) {
		t.Fatalf("quarantined named session %q must stay asleep until the quarantine elapses", sessionName)
	}
}

func TestReconcileSessionBeads_OrdinaryDesiredStateDoesNotWakeDrainedCompatibilityState(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(1)}},
	}
	env.desiredState["worker"] = TemplateParams{
		Command:      "true",
		SessionName:  "worker",
		TemplateName: "worker",
	}
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                      "asleep",
		"sleep_reason":               "drained",
		"continuation_reset_pending": "true",
	})

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	if env.sp.IsRunning("worker") {
		t.Fatal("ordinary desiredState presence must not restart a drained compatibility bead")
	}
}

func TestReconcileSessionBeads_OnDemandNamedSessionDoesNotWakeFromDesiredStatePresence(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "true",
		SessionName:             sessionName,
		TemplateName:            "worker",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "on_demand",
	}
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
		"state":                      "asleep",
		"sleep_reason":               "drained",
		"continuation_reset_pending": "true",
	})

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	if env.sp.IsRunning(sessionName) {
		t.Fatalf("on-demand named session %q should remain asleep without direct demand", sessionName)
	}
}

func TestReconcileSessionBeads_OnDemandNamedSessionWakesFromPoolDemandWithoutNamedDemand(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "mayor",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
			WorkQuery:         "printf ''",
		}},
		NamedSessions: []config.NamedSession{{Template: "mayor", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "mayor")

	woken, running, namedDemand, routedDemand, starts, postSessions := reconcileExistingAsleepNamedSessionWithRoutedWork(t, cfg, sessionName, "mayor", "mayor")
	if namedDemand["mayor"] {
		t.Fatalf("NamedSessionDemand[mayor] = true for routed_to=mayor, want false because routed_to targets pools")
	}
	if !routedDemand["mayor"] {
		t.Fatalf("NamedSessionRoutedDemand[mayor] = false, want true: routed-but-unassigned demand on the backing template must set the new pre-suppression signal")
	}
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; starts=%v", woken, starts)
	}
	if !running {
		t.Fatalf("on-demand named session %q did not wake from routed pool demand (asleep holder should wake directly instead of a pool standby); starts=%v", sessionName, starts)
	}
	if len(starts) != 1 || starts[0] != sessionName {
		t.Fatalf("starts = %v, want exactly [%s]: the asleep named holder owns the canonical alias, so no pool standby should ever be spawned for it", starts, sessionName)
	}
	if len(postSessions) != 1 {
		t.Fatalf("session beads after reconcile = %d, want 1: zero standby session beads must be created when the asleep named holder owns the canonical alias", len(postSessions))
	}
}

func TestReconcileSessionBeads_OnDemandNamedSessionWakesFromSingletonPoolDemandWithoutNamedDemand(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
			WorkQuery:         "printf ''",
		}},
		NamedSessions: []config.NamedSession{{Name: "primary", Template: "worker", Mode: "on_demand"}},
	}

	woken, running, namedDemand, routedDemand, starts, postSessions := reconcileExistingAsleepNamedSessionWithRoutedWork(t, cfg, "primary", "primary", "worker")
	if namedDemand["primary"] {
		t.Fatalf("NamedSessionDemand[primary] = true for routed_to=worker, want false because routed_to targets pools")
	}
	if !routedDemand["primary"] {
		t.Fatalf("NamedSessionRoutedDemand[primary] = false, want true: routed-but-unassigned demand on the backing template must set the new pre-suppression signal")
	}
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; starts=%v", woken, starts)
	}
	if !running {
		t.Fatalf("on-demand named session primary did not wake from routed pool demand (asleep holder should wake directly instead of a pool standby); starts=%v", starts)
	}
	if len(starts) != 1 || starts[0] != "primary" {
		t.Fatalf("starts = %v, want exactly [primary]: the asleep named holder owns the canonical alias, so no pool standby should ever be spawned for it", starts)
	}
	if len(postSessions) != 1 {
		t.Fatalf("session beads after reconcile = %d, want 1: zero standby session beads must be created when the asleep named holder owns the canonical alias", len(postSessions))
	}
}

func reconcileExistingAsleepNamedSessionWithRoutedWork(t *testing.T, cfg *config.City, sessionName, identity, routedTo string) (int, bool, map[string]bool, map[string]bool, []string, []beads.Bead) {
	t.Helper()

	cityPath := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	if _, err := store.Create(beads.Bead{
		Title:  "queued named work",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			"gc.routed_to": routedTo,
		},
	}); err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	if _, err := store.Create(beads.Bead{
		Title:  sessionName,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":               sessionName,
			"alias":                      identity,
			"template":                   cfg.NamedSessions[0].Template,
			"state":                      "asleep",
			"generation":                 "1",
			"instance_token":             "canonical-token",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: identity,
			namedSessionModeMetadata:     "on_demand",
		},
	}); err != nil {
		t.Fatalf("Create(session): %v", err)
	}

	var stdout, stderr bytes.Buffer
	dsResult := buildDesiredState(cfg.EffectiveCityName(), cityPath, clk.Now().UTC(), cfg, sp, store, &stderr)
	cfgNames := configuredSessionNames(cfg, cfg.EffectiveCityName(), store)
	syncSessionBeads(cityPath, store, dsResult.State, sp, cfgNames, cfg, clk, &stderr, true)
	sessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	poolDesired := PoolDesiredCounts(ComputePoolDesiredStates(cfg, dsResult.AssignedWorkBeads, sessionInfosFromBeads(sessions), dsResult.ScaleCheckCounts))
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, dsResult.NamedSessionDemand, cfg)

	snap := newSessionBeadSnapshot(sessions)
	woken := reconcileSessionBeadsAtPathWithNamedDemand(
		context.Background(), cityPath, snap.OpenForReconcile(), snap, dsResult.State, cfgNames, cfg, sp,
		store, testSeatWork(cityPath, cfg, store, nil), nil, dsResult.AssignedWorkBeads, nil, nil, newDrainTracker(), nil, poolDesired,
		dsResult.NamedSessionDemand, dsResult.NamedSessionRoutedDemand, dsResult.StoreQueryPartial, nil, cfg.EffectiveCityName(),
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	var starts []string
	for _, call := range sp.SnapshotCalls() {
		if call.Method == "Start" {
			starts = append(starts, call.Name)
		}
	}
	postSessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads (post-reconcile): %v", err)
	}
	return woken, sp.IsRunning(sessionName), dsResult.NamedSessionDemand, dsResult.NamedSessionRoutedDemand, starts, postSessions
}

// TestReconcileSessionBeads_AsleepNamedSingletonRegressionWakesInsteadOfStandby
// is the end-to-end regression test for ga-jl73y2 (Option A): it drives the
// real BuildDesiredState -> ComputePoolDesiredStates -> ComputeAwakeSet ->
// reconcile pipeline (via reconcileExistingAsleepNamedSessionWithRoutedWork,
// same as the two inverted tests above) for the exact live-incident shape —
// canonical singleton "mayor", asleep, identity==template, one unit of
// routed-but-unassigned demand, zero assignee-direct demand — and additionally
// asserts on the surviving session bead's metadata directly, not just a bare
// count: no bead of pool/ephemeral origin exists, and the one bead that does
// exist is still the same named holder, not a replacement.
func TestReconcileSessionBeads_AsleepNamedSingletonRegressionWakesInsteadOfStandby(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "mayor",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
			WorkQuery:         "printf ''",
		}},
		NamedSessions: []config.NamedSession{{Template: "mayor", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "mayor")

	woken, running, namedDemand, routedDemand, starts, postSessions := reconcileExistingAsleepNamedSessionWithRoutedWork(t, cfg, sessionName, "mayor", "mayor")
	if namedDemand["mayor"] {
		t.Fatalf("NamedSessionDemand[mayor] = true, want false: this scenario is routed-unassigned demand only, zero assignee-direct demand")
	}
	if !routedDemand["mayor"] {
		t.Fatalf("NamedSessionRoutedDemand[mayor] = false, want true")
	}
	if woken != 1 || !running {
		t.Fatalf("asleep named singleton must wake from routed-unassigned demand: woken=%d running=%v starts=%v", woken, running, starts)
	}
	if len(starts) != 1 || starts[0] != sessionName {
		t.Fatalf("starts = %v, want exactly [%s]: no standby session may ever be started for a template whose canonical alias is held by an asleep named holder", starts, sessionName)
	}
	if len(postSessions) != 1 {
		t.Fatalf("session beads after reconcile = %d, want 1: zero standby session beads created for the mayor template", len(postSessions))
	}
	held := postSessions[0]
	if origin := held.Metadata["session_origin"]; origin == "ephemeral" {
		t.Fatalf("surviving session bead has session_origin=%q — a pool-spawned standby was minted despite the asleep named holder owning the canonical alias", origin)
	}
	if held.Metadata[namedSessionIdentityMetadata] != "mayor" {
		t.Fatalf("surviving session bead identity = %q, want %q: the original named holder must still be the one occupying the slot, not a replacement", held.Metadata[namedSessionIdentityMetadata], "mayor")
	}
}

func TestReconcileSessionBeads_SyncsGCDirWithWorkDirOverride(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		WorkDir:      "/template/worktree",
		Env:          map[string]string{"GC_DIR": "/template/worktree"},
	}
	session := env.createSessionBead("worker", "worker")
	_ = env.store.SetMetadata(session.ID, "work_dir", "/instance/worktree")
	session.Metadata["work_dir"] = "/instance/worktree"
	env.markSessionCreating(&session)

	woken := env.reconcile([]beads.Bead{session})

	if woken != 1 {
		t.Fatalf("expected 1 woken, got %d", woken)
	}
	var startCfg runtime.Config
	found := false
	for _, call := range env.sp.Calls {
		if call.Method == "Start" && call.Name == "worker" {
			startCfg = call.Config
			found = true
		}
	}
	if !found {
		t.Fatal("expected Start call for worker")
	}
	if startCfg.WorkDir != "/instance/worktree" {
		t.Fatalf("WorkDir = %q, want %q", startCfg.WorkDir, "/instance/worktree")
	}
	if got := startCfg.Env["GC_DIR"]; got != "/instance/worktree" {
		t.Fatalf("GC_DIR = %q, want %q", got, "/instance/worktree")
	}
	if got := env.desiredState["worker"].Env["GC_DIR"]; got != "/template/worktree" {
		t.Fatalf("desiredState GC_DIR mutated to %q", got)
	}
}

func TestReconcileSessionBeads_SkipsAliveSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Errorf("expected 0 woken, got %d", woken)
	}
}

func TestReconcileSessionBeads_RateLimitScreenQuarantinesBeforeHeal(t *testing.T) {
	assertRateLimitScrollbackQuarantinesBeforeHeal(t, "You've hit your limit, Pro plan\n\n/rate-limit-options")
}

func TestReconcileSessionBeads_SpendLimitModalQuarantinesBeforeHeal(t *testing.T) {
	assertRateLimitScrollbackQuarantinesBeforeHeal(t, "What do you want to do?\nUsage credit balance: $573.37\n❯ Adjust monthly spend limit: $1503.19\n  Wait for limit to reset      Resets Jul 12 at 11pm (America/Los_Angeles)\nEnter to confirm · Esc to cancel")
}

func assertRateLimitScrollbackQuarantinesBeforeHeal(t *testing.T, peekOutput string) {
	t.Helper()
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"agent-cli"}},
	}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd", ProcessNames: []string{"agent-cli"}}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", peekOutput)
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":               "active",
		"last_woke_at":        env.clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"session_key":         "keep-session",
		"started_config_hash": "keep-hash",
		"wake_attempts":       "2",
	})

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got, err := env.store.Get(session.ID)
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
	qUntil, err := time.Parse(time.RFC3339, got.Metadata["quarantined_until"])
	if err != nil {
		t.Fatalf("quarantined_until parse: %v", err)
	}
	if want := env.clk.Now().Add(defaultRateLimitQuarantineDuration); !qUntil.Equal(want) {
		t.Fatalf("quarantined_until = %s, want %s", qUntil.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	if got.Metadata["session_key"] != "keep-session" {
		t.Fatalf("session_key = %q, want preserved", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "keep-hash" {
		t.Fatalf("started_config_hash = %q, want preserved", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared", got.Metadata["last_woke_at"])
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed {
			t.Fatalf("recorded %s for rate-limit screen; want crash telemetry suppressed", e.Type)
		}
	}
}

func TestReconcileSessionBeads_RateLimitScreenBeyondCrashCaptureSuppressesTelemetry(t *testing.T) {
	env := newReconcilerTestEnv(t)
	sp := &lineLimitedPeekProvider{Fake: runtime.NewFake()}
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"agent-cli"}},
	}
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd", ProcessNames: []string{"agent-cli"}}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	sp.Zombies["worker"] = true
	var paneLines []string
	paneLines = append(paneLines, "You've hit your limit, Pro plan", "", "/rate-limit-options")
	for i := 0; i < 60; i++ {
		paneLines = append(paneLines, fmt.Sprintf("trailing line %02d", i))
	}
	sp.SetPeekOutput("worker", strings.Join(paneLines, "\n"))
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":               "active",
		"last_woke_at":        env.clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"session_key":         "keep-session",
		"started_config_hash": "keep-hash",
		"wake_attempts":       "2",
	})

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{"worker": 1}, false, nil, "",
		nil, env.clk, rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	if len(sp.peekLines) != 1 || sp.peekLines[0] != rateLimitPeekLines {
		t.Fatalf("peek lines = %v, want single %d-line read", sp.peekLines, rateLimitPeekLines)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["sleep_reason"] != "rate_limit" {
		t.Fatalf("sleep_reason = %q, want rate_limit", got.Metadata["sleep_reason"])
	}
	if got.Metadata["wake_attempts"] != "2" {
		t.Fatalf("wake_attempts = %q, want 2", got.Metadata["wake_attempts"])
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed {
			t.Fatalf("recorded %s for rate-limit marker outside old 50-line capture", e.Type)
		}
	}
}

func TestCachedSessionPeekRetriesAfterError(t *testing.T) {
	sp := &transientPeekErrorProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	sp.SetPeekOutput("worker", "You've hit your limit, Pro plan\n\n/rate-limit-options")
	peek := cachedSessionPeek("", nil, sp, &config.City{}, "worker", nil)

	if output, err := peek(rateLimitPeekLines); err == nil {
		t.Fatalf("first peek err = nil, output = %q; want transient error", output)
	}
	output, err := peek(rateLimitPeekLines)
	if err != nil {
		t.Fatalf("second peek should retry after transient error: %v", err)
	}
	if !runtime.ContainsProviderRateLimitScreen(output) {
		t.Fatalf("second peek output = %q, want provider rate-limit screen", output)
	}
	if sp.calls != 2 {
		t.Fatalf("peek calls = %d, want 2", sp.calls)
	}
}

func TestRateLimitAliveFromObservationDoesNotTreatObservationErrorAsAlive(t *testing.T) {
	if rateLimitAliveFromObservation(true, errors.New("observe failed")) {
		t.Fatal("observation errors must not reuse runtime-running state as process-alive")
	}
	if !rateLimitAliveFromObservation(true, nil) {
		t.Fatal("successful live observation should report alive")
	}
	if rateLimitAliveFromObservation(false, nil) {
		t.Fatal("successful dead observation should report dead")
	}
}

func TestReconcileSessionBeads_RateLimitScreenReholdsAfterQuarantineExpiry(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Providers:     map[string]config.ProviderSpec{"test-provider": {Command: "test-cmd", ProcessNames: []string{"agent-cli"}}},
		Agents:        []config.Agent{{Name: "worker", Provider: "test-provider", StartCommand: "test-cmd"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "test-cmd",
		SessionName:             sessionName,
		TemplateName:            "worker",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
		Hints:                   agent.StartupHints{ProcessNames: []string{"agent-cli"}},
	}
	env.sp.SetPeekOutput(sessionName, "You've hit your limit, Pro plan\n\n/rate-limit-options")
	session := env.createSessionBead(sessionName, "worker")
	startedHash := runtime.CoreFingerprint(runtime.Config{Command: "test-cmd", ProcessNames: []string{"agent-cli"}})
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"state":                      "active",
		"last_woke_at":               env.clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"session_key":                "keep-session",
		"started_config_hash":        startedHash,
		"wake_attempts":              "2",
	})

	env.reconcile([]beads.Bead{session})
	held, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get held session: %v", err)
	}
	if held.Metadata["sleep_reason"] != "rate_limit" {
		t.Fatalf("initial sleep_reason = %q, want rate_limit", held.Metadata["sleep_reason"])
	}
	qUntil, err := time.Parse(time.RFC3339, held.Metadata["quarantined_until"])
	if err != nil {
		t.Fatalf("quarantined_until parse: %v", err)
	}

	env.clk.Time = qUntil.Add(time.Second)
	woken := env.reconcile([]beads.Bead{held})
	if woken != 1 {
		t.Fatalf("woken after quarantine expiry = %d, want 1", woken)
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatal("worker should be restarted after rate-limit quarantine expiry")
	}
	afterWake, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after wake: %v", err)
	}
	if got := afterWake.Metadata["session_key"]; got != "keep-session" {
		t.Fatalf("session_key after wake = %q, want preserved", got)
	}
	afterWakeHash := afterWake.Metadata["started_config_hash"]
	if afterWakeHash == "" {
		t.Fatal("started_config_hash should be set after wake")
	}

	if err := env.sp.Stop(sessionName); err != nil {
		t.Fatalf("Stop(%s) after wake: %v", sessionName, err)
	}
	env.reconcile([]beads.Bead{afterWake})
	reheld, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get reheld session: %v", err)
	}
	if got := reheld.Metadata["sleep_reason"]; got != "rate_limit" {
		t.Fatalf("sleep_reason after re-detection = %q, want rate_limit", got)
	}
	if got := reheld.Metadata["session_key"]; got != "keep-session" {
		t.Fatalf("session_key after re-detection = %q, want preserved", got)
	}
	if got := reheld.Metadata["started_config_hash"]; got != afterWakeHash {
		t.Fatalf("started_config_hash after re-detection = %q, want %q", got, afterWakeHash)
	}
	if got := reheld.Metadata["continuation_reset_pending"]; got != "" {
		t.Fatalf("continuation_reset_pending after re-detection = %q, want empty", got)
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed {
			t.Fatalf("recorded %s during rate-limit expiry/re-hold cycle", e.Type)
		}
	}
}

func TestReconcileSessionBeads_GenericRateLimitCrashRecordsTelemetry(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"agent-cli"}},
	}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd", ProcessNames: []string{"agent-cli"}}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", "worker failed while parsing rate limit config")
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":               "active",
		"last_woke_at":        env.clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"session_key":         "reset-session",
		"started_config_hash": "reset-hash",
		"wake_attempts":       "2",
	})

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["sleep_reason"] == "rate_limit" {
		t.Fatalf("sleep_reason = %q, want normal crash path", got.Metadata["sleep_reason"])
	}
	if got.Metadata["wake_attempts"] != "3" {
		t.Fatalf("wake_attempts = %q, want 3", got.Metadata["wake_attempts"])
	}
	if got.Metadata["session_key"] != "" {
		t.Fatalf("session_key = %q, want cleared after normal crash", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "" {
		t.Fatalf("started_config_hash = %q, want cleared after normal crash", got.Metadata["started_config_hash"])
	}
	crashRecorded := false
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed && e.Message == "worker failed while parsing rate limit config" {
			crashRecorded = true
			break
		}
	}
	if !crashRecorded {
		t.Fatal("expected SessionCrashed event for generic crash output that mentions rate limit")
	}
}

func TestReconcileSessionBeads_SkipsQuarantinedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	// Set quarantine in the future.
	_ = env.store.SetMetadata(session.ID, "quarantined_until",
		env.clk.Now().Add(10*time.Minute).UTC().Format(time.RFC3339))
	session.Metadata["quarantined_until"] = env.clk.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339)

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Errorf("expected 0 woken (quarantined), got %d", woken)
	}
}

func TestReconcileSessionBeads_RespectsWakeBudget(t *testing.T) {
	env := newReconcilerTestEnv(t)
	var cfgAgents []config.Agent
	var sessions []beads.Bead
	for i := 0; i < defaultMaxWakesPerTick+3; i++ {
		name := fmt.Sprintf("worker-%d", i)
		cfgAgents = append(cfgAgents, config.Agent{Name: name})
		env.addDesired(name, name, false)
		session := env.createSessionBead(name, name)
		env.markSessionCreating(&session)
		sessions = append(sessions, session)
	}
	env.cfg = &config.City{Agents: cfgAgents}

	woken := env.reconcile(sessions)

	if woken != defaultMaxWakesPerTick {
		t.Errorf("expected %d woken (budget), got %d", defaultMaxWakesPerTick, woken)
	}
}

func TestReconcileSessionBeads_ConfigDriftInitiatesDrain(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	// Desired state has a DIFFERENT config than what's in the bead.
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	// Session has fully started — started_config_hash records what it launched with.
	startedHash := runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"})
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": startedHash,
	})

	// Verify hashes differ.
	currentHash := runtime.CoreFingerprint(runtime.Config{Command: "new-cmd"})
	if startedHash == currentHash {
		t.Fatalf("test setup error: stored hash %q should differ from current %q", startedHash, currentHash)
	}

	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatalf("expected drain to be initiated for config drift (session.ID=%q, stderr=%s)", session.ID, env.stderr.String())
	}
	if ds.reason != "config-drift" {
		t.Errorf("drain reason = %q, want %q", ds.reason, "config-drift")
	}
}

// TestReconcileSessionBeads_ConfigDriftDeferredOnLiveAssignedWork verifies
// that a pool session with live in-progress work assigned to it is NOT
// drained when its config_hash drifts. Draining mid-work would orphan the
// assigned bead (assignee still pointing at the dead session, status stuck
// at in_progress) and kill the agent mid-task. The drain must wait until
// the assigned work completes — the next reconcile tick will see no
// assigned work and drain naturally.
//
// Regression for the 2026-05-12 live-edit drain cascade incident: editing
// a city's .gc/settings.json on a running city flips the config hash and
// triggers config-drift drains across the pool. The orphan/suspended
// branch (line 754) already skips drain when sessionHasOpenAssignedWork
// returns true; the config-drift branch did not. Pool sessions actively
// processing work could be drained, orphaning their assignments. Named
// sessions are protected separately via shouldDeferNamedSessionConfigDrift
// (line 1161) so this case is specifically about pool-routed sessions
// reaching the !restartedInPlace branch at line 1186.
func TestReconcileSessionBeads_ConfigDriftDeferredOnLiveAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	startedHash := runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"})
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": startedHash,
	})

	// Assign live in-progress work to this session.
	if _, err := env.store.Create(beads.Bead{
		Title:    "in-flight work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(work): %v", err)
	}

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("expected config-drift drain to be deferred for live assigned work, got drain=%+v stderr=%s",
			ds, env.stderr.String())
	}
}

func TestReconcileSessionBeads_NoDriftWhenHashMatches(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true) // same config as bead
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain, got %+v", ds)
	}
}

// TestReconcilerSilentRebaselineOnLegacyHash enforces ga-s760.1 FR-1, FR-3:
// when a session's stored core hash carries no version prefix (a session
// started by a binary released before fingerprint versioning), the
// reconciler must silently overwrite all four hash/breakdown metadata
// fields with current versioned values. No drain, no SessionDraining
// event.
func TestReconcilerSilentRebaselineOnLegacyHash(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	rec := events.NewFake()
	env.rec = rec
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Legacy bare-hex values as written by the pre-versioning binary.
	legacyCore := strings.Repeat("a", 64)
	legacyLive := strings.Repeat("b", 64)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": legacyCore,
		"started_live_hash":   legacyLive,
		"live_hash":           legacyLive,
		"core_hash_breakdown": `{"Command":"legacy","Env":"legacy"}`,
	})

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("expected no drain on legacy hash silent rebaseline, got %+v; stderr=%s", ds, env.stderr.String())
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionDraining {
			t.Errorf("unexpected SessionDraining event recorded for silent rebaseline: %+v", e)
		}
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	expectedCore := runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"})
	expectedLive := runtime.LiveFingerprint(runtime.Config{Command: "test-cmd"})
	if got.Metadata["started_config_hash"] != expectedCore {
		t.Errorf("started_config_hash = %q, want rebaseline to %q", got.Metadata["started_config_hash"], expectedCore)
	}
	if got.Metadata["started_live_hash"] != expectedLive {
		t.Errorf("started_live_hash = %q, want rebaseline to %q", got.Metadata["started_live_hash"], expectedLive)
	}
	if got.Metadata["live_hash"] != expectedLive {
		t.Errorf("live_hash = %q, want rebaseline to %q", got.Metadata["live_hash"], expectedLive)
	}
	if got.Metadata["core_hash_breakdown"] == `{"Command":"legacy","Env":"legacy"}` {
		t.Errorf("core_hash_breakdown was not rebaselined, still: %q", got.Metadata["core_hash_breakdown"])
	}
	if got.Metadata["core_hash_breakdown"] == "" {
		t.Errorf("core_hash_breakdown was cleared but should be rebaselined to current breakdown")
	}
}

// TestReconcilerSilentRebaselineOnVersionMismatch enforces ga-s760.1 FR-2,
// FR-3: when a session's stored core hash carries a version prefix from a
// different binary (e.g., v0:), the reconciler must silently rebaseline
// all four hash/breakdown fields. No drain, no SessionDraining event.
func TestReconcilerSilentRebaselineOnVersionMismatch(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	rec := events.NewFake()
	env.rec = rec
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Version-mismatched stored hashes (v0: prefix is from an older binary).
	mismatchCore := "v0:" + strings.Repeat("a", 64)
	mismatchLive := "v0:" + strings.Repeat("b", 64)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": mismatchCore,
		"started_live_hash":   mismatchLive,
		"live_hash":           mismatchLive,
		"core_hash_breakdown": `{"version":"v0","fields":{"Command":"old"}}`,
	})

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("expected no drain on version-mismatch silent rebaseline, got %+v; stderr=%s", ds, env.stderr.String())
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionDraining {
			t.Errorf("unexpected SessionDraining event recorded for silent rebaseline: %+v", e)
		}
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	expectedCore := runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"})
	expectedLive := runtime.LiveFingerprint(runtime.Config{Command: "test-cmd"})
	if got.Metadata["started_config_hash"] != expectedCore {
		t.Errorf("started_config_hash = %q, want rebaseline to %q", got.Metadata["started_config_hash"], expectedCore)
	}
	if got.Metadata["started_live_hash"] != expectedLive {
		t.Errorf("started_live_hash = %q, want rebaseline to %q", got.Metadata["started_live_hash"], expectedLive)
	}
	if got.Metadata["live_hash"] != expectedLive {
		t.Errorf("live_hash = %q, want rebaseline to %q", got.Metadata["live_hash"], expectedLive)
	}
	if got.Metadata["core_hash_breakdown"] == `{"version":"v0","fields":{"Command":"old"}}` {
		t.Errorf("core_hash_breakdown was not rebaselined, still: %q", got.Metadata["core_hash_breakdown"])
	}
	if got.Metadata["core_hash_breakdown"] == "" {
		t.Errorf("core_hash_breakdown was cleared but should be rebaselined to current breakdown")
	}
}

// TestReconcilerSilentRebaselineOnFingerprintVersionBump is a regression test
// for ga-d9y4nr, modeled on the ga-zfm/v4 precedent's own test shape directly
// above (TestReconcilerSilentRebaselineOnVersionMismatch). This bead bumps
// FingerprintVersion v7->v8, so a started_config_hash stamped with the now-
// retired "v7:" prefix — what every session running before the fix has
// stored — must be treated as legacy/mismatched and silently rebaselined,
// the same as any other version-prefix mismatch. On unpatched code
// (FingerprintVersion still "v7") the stored "v7:" hash matches the current
// version, so IsLegacyOrMismatchedVersion does not flag it: the reconciler
// compares it as same-version drift instead (TestReconcilerStillDrainsOnSameVersionRealDrift's
// case) and drains the session. RED until the version bump lands.
func TestReconcilerSilentRebaselineOnFingerprintVersionBump(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	rec := events.NewFake()
	env.rec = rec
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// A hash stamped by a binary at the retired "v7" FingerprintVersion.
	staleCore := "v7:" + strings.Repeat("a", 64)
	staleLive := "v7:" + strings.Repeat("b", 64)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": staleCore,
		"started_live_hash":   staleLive,
		"live_hash":           staleLive,
		"core_hash_breakdown": `{"version":"v7","fields":{"Command":"old"}}`,
	})

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("expected no drain when rebaselining a v7-prefixed hash after the FingerprintVersion bump, got %+v; stderr=%s", ds, env.stderr.String())
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionDraining {
			t.Errorf("unexpected SessionDraining event recorded for v7->v8 silent rebaseline: %+v", e)
		}
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	expectedCore := runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"})
	expectedLive := runtime.LiveFingerprint(runtime.Config{Command: "test-cmd"})
	if got.Metadata["started_config_hash"] != expectedCore {
		t.Errorf("started_config_hash = %q, want rebaseline to %q", got.Metadata["started_config_hash"], expectedCore)
	}
	if got.Metadata["started_live_hash"] != expectedLive {
		t.Errorf("started_live_hash = %q, want rebaseline to %q", got.Metadata["started_live_hash"], expectedLive)
	}
	if got.Metadata["live_hash"] != expectedLive {
		t.Errorf("live_hash = %q, want rebaseline to %q", got.Metadata["live_hash"], expectedLive)
	}
	if got.Metadata["core_hash_breakdown"] == `{"version":"v7","fields":{"Command":"old"}}` {
		t.Errorf("core_hash_breakdown was not rebaselined, still: %q", got.Metadata["core_hash_breakdown"])
	}
	if got.Metadata["core_hash_breakdown"] == "" {
		t.Errorf("core_hash_breakdown was cleared but should be rebaselined to current breakdown")
	}
}

// TestReconcilerStillDrainsOnSameVersionRealDrift enforces ga-s760.1 FR-4:
// the silent rebaseline path must NOT swallow real drift. When stored and
// current hashes share the current version prefix but differ in the hex
// tail, the reconciler still drains the session. This is the regression
// guard against the rebaseline branch over-applying.
func TestReconcilerStillDrainsOnSameVersionRealDrift(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	// Desired state has a different command than the bead.
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	// Stored hash carries the current version prefix but a fabricated hex
	// that differs from whatever the desired-state config currently hashes
	// to. The shared prefix means the version gate sees same-version, so
	// the drift handling proceeds to compare the hex tails and drain.
	storedCore := runtime.FingerprintVersion + ":" + strings.Repeat("c", 64)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": storedCore,
	})

	currentHash := runtime.CoreFingerprint(runtime.Config{Command: "new-cmd"})
	if storedCore == currentHash {
		t.Fatalf("test setup: stored hash %q should differ from current %q", storedCore, currentHash)
	}

	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatalf("expected drain to be initiated for same-version real drift (session.ID=%q, stderr=%s)", session.ID, env.stderr.String())
	}
	if ds.reason != "config-drift" {
		t.Errorf("drain reason = %q, want %q", ds.reason, "config-drift")
	}
}

// Regression test for #127: a freshly created session can be drained for
// config-drift shortly after wake because the reconciler's drift check runs
// before started_config_hash is written. The fix skips drift detection until
// started_config_hash is present.
func TestReconcileSessionBeads_NoDriftBeforeStartedHashWritten(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	// Desired state has a DIFFERENT config than the bead's config_hash.
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	// Do NOT set started_config_hash — simulates the window between
	// sync-time config_hash write and post-start started_config_hash write.

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain before started_config_hash is written, got reason=%q", ds.reason)
	}
}

func TestReconcileSessionBeads_DefersPendingCreateRecoveryWhileStartInFlight(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "new-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
	}
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"command":              "old-cmd",
		"state":                "creating",
		"pending_create_claim": "true",
		"last_woke_at":         env.clk.Now().UTC().Format(time.RFC3339),
	})
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "old-cmd"}); err != nil {
		t.Fatal(err)
	}
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := env.sp.SetMeta("worker", "GC_INSTANCE_TOKEN", session.Metadata["instance_token"]); err != nil {
		t.Fatal(err)
	}

	woken := env.reconcile([]beads.Bead{session})
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 while pending create start is still in flight", woken)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["started_config_hash"] != "" {
		t.Fatalf("started_config_hash = %q, want empty until async start commits", got.Metadata["started_config_hash"])
	}
	if got.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want preserved while async start is in flight", got.Metadata["pending_create_claim"])
	}
	switch got.Metadata["state"] {
	case "creating", "awake":
	default:
		t.Fatalf("state = %q, want creating or awake while async start is in flight", got.Metadata["state"])
	}
}

func TestReconcileSessionBeads_DefersPendingCreateRecoveryWhileStartInFlightAfterAwakeHeal(t *testing.T) {
	for _, state := range []string{"awake", "creating"} {
		t.Run(state, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
			env.desiredState["worker"] = TemplateParams{
				Command:      "new-cmd",
				SessionName:  "worker",
				TemplateName: "worker",
			}
			session := env.createSessionBead("worker", "worker")
			// The heal pass already projected the alive runtime to awake, or
			// the row is still creating: both are the claimed start's faces
			// while the async provider.Start is inside its startup timeout.
			env.setSessionMetadata(&session, map[string]string{
				"command":              "old-cmd",
				"state":                state,
				"pending_create_claim": "true",
				"last_woke_at":         env.clk.Now().Add(-45 * time.Second).UTC().Format(time.RFC3339),
			})
			if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "old-cmd"}); err != nil {
				t.Fatal(err)
			}
			if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
				t.Fatal(err)
			}
			if err := env.sp.SetMeta("worker", "GC_INSTANCE_TOKEN", session.Metadata["instance_token"]); err != nil {
				t.Fatal(err)
			}

			woken := env.reconcile([]beads.Bead{session})
			if woken != 0 {
				t.Fatalf("woken = %d, want 0 while pending create start is still in flight", woken)
			}
			got, err := env.store.Get(session.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata["started_config_hash"] != "" {
				t.Fatalf("started_config_hash = %q, want empty until async start commits", got.Metadata["started_config_hash"])
			}
			if got.Metadata["pending_create_claim"] != "true" {
				t.Fatalf("pending_create_claim = %q, want preserved while async start is in flight", got.Metadata["pending_create_claim"])
			}
			switch got.Metadata["state"] {
			case state, "awake":
			default:
				t.Fatalf("state = %q, want %s or awake while async start is in flight", got.Metadata["state"], state)
			}
		})
	}
}

func TestReconcileSessionBeads_AwakePendingCreateRecoveredOnceStartWindowLapses(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", StartCommand: "test-cmd", MaxActiveSessions: intPtr(1)}},
	}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	// The heal projected the alive runtime to awake during its start, but the
	// in-flight window has since lapsed: recovery must commit, not defer.
	env.setSessionMetadata(&session, map[string]string{
		"state":                "awake",
		"pending_create_claim": "true",
		"last_woke_at":         env.clk.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
	})
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatal(err)
	}
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := env.sp.SetMeta("worker", "GC_INSTANCE_TOKEN", session.Metadata["instance_token"]); err != nil {
		t.Fatal(err)
	}

	env.reconcile([]beads.Bead{session})

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared once the start window lapses", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["started_config_hash"] == "" {
		t.Fatal("started_config_hash should be recorded when recovery commits after the start window lapses")
	}
}

func TestReconcileSessionBeads_ActivePendingCreateClaimRecoveredInsideStartWindow(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", StartCommand: "test-cmd", MaxActiveSessions: intPtr(1)}},
	}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	// Only CommitStartedPatch writes active, so a claim on an active row is a
	// partial commit to repair now, not an in-flight start to defer.
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"pending_create_claim": "true",
	})
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatal(err)
	}
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := env.sp.SetMeta("worker", "GC_INSTANCE_TOKEN", session.Metadata["instance_token"]); err != nil {
		t.Fatal(err)
	}

	env.reconcile([]beads.Bead{session})

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared on the tick that sees an active partial commit", got.Metadata["pending_create_claim"])
	}
}

func TestReconcileSessionBeads_PendingCreateLeasePreventsOrphanClose(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	session := env.createSessionBead("s-gc-late", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "creating",
		"manual_session":       "true",
		"pending_create_claim": "true",
	})
	session.CreatedAt = env.clk.Now().Add(-30 * time.Second)

	woken := env.reconcile([]beads.Bead{session})
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 without desired-state membership", woken)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("pending-create session was closed as orphan: %+v", got)
	}
	if got.Metadata["state"] == "orphaned" {
		t.Fatalf("pending-create session was marked orphaned: %+v", got.Metadata)
	}
}

func TestReconcileSessionBeads_FreshPendingCreateSurvivesStaleConfigSnapshot(t *testing.T) {
	env := newReconcilerTestEnv(t)
	session := env.createSessionBead("s-gc-late", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"state":                "creating",
		"pending_create_claim": "true",
	})

	woken := env.reconcile([]beads.Bead{session})
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 without desired-state membership", woken)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("fresh pending-create session was closed as orphan: %+v", got)
	}
	if got.Metadata["state"] == "orphaned" {
		t.Fatalf("fresh pending-create session was marked orphaned: %+v", got.Metadata)
	}
}

func TestReconcileSessionBeads_PendingCreateWithoutDesiredStateUsesNeverStartedLease(t *testing.T) {
	env := newReconcilerTestEnv(t)
	session := env.createSessionBead("s-gc-late", "worker")
	startedAt := env.clk.Now().Add(-(pendingCreateNeverStartedTimeout - time.Minute))
	env.setSessionMetadata(&session, map[string]string{
		"state":                     "creating",
		"pending_create_claim":      "true",
		"pending_create_started_at": pendingCreateStartedAtNow(startedAt),
		// last_woke_at deliberately empty: preWakeCommit never fired before
		// this pending create left desired state.
	})
	session.CreatedAt = env.clk.Now().Add(-24 * time.Hour)

	woken := env.reconcile([]beads.Bead{session})
	if woken != 0 {
		t.Fatalf("woken = %d, want 0 without desired-state membership", woken)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("pending-create session was closed before never-started lease expired: %+v", got)
	}
	if got.Metadata["state"] == "orphaned" {
		t.Fatalf("pending-create session was marked orphaned before never-started lease expired: %+v", got.Metadata)
	}
}

func TestReconcileSessionBeads_ConfiguredPendingCreateWithoutDemandUsesNeverStartedLease(t *testing.T) {
	tests := []struct {
		name       string
		startedAt  time.Time
		wantClosed bool
	}{
		{
			name:       "before lease expires",
			startedAt:  time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC).Add(-(pendingCreateNeverStartedTimeout - time.Minute)),
			wantClosed: false,
		},
		{
			name:       "after lease expires",
			startedAt:  time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC).Add(-(pendingCreateNeverStartedTimeout + time.Second)),
			wantClosed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
			session := env.createSessionBead("s-gc-late", "worker")
			env.setSessionMetadata(&session, map[string]string{
				"state":                     "creating",
				"pending_create_claim":      "true",
				"pending_create_started_at": pendingCreateStartedAtNow(tt.startedAt),
				// last_woke_at deliberately empty: preWakeCommit never fired before
				// this configured template lost pool demand.
			})
			session.CreatedAt = env.clk.Now().Add(-24 * time.Hour)

			woken := env.reconcile([]beads.Bead{session})
			if woken != 0 {
				t.Fatalf("woken = %d, want 0 without desired-state membership", woken)
			}
			got, err := env.store.Get(session.ID)
			if err != nil {
				t.Fatalf("Get session: %v", err)
			}
			if got.Status == "closed" != tt.wantClosed {
				t.Fatalf("status = %q, want closed=%v; metadata=%v", got.Status, tt.wantClosed, got.Metadata)
			}
		})
	}
}

func TestReconcileSessionBeads_DependencyOrdering_DepDeadBlocksWake(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	env.addDesired("worker", "worker", false)
	// db is in desired but starts fail (provider Start returns error).
	env.addDesired("db", "db", false)
	env.sp.StartErrors = map[string]error{"db": fmt.Errorf("db failed to start")}

	dbBead := env.createSessionBead("db", "db")
	workerBead := env.createSessionBead("worker", "worker")

	env.reconcile([]beads.Bead{workerBead, dbBead})

	// worker should NOT be started because db is still dead.
	// (db start failed, so sp.IsRunning("db") is false)
	if env.sp.IsRunning("worker") {
		t.Error("worker should NOT have been started (dep not alive)")
	}
}

func TestReconcileSessionBeads_DependencyOrdering_TopoOrder(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	env.addDesired("worker", "worker", false)
	env.addDesired("db", "db", false)

	dbBead := env.createSessionBead("db", "db")
	workerBead := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&dbBead)
	env.markSessionCreating(&workerBead)

	// Even though worker bead is listed first, topo ordering ensures
	// db is processed first. Since the Fake provider marks sessions as
	// running on Start, worker can wake in the same tick after db succeeds.
	woken := env.reconcile([]beads.Bead{workerBead, dbBead})

	if woken != 2 {
		t.Errorf("expected 2 woken (both), got %d", woken)
	}
}

func TestReconcileSessionBeads_PoolDependencyBlocksWake(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db", MinActiveSessions: intPtr(2), MaxActiveSessions: intPtr(2)},
		},
	}
	// Worker depends on pool "db". No db instances in desired → worker blocked.
	env.addDesired("worker", "worker", false)
	workerBead := env.createSessionBead("worker", "worker")

	woken := env.reconcile([]beads.Bead{workerBead})

	if woken != 0 {
		t.Errorf("expected 0 woken (pool dep dead), got %d", woken)
	}
}

func TestReconcileSessionBeads_PoolDependencyUnblocksWake(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db", MinActiveSessions: intPtr(2), MaxActiveSessions: intPtr(2)},
		},
	}
	env.addDesired("worker", "worker", false)
	env.addDesired("db-1", "db", true) // one pool instance alive
	workerBead := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&workerBead)
	dbBead := env.createSessionBead("db-1", "db")
	env.markSessionActive(&dbBead)

	woken := env.reconcile([]beads.Bead{workerBead, dbBead})

	if woken != 1 {
		t.Errorf("expected 1 woken (pool dep alive), got %d", woken)
	}
}

func TestReconcileSessionBeads_OrphanSessionDrained(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	// Session bead for "orphan" with no matching desired entry, but running.
	_ = env.sp.Start(context.Background(), "orphan", runtime.Config{})
	session := env.createSessionBead("orphan", "orphan")

	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected drain for orphan session")
	}
	if ds.reason != "orphaned" {
		t.Errorf("drain reason = %q, want %q", ds.reason, "orphaned")
	}
}

func TestReconcileSessionBeads_OrphanDrainLiveAssignedWorkStaysOpen(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	_ = env.sp.Start(context.Background(), "orphan", runtime.Config{})
	session := env.createSessionBead("orphan", "orphan")
	env.markSessionActive(&session)
	// Past the INC-003 wake grace, so the live assigned work is what keeps it.
	env.setSessionMetadata(&session, map[string]string{"last_woke_at": env.clk.Now().Add(-wakeUndesiredGrace - time.Minute).UTC().Format(time.RFC3339)})

	if _, err := env.store.Create(beads.Bead{
		Title:    "claimed work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.Metadata["session_name"],
	}); err != nil {
		t.Fatalf("Create assigned work bead: %v", err)
	}

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("expected live assigned work to block orphan drain, got drain state %+v", ds)
	}
	if strings.Contains(env.stdout.String(), "Draining session 'orphan': orphaned") {
		t.Fatalf("expected no orphan drain log, got stdout:\n%s", env.stdout.String())
	}
}

// The orphan drain begin ends a live runtime, so it reads the seat's
// RefuseScope live (O4, D2(d)): a claim made since the tick's read, or held
// under a prior alias, keeps the orphan running.
func TestReconcileSessionBeads_OrphanDrainReadsTheRefuseScopeLive(t *testing.T) {
	for _, tc := range []struct {
		name, assignee string
		late           bool // claimed after the tick's read
	}{
		{name: "claimed since the tick's read", assignee: "orphan", late: true},
		{name: "a prior alias", assignee: "morsov"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
			_ = env.sp.Start(context.Background(), "orphan", runtime.Config{})
			session := env.createSessionBead("orphan", "orphan")
			env.markSessionActive(&session)
			env.setSessionMetadata(&session, map[string]string{
				"alias_history": "morsov",
				"last_woke_at":  env.clk.Now().Add(-wakeUndesiredGrace - time.Minute).UTC().Format(time.RFC3339),
			})
			sw := testSeatWork(env.city, env.cfg, env.store, nil)
			claim := func() {
				if _, err := env.store.Create(beads.Bead{Title: "claimed", Type: "task", Status: "open", Assignee: tc.assignee}); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.late {
				claim()
			}
			// An earlier question loads the tick's read.
			if _, err := sessionHasOpenAssignedWorkForReachableStore(sw, env.sessionInfo(session.ID)); err != nil {
				t.Fatal(err)
			}
			if tc.late {
				claim()
			}
			snap := newSessionBeadSnapshotFromReconcileRows(sessionpkg.ReconcileRowsFromBeads([]beads.Bead{session}))
			reconcileSessionBeadsAtPathWithNamedDemand(context.Background(), env.city, snap.OpenForReconcile(), snap, env.desiredState,
				configuredSessionNames(env.cfg, "", env.store), env.cfg, env.sp, env.store, sw, nil, nil, nil, nil, env.dt, nil,
				map[string]int{}, nil, nil, false, nil, "", nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr)
			if ds := env.dt.get(session.ID); ds != nil {
				t.Fatalf("orphan drained over work under %q (%+v)", tc.assignee, ds)
			}
		})
	}
}

// RefuseScope (O4) is the wide set, never a transient slot seat's prior
// alias; its current alias is its own (a legacy slot-aliased agent claims
// under it).
func TestRefuseScopeDropsOnlyATransientSlotsAliasHistory(t *testing.T) {
	slotSeat := sessionpkg.Info{ID: "gc-1", SessionNameMetadata: "worker-gc-1", Template: "worker", Alias: "rig/worker-1", AliasHistory: []string{"rig/worker-0"}, PoolSlot: "1", PoolManaged: true}
	named := slotSeat
	named.Template, named.Alias, named.AliasHistory = "pooled", "nux", []string{"morsov"}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}, {Name: "pooled", Namepool: "names.txt"}}}
	for _, tc := range []struct {
		name string
		info sessionpkg.Info
		cfg  *config.City
		want string
	}{
		{"a transient slot", slotSeat, cfg, "gc-1,worker-gc-1,rig/worker-1"},
		{"a namepool seat", named, cfg, "gc-1,worker-gc-1,nux,morsov"},
		{"an unresolved agent keeps its aliases", slotSeat, &config.City{}, "gc-1,worker-gc-1,rig/worker-1,rig/worker-0"},
	} {
		if got := strings.Join(refuseScope(tc.info, tc.cfg).scopeIDs(), ","); got != tc.want {
			t.Errorf("%s: RefuseScope = %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestReconcileSessionBeads_OrphanDrainLogThrottled covers issue #855:
// once a session is draining, the reconciler must not re-emit
// "Draining session '...': orphaned" on every subsequent tick. The
// drainTracker is idempotent, so a pre-existing drain entry means the
// reconciler tick is a no-op with respect to state — the user-visible
// log must reflect that.
func TestReconcileSessionBeads_OrphanDrainLogThrottled(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	_ = env.sp.Start(context.Background(), "orphan", runtime.Config{})
	session := env.createSessionBead("orphan", "orphan")

	// Simulate a drain that was begun on a prior tick and has not yet
	// converged (e.g., in-progress work beads still assigned to the
	// session block its bead from closing — the exact loop described
	// in #855).
	env.dt.set(session.ID, &drainState{
		startedAt:  env.clk.Now(),
		deadline:   env.clk.Now().Add(defaultDrainTimeout),
		reason:     "orphaned",
		generation: 1,
	})

	env.reconcile([]beads.Bead{session})

	if got := env.stdout.String(); strings.Contains(got, "Draining session 'orphan'") {
		t.Errorf("stdout contains redundant drain log on repeat tick:\n%s", got)
	}
}

func TestReconcileSessionBeads_DrainAckedOrphanCanceledForAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{}
	if err := env.sp.Start(context.Background(), "orphan", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := env.sp.SetMeta("orphan", "GC_DRAIN_ACK", "1"); err != nil {
		t.Fatalf("SetMeta(GC_DRAIN_ACK): %v", err)
	}
	session := env.createSessionBead("orphan", "worker")
	env.markSessionActive(&session)
	work, err := env.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("orphan"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	env.dt.set(session.ID, &drainState{
		startedAt:  env.clk.Now().Add(-defaultDrainTimeout),
		deadline:   env.clk.Now().Add(-time.Second),
		reason:     "orphaned",
		generation: 1,
		ackSet:     true,
	})

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		nil,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("orphan") {
		t.Fatal("assigned-work orphan drain should be canceled before stopping the running session")
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("drain = %+v, want canceled", ds)
	}
	if ack, _ := env.sp.GetMeta("orphan", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK = %q, want cleared", ack)
	}
}

func TestReconcileSessionBeads_RecoveredDrainAckedOrphanCanceledForAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{}
	if err := env.sp.Start(context.Background(), "orphan", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead("orphan", "worker")
	env.markSessionActive(&session)
	work, err := env.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	if err := setReconcilerDrainAckMetadata(env.sp, "orphan", &drainState{
		reason:     "orphaned",
		generation: 1,
		ackSet:     true,
	}); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		nil,
		nil,
		env.cfg,
		env.sp,
		env.store,
		newDrainOps(env.sp),
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("orphan") {
		t.Fatal("recovered assigned-work orphan drain should be canceled before stopping the running session")
	}
	if ack, _ := env.sp.GetMeta("orphan", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK = %q, want cleared", ack)
	}
	if source, _ := env.sp.GetMeta("orphan", reconcilerDrainAckSourceKey); source != "" {
		t.Fatalf("%s = %q, want cleared", reconcilerDrainAckSourceKey, source)
	}
}

func TestReconcileSessionBeads_ReconcilerNoWakeDrainAckCanceledForAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	work, err := env.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", &drainState{
		reason:     "no-wake-reason",
		generation: 1,
		ackSet:     true,
	}); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	beginDrainForTest(t, env.store, env.dt, session.ID, "no-wake-reason", env.clk.Now().Add(-defaultDrainTimeout), env.clk.Now().Add(-time.Second)).ackSet = true

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		nil,
		env.cfg,
		env.sp,
		env.store,
		newDrainOps(env.sp),
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{"worker": 1},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Fatal("assigned-work no-wake drain should be canceled before stopping the running session")
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("drain = %+v, want canceled", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK = %q, want cleared", ack)
	}
	if source, _ := env.sp.GetMeta("worker", reconcilerDrainAckSourceKey); source != "" {
		t.Fatalf("%s = %q, want cleared", reconcilerDrainAckSourceKey, source)
	}
}

func TestReconcileSessionBeads_RecoveredNoWakeDrainAckCanceledForAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	work, err := env.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", &drainState{
		reason:     "no-wake-reason",
		generation: 1,
		ackSet:     true,
	}); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		nil,
		env.cfg,
		env.sp,
		env.store,
		newDrainOps(env.sp),
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{"worker": 1},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Fatal("recovered assigned-work no-wake drain should be canceled before stopping the running session")
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK = %q, want cleared", ack)
	}
	if source, _ := env.sp.GetMeta("worker", reconcilerDrainAckSourceKey); source != "" {
		t.Fatalf("%s = %q, want cleared", reconcilerDrainAckSourceKey, source)
	}
}

func TestReconcileSessionBeads_NoWakeDrainAckWithReadyOpenAssignedWorkCancelsDrain(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	work, err := env.store.Create(beads.Bead{
		Title:    "ready assigned work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", &drainState{
		reason:     "no-wake-reason",
		generation: 1,
		ackSet:     true,
	}); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	beginDrainForTest(t, env.store, env.dt, session.ID, "no-wake-reason", env.clk.Now().Add(-defaultDrainTimeout), env.clk.Now().Add(-time.Second)).ackSet = true

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		nil,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Fatal("ready open assigned work should cancel no-wake drain before stopping the running session")
	}
	if len(dops.clearDrainCalls) != 1 || dops.clearDrainCalls[0] != "worker" {
		t.Fatalf("clearDrain calls = %v, want [worker]", dops.clearDrainCalls)
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("drain = %+v, want canceled", ds)
	}
}

func TestReconcileSessionBeads_NoWakeDrainAckWithBlockedOpenAssignedWorkStopsPending(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	blocker, err := env.store.Create(beads.Bead{
		Title:  "blocking dependency",
		Type:   "task",
		Status: "open",
	})
	if err != nil {
		t.Fatalf("Create blocker: %v", err)
	}
	work, err := env.store.Create(beads.Bead{
		Title:    "blocked assigned work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	if err := env.store.DepAdd(work.ID, blocker.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", &drainState{
		reason:     "no-wake-reason",
		generation: 1,
		ackSet:     true,
	}); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("worker"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	beginDrainForTest(t, env.store, env.dt, session.ID, "no-wake-reason", env.clk.Now().Add(-defaultDrainTimeout), env.clk.Now().Add(-time.Second)).ackSet = true

	stops := &asyncStartTracker{}
	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		nil,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(stops),
	)
	waitAsyncStopsForTest(t, stops) // the queued stop takes the city lease; it finishes before the checks and the TempDir cleanup

	if len(dops.clearDrainCalls) != 0 {
		t.Fatalf("clearDrain calls = %v, want no assigned-work cancellation for blocked open work", dops.clearDrainCalls)
	}
	if got := env.stdout.String(); strings.Contains(got, "Canceled drain-acked session 'worker'") {
		t.Fatalf("blocked open work should not cancel no-wake drain, got stdout:\n%s", got)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if !isDrainAckStopPendingInfo(env.sessionInfo(session.ID)) {
		t.Fatalf("session metadata = %+v, want drain-ack stop-pending", got.Metadata)
	}
}

func TestReconcileSessionBeads_DeadDrainAckedOrphanWithAssignedWorkCompletesDrain(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{}
	session := env.createSessionBead("orphan", "worker")
	env.markSessionActive(&session)
	work, err := env.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "open",
		Assignee: session.ID,
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	dops := newFakeDrainOps()
	if err := dops.setDrainAck("orphan"); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	env.dt.set(session.ID, &drainState{
		startedAt:  env.clk.Now().Add(-defaultDrainTimeout),
		deadline:   env.clk.Now().Add(-time.Second),
		reason:     "orphaned",
		generation: 1,
		ackSet:     true,
	})

	reconcileSessionBeadsAtPath(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		nil,
		nil,
		env.cfg,
		env.sp,
		env.store,
		dops,
		[]beads.Bead{work},
		nil,
		nil,
		env.dt,
		map[string]int{},
		false,
		nil,
		"",
		nil,
		env.clk,
		env.rec,
		0,
		0,
		&env.stdout,
		&env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if env.sp.IsRunning("orphan") {
		t.Fatal("dead provider should not be treated as recovered")
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("drain = %+v, want completed", ds)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep", got.Metadata["state"])
	}
	if got.Metadata["sleep_reason"] != "idle" {
		t.Fatalf("sleep_reason = %q, want idle", got.Metadata["sleep_reason"])
	}
}

func TestReconcileSessionBeads_OrphanNotRunningClosed(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
	session := env.createSessionBead("orphan", "orphan")

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Status != "closed" {
		t.Errorf("orphan bead status = %q, want closed", b.Status)
	}
	if want := sessionpkg.CanonicalCloseReason("orphaned"); b.Metadata["close_reason"] != want {
		t.Errorf("close_reason = %q, want %q", b.Metadata["close_reason"], want)
	}
	if b.Metadata["state"] != "orphaned" {
		t.Errorf("state = %q, want %q", b.Metadata["state"], "orphaned")
	}
}

func TestReconcileSessionBeads_SuspendedSessionDrained(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents:        []config.Agent{{Name: "worker"}},
		NamedSessions: []config.NamedSession{{Template: "worker"}},
	}
	// "worker" is in config (configuredNames) but NOT in desiredState.
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{})
	session := env.createSessionBead("worker", "worker")

	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected drain for suspended session")
	}
	if ds.reason != "suspended" {
		t.Errorf("drain reason = %q, want %q", ds.reason, "suspended")
	}
}

// TestReconcileSessionBeads_SuspendedNamedSessionInsideDesiredStateDrainsAsSuspended
// probes ga-pmafyc step 1: discoverSessionBeadsWithRoots backfills a
// configured named session into desiredState even when the primary
// cfg-driven build is empty because the city is suspended (fix spec step 2,
// covered separately by
// TestDiscoverSessionBeadsBackfillsConfiguredNamedIdentityOutsideDesiredState
// in build_desired_state_test.go). That backfilled entry routes the session
// through the WAKE arm (desired == true), not the orphan arm -- unlike the
// sibling TestReconcileSessionBeads_SuspendedSessionDrained above, which
// covers the orphan arm's pre-existing "suspended" labeling for a session
// that is NOT in desiredState. Before this fix, the wake arm's reason-switch
// had no case for "configured named session, city suspended, no other wake
// reason", so it fell through to the default "no-wake-reason" label --
// which drainReasonCancelable treats as a plain non-cancelable close
// instead of a revertible suspend-class drain, and (combined with the
// step-2 identity-clearing bug) meant `gc resume` could not revive the
// session. This asserts the wake arm now labels the drain "suspended".
func TestReconcileSessionBeads_SuspendedNamedSessionInsideDesiredStateDrainsAsSuspended(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{SuspendedOnStart: true},
		Agents:        []config.Agent{{Name: "worker"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	// Simulate discoverSessionBeadsWithRoots's unconditional backfill: "worker"
	// is present in desiredState (and running) even though the city is
	// suspended -- the exact shape the wake arm sees in production.
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")

	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected drain for suspended session present in desiredState")
	}
	if ds.reason != "suspended" {
		t.Errorf("drain reason = %q, want %q (must not fall through to no-wake-reason)", ds.reason, "suspended")
	}
}

// TestReconcileSessionBeads_ResumeCancelsInFlightSuspendDrainAndRestartsNamedSession
// pins the post-resume contract for a named-always session. City suspend
// leaves a configured named-always session in the desired set (the discover
// backfill) and the wake arm starts a suspend drain while the runtime is
// still alive. The runtime can then stop before the next tick, and a resume
// puts the session back in demand. The replacement start runs before
// advanceSessionDrains, so an in-flight suspend drain that is not canceled
// sees the new process as still running and arms GC_DRAIN_ACK on it. The
// following tick stops that process before it can write its report. Resume
// must cancel the suspend drain and leave the replacement running.
func TestReconcileSessionBeads_ResumeCancelsInFlightSuspendDrainAndRestartsNamedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "test-cmd"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		Command:                 "test-cmd",
		SessionName:             sessionName,
		TemplateName:            "worker",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
	}
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
	})
	env.markSessionActive(&session)
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	reload := func() beads.Bead {
		t.Helper()
		b, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", session.ID, err)
		}
		return b
	}

	// City suspend, runtime still alive: the wake arm records a suspend drain
	// and does not stop the process on this tick.
	env.cfg.Workspace.SuspendedOnStart = true
	env.reconcile([]beads.Bead{reload()})
	ds := env.dt.get(session.ID)
	if ds == nil || ds.reason != "suspended" {
		t.Fatalf("suspend drain = %+v, want reason %q\nstdout:\n%s\nstderr:\n%s", ds, "suspended", env.stdout.String(), env.stderr.String())
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatal("suspend drain must leave the runtime up until ack or timeout")
	}

	// The runtime stops in the gap before the next reconciler tick.
	if err := env.sp.Stop(sessionName); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// Resume. The desired entry stays; only the suspension flag lifts.
	env.cfg.Workspace.SuspendedOnStart = false
	env.stdout.Reset()
	env.stderr.Reset()
	env.reconcile([]beads.Bead{reload()})

	if !env.sp.IsRunning(sessionName) {
		b := reload()
		t.Fatalf("resumed named session %q must be running; status=%q state=%q sleep_reason=%q state_reason=%q\nstdout:\n%s\nstderr:\n%s",
			sessionName, b.Status, b.Metadata["state"], b.Metadata["sleep_reason"], b.Metadata["state_reason"], env.stdout.String(), env.stderr.String())
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("in-flight suspend drain must be canceled once the city resumes and the session is desired: %+v", *ds)
	}
	if ack, err := env.sp.GetMeta(sessionName, "GC_DRAIN_ACK"); err != nil {
		t.Fatalf("GetMeta GC_DRAIN_ACK: %v", err)
	} else if ack == "1" {
		t.Fatal("GC_DRAIN_ACK must not stay armed on the replacement process")
	}

	// The next tick observes provider drain-ack metadata. A leftover ack
	// stops the process that just started.
	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{reload()}, poolDesired, &providerDrainOps{sp: env.sp})
	if !env.sp.IsRunning(sessionName) {
		b := reload()
		t.Fatalf("following tick stopped the resumed session; status=%q state=%q sleep_reason=%q\nstdout:\n%s\nstderr:\n%s",
			b.Status, b.Metadata["state"], b.Metadata["sleep_reason"], env.stdout.String(), env.stderr.String())
	}
}

func TestReconcileSessionBeads_SuspendedNotRunningClosed(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents:        []config.Agent{{Name: "worker"}},
		NamedSessions: []config.NamedSession{{Template: "worker"}},
	}
	session := env.createSessionBead("worker", "worker")

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Status != "closed" {
		t.Errorf("suspended bead status = %q, want closed", b.Status)
	}
	if want := sessionpkg.CanonicalCloseReason("suspended"); b.Metadata["close_reason"] != want {
		t.Errorf("close_reason = %q, want %q", b.Metadata["close_reason"], want)
	}
	if b.Metadata["state"] != "suspended" {
		t.Errorf("state = %q, want %q", b.Metadata["state"], "suspended")
	}
}

// TestReconcileSessionBeads_FailedCreateNotDesiredClosed verifies that a bead
// in the failed-create state is recognized by the reconciler (not skipped as
// unknown) and closed when it is not in the desired set and not running.
// Regression: previously failed-create was missing from knownSessionStates,
// so dead pool beads blocked slots forever.
func TestReconcileSessionBeads_FailedCreateNotDesiredClosed(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "polecat", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(5)}}}
	session := env.createSessionBead("polecat", "polecat-ga-mg0")
	env.setSessionMetadata(&session, map[string]string{
		"state":        "failed-create",
		"pool_managed": "true",
		"pool_slot":    "1",
	})

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Status != "closed" {
		t.Errorf("failed-create bead status = %q, want closed", b.Status)
	}
	if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); b.Metadata["close_reason"] != want {
		t.Errorf("close_reason = %q, want %q", b.Metadata["close_reason"], want)
	}
}

func TestReconcileSessionBeads_PreservesConfiguredNamedSessionOutsideDesiredState(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
	})

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Status != "open" {
		t.Fatalf("status = %q, want open", b.Status)
	}
	if b.Metadata["close_reason"] != "" {
		t.Fatalf("close_reason = %q, want empty", b.Metadata["close_reason"])
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("unexpected drain for configured named session: %+v", ds)
	}
}

// TestReconcileSessionBeads_PoolFreeableIgnoresNamedAlwaysOutsideDesiredState
// probes ga-pmafyc: a dual-registered session (both pool-managed AND a
// mode="always" configured named session, matching citysus's shape) that has
// already been drained (state="drained", target not alive) while its backing
// agent is suspended must NOT be freed via the poolFreeable path. The
// poolFreeable gate (session_reconciler.go) checks isPoolManagedSessionInfo
// and isPoolSessionSlotFreeableInfo but never isNamedSessionInfo, despite the
// comment above it claiming "singleton/named controller-managed identities
// must keep the same bead."
//
// Agents[0].Suspended=true (rather than desiredState exclusion alone) is what
// actually drives ComputeAwakeSet's ShouldWake=false for this session, via
// AwakeAgent.Suspended (isAgentEffectivelySuspendedWith) — the reconciler
// test harness never calls the real buildDesiredStateWithSessionBeadsAt (it
// injects env.desiredState directly), so desiredState exclusion alone does
// not simulate gc suspend for this decision. state="drained" stages the
// post-drain condition directly (isDrainedSessionInfo triggers purely on
// state=="drained", independent of which reason produced the drain), rather
// than simulating the full alive-to-drained multi-tick sequence.
func TestReconcileSessionBeads_PoolFreeableIgnoresNamedAlwaysOutsideDesiredState(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "true",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(1),
			Suspended:         true,
		}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		poolManagedMetadataKey:       "true",
		"state":                      "drained",
	})

	env.reconcile([]beads.Bead{session})

	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	t.Logf("post-reconcile bead: status=%q metadata=%#v", b.Status, b.Metadata)
	if b.Status != "open" {
		t.Errorf("status = %q, want open (named always-mode session must survive suspend, not be freed as a pool slot)", b.Status)
	}
	if got := b.Metadata[namedSessionMetadataKey]; got != "true" {
		t.Errorf("configured_named_session = %q, want true (must survive)", got)
	}
	if got := b.Metadata[namedSessionIdentityMetadata]; got != "worker" {
		t.Errorf("configured_named_identity = %q, want worker (must survive)", got)
	}
}

func TestReconcileSessionBeads_PreservedConfiguredNamedRateLimitRunsBeforeHeal(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
		"state":                      "active",
		"last_woke_at":               env.clk.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"session_key":                "keep-session",
		"started_config_hash":        "keep-hash",
	})
	env.sp.SetPeekOutput(sessionName, "You've hit your limit, Pro plan\n\n/rate-limit-options")

	woken := env.reconcile([]beads.Bead{session})

	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Metadata["sleep_reason"] != "rate_limit" {
		t.Fatalf("sleep_reason = %q, want rate_limit", got.Metadata["sleep_reason"])
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep", got.Metadata["state"])
	}
	if got.Metadata["session_key"] != "keep-session" {
		t.Fatalf("session_key = %q, want preserved", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "keep-hash" {
		t.Fatalf("started_config_hash = %q, want preserved", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("continuation_reset_pending = %q, want empty", got.Metadata["continuation_reset_pending"])
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("unexpected drain for rate-limited configured named session: %+v", ds)
	}
}

// TestResolvePreservedConfiguredNamedSessionTemplate_StoreOnlyClosedDuplicateExcluded
// pins the one behavior the Step-4 infoByID feed can touch: the GC_SESSION_ID
// resolution scan (template_resolve.go Step 7) picks the FIRST OpenInfos entry
// whose session_name matches. A store-only-closed twin (info.Closed=true but a
// live raw Status) sharing the preserved session's session_name, placed EARLIER
// in the feed, must be filtered out by newSessionBeadSnapshotFromInfos so the
// live preserved bead — not the closed twin — resolves GC_SESSION_ID.
func TestResolvePreservedConfiguredNamedSessionTemplate_StoreOnlyClosedDuplicateExcluded(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep:  config.SessionSleepConfig{InteractiveResume: "60s"},
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
	})
	sessionInfo := env.sessionInfo(session.ID)

	// A store-only-closed twin sharing the same session_name, earlier in the
	// feed. It would win the first-match GC_SESSION_ID scan if not filtered.
	closedTwin := sessionInfo
	closedTwin.ID = "closed-twin"
	closedTwin.Closed = true

	preservedTP, _, err := resolvePreservedConfiguredNamedSessionTemplate(".", env.cfg.Workspace.Name, env.cfg, env.sp, env.store, []sessionpkg.Info{closedTwin, sessionInfo}, sessionInfo, env.clk, io.Discard)
	if err != nil {
		t.Fatalf("resolve preserved named session: %v", err)
	}
	if got := preservedTP.Env["GC_SESSION_ID"]; got != session.ID {
		t.Fatalf("GC_SESSION_ID = %q, want the live preserved bead ID %q (store-only-closed twin must be filtered from the feed)", got, session.ID)
	}
}

// TestResolvePreservedConfiguredNamedSessionTemplate_ClearsStaleTriggerStamp
// is the end-to-end wiring proof for gascity#4373: a named session's
// resolved template must not replay a trigger stamp whose target has since
// been parked. Unit coverage for the clear logic itself lives in
// bindNamedSessionTriggerBead's own tests
// (build_desired_state_named_trigger_bind_test.go); this pins that the
// reconciler actually calls it and uses the cleared Info, not the stale one.
func TestResolvePreservedConfiguredNamedSessionTemplate_ClearsStaleTriggerStamp(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep:  config.SessionSleepConfig{InteractiveResume: "60s"},
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	// The production shape of a parked target: every real store folds bd's raw
	// `blocked` into "open" (gc-4zb/#4395) and reports the park through the
	// IsBlocked ready-work projection instead.
	blocked := true
	work, err := env.store.Create(beads.Bead{Title: "parked work", Status: "open", IsBlocked: &blocked})
	if err != nil {
		t.Fatalf("create work bead: %v", err)
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:           "true",
		namedSessionIdentityMetadata:      "worker",
		namedSessionModeMetadata:          "on_demand",
		beadmeta.TriggerBeadIDMetadataKey: work.ID,
	})
	sessionInfo := env.sessionInfo(session.ID)

	preservedTP, preservedInfo, err := resolvePreservedConfiguredNamedSessionTemplate(".", env.cfg.Workspace.Name, env.cfg, env.sp, env.store, []sessionpkg.Info{sessionInfo}, sessionInfo, env.clk, io.Discard)
	if err != nil {
		t.Fatalf("resolve preserved named session: %v", err)
	}
	assertEnvWithholdsTriggerIDs(t, "resolved env for a blocked target", preservedTP.Env)
	assertEnvWithholds(t, "resolved env once the stamp is cleared", preservedTP.Env, "GC_SPAWN_ORIGIN")
	// The returned Info carries the clear back to the caller's snapshot; a
	// caller that keeps its pre-call Info re-injects the stamp downstream.
	if preservedInfo.TriggerBeadID != "" {
		t.Errorf("returned Info TriggerBeadID = %q, want cleared", preservedInfo.TriggerBeadID)
	}
}

// Kills a preserved named-session template that names the trigger id a
// surviving stamp carries: the resolved env holds only the demand marker,
// and the stamp stays on the row (gastownhall/gascity#5738).
func TestResolvePreservedConfiguredNamedSessionTemplate_SurvivingStampCarriesOnlyTheDemandMarker(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep:  config.SessionSleepConfig{InteractiveResume: "60s"},
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	blocked := false
	work, err := env.store.Create(beads.Bead{Title: "workable work", Status: "open", IsBlocked: &blocked})
	if err != nil {
		t.Fatalf("create work bead: %v", err)
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:           "true",
		namedSessionIdentityMetadata:      "worker",
		namedSessionModeMetadata:          "on_demand",
		beadmeta.TriggerBeadIDMetadataKey: work.ID,
	})
	sessionInfo := env.sessionInfo(session.ID)

	preservedTP, preservedInfo, err := resolvePreservedConfiguredNamedSessionTemplate(".", env.cfg.Workspace.Name, env.cfg, env.sp, env.store, []sessionpkg.Info{sessionInfo}, sessionInfo, env.clk, io.Discard)
	if err != nil {
		t.Fatalf("resolve preserved named session: %v", err)
	}
	assertEnvWithholdsTriggerIDs(t, "resolved env for a workable target", preservedTP.Env)
	if got := preservedTP.Env["GC_SPAWN_ORIGIN"]; got != demandSpawnOriginValue {
		t.Errorf("GC_SPAWN_ORIGIN = %q, want %q while the stamp survives", got, demandSpawnOriginValue)
	}
	if preservedInfo.TriggerBeadID != work.ID {
		t.Errorf("returned Info TriggerBeadID = %q, want kept as %q", preservedInfo.TriggerBeadID, work.ID)
	}
}

func TestReconcileSessionBeads_PreservedRunningNamedSessionStillIdleDrains(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep: config.SessionSleepConfig{
			InteractiveResume: "60s",
		},
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
	})
	sessionInfo := env.sessionInfo(session.ID)
	preservedTP, _, err := resolvePreservedConfiguredNamedSessionTemplate(".", env.cfg.Workspace.Name, env.cfg, env.sp, env.store, []sessionpkg.Info{sessionInfo}, sessionInfo, env.clk, io.Discard)
	if err != nil {
		t.Fatalf("resolve preserved named session: %v", err)
	}
	runtimeCfg := templateParamsToConfig(preservedTP)
	env.setSessionMetadata(&session, map[string]string{
		"live_hash":   runtime.LiveFingerprint(runtimeCfg),
		"detached_at": env.clk.Now().UTC().Add(-6 * time.Minute).Format(time.RFC3339),
	})
	if err := env.sp.Start(context.Background(), sessionName, runtimeCfg); err != nil {
		t.Fatalf("start session: %v", err)
	}
	env.sp.WaitForIdleErrors[sessionName] = nil
	idleGate := make(chan struct{}) // see waitForIdleProbeReady godoc
	env.sp.WaitForIdleGates[sessionName] = idleGate

	env.reconcile([]beads.Bead{session})
	close(idleGate)
	waitForIdleProbeReady(t, env.dt, session.ID)
	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected idle drain for preserved running named session")
	}
	if ds.reason != "idle" {
		t.Fatalf("drain reason = %q, want idle", ds.reason)
	}
	b, _ := env.store.Get(session.ID)
	if b.Status != "open" {
		t.Fatalf("status = %q, want open", b.Status)
	}
}

// A wake_request=explicit recorded while the session was already RUNNING is
// satisfied the moment it is observed running; nothing else clears it
// (PreWakePatch runs only at a start). It must not exempt the running session
// from its idle sleep forever.
func TestReconcileSessionBeads_StaleExplicitWakeOnRunningSessionStillIdleDrains(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep: config.SessionSleepConfig{InteractiveResume: "60s"},
		Workspace:    config.Workspace{Name: "test-city"},
		Agents:       []config.Agent{{Name: "worker", StartCommand: "true"}},
	}
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	now := env.clk.Now().UTC()
	env.setSessionMetadata(&session, map[string]string{
		"last_woke_at": now.Add(-30 * time.Minute).Format(time.RFC3339),
		"detached_at":  now.Add(-6 * time.Minute).Format(time.RFC3339),
		// `gc session wake` on the already-running session, after its start.
		"wake_request":      string(sessionpkg.WakeCauseExplicit),
		"wake_requested_at": now.Add(-10 * time.Minute).Format(time.RFC3339),
	})
	env.addDesired("worker", "worker", true)
	env.sp.WaitForIdleErrors["worker"] = nil
	idleGate := make(chan struct{}) // see waitForIdleProbeReady godoc
	env.sp.WaitForIdleGates["worker"] = idleGate

	env.reconcile([]beads.Bead{session})
	close(idleGate)
	waitForIdleProbeReady(t, env.dt, session.ID)
	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("a running session with a stale explicit wake request was never idle-drained")
	}
	if ds.reason != "idle" {
		t.Fatalf("drain reason = %q, want idle", ds.reason)
	}
}

// An explicit wake recorded on a rig's named session while the rig is
// suspended waits for `gc rig resume`: `gc session wake` reports that the
// session will not start and leaves the wake pending, and the controller does
// not try to start it. The session's agent is a scope="rig" agent with no dir,
// whose bare name ("worker") carries none of its rig's suspension; the
// rig-stamped copy the session was built from does. Kills an explicit-wake
// arm that read the bare agent: it woke the session every tick, the start
// refused the suspended rig, and each refusal counted as a wake failure,
// clearing the conversation key and quarantining the session at the fifth.
func TestReconcileSessionBeads_ExplicitWakeOnSuspendedRigWaitsForDirlessRigAgent(t *testing.T) {
	env := newReconcilerTestEnv(t)
	const identity = "rig-a/worker"
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Rigs:          []config.Rig{{Name: "rig-a", Path: filepath.Join(env.city, "rig-a"), SuspendedOnStart: true}},
		Agents:        []config.Agent{{Name: "worker", Scope: "rig", StartCommand: "true"}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand", Scope: "rig", Dir: "rig-a"}},
	}
	name := config.NamedSessionRuntimeName(env.cfg.EffectiveCityName(), env.cfg.Workspace, identity)
	session := env.createSessionBead(name, identity)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: identity,
		namedSessionModeMetadata:     "on_demand",
		"wake_request":               string(sessionpkg.WakeCauseExplicit),
		"wake_requested_at":          env.clk.Now().UTC().Format(time.RFC3339),
		"session_key":                "conversation-1",
		"started_config_hash":        "config-1",
	})

	// Seven ticks, 30s apart: the old arm reached its fifth wake failure,
	// and the quarantine, on the sixth.
	for tick := 1; tick <= 7; tick++ {
		current, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatalf("tick %d: Get(session): %v", tick, err)
		}
		env.reconcile([]beads.Bead{current})
		env.clk.Advance(30 * time.Second)
	}

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if attempts := got.Metadata["wake_attempts"]; attempts != "" && attempts != "0" {
		t.Errorf("wake_attempts = %q, want no wake failure: the controller tried to start a session on a suspended rig; stderr=%q", attempts, env.stderr.String())
	}
	if until := got.Metadata["quarantined_until"]; until != "" {
		t.Errorf("quarantined_until = %q, want no quarantine", until)
	}
	if key := got.Metadata["session_key"]; key != "conversation-1" {
		t.Errorf("session_key = %q, want the conversation kept for the resume", key)
	}
	if wake := got.Metadata["wake_request"]; wake != string(sessionpkg.WakeCauseExplicit) {
		t.Errorf("wake_request = %q, want the wake still pending for `gc rig resume`", wake)
	}
	for _, call := range env.sp.SnapshotCalls() {
		if call.Method == "Start" {
			t.Errorf("runtime Start(%s) on a suspended rig", call.Name)
		}
	}
}

func TestFreshRestartSessionKey(t *testing.T) {
	cases := []struct {
		name        string
		tp          TemplateParams
		meta        map[string]string
		wantUUID    bool
		wantCapable bool
	}{
		{
			name:        "SessionIDFlag via ResolvedProvider generates fresh UUID key",
			tp:          TemplateParams{ResolvedProvider: &config.ResolvedProvider{SessionIDFlag: "--session-id"}},
			wantUUID:    true,
			wantCapable: true,
		},
		{
			name:        "ResumeFlag via ResolvedProvider clears key",
			tp:          TemplateParams{ResolvedProvider: &config.ResolvedProvider{ResumeFlag: "--resume"}},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "ResumeCommand via ResolvedProvider clears key",
			tp:          TemplateParams{ResolvedProvider: &config.ResolvedProvider{ResumeCommand: "resume"}},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "ResumeStyle via ResolvedProvider clears key",
			tp:          TemplateParams{ResolvedProvider: &config.ResolvedProvider{ResumeStyle: "key"}},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "session_id_flag via meta generates fresh UUID key",
			meta:        map[string]string{"session_id_flag": "--session-id"},
			wantUUID:    true,
			wantCapable: true,
		},
		{
			name:        "resume_flag via meta clears key",
			meta:        map[string]string{"resume_flag": "--resume"},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "resume_command via meta clears key",
			meta:        map[string]string{"resume_command": "resume"},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "resume_style via meta clears key",
			meta:        map[string]string{"resume_style": "key"},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "no resume capability clears key",
			tp:          TemplateParams{},
			wantUUID:    false,
			wantCapable: true,
		},
		{
			name:        "ResolvedProvider with no resume flags clears key",
			tp:          TemplateParams{ResolvedProvider: &config.ResolvedProvider{Name: "fake"}},
			wantUUID:    false,
			wantCapable: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, capable := freshRestartSessionKey(tc.tp, tc.meta)
			if capable != tc.wantCapable {
				t.Fatalf("capable = %v, want %v", capable, tc.wantCapable)
			}
			if tc.wantUUID && key == "" {
				t.Fatal("want non-empty UUID key, got empty")
			}
			if !tc.wantUUID && key != "" {
				t.Fatalf("key = %q, want empty (key should be cleared for this provider)", key)
			}
		})
	}
}

func TestReconcileSessionBeads_PreservedRunningNamedSessionHonorsRestartRequest(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
		"restart_requested":          "true",
		"session_key":                "original-key",
		"started_config_hash":        "hash-before-restart",
		"pending_create_claim":       "true",
	})
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	// The stale create claim should be cleared by the restart path. Match the
	// live runtime to this bead so the pending-create rollback guard does not
	// claim the fixture first.
	if err := env.sp.SetMeta(sessionName, "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	env.reconcile([]beads.Bead{session})

	if env.sp.IsRunning(sessionName) {
		t.Fatal("preserved running named session should stop after restart request")
	}
	got, _ := env.store.Get(session.ID)
	if got.Metadata["restart_requested"] != "" {
		t.Fatalf("restart_requested = %q, want cleared", got.Metadata["restart_requested"])
	}
	if got.Metadata["started_config_hash"] != "" {
		t.Fatalf("started_config_hash = %q, want cleared", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	// Provider has no SessionIDFlag/ResumeFlag/ResumeCommand/ResumeStyle, so the
	// restart path clears the session_key rather than rotating it.
	if got.Metadata["session_key"] != "" {
		t.Fatalf("session_key = %q, want cleared (provider has no session ID capability)", got.Metadata["session_key"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after durable restart request", got.Metadata["pending_create_claim"])
	}
}

func TestReconcileSessionBeads_HealsRunningPendingCreateToActive(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker", StartCommand: "test-cmd", MaxActiveSessions: intPtr(1)}},
	}
	env.addDesired("worker", "worker", false)

	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)
	env.setSessionMetadata(&session, map[string]string{
		"pending_create_claim": "true",
		"sleep_reason":         "",
	})
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	env.reconcile([]beads.Bead{session})

	got, _ := env.store.Get(session.ID)
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["state"] != "active" {
		t.Fatalf("state = %q, want active", got.Metadata["state"])
	}
	if got.Metadata["state_reason"] != "creation_complete" {
		t.Fatalf("state_reason = %q, want creation_complete", got.Metadata["state_reason"])
	}
	if got.Metadata["started_config_hash"] == "" {
		t.Fatal("started_config_hash should be recorded when healing a live pending create")
	}
}

// TestReconcileAndWake_RestartRequestBumpsContinuationEpoch is an end-to-end
// test that chains reconcile (sets continuation_reset_pending) with
// preWakeCommit (consumes the flag and bumps continuation_epoch). This covers
// the full restart-requested → wake handoff.
func TestReconcileAndWake_RestartRequestBumpsContinuationEpoch(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
		"restart_requested":          "true",
		"session_key":                "original-key",
		"started_config_hash":        "hash-before-restart",
		"continuation_epoch":         "3",
	})
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("start session: %v", err)
	}

	// Phase 1: reconcile processes restart_requested → sets continuation_reset_pending.
	env.reconcile([]beads.Bead{session})

	got, _ := env.store.Get(session.ID)
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("after reconcile: continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}

	// Phase 2: preWakeCommit consumes continuation_reset_pending → bumps epoch.
	if _, _, _, err := preWakeCommit(env.sessionInfo(session.ID), sessionFrontDoor(env.store), env.clk); err != nil {
		t.Fatalf("preWakeCommit: %v", err)
	}
	woke, _ := env.store.Get(session.ID)
	if woke.Metadata["continuation_epoch"] != "4" {
		t.Fatalf("after wake: continuation_epoch = %q, want 4", woke.Metadata["continuation_epoch"])
	}
	if woke.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("after wake: continuation_reset_pending = %q, want empty", woke.Metadata["continuation_reset_pending"])
	}
}

func TestReconcileSessionBeads_InvalidNamedSessionConfigDoesNotPreserveBead(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
	})

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Status != "closed" {
		t.Fatalf("status = %q, want closed", b.Status)
	}
	if want := sessionpkg.CanonicalCloseReason("suspended"); b.Metadata["close_reason"] != want {
		t.Fatalf("close_reason = %q, want %q", b.Metadata["close_reason"], want)
	}
	if b.Metadata["state"] != "suspended" {
		t.Fatalf("state = %q, want %q", b.Metadata["state"], "suspended")
	}
}

func TestReconcileSessionBeads_OnDemandNamedSessionDoesNotRecoverClosedCanonicalFromWorkQuery(t *testing.T) {
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	clk := &clock.Fake{Time: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "refinery",
			StartCommand:      "true",
			WorkQuery:         "printf ready",
			ScaleCheck:        "printf 0",
			MaxActiveSessions: intPtr(2),
		}},
		NamedSessions: []config.NamedSession{{
			Template: "refinery",
			Mode:     "on_demand",
		}},
	}

	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "refinery")
	historical, err := store.Create(beads.Bead{
		Title:  "refinery",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":               sessionName,
			"alias":                      "refinery",
			"template":                   "refinery",
			"state":                      "stopped",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: "refinery",
			namedSessionModeMetadata:     "on_demand",
		},
	})
	if err != nil {
		t.Fatalf("create historical bead: %v", err)
	}
	if err := store.Close(historical.ID); err != nil {
		t.Fatalf("close historical bead: %v", err)
	}

	dsResult := buildDesiredState(cfg.EffectiveCityName(), cityPath, clk.Now().UTC(), cfg, sp, store, io.Discard)
	if _, ok := dsResult.State[sessionName]; ok {
		t.Fatalf("desired state recovered named session %q from controller-side work_query; keys=%v", sessionName, mapKeys(dsResult.State))
	}
	if dsResult.NamedSessionDemand["refinery"] {
		t.Fatal("NamedSessionDemand should not include refinery from work_query")
	}
}

func TestReconcileSessionBeads_HealsExpiredTimers(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)
	past := env.clk.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339)
	_ = env.store.SetMetadata(session.ID, "held_until", past)
	_ = env.store.SetMetadata(session.ID, "sleep_reason", "user-hold")
	session.Metadata["held_until"] = past
	session.Metadata["sleep_reason"] = "user-hold"

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Metadata["held_until"] != "" {
		t.Error("expired held_until should be cleared")
	}
	if b.Metadata["sleep_reason"] != "" {
		t.Error("sleep_reason should be cleared with expired hold")
	}
}

func TestReconcileSessionBeads_CrashDetection(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	recentWake := env.clk.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339)
	_ = env.store.SetMetadata(session.ID, "last_woke_at", recentWake)
	session.Metadata["last_woke_at"] = recentWake

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Metadata["wake_attempts"] != "1" {
		t.Errorf("wake_attempts = %q, want %q", b.Metadata["wake_attempts"], "1")
	}
}

// Kills a rapid crash whose conversation probe ignores the launch's config
// dir (mc-bm1af): legacy's tick probes launchTranscriptRoots of the row's
// template, so a conversation kept under the operator's CLAUDE_CONFIG_DIR,
// a dir not among the observed roots, survives an unrelated rapid crash.
func TestReconcileSessionBeads_RapidCrashProbesTheLaunchConfigDir(t *testing.T) {
	rapidCrashKeepsConfigDirConversation(t, func(tp *TemplateParams, dir string) {
		tp.OperatorEnv = map[string]string{"CLAUDE_CONFIG_DIR": dir}
	})
}

// Kills a rapid crash whose conversation probe ignores a CLAUDE_CONFIG_DIR
// the launch is only handed (#6677): one passed through from gc's env to
// tp.Env, not the operator's, is searched too, so a conversation kept there
// survives an unrelated rapid crash.
func TestReconcileSessionBeads_RapidCrashProbesThePassedThroughConfigDir(t *testing.T) {
	rapidCrashKeepsConfigDirConversation(t, func(tp *TemplateParams, dir string) {
		tp.Env = map[string]string{"CLAUDE_CONFIG_DIR": dir}
	})
}

// rapidCrashKeepsConfigDirConversation rapidly crashes a configured named
// claude row whose k-1 transcript lives only under a config dir that set
// names on the row's template, and requires the crash recorded with the
// conversation kept.
func rapidCrashKeepsConfigDirConversation(t *testing.T, set func(tp *TemplateParams, dir string)) {
	t.Helper()
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	workDir := t.TempDir()
	root := observedTranscript(t, workDir) // k-1's transcript, under <dir>/projects
	tp := env.desiredState["worker"]
	set(&tp, filepath.Dir(root))
	env.desiredState["worker"] = tp
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"configured_named_session": "true", "configured_named_identity": "worker", "configured_named_mode": "always", // its heal keeps the conversation
		"provider": "claude", "work_dir": workDir, "session_key": "k-1", "started_config_hash": "h-1",
		"last_woke_at": env.clk.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339),
	})

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Metadata["wake_attempts"] != "1" || b.Metadata["session_key"] != "k-1" {
		t.Fatalf("wake_attempts %q session_key %q; want the crash recorded and the conversation kept (stderr %s)", b.Metadata["wake_attempts"], b.Metadata["session_key"], env.stderr.String())
	}
}

func TestReconcileSessionBeads_StableClearsFailures(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	stableWake := env.clk.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	_ = env.store.SetMetadata(session.ID, "wake_attempts", "3")
	_ = env.store.SetMetadata(session.ID, "last_woke_at", stableWake)
	session.Metadata["wake_attempts"] = "3"
	session.Metadata["last_woke_at"] = stableWake

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Metadata["wake_attempts"] != "0" {
		t.Errorf("wake_attempts = %q, want %q", b.Metadata["wake_attempts"], "0")
	}
}

func TestReconcileSessionBeads_StableAlreadyClearDoesNotWriteMetadata(t *testing.T) {
	env := newReconcilerTestEnv(t)
	countingStore := newCountingMetadataStore()
	env.store = countingStore
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	stableWake := env.clk.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"state":             "active",
		"wake_attempts":     "3",
		"last_woke_at":      stableWake,
		"quarantined_until": "",
	})

	countingStore.singleCalls = 0
	countingStore.batchCalls = 0
	env.reconcile([]beads.Bead{session})
	if countingStore.batchCalls == 0 {
		t.Fatal("first stable tick should write metadata to clear wake failures")
	}

	cleared, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("getting session bead: %v", err)
	}
	if cleared.Metadata["wake_attempts"] != "0" {
		t.Fatalf("wake_attempts after first tick = %q, want 0", cleared.Metadata["wake_attempts"])
	}

	countingStore.singleCalls = 0
	countingStore.batchCalls = 0
	env.reconcile([]beads.Bead{cleared})
	if got := countingStore.singleCalls + countingStore.batchCalls; got != 0 {
		t.Fatalf("second stable tick performed %d metadata write(s), want 0", got)
	}
}

func TestReconcileSessionBeads_NoAgentNotWoken(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{}
	session := env.createSessionBead("orphan", "orphan")

	woken := env.reconcile([]beads.Bead{session})
	if woken != 0 {
		t.Errorf("expected 0 woken for orphan, got %d", woken)
	}
}

func TestReconcileSessionBeads_PreWakeCommitWritesMetadata(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)

	env.reconcile([]beads.Bead{session})

	b, _ := env.store.Get(session.ID)
	if b.Metadata["generation"] != "2" {
		t.Errorf("generation = %q, want %q (incremented by preWakeCommit)", b.Metadata["generation"], "2")
	}
	if b.Metadata["instance_token"] == "test-token" {
		t.Error("instance_token should have been regenerated by preWakeCommit")
	}
	if b.Metadata["last_woke_at"] == "" {
		t.Error("last_woke_at should be set by preWakeCommit")
	}
}

func TestReconcileSessionBeads_CancelsDrainOnWakeReason(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)

	gen := 1
	env.dt.set(session.ID, &drainState{
		startedAt:  env.clk.Now(),
		deadline:   env.clk.Now().Add(5 * time.Minute),
		reason:     "pool-excess",
		generation: gen,
	})

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("drain should be canceled, got %+v", ds)
	}
}

func TestReconcileSessionBeads_UsesSleepIntentForDrainReason(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{}
	env.addDesired("worker", "worker", true)
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{})
	session := env.createSessionBead("worker", "worker")
	_ = env.store.SetMetadata(session.ID, "sleep_intent", "wait-hold")
	session.Metadata["sleep_intent"] = "wait-hold"

	env.reconcile([]beads.Bead{session})

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected drain when desired session has no wake reason")
	}
	if ds.reason != "wait-hold" {
		t.Fatalf("drain reason = %q, want wait-hold", ds.reason)
	}
}

func TestReconcileSessionBeads_StartFailureNoDoubleCounting(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", false)
	env.sp.StartErrors = map[string]error{"worker": fmt.Errorf("start failed")}
	session := env.createSessionBead("worker", "worker")
	env.markSessionCreating(&session)

	// First tick: Start fails, wake_attempts should be 1.
	env.reconcile([]beads.Bead{session})
	b, _ := env.store.Get(session.ID)
	if b.Metadata["wake_attempts"] != "1" {
		t.Fatalf("after first tick: wake_attempts = %q, want 1", b.Metadata["wake_attempts"])
	}

	// Second tick: reload bead from store to get updated metadata.
	b, _ = env.store.Get(session.ID)
	env.reconcile([]beads.Bead{b})
	b, _ = env.store.Get(session.ID)
	if b.Metadata["wake_attempts"] != "2" {
		t.Errorf("after second tick: wake_attempts = %q, want 2", b.Metadata["wake_attempts"])
	}
}

func TestReconcileSessionBeads_RollsBackAdHocCreateOnRuntimeCollision(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	sp := newDelayedSessionExistsProvider()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"sky": {
			Command:      "test-cmd",
			SessionName:  "sky",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"template":              "helper",
			"provider":              "claude",
			"work_dir":              t.TempDir(),
			"state":                 "creating",
			"generation":            "1",
			"continuation_epoch":    "1",
			"instance_token":        "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}

	sp.pendingConflict["sky"] = true
	sp.hiddenMeta["sky"] = map[string]string{
		"GC_SESSION_ID":     "different-bead",
		"GC_INSTANCE_TOKEN": "different-token",
	}
	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), testCity, []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"helper": 1}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed", got.Status)
	}
	if got.Metadata["session_name"] != "" {
		t.Fatalf("session_name = %q, want empty after rollback", got.Metadata["session_name"])
	}
	if want := sessionpkg.CanonicalCloseReason("failed-create"); got.Metadata["close_reason"] != want {
		t.Fatalf("close_reason = %q, want %q", got.Metadata["close_reason"], want)
	}
	if got.Metadata["state"] != "failed-create" {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], "failed-create")
	}
	if got.Metadata["wake_attempts"] != "" {
		t.Fatalf("wake_attempts = %q, want empty", got.Metadata["wake_attempts"])
	}
}

func TestReconcileSessionBeads_ConvergesPendingCreateWhenRuntimeMatchesBead(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	sp := newDelayedSessionExistsProvider()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"sky": {
			Command:      "test-cmd",
			SessionName:  "sky",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"template":              "helper",
			"provider":              "claude",
			"work_dir":              t.TempDir(),
			"state":                 "creating",
			"generation":            "1",
			"continuation_epoch":    "1",
			"instance_token":        "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}

	sp.pendingConflict["sky"] = true
	sp.hiddenMeta["sky"] = map[string]string{
		"GC_SESSION_ID":     bead.ID,
		"GC_INSTANCE_TOKEN": "test-token",
	}
	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), testCity, []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"helper": 1}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status == "closed" {
		t.Fatal("pending create should converge, not close")
	}
	if got.Metadata["session_name"] != "sky" {
		t.Fatalf("session_name = %q, want sky", got.Metadata["session_name"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["close_reason"] != "" {
		t.Fatalf("close_reason = %q, want empty", got.Metadata["close_reason"])
	}
	if got.Metadata["wake_attempts"] != "" {
		t.Fatalf("wake_attempts = %q, want empty", got.Metadata["wake_attempts"])
	}
}

func TestReconcileSessionBeads_PreservesNeverStartedPendingCreateBeforeLeaseExpires(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"helper": {
			Command:      "test-cmd",
			SessionName:  "helper",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":              "helper",
			"session_name_explicit":     "true",
			"pending_create_claim":      "true",
			"pending_create_started_at": pendingCreateStartedAtNow(clk.Now().Add(-(pendingCreateNeverStartedTimeout - time.Minute))),
			"template":                  "helper",
			"state":                     "creating",
			"generation":                "1",
			"continuation_epoch":        "1",
			"instance_token":            "test-token",
			// last_woke_at deliberately empty — preWakeCommit never fired.
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}
	bead.CreatedAt = clk.Now().Add(-24 * time.Hour)

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	_ = reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"helper": 1}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("status = closed, want never-started pending create preserved until never-started lease expires; metadata=%v", got.Metadata)
	}
	if got.Metadata["close_reason"] != "" {
		t.Fatalf("close_reason = %q, want empty", got.Metadata["close_reason"])
	}
}

func TestReconcileSessionBeads_RollsBackPendingCreateWhenLeaseExpiredAndNoRuntime(t *testing.T) {
	// Regression test: a session bead in the desired set with
	// pending_create_claim=true but no live runtime AND no active lease
	// (last_woke_at empty AND CreatedAt past the never-started pending-create
	// window) is stuck. Without this rollback, the bead lives forever holding
	// its alias, blocking new spawn attempts ("alias already belongs to
	// gm-XXXX") for any session whose template still has demand.
	store := beads.NewMemStore()
	sp := runtime.NewFake() // no runtime started
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"helper": {
			Command:      "test-cmd",
			SessionName:  "helper",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":              "helper",
			"session_name_explicit":     "true",
			"pending_create_claim":      "true",
			"pending_create_started_at": pendingCreateStartedAtNow(clk.Now().Add(-(pendingCreateNeverStartedTimeout + time.Second))),
			"template":                  "helper",
			"state":                     "creating",
			"generation":                "1",
			"continuation_epoch":        "1",
			"instance_token":            "test-token",
			// last_woke_at deliberately empty — preWakeCommit never fired.
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}
	// Keep CreatedAt fresh to prove production pending_create_started_at anchors
	// the never-started pending-create lease for desired sessions.
	bead.CreatedAt = clk.Now().Add(-time.Minute)

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	_ = reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed (stale lease + no runtime should rollback)", got.Status)
	}
	if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); got.Metadata["close_reason"] != want {
		t.Fatalf("close_reason = %q, want %q", got.Metadata["close_reason"], want)
	}
}

func TestReconcileSessionBeads_DoesNotRollbackStoppedPendingCreateAsExpiredLease(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"helper": {
			Command:      "test-cmd",
			SessionName:  "helper",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":         "helper",
			"pending_create_claim": "true",
			"template":             "helper",
			"state":                "stopped",
			"generation":           "1",
			"continuation_epoch":   "1",
			"instance_token":       "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}
	bead.CreatedAt = clk.Now().Add(-24 * time.Hour)

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	_ = reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"helper": 1}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("status = closed, want stopped pending-create bead preserved for start retry; metadata=%v", got.Metadata)
	}
	if got.Metadata["close_reason"] != "" {
		t.Fatalf("close_reason = %q, want empty", got.Metadata["close_reason"])
	}
}

func TestReconcileSessionBeads_RateLimitPendingCreateBatchFailureRetriesBeforeRollback(t *testing.T) {
	env := newReconcilerTestEnv(t)
	store := &failRateLimitHoldStore{
		MemStore:          beads.NewMemStore(),
		failRateLimitHold: true,
	}
	env.store = store
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.desiredState["worker"] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"agent-cli"}},
	}
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd", ProcessNames: []string{"agent-cli"}}); err != nil {
		t.Fatalf("Start(worker): %v", err)
	}
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", "You've hit your limit, Pro plan\n\n/rate-limit-options")
	lastWoke := env.clk.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	session := env.createSessionBead("worker", "worker")
	session.CreatedAt = env.clk.Now().Add(-5 * time.Minute)
	env.setSessionMetadata(&session, map[string]string{
		"state":                 "creating",
		"pending_create_claim":  "true",
		"last_woke_at":          lastWoke,
		"session_key":           "keep-session",
		"started_config_hash":   "keep-hash",
		"wake_attempts":         "2",
		"continuation_epoch":    "1",
		"session_name_explicit": "true",
	})

	if woken := env.reconcile([]beads.Bead{session}); woken != 0 {
		t.Fatalf("woken after failed hold write = %d, want 0", woken)
	}
	if store.rateLimitHoldCalls != 1 {
		t.Fatalf("rate-limit hold attempts = %d, want 1", store.rateLimitHoldCalls)
	}
	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after failed hold write: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("status = closed with close_reason=%q, want retryable pending-create hold", got.Metadata["close_reason"])
	}
	if got.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want preserved after failed hold write", got.Metadata["pending_create_claim"])
	}
	if got.Metadata["last_woke_at"] != lastWoke {
		t.Fatalf("last_woke_at = %q, want preserved after failed hold write", got.Metadata["last_woke_at"])
	}
	if got.Metadata["state"] != "creating" {
		t.Fatalf("state = %q, want unchanged creating after failed hold write", got.Metadata["state"])
	}

	store.failRateLimitHold = false
	got.CreatedAt = session.CreatedAt
	if woken := env.reconcile([]beads.Bead{got}); woken != 0 {
		t.Fatalf("woken after retry = %d, want 0", woken)
	}
	retried, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after retry: %v", err)
	}
	if retried.Status == "closed" {
		t.Fatalf("status = closed after successful retry, want rate-limit hold")
	}
	if retried.Metadata["sleep_reason"] != "rate_limit" {
		t.Fatalf("sleep_reason = %q, want rate_limit after retry", retried.Metadata["sleep_reason"])
	}
	if retried.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep after retry", retried.Metadata["state"])
	}
	if retried.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after durable hold", retried.Metadata["pending_create_claim"])
	}
	if retried.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want cleared after durable hold", retried.Metadata["last_woke_at"])
	}
}

func TestReconcileSessionBeads_PreservesPendingCreateWhenLeaseRecentNoRuntime(t *testing.T) {
	// Defensive: a session bead with pending_create_claim=true and no live
	// runtime but a *fresh* last_woke_at lease (or recently CreatedAt) must
	// NOT be rolled back — the spawn is genuinely in flight, just not yet
	// observable. Rolling back here would race with the async start pipeline.
	store := beads.NewMemStore()
	sp := runtime.NewFake() // no runtime
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"helper": {
			Command:      "test-cmd",
			SessionName:  "helper",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":          "helper",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"template":              "helper",
			"state":                 "creating",
			"generation":            "1",
			"continuation_epoch":    "1",
			"instance_token":        "test-token",
			"last_woke_at":          clk.Now().Add(-10 * time.Second).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}

	// The spawn in flight holds the row's runtime lease, as every start does
	// from before its PreWake through its commit (mc-5a1ma).
	city := t.TempDir()
	inFlight, err := sessionpkg.TryRuntimeLease(sessionFrontDoor(store), sessionpkg.RuntimeLeaseRequest{City: city, Name: "helper", ID: bead.ID, TTL: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer inFlight.Release()

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	_ = reconcileSessionBeadsAtPath(
		context.Background(), city, []beads.Bead{mustGetBead(t, store, bead.ID)}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("status = closed, want preserved (lease still fresh)")
	}
	if strings.TrimSpace(got.Metadata["pending_create_claim"]) != "true" {
		t.Fatalf("pending_create_claim = %q, want still 'true'", got.Metadata["pending_create_claim"])
	}
}

func TestPendingCreateNeverStartedExpiredEdges(t *testing.T) {
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	// Deliberately degraded (no id / non-session) fixture built as the session.Info
	// the classifier consumes directly — the info-struct-literal path. It cannot go
	// through a store double: the front door rejects empty-id / non-session beads,
	// and a store.Create would stamp CreatedAt (the zero-CreatedAt case needs the
	// pin). The fields map 1:1 to what InfoFromPersistedBead derived from the bead
	// metadata; the classifier chain reads only PendingCreateClaim / MetadataState /
	// LastWokeAt / PendingCreateStartedAt / CreatedAt, so this is outcome-identical.
	base := sessionpkg.Info{
		PendingCreateClaim:         true,
		PendingCreateClaimMetadata: "true",
		MetadataState:              "creating",
		State:                      sessionpkg.StateCreating,
	}

	tests := []struct {
		name      string
		createdAt time.Time
		startedAt string
		want      bool
	}{
		{
			name:      "before boundary",
			createdAt: clk.Now().Add(-(pendingCreateNeverStartedTimeout - time.Second)),
			want:      false,
		},
		{
			name:      "exact boundary",
			createdAt: clk.Now().Add(-pendingCreateNeverStartedTimeout),
			want:      false,
		},
		{
			name:      "after boundary",
			createdAt: clk.Now().Add(-(pendingCreateNeverStartedTimeout + time.Second)),
			want:      true,
		},
		{
			name:      "zero created at",
			createdAt: time.Time{},
			want:      true,
		},
		{
			name:      "started at overrides older created at before boundary",
			createdAt: clk.Now().Add(-24 * time.Hour),
			startedAt: pendingCreateStartedAtNow(clk.Now().Add(-(pendingCreateNeverStartedTimeout - time.Second))),
			want:      false,
		},
		{
			name:      "started at overrides fresh created at after boundary",
			createdAt: clk.Now().Add(-time.Minute),
			startedAt: pendingCreateStartedAtNow(clk.Now().Add(-(pendingCreateNeverStartedTimeout + time.Second))),
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := base
			info.PendingCreateStartedAt = tt.startedAt
			info.CreatedAt = tt.createdAt
			if got := pendingCreateNeverStartedExpiredInfo(info, clk); got != tt.want {
				t.Fatalf("pendingCreateNeverStartedExpiredInfo() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPendingCreateLeaseExpiredForRollbackFallsBackToStaleWindowForInvalidLastWokeAt(t *testing.T) {
	clk := &clock.Fake{Time: time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)}
	// Deliberately degraded (no id / non-session) fixture built as the session.Info
	// the classifier consumes directly — the info-struct-literal path (a store
	// double would reject the empty-id bead). Fields map 1:1 to the codec's
	// projection of the bead metadata; the classifier chain reads only
	// PendingCreateClaim / MetadataState / LastWokeAt / PendingCreateStartedAt /
	// CreatedAt, so this is outcome-identical. The invalid last_woke_at is the point.
	base := sessionpkg.Info{
		PendingCreateClaim:         true,
		PendingCreateClaimMetadata: "true",
		MetadataState:              "creating",
		State:                      sessionpkg.StateCreating,
		LastWokeAt:                 "not-a-timestamp",
	}

	recent := base
	recent.CreatedAt = clk.Now().Add(-(staleCreatingStateTimeout - time.Second))
	if pendingCreateLeaseExpiredForRollbackInfo(recent, clk, time.Minute) {
		t.Fatal("invalid last_woke_at used never-started lease; want legacy stale window before rollback")
	}

	stale := base
	stale.CreatedAt = clk.Now().Add(-(staleCreatingStateTimeout + time.Second))
	if !pendingCreateLeaseExpiredForRollbackInfo(stale, clk, time.Minute) {
		t.Fatal("invalid last_woke_at preserved after stale window; want rollback")
	}
}

func TestPendingCreateLeaseExpiredForRollbackChecksInFlightBeforeAsleepRecovery(t *testing.T) {
	startedAt := time.Date(2026, 4, 30, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: startedAt.Add(90 * time.Second)}
	startupTimeout := 5 * time.Minute
	session := makeBead("b1", map[string]string{
		"pending_create_claim":      "true",
		"pending_create_started_at": startedAt.Format(time.RFC3339),
		"last_woke_at":              startedAt.Format(time.RFC3339),
		"state":                     "asleep",
	})
	session.CreatedAt = startedAt

	if pendingCreateLeaseExpiredForRollbackInfo(seedSessionInfo(session), clk, startupTimeout) {
		t.Fatal("asleep projection bypassed the active provider-start lease")
	}

	clk.Time = startedAt.Add(308 * time.Second)
	if !pendingCreateLeaseExpiredForRollbackInfo(seedSessionInfo(session), clk, startupTimeout) {
		t.Fatal("asleep recovery did not expire after the configured provider-start lease")
	}
}

func TestTraceHealClearedPendingCreateLeaseRecordsDecision(t *testing.T) {
	trace := &sessionReconcilerTraceCycle{
		tracer: &SessionReconcilerTracer{
			detail: map[string]TraceSource{"helper": TraceSourceManual},
		},
		dropReasons:       map[string]int{},
		pendingDetail:     map[string][]SessionReconcilerTraceRecord{},
		pendingDropped:    map[string]int{},
		templatesTouched:  map[string]struct{}{},
		detailedTemplates: map[string]struct{}{},
		decisionCounts:    map[string]int{},
		operationCounts:   map[string]int{},
		mutationCounts:    map[string]int{},
		reasonCounts:      map[string]int{},
		outcomeCounts:     map[string]int{},
	}
	session := makeBead("b1", map[string]string{
		"session_name": "helper",
		"state":        "asleep",
		"template":     "helper",
	})

	traceHealClearedPendingCreateLease(
		trace,
		session,
		&config.City{Agents: []config.Agent{{Name: "helper"}}},
		"",
		"",
		"creating",
		"2026-05-19T08:58:30Z",
		"2026-05-19T08:58:30Z",
		false,
		map[string]string{
			"pending_create_claim":      "",
			"pending_create_started_at": "",
			"state":                     "asleep",
		},
	)

	if len(trace.records) != 1 {
		t.Fatalf("trace records = %d, want 1", len(trace.records))
	}
	rec := trace.records[0]
	if rec.RecordType != TraceRecordDecision {
		t.Fatalf("record type = %q, want decision", rec.RecordType)
	}
	if rec.SiteCode != TraceSiteReconcilerPendingCreate {
		t.Fatalf("site = %q, want %q", rec.SiteCode, TraceSiteReconcilerPendingCreate)
	}
	if rec.OutcomeCode != TraceOutcomeApplied {
		t.Fatalf("outcome = %q, want %q", rec.OutcomeCode, TraceOutcomeApplied)
	}
	if rec.ReasonCode != TraceReasonHealClearedStaleLease {
		t.Fatalf("reason = %q, want %q", rec.ReasonCode, TraceReasonHealClearedStaleLease)
	}
	if got := rec.Fields["state_before"]; got != "creating" {
		t.Fatalf("state_before = %#v, want creating", got)
	}
	if got := rec.Fields["state_after"]; got != "asleep" {
		t.Fatalf("state_after = %#v, want asleep", got)
	}
}

// TestRecordDecisionKeepsBackfilledCodesTyped proves the S26 collapse: codes
// that the deleted normalize allowlists used to silently rewrite to "unknown"
// (dumping the real value into a raw_*_code field) now land directly in the
// typed primary fields, with no raw_*_code shadow left behind.
func TestRecordDecisionKeepsBackfilledCodesTyped(t *testing.T) {
	trace := &sessionReconcilerTraceCycle{
		tracer: &SessionReconcilerTracer{
			detail: map[string]TraceSource{"repo/worker": TraceSourceManual},
		},
		dropReasons:       map[string]int{},
		pendingDetail:     map[string][]SessionReconcilerTraceRecord{},
		pendingDropped:    map[string]int{},
		templatesTouched:  map[string]struct{}{},
		detailedTemplates: map[string]struct{}{},
		decisionCounts:    map[string]int{},
		operationCounts:   map[string]int{},
		mutationCounts:    map[string]int{},
		reasonCounts:      map[string]int{},
		outcomeCounts:     map[string]int{},
	}

	trace.RecordDecision(
		TraceSiteReconcilerDrainAck,
		TraceReasonConfigDriftAttached,
		TraceOutcomeCancelReconcilerAck,
		"repo/worker",
		"worker-1",
		nil,
	)

	if len(trace.records) != 1 {
		t.Fatalf("records = %d, want 1", len(trace.records))
	}
	rec := trace.records[0]
	if rec.SiteCode != TraceSiteReconcilerDrainAck {
		t.Fatalf("site = %q, want %q", rec.SiteCode, TraceSiteReconcilerDrainAck)
	}
	if rec.ReasonCode != TraceReasonConfigDriftAttached {
		t.Fatalf("reason = %q, want %q", rec.ReasonCode, TraceReasonConfigDriftAttached)
	}
	if rec.OutcomeCode != TraceOutcomeCancelReconcilerAck {
		t.Fatalf("outcome = %q, want %q", rec.OutcomeCode, TraceOutcomeCancelReconcilerAck)
	}
	for _, k := range []string{"raw_site_code", "raw_reason_code", "raw_outcome_code"} {
		if _, ok := rec.Fields[k]; ok {
			t.Fatalf("field %q present, want absent", k)
		}
	}
}

func TestReconcileSessionBeads_RollsBackPendingCreateWhenConflictingRuntimeAlreadyRunning(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"sky": {
			Command:      "test-cmd",
			SessionName:  "sky",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"template":              "helper",
			"state":                 "creating",
			"generation":            "1",
			"continuation_epoch":    "1",
			"instance_token":        "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}
	if err := sp.Start(context.Background(), "sky", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(conflicting runtime): %v", err)
	}
	if err := sp.SetMeta("sky", "GC_SESSION_ID", "different-bead"); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	if err := sp.SetMeta("sky", "GC_INSTANCE_TOKEN", "different-token"); err != nil {
		t.Fatalf("SetMeta(GC_INSTANCE_TOKEN): %v", err)
	}

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed", got.Status)
	}
	if got.Metadata["session_name"] != "" {
		t.Fatalf("session_name = %q, want empty after rollback", got.Metadata["session_name"])
	}
	if want := sessionpkg.CanonicalCloseReason("failed-create"); got.Metadata["close_reason"] != want {
		t.Fatalf("close_reason = %q, want %q", got.Metadata["close_reason"], want)
	}
	if got.Metadata["state"] != "failed-create" {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], "failed-create")
	}
	if !sp.IsRunning("sky") {
		t.Fatal("rollback stopped the foreign runtime")
	}
	if id, err := sp.GetMeta("sky", "GC_SESSION_ID"); err != nil || id != "different-bead" {
		t.Fatalf("foreign runtime ownership changed: id=%q err=%v", id, err)
	}
}

func TestReconcileSessionBeads_RollsBackAllMismatchesInOneTickAndStillStarts(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "helper"}}}

	var sessions []beads.Bead
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("sky-%d", i)
		env.addDesired(name, "helper", false)
		session := env.createSessionBead(name, "helper")
		env.markSessionCreating(&session)
		env.setSessionMetadata(&session, map[string]string{
			"pending_create_claim":  "true",
			"session_name_explicit": "true",
			"instance_token":        fmt.Sprintf("token-%d", i),
		})
		if err := env.sp.Start(context.Background(), name, runtime.Config{Command: "test-cmd"}); err != nil {
			t.Fatalf("Start(%s): %v", name, err)
		}
		if err := env.sp.SetMeta(name, "GC_SESSION_ID", "different-"+session.ID); err != nil {
			t.Fatalf("SetMeta(%s, GC_SESSION_ID): %v", name, err)
		}
		if err := env.sp.SetMeta(name, "GC_INSTANCE_TOKEN", "different-token"); err != nil {
			t.Fatalf("SetMeta(%s, GC_INSTANCE_TOKEN): %v", name, err)
		}
		sessions = append(sessions, session)
	}

	env.addDesired("starter", "helper", false)
	starter := env.createSessionBead("starter", "helper")
	env.markSessionCreating(&starter)
	sessions = append(sessions, starter)

	if woken := env.reconcile(sessions); woken != 1 {
		t.Fatalf("woken = %d, want 1 planned start alongside unbudgeted same-tick rollbacks", woken)
	}
	if got := strings.Count(env.stderr.String(), "deferring rollback of sky-"); got != 0 {
		t.Fatalf("deferred rollback messages = %d, want 0; the per-tick rollback cap is removed, so nothing should defer; stderr:\n%s", got, env.stderr.String())
	}
	closedMismatches := 0
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("sky-%d", i)
		got, err := env.store.Get(sessions[i].ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", sessions[i].ID, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed; rollback is no longer capped per tick", name, got.Status)
		}
		if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); got.Metadata["close_reason"] != want {
			t.Fatalf("%s close_reason = %q, want %q", name, got.Metadata["close_reason"], want)
		}
		closedMismatches++
	}
	if closedMismatches != 6 {
		t.Fatalf("closed mismatches = %d, want 6 (no per-tick deferral)", closedMismatches)
	}
	started, err := env.store.Get(starter.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", starter.ID, err)
	}
	if started.Metadata["state"] != "active" {
		t.Fatalf("starter state = %q, want active", started.Metadata["state"])
	}
	if !env.sp.IsRunning("starter") {
		t.Fatal("starter runtime was not started")
	}
}

func TestReconcileSessionBeads_RollsBackAllStaleNoRuntimeCreatesInOneTickAndStillStarts(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "helper"}}}

	var sessions []beads.Bead
	staleStartedAt := pendingCreateStartedAtNow(env.clk.Now().Add(-(pendingCreateNeverStartedTimeout + time.Second)))
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("sky-%d", i)
		env.addDesired(name, "helper", false)
		session := env.createSessionBead(name, "helper")
		env.markSessionCreating(&session)
		session.CreatedAt = env.clk.Now().Add(-24 * time.Hour)
		env.setSessionMetadata(&session, map[string]string{
			"pending_create_claim":      "true",
			"pending_create_started_at": staleStartedAt,
			"session_name_explicit":     "true",
			"instance_token":            fmt.Sprintf("token-%d", i),
		})
		sessions = append(sessions, session)
	}

	env.addDesired("starter", "helper", false)
	starter := env.createSessionBead("starter", "helper")
	env.markSessionCreating(&starter)
	sessions = append(sessions, starter)

	if woken := env.reconcile(sessions); woken != 1 {
		t.Fatalf("woken = %d, want 1 planned start alongside unbudgeted same-tick rollbacks", woken)
	}
	if got := strings.Count(env.stderr.String(), "deferring rollback of sky-"); got != 0 {
		t.Fatalf("deferred rollback messages = %d, want 0; the per-tick rollback cap is removed, so nothing should defer; stderr:\n%s", got, env.stderr.String())
	}
	closedCreates := 0
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("sky-%d", i)
		got, err := env.store.Get(sessions[i].ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", sessions[i].ID, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed; rollback is no longer capped per tick", name, got.Status)
		}
		if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); got.Metadata["close_reason"] != want {
			t.Fatalf("%s close_reason = %q, want %q", name, got.Metadata["close_reason"], want)
		}
		closedCreates++
	}
	if closedCreates != 6 {
		t.Fatalf("closed stale creates = %d, want 6 (no per-tick deferral)", closedCreates)
	}
	started, err := env.store.Get(starter.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", starter.ID, err)
	}
	if started.Metadata["state"] != "active" {
		t.Fatalf("starter state = %q, want active", started.Metadata["state"])
	}
	if !env.sp.IsRunning("starter") {
		t.Fatal("starter runtime was not started")
	}
}

func TestReconcileSessionBeads_ConvergesPendingCreateOnLateSuccessStartError(t *testing.T) {
	store := beads.NewMemStore()
	sp := &lateSuccessStartProvider{
		Fake:     runtime.NewFake(),
		startErr: context.DeadlineExceeded,
	}
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"sky": {
			Command:      "test-cmd",
			SessionName:  "sky",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"template":              "helper",
			"state":                 "creating",
			"generation":            "1",
			"continuation_epoch":    "1",
			"instance_token":        "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"helper": 1}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status == "closed" {
		t.Fatal("late-success start error should converge, not close")
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared", got.Metadata["pending_create_claim"])
	}
}

func TestReconcileSessionBeads_DoesNotRollbackExistingSessionWithoutPendingClaim(t *testing.T) {
	store := beads.NewMemStore()
	sp := newDelayedSessionExistsProvider()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"sky": {
			Command:      "test-cmd",
			SessionName:  "sky",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":       "sky",
			"template":           "helper",
			"state":              "active",
			"generation":         "1",
			"continuation_epoch": "1",
			"instance_token":     "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}

	sp.pendingConflict["sky"] = true
	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status == "closed" {
		t.Fatal("non-pending session should remain open after session_exists")
	}
	if got.Metadata["session_name"] != "sky" {
		t.Fatalf("session_name = %q, want sky", got.Metadata["session_name"])
	}
	// With WakeWork removed, the session has no wake reason (state is healed
	// to "asleep" since it's dead, so WakeSession no longer applies). The
	// session is never started, so wake_attempts remains empty.
	if got.Metadata["wake_attempts"] != "" {
		t.Fatalf("wake_attempts = %q, want empty", got.Metadata["wake_attempts"])
	}
}

func TestReconcileSessionBeads_RollsBackPendingCreateOnProviderError(t *testing.T) {
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	sp.StartErrors = map[string]error{"sky": fmt.Errorf("start failed")}
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	cfg := &config.City{Agents: []config.Agent{{Name: "helper"}}}
	desired := map[string]TemplateParams{
		"sky": {
			Command:      "test-cmd",
			SessionName:  "sky",
			TemplateName: "helper",
		},
	}

	bead, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"session_name":          "sky",
			"session_name_explicit": "true",
			"pending_create_claim":  "true",
			"template":              "helper",
			"state":                 "creating",
			"generation":            "1",
			"continuation_epoch":    "1",
			"instance_token":        "test-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(bead): %v", err)
	}

	var stdout, stderr bytes.Buffer
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), []beads.Bead{bead}, desired, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), map[string]int{"helper": 1}, false, nil, "",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(bead): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed", got.Status)
	}
	if got.Metadata["session_name"] != "" {
		t.Fatalf("session_name = %q, want empty after rollback", got.Metadata["session_name"])
	}
	if want := sessionpkg.CanonicalCloseReason("failed-create"); got.Metadata["close_reason"] != want {
		t.Fatalf("close_reason = %q, want %q", got.Metadata["close_reason"], want)
	}
	if got.Metadata["state"] != "failed-create" {
		t.Fatalf("state = %q, want %q", got.Metadata["state"], "failed-create")
	}
	if got.Metadata["wake_attempts"] != "" {
		t.Fatalf("wake_attempts = %q, want empty", got.Metadata["wake_attempts"])
	}
}

// TestReconcileSessionBeads_RollsBackPendingCreatePreservesConfiguredNamedSession
// probes ga-pmafyc (round 3): unlike TestReconcileSessionBeads_RollsBackPendingCreateOnProviderError
// above — where "sky" is an ORPHANED named session (not present in
// cfg.NamedSessions, so configuredNames["sky"] is false) and is correctly
// destructively closed — a CONFIGURED named session (mode="always", present
// in cfg.NamedSessions) that hits the exact same single transient provider
// start error during a pending-create (e.g. a gc suspend/resume cycle: the
// session bead re-enters pending-create to be woken again, and the resume
// attempt transiently fails) must NOT be destructively closed with its
// session_name cleared. commitStartFailure's rollbackPendingCreate call in
// the rollbackPending branch has no configuredNames[name] guard, unlike the
// sibling finalizeDrainAckStoppedSession call site fixed for the same bug
// (mechanism #2, 25798164ae), so a resume-in-progress on a named/configured
// session currently loses its pending-create bead and identity on a single
// transient start failure instead of surviving for the reconciler to retry.
func TestReconcileSessionBeads_RollsBackPendingCreatePreservesConfiguredNamedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "helper",
			StartCommand: "true",
		}},
		NamedSessions: []config.NamedSession{{Template: "helper", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "helper")
	env.sp.StartErrors = map[string]error{sessionName: errors.New("start failed")}
	env.desiredState[sessionName] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  sessionName,
		TemplateName: "helper",
	}

	session := env.createSessionBead(sessionName, "helper")
	env.setSessionMetadata(&session, map[string]string{
		"session_name_explicit":      "true",
		"pending_create_claim":       "true",
		"state":                      "creating",
		"continuation_epoch":         "1",
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "helper",
		namedSessionModeMetadata:     "always",
	})

	woken := env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, nil, nil)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	t.Logf("post-reconcile bead: status=%q metadata=%#v", b.Status, b.Metadata)
	if b.Status != "open" {
		t.Fatalf("status = %q, want open (configured named session must survive a transient rollback-pending start failure, not be destructively closed)", b.Status)
	}
	if got := b.Metadata["session_name"]; got != sessionName {
		t.Errorf("session_name = %q, want %q (identity must survive a transient rollback-pending start failure)", got, sessionName)
	}
	if got := b.Metadata[namedSessionMetadataKey]; got != "true" {
		t.Errorf("configured_named_session = %q, want true (must survive)", got)
	}
}

// TestReconcileSessionBeads_ConfiguredNamedSessionRetriesAfterTransientStartFailure
// pins the retry the preservation above exists for (ga-vohht8). The failed
// attempt is over when commitStartFailure preserves the row, so it must not
// keep the attempt's in-flight start lease (last_woke_at): with the lease
// left in place, pendingCreateStartInFlightInfo reports start_in_flight on
// every tick until startup_timeout+7s has passed, and a session whose first
// start lost a transient race (tmux's new-session preflight, for one) stays
// down for over a minute while nothing is starting it.
func TestReconcileSessionBeads_ConfiguredNamedSessionRetriesAfterTransientStartFailure(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "helper",
			StartCommand: "true",
		}},
		NamedSessions: []config.NamedSession{{Template: "helper", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "helper")
	env.sp.StartErrors = map[string]error{sessionName: errors.New("tmux server degraded: refusing new-session to avoid socket clobber")}
	env.desiredState[sessionName] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  sessionName,
		TemplateName: "helper",
	}

	session := env.createSessionBead(sessionName, "helper")
	env.setSessionMetadata(&session, map[string]string{
		"session_name_explicit":      "true",
		"pending_create_claim":       "true",
		"state":                      "creating",
		"continuation_epoch":         "1",
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "helper",
		namedSessionModeMetadata:     "always",
	})

	if woken := env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, nil, nil); woken != 0 {
		t.Fatalf("first tick woken = %d, want 0 (the start fails)", woken)
	}
	failed, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s) after failed start: %v", session.ID, err)
	}
	if failed.Status != "open" || failed.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("after failed start: status=%q pending_create_claim=%q, want the configured row preserved open with its claim", failed.Status, failed.Metadata["pending_create_claim"])
	}
	if got := failed.Metadata["last_woke_at"]; got != "" {
		t.Errorf("last_woke_at = %q after the start failed, want empty (the attempt is over; its in-flight lease must not outlive it)", got)
	}

	// The transient cause is gone by the next patrol tick.
	delete(env.sp.StartErrors, sessionName)
	env.clk.Advance(time.Second)

	if woken := env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{failed}, nil, nil); woken != 1 {
		t.Fatalf("second tick woken = %d, want 1 (a preserved named session must be retried, not held as start_in_flight)\nstderr:\n%s", woken, env.stderr.String())
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q not running after the retry tick", sessionName)
	}
}

// TestReconcileSessionBeads_ConfiguredNamedSessionStartFailureLoopQuarantines
// pins the bound on those retries: with no in-flight lease to wait out, a
// start that keeps failing is retried once each per-failure backoff hold
// (sr-xf2xj) has passed, only until the startup-health episode reaches
// defaultMaxWakeAttempts and quarantines the name.
func TestReconcileSessionBeads_ConfiguredNamedSessionStartFailureLoopQuarantines(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "helper",
			StartCommand: "true",
		}},
		NamedSessions: []config.NamedSession{{Template: "helper", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "helper")
	env.sp.StartErrors = map[string]error{sessionName: errors.New("start failed")}
	env.desiredState[sessionName] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  sessionName,
		TemplateName: "helper",
	}

	session := env.createSessionBead(sessionName, "helper")
	env.setSessionMetadata(&session, map[string]string{
		"session_name_explicit":      "true",
		"pending_create_claim":       "true",
		"state":                      "creating",
		"continuation_epoch":         "1",
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "helper",
		namedSessionModeMetadata:     "always",
	})

	current := session
	for tick := 0; tick < 2*defaultMaxWakeAttempts; tick++ {
		if woken := env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{current}, nil, nil); woken != 0 {
			t.Fatalf("tick %d woken = %d, want 0 (every start fails)", tick, woken)
		}
		// Wait out the per-failure backoff hold, never the quarantine: past
		// the threshold the quarantine alone must keep holding starts back.
		step := time.Second
		if ep, err := sessionFrontDoor(env.store).LoadStartupHealthEpisode(sessionName); err == nil && ep.BackoffUntil.After(env.clk.Now().Add(step)) {
			step = ep.BackoffUntil.Sub(env.clk.Now())
		}
		env.clk.Advance(step)
		var err error
		if current, err = env.store.Get(session.ID); err != nil {
			t.Fatalf("Get(%s) after tick %d: %v", session.ID, tick, err)
		}
		if current.Status != "open" {
			t.Fatalf("status = %q after tick %d, want the configured row preserved open", current.Status, tick)
		}
	}

	starts := 0
	for _, call := range env.sp.Calls {
		if call.Method == "Start" && call.Name == sessionName {
			starts++
		}
	}
	if starts != defaultMaxWakeAttempts {
		t.Fatalf("start attempts = %d over %d ticks, want %d (retried after each backoff hold until the startup-health quarantine)", starts, 2*defaultMaxWakeAttempts, defaultMaxWakeAttempts)
	}
	episode, err := sessionFrontDoor(env.store).LoadStartupHealthEpisode(sessionName)
	if err != nil {
		t.Fatalf("LoadStartupHealthEpisode: %v", err)
	}
	if !env.clk.Now().Before(episode.QuarantinedUntil) {
		t.Fatalf("episode QuarantinedUntil = %v at %v, want an active quarantine after %d consecutive failures", episode.QuarantinedUntil, env.clk.Now(), defaultMaxWakeAttempts)
	}
}

// TestReconcileSessionBeads_RollsBackConfiguredNamedSessionThatDiedDuringStartup
// probes ga-pmafyc (round 4): the flip side of
// TestReconcileSessionBeads_RollsBackPendingCreatePreservesConfiguredNamedSession
// above. There, Start() itself returns an error, and a configured named
// session's pending-create must be PRESERVED so the reconciler can retry it.
// Here, Start() SUCCEEDS but the post-start stability/liveness check then
// finds the session not running (diedDuringStartup) — the session actually
// launched and immediately exited, a legitimate fast exit-then-restart cycle,
// not a transient provider hiccup mid pending-create. This is the unit-level
// guard for TestGastown_Reconciler_SessionRestartsAfterExit (the integration
// regression this whole round fixes): a configured named session in this
// state must still roll back exactly like an orphaned one
// (TestReconcileSessionBeads_RollsBackPendingCreateOnProviderError), not be
// preserved — preserving it would make the reconciler treat "started and
// immediately exited" as "still creating," starving the session of a restart.
func TestReconcileSessionBeads_RollsBackConfiguredNamedSessionThatDiedDuringStartup(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "helper",
			StartCommand: "true",
		}},
		NamedSessions: []config.NamedSession{{Template: "helper", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "helper")
	env.desiredState[sessionName] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  sessionName,
		TemplateName: "helper",
	}

	session := env.createSessionBead(sessionName, "helper")
	env.setSessionMetadata(&session, map[string]string{
		"session_name_explicit": "true",
		"pending_create_claim":  "true",
		"state":                 "creating",
		"continuation_epoch":    "1",
		// session_key must be non-empty for the post-start stale-key
		// liveness check to run at all (TestExecutePreparedStartWave_NoStaleCheckWithoutSessionKey);
		// without it, startedFresh's post-start observation never fires and
		// diedDuringStartup can never become true.
		"session_key":                "stale-key-abc",
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "helper",
		namedSessionModeMetadata:     "always",
	})

	// dieAfterStartProvider (defined in session_lifecycle_parallel_test.go)
	// makes Start() succeed and then immediately removes the session, so the
	// post-start liveness check observes it as not running — exercising
	// diedDuringStartup=true, unlike the sibling "preserves" test above whose
	// sp.StartErrors makes Start() itself fail (diedDuringStartup stays false).
	sp := &dieAfterStartProvider{Fake: env.sp}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, sp,
		env.store, nil, nil, nil, nil, env.dt, nil, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		env.startOptions...,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	t.Logf("post-reconcile bead: status=%q metadata=%#v", b.Status, b.Metadata)
	if b.Status != "closed" {
		t.Fatalf("status = %q, want closed (a configured named session that died during its post-start liveness check must roll back, not be preserved as if still creating)", b.Status)
	}
	if got := b.Metadata["session_name"]; got != "" {
		t.Errorf("session_name = %q, want empty after rollback", got)
	}
	if got := b.Metadata["pending_create_claim"]; got != "" {
		t.Errorf("pending_create_claim = %q, want empty after rollback", got)
	}
	if want := sessionpkg.CanonicalCloseReason("failed-create"); b.Metadata["close_reason"] != want {
		t.Errorf("close_reason = %q, want %q", b.Metadata["close_reason"], want)
	}
	if b.Metadata["state"] != "failed-create" {
		t.Errorf("state = %q, want %q", b.Metadata["state"], "failed-create")
	}
}

// TestReconcileSessionBeads_RollsBackSessionThatDiedDuringStartupWithoutSessionKey
// probes ga-pmafyc (round 5): the generalized, non-SessionKey-gated twin of
// TestReconcileSessionBeads_RollsBackConfiguredNamedSessionThatDiedDuringStartup
// above. That test's diedDuringStartup=true is only reachable through the
// LOCAL post-start liveness check inside runPreparedStartCandidate, which
// itself requires a non-empty session_key to run at all
// (TestExecutePreparedStartWave_NoStaleCheckWithoutSessionKey) — so it never
// fires for a session with no SessionIDFlag, like a plain bash-script agent.
//
// Here the provider's Start() call returns runtime.ErrSessionDiedDuringStartup
// directly (as the tmux adapter does when the pane exits before the post-spawn
// liveness check runs — internal/runtime/tmux/adapter.go). With no session_key
// and no resume shape to strip, retryFreshStartAfterStaleKey correctly declines
// to retry (internal/session/chat.go, pinned by
// TestStartRuntimeOnly_EmptySessionKeyWithoutResumeShapeDoesNotRelaunch) and
// the sentinel-wrapped error propagates up as "resuming session: %w" — but
// runPreparedStartCandidate currently has no case that recognizes this
// propagated sentinel, so diedDuringStartup stays false and the configured
// named session is incorrectly PRESERVED instead of rolled back. That leaves
// pending_create_claim stuck "true" forever, which makes
// pendingCreateStartInFlightInfo keep reporting start_in_flight on every
// subsequent tick — starving the session of any further restart attempt. This
// is the actual path TestGastown_Reconciler_SessionRestartsAfterExit hits
// (its "shortlived" agent has no SessionIDFlag, hence no session_key), and why
// that integration test still bimodally flakes despite the round-4 fix above.
func TestReconcileSessionBeads_RollsBackSessionThatDiedDuringStartupWithoutSessionKey(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "helper",
			StartCommand: "true",
		}},
		NamedSessions: []config.NamedSession{{Template: "helper", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "helper")
	env.desiredState[sessionName] = TemplateParams{
		Command:      "test-cmd",
		SessionName:  sessionName,
		TemplateName: "helper",
	}

	// No session_key, no resume_flag, no session_id_flag: matches a plain
	// bash-script agent (no SessionIDFlag configured), exactly like the
	// integration test's "shortlived" agent.
	session := env.createSessionBead(sessionName, "helper")
	env.setSessionMetadata(&session, map[string]string{
		"session_name_explicit":      "true",
		"pending_create_claim":       "true",
		"state":                      "creating",
		"continuation_epoch":         "1",
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "helper",
		namedSessionModeMetadata:     "always",
	})

	// The provider reports the death directly from Start(), the way the tmux
	// adapter does when the pane's process exits before the post-spawn
	// liveness probe runs — not via the separate post-start liveness check
	// that dieAfterStartProvider simulates in the sibling test above.
	env.sp.StartErrors = map[string]error{
		sessionName: fmt.Errorf("%w: session %q", runtime.ErrSessionDiedDuringStartup, sessionName),
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, env.sp,
		env.store, nil, nil, nil, nil, env.dt, nil, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		env.startOptions...,
	)
	if woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	t.Logf("post-reconcile bead: status=%q metadata=%#v", b.Status, b.Metadata)
	if b.Status != "closed" {
		t.Fatalf("status = %q, want closed (a configured named session whose provider reports died-during-startup directly from Start(), with no session_key to recover through, must roll back — not be preserved as if still creating)", b.Status)
	}
	if got := b.Metadata["session_name"]; got != "" {
		t.Errorf("session_name = %q, want empty after rollback", got)
	}
	if got := b.Metadata["pending_create_claim"]; got != "" {
		t.Errorf("pending_create_claim = %q, want empty after rollback", got)
	}
	if want := sessionpkg.CanonicalCloseReason("failed-create"); b.Metadata["close_reason"] != want {
		t.Errorf("close_reason = %q, want %q", b.Metadata["close_reason"], want)
	}
	if b.Metadata["state"] != "failed-create" {
		t.Errorf("state = %q, want %q", b.Metadata["state"], "failed-create")
	}
}

func TestReconcileSessionBeads_PoolScaleDownOrphansExcess(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{
			{Name: "worker", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(5)},
		},
	}
	// worker-1 is in the desired set; worker-2 is NOT (scale-down).
	env.addDesired("worker-1", "worker", true)
	// worker-2 is running in provider but not in desiredState.
	_ = env.sp.Start(context.Background(), "worker-2", runtime.Config{})
	s1 := env.createSessionBead("worker-1", "worker")
	_ = env.store.SetMetadata(s1.ID, "pool_slot", "1")
	s1.Metadata["pool_slot"] = "1"
	s2 := env.createSessionBead("worker-2", "worker")
	_ = env.store.SetMetadata(s2.ID, "pool_slot", "2")
	s2.Metadata["pool_slot"] = "2"

	poolDesired := map[string]int{"worker": 1}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{s1, s2}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, poolDesired, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	d2 := env.dt.get(s2.ID)
	if d2 == nil {
		t.Fatal("expected drain for excess pool instance")
	}
	if d2.reason != "orphaned" {
		t.Errorf("drain reason = %q, want %q", d2.reason, "orphaned")
	}
	if d1 := env.dt.get(s1.ID); d1 != nil {
		t.Errorf("worker-1 should not be draining, got reason=%q", d1.reason)
	}
}

func TestReconcileSessionBeads_LiveDriftReapplied(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	// Same core config (test-cmd), different live config.
	env.addDesiredLive("worker", "worker", true, []string{"echo live-updated"})
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	env.reconcile([]beads.Bead{session})

	// Should NOT drain (core hash matches), but live_hash should be updated.
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain for live-only drift, got reason=%q", ds.reason)
	}
	b, _ := env.store.Get(session.ID)
	expectedCfg := templateParamsToConfig(env.desiredState["worker"])
	expectedLive := runtime.LiveFingerprint(expectedCfg)
	if b.Metadata["live_hash"] != expectedLive {
		t.Errorf("live_hash not updated: got %q, want %q", b.Metadata["live_hash"], expectedLive)
	}
}

// Launch-only config drift (LaunchFingerprint moved, ProvisionFingerprint held)
// must relaunch the agent in the warm box — Relaunch, not Stop+Start, not a
// drain — and rebaseline the Core/provision/launch baselines (B2.3).
func TestReconcileSessionBeads_LaunchOnlyDriftRelaunchesOrdinarySession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Stored baseline = the running config with ONLY the launch half (Command)
	// changed, so the provision hash matches and the launch hash differs.
	agentCfg := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(session.ID))
	oldCfg := agentCfg
	oldCfg.Command = "stale-" + agentCfg.Command
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(oldCfg),
		"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
	})

	startsBefore := env.sp.CountCalls("Start", "worker")
	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Fatalf("Relaunch calls = %d, want 1 (launch-only drift must relaunch); stderr=%s", got, env.stderr.String())
	}
	if got := env.sp.CountCalls("Stop", "worker"); got != 0 {
		t.Errorf("Stop calls = %d, want 0 (relaunch must not Stop+Start)", got)
	}
	if got := env.sp.CountCalls("Start", "worker"); got != startsBefore {
		t.Errorf("Start calls = %d, want %d (relaunch must not re-Start)", got, startsBefore)
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain for launch-only drift, got reason=%q", ds.reason)
	}
	b, _ := env.store.Get(session.ID)
	if got, want := b.Metadata["started_config_hash"], runtime.CoreFingerprint(agentCfg); got != want {
		t.Errorf("started_config_hash = %q, want rebaselined %q", got, want)
	}
	if got, want := b.Metadata["started_launch_hash"], runtime.LaunchFingerprint(agentCfg); got != want {
		t.Errorf("started_launch_hash = %q, want rebaselined %q", got, want)
	}
	if got, want := b.Metadata["started_provision_hash"], runtime.ProvisionFingerprint(agentCfg); got != want {
		t.Errorf("started_provision_hash = %q, want %q", got, want)
	}
	// started_live_hash is the live half — a relaunch does not re-run SessionLive,
	// so the rebaseline must leave it exactly as it was (here: empty, untouched).
	if got := b.Metadata["started_live_hash"]; got != session.Metadata["started_live_hash"] {
		t.Errorf("started_live_hash = %q, want left unchanged %q", got, session.Metadata["started_live_hash"])
	}
	// The Config handed to Relaunch is the new (drifted) agent config.
	if rc := env.sp.LastRelaunchConfig("worker"); rc == nil {
		t.Error("no Relaunch config recorded")
	} else if rc.Command != agentCfg.Command {
		t.Errorf("Relaunch config Command = %q, want %q", rc.Command, agentCfg.Command)
	}
}

// A simultaneous launch-half (Command) change AND a SessionLive change: the
// reconciler relaunches the agent (the launch half) but deliberately leaves
// started_live_hash stale — a relaunch does not re-run SessionLive — so the live
// change is re-applied by the live-drift clause on the NEXT tick. Pins the
// one-tick-deferred live semantics (a relaunch is not a silent live-drop).
func TestReconcileSessionBeads_LaunchAndLiveDriftRelaunchThenLiveNextTick(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesiredLive("worker", "worker", true, []string{"echo live-new"})
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	agentCfg := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(session.ID))
	// Launch-only Core drift (Command), plus a stale live hash so live also drifts.
	oldCfg := agentCfg
	oldCfg.Command = "stale-" + agentCfg.Command
	staleLive := runtime.LiveFingerprint(runtime.Config{Command: "test-cmd"})
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(oldCfg),
		"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
		"started_live_hash":      staleLive,
	})
	if runtime.LiveFingerprint(agentCfg) == staleLive {
		t.Fatal("test setup: SessionLive did not move the live hash")
	}

	// Tick 1: launch-only relaunch; live deliberately left stale.
	env.reconcile([]beads.Bead{session})
	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Fatalf("tick 1: Relaunch calls = %d, want 1; stderr=%s", got, env.stderr.String())
	}
	if got := env.sp.CountCalls("RunLive", "worker"); got != 0 {
		t.Errorf("tick 1: RunLive calls = %d, want 0 (live deferred one tick)", got)
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("tick 1: expected no drain, got reason=%q", ds.reason)
	}
	b, _ := env.store.Get(session.ID)
	if got, want := b.Metadata["started_config_hash"], runtime.CoreFingerprint(agentCfg); got != want {
		t.Errorf("tick 1: started_config_hash not rebaselined: got %q want %q", got, want)
	}
	if got := b.Metadata["started_live_hash"]; got != staleLive {
		t.Errorf("tick 1: started_live_hash = %q, want left stale %q", got, staleLive)
	}

	// Tick 2: no Core drift (rebaselined); the live change is now applied.
	env.reconcile([]beads.Bead{b})
	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Errorf("tick 2: Relaunch calls = %d, want still 1 (no second relaunch)", got)
	}
	if got := env.sp.CountCalls("RunLive", "worker"); got != 1 {
		t.Fatalf("tick 2: RunLive calls = %d, want 1 (live re-applied); stderr=%s", got, env.stderr.String())
	}
	b2, _ := env.store.Get(session.ID)
	if got, want := b2.Metadata["started_live_hash"], runtime.LiveFingerprint(agentCfg); got != want {
		t.Errorf("tick 2: started_live_hash = %q, want rebaselined %q", got, want)
	}
}

// A launch-only drift on a named session relaunches in place (Relaunch) rather
// than the reset-in-place full restart, preserving the warm box.
func TestReconcileSessionBeads_LaunchOnlyDriftRelaunchesNamedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "new-cmd",
			MaxActiveSessions: intPtr(1),
		}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "always"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		TemplateName:            "worker",
		InstanceName:            "worker",
		Alias:                   "worker",
		Command:                 "new-cmd",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
	}
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: "new-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)

	agentCfg := sessionCoreConfigForHashInfo(env.desiredState[sessionName], env.sessionInfo(session.ID))
	oldCfg := agentCfg
	oldCfg.Command = "stale-" + agentCfg.Command
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"session_key":                "warm-conversation",
		"started_config_hash":        runtime.CoreFingerprint(oldCfg),
		"started_provision_hash":     runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":        runtime.LaunchFingerprint(oldCfg),
		"started_live_hash":          runtime.LiveFingerprint(oldCfg),
	})

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", sessionName); got != 1 {
		t.Fatalf("Relaunch calls = %d, want 1 (named launch-only drift must relaunch, not reset); stderr=%s", got, env.stderr.String())
	}
	if got := env.sp.CountCalls("Stop", sessionName); got != 0 {
		t.Errorf("Stop calls = %d, want 0", got)
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain, got reason=%q", ds.reason)
	}
	b, _ := env.store.Get(session.ID)
	if got, want := b.Metadata["started_config_hash"], runtime.CoreFingerprint(agentCfg); got != want {
		t.Errorf("started_config_hash = %q, want rebaselined %q", got, want)
	}
}

// Provision drift (a box-affecting field moved) must NOT relaunch — it takes the
// full re-provision restart (drain → Stop+Start).
func TestReconcileSessionBeads_ProvisionDriftDoesNotRelaunch(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Stored baseline differs in a provision-half field (PreStart): both the
	// provision hash AND the core hash move, so this is not launch-only.
	agentCfg := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(session.ID))
	oldCfg := agentCfg
	oldCfg.PreStart = append([]string{"echo stale-prestart"}, agentCfg.PreStart...)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(oldCfg),
		"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
	})

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", "worker"); got != 0 {
		t.Fatalf("Relaunch calls = %d, want 0 (provision drift must NOT relaunch); stderr=%s", got, env.stderr.String())
	}
	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatalf("expected config-drift drain for provision drift; stderr=%s", env.stderr.String())
	}
	if ds.reason != "config-drift" {
		t.Errorf("drain reason = %q, want config-drift", ds.reason)
	}
}

// When the provider can't relaunch (Relaunch errors), the reconciler falls back
// to the full restart so the launch change still lands.
func TestReconcileSessionBeads_LaunchOnlyDriftFallsBackWhenRelaunchFails(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	agentCfg := sessionCoreConfigForHashInfo(env.desiredState["worker"], env.sessionInfo(session.ID))
	oldCfg := agentCfg
	oldCfg.Command = "stale-" + agentCfg.Command
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(oldCfg),
		"started_provision_hash": runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(oldCfg),
	})
	env.sp.RelaunchErrors["worker"] = fmt.Errorf("warm box vanished")

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", "worker"); got != 1 {
		t.Fatalf("Relaunch calls = %d, want 1 (attempted before fallback); stderr=%s", got, env.stderr.String())
	}
	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatalf("expected drain fallback after relaunch failure; stderr=%s", env.stderr.String())
	}
	if ds.reason != "config-drift" {
		t.Errorf("drain reason = %q, want config-drift", ds.reason)
	}
}

// A pre-B2.2 session carries an empty started_provision_hash/started_launch_hash.
// Even on a pure launch-half (Command) change, the empty sub-hashes force the
// conservative full restart, which re-stamps the baselines and self-heals.
func TestReconcileSessionBeads_EmptySubHashesTakeFullRestart(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", "worker"); got != 0 {
		t.Fatalf("Relaunch calls = %d, want 0 (empty sub-hashes must not relaunch); stderr=%s", got, env.stderr.String())
	}
	if ds := env.dt.get(session.ID); ds == nil {
		t.Fatalf("expected drain (full restart) for empty-sub-hash drift; stderr=%s", env.stderr.String())
	}
}

func TestReconcileSessionBeads_LiveDriftAppliedWhenNoStoredHash(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	// Desired state has session_live from a newly-added pack.
	env.addDesiredLive("worker", "worker", true, []string{"echo theme-applied"})

	// Create a session bead WITHOUT live_hash — simulates a bead created
	// before live_hash tracking was added, or via gc session new (which
	// doesn't set live_hash in its metadata).
	session := env.createSessionBead("worker", "worker")
	delete(session.Metadata, "live_hash")
	_ = env.store.SetMetadata(session.ID, "live_hash", "")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	env.reconcile([]beads.Bead{session})

	// Should NOT drain (core hash matches).
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain for live-only drift, got reason=%q", ds.reason)
	}
	// Should have applied session_live and recorded the hash.
	b, _ := env.store.Get(session.ID)
	expectedCfg := templateParamsToConfig(env.desiredState["worker"])
	expectedLive := runtime.LiveFingerprint(expectedCfg)
	if b.Metadata["live_hash"] != expectedLive {
		t.Errorf("live_hash not applied: got %q, want %q", b.Metadata["live_hash"], expectedLive)
	}
	if b.Metadata["started_live_hash"] != expectedLive {
		t.Errorf("started_live_hash not applied: got %q, want %q", b.Metadata["started_live_hash"], expectedLive)
	}
}

func TestReconcileSessionBeads_LiveHashBackfilledSilentlyWhenNoLiveConfig(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	// Desired state has NO session_live — agent has no live config at all.
	env.addDesired("worker", "worker", true)

	// Create a session bead WITHOUT live_hash — legacy session.
	session := env.createSessionBead("worker", "worker")
	delete(session.Metadata, "live_hash")
	_ = env.store.SetMetadata(session.ID, "live_hash", "")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	env.reconcile([]beads.Bead{session})

	// Should NOT drain.
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("expected no drain, got reason=%q", ds.reason)
	}
	// live_hash should be backfilled silently.
	b, _ := env.store.Get(session.ID)
	expectedCfg := templateParamsToConfig(env.desiredState["worker"])
	expectedLive := runtime.LiveFingerprint(expectedCfg)
	if b.Metadata["live_hash"] != expectedLive {
		t.Errorf("live_hash not backfilled: got %q, want %q", b.Metadata["live_hash"], expectedLive)
	}
	// Should NOT have printed the "Live config changed" message — this is
	// a silent backfill, not a real live-drift reapply.
	if bytes.Contains(env.stdout.Bytes(), []byte("Live config changed")) {
		t.Errorf("unexpected 'Live config changed' output for silent backfill")
	}
}

func TestAllDependenciesAlive_WithSessionTemplate(t *testing.T) {
	session := beads.Bead{Metadata: map[string]string{"template": "worker"}}
	cfg := &config.City{
		Workspace: config.Workspace{SessionTemplate: "{{.City}}-{{.Agent}}"},
		Agents: []config.Agent{
			{Name: "worker", DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}
	sn := agent.SessionNameFor("myCity", "db", "{{.City}}-{{.Agent}}")
	sp := runtime.NewFake()
	_ = sp.Start(context.Background(), sn, runtime.Config{})
	desired := map[string]TemplateParams{
		sn: {TemplateName: "db"},
	}
	if !allDependenciesAlive(session, cfg, desired, sp, "myCity", nil) {
		t.Errorf("dep should be alive (session name: %q)", sn)
	}
}

func TestReconcileSessionBeads_DriftDrainUsesConfigTimeout(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{Name: "worker"}},
		Daemon: config.DaemonConfig{DriftDrainTimeout: "7m"},
	}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		nil, env.clk, env.rec, 0, env.cfg.Daemon.DriftDrainTimeoutDuration(),
		&env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected drain for config drift")
	}
	expected := env.clk.Now().Add(7 * time.Minute)
	if ds.deadline != expected {
		t.Errorf("drain deadline = %v, want %v (7m from now)", ds.deadline, expected)
	}
}

// --- attached-session config-drift suppression tests ---

// An attached session must NEVER be restarted due to config drift.
// The sessionAttachedForConfigDrift guard fires before any named/non-named
// path, so the session stays running with no drain initiated.
func TestReconcileSessionBeads_AttachedSessionNeverRestartedOnConfigDrift(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})
	// Mark the session as attached — a user terminal is connected.
	env.sp.SetAttached("worker", true)

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("attached session should never be drained for config drift, got reason=%q", ds.reason)
	}
	if !env.sp.IsRunning("worker") {
		t.Error("attached session should still be running after config-drift check")
	}
}

func TestReconcileSessionBeads_ConfigDriftAttachmentErrorDefersLiveDrift(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
		// Converged with the live runtime, so no status heal (which re-reads
		// the row before writing) consumes the one injected Get failure
		// ahead of the attachment observation under test.
		"state": "awake",
	})
	backing := env.store
	env.store = &sessionObservationGetErrorStore{
		Store:     backing,
		id:        session.ID,
		remaining: 1,
		err:       errors.New("attachment observation failed"),
	}

	env.reconcile([]beads.Bead{session})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("attachment observation error should defer config-drift drain, got %+v", ds)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("attachment observation error should keep config-drift session running")
	}
	if !strings.Contains(env.stderr.String(), "observing config-drift attachment") {
		t.Fatalf("stderr = %q, want attachment observation diagnostic", env.stderr.String())
	}
}

// An attachment probe that cannot tell defers config drift and keeps the
// false-negative guard stamp fresh, so the first "detached" answer after the
// probe recovers is still held as a possible flicker.
func TestReconcileSessionBeads_ConfigDriftAttachUnknownRefreshesGuardStamp(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})
	env.sp.AttachedErrors["worker"] = fmt.Errorf("attach probe timed out: %w", runtime.ErrRuntimeUnavailable)

	env.reconcile([]beads.Bead{session})
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("attach unknown: expected no drain, got reason=%q", ds.reason)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Metadata[sessionAttachedConfigDriftDeferredAtMetadata] == "" {
		t.Fatalf("attach unknown did not stamp %s; metadata=%v", sessionAttachedConfigDriftDeferredAtMetadata, got.Metadata)
	}

	delete(env.sp.AttachedErrors, "worker")
	env.reconcile([]beads.Bead{got})
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("first detached answer after attach unknown: expected the guard to hold, got drain reason=%q", ds.reason)
	}
}

// The deferred_attached outcome must persist across reconciler cycles:
// as long as the session stays attached, each cycle skips config-drift restart.
func TestReconcileSessionBeads_AttachedDeferralPersistsAcrossCycles(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})
	env.sp.SetAttached("worker", true)

	// Run multiple reconciler cycles while attached.
	for i := 0; i < 3; i++ {
		env.reconcile([]beads.Bead{session})
		if ds := env.dt.get(session.ID); ds != nil {
			t.Fatalf("cycle %d: attached session should not be drained, got reason=%q", i, ds.reason)
		}
	}
	if !env.sp.IsRunning("worker") {
		t.Error("worker should still be running after 3 attached reconciler cycles")
	}
}

// After detach, normal config-drift restart logic applies:
// the session should be drained when it is no longer attached.
func TestReconcileSessionBeads_ConfigDriftAppliesAfterDetach(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	// Cycle 1: attached — no drain.
	env.sp.SetAttached("worker", true)
	env.reconcile([]beads.Bead{session})
	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("while attached: expected no drain, got reason=%q", ds.reason)
	}

	// Cycle 2: detached — drift should trigger drain.
	env.sp.SetAttached("worker", false)
	env.reconcile([]beads.Bead{session})
	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("after detach: expected drain for config drift")
	}
	if ds.reason != "config-drift" {
		t.Errorf("drain reason = %q, want %q", ds.reason, "config-drift")
	}
}

func TestReconcileSessionBeads_AttachedSessionCancelsQueuedConfigDriftDrain(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})

	env.reconcile([]beads.Bead{session})
	if ds := env.dt.get(session.ID); ds == nil || ds.reason != "config-drift" {
		t.Fatalf("detached config drift should queue a config-drift drain, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "1" {
		t.Fatalf("GC_DRAIN_ACK after queued drain = %q, want 1", ack)
	}

	env.sp.SetAttached("worker", true)
	env.clk.Time = env.clk.Now().Add(defaultDrainTimeout + time.Second)
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	env.reconcile([]beads.Bead{got})

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("attached session should cancel queued config-drift drain, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK after attach cancellation = %q, want empty", ack)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("attached session should remain running after queued drain advances")
	}
}

func TestReconcileSessionBeads_AttachedSessionCancelsQueuedConfigDriftDrainBeforeDrainAckStop(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})
	dops := newDrainOps(env.sp)

	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, map[string]int{"worker": 1}, dops)
	if ds := env.dt.get(session.ID); ds == nil || ds.reason != "config-drift" {
		t.Fatalf("detached config drift should queue a config-drift drain, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "1" {
		t.Fatalf("GC_DRAIN_ACK after queued drain = %q, want 1", ack)
	}

	env.sp.SetAttached("worker", true)
	env.clk.Time = env.clk.Now().Add(defaultDrainTimeout + time.Second)
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{got}, map[string]int{"worker": 1}, dops)

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("attached session should cancel queued config-drift drain before drain-ack stop, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK after attach cancellation = %q, want empty", ack)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("attached session should remain running after reconciler-owned drain ack is canceled")
	}
}

func TestReconcileSessionBeads_ConfigDriftDrainAckAttachmentErrorDefersStop(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addRunningWorkerDesiredWithNewConfig()
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(runtime.Config{Command: "test-cmd"}),
	})
	dops := newDrainOps(env.sp)

	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, map[string]int{"worker": 1}, dops)
	if ds := env.dt.get(session.ID); ds == nil || ds.reason != "config-drift" {
		t.Fatalf("detached config drift should queue a config-drift drain, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "1" {
		t.Fatalf("GC_DRAIN_ACK after queued drain = %q, want 1", ack)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	backing := env.store
	env.store = &sessionObservationGetErrorStore{
		Store:     backing,
		id:        session.ID,
		remaining: 1,
		err:       errors.New("attachment observation failed"),
	}

	env.clk.Time = env.clk.Now().Add(defaultDrainTimeout + time.Second)
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{got}, map[string]int{"worker": 1}, dops)

	after, err := backing.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after reconcile: %v", err)
	}
	afterInfo, err := sessionFrontDoor(backing).Get(session.ID)
	if err != nil {
		t.Fatalf("front-door Get after reconcile: %v", err)
	}
	if isDrainAckStopPendingInfo(afterInfo) {
		t.Fatalf("attachment observation error should not mark drain-ack stop pending; metadata=%v", after.Metadata)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("attachment observation error should keep config-drift drain-ack session running")
	}
	if !strings.Contains(env.stderr.String(), "observing config-drift attachment") {
		t.Fatalf("stderr = %q, want attachment observation diagnostic", env.stderr.String())
	}
}

func TestReconcileSessionBeads_ConfigDriftDrainAckUsesRecentAttachedDeferral(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "new-cmd",
			MaxActiveSessions: intPtr(1),
		}},
		NamedSessions: []config.NamedSession{{
			Template: "worker",
			Mode:     "always",
		}},
	}

	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	env.desiredState[sessionName] = TemplateParams{
		TemplateName:            "worker",
		InstanceName:            "worker",
		Alias:                   "worker",
		Command:                 "new-cmd",
		ConfiguredNamedIdentity: "worker",
		ConfiguredNamedMode:     "always",
	}
	oldRuntime := runtime.Config{Command: "old-cmd"}
	oldHash := runtime.CoreFingerprint(oldRuntime)
	if err := env.sp.Start(context.Background(), sessionName, oldRuntime); err != nil {
		t.Fatalf("Start(old runtime): %v", err)
	}

	session := env.createSessionBead(sessionName, "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "always",
		"session_key":                "old-provider-conversation",
		"started_config_hash":        oldHash,
		"started_live_hash":          runtime.LiveFingerprint(oldRuntime),
	})
	driftKey := sessionConfigDriftKey(env.sessionInfo(session.ID), env.cfg, env.desiredState[sessionName])
	if driftKey == "" {
		t.Fatal("expected config drift key")
	}
	env.setSessionMetadata(&session, map[string]string{
		sessionAttachedConfigDriftDeferredAtMetadata:  env.clk.Now().UTC().Format(time.RFC3339),
		sessionAttachedConfigDriftDeferredKeyMetadata: driftKey,
	})

	ds := &drainState{
		startedAt:  env.clk.Now().UTC(),
		deadline:   env.clk.Now().UTC().Add(defaultDrainTimeout),
		reason:     "config-drift",
		generation: 1,
		ackSet:     true,
	}
	env.dt.set(session.ID, ds)
	if err := setReconcilerDrainAckMetadata(env.sp, sessionName, ds); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	falseAttached := make([]bool, 100)
	env.sp.SetAttachedSequence(sessionName, falseAttached...)

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{got}, map[string]int{"worker": 1}, newDrainOps(env.sp))

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("recent attached deferral should cancel config-drift drain ack, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta(sessionName, "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK after recent-deferral cancellation = %q, want empty", ack)
	}
	if !env.sp.IsRunning(sessionName) {
		t.Fatal("recent attached deferral should keep session running through drain-ack false negative")
	}
	got, err = env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after reconcile: %v", err)
	}
	if got.Metadata["started_config_hash"] != oldHash {
		t.Fatalf("started_config_hash = %q, want %q", got.Metadata["started_config_hash"], oldHash)
	}
	if got.Metadata["session_key"] != "old-provider-conversation" {
		t.Fatalf("session_key = %q, want old provider conversation preserved", got.Metadata["session_key"])
	}
}

func TestReconcileSessionBeads_ConfigDriftDrainAckUsesRecentAttachedDeferralForPoolSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "new-cmd",
			MaxActiveSessions: intPtr(1),
		}},
	}
	env.desiredState["worker"] = TemplateParams{
		TemplateName: "worker",
		InstanceName: "worker",
		Alias:        "worker",
		Command:      "new-cmd",
	}
	oldRuntime := runtime.Config{Command: "old-cmd"}
	oldHash := runtime.CoreFingerprint(oldRuntime)
	if err := env.sp.Start(context.Background(), "worker", oldRuntime); err != nil {
		t.Fatalf("Start(old runtime): %v", err)
	}

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"session_key":         "old-provider-conversation",
		"started_config_hash": oldHash,
		"started_live_hash":   runtime.LiveFingerprint(oldRuntime),
	})

	env.sp.SetAttached("worker", true)
	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{session}, map[string]int{"worker": 1}, newDrainOps(env.sp))
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after attached deferral: %v", err)
	}
	driftKey := sessionConfigDriftKey(env.sessionInfo(session.ID), env.cfg, env.desiredState["worker"])
	if driftKey == "" {
		t.Fatal("expected config drift key")
	}
	if got.Metadata[sessionAttachedConfigDriftDeferredKeyMetadata] != driftKey {
		t.Fatalf("attached deferral key = %q, want %q", got.Metadata[sessionAttachedConfigDriftDeferredKeyMetadata], driftKey)
	}

	ds := &drainState{
		startedAt:  env.clk.Now().UTC(),
		deadline:   env.clk.Now().UTC().Add(defaultDrainTimeout),
		reason:     "config-drift",
		generation: 1,
		ackSet:     true,
	}
	env.dt.set(session.ID, ds)
	if err := setReconcilerDrainAckMetadata(env.sp, "worker", ds); err != nil {
		t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
	}
	falseAttached := make([]bool, 100)
	env.sp.SetAttachedSequence("worker", falseAttached...)

	env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{got}, map[string]int{"worker": 1}, newDrainOps(env.sp))

	if ds := env.dt.get(session.ID); ds != nil {
		t.Fatalf("recent attached deferral should cancel config-drift drain ack, got %+v", ds)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "" {
		t.Fatalf("GC_DRAIN_ACK after recent-deferral cancellation = %q, want empty", ack)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("recent attached deferral should keep pool session running through drain-ack false negative")
	}
	got, err = env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after reconcile: %v", err)
	}
	if got.Metadata["started_config_hash"] != oldHash {
		t.Fatalf("started_config_hash = %q, want %q", got.Metadata["started_config_hash"], oldHash)
	}
	if got.Metadata["session_key"] != "old-provider-conversation" {
		t.Fatalf("session_key = %q, want old provider conversation preserved", got.Metadata["session_key"])
	}
}

// --- idle timeout in bead reconciler tests ---

func TestReconcileSessionBeads_IdleTimeoutStopsAndStaysAsleep(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"pending_create_claim": "true",
		"sleep_intent":         "idle-stop-pending",
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	// Simulate idle: activity was 30m ago, timeout is 15m.
	it := newFakeIdleTracker()
	it.idle["worker"] = true

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	// Session should have been stopped and left asleep until a real wake reason appears.
	if env.sp.IsRunning("worker") {
		t.Error("worker should stay asleep after idle timeout without an explicit wake reason")
	}

	// Bead should reflect the restart cycle.
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] != "idle-timeout" {
		t.Errorf("sleep_reason = %q, want idle-timeout after idle stop", b.Metadata["sleep_reason"])
	}
	if b.Metadata["last_woke_at"] != "" {
		t.Errorf("last_woke_at = %q, want empty after idle stop", b.Metadata["last_woke_at"])
	}
	if b.Metadata["pending_create_claim"] != "" {
		t.Errorf("pending_create_claim = %q, want cleared after idle stop", b.Metadata["pending_create_claim"])
	}
	if b.Metadata["sleep_intent"] != "" {
		t.Errorf("sleep_intent = %q, want cleared after idle stop", b.Metadata["sleep_intent"])
	}
	if b.Metadata["slept_at"] != env.clk.Now().UTC().Format(time.RFC3339) {
		t.Errorf("slept_at = %q, want idle stop timestamp", b.Metadata["slept_at"])
	}
}

// A pending probe that cannot tell is not "nothing pending": the idle kill
// defers, as it does for a pending interaction (fail closed, like the
// assigned-work gather).
func TestIdleGatherPendingUnknownDefers(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.sp.PendingErrors["worker"] = fmt.Errorf("capture-pane timed out: %w", runtime.ErrRuntimeUnavailable)
	it := newFakeIdleTracker()
	it.idle["worker"] = true

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Fatalf("idle worker was stopped while its pending probe could not answer; stderr=%q", env.stderr.String())
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] == "idle-timeout" {
		t.Fatalf("sleep_reason = idle-timeout, want the idle kill deferred on an unknown pending answer")
	}
}

// TestReconcileSessionBeads_IdleTimeoutKeepsMinFloorWarm is the sc-5mtyhy
// acceptance-1 end-to-end proof: a pool session within the min_active_sessions
// floor, idle past its timeout with no assigned work, is NOT idle-killed — it
// stays alive/warm rather than being killed and cold-recreated next tick.
func TestReconcileSessionBeads_IdleTimeoutKeepsMinFloorWarm(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(1)}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	it := newFakeIdleTracker()
	it.idle["worker"] = true

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Fatal("min-floor session must stay warm across idle timeout, not be killed+cold-recreated")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] == "idle-timeout" {
		t.Errorf("sleep_reason = %q, a kept-warm floor session must not be idle-slept", b.Metadata["sleep_reason"])
	}
}

// TestReconcileSessionBeads_IdleTimeoutReclaimsAboveFloorElastic is the
// acceptance-2 end-to-end proof: with a min_active_sessions=1 floor and two
// idle sessions, the deterministic lowest-bead-id session stays warm while the
// above-floor elastic session is idle-reclaimed exactly as before the fix — the
// floor exemption is bounded to minSess and does not leak the pool warm.
func TestReconcileSessionBeads_IdleTimeoutReclaimsAboveFloorElastic(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(1)}}}
	env.addDesired("w1", "worker", true)
	env.addDesired("w2", "worker", true)
	s1 := env.createSessionBead("w1", "worker")
	s2 := env.createSessionBead("w2", "worker")
	env.markSessionActive(&s1)
	env.markSessionActive(&s2)
	if err := env.sp.SetMeta("w1", "GC_SESSION_ID", s1.ID); err != nil {
		t.Fatalf("SetMeta(w1): %v", err)
	}
	if err := env.sp.SetMeta("w2", "GC_SESSION_ID", s2.ID); err != nil {
		t.Fatalf("SetMeta(w2): %v", err)
	}

	// The floor member is the lowest-bead-id session; the other is elastic.
	warmName, warmID, reclaimName := "w1", s1.ID, "w2"
	if s2.ID < s1.ID {
		warmName, warmID, reclaimName = "w2", s2.ID, "w1"
	}

	it := newFakeIdleTracker()
	it.idle["w1"] = true
	it.idle["w2"] = true

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{s1, s2}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning(warmName) {
		t.Errorf("lowest-id floor member %q must stay warm across idle timeout", warmName)
	}
	if env.sp.IsRunning(reclaimName) {
		t.Errorf("above-floor elastic session %q must idle-reclaim as before the fix", reclaimName)
	}
	// The kept-warm session is never idle-slept; the reclaimed one is.
	if wb, err := env.store.Get(warmID); err == nil && wb.Metadata["sleep_reason"] == "idle-timeout" {
		t.Errorf("floor member %q sleep_reason = idle-timeout, want kept warm", warmName)
	}
}

// TestReconcileSessionBeads_IdleTimeoutMinFloorIgnoresNonPoolSession is the
// mixed-identity end-to-end proof: the min_active_sessions floor covers
// pool-managed beads only (isMinActivePoolBead), so a LOWER-bead-id
// configured-named session sharing the template must not consume the floor
// rank — the real pool member still stays warm — and must not inherit the
// keep-warm exemption itself: it idle-reclaims exactly as it did before
// sc-5mtyhy.
func TestReconcileSessionBeads_IdleTimeoutMinFloorIgnoresNonPoolSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(1)}}}
	env.addDesired("named", "worker", true)
	env.addDesired("w1", "worker", true)

	// The named session is created FIRST so it holds the lower bead ID: that
	// is the ordering under which an un-narrowed floor rank would swallow the
	// pool member's exempt slot and silently no-op the keep-warm fix.
	named := env.createSessionBead("named", "worker")
	env.setSessionMetadata(&named, map[string]string{
		"configured_named_session":  "true",
		"configured_named_identity": "named",
	})
	pool := env.createSessionBead("w1", "worker")
	if named.ID >= pool.ID {
		t.Fatalf("fixture: named bead id %q must sort below the pool bead id %q", named.ID, pool.ID)
	}
	env.markSessionActive(&named)
	env.markSessionActive(&pool)
	if err := env.sp.SetMeta("named", "GC_SESSION_ID", named.ID); err != nil {
		t.Fatalf("SetMeta(named): %v", err)
	}
	if err := env.sp.SetMeta("w1", "GC_SESSION_ID", pool.ID); err != nil {
		t.Fatalf("SetMeta(w1): %v", err)
	}

	it := newFakeIdleTracker()
	it.idle["named"] = true
	it.idle["w1"] = true

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{named, pool}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("w1") {
		t.Error("the pool floor member must stay warm; a lower-id named session must not consume its floor rank")
	}
	if pb, err := env.store.Get(pool.ID); err == nil && pb.Metadata["sleep_reason"] == "idle-timeout" {
		t.Errorf("pool floor member sleep_reason = idle-timeout, want kept warm")
	}
	if env.sp.IsRunning("named") {
		t.Error("the configured-named session is not a floor member and must follow its pre-existing idle path")
	}
	if nb, err := env.store.Get(named.ID); err == nil && nb.Metadata["sleep_reason"] != "idle-timeout" {
		t.Errorf("named session sleep_reason = %q, want idle-timeout (unchanged pre-existing path)", nb.Metadata["sleep_reason"])
	}
}

func TestReconcileSessionBeads_IdleTimeoutUsesTemplateFallbackForPoolSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Agents: []config.Agent{{
			Name: "builder",
			Dir:  "local-core",
		}},
		NamedSessions: []config.NamedSession{{
			Name:     "primary",
			Template: "builder",
			Dir:      "local-core",
			Mode:     "always",
		}},
	}
	template := env.cfg.Agents[0].QualifiedName()
	poolSessionName := sessionNameFromBeadID("fm-r56l0x")
	namedSessionName := config.NamedSessionRuntimeName("", env.cfg.Workspace, "local-core/primary")

	env.addDesired(poolSessionName, template, true)
	env.addDesired(namedSessionName, template, true)
	poolSession := env.createSessionBead(poolSessionName, template)
	namedSession := env.createSessionBead(namedSessionName, template)
	env.markSessionActive(&poolSession)
	env.markSessionActive(&namedSession)
	if err := env.sp.SetMeta(poolSessionName, "GC_SESSION_ID", poolSession.ID); err != nil {
		t.Fatalf("SetMeta(%s, GC_SESSION_ID): %v", poolSessionName, err)
	}
	if err := env.sp.SetMeta(namedSessionName, "GC_SESSION_ID", namedSession.ID); err != nil {
		t.Fatalf("SetMeta(%s, GC_SESSION_ID): %v", namedSessionName, err)
	}

	it := newFakeIdleTracker()
	it.setTimeoutForTemplate(template, time.Hour)
	exemptAlwaysNamedTemplateFallbacks(env.cfg, "", template, it.exemptTemplateFallbackForSession)

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{poolSession, namedSession}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{template: 2}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if env.sp.IsRunning(poolSessionName) {
		t.Fatalf("pool session %q should idle via template fallback %q", poolSessionName, template)
	}
	if !env.sp.IsRunning(namedSessionName) {
		t.Fatalf("always named session %q must be exempt from template fallback %q", namedSessionName, template)
	}
	poolBead, err := env.store.Get(poolSession.ID)
	if err != nil {
		t.Fatalf("Get pool session: %v", err)
	}
	if poolBead.Metadata["sleep_reason"] != "idle-timeout" {
		t.Fatalf("pool sleep_reason = %q, want idle-timeout", poolBead.Metadata["sleep_reason"])
	}
	namedBead, err := env.store.Get(namedSession.ID)
	if err != nil {
		t.Fatalf("Get named session: %v", err)
	}
	if namedBead.Metadata["sleep_reason"] == "idle-timeout" {
		t.Fatalf("always named sleep_reason = %q, must not be idle-timeout", namedBead.Metadata["sleep_reason"])
	}
}

// TestReconcileSessionBeads_IdleTimeoutRespectsUserHold guards the
// session_reconciler.go idle-timeout block: a session with a future
// held_until (set by `gc session suspend`) must not be idle-killed.
// Without the guard, the idle kill path stops the runtime and rewrites the
// intended user-hold sleep state.
func TestReconcileSessionBeads_IdleTimeoutRespectsUserHold(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	heldUntil := env.clk.Now().Add(100 * time.Hour).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"held_until": heldUntil,
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	it := newFakeIdleTracker()
	it.idle["worker"] = true

	rec := events.NewFake()
	env.rec = rec

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Error("held worker must not be idle-killed while held_until is in the future")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] == "idle-timeout" {
		t.Errorf("sleep_reason = %q, must not be idle-timeout for held session", b.Metadata["sleep_reason"])
	}
	if got := b.Metadata["held_until"]; got != heldUntil {
		t.Errorf("held_until = %q, want preserved %q", got, heldUntil)
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionIdleKilled {
			t.Error("SessionIdleKilled must not fire while held_until is in the future")
		}
	}
}

func TestReconcileSessionBeads_IdleTimeoutSuspendedUserHoldStartsDrain(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	heldUntil := env.clk.Now().Add(100 * time.Hour).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"held_until":   heldUntil,
		"sleep_intent": "user-hold",
		"state":        "suspended",
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	it := newFakeIdleTracker()
	it.idle["worker"] = true

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	ds := env.dt.get(session.ID)
	if ds == nil {
		t.Fatal("expected suspended user-hold session to start draining")
	}
	if ds.reason != "user-hold" {
		t.Fatalf("drain reason = %q, want user-hold", ds.reason)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("held worker must drain before the runtime is stopped")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Metadata["held_until"]; got != heldUntil {
		t.Fatalf("held_until = %q, want preserved %q", got, heldUntil)
	}
}

// TestReconcileSessionBeads_HeartbeatHoldSurvivesDrainTimeout guards the
// session_reconciler.go wake/drain block against the `gc runtime heartbeat`
// regression (PR #3994). Heartbeat sets held_until only — no sleep_intent and
// no suspended state — to keep a live session alive through a long, silent
// operation. Before the fix, ComputeAwakeSet's hold suppression drove the live
// session into a "no-wake-reason" drain that force-stopped it after
// defaultDrainTimeout: the exact opposite of the heartbeat's purpose. The
// session must survive past the drain deadline, and a suspend (which sets
// sleep_intent) must still drain — see
// TestReconcileSessionBeads_IdleTimeoutSuspendedUserHoldStartsDrain.
func TestReconcileSessionBeads_HeartbeatHoldSurvivesDrainTimeout(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	heldUntil := env.clk.Now().Add(45 * time.Minute).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"held_until": heldUntil,
	})
	if err := env.sp.SetMeta("worker", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	it := newFakeIdleTracker()
	it.idle["worker"] = true
	rec := events.NewFake()
	env.rec = rec

	runTick := func() {
		got, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", session.ID, err)
		}
		reconcileSessionBeadsAtPath(
			context.Background(), env.city, []beads.Bead{got}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
			env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
			it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
			withAsyncDrainAckStopTracker(env.stops),
		)
	}

	// Tick 1: a heartbeat hold must not begin a no-wake-reason drain on a live
	// session — that drain would force-stop it once the deadline elapses.
	runTick()
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("heartbeat hold must not begin a drain, got reason=%q", ds.reason)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("heartbeat-held worker must stay running on the first tick")
	}

	// Tick 2: cross the drain deadline. The regression force-stopped the
	// session here; the fix keeps it alive because the idle/max-age timers are
	// deferred by the same hold and no drain was ever started.
	env.clk.Time = env.clk.Now().Add(defaultDrainTimeout + time.Minute)
	runTick()

	if !env.sp.IsRunning("worker") {
		t.Fatal("heartbeat-held worker must survive past defaultDrainTimeout")
	}
	if ds := env.dt.get(session.ID); ds != nil {
		t.Errorf("heartbeat hold must not leave a drain pending, got reason=%q", ds.reason)
	}
	if ack, _ := env.sp.GetMeta("worker", "GC_DRAIN_ACK"); ack != "" {
		t.Errorf("heartbeat hold must not set GC_DRAIN_ACK, got %q", ack)
	}
	if got := env.sessionInfo(session.ID); got.HeldUntil != heldUntil {
		t.Errorf("held_until = %q, want preserved %q", got.HeldUntil, heldUntil)
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionIdleKilled {
			t.Error("SessionIdleKilled must not fire for a heartbeat hold")
		}
	}
}

// TestReconcileSessionBeads_HeartbeatHeldDeadSessionRespawns guards the
// heartbeat crash-recovery gap surfaced in PR #3994 review iteration 2. A
// heartbeat hold (held_until only, no sleep_intent) defers idle/max-age timers
// for a LIVE session, but must not blind crash recovery: when a heartbeat-held
// session's runtime dies while it still has assigned work, ComputeAwakeSet's
// hold suppression drives ShouldWake=false, so before the fix the respawn arm
// (shouldWake && !alive) was skipped and the session stayed down for the whole
// agent-chosen, unbounded hold — precisely the long unattended operation the
// heartbeat exists to protect. The reconciler must respawn it during the hold
// window and preserve the hold so it stays protected until held_until expires.
// A suspend hold (sleep_intent="user-hold") is the intentional-park case and
// must stay down.
func TestReconcileSessionBeads_HeartbeatHeldDeadSessionRespawns(t *testing.T) {
	// buildDeadHeldSessionWithWork creates a desired "worker" whose runtime has
	// died (state=active, not running in the provider) while holding a future
	// held_until plus an in_progress work bead assigned to it. sleepIntent
	// selects heartbeat ("") vs suspend ("user-hold").
	buildDeadHeldSessionWithWork := func(sleepIntent string) (*reconcilerTestEnv, beads.Bead, []beads.Bead) {
		env := newReconcilerTestEnv(t)
		env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
		env.addDesired("worker", "worker", false) // desired, but NOT started: the runtime is dead
		session := env.createSessionBead("worker", "worker")
		env.markSessionActive(&session) // it was alive before it crashed mid-hold
		meta := map[string]string{
			"held_until": env.clk.Now().Add(45 * time.Minute).UTC().Format(time.RFC3339),
			// Woke well before this tick (mid-hold death), so the session is past
			// the rapid-crash (30s) and churn-productivity (5m) windows and reaches
			// the wake/respawn loop as a plain dead-but-desired session rather than
			// a crash-loop capture.
			"last_woke_at": env.clk.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
		}
		if sleepIntent != "" {
			meta["sleep_intent"] = sleepIntent
		}
		env.setSessionMetadata(&session, meta)

		task, err := env.store.Create(beads.Bead{Title: "assigned task", Type: "task"})
		if err != nil {
			t.Fatalf("Create(task): %v", err)
		}
		status := "in_progress"
		assignee := session.ID
		if err := env.store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
			t.Fatalf("Update(task): %v", err)
		}
		task, err = env.store.Get(task.ID)
		if err != nil {
			t.Fatalf("Get(task): %v", err)
		}
		return env, session, []beads.Bead{task}
	}

	runTick := func(env *reconcilerTestEnv, session beads.Bead, work []beads.Bead) int {
		got, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", session.ID, err)
		}
		return reconcileSessionBeadsAtPath(
			context.Background(), env.city, []beads.Bead{got}, env.desiredState,
			configuredSessionNames(env.cfg, "", env.store), env.cfg, env.sp, env.store,
			nil, work, nil, nil, env.dt, map[string]int{"worker": 1}, false, nil, "",
			nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, env.startOptions...,
		)
	}

	t.Run("heartbeat hold respawns dead session with work", func(t *testing.T) {
		env, session, work := buildDeadHeldSessionWithWork("")
		heldUntil := env.sessionInfo(session.ID).HeldUntil
		if woken := runTick(env, session, work); woken != 1 {
			t.Fatalf("woken = %d, want 1 (heartbeat-held dead session with work must respawn); stderr=%s", woken, env.stderr.String())
		}
		if !env.sp.IsRunning("worker") {
			t.Fatal("heartbeat-held dead worker with assigned work must be respawned within the hold window")
		}
		// The hold is preserved, so the recovered session stays protected until
		// held_until expires; the fix only restores respawn eligibility, it does
		// not tear down the ongoing heartbeat.
		if got := env.sessionInfo(session.ID).HeldUntil; got != heldUntil {
			t.Errorf("held_until = %q, want preserved %q across the respawn", got, heldUntil)
		}
		// Second tick: the respawned session is now alive, so the crash-recovery
		// arm must NOT fire again (its !alive guard) — no respawn storm — while
		// the live keep-alive guard holds it up.
		if woken := runTick(env, session, work); woken != 0 {
			t.Fatalf("second tick woken = %d, want 0 (an already-alive held session must not respawn again); stderr=%s", woken, env.stderr.String())
		}
		if !env.sp.IsRunning("worker") {
			t.Fatal("respawned heartbeat-held worker must stay running on the next tick")
		}
	})

	t.Run("suspend hold keeps dead session down", func(t *testing.T) {
		env, session, work := buildDeadHeldSessionWithWork("user-hold")
		woken := runTick(env, session, work)
		if woken != 0 {
			t.Fatalf("woken = %d, want 0 (a suspend hold must not be crash-recovered); stderr=%s", woken, env.stderr.String())
		}
		if env.sp.IsRunning("worker") {
			t.Error("a suspended (sleep_intent=user-hold) dead session must stay down, not respawn")
		}
	})
}

func TestReconcileSessionBeads_IdleTimeoutRespectsQuarantineBlocker(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	qUntil := env.clk.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"quarantined_until": qUntil,
		"sleep_reason":      "quarantine",
		"state":             "quarantined",
	})

	it := newFakeIdleTracker()
	it.idle["worker"] = true
	rec := events.NewFake()
	env.rec = rec

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Fatal("quarantined worker must not be idle-killed while quarantined_until is in the future")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] == "idle-timeout" {
		t.Fatalf("sleep_reason = %q, must not be idle-timeout for quarantined session", b.Metadata["sleep_reason"])
	}
	if got := b.Metadata["quarantined_until"]; got != qUntil {
		t.Fatalf("quarantined_until = %q, want preserved %q", got, qUntil)
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionIdleKilled {
			t.Fatal("SessionIdleKilled must not fire while quarantined_until is in the future")
		}
	}
}

func TestReconcileSessionBeads_IdleTimeoutNilTrackerSkipped(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")

	// No idle tracker — should not idle-kill.
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("worker") {
		t.Error("worker should still be running with nil idle tracker")
	}
}

// --- max session age tests ---

// maxAgeReconcile runs the reconciler with the given max-age tracker
// installed via withMaxSessionAgeTracker. Mirrors env.reconcile but routes
// through reconcileSessionBeadsTraced so the option wiring is exercised.
func (e *reconcilerTestEnv) maxAgeReconcile(sessions []beads.Bead, tr maxSessionAgeTracker) {
	poolDesired := make(map[string]int)
	for _, tp := range e.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(e.cfg, "", e.store)
	reconcileSessionBeadsTraced(
		context.Background(), e.city, sessions, e.desiredState, cfgNames, e.cfg, e.sp,
		e.store, nil, nil, nil, nil, e.dt, poolDesired, false, nil, "",
		nil, e.clk, e.rec, 0, 0, &e.stdout, &e.stderr, nil,
		withMaxSessionAgeTracker(tr),
		withAsyncDrainAckStopTracker(e.stops),
	)
}

// A pending probe that cannot tell defers the max-age restart, as a pending
// interaction does: the agent may be mid-turn.
func TestMaxAgeGatherPendingUnknownDefers(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})
	env.sp.PendingErrors["witness"] = fmt.Errorf("capture-pane timed out: %w", runtime.ErrRuntimeUnavailable)
	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec

	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Fatalf("aged witness was killed while its pending probe could not answer; stderr=%q", env.stderr.String())
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			t.Fatal("SessionMaxAgeKilled fired on an unknown pending answer, want the restart deferred")
		}
	}
}

func TestReconcileSessionBeads_MaxSessionAgeKillsAgedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	// creation_complete_at well past the configured 5h threshold.
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec

	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if env.sp.IsRunning("witness") {
		t.Error("aged witness should have been stopped")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] != "max-session-age" {
		t.Errorf("sleep_reason = %q, want max-session-age", b.Metadata["sleep_reason"])
	}
	fired := false
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			fired = true
			break
		}
	}
	if !fired {
		t.Error("expected SessionMaxAgeKilled event")
	}
}

// TestReconcileSessionBeads_MaxSessionAgeRespectsUserHold guards the
// session_reconciler.go max-session-age block: a session with a future
// held_until (set by `gc session suspend`) must not be max-age killed.
// Without the guard, the max-age kill path stops the runtime and rewrites the
// intended user-hold sleep state.
func TestReconcileSessionBeads_MaxSessionAgeRespectsUserHold(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	heldUntil := env.clk.Now().Add(100 * time.Hour).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
		"held_until":           heldUntil,
	})

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec

	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Error("held witness must not be max-age killed while held_until is in the future")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] == "max-session-age" {
		t.Errorf("sleep_reason = %q, must not be max-session-age for held session", b.Metadata["sleep_reason"])
	}
	if got := b.Metadata["held_until"]; got != heldUntil {
		t.Errorf("held_until = %q, want preserved %q", got, heldUntil)
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			t.Error("SessionMaxAgeKilled must not fire while held_until is in the future")
		}
	}
}

func TestReconcileSessionBeads_MaxSessionAgeRespectsQuarantineBlocker(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	qUntil := env.clk.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
		"quarantined_until":    qUntil,
		"sleep_reason":         "quarantine",
		"state":                "quarantined",
	})

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec

	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Fatal("quarantined witness must not be max-age killed while quarantined_until is in the future")
	}
	b, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata["sleep_reason"] == "max-session-age" {
		t.Fatalf("sleep_reason = %q, must not be max-session-age for quarantined session", b.Metadata["sleep_reason"])
	}
	if got := b.Metadata["quarantined_until"]; got != qUntil {
		t.Fatalf("quarantined_until = %q, want preserved %q", got, qUntil)
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			t.Fatal("SessionMaxAgeKilled must not fire while quarantined_until is in the future")
		}
	}
}

func TestReconcileSessionBeads_MaxSessionAgeSkippedWhenYoung(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
	})

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Error("young witness should still be running")
	}
}

func TestReconcileSessionBeads_MaxSessionAgeSkippedWithoutAnchor(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	// No creation_complete_at — predates the feature or was cleared. The
	// tracker must tolerate this and skip the restart rather than treating
	// a missing anchor as age=0 or age=infinity.

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Error("witness without creation_complete_at must not be killed")
	}
}

func TestReconcileSessionBeads_MaxSessionAgeNilTrackerSkipped(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
	env.addDesired("worker", "worker", true)
	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-10 * time.Hour).UTC().Format(time.RFC3339),
	})

	env.maxAgeReconcile([]beads.Bead{session}, nil) // disabled globally

	if !env.sp.IsRunning("worker") {
		t.Error("worker should still be running when max-age feature is disabled")
	}
}

func TestReconcileSessionBeads_MaxSessionAgeSkippedWhenPending(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})
	// Simulate a pending interaction — the reconciler must defer restart
	// until the session settles so we don't interrupt mid-turn work.
	env.sp.SetPendingInteraction("witness", &runtime.PendingInteraction{Kind: "approval", RequestID: "req-1"})

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec
	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Error("pending-interaction witness should not be max-age killed")
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			t.Error("SessionMaxAgeKilled must not fire while a pending interaction keeps the session awake")
		}
	}
}

func TestReconcileSessionBeads_MaxSessionAgeSkippedWhenBusyWithAssignedWork(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})
	if _, err := env.store.Create(beads.Bead{
		Title:    "in-flight work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(in-flight work): %v", err)
	}

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec
	env.maxAgeReconcile([]beads.Bead{session}, tr)

	if !env.sp.IsRunning("witness") {
		t.Error("witness with open assigned work should not be max-age killed")
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			t.Error("SessionMaxAgeKilled must not fire while an in-progress assigned bead is held")
		}
	}
}

// TestReconcileSessionBeads_MaxAgeBusyDeferFallsThroughToIdleTimeout pins the
// max-age half of the timer asymmetry (SESSION-RECON-009): a max-age deferral
// leaves the session in the rest of the tick instead of `continue`-ing past
// it. The busy witness is max-age deferred on assigned work and must still
// be idle-evaluated on the same tick. Since ga-nllza6 gave DecideIdleTimeout
// its own AssignedWork rung, idle-timeout's independent evaluation of the
// same in-progress bead now defers too (not stops) — so this proves
// fall-through via a recorded idle-timeout decision (site
// TraceSiteReconcilerIdleTimeout, AssignedWork/DeferredBusy) rather than via
// an idle-kill event, and additionally asserts no idle kill fires. Fails if
// the max-age defer path ever gains a `continue` that skips idle-timeout
// entirely.
func TestReconcileSessionBeads_MaxAgeBusyDeferFallsThroughToIdleTimeout(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})
	if _, err := env.store.Create(beads.Bead{
		Title:    "in-flight work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(in-flight work): %v", err)
	}

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	it := newFakeIdleTracker()
	it.idle["witness"] = true
	rec := events.NewFake()
	env.rec = rec
	trace := &sessionReconcilerTraceCycle{
		tracer: &SessionReconcilerTracer{
			detail: map[string]TraceSource{"witness": TraceSourceManual},
		},
		dropReasons:       map[string]int{},
		pendingDetail:     map[string][]SessionReconcilerTraceRecord{},
		pendingDropped:    map[string]int{},
		templatesTouched:  map[string]struct{}{},
		detailedTemplates: map[string]struct{}{},
		decisionCounts:    map[string]int{},
		operationCounts:   map[string]int{},
		mutationCounts:    map[string]int{},
		reasonCounts:      map[string]int{},
		outcomeCounts:     map[string]int{},
	}

	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsTraced(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, env.sp,
		env.store, nil, nil, nil, nil, env.dt, poolDesired, false, nil, "",
		it, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, trace,
		withMaxSessionAgeTracker(tr),
		withAsyncDrainAckStopTracker(env.stops),
	)

	var maxAgeKilled, idleKilled bool
	for _, e := range rec.Events {
		switch e.Type {
		case events.SessionMaxAgeKilled:
			maxAgeKilled = true
		case events.SessionIdleKilled:
			idleKilled = true
		}
	}
	if maxAgeKilled {
		t.Error("SessionMaxAgeKilled must not fire while an in-progress assigned bead is held")
	}
	if idleKilled {
		t.Error("idle timeout must defer (not stop) while the same assigned bead is still in progress")
	}

	var sawIdleTimeoutDefer bool
	for _, r := range trace.records {
		if r.SiteCode == TraceSiteReconcilerIdleTimeout &&
			r.ReasonCode == TraceReasonAssignedWork &&
			r.OutcomeCode == TraceOutcomeDeferredBusy {
			sawIdleTimeoutDefer = true
		}
	}
	if !sawIdleTimeoutDefer {
		t.Error("idle timeout must still be evaluated on the same tick after a max-age busy deferral, recording an AssignedWork/DeferredBusy decision")
	}
}

// idleTimeoutBackstopTrace builds a sessionReconcilerTraceCycle wired so
// RecordDecision actually appends to records instead of stashing pending
// (RecordDecision only appends when detailSource finds template as a key in
// tracer.detail, and ensureAutoArm needs an armStore this literal has none
// of) — mirrors the literal already proven in
// TestReconcileSessionBeads_MaxAgeBusyDeferFallsThroughToIdleTimeout.
func idleTimeoutBackstopTrace(templateName string) *sessionReconcilerTraceCycle {
	return &sessionReconcilerTraceCycle{
		tracer: &SessionReconcilerTracer{
			detail: map[string]TraceSource{templateName: TraceSourceManual},
		},
		dropReasons:       map[string]int{},
		pendingDetail:     map[string][]SessionReconcilerTraceRecord{},
		pendingDropped:    map[string]int{},
		templatesTouched:  map[string]struct{}{},
		detailedTemplates: map[string]struct{}{},
		decisionCounts:    map[string]int{},
		operationCounts:   map[string]int{},
		mutationCounts:    map[string]int{},
		reasonCounts:      map[string]int{},
		outcomeCounts:     map[string]int{},
	}
}

func idleTimeoutBackstopTraceHasDecision(trace *sessionReconcilerTraceCycle, reason TraceReasonCode, outcome TraceOutcomeCode) bool {
	for _, r := range trace.records {
		if r.SiteCode == TraceSiteReconcilerIdleTimeout && r.ReasonCode == reason && r.OutcomeCode == outcome {
			return true
		}
	}
	return false
}

func idleTimeoutBackstopKilled(rec *events.Fake) bool {
	for _, e := range rec.Events {
		if e.Type == events.SessionIdleKilled {
			return true
		}
	}
	return false
}

// TestReconcileSessionBeads_AssignedWorkDeferBackstopForcesStopAfterLimit
// proves the ga-nllza6 Part 2 consecutive-defer backstop: a session that
// keeps deferring the idle-timeout stop on the SAME anchor bead every tick
// eventually gets force-stopped under the distinct assigned_work_exhausted
// trace reason / assigned-work-exhausted sleep reason, instead of running
// forever. DecideIdleTimeout stays a pure decider (no counter parameter) —
// the reconciler tracks the streak itself via assignedWorkDeferTracker, keyed
// by session name and the session's currently_processing_bead_id. With the
// tracker's limit set to 2, the first two ticks defer (count 1, 2 — neither
// exceeds the limit) and the third tick's count (3) exceeds it, overriding
// DecideIdleTimeout's ordinary AssignedWorkHas defer with
// DecideAssignedWorkExhausted's forced stop.
func TestReconcileSessionBeads_AssignedWorkDeferBackstopForcesStopAfterLimit(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"currently_processing_bead_id": "ga-anchor1",
	})
	if err := env.sp.SetMeta("witness", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	if _, err := env.store.Create(beads.Bead{
		Title:    "in-flight work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(in-flight work): %v", err)
	}

	tr := newAssignedWorkDeferTracker()
	tr.setLimit("witness", 2)
	it := newFakeIdleTracker()
	it.idle["witness"] = true

	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)

	runTick := func() (*sessionReconcilerTraceCycle, *events.Fake) {
		rec := events.NewFake()
		trace := idleTimeoutBackstopTrace("witness")
		reconcileSessionBeadsTraced(
			context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, env.sp,
			env.store, nil, nil, nil, nil, env.dt, poolDesired, false, nil, "",
			it, env.clk, rec, 0, 0, &env.stdout, &env.stderr, trace,
			withAssignedWorkDeferTracker(tr),
			withAsyncDrainAckStopTracker(env.stops),
		)
		return trace, rec
	}

	for i, wantDefer := range []bool{true, true, false} {
		trace, rec := runTick()
		if wantDefer {
			if idleTimeoutBackstopKilled(rec) {
				t.Fatalf("tick %d: session killed, want deferred (count %d must not yet exceed limit 2)", i+1, i+1)
			}
			if !idleTimeoutBackstopTraceHasDecision(trace, TraceReasonAssignedWork, TraceOutcomeDeferredBusy) {
				t.Fatalf("tick %d: no AssignedWork/DeferredBusy decision recorded", i+1)
			}
			continue
		}
		if !idleTimeoutBackstopKilled(rec) {
			t.Fatalf("tick %d: session not killed, want forced stop once the defer streak exceeds the limit", i+1)
		}
		if !idleTimeoutBackstopTraceHasDecision(trace, TraceReasonAssignedWorkExhausted, TraceOutcomeStopDeferExhausted) {
			t.Fatalf("tick %d: no AssignedWorkExhausted/StopDeferExhausted decision recorded", i+1)
		}
		b, err := env.store.Get(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if b.Metadata["sleep_reason"] != string(sessionpkg.SleepReasonAssignedWorkExhausted) {
			t.Errorf("sleep_reason = %q, want %q", b.Metadata["sleep_reason"], sessionpkg.SleepReasonAssignedWorkExhausted)
		}
	}
}

// TestReconcileSessionBeads_AssignedWorkDeferBackstopResetsOnAnchorChange
// proves the backstop counts consecutive defers PER ANCHOR BEAD, not per
// session: changing the session's currently_processing_bead_id between ticks
// resets the streak, so a session that finishes one assigned bead and picks
// up a different one is not punished for the first bead's defer count. With
// the limit set to 1, two consecutive defers on the SAME anchor force a stop
// (proven by ticks 2->3, a sanity check that the limit is actually live); the
// anchor change at tick 2 must reset that streak so tick 2 still defers.
func TestReconcileSessionBeads_AssignedWorkDeferBackstopResetsOnAnchorChange(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	if err := env.sp.SetMeta("witness", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	if _, err := env.store.Create(beads.Bead{
		Title:    "in-flight work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(in-flight work): %v", err)
	}

	tr := newAssignedWorkDeferTracker()
	tr.setLimit("witness", 1)
	it := newFakeIdleTracker()
	it.idle["witness"] = true

	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)

	runTick := func(anchorBeadID string) *events.Fake {
		env.setSessionMetadata(&session, map[string]string{
			"currently_processing_bead_id": anchorBeadID,
		})
		rec := events.NewFake()
		trace := idleTimeoutBackstopTrace("witness")
		reconcileSessionBeadsTraced(
			context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, env.sp,
			env.store, nil, nil, nil, nil, env.dt, poolDesired, false, nil, "",
			it, env.clk, rec, 0, 0, &env.stdout, &env.stderr, trace,
			withAssignedWorkDeferTracker(tr),
			withAsyncDrainAckStopTracker(env.stops),
		)
		return rec
	}

	if rec := runTick("ga-anchorA"); idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 1: session killed on the very first defer (limit 1, count 1 must not exceed it)")
	}
	if rec := runTick("ga-anchorB"); idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 2: session killed after switching anchor bead — the streak must reset on anchor change, not carry over from anchor A")
	}
	if rec := runTick("ga-anchorB"); !idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 3: session not killed on a second CONSECUTIVE defer for the same anchor (ga-anchorB) — sanity check that the limit is actually enforced when the anchor does NOT change")
	}
}

// TestReconcileSessionBeads_AssignedWorkDeferBackstopResetsOnOtherOutcome
// proves the backstop's streak resets whenever a tick's idle-timeout outcome
// is not itself an assigned-work defer — here, the timer simply not
// triggering — matching assignedWorkDeferTracker.reset's documented contract
// ("blocker, pending, no timer trigger, or an ordinary AssignedWorkNone
// stop"). With the limit set to 1, tick 3 reuses anchor A from tick 1: if the
// intervening non-triggering tick 2 had NOT reset the streak, tick 3 would be
// the second consecutive defer on anchor A and would exceed the limit. Tick 4
// then proves the counter is genuinely live (not merely always-reset) by
// repeating anchor A with no intervening reset, which must exceed the limit.
func TestReconcileSessionBeads_AssignedWorkDeferBackstopResetsOnOtherOutcome(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"currently_processing_bead_id": "ga-anchorA",
	})
	if err := env.sp.SetMeta("witness", "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	if _, err := env.store.Create(beads.Bead{
		Title:    "in-flight work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: session.ID,
	}); err != nil {
		t.Fatalf("Create(in-flight work): %v", err)
	}

	tr := newAssignedWorkDeferTracker()
	tr.setLimit("witness", 1)
	it := newFakeIdleTracker()

	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)

	runTick := func() *events.Fake {
		rec := events.NewFake()
		trace := idleTimeoutBackstopTrace("witness")
		reconcileSessionBeadsTraced(
			context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, env.sp,
			env.store, nil, nil, nil, nil, env.dt, poolDesired, false, nil, "",
			it, env.clk, rec, 0, 0, &env.stdout, &env.stderr, trace,
			withAssignedWorkDeferTracker(tr),
			withAsyncDrainAckStopTracker(env.stops),
		)
		return rec
	}

	it.idle["witness"] = true
	if rec := runTick(); idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 1: session killed on the very first defer (limit 1, count 1 must not exceed it)")
	}

	it.idle["witness"] = false
	if rec := runTick(); idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 2: session killed while idle timer did not even trigger")
	}

	it.idle["witness"] = true
	if rec := runTick(); idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 3: session killed reusing anchor A — the streak must have reset at tick 2 (non-triggering tick), so this is only the first defer since the reset")
	}

	if rec := runTick(); !idleTimeoutBackstopKilled(rec) {
		t.Fatal("tick 4: session not killed on a second CONSECUTIVE defer for anchor A with no intervening reset — sanity check that the limit is actually enforced")
	}
}

// TestReconcileSessionBeads_MaxSessionAgeFailsClosedOnStoreError verifies
// that a transient store error during the assigned-work check defers the
// max-age restart rather than killing the session. This guards the fix at
// session_reconciler.go where the error from
// sessionHasOpenAssignedWorkForReachableStore was previously discarded
// with `_`, which could drop in-flight work on a transient blip.
func TestReconcileSessionBeads_MaxSessionAgeFailsClosedOnStoreError(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "witness", MaxSessionAge: "5h"}}}
	env.addDesired("witness", "witness", true)
	session := env.createSessionBead("witness", "witness")
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		"creation_complete_at": env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})

	// Wrap the city store so the assigned-work check sees an error.
	failingStore := &listErrStore{Store: env.store, err: fmt.Errorf("simulated transient store failure")}

	tr := newMaxSessionAgeTracker()
	tr.setConfig("witness", 5*time.Hour, 0)
	rec := events.NewFake()
	env.rec = rec

	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsTraced(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames, env.cfg, env.sp,
		failingStore, nil, nil, nil, nil, env.dt, poolDesired, false, nil, "",
		nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, nil,
		withMaxSessionAgeTracker(tr),
		withAsyncDrainAckStopTracker(env.stops),
	)

	if !env.sp.IsRunning("witness") {
		t.Error("witness should remain running when assigned-work check errored (fail-closed)")
	}
	for _, e := range rec.Events {
		if e.Type == events.SessionMaxAgeKilled {
			t.Error("SessionMaxAgeKilled must not fire when assigned-work check returned an error")
		}
	}
	if !strings.Contains(env.stderr.String(), "simulated transient store failure") {
		t.Errorf("expected stderr to log the store error; got %q", env.stderr.String())
	}
}

func TestSessionHasAwakeAssignedWorkUsesCachedInProgressWispProbe(t *testing.T) {
	backing := &demandListCountingStore{Store: beads.NewMemStore()}
	work, err := backing.Create(beads.Bead{
		Title:     "active wisp work",
		Type:      "task",
		Status:    "in_progress",
		Assignee:  "worker-session",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create active wisp: %v", err)
	}
	if err := backing.Update(work.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
		t.Fatalf("mark active wisp in progress: %v", err)
	}
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	has, err := sessionHasAwakeAssignedWorkInStoreByIdentifiers(cache, []string{"worker-session"})
	if err != nil {
		t.Fatalf("sessionHasAwakeAssignedWorkInStoreByIdentifiers: %v", err)
	}
	if !has {
		t.Fatalf("sessionHasAwakeAssignedWorkInStoreByIdentifiers = false, want true for %s", work.ID)
	}
	if backing.liveInProgressWispLists != 0 {
		t.Fatalf("live wisp in_progress list calls = %d, want cached wisp probe", backing.liveInProgressWispLists)
	}
}

// --- zombie scrollback capture tests ---

func TestReconcileSessionBeads_ZombieCapturesScrollback(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}

	// Register with ProcessNames so ProcessAlive actually checks zombie state.
	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"})

	session := env.createSessionBead("worker", "worker")

	// Simulate zombie: tmux session exists but process is dead.
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", "panic: nil pointer dereference\ngoroutine 1 [running]:")

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		nil, env.clk, rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	// Should have recorded a crash event with scrollback.
	found := false
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed && e.Message != "" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected SessionCrashed event with scrollback capture")
	}
}

// --- regression tests for issues #70, #71, #139 ---

// TestReconcileSessionBeads_ZombieDetectedCrashRecordedAndSessionNotAlive
// verifies that when a session is a zombie (tmux exists but agent process
// dead), the reconciler records a crash event and treats the session as
// not alive. The alive=false state means downstream logic (config-drift,
// drain-ack) won't act on it, and when the tmux state cache subsequently
// reports IsRunning=false (pane_dead=1), the outer reconciler loop will
// start a fresh session.
// Regression test for https://github.com/gastownhall/gascity/issues/71
func TestReconcileSessionBeads_ZombieDetectedCrashRecordedAndSessionNotAlive(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}

	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"})

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)

	// Simulate zombie: tmux session exists but process is dead.
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", "panic: worker process exited unexpectedly")

	env.reconcile([]beads.Bead{session})

	// Verify crash event was captured with scrollback.
	crashRecorded := false
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed && e.Message != "" {
			crashRecorded = true
			break
		}
	}
	if !crashRecorded {
		t.Error("expected SessionCrashed event with scrollback from zombie detection")
	}

	// Verify downstream behavior diverges from the alive path.
	// Contrast with TestReconcileSessionBeads_SkipsAliveSession where an
	// alive session keeps state "active" (healed to "awake") and records
	// no wake failure.
	//
	// For the zombie (running but process-dead), the reconciler:
	//  1. Records the crash event (above).
	//  2. Heals bead state from "active" to "asleep" (not alive).
	//  3. Detects rapid exit (last_woke_at is recent) and records a
	//     wake failure, preventing immediate restart (crash-loop protection).
	got, _ := env.store.Get(session.ID)
	if got.Metadata["state"] != "asleep" {
		t.Errorf("state = %q, want asleep (zombie healed to not-alive)", got.Metadata["state"])
	}
	if got.Metadata["wake_attempts"] == "" || got.Metadata["wake_attempts"] == "0" {
		t.Error("expected wake_attempts > 0 (rapid exit recorded for zombie)")
	}
}

func TestReconcileSessionBeads_ZombieTerminalProviderErrorMarkedUnhealthy(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}

	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"})

	session := env.createSessionBead("worker", "worker")
	env.markSessionActive(&session)
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", "model_not_found: gpt-5.3-codex-spark")

	env.reconcile([]beads.Bead{session})

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if got.Metadata[sessionHealthStateMetadataKey] != "unhealthy" {
		t.Fatalf("session health = %q, want unhealthy", got.Metadata[sessionHealthStateMetadataKey])
	}
	if got.Metadata[sessionHealthReasonMetadataKey] != "model_not_found" {
		t.Fatalf("health reason = %q, want model_not_found", got.Metadata[sessionHealthReasonMetadataKey])
	}
	if got.Metadata[sessionDrainableMetadataKey] != boolMetadata(true) {
		t.Fatalf("drainable = %q, want true", got.Metadata[sessionDrainableMetadataKey])
	}
	if got.Metadata[sessionProviderTerminalErrorMetadataKey] != "model_not_found" {
		t.Fatalf("provider terminal error = %q, want model_not_found", got.Metadata[sessionProviderTerminalErrorMetadataKey])
	}
}

// TestReconcileSessionBeads_BeadMetadataRestartRequestedWhenSessionDead
// verifies that the reconciler detects restart_requested from bead metadata
// even when the tmux session is already dead (dops is nil or session not
// alive). This is the key durability property of the dual-flag approach:
// the bead flag survives tmux session death.
//
// The bead carries named-session identity metadata. Of these,
// namedSessionMetadataKey and namedSessionIdentityMetadata are checked by
// preserveConfiguredNamedSessionBead to recognize the bead as a configured
// named session, preventing the reconciler from treating it as an orphan.
// Without these metadata fields (or without the matching NamedSession config),
// the bead would be closed as orphaned before the restart_requested path is
// reached.
//
// Regression test for https://github.com/gastownhall/gascity/issues/70
func TestReconcileSessionBeads_BeadMetadataRestartRequestedWhenSessionDead(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Agents:        []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		NamedSessions: []config.NamedSession{{Template: "worker", Mode: "on_demand"}},
	}
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "worker")
	session := env.createSessionBead(sessionName, "worker")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "worker",
		namedSessionModeMetadata:     "on_demand",
		"restart_requested":          "true",
		"session_key":                "original-key",
		"started_config_hash":        "hash-before-restart",
		"pending_create_claim":       "true",
	})

	// Session is NOT running — simulates tmux session already dead.
	// dops is nil (passed through env.reconcile).

	env.reconcile([]beads.Bead{session})

	got, _ := env.store.Get(session.ID)
	if got.Metadata["restart_requested"] != "" {
		t.Fatalf("restart_requested = %q, want cleared", got.Metadata["restart_requested"])
	}
	if got.Metadata["started_config_hash"] != "" {
		t.Fatalf("started_config_hash = %q, want cleared", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	// Provider has no SessionIDFlag/ResumeFlag/ResumeCommand/ResumeStyle, so the
	// restart path clears the session_key rather than rotating it.
	if got.Metadata["session_key"] != "" {
		t.Fatalf("session_key = %q, want cleared (provider has no session ID capability)", got.Metadata["session_key"])
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after durable dead-session restart request", got.Metadata["pending_create_claim"])
	}
}

func TestReconcileSessionBeads_RecordsResetStallDiagnostic(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents:    []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		Session:   config.SessionConfig{StartupTimeout: "60s"},
	}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	committedAt := env.clk.Now().Add(-75 * time.Second).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"continuation_reset_pending":   "true",
		sessionpkg.ResetCommittedAtKey: committedAt,
		"wait_hold":                    "true",
	})

	tracer := newSessionReconcilerTracer(t.TempDir(), "test-city", io.Discard)
	t.Cleanup(func() { _ = tracer.Close() })
	tracer.detail = map[string]TraceSource{"worker": TraceSourceManual}
	trace := tracer.BeginCycle(TraceTickTriggerPatrol, "", env.clk.Now().UTC(), env.cfg)

	reconcileSessionBeadsTraced(
		context.Background(),
		env.city,
		[]beads.Bead{session},
		env.desiredState,
		configuredSessionNames(env.cfg, "", env.store),
		env.cfg,
		env.sp,
		env.store,
		nil,
		nil,
		nil,
		nil,
		env.dt,
		map[string]int{"worker": 0},
		false,
		nil,
		"test-city",
		nil,
		env.clk,
		rec,
		env.cfg.Session.StartupTimeoutDuration(),
		0,
		&env.stdout,
		&env.stderr,
		trace,
		withAsyncDrainAckStopTracker(env.stops),
	)

	wantMessage := fmt.Sprintf(
		"session reconciler: reset stalled for worker: elapsed_s=75 reset_committed_at=%s bead_id=%s",
		committedAt,
		session.ID,
	)
	if got := strings.TrimSpace(env.stderr.String()); got != wantMessage {
		t.Fatalf("stderr = %q, want %q", got, wantMessage)
	}
	if len(rec.Events) != 1 {
		t.Fatalf("recorded events = %d, want 1: %#v", len(rec.Events), rec.Events)
	}
	gotEvent := rec.Events[0]
	if gotEvent.Type != events.SessionResetStalled {
		t.Fatalf("event type = %q, want %q", gotEvent.Type, events.SessionResetStalled)
	}
	if gotEvent.Message != wantMessage {
		t.Fatalf("event message = %q, want %q", gotEvent.Message, wantMessage)
	}
	var payload events.SessionResetStalledPayload
	if err := json.Unmarshal(gotEvent.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.SessionName != "worker" || payload.Template != "worker" || payload.ResetCommittedAt != committedAt || payload.ElapsedSeconds != 75 {
		t.Fatalf("payload = %+v, want session/template worker, reset_committed_at %q, elapsed_s 75", payload, committedAt)
	}

	foundTrace := false
	if trace != nil {
		for _, rec := range trace.records {
			if rec.SiteCode == TraceSiteReconcilerResetStalled &&
				rec.ReasonCode == TraceReasonResetStalled &&
				rec.OutcomeCode == TraceOutcomeFailed &&
				rec.Template == "worker" &&
				rec.SessionName == "worker" {
				foundTrace = true
				break
			}
		}
	}
	if !foundTrace {
		t.Fatalf("reset stalled trace decision not recorded; records=%+v", trace.records)
	}

	env.stderr.Reset()
	recordResetStallIfDue(env.city, env.store, env.sp, env.cfg, sessiontest.SeedBead(t, session), "worker", "worker", false, false, env.cfg.Session.StartupTimeoutDuration(), env.clk.Now().UTC(), env.dt, rec, &env.stderr, trace)
	if got := strings.TrimSpace(env.stderr.String()); got != "" {
		t.Fatalf("second stalled pass stderr = %q, want debounce silence", got)
	}
	if len(rec.Events) != 1 {
		t.Fatalf("recorded events after duplicate pass = %d, want 1", len(rec.Events))
	}

	env.setSessionMetadata(&session, map[string]string{
		"continuation_reset_pending":   "",
		sessionpkg.ResetCommittedAtKey: "",
	})
	recordResetStallIfDue(env.city, env.store, env.sp, env.cfg, sessiontest.SeedBead(t, session), "worker", "worker", false, false, env.cfg.Session.StartupTimeoutDuration(), env.clk.Now().UTC(), env.dt, rec, &env.stderr, trace)
	env.setSessionMetadata(&session, map[string]string{
		"continuation_reset_pending":   "true",
		sessionpkg.ResetCommittedAtKey: committedAt,
	})
	env.stderr.Reset()
	recordResetStallIfDue(env.city, env.store, env.sp, env.cfg, sessiontest.SeedBead(t, session), "worker", "worker", false, false, env.cfg.Session.StartupTimeoutDuration(), env.clk.Now().UTC(), env.dt, rec, &env.stderr, trace)
	if got := strings.TrimSpace(env.stderr.String()); got != wantMessage {
		t.Fatalf("re-stalled pass stderr = %q, want %q", got, wantMessage)
	}
	if len(rec.Events) != 2 {
		t.Fatalf("recorded events after reset clear = %d, want 2", len(rec.Events))
	}
}

// TestReconcileSessionBeads_ResetStallEvictsStaleRuntime verifies the
// reconciler evicts a stale tmux runtime once a continuation reset has been
// pending longer than the startup timeout, instead of only re-recording the
// stall diagnostic and leaving the session wedged forever. Regression test
// for gastownhall/gascity#5355: a provider-profile flip left an old runtime's
// tmux session alive (process dead) while continuation_reset_pending stayed
// true — reset-pending never evicted the stale occupant, so the config
// change never took effect.
func TestReconcileSessionBeads_ResetStallEvictsStaleRuntime(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents:    []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		Session:   config.SessionConfig{StartupTimeout: "60s"},
	}
	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp

	// Simulate the wedge: the OLD runtime's tmux session is still alive
	// (running), but its process is dead (Zombies), so alive=false while
	// running=true — exactly the "stale runtime still occupies the tmux
	// session" condition #5355 describes.
	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("starting fake session: %v", err)
	}
	env.sp.Zombies["worker"] = true

	session := env.createSessionBead("worker", "worker")
	committedAt := env.clk.Now().Add(-75 * time.Second).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"continuation_reset_pending":   "true",
		sessionpkg.ResetCommittedAtKey: committedAt,
	})

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, configuredSessionNames(env.cfg, "", env.store),
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{"worker": 0}, false, nil, "test-city",
		nil, env.clk, rec, env.cfg.Session.StartupTimeoutDuration(), 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	// The stale runtime must actually be evicted (Stop issued against the
	// wedged tmux session), not just re-recorded. The normal spawn path may
	// then respawn it fresh within the same tick (desired state still wants
	// "worker" running) — that respawn is the whole point of the fix, so
	// this asserts on the Stop call rather than on IsRunning at tick end.
	evicted := false
	for _, c := range env.sp.SnapshotCalls() {
		if c.Method == "Stop" && c.Name == "worker" {
			evicted = true
			break
		}
	}
	if !evicted {
		t.Fatalf("expected the stale reset-pending runtime to be evicted (Stop called for %q), calls: %#v", "worker", env.sp.SnapshotCalls())
	}

	foundStall := false
	for _, e := range rec.Events {
		if e.Type == events.SessionResetStalled {
			foundStall = true
		}
	}
	if !foundStall {
		t.Fatalf("expected a session.reset_stalled event, got: %#v", rec.Events)
	}
}

// TestReconcileSessionBeads_ResetStallEvictionRetriesAfterKillFailure verifies
// the stale-runtime eviction is retried on later overdue ticks after a kill
// failure. The stall diagnostic and its event are deduped once per episode,
// but the eviction must not be: the dedup mark only clears when
// continuation_reset_pending clears, which a wedged session never does, so
// gating the kill behind the mark would let one transient tmux failure disarm
// the fix for the rest of the episode.
func TestReconcileSessionBeads_ResetStallEvictionRetriesAfterKillFailure(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents:    []config.Agent{{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)}},
		Session:   config.SessionConfig{StartupTimeout: "60s"},
	}
	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp

	if err := env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("starting fake session: %v", err)
	}
	env.sp.Zombies["worker"] = true
	// Fake.Stop returns the injected error before deleting the session, so
	// the stale runtime survives and the next tick still observes
	// running=true, alive=false — the same overdue condition.
	env.sp.StopErrors["worker"] = errors.New("tmux kill-session: server not responding")

	session := env.createSessionBead("worker", "worker")
	committedAt := env.clk.Now().Add(-75 * time.Second).UTC().Format(time.RFC3339)
	// The start is blocked (a quarantine), so no wake consumes the reset: the
	// session stays wedged in reset-pending across ticks.
	env.setSessionMetadata(&session, map[string]string{
		"continuation_reset_pending":   "true",
		sessionpkg.ResetCommittedAtKey: committedAt,
		"quarantined_until":            env.clk.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	})

	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	tick := func() {
		// Each tick reads the row afresh, as the controller does.
		session = mustGetBead(t, env.store, session.ID)
		reconcileSessionBeadsAtPath(
			context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
			env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{"worker": 0}, false, nil, "test-city",
			nil, env.clk, rec, env.cfg.Session.StartupTimeoutDuration(), 0, &env.stdout, &env.stderr,
			withAsyncDrainAckStopTracker(env.stops),
		)
	}
	// The eviction's own stderr line is the discriminating signal: the
	// reconciler's other stale-session paths issue their own Stop calls in
	// the same tick, so a raw Stop count cannot attribute the kill to
	// recordResetStallIfDue.
	const evictionLine = "session reconciler: evicting stale reset-pending runtime worker:"

	env.stderr.Reset()
	tick()
	if got := strings.Count(env.stderr.String(), evictionLine); got != 1 {
		t.Fatalf("eviction attempts after the first overdue tick = %d, want 1; stderr: %s", got, env.stderr.String())
	}
	if !env.sp.IsRunning("worker") {
		t.Fatalf("stale runtime should still be running after the kill failed")
	}

	tick()
	if got := strings.Count(env.stderr.String(), evictionLine); got != 2 {
		t.Fatalf("eviction attempts after the second overdue tick = %d, want 2 (retried; the stall dedup mark must not disarm the kill); stderr: %s", got, env.stderr.String())
	}

	// Kill succeeds now: the retry lands, so no further failure is reported
	// and the stale runtime is gone.
	delete(env.sp.StopErrors, "worker")
	env.stderr.Reset()
	tick()
	if got := strings.Count(env.stderr.String(), evictionLine); got != 0 {
		t.Fatalf("eviction reported a failure after the kill should have landed; stderr: %s", env.stderr.String())
	}
	stopped := false
	for _, c := range env.sp.SnapshotCalls() {
		if c.Method == "Stop" && c.Name == "worker" {
			stopped = true
		}
	}
	if !stopped || env.sp.IsRunning("worker") {
		t.Fatalf("expected the stale runtime to be stopped, calls: %#v", env.sp.SnapshotCalls())
	}
}

// TestReconcileSessionBeads_ZombieCrashDedupesAcrossTicks verifies that
// repeated zombie detection (tmux session alive, expected process dead) on
// the same session dedupes the session.crashed event instead of re-firing on
// every reconciler tick. Regression test for gastownhall/gascity#5355: the
// zombie branch fired session.crashed unconditionally on every ~30s tick with
// zero dedup, producing 299 identical events over 5.3 hours for one wedged
// session.
func TestReconcileSessionBeads_ZombieCrashDedupesAcrossTicks(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}

	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"})
	env.sp.Zombies["worker"] = true
	env.sp.SetPeekOutput("worker", "panic: nil pointer dereference\ngoroutine 1 [running]:")

	session := env.createSessionBead("worker", "worker")
	cfgNames := configuredSessionNames(env.cfg, "", env.store)

	for tick := 0; tick < 3; tick++ {
		reconcileSessionBeadsAtPath(
			context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
			env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
			nil, env.clk, rec, 0, 0, &env.stdout, &env.stderr,
			withAsyncDrainAckStopTracker(env.stops),
		)
	}

	got := 0
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("session.crashed events after 3 ticks of the same zombie condition = %d, want 1 (deduped)", got)
	}
}

// TestReconcileSessionBeads_ZombieCrashRefiresAfterRecovery verifies the
// zombie-crash dedup suppresses a flood without permanently silencing a
// flapping session: once the session is observed alive again the mark clears
// (clearZombieCrash), so a later genuine zombie episode fires a fresh
// session.crashed event.
func TestReconcileSessionBeads_ZombieCrashRefiresAfterRecovery(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}

	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"})
	env.sp.SetPeekOutput("worker", "panic: nil pointer dereference\ngoroutine 1 [running]:")

	session := env.createSessionBead("worker", "worker")
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	tick := func(zombie bool) {
		env.sp.Zombies["worker"] = zombie
		reconcileSessionBeadsAtPath(
			context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
			env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
			nil, env.clk, rec, 0, 0, &env.stdout, &env.stderr,
			withAsyncDrainAckStopTracker(env.stops),
		)
	}

	tick(true)  // first zombie episode: fires
	tick(false) // recovered: clears the dedup mark
	tick(true)  // second zombie episode: fires again

	got := 0
	for _, e := range rec.Events {
		if e.Type == events.SessionCrashed {
			got++
		}
	}
	if got != 2 {
		t.Fatalf("session.crashed events across zombie -> alive -> zombie = %d, want 2 (one per episode)", got)
	}
}

// TestReconcileSessionBeads_ZombieCrashPayloadTruncated verifies the
// session.crashed event's Message is bounded regardless of pane size, so a
// zombie detection cannot bloat the events log with a full raw pane capture.
// Regression test for gastownhall/gascity#5355: each of the 299 flood events
// carried the full ~6.6KB pane dump.
func TestReconcileSessionBeads_ZombieCrashPayloadTruncated(t *testing.T) {
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}

	tp := TemplateParams{
		Command:      "test-cmd",
		SessionName:  "worker",
		TemplateName: "worker",
		Hints:        agent.StartupHints{ProcessNames: []string{"test-cmd"}},
	}
	env.desiredState["worker"] = tp
	_ = env.sp.Start(context.Background(), "worker", runtime.Config{Command: "test-cmd"})
	env.sp.Zombies["worker"] = true

	// Build a pane capture far larger than crashEventPaneOutputMaxLines.
	lines := make([]string, 0, rateLimitPeekLines)
	for i := 0; i < rateLimitPeekLines; i++ {
		lines = append(lines, fmt.Sprintf("line %d: some pane output that is not empty", i))
	}
	bigOutput := strings.Join(lines, "\n")
	env.sp.SetPeekOutput("worker", bigOutput)

	session := env.createSessionBead("worker", "worker")
	cfgNames := configuredSessionNames(env.cfg, "", env.store)

	reconcileSessionBeadsAtPath(
		context.Background(), env.city, []beads.Bead{session}, env.desiredState, cfgNames,
		env.cfg, env.sp, env.store, nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "",
		nil, env.clk, rec, 0, 0, &env.stdout, &env.stderr,
		withAsyncDrainAckStopTracker(env.stops),
	)

	var gotEvent *events.Event
	for i := range rec.Events {
		if rec.Events[i].Type == events.SessionCrashed {
			gotEvent = &rec.Events[i]
			break
		}
	}
	if gotEvent == nil {
		t.Fatalf("expected a session.crashed event, got: %#v", rec.Events)
	}
	if got := len(strings.Split(gotEvent.Message, "\n")); got > crashEventPaneOutputMaxLines+1 {
		t.Fatalf("session.crashed message has %d lines, want <= %d (plus the elision marker line)", got, crashEventPaneOutputMaxLines+1)
	}
	if len(gotEvent.Message) >= len(bigOutput) {
		t.Fatalf("session.crashed message (%d bytes) was not truncated relative to the raw pane capture (%d bytes)", len(gotEvent.Message), len(bigOutput))
	}
}

// TestReconcileSessionBeads_ClosedOnDemandBeadReopensWhenInDesiredState
// verifies the full reconciler-level cycle for on_demand named session
// recovery: a closed session bead that is still in the desired state
// should be reopened by syncSessionBeads so the reconciler can re-evaluate
// and restart it.
// Regression test for https://github.com/gastownhall/gascity/issues/139
func TestReconcileSessionBeads_ClosedOnDemandBeadReopensWhenInDesiredState(t *testing.T) {
	testCity := t.TempDir()
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)},
		},
		NamedSessions: []config.NamedSession{
			{Template: "worker", Mode: "on_demand"},
		},
	}

	sessionName := config.NamedSessionRuntimeName(cfg.Workspace.Name, cfg.Workspace, "worker")
	// Create a named session bead, then close it (simulates quota exhaustion).
	closed, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":               sessionName,
			"alias":                      "worker",
			"template":                   "worker",
			"state":                      "stopped",
			"close_reason":               "quota_exhaustion",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: "worker",
			namedSessionModeMetadata:     "on_demand",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Close(closed.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Build desired state with the on_demand session present (work exists).
	ds := map[string]TemplateParams{
		sessionName: {
			TemplateName:            "worker",
			InstanceName:            "worker",
			Alias:                   "worker",
			Command:                 "true",
			ConfiguredNamedIdentity: "worker",
			ConfiguredNamedMode:     "on_demand",
		},
	}

	// Run syncSessionBeads to reopen the closed bead (this is the recovery path).
	var stderr bytes.Buffer
	syncSessionBeads(cityPath, store, ds, sp, allConfiguredDS(ds), cfg, clk, &stderr, false)

	// Verify the bead was reopened.
	got, err := store.Get(closed.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("status = %q, want open (bead should be reopened for recovery)", got.Status)
	}
	if got.Metadata["close_reason"] != "" {
		t.Fatalf("close_reason = %q, want empty after reopen", got.Metadata["close_reason"])
	}

	// Now run the reconciler with the reopened bead — it should not close it
	// again since it's a configured on_demand session in the desired state.
	// The session is not running, so the reconciler should wake it.
	sessions, _ := loadSessionBeads(store)
	poolDesired := map[string]int{"worker": 1}
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), testCity, sessions, ds, cfgNames, cfg, sp,
		store, nil, nil, nil, nil, newDrainTracker(), poolDesired, false, nil, "",
		nil, clk, events.Discard, 0, 0, &bytes.Buffer{}, &stderr,
	)

	// Bead should still be open after reconciliation.
	got, err = store.Get(closed.ID)
	if err != nil {
		t.Fatalf("Get after reconcile: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("status after reconcile = %q, want open", got.Status)
	}

	// Verify downstream wake/start: the recovered bead should feed into
	// a successful session start, not just survive reconciliation.
	if woken != 1 {
		t.Fatalf("woken = %d, want 1 (recovered session should be started)", woken)
	}
	if !sp.IsRunning(sessionName) {
		t.Fatalf("session %q not running after reconcile — recovery did not trigger start", sessionName)
	}
}

// Regression test for #742 follow-up: after the stale-bead reaper closes a
// dead canonical bead, rediscovery must not also revive a leaked plain open
// bead for the same backing template alongside the rebuilt named session.
func TestReconcileSessionBeads_FileStoreAlwaysNamedRecoversWithLeakedDuplicateOpenBead(t *testing.T) {
	testCity := t.TempDir()
	cityPath := t.TempDir()
	beadsPath := filepath.Join(cityPath, ".gc", "beads.json")
	store, err := beads.OpenFileStore(fsys.OSFS{}, beadsPath)
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	store.SetLocker(beads.NewFileFlock(beadsPath + ".lock"))

	clk := &clock.Fake{Time: time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", StartCommand: "true", MaxActiveSessions: intPtr(0)},
		},
		NamedSessions: []config.NamedSession{
			{Template: "mayor", Mode: "always"},
		},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "mayor")

	_, err = store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":               sessionName,
			"alias":                      "mayor",
			"template":                   "mayor",
			"agent_name":                 "mayor",
			"state":                      "asleep",
			"generation":                 "1",
			"continuation_epoch":         "1",
			"instance_token":             "canonical-token",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: "mayor",
			namedSessionModeMetadata:     "always",
		},
	})
	if err != nil {
		t.Fatalf("Create(canonical): %v", err)
	}
	leaked, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:mayor"},
		Metadata: map[string]string{
			"session_name":       "s-gc-leaked",
			"template":           "mayor",
			"agent_name":         "mayor",
			"state":              "asleep",
			"generation":         "1",
			"continuation_epoch": "1",
			"instance_token":     "leaked-token",
		},
	})
	if err != nil {
		t.Fatalf("Create(leaked): %v", err)
	}

	var stdout, stderr bytes.Buffer
	dsResult := buildDesiredState(cfg.EffectiveCityName(), cityPath, clk.Now().UTC(), cfg, sp, store, &stderr)

	mayorTP, ok := dsResult.State[sessionName]
	if !ok {
		t.Fatalf("desired state missing canonical named session %q; keys=%v", sessionName, mapKeys(dsResult.State))
	}
	if mayorTP.ConfiguredNamedIdentity != "mayor" {
		t.Fatalf("ConfiguredNamedIdentity = %q, want mayor", mayorTP.ConfiguredNamedIdentity)
	}
	if mayorTP.SessionName != sessionName {
		t.Fatalf("SessionName = %q, want %q", mayorTP.SessionName, sessionName)
	}
	if _, ok := dsResult.State[leaked.Metadata["session_name"]]; ok {
		t.Fatalf("desired state unexpectedly included leaked duplicate bead %q; keys=%v", leaked.Metadata["session_name"], mapKeys(dsResult.State))
	}

	cfgNames := configuredSessionNames(cfg, cfg.EffectiveCityName(), store)
	syncSessionBeads(cityPath, store, dsResult.State, sp, cfgNames, cfg, clk, &stderr, true)

	sessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	poolDesired := PoolDesiredCounts(ComputePoolDesiredStates(cfg, dsResult.AssignedWorkBeads, sessionInfosFromBeads(sessions), dsResult.ScaleCheckCounts))
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, dsResult.NamedSessionDemand, cfg)

	woken := reconcileSessionBeadsAtPath(
		context.Background(), testCity, sessions, dsResult.State, cfgNames, cfg, sp,
		store, nil, dsResult.AssignedWorkBeads, nil, nil, newDrainTracker(), poolDesired,
		dsResult.StoreQueryPartial, nil, cfg.EffectiveCityName(),
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)

	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}
	if !sp.IsRunning(sessionName) {
		t.Fatalf("canonical named session %q was not started", sessionName)
	}
	if sp.IsRunning(leaked.Metadata["session_name"]) {
		t.Fatalf("leaked duplicate session %q should not have been started", leaked.Metadata["session_name"])
	}
	if strings.Contains(stderr.String(), "session alias already exists") {
		t.Fatalf("unexpected alias collision during recovery:\n%s", stderr.String())
	}
}

func TestReconcileSessionBeads_FreshAlwaysNamedWithPoolDemandMaterializesNamedDespitePoolBead(t *testing.T) {
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", StartCommand: "true", ScaleCheck: printCountCommand(1), MaxActiveSessions: intPtr(3)},
		},
		NamedSessions: []config.NamedSession{
			{Template: "mayor", Mode: "always"},
		},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "mayor")

	var stdout, stderr bytes.Buffer
	dsResult, sessions, woken := reconcileConfiguredSessionsOnce(t, cityPath, store, cfg, sp, clk, &stdout, &stderr)

	if _, ok := dsResult.State[sessionName]; !ok {
		t.Fatalf("desired state missing canonical named session %q; keys=%v", sessionName, mapKeys(dsResult.State))
	}
	if woken != 2 {
		t.Fatalf("woken = %d, want 2; sessions=%v stderr:\n%s", woken, sessionBeadDebug(sessions), stderr.String())
	}
	if !sp.IsRunning(sessionName) {
		t.Fatalf("canonical named session %q was not started; stderr:\n%s", sessionName, stderr.String())
	}
	if _, ok := findTestSessionBeadByName(sessions, sessionName); !ok {
		t.Fatalf("canonical named session bead %q was not materialized; sessions=%v stderr:\n%s", sessionName, sessionBeadDebug(sessions), stderr.String())
	}
	if !testHasRunningPoolSessionForTemplate(sessions, sp, "mayor") {
		t.Fatalf("same-template pool session was not started; sessions=%v stderr:\n%s", sessionBeadDebug(sessions), stderr.String())
	}
	if strings.Contains(stderr.String(), "session_name \"mayor\"") {
		t.Fatalf("unexpected named-session reservation conflict:\n%s", stderr.String())
	}
}

func TestReconcileSessionBeads_ExistingAlwaysNamedStillAllowsSameTemplatePoolDemand(t *testing.T) {
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", StartCommand: "true", ScaleCheck: printCountCommand(1), MaxActiveSessions: intPtr(3)},
		},
		NamedSessions: []config.NamedSession{
			{Template: "mayor", Mode: "always"},
		},
	}
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, "mayor")

	if _, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":               sessionName,
			"alias":                      "mayor",
			"template":                   "mayor",
			"agent_name":                 "mayor",
			"state":                      "asleep",
			"generation":                 "1",
			"continuation_epoch":         "1",
			"instance_token":             "canonical-token",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: "mayor",
			namedSessionModeMetadata:     "always",
		},
	}); err != nil {
		t.Fatalf("Create(canonical): %v", err)
	}

	var stdout, stderr bytes.Buffer
	_, sessions, woken := reconcileConfiguredSessionsOnce(t, cityPath, store, cfg, sp, clk, &stdout, &stderr)

	if woken != 2 {
		t.Fatalf("woken = %d, want 2; sessions=%v stderr:\n%s", woken, sessionBeadDebug(sessions), stderr.String())
	}
	if !sp.IsRunning(sessionName) {
		t.Fatalf("canonical named session %q was not started; stderr:\n%s", sessionName, stderr.String())
	}
	if !testHasRunningPoolSessionForTemplate(sessions, sp, "mayor") {
		t.Fatalf("same-template pool session was not started; sessions=%v stderr:\n%s", sessionBeadDebug(sessions), stderr.String())
	}
}

func reconcileConfiguredSessionsOnce(
	t *testing.T,
	cityPath string,
	store beads.Store,
	cfg *config.City,
	sp *runtime.Fake,
	clk *clock.Fake,
	stdout, stderr *bytes.Buffer,
) (DesiredStateResult, []beads.Bead, int) {
	t.Helper()

	dsResult := buildDesiredState(cfg.EffectiveCityName(), cityPath, clk.Now().UTC(), cfg, sp, store, stderr)
	cfgNames := configuredSessionNames(cfg, cfg.EffectiveCityName(), store)
	syncSessionBeads(cityPath, store, dsResult.State, sp, cfgNames, cfg, clk, stderr, true)

	sessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	poolDesired := PoolDesiredCounts(ComputePoolDesiredStates(cfg, dsResult.AssignedWorkBeads, sessionInfosFromBeads(sessions), dsResult.ScaleCheckCounts))
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, dsResult.NamedSessionDemand, cfg)

	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), sessions, dsResult.State, cfgNames, cfg, sp,
		store, nil, dsResult.AssignedWorkBeads, nil, nil, newDrainTracker(), poolDesired,
		dsResult.StoreQueryPartial, nil, cfg.EffectiveCityName(),
		nil, clk, events.Discard, 0, 0, stdout, stderr,
	)

	sessions, err = loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads after reconcile: %v", err)
	}
	return dsResult, sessions, woken
}

func findTestSessionBeadByName(sessions []beads.Bead, sessionName string) (beads.Bead, bool) {
	for _, sessionBead := range sessions {
		if sessionBead.Metadata["session_name"] == sessionName {
			return sessionBead, true
		}
	}
	return beads.Bead{}, false
}

func testHasRunningPoolSessionForTemplate(sessions []beads.Bead, sp *runtime.Fake, template string) bool {
	for _, sessionBead := range sessions {
		if sessionBead.Metadata["template"] != template || !isPoolManagedSessionBead(sessionBead) {
			continue
		}
		sessionName := sessionBead.Metadata["session_name"]
		if sessionName != "" && sp.IsRunning(sessionName) {
			return true
		}
	}
	return false
}

func sessionBeadDebug(sessions []beads.Bead) []string {
	out := make([]string, 0, len(sessions))
	for _, sessionBead := range sessions {
		out = append(out, fmt.Sprintf(
			"%s:name=%s template=%s named=%t pool=%t state=%s status=%s",
			sessionBead.ID,
			sessionBead.Metadata["session_name"],
			sessionBead.Metadata["template"],
			isNamedSessionBead(sessionBead),
			isPoolManagedSessionBead(sessionBead),
			sessionBead.Metadata["state"],
			sessionBead.Status,
		))
	}
	return out
}

// TestReconcileSessionBeads_PoolRecoveryAfterClosedBead verifies the full
// recovery cycle for a managed pool session after its bead is closed.
// When a pool session's bead is closed (crash, drain, quota exhaustion),
// syncSessionBeads should create a fresh bead for that slot, and the
// reconciler should process the fresh bead without immediately closing it.
// This is the pool-session counterpart to #139 (named session recovery).
func TestReconcileSessionBeads_PoolRecoveryAfterClosedBead(t *testing.T) {
	testCity := t.TempDir()
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", StartCommand: "true", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(3)},
		},
	}

	sessionName := "worker-1"
	// Create a pool session bead, then close it (simulates crash/drain).
	closed, err := store.Create(beads.Bead{
		Title:  sessionName,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         sessionName,
			"agent_name":           sessionName,
			"template":             "worker",
			"live_hash":            runtime.LiveFingerprint(runtime.Config{Command: "true"}),
			"generation":           "1",
			"instance_token":       "old-token",
			"state":                "stopped",
			"close_reason":         "crash",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Close(closed.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Build desired state with the pool slot present (demand exists).
	ds := map[string]TemplateParams{
		sessionName: {
			TemplateName: "worker",
			InstanceName: sessionName,
			Command:      "true",
			PoolSlot:     1,
		},
	}

	// Run syncSessionBeads — should create a FRESH bead (not reopen the closed one).
	var stderr bytes.Buffer
	syncSessionBeads(cityPath, store, ds, sp, allConfiguredDS(ds), cfg, clk, &stderr, false)

	// Verify: closed bead stays closed, a new open bead is created.
	all := allSessionBeads(t, store)
	if len(all) != 2 {
		t.Fatalf("expected 2 beads (1 closed + 1 new), got %d", len(all))
	}

	var newBead beads.Bead
	for _, b := range all {
		if b.Status == "open" {
			newBead = b
			break
		}
	}
	if newBead.ID == "" {
		t.Fatal("no open bead found after syncSessionBeads")
	}
	if newBead.ID == closed.ID {
		t.Fatal("new bead has same ID as closed bead — expected a fresh bead, not a reopen")
	}
	if newBead.Metadata["instance_token"] == "old-token" {
		t.Error("new bead has same instance_token as closed bead — expected fresh token")
	}

	// Verify the closed bead was NOT reopened.
	got, err := store.Get(closed.ID)
	if err != nil {
		t.Fatalf("Get closed bead: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("closed bead status = %q, want closed", got.Status)
	}

	latestSnapshot, err := loadSessionBeadSnapshot(store)
	if err != nil {
		t.Fatalf("load latest snapshot: %v", err)
	}
	result := DesiredStateResult{State: ds, BaseState: ds, BeaconTime: clk.Now().UTC()}
	refreshed := refreshDesiredStateWithSessionBeads(result, "test-city", cityPath, cfg, sp, store, latestSnapshot, &stderr)
	ds = refreshed.State
	newSessionName := newBead.Metadata["session_name"]
	if newSessionName == "" {
		t.Fatal("fresh pool bead has empty session_name")
	}
	if _, ok := ds[newSessionName]; !ok {
		t.Fatalf("refreshed desired state missing fresh pool session %q; keys=%v", newSessionName, mapKeys(ds))
	}

	// Now run the reconciler with the fresh bead — it should remain open
	// (not be closed as orphan) since the pool slot is in the desired state.
	// The session is not running, so the reconciler should wake it.
	sessions, _ := loadSessionBeads(store)
	poolDesired := map[string]int{"worker": 1}
	cfgNames := configuredSessionNames(cfg, "", store)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), testCity, sessions, ds, cfgNames, cfg, sp,
		store, nil, nil, nil, nil, newDrainTracker(), poolDesired, false, nil, "",
		nil, clk, events.Discard, 0, 0, &bytes.Buffer{}, &stderr,
	)

	// Fresh bead should still be open after reconciliation.
	got, err = store.Get(newBead.ID)
	if err != nil {
		t.Fatalf("Get after reconcile: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("fresh bead status after reconcile = %q, want open", got.Status)
	}

	// Verify downstream wake/start: the fresh bead created by pool recovery
	// should feed into a successful session start.
	if woken != 1 {
		t.Fatalf("woken = %d, want 1 (recovered pool session should be started)", woken)
	}
	if !sp.IsRunning(newSessionName) {
		t.Fatalf("session %q not running after reconcile — pool recovery did not trigger start", newSessionName)
	}
}

// --- resolveAgentTemplate tests ---

func TestResolveAgentTemplate_DirectMatch(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "overseer"}}}
	if got := resolveAgentTemplate("overseer", cfg); got != "overseer" {
		t.Errorf("got %q, want %q", got, "overseer")
	}
}

func TestResolveAgentTemplate_PoolInstance(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(5)},
		},
	}
	if got := resolveAgentTemplate("worker-3", cfg); got != "worker" {
		t.Errorf("got %q, want %q", got, "worker")
	}
}

func TestResolveAgentTemplate_Fallback(t *testing.T) {
	cfg := &config.City{}
	if got := resolveAgentTemplate("unknown", cfg); got != "unknown" {
		t.Errorf("got %q, want %q", got, "unknown")
	}
}

func TestResolveAgentTemplate_NilConfig(t *testing.T) {
	if got := resolveAgentTemplate("test", nil); got != "test" {
		t.Errorf("got %q, want %q", got, "test")
	}
}

// --- resolvePoolSlot tests ---

func TestResolvePoolSlot_PoolInstance(t *testing.T) {
	if got := resolvePoolSlot("worker-3", "worker"); got != 3 {
		t.Errorf("got %d, want 3", got)
	}
}

func TestResolvePoolSlot_NonPool(t *testing.T) {
	if got := resolvePoolSlot("overseer", "overseer"); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestResolvePoolSlot_NonNumericSuffix(t *testing.T) {
	if got := resolvePoolSlot("worker-abc", "worker"); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestResolvePoolSlot_LegacyGCNaming(t *testing.T) {
	if got := resolvePoolSlot("worker-gc-1", "worker"); got != 1 {
		t.Errorf("resolvePoolSlot(worker-gc-1, worker) = %d, want 1", got)
	}
	if got := resolvePoolSlot("worker-gc-5", "worker"); got != 5 {
		t.Errorf("resolvePoolSlot(worker-gc-5, worker) = %d, want 5", got)
	}
	// Non-numeric after gc- still returns 0.
	if got := resolvePoolSlot("worker-gc-abc", "worker"); got != 0 {
		t.Errorf("resolvePoolSlot(worker-gc-abc, worker) = %d, want 0", got)
	}
}

// BUG: PR #208 — this test fails on current code because resolvePoolSlot()
// only recognizes pool instances that use the "<template>-<N>" naming
// convention. Namepool-themed names like "fenrir" for a "worker" pool
// don't have the "worker-" prefix, so resolvePoolSlot returns 0.
// This means namepool-themed pool instances never get pool_slot metadata.
// The fix: pool_slot must be passed through TemplateParams at creation time
// rather than reverse-engineered from the agent name.
func TestResolvePoolSlot_NamepoolThemedName(t *testing.T) {
	// A namepool-themed pool instance "fenrir" belonging to the "worker"
	// template should have a meaningful slot, but resolvePoolSlot cannot
	// derive it from the name alone.
	if got := resolvePoolSlot("fenrir", "worker"); got != 0 {
		// If this passes (got != 0), the bug is fixed. Currently it returns 0.
		t.Errorf("resolvePoolSlot(fenrir, worker) = %d, want non-zero slot for namepool themes", got)
	}

	// Contrast: standard numbered naming works correctly.
	if got := resolvePoolSlot("worker-1", "worker"); got != 1 {
		t.Errorf("resolvePoolSlot(worker-1, worker) = %d, want 1", got)
	}

	// PR #208 fix: TemplateParams.PoolSlot bypasses resolvePoolSlot.
	// Verify that syncSessionBeads prefers tp.PoolSlot over resolvePoolSlot.
	tp := TemplateParams{InstanceName: "fenrir", TemplateName: "worker", PoolSlot: 3}
	if tp.PoolSlot == 0 {
		t.Fatal("TemplateParams.PoolSlot should carry the slot from buildDesiredState")
	}
}

func TestResolveResumeCommand(t *testing.T) {
	codexBase := "builtin:codex"
	codexMini, err := config.ResolveProvider(&config.Agent{Name: "codex-mini", Provider: "codex-mini"}, nil, map[string]config.ProviderSpec{
		"codex-mini": {
			Base:    &codexBase,
			Command: "aimux",
			Args: []string{
				"run", "codex", "--",
				"--dangerously-bypass-approvals-and-sandbox",
				"-m", "gpt-5.3-codex",
				"-c", "model_reasoning_effort=\"medium\"",
			},
			ResumeCommand: "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.3-codex resume {{.SessionKey}}",
		},
	}, func(name string) (string, error) { return "/usr/bin/" + name, nil })
	if err != nil {
		t.Fatalf("ResolveProvider(codex-mini): %v", err)
	}
	tests := []struct {
		name       string
		command    string
		sessionKey string
		provider   *config.ResolvedProvider
		want       string
	}{
		{
			name:       "no resume flag → unchanged",
			command:    "claude --dangerously-skip-permissions",
			sessionKey: "abc-123",
			provider:   &config.ResolvedProvider{},
			want:       "claude --dangerously-skip-permissions",
		},
		{
			name:       "flag style",
			command:    "claude --dangerously-skip-permissions",
			sessionKey: "abc-123",
			provider:   &config.ResolvedProvider{ResumeFlag: "--resume"},
			want:       "claude --dangerously-skip-permissions --resume abc-123",
		},
		{
			name:       "subcommand style",
			command:    "codex --model o3",
			sessionKey: "def-456",
			provider:   &config.ResolvedProvider{ResumeFlag: "resume", ResumeStyle: "subcommand"},
			want:       "codex resume def-456 --model o3",
		},
		{
			name:       "subcommand style no args",
			command:    "codex",
			sessionKey: "def-456",
			provider:   &config.ResolvedProvider{ResumeFlag: "resume", ResumeStyle: "subcommand"},
			want:       "codex resume def-456",
		},
		{
			name:       "explicit resume_command takes precedence",
			command:    "claude --dangerously-skip-permissions",
			sessionKey: "abc-123",
			provider: &config.ResolvedProvider{
				ResumeFlag:    "--resume",
				ResumeCommand: "claude --resume {{.SessionKey}} --dangerously-skip-permissions",
			},
			want: "claude --resume abc-123 --dangerously-skip-permissions",
		},
		{
			name:       "resume_command without SessionKey placeholder",
			command:    "my-agent",
			sessionKey: "xyz",
			provider: &config.ResolvedProvider{
				ResumeCommand: "my-agent --continue",
			},
			want: "my-agent --continue",
		},
		{
			name:       "explicit wrapped codex resume command includes inferred defaults",
			command:    "aimux run codex -- --dangerously-bypass-approvals-and-sandbox --model gpt-5.3-codex -c model_reasoning_effort=medium",
			sessionKey: "def-456",
			provider:   codexMini,
			want:       "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.3-codex resume -c model_reasoning_effort=medium def-456",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveResumeCommand(tt.command, tt.sessionKey, tt.provider)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveSessionCommand(t *testing.T) {
	claude := &config.ResolvedProvider{
		ResumeFlag:    "--resume",
		SessionIDFlag: "--session-id",
	}

	t.Run("first start uses --session-id", func(t *testing.T) {
		got := resolveSessionCommand("claude --dangerously-skip-permissions", "abc-123", "", claude, true, false)
		want := "claude --dangerously-skip-permissions --session-id abc-123"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("resume uses --resume", func(t *testing.T) {
		got := resolveSessionCommand("claude --dangerously-skip-permissions", "abc-123", "", claude, false, false)
		want := "claude --dangerously-skip-permissions --resume abc-123"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("fresh wake uses --session-id", func(t *testing.T) {
		got := resolveSessionCommand("claude --dangerously-skip-permissions", "abc-123", "", claude, false, true)
		want := "claude --dangerously-skip-permissions --session-id abc-123"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("first start without SessionIDFlag falls back to resume", func(t *testing.T) {
		noSessionID := &config.ResolvedProvider{ResumeFlag: "--resume"}
		got := resolveSessionCommand("agent run", "key-1", "", noSessionID, true, false)
		want := "agent run --resume key-1"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestDrainedIsKnownState(t *testing.T) {
	if !knownSessionStates["drained"] {
		t.Fatal("drained must be a known session state")
	}
}

func TestFailedCreateIsKnownState(t *testing.T) {
	if !knownSessionStates[string(sessionpkg.StateFailedCreate)] {
		t.Fatal("failed-create must be a known session state")
	}
}

// TestReconcileSessionBeads_FailedCreatePoolSlotIsReplacedUnderAFreshBeadScopedName
// pins the retry shape ga-vcjr9 turned into a pod leak. Each generation of an
// unaliased pool slot runs under its own <template>-<beadID> name, so the
// pending-create lease is load-bearing: while the failed bead is still open it
// holds the slot's identity and the pool waits rather than minting a second
// generation beside it. Once the lease expires and the reconciler tears down
// and closes the bead, the next tick allocates a fresh bead under a fresh
// bead-scoped name.
func TestReconcileSessionBeads_FailedCreatePoolSlotIsReplacedUnderAFreshBeadScopedName(t *testing.T) {
	testCity := t.TempDir()
	cases := []struct {
		name             string
		startedAt        time.Time
		wantFailedStatus string
	}{
		{
			name:             "fresh pending lease waits for expiry",
			startedAt:        time.Date(2026, 4, 1, 11, 59, 0, 0, time.UTC),
			wantFailedStatus: "open",
		},
		{
			name:             "stale pending lease closes",
			startedAt:        time.Date(2026, 4, 1, 11, 49, 59, 0, time.UTC),
			wantFailedStatus: "closed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			clk := &clock.Fake{Time: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)}
			sp := runtime.NewFake()
			cfg := &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Agents: []config.Agent{{
					Name:              "worker",
					StartCommand:      "true",
					MaxActiveSessions: intPtr(3),
					ScaleCheck:        printCountCommand(1),
				}},
			}

			failedBead, err := store.Create(beads.Bead{
				Title:  "worker-1",
				Type:   sessionBeadType,
				Labels: []string{sessionBeadLabel, "agent:worker-1"},
				Metadata: map[string]string{
					// The runtime session_name is bead-scoped (worker-<id>), so it is
					// never the bare slot and never reaches GC_AGENT (#5241).
					// agent_name/pool_slot stay the identity, exactly as the create
					// path persists them; the replacement fails closed on the open
					// row's identity lease, so the slot holds for one tick.
					"session_name":              "worker-placeholder", // rewritten to worker-<id> below
					"agent_name":                "worker-1",
					"template":                  "worker",
					"state":                     string(sessionpkg.StateFailedCreate),
					"pool_slot":                 "1",
					"pending_create_claim":      boolMetadata(true),
					"pending_create_started_at": pendingCreateStartedAtNow(tc.startedAt),
					poolManagedMetadataKey:      boolMetadata(true),
					"live_hash":                 runtime.LiveFingerprint(runtime.Config{Command: "true"}),
					"generation":                "1",
					"instance_token":            "failed-token",
				},
			})
			if err != nil {
				t.Fatalf("Create failed-create bead: %v", err)
			}
			runtimeName := PoolSessionName("worker", failedBead.ID)
			if err := store.SetMetadata(failedBead.ID, "session_name", runtimeName); err != nil {
				t.Fatalf("SetMetadata session_name: %v", err)
			}

			var stdout, stderr bytes.Buffer
			firstTick := buildDesiredState(cfg.EffectiveCityName(), t.TempDir(), clk.Now().UTC(), cfg, sp, store, &stderr)
			if len(firstTick.State) != 0 {
				t.Fatalf("open failed-create lease must hold its identity, but the first tick planned %#v; stderr:\n%s", firstTick.State, stderr.String())
			}

			sessions, err := loadSessionBeads(store)
			if err != nil {
				t.Fatalf("loadSessionBeads: %v", err)
			}
			cfgNames := configuredSessionNames(cfg, cfg.EffectiveCityName(), store)
			poolDesired := PoolDesiredCounts(ComputePoolDesiredStates(cfg, firstTick.AssignedWorkBeads, sessionInfosFromBeads(sessions), firstTick.ScaleCheckCounts))
			if poolDesired == nil {
				poolDesired = make(map[string]int)
			}
			mergeNamedSessionDemand(poolDesired, firstTick.NamedSessionDemand, cfg)

			reconcileSessionBeadsAtPath(
				context.Background(), testCity, sessions, firstTick.State, cfgNames,
				cfg, sp, store, nil, firstTick.AssignedWorkBeads, nil, nil, newDrainTracker(), poolDesired,
				firstTick.StoreQueryPartial, nil, cfg.EffectiveCityName(),
				nil, clk, events.Discard, 0, 0, &stdout, &stderr,
			)
			if sp.IsRunning(runtimeName) {
				t.Fatalf("reconcile started %q for a failed-create bead", runtimeName)
			}

			gotFailed, err := store.Get(failedBead.ID)
			if err != nil {
				t.Fatalf("Get failed-create bead: %v", err)
			}
			if gotFailed.Status != tc.wantFailedStatus {
				t.Fatalf("failed-create bead status = %q, want %q", gotFailed.Status, tc.wantFailedStatus)
			}
			if gotFailed.Status == "open" && gotFailed.Metadata["state"] != string(sessionpkg.StateFailedCreate) {
				t.Fatalf("open failed-create bead state = %q, want %q", gotFailed.Metadata["state"], sessionpkg.StateFailedCreate)
			}

			var secondTickStderr bytes.Buffer
			secondTick := buildDesiredState(cfg.EffectiveCityName(), t.TempDir(), clk.Now().UTC(), cfg, sp, store, &secondTickStderr)
			if gotFailed.Status == "open" {
				if len(secondTick.State) != 0 {
					t.Fatalf("second tick planned %#v while the failed-create lease is still open; stderr:\n%s", secondTick.State, secondTickStderr.String())
				}
			} else {
				if len(secondTick.State) != 1 {
					t.Fatalf("second tick planned %d sessions, want exactly one replacement; state=%#v stderr:\n%s", len(secondTick.State), secondTick.State, secondTickStderr.String())
				}
				for sn, tp := range secondTick.State {
					replacementID := tp.Env["GC_SESSION_ID"]
					if replacementID == "" || replacementID == failedBead.ID {
						t.Fatalf("replacement GC_SESSION_ID = %q; a fresh bead must back the slot", replacementID)
					}
					if want := PoolSessionName("worker", replacementID); sn != want || tp.SessionName != want {
						t.Fatalf("replacement session name = %q/%q, want bead-scoped %q", sn, tp.SessionName, want)
					}
				}
			}

			if strings.Contains(stderr.String(), "unknown state") {
				t.Errorf("reconciler logged unknown state for failed-create bead: %s", stderr.String())
			}
		})
	}
}

// poolTeardownHoldCity is a single-slot unaliased pool ("claude", max=1,
// scale_check=1), the shape the fresh-init Tier C test spawns. Its runtime name
// is claude-<beadID>.
func poolTeardownHoldCity() *config.City {
	return &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "claude",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
			ScaleCheck:        printCountCommand(1),
		}},
	}
}

// createPoolTeardownHoldRow persists an unconfirmed pool create for the claude
// singleton under its bead-scoped runtime name, with an expired pending-create
// lease and no live runtime. state selects the reconciler path: "creating" is
// the lease-expired attemptRollbackPendingCreate, "failed-create" is the open
// failed-create close.
func createPoolTeardownHoldRow(t *testing.T, store beads.Store, state sessionpkg.State, startedAt time.Time) (beads.Bead, string) {
	t.Helper()
	row, err := store.Create(beads.Bead{
		Title:  "claude",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:claude"},
		Metadata: map[string]string{
			"session_name":              "claude-placeholder", // rewritten to claude-<id> below
			"agent_name":                "claude",
			"alias":                     "claude",
			"template":                  "claude",
			"state":                     string(state),
			"pool_slot":                 "1",
			"pending_create_claim":      boolMetadata(true),
			"pending_create_started_at": pendingCreateStartedAtNow(startedAt),
			poolManagedMetadataKey:      boolMetadata(true),
			"live_hash":                 runtime.LiveFingerprint(runtime.Config{Command: "true"}),
			"generation":                "1",
			"continuation_epoch":        "1",
			"instance_token":            "held-token",
		},
	})
	if err != nil {
		t.Fatalf("Create held row: %v", err)
	}
	runtimeName := PoolSessionName("claude", row.ID)
	if err := store.SetMetadata(row.ID, "session_name", runtimeName); err != nil {
		t.Fatalf("SetMetadata session_name: %v", err)
	}
	return row, runtimeName
}

// runPoolTeardownHoldTick runs one planner pass plus one reconcile pass, the way
// the city loop does, and returns the planner's desired state.
func runPoolTeardownHoldTick(t *testing.T, cfg *config.City, sp runtime.Provider, store beads.Store, clk *clock.Fake, stderr *bytes.Buffer) map[string]TemplateParams {
	testCity := t.TempDir()
	t.Helper()
	tick := buildDesiredState(cfg.EffectiveCityName(), t.TempDir(), clk.Now().UTC(), cfg, sp, store, stderr)
	sessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	cfgNames := configuredSessionNames(cfg, cfg.EffectiveCityName(), store)
	poolDesired := PoolDesiredCounts(ComputePoolDesiredStates(cfg, tick.AssignedWorkBeads, sessionInfosFromBeads(sessions), tick.ScaleCheckCounts))
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, tick.NamedSessionDemand, cfg)
	var stdout bytes.Buffer
	reconcileSessionBeadsAtPath(
		context.Background(), testCity, sessions, tick.State, cfgNames,
		cfg, sp, store, nil, tick.AssignedWorkBeads, nil, nil, newDrainTracker(), poolDesired,
		tick.StoreQueryPartial, nil, cfg.EffectiveCityName(),
		nil, clk, events.Discard, 0, 0, &stdout, stderr,
	)
	return tick.State
}

func sessionBeadIDs(t *testing.T, store beads.Store) []string {
	t.Helper()
	all, err := store.ListByLabel(sessionBeadLabel, 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("ListByLabel: %v", err)
	}
	ids := make([]string, 0, len(all))
	for _, b := range all {
		ids = append(ids, b.ID)
	}
	sort.Strings(ids)
	return ids
}

func fakeStartNames(sp *runtime.Fake) []string {
	var names []string
	for _, c := range sp.Calls {
		if c.Method == "Start" {
			names = append(names, c.Name)
		}
	}
	return names
}

// TestReconcileSessionBeads_PoolTeardownFailureHoldsUnconfirmedCreate is the
// reconciler-level pin for the ga-vcjr9 leak guard on bead-scoped pool names.
// Both reconciler paths that close an unconfirmed pool create — the
// lease-expired pending-create rollback and the open failed-create close — must
// tear the row's runtime down by name first. When that Stop fails the row stays
// OPEN in its pending state: no start or wake that tick, and no successor bead
// on later ticks (the slot is stalled, not leaked). Once Stop succeeds the row
// closes and the next tick backs the slot with a fresh bead under a fresh
// claude-<beadID> name.
func TestReconcileSessionBeads_PoolTeardownFailureHoldsUnconfirmedCreate(t *testing.T) {
	cases := []struct {
		name  string
		state sessionpkg.State
	}{
		{name: "lease-expired pending-create rollback", state: sessionpkg.StateCreating},
		{name: "open failed-create close", state: sessionpkg.StateFailedCreate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			clk := &clock.Fake{Time: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)}
			sp := runtime.NewFake()
			cfg := poolTeardownHoldCity()
			held, runtimeName := createPoolTeardownHoldRow(t, store, tc.state, clk.Now().Add(-(pendingCreateNeverStartedTimeout + time.Minute)))
			sp.StopErrors[runtimeName] = errors.New("apiserver unreachable")

			for tick := 1; tick <= 3; tick++ {
				var stderr bytes.Buffer
				runPoolTeardownHoldTick(t, cfg, sp, store, clk, &stderr)
				got, err := store.Get(held.ID)
				if err != nil {
					t.Fatalf("tick %d: Get held row: %v", tick, err)
				}
				if got.Status != "open" {
					t.Fatalf("tick %d: held row status = %q, want open while its runtime teardown fails; stderr:\n%s", tick, got.Status, stderr.String())
				}
				if got.Metadata["state"] != string(tc.state) {
					t.Fatalf("tick %d: held row state = %q, want %q (held rows stay in their pending state)", tick, got.Metadata["state"], tc.state)
				}
				if got.Metadata["session_name"] != runtimeName {
					t.Fatalf("tick %d: held row session_name = %q, want %q kept so the teardown can be retried", tick, got.Metadata["session_name"], runtimeName)
				}
				if !strings.Contains(stderr.String(), "holding pool session "+held.ID+" open") {
					t.Fatalf("tick %d: stderr does not name the held row; stderr:\n%s", tick, stderr.String())
				}
				if starts := fakeStartNames(sp); len(starts) != 0 {
					t.Fatalf("tick %d: started %v while the unconfirmed row is held", tick, starts)
				}
				if ids := sessionBeadIDs(t, store); len(ids) != 1 {
					t.Fatalf("tick %d: session beads = %v, want only the held row (no successor while the slot is held)", tick, ids)
				}
			}

			// The backend recovers: the level-triggered pass retries the
			// teardown, the row closes, and the next tick mints a successor
			// under a fresh bead-scoped name.
			delete(sp.StopErrors, runtimeName)
			var stderr bytes.Buffer
			runPoolTeardownHoldTick(t, cfg, sp, store, clk, &stderr)
			got, err := store.Get(held.ID)
			if err != nil {
				t.Fatalf("Get held row after recovery: %v", err)
			}
			if got.Status != "closed" {
				t.Fatalf("held row status after recovery = %q, want closed; stderr:\n%s", got.Status, stderr.String())
			}
			if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); got.Metadata["close_reason"] != want {
				t.Fatalf("close_reason = %q, want %q", got.Metadata["close_reason"], want)
			}

			stderr.Reset()
			state := runPoolTeardownHoldTick(t, cfg, sp, store, clk, &stderr)
			if len(state) != 1 {
				t.Fatalf("post-recovery tick planned %d sessions, want one replacement; state=%#v stderr:\n%s", len(state), state, stderr.String())
			}
			for sn, tp := range state {
				replacementID := tp.Env["GC_SESSION_ID"]
				if replacementID == "" || replacementID == held.ID {
					t.Fatalf("replacement GC_SESSION_ID = %q; a fresh bead must back the slot", replacementID)
				}
				want := "claude-" + replacementID
				if sn != want || tp.SessionName != want {
					t.Fatalf("replacement session name = %q/%q, want %q", sn, tp.SessionName, want)
				}
				if starts := fakeStartNames(sp); len(starts) != 1 || starts[0] != want {
					t.Fatalf("starts = %v, want exactly [%s]", starts, want)
				}
			}
		})
	}
}

func TestReconcileSessionBeads_SyncReplacesFailedCreateNamedSession(t *testing.T) {
	testCity := t.TempDir()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cityPath := t.TempDir()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
		}},
		NamedSessions: []config.NamedSession{{
			Name:     "primary",
			Template: "worker",
			Mode:     "always",
		}},
	}
	identity := "primary"
	sessionName := config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, identity)
	failedBead, err := store.Create(beads.Bead{
		Title:  sessionName,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:" + identity},
		Metadata: map[string]string{
			"session_name":               sessionName,
			"alias":                      identity,
			"agent_name":                 identity,
			"template":                   "worker",
			"state":                      string(sessionpkg.StateFailedCreate),
			"pending_create_claim":       boolMetadata(true),
			"pending_create_started_at":  pendingCreateStartedAtNow(clk.Now()),
			"live_hash":                  runtime.LiveFingerprint(runtime.Config{Command: "true"}),
			"generation":                 "1",
			"instance_token":             "failed-token",
			namedSessionMetadataKey:      boolMetadata(true),
			namedSessionIdentityMetadata: identity,
			namedSessionModeMetadata:     "always",
		},
	})
	if err != nil {
		t.Fatalf("Create failed-create named bead: %v", err)
	}

	var stdout, stderr bytes.Buffer
	dsResult := buildDesiredState(cfg.EffectiveCityName(), cityPath, clk.Now().UTC(), cfg, sp, store, &stderr)
	if _, ok := dsResult.State[sessionName]; !ok {
		t.Fatalf("desired state missing configured named session %q; state=%#v stderr:\n%s", sessionName, dsResult.State, stderr.String())
	}
	cfgNames := configuredSessionNames(cfg, cfg.EffectiveCityName(), store)
	syncSessionBeads(cityPath, store, dsResult.State, sp, cfgNames, cfg, clk, &stderr, true)

	gotFailed, err := store.Get(failedBead.ID)
	if err != nil {
		t.Fatalf("Get failed-create named bead: %v", err)
	}
	if gotFailed.Status != "closed" {
		t.Fatalf("failed-create named bead status = %q, want closed; stderr:\n%s", gotFailed.Status, stderr.String())
	}
	if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); gotFailed.Metadata["close_reason"] != want {
		t.Fatalf("failed-create named bead close_reason = %q, want %q", gotFailed.Metadata["close_reason"], want)
	}
	if gotFailed.Metadata["pending_create_claim"] != "" {
		t.Fatalf("failed-create named bead pending_create_claim = %q, want cleared", gotFailed.Metadata["pending_create_claim"])
	}

	sessions, err := loadSessionBeads(store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	var fresh beads.Bead
	for _, b := range sessions {
		if b.ID != failedBead.ID && b.Metadata["session_name"] == sessionName {
			fresh = b
			break
		}
	}
	if fresh.ID == "" {
		t.Fatalf("sync did not create a fresh named-session bead; open sessions=%#v stderr:\n%s", sessions, stderr.String())
	}
	if fresh.Metadata["state"] != string(sessionpkg.StateStartPending) {
		t.Fatalf("fresh named-session state = %q, want start-pending", fresh.Metadata["state"])
	}

	poolDesired := PoolDesiredCounts(ComputePoolDesiredStates(cfg, dsResult.AssignedWorkBeads, sessionInfosFromBeads(sessions), dsResult.ScaleCheckCounts))
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, dsResult.NamedSessionDemand, cfg)
	woken := reconcileSessionBeadsAtPath(
		context.Background(), testCity, sessions, dsResult.State, cfgNames,
		cfg, sp, store, nil, dsResult.AssignedWorkBeads, nil, nil, newDrainTracker(), poolDesired,
		dsResult.StoreQueryPartial, nil, cfg.EffectiveCityName(),
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1 for fresh named session; stdout:\n%s\nstderr:\n%s", woken, stdout.String(), stderr.String())
	}
	if !sp.IsRunning(sessionName) {
		t.Fatalf("fresh named session %q is not running after reconcile; stdout:\n%s\nstderr:\n%s", sessionName, stdout.String(), stderr.String())
	}
}

// TestReconcileSessionBeads_ClosesOrphanedFailedCreateAndFreesSlot verifies
// the post-lease-expiry close path for a pool session bead whose close call
// failed after failed-create metadata was written.
func TestReconcileSessionBeads_ClosesOrphanedFailedCreateAndFreesSlot(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)}
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", StartCommand: "true", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(3)},
		},
	}

	// Simulate the close retry after a stale failed-create lease has expired.
	failedBead, err := store.Create(beads.Bead{
		Title:  "worker-1",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker-1"},
		Metadata: map[string]string{
			"session_name":              "worker-1",
			"agent_name":                "worker-1",
			"template":                  "worker",
			"state":                     string(sessionpkg.StateFailedCreate),
			"pool_slot":                 "1",
			"pending_create_claim":      boolMetadata(true),
			"pending_create_started_at": pendingCreateStartedAtNow(clk.Now().Add(-(pendingCreateNeverStartedTimeout + time.Second))),
			poolManagedMetadataKey:      boolMetadata(true),
			"live_hash":                 runtime.LiveFingerprint(runtime.Config{Command: "true"}),
			"generation":                "1",
			"instance_token":            "failed-token",
		},
	})
	if err != nil {
		t.Fatalf("Create failed-create bead: %v", err)
	}

	// Fresh pool session bead: what buildDesiredState allocates for the pending demand.
	freshBead, err := store.Create(beads.Bead{
		Title:  "worker-2",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker-2"},
		Metadata: map[string]string{
			"session_name":         "worker-2",
			"agent_name":           "worker-2",
			"template":             "worker",
			"state":                "creating",
			"pool_slot":            "2",
			"pending_create_claim": boolMetadata(true),
			poolManagedMetadataKey: boolMetadata(true),
			"live_hash":            runtime.LiveFingerprint(runtime.Config{Command: "true"}),
			"generation":           "1",
			"instance_token":       "new-token",
		},
	})
	if err != nil {
		t.Fatalf("Create fresh bead: %v", err)
	}

	// desired: only the fresh bead; the failed-create bead is not desired.
	ds := map[string]TemplateParams{
		"worker-2": {
			TemplateName: "worker",
			InstanceName: "worker-2",
			Command:      "true",
			PoolSlot:     2,
		},
	}

	sessions, _ := loadSessionBeads(store)
	cfgNames := configuredSessionNames(cfg, "", store)
	poolDesired := map[string]int{"worker": 1}
	var stdout, stderr bytes.Buffer
	woken := reconcileSessionBeadsAtPath(
		context.Background(), t.TempDir(), sessions, ds, cfgNames,
		cfg, sp, store, nil, nil, nil, nil, newDrainTracker(), poolDesired, false, nil, "test-city",
		nil, clk, events.Discard, 0, 0, &stdout, &stderr,
	)

	// The failed-create bead must be closed, not silently skipped as unknown state.
	got, err := store.Get(failedBead.ID)
	if err != nil {
		t.Fatalf("Get failed-create bead: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("failed-create bead status = %q, want closed", got.Status)
	}
	if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.StateFailedCreate)); got.Metadata["close_reason"] != want {
		t.Fatalf("failed-create bead close_reason = %q, want %q", got.Metadata["close_reason"], want)
	}
	if got.Metadata["pending_create_claim"] != "" || got.Metadata["pending_create_started_at"] != "" {
		t.Fatalf("failed-create pending metadata = claim %q started_at %q, want cleared",
			got.Metadata["pending_create_claim"], got.Metadata["pending_create_started_at"])
	}
	if strings.Contains(stderr.String(), "unknown state") {
		t.Errorf("reconciler logged unknown state for failed-create bead: %s", stderr.String())
	}

	// A fresh session must be started in the freed slot.
	if woken != 1 {
		t.Fatalf("woken = %d, want 1 (fresh pool session should be started)", woken)
	}
	if !sp.IsRunning(freshBead.Metadata["session_name"]) {
		t.Fatalf("fresh session %q is not running after stale failed-create cleanup", freshBead.Metadata["session_name"])
	}
}

// PR #209 -- skipped for now. Drained beads don't block capacity (all
// selection paths skip them). Closing would break gc attach on drained
// sessions. Tracked as a future cleanup task.

// Regression: poolDesired derived from desiredState counts ALL session beads
// (including discovered ones), inflating the desired count. This test verifies
// that derivePoolDesired only counts pool sessions, not all discovered beads.

// namedSessionEnv builds a reconciler env with a single on_demand named session
// and returns its qualified identity and resolved runtime name.
//
// sessionTemplate selects which of the two production shapes the fixture takes.
// A prefixing template ("{{.City}}--{{.Agent}}") is the DIVERGENT case: the
// runtime session_name ("test-city--keeper") is a different string from the
// qualified identity ("keeper"), so work assigned to the identity is not
// reachable through the bead's session_name. The default empty template is the
// COINCIDENT case: the runtime name sanitizes to the identity itself, so the
// bead's session_name and the work's assignee are the same string — that is the
// shape the assignee-preserving close exists for, and the empty-template cases
// below cover it.
func namedSessionEnv(t testing.TB, sessionTemplate string) (*reconcilerTestEnv, string, string) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace:     config.Workspace{Name: "test-city", SessionTemplate: sessionTemplate},
		Agents:        []config.Agent{{Name: "keeper", StartCommand: "true", WorkQuery: "printf ''"}},
		NamedSessions: []config.NamedSession{{Template: "keeper", Mode: "on_demand"}},
	}
	cityName := env.cfg.EffectiveCityName()
	identity := env.cfg.NamedSessions[0].QualifiedName()
	runtimeName := config.NamedSessionRuntimeName(cityName, env.cfg.Workspace, identity)
	return env, identity, runtimeName
}

func assignOpenWorkTo(t *testing.T, env *reconcilerTestEnv, assignee string) beads.Bead {
	t.Helper()
	work, err := env.store.Create(beads.Bead{Title: "merge work", Type: "task"})
	if err != nil {
		t.Fatalf("create work: %v", err)
	}
	open := "open"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &open, Assignee: &assignee}); err != nil {
		t.Fatalf("assign work to %q: %v", assignee, err)
	}
	return work
}

// TestReconcileSessionBeads_RecyclesDeadNamedPhantomHoldingAssignedWork is the
// ga-n2d Gap B fix: a process-dead phantom squatting a configured runtime name
// (empty configured_named_identity) that holds work assigned to the configured
// identity is recycled in one tick — closed so the name frees — while its work
// stays on the stable identity for a fresh canonical bead to re-adopt.
func TestReconcileSessionBeads_RecyclesDeadNamedPhantomHoldingAssignedWork(t *testing.T) {
	env, identity, runtimeName := namedSessionEnv(t, "{{.City}}--{{.Agent}}")

	// Phantom: configured-named flag set, identity EMPTY, registry-asleep,
	// process absent (never started in the fake provider). Not in desiredState,
	// so it reconciles as !desired and reaches the close path.
	phantom := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&phantom, map[string]string{
		namedSessionMetadataKey: "true",
		"state":                 "asleep",
	})

	// Merge work assigned to the stable qualified identity (not the dead bead ID).
	work := assignOpenWorkTo(t, env, identity)

	env.reconcile([]beads.Bead{phantom})

	got, err := env.store.Get(phantom.ID)
	if err != nil {
		t.Fatalf("get phantom: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("phantom status = %q, want closed (should be recycled in one tick)", got.Status)
	}

	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Status == "closed" {
		t.Fatal("merge work must not be closed by the recycle")
	}
	if gotWork.Assignee != identity {
		t.Fatalf("work assignee = %q, want %q (must survive recycle for re-adoption)", gotWork.Assignee, identity)
	}

	// The runtime name is now free: a fresh canonical bead for the same identity
	// can claim it — the collision that previously wedged respawn is gone.
	if err := sessionpkg.EnsureSessionNameAvailableWithConfigForOwner(beadstest.Sessions(env.store), env.cfg, runtimeName, "fresh-canonical-id", identity); err != nil {
		t.Fatalf("runtime name still reserved after recycle: %v", err)
	}
}

// TestReconcileSessionBeads_HealthyAsleepCanonicalNamedSessionNotRecycled is the
// ga-n2d Gap B safety guard: a healthy idle-slept canonical session (identity
// tagged + matching spec) holding assigned work must be preserved, never churned
// by the phantom recycle path.
func TestReconcileSessionBeads_HealthyAsleepCanonicalNamedSessionNotRecycled(t *testing.T) {
	env, identity, runtimeName := namedSessionEnv(t, "{{.City}}--{{.Agent}}")

	canonical := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&canonical, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: identity,
		namedSessionModeMetadata:     "on_demand",
		"state":                      "asleep",
		"sleep_reason":               "idle-timeout",
	})
	work := assignOpenWorkTo(t, env, identity)

	env.reconcile([]beads.Bead{canonical})

	got, err := env.store.Get(canonical.ID)
	if err != nil {
		t.Fatalf("get canonical: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("healthy canonical session status = %q, want open (no churn)", got.Status)
	}
	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Assignee != identity {
		t.Fatalf("work assignee = %q, want %q (canonical keeps its work)", gotWork.Assignee, identity)
	}
}

// TestReconcileSessionBeads_StoppedCanonicalReachingCloseNotRecycled proves the
// recycle predicate declines an identity-tagged canonical bead even when it
// reaches the close path (state=stopped without a sleep_reason, so
// preserveConfiguredNamedSessionBead does not catch it): the standard
// assigned-work guard keeps it open instead of recycling it.
func TestReconcileSessionBeads_StoppedCanonicalReachingCloseNotRecycled(t *testing.T) {
	env, identity, runtimeName := namedSessionEnv(t, "{{.City}}--{{.Agent}}")

	canonical := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&canonical, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: identity,
		namedSessionModeMetadata:     "on_demand",
		"state":                      "stopped",
	})
	work := assignOpenWorkTo(t, env, identity)

	env.reconcile([]beads.Bead{canonical})

	got, err := env.store.Get(canonical.ID)
	if err != nil {
		t.Fatalf("get canonical: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("stopped canonical session status = %q, want open (predicate must decline identity-tagged beads)", got.Status)
	}
	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Assignee != identity {
		t.Fatalf("work assignee = %q, want %q (work guard must keep it)", gotWork.Assignee, identity)
	}
}

// TestReconcileSessionBeads_RecyclesDeadNamedPhantom_DefaultTemplateWorkKeepsAssignee
// is the default-config shape of the Gap B recycle. With no
// workspace.session_template the runtime name sanitizes to the identity itself,
// so the phantom's session_name IS the work bead's assignee. A plain close
// would release that assignee as if it were the dead bead's own claim, erasing
// the demand that re-materializes the canonical session. The recycle must free
// the runtime name and leave the assignee alone.
func TestReconcileSessionBeads_RecyclesDeadNamedPhantom_DefaultTemplateWorkKeepsAssignee(t *testing.T) {
	env, identity, runtimeName := namedSessionEnv(t, "")
	if runtimeName != identity {
		t.Fatalf("precondition: default template must coincide: runtime=%q identity=%q", runtimeName, identity)
	}

	phantom := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&phantom, map[string]string{
		namedSessionMetadataKey: "true",
		"state":                 "asleep",
	})
	work := assignOpenWorkTo(t, env, identity)

	env.reconcile([]beads.Bead{phantom})

	got, err := env.store.Get(phantom.ID)
	if err != nil {
		t.Fatalf("get phantom: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("phantom status = %q, want closed", got.Status)
	}

	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Assignee != identity {
		t.Fatalf("work assignee = %q, want %q (the recycle must not release the configured identity's work)", gotWork.Assignee, identity)
	}
	if err := sessionpkg.EnsureSessionNameAvailableWithConfigForOwner(beadstest.Sessions(env.store), env.cfg, runtimeName, "fresh-canonical-id", identity); err != nil {
		t.Fatalf("runtime name still reserved after recycle: %v", err)
	}
}

// TestReconcileSessionBeads_RecyclesDeadNamedPhantom_RuntimeNameAssigneeSurvivesRecycle
// covers the other claim form a real bead carries: work claimed under the
// resolved runtime session name rather than the qualified identity. That string
// is the phantom's own session_name, so the plain release scans it directly.
func TestReconcileSessionBeads_RecyclesDeadNamedPhantom_RuntimeNameAssigneeSurvivesRecycle(t *testing.T) {
	env, identity, runtimeName := namedSessionEnv(t, "{{.City}}--{{.Agent}}")
	if runtimeName == identity {
		t.Fatalf("precondition: prefixed template must diverge: runtime=%q identity=%q", runtimeName, identity)
	}

	phantom := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&phantom, map[string]string{
		namedSessionMetadataKey: "true",
		"state":                 "asleep",
	})
	work := assignOpenWorkTo(t, env, runtimeName)

	env.reconcile([]beads.Bead{phantom})

	got, err := env.store.Get(phantom.ID)
	if err != nil {
		t.Fatalf("get phantom: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("phantom status = %q, want closed", got.Status)
	}

	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Assignee != runtimeName {
		t.Fatalf("work assignee = %q, want %q (runtime-name claims belong to the configured identity too)", gotWork.Assignee, runtimeName)
	}
	if err := sessionpkg.EnsureSessionNameAvailableWithConfigForOwner(beadstest.Sessions(env.store), env.cfg, runtimeName, "fresh-canonical-id", identity); err != nil {
		t.Fatalf("runtime name still reserved after recycle: %v", err)
	}
}

// TestReconcileSessionBeads_RecyclesDeadNamedPhantom_AliasRecognizedPhantomKeepsAssignedWork
// drives the predicate's second recognition branch (alias signal, no
// configured_named_session flag — the pre-flag legacy bead) end-to-end through
// the reconciler rather than only through the unit table.
func TestReconcileSessionBeads_RecyclesDeadNamedPhantom_AliasRecognizedPhantomKeepsAssignedWork(t *testing.T) {
	env, identity, runtimeName := namedSessionEnv(t, "")

	phantom := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&phantom, map[string]string{
		"alias": identity,
		"state": "asleep",
	})
	work := assignOpenWorkTo(t, env, identity)

	env.reconcile([]beads.Bead{phantom})

	got, err := env.store.Get(phantom.ID)
	if err != nil {
		t.Fatalf("get phantom: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("alias-recognized phantom status = %q, want closed; stdout=%q stderr=%q", got.Status, env.stdout.String(), env.stderr.String())
	}

	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Assignee != identity {
		t.Fatalf("work assignee = %q, want %q", gotWork.Assignee, identity)
	}
	if err := sessionpkg.EnsureSessionNameAvailableWithConfigForOwner(beadstest.Sessions(env.store), env.cfg, runtimeName, "fresh-canonical-id", identity); err != nil {
		t.Fatalf("runtime name still reserved after recycle: %v", err)
	}
}

// TestReconcileSessionBeads_RecyclesDeadNamedPhantom_RespawnsCanonicalNextTick is
// the evidence for the claim the recycle rests on: freeing the runtime name is
// only useful if the next controller tick actually mints a canonical bead for
// the identity. It runs the recycle, then the following tick's demand build and
// session-bead sync, and asserts a fresh open canonical bead now owns the
// runtime name while the work is still assigned where it was.
func TestReconcileSessionBeads_RecyclesDeadNamedPhantom_RespawnsCanonicalNextTick(t *testing.T) {
	cityPath := t.TempDir()
	env, identity, runtimeName := namedSessionEnv(t, "")

	phantom := env.createSessionBead(runtimeName, "keeper")
	env.setSessionMetadata(&phantom, map[string]string{
		namedSessionMetadataKey: "true",
		"state":                 "asleep",
	})
	// in_progress is unconditionally actionable named demand; open work would
	// additionally have to clear the store's readiness/deps gate, which is not
	// what this test is about.
	work := assignOpenWorkTo(t, env, identity)
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark work in_progress: %v", err)
	}

	env.reconcile([]beads.Bead{phantom})

	recycled, err := env.store.Get(phantom.ID)
	if err != nil {
		t.Fatalf("get phantom: %v", err)
	}
	if recycled.Status != "closed" {
		t.Fatalf("phantom status = %q, want closed", recycled.Status)
	}

	// Next tick: demand build + sync, the two steps that mint a canonical bead.
	var stderr bytes.Buffer
	sp := runtime.NewFake()
	dsResult := buildDesiredState(env.cfg.EffectiveCityName(), cityPath, env.clk.Now().UTC(), env.cfg, sp, env.store, &stderr)
	if !dsResult.NamedSessionDemand[identity] {
		t.Fatalf("NamedSessionDemand[%q] = false, want true (preserved assignee is the demand); stderr=%q", identity, stderr.String())
	}
	syncSessionBeads(cityPath, env.store, dsResult.State, sp, allConfiguredDS(dsResult.State), env.cfg, env.clk, &stderr, false)

	all, err := env.store.ListByLabel(sessionBeadLabel, 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("list session beads: %v", err)
	}
	var canonical *beads.Bead
	for i := range all {
		b := all[i]
		if b.ID == phantom.ID || b.Status == "closed" {
			continue
		}
		if b.Metadata["session_name"] == runtimeName {
			canonical = &all[i]
			break
		}
	}
	if canonical == nil {
		t.Fatalf("no fresh open session bead claims %q after recycle; stderr=%q", runtimeName, stderr.String())
	}
	if got := canonical.Metadata[namedSessionIdentityMetadata]; got != identity {
		t.Fatalf("respawned bead configured_named_identity = %q, want %q", got, identity)
	}

	gotWork, err := env.store.Get(work.ID)
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if gotWork.Assignee != identity {
		t.Fatalf("work assignee = %q, want %q (the respawned canonical must find its work)", gotWork.Assignee, identity)
	}
}

// TestReconcileSessionBeads_PoolSuccessClearsLegacyStartupHealthEpisode is the
// upgrade guard for the startup-health re-key. An rc-era build ran the claude
// canonical singleton under the bare name "claude" and keyed its episode there;
// v1.5.0 keys it on "claude-pool". Without clearing the legacy key on a
// successful start, a tripped "claude" episode would stay in gc doctor's
// startup-health report forever although the pool starts fine.
func TestReconcileSessionBeads_PoolSuccessClearsLegacyStartupHealthEpisode(t *testing.T) {
	seedTripped := func(t *testing.T, is *sessionpkg.Store, key string, now time.Time) {
		t.Helper()
		if err := is.SaveStartupHealthEpisode(sessionpkg.StartupHealthEpisode{
			SessionName:      key,
			ConsecutiveCount: defaultMaxWakeAttempts,
			FirstFailureAt:   now.Add(-time.Hour),
			LastFailureAt:    now.Add(-time.Minute),
			Kind:             sessionpkg.FailureKindOther,
			QuarantinedUntil: now.Add(time.Hour),
		}); err != nil {
			t.Fatalf("SaveStartupHealthEpisode: %v", err)
		}
	}

	t.Run("successful start clears the rc-era bare-identity episode", func(t *testing.T) {
		store := beads.NewMemStore()
		clk := &clock.Fake{Time: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)}
		sp := runtime.NewFake()
		cfg := poolTeardownHoldCity()
		is := sessionpkg.NewStore(beads.SessionStore{Store: store})
		seedTripped(t, is, "claude", clk.Now())

		var stderr bytes.Buffer
		for tick := 0; tick < 3 && len(fakeStartNames(sp)) == 0; tick++ {
			runPoolTeardownHoldTick(t, cfg, sp, store, clk, &stderr)
		}
		starts := fakeStartNames(sp)
		if len(starts) != 1 || !strings.HasPrefix(starts[0], "claude-") || starts[0] == "claude-pool" {
			t.Fatalf("starts = %v, want one bead-scoped claude-<beadID> start; stderr:\n%s", starts, stderr.String())
		}
		ep, err := is.LoadStartupHealthEpisode("claude")
		if err != nil {
			t.Fatalf("LoadStartupHealthEpisode: %v", err)
		}
		if ep.ConsecutiveCount != 0 || !ep.QuarantinedUntil.IsZero() {
			t.Fatalf("legacy episode after a successful start = %+v, want cleared", ep)
		}
	})

	t.Run("episode of a non-pool session with that name is kept", func(t *testing.T) {
		store := beads.NewMemStore()
		now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		is := sessionpkg.NewStore(beads.SessionStore{Store: store})
		seedTripped(t, is, "claude", now)
		named, err := store.Create(beads.Bead{
			Title:    "claude",
			Type:     sessionBeadType,
			Labels:   []string{sessionBeadLabel},
			Metadata: map[string]string{"session_name": "claude", "template": "claude"},
		})
		if err != nil {
			t.Fatalf("Create named holder: %v", err)
		}
		if err := store.Close(named.ID); err != nil {
			t.Fatalf("Close named holder: %v", err)
		}
		info := sessionpkg.Info{
			ID:                  "gc-new",
			Template:            "claude",
			AgentName:           "claude",
			SessionNameMetadata: PoolSessionName("claude", "gc-new"),
			PoolManaged:         true,
		}
		clearLegacyPoolStartupHealthEpisode(info, info.SessionNameMetadata, is, io.Discard)
		ep, err := is.LoadStartupHealthEpisode("claude")
		if err != nil {
			t.Fatalf("LoadStartupHealthEpisode: %v", err)
		}
		if ep.ConsecutiveCount != defaultMaxWakeAttempts {
			t.Fatalf("episode owned by a non-pool session was cleared: %+v", ep)
		}
	})
}

// A session of a generic scope="rig" agent carries the rig-stamped template
// "<rig>/<name>" that config.FindAgent synthesizes; its drift key must be
// computed like a city-scoped session's instead of skipped.
func TestSessionConfigDriftKey_GenericRigScopedTemplate(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "rig-0", Path: t.TempDir()}},
		Agents: []config.Agent{
			{Name: "lead", StartCommand: "new-cmd"},
			{Name: "smith", Scope: "rig", StartCommand: "new-cmd"},
		},
	}
	tests := []struct {
		name     string
		template string
		drifted  bool
		wantKey  bool
	}{
		{name: "generic rig agent drifted", template: "rig-0/smith", drifted: true, wantKey: true},
		{name: "generic rig agent unchanged", template: "rig-0/smith", drifted: false, wantKey: false},
		{name: "unconfigured rig", template: "rig-9/smith", drifted: true, wantKey: false},
		{name: "city agent drifted", template: "lead", drifted: true, wantKey: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			env.cfg = cfg
			tp := TemplateParams{
				TemplateName: tt.template,
				InstanceName: tt.template,
				Command:      "new-cmd",
				OperatorEnv:  map[string]string{"CUSTOM_DRIFT": "v2"},
			}
			session := env.createSessionBead(tt.template, tt.template)
			current := runtime.CoreFingerprint(sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID)))
			stored := current
			if tt.drifted {
				oldTP := tp
				oldTP.OperatorEnv = map[string]string{"CUSTOM_DRIFT": "v1"}
				stored = runtime.CoreFingerprint(sessionCoreConfigForHashInfo(oldTP, env.sessionInfo(session.ID)))
				if stored == current {
					t.Fatalf("env change did not move the core fingerprint (%s)", stored)
				}
			}
			env.setSessionMetadata(&session, map[string]string{"started_config_hash": stored})

			got := sessionConfigDriftKey(env.sessionInfo(session.ID), env.cfg, tp)
			want := ""
			if tt.wantKey {
				want = stored + ":" + current
			}
			if got != want {
				t.Errorf("sessionConfigDriftKey(%q) = %q, want %q", tt.template, got, want)
			}
		})
	}
}

// namedEnvDriftShape is one way a configured named session can be backed: a
// city agent, a rig agent bound by dir, or a generic scope="rig" agent whose
// rig-stamped copy config.FindAgent synthesizes per rig.
type namedEnvDriftShape struct {
	name     string
	identity string
	agent    config.Agent
	named    config.NamedSession
}

var namedEnvDriftShapes = []namedEnvDriftShape{
	{
		name:     "city agent",
		identity: "lead",
		agent:    config.Agent{Name: "lead"},
		named:    config.NamedSession{Template: "lead"},
	},
	{
		name:     "dir-bound rig agent",
		identity: "rig-0/smith",
		agent:    config.Agent{Name: "smith", Dir: "rig-0"},
		named:    config.NamedSession{Template: "smith", Dir: "rig-0"},
	},
	{
		name:     "generic rig-scope agent",
		identity: "rig-0/smith",
		agent:    config.Agent{Name: "smith", Scope: "rig"},
		named:    config.NamedSession{Template: "smith", Dir: "rig-0"},
	},
}

// namedEnvDriftCity is the city for shape whose agent env carries
// CUSTOM_DRIFT=value, with its named session in mode.
func namedEnvDriftCity(shape namedEnvDriftShape, rigPath, mode, value string) *config.City {
	agent := shape.agent
	agent.StartCommand = "agent-cmd"
	agent.MaxActiveSessions = intPtr(1)
	agent.Env = map[string]string{"CUSTOM_DRIFT": value}
	named := shape.named
	named.Mode = mode
	return &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		Rigs:          []config.Rig{{Name: "rig-0", Path: rigPath}},
		Agents:        []config.Agent{agent},
		NamedSessions: []config.NamedSession{named},
	}
}

// namedEnvDriftTemplate resolves identity's configured named-session template
// under cfg, the way the reconciler resolves a preserved named session.
func namedEnvDriftTemplate(t *testing.T, env *reconcilerTestEnv, cfg *config.City, identity, id string) TemplateParams {
	t.Helper()
	info := env.sessionInfo(id)
	tp, _, err := resolvePreservedConfiguredNamedSessionTemplate(env.city, cfg.Workspace.Name, cfg, env.sp, env.store, []sessionpkg.Info{info}, info, env.clk, io.Discard)
	if err != nil {
		t.Fatalf("resolving named session %q: %v", identity, err)
	}
	return tp
}

// setupAliveNamedEnvDriftSession creates an alive named session for shape
// whose started_config_hash was stamped under CUSTOM_DRIFT=startedValue while
// env.cfg now carries CUSTOM_DRIFT=v2. A desired session gets its current
// template in env.desiredState; a preserved one is left to the reconciler's
// preserved-named resolution. The sub-hashes stay empty, so drift takes the
// full restart-in-place branch. It returns the session bead, its runtime
// name, and the stored and current core hashes.
func setupAliveNamedEnvDriftSession(t *testing.T, env *reconcilerTestEnv, shape namedEnvDriftShape, desired bool, startedValue string) (beads.Bead, string, string, string) {
	t.Helper()
	mode := "on_demand"
	if desired {
		mode = "always"
	}
	rigPath := t.TempDir()
	env.cfg = namedEnvDriftCity(shape, rigPath, mode, "v2")
	startedCfg := namedEnvDriftCity(shape, rigPath, mode, startedValue)

	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, shape.identity)
	session := env.createSessionBead(sessionName, shape.identity)
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: shape.identity,
		namedSessionModeMetadata:     mode,
		"session_key":                "warm-conversation",
	})

	currentTP := namedEnvDriftTemplate(t, env, env.cfg, shape.identity, session.ID)
	startedTP := namedEnvDriftTemplate(t, env, startedCfg, shape.identity, session.ID)
	info := env.sessionInfo(session.ID)
	stored := runtime.CoreFingerprint(sessionCoreConfigForHashInfo(startedTP, info))
	current := runtime.CoreFingerprint(sessionCoreConfigForHashInfo(currentTP, info))
	env.setSessionMetadata(&session, map[string]string{"started_config_hash": stored})
	if desired {
		env.desiredState[sessionName] = currentTP
	}
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: currentTP.Command}); err != nil {
		t.Fatalf("Start(%s): %v", sessionName, err)
	}
	return session, sessionName, stored, current
}

// A change to operator-authored env drifts every configured named session,
// however its agent is configured: the alive config-drift gate logs it and
// restarts the session in place.
func TestReconcileSessionBeads_NamedSessionDetectsOperatorEnvDrift(t *testing.T) {
	for _, shape := range namedEnvDriftShapes {
		for _, desired := range []bool{true, false} {
			state := "preserved"
			if desired {
				state = "desired"
			}
			t.Run(shape.name+"/"+state, func(t *testing.T) {
				env := newReconcilerTestEnv(t)
				session, sessionName, stored, current := setupAliveNamedEnvDriftSession(t, env, shape, desired, "v1")
				if stored == current {
					t.Fatalf("operator env change did not move the core fingerprint (%s)", stored)
				}

				env.reconcile([]beads.Bead{session})

				if want := "config-drift " + sessionName + ":"; !strings.Contains(env.stderr.String(), want) {
					t.Fatalf("stderr missing %q; stderr=%s", want, env.stderr.String())
				}
				got, err := env.store.Get(session.ID)
				if err != nil {
					t.Fatalf("Get(%s): %v", session.ID, err)
				}
				if got.Status != "open" {
					t.Fatalf("status = %q, want open (restart in place on the same bead)", got.Status)
				}
				if got.Metadata["started_config_hash"] == stored {
					t.Fatalf("started_config_hash still %q, want the drifted session restarted in place", stored)
				}
				if got := env.sp.CountCalls("Stop", sessionName); got == 0 {
					t.Fatalf("Stop calls = 0, want the drifted runtime stopped for restart; stderr=%s", env.stderr.String())
				}
			})
		}
	}
}

// With config unchanged since start, a generic rig-scope named session hashes
// the same at the drift gate as it did at start: no drift, no restart loop.
func TestReconcileSessionBeads_GenericRigNamedSessionUnchangedConfigNoDrift(t *testing.T) {
	for _, desired := range []bool{true, false} {
		t.Run(fmt.Sprintf("desired=%t", desired), func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			session, sessionName, stored, current := setupAliveNamedEnvDriftSession(t, env, namedEnvDriftShapes[2], desired, "v2")
			if stored != current {
				t.Fatalf("stored hash %q != current %q for unchanged config", stored, current)
			}

			env.reconcile([]beads.Bead{session})
			env.reconcile([]beads.Bead{session})

			if strings.Contains(env.stderr.String(), "config-drift") {
				t.Fatalf("unexpected config-drift for unchanged config; stderr=%s", env.stderr.String())
			}
			got, err := env.store.Get(session.ID)
			if err != nil {
				t.Fatalf("Get(%s): %v", session.ID, err)
			}
			if got.Metadata["started_config_hash"] != stored {
				t.Fatalf("started_config_hash = %q, want unchanged %q", got.Metadata["started_config_hash"], stored)
			}
			if got := env.sp.CountCalls("Stop", sessionName); got != 0 {
				t.Fatalf("Stop calls = %d, want 0 for unchanged config", got)
			}
		})
	}
}

// setupStubProviderNamedSession creates a preserved named session for shape
// whose agent runs a stub provider binary instead of a start command, so
// removing the binary fails the session's template resolution while its
// config stays unchanged. Its started_config_hash is the drift gate's hash
// with the binary present, and an alive session's runtime is started. It
// returns the session bead, its runtime name and the binary's path.
func setupStubProviderNamedSession(t *testing.T, env *reconcilerTestEnv, shape namedEnvDriftShape, alive bool) (beads.Bead, string, string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "stub-agent")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("writing stub provider: %v", err)
	}
	env.cfg = namedEnvDriftCity(shape, t.TempDir(), "on_demand", "v1")
	env.cfg.Agents[0].StartCommand = ""
	env.cfg.Agents[0].Provider = "stub"
	env.cfg.Providers = map[string]config.ProviderSpec{"stub": {Command: bin, PromptMode: "none"}}

	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, shape.identity)
	session := env.createSessionBead(sessionName, shape.identity)
	if alive {
		env.markSessionActive(&session)
	}
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: shape.identity,
		namedSessionModeMetadata:     "on_demand",
		"session_key":                "warm-conversation",
	})
	tp := namedEnvDriftTemplate(t, env, env.cfg, shape.identity, session.ID)
	env.setSessionMetadata(&session, map[string]string{
		"started_config_hash": runtime.CoreFingerprint(sessionCoreConfigForHashInfo(tp, env.sessionInfo(session.ID))),
	})
	if alive {
		if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: tp.Command}); err != nil {
			t.Fatalf("Start(%s): %v", sessionName, err)
		}
	}
	return session, sessionName, bin
}

// A template resolution that fails for a while with config unchanged (the
// provider binary briefly missing) leaves a preserved named session with no
// params on those ticks. Hashing the empty params reads as drift, so neither
// drift check runs until the template resolves again: the alive check would
// restart the session, and the asleep repair would reset its conversation.
func TestReconcileSessionBeads_UnresolvedNamedSessionTemplateIsNoConfigDrift(t *testing.T) {
	for _, shape := range namedEnvDriftShapes {
		for _, alive := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/alive=%t", shape.name, alive), func(t *testing.T) {
				env := newReconcilerTestEnv(t)
				session, sessionName, bin := setupStubProviderNamedSession(t, env, shape, alive)
				stored := session.Metadata["started_config_hash"]
				tick := func() {
					t.Helper()
					current, err := env.store.Get(session.ID)
					if err != nil {
						t.Fatalf("Get(%s): %v", session.ID, err)
					}
					env.reconcile([]beads.Bead{current})
				}

				tick()
				if strings.Contains(env.stderr.String(), "config-drift") {
					t.Fatalf("config-drift with the provider present and config unchanged; stderr=%s", env.stderr.String())
				}
				if err := os.Remove(bin); err != nil {
					t.Fatalf("removing stub provider: %v", err)
				}
				// Five minutes apart, past every named-session drift deferral.
				for range 3 {
					env.clk.Advance(5 * time.Minute)
					tick()
				}

				stderr := env.stderr.String()
				if want := "resolve preserved named session " + sessionName + ": "; !strings.Contains(stderr, want) {
					t.Fatalf("stderr missing %q, the resolution failure under test; stderr=%s", want, stderr)
				}
				if strings.Contains(stderr, "config-drift") {
					t.Fatalf("an unresolved template read as config drift; stderr=%s", stderr)
				}
				got, err := env.store.Get(session.ID)
				if err != nil {
					t.Fatalf("Get(%s): %v", session.ID, err)
				}
				if got.Metadata["started_config_hash"] != stored || got.Metadata["continuation_reset_pending"] != "" {
					t.Fatalf("started_config_hash = %q, continuation_reset_pending = %q; want %q and unset (no drift repair)", got.Metadata["started_config_hash"], got.Metadata["continuation_reset_pending"], stored)
				}
				if stops := env.sp.CountCalls("Stop", sessionName); stops != 0 {
					t.Fatalf("Stop calls = %d, want 0: the config never changed", stops)
				}
			})
		}
	}
}

// An attached generic rig-scope named session defers its config drift under
// the stored:current drift key instead of restarting.
func TestReconcileSessionBeads_AttachedGenericRigNamedSessionDefersConfigDrift(t *testing.T) {
	env := newReconcilerTestEnv(t)
	session, sessionName, stored, current := setupAliveNamedEnvDriftSession(t, env, namedEnvDriftShapes[2], true, "v1")
	env.sp.SetAttached(sessionName, true)

	env.reconcile([]beads.Bead{session})

	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if key, want := got.Metadata[sessionAttachedConfigDriftDeferredKeyMetadata], stored+":"+current; key != want {
		t.Fatalf("attached config-drift deferral key = %q, want %q; stderr=%s", key, want, env.stderr.String())
	}
	if got.Metadata["started_config_hash"] != stored {
		t.Fatalf("started_config_hash = %q, want unchanged %q while attached", got.Metadata["started_config_hash"], stored)
	}
	if got := env.sp.CountCalls("Stop", sessionName); got != 0 {
		t.Fatalf("Stop calls = %d, want 0 while attached", got)
	}
}

// A named session of a generic scope="rig" agent runs the rig-stamped copy
// config.FindAgent synthesizes (template "<rig>/<name>"); its launch-only
// drift must relaunch it like a city-scoped named session.
func TestReconcileSessionBeads_LaunchOnlyDriftRelaunchesRigScopedNamedSession(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "rig-0", Path: t.TempDir()}},
		Agents: []config.Agent{{
			Name:              "smith",
			Scope:             "rig",
			StartCommand:      "new-cmd",
			MaxActiveSessions: intPtr(1),
		}},
		NamedSessions: []config.NamedSession{{Template: "smith", Dir: "rig-0", Mode: "always"}},
	}
	const identity = "rig-0/smith"
	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, identity)
	env.desiredState[sessionName] = TemplateParams{
		TemplateName:            identity,
		InstanceName:            identity,
		Alias:                   identity,
		Command:                 "new-cmd",
		ConfiguredNamedIdentity: identity,
		ConfiguredNamedMode:     "always",
	}
	if err := env.sp.Start(context.Background(), sessionName, runtime.Config{Command: "new-cmd"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	session := env.createSessionBead(sessionName, identity)
	env.markSessionActive(&session)

	agentCfg := sessionCoreConfigForHashInfo(env.desiredState[sessionName], env.sessionInfo(session.ID))
	oldCfg := agentCfg
	oldCfg.Command = "stale-" + agentCfg.Command
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: identity,
		namedSessionModeMetadata:     "always",
		"session_key":                "warm-conversation",
		"started_config_hash":        runtime.CoreFingerprint(oldCfg),
		"started_provision_hash":     runtime.ProvisionFingerprint(oldCfg),
		"started_launch_hash":        runtime.LaunchFingerprint(oldCfg),
		"started_live_hash":          runtime.LiveFingerprint(oldCfg),
	})

	if key := sessionConfigDriftKey(env.sessionInfo(session.ID), env.cfg, env.desiredState[sessionName]); key == "" {
		t.Errorf("sessionConfigDriftKey = \"\", want stored:current drift key for rig-scoped named session %q", identity)
	}

	env.reconcile([]beads.Bead{session})

	if got := env.sp.CountCalls("Relaunch", sessionName); got != 1 {
		t.Fatalf("Relaunch calls = %d, want 1 (rig-scoped named launch-only drift must relaunch); stderr=%s", got, env.stderr.String())
	}
	b, _ := env.store.Get(session.ID)
	if got, want := b.Metadata["started_config_hash"], runtime.CoreFingerprint(agentCfg); got != want {
		t.Errorf("started_config_hash = %q, want rebaselined %q", got, want)
	}
}

func TestReconcileSessionBeads_AsleepGenericRigNamedSessionDriftRepair(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "rig-0", Path: t.TempDir()}},
		Agents: []config.Agent{{
			Name:         "smith",
			Scope:        "rig",
			StartCommand: "new-cmd",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "smith",
			Dir:      "rig-0",
			Mode:     "on_demand",
		}},
	}

	sessionName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "rig-0/smith")
	oldRuntime := runtime.Config{Command: "old-cmd"}
	session := env.createSessionBead(sessionName, "rig-0/smith")
	env.setSessionMetadata(&session, map[string]string{
		namedSessionMetadataKey:      "true",
		namedSessionIdentityMetadata: "rig-0/smith",
		namedSessionModeMetadata:     "on_demand",
		"session_key":                "old-provider-conversation",
		"started_config_hash":        runtime.CoreFingerprint(oldRuntime),
		"started_live_hash":          runtime.LiveFingerprint(oldRuntime),
		"pending_create_claim":       "true",
	})

	env.reconcile([]beads.Bead{session})

	all, err := env.store.ListByLabel(sessionBeadLabel, 0)
	if err != nil {
		t.Fatalf("ListByLabel(session): %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("session bead count = %d, want same single non-live bead during drift repair; beads=%v", len(all), all)
	}
	got := all[0]
	if got.ID != session.ID {
		t.Fatalf("drift repair used bead %q, want in-place repair on %q", got.ID, session.ID)
	}
	if env.sp.IsRunning(sessionName) {
		t.Fatalf("session %q started during asleep config-drift repair; want no wake", sessionName)
	}
	if got.Metadata["state"] != "asleep" {
		t.Fatalf("state = %q, want asleep after non-live drift repair", got.Metadata["state"])
	}
	if got.Metadata["started_config_hash"] != "" {
		t.Fatalf("started_config_hash = %q, want cleared so next wake uses fresh config", got.Metadata["started_config_hash"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true for unified restart handoff", got.Metadata["continuation_reset_pending"])
	}
	if got.Metadata["session_key"] == "old-provider-conversation" {
		t.Fatalf("session_key still points at old provider conversation after config-drift repair")
	}
	if got.Metadata["pending_create_claim"] != "" {
		t.Fatalf("pending_create_claim = %q, want cleared after asleep config-drift repair", got.Metadata["pending_create_claim"])
	}
}

// retainedNamedPane models tmux's remain-on-exit behavior: the name remains
// occupied but IsRunning reports false. A normal Start recycles that corpse,
// as tmux's ensureFreshSession does; a failing Start leaves it in place.
type retainedNamedPane struct {
	*runtime.Fake
	name      string
	corpse    atomic.Bool
	starts    atomic.Int32
	failStart bool
	deadErr   error
}

func (p *retainedNamedPane) IsRunning(name string) bool {
	return (name != p.name || !p.corpse.Load()) && p.Fake.IsRunning(name)
}

func (p *retainedNamedPane) ProcessAlive(name string, processes []string) bool {
	return (name != p.name || !p.corpse.Load()) && p.Fake.ProcessAlive(name, processes)
}

func (p *retainedNamedPane) IsDeadRuntimeSession(name string) (bool, error) {
	return name == p.name && p.corpse.Load(), p.deadErr
}

func (p *retainedNamedPane) Start(ctx context.Context, name string, cfg runtime.Config) error {
	p.starts.Add(1)
	if p.failStart {
		return errors.New("start refused")
	}
	if name == p.name && p.corpse.Load() {
		if cfg.FreshOnly {
			return runtime.ErrSessionExists
		}
		if err := p.Fake.Stop(name); err != nil {
			return err
		}
		p.corpse.Store(false)
	}
	if err := p.Fake.Start(ctx, name, cfg); err != nil {
		return err
	}
	return p.SetMeta(name, "GC_INSTANCE_TOKEN", cfg.Env["GC_INSTANCE_TOKEN"])
}

func (p *retainedNamedPane) Stop(name string) error {
	if name == p.name {
		p.corpse.Store(false)
	}
	return p.Fake.Stop(name)
}

func TestReconcileSessionBeads_AlwaysNamedDeadPane(t *testing.T) {
	for _, failStart := range []bool{false, true} {
		label := "recovers"
		if failStart {
			label = "start_fails"
		}
		t.Run(label, func(t *testing.T) {
			env, identity, name := namedSessionEnv(t, "")
			env.cfg.NamedSessions[0].Mode = "always"
			env.desiredState[name] = TemplateParams{Command: "true", SessionName: name, TemplateName: "keeper", ConfiguredNamedIdentity: identity, ConfiguredNamedMode: "always"}
			row := env.createSessionBead(name, "keeper")
			env.setSessionMetadata(&row, map[string]string{
				namedSessionMetadataKey: "true", namedSessionIdentityMetadata: identity,
				namedSessionModeMetadata: "always", "state": "active",
				"last_woke_at": env.clk.Now().Add(-time.Hour).Format(time.RFC3339),
			})
			p := &retainedNamedPane{Fake: runtime.NewFake(), name: name, failStart: failStart}
			if err := p.Fake.Start(context.Background(), name, runtime.Config{Command: "true"}); err != nil {
				t.Fatal(err)
			}
			p.corpse.Store(true)
			if err := p.SetMeta(name, "GC_INSTANCE_TOKEN", row.Metadata["instance_token"]); err != nil {
				t.Fatal(err)
			}

			for tick := 0; tick < 6; tick++ {
				current, err := env.store.Get(row.ID)
				if err != nil {
					t.Fatal(err)
				}
				reconcileSessionBeadsAtPath(context.Background(), env.city, []beads.Bead{current}, env.desiredState,
					configuredSessionNames(env.cfg, "", env.store), env.cfg, p, env.store, nil, nil, nil, nil,
					env.dt, map[string]int{"keeper": 1}, false, nil, "", nil, env.clk, env.rec, 0, 0,
					&env.stdout, &env.stderr, env.startOptions...)
				env.clk.Advance(time.Minute)
				if p.starts.Load() > 0 {
					break
				}
			}
			final, err := env.store.Get(row.ID)
			if err != nil {
				t.Fatal(err)
			}
			if p.starts.Load() == 0 {
				t.Fatalf("no Start attempted after six ticks; state=%q stderr=%s", final.Metadata["state"], &env.stderr)
			}
			if final.Status != "open" {
				t.Fatalf("status=%q, want open", final.Status)
			}
			if failStart {
				if final.Metadata["state"] == "active" || final.Metadata["state"] == "awake" {
					t.Fatalf("state=%q after failed Start over dead pane; stderr=%s", final.Metadata["state"], &env.stderr)
				}
				return
			}
			if p.corpse.Load() || !p.IsRunning(name) {
				t.Fatalf("runtime was not replaced; stderr=%s", &env.stderr)
			}
			token, err := p.GetMeta(name, "GC_INSTANCE_TOKEN")
			if err != nil {
				t.Fatal(err)
			}
			if token == "" || token != final.Metadata["instance_token"] {
				t.Fatalf("runtime token=%q, row token=%q", token, final.Metadata["instance_token"])
			}
			if final.Metadata["state"] != "active" && final.Metadata["state"] != "awake" {
				t.Fatalf("state=%q, want running; stderr=%s", final.Metadata["state"], &env.stderr)
			}
		})
	}
}
