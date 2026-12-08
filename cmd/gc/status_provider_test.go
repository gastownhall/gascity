package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

type statusProbeProvider struct {
	runtime.Provider
	delay       atomic.Int64
	running     atomic.Bool
	liveness    atomic.Value
	observeErr  error
	observeGate <-chan struct{}
	observeCall atomic.Int32
}

func newStatusProbeProvider() *statusProbeProvider {
	p := &statusProbeProvider{Provider: runtime.NewFake()}
	p.liveness.Store(runtime.Liveness{})
	return p
}

func (p *statusProbeProvider) IsRunning(string) bool {
	time.Sleep(time.Duration(p.delay.Load()))
	return p.running.Load()
}

func (p *statusProbeProvider) ObserveLiveness(string, []string) runtime.Liveness {
	p.observeCall.Add(1)
	return p.liveness.Load().(runtime.Liveness)
}

func (p *statusProbeProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	p.observeCall.Add(1)
	if p.observeGate != nil {
		<-p.observeGate
	}
	return p.liveness.Load().(runtime.Liveness), p.observeErr
}

func TestStatusProviderTimeoutDoesNotStickAcrossCalls(t *testing.T) {
	// A timeout must not poison the probe for the rest of the pass: the base
	// call the first caller abandoned keeps running, and once it completes,
	// the next identical call is served its answer instead of the fallback.
	origTimeout := statusProviderCallTimeout
	origWarn := statusProviderTimeoutWarning
	t.Cleanup(func() {
		statusProviderCallTimeout = origTimeout
		statusProviderTimeoutWarning = origWarn
	})
	statusProviderCallTimeout = 10 * time.Millisecond
	var warnings atomic.Int32
	statusProviderTimeoutWarning = func() {
		warnings.Add(1)
	}

	base := newStatusProbeProvider()
	base.running.Store(true)
	base.delay.Store(int64(100 * time.Millisecond))
	wrapped := newBoundedStatusProvider(base)

	if wrapped.IsRunning("worker") {
		t.Fatal("first IsRunning returned true, want timeout fallback false")
	}
	// The first probe is still running; let it finish recording its answer.
	time.Sleep(150 * time.Millisecond)
	if !wrapped.IsRunning("worker") {
		t.Fatal("second IsRunning returned false, want the late answer of the probe the first caller abandoned")
	}
	if got := warnings.Load(); got != 1 {
		t.Fatalf("timeout warnings = %d, want 1", got)
	}
}

func TestStatusProviderPreservesNativeLivenessObservation(t *testing.T) {
	base := newStatusProbeProvider()
	base.liveness.Store(runtime.Liveness{Running: true, Alive: true})
	wrapped := newBoundedStatusProvider(base)

	got := runtime.ObserveLiveness(wrapped, "worker", []string{"agent"})
	if !got.Running || !got.Alive {
		t.Fatalf("ObserveLiveness = %#v, want running+alive from native observer", got)
	}
	if calls := base.observeCall.Load(); calls != 1 {
		t.Fatalf("ObserveLiveness calls = %d, want 1", calls)
	}
}

func TestStatusProviderLivenessTimeoutPreservesObservationUncertainty(t *testing.T) {
	origTimeout := statusProviderCallTimeout
	origWarn := statusProviderTimeoutWarning
	t.Cleanup(func() {
		statusProviderCallTimeout = origTimeout
		statusProviderTimeoutWarning = origWarn
	})
	statusProviderCallTimeout = 10 * time.Millisecond
	statusProviderTimeoutWarning = func() {}

	base := newStatusProbeProvider()
	base.liveness.Store(runtime.Liveness{Running: true, Alive: true})
	gate := make(chan struct{})
	base.observeGate = gate
	t.Cleanup(func() { close(gate) })
	wrapped := newBoundedStatusProvider(base)

	got, err := runtime.ObserveLivenessWithError(wrapped, "worker", nil)
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ObserveLivenessWithError error = %v, want runtime unavailable", err)
	}
	if got != (runtime.Liveness{}) {
		t.Fatalf("ObserveLivenessWithError = %+v, want zero while timed-out observation is unknown", got)
	}
	if !statusProviderPartial(wrapped) {
		t.Fatal("statusProviderPartial = false, want true after liveness timeout")
	}
}

