//go:build unix

package dolt_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoltHealthOrderIsDiagnosticOnly(t *testing.T) {
	root := repoRoot(t)
	orderPath := filepath.Join(root, "orders", "dolt-health.toml")
	data, err := os.ReadFile(orderPath)
	if err != nil {
		t.Fatalf("read dolt-health order: %v", err)
	}

	text := string(data)
	if !strings.Contains(text, `exec = "gc dolt health --json | gc dolt health-check"`) {
		t.Fatalf("dolt-health order should run bounded health JSON, got:\n%s", text)
	}
	for _, forbidden := range []string{"gc dolt start", "gc dolt status"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("dolt-health order must not call %q directly:\n%s", forbidden, text)
		}
	}
}

func TestDoltHealthCheckFailsUnreachableReportWithUsefulMessage(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "commands", "health-check", "run.sh")
	input := `{
  "server": {
    "running": true,
    "reachable": false,
    "pid": 123,
    "port": 3311,
    "latency_ms": 0
  }
}`

	cmd := exec.Command("sh", script)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("health-check unexpectedly succeeded:\n%s", out)
	}
	for _, want := range []string{"Dolt server unreachable", "running=true", "pid=123", "port=3311"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("health-check output missing %q:\n%s", want, out)
		}
	}
}

// healthCheckCommand is the health-check script with report on stdin.
func healthCheckCommand(root, report string) *exec.Cmd {
	cmd := exec.Command("sh", filepath.Join(root, "commands", "health-check", "run.sh"))
	cmd.Stdin = strings.NewReader(report)
	return cmd
}

func TestDoltHealthCheckPassesReachableReport(t *testing.T) {
	root := repoRoot(t)
	input := `{
  "server": {
    "running": true,
    "reachable": true,
    "pid": 123,
    "port": 3311,
    "latency_ms": 12
  }
}`

	cmd := healthCheckCommand(root, input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("health-check failed: %v\n%s", err, out)
	}
}

// A running local server that fails the SELECT 1 probe is most likely stalled,
// not down, so health-check says so. Everything else keeps the old wording, and
// the report itself passes through untouched.
func TestDoltHealthCheckWordingByServerState(t *testing.T) {
	root := repoRoot(t)
	const (
		stalled = "Dolt server is running but did not answer a 5 s probe (pid=123 port=3311)"
		down    = "Dolt server unreachable: running="
	)
	report := func(running, reachable, external bool) string {
		return fmt.Sprintf(`{
  "server": {
    "running": %t,
    "reachable": %t,
    "external": %t,
    "pid": 123,
    "port": 3311,
    "latency_ms": 0
  }
}`, running, reachable, external)
	}
	cases := []struct {
		name     string
		report   string
		wantExit int
		want     []string
		wantNot  string
	}{
		{
			name: "running but not answering", report: report(true, false, false), wantExit: 1,
			want:    []string{stalled, "a storage stall freezes every query", "docs/troubleshooting/dolt-storage-stalls.md"},
			wantNot: down,
		},
		{name: "not running", report: report(false, false, false), wantExit: 1, want: []string{down + "false"}, wantNot: stalled},
		{name: "external endpoint", report: report(true, false, true), wantExit: 1, want: []string{down + "true"}, wantNot: stalled},
		{name: "reachable", report: report(true, true, false), wantExit: 0, wantNot: "Dolt server"},
	}
	// The script reads the report with jq when present and with sed otherwise.
	noJQ := t.TempDir()
	for _, tool := range []string{"cat", "dirname", "head", "sed", "sh", "tr"} {
		bin, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("look up %s: %v", tool, err)
		}
		if err := os.Symlink(bin, filepath.Join(noJQ, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for _, parser := range []string{"jq", "sed"} {
		for _, tc := range cases {
			t.Run(parser+"/"+tc.name, func(t *testing.T) {
				cmd := healthCheckCommand(root, tc.report)
				if parser == "sed" {
					cmd.Env = append(os.Environ(), "PATH="+noJQ)
				}
				var stdout, stderr strings.Builder
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				var exitErr *exec.ExitError
				if err != nil && !errors.As(err, &exitErr) {
					t.Fatalf("run health-check: %v", err)
				}
				if got := cmd.ProcessState.ExitCode(); got != tc.wantExit {
					t.Fatalf("exit = %d, want %d; stderr: %s", got, tc.wantExit, stderr.String())
				}
				for _, want := range tc.want {
					if !strings.Contains(stderr.String(), want) {
						t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
					}
				}
				if strings.Contains(stderr.String(), tc.wantNot) {
					t.Errorf("stderr = %q, must not contain %q", stderr.String(), tc.wantNot)
				}
				if stdout.String() != tc.report+"\n" {
					t.Errorf("stdout = %q, want the report unchanged", stdout.String())
				}
			})
		}
	}
}
