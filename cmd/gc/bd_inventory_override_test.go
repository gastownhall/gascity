//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// The operator override end to end: a split city whose bd is the in-process
// fake (a mutated mirror of a pinned inventory under cobra's ExecuteC),
// overridden with `gc storage vouch-bd --override` (overrideBdForScope) and
// admitted by gc bd (bdAdmissionForScope) with its quarantine.

// overrideCity is a split city (a city scope and a bound rig, frontend)
// whose bd answers as the in-process fake.
type overrideCity struct {
	city   bdParityCity
	cfg    *config.City
	bin    string
	target execStoreTarget
	calls  *atomic.Int64
}

// newOverrideCity serves inv's mirror, mutated (and its outputs rewritten by
// post), as the city's bd, reporting version, from a terminal and outside
// any agent session.
func newOverrideCity(t *testing.T, inv *bdflags.Inventory, mutate bdMirrorMutation, post func([]string, string) string, version string) overrideCity {
	t.Helper()
	c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
	pinBdBuildInfoForTest(t)
	stubBdVerdictVersion(t, version)
	cfg, err := loadBdPassthroughConfig(c.city, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	calls := &atomic.Int64{}
	prevRunner, prevTTY, prevEnt := bdWalkRunnerFor, bdOverrideStdinIsTerminal, bdIsEnterpriseBuild
	bdWalkRunnerFor = inProcessBd(inv, mutate, post, calls)
	bdOverrideStdinIsTerminal = func() bool { return true }
	bdIsEnterpriseBuild = func(string) bool { return false }
	t.Cleanup(func() { bdWalkRunnerFor, bdOverrideStdinIsTerminal, bdIsEnterpriseBuild = prevRunner, prevTTY, prevEnt })
	for _, k := range []string{"GC_AGENT", "GC_SESSION_ID", "GC_ALIAS"} {
		t.Setenv(k, "")
	}
	return overrideCity{city: c, cfg: cfg, bin: filepath.Join(c.bin, "bd"), target: bdCityScopeTarget(c.city, cfg), calls: calls}
}

func (o overrideCity) sum(t *testing.T) string {
	t.Helper()
	sum, err := fileSHA256(o.bin)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// run is `gc storage vouch-bd --override --sha256 <the binary's digest>`.
func (o overrideCity) run(t *testing.T, req bdOverrideRequest) (string, error) {
	t.Helper()
	if req.sha256 == "" {
		req.sha256 = o.sum(t)
	}
	var out bytes.Buffer
	err := overrideBdForScope(o.city.city, o.target, req, &out)
	return out.String(), err
}

// admission is gc bd's admission of the city's bd.
func (o overrideCity) admission(t *testing.T) (bdSplitAdmission, error) {
	t.Helper()
	return bdAdmissionForScope(o.city.city, o.cfg, o.target)
}

func (o overrideCity) mustAdmit(t *testing.T) bdSplitAdmission {
	t.Helper()
	a, err := o.admission(t)
	if err != nil {
		t.Fatalf("gc bd refuses the overridden build: %v", err)
	}
	if a.match != bdMatchOverride || a.quarantine.empty() {
		t.Fatalf("admission = %+v; want an override with a quarantine", a)
	}
	return a
}

func (o overrideCity) events(t *testing.T) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(o.city.city, ".gc", "events.jsonl"))
	return string(data)
}

// The mutations the tests use, each of the 1.5.1 mirror.
var (
	// The pinned-subset rule refuses close's -r shorthand removed (S5).
	mutReasonShorthand bdMirrorMutation = func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Shorthand = ""
	}
	// close's hidden -m/--message reused as a visible bool -m, --merge (S7).
	mutMergeReusesM bdMirrorMutation = func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		replaceFlags(cmds["close"], func(f *pflag.Flag) bool { return f.Name != "message" }, func(fs *pflag.FlagSet) {
			fs.String("message", "", "Reason")
			fs.Lookup("message").Hidden = true
			fs.BoolP("merge", "m", false, "Merge")
		})
	}
	// A new root bool named like show's --as-of (S6′).
	mutRootAsOf bdMirrorMutation = func(root *cobra.Command, _ map[string]*cobra.Command) {
		root.Flags().Bool("as-of", false, "Read as of a time")
	}
	// A new subcommand under comments, which gc bd forwards (S3).
	mutCommentsChild bdMirrorMutation = func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["comments"].AddCommand(newChild("zz"))
	}
	// A child of graph stopped parsing flags and gained an alias (Case E).
	mutGraphCheckDFP bdMirrorMutation = func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["graph check"].DisableFlagParsing = true
		cmds["graph check"].Aliases = append(cmds["graph check"].Aliases, "foo")
	}
	// list's --parent, which mol burn's judge reads with, gains a shorthand.
	mutListParent bdMirrorMutation = func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["list"].Flags().Lookup("parent").Shorthand = "P"
	}
	// A new root command with a store-shaped name: the walk would stop at
	// the root without an override.
	mutStoreCommand bdMirrorMutation = func(root *cobra.Command, _ map[string]*cobra.Command) {
		root.AddCommand(newChild("store-sync"))
	}
)

func combine(ms ...bdMirrorMutation) bdMirrorMutation {
	return func(root *cobra.Command, cmds map[string]*cobra.Command) {
		for _, m := range ms {
			m(root, cmds)
		}
	}
}

// TestBdOverrideAcceptsAndRefuses: an override is accepted only for a later
// OSS build of a supported pinned series, at or above its pin, with gc's
// cobra and pflag, that the pinned-subset rule refused, named by its own
// full digest, from a terminal outside any agent session; every refusal
// writes nothing.
func TestBdOverrideAcceptsAndRefuses(t *testing.T) {
	reworded := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
	}
	for _, tc := range []struct {
		name    string
		inv     string
		mutate  bdMirrorMutation
		version string
		setup   func(t *testing.T)
		sha     string
		dryRun  bool
		want    string // "" accepts
	}{
		{name: "accepted", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3"},
		{name: "accepted in the 1.4 series", inv: "bd-1.4.2", mutate: mutReasonShorthand, version: "1.4.5"},
		{name: "a digest that is not the binary's", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", sha: strings.Repeat("ab", 32), want: "is not the digest of"},
		{name: "GC_AGENT set", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", setup: func(t *testing.T) { t.Setenv("GC_AGENT", "mayor") }, want: "GC_AGENT is set"},
		{name: "GC_SESSION_ID set", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", setup: func(t *testing.T) { t.Setenv("GC_SESSION_ID", "s-1") }, want: "GC_SESSION_ID is set"},
		{name: "GC_ALIAS set", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", setup: func(t *testing.T) { t.Setenv("GC_ALIAS", "deacon") }, want: "GC_ALIAS is set"},
		{name: "stdin not a terminal", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", setup: func(_ *testing.T) {
			bdOverrideStdinIsTerminal = func() bool { return false }
		}, want: "stdin is not a terminal"},
		{name: "parser drift", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", setup: func(_ *testing.T) {
			bdBuildInfoCheck = func(_ string, inv *bdflags.Inventory) error {
				return checkBdBuildInfo(&debug.BuildInfo{Path: "github.com/steveyegge/beads/cmd/bd", Deps: []*debug.Module{
					{Path: "github.com/spf13/cobra", Version: "v1.10.2", Sum: bdflags.VettedParsers()[0].Sum},
					{Path: "github.com/spf13/pflag", Version: "v1.0.11"},
				}}, inv)
			}
		}, want: "build info: built with pflag v1.0.11"},
		{name: "parser drift, dry run", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", dryRun: true, setup: func(_ *testing.T) {
			bdBuildInfoCheck = func(string, *bdflags.Inventory) error {
				return fmt.Errorf("built with cobra v1.10.3; gc parses with v1.10.2")
			}
		}, want: "build info: built with cobra v1.10.3"},
		{name: "a newer series", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.6.0", want: "an override needs a build in a supported pinned series"},
		{name: "below the pin", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.0-rc.1", want: "an override needs a build in a supported pinned series"},
		{name: "an older, unsupported series", inv: "bd-1.3.4", mutate: mutReasonShorthand, version: "1.3.5", want: "a bd series gc admits on an exact match only"},
		{name: "unreadable version", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "", want: "gc cannot read the version it reports"},
		{name: "an Enterprise build", inv: "bd-1.5.1", mutate: mutMergeReusesM, version: "1.5.3", setup: func(_ *testing.T) {
			bdIsEnterpriseBuild = func(string) bool { return true }
		}, want: "it is an Enterprise build, which gc admits on an exact match only"},
		{name: "an exact match", inv: "bd-1.5.1", version: "1.5.1", want: "nothing to override: gc bd already admits"},
		{name: "a subset match", inv: "bd-1.5.1", mutate: reworded, version: "1.5.3", want: "nothing to override: gc bd already admits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newOverrideCity(t, bdflags.InventoryByName(tc.inv), tc.mutate, nil, tc.version)
			if tc.setup != nil {
				tc.setup(t)
			}
			out, err := o.run(t, bdOverrideRequest{sha256: tc.sha, note: "accepted for the rollout", dryRun: tc.dryRun})
			overrides, _ := loadBdOverrides(o.city.city)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("override refused: %v\n%s", err, out)
				}
				if len(overrides) != 1 || !strings.Contains(o.events(t), bdOverrideWrittenEvent) {
					t.Fatalf("overrides = %+v; events:\n%s", overrides, o.events(t))
				}
				o.mustAdmit(t)
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("override = %v (%s); want a refusal saying %q", err, out, tc.want)
			}
			if len(overrides) != 0 || strings.Contains(o.events(t), bdOverrideWrittenEvent) {
				t.Fatalf("a refused override wrote %+v; events:\n%s", overrides, o.events(t))
			}
			if _, err := o.admission(t); err == nil && tc.version != "1.5.1" && !strings.HasPrefix(tc.name, "a subset") {
				t.Fatal("gc bd admits a build whose override was refused")
			}
		})
	}
}

