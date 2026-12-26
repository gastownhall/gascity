package runtimetest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

type startFailProvider struct {
	runtime.Provider
	err error
}

func (p startFailProvider) Start(_ context.Context, _ string, _ runtime.Config) error {
	return p.err
}

type cleanupProvider struct {
	runtime.Provider
	startErr error
	stopErr  error
	started  []string
	stopped  []string
}

func (p *cleanupProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	p.started = append(p.started, name)
	if p.startErr != nil {
		return p.startErr
	}
	return p.Provider.Start(ctx, name, cfg)
}

func (p *cleanupProvider) Stop(name string) error {
	p.stopped = append(p.stopped, name)
	if p.stopErr != nil {
		return p.stopErr
	}
	return p.Provider.Stop(name)
}

type duplicateSuccessProvider struct {
	*cleanupProvider
	startCalls int
}

func (p *duplicateSuccessProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	p.startCalls++
	if p.startCalls > 1 {
		return nil
	}
	return p.cleanupProvider.Start(ctx, name, cfg)
}

type cleanupRecorder struct {
	cleanups []func()
	errors   []string
}

func (*cleanupRecorder) Helper() {}

func (r *cleanupRecorder) Cleanup(cleanup func()) {
	r.cleanups = append(r.cleanups, cleanup)
}

func (r *cleanupRecorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestStartOrSkipRegistersCleanup(t *testing.T) {
	const name = "cleanup-owned-session"
	provider := &cleanupProvider{Provider: runtime.NewFake()}

	if ok := t.Run("owner", func(t *testing.T) {
		startOrSkip(t, Options{}, provider, name, runtime.Config{}, "Start")
		if !provider.IsRunning(name) {
			t.Fatalf("IsRunning(%q) = false after Start, want true", name)
		}
	}); !ok {
		t.Fatal("cleanup owner subtest failed")
	}

	if len(provider.stopped) != 1 || provider.stopped[0] != name {
		t.Fatalf("Stop calls = %v, want [%s]", provider.stopped, name)
	}
	if provider.IsRunning(name) {
		t.Fatalf("IsRunning(%q) = true after owner cleanup", name)
	}
}

func TestStartWithCleanupRegistersEverySuccessfulStart(t *testing.T) {
	const name = "duplicate-success-session"
	provider := &duplicateSuccessProvider{
		cleanupProvider: &cleanupProvider{Provider: runtime.NewFake()},
	}

	if ok := t.Run("owner", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			if err := startWithCleanup(t, provider, name, runtime.Config{}); err != nil {
				t.Fatalf("Start call %d: %v", i+1, err)
			}
		}
	}); !ok {
		t.Fatal("cleanup owner subtest failed")
	}

	if len(provider.stopped) != 2 || provider.stopped[0] != name || provider.stopped[1] != name {
		t.Fatalf("Stop calls = %v, want [%s %s]", provider.stopped, name, name)
	}
}

func TestRegisterStopCleanupReportsFailure(t *testing.T) {
	const name = "cleanup-error-session"
	stopErr := errors.New("injected stop failure")
	provider := &cleanupProvider{Provider: runtime.NewFake(), stopErr: stopErr}
	recorder := &cleanupRecorder{}

	registerStopCleanup(recorder, provider, name)
	if len(recorder.cleanups) != 1 {
		t.Fatalf("registered cleanups = %d, want 1", len(recorder.cleanups))
	}
	recorder.cleanups[0]()

	if len(recorder.errors) != 1 {
		t.Fatalf("reported errors = %v, want one", recorder.errors)
	}
	if !strings.Contains(recorder.errors[0], name) || !strings.Contains(recorder.errors[0], stopErr.Error()) {
		t.Fatalf("reported error = %q, want session name and stop error", recorder.errors[0])
	}
}

