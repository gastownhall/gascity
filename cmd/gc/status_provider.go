package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// statusPassTimeoutDefault bounds how long a status pass keeps waiting on the
// runtime once a probe has overrun its per-call limit, so a hung runtime costs
// one bounded wait rather than one per probe. A value <= 0 disables the bound.
const statusPassTimeoutDefault = 5 * time.Second

// statusObservationProviderCalls is how many bounded provider calls the status
// observation of one running session makes in sequence: the GC_PROVIDER read
// that picks its runtime handle, then the handle's liveness probe, its
// suspended and GC_SESSION_ID reads, its attachment probe and its last
// activity read (worker.RuntimeHandle.LiveObservation).
const statusObservationProviderCalls = 6

// statusObservationTimeoutDefault bounds the observation of one session for a
// status read. It lets every bounded provider call the observation makes take
// up to its per-call limit, with one more limit to spare for the work between
// the calls, so a session whose probes are slow but within their limits gets a
// real answer. A hung runtime is bounded by the per-call limits and the pass
// budget instead.
const statusObservationTimeoutDefault = (statusObservationProviderCalls + 1) * statusProviderCallTimeoutDefault

var (
	statusProviderCallTimeout    = statusProviderCallTimeoutDefault
	statusPassTimeout            = statusPassTimeoutDefault
	statusProviderTimeoutWarning = func() {
		fmt.Fprintln(os.Stderr, "gc status: runtime status probe timed out; using partial status")
	}
	statusPassBudgetWarning = func() {
		fmt.Fprintf(os.Stderr, "gc status: runtime still stalled %s after the first probe timeout; not waiting on the remaining runtime probes; using partial status\n", statusPassTimeout)
	}
)

// statusProbeMethod names a memoized read-only provider probe.
type statusProbeMethod uint8

const (
	statusProbeIsRunning statusProbeMethod = iota + 1
	statusProbeIsAttached
	statusProbeIsAttachedWithError
	statusProbeProcessAlive
	statusProbeObserveLiveness
	statusProbeObserveLivenessWithError
	statusProbeGetMeta
	statusProbeListRunning
	statusProbeGetLastActivity
)

// statusProbeKey identifies one read-only probe by method and arguments.
type statusProbeKey struct {
	method statusProbeMethod
	name   string // session name; "" for ListRunning
	arg    string // GetMeta key, ListRunning prefix, or encoded process names
}

// statusProbe is one provider call's answer, shared by every caller asking the
// same question. done is closed after value is written.
type statusProbe[T any] struct {
	done  chan struct{}
	value T
}

// statusResult carries a provider answer together with its error.
type statusResult[T any] struct {
	value T
	err   error
}

// statusProvider bounds the runtime probes of one status pass and treats the
// pass as a point-in-time snapshot of the runtime: identical read-only probes
// run once and every caller shares the answer, including an answer that
// arrives after its first caller's limit expired. Any mutation through the
// wrapper drops the snapshot.
type statusProvider struct {
	base           runtime.Provider
	warnOnce       sync.Once
	budgetWarnOnce sync.Once
	partial        atomic.Bool

	mu sync.Mutex
	// probes holds *statusProbe[T] values; T is fixed by the key's method.
	probes map[statusProbeKey]any
	// stalledAt is when a probe first overran its per-call limit; zero until
	// one does. The pass budget counts from it.
	stalledAt time.Time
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
	return &statusProvider{base: base}
}

// startStatusProbe runs fn in the background and returns the cell its answer
// lands in.
func startStatusProbe[T any](fn func() T) *statusProbe[T] {
	cell := &statusProbe[T]{done: make(chan struct{})}
	go func() {
		cell.value = fn()
		close(cell.done)
	}()
	return cell
}

// memoStatusCall answers a read-only probe from the pass snapshot, starting
// the provider call only when no caller has asked the same question yet.
// Whatever fn returns, including an error, is this pass's answer; the
// timeout fallback is never stored.
func memoStatusCall[T any](p *statusProvider, key statusProbeKey, fallback T, fn func() T) T {
	p.mu.Lock()
	cell, ok := p.probes[key].(*statusProbe[T])
	if !ok {
		if p.passBudgetSpentLocked() {
			p.mu.Unlock()
			p.passBudgetSpent()
			return fallback
		}
		if p.probes == nil {
			p.probes = make(map[statusProbeKey]any)
		}
		cell = startStatusProbe(fn)
		p.probes[key] = cell
	}
	p.mu.Unlock()
	return awaitStatusProbe(p, cell, fallback)
}

