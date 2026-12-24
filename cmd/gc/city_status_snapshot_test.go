package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/processgroup/processgrouptest"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/worker"
)

func TestCityStatusNamedSessionsUseProvidedStore(t *testing.T) {
	sp := runtime.NewFake()
	dops := newFakeDrainOps()
	store := beads.NewMemStore()

	if _, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"configured_named_session":  "true",
			"configured_named_identity": "refinery",
			"configured_named_mode":     "on_demand",
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents:    []config.Agent{{Name: "refinery"}},
		NamedSessions: []config.NamedSession{{
			Template: "refinery",
		}},
	}
	var stdout, stderr bytes.Buffer
	cityPath := filepath.Join(t.TempDir(), "city")
	snapshot := collectCityStatusSnapshot(sp, cfg, cityPath, store, &stderr)
	if len(snapshot.NamedSessions) != 1 {
		t.Fatalf("named sessions = %d, want 1", len(snapshot.NamedSessions))
	}
	if snapshot.NamedSessions[0].Status != "materialized" {
		t.Fatalf("named session status = %q, want materialized", snapshot.NamedSessions[0].Status)
	}
	code := doCityStatusWithStoreAndSnapshot(sp, dops, cfg, cityPath, store, loadStatusSessionSnapshot(cityPath, cfg, store, &stderr), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Named sessions:") {
		t.Fatalf("stdout missing named sessions section, got:\n%s", out)
	}
	if !strings.Contains(out, "materialized (on_demand)") {
		t.Fatalf("stdout = %q, want materialized named session status", out)
	}
}

func TestCityStatusSnapshotNilConfigUsesCityPathName(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "city")
	snapshot := collectCityStatusSnapshot(runtime.NewFake(), nil, cityPath, nil, io.Discard)
	if snapshot.CityName != "city" {
		t.Fatalf("CityName = %q, want city", snapshot.CityName)
	}
}

func TestCityStatusJSONUsesEmptyCollectionsWhenEmpty(t *testing.T) {
	status := cityStatusJSONFromSnapshot(cityStatusSnapshot{CityName: "city"}, StatusSummaryJSON{})
	if status.Agents == nil {
		t.Fatal("Agents = nil, want empty slice")
	}
	if len(status.Agents) != 0 {
		t.Fatalf("len(Agents) = %d, want 0", len(status.Agents))
	}
	if status.Rigs == nil {
		t.Fatal("Rigs = nil, want empty slice")
	}
	if len(status.Rigs) != 0 {
		t.Fatalf("len(Rigs) = %d, want 0", len(status.Rigs))
	}
}

func TestCityStatusObservationTargetUsesConfiguredNamedIdentity(t *testing.T) {
	snapshot := newSessionBeadSnapshot([]beads.Bead{{
		ID:     "gc-named",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"configured_named_identity": "frontend/refinery",
			"session_name":              "custom-refinery-runtime",
			"template":                  "frontend/worker",
		},
	}})

	target := statusObservationTargetForIdentity(snapshot, "city", "frontend/refinery", "")
	if target.sessionID != "gc-named" {
		t.Fatalf("sessionID = %q, want gc-named", target.sessionID)
	}
	if target.runtimeSessionName != "custom-refinery-runtime" {
		t.Fatalf("runtimeSessionName = %q, want custom-refinery-runtime", target.runtimeSessionName)
	}
}

func TestCityStatusSessionCountsReuseLoadedSnapshot(t *testing.T) {
	store := &failingListStatusStore{MemStore: beads.NewMemStore()}
	snapshot := newSessionBeadSnapshot([]beads.Bead{
		{
			ID:     "gc-active",
			Type:   session.BeadType,
			Labels: []string{session.LabelSession},
			Metadata: map[string]string{
				"session_name": "active-runtime",
				"state":        string(session.StateActive),
			},
		},
		{
			ID:     "gc-suspended",
			Type:   session.BeadType,
			Labels: []string{session.LabelSession},
			Metadata: map[string]string{
				"session_name": "suspended-runtime",
				"state":        string(session.StateSuspended),
			},
		},
	})

	summary, err := collectCitySessionCounts("/city", store, runtime.NewFake(), &config.City{}, snapshot)
	if err != nil {
		t.Fatalf("collectCitySessionCounts: %v", err)
	}
	if summary.ActiveSessions != 1 || summary.SuspendedSessions != 1 {
		t.Fatalf("summary = %+v, want one active and one suspended", summary)
	}
	if store.listCalls != 0 {
		t.Fatalf("List calls = %d, want 0 when a status snapshot is already loaded", store.listCalls)
	}
}

