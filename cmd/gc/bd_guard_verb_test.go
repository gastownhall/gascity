package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/beads"
)

// TestBdGuardArgvResolvesAliasesAndLeadingGlobalFlags: the guard and the
// gate read an alias or a leading global flag as the canonical verb, with or
// without an inventory, and return nil for every other argv.
func TestBdGuardArgvResolvesAliasesAndLeadingGlobalFlags(t *testing.T) {
	for _, name := range []string{"bd-1.5.0", "bd-1.3.2", ""} {
		var inv *bdflags.Inventory
		if name != "" {
			if inv = bdflags.InventoryByName(name); inv == nil {
				t.Fatalf("no %s inventory is pinned", name)
			}
		}
		for _, tc := range []struct{ argv, want []string }{
			{[]string{"close", "gc-1"}, []string{"close", "gc-1"}},
			{[]string{"done", "gc-1"}, []string{"close", "gc-1"}},
			{[]string{"hb", "gc-1"}, []string{"heartbeat", "gc-1"}},
			{[]string{"--json", "update", "gc-1", "--status", "closed"}, []string{"update", "gc-1", "--status", "closed"}},
			{[]string{"--json", "close", "gc-1"}, []string{"close", "gc-1"}},
			{[]string{"-q", "close", "gc-1"}, []string{"close", "gc-1"}},
			{[]string{"--json", "done", "gc-1", "--reason", "r"}, []string{"close", "gc-1", "--reason", "r"}},
			{[]string{"--actor", "bob", "done", "--", "gc-1"}, []string{"close", "--", "gc-1"}},
			{[]string{"--actor=bob", "reopen", "gc-1"}, []string{"reopen", "gc-1"}},
			// Not a guarded verb: nil.
			{[]string{"--json", "show", "gc-1"}, nil},
			{[]string{"view", "gc-1"}, nil},
			{[]string{"--json", "list"}, nil},
			{[]string{"new", "--title", "t"}, nil},
		} {
			if got := bdGuardArgv(tc.argv, inv); !slices.Equal(got, tc.want) {
				t.Errorf("%q: bdGuardArgv(%q) = %q, want %q", name, tc.argv, got, tc.want)
			}
		}
	}
}

// TestBdGuardReadsAliasesAndLeadingFlagsAsTheCanonicalVerb: the write guard's
// id scan and the close gate's targets are the canonical verb's for an alias
// or a leading global flag.
func TestBdGuardReadsAliasesAndLeadingFlagsAsTheCanonicalVerb(t *testing.T) {
	for variant, canonical := range map[string][]string{
		"done gc-1":                          {"close", "gc-1"},
		"hb gc-1":                            {"heartbeat", "gc-1"},
		"--json update gc-1 --status closed": {"update", "gc-1", "--status", "closed"},
		"--json close gc-1 gc-2":             {"close", "gc-1", "gc-2"},
		"-q close gc-1":                      {"close", "gc-1"},
		"--json done gc-1":                   {"close", "gc-1"},
		"--actor bob done gc-1 --reason r":   {"close", "gc-1", "--reason", "r"},
		"--json update gc-1 --title t":       {"update", "gc-1", "--title", "t"},
		"--json reopen gc-1":                 {"reopen", "gc-1"},
		"--json delete gc-1 --force":         {"delete", "gc-1", "--force"},
	} {
		argv := strings.Fields(variant)
		gotIDs, gotOK, gotAmb := bdMutationWriteIDs(argv)
		wantIDs, wantOK, wantAmb := bdMutationWriteIDs(canonical)
		if !wantOK || !slices.Equal(gotIDs, wantIDs) || gotOK != wantOK || gotAmb != wantAmb {
			t.Errorf("bdMutationWriteIDs(%q) = (%q, %v, %v), want the canonical (%q, %v, %v)", argv, gotIDs, gotOK, gotAmb, wantIDs, wantOK, wantAmb)
		}
		gotTargets, gotClose := workRecordCloseTargets(argv)
		wantTargets, wantClose := workRecordCloseTargets(canonical)
		if gotClose != wantClose || !slices.Equal(gotTargets, wantTargets) {
			t.Errorf("workRecordCloseTargets(%q) = (%q, %v), want the canonical (%q, %v)", argv, gotTargets, gotClose, wantTargets, wantClose)
		}
	}
	for _, argv := range [][]string{{"--json", "show", "gc-1"}, {"view", "gc-1"}, {"--json", "list"}} {
		if _, ok, _ := bdMutationWriteIDs(argv); ok {
			t.Errorf("bdMutationWriteIDs(%q) reads a non-write as a write", argv)
		}
	}
}

