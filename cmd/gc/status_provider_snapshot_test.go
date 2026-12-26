package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

var errStatusProbeBoom = errors.New("status probe boom")

// countingStatusProvider answers every status probe from fixed values and
// counts base entries per method. gate, when set, holds every probe until it
// is closed; delay holds every probe that long, so set it only in a synctest
// bubble, where the wait is fake time; err is the error-bearing probes' error.
type countingStatusProvider struct {
	runtime.Provider
	gate  <-chan struct{}
	delay time.Duration
	err   error
	// mutationErr is every mutating method's result.
	mutationErr error

	mu    sync.Mutex
	calls map[string]int
}

func newCountingStatusProvider() *countingStatusProvider {
	return &countingStatusProvider{Provider: runtime.NewFake(), calls: map[string]int{}}
}

func (c *countingStatusProvider) enter(method string) {
	c.mu.Lock()
	c.calls[method]++
	c.mu.Unlock()
	if c.gate != nil {
		<-c.gate
	}
	if c.delay > 0 {
		<-time.After(c.delay)
	}
}

func (c *countingStatusProvider) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[method]
}

func (c *countingStatusProvider) IsRunning(string) bool {
	c.enter("IsRunning")
	return true
}

func (c *countingStatusProvider) IsAttached(string) bool {
	c.enter("IsAttached")
	return true
}

func (c *countingStatusProvider) IsAttachedWithError(string) (bool, error) {
	c.enter("IsAttachedWithError")
	return c.err == nil, c.err
}

func (c *countingStatusProvider) ProcessAlive(string, []string) bool {
	c.enter("ProcessAlive")
	return true
}

func (c *countingStatusProvider) ObserveLiveness(string, []string) runtime.Liveness {
	c.enter("ObserveLiveness")
	return runtime.Liveness{Running: true, Alive: true}
}

func (c *countingStatusProvider) ObserveLivenessWithError(string, []string) (runtime.Liveness, error) {
	c.enter("ObserveLivenessWithError")
	if c.err != nil {
		return runtime.Liveness{}, c.err
	}
	return runtime.Liveness{Running: true, Alive: true}, nil
}

func (c *countingStatusProvider) GetMeta(name, key string) (string, error) {
	c.enter("GetMeta")
	if c.err != nil {
		return "", c.err
	}
	return name + "=" + key, nil
}

func (c *countingStatusProvider) ListRunning(prefix string) ([]string, error) {
	c.enter("ListRunning")
	if c.err != nil {
		return nil, c.err
	}
	return []string{prefix + "one", prefix + "two"}, nil
}

func (c *countingStatusProvider) GetLastActivity(string) (time.Time, error) {
	c.enter("GetLastActivity")
	if c.err != nil {
		return time.Time{}, c.err
	}
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), nil
}

// statusProbeCall issues one memoized probe through a wrapper and returns its
// answer and error (nil for the bool-only probes).
type statusProbeCall func(sp runtime.Provider) (any, error)

type statusProbeCase struct {
	method string
	// errorBearing marks probes that return the base error.
	errorBearing bool
	call         statusProbeCall
	// other is the same method with different arguments.
	other statusProbeCall
}

