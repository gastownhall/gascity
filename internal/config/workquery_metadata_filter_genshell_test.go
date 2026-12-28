package config

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/genshell"
	"github.com/gastownhall/gascity/internal/genshell/genshelltest"
)

// The embedded interpreter that runs generated programs on Windows
// (internal/genshell, with gojq for jq) must support the client-side re-check
// exactly as sh and jq do: `jq -rs --arg ...`, the "${v%% *}" / "${v#* }"
// split, and the stderr warning. This runs on every platform, so a form the
// interpreter cannot run fails here and not only on a Windows runner.
func TestGeneratedRecheckRunsInTheEmbeddedInterpreter(t *testing.T) {
	all := mfRows(mfForeign, mfAssigned, mfUnrouted, mfForeignWorkflow, mfMine, mfWorkflow)
	for name, tc := range map[string]struct {
		command string
		check   func(t *testing.T, stdout string)
	}{
		"routed": {mfAgent().EffectiveRoutedPoolQueryFor(QueryTopology{}), func(t *testing.T, stdout string) {
			if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-mine"}) {
				t.Fatalf("routed tier served %v, want [gcg-mine]", ids)
			}
		}},
		"demand": {mfAgent().EffectivePoolDemandQueryFor(QueryTopology{}), func(t *testing.T, stdout string) {
			if got := strings.TrimSpace(stdout); got != "2" {
				t.Fatalf("pool demand = %q, want 2", got)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFakeBin(t, filepath.Join(dir, "bd"), mfFakeBd)
			writeFakeBin(t, filepath.Join(dir, "gc"), mfFakeBd)
			prog, err := genshell.Parse(tc.command)
			if err != nil {
				t.Fatalf("genshell.Parse: %v", err)
			}
			var stdout, stderr strings.Builder
			err = prog.Run(context.Background(), genshell.Options{
				Env:    []string{"PATH=" + dir, "MF_READY=" + all},
				Stdout: &stdout,
				Stderr: &stderr,
				Exec:   genshelltest.ScriptFakes,
			})
			var exit *genshell.ExitError
			if err != nil && !errors.As(err, &exit) {
				t.Fatalf("Run: %v", err)
			}
			if err != nil {
				t.Fatalf("exit %d, stderr %q", exit.Status, stderr.String())
			}
			tc.check(t, stdout.String())
			if !strings.Contains(stderr.String(), WorkQueryFilterWarningPrefix) {
				t.Errorf("stderr = %q, want the client-side filter warning", stderr.String())
			}
		})
	}
}

// runGenshellWithFakeBd runs command in the embedded interpreter with bdScript,
// staged as both `bd` and `gc`, as the only programs on PATH and env added,
// failing on a non-zero exit.
func runGenshellWithFakeBd(t *testing.T, command, bdScript string, env []string) (stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	writeFakeBin(t, filepath.Join(dir, "bd"), bdScript)
	writeFakeBin(t, filepath.Join(dir, "gc"), bdScript)
	prog, err := genshell.Parse(command)
	if err != nil {
		t.Fatalf("genshell.Parse: %v", err)
	}
	var out, errOut strings.Builder
	err = prog.Run(context.Background(), genshell.Options{
		Env:    append([]string{"PATH=" + dir}, env...),
		Stdout: &out,
		Stderr: &errOut,
		Exec:   genshelltest.ScriptFakes,
	})
	if err != nil {
		t.Fatalf("genshell run: %v (stderr %q)", err, errOut.String())
	}
	return out.String(), errOut.String()
}
