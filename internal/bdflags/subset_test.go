package bdflags

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// testAllowlist is a small stand-in for gc bd's allowlist: enough to give
// the rules a root, plain route nodes (dep, mol, mol wisp) and forwarding
// parents (comments, mol wisp).
var testAllowlist = []string{"show", "close", "list", "ready", "status", "comments", "comments add", "dep add", "dep list", "mol wisp", "mol wisp gc", "mol wisp create", "gate list"}

// subsetOf runs every non-identity check of the pinned-subset rule on
// live's whole rendered tree against pinned, with a self-probe answer for
// every hidden identity-set path.
func subsetOf(pinned, live *Inventory) []SubsetFailure {
	in := SubsetInput{Inv: pinned, Live: live.HelpTree(), Allowlisted: testAllowlist, Answers: map[string]ProbeAnswer{}, Words: TripwireWords()}
	required, parents := pinned.RouteSets(testAllowlist)
	full := live.fullHelpTree()
	for _, p := range pinned.IdentitySet(required, parents) {
		if _, walked := in.Live[p]; walked {
			continue
		}
		if v, ok := full[p]; ok {
			in.Probes = append(in.Probes, AliasProbe{Path: p, Canonical: p})
			in.Answers[p] = ProbeAnswer{View: v}
		}
	}
	var out []SubsetFailure
	for _, check := range []func(SubsetInput) []SubsetFailure{CheckParentWords, CheckPinnedFlags, CheckRouteFlags, CheckFlagReuse, CheckTripwire} {
		out = append(out, check(in)...)
	}
	return out
}

func failureLines(fs []SubsetFailure) string {
	var out []string
	for _, f := range fs {
		out = append(out, fmt.Sprintf("[%s %s %s] %s", f.Rule, f.Flag, f.Block, f.String()))
	}
	return strings.Join(out, "\n")
}

func hasRule(fs []SubsetFailure, rule SubsetRule, path, flag string) bool {
	return slices.ContainsFunc(fs, func(f SubsetFailure) bool {
		return f.Rule == rule && f.Path == path && (flag == "" || f.Flag == flag)
	})
}

// TestEveryPinnedTreeIsItsOwnSubset: each pinned inventory's own tree fails
// no check of the pinned-subset rule against itself.
func TestEveryPinnedTreeIsItsOwnSubset(t *testing.T) {
	for _, inv := range Inventories() {
		if fs := subsetOf(inv, inv); len(fs) != 0 {
			t.Errorf("%s against itself:\n%s", inv.Name, failureLines(fs))
		}
	}
}

// TestFlagDefaultReadsByType: the default is read by the pinned flag's type,
// only the last suffix of a run counts, deprecation is split off first, and
// a bool whose usage itself ends in " (default true)" is ambiguous.
func TestFlagDefaultReadsByType(t *testing.T) {
	for _, tc := range []struct {
		text, typ, want string
		ambiguous       bool
	}{
		{"Show all issues (default behavior)", "bool", "", false},
		{"Tree view (default true)", "bool", "true", false},
		{"Tree view (default true) (default true)", "bool", "true", true},
		{"Verbose (default false)", "bool", "", false},
		{"Limit results (default 50) (default 50)", "int", "50", false},
		{"Limit results (default 50)", "int", "50", false},
		{"Limit results (default many)", "int", "", false},
		{"Wait (default 1m0s)", "duration", "1m0s", false},
		{"Ratio (default 0.5)", "float64", "0.5", false},
		{`Sort field (default "priority")`, "string", `"priority"`, false},
		{`Say "x" (default "y (default z)")`, "string", `"y (default z)"`, false},
		{"Types (default [a,b])", "stringSlice", "[a,b]", false},
		{"Vars (default [])", "stringArray", "[]", false},
		{"Old (default 5) (DEPRECATED: use --new)", "int", "5", false},
		{"Plain usage", "string", "", false},
	} {
		got, amb, err := FlagDefault(tc.text, tc.typ)
		if err != nil || got != tc.want || amb != tc.ambiguous {
			t.Errorf("FlagDefault(%q, %s) = %q, ambiguous %v, %v; want %q, %v", tc.text, tc.typ, got, amb, err, tc.want, tc.ambiguous)
		}
	}
	if _, _, err := FlagDefault("x (DEPRECATED: a) (DEPRECATED: b)", "int"); err == nil {
		t.Error("an ambiguous deprecation suffix was read")
	}
}

