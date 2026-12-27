package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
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
		msg, refused := bdQualifiedOperandRefusal(argv, false, inv)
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
		// bd's update has no --reason: bd rejects the argv while parsing
		// flags, before planQualified reads any operand.
		{"update", "gc-1", "--reason", "//not-an-operand"},
		{"update", "gc-1", "--title", "//not-an-operand"},
		{"update", "gc-1", "--title=//not-an-operand"},
		{"close", "gc-1", "--reason", "//not-an-operand"},
		{"done", "gc-1", "--reason", "//not-an-operand"},
		{"show", "gc//1"},
		{"comments", "add", "gc-1", "//literal text"},
		{"create", "--title", "//x"},
		{"bdp", "list", "//x"},
	} {
		if msg, refused := bdQualifiedOperandRefusal(argv, false, inv); refused {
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
	if _, refused := bdQualifiedOperandRefusal([]string{"show", "gc-1"}, false, inv); refused || calls != 0 {
		t.Fatalf("show gc-1: refused=%v, inventory calls=%d; want forwarded with no lookup", refused, calls)
	}
	if _, refused := bdQualifiedOperandRefusal([]string{"show", "//work/x"}, false, inv); !refused || calls != 1 {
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
			msg, refused := bdQualifiedOperandRefusal(argv, false, inv)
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
			if msg, refused := bdQualifiedOperandRefusal(argv, false, inv); refused {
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
		if msg, refused := bdQualifiedOperandRefusal(argv, true, inv); !refused || msg != bdQualifiedOperandRefusalMsg {
			t.Errorf("split: gc bd %s = (%q, %v); want the qualified-operand refusal", strings.Join(argv, " "), msg, refused)
		}
		if res := resolveBdSplitCommand(pinned, argv, "/scope"); res.refusal != bdQualifiedOperandRefusalMsg {
			t.Errorf("split gate: gc bd %s refusal = %q; want the qualified-operand refusal", strings.Join(argv, " "), res.refusal)
		}
		// Single-store cities refuse only bd's qualified verbs.
		if _, refused := bdQualifiedOperandRefusal(argv, false, inv); refused {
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
		if msg, refused := bdQualifiedOperandRefusal(argv, true, inv); refused {
			t.Errorf("split: gc bd %s was refused: %q; want it forwarded", strings.Join(argv, " "), msg)
		}
		if res := resolveBdSplitCommand(pinned, argv, "/scope"); res.refusal == bdQualifiedOperandRefusalMsg {
			t.Errorf("split gate: gc bd %s got the qualified-operand refusal; want it forwarded to its judge", strings.Join(argv, " "))
		}
	}
}
