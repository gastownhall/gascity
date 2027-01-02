package tmux

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

func TestSessionLimitsSnapshot(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SocketName = "original"
	p := NewProviderWithConfig(cfg)
	old := p.startOps(runtime.Config{}, true)
	next := SessionLimits{SetupTimeout: time.Minute, SetupMaxTimeout: 2 * time.Minute, NudgeReadyTimeout: 3 * time.Second, NudgeRetryInterval: time.Second, NudgeLockTimeout: 4 * time.Second, DebounceMs: 0, DisplayMs: 1}
	p.SetSessionLimits(next)
	if got := p.tm.limits(); got != next || p.tm.cfg.SocketName != "original" {
		t.Fatalf("published limits = %+v, socket = %q", got, p.tm.cfg.SocketName)
	}
	if *old.limits != cfg.Limits() || old.setupMaxTimeout != cfg.SetupMaxTimeout {
		t.Fatalf("in-flight snapshot changed: %+v", old.limits)
	}
	if warm := p.startOps(runtime.Config{}, false); *warm.limits != next || warm.setupMaxTimeout != next.SetupMaxTimeout {
		t.Fatalf("warm launch got %+v", warm.limits)
	}
}

func TestSessionLimitsConcurrentPublication(t *testing.T) {
	cfg := DefaultConfig()
	p := NewProviderWithConfig(cfg)
	a, b := cfg.Limits(), SessionLimits{SetupTimeout: time.Second, SetupMaxTimeout: time.Minute}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			p.SetSessionLimits(b)
			p.SetSessionLimits(a)
		}
	}()
	for range 1000 {
		ops := p.startOps(runtime.Config{}, true)
		if (*ops.limits != a && *ops.limits != b) || ops.setupMaxTimeout != ops.limits.SetupMaxTimeout {
			t.Errorf("mixed snapshot: %+v, maximum %v", ops.limits, ops.setupMaxTimeout)
			break
		}
	}
	<-done
}

func TestSessionLimitsNextStart(t *testing.T) {
	cfg := Config{SetupTimeout: time.Minute, SocketName: "x"}
	raw := NewProviderWithConfig(cfg)
	seamBacked := NewSeamBackedWithConfig(cfg).(*seamBackedProvider) // what the registry builds
	for name, tc := range map[string]struct {
		sp interface {
			runtime.Provider
			SetSessionLimits(SessionLimits)
		}
		tm *Tmux
	}{
		"raw":         {raw, raw.tm},
		"seam-backed": {seamBacked, seamBacked.tm},
	} {
		t.Run(name, func(t *testing.T) {
			tc.tm.exec = &fakeExecutor{err: ErrSessionNotFound}
			start := runtime.Config{PreStart: []string{"exit 42"}}
			if err := tc.sp.Start(context.Background(), "test", start); err == nil || !strings.Contains(err.Error(), "exit status 42") {
				t.Fatalf("pre_start before the change got %v, want its own exit", err)
			}
			tc.sp.SetSessionLimits(SessionLimits{SetupTimeout: time.Nanosecond})
			if err := tc.sp.Start(context.Background(), "test", start); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("pre_start got %v, want new deadline", err)
			}
		})
	}
}

// Pause at the first cancellation check inside doStartSession, after Start
// has selected its setup budget but before either pre_start command runs.
type pausedStartContext struct {
	context.Context
	once            sync.Once
	entered, resume chan struct{}
}

func (c *pausedStartContext) Err() error {
	c.once.Do(func() { close(c.entered); <-c.resume })
	return c.Context.Err()
}

func TestSessionLimitsConcurrentStart(t *testing.T) {
	p := NewProviderWithConfig(Config{SetupTimeout: time.Minute, SocketName: "x"})
	p.tm.exec = &fakeExecutor{err: ErrSessionNotFound}
	ctx := &pausedStartContext{Context: context.Background(), entered: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	cfg := runtime.Config{PreStart: []string{"true", "exit 42"}}
	go func() { done <- p.Start(ctx, "test", cfg) }()
	select {
	case <-ctx.entered:
	case err := <-done:
		t.Fatalf("early return: %v", err)
	}
	p.SetSessionLimits(SessionLimits{SetupTimeout: time.Nanosecond})
	close(ctx.resume)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "exit status 42") {
		t.Fatalf("in-flight start lost original limit: %v", err)
	}
	if err := p.Start(context.Background(), "test", cfg); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("next start missed deadline change: %v", err)
	}
}
