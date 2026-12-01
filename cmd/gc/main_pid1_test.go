package main

import (
	"bytes"
	"io"
	"os"
	"slices"
	"testing"
)

// stubPID1 replaces the PID-1 predicate and init runner for one test.
func stubPID1(t *testing.T, isInit bool, runner func(argv []string, stderr io.Writer) int) {
	t.Helper()
	prevIsInit, prevRunner := gcRunsAsPID1, runPID1Init
	t.Cleanup(func() { gcRunsAsPID1, runPID1Init = prevIsInit, prevRunner })
	gcRunsAsPID1 = func() bool { return isInit }
	runPID1Init = runner
}

// As PID 1, gc hands the whole command line to the init and returns its exit
// code without running the command in-process.
func TestMainExitCodeRunsAsInitWhenPID1(t *testing.T) {
	var gotArgv []string
	gotStderr := io.Writer(nil)
	stubPID1(t, true, func(argv []string, stderr io.Writer) int {
		gotArgv = argv
		gotStderr = stderr
		return 42
	})
	var stdout, stderr bytes.Buffer
	if code := mainExitCode([]string{"version"}, &stdout, &stderr); code != 42 {
		t.Fatalf("mainExitCode(version) = %d, want the init's 42", code)
	}
	if want := []string{os.Args[0], "version"}; !slices.Equal(gotArgv, want) {
		t.Fatalf("init argv = %q, want %q", gotArgv, want)
	}
	if gotStderr != &stderr {
		t.Fatalf("init stderr is not mainExitCode's stderr")
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty: the command must run in the worker, not in the init", stdout.String())
	}
}

// Off PID 1 (a host, a systemd unit, or a container behind tini, --init or a
// pause process), gc runs the command in-process and never starts the init.
func TestMainExitCodeStaysInProcessWhenNotPID1(t *testing.T) {
	initCalled := false
	stubPID1(t, false, func([]string, io.Writer) int {
		initCalled = true
		return 42
	})
	var stdout, stderr bytes.Buffer
	if code := mainExitCode([]string{"version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("mainExitCode(version) = %d, want 0\nstderr:\n%s", code, stderr.String())
	}
	if initCalled {
		t.Fatalf("the PID-1 init ran for a gc that is not PID 1")
	}
	if stdout.Len() == 0 {
		t.Fatalf("version printed nothing: the command did not run in-process\nstderr:\n%s", stderr.String())
	}
}