func TestStatusProviderTimeoutMarksPartial(t *testing.T) {
	origTimeout := statusProviderCallTimeout
	origWarn := statusProviderTimeoutWarning
	t.Cleanup(func() {
		statusProviderCallTimeout = origTimeout
		statusProviderTimeoutWarning = origWarn
	})
	statusProviderCallTimeout = 10 * time.Millisecond
	statusProviderTimeoutWarning = func() {}

	base := newStatusProbeProvider()
	base.running.Store(true)
	base.delay.Store(int64(100 * time.Millisecond))
	wrapped := newBoundedStatusProvider(base)

	if wrapped.IsRunning("worker") {
		t.Fatal("IsRunning returned true, want timeout fallback false")
	}
	if !statusProviderPartial(wrapped) {
		t.Fatal("statusProviderPartial = false, want true after runtime probe timeout")
	}
}

// attachProbeProvider answers IsAttachedWithError from fixed values, held at
// gate when it is set.
type attachProbeProvider struct {
	runtime.Provider
	attached bool
	err      error
	gate     <-chan struct{}
}

func (p *attachProbeProvider) IsAttachedWithError(string) (bool, error) {
	if p.gate != nil {
		<-p.gate
	}
	return p.attached, p.err
}

// Both cmd/gc wrappers serve display paths only (gc status, gc session list),
// but they still forward the capability so a reader that asks for the error
// sees the base probe's failure instead of the bool IsAttached's "detached".
func TestCmdProviderWrappersForwardAttachProbeError(t *testing.T) {
	origTimeout := statusProviderCallTimeout
	t.Cleanup(func() { statusProviderCallTimeout = origTimeout })
	// Unbounded, so the statusProvider row forwards the probe instead of
	// racing its timeout.
	statusProviderCallTimeout = 0

	probeErr := fmt.Errorf("attach probe timed out: %w", runtime.ErrRuntimeUnavailable)
	base := &attachProbeProvider{Provider: runtime.NewFake(), err: probeErr}
	for _, tc := range []struct {
		name string
		sp   runtime.Provider
	}{
		{name: "statusProvider", sp: newBoundedStatusProvider(base)},
		{name: "attachmentCachingProvider", sp: &attachmentCachingProvider{Provider: base, cache: map[string]bool{"other": true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attached, err := runtime.IsAttachedWithError(tc.sp, "worker")
			if attached || !errors.Is(err, probeErr) {
				t.Fatalf("IsAttachedWithError = (%v, %v), want (false, %v)", attached, err, probeErr)
			}
		})
	}
}

func TestStatusProviderAttachTimeoutIsUnavailable(t *testing.T) {
	origTimeout := statusProviderCallTimeout
	origWarn := statusProviderTimeoutWarning
	t.Cleanup(func() {
		statusProviderCallTimeout = origTimeout
		statusProviderTimeoutWarning = origWarn
	})
	statusProviderCallTimeout = 10 * time.Millisecond
	statusProviderTimeoutWarning = func() {}

	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	wrapped := newBoundedStatusProvider(&attachProbeProvider{Provider: runtime.NewFake(), attached: true, gate: gate})

	attached, err := runtime.IsAttachedWithError(wrapped, "worker")
	if attached || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("IsAttachedWithError = (%v, %v), want (false, runtime unavailable) on timeout", attached, err)
	}
	if !statusProviderPartial(wrapped) {
		t.Fatal("statusProviderPartial = false, want true after attachment timeout")
	}
}

// memoCountingProvider counts read-only probes by method and arguments and
// answers from fixed values, so memoization tests can assert how often the
// base runtime was entered.
type memoCountingProvider struct {
	runtime.Provider
	mu       sync.Mutex
	calls    map[string]int
	failWith error
	running  bool
	attached bool
	liveness runtime.Liveness
	meta     string
	listed   []string
	last     time.Time
}

func newMemoCountingProvider() *memoCountingProvider {
	return &memoCountingProvider{
		Provider: runtime.NewFake(),
		calls:    map[string]int{},
		running:  true,
		attached: true,
		liveness: runtime.Liveness{Running: true, Alive: true},
		meta:     "meta-value",
		listed:   []string{"worker-1", "worker-2"},
		last:     time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC),
	}
}

func (p *memoCountingProvider) record(key string) {
	p.mu.Lock()
	p.calls[key]++
	p.mu.Unlock()
}

func (p *memoCountingProvider) count(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[key]
}

func (p *memoCountingProvider) IsRunning(name string) bool {
	p.record("IsRunning:" + name)
	return p.running
}

func (p *memoCountingProvider) IsAttached(name string) bool {
	p.record("IsAttached:" + name)
	return p.attached
}

func (p *memoCountingProvider) IsAttachedWithError(name string) (bool, error) {
	p.record("IsAttachedWithError:" + name)
	return p.attached, p.failWith
}

