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
	return runPID1InitWith(os.Executable, argv, stderr)
}

// runPID1InitWith is runPID1Init with the lookup of gc's own executable
// injected. A gc that cannot find itself cannot start its worker, so it
// reports why, with the external-init remedy, and fails.
func runPID1InitWith(executable func() (string, error), argv []string, stderr io.Writer) int {
	exe, err := executable()
	if err != nil {
		pid1.ReportStartFailure(stderr, argv[0], fmt.Errorf("resolving gc executable: %w", err))
		return 1
	}
	return pid1.Run(pid1.Spec{Path: exe, Args: argv, Env: os.Environ(), Stderr: stderr})
}
