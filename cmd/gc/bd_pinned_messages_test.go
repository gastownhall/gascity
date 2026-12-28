//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/doctor"
)

// mutatedBdTree is the help tree of the named pinned build with mutate
// applied to its commands: what a bd build with that change renders, with
// the same cobra and pflag padding.
func mutatedBdTree(t *testing.T, name string, mutate func(byPath map[string]*bdflags.InventoryCommand)) bdflags.HelpTree {
	t.Helper()
	data, err := json.Marshal(bdflags.InventoryByName(name))
	if err != nil {
		t.Fatal(err)
	}
	var raw bdflags.Inventory
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	byPath := map[string]*bdflags.InventoryCommand{}
	for i := range raw.Commands {
		byPath[raw.Commands[i].Path] = &raw.Commands[i]
	}
	mutate(byPath)
	if data, err = json.Marshal(&raw); err != nil {
		t.Fatal(err)
	}
	inv, err := bdflags.ParseInventory(name+"-mutated", data)
	if err != nil {
		t.Fatal(err)
	}
	return inv.HelpTree()
}

// fiveFlagChanges is a bd 1.5.x that changes five flags gc forwards: two
// defaults, a shorthand, and two removals.
func fiveFlagChanges(byPath map[string]*bdflags.InventoryCommand) {
	set := func(path, flag string, f func(*bdflags.InventoryFlag)) {
		for i := range byPath[path].Local {
			if byPath[path].Local[i].Name == flag {
				f(&byPath[path].Local[i])
			}
		}
	}
	set("list", "limit", func(f *bdflags.InventoryFlag) { f.Default = "100" })
	set("ready", "limit", func(f *bdflags.InventoryFlag) { f.Default = "10" })
	set("ready", "sort", func(f *bdflags.InventoryFlag) { f.Shorthand = "" })
	for _, p := range []string{"show", "update"} {
		c := byPath[p]
		c.Local = slices.DeleteFunc(c.Local, func(f bdflags.InventoryFlag) bool { return f.Name == "watch" || f.Name == "claim" })
	}
}

// writeFakeBdVersion makes the fake tree bd at bin answer a bare `bd
// version` with line, and everything else as before.
func writeFakeBdVersion(t *testing.T, bin, line string) {
	t.Helper()
	if err := os.Rename(bin, bin+".tree"); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$*\" = version ]; then echo %q; exit 0; fi\nexec %q \"$@\"\n", line, bin+".tree")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil { //nolint:gosec // a fake bd
		t.Fatal(err)
	}
}

// stubBdVerdictVersion makes every refused binary report version, so its
// differences are taken against the pinned build of that version.
func stubBdVerdictVersion(t *testing.T, version string) {
	t.Helper()
	prev := bdVerdictVersionProbe
	bdVerdictVersionProbe = func(string, string) string { return version }
	t.Cleanup(func() { bdVerdictVersionProbe = prev })
}

// assertNamesNoInventoryID fails when msg names a pinned inventory by id
// ("bd-1.5.0"), which reads as a match.
func assertNamesNoInventoryID(t *testing.T, what, msg string) {
	t.Helper()
	for _, inv := range bdflags.Inventories() {
		if strings.Contains(msg, inv.Name) {
			t.Errorf("%s names inventory id %q: %s", what, inv.Name, msg)
		}
	}
}

// assertNoRawFlagBlock fails when any line of msg starts as a pflag flag
// block's lines do.
func assertNoRawFlagBlock(t *testing.T, what string, lines ...string) {
	t.Helper()
	for _, msg := range lines {
		for _, line := range strings.Split(msg, "\n") {
			if strings.HasPrefix(line, "  -") || strings.HasPrefix(line, "      --") {
				t.Errorf("%s carries a raw flag block line %q", what, line)
			}
		}
	}
}

func TestBdPinnedVersionListNamesVersionsNewestFirst(t *testing.T) {
	list := bdPinnedVersionList()
	assertNamesNoInventoryID(t, "the pinned list", list)
	if !strings.HasPrefix(list, "bd ") {
		t.Fatalf("list = %q", list)
	}
	last := -1
	for _, inv := range bdOSSPinnedBuilds() {
		label := bdPinnedBuildLabel(inv)
		at := strings.Index(list, label)
		if at < 0 {
			t.Fatalf("list %q does not name %s's version %q", list, inv.Name, label)
		}
		if at < last {
			t.Errorf("list %q is not newest first at %q", list, label)
		}
		last = at
	}
	if want := "bd " + bdOSSPinnedBuilds()[0].PinnedVersion() + ", "; !strings.HasPrefix(list, want) {
		t.Errorf("list %q does not start with the newest build %q", list, want)
	}
	if strings.Contains(list, "Enterprise") {
		t.Errorf("list %q recommends the Enterprise build", list)
	}
}

