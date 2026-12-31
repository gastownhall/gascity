package bdflags

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// mutatedInventory returns a copy of the named pinned inventory with mutate
// applied to its commands, so its HelpTree is what a bd build with that
// change renders: the same cobra and pflag rendering, padding included.
func mutatedInventory(t *testing.T, name string, mutate func(byPath map[string]*InventoryCommand, inv *Inventory)) *Inventory {
	t.Helper()
	data, err := json.Marshal(InventoryByName(name))
	if err != nil {
		t.Fatal(err)
	}
	var raw Inventory
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	byPath := map[string]*InventoryCommand{}
	for i := range raw.Commands {
		byPath[raw.Commands[i].Path] = &raw.Commands[i]
	}
	mutate(byPath, &raw)
	if data, err = json.Marshal(&raw); err != nil {
		t.Fatal(err)
	}
	inv, err := ParseInventory(name+"-mutated", data)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// localFlag returns a pointer to the named local flag of c.
func localFlag(t *testing.T, c *InventoryCommand, name string) *InventoryFlag {
	t.Helper()
	for i := range c.Local {
		if c.Local[i].Name == name {
			return &c.Local[i]
		}
	}
	t.Fatalf("%q has no local flag --%s", c.Path, name)
	return nil
}

// assertOneLineDiffs fails when a difference spans lines or starts the way
// a raw pflag flag block's lines do.
func assertOneLineDiffs(t *testing.T, diffs []string) {
	t.Helper()
	for _, d := range diffs {
		if strings.ContainsAny(d, "\r\n") || strings.HasPrefix(d, "  -") || strings.HasPrefix(d, "      --") {
			t.Errorf("difference is not one line: %q", d)
		}
	}
}

// TestDiffHelpTreesOneLinePerFlag: DiffHelpTrees reports each flag
// difference on its own line, named by command and flag, from the parsed
// blocks (CompareFlagEntries), never as a raw block.
func TestDiffHelpTreesOneLinePerFlag(t *testing.T) {
	const base = "bd-1.5.1"
	live := mutatedInventory(t, base, func(c map[string]*InventoryCommand, _ *Inventory) {
		localFlag(t, c["list"], "limit").Default = "100"
		localFlag(t, c["ready"], "sort").Shorthand = ""
		show := c["show"]
		show.Local = slices.DeleteFunc(show.Local, func(f InventoryFlag) bool { return f.Name == "thread" })
		c["list"].Local = append(c["list"].Local, InventoryFlag{Name: "zz-new", Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "a new flag"})
		localFlag(t, c["close"], "reason").Usage = "a reworded usage"
	}).HelpTree()
	d := DiffHelpTrees(InventoryByName(base).HelpTree(), live, -1)
	want := []string{
		`"close": flag help text differs (usage or padding only)`,
		`"list": --limit default 50 → 100`,
		`"list": adds --zz-new`,
		`"ready": --sort shorthand or value changed: "-s, --sort string" → "--sort string"`,
		`"show": --thread is missing`,
	}
	if !slices.Equal(d, want) {
		t.Errorf("diffs =\n  %s\nwant\n  %s", strings.Join(d, "\n  "), strings.Join(want, "\n  "))
	}
	assertOneLineDiffs(t, d)
}

// TestDiffHelpTreesReportsGlobalFlags: a binary whose inherited (global)
// flags differ — a new persistent flag on the root — matches no inventory,
// and every command reports it as one global-flag line.
func TestDiffHelpTreesReportsGlobalFlags(t *testing.T) {
	pinned := InventoryByName("bd-1.3.2").HelpTree()
	live := mutatedInventory(t, "bd-1.3.2", func(c map[string]*InventoryCommand, _ *Inventory) {
		c[""].Persistent = append(c[""].Persistent, InventoryFlag{Name: "sneaky", Type: "string", Usage: "a new persistent flag"})
	}).HelpTree()
	d := DiffHelpTrees(pinned, live, -1)
	if !slices.Contains(d, `"list": adds global --sneaky`) || !slices.Contains(d, `bd: adds --sneaky`) {
		t.Fatalf("diffs = %v, want the root's new flag and list's new global flag", d)
	}
	for _, line := range d {
		if !strings.HasSuffix(line, "adds global --sneaky") && line != `bd: adds --sneaky` {
			t.Errorf("unexpected difference %q", line)
		}
	}
	assertOneLineDiffs(t, d)
	if inv, _ := MatchHelpTree(live); inv != nil {
		t.Fatalf("a tree with an extra global flag matched %s", inv.Name)
	}
	if got := DiffHelpTrees(pinned, live, 3); len(got) != 3 {
		t.Errorf("limit 3 gave %d differences", len(got))
	}
}

// TestDiffHelpTreesOneLinePerCommandChange: commands, subcommands and
// aliases each give one line per difference.
func TestDiffHelpTreesOneLinePerCommandChange(t *testing.T) {
	pinned := InventoryByName("bd-1.5.1").HelpTree()
	live := cloneHelpTree(pinned)
	delete(live, "graph")
	root := live[""]
	root.Subcommands = append(slices.DeleteFunc(slices.Clone(root.Subcommands), func(s string) bool { return s == "graph" }), "zz-new")
	live[""] = root
	live["zz-new"] = HelpView{}
	comments := live["comments"]
	comments.Subcommands = append(slices.Clone(comments.Subcommands), "foo")
	live["comments"] = comments
	list := live["list"]
	list.Aliases = append(slices.Clone(list.Aliases), "zz-ls")
	live["list"] = list
	show := live["show"]
	if len(show.Aliases) == 0 {
		t.Fatal("the bd-1.5.1 show command has no alias to drop")
	}
	dropped := show.Aliases[0]
	show.Aliases = show.Aliases[1:]
	live["show"] = show

	d := DiffHelpTrees(pinned, live, -1)
	for _, want := range []string{
		`bd: lacks subcommand "graph"`,
		`bd: adds subcommand "zz-new"`,
		`"graph": command is missing`,
		`"comments": adds subcommand "foo"`,
		`"list": adds alias "zz-ls"`,
		`"show": lacks alias "` + dropped + `"`,
		`"zz-new": command the pinned build does not have`,
	} {
		if !slices.Contains(d, want) {
			t.Errorf("diffs lack %q:\n  %s", want, strings.Join(d, "\n  "))
		}
	}
	assertOneLineDiffs(t, d)
}

// TestDiffHelpTreesNeverEmbedsAnUnreadableBlock: a live flag block gc cannot
// parse is reported as one line, not printed.
func TestDiffHelpTreesNeverEmbedsAnUnreadableBlock(t *testing.T) {
	pinned := InventoryByName("bd-1.5.1").HelpTree()
	live := cloneHelpTree(pinned)
	v := live["list"]
	v.Flags += "\n      --misaligned string   a flag whose text is not at the block's column"
	live["list"] = v
	d := DiffHelpTrees(pinned, live, -1)
	if !slices.Equal(d, []string{`"list": flags differ (gc cannot read the binary's flag block)`}) {
		t.Fatalf("diffs = %q", d)
	}
}

// TestDiffHelpTreesRefusesADuplicatedListing: a live listing that names a
// command or alias twice (ParseHelp sorts but keeps duplicates) differs from
// the pinned listing and matches no inventory (fail closed).
func TestDiffHelpTreesRefusesADuplicatedListing(t *testing.T) {
	pinned := InventoryByName("bd-1.5.1").HelpTree()
	for _, tc := range []struct {
		name, want string
		mutate     func(HelpTree)
	}{
		{"root command", `bd: lists subcommand "show" 2 times; the pinned build lists it 1`, func(l HelpTree) {
			r := l[""]
			r.Subcommands = slices.Sorted(slices.Values(append(slices.Clone(r.Subcommands), "show")))
			l[""] = r
		}},
		{"child command", `"comments": lists subcommand "add" 2 times; the pinned build lists it 1`, func(l HelpTree) {
			c := l["comments"]
			c.Subcommands = slices.Sorted(slices.Values(append(slices.Clone(c.Subcommands), "add")))
			l["comments"] = c
		}},
		{"alias", "", func(l HelpTree) {
			s := l["show"]
			s.Aliases = slices.Sorted(slices.Values(append(slices.Clone(s.Aliases), s.Aliases[0])))
			l["show"] = s
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := cloneHelpTree(pinned)
			tc.mutate(live)
			want := tc.want
			if want == "" {
				want = fmt.Sprintf(`"show": lists alias %q 2 times; the pinned build lists it 1`, pinned["show"].Aliases[0])
			}
			if d := DiffHelpTrees(pinned, live, -1); !slices.Equal(d, []string{want}) {
				t.Errorf("diffs = %q, want [%q]", d, want)
			}
			if inv, _ := MatchHelpTree(live); inv != nil {
				t.Errorf("a duplicated listing matched %s", inv.Name)
			}
		})
	}
	reordered := cloneHelpTree(pinned)
	r := reordered[""]
	subs := slices.Clone(r.Subcommands)
	subs[0], subs[1] = subs[1], subs[0]
	r.Subcommands = subs
	reordered[""] = r
	if d := DiffHelpTrees(pinned, reordered, -1); !slices.Equal(d, []string{"bd: subcommand listing is in another order"}) {
		t.Errorf("reordered listing diffs = %q", d)
	}
}

// TestDiffHelpTreesQuotesHostileNames: every name and value a difference
// carries from bd's help is quoted, so no line breaks or control characters
// reach a message, whatever the binary prints.
func TestDiffHelpTreesQuotesHostileNames(t *testing.T) {
	pinned := HelpTree{
		"":     {Subcommands: []string{"list"}},
		"list": {Aliases: []string{"ls"}, Flags: "      --limit int   max (default 5)"},
	}
	live := HelpTree{
		"":                    {Subcommands: []string{"list", "x\n  -s, --sneaky"}},
		"list":                {Aliases: []string{"ls", "l\x1b[1m"}, Flags: "      --limit int   max (default 5\x1b[31m)"},
		"x\n      --injected": {},
	}
	d := DiffHelpTrees(pinned, live, -1)
	if len(d) < 4 {
		t.Fatalf("diffs = %q, want one per hostile difference", d)
	}
	for _, line := range d {
		if strings.ContainsAny(line, "\n\r\x1b") {
			t.Errorf("difference carries a raw control character: %q", line)
		}
	}
	assertOneLineDiffs(t, d)
}
