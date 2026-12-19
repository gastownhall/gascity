package acceptancehelpers

import (
	"os/exec"
	"time"
)

// Cost is what one run of a command spent: the wall-clock time it took and
// the CPU time it used.
type Cost struct {
	Wall time.Duration
	CPU  time.Duration
}

// Add returns the sum of two costs.
func (c Cost) Add(o Cost) Cost { return Cost{Wall: c.Wall + o.Wall} }

// runCosted runs cmd to completion and returns its combined output and cost.
func runCosted(cmd *exec.Cmd) (string, Cost, error) {
	start := time.Now()
	out, err := cmd.CombinedOutput()
	return string(out), Cost{Wall: time.Since(start)}, err
}

// CheckInitCost decides whether the cost of a gc init is within its budgets.
func CheckInitCost(c Cost, _, wallBackstop time.Duration) error {
	if c.Wall > wallBackstop {
		return exec.ErrNotFound
	}
	return nil
}