func (p *memoCountingProvider) ProcessAlive(name string, processNames []string) bool {
	p.record("ProcessAlive:" + name + ":" + strings.Join(processNames, ","))
	return true
}

func (p *memoCountingProvider) ObserveLiveness(name string, processNames []string) runtime.Liveness {
	p.record("ObserveLiveness:" + name + ":" + strings.Join(processNames, ","))
	return p.liveness
}

func (p *memoCountingProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	p.record("ObserveLivenessWithError:" + name + ":" + strings.Join(processNames, ","))
	return p.liveness, p.failWith
}

func (p *memoCountingProvider) GetMeta(name, key string) (string, error) {
	p.record("GetMeta:" + name + ":" + key)
	return p.meta, p.failWith
}

func (p *memoCountingProvider) ListRunning(prefix string) ([]string, error) {
	p.record("ListRunning:" + prefix)
	return p.listed, p.failWith
}

func (p *memoCountingProvider) GetLastActivity(name string) (time.Time, error) {
	p.record("GetLastActivity:" + name)
	return p.last, p.failWith
}

func TestStatusProviderMemoizesIdenticalProbesWithinPass(t *testing.T) {
	probes := []struct {
		name       string
		key        string // the base entry an identical repeat must share
		otherKey   string // the base entry a different argument must reach
		probe      func(sp runtime.Provider) string
		probeOther func(sp runtime.Provider) string
	}{
		{
			name: "IsRunning",
			key:  "IsRunning:worker", otherKey: "IsRunning:other",
			probe:      func(sp runtime.Provider) string { return fmt.Sprintf("%v", sp.IsRunning("worker")) },
			probeOther: func(sp runtime.Provider) string { return fmt.Sprintf("%v", sp.IsRunning("other")) },
		},
		{
			name: "IsAttached",
			key:  "IsAttached:worker", otherKey: "IsAttached:other",
			probe:      func(sp runtime.Provider) string { return fmt.Sprintf("%v", sp.IsAttached("worker")) },
			probeOther: func(sp runtime.Provider) string { return fmt.Sprintf("%v", sp.IsAttached("other")) },
		},
		{
			name: "IsAttachedWithError",
			key:  "IsAttachedWithError:worker", otherKey: "IsAttachedWithError:other",
			probe: func(sp runtime.Provider) string {
				attached, err := runtime.IsAttachedWithError(sp, "worker")
				return fmt.Sprintf("%v,%v", attached, err)
			},
			probeOther: func(sp runtime.Provider) string {
				attached, err := runtime.IsAttachedWithError(sp, "other")
				return fmt.Sprintf("%v,%v", attached, err)
			},
		},
		{
			name: "ProcessAlive",
			key:  "ProcessAlive:worker:claude", otherKey: "ProcessAlive:worker:codex",
			probe: func(sp runtime.Provider) string {
				return fmt.Sprintf("%v", sp.ProcessAlive("worker", []string{"claude"}))
			},
			probeOther: func(sp runtime.Provider) string {
				return fmt.Sprintf("%v", sp.ProcessAlive("worker", []string{"codex"}))
			},
		},
		{
			name: "ObserveLiveness",
			key:  "ObserveLiveness:worker:claude", otherKey: "ObserveLiveness:worker:codex",
			probe: func(sp runtime.Provider) string {
				return fmt.Sprintf("%v", runtime.ObserveLiveness(sp, "worker", []string{"claude"}))
			},
			probeOther: func(sp runtime.Provider) string {
				return fmt.Sprintf("%v", runtime.ObserveLiveness(sp, "worker", []string{"codex"}))
			},
		},
		{
			name: "ObserveLivenessWithError",
			key:  "ObserveLivenessWithError:worker:claude", otherKey: "ObserveLivenessWithError:worker:codex",
			probe: func(sp runtime.Provider) string {
				obs, err := runtime.ObserveLivenessWithError(sp, "worker", []string{"claude"})
				return fmt.Sprintf("%v,%v", obs, err)
			},
			probeOther: func(sp runtime.Provider) string {
				obs, err := runtime.ObserveLivenessWithError(sp, "worker", []string{"codex"})
				return fmt.Sprintf("%v,%v", obs, err)
			},
		},
		{
			name: "GetMeta",
			key:  "GetMeta:worker:k1", otherKey: "GetMeta:worker:k2",
			probe: func(sp runtime.Provider) string {
				v, err := sp.GetMeta("worker", "k1")
				return fmt.Sprintf("%q,%v", v, err)
			},
			probeOther: func(sp runtime.Provider) string {
				v, err := sp.GetMeta("worker", "k2")
				return fmt.Sprintf("%q,%v", v, err)
			},
		},
		{
			name: "ListRunning",
			key:  "ListRunning:", otherKey: "ListRunning:pre-",
			probe: func(sp runtime.Provider) string { v, err := sp.ListRunning(""); return fmt.Sprintf("%v,%v", v, err) },
			probeOther: func(sp runtime.Provider) string {
				v, err := sp.ListRunning("pre-")
				return fmt.Sprintf("%v,%v", v, err)
			},
		},
		{
			name: "GetLastActivity",
			key:  "GetLastActivity:worker", otherKey: "GetLastActivity:other",
			probe: func(sp runtime.Provider) string {
				v, err := sp.GetLastActivity("worker")
				return fmt.Sprintf("%v,%v", v, err)
			},
			probeOther: func(sp runtime.Provider) string {
				v, err := sp.GetLastActivity("other")
				return fmt.Sprintf("%v,%v", v, err)
			},
		},
	}

	for _, tc := range probes {
		t.Run(tc.name, func(t *testing.T) {
			base := newMemoCountingProvider()
			wrapped := newBoundedStatusProvider(base)

			first := tc.probe(wrapped)
			second := tc.probe(wrapped)
			if first != second {
				t.Fatalf("identical probes disagree: %q vs %q", first, second)
			}
			if got := base.count(tc.key); got != 1 {
				t.Fatalf("base entries for %s = %d, want 1 (identical read-only probes share one result per pass)", tc.key, got)
			}

			tc.probeOther(wrapped)
			if got := base.count(tc.key); got != 1 {
				t.Fatalf("base entries for %s = %d after a different-argument probe, want 1", tc.key, got)
			}
			if got := base.count(tc.otherKey); got != 1 {
				t.Fatalf("base entries for %s = %d, want 1 (different arguments reach the base)", tc.otherKey, got)
			}
		})
	}

	t.Run("ListRunningClone", func(t *testing.T) {
		base := newMemoCountingProvider()
		wrapped := newBoundedStatusProvider(base)
		first, err := wrapped.ListRunning("")
		if err != nil {
			t.Fatalf("ListRunning: %v", err)
		}
		first[0] = "corrupted"
		second, err := wrapped.ListRunning("")
		if err != nil {
			t.Fatalf("ListRunning repeat: %v", err)
		}
		if second[0] != "worker-1" {
			t.Fatalf("ListRunning repeat = %v, want the stored snapshot, not the caller's mutation", second)
		}
		if got := base.count("ListRunning:"); got != 1 {
			t.Fatalf("base ListRunning entries = %d, want 1", got)
		}
	})

	t.Run("BaseErrorIsMemoized", func(t *testing.T) {
		baseErr := fmt.Errorf("probe exploded: %w", runtime.ErrRuntimeUnavailable)
		errorProbes := []struct {
			name  string
			key   string
			probe func(sp runtime.Provider) error
		}{
			{"IsAttachedWithError", "IsAttachedWithError:worker", func(sp runtime.Provider) error { _, err := runtime.IsAttachedWithError(sp, "worker"); return err }},
			{"ObserveLivenessWithError", "ObserveLivenessWithError:worker:claude", func(sp runtime.Provider) error {
				_, err := runtime.ObserveLivenessWithError(sp, "worker", []string{"claude"})
				return err
			}},
			{"GetMeta", "GetMeta:worker:k", func(sp runtime.Provider) error { _, err := sp.GetMeta("worker", "k"); return err }},
			{"ListRunning", "ListRunning:", func(sp runtime.Provider) error { _, err := sp.ListRunning(""); return err }},
			{"GetLastActivity", "GetLastActivity:worker", func(sp runtime.Provider) error { _, err := sp.GetLastActivity("worker"); return err }},
		}
		for _, tc := range errorProbes {
			t.Run(tc.name, func(t *testing.T) {
				base := newMemoCountingProvider()
				base.failWith = baseErr
				wrapped := newBoundedStatusProvider(base)

				if err := tc.probe(wrapped); !errors.Is(err, baseErr) {
					t.Fatalf("first probe err = %v, want the base error", err)
				}
				if err := tc.probe(wrapped); !errors.Is(err, baseErr) {
					t.Fatalf("repeat probe err = %v, want the memoized base error", err)
				}
				if got := base.count(tc.key); got != 1 {
					t.Fatalf("base entries = %d, want 1 (a failed probe is a real observation for this pass)", got)
				}
			})
		}
	})
}