func TestLoadStatusSessionSnapshotTimesOut(t *testing.T) {
	oldTimeout := statusSessionSnapshotTimeout
	statusSessionSnapshotTimeout = 20 * time.Millisecond
	t.Cleanup(func() {
		statusSessionSnapshotTimeout = oldTimeout
	})

	store := &blockingListStatusStore{
		MemStore: beads.NewMemStore(),
		started:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	defer close(store.release)

	var stderr bytes.Buffer
	start := time.Now()
	snapshot := loadStatusSessionSnapshot("/city", &config.City{}, store, &stderr)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("loadStatusSessionSnapshot elapsed %s, want bounded timeout", elapsed)
	}
	if snapshot == nil {
		t.Fatal("loadStatusSessionSnapshot returned nil, want empty snapshot")
	}
	if got := len(snapshot.OpenInfos()); got != 0 {
		t.Fatalf("snapshot.Open len = %d, want 0 after timeout", got)
	}
	if !strings.Contains(stderr.String(), "loading session snapshot timed out") {
		t.Fatalf("stderr = %q, want timeout warning", stderr.String())
	}
	loadErr := snapshot.LoadError()
	if loadErr == nil {
		t.Fatal("snapshot.LoadError() = nil, want timeout error so downstream named-session lookup can surface it (gastownhall/gascity#2148)")
	}
	if !strings.Contains(loadErr.Error(), "timed out") {
		t.Fatalf("snapshot.LoadError() = %v, want timeout text", loadErr)
	}
}

// TestLoadStatusSessionSnapshotKillsBdChildOnTimeout is the ga-cdmx6x
// regression test for `gc status`'s session-snapshot read: a bd child
// spawned via the store loadStatusSessionSnapshot builds internally must
// be killed when its budget expires, instead of surviving to
// bdCommandTimeout the way the pre-fix abandon-the-goroutine pattern let
// it. Mirrors TestScopedBdStoreForCityKillsChildOnCtxCancel's pidfile
// pattern, driven through loadStatusSessionSnapshot itself so the whole
// call site — not just scopedBdStoreForCity in isolation — is covered.
func TestLoadStatusSessionSnapshotKillsBdChildOnTimeout(t *testing.T) {
	assertStatusSnapshotKillsBdChild(t, func(store beads.Store) beads.Store { return store })
}

// TestLoadStatusSessionSnapshotKillsBdChildBehindAGateView is the ga-cdmx6x
// kill-on-timeout contract for a session store the split-strict gate has
// viewed (ga-ylpbsy.94.1). Under GC_TEST_SPLIT_STRICT=1 gc status is handed
// the gate's class view of its bd store. scopedStoreLike did not see through
// the view and answered "not bd-backed", so the snapshot read through the
// shared store, whose runner is not bound to the request: the read goroutine
// outlived the 3s deadline, and its bd exec ran late, off whatever PATH a
// later test had set (before the fix this test times out waiting for the
// child's pidfile). The clone must be built behind the same side of the gate,
// and its child killed.
func TestLoadStatusSessionSnapshotKillsBdChildBehindAGateView(t *testing.T) {
	saved := splitStrictSeam
	splitStrictSeam = splitStrictGate{}
	t.Cleanup(func() { splitStrictSeam = saved })
	assertStatusSnapshotKillsBdChild(t, func(store beads.Store) beads.Store {
		viewed := splitStrictClassView(store)
		if _, ok := viewed.(*beads.BdStore); ok {
			t.Fatal("splitStrictClassView returned the raw store; the test needs the gate's view")
		}
		return viewed
	})
}

