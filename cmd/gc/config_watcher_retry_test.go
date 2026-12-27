package main

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

func TestConfigWatcherRetryAndDoctor(t *testing.T) {
	var log bytes.Buffer
	var dirty atomic.Bool
	now := time.Unix(1000, 0)
	calls := 0
	cityPath := t.TempDir()
	cr := &CityRuntime{cityPath: cityPath, tomlPath: filepath.Join(cityPath, "city.toml"), configDirty: &dirty, stderr: &log, logPrefix: "test"}
	cr.watchConfig = func(targets []config.WatchTarget, delay time.Duration, dirty *atomic.Bool, wake *controllerWake) (func(), error) {
		return watchConfigTargetsWithConstructor(targets, delay, dirty, wake, &log, func() (*fsnotify.Watcher, error) {
			calls++
			if calls < 3 {
				return nil, syscall.EMFILE
			}
			return fsnotify.NewWatcher()
		})
	}
	cr.startConfigWatcher(now)
	check := &configWatcherDoctorCheck{query: func(string) (configWatcherStatus, error) { return cr.configWatcherStatus(), nil }}
	result := check.Run(&doctor.CheckContext{})
	if result.Status != doctor.StatusWarning || !strings.Contains(result.Message, "too many open files") || !strings.Contains(result.FixHint, "fs.inotify.max_user_instances") {
		t.Fatalf("doctor failure = %+v", result)
	}
	cr.retryConfigWatcher(now.Add(configWatcherRetryInterval - time.Nanosecond))
	if calls != 1 {
		t.Fatalf("retried early: %d", calls)
	}
	cr.retryConfigWatcher(now.Add(configWatcherRetryInterval))
	if calls != 2 || strings.Count(log.String(), "test: config watcher:") != 1 {
		t.Fatalf("calls %d, log %q", calls, log.String())
	}
	// A config edit while unwatched must be picked up on recovery.
	cr.retryConfigWatcher(now.Add(2 * configWatcherRetryInterval))
	if calls != 3 || !dirty.Load() {
		t.Fatalf("recovery calls=%d dirty=%v", calls, dirty.Load())
	}
	dirty.Store(false)
	cr.retryConfigWatcher(now.Add(3 * configWatcherRetryInterval))
	if calls != 3 || dirty.Load() {
		t.Fatalf("healthy watcher retried or marked dirty")
	}
	if got := check.Run(&doctor.CheckContext{}); got.Status != doctor.StatusOK {
		t.Fatalf("recovered doctor = %+v", got)
	}
	cr.watchConfig = func(_ []config.WatchTarget, _ time.Duration, _ *atomic.Bool, _ *controllerWake) (func(), error) {
		return func() {}, syscall.EMFILE
	}
	cr.startConfigWatcher(now.Add(4 * configWatcherRetryInterval))
	cr.retryConfigWatcher(now.Add(5 * configWatcherRetryInterval))
	if got := strings.Count(log.String(), "test: config watcher:"); got != 2 {
		t.Fatalf("failure episodes logged %d times, want 2: %q", got, log.String())
	}
	cr.stopConfigWatcher()
}

func TestConfigWatcherDoctorUnknown(t *testing.T) {
	c := &configWatcherDoctorCheck{query: func(string) (configWatcherStatus, error) {
		return configWatcherStatus{}, errors.New("controller unavailable")
	}}
	if got := c.Run(&doctor.CheckContext{}); got.Status == doctor.StatusOK {
		t.Fatalf("unavailable controller reported healthy: %+v", got)
	}
}

func TestConfigWatcherRecoveryReloadsMissedEdit(t *testing.T) {
	f := newReadyWorkReloadFixture(t)
	stubReloadBeadsLifecycle(t, func(string, string, *config.City, cityStoreRecord, io.Writer) error { return nil })
	now := time.Unix(1000, 0)
	attempts := 0
	f.cr.watchConfig = func(_ []config.WatchTarget, _ time.Duration, _ *atomic.Bool, _ *controllerWake) (func(), error) {
		attempts++
		if attempts == 1 {
			return func() {}, syscall.EMFILE
		}
		return func() {}, nil
	}
	f.cr.startConfigWatcher(now)
	oldRevision := f.cr.configRev
	writeCityRuntimeConfigWithOneSecondShutdownTimeout(t, f.tomlPath)
	f.cr.retryConfigWatcher(now.Add(configWatcherRetryInterval))
	if got := f.tickReload(); got != reloadOutcomeApplied {
		t.Fatalf("recovery reload = %q", got)
	}
	if f.cr.configRev == oldRevision {
		t.Fatal("the edit made while unwatched was not published")
	}
}

func TestConfigWatcherStatusSocket(t *testing.T) {
	var log bytes.Buffer
	cityPath := t.TempDir()
	cr := &CityRuntime{cityPath: cityPath, tomlPath: "city.toml", stderr: &log, configDirty: &atomic.Bool{}}
	cr.watchConfig = func(_ []config.WatchTarget, _ time.Duration, _ *atomic.Bool, _ *controllerWake) (func(), error) {
		return func() {}, syscall.EMFILE
	}
	cr.startConfigWatcher(time.Now())
	registerConfigWatcherRuntime(cr)
	defer unregisterConfigWatcherRuntime(cr)
	lis, err := startControllerSocket(cityPath, controllerHostingStandalone, func() {}, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lis.Close() }()
	check := &configWatcherDoctorCheck{query: queryConfigWatcherStatus}
	got := check.Run(&doctor.CheckContext{CityPath: cityPath})
	if got.Status != doctor.StatusWarning || !strings.Contains(got.FixHint, "fs.inotify.max_user_instances") {
		t.Fatalf("socket doctor = %+v", got)
	}
	cr.watchConfig = func(_ []config.WatchTarget, _ time.Duration, _ *atomic.Bool, _ *controllerWake) (func(), error) {
		return func() {}, nil
	}
	cr.retryConfigWatcher(time.Now().Add(2 * configWatcherRetryInterval))
	if got = check.Run(&doctor.CheckContext{CityPath: cityPath}); got.Status != doctor.StatusOK {
		t.Fatalf("recovered socket doctor = %+v", got)
	}
}
