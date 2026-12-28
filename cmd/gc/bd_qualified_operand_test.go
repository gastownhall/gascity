package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// bdQualifiedRefused are argvs gc bd refuses on every city: a //NAME/ID
// operand of a qualified verb or alias, after -- too, and on the bdp verbs.
var bdQualifiedRefused = [][]string{
	{"show", "//work/x"},
	{"view", "//work/x"},
	{"update", "//work/x", "--status", "open"},
	{"close", "//work/x"},
	{"done", "--", "//work/x"},
	{"close", "gc-2", "//work/x"},
	{"delete", "//work/x", "--force"},
	{"delete", "--gc-allow-dangling-edges", "//work/x"},
	{"--actor", "bob", "show", "//work/x"},
	{"bdp", "get", "//work/x"},
	{"bdp", "show", "//work/x"},
	{"bdp", "revisions", "//work/x"},
	{"bdp", "put", "//work/x"},
	{"bdp", "update", "//work/x"},
	{"bdp", "patch", "//work/x"},
	{"bdp", "delete", "//work/x"},
	// argvs the inventory cannot parse: the conservative scan decides them,
	// because gc's own guards would read //work/x as an id first.
	{"close", "//work/x", "--reason"},
	{"close", "//work/x", "--force=maybe"},
	{"update", "//work/x", "--title"},
	{"delete", "//work/x", "--from-file"},
	{"delete", "//work/x", "--force=maybe"},
	{"show", "//work/x", "--bogus-flag"},
	{"--bogus", "show", "//work/x"},
	{"show", "--titel", "x", "//work/x"},
	{"nosuch", "show", "//work/x"},
	{"update", "gc-1", "--reason", "//not-an-operand"},
	{"bdp", "--output-mode", "json", "get", "//work/x"},
}

// bdRemoteFlagRefused are argvs that name another bd service with bd's root
// -R/--remote, in every spelling and position.
var bdRemoteFlagRefused = [][]string{
	{"-R", "prod", "list"},
	{"-Rprod", "list"},
	{"-R=prod", "list"},
	{"--remote", "prod", "list"},
	{"--remote=prod", "list"},
	{"-qR", "prod", "list"},
	{"-qRprod", "list"},
	{"-vR=prod", "list"},
	{"--actor", "bob", "-R", "prod", "list"},
	{"list", "-R", "prod"},
	{"list", "--remote=prod"},
	{"show", "gc-1", "-Rprod"},
	{"update", "gc-1", "--status", "open", "--remote", "prod"},
}

// bdRemoteFlagForwarded keep a command's own --remote, and -R after --.
var bdRemoteFlagForwarded = [][]string{
	{"dolt", "push", "--remote", "origin"},
	{"dolt", "pull", "--remote=origin"},
	{"list"},
	{"comments", "add", "gc-1", "--", "-R"},
}

func inventoryOf(t *testing.T, name string) func() (*bdflags.Inventory, error) {
	t.Helper()
	inv := bdflags.InventoryByName(name)
	if inv == nil {
		t.Fatalf("no %s inventory is pinned", name)
	}
	return func() (*bdflags.Inventory, error) { return inv, nil }
}

// TestBdQualifiedOperandRefusalWithInventory resolves argv against the bd
// 1.5.0 inventory: only a positional operand of a qualified path counts, so
// a flag value that starts with // is never refused.
func TestBdQualifiedOperandRefusalWithInventory(t *testing.T) {
	inv := inventoryOf(t, "bd-1.5.0")
	for _, argv := range bdQualifiedRefused {
		msg, refused := bdOtherServiceRefusal(argv, false, inv)
		if !refused {
			t.Errorf("gc bd %s was not refused; want the qualified-operand refusal", strings.Join(argv, " "))
			continue
		}
		if msg != bdQualifiedOperandRefusalMsg {
			t.Errorf("gc bd %s refusal = %q, want %q", strings.Join(argv, " "), msg, bdQualifiedOperandRefusalMsg)
		}
	}
	for _, argv := range [][]string{
		{"show", "gc-1"},
		{"list"},
		{"list", "--title", "//x"},
		{"update", "gc-1", "--title", "//not-an-operand"},
		{"update", "gc-1", "--title=//not-an-operand"},
		{"close", "gc-1", "--reason", "//not-an-operand"},
		{"done", "gc-1", "--reason", "//not-an-operand"},
		{"show", "gc//1"},
		{"comments", "add", "gc-1", "//literal text"},
		{"create", "--title", "//x"},
		{"bdp", "list", "//x"},
	} {
		if msg, refused := bdOtherServiceRefusal(argv, false, inv); refused {
			t.Errorf("gc bd %s was refused: %q; want it forwarded", strings.Join(argv, " "), msg)
		}
	}
}

