package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/fsys"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// The retry of a library-extension (http) backend open that the server, or a
// gateway in front of it, turned away for now.
//
// The open reads the workspace context first. A hosted gateway whose request
// slots for the project are taken answers that read 503 without forwarding it,
// and when the 503 outlasts the library's own short read retry the open fails,
// so a one-shot command exits 1 and the order dispatcher skips the order for
// the tick. gc makes ONE more attempt, after the library's sub-second waits
// are over, and only when that attempt can finish in time:
//
//   - The wait is 1-2s (a 1s base plus jitter in [0, 1s), so a fleet refused in
//     the same instant does not come back in the same instant), or the
//     server's Retry-After when that is longer. A Retry-After is never cut
//     short: coming back early only earns the same answer, so when the wait it
//     asks for does not fit, gc gives up instead.
//   - The attempt must fit: the time already spent, plus the wait, plus as long
//     again as the first attempt took, must end inside libraryOpenRetryBudget,
//     the caller's context deadline, and the process deadline a parent handed
//     down in StoreOpenDeadlineEnv (gc hook run, a condition check), less a
//     reserve for the work the command still has to do after the open.
//   - The process gates it (libraryOpenRetryGate): at most
//     libraryOpenRetryMaxInFlight extra attempts run at once in the process,
//     and once an extra attempt was refused again, opens of that store make
//     none until libraryOpenRetryCooldown has passed. So a burst of opens
//     against an overloaded store adds at most a few requests, not one per
//     open.
const (
	libraryOpenBaseBackoff = time.Second
	libraryOpenRetryBudget = 15 * time.Second
	// libraryOpenDeadlineReserveMax caps the time kept back from a process
	// deadline for the command's own work after the open: a third of the time
	// the process was given, at most this.
	libraryOpenDeadlineReserveMax = 3 * time.Second
	libraryOpenRetryLogPrefix     = "beads library-backend open"
)

// StoreOpenDeadlineEnv names the absolute time (RFC 3339, UTC) by which a
// process must have finished: a parent that kills or discards a child at a
// deadline (gc hook run, an order's condition check) sets it, so a store open
// in the child makes no extra attempt it could not finish in time. A value
// that does not parse, or has passed, leaves no time for one.
const StoreOpenDeadlineEnv = "GC_STORE_OPEN_DEADLINE"

// StoreOpenDeadlineEnvEntry renders deadline as a KEY=VALUE environment entry
// for StoreOpenDeadlineEnv.
func StoreOpenDeadlineEnvEntry(deadline time.Time) string {
	return StoreOpenDeadlineEnv + "=" + deadline.UTC().Format(time.RFC3339Nano)
}

// The process-wide knobs, variables so a test can set them.
var (
	// libraryOpenRetryMaxInFlight caps the extra attempts running at once in
	// this process, across every store.
	libraryOpenRetryMaxInFlight = 1
	// libraryOpenRetryCooldown is how long opens of a store make no extra
	// attempt after one was refused again.
	libraryOpenRetryCooldown = 30 * time.Second
	libraryOpenRetryGate     = &libraryOpenRetryGateState{}
)

// Test hooks: the retry's sleeper, clock, jitter source and process start.
var (
	libraryOpenRetrySleep  = sleepContext
	libraryOpenRetryNow    = time.Now
	libraryOpenRetryJitter = func(n time.Duration) time.Duration {
		if n <= 0 {
			return 0
		}
		return rand.N(n) // #nosec G404 -- retry jitter, not a secret
	}
	libraryOpenProcessStart = time.Now()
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

// libraryOpenRetryGateState is the process's memory of library-backend open
// retries: how many extra attempts are running, and which stores are cooling
// down after an extra attempt was refused again. The zero value is ready.
type libraryOpenRetryGateState struct {
	mu       sync.Mutex
	inFlight int
	cooldown map[string]time.Time
}

// reserve claims an extra attempt for the store keyed key at now. It returns a
// release func, or the reason no attempt may be made.
func (g *libraryOpenRetryGateState) reserve(key string, now time.Time) (func(), string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if until, ok := g.cooldown[key]; ok && now.Before(until) {
		return nil, fmt.Sprintf("a retry of this store was refused again recently; retries resume in %s", until.Sub(now).Round(time.Second))
	}
	if g.inFlight >= libraryOpenRetryMaxInFlight {
		return nil, "another store open in this process is already retrying"
	}
	g.inFlight++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			g.inFlight--
			g.mu.Unlock()
		})
	}, ""
}

// refusedAgain starts the store's cooldown at now.
func (g *libraryOpenRetryGateState) refusedAgain(key string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cooldown == nil {
		g.cooldown = make(map[string]time.Time)
	}
	g.cooldown[key] = now.Add(libraryOpenRetryCooldown)
}

// coolingDown reports whether any store is cooling down at now, so a
// first-try success pays for no key lookup in the common case. It prunes the
// cooldowns that have ended, so a store that refused once does not cost every
// later open a key lookup.
func (g *libraryOpenRetryGateState) coolingDown(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, until := range g.cooldown {
		if !now.Before(until) {
			delete(g.cooldown, key)
		}
	}
	return len(g.cooldown) > 0
}

// opened ends the store's cooldown: it answered.
func (g *libraryOpenRetryGateState) opened(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.cooldown, key)
}

