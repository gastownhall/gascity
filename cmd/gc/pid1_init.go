package main

import (
	"fmt"
	"io"
	"os"

	"github.com/gastownhall/gascity/internal/pid1"
)

// gcRunsAsPID1 reports whether this gc process is PID 1 of its PID
// namespace, as when `gc supervisor run` is a container entrypoint.
var gcRunsAsPID1 = pid1.IsInit

// runPID1Init runs this gc as a minimal init: it re-executes the same gc
// command, argv, as its only child, reaps every orphan the namespace hands
// it, and returns the child's exit code.
var runPID1Init = func(argv []string, stderr io.Writer) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "gc: pid-1 init: resolving gc executable: %v\n", err) //nolint:errcheck // best-effort diagnostic
		return 1
	}
	return pid1.Run(pid1.Spec{Path: exe, Args: argv, Env: os.Environ(), Stderr: stderr})
}
