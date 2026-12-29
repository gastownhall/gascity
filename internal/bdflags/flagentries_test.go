package bdflags

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// wantDefaultSuffix is pflag v1.0.10's default suffix for an inventory flag,
// written out independently of the parser: nothing for the type's zero
// value, %q for a string, %s otherwise.
func wantDefaultSuffix(f InventoryFlag) string {
	zero := false
	switch f.Type {
	case "bool":
		zero = f.Default == "false" || f.Default == ""
	case "duration":
		zero = f.Default == "0" || f.Default == "0s"
	case "int", "int64", "float64":
		zero = f.Default == "0"
	case "string":
		zero = f.Default == ""
	case "stringSlice", "stringArray":
		zero = f.Default == "[]"
	default:
		zero = f.Default == "false" || f.Default == "<nil>" || f.Default == "" || f.Default == "0"
	}
	if zero {
		return ""
	}
	if f.Type == "string" {
		return fmt.Sprintf(" (default %q)", f.Default)
	}
	return fmt.Sprintf(" (default %s)", f.Default)
}

// wantHead is pflag v1.0.10's head for an inventory flag, written out
// independently of the parser.
func wantHead(f InventoryFlag) (head, usage string) {
	head = "--" + f.Name
	if f.Shorthand != "" && !f.ShorthandDeprecated {
		head = "-" + f.Shorthand + ", " + head
	}
	usage = f.Usage
	name, quoted := "", false
	if i := strings.Index(usage, "`"); i >= 0 {
		if j := strings.Index(usage[i+1:], "`"); j >= 0 {
			name, quoted = usage[i+1:i+1+j], true
			usage = usage[:i] + name + usage[i+2+j:]
		}
	}
	if !quoted {
		switch f.Type {
		case "bool":
			name = ""
		case "float64":
			name = "float"
		case "int64":
			name = "int"
		case "stringSlice":
			name = "strings"
		default:
			name = f.Type
		}
	}
	if name != "" {
		head += " " + name
	}
	if f.NoOptDefVal != "" {
		switch f.Type {
		case "string":
			head += `[="` + f.NoOptDefVal + `"]`
		case "bool":
			if f.NoOptDefVal != "true" {
				head += "[=" + f.NoOptDefVal + "]"
			}
		default:
			head += "[=" + f.NoOptDefVal + "]"
		}
	}
	return head, usage
}

// visibleInventoryFlags returns the visible flags cobra shows for path in
// its Flags block (local and own persistent) and its Global Flags block
// (ancestors' persistent flags not shadowed), by name.
func visibleInventoryFlags(inv *Inventory, path string) (local, inherited map[string]InventoryFlag) {
	local, inherited = map[string]InventoryFlag{}, map[string]InventoryFlag{}
	c := inv.Command(path)
	for _, f := range append(append([]InventoryFlag(nil), c.Local...), c.Persistent...) {
		if _, dup := local[f.Name]; !dup {
			local[f.Name] = f
		}
	}
	shadowed := map[string]bool{}
	for n := range local {
		shadowed[n] = true
	}
	for cur := path; cur != ""; {
		cur, _ = splitParent(cur)
		for _, f := range inv.Command(cur).Persistent {
			if !shadowed[f.Name] {
				shadowed[f.Name] = true
				inherited[f.Name] = f
			}
		}
	}
	for _, m := range []map[string]InventoryFlag{local, inherited} {
		for n, f := range m {
			if f.Hidden {
				delete(m, n)
			}
		}
	}
	return local, inherited
}

