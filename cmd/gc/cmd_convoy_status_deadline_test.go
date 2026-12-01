package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
)

// convoyStatusTestDeadline is the localReadDeadline these tests run under, and
// convoyStatusReturnSlack how far past it a bounded leg may still return.
const (
	convoyStatusTestDeadline = 50 * time.Millisecond
	convoyStatusReturnSlack  = 5 * time.Second
)

// stubLocalReadDeadline sets localReadDeadline, and the exit's wait on the
// storage routes while an abandoned leg runs, to convoyStatusTestDeadline for
// the test, and returns a channel closed once an abandoned local read leg has
// finished.
func stubLocalReadDeadline(t *testing.T) <-chan struct{} {
	t.Helper()
	prevDeadline, prevAfter, prevBound := localReadDeadline, afterAbandonedLocalRead, abandonedReadExitCloseBound
	abandoned := make(chan struct{})
	var once sync.Once
	localReadDeadline = convoyStatusTestDeadline
	abandonedReadExitCloseBound = convoyStatusTestDeadline
	afterAbandonedLocalRead = func() { once.Do(func() { close(abandoned) }) }
	t.Cleanup(func() {
		localReadDeadline, afterAbandonedLocalRead, abandonedReadExitCloseBound = prevDeadline, prevAfter, prevBound
	})
	return abandoned
}

// storeFactoryOpens counts the opens a stubbed store factory received.
type storeFactoryOpens struct {
	total           atomic.Int32
	withoutDeadline atomic.Int32
}

// Load returns how many opens the factory received.
func (o *storeFactoryOpens) Load() int32 { return o.total.Load() }

// blockedStoreFactory replaces openStoreFactoryForCity with one that counts
// each open (and each open whose context carries no deadline) and blocks it
// until the test ends, then answers it with late. At cleanup it releases the
// blocked opens and waits (bounded) for the abandoned leg to finish before the
// factory is restored.
func blockedStoreFactory(t *testing.T, abandoned <-chan struct{}, late func() (beads.StoreOpenResult, error)) (opens *storeFactoryOpens, release func()) {
	t.Helper()
	opens = &storeFactoryOpens{}
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	restore := openStoreFactoryForCity
	openStoreFactoryForCity = func(ctx context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		opens.total.Add(1)
		if _, ok := ctx.Deadline(); !ok {
			opens.withoutDeadline.Add(1)
		}
		<-gate
		return late()
	}
	t.Cleanup(func() {
		release()
		select {
		case <-abandoned:
		case <-time.After(convoyStatusReturnSlack):
		}
		openStoreFactoryForCity = restore
	})
	return opens, release
}

// warmConvoyStatusLocalLeg runs one unbounded local convoy status read on the
// city, so the deadline-bounded run that follows starts warm: a fresh city's
// first store open pays the builtin-runtime-assets self-heal on top of the
// config load, and a 50ms test deadline must not race those. Call it before
// stubbing the deadline or the store factory; its exit code is irrelevant.
func warmConvoyStatusLocalLeg(t *testing.T, cityPath string) {
	t.Helper()
	routeConvoyStatus(cityPath, "gc-1", nil, "", false, io.Discard, io.Discard)
}

// boundedConvoyStatusRun is one routeConvoyStatus call's result: its exit
// code and what it had written when it returned. stdoutBuf and stderrBuf are
// the writers themselves, for a test that checks what an abandoned leg writes
// after the call returned.
type boundedConvoyStatusRun struct {
	code      int
	stdout    string
	stderr    string
	elapsed   time.Duration
	stdoutBuf *bytes.Buffer
	stderrBuf *bytes.Buffer
}

// runConvoyStatusBounded runs route with fresh writers and fails the test when
// it has not returned within the test deadline plus convoyStatusReturnSlack.
func runConvoyStatusBounded(t *testing.T, route func(stdout, stderr io.Writer) int) boundedConvoyStatusRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	start := time.Now()
	done := make(chan int, 1)
	go func() { done <- route(&stdout, &stderr) }()
	select {
	case code := <-done:
		return boundedConvoyStatusRun{
			code: code, stdout: stdout.String(), stderr: stderr.String(), elapsed: time.Since(start),
			stdoutBuf: &stdout, stderrBuf: &stderr,
		}
	case <-time.After(convoyStatusTestDeadline + convoyStatusReturnSlack):
		t.Fatalf("gc convoy status local leg did not return within %s of a %s deadline", convoyStatusReturnSlack, convoyStatusTestDeadline)
		return boundedConvoyStatusRun{}
	}
}