// TestNoPinnedBoolRenderingIsAmbiguous: in every embedded inventory, every
// visible bool flag of every command renders a default that reads back as
// its inventory default, and none has a usage that itself ends in
// " (default true)". A regenerated inventory with one would make the
// pinned-subset rule refuse every build of its series, so it must be looked
// at.
func TestNoPinnedBoolRenderingIsAmbiguous(t *testing.T) {
	for _, inv := range Inventories() {
		for p, v := range inv.fullHelpTree() {
			for _, block := range []string{v.Flags, v.GlobalFlags} {
				entries, err := ParseFlagEntries(block)
				if err != nil {
					t.Fatalf("%s %q: %v", inv.Name, p, err)
				}
				for _, e := range entries {
					f, ok := inv.inventoryFlagOf(p, e.Long)
					if !ok || f.Type != "bool" {
						continue
					}
					got, amb, err := FlagDefault(e.Text, f.Type)
					if err != nil || amb || got != boolDefault(f.Default) {
						t.Errorf("%s %q --%s: reads %q (ambiguous %v, %v), inventory default %q", inv.Name, p, e.Long, got, amb, err, f.Default)
					}
				}
			}
		}
	}
}

// TestEntriesAgreeRefusesAnAmbiguousPinnedBool: a pinned bool whose
// rendering reads back as another default than its inventory's (a usage
// ending in "(default true)" over a false default) is refused, since a
// false-to-true change would render alike.
func TestEntriesAgreeRefusesAnAmbiguousPinnedBool(t *testing.T) {
	f := InventoryFlag{Name: "tree", Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "Tree view (default true)"}
	e, err := unhiddenEntry(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, problem := flagChange(e, e, f, true); !strings.Contains(problem, "disagrees with its pinned default") {
		t.Fatalf("flagChange = %q", problem)
	}
	f.Usage = "Tree view"
	e, _ = unhiddenEntry(f)
	if _, problem := flagChange(e, e, f, true); problem != "" {
		t.Fatalf("an unambiguous pinned bool: %q", problem)
	}
}

// TestTripwireMatchesWholeWords: names are split on '-' and '_' and matched
// word by word, case-insensitively.
func TestTripwireMatchesWholeWords(t *testing.T) {
	words := TripwireWords()
	for name, want := range map[string]string{
		"--remote":      "remote",
		"--remote-url":  "remote",
		"repo_path":     "repo",
		"connect":       "connect",
		"--DB":          "db",
		"--server-addr": "server",
		"report":        "",
		"--direction":   "",
		"--dirty":       "",
		"ghost":         "",
		"--dbg":         "",
		"--zz-new":      "",
		"pathfinder":    "",
		"--remotes":     "remote",
		"--hosts":       "host",
		"--servers":     "server",
		"--urls":        "url",
		"--tokens":      "token",
		"--endpoints":   "endpoint",
		"--addresses":   "address",
		"--hostname":    "host",
		"--dbpath":      "db",
		"--baseurl":     "url",
		"--localhost":   "host",
		"--workdir":     "dir",
		"remoteURL":     "remote",
		"dbPath":        "db",
		"x.server":      "server",
		"HTTPProxy":     "proxy",
		"orgName":       "org",
		"--teamID":      "team",
		"--export":      "",
		"--import":      "",
		"--transport":   "",
		"--support":     "",
		"--restore":     "",
		"--organize":    "",
		"--original":    "",
		"--directory":   "",
		"--steam":       "",
	} {
		if got := TripwireMatch(name, words); got != want {
			t.Errorf("TripwireMatch(%q) = %q, want %q", name, got, want)
		}
	}
	if !slices.Equal(TripwireWords(), tripwireWords) || len(tripwireWords) != 38 {
		t.Errorf("the word list = %q", tripwireWords)
	}
}

// TestSubsetCandidateIsTheScopeGate: the newest pinned OSS build of the
// reported version's series, when the version is at or above it, by
// semantic-version precedence, and only when that pin is a supported one;
// never an Enterprise build.
func TestSubsetCandidateIsTheScopeGate(t *testing.T) {
	supported := []*Inventory{InventoryByName("bd-1.5.1"), InventoryByName("bd-1.4.2"), InventoryByName("bd-1.4.0")}
	for _, tc := range []struct {
		version, want string
		reason        SubsetGateReason
	}{
		{"1.5.1", "bd-1.5.1", ""},
		{"v1.5.1", "bd-1.5.1", ""},
		{"1.5.7+build.3", "bd-1.5.1", ""},
		{"1.5.1-rc.1", "", SubsetGateBelowPin},
		{"1.5.0", "", SubsetGateBelowPin},
		{"1.5.0-rc.10", "", SubsetGateBelowPin},
		{"1.5.0-rc.3", "", SubsetGateBelowPin},
		{"1.5.0-rc.2", "", SubsetGateBelowPin},
		{"1.5.0-rc.1", "", SubsetGateBelowPin},
		{"1.5.0-beta", "", SubsetGateBelowPin},
		{"1.4.2", "bd-1.4.2", ""},
		{"1.4.3", "bd-1.4.2", ""},
		{"1.4.1", "", SubsetGateBelowPin},
		{"1.3.5", "", SubsetGateUnsupported},
		{"1.3.0", "", SubsetGateUnsupported},
		{"1.6.0", "", SubsetGateNoSeries},
		{"1.2.9", "", SubsetGateNoSeries},
		{"", "", SubsetGateUnreadable},
		{"dev", "", SubsetGateUnreadable},
		{"1.5", "", SubsetGateUnreadable},
	} {
		g := SubsetCandidate(tc.version, supported)
		got := ""
		if g.Inv != nil {
			got = g.Inv.Name
			if g.Inv.Enterprise() {
				t.Errorf("%q: an Enterprise candidate", tc.version)
			}
		}
		if got != tc.want || g.Reason != tc.reason {
			t.Errorf("SubsetCandidate(%q) = %q, %q; want %q, %q", tc.version, got, g.Reason, tc.want, tc.reason)
		}
	}
}

// TestSubsetAdmitsWhatCannotReachAForwardedArgv: reworded usage, padding
// moved by a new long flag, a genuinely new flag, a new root command, a new
// child of a parent gc does not forward, and rc.2's own "(default
// behavior)" and "(default 50) (default 50)" lines with reworded usage pass
// every check.
func TestSubsetAdmitsWhatCannotReachAForwardedArgv(t *testing.T) {
	for name, mutate := range map[string]func(map[string]*InventoryCommand, *Inventory){
		"reworded usage": func(c map[string]*InventoryCommand, _ *Inventory) {
			localFlag(t, c["close"], "reason").Usage = "Why the issue was closed"
		},
		"padding moved by a new long flag": func(c map[string]*InventoryCommand, _ *Inventory) {
			c["list"].Local = append(c["list"].Local, InventoryFlag{Name: "a-much-longer-name-than-any-other-flag", Type: "string", Usage: "New"})
		},
		"a genuinely new bool": func(c map[string]*InventoryCommand, _ *Inventory) {
			c["show"].Local = append(c["show"].Local, InventoryFlag{Name: "zz-frobnicate", Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "New"})
		},
		"a new root command": func(_ map[string]*InventoryCommand, inv *Inventory) {
			inv.Commands = append(inv.Commands, InventoryCommand{Path: "aaa-new", Runnable: true, Local: []InventoryFlag{{Name: "help", Shorthand: "h", Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "help"}}})
		},
		"a new child of dep": func(_ map[string]*InventoryCommand, inv *Inventory) {
			inv.Commands = append(inv.Commands, InventoryCommand{Path: "dep zz-graph", Runnable: true, Local: []InventoryFlag{{Name: "help", Shorthand: "h", Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "help"}}})
		},
		"rc.2's default-like usage, reworded": func(c map[string]*InventoryCommand, _ *Inventory) {
			localFlag(t, c["status"], "all").Usage = "Show every issue"
			localFlag(t, c["gate list"], "limit").Usage = "At most this many gates"
		},
	} {
		t.Run(name, func(t *testing.T) {
			live := mutatedInventory(t, "bd-1.5.1", mutate)
			if fs := subsetOf(InventoryByName("bd-1.5.1"), live); len(fs) != 0 {
				t.Fatalf("refused:\n%s", failureLines(fs))
			}
		})
	}
}

// TestSubsetRefusesWhatReachesAForwardedArgv is the refuse matrix: each
// mutation fails the named check at the named path.
func TestSubsetRefusesWhatReachesAForwardedArgv(t *testing.T) {
	setFlag := func(t *testing.T, c *InventoryCommand, name string, f func(*InventoryFlag)) {
		f(localFlag(t, c, name))
	}
	boolFlag := func(name, short string) InventoryFlag {
		return InventoryFlag{Name: name, Shorthand: short, Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "New"}
	}
	for _, tc := range []struct {
		name       string
		mutate     func(map[string]*InventoryCommand, *Inventory)
		rule       SubsetRule
		path, flag string
	}{
		{"a new child of a forwarding parent", func(_ map[string]*InventoryCommand, inv *Inventory) {
			inv.Commands = append(inv.Commands, InventoryCommand{Path: "comments zz", Runnable: true})
		}, RuleParentWords, "comments", ""},
		{"a new alias on a pinned child of a forwarding parent", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["mol wisp list"].Aliases = append(c["mol wisp list"].Aliases, "ls")
		}, RuleParentWords, "mol wisp", ""},
		{"a shorthand removed", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["close"], "reason", func(f *InventoryFlag) { f.Shorthand = "" })
		}, RulePinnedFlags, "close", "--reason"},
		{"a value name changed", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["close"], "reason", func(f *InventoryFlag) { f.Usage = "Reason as `text`" })
		}, RulePinnedFlags, "close", "--reason"},
		{"a NoOptDefVal added", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["close"], "reason", func(f *InventoryFlag) { f.NoOptDefVal = "done" })
		}, RulePinnedFlags, "close", "--reason"},
		{"a default changed", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["list"], "limit", func(f *InventoryFlag) { f.Default = "51" })
		}, RulePinnedFlags, "list", "--limit"},
		{"a default-true bool flipped", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["list"], "tree", func(f *InventoryFlag) { f.Default = "false" })
		}, RulePinnedFlags, "list", "--tree"},
		{"a bool usage that ends in (default true)", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["list"], "tree", func(f *InventoryFlag) { f.Usage += " (default true)" })
		}, RulePinnedFlags, "list", "--tree"},
		{"a pinned flag deprecated (hidden)", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["list"], "limit", func(f *InventoryFlag) { f.Hidden = true })
		}, RulePinnedFlags, "list", "--limit"},
		{"a pinned flag removed", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["show"].Local = slices.DeleteFunc(c["show"].Local, func(f InventoryFlag) bool { return f.Name == "watch" })
		}, RulePinnedFlags, "show", "--watch"},
		{"a local flag shadowing an inherited one", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["show"].Local = append(c["show"].Local, boolFlag("json", ""))
		}, RulePinnedFlags, "show", "--json"},
		{"a route node's own flag changed", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["dep"], "no-cycle-check", func(f *InventoryFlag) { f.Default = "true" })
		}, RulePinnedFlags, "dep", "--no-cycle-check"},
		{"a new root bool named like a forwarded flag", func(c map[string]*InventoryCommand, _ *Inventory) {
			c[""].Local = append(c[""].Local, boolFlag("as-of", ""))
		}, RuleRouteFlags, "", "--as-of"},
		{"a new mol wisp flag named like a mol wisp gc flag", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["mol wisp"].Local = append(c["mol wisp"].Local, boolFlag("age", ""))
		}, RuleRouteFlags, "mol wisp", "--age"},
		{"a hidden root flag shown with another type", func(c map[string]*InventoryCommand, _ *Inventory) {
			for i := range c[""].Persistent {
				if c[""].Persistent[i].Name == "format" {
					c[""].Persistent[i] = boolFlag("format", "")
				}
			}
		}, RuleRouteFlags, "", "--format"},
		{"a hidden flag's shorthand reused by a new flag", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["close"].Local = slices.DeleteFunc(c["close"].Local, func(f InventoryFlag) bool { return f.Name == "message" })
			c["close"].Local = append(c["close"].Local, InventoryFlag{Name: "message", Type: "string", Hidden: true}, boolFlag("merge", "m"))
		}, RuleFlagReuse, "close", "-m"},
		{"a hidden flag shown with another type", func(c map[string]*InventoryCommand, _ *Inventory) {
			setFlag(t, c["close"], "message", func(f *InventoryFlag) { *f = boolFlag("message", "m") })
		}, RuleFlagReuse, "close", "--message"},
		{"a new flag with a remote-shaped name", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["doctor"].Local = append(c["doctor"].Local, InventoryFlag{Name: "remote-url", Type: "string", Usage: "New"})
		}, RuleTripwire, "doctor", "--remote-url"},
		{"a new command with a store-shaped name", func(_ map[string]*InventoryCommand, inv *Inventory) {
			inv.Commands = append(inv.Commands, InventoryCommand{Path: "store-sync", Runnable: true})
		}, RuleTripwire, "", ""},
		{"a new alias with a remote-shaped name", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["doctor"].Aliases = append(c["doctor"].Aliases, "upstream-check")
		}, RuleTripwire, "doctor", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := mutatedInventory(t, "bd-1.5.1", tc.mutate)
			fs := subsetOf(InventoryByName("bd-1.5.1"), live)
			if !hasRule(fs, tc.rule, tc.path, tc.flag) {
				t.Fatalf("no %s failure at %q %s:\n%s", tc.rule, tc.path, tc.flag, failureLines(fs))
			}
			for _, f := range fs {
				if strings.ContainsAny(f.String(), "\r\n") {
					t.Errorf("a failure spans lines: %q", f.String())
				}
			}
		})
	}
}

