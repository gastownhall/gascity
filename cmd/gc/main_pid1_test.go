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
