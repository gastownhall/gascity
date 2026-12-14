package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// Suspension is quiescence. A suspended rig, and every scope of a suspended
// city, gets no bd call from the controller: any bd read restarts a bd-owned
// proxied scope's proxy and Dolt child, so a periodic read would keep a
// suspended scope warm for good. Once the scope's sessions have drained, the
// controller stops its pair with the same lifecycle "stop" op (`bd dolt
// stop`) gc stop runs last; resuming lets the next read restart it.
//
// For a suspended rig the skips live where each periodic reader picks its
// stores (rig caches, demand, order tracking, completions, convergence, the
// maintenance orders, the convoy check, and by-id store resolution, whose
// uniqueness probe serves autoclose, execution-fact emission and the convoy
// commands). For a suspended city with no running
// session the tick stops before its first phase, the order lane and the
// completions sweep stand down, and every cache pauses its reconcile
// (controllerState.beadsQuiescent).

// suspendedScopeRetirements remembers which suspended scopes' pairs this
// controller already stopped and whether it reported a restart. An episode is named
// by the suspension state's write time: any suspend or resume starts a new one,
// even one no tick observed in between, and the next tick stops every
// still-suspended scope again (`bd dolt stop` on a stopped scope exits 0). It
// is in-memory only: a restarted controller stops a still-suspended scope
// again, which is equally harmless.
type suspendedScopeRetirements struct {
	mu       sync.Mutex
	retired  map[string]time.Time
	reported map[string]time.Time
}

func (r *suspendedScopeRetirements) done(root string, epoch time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.retired[normalizePathForCompare(root)]
	return ok && at.Equal(epoch)
}

func (r *suspendedScopeRetirements) mark(root string, epoch time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.retired == nil {
		r.retired = map[string]time.Time{}
	}
	r.retired[normalizePathForCompare(root)] = epoch
}

func (r *suspendedScopeRetirements) firstRestart(root string, epoch time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := normalizePathForCompare(root)
	if stopped, ok := r.retired[key]; !ok || !stopped.Equal(epoch) {
		return false
	}
	if reported, ok := r.reported[key]; ok && reported.Equal(epoch) {
		return false
	}
	if r.reported == nil {
		r.reported = make(map[string]time.Time)
	}
	r.reported[key] = epoch
	return true
}

// forgetResumed drops every scope that is no longer suspended.
func (r *suspendedScopeRetirements) forgetResumed(suspended beadsScopeSuspension) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for root := range r.retired {
		if !suspended.Suspended(root) {
			delete(r.retired, root)
			delete(r.reported, root)
		}
	}
}

// setBeadsQuiescent records whether the city is quiescent, for the tick and
// for every cache the controller state owns.
func (cr *CityRuntime) setBeadsQuiescent(quiescent bool) {
	cr.beadsQuiescent.Store(quiescent)
	cr.cs.setBeadsQuiescent(quiescent)
}

// enterBeadsQuiescenceIfDue decides, at the top of a tick, whether the city is
// quiescent: suspended, with no session running in its runtime provider. A
// quiescent city stops every suspended scope's pair it has not stopped yet and
// reports true, and the tick then runs no phase at all. The decision reads the
// suspension state file and the runtime provider's session list, never a bead
// store; a rig the boot census skipped as suspended and that has since resumed
// is censused in the background (censusResumedRigs).
func (cr *CityRuntime) enterBeadsQuiescenceIfDue(ctx context.Context) bool {
	suspended := suspendedBeadsScopes(cr.cityPath, cr.cfg)
	cr.retiredScopes.forgetResumed(suspended)
	cr.repairResumedScopes(suspended)
	suspendedRigs := buildEffectiveSuspendedRigNames(cr.cfg, loadSuspensionStateBestEffort(cr.cityPath))
	cr.cs.setSuspendedRigs(suspendedRigs)
	cr.censusResumedRigs(ctx, suspended.City(), suspendedRigs)
	quiescent := false
	if suspended.City() {
		running, err := cr.sp.ListRunning("")
		quiescent = err == nil && len(running) == 0
	}
	cr.setBeadsQuiescent(quiescent)
	if !quiescent {
		return false
	}
	// Store work dispatched before the city went quiescent (an autoclose run
	// for a drained session's wisp, a cache reconcile past its gate, the bead
	// event watcher's backlog) may still be reading, and so may a
	// session start or stop the tick handed to its own goroutine; work
	// dispatched from now on defers itself. The pairs go once none has been
	// in flight for a whole tick, so no straggler read or write restarts them.
	cr.retireSuspendedScopes(ctx, suspended, func(string) bool { return !cr.offTickStoreWorkInFlight() })
	return true
}

