package beads

import (
	"os/exec"
	"time"
)

// PrepareCommandTreeKill gives cmd the process-tree timeout handling every bd
// child gets: its own process group (with a parent-death signal on Linux),
// a context cancel that kills the whole group, and a bounded wait for its
// output pipes. A shell pipeline such as `curl ... | jq ...` therefore cannot
// outlive the context that started it. Call it before cmd.Start.
func PrepareCommandTreeKill(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	prepareCommandForTimeout(cmd)
	cmd.Cancel = func() error {
		return killCommandTree(cmd)
	}
	cmd.WaitDelay = 2 * time.Second
}
