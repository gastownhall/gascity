//go:build linux

package main

import (
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// The stand-down must run even on a tick the filesystem-pressure gate skips:
// it is the data-integrity guard, and its cost is two cursor rows per scope.
func TestCityRuntimeTickRunsNativeStandDownUnderFSPressure(t *testing.T) {
	withFakePressureFile(t, []byte(samplePressureHigh), nil)
	t.Setenv(fsPressureThresholdEnv, "")
	cs := &controllerState{cityPath: t.TempDir(), cfg: &config.City{}, beadStores: map[string]beads.Store{}}
	var heldCalls int
	var stderr strings.Builder
	cr := &CityRuntime{
		cityPath:  cs.cityPath,
		cityName:  "test-city",
		cfg:       &config.City{Workspace: config.Workspace{Name: "test-city"}},
		sp:        runtime.NewFake(),
		rec:       events.NewFake(),
		logPrefix: "gc test",
		stdout:    io.Discard,
		stderr:    &stderr,
		cs:        cs,
	}
	cr.nativeStandDownOwner = cs
	cr.nativeStandDown = &nativeStandDownMonitor{
		cityPath:    cs.cityPath,
		fingerprint: func() (string, error) { return "bd@1.3.4", nil },
		checker:     func(_, _ []*beads.NativeDoltStore) nativeStandDownChecker { return &fakeStandDownChecker{} },
		held:        func() []*beads.NativeDoltStore { heldCalls++; return nil },
		reopen:      func() {},
	}
	dirty := &atomic.Bool{}
	lastProviderName := ""
	prevPoolRunning := map[string]bool{}
	cr.tick(context.Background(), dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "patrol")
	if heldCalls == 0 {
		t.Fatal("the native stand-down check did not run on a pressure-skipped tick")
	}
}