// TestFlagEntriesRoundTripEveryInventory: every block of every visible
// command of every embedded inventory parses, with one entry per visible
// flag whose name, shorthand, head and default agree with the inventory, and
// compares equal to itself.
func TestFlagEntriesRoundTripEveryInventory(t *testing.T) {
	ambiguous := 0
	for _, inv := range Inventories() {
		for path := range inv.HelpTree() {
			localEntries, inheritedEntries, err := inv.FlagEntries(path)
			if err != nil {
				t.Errorf("%s %q: %v", inv.Name, path, err)
				continue
			}
			localFlags, inheritedFlags := visibleInventoryFlags(inv, path)
			for _, block := range []struct {
				name    string
				entries []FlagEntry
				flags   map[string]InventoryFlag
			}{{"flags", localEntries, localFlags}, {"global flags", inheritedEntries, inheritedFlags}} {
				where := fmt.Sprintf("%s %q %s", inv.Name, path, block.name)
				if len(block.entries) != len(block.flags) {
					t.Errorf("%s: %d entries, %d visible flags", where, len(block.entries), len(block.flags))
				}
				for _, e := range block.entries {
					f, ok := block.flags[e.Long]
					if !ok {
						t.Errorf("%s: entry --%s is no visible inventory flag", where, e.Long)
						continue
					}
					short := f.Shorthand
					if f.ShorthandDeprecated {
						short = ""
					}
					head, usage := wantHead(f)
					if e.Shorthand != short || e.Head != head {
						t.Errorf("%s --%s: shorthand %q head %q, want %q %q", where, e.Long, e.Shorthand, e.Head, short, head)
					}
					want := wantDefaultSuffix(f)
					if e.Usage+e.DefaultSuffix != usage+want || e.Text != usage+want || e.Deprecated != "" {
						t.Errorf("%s --%s: usage %q + suffix %q (deprecated %q), want %q + %q", where, e.Long, e.Usage, e.DefaultSuffix, e.Deprecated, usage, want)
					}
					if e.DefaultSuffix != want {
						// The documented ambiguity: a zero default whose usage
						// ends in "(default x)" reads that text as the suffix.
						if want != "" || !strings.HasSuffix(usage, e.DefaultSuffix) {
							t.Errorf("%s --%s: default suffix %q, want %q", where, e.Long, e.DefaultSuffix, want)
						}
						// Any type can hide a default change behind it. A
						// bool's only non-zero default renders "(default
						// true)", so a bool whose usage ends in "(default
						// true)" hides a false-to-true change (the subset
						// rule refuses such a flag as ambiguous), and every
						// other type hides a change to the value its usage
						// names. A regenerated inventory with one must be
						// looked at. A bool whose usage ends in other
						// default-like text ("(default behavior)") reads as
						// false either way.
						if f.Type != "bool" || e.DefaultSuffix == " (default true)" {
							t.Errorf("%s --%s: %s flag with a zero default whose usage ends in %q reads that text as its default suffix, so a real default of the same value would compare equal", where, e.Long, f.Type, e.DefaultSuffix)
						}
						ambiguous++
					}
					if len(e.Lines) != 1 {
						t.Errorf("%s --%s: %d lines, want 1", where, e.Long, len(e.Lines))
					}
				}
				if c := CompareFlagEntries(block.entries, block.entries); !c.Empty() {
					t.Errorf("%s: compares unequal to itself: %v", where, c.Strings())
				}
			}
		}
	}
	t.Logf("%d visible flags whose usage ends in a default-like suffix over a zero default", ambiguous)
}

func TestFlagEntriesUnknownPath(t *testing.T) {
	inv := InventoryByName("bd-1.5.0")
	if _, _, err := inv.FlagEntries("no such command"); err == nil {
		t.Fatal("FlagEntries of an unknown path succeeded")
	}
	local, inherited, err := inv.FlagEntries("list")
	if err != nil || len(local) == 0 || len(inherited) == 0 {
		t.Fatalf("FlagEntries(list) = %d local, %d inherited, %v", len(local), len(inherited), err)
	}
}

// flagSetSpec builds the synthetic base FlagSet; each test mutates it.
type flagSetSpec func(fs *pflag.FlagSet)

