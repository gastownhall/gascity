package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

const (
	sessionConflictRetries   = 1
	sessionConflictBaseDelay = 250 * time.Millisecond
	sessionConflictMaxJitter = 250 * time.Millisecond
)

// sessionConflictRetry is one session lifecycle command's allowance of retries
// on a store write conflict, shared by every step the command runs.
type sessionConflictRetry struct{ used int }

// do runs step, and while it fails with a retryable conflict and the allowance
// lasts, waits a jittered delay and runs the whole step again, so the step
// re-reads what it writes over.
func (r *sessionConflictRetry) do(step func() error) error {
	err := step()
	for r.used < sessionConflictRetries && retryableSessionConflict(err) {
		r.used++
		time.Sleep(sessionConflictBaseDelay + rand.N(sessionConflictMaxJitter))
		err = step()
	}
	return err
}

// retryableSessionConflict reports whether repeating a session lifecycle step
// that failed with err is safe. A suspend that could not restore its row is
// not: a second round reads it as suspended and would not stop the runtime.
func retryableSessionConflict(err error) bool {
	return beads.IsRetryableConflict(err) && !errors.Is(err, session.ErrSuspendNotRestored)
}

// sessionErrorText is err as a session lifecycle command prints it: a conflict
// its retry did not clear reads as a busy store.
func sessionErrorText(err error) string {
	if retryableSessionConflict(err) {
		return fmt.Sprintf("session store busy (concurrent update, retried once): %v; run the command again", err)
	}
	return err.Error()
}
