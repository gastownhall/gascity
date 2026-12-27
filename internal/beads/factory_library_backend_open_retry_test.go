package beads

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// gatewayRefusal is the shape a hosted gateway answers when its request slots
// for the project are taken: a 503 the library decodes into a ProblemError,
// wrapped the way the library-backend open wraps its getContext read.
func gatewayRefusal(status int, code string, retryAfter time.Duration) error {
	prob := &bdhttp.ProblemError{
		Op:         "getContext",
		ServerURL:  "https://beads.example.test",
		Status:     status,
		Code:       code,
		Detail:     "the request was not sent and nothing was performed",
		RetryAfter: retryAfter,
	}
	if status == http.StatusServiceUnavailable {
		prob.Err = bdhttp.ErrBusy
	}
	if status == http.StatusUnauthorized {
		prob.Err = bdhttp.ErrUnauthenticated
	}
	if status >= 400 && status < 500 && prob.Err == nil {
		prob.Err = bdhttp.ErrBadRequest
	}
	return fmt.Errorf("reading native issue prefix: %w", prob)
}

// libraryOpenRetryClock replaces the retry's clock, sleeper and jitter for one
// test: sleeps advance a fake clock instead of waiting, and are recorded.
type libraryOpenRetryClock struct {
	now    time.Time
	sleeps []time.Duration
}

func installLibraryOpenRetryClock(t *testing.T, jitter func(time.Duration) time.Duration) *libraryOpenRetryClock {
	t.Helper()
	clock := &libraryOpenRetryClock{now: time.Now()}
	oldSleep, oldNow, oldJitter := libraryOpenRetrySleep, libraryOpenRetryNow, libraryOpenRetryJitter
	t.Cleanup(func() {
		libraryOpenRetrySleep, libraryOpenRetryNow, libraryOpenRetryJitter = oldSleep, oldNow, oldJitter
	})
	libraryOpenRetryNow = func() time.Time { return clock.now }
	libraryOpenRetrySleep = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		clock.sleeps = append(clock.sleeps, d)
		clock.now = clock.now.Add(d)
		return nil
	}
	libraryOpenRetryJitter = jitter
	return clock
}

func noJitter(time.Duration) time.Duration { return 0 }

// maxJitter is the top of the jitter range [0, n).
func maxJitter(n time.Duration) time.Duration { return n - 1 }

// scriptedOpener answers the scripted errors in order, then the store.
func scriptedOpener(store Store, errs ...error) (func() (Store, error), *int) {
	calls := 0
	return func() (Store, error) {
		calls++
		if calls <= len(errs) && errs[calls-1] != nil {
			return nil, errs[calls-1]
		}
		return store, nil
	}, &calls
}

func bufferLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func openLibraryBackendScope(ctx context.Context, t *testing.T, logger *slog.Logger, open func() (Store, error)) (StoreOpenResult, error) {
	t.Helper()
	t.Setenv(nativeForceFallbackEnv, "")
	scope := libraryBackendScopeFixture(t)
	return OpenStoreAtForCity(ctx, StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: preflightMustNotRun(t),
		Logger:           logger,
		OpenBdStore: func() (Store, error) {
			t.Fatal("OpenBdStore called for a library extension backend")
			return nil, nil
		},
		OpenNativeStore: open,
	})
}

// Two gateway refusals, then the gateway admits the request: the open
// succeeds on the third attempt, and says so once.
func TestLibraryBackendOpenRetriesTransientRefusalUntilItSucceeds(t *testing.T) {
	clock := installLibraryOpenRetryClock(t, noJitter)
	native := NewMemStore()
	refusal := gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 0)
	open, calls := scriptedOpener(native, refusal, refusal)
	var logs bytes.Buffer

	result, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
	if err != nil {
		t.Fatalf("OpenStoreAtForCity() error = %v, want the third attempt's store", err)
	}
	if result.Store != native {
		t.Fatalf("Store = %T, want the native store", result.Store)
	}
	if *calls != 3 {
		t.Fatalf("opener calls = %d, want 3", *calls)
	}
	if want := []time.Duration{500 * time.Millisecond, time.Second}; fmt.Sprint(clock.sleeps) != fmt.Sprint(want) {
		t.Fatalf("backoff sleeps = %v, want %v", clock.sleeps, want)
	}
	if got := strings.Count(logs.String(), "\n"); got != 1 {
		t.Fatalf("log lines = %d, want exactly one for the open:\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "attempts=3") {
		t.Fatalf("log = %q, want it to name the 3 attempts", logs.String())
	}
}