// assertStatusSnapshotKillsBdChild runs loadStatusSessionSnapshot over the
// store wrap makes of a bd store whose bd blocks, and fails unless the bd
// child is gone soon after the snapshot's budget expires.
func assertStatusSnapshotKillsBdChild(t *testing.T, wrap func(beads.Store) beads.Store) {
	t.Helper()
	processgrouptest.RequireRealProcessSignals(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}

	oldTimeout := statusSessionSnapshotTimeout
	statusSessionSnapshotTimeout = 200 * time.Millisecond
	t.Cleanup(func() { statusSessionSnapshotTimeout = oldTimeout })

	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)

	binDir := t.TempDir()
	pidFile := filepath.Join(binDir, "bd-child.pid")
	writeExecutable(t, filepath.Join(binDir, "bd"), "#!/bin/sh\n"+
		"sleep 30 &\n"+
		"echo \"$!\" > "+pidFile+"\n"+
		"wait\n")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	store := wrap(bdStoreForCity(cityDir, cityDir))

	var stderr bytes.Buffer
	start := time.Now()
	_ = loadStatusSessionSnapshot(cityDir, &config.City{}, store, &stderr)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("loadStatusSessionSnapshot blocked %s; want bounded by statusSessionSnapshotTimeout", elapsed)
	}

	childPid := waitForNonEmptyFileContent(t, pidFile, 5*time.Second)
	for range 50 {
		if err := exec.Command("kill", "-0", childPid).Run(); err != nil {
			return // child is gone
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = exec.Command("kill", "-KILL", childPid).Run()
	t.Fatalf("bd child process %s survived loadStatusSessionSnapshot's timeout", childPid)
}

// TestCityStatusNamedSessionSurfacesLookupErrorWhenSnapshotDegraded is the
// regression test for gastownhall/gascity#2148. PR #2005 added a snapshot
// fast path in namedSessionStatusForCity that returned the cfg-derived
// status ("reserved-unmaterialized" / "degraded blocked") whenever a named
// identity was absent from the snapshot — including the case where the
// snapshot itself failed to load. That silently dropped the "lookup error:"
// signal operators relied on when debugging.
func TestCityStatusNamedSessionSurfacesLookupErrorWhenSnapshotDegraded(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents: []config.Agent{{
			Name: "refinery",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "refinery",
		}},
	}

	store := beads.NewMemStore()
	degraded := newSessionBeadSnapshotWithError(errors.New("loading session snapshot timed out after 20ms"))

	status := namedSessionStatusForCity(
		"/home/user/city", cfg, store, degraded,
		"city", "refinery", "on_demand", suspensionstate.State{}, nil,
	)
	if !strings.HasPrefix(status, "lookup error:") {
		t.Fatalf("named session status = %q, want a 'lookup error: ...' prefix when snapshot is degraded", status)
	}
	if !strings.Contains(status, "timed out") {
		t.Fatalf("named session status = %q, want underlying load-error text in the surfaced lookup error", status)
	}
}

// TestCityStatusNamedSessionsCleanSnapshotStillSilent confirms the perf goal
// from PR #2005 is preserved when the snapshot loaded cleanly: a missing
// named identity returns the cfg-derived status (no "lookup error:" string,
// no bead Get fallback).
func TestCityStatusNamedSessionsCleanSnapshotStillSilent(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents: []config.Agent{{
			Name: "refinery",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "refinery",
		}},
	}

	store := beads.NewMemStore()
	clean := newSessionBeadSnapshot(nil)
	if clean.LoadError() != nil {
		t.Fatalf("clean snapshot LoadError = %v, want nil", clean.LoadError())
	}

	status := namedSessionStatusForCity(
		"/home/user/city", cfg, store, clean,
		"city", "refinery", "on_demand", suspensionstate.State{}, nil,
	)
	if strings.HasPrefix(status, "lookup error:") {
		t.Fatalf("named session status = %q, want cfg-derived status (no lookup error) when snapshot loaded cleanly", status)
	}
}

type failingStatusStore struct {
	*beads.MemStore
	failID string
	err    error
}

func (s *failingStatusStore) Get(id string) (beads.Bead, error) {
	if id == s.failID {
		return beads.Bead{}, s.err
	}
	return s.MemStore.Get(id)
}

type failingListStatusStore struct {
	*beads.MemStore
	listCalls int
}

func (s *failingListStatusStore) List(_ beads.ListQuery) ([]beads.Bead, error) {
	s.listCalls++
	return nil, errors.New("unexpected list")
}

type listCountingStatusStore struct {
	*beads.MemStore
	sessionLabelLists int
}

func (s *listCountingStatusStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == session.LabelSession {
		s.sessionLabelLists++
	}
	return s.MemStore.List(query)
}

