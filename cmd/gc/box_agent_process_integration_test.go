//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
)

const boxCommandProcessMarker = "__box_agent_command_process_fixture"

func TestBoxAgentCommandProcessHelper(_ *testing.T) {
	for i, arg := range os.Args {
		if arg == boxCommandProcessMarker {
			if i+1 < len(os.Args) && os.Args[i+1] == "__fake_core_success" {
				args := os.Args[i+2:]
				options := rootCommandOptionsForArgs(args)
				options.boxAgentServe = func(_ context.Context, _ []string) (int, error) {
					if _, err := os.Stdout.WriteString("box-core-ran\n"); err != nil {
						return 1, err
					}
					return 0, nil
				}
				os.Exit(runWithRootCommandOptions(args, os.Stdout, os.Stderr, options))
			}
			os.Exit(mainExitCode(os.Args[i+1:], os.Stdout, os.Stderr))
		}
	}
}

func snapshotBoxHome(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		files[rel] = entry.Type().String()
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[rel] += string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestBoxAgentProcessBypassesHomeConfigAndNoticeHooks(t *testing.T) {
	for _, test := range []struct {
		name    string
		args    []string
		help    bool
		success bool
	}{
		{"serve help", []string{"box-agent", "serve", "--help"}, true, false},
		{"missing child", []string{"box-agent", "serve"}, false, false},
		{"successful core invocation", []string{"box-agent", "serve", "--", "child-fixture"}, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			city := t.TempDir()
			if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[invalid toml\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "sentinel"), []byte("unchanged"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := snapshotBoxHome(t, home)
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
			defer cancel()
			args := []string{"-test.run=^TestBoxAgentCommandProcessHelper$", "--", boxCommandProcessMarker}
			if test.success {
				args = append(args, "__fake_core_success")
			}
			args = append(args, "--city", city)
			args = append(args, test.args...)
			cmd := exec.CommandContext(ctx, executable, args...)
			cmd.Dir = city
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GC_HOME=" + home,
				"XDG_CONFIG_HOME=" + home, "XDG_CACHE_HOME=" + home, "XDG_DATA_HOME=" + home,
				"XDG_RUNTIME_DIR=" + t.TempDir(), "GC_SESSION=fake", "GC_BEADS=file",
				"GC_DOLT=skip", "GC_BOOTSTRAP=skip", "SHELL=/bin/sh",
				"GC_TESTENV_PASSTHROUGH=GC_HOME,GC_SESSION,GC_BEADS,GC_DOLT,GC_BOOTSTRAP",
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			runErr := cmd.Run()
			if ctx.Err() != nil {
				t.Fatalf("private command did not finish: %v", ctx.Err())
			}
			if test.success {
				if runErr != nil || !strings.Contains(stdout.String(), "box-core-ran") {
					t.Errorf("private success path did not invoke core: err=%v stdout=%q stderr=%q", runErr, stdout.String(), stderr.String())
				}
			} else if test.help {
				if runErr != nil || !strings.Contains(stdout.String(), "gc box-agent serve") {
					t.Errorf("private help: err=%v stdout=%q stderr=%q", runErr, stdout.String(), stderr.String())
				}
			} else {
				var exitErr *exec.ExitError
				if !errors.As(runErr, &exitErr) || exitErr.ExitCode() == 0 {
					t.Errorf("missing child did not fail: %v", runErr)
				}
				if strings.Contains(stderr.String(), "unknown command") {
					t.Error("missing child never reached the registered private command")
				}
			}
			output := strings.ToLower(stdout.String() + stderr.String())
			for _, forbidden := range []string{"anonymous usage", "gc metrics", "parsing city", "loading city", "invalid toml"} {
				if strings.Contains(output, forbidden) {
					t.Errorf("private command reached unrelated hook %q", forbidden)
				}
			}
			if after := snapshotBoxHome(t, home); !reflect.DeepEqual(after, before) {
				t.Errorf("private command changed HOME: before=%v after=%v", before, after)
			}
		})
	}
}