// TestBdOverrideDryRunWritesNothing: --dry-run prints the quarantine the
// override would apply now and the reasons, writes no record and no event,
// and admits nothing; it reads only, so it needs no terminal.
func TestBdOverrideDryRunWritesNothing(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	bdOverrideStdinIsTerminal = func() bool { return false }
	t.Setenv("GC_AGENT", "mayor")
	out, err := o.run(t, bdOverrideRequest{dryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	for _, want := range []string{
		"is refused by the pinned-subset rule against bd 1.5.1 because:",
		`"close": new flag --merge reuses -m, the shorthand of pinned --message`,
		"`close -m`: flag changed from the pinned 1.5.1",
		"dry run: no record or event was written",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(bdOverridePath(o.city.city)); !os.IsNotExist(err) {
		t.Fatalf("the dry run wrote %s: %v", bdOverridePath(o.city.city), err)
	}
	if strings.Contains(o.events(t), bdOverrideWrittenEvent) {
		t.Fatalf("the dry run recorded an event:\n%s", o.events(t))
	}
	if _, err := o.admission(t); err == nil {
		t.Fatal("gc bd admits the build after a dry run")
	}
}

// TestBdOverrideWritesTheRecordAndEvent: the record holds the path, digest,
// reported version, series inventory, note, time, who and the reasons;
// the gc_bd.override_written event says so; the cache then holds the
// override verdict for that path; and gc bd admits the build with its
// quarantine, refusing what it changed in one line.
func TestBdOverrideWritesTheRecordAndEvent(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	t.Setenv("BEADS_ACTOR", "operator-1")
	before := time.Now().Add(-time.Second)
	out, err := o.run(t, bdOverrideRequest{note: "accepted for the rollout"})
	if err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	id, _ := statBdBinary(o.bin)
	overrides, err := loadBdOverrides(o.city.city)
	if err != nil || len(overrides) != 1 {
		t.Fatalf("overrides = %+v, %v", overrides, err)
	}
	r := overrides[0]
	if r.BinaryPath != id.Path || r.SHA256 != o.sum(t) || r.Version != "1.5.3" || r.SeriesInventory != "bd-1.5.1" || r.Note != "accepted for the rollout" || r.WrittenBy != "operator-1" || r.WrittenAt.Before(before) || len(r.Reasons) == 0 {
		t.Fatalf("record = %+v", r)
	}
	ev := o.events(t)
	if !strings.Contains(ev, `"type":"`+bdOverrideWrittenEvent+`"`) || !strings.Contains(ev, r.SHA256) || !strings.Contains(ev, `"pinned_version":"1.5.1"`) {
		t.Fatalf("no %s event naming the build:\n%s", bdOverrideWrittenEvent, ev)
	}
	// The cache holds the override verdict, so gc bd walks nothing more.
	walks := o.calls.Load()
	v, err := resolveBdInventory(o.city.city, o.bin, bdTrustOpts{})
	if err != nil || v.Match != bdMatchOverride || v.Inventory != "" || v.Source != "cache" || o.calls.Load() != walks {
		t.Fatalf("verdict after the override = %+v, %v", v, err)
	}
	a := o.mustAdmit(t)
	got := resolveBdSplitCommandFor(a, strings.Fields("close -m why gc-1"), o.city.city)
	want := "gc bd: `close -m` is quarantined for this bd build (flag changed from the pinned 1.5.1); run `gc doctor` for the list. Nothing was written."
	if got.refusal != want {
		t.Fatalf("refusal = %q\nwant      %q", got.refusal, want)
	}
	if got := resolveBdSplitCommandFor(a, strings.Fields("close gc-1 --reason done"), o.city.city); got.refusal != "" {
		t.Fatalf("an unchanged flag is refused: %s", got.refusal)
	}
	if !strings.Contains(out, "override recorded for "+id.Path) {
		t.Errorf("output = %s", out)
	}
	// The vouch file never holds it.
	if _, err := vouchBdForScope(o.city.city, o.target); err == nil || !strings.Contains(err.Error(), "admitted by an operator override") {
		t.Fatalf("vouching the overridden build: %v", err)
	}
}

// TestBdOverrideRecordsAreRefusedByLegacyGc: the override verdict and the
// override record this gc's command wrote, as written, are read by the
// frozen pre-change logic as "not admitted": from the cache, from the
// override file copied over the vouch file, and under another path.
func TestBdOverrideRecordsAreRefusedByLegacyGc(t *testing.T) {
	assertRealOverrideRefusedByLegacyGc(t)
}

// assertRealOverrideRefusedByLegacyGc is the compatibility check for a real
// override (TestBdTrustNewRecordsRefusedByLegacyGc runs it too).
func assertRealOverrideRefusedByLegacyGc(t *testing.T) {
	t.Helper()
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{note: "n"}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	id, _ := statBdBinary(o.bin)
	sum := o.sum(t)
	if admitted, how := legacyResolve(t, o.city.city, id, sum); admitted {
		t.Fatalf("the legacy gc admitted the override verdict (by %s)", how)
	}
	other := bdBinaryID{Path: filepath.Join(t.TempDir(), "bd"), Dev: id.Dev, Ino: id.Ino + 1, Size: id.Size}
	if admitted, how := legacyResolve(t, o.city.city, other, sum); admitted {
		t.Fatalf("the legacy gc admitted the override verdict under another path (by %s)", how)
	}
	if err := os.WriteFile(bdVouchPath(o.city.city), mustReadFile(t, bdOverridePath(o.city.city)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(bdTrustCachePath(o.city.city)); err != nil {
		t.Fatal(err)
	}
	if admitted, how := legacyResolve(t, o.city.city, id, sum); admitted {
		t.Fatalf("the legacy gc admitted the override file read as a vouch (by %s)", how)
	}
	if _, ok := findBdVouch(o.city.city, id.Path, sum, bdflags.InventorySetFingerprint()); ok {
		t.Fatal("this gc read the override file as a vouch")
	}
}

// TestBdOverrideIsRevokedByRemovingItsRecord: the override verdict stays in
// the cache, but every admission re-reads the record, so the next gc bd call
// after the record is removed refuses, says why, and offers the override
// again.
func TestBdOverrideIsRevokedByRemovingItsRecord(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	o.mustAdmit(t)
	if err := os.Remove(bdOverridePath(o.city.city)); err != nil {
		t.Fatal(err)
	}
	_, err := o.admission(t)
	if err == nil {
		t.Fatal("gc bd still admits the build after its override record was removed")
	}
	msg := bdUninventoriedRefusal(err)
	for _, want := range []string{"its override is no longer recorded", "gc storage vouch-bd --override --sha256 " + o.sum(t)} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal lacks %q:\n%s", want, msg)
		}
	}
	// A record for another path or another digest does not restore it.
	if err := writeBdOverride(o.city.city, bdOverride{BinaryPath: o.bin + "-other", SHA256: o.sum(t), SeriesInventory: "bd-1.5.1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.admission(t); err == nil {
		t.Fatal("a record for another path admits the build")
	}
}

// TestBdOverrideRejudgesASubsetRefusalWithoutTheOverrideFields: a
// pinned-subset refusal cached by a gc without the override says neither
// that an override may admit it nor why not. This gc judges it again once,
// so the refusal offers the override and an override record admits the
// build; a refusal this gc cached is served from the cache.
func TestBdOverrideRejudgesASubsetRefusalWithoutTheOverrideFields(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	if _, err := o.admission(t); err == nil {
		t.Fatal("gc bd admits the build without an override")
	}
	asOlderGc := func() {
		t.Helper()
		cache := loadBdTrustCache(o.city.city)
		n := 0
		for i := range cache.Entries {
			if v := &cache.Entries[i].bdTrustVerdict; bdSubsetRuleRefused(*v) {
				v.Subset.Overridable, v.Subset.NoOverride = false, ""
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%d cached pinned-subset refusals; want 1", n)
		}
		saveBdTrustCache(o.city.city, cache)
	}
	offer := "gc storage vouch-bd --override --sha256 " + o.sum(t)

	asOlderGc()
	walks := o.calls.Load()
	_, err := o.admission(t)
	if err == nil || !strings.Contains(bdUninventoriedRefusal(err), offer) || o.calls.Load() == walks {
		t.Fatalf("an older gc's refusal: walked %v, %v; want it judged again, offering the override", o.calls.Load() != walks, err)
	}
	walks = o.calls.Load()
	if _, err := o.admission(t); err == nil || o.calls.Load() != walks {
		t.Fatalf("this gc's refusal: walked %v, %v; want it served from the cache", o.calls.Load() != walks, err)
	}

	asOlderGc()
	id, err := statBdBinary(o.bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBdOverride(o.city.city, bdOverride{BinaryPath: id.Path, SHA256: o.sum(t), SeriesInventory: "bd-1.5.1"}); err != nil {
		t.Fatal(err)
	}
	o.mustAdmit(t)
}

// TestBdOverrideDoesNotCoverAReinstalledBuild: a bd with other bytes
// at the same path has another digest, so the record no longer names it; gc
// bd refuses it and says the override no longer applies.
func TestBdOverrideDoesNotCoverAReinstalledBuild(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	old := o.sum(t)
	if err := os.WriteFile(o.bin, append(mustReadFile(t, o.bin), []byte("# reinstalled\n")...), 0o755); err != nil {
		t.Fatal(err)
	}
	bumpMtime(t, o.bin)
	_, err := o.admission(t)
	if err == nil {
		t.Fatal("gc bd admits a reinstalled build on the old override")
	}
	msg := bdUninventoriedRefusal(err)
	if !strings.Contains(msg, "is for another build (sha256 "+shortSHA(old)+"): the bd at that path has other bytes now, so the override no longer applies") {
		t.Fatalf("refusal does not say the override no longer applies:\n%s", msg)
	}
	if !strings.Contains(msg, "--sha256 "+o.sum(t)) || strings.Contains(msg, "--sha256 "+old) {
		t.Fatalf("refusal does not offer the override for the new digest:\n%s", msg)
	}
}

// TestBdOverrideRefusesABinaryThatChangesWhileChecked: the record binds the
// digest of the walk's hash, so a binary whose bytes change after --sha256
// was checked is refused and nothing is written.
func TestBdOverrideRefusesABinaryThatChangesWhileChecked(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	sum := o.sum(t)
	resolve := bdOverrideResolve
	t.Cleanup(func() { bdOverrideResolve = resolve })
	bdOverrideResolve = func(cityPath, bdPath string, opts bdTrustOpts) (bdTrustVerdict, error) {
		if err := os.WriteFile(bdPath, append(mustReadFile(t, bdPath), []byte("# changed\n")...), 0o755); err != nil {
			t.Fatal(err)
		}
		bumpMtime(t, bdPath)
		return resolve(cityPath, bdPath, opts)
	}
	out, err := o.run(t, bdOverrideRequest{})
	if err == nil || !strings.Contains(err.Error(), "changed while gc checked it (sha256 "+sum+", then "+o.sum(t)+"); run again with its digest") {
		t.Fatalf("override of a binary that changed: %v\n%s", err, out)
	}
	if _, err := os.Stat(bdOverridePath(o.city.city)); !os.IsNotExist(err) {
		t.Fatalf("wrote %s: %v", bdOverridePath(o.city.city), err)
	}
	if strings.Contains(o.events(t), bdOverrideWrittenEvent) {
		t.Fatalf("recorded an event:\n%s", o.events(t))
	}
}

// TestBdOverrideIsNeverReusedForACopy: the same bytes at another path are
// walked and refused, never admitted on the override.
func TestBdOverrideIsNeverReusedForACopy(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	copyPath := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(copyPath, mustReadFile(t, o.bin), 0o755); err != nil {
		t.Fatal(err)
	}
	walks := o.calls.Load()
	v, err := resolveBdInventory(o.city.city, copyPath, bdTrustOpts{})
	if err != nil || v.Match != "" || v.Source != "walk" || o.calls.Load() == walks {
		t.Fatalf("a copy = %+v, %v; want a fresh refusal", v, err)
	}
	if _, ok := bdOverrideAdmission(o.city.city, copyPath, v); ok {
		t.Fatal("the copy is admitted")
	}
}

// TestBdOverrideForcesAFullWalk: without an override, a build whose root
// gains a store-shaped command stops the walk at the root, so the refusal
// lists only what the root shows. A binary an override record names is
// walked in full, so its quarantine also holds what changed deeper.
func TestBdOverrideForcesAFullWalk(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), combine(mutStoreCommand, mutMergeReusesM), nil, "1.5.3")
	v, err := resolveBdInventory(o.city.city, o.bin, bdTrustOpts{})
	if err != nil || v.Match != "" || v.Subset == nil {
		t.Fatalf("verdict = %+v, %v", v, err)
	}
	for _, f := range v.Subset.Failures {
		if f.Path == "close" {
			t.Fatalf("the early-stopped walk read close: %+v (the fixture needs it unread)", v.Subset.Failures)
		}
	}
	if out, err := o.run(t, bdOverrideRequest{}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	// Judge it again as gc bd would, from a cold cache.
	if err := os.Remove(bdTrustCachePath(o.city.city)); err != nil {
		t.Fatal(err)
	}
	a := o.mustAdmit(t)
	if got := resolveBdSplitCommandFor(a, strings.Fields("close -m why gc-1"), o.city.city); !strings.Contains(got.refusal, "`close -m` is quarantined") {
		t.Fatalf("close -m under the override: %q", got.refusal)
	}
}

// TestBdOverrideQuarantineIsRecomputed: the quarantine comes from the
// current verdict under this gc's policy, never from the record. A gc that
// forwards one more command (a policy change) judges the binary again and
// quarantines that command's change, and the record's reasons change
// nothing.
func TestBdOverrideQuarantineIsRecomputed(t *testing.T) {
	inv := pinned151(t)
	if _, ok := bdSplitAllowlist["dolt pull"]; ok || inv.Command("dolt pull") == nil {
		t.Fatal("the fixture needs dolt pull pinned and not forwarded")
	}
	pull := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["dolt pull"].Flags().Lookup("strategy").DefValue = "rebase"
	}
	o := newOverrideCity(t, inv, combine(mutMergeReusesM, pull), nil, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	a := o.mustAdmit(t)
	if _, _, covered := a.quarantine.covers("dolt pull"); covered || slices.ContainsFunc(a.quarantine.lines(), func(l string) bool { return strings.Contains(l, "dolt pull") }) {
		t.Fatalf("a command gc bd does not forward is quarantined: %q", a.quarantine.lines())
	}
	// The record's reasons are for display: emptying them changes nothing.
	overrides, _ := loadBdOverrides(o.city.city)
	overrides[0].Reasons = nil
	if err := writeBdOverride(o.city.city, overrides[0]); err != nil {
		t.Fatal(err)
	}
	if again := o.mustAdmit(t); !slices.Equal(again.quarantine.lines(), a.quarantine.lines()) {
		t.Fatalf("the quarantine followed the record: %q → %q", a.quarantine.lines(), again.quarantine.lines())
	}
	bdSplitAllowlist["dolt pull"] = bdSplitCommand{why: "test"}
	t.Cleanup(func() { delete(bdSplitAllowlist, "dolt pull") })
	walks := o.calls.Load()
	grown := o.mustAdmit(t)
	if o.calls.Load() == walks {
		t.Fatal("the binary was not judged again under the new policy")
	}
	hit := false
	for _, l := range grown.quarantine.lines() {
		hit = hit || strings.HasPrefix(l, "`dolt pull")
	}
	if !hit {
		t.Fatalf("the newly forwarded, changed dolt pull is not quarantined: %q", grown.quarantine.lines())
	}
	// Its --strategy default changed, so the command itself is refused.
	if got := resolveBdSplitCommandFor(grown, strings.Fields("dolt pull"), o.city.city); !strings.Contains(got.refusal, "`dolt pull` is quarantined for this bd build (flag default changed") {
		t.Fatalf("the newly forwarded dolt pull, whose default changed: %q", got.refusal)
	}
}

// overrideAdmissionFor is the override admission of inv's mirror mutated:
// a record for the binary, then gc bd's verdict and admission.
func overrideAdmissionFor(t *testing.T, inv *bdflags.Inventory, mutate bdMirrorMutation, post func([]string, string) string) (overrideCity, bdSplitAdmission) {
	t.Helper()
	o := newOverrideCity(t, inv, mutate, post, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	a, err := o.admission(t)
	if err != nil || a.match != bdMatchOverride {
		t.Fatalf("admission = %+v, %v; want an override", a, err)
	}
	return o, a
}

// TestBdOverrideQuarantineCoversEveryTokenForm: a quarantined flag is refused
// in every spelling pflag reads, inside clusters and with attached values,
// by its long name and its pinned shorthand; a token after -- is a
// positional; a route-node name is refused wherever the argv carries it.
func TestBdOverrideQuarantineCoversEveryTokenForm(t *testing.T) {
	inv := pinned151(t)
	o, a := overrideAdmissionFor(t, inv, combine(mutReasonShorthand, mutRootAsOf), nil)
	exact := bdExactAdmission(inv)
	for _, argv := range []string{
		"close gc-1 --reason done",
		"close gc-1 --reason=done",
		"close gc-1 -r done",
		"close gc-1 -rdone",
		"close gc-1 -r=done",
		"close gc-1 -frdone",
		"close gc-1 -fr=done",
		"-r done close gc-1",
		"show gc-1 --as-of 2026-01-01",
		"show gc-1 --as-of=2026-01-01",
		"--as-of 2026-01-01 show gc-1",
		"--as-of=2026-01-01 show gc-1",
	} {
		args := strings.Fields(argv)
		if e := resolveBdSplitCommandFor(exact, args, o.city.city); e.refusal != "" {
			t.Fatalf("the pinned rule refuses %q, so the case proves nothing: %s", argv, e.refusal)
		}
		got := resolveBdSplitCommandFor(a, args, o.city.city)
		if !strings.Contains(got.refusal, "is quarantined for this bd build") {
			t.Errorf("%q under the override: %q", argv, got.refusal)
		}
	}
	for _, argv := range []string{"close gc-1", "close gc-1 -f", "search -- --as-of", "search --limit 3 -- -r", "show gc-1 --long"} {
		args := strings.Fields(argv)
		if e := resolveBdSplitCommandFor(exact, args, o.city.city); e.refusal != "" {
			t.Fatalf("the pinned rule refuses %q, so the case proves nothing: %s", argv, e.refusal)
		}
		if got := resolveBdSplitCommandFor(a, args, o.city.city); got.refusal != "" {
			t.Errorf("%q is refused under the override: %s", argv, got.refusal)
		}
	}
}

// TestBdOverrideQuarantinesACommandWhoseDefaultChanged: a pinned flag whose
// default changed affects every argv that omits it, so the command itself
// is quarantined, even for an argv that does not name the flag; a head
// change stays at the flag. A flag the command passes down (persistent) or
// inherits quarantines every command below it too; a flag of its own
// leaves its subcommands forwarded.
func TestBdOverrideQuarantinesACommandWhoseDefaultChanged(t *testing.T) {
	inv := pinned151(t)
	limit := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["list"].Flags().Lookup("limit").DefValue = "51"
	}
	o, a := overrideAdmissionFor(t, inv, combine(limit, mutReasonShorthand), nil)
	exact := bdExactAdmission(inv)
	for _, argv := range []string{"list", "list --json", "list --status open", "list --limit 5"} {
		args := strings.Fields(argv)
		if e := resolveBdSplitCommandFor(exact, args, o.city.city); e.refusal != "" {
			t.Fatalf("the pinned rule refuses %q: %s", argv, e.refusal)
		}
		if got := resolveBdSplitCommandFor(a, args, o.city.city); !strings.Contains(got.refusal, "gc bd: `list` is quarantined for this bd build (flag default changed from the pinned 1.5.1)") {
			t.Errorf("%q under the override: %q", argv, got.refusal)
		}
	}
	// close's changed shorthand stays at the flag.
	if got := resolveBdSplitCommandFor(a, strings.Fields("close gc-1"), o.city.city); got.refusal != "" {
		t.Errorf("close without --reason is refused: %s", got.refusal)
	}
	if !slices.ContainsFunc(a.quarantine.lines(), func(l string) bool {
		return strings.HasPrefix(l, "`list`, whether or not an argv names the flag: flag default changed")
	}) {
		t.Errorf("doctor's list does not say list's default changed: %q", a.quarantine.lines())
	}

	// Straight from the rule's record: a parent's own flag, a flag it
	// passes down, and an inherited one.
	var parent, child, local, persistent string
	required, _ := inv.RouteSets(bdSplitAllowlistPaths())
	for _, p := range required {
		c := inv.Command(p)
		subs := inv.Subcommands(p)
		if p == "" || c == nil || len(subs) == 0 || !slices.Contains(required, p+" "+subs[0]) {
			continue
		}
		for _, f := range c.Local {
			if !slices.ContainsFunc(c.Persistent, func(pf bdflags.InventoryFlag) bool { return pf.Name == f.Name }) && f.Name != "help" {
				parent, child, local = p, p+" "+subs[0], "--"+f.Name
				break
			}
		}
		if parent != "" {
			break
		}
	}
	for _, f := range inv.Command("").Persistent {
		persistent = "--" + f.Name
		break
	}
	if parent == "" || persistent == "" {
		t.Fatal("the fixture needs a forwarded parent with a flag of its own, and a root persistent flag")
	}
	fail := func(path, flag, block string, change bdflags.FlagChange) bdflags.SubsetFailure {
		return bdflags.SubsetFailure{Rule: bdflags.RulePinnedFlags, Path: path, Flag: flag, Block: block, Change: change, Detail: flag + " changed"}
	}
	own := newBdQuarantine(inv, []bdflags.SubsetFailure{fail(parent, local, "local", bdflags.FlagChangeDefault)})
	if _, _, c := own.covers(parent); !c {
		t.Errorf("%s with %s's default changed is not quarantined", parent, local)
	}
	if _, _, c := own.covers(child); c {
		t.Errorf("%s is quarantined for its parent's own %s", child, local)
	}
	down := newBdQuarantine(inv, []bdflags.SubsetFailure{fail("", persistent, "local", bdflags.FlagChangeDefault)})
	if _, _, c := down.covers(child); !c {
		t.Errorf("%s is forwarded although the root's persistent %s default changed", child, persistent)
	}
	inherited := newBdQuarantine(inv, []bdflags.SubsetFailure{fail(parent, persistent, "inherited", bdflags.FlagChangeDefault)})
	if _, _, c := inherited.covers(child); !c {
		t.Errorf("%s is forwarded although its inherited %s default changed at %s", child, persistent, parent)
	}
	// By what the rule found: a head change, a removal, a new deprecation
	// and a reused shorthand stay at the flag; a changed, unreadable or
	// ambiguous default, and a missing or unknown change, quarantine the
	// command. The detail text decides nothing.
	for change, flagOnly := range map[bdflags.FlagChange]bool{
		bdflags.FlagChangeHead:           true,
		bdflags.FlagChangeRemoved:        true,
		bdflags.FlagChangeDeprecated:     true,
		bdflags.FlagChangeShorthandReuse: true,
		bdflags.FlagChangeDefault:        false,
		bdflags.FlagChangeUnreadable:     false,
		bdflags.FlagChangeAmbiguous:      false,
		"":                               false,
		"later":                          false,
	} {
		for _, rule := range []bdflags.SubsetRule{bdflags.RulePinnedFlags, bdflags.RuleFlagReuse} {
			f := fail(parent, local, "local", change)
			f.Rule = rule
			f.Detail = local + ` shorthand or value changed: "a" → "b"`
			q := newBdQuarantine(inv, []bdflags.SubsetFailure{f})
			if _, _, c := q.covers(parent); c == flagOnly {
				t.Errorf("%s, change %q: command quarantined = %v, want %v", rule, change, c, !flagOnly)
			}
			if flagOnly && q.flags[parent][local] == nil {
				t.Errorf("%s, change %q: %s is not quarantined at the flag", rule, change, local)
			}
		}
	}
}

// TestBdOverrideQuarantinesWholeParents: a new word under a forwarding
// parent (S3) quarantines that whole parent, and so does a child of one
// that stopped parsing flags (Case E); a sibling stays forwarded.
func TestBdOverrideQuarantinesWholeParents(t *testing.T) {
	o, a := overrideAdmissionFor(t, pinned151(t), combine(mutCommentsChild, mutGraphCheckDFP), nil)
	for _, argv := range []string{"comments gc-1", "comments add gc-1 text", "comments list gc-1", "graph gc-1"} {
		if got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city); !strings.Contains(got.refusal, "is quarantined for this bd build (subcommands changed from the pinned 1.5.1)") {
			t.Errorf("%q under the override: %q", argv, got.refusal)
		}
	}
	// Help for a quarantined command is not forwarded: the quarantine is
	// taken out of the paths help may reach (rule H).
	for _, argv := range []string{"comments --help", "comments add --help", "graph --help", "help comments"} {
		if got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city); got.refusal == "" {
			t.Errorf("%q is forwarded under the override", argv)
		}
	}
	for _, p := range []string{"comments", "comments add", "graph"} {
		if a.verified[p] {
			t.Errorf("help may reach the quarantined %q", p)
		}
	}
	if got := resolveBdSplitCommandFor(a, strings.Fields("show gc-1"), o.city.city); got.refusal != "" {
		t.Errorf("show is refused: %s", got.refusal)
	}
}

// TestBdOverrideIdentityQuarantineByKind: an identity failure quarantines by
// the check that failed. A command that answers as another, its subtree
// (an alias spelling mapped to its command first); a duplicated word, the
// pinned command it names, even when the listed child is the new command,
// and the whole parent under a command whose subcommands gc bd forwards;
// the root's runnable state, nothing (bare gc bd is refused by the root
// check). A help gc cannot read (shape), a failure with no kind, and an
// unknown one quarantine the parent's whole subtree.
func TestBdOverrideIdentityQuarantineByKind(t *testing.T) {
	inv := pinned151(t)
	id := func(path string, kind bdflags.IdentityKind, word string) bdflags.SubsetFailure {
		return bdflags.SubsetFailure{Rule: bdflags.RuleIdentity, Path: path, Kind: kind, Word: word, Detail: "identity: x"}
	}
	paths := func(q *bdQuarantine) []string { return slices.Sorted(maps.Keys(q.paths)) }
	for _, tc := range []struct {
		name string
		f    bdflags.SubsetFailure
		want []string
	}{
		{"usage", id("close", bdflags.IdentityUsage, ""), []string{"close"}},
		{"an alias probe", id("dep rm", bdflags.IdentityProbe, ""), []string{"dep remove"}},
		{"a root alias probe", id("done", bdflags.IdentityProbe, ""), []string{"close"}},
		{"unproven, a child of a forwarding parent", id("mol wisp list", bdflags.IdentityUnproven, ""), []string{"mol wisp", "mol wisp list"}},
		{"a duplicate whose listed child is new", id("zz", bdflags.IdentityDuplicate, "show"), []string{"show"}},
		{"a duplicate under a forwarding parent", id("comments zz", bdflags.IdentityDuplicate, "add"), []string{"comments", "comments add"}},
		{"a duplicate with no word", id("zz", bdflags.IdentityDuplicate, ""), []string{""}},
		{"the root's runnable state", id("", bdflags.IdentityRoot, ""), nil},
		{"no kind", id("close", "", ""), []string{""}},
		{"no kind, below a parent", id("mol wisp list", "", ""), []string{"mol wisp"}},
		{"an unknown kind", id("dep rm", "later", ""), []string{"dep"}},
		{"a help gc cannot read (shape)", id("mol wisp list", bdflags.IdentityShape, ""), []string{"mol wisp"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := newBdQuarantine(inv, []bdflags.SubsetFailure{tc.f})
			if got := paths(q); !slices.Equal(got, tc.want) {
				t.Fatalf("quarantined paths = %q, want %q", got, tc.want)
			}
		})
	}
	// End to end: a build whose root no longer runs fails I2 and, since
	// the root's usage no longer has its pinned shape, I1 at the root too,
	// which quarantines every command (fail closed); bare gc bd is refused.
	o, a := overrideAdmissionFor(t, inv, func(root *cobra.Command, _ map[string]*cobra.Command) { root.Run = nil }, nil)
	if _, _, all := a.quarantine.covers(""); !all || a.rootRunnable {
		t.Fatalf("admission = %+v, quarantine %q", a, a.quarantine.lines())
	}
	for _, argv := range [][]string{nil, strings.Fields("show gc-1")} {
		if got := resolveBdSplitCommandFor(a, argv, o.city.city); got.refusal == "" {
			t.Fatalf("%q is forwarded to a build whose root changed", argv)
		}
	}
	// A clean build whose verdict gains a kind-less identity failure (a
	// verdict recorded before failures carried one) quarantines
	// conservatively: a root alias that no longer answers refuses
	// everything.
	o, _ = overrideAdmissionFor(t, inv, mutMergeReusesM, nil)
	// A cached verdict whose failures carry no kind (recorded before they
	// did) quarantines conservatively: here, a root alias that no longer
	// answers refuses everything.
	v, _ := resolveBdInventory(o.city.city, o.bin, bdTrustOpts{})
	v.Subset.Failures = append(v.Subset.Failures, bdflags.SubsetFailure{Rule: bdflags.RuleIdentity, Path: "done", Detail: "identity: x"})
	if old, ok := bdOverrideAdmission(o.city.city, o.bin, v); !ok || resolveBdSplitCommandFor(old, strings.Fields("show gc-1"), o.city.city).refusal == "" {
		t.Fatalf("a kind-less identity failure does not quarantine its parent: %q", old.quarantine.lines())
	}
}

// TestBdOverrideUnreadableBlockQuarantinesEveryPinnedFlag: a flag block gc
// cannot read quarantines every pinned flag in it (hidden ones included),
// never nothing; the command itself, without flags, is still forwarded.
func TestBdOverrideUnreadableBlockQuarantinesEveryPinnedFlag(t *testing.T) {
	inv := pinned151(t)
	cut := regexp.MustCompile(`(--reason-file string)\s+`)
	post := func(path []string, out string) string {
		if strings.Join(path, " ") == "close" {
			return cut.ReplaceAllString(out, "$1 ")
		}
		return out
	}
	o, a := overrideAdmissionFor(t, inv, nil, post)
	v, _ := resolveBdInventory(o.city.city, o.bin, bdTrustOpts{})
	if v.Subset == nil || !slices.ContainsFunc(v.Subset.Failures, func(f bdflags.SubsetFailure) bool {
		return f.Rule == bdflags.RulePinnedFlags && f.Path == "close" && f.Block == "local" && f.Flag == ""
	}) {
		t.Fatalf("the fixture does not make close's block unreadable: %+v", v.Subset)
	}
	for _, f := range inv.Command("close").Local {
		if a.quarantine.flags["close"]["--"+f.Name] == nil {
			t.Errorf("close's pinned --%s is not quarantined", f.Name)
		}
	}
	for _, argv := range []string{"close gc-1 --reason x", "close gc-1 -f", "close gc-1 --suggest-next"} {
		if got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city); !strings.Contains(got.refusal, "flag block changed from the pinned") {
			t.Errorf("%q: %q", argv, got.refusal)
		}
	}
	if got := resolveBdSplitCommandFor(a, strings.Fields("close gc-1"), o.city.city); got.refusal != "" {
		t.Errorf("close without flags is refused: %s", got.refusal)
	}
	// And straight from the rule's record: a block failure with no flag.
	q := newBdQuarantine(inv, []bdflags.SubsetFailure{{Rule: bdflags.RulePinnedFlags, Path: "show", Block: "inherited", Detail: "gc cannot read the binary's global flag block"}})
	if q.empty() || q.flags["show"]["--json"] == nil || q.flags["show"]["--watch"] != nil {
		t.Fatalf("an unreadable inherited block quarantines %q", q.lines())
	}
}

// TestBdOverrideRefusesAJudgedVerbWhoseReadIsQuarantined: mol burn's judge
// reads `list --parent ...`; when that flag is quarantined the verb is
// refused, before and inside its judge, and so is the read itself.
func TestBdOverrideRefusesAJudgedVerbWhoseReadIsQuarantined(t *testing.T) {
	inv := pinned151(t)
	o, a := overrideAdmissionFor(t, inv, mutListParent, nil)
	got := resolveBdSplitCommandFor(a, strings.Fields("mol burn gc-1"), o.city.city)
	if !strings.Contains(got.refusal, "gc bd mol burn: refused on this split city: gc judges it by reading `list --parent=<id>") || !strings.Contains(got.refusal, "`list --parent` is quarantined") {
		t.Fatalf("mol burn under the override: %q", got.refusal)
	}
	if e := resolveBdSplitCommandFor(bdExactAdmission(inv), strings.Fields("mol burn gc-1"), o.city.city); e.refusal != "" {
		t.Fatalf("the pinned rule refuses mol burn: %s", e.refusal)
	}
	if got := resolveBdSplitCommandFor(a, strings.Fields("mol wisp gc --age 2h"), o.city.city); got.refusal != "" {
		t.Fatalf("mol wisp gc, whose reads are unchanged, is refused: %s", got.refusal)
	}
	// Through the guard, nothing is read.
	deps := splitTestDeps(nil, nil)
	ran := false
	deps.bdRead = func(...string) ([]byte, error) { ran = true; return []byte("[]"), nil }
	deps.admission = func() (bdSplitAdmission, error) { return a, nil }
	if g := bdClassFlipGuard(splitGuardTestCity(), o.city.city, strings.Fields("mol burn gc-1"), deps); g.refusal == "" || ran {
		t.Fatalf("guard = %+v, read ran %v", g, ran)
	}
	wrapped := a
	wrapped.quarantine = newBdQuarantine(inv, []bdflags.SubsetFailure{{Rule: bdflags.RuleFlagReuse, Path: "dep list", Flag: "--direction", Change: bdflags.FlagChangeHead, Detail: `--direction, a pinned hidden flag now shown, shorthand or value changed: "a" → "b"`}})
	deps.admission = func() (bdSplitAdmission, error) { return wrapped, nil }
	if g := bdClassFlipGuard(splitGuardTestCity(), o.city.city, strings.Fields("mol burn gc-1"), deps); !strings.Contains(g.refusal, "`dep list --direction` is quarantined") || ran {
		t.Fatalf("mol burn with dep list's --direction quarantined: %+v", g)
	}
	// Any read a judge makes that carries a quarantined element fails
	// instead of running.
	reads := bdQuarantinedReads(a.quarantine, inv, func(...string) ([]byte, error) { ran = true; return []byte("[]"), nil })
	if _, err := reads("list", "--parent", "gc-1", "--json"); err == nil || ran || !strings.Contains(err.Error(), "`list --parent` is quarantined") {
		t.Fatalf("a quarantined read: %v, ran %v", err, ran)
	}
	if _, err := reads("list", "--json"); err != nil || !ran {
		t.Fatalf("an unquarantined read: %v, ran %v", err, ran)
	}
}

// TestBdOverrideRefusesAJudgesQuarantinedReplacement: a judge that forwards
// another argv in place of the judged one (mol wisp gc becomes a delete of
// the wisps gc checked) forwards nothing quarantined either.
func TestBdOverrideRefusesAJudgesQuarantinedReplacement(t *testing.T) {
	inv := pinned151(t)
	deps := splitTestDeps(nil, nil)
	deps.bdRead = fakeBdRead(nil, nil, []string{"gc-w1"})
	plain := bdSplitAdmission{inv: inv, match: bdMatchOverride, verified: map[string]bool{}, quarantine: newBdQuarantine(inv, nil), rootRunnable: true}
	deps.admission = func() (bdSplitAdmission, error) { return plain, nil }
	argv := strings.Fields("mol wisp gc --age 2h")
	if g := bdClassFlipGuard(splitGuardTestCity(), t.TempDir(), argv, deps); g.refusal != "" || len(g.args) == 0 || g.args[0] != "delete" {
		t.Fatalf("with nothing quarantined = %+v; want the delete forwarded", g)
	}
	quarantined := plain
	quarantined.quarantine = newBdQuarantine(inv, []bdflags.SubsetFailure{{Rule: bdflags.RulePinnedFlags, Path: "delete", Flag: "--force", Change: bdflags.FlagChangeHead, Detail: `--force shorthand or value changed: "-f, --force" → "--force"`}})
	deps.admission = func() (bdSplitAdmission, error) { return quarantined, nil }
	g := bdClassFlipGuard(splitGuardTestCity(), t.TempDir(), argv, deps)
	if !strings.Contains(g.refusal, "gc would forward `delete --force -- gc-w1` in its place, and `delete --force` is quarantined") {
		t.Fatalf("with delete --force quarantined = %+v", g)
	}
}

// TestBdOverrideJudgeNeedsCoverJ: the reads the quarantine checks for each
// judged verb are exactly J, the reads gc's judges run (which the trust
// policy hashes).
func TestBdOverrideJudgeNeedsCoverJ(t *testing.T) {
	var needs []string
	for _, p := range bdSplitAllowlistPaths() {
		for _, read := range bdSplitJudgeNeeds(p) {
			needs = append(needs, strings.Join(read, " "))
		}
	}
	var reads []string
	for _, r := range bdSplitJudgeReads() {
		reads = append(reads, strings.Join(strings.Fields(strings.ReplaceAll(r, "<judged argv>", "")), " "))
	}
	slices.Sort(needs)
	slices.Sort(reads)
	if !slices.Equal(needs, reads) {
		t.Fatalf("judge needs %q; J is %q", needs, reads)
	}
}

// TestBdOverrideNeverWidens is the never-widen property over many mutated
// builds and argvs: an argv gc bd forwards under an override is forwarded
// by the exact rule against the pinned inventory and carries nothing the
// quarantine names (by pflag's own parse); and, for a command argv, the
// converse: what the pinned rule forwards and the quarantine leaves alone
// is forwarded. The allowed set is the pinned one minus the quarantine.
func TestBdOverrideNeverWidens(t *testing.T) {
	inv := pinned151(t)
	pool := []bdMirrorMutation{
		mutReasonShorthand, mutMergeReusesM, mutRootAsOf, mutCommentsChild, mutGraphCheckDFP, mutListParent, mutStoreCommand,
		func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["list"].Flags().Lookup("limit").DefValue = "51"
		},
		func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["mol wisp"].Flags().Bool("age", false, "New")
		},
		func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["show"].Flags().Bool("json", false, "JSON")
		},
		func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["mol wisp list"].Aliases = append(cmds["mol wisp list"].Aliases, "ls")
		},
		func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			_ = cmds["update"].Flags().MarkDeprecated("title", "use --summary")
		},
		func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["ready"], "aa", true, "ready"))
		},
		func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["mol wisp gc"].Flags().Lookup("dry-run").Shorthand = "n"
		},
	}
	rng := rand.New(rand.NewSource(10351))
	// The corpus, resolved once by pflag's own parse (the oracle's input).
	type resolved struct {
		args []string
		res  bdflags.Resolved
	}
	var corpus []resolved
	for _, args := range overrideArgvCorpus(inv) {
		if res, err := inv.Resolve(args); err == nil {
			corpus = append(corpus, resolved{args, res})
		}
	}
	exact := bdExactAdmission(inv)
	// Each mutation in at least one build, most beside one or two others.
	for trial := 0; trial < len(pool); trial++ {
		picked := []int{trial}
		for _, i := range rng.Perm(len(pool))[:rng.Intn(3)] {
			if i != trial {
				picked = append(picked, i)
			}
		}
		var ms []bdMirrorMutation
		for _, i := range picked {
			ms = append(ms, pool[i])
		}
		t.Run(fmt.Sprintf("build %d %v", trial, picked), func(t *testing.T) {
			o, a := overrideAdmissionFor(t, inv, combine(ms...), nil)
			// Every argv the quarantine reaches, and a sample of the rest.
			var sample []resolved
			for _, c := range corpus {
				if overrideOracle(inv, a.quarantine, c.res) != "" || rng.Intn(len(corpus)) < 400 {
					sample = append(sample, c)
				}
			}
			checked, admitted, quarantined := 0, 0, 0
			for _, c := range sample {
				got := resolveBdSplitCommandFor(a, c.args, o.city.city)
				want := resolveBdSplitCommandFor(exact, c.args, o.city.city)
				hit := overrideOracle(inv, a.quarantine, c.res)
				checked++
				if hit != "" {
					quarantined++
				}
				if got.refusal == "" {
					admitted++
					if want.refusal != "" {
						t.Errorf("%q is forwarded under the override but refused by the pinned rule: %s", c.args, want.refusal)
					}
					if hit != "" {
						t.Errorf("%q is forwarded under the override but carries quarantined %s", c.args, hit)
					}
					continue
				}
				if !c.res.Help && c.res.Path != "" && want.refusal == "" && hit == "" {
					t.Errorf("%q is refused under the override, though the pinned rule forwards it and it carries nothing quarantined: %s", c.args, got.refusal)
				}
			}
			if checked < 200 || admitted == 0 || quarantined == 0 && !a.quarantine.empty() {
				t.Fatalf("checked %d argvs, %d admitted, %d quarantined: the corpus proves little; quarantine %q", checked, admitted, quarantined, a.quarantine.lines())
			}
		})
	}
}

