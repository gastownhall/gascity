//go:build integration && !windows

package boxchannel

import (
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/gastownhall/gascity/internal/testutil"
)

const signalFixtureMarker = "__boxchannel_signal_fixture"

func TestBoxSignalChildFixture(_ *testing.T) {
	for i, arg := range os.Args {
		if arg != signalFixtureMarker {
			continue
		}
		dir := os.Args[i+1]
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
		if err := os.WriteFile(filepath.Join(dir, "ready"), []byte("signal handler installed"), 0o600); err != nil {
			os.Exit(90)
		}
		sig := <-signals
		if err := os.WriteFile(filepath.Join(dir, "received"), []byte(sig.String()), 0o600); err != nil {
			os.Exit(91)
		}
		if sig == os.Interrupt {
			os.Exit(43)
		}
		os.Exit(42)
	}
}

func TestSupervisorForwardsTermAndInterruptToChild(t *testing.T) {
	for _, sig := range []os.Signal{syscall.SIGTERM, os.Interrupt} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			watcher, err := fsnotify.NewWatcher()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = watcher.Close() }()
			if err := watcher.Add(dir); err != nil {
				t.Fatal(err)
			}
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
			defer cancel()
			forward := make(chan os.Signal, 1)
			done := make(chan struct {
				code int
				err  error
			}, 1)
			go func() {
				code, err := Supervise(ctx, []string{executable, "-test.run=^TestBoxSignalChildFixture$", "--", signalFixtureMarker, dir}, io.Discard, io.Discard, forward)
				done <- struct {
					code int
					err  error
				}{code, err}
			}()
		ready:
			for {
				select {
				case event := <-watcher.Events:
					if filepath.Base(event.Name) == "ready" {
						break ready
					}
				case err := <-watcher.Errors:
					t.Fatal(err)
				case result := <-done:
					t.Fatalf("supervisor returned before child readiness: exit=%d err=%v", result.code, result.err)
				case <-ctx.Done():
					t.Fatal("supervised child never installed its signal handler")
				}
			}
			forward <- sig
			select {
			case result := <-done:
				want := 42
				if sig == os.Interrupt {
					want = 43
				}
				if result.err != nil || result.code != want {
					t.Fatalf("forwarded signal lost child status: exit=%d err=%v want=%d", result.code, result.err, want)
				}
			case <-ctx.Done():
				t.Fatal("supervisor did not forward signal or wait for child exit")
			}
			received, err := os.ReadFile(filepath.Join(dir, "received"))
			if err != nil || string(received) != sig.String() {
				t.Fatalf("child did not observe the requested signal: got=%q err=%v", received, err)
			}
		})
	}
}
