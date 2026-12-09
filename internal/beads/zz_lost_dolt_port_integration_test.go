//go:build integration

package beads

import (
	"database/sql"
	"fmt"
	"net"
	"testing"
)

// This file is named to sort last among beads_test's sources on purpose: rules_go
// shards round-robin over source order, so a test added anywhere earlier moves
// the heavy_tests.txt tests that follow it into shared shards (scripts
// TestBeadsShardsKeepHeavyTestsApart). Adding at the end moves none of them.

// holdLostPortWithClientSocket takes a port with an ESTABLISHED client socket
// whose local end is that port, and returns it. The kernel draws the port, the
// way a loopback connect() does: a port a listener probe proved free is not one
// a plain client socket can bind, since the probe passes beside the TIME_WAIT
// sockets of an earlier SO_REUSEADDR server and the client bind then fails with
// "address already in use" (ga-0moq3z9o). Nothing listens on the port, so
// dolt's own pre-bind check passes and its bind then fails with "bind: address
// already in use". The sockets are closed with the test.
//
// Only a kernel that refuses a listener an address a connected socket holds,
// as Linux does, fails that bind. Darwin lets a listener with SO_REUSEADDR
// (Go sets it on every listener, dolt's included) bind an address that only a
// connected socket of the same user holds, so dolt keeps the port there and no
// lost port is left to give up. The test is skipped wherever a listener can
// still bind the held port.
func holdLostPortWithClientSocket(t *testing.T) int {
	t.Helper()
	sink, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the sink: %v", err)
	}
	t.Cleanup(func() { _ = sink.Close() })
	for range 20 {
		client, err := net.Dial("tcp", sink.Addr().String())
		if err != nil {
			t.Fatalf("dial the sink for a client socket: %v", err)
		}
		port := client.LocalAddr().(*net.TCPAddr).Port
		if reservedDoltTestPorts[port] {
			_ = client.Close()
			continue
		}
		t.Cleanup(func() { _ = client.Close() })
		if listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			_ = listener.Close()
			t.Skipf("a listener can still bind 127.0.0.1:%d beside the client socket that holds it (BSD SO_REUSEADDR semantics, as on darwin): dolt keeps the port there, so there is no lost port to give up", port)
		}
		return port
	}
	t.Fatal("every client socket the kernel gave landed on a reserved dolt test port")
	return 0
}

// A probe-and-close port can be taken before dolt binds it, by a socket that is
// not a listener (a connect()'s source port). startTestDoltServer must give the
// lost port up and run on another one instead of waiting out a server that
// never listens.
func TestStartTestDoltServerSurvivesALostProbedPort(t *testing.T) {
	lost := holdLostPortWithClientSocket(t)

	picks := 0
	orig := testDoltPortPick
	testDoltPortPick = func() (int, error) {
		picks++
		if picks == 1 {
			return lost, nil
		}
		return pickUnreservedTestDoltPort()
	}
	t.Cleanup(func() { testDoltPortPick = orig })

	port := startTestDoltServer(t)
	if port == lost {
		t.Fatalf("startTestDoltServer returned the lost port %d", lost)
	}
	db, err := sql.Open("mysql", fmt.Sprintf("root@tcp(127.0.0.1:%d)/", port))
	if err != nil {
		t.Fatalf("open dolt connection: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec("USE beads"); err != nil {
		t.Fatalf("USE beads on port %d: %v", port, err)
	}
}

// A lost port is a connect()'s source port, so the fixture lets the kernel
// draw it. A port proven free by a listener probe is not one a plain client
// socket can bind: the probe passes beside the TIME_WAIT sockets of an earlier
// SO_REUSEADDR server, and the client bind then fails with "address already in
// use" before dolt starts (ga-0moq3z9o).
func TestHoldLostPortWithClientSocketTakesAKernelChosenPort(t *testing.T) {
	for i := range 20 {
		port := holdLostPortWithClientSocket(t)
		if port < 1 || port > 65535 {
			t.Fatalf("hold %d: port %d is not a TCP port", i, port)
		}
		if reservedDoltTestPorts[port] {
			t.Fatalf("hold %d: port %d is one a test must never bind or reach", i, port)
		}
		if lis, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			_ = lis.Close()
			t.Fatalf("hold %d: a listener bound 127.0.0.1:%d, so no client socket holds it", i, port)
		}
	}
}
