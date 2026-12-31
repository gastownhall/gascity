package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/bootstrap/packs/core"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// controlDispatcherLaunchChildEnv carries the JSON-encoded
// controlDispatcherLaunchChildArgs of a cmd/gc test binary started through
// the control-dispatcher start command in place of gc.
const controlDispatcherLaunchChildEnv = "GC_TEST_CONTROL_DISPATCHER_LAUNCH_CHILD"

type controlDispatcherLaunchChildArgs struct {
	CityPath   string `json:"city_path"`
	ResultPath string `json:"result_path"`
}

type controlDispatcherLaunchResult struct {
	Args       []string `json:"args"`
	Executable string   `json:"executable"`
	Trace      string   `json:"trace"`
}

// maybeRunControlDispatcherLaunchChild records how the start command ran this
// binary, then applies the trace default and writes a trace line as gc
// convoy control --serve --follow does.
func maybeRunControlDispatcherLaunchChild() {
	raw := os.Getenv(controlDispatcherLaunchChildEnv)
	if raw == "" {
		return
	}
	var args controlDispatcherLaunchChildArgs
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		fmt.Fprintf(os.Stderr, "control dispatcher launch child: decoding args: %v\n", err) //nolint:errcheck
		os.Exit(97)
	}
	applyManagedWorkflowTraceDefault(args.CityPath)
	workflowTracef("control dispatcher launch child started")
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "control dispatcher launch child: %v\n", err) //nolint:errcheck
		os.Exit(97)
	}
	data, err := json.Marshal(controlDispatcherLaunchResult{
		Args:       os.Args,
		Executable: exe,
		Trace:      os.Getenv("GC_WORKFLOW_TRACE"),
	})
	if err == nil {
		err = os.WriteFile(args.ResultPath, data, 0o644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "control dispatcher launch child: writing result: %v\n", err) //nolint:errcheck
		os.Exit(97)
	}
	os.Exit(0)
}

// TestControlDispatcherStartCommandLaunchesGCBin runs the core pack's
// control-dispatcher start_command, rendered as a session renders it, through
// the platform shell the runtimes use. It must run the exact binary GC_BIN
// names (a path with a space, not named gc, behind a decoy gc on PATH), or gc
// from PATH when GC_BIN is unset, with the follow arguments, and the
// dispatcher's trace must land under .gc/runtime/.
func TestControlDispatcherStartCommandLaunchesGCBin(t *testing.T) {
	data, err := core.PackFS.ReadFile("agents/control-dispatcher/agent.toml")
	if err != nil {
		t.Fatalf("reading the core control-dispatcher agent: %v", err)
	}
	var agent struct {
		StartCommand string `toml:"start_command"`
	}
	if _, err := toml.Decode(string(data), &agent); err != nil {
		t.Fatalf("decoding the core control-dispatcher agent: %v", err)
	}
	const name = "myrig/control-dispatcher"
	command := expandSessionSetup([]string{agent.StartCommand}, SessionSetupContext{Agent: name})[0]
	if strings.Contains(command, "{{") {
		t.Fatalf("start_command did not render: %q", command)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := ""
	if goruntime.GOOS == "windows" {
		exe = ".exe"
	}
	gcBin := filepath.Join(t.TempDir(), "gc bin", "gc-dev"+exe)
	linkOrCopyTestBinary(t, self, gcBin)
	decoyDir := t.TempDir()
	decoyGC := filepath.Join(decoyDir, "gc"+exe)
	linkOrCopyTestBinary(t, self, decoyGC)

	for _, tc := range []struct {
		name     string
		gcBinEnv string
		want     string
	}{
		{name: "GC_BIN", gcBinEnv: gcBin, want: gcBin},
		{name: "gc on PATH", want: decoyGC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			resultPath := filepath.Join(t.TempDir(), "result.json")
			rawArgs, err := json.Marshal(controlDispatcherLaunchChildArgs{CityPath: cityPath, ResultPath: resultPath})
			if err != nil {
				t.Fatal(err)
			}
			env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
				key, _, _ := strings.Cut(kv, "=")
				switch strings.ToUpper(key) {
				case "PATH", "GC_BIN", "GC_WORKFLOW_TRACE", "GC_SLING_TRACE", "GC_CONTROL_DISPATCHER_TRACE_DEFAULT":
					return true
				}
				return false
			})
			env = append(env,
				"PATH="+decoyDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				controlDispatcherLaunchChildEnv+"="+string(rawArgs),
			)
			if tc.gcBinEnv != "" {
				env = append(env, "GC_BIN="+tc.gcBinEnv)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cmd, err := runtime.ShellCommandContext(ctx, command)
			if err != nil {
				t.Fatalf("ShellCommandContext(%q): %v", command, err)
			}
			cmd.Env = env
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("running %q: %v\n%s", command, err, out)
			}

			raw, err := os.ReadFile(resultPath)
			if err != nil {
				t.Fatalf("the start command did not run the dispatcher binary: %v", err)
			}
			var got controlDispatcherLaunchResult
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if !samePath(got.Executable, tc.want) {
				t.Errorf("ran %q, want %q", got.Executable, tc.want)
			}
			if tc.gcBinEnv != "" && (len(got.Args) == 0 || got.Args[0] != tc.gcBinEnv) {
				t.Errorf("argv[0] = %q, want GC_BIN %q", got.Args, tc.gcBinEnv)
			}
			if want := []string{"convoy", "control", "--serve", "--follow", name}; len(got.Args) == 0 || !slices.Equal(got.Args[1:], want) {
				t.Errorf("args = %q, want %q", got.Args, want)
			}
			if want := citylayout.ControlDispatcherTraceDefaultPath(cityPath); got.Trace != want {
				t.Errorf("GC_WORKFLOW_TRACE = %q, want %q", got.Trace, want)
			}
			if !strings.Contains(got.Trace, filepath.Join(".gc", "runtime")+string(filepath.Separator)) {
				t.Errorf("trace %q is not under .gc/runtime, where the config watcher ignores it", got.Trace)
			}
			if _, err := os.Stat(got.Trace); err != nil {
				t.Errorf("trace not written: %v", err)
			}
		})
	}
}

