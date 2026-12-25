package userscope

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

// adoptTimeout bounds one move, the wait for membership included.
const adoptTimeout = 2 * time.Second

// Adopter moves running processes into a new transient user scope. The zero
// value acts on this host; the fields are the process boundary.
type Adopter struct {
	// Run runs a command and returns its combined output.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Cgroup returns the content of pid's /proc cgroup file.
	Cgroup func(pid int) (string, error)
	// Identity returns pid's start identity.
	Identity func(pid int) (string, error)
	// Processes returns the host's process table.
	Processes func() ([]proctable.ProcessRecord, error)
}

// Adopt creates the scope s around the running processes pids and their
// present descendants, and returns once pids[0] is in it and is still the
// process it was before the move. The processes keep their pid and start
// identity; children they start later inherit the scope.
func (a Adopter) Adopt(ctx context.Context, s Scope, pids []int) error {
	a = a.withDefaults()
	if len(pids) == 0 || slices.Min(pids) <= 1 {
		return fmt.Errorf("adopting pids %v into %s: not all are movable processes", pids, s.Unit)
	}
	root := pids[0]
	start, err := a.Identity(root)
	if err != nil {
		return fmt.Errorf("reading the start identity of pid %d: %w", root, err)
	}
	records, err := a.Processes()
	if err != nil && !errors.Is(err, proctable.ErrScanIncomplete) {
		return fmt.Errorf("listing the descendants of pid %d: %w", root, err)
	}
	ctx, cancel := context.WithTimeout(ctx, adoptTimeout)
	defer cancel()
	listed := withDescendants(pids, records)
	out, err := a.Run(ctx, "busctl", startScopeArgs(s, listed)...)
	if err != nil {
		// The manager refuses the whole list when one process in it has
		// exited, so ask once more if one has gone since the listing.
		records, scanErr := a.Processes()
		if scanErr == nil || errors.Is(scanErr, proctable.ErrScanIncomplete) {
			now := withDescendants(pids, records)
			if slices.ContainsFunc(listed, func(pid int) bool { return !slices.Contains(now, pid) }) {
				out, err = a.Run(ctx, "busctl", startScopeArgs(s, now)...)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("starting %s for pid %d: %w: %s", s.Unit, root, err, strings.TrimSpace(string(out)))
	}
	if err := a.awaitMember(ctx, s.Unit, root); err != nil {
		return err
	}
	now, err := a.Identity(root)
	if err != nil {
		return fmt.Errorf("reading the start identity of pid %d after the move: %w", root, err)
	}
	if now != start {
		return fmt.Errorf("pid %d was reused during the move into %s", root, s.Unit)
	}
	return nil
}

// awaitMember waits until pid's cgroup names unit: StartTransientUnit only
// queues the job that moves it.
func (a Adopter) awaitMember(ctx context.Context, unit string, pid int) error {
	for {
		cgroup, err := a.Cgroup(pid)
		if err != nil {
			return fmt.Errorf("reading the cgroup of pid %d: %w", pid, err)
		}
		if inUnit(cgroup, unit) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("pid %d did not reach %s (cgroup %q): %w", pid, unit, strings.TrimSpace(cgroup), ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (a Adopter) withDefaults() Adopter {
	if a.Run == nil {
		a.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
	}
	if a.Cgroup == nil {
		a.Cgroup = func(pid int) (string, error) {
			data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
			return string(data), err
		}
	}
	if a.Identity == nil {
		a.Identity = proctable.ProcessIdentity
	}
	if a.Processes == nil {
		a.Processes = proctable.SnapshotProcessTree
	}
	return a
}

// startScopeArgs is the busctl call that asks the user manager for the scope
// s holding pids. It passes no resource property: caps are the host's, by
// drop-in or slice.
func startScopeArgs(s Scope, pids []int) []string {
	properties := 2
	if s.Description != "" {
		properties++
	}
	if s.Slice != "" {
		properties++
	}
	args := []string{
		"--user", "call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1",
		"org.freedesktop.systemd1.Manager", "StartTransientUnit", "ssa(sv)a(sa(sv))",
		s.Unit, "fail", strconv.Itoa(properties),
		"PIDs", "au", strconv.Itoa(len(pids)),
	}
	for _, pid := range pids {
		args = append(args, strconv.Itoa(pid))
	}
	args = append(args, "CollectMode", "s", "inactive-or-failed")
	if s.Description != "" {
		args = append(args, "Description", "s", s.Description)
	}
	if s.Slice != "" {
		// systemd-run completes a name without the suffix; this method
		// refuses it.
		args = append(args, "Slice", "s", strings.TrimSuffix(s.Slice, ".slice")+".slice")
	}
	return append(args, "0") // no auxiliary units
}

// withDescendants returns pids followed by every process in records that
// descends from one of them.
func withDescendants(pids []int, records []proctable.ProcessRecord) []int {
	children := make(map[int][]int, len(records))
	for _, r := range records {
		children[r.PPID] = append(children[r.PPID], r.PID)
	}
	out := slices.Clone(pids)
	for i := 0; i < len(out); i++ {
		for _, child := range children[out[i]] {
			if !slices.Contains(out, child) {
				out = append(out, child)
			}
		}
	}
	return out
}

// inUnit reports whether a path in the cgroup file content has unit as a
// component.
func inUnit(cgroup, unit string) bool {
	for _, line := range strings.Split(cgroup, "\n") {
		if slices.Contains(strings.Split(line, "/"), unit) {
			return true
		}
	}
	return false
}
