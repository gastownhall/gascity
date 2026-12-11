// Package runtimetest provides a conformance test suite for [runtime.Provider]
// implementations. Each implementation's test file calls [RunProviderTests]
// with its own factory function, mirroring the beadstest pattern.
//
// The suite is split into two composable sub-suites:
//   - [RunLifecycleTests] — tests that start/stop sessions (groups 1, 3, 6)
//   - [RunSessionTests] — tests that operate on an already-running session (groups 2, 4, 5)
//
// [RunProviderTests] composes both for backward compatibility. Slow providers
// (e.g., Kubernetes) can call the sub-suites directly to share a single
// session across the metadata/observation/signaling tests.
package runtimetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// Factory creates a (provider, config, sessionName) tuple for a single test.
// The provider may be shared across tests; config and name must be unique.
// The conformance runner reports cleanup failures and stops every successfully
// started session. Factories should register only teardown that is distinct
// from Provider.Stop, except for a documented provider whose failed Start can
// leave partial resources and therefore still needs temporary fallback cleanup.
type Factory func(t *testing.T) (runtime.Provider, runtime.Config, string)

// Options customizes provider conformance behavior for implementations whose
// integration environment can fail before the provider behavior under test
// begins, such as an external runtime daemon being killed by the CI host.
type Options struct {
	// SkipStartError classifies Start errors that should skip the current
	// subtest instead of failing the provider conformance suite.
	SkipStartError func(error) (reason string, ok bool)

	// DuplicateStartReconnects declares that this provider's Start
	// intentionally treats a second Start call for an already-running
	// session name as a reconnect to the existing durable session rather
	// than an error -- e.g. a provider backed by a durable,
	// externally-addressable substrate meant to survive local-process
	// restarts. When true, Start_DuplicateReturnsError instead asserts the
	// second Start succeeds and the session is still reported running.
	DuplicateStartReconnects bool

	// NudgeUnsupported declares that this provider has no input channel
	// (subprocess). Nudge_RunningSession and FencedInput_MatchingFenceDelivers
	// then require runtime.ErrNudgeUnsupported instead of a delivery, because
	// a nil answer would read as delivered. Every other provider leaves it
	// false and is held to real delivery.
	NudgeUnsupported bool
}

// RunProviderTests runs the full conformance suite against a Provider.
// newSession returns a (provider, config, sessionName) tuple per test.
// The provider may be shared across tests; config and name must be unique.
func RunProviderTests(t *testing.T, newSession Factory) {
	t.Helper()

	RunProviderTestsWithOptions(t, newSession, Options{})
}

// RunProviderTestsWithOptions runs the full conformance suite against a
// Provider with implementation-specific test behavior.
func RunProviderTestsWithOptions(t *testing.T, newSession Factory, opts Options) {
	t.Helper()

	RunLifecycleTestsWithOptions(t, newSession, opts)

	t.Run("SharedSession", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start shared session")
		runSessionTests(t, sp, cfg, name, opts)
	})
}

// RunLifecycleTests runs conformance tests that start and stop their own
// sessions: lifecycle (group 1), discovery (group 3), and process-alive
// (group 6). Each test creates a fresh session via the factory.
func RunLifecycleTests(t *testing.T, newSession Factory) {
	t.Helper()

	RunLifecycleTestsWithOptions(t, newSession, Options{})
}

