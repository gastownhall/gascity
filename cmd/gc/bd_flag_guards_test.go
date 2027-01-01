package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// bdFlagGuardTestCity is a city with one configured rig, frontend.
var bdFlagGuardTestCity = &config.City{Rigs: []config.Rig{{Name: "frontend"}}}

// TestBdFlagGuardRefusalReadsFlagsBeforeTheVerb: the flag guards refuse a
// pre-verb flag value as they refuse it after the verb, with each pinned
// inventory and with none, and pass the canonical forms they passed before.
func TestBdFlagGuardRefusalReadsFlagsBeforeTheVerb(t *testing.T) {
	refused := [][]string{
		{"update", "gc-1", "--assignee", "cairn/"},
		{"--assignee", "cairn/", "update", "gc-1"},
		{"--assignee=cairn/", "update", "gc-1"},
		{"-a", "cairn/", "update", "gc-1"},
		{"-a=cairn/", "update", "gc-1"},
		{"-qacairn/", "update", "gc-1"},
		{"-qa=cairn/", "update", "gc-1"},
		{"update", "gc-1", "-qacairn/"},
		{"--actor", "bob", "-a", "/pm", "update", "gc-1"},
		{"-qd", "-h", "gc-2", "update", "gc-1", "--assignee", "cairn/"},
		{"--set-metadata", "gc.routed_to=nosuchrig/z", "update", "gc-1"},
		{"--set-metadata=gc.routed_to=nosuchrig/z", "update", "gc-1"},
		{"--set-metadata", "gc.routed_to=nosuchrig/z", "--json", "update", "gc-1"},
		{"--metadata", `{"gc.routed_to":"nosuchrig/z"}`, "create", "t"},
		{"--metadata", `{"gc.routed_to":"nosuchrig/z"}`, "new", "t"},
	}
	accepted := [][]string{
		{"update", "gc-1", "--assignee", "frontend/polecat"},
		{"--assignee", "frontend/polecat", "update", "gc-1"},
		{"--assignee", "", "update", "gc-1"},
		{"--set-metadata", "gc.routed_to=frontend/z", "update", "gc-1"},
		{"update", "gc-1", "-assignee", "gc-2"}, // -a set to "ssignee"
		{"--assignee", "cairn/", "list"},
		{"-a", "cairn/", "ready"},
		{"--set-metadata", "gc.routed_to=nosuchrig/z", "show", "gc-1"},
		{"update", "gc-1", "--", "--assignee", "cairn/"},
	}
	for _, name := range []string{"bd-1.5.1", "bd-1.4.2", "bd-1.4.0", ""} {
		var inventory func() (*bdflags.Inventory, error)
		if name != "" {
			inv := bdflags.InventoryByName(name)
			if inv == nil {
				t.Fatalf("no %s inventory is pinned", name)
			}
			inventory = func() (*bdflags.Inventory, error) { return inv, nil }
		}
		for _, argv := range refused {
			if _, got := bdFlagGuardRefusal(bdFlagGuardTestCity, t.TempDir(), argv, inventory); !got {
				t.Errorf("%s: %q was not refused", name, argv)
			}
		}
		for _, argv := range accepted {
			if msg, got := bdFlagGuardRefusal(bdFlagGuardTestCity, t.TempDir(), argv, inventory); got {
				t.Errorf("%s: %q was refused: %s", name, argv, msg)
			}
		}
	}
}

// TestBdFlagGuardReadingsReadAnUnknownFlagBothWays: without an inventory, a
// flag gc does not know is read as taking the next argument and as taking
// none, and the guards read both: in `--zz update close gc-1 --assignee
// cairn/` the first reading's command is close, the second's update.
func TestBdFlagGuardReadingsReadAnUnknownFlagBothWays(t *testing.T) {
	argv := []string{"--zz", "update", "close", "gc-1", "--assignee", "cairn/"}
	readings := bdFlagGuardReadings(argv, nil)
	if want := []string{"update", "--zz", "close", "gc-1", "--assignee", "cairn/"}; !slices.ContainsFunc(readings, func(r []string) bool { return slices.Equal(r, want) }) {
		t.Errorf("readings %q lack the reading %q", readings, want)
	}
	if _, refused := bdFlagGuardRefusal(bdFlagGuardTestCity, t.TempDir(), argv, nil); !refused {
		t.Errorf("%q was not refused without an inventory", argv)
	}
	// The other way round: the first reading is update.
	argv = []string{"--zz", "close", "update", "gc-1", "--assignee", "cairn/"}
	if _, refused := bdFlagGuardRefusal(bdFlagGuardTestCity, t.TempDir(), argv, nil); !refused {
		t.Errorf("%q was not refused without an inventory", argv)
	}
}

