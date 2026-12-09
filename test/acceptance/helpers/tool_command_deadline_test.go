package acceptancehelpers

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A one-time setup command (bd init, database provisioning) is killed at the
// shared 60 s tool-command deadline when the host is loaded, and the test then
// fails before it reaches the behavior it is about (ga-2y7do7uf: the killed
// inits ran 60.2-61.0 s at load 100). These tests pin the rule that gives setup
// commands a deadline of their own while every other command keeps 60 s.

func TestToolCommandDeadlineRule(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want time.Duration
	}{
		{"bd init", []string{"init", "-p", "ct", "--skip-hooks", "-q"}, acceptanceSetupCommandTimeout},
		{"bd init --server", []string{"init", "--server", "--server-host", "127.0.0.1"}, acceptanceSetupCommandTimeout},
		{"bd show", []string{"show", "--json", "ct-1"}, acceptanceToolCommandTimeout},
		{"bd list", []string{"list"}, acceptanceToolCommandTimeout},
		{"bd create", []string{"create", "--json", "title", "-t", "task"}, acceptanceToolCommandTimeout},
		{"version probe", []string{"version"}, acceptanceToolCommandTimeout},
		{"no arguments", nil, acceptanceToolCommandTimeout},
		{"init only counts as the subcommand", []string{"show", "init"}, acceptanceToolCommandTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolCommandTimeout(tc.args...); got != tc.want {
				t.Fatalf("toolCommandTimeout(%q) = %s, want %s", tc.args, got, tc.want)
			}
		})
	}
}

func TestToolCommandDeadlinesStayBounded(t *testing.T) {
	if acceptanceToolCommandTimeout != time.Minute {
		t.Errorf("per-assertion deadline = %s, want it unchanged at 1m0s", acceptanceToolCommandTimeout)
	}
	// The killed inits ran 61.04 s at most; the setup deadline must clear that
	// with room, and stay finite and inside the 15 min the large acceptance
	// targets are allowed, so a hung init still fails its test there. (The
	// medium helpers_test, 5 min, is the documented exception.)
	if floor := 2 * time.Minute; acceptanceSetupCommandTimeout < floor {
		t.Errorf("setup deadline = %s, want at least %s (killed inits ran up to 61.04s)", acceptanceSetupCommandTimeout, floor)
	}
	if ceiling := 10 * time.Minute; acceptanceSetupCommandTimeout > ceiling {
		t.Errorf("setup deadline = %s, want at most %s so a hung init fails inside a large acceptance target's own timeout", acceptanceSetupCommandTimeout, ceiling)
	}
}

// The topology helper's `bd init --server` is the second place the constant was
// read; it must follow the same rule rather than keep its own copy.
func TestProvisionCommandGetsTheSetupDeadline(t *testing.T) {
	env := newCanaryEnv(t)
	up := &ExternalDolt{Host: "127.0.0.1", Port: "1", Database: "deadline_db"}
	_, ctx := up.provisionCommand(t, env, "bd", filepath.Join(t.TempDir(), "ws"), "hosted")
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("provision command has no deadline: a hung bd init would never fail its test")
	}
	if left := time.Until(deadline); left <= acceptanceToolCommandTimeout || left > acceptanceSetupCommandTimeout {
		t.Fatalf("provision command deadline is %s away, want within (%s, %s]", left, acceptanceToolCommandTimeout, acceptanceSetupCommandTimeout)
	}
}

func TestDeadlineKillMessageNamesCommandAndElapsedTime(t *testing.T) {
	got := deadlineKillMessage([]string{"/x/bd", "init", "-p", "ct"}, acceptanceSetupCommandTimeout, 300*time.Second+1500*time.Millisecond)
	for _, want := range []string{"/x/bd init -p ct", acceptanceSetupCommandTimeout.String(), "5m1.5s", "elapsed"} {
		if !strings.Contains(got, want) {
			t.Errorf("message %q does not contain %q", got, want)
		}
	}
}
