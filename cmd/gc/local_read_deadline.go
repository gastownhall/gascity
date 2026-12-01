package main

import (
	"context"
	"fmt"
	"io"
	"sync"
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

// runLocalReadWithDeadline runs read on its own goroutine under a context that
// expires after localReadDeadline. When read returns first, its result is
// returned as is. When the deadline fires first, it writes one diagnostic to
// stderr naming the command, the deadline, the phase read had reached and the
// route reason, and returns the zero T with exit code 1; it writes nothing to
// stdout. The abandoned read is left to finish on its own; its result is
// dropped.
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
	done := make(chan outcome, 1)
	var (
		mu        sync.Mutex
		finished  bool
		abandoned bool
	)
	go func() {
		value, code := read(ctx, phase, stderr)
		mu.Lock()
		finished = true
		late := abandoned
		mu.Unlock()
		done <- outcome{value: value, code: code}
		if late {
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
	mu.Unlock()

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
// locating beadID. It records the by-id probe that follows in phase.
func localReadStoreOpened(phase *localReadPhase, beadID string) {
	phase.set("probing stores for " + beadID)
}
