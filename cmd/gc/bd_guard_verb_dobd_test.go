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
	bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (*bdflags.Inventory, error) {
		if inv == nil {
			return nil, errBdUninventoried
		}
		return inv, nil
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