func baseFlags(fs *pflag.FlagSet) {
	fs.IntP("limit", "n", 50, "Limit to `n` results")
	fs.StringP("sort", "s", "", "Sort field")
	fs.String("page", "50", "Page size")
	fs.String("deps", "", "Annotate with dependency edges")
	fs.Lookup("deps").NoOptDefVal = "scheduling"
	fs.BoolP("verbose", "v", false, "Verbose output")
	fs.Bool("json", false, "JSON output")
	fs.Duration("timeout", 0, "Timeout")
}

// renderBlock renders the FlagSet as gc's projection and cobra's help do,
// normalized as HelpView stores it.
func renderBlock(specs ...flagSetSpec) string {
	fs := pflag.NewFlagSet("t", pflag.ContinueOnError)
	for _, s := range specs {
		s(fs)
	}
	return normalizeHelpBlock(fs.FlagUsages())
}

func mustParse(t *testing.T, block string) []FlagEntry {
	t.Helper()
	entries, err := ParseFlagEntries(block)
	if err != nil {
		t.Fatalf("ParseFlagEntries:\n%s\nerror: %v", block, err)
	}
	return entries
}

func entryByName(t *testing.T, entries []FlagEntry, name string) FlagEntry {
	t.Helper()
	for _, e := range entries {
		if e.Long == name {
			return e
		}
	}
	t.Fatalf("no entry --%s", name)
	return FlagEntry{}
}

func TestParseFlagEntriesBase(t *testing.T) {
	entries := mustParse(t, renderBlock(baseFlags))
	want := map[string][3]string{ // head, usage, default suffix
		"limit":   {"-n, --limit n", "Limit to n results", " (default 50)"},
		"sort":    {"-s, --sort string", "Sort field", ""},
		"page":    {"--page string", "Page size", ` (default "50")`},
		"deps":    {`--deps string[="scheduling"]`, "Annotate with dependency edges", ""},
		"verbose": {"-v, --verbose", "Verbose output", ""},
		"json":    {"--json", "JSON output", ""},
		"timeout": {"--timeout duration", "Timeout", ""},
	}
	if len(entries) != len(want) {
		t.Fatalf("%d entries, want %d", len(entries), len(want))
	}
	for _, e := range entries {
		w := want[e.Long]
		if e.Head != w[0] || e.Usage != w[1] || e.DefaultSuffix != w[2] || e.Deprecated != "" {
			t.Errorf("--%s = %+v, want head %q usage %q suffix %q", e.Long, e, w[0], w[1], w[2])
		}
	}
	if e := entryByName(t, entries, "limit"); e.Shorthand != "n" {
		t.Errorf("--limit shorthand %q", e.Shorthand)
	}
}

