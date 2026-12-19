package acceptancehelpers

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A gc init that is merely slow because the host is loaded spends its extra
// time waiting for a CPU, not using one. runCosted must report the two apart:
// that is what lets TestSelfhostUX_OpInitFastPath stop failing on host load
// alone (ga-cgrgfxvq, tracker ga-vkhfnj).
func TestRunCostedSeparatesWaitingFromCPU(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary on PATH")
	}
	_, cost, err := runCosted(exec.Command(sleep, "1"))
	if err != nil {
		t.Fatalf("runCosted(sleep 1): %v", err)
	}
	if cost.Wall < time.Second {
		t.Fatalf("Wall = %s, want >= 1s", cost.Wall)
	}
	if cost.CPU >= cost.Wall/2 {
		t.Fatalf("CPU = %s for a process that only waited %s: waiting is being counted as CPU", cost.CPU, cost.Wall)
	}
}

func TestRunCostedCountsCPUOfWaitedForChildren(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on PATH")
	}
	// gc init does its work in children it waits for (bd, dolt), so their CPU
	// must count: the loop runs in a subshell, not in the process runCosted starts.
	script := `( i=0; while [ $i -lt 1000000 ]; do i=$((i+1)); done )`
	_, cost, err := runCosted(exec.Command(sh, "-c", script))
	if err != nil {
		t.Fatalf("runCosted(busy loop): %v", err)
	}
	if cost.CPU < 100*time.Millisecond {
		t.Fatalf("CPU = %s (Wall %s) for a busy loop, want >= 100ms: a child's CPU is not being counted", cost.CPU, cost.Wall)
	}
}

func TestRunCostedKeepsOutputAndExitError(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on PATH")
	}
	out, cost, err := runCosted(exec.Command(sh, "-c", "echo out; echo err >&2; exit 3"))
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("err = %v, want an *exec.ExitError with code 3", err)
	}
	if !strings.Contains(out, "out") || !strings.Contains(out, "err") {
		t.Fatalf("output = %q, want stdout and stderr combined", out)
	}
	if cost.Wall <= 0 {
		t.Fatalf("Wall = %s, want the cost of a process that exited non-zero", cost.Wall)
	}
}

func TestRunCostedProcessThatNeverStarted(t *testing.T) {
	out, cost, err := runCosted(exec.Command("/nonexistent/gc-cost-test-binary"))
	if err == nil {
		t.Fatalf("runCosted of a missing binary returned no error; output %q", out)
	}
	if cost.CPU != 0 {
		t.Fatalf("CPU = %s for a process that never started, want 0", cost.CPU)
	}
}

func TestCostAdd(t *testing.T) {
	a := Cost{Wall: 3 * time.Second, CPU: time.Second}
	b := Cost{Wall: 2 * time.Second, CPU: 500 * time.Millisecond}
	if got, want := a.Add(b), (Cost{Wall: 5 * time.Second, CPU: 1500 * time.Millisecond}); got != want {
		t.Fatalf("Add = %+v, want %+v", got, want)
	}
}

func TestCheckInitCost(t *testing.T) {
	const (
		cpuBudget    = 5 * time.Second
		wallBackstop = 60 * time.Second
	)
	for _, tc := range []struct {
		name    string
		cost    Cost
		wantErr string // substring; empty means the cost must pass
	}{
		{"quiet host", Cost{Wall: 1100 * time.Millisecond, CPU: 900 * time.Millisecond}, ""},
		// The five sightings on ga-vkhfnj: 8-26 s of wall clock at host load
		// 58-72 with the same CPU work as the quiet run. None may fail.
		{"loaded host, 8.30 s wall", Cost{Wall: 8300 * time.Millisecond, CPU: 1100 * time.Millisecond}, ""},
		{"loaded host, 11.83 s wall", Cost{Wall: 11830 * time.Millisecond, CPU: 1200 * time.Millisecond}, ""},
		{"loaded host, 25.97 s wall", Cost{Wall: 25970 * time.Millisecond, CPU: 1400 * time.Millisecond}, ""},
		{"CPU exactly at budget", Cost{Wall: 6 * time.Second, CPU: cpuBudget}, ""},
		// A real slowdown still fails: the work itself got bigger.
		{"CPU over budget", Cost{Wall: 8 * time.Second, CPU: cpuBudget + time.Millisecond}, "CPU"},
		{"CPU far over budget on a quiet host", Cost{Wall: 9 * time.Second, CPU: 8 * time.Second}, "CPU"},
		// Waiting is not CPU, so a hang or an added sleep needs its own bound.
		{"waiting past the backstop", Cost{Wall: wallBackstop + time.Second, CPU: 300 * time.Millisecond}, "wall"},
		{"wall exactly at backstop", Cost{Wall: wallBackstop, CPU: 300 * time.Millisecond}, ""},
		// No CPU recorded for a process that ran for seconds means the
		// measurement is missing, and must not read as a pass.
		{"CPU not measured", Cost{Wall: 2 * time.Second}, "not measured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckInitCost(tc.cost, cpuBudget, wallBackstop)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckInitCost(%+v) = %v, want nil", tc.cost, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckInitCost(%+v) = nil, want an error naming %q", tc.cost, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CheckInitCost(%+v) = %q, want it to name %q", tc.cost, err, tc.wantErr)
			}
		})
	}
}

// The failure message is what a gate hold shows, so it must carry both
// numbers and both limits: a reader has to be able to tell a loaded host from
// a real regression without rerunning.
func TestCheckInitCostMessageNamesBothMeasures(t *testing.T) {
	err := CheckInitCost(Cost{Wall: 12 * time.Second, CPU: 7 * time.Second}, 5*time.Second, 60*time.Second)
	if err == nil {
		t.Fatal("CheckInitCost returned nil for a CPU-over-budget cost")
	}
	for _, want := range []string{"7s", "5s", "12s"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}