// TestBdQualifiedOperandRefusalConsultsInventoryOnlyForSlashSlash keeps the
// inventory lookup (which can walk bd's help tree) off every argv with no //
// argument.
func TestBdQualifiedOperandRefusalConsultsInventoryOnlyForSlashSlash(t *testing.T) {
	calls := 0
	inv := func() (*bdflags.Inventory, error) {
		calls++
		return bdflags.InventoryByName("bd-1.5.0"), nil
	}
	if _, refused := bdOtherServiceRefusal([]string{"show", "gc-1"}, false, inv); refused || calls != 0 {
		t.Fatalf("show gc-1: refused=%v, inventory calls=%d; want forwarded with no lookup", refused, calls)
	}
	if _, refused := bdOtherServiceRefusal([]string{"show", "//work/x"}, false, inv); !refused || calls != 1 {
		t.Fatalf("show //work/x: refused=%v, inventory calls=%d; want refused after one lookup", refused, calls)
	}
}

// TestBdQualifiedOperandRefusalFallback covers a bd no pinned inventory
// matches: the conservative argv scan refuses any // argument after a
// qualified verb or alias, flag values included.
func TestBdQualifiedOperandRefusalFallback(t *testing.T) {
	for name, inv := range map[string]func() (*bdflags.Inventory, error){
		"uninventoried":  func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
		"resolver error": func() (*bdflags.Inventory, error) { return nil, errors.New("no bd") },
		"nil inventory":  func() (*bdflags.Inventory, error) { return nil, nil },
		"no resolver":    nil,
	} {
		for _, argv := range append(append([][]string{}, bdQualifiedRefused...),
			[]string{"close", "gc-1", "--reason", "//conservatively-refused"},
			[]string{"update", "gc-1", "--title", "//conservatively-refused"},
		) {
			msg, refused := bdOtherServiceRefusal(argv, false, inv)
			if !refused || msg != bdQualifiedOperandRefusalMsg {
				t.Errorf("%s: gc bd %s = (%q, %v); want the qualified-operand refusal", name, strings.Join(argv, " "), msg, refused)
			}
		}
		for _, argv := range [][]string{
			{"show", "gc-1"},
			{"update", "gc-1", "--status", "open"},
			{"list"},
			{"list", "--title", "//x"},
			{"comments", "add", "gc-1", "//literal text"},
			{"bdp", "list", "//x"},
			{"show", "gc//1"},
		} {
			if msg, refused := bdOtherServiceRefusal(argv, false, inv); refused {
				t.Errorf("%s: gc bd %s was refused: %q; want it forwarded", name, strings.Join(argv, " "), msg)
			}
		}
	}
}

// TestBdSplitIDOperandPathsCoverTheAllowlist holds every split-city
// allowlisted path to exactly one decision about its bead-id operands.
func TestBdSplitIDOperandPathsCoverTheAllowlist(t *testing.T) {
	none := map[string]bool{}
	for _, p := range bdSplitNoIDOperandPaths {
		if none[p] {
			t.Errorf("%q is listed twice in bdSplitNoIDOperandPaths", p)
		}
		none[p] = true
	}
	for p := range bdSplitAllowlist {
		_, ids := bdSplitIDOperandPaths[p]
		if ids == none[p] {
			t.Errorf("allowlisted path %q: in bdSplitIDOperandPaths=%v, in bdSplitNoIDOperandPaths=%v; want exactly one", p, ids, none[p])
		}
	}
	for p := range bdSplitIDOperandPaths {
		if _, ok := bdSplitAllowlist[p]; !ok {
			t.Errorf("bdSplitIDOperandPaths names %q, which is not allowlisted", p)
		}
	}
	for p := range none {
		if _, ok := bdSplitAllowlist[p]; !ok {
			t.Errorf("bdSplitNoIDOperandPaths names %q, which is not allowlisted", p)
		}
	}
}