// overrideOracle names the quarantined element an argv reaches, from
// pflag's own parse of it (Resolve) and the quarantine's sets, or "": the
// command or a parent, a flag of either by its long name or its pinned
// shorthand, a name refused everywhere, or a quarantined judge read.
func overrideOracle(inv *bdflags.Inventory, q *bdQuarantine, res bdflags.Resolved) string {
	if hit := overrideOracleArgv(inv, q, res); hit != "" || res.Help {
		return hit
	}
	for _, read := range bdSplitJudgeNeeds(res.Path) {
		r, err := inv.Resolve(read)
		if err != nil {
			return "read " + strings.Join(read, " ")
		}
		if hit := overrideOracleArgv(inv, q, r); hit != "" {
			return "read " + strings.Join(read, " ") + ": " + hit
		}
	}
	return ""
}

// overrideOracleArgv is overrideOracle for one argv, without its judge's
// reads.
func overrideOracleArgv(inv *bdflags.Inventory, q *bdQuarantine, res bdflags.Resolved) string {
	var ancestors []string
	for cur := res.Path; ; cur = bdPathParent(cur) {
		ancestors = append(ancestors, cur)
		if cur == "" {
			break
		}
	}
	if q.commands[res.Path] != nil {
		return "command " + res.Path
	}
	for _, p := range ancestors {
		if q.paths[p] != nil {
			return "subtree " + p
		}
	}
	short := map[string]string{}
	for _, f := range inv.Flags(res.Path) {
		if f.Shorthand != "" {
			short["--"+f.Name] = "-" + f.Shorthand
		}
	}
	for long := range res.Flags {
		for _, n := range []string{long, short[long]} {
			if n == "" {
				continue
			}
			if q.names[n] != nil {
				return "name " + n
			}
			for _, p := range ancestors {
				if q.flags[p][n] != nil {
					return "flag " + p + " " + n
				}
			}
		}
	}
	return ""
}

