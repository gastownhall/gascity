package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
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

	// statusPassTimeout bounds how long one status pass keeps waiting on a
	// runtime whose probes have overrun at least one per-call budget. A
	// value <= 0 disables the pass budget.
	statusPassTimeout = statusPassTimeoutDefault
)

// statusPassTimeoutDefault is the wall-clock budget for one status pass,
// counted from the first per-call overrun: once this much time has passed
// after a probe first exceeded its per-call budget, probes without an answer
// in hand return their fallback at once and start no runtime call. A fully
// hung runtime therefore costs one per-call budget plus this ceiling,
// whatever the city size.
const statusPassTimeoutDefault = 5 * time.Second

// One gc status pass treats the runtime as a point-in-time snapshot: each
// distinct read-only probe runs once per pass, concurrent callers share the
// in-flight call, and a caller whose budget expires still leaves the answer
// in place for the next one. The cells below hold that snapshot.

// statusProbeMethod identifies a read-only provider probe for the per-pass
// snapshot. A typed enum rather than a method-name string keeps probe keys
// comparable and collision-free.
type statusProbeMethod uint8

const (
	statusProbeIsRunning statusProbeMethod = iota
	statusProbeIsAttached
	statusProbeIsAttachedWithError
	statusProbeProcessAlive
	statusProbeObserveLiveness
	statusProbeObserveLivenessWithError
	statusProbeGetMeta
	statusProbeListRunning
	statusProbeGetLastActivity
)

// statusProbeKey identifies one read-only probe by method and arguments. arg
// carries the GetMeta key or ListRunning prefix, or the ProcessAlive /
// liveness process names joined by "\x00" (a byte no session or process name
// may contain, so joined names cannot collide).
type statusProbeKey struct {
	method statusProbeMethod
	name   string // session name; "" for ListRunning
	arg    string
}

// statusProbeNamesArg renders a process-name list into a probe key argument.
func statusProbeNamesArg(names []string) string {
	return strings.Join(names, "\x00")
}

// statusProbe is one memoized probe answer. value is written once and then
// done is closed; closing done publishes value with a happens-before edge.
type statusProbe[T any] struct {
	done  chan struct{}
	value T
}

