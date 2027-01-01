package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// A silent dolt listener is the fake dolt sql-server holding a listening TCP
// socket: it accepts every connection and never sends the MySQL greeting, so
// SQL probes against it time out the way they do against a stalled server.
const (
	fakeDoltSilentListenerEnv = "GC_TEST_FAKE_DOLT_SILENT_LISTENER"
	silentDoltInspectable     = "inspectable"
	// silentDoltUninspectable also hides the process's descriptor table, where
	// the platform allows it, so the port's holder cannot be determined.
	silentDoltUninspectable = "uninspectable"
)

// serveSilentDoltListener runs the silent listener in the re-executed test
// binary. fd 3 is the readiness pipe and fd 4 the listening socket. It never
// returns.
func serveSilentDoltListener(mode string) {
	fail := func(what string, err error) {
		fmt.Fprintf(os.Stderr, "silent dolt listener: %s: %v\n", what, err)
		os.Exit(1)
	}
	socket := os.NewFile(4, "silent-dolt-socket")
	listener, err := net.FileListener(socket)
	if err != nil {
		fail("adopt socket", err)
	}
	_ = socket.Close()
	if mode == silentDoltUninspectable {
		if err := hideProcessDescriptors(); err != nil {
			fail("hide descriptors", err)
		}
	}
	ready := os.NewFile(3, "fake-dolt-sql-server-ready")
	if _, err := ready.Write([]byte{1}); err != nil {
		fail("signal readiness", err)
	}
	_ = ready.Close()
	var held []net.Conn
	for {
		conn, err := listener.Accept()
		if err != nil {
			fail(fmt.Sprintf("accept after %d connections", len(held)), err)
		}
		held = append(held, conn)
	}
}

// installStalledLsof puts an lsof that never answers first on PATH.
func installStalledLsof(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatalf("write stalled lsof: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
