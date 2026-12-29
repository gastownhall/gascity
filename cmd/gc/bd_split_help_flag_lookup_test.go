//go:build !windows

package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// bdHelpFlagLookupCase is one argv and what gc bd does with it on a split
// city: forward it (help, the command's own help, path) or refuse it.
type bdHelpFlagLookupCase struct {
	argv    string
	forward bool
	path    string // the command bd's lookup finds
	help    bool   // bd prints path's help and runs nothing
}

// bdHelpFlagLookupCases are the leading-help argvs every pinned inventory
// answers the same way, plus, per command bd does not parse flags for, the
// argvs whose lookup lands on it.
func bdHelpFlagLookupCases(inv *bdflags.Inventory) []bdHelpFlagLookupCase {
	cases := []bdHelpFlagLookupCase{
		{"-h", true, "", true},
		{"--help", true, "", true},
		{"--help show", true, "", true},
		{"-h show", true, "", true},
		{"show --help", true, "show", true},
		{"show -h", true, "show", true},
		{"show demo-1 --help", true, "show", true},
		{"-h show close gc-1", true, "close", true},
		{"--help show close gc-1", true, "close", true},
		{"-h dep list", true, "list", true},
		{"-h show dep list", true, "dep list", true},
		{"dep -h list x", true, "dep", true},
		{"dep --help list x", true, "dep", true},
		{"--json -h show", true, "", true},
		{"-h --json show", true, "show", true},
		{"-h=true show", true, "show", true},
		{"--help=true show", true, "show", true},
		{"--help=false show demo-1", true, "show", false},
		{"-qh show", true, "show", true},
		{"-hq show", true, "show", true},
		{"help", true, "help", false},
		{"help show", true, "help", false},
		{"help dep list", true, "help", false},
		{"help -h", true, "help", true},
		{"help show --help", true, "help", true},
		{"-h show help --docs-root x", false, "help", true},
		{"help --docs-root x", false, "help", false},
		{"help --docs-root=x", false, "help", false},
		{"help --doc show", false, "help", false},
		{"help --all", false, "help", false},
		{"help --list", false, "help", false},
		{"help --json show", false, "help", false},
		{"help -- show", false, "help", false},
		{"help -h --docs-root x", false, "help", true},
	}
	for _, ic := range inv.Commands {
		if !ic.DisableFlagParsing {
			continue
		}
		p := ic.Path
		cases = append(cases,
			bdHelpFlagLookupCase{"-h show " + p + " x", false, p, false},
			bdHelpFlagLookupCase{"--help show " + p + " x", false, p, false},
			bdHelpFlagLookupCase{"-h close " + p, false, p, false},
			bdHelpFlagLookupCase{"--help list " + p + " --help", false, p, false},
			bdHelpFlagLookupCase{"-h --json " + p + " x", false, p, false},
			bdHelpFlagLookupCase{p + " --help", false, p, false},
			bdHelpFlagLookupCase{"--help " + p, true, "", true},
		)
	}
	return cases
}

// bdArgvRuns counts the parity fake bd's runs of argv, and, when word is
// set, its runs of any argv with word as an argument (gc's own store reads
// are neither).
func bdArgvRuns(log string, argv []string, word string) int {
	n := 0
	for _, line := range strings.Split(log, "\n") {
		got, ok := strings.CutPrefix(line, "argv=")
		if !ok {
			continue
		}
		if got == strings.Join(argv, " ") || word != "" && slices.Contains(strings.Fields(got), word) {
			n++
		}
	}
	return n
}

// TestGcBdSplitReadsALeadingHelpFlagAsBdDoes runs every case through gc's
// split-city resolution and through the in-process fake bd's own ExecuteC
// (cobra's lookup, with the help flag added to the found command only, as
// in bd), on every pinned inventory. Both must name the same command; gc
// forwards exactly the argvs bd answers with help or a vetted command.
func TestGcBdSplitReadsALeadingHelpFlagAsBdDoes(t *testing.T) {
	for _, inv := range bdflags.Inventories() {
		for _, c := range bdHelpFlagLookupCases(inv) {
			argv := strings.Fields(c.argv)
			fakePath, out, ferr := inProcessBdExec(inv, nil, argv)
			res, rerr := inv.Resolve(argv)
			if ferr != nil || rerr != nil {
				t.Errorf("%s: %q: fake bd err %v, Resolve err %v", inv.Name, c.argv, ferr, rerr)
				continue
			}
			ran := strings.HasPrefix(out, "ran ")
			if fakePath != c.path || res.Path != c.path || ran == c.help || res.Help != c.help {
				t.Errorf("%s: %q: fake bd answered as %q (ran %v), Resolve %q (help %v); want %q (help %v)", inv.Name, c.argv, fakePath, ran, res.Path, res.Help, c.path, c.help)
			}
			got := resolveBdSplitCommand(inv, argv, "/city")
			if forwarded := got.refusal == ""; forwarded != c.forward {
				t.Errorf("%s: %q: forwarded %v (refusal %q), want %v", inv.Name, c.argv, forwarded, got.refusal, c.forward)
				continue
			}
			if got.refusal == "" {
				if got.path != fakePath {
					t.Errorf("%s: %q: gc forwards as %q, bd answers as %q", inv.Name, c.argv, got.path, fakePath)
				}
				if _, vetted := bdSplitAllowlist[fakePath]; ran && !vetted {
					t.Errorf("%s: %q: forwarded, and bd runs %q, which is not allowlisted", inv.Name, c.argv, fakePath)
				}
			}
			if strings.HasPrefix(fakePath, "help") && strings.HasPrefix(got.refusal, "gc bd: `help`") && got.refusal != bdSplitHelpWordsOnlyMsg {
				t.Errorf("%s: %q: refusal %q", inv.Name, c.argv, got.refusal)
			}
		}
	}
}