// bdSplitIDOperandRefused are split-city argvs with a // operand in a bead-id
// position of an allowlisted command that is not one of bd's qualified verbs.
var bdSplitIDOperandRefused = [][]string{
	{"dep", "add", "tst-1", "//work/x"},
	{"dep", "add", "//work/x", "tst-1"},
	{"dep", "remove", "tst-1", "//work/x"},
	{"dep", "relate", "tst-1", "//work/x"},
	{"dep", "tree", "//work/x"},
	{"link", "tst-1", "//work/x"},
	{"label", "add", "//work/x", "triage"},
	{"label", "add", "tst-1", "//work/x", "triage"},
	{"label", "remove", "//work/x", "triage"},
	{"reopen", "//work/x"},
	{"reopen", "--", "//work/x"},
	{"assign", "//work/x", "bob"},
	{"children", "//work/x"},
	{"comments", "//work/x"},
	{"comments", "add", "//work/x", "text"},
	{"note", "//work/x", "text"},
	{"tag", "//work/x", "triage"},
	{"set-state", "//work/x", "phase=done"},
	{"defer", "//work/x"},
	{"heartbeat", "//work/x"},
	{"history", "//work/x"},
	{"mol", "burn", "//work/x"},
}

// TestBdSplitRefusesQualifiedIDOperands: on a split city a // operand in any
// bead-id position is refused, both early (bdQualifiedOperandRefusal) and by
// the split gate; free text, labels, names and flag values are not.
func TestBdSplitRefusesQualifiedIDOperands(t *testing.T) {
	inv := inventoryOf(t, "bd-1.5.0")
	pinned, _ := inv()
	for _, argv := range bdSplitIDOperandRefused {
		if msg, refused := bdOtherServiceRefusal(argv, true, inv); !refused || msg != bdQualifiedOperandRefusalMsg {
			t.Errorf("split: gc bd %s = (%q, %v); want the qualified-operand refusal", strings.Join(argv, " "), msg, refused)
		}
		if res := resolveBdSplitCommand(pinned, argv, "/scope"); res.refusal != bdQualifiedOperandRefusalMsg {
			t.Errorf("split gate: gc bd %s refusal = %q; want the qualified-operand refusal", strings.Join(argv, " "), res.refusal)
		}
		// Single-store cities refuse only bd's qualified verbs.
		if _, refused := bdOtherServiceRefusal(argv, false, inv); refused {
			t.Errorf("single-store: gc bd %s was refused; only bd's qualified verbs are", strings.Join(argv, " "))
		}
	}
	for _, argv := range [][]string{
		{"create", "//title"},
		{"q", "//title"},
		{"search", "//query"},
		{"comments", "add", "tst-1", "//literal text"},
		{"comment", "tst-1", "//literal text"},
		{"note", "tst-1", "//literal text"},
		{"label", "add", "tst-1", "//label"},
		{"tag", "tst-1", "//label"},
		{"assign", "tst-1", "//name"},
		{"set-state", "tst-1", "//phase=done"},
		{"update", "tst-1", "--title", "//x"},
		{"close", "tst-1", "--reason", "//x"},
		{"dep", "add", "tst-1", "tst-2"},
	} {
		if msg, refused := bdOtherServiceRefusal(argv, true, inv); refused {
			t.Errorf("split: gc bd %s was refused: %q; want it forwarded", strings.Join(argv, " "), msg)
		}
		if res := resolveBdSplitCommand(pinned, argv, "/scope"); res.refusal == bdQualifiedOperandRefusalMsg {
			t.Errorf("split gate: gc bd %s got the qualified-operand refusal; want it forwarded to its judge", strings.Join(argv, " "))
		}
	}
}