// offTickStoreWorkInFlight reports whether the controller has store work running
// outside its tick: dispatched store work (autoclose runs, completion facts), a
// cache's background read (reconcile, prime), the bead event watcher still
// applying events the log holds, or an async session start or drain-ack stop.
// Those last two hold a runtime lease
// from dispatch until they return, and a drain-ack stop confirms its runtime
// dead, which empties the provider's session list, before its lease release
// writes the session store; so a city can read quiescent while either still has
// a write to make.
func (cr *CityRuntime) offTickStoreWorkInFlight() bool {
	return cr.cs.storeWorkInFlight() || cr.cs.beadEventsPending() || cr.asyncStarts.busy() || cr.asyncStops.busy()
}

// resumeRepairBlockedFlags and resumeRepairCandidates are the resume path's
// calls into gc start's one-shot is_blocked repair, seams so tests can pin
// which scopes it is made for.
var (
	resumeRepairBlockedFlags = runBlockedRepairForScopes
	resumeRepairCandidates   = blockedRepairScopes
)

// repairResumedScopes runs gc start's one-shot is_blocked repair
// (beads_blocked_repair.go) for every scope that was suspended on the previous
// tick and no longer is. gc start skipped those scopes to leave them cold; the
// repair is marker-gated, so a scope it already covered costs one probe. It
// runs at the top of the tick, before any phase starts the resumed scope's
// agents.
func (cr *CityRuntime) repairResumedScopes(suspended beadsScopeSuspension) {
	prev := cr.lastSuspension
	cr.lastSuspension = &suspended
	if prev == nil || cr.cfg == nil || gcDoltSkip() {
		return
	}
	var resumed []blockedRepairScope
	for _, scope := range resumeRepairCandidates(cr.cityPath, cr.cfg) {
		if prev.Suspended(scope.root) && !suspended.Suspended(scope.root) {
			resumed = append(resumed, scope)
		}
	}
	if len(resumed) > 0 {
		resumeRepairBlockedFlags(cr.cityPath, cr.cfg, resumed, cr.stderr, "gc resume")
	}
}

// tickRetireSuspendedRigScopes stops the pair of each suspended rig whose
// sessions have drained. It runs after the session reconcile, which is what
// stops a suspended rig's sessions. The city scope is left to
// enterBeadsQuiescenceIfDue: it is retired only once nothing runs at all.
// It checks session drain only: off-tick store work (offTickStoreWorkInFlight)
// is not consulted for a rig suspended on its own, so a late read that restarts
// the rig's pair is undone by convergence on a later tick.
func (cr *CityRuntime) tickRetireSuspendedRigScopes(p *tickPass) bool {
	suspended := suspendedBeadsScopes(cr.cityPath, cr.cfg)
	cr.retiredScopes.forgetResumed(suspended)
	if !suspended.anyRig() {
		return false
	}
	running, err := cr.sp.ListRunning("")
	if err != nil {
		return false
	}
	runningNames := make(map[string]bool, len(running))
	for _, name := range running {
		runningNames[name] = true
	}
	open := p.sessionBeads.OpenInfos()
	drained := func(scopeRoot string) bool {
		for _, info := range open {
			if runningNames[info.SessionName] && sessionInScope(cr.cityPath, cr.cfg, info, scopeRoot) {
				return false
			}
		}
		return true
	}
	cr.retireSuspendedScopes(p.ctx, suspended.withoutCity(), drained)
	return false
}

// suspendedScopePair reports whether scopeRoot is a bd-owned proxied scope
// and, if so, whether its proxy is running right now. It reads the proxy record
// and the process table; nothing is dialed. A variable so tests can model a
// running or stopped pair.
var suspendedScopePair = func(scopeRoot string) (proxied, live bool) {
	if !doctor.ProxiedStoreScope(scopeRoot) {
		return false, false
	}
	return true, !doctor.ProxiedStoreNotRunning(scopeRoot)
}

// stopSuspendedScopeStore runs the lifecycle "stop" op (`bd dolt stop`) for a
// suspended scope's store once stillSuspended, checked while the city's
// lifecycle slot is held, returns nil. A variable so tests can observe what
// overlaps it.
var stopSuspendedScopeStore = func(ctx context.Context, cityPath, scopeRoot string, stillSuspended func() error) error {
	return runProviderOwnedScopeLifecycleOpGuarded(ctx, cityPath, scopeRoot, "stop", stillSuspended)
}

