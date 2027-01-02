//go:build linux || darwin

package proctable

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/runtime"
)

// KillRuntime terminates a runtime the process-table scan found. The runtime's
// root leads a process group, and KillByPID signals that group, so the root's
// PID reaches the whole tree and the kill waits for the members captured from
// it when the kill began. KillByPID reads the target's start identity itself;
// the Unix scan does not record one yet.
func KillRuntime(live runtime.LiveRuntime) error {
	return KillByPID(live.PID)
}

// RescanAfterTermination is false here: the group signal reaches every process
// still in the runtime's group, whether or not its parent has exited, so
// terminating the roots a scan found surfaces no new ones.
const RescanAfterTermination = false

// KillByPID terminates pid with SIGTERM, then SIGKILL after
// runtime.ManagedProcessStopGrace, then waits (bounded by
// runtime.ManagedProcessReapGrace) for the process to be confirmed dead — gone
// or a zombie — before returning. When pid leads a process group, the process
// is not dead until every member captured from that group when the kill began
// is dead too, or has left the group: a member still shutting down after the
// leader has exited keeps the kill waiting. If the process table cannot be
// read, only the leader is confirmed (see [originalGroup]).
// Already-gone processes are success. A process
// that survives its own SIGKILL past the reap grace (e.g. wedged in D-state
// under I/O) yields an error so callers can refuse to start a name-reused
// replacement that would race it for the same work.
func KillByPID(pid int) error {
	// Capture the target's start-time identity BEFORE signaling. During the
	// post-SIGKILL reap wait the PID can be reaped and recycled to an unrelated
	// process; without this, a recycled PID reads as "still alive" and we would
	// wrongly report a target that is actually gone as not-confirmed-dead,
	// spuriously refusing a legitimate Start. StartTime reads /proc where it
	// exists and falls back to ps elsewhere, so it is empty only when neither
	// mechanism can answer, in which case runLive falls back to plain liveness
	// — current behavior preserved.
	termLive, runLive := killLivenessFuncsForPID(pid)
	return killByPID(
		pid,
		syscall.Kill,
		termLive,
		runLive,
		runtime.ManagedProcessStopGrace,
		runtime.ManagedProcessReapGrace,
	)
}

// KillByPIDIdentity is KillByPID bound to the process a scan reported: it
// signals only while pid's start identity (ProcessIdentity) still equals
// identity, so a PID recycled since the scan is never signaled. A changed
// identity means the scanned process is gone, which is success, as is a pid
// that no longer exists ([runtime.ProcessTableScanner.TerminateRuntime]); an
// identity that cannot be read is an error. An empty identity falls back to
// KillByPID's own capture.
//
// The liveness probes are bound before the identity check, so a recycle
// between the check and a signal reads as the target's death and sends nothing.
func KillByPIDIdentity(pid int, identity string) error {
	if identity == "" {
		return KillByPID(pid)
	}
	return killByPIDIdentity(pid, identity, ProcessIdentity, syscall.Kill)
}

// killByPIDIdentity is KillByPIDIdentity with its identity read and signal
// injected, so the refusal can be tested without signaling anything.
func killByPIDIdentity(pid int, identity string, readIdentity func(int) (string, error), kill func(int, syscall.Signal) error) error {
	termLive, runLive := killLivenessFuncsForPID(pid)
	current, err := readIdentity(pid)
	switch {
	case errors.Is(err, ErrProcessGone):
		return nil
	case err != nil:
		return fmt.Errorf("proctable: re-reading start identity of PID %d: %w", pid, err)
	case current != identity:
		// The PID was recycled: the scanned process is gone.
		return nil
	}
	return killByPID(
		pid,
		kill,
		termLive,
		runLive,
		runtime.ManagedProcessStopGrace,
		runtime.ManagedProcessReapGrace,
	)
}

// killLivenessFuncsForPID builds the two liveness probes KillByPID signals
// against, both bound to the target's start-time identity captured up front.
//
// Extracted so the IDENTITY BINDING itself is testable: both probes must report
// false for a different live PID, which is what stops a recycled PID from
// receiving a process-group SIGKILL. A version that returns bare existence
// checks passes every process-level test and still ships the bug.
//
// A probe also reads the target as live while an ORIGINAL member of the group
// it led is still runnable (see [originalGroup]): the leader can exit on SIGTERM
// and be reaped while another member is still in its own shutdown, and the
// target is not dead until that member is.
func killLivenessFuncsForPID(pid int) (termLive, runLive func(int) bool) {
	startTime, _ := pidutil.StartTime(pid)
	group := &originalGroup{leader: pid, leaderStart: startTime}
	// The group is asked first: its capture must run on the first probe,
	// while the leader is still live, and a leader-first || would skip it.
	return func(p int) bool { return group.anyLive(p) || pidAliveWithIdentity(p, startTime) },
		func(p int) bool { return group.anyLive(p) || pidutil.AliveWithStartTime(p, startTime) }
}

