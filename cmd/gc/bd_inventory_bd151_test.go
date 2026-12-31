//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// TestBdOlder15BuildsStayExactMatchesOfBd151: the pinned bd 1.5 build is
// bd 1.5.1 (inventory bd-1.5.1). bd 1.5.0, 1.5.0-rc.3 and 1.5.0-rc.2 have
// its command tree (their help is byte-identical to 1.5.1's), and an exact
// match is judged by the command tree, not by the version a build reports:
// each is still an exact match of bd-1.5.1, below the pin as they are for
// the pinned-subset rule. A build reporting one of those versions whose tree
// differs is refused, because no subset admission applies below the pin.
func TestBdOlder15BuildsStayExactMatchesOfBd151(t *testing.T) {
	inv := pinned151(t)
	if inv.Name != "bd-1.5.1" || inv.Version != "1.5.1" {
		t.Fatalf("pinned bd 1.5 inventory = %s at %s, want bd-1.5.1 at 1.5.1", inv.Name, inv.Version)
	}
	for _, version := range []string{"1.5.0", "1.5.0-rc.3", "1.5.0-rc.2"} {
		t.Run(version+" same tree", func(t *testing.T) {
			f := newBdIdentityFixture(t, inv, nil, nil)
			stubBdVerdictVersion(t, version)
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Match != bdMatchExact || v.Inventory != "bd-1.5.1" || v.AdmittedInventory != "bd-1.5.1" {
				t.Fatalf("verdict = %+v, %v; want an exact match of bd-1.5.1", v, err)
			}
			if g := bdflags.SubsetCandidate(version, bdSupportedPinnedBuilds()); g.Inv != nil || g.Reason != bdflags.SubsetGateBelowPin {
				t.Fatalf("subset gate for %s = %+v; want below the pin", version, g)
			}
		})
		t.Run(version+" changed tree", func(t *testing.T) {
			f := newBdIdentityFixture(t, inv, mutMergeReusesM, nil)
			stubBdVerdictVersion(t, version)
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := bdAdmissionFromVerdict(v); ok || v.Match != "" {
				t.Fatalf("verdict = %+v; a %s build whose tree differs from bd-1.5.1 must be refused", v, version)
			}
		})
	}
}

// TestBdOverrideRecordNamingTheOldSeriesInventory: an override record is
// found by the binary's path and digest; its series_inventory is a label.
// A record gc 1.6.0 wrote (series_inventory "bd-1.5.0", an id this gc no
// longer embeds) still admits a build at or above the new pin (1.5.1), now
// judged against bd-1.5.1. For a build below the new pin it admits nothing:
// the build is refused below the pin, and the refusal names the pinned build
// to install and offers no override, which cannot apply there.
func TestBdOverrideRecordNamingTheOldSeriesInventory(t *testing.T) {
	inv := pinned151(t)
	if bdflags.InventoryByName("bd-1.5.0") != nil {
		t.Fatal("bd-1.5.0 is still embedded; this test is about a record naming an id gc no longer has")
	}
	plant := func(t *testing.T, o overrideCity, version string) {
		t.Helper()
		id, err := statBdBinary(o.bin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(o.city.city, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		rec := bdOverride{BinaryPath: id.Path, SHA256: o.sum(t), Version: version, SeriesInventory: "bd-1.5.0", Note: "written by gc 1.6.0", WrittenAt: time.Now().UTC(), WrittenBy: "operator-1", Reasons: []string{"a reason"}}
		if err := writeBdOverride(o.city.city, rec); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("at or above the new pin", func(t *testing.T) {
		o := newOverrideCity(t, inv, mutMergeReusesM, nil, "1.5.3")
		plant(t, o, "1.5.3")
		a := o.mustAdmit(t)
		if a.inv == nil || a.inv.Name != "bd-1.5.1" {
			t.Fatalf("admission = %+v; want an override judged against bd-1.5.1", a)
		}
	})
	t.Run("below the new pin", func(t *testing.T) {
		o := newOverrideCity(t, inv, mutMergeReusesM, nil, "1.5.0")
		plant(t, o, "1.5.0")
		_, err := o.admission(t)
		if err == nil {
			t.Fatal("gc bd admits a 1.5.0 build whose tree differs from bd-1.5.1 on a gc 1.6.0 override record")
		}
		msg := bdUninventoriedRefusal(err)
		if !strings.Contains(msg, "1.5.1") || strings.Contains(msg, "vouch-bd --override") {
			t.Fatalf("refusal = %q; want it to name bd 1.5.1 and offer no override", msg)
		}
	})
}
