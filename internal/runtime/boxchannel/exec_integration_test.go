//go:build integration

package boxchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
)

const execHelperMarker = "__boxchannel_exec_fixture"

func TestBoxExecHelper(_ *testing.T) {
	var args []string
	for i, arg := range os.Args {
		if arg == execHelperMarker {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		return
	}
	switch args[0] {
	case "echo":
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			os.Exit(90)
		}
	case "argv":
		if err := json.NewEncoder(os.Stdout).Encode(args[1:]); err != nil {
			os.Exit(91)
		}
	case "nonzero":
		if _, err := os.Stdout.Write([]byte{0, 255, 'o'}); err != nil {
			os.Exit(92)
		}
		if _, err := os.Stderr.Write([]byte{128, 0, 'e'}); err != nil {
			os.Exit(93)
		}
		os.Exit(42)
	case "output":
		n, err := strconv.Atoi(args[1])
		if err != nil {
			os.Exit(94)
		}
		if _, err := os.Stdout.Write(bytes.Repeat([]byte{255}, n)); err != nil {
			os.Exit(95)
		}
	case "side-effect":
		if err := os.WriteFile(args[1], []byte("started"), 0o600); err != nil {
			os.Exit(96)
		}
	case "split":
		for i, stream := range []*os.File{os.Stdout, os.Stderr} {
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				os.Exit(94)
			}
			if _, err := stream.Write(bytes.Repeat([]byte{255}, n)); err != nil {
				os.Exit(95)
			}
		}
	case "drain":
		for _, stream := range []*os.File{os.Stdout, os.Stderr} {
			if _, err := stream.Write(bytes.Repeat([]byte{255}, 1<<20)); err != nil {
				os.Exit(95)
			}
		}
		if err := os.WriteFile(args[1], []byte("all output written"), 0o600); err != nil {
			os.Exit(96)
		}
	default:
		os.Exit(97)
	}
	os.Exit(0)
}

func execFixtureArgv(t *testing.T, mode string, args ...string) []string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{executable, "-test.run=^TestBoxExecHelper$", "--", execHelperMarker, mode}
	return append(argv, args...)
}

func execTestOptions() execOptions {
	return execOptions{outputCap: 512 << 10, cancelGrace: 2 * time.Second}
}

func TestExecPreservesArgvAndBinaryStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	args := []string{"", "雪", "'quoted'", "line\nbreak", "--", "-leading", "$(literal)"}
	result, err := runExec(ctx, execFixtureArgv(t, "argv", args...), nil, execTestOptions())
	if err != nil || result.Exit != 0 {
		t.Fatalf("exec argv: exit=%d err=%v", result.Exit, err)
	}
	var got []string
	if err := json.Unmarshal(result.Out, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, args) {
		t.Fatalf("argv = %q, want byte-preserved %q", got, args)
	}
	for _, stdin := range [][]byte{nil, {}, {0, 255, 128, '\n'}} {
		result, err := runExec(ctx, execFixtureArgv(t, "echo"), stdin, execTestOptions())
		if err != nil || result.Exit != 0 || !bytes.Equal(result.Out, stdin) || len(result.Err) != 0 {
			t.Fatalf("binary stdin round trip: %+v err=%v", result, err)
		}
	}
}

func TestExecKeepsNonzeroStatusAndSeparateStderr(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	result, err := runExec(ctx, execFixtureArgv(t, "nonzero"), nil, execTestOptions())
	if err != nil {
		t.Fatalf("process exit was misclassified as start/transport error: %v", err)
	}
	if result.Exit != 42 || !bytes.Equal(result.Out, []byte{0, 255, 'o'}) || !bytes.Equal(result.Err, []byte{128, 0, 'e'}) {
		t.Fatalf("nonzero exec result = %+v", result)
	}
}

func TestExecStartFailureIsDistinctFromProcessExit(t *testing.T) {
	for _, argv := range [][]string{nil, {}, {filepath.Join(t.TempDir(), "missing-command")}} {
		_, err := runExec(context.Background(), argv, nil, execTestOptions())
		if !errors.Is(err, errExecStart) {
			t.Errorf("start failure for %q = %v, want typed start error", argv, err)
		}
	}
}

func TestExecOutputCapCountsRawBytes(t *testing.T) {
	const capBytes = 1024
	for _, size := range []int{capBytes - 1, capBytes, capBytes + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
			defer cancel()
			options := execTestOptions()
			options.outputCap = capBytes
			result, err := runExec(ctx, execFixtureArgv(t, "output", strconv.Itoa(size)), nil, options)
			if size > capBytes {
				if !errors.Is(err, errOutputTooLarge) {
					t.Fatalf("cap+1: err=%v, want typed output_too_large", err)
				}
				if len(result.Out)+len(result.Err) > capBytes {
					t.Fatal("output exceeded the bounded capture")
				}
			} else if err != nil || result.Exit != 0 || !bytes.Equal(result.Out, bytes.Repeat([]byte{255}, size)) {
				t.Fatalf("at/below raw cap: exit=%d bytes=%d err=%v", result.Exit, len(result.Out), err)
			}
		})
	}
}

func TestExecCanceledBeforeDispatchHasNoSideEffect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "must-not-start")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := runExec(ctx, execFixtureArgv(t, "side-effect", path), nil, execTestOptions())
	if !errors.Is(err, errExecTimeout) {
		t.Fatalf("canceled exec = %v, want typed cancellation/timeout", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-canceled exec had a side effect: %v", err)
	}
}

func TestExecOutputCapIncludesBothStreamsAndStillDrainsTheChild(t *testing.T) {
	for _, stderrBytes := range []int{512, 513} {
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
		options := execTestOptions()
		options.outputCap = 1024
		result, err := runExec(ctx, execFixtureArgv(t, "split", "512", strconv.Itoa(stderrBytes)), nil, options)
		cancel()
		if stderrBytes == 512 {
			if err != nil || len(result.Out) != 512 || len(result.Err) != 512 {
				t.Fatalf("combined raw cap: stdout=%d stderr=%d err=%v", len(result.Out), len(result.Err), err)
			}
		} else if !errors.Is(err, errOutputTooLarge) || len(result.Out)+len(result.Err) > options.outputCap {
			t.Fatalf("combined raw cap+1 was not bounded/typed: stdout=%d stderr=%d err=%v", len(result.Out), len(result.Err), err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	marker := filepath.Join(t.TempDir(), "after-both-streams")
	options := execTestOptions()
	options.outputCap = 1024
	_, err := runExec(ctx, execFixtureArgv(t, "drain", marker), nil, options)
	if !errors.Is(err, errOutputTooLarge) {
		t.Fatalf("overflow did not complete with typed error: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("capture stopped without draining the child's remaining output: %v", err)
	}
}