func TestStartOrSkipDoesNotStopSessionAfterClassifiedStartFailure(t *testing.T) {
	const name = "preexisting-session"
	fake := runtime.NewFake()
	if err := fake.Start(context.Background(), name, runtime.Config{}); err != nil {
		t.Fatalf("seed pre-existing session: %v", err)
	}
	t.Cleanup(func() { _ = fake.Stop(name) })
	provider := &cleanupProvider{Provider: fake, startErr: runtime.ErrSessionExists}

	t.Run("classified failure", func(t *testing.T) {
		startOrSkip(t, Options{
			SkipStartError: func(err error) (string, bool) {
				return "session already exists", errors.Is(err, runtime.ErrSessionExists)
			},
		}, provider, name, runtime.Config{}, "Start")
		t.Fatal("startOrSkip returned after classified Start failure")
	})

	if len(provider.stopped) != 0 {
		t.Fatalf("Stop calls = %v, want none for an unowned name", provider.stopped)
	}
	if len(provider.started) != 1 || provider.started[0] != name {
		t.Fatalf("Start calls = %v, want [%s]", provider.started, name)
	}
	if !provider.IsRunning(name) {
		t.Fatalf("pre-existing session %q was stopped after failed Start", name)
	}
}

func TestRunLifecycleTestsDoesNotStopUnownedConcurrentStart(t *testing.T) {
	const preexisting = "preexisting-concurrent-session"
	providers := make(map[string]*runtime.Fake)
	factoryCalls := make(map[string]int)
	var targetProvider *runtime.Fake
	var counter int64

	if ok := t.Run("suite", func(t *testing.T) {
		RunLifecycleTestsWithOptions(t, func(t *testing.T) (runtime.Provider, runtime.Config, string) {
			testName := t.Name()
			provider := providers[testName]
			if provider == nil {
				provider = runtime.NewFake()
				providers[testName] = provider
				if strings.HasSuffix(testName, "/Start_ConcurrentDistinctSessions") {
					if err := provider.Start(context.Background(), preexisting, runtime.Config{}); err != nil {
						t.Fatalf("seed pre-existing session: %v", err)
					}
					targetProvider = provider
				}
			}

			factoryCalls[testName]++
			name := fmt.Sprintf("conformance-session-%d", atomic.AddInt64(&counter, 1))
			if strings.HasSuffix(testName, "/Start_ConcurrentDistinctSessions") && factoryCalls[testName] == 2 {
				name = preexisting
			}
			return provider, runtime.Config{}, name
		}, Options{
			SkipStartError: func(err error) (string, bool) {
				return "session already exists", errors.Is(err, runtime.ErrSessionExists)
			},
		})
	}); !ok {
		t.Fatal("lifecycle conformance subtest failed")
	}

	if targetProvider == nil {
		t.Fatal("concurrent-start provider was not exercised")
	}
	t.Cleanup(func() { _ = targetProvider.Stop(preexisting) })
	running, err := targetProvider.ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	if len(running) != 1 || running[0] != preexisting {
		t.Fatalf("running sessions after cleanup = %v, want [%s]", running, preexisting)
	}
}

func TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors(t *testing.T) {
	startErr := errors.New("environmental start failure")
	provider := startFailProvider{Provider: runtime.NewFake(), err: startErr}
	var counter int64

	RunProviderTestsWithOptions(t, func(_ *testing.T) (runtime.Provider, runtime.Config, string) {
		id := atomic.AddInt64(&counter, 1)
		return provider, runtime.Config{}, fmt.Sprintf("skip-start-%d", id)
	}, Options{
		SkipStartError: func(err error) (string, bool) {
			if errors.Is(err, startErr) {
				return "provider environment unavailable", true
			}
			return "", false
		},
	})
}

// TestRunSessionTestsAcceptsDeliveredUnobservedNudge pins Nudge_RunningSession
// to runtime.NudgeDelivered: a nudge delivered with its turn start
// unobserved (the delivered_unobserved answer RPP-INPUT-001 allows) passes
// the case it backs.
func TestRunSessionTestsAcceptsDeliveredUnobservedNudge(t *testing.T) {
	fake := runtime.NewFake()
	cfg := runtime.Config{}
	if err := fake.Start(context.Background(), "unobserved", cfg); err != nil {
		t.Fatalf("Start: %v", err)
	}
	fake.NudgeErrors = map[string]error{"unobserved": runtime.ErrNudgeDeliveredUnobserved}
	t.Run("session", func(t *testing.T) { RunSessionTests(t, fake, cfg, "unobserved") })
}

