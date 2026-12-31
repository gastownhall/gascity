package tmux

import (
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
