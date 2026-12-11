package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProcessArgsFromPSReturnsWhenPSHangs(t *testing.T) {
	binDir := t.TempDir()
	psPath := filepath.Join(binDir, "ps")
	if err := os.WriteFile(psPath, []byte("#!/bin/sh\nexec sleep 10\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(ps): %v", err)
	}
	t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))

	start := time.Now()
	_, err := processArgsFromPS(os.Getpid(), 100*time.Millisecond)
	if err == nil {
		t.Fatalf("processArgsFromPS succeeded with a hanging ps")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("processArgsFromPS took %s, want bounded timeout", elapsed)
	}
}

func TestFindPortHolderPIDUsesProcBeforeLsof(t *testing.T) {
	if _, err4 := os.Stat("/proc/net/tcp"); err4 != nil {
		if _, err6 := os.Stat("/proc/net/tcp6"); err6 != nil {
			t.Skip("requires Linux /proc TCP tables")
		}
	}

	listener := listenOnRandomPort(t)
	defer func() { _ = listener.Close() }()
	port := listener.Addr().(*net.TCPAddr).Port

	binDir := t.TempDir()
	psPath := filepath.Join(binDir, "lsof")
	if err := os.WriteFile(psPath, []byte("#!/bin/sh\nexec sleep 2\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(lsof): %v", err)
	}
	t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))

	start := time.Now()
	pid := findPortHolderPID(strconv.Itoa(port))
	if pid != os.Getpid() {
		t.Fatalf("findPortHolderPID(%d) = %d, want current pid %d", port, pid, os.Getpid())
	}
	// The intent: /proc is consulted before lsof (which takes seconds when it
	// runs at all). Remote-exec workers run many shards concurrently, so keep
	// the budget generous — 1s flaked at 1.01s under load (sharding ga-*).
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("findPortHolderPID took %s, want /proc path before lsof", elapsed)
	}
}

func TestPIDFromPlainPortLsofOutput(t *testing.T) {
	output := fmt.Sprintf(`COMMAND   PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME
dolt    %d user   12u  IPv4 0x1234      0t0  TCP *:3306 (LISTEN)
`, os.Getpid())
	if pid := pidFromPlainPortLsofOutput(output, "3306"); pid != os.Getpid() {
		t.Fatalf("pidFromPlainPortLsofOutput() = %d, want %d", pid, os.Getpid())
	}
}

func TestProcessCWDFromLsofParsesNameRecord(t *testing.T) {
	binDir := t.TempDir()
	lsofPath := filepath.Join(binDir, "lsof")
	if err := os.WriteFile(lsofPath, []byte("#!/bin/sh\nprintf 'p123\\nfcwd\\nn/private/var/folders/example/.beads/dolt\\n'\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(lsof): %v", err)
	}
	t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))

	cwd, ok, err := processCWDFromLsof(123)
	if err != nil || !ok {
		t.Fatalf("processCWDFromLsof did not find cwd: found=%t err=%v", ok, err)
	}
	if !samePath(cwd, "/var/folders/example/.beads/dolt") {
		t.Fatalf("processCWDFromLsof = %q, want path equivalent to /var/folders/example/.beads/dolt", cwd)
	}
}

