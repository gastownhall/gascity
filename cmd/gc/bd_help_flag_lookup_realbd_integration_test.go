//go:build integration && !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/bdflags"
)

// TestRealBdAnswersALeadingHelpFlagAsGcResolvesIt runs the help-producing
// cases of TestGcBdSplitReadsALeadingHelpFlagAsBdDoes against a real bd
// (the pinned release bd, or GC_TEST_BD_BIN with GC_TEST_BD_INVENTORY naming
// its inventory) in an empty scratch home: the command whose help bd prints
// is the one gc's Resolve names.
func TestRealBdAnswersALeadingHelpFlagAsGcResolvesIt(t *testing.T) {
	bd := bazeltest.DataPath(t, "GC_TEST_PINNED_BD_BIN")
	name := "bd-1.5.1"
	if bd == "" {
		bd = strings.TrimSpace(os.Getenv("GC_TEST_BD_BIN"))
		if n := strings.TrimSpace(os.Getenv("GC_TEST_BD_INVENTORY")); n != "" {
			name = n
		}
	}
	if bd == "" {
		t.Skip("needs a real bd (GC_TEST_PINNED_BD_BIN, set by the integration build, or GC_TEST_BD_BIN)")
	}
	inv := bdflags.InventoryByName(name)
	if inv == nil {
		t.Fatalf("no pinned inventory %q", name)
	}
	home := t.TempDir()
	env := []string{
		"HOME=" + home,
		"PATH=/usr/bin:/bin",
		"BEADS_DIR=" + filepath.Join(home, "no-workspace", ".beads"),
	}
	checked := 0
	for _, c := range bdHelpFlagLookupCases(inv) {
		if !c.help || strings.Contains(c.argv, "help --") || strings.Contains(c.argv, "help -h --") {
			continue // only argvs that ask for help and carry no other help-command flag
		}
		res, err := inv.Resolve(strings.Fields(c.argv))
		if err != nil || res.Path != c.path || !res.Help {
			t.Errorf("%s: Resolve(%q) = %q help %v, %v; want %q help", name, c.argv, res.Path, res.Help, err, c.path)
			continue
		}
		cmd := exec.Command(bd, strings.Fields(c.argv)...)
		cmd.Dir = home
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%s: bd %s: %v\n%s", name, c.argv, err, out)
			continue
		}
		if v := bdflags.ParseHelp(string(out), c.path == ""); !v.AnswersAs(c.path) {
			t.Errorf("%s: bd %s printed help with usage %q; gc resolves %q", name, c.argv, v.Usage, c.path)
		}
		checked++
	}
	if checked < 20 {
		t.Fatalf("only %d help argvs checked", checked)
	}
	t.Logf("%s (%s): %d help argvs answered as gc resolves them", bd, name, checked)
}