type statusProvider struct {
	base     runtime.Provider
	warnOnce sync.Once
	partial  atomic.Bool

	// mu guards the per-pass probe snapshot. It is never held while calling
	// the base provider or while waiting for a probe's answer.
	mu        sync.Mutex
	probes    map[statusProbeKey]any // one *statusProbe[T] cell per key; T fixed by key.method
	stalledAt time.Time              // first per-call overrun in this pass; zero until one happens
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

func markStatusProviderPartial(sp any) {
	if p, ok := sp.(*statusProvider); ok {
		p.partial.Store(true)
	}
}

func (p *statusProvider) StatusPartial() bool {
	return p.partial.Load()
}

func newBoundedStatusProvider(base runtime.Provider) runtime.Provider {
	if sp, ok := base.(*statusProvider); ok {
		return sp
	}
	return &statusProvider{base: base, probes: make(map[statusProbeKey]any)}
}

// memoStatusCall runs fn at most once per pass for key and shares the answer
// with every caller, in flight and afterwards. What fn returns — including a
// base error — is the memoized answer: a failed probe is a real observation
// for this pass. The timeout fallback is never stored; only the caller whose
// wait expired receives it, and the cell keeps waiting for the base.
func memoStatusCall[T any](p *statusProvider, key statusProbeKey, fallback T, fn func() T) T {
	p.mu.Lock()
	var cell *statusProbe[T]
	if raw, ok := p.probes[key]; ok {
		cell, _ = raw.(*statusProbe[T]) // a type mismatch counts as a miss
	}
	if cell == nil && p.passBudgetSpentLocked() {
		// The runtime already stalled this pass for a full budget window;
		// a fresh probe would only fork work whose answer cannot arrive in
		// time, so answer the fallback without calling the base.
		p.mu.Unlock()
		p.partial.Store(true)
		return fallback
	}
	if cell == nil {
		cell = &statusProbe[T]{done: make(chan struct{})}
		if p.probes == nil {
			p.probes = make(map[statusProbeKey]any)
		}
		p.probes[key] = cell
		p.mu.Unlock()
		go func() {
			cell.value = fn()
			close(cell.done)
		}()
	} else {
		p.mu.Unlock()
	}
	return awaitStatusProbe(p, cell, fallback)
}

// passBudgetSpentLocked reports whether the pass budget has elapsed since the
// first per-call overrun. Callers hold p.mu.
func (p *statusProvider) passBudgetSpentLocked() bool {
	if p.stalledAt.IsZero() || statusPassTimeout <= 0 {
		return false
	}
	return time.Now().After(p.stalledAt.Add(statusPassTimeout))
}

// awaitStatusProbe waits for a probe cell's answer, bounded by the per-call
// timeout and by whatever remains of the pass budget once a probe has
// overrun. A caller whose wait expires gets fallback and starts the pass
// clock on the first overrun; the cell stays in the snapshot so its late
// answer serves the next caller.
func awaitStatusProbe[T any](p *statusProvider, cell *statusProbe[T], fallback T) T {
	select {
	case <-cell.done:
		return cell.value
	default:
	}
	if statusProviderCallTimeout <= 0 {
		<-cell.done
		return cell.value
	}
	wait := statusProviderCallTimeout
	p.mu.Lock()
	if !p.stalledAt.IsZero() && statusPassTimeout > 0 {
		if remaining := time.Until(p.stalledAt.Add(statusPassTimeout)); remaining < wait {
			wait = remaining
		}
	}
	p.mu.Unlock()
	if wait <= 0 {
		p.partial.Store(true)
		return fallback
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-cell.done:
		return cell.value
	case <-timer.C:
		p.mu.Lock()
		if p.stalledAt.IsZero() {
			p.stalledAt = time.Now()
		}
		p.mu.Unlock()
		p.partial.Store(true)
		p.warnOnce.Do(statusProviderTimeoutWarning)
		return fallback
	}
}

// boundedStatusCall bounds one provider call without memoizing it: a fresh
// cell that is never stored in the snapshot. Used for content reads a pass
// never repeats (Peek, Pending).
func boundedStatusCall[T any](p *statusProvider, fallback T, fn func() T) T {
	cell := &statusProbe[T]{done: make(chan struct{})}
	go func() {
		cell.value = fn()
		close(cell.done)
	}()
	return awaitStatusProbe(p, cell, fallback)
}

// dropSnapshot discards the per-pass probe snapshot so later probes re-read
// the runtime. Called after every mutating provider call, successful or not:
// a failed mutation may still have changed runtime state. Callers already
// waiting on an orphaned cell still get its answer; they were concurrent with
// the mutation. stalledAt is kept: a stall is evidence about the runtime, not
// about the snapshot.
func (p *statusProvider) dropSnapshot() {
	p.mu.Lock()
	p.probes = nil
	p.mu.Unlock()
}

func (p *statusProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	err := p.base.Start(ctx, name, cfg)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) Stop(name string) error {
	err := p.base.Stop(name)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) Interrupt(name string) error {
	err := p.base.Interrupt(name)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) IsRunning(name string) bool {
	return memoStatusCall(p, statusProbeKey{method: statusProbeIsRunning, name: name}, false, func() bool {
		return p.base.IsRunning(name)
	})
}

func (p *statusProvider) IsAttached(name string) bool {
	return memoStatusCall(p, statusProbeKey{method: statusProbeIsAttached, name: name}, false, func() bool {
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
	got := memoStatusCall(p, statusProbeKey{method: statusProbeIsAttachedWithError, name: name}, result{err: fallbackErr}, func() result {
		attached, err := runtime.IsAttachedWithError(p.base, name)
		return result{attached: attached, err: err}
	})
	return got.attached, got.err
}

func (p *statusProvider) Attach(name string) error {
	err := p.base.Attach(name)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) ProcessAlive(name string, processNames []string) bool {
	return memoStatusCall(p, statusProbeKey{method: statusProbeProcessAlive, name: name, arg: statusProbeNamesArg(processNames)}, false, func() bool {
		return p.base.ProcessAlive(name, processNames)
	})
}

func (p *statusProvider) ObserveLiveness(name string, processNames []string) runtime.Liveness {
	return memoStatusCall(p, statusProbeKey{method: statusProbeObserveLiveness, name: name, arg: statusProbeNamesArg(processNames)}, runtime.Liveness{}, func() runtime.Liveness {
		return runtime.ObserveLiveness(p.base, name, processNames)
	})
}

func (p *statusProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	type result struct {
		observation runtime.Liveness
		err         error
	}
	fallbackErr := fmt.Errorf("%w: status liveness probe timed out", runtime.ErrRuntimeUnavailable)
	got := memoStatusCall(p, statusProbeKey{method: statusProbeObserveLivenessWithError, name: name, arg: statusProbeNamesArg(processNames)}, result{err: fallbackErr}, func() result {
		observation, err := runtime.ObserveLivenessWithError(p.base, name, processNames)
		return result{observation: observation, err: err}
	})
	return got.observation, got.err
}

func (p *statusProvider) Nudge(name string, content []runtime.ContentBlock) error {
	err := p.base.Nudge(name, content)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) SetMeta(name, key, value string) error {
	err := p.base.SetMeta(name, key, value)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) GetMeta(name, key string) (string, error) {
	type result struct {
		value string
		err   error
	}
	got := memoStatusCall(p, statusProbeKey{method: statusProbeGetMeta, name: name, arg: key}, result{}, func() result {
		value, err := p.base.GetMeta(name, key)
		return result{value: value, err: err}
	})
	return got.value, got.err
}

func (p *statusProvider) RemoveMeta(name, key string) error {
	err := p.base.RemoveMeta(name, key)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) Peek(name string, lines int) (string, error) {
	type result struct {
		value string
		err   error
	}
	got := boundedStatusCall(p, result{}, func() result {
		value, err := p.base.Peek(name, lines)
		return result{value: value, err: err}
	})
	return got.value, got.err
}

func (p *statusProvider) ListRunning(prefix string) ([]string, error) {
	type result struct {
		value []string
		err   error
	}
	got := memoStatusCall(p, statusProbeKey{method: statusProbeListRunning, arg: prefix}, result{}, func() result {
		value, err := p.base.ListRunning(prefix)
		return result{value: value, err: err}
	})
	// Clone so a caller that mutates its slice cannot corrupt the snapshot.
	return slices.Clone(got.value), got.err
}

// RouteACP reroutes a session name to the ACP backend when the base supports
// it, then drops the snapshot: later probes for that name are answered by a
// different backend, so earlier answers no longer apply. The drop happens
// even without a base router — rerouting is a mutation either way.
func (p *statusProvider) RouteACP(name string) {
	if router, ok := p.base.(interface{ RouteACP(string) }); ok {
		router.RouteACP(name)
	}
	p.dropSnapshot()
}

func (p *statusProvider) GetLastActivity(name string) (time.Time, error) {
	type result struct {
		value time.Time
		err   error
	}
	got := memoStatusCall(p, statusProbeKey{method: statusProbeGetLastActivity, name: name}, result{}, func() result {
		value, err := p.base.GetLastActivity(name)
		return result{value: value, err: err}
	})
	return got.value, got.err
}

func (p *statusProvider) ClearScrollback(name string) error {
	err := p.base.ClearScrollback(name)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) CopyTo(name, src, relDst string) error {
	err := p.base.CopyTo(name, src, relDst)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) SendKeys(name string, keys ...string) error {
	err := p.base.SendKeys(name, keys...)
	p.dropSnapshot()
	return err
}

func (p *statusProvider) RunLive(name string, cfg runtime.Config) error {
	err := p.base.RunLive(name, cfg)
	p.dropSnapshot()
	return err
}

// Relaunch forwards a warm-box agent relaunch to the wrapped provider when it
// supports one, so the reconciler's RelaunchProvider type-assert is not masked
// by the status wrapper. Not bounded — it is a mutation, not a status probe —
// and like every mutation it drops the snapshot.
func (p *statusProvider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	var err error
	if rp, ok := p.base.(runtime.RelaunchProvider); ok {
		err = rp.Relaunch(ctx, name, cfg)
	} else {
		err = runtime.ErrRelaunchUnsupported
	}
	p.dropSnapshot()
	return err
}

func (p *statusProvider) Capabilities() runtime.ProviderCapabilities {
	return p.base.Capabilities()
}

func (p *statusProvider) Pending(name string) (*runtime.PendingInteraction, error) {
	ip, ok := p.base.(runtime.InteractionProvider)
	if !ok {
		return nil, nil
	}
	type result struct {
		value *runtime.PendingInteraction
		err   error
	}
	got := boundedStatusCall(p, result{}, func() result {
		value, err := ip.Pending(name)
		return result{value: value, err: err}
	})
	return got.value, got.err
}

func (p *statusProvider) Respond(name string, response runtime.InteractionResponse) error {
	var err error
	if ip, ok := p.base.(runtime.InteractionProvider); ok {
		err = ip.Respond(name, response)
	} else {
		err = runtime.ErrInteractionUnsupported
	}
	p.dropSnapshot()
	return err
}
