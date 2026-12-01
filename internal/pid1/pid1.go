// Package pid1 lets gc act as a minimal init when it is PID 1 of a PID
// namespace, the way `gc supervisor run` is a container entrypoint.
//
// PID 1 adopts every orphan in its namespace, and only PID 1 can reap them:
// bd and dolt release a detached send-metrics child after each command, so a
// gc that is PID 1 and never waits on processes it did not start fills the
// namespace with zombies until fork fails. Run splits the process in two:
// the init re-executes the same gc command as its only child, the worker,
// and reaps every adopted orphan with wait4(-1) until the worker exits.
//
// The init starts exactly one child and runs nothing else, so its wait4(-1)
// can only collect the worker and adopted orphans, never an exit status that
// an os/exec Wait in gc is waiting for: every gc child belongs to the worker.
// PR_SET_CHILD_SUBREAPER is not set, because PID 1 is the namespace's reaper
// already; Run works under a subreaper too, which is how its tests run it.
package pid1

import "io"

// Spec describes the worker that Run starts and supervises.
type Spec struct {
	// Path is the executable the worker runs.
	Path string
	// Args is the worker's argv, including argv[0].
	Args []string
	// Env is the worker's environment.
	Env []string
	// Stderr receives the init's own diagnostics.
	Stderr io.Writer
}
