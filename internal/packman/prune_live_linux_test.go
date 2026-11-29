//go:build linux

package packman

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
)

func TestPruneLiveUseHelper(t *testing.T) {
	mode := os.Getenv("PACKMAN_PRUNE_HELPER")
	if mode == "" {
		return
	}
	path := os.Getenv("PACKMAN_PRUNE_PATH")
	if mode == "cwd" {
		if err := os.Chdir(path); err != nil {
			t.Fatal(err)
		}
	} else {
		file, err := os.Open(filepath.Join(path, "pack.toml"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close() //nolint:errcheck
	}
	fmt.Println("ready")
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestPruneLiveProcessRefusal(t *testing.T) {
	for _, mode := range []string{"cwd", "fd"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			candidate := writeCacheClone(t, root, "held", time.Now().Add(-30*24*time.Hour))
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPruneLiveUseHelper$")
			for _, env := range os.Environ() {
				if !strings.HasPrefix(env, "TEST_SHARD_INDEX=") && !strings.HasPrefix(env, "TEST_TOTAL_SHARDS=") {
					cmd.Env = append(cmd.Env, env)
				}
			}
			cmd.Env = append(cmd.Env, "PACKMAN_PRUNE_HELPER="+mode, "PACKMAN_PRUNE_PATH="+candidate)
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = input.Close()
				if err := cmd.Wait(); err != nil {
					t.Errorf("helper: %v", err)
				}
			}()
			scanner := bufio.NewScanner(output)
			if !scanner.Scan() || scanner.Text() != "ready" {
				t.Fatalf("helper readiness: %q %v", scanner.Text(), scanner.Err())
			}
			for _, apply := range []bool{false, true} {
				result, err := Prune(root, func() ([]PruneReference, error) { return nil, nil }, 7, apply)
				if err != nil || len(result.Entries) != 1 {
					t.Fatalf("result=%+v err=%v", result, err)
				}
				entry := result.Entries[0]
				if entry.Decision != "kept-in-use" || !strings.Contains(entry.Cause, fmt.Sprintf("/%d/", cmd.Process.Pid)) {
					t.Fatalf("entry=%+v", entry)
				}
				if _, err := os.Stat(candidate); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