// bdInventoryWithRootBool returns a copy of the bd-1.5.0-rc.3 inventory whose
// root declares one more persistent bool flag, --extra-bool, that gc's global
// flag tables do not know.
func bdInventoryWithRootBool(t *testing.T) *bdflags.Inventory {
	t.Helper()
	base := bdflags.InventoryByName("bd-1.5.0")
	if base == nil {
		t.Fatal("no bd-1.5.0 inventory is pinned")
	}
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := bdflags.ParseInventory("bd-extra-bool", data)
	if err != nil {
		t.Fatal(err)
	}
	root := inv.Command("")
	root.Persistent = append(root.Persistent, bdflags.InventoryFlag{Name: "extra-bool", Type: "bool", Default: "false", NoOptDefVal: "true"})
	return inv
}

// TestBdGuardArgvPlacesTheVerbBehindARootBoolTheInventoryDeclares: with an
// inventory, its own root flags place the verb; without one, a flag gc does
// not know keeps the argv on the guarded path, so the verb's scan refuses it.
func TestBdGuardArgvPlacesTheVerbBehindARootBoolTheInventoryDeclares(t *testing.T) {
	inv := bdInventoryWithRootBool(t)
	if got, want := bdGuardArgv([]string{"--extra-bool", "close", "gc-1"}, inv), []string{"close", "gc-1"}; !slices.Equal(got, want) {
		t.Errorf("with the inventory: %q, want %q", got, want)
	}
	got := bdGuardArgv([]string{"--extra-bool", "close", "gc-1"}, nil)
	if want := []string{"close", "--extra-bool", "gc-1"}; !slices.Equal(got, want) {
		t.Errorf("without the inventory: %q, want %q (the unknown flag kept)", got, want)
	}
	if _, ok, ambiguous := bdMutationWriteIDs(got); !ok || !ambiguous {
		t.Errorf("without the inventory the write guard must refuse %q as ambiguous: ok=%v ambiguous=%v", got, ok, ambiguous)
	}
}

// TestBdGuardArgvLeavesAReadBehindInlineGlobalFlags: a --flag=value or
// -f=value argument takes no further argument, so the word after it is the
// command.
func TestBdGuardArgvLeavesAReadBehindInlineGlobalFlags(t *testing.T) {
	for _, inv := range []*bdflags.Inventory{bdflags.InventoryByName("bd-1.5.0"), nil} {
		for _, argv := range [][]string{
			{"--actor=x", "show", "close"},
			{"--json=true", "show", "update"},
			{"-q=true", "list", "close"},
		} {
			if got := bdGuardArgv(argv, inv); got != nil {
				t.Errorf("bdGuardArgv(%q) = %q; it is a read", argv, got)
			}
		}
		if got, want := bdGuardArgv([]string{"--actor=x", "close", "gc-1"}, inv), []string{"close", "gc-1"}; !slices.Equal(got, want) {
			t.Errorf("bdGuardArgv(--actor=x close gc-1) = %q, want %q", got, want)
		}
	}
}