// listRunningCountingProvider counts ListRunning calls and delegates to a
// fake runtime.
type listRunningCountingProvider struct {
	runtime.Provider
	calls atomic.Int32
}

func (p *listRunningCountingProvider) ListRunning(prefix string) ([]string, error) {
	p.calls.Add(1)
	return p.Provider.ListRunning(prefix)
}

func TestCityStatusSnapshotListsRunningOncePerPass(t *testing.T) {
	base := &listRunningCountingProvider{Provider: runtime.NewFake()}
	sp := newBoundedStatusProvider(base)
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		// Three pool agents: two unlimited pools and one bounded singleton
		// pool, covering both pool-discovery branches that call ListRunning.
		Agents: []config.Agent{
			{Name: "fleet-a", MaxActiveSessions: intPtr(-1)},
			{Name: "fleet-b", MaxActiveSessions: intPtr(-1)},
			{Name: "solo", MaxActiveSessions: intPtr(1), MinActiveSessions: intPtr(1)},
		},
	}

	var stdout, stderr bytes.Buffer
	code := doCityStatusWithStoreAndSnapshot(sp, newFakeDrainOps(), cfg, "", nil, newSessionBeadSnapshot(nil), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := base.calls.Load(); got != 1 {
		t.Fatalf("base ListRunning calls = %d, want 1 (one status pass asks the runtime once)", got)
	}
}

