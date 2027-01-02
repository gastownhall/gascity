//go:build boxchannel_pid1 && linux

package pid1test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/gastownhall/gascity/internal/testutil"
)

const pid1FixtureMarker = "__boxchannel_pid1_fixture"

// This extra tag is a live container tier, run explicitly with a built agent
// image. No test skips or environment failures count as RED/GREEN evidence.
func TestTiniReapsOrphanWithoutStealingSupervisedChildStatus(t *testing.T) {
	image := os.Getenv("BOXCHANNEL_PID1_IMAGE")
	if image == "" {
		t.Fatal("set BOXCHANNEL_PID1_IMAGE to the built agent image for this live proof")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	// The first keep-id run of an image can spend most of a minute building the
	// ID-mapped copy of its files. Pay that once, outside the fixture deadlines.
	setupCtx, setupCancel := context.WithTimeout(context.Background(), 18*testutil.ExecRaceTimeout)
	defer setupCancel()
	if output, err := runOwnedPID1Container(setupCtx, t, "--entrypoint=/bin/true", image); err != nil {
		t.Fatalf("preparing the keep-id ID mapping of %s: %v (context: %v)\n%s", image, err, setupCtx.Err(), output)
	}
	for _, mode := range []string{"control", "supervise"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			// Relabel an owned copy, never the shared Bazel output.
			fixtureExecutable := filepath.Join(dir, "test-bin")
			if err := os.WriteFile(fixtureExecutable, fixture, 0o700); err != nil {
				t.Fatalf("copying owned PID1 fixture executable: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*testutil.ExecRaceTimeout)
			defer cancel()
			args := []string{"--volume", fixtureExecutable + ":/fixtures/test-bin:ro,Z", "--volume", dir + ":/fixture:rw,Z"}
			if mode == "supervise" {
				args = append(args, "--entrypoint=/usr/bin/tini", image, "--", "/fixtures/test-bin")
			} else {
				args = append(args, "--entrypoint=/fixtures/test-bin", image)
			}
			args = append(args, "-test.run=^TestBoxPID1Fixture$", "--", pid1FixtureMarker, mode, "/fixture")
			output, runErr := runOwnedPID1Container(ctx, t, args...)
			if ctx.Err() != nil {
				t.Fatalf("owned PID1 fixture did not finish: %v\n%s", ctx.Err(), output)
			}
			var exitErr *exec.ExitError
			if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 42 {
				t.Fatalf("PID1 fixture lost supervised status 42: err=%v\n%s", runErr, output)
			}
			want := "orphan: reaped"
			if mode == "control" {
				want = "orphan: zombie (control)"
			}
			if !bytes.Contains(output, []byte(want)) {
				t.Fatalf("PID1 fixture did not prove %q:\n%s", want, output)
			}
		})
	}
}

// runOwnedPID1Container runs one labeled container under the isolation and user
// mapping every run of this proof shares, and registers its cleanup on t.
func runOwnedPID1Container(ctx context.Context, t *testing.T, tail ...string) ([]byte, error) {
	t.Helper()
	token := "gc-boxchannel-" + strings.ToLower(rand.Text())
	args := append([]string{
		"run", "--rm", "--pull=never", "--name", token, "--label", "gc.boxchannel-test=" + token,
		"--network=none", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--userns=keep-id:uid=1001,gid=1001", "--user=1001:1001", "--env=GOMAXPROCS=2",
	}, tail...)
	t.Cleanup(func() { cleanupPID1Container(t, token) })
	return exec.CommandContext(ctx, "podman", args...).CombinedOutput()
}

func cleanupPID1Container(t *testing.T, token string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, "podman", "container", "inspect", "--format", `{{index .Config.Labels "gc.boxchannel-test"}}`, token).CombinedOutput()
	if err != nil {
		if strings.Contains(string(output), "no such") || strings.Contains(string(output), "does not exist") {
			return // --rm already removed this owned container.
		}
		t.Errorf("cannot verify owned-container cleanup: %v %s", err, output)
		return
	}
	if strings.TrimSpace(string(output)) != token {
		t.Error("container ownership label changed; refusing cleanup")
		return
	}
	if output, err := exec.CommandContext(ctx, "podman", "rm", "--force", token).CombinedOutput(); err != nil {
		t.Errorf("cleaning owned PID1 container: %v %s", err, output)
	}
}

