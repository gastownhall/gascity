//go:build unix

package subprocess

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// Adapted from @kyoto-bonsai's reproducer and fix discussion:
// https://github.com/gastownhall/gascity/pull/9983#issuecomment-7662032150
// https://github.com/gastownhall/gascity/pull/9983#issuecomment-7968358916
// A Stop that untracks its incarnation before teardown must not strand that
// incarnation's identity when a replacement Start fails before reseeding it.
func TestStopRacingFailedStartClearsIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canceled bool
		reseeded bool
	}{
		{name: "staging_error"},
		{name: "canceled_context", canceled: true},
		{name: "preserve_reseeded_identity", reseeded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProvider(t)
			rec := newRecordingStart(p)
			rec.killAllAtCleanup(t)
			const name = "restarting"
			if err := p.Start(context.Background(), name, runtime.Config{Command: cmdSleepLongExec, Env: identityEnv}); err != nil {
				t.Fatalf("Start old incarnation: %v", err)
			}
			p.mu.Lock()
			old := p.procs[name]
			p.mu.Unlock()
			if old == nil {
				t.Fatal("Start succeeded without a tracked incarnation")
			}
			for key, want := range identityEnv {
				if got, err := p.GetMeta(name, key); err != nil || got != want {
					t.Fatalf("old identity %s = %q, %v; want %q", key, got, err, want)
				}
			}

			stopEntered, stopRelease := make(chan struct{}), make(chan struct{})
			dialEntered, dialRelease := make(chan struct{}), make(chan struct{})
			var releaseStopOnce, releaseDialOnce, dialOnce sync.Once
			releaseStop := func() { releaseStopOnce.Do(func() { close(stopRelease) }) }
			releaseDial := func() { releaseDialOnce.Do(func() { close(dialRelease) }) }
			stopDone, startDone := make(chan struct{}), make(chan struct{})
			var stopErr, startErr error
			startLaunched := false
			previousHook := testHookBeforeStopTeardown
			testHookBeforeStopTeardown = func(stopping string) {
				if stopping == name {
					close(stopEntered)
					<-stopRelease
				}
			}
			realDial := p.ops.dial
			p.ops.dial = func(network, addr string, timeout time.Duration) (net.Conn, error) {
				if addr == p.sockPath(name) {
					dialOnce.Do(func() {
						close(dialEntered)
						<-dialRelease
					})
				}
				return realDial(network, addr, timeout)
			}
			t.Cleanup(func() {
				releaseStop()
				releaseDial()
				waitClosed(t, stopDone, "Stop cleanup")
				if startLaunched {
					waitClosed(t, startDone, "replacement Start cleanup")
				}
				testHookBeforeStopTeardown = previousHook
			})
			go func() {
				defer close(stopDone)
				stopErr = p.Stop(name)
			}()
			waitClosed(t, stopEntered, "Stop to untrack the old incarnation")

			// Both valid repair shapes remain possible: serialize Start behind
			// Stop, or let a failed Start clean up the old identity. Inspect the
			// existing reservation only to choose the synchronization barrier;
			// final sidecar assertions do not require either implementation.
			p.mu.Lock()
			_, tracked := p.procs[name]
			stopReserved := p.stopping[name] != nil
			p.mu.Unlock()
			if tracked {
				t.Fatal("Stop teardown hook ran before the old incarnation was untracked")
			}

			work := t.TempDir()
			source := filepath.Join(work, "source")
			if err := os.WriteFile(source, []byte("overlay"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, "not-a-directory"), []byte("file"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			startLaunched = true
			go func() {
				defer close(startDone)
				startErr = p.Start(ctx, name, runtime.Config{
					Command: cmdSleepLongExec,
					Env: map[string]string{
						"GC_SESSION_ID":     "failed-replacement-session",
						"GC_INSTANCE_TOKEN": "failed-replacement-token",
					},
					WorkDir:   work,
					CopyFiles: []runtime.CopyEntry{{Src: source, RelDst: "not-a-directory/overlay"}},
				})
			}()
			if !stopReserved {
				waitClosed(t, dialEntered, "replacement reservation and socket probe")
				t.Log("replacement reserved the untracked name before Stop teardown")
			}

			// A different name remains usable while teardown and the replacement
			// are pending; its metadata must also survive the old reap.
			const other = "unrelated-session"
			if err := runGuarded(t, "independent-name Stop", func() error { return p.Stop(other) }); err != nil {
				t.Fatalf("Stop unrelated name: %v", err)
			}
			if err := p.SetMeta(other, "GC_INSTANCE_TOKEN", "unrelated-token"); err != nil {
				t.Fatal(err)
			}
			newIdentity := map[string]string{"GC_SESSION_ID": "new-owner-session", "GC_INSTANCE_TOKEN": "new-owner-token"}
			if tc.reseeded {
				otherProvider := NewProviderWithDir(p.dir)
				if err := otherProvider.persistStartMetadata(name, newIdentity); err != nil {
					t.Fatalf("reseed identity from another provider: %v", err)
				}
			}
			releaseStop()
			waitClosed(t, old.reaped, "old incarnation reap")
			waitClosed(t, stopDone, "Stop result")
			if stopErr != nil {
				t.Fatalf("Stop old incarnation: %v", stopErr)
			}
			releaseDial()
			select {
			case <-startDone:
			case <-time.After(testutil.ExecRaceTimeout):
				t.Fatal("replacement Start did not finish after teardown and probe release")
			}
			if tc.canceled {
				if !errors.Is(startErr, context.Canceled) {
					t.Fatalf("replacement Start = %v, want context.Canceled", startErr)
				}
			} else if startErr == nil || !strings.Contains(startErr.Error(), "staging workdir") {
				t.Fatalf("replacement Start = %v, want a staging error before process creation", startErr)
			}
			if got := len(rec.started()); got != 1 {
				t.Errorf("processes started = %d, want only the old incarnation", got)
			}
			for key := range identityEnv {
				want := ""
				if tc.reseeded {
					want = newIdentity[key]
				}
				if got, err := p.GetMeta(name, key); err != nil || got != want {
					t.Errorf("identity after Stop and failed Start: %s = %q, %v; want %q", key, got, err, want)
				}
			}
			if got, err := p.GetMeta(other, "GC_INSTANCE_TOKEN"); err != nil || got != "unrelated-token" {
				t.Errorf("unrelated identity = %q, %v; want unrelated-token", got, err)
			}
			for _, path := range []string{p.sockPath(name), p.sockNamePath(name)} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Errorf("socket artifact after teardown: %s: %v", path, err)
				}
			}
			p.mu.Lock()
			_, tracked = p.procs[name]
			_, starting := p.starting[name]
			_, stopping := p.stopping[name]
			_, hasWorkDir := p.workDirs[name]
			p.mu.Unlock()
			if tracked || starting || stopping || hasWorkDir {
				t.Errorf("failed replacement left state: tracked=%v starting=%v stopping=%v workdir=%v", tracked, starting, stopping, hasWorkDir)
			}
		})
	}
}

