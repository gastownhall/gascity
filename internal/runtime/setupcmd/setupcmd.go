// Package setupcmd runs one host-side session lifecycle shell command
// (pre_start, session_setup, session_setup_script, session_live) — "in gc's
// process via sh -c", per the Config field contracts — under a bounded,
// cooperatively canceled budget.
//
// It lives beside, not in, the root runtime package because it depends on
// internal/execgrace and internal/execenv, and the root package is held to
// standard-library imports (RUNTIME-INV-001).
package setupcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/execgrace"
	"github.com/gastownhall/gascity/internal/runtime"
)

const (
	// outputLimit bounds the captured output tail folded into a failure.
	outputLimit = 4096
	// waitDelay force-closes the capture pipe shortly after the command exits
	// (or the fixed deadline fires), so a command that daemonizes a child
	// holding inherited stdio cannot hang the wait; it is also the TERM-to-KILL
	// grace under the fixed deadline.
	waitDelay = 2 * time.Second
	// cancelGrace is the TERM-to-KILL rollback-trap budget under the
	// activity-aware budget.
	cancelGrace = 10 * time.Second
)

// Timeouts holds a provider's latest accepted setup budget. The zero value
// leaves the provider's construction defaults in effect.
type Timeouts struct {
	current atomic.Pointer[budget]
}

type budget struct{ timeout, maximum time.Duration }

// Store publishes both deadlines as one immutable snapshot.
func (t *Timeouts) Store(timeout, maximum time.Duration) {
	t.current.Store(&budget{timeout, maximum})
}

// Pin carries the same budget through provisioning, launch and setup, even
// when a relaunch falls back to Start. Key by provider to isolate nested calls.
func (t *Timeouts) Pin(ctx context.Context) context.Context {
	if _, ok := ctx.Value(t).(*budget); ok {
		return ctx
	}
	return context.WithValue(ctx, t, t.current.Load())
}

// Options applies the start's pinned budget, or the latest for a standalone command.
func (t *Timeouts) Options(ctx context.Context, defaults Options) Options {
	b, ok := ctx.Value(t).(*budget)
	if !ok {
		b = t.current.Load()
	}
	if b != nil {
		defaults.Timeout, defaults.MaxTimeout = b.timeout, b.maximum
	}
	return defaults
}

// Options is the budget and working-directory policy for one [Run].
type Options struct {
	// Timeout must be positive. With MaxTimeout unset it is a fixed
	// wall-clock deadline ([session] setup_timeout); with MaxTimeout set it
	// bounds output silence instead.
	Timeout time.Duration
	// MaxTimeout, when positive, switches to the activity-aware budget: the
	// command fails after Timeout without output, or after MaxTimeout in
	// total ([session] setup_max_timeout).
	MaxTimeout time.Duration
	// FallbackDir is the working directory when env["GC_DIR"] is set but does
	// not exist yet — a pre_start often creates it. Empty leaves the command
	// in the caller's working directory.
	FallbackDir string
	// Clock is the activity-aware budget's time source; nil means the real
	// clock. Tests inject one to drive the idle window deterministically. The
	// fixed deadline always runs on real time.
	Clock execgrace.Clock
}

// Run executes command through [runtime.ShellCommandContext] under opts' budget.
// A command refused by [runtime.ShellCommandUnavailable] starts nothing. The command's
// environment is the process environment ([execenv.Environ]) overlaid with env
// (last wins); its working directory is env["GC_DIR"] when that exists, else
// opts.FallbackDir.
//
// On budget expiry the command's process group receives SIGTERM, so shell
// rollback traps run, and is force-killed after a grace ([execgrace.Apply]).
// The returned error then wraps the budget's [context.Cause]:
// [context.DeadlineExceeded] for the fixed deadline, [execgrace.ErrIdle] or
// [execgrace.ErrCeiling] for the activity-aware one.
//
// A failure carries the last bytes of the command's combined stdout and
// stderr, scrubbed of [runtime.SetupCommandSecrets] before being cut, because
// the error is durable (logs, event bus, bead notes) and a `set -x` trace or a
// failing curl echoes credentials back. A command that exits 0 while a
// daemonized child still holds its stdio succeeds.
func Run(ctx context.Context, command string, env map[string]string, opts Options) error {
	if opts.Timeout <= 0 {
		return fmt.Errorf("setup command timeout must be positive, got %v", opts.Timeout)
	}
	if reason := runtime.ShellCommandUnavailable(command); reason != "" {
		return fmt.Errorf("setup command refused: %s", reason)
	}
	// Read the base env before arming the deadline, so the read is not the
	// command's. During a process-env projection it is the environment as the
	// projection found it.
	baseEnv := execenv.Environ()
	idle, grace := time.Duration(0), waitDelay
	if opts.MaxTimeout > 0 {
		idle, grace = opts.Timeout, cancelGrace
	}
	mon := execgrace.NewMonitorWithClock(ctx, idle, opts.MaxTimeout, opts.Clock)
	defer mon.Stop()
	runCtx := mon.Context()
	if !mon.Enabled() {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	c, err := runtime.ShellCommandContext(runCtx, command)
	if err != nil {
		return err
	}
	c.Dir = workDir(env, opts.FallbackDir)
	c.Env = baseEnv
	for k, v := range env {
		c.Env = append(c.Env, k+"="+v)
	}
	out := newOutputTail(outputLimit)
	w := mon.Writer(out)
	c.Stdout, c.Stderr = w, w
	execgrace.Apply(c, grace)
	if err := c.Run(); err != nil {
		// ErrWaitDelay means the command itself exited successfully and only
		// the force-closed pipe ended the wait.
		if errors.Is(err, exec.ErrWaitDelay) {
			return nil
		}
		if runCtx.Err() != nil {
			if cause := context.Cause(runCtx); cause != nil {
				err = fmt.Errorf("%w: %w", cause, err)
			}
		}
		if tail := out.render(runtime.SetupCommandSecrets(env)); tail != "" {
			return fmt.Errorf("%w: %s", err, tail)
		}
		return err
	}
	return nil
}

// workDir resolves the command's working directory: GC_DIR when it exists,
// else fallback. The empty string means the caller's working directory.
func workDir(env map[string]string, fallback string) string {
	dir := strings.TrimSpace(env["GC_DIR"])
	if dir == "" {
		return ""
	}
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	return fallback
}

// outputTail is a bounded io.Writer over a command's output. It retains
// [runtime.OutputTailRetention] bytes rather than limit so redaction runs on
// whole values before the reported window is cut out of them. Once it has
// discarded output, what it retains can begin inside a credential, so render
// strips that first ([runtime.TrimDecapitatedSecret]).
type outputTail struct {
	limit   int
	retain  int
	written int
	buf     []byte
}

func newOutputTail(limit int) *outputTail {
	return &outputTail{limit: limit, retain: runtime.OutputTailRetention(limit)}
}

func (b *outputTail) Write(p []byte) (int, error) {
	b.written += len(p)
	if len(p) >= b.retain {
		b.buf = append(b.buf[:0], p[len(p)-b.retain:]...)
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.retain {
		copy(b.buf, b.buf[len(b.buf)-b.retain:])
		b.buf = b.buf[:b.retain]
	}
	return len(p), nil
}

// render returns the last limit bytes with secrets scrubbed, trimmed.
func (b *outputTail) render(secrets []string) string {
	text := string(b.buf)
	if b.written > len(b.buf) {
		text = runtime.TrimDecapitatedSecret(text, secrets)
	}
	text, _ = runtime.RedactSecretsTail(text, b.limit, secrets)
	return strings.TrimSpace(text)
}
