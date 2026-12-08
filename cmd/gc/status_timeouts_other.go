//go:build !windows

package main

import "time"

// statusProviderCallTimeoutDefault bounds one runtime-provider call made for a
// status read. A call to a subprocess-backed provider (tmux, herdr) is a
// fork+exec, which takes well over 50 ms on a loaded host, and a liveness
// observation can make several. The bound leaves a call that is merely slow to
// start its processes a real answer instead of an unknown.
const statusProviderCallTimeoutDefault = 500 * time.Millisecond

// statusObservationTimeoutDefault bounds the observation of one session for a
// status read: a session-store read plus at least two bounded provider calls
// (liveness, then last activity).
const statusObservationTimeoutDefault = 2 * time.Second