// TestCompareFlagEntriesSynthetic: each synthetic change to a rendered block
// is detected or tolerated as the pinned-subset rule requires.
func TestCompareFlagEntriesSynthetic(t *testing.T) {
	pinned := mustParse(t, renderBlock(baseFlags))
	cases := []struct {
		name   string
		change flagSetSpec
		want   []string
	}{
		{"reworded usage, padding shifted by a new long flag", func(fs *pflag.FlagSet) {
			fs.Lookup("sort").Usage = "Field to sort the results by"
			fs.Lookup("limit").Usage = "Return at most `n` issues"
			fs.Bool("a-much-longer-new-flag-name", false, "new")
		}, []string{"adds --a-much-longer-new-flag-name"}},
		{"changed default", func(fs *pflag.FlagSet) { fs.Lookup("limit").DefValue = "100" }, []string{"--limit default 50 → 100"}},
		{"changed string default", func(fs *pflag.FlagSet) { fs.Lookup("page").DefValue = "100" }, []string{`--page default "50" → "100"`}},
		{"default changed to the zero value", func(fs *pflag.FlagSet) { fs.Lookup("limit").DefValue = "0" }, []string{"--limit default 50 → none"}},
		{"default changed from the zero value", func(fs *pflag.FlagSet) { fs.Lookup("sort").DefValue = "name" }, []string{`--sort default none → "name"`}},
		{"duration default from zero", func(fs *pflag.FlagSet) { fs.Lookup("timeout").DefValue = "30s" }, []string{"--timeout default none → 30s"}},
		{"removed shorthand", func(fs *pflag.FlagSet) { fs.Lookup("sort").Shorthand = "" }, []string{`--sort: "-s, --sort string" → "--sort string"`}},
		{"deprecated shorthand", func(fs *pflag.FlagSet) { fs.Lookup("sort").ShorthandDeprecated = "use --sort" }, []string{`--sort: "-s, --sort string" → "--sort string"`}},
		{"changed shorthand", func(fs *pflag.FlagSet) { fs.Lookup("sort").Shorthand = "o" }, []string{`--sort: "-s, --sort string" → "-o, --sort string"`}},
		{"changed backticked value name", func(fs *pflag.FlagSet) { fs.Lookup("limit").Usage = "Limit to `count` results" }, []string{`--limit: "-n, --limit n" → "-n, --limit count"`}},
		{"changed string NoOptDefVal", func(fs *pflag.FlagSet) { fs.Lookup("deps").NoOptDefVal = "all" }, []string{`--deps: "--deps string[=\"scheduling\"]" → "--deps string[=\"all\"]"`}},
		{"removed string NoOptDefVal", func(fs *pflag.FlagSet) { fs.Lookup("deps").NoOptDefVal = "" }, []string{`--deps: "--deps string[=\"scheduling\"]" → "--deps string"`}},
		{"changed bool NoOptDefVal", func(fs *pflag.FlagSet) { fs.Lookup("verbose").NoOptDefVal = "false" }, []string{`--verbose: "-v, --verbose" → "-v, --verbose[=false]"`}},
		{"head and default both changed", func(fs *pflag.FlagSet) {
			fs.Lookup("limit").Shorthand = ""
			fs.Lookup("limit").DefValue = "10"
		}, []string{`--limit: "-n, --limit n" → "--limit n"`, "--limit default 50 → 10"}},
		{"removed flag", func(fs *pflag.FlagSet) { fs.Lookup("json").Hidden = true }, []string{"--json is missing"}},
		{"deprecated flag", func(fs *pflag.FlagSet) { fs.Lookup("json").Deprecated = "use --format" }, []string{"--json is now deprecated: use --format"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			live := mustParse(t, renderBlock(baseFlags, tc.change))
			c := CompareFlagEntries(pinned, live)
			if got := c.Strings(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("differences = %q, want %q", got, tc.want)
			}
		})
	}

	// The kinds land in their own groups.
	live := mustParse(t, renderBlock(baseFlags, func(fs *pflag.FlagSet) {
		fs.Lookup("json").Deprecated = "use --format"
		fs.Lookup("limit").DefValue = "10"
		fs.Lookup("page").Hidden = true
		fs.Bool("zzz", false, "")
	}))
	c := CompareFlagEntries(pinned, live)
	if len(c.DeprecatedNow) != 1 || c.DeprecatedNow[0].Kind != FlagDiffDeprecated || c.DeprecatedNow[0].Live != "use --format" {
		t.Errorf("DeprecatedNow = %+v", c.DeprecatedNow)
	}
	if len(c.Changed) != 1 || c.Changed[0] != (FlagDiff{Kind: FlagDiffDefault, Long: "limit", Pinned: " (default 50)", Live: " (default 10)"}) {
		t.Errorf("Changed = %+v", c.Changed)
	}
	if len(c.Missing) != 1 || c.Missing[0] != (FlagDiff{Kind: FlagDiffMissing, Long: "page", Pinned: "--page string"}) {
		t.Errorf("Missing = %+v", c.Missing)
	}
	if len(c.Added) != 1 || c.Added[0] != (FlagDiff{Kind: FlagDiffAdded, Long: "zzz", Live: "--zzz"}) {
		t.Errorf("Added = %+v", c.Added)
	}
	if c.Empty() {
		t.Error("a comparison with differences is Empty")
	}
	// A flag already deprecated when pinned is not newly deprecated.
	if c := CompareFlagEntries(live, live); !c.Empty() {
		t.Errorf("a deprecated block compares unequal to itself: %v", c.Strings())
	}
	if got := (FlagDiff{Kind: "other", Long: "x", Pinned: "a", Live: "b"}).String(); got != `--x: other "a" → "b"` {
		t.Errorf("unknown kind renders %q", got)
	}
}

