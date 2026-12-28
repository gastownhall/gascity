package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// TestBdGuardArgvResolvesAliasesAndLeadingGlobalFlags: the guard and the
// gate read an alias or a leading global flag as the canonical verb, with or
// without an inventory, and leave every other argv as it is.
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
			// Not a guarded verb: unchanged.
			{[]string{"--json", "show", "gc-1"}, []string{"--json", "show", "gc-1"}},
			{[]string{"view", "gc-1"}, []string{"view", "gc-1"}},
			{[]string{"--json", "list"}, []string{"--json", "list"}},
			{[]string{"new", "--title", "t"}, []string{"new", "--title", "t"}},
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