// boundedStatusCall bounds a probe whose answer is not shared with later
// callers.
func boundedStatusCall[T any](p *statusProvider, fallback T, fn func() T) T {
	p.mu.Lock()
	spent := p.passBudgetSpentLocked()
	p.mu.Unlock()
	if spent {
		p.passBudgetSpent()
		return fallback
	}
	return awaitStatusProbe(p, startStatusProbe(fn), fallback)
}

// passBudgetLeftLocked reports how much of the pass budget remains and
// whether the budget applies yet: it starts at the first per-call overrun.
// The caller holds p.mu.
func (p *statusProvider) passBudgetLeftLocked() (time.Duration, bool) {
	if statusPassTimeout <= 0 || p.stalledAt.IsZero() {
		return 0, false
	}
	return statusPassTimeout - time.Since(p.stalledAt), true
}

// passBudgetSpentLocked reports whether the pass budget has run out. The
// caller holds p.mu.
func (p *statusProvider) passBudgetSpentLocked() bool {
	left, limited := p.passBudgetLeftLocked()
	return limited && left <= 0
}

// passBudgetSpent marks the pass partial for a probe the spent pass budget
// answered without waiting on the runtime, and warns once that the budget, not
// that probe's own limit, gave up on it.
func (p *statusProvider) passBudgetSpent() {
	p.partial.Store(true)
	p.budgetWarnOnce.Do(statusPassBudgetWarning)
}

