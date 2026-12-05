package dolttest

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDoltConfigPath(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		want string
	}{
		{"space form", "/usr/bin/dolt sql-server --config /tmp/x/cfg.yaml", "/tmp/x/cfg.yaml"},
		{"equals form", "dolt sql-server --config=/a/b/cfg.yaml", "/a/b/cfg.yaml"},
		{"missing value", "dolt sql-server --config", ""},
		{"no config flag", "dolt sql-server --port 3306", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := doltConfigPath(tc.cmd); got != tc.want {
				t.Fatalf("doltConfigPath(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}

func TestDoltDataDirPath(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		want string
	}{
		{"space form", "/usr/bin/dolt sql-server --data-dir /tmp/x/data", "/tmp/x/data"},
		{"equals form", "dolt sql-server --data-dir=/a/b/data", "/a/b/data"},
		{"missing value", "dolt sql-server --data-dir", ""},
		{"no data-dir flag", "dolt sql-server --config /a/cfg.yaml", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := doltDataDirPath(tc.cmd); got != tc.want {
				t.Fatalf("doltDataDirPath(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}

func TestLooksLikeDoltSQLServer(t *testing.T) {
	cases := []struct {
		fields []string
		want   bool
	}{
		{[]string{"dolt", "sql-server"}, true},
		{[]string{"/usr/local/bin/dolt", "sql-server", "--config", "x"}, true},
		{[]string{"dolt", "status"}, false},
		{[]string{"sql-server"}, false},
		{[]string{"notdolt", "sql-server"}, false},
	}
	for _, tc := range cases {
		if got := looksLikeDoltSQLServer(tc.fields); got != tc.want {
			t.Fatalf("looksLikeDoltSQLServer(%v) = %v, want %v", tc.fields, got, tc.want)
		}
	}
}

func TestPathWithin(t *testing.T) {
	cases := []struct {
		root, p string
		want    bool
	}{
		{"/tmp/gcac/run", "/tmp/gcac/run/gc-home/cfg", true},
		{"/tmp/gcac/run", "/tmp/gcac/run", true},
		{"/tmp/gcac/run", "/tmp/gcac/other/cfg", false},
		{"/tmp/gcac/run", "/tmp/gcac/run-sibling/cfg", false}, // prefix-but-not-child
		{"/", "/tmp/x", false},
		{"", "/tmp/x", false},
		{"/tmp/x", "", false},
	}
	for _, tc := range cases {
		if got := pathWithin(tc.root, tc.p); got != tc.want {
			t.Fatalf("pathWithin(%q,%q) = %v, want %v", tc.root, tc.p, got, tc.want)
		}
	}
}

func TestRunDirUnder(t *testing.T) {
	dir, ok := runDirUnder("/tmp/gcac/gcac-123-abc/gc-home/.dolt/cfg", "/tmp/gcac", "gcac-")
	if !ok || dir != "/tmp/gcac/gcac-123-abc" {
		t.Fatalf("runDirUnder match = (%q,%v), want (/tmp/gcac/gcac-123-abc,true)", dir, ok)
	}
	if _, ok := runDirUnder("/tmp/gcac/other-123/x", "/tmp/gcac", "gcac-"); ok {
		t.Fatalf("runDirUnder wrong-prefix should not match")
	}
	if _, ok := runDirUnder("/tmp/elsewhere/gcac-1/x", "/tmp/gcac", "gcac-"); ok {
		t.Fatalf("runDirUnder outside-parent should not match")
	}
	if _, ok := runDirUnder("", "/tmp/gcac", "gcac-"); ok {
		t.Fatalf("runDirUnder empty config should not match")
	}
}

func TestOwnerPIDFromRunDir(t *testing.T) {
	if pid, ok := ownerPIDFromRunDir("gcac-12345-678901", "gcac-"); !ok || pid != 12345 {
		t.Fatalf("ownerPIDFromRunDir = (%d,%v), want (12345,true)", pid, ok)
	}
	if _, ok := ownerPIDFromRunDir("gcwi-9-x", "gcac-"); ok {
		t.Fatalf("wrong prefix should not parse")
	}
	if _, ok := ownerPIDFromRunDir("gcac-notapid-x", "gcac-"); ok {
		t.Fatalf("non-numeric pid should not parse")
	}
}

// TestStaleRunDirServer pins the per-process decision SweepStale makes with
// injected probes. It must never call SweepStale itself: that signals every
// matching dolt server on the host, other agents' included.
func TestStaleRunDirServer(t *testing.T) {
	const (
		parent = "/tmp/gcac"
		prefix = "gcac-"
		owner  = 4242
	)
	runDir := parent + "/" + prefix + strconv.Itoa(owner) + "-abc"
	configCmd := "dolt sql-server --config " + runDir + "/gc-home/cfg.yaml"
	dataDirCmd := "dolt sql-server --data-dir " + runDir + "/data"

	yes := func(int) bool { return true }
	no := func(int) bool { return false }
	cases := []struct {
		name      string
		cmd       string
		sameNS    func(int) bool
		ownerLive func(int) bool
		want      bool
	}{
		{"same ns, owner dead", configCmd, yes, no, true},
		{"same ns, owner alive", configCmd, yes, yes, false},
		// The bug: the owner PID is a number from the run's own PID
		// namespace, so a dead-looking owner in the sweeper's says nothing.
		{"other ns, owner dead in the sweeper's ns", configCmd, no, no, false},
		{"namespace probe fails", configCmd, no, no, false},
		{"data-dir only server", dataDirCmd, yes, no, true},
		{"prefix mismatch", "dolt sql-server --config " + parent + "/other-" + strconv.Itoa(owner) + "-abc/cfg.yaml", yes, no, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := staleRunDirServer(7, tc.cmd, parent, prefix, tc.sameNS, tc.ownerLive)
			if got != tc.want {
				t.Fatalf("staleRunDirServer = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestStaleRunDirServerProbesTheServerPID pins which PID the namespace probe
// sees (the dolt server's, not the owner's) and which the liveness probe sees
// (the owner's, not the server's).
func TestStaleRunDirServerProbesTheServerPID(t *testing.T) {
	const serverPID, ownerPID = 7, 4242
	cmd := "dolt sql-server --config /tmp/gcac/gcac-4242-abc/cfg.yaml"
	var nsPID, alivePID int
	staleRunDirServer(serverPID, cmd, "/tmp/gcac", "gcac-",
		func(pid int) bool { nsPID = pid; return true },
		func(pid int) bool { alivePID = pid; return false })
	if nsPID != serverPID {
		t.Fatalf("namespace probe got pid %d, want the server's %d", nsPID, serverPID)
	}
	if alivePID != ownerPID {
		t.Fatalf("liveness probe got pid %d, want the owner's %d", alivePID, ownerPID)
	}
}

func TestSamePIDNamespaceAsSelf(t *testing.T) {
	if !samePIDNamespaceAsSelf(os.Getpid()) {
		t.Fatalf("samePIDNamespaceAsSelf(self) = false, want true")
	}
	if runtime.GOOS != "linux" {
		t.Skip("PID namespaces are Linux-only")
	}
	t.Run("nonexistent pid", func(t *testing.T) {
		if samePIDNamespaceAsSelf(1 << 30) {
			t.Fatalf("samePIDNamespaceAsSelf(nonexistent) = true, want false")
		}
	})
	t.Run("child under bwrap --unshare-pid", func(t *testing.T) {
		if _, err := exec.LookPath("bwrap"); err != nil {
			t.Skipf("bwrap not available: %v", err)
		}
		bwrapArgs := []string{"--dev-bind", "/", "/", "--unshare-pid", "--die-with-parent", "--"}
		if out, err := exec.Command("bwrap", append(bwrapArgs, "true")...).CombinedOutput(); err != nil {
			t.Skipf("bwrap cannot unshare a PID namespace here: %v: %s", err, strings.TrimSpace(string(out)))
		}
		cmd := exec.Command("bwrap", append(bwrapArgs, "sleep", "60")...)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start bwrap: %v", err)
		}
		defer func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
		// bwrap itself runs in this namespace; its child is the sandbox's init.
		var inner int
		deadline := time.Now().Add(10 * time.Second)
		for inner == 0 && time.Now().Before(deadline) {
			if kids := childPIDs(cmd.Process.Pid); len(kids) > 0 {
				inner = kids[0]
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if inner == 0 {
			t.Fatalf("no child of bwrap pid %d appeared", cmd.Process.Pid)
		}
		if !samePIDNamespaceAsSelf(cmd.Process.Pid) {
			t.Fatalf("samePIDNamespaceAsSelf(bwrap launcher) = false, want true")
		}
		if samePIDNamespaceAsSelf(inner) {
			t.Fatalf("samePIDNamespaceAsSelf(sandboxed pid %d) = true, want false", inner)
		}
	})
}

// childPIDs returns the PIDs whose parent is ppid, read from /proc.
func childPIDs(ppid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var kids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// "pid (comm) S ppid ...": comm may hold spaces and parens, so split
		// after the last ')'.
		s := string(stat)
		fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(fields) > 1 {
			if pp, err := strconv.Atoi(fields[1]); err == nil && pp == ppid {
				kids = append(kids, pid)
			}
		}
	}
	return kids
}