// gatedStatusProbeProvider holds its probes at a gate so tests control when
// the base runtime answers.
type gatedStatusProbeProvider struct {
	runtime.Provider
	gate           chan struct{}
	livenessErr    error
	isRunningCalls atomic.Int32
	livenessCalls  atomic.Int32
}

func (p *gatedStatusProbeProvider) IsRunning(string) bool {
	p.isRunningCalls.Add(1)
	<-p.gate
	return true
}

func (p *gatedStatusProbeProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	p.livenessCalls.Add(1)
	<-p.gate
	return runtime.Liveness{Running: true, Alive: true}, p.livenessErr
}

func TestStatusProviderConcurrentCallersShareOneInFlightProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		origTimeout := statusProviderCallTimeout
		t.Cleanup(func() { statusProviderCallTimeout = origTimeout })
		// No per-call budget: the callers wait for the probe the test gates,
		// not for a timer.
		statusProviderCallTimeout = 0

		gate := make(chan struct{})
		base := &gatedStatusProbeProvider{Provider: runtime.NewFake(), gate: gate}
		wrapped := newBoundedStatusProvider(base)

		const callers = 8
		results := make([]bool, callers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results[i] = wrapped.IsRunning("worker")
			}()
		}
		close(start)
		// Every caller is now parked on the one in-flight probe.
		synctest.Wait()
		close(gate)
		wg.Wait()

		for i, got := range results {
			if !got {
				t.Fatalf("caller %d = false, want the shared probe's answer", i)
			}
		}
		if got := base.isRunningCalls.Load(); got != 1 {
			t.Fatalf("base IsRunning entries = %d, want 1 shared in-flight probe", got)
		}
	})
}