// RunLifecycleTestsWithOptions runs lifecycle/discovery/process-alive
// conformance tests with implementation-specific test behavior.
func RunLifecycleTestsWithOptions(t *testing.T, newSession Factory, opts Options) {
	t.Helper()

	// --- Group 1: Lifecycle ---

	t.Run("Start_CreatesRunningSession", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")

		if !sp.IsRunning(name) {
			t.Error("IsRunning = false after Start, want true")
		}
	})

	t.Run("Start_DuplicateReturnsError", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "first Start")

		err := startWithCleanup(t, sp, name, cfg)
		if opts.DuplicateStartReconnects {
			if err != nil {
				t.Errorf("second Start should reconnect without error, got: %v", err)
			}
			if !sp.IsRunning(name) {
				t.Error("IsRunning = false after duplicate Start reconnect, want true")
			}
			return
		}
		if err == nil {
			t.Error("second Start should return error for duplicate name")
		}
	})

	t.Run("Start_ConcurrentDistinctSessions", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		_, cfg2, name2 := newSession(t)
		_, cfg3, name3 := newSession(t)
		names := []string{name1, name2, name3}
		cfgs := []runtime.Config{cfg1, cfg2, cfg3}
		errs := make([]error, len(names))
		var wg sync.WaitGroup
		for i := range names {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = sp.Start(context.Background(), names[i], cfgs[i])
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err == nil {
				registerStopCleanup(t, sp, names[i])
			}
		}
		for i, err := range errs {
			if err != nil {
				handleStartError(t, opts, err, fmt.Sprintf("concurrent Start(%s)", names[i]))
			}
			if !sp.IsRunning(names[i]) {
				t.Fatalf("IsRunning(%s) = false after concurrent Start", names[i])
			}
		}
	})

	t.Run("Stop_MakesSessionNotRunning", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")
		if err := sp.Stop(name); err != nil {
			t.Fatalf("Stop: %v", err)
		}

		if sp.IsRunning(name) {
			t.Error("IsRunning = true after Stop, want false")
		}
	})

	// Optional capability: a provider that reports liveness with an error must
	// answer a session it stopped as confirmed absent, never as "unknown".
	t.Run("ObserveLivenessWithError_StoppedIsAbsent", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		observer, ok := sp.(runtime.LivenessObserverWithError)
		if !ok {
			return
		}
		startOrSkip(t, opts, sp, name, cfg, "Start")
		if err := sp.Stop(name); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		obs, err := observer.ObserveLivenessWithError(name, nil)
		if err != nil {
			t.Fatalf("ObserveLivenessWithError after Stop: %v, want confirmed absence (nil error)", err)
		}
		if obs.Running || obs.Alive {
			t.Errorf("ObserveLivenessWithError after Stop = %+v, want absent", obs)
		}
	})

	// v2's start (CONTRACT v5 S1): a provider v2 starts on, one that reads
	// fresh, refuses a FreshOnly start over a name it holds with
	// ErrSessionExists, and leaves the session it holds running.
	t.Run("Start_FreshOnlyRefusesAHeldName", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		if !runtime.FreshReadable(sp) {
			return
		}
		startOrSkip(t, opts, sp, name, cfg, "Start")
		fresh := cfg
		fresh.FreshOnly = true
		if err := sp.Start(context.Background(), name, fresh); !errors.Is(err, runtime.ErrSessionExists) {
			t.Errorf("FreshOnly Start over a held name = %v, want ErrSessionExists", err)
		}
		if !sp.IsRunning(name) {
			t.Error("the refused FreshOnly Start stopped the session it found")
		}
	})

	// An attested listing (runtime.ListRunningWithAttestation) is proof of
	// absence: it lists a started session, and does not list it once
	// stopped.
	t.Run("ListRunning_AttestedAfterStartAndStop", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		if !runtime.ListRunningAttested(sp) {
			return
		}
		startOrSkip(t, opts, sp, name, cfg, "Start")
		names, attested, err := runtime.ListRunningWithAttestation(sp, name)
		if err != nil || !attested || !contains(names, name) {
			t.Fatalf("attested listing after Start = %v (attested %v), %v; want %q listed", names, attested, err, name)
		}
		if err := sp.Stop(name); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		names, attested, err = runtime.ListRunningWithAttestation(sp, name)
		if err != nil || !attested || contains(names, name) {
			t.Errorf("attested listing after Stop = %v (attested %v), %v; want %q absent", names, attested, err, name)
		}
	})

	// Stop answers a missing session with nil only while the provider can see
	// its inventory. The running sentinel holds the provider's backend up, so
	// the never-started name is a missing session on a responsive provider.
	t.Run("Stop_Idempotent_NotRunning", func(t *testing.T) {
		sp, cfg, sentinel := newSession(t)
		startOrSkip(t, opts, sp, sentinel, cfg, "Start sentinel")
		if err := sp.Stop("never-started-conformance-session"); err != nil {
			t.Errorf("Stop on never-started session beside running %q: %v", sentinel, err)
		}
	})

	// A provider whose backend is not running at all may report that from
	// Stop rather than certify absence — tmux does when it has no server — so
	// the never-started case on a fresh provider is the teardown contract:
	// runtime.StopForCleanup must find nothing left to fail on.
	t.Run("StopForCleanup_NeverStarted", func(t *testing.T) {
		sp, _, _ := newSession(t)
		if err := runtime.StopForCleanup(sp, "never-started-conformance-session"); err != nil {
			t.Errorf("StopForCleanup on never-started session: %v", err)
		}
	})

	// Both Stops are held to the strict contract. Stopping a provider's last
	// session must leave its backend responsive — tmux keeps an empty server up
	// (exit-empty off) — so the second Stop meets a missing session on a
	// responsive provider.
	t.Run("Stop_Idempotent_AlreadyStopped", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")
		if err := sp.Stop(name); err != nil {
			t.Fatalf("first Stop: %v", err)
		}
		if err := sp.Stop(name); err != nil {
			t.Errorf("second Stop should be idempotent: %v", err)
		}
	})

	t.Run("Stop_ConcurrentDistinctSessions", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		_, cfg2, name2 := newSession(t)
		_, cfg3, name3 := newSession(t)
		names := []string{name1, name2, name3}
		cfgs := []runtime.Config{cfg1, cfg2, cfg3}
		for i := range names {
			startOrSkip(t, opts, sp, names[i], cfgs[i], fmt.Sprintf("Start(%s)", names[i]))
		}
		errs := make([]error, len(names))
		var wg sync.WaitGroup
		for i := range names {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = sp.Stop(names[i])
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("concurrent Stop(%s): %v", names[i], err)
			}
			if sp.IsRunning(names[i]) {
				t.Fatalf("IsRunning(%s) = true after concurrent Stop", names[i])
			}
		}
	})

	t.Run("Interrupt_ConcurrentDistinctSessions", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		_, cfg2, name2 := newSession(t)
		_, cfg3, name3 := newSession(t)
		names := []string{name1, name2, name3}
		cfgs := []runtime.Config{cfg1, cfg2, cfg3}
		for i := range names {
			startOrSkip(t, opts, sp, names[i], cfgs[i], fmt.Sprintf("Start(%s)", names[i]))
		}
		errs := make([]error, len(names))
		var wg sync.WaitGroup
		for i := range names {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = sp.Interrupt(names[i])
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("concurrent Interrupt(%s): %v", names[i], err)
			}
		}
	})

	t.Run("IsRunning_UnknownSession", func(t *testing.T) {
		sp, _, _ := newSession(t)
		if sp.IsRunning("unknown-conformance-session-never-existed") {
			t.Error("IsRunning = true for unknown session, want false")
		}
	})

	t.Run("IsRunning_ConcurrentDistinctSessions", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		_, cfg2, name2 := newSession(t)
		_, cfg3, name3 := newSession(t)
		names := []string{name1, name2, name3}
		cfgs := []runtime.Config{cfg1, cfg2, cfg3}
		for i := range names {
			startOrSkip(t, opts, sp, names[i], cfgs[i], fmt.Sprintf("Start(%s)", names[i]))
		}
		got := make([]bool, len(names))
		var wg sync.WaitGroup
		for i := range names {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				got[i] = sp.IsRunning(names[i])
			}(i)
		}
		wg.Wait()
		for i := range got {
			if !got[i] {
				t.Fatalf("IsRunning(%s) = false after concurrent query", names[i])
			}
		}
	})

	// --- Group 3: Discovery ---

	t.Run("ListRunning_FindsSessions", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		startOrSkip(t, opts, sp, name1, cfg1, fmt.Sprintf("Start %s", name1))

		_, cfg2, name2 := newSession(t)
		startOrSkip(t, opts, sp, name2, cfg2, fmt.Sprintf("Start %s", name2))

		names, err := sp.ListRunning("")
		if err != nil {
			t.Fatalf("ListRunning: %v", err)
		}
		if !contains(names, name1) {
			t.Errorf("ListRunning missing %q in %v", name1, names)
		}
		if !contains(names, name2) {
			t.Errorf("ListRunning missing %q in %v", name2, names)
		}
	})

	t.Run("ListRunning_PrefixFiltering", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		startOrSkip(t, opts, sp, name1, cfg1, fmt.Sprintf("Start %s", name1))

		_, cfg2, name2 := newSession(t)
		startOrSkip(t, opts, sp, name2, cfg2, fmt.Sprintf("Start %s", name2))

		// Using the full name as prefix should match only that session.
		names, err := sp.ListRunning(name1)
		if err != nil {
			t.Fatalf("ListRunning(%q): %v", name1, err)
		}
		if !contains(names, name1) {
			t.Errorf("ListRunning(%q) should contain %q, got %v", name1, name1, names)
		}
		if contains(names, name2) {
			t.Errorf("ListRunning(%q) should not contain %q, got %v", name1, name2, names)
		}
	})

	t.Run("ListRunning_ExcludesStopped", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")
		if err := sp.Stop(name); err != nil {
			t.Fatalf("Stop: %v", err)
		}

		names, err := sp.ListRunning(name)
		if err != nil {
			t.Fatalf("ListRunning: %v", err)
		}
		if contains(names, name) {
			t.Errorf("stopped session %q should not appear in ListRunning, got %v", name, names)
		}
	})

	t.Run("ListRunning_EmptyPrefix", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")

		names, err := sp.ListRunning("")
		if err != nil {
			t.Fatalf("ListRunning: %v", err)
		}
		if !contains(names, name) {
			t.Errorf("ListRunning(\"\") should find %q, got %v", name, names)
		}
	})

	t.Run("ListRunning_ConcurrentDistinctPrefixes", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		_, cfg2, name2 := newSession(t)
		_, cfg3, name3 := newSession(t)
		names := []string{name1, name2, name3}
		cfgs := []runtime.Config{cfg1, cfg2, cfg3}
		for i := range names {
			startOrSkip(t, opts, sp, names[i], cfgs[i], fmt.Sprintf("Start(%s)", names[i]))
		}
		results := make([][]string, len(names))
		var wg sync.WaitGroup
		for i := range names {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				list, err := sp.ListRunning(names[i])
				if err != nil {
					t.Errorf("ListRunning(%s): %v", names[i], err)
					return
				}
				results[i] = list
			}(i)
		}
		wg.Wait()
		for i := range names {
			if !contains(results[i], names[i]) {
				t.Fatalf("ListRunning(%s) missing session in %v", names[i], results[i])
			}
		}
	})

	// --- Group 6: ProcessAlive ---

	t.Run("ProcessAlive_EmptyNamesReturnsTrue", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")

		if !sp.ProcessAlive(name, nil) {
			t.Error("ProcessAlive with empty names = false, want true")
		}
	})

	t.Run("ProcessAlive_FalseAfterStop", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		startOrSkip(t, opts, sp, name, cfg, "Start")
		if err := sp.Stop(name); err != nil {
			t.Fatalf("Stop: %v", err)
		}

		if sp.ProcessAlive(name, []string{"some-process"}) {
			t.Error("ProcessAlive after Stop = true, want false")
		}
	})

	t.Run("ProcessAlive_ConcurrentDistinctSessions", func(t *testing.T) {
		sp, cfg1, name1 := newSession(t)
		_, cfg2, name2 := newSession(t)
		_, cfg3, name3 := newSession(t)
		names := []string{name1, name2, name3}
		cfgs := []runtime.Config{cfg1, cfg2, cfg3}
		for i := range names {
			startOrSkip(t, opts, sp, names[i], cfgs[i], fmt.Sprintf("Start(%s)", names[i]))
		}
		got := make([]bool, len(names))
		var wg sync.WaitGroup
		for i := range names {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				got[i] = sp.ProcessAlive(names[i], nil)
			}(i)
		}
		wg.Wait()
		for i := range got {
			if !got[i] {
				t.Fatalf("ProcessAlive(%s) = false after concurrent query", names[i])
			}
		}
	})

	// --- Group 7: Fenced input (optional capability) ---

	runFencedInputTests(t, newSession, opts)
}