// TestProcessCWDFromLsofTellsNoMatchFromNoAnswer pins that only lsof's
// own "no match" exit is a checked answer that pid has no cwd to report.
// Every way lsof can fail to answer (deadline, a real error, a signal, output
// with no cwd record, no lsof at all) must come back as an error, because the
// darwin ownership check reads a missing cwd as "not ours" and stop then
// clears the state of a live server.
func TestProcessCWDFromLsofTellsNoMatchFromNoAnswer(t *testing.T) {
	// goneOrForeignPID is a pid this test can never signal: far above any
	// pid_max, so lsof's "no match" for it is a checked answer.
	const goneOrForeignPID = 99999999
	cases := []struct {
		name      string
		script    string
		pid       int
		timeout   time.Duration
		wantErr   bool
		wantFound bool
		wantCWD   string
	}{
		{name: "no match for a pid this user cannot signal", script: "exit 1\n", pid: goneOrForeignPID},
		{name: "no match for a live pid this user can signal", script: "exit 1\n", pid: os.Getpid(), wantErr: true},
		{name: "formatted cwd", script: "printf 'p123\\nfcwd\\nn/tmp/city/.beads/dolt\\n'\n", pid: goneOrForeignPID, wantFound: true, wantCWD: "/tmp/city/.beads/dolt"},
		{name: "darwin in-band read error", script: "printf 'p123\\nfcwd\\nncwd info error: Operation not permitted\\n'\n", pid: goneOrForeignPID, wantErr: true},
		{name: "linux in-band read error", script: "printf 'p123\\nfcwd\\nn/proc/123/cwd (readlink: Permission denied)\\n'\n", pid: goneOrForeignPID, wantErr: true},
		{name: "deadline", script: "exec sleep 10\n", pid: goneOrForeignPID, timeout: 200 * time.Millisecond, wantErr: true},
		{name: "error on stderr", script: "echo 'lsof: cannot read kernel memory' >&2; exit 1\n", pid: goneOrForeignPID, wantErr: true},
		{name: "killed by a signal", script: "kill -9 $$\n", pid: goneOrForeignPID, wantErr: true},
		{name: "no cwd record", script: "exit 0\n", pid: goneOrForeignPID, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(binDir, "lsof"), []byte("#!/bin/sh\n"+tc.script), 0o755); err != nil {
				t.Fatalf("WriteFile(lsof): %v", err)
			}
			t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))

			// Only the deadline case runs under a short deadline; the others
			// get the production budget, so a slow fork on a loaded host is
			// not mistaken for the answer under test.
			timeout := tc.timeout
			if timeout == 0 {
				timeout = processCWDLsofTimeout
			}
			start := time.Now()
			cwd, found, err := processCWDFromLsofWithTimeout(timeout, tc.pid)
			if elapsed := time.Since(start); tc.timeout > 0 && elapsed > 5*time.Second {
				t.Fatalf("processCWDFromLsofWithTimeout took %s; the deadline did not bound it", elapsed)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("processCWDFromLsofWithTimeout err = %v, want error %t", err, tc.wantErr)
			}
			if found != tc.wantFound {
				t.Fatalf("processCWDFromLsofWithTimeout found = %t, want %t", found, tc.wantFound)
			}
			if tc.wantFound && !samePath(cwd, tc.wantCWD) {
				t.Fatalf("processCWDFromLsofWithTimeout cwd = %q, want %q", cwd, tc.wantCWD)
			}
		})
	}

	t.Run("lsof missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, found, err := processCWDFromLsofWithTimeout(processCWDLsofTimeout, goneOrForeignPID); err == nil || found {
			t.Fatalf("processCWDFromLsofWithTimeout without lsof = found %t, err %v; want an error", found, err)
		}
	})
}

// TestProcessCWDReadsThisProcessesRealCWD checks the cwd reads against a live
// process whose cwd is known: this test binary's own. processCWD answers for
// its own pid directly, so the lsof reader is also run on it here; the
// ownership tests stub the read, so this is what catches a broken lsof
// invocation or a path-normalization slip.
func TestProcessCWDReadsThisProcessesRealCWD(t *testing.T) {
	want, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	cwd, found, err := processCWD(os.Getpid())
	if err != nil || !found || !samePath(cwd, want) {
		t.Fatalf("processCWD(self) = (%q, %t, %v), want a path equivalent to %q", cwd, found, err, want)
	}

	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skipf("lsof not installed: %v", err)
	}
	cwd, found, err = processCWDFromLsof(os.Getpid())
	if err != nil || !found || !samePath(cwd, want) {
		t.Fatalf("processCWDFromLsof(self) = (%q, %t, %v), want a path equivalent to %q", cwd, found, err, want)
	}
}