type blockingListStatusStore struct {
	*beads.MemStore
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingListStatusStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.once.Do(func() {
		close(s.started)
	})
	<-s.release
	return s.MemStore.List(query)
}

type getSpyStatusStore struct {
	*beads.MemStore
	ids []string
}

func (s *getSpyStatusStore) Get(id string) (beads.Bead, error) {
	s.ids = append(s.ids, id)
	return s.MemStore.Get(id)
}

func TestCityStatusAgentObservationDoesNotResolveRuntimeNamesThroughStore(t *testing.T) {
	sp := runtime.NewFake()
	store := &getSpyStatusStore{MemStore: beads.NewMemStore()}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents: []config.Agent{
			{Name: "dog", MaxActiveSessions: intPtr(2)},
		},
	}

	snapshot := collectCityStatusSnapshot(sp, cfg, statusTestCityDir(t), store, io.Discard)
	if len(snapshot.Agents) != 2 {
		t.Fatalf("agents = %d, want 2", len(snapshot.Agents))
	}
	if len(store.ids) != 0 {
		t.Fatalf("status observation performed bead Get calls for runtime names: %v", store.ids)
	}
}

func TestCityStatusFallbackListsSessionsOnce(t *testing.T) {
	store := &listCountingStatusStore{MemStore: beads.NewMemStore()}
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "city"}}
	const agentCount = 20
	for i := 0; i < agentCount; i++ {
		cfg.Agents = append(cfg.Agents, config.Agent{
			Name:              fmt.Sprintf("agent-%02d", i),
			MaxActiveSessions: intPtr(1),
		})
	}

	var stderr bytes.Buffer
	cityPath := filepath.Join(t.TempDir(), "city")
	snapshot := collectCityStatusSnapshot(sp, cfg, cityPath, store, &stderr)

	if got := store.sessionLabelLists; got != 1 {
		t.Fatalf("List(session label) calls = %d, want 1", got)
	}
	if got := len(snapshot.Agents); got != agentCount {
		t.Fatalf("snapshot agents = %d, want %d", got, agentCount)
	}
}

func TestCityStatusUsesBeadBackedRuntimeNameForSingletonAgent(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "custom-mayor", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	store := &getSpyStatusStore{MemStore: beads.NewMemStore()}
	if _, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "agent:mayor"},
		Metadata: map[string]string{
			"agent_name":   "mayor",
			"template":     "mayor",
			"session_name": "custom-mayor",
			"state":        "active",
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents:    []config.Agent{{Name: "mayor", MaxActiveSessions: intPtr(1)}},
	}

	snapshot := collectCityStatusSnapshot(sp, cfg, statusTestCityDir(t), store, io.Discard)
	if len(snapshot.Agents) != 1 {
		t.Fatalf("agents = %d, want 1", len(snapshot.Agents))
	}
	if !snapshot.Agents[0].Agent.Running {
		t.Fatalf("singleton agent running = false, want true with bead-backed runtime name")
	}
	if got := snapshot.Agents[0].SessionName; got != "custom-mayor" {
		t.Fatalf("SessionName = %q, want %q", got, "custom-mayor")
	}
	if len(store.ids) != 0 {
		t.Fatalf("status observation performed bead Get calls despite snapshot-backed runtime name: %v", store.ids)
	}
}

func TestCityStatusUsesSessionBackedObservationForSuspendedCustomRuntimeName(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "custom-mayor", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "agent:mayor"},
		Metadata: map[string]string{
			"agent_name":   "mayor",
			"template":     "mayor",
			"session_name": "custom-mayor",
			"state":        string(session.StateSuspended),
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents:    []config.Agent{{Name: "mayor", MaxActiveSessions: intPtr(1)}},
	}

	snapshot := collectCityStatusSnapshot(sp, cfg, statusTestCityDir(t), store, io.Discard)
	if len(snapshot.Agents) != 1 {
		t.Fatalf("agents = %d, want 1", len(snapshot.Agents))
	}
	if !snapshot.Agents[0].Agent.Running {
		t.Fatalf("running = false, want true")
	}
	if !snapshot.Agents[0].Agent.Suspended {
		t.Fatalf("suspended = false, want true from session-backed observation")
	}
}