// A refusal that never lifts: the open fails after the initial attempt and
// three retries, with every wait inside its jitter band and the whole inside
// the budget, and the error still carries the gateway's own answer.
func TestLibraryBackendOpenGivesUpOnPersistentTransientRefusalWithinBudget(t *testing.T) {
	clock := installLibraryOpenRetryClock(t, maxJitter)
	refusal := gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 0)
	open, calls := scriptedOpener(nil, refusal, refusal, refusal, refusal, refusal, refusal, refusal)
	var logs bytes.Buffer
	start := clock.now

	_, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
	if err == nil {
		t.Fatal("OpenStoreAtForCity() succeeded against a refusal that never lifts")
	}
	if *calls != 1+libraryOpenRetries {
		t.Fatalf("opener calls = %d, want %d", *calls, 1+libraryOpenRetries)
	}
	bands := [][2]time.Duration{{500 * time.Millisecond, time.Second}, {time.Second, 2 * time.Second}, {2 * time.Second, 4 * time.Second}}
	if len(clock.sleeps) != len(bands) {
		t.Fatalf("backoff sleeps = %v, want %d", clock.sleeps, len(bands))
	}
	for i, d := range clock.sleeps {
		if d < bands[i][0] || d >= bands[i][1] {
			t.Fatalf("sleep %d = %s, want in [%s, %s)", i, d, bands[i][0], bands[i][1])
		}
	}
	if elapsed := clock.now.Sub(start); elapsed > libraryOpenRetryBudget {
		t.Fatalf("retry slept %s, past the %s budget", elapsed, libraryOpenRetryBudget)
	}
	var prob *bdhttp.ProblemError
	if !errors.As(err, &prob) || prob.Status != http.StatusServiceUnavailable {
		t.Fatalf("error = %v, want it to wrap the gateway's 503", err)
	}
	if !strings.Contains(err.Error(), "4 attempts") {
		t.Fatalf("error = %q, want it to name the 4 attempts", err)
	}
	if got := strings.Count(logs.String(), "\n"); got != 1 {
		t.Fatalf("log lines = %d, want exactly one for the open:\n%s", got, logs.String())
	}
}

// A Retry-After the gateway names is a floor on the wait, capped so a hostile
// or confused hint cannot stall the open.
func TestLibraryBackendOpenHonoursCappedRetryAfter(t *testing.T) {
	clock := installLibraryOpenRetryClock(t, noJitter)
	open, calls := scriptedOpener(NewMemStore(),
		gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 3*time.Second),
		gatewayRefusal(http.StatusServiceUnavailable, "unavailable", time.Minute))

	if _, err := openLibraryBackendScope(context.Background(), t, nil, open); err != nil {
		t.Fatalf("OpenStoreAtForCity() error = %v", err)
	}
	if *calls != 3 {
		t.Fatalf("opener calls = %d, want 3", *calls)
	}
	if want := []time.Duration{3 * time.Second, libraryOpenMaxRetryAfter}; fmt.Sprint(clock.sleeps) != fmt.Sprint(want) {
		t.Fatalf("backoff sleeps = %v, want %v", clock.sleeps, want)
	}
}