// TestBdFlagGuardReadingsTakeTheInventorysVerdict: with an inventory that
// parses the argv, its resolution decides which command runs and which flag
// values it gets; an argv it cannot parse is read gc's way.
func TestBdFlagGuardReadingsTakeTheInventorysVerdict(t *testing.T) {
	inv := bdflags.InventoryByName("bd-1.5.1")
	inventory := func() (*bdflags.Inventory, error) { return inv, nil }
	got := bdFlagGuardReadings([]string{"-qd", "-h", "k=v", "update", "gc-1", "-acairn/"}, inventory)
	want := [][]string{
		{"-qd", "-h", "k=v", "update", "gc-1", "-acairn/"},
		{"update", "--assignee=cairn/", "--", "k=v", "gc-1"},
	}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("readings = %q, want %q", got, want)
	}
	// bd prints help: only the argv itself is read.
	if got := bdFlagGuardReadings([]string{"--assignee", "cairn/", "update", "gc-1", "-h"}, inventory); len(got) != 1 {
		t.Errorf("help readings = %q, want the argv alone", got)
	}
	// An argv the inventory cannot parse falls back to gc's reading.
	if got := bdFlagGuardReadings([]string{"--no-such-flag", "update", "gc-1"}, inventory); len(got) < 2 {
		t.Errorf("unparsed readings = %q, want gc's fallback reading too", got)
	}
}

// TestBdReadShortFlagsReadsAsPflagDoes: a single-dash token is shorthand
// letters, as pflag's parse reads them.
func TestBdReadShortFlagsReadsAsPflagDoes(t *testing.T) {
	value, bools := bdSubcmdValueFlags("close"), bdSubcmdBoolFlags("close")
	for _, tc := range []struct {
		arg  string
		want []bdShortFlag
		ok   bool
	}{
		{"-reason", []bdShortFlag{{short: "-r", value: "eason"}}, true},
		{"-qreason", []bdShortFlag{{short: "-q", value: "true"}, {short: "-r", value: "eason"}}, true},
		{"-qr", []bdShortFlag{{short: "-q", value: "true"}, {short: "-r", valueNext: true}}, true},
		{"-qr=x", []bdShortFlag{{short: "-q", value: "true"}, {short: "-r", value: "x"}}, true},
		{"-hq", []bdShortFlag{{short: "-h", value: "true"}, {short: "-q", value: "true"}}, true},
		{"-qz", nil, false},
		{"--reason", nil, false},
		{"x", nil, false},
	} {
		got, ok := bdReadShortFlags(tc.arg, value, bools)
		if ok != tc.ok || !slices.Equal(got, tc.want) {
			t.Errorf("bdReadShortFlags(%q) = %v, %v; want %v, %v", tc.arg, got, ok, tc.want, tc.ok)
		}
	}
}

// TestBdWriteScansReadAShorthandClusterAsPflagDoes: -reason is -r with the
// value "eason", so the token after it is an operand; a cluster ending in a
// value letter is ambiguous; -qsclosed closes.
func TestBdWriteScansReadAShorthandClusterAsPflagDoes(t *testing.T) {
	for _, tc := range []struct {
		argv      []string
		ids       []string
		ambiguous bool
	}{
		{[]string{"close", "gc-1", "-reason", "gc-2"}, []string{"gc-1", "gc-2"}, false},
		{[]string{"done", "gc-1", "-reason", "gc-2"}, []string{"gc-1", "gc-2"}, false},
		{[]string{"close", "gc-1", "-qr=x", "gc-2"}, []string{"gc-1", "gc-2"}, false},
		{[]string{"close", "gc-1", "-qr", "x"}, nil, true},
		{[]string{"close", "gc-1", "-reasonz"}, []string{"gc-1"}, false},
		{[]string{"close", "gc-1", "-zq"}, nil, true},
		{[]string{"update", "gc-1", "-qsclosed"}, []string{"gc-1"}, false},
	} {
		ids, ok, ambiguous := bdMutationWriteIDs(tc.argv)
		if !ok || ambiguous != tc.ambiguous || !slices.Equal(ids, tc.ids) {
			t.Errorf("bdMutationWriteIDs(%q) = %q, %v, %v; want %q, true, %v", tc.argv, ids, ok, ambiguous, tc.ids, tc.ambiguous)
		}
	}
	for _, tc := range []struct {
		argv []string
		ids  []string
		ok   bool
	}{
		{[]string{"update", "gc-1", "-qsclosed"}, []string{"gc-1"}, true},
		{[]string{"update", "gc-1", "-s=closed"}, []string{"gc-1"}, true},
		{[]string{"update", "gc-1", "-qsopen"}, nil, false},
		{[]string{"done", "gc-1", "-reason", "gc-2"}, []string{"gc-1", "gc-2"}, true},
		{[]string{"done", "gc-1", "gc-2"}, []string{"gc-1"}, true},
	} {
		ids, ok := workRecordCloseTargets(tc.argv)
		if ok != tc.ok || !slices.Equal(ids, tc.ids) {
			t.Errorf("workRecordCloseTargets(%q) = %q, %v; want %q, %v", tc.argv, ids, ok, tc.ids, tc.ok)
		}
	}
}

