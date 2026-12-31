package bdflags

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// mirrorHelpRunner runs cobra's ExecuteC on a fresh mirror of inv for each
// `bd <path> --help`: an in-process bd with cobra's routing, help and usage
// (on the lookup tree, where ExecuteC adds the help flag, as in bd).
func mirrorHelpRunner(inv *Inventory) func(path []string) (string, error) {
	return func(path []string) (string, error) {
		root, byCmd := inv.buildCobraLookup()
		for c, p := range byCmd {
			if p == "help" {
				root.SetHelpCommand(c)
			}
		}
		var b bytes.Buffer
		root.SetOut(&b)
		root.SetErr(&b)
		root.SetArgs(append(append([]string(nil), path...), "--help"))
		_, err := root.ExecuteC()
		return b.String(), err
	}
}

// TestParseHelpReadsUsageSections: ParseHelp keeps every Usage section's
// lines, one slice per section, and AnswersAs requires each to name the
// path.
func TestParseHelpReadsUsageSections(t *testing.T) {
	inv := InventoryByName("bd-1.5.1")
	run := mirrorHelpRunner(inv)
	for _, tc := range []struct {
		path []string
		want [][]string
	}{
		{nil, [][]string{{"bd [flags]", "bd [command]"}}},
		{[]string{"close"}, [][]string{{"bd close [flags]"}}},
		{[]string{"mol"}, [][]string{{"bd mol [command]"}}},
		{[]string{"done"}, [][]string{{"bd close [flags]"}}},
	} {
		out, err := run(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		v := ParseHelp(out, len(tc.path) == 0)
		if len(v.Usage) != len(tc.want) || !slices.Equal(v.Usage[0], tc.want[0]) {
			t.Errorf("bd %v --help usage = %q, want %q", tc.path, v.Usage, tc.want)
		}
	}
	if got := inv.HelpTree()["mol wisp"].Usage; len(got) != 1 || !slices.Equal(got[0], []string{"bd mol wisp [flags]", "bd mol wisp [command]"}) {
		t.Errorf("the pinned projection's mol wisp usage = %q", got)
	}

	longText := ParseHelp("Shows.\n\nUsage:\n  bd show [flags]\n\nUsage:\n  bd aa [flags]\n\nFlags:\n  -h, --help   help\n", false)
	if len(longText.Usage) != 2 || longText.AnswersAs("show") || longText.AnswersAs("aa") {
		t.Errorf("a Long text's Usage block must not vouch for the command: %+v", longText)
	}
	for _, tc := range []struct {
		usage [][]string
		path  string
		want  bool
	}{
		{[][]string{{"bd close [id...] [flags]"}}, "close", true},
		{[][]string{{"bd close"}}, "close", true},
		{[][]string{{"bd close-all [flags]"}}, "close", false},
		{[][]string{{"bd mol", "bd molecule [flags]"}}, "mol", true},
		{[][]string{{"bd molecule [flags]"}}, "mol", false},
		{[][]string{{"bd close [flags]"}, {"bd show [flags]"}}, "close", false},
		{[][]string{{"bd mol wisp [command]"}}, "mol wisp", true},
		{[][]string{{}}, "close", false},
		{nil, "close", false},
		{[][]string{{"bd [flags]", "bd [command]"}}, "", true},
	} {
		if got := (HelpView{Usage: tc.usage}).AnswersAs(tc.path); got != tc.want {
			t.Errorf("AnswersAs(%q) on %q = %v, want %v", tc.path, tc.usage, got, tc.want)
		}
	}
	if HelpTree(map[string]HelpView{"": {Usage: [][]string{{"x"}}}}).Fingerprint() != (HelpTree{"": {}}).Fingerprint() {
		t.Error("usage changed the fingerprint; it is identity evidence, not tree structure")
	}
}

// TestParseHelpFlagBlankLineContinuation is the NIT: a flag whose usage
// holds a blank line renders a whitespace-only line inside its entry, and the
// block must not end there. An unchanged binary whose pinned flag has such a
// usage matches its own projection exactly.
func TestParseHelpFlagBlankLineContinuation(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("inventory", "bd-1.5.1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	edited := 0
	for _, c := range raw["commands"].([]any) {
		cmd := c.(map[string]any)
		switch cmd["path"] {
		case "close", "":
			key := "local"
			if cmd["path"] == "" {
				key = "persistent"
			}
			for _, f := range cmd[key].([]any) {
				flag := f.(map[string]any)
				if flag["name"] == "reason" || flag["name"] == "actor" {
					flag["usage"] = flag["usage"].(string) + "\n\nA second paragraph.\n\n\nAnd a third."
					edited++
				}
			}
		}
	}
	if edited != 2 {
		t.Fatalf("edited %d flags, want close --reason and the root's --actor", edited)
	}
	data, _ = json.Marshal(raw)
	inv, err := ParseInventory("bd-blank-lines", data)
	if err != nil {
		t.Fatal(err)
	}
	run := mirrorHelpRunner(inv)
	out, err := run([]string{"close"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\n\n") {
		t.Fatal("the fixture renders no blank line")
	}
	got := ParseHelp(out, false)
	want := inv.HelpTree()["close"]
	if got.Flags != want.Flags || got.GlobalFlags != want.GlobalFlags {
		t.Fatalf("ParseHelp(close --help):\nflags\n%s\nglobal\n%s\n--- want ---\nflags\n%s\nglobal\n%s", got.Flags, got.GlobalFlags, want.Flags, want.GlobalFlags)
	}
	if !strings.Contains(got.Flags, "--suggest-next") || !strings.Contains(got.GlobalFlags, "--verbose") {
		t.Fatal("a block was truncated at its blank line")
	}
	live, err := WalkHelp(run, SkipUnparsedHelp, 8)
	if err != nil {
		t.Fatal(err)
	}
	if d := DiffHelpTrees(inv.HelpTree(), live, 8); len(d) != 0 {
		t.Fatalf("an unchanged binary with blank-line usages does not match its own projection: %v", d)
	}
	// The section after a block still ends it.
	tail := ParseHelp("Usage:\n  bd x [flags]\n\nFlags:\n  -h, --help   help\n\nGlobal Flags:\n      --json   JSON\n\nUse \"bd [command] --help\" for more.\n  indented trailer\n", false)
	if tail.Flags != "  -h, --help   help" || tail.GlobalFlags != "      --json   JSON" {
		t.Fatalf("blocks after the flags: %+v", tail)
	}
}

// TestCheckIdentityOnTheMirror: every pinned inventory's own mirror, walked
// and probed in process, proves its identity.
func TestCheckIdentityOnTheMirror(t *testing.T) {
	allow := []string{"show", "close", "create", "status", "heartbeat", "dep remove", "backup init", "mol wisp list", "graph check", "human list"}
	for _, inv := range Inventories() {
		run := mirrorHelpRunner(inv)
		live, err := WalkHelp(run, SkipUnparsedHelp, 8)
		if err != nil {
			t.Fatal(err)
		}
		required, parents := inv.RouteSets(allow)
		identity := inv.IdentitySet(required, parents)
		probes := inv.IdentityProbes(identity, required, live)
		answers := map[string]ProbeAnswer{}
		for _, p := range probes {
			out, err := run(strings.Fields(p.Path))
			answers[p.Path] = ProbeAnswer{View: ParseHelp(out, false), Err: err}
		}
		res := CheckIdentity(inv, live, identity, probes, answers)
		if !res.OK() || !res.RootUsageOK || res.Probes == 0 {
			t.Errorf("%s: %+v", inv.Name, res)
		}
	}
}

// TestCheckIdentityUnprovenAndDuplicates: an identity-set path the walk did
// not read is self-probed, and fails when it cannot be; a listing that names
// a word twice, or a child's alias that is a sibling's name, fails.
func TestCheckIdentityUnprovenAndDuplicates(t *testing.T) {
	inv := InventoryByName("bd-1.5.1")
	required, parents := inv.RouteSets([]string{"graph"})
	if !slices.Equal(parents, []string{"graph"}) {
		t.Fatalf("F = %v", parents)
	}
	identity := inv.IdentitySet(required, parents)
	live := HelpTree{}
	for p, v := range inv.HelpTree() {
		if p != "graph check" {
			live[p] = v
		}
	}
	probes := inv.IdentityProbes(identity, required, live)
	if !slices.Contains(probes, AliasProbe{Path: "graph check", Canonical: "graph check"}) {
		t.Fatalf("probes = %v; want a self-probe of the unwalked graph check", probes)
	}
	res := CheckIdentity(inv, live, identity, nil, nil)
	if !strings.Contains(failuresText(res), `"graph check" was neither walked nor probed`) {
		t.Fatalf("failures:\n%s", failuresText(res))
	}

	dup := HelpTree{}
	for p, v := range inv.HelpTree() {
		dup[p] = v
	}
	root := dup[""]
	root.Subcommands = append(slices.Clone(root.Subcommands), "show")
	dup[""] = root
	listCopy := dup["list"]
	listCopy.Aliases = []string{"ready"}
	dup["list"] = listCopy
	res = CheckIdentity(inv, dup, nil, nil, nil)
	text := failuresText(res)
	for _, want := range []string{`"show" is listed twice under "bd"`, `"ready" names both`} {
		if !strings.Contains(text, want) {
			t.Errorf("failures lack %s:\n%s", want, text)
		}
	}
}

func failuresText(r IdentityResult) string {
	var out []string
	for _, f := range r.Failures {
		out = append(out, f.String())
	}
	return strings.Join(out, "\n")
}

// TestIdentityChecksTheAliasesLineName: the first name on the Aliases line is
// the answering command's own (cobra's Name, which neither DisplayName nor a
// newline in Use reshapes); a usage line that names the path does not rescue
// a help whose Aliases line names another command.
func TestIdentityChecksTheAliasesLineName(t *testing.T) {
	v := ParseHelp("Usage:\n  bd aa\n  bd close [flags]\n\nAliases:\n  aa, done\n\nFlags:\n  -h, --help   help\n", false)
	if v.Name != "aa" || !slices.Equal(v.Aliases, []string{"done"}) || !v.AnswersAs("close") {
		t.Fatalf("parsed %+v", v)
	}
	if f, bad := identityFailure("done", "close", v); !bad || !strings.Contains(f.Detail, `answers as "aa" by its Aliases line`) {
		t.Fatalf("identityFailure = %+v, %v", f, bad)
	}
	v.Name = "close"
	if f, bad := identityFailure("done", "close", v); bad {
		t.Fatalf("the canonical name failed: %+v", f)
	}
	v.Name = ""
	if _, bad := identityFailure("done", "close", v); bad {
		t.Fatal("a help with no Aliases line failed on its name")
	}
	if _, bad := identityFailure("dep rm", "dep remove", HelpView{Usage: [][]string{{"bd dep remove [flags]"}}, Name: "remove"}); bad {
		t.Fatal("a nested command's own leaf name failed")
	}
}

// TestParseHelpReadsEveryListingAndFlagsItsShape: below the root, every
// section after Usage other than the known non-listing ones lists commands
// (a command group's title, "Additional Commands"); a listing line that is
// not a command line, a structural section twice, and a structural section
// before Usage are problems.
func TestParseHelpReadsEveryListingAndFlagsItsShape(t *testing.T) {
	grouped := "Close issues.\n\nUsage:\n  bd close [id...] [flags]\n  bd close [command]\n\nMore Commands:\n  all         Close all\n\nAdditional Commands:\n  later       Later\n\nFlags:\n  -h, --help   help for close\n"
	v := ParseHelp(grouped, false)
	if !slices.Equal(v.Subcommands, []string{"all", "later"}) || len(v.Problems) != 0 {
		t.Fatalf("grouped listing = %+v", v)
	}
	for name, out := range map[string]string{
		"an unreadable listing line": "Usage:\n  bd close [flags]\n  bd close [command]\n\nAvailable Commands:\n  all.open    Close\n",
		"Flags in the Long text":     "Close.\n\nFlags:\n  -r, --reason string   Reason\n\nUsage:\n  bd close [flags]\n",
		"a second Aliases section":   "Usage:\n  bd aa [flags]\n\nAliases:\n  aa, done\n\nExamples:\nAliases:\n  close, done\n",
		"a second Usage section":     "Usage:\n  bd close [flags]\n\nUsage:\n  bd close [flags]\n",
		"a second Flags section":     "Usage:\n  bd close [flags]\n\nFlags:\n  -h, --help   help\n\nExamples:\nFlags:\n  -r, --reason string   Reason\n",
	} {
		if v := ParseHelp(out, false); len(v.Problems) == 0 {
			t.Errorf("%s: no problem in %+v", name, v)
		}
	}
	// Every pinned command's own help, as cobra prints it, has none.
	for _, inv := range Inventories() {
		run := mirrorHelpRunner(inv)
		for p := range inv.HelpTree() {
			out, err := run(strings.Fields(p))
			if err != nil {
				t.Fatalf("%s %q: %v", inv.Name, p, err)
			}
			v := ParseHelp(out, p == "")
			if len(v.Problems) != 0 {
				t.Errorf("%s %q: %q", inv.Name, p, v.Problems)
			}
			if detail := inv.helpShapeFailure(p, p, v); detail != "" {
				t.Errorf("%s %q: %s", inv.Name, p, detail)
			}
		}
	}
}

// TestHelpShapeFailure: a help answers in the pinned command's shape only
// with one Usage section whose every line starts with "bd " and holds
// exactly a use line when the command is runnable and a "[command]" line
// when it has visible subcommands.
func TestHelpShapeFailure(t *testing.T) {
	inv := InventoryByName("bd-1.5.1")
	view := func(lines ...string) HelpView { return HelpView{Usage: [][]string{lines}} }
	withFooter := func(v HelpView, path string) HelpView {
		v.Footers = []string{`Use "` + path + ` [command] --help" for more information about a command.`}
		return v
	}
	for name, tc := range map[string]struct {
		path string
		v    HelpView
		ok   bool
	}{
		"a leaf":                          {"close", view("bd close [id...] [flags]"), true},
		"a route node":                    {"mol", withFooter(view("bd mol [command]"), "bd mol"), true},
		"the root":                        {"", withFooter(view("bd [flags]", "bd [command]"), "bd"), true},
		"a leaf with subcommands":         {"close", view("bd close [id...] [flags]", "bd close [command]"), false},
		"a Use holding a newline":         {"list", view("bd list", "x [flags]"), false},
		"a usage naming another command":  {"close", view("bd close [flags]", "bd aa [flags]"), false},
		"two Usage sections":              {"close", HelpView{Usage: [][]string{{"bd close [flags]"}, {"bd close [flags]"}}}, false},
		"a route node lost its listing":   {"mol", view("bd mol [flags]"), false},
		"a help with a structure problem": {"close", HelpView{Usage: [][]string{{"bd close [flags]"}}, Problems: []string{"x"}}, false},
	} {
		if got := inv.helpShapeFailure(tc.path, tc.path, tc.v); (got == "") != tc.ok {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestParseHelpReadsEveryGroupTitle: cobra prints a command group's title
// verbatim. After Usage, an unindented line that is neither a header gc
// reads nor cobra's footer is a problem, and the lines under it are still
// read as that group's listing; an Examples section, help topics before the
// flag blocks, and an Aliases section that is not one comma-separated line
// are problems too.
func TestParseHelpReadsEveryGroupTitle(t *testing.T) {
	head := "Usage:\n  bd comments [command]\n\n"
	tail := "\nFlags:\n  -h, --help   help for comments\n\nUse \"bd comments [command] --help\" for more information about a command.\n"
	for _, title := range []string{"More", "1. More:", "Admin: tools", "Examples:", "Additional help topics:"} {
		v := ParseHelp(head+title+"\n  zz          New\n"+tail, false)
		if len(v.Problems) == 0 {
			t.Errorf("a group titled %q: no problem", title)
		}
		if title != "Examples:" && title != "Additional help topics:" && !slices.Contains(v.Subcommands, "zz") {
			t.Errorf("a group titled %q: its child is not read: %+v", title, v)
		}
	}
	for name, out := range map[string]string{
		"a group titled Flags":           head + "Flags:\n  zz          New\n" + tail,
		"a group titled Aliases":         head + "Aliases:\n  zz          New\n  yy          New\n" + tail,
		"an Aliases line not a list":     "Usage:\n  bd close [flags]\n\nAliases:\n  close       Close\n\nFlags:\n  -h, --help   help\n",
		"two Aliases lines":              "Usage:\n  bd close [flags]\n\nAliases:\n  close, done\n  zz, yy\n\nFlags:\n  -h, --help   help\n",
		"help topics before the flags":   head + "Additional help topics:\n  bd zz       New\n" + tail,
		"an Examples section":            "Usage:\n  bd close [flags]\n\nExamples:\n  bd close gc-1\n\nFlags:\n  -h, --help   help\n",
		"Aliases printed from Example":   "Usage:\n  bd aa [flags]\n\nExamples:\nAliases:\n  status, stats\n\nFlags:\n  -h, --help   help\n",
		"an indented line in no section": "Usage:\n  bd close [flags]\n\n  stray\n\nFlags:\n  -h, --help   help\n",
	} {
		if v := ParseHelp(out, false); len(v.Problems) == 0 {
			t.Errorf("%s: no problem in %+v", name, v)
		}
	}
	// cobra's own shapes have none: groups, Additional Commands, footer,
	// help topics after the flags (read as children by their full path).
	ok := "Long text.\n\nUsage:\n  bd mol [command]\n\nAliases:\n  mol, protomolecule\n\nWork Commands:\n  pour        Pour\n\nAdditional Commands:\n  show        Show\n\nFlags:\n  -h, --help   help for mol\n\nGlobal Flags:\n      --json   JSON\n\nAdditional help topics:\n  bd mol topic   A topic\n\nUse \"bd mol [command] --help\" for more information about a command.\n"
	if v := ParseHelp(ok, false); len(v.Problems) != 0 || !slices.Equal(v.Subcommands, []string{"pour", "show", "topic"}) || !slices.Equal(v.Topics, []string{"bd mol topic"}) {
		t.Fatalf("cobra's shape = %+v", v)
	}
}

// TestHelpFooterIsCobrasOwn: cobra's footer is read only in its own shape,
// naming the command's own path, once, and only for a command with visible
// subcommands; a deprecation notice cobra prints before the help body is
// not a problem.
func TestHelpFooterIsCobrasOwn(t *testing.T) {
	inv := InventoryByName("bd-1.5.1")
	body := func(path, footer string) HelpView {
		usage := "  bd " + path + " [command]\n"
		if path == "close" {
			usage = "  bd close [id...] [flags]\n"
		}
		out := "Usage:\n" + usage + "\nFlags:\n  -h, --help   help\n"
		if footer != "" {
			out += "\n" + footer + "\n"
		}
		return ParseHelp(out, false)
	}
	for name, tc := range map[string]struct {
		path, footer string
		ok           bool
	}{
		"a parent with its footer":           {"mol", `Use "bd mol [command] --help" for more information about a command.`, true},
		"a parent without a footer":          {"mol", "", false},
		"a parent with another path's":       {"mol", `Use "bd dep [command] --help" for more information about a command.`, false},
		"a leaf with a footer":               {"close", `Use "bd close [command] --help" for more information about a command.`, false},
		"a leaf without one":                 {"close", "", true},
		"a loose Use line is no footer":      {"mol", `Use "bd mol [command] --help" for more.`, false},
		"a parent with the footer printed 2": {"mol", "Use \"bd mol [command] --help\" for more information about a command.\n\nUse \"bd mol [command] --help\" for more information about a command.", false},
	} {
		v := body(tc.path, tc.footer)
		got := len(v.Problems) == 0 && inv.helpShapeFailure(tc.path, tc.path, v) == ""
		if got != tc.ok {
			t.Errorf("%s: ok %v (problems %q, shape %q)", name, got, v.Problems, inv.helpShapeFailure(tc.path, tc.path, v))
		}
	}
	deprecated := "Command \"old\" is deprecated, use new instead\nUsage:\n  bd old [flags]\n\nFlags:\n  -h, --help   help\n"
	if v := ParseHelp(deprecated, false); len(v.Problems) != 0 {
		t.Errorf("a deprecation notice: %q", v.Problems)
	}
}

// TestHelpTopicsAreChildren: a help-topic child cobra lists under
// "Additional help topics" is read as a child; one whose path is not a
// child of the command fails the shape check; and no pinned inventory has
// a help-topic command, so every pinned tree reads unchanged.
func TestHelpTopicsAreChildren(t *testing.T) {
	inv := InventoryByName("bd-1.5.1")
	out := "Usage:\n  bd mol [command]\n\nAvailable Commands:\n  pour        Pour\n\nFlags:\n  -h, --help   help\n\nAdditional help topics:\n  %s Topic\n\nUse \"bd mol [command] --help\" for more information about a command.\n"
	v := ParseHelp(fmt.Sprintf(out, "bd mol topic   "), false)
	if !slices.Contains(v.Subcommands, "topic") || len(v.Problems) != 0 {
		t.Fatalf("view = %+v", v)
	}
	for _, line := range []string{"bd dep topic   ", "bd topic       "} {
		v := ParseHelp(fmt.Sprintf(out, line), false)
		v.Usage = [][]string{{"bd mol [command]"}}
		if inv.helpShapeFailure("mol", "mol", v) == "" {
			t.Errorf("topic %q passed the shape check", line)
		}
	}
	if v := ParseHelp(fmt.Sprintf(out, "not a path"), false); len(v.Problems) == 0 {
		t.Errorf("an unreadable topic line: %+v", v)
	}
	for _, pinned := range Inventories() {
		root, byCmd := pinned.buildCobra()
		_ = root
		for c, p := range byCmd {
			if c.IsAdditionalHelpTopicCommand() {
				t.Errorf("%s %q is a help-topic command", pinned.Name, p)
			}
		}
	}
}