// TestBdGuardArgvReadsTheShapesBdRuns pins the shapes real bd (1.4.0, 1.4.2,
// 1.5.0-rc.3) runs as a guarded command, with each pinned inventory and with
// none: command flags before the verb, done's reason positional, empty
// arguments and all-bool shorthand clusters.
func TestBdGuardArgvReadsTheShapesBdRuns(t *testing.T) {
	invs := []*bdflags.Inventory{nil}
	invs = append(invs, bdflags.Inventories()...)
	for _, inv := range invs {
		name := "no inventory"
		if inv != nil {
			name = inv.Name
		}
		for _, tc := range []struct{ argv, want []string }{
			{[]string{"done", "X", "Y"}, []string{"close", "X"}},
			{[]string{"done", "X", "Y", "--reason", "r"}, []string{"close", "X", "Y", "--reason", "r"}},
			{[]string{"done", "X", "--json"}, []string{"close", "X", "--json"}},
			// The last positional is the reason even when it is empty.
			{[]string{"done", "X", "Y", ""}, []string{"close", "X", "Y"}},
			{[]string{"--force", "X", "done", "Y", ""}, []string{"close", "--force", "X", "Y"}},
			{[]string{"done", "X", "--", "Y", ""}, []string{"close", "X", "--", "Y"}},
			// An empty reason flag sets no reason: the last positional still is.
			{[]string{"done", "X", "Y", "--reason", ""}, []string{"close", "X", "--reason", ""}},
			{[]string{"done", "X", "Y", "--reason="}, []string{"close", "X", "--reason="}},
			{[]string{"-f", "X", "done", "Y"}, []string{"close", "-f", "X"}},
			{[]string{"--force", "X", "close", "Y"}, []string{"close", "--force", "X", "Y"}},
			{[]string{"--status", "closed", "update", "X"}, []string{"update", "--status", "closed", "X"}},
			{[]string{"-s", "closed", "update", "X"}, []string{"update", "-s", "closed", "X"}},
			{[]string{"--json", "--status=closed", "update", "X"}, []string{"update", "--status=closed", "X"}},
			{[]string{"-s=closed", "update", "X"}, []string{"update", "-s=closed", "X"}},
			{[]string{"", "update", "X", "--status", "closed"}, []string{"update", "X", "--status", "closed"}},
			{[]string{"", "reopen", "X"}, []string{"reopen", "X"}},
			{[]string{"-qv", "close", "X"}, []string{"close", "X"}},
			{[]string{"--reason", "r", "close", "X"}, []string{"close", "--reason", "r", "X"}},
			{[]string{"-r", "r", "done", "X"}, []string{"close", "-r", "r", "X"}},
			{[]string{"--json", "hb", "X"}, []string{"heartbeat", "X"}},
			{[]string{"--", "close", "X"}, nil},
		} {
			if got := bdGuardArgv(tc.argv, inv); !slices.Equal(got, tc.want) {
				t.Errorf("%s: bdGuardArgv(%q) = %q, want %q", name, tc.argv, got, tc.want)
			}
		}
		// cobra adds -h/--help only after the lookup, so a leading help flag
		// takes the next word (bd answers `unknown command "X"`), and an
		// inline --help=true prints the help: bd runs no close either way,
		// and the guard reads none.
		for _, argv := range [][]string{{"--help", "close", "X"}, {"-h", "done", "X"}, {"--help=true", "close", "X"}, {"-h", "close", "X"}} {
			if got := bdGuardArgv(argv, inv); got != nil {
				t.Errorf("%s: bdGuardArgv(%q) = %q; bd runs no close", name, argv, got)
			}
		}
		// -V/--version are root flags bd defines itself: present at lookup.
		if got, want := bdGuardArgv([]string{"-V", "close", "X"}, inv), []string{"close", "X"}; !slices.Equal(got, want) {
			t.Errorf("%s: bdGuardArgv(-V close X) = %q, want %q", name, got, want)
		}
	}
}