// noInputProvider is a provider with no input channel, as subprocess is:
// once the fence matches, every nudge answers runtime.ErrNudgeUnsupported.
type noInputProvider struct{ *runtime.Fake }

func (p noInputProvider) Nudge(name string, _ []runtime.ContentBlock) error {
	if !p.IsRunning(name) {
		return runtime.ErrSessionNotFound
	}
	return fmt.Errorf("no terminal: %w", runtime.ErrNudgeUnsupported)
}

func (p noInputProvider) NudgeNow(name string, content []runtime.ContentBlock) error {
	return p.Nudge(name, content)
}

func (p noInputProvider) NudgeFenced(ctx context.Context, name string, content []runtime.ContentBlock, n runtime.FencedNudge) error {
	if err := p.Fake.NudgeFenced(ctx, name, content, n); err != nil {
		return err
	}
	return p.Nudge(name, content)
}

// nudgeOptionRowEnv names the row TestNudgeCasesFollowTheDeclaredInput runs
// when it re-runs itself, so a row that must fail the suite fails only the
// child process.
const nudgeOptionRowEnv = "GC_RUNTIMETEST_NUDGE_OPTION_ROW"

// TestNudgeCasesFollowTheDeclaredInput pins Options.NudgeUnsupported both
// ways. A provider with no input channel passes the nudge cases only when it
// declares that and answers runtime.ErrNudgeUnsupported; a provider that does
// not declare it (tmux, exec, ACP, k8s) fails them on that answer, so it
// stays held to real delivery.
func TestNudgeCasesFollowTheDeclaredInput(t *testing.T) {
	nudgeCases := []string{"FencedInput_MatchingFenceDelivers", "Nudge_RunningSession"}
	rows := map[string]struct {
		noInput  bool
		opts     Options
		wantFail []string
	}{
		"declared no input, answers unsupported": {noInput: true, opts: Options{NudgeUnsupported: true}},
		"declared no input, answers delivered":   {opts: Options{NudgeUnsupported: true}, wantFail: nudgeCases},
		"undeclared, answers unsupported":        {noInput: true, wantFail: nudgeCases},
		"undeclared, answers delivered":          {},
	}
	if name, ok := os.LookupEnv(nudgeOptionRowEnv); ok {
		row := rows[name]
		var counter int64
		RunProviderTestsWithOptions(t, func(_ *testing.T) (runtime.Provider, runtime.Config, string) {
			id := fmt.Sprintf("nudge-option-%d", atomic.AddInt64(&counter, 1))
			if row.noInput {
				return noInputProvider{runtime.NewFake()}, runtime.Config{}, id
			}
			return runtime.NewFake(), runtime.Config{}, id
		}, row.opts)
		return
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestNudgeCasesFollowTheDeclaredInput$", "-test.count=1", "-test.v")
			cmd.Env = append(os.Environ(), nudgeOptionRowEnv+"="+name)
			out, err := cmd.CombinedOutput()
			if passed := err == nil; passed != (len(row.wantFail) == 0) {
				t.Fatalf("suite passed = %t, want %t; output:\n%s", passed, len(row.wantFail) == 0, out)
			}
			failed := failedCases(string(out))
			slices.Sort(failed)
			if !slices.Equal(failed, row.wantFail) {
				t.Errorf("failed cases = %v, want %v; output:\n%s", failed, row.wantFail, out)
			}
		})
	}
}

// failedCases returns the names of the suite cases that failed in verbose
// test output: the failed leaves, not the groups that failed with them.
func failedCases(out string) []string {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "--- FAIL: ")
		if !ok {
			continue
		}
		path, _, _ := strings.Cut(rest, " ")
		paths = append(paths, path)
	}
	var failed []string
	for _, path := range paths {
		isGroup := slices.ContainsFunc(paths, func(other string) bool { return strings.HasPrefix(other, path+"/") })
		if !isGroup {
			failed = append(failed, path[strings.LastIndex(path, "/")+1:])
		}
	}
	return failed
}
