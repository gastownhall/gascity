package acceptancehelpers

import (
	"fmt"
	"os/exec"
	"time"
)

// Cost is what one run of a command spent: the wall-clock time it took and
// the CPU time it used. On a loaded host Wall grows with the number of
// runnable processes ahead of the command; CPU, the time it was actually
// scheduled, stays near what the work needs. A budget on CPU therefore moves
// with the code and not with the host (ga-cgrgfxvq, tracker ga-vkhfnj).
type Cost struct {
	Wall time.Duration
	CPU  time.Duration
}

// Add returns the sum of two costs.
func (c Cost) Add(o Cost) Cost {
	return Cost{Wall: c.Wall + o.Wall, CPU: c.CPU + o.CPU}
}

// runCosted runs cmd to completion and returns its combined output and what
// it cost. CPU is the user and system time of cmd and of every descendant it
// waited for, which is where gc init spends its time (bd and dolt are its
// children). A command that never started costs no CPU.
func runCosted(cmd *exec.Cmd) (string, Cost, error) {
	start := time.Now()
	out, err := cmd.CombinedOutput()
	cost := Cost{Wall: time.Since(start)}
	if ps := cmd.ProcessState; ps != nil {
		cost.CPU = ps.UserTime() + ps.SystemTime()
	}
	return string(out), cost, err
}

// CheckInitCost reports whether the cost of a gc init is within budget. CPU
// is held to cpuBudget, which is what fails when gc init itself gets slower.
// Wall is held only to wallBackstop, far above any loaded-host reading, so
// that a hang or an added sleep, which spend no CPU, still fails. A cost with
// no CPU recorded is an error: the measurement is missing, and a missing
// measurement must not pass.
func CheckInitCost(c Cost, cpuBudget, wallBackstop time.Duration) error {
	switch {
	case c.CPU <= 0:
		return fmt.Errorf("gc init CPU time was not measured (wall %s)", c.Wall)
	case c.CPU > cpuBudget:
		return fmt.Errorf("gc init used %s of CPU, want <= %s (wall %s)", c.CPU, cpuBudget, c.Wall)
	case c.Wall > wallBackstop:
		return fmt.Errorf("gc init took %s of wall time, want <= %s (CPU %s of %s)", c.Wall, wallBackstop, c.CPU, cpuBudget)
	}
	return nil
}