func TestBoxPID1Fixture(_ *testing.T) {
	for i, arg := range os.Args {
		if arg == pid1FixtureMarker {
			code, err := runPID1Fixture(os.Args[i+1:])
			if err != nil {
				if _, writeErr := fmt.Fprintln(os.Stderr, err); writeErr != nil {
					os.Exit(98)
				}
				os.Exit(99)
			}
			os.Exit(code)
		}
	}
}

func pid1FixtureCommand(mode, dir, control string) *exec.Cmd {
	return exec.Command(os.Args[0], "-test.run=^TestBoxPID1Fixture$", "--", pid1FixtureMarker, mode, dir, control)
}

func runPID1Fixture(args []string) (int, error) {
	if len(args) < 2 {
		return 0, errors.New("PID1 fixture needs mode and directory")
	}
	mode, dir := args[0], args[1]
	control := "false"
	if len(args) > 2 {
		control = args[2]
	}
	switch mode {
	case "supervise":
		comm, err := os.ReadFile("/proc/1/comm")
		if err != nil {
			return 0, fmt.Errorf("reading PID1 identity: %w", err)
		}
		if strings.TrimSpace(string(comm)) != "tini" {
			return 0, fmt.Errorf("positive fixture PID1 is %q, want tini", strings.TrimSpace(string(comm)))
		}
		command := pid1FixtureCommand("monitor", dir, "false")
		return boxchannel.Supervise(context.Background(), command.Args, os.Stdout, os.Stderr, nil)
	case "control":
		command := pid1FixtureCommand("monitor", dir, "true")
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		err := command.Run()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 0, err
	case "fork":
		// Deliberately detach a grandchild. Its PID is later found in /proc;
		// no PID/status file is used and no host process is touched.
		command := pid1FixtureCommand("orphan", dir, control)
		process, err := os.StartProcess(command.Path, command.Args, &os.ProcAttr{Env: os.Environ(), Files: []*os.File{os.Stdin, os.Stdout, os.Stderr}})
		if err != nil {
			return 0, err
		}
		if err := process.Release(); err != nil {
			return 0, err
		}
		return 13, nil
	case "orphan":
		err := awaitPID1Fact(func() (bool, error) {
			_, err := os.Stat(filepath.Join(dir, "release"))
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return err == nil, err
		})
		return 77, err
	case "monitor":
		command := pid1FixtureCommand("fork", dir, control)
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		var exitErr *exec.ExitError
		if err := command.Run(); err == nil {
			return 0, errors.New("fork fixture reported success instead of status 13")
		} else if !errors.As(err, &exitErr) || exitErr.ExitCode() != 13 {
			return 0, fmt.Errorf("fork fixture status was lost: %w", err)
		}
		var pid int
		if err := awaitPID1Fact(func() (bool, error) {
			var err error
			pid, err = findFixtureOrphan(dir)
			return pid != 0, err
		}); err != nil {
			return 0, err
		}
		if err := os.WriteFile(filepath.Join(dir, "release"), []byte("exit"), 0o600); err != nil {
			return 0, err
		}
		if err := awaitPID1Fact(func() (bool, error) {
			stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
			if errors.Is(err, os.ErrNotExist) {
				if control == "true" {
					return false, errors.New("no-reaper control failed to retain its zombie")
				}
				return true, nil
			}
			if err != nil {
				return false, err
			}
			fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
			if len(fields) == 0 {
				return false, errors.New("malformed orphan process stat")
			}
			return control == "true" && fields[0] == "Z", nil
		}); err != nil {
			return 0, err
		}
		message := "orphan: reaped"
		if control == "true" {
			message = "orphan: zombie (control)"
		}
		_, err := fmt.Fprintln(os.Stdout, message)
		return 42, err
	}
	return 0, fmt.Errorf("unknown PID1 fixture mode %q", mode)
}

func awaitPID1Fact(fact func() (bool, error)) error {
	deadline := time.NewTimer(testutil.ExecRaceTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ready, err := fact(); ready || err != nil {
			return err
		}
		select {
		case <-deadline.C:
			return errors.New("PID1 lifecycle fact did not arrive before the hang deadline")
		case <-ticker.C:
		}
	}
}

func findFixtureOrphan(dir string) (int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, err
	}
	marker := []byte(pid1FixtureMarker + "\x00orphan\x00" + dir + "\x00")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		command, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if bytes.Contains(command, marker) {
			return pid, nil
		}
	}
	return 0, nil
}
