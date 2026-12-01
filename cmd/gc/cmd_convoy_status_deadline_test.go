package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// stubDeadlineSeams shortens localReadDeadline to 50ms and installs an
// afterAbandonedLocalRead hook the test can wait on, so a test can observe a
// timeout quickly and restore the store factory seam only after the abandoned
// leg has finished using it. It returns the release channel the stub factory
// blocks on and the channel the abandoned hook closes.
func stubDeadlineSeams(t *testing.T) (release, abandoned chan struct{}) {
	t.Helper()
	t.Setenv("GC_DEBUG", "")
	restoreDeadline := localReadDeadline
	localReadDeadline = 50 * time.Millisecond
	t.Cleanup(func() { localReadDeadline = restoreDeadline })

	release = make(chan struct{})
	abandoned = make(chan struct{})
	restoreAbandoned := afterAbandonedLocalRead
	afterAbandonedLocalRead = func() { close(abandoned) }
	t.Cleanup(func() { afterAbandonedLocalRead = restoreAbandoned })
	return release, abandoned
}

// waitForAbandonedLocalRead releases a blocked stub and waits for the
// deadline-bounded leg's goroutine to finish, so the test may restore package
// seams without racing the abandoned leg (see afterAbandonedLocalRead).
func waitForAbandonedLocalRead(t *testing.T, release, abandoned chan struct{}) {
	t.Helper()
	close(release)
	select {
	case <-abandoned:
	case <-time.After(10 * time.Second):
		t.Fatal("the abandoned local leg did not finish after its stub was released")
	}
}

// warmConvoyStatusLocalLeg runs one unbounded local convoy status read on the
// city, so the deadline-bounded run that follows starts warm: a fresh city's
// first store open pays the builtin-runtime-assets self-heal on top of the
// config load, and a 50ms test deadline must not race those. The convoy will
// not be found in the real store; the read's exit code is irrelevant here.
func warmConvoyStatusLocalLeg(t *testing.T, cityPath, convoyID string) {
	t.Helper()
	routeConvoyStatus(cityPath, convoyID, nil, "", false, io.Discard, io.Discard)
}