// TestSubsetParsesOnlyRequiredBlocks: a flag block gc cannot parse on a
// command outside R refuses nothing, while one on a path in R fails that
// block.
func TestSubsetParsesOnlyRequiredBlocks(t *testing.T) {
	pinned := InventoryByName("bd-1.5.1")
	live := HelpTree{}
	for p, v := range pinned.HelpTree() {
		live[p] = v
	}
	broken := func(v HelpView) HelpView {
		v.Flags = "stray text before any flag\n" + v.Flags
		return v
	}
	live["doctor"] = broken(live["doctor"])
	in := SubsetInput{Inv: pinned, Live: live, Allowlisted: testAllowlist, Words: TripwireWords()}
	if r := CheckSubsetWalked(in); !r.OK() {
		t.Fatalf("a broken block outside R refused:\n%s", failureLines(r.Failures))
	}
	live["show"] = broken(live["show"])
	r := CheckSubsetWalked(in)
	if !slices.ContainsFunc(r.Failures, func(f SubsetFailure) bool {
		return f.Rule == RulePinnedFlags && f.Path == "show" && f.Flag == "" && f.Block == "local"
	}) {
		t.Fatalf("a broken block in R:\n%s", failureLines(r.Failures))
	}
}

// TestSubsetIdentityScope: an identity failure on a walked command outside
// R and outside every forwarding parent's children is not the subset rule's
// to judge; on R, on a forwarding parent's child, on a probe, a duplicate in
// a required listing, and the root's runnable state are.
func TestSubsetIdentityScope(t *testing.T) {
	pinned := InventoryByName("bd-1.5.1")
	in := SubsetInput{Inv: pinned, Live: pinned.HelpTree(), Allowlisted: testAllowlist}
	res := IdentityResult{Failures: []IdentityFailure{
		{Kind: IdentityUsage, Path: "doctor", Detail: "outside"},
		{Kind: IdentityUsage, Path: "show", Detail: "required"},
		{Kind: IdentityUsage, Path: "comments add", Detail: "child of a forwarding parent"},
		{Kind: IdentityProbe, Path: "view", Detail: "probe"},
		{Kind: IdentityDuplicate, Path: "dolt x", Word: "status", Detail: "duplicate outside R"},
		{Kind: IdentityDuplicate, Path: "showx", Word: "view", Detail: "duplicate of a forwarded word in the root's listing"},
		{Kind: IdentityDuplicate, Path: "doctor", Word: "doctor", Detail: "duplicate of a word gc does not forward"},
		{Kind: IdentityRoot, Path: "", Detail: "root"},
	}}
	var got []string
	for _, f := range SubsetIdentityFailures(in, res) {
		got = append(got, strings.TrimPrefix(f.Detail, "identity: "))
	}
	want := []string{"required", "child of a forwarding parent", "probe", "duplicate of a forwarded word in the root's listing", "root"}
	if !slices.Equal(got, want) {
		t.Fatalf("kept %q, want %q", got, want)
	}
}