// awaitStatusProbe waits for cell's answer up to the per-call limit, cut short
// by whatever remains of the pass budget. A caller whose wait expires gets
// fallback and marks the pass partial; the cell keeps running, so its answer
// still serves the next caller.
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
	left, limited := p.passBudgetLeftLocked()
	p.mu.Unlock()
	if limited && left < wait {
		wait = left
	}
	if wait <= 0 {
		p.passBudgetSpent()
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

// dropSnapshot forgets every probe answer so later probes re-read the runtime.
// Mutating methods call it after the base call, whether the call succeeded or
// not, because a failed mutation may still have changed runtime state. Callers
// already waiting on a dropped probe still get its answer. The pass budget's
// clock is kept: a stall is evidence about the runtime, not the snapshot.
func (p *statusProvider) dropSnapshot() {
	p.mu.Lock()
	p.probes = nil
	p.mu.Unlock()
}

// statusProcessNamesArg encodes a process-name list as a probe-key argument
// without collisions between lists such as ["a","b"] and ["ab"].
func statusProcessNamesArg(processNames []string) string {
	return strconv.Itoa(len(processNames)) + "\x00" + strings.Join(processNames, "\x00")
}

func (p *statusProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	defer p.dropSnapshot()
	return p.base.Start(ctx, name, cfg)
}

func (p *statusProvider) Stop(name string) error {
	defer p.dropSnapshot()
	return p.base.Stop(name)
}

func (p *statusProvider) Interrupt(name string) error {
	defer p.dropSnapshot()
	return p.base.Interrupt(name)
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
	fallbackErr := fmt.Errorf("%w: status attachment probe timed out", runtime.ErrRuntimeUnavailable)
	key := statusProbeKey{method: statusProbeIsAttachedWithError, name: name}
	got := memoStatusCall(p, key, statusResult[bool]{err: fallbackErr}, func() statusResult[bool] {
		attached, err := runtime.IsAttachedWithError(p.base, name)
		return statusResult[bool]{value: attached, err: err}
	})
	return got.value, got.err
}

func (p *statusProvider) Attach(name string) error {
	defer p.dropSnapshot()
	return p.base.Attach(name)
}

func (p *statusProvider) ProcessAlive(name string, processNames []string) bool {
	key := statusProbeKey{method: statusProbeProcessAlive, name: name, arg: statusProcessNamesArg(processNames)}
	return memoStatusCall(p, key, false, func() bool {
		return p.base.ProcessAlive(name, processNames)
	})
}

func (p *statusProvider) ObserveLiveness(name string, processNames []string) runtime.Liveness {
	key := statusProbeKey{method: statusProbeObserveLiveness, name: name, arg: statusProcessNamesArg(processNames)}
	return memoStatusCall(p, key, runtime.Liveness{}, func() runtime.Liveness {
		return runtime.ObserveLiveness(p.base, name, processNames)
	})
}

func (p *statusProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	fallbackErr := fmt.Errorf("%w: status liveness probe timed out", runtime.ErrRuntimeUnavailable)
	key := statusProbeKey{method: statusProbeObserveLivenessWithError, name: name, arg: statusProcessNamesArg(processNames)}
	got := memoStatusCall(p, key, statusResult[runtime.Liveness]{err: fallbackErr}, func() statusResult[runtime.Liveness] {
		observation, err := runtime.ObserveLivenessWithError(p.base, name, processNames)
		return statusResult[runtime.Liveness]{value: observation, err: err}
	})
	return got.value, got.err
}

func (p *statusProvider) Nudge(name string, content []runtime.ContentBlock) error {
	defer p.dropSnapshot()
	return p.base.Nudge(name, content)
}

func (p *statusProvider) SetMeta(name, key, value string) error {
	defer p.dropSnapshot()
	return p.base.SetMeta(name, key, value)
}

func (p *statusProvider) GetMeta(name, key string) (string, error) {
	probeKey := statusProbeKey{method: statusProbeGetMeta, name: name, arg: key}
	result := memoStatusCall(p, probeKey, statusResult[string]{}, func() statusResult[string] {
		value, err := p.base.GetMeta(name, key)
		return statusResult[string]{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) RemoveMeta(name, key string) error {
	defer p.dropSnapshot()
	return p.base.RemoveMeta(name, key)
}

func (p *statusProvider) Peek(name string, lines int) (string, error) {
	result := boundedStatusCall(p, statusResult[string]{}, func() statusResult[string] {
		value, err := p.base.Peek(name, lines)
		return statusResult[string]{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) ListRunning(prefix string) ([]string, error) {
	key := statusProbeKey{method: statusProbeListRunning, arg: prefix}
	result := memoStatusCall(p, key, statusResult[[]string]{}, func() statusResult[[]string] {
		value, err := p.base.ListRunning(prefix)
		return statusResult[[]string]{value: value, err: err}
	})
	return slices.Clone(result.value), result.err
}

func (p *statusProvider) RouteACP(name string) {
	defer p.dropSnapshot()
	if router, ok := p.base.(interface{ RouteACP(string) }); ok {
		router.RouteACP(name)
	}
}

func (p *statusProvider) GetLastActivity(name string) (time.Time, error) {
	key := statusProbeKey{method: statusProbeGetLastActivity, name: name}
	result := memoStatusCall(p, key, statusResult[time.Time]{}, func() statusResult[time.Time] {
		value, err := p.base.GetLastActivity(name)
		return statusResult[time.Time]{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) ClearScrollback(name string) error {
	defer p.dropSnapshot()
	return p.base.ClearScrollback(name)
}

func (p *statusProvider) CopyTo(name, src, relDst string) error {
	defer p.dropSnapshot()
	return p.base.CopyTo(name, src, relDst)
}

func (p *statusProvider) SendKeys(name string, keys ...string) error {
	defer p.dropSnapshot()
	return p.base.SendKeys(name, keys...)
}

func (p *statusProvider) RunLive(name string, cfg runtime.Config) error {
	defer p.dropSnapshot()
	return p.base.RunLive(name, cfg)
}

// Relaunch forwards a warm-box agent relaunch to the wrapped provider when it
// supports one, so the reconciler's RelaunchProvider type-assert is not masked
// by the status wrapper. Not bounded — it is a mutation, not a status probe.
func (p *statusProvider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	defer p.dropSnapshot()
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
	result := boundedStatusCall(p, statusResult[*runtime.PendingInteraction]{}, func() statusResult[*runtime.PendingInteraction] {
		value, err := ip.Pending(name)
		return statusResult[*runtime.PendingInteraction]{value: value, err: err}
	})
	return result.value, result.err
}

func (p *statusProvider) Respond(name string, response runtime.InteractionResponse) error {
	defer p.dropSnapshot()
	ip, ok := p.base.(runtime.InteractionProvider)
	if !ok {
		return runtime.ErrInteractionUnsupported
	}
	return ip.Respond(name, response)
}