// TestConvoyStatusLocalLegTimesOutOnBlockedStoreOpen pins #5715: the local leg
// of gc convoy status, the steady state of a supervisor-managed city with no
// [api] port, must give up on a store open that never returns and say so,
// instead of wedging silently with nothing on stdout or stderr.
func TestConvoyStatusLocalLegTimesOutOnBlockedStoreOpen(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	t.Setenv("GC_DEBUG", "")
	warmConvoyStatusLocalLeg(t, cityPath)
	abandoned := stubLocalReadDeadline(t)
	opens, _ := blockedStoreFactory(t, abandoned, func() (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{}, errors.New("released after the test")
	})

	got := runConvoyStatusBounded(t, func(stdout, stderr io.Writer) int {
		return routeConvoyStatus(cityPath, "gc-1", nil, "controller-down", false, stdout, stderr)
	})

	if got.code != 1 {
		t.Fatalf("exit = %d, want 1; stderr=%q", got.code, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("stdout = %q, want nothing", got.stdout)
	}
	if opens.Load() == 0 {
		t.Fatal("the local leg never reached the store factory")
	}
	if n := opens.withoutDeadline.Load(); n > 0 {
		t.Errorf("%d of %d store opens on the local leg reached the store factory without the leg's deadline", n, opens.Load())
	}
	for _, want := range []string{
		"gc convoy status:",
		"timed out after " + convoyStatusTestDeadline.String(),
		"while opening store " + cityPath,
		"route=fallback reason=controller-down",
	} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, got.stderr)
		}
	}
}

// memberListBlockingStore is a MemStore whose member listing (List by parent)
// blocks until gate closes.
type memberListBlockingStore struct {
	*beads.MemStore
	gate <-chan struct{}
}

func (s *memberListBlockingStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.ParentID != "" {
		<-s.gate
	}
	return s.MemStore.List(query)
}

// TestConvoyStatusLocalLegTimesOutOnBlockedMemberListing pins that the
// deadline covers the reads after the store resolves, and that the diagnostic
// names the read that stalled.
func TestConvoyStatusLocalLegTimesOutOnBlockedMemberListing(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	t.Setenv("GC_DEBUG", "")
	warmConvoyStatusLocalLeg(t, cityPath)
	abandoned := stubLocalReadDeadline(t)

	gate := make(chan struct{})
	store := &memberListBlockingStore{MemStore: beads.NewMemStore(), gate: gate}
	convoy, err := store.Create(beads.Bead{Title: "sprint", Type: "convoy"})
	if err != nil {
		t.Fatalf("seed convoy: %v", err)
	}
	restore := openStoreFactoryForCity
	openStoreFactoryForCity = func(context.Context, beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: store}, nil
	}
	t.Cleanup(func() {
		close(gate)
		select {
		case <-abandoned:
		case <-time.After(convoyStatusReturnSlack):
		}
		openStoreFactoryForCity = restore
	})

	got := runConvoyStatusBounded(t, func(stdout, stderr io.Writer) int {
		return routeConvoyStatus(cityPath, convoy.ID, nil, "controller-down", true, stdout, stderr)
	})

	if got.code != 1 {
		t.Fatalf("exit = %d, want 1; stderr=%q", got.code, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("stdout = %q, want nothing", got.stdout)
	}
	if want := "while listing members of " + convoy.ID; !strings.Contains(got.stderr, want) {
		t.Errorf("stderr missing %q:\n%s", want, got.stderr)
	}
}

// lateStore is the store a blocked open hands back after the deadline. It
// counts the reads and closes it receives, and fails a second close.
type lateStore struct {
	*beads.MemStore
	gets   atomic.Int32
	closes atomic.Int32
}

func (s *lateStore) Get(id string) (beads.Bead, error) {
	s.gets.Add(1)
	return s.MemStore.Get(id)
}

func (s *lateStore) CloseStore() error {
	if s.closes.Add(1) != 1 {
		return errors.New("lateStore: closed twice")
	}
	return nil
}

