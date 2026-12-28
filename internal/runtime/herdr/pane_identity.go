package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

// processIdentity reads a process's start identity. It is a package var so
// tests can stand in for the host process table.
var processIdentity = proctable.ProcessIdentity

// paneRoot is the pane root process a binding was made for: the pid herdr
// reported as the pane's shell and that process's start identity. The pair
// names one incarnation of the process, which a bare pid cannot (pids recycle,
// and a restored server hands the same public pane id a brand-new shell).
type paneRoot struct {
	PID   int
	Start string
}

// rootOwnership is the verdict of comparing a stored paneRoot with the root
// the pane has now.
type rootOwnership int

const (
	// rootUnverified: the binding carries no usable pair, or the current root
	// is unavailable. Callers keep the verdict they had before ownership
	// existed.
	rootUnverified rootOwnership = iota
	// rootOwned: the same process incarnation the binding was made for.
	rootOwned
	// rootMismatch: a different process now roots the pane.
	rootMismatch
)

// errRootIdentityUnknown marks a root whose identity could not be read for a
// reason other than the process being gone. Nothing destructive follows from
// it.
var errRootIdentityUnknown = errors.New("herdr: pane root identity unknown")

// classifyRoot compares the stored root with the pane's current root pid.
// startOf reads a pid's start identity and is called only when the pids agree.
// A stored pair that is absent, partial or unparseable, or a current pid that
// is unavailable, is unverified. A different pid, a gone process, or a changed
// start identity is a mismatch. Any other read failure is unverified and
// wraps both errRootIdentityUnknown and the read error.
func classifyRoot(stored paneRoot, currentPID int, startOf func(pid int) (string, error)) (rootOwnership, error) {
	storedStart := strings.TrimSpace(stored.Start)
	if stored.PID <= 1 || storedStart == "" || currentPID <= 0 {
		return rootUnverified, nil
	}
	if currentPID != stored.PID {
		return rootMismatch, nil
	}
	start, err := startOf(currentPID)
	if err != nil {
		if errors.Is(err, proctable.ErrProcessGone) {
			return rootMismatch, nil
		}
		return rootUnverified, fmt.Errorf("%w: pid %d: %w", errRootIdentityUnknown, currentPID, err)
	}
	if strings.TrimSpace(start) == storedStart {
		return rootOwned, nil
	}
	return rootMismatch, nil
}

// boundPaneIdentity captures the pane root's pid and start identity for the
// binding. It returns nil for a pane id the fakes mint with a % prefix and
// whenever the root or its identity cannot be read; the binding then stays
// unverified, which keeps the pre-ownership verdict. A failed capture of a
// real root is reported on stderr, because it leaves the session without
// restart protection.
func (p *Provider) boundPaneIdentity(ctx context.Context, paneID string) map[string]string {
	if strings.HasPrefix(paneID, "%") {
		return nil
	}
	shellPID, _, err := p.c.processInfo(ctx, paneID)
	if err != nil || shellPID <= 1 {
		return nil
	}
	identity, err := processIdentity(shellPID)
	if err == nil && strings.TrimSpace(identity) == "" {
		err = errors.New("empty identity")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "herdr: pane %s root identity not captured (pid %d): %v\n", paneID, shellPID, err) //nolint:errcheck // best-effort diagnostic
		return nil
	}
	return map[string]string{
		metaBoundShellPID: strconv.Itoa(shellPID),
		metaBoundShellID:  identity,
	}
}
