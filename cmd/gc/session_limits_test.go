package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/auto"
	sessionexec "github.com/gastownhall/gascity/internal/runtime/exec"
	"github.com/gastownhall/gascity/internal/runtime/herdr"
	"github.com/gastownhall/gascity/internal/runtime/hybrid"
	sessiontmux "github.com/gastownhall/gascity/internal/runtime/tmux"
)

type setupLimitRecorder struct {
	*runtime.Fake
	calls            int
	timeout, maximum time.Duration
}

func (r *setupLimitRecorder) SetSetupTimeouts(timeout, maximum time.Duration) {
	r.calls++
	r.timeout, r.maximum = timeout, maximum
}

func TestSessionLimitsReload(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "city.toml")
	writeCityRuntimeConfig(t, path, "fake")
	sp := &setupLimitRecorder{Fake: runtime.NewFake()}
	cr, _, _ := newPublicationTestRuntime(t, dir, sp, io.Discard, io.Discard)
	name := "fake"
	next := strings.Replace(supersedingCityConfig, "[session]", "[session]\nsetup_timeout = \"75s\"\nsetup_max_timeout = \"3m\"\nsocket = \"other\"", 1)
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	reply := cr.reloadConfigTraced(context.Background(), &name, dir, nil, reloadSourceManual)
	if reply.Outcome != reloadOutcomeApplied || cr.sp != sp || sp.timeout != 75*time.Second || sp.maximum != 3*time.Minute {
		t.Fatalf("reload %+v, provider %T, limits %v/%v", reply, cr.sp, sp.timeout, sp.maximum)
	}
	if !strings.Contains(strings.Join(reply.Warnings, " "), "socket") {
		t.Errorf("missing socket warning: %v", reply.Warnings)
	}
	if !cr.publishRuntimeConfig(cr.cfg, sp, cr.dops, cr.publishedRev) || sp.calls != 1 {
		t.Fatalf("unchanged publication: %d calls", sp.calls)
	}
	if cr.publishRuntimeConfig(&config.City{}, sp, cr.dops, "stale") || sp.calls != 1 {
		t.Fatalf("rejected publication: %d calls", sp.calls)
	}
}

func TestSessionLimitsNestedProviders(t *testing.T) {
	a, b, c := &setupLimitRecorder{Fake: runtime.NewFake()}, &setupLimitRecorder{Fake: runtime.NewFake()}, &setupLimitRecorder{Fake: runtime.NewFake()}
	sp := auto.New(hybrid.New(a, b, func(string) bool { return false }), c)
	cr := &CityRuntime{sp: sp}
	cr.publishRuntimeConfig(&config.City{Session: config.SessionConfig{SetupTimeout: "21s"}}, sp, nil, "rev")
	for _, leaf := range []*setupLimitRecorder{a, b, c} {
		if leaf.timeout != 21*time.Second || leaf.calls != 1 {
			t.Errorf("leaf got %v in %d calls", leaf.timeout, leaf.calls)
		}
	}
	for _, leaf := range []runtime.Provider{sessionexec.NewSeamBacked("unused"), herdr.New("test", t.TempDir(), t.TempDir(), 0, 0)} {
		if _, ok := leaf.(interface {
			SetSetupTimeouts(time.Duration, time.Duration)
		}); !ok {
			t.Errorf("%T does not accept setup limits", leaf)
		}
	}
}

func TestSessionLimitsNextStart(t *testing.T) {
	cfg := sessiontmux.Config{SetupTimeout: time.Minute, SocketName: filepath.Join(t.TempDir(), "socket")}
	for name, sp := range map[string]runtime.Provider{
		"raw":         sessiontmux.NewProviderWithConfig(cfg),
		"seam-backed": sessiontmux.NewSeamBackedWithConfig(cfg), // what the registry builds
	} {
		t.Run(name, func(t *testing.T) {
			start := runtime.Config{PreStart: []string{"exit 42"}}
			if err := sp.Start(context.Background(), "test", start); err == nil || !strings.Contains(err.Error(), "exit status 42") {
				t.Fatalf("pre_start before the reload got %v, want its own exit", err)
			}
			cr := &CityRuntime{sp: sp}
			cr.publishRuntimeConfig(&config.City{Session: config.SessionConfig{SetupTimeout: "1ns"}}, sp, nil, "rev")
			if err := sp.Start(context.Background(), "test", start); !errors.Is(err, context.DeadlineExceeded) {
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
	sp := sessiontmux.NewProviderWithConfig(sessiontmux.Config{SetupTimeout: time.Minute, SocketName: filepath.Join(t.TempDir(), "socket")})
	cr := &CityRuntime{sp: sp}
	ctx := &pausedStartContext{Context: context.Background(), entered: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	cfg := runtime.Config{PreStart: []string{"true", "exit 42"}}
	go func() { done <- sp.Start(ctx, "test", cfg) }()
	select {
	case <-ctx.entered:
	case err := <-done:
		t.Fatalf("early return: %v", err)
	}
	cr.publishRuntimeConfig(&config.City{Session: config.SessionConfig{SetupTimeout: "1ns"}}, sp, nil, "rev")
	close(ctx.resume)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "exit status 42") {
		t.Fatalf("in-flight start lost original limit: %v", err)
	}
	if err := sp.Start(context.Background(), "test", cfg); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("next start missed deadline change: %v", err)
	}
}
