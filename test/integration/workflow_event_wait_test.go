//go:build integration && unix

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
)

const (
	beadEventScanInterval       = 250 * time.Millisecond
	beadFallbackRefreshInterval = 200 * time.Millisecond
)

func waitForBeadCondition(t *testing.T, cityDir, beadID string, timeout time.Duration, predicate func(graphBead) bool) (graphBead, error) {
	t.Helper()

	eventLog := filepath.Join(cityDir, ".gc", "events.jsonl")
	offset := eventLogOffset(eventLog)

	if bead, err := tryShowBead(cityDir, beadID); err == nil {
		if predicate(bead) {
			return bead, nil
		}
	} else {
		t.Logf("bd show error before waiting for %s (retrying via events): %v", beadID, err)
	}

	eventTicker := time.NewTicker(beadEventScanInterval)
	defer eventTicker.Stop()
	refreshTicker := time.NewTicker(beadFallbackRefreshInterval)
	defer refreshTicker.Stop()
	timeoutTimer := time.NewTimer(timeout)
	defer timeoutTimer.Stop()

	for {
		shouldRefresh := false
		select {
		case <-timeoutTimer.C:
			return graphBead{}, context.DeadlineExceeded
		case <-refreshTicker.C:
			shouldRefresh = true
		case <-eventTicker.C:
			matched, newOffset, err := beadEventsMentionSubject(eventLog, offset, beadID)
			if err != nil {
				t.Logf("event log read error while waiting for %s (falling back to periodic refresh): %v", beadID, err)
				continue
			}
			offset = newOffset
			shouldRefresh = matched
		}
		if !shouldRefresh {
			continue
		}

		bead, err := tryShowBead(cityDir, beadID)
		if err != nil {
			t.Logf("bd show error while waiting for %s (retrying): %v", beadID, err)
			continue
		}
		if predicate(bead) {
			return bead, nil
		}
	}
}

func waitForBeadMetadataValue(t *testing.T, cityDir, beadID, key string, timeout time.Duration) (graphBead, string, error) {
	t.Helper()

	bead, err := waitForBeadCondition(t, cityDir, beadID, timeout, func(bead graphBead) bool {
		return metaValue(bead, key) != ""
	})
	if err != nil {
		return graphBead{}, "", err
	}
	return bead, metaValue(bead, key), nil
}

func beadEventsMentionSubject(path string, offset int64, subject string) (bool, int64, error) {
	evts, newOffset, err := events.ReadFrom(path, offset)
	if err != nil {
		return false, newOffset, err
	}
	for _, evt := range evts {
		if evt.Subject != subject {
			continue
		}
		switch evt.Type {
		case events.BeadCreated, events.BeadUpdated, events.BeadClosed:
			return true, newOffset, nil
		}
	}
	return false, newOffset, nil
}