// overrideArgvCorpus is argvs over every forwarded command of inv: bare,
// with help, and with each of its pinned flags in each spelling pflag reads
// (long, --name=value, shorthand alone, attached, after =, at the end of a
// run with a bool shorthand), after the words and before them.
func overrideArgvCorpus(inv *bdflags.Inventory) [][]string {
	var out [][]string
	for _, p := range bdSplitAllowlistPaths() {
		c := inv.Command(p)
		if c == nil || c.DisableFlagParsing {
			continue
		}
		words := strings.Fields(p)
		with := func(tail ...string) []string { return append(slices.Clone(words), tail...) }
		out = append(out, with("gc-1"), with("--help"))
		bool1 := ""
		for _, f := range inv.Flags(p) {
			if f.Shorthand != "" && !f.TakesValue() && f.Name != "help" {
				bool1 = f.Shorthand
				break
			}
		}
		for _, f := range inv.Flags(p) {
			if f.Name == "help" || f.Hidden {
				continue
			}
			long := "--" + f.Name
			if !f.TakesValue() {
				out = append(out, with("gc-1", long), append([]string{long}, with("gc-1")...))
				if f.Shorthand != "" {
					out = append(out, with("gc-1", "-"+f.Shorthand))
					if bool1 != "" && bool1 != f.Shorthand {
						out = append(out, with("gc-1", "-"+bool1+f.Shorthand))
					}
				}
				continue
			}
			val := "1"
			out = append(out, with("gc-1", long, val), with("gc-1", long+"="+val), append([]string{long, val}, with("gc-1")...))
			if f.Shorthand != "" {
				s := "-" + f.Shorthand
				out = append(out, with("gc-1", s, val), with("gc-1", s+val), with("gc-1", s+"="+val))
				if bool1 != "" && bool1 != f.Shorthand {
					out = append(out, with("gc-1", "-"+bool1+f.Shorthand, val), with("gc-1", "-"+bool1+f.Shorthand+val))
				}
			}
		}
	}
	return out
}