func memoizedStatusProbeCases() []statusProbeCase {
	return []statusProbeCase{
		{
			method: "IsRunning",
			call:   func(sp runtime.Provider) (any, error) { return sp.IsRunning("a"), nil },
			other:  func(sp runtime.Provider) (any, error) { return sp.IsRunning("b"), nil },
		},
		{
			method: "IsAttached",
			call:   func(sp runtime.Provider) (any, error) { return sp.IsAttached("a"), nil },
			other:  func(sp runtime.Provider) (any, error) { return sp.IsAttached("b"), nil },
		},
		{
			method:       "IsAttachedWithError",
			errorBearing: true,
			call:         func(sp runtime.Provider) (any, error) { return runtime.IsAttachedWithError(sp, "a") },
			other:        func(sp runtime.Provider) (any, error) { return runtime.IsAttachedWithError(sp, "b") },
		},
		{
			method: "ProcessAlive",
			call:   func(sp runtime.Provider) (any, error) { return sp.ProcessAlive("a", []string{"x", "y"}), nil },
			other:  func(sp runtime.Provider) (any, error) { return sp.ProcessAlive("a", []string{"xy"}), nil },
		},
		{
			method: "ObserveLiveness",
			call:   func(sp runtime.Provider) (any, error) { return runtime.ObserveLiveness(sp, "a", []string{"x"}), nil },
			other:  func(sp runtime.Provider) (any, error) { return runtime.ObserveLiveness(sp, "a", []string{"y"}), nil },
		},
		{
			method:       "ObserveLivenessWithError",
			errorBearing: true,
			call: func(sp runtime.Provider) (any, error) {
				return runtime.ObserveLivenessWithError(sp, "a", []string{"x"})
			},
			other: func(sp runtime.Provider) (any, error) {
				return runtime.ObserveLivenessWithError(sp, "b", []string{"x"})
			},
		},
		{
			method:       "GetMeta",
			errorBearing: true,
			call:         func(sp runtime.Provider) (any, error) { return sp.GetMeta("a", "k") },
			other:        func(sp runtime.Provider) (any, error) { return sp.GetMeta("a", "other") },
		},
		{
			method:       "ListRunning",
			errorBearing: true,
			call:         func(sp runtime.Provider) (any, error) { return sp.ListRunning("") },
			other:        func(sp runtime.Provider) (any, error) { return sp.ListRunning("p-") },
		},
		{
			method:       "GetLastActivity",
			errorBearing: true,
			call:         func(sp runtime.Provider) (any, error) { return sp.GetLastActivity("a") },
			other:        func(sp runtime.Provider) (any, error) { return sp.GetLastActivity("b") },
		},
	}
}

func TestStatusProviderMemoizesEachReadOnlyProbe(t *testing.T) {
	for _, tc := range memoizedStatusProbeCases() {
		t.Run(tc.method, func(t *testing.T) {
			base := newCountingStatusProvider()
			sp := newBoundedStatusProvider(base)

			first, firstErr := tc.call(sp)
			second, secondErr := tc.call(sp)
			if firstErr != nil || secondErr != nil {
				t.Fatalf("errors = (%v, %v), want none", firstErr, secondErr)
			}
			if !reflect.DeepEqual(first, second) {
				t.Fatalf("repeat answer = %#v, want %#v", second, first)
			}
			if got := base.count(tc.method); got != 1 {
				t.Fatalf("base %s calls after a repeat = %d, want 1", tc.method, got)
			}
			if _, err := tc.other(sp); err != nil {
				t.Fatalf("other-argument probe: %v", err)
			}
			if got := base.count(tc.method); got != 2 {
				t.Fatalf("base %s calls after a different argument = %d, want 2", tc.method, got)
			}
		})
		if !tc.errorBearing {
			continue
		}
		t.Run(tc.method+"/error", func(t *testing.T) {
			base := newCountingStatusProvider()
			base.err = errStatusProbeBoom
			sp := newBoundedStatusProvider(base)

			for i := 0; i < 2; i++ {
				if _, err := tc.call(sp); !errors.Is(err, errStatusProbeBoom) {
					t.Fatalf("call #%d error = %v, want %v", i, err, errStatusProbeBoom)
				}
			}
			if got := base.count(tc.method); got != 1 {
				t.Fatalf("base %s calls after a repeated failing probe = %d, want 1", tc.method, got)
			}
		})
	}
}

func TestStatusProviderListRunningAnswerIsNotSharedMutably(t *testing.T) {
	sp := newBoundedStatusProvider(newCountingStatusProvider())
	first, err := sp.ListRunning("")
	if err != nil {
		t.Fatal(err)
	}
	first[0] = "mutated"
	second, err := sp.ListRunning("")
	if err != nil {
		t.Fatal(err)
	}
	if second[0] != "one" {
		t.Fatalf("second ListRunning = %v, want the runtime's answer unaffected by a caller's edit", second)
	}
}