func eventLogOffset(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// TestPromptQuerySetupTimeoutCoversProductWaits pins the setup deadline to the
// product's own wait budget (ga-dqu2v4kt): gc init and gc rig add wait up to
// config.DefaultStartReadyTimeout inside, and the rig-add reload queues behind
// the default mayor session start, so a smaller deadline fails on a loaded
// host whatever the diff. The upper bound keeps the deadline a real bound: a
// setup that truly hangs must still fail the test.
//
// It is declared in the last source file on purpose: rules_go shards tests
// round-robin in source order, so a test added earlier shifts the long tests
// after it (scripts/integration_shards_test.go).
func TestPromptQuerySetupTimeoutCoversProductWaits(t *testing.T) {
	if promptQuerySetupTimeout <= config.DefaultStartReadyTimeout {
		t.Errorf("promptQuerySetupTimeout = %s, want more than the product's own wait budget %s",
			promptQuerySetupTimeout, config.DefaultStartReadyTimeout)
	}
	if limit := 2 * config.DefaultStartReadyTimeout; promptQuerySetupTimeout > limit {
		t.Errorf("promptQuerySetupTimeout = %s, want at most %s so a real hang still fails the test",
			promptQuerySetupTimeout, limit)
	}
}

// The owner-tag sweep tests below are declared in the last source file on
// purpose: rules_go shards tests round-robin in source order, so a top-level
// test added earlier shifts the long tests after it
// (scripts/integration_shards_test.go).

// TestIsIntegrationControlDispatcherCmd pins both spellings of the dispatcher's
// --follow argument. Core-pack cities run `--follow core.control-dispatcher`
// (agent.toml uses --follow {{.Agent}}), so a matcher that knows only the bare
// name never sweeps an orphaned dispatcher (ga-fld5rg).
func TestIsIntegrationControlDispatcherCmd(t *testing.T) {
	const gc = "/var/tmp/gc-integration-123-456/bin/gc convoy control --serve --follow "
	tests := []struct {
		name string
		cmd  string
		want bool
	}{
		{"bare agent name", gc + "control-dispatcher", true},
		{"core pack agent name", gc + "core.control-dispatcher", true},
		{"trailing args", gc + "core.control-dispatcher --city /x", true},
		{"other agent", gc + "core.other-agent", false},
		{"bare name with suffix", gc + "control-dispatcher-x", false},
		{"dotted name with suffix", gc + "core.control-dispatcher.x", false},
		{"no follow argument", "/var/tmp/gc-integration-123-456/bin/gc convoy control --serve --follow", false},
		{"not under an integration root", "/usr/bin/gc convoy control --serve --follow core.control-dispatcher", false},
		{"different convoy subcommand", "/var/tmp/gc-integration-1-2/bin/gc convoy status --follow core.control-dispatcher", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isIntegrationControlDispatcherCmd(tt.cmd); got != tt.want {
				t.Fatalf("isIntegrationControlDispatcherCmd(%q) = %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}

	if !isSubprocessTestRoot(gc+"core.control-dispatcher", "/tmp/test/agents/graph-dispatch.sh") {
		t.Fatal("isSubprocessTestRoot must treat a core.control-dispatcher as a sweep root")
	}
}

// TestIntegrationBDProxyKillSetMatchesOnlyRootedProxies pins the per-test
// cleanup's proxy selection: a bd db-proxy-child is retired with the Dolt it
// fronts only when its --root lies under the test root (ga-fld5rg).
func TestIntegrationBDProxyKillSetMatchesOnlyRootedProxies(t *testing.T) {
	root := "/tmp/gcit-123"
	procs := map[int]procSnapshot{
		10: {pid: 10, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root /tmp/gcit-123/x/.beads/dolt --port 0"},
		11: {pid: 11, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root=/tmp/gcit-123/y/.beads/dolt --port 0"},
		12: {pid: 12, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root /tmp/gcit-1234/z/.beads/dolt --port 0"},
		13: {pid: 13, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root /home/u/projects/foo/.beads/dolt --port 0"},
		14: {pid: 14, ppid: 1, cmd: "/usr/local/bin/bd ready --root /tmp/gcit-123/x/.beads/dolt"},
		15: {pid: 15, ppid: 1, cmd: "dolt sql-server --config /tmp/gcit-123/x/.beads/dolt/config.yaml"},
		16: {pid: 16, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --port 0"},
	}

	got := integrationBDProxyKillSet(procs, root)
	for _, pid := range []int{10, 11} {
		if !got[pid] {
			t.Fatalf("kill set missing pid %d: %#v", pid, got)
		}
	}
	for _, pid := range []int{12, 13, 14, 15, 16} {
		if got[pid] {
			t.Fatalf("kill set unexpectedly included pid %d: %#v", pid, got)
		}
	}
}

func TestIntegrationOwnerPIDFromEnviron(t *testing.T) {
	tests := []struct {
		name    string
		environ string
		want    int
		wantOK  bool
	}{
		{"tag present", "A=1\x00GC_MANAGED_DOLT_TEST_PARENT_PID=864536\x00B=2\x00", 864536, true},
		{"tag last without trailing nul", "A=1\x00GC_MANAGED_DOLT_TEST_PARENT_PID=42", 42, true},
		{"tag absent", "A=1\x00B=2\x00", 0, false},
		{"empty", "", 0, false},
		{"value not a number", "GC_MANAGED_DOLT_TEST_PARENT_PID=abc\x00", 0, false},
		{"value empty", "GC_MANAGED_DOLT_TEST_PARENT_PID=\x00", 0, false},
		{"value not positive", "GC_MANAGED_DOLT_TEST_PARENT_PID=0\x00", 0, false},
		{"different variable sharing the prefix", "XGC_MANAGED_DOLT_TEST_PARENT_PID=5\x00", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := integrationOwnerPIDFromEnviron([]byte(tt.environ))
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("integrationOwnerPIDFromEnviron(%q) = (%d, %v), want (%d, %v)", tt.environ, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestSweepOwnerTaggedTestProcessesReapsOnlyChosenOwners runs the sweep against
// real processes: one tagged with the pid of an exited helper (a dead run's
// orphan) and one tagged with the pid of a live helper. The dead-owner
// predicate must reap the first and spare the second; a predicate choosing the
// live helper's pid then reaps the second (ga-fld5rg). The live owner is a
// dedicated helper rather than this test binary so the sweep never reaches the
// processes other tests tagged with this binary's pid.
func TestSweepOwnerTaggedTestProcessesReapsOnlyChosenOwners(t *testing.T) {
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skipf("owner-tag sweep reads /proc/<pid>/environ: %v", err)
	}
	exited := exec.Command("sleep", "0")
	if err := exited.Run(); err != nil {
		t.Fatalf("run exited-owner helper: %v", err)
	}
	deadOwner := exited.ProcessState.Pid()
	if integrationPIDAlive(deadOwner) {
		t.Skipf("helper pid %d was reused before the test could use it as a dead owner", deadOwner)
	}

	// start launches a long sleeper tagged with owner. The Wait goroutine
	// reaps it as soon as it dies: an unreaped zombie still answers signal 0,
	// which would hold waitForPIDsReaped for its full deadline.
	start := func(owner int) (pid int, done <-chan struct{}) {
		cmd := exec.Command("sleep", "300")
		cmd.Env = append(filterEnv(os.Environ(), managedDoltTestParentEnv),
			managedDoltTestParentEnv+"="+strconv.Itoa(owner))
		if err := cmd.Start(); err != nil {
			t.Fatalf("start sleeper for owner %d: %v", owner, err)
		}
		ch := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(ch)
		}()
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			<-ch
		})
		return cmd.Process.Pid, ch
	}
	exitedWithin := func(done <-chan struct{}) bool {
		select {
		case <-done:
			return true
		case <-time.After(10 * time.Second):
			return false
		}
	}
	stillRunning := func(done <-chan struct{}) bool {
		select {
		case <-done:
			return false
		default:
			return true
		}
	}

	helper := exec.Command("sleep", "300")
	helper.Env = filterEnv(os.Environ(), managedDoltTestParentEnv)
	if err := helper.Start(); err != nil {
		t.Fatalf("start live-owner helper: %v", err)
	}
	t.Cleanup(func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	})
	liveOwner := helper.Process.Pid

	_, deadDone := start(deadOwner)
	_, liveDone := start(liveOwner)

	sweepOwnerTaggedTestProcesses(func(owner int) bool { return !integrationPIDAlive(owner) })
	if !exitedWithin(deadDone) {
		t.Fatalf("sleeper tagged with dead owner %d survived the dead-owner sweep", deadOwner)
	}
	if !stillRunning(liveDone) {
		t.Fatal("sleeper tagged with the live helper's pid was reaped by the dead-owner sweep")
	}

	sweepOwnerTaggedTestProcesses(func(owner int) bool { return owner == liveOwner })
	if !exitedWithin(liveDone) {
		t.Fatal("sleeper tagged with the live helper's pid survived the live-owner sweep")
	}
}

// TestIntegrationSamePIDNamespace pins the owner-tag sweep's namespace guard:
// owner pids from another PID namespace, or from a process whose namespace
// can't be read, must never be compared against this namespace's pids.
func TestIntegrationSamePIDNamespace(t *testing.T) {
	selfNS, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Skipf("namespace guard reads /proc/<pid>/ns/pid: %v", err)
	}
	pid := strconv.Itoa(os.Getpid())
	tests := []struct {
		name   string
		pid    string
		selfNS string
		want   bool
	}{
		{"matching link", pid, selfNS, true},
		{"different link", pid, "pid:[0]", false},
		{"unreadable link", "999999999", selfNS, false},
		{"self", "self", selfNS, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := integrationSamePIDNamespace(tt.pid, tt.selfNS); got != tt.want {
				t.Fatalf("integrationSamePIDNamespace(%q, %q) = %v, want %v", tt.pid, tt.selfNS, got, tt.want)
			}
		})
	}
}
