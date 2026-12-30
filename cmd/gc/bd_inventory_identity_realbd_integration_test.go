//go:build integration && !windows

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

// TestBdTrustRealPinnedBdPassesIdentity runs the whole trust walk — the
// exact tree match, I1 for every walked path and the 8 alias probes, I2, and
// the real build-info check — against the pinned release bd (1.5.1):
// gc 1.6's own bd must still be admitted exactly, with identity holding.
func TestBdTrustRealPinnedBdPassesIdentity(t *testing.T) {
	bd := bazeltest.DataPath(t, "GC_TEST_PINNED_BD_BIN")
	if bd == "" {
		bd = strings.TrimSpace(os.Getenv("GC_TEST_BD_BIN"))
	}
	if bd == "" {
		t.Skip("needs the pinned release bd (GC_TEST_PINNED_BD_BIN, set by the integration build, or GC_TEST_BD_BIN)")
	}
	inv := pinned151(t)
	v, err := resolveBdInventory(t.TempDir(), bd, bdTrustOpts{forceWalk: true})
	if err != nil {
		t.Fatal(err)
	}
	if v.Inventory != inv.Name || v.Match != bdMatchExact || v.Policy != bdTrustPolicy(inv) {
		t.Fatalf("the pinned bd's verdict = %+v; want an exact %s match", v, inv.Name)
	}
	id := v.Identity
	if id == nil || len(id.Failures) != 0 || id.Probes != 8 || !id.RootUsageOK || id.Paths < 300 {
		t.Fatalf("identity record = %+v; want every walked path and all 8 alias probes verified", id)
	}
	if strings.Join(id.RootUsage, "|") != "bd [flags]|bd [command]" {
		t.Fatalf("root usage = %q", id.RootUsage)
	}
	t.Logf("%s: exact %s, %d paths and %d probes identity-verified", bd, v.Inventory, id.Paths, id.Probes)
}
