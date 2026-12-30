package bdflags

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestResolveMatchesBdLookupForALeadingHelpFlag: bd's cobra adds its default
// help flag to the command its lookup found, after the lookup, so during the
// lookup a leading -h or --help is an unknown flag that takes the next word
// as its value. Resolve reads it the same way, then parses the found
// command's flags with its help flag.
func TestResolveMatchesBdLookupForALeadingHelpFlag(t *testing.T) {
	type want struct {
		path string
		help bool
		dfp  bool
	}
	cases := map[string]want{
		"-h":                 {"", true, false},
		"--help":             {"", true, false},
		"--help show":        {"", true, false},
		"-h show":            {"", true, false},
		"show --help":        {"show", true, false},
		"show -h":            {"show", true, false},
		"-h dep list":        {"list", true, false},
		"-h show close gc-1": {"close", true, false},
		"--help show close":  {"close", true, false},
		"--json -h show":     {"", true, false},
		"-h --json show":     {"show", true, false},
		"-h=true show":       {"show", true, false},
		"--help=true show":   {"show", true, false},
		"--help=false show":  {"show", false, false},
		"close -h gc-1":      {"close", true, false},
		"-h show dep list":   {"dep list", true, false},
		"dep -h list x":      {"dep", true, false},
		"dep --help list x":  {"dep", true, false},
	}
	for _, name := range []string{"bd-1.4.0", "bd-1.4.2", "bd-1.5.1"} {
		inv := InventoryByName(name)
		local := map[string]want{}
		for argv, w := range cases {
			local[argv] = w
		}
		for _, ic := range inv.Commands {
			if !ic.DisableFlagParsing {
				continue
			}
			local["-h show "+ic.Path+" x"] = want{ic.Path, false, true}
			local["--help show "+ic.Path+" x"] = want{ic.Path, false, true}
			local[ic.Path+" --help"] = want{ic.Path, false, true}
		}
		for argv, w := range local {
			res, err := inv.Resolve(strings.Fields(argv))
			if err != nil {
				t.Errorf("%s: Resolve(%q): %v", name, argv, err)
				continue
			}
			if res.Path != w.path || res.Help != w.help || res.DisableFlagParsing != w.dfp {
				t.Errorf("%s: Resolve(%q) = path %q help %v dfp %v; want path %q help %v dfp %v", name, argv, res.Path, res.Help, res.DisableFlagParsing, w.path, w.help, w.dfp)
			}
		}
	}
	if _, err := InventoryByName("bd-1.5.1").Resolve([]string{"-h=x", "show"}); err == nil {
		t.Errorf("Resolve(-h=x show) accepted; bd rejects a non-bool help value")
	}
}

// TestResolveKeepsAHelpFlagACommandDefines: only cobra's default help flag
// is left out of the lookup; a help flag a command declares itself is part
// of its flags during the lookup too, as in bd.
func TestResolveKeepsAHelpFlagACommandDefines(t *testing.T) {
	inv, err := ParseInventory("bd-help-own", []byte(`{"version": "9.9.9", "commands": [
		{"path": "", "runnable": true, "local": [{"name": "help", "shorthand": "h", "type": "bool", "default": "false", "no_opt_def_val": "true", "usage": "Show the guide"}]},
		{"path": "show", "runnable": true, "local": [{"name": "help", "shorthand": "h", "type": "bool", "default": "false", "no_opt_def_val": "true", "usage": "help for show"}]},
		{"path": "close", "runnable": true, "local": [{"name": "help", "shorthand": "h", "type": "bool", "default": "false", "no_opt_def_val": "true", "usage": "help for close"}]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	// The same tree written as bd would declare it: the root's own help
	// flag, and no default help flag anywhere until ExecuteC adds one.
	bd := func() *cobra.Command {
		root := &cobra.Command{Use: "bd", Run: func(*cobra.Command, []string) {}, SilenceErrors: true, SilenceUsage: true}
		root.Flags().BoolP("help", "h", false, "Show the guide")
		root.AddCommand(&cobra.Command{Use: "show", Run: func(*cobra.Command, []string) {}})
		root.AddCommand(&cobra.Command{Use: "close", Run: func(*cobra.Command, []string) {}})
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		return root
	}
	for argv, want := range map[string]string{
		"--help show":       "show",
		"-h show close":     "show",
		"show --help":       "show",
		"--help":            "",
		"close -h":          "close",
		"-h close show x":   "close",
		"--help=true close": "close",
	} {
		res, err := inv.Resolve(strings.Fields(argv))
		if err != nil || res.Path != want || !res.Help {
			t.Errorf("Resolve(%q) = %q help %v, %v; want %q help true", argv, res.Path, res.Help, err, want)
		}
		root := bd()
		root.SetArgs(strings.Fields(argv))
		wantName := want
		if wantName == "" {
			wantName = "bd"
		}
		got, err := root.ExecuteC()
		if err != nil || got.Name() != wantName {
			t.Errorf("ExecuteC(%q) answered as %q, %v; want %q", argv, got.Name(), err, wantName)
		}
	}
}
