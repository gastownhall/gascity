//go:build !windows

package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// bdGuardRun is what one doBd run decided: its exit, stderr, and the bd
// reads it made before (or instead of) running the write itself.
type bdGuardRun struct {
	code   int
	stderr string
	reads  []string
	ran    bool
}

var bdGuardArgvLine = regexp.MustCompile(`(?m)^argv=(.*)$`)

func runBdGuardCase(t *testing.T, opts bdParityOpts, inv *bdflags.Inventory, enforce bool, argv []string) bdGuardRun {
	t.Helper()
	c := newBdParityCity(t, opts)
	prev := bdSplitInventoryResolver
	t.Cleanup(func() { bdSplitInventoryResolver = prev })
	bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (bdSplitAdmission, error) {
		if inv == nil {
			return bdSplitAdmission{}, errBdUninventoried
		}
		return bdExactAdmission(inv), nil
	}
	if enforce {
		t.Setenv("GC_WORK_RECORD_ENFORCE", "1")
	}
	var stdout, stderr bytes.Buffer
	run := bdGuardRun{code: doBd(argv, &stdout, &stderr), stderr: stderr.String()}
	want := strings.Join(argv, " ")
	for _, m := range bdGuardArgvLine.FindAllStringSubmatch(readBdParityLog(t, c.scratch), -1) {
		if m[1] == want {
			run.ran = true
			continue
		}
		run.reads = append(run.reads, m[1])
	}
	return run
}

// TestGcBdWriteGuardAndCloseGateReadAliasesAsTheCanonicalVerb: on a
// single-store and a split city, with the bd 1.5.0 inventory and with none,
// an alias (done, hb) or a leading global flag (--json, -q, --actor) reaches
// gc bd's exact-ID write guard and its work-record close gate exactly as the
// canonical verb does: the same reads, the same exit and stderr, and bd runs
// the write only when it runs the canonical one.
func TestGcBdWriteGuardAndCloseGateReadAliasesAsTheCanonicalVerb(t *testing.T) {
	type pair struct {
		variant, canonical []string
		enforce            bool
	}
	// The parity fake answers every show with demo-abc: a write naming the
	// bare id dv7 is a substring collision the write guard refuses.
	pairs := []pair{
		{[]string{"done", "dv7"}, []string{"close", "dv7"}, false},
		{[]string{"--json", "close", "dv7"}, []string{"close", "dv7"}, false},
		{[]string{"-q", "close", "dv7"}, []string{"close", "dv7"}, false},
		{[]string{"--json", "done", "dv7"}, []string{"close", "dv7"}, false},
		{[]string{"--json", "update", "dv7", "--status", "closed"}, []string{"update", "dv7", "--status", "closed"}, false},
		{[]string{"hb", "dv7"}, []string{"heartbeat", "dv7"}, false},
		// The close gate, enforced: a close of demo-abc, which carries no
		// work record.
		{[]string{"done", "demo-abc"}, []string{"close", "demo-abc"}, true},
		{[]string{"--json", "close", "demo-abc"}, []string{"close", "demo-abc"}, true},
		{[]string{"--json", "update", "demo-abc", "--status", "closed"}, []string{"update", "demo-abc", "--status", "closed"}, true},
	}
	for cityName, opts := range map[string]bdParityOpts{
		"single-store": {},
		"split":        {storage: bdSQLRefusalSplitStorage},
	} {
		for invName, inv := range map[string]*bdflags.Inventory{"bd-1.5.0": bdflags.InventoryByName("bd-1.5.0"), "no inventory": nil} {
			if cityName == "split" && inv == nil {
				continue // a split city refuses every gc bd without an inventory
			}
			for _, p := range pairs {
				t.Run(cityName+"/"+invName+"/"+strings.Join(p.variant, " "), func(t *testing.T) {
					want := runBdGuardCase(t, opts, inv, p.enforce, p.canonical)
					got := runBdGuardCase(t, opts, inv, p.enforce, p.variant)
					if got.code != want.code || got.ran != want.ran || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
						t.Errorf("gc bd %q = exit %d, ran %v, reads %q; the canonical %q = exit %d, ran %v, reads %q\nstderr: %q\ncanonical stderr: %q",
							p.variant, got.code, got.ran, got.reads, p.canonical, want.code, want.ran, want.reads, got.stderr, want.stderr)
					}
					if want.code == 0 {
						t.Errorf("the canonical %q was not refused by the write guard or the close gate (stderr %q); the case proves nothing", p.canonical, want.stderr)
					}
				})
			}
		}
	}
}

