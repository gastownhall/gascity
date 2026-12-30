//go:build !windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// bdFlagGuardCity is one city type and inventory the flag guard cases run on.
type bdFlagGuardCity struct {
	name string
	opts bdParityOpts
	inv  *bdflags.Inventory
}

// bdFlagGuardCities are the city types and inventories the flag guard cases
// run on: a single-store city with each of three pinned inventories and with
// none, and a split city (which refuses every gc bd without an inventory).
func bdFlagGuardCities(t *testing.T) []bdFlagGuardCity {
	t.Helper()
	inv := func(name string) *bdflags.Inventory {
		got := bdflags.InventoryByName(name)
		if got == nil {
			t.Fatalf("no %s inventory is pinned", name)
		}
		return got
	}
	split := bdParityOpts{storage: bdSQLRefusalSplitStorage}
	return []bdFlagGuardCity{
		{"single-store/bd-1.5.0", bdParityOpts{}, inv("bd-1.5.0")},
		{"single-store/bd-1.4.2", bdParityOpts{}, inv("bd-1.4.2")},
		{"single-store/bd-1.4.0", bdParityOpts{}, inv("bd-1.4.0")},
		{"single-store/no inventory", bdParityOpts{}, nil},
		{"split/bd-1.5.0", split, inv("bd-1.5.0")},
		{"split/bd-1.4.0", split, inv("bd-1.4.0")},
	}
}

