package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/spf13/cobra"
)

// TestDoltSyncHelpUsesScriptHelp pins that "gc dolt sync --help" shows the
// script's own help, the only place that documents --gc.
func TestDoltSyncHelpUsesScriptHelp(t *testing.T) {
	packDir := filepath.Join(repoRootForLint(t), "examples", "bd", "dolt")
	entries, err := config.DiscoverPackCommands(fsys.OSFS{}, packDir, "dolt")
	if err != nil {
		t.Fatalf("DiscoverPackCommands: %v", err)
	}
	var syncEntry config.DiscoveredCommand
	found := false
	for _, entry := range entries {
		if len(entry.Command) == 1 && entry.Command[0] == "sync" {
			entry.BindingName = "dolt"
			syncEntry = entry
			found = true
			break
		}
	}
	if !found {
		t.Fatal("dolt pack has no sync command")
	}

	var stdout, stderr bytes.Buffer
	root := &cobra.Command{Use: "gc"}
	addDiscoveredCommandsToRoot(root, []config.DiscoveredCommand{syncEntry}, t.TempDir(), "throwaway-help", &stdout, &stderr, true)
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"dolt", "sync", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("gc dolt sync --help: %v\nstderr:\n%s", err, stderr.String())
	}

	for _, want := range []string{
		"--gc",
		"A database that no scope declares is not purged",
		"the command fails",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("gc dolt sync --help missing %q; got:\n%s", want, stdout.String())
		}
	}
}
