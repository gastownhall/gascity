package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

var (
	statusProviderCallTimeout    = statusProviderCallTimeoutDefault
	statusProviderTimeoutWarning = func() {
		fmt.Fprintln(os.Stderr, "gc status: runtime status probe timed out; using partial status")
	}
)

type statusProvider struct {
	base     runtime.Provider
	warnOnce sync.Once
	// partial is set by any incomplete runtime read on this provider.
	partial atomic.Bool
	// unattributed is set when an incomplete read cannot be tied to one
	// session (a prefix ListRunning, or a probe with no name). Every row is
	// then unknown, exactly as when only the city-wide flag existed.
	unattributed atomic.Bool
	// partialNames holds the session names whose own probe or observation
	// was incomplete, so a renderer can mark only those rows unknown.
	partialNames sync.Map // map[string]struct{}
}

var (
	_ runtime.RelaunchProvider            = (*statusProvider)(nil)
	_ runtime.LivenessObserverWithError   = (*statusProvider)(nil)
	_ runtime.AttachmentObserverWithError = (*statusProvider)(nil)
)

func statusProviderPartial(sp any) bool {
	p, ok := sp.(*statusProvider)
	return ok && p.partial.Load()
}

// statusProviderPartialForName reports whether the runtime state of the named
// session is unknown: its own probe or observation was incomplete, or an
// incomplete read could not be attributed to any single session. Unlike
// statusProviderPartial (city-wide), it lets a renderer tell a row whose probe
// timed out from an unrelated row that was observed not running.
func statusProviderPartialForName(sp any, name string) bool {
	p, ok := sp.(*statusProvider)
	if !ok {
		return false
	}
	if p.unattributed.Load() {
		return true
	}
	if name == "" {
		return false
	}
	_, found := p.partialNames.Load(name)
	return found
}

// markStatusProviderPartialForName records an incomplete read of the named
// session. An empty name marks every session unknown.
func markStatusProviderPartialForName(sp any, name string) {
	if p, ok := sp.(*statusProvider); ok {
		p.markPartial(name)
	}
}

func (p *statusProvider) markPartial(name string) {
	p.partial.Store(true)
	if name == "" {
		p.unattributed.Store(true)
		return
	}
	p.partialNames.Store(name, struct{}{})
}

func (p *statusProvider) StatusPartial() bool {
	return p.partial.Load()
}

func newBoundedStatusProvider(base runtime.Provider) runtime.Provider {
	if sp, ok := base.(*statusProvider); ok {
		return sp
	}
	return &statusProvider{base: base}
}

// boundedStatusCall runs fn against statusProviderCallTimeout. On timeout it
// returns fallback and marks name partial; an empty name marks every session.
func boundedStatusCall[T any](p *statusProvider, name string, fallback T, fn func() T) T {
	if statusProviderCallTimeout <= 0 {
		return fn()
	}
	resultCh := make(chan T, 1)
	go func() {
		resultCh <- fn()
	}()
	select {
	case result := <-resultCh:
		return result
	case <-time.After(statusProviderCallTimeout):
		p.markPartial(name)
		p.warnOnce.Do(statusProviderTimeoutWarning)
		return fallback
	}
}

func (p *statusProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	return p.base.Start(ctx, name, cfg)
}

func (p *statusProvider) Stop(name string) error {
	return p.base.Stop(name)
}

func (p *statusProvider) Interrupt(name string) error {
	return p.base.Interrupt(name)
}

func (p *statusProvider) IsRunning(name string) bool {
	return boundedStatusCall(p, name, false, func() bool {
		return p.base.IsRunning(name)
	})
}

func (p *statusProvider) IsAttached(name string) bool {
	return boundedStatusCall(p, name, false, func() bool {
		return p.base.IsAttached(name)
	})
}

// IsAttachedWithError forwards the error-bearing attachment probe. A timed-out
// probe answers unavailable rather than "not attached".
func (p *statusProvider) IsAttachedWithError(name string) (bool, error) {
	type result struct {
		attached bool
		err      error
	}
	fallbackErr := fmt.Errorf("%w: status attachment probe timed out", runtime.ErrRuntimeUnavailable)
	got := boundedStatusCall(p, name, result{err: fallbackErr}, func() result {
		attached, err := runtime.IsAttachedWithError(p.base, name)
		return result{attached: attached, err: err}
	})
	return got.attached, got.err
}

func (p *statusProvider) Attach(name string) error {
	return p.base.Attach(name)
}