// TestUnhiddenEntryRendersAsPflag: a hidden flag made visible renders as
// pflag renders it in a block of its own.
func TestUnhiddenEntryRendersAsPflag(t *testing.T) {
	f := InventoryFlag{Name: "message", Shorthand: "m", Type: "string", Hidden: true, Usage: "Close `text`", Default: "x"}
	e, err := unhiddenEntry(f)
	if err != nil {
		t.Fatal(err)
	}
	fs := pflag.NewFlagSet("x", pflag.ContinueOnError)
	fs.StringP("message", "m", "x", "Close `text`")
	want, _ := ParseFlagEntries(normalizeHelpBlock(fs.FlagUsages()))
	if e.Head != want[0].Head || e.Text != want[0].Text || e.Head != "-m, --message text" {
		t.Fatalf("entry = %+v, want %+v", e, want[0])
	}
}

// TestEntriesAgreeRefusesANewDeprecation: a pinned flag that renders a new
// deprecation suffix (Deprecated set without hiding it) fails, while its
// head and default still read as pinned.
func TestEntriesAgreeRefusesANewDeprecation(t *testing.T) {
	render := func(deprecated string) FlagEntry {
		fs := pflag.NewFlagSet("x", pflag.ContinueOnError)
		fs.Int("limit", 50, "Limit results")
		fs.Lookup("limit").Deprecated = deprecated
		es, err := ParseFlagEntries(normalizeHelpBlock(fs.FlagUsages()))
		if err != nil || len(es) != 1 {
			t.Fatalf("%v %v", es, err)
		}
		return es[0]
	}
	f := InventoryFlag{Name: "limit", Type: "int", Default: "50"}
	if _, problem := flagChange(render(""), render(""), f, true); problem != "" {
		t.Fatalf("unchanged: %q", problem)
	}
	if _, problem := flagChange(render(""), render("use --max"), f, true); !strings.Contains(problem, "is now deprecated: use --max") {
		t.Fatalf("a new deprecation: %q", problem)
	}
}