// TestConvoyStatusAbandonedLocalLegStaysInert pins that a local leg the
// deadline abandoned does no more work when its blocked store open finally
// returns: it opens no further candidate store, reads nothing from the late
// store, releases it, and writes nothing after the timeout diagnostic.
func TestConvoyStatusAbandonedLocalLegStaysInert(t *testing.T) {
	cityPath := convoyCheckRigCity(t, `
[[rigs]]
name = "ops"
path = "ops"
prefix = "OP"
`, "ops")
	t.Setenv("GC_DEBUG", "")

	// Warm the city with an instant store before arming the deadline, so the
	// first-open self-heal and the config load cannot eat the 50ms budget.
	restoreFactory := openStoreFactoryForCity
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })
	openStoreFactoryForCity = func(context.Context, beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: beads.NewMemStore()}, nil
	}
	warmConvoyStatusLocalLeg(t, cityPath)

	abandoned := stubLocalReadDeadline(t)
	late := &lateStore{MemStore: beads.NewMemStore()}
	convoy, err := late.Create(beads.Bead{Title: "sprint", Type: "convoy"})
	if err != nil {
		t.Fatalf("seed convoy: %v", err)
	}
	opens, release := blockedStoreFactory(t, abandoned, func() (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: late}, nil
	})

	got := runConvoyStatusBounded(t, func(stdout, stderr io.Writer) int {
		return routeConvoyStatus(cityPath, convoy.ID, nil, "controller-down", true, stdout, stderr)
	})
	if got.code != 1 {
		t.Fatalf("exit = %d, want 1; stderr=%q", got.code, got.stderr)
	}
	if !strings.Contains(got.stderr, "while opening store ") {
		t.Fatalf("the deadline did not fire inside the first store open:\n%s", got.stderr)
	}

	release()
	select {
	case <-abandoned:
	case <-time.After(convoyStatusReturnSlack):
		t.Fatal("the abandoned leg did not finish after its store open returned")
	}

	if n := opens.Load(); n != 1 {
		t.Errorf("store opens = %d, want 1: the abandoned leg opened another candidate store", n)
	}
	if n := late.gets.Load(); n != 0 {
		t.Errorf("late store reads = %d, want 0", n)
	}
	if n := late.closes.Load(); n != 1 {
		t.Errorf("late store closes = %d, want exactly 1", n)
	}
	if after := got.stdoutBuf.String(); after != got.stdout {
		t.Errorf("stdout grew after the timeout: %q", strings.TrimPrefix(after, got.stdout))
	}
	if after := got.stderrBuf.String(); after != got.stderr {
		t.Errorf("stderr grew after the timeout: %q", strings.TrimPrefix(after, got.stderr))
	}
}

// inProcessConvoyStatusClient is a city-scoped API client whose requests are
// answered by roundTrip in process, with no listener.
func inProcessConvoyStatusClient(roundTrip roundTripperFunc) *api.Client {
	return api.NewCityScopedClientWithHTTPClient("http://convoy-status.invalid", "test-city", &http.Client{Transport: roundTrip})
}