func TestParseFlagEntriesMultiLineUsage(t *testing.T) {
	block := renderBlock(baseFlags, func(fs *pflag.FlagSet) {
		fs.String("notes", "x", "line one\n  - indented item\n\nline four (default y) here")
		fs.Lookup("notes").Deprecated = "gone\nsoon"
	})
	entries := mustParse(t, block)
	if len(entries) != 8 {
		t.Fatalf("%d entries, want 8:\n%s", len(entries), block)
	}
	e := entryByName(t, entries, "notes")
	want := FlagEntry{
		Long:          "notes",
		Head:          "--notes string",
		Usage:         "line one\n  - indented item\n\nline four (default y) here",
		DefaultSuffix: ` (default "x")`,
		Deprecated:    "gone\nsoon",
		Text:          "line one\n  - indented item\n\nline four (default y) here (default \"x\") (DEPRECATED: gone\nsoon)",
	}
	if len(e.Lines) != 5 {
		t.Errorf("--notes has %d lines, want 5: %q", len(e.Lines), e.Lines)
	}
	e.Lines = nil
	if !reflect.DeepEqual(e, want) {
		t.Errorf("--notes = %+v\nwant %+v", e, want)
	}
	// The entry after it is intact.
	if v := entryByName(t, entries, "page"); v.Usage != "Page size" || len(v.Lines) != 1 {
		t.Errorf("--page = %+v", v)
	}
}

// TestParseFlagEntriesDefaultSuffixAmbiguity documents how "(default x)" in
// the usage is read: mid-text it stays usage; at the very end, over a zero
// default, pflag's rendering is indistinguishable from a default suffix and
// is read as one; over a real default the real suffix is the last one.
func TestParseFlagEntriesDefaultSuffixAmbiguity(t *testing.T) {
	cases := []struct {
		name, usage, def string
		wantUsage        string
		wantSuffix       string
	}{
		{"mid-line, zero default", "Order (default asc) of results", "", "Order (default asc) of results", ""},
		{"mid-line, real default", "Order (default asc) of results", "desc", "Order (default asc) of results", ` (default "desc")`},
		{"end of line, real default", "Order (default asc)", "desc", "Order (default asc)", ` (default "desc")`},
		{"end of line, zero default: read as the suffix", "Order (default asc)", "", "Order", " (default asc)"},
		{"bare (default), zero default", "Use the most recent (default)", "", "Use the most recent (default)", ""},
		{"quoted prose before the suffix", `Say (default "hi")`, "bye", `Say (default "hi")`, ` (default "bye")`},
		{"default containing the marker", "Text", "a (default b)", "Text", ` (default "a (default b)")`},
		{"empty usage, real default", "", "v", "", ` (default "v")`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries := mustParse(t, renderBlock(func(fs *pflag.FlagSet) {
				fs.String("order", tc.def, tc.usage)
				fs.Bool("other", false, "x")
			}))
			e := entryByName(t, entries, "order")
			if e.Usage != tc.wantUsage || e.DefaultSuffix != tc.wantSuffix {
				t.Errorf("usage %q suffix %q, want %q %q", e.Usage, e.DefaultSuffix, tc.wantUsage, tc.wantSuffix)
			}
		})
	}
	// A non-string default containing the marker keeps the last one.
	entries := mustParse(t, renderBlock(func(fs *pflag.FlagSet) { fs.Int("n", 5, "Count (default 3)") }))
	if e := entries[0]; e.Usage != "Count (default 3)" || e.DefaultSuffix != " (default 5)" {
		t.Errorf("--n = %+v", e)
	}
}