// TestBdOverrideDoctorWarns: an override admission is a doctor WARN, never
// OK and never an error (no controller-start event), with when, by whom and
// the note, the current quarantine (20 lines and a tail; every line with
// --verbose) and the reasons. A stale record (the binary reinstalled) is a
// WARN with the remedy; a removed record leaves a refusal, an error that
// offers the override again.
func TestBdOverrideDoctorWarns(t *testing.T) {
	many := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		for _, p := range []string{"list", "ready", "show", "update", "close", "create", "search", "count", "children", "blocked", "stale", "status", "statuses", "q", "label add", "label remove", "dep add", "dep remove", "comments add", "comments list", "delete", "reopen"} {
			if c := cmds[p]; c != nil {
				c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
					if f.Shorthand != "" && f.Name != "help" {
						c.Flags().Lookup(f.Name).Shorthand = ""
					}
				})
			}
		}
	}
	o := newOverrideCity(t, pinned151(t), many, nil, "1.5.3")
	t.Setenv("BEADS_ACTOR", "operator-1")
	if out, err := o.run(t, bdOverrideRequest{note: "accepted for the rollout"}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	check := newBdInventoryCheck(o.city.city, o.cfg)
	r := check.Run(&doctor.CheckContext{CityPath: o.city.city})
	if r.Status != doctor.StatusWarning {
		t.Fatalf("doctor = %+v; want a WARN", r)
	}
	head := r.Details[0]
	for _, want := range []string{"is admitted by an operator override (written ", "by operator-1", `note "accepted for the rollout"`, "against bd 1.5.1"} {
		if !strings.Contains(head, want) {
			t.Errorf("header %q lacks %q", head, want)
		}
	}
	joined := strings.Join(r.Details, "\n")
	for _, want := range []string{"`close --reason`: flag changed from the pinned 1.5.1", "(and ", "gc doctor --verbose lists them", "why the pinned-subset rule refuses it: "} {
		if !strings.Contains(joined, want) {
			t.Errorf("details lack %q:\n%s", want, joined)
		}
	}
	quarantined := 0
	for _, d := range r.Details {
		if strings.HasPrefix(d, "  `") {
			quarantined++
		}
	}
	if quarantined != bdDoctorDiffLimit {
		t.Errorf("doctor lists %d quarantined elements, want %d", quarantined, bdDoctorDiffLimit)
	}
	verbose := check.Run(&doctor.CheckContext{CityPath: o.city.city, Verbose: true})
	if verbose.Status != doctor.StatusWarning || len(verbose.Details) <= len(r.Details) {
		t.Fatalf("verbose doctor = %d details, default %d", len(verbose.Details), len(r.Details))
	}
	if ev := bdInventoryStartFinding(newBdInventoryCheck(o.city.city, o.cfg)); ev != nil {
		t.Fatalf("an override produced a controller-start event: %+v", ev)
	}
	if warm := newWarmupBdInventoryCheck(o.city.city, o.cfg).Run(&doctor.CheckContext{CityPath: o.city.city}); warm.Status != doctor.StatusWarning {
		t.Fatalf("warm-up = %+v", warm)
	}
	if status, ok := splitBdVouchStatus(o.city.city); !ok || !strings.Contains(status, "admitted by an operator override") {
		t.Fatalf("preflight = %q, %v", status, ok)
	}

	// Removing the record leaves a refusal: an error, offering the override.
	if err := os.Remove(bdOverridePath(o.city.city)); err != nil {
		t.Fatal(err)
	}
	rr := newBdInventoryCheck(o.city.city, o.cfg).Run(&doctor.CheckContext{CityPath: o.city.city})
	if rr.Status != doctor.StatusError || !strings.Contains(strings.Join(rr.Details, "\n"), "an override may admit this exact build: gc storage vouch-bd --override --sha256 "+o.sum(t)) {
		t.Fatalf("doctor after the record was removed = %+v", rr)
	}
}