func TestBdClosestPinned(t *testing.T) {
	newest := bdOSSPinnedBuilds()[0]
	for _, tc := range []struct{ version, want string }{
		{"1.5.3", newest.PinnedVersion()},
		{"1.6.0", newest.PinnedVersion()},
		{"1.4.1", "1.4.2"},
		{"1.4.0", "1.4.0"},
		{"1.3.3", "1.3.4"},
		{"1.2.0", newest.PinnedVersion()},
		{"", newest.PinnedVersion()},
		{"1.x", newest.PinnedVersion()},
		// The pinned Enterprise inventory also reports 1.3.0; an OSS 1.3.0
		// still gets the newest OSS pin of its series.
		{"1.3.0", "1.3.4"},
		{"1.3.4", "1.3.4"},
	} {
		if got := bdPinnedBuildLabel(bdClosestPinned(tc.version)); got != tc.want {
			t.Errorf("bdClosestPinned(%q) = %s, want %s", tc.version, got, tc.want)
		}
	}
}

// TestBdSplitRefusalNamesPinnedVersionsAndThreeDifferences: a later bd
// 1.5.x that changes five flags gc forwards is refused with its version,
// path and short sha256, three one-line differences from the closest pinned
// build plus "(and 2 more; run `gc doctor`)", the pinned builds by version,
// and the closest build to install; never an inventory id, a raw flag block
// or an override.
func TestBdSplitRefusalNamesPinnedVersionsAndThreeDifferences(t *testing.T) {
	newest := bdOSSPinnedBuilds()[0]
	f := newTrustFixture(t, mutatedBdTree(t, newest.Name, fiveFlagChanges))
	writeFakeBdVersion(t, f.bin, "bd version 1.5.3 (dev)")
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	if v.Version != "1.5.3" || v.Closest != newest.Name || v.DiffCount != 5 || len(v.Diffs) != 5 {
		t.Fatalf("verdict = %+v; want version 1.5.3, five differences from %s", v, newest.Name)
	}
	uerr := newBdUninventoriedError(f.bin, v)
	if !errors.Is(uerr, errBdUninventoried) {
		t.Fatal("the error does not wrap errBdUninventoried")
	}
	refusal := bdUninventoriedRefusal(uerr)
	for _, want := range []string{
		"gc bd: refused on this split city: bd 1.5.3 at " + f.bin + " (sha256 " + shortSHA(v.SHA256) + ") matches no bd build gc pins",
		"differences from bd " + newest.PinnedVersion() + ": ",
		`"list": --limit default 50 → 100`,
		"(and 2 more; run `gc doctor`)",
		bdPinnedVersionList(),
		"Install bd " + newest.PinnedVersion() + ",",
		"or have the gc maintainers inventory this build",
		"Nothing was written.",
	} {
		if !strings.Contains(refusal, want) {
			t.Errorf("refusal does not say %q:\n%s", want, refusal)
		}
	}
	shown := 0
	for _, d := range v.Diffs {
		if strings.Contains(refusal, d) {
			shown++
		}
	}
	if shown != bdRefusalDiffLimit {
		t.Errorf("refusal shows %d differences, want %d:\n%s", shown, bdRefusalDiffLimit, refusal)
	}
	if strings.Contains(strings.ToLower(refusal), "override") {
		t.Errorf("refusal mentions an override, which does not exist: %s", refusal)
	}
	if strings.Contains(refusal, "\n") {
		t.Errorf("refusal spans lines: %q", refusal)
	}
	assertNamesNoInventoryID(t, "refusal", refusal)
	assertNoRawFlagBlock(t, "refusal", refusal)
	// The key facts fit the gc_bd.refused event's 400 characters.
	if head := bdTruncateUTF8(refusal, 400); !strings.Contains(head, `"list": --limit default 50 → 100`) {
		t.Errorf("the first difference is past the event's 400 characters: %s", head)
	}
}