// A Start waiting out a Stop of its name gives up when its ctx ends: the Stop
// reservation must not hold a caller past its deadline.
func TestStartWaitingOnStopHonorsContext(t *testing.T) {
	p := newTestProvider(t)
	rec := newRecordingStart(p)
	rec.killAllAtCleanup(t)
	const name = "restarting"
	cfg := runtime.Config{Command: cmdSleepLongExec, Env: identityEnv}
	if err := p.Start(context.Background(), name, cfg); err != nil {
		t.Fatalf("Start old incarnation: %v", err)
	}

	stopEntered, stopRelease := make(chan struct{}), make(chan struct{})
	previousHook := testHookBeforeStopTeardown
	testHookBeforeStopTeardown = func(string) {
		close(stopEntered)
		<-stopRelease
	}
	stopped := make(chan error, 1)
	go func() { stopped <- p.Stop(name) }()
	t.Cleanup(func() {
		close(stopRelease)
		if err := <-stopped; err != nil {
			t.Errorf("Stop old incarnation: %v", err)
		}
		testHookBeforeStopTeardown = previousHook
	})
	waitClosed(t, stopEntered, "Stop to untrack the old incarnation")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := runGuarded(t, "Start behind a paused Stop", func() error { return p.Start(ctx, name, cfg) })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Start behind a paused Stop = %v, want context.DeadlineExceeded", err)
	}
	if got := len(rec.started()); got != 1 {
		t.Errorf("processes started = %d, want only the old incarnation", got)
	}
}