func TestStatusProviderTimedOutProbeServesLateAnswer(t *testing.T) {
	t.Run("IsRunning", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			origTimeout, origWarn := statusProviderCallTimeout, statusProviderTimeoutWarning
			t.Cleanup(func() {
				statusProviderCallTimeout = origTimeout
				statusProviderTimeoutWarning = origWarn
			})
			statusProviderCallTimeout = 10 * time.Millisecond
			var warnings atomic.Int32
			statusProviderTimeoutWarning = func() { warnings.Add(1) }

			gate := make(chan struct{})
			base := &gatedStatusProbeProvider{Provider: runtime.NewFake(), gate: gate}
			wrapped := newBoundedStatusProvider(base)

			if wrapped.IsRunning("worker") {
				t.Fatal("first IsRunning = true, want timeout fallback false")
			}
			if !statusProviderPartial(wrapped) {
				t.Fatal("partial = false, want true after the probe overran its budget")
			}
			close(gate)
			synctest.Wait() // the abandoned probe finishes and records its answer
			if !wrapped.IsRunning("worker") {
				t.Fatal("second IsRunning = false, want the first probe's late answer served without a new base call")
			}
			if got := base.isRunningCalls.Load(); got != 1 {
				t.Fatalf("base IsRunning entries = %d, want 1", got)
			}
			if got := warnings.Load(); got != 1 {
				t.Fatalf("timeout warnings = %d, want 1", got)
			}
		})
	})

	t.Run("ObserveLivenessWithError", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			origTimeout, origWarn := statusProviderCallTimeout, statusProviderTimeoutWarning
			t.Cleanup(func() {
				statusProviderCallTimeout = origTimeout
				statusProviderTimeoutWarning = origWarn
			})
			statusProviderCallTimeout = 10 * time.Millisecond
			var warnings atomic.Int32
			statusProviderTimeoutWarning = func() { warnings.Add(1) }

			gate := make(chan struct{})
			base := &gatedStatusProbeProvider{Provider: runtime.NewFake(), gate: gate}
			wrapped := newBoundedStatusProvider(base)

			obs, err := runtime.ObserveLivenessWithError(wrapped, "worker", []string{"claude"})
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("first observation err = %v, want runtime unavailable fallback", err)
			}
			if obs != (runtime.Liveness{}) {
				t.Fatalf("first observation = %+v, want zero liveness fallback", obs)
			}
			if !statusProviderPartial(wrapped) {
				t.Fatal("partial = false, want true after the probe overran its budget")
			}
			close(gate)
			synctest.Wait()
			obs, err = runtime.ObserveLivenessWithError(wrapped, "worker", []string{"claude"})
			if err != nil {
				t.Fatalf("second observation err = %v, want nil (late answer)", err)
			}
			if !obs.Running || !obs.Alive {
				t.Fatalf("second observation = %+v, want running+alive late answer", obs)
			}
			if got := base.livenessCalls.Load(); got != 1 {
				t.Fatalf("base liveness entries = %d, want 1", got)
			}
			if got := warnings.Load(); got != 1 {
				t.Fatalf("timeout warnings = %d, want 1", got)
			}
		})
	})
}

// passBudgetProbeProvider answers GetMeta instantly and holds IsRunning at a
// gate, modeling a runtime that hangs.
type passBudgetProbeProvider struct {
	runtime.Provider
	gate           chan struct{}
	isRunningCalls atomic.Int32
	getMetaCalls   atomic.Int32
}

func (p *passBudgetProbeProvider) IsRunning(string) bool {
	p.isRunningCalls.Add(1)
	<-p.gate
	return true
}

func (p *passBudgetProbeProvider) GetMeta(string, string) (string, error) {
	p.getMetaCalls.Add(1)
	return "before-stall", nil
}

func TestStatusProviderPassBudgetBoundsHungRuntime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		origTimeout, origPass, origWarn := statusProviderCallTimeout, statusPassTimeout, statusProviderTimeoutWarning
		t.Cleanup(func() {
			statusProviderCallTimeout = origTimeout
			statusPassTimeout = origPass
			statusProviderTimeoutWarning = origWarn
		})
		statusProviderCallTimeout = 20 * time.Millisecond
		statusPassTimeout = 60 * time.Millisecond
		statusProviderTimeoutWarning = func() {}

		gate := make(chan struct{})
		base := &passBudgetProbeProvider{Provider: runtime.NewFake(), gate: gate}
		wrapped := newBoundedStatusProvider(base)

		// Answered before the stall: still served after the budget is spent.
		if v, err := wrapped.GetMeta("w", "k"); err != nil || v != "before-stall" {
			t.Fatalf("GetMeta before stall = (%q, %v), want (before-stall, nil)", v, err)
		}

		// The first overrun starts the pass clock.
		if wrapped.IsRunning("hung") {
			t.Fatal("IsRunning on a hung runtime = true, want the timeout fallback")
		}
		if !statusProviderPartial(wrapped) {
			t.Fatal("partial = false, want true after the overrun")
		}

		time.Sleep(80 * time.Millisecond) // past the 60 ms pass budget

		before := time.Now()
		for i := range 50 {
			if wrapped.IsRunning(fmt.Sprintf("other-%d", i)) {
				t.Fatalf("IsRunning(other-%d) = true, want the fallback once the pass budget is spent", i)
			}
		}
		if elapsed := time.Since(before); elapsed != 0 {
			t.Fatalf("50 probes took %s of bubble time, want 0 (fallbacks without runtime calls)", elapsed)
		}
		if v, err := wrapped.GetMeta("w", "k"); err != nil || v != "before-stall" {
			t.Fatalf("GetMeta after stall = (%q, %v), want the pre-stall answer still served", v, err)
		}
		if got := base.isRunningCalls.Load(); got != 1 {
			t.Fatalf("base IsRunning entries = %d, want 1 (only the hung probe)", got)
		}
		if got := base.getMetaCalls.Load(); got != 1 {
			t.Fatalf("base GetMeta entries = %d, want 1", got)
		}

		close(gate)
		synctest.Wait() // let the hung probe finish so the bubble can close
	})
}