// retireSuspendedScopes stops the bd-owned pair of every suspended scope whose
// sessions have been drained for a whole tick, so the drain's own bead
// bookkeeping is done before the pair goes away.
//
// It converges on live state rather than remembering what it did: a proxied
// scope's pair is stopped whenever it is found running, so a late touch that
// restarted it (a straggler write, an event-driven order) is undone on the
// next tick instead of leaking a never-idle pair for good. A scope that is not
// proxied has no proxy to observe and is stopped once per suspension episode.
// A scope that is not provider-owned has no bd-owned pair. A rig that shares
// the city's proxy root is left alone unless the city is suspended too:
// stopping it would stop the pair serving the city and every other rig.
func (cr *CityRuntime) retireSuspendedScopes(ctx context.Context, suspended beadsScopeSuspension, drained func(scopeRoot string) bool) {
	for _, root := range cr.beadsScopeRoots() {
		key := normalizePathForCompare(root)
		if !suspended.Suspended(root) {
			delete(cr.drainedLastTick, key)
			continue
		}
		drainedNow := drained(root)
		settled := drainedNow && cr.drainedLastTick[key]
		if cr.drainedLastTick == nil {
			cr.drainedLastTick = map[string]bool{}
		}
		cr.drainedLastTick[key] = drainedNow
		if !settled {
			continue
		}
		owned, err := scopeProviderOwned(cr.cityPath, root)
		if err != nil {
			fmt.Fprintf(cr.stderr, "suspended scope %s: %v\n", root, err) //nolint:errcheck // best-effort stderr
			continue
		}
		if !owned {
			continue
		}
		if !samePath(root, cr.cityPath) && !suspended.City() && proxyendpoint.SharesCityRoot(cr.cityPath, root) {
			continue
		}
		proxied, live := suspendedScopePair(root)
		switch {
		case proxied && !live:
			continue
		case !proxied && cr.retiredScopes.done(root, suspended.epoch):
			continue
		}
		cr.stopStillSuspendedScope(ctx, root, suspended.City(), proxied)
	}
}

// errScopeNotSuspended is what stopStillSuspendedScope's re-check returns for
// a scope a resume has reached: the stop is skipped, not failed.
var errScopeNotSuspended = errors.New("scope is no longer suspended")

// stopStillSuspendedScope stops root's store if root is still suspended. The
// tick read the suspension state before it checked drain and liveness, and a
// resume may have landed since — followed at once by a read that started the
// pair this tick then found live (ga-vnycm2.14). So once the stop holds the
// city's lifecycle slot, it takes the suspension fence, re-reads the state,
// and stops only a scope that is still suspended, holding the fence until the
// stop is done: a resume written meanwhile, by the API or by the CLI writing
// the state file, waits for the stop itself rather than handing its caller a
// pair that is being torn down, and never for the stop's wait for the slot.
// A stop that fails before the re-read is not recorded, so the next settled
// tick tries again. city says whether the caller retires the city's scopes
// (enterBeadsQuiescenceIfDue) or only rigs suspended in their own right
// (tickRetireSuspendedRigScopes).
func (cr *CityRuntime) stopStillSuspendedScope(ctx context.Context, root string, city, proxied bool) {
	release := func() {}
	// A closure, so it releases the fence the re-check takes; deferred, so a
	// panic in the stop, which safeTick recovers, releases it too.
	defer func() { release() }()
	checked := false
	var epoch time.Time
	err := stopSuspendedScopeStore(ctx, cr.cityPath, root, func() error {
		fenced, now, err := cr.fenceStillSuspended(root, city)
		if err != nil {
			return err
		}
		release, checked, epoch = fenced, true, now.epoch
		if proxied && cr.retiredScopes.firstRestart(root, epoch) {
			fmt.Fprintf(cr.stderr, "a read restarted the bd proxy for suspended scope %s, stopping it again\n", root) //nolint:errcheck // best-effort stderr
		}
		return nil
	})
	switch {
	case errors.Is(err, errScopeNotSuspended):
		return
	case !checked:
		fmt.Fprintf(cr.stderr, "suspended scope %s: %v; not stopping its bd proxy\n", root, err) //nolint:errcheck // best-effort stderr
		return
	case err != nil:
		fmt.Fprintf(cr.stderr, "suspended scope %s: stopping its bd proxy: %v\n", root, err) //nolint:errcheck // best-effort stderr
		if proxied {
			return // a failed stop does not prove a later restart
		}
	}
	cr.retiredScopes.mark(root, epoch)
}

