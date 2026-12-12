//go:build unix

package runtimecapability

import (
	"context"
	"os"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime/runtimecontract/reference"
)

// Kills an interrupted run outside a city that removes its private city
// without the final server-stop, leaving the server its session brought up
// there keyed to a path that no longer exists: the stop must run on a
// cancellation-detached context.
func TestCanceledRunOutsideACitySendsServerStopToItsPrivateCity(t *testing.T) {
	t.Setenv("GC_EXEC_CITY_NAME", "")
	t.Setenv("GC_EXEC_CITY_PATH", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel, as a Ctrl-C would, once the session has started.
	path, opsLog := serverLifecycleRef(t, "exit 0", func(runtimePath string) string {
		wrapper, release, err := reference.OnFirstOp(runtimePath, "start", t.TempDir(), cancel)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
		return wrapper
	})

	if _, err := Run(ctx, path, Options{Command: "true"}); err != nil {
		t.Fatal(err)
	}
	ops, err := reference.ReadCityOps(opsLog)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) == 0 || ops[0].City == "" {
		t.Fatalf("ops = %v, want protocol first, in a private city", ops)
	}
	if last := ops[len(ops)-1]; last.Args != "server-stop" || last.City != ops[0].City {
		t.Errorf("last op = %+v, want server-stop in the private city %s", last, ops[0].City)
	}
	if _, err := os.Stat(ops[0].City); !os.IsNotExist(err) {
		t.Errorf("private city %s after the canceled run: stat err = %v, want it removed", ops[0].City, err)
	}
}