// TestSubsetIdentityFailuresCarryKindAndWord: an identity failure the
// subset rule keeps records which check failed and, for a duplicate, the
// word, so a reader needs no Detail text to tell the root's runnable state
// from the rest or to find the pinned path a duplicated word names.
func TestSubsetIdentityFailuresCarryKindAndWord(t *testing.T) {
	pinned := InventoryByName("bd-1.5.1")
	in := SubsetInput{Inv: pinned, Live: pinned.HelpTree(), Allowlisted: testAllowlist}
	res := IdentityResult{Failures: []IdentityFailure{
		{Kind: IdentityRoot, Path: "", Detail: "the root's usage is [\"bd [command]\"]"},
		{Kind: IdentityDuplicate, Path: "aa-new", Word: "view", Detail: "\"view\" names both"},
		{Kind: IdentityUsage, Path: "show", Detail: "answers as another"},
	}}
	got := SubsetIdentityFailures(in, res)
	if len(got) != 3 {
		t.Fatalf("kept %+v", got)
	}
	if got[0].Kind != IdentityRoot || got[0].Word != "" {
		t.Errorf("root failure = %+v", got[0])
	}
	if got[1].Kind != IdentityDuplicate || got[1].Word != "view" || pinned.pinnedWordPath("", got[1].Word) != "show" {
		t.Errorf("duplicate failure = %+v", got[1])
	}
	if got[2].Kind != IdentityUsage || got[2].Word != "" {
		t.Errorf("usage failure = %+v", got[2])
	}
}