// TestParseFlagEntriesHeadsWithSpaces: a quoted string NoOptDefVal and a
// backticked value name may contain spaces, even runs of them; the head
// still ends where pflag's padding starts.
func TestParseFlagEntriesHeadsWithSpaces(t *testing.T) {
	entries := mustParse(t, renderBlock(func(fs *pflag.FlagSet) {
		fs.String("mode", "", "Mode")
		fs.Lookup("mode").NoOptDefVal = "a  b"
		fs.String("if-revision", "", "Equals `bd show --json`'s revision")
		fs.Bool("x", false, "")
		fs.Int("level", 0, "Level")
		fs.Lookup("level").NoOptDefVal = "5"
	}))
	want := map[string][2]string{
		"mode":        {`--mode string[="a  b"]`, "Mode"},
		"if-revision": {"--if-revision bd show --json", "Equals bd show --json's revision"},
		"x":           {"--x", ""},
		"level":       {"--level int[=5]", "Level"},
	}
	for _, e := range entries {
		if w := want[e.Long]; e.Head != w[0] || e.Usage != w[1] {
			t.Errorf("--%s: head %q usage %q, want %q %q", e.Long, e.Head, e.Usage, w[0], w[1])
		}
	}
	if len(entries) != len(want) {
		t.Errorf("%d entries, want %d", len(entries), len(want))
	}
}

func TestParseFlagEntriesEmpty(t *testing.T) {
	entries, err := ParseFlagEntries("")
	if err != nil || len(entries) != 0 {
		t.Fatalf("ParseFlagEntries(\"\") = %v, %v", entries, err)
	}
}

// TestParseFlagEntriesFailsClosed: a block the parser cannot attribute line
// by line is an error, never a partial result.
func TestParseFlagEntriesFailsClosed(t *testing.T) {
	good := renderBlock(baseFlags)
	var jsonLine string
	for _, l := range strings.Split(good, "\n") {
		if strings.HasPrefix(l, "      --json ") {
			jsonLine = l
		}
	}
	if jsonLine == "" {
		t.Fatalf("no --json line in:\n%s", good)
	}
	cases := map[string]string{
		"stray line before the first entry":        "Flags:\n" + good,
		"indented stray line first":                "   some prose\n" + good,
		"malformed head, no comma":                 "  -s --sort string   Sort field",
		"malformed head, no long name":             "  -s, --   Sort field",
		"malformed head, long shorthand":           "  -so, --sort string   Sort field",
		"malformed head, unterminated NoOptDefVal": `      --deps string[="a   usage`,
		"duplicate long name":                      good + "\n" + jsonLine, // the same aligned line twice
		"duplicate long name with shorthand":       "  -j, --json   a\n      --json   b",
		"continuation not at the text column":      "      --json   JSON output\n   more",
		"text columns disagree":                    "      --json   JSON output\n      --limit int   Limit",
	}
	for name, block := range cases {
		t.Run(name, func(t *testing.T) {
			if entries, err := ParseFlagEntries(block); err == nil {
				t.Fatalf("ParseFlagEntries succeeded with %+v on:\n%s", entries, block)
			}
		})
	}
	// Leading blank lines and blank lines between entries are not errors.
	if _, err := ParseFlagEntries("\n\n" + good + "\n\n"); err != nil {
		t.Errorf("blank lines around a block: %v", err)
	}
}

