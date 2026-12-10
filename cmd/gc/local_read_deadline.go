package main

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// localReadDeadline bounds the local (fallback) read leg of a routed read
// command. In a supervisor-managed city with no [api] port that leg is the
// steady-state path, and nothing else bounds it: the store open and every read
// beneath it take no deadline of their own. 60s matches the API leg's
// defaultClientTimeout, so both routes give up at the same point; a shorter
// ceiling false-timed-out healthy but slow federated reads on the API leg, and
// a by-id local read opens the city store plus every rig store, which has the
// same shape. It stays under the stores' own 90s (native) and 120s (bd
// subprocess) per-read budgets, so the watchdog fires first and names the
// phase that stalled.
//
// It is a test seam, not a user setting.
var localReadDeadline = 60 * time.Second

// afterAbandonedLocalRead is called by a local read leg's goroutine when the
// leg finishes after its deadline fired. It is a test seam: tests wait on it
// before restoring other seams so an abandoned leg never observes a restored
// global.
var afterAbandonedLocalRead = func() {}

// abandonedLocalReads counts the local read legs whose deadline fired and that
// are still running. Such a leg can hold what the command's exit would wait
// on: the one-shot storage-routes resolution it entered while locating a bead,
// which resolves inside the sync.Once closeCLIStorageRoutes waits on, or a
// binding read the routes' close would wait out.
var abandonedLocalReads atomic.Int32

// abandonedReadExitCloseBound is how long closeCLIStorageRoutesAtExit waits
// for the routes to close while an abandoned local read leg still runs. It
// matches the exit's other bounded wait (programShadowFlushTimeout). A test
// seam, not a user setting.
var abandonedReadExitCloseBound = time.Second

// localReadPhase records what a local read leg is doing, so a timeout can name
// the phase that stalled. A nil phase is valid and records nothing; callers
// that run with no deadline pass nil.
type localReadPhase struct {
	mu    sync.Mutex
	phase string
}

func (p *localReadPhase) set(phase string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.phase = phase
	p.mu.Unlock()
}

// String returns the current phase.
func (p *localReadPhase) String() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.phase
}

// gatedWriter forwards writes to w until shut, and drops them after. A local
// read leg writes its stderr through one, so nothing an abandoned leg writes
// reaches the command's stderr after the timeout diagnostic.
type gatedWriter struct {
	mu   sync.Mutex
	w    io.Writer
	shut bool
}

// Write forwards p to the underlying writer, or drops it once the gate is
// shut. A dropped write reports success: the leg that made it was abandoned
// and its outcome is no longer read.
func (g *gatedWriter) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.shut {
		return len(p), nil
	}
	return g.w.Write(p)
}

// close shuts the gate. Once it returns, no further write reaches w.
func (g *gatedWriter) close() {
	g.mu.Lock()
	g.shut = true
	g.mu.Unlock()
}

// runLocalReadWithDeadline runs read on its own goroutine under a context that
// expires after localReadDeadline. When read returns first, its result is
// returned as is. When the deadline fires first, it writes one diagnostic to
// stderr naming the command, the deadline, the phase read had reached and the
// route reason, and returns the zero T with exit code 1; it writes nothing to
// stdout. The abandoned read is left to finish on its own; its result is
// dropped, nothing it writes to stderr after the deadline is forwarded, and
// it is counted in abandonedLocalReads until it returns, so the command's exit
// does not wait on it (closeCLIStorageRoutesAtExit).
//
// read must stop starting new I/O once ctx is done; localReadStoreOpening does
// that for store opens.
func runLocalReadWithDeadline[T any](cmdName, reason string, stderr io.Writer, read func(ctx context.Context, phase *localReadPhase, stderr io.Writer) (T, int)) (T, int) {
	deadline := localReadDeadline
	afterAbandoned := afterAbandonedLocalRead
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()

	type outcome struct {
		value T
		code  int
	}
	phase := &localReadPhase{phase: "starting"}
	legStderr := &gatedWriter{w: stderr}
	done := make(chan outcome, 1)
	var (
		mu        sync.Mutex
		finished  bool
		abandoned bool
	)
	go func() {
		value, code := read(ctx, phase, legStderr)
		mu.Lock()
		finished = true
		late := abandoned
		mu.Unlock()
		done <- outcome{value: value, code: code}
		if late {
			abandonedLocalReads.Add(-1)
			afterAbandoned()
		}
	}()

	select {
	case r := <-done:
		return r.value, r.code
	case <-ctx.Done():
	}
	mu.Lock()
	if finished {
		// The result arrived as the deadline fired: it wins.
		mu.Unlock()
		r := <-done
		return r.value, r.code
	}
	abandoned = true
	// Counted under mu, so the leg, which reads abandoned under mu once it
	// returns, uncounts only a leg this counted.
	abandonedLocalReads.Add(1)
	mu.Unlock()
	legStderr.close()

	fmt.Fprintf(stderr, "gc %s: local store read timed out after %s while %s (route=fallback reason=%s)\n", cmdName, deadline, phase, reason) //nolint:errcheck // best-effort stderr
	fmt.Fprintln(stderr, `hint: the bead store did not answer; retry, run "gc doctor", or rerun with GC_DEBUG=1 for the route trace`)         //nolint:errcheck // best-effort stderr
	var zero T
	return zero, 1
}

// localReadStoreOpening is called before a local read leg opens the store at
// dir. Once ctx is done it returns ctx's error, so an abandoned leg opens no
// further store; otherwise it records the open in phase.
func localReadStoreOpening(ctx context.Context, phase *localReadPhase, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	phase.set("opening store " + dir)
	return nil
}

// localReadStoreOpened is called after a local read leg opened a store while
// locating beadID. When ctx's deadline passed during the open it returns ctx's
// error: the leg was abandoned, and the caller releases the store instead of
// reading it. Otherwise it records the by-id probe that follows in phase.
func localReadStoreOpened(ctx context.Context, phase *localReadPhase, beadID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	phase.set("probing stores for " + beadID)
	return nil
}

// closeCLIStorageRoutesAtExit is run()'s close of the one-shot storage routes
// (closeCLIStorageRoutes). With no abandoned local read leg running it closes
// them before it returns, as the exit always has. While one runs, that close
// can wait on what the leg holds, so it runs on its own goroutine and the exit
// waits for it at most abandonedReadExitCloseBound: the leg's deadline bounds
// the command, its exit included. A close cut short is named on stderr and
// finishes without the command; the process exit releases what it still holds.
func closeCLIStorageRoutesAtExit(stderr io.Writer) {
	if abandonedLocalReads.Load() == 0 {
		_ = closeCLIStorageRoutes()
		return
	}
	bound := abandonedReadExitCloseBound
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = closeCLIStorageRoutes()
	}()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-closed:
	case <-timer.C:
		fmt.Fprintf(stderr, "gc: an abandoned local read still holds the storage routes after %s; exiting without waiting for their close\n", bound) //nolint:errcheck // best-effort stderr
	}
}