// TestGcBdWriteGuardAndCloseGateReadTheArgvBdRuns: argvs real bd (1.4.0,
// 1.4.2, 1.5.0-rc.3) runs as a guarded command reach the write guard and the
// close gate exactly as the argv bd treats them as does: done's reason
// positional, command flags before the verb, empty arguments, and, without
// an inventory, flags gc reads both ways.
func TestGcBdWriteGuardAndCloseGateReadTheArgvBdRuns(t *testing.T) {
	type pair struct {
		name               string
		variant, canonical []string
		enforce            bool
		noInventory        bool // only without an inventory
		singleOnly         bool // the split gate refuses the variant first
	}
	pairs := []pair{
		{name: "done takes its last positional as the reason", variant: []string{"done", "demo-abc", "ok"}, canonical: []string{"close", "demo-abc", "--reason", "ok"}, enforce: true},
		{name: "done with an empty trailing reason", variant: []string{"done", "demo-abc", "dv7", ""}, canonical: []string{"close", "demo-abc", "dv7"}},
		{name: "no inventory: done with an empty trailing reason", variant: []string{"done", "demo-abc", "dv7", ""}, canonical: []string{"close", "demo-abc", "dv7"}, noInventory: true},
		{name: "done after a command flag", variant: []string{"-f", "dv7", "done", "demo-abc"}, canonical: []string{"close", "-f", "dv7", "--reason", "demo-abc"}, singleOnly: true},
		{name: "status flag before update", variant: []string{"--status", "closed", "update", "demo-abc"}, canonical: []string{"update", "demo-abc", "--status", "closed"}, enforce: true},
		{name: "inline status flag before update", variant: []string{"--status=closed", "update", "demo-abc"}, canonical: []string{"update", "demo-abc", "--status", "closed"}, enforce: true},
		{name: "inline short status flag after a global flag", variant: []string{"--json", "-s=closed", "update", "demo-abc"}, canonical: []string{"update", "demo-abc", "--status", "closed"}, enforce: true},
		{name: "command flag before the verb leaves an operand", variant: []string{"--force", "dv7", "close", "demo-abc"}, canonical: []string{"close", "--force", "dv7", "demo-abc"}, singleOnly: true},
		{name: "empty argument before the verb", variant: []string{"", "close", "dv7"}, canonical: []string{"close", "dv7"}, singleOnly: true},
		{name: "empty argument before update", variant: []string{"", "update", "dv7", "--status", "closed"}, canonical: []string{"update", "dv7", "--status", "closed"}, singleOnly: true},
		{name: "no inventory: bool cluster", variant: []string{"-qv", "close", "dv7"}, canonical: []string{"close", "dv7"}, noInventory: true},
		{name: "no inventory: reason flag before close", variant: []string{"--reason", "r", "close", "dv7"}, canonical: []string{"close", "dv7", "--reason", "r"}, noInventory: true},
		{name: "no inventory: short reason before done", variant: []string{"-r", "r", "done", "dv7"}, canonical: []string{"close", "dv7", "--reason", "r"}, noInventory: true},
		{name: "no inventory: short status before update", variant: []string{"-s", "closed", "update", "demo-abc"}, canonical: []string{"update", "demo-abc", "--status", "closed"}, enforce: true, noInventory: true},
		{name: "no inventory: inline status before update", variant: []string{"--status=closed", "update", "demo-abc"}, canonical: []string{"update", "demo-abc", "--status", "closed"}, enforce: true, noInventory: true},
	}
	for cityName, opts := range map[string]bdParityOpts{
		"single-store": {},
		"split":        {storage: bdSQLRefusalSplitStorage},
	} {
		for _, p := range pairs {
			if cityName == "split" && (p.singleOnly || p.noInventory) {
				continue // the split gate refuses these first, or needs an inventory
			}
			inv := bdflags.InventoryByName("bd-1.5.0")
			if p.noInventory {
				inv = nil
			}
			t.Run(cityName+"/"+p.name, func(t *testing.T) {
				want := runBdGuardCase(t, opts, inv, p.enforce, p.canonical)
				got := runBdGuardCase(t, opts, inv, p.enforce, p.variant)
				if got.code != want.code || got.ran != want.ran || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
					t.Errorf("gc bd %q = exit %d, ran %v, reads %q; bd's equivalent %q = exit %d, ran %v, reads %q\nstderr: %q\nequivalent's stderr: %q",
						p.variant, got.code, got.ran, got.reads, p.canonical, want.code, want.ran, want.reads, got.stderr, want.stderr)
				}
				if want.code == 0 {
					t.Errorf("bd's equivalent %q was not refused (stderr %q); the case proves nothing", p.canonical, want.stderr)
				}
			})
		}
	}
	// done's reason is not a bead: `done demo-abc ok` passes the guard, as
	// `close demo-abc --reason ok` does, though the parity fake would read
	// "ok" as a colliding id.
	for cityName, opts := range map[string]bdParityOpts{"single-store": {}, "split": {storage: bdSQLRefusalSplitStorage}} {
		t.Run(cityName+"/done reason is not an id", func(t *testing.T) {
			got := runBdGuardCase(t, opts, bdflags.InventoryByName("bd-1.5.0"), false, []string{"done", "demo-abc", "ok"})
			if got.code != 0 || !got.ran {
				t.Errorf("gc bd done demo-abc ok = exit %d, ran %v; stderr %q", got.code, got.ran, got.stderr)
			}
		})
	}
}

