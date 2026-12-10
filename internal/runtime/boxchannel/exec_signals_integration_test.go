//go:build integration && linux

package boxchannel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gastownhall/gascity/internal/testutil"
)

const execSignalMarker = "__boxchannel_exec_signal_fixture"

func TestExecSignalChildFixture(_ *testing.T) {
	for i, arg := range os.Args {
		if arg != execSignalMarker {
			continue
		}
		mode, dir := os.Args[i+1], os.Args[i+2]
		terms := make(chan os.Signal, 1)
		signal.Notify(terms, syscall.SIGTERM)
		if err := os.WriteFile(filepath.Join(dir, "ready"), []byte("TERM handler installed"), 0o600); err != nil {
			os.Exit(90)
		}
		for range terms {
			if err := os.WriteFile(filepath.Join(dir, "term"), []byte("TERM received"), 0o600); err != nil {
				os.Exit(91)
			}
			if mode == "respect" {
				os.Exit(0)
			}
		}
	}
}

func awaitExecSignalFile(ctx context.Context, t *testing.T, watcher *fsnotify.Watcher, dir, name string, finished <-chan struct{}) {
	t.Helper()
	for {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case <-watcher.Events:
		case err := <-watcher.Errors:
			t.Fatal(err)
		case <-finished:
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Fatalf("exec returned before child lifecycle fact %q: %v", name, err)
			}
			return
		case <-ctx.Done():
			t.Fatalf("child lifecycle fact %q did not arrive: %v", name, ctx.Err())
		}
	}
}

func TestExecCancellationSignalsOwnedGroupThenKillsAfterControlledGrace(t *testing.T) {
	for _, mode := range []string{"respect", "ignore"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			watcher, err := fsnotify.NewWatcher()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = watcher.Close() }()
			if err := watcher.Add(dir); err != nil {
				t.Fatal(err)
			}
			life, stop := context.WithTimeout(context.Background(), 2*testutil.ExecRaceTimeout)
			defer stop()
			ctx, cancel := context.WithCancel(life)
			defer cancel()
			var pid atomic.Int64
			var processMu sync.Mutex
			var process *os.Process
			signals := make(chan os.Signal, 8)
			grace, timerStarted, timerStopped := make(chan time.Time, 1), make(chan time.Duration, 1), make(chan struct{})
			var stopOnce sync.Once
			options := execTestOptions()
			options.started = func(id int) {
				pid.Store(int64(id))
				owned, err := os.FindProcess(id)
				if err != nil {
					t.Errorf("retain handle to owned child: %v", err)
					return
				}
				processMu.Lock()
				process = owned
				processMu.Unlock()
			}
			options.signalGroup = func(target int, sig os.Signal) error {
				owned := int(pid.Load())
				group, err := syscall.Getpgid(owned)
				if err != nil {
					return fmt.Errorf("checking owned exec group: %w", err)
				}
				if owned <= 0 || target != -owned || group != owned {
					return fmt.Errorf("refusing signal outside owned exec group: target=%d child=%d group=%d", target, owned, group)
				}
				signals <- sig
				number, ok := sig.(syscall.Signal)
				if !ok {
					return errors.New("exec used a non-POSIX process-group signal")
				}
				return syscall.Kill(target, number)
			}
			options.graceTimer = func(delay time.Duration) (<-chan time.Time, func()) {
				timerStarted <- delay
				return grace, func() { stopOnce.Do(func() { close(timerStopped) }) }
			}
			finished := make(chan struct{})
			done := make(chan dispatchAnswer, 1)
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				result, err := runExec(ctx, []string{executable, "-test.run=^TestExecSignalChildFixture$", "--", execSignalMarker, mode, dir}, nil, options)
				done <- dispatchAnswer{result, err}
				close(finished)
			}()
			t.Cleanup(func() {
				cancel()
				select {
				case <-finished:
				default:
					select {
					case grace <- time.Time{}:
					default:
					}
				}
				select {
				case <-finished:
				case <-time.After(testutil.ExecRaceTimeout):
					t.Error("exec did not settle during owned-child cleanup")
					processMu.Lock()
					if process != nil {
						if err := process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
							t.Error(err)
						}
					}
					processMu.Unlock()
				}
				processMu.Lock()
				defer processMu.Unlock()
				if process != nil {
					if err := process.Release(); err != nil && !errors.Is(err, os.ErrProcessDone) {
						t.Error(err)
					}
				}
			})
			awaitExecSignalFile(life, t, watcher, dir, "ready", finished)
			cancel()
			select {
			case sig := <-signals:
				if sig != syscall.SIGTERM {
					t.Fatalf("first cancellation signal = %v, want TERM", sig)
				}
			case <-life.Done():
				t.Fatal("cancellation did not signal the process group")
			}
			awaitExecSignalFile(life, t, watcher, dir, "term", finished)
			if mode == "ignore" {
				select {
				case delay := <-timerStarted:
					if delay != options.cancelGrace {
						t.Fatalf("cancel timer = %v, want configured %v", delay, options.cancelGrace)
					}
				case <-life.Done():
					t.Fatal("TERM-ignoring child did not start the cancellation grace")
				}
				select {
				case sig := <-signals:
					t.Fatalf("signal %v arrived before controlled grace expiry", sig)
				default:
				}
				grace <- time.Time{}
				select {
				case sig := <-signals:
					if sig != syscall.SIGKILL {
						t.Fatalf("grace-expiry signal = %v, want KILL", sig)
					}
				case <-life.Done():
					t.Fatal("TERM-ignoring process group survived grace expiry")
				}
			}
			answer := awaitDispatchedAnswer(t, done)
			if !errors.Is(answer.err, errExecTimeout) {
				t.Fatalf("canceled child reported process exit/success instead of timeout: %v", answer.err)
			}
			processMu.Lock()
			owned := process
			processMu.Unlock()
			if owned == nil {
				t.Fatal("exec never published its owned child handle")
			}
			if _, err := owned.Wait(); err == nil {
				t.Error("exec returned without reaping its child; the test had to reap it")
			} else if !errors.Is(err, syscall.ECHILD) && !errors.Is(err, os.ErrProcessDone) {
				t.Errorf("checking completed child reaping: %v", err)
			}
			if mode == "respect" && len(signals) != 0 {
				t.Fatal("TERM-respecting child also received KILL")
			}
			if mode == "ignore" {
				select {
				case <-timerStopped:
				default:
					t.Error("completed cancellation leaked its grace timer")
				}
			}
		})
	}
}