// TestSubsetRefusesANewChildOfAForwardedCommand: gc bd forwards `bd P
// <word> ...` for every allowlisted P, so a subcommand the pin lacks under
// one with no pinned children (show) fails as it does under a forwarding
// parent. A new child of a route node gc does not forward (dep) is still
// allowed.
func TestSubsetRefusesANewChildOfAForwardedCommand(t *testing.T) {
	live := mutatedInventory(t, "bd-1.5.1", func(_ map[string]*InventoryCommand, inv *Inventory) {
		inv.Commands = append(inv.Commands, InventoryCommand{Path: "show zz", Runnable: true})
	})
	fs := subsetOf(InventoryByName("bd-1.5.1"), live)
	if !hasRule(fs, RuleParentWords, "show", "") {
		t.Fatalf("no parent-words failure at show:\n%s", failureLines(fs))
	}
	live = mutatedInventory(t, "bd-1.5.1", func(_ map[string]*InventoryCommand, inv *Inventory) {
		inv.Commands = append(inv.Commands, InventoryCommand{Path: "dep zz", Runnable: true})
	})
	if fs := subsetOf(InventoryByName("bd-1.5.1"), live); len(fs) != 0 {
		t.Fatalf("a new child of dep refused:\n%s", failureLines(fs))
	}
}