// TestParseFlagEntriesAmbiguousDeprecationFailsClosed: a " (DEPRECATED: "
// marker that could hide the default suffix is an error, so a changed
// default cannot compare equal behind it.
func TestParseFlagEntriesAmbiguousDeprecationFailsClosed(t *testing.T) {
	cases := map[string]flagSetSpec{
		"marker in the usage over a real default": func(fs *pflag.FlagSet) {
			fs.Int("limit", 50, "Maximum results (DEPRECATED: use --max)")
		},
		"default marker in the deprecation message": func(fs *pflag.FlagSet) {
			fs.Int("limit", 0, "Maximum results")
			fs.Lookup("limit").Deprecated = "use --max (default 50)"
		},
		"marker in the usage and a real deprecation": func(fs *pflag.FlagSet) {
			fs.Int("limit", 0, "Maximum results (DEPRECATED: old)")
			fs.Lookup("limit").Deprecated = "use --max"
		},
		"marker in the deprecation message": func(fs *pflag.FlagSet) {
			fs.Int("limit", 0, "Maximum results")
			fs.Lookup("limit").Deprecated = "x (DEPRECATED: y"
		},
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			block := renderBlock(func(fs *pflag.FlagSet) { fs.BoolP("help", "h", false, "help") }, spec)
			if entries, err := ParseFlagEntries(block); err == nil {
				t.Fatalf("ParseFlagEntries succeeded with %+v on:\n%s", entries, block)
			}
		})
	}
	// One deprecation whose message holds parentheses is not ambiguous: the
	// message runs from the last marker to the final ")".
	e := mustParse(t, renderBlock(func(fs *pflag.FlagSet) {
		fs.Int("limit", 50, "Maximum (results)")
		fs.Lookup("limit").Deprecated = "use --max (or --top)"
	}))[0]
	if e.Usage != "Maximum (results)" || e.DefaultSuffix != " (default 50)" || e.Deprecated != "use --max (or --top)" {
		t.Errorf("--limit = %+v", e)
	}
	// A usage that ends in a marker over a zero default reads as a
	// deprecation: no default can hide there.
	e = mustParse(t, renderBlock(func(fs *pflag.FlagSet) { fs.Int("limit", 0, "Maximum (DEPRECATED: soon)") }))[0]
	if e.Usage != "Maximum" || e.DefaultSuffix != "" || e.Deprecated != "soon" {
		t.Errorf("--limit = %+v", e)
	}
}

// TestParseFlagEntriesTruncatedHeadFailsClosed: a value name or string
// NoOptDefVal holding a run of three or more spaces cuts the matched head
// short. When that entry is the longest, the column check alone passes, so
// the blank its neighbours' text starts with at the computed column is what
// catches it; otherwise a NoOptDefVal would slide into the ignored usage.
func TestParseFlagEntriesTruncatedHeadFailsClosed(t *testing.T) {
	help := func(fs *pflag.FlagSet) { fs.BoolP("help", "h", false, "help for list") }
	cases := map[string]flagSetSpec{
		"value name with a run of spaces, NoOptDefVal behind it": func(fs *pflag.FlagSet) {
			fs.String("dependency-format", "", "Render edges as `format   (tree|dot)`")
			fs.Lookup("dependency-format").NoOptDefVal = "tree"
		},
		`string NoOptDefVal holding "] and spaces`: func(fs *pflag.FlagSet) {
			fs.String("dependency-format", "", "Render edges")
			fs.Lookup("dependency-format").NoOptDefVal = `x"]   y`
		},
		`string NoOptDefVal holding a quote`: func(fs *pflag.FlagSet) {
			fs.String("mode", "", "Mode")
			fs.Lookup("mode").NoOptDefVal = `a"b`
		},
		"usage that starts with a blank": func(fs *pflag.FlagSet) {
			fs.String("mode", "", " Mode")
		},
		`usage that starts with " ("`: func(fs *pflag.FlagSet) {
			fs.String("mode", "", " (beta) Mode")
		},
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			block := renderBlock(help, spec)
			if entries, err := ParseFlagEntries(block); err == nil {
				t.Fatalf("ParseFlagEntries succeeded with %+v on:\n%s", entries, block)
			}
		})
	}
	// An empty usage's suffixes start with a blank and are accepted.
	entries := mustParse(t, renderBlock(help, func(fs *pflag.FlagSet) {
		fs.Int("n", 5, "")
		fs.Int("m", 0, "")
		fs.Lookup("m").Deprecated = "gone"
	}))
	if e := entryByName(t, entries, "n"); e.Usage != "" || e.DefaultSuffix != " (default 5)" {
		t.Errorf("--n = %+v", e)
	}
	if e := entryByName(t, entries, "m"); e.Usage != "" || e.Deprecated != "gone" {
		t.Errorf("--m = %+v", e)
	}
}