func TestCWDFromPlainLsofOutput(t *testing.T) {
	output := `COMMAND   PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME
dolt      123 user  cwd    DIR   1,4       96  42 /private/tmp/gc-city/.beads/dolt
`
	cwd, ok := cwdFromPlainLsofOutput(output)
	if !ok {
		t.Fatal("cwdFromPlainLsofOutput did not find cwd")
	}
	if !samePath(cwd, "/tmp/gc-city/.beads/dolt") {
		t.Fatalf("cwdFromPlainLsofOutput = %q, want path equivalent to /tmp/gc-city/.beads/dolt", cwd)
	}
}

func TestCWDFromPlainLsofOutputPreservesSpacesInPath(t *testing.T) {
	output := `COMMAND   PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME
dolt      123 user  cwd    DIR   1,4       96  42 /tmp/my city/.beads/dolt
`
	cwd, ok := cwdFromPlainLsofOutput(output)
	if !ok {
		t.Fatal("cwdFromPlainLsofOutput did not find cwd")
	}
	if cwd != "/tmp/my city/.beads/dolt" {
		t.Fatalf("cwdFromPlainLsofOutput = %q, want full spaced path", cwd)
	}
}

func TestDeletedDataInodeTargetsFromLsofParsesNameRecords(t *testing.T) {
	binDir := t.TempDir()
	lsofPath := filepath.Join(binDir, "lsof")
	if err := os.WriteFile(lsofPath, []byte("#!/bin/sh\nprintf 'p123\\nn/private/var/folders/example/.beads/dolt/held.db (deleted)\\nn/private/var/folders/example/.beads/dolt/hq/.dolt/noms/LOCK (deleted)\\n'\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(lsof): %v", err)
	}
	t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))

	targets := deletedDataInodeTargetsFromLsof(123)
	if len(targets) != 2 {
		t.Fatalf("deletedDataInodeTargetsFromLsof returned %d targets, want 2: %#v", len(targets), targets)
	}
	if !pathWithinOrSame(targets[0], "/var/folders/example/.beads/dolt") {
		t.Fatalf("target %q should be within canonical data dir", targets[0])
	}
	if !benignManagedDeletedInodeTarget(targets[1]) {
		t.Fatalf("target %q should be treated as benign noms lock", targets[1])
	}
}

func TestDeletedDataInodeTargetsFromFormattedLsofIgnoresLiveNameRecords(t *testing.T) {
	targets := deletedDataInodeTargetsFromFormattedLsofOutput("p123\nn/private/tmp/gc-city/.beads/dolt/active.db\n")
	if len(targets) != 0 {
		t.Fatalf("deletedDataInodeTargetsFromFormattedLsofOutput returned live targets: %#v", targets)
	}
}

func TestDeletedDataInodeTargetsFromFormattedLsofUsesZeroLinkCount(t *testing.T) {
	targets := deletedDataInodeTargetsFromFormattedLsofOutput("p123\nf4\nn/private/tmp/gc-city/.beads/dolt/held.db\nk0\n")
	if len(targets) != 1 {
		t.Fatalf("deletedDataInodeTargetsFromFormattedLsofOutput returned %d targets, want 1: %#v", len(targets), targets)
	}
	if !samePath(targets[0], "/tmp/gc-city/.beads/dolt/held.db") {
		t.Fatalf("target = %q, want held.db", targets[0])
	}
}

func TestDeletedDataInodeTargetsFromPlainLsofOutputPreservesSpacesInPath(t *testing.T) {
	output := `COMMAND   PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME
dolt      123 user  cwd    DIR   1,4       96  42 /tmp/my city/.beads/dolt
dolt      123 user    5u   REG   1,4     4096  99 /tmp/my city/.beads/dolt/held.db (deleted)
`
	targets := deletedDataInodeTargetsFromPlainLsofOutput(output)
	if len(targets) != 1 {
		t.Fatalf("deletedDataInodeTargetsFromPlainLsofOutput returned %d targets, want 1: %#v", len(targets), targets)
	}
	if targets[0] != "/tmp/my city/.beads/dolt/held.db" {
		t.Fatalf("target = %q, want full spaced path", targets[0])
	}
}