// TestFlagDefaultReadsASliceFromTheEarliestMarker: an element of a slice
// default may itself hold " (default [".
func TestFlagDefaultReadsASliceFromTheEarliestMarker(t *testing.T) {
	if got, amb, err := FlagDefault("Use (default [x (default [z])", "stringSlice"); err != nil || amb || got != "[x (default [z]" {
		t.Fatalf("FlagDefault = %q, %v, %v", got, amb, err)
	}
}

// TestSubsetFlagFailuresCarryChange: every pinned-flags and flag-reuse
// failure records what changed, so a reader needs no Detail text.
func TestSubsetFlagFailuresCarryChange(t *testing.T) {
	boolFlag := func(name, short string) InventoryFlag {
		return InventoryFlag{Name: name, Shorthand: short, Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "New"}
	}
	for _, tc := range []struct {
		name   string
		mutate func(map[string]*InventoryCommand, *Inventory)
		rule   SubsetRule
		path   string
		flag   string
		change FlagChange
	}{
		{"head", func(c map[string]*InventoryCommand, _ *Inventory) { localFlag(t, c["close"], "reason").Shorthand = "" }, RulePinnedFlags, "close", "--reason", FlagChangeHead},
		{"default", func(c map[string]*InventoryCommand, _ *Inventory) { localFlag(t, c["list"], "limit").Default = "51" }, RulePinnedFlags, "list", "--limit", FlagChangeDefault},
		{"removed", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["show"].Local = slices.DeleteFunc(c["show"].Local, func(f InventoryFlag) bool { return f.Name == "watch" })
		}, RulePinnedFlags, "show", "--watch", FlagChangeRemoved},
		{"ambiguous", func(c map[string]*InventoryCommand, _ *Inventory) {
			localFlag(t, c["list"], "tree").Usage += " (default true)"
		}, RulePinnedFlags, "list", "--tree", FlagChangeAmbiguous},
		{"shorthand reuse", func(c map[string]*InventoryCommand, _ *Inventory) {
			c["close"].Local = slices.DeleteFunc(c["close"].Local, func(f InventoryFlag) bool { return f.Name == "message" })
			c["close"].Local = append(c["close"].Local, InventoryFlag{Name: "message", Type: "string", Hidden: true}, boolFlag("merge", "m"))
		}, RuleFlagReuse, "close", "-m", FlagChangeShorthandReuse},
		{"hidden flag shown with another head", func(c map[string]*InventoryCommand, _ *Inventory) {
			*localFlag(t, c["close"], "message") = boolFlag("message", "m")
		}, RuleFlagReuse, "close", "--message", FlagChangeHead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := subsetOf(InventoryByName("bd-1.5.1"), mutatedInventory(t, "bd-1.5.1", tc.mutate))
			if !slices.ContainsFunc(fs, func(f SubsetFailure) bool {
				return f.Rule == tc.rule && f.Path == tc.path && f.Flag == tc.flag && f.Change == tc.change
			}) {
				t.Fatalf("no %s %s failure with change %q:\n%s", tc.rule, tc.flag, tc.change, failureLines(fs))
			}
		})
	}
	// A new deprecation, and a block gc cannot read.
	render := func(deprecated string) FlagEntry {
		fs := pflag.NewFlagSet("x", pflag.ContinueOnError)
		fs.Int("limit", 50, "Limit results")
		fs.Lookup("limit").Deprecated = deprecated
		es, _ := ParseFlagEntries(normalizeHelpBlock(fs.FlagUsages()))
		return es[0]
	}
	if change, _ := flagChange(render(""), render("use --max"), InventoryFlag{Name: "limit", Type: "int", Default: "50"}, true); change != FlagChangeDeprecated {
		t.Errorf("a new deprecation: change %q", change)
	}
	pinned := InventoryByName("bd-1.5.1")
	live := HelpTree{}
	for p, v := range pinned.HelpTree() {
		live[p] = v
	}
	v := live["show"]
	v.Flags = "stray text before any flag\n" + v.Flags
	live["show"] = v
	r := CheckSubsetWalked(SubsetInput{Inv: pinned, Live: live, Allowlisted: testAllowlist, Words: TripwireWords()})
	if !slices.ContainsFunc(r.Failures, func(f SubsetFailure) bool {
		return f.Rule == RulePinnedFlags && f.Path == "show" && f.Block == "local" && f.Change == FlagChangeUnreadable
	}) {
		t.Errorf("an unreadable block:\n%s", failureLines(r.Failures))
	}
}

// TestTripwirePolicyCoversEveryList: the policy list holds every word,
// prefix word and suffix word, so changing any re-judges.
func TestTripwirePolicyCoversEveryList(t *testing.T) {
	got := TripwirePolicy()
	for _, w := range tripwireWords {
		if !slices.Contains(got, w) {
			t.Errorf("lacks %q", w)
		}
	}
	for _, w := range tripwirePrefixWords {
		if !slices.Contains(got, "prefix:"+w) {
			t.Errorf("lacks prefix %q", w)
		}
	}
	for _, w := range tripwireSuffixWords {
		if !slices.Contains(got, "suffix:"+w) {
			t.Errorf("lacks suffix %q", w)
		}
	}
}