func TestCityStatusUsesStatusSnapshotToRouteACPDrainMetadata(t *testing.T) {
	oldBuild := buildSessionProviderByName
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })

	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	buildSessionProviderByName = func(_ *config.City, name string, _ config.SessionConfig, _, _ string) (runtime.Provider, error) {
		if name == "acp" {
			return acpSP, nil
		}
		return defaultSP, nil
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Session:   config.SessionConfig{Provider: "fake"},
		Agents:    []config.Agent{{Name: "reviewer", Session: "acp", MaxActiveSessions: intPtr(1)}},
	}
	cityPath := statusTestCityDir(t)
	sp, err := newStatusSessionProviderForCity(cfg, cityPath)
	if err != nil {
		t.Fatalf("newStatusSessionProviderForCity: %v", err)
	}
	if err := acpSP.Start(context.Background(), "custom-reviewer", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := acpSP.SetMeta("custom-reviewer", "GC_DRAIN", "123"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}

	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "reviewer",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "agent:reviewer"},
		Metadata: map[string]string{
			"agent_name":   "reviewer",
			"template":     "reviewer",
			"transport":    "acp",
			"session_name": "custom-reviewer",
			"state":        string(session.StateActive),
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	snapshot := collectCityStatusSnapshot(sp, cfg, cityPath, store, io.Discard)
	if len(snapshot.Agents) != 1 {
		t.Fatalf("agents = %d, want 1", len(snapshot.Agents))
	}
	if !snapshot.Agents[0].Agent.Running {
		t.Fatalf("running = false, want true")
	}

	var stdout bytes.Buffer
	renderCityStatusText(snapshot, newDrainOps(sp), &stdout)
	if !strings.Contains(stdout.String(), "running  (draining)") {
		t.Fatalf("stdout = %q, want draining status for ACP-backed custom runtime name", stdout.String())
	}
}

func TestCityStatusUsesBeadBackedRuntimeNameForPoolInstance(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "custom-dog-1", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "dog",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "agent:dog-1"},
		Metadata: map[string]string{
			"agent_name":   "dog-1",
			"template":     "dog",
			"session_name": "custom-dog-1",
			"pool_slot":    "1",
			"state":        "active",
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents: []config.Agent{
			{Name: "dog", MaxActiveSessions: intPtr(2)},
		},
	}

	snapshot := collectCityStatusSnapshot(sp, cfg, statusTestCityDir(t), store, io.Discard)
	if len(snapshot.Agents) != 2 {
		t.Fatalf("agents = %d, want 2", len(snapshot.Agents))
	}
	if got := snapshot.Agents[0].Agent.QualifiedName; got != "dog-1" {
		t.Fatalf("first QualifiedName = %q, want dog-1", got)
	}
	if !snapshot.Agents[0].Agent.Running {
		t.Fatalf("pool instance dog-1 running = false, want true with bead-backed runtime name")
	}
	if got := snapshot.Agents[0].SessionName; got != "custom-dog-1" {
		t.Fatalf("dog-1 SessionName = %q, want %q", got, "custom-dog-1")
	}
	if snapshot.Agents[1].Agent.Running {
		t.Fatalf("pool instance dog-2 running = true, want false")
	}
}

func TestCityStatusUsesBeadBackedRuntimeNameForStampedPoolSlotBead(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "custom-dog-1", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "dog",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "agent:frontend/dog"},
		Metadata: map[string]string{
			"agent_name":   "frontend/dog",
			"template":     "frontend/dog",
			"session_name": "custom-dog-1",
			"pool_slot":    "1",
			"state":        "active",
		},
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Rigs:      []config.Rig{{Name: "frontend", Path: t.TempDir()}},
		Agents: []config.Agent{
			{Name: "dog", Dir: "frontend", MaxActiveSessions: intPtr(2)},
		},
	}

	snapshot := collectCityStatusSnapshot(sp, cfg, statusTestCityDir(t), store, io.Discard)
	if len(snapshot.Agents) != 2 {
		t.Fatalf("agents = %d, want 2", len(snapshot.Agents))
	}
	if got := snapshot.Agents[0].Agent.QualifiedName; got != "frontend/dog-1" {
		t.Fatalf("first QualifiedName = %q, want frontend/dog-1", got)
	}
	if !snapshot.Agents[0].Agent.Running {
		t.Fatalf("pool instance frontend/dog-1 running = false, want true with stamped pool-slot bead")
	}
	if got := snapshot.Agents[0].SessionName; got != "custom-dog-1" {
		t.Fatalf("frontend/dog-1 SessionName = %q, want %q", got, "custom-dog-1")
	}
}