// TestBdSplitRefusalWithAnUnreadableVersion compares with the newest pinned
// build and names the binary without a version.
func TestBdSplitRefusalWithAnUnreadableVersion(t *testing.T) {
	newest := bdOSSPinnedBuilds()[0]
	f := newTrustFixture(t, mutatedBdTree(t, newest.Name, func(c map[string]*bdflags.InventoryCommand) {
		c["list"].Local = slices.DeleteFunc(c["list"].Local, func(f bdflags.InventoryFlag) bool { return f.Name == "watch" })
	}))
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" || v.Version != "" || v.Closest != newest.Name {
		t.Fatalf("verdict = %+v, %v; want a refusal against %s with no version", v, err, newest.Name)
	}
	refusal := bdUninventoriedRefusal(newBdUninventoriedError(f.bin, v))
	for _, want := range []string{"refused on this split city: bd at " + f.bin, `"list": --watch is missing`, "Install bd " + newest.PinnedVersion()} {
		if !strings.Contains(refusal, want) {
			t.Errorf("refusal does not say %q:\n%s", want, refusal)
		}
	}
	if strings.Contains(refusal, "more; run") {
		t.Errorf("one difference got a tail: %s", refusal)
	}
}

// TestBdSplitRefusalOfAnUndeterminedTree names the pinned builds by version
// when gc could not judge the binary at all.
func TestBdSplitRefusalOfAnUndeterminedTree(t *testing.T) {
	refusal := bdUninventoriedRefusal(fmt.Errorf("checking /opt/bd's command tree: %w", errors.New("the walk exceeded 2m0s")))
	for _, want := range []string{"the walk exceeded", bdPinnedVersionList(), "gc doctor", "install bd " + bdOSSPinnedBuilds()[0].PinnedVersion()} {
		if !strings.Contains(refusal, want) {
			t.Errorf("refusal does not say %q:\n%s", want, refusal)
		}
	}
	assertNamesNoInventoryID(t, "refusal", refusal)
}