// TestBdGuardArgvReadsTheWholeArgvOnAVerbMismatch: where gc's lookup rule
// places the verb elsewhere than the inventory does, the guard's argv is the
// inventory's command and the whole argv, so the verb's own scan reads it (or
// refuses what it cannot read).
func TestBdGuardArgvReadsTheWholeArgvOnAVerbMismatch(t *testing.T) {
	inv := bdflags.InventoryByName("bd-1.5.1")
	args := []string{"--json", "update", "gc-1"}
	got := bdGuardArgvResolved(args, inv, bdflags.Resolved{Path: "close"})
	if want := []string{"close", "--json", "update", "gc-1"}; !slices.Equal(got, want) {
		t.Fatalf("mismatch guard argv = %q, want %q", got, want)
	}
	if ids, ok, _ := bdMutationWriteIDs(got); !ok || !slices.Contains(ids, "gc-1") {
		t.Errorf("the write guard reads %q as ids %q, ok %v; want gc-1 read", got, ids, ok)
	}
	if got := bdGuardArgvResolved(args, inv, bdflags.Resolved{Path: "update"}); !slices.Equal(got, []string{"update", "gc-1"}) {
		t.Errorf("matching guard argv = %q", got)
	}
}

// TestBdGuardAliasUnionPrefersAGuardedTarget: where two pins map one alias to
// different commands, the guarded command wins, whichever pin comes first.
func TestBdGuardAliasUnionPrefersAGuardedTarget(t *testing.T) {
	mk := func(name, target string) *bdflags.Inventory {
		inv, err := bdflags.ParseInventory(name, []byte(`{"commands":[{"path":""},{"path":"`+target+`","aliases":["zz"]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}
	for _, guarded := range []string{"close", "update", "create"} {
		a, b := mk("a", "list"), mk("b", guarded)
		for _, order := range [][]*bdflags.Inventory{{a, b}, {b, a}} {
			if got := bdGuardAliasUnion(order)["zz"]; got != guarded {
				names := []string{order[0].Name, order[1].Name}
				t.Errorf("union over %s: zz = %q, want %q", strings.Join(names, ","), got, guarded)
			}
		}
	}
	if got := bdGuardAliasUnion([]*bdflags.Inventory{mk("a", "list")})["zz"]; got != "list" {
		t.Errorf("single pin: zz = %q, want list", got)
	}
}

// TestBdMetadataFileValueTokensReadsAValueBeforeTheVerb: bd's command parses a
// --metadata written before the verb as well as after it, so its @file value
// is the token the pin copies, in every spelling.
func TestBdMetadataFileValueTokensReadsAValueBeforeTheVerb(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want []int
	}{
		{[]string{"update", "gc-1", "--metadata", "@m.json"}, []int{3}},
		{[]string{"--metadata", "@m.json", "update", "gc-1"}, []int{1}},
		{[]string{"--metadata=@m.json", "update", "gc-1"}, []int{0}},
		{[]string{"-q", "--metadata", "@m.json", "update", "gc-1"}, []int{2}},
		{[]string{"--metadata", "@m.json", "new", "t"}, []int{1}},
		{[]string{"--metadata", "@m.json", "show", "gc-1"}, nil},
		{[]string{"update", "gc-1", "--", "--metadata", "@m.json"}, nil},
		// bd parses its flags with the command word removed, so -d, the last
		// letter of -qd, takes the token after the verb: bd reads no file.
		{[]string{"-qd", "create", "--metadata=@m.json", "t"}, nil},
		{[]string{"-qd", "update", "--metadata", "@m.json", "gc-1"}, nil},
	} {
		if got := bdMetadataFileValueTokens(tc.argv); !slices.Equal(got, tc.want) {
			t.Errorf("bdMetadataFileValueTokens(%q) = %v, want %v", tc.argv, got, tc.want)
		}
	}
}