// TestGcBdWriteGuardReadsTheArgvAfterGcConsumesItsOwnFlag: the class guard
// consumes gc's own --gc-allow-dangling-edges, and the write guard reads the
// argv bd then runs, so the delete is not refused for a flag bd never sees.
func TestGcBdWriteGuardReadsTheArgvAfterGcConsumesItsOwnFlag(t *testing.T) {
	for name, tc := range map[string]struct {
		opts bdParityOpts
		inv  *bdflags.Inventory
	}{
		"single-store/bd-1.5.0":     {bdParityOpts{}, bdflags.InventoryByName("bd-1.5.0")},
		"single-store/no inventory": {bdParityOpts{}, nil},
		"split/bd-1.5.0":            {bdParityOpts{storage: bdSQLRefusalSplitStorage}, bdflags.InventoryByName("bd-1.5.0")},
	} {
		t.Run(name, func(t *testing.T) {
			c := newBdParityCity(t, tc.opts)
			pinBdGuardInventory(t, tc.inv)
			var stdout, stderr bytes.Buffer
			if code := doBd([]string{"delete", "demo-abc", "--gc-allow-dangling-edges"}, &stdout, &stderr); code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			if log := readBdParityLog(t, c.scratch); !strings.Contains(log, "argv=delete demo-abc\n") {
				t.Errorf("bd did not run delete demo-abc; bd log:\n%s", log)
			}
		})
	}
}

// TestGcBdGuardReadsEachInvocationsOwnInventory: each gc bd invocation reads
// its argv with the inventory of the bd it runs, and that inventory's verdict
// decides: --extra-bool is a root bool in one inventory and unknown without
// it, so the same argv is a collision refusal (after the guard's read) with
// the inventory and an ambiguity refusal (no read) without one.
func TestGcBdGuardReadsEachInvocationsOwnInventory(t *testing.T) {
	inv := bdInventoryWithRootBool(t)
	argv := []string{"--extra-bool", "close", "dv7"}
	with := runBdGuardCase(t, bdParityOpts{}, inv, false, argv)
	without := runBdGuardCase(t, bdParityOpts{}, nil, false, argv)
	again := runBdGuardCase(t, bdParityOpts{}, inv, false, argv)
	for name, run := range map[string]bdGuardRun{"with": with, "again": again} {
		if run.code != 1 || !strings.Contains(run.stderr, "substring collision") || len(run.reads) == 0 {
			t.Errorf("%s the inventory: exit %d, reads %q, stderr %q; want the write guard's collision refusal after its read", name, run.code, run.reads, run.stderr)
		}
	}
	if without.code != 1 || !strings.Contains(without.stderr, "cannot safely verify") || len(without.reads) != 0 {
		t.Errorf("without the inventory: exit %d, reads %q, stderr %q; want the ambiguity refusal with no read", without.code, without.reads, without.stderr)
	}
}

// pinBdGuardInventory makes doBd resolve against inv (nil: none matches).
func pinBdGuardInventory(t *testing.T, inv *bdflags.Inventory) {
	t.Helper()
	prev := bdSplitInventoryResolver
	t.Cleanup(func() { bdSplitInventoryResolver = prev })
	bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (bdSplitAdmission, error) {
		if inv == nil {
			return bdSplitAdmission{}, errBdUninventoried
		}
		return bdExactAdmission(inv), nil
	}
}