// TestGcBdFlagGuardsReadFlagsBeforeTheVerb: bd's command parses its flags
// wherever they are written, before the verb too, and on real bd (1.4.0,
// 1.4.2, 1.5.0-rc.3) each pre-verb spelling below sets the flag. gc bd's
// assignee-shape, rig-qualified metadata and dropped-pair guards read such
// an argv as they read the same flag after the verb: the same refusal, before
// bd runs, on every city type, with an inventory and without one.
func TestGcBdFlagGuardsReadFlagsBeforeTheVerb(t *testing.T) {
	const (
		assigneeMsg = `refusing --assignee="cairn/"`
		routedMsg   = `refusing gc.routed_to="nosuchrig/z": rig "nosuchrig" is not configured`
		droppedMsg  = "refusing update: k=v would be dropped"
	)
	metadataJSON := `{"gc.routed_to":"nosuchrig/z"}`
	type pair struct {
		name               string
		variant, canonical []string
		msg                string
		inventoryOnly      bool // without one the write guard refuses it instead
	}
	pairs := []pair{
		{"--assignee before update", []string{"--assignee", "cairn/", "update", "demo-abc"}, []string{"update", "demo-abc", "--assignee", "cairn/"}, assigneeMsg, false},
		{"--assignee= before update", []string{"--assignee=cairn/", "update", "demo-abc"}, []string{"update", "demo-abc", "--assignee=cairn/"}, assigneeMsg, false},
		{"-a before update", []string{"-a", "cairn/", "update", "demo-abc"}, []string{"update", "demo-abc", "-a", "cairn/"}, assigneeMsg, false},
		{"-a= before update", []string{"-a=cairn/", "update", "demo-abc"}, []string{"update", "demo-abc", "-a=cairn/"}, assigneeMsg, false},
		{"-a after a global flag", []string{"--json", "-a", "cairn/", "update", "demo-abc"}, []string{"--json", "update", "demo-abc", "-a", "cairn/"}, assigneeMsg, false},
		{"cluster with -a before update", []string{"-qacairn/", "update", "demo-abc"}, []string{"update", "demo-abc", "-qacairn/"}, assigneeMsg, false},
		{"inline cluster with -a before update", []string{"-qa=cairn/", "update", "demo-abc"}, []string{"update", "demo-abc", "-qa=cairn/"}, assigneeMsg, false},
		{"value cluster before a help flag", []string{"-qd", "-h", "dv7", "update", "demo-abc", "--assignee", "cairn/"}, []string{"update", "-qd", "-h", "dv7", "demo-abc", "--assignee", "cairn/"}, assigneeMsg, false},
		{"--set-metadata before update", []string{"--set-metadata", "gc.routed_to=nosuchrig/z", "update", "demo-abc"}, []string{"update", "demo-abc", "--set-metadata", "gc.routed_to=nosuchrig/z"}, routedMsg, false},
		{"--set-metadata= before update", []string{"--set-metadata=gc.routed_to=nosuchrig/z", "update", "demo-abc"}, []string{"update", "demo-abc", "--set-metadata=gc.routed_to=nosuchrig/z"}, routedMsg, false},
		{"--set-metadata after a global flag", []string{"-q", "--set-metadata", "gc.routed_to=nosuchrig/z", "update", "demo-abc"}, []string{"-q", "update", "demo-abc", "--set-metadata", "gc.routed_to=nosuchrig/z"}, routedMsg, false},
		{"--metadata before update", []string{"--metadata", metadataJSON, "update", "demo-abc"}, []string{"update", "demo-abc", "--metadata", metadataJSON}, routedMsg, false},
		{"--metadata before create", []string{"--metadata", metadataJSON, "create", "t"}, []string{"create", "t", "--metadata", metadataJSON}, routedMsg, false},
		{"--metadata before new", []string{"--metadata=" + metadataJSON, "new", "t"}, []string{"create", "t", "--metadata=" + metadataJSON}, routedMsg, false},
		{"a pair positional before update", []string{"-qd", "-h", "k=v", "update", "demo-abc"}, []string{"update", "-qd", "-h", "k=v", "demo-abc"}, droppedMsg, true},
	}
	for _, city := range bdFlagGuardCities(t) {
		for _, p := range pairs {
			t.Run(city.name+"/"+p.name, func(t *testing.T) {
				want := runBdGuardCase(t, city.opts, city.inv, false, p.canonical)
				got := runBdGuardCase(t, city.opts, city.inv, false, p.variant)
				if want.code != 1 || want.ran || !strings.Contains(want.stderr, p.msg) {
					t.Fatalf("the post-verb spelling %q = exit %d, ran %v, stderr %q; want the %q refusal", p.canonical, want.code, want.ran, want.stderr, p.msg)
				}
				if p.inventoryOnly && city.inv == nil {
					if got.code != 1 || got.ran {
						t.Errorf("gc bd %q = exit %d, ran %v, stderr %q; want a refusal before bd runs", p.variant, got.code, got.ran, got.stderr)
					}
					return
				}
				if got.code != want.code || got.ran || got.stderr != want.stderr || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
					t.Errorf("gc bd %q = exit %d, ran %v, reads %q, stderr %q; the post-verb %q = exit %d, reads %q, stderr %q",
						p.variant, got.code, got.ran, got.reads, got.stderr, p.canonical, want.code, want.reads, want.stderr)
				}
			})
		}
	}
}