// slowAnswerProbeProvider answers every IsRunning after a delay shorter than
// the per-call budget.
type slowAnswerProbeProvider struct {
	runtime.Provider
	entries atomic.Int32
	delay   time.Duration
}

func (p *slowAnswerProbeProvider) IsRunning(string) bool {
	p.entries.Add(1)
	time.Sleep(p.delay)
	return true
}

func TestStatusProviderPassBudgetStartsAtFirstOverrun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		origTimeout, origPass := statusProviderCallTimeout, statusPassTimeout
		t.Cleanup(func() {
			statusProviderCallTimeout = origTimeout
			statusPassTimeout = origPass
		})
		statusProviderCallTimeout = 20 * time.Millisecond
		statusPassTimeout = 60 * time.Millisecond

		base := &slowAnswerProbeProvider{Provider: runtime.NewFake(), delay: 10 * time.Millisecond}
		wrapped := newBoundedStatusProvider(base)

		// Ten probes at 10 ms each outrun the 60 ms pass budget in total,
		// but none overruns its own 20 ms per-call budget.
		start := time.Now()
		for i := range 10 {
			if !wrapped.IsRunning(fmt.Sprintf("worker-%d", i)) {
				t.Fatalf("IsRunning(worker-%d) = false, want the probe's answer", i)
			}
		}
		if elapsed := time.Since(start); elapsed <= statusPassTimeout {
			t.Fatalf("pass took %s, want more than the %s budget (the budget must not apply without an overrun)", elapsed, statusPassTimeout)
		}
		if got := base.entries.Load(); got != 10 {
			t.Fatalf("base entries = %d, want 10 (every probe reached the runtime)", got)
		}
		if statusProviderPartial(wrapped) {
			t.Fatal("partial = true, want false (no probe overran its budget)")
		}
	})
}

// mutationCountingProvider wraps a Fake and counts IsRunning probes, so a
// test can tell whether a mutation through the wrapper dropped the memoized
// snapshot.
type mutationCountingProvider struct {
	*runtime.Fake
	isRunningCalls atomic.Int32
}

func (p *mutationCountingProvider) IsRunning(name string) bool {
	p.isRunningCalls.Add(1)
	return p.Fake.IsRunning(name)
}

func TestStatusProviderMutationsDropSnapshot(t *testing.T) {
	mutations := []struct {
		name    string
		canFail bool
		run     func(sp runtime.Provider) error
	}{
		{"Start", true, func(sp runtime.Provider) error {
			return sp.Start(context.Background(), "fresh", runtime.Config{Command: "true"})
		}},
		{"Stop", true, func(sp runtime.Provider) error { return sp.Stop("worker") }},
		{"Interrupt", true, func(sp runtime.Provider) error { return sp.Interrupt("worker") }},
		{"Attach", true, func(sp runtime.Provider) error { return sp.Attach("worker") }},
		{"Nudge", true, func(sp runtime.Provider) error { return sp.Nudge("worker", runtime.TextContent("wake")) }},
		{"SetMeta", true, func(sp runtime.Provider) error { return sp.SetMeta("worker", "k", "v") }},
		{"RemoveMeta", true, func(sp runtime.Provider) error { return sp.RemoveMeta("worker", "k") }},
		{"ClearScrollback", true, func(sp runtime.Provider) error { return sp.ClearScrollback("worker") }},
		{"CopyTo", true, func(sp runtime.Provider) error { return sp.CopyTo("worker", "/nonexistent-src", "dst") }},
		{"SendKeys", true, func(sp runtime.Provider) error { return sp.SendKeys("worker", "Enter") }},
		{"RunLive", true, func(sp runtime.Provider) error {
			return sp.RunLive("worker", runtime.Config{Command: "true"})
		}},
		{"Relaunch", true, func(sp runtime.Provider) error {
			return sp.(runtime.RelaunchProvider).Relaunch(context.Background(), "worker", runtime.Config{Command: "true"})
		}},
		{"Respond", true, func(sp runtime.Provider) error {
			return sp.(runtime.InteractionProvider).Respond("worker", runtime.InteractionResponse{RequestID: "r1", Action: "answer", Text: "ok"})
		}},
		// RouteACP has no base implementation here (the Fake lacks the
		// router), so it cannot fail; it must still drop the snapshot,
		// because rerouting changes which backend later probes reach.
		{"RouteACP", false, func(sp runtime.Provider) error {
			if router, ok := sp.(interface{ RouteACP(string) }); ok {
				router.RouteACP("worker")
			}
			return nil
		}},
	}

	for _, variant := range []struct {
		name string
		fail bool
	}{{"succeeds", false}, {"fails", true}} {
		for _, m := range mutations {
			t.Run(variant.name+"/"+m.name, func(t *testing.T) {
				var fake *runtime.Fake
				if variant.fail {
					fake = runtime.NewFailFake()
				} else {
					fake = runtime.NewFake()
				}
				base := &mutationCountingProvider{Fake: fake}
				if err := base.Start(context.Background(), "worker", runtime.Config{Command: "true"}); err != nil && !variant.fail {
					t.Fatalf("setup Start: %v", err)
				}
				if !variant.fail {
					// Respond needs a pending interaction to succeed.
					base.PendingInteractions = map[string]*runtime.PendingInteraction{
						"worker": {RequestID: "r1"},
					}
				}
				wrapped := newBoundedStatusProvider(base)

				wrapped.IsRunning("worker") // memoize the probe
				before := base.isRunningCalls.Load()
				err := m.run(wrapped)
				if variant.fail && m.canFail {
					if err == nil {
						t.Fatalf("%s on a failing runtime returned nil, want an error", m.name)
					}
				} else if err != nil {
					t.Fatalf("%s: %v", m.name, err)
				}
				wrapped.IsRunning("worker") // must re-enter the base
				if got := base.isRunningCalls.Load(); got != before+1 {
					t.Fatalf("base IsRunning calls after %s = %d, want %d (a mutation must drop the memoized snapshot)", m.name, got, before+1)
				}
			})
		}
	}
}