// TestParseFlagEntriesEmptyNonStringDefault: pflag renders " (default )"
// for a non-string flag whose default is "" but not its type's zero value;
// that is a default, and a change to it is detected.
func TestParseFlagEntriesEmptyNonStringDefault(t *testing.T) {
	pinned := mustParse(t, renderBlock(func(fs *pflag.FlagSet) { fs.StringSlice("label", nil, "Labels") }))
	live := mustParse(t, renderBlock(func(fs *pflag.FlagSet) {
		fs.StringSlice("label", nil, "Labels")
		fs.Lookup("label").DefValue = ""
	}))
	if e := live[0]; e.Usage != "Labels" || e.DefaultSuffix != " (default )" {
		t.Fatalf("--label = %+v", e)
	}
	if got := CompareFlagEntries(pinned, live).Strings(); !reflect.DeepEqual(got, []string{`--label default none → ""`}) {
		t.Errorf("differences = %q", got)
	}
}

// TestParseFlagEntriesSliceDefaultWithMarker documents the last-marker rule's
// limit: a non-string default that itself contains " (default " is split
// inside the default, and a change before the inner marker is not seen.
func TestParseFlagEntriesSliceDefaultWithMarker(t *testing.T) {
	pinned := mustParse(t, renderBlock(func(fs *pflag.FlagSet) { fs.StringSlice("exclude", []string{"a (default b"}, "Exclude") }))
	live := mustParse(t, renderBlock(func(fs *pflag.FlagSet) { fs.StringSlice("exclude", []string{"c (default b"}, "Exclude") }))
	if e := pinned[0]; e.Usage != "Exclude (default [a" || e.DefaultSuffix != " (default b])" {
		t.Errorf("--exclude = %+v", e)
	}
	if c := CompareFlagEntries(pinned, live); !c.Empty() {
		t.Errorf("the documented limit changed: %q", c.Strings())
	}
}

// TestFlagDiffStringIsOneLine: bd text with line breaks or control
// characters is quoted, so every String is one printable line.
func TestFlagDiffStringIsOneLine(t *testing.T) {
	pinned := mustParse(t, renderBlock(func(fs *pflag.FlagSet) {
		fs.String("notes", "", "Notes")
		fs.StringSlice("label", nil, "Labels")
		fs.String("mode", "", "Mode")
	}))
	live := mustParse(t, renderBlock(func(fs *pflag.FlagSet) {
		fs.String("notes", "", "Notes")
		fs.Lookup("notes").Deprecated = "gone\nsoon"
		fs.StringSlice("label", []string{"a\nb"}, "Labels")
		fs.String("mode", "", "Mode")
		fs.Lookup("mode").Deprecated = "esc \x1b]0;t\x07"
	}))
	got := CompareFlagEntries(pinned, live).Strings()
	want := []string{
		`--label default none → "[\"a\nb\"]"`,
		`--mode is now deprecated: "esc \x1b]0;t\a"`,
		`--notes is now deprecated: "gone\nsoon"`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Strings = %q\nwant %q", got, want)
	}
}
