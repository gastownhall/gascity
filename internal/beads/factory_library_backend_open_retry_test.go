package beads

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/nudgepoller"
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
	switch {
	case status == http.StatusServiceUnavailable:
		prob.Err = bdhttp.ErrBusy
	case status == http.StatusUnauthorized:
		prob.Err = bdhttp.ErrUnauthenticated
	case status >= 400 && status < 500:
		prob.Err = bdhttp.ErrBadRequest
	default:
		prob.Err = bdhttp.ErrServerFault
	}
	return fmt.Errorf("reading native issue prefix: %w", prob)
}

func unavailable() error { return gatewayRefusal(http.StatusServiceUnavailable, "unavailable", 0) }

// retryClock replaces the retry's clock and sleeper for one test: time moves
// only when an attempt or a sleep moves it, and sleeps are recorded.
type retryClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *retryClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *retryClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *retryClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}

func (c *retryClock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

// installRetryClock installs a fake clock, sleeper and jitter, a fresh process
// gate at its defaults, a process start at the clock's now, and no inherited
// process deadline.
func installRetryClock(t *testing.T, jitter func(time.Duration) time.Duration) *retryClock {
	t.Helper()
	clock := &retryClock{now: time.Now()}
	oldSleep, oldNow, oldJitter, oldStart := libraryOpenRetrySleep, libraryOpenRetryNow, libraryOpenRetryJitter, libraryOpenProcessStart
	oldGate, oldCap, oldCooldown := libraryOpenRetryGate, libraryOpenRetryMaxInFlight, libraryOpenRetryCooldown
	t.Cleanup(func() {
		libraryOpenRetrySleep, libraryOpenRetryNow, libraryOpenRetryJitter, libraryOpenProcessStart = oldSleep, oldNow, oldJitter, oldStart
		libraryOpenRetryGate, libraryOpenRetryMaxInFlight, libraryOpenRetryCooldown = oldGate, oldCap, oldCooldown
	})
	libraryOpenRetryNow = clock.Now
	libraryOpenRetrySleep = clock.sleep
	libraryOpenRetryJitter = jitter
	libraryOpenProcessStart = clock.Now()
	libraryOpenRetryGate = &libraryOpenRetryGateState{}
	t.Setenv(StoreOpenDeadlineEnv, "")
	t.Setenv(nativeForceFallbackEnv, "")
	return clock
}

func noJitter(time.Duration) time.Duration { return 0 }

// maxJitter is the top of the jitter range [0, n).
func maxJitter(n time.Duration) time.Duration { return n - 1 }

// scriptedOpener answers the scripted errors in order, then the store. Each
// call takes attempt on the clock: a realistic open under load spends seconds
// in the library's own retry before it answers.
func scriptedOpener(clock *retryClock, attempt time.Duration, store Store, errs ...error) (func() (Store, error), func() int) {
	var mu sync.Mutex
	calls := 0
	open := func() (Store, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		clock.Advance(attempt)
		if n <= len(errs) && errs[n-1] != nil {
			return nil, errs[n-1]
		}
		return store, nil
	}
	return open, func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
}

func bufferLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// syncBuffer is a bytes.Buffer safe for a logger shared across goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// libraryBackendScopeAt writes a library-backend scope whose target names url
// and project proj-1.
func libraryBackendScopeAt(t *testing.T, url string) string {
	t.Helper()
	return libraryBackendScopeFor(t, url, "proj-1")
}

// libraryBackendScopeFor writes a library-backend scope whose target names url
// and project.
func libraryBackendScopeFor(t *testing.T, url, project string) string {
	t.Helper()
	scope := libraryBackendScopeFixture(t)
	target := fmt.Sprintf(`{"url":%q,"expect_project_id":%q,"api":"v0"}`, url, project)
	if err := os.WriteFile(filepath.Join(scope, ".beads", "http_target.json"), []byte(target), 0o644); err != nil {
		t.Fatal(err)
	}
	return scope
}

func openScope(ctx context.Context, t *testing.T, scope string, logger *slog.Logger, open func() (Store, error)) (StoreOpenResult, error) {
	t.Helper()
	return OpenStoreAtForCity(ctx, StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: preflightMustNotRun(t),
		Logger:           logger,
		OpenBdStore: func() (Store, error) {
			t.Error("OpenBdStore called for a library extension backend")
			return nil, nil
		},
		OpenNativeStore: open,
	})
}

func openLibraryBackendScope(ctx context.Context, t *testing.T, logger *slog.Logger, open func() (Store, error)) (StoreOpenResult, error) {
	t.Helper()
	return openScope(ctx, t, libraryBackendScopeFixture(t), logger, open)
}

