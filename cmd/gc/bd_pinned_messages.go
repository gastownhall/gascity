package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// How split-city messages name the bd builds gc pins and summarize what a
// refused binary changed (#10351): a pinned build is named by the exact
// version it reports (Inventory.PinnedVersion, "bd 1.5.0-rc.2"), never by its
// inventory id ("bd-1.5.0" reads as a match), and a refused binary's
// differences are one line each (bdflags.DiffHelpTrees), at most
// bdRefusalDiffLimit in a refusal and bdDoctorDiffLimit in doctor, never a
// raw flag block.

const (
	// bdRefusalDiffLimit is how many differences a refusal or remedy
	// names before "(and N more; run `gc doctor`)".
	bdRefusalDiffLimit = 3
	// bdDoctorDiffLimit is how many differences a verdict keeps, and doctor
	// shows, per binary.
	bdDoctorDiffLimit = 20
)

// bdPinnedBuildLabel names a pinned build by the version it reports, with
// "Enterprise" for an Enterprise build: "1.5.0-rc.2", or "1.3.0 Enterprise"
// for the pinned Enterprise inventory, which reports 1.3.0. (Other
// Enterprise builds report other versions; the label is the pinned one's.)
func bdPinnedBuildLabel(inv *bdflags.Inventory) string {
	if inv.Enterprise() {
		return inv.PinnedVersion() + " Enterprise"
	}
	return inv.PinnedVersion()
}

// bdPinnedBuilds returns the pinned builds newest first by semver
// precedence, an OSS build before an Enterprise build of the same version.
func bdPinnedBuilds() []*bdflags.Inventory {
	out := append([]*bdflags.Inventory(nil), bdflags.Inventories()...)
	sort.SliceStable(out, func(i, j int) bool {
		c, err := bdflags.CompareBdVersions(out[i].PinnedVersion(), out[j].PinnedVersion())
		if err != nil || c == 0 {
			if out[i].Enterprise() != out[j].Enterprise() {
				return !out[i].Enterprise()
			}
			return out[i].Name < out[j].Name
		}
		return c > 0
	})
	return out
}

// bdPinnedVersionList names the pinned OSS builds, newest first: "bd
// 1.5.0-rc.2, 1.4.2, 1.4.0, 1.3.4 or 1.3.2". Messages never recommend the
// pinned Enterprise build (bd-enterprise is deprecated); it is still
// admitted on an exact tree match.
func bdPinnedVersionList() string {
	builds := bdOSSPinnedBuilds()
	labels := make([]string, 0, len(builds))
	for _, inv := range builds {
		labels = append(labels, bdPinnedBuildLabel(inv))
	}
	switch len(labels) {
	case 0:
		return "no bd build"
	case 1:
		return "bd " + labels[0]
	}
	return "bd " + strings.Join(labels[:len(labels)-1], ", ") + " or " + labels[len(labels)-1]
}

// bdOSSPinnedBuilds returns the pinned OSS builds, newest first: the builds
// a remedy can tell an operator to install.
func bdOSSPinnedBuilds() []*bdflags.Inventory {
	var out []*bdflags.Inventory
	for _, inv := range bdPinnedBuilds() {
		if !inv.Enterprise() {
			out = append(out, inv)
		}
	}
	return out
}

// bdClosestPinned is the pinned build a refused binary is compared with and
// a remedy names, by the version the binary reports. Only OSS pins are
// considered, never the pinned Enterprise build, whatever the version
// string says: the OSS pin reporting exactly that version, else the newest
// OSS pin of its series, else (a series gc pins no build of, or a version
// it cannot read) the newest OSS pin.
func bdClosestPinned(version string) *bdflags.Inventory {
	oss := bdOSSPinnedBuilds()
	if _, err := bdflags.CompareBdVersions(version, version); err == nil {
		for _, inv := range oss {
			if c, err := bdflags.CompareBdVersions(version, inv.PinnedVersion()); err == nil && c == 0 {
				return inv
			}
		}
	}
	if len(oss) == 0 {
		return bdPinnedBuilds()[0]
	}
	if series, err := bdflags.BdVersionSeries(version); err == nil {
		for _, inv := range oss {
			if s, err := bdflags.BdVersionSeries(inv.PinnedVersion()); err == nil && s == series {
				return inv
			}
		}
	}
	return oss[0]
}

// bdDiffSummary joins up to limit differences with "; ", adding "(and N
// more; run `gc doctor`)" when total exceeds what it shows.
func bdDiffSummary(diffs []string, total, limit int) string {
	shown := diffs
	if len(shown) > limit {
		shown = shown[:limit]
	}
	out := strings.Join(shown, "; ")
	if total < len(diffs) {
		total = len(diffs)
	}
	if more := total - len(shown); more > 0 {
		out += fmt.Sprintf(" (and %d more; run `gc doctor`)", more)
	}
	return out
}

// bdBinaryLabel names a judged binary: "bd 1.5.3 at /usr/local/bin/bd
// (sha256 1a2b3c4d5e6f)", or "bd at …" when its version is unreadable.
func bdBinaryLabel(version, path, sum string) string {
	name := "bd"
	if version != "" {
		name += " " + version
	}
	return fmt.Sprintf("%s at %s (sha256 %s)", name, path, shortSHA(sum))
}

// bdVerdictClosest returns the pinned build a refusal verdict was compared
// with, or the closest OSS build for its version when it names none gc
// embeds or names the Enterprise build, which messages never recommend.
func bdVerdictClosest(v bdTrustVerdict) *bdflags.Inventory {
	if inv := bdflags.InventoryByName(v.Closest); inv != nil && !inv.Enterprise() {
		return inv
	}
	return bdClosestPinned(v.Version)
}

// bdUninventoriedError is the error a split city returns for a bd binary
// that matches no pinned build. It wraps errBdUninventoried. Its text is
// built once, by newBdUninventoriedError: Error is reachable from //gc:pure
// code through the error interface, so it must not read the inventories.
type bdUninventoriedError struct {
	// msg names the binary and its first differences.
	msg string
	// closest labels the pinned build the remedy names ("1.5.0-rc.2").
	closest string
}

// newBdUninventoriedError describes the refused binary at path: its
// reported version, path and short sha256, then at most
// bdRefusalDiffLimit differences from the closest pinned build.
func newBdUninventoriedError(path string, v bdTrustVerdict) *bdUninventoriedError {
	closest := bdPinnedBuildLabel(bdVerdictClosest(v))
	msg := bdBinaryLabel(v.Version, path, v.SHA256) + " matches no bd build gc pins"
	if len(v.Diffs) > 0 {
		msg += "; differences from bd " + closest + ": " + bdVerdictDiffSummary(v)
	}
	return &bdUninventoriedError{msg: msg, closest: closest}
}

func (e *bdUninventoriedError) Error() string { return e.msg }

func (e *bdUninventoriedError) Unwrap() error { return errBdUninventoried }

// bdVerdictDiffSummary is a refusal verdict's differences as a refusal
// shows them: at most bdRefusalDiffLimit, then "(and N more; run `gc
// doctor`)".
func bdVerdictDiffSummary(v bdTrustVerdict) string {
	return bdDiffSummary(v.Diffs, v.DiffCount, bdRefusalDiffLimit)
}

// bdInventoryLabel names a pinned inventory id by its build's version
// ("1.5.0-rc.2"), or "none" for no inventory.
func bdInventoryLabel(name string) string {
	if name == "" {
		return "none"
	}
	if inv := bdflags.InventoryByName(name); inv != nil {
		return bdPinnedBuildLabel(inv)
	}
	return "an inventory this gc does not embed"
}