// TestBdDoctorShowsTwentyOneLineDifferences: doctor details carry up to 20
// one-line differences per binary and "(and N more)", never a raw flag
// block, and the fix hint names the pinned builds by version.
func TestBdDoctorShowsTwentyOneLineDifferences(t *testing.T) {
	c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
	pinBdBuildInfoForTest(t)
	cfg, err := loadBdPassthroughConfig(c.city, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	newest := bdOSSPinnedBuilds()[0]
	// A new local flag on every top-level command: one difference each.
	tree := mutatedBdTree(t, newest.Name, func(byPath map[string]*bdflags.InventoryCommand) {
		for p, c := range byPath {
			if p != "" && !strings.Contains(p, " ") && !c.DisableFlagParsing {
				c.Local = append(c.Local, bdflags.InventoryFlag{Name: "zz-new", Type: "bool", Default: "false", NoOptDefVal: "true", Usage: "a new flag"})
			}
		}
	})
	bin := filepath.Join(c.bin, "bd")
	writeFakeTreeBd(t, bin, filepath.Join(c.scratch, "help"), filepath.Join(c.scratch, "log"), tree)
	writeFakeBdVersion(t, bin, "bd version 1.5.1 (dev)")
	r := newBdInventoryCheck(c.city, cfg).Run(&doctor.CheckContext{CityPath: c.city})
	if r.Status != doctor.StatusError || len(r.Details) != 1+bdDoctorDiffLimit+1 {
		t.Fatalf("doctor = %+v; want a header, %d differences and a tail", r, bdDoctorDiffLimit)
	}
	if want := "bd 1.5.1 at " + bin; !strings.Contains(r.Details[0], want) || !strings.Contains(r.Details[0], "differences from bd "+newest.PinnedVersion()) {
		t.Errorf("header %q does not name %q and the closest build", r.Details[0], want)
	}
	for _, d := range r.Details[1 : 1+bdDoctorDiffLimit] {
		if !strings.HasPrefix(d, "  ") || !strings.HasSuffix(d, ": adds --zz-new") {
			t.Errorf("detail %q is not a one-line difference", d)
		}
	}
	if tail := r.Details[len(r.Details)-1]; !regexp.MustCompile(`^  \(and \d+ more\)$`).MatchString(tail) {
		t.Errorf("tail = %q", tail)
	}
	assertNoRawFlagBlock(t, "doctor details", r.Details...)
	for _, d := range append(r.Details, r.FixHint) {
		assertNamesNoInventoryID(t, "doctor", d)
	}
	if !strings.Contains(r.FixHint, bdPinnedVersionList()) {
		t.Errorf("fix hint %q does not name the pinned builds", r.FixHint)
	}
	// The cached verdict keeps the first 20 differences and their total.
	v, err := resolveBdInventory(c.city, bin, bdTrustOpts{})
	if err != nil || v.Source != "cache" || len(v.Diffs) != bdDoctorDiffLimit || v.DiffCount <= bdDoctorDiffLimit {
		t.Errorf("cached verdict = %d differences of %d (%s, %v); want %d of more", len(v.Diffs), v.DiffCount, v.Source, err, bdDoctorDiffLimit)
	}
}

// TestBdTrustRejudgesAnOldFormatRefusal: a refusal cached by an older gc
// (raw flag blocks against every inventory) is walked again, not shown.
func TestBdTrustRejudgesAnOldFormatRefusal(t *testing.T) {
	newest := bdOSSPinnedBuilds()[0]
	f := newTrustFixture(t, mutatedBdTree(t, newest.Name, fiveFlagChanges))
	id, _ := statBdBinary(f.bin)
	sum, _ := fileSHA256(f.bin)
	old := bdTrustVerdict{SHA256: sum, Diffs: []string{newest.Name + `: "list" flags differ:` + "\n--- pinned\n  -n, --limit int   (default 50)"}}
	saveBdTrustCache(f.city, bdTrustCache{Entries: []bdTrustCacheEntry{{bdBinaryID: id, InventorySet: bdflags.InventorySetFingerprint(), CheckedAt: time.Now(), bdTrustVerdict: old}}})
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Source != "walk" || v.Closest != newest.Name {
		t.Fatalf("verdict over an old-format refusal = %+v, %v; want a fresh walk", v, err)
	}
	assertNoRawFlagBlock(t, "verdict", v.Diffs...)
	if v, err = resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "cache" {
		t.Fatalf("the rewritten refusal was not cached: %+v, %v", v, err)
	}
}

// TestInitSplitBDRemedyMatrix: gc init's hold names exact pinned builds by
// what the bd reports.
func TestInitSplitBDRemedyMatrix(t *testing.T) {
	oss := bdOSSPinnedBuilds()
	newest, oldest := oss[0].PinnedVersion(), oss[len(oss)-1].PinnedVersion()
	for _, tc := range []struct{ name, version, want string }{
		{"older than the oldest pinned build", "1.3.1", "upgrade bd to " + newest},
		{"a prerelease of the oldest pinned build", oldest + "-rc.1", "upgrade bd to " + newest},
		{"newer than every pinned build", "1.6.0", "install bd " + newest},
		{"a later patch of the newest series", "1.5.3", "install bd " + newest},
		{"same series, unmatched", "1.4.1", "install bd 1.4.2"},
		{"unreadable", "", "install a bd build gc pins: " + bdPinnedVersionList()},
		{"unorderable", "1.x", "install a bd build gc pins: " + bdPinnedVersionList()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := initSplitBDRemedy(tc.version)
			if !strings.Contains(got, tc.want) || !strings.Contains(got, "gc storage migrate") {
				t.Errorf("initSplitBDRemedy(%q) = %q; want it to say %q", tc.version, got, tc.want)
			}
			if strings.Contains(got, "or later") {
				t.Errorf("initSplitBDRemedy(%q) = %q still says \"or later\"", tc.version, got)
			}
			assertNamesNoInventoryID(t, "remedy", got)
		})
	}
}

// TestInitSplitHoldNamesPinnedVersions: the hold for a bd matching no pinned
// tree names the pinned builds by version, never by inventory id.
func TestInitSplitHoldNamesPinnedVersions(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_SESSION", "")
	initStorageFakeBD(t)
	stubInitBDVersion(t, "bd version 1.5.3 (dev)")
	stubInitSplitBDJudge(t, "", nil)
	notice := splitBDFloorHold().notice()
	for _, want := range []string{"bd v1.5.3", "gc pins " + bdPinnedVersionList(), "install bd " + bdOSSPinnedBuilds()[0].PinnedVersion()} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice %q does not say %q", notice, want)
		}
	}
	assertNamesNoInventoryID(t, "notice", notice)
}