func logLines(s string) int { return strings.Count(s, "\n") }

// A first-try success costs nothing: no wait, no log.
func TestLibraryBackendOpenFirstTrySuccessIsUntouched(t *testing.T) {
	clock := installRetryClock(t, noJitter)
	native := NewMemStore()
	open, calls := scriptedOpener(clock, time.Second, native)
	var logs bytes.Buffer

	result, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
	if err != nil || result.Store != native {
		t.Fatalf("OpenStoreAtForCity() = %v, %v; want the native store", result.Store, err)
	}
	if calls() != 1 || len(clock.Sleeps()) != 0 || logs.Len() != 0 {
		t.Fatalf("calls = %d, sleeps = %v, logs = %q; want 1 call, no wait, no log", calls(), clock.Sleeps(), logs.String())
	}
}

// One gateway refusal, then the gateway admits the request: the open succeeds
// on its one extra attempt, after the base wait, and says so once.
func TestLibraryBackendOpenRetriesTransientRefusalOnce(t *testing.T) {
	clock := installRetryClock(t, noJitter)
	native := NewMemStore()
	open, calls := scriptedOpener(clock, time.Second, native, unavailable())
	var logs bytes.Buffer

	result, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
	if err != nil {
		t.Fatalf("OpenStoreAtForCity() error = %v, want the retry's store", err)
	}
	if result.Store != native {
		t.Fatalf("Store = %T, want the native store", result.Store)
	}
	if calls() != 2 {
		t.Fatalf("opener calls = %d, want 2", calls())
	}
	if want := []time.Duration{time.Second}; fmt.Sprint(clock.Sleeps()) != fmt.Sprint(want) {
		t.Fatalf("backoff sleeps = %v, want %v", clock.Sleeps(), want)
	}
	if logLines(logs.String()) != 1 || !strings.Contains(logs.String(), "level=INFO") || !strings.Contains(logs.String(), "recovered") {
		t.Fatalf("log = %q, want exactly one INFO line saying the open recovered", logs.String())
	}
}

// A refusal that does not lift: gc makes exactly one extra attempt, never a
// second, and the error still carries the gateway's own answer.
func TestLibraryBackendOpenMakesAtMostOneExtraAttempt(t *testing.T) {
	clock := installRetryClock(t, maxJitter)
	open, calls := scriptedOpener(clock, time.Second, nil, unavailable(), unavailable(), unavailable(), unavailable())
	var logs bytes.Buffer

	_, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
	if err == nil {
		t.Fatal("OpenStoreAtForCity() succeeded against a refusal that never lifts")
	}
	if calls() != 2 {
		t.Fatalf("opener calls = %d, want 2", calls())
	}
	var prob *bdhttp.ProblemError
	if !errors.As(err, &prob) || prob.Status != http.StatusServiceUnavailable {
		t.Fatalf("error = %v, want it to wrap the gateway's 503", err)
	}
	if !strings.Contains(err.Error(), "(retried once)") {
		t.Fatalf("error = %q, want it to say it retried once", err)
	}
	if logLines(logs.String()) != 1 || !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("log = %q, want exactly one WARN line for the open", logs.String())
	}
}

// The extra attempt is made only when the time already spent, the wait, and
// as long again as the first attempt took fit the 15s budget. An attempt that
// spent 10s in the library's own retry leaves no room.
func TestLibraryBackendOpenRetriesOnlyWhenTheAttemptFitsTheBudget(t *testing.T) {
	for _, tc := range []struct {
		attempt   time.Duration
		wantCalls int
	}{
		{attempt: 7 * time.Second, wantCalls: 2}, // 7 + 1 + 7 = 15: fits exactly
		{attempt: 7*time.Second + time.Millisecond, wantCalls: 1},
		{attempt: 10 * time.Second, wantCalls: 1},
	} {
		t.Run(tc.attempt.String(), func(t *testing.T) {
			clock := installRetryClock(t, noJitter)
			open, calls := scriptedOpener(clock, tc.attempt, NewMemStore(), unavailable())

			_, err := openLibraryBackendScope(context.Background(), t, nil, open)
			if calls() != tc.wantCalls {
				t.Fatalf("opener calls = %d, want %d (err %v)", calls(), tc.wantCalls, err)
			}
			if tc.wantCalls == 1 && (err == nil || !strings.Contains(err.Error(), "past the 15s open budget")) {
				t.Fatalf("error = %v, want it to say the retry would not fit the budget", err)
			}
		})
	}
}

