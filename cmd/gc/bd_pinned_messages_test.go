//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
	bdVerdictVersionProbe = func(context.Context, string, string) (string, error) { return version, nil }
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
	supported := bdSupportedPinnedBuilds()
	labels := make([]string, 0, len(supported))
	for _, inv := range supported {
		labels = append(labels, inv.PinnedVersion())
		if c, _ := bdflags.CompareBdVersions(inv.PinnedVersion(), bdSupportedMin); c < 0 {
			t.Errorf("%s is below the supported bd range", inv.PinnedVersion())
		}
		if c, _ := bdflags.CompareBdVersions(inv.PinnedVersion(), bdSupportedMaxExclusive); c >= 0 {
			t.Errorf("%s is above the supported bd range", inv.PinnedVersion())
		}
	}
	if want := "bd 1.5.0-rc.2, 1.4.2 or 1.4.0"; list != want || strings.Join(labels, ",") != "1.5.0-rc.2,1.4.2,1.4.0" {
		t.Errorf("list = %q (%v), want %q", list, labels, want)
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
// 1.5.x that changes five flags gc forwards is refused by the pinned-subset
// rule with its version, path and short sha256, the pinned build of its
// series, three one-line reasons plus "(and 2 more; run `gc doctor`)", the
// pinned builds by version, the closest build to install, and the override
// command for its exact digest; never an inventory id or a raw flag block.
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
		"gc bd: refused on this split city: bd 1.5.3 at " + f.bin + " (sha256 " + shortSHA(v.SHA256) + ") is a later bd 1.5 build than the pinned bd " + newest.PinnedVersion() + ", and gc cannot admit it: ",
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
	// A later build of the pinned series offers the override for its full
	// digest, after the install remedy.
	if !strings.Contains(refusal, "accept this exact build from a terminal with `gc storage vouch-bd --override --sha256 "+v.SHA256+"` (run it with --dry-run first") {
		t.Errorf("refusal does not offer the override: %s", refusal)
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
	for _, want := range []string{"refused on this split city: bd at " + f.bin, `"list": --watch is missing`, "Install a bd build gc supports: " + bdPinnedVersionList()} {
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
	for _, want := range []string{"the walk exceeded", "gc doctor", "install a bd build gc supports: " + bdPinnedVersionList()} {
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
	// A newer series than any pin: the pinned-subset rule does not apply,
	// so the binary is refused (a 1.5.x build with only these additions
	// would be admitted; TestBdDoctorWarnsAboutASubsetAdmission).
	writeFakeBdVersion(t, bin, "bd version 1.6.1 (dev)")
	r := newBdInventoryCheck(c.city, cfg).Run(&doctor.CheckContext{CityPath: c.city})
	if r.Status != doctor.StatusError || len(r.Details) != 2+bdDoctorDiffLimit+1 {
		t.Fatalf("doctor = %+v; want a header, the scope gate's line, %d differences and a tail", r, bdDoctorDiffLimit)
	}
	if want := "bd 1.6.1 at " + bin; !strings.Contains(r.Details[0], want) || !strings.Contains(r.Details[0], "differences from bd "+newest.PinnedVersion()) {
		t.Errorf("header %q does not name %q and the closest build", r.Details[0], want)
	}
	if want := "  (gc pins no bd build of the series it reports, so only an exact match admits it)"; r.Details[1] != want {
		t.Errorf("gate line %q, want %q", r.Details[1], want)
	}
	for _, d := range r.Details[2 : 2+bdDoctorDiffLimit] {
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
		{"newer series than every pinned build", "1.6.0", "install bd " + newest + " or upgrade gc"},
		{"a later patch of the newest series", "1.5.3", "install bd " + newest},
		{"same series, unmatched", "1.4.1", "install bd 1.4.2"},
		{"exactly a pinned version, unmatched", "1.4.2", "install the released bd 1.4.2"},
		// 1.3.x pins are admitted on an exact tree but outside the range
		// gc supports, so a remedy never names one.
		{"a 1.3 build below the supported range", "1.3.3", "upgrade bd to " + newest},
		{"OSS 1.3.0", "1.3.0", "upgrade bd to " + newest},
		{"unreadable", "", "install a bd build gc supports: " + bdPinnedVersionList()},
		{"unorderable", "1.x", "install a bd build gc supports: " + bdPinnedVersionList()},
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
	for _, want := range []string{"bd v1.5.3", "gc supports " + bdPinnedVersionList(), "install bd " + bdOSSPinnedBuilds()[0].PinnedVersion()} {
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
	if !strings.Contains(refusal, "Upgrade bd to "+bdOSSPinnedBuilds()[0].PinnedVersion()+",") || strings.Contains(refusal, "Enterprise") || strings.Contains(refusal, "Install bd 1.3") {
		t.Errorf("refusal for OSS 1.3.0 = %s; want upgrade to the newest supported pin and no Enterprise build", refusal)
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

// TestBdVersionProbeRunsInTheWalkSandbox pins the `bd version` probe's
// environment, working directory and process handling: exactly the walk's
// sandbox environment (bd's metrics opt-outs set, BEADS_DIR an empty scratch
// directory, nothing from the caller), the scratch directory as cwd, and a
// timed-out probe killed with its whole process group.
func TestBdVersionProbeRunsInTheWalkSandbox(t *testing.T) {
	// The probe's `pwd` prints the physical path, so resolve the temp dir
	// first: on macOS t.TempDir() is under /var, a symlink to /private/var.
	city, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bd")
	dump := filepath.Join(dir, "dump")
	writeScriptBd(t, bin, fmt.Sprintf("env | sort > %q\npwd > %q.cwd\n[ -d \"$BEADS_DIR\" ] && [ -z \"$(ls -A \"$BEADS_DIR\")\" ] && echo empty > %q.beads\necho 'bd version 1.5.3 (dev)'\n", dump, dump, dump))
	t.Setenv("BD_DISABLE_METRICS", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("BEADS_DIR", city)
	t.Setenv("GC_PROBE_LEAK", "1")
	if got, err := bdVerdictVersionProbe(context.Background(), city, bin); got != "1.5.3" || err != nil {
		t.Fatalf("probe = %q, %v; want 1.5.3", got, err)
	}
	cwdData, err := os.ReadFile(dump + ".cwd")
	if err != nil {
		t.Fatal(err)
	}
	cwd := strings.TrimSpace(string(cwdData))
	if want := filepath.Join(city, ".gc", "cache", "tmp"); filepath.Dir(cwd) != want || !strings.HasPrefix(filepath.Base(cwd), "bd-walk-") {
		t.Errorf("probe cwd = %q, want a bd-walk- scratch directory under %s", cwd, want)
	}
	envData, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(string(envData)), "\n") {
		// The shell itself adds these.
		if k, _, _ := strings.Cut(line, "="); k == "PWD" || k == "SHLVL" || k == "_" || k == "OLDPWD" {
			continue
		}
		got = append(got, line)
	}
	want := bdSandboxEnv(cwd)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("probe environment =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	for _, need := range []string{"BD_DISABLE_METRICS=1", "DO_NOT_TRACK=1", "BD_DISABLE_EVENT_FLUSH=1", "BEADS_DIR=" + filepath.Join(cwd, bdSandboxNoBeadsDir)} {
		if !slices.Contains(want, need) {
			t.Errorf("the sandbox environment lacks %s", need)
		}
	}
	if _, err := os.Stat(dump + ".beads"); err != nil {
		t.Errorf("BEADS_DIR was not an existing empty directory: %v", err)
	}

	// A probe that hangs is killed with its process group: a child it
	// started does not outlive it.
	pidFile := filepath.Join(dir, "child.pid")
	writeScriptBd(t, bin, fmt.Sprintf("sleep 300 &\necho $! > %q\nwait\n", pidFile))
	prev := bdWalkCommandTimeout
	bdWalkCommandTimeout = 500 * time.Millisecond
	t.Cleanup(func() { bdWalkCommandTimeout = prev })
	// It did not run to completion, so it is an error, not an unreadable
	// version.
	if got, err := bdVerdictVersionProbe(context.Background(), city, bin); got != "" || err == nil {
		t.Fatalf("a hung probe = %q, %v; want none, and an error", got, err)
	}
	pidData, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	if err != nil {
		t.Fatal(err)
	}
	// The group was SIGKILLed before the probe returned: the child is gone,
	// or a zombie awaiting its new parent's reap, within moments. Spin
	// briefly rather than sleep a fixed interval.
	deadline := time.Now().Add(5 * time.Second)
	for bdTestProcessAlive(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the hung probe's child %d outlived it", pid)
		}
		runtime.Gosched()
	}
}

// bdTestProcessAlive reports whether pid is a live process: present and not
// a zombie (/proc/<pid>/stat state Z), else whether it still takes signals
// where there is no /proc.
func bdTestProcessAlive(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		if _, statErr := os.Stat("/proc/self/stat"); statErr == nil {
			return false
		}
		return syscall.Kill(pid, 0) == nil
	}
	// The state follows the parenthesized command name.
	if i := strings.LastIndexByte(string(data), ')'); i >= 0 && i+2 < len(data) {
		return data[i+2] != 'Z'
	}
	return true
}

// TestBdBuildInfoRefusalNamesVersionsNotIDs runs the real build-info check
// on a bd built with another pflag, matching the pinned Enterprise tree: the
// refusal uses the parser-drift wording, names versions only (never an
// inventory id, in any case) and never the Enterprise build.
func TestBdBuildInfoRefusalNamesVersionsNotIDs(t *testing.T) {
	enterprise := bdflags.InventoryByName("bd-1.3.0-enterprise-77612097cec0")
	f := newTrustFixture(t, enterprise.HelpTree())
	bdBuildInfoCheck = func(_ string, inv *bdflags.Inventory) error {
		return checkBdBuildInfo(&debug.BuildInfo{Path: "github.com/steveyegge/beads/cmd/bd", Deps: []*debug.Module{
			{Path: "github.com/spf13/cobra", Version: inv.Provenance.CobraVersion, Sum: bdflags.VettedParsers()[0].Sum},
			{Path: "github.com/spf13/pflag", Version: "v1.0.11"},
		}}, inv)
	}
	stubBdVerdictVersion(t, "1.5.3")
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" {
		t.Fatalf("verdict = %+v, %v; want a build-info refusal", v, err)
	}
	refusal := bdUninventoriedRefusal(newBdUninventoriedError(f.bin, v))
	want := "built with pflag v1.0.11; gc parses with " + enterprise.Provenance.PflagVersion + "; install a bd built with " + enterprise.Provenance.PflagVersion + " or upgrade gc"
	if !strings.Contains(refusal, want) {
		t.Errorf("refusal does not say %q:\n%s", want, refusal)
	}
	lower := strings.ToLower(refusal)
	for _, inv := range bdflags.Inventories() {
		if strings.Contains(lower, strings.ToLower(inv.Name)) {
			t.Errorf("refusal names inventory id %s: %s", inv.Name, refusal)
		}
	}
	if strings.Contains(lower, "enterprise") || strings.Contains(lower, "inventory bd-") {
		t.Errorf("refusal names the Enterprise build or an inventory: %s", refusal)
	}
}

// TestBdVouchRefusalNamesVersionsNotIDs: gc storage vouch-bd's refusal of a
// binary matching nothing names the closest pinned build by version.
func TestBdVouchRefusalNamesVersionsNotIDs(t *testing.T) {
	c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
	pinBdBuildInfoForTest(t)
	cfg, err := loadBdPassthroughConfig(c.city, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(c.bin, "bd")
	writeFakeTreeBd(t, bin, filepath.Join(c.scratch, "help"), filepath.Join(c.scratch, "log"), withoutFlag(bdflags.InventoryByName("bd-1.4.2").HelpTree(), "update", "--claim"))
	stubBdVerdictVersion(t, "1.4.1")
	_, err = vouchBdForScope(c.city, bdCityScopeTarget(c.city, cfg))
	if err == nil {
		t.Fatal("vouch-bd vouched for a tree matching nothing")
	}
	msg := err.Error()
	for _, want := range []string{"refusing to vouch", "bd 1.4.1 at " + bin, "differences from bd 1.4.2: ", `"update": --claim is missing`, "gc supports " + bdPinnedVersionList()} {
		if !strings.Contains(msg, want) {
			t.Errorf("vouch refusal does not say %q: %s", want, msg)
		}
	}
	lower := strings.ToLower(msg)
	for _, inv := range bdflags.Inventories() {
		if strings.Contains(lower, strings.ToLower(inv.Name)) {
			t.Errorf("vouch refusal names inventory id %s: %s", inv.Name, msg)
		}
	}
	assertNoRawFlagBlock(t, "vouch refusal", msg)
}

// TestBdTrustRefusesADuplicatedListing: a bd whose root help lists a
// command twice matches no pinned build, end to end.
func TestBdTrustRefusesADuplicatedListing(t *testing.T) {
	oss := bdflags.InventoryByName("bd-1.5.0")
	tree := bdflags.HelpTree{}
	for p, v := range oss.HelpTree() {
		tree[p] = v
	}
	root := tree[""]
	root.Subcommands = slices.Sorted(slices.Values(append(slices.Clone(root.Subcommands), "show")))
	tree[""] = root
	f := newTrustFixture(t, tree)
	stubBdVerdictVersion(t, oss.PinnedVersion())
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	// The binary reports the pinned version, so the pinned-subset rule
	// judges it too, and its duplicate-word check refuses it.
	if want := `identity: "show" is listed twice under "bd": bd runs whichever was registered first`; !slices.Contains(v.Diffs, want) {
		t.Errorf("diffs = %q, want %q", v.Diffs, want)
	}
	// Below the pin the subset rule does not apply, and the exact
	// comparison names the listing.
	stubBdVerdictVersion(t, "1.5.0-rc.1")
	if err := os.Remove(bdTrustCachePath(f.city)); err != nil {
		t.Fatal(err)
	}
	v, err = resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	if want := `bd: lists subcommand "show" 2 times; the pinned build lists it 1`; !slices.Contains(v.Diffs, want) {
		t.Errorf("diffs = %q, want %q", v.Diffs, want)
	}
}