func TestCityStatusNamedSessionsUseLoadedSnapshotWithoutGet(t *testing.T) {
	sp := runtime.NewFake()
	dops := newFakeDrainOps()
	store := &failingStatusStore{
		MemStore: beads.NewMemStore(),
		err:      errors.New("store offline"),
	}
	created, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"configured_named_session":  "true",
			"configured_named_identity": "refinery",
			"configured_named_mode":     "on_demand",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	store.failID = created.ID

	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents: []config.Agent{{
			Name: "refinery",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "refinery",
		}},
	}

	cityPath := statusTestCityDir(t)
	var stdout, stderr bytes.Buffer
	snapshot := collectCityStatusSnapshot(sp, cfg, cityPath, store, &stderr)
	if len(snapshot.NamedSessions) != 1 {
		t.Fatalf("named sessions = %d, want 1", len(snapshot.NamedSessions))
	}
	if got := snapshot.NamedSessions[0].Status; got != "materialized" {
		t.Fatalf("snapshot named session status = %q, want materialized", got)
	}

	code := doCityStatusWithStoreAndSnapshot(sp, dops, cfg, cityPath, store, loadStatusSessionSnapshot(cityPath, cfg, store, &stderr), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "lookup error:") || strings.Contains(out, "store offline") {
		t.Fatalf("stdout = %q, want snapshot-backed named status without store lookup error", out)
	}
}

// TestCityStatusObservationsRunInParallel guards against regression of the
// serial per-agent observation loop that made `gc status` ~1.4s on multi-rig
// cities (mc-eecvd: no wall-clock bound). Each observation waits until as
// many observations as the pool runs at once (statusObservationConcurrency,
// capped at the agent count) are in flight together, so a narrower or serial
// pool never fills it and fails at the bound. The per-observation timeout is
// lifted, so a timed-out call cannot free its pool slot while its observer
// stays parked and fake the concurrency: every observation returns the
// observer's own answer.
func TestCityStatusObservationsRunInParallel(t *testing.T) {
	const agentCount = 12
	want := min(statusObservationConcurrency, agentCount)

	var mu sync.Mutex
	inflight, maxConcurrent, totalCalls := 0, 0, 0
	full := make(chan struct{})
	var unfilled atomic.Bool
	oldObserve := observeSessionTargetForStatus
	observeSessionTargetForStatus = func(string, beads.Store, runtime.Provider, *config.City, string) (worker.LiveObservation, error) {
		mu.Lock()
		inflight++
		totalCalls++
		if inflight > maxConcurrent {
			maxConcurrent = inflight
			if maxConcurrent == want {
				close(full)
			}
		}
		mu.Unlock()
		select {
		case <-full:
		case <-time.After(10 * time.Second): // only a pool narrower than want gets here
			unfilled.Store(true)
		}
		mu.Lock()
		inflight--
		mu.Unlock()
		return worker.LiveObservation{Running: true}, nil
	}
	t.Cleanup(func() { observeSessionTargetForStatus = oldObserve })

	agents := make([]config.Agent, agentCount)
	for i := range agents {
		agents[i] = config.Agent{Name: fmt.Sprintf("a%d", i), MaxActiveSessions: intPtr(1)}
	}
	// The per-observation timeout is lifted so a timed-out call cannot free its
	// pool slot while its observer stays parked and fake the concurrency.
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents:    agents,
		Session:   config.SessionConfig{StatusObservationTimeout: "1h"},
	}

	snapshot := collectCityStatusSnapshot(runtime.NewFake(), cfg, "/tmp/city", nil, io.Discard)

	if got := len(snapshot.Agents); got != agentCount {
		t.Fatalf("agents = %d, want %d", got, agentCount)
	}
	if totalCalls != agentCount {
		t.Fatalf("totalCalls = %d, want %d", totalCalls, agentCount)
	}
	if unfilled.Load() || maxConcurrent != want {
		t.Fatalf("maxConcurrent = %d, want %d observations in flight at once (the pool ran narrower or serially)", maxConcurrent, want)
	}
	if snapshot.Summary.RunningAgents != agentCount {
		t.Fatalf("running agents = %d, want %d: every row the observer's answer, none a timed-out empty observation", snapshot.Summary.RunningAgents, agentCount)
	}
}