// A Retry-After the gateway names is waited in full when it is longer than
// the backoff, never cut short; when it does not fit, the open gives up.
func TestLibraryBackendOpenHonoursRetryAfterOrGivesUp(t *testing.T) {
	for _, tc := range []struct {
		name       string
		retryAfter time.Duration
		wantSleeps []time.Duration
	}{
		{name: "shorter than the backoff", retryAfter: 500 * time.Millisecond, wantSleeps: []time.Duration{time.Second}},
		{name: "longer than the backoff", retryAfter: 3 * time.Second, wantSleeps: []time.Duration{3 * time.Second}},
		{name: "long but fits", retryAfter: 13 * time.Second, wantSleeps: []time.Duration{13 * time.Second}},
		{name: "does not fit", retryAfter: 14 * time.Second, wantSleeps: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := installRetryClock(t, noJitter)
			open, calls := scriptedOpener(clock, time.Second, NewMemStore(),
				gatewayRefusal(http.StatusServiceUnavailable, "unavailable", tc.retryAfter))

			_, err := openLibraryBackendScope(context.Background(), t, nil, open)
			if fmt.Sprint(clock.Sleeps()) != fmt.Sprint(tc.wantSleeps) {
				t.Fatalf("backoff sleeps = %v, want %v", clock.Sleeps(), tc.wantSleeps)
			}
			if tc.wantSleeps == nil {
				if calls() != 1 || err == nil || !strings.Contains(err.Error(), "a retry after 14s (the server's Retry-After is 14s) would end past the 15s open budget") {
					t.Fatalf("calls = %d, err = %v; want 1 call and a give-up naming the 14s wait", calls(), err)
				}
				return
			}
			if err != nil || calls() != 2 {
				t.Fatalf("calls = %d, err = %v; want the retry's store", calls(), err)
			}
		})
	}
}

// The real jitter spreads the wait across [1s, 2s).
func TestLibraryBackendOpenRetryWaitIsJittered(t *testing.T) {
	seen := map[time.Duration]bool{}
	for range 200 {
		wait := libraryOpenRetryWait(&bdhttp.ProblemError{Status: http.StatusServiceUnavailable})
		if wait < time.Second || wait >= 2*time.Second {
			t.Fatalf("wait = %s, want in [1s, 2s)", wait)
		}
		seen[wait] = true
	}
	if len(seen) < 2 {
		t.Fatalf("200 waits took %d distinct values; the jitter is not spreading them", len(seen))
	}
}

// A refusal that says the request itself is wrong, or the caller is not
// allowed, earns the same answer again: one call, no wait, no log.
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
			clock := installRetryClock(t, noJitter)
			open, calls := scriptedOpener(clock, time.Second, NewMemStore(), gatewayRefusal(tc.status, tc.code, time.Second))
			var logs bytes.Buffer

			_, err := openLibraryBackendScope(context.Background(), t, bufferLogger(&logs), open)
			if err == nil {
				t.Fatal("OpenStoreAtForCity() succeeded; the opener refused")
			}
			if calls() != 1 || len(clock.Sleeps()) != 0 || logs.Len() != 0 {
				t.Fatalf("calls = %d, sleeps = %v, logs = %q; want 1 call, no wait, no log", calls(), clock.Sleeps(), logs.String())
			}
		})
	}
}

// The caller giving up ends the wait at once, with the caller's own reason.
func TestLibraryBackendOpenStopsWhenCallerCancelsMidBackoff(t *testing.T) {
	clock := installRetryClock(t, noJitter)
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
	open, calls := scriptedOpener(clock, time.Second, NewMemStore(), unavailable())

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
	if calls() != 1 {
		t.Fatalf("opener calls = %d, want 1 (no attempt after the cancel)", calls())
	}
}

// The extra attempt must also end inside the caller's context deadline.
func TestLibraryBackendOpenRetriesOnlyInsideCallerDeadline(t *testing.T) {
	for _, tc := range []struct {
		deadlineIn time.Duration
		wantCalls  int
	}{
		{deadlineIn: 12 * time.Second, wantCalls: 2}, // 5 + 1 + 5 = 11
		{deadlineIn: 10 * time.Second, wantCalls: 1},
	} {
		t.Run(tc.deadlineIn.String(), func(t *testing.T) {
			clock := installRetryClock(t, noJitter)
			ctx, cancel := context.WithDeadline(context.Background(), clock.Now().Add(tc.deadlineIn))
			defer cancel()
			open, calls := scriptedOpener(clock, 5*time.Second, NewMemStore(), unavailable())

			_, err := openLibraryBackendScope(ctx, t, nil, open)
			if calls() != tc.wantCalls {
				t.Fatalf("opener calls = %d, want %d (err %v)", calls(), tc.wantCalls, err)
			}
			if tc.wantCalls == 1 && (err == nil || !strings.Contains(err.Error(), "caller's deadline")) {
				t.Fatalf("error = %v, want the gateway's answer and a note naming the caller's deadline", err)
			}
		})
	}
}