// TestApplyManagedWorkflowTraceDefault pins the trace a managed control
// dispatcher writes: GC_WORKFLOW_TRACE, else the injected
// GC_CONTROL_DISPATCHER_TRACE_DEFAULT, else the city default; its directory
// is created.
func TestApplyManagedWorkflowTraceDefault(t *testing.T) {
	for _, tc := range []struct {
		name            string
		workflowTrace   bool
		injectedDefault bool
	}{
		{name: "city default"},
		{name: "injected default", injectedDefault: true},
		{name: "explicit trace wins", workflowTrace: true, injectedDefault: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			want := citylayout.ControlDispatcherTraceDefaultPath(cityPath)
			t.Setenv("GC_WORKFLOW_TRACE", "")
			t.Setenv("GC_CONTROL_DISPATCHER_TRACE_DEFAULT", "")
			if tc.injectedDefault {
				want = filepath.Join(t.TempDir(), "runtime-root", "control-dispatcher-trace.log")
				t.Setenv("GC_CONTROL_DISPATCHER_TRACE_DEFAULT", want)
			}
			if tc.workflowTrace {
				want = filepath.Join(t.TempDir(), "override", "dispatcher.log")
				t.Setenv("GC_WORKFLOW_TRACE", want)
			}

			applyManagedWorkflowTraceDefault(cityPath)

			if got := os.Getenv("GC_WORKFLOW_TRACE"); got != want {
				t.Fatalf("GC_WORKFLOW_TRACE = %q, want %q", got, want)
			}
			if info, err := os.Stat(filepath.Dir(want)); err != nil || !info.IsDir() {
				t.Fatalf("trace directory %q not created: %v", filepath.Dir(want), err)
			}
		})
	}
}

// TestRunWorkflowServeFollowAppliesTraceDefault pins that only
// runWorkflowServe's follow mode, the managed dispatcher, exports and writes
// the default workflow trace.
func TestRunWorkflowServeFollowAppliesTraceDefault(t *testing.T) {
	setup := func(t *testing.T) string {
		t.Helper()
		clearGCEnv(t)
		disableManagedDoltRecoveryForTest(t)

		cityDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n\n[daemon]\nformula_v2 = true\n"+testControlDispatcherAgentTOML("")), 0o644); err != nil {
			t.Fatalf("write city.toml: %v", err)
		}
		t.Setenv("GC_CITY", cityDir)
		t.Setenv("GC_SESSION_ID", "gc-session-1")
		t.Setenv("GC_SESSION_NAME", "control-dispatcher")
		t.Setenv("GC_WORKFLOW_TRACE", "")
		t.Setenv("GC_CONTROL_DISPATCHER_TRACE_DEFAULT", "")

		prevCityFlag := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = prevCityFlag })
		return cityDir
	}

	t.Run("follow", func(t *testing.T) {
		cityDir := setup(t)
		// Failing to open the event provider ends the follow loop before it
		// drains or waits.
		errStop := errors.New("stop before the follow loop")
		prevProvider := workflowServeOpenEventsProvider
		workflowServeOpenEventsProvider = func(io.Writer) (events.Provider, error) { return nil, errStop }
		t.Cleanup(func() { workflowServeOpenEventsProvider = prevProvider })

		if err := runWorkflowServe("control-dispatcher", true, io.Discard, io.Discard); !errors.Is(err, errStop) {
			t.Fatalf("runWorkflowServe = %v, want %v", err, errStop)
		}

		want := citylayout.ControlDispatcherTraceDefaultPath(cityDir)
		if got := os.Getenv("GC_WORKFLOW_TRACE"); !samePath(got, want) {
			t.Errorf("GC_WORKFLOW_TRACE = %q, want %q", got, want)
		}
		if _, err := os.Stat(want); err != nil {
			t.Errorf("trace not written: %v", err)
		}
	})

	t.Run("one-shot", func(t *testing.T) {
		setup(t)
		prevList := workflowServeList
		prevInterval := workflowServeIdlePollInterval
		prevAttempts := workflowServeIdlePollAttempts
		workflowServeList = func(_, _ string, _ map[string]string) ([]hookBead, error) { return nil, nil }
		workflowServeIdlePollInterval = 0
		workflowServeIdlePollAttempts = 0
		t.Cleanup(func() {
			workflowServeList = prevList
			workflowServeIdlePollInterval = prevInterval
			workflowServeIdlePollAttempts = prevAttempts
		})

		if err := runWorkflowServe("control-dispatcher", false, io.Discard, io.Discard); err != nil {
			t.Fatalf("runWorkflowServe: %v", err)
		}
		if got := os.Getenv("GC_WORKFLOW_TRACE"); got != "" {
			t.Errorf("GC_WORKFLOW_TRACE = %q, want it left empty", got)
		}
	})
}

func linkOrCopyTestBinary(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(src, dst); err == nil {
		return
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close() //nolint:errcheck
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close() //nolint:errcheck
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