// TestBdOtherServiceRefusesTheRemoteFlag covers -R/--remote with the bd
// 1.5.0 inventory (the root persistent flag), with an older inventory that
// has no -R, and with no inventory at all.
func TestBdOtherServiceRefusesTheRemoteFlag(t *testing.T) {
	invs := map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inventoryOf(t, "bd-1.5.0"),
		"bd-1.3.2":     inventoryOf(t, "bd-1.3.2"),
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	}
	for name, inv := range invs {
		for _, split := range []bool{false, true} {
			for _, argv := range bdRemoteFlagRefused {
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); !refused || msg != bdRemoteFlagRefusalMsg {
					t.Errorf("%s split=%v: gc bd %s = (%q, %v); want the -R/--remote refusal", name, split, strings.Join(argv, " "), msg, refused)
				}
			}
			for _, argv := range bdRemoteFlagForwarded {
				// On a split city without a parse, any argument after -- that
				// starts with - is refused (TestBdSplitRefusesDashOperands).
				if split && name == "no inventory" && slices.Contains(argv, "--") {
					continue
				}
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); refused {
					t.Errorf("%s split=%v: gc bd %s was refused: %q; want it forwarded", name, split, strings.Join(argv, " "), msg)
				}
			}
		}
	}
	for _, argv := range [][]string{{"init", "--remote", "x"}, {"sync", "--remote=x"}} {
		for name, inv := range invs {
			if msg, refused := bdOtherServiceRefusal(argv, false, inv); refused {
				t.Errorf("%s: gc bd %s was refused: %q; it is the command's own --remote", name, strings.Join(argv, " "), msg)
			}
		}
	}
}

// TestBdOtherServiceRefusesNonIDValuesOfIDFlags: a value of an id-valued
// flag that starts with // or - is refused, with or without an inventory;
// an ordinary id, and a // value of any other flag, are not.
func TestBdOtherServiceRefusesNonIDValuesOfIDFlags(t *testing.T) {
	for name, inv := range map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inventoryOf(t, "bd-1.5.0"),
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	} {
		for _, argv := range [][]string{
			{"duplicate", "gc-1", "--of", "//work/x"},
			{"duplicate", "gc-1", "--of=//work/x"},
			{"supersede", "gc-1", "--with", "//work/x"},
			{"supersede", "gc-1", "--with=-x"},
			{"create", "--title", "t", "--parent", "//work/x"},
			{"update", "gc-1", "--parent=//work/x"},
			{"create", "--title", "t", "--blocks", "//work/x"},
			{"show", "--id", "//work/x"},
			{"show", "--id=//work/x"},
			{"show", "--id", "-x"},
		} {
			if msg, refused := bdOtherServiceRefusal(argv, false, inv); !refused || msg != bdQualifiedOperandRefusalMsg {
				t.Errorf("%s: gc bd %s = (%q, %v); want the qualified-operand refusal", name, strings.Join(argv, " "), msg, refused)
			}
		}
		for _, argv := range [][]string{
			{"duplicate", "gc-1", "--of", "gc-2"},
			{"create", "--title", "t", "--parent=gc-2"},
			{"show", "--id", "gc-1"},
			{"create", "--title", "//t", "--description", "-x"},
		} {
			if msg, refused := bdOtherServiceRefusal(argv, false, inv); refused {
				t.Errorf("%s: gc bd %s was refused: %q; want it forwarded", name, strings.Join(argv, " "), msg)
			}
		}
	}
}

// TestBdGuardReadNeverPassesANonLocalID: a judge read refuses, before running
// anything, a positional that bd would not read as a plain local id.
func TestBdGuardReadNeverPassesANonLocalID(t *testing.T) {
	// Only a recording fake bd is on PATH, so a regression fails fast.
	bin := t.TempDir()
	ran := filepath.Join(bin, "ran")
	if err := os.WriteFile(filepath.Join(bin, "bd"), []byte("#!/bin/sh\necho \"$*\" >> "+ran+"\n"), 0o755); err != nil { //nolint:gosec // test fixture must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	for _, args := range [][]string{
		{"dep", "list", "--direction=up", "--json", "//work/x"},
		{"dep", "list", "--json", "gc-1", "rig/x"},
		{"dep", "list", "--json", "gc-1@rev"},
		{"dep", "list", "--json", "--", "-x"},
	} {
		if _, bad := bdGuardReadArgsProblem(args); !bad {
			t.Errorf("bdGuardReadArgsProblem(%q) passed; want it refused", args)
		}
		_, err := bdGuardRead(t.TempDir(), &config.City{}, execStoreTarget{ScopeRoot: t.TempDir()}, args)
		if err == nil || !strings.Contains(err.Error(), "not a plain local id") {
			t.Errorf("bdGuardRead(%q) = %v; want the refusal before any run", args, err)
		}
	}
	if data, err := os.ReadFile(ran); err == nil {
		t.Errorf("bd ran:\n%s", data)
	}
	for _, args := range [][]string{
		{"dep", "list", "--direction=up", "--json", "gc-1", "gc-2"},
		{"list", "--parent=gc-1", "--limit", "0", "--json"},
	} {
		if arg, bad := bdGuardReadArgsProblem(args); bad {
			t.Errorf("bdGuardReadArgsProblem(%q) refused %q; want it passed", args, arg)
		}
	}
}