// TestGcBdSplitLooksUpTheCommandAfterALeadingHelpFlagAsBdDoes runs doBd on a
// split city for each command bd does not parse flags for, in every pinned
// inventory, with a leading -h or --help whose next word bd's lookup skips:
// gc refuses the command bd finds, and runs bd zero times.
func TestGcBdSplitLooksUpTheCommandAfterALeadingHelpFlagAsBdDoes(t *testing.T) {
	seen := map[string]bool{}
	for _, inv := range bdflags.Inventories() {
		for _, ic := range inv.Commands {
			if !ic.DisableFlagParsing {
				continue
			}
			seen[inv.Name+" "+ic.Path] = true
			for _, lead := range []string{"-h", "--help"} {
				argv := []string{lead, "show", ic.Path, "x"}
				t.Run(inv.Name+"/"+strings.Join(argv, " "), func(t *testing.T) {
					c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
					pinBdQualifiedInventory(t, inv)
					var stdout, stderr bytes.Buffer
					code := doBd(argv, &stdout, &stderr)
					if code != 1 || !strings.Contains(stderr.String(), "gc bd "+ic.Path+": refused on this split city: bd does not parse this command's flags") {
						t.Errorf("exit = %d, stderr = %q; want %s refused", code, stderr.String(), ic.Path)
					}
					if n := bdArgvRuns(readBdParityLog(t, c.scratch), argv, ic.Path); n != 0 {
						t.Errorf("bd ran the argv or %s %d times, want 0:\n%s", ic.Path, n, readBdParityLog(t, c.scratch))
					}
				})
			}
		}
	}
	for _, want := range []string{"bd-1.5.0 asbuilt", "bd-1.5.0 mail", "bd-1.5.0 stdlib", "bd-1.4.2 mail", "bd-1.4.0 mail"} {
		if !seen[want] {
			t.Errorf("no case for %s", want)
		}
	}
}

// TestGcBdSplitForwardsTheHelpBdPrintsForALeadingHelpFlag: the help a
// leading -h or --help asks for is forwarded once, argv unchanged.
func TestGcBdSplitForwardsTheHelpBdPrintsForALeadingHelpFlag(t *testing.T) {
	for _, name := range []string{"bd-1.4.2", "bd-1.5.0"} {
		for _, argv := range [][]string{
			{"-h", "show", "close", "gc-1"},
			{"--help", "show", "close", "gc-1"},
			{"-h"},
			{"--help"},
			{"show", "--help"},
			{"show", "-h"},
			{"--json", "-h", "show"},
			{"help", "show"},
			{"help", "-h"},
		} {
			t.Run(name+"/"+strings.Join(argv, " "), func(t *testing.T) {
				c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
				pinBdQualifiedInventory(t, bdflags.InventoryByName(name))
				var stdout, stderr bytes.Buffer
				if code := doBd(argv, &stdout, &stderr); code != 0 {
					t.Errorf("exit = %d, stderr = %q; want it forwarded", code, stderr.String())
				}
				log := readBdParityLog(t, c.scratch)
				if n := bdArgvRuns(log, argv, ""); n != 1 {
					t.Errorf("bd ran %q %d times, want once:\n%s", argv, n, log)
				}
			})
		}
	}
}

// TestGcBdSplitHelpTakesCommandNamesOnly: on a split city bd's help command
// is forwarded with command names (and a bare -h or --help) only; any other
// flag on it is refused before bd runs.
func TestGcBdSplitHelpTakesCommandNamesOnly(t *testing.T) {
	inv := bdflags.InventoryByName("bd-1.5.0")
	var helpFlags []string
	value := map[string]string{}
	for _, f := range inv.Command("help").Local {
		if f.Name != "help" {
			helpFlags = append(helpFlags, "--"+f.Name)
			value["--"+f.Name] = "x"
			if !f.TakesValue() {
				value["--"+f.Name] = "true"
			}
		}
	}
	if len(helpFlags) == 0 {
		t.Fatal("the pinned help command declares no flags of its own")
	}
	for _, flag := range helpFlags {
		for _, argv := range [][]string{
			{"help", flag, "show"},
			{"help", "show", flag + "=" + value[flag]},
			{"help", "-h", flag, "show"},
		} {
			t.Run(strings.Join(argv, " "), func(t *testing.T) {
				c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
				pinBdQualifiedInventory(t, inv)
				var stdout, stderr bytes.Buffer
				if code := doBd(argv, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), bdSplitHelpWordsOnlyMsg) {
					t.Errorf("exit = %d, stderr = %q; want %q", code, stderr.String(), bdSplitHelpWordsOnlyMsg)
				}
				if n := bdArgvRuns(readBdParityLog(t, c.scratch), argv, "help"); n != 0 {
					t.Errorf("bd ran the argv or help %d times, want 0", n)
				}
			})
		}
	}
}