// TestBdOSS130GetsAnOSSPin: an OSS bd reporting 1.3.0 (the
// version the pinned Enterprise inventory reports) is compared with, and
// told to install, an OSS pin in the refusal, doctor and init messages;
// none of them names the Enterprise build.
func TestBdOSS130GetsAnOSSPin(t *testing.T) {
	enterprise := bdflags.InventoryByName("bd-1.3.0-enterprise-77612097cec0")
	if enterprise == nil || enterprise.PinnedVersion() != "1.3.0" {
		t.Fatal("the pinned Enterprise inventory no longer reports 1.3.0; this test needs a coinciding version")
	}
	oss := bdflags.InventoryByName("bd-1.3.2")
	tree := withoutFlag(oss.HelpTree(), "update", "--claim")

	// gc bd's refusal.
	f := newTrustFixture(t, tree)
	writeFakeBdVersion(t, f.bin, "bd version 1.3.0 (f45b249ce: HEAD@f45b249ce6b4)")
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" || v.Version != "1.3.0" || v.Closest == enterprise.Name {
		t.Fatalf("verdict = %+v, %v; want a refusal against an OSS pin", v, err)
	}
	refusal := bdUninventoriedRefusal(newBdUninventoriedError(f.bin, v))
	if !strings.Contains(refusal, "Install bd 1.3.4,") || strings.Contains(refusal, "Enterprise") {
		t.Errorf("refusal for OSS 1.3.0 = %s; want install bd 1.3.4 and no Enterprise build", refusal)
	}

	// A build-info failure on the Enterprise tree is not answered with the
	// Enterprise build either.
	bi := bdBuildInfoRefusal(f.city, f.bin, v.SHA256, enterprise, errors.New("built with pflag v9"))
	if bi.Closest == enterprise.Name || strings.Contains(bdUninventoriedRefusal(newBdUninventoriedError(f.bin, bi)), "Enterprise") {
		t.Errorf("build-info refusal names the Enterprise build: %+v", bi)
	}

	// gc doctor.
	c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
	pinBdBuildInfoForTest(t)
	cfg, err := loadBdPassthroughConfig(c.city, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(c.bin, "bd")
	writeFakeTreeBd(t, bin, filepath.Join(c.scratch, "help"), filepath.Join(c.scratch, "log"), tree)
	writeFakeBdVersion(t, bin, "bd version 1.3.0 (f45b249ce: HEAD@f45b249ce6b4)")
	r := newBdInventoryCheck(c.city, cfg).Run(&doctor.CheckContext{CityPath: c.city})
	if r.Status != doctor.StatusError || !strings.Contains(r.Details[0], "differences from bd 1.3.4:") {
		t.Errorf("doctor = %+v; want differences from OSS 1.3.4", r)
	}
	for _, d := range append(r.Details, r.FixHint) {
		if strings.Contains(d, "Enterprise") {
			t.Errorf("doctor names the Enterprise build: %q", d)
		}
	}

	// gc init.
	for _, judged := range []string{"", oss.Name} {
		t.Run("init judged "+judged, func(t *testing.T) {
			t.Setenv("GC_BEADS", "bd")
			t.Setenv("GC_SESSION", "")
			initStorageFakeBD(t)
			stubInitBDVersion(t, "bd version 1.3.0 (f45b249ce: HEAD@f45b249ce6b4)")
			stubInitSplitBDJudge(t, judged, nil)
			notice := splitBDFloorHold().notice()
			if notice == "" || strings.Contains(notice, "Enterprise") {
				t.Errorf("init notice for OSS 1.3.0 = %q; want a hold naming no Enterprise build", notice)
			}
		})
	}
}

// TestBdVerdictClosestNeverNamesTheEnterpriseBuild: a verdict that names
// the pinned Enterprise build (written before this gc stopped recommending
// it) is answered with the closest OSS pin.
func TestBdVerdictClosestNeverNamesTheEnterpriseBuild(t *testing.T) {
	v := bdTrustVerdict{Closest: "bd-1.3.0-enterprise-77612097cec0", Version: "1.3.0", Diffs: []string{"build info: built with pflag v9"}, DiffCount: 1}
	if got := bdVerdictClosest(v); got.Enterprise() || got.PinnedVersion() != "1.3.4" {
		t.Errorf("bdVerdictClosest = %s, want OSS 1.3.4", got.Name)
	}
	if msg := bdUninventoriedRefusal(newBdUninventoriedError("/opt/bd", v)); strings.Contains(msg, " Enterprise") {
		t.Errorf("refusal names the Enterprise build: %s", msg)
	}
}