// TestExtractBdScopeFlagsStopsAtDoubleDash: after --, --city and --rig are
// bd operands, never gc's scope flags.
func TestExtractBdScopeFlagsStopsAtDoubleDash(t *testing.T) {
	prevCity, prevRig := cityFlag, rigFlag
	t.Cleanup(func() { cityFlag, rigFlag = prevCity, prevRig })
	cityFlag, rigFlag = "", ""
	city, rig, rest := extractBdScopeFlags([]string{"--city", "/c", "--rig", "fe", "close", "--reason", "r", "--json", "--", "gc-1", "--city=/other", "--rig=be", "--rig", "x"})
	if city != "/c" || rig != "fe" {
		t.Errorf("city, rig = %q, %q; want /c, fe", city, rig)
	}
	want := []string{"close", "--reason", "r", "--json", "--", "gc-1", "--city=/other", "--rig=be", "--rig", "x"}
	if strings.Join(rest, " ") != strings.Join(want, " ") {
		t.Errorf("rest = %q, want %q", rest, want)
	}
}

// TestIDsAfterDoubleDashStayLiteralInEveryPinnedBd resolves the argv
// shapes gc's pack scripts use (flags, then --, then ids) against every
// pinned inventory: each id is a positional, however it is spelled, and no
// root flag is set, because ids are passed after -- so bd never reads one as
// a flag.
func TestIDsAfterDoubleDashStayLiteralInEveryPinnedBd(t *testing.T) {
	ids := []string{"--db=/tmp/x", "-C/tmp/x", "-C", "--global", "--scope=x", "--remote=x", "-R", "gc-1"}
	for _, inv := range bdflags.Inventories() {
		for _, id := range ids {
			for _, tc := range []struct {
				argv []string
				ids  []string
			}{
				{[]string{"show", "--json", "--", id}, []string{id}},
				{[]string{"update", "--set-metadata", "k=v -- x", "--", id}, []string{id}},
				{[]string{"close", "--force", "--reason", "r", "--json", "--", id, "gc-2"}, []string{id, "gc-2"}},
				{[]string{"dep", "list", "--direction=up", "--type=blocks", "--json", "--", id}, []string{id}},
				{[]string{"dep", "remove", "--", "external:dep-1", id}, []string{"external:dep-1", id}},
				{[]string{"dep", "add", "--type=related", "--", "external:dep-1", id}, []string{"external:dep-1", id}},
			} {
				res, err := inv.Resolve(tc.argv)
				if err != nil {
					t.Errorf("%s: %q: %v", inv.Name, tc.argv, err)
					continue
				}
				if !slices.Equal(res.Positionals, tc.ids) {
					t.Errorf("%s: %q: positionals = %q, want %q", inv.Name, tc.argv, res.Positionals, tc.ids)
				}
				for _, root := range []string{"--db", "--directory", "--global", "--scope", "--remote", "--database"} {
					if _, set := res.Flags[root]; set {
						t.Errorf("%s: %q set %s", inv.Name, tc.argv, root)
					}
				}
			}
		}
	}
}

// bdStoreFlagForms are every spelling of each root store flag gc bd refuses,
// keyed by the flag's long name.
var bdStoreFlagForms = map[string][][]string{
	"directory": {{"-C", "/tmp/b"}, {"-C/tmp/b"}, {"-C=/tmp/b"}, {"--directory", "/tmp/b"}, {"--directory=/tmp/b"}, {"-qC", "/tmp/b"}},
	"db":        {{"--db", "/tmp/b.db"}, {"--db=/tmp/b.db"}},
	"database":  {{"--database", "b"}, {"--database=b"}},
	"scope":     {{"--scope", "b"}, {"--scope=b"}},
	"global":    {{"--global"}, {"--global=true"}},
	"remote":    {{"-R", "b"}, {"-Rb"}, {"-R=b"}, {"--remote", "b"}, {"--remote=b"}, {"-qR", "b"}},
}