// TestBdOverrideDoctorWarnsAboutAStaleRecord: a record whose path now holds
// another build (other bytes at that path) admits nothing and is a WARN
// with the remedy, even when the new build is an exact match.
func TestBdOverrideDoctorWarnsAboutAStaleRecord(t *testing.T) {
	exact := newOverrideCity(t, pinned151(t), nil, nil, "1.5.1")
	stale := bdOverride{BinaryPath: exact.bin, SHA256: strings.Repeat("0", 64), Version: "1.5.3", SeriesInventory: "bd-1.5.1", WrittenAt: time.Now(), WrittenBy: "operator-1"}
	if id, err := statBdBinary(exact.bin); err == nil {
		stale.BinaryPath = id.Path
	}
	if err := writeBdOverride(exact.city.city, stale); err != nil {
		t.Fatal(err)
	}
	sr := newBdInventoryCheck(exact.city.city, exact.cfg).Run(&doctor.CheckContext{CityPath: exact.city.city})
	if sr.Status != doctor.StatusWarning || !strings.Contains(strings.Join(sr.Details, "\n"), "is for another build (sha256 000000000000, now "+shortSHA(exact.sum(t))+"): the bd at that path has other bytes now, so it no longer applies; remove its entry from "+bdOverridePath(exact.city.city)) {
		t.Fatalf("doctor with a stale override = %+v", sr)
	}
	if _, err := exact.admission(t); err != nil {
		t.Fatalf("the exact match is refused beside a stale override: %v", err)
	}
}

