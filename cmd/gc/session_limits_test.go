package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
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

type sessionLimitRecorder struct {
	*runtime.Fake
	limits sessiontmux.SessionLimits
}

func (r *sessionLimitRecorder) SetSessionLimits(l sessiontmux.SessionLimits) { r.limits = l }

// The recorder stands in for the tmux provider, which takes the same call.
var _ interface {
	SetSessionLimits(sessiontmux.SessionLimits)
} = (*sessiontmux.Provider)(nil)

func TestSessionLimitsReachTmuxProvider(t *testing.T) {
	sp := &sessionLimitRecorder{Fake: runtime.NewFake()}
	cr := &CityRuntime{sp: sp}
	debounce, display := 7, 8
	session := config.SessionConfig{
		SetupTimeout: "21s", SetupMaxTimeout: "22s", NudgeReadyTimeout: "23s",
		NudgeRetryInterval: "24s", NudgeLockTimeout: "25s", DebounceMs: &debounce, DisplayMs: &display,
	}
	cr.publishRuntimeConfig(&config.City{Session: session}, sp, nil, "rev")
	want := sessiontmux.SessionLimits{
		SetupTimeout: 21 * time.Second, SetupMaxTimeout: 22 * time.Second, NudgeReadyTimeout: 23 * time.Second,
		NudgeRetryInterval: 24 * time.Second, NudgeLockTimeout: 25 * time.Second, DebounceMs: 7, DisplayMs: 8,
	}
	if sp.limits != want {
		t.Fatalf("published limits = %+v, want %+v", sp.limits, want)
	}
}