// slowProbeProvider answers every probe after a fixed delay, modeling a
// subprocess-backed runtime under host load.
type slowProbeProvider struct {
	runtime.Provider
	err   error
	delay time.Duration
}

func (p *slowProbeProvider) IsRunning(string) bool {
	time.Sleep(p.delay)
	return true
}

func (p *slowProbeProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	time.Sleep(p.delay)
	return runtime.Liveness{Running: true, Alive: true}, p.err
}

func (p *slowProbeProvider) IsAttachedWithError(string) (bool, error) {
	time.Sleep(p.delay)
	return false, p.err
}

func (p *slowProbeProvider) GetMeta(string, string) (string, error) {
	time.Sleep(p.delay)
	return "", p.err
}

func (p *slowProbeProvider) GetLastActivity(string) (time.Time, error) {
	time.Sleep(p.delay)
	return time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC), p.err
}

func TestCityStatusSlowProbesUnderDefaultLimitsStayDefinitive(t *testing.T) {
	origTimeout, origWarn := statusProviderCallTimeout, statusProviderTimeoutWarning
	t.Cleanup(func() {
		statusProviderCallTimeout = origTimeout
		statusProviderTimeoutWarning = origWarn
	})
	statusProviderCallTimeout = statusProviderCallTimeoutDefault
	var warnings atomic.Int32
	statusProviderTimeoutWarning = func() { warnings.Add(1) }

	base := &slowProbeProvider{Provider: runtime.NewFake(), delay: 120 * time.Millisecond}
	sp := newBoundedStatusProvider(base)
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents:    []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(1)}},
	}

	var stdout, stderr bytes.Buffer
	code := doCityStatusWithStoreAndSnapshot(sp, newFakeDrainOps(), cfg, "", nil, newSessionBeadSnapshot(nil), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "worker") {
		t.Fatalf("stdout = %q, want the worker row", out)
	}
	if strings.Contains(out, "partial") || strings.Contains(out, "unknown") {
		t.Fatalf("stdout = %q, want the worker rendered running with no partial-status fallback", out)
	}
	if got := warnings.Load(); got != 0 {
		t.Fatalf("timeout warnings = %d, want 0 at 120 ms per probe under the default call budget", got)
	}
	if statusProviderPartial(sp) {
		t.Fatal("statusProviderPartial = true, want a definitive pass")
	}
}

// One session's observation makes sequential bounded provider calls, so the
// observation budget must exceed two per-call budgets on every platform.
func TestStatusObservationBudgetExceedsTwoCallBudgets(t *testing.T) {
	if statusObservationTimeoutDefault <= 2*statusProviderCallTimeoutDefault {
		t.Fatalf("statusObservationTimeoutDefault %s does not exceed two per-call budgets (%s each)", statusObservationTimeoutDefault, statusProviderCallTimeoutDefault)
	}
}