func bdStoreFlagNamed(t *testing.T, long string) bdStoreFlag {
	t.Helper()
	for _, f := range bdStoreFlags {
		if f.long == long {
			return f
		}
	}
	t.Fatalf("no store flag %q", long)
	return bdStoreFlag{}
}

// TestBdOtherServiceRefusesEveryStoreFlag: each root store flag, in every
// spelling, before or after the verb, is refused with or without an
// inventory, on single-store and split cities; a command's own flag of the
// same name is kept, and nothing after -- is refused.
func TestBdOtherServiceRefusesEveryStoreFlag(t *testing.T) {
	invs := map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inventoryOf(t, "bd-1.5.0"),
		"bd-1.3.2":     inventoryOf(t, "bd-1.3.2"),
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	}
	for name, inv := range invs {
		for _, split := range []bool{false, true} {
			for long, forms := range bdStoreFlagForms {
				want := bdStoreFlagRefusalMsg(bdStoreFlagNamed(t, long))
				for _, form := range forms {
					for _, argv := range [][]string{
						append(slices.Clone(form), "list"),
						append([]string{"delete", "gc-1", "--force"}, form...),
						append(append([]string{"--actor", "bob"}, form...), "show", "gc-1"),
					} {
						if msg, refused := bdOtherServiceRefusal(argv, split, inv); !refused || msg != want {
							t.Errorf("%s split=%v: gc bd %s = (%q, %v); want %q", name, split, strings.Join(argv, " "), msg, refused, want)
						}
					}
				}
			}
			for _, argv := range [][]string{
				{"comments", "add", "gc-1", "--", "-C"},
				{"show", "--json", "--", "--db=/tmp/x"},
				{"show", "--json", "--", "--global"},
				{"list"},
			} {
				// A split city refuses a -led id after -- (MF7:
				// TestBdSplitRefusesDashOperands); a single-store city
				// forwards it to bd as a literal.
				if split && slices.Contains(argv, "--") {
					continue
				}
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); refused {
					t.Errorf("%s split=%v: gc bd %s was refused: %q; want it forwarded", name, split, strings.Join(argv, " "), msg)
				}
			}
		}
	}
	// A command's own flag of the same name keeps its meaning.
	for name, inv := range invs {
		for _, argv := range [][]string{
			{"setup", "--global"},
			{"db-proxy-child", "--database", "x"},
			{"dolt", "push", "--remote=origin"},
		} {
			if msg, refused := bdOtherServiceRefusal(argv, false, inv); refused {
				t.Errorf("%s: gc bd %s was refused: %q; it is the command's own flag", name, strings.Join(argv, " "), msg)
			}
		}
	}
	// bdp's own --scope names the BDP service bdp talks to: refused in every
	// form, on every city, with or without an inventory.
	scope := bdStoreFlagRefusalMsg(bdStoreFlagNamed(t, "scope"))
	for _, argv := range [][]string{
		{"bdp", "--scope", "https://bdp.example", "get", "x"},
		{"bdp", "get", "x", "--scope=https://bdp.example"},
		{"bdp", "list", "--scope=https://bdp.example"},
		{"--scope", "https://bdp.example", "bdp", "list"},
	} {
		for name, inv := range invs {
			for _, split := range []bool{false, true} {
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); !refused || msg != scope {
					t.Errorf("%s split=%v: gc bd %s = (%q, %v); want %q", name, split, strings.Join(argv, " "), msg, refused, scope)
				}
			}
		}
	}
}