// A process a parent will kill at a deadline (gc hook run's 15s, a condition
// check's 10s default) makes the extra attempt only when it ends inside that
// deadline less the reserve kept for the command's own work.
func TestLibraryBackendOpenRetriesOnlyInsideTheProcessDeadline(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deadline  func(start time.Time) string
		attempt   time.Duration
		wantCalls int
	}{
		// 15s hook: 3s reserve, so the open must end by 12s.
		{name: "hook fits", deadline: in(15 * time.Second), attempt: 5 * time.Second, wantCalls: 2},
		{name: "hook does not fit", deadline: in(15 * time.Second), attempt: 5*time.Second + 600*time.Millisecond, wantCalls: 1},
		// 10s condition check: 3s reserve, so the open must end by 7s.
		{name: "condition check fits", deadline: in(10 * time.Second), attempt: 3 * time.Second, wantCalls: 2},
		{name: "condition check does not fit", deadline: in(10 * time.Second), attempt: 3*time.Second + 100*time.Millisecond, wantCalls: 1},
		{name: "already passed", deadline: in(-time.Second), attempt: 10 * time.Millisecond, wantCalls: 1},
		{name: "unparseable", deadline: func(time.Time) string { return "soon" }, attempt: 10 * time.Millisecond, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := installRetryClock(t, noJitter)
			t.Setenv(StoreOpenDeadlineEnv, tc.deadline(clock.Now()))
			open, calls := scriptedOpener(clock, tc.attempt, NewMemStore(), unavailable())

			_, err := openLibraryBackendScope(context.Background(), t, nil, open)
			if calls() != tc.wantCalls {
				t.Fatalf("opener calls = %d, want %d (err %v)", calls(), tc.wantCalls, err)
			}
			if tc.wantCalls == 1 && (err == nil || !strings.Contains(err.Error(), "this process's deadline")) {
				t.Fatalf("error = %v, want a note naming the process deadline", err)
			}
		})
	}
}

func in(d time.Duration) func(time.Time) string {
	return func(start time.Time) string {
		_, value, _ := strings.Cut(StoreOpenDeadlineEnvEntry(start.Add(d)), "=")
		return value
	}
}

// Once an extra attempt was refused again, opens of that store make none
// until the cooldown passes; another store keeps its own memory, scopes on
// one project share one, and a success ends the cooldown.
func TestLibraryBackendOpenCoolsDownAStoreThatRefusedTheRetry(t *testing.T) {
	clock := installRetryClock(t, noJitter)
	scope := libraryBackendScopeAt(t, "https://a.example.test")
	sibling := libraryBackendScopeAt(t, "https://a.example.test")
	other := libraryBackendScopeAt(t, "https://b.example.test")
	otherProject := libraryBackendScopeFor(t, "https://a.example.test", "proj-2")
	refusing := func() (func() (Store, error), func() int) {
		return scriptedOpener(clock, time.Second, nil, unavailable(), unavailable())
	}

	open, calls := refusing()
	if _, err := openScope(context.Background(), t, scope, nil, open); err == nil || calls() != 2 {
		t.Fatalf("first open: calls = %d, err = %v; want a refused retry", calls(), err)
	}
	for name, s := range map[string]string{"same scope": scope, "same project": sibling} {
		open, calls = refusing()
		_, err := openScope(context.Background(), t, s, nil, open)
		if calls() != 1 || err == nil || !strings.Contains(err.Error(), "refused again recently") {
			t.Fatalf("%s in cooldown: calls = %d, err = %v; want 1 call and a cooldown note", name, calls(), err)
		}
	}
	for name, s := range map[string]string{"another server": other, "another project on the server": otherProject} {
		open, calls = refusing()
		if _, _ = openScope(context.Background(), t, s, nil, open); calls() != 2 {
			t.Fatalf("%s: calls = %d, want its own retry", name, calls())
		}
	}

	clock.Advance(libraryOpenRetryCooldown)
	open, calls = refusing()
	if _, _ = openScope(context.Background(), t, scope, nil, open); calls() != 2 {
		t.Fatalf("after the cooldown: calls = %d, want the retry back", calls())
	}

	// That retry was refused again; a first-try success ends the new cooldown.
	open, _ = scriptedOpener(clock, time.Second, NewMemStore())
	if _, err := openScope(context.Background(), t, scope, nil, open); err != nil {
		t.Fatalf("succeeding open: %v", err)
	}
	open, calls = refusing()
	if _, _ = openScope(context.Background(), t, scope, nil, open); calls() != 2 {
		t.Fatalf("after a success: calls = %d, want the retry back", calls())
	}
}

