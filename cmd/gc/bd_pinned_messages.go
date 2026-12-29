package main

import (
	"fmt"
	"slices"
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

// bdPinnedVersionList names the pinned builds a remedy may recommend
// (bdSupportedPinnedBuilds), newest first: "bd 1.5.0-rc.2, 1.4.2 or 1.4.0".
func bdPinnedVersionList() string {
	builds := bdSupportedPinnedBuilds()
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

// bdSupportedPinnedBuilds returns the pinned OSS builds in the bd range this
// gc supports ([bdSupportedMin, bdSupportedMaxExclusive), bd_version_range.go),
// newest first: the only builds a remedy names, because gc start refuses a
// bd outside the range. Messages never recommend the pinned Enterprise build
// (bd-enterprise is deprecated), and older pins (1.3.x) are still admitted on
// an exact tree match but never recommended.
func bdSupportedPinnedBuilds() []*bdflags.Inventory {
	var out []*bdflags.Inventory
	for _, inv := range bdOSSPinnedBuilds() {
		lo, lerr := bdflags.CompareBdVersions(inv.PinnedVersion(), bdSupportedMin)
		hi, herr := bdflags.CompareBdVersions(inv.PinnedVersion(), bdSupportedMaxExclusive)
		if lerr == nil && herr == nil && lo >= 0 && hi < 0 {
			out = append(out, inv)
		}
	}
	if len(out) == 0 {
		return bdOSSPinnedBuilds()
	}
	return out
}

// bdInstallRemedy is what to install, for a bd reporting version that gc
// cannot admit, naming only supported pins (bdSupportedPinnedBuilds):
//   - a version gc cannot read or order: "install a bd build gc supports:
//     bd 1.5.0-rc.2, 1.4.2 or 1.4.0";
//   - a newer series than every pin (1.6.x): "install bd 1.5.0-rc.2 or
//     upgrade gc" (a store a newer bd has touched may not reopen under the
//     older one, so upgrading gc can be the only way);
//   - older than every supported pin: "upgrade bd to 1.5.0-rc.2";
//   - otherwise the closest pin when it is supported, else the newest:
//     "install bd 1.4.2", or "install the released bd 1.4.2" when bd reports
//     exactly that version.
//
// It starts lower-case; callers capitalize it at a sentence start.
func bdInstallRemedy(version string) string {
	supported := bdSupportedPinnedBuilds()
	newest, oldest := supported[0], supported[len(supported)-1]
	if _, err := bdflags.CompareBdVersions(version, version); err != nil {
		return "install a bd build gc supports: " + bdPinnedVersionList()
	}
	if series, err := bdflags.BdVersionSeries(version); err == nil {
		top, _ := bdflags.BdVersionSeries(newest.PinnedVersion())
		if c, err := bdflags.CompareBdVersions(series+".0", top+".0"); err == nil && c > 0 {
			return "install bd " + newest.PinnedVersion() + " or upgrade gc"
		}
	}
	if c, err := bdflags.CompareBdVersions(version, oldest.PinnedVersion()); err == nil && c < 0 {
		return "upgrade bd to " + newest.PinnedVersion()
	}
	target := newest
	if closest := bdClosestPinned(version); slices.Contains(supported, closest) {
		target = closest
	}
	if c, err := bdflags.CompareBdVersions(version, target.PinnedVersion()); err == nil && c == 0 {
		return "install the released bd " + target.PinnedVersion()
	}
	return "install bd " + target.PinnedVersion()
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
	// remedy is what to install (bdInstallRemedy), lower-case.
	remedy string
}

// newBdUninventoriedError describes the refused binary at path: its
// reported version, path and short sha256, then at most
// bdRefusalDiffLimit differences from the closest pinned build.
func newBdUninventoriedError(path string, v bdTrustVerdict) *bdUninventoriedError {
	return newBdUninventoriedErrorFor(path, "", v)
}

// newBdUninventoriedErrorFor is newBdUninventoriedError for the scope of
// rig ("" for the city), which the override command a remedy offers names.
func newBdUninventoriedErrorFor(path, rig string, v bdTrustVerdict) *bdUninventoriedError {
	if bdSubsetRuleRefused(v) {
		return &bdUninventoriedError{msg: bdRefusalSummary(path, v), remedy: bdSubsetRefusalRemedy(path, rig, v)}
	}
	return &bdUninventoriedError{msg: bdRefusalSummary(path, v), remedy: bdInstallRemedy(v.Version)}
}

// newBdUninventoriedErrorForScope is gc bd's refusal of the scope's bd: the
// refusal (newBdUninventoriedErrorFor), saying, after its key facts, when
// an override no longer admits the binary: its record was removed
// (revoked), or it names the path under another digest, because the bytes
// at that path have changed since.
func newBdUninventoriedErrorForScope(cityPath, bdPath, rig string, v bdTrustVerdict, revoked bool) *bdUninventoriedError {
	e := newBdUninventoriedErrorFor(bdPath, rig, v)
	switch {
	case revoked:
		e.msg += "; its override is no longer recorded, so gc bd no longer admits it"
	default:
		if id, err := statBdBinary(bdPath); err == nil {
			if o, stale := bdStaleOverrideFor(cityPath, id.Path, v.SHA256); stale {
				e.msg += fmt.Sprintf("; the override recorded for %s is for another build (sha256 %s): the bd at that path has other bytes now, so the override no longer applies", id.Path, shortSHA(o.SHA256))
			}
		}
	}
	return e
}

// bdSubsetRuleRefused reports a refusal the pinned-subset rule judged: a
// binary reporting a version in a pinned OSS series, at or above that
// series' newest pin, whose changes reach what gc bd forwards (or whose
// cobra or pflag differ from gc's).
func bdSubsetRuleRefused(v bdTrustVerdict) bool {
	return v.Match == "" && v.Subset != nil && v.Subset.Gate == "" && v.Judged != ""
}

// bdSubsetRefusalRemedy is what to do about a binary the pinned-subset rule
// refused (bdSubsetRuleRefused): install the series' pinned build, or, for a
// build an override may admit (a supported OSS series at or above its pin,
// built with gc's cobra and pflag, not Enterprise: bdSubsetRecord's
// Overridable), accept it by its full digest with the copy-paste override
// command, after its --dry-run. It is the one place an override is offered:
// never for parser drift, another series, a version below the pin or
// unreadable, or an Enterprise build. rig is the scope's rig, "" for the
// city.
func bdSubsetRefusalRemedy(_, rig string, v bdTrustVerdict) string {
	remedy := bdInstallRemedy(v.Version)
	if v.Subset == nil || !v.Subset.Overridable || len(v.SHA256) != 64 {
		return remedy
	}
	return remedy + ", accept this exact build from a terminal with `" + bdOverrideCommand(v.SHA256, rig) + "` (run it with --dry-run first to see what gc bd would still refuse)"
}

// bdOverrideCommand is the override command for the build with digest sum,
// on the scope of rig ("" for the city).
func bdOverrideCommand(sum, rig string) string {
	cmd := "gc storage vouch-bd --override --sha256 " + sum
	if rig != "" {
		cmd += " --rig " + rig
	}
	return cmd
}

// bdRefusalSummary names a refused binary and why it is refused, then its
// first reasons: a binary whose visible tree matched a pinned build but
// that failed the identity or build-info check is told that ("… has the
// commands of the pinned bd 1.4.2 build, but gc cannot admit it: …"); a
// later build of a pinned series the pinned-subset rule refused is told
// that; a binary reporting exactly the closest build's version is told so
// ("bd 1.4.2 at … reports 1.4.2 but its commands differ from the pinned
// 1.4.2 build: …"); any other matches no pinned build.
func bdRefusalSummary(path string, v bdTrustVerdict) string {
	closest := bdVerdictClosest(v)
	label := bdPinnedBuildLabel(closest)
	msg := bdBinaryLabel(v.Version, path, v.SHA256)
	if v.TreeMatched {
		if judged := bdflags.InventoryByName(v.Judged); judged != nil && !judged.Enterprise() {
			msg += " has the commands of the pinned bd " + bdPinnedBuildLabel(judged) + " build, but gc cannot admit it"
		} else {
			msg += " has the commands of a pinned bd build, but gc cannot admit it"
		}
		if len(v.Diffs) > 0 {
			msg += ": " + bdVerdictDiffSummary(v)
		}
		return msg
	}
	if c, err := bdflags.CompareBdVersions(v.Version, closest.PinnedVersion()); bdSubsetRuleRefused(v) && err == nil && c > 0 {
		series, _ := bdflags.BdVersionSeries(v.Version)
		msg += " is a later bd " + series + " build than the pinned bd " + label + ", and gc cannot admit it"
		if len(v.Diffs) > 0 {
			msg += ": " + bdVerdictDiffSummary(v)
		}
		return msg
	}
	if c, err := bdflags.CompareBdVersions(v.Version, closest.PinnedVersion()); err == nil && c == 0 {
		msg += " reports " + v.Version + " but its commands differ from the pinned " + label + " build"
		if len(v.Diffs) > 0 {
			msg += ": " + bdVerdictDiffSummary(v)
		}
		return msg
	}
	msg += " matches no bd build gc pins"
	if len(v.Diffs) > 0 {
		msg += "; differences from bd " + label + ": " + bdVerdictDiffSummary(v)
	}
	return msg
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

// bdCapitalize upper-cases the first letter of an ASCII sentence.
func bdCapitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}
