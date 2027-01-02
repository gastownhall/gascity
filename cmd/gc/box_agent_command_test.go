package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestBoxAgentCommandIsHiddenAndPrivate(t *testing.T) {
	root := newRootCmdWithOptions(io.Discard, io.Discard, rootCommandOptions{})
	for _, path := range []string{"gc box-agent", "gc box-agent serve"} {
		t.Run(path, func(t *testing.T) {
			command, ok := findCommandByCanonicalPath(root, path)
			if !ok {
				t.Fatalf("missing runtime-channel command %q", path)
			}
			if !command.Hidden && !command.Parent().Hidden {
				t.Fatalf("%s is visible in public help", path)
			}
			var row *productMetricsCommandCensusEntry
			for i := range generatedProductMetricsCommandCensus {
				if generatedProductMetricsCommandCensus[i].Path == path {
					row = &generatedProductMetricsCommandCensus[i]
				}
			}
			if row == nil {
				t.Fatalf("missing checked command-census row for %s", path)
			}
			if row.Mode != productMetricsModeHiddenPrivate || row.Notice != productMetricsNoticeIneligible || row.Recording != productMetricsRecordingExcluded {
				t.Fatalf("%s census: mode=%s notice=%s recording=%s, want hidden-private/ineligible/excluded", path, row.Mode, row.Notice, row.Recording)
			}
		})
	}
}

func TestBoxAgentInvocationSkipsPackDiscovery(t *testing.T) {
	for _, args := range [][]string{
		{"box-agent", "serve", "--", "/bin/sh", "-c", "exit 0"},
		{"box-agent", "serve", "--help"},
		{"box-agent", "serve"},
	} {
		options := rootCommandOptionsForArgs(args)
		if options.discoverPackCommands || options.eagerPackCommandDiscovery {
			t.Errorf("%q discovers packs/city configuration on the private box path", args)
		}
	}
}

func TestBoxAgentServeHelpInvokesRegisteredCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	root := newRootCmdWithOptions(&stdout, &stderr, rootCommandOptions{})
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"box-agent", "serve", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("box-agent serve --help: %v; stderr=%q", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "gc box-agent serve") {
		t.Fatalf("private serve help did not resolve its command: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestBoxAgentServePreservesDashSeparatedChildArguments(t *testing.T) {
	want := []string{"/bin/sh", "-c", "printf '%s' \"$1\"", "--", "-leading", "line\nbreak", "雪", ""}
	var stdout, stderr bytes.Buffer
	var got []string
	calls := 0
	command := newBoxAgentCmd(&stdout, &stderr, func(_ context.Context, args []string) (int, error) {
		calls++
		got = slices.Clone(args)
		return 0, nil
	})
	root := &cobra.Command{Use: "gc", SilenceErrors: true, SilenceUsage: true}
	root.AddCommand(command)
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"box-agent", "serve", "--"}, want...))
	if err := root.Execute(); err != nil {
		t.Fatalf("private child command invocation: %v", err)
	}
	if calls != 1 || !slices.Equal(got, want) {
		t.Fatalf("core runner got %q in %d calls, want byte-preserved %q once", got, calls, want)
	}
}

func TestBoxAgentServeReturnsTheSupervisedChildExitStatus(t *testing.T) {
	command := newBoxAgentCmd(io.Discard, io.Discard, func(_ context.Context, _ []string) (int, error) { return 42, nil })
	root := &cobra.Command{Use: "gc", SilenceErrors: true, SilenceUsage: true}
	root.AddCommand(command)
	root.SetArgs([]string{"box-agent", "serve", "--", "child"})
	var exitError *commandExitError
	if err := root.Execute(); !errors.As(err, &exitError) || exitError.ExitCode() != 42 {
		t.Fatalf("private command lost child exit status 42: %v", err)
	}
}

func TestBoxAgentRootFactoryUsesInjectedCoreRunner(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	args := []string{"box-agent", "serve", "--", "child-fixture"}
	options := rootCommandOptionsForArgs(args)
	calls := 0
	options.boxAgentServe = func(_ context.Context, child []string) (int, error) {
		calls++
		if !slices.Equal(child, []string{"child-fixture"}) {
			t.Errorf("root factory changed core argv: %q", child)
		}
		return 0, nil
	}
	var stdout, stderr bytes.Buffer
	code := runWithRootCommandOptions(args, &stdout, &stderr, options)
	if code != 0 || calls != 1 {
		t.Fatalf("root did not invoke the private core runner once: code=%d calls=%d stderr=%q", code, calls, stderr.String())
	}
}
