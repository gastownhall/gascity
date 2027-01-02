package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/spf13/cobra"
)

func newStopCmd(stdout, stderr io.Writer) *cobra.Command {
	var wallClockTimeout time.Duration
	var force bool
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "stop [path|name]",
		Short: "Stop all agent sessions in the city",
		Long: `Stop all agent sessions in the city with graceful shutdown.

Sends interrupt signals to running agents, waits for the configured
shutdown timeout, then force-kills any remaining sessions. Also stops
the Dolt server and cleans up orphan sessions. If a controller is
running, delegates shutdown to it.

If the city is registered with the machine-wide supervisor, stop also
unregisters it (equivalent to a following "gc unregister") — the city
will not be found by name or auto-started again until it is re-registered
with "gc register". Use "gc unregister" directly to remove a registration
without stopping sessions.

gc stop reports "City stopped." only when it could confirm that every
session stopped. If it could not list the runtime's sessions completely,
or could not check whether a session is still running, it names what it
could not verify, still stops every session it did see, and exits
non-zero; a supervisor registration is restored. When a controller
handled the stop, or gc stop itself stopped a registered city that no
controller served, gc stop lists the runtime afterwards: a session still
running, or a runtime that does not answer the listing in time (a wedged
server), is reported the same way. Resolve the reported error and run gc
stop again.

Use --timeout=DURATION to cap the wall-clock time gc stop will spend
before giving up; the default budgets configured session interrupt and
stop waves, the configured shutdown grace wait, and a second orphan
cleanup pass. If the cap fires while gc stop is itself stopping a
registered city that no controller served, the city is left unregistered
rather than restored, so the supervisor does not relaunch it under that
stop, and gc stop prints the command that finishes the stop: it names
the city by its path, since its name no longer resolves. Use --force to
skip the interrupt grace period and go straight to kill.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeCityNames,
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdStopJSON(args, stdout, stderr, wallClockTimeout, force, jsonOut) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&wallClockTimeout, "timeout", 0, "wall-clock cap for the stop sequence (0 = derive from city config)")
	cmd.Flags().BoolVar(&force, "force", false, "skip the interrupt grace period and force-kill all sessions immediately")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL summary")
	return cmd
}

var sessionProviderForStopCity = newSessionProviderForCity

// cmdStop stops the city by terminating all configured agent sessions.
// If a path is given, operates there; otherwise uses cwd.
//
// wallClockTimeout caps how long cmdStop will wait for the shutdown
// sequence; if 0, a default derived from cfg.Daemon.ShutdownTimeoutDuration
// is used. force=true skips the interrupt grace period (gracefulStopAll
// runs with timeout=0, going straight to kill).
func cmdStop(args []string, stdout, stderr io.Writer, wallClockTimeout time.Duration, force bool) int {
	return cmdStopJSON(args, stdout, stderr, wallClockTimeout, force, false)
}

type stopCommandOutcome struct {
	code         int
	cityPath     string
	unregistered bool
}

// loadedCityStopFlow is a stop of a city whose config loaded. extendCap grows
// the default wall-clock cap (nil when the cap is the operator's --timeout).
type loadedCityStopFlow func(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer, extendCap func(time.Duration)) int

func cmdStopJSON(args []string, stdout, stderr io.Writer, wallClockTimeout time.Duration, force bool, jsonOut bool) int {
	var outcome stopCommandOutcome
	if wallClockTimeout > 0 {
		unregisterTx := newSupervisorUnregisterTransaction()
		outcome = runStopWithWallClockCap(wallClockTimeout, stderr, unregisterTx, func() stopCommandOutcome {
			return cmdStopJSONSequence(args, stdout, stderr, force, jsonOut, true, unregisterTx)
		})
	} else {
		// The uncapped path holds the same pending-unregister transaction as
		// the capped one: a stop that fails after removing the registration —
		// a managed provider that refuses to shut down, an invalid config the
		// body cannot recover — must hand the entry back rather than leave a
		// live city unregistered. The one exception is a default cap that
		// fired while gc stop's own stop of the city still runs: the rollback
		// then leaves the city unregistered (beginOwnStop), so the supervisor
		// does not relaunch it under that stop. This mirrors the capped arm's
		// accept/rollback exactly; the deferred success message is part of the
		// same contract.
		unregisterTx := newSupervisorUnregisterTransaction()
		outcome = cmdStopJSONSequence(args, stdout, stderr, force, jsonOut, false, unregisterTx)
		if outcome.code == 0 {
			unregisterTx.commit()
		} else {
			writeSupervisorUnregisterRollback(stderr, "gc stop", "stop failed after unregistering city", unregisterTx.rollback())
		}
	}
	if outcome.code != 0 {
		return outcome.code
	}
	if jsonOut {
		return writeCityStopSuccess(stdout, stderr, outcome.cityPath, force, outcome.unregistered)
	}
	fmt.Fprintln(stdout, "City stopped.") //nolint:errcheck // best-effort stdout
	return 0
}

func cmdStopJSONSequence(args []string, stdout, stderr io.Writer, force bool, jsonOut bool, wallClockCapApplied bool, unregisterTx *supervisorUnregisterTransaction) stopCommandOutcome {
	cityPath, err := resolveStopCityPath(args)
	if err != nil {
		fmt.Fprintf(stderr, "gc stop: %v\n", err) //nolint:errcheck // best-effort stderr
		return stopCommandOutcome{code: 1}
	}
	// A worker site's controller is the remote one: stopping here would tear
	// down sessions and the bead store behind it.
	if err := refuseControllerOnWorkerSite(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc stop: %v\n", err) //nolint:errcheck // best-effort stderr
		return stopCommandOutcome{code: 1, cityPath: cityPath}
	}

	stopStdout := stdout
	if jsonOut {
		stopStdout = io.Discard
	}

	unregisteredFromSupervisor := false
	runLoadedCityStop := func(cfg *config.City, flow loadedCityStopFlow) stopCommandOutcome {
		stopLoadedCity := func(extendCap func(time.Duration)) stopCommandOutcome {
			return stopCommandOutcome{
				code:         flow(cityPath, cfg, force, stopStdout, stderr, extendCap),
				cityPath:     cityPath,
				unregistered: unregisteredFromSupervisor,
			}
		}
		if wallClockCapApplied {
			// The operator's --timeout is the cap; the stop does not grow it.
			return stopLoadedCity(nil)
		}
		return runStopWithExtendableWallClockCap(defaultStopWallClockTimeout(cfg), stderr, nil, stopLoadedCity)
	}
	served := registeredCityControllerServing(cityPath)
	handled, code, ownership := unregisterCityFromSupervisorForStop(cityPath, stopStdout, stderr, "gc stop", force, unregisterTx)
	// The supervisor stopped the controller, or none served the city; hold
	// its lock until the bead store below is retired. It is released when
	// this returns, before the caller commits or rolls back the unregister,
	// so a restored registration never finds the lock still held by this
	// stop. gc stop's own stop of a city none served takes the lock over
	// instead (stopUnservedRegisteredCity), and ownership is nil from there.
	defer func() { releaseControllerLock(ownership) }()
	if handled {
		if code != 0 {
			return stopCommandOutcome{code: code, cityPath: cityPath}
		}
		unregisteredFromSupervisor = true
		// Retained ownership proves the supervisor path ran; re-probing the
		// supervisor could fall through to the standalone stop while this
		// process still holds the lock that path waits on.
		if ownership != nil || supervisorAliveHook() != 0 {
			cfg, cfgErr := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
			switch {
			case cfgErr != nil:
				// No config to confirm the stop against; the stop warns of it
				// below.
			case served:
				if !confirmControllerStopForStop(cfg, cityPath, stderr) {
					return stopCommandOutcome{code: 1, cityPath: cityPath}
				}
			case ownership == nil:
				// No controller served the city, and the unregister claimed no
				// controller lock: the supervisor missed its probe and answered
				// only the one above, so a controller start may be in flight.
				// gc stop then stops none of the city's sessions; it only
				// confirms the stop, so a session still running fails it and
				// restores the registration, and a rerun stops the city under
				// the lock.
				if !confirmSessionsStoppedForStop(cfg, cityPath, "after gc stop unregistered the city", "no controller served the city, and gc stop did not stop them without its controller lock; run gc stop again", stderr) {
					return stopCommandOutcome{code: 1, cityPath: cityPath}
				}
			case !cityRuntimeEmptyForStop(cfg, cityPath):
				// No controller served the city (a failed stop just restored
				// its registration, or the supervisor is backing off a start),
				// so the unregister stopped none of its sessions, and the
				// runtime does not prove that none is running: stop them here,
				// as the standalone stop does, and confirm none survived, under
				// the controller lock the unregister claimed once the
				// supervisor dropped the city, so the city cannot be relaunched
				// underneath.
				lock := ownership
				ownership = nil
				return stopUnservedRegisteredCity(cityPath, cfg, lock, unregisterTx, runLoadedCityStop)
			}
			// Under the lock the unregister claimed, a city no controller
			// served gets here only when its runtime lists nothing running,
			// and no controller can start a session under that lock: it needs
			// no stop of gc stop's own, which reads the session store, so a
			// store that cannot list the city's sessions (often what keeps the
			// supervisor from starting it) does not fail its stop.
			if !stopCityManagedBeadsProviderAfterSuccessfulStop(cityPath, stderr) {
				return stopCommandOutcome{code: 1, cityPath: cityPath}
			}
			warnInvalidConfigAfterSuccessfulStop(cityPath, stderr)
			return stopCommandOutcome{cityPath: cityPath, unregistered: unregisteredFromSupervisor}
		}
	}

	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		if handled, code := stopManagedRuntimeWithoutConfig(cityPath, err, stopStdout, stderr, force); handled {
			return stopCommandOutcome{code: code, cityPath: cityPath, unregistered: unregisteredFromSupervisor}
		}
		fmt.Fprintf(stderr, "gc stop: %v\n", err) //nolint:errcheck // best-effort stderr
		return stopCommandOutcome{code: 1, cityPath: cityPath}
	}

	// A registered city (its supervisor is down here) fails its stop on a bead
	// store that will not stop, as on the supervisor paths above, so its
	// registration is restored rather than the store left running unmanaged.
	// An unregistered city's stop only warns.
	return runLoadedCityStop(cfg, func(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer, extendCap func(time.Duration)) int {
		return cmdStopBodyWithoutSuccessExtendingCap(cityPath, cfg, force, stdout, stderr, extendCap, unregisteredFromSupervisor)
	})
}

// stopUnservedRegisteredCity runs, through run, gc stop's own stop of a
// registered city no controller served (stopAndConfirmUnservedRegisteredCity)
// under the controller lock the unregister claimed. The stop takes the lock
// over: it releases it when it ends, not when a wall-clock cap stops waiting
// for it, so a fired cap cannot let a relaunched controller come up under it.
// It also holds the pending unregister for as long (beginOwnStop): a rollback
// meanwhile leaves the city unregistered rather than hand it back to a
// supervisor that would relaunch it underneath. When a cap already handed the
// city back before the stop began, the stop does not run.
func stopUnservedRegisteredCity(cityPath string, cfg *config.City, lock *os.File, unregisterTx *supervisorUnregisterTransaction, run func(*config.City, loadedCityStopFlow) stopCommandOutcome) stopCommandOutcome {
	if !unregisterTx.beginOwnStop() {
		releaseControllerLock(lock)
		return stopCommandOutcome{code: 1, cityPath: cityPath}
	}
	return run(cfg, func(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer, extendCap func(time.Duration)) int {
		// The lock goes before the hold, so a rollback the hold no longer
		// turns away never finds the lock still held by this stop.
		defer func() {
			releaseControllerLock(lock)
			unregisterTx.endOwnStop()
		}()
		return stopAndConfirmUnservedRegisteredCity(cityPath, cfg, force, stdout, stderr, extendCap)
	})
}

// stopAndConfirmUnservedRegisteredCity is gc stop's own stop of a registered
// city no controller served: stopCityWithoutControllerForStop, failing on a
// bead store that will not stop, then a confirmation against the runtime that
// no session outlived it, as after a controller stopped. The stop's results
// alone do not show that: its session and orphan passes report a stop that
// fails without failing the stop, and do not notice one that returns with its
// session still running, and the runtime server's teardown is optional and
// only warns. A survivor fails the stop, so the registration is restored and
// the supervisor gets the city back with its session. Like the stop's other
// unconfirmed outcomes (an incomplete listing, a recorded session it could not
// observe), a survivor does not keep the bead store from being retired: the
// confirmation follows the retirement, and the supervisor's relaunch of the
// city starts the store again. The confirmation lists through the stop probe's
// provider, so it does not restart a retired proxied store. The caller holds
// the controller lock and the pending unregister until this returns. The
// default wall-clock cap is sized for the stop alone, so it first grows by the
// confirmation's bound: a cap firing during the confirmation would leave the
// city unregistered instead (extendCap is nil under the operator's --timeout,
// which stands).
func stopAndConfirmUnservedRegisteredCity(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer, extendCap func(time.Duration)) int {
	if code := stopCityWithoutControllerForStop(cityPath, cfg, force, stdout, stderr, extendCap, true); code != 0 {
		return code
	}
	if extendCap != nil {
		extendCap(stopVerifyListTimeout + stopVerifyPollInterval)
	}
	if !confirmSessionsStoppedForStop(cfg, cityPath, "after gc stop tried to stop the city's sessions", stopSurvivorRemedy, stderr) {
		return 1
	}
	return 0
}

// releaseControllerLock releases the controller lock a stop holds (nil when
// it holds none).
func releaseControllerLock(lock *os.File) {
	if lock != nil {
		lock.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
	}
}

func runStopWithWallClockCap(wallClockCap time.Duration, stderr io.Writer, unregisterTx *supervisorUnregisterTransaction, stop func() stopCommandOutcome) stopCommandOutcome {
	return runStopWithExtendableWallClockCap(wallClockCap, stderr, unregisterTx, func(func(time.Duration)) stopCommandOutcome { return stop() })
}

// runStopWithExtendableWallClockCap is runStopWithWallClockCap whose stop body
// may grow the cap once it learns of work the cap was not sized for (the
// default cap counts the configured targets only; see
// stopCapExtensionForRecorded). An extension that arrives after the cap fired
// changes nothing: the stop has already timed out.
func runStopWithExtendableWallClockCap(wallClockCap time.Duration, stderr io.Writer, unregisterTx *supervisorUnregisterTransaction, stop func(extendCap func(time.Duration)) stopCommandOutcome) stopCommandOutcome {
	var capMu sync.Mutex
	deadline := time.Now().Add(wallClockCap)
	timer := time.NewTimer(wallClockCap)
	defer timer.Stop()
	extendCap := func(d time.Duration) {
		if d <= 0 {
			return
		}
		capMu.Lock()
		defer capMu.Unlock()
		wallClockCap += d
		deadline = deadline.Add(d)
		timer.Reset(time.Until(deadline))
	}
	doneCh := make(chan stopCommandOutcome, 1)
	bodyDone := make(chan struct{})
	go func() {
		defer close(bodyDone)
		doneCh <- stop(extendCap)
	}()
	if h := stopBodyLifecycleHook; h != nil {
		h(bodyDone)
	}

	select {
	case out := <-doneCh:
		if unregisterTx != nil {
			if out.code == 0 {
				unregisterTx.commit()
			} else {
				writeSupervisorUnregisterRollback(stderr, "gc stop", "stop failed after unregistering city", unregisterTx.rollback())
			}
		}
		return out
	case <-timer.C:
		var rollback supervisorUnregisterRollback
		if unregisterTx != nil {
			rollback = unregisterTx.rollback()
		}
		capMu.Lock()
		firedCap := wallClockCap
		capMu.Unlock()
		fmt.Fprintf(stderr, "gc stop: timed out after %s; some sessions may not have stopped — retry with --force if stop is wedged, or raise --timeout for large stop sets\n", firedCap) //nolint:errcheck // best-effort stderr
		writeSupervisorUnregisterRollback(stderr, "gc stop", "wall-clock timeout", rollback)
		return stopCommandOutcome{code: 1}
	}
}

// stopBodyLifecycleHook receives the bounded stop worker's done channel.
// Tests with providers or supervisor waits that block past the wall-clock
// cap register this hook so they can wait for the worker to finish,
// preventing the leaked goroutine from racing on package-level stop hooks
// against a later test.
var stopBodyLifecycleHook func(<-chan struct{})

func writeCityStopSuccess(stdout, stderr io.Writer, cityPath string, force, unregistered bool) int {
	return writeLifecycleActionJSONOrExit(stdout, stderr, "gc stop", lifecycleActionJSON{
		Command:      "stop",
		Action:       "stop",
		Message:      "City stopped.",
		CityPath:     cityPath,
		Force:        lifecycleBoolPtr(force),
		Unregistered: lifecycleBoolPtr(unregistered),
	})
}

func resolveStopCityPath(args []string) (string, error) {
	if len(args) == 0 {
		return resolveCommandCity(nil)
	}
	// A name-shaped positional may be a registered city name or a local rig
	// directory; route it through the shared name resolver so a slashless rig
	// dir still resolves to its owning city without reopening the bare-name
	// walk-up footgun. Path-shaped args keep the exact stop path resolver.
	if classifyCityRef(args[0]) == cityRefName {
		ctx, err := resolveCityNameContext(args[0], func(name string) (resolvedContext, error) {
			cp, perr := stopCityPathFromArg(name)
			return resolvedContext{CityPath: cp}, perr
		})
		if err != nil {
			return "", err
		}
		return ctx.CityPath, nil
	}
	return stopCityPathFromArg(args[0])
}

// stopCityPathFromArg resolves a path-shaped stop argument (or a local city) to
// a city path, trying an exact city path, then a rig path, then an upward city
// walk — the original path-only behavior, now invoked as resolveCityRef's path
// resolver.
func stopCityPathFromArg(ref string) (string, error) {
	abs, err := filepath.Abs(ref)
	if err != nil {
		return "", err
	}
	if cityPath, err := validateCityPath(abs); err == nil {
		return cityPath, nil
	}
	ctx, ok, rigErr := resolveRigPathToContext(abs)
	if rigErr == nil && ok {
		return ctx.CityPath, nil
	}
	cityPath, findErr := findCity(abs)
	if findErr == nil {
		return cityPath, nil
	}
	if rigErr != nil {
		return "", rigErr
	}
	return "", findErr
}

// defaultStopWallClockTimeout returns the wall-clock cap used by cmdStop
// when --timeout is not set. Each pass budgets three sequential phases:
// interrupt provider dispatch, the configured post-interrupt grace wait, and
// bounded force-stop waves. A second pass covers orphan cleanup. Unknown extra
// live pool sessions or orphans can still require an explicit --timeout from
// the operator.
func defaultStopWallClockTimeout(cfg *config.City) time.Duration {
	base := 5 * time.Second
	if cfg != nil {
		if d := cfg.Daemon.ShutdownTimeoutDuration(); d > 0 {
			base = d
		}
	}
	targets := estimatedConfiguredStopTargets(cfg)
	interruptWaves := ceilDiv(targets, defaultMaxParallelInterrupts)
	stopWaves := ceilDiv(targets, defaultMaxParallelStopsPerWave)
	onePass := time.Duration(interruptWaves)*interruptPerTargetTimeout(cfg) +
		base +
		time.Duration(stopWaves)*stopPerTargetTimeoutDefault
	return 2*onePass + stopPerTargetTimeoutDefault
}

// stopCapExtensionForRecorded is how much the standalone stop grows the
// default wall-clock cap by when its sweep of the city's recorded sessions
// (storeRecordedSweep) found sessions running that the runtime could not list.
// The default cap counts configured targets only, and these are stopped in a
// pass of their own (stopOrphans), so they get one pass's budget, priced as
// defaultStopWallClockTimeout prices a pass. A target whose template the
// configuration no longer names sends the whole pass to serial stop order
// (stopTargetsBounded), so serial prices each such pass's stops one at a
// time. Only sessions a probe reported running count: an unknown one is not
// stopped by this pass (it is reported instead), and a runtime whose probes
// fail must not buy itself a longer stop. Like the default cap this is an
// estimate: listed orphans share the pass uncounted (an unresolved one among
// them also sends it serial), and can still require an explicit --timeout.
func stopCapExtensionForRecorded(cfg *config.City, recorded int, serial bool) time.Duration {
	if recorded <= 0 {
		return 0
	}
	base := 5 * time.Second
	if cfg != nil {
		if d := cfg.Daemon.ShutdownTimeoutDuration(); d > 0 {
			base = d
		}
	}
	stopWaves := ceilDiv(recorded, defaultMaxParallelStopsPerWave)
	if serial {
		stopWaves = recorded
	}
	return time.Duration(ceilDiv(recorded, defaultMaxParallelInterrupts))*interruptPerTargetTimeout(cfg) +
		base +
		time.Duration(stopWaves)*stopPerTargetTimeoutDefault
}

func estimatedConfiguredStopTargets(cfg *config.City) int {
	if cfg == nil || len(cfg.Agents) == 0 {
		return 1
	}
	total := 0
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if len(agent.NamepoolNames) > 0 {
			total += len(agent.NamepoolNames)
			continue
		}
		if maxSessions := agent.EffectiveMaxActiveSessions(); maxSessions != nil {
			switch {
			case *maxSessions == 0:
				continue
			case *maxSessions > 0:
				total += *maxSessions
				continue
			}
		}
		if minSessions := agent.EffectiveMinActiveSessions(); minSessions > 1 {
			total += minSessions
			continue
		}
		total++
	}
	if total < 1 {
		return 1
	}
	return total
}

func ceilDiv(n, d int) int {
	if n <= 0 {
		return 0
	}
	if d <= 0 {
		return n
	}
	return (n + d - 1) / d
}

func cmdStopBody(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer) int { //nolint:unparam // compatibility wrapper preserves the production-shaped force seam for direct tests
	code := cmdStopBodyWithoutSuccess(cityPath, cfg, force, stdout, stderr)
	if code == 0 {
		fmt.Fprintln(stdout, "City stopped.") //nolint:errcheck // best-effort stdout
	}
	return code
}

// cmdStopBodyWithoutSuccess performs the stop flow without emitting the final
// success record. The command writes that record only after the bounded worker
// returns, so a timed-out worker cannot report a late success.
func cmdStopBodyWithoutSuccess(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer) int {
	return cmdStopBodyWithoutSuccessExtendingCap(cityPath, cfg, force, stdout, stderr, nil, false)
}

// cmdStopBodyWithoutSuccessExtendingCap is cmdStopBodyWithoutSuccess under a
// default wall-clock cap that extendCap grows (nil when the cap is the
// operator's --timeout, or there is none). requireStoreStop makes a bead
// store that will not stop fail the stop (see retireBeadStoreForStop).
func cmdStopBodyWithoutSuccessExtendingCap(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer, extendCap func(time.Duration), requireStoreStop bool) int {
	if err := refuseControllerOnWorkerSite(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc stop: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// If a controller is running, ask it to shut down (it stops agents).
	stopResult := tryStopControllerWithForce(cityPath, stdout, force)
	switch stopResult.outcome {
	case controllerStopAcknowledged:
		ownership, err := acquireStoppedControllerOwnership(cityPath, cfg.Daemon.ShutdownTimeoutDuration()+15*time.Second)
		if err != nil {
			fmt.Fprintf(stderr, "gc stop: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		defer ownership.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
		if !confirmControllerStopForStop(cfg, cityPath, stderr) {
			return 1
		}
		// Controller handled the shutdown — still stop the bead store, and
		// only after waiting for the controller to be gone: a live reader
		// restarts a provider-owned proxy the moment it is retired. The
		// controller lock stays held until this returns so a restarted or
		// second controller cannot come up against a provider being retired.
		if !retireBeadStoreForStop(cityPath, stderr, requireStoreStop) {
			return 1
		}
		return 0
	case controllerStopDefinitePreEntryUnavailable:
		// No stop request entered a controller, so direct cleanup may proceed.
	case controllerStopMayHaveEntered, controllerStopOutcomeInvalid:
		fmt.Fprintf(stderr, "gc stop: %v\n", stopResult.failClosedError()) //nolint:errcheck // best-effort stderr
		return 1
	default:
		fmt.Fprintf(stderr, "gc stop: %v\n", stopResult.failClosedError()) //nolint:errcheck // best-effort stderr
		return 1
	}
	return stopCityWithoutControllerForStop(cityPath, cfg, force, stdout, stderr, extendCap, requireStoreStop)
}

// stopCityWithoutControllerForStop is gc stop's own stop of a city no
// controller serves: the standalone stop runs it once no controller took the
// stop request, and the supervisor stop runs it when no controller served the
// city, so the supervisor's reconcile stopped none of its sessions. It stops
// the city's sessions and orphans, tears down the runtime server, and stops
// the bead store last. extendCap grows the default wall-clock cap (nil when
// the cap is the operator's --timeout, or there is none). requireStoreStop
// makes a bead store that will not stop fail the stop (see
// retireBeadStoreForStop).
func stopCityWithoutControllerForStop(cityPath string, cfg *config.City, force bool, stdout, stderr io.Writer, extendCap func(time.Duration), requireStoreStop bool) int {
	cityName := loadedCityName(cfg, cityPath)

	// A city that is already stopped has nothing for this stop to do, and on
	// a provider-owned proxied store the rest of this flow is not free: the
	// session provider's snapshot and every session lookup read the store,
	// and each bd read restarts the scope's proxy and Dolt child, only for the
	// final provider stop to retire them again. Answer from the runtime and
	// the proxy records instead, without touching the store.
	if stopped, sp := cityAlreadyStoppedForStop(cfg, cityPath); stopped {
		teardownServerForStop(sp, stderr, "gc stop")
		return 0
	}

	store, _ := openCityStoreForStop(cityPath)
	// Every store consumer in this stop flow is session-class (sleep-reason marks,
	// session-name lookups, session-runtime stop, orphan cleanup), so route the
	// whole flow through the session coordination-class store for relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)
	// storeDropped is set when the store refused the stop's first read
	// (v1.5.2 #9903). Every bead lookup below is bookkeeping a stop can do
	// without: session names fall back to the legacy derivation and the
	// orphan sweep stops whatever the runtime reports. Every further read of a
	// refusing store repeats the refusal and, through gc's bd transport, a
	// provider health and recover cycle that restarts the scope's Dolt. A bd
	// 1.4 binary over stores still at the bd 1.3 schema refused once per
	// configured agent and pool and kept gc stop running past five minutes.
	// Dropping the store must not confirm the stop, though: the sweeps that
	// read it (recorded sessions, starts left creating) are reported unread
	// below, as they are when they fail on their own. Nor may the session
	// provider read it again (sessionProviderForStop).
	var storeDropped error
	if !markCityStopSessionSleepReason(sessionFrontDoor(sessStore), stderr) {
		fmt.Fprintln(stderr, "gc stop: bead store unavailable, stopping sessions without bead bookkeeping (session sleep reasons are not recorded)") //nolint:errcheck // best-effort warning
		storeDropped = errBeadStoreDroppedForStop
		sessStore = nil
	}

	// Resolve configured names and observe their runtime through one snapshot.
	// Keep the live store for lifecycle mutations and the safety sweeps below.
	// In particular, never use a partial snapshot as proof of absence.
	var lookupStore beads.Store
	if sessStore != nil {
		rows, err := loadSessionBeads(sessStore)
		if err != nil {
			fmt.Fprintf(stderr, "gc stop: reading session snapshot: %v\n", err) //nolint:errcheck // best-effort warning
			storeDropped = err
			sessStore = nil
		} else {
			lookupStore = beads.NewMemStoreFrom(0, rows, nil)
		}
	}

	sp, err := sessionProviderForStop(cfg, cityPath, storeDropped != nil)
	if err != nil {
		fmt.Fprintf(stderr, "gc stop: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// An attested empty inventory needs no per-agent discovery. Keep the
	// interrupted-start check below, and check the inventory again before
	// retiring the store so a session appearing during the stop is not hidden.
	emptyRuntime := false
	if runtime.ListRunningAttested(sp) && !runtime.ListRunningShared(sp) {
		running, complete := listRunningAttestedForStop(sp, io.Discard)
		emptyRuntime = complete && len(running) == 0
	}
	st := cfg.Workspace.SessionTemplate
	var sessionNames []string
	desired := make(map[string]bool, len(cfg.Agents))
	agents := cfg.Agents
	if emptyRuntime {
		agents = nil
	}
	for _, a := range agents {
		sp0 := scaleParamsFor(&a)
		qn := a.QualifiedName()
		if !a.SupportsInstanceExpansion() {
			// Non-expanding template.
			sn := lookupSessionNameOrLegacy(lookupStore, cityName, qn, st)
			sessionNames = append(sessionNames, sn)
			desired[sn] = true
		} else {
			// Pool agent: resolve runtime session names from beads first, then legacy discovery.
			for _, ref := range resolvePoolSessionRefs(lookupStore, cfg, a.Name, a.Dir, sp0, &a, cityName, st, sp, stderr) {
				sessionNames = append(sessionNames, ref.sessionName)
				desired[ref.sessionName] = true
			}
		}
	}
	// Sessions outside the configuration (manual `gc session new`, adhoc pool
	// instances the config no longer names) are found below by the orphan sweep,
	// but only if the runtime can list them. One that cannot (an exec pack whose
	// list-running is unsupported reads as an empty inventory) would leave them
	// running past the stop, with no controller left to reap them. Also stop the
	// city's recorded sessions that are neither configured nor listed and that a
	// per-name probe reports running or cannot rule out. Only when the runtime's
	// listing answers: one whose listing fails is unreachable, its per-name
	// probes would each wait out the provider's timeout, and the stop already
	// reports the incomplete inventory (recordedSweepAllowed). That costs an
	// attested runtime nothing and an unattested one a listing call.
	//
	// The listed names are skipped as well as the configured ones: a listed
	// session outside the configuration is the orphan sweep's already, and
	// probing it here would only add a round trip. What the sweep finds
	// running joins the orphan pass, not the configured one: the configured
	// sessions are stopped first, exactly as without the sweep, and the found
	// names are handed on as already probed (knownUnlisted), so no stop-level
	// probe reads them again (the worker boundary's own reads remain). The
	// default wall-clock cap counts configured targets only, so it grows by
	// that pass's budget (stopCapExtensionForRecorded). A name whose probe
	// failed is unknown, not running: like a configured name whose
	// observation failed, it is reported and the stop is not confirmed (the
	// controller shutdown stops such a row instead; see storeRecordedSweep).
	// A store that cannot list the city's sessions leaves the sweep blind to
	// them, so that is reported and the stop is not confirmed either.
	// unreachable records that listing call failing; the check of rows left
	// creating below then does not probe them either.
	unreachable := false
	var recorded, recordedUnknown []string
	var recordedUnread error
	if !runtime.ListRunningAttested(sp) {
		listed, attested, listErr := runtime.ListRunningWithAttestation(sp, "")
		unreachable = listErr != nil
		if recordedSweepAllowed(sp, attested, listErr) {
			skip := maps.Clone(desired)
			for _, name := range listed {
				skip[strings.TrimSpace(name)] = true
			}
			var found []string
			// A dropped store reads as unbacked, so the sweep itself would
			// answer nothing and no error: report it unread instead.
			if storeDropped != nil {
				recordedUnread = storeDropped
			} else {
				found, recordedUnknown, recordedUnread = storeRecordedSweep(skip, sessionFrontDoor(sessStore), sp, attested, "gc stop", stderr)
			}
			recorded = slices.DeleteFunc(found, func(sn string) bool { return slices.Contains(recordedUnknown, sn) })
			if extendCap != nil && len(recorded) > 0 {
				extendCap(stopCapExtensionForRecorded(cfg, len(recorded), !stopTargetsAllResolved(recorded, cfg, sessStore)))
			}
		}
	}
	recorder := openCityRecorderAt(cityPath, stderr)

	graceTimeout := cfg.Daemon.ShutdownTimeoutDuration()
	if force {
		// gracefulStopAll treats timeout=0 as "skip interrupt pass, kill immediately".
		graceTimeout = 0
	}

	// A start the controller died in leaves its row creating. The sweep's
	// suspend tears such a row's runtime down too (its sweep-only latitude),
	// but this pass is what reports a row the stop could not verify, and what
	// keeps a start still owned by a live starter out of the sweep (whose stop
	// would kill it under its starter) and in desired (so the orphan sweep
	// does not stop it either).
	inFlight, creatingLeft := stopInterruptedStartsForStop(cityPath, sessionFrontDoor(sessStore), sp, unreachable, stdout, stderr)
	if storeDropped != nil {
		// As with a failed listing in stopInterruptedStartsForStop, which a
		// dropped (unbacked) store never reaches.
		fmt.Fprintf(stderr, "gc stop: could not check for sessions left creating by an interrupted start, so they may still be running: %v\n", storeDropped) //nolint:errcheck // best-effort stderr
		creatingLeft = true
	}
	if len(inFlight) > 0 {
		sessionNames = slices.DeleteFunc(sessionNames, func(sn string) bool { return inFlight[strings.TrimSpace(sn)] })
		for sn := range inFlight {
			desired[sn] = true
		}
	}

	code := doStopWithoutSuccess(sessionNames, sp, cfg, sessStore, graceTimeout, recorder, stdout, stderr, func(names []string) map[string]stopProbe {
		return observeStopTargets(names, sp, cfg, lookupStore)
	})
	if creatingLeft && code == 0 {
		code = 1
	}

	// Clean up orphan sessions (sessions with the city prefix that are
	// not in the current config). An orphan sweep that could not see the
	// whole runtime leaves the stop unconfirmed, but the remaining cleanup
	// below still runs: it only retires things this stop owns.
	if emptyRuntime {
		// A session that appeared after the empty inventory could belong to a
		// concurrent start. Do not stop it without resolving its identity and
		// lease; leave the stop unconfirmed for a subsequent full stop.
		running, complete := listRunningAttestedForStop(sp, stderr)
		if !complete {
			fmt.Fprintln(stderr, "gc stop: stop not confirmed: the runtime inventory was incomplete, so sessions outside the configuration may still be running; resolve the runtime error and run gc stop again") //nolint:errcheck // best-effort stderr
			code = 1
		} else if len(running) > 0 {
			fmt.Fprintln(stderr, "gc stop: stop not confirmed: the runtime inventory changed during the stop; run gc stop again") //nolint:errcheck // best-effort stderr
			code = 1
		}
	} else if !stopOrphans(sp, desired, recorded, cfg, sessionFrontDoor(sessStore), graceTimeout, recorder, stdout, stderr) && code == 0 {
		fmt.Fprintln(stderr, "gc stop: stop not confirmed: the runtime inventory was incomplete, so sessions outside the configuration may still be running; resolve the runtime error and run gc stop again") //nolint:errcheck // best-effort stderr
		code = 1
	}
	if len(recordedUnknown) > 0 {
		slices.Sort(recordedUnknown)
		// The sweep could not observe these. As doStopWithoutSuccess does for
		// a configured name it cannot observe and the runtime does not list,
		// leave them, report them and withhold success.
		fmt.Fprintf(stderr, "gc stop: stop not confirmed: could not observe recorded session(s) %s, so they may still be running; resolve the runtime error and run gc stop again\n", strings.Join(recordedUnknown, ", ")) //nolint:errcheck // best-effort stderr
		code = 1
	}
	if recordedUnread != nil {
		fmt.Fprintf(stderr, "gc stop: stop not confirmed: could not read the city's recorded sessions (%v), so sessions the runtime cannot list may still be running; resolve the store error and run gc stop again\n", recordedUnread) //nolint:errcheck // best-effort stderr
		code = 1
	}

	// The server comes down whether or not this stop is confirmed, including
	// when the runtime could not be listed or the recorded-session sweep could
	// not read the store. On a runtime whose sessions live inside its server,
	// a session this stop could not see then ends with the server, without a
	// graceful stop. The controller shutdown keeps the server in those two
	// cases instead (sweepEnumerated in CityRuntime.shutdown), leaving such a
	// session running rather than killing it unlisted.
	teardownServerForStop(sp, stderr, "gc stop")

	// Stop the bead store's backing service LAST, and only here. The order
	// this function runs in is load-bearing for a provider-owned proxied city:
	//
	//   controller (agents drain with it) -> sessions -> orphan sessions ->
	//   runtime server teardown -> bd dolt stop per provider-owned scope
	//
	// bd restarts a proxied scope's proxy and Dolt child on ANY read (beads
	// cmd/bd/main.go:1758 — BEADS_DOLT_AUTO_START does not reach that path),
	// so a single surviving reader after this point resurrects the processes
	// this call just retired. Retiring first and stopping readers afterwards
	// would leave the city up with a live proxy every time.
	//
	// The call is re-runnable: `bd dolt stop` is idempotent on rc.2 (exit 0,
	// stopped/verified true, with or without a live proxy). On a runtime that
	// attests its listing, a second `gc stop` of a fully stopped proxied city
	// does not get this far: it returns at cityAlreadyStoppedForStop above
	// without reading the store. On one that does not, every stop takes this
	// flow, so a repeat stop restarts the proxy and Dolt child to read the
	// city's sessions, and this call retires them again.
	if !retireBeadStoreForStop(cityPath, stderr, requireStoreStop) {
		return 1
	}

	return code
}

// retireBeadStoreForStop stops the city's bead-store backend, the last step
// of gc stop's own stop of a city, and reports whether the stop can still
// succeed. A store that will not stop is reported, and fails the stop when
// requireStoreStop is set: a registered city's stop, which then restores the
// registration rather than leave the store running unmanaged. An unregistered
// city's stop only warns.
func retireBeadStoreForStop(cityPath string, stderr io.Writer, requireStoreStop bool) bool {
	if err := shutdownBeadsProviderForStop(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc stop: bead store: %v\n", err) //nolint:errcheck // best-effort stderr
		return !requireStoreStop
	}
	return true
}

// stopInterruptedStartsForStop stops the runtimes of the city's sessions
// recorded creating (or start-pending) that are running with no live starter,
// for the standalone stop, which runs only once no controller serves the city.
// A starter holds the runtime name's flock from before it records creating
// until it commits the start, so a free flock means the process that wrote the
// row died mid-start (a controller crash). The row is left as it is, its
// in-flight marker with it, for the reconciler to relaunch on the next start:
// the stop sweep's suspend, which tears a listed creating row's runtime down
// too, writes nothing to it either. This pass also stops one the runtime does
// not list, and reports a row the stop could not stop or check.
//
// A name whose flock is held is a start in flight, whether or not its runtime
// is up yet: it is reported and returned in inFlight, for the caller to keep
// out of the rest of the stop.
//
// The rows with a free flock are probed together (storeSweepMaxParallelProbes
// at a time), so a runtime whose probes hang costs about one probe, not one
// per row. When unreachable is set (the stop's listing of a runtime that does
// not attest it failed) they are not probed at all: every probe would wait out
// the same failure. They are reported as not checked.
//
// left is true when any creating runtime is not known stopped (a start in
// flight, a row not checked, rows the store could not list, a failed
// liveness probe, a failed stop), so the stop is not confirmed.
func stopInterruptedStartsForStop(cityPath string, sessFront *session.Store, sp runtime.Provider, unreachable bool, stdout, stderr io.Writer) (inFlight map[string]bool, left bool) {
	if !filepath.IsAbs(cityPath) || !sessFront.Backed() || sp == nil {
		return nil, false
	}
	infos, err := sessFront.ListLabeledSessionInfosUnfiltered()
	if err != nil {
		fmt.Fprintf(stderr, "gc stop: could not check for sessions left creating by an interrupted start, so they may still be running: listing the city's sessions: %v\n", err) //nolint:errcheck // best-effort stderr
		return nil, true
	}
	// free holds the rows whose flock this stop took; each lease is held
	// until its row is done, so no start can begin under the stop.
	var free []string
	releases := make(map[string]func())
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for _, info := range infos {
		name := strings.TrimSpace(info.SessionName)
		if name == "" || sessionMetadataStateInfo(info) != "creating" || releases[name] != nil || inFlight[name] {
			continue
		}
		// The flock first: a held one is a start in flight whether or not its
		// runtime is up yet (on a remote runtime provisioning is the long part
		// of a start), and the check is local, so it also spares the probe.
		_, release, err := tryRuntimeLease(nil, cityPath, name, "", 0)
		if err != nil {
			// Only a busy flock is a start in flight. Any other lease error
			// (the runtime dir on a filesystem flock cannot serve) leaves the
			// row unverified: neither stopped nor known to be starting. Both
			// stay out of the sweep, whose stop could kill a live start.
			if errors.Is(err, session.ErrRuntimeLeaseBusy) {
				fmt.Fprintf(stderr, "gc stop: session %s is starting; leaving it to its start: %v\n", name, err) //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintf(stderr, "gc stop: session %s is recorded creating and its start could not be checked: %v\n", name, err) //nolint:errcheck // best-effort stderr
			}
			if inFlight == nil {
				inFlight = make(map[string]bool)
			}
			inFlight[name] = true
			left = true
			continue
		}
		releases[name] = release
		free = append(free, name)
	}
	if len(free) == 0 {
		return inFlight, left
	}
	slices.Sort(free)
	if unreachable {
		fmt.Fprintf(stderr, "gc stop: session(s) %s recorded creating were not checked: the runtime could not be listed, so they may still be running\n", strings.Join(free, ", ")) //nolint:errcheck // best-effort stderr
		return inFlight, true
	}
	probed := probeNamesRunning(sp, free, storeSweepMaxParallelProbes)
	for _, name := range free {
		p := probed[name]
		if p.err != nil {
			fmt.Fprintf(stderr, "gc stop: observing session %s left creating: %v\n", name, p.err) //nolint:errcheck // best-effort stderr
			left = true
			continue
		}
		if !p.running {
			continue
		}
		// StopForCleanup already absorbs a real "session gone" answer; any
		// error it returns is a failed stop, even one whose text reads like
		// "not found" (an exec script's "sh: kubectl: not found").
		if err := runtime.StopForCleanup(sp, name); err != nil {
			fmt.Fprintf(stderr, "gc stop: stopping session %s left creating by an interrupted start: %v\n", name, err) //nolint:errcheck // best-effort stderr
			left = true
			continue
		}
		fmt.Fprintf(stdout, "Stopped session '%s' left creating by an interrupted start\n", name) //nolint:errcheck // best-effort stdout
	}
	return inFlight, left
}

// openCityStoreForStop opens the store the full stop flow reads sessions
// from. A variable so tests can prove the already-stopped path never opens it.
var openCityStoreForStop = openCityStoreAt

// sessionProviderForStopProbe builds the session provider gc stop uses where it
// must not read the bead store: cityAlreadyStoppedForStop and the stop's
// confirmations list the runtime through it, and gc stop's own stop of a city
// stops sessions through it once the store refused its first read
// (sessionProviderForStop). A variable so tests can substitute a fake runtime.
var sessionProviderForStopProbe = newStopProbeSessionProvider

// newStopProbeSessionProvider is the city's session provider without the
// session-bead snapshot sessionProviderForStopCity loads to seed ACP routes.
// Listing what is running needs no routes: the composite provider lists every
// backend. Nor does stopping: for a name it has no route for, it tries the
// other backend too. Loading the snapshot would read the store, which is the
// one thing the already-stopped check must not do, and which a store that
// refused the stop's first read would only refuse again.
func newStopProbeSessionProvider(cfg *config.City, cityPath string) (runtime.Provider, error) {
	ctx := sessionProviderContextForCity(cfg, cityPath, os.Getenv("GC_SESSION"))
	sp, err := newSessionProviderFromContext(ctx, nil)
	if err != nil {
		return nil, err
	}
	return sp, nil
}

// sessionProviderForStop builds the session provider gc stop's own stop of a
// city stops sessions through. Once the bead store refused a required read
// (storeDropped), that is the probe provider: the city's provider loads a
// session-bead snapshot, which opens the store through its own opener and
// lists the city's sessions again, only to be refused again. A refused
// snapshot load yields the probe's provider anyway, its ACP routes taken from
// the configuration alone.
func sessionProviderForStop(cfg *config.City, cityPath string, storeDropped bool) (runtime.Provider, error) {
	if storeDropped {
		return sessionProviderForStopProbe(cfg, cityPath)
	}
	sp, err := sessionProviderForStopCity(cfg, cityPath)
	if err != nil {
		return nil, err
	}
	return sp, nil
}

// cityAlreadyStoppedForStop reports whether the standalone stop flow, once it
// has proven no controller serves the city, would find nothing to stop: the
// bead store's backing service is already retired and no runtime session is
// running. It reads only the proxy records, the process table and the runtime
// inventory; it never opens the store or runs bd. When it answers true it also
// returns the provider it listed through, for the runtime server teardown.
//
// It answers false whenever it cannot prove the city is stopped, so the full
// flow still handles a partially stopped city: a live session, a live or
// SIGKILLed proxy, a stray Dolt child, a gc-managed Dolt, a scope that is not
// provider-owned proxied, a runtime that does not attest its listing
// (runtime.ListRunningAttested), or a runtime it could not list completely.
//
// The city's nudge pollers are stopped only once the store is found retired
// and the runtime is found empty, and the store is checked again after they
// are gone. A poller is a reader the city spawns: one that outlived the city
// restarts the proxy the first check found retired, which the second check
// catches. Any other city keeps its pollers for the full flow, which stops
// them last, with the store, so a full stop that fails or times out does not
// leave running sessions without their pollers.
//
// What this path does not do is mark session beads asleep with the city-stop
// reason: that needs the store. A clean stop already marked them, so the only
// beads left unmarked are those of a city whose controller died without
// stopping, whose sessions are gone and whose proxy has since retired.
func cityAlreadyStoppedForStop(cfg *config.City, cityPath string) (bool, runtime.Provider) {
	if !stopCityStoreRetired(cityPath) {
		return false, nil
	}
	sp, err := sessionProviderForStopProbe(cfg, cityPath)
	if err != nil {
		return false, nil
	}
	// A runtime that does not attest its listing (an exec pack whose
	// list-running is unsupported answers an empty inventory) cannot prove
	// the city has no sessions left: run the full flow, which reads the
	// city's recorded sessions per name.
	if !runtime.ListRunningAttested(sp) {
		return false, nil
	}
	running, complete := listRunningForStop(sp, io.Discard)
	if !complete || len(running) > 0 {
		return false, nil
	}
	if err := stopCityNudgePollers(cityPath); err != nil {
		return false, nil
	}
	if !stopCityStoreRetired(cityPath) {
		return false, nil
	}
	return true, sp
}

// stopCityStoreRetired is a variable so stop-flow tests can model a retired
// or a live store without a real bd proxy.
var stopCityStoreRetired = cityStoreRetiredForStop

// discoverDoltProcessesForStop lists the live Dolt servers
// cityStoreRetiredForStop sweeps the proxy roots for. A variable so tests can
// model a stray Dolt without starting one.
var discoverDoltProcessesForStop = discoverDoltProcesses

// cityStoreRetiredForStop reports whether every bead-store scope this city
// would retire on stop is a provider-owned proxied scope whose proxy exited
// cleanly (bd removes proxy.pid on an orderly exit), with no Dolt server left
// running under any of their proxy roots: none whose --config or --data-dir
// sits under one, the way doltProcRigOwner matches a Dolt to a rig. Any other
// shape, or any read it cannot complete, answers false.
func cityStoreRetiredForStop(cityPath string) bool {
	if !cityUsesBdStoreContract(cityPath) {
		return false
	}
	if currentResolvableManagedDoltPort(cityPath) != "" {
		return false
	}
	scopes, err := providerOwnedLifecycleScopeRoots(cityPath, "stop")
	if err != nil || len(scopes) == 0 {
		return false
	}
	table := proxyendpoint.DefaultProcessTable()
	proxyRoots := make([]resolverRig, 0, len(scopes))
	for _, scopeRoot := range scopes {
		owned, err := scopeProviderOwned(cityPath, scopeRoot)
		if err != nil || !owned || !doctor.ProxiedStoreNotRunning(scopeRoot) {
			return false
		}
		root, err := proxyendpoint.ProviderRoot(scopeRoot)
		if err != nil {
			return false
		}
		if proxyendpoint.Inspect(root, table).Verdict != proxyendpoint.VerdictNoRecord {
			return false
		}
		proxyRoots = append(proxyRoots, resolverRig{Name: scopeRoot, Path: root})
	}
	procs, err := discoverDoltProcessesForStop()
	if err != nil {
		return false
	}
	for _, proc := range procs {
		if _, underProxyRoot := doltProcRigOwner(proc, proxyRoots); underProxyRoot {
			return false
		}
	}
	return true
}

// teardownServerForStop terminates a provider's shared server after every
// session has been stopped. logPrefix identifies the caller in the error
// line: the standalone path passes "gc stop", the supervisor-managed path
// passes its own "<logPrefix>: city '<name>'" so a teardown warning reads
// like every other managed-shutdown error.
func teardownServerForStop(sp runtime.Provider, stderr io.Writer, logPrefix string) {
	lifecycle, ok := sp.(runtime.ServerLifecycleProvider)
	if !ok {
		return
	}
	if err := lifecycle.TeardownServer(); err != nil {
		fmt.Fprintf(stderr, "%s: teardown server: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
	}
}

// cityStopMarkAttempts bounds a city-stop mark's fenced write against
// concurrent writers to the row.
const cityStopMarkAttempts = 3

// cityStopMark is the city-stop mark decided on a fresh read of the row: only
// a row still active with no sleep reason is marked.
func cityStopMark(info session.Info, _ session.PersistedResponse) session.MetadataPatch {
	if sessionMetadataStateInfo(info) != "active" || strings.TrimSpace(info.SleepReason) != "" {
		return nil
	}
	return session.MetadataPatch{"sleep_reason": string(session.SleepReasonCityStop)}
}

// markCityStopSessionSleepReason records city-stop as the sleep reason of
// every active session bead. It reports whether the store answered the session
// listing: false means the listing failed and nothing was marked. It prints
// only that error; whether the stop goes on without the store is the caller's
// decision.
func markCityStopSessionSleepReason(sessFront *session.Store, stderr io.Writer) bool {
	return markSessionsCityStop(sessFront, nil, "gc stop", stderr)
}

// errBeadStoreDroppedForStop is what the standalone stop reports for the
// store reads it skipped after the store refused its first read. The refusal
// itself was printed once, by markCityStopSessionSleepReason.
var errBeadStoreDroppedForStop = errors.New("the bead store refused the stop's first read (see the marking error above)")

// markSessionsCityStop stamps sleep_reason=city-stop on the active sessions
// that carry no sleep reason, or only on those named in names when names is
// non-nil. min_active_sessions' floor revival (cityStopPoolBeads) wakes
// exactly the asleep city-stop pool seats, so a stop that should hand its
// floor back marks it. Each mark is decided again on a fresh read of the
// row and fenced on its revision (UpdateMetadataFenced), so an operator's
// suspend or another sleep that lands after the listing is never written
// over: the floor revival does not honor a user hold. logPrefix opens the
// warning lines. It reports whether the store answered the session listing
// (true when there was nothing to list).
func markSessionsCityStop(sessFront *session.Store, names map[string]bool, logPrefix string, stderr io.Writer) bool {
	if !sessFront.Backed() || names != nil && len(names) == 0 {
		return true
	}
	// The label-only, closed-excluded lister reads each row's classifier through
	// the typed twin (sessionMetadataStateInfo) and the Info.SleepReason mirror.
	// A gc:session-labeled row that is not a session bead, not even a
	// repairable one, is skipped: the fenced mark re-reads through the session
	// front door, which refuses it (ErrSessionNotFound), so it was never marked
	// and would only warn on every stop.
	sessions, err := sessFront.ListLabeledSessionInfosUnfiltered()
	if err != nil {
		fmt.Fprintf(stderr, "%s: marking sessions: %v\n", logPrefix, err) //nolint:errcheck // best-effort warning
		return false
	}
	for _, info := range sessions {
		if !session.IsSessionBeadOrRepairableInfo(info) || sessionMetadataStateInfo(info) != "active" || names != nil && !names[strings.TrimSpace(info.SessionName)] {
			continue
		}
		if strings.TrimSpace(info.SleepReason) != "" {
			continue
		}
		if _, err := sessFront.UpdateMetadataFenced(info.ID, cityStopMarkAttempts, cityStopMark); err != nil {
			fmt.Fprintf(stderr, "%s: marking session %s: %v\n", logPrefix, info.ID, err) //nolint:errcheck // best-effort warning
		}
	}
	return true
}

func stopCityManagedBeadsProviderAfterSuccessfulStop(cityPath string, stderr io.Writer) bool {
	_, err := stopCityManagedBeadsProvider(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc stop: bead store: %v\n", err) //nolint:errcheck // best-effort stderr
		return false
	}
	return true
}

// stopCityManagedBeadsProvider retires the city's bead-store backend on the
// stop paths that do not run the full stop body (supervisor-unregistered, and
// a city whose config will not load).
//
// A provider-owned scope is not gated on a managed Dolt port. bd owns the
// process for those scopes and publishes no GC-managed port, so the port probe
// — which is the right question for the legacy managed-Dolt lifecycle — would
// answer "nothing to stop" for every proxied city and leave its proxy and Dolt
// child resident.
func stopCityManagedBeadsProvider(cityPath string) (bool, error) {
	if rawBeadsProvider(cityPath) != "bd" {
		return false, nil
	}
	providerOwned, err := cityHasProviderOwnedScope(cityPath)
	if err != nil {
		return false, err
	}
	if !providerOwned && currentResolvableManagedDoltPort(cityPath) == "" {
		return false, nil
	}
	return true, shutdownBeadsProviderForStop(cityPath)
}

var shutdownBeadsProviderForStop = shutdownBeadsProvider

func stopManagedRuntimeWithoutConfig(cityPath string, cfgErr error, stdout, stderr io.Writer, force bool) (bool, int) {
	controllerStopped, ownership, controllerErr := stopStandaloneControllerWithoutConfig(cityPath, stdout, force)
	if controllerErr != nil {
		fmt.Fprintf(stderr, "gc stop: %v\n", controllerErr) //nolint:errcheck // best-effort stderr
		return true, 1
	}
	if ownership != nil {
		// Keep the controller lock through provider shutdown; see
		// acquireStoppedControllerOwnership.
		defer ownership.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
	}
	stopped, stopErr := stopCityManagedBeadsProvider(cityPath)
	if stopErr != nil {
		fmt.Fprintf(stderr, "gc stop: bead store: %v\n", stopErr) //nolint:errcheck // best-effort stderr
		return true, 1
	}
	if !controllerStopped && !stopped {
		return false, 0
	}
	warnInvalidConfigStopSuccess(cfgErr, stderr)
	return true, 0
}

// stopStandaloneControllerWithoutConfig stops (or proves the absence of) a
// standalone controller for a city whose config does not load. On success the
// returned lock, when non-nil, is the held controller lock: the caller must
// keep it through provider shutdown and then Close it.
func stopStandaloneControllerWithoutConfig(cityPath string, stdout io.Writer, force bool) (bool, *os.File, error) {
	stopResult := tryStopControllerWithForce(cityPath, stdout, force)
	switch stopResult.outcome {
	case controllerStopAcknowledged:
		ownership, err := acquireStoppedControllerOwnership(cityPath, supervisorCityStopTimeout(cityPath))
		if err != nil {
			return true, nil, err
		}
		return true, ownership, nil
	case controllerStopDefinitePreEntryUnavailable:
		// No stop request entered a controller, so the lock probe may proceed.
	case controllerStopMayHaveEntered, controllerStopOutcomeInvalid:
		return true, nil, stopResult.failClosedError()
	default:
		return true, nil, stopResult.failClosedError()
	}
	if _, err := os.Stat(filepath.Join(cityPath, ".gc")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil, nil
		}
		return false, nil, fmt.Errorf("probing standalone controller runtime dir: %w", err)
	}
	ownership, err := acquireStoppedControllerOwnership(cityPath, 0)
	if err != nil {
		return false, nil, err
	}
	return false, ownership, nil
}

func warnInvalidConfigAfterSuccessfulStop(cityPath string, stderr io.Writer) {
	if _, err := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard); err != nil {
		warnInvalidConfigStopSuccess(err, stderr)
	}
}

func warnInvalidConfigStopSuccess(err error, stderr io.Writer) {
	if err == nil {
		return
	}
	fmt.Fprintf(stderr, "gc stop: stopped city despite invalid config: %v\n", err) //nolint:errcheck // best-effort stderr
}

// stopOrphans stops sessions that are not in the desired set. Used by gc stop
// to clean up orphans after stopping config agents. With per-city socket
// isolation, all sessions on the socket belong to this city.
//
// recorded holds the city's recorded sessions the runtime did not list that
// the caller's own per-name probe found running or could not rule out
// (storeRecordedSweep). They are stopped in the same pass, and no stop-level
// probe reads them again before their interrupt (the worker boundary's own
// reads remain).
//
// It reports whether its runtime inventory was complete. False means an
// orphan may have been invisible to the sweep and may still be running.
func stopOrphans(sp runtime.Provider, desired map[string]bool, recorded []string, cfg *config.City, sessFront *session.Store,
	timeout time.Duration, rec events.Recorder, stdout, stderr io.Writer,
) bool {
	running, complete := listRunningForStop(sp, stderr)
	var orphans []string
	seen := make(map[string]bool, len(running)+len(recorded))
	for _, name := range append(running, recorded...) {
		if desired[name] || seen[name] {
			continue
		}
		seen[name] = true
		orphans = append(orphans, name)
	}
	var known map[string]bool
	for _, name := range recorded {
		if seen[name] && !slices.Contains(running, name) {
			if known == nil {
				known = make(map[string]bool)
			}
			known[name] = true
		}
	}
	gracefulStopAllWithForceSignal(orphans, known, sp, timeout, rec, cfg, sessFront.Store(), stdout, stderr, nil)
	return complete
}

// stopVerifyListTimeout bounds the confirmation of a controller-handled
// stop: a wedged runtime server (a SIGSTOPped tmux) never answers a listing,
// and a stopped session can take a few seconds to leave it (a deleted k8s
// pod lists Running through its grace period).
var stopVerifyListTimeout = 10 * time.Second

// stopVerifyPollInterval spaces the confirming listings.
var stopVerifyPollInterval = 250 * time.Millisecond

// registeredCityControllerServing reports whether a controller answers on the
// controller socket of a city registered with the supervisor. gc stop asks
// before it unregisters the city: the supervisor's reconcile stops a city's
// sessions only through the controller serving it, so a registered city no
// controller serves (one whose registration a failed stop just restored, or
// one the supervisor is backing off starting) has nothing else to stop them.
// An unregistered city answers false without a probe: gc stop takes the
// standalone path there, which asks its controller itself.
func registeredCityControllerServing(cityPath string) bool {
	if _, registered, err := registeredCityEntry(normalizePathForCompare(cityPath)); err != nil || !registered {
		return false
	}
	return controllerAlive(cityPath) != 0
}

// cityRuntimeEmptyForStop reports whether the city's runtime proves that none
// of its sessions is running: one listing that answers complete and empty
// within stopVerifyListTimeout, from a runtime that attests its listing and
// does not share it with other cities, the only listings
// confirmSessionsStoppedForStop proves a stop with. An absent runtime server
// holds no session (listRunningForStop). Any other answer, or a runtime that
// cannot be opened, proves nothing. Like the confirmation, it lists through
// the stop probe's provider, which does not read the bead store.
func cityRuntimeEmptyForStop(cfg *config.City, cityPath string) bool {
	sp, err := sessionProviderForStopProbe(cfg, cityPath)
	if err != nil || !runtime.ListRunningAttested(sp) || runtime.ListRunningShared(sp) {
		return false
	}
	empty := make(chan bool, 1)
	go func() {
		names, complete := listRunningForStop(sp, io.Discard)
		empty <- complete && len(names) == 0
	}()
	select {
	case ok := <-empty:
		return ok
	case <-time.After(stopVerifyListTimeout):
		return false
	}
}

// confirmControllerStopForStop reports whether a stop the controller handled
// (the supervisor's, or a standalone controller's) left no session of the
// city running (mc-3low3). The controller's shutdown is bounded, so a
// runtime it could not stop, or a server that never answered it (a wedged
// tmux), outlives it, and gc stop must say so and fail rather than report
// "City stopped." (see confirmSessionsStoppedForStop).
func confirmControllerStopForStop(cfg *config.City, cityPath string, stderr io.Writer) bool {
	return confirmSessionsStoppedForStop(cfg, cityPath, "after the controller stopped", stopSurvivorRemedy, stderr)
}

// stopSurvivorRemedy is the remedy gc stop reports for a session that a stop
// tried to end and that is still running: the runtime kept it.
const stopSurvivorRemedy = "resolve the runtime and run gc stop again"

// confirmSessionsStoppedForStop reports whether a stop left no session of the
// city running. It lists the city's runtime until a complete listing is
// empty, for up to stopVerifyListTimeout: a session still listed, an
// incomplete listing, or a listing that does not answer by then fails the
// stop, each reported as following after (the stop it confirms, such as
// "after the controller stopped"), a session still listed with remedy. A
// listing started before the deadline may answer up to one
// stopVerifyPollInterval past it. A runtime that does not attest its listing
// proves nothing either way, nor does one whose listing is shared with other
// cities (k8s's namespace), and a provider that cannot be opened is reported;
// none of these changes the outcome the stop reported, as before. It lists
// through the stop probe's provider (newStopProbeSessionProvider), which does
// not read the bead store, so it may run after the store is retired.
func confirmSessionsStoppedForStop(cfg *config.City, cityPath, after, remedy string, stderr io.Writer) bool {
	sp, err := sessionProviderForStopProbe(cfg, cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc stop: could not open the runtime to confirm the stop: %v\n", err) //nolint:errcheck // best-effort stderr
		return true
	}
	if !runtime.ListRunningAttested(sp) || runtime.ListRunningShared(sp) {
		return true
	}
	type listed struct {
		names    []string
		complete bool
		report   bytes.Buffer
	}
	deadline := time.Now().Add(stopVerifyListTimeout)
	for {
		done := make(chan *listed, 1)
		go func() {
			l := &listed{}
			l.names, l.complete = listRunningForStop(sp, &l.report)
			done <- l
		}()
		// A listing started before the deadline gets at least one poll
		// interval to answer: the poll can sleep into the deadline, and a
		// runtime that answers promptly is not a wedged one.
		var l *listed
		select {
		case l = <-done:
		case <-time.After(max(time.Until(deadline), stopVerifyPollInterval)):
			fmt.Fprintf(stderr, "gc stop: stop not confirmed: the runtime did not answer a listing within %s %s (a wedged runtime server?), so sessions may still be running; resolve it and run gc stop again\n", stopVerifyListTimeout, after) //nolint:errcheck // best-effort stderr
			return false
		}
		if l.complete && len(l.names) == 0 {
			return true
		}
		if time.Until(deadline) > stopVerifyPollInterval {
			<-time.After(stopVerifyPollInterval)
			continue
		}
		_, _ = io.Copy(stderr, &l.report)
		if !l.complete {
			fmt.Fprintf(stderr, "gc stop: stop not confirmed: the runtime inventory was incomplete %s, so sessions may still be running; resolve the runtime error and run gc stop again\n", after) //nolint:errcheck // best-effort stderr
			return false
		}
		names := slices.Clone(l.names)
		slices.Sort(names)
		fmt.Fprintf(stderr, "gc stop: stop not confirmed: session(s) %s still running %s %s; %s\n", strings.Join(names, ", "), stopVerifyListTimeout, after, remedy) //nolint:errcheck // best-effort stderr
		return false
	}
}

// listRunningForStop lists the provider's running sessions for gc stop and
// reports whether the answer is a complete inventory. An incomplete answer
// still returns every name the provider did observe, so the caller can stop
// those, but it must not report the city as stopped: a backend it could not
// see may still be running sessions.
//
// A runtime server that is not running at all is the one listing failure that
// counts as complete. Sessions cannot outlive their server, so an absent server
// holds none. This is what keeps a repeated gc stop idempotent after the first
// stop tore the server down.
func listRunningForStop(sp runtime.Provider, stderr io.Writer) ([]string, bool) {
	names, err := sp.ListRunning("")
	return classifyStopListing(names, err, stderr)
}

// listRunningAttestedForStop treats absence as proven only when both the
// inventory and its attestation cover the same listing.
func listRunningAttestedForStop(sp runtime.Provider, stderr io.Writer) ([]string, bool) {
	names, attested, err := runtime.ListRunningWithAttestation(sp, "")
	names, complete := classifyStopListing(names, err, stderr)
	return names, attested && complete
}

func classifyStopListing(names []string, err error, stderr io.Writer) ([]string, bool) {
	switch {
	case err == nil:
		return names, true
	case listFailureIsOnlyServerAbsence(err):
		return names, true
	case runtime.IsPartialListError(err):
		fmt.Fprintf(stderr, "gc stop: listing sessions partially failed: %v\n", err) //nolint:errcheck // best-effort stderr
		return names, false
	default:
		fmt.Fprintf(stderr, "gc stop: listing sessions: %v\n", err) //nolint:errcheck // best-effort stderr
		return nil, false
	}
}

// listFailureIsOnlyServerAbsence reports whether every backend failure behind
// a ListRunning error is an absent runtime server.
//
// [runtime.IsRuntimeServerAbsent] deliberately does not unwrap, because a
// composite provider joins its backends' errors and one absent backend says
// nothing about its siblings. This walk keeps that guarantee by requiring
// every joined failure to be an absence: a composite whose other backends all
// answered (their names are in the result) and whose failing backends are all
// absent has a complete inventory. Any other failure anywhere in the tree
// makes the answer false.
func listFailureIsOnlyServerAbsence(err error) bool {
	if err == nil {
		return false
	}
	if runtime.IsRuntimeServerAbsent(err) {
		return true
	}
	switch wrapped := err.(type) { //nolint:errorlint // walks the error tree by hand: every branch of a join must be an absence, which errors.As cannot express
	case interface{ Unwrap() []error }:
		children := wrapped.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !listFailureIsOnlyServerAbsence(child) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return listFailureIsOnlyServerAbsence(wrapped.Unwrap())
	default:
		return false
	}
}

// tryStopController connects to the controller socket and sends "stop".
// Returns true if a controller acknowledged the shutdown. If no controller
// is running (socket doesn't exist or connection refused), returns false.
func tryStopController(cityPath string, stdout io.Writer) bool {
	return tryStopControllerWithForce(cityPath, stdout, false).outcome == controllerStopAcknowledged
}

func tryStopControllerWithForce(cityPath string, stdout io.Writer, force bool) controllerStopResult {
	result := sendControllerStop(cityPath, force)
	if result.outcome == controllerStopAcknowledged {
		fmt.Fprintln(stdout, "Controller stopping...") //nolint:errcheck // best-effort stdout
	}
	return result
}

func waitForSupervisorControllerStop(cityPath string, timeout time.Duration) error {
	return waitForControllerStop(cityPath, timeout)
}

// waitForControllerStop waits until no controller serves the city and then
// releases the controller lock again. Use it only where nothing that needs
// the controller to stay down follows; stop paths that go on to retire the
// bead store use acquireStoppedControllerOwnership and hold the lock.
func waitForControllerStop(cityPath string, timeout time.Duration) error {
	lock, err := acquireStoppedControllerOwnership(cityPath, timeout)
	if err != nil {
		return err
	}
	lock.Close() //nolint:errcheck // best-effort probe cleanup
	return nil
}

// claimStoppedControllerOwnership takes the controller lock once, right after
// a wait has already proven the controller stopped, and returns it held (nil
// when the city has no runtime dir, so no controller can have run there).
// Losing the lock here means another controller started in between, so the
// caller must not go on to retire the bead store underneath it.
func claimStoppedControllerOwnership(cityPath string) (*os.File, error) {
	if _, err := os.Stat(filepath.Join(cityPath, ".gc")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("probing controller runtime dir: %w", err)
	}
	lock, err := acquireControllerLock(cityPath)
	if errors.Is(err, errControllerAlreadyRunning) {
		return nil, errors.New("a controller started for the city before stop could retire the bead store")
	}
	if err != nil {
		return nil, fmt.Errorf("claiming controller lock: %w", err)
	}
	return lock, nil
}

// acquireStoppedControllerOwnership waits until no controller answers on the
// city's controller socket and the controller lock is free, then returns the
// held lock. The caller owns the lock and must Close it on every path.
//
// Holding the lock is what makes "the controller is gone" stay true: both a
// standalone controller (runController) and a supervisor-hosted city take this
// lock before they serve, so while it is held neither a supervisor restart nor
// a second `gc start` can bring a controller up against state the caller is
// still tearing down (the bead-store provider in particular). The controller
// being stopped released the lock itself as its last shutdown step, so holding
// it here cannot block that controller's own shutdown.
//
// The lock is a non-blocking flock on a close-on-exec descriptor: it is
// released by Close or process exit and is never inherited by provider
// subprocesses. Callers must not call waitForControllerStop, ensureNoStandaloneController,
// or anything else that probes acquireControllerLock while holding it — a
// second flock on a separate descriptor conflicts even within this process.
func acquireStoppedControllerOwnership(cityPath string, timeout time.Duration) (*os.File, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		pid := controllerAlive(cityPath)
		lock, err := acquireControllerLock(cityPath)
		switch {
		case err == nil && pid == 0:
			return lock, nil
		case err == nil:
			lock.Close() //nolint:errcheck // a controller still answers; retry after it exits
		case !errors.Is(err, errControllerAlreadyRunning):
			return nil, fmt.Errorf("probing controller: %w", err)
		}
		if time.Now().After(deadline) {
			if pid != 0 {
				identity := probeControllerIdentity(cityPath)
				if identity.PID == 0 {
					identity.PID = pid
				}
				return nil, controllerStopTimeoutError(identity, false)
			}
			return nil, controllerStopTimeoutError(controllerIdentityReply{}, true)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func controllerStopTimeoutError(identity controllerIdentityReply, waitingForLock bool) error {
	authority := "controller"
	switch identity.HostingMode {
	case controllerHostingStandalone:
		authority = "standalone controller"
	case controllerHostingSupervisor:
		authority = "supervisor-hosted controller"
	}
	if identity.PID != 0 {
		return fmt.Errorf("timed out waiting for %s (PID %d) to stop", authority, identity.PID)
	}
	if waitingForLock {
		return fmt.Errorf("timed out waiting for controller to release its lock")
	}
	return fmt.Errorf("timed out waiting for %s to stop", authority)
}

// doStop is the pure logic for "gc stop". Filters to running sessions and
// performs graceful shutdown (interrupt → wait → kill). Accepts session names,
// provider, timeout, and recorder for testability.
func doStop(sessionNames []string, sp runtime.Provider, cfg *config.City, store beads.Store, timeout time.Duration, //nolint:unparam // compatibility wrapper preserves the production-shaped store seam for direct tests
	rec events.Recorder, stdout, stderr io.Writer,
) int {
	code := doStopWithoutSuccess(sessionNames, sp, cfg, store, timeout, rec, stdout, stderr, nil)
	if code == 0 {
		fmt.Fprintln(stdout, "City stopped.") //nolint:errcheck // best-effort stdout
	}
	return code
}

func doStopWithoutSuccess(sessionNames []string, sp runtime.Provider, cfg *config.City, store beads.Store, timeout time.Duration,
	rec events.Recorder, stdout, stderr io.Writer, snapshotObservations func([]string) map[string]stopProbe,
) int {
	visible := map[string]bool{}
	inventoryComplete := true
	if sp != nil {
		var names []string
		names, inventoryComplete = listRunningForStop(sp, stderr)
		for _, name := range names {
			if name = strings.TrimSpace(name); name != "" {
				visible[name] = true
			}
		}
	}
	var running, unverified []string
	// unlisted holds the running names the runtime inventory did not show,
	// so gracefulStopAll reads them per name without probing them again.
	var unlisted map[string]bool
	var observed map[string]stopProbe
	if snapshotObservations != nil {
		observed = snapshotObservations(sessionNames)
	} else {
		observed = observeStopTargets(sessionNames, sp, cfg, store)
	}
	for _, sn := range sessionNames {
		sn = strings.TrimSpace(sn)
		if sn == "" {
			continue
		}
		obs := observed[sn]
		alive, err := obs.running, obs.err
		switch {
		case err == nil && alive:
			running = append(running, sn)
			if !visible[sn] {
				if unlisted == nil {
					unlisted = make(map[string]bool)
				}
				unlisted[sn] = true
			}
			continue
		case err != nil && !errors.Is(err, session.ErrSessionNotFound):
			// The session's own observation failed, so it is unknown, not
			// absent. Report it against its name and withhold success; it is
			// still stopped below if the runtime inventory witnessed it.
			fmt.Fprintf(stderr, "gc stop: observing session %s: %v\n", sn, err) //nolint:errcheck // best-effort stderr
			if !slices.Contains(unverified, sn) {
				unverified = append(unverified, sn)
			}
		}
		if visible[sn] {
			running = append(running, sn)
		}
	}
	gracefulStopAllWithForceSignal(running, unlisted, sp, timeout, rec, cfg, beads.SessionStore{Store: store}, stdout, stderr, nil)
	if len(unverified) > 0 {
		fmt.Fprintf(stderr, "gc stop: stop not confirmed: could not verify that session(s) %s stopped, so they may still be running; resolve the error above and run gc stop again\n", strings.Join(unverified, ", ")) //nolint:errcheck // best-effort stderr
	}
	if !inventoryComplete {
		fmt.Fprintln(stderr, "gc stop: stop not confirmed: the runtime inventory was incomplete, so sessions it could not see may still be running; resolve the runtime error and run gc stop again") //nolint:errcheck // best-effort stderr
	}
	if len(unverified) > 0 || !inventoryComplete {
		return 1
	}
	return 0
}

// observeStopTargets reads each name's worker observation for
// doStopWithoutSuccess, defaultMaxParallelInterrupts at a time. On a remote
// runtime one observation is several provider round trips (liveness,
// metadata, activity), so reading a city's names one after another would
// spend the stop's wall-clock cap before its first interrupt. Each name is
// read once; the caller walks the answers in its own order.
func observeStopTargets(sessionNames []string, sp runtime.Provider, cfg *config.City, store beads.Store) map[string]stopProbe {
	var names []string
	seen := make(map[string]bool, len(sessionNames))
	for _, sn := range sessionNames {
		sn = strings.TrimSpace(sn)
		if sn == "" || seen[sn] {
			continue
		}
		seen[sn] = true
		names = append(names, sn)
	}
	results := make([]stopProbe, len(names))
	sem := make(chan struct{}, defaultMaxParallelInterrupts)
	var wg sync.WaitGroup
	for i, sn := range names {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			alive, err := workerSessionTargetRunningWithConfig("", store, sp, cfg, sn)
			results[i] = stopProbe{running: alive, err: err}
		}()
	}
	wg.Wait()
	out := make(map[string]stopProbe, len(names))
	for i, sn := range names {
		out[sn] = results[i]
	}
	return out
}

// stopTargetsAllResolved reports whether every name resolves to a configured
// template, so that stopTargetsBounded stops them in parallel waves rather
// than falling back to serial order.
func stopTargetsAllResolved(names []string, cfg *config.City, store beads.Store) bool {
	for _, target := range stopTargetsForNames(names, cfg, store, nil) {
		if !target.resolved {
			return false
		}
	}
	return true
}