// fenceStillSuspended takes the suspension fence and re-reads the state. When
// root is still suspended, and stopping it would not stop the pair a resumed
// city shares, it returns the fence's release and the fresh suspension.
// Otherwise, a panic included, it releases the fence, and it returns
// errScopeNotSuspended or the error that kept it from knowing.
func (cr *CityRuntime) fenceStillSuspended(root string, city bool) (func(), beadsScopeSuspension, error) {
	release, err := suspensionstate.Fence(cr.cityPath)
	if err != nil {
		return nil, beadsScopeSuspension{}, err
	}
	kept := false
	defer func() {
		if !kept {
			release()
		}
	}()
	st, err := loadSuspensionState(fsys.OSFS{}, cr.cityPath)
	if err != nil {
		return nil, beadsScopeSuspension{}, fmt.Errorf("re-reading suspension state: %w", err)
	}
	now := suspendedBeadsScopesWithState(cr.cityPath, cr.cfg, st)
	if !city {
		now = now.withoutCity()
	}
	if !now.Suspended(root) || (!samePath(root, cr.cityPath) && !now.City() && proxyendpoint.SharesCityRoot(cr.cityPath, root)) {
		return nil, now, errScopeNotSuspended
	}
	kept = true
	return release, now, nil
}

// beadsScopeRoots lists the city root and every configured rig root.
func (cr *CityRuntime) beadsScopeRoots() []string {
	roots := []string{cr.cityPath}
	if cr.cfg == nil {
		return roots
	}
	for _, rig := range cr.cfg.Rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		path := rig.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(cr.cityPath, path)
		}
		roots = append(roots, path)
	}
	return roots
}

// sessionInScope reports whether a session belongs to the rig at scopeRoot:
// its agent is configured in that rig, or it works under the rig's directory.
func sessionInScope(cityPath string, cfg *config.City, info sessionpkg.Info, scopeRoot string) bool {
	if cfg != nil {
		for i := range cfg.Agents {
			agent := &cfg.Agents[i]
			if agent.QualifiedName() != info.Template {
				continue
			}
			if rigName := configuredRigName(cityPath, agent, cfg.Rigs); rigName != "" {
				root := rigRootForName(rigName, cfg.Rigs)
				if !filepath.IsAbs(root) {
					root = filepath.Join(cityPath, root)
				}
				if samePath(root, scopeRoot) {
					return true
				}
			}
			break
		}
	}
	if info.WorkDir == "" {
		return false
	}
	rel, err := filepath.Rel(normalizePathForCompare(scopeRoot), normalizePathForCompare(info.WorkDir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// withoutSuspendedRigs is stores without the suspended rigs, for periodic
// readers that must leave a suspended rig's store untouched.
//
// residency:allow — filters the caller's own rig map by suspension, as
// servingRigStores does; it consults no binding, namespace or leg order.
func withoutSuspendedRigs(cityPath string, cfg *config.City, stores map[string]beads.Store) map[string]beads.Store {
	suspended := buildEffectiveSuspendedRigNames(cfg, loadSuspensionStateBestEffort(cityPath))
	if len(suspended) == 0 {
		return stores
	}
	kept := make(map[string]beads.Store, len(stores))
	for name, store := range stores {
		if !suspended[name] {
			kept[name] = store
		}
	}
	return kept
}

// retireSuspendedScopesWithoutController stops a just-suspended scope's
// bd-owned proxy and Dolt when no controller is running for the city. With a
// controller running, the controller does it once the scope's sessions have
// drained (tickRetireSuspendedRigScopes, enterBeadsQuiescenceIfDue); without
// one nothing runs in the city, so there is nothing to wait for. city stops
// every provider-owned scope of the city, as gc stop's last step does;
// otherwise each of roots is stopped, except a rig that shares the city's
// proxy root, whose pair also serves the city. Unlike the controller's stop
// (stopStillSuspendedScope), it neither takes the suspension fence nor
// re-reads the state, so a resume that lands before the stop can still lose
// its pair; ga-qxvv6s tracks giving it the same fence and re-check.
func retireSuspendedScopesWithoutController(cityPath string, roots []string, city bool, stderr io.Writer) {
	if controllerAlive(cityPath) != 0 {
		return
	}
	if city {
		if err := runProviderOwnedScopesLifecycleOp(cityPath, "stop"); err != nil {
			fmt.Fprintf(stderr, "stopping the suspended city's bd proxies: %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return
	}
	for _, root := range roots {
		owned, err := scopeProviderOwned(cityPath, root)
		if err != nil {
			fmt.Fprintf(stderr, "suspended scope %s: %v\n", root, err) //nolint:errcheck // best-effort stderr
			continue
		}
		if !owned || proxyendpoint.SharesCityRoot(cityPath, root) {
			continue
		}
		if err := runProviderOwnedScopeLifecycleOpContext(context.Background(), cityPath, root, "stop"); err != nil {
			fmt.Fprintf(stderr, "stopping the suspended rig's bd proxy: %v\n", err) //nolint:errcheck // best-effort stderr
		}
	}
}