// TestGcBdRefusesAValueClusterBeforeAHelpFlag: `-qr -h A close B`
// closes A and B on real bd. gc bd refuses it, and its siblings, before bd
// runs: on a single-store city by the write guard's ambiguity refusal, with
// and without an inventory, exactly as the canonical spelling; on a split
// city by the split gate.
func TestGcBdRefusesAValueClusterBeforeAHelpFlag(t *testing.T) {
	for _, tc := range []struct{ argv, canonical []string }{
		{[]string{"-qr", "-h", "dv7", "close", "demo-abc"}, []string{"close", "-qr", "-h", "dv7", "demo-abc"}},
		{[]string{"-fr", "-h", "dv7", "close", "demo-abc"}, []string{"close", "-fr", "-h", "dv7", "demo-abc"}},
		{[]string{"-qd", "-h", "dv7", "update", "demo-abc", "--set-metadata", "k=v"}, []string{"update", "-qd", "-h", "dv7", "demo-abc", "--set-metadata", "k=v"}},
	} {
		for invName, inv := range map[string]*bdflags.Inventory{"bd-1.5.0": bdflags.InventoryByName("bd-1.5.0"), "no inventory": nil} {
			t.Run("single-store/"+invName+"/"+strings.Join(tc.argv, " "), func(t *testing.T) {
				want := runBdGuardCase(t, bdParityOpts{}, inv, false, tc.canonical)
				got := runBdGuardCase(t, bdParityOpts{}, inv, false, tc.argv)
				if got.code != 1 || got.ran || !strings.Contains(got.stderr, "cannot safely verify") {
					t.Errorf("gc bd %q = exit %d, ran %v, stderr %q; want the write guard's ambiguity refusal before bd runs", tc.argv, got.code, got.ran, got.stderr)
				}
				if got.code != want.code || got.ran != want.ran || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
					t.Errorf("gc bd %q = exit %d, ran %v, reads %q; the canonical %q = exit %d, ran %v, reads %q", tc.argv, got.code, got.ran, got.reads, tc.canonical, want.code, want.ran, want.reads)
				}
			})
		}
		t.Run("split/"+strings.Join(tc.argv, " "), func(t *testing.T) {
			got := runBdGuardCase(t, bdParityOpts{storage: bdSQLRefusalSplitStorage}, bdflags.InventoryByName("bd-1.5.0"), false, tc.argv)
			if got.code != 1 || got.ran {
				t.Errorf("split: gc bd %q = exit %d, ran %v, stderr %q; want a refusal before bd runs", tc.argv, got.code, got.ran, got.stderr)
			}
		})
	}
}

// TestGcBdGuardKeepsAFlagsValueBeforeTheVerb: doBd treats a command flag and
// its value written before the verb as it treats them after the verb.
func TestGcBdGuardKeepsAFlagsValueBeforeTheVerb(t *testing.T) {
	type pair struct {
		name               string
		variant, canonical []string
		enforce            bool
	}
	pairs := []pair{
		{"empty reason before close", []string{"--reason", "", "close", "dv7"}, []string{"close", "dv7", "--reason", ""}, false},
		{"reason spelled as a root flag", []string{"--reason", "--json", "close", "dv7"}, []string{"close", "dv7", "--reason", "--json"}, false},
		{"reason spelled as an inline help flag", []string{"--reason", "--help=true", "close", "dv7"}, []string{"close", "dv7", "--reason", "--help=true"}, false},
		{"empty reason before close (close gate)", []string{"--reason", "", "close", "demo-abc"}, []string{"close", "demo-abc", "--reason", ""}, true},
		{"title spelled as a root flag before update (close gate)", []string{"--title", "--json", "update", "demo-abc", "--status", "closed"}, []string{"update", "demo-abc", "--title", "--json", "--status", "closed"}, true},
	}
	for cityName, opts := range map[string]bdParityOpts{"single-store": {}, "split": {storage: bdSQLRefusalSplitStorage}} {
		for invName, inv := range map[string]*bdflags.Inventory{"bd-1.5.0": bdflags.InventoryByName("bd-1.5.0"), "no inventory": nil} {
			if cityName == "split" && inv == nil {
				continue
			}
			for _, p := range pairs {
				t.Run(cityName+"/"+invName+"/"+p.name, func(t *testing.T) {
					want := runBdGuardCase(t, opts, inv, p.enforce, p.canonical)
					got := runBdGuardCase(t, opts, inv, p.enforce, p.variant)
					if got.code != want.code || got.ran != want.ran || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
						t.Errorf("gc bd %q = exit %d, ran %v, reads %q; %q = exit %d, ran %v, reads %q\nstderr: %q\ncanonical stderr: %q",
							p.variant, got.code, got.ran, got.reads, p.canonical, want.code, want.ran, want.reads, got.stderr, want.stderr)
					}
					if want.code == 0 {
						t.Errorf("%q was not refused (stderr %q); the case proves nothing", p.canonical, want.stderr)
					}
				})
			}
		}
	}
}