// fencedStart starts name with an injected incarnation identity and
// returns its fence. It skips when sp cannot fence name's input.
func fencedStart(t *testing.T, opts Options, sp runtime.Provider, name string, cfg runtime.Config) runtime.InputFence {
	t.Helper()
	if runtime.InputFencingFor(sp, name) == runtime.InputFencingNone {
		t.Skip("provider cannot fence session input")
	}
	fence := runtime.InputFence{Generation: 2, Epoch: 3, Token: "conformance-" + name}
	env := make(map[string]string, len(cfg.Env)+3)
	for k, v := range cfg.Env {
		env[k] = v
	}
	env[runtime.RuntimeEpochEnv] = "2"
	env[runtime.ContinuationEpochEnv] = "3"
	env[runtime.InstanceTokenEnv] = fence.Token
	cfg.Env = env
	startOrSkip(t, opts, sp, name, cfg, "Start fenced session")
	return fence
}

// peekBarrierWait bounds how long peekBarrier waits for its marker.
const peekBarrierWait = 2 * time.Second

// peekBarrier nudges a marker unfenced (NudgeNow when sp has it) and waits
// for Peek to show it, returning that output. Input sent before the barrier
// has reached the session by then, so a case can confirm delivery or
// non-delivery from it. False when sp's Peek never shows nudged text (a
// runtime with no visible input), so the case cannot confirm by peeking; the
// log then names the input fencing the case relied on instead.
func peekBarrier(t *testing.T, sp runtime.Provider, name string) (string, bool) {
	t.Helper()
	marker := "barrier-" + name
	send := sp.Nudge
	if now, ok := sp.(runtime.ImmediateNudgeProvider); ok {
		send = now.NudgeNow
	}
	if err := send(name, runtime.TextContent(marker)); err != nil {
		t.Logf("barrier nudge: %v; delivery not confirmed by Peek, only by the fenced calls' results (input fencing %q)", err, runtime.InputFencingFor(sp, name))
		return "", false
	}
	deadline := time.Now().Add(peekBarrierWait)
	for {
		out, err := sp.Peek(name, 0)
		if err == nil && strings.Contains(out, marker) {
			return out, true
		}
		if time.Now().After(deadline) {
			t.Logf("Peek never showed the barrier nudge; delivery not confirmed by Peek, only by the fenced calls' results (input fencing %q)", runtime.InputFencingFor(sp, name))
			return "", false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// runFencedInputTests is the fenced-input group: a provider that can fence a
// session's input (runtime.FencedInputProvider) delivers under the fence of
// the incarnation it started, and refuses every input under another fence or
// to a session it does not host.
func runFencedInputTests(t *testing.T, newSession Factory, opts Options) {
	t.Helper()

	t.Run("FencedInput_MatchingFenceDelivers", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		fence := fencedStart(t, opts, sp, name, cfg)
		fp := sp.(runtime.FencedInputProvider)
		ctx := context.Background()
		text := "fenced-in-" + name
		err := fp.NudgeFenced(ctx, name, runtime.TextContent(text), runtime.FencedNudge{Fence: fence, Immediate: true})
		switch {
		case opts.NudgeUnsupported:
			if !errors.Is(err, runtime.ErrNudgeUnsupported) {
				t.Errorf("NudgeFenced under the session's fence = %v, want runtime.ErrNudgeUnsupported from a provider with no input channel", err)
			}
		case err != nil:
			t.Errorf("NudgeFenced under the session's fence: %v", err)
		}
		if err := fp.SendKeysFenced(ctx, name, fence, "Enter"); err != nil {
			t.Errorf("SendKeysFenced under the session's fence: %v", err)
		}
		if out, ok := peekBarrier(t, sp, name); ok && !strings.Contains(out, text) {
			t.Errorf("Peek after the fenced nudge and a later unfenced one = %q, want the fenced text %q delivered", out, text)
		}
	})

	t.Run("FencedInput_MismatchedFenceRefusesEveryInput", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		fence := fencedStart(t, opts, sp, name, cfg)
		fp := sp.(runtime.FencedInputProvider)
		ctx := context.Background()
		other := fence
		other.Token += "-other"
		stale := "fenced-stale-" + name
		for op, err := range map[string]error{
			"NudgeFenced":     fp.NudgeFenced(ctx, name, runtime.TextContent(stale), runtime.FencedNudge{Fence: other, Immediate: true}),
			"SendKeysFenced":  fp.SendKeysFenced(ctx, name, other, "Enter"),
			"InterruptFenced": fp.InterruptFenced(ctx, name, other),
		} {
			if !errors.Is(err, runtime.ErrFenceMismatch) || runtime.IsSessionGone(err) {
				t.Errorf("%s under another fence = %v, want ErrFenceMismatch, not gone", op, err)
			}
		}
		if out, ok := peekBarrier(t, sp, name); ok && strings.Contains(out, stale) {
			t.Errorf("Peek after a refused nudge and a later unfenced one = %q, want nothing of the refused text %q", out, stale)
		}
	})

	// Self-contained: a sibling session keeps the runtime up, so the probe
	// asks a live runtime about a name it does not host. With no runtime
	// server at all a provider answers ErrRuntimeUnavailable instead
	// (FencedInputProvider), which this case does not test.
	t.Run("FencedInput_AbsentSessionRefuses", func(t *testing.T) {
		sp, cfg, name := newSession(t)
		_ = fencedStart(t, opts, sp, name, cfg)
		absent := name + "-absent"
		fp := sp.(runtime.FencedInputProvider)
		fence := runtime.InputFence{Generation: 1, Epoch: 1, Token: "conformance-absent"}
		err := fp.NudgeFenced(context.Background(), absent, runtime.TextContent("hello"), runtime.FencedNudge{Fence: fence, Immediate: true})
		var miss *runtime.FenceMismatchError
		if !errors.As(err, &miss) || miss.Found != runtime.FenceFoundAbsent {
			t.Errorf("NudgeFenced to a session never started = %v, want a mismatch finding %s", err, runtime.FenceFoundAbsent)
		}
	})
}

func startOrSkip(t *testing.T, opts Options, sp runtime.Provider, name string, cfg runtime.Config, label string) {
	t.Helper()

	if err := startWithCleanup(t, sp, name, cfg); err != nil {
		handleStartError(t, opts, err, label)
	}
}

func startWithCleanup(t *testing.T, sp runtime.Provider, name string, cfg runtime.Config) error {
	t.Helper()

	err := sp.Start(context.Background(), name, cfg)
	if err == nil {
		registerStopCleanup(t, sp, name)
	}
	return err
}

type cleanupTB interface {
	Helper()
	Cleanup(func())
	Errorf(string, ...any)
}

func registerStopCleanup(t cleanupTB, sp runtime.Provider, name string) {
	t.Helper()
	t.Cleanup(func() {
		if err := sp.Stop(name); err != nil {
			t.Errorf("Stop(%q) during conformance cleanup: %v", name, err)
		}
	})
}

func handleStartError(t *testing.T, opts Options, err error, label string) {
	t.Helper()

	if opts.SkipStartError != nil {
		if reason, ok := opts.SkipStartError(err); ok {
			if reason == "" {
				reason = err.Error()
			}
			t.Skipf("%s: %s", label, reason)
		}
	}
	t.Fatalf("%s: %v", label, err)
}

// RunSessionTests runs conformance tests that operate on an already-running
// session: metadata (group 2), observation (group 4), and signaling (group 5).
// The caller is responsible for starting the session before calling this
// function and stopping it afterward.
func RunSessionTests(t *testing.T, sp runtime.Provider, cfg runtime.Config, name string) {
	t.Helper()

	runSessionTests(t, sp, cfg, name, Options{})
}

// runSessionTests is RunSessionTests under opts.
func runSessionTests(t *testing.T, sp runtime.Provider, cfg runtime.Config, name string, opts Options) {
	t.Helper()
	_ = cfg // reserved for future use

	// --- Group 2: Metadata ---

	t.Run("SetGetMeta_RoundTrip", func(t *testing.T) {
		if err := sp.SetMeta(name, "test-key", "test-value"); err != nil {
			t.Fatalf("SetMeta: %v", err)
		}
		val, err := sp.GetMeta(name, "test-key")
		if err != nil {
			t.Fatalf("GetMeta: %v", err)
		}
		if val != "test-value" {
			t.Errorf("GetMeta = %q, want %q", val, "test-value")
		}
	})

	t.Run("GetMeta_UnsetKey", func(t *testing.T) {
		val, err := sp.GetMeta(name, "nonexistent-key")
		if err != nil {
			t.Fatalf("GetMeta: %v", err)
		}
		if val != "" {
			t.Errorf("GetMeta on unset key = %q, want empty", val)
		}
	})

	t.Run("RemoveMeta_ThenGetReturnsEmpty", func(t *testing.T) {
		if err := sp.SetMeta(name, "remove-me", "value"); err != nil {
			t.Fatalf("SetMeta: %v", err)
		}
		if err := sp.RemoveMeta(name, "remove-me"); err != nil {
			t.Fatalf("RemoveMeta: %v", err)
		}
		val, err := sp.GetMeta(name, "remove-me")
		if err != nil {
			t.Fatalf("GetMeta: %v", err)
		}
		if val != "" {
			t.Errorf("GetMeta after RemoveMeta = %q, want empty", val)
		}
	})

	// An empty value is a value, not a delete. Providers translate SetMeta
	// rather than storing it verbatim — tmux maps it onto `set-environment`,
	// where set-empty and unset are distinct states — so a caller that blanks a
	// key to retract what it says must be able to rely on the blank landing.
	// gc's drain-ack binding does exactly that: a pane that cannot prove its
	// incarnation writes an empty stamp over whatever the previous occupant
	// left, and if the old value survived it would pair with the new
	// acknowledgement and read as proof of residue.
	t.Run("SetMeta_EmptyValueOverwrites", func(t *testing.T) {
		if err := sp.SetMeta(name, "empty-me", "prior-value"); err != nil {
			t.Fatalf("SetMeta prior: %v", err)
		}
		if err := sp.SetMeta(name, "empty-me", ""); err != nil {
			t.Fatalf("SetMeta empty: %v", err)
		}
		val, err := sp.GetMeta(name, "empty-me")
		if err != nil {
			t.Fatalf("GetMeta: %v", err)
		}
		if val != "" {
			t.Errorf("GetMeta after SetMeta to empty = %q, want empty", val)
		}
	})

	t.Run("SetMeta_OverwritesPrevious", func(t *testing.T) {
		if err := sp.SetMeta(name, "key", "v1"); err != nil {
			t.Fatalf("SetMeta v1: %v", err)
		}
		if err := sp.SetMeta(name, "key", "v2"); err != nil {
			t.Fatalf("SetMeta v2: %v", err)
		}
		val, err := sp.GetMeta(name, "key")
		if err != nil {
			t.Fatalf("GetMeta: %v", err)
		}
		if val != "v2" {
			t.Errorf("GetMeta = %q, want %q", val, "v2")
		}
	})

	t.Run("Meta_MultipleKeys", func(t *testing.T) {
		if err := sp.SetMeta(name, "key1", "val1"); err != nil {
			t.Fatalf("SetMeta key1: %v", err)
		}
		if err := sp.SetMeta(name, "key2", "val2"); err != nil {
			t.Fatalf("SetMeta key2: %v", err)
		}

		v1, err := sp.GetMeta(name, "key1")
		if err != nil {
			t.Fatalf("GetMeta key1: %v", err)
		}
		v2, err := sp.GetMeta(name, "key2")
		if err != nil {
			t.Fatalf("GetMeta key2: %v", err)
		}
		if v1 != "val1" {
			t.Errorf("key1 = %q, want %q", v1, "val1")
		}
		if v2 != "val2" {
			t.Errorf("key2 = %q, want %q", v2, "val2")
		}
	})

	// --- Group 4: Observation (best-effort) ---

	t.Run("Peek_NoError", func(t *testing.T) {
		_, err := sp.Peek(name, 10)
		if err != nil {
			t.Errorf("Peek: %v", err)
		}
	})

	t.Run("GetLastActivity_NoError", func(t *testing.T) {
		_, err := sp.GetLastActivity(name)
		if err != nil {
			t.Errorf("GetLastActivity: %v", err)
		}
	})

	t.Run("ClearScrollback_NoError", func(t *testing.T) {
		if err := sp.ClearScrollback(name); err != nil {
			t.Errorf("ClearScrollback: %v", err)
		}
	})

	// Optional capability: an error-bearing attachment probe separates "no
	// client" from "could not tell", so on a healthy runtime it must not error.
	if observer, ok := sp.(runtime.AttachmentObserverWithError); ok {
		t.Run("IsAttachedWithError_UnattachedSession", func(t *testing.T) {
			attached, err := observer.IsAttachedWithError(name)
			if err != nil || attached {
				t.Errorf("IsAttachedWithError = (%v, %v), want (false, nil)", attached, err)
			}
		})

		t.Run("IsAttachedWithError_MissingSession", func(t *testing.T) {
			attached, err := observer.IsAttachedWithError("nonexistent-conformance-session")
			if attached || (err != nil && !errors.Is(err, runtime.ErrSessionNotFound)) {
				t.Errorf("IsAttachedWithError on missing session = (%v, %v), want (false, nil) or ErrSessionNotFound", attached, err)
			}
		})
	}

	// --- Group 4b: CopyTo (best-effort) ---

	t.Run("CopyTo_NoError", func(t *testing.T) {
		// CopyTo should not error on a running session, even if src is
		// missing (best-effort contract).
		if err := sp.CopyTo(name, "/nonexistent-path-for-conformance", ""); err != nil {
			t.Errorf("CopyTo: %v", err)
		}
	})

	// --- Group 5: Signaling (best-effort) ---

	t.Run("SendKeys_RunningSession", func(t *testing.T) {
		if err := sp.SendKeys(name, "Enter"); err != nil {
			t.Errorf("SendKeys: %v", err)
		}
	})

	t.Run("SendKeys_MissingSession", func(t *testing.T) {
		if err := sp.SendKeys("nonexistent-conformance-session", "Enter"); err != nil && !errors.Is(err, runtime.ErrSessionNotFound) {
			t.Errorf("SendKeys on missing session error = %v, want nil or ErrSessionNotFound", err)
		}
	})

	t.Run("Interrupt_RunningSession", func(t *testing.T) {
		if err := sp.Interrupt(name); err != nil {
			t.Errorf("Interrupt: %v", err)
		}
	})

	t.Run("Interrupt_MissingSession", func(t *testing.T) {
		if err := sp.Interrupt("nonexistent-conformance-session"); err != nil && !errors.Is(err, runtime.ErrSessionNotFound) {
			t.Errorf("Interrupt on missing session error = %v, want nil or ErrSessionNotFound", err)
		}
	})

	t.Run("Nudge_RunningSession", func(t *testing.T) {
		err := sp.Nudge(name, runtime.TextContent("hello"))
		switch {
		case opts.NudgeUnsupported:
			// Nil would read as delivered, so a provider with no input
			// channel must say so.
			if !errors.Is(err, runtime.ErrNudgeUnsupported) {
				t.Errorf("Nudge = %v, want runtime.ErrNudgeUnsupported from a provider with no input channel", err)
			}
		case !runtime.NudgeDelivered(err):
			// A delivery whose turn start went unobserved is still a delivery.
			t.Errorf("Nudge: %v", err)
		}
	})

	t.Run("Nudge_MissingSession", func(t *testing.T) {
		if err := sp.Nudge("nonexistent-conformance-session", runtime.TextContent("hello")); err != nil && !errors.Is(err, runtime.ErrSessionNotFound) {
			t.Errorf("Nudge on missing session error = %v, want nil or ErrSessionNotFound", err)
		}
	})
}

// contains reports whether ss contains target.
func contains(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}