// TestBdSplitRefusesDashOperands (MF7): on a split city an operand in a
// bead-id position that starts with - (it can only arrive after --) or // is
// refused before any judge reads it, with or without an inventory; a
// single-store city forwards it to bd after -- as a literal.
func TestBdSplitRefusesDashOperands(t *testing.T) {
	inv15 := inventoryOf(t, "bd-1.5.0")
	pinned, _ := inv15()
	invs := map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inv15,
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	}
	for _, bad := range []string{"-Rwork", "--db=/tmp/x", "-C/tmp/x", "--global"} {
		for _, argv := range [][]string{
			{"dep", "add", "tst-1", "--", bad},
			{"dep", "add", "--", "tst-1", bad},
			{"link", "tst-1", "--", bad},
			{"dep", "relate", "--", "tst-1", bad},
			{"mol", "burn", "--", bad},
			{"show", "--json", "--", bad},
		} {
			for name, inv := range invs {
				if msg, refused := bdOtherServiceRefusal(argv, true, inv); !refused || msg != bdQualifiedOperandRefusalMsg {
					t.Errorf("%s split: gc bd %s = (%q, %v); want the refusal", name, strings.Join(argv, " "), msg, refused)
				}
			}
			if res := resolveBdSplitCommand(pinned, argv, "/scope"); res.refusal != bdQualifiedOperandRefusalMsg {
				t.Errorf("split gate: gc bd %s refusal = %q; want the qualified-operand refusal", strings.Join(argv, " "), res.refusal)
			}
		}
	}
}

// TestBdOtherServiceRefusesConnectionVerbs: connect, disconnect and remote
// (every subcommand) are refused on every city, with or without an inventory.
func TestBdOtherServiceRefusesConnectionVerbs(t *testing.T) {
	for name, inv := range map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inventoryOf(t, "bd-1.5.0"),
		"bd-1.4.2":     inventoryOf(t, "bd-1.4.2"),
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	} {
		for _, split := range []bool{false, true} {
			for verb, argvs := range map[string][][]string{
				"connect":    {{"connect", "https://bd.example"}, {"--actor", "bob", "connect", "x"}, {"connect", "--help"}},
				"disconnect": {{"disconnect"}},
				"remote":     {{"remote", "list"}, {"remote", "add", "prod", "https://bd.example"}, {"remote", "login"}, {"-q", "remote", "default", "prod"}},
			} {
				for _, argv := range argvs {
					if msg, refused := bdOtherServiceRefusal(argv, split, inv); !refused || msg != bdConnectionVerbRefusalMsg(verb) {
						t.Errorf("%s split=%v: gc bd %s = (%q, %v); want the %s refusal", name, split, strings.Join(argv, " "), msg, refused, verb)
					}
				}
			}
			for _, argv := range [][]string{{"dolt", "remote", "list"}, {"list", "--title", "connect"}, {"comments", "add", "gc-1", "remote"}} {
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); refused {
					t.Errorf("%s split=%v: gc bd %s was refused: %q; want it forwarded", name, split, strings.Join(argv, " "), msg)
				}
			}
		}
	}
}

// bdIDFlagValueRefused are argvs whose id-valued flag holds a value, or a
// --deps entry, that is not a bead id.
var bdIDFlagValueRefused = [][]string{
	{"dep", "add", "demo-abc", "--blocked-by", "-Rwork"},
	{"dep", "add", "demo-abc", "--depends-on", "-Rwork"},
	{"dep", "add", "demo-abc", "--blocked-by", "//work/x"},
	{"create", "--title", "t", "--deps", "blocks:-Rwork"},
	{"create", "--title", "t", "--deps", "blocks://work/x"},
	{"create", "--title", "t", "--waits-for", "-Rwork"},
	{"create", "--title", "t", "--deps", "demo-1,blocks:--db=/tmp/x"},
	{"create", "--title", "t", "--deps=//work/x"},
	{"create", "--title", "t", "--event-target", "//work/x"},
	{"list", "--filter-parent=-C/tmp/x"},
	{"ready", "--mol", "//work/x"},
}