// An ended cooldown is pruned the next time the gate is asked, so it costs
// later opens nothing.
func TestLibraryOpenRetryGatePrunesEndedCooldowns(t *testing.T) {
	installRetryClock(t, noJitter)
	gate := &libraryOpenRetryGateState{}
	start := time.Now()
	gate.refusedAgain("store", start)
	if !gate.coolingDown(start.Add(libraryOpenRetryCooldown - time.Nanosecond)) {
		t.Fatal("coolingDown = false inside the cooldown")
	}
	if gate.coolingDown(start.Add(libraryOpenRetryCooldown)) || len(gate.cooldown) != 0 {
		t.Fatalf("coolingDown after the cooldown left %v, want it pruned", gate.cooldown)
	}
}

// The process deadline's name is the one the detached-process scrubs drop:
// a long-lived process started from inside a hook must not inherit it.
func TestStoreOpenDeadlineIsScrubbedFromDetachedProcesses(t *testing.T) {
	if !slices.Contains(execenv.SessionScopedEnvKeys, StoreOpenDeadlineEnv) {
		t.Fatalf("execenv.SessionScopedEnvKeys lacks %s", StoreOpenDeadlineEnv)
	}
	entry := StoreOpenDeadlineEnvEntry(time.Now())
	if got := nudgepoller.ChildEnv([]string{entry}); len(got) != 0 {
		t.Fatalf("nudgepoller.ChildEnv kept %q", got)
	}
}

// At most libraryOpenRetryMaxInFlight extra attempts run at once in the
// process: an open refused while another is retrying fails at once.
func TestLibraryBackendOpenCapsConcurrentRetriesPerProcess(t *testing.T) {
	for _, tc := range []struct {
		cap            int
		wantOtherCalls int
	}{
		{cap: 1, wantOtherCalls: 1},
		{cap: 2, wantOtherCalls: 2},
	} {
		t.Run(fmt.Sprint(tc.cap), func(t *testing.T) {
			clock := installRetryClock(t, noJitter)
			libraryOpenRetryMaxInFlight = tc.cap
			first, other := libraryBackendScopeAt(t, "https://a.example.test"), libraryBackendScopeAt(t, "https://b.example.test")
			waiting, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			libraryOpenRetrySleep = func(ctx context.Context, d time.Duration) error {
				blocked := false
				once.Do(func() { blocked = true })
				if blocked {
					close(waiting)
					<-release
				}
				return clock.sleep(ctx, d)
			}
			var logs syncBuffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))

			openFirst, _ := scriptedOpener(clock, 0, NewMemStore(), unavailable())
			done := make(chan error, 1)
			go func() {
				_, err := openScope(context.Background(), t, first, logger, openFirst)
				done <- err
			}()
			<-waiting

			openOther, otherCalls := scriptedOpener(clock, 0, NewMemStore(), unavailable())
			_, err := openScope(context.Background(), t, other, logger, openOther)
			close(release)
			if firstErr := <-done; firstErr != nil {
				t.Fatalf("retrying open: %v", firstErr)
			}
			if otherCalls() != tc.wantOtherCalls {
				t.Fatalf("other open: calls = %d, want %d (err %v)", otherCalls(), tc.wantOtherCalls, err)
			}
			if tc.wantOtherCalls == 1 && (err == nil || !strings.Contains(err.Error(), "already retrying")) {
				t.Fatalf("other open: err = %v, want a note that another open is retrying", err)
			}
		})
	}
}

// A local Dolt scope's native open is never retried, whatever it answered:
// its failure keeps routing to the bd front door at once.
func TestLocalNativeOpenIsNotRetriedOnTransientRefusal(t *testing.T) {
	clock := installRetryClock(t, noJitter)
	scope := "/city"
	fallback := NewMemStore()
	open, calls := scriptedOpener(clock, time.Second, NewMemStore(), unavailable())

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
	if calls() != 1 || len(clock.Sleeps()) != 0 {
		t.Fatalf("opener calls = %d, sleeps = %v; want 1 call and no wait", calls(), clock.Sleeps())
	}
}