func TestCityStatusSnapshotListsRunningOncePerPass(t *testing.T) {
	base := newCountingStatusProvider()
	sp := newBoundedStatusProvider(base)
	cfg := &config.City{
		Workspace: config.Workspace{Name: "city"},
		Agents: []config.Agent{
			{Name: "alpha", MaxActiveSessions: intPtr(-1)},
			{Name: "beta", MaxActiveSessions: intPtr(-1)},
			{Name: "gamma", MaxActiveSessions: intPtr(1), MinActiveSessions: intPtr(1)},
		},
	}

	var stdout, stderr bytes.Buffer
	if code := doCityStatusWithStoreAndSnapshot(sp, newFakeDrainOps(), cfg, "", nil, newSessionBeadSnapshot(nil), &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := base.count("ListRunning"); got != 1 {
		t.Fatalf("base ListRunning calls in one status pass = %d, want 1", got)
	}
}

func TestStatusProviderConcurrentCallersShareOneInFlightProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		base := newCountingStatusProvider()
		base.gate = gate
		sp := newBoundedStatusProvider(base)

		const callers = 8
		answers := make(chan bool, callers)
		for i := 0; i < callers; i++ {
			go func() { answers <- sp.IsRunning("a") }()
		}
		synctest.Wait()
		close(gate)
		for i := 0; i < callers; i++ {
			if !<-answers {
				t.Fatalf("caller %d got false, want the base's answer true", i)
			}
		}
		if got := base.count("IsRunning"); got != 1 {
			t.Fatalf("base IsRunning entries = %d, want 1 shared by %d callers", got, callers)
		}
		if statusProviderPartial(sp) {
			t.Fatal("pass marked partial, want complete")
		}
	})
}

func TestStatusProviderTimedOutProbeServesLateAnswer(t *testing.T) {
	cases := []struct {
		method   string
		call     statusProbeCall
		fallback func(t *testing.T, got any, err error)
		real     func(t *testing.T, got any, err error)
	}{
		{
			method: "IsRunning",
			call:   func(sp runtime.Provider) (any, error) { return sp.IsRunning("a"), nil },
			fallback: func(t *testing.T, got any, _ error) {
				if got != false {
					t.Fatalf("timed-out IsRunning = %v, want fallback false", got)
				}
			},
			real: func(t *testing.T, got any, _ error) {
				if got != true {
					t.Fatalf("late IsRunning = %v, want the base's answer true", got)
				}
			},
		},
		{
			method: "ObserveLivenessWithError",
			call: func(sp runtime.Provider) (any, error) {
				return runtime.ObserveLivenessWithError(sp, "a", nil)
			},
			fallback: func(t *testing.T, got any, err error) {
				if got != (runtime.Liveness{}) || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
					t.Fatalf("timed-out ObserveLivenessWithError = (%+v, %v), want (zero, runtime unavailable)", got, err)
				}
			},
			real: func(t *testing.T, got any, err error) {
				if got != (runtime.Liveness{Running: true, Alive: true}) || err != nil {
					t.Fatalf("late ObserveLivenessWithError = (%+v, %v), want (running+alive, nil)", got, err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				setStatusProviderCallTimeoutForTest(t, 20*time.Millisecond)
				var warnings atomic.Int32
				setStatusProviderTimeoutWarningForTest(t, func() { warnings.Add(1) })

				gate := make(chan struct{})
				base := newCountingStatusProvider()
				base.gate = gate
				sp := newBoundedStatusProvider(base)

				got, err := tc.call(sp)
				tc.fallback(t, got, err)
				if !statusProviderPartial(sp) {
					t.Fatal("pass not partial after a probe overran its limit")
				}
				close(gate)
				synctest.Wait()

				got, err = tc.call(sp)
				tc.real(t, got, err)
				if n := base.count(tc.method); n != 1 {
					t.Fatalf("base %s entries = %d, want 1: the late answer serves the next caller", tc.method, n)
				}
				if n := warnings.Load(); n != 1 {
					t.Fatalf("warnings = %d, want 1", n)
				}
			})
		})
	}
}