// A refusal that says the request itself is wrong, or the caller is not
// allowed, earns the same answer again: one call, no wait.
func TestLibraryBackendOpenDoesNotRetryRefusalsThatAreNotTransient(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{http.StatusBadRequest, "invalid_argument"},
		{http.StatusUnauthorized, "unauthenticated"},
		{http.StatusForbidden, "forbidden"},
		{http.StatusNotFound, "not_found"},
		{http.StatusConflict, "conflict"},
		{http.StatusUnprocessableEntity, "unprocessable"},
		{http.StatusTooManyRequests, "rate_limited"},
		{http.StatusInternalServerError, "internal"},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			clock := installLibraryOpenRetryClock(t, noJitter)
			open, calls := scriptedOpener(NewMemStore(), gatewayRefusal(tc.status, tc.code, time.Second))
			var logs bytes.Buffer

			_, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
			if err == nil {
				t.Fatal("OpenStoreAtForCity() succeeded; the opener refused")
			}
			if *calls != 1 {
				t.Fatalf("opener calls = %d, want 1", *calls)
			}
			if len(clock.sleeps) != 0 {
				t.Fatalf("backoff sleeps = %v, want none", clock.sleeps)
			}
			if logs.Len() != 0 {
				t.Fatalf("an unretried failure logged %q; the error is the report", logs.String())
			}
		})
	}
}

// The caller giving up ends the retry at once, mid-wait, with the caller's
// own reason.
func TestLibraryBackendOpenStopsWhenCallerCancelsMidBackoff(t *testing.T) {
	installLibraryOpenRetryClock(t, noJitter)
	waiting := make(chan struct{})
	libraryOpenRetrySleep = func(ctx context.Context, _ time.Duration) error {
		close(waiting)
		// A backoff far longer than the test: only the cancel can end it.
		return sleepContext(ctx, time.Hour)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-waiting
		cancel()
	}()
	refusal := gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 0)
	open, calls := scriptedOpener(NewMemStore(), refusal, refusal)

	done := make(chan error, 1)
	go func() {
		_, err := openLibraryBackendScope(ctx, t, nil, open)
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("open did not return after the caller canceled mid-backoff")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if *calls != 1 {
		t.Fatalf("opener calls = %d, want 1 (no attempt after the cancel)", *calls)
	}
}

// A retry is not started when its wait would run past the caller's deadline.
func TestLibraryBackendOpenStopsRetryingBeforeCallerDeadline(t *testing.T) {
	clock := installLibraryOpenRetryClock(t, maxJitter)
	ctx, cancel := context.WithDeadline(context.Background(), clock.now.Add(5*time.Second))
	defer cancel()
	refusal := gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 0)
	open, calls := scriptedOpener(nil, refusal, refusal, refusal, refusal)

	_, err := openLibraryBackendScope(ctx, t, nil, open)
	if err == nil {
		t.Fatal("OpenStoreAtForCity() succeeded against a refusal that never lifts")
	}
	// Waits just under 1s and 2s fit the 5s deadline; one just under 4s more does not.
	if *calls != 3 {
		t.Fatalf("opener calls = %d, want 3; sleeps %v", *calls, clock.sleeps)
	}
	var prob *bdhttp.ProblemError
	if !errors.As(err, &prob) {
		t.Fatalf("error = %v, want the gateway's answer, not a deadline", err)
	}
}

// A local Dolt scope's native open is never retried, whatever it answered:
// its failure keeps routing to the bd front door at once.
func TestLocalNativeOpenIsNotRetriedOnTransientRefusal(t *testing.T) {
	clock := installLibraryOpenRetryClock(t, noJitter)
	t.Setenv(nativeForceFallbackEnv, "")
	scope := "/city"
	fallback := NewMemStore()
	open, calls := scriptedOpener(NewMemStore(), gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 0))

	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: factoryPreflightChecker(scope, factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server"}),
		OpenBdStore:      func() (Store, error) { return fallback, nil },
		OpenNativeStore:  open,
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity() error = %v", err)
	}
	if result.Store != fallback {
		t.Fatalf("Store = %T, want the bd fallback", result.Store)
	}
	if *calls != 1 || len(clock.sleeps) != 0 {
		t.Fatalf("opener calls = %d, sleeps = %v; want 1 call and no wait", *calls, clock.sleeps)
	}
}