// TestConvoyStatusTimeoutNamesTheFallbackReason pins that the timeout
// diagnostic carries the reason the router actually fell back with, not the
// nil-client reason, when an API client was present: a fallbackable fetch
// error and the workflow-convoy sentinel each name their own reason.
func TestConvoyStatusTimeoutNamesTheFallbackReason(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client func() *api.Client
		want   string
	}{
		{
			name: "connection refused",
			client: func() *api.Client {
				return inProcessConvoyStatusClient(func(*http.Request) (*http.Response, error) {
					return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
				})
			},
			want: "route=fallback reason=conn-refused",
		},
		{
			name: "workflow convoy",
			client: func() *api.Client {
				return inProcessConvoyStatusClient(func(r *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"convoy":{"id":""},"children":[],"progress":{"total":0,"closed":0}}`)),
						Request:    r,
					}, nil
				})
			},
			want: "route=fallback reason=workflow-convoy",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := writeConvoyTestCity(t)
			t.Setenv("GC_DEBUG", "")
			abandoned := stubLocalReadDeadline(t)
			blockedStoreFactory(t, abandoned, func() (beads.StoreOpenResult, error) {
				return beads.StoreOpenResult{}, errors.New("released after the test")
			})
			c := tc.client()

			got := runConvoyStatusBounded(t, func(stdout, stderr io.Writer) int {
				return routeConvoyStatus(cityPath, "gc-1", c, "", false, stdout, stderr)
			})

			if got.code != 1 {
				t.Fatalf("exit = %d, want 1; stderr=%q", got.code, got.stderr)
			}
			if !strings.Contains(got.stderr, "timed out after ") {
				t.Fatalf("the local leg did not time out:\n%s", got.stderr)
			}
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("stderr missing %q:\n%s", tc.want, got.stderr)
			}
		})
	}
}

// TestConvoyStatusJSONTimeoutWritesOnlyTheFailureDocument pins that a timed-out
// gc convoy status --json, run end to end, exits non-zero and leaves stdout
// holding exactly the standard command_failed document: a scripted caller
// never parses a convoy payload out of a failed read.
func TestConvoyStatusJSONTimeoutWritesOnlyTheFailureDocument(t *testing.T) {
	convoyStatusRunCity(t)
	abandoned := stubLocalReadDeadline(t)
	blockedStoreFactory(t, abandoned, func() (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{}, errors.New("released after the test")
	})

	got := runConvoyStatusBounded(t, func(stdout, stderr io.Writer) int {
		return run([]string{"convoy", "status", "tc-1", "--json"}, stdout, stderr)
	})

	if got.code == 0 {
		t.Fatalf("exit = 0, want non-zero; stdout=%q stderr=%q", got.stdout, got.stderr)
	}
	if !strings.Contains(got.stderr, "timed out after ") {
		t.Fatalf("the local leg did not time out:\n%s", got.stderr)
	}
	requireConvoyStatusFailureDocument(t, got)
}

// convoyStatusRunCity makes a file-backed city that run() reads gc convoy
// status from with no API client, so every read takes the local leg, and
// returns its directory.
func convoyStatusRunCity(t *testing.T) string {
	t.Helper()
	cityDir := t.TempDir()
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", "")
	t.Setenv("GC_CITY_ROOT", "")
	t.Setenv("GC_DEBUG", "")
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	prevClient := convoyStatusAPIClient
	convoyStatusAPIClient = func(string) (*api.Client, string) { return nil, "controller-down" }
	t.Cleanup(func() { convoyStatusAPIClient = prevClient })
	return cityDir
}

// requireConvoyStatusFailureDocument fails the test unless got's stdout holds
// exactly the standard command_failed document, carrying got's exit code.
func requireConvoyStatusFailureDocument(t *testing.T, got boundedConvoyStatusRun) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(got.stdout))
	dec.DisallowUnknownFields()
	var doc jsonSchemaErrorPayload
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not one command_failed document: %v\n%s", err, got.stdout)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than the failure document:\n%s", got.stdout)
	}
	if doc.OK || doc.Error.Code != "command_failed" || doc.Error.ExitCode != got.code {
		t.Fatalf("failure document = %+v, want ok=false, code command_failed, exit_code %d", doc, got.code)
	}
}

// TestConvoyStatusDeadlineLeavesHealthyOutputUnchanged pins that bounding the
// local leg changes nothing on a healthy store: routed through the deadline,
// gc convoy status writes, byte for byte, what the direct read of the same
// store writes, in JSON and in text.
func TestConvoyStatusDeadlineLeavesHealthyOutputUnchanged(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	t.Setenv("GC_DEBUG", "")
	store, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	convoy, err := store.Create(beads.Bead{Title: "release train", Type: "convoy"})
	if err != nil {
		t.Fatalf("seed convoy: %v", err)
	}
	if _, err := store.Create(beads.Bead{Title: "ship docs", ParentID: convoy.ID}); err != nil {
		t.Fatalf("seed open member: %v", err)
	}
	done, err := store.Create(beads.Bead{Title: "cut tag", ParentID: convoy.ID})
	if err != nil {
		t.Fatalf("seed member: %v", err)
	}
	if err := store.Close(done.ID); err != nil {
		t.Fatalf("close member: %v", err)
	}

	for _, jsonOut := range []bool{true, false} {
		var routedOut, routedErr bytes.Buffer
		if code := routeConvoyStatus(cityPath, convoy.ID, nil, "controller-down", jsonOut, &routedOut, &routedErr); code != 0 {
			t.Fatalf("json=%t: routeConvoyStatus = %d; stderr=%s", jsonOut, code, routedErr.String())
		}

		var directOut, directErr bytes.Buffer
		direct, code := openConvoyStoreByIDAt(context.Background(), nil, convoy.ID, cityPath, &directErr, "gc convoy status")
		if code != 0 {
			t.Fatalf("json=%t: openConvoyStoreByIDAt = %d; stderr=%s", jsonOut, code, directErr.String())
		}
		if code := doConvoyStatusWithJSON(direct, []string{convoy.ID}, jsonOut, &directOut, &directErr); code != 0 {
			t.Fatalf("json=%t: doConvoyStatusWithJSON = %d; stderr=%s", jsonOut, code, directErr.String())
		}

		if routedOut.String() != directOut.String() {
			t.Errorf("json=%t: stdout differs\nrouted:\n%s\ndirect:\n%s", jsonOut, routedOut.String(), directOut.String())
		}
		if routedErr.String() != directErr.String() {
			t.Errorf("json=%t: stderr differs\nrouted: %q\ndirect: %q", jsonOut, routedErr.String(), directErr.String())
		}
		if !strings.Contains(routedOut.String(), "ship docs") {
			t.Errorf("json=%t: stdout does not list the convoy's members:\n%s", jsonOut, routedOut.String())
		}
	}
}

// gatedRoutesCloser is a storage-routes closer whose Close waits for gate.
// entered is closed when Close starts and done when it returns.
type gatedRoutesCloser struct {
	gate    <-chan struct{}
	entered chan struct{}
	done    chan struct{}
	calls   atomic.Int32
}

func newGatedRoutesCloser(gate <-chan struct{}) *gatedRoutesCloser {
	return &gatedRoutesCloser{gate: gate, entered: make(chan struct{}), done: make(chan struct{})}
}

func (c *gatedRoutesCloser) Close() error {
	if c.calls.Add(1) != 1 {
		return errors.New("gatedRoutesCloser: closed twice")
	}
	close(c.entered)
	<-c.gate
	close(c.done)
	return nil
}

// memoizeCLIStorageRoutes installs routes as cityDir's one-shot storage
// routes, as a resolution that already ran leaves them.
func memoizeCLIStorageRoutes(cityDir string, routes *storageRoutes) {
	entry := &cliStorageRoutesEntry{routes: routes}
	entry.once.Do(func() {})
	cliStorageRoutesMu.Lock()
	defer cliStorageRoutesMu.Unlock()
	if cliStorageRoutesByCity == nil {
		cliStorageRoutesByCity = make(map[string]*cliStorageRoutesEntry, 1)
	}
	cliStorageRoutesByCity[filepath.Clean(cityDir)] = entry
}

// TestCLIStorageRoutesExitCloseIsBoundedOnlyWhileALegIsAbandoned pins both
// arms of run()'s close of the one-shot storage routes. With no abandoned
// local read leg running, the exit waits for the routes to close, as it always
// has. While one runs, the exit waits at most abandonedReadExitCloseBound and
// names the close it cut short on stderr, and the close still finishes.
func TestCLIStorageRoutesExitCloseIsBoundedOnlyWhileALegIsAbandoned(t *testing.T) {
	for _, tc := range []struct {
		name      string
		abandoned bool
	}{
		{name: "no abandoned leg", abandoned: false},
		{name: "abandoned leg running", abandoned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubLocalReadDeadline(t)
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			t.Cleanup(release)
			closer := newGatedRoutesCloser(gate)
			memoizeCLIStorageRoutes(t.TempDir(), &storageRoutes{closers: []io.Closer{closer}})
			if tc.abandoned {
				abandonedLocalReads.Add(1)
				t.Cleanup(func() { abandonedLocalReads.Add(-1) })
			}

			var stderr bytes.Buffer
			returned := make(chan struct{})
			go func() {
				defer close(returned)
				closeCLIStorageRoutesAtExit(&stderr)
			}()
			select {
			case <-closer.entered:
			case <-time.After(convoyStatusReturnSlack):
				t.Fatal("the exit never closed the memoized storage routes")
			}

			if tc.abandoned {
				select {
				case <-returned:
				case <-time.After(convoyStatusReturnSlack):
					t.Fatalf("the exit waited more than %s past its %s bound on routes an abandoned leg holds", convoyStatusReturnSlack, abandonedReadExitCloseBound)
				}
				if want := "still holds the storage routes after " + convoyStatusTestDeadline.String(); !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr missing %q:\n%s", want, stderr.String())
				}
			} else {
				select {
				case <-returned:
					t.Fatal("the exit returned before the storage routes closed, with no abandoned leg running")
				case <-time.After(4 * abandonedReadExitCloseBound):
				}
			}
			release()
			select {
			case <-closer.done:
			case <-time.After(convoyStatusReturnSlack):
				t.Fatal("the storage routes' close did not finish once released")
			}
			select {
			case <-returned:
			case <-time.After(convoyStatusReturnSlack):
				t.Fatal("the exit did not return once the storage routes closed")
			}
			if !tc.abandoned && stderr.Len() != 0 {
				t.Errorf("stderr = %q, want nothing", stderr.String())
			}
			if n := closer.calls.Load(); n != 1 {
				t.Errorf("routes closer calls = %d, want 1", n)
			}
		})
	}
}