// A running session whose runtime answers every probe just inside the per-call
// limit, as a fork+exec provider can on a loaded host, renders as running
// under the default limits: the observation bound leaves room for every
// bounded provider call a running session's observation makes in sequence.
func TestCityStatusDefaultLimitsTolerateSlowProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var warnings atomic.Int32
		setStatusProviderTimeoutWarningForTest(t, func() { warnings.Add(1) })

		base := newCountingStatusProvider()
		base.delay = statusProviderCallTimeoutDefault * 9 / 10
		sp := newBoundedStatusProvider(base)
		cfg := &config.City{
			Workspace: config.Workspace{Name: "city"},
			Agents:    []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(1)}},
		}

		var stdout, stderr bytes.Buffer
		code := doCityStatusWithStoreAndSnapshot(sp, newFakeDrainOps(), cfg, "", nil, newSessionBeadSnapshot(nil), &stdout, &stderr)
		// An observation the bound gave up on keeps probing in the background.
		// Let it finish inside the bubble: fake time stops once this function
		// returns, so a straggler would deadlock the bubble instead of letting
		// the checks below fail.
		<-time.After(statusObservationProviderCalls * base.delay)
		synctest.Wait()

		if code != 0 {
			t.Fatalf("code = %d, want 0; stderr=%s", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "running") || strings.Contains(out, "partial") {
			t.Fatalf("stdout = %q, want worker running and no partial status; stderr=%s", out, stderr.String())
		}
		if n := warnings.Load(); n != 0 || statusProviderPartial(sp) {
			t.Fatalf("warnings = %d, partial = %v; want a complete pass; stderr=%s", n, statusProviderPartial(sp), stderr.String())
		}
		if got := base.total(); got != statusObservationProviderCalls {
			t.Fatalf("base provider calls in a one-session status pass = %d, want statusObservationProviderCalls (%d): "+
				"keep the count in step with the bounded calls the observation makes", got, statusObservationProviderCalls)
		}
	})
}

func setStatusProviderCallTimeoutForTest(t *testing.T, d time.Duration) {
	t.Helper()
	orig := statusProviderCallTimeout
	t.Cleanup(func() { statusProviderCallTimeout = orig })
	statusProviderCallTimeout = d
}

func setStatusProviderTimeoutWarningForTest(t *testing.T, warn func()) {
	t.Helper()
	orig := statusProviderTimeoutWarning
	t.Cleanup(func() { statusProviderTimeoutWarning = orig })
	statusProviderTimeoutWarning = warn
}

func (c *countingStatusProvider) total() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, v := range c.calls {
		n += v
	}
	return n
}

func (c *countingStatusProvider) Peek(string, int) (string, error) {
	c.enter("Peek")
	return "output", c.err
}

func setStatusPassTimeoutForTest(t *testing.T, d time.Duration) {
	t.Helper()
	orig := statusPassTimeout
	t.Cleanup(func() { statusPassTimeout = orig })
	statusPassTimeout = d
}

func setStatusPassBudgetWarningForTest(t *testing.T, warn func()) {
	t.Helper()
	orig := statusPassBudgetWarning
	t.Cleanup(func() { statusPassBudgetWarning = orig })
	statusPassBudgetWarning = warn
}