// TestGcBdFlagGuardsForwardWhatTheyAccept: a well-formed flag value before
// the verb is forwarded as it is after the verb, and a read-only argv
// carrying such a flag value is not read by the write-side guards.
func TestGcBdFlagGuardsForwardWhatTheyAccept(t *testing.T) {
	type pair struct {
		name               string
		variant, canonical []string
	}
	pairs := []pair{
		{"well-formed --assignee before update", []string{"--assignee", "frontend/polecat", "update", "demo-abc"}, []string{"update", "demo-abc", "--assignee", "frontend/polecat"}},
		{"empty --assignee before update", []string{"--assignee", "", "update", "demo-abc"}, []string{"update", "demo-abc", "--assignee", ""}},
		{"configured rig before update", []string{"--set-metadata", "gc.routed_to=frontend/z", "update", "demo-abc"}, []string{"update", "demo-abc", "--set-metadata", "gc.routed_to=frontend/z"}},
	}
	readOnly := [][]string{
		{"--assignee", "cairn/", "list"},
		{"-a", "cairn/", "ready"},
		{"--assignee=cairn/", "show", "demo-abc"},
	}
	for _, city := range bdFlagGuardCities(t) {
		for _, p := range pairs {
			t.Run(city.name+"/"+p.name, func(t *testing.T) {
				want := runBdGuardCase(t, city.opts, city.inv, false, p.canonical)
				got := runBdGuardCase(t, city.opts, city.inv, false, p.variant)
				if want.code != 0 || !want.ran {
					t.Fatalf("the post-verb spelling %q = exit %d, ran %v, stderr %q; want it forwarded", p.canonical, want.code, want.ran, want.stderr)
				}
				if got.code != 0 || !got.ran || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
					t.Errorf("gc bd %q = exit %d, ran %v, reads %q, stderr %q; the post-verb %q = exit 0, reads %q", p.variant, got.code, got.ran, got.reads, got.stderr, p.canonical, want.reads)
				}
			})
		}
		for _, argv := range readOnly {
			t.Run(city.name+"/read-only/"+strings.Join(argv, " "), func(t *testing.T) {
				got := runBdGuardCase(t, city.opts, city.inv, false, argv)
				if strings.Contains(got.stderr, "empty rig or role segment") {
					t.Errorf("gc bd %q: the assignee-shape guard read a read-only argv: exit %d, stderr %q", argv, got.code, got.stderr)
				}
				if city.opts.storage == "" && (got.code != 0 || !got.ran) {
					t.Errorf("gc bd %q = exit %d, ran %v, stderr %q; want it forwarded", argv, got.code, got.ran, got.stderr)
				}
			})
		}
	}
}

// TestGcBdWriteGuardReadsAShorthandClusterAsBdDoes: pflag reads -reason as
// -r with the value "eason", so on real bd (1.4.0, 1.4.2, 1.5.0-rc.3)
// `close A -reason B` and `done A -reason B` close A and B. The write guard
// reads B as a bead, exactly as in `close A B --reason eason`.
func TestGcBdWriteGuardReadsAShorthandClusterAsBdDoes(t *testing.T) {
	canonical := []string{"close", "demo-abc", "dv7", "--reason", "eason"}
	for _, city := range bdFlagGuardCities(t) {
		for _, variant := range [][]string{
			{"close", "demo-abc", "-reason", "dv7"},
			{"done", "demo-abc", "-reason", "dv7"},
			{"-reason", "close", "demo-abc", "dv7"},
		} {
			t.Run(city.name+"/"+strings.Join(variant, " "), func(t *testing.T) {
				want := runBdGuardCase(t, city.opts, city.inv, false, canonical)
				got := runBdGuardCase(t, city.opts, city.inv, false, variant)
				if want.code != 1 || want.ran || !strings.Contains(want.stderr, "substring collision") {
					t.Fatalf("%q = exit %d, ran %v, stderr %q; want the write guard's collision refusal", canonical, want.code, want.ran, want.stderr)
				}
				if got.code != want.code || got.ran || strings.Join(got.reads, "\n") != strings.Join(want.reads, "\n") {
					t.Errorf("gc bd %q = exit %d, ran %v, reads %q, stderr %q; %q = exit %d, reads %q", variant, got.code, got.ran, got.reads, got.stderr, canonical, want.code, want.reads)
				}
			})
		}
	}
}