// TestBdGuardArgvTakesTheInventorysVerdict: when the inventory parses argv,
// its verdict decides, even where gc's own reading would read a close: here
// the inventory's root value flag --extra-val takes "close" as its value and
// bd runs show.
func TestBdGuardArgvTakesTheInventorysVerdict(t *testing.T) {
	base := bdflags.InventoryByName("bd-1.5.0")
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := bdflags.ParseInventory("bd-extra-val", data)
	if err != nil {
		t.Fatal(err)
	}
	root := inv.Command("")
	root.Persistent = append(root.Persistent, bdflags.InventoryFlag{Name: "extra-val", Type: "string"})
	argv := []string{"--extra-val", "close", "show", "X"}
	if res, err := inv.Resolve(argv); err != nil || res.Path != "show" {
		t.Fatalf("the inventory resolves %q to %q (%v); want show", argv, res.Path, err)
	}
	if got := bdGuardArgv(argv, inv); got != nil {
		t.Errorf("with the inventory: bdGuardArgv(%q) = %q; bd runs show", argv, got)
	}
	if got := bdGuardArgv(argv, nil); got == nil {
		t.Errorf("without the inventory: bdGuardArgv(%q) = nil; gc's reading cannot rule the close out, so it keeps the guarded path", argv)
	}
}