// TestBdOtherServiceRefusesNonIDValuesOfEveryIDFlag: every flag whose
// value names a bead is checked, --deps entry by entry, with or without an
// inventory, on single-store and split cities.
func TestBdOtherServiceRefusesNonIDValuesOfEveryIDFlag(t *testing.T) {
	for name, inv := range map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inventoryOf(t, "bd-1.5.0"),
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	} {
		for _, split := range []bool{false, true} {
			for _, argv := range bdIDFlagValueRefused {
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); !refused {
					t.Errorf("%s split=%v: gc bd %s was forwarded: %q; want it refused", name, split, strings.Join(argv, " "), msg)
				} else if name == "bd-1.5.0" && msg != bdQualifiedOperandRefusalMsg {
					t.Errorf("%s split=%v: gc bd %s refusal = %q; want the qualified-operand refusal", name, split, strings.Join(argv, " "), msg)
				}
			}
			for _, argv := range [][]string{
				{"dep", "add", "demo-abc", "--blocked-by", "demo-2"},
				{"create", "--title", "t", "--deps", "blocks:demo-2,demo-3"},
				{"create", "--title", "t", "--deps", "discovered-from:external:proj:cap"},
				{"create", "--title", "t", "--waits-for=demo-2"},
			} {
				if msg, refused := bdOtherServiceRefusal(argv, split, inv); refused {
					t.Errorf("%s split=%v: gc bd %s was refused: %q; want it forwarded", name, split, strings.Join(argv, " "), msg)
				}
			}
		}
	}
	// Every listed flag exists in some pinned inventory.
	declared := map[string]bool{}
	for _, inv := range bdflags.Inventories() {
		for _, c := range inv.Commands {
			for _, f := range append(slices.Clone(c.Local), c.Persistent...) {
				declared["--"+f.Name] = true
			}
		}
	}
	for _, f := range bdIDValueFlags {
		if !declared[f] {
			t.Errorf("bdIDValueFlags names %s, which no pinned bd declares", f)
		}
	}
}

// TestBdOtherServiceRefusesNonIDEntriesOfListValuedIDFlags: mol pour's
// --attach and the tracker syncs' --issues name beads, and a comma-separated
// value is checked entry by entry, so a non-ID entry after a comma is refused
// as well as a leading one, with or without an inventory.
func TestBdOtherServiceRefusesNonIDEntriesOfListValuedIDFlags(t *testing.T) {
	refused := [][]string{
		{"mol", "pour", "demo-proto", "--attach", "-x"},
		{"mol", "pour", "demo-proto", "--attach=//x"},
		{"mol", "pour", "demo-proto", "--attach", "demo-2,-x"},
		{"github", "sync", "--issues", "-x"},
		{"github", "sync", "--issues", "demo-1,-x"},
		{"github", "sync", "--issues=demo-1,//x"},
		{"jira", "sync", "--issues", "demo-1, -x"},
		{"list", "--id", "demo-1,//x"},
		{"duplicate", "demo-1", "--of=demo-2,-x"},
	}
	forwarded := [][]string{
		{"mol", "pour", "demo-proto", "--attach", "demo-2"},
		{"mol", "pour", "demo-proto", "--attach=demo-2,demo-3"},
		{"github", "sync", "--issues", "demo-1,demo-2"},
		{"list", "--id", "demo-1,demo-2"},
	}
	for name, inv := range map[string]func() (*bdflags.Inventory, error){
		"bd-1.5.0":     inventoryOf(t, "bd-1.5.0"),
		"no inventory": func() (*bdflags.Inventory, error) { return nil, errBdUninventoried },
	} {
		for _, split := range []bool{false, true} {
			for _, argv := range refused {
				msg, ok := bdOtherServiceRefusal(argv, split, inv)
				if !ok {
					t.Errorf("%s split=%v: gc bd %s was forwarded; want it refused",
						name, split, strings.Join(argv, " "))
				} else if msg != bdQualifiedOperandRefusalMsg {
					t.Errorf("%s split=%v: gc bd %s refusal = %q; want the qualified-operand refusal",
						name, split, strings.Join(argv, " "), msg)
				}
			}
			for _, argv := range forwarded {
				if msg, ok := bdOtherServiceRefusal(argv, split, inv); ok {
					t.Errorf("%s split=%v: gc bd %s was refused: %q; want it forwarded",
						name, split, strings.Join(argv, " "), msg)
				}
			}
		}
	}
	for _, tc := range []struct {
		flag, value string
		want        bool
	}{
		{"--issues", "demo-1,-x", true},
		{"--issues", "demo-1,//x", true},
		{"--issues", "demo-1, -x", true},
		{"--attach", "demo-2,-x", true},
		{"--issues", "demo-1,demo-2", false},
	} {
		if got := bdIDValueRefused(tc.flag, tc.value); got != tc.want {
			t.Errorf("bdIDValueRefused(%s, %q) = %v, want %v", tc.flag, tc.value, got, tc.want)
		}
	}
}
