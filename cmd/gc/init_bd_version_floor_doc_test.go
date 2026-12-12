package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/deps"
)

// The --beads-transport help — and docs/reference/cli.md, which is generated
// from it — states the one supported bd range the code enforces, for a fresh
// provider-owned init and the legacy `--dolt-host` alias alike, and no older
// floor such as 1.0.4 or 1.3.0.
func TestBeadsTransportHelpMatchesTheBdVersionRangeTheCodeEnforces(t *testing.T) {
	usage := beadsTransportFlagUsage(t)

	want := "requires bd >= " + bdSupportedMin + " and < " + bdSupportedMaxExclusive
	if !strings.Contains(usage, want) {
		t.Errorf("help does not state the enforced range %q: %q", want, usage)
	}
	for _, retired := range []string{"1.0.4", "1.3.0"} {
		if strings.Contains(usage, retired) {
			t.Errorf("help still advertises the retired %s floor: %q", retired, usage)
		}
	}
}

// The floor the dependency check enforces is the bottom of the supported
// range, and the fresh provider-owned floor never sits above or below it.
func TestBdMinVersionIsTheSupportedRangeFloor(t *testing.T) {
	if got := classifyBDVersionLine("bd version " + bdMinVersion); !got.Supported() {
		t.Fatalf("bdMinVersion %q is outside the supported range: %+v", bdMinVersion, got)
	}
	if got := classifyBDVersionLine("bd version 1.3.4"); got.Supported() {
		t.Fatalf("bd 1.3.4 is inside the supported range; bdMinVersion %q is not its floor", bdMinVersion)
	}
	if deps.CompareVersions(bdFreshProviderMinVersion, bdMinVersion) != 0 {
		t.Fatalf("bdFreshProviderMinVersion = %q, want it equal to bdMinVersion %q", bdFreshProviderMinVersion, bdMinVersion)
	}
}

// The alias init journals no initializing ownership record. The bd range no
// longer depends on that record; this pins the ownership behavior itself.
func TestLegacyDoltHostAliasJournalsNoInitializingOwnership(t *testing.T) {
	city := t.TempDir()
	opts := hostedDoltInitOptions{Host: "db.example", Port: "4406", Database: "hosted", ProjectID: "p1"}
	if !opts.enabled() || opts.selectorRequested() {
		t.Fatalf("fixture is not the legacy alias shape: %+v", opts)
	}
	if err := persistFreshProviderOwnership(city, opts); err != nil {
		t.Fatalf("persistFreshProviderOwnership: %v", err)
	}
	pending, err := providerScopeOwnershipHasInitializingEntry(city)
	if err != nil {
		t.Fatalf("providerScopeOwnershipHasInitializingEntry: %v", err)
	}
	if pending {
		t.Fatal("the alias init journaled an initializing record")
	}
}

func beadsTransportFlagUsage(t *testing.T) string {
	t.Helper()
	cmd := newInitCmd(&bytes.Buffer{}, &bytes.Buffer{})
	flag := cmd.Flags().Lookup("beads-transport")
	if flag == nil {
		t.Fatal("init has no --beads-transport flag")
	}
	return flag.Usage
}