// originalGroup is the set of processes that were in the process group the
// kill target led when the first liveness probe ran, each held by its own start
// identity. Probes run from one goroutine, one after another.
//
// Members are captured only while the leader is live under its bound identity,
// so a PID that has already been recycled owns no members. A member counts as
// live only while it is the same process, is not a zombie, and still has the
// leader's PID as its group: once every original member is gone or has left,
// the group number may name an unrelated group, and no probe reads it as ours,
// so no signal is sent to it. A process that joins the group after the capture
// receives the group signals but is not waited for. If the process table cannot
// be read, no members are captured and only the leader is confirmed.
type originalGroup struct {
	leader      int
	leaderStart string
	captured    bool
	members     []ProcessRecord
}

// anyLive reports whether pid is the group's leader and an original member of
// its group other than the leader is still runnable.
func (g *originalGroup) anyLive(pid int) bool {
	if pid != g.leader {
		return false
	}
	if !g.captured {
		g.capture()
	}
	for _, m := range g.members {
		if g.memberLive(m) {
			return true
		}
	}
	return false
}

// capture records the members of the leader's group, if the leader is live
// under its bound identity.
func (g *originalGroup) capture() {
	g.captured = true
	if g.leaderStart == "" || !pidAliveWithIdentity(g.leader, g.leaderStart) {
		return
	}
	records, err := SnapshotProcessTree()
	if err != nil {
		return
	}
	for _, r := range records {
		if r.PGID == g.leader && r.PID != g.leader {
			g.members = append(g.members, r)
		}
	}
}

// memberLive reports whether m is still the same runnable process and still in
// the leader's group.
func (g *originalGroup) memberLive(m ProcessRecord) bool {
	if !pidutil.Alive(m.PID) {
		return false
	}
	if identity, err := ProcessIdentity(m.PID); errors.Is(err, ErrProcessGone) || err == nil && identity != m.StartTime {
		return false
	}
	pgid, err := syscall.Getpgid(m.PID)
	return err == nil && pgid == g.leader
}

// pidAliveWithIdentity is the cheap kill(0) liveness used across the SIGTERM
// grace, plus recycled-PID protection.
//
// The bare kill(0) form was pure existence with zero identity, and it is what
// gates the SIGKILL wave: a target that answered SIGTERM and was reaped, whose
// PID was then recycled by an unrelated process before the grace expired, still
// read as "alive" — so SIGKILL was sent to it. signalPIDWith tries kill(-pid)
// first, so if the recycled PID happens to lead a process group (every tmux pane
// command and every Setpgid'd daemon does) the entire unrelated group dies and
// the call returns success. Validating the start-time identity on every poll
// means a recycled PID reads as dead, waitUntil succeeds, and no second wave is
// ever sent.
//
// Zombie semantics are preserved deliberately: this keeps kill(0)'s view, in
// which a zombie still counts as live, matching the pre-existing SIGTERM-grace
// behavior. Only the identity check is added. An unreadable or absent start time
// keeps the conservative "still alive" answer rather than inventing a death.
func pidAliveWithIdentity(pid int, startTime string) bool {
	if !pidAlive(pid) {
		return false
	}
	if startTime == "" {
		return true
	}
	current, err := pidutil.StartTime(pid)
	if err != nil {
		return true
	}
	return current == startTime
}

// killByPID is the signal/confirm core with its syscalls injected so the
// confirmed-dead-before-return contract can be unit-tested without real
// processes. termLive is the cheap kill(0) liveness used during the SIGTERM
// grace window (a zombie still counts as live here, matching prior behavior).
// runLive reports whether the process is still runnable — false once it is gone
// or a zombie, since a zombie can no longer execute and therefore cannot race a
// replacement.
func killByPID(
	pid int,
	kill func(int, syscall.Signal) error,
	termLive func(int) bool,
	runLive func(int) bool,
	grace, reapGrace time.Duration,
) error {
	if pid <= 1 {
		return fmt.Errorf("proctable: refusing to kill PID %d", pid)
	}
	if !termLive(pid) {
		return nil
	}
	if err := signalPIDWith(pid, syscall.SIGTERM, kill); err != nil {
		return fmt.Errorf("signal PID %d with SIGTERM: %w", pid, err)
	}
	if waitUntil(func() bool { return !termLive(pid) }, grace) {
		return nil
	}
	// Re-validate identity immediately before the second wave. waitUntil's last
	// poll already implies this, but the check is written out because it is a
	// contract, not an optimization: every signal wave is preceded by a fresh
	// identity read, so a PID reaped and recycled between the poll and the signal
	// cannot receive a process-group SIGKILL.
	if !termLive(pid) {
		return nil
	}
	if err := signalPIDWith(pid, syscall.SIGKILL, kill); err != nil {
		return fmt.Errorf("signal PID %d with SIGKILL: %w", pid, err)
	}
	if waitUntil(func() bool { return !runLive(pid) }, reapGrace) {
		return nil
	}
	return fmt.Errorf("proctable: PID %d still runnable %s after SIGKILL (not confirmed dead)", pid, reapGrace)
}

// waitUntil polls done at 25ms until it reports true or timeout elapses,
// returning done's final result. Checked once up front so a zero timeout still
// observes an already-satisfied condition.
func waitUntil(done func() bool, timeout time.Duration) bool {
	if done() {
		return true
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			return done()
		case <-ticker.C:
			if done() {
				return true
			}
		}
	}
}

func signalPIDWith(pid int, sig syscall.Signal, kill func(int, syscall.Signal) error) error {
	if err := kill(-pid, sig); err == nil {
		return nil
	}
	err := kill(pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