func TestStatusProviderPassBudgetBoundsHungRuntime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		setStatusProviderCallTimeoutForTest(t, 20*time.Millisecond)
		setStatusPassTimeoutForTest(t, 60*time.Millisecond)
		var timeoutWarnings, budgetWarnings atomic.Int32
		setStatusProviderTimeoutWarningForTest(t, func() { timeoutWarnings.Add(1) })
		setStatusPassBudgetWarningForTest(t, func() { budgetWarnings.Add(1) })

		base := newCountingStatusProvider()
		sp := newBoundedStatusProvider(base)
		if got, err := sp.GetMeta("w", "k"); got != "w=k" || err != nil {
			t.Fatalf("GetMeta before the stall = (%q, %v), want (\"w=k\", nil)", got, err)
		}

		gate := make(chan struct{})
		defer close(gate)
		base.gate = gate
		if sp.IsRunning("a") {
			t.Fatal("hung IsRunning = true, want fallback false")
		}
		if n := budgetWarnings.Load(); n != 0 {
			t.Fatalf("budget warnings after the first overrun = %d, want 0: the probe timed out on its own limit", n)
		}
		<-time.After(80 * time.Millisecond)

		entered := base.total()
		start := time.Now()
		for i := 0; i < 50; i++ {
			if sp.IsRunning(fmt.Sprintf("s%d", i)) {
				t.Fatalf("IsRunning(s%d) = true after the pass budget, want fallback false", i)
			}
		}
		if sp.IsRunning("a") {
			t.Fatal("in-flight IsRunning(a) = true after the pass budget, want fallback false")
		}
		if got, err := runtime.ObserveLivenessWithError(sp, "b", nil); got != (runtime.Liveness{}) || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
			t.Fatalf("ObserveLivenessWithError after the pass budget = (%+v, %v), want (zero, runtime unavailable)", got, err)
		}
		if got, err := sp.Peek("b", 10); got != "" || err != nil {
			t.Fatalf("Peek after the pass budget = (%q, %v), want fallback (\"\", nil)", got, err)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("probes after the pass budget waited %s, want none", elapsed)
		}
		if got := base.total(); got != entered {
			t.Fatalf("base entries after the pass budget = %d, want %d: no new runtime calls", got, entered)
		}
		if !statusProviderPartial(sp) {
			t.Fatal("pass not partial after the pass budget was spent")
		}
		if got, err := sp.GetMeta("w", "k"); got != "w=k" || err != nil {
			t.Fatalf("GetMeta after the stall = (%q, %v), want the answer obtained before it", got, err)
		}
		if got, want := [2]int32{timeoutWarnings.Load(), budgetWarnings.Load()}, [2]int32{1, 1}; got != want {
			t.Fatalf("(timeout, budget) warnings = %v, want %v: one for the stall, one for the probes the spent budget answered", got, want)
		}
	})
}

func TestStatusProviderPassBudgetStartsAtFirstOverrun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		setStatusProviderCallTimeoutForTest(t, 20*time.Millisecond)
		setStatusPassTimeoutForTest(t, 60*time.Millisecond)
		setStatusProviderTimeoutWarningForTest(t, func() {})
		var budgetWarnings atomic.Int32
		setStatusPassBudgetWarningForTest(t, func() { budgetWarnings.Add(1) })

		base := newCountingStatusProvider()
		base.delay = 10 * time.Millisecond
		sp := newBoundedStatusProvider(base)

		start := time.Now()
		const probes = 20
		for i := 0; i < probes; i++ {
			if !sp.IsRunning(fmt.Sprintf("s%d", i)) {
				t.Fatalf("IsRunning(s%d) = false, want the base's answer", i)
			}
		}
		if elapsed := time.Since(start); elapsed <= statusPassTimeout {
			t.Fatalf("pass took %s, want longer than the pass budget %s", elapsed, statusPassTimeout)
		}
		if got := base.count("IsRunning"); got != probes {
			t.Fatalf("base IsRunning entries = %d, want %d", got, probes)
		}
		if statusProviderPartial(sp) {
			t.Fatal("pass marked partial, want complete: no probe overran its limit")
		}
		if n := budgetWarnings.Load(); n != 0 {
			t.Fatalf("budget warnings = %d, want 0: no probe overran its limit", n)
		}
	})
}

func (c *countingStatusProvider) mutate(method string) error {
	c.enter(method)
	return c.mutationErr
}

func (c *countingStatusProvider) Start(context.Context, string, runtime.Config) error {
	return c.mutate("Start")
}
func (c *countingStatusProvider) Stop(string) error      { return c.mutate("Stop") }
func (c *countingStatusProvider) Interrupt(string) error { return c.mutate("Interrupt") }
func (c *countingStatusProvider) Attach(string) error    { return c.mutate("Attach") }
func (c *countingStatusProvider) Nudge(string, []runtime.ContentBlock) error {
	return c.mutate("Nudge")
}

