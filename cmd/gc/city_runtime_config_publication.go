package main

import (
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessiontmux "github.com/gastownhall/gascity/internal/runtime/tmux"
)

// publishRuntimeConfig keeps the loop-owned and API-visible runtime snapshots
// on the same accepted revision. The controller state decides first: a
// rejection means a newer config (an API mutation or an on-disk edit) won
// while this reload was preparing its candidate, so none of the loop's
// config/provider pointers may advance to the stale candidate.
func (cr *CityRuntime) publishRuntimeConfig(
	cfg *config.City,
	sp runtime.Provider,
	dops drainOps,
	revision string,
) bool {
	if cr.cs != nil && !cr.cs.updateFromRuntime(cfg, sp, revision) {
		return false
	}
	if cfg != nil {
		limits := tmuxConfigFromSession(cfg.Session, "", "").Limits()
		if cr.cfg == nil || limits != tmuxConfigFromSession(cr.cfg.Session, "", "").Limits() {
			publishSessionLimits(sp, limits)
		}
	}
	cr.serviceStateMu.Lock()
	cr.cfg = cfg
	cr.sp = sp
	cr.dops = dops
	cr.publishedRev = revision
	cr.serviceStateMu.Unlock()
	cr.demandSnapshot = nil
	publishProgramStatusMode(cfg, sp)
	return true
}

// serviceProviderSnapshot returns the config and provider a reload last
// published, read together under serviceStateMu, for lanes that read the
// provider off the controller goroutine.
func (cr *CityRuntime) serviceProviderSnapshot() (*config.City, runtime.Provider) {
	cr.serviceStateMu.RLock()
	defer cr.serviceStateMu.RUnlock()
	return cr.cfg, cr.sp
}

// serviceEnvSnapshot returns the config, provider and config revision a
// reload last published, read together under serviceStateMu, for the v2
// runtime's environment.
func (cr *CityRuntime) serviceEnvSnapshot() (*config.City, runtime.Provider, string) {
	cr.serviceStateMu.RLock()
	defer cr.serviceStateMu.RUnlock()
	return cr.cfg, cr.sp, cr.publishedRev
}

// requestConfigReloadRetry leaves a config reload pending for the next tick.
// It deliberately does not poke: whoever superseded the candidate (the config
// watcher or an API mutation) already pokes, and a rejection that repeats on
// the same on-disk revision would otherwise hot-loop reconciliation ticks.
func (cr *CityRuntime) requestConfigReloadRetry() {
	cr.reloadMu.Lock()
	if cr.configDirty == nil {
		cr.configDirty = &atomic.Bool{}
	}
	cr.configDirty.Store(true)
	cr.reloadMu.Unlock()
}

// publishSessionLimits walks the accepted provider tree, including legs
// carried across a composition change. A rejected revision never gets here.
func publishSessionLimits(sp runtime.Provider, l sessiontmux.SessionLimits) {
	switch p := sp.(type) {
	case runtime.BackendsProvider:
		for _, backend := range p.Backends() {
			publishSessionLimits(backend.Provider, l)
		}
	case interface {
		SetSessionLimits(sessiontmux.SessionLimits)
	}:
		p.SetSessionLimits(l)
	case interface {
		SetSetupTimeouts(time.Duration, time.Duration)
	}:
		p.SetSetupTimeouts(l.SetupTimeout, l.SetupMaxTimeout)
	}
}