// libraryOpenRetryKey names the store a scope opens for the gate: the server
// URL and project its http_target.json names, which is what a gateway's
// per-project slots count, so scopes on one project share one memory. A scope
// without a readable target is keyed by its own root.
func libraryOpenRetryKey(scopeRoot string) string {
	data, err := fsys.OSFS{}.ReadFile(filepath.Join(scopeRoot, ".beads", "http_target.json"))
	if err == nil {
		var target struct {
			URL       string `json:"url"`
			ProjectID string `json:"expect_project_id"`
		}
		if json.Unmarshal(data, &target) == nil && strings.TrimSpace(target.URL) != "" {
			return strings.TrimSpace(target.URL) + "#" + strings.TrimSpace(target.ProjectID)
		}
	}
	return "scope:" + filepath.Clean(scopeRoot)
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

// libraryOpenRetryWait is the wait before the extra attempt: the base plus
// jitter in [0, base), or the server's Retry-After when that is longer.
func libraryOpenRetryWait(prob *bdhttp.ProblemError) time.Duration {
	return max(libraryOpenBaseBackoff+libraryOpenRetryJitter(libraryOpenBaseBackoff), prob.RetryAfter)
}

// processOpenDeadline is the deadline StoreOpenDeadlineEnv hands this process,
// less the reserve for its work after the open. ok is false without one. A
// value that does not parse leaves no time.
func processOpenDeadline(now time.Time) (time.Time, bool) {
	raw := strings.TrimSpace(os.Getenv(StoreOpenDeadlineEnv))
	if raw == "" {
		return time.Time{}, false
	}
	deadline, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return now, true
	}
	reserve := min(libraryOpenDeadlineReserveMax, deadline.Sub(libraryOpenProcessStart)/3)
	return deadline.Add(-max(reserve, 0)), true
}

// openLibraryExtensionNative opens the scope's native store, making one extra
// attempt after a transient refusal (transientLibraryOpenRefusal) when it fits
// and the process gate allows it. note, when set, says for the error what
// became of the retry. It logs once when it made the extra attempt.
func (opts StoreOpenOptions) openLibraryExtensionNative(ctx context.Context, backend string) (store Store, note string, err error) {
	start := libraryOpenRetryNow()
	store, err = opts.openNativeStore(ctx)
	if err == nil {
		if libraryOpenRetryGate.coolingDown(libraryOpenRetryNow()) {
			libraryOpenRetryGate.opened(libraryOpenRetryKey(opts.ScopeRoot))
		}
		return store, "", nil
	}
	prob, transient := transientLibraryOpenRefusal(err)
	if !transient || ctx.Err() != nil {
		return nil, "", err
	}
	now := libraryOpenRetryNow()
	attempt := now.Sub(start)
	wait := libraryOpenRetryWait(prob)
	end := now.Add(wait + attempt)
	retry := fmt.Sprintf("a retry after %s", wait.Round(time.Millisecond))
	if prob.RetryAfter > 0 {
		retry += fmt.Sprintf(" (the server's Retry-After is %s)", prob.RetryAfter)
	}
	if end.Sub(start) > libraryOpenRetryBudget {
		return nil, fmt.Sprintf("not retried: %s would end past the %s open budget", retry, libraryOpenRetryBudget), err
	}
	if deadline, ok := ctx.Deadline(); ok && end.After(deadline) {
		return nil, fmt.Sprintf("not retried: %s would end past the caller's deadline", retry), err
	}
	if deadline, ok := processOpenDeadline(now); ok && end.After(deadline) {
		return nil, fmt.Sprintf("not retried: %s would end past this process's deadline", retry), err
	}
	key := libraryOpenRetryKey(opts.ScopeRoot)
	release, refusal := libraryOpenRetryGate.reserve(key, now)
	if refusal != "" {
		return nil, "not retried: " + refusal, err
	}
	defer release()
	if sleepErr := libraryOpenRetrySleep(ctx, wait); sleepErr != nil {
		opts.logLibraryOpenRetry(slog.LevelWarn, "stopped waiting to retry a transient refusal: caller is done", backend, start, err)
		return nil, "", fmt.Errorf("%w while waiting to retry: %w", sleepErr, err)
	}
	store, retryErr := opts.openNativeStore(ctx)
	if retryErr == nil {
		libraryOpenRetryGate.opened(key)
		opts.logLibraryOpenRetry(slog.LevelInfo, "recovered from a transient refusal on its retry", backend, start, nil)
		return store, "", nil
	}
	if _, again := transientLibraryOpenRefusal(retryErr); again {
		libraryOpenRetryGate.refusedAgain(key, libraryOpenRetryNow())
	}
	opts.logLibraryOpenRetry(slog.LevelWarn, "failed on its retry after a transient refusal", backend, start, retryErr)
	return nil, "retried once", retryErr
}

func (opts StoreOpenOptions) logLibraryOpenRetry(level slog.Level, outcome, backend string, start time.Time, err error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	args := []any{
		slog.String("backend", backend),
		slog.String("scope", opts.ScopeRoot),
		slog.Duration("elapsed", libraryOpenRetryNow().Sub(start).Round(time.Millisecond)),
	}
	if err != nil {
		args = append(args, slog.String("error", err.Error()))
	}
	logger.Log(context.Background(), level, libraryOpenRetryLogPrefix+" "+outcome, args...)
}
