package main

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// localReadDeadline bounds a routed read command's local (fallback) leg — the
// whole leg, from the city config load through the by-id store resolution and
// the convoy read. The API leg is bounded by the client's
// defaultClientTimeout (internal/api/client.go), and 60s matches it so both
// routes give up at the same point; a shorter ceiling false-timed-out healthy
// but slow federated reads there, and the by-id local leg has the same shape
// (it opens the city store plus every rig store). 60s still sits under the
// inner per-read budgets (native Dolt 90s, bd subprocess 120s), so this
// watchdog fires first and names the phase instead of an inner retry error.
// It is a test seam, not a user setting.
var localReadDeadline = 60 * time.Second

// afterAbandonedLocalRead is a test seam called when a deadline-bounded local
// leg finishes after its deadline had already fired: the leg's goroutine has
// returned and will touch nothing further. Tests use it to wait for the
// abandoned goroutine before restoring the seams it still holds (the store
// factory stub), staying clean under -race. It is nil in production.
var afterAbandonedLocalRead func()

// localReadPhase names what a deadline-bounded local leg is doing right now,
// so the timeout diagnostic can say which step stalled instead of reporting a
// silent wedge. A caller that runs with no deadline passes nil; both methods
// are nil-safe.
type localReadPhase struct {
	mu    sync.Mutex
	phase string
}

// set records the leg's current phase.
func (p *localReadPhase) set(phase string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.phase = phase
	p.mu.Unlock()
}

// String returns the current phase, or "" when none was recorded.
func (p *localReadPhase) String() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.phase
}

// gatedWriter forwards writes to the writer it wraps until it is shut, then
// drops them. A deadline-bounded local leg writes through one gate per output
// stream, so the output of a healthy leg streams exactly as it does today,
// while an abandoned leg — one whose deadline already fired and whose
// diagnostic is on the terminal — can no longer interleave late output with
// the failure document that follows it.
type gatedWriter struct {
	mu   sync.Mutex
	w    io.Writer
	shut bool
}

func (g *gatedWriter) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.shut {
		return len(p), nil
	}
	return g.w.Write(p)
}

// close shuts the gate; every later write is dropped.
func (g *gatedWriter) close() {
	g.mu.Lock()
	g.shut = true
	g.mu.Unlock()
}

// runLocalReadWithDeadline runs a local read leg under localReadDeadline and
// turns an overrun into a loud failure instead of a silent wedge. The leg —
// every store read and the rendering of its result — runs on a goroutine
// through gated stdout and stderr (its phase updates reach the diagnostic
// through phase); on success the caller gets the leg's result and exit code
// unchanged, its output having already flowed through the open gates. When
// the deadline fires first, both gates are shut, the diagnostic and its hint
// are written to the caller's stderr, and the zero result with exit code 1 is
// returned — nothing reaches stdout, so a --json run() reports the standard
// command_failed document. A result that is already waiting when the deadline
// fires wins, so a leg that finished just in time never reports a spurious
// timeout. reason is the route the command fell back on (route=fallback
// reason=<reason>); an empty reason renders as "unknown". The abandoned
// goroutine is left to finish on its own; the leg's deadline checks keep it
// from starting further work, and afterAbandonedLocalRead reports when it is
// done.
func runLocalReadWithDeadline[T any](cmdName, reason string, stdout, stderr io.Writer, read func(ctx context.Context, phase *localReadPhase, stdout, stderr io.Writer) (T, int)) (T, int) {
	var zero T
	if reason == "" {
		reason = "unknown"
	}
	outGate := &gatedWriter{w: stdout}
	errGate := &gatedWriter{w: stderr}
	phase := &localReadPhase{}
	ctx, cancel := context.WithTimeout(context.Background(), localReadDeadline)
	defer cancel()
	abandoned := afterAbandonedLocalRead

	type readResult struct {
		value T
		code  int
	}
	done := make(chan readResult, 1)
	var timedOut atomic.Bool
	go func() {
		value, code := read(ctx, phase, outGate, errGate)
		done <- readResult{value: value, code: code}
		if timedOut.Load() && abandoned != nil {
			abandoned()
		}
	}()

	select {
	case r := <-done:
		return r.value, r.code
	case <-ctx.Done():
		// A result that landed while the deadline was firing wins.
		select {
		case r := <-done:
			return r.value, r.code
		default:
		}
		timedOut.Store(true)
		outGate.close()
		errGate.close()
		fmt.Fprintf(stderr, "gc %s: local store read timed out after %s while %s (route=fallback reason=%s)\n", //nolint:errcheck // best-effort stderr
			cmdName, localReadDeadline, phase, reason)
		fmt.Fprintln(stderr, `hint: the bead store did not answer; retry, run "gc doctor", or rerun with GC_DEBUG=1 for the route trace`) //nolint:errcheck // best-effort stderr
		return zero, 1
	}
}
