//go:build unix

package runtimecontract

import (
	"context"
	"os"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/runtimecontract/reference"
)

// cancelOnFirstStart wraps the executable at runtimePath in
// reference.OnFirstOp, calling cancel once its first start begins.
func cancelOnFirstStart(t *testing.T, cancel context.CancelFunc, runtimePath string) string {
	t.Helper()
	wrapper, release, err := reference.OnFirstOp(runtimePath, "start", t.TempDir(), cancel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return wrapper
}

// Kills an interrupted run outside a city that removes its private city
// without the final server-stop, leaving the server a session brought up
// there keyed to a path that no longer exists: the stop must run on a
// cancellation-detached context.
func TestCanceledBareRunSendsServerStopToItsPrivateCity(t *testing.T) {
	t.Setenv("GC_EXEC_CITY_NAME", "")
	t.Setenv("GC_EXEC_CITY_PATH", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel, as a Ctrl-C would, once a session has started.
	path, opsLog := cityOnly(t, cancelOnFirstStart(t, cancel, writeGolden(t)))

	report, err := Run(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Protocol.Has(runtime.ProtocolCapabilityServerLifecycle) {
		t.Fatalf("handshake %+v does not declare server-lifecycle; the test needs it", report.Protocol)
	}
	ops := readCityOps(t, opsLog)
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
