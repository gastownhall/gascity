//go:build unix

package rppcheck

import (
	"context"
	"os"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/runtimecontract/reference"
)

// Kills an interrupted check run outside a city that removes its private
// city without the final server-stop, leaving the server a session brought
// up there keyed to a path that no longer exists: the stop must run on a
// cancellation-detached context.
func TestRun_CanceledBareRunSendsServerStopToItsPrivateCity(t *testing.T) {
	t.Setenv("GC_EXEC_CITY_NAME", "")
	t.Setenv("GC_EXEC_CITY_PATH", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel, as a Ctrl-C would, once the first is-running blocks.
	blocking, release, err := reference.OnFirstOp(outcomeReference(t, map[string]string{
		"is-running": `exec sleep 30`,
	}), "is-running", t.TempDir(), cancel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	script, opsLog := cityOnly(t, blocking)

	res, err := Run(ctx, script, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Protocol.Has(runtime.ProtocolCapabilityServerLifecycle) {
		t.Fatalf("handshake %+v does not declare server-lifecycle; the test needs it", res.Protocol)
	}
	ops := cityOps(t, opsLog)
	if len(ops) == 0 || ops[0].City == "" {
		t.Fatalf("ops = %v, want protocol first, in a private city", ops)
	}
	private := ops[0].City
	if last := lastOpIn(ops, private); last != "server-stop" {
		t.Errorf("last op in the private city of the canceled run = %q, want server-stop", last)
	}
	if _, err := os.Stat(private); !os.IsNotExist(err) {
		t.Errorf("private city %s after the canceled run: stat err = %v, want it removed", private, err)
	}
}

// Kills an interrupted provision and launch smoke check that leaves the
// launched session running: its stop runs on a cancellation-detached
// context, in the check's city, before the final server-stop there.
func TestRun_CanceledProvisionLaunchStopsItsSession(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel, as a Ctrl-C would, once the launch blocks.
	blocking, release, err := reference.OnFirstOp(launchReference(t, map[string]string{
		"launch": `cat >/dev/null; exec sleep 30`,
	}), "launch", t.TempDir(), cancel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	script, opsLog := cityOnly(t, blocking)
	t.Setenv("GC_EXEC_CITY_NAME", "live")
	t.Setenv("GC_EXEC_CITY_PATH", "/live/city")

	if _, err := Run(ctx, script, Options{SessionName: "canceled"}); err != nil {
		t.Fatal(err)
	}
	ops := cityOps(t, opsLog)
	var city string
	for _, op := range ops {
		if op.Args == "provision canceled-launch" {
			city = op.City
		}
	}
	if city == "" || city == "/live/city" {
		t.Fatalf("provision canceled-launch ran in %q, want a private city of its own", city)
	}
	var stopped bool
	for _, op := range ops {
		if op.Args == "stop canceled-launch" && op.City == city {
			stopped = true
		}
	}
	if !stopped {
		t.Error("the canceled check did not stop canceled-launch in its city")
	}
	if last := lastOpIn(ops, city); last != "server-stop" {
		t.Errorf("last op in the canceled check's city = %q, want the final server-stop", last)
	}
	if _, err := os.Stat(city); !os.IsNotExist(err) {
		t.Errorf("the canceled check's city %s: stat err = %v, want it removed", city, err)
	}
}