// TestBdGuardArgvReadsWhatEveryPinnedBuildRuns: for every pinned inventory,
// an argv its tree resolves to a guarded command reaches the write guard,
// with and without that inventory, naming every operand bd acts on.
func TestBdGuardArgvReadsWhatEveryPinnedBuildRuns(t *testing.T) {
	prefixes := [][]string{{}, {"--json"}, {"-q"}, {"-qv"}, {"--actor", "x"}, {"--actor=x"}, {""}, {"--status", "closed"}, {"-s", "closed"}, {"--force", "P"}, {"-f", "P"}, {"--reason", "r"}, {"-r", "r"}, {"--sandbox"}}
	verbs := []string{"close", "done", "update", "reopen", "delete", "heartbeat", "hb"}
	suffixes := [][]string{{"A"}, {"A", "B"}, {"A", "--reason", "r"}, {"A", "--status", "closed"}, {"--", "A"}, {"A", "--json"}, {"A", "--force"}}
	checked := 0
	for _, inv := range bdflags.Inventories() {
		for _, pre := range prefixes {
			for _, verb := range verbs {
				for _, suf := range suffixes {
					argv := append(append(slices.Clone(pre), verb), suf...)
					res, err := inv.Resolve(argv)
					if err != nil || !bdGuardVerbs[res.Path] || res.Help {
						continue
					}
					want := slices.DeleteFunc(slices.Clone(res.Positionals), func(s string) bool { return s == "" })
					if verb == "done" && len(want) >= 2 && !bdArgvHasCloseReason(res) {
						want = want[:len(want)-1]
					}
					for _, useInv := range []*bdflags.Inventory{inv, nil} {
						guard := bdGuardArgv(argv, useInv)
						if guard == nil || guard[0] != res.Path {
							t.Errorf("%s (inventory %v): %q runs bd %s; the guard reads %q", inv.Name, useInv != nil, argv, res.Path, guard)
							continue
						}
						ids, ok, ambiguous := bdMutationWriteIDs(guard)
						if !ok {
							t.Errorf("%s (inventory %v): %q: the write guard does not read %q", inv.Name, useInv != nil, argv, guard)
							continue
						}
						if ambiguous {
							continue // refused: fails closed
						}
						for _, id := range want {
							if !slices.Contains(ids, id) {
								t.Errorf("%s (inventory %v): %q: bd acts on %q; the guard reads %q", inv.Name, useInv != nil, argv, want, ids)
								break
							}
						}
						checked++
					}
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no argv was checked")
	}
}

// bdArgvHasCloseReason reports whether a resolved close sets any reason flag
// to a non-empty value.
func bdArgvHasCloseReason(res bdflags.Resolved) bool {
	for _, f := range []string{"--reason", "--reason-file", "--resolution", "--message", "--comment"} {
		for _, v := range res.Flags[f] {
			if v != "" {
				return true
			}
		}
	}
	return false
}

// TestBdGuardOwnClaimCloseReadsTheDoneReason: a session closing its own
// claim with `done <id> <reason>` closes under the claim's identity, as the
// canonical `close <id> --reason <reason>` does.
func TestBdGuardOwnClaimCloseReadsTheDoneReason(t *testing.T) {
	targets := map[string]beads.Bead{"gc-1": {ID: "gc-1", Assignee: "sess-1"}}
	getenv := func(k string) string {
		if k == "GC_SESSION_ID" {
			return "sess-1"
		}
		return ""
	}
	for _, argv := range [][]string{{"close", "gc-1", "--reason", "finished"}, {"done", "gc-1", "finished"}, {"--json", "done", "gc-1", "finished"}} {
		if got := closeActorForOwnClaim(argv, targets, getenv, "worker"); got != "sess-1" {
			t.Errorf("closeActorForOwnClaim(%q) = %q, want the claim identity sess-1", argv, got)
		}
	}
}

// TestBdGlobalFlagTablesMatchEveryPinnedRoot: gc's global flag tables, which
// bdGuardArgv reads an argv with when no inventory decides, classify every
// root flag of every pinned bd as that build does.
func TestBdGlobalFlagTablesMatchEveryPinnedRoot(t *testing.T) {
	bools, values := bdflags.GlobalBoolFlags(), bdflags.GlobalValueFlags()
	seen := map[string]bool{}
	for _, inv := range bdflags.Inventories() {
		root := inv.Command("")
		for _, f := range append(slices.Clone(root.Local), root.Persistent...) {
			names := []string{"--" + f.Name}
			if f.Shorthand != "" {
				names = append(names, "-"+f.Shorthand)
			}
			for _, n := range names {
				seen[n] = true
				if f.TakesValue() && !values[n] {
					t.Errorf("%s: root flag %s takes a value; gc's tables do not say so (bool=%v)", inv.Name, n, bools[n])
				}
				if !f.TakesValue() && !bools[n] {
					t.Errorf("%s: root flag %s is a bool; gc's tables do not say so (value=%v)", inv.Name, n, values[n])
				}
			}
		}
	}
	for n := range bools {
		if !seen[n] {
			t.Errorf("gc's bool table names %s, which no pinned root declares", n)
		}
	}
	for n := range values {
		if !seen[n] {
			t.Errorf("gc's value table names %s, which no pinned root declares", n)
		}
	}
}

// TestBdGuardArgvKeepsAFlagsValueBeforeTheVerb: an argument cobra's lookup
// reads as the value of a command flag written before the verb stays that
// flag's value, whatever it looks like (empty, or spelled as a root flag), so
// the operand after the verb is still read. Real bd 1.4.0, 1.4.2 and
// 1.5.0-rc.3 run each of these as a close of X.
func TestBdGuardArgvKeepsAFlagsValueBeforeTheVerb(t *testing.T) {
	for _, argv := range [][]string{
		{"--reason", "", "close", "X"},
		{"--reason", "--json", "close", "X"},
		{"--reason", "--help", "close", "X"},
		{"-r", "-q", "done", "X"},
		{"--reason", "--help=true", "close", "X"},
		{"--reason", "-qv", "close", "X"},
		{"--title", "--json", "update", "X", "--status", "closed"},
	} {
		for _, inv := range []*bdflags.Inventory{bdflags.InventoryByName("bd-1.5.0"), nil} {
			g := bdGuardArgsFor(argv, func() (*bdflags.Inventory, error) { return inv, nil })
			if ids, ok, ambiguous := bdMutationWriteIDs(g); !ok || ambiguous || !slices.Equal(ids, []string{"X"}) {
				t.Errorf("inventory %v: %q: the write guard reads (%q, ok=%v, ambiguous=%v) from %q, want X", inv != nil, argv, ids, ok, ambiguous, g)
			}
			if targets, closes := workRecordCloseTargets(g); !closes || !slices.Equal(targets, []string{"X"}) {
				t.Errorf("inventory %v: %q: the close gate reads (%q, %v) from %q, want a close of X", inv != nil, argv, targets, closes, g)
			}
		}
	}
}
