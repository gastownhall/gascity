//go:build linux || darwin

package proctable

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/pidutil"
)

func TestKillByPIDRefusesLowPIDs(t *testing.T) {
	for _, pid := range []int{-1, 0, 1} {
		if err := KillByPID(pid); err == nil {
			t.Errorf("KillByPID(%d) succeeded, want error", pid)
		}
	}
}

func TestKillByPIDAlreadyGoneIsSuccess(t *testing.T) {
	// Spawn a short-lived process and wait for it to exit, then try to kill it.
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatalf("spawning test process: %v", err)
	}
	pid := cmd.ProcessState.Pid()
	// Process is already gone. KillByPID should return nil (ESRCH → success).
	if err := KillByPID(pid); err != nil {
		t.Fatalf("KillByPID(%d) for already-dead process: %v", pid, err)
	}
}

func TestSignalPIDGroupThenFallback(t *testing.T) {
	var got []int
	err := signalPIDWith(12345, syscall.SIGTERM, func(pid int, sig syscall.Signal) error {
		if sig != syscall.SIGTERM {
			t.Fatalf("signal = %v, want SIGTERM", sig)
		}
		got = append(got, pid)
		if pid < 0 {
			return syscall.ESRCH
		}
		return nil
	})
	if err != nil {
		t.Fatalf("signalPIDWith(): %v", err)
	}
	want := []int{-12345, 12345}
	if len(got) != len(want) {
		t.Fatalf("signal calls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("signal calls = %v, want %v", got, want)
		}
	}
}

