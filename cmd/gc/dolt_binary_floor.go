package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/doltversion"
)

// managedDoltVersionProbeTimeout bounds `dolt version` on the managed start
// path. Matches the doctor probe budget.
const managedDoltVersionProbeTimeout = 10 * time.Second

// managedDoltBinaryFloorFn is the managed-start Dolt version gate. Production
// points at checkManagedDoltBinaryFloor. Tests that stub the spawn and are
// not exercising the floor replace it so they do not depend on the host PATH.
var managedDoltBinaryFloorFn = checkManagedDoltBinaryFloor

// checkManagedDoltBinaryFloor refuses to start a managed Dolt server from a
// `dolt` on PATH that is below the same 2.6.0 floor gc start enforces.
//
// A missing binary, a failed version probe, or unparseable output is left to
// the later spawn error, matching gc start's readiness check: only a parsed
// version that is a pre-release or below the floor is refused here. An
// already-running server is not inspected; callers that reuse a healthy
// server never reach this gate.
func checkManagedDoltBinaryFloor() error {
	path, err := exec.LookPath("dolt")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), managedDoltVersionProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").CombinedOutput()
	if err != nil {
		return nil
	}
	line := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	info, err := doltversion.CheckFinalMinimum(line, doltversion.ManagedMin)
	if errors.Is(err, doltversion.ErrBelowMinimum) || errors.Is(err, doltversion.ErrPreRelease) {
		return fmt.Errorf("dolt (found v%s, need v%s+)", info.Raw, doltversion.ManagedMin)
	}
	return nil
}
