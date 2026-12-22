//go:build !windows

package herdr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/testutil"
)

// awaitServerFact owns polling of the black-box child PID fixture and kernel
// process state: neither boundary exposes a completion notification to this test.
func awaitServerFact(t *testing.T, label string, observe func() (bool, string)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		done, last := observe()
		if done {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: last observation %s", label, last)
		case <-ticker.C:
		}
	}
}

func TestStartServerReapsItsChildOnExit(t *testing.T) {
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "child.pid")
	bin := filepath.Join(dir, "herdr")
	body := fmt.Sprintf("#!/bin/sh\nprintf '%%s' \"$$\" > %s\nexec sleep 300\n", shellquote.Quote(pidfile))
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	pid := 0
	t.Cleanup(func() {
		if pid <= 1 {
			return
		}
		// On RED the provider released this direct child. Collect it during
		// cleanup only, after the assertion has already observed the zombie.
		var status syscall.WaitStatus
		collected, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
		if collected == pid || errors.Is(err, syscall.ECHILD) {
			return
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_, _ = syscall.Wait4(pid, &status, 0, nil)
	})
	c := &client{session: "gctest-reap", cityRoot: dir, sockPath: filepath.Join(dir, "herdr.sock"), bin: bin}
	c.unixListening = func(string) (bool, error) { return false, nil }
	dials := 0
	c.dialUnix = func(context.Context, string) (net.Conn, error) {
		dials++
		if dials <= 2 {
			return nil, syscall.ECONNREFUSED
		}
		left, right := net.Pipe()
		_ = right.Close()
		return left, nil
	}
	started := make(chan error, 1)
	go func() { started <- c.startServer() }()
	awaitServerFact(t, "owned child PID", func() (bool, string) {
		data, err := os.ReadFile(pidfile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		parsed, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if parseErr == nil && parsed > 1 {
			pid = parsed
			return true, ""
		}
		return false, fmt.Sprintf("pidfile %q, read=%v parse=%v", data, err, parseErr)
	})
	select {
	case err := <-started:
		if err != nil {
			t.Fatalf("startServer: %v", err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("startServer blocked on the still-live child instead of returning readiness")
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("server child exited before signal: %v", err)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	awaitServerFact(t, "child exit collected", func() (bool, string) {
		err := syscall.Kill(pid, 0)
		return errors.Is(err, syscall.ESRCH), fmt.Sprintf("kill(%d, 0) = %v (a zombie still exists)", pid, err)
	})
}