// TestBdOverrideMessageBranches: only a refusal the pinned-subset rule
// reached for a build an override may admit offers the override command,
// with the full digest and the scope's rig; parser drift, an Enterprise
// build, another series, a version below the pin and an unreadable version
// never do.
func TestBdOverrideMessageBranches(t *testing.T) {
	inv := pinned151(t)
	sum := strings.Repeat("ab", 32)
	refusal := func(version string, overridable bool, gate bdflags.SubsetGateReason) bdTrustVerdict {
		judged := inv
		if gate != "" {
			judged = nil
		}
		v := newBdRefusedVerdict(sum, judged, []string{`"close": --reason shorthand or value changed`})
		v.DiffCount, v.Version, v.Closest = 1, version, inv.Name
		v.Subset = &bdSubsetRecord{Gate: gate, Overridable: overridable}
		if !overridable && gate == "" {
			v.Subset.NoOverride = "build info: built with pflag v1.0.11; gc parses with v1.0.10; install a bd built with v1.0.10 or upgrade gc"
		}
		return v
	}
	offer := "accept this exact build from a terminal with `gc storage vouch-bd --override --sha256 " + sum + " --rig frontend` (run it with --dry-run first"
	for name, tc := range map[string]struct {
		v     bdTrustVerdict
		offer bool
	}{
		"same series, at or above the pin": {refusal("1.5.3", true, ""), true},
		"parser drift or Enterprise":       {refusal("1.5.3", false, ""), false},
		"a newer series":                   {refusal("1.6.0", false, bdflags.SubsetGateNoSeries), false},
		"below the pin":                    {refusal("1.5.0-rc.1", false, bdflags.SubsetGateBelowPin), false},
		"unreadable":                       {refusal("", false, bdflags.SubsetGateUnreadable), false},
	} {
		t.Run(name, func(t *testing.T) {
			msg := bdUninventoriedRefusal(newBdUninventoriedErrorFor("/bin/bd", "frontend", tc.v))
			if got := strings.Contains(msg, offer); got != tc.offer || !tc.offer && strings.Contains(strings.ToLower(msg), "override") {
				t.Fatalf("offers the override = %v, want %v:\n%s", got, tc.offer, msg)
			}
			if strings.Contains(msg, "\n") {
				t.Fatalf("refusal spans lines: %q", msg)
			}
		})
	}
	// A real Enterprise build in the series: the rule's refusal is not
	// overridable, so nothing offers the override.
	o := newOverrideCity(t, inv, mutMergeReusesM, nil, "1.5.3")
	bdIsEnterpriseBuild = func(string) bool { return true }
	_, err := o.admission(t)
	if err == nil || strings.Contains(bdUninventoriedRefusal(err), "vouch-bd --override") {
		t.Fatalf("an Enterprise build's refusal = %v", bdUninventoriedRefusal(err))
	}
}

// TestBdOverrideFlags: --sha256, --note and --dry-run belong to --override,
// which needs a full digest and a one-line note.
func TestBdOverrideFlags(t *testing.T) {
	good := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		req  bdOverrideRequest
		want string
	}{
		{bdOverrideRequest{sha256: good}, ""},
		{bdOverrideRequest{sha256: good[:12]}, "full sha256"},
		{bdOverrideRequest{sha256: strings.ToUpper(good)}, "full sha256"},
		{bdOverrideRequest{sha256: good, note: "two\nlines"}, "one line"},
	} {
		if got := bdOverrideFlagsProblem(tc.req); got == "" != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.req, got, tc.want)
		}
	}
	var stderr bytes.Buffer
	cmd := newStorageVouchBdCmd(storageCommandSurface{Namespace: "storage"}, &bytes.Buffer{}, &stderr)
	cmd.SetArgs([]string{"--sha256", good})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil || !strings.Contains(stderr.String(), "--sha256 is for --override") {
		t.Fatalf("--sha256 without --override: %v, %s", err, stderr.String())
	}
}

