//go:build !windows

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// pinBdQualifiedInventory makes doBd resolve gc bd's argv against inv (nil:
// no pinned inventory matches the bd).
func pinBdQualifiedInventory(t *testing.T, inv *bdflags.Inventory) {
	t.Helper()
	prev := bdSplitInventoryResolver
	bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (*bdflags.Inventory, error) {
		if inv == nil {
			return nil, errBdUninventoried
		}
		return inv, nil
	}
	t.Cleanup(func() { bdSplitInventoryResolver = prev })
}

// TestGcBdRefusesQualifiedOperandsOnEveryCity runs doBd on a single-store
// and a split city, with the bd 1.5.0 inventory and with none: every
// qualified operand is refused with no bd exec, and a plain id, a // flag
// value and a list still reach bd on the single-store city.
func TestGcBdRefusesQualifiedOperandsOnEveryCity(t *testing.T) {
	cities := map[string]bdParityOpts{
		"single-store": {},
		"split":        {storage: bdSQLRefusalSplitStorage},
	}
	inventories := map[string]*bdflags.Inventory{
		"bd-1.5.0":     bdflags.InventoryByName("bd-1.5.0"),
		"no inventory": nil,
	}
	for cityName, opts := range cities {
		for invName, inv := range inventories {
			for _, argv := range bdQualifiedRefused {
				t.Run(cityName+"/"+invName+"/"+strings.Join(argv, " "), func(t *testing.T) {
					c := newBdParityCity(t, opts)
					pinBdQualifiedInventory(t, inv)
					var stdout, stderr bytes.Buffer
					code := doBd(argv, &stdout, &stderr)
					if code != 1 {
						t.Errorf("exit = %d, want 1", code)
					}
					if !strings.Contains(stderr.String(), bdQualifiedOperandRefusalMsg) {
						t.Errorf("stderr = %q, want %q", stderr.String(), bdQualifiedOperandRefusalMsg)
					}
					if log := readBdParityLog(t, c.scratch); log != "" {
						t.Errorf("bd ran:\n%s", log)
					}
				})
			}
		}
	}
	// On a split city a // operand in any bead-id position is refused too.
	for _, argv := range [][]string{
		{"dep", "add", "demo-abc", "//work/x"},
		{"label", "add", "//work/x", "triage"},
		{"reopen", "--", "//work/x"},
	} {
		t.Run("split/bd-1.5.0/"+strings.Join(argv, " "), func(t *testing.T) {
			c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
			pinBdQualifiedInventory(t, bdflags.InventoryByName("bd-1.5.0"))
			var stdout, stderr bytes.Buffer
			if code := doBd(argv, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), bdQualifiedOperandRefusalMsg) {
				t.Errorf("exit = %d, stderr = %q; want the qualified-operand refusal", code, stderr.String())
			}
			if log := readBdParityLog(t, c.scratch); log != "" {
				t.Errorf("bd ran:\n%s", log)
			}
		})
	}
	for _, argv := range [][]string{
		{"show", "demo-abc"},
		{"update", "demo-abc", "--title", "//not-an-operand"},
		{"close", "demo-abc", "--reason", "//not-an-operand"},
		{"list"},
		{"dolt", "push", "--remote", "origin"},
		// The pack scripts' shape: flags, then --, then ids. A stored id that
		// looks like a flag reaches bd after -- as a literal on a read.
		{"show", "--json", "--", "demo-abc"},
		{"dep", "list", "--direction=up", "--type=blocks", "--json", "--", "demo-abc"},
		{"update", "--set-metadata", "a=b -- c", "--", "demo-abc"},
		{"show", "--json", "--", "--db=/tmp/x"},
		{"show", "--json", "--", "-C"},
	} {
		t.Run("single-store/bd-1.5.0/forwarded/"+strings.Join(argv, " "), func(t *testing.T) {
			c := newBdParityCity(t, bdParityOpts{})
			pinBdQualifiedInventory(t, bdflags.InventoryByName("bd-1.5.0"))
			var stdout, stderr bytes.Buffer
			code := doBd(argv, &stdout, &stderr)
			if strings.Contains(stderr.String(), bdQualifiedOperandRefusalMsg) || strings.Contains(stderr.String(), bdRemoteFlagRefusalMsg) {
				t.Fatalf("stderr = %q; want no refusal", stderr.String())
			}
			if code != 0 {
				t.Errorf("exit = %d, stderr = %q; want it forwarded", code, stderr.String())
			}
			if log := readBdParityLog(t, c.scratch); !strings.Contains(log, "argv="+strings.Join(argv, " ")+"\n") {
				t.Errorf("bd did not run %v; bd log:\n%s", argv, log)
			}
		})
	}
}

// TestGcBdRefusesOtherServiceSelectorsOnEveryCity runs doBd on a
// single-store and a split city, with the bd 1.5.0 inventory and with none:
// -R/--remote in every form, a //- or --prefixed value of an id-valued flag,
// and a write whose id starts with // or - are all refused with no bd exec.
func TestGcBdRefusesOtherServiceSelectorsOnEveryCity(t *testing.T) {
	cases := map[string][][]string{
		bdRemoteFlagRefusalMsg: {
			{"-R", "prod", "list"},
			{"-Rprod", "show", "demo-abc"},
			{"-R=prod", "list"},
			{"--remote=prod", "list"},
			{"-qR", "prod", "list"},
			{"list", "--remote", "prod"},
		},
		bdQualifiedOperandRefusalMsg: {
			{"duplicate", "demo-abc", "--of", "//work/x"},
			{"supersede", "demo-abc", "--with=//work/x"},
			{"create", "--title", "t", "--parent", "//work/x"},
			{"update", "demo-abc", "--parent=//work/x"},
			{"create", "--title", "t", "--blocks", "//work/x"},
			{"show", "--id", "//work/x"},
			{"show", "--id=-x"},
			{"show", "--json", "demo-abc", "//work/x"},
			{"reopen", "//work/x"},
			{"heartbeat", "//work/x"},
			{"close", "--", "-x"},
			{"update", "--set-metadata", "a=b", "--", "--db=/tmp/x"},
			{"update", "--set-metadata", "a=b", "--", "-C/tmp/x"},
			{"release-if-current", "//work/x", "someone"},
			{"release-if-current", "-x", "someone"},
			{"bdp", "--output-mode", "json", "get", "//work/x"},
		},
	}
	cities := map[string]bdParityOpts{
		"single-store": {},
		"split":        {storage: bdSQLRefusalSplitStorage},
	}
	for msg, argvs := range cases {
		for cityName, opts := range cities {
			for invName, inv := range map[string]*bdflags.Inventory{"bd-1.5.0": bdflags.InventoryByName("bd-1.5.0"), "no inventory": nil} {
				for _, argv := range argvs {
					t.Run(cityName+"/"+invName+"/"+strings.Join(argv, " "), func(t *testing.T) {
						c := newBdParityCity(t, opts)
						pinBdQualifiedInventory(t, inv)
						var stdout, stderr bytes.Buffer
						if code := doBd(argv, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), msg) {
							t.Errorf("exit = %d, stderr = %q; want %q", code, stderr.String(), msg)
						}
						if log := readBdParityLog(t, c.scratch); log != "" {
							t.Errorf("bd ran:\n%s", log)
						}
					})
				}
			}
		}
	}
}