func (c *countingStatusProvider) SetMeta(string, string, string) error { return c.mutate("SetMeta") }

func (c *countingStatusProvider) RemoveMeta(string, string) error { return c.mutate("RemoveMeta") }

func (c *countingStatusProvider) ClearScrollback(string) error        { return c.mutate("ClearScrollback") }
func (c *countingStatusProvider) CopyTo(string, string, string) error { return c.mutate("CopyTo") }
func (c *countingStatusProvider) SendKeys(string, ...string) error    { return c.mutate("SendKeys") }

func (c *countingStatusProvider) RunLive(string, runtime.Config) error { return c.mutate("RunLive") }

func (c *countingStatusProvider) Relaunch(context.Context, string, runtime.Config) error {
	return c.mutate("Relaunch")
}

func (c *countingStatusProvider) Pending(string) (*runtime.PendingInteraction, error) {
	c.enter("Pending")
	return &runtime.PendingInteraction{}, c.err
}

func (c *countingStatusProvider) Respond(string, runtime.InteractionResponse) error {
	return c.mutate("Respond")
}
func (c *countingStatusProvider) RouteACP(string) { _ = c.mutate("RouteACP") }

func TestStatusProviderMutationDropsSnapshot(t *testing.T) {
	mutations := []struct {
		method string
		call   func(sp runtime.Provider) error
	}{
		{"Start", func(sp runtime.Provider) error { return sp.Start(context.Background(), "a", runtime.Config{}) }},
		{"Stop", func(sp runtime.Provider) error { return sp.Stop("a") }},
		{"Interrupt", func(sp runtime.Provider) error { return sp.Interrupt("a") }},
		{"Attach", func(sp runtime.Provider) error { return sp.Attach("a") }},
		{"Nudge", func(sp runtime.Provider) error { return sp.Nudge("a", nil) }},
		{"SetMeta", func(sp runtime.Provider) error { return sp.SetMeta("a", "k", "v") }},
		{"RemoveMeta", func(sp runtime.Provider) error { return sp.RemoveMeta("a", "k") }},
		{"ClearScrollback", func(sp runtime.Provider) error { return sp.ClearScrollback("a") }},
		{"CopyTo", func(sp runtime.Provider) error { return sp.CopyTo("a", "src", "dst") }},
		{"SendKeys", func(sp runtime.Provider) error { return sp.SendKeys("a", "Enter") }},
		{"RunLive", func(sp runtime.Provider) error { return sp.RunLive("a", runtime.Config{}) }},
		{"Relaunch", func(sp runtime.Provider) error {
			return sp.(runtime.RelaunchProvider).Relaunch(context.Background(), "a", runtime.Config{})
		}},
		{"Respond", func(sp runtime.Provider) error {
			return sp.(runtime.InteractionProvider).Respond("a", runtime.InteractionResponse{})
		}},
		{"RouteACP", func(sp runtime.Provider) error {
			sp.(interface{ RouteACP(string) }).RouteACP("a")
			return nil
		}},
	}
	for _, m := range mutations {
		for _, outcome := range []struct {
			name string
			err  error
		}{{"succeeds", nil}, {"fails", errStatusProbeBoom}} {
			t.Run(m.method+"/"+outcome.name, func(t *testing.T) {
				base := newCountingStatusProvider()
				base.mutationErr = outcome.err
				sp := newBoundedStatusProvider(base)

				sp.IsRunning("a")
				if err := m.call(sp); m.method != "RouteACP" && !errors.Is(err, outcome.err) {
					t.Fatalf("%s error = %v, want %v", m.method, err, outcome.err)
				}
				if got := base.count(m.method); got != 1 {
					t.Fatalf("base %s calls = %d, want 1", m.method, got)
				}
				sp.IsRunning("a")
				if got := base.count("IsRunning"); got != 2 {
					t.Fatalf("base IsRunning calls after %s = %d, want 2: a mutation drops the snapshot", m.method, got)
				}
			})
		}
	}
}