// TestBdOverrideEventPayload: the event names the build, the pinned build
// it is admitted against, who and how much it refuses.
func TestBdOverrideEventPayload(t *testing.T) {
	o := newOverrideCity(t, pinned151(t), mutMergeReusesM, nil, "1.5.3")
	if out, err := o.run(t, bdOverrideRequest{note: "n"}); err != nil {
		t.Fatalf("override: %v\n%s", err, out)
	}
	for _, line := range strings.Split(o.events(t), "\n") {
		if !strings.Contains(line, bdOverrideWrittenEvent) {
			continue
		}
		var ev struct {
			Payload struct {
				SHA256        string `json:"sha256"`
				PinnedVersion string `json:"pinned_version"`
				Note          string `json:"note"`
				WrittenBy     string `json:"written_by"`
				Quarantined   int    `json:"quarantined"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		if p := ev.Payload; p.SHA256 != o.sum(t) || p.PinnedVersion != "1.5.1" || p.Note != "n" || p.WrittenBy == "" || p.Quarantined != 1 {
			t.Fatalf("payload = %+v", p)
		}
		return
	}
	t.Fatalf("no %s event:\n%s", bdOverrideWrittenEvent, o.events(t))
}

// TestBdGuardInventoryLeavesQuarantinedArgvToTheScans: gc bd's own guards
// read argv through the admitted pinned inventory, but not an argv that
// names something an override's quarantine holds (the build changed it, so
// the pin's reading is not bd's): for that argv they get no inventory and
// use the scans a binary no pin matches gets. Other argvs, and exact and
// subset admissions, keep the pinned inventory.
func TestBdGuardInventoryLeavesQuarantinedArgvToTheScans(t *testing.T) {
	inv := pinned151(t)
	_, a := overrideAdmissionFor(t, inv, combine(mutReasonShorthand, mutRootAsOf), nil)
	for _, argv := range []string{"close gc-1 -r done", "close gc-1 --reason=done", "--as-of 2026-01-01 show gc-1"} {
		if got, err := bdGuardInventory(a, nil, strings.Fields(argv)); got != nil || !errors.Is(err, errBdArgvQuarantined) {
			t.Errorf("%q: inventory %v, %v; want none", argv, got, err)
		}
	}
	for _, argv := range []string{"close gc-1", "show gc-1 --long"} {
		if got, err := bdGuardInventory(a, nil, strings.Fields(argv)); got != inv || err != nil {
			t.Errorf("%q: inventory %v, %v; want the pin", argv, got, err)
		}
	}
	if got, err := bdGuardInventory(bdExactAdmission(inv), nil, strings.Fields("close gc-1 -r done")); got != inv || err != nil {
		t.Errorf("an exact admission: %v, %v", got, err)
	}
	want := errors.New("no bd")
	if got, err := bdGuardInventory(bdSplitAdmission{}, want, nil); got != nil || !errors.Is(err, want) {
		t.Errorf("a resolver error: %v, %v", got, err)
	}
}

// TestBdOverrideRefusesHelpCarryingAQuarantinedFlag: under an override,
// help is refused for an argv that carries a quarantined flag or route-node
// name, as the command itself is, in every spelling; plain help for a
// command the quarantine leaves alone is still forwarded, and help under
// an exact or subset admission is unchanged.
func TestBdOverrideRefusesHelpCarryingAQuarantinedFlag(t *testing.T) {
	inv := pinned151(t)
	forceTakesValue := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		replaceFlags(cmds["close"], func(f *pflag.Flag) bool { return f.Name != "force" }, func(fs *pflag.FlagSet) {
			fs.StringP("force", "f", "", "Force close pinned issues or unsatisfied gates")
		})
	}
	o, a := overrideAdmissionFor(t, inv, combine(mutRootAsOf, forceTakesValue), nil)
	for _, argv := range []string{"--as-of asbuilt show --help", "close --force --help", "close -f --help", "--as-of x show gc-1", "close --force gc-1"} {
		got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city)
		if !strings.Contains(got.refusal, "is quarantined for this bd build") {
			t.Errorf("%q under the override: %q", argv, got.refusal)
		}
	}
	for _, argv := range []string{"show --help", "close --help", "--help"} {
		if got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city); got.refusal != "" {
			t.Errorf("%q under the override: refused: %s", argv, got.refusal)
		}
	}
	for name, adm := range map[string]bdSplitAdmission{"exact": bdExactAdmission(inv), "subset": {inv: inv, match: bdMatchSubset, verified: a.verified, rootRunnable: true}} {
		for _, argv := range []string{"close --force --help", "show --help"} {
			if got := resolveBdSplitCommandFor(adm, strings.Fields(argv), o.city.city); got.refusal != "" {
				t.Errorf("%s: %q refused: %s", name, argv, got.refusal)
			}
		}
	}
	// End to end through gc bd on the split city.
	prev := bdSplitInventoryResolver
	bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (bdSplitAdmission, error) { return a, nil }
	t.Cleanup(func() { bdSplitInventoryResolver = prev })
	for _, argv := range []string{"close -f --help", "--as-of asbuilt show --help"} {
		var stdout, stderr bytes.Buffer
		if code := doBd(strings.Fields(argv), &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "is quarantined for this bd build") {
			t.Errorf("gc bd %s: exit %d, stderr %q", argv, code, stderr.String())
		}
	}
}

// TestBdOverrideReadsHelpAsBdDoes: under an override, a short-flag run that
// ends in a value flag before the command word is read by bd's lookup and
// parse (Resolve) differently from a whole-argv parse. Help is refused for
// a quarantined flag in bd's reading, for an argv gc cannot parse whole,
// and for such a run at all; the guards' read-through-pin falls back for
// such an argv too. Plain help, and help under an exact or subset
// admission, are unchanged.
func TestBdOverrideReadsHelpAsBdDoes(t *testing.T) {
	inv := pinned151(t)
	forceTakesValue := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		replaceFlags(cmds["close"], func(f *pflag.Flag) bool { return f.Name != "force" }, func(fs *pflag.FlagSet) {
			fs.StringP("force", "f", "", "Force close pinned issues or unsatisfied gates")
		})
	}
	o, a := overrideAdmissionFor(t, inv, combine(mutRootAsOf, forceTakesValue), nil)
	refuse := func(argv, want string) {
		t.Helper()
		if got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city); !strings.Contains(got.refusal, want) {
			t.Errorf("%q under the override: %q; want %q", argv, got.refusal, want)
		}
	}
	// bd reads --force here: -r takes --reason, then --force.
	refuse("-qr close --reason --force --help", "is quarantined for this bd build")
	// A whole-argv parse fails: -C takes comments, and --as-of is then
	// close's unknown flag.
	refuse("-qC comments add --as-of --help", "this bd build has a quarantine, so gc forwards only an argv it can read")
	// No quarantined flag in either reading, but a run whose last flag
	// takes the next argument.
	refuse("-qr close x --help", "ends in a flag that takes the next argument")
	for _, argv := range []string{"show --help", "close --help", "--help", "close -r x --help"} {
		if got := resolveBdSplitCommandFor(a, strings.Fields(argv), o.city.city); got.refusal != "" {
			t.Errorf("%q under the override: refused: %s", argv, got.refusal)
		}
	}
	for name, adm := range map[string]bdSplitAdmission{"exact": bdExactAdmission(inv), "subset": {inv: inv, match: bdMatchSubset, verified: a.verified, rootRunnable: true}} {
		for _, argv := range []string{"-qr close x --help", "show --help"} {
			if got := resolveBdSplitCommandFor(adm, strings.Fields(argv), o.city.city); got.refusal != "" {
				t.Errorf("%s: %q refused: %s", name, argv, got.refusal)
			}
		}
	}
	// The guards read such an argv without the pin.
	if got, err := bdGuardInventory(a, nil, strings.Fields("-qr close --reason --force")); got != nil || !errors.Is(err, errBdArgvQuarantined) {
		t.Errorf("the guards' inventory for a run hiding --force: %v, %v", got, err)
	}
}

// TestBdPinnedBlockFlagsFollowsCobrasHelpBlocks: a command's "local" block
// is its own local and persistent flags (cobra's "Flags:"), its "inherited"
// block its ancestors' persistent flags ("Global Flags:"); together they
// are every pinned flag of the command, each in one block.
func TestBdPinnedBlockFlagsFollowsCobrasHelpBlocks(t *testing.T) {
	inv := pinned151(t)
	root := inv.Command("")
	if root == nil || len(root.Persistent) == 0 {
		t.Fatal("the pinned root has no persistent flags")
	}
	persistent := "--" + root.Persistent[0].Name
	if got := bdPinnedBlockFlags(inv, "", "local"); !slices.Contains(got, persistent) {
		t.Errorf("the root's local block %q lacks its own persistent %s", got, persistent)
	}
	if got := bdPinnedBlockFlags(inv, "", "inherited"); len(got) != 0 {
		t.Errorf("the root inherits %q", got)
	}
	// bdp has persistent flags of its own (no forwarded path does but the
	// root): they are in its local block, the root's in its inherited one.
	if c := inv.Command("bdp"); c == nil || len(c.Persistent) == 0 {
		t.Fatal("the pinned bdp has no persistent flags")
	} else if got := bdPinnedBlockFlags(inv, "bdp", "local"); !slices.Contains(got, "--"+c.Persistent[0].Name) {
		t.Errorf("bdp's local block %q lacks its own persistent --%s", got, c.Persistent[0].Name)
	}
	for _, path := range []string{"", "close", "comments add", "mol wisp list", "bdp", "bdp get"} {
		local, inherited := bdPinnedBlockFlags(inv, path, "local"), bdPinnedBlockFlags(inv, path, "inherited")
		var want []string
		for _, f := range inv.Flags(path) {
			want = append(want, "--"+f.Name)
		}
		got := append(append([]string(nil), local...), inherited...)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%q: local %q + inherited %q; want each of %q once", path, local, inherited, want)
		}
		if path != "" && !slices.Contains(inherited, persistent) {
			t.Errorf("%q: the root's persistent %s is not inherited: %q", path, persistent, inherited)
		}
	}
}

// TestGcBdRefusesQualifiedOperandsUnderAnOverride is the override's
// counterpart of TestGcBdRefusesQualifiedOperandsUnderASubsetAdmission:
// bdp get's --select no longer takes a value, so bd reads //work/x as a
// qualified operand. A split city does not forward bdp get, so the
// quarantine does not hold it, and an override vouches for the pinned tree
// only on what a split city forwards; the refusal holds on every city type
// all the same, as do all of bdQualifiedRefused.
func TestGcBdRefusesQualifiedOperandsUnderAnOverride(t *testing.T) {
	_, adm := overrideAdmissionFor(t, pinned151(t), combine(mutMergeReusesM, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		replaceFlags(cmds["bdp get"], func(f *pflag.Flag) bool { return f.Name != "select" }, func(fs *pflag.FlagSet) {
			fs.Bool("select", false, "Select the default projection")
		})
	}), nil)
	if _, _, hit := adm.quarantine.hitArgv(adm.inv, strings.Fields("bdp get --select //work/x")); hit {
		t.Fatalf("the quarantine holds bdp get --select, which a split city does not forward: %q", adm.quarantine.lines())
	}
	argvs := append([][]string{{"bdp", "get", "--select", "//work/x"}}, bdQualifiedRefused...)
	for name, opts := range map[string]bdParityOpts{"single-store": {}, "split": {storage: bdSQLRefusalSplitStorage}} {
		for _, argv := range argvs {
			t.Run(name+"/"+strings.Join(argv, " "), func(t *testing.T) {
				c := newBdParityCity(t, opts)
				prev := bdSplitInventoryResolver
				bdSplitInventoryResolver = func(string, *config.City, execStoreTarget) (bdSplitAdmission, error) { return adm, nil }
				t.Cleanup(func() { bdSplitInventoryResolver = prev })
				var stdout, stderr bytes.Buffer
				if code := doBd(argv, &stdout, &stderr); code != 1 {
					t.Errorf("exit = %d, want 1 (stderr %q)", code, stderr.String())
				}
				if log := readBdParityLog(t, c.scratch); log != "" {
					t.Errorf("bd ran: %s", bdFirstLine(log))
				}
			})
		}
	}
}
