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
	// update has no --reason, so gc's write-id guard refuses that argv on its
	// own ground (an unrecognized flag); the qualified check passes it.
	unknownFlag := strings.Join([]string{"update", "demo-abc", "--reason", "//not-an-operand"}, " ")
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
		{"update", "demo-abc", "--reason", "//not-an-operand"},
		{"update", "demo-abc", "--title", "//not-an-operand"},
		{"close", "demo-abc", "--reason", "//not-an-operand"},
		{"list"},
	} {
		t.Run("single-store/bd-1.5.0/forwarded/"+strings.Join(argv, " "), func(t *testing.T) {
			c := newBdParityCity(t, bdParityOpts{})
			pinBdQualifiedInventory(t, bdflags.InventoryByName("bd-1.5.0"))
			var stdout, stderr bytes.Buffer
			code := doBd(argv, &stdout, &stderr)
			if strings.Contains(stderr.String(), bdQualifiedOperandRefusalMsg) {
				t.Fatalf("stderr = %q; want no qualified-operand refusal", stderr.String())
			}
			if strings.Join(argv, " ") == unknownFlag {
				return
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