func TestSignalPIDGroupSuccessSkipsFallback(t *testing.T) {
	var got []int
	err := signalPIDWith(12345, syscall.SIGTERM, func(pid int, sig syscall.Signal) error {
		if sig != syscall.SIGTERM {
			t.Fatalf("signal = %v, want SIGTERM", sig)
		}
		got = append(got, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("signalPIDWith(): %v", err)
	}
	want := []int{-12345}
	if !slices.Equal(got, want) {
		t.Fatalf("signal calls = %v, want %v", got, want)
	}
}

// TestKillByPIDConfirmedDeadBeforeReturn drives the injected core: a process
// still runnable after SIGKILL (e.g. wedged in D-state) must yield an error so
// a caller can refuse to start a racing replacement, while one that becomes
// dead (gone or zombie) after SIGKILL returns nil.
func TestKillByPIDConfirmedDeadBeforeReturn(t *testing.T) {
	t.Run("survives SIGKILL -> error", func(t *testing.T) {
		var signals []syscall.Signal
		kill := func(_ int, sig syscall.Signal) error {
			// Record every delivery attempt. signalPIDWith signals the process
			// group (negative pid) first and returns on success, so with this
			// always-succeeding fake these are the group deliveries; the
			// assertion below only checks the final escalation is SIGKILL.
			signals = append(signals, sig)
			return nil
		}
		termLive := func(int) bool { return true } // never exits on SIGTERM
		runLive := func(int) bool { return true }  // survives SIGKILL too
		err := killByPID(4321, kill, termLive, runLive, 5*time.Millisecond, 5*time.Millisecond)
		if err == nil {
			t.Fatal("killByPID returned nil for a process that survived SIGKILL")
		}
		if !strings.Contains(err.Error(), "not confirmed dead") {
			t.Fatalf("error = %v, want 'not confirmed dead'", err)
		}
		if len(signals) == 0 || signals[len(signals)-1] != syscall.SIGKILL {
			t.Fatalf("signals = %v, want SIGKILL escalation", signals)
		}
	})

	t.Run("dies after SIGKILL -> nil", func(t *testing.T) {
		kill := func(int, syscall.Signal) error { return nil }
		termLive := func(int) bool { return true } // ignores SIGTERM
		var kills int
		runLive := func(int) bool {
			kills++
			return kills <= 1 // alive on first confirm poll, dead after
		}
		if err := killByPID(4321, kill, termLive, runLive, 5*time.Millisecond, time.Second); err != nil {
			t.Fatalf("killByPID: %v", err)
		}
	})

	t.Run("exits during SIGTERM grace -> no SIGKILL", func(t *testing.T) {
		var sawKill bool
		kill := func(_ int, sig syscall.Signal) error {
			if sig == syscall.SIGKILL {
				sawKill = true
			}
			return nil
		}
		var polls int
		termLive := func(int) bool {
			polls++
			return polls <= 1 // alive at entry, exits before grace elapses
		}
		runLive := func(int) bool { return false }
		if err := killByPID(4321, kill, termLive, runLive, time.Second, time.Second); err != nil {
			t.Fatalf("killByPID: %v", err)
		}
		if sawKill {
			t.Fatal("SIGKILL sent even though the process exited during grace")
		}
	})
}

func TestWaitUntilRespectsZeroTimeout(t *testing.T) {
	if !waitUntil(func() bool { return true }, 0) {
		t.Fatal("waitUntil should observe an already-satisfied condition at zero timeout")
	}
	if waitUntil(func() bool { return false }, 0) {
		t.Fatal("waitUntil should report false when the condition never holds at zero timeout")
	}
}

// TestKillLivenessFuncsAreIdentityBound pins the recycled-PID protection at the
// wiring, not just at the helper.
//
// The SIGTERM-grace probe used to be a bare kill(0) existence check, and it is
// what gates the SIGKILL wave: a target that answered SIGTERM and was reaped,
// whose PID was recycled before the grace expired, still read as "alive", so
// SIGKILL was sent to the new owner. signalPIDWith tries kill(-pid) first, so if
// that owner leads a process group — every tmux pane command and every Setpgid'd
// daemon does — the whole unrelated group dies and the call reports success.
//
// Both probes must therefore be bound to the ORIGINAL target's start-time
// identity: asked about a different live PID they must answer false. Restoring
// either to a bare existence check fails this.
func TestKillLivenessFuncsAreIdentityBound(t *testing.T) {
	self := os.Getpid()
	termLive, runLive := killLivenessFuncsForPID(self)

	if !termLive(self) {
		t.Error("termLive(self) = false; the probe must recognize its own target")
	}
	if !runLive(self) {
		t.Error("runLive(self) = false; the probe must recognize its own target")
	}

	// A live child with a start time distinct from ours stands in for a
	// recycled PID now owned by an unrelated process.
	recycled := startDistinctLiveProcess(t, self)
	if termLive(recycled) {
		t.Error("termLive reported a DIFFERENT live pid as our target: a recycled PID would receive a process-group SIGKILL")
	}
	if runLive(recycled) {
		t.Error("runLive reported a DIFFERENT live pid as our target")
	}
}

// startDistinctLiveProcess starts a long-lived child whose start-time identity
// differs from pid's, and returns the child's PID. Start times have clock-tick
// resolution on Linux (10ms) and one-second resolution through ps on darwin, so
// processes started close together share one. That is why PID 1 cannot stand
// in for "a different process": inside a fresh PID namespace (Bazel's
// linux-sandbox) init starts moments before the test binary and intermittently
// lands in the same tick, so the identity probe rightly answers "same
// process". A child that collides is discarded and another started.
func startDistinctLiveProcess(t *testing.T, pid int) int {
	t.Helper()
	own, err := pidutil.StartTime(pid)
	if err != nil || own == "" {
		t.Fatalf("start time of pid %d: %q, %v", pid, own, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		cmd := exec.Command("sleep", "60")
		if err := cmd.Start(); err != nil {
			t.Fatalf("start stand-in process: %v", err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		started, err := pidutil.StartTime(cmd.Process.Pid)
		if err != nil || started == "" {
			t.Fatalf("start time of stand-in pid %d: %q, %v", cmd.Process.Pid, started, err)
		}
		if started != own {
			return cmd.Process.Pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("every stand-in process shared pid %d's start time %q", pid, own)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Kills: a kill not bound to the scanned process, or one that never kills.
// A changed start identity (a recycled PID: the scanned process is gone) and
// a gone PID are success without a signal; an unreadable identity is an error
// without a signal. Those signals are recorded, never sent. A matching
// identity kills a real child.
func TestKillByPIDIdentityRefusesRecycledPID(t *testing.T) {
	self := os.Getpid()
	for _, tc := range []struct {
		name    string
		read    func(int) (string, error)
		wantErr string
	}{
		{name: "recycled", read: func(int) (string, error) { return "999", nil }},
		{name: "unreadable", read: func(int) (string, error) { return "", errors.New("EIO") }, wantErr: "re-reading start identity"},
		{name: "gone", read: func(pid int) (string, error) { return "", fmt.Errorf("%w: PID %d", ErrProcessGone, pid) }},
	} {
		var signaled []string
		kill := func(pid int, sig syscall.Signal) error {
			signaled = append(signaled, fmt.Sprintf("%d:%v", pid, sig))
			return nil
		}
		err := killByPIDIdentity(self, "123", tc.read, kill)
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s: killByPIDIdentity = %v, want %q", tc.name, err, tc.wantErr)
		}
		if len(signaled) != 0 {
			t.Errorf("%s: signaled %v, want none", tc.name, signaled)
		}
	}

	t.Run("matching identity kills", func(t *testing.T) {
		child := startDistinctLiveProcess(t, self)
		identity, err := ProcessIdentity(child)
		if err != nil {
			t.Fatalf("ProcessIdentity(child): %v", err)
		}
		// KillByPIDIdentity returns nil only once the child is confirmed
		// dead: gone, or a zombie that can no longer run.
		if err := KillByPIDIdentity(child, identity); err != nil {
			t.Fatalf("KillByPIDIdentity(child, its identity) = %v, want nil", err)
		}
		if pidutil.Alive(child) {
			t.Fatalf("child %d still runnable after KillByPIDIdentity with its own identity", child)
		}
	})
}

// startOriginalGroup builds the shape a runtime's group has once its leader
// exits: an explicit leader (`sleep 60`, leading a process group of its own) and
// one member (`sh -c memberScript`) joined to that group, with no `sh -c`
// wrapper deciding who leads. It returns once the member has printed "ready",
// which memberScript must do only after installing its SIGTERM disposition:
// signaling earlier would just kill it. The harness reaps the leader, as the
// Provider's monitor reaps a runtime's root, and leaderReaped closes when it
// has; the member stays unreaped until cleanup, which kills the whole group.
func startOriginalGroup(t *testing.T, memberScript string) (leaderPID, memberPID int, leaderReaped <-chan struct{}) {
	t.Helper()
	leader := exec.Command("sleep", "60")
	leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := leader.Start(); err != nil {
		t.Fatalf("start group leader: %v", err)
	}
	leaderPID = leader.Process.Pid
	reaped := make(chan struct{})
	go func() {
		_ = leader.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		_ = leader.Process.Kill()
		<-reaped
	})

	member := exec.Command("sh", "-c", memberScript)
	member.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: leaderPID}
	ready, err := member.StdoutPipe()
	if err != nil {
		t.Fatalf("member stdout: %v", err)
	}
	if err := member.Start(); err != nil {
		t.Fatalf("start group member: %v", err)
	}
	memberPID = member.Process.Pid
	// The member is reaped only here, so even after it dies its zombie keeps the
	// group number reserved: this group SIGKILL, which also takes the member's
	// own children, cannot reach an unrelated group that reused the number.
	t.Cleanup(func() {
		_ = syscall.Kill(-leaderPID, syscall.SIGKILL)
		_ = member.Wait()
	})
	var line string
	if _, err := fmt.Fscanln(ready, &line); err != nil || line != "ready" {
		t.Fatalf("member readiness line = %q, %v", line, err)
	}

	if pgid, err := syscall.Getpgid(memberPID); err != nil || pgid != leaderPID {
		t.Fatalf("member pgid = %d, %v; want leader's group %d", pgid, err, leaderPID)
	}
	return leaderPID, memberPID, reaped
}

// Kills: a confirmation that reads only the group LEADER. A runtime's root leads
// its process group, and the group signal reaches every member, but a member can
// outlive the leader: the leader exits on SIGTERM and is reaped while another
// member is still inside its own SIGTERM handler. KillByPIDIdentity must not
// report the runtime dead while an original member of that group is still
// runnable.
//
// The member answers SIGTERM only after a delay of several poll ticks, so the
// leader is confirmed dead first.
func TestKillByPIDIdentityWaitsForOriginalGroupMembers(t *testing.T) {
	leaderPID, memberPID, _ := startOriginalGroup(t,
		`trap 'sleep 0.3; exit 0' TERM; echo ready; while true; do sleep 60 & wait $!; done`)
	identity, err := ProcessIdentity(leaderPID)
	if err != nil {
		t.Fatalf("ProcessIdentity(leader): %v", err)
	}

	if err := KillByPIDIdentity(leaderPID, identity); err != nil {
		t.Fatalf("KillByPIDIdentity(leader) = %v, want nil", err)
	}
	if pidutil.Alive(memberPID) {
		t.Fatalf("KillByPIDIdentity returned nil while group member %d of the killed group was still runnable", memberPID)
	}
}

// Kills: escalation reaches a group member that ignores SIGTERM. The leader exits
// on SIGTERM and is reaped, so a leader-only confirmation would report the
// runtime dead at once; the member is not dead, so the kill must hold out for the
// stop grace, send the group SIGKILL, and return nil only once the member is
// gone. The grace is a value the test feeds the code under test; the member never
// exits by itself, so nothing here depends on how long the kill takes.
func TestKillByPIDEscalatesToTheGroupForAMemberThatIgnoresSIGTERM(t *testing.T) {
	leaderPID, memberPID, _ := startOriginalGroup(t,
		`trap '' TERM; echo ready; while true; do sleep 60 & wait $!; done`)
	termLive, runLive := killLivenessFuncsForPID(leaderPID)
	var sent []syscall.Signal
	kill := func(pid int, sig syscall.Signal) error {
		sent = append(sent, sig)
		return syscall.Kill(pid, sig)
	}

	if err := killByPID(leaderPID, kill, termLive, runLive, 300*time.Millisecond, 10*time.Second); err != nil {
		t.Fatalf("killByPID = %v, want nil once the group is SIGKILLed", err)
	}
	if want := []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}; !slices.Equal(sent, want) {
		t.Errorf("signals sent = %v, want %v: the member ignores SIGTERM, so the group SIGKILL must follow", sent, want)
	}
	if pidutil.Alive(memberPID) {
		t.Errorf("killByPID returned nil while group member %d was still runnable", memberPID)
	}
}

// Kills: an original member that survives SIGKILL is not confirmed dead, even
// when the leader is long gone. The signals are swallowed so the member provably
// survives both waves, and the first probe runs while the leader is live, as
// KillByPID's does, so the group is captured before the leader is killed.
func TestKillByPIDReportsAGroupMemberThatSurvivesSIGKILL(t *testing.T) {
	leaderPID, memberPID, leaderReaped := startOriginalGroup(t,
		`trap '' TERM; echo ready; while true; do sleep 60 & wait $!; done`)
	termLive, runLive := killLivenessFuncsForPID(leaderPID)
	if !termLive(leaderPID) {
		t.Fatal("termLive(leader) = false while the leader is live")
	}
	if err := syscall.Kill(leaderPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill leader: %v", err)
	}
	<-leaderReaped

	var sent []syscall.Signal
	swallow := func(_ int, sig syscall.Signal) error {
		sent = append(sent, sig)
		return nil
	}
	err := killByPID(leaderPID, swallow, termLive, runLive, 50*time.Millisecond, 100*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "not confirmed dead") {
		t.Fatalf("killByPID = %v, want a not-confirmed-dead error while member %d is runnable", err, memberPID)
	}
	if want := []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}; !slices.Equal(sent, want) {
		t.Errorf("signals sent = %v, want %v", sent, want)
	}
}

// Kills: the facts that keep the group confirmation from waiting on, or aiming
// the SIGKILL wave at, the wrong process. A captured member reads as live only
// while it is the process that was captured (same start identity), is runnable,
// and still has the leader's PID as its group. Once the leader is gone, the
// leader's PID names a group only while a member is in it: a member that has
// left the group, or whose PID now belongs to another process, must read as
// gone, or the kill would keep waiting on it and then signal a group number it
// no longer holds.
func TestOriginalGroupMemberLiveIsBoundToIdentityAndGroup(t *testing.T) {
	self := os.Getpid()
	identity, err := ProcessIdentity(self)
	if err != nil {
		t.Fatalf("ProcessIdentity(self): %v", err)
	}
	group, err := syscall.Getpgid(self)
	if err != nil {
		t.Fatalf("Getpgid(self): %v", err)
	}
	// The test process stands in for the member: it is runnable and has a start
	// identity and a group, with no child to start, signal or wait for.
	for _, tc := range []struct {
		name   string
		leader int
		member ProcessRecord
		want   bool
	}{
		{name: "same process still in the leaders group", leader: group, member: ProcessRecord{PID: self, StartTime: identity}, want: true},
		{name: "member left the leaders group", leader: group + 1, member: ProcessRecord{PID: self, StartTime: identity}},
		{name: "pid now belongs to another process", leader: group, member: ProcessRecord{PID: self, StartTime: identity + "-recycled"}},
		{name: "member is gone", leader: group, member: ProcessRecord{PID: math.MaxInt32, StartTime: identity}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &originalGroup{leader: tc.leader}
			if got := g.memberLive(tc.member); got != tc.want {
				t.Errorf("memberLive(%+v) with leader %d = %v, want %v", tc.member, tc.leader, got, tc.want)
			}
		})
	}
}

// Kills: the group is asked only about its own leader, and answers from the
// members captured while the leader was live. Another PID, a recycled one
// included, is never answered from the group, and a group whose captured
// members are all gone has nothing left to wait for.
func TestOriginalGroupAnyLiveAnswersOnlyForTheLeader(t *testing.T) {
	self := os.Getpid()
	identity, err := ProcessIdentity(self)
	if err != nil {
		t.Fatalf("ProcessIdentity(self): %v", err)
	}
	group, err := syscall.Getpgid(self)
	if err != nil {
		t.Fatalf("Getpgid(self): %v", err)
	}
	live := ProcessRecord{PID: self, StartTime: identity}
	gone := ProcessRecord{PID: math.MaxInt32, StartTime: identity}

	// captured is set so the probe reads the members given here instead of
	// taking a process-table snapshot of its own.
	withLive := &originalGroup{leader: group, captured: true, members: []ProcessRecord{gone, live}}
	if !withLive.anyLive(group) {
		t.Error("anyLive(leader) = false while a captured member is still runnable in the group")
	}
	if withLive.anyLive(group + 1) {
		t.Error("anyLive answered for a PID that is not the leader: a recycled PID would read as the target")
	}
	allGone := &originalGroup{leader: group, captured: true, members: []ProcessRecord{gone}}
	if allGone.anyLive(group) {
		t.Error("anyLive(leader) = true with every captured member gone")
	}
	noMembers := &originalGroup{leader: group, captured: true}
	if noMembers.anyLive(group) {
		t.Error("anyLive(leader) = true with no captured members: only the leader itself is confirmed then")
	}
}