func (p *statusProvider) ProcessAlive(name string, processNames []string) bool {
	return boundedStatusCall(p, name, false, func() bool {
		return p.base.ProcessAlive(name, processNames)
	})
}

func (p *statusProvider) ObserveLiveness(name string, processNames []string) runtime.Liveness {
	return boundedStatusCall(p, name, runtime.Liveness{}, func() runtime.Liveness {
		return runtime.ObserveLiveness(p.base, name, processNames)
	})
}

func (p *statusProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	type result struct {
		observation runtime.Liveness
		err         error
	}
	fallbackErr := fmt.Errorf("%w: status liveness probe timed out", runtime.ErrRuntimeUnavailable)
	got := boundedStatusCall(p, name, result{err: fallbackErr}, func() result {
		observation, err := runtime.ObserveLivenessWithError(p.base, name, processNames)
		return result{observation: observation, err: err}
	})
	return got.observation, got.err
}

func (p *statusProvider) Nudge(name string, content []runtime.ContentBlock) error {
	return p.base.Nudge(name, content)
}

func (p *statusProvider) SetMeta(name, key, value string) error {
	return p.base.SetMeta(name, key, value)
}

func (p *statusProvider) GetMeta(name, key string) (string, error) {
	result := boundedStatusCall(p, name, struct {
		value string
		err   error
	}{}, func() struct {
		value string
		err   error
	} {
		value, err := p.base.GetMeta(name, key)
		return struct {
			value string
			err   error
		}{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) RemoveMeta(name, key string) error {
	return p.base.RemoveMeta(name, key)
}

func (p *statusProvider) Peek(name string, lines int) (string, error) {
	result := boundedStatusCall(p, name, struct {
		value string
		err   error
	}{}, func() struct {
		value string
		err   error
	} {
		value, err := p.base.Peek(name, lines)
		return struct {
			value string
			err   error
		}{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) ListRunning(prefix string) ([]string, error) {
	// A prefix listing spans many sessions, so a timeout here leaves every
	// session's state unknown.
	result := boundedStatusCall(p, "", struct {
		value []string
		err   error
	}{}, func() struct {
		value []string
		err   error
	} {
		value, err := p.base.ListRunning(prefix)
		return struct {
			value []string
			err   error
		}{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) RouteACP(name string) {
	if router, ok := p.base.(interface{ RouteACP(string) }); ok {
		router.RouteACP(name)
	}
}

func (p *statusProvider) GetLastActivity(name string) (time.Time, error) {
	result := boundedStatusCall(p, name, struct {
		value time.Time
		err   error
	}{}, func() struct {
		value time.Time
		err   error
	} {
		value, err := p.base.GetLastActivity(name)
		return struct {
			value time.Time
			err   error
		}{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) ClearScrollback(name string) error {
	return p.base.ClearScrollback(name)
}

func (p *statusProvider) CopyTo(name, src, relDst string) error {
	return p.base.CopyTo(name, src, relDst)
}

func (p *statusProvider) SendKeys(name string, keys ...string) error {
	return p.base.SendKeys(name, keys...)
}

func (p *statusProvider) RunLive(name string, cfg runtime.Config) error {
	return p.base.RunLive(name, cfg)
}

// Relaunch forwards a warm-box agent relaunch to the wrapped provider when it
// supports one, so the reconciler's RelaunchProvider type-assert is not masked
// by the status wrapper. Not bounded — it is a mutation, not a status probe.
func (p *statusProvider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	if rp, ok := p.base.(runtime.RelaunchProvider); ok {
		return rp.Relaunch(ctx, name, cfg)
	}
	return runtime.ErrRelaunchUnsupported
}

func (p *statusProvider) Capabilities() runtime.ProviderCapabilities {
	return p.base.Capabilities()
}

func (p *statusProvider) Pending(name string) (*runtime.PendingInteraction, error) {
	ip, ok := p.base.(runtime.InteractionProvider)
	if !ok {
		return nil, nil
	}
	result := boundedStatusCall(p, name, struct {
		value *runtime.PendingInteraction
		err   error
	}{}, func() struct {
		value *runtime.PendingInteraction
		err   error
	} {
		value, err := ip.Pending(name)
		return struct {
			value *runtime.PendingInteraction
			err   error
		}{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) Respond(name string, response runtime.InteractionResponse) error {
	ip, ok := p.base.(runtime.InteractionProvider)
	if !ok {
		return runtime.ErrInteractionUnsupported
	}
	return ip.Respond(name, response)
}