// TestGcBdForwardsAHelpClusterWithAnInventory: with an inventory, `-hq close
// <id>` is bd printing close's help (on real bd the bead stays open): the
// inventory's verdict is that bd runs no guarded command, so gc bd forwards
// it with no write guard read.
func TestGcBdForwardsAHelpClusterWithAnInventory(t *testing.T) {
	for _, city := range bdFlagGuardCities(t) {
		if city.inv == nil {
			continue
		}
		t.Run(city.name, func(t *testing.T) {
			got := runBdGuardCase(t, city.opts, city.inv, false, []string{"-hq", "close", "dv7"})
			// The write guard reads each id it judges with bd show; the
			// split city's class guard reads the ledger.
			if got.code != 0 || !got.ran || slices.ContainsFunc(got.reads, func(r string) bool { return strings.HasPrefix(r, "show ") }) {
				t.Errorf("gc bd -hq close dv7 = exit %d, ran %v, reads %q, stderr %q; want it forwarded with no write guard read", got.code, got.ran, got.reads, got.stderr)
			}
		})
	}
}

// TestGcBdCopiesAMetadataFileWrittenBeforeTheVerb: a --metadata @file written
// before the verb is read once and handed to bd as the private copy, as it is
// after the verb, so a pipe operand is not drained by the checks before bd
// reads it.
func TestGcBdCopiesAMetadataFileWrittenBeforeTheVerb(t *testing.T) {
	for _, city := range bdFlagGuardCities(t) {
		for _, argv := range [][]string{
			{"update", "demo-abc", "--metadata", "@meta.json"},
			{"--metadata", "@meta.json", "update", "demo-abc"},
			{"--metadata=@meta.json", "update", "demo-abc"},
		} {
			t.Run(city.name+"/"+strings.Join(argv, " "), func(t *testing.T) {
				c := newBdParityCity(t, city.opts)
				pinBdGuardInventory(t, city.inv)
				if err := os.WriteFile(filepath.Join(c.city, "meta.json"), []byte(`{"k":"v"}`), 0o600); err != nil {
					t.Fatal(err)
				}
				var stdout, stderr bytes.Buffer
				code := doBd(argv, &stdout, &stderr)
				log := readBdParityLog(t, c.scratch)
				if code != 0 || strings.Contains(log, "@meta.json") || !strings.Contains(log, "--metadata") {
					t.Errorf("gc bd %q = exit %d, stderr %q; bd log:\n%s\nwant bd handed the private copy, not @meta.json", argv, code, stderr.String(), log)
				}
			})
		}
	}
}

// TestGcBdFlagGuardsResolveTheInventoryOnlyForAWriteNotNamedFirst: on a
// single-store city, a read, and a write that names its verb first, do not
// resolve the inventory of the bd about to run; a write with a flag before the
// verb does, and is refused as its post-verb spelling is.
func TestGcBdFlagGuardsResolveTheInventoryOnlyForAWriteNotNamedFirst(t *testing.T) {
	for _, tc := range []struct {
		argv     []string
		resolves bool
	}{
		{[]string{"list"}, false},
		{[]string{"--json", "list"}, false},
		{[]string{"show", "demo-abc"}, false},
		{[]string{"ready"}, false},
		{[]string{"update", "demo-abc", "--title", "t"}, false},
		{[]string{"create", "--title", "t"}, false},
		{[]string{"close", "demo-abc"}, false},
		{[]string{"--assignee", "cairn/", "update", "demo-abc"}, true},
	} {
		t.Run(strings.Join(tc.argv, " "), func(t *testing.T) {
			newBdParityCity(t, bdParityOpts{})
			calls := 0
			prev := bdSplitInventoryResolver
			t.Cleanup(func() { bdSplitInventoryResolver = prev })
			bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (bdSplitAdmission, error) {
				calls++
				return bdExactAdmission(bdflags.InventoryByName("bd-1.5.0")), nil
			}
			var stdout, stderr bytes.Buffer
			code := doBd(tc.argv, &stdout, &stderr)
			if (calls > 0) != tc.resolves {
				t.Errorf("gc bd %q resolved the inventory %d times (exit %d); want resolved %v", tc.argv, calls, code, tc.resolves)
			}
			if tc.resolves && code != 1 {
				t.Errorf("gc bd %q = exit %d, stderr %q; want the assignee-shape refusal", tc.argv, code, stderr.String())
			}
		})
	}
}