// TestConvoyStatusLocalLegTimesOutOnBlockedStoreOpen pins #5715, AC-1: on the
// local (fallback) leg — the steady-state path of a supervisor-managed city
// with no [api] port — a convoy status whose store open stalls must fail
// within the deadline with a diagnostic naming the command, the deadline, the
// stalled phase and the route, writing nothing to stdout, instead of wedging
// silently forever with zero bytes of output.
func TestConvoyStatusLocalLegTimesOutOnBlockedStoreOpen(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	warmConvoyStatusLocalLeg(t, cityPath, "cv-1")
	release, abandoned := stubDeadlineSeams(t)

	var opens, opensWithoutDeadline atomic.Int32
	restoreFactory := openStoreFactoryForCity
	openStoreFactoryForCity = func(ctx context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		opens.Add(1)
		if _, ok := ctx.Deadline(); !ok {
			opensWithoutDeadline.Add(1)
		}
		<-release // stall: a store that never answers
		return beads.StoreOpenResult{}, context.DeadlineExceeded
	}
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := routeConvoyStatus(cityPath, "cv-1", nil, "controller-down", false, &stdout, &stderr)
	elapsed := time.Since(start)
	waitForAbandonedLocalRead(t, release, abandoned)

	if code != 1 {
		t.Fatalf("routeConvoyStatus exit = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if elapsed > localReadDeadline+5*time.Second {
		t.Fatalf("convoy status took %s to fail, want within the %s deadline plus 5s", elapsed, localReadDeadline)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want no output on a timed-out local leg", stdout.String())
	}
	diag := stderr.String()
	for _, want := range []string{
		"gc convoy status",
		"timed out after 50ms",
		"opening store ",
		"route=fallback reason=controller-down",
	} {
		if !strings.Contains(diag, want) {
			t.Errorf("timeout diagnostic missing %q:\n%s", want, diag)
		}
	}
	if !strings.Contains(diag, `hint: the bead store did not answer`) {
		t.Errorf("timeout diagnostic missing the retry hint:\n%s", diag)
	}
	if opens.Load() == 0 {
		t.Fatal("the local convoy status leg never reached the store factory")
	}
	if n := opensWithoutDeadline.Load(); n > 0 {
		t.Errorf("%d of %d store opens on the local leg carry no deadline; a stalled open wedges the command unboundedly", n, opens.Load())
	}
}

// blockingConvoyListStore stalls a convoy status read at the member listing: List
// blocks until release, or a 2s fallback so a pre-fix run — whose listing is
// unbounded — fails the test quickly instead of hanging it. Get and every
// other method delegate to the wrapped store.
type blockingConvoyListStore struct {
	beads.Store
	release chan struct{}
}

func (s *blockingConvoyListStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	select {
	case <-s.release:
	case <-time.After(2 * time.Second):
	}
	return s.Store.List(q)
}

// TestConvoyStatusLocalLegTimesOutOnBlockedMemberListing pins #5715, AC-2: a
// convoy status local leg whose member listing (List by parent) stalls fails
// within the deadline with a diagnostic naming the listing phase, instead of
// wedging silently after the store has already opened.
func TestConvoyStatusLocalLegTimesOutOnBlockedMemberListing(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	warmConvoyStatusLocalLeg(t, cityPath, "cv-1")
	release, abandoned := stubDeadlineSeams(t)

	mem := beads.NewMemStore()
	convoy, err := mem.Create(beads.Bead{Title: "cv", Type: "convoy"})
	if err != nil {
		t.Fatalf("seed convoy: %v", err)
	}

	restoreFactory := openStoreFactoryForCity
	openStoreFactoryForCity = func(_ context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: &blockingConvoyListStore{Store: mem, release: release}}, nil
	}
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := routeConvoyStatus(cityPath, convoy.ID, nil, "controller-down", false, &stdout, &stderr)
	elapsed := time.Since(start)

	if code != 1 {
		t.Fatalf("routeConvoyStatus exit = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if elapsed > localReadDeadline+5*time.Second {
		t.Fatalf("convoy status took %s to fail, want within the %s deadline plus 5s", elapsed, localReadDeadline)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want no output on a timed-out local leg", stdout.String())
	}
	diag := stderr.String()
	for _, want := range []string{
		"gc convoy status",
		"timed out after 50ms",
		"listing members of " + convoy.ID,
		"route=fallback reason=controller-down",
	} {
		if !strings.Contains(diag, want) {
			t.Errorf("timeout diagnostic missing %q:\n%s", want, diag)
		}
	}
	waitForAbandonedLocalRead(t, release, abandoned)
}

// TestConvoyStatusJSONRunReportsCommandFailedOnLocalTimeout pins #5715, AC-3:
// when the convoy status local leg times out, a `gc convoy status <id> --json`
// invocation through run() exits non-zero and stdout holds exactly the standard
// command_failed JSON failure document — no convoy payload, no partial output.
// At the base the same input is the issue's wedge: the command never returns,
// so no document is ever written; this test pins the contract the deadline
// machinery keeps.
func TestConvoyStatusJSONRunReportsCommandFailedOnLocalTimeout(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	warmConvoyStatusLocalLeg(t, cityPath, "cv-1")
	release, abandoned := stubDeadlineSeams(t)

	restoreFactory := openStoreFactoryForCity
	openStoreFactoryForCity = func(_ context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		<-release // stall: a store that never answers
		return beads.StoreOpenResult{}, context.DeadlineExceeded
	}
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })

	var stdout, stderr bytes.Buffer
	code := run([]string{"convoy", "status", "cv-1", "--json"}, &stdout, &stderr)

	if code == 0 {
		t.Fatalf("run() exit = 0, want non-zero (stdout=%q)", stdout.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not the command_failed document: %v (stdout=%q)", err, stdout.String())
	}
	if len(doc) != 3 || doc["schema_version"] != "1" || doc["ok"] != false {
		t.Errorf("stdout = %q, want exactly the standard failure document fields", stdout.String())
	}
	errDetail, ok := doc["error"].(map[string]any)
	if !ok {
		t.Fatalf("stdout failure document has no error object: %q", stdout.String())
	}
	if errDetail["code"] != "command_failed" {
		t.Errorf("failure code = %v, want command_failed (stdout=%q)", errDetail["code"], stdout.String())
	}
	if exitCode, ok := errDetail["exit_code"].(float64); !ok || int(exitCode) != code {
		t.Errorf("failure exit_code = %v, want %d (stdout=%q)", errDetail["exit_code"], code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "timed out after 50ms") {
		t.Errorf("stderr missing the timeout diagnostic:\n%s", stderr.String())
	}
	waitForAbandonedLocalRead(t, release, abandoned)
}

// TestConvoyStatusLocalLegMatchesDirectReadBytes pins #5715, AC-4: on a healthy
// local store holding a convoy with a member, the routed local leg's stdout and
// stderr are byte-identical, with and without --json and with GC_DEBUG unset,
// to running openConvoyStoreByIDAt followed by doConvoyStatusWithJSON directly on
// the same city — the deadline watchdog and the gated writers add no route,
// timing or deadline text to a healthy read. It is a pin by construction: it
// guards the healthy-path bytes against every deadline change that follows.
func TestConvoyStatusLocalLegMatchesDirectReadBytes(t *testing.T) {
	cityPath := writeConvoyTestCity(t)
	t.Setenv("GC_DEBUG", "")

	mem := beads.NewMemStore()
	convoy, err := mem.Create(beads.Bead{Title: "cv", Type: "convoy"})
	if err != nil {
		t.Fatalf("seed convoy: %v", err)
	}
	if _, err := mem.Create(beads.Bead{Title: "member", Type: "task", ParentID: convoy.ID}); err != nil {
		t.Fatalf("seed member: %v", err)
	}

	restoreFactory := openStoreFactoryForCity
	openStoreFactoryForCity = func(_ context.Context, _ beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: mem}, nil
	}
	t.Cleanup(func() { openStoreFactoryForCity = restoreFactory })

	for _, tt := range []struct {
		name    string
		jsonOut bool
	}{
		{"text", false},
		{"json", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var routeOut, routeErr bytes.Buffer
			routeCode := routeConvoyStatus(cityPath, convoy.ID, nil, "controller-down", tt.jsonOut, &routeOut, &routeErr)
			if routeCode != 0 {
				t.Fatalf("routeConvoyStatus exit = %d (stdout=%q stderr=%q)", routeCode, routeOut.String(), routeErr.String())
			}

			var directOut, directErr bytes.Buffer
			store, openCode := openConvoyStoreByIDAt(context.Background(), nil, convoy.ID, cityPath, &directErr, "gc convoy status")
			if store == nil {
				t.Fatalf("direct openConvoyStoreByIDAt exit = %d (stderr=%q)", openCode, directErr.String())
			}
			directCode := doConvoyStatusWithJSON(context.Background(), nil, store, []string{convoy.ID}, tt.jsonOut, &directOut, &directErr)

			if routeCode != directCode {
				t.Errorf("exit codes differ: route = %d, direct = %d", routeCode, directCode)
			}
			if !bytes.Equal(routeOut.Bytes(), directOut.Bytes()) {
				t.Errorf("stdout bytes differ:\nrouted:  %q\ndirect:  %q", routeOut.String(), directOut.String())
			}
			if !bytes.Equal(routeErr.Bytes(), directErr.Bytes()) {
				t.Errorf("stderr bytes differ:\nrouted: %q\ndirect: %q", routeErr.String(), directErr.String())
			}
		})
	}
}
