package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
)

const (
	configWatcherRetryInterval = time.Minute
	configWatcherStatusCommand = "config-watcher-status"
)

// configWatcherRuntimes lets the local controller socket find its city's live
// watcher state. A replacement runtime cannot be removed by its predecessor.
var configWatcherRuntimes sync.Map

func registerConfigWatcherRuntime(cr *CityRuntime) {
	configWatcherRuntimes.Store(normalizePathForCompare(cr.cityPath), cr)
}

func unregisterConfigWatcherRuntime(cr *CityRuntime) {
	configWatcherRuntimes.CompareAndDelete(normalizePathForCompare(cr.cityPath), cr)
}

type configWatcherStatus struct {
	Error        string `json:"error"`
	InotifyLimit bool   `json:"inotify_limit"`
}

func (cr *CityRuntime) configWatcherStatus() configWatcherStatus {
	cr.watchMu.Lock()
	defer cr.watchMu.Unlock()
	if cr.watchErr == nil {
		return configWatcherStatus{}
	}
	return configWatcherStatus{Error: cr.watchErr.Error(), InotifyLimit: errors.Is(cr.watchErr, syscall.EMFILE)}
}

// startConfigWatcher starts or replaces the watcher, logging once per failure
// episode and retaining the latest error for doctor and bounded retries.
func (cr *CityRuntime) startConfigWatcher(now time.Time) {
	if cr.tomlPath == "" {
		return
	}
	err := cr.restartConfigWatcher()
	cr.watchMu.Lock()
	firstFailure := err != nil && cr.watchErr == nil
	cr.watchErr = err
	if err != nil {
		cr.watchRetryAt = now.Add(configWatcherRetryInterval)
	} else {
		cr.watchRetryAt = time.Time{}
	}
	cr.watchMu.Unlock()
	if firstFailure {
		fmt.Fprintf(cr.stderr, "%s: config watcher: %v (retrying on controller ticks)\n", cr.logPrefix, err) //nolint:errcheck // best effort
	}
}

func (cr *CityRuntime) retryConfigWatcher(now time.Time) {
	cr.watchMu.Lock()
	due := cr.watchErr != nil && !now.Before(cr.watchRetryAt)
	cr.watchMu.Unlock()
	if !due {
		return
	}
	cr.startConfigWatcher(now)
	cr.watchMu.Lock()
	recovered := cr.watchErr == nil
	cr.watchMu.Unlock()
	if recovered {
		// Catch edits made while there was no watcher.
		cr.configDirty.Store(true)
	}
}

// configWatcherDoctorCheck warns when the running controller has no config
// watcher. A state it cannot read is reported as unknown, not as a warning.
type configWatcherDoctorCheck struct {
	query func(string) (configWatcherStatus, error)
}

func (*configWatcherDoctorCheck) Name() string                   { return "config-watcher" }
func (*configWatcherDoctorCheck) CanFix() bool                   { return false }
func (*configWatcherDoctorCheck) WarmupEligible() bool           { return false }
func (*configWatcherDoctorCheck) Fix(*doctor.CheckContext) error { return nil }
func (c *configWatcherDoctorCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	st, err := c.query(ctx.CityPath)
	if err != nil {
		// A stopped controller has no watcher to lose, and other checks report it.
		r := okCheck(c.Name(), "config watcher state unknown (controller not answering, or a gc that predates the config-watcher status)")
		r.Details = append(r.Details, err.Error())
		return r
	}
	if st.Error == "" {
		return okCheck(c.Name(), "controller config watcher is running")
	}
	hint := "check the controller log and resolve the watcher creation error; the controller retries automatically"
	if st.InotifyLimit {
		hint = "free inotify instances or raise fs.inotify.max_user_instances; the controller retries automatically"
	}
	return warnCheck(c.Name(), "config watcher unavailable: "+st.Error, hint, nil)
}

func queryConfigWatcherStatus(cityPath string) (configWatcherStatus, error) {
	var st configWatcherStatus
	resp, err := sendControllerCommandWithTimeouts(cityPath, configWatcherStatusCommand, 500*time.Millisecond, 500*time.Millisecond, 2*time.Second)
	if err == nil {
		err = json.Unmarshal(resp, &st)
	}
	return st, err
}
