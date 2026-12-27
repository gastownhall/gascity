package beads

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	bdhttp "github.com/steveyegge/beads/backend/http"
)

// The bounded retry of a library-extension (http) backend open that the
// server or a gateway in front of it turned away for now.
//
// The open reads the workspace context first. A hosted gateway whose request
// slots for the project are taken answers that read 503 without forwarding it,
// and when the 503 outlasts the library's own short read retry the open fails,
// so a one-shot command exits 1 and the order dispatcher skips the order for
// the tick. One more round here, spread out further than the library's, gives
// a briefly saturated gateway room to drain without the caller seeing it.
//
// The numbers: three retries waiting 0.5-1s, 1-2s and 2-4s (an exponential
// base plus up to as much again of jitter, so a fleet of processes refused in
// the same instant does not come back in the same instant), at most 7s of
// waiting when the server names no Retry-After. A Retry-After is a floor on
// the wait, capped at libraryOpenMaxRetryAfter. No retry starts whose wait
// would end past libraryOpenRetryBudget from the first attempt or past the
// caller's deadline; each attempt also carries the library's own retry, so
// the budget, not the attempt count, is what bounds a slow open.
const (
	libraryOpenRetries        = 3
	libraryOpenBaseBackoff    = 500 * time.Millisecond
	libraryOpenMaxRetryAfter  = 4 * time.Second
	libraryOpenRetryBudget    = 15 * time.Second
	libraryOpenRetryLogPrefix = "beads library-backend open"
)

// Test hooks: the retry's sleeper, clock and jitter source.
var (
	libraryOpenRetrySleep  = sleepContext
	libraryOpenRetryNow    = time.Now
	libraryOpenRetryJitter = func(n time.Duration) time.Duration {
		if n <= 0 {
			return 0
		}
		return rand.N(n) // #nosec G404 -- retry jitter, not a secret
	}
)

// sleepContext waits for d or until ctx is done, whichever is first.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// transientLibraryOpenRefusal reports whether err is a refusal the library
// classifies as "come back later": a server-class (5xx) ProblemError whose
// Retryable says so, which is the 503 family (unavailable, busy,
// db_unavailable) a gateway or bd serve answers without performing the
// request. A 4xx (including 429), any other 5xx, a transport failure, and the
// caller's own cancellation or deadline are not.
func transientLibraryOpenRefusal(err error) (*bdhttp.ProblemError, bool) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, false
	}
	var prob *bdhttp.ProblemError
	if !errors.As(err, &prob) || prob.Status < 500 || !prob.Retryable() {
		return nil, false
	}
	return prob, true
}

// libraryOpenRetryWait is the wait before retry number retry (0 for the
// first): the exponential base, raised to the server's capped Retry-After,
// plus jitter in [0, base).
func libraryOpenRetryWait(prob *bdhttp.ProblemError, retry int) time.Duration {
	backoff := libraryOpenBaseBackoff << retry
	wait := max(backoff, min(prob.RetryAfter, libraryOpenMaxRetryAfter))
	return wait + libraryOpenRetryJitter(backoff)
}

// openLibraryExtensionNative opens the scope's native store, retrying a
// transient refusal (transientLibraryOpenRefusal) within the bounds above. It
// returns the number of attempts made, and logs once, when there was more
// than one, how the open ended.
func (opts StoreOpenOptions) openLibraryExtensionNative(ctx context.Context, backend string) (Store, int, error) {
	start := libraryOpenRetryNow()
	for attempt := 1; ; attempt++ {
		store, err := opts.openNativeStore(ctx)
		if err == nil {
			if attempt > 1 {
				opts.logLibraryOpenRetry(slog.LevelInfo, "recovered from a transient refusal", backend, attempt, start, nil)
			}
			return store, attempt, nil
		}
		prob, transient := transientLibraryOpenRefusal(err)
		if !transient || ctx.Err() != nil {
			if attempt > 1 {
				opts.logLibraryOpenRetry(slog.LevelWarn, "failed after retrying a transient refusal", backend, attempt, start, err)
			}
			return nil, attempt, err
		}
		if attempt > libraryOpenRetries {
			opts.logLibraryOpenRetry(slog.LevelWarn, "gave up on a transient refusal: retries exhausted", backend, attempt, start, err)
			return nil, attempt, err
		}
		wait := libraryOpenRetryWait(prob, attempt-1)
		resume := libraryOpenRetryNow().Add(wait)
		if resume.Sub(start) > libraryOpenRetryBudget {
			opts.logLibraryOpenRetry(slog.LevelWarn, "gave up on a transient refusal: retry budget spent", backend, attempt, start, err)
			return nil, attempt, err
		}
		if deadline, ok := ctx.Deadline(); ok && !resume.Before(deadline) {
			opts.logLibraryOpenRetry(slog.LevelWarn, "gave up on a transient refusal: caller deadline", backend, attempt, start, err)
			return nil, attempt, err
		}
		if sleepErr := libraryOpenRetrySleep(ctx, wait); sleepErr != nil {
			opts.logLibraryOpenRetry(slog.LevelWarn, "stopped retrying a transient refusal: caller canceled", backend, attempt, start, err)
			return nil, attempt, fmt.Errorf("%w while waiting to retry: %w", sleepErr, err)
		}
	}
}

func (opts StoreOpenOptions) logLibraryOpenRetry(level slog.Level, outcome, backend string, attempts int, start time.Time, err error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	args := []any{
		slog.String("backend", backend),
		slog.String("scope", opts.ScopeRoot),
		slog.Int("attempts", attempts),
		slog.Duration("elapsed", libraryOpenRetryNow().Sub(start).Round(time.Millisecond)),
	}
	if err != nil {
		args = append(args, slog.String("error", err.Error()))
	}
	logger.Log(context.Background(), level, libraryOpenRetryLogPrefix+" "+outcome, args...)
}
