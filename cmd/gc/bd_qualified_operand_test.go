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

// TestStoredIDsAfterDoubleDashStayLiteralInEveryPinnedBd resolves the argv
// shapes gc's pack scripts use (flags, then --, then ids) against every
// pinned inventory: each id is a positional, however it is spelled, and no
// root flag is set, because ids are passed after -- so bd never reads one as
// a flag.
func TestStoredIDsAfterDoubleDashStayLiteralInEveryPinnedBd(t *testing.T) {
	stored := []string{"--db=/tmp/x", "-C/tmp/x", "-C", "--global", "--scope=x", "--remote=x", "-R", "gc-1"}
	for _, inv := range bdflags.Inventories() {
		for _, id := range stored {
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
