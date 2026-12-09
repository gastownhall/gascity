package main

import (
	"bytes"
	"strings"
	"testing"
)

// The --beads-transport help — and docs/reference/cli.md, which is generated
// from it — states the bd version floor. v1.5.1 had two floors (1.3.0 for a
// fresh provider-owned init, 1.0.4 for the legacy --dolt-host alias without a
// selector). The v1.5.2 bridge enforces one supported range for every scope,
// so the help must state that range and must not mention the old 1.0.4 floor.
func TestBeadsTransportHelpMatchesTheBdVersionRangeTheCodeEnforces(t *testing.T) {
	usage := beadsTransportFlagUsage(t)

	want := "requires bd >= " + bdSupportedMin + " and < " + bdSupportedMaxExclusive
	if !strings.Contains(usage, want) {
		t.Errorf("help does not state the enforced range %q: %q", want, usage)
	}
	if strings.Contains(usage, "1.0.4") {
		t.Errorf("help still describes the retired 1.0.4 floor: %q", usage)
	}
}

// The floor the dependency check enforces is the bottom of the supported range,
// and the fresh provider-owned floor no longer sits above it.
func TestBdMinVersionIsTheSupportedRangeFloor(t *testing.T) {
	if got := classifyBDVersionLine("bd version " + bdMinVersion); !got.Supported() {
		t.Fatalf("bdMinVersion %q is outside the supported range: %+v", bdMinVersion, got)
	}
	if got := classifyBDVersionLine("bd version 1.2.9"); got.Supported() {
		t.Fatalf("bd 1.2.9 is inside the supported range; bdMinVersion %q is not its floor", bdMinVersion)
	}
	if bdFreshProviderMinVersion != bdMinVersion {
		t.Fatalf("bdFreshProviderMinVersion = %q, want it equal to bdMinVersion %q", bdFreshProviderMinVersion, bdMinVersion)
	}
}

// The legacy alias init journals no initializing ownership record. Since the
// bridge the bd floor no longer depends on that record; this pins the
// ownership behavior itself.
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
