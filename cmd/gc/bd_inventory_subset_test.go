//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// The pinned-subset rule end to end: the in-process fake bd (a mutated
// mirror of 1.5.1 under cobra's ExecuteC) walked by resolveBdInventory.

// subsetVerdict walks 1.5.1's mirror with mutate applied, for a binary that
// reports version, and returns the verdict and the fixture.
func subsetVerdict(t *testing.T, mutate bdMirrorMutation, version string) (bdTrustVerdict, bdIdentityFixture) {
	t.Helper()
	f := newBdIdentityFixture(t, pinned151(t), mutate, nil)
	stubBdVerdictVersion(t, version)
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil {
		t.Fatalf("resolveBdInventory: %v", err)
	}
	return v, f
}

// replaceFlags rebuilds c's local flags: every flag keep returns true for,
// then add's.
func replaceFlags(c *cobra.Command, keep func(*pflag.Flag) bool, add func(*pflag.FlagSet)) {
	var kept []*pflag.Flag
	c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if keep(f) {
			kept = append(kept, f)
		}
	})
	c.ResetFlags()
	for _, f := range kept {
		c.Flags().AddFlag(f)
	}
	add(c.Flags())
}

func newChild(name string) *cobra.Command {
	return &cobra.Command{Use: name, Run: func(*cobra.Command, []string) {}}
}

func assertSubsetAdmission(t *testing.T, v bdTrustVerdict) {
	t.Helper()
	inv := pinned151(t)
	if v.Match != bdMatchSubset || v.Inventory != "" || v.AdmittedInventory != inv.Name || v.Policy != bdTrustPolicy(inv) || !v.currentPolicy() {
		t.Fatalf("verdict = %+v; want a subset admission against %s", v, inv.Name)
	}
	if v.Subset == nil || len(v.Subset.Failures) != 0 || v.Identity == nil || !v.Identity.RootUsageOK || len(v.Identity.Failures) != 0 {
		t.Fatalf("subset record = %+v, identity %+v", v.Subset, v.Identity)
	}
	if _, ok := bdAdmissionFromVerdict(v); !ok {
		t.Fatal("the subset verdict admits nothing")
	}
}

// TestBdSubsetAdmitsLaterBuildsThatKeepWhatGcForwards is the admit matrix:
// each change leaves what gc bd forwards, and bd's lookup of it, unchanged.
func TestBdSubsetAdmitsLaterBuildsThatKeepWhatGcForwards(t *testing.T) {
	required, _ := pinned151(t).RouteSets(bdSplitAllowlistPaths())
	for _, p := range []string{"sync", "doctor", "dep"} {
		if slices.Contains(required, p) != (p == "dep") {
			t.Fatalf("the fixture expects %q in R only for dep; R = %v", p, required)
		}
	}
	for name, mutate := range map[string]bdMirrorMutation{
		"reworded usage": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
		},
		"padding moved by a new long flag": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["list"].Flags().String("a-much-longer-name-than-any-other-flag", "", "New")
		},
		"a genuinely new flag on a forwarded command": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["show"].Flags().Bool("zz-frobnicate", false, "New")
		},
		"a new root command": func(root *cobra.Command, _ map[string]*cobra.Command) {
			root.AddCommand(newChild("aaa-new"))
		},
		"a new child of dep": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["dep"].AddCommand(newChild("zz-graph"))
		},
		"1.5.1's default-like usage, reworded": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["status"].Flags().Lookup("all").Usage = "Show every issue"
			cmds["gate list"].Flags().Lookup("limit").Usage = "At most this many gates"
		},
		"a command gc does not forward stopped parsing flags": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["sync"].DisableFlagParsing = true
		},
		"a command gc does not forward prints a Flags section in its Long text": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["doctor"].Long = "Check the workspace.\n\nFlags:\n  --nothing   prose"
		},
		"a command gc does not forward gains a grouped child": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["doctor"]
			c.AddGroup(&cobra.Group{ID: "more", Title: "More Commands:"})
			child := &cobra.Command{Use: "deep", GroupID: "more", Run: func(*cobra.Command, []string) {}}
			c.AddCommand(child)
		},
		"a command gc does not forward answers as another": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["doctor"], "aa", true, "doctor"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, f := subsetVerdict(t, mutate, "1.5.3")
			assertSubsetAdmission(t, v)
			if v.Subset.DifferenceCount == 0 || len(v.Subset.Differences) == 0 {
				t.Fatalf("an admission that differs from the pin lists no difference: %+v", v.Subset)
			}
			// Cached: the next call walks nothing.
			walks := f.calls.Load()
			if again, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || again.Source != "cache" || again.Match != bdMatchSubset || f.calls.Load() != walks {
				t.Fatalf("second verdict = %+v, %v", again, err)
			}
		})
	}
}

// TestBdSubsetRefusesChangesThatReachWhatGcForwards is the refuse matrix,
// end to end: each binary is refused against 1.5.1, and the refusal is
// cached.
func TestBdSubsetRefusesChangesThatReachWhatGcForwards(t *testing.T) {
	inv := pinned151(t)
	type tc struct {
		name   string
		mutate bdMirrorMutation
		want   string // a substring of one reason
	}
	cases := []tc{
		{"a missing forwarded command", func(root *cobra.Command, cmds map[string]*cobra.Command) {
			root.RemoveCommand(cmds["close"])
		}, `identity: "close" did not answer --help (bd exited 1: unknown command "close" for "bd")`},
		{"a removed pinned alias", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Aliases = nil
		}, `identity: "done" did not answer --help (bd exited 1: unknown command "done" for "bd")`},
		{"a new word under a forwarding parent", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["comments"].AddCommand(newChild("zz"))
		}, `"comments": adds subcommand "zz" under a command whose subcommands gc bd forwards`},
		{"a new alias on a forwarding parent's child", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["mol wisp list"].Aliases = append(cmds["mol wisp list"].Aliases, "ls")
		}, `"mol wisp": "list" adds alias "ls"`},
		{"a shorthand removed", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Flags().Lookup("reason").Shorthand = ""
		}, `"close": --reason shorthand or value changed: "-r, --reason string" → "--reason string"`},
		{"a default changed", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["list"].Flags().Lookup("limit").DefValue = "51"
		}, `"list": --limit default 50 → 51`},
		{"a NoOptDefVal added", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Flags().Lookup("reason").NoOptDefVal = "done"
		}, `"close": --reason shorthand or value changed`},
		{"a forwarded flag deprecated", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			_ = cmds["list"].Flags().MarkDeprecated("limit", "use --max")
		}, `"list": --limit is missing`},
		{"a local flag shadowing an inherited one", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["show"].Flags().Bool("json", false, "JSON")
		}, `"show": global --json is missing`},
		{"a new root bool named like a forwarded flag", func(root *cobra.Command, _ map[string]*cobra.Command) {
			root.Flags().Bool("as-of", false, "Read as of a time")
		}, `bd: new flag --as-of uses --as-of, a flag name of a command gc bd forwards below it`},
		{"a new mol wisp flag named like a mol wisp gc flag", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["mol wisp"].Flags().Bool("age", false, "New")
		}, `"mol wisp": new flag --age uses --age`},
		{"a hidden flag's shorthand taken by a new bool", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			replaceFlags(cmds["close"], func(f *pflag.Flag) bool { return f.Name != "message" }, func(fs *pflag.FlagSet) {
				fs.String("message", "", "Reason")
				fs.Lookup("message").Hidden = true
				fs.BoolP("merge", "m", false, "Merge")
			})
		}, `"close": new flag --merge reuses -m, the shorthand of pinned --message`},
		{"a hidden flag shown with another type", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			replaceFlags(cmds["close"], func(f *pflag.Flag) bool { return f.Name != "message" }, func(fs *pflag.FlagSet) {
				fs.BoolP("message", "m", false, "Message")
			})
		}, `"close": --message, a pinned hidden flag now shown, shorthand or value changed`},
		{"a new flag with a remote-shaped name", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["doctor"].Flags().String("remote-url", "", "New")
		}, `"doctor": new flag --remote-url looks like a store or remote selector ("remote")`},
		{"a new command with a store-shaped name", func(root *cobra.Command, _ map[string]*cobra.Command) {
			root.AddCommand(newChild("store-sync"))
		}, `bd: new command store-sync looks like a store or remote selector ("store")`},
		{"a new alias with a remote-shaped name", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["doctor"].Aliases = append(cmds["doctor"].Aliases, "upstream-check")
		}, `"doctor": new alias upstream-check looks like a store or remote selector ("upstream")`},
		{"the root no longer runnable", func(root *cobra.Command, _ map[string]*cobra.Command) {
			root.Run = nil
		}, `identity: the root's usage is`},
		{"a new root command capturing a forwarded word", func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["show"], "aa", false, "show"))
		}, `"show" answers as "bd aa [flags]", not "bd show"`},
		{"a hidden root command capturing a forwarded word", func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["show"], "aa", true, "show"))
		}, `"show" answers as "bd aa [flags]", not "bd show"`},
		{"a forwarding parent's child stopped parsing flags", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["graph check"].DisableFlagParsing = true
			cmds["graph check"].Aliases = append(cmds["graph check"].Aliases, "foo")
		}, `"graph check" printed no Usage section`},
		{"a forwarded command listed twice", func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["show"], "show", false))
		}, `"show" is listed twice under "bd"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, f := subsetVerdict(t, c.mutate, "1.5.3")
			if v.Match != "" || v.Inventory != "" || v.AdmittedInventory != "" || v.Judged != inv.Name || v.Policy != bdTrustPolicy(inv) || v.Subset == nil || len(v.Subset.Failures) == 0 {
				t.Fatalf("verdict = %+v; want a subset refusal against %s", v, inv.Name)
			}
			all := ""
			for _, fl := range v.Subset.Failures {
				all += fl.String() + "\n"
			}
			if !strings.Contains(all, c.want) {
				t.Fatalf("reasons lack %q:\n%s", c.want, all)
			}
			if _, ok := bdAdmissionFromVerdict(v); ok {
				t.Fatal("a refusal admits")
			}
			walks := f.calls.Load()
			if again, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || again.Source != "cache" || again.Match != "" || f.calls.Load() != walks {
				t.Fatalf("second verdict = %+v, %v; want the cached refusal", again, err)
			}
		})
	}
}

// TestBdSubsetScopeGate: the rule applies only to a version in a pinned OSS
// series at or above its newest pin, by semantic-version precedence; an
// Enterprise build admits exact matches only.
func TestBdSubsetScopeGate(t *testing.T) {
	reworded := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
	}
	for _, tc := range []struct {
		version string
		admit   bool
		gate    bdflags.SubsetGateReason
	}{
		{"1.5.3", true, ""},
		{"1.5.1", true, ""},
		{"1.5.0", false, bdflags.SubsetGateBelowPin},
		{"1.5.0-rc.10", false, bdflags.SubsetGateBelowPin},
		{"1.5.0-rc.3", false, bdflags.SubsetGateBelowPin},
		{"1.5.0-rc.2", false, bdflags.SubsetGateBelowPin},
		{"1.5.0-rc.1", false, bdflags.SubsetGateBelowPin},
		{"1.6.0", false, bdflags.SubsetGateNoSeries},
		{"", false, bdflags.SubsetGateUnreadable},
	} {
		t.Run("version "+tc.version, func(t *testing.T) {
			v, _ := subsetVerdict(t, reworded, tc.version)
			if tc.admit {
				assertSubsetAdmission(t, v)
				return
			}
			if v.Match != "" || v.Subset == nil || v.Subset.Gate != tc.gate || v.Judged != "" || v.Policy != bdTrustPolicy(nil) {
				t.Fatalf("verdict = %+v (subset %+v); want a refusal with gate %q", v, v.Subset, tc.gate)
			}
		})
	}
	// An Enterprise build changed the same way, reporting the Enterprise
	// pin's version, is refused: the gate never names an Enterprise pin.
	ent := bdflags.InventoryByName(bdEnterpriseInventory)
	f := newBdIdentityFixture(t, ent, reworded, nil)
	stubBdVerdictVersion(t, ent.PinnedVersion())
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Match != "" || v.AdmittedInventory != "" {
		t.Fatalf("a changed Enterprise build = %+v, %v; want a refusal", v, err)
	}
	if strings.Contains(newBdUninventoriedError(f.bin, v).Error(), "Enterprise") {
		t.Errorf("the refusal names the Enterprise build: %v", newBdUninventoriedError(f.bin, v))
	}
	// A 1.4.1 build (below the 1.4 series' newest pin, 1.4.2) with 1.4.0's
	// tree reworded is refused, though 1.4.0 is pinned.
	f = newBdIdentityFixture(t, bdflags.InventoryByName("bd-1.4.0"), reworded, nil)
	stubBdVerdictVersion(t, "1.4.1")
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Match != "" || v.Subset == nil || v.Subset.Gate != bdflags.SubsetGateBelowPin {
		t.Fatalf("1.4.1 with a reworded 1.4.0 tree = %+v, %v; want a refusal below the pin", v, err)
	}
}

// TestBdSubsetRequiresGcsParserSet: a later build whose tree passes every
// check but whose pflag differs from gc's is refused, with the parser
// remedy and no override.
func TestBdSubsetRequiresGcsParserSet(t *testing.T) {
	f := newBdIdentityFixture(t, pinned151(t), func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
	}, nil)
	bdBuildInfoCheck = func(_ string, inv *bdflags.Inventory) error {
		return checkBdBuildInfo(&debug.BuildInfo{Path: "github.com/steveyegge/beads/cmd/bd", Deps: []*debug.Module{
			{Path: "github.com/spf13/cobra", Version: "v1.10.2", Sum: bdflags.VettedParsers()[0].Sum},
			{Path: "github.com/spf13/pflag", Version: "v1.0.11"},
		}}, inv)
	}
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Match != "" || v.Judged != "bd-1.5.1" || len(v.Diffs) != 1 {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	msg := bdUninventoriedRefusal(newBdUninventoriedError(f.bin, v))
	if !strings.Contains(msg, "built with pflag v1.0.11; gc parses with v1.0.10; install a bd built with v1.0.10 or upgrade gc") || strings.Contains(strings.ToLower(msg), "override") {
		t.Fatalf("refusal = %s", msg)
	}
	for _, inv := range bdflags.Inventories() {
		vetted := bdflags.VettedParsers()
		if inv.Provenance.CobraVersion != vetted[0].Version || inv.Provenance.PflagVersion != vetted[1].Version {
			t.Errorf("%s was dumped with cobra %s and pflag %s, not gc's vetted set %v", inv.Name, inv.Provenance.CobraVersion, inv.Provenance.PflagVersion, vetted)
		}
	}
}

// TestBdSubsetWalkGoesPastANewRootCommand: a new root command no pin has
// makes the tree match no inventory exactly at the root, where the walk
// used to stop. It now goes on through every required path (and the alias
// probes), never runs the new command, and admits the build.
func TestBdSubsetWalkGoesPastANewRootCommand(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, func(root *cobra.Command, _ map[string]*cobra.Command) {
		root.AddCommand(newChild("aaa-new"))
	}, nil)
	stubBdVerdictVersion(t, "1.5.3")
	var mu sync.Mutex
	ran := map[string]bool{}
	inner := bdWalkRunnerFor
	bdWalkRunnerFor = func(bdPath, home string) bdHelpRunner {
		run := inner(bdPath, home)
		return func(ctx context.Context, path []string) (string, error) {
			mu.Lock()
			ran[strings.Join(path, " ")] = true
			mu.Unlock()
			return run(ctx, path)
		}
	}
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil {
		t.Fatal(err)
	}
	assertSubsetAdmission(t, v)
	if ran["aaa-new"] {
		t.Error("the walk ran the new command")
	}
	required, _ := inv.RouteSets(bdSplitAllowlistPaths())
	for _, p := range append(required, "done", "view", "dep rm") {
		if !ran[p] {
			t.Errorf("the walk did not read %q", p)
		}
	}
	if !slices.Contains(v.Subset.Differences, `bd: adds subcommand "aaa-new"`) {
		t.Errorf("differences = %q", v.Subset.Differences)
	}
}

// TestBdSubsetRecordsAreRefusedByLegacyGc: a subset verdict this gc wrote
// (by a real walk) is read by the frozen pre-change matching logic as "not
// admitted", from the cache and from cross-path reuse, and is never written
// into the vouch file.
func TestBdSubsetRecordsAreRefusedByLegacyGc(t *testing.T) {
	v, f := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["show"].Flags().Bool("zz-frobnicate", false, "New")
	}, "1.5.3")
	assertSubsetAdmission(t, v)
	id, _ := statBdBinary(f.bin)
	if admitted, how := legacyResolve(t, f.city, id, v.SHA256); admitted {
		t.Fatalf("the legacy gc admitted a subset verdict (by %s)", how)
	}
	other := bdBinaryID{Path: filepath.Join(t.TempDir(), "bd"), Dev: id.Dev, Ino: id.Ino + 1, Size: id.Size}
	if admitted, how := legacyResolve(t, f.city, other, v.SHA256); admitted {
		t.Fatalf("the legacy gc admitted a subset verdict under another path (by %s)", how)
	}
	if _, err := vouchBdForScopePath(t, f.city, f.bin); err == nil || !strings.Contains(err.Error(), "the vouch file holds exact matches only") {
		t.Fatalf("vouching a subset admission: %v", err)
	}
	if _, err := os.Stat(bdVouchPath(f.city)); !os.IsNotExist(err) {
		t.Fatalf("a vouch file was written for a subset admission: %v", err)
	}
	// This gc reuses the subset verdict for the same bytes elsewhere.
	copyPath := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(copyPath, mustReadFile(t, f.bin), 0o755); err != nil {
		t.Fatal(err)
	}
	walks := f.calls.Load()
	if reused, err := resolveBdInventory(f.city, copyPath, bdTrustOpts{}); err != nil || reused.Match != bdMatchSubset || reused.Source != "cache" || f.calls.Load() != walks {
		t.Fatalf("a copy = %+v, %v; want the subset verdict reused", reused, err)
	}
}

// vouchBdForScopePath is vouchBdForScope's judgment for the binary at
// bdPath: a forced walk, then the vouch the verdict would become.
func vouchBdForScopePath(t *testing.T, city, bdPath string) (bdVouch, error) {
	t.Helper()
	id, err := statBdBinary(bdPath)
	if err != nil {
		t.Fatal(err)
	}
	v, err := resolveBdInventory(city, bdPath, bdTrustOpts{forceWalk: true})
	if err != nil {
		t.Fatal(err)
	}
	return bdVouchFromVerdict(id.Path, v)
}

// TestBdSubsetRefusalIsReJudgedWhenTheAllowlistChanges: a refusal judged
// against a pinned build carries that build's sets in its policy, so a gc
// whose allowlist differs walks the binary again.
func TestBdSubsetRefusalIsReJudgedWhenTheAllowlistChanges(t *testing.T) {
	v, f := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["list"].Flags().Lookup("limit").DefValue = "51"
	}, "1.5.3")
	if v.Match != "" || v.Judged != "bd-1.5.1" {
		t.Fatalf("verdict = %+v", v)
	}
	bdSplitAllowlist["dolt pull"] = bdSplitCommand{why: "test"}
	t.Cleanup(func() { delete(bdSplitAllowlist, "dolt pull") })
	walks := f.calls.Load()
	again, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || again.Source != "walk" || f.calls.Load() == walks || again.Policy != bdTrustPolicy(pinned151(t)) {
		t.Fatalf("after the allowlist grew = %+v, %v; want a re-walk", again, err)
	}
}

// TestBdSubsetHelpForwarding: under a subset admission, --help is forwarded
// only for a forwarded or routing path whose identity the walk proved, the
// help path's alias waiver applies only to such a path, and bare gc bd runs
// bd's root only when the root's runnable state is the pinned one. The
// exact rule is unchanged.
func TestBdSubsetHelpForwarding(t *testing.T) {
	inv := pinned151(t)
	required, _ := inv.RouteSets(bdSplitAllowlistPaths())
	for _, p := range []string{"sync", "mol bond", "doctor"} {
		if slices.Contains(required, p) {
			t.Fatalf("the fixture expects %q outside R", p)
		}
	}
	v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["sync"].DisableFlagParsing = true
	}, "1.5.3")
	assertSubsetAdmission(t, v)
	adm, _ := bdAdmissionFromVerdict(v)
	if adm.exact() || !adm.rootRunnable || len(adm.verified) != len(required) {
		t.Fatalf("admission = %+v", adm)
	}
	exact := bdExactAdmission(inv)
	for _, tc := range []struct {
		argv       string
		underExact bool
		underSub   bool
	}{
		{"show --help", true, true},
		{"view --help", true, true},
		{"dep rm --help", true, true},
		{"--help", true, true},
		{"mol wisp gc --help", true, true},
		{"sync --help", true, false},
		{"mol fart --help", true, false},
		{"mol bond --help", true, false},
		{"doctor --help", true, false},
		{"", true, true},
		{"--json", true, true},
		{"show gc-1", true, true},
	} {
		argv := strings.Fields(tc.argv)
		if got := resolveBdSplitCommandFor(exact, argv, "/scope"); (got.refusal == "") != tc.underExact {
			t.Errorf("exact %q: refusal %q", tc.argv, got.refusal)
		}
		got := resolveBdSplitCommandFor(adm, argv, "/scope")
		if (got.refusal == "") != tc.underSub {
			t.Errorf("subset %q: refusal %q", tc.argv, got.refusal)
		}
		// A spelling through an alias is refused by the alias check (the
		// waiver applies only to verified paths), any other by the help
		// rule.
		if !tc.underSub && strings.HasSuffix(tc.argv, "--help") && tc.argv != "mol fart --help" && !strings.Contains(got.refusal, bdUnvettedHelpRefusal) {
			t.Errorf("subset %q: refusal %q does not say why", tc.argv, got.refusal)
		}
	}
	if got := resolveBdSplitCommandFor(adm, []string{"sync", "--help"}, "/scope"); !strings.Contains(got.refusal, bdUnvettedHelpRefusal) {
		t.Errorf("sync --help: %q", got.refusal)
	}
	// A path whose identity was not proved is not verified, even in R.
	partial := adm
	partial.verified = map[string]bool{"": true}
	if got := resolveBdSplitCommandFor(partial, []string{"view", "--help"}, "/scope"); got.refusal == "" {
		t.Error("help through an alias of an unverified path was forwarded")
	}
	noRoot := adm
	noRoot.rootRunnable = false
	for _, argv := range [][]string{nil, {"--json"}} {
		if got := resolveBdSplitCommandFor(noRoot, argv, "/scope"); got.refusal == "" {
			t.Errorf("bare %q forwarded to a root whose runnable state changed", argv)
		}
		if got := resolveBdSplitCommandFor(exact, argv, "/scope"); got.refusal != "" {
			t.Errorf("exact bare %q: %q", argv, got.refusal)
		}
	}
	// End to end through the guard, with the admission as gc bd gets it.
	deps := splitTestDeps(nil, nil)
	deps.admission = func() (bdSplitAdmission, error) { return adm, nil }
	if g := bdClassFlipGuard(splitGuardTestCity(), t.TempDir(), []string{"sync", "--help"}, deps); !strings.Contains(g.refusal, bdUnvettedHelpRefusal) || g.kind != bdRefusalAllowlist {
		t.Fatalf("guard = %+v", g)
	}
	if g := bdClassFlipGuard(splitGuardTestCity(), t.TempDir(), []string{"show", "--help"}, deps); g.refusal != "" {
		t.Fatalf("guard on show --help = %+v", g)
	}
}

// TestBdSubsetJudgeReadsAreCovered: every bd read gc's own judges run
// resolves, in every pinned inventory that has its command, to a path in R,
// with only flags that are pinned visible flags of that path, so the
// pinned-flag, route-flag and flag-reuse checks cover each one.
func TestBdSubsetJudgeReadsAreCovered(t *testing.T) {
	for _, inv := range bdflags.Inventories() {
		required, _ := inv.RouteSets(bdSplitAllowlistPaths())
		for _, read := range bdSplitJudgeReads() {
			argv := strings.Fields(strings.NewReplacer("<id>", "gc-1", "<judged argv>", "").Replace(read))
			res, err := inv.Resolve(argv)
			if err != nil {
				if strings.HasPrefix(read, "mol wisp gc") && inv.Command("mol wisp gc") == nil {
					continue
				}
				t.Errorf("%s: %q does not resolve: %v", inv.Name, read, err)
				continue
			}
			if !slices.Contains(required, res.Path) {
				t.Errorf("%s: %q resolves to %q, outside R", inv.Name, read, res.Path)
			}
			view := inv.HelpTree()[res.Path]
			visible := map[string]bool{}
			for _, block := range []string{view.Flags, view.GlobalFlags} {
				entries, err := bdflags.ParseFlagEntries(block)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries {
					visible["--"+e.Long] = true
				}
			}
			for long := range res.Flags {
				if !visible[long] {
					t.Errorf("%s: %q sets %s, not a pinned visible flag of %q", inv.Name, read, long, res.Path)
				}
			}
			if len(res.Flags) == 0 {
				t.Errorf("%s: %q sets no flag; the test proves nothing", inv.Name, read)
			}
		}
	}
}

// TestGcSetsNoCobraRoutingGlobals: gc's mirror routes with cobra's and
// pflag's defaults, as bd does: no prefix matching, no case-insensitive
// names, no traversal of parents' flags, no interspersed-argument switch,
// no normalization or parse-error allowlist, anywhere in gc's sources.
func TestGcSetsNoCobraRoutingGlobals(t *testing.T) {
	if cobra.EnablePrefixMatching || cobra.EnableCaseInsensitive {
		t.Fatalf("cobra routing globals set: prefix %v, case-insensitive %v", cobra.EnablePrefixMatching, cobra.EnableCaseInsensitive)
	}
	_, byCmd := pinned151(t).BuildMirror()
	for c := range byCmd {
		if c.TraverseChildren || c.FParseErrWhitelist.UnknownFlags {
			t.Fatalf("mirror command %q routes with a non-default setting", c.CommandPath())
		}
	}
	repo := filepath.Join("..", "..")
	knob := regexp.MustCompile(`\b(EnablePrefixMatching|EnableCaseInsensitive|TraverseChildren|SetInterspersed|SetNormalizeFunc|FParseErrWhitelist|ParseErrorsAllowlist|ParseErrorsWhitelist)\b`)
	self := "bd_inventory_subset_test.go"
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(repo, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || filepath.Base(path) == self {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if m := knob.Find(data); m != nil {
				t.Errorf("%s sets cobra/pflag routing knob %s", path, m)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestBdDoctorWarnsAboutASubsetAdmission: a subset admission is a doctor
// WARN (never OK, never an error, and no controller-start event), naming
// the binary and the pinned build and listing what differs: 20 lines and a
// tail by default, every kept line with --verbose.
func TestBdDoctorWarnsAboutASubsetAdmission(t *testing.T) {
	c := newBdParityCity(t, bdParityOpts{storage: bdSQLRefusalSplitStorage})
	pinBdBuildInfoForTest(t)
	cfg, err := loadBdPassthroughConfig(c.city, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	newest := bdOSSPinnedBuilds()[0]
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
	check := newBdInventoryCheck(c.city, cfg)
	r := check.Run(&doctor.CheckContext{CityPath: c.city})
	if r.Status != doctor.StatusWarning || len(r.Details) != 1+bdDoctorDiffLimit+1 {
		t.Fatalf("doctor = %+v; want a WARN with a header, %d differences and a tail", r, bdDoctorDiffLimit)
	}
	for _, want := range []string{"bd 1.5.1 at " + bin, "is admitted as a later build of bd " + newest.PinnedVersion()} {
		if !strings.Contains(r.Details[0], want) {
			t.Errorf("header %q lacks %q", r.Details[0], want)
		}
	}
	for _, d := range r.Details[1 : 1+bdDoctorDiffLimit] {
		if !strings.HasPrefix(d, "  ") || !strings.HasSuffix(d, ": adds --zz-new") {
			t.Errorf("detail %q is not a one-line difference", d)
		}
	}
	if tail := r.Details[len(r.Details)-1]; !regexp.MustCompile(`^  \(and \d+ more; gc doctor --verbose lists more\)$`).MatchString(tail) {
		t.Errorf("tail = %q", tail)
	}
	assertNoRawFlagBlock(t, "doctor details", r.Details...)
	assertNamesNoInventoryID(t, "doctor", strings.Join(append(r.Details, r.Message, r.FixHint), "\n"))
	verbose := check.Run(&doctor.CheckContext{CityPath: c.city, Verbose: true})
	if verbose.Status != doctor.StatusWarning || len(verbose.Details) <= 1+bdDoctorDiffLimit+1 {
		t.Fatalf("verbose doctor has %d details", len(verbose.Details))
	}
	if ev := bdInventoryStartFinding(newBdInventoryCheck(c.city, cfg)); ev != nil {
		t.Fatalf("a subset admission produced a controller-start event: %+v", ev)
	}
	// gc start's warm-up reports the cached verdict the same way.
	warm := newWarmupBdInventoryCheck(c.city, cfg).Run(&doctor.CheckContext{CityPath: c.city})
	if warm.Status != doctor.StatusWarning {
		t.Fatalf("warm-up = %+v", warm)
	}
	// The split preflight passes it, saying how it was admitted.
	if status, ok := splitBdVouchStatus(c.city); !ok || !strings.Contains(status, "later build of pinned bd "+newest.PinnedVersion()) {
		t.Fatalf("preflight = %q, %v", status, ok)
	}
}

// TestBdSubsetRefusalMessageBranches: a refusal names exact pinned versions
// and, by branch, what to do: a later build of a pinned series gives the
// reasons and the series' pin; a newer series, a version below the pin and
// an unreadable version give #10378's remedies, and only the first offers
// the override command. Each fits one line, shows
// at most three reasons, and keeps the key facts in 400 characters.
func TestBdSubsetRefusalMessageBranches(t *testing.T) {
	sixChanges := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		for p, flag := range map[string]string{"list": "limit", "ready": "limit", "show": "watch", "update": "claim", "close": "reason", "create": "title"} {
			cmds[p].Flags().Lookup(flag).Hidden = true
		}
	}
	for _, tc := range []struct {
		version string
		want    []string
	}{
		{"1.5.3", []string{"bd 1.5.3 at ", "is a later bd 1.5 build than the pinned bd 1.5.1, and gc cannot admit it: ", "(and ", "Install bd 1.5.1"}},
		{"1.6.0", []string{"bd 1.6.0 at ", "matches no bd build gc pins", "Install bd 1.5.1 or upgrade gc"}},
		{"1.5.0-rc.1", []string{"bd 1.5.0-rc.1 at ", "matches no bd build gc pins"}},
		{"", []string{"bd at ", "Install a bd build gc supports: " + bdPinnedVersionList()}},
	} {
		t.Run("version "+tc.version, func(t *testing.T) {
			v, f := subsetVerdict(t, sixChanges, tc.version)
			if v.Match != "" {
				t.Fatalf("verdict = %+v; want a refusal", v)
			}
			msg := bdUninventoriedRefusal(newBdUninventoriedError(f.bin, v))
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Errorf("refusal lacks %q:\n%s", want, msg)
				}
			}
			if strings.Contains(msg, "\n") {
				t.Errorf("refusal = %q", msg)
			}
			// Only the same-series, at-or-above-pin branch offers the
			// override, with the binary's full digest.
			offer := "`gc storage vouch-bd --override --sha256 " + v.SHA256 + "`"
			if got := strings.Contains(strings.ToLower(msg), "override"); got != (tc.version == "1.5.3") || got && !strings.Contains(msg, offer) {
				t.Errorf("refusal for %q offers an override: %v:\n%s", tc.version, got, msg)
			}
			shown := 0
			for _, d := range v.Diffs {
				if strings.Contains(msg, d) {
					shown++
				}
			}
			if shown > bdRefusalDiffLimit {
				t.Errorf("refusal shows %d reasons", shown)
			}
			assertNamesNoInventoryID(t, "refusal", msg)
			assertNoRawFlagBlock(t, "refusal", msg)
			head := bdTruncateUTF8(msg, 400)
			if len(v.Diffs) > 0 && !strings.Contains(head, v.Diffs[0]) {
				t.Errorf("the first reason is past 400 characters: %s", head)
			}
			if tc.version != "" && !strings.Contains(head, "bd "+tc.version+" at ") {
				t.Errorf("the version is past 400 characters: %s", head)
			}
		})
	}
}

// TestBdRefusalSaysWhatFailedWhenTheTreeMatched: a binary whose visible tree
// equals a pin's but that fails identity or build info is refused with
// what failed, never "its commands differ" or "matches no pinned build",
// in gc bd's refusal and in the split preflight.
func TestBdRefusalSaysWhatFailedWhenTheTreeMatched(t *testing.T) {
	inv := pinned151(t)
	for name, tc := range map[string]struct {
		mutate    bdMirrorMutation
		buildInfo bool
		want      string
	}{
		"identity": {func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["close"], "aa", true, "done"))
		}, false, `identity: "done" answers as`},
		"build info": {nil, true, "build info: built with pflag v9"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBdIdentityFixture(t, inv, tc.mutate, nil)
			stubBdVerdictVersion(t, inv.PinnedVersion())
			if tc.buildInfo {
				bdBuildInfoCheck = func(string, *bdflags.Inventory) error { return errors.New("built with pflag v9") }
			}
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Match != "" || !v.TreeMatched {
				t.Fatalf("verdict = %+v, %v", v, err)
			}
			for _, msg := range []string{newBdUninventoriedError(f.bin, v).Error(), bdRefusalSummary(f.bin, v) + " (cached verdict)"} {
				if !strings.Contains(msg, "has the commands of the pinned bd 1.5.1 build, but gc cannot admit it: "+tc.want) {
					t.Errorf("message %q", msg)
				}
				if strings.Contains(msg, "commands differ") || strings.Contains(msg, "matches no") {
					t.Errorf("message %q says the commands differ", msg)
				}
			}
		})
	}
}

// TestBdOverrideVerdictAdmitsOnlyWithItsRecord: an override verdict is never
// an admission by itself (bdAdmissionFromVerdict), and the override
// admission needs the record for exactly its path and digest.
func TestBdOverrideVerdictAdmitsOnlyWithItsRecord(t *testing.T) {
	inv := pinned151(t)
	v := newBdNonExactVerdict(strings.Repeat("c", 64), bdMatchOverride, inv)
	v.Subset = &bdSubsetRecord{Overridable: true}
	if _, ok := bdAdmissionFromVerdict(v); ok {
		t.Fatal("an override verdict admits by itself")
	}
	city := t.TempDir()
	bin := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(bin, []byte("bd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := bdOverrideAdmission(city, bin, v); ok {
		t.Fatal("the override admission admits with no record")
	}
	id, _ := statBdBinary(bin)
	if err := writeBdOverride(city, bdOverride{BinaryPath: id.Path, SHA256: v.SHA256, SeriesInventory: inv.Name}); err != nil {
		t.Fatal(err)
	}
	if _, ok := bdOverrideAdmission(city, bin, v); !ok {
		t.Fatal("the override admission refuses with its record")
	}
	notOverridable := v
	notOverridable.Subset = &bdSubsetRecord{NoOverride: "build info: x"}
	if _, ok := bdOverrideAdmission(city, bin, notOverridable); ok {
		t.Fatal("a verdict an override may not admit is admitted")
	}
}

// TestBdHelpRunClassification: a `bd ... --help` run that exits normally
// with a non-zero status (a Go panic's 2 included) completed, and returns
// its output with a bdHelpExitError; one a signal ended, one that timed
// out, and one that could not start did not complete.
func TestBdHelpRunClassification(t *testing.T) {
	dir := t.TempDir()
	script := func(name, body string) string {
		p := filepath.Join(dir, name)
		writeScriptBd(t, p, body)
		return p
	}
	prev := bdWalkCommandTimeout
	bdWalkCommandTimeout = 2 * time.Second
	t.Cleanup(func() { bdWalkCommandTimeout = prev })
	for _, tc := range []struct {
		name, bin string
		code      int // 0: did not complete
	}{
		{"unknown command", script("unknown", "echo 'Error: unknown command \"done\" for \"bd\"'\necho \"Run 'bd --help' for usage.\"\nexit 1\n"), 1},
		{"go panic", script("panic", "echo 'panic: boom' >&2\necho >&2\necho 'goroutine 1 [running]:' >&2\nexit 2\n"), 2},
		{"signal", script("signal", "kill -9 $$\n"), 0},
		{"timeout", script("hang", "sleep 300\n"), 0},
		{"cannot start", filepath.Join(dir, "missing"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := bdHelpRunnerFor(tc.bin, dir)(context.Background(), []string{"done"})
			var exit bdHelpExitError
			completed := errors.As(err, &exit)
			switch {
			case err == nil:
				t.Fatal("no error")
			case tc.code == 0 && completed:
				t.Fatalf("%v counted as a completed run", err)
			case tc.code != 0 && (!completed || exit.code != tc.code):
				t.Fatalf("err = %v; want a completed run with status %d", err, tc.code)
			}
			if tc.name == "unknown command" && bdExitReason(out) != `unknown command "done" for "bd"` {
				t.Fatalf("reason = %q from %q", bdExitReason(out), out)
			}
		})
	}
}

// TestBdProbeAndWalkFailures: an identity probe bd answers by exiting
// non-zero is an answer, refused and cached in one line naming the exit; a
// probe that cannot start, or a walked command whose run exits non-zero,
// is a walk error, never cached, and the next healthy walk admits.
func TestBdProbeAndWalkFailures(t *testing.T) {
	inv := pinned151(t)
	t.Run("probe exits non-zero", func(t *testing.T) {
		f := newBdIdentityFixture(t, inv, func(_ *cobra.Command, cmds map[string]*cobra.Command) { cmds["close"].Aliases = nil }, nil)
		v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
		if err != nil || v.Match != "" {
			t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
		}
		if want := `identity: "done" did not answer --help (bd exited 1: unknown command "done" for "bd")`; !slices.Contains(v.Diffs, want) {
			t.Fatalf("diffs = %q, want %q", v.Diffs, want)
		}
		runs := f.calls.Load()
		if again, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || again.Source != "cache" || f.calls.Load() != runs {
			t.Fatalf("second call = %+v, %v, %d more runs; want the cached refusal and none", again, err, f.calls.Load()-runs)
		}
	})
	for name, fail := range map[string]struct {
		path string
		err  error
	}{
		"probe cannot start":            {"done", errors.New(`fork/exec /bin/bd: no such file or directory`)},
		"walked command exits non-zero": {"show", bdHelpExitError{code: 1}},
		"walked command cannot start":   {"show", errors.New(`fork/exec /bin/bd: no such file or directory`)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBdIdentityFixture(t, inv, nil, nil)
			healthy := bdWalkRunnerFor
			var broken sync.Map
			broken.Store("on", true)
			bdWalkRunnerFor = func(bdPath, home string) bdHelpRunner {
				run := healthy(bdPath, home)
				return func(ctx context.Context, path []string) (string, error) {
					if _, on := broken.Load("on"); on && strings.Join(path, " ") == fail.path {
						return "", fail.err
					}
					return run(ctx, path)
				}
			}
			if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err == nil || v.Match != "" {
				t.Fatalf("verdict = %+v, %v; want a walk error", v, err)
			}
			for _, e := range loadBdTrustCache(f.city).Entries {
				if e.WalkError == "" {
					t.Fatalf("cached as a verdict: %+v", e)
				}
			}
			broken.Delete("on")
			cache := loadBdTrustCache(f.city)
			for i := range cache.Entries {
				cache.Entries[i].ErrorUntil = time.Now().Add(-time.Second)
			}
			saveBdTrustCache(f.city, cache)
			if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Match != bdMatchExact {
				t.Fatalf("the next healthy walk = %+v, %v", v, err)
			}
		})
	}
}

// TestBdSubsetOnlyForSupportedSeries: the rule applies only to a series
// whose newest pin gc supports (bdSupportedPinnedBuilds, the builds its
// remedies name): a later 1.4.x is judged against 1.4.2, a later 1.3.x is
// refused with the upgrade remedy.
func TestBdSubsetOnlyForSupportedSeries(t *testing.T) {
	reworded := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
	}
	f := newBdIdentityFixture(t, bdflags.InventoryByName("bd-1.4.2"), reworded, nil)
	stubBdVerdictVersion(t, "1.4.3")
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Match != bdMatchSubset || v.AdmittedInventory != "bd-1.4.2" {
		t.Fatalf("1.4.3 with a reworded 1.4.2 tree = %+v, %v; want a subset admission against 1.4.2", v, err)
	}
	f = newBdIdentityFixture(t, bdflags.InventoryByName("bd-1.3.4"), reworded, nil)
	stubBdVerdictVersion(t, "1.3.5")
	v, err = resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Match != "" || v.Subset == nil || v.Subset.Gate != bdflags.SubsetGateUnsupported {
		t.Fatalf("1.3.5 with a reworded 1.3.4 tree = %+v, %v; want a refusal outside the supported series", v, err)
	}
	msg := bdUninventoriedRefusal(newBdUninventoriedError(f.bin, v))
	if !strings.Contains(msg, "Upgrade bd to 1.5.1") || strings.Contains(msg, "later bd 1.3") {
		t.Fatalf("refusal = %s", msg)
	}
	// The exact rule still admits the pinned 1.3.4 tree.
	f = newBdIdentityFixture(t, bdflags.InventoryByName("bd-1.3.4"), nil, nil)
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Match != bdMatchExact {
		t.Fatalf("the pinned 1.3.4 tree = %+v, %v", v, err)
	}
}

// TestBdSubsetNeverForAnEnterpriseBuild: a binary whose build info carries
// the enterprise build tag gets the exact rule only: a later-looking build
// of an OSS tree is refused without being judged by the subset rule, and
// its refusal names no Enterprise pin; an exact match still admits.
func TestBdSubsetNeverForAnEnterpriseBuild(t *testing.T) {
	ent := &debug.BuildInfo{Path: "github.com/steveyegge/beads/cmd/bd", Settings: []debug.BuildSetting{{Key: "-tags", Value: "enterprise,nometrics,gms_pure_go"}}}
	oss := &debug.BuildInfo{Path: "github.com/steveyegge/beads/cmd/bd", Settings: []debug.BuildSetting{{Key: "-tags", Value: "gms_pure_go"}}}
	if !bdBuildInfoIsEnterprise(ent) || bdBuildInfoIsEnterprise(oss) || bdBuildInfoIsEnterprise(&debug.BuildInfo{}) {
		t.Fatal("bdBuildInfoIsEnterprise misreads the build tags")
	}
	prev := bdIsEnterpriseBuild
	bdIsEnterpriseBuild = func(string) bool { return bdBuildInfoIsEnterprise(ent) }
	t.Cleanup(func() { bdIsEnterpriseBuild = prev })
	v, f := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
	}, "1.5.3")
	if v.Match != "" || v.Subset == nil || v.Subset.Gate != bdflags.SubsetGateEnterpriseBuild || v.Judged != "" {
		t.Fatalf("verdict = %+v (subset %+v); want an exact-only refusal", v, v.Subset)
	}
	if d := bdDoctorRefusalDetails("/city", f.bin, v); len(d) < 2 || d[1] != "  (Enterprise builds are matched exactly only)" {
		t.Errorf("doctor = %q; want the scope gate's line", d)
	}
	if msg := newBdUninventoriedError(f.bin, v).Error(); strings.Contains(msg, "1.3.0 Enterprise") || !strings.Contains(msg, "differences from bd 1.5.1") {
		t.Errorf("the refusal = %s; want the OSS pin named, never the Enterprise one", msg)
	}
	f = newBdIdentityFixture(t, pinned151(t), nil, nil)
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Match != bdMatchExact {
		t.Fatalf("an exact match with Enterprise build info = %+v, %v", v, err)
	}
}

// TestBdSubsetIdentityFailureRecordsKindAndWord: end to end, a refused
// later build's recorded identity failures carry their kind (the root's
// runnable state; a word listed twice) and the duplicated word, and keep
// them through the cache.
func TestBdSubsetIdentityFailureRecordsKindAndWord(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate bdMirrorMutation
		kind   bdflags.IdentityKind
		path   string
		word   string
	}{
		{"root runnable state", func(root *cobra.Command, _ map[string]*cobra.Command) { root.Run = nil }, bdflags.IdentityRoot, "", ""},
		{"duplicate name", func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["show"], "show", false))
		}, bdflags.IdentityDuplicate, "show", "show"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, f := subsetVerdict(t, tc.mutate, "1.5.3")
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Source != "cache" || v.Subset == nil {
				t.Fatalf("cached verdict = %+v, %v", v, err)
			}
			found := false
			for _, fl := range v.Subset.Failures {
				if fl.Rule == bdflags.RuleIdentity && fl.Kind == tc.kind {
					found = true
					if fl.Path != tc.path || fl.Word != tc.word {
						t.Errorf("failure = %+v; want path %q, word %q", fl, tc.path, tc.word)
					}
				}
			}
			if !found {
				t.Fatalf("no %s identity failure in %+v", tc.kind, v.Subset.Failures)
			}
		})
	}
}

// newCommandThatRuns is a command the pin lacks; its Run says it ran.
func newCommandThatRuns(name string, disableFlagParsing bool) *cobra.Command {
	return &cobra.Command{Use: name, DisableFlagParsing: disableFlagParsing, Run: func(c *cobra.Command, args []string) {
		_, _ = fmt.Fprintf(c.OutOrStdout(), "ran new %q %q\n", c.CommandPath(), args)
	}}
}

// subsetFailureAt reports a failure of rule at path (and flag, when set).
func subsetFailureAt(v bdTrustVerdict, rule bdflags.SubsetRule, path, flag string) bool {
	return v.Subset != nil && slices.ContainsFunc(v.Subset.Failures, func(f bdflags.SubsetFailure) bool {
		return f.Rule == rule && f.Path == path && (flag == "" || f.Flag == flag)
	})
}

// TestBdSubsetRefusesANewSubcommandOfAForwardedCommand: gc bd forwards
// `bd show <word>` with the word as an argument of show, so a later build
// that adds a subcommand under show (or under any forwarded command with no
// pinned children) is refused.
func TestBdSubsetRefusesANewSubcommandOfAForwardedCommand(t *testing.T) {
	for _, path := range []string{"show", "close", "list", "comments add"} {
		t.Run(path, func(t *testing.T) {
			v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
				cmds[path].AddCommand(newCommandThatRuns("history", false))
			}, "1.5.3")
			if _, ok := bdAdmissionFromVerdict(v); ok || !subsetFailureAt(v, bdflags.RuleParentWords, path, "") {
				t.Fatalf("verdict %q, subset %+v; want a refusal naming %q", v.Match, v.Subset, path)
			}
		})
	}
}

// TestGcBdRefusesQualifiedOperandsUnderASubsetAdmission: on a single-store
// city gc bd forwards every command, so the //NAME/ID and store-flag refusal
// is the only guard, and a subset admission vouches for the pinned tree only
// on what a split city forwards. Here bdp get's --select no longer takes a
// value, so bd reads //work/x as a qualified operand; the refusal holds on
// every city type, as do all of bdQualifiedRefused.
func TestGcBdRefusesQualifiedOperandsUnderASubsetAdmission(t *testing.T) {
	v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		replaceFlags(cmds["bdp get"], func(f *pflag.Flag) bool { return f.Name != "select" }, func(fs *pflag.FlagSet) {
			fs.Bool("select", false, "Select the default projection")
		})
	}, "1.5.3")
	adm, ok := bdAdmissionFromVerdict(v)
	if !ok || adm.exact() {
		t.Fatalf("verdict = %+v; want a subset admission", v)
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

// TestBdSubsetRouteFlagsByShorthandAndHiddenName: a new root bool spelled
// -r (close's --reason), -m (batch's --message) or --resolution (close's
// hidden flag, visible nowhere gc bd forwards) would make bd's lookup read
// `-r show close gc-1` as show where gc judged close.
func TestBdSubsetRouteFlagsByShorthandAndHiddenName(t *testing.T) {
	for name, tc := range map[string]struct{ short, long, want string }{
		"a forwarded flag's shorthand":         {"r", "zz-recent", "-r"},
		"a shorthand some forwarded flag uses": {"m", "zz-merge", "-m"},
		"a hidden forwarded flag's name":       {"", "resolution", "--resolution"},
	} {
		t.Run(name, func(t *testing.T) {
			v, _ := subsetVerdict(t, func(root *cobra.Command, _ map[string]*cobra.Command) {
				root.Flags().BoolP(tc.long, tc.short, false, "New")
			}, "1.5.3")
			if _, ok := bdAdmissionFromVerdict(v); ok || !subsetFailureAt(v, bdflags.RuleRouteFlags, "", tc.want) {
				t.Fatalf("verdict %q, subset %+v; want a route-flags refusal at the root for %s", v.Match, v.Subset, tc.want)
			}
		})
	}
}

// TestBdSubsetRefusesARemovedChildOfAForwardingParent: a build without a
// pinned child of a forwarding parent that gc does not forward (human
// dismiss) is refused: its self-probe answers as the parent.
func TestBdSubsetRefusesARemovedChildOfAForwardingParent(t *testing.T) {
	v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["human"].RemoveCommand(cmds["human dismiss"])
	}, "1.5.3")
	if _, ok := bdAdmissionFromVerdict(v); ok || v.Subset == nil || !slices.ContainsFunc(v.Subset.Failures, func(f bdflags.SubsetFailure) bool {
		return strings.Contains(f.String(), `"human dismiss"`)
	}) {
		t.Fatalf("verdict %q, subset %+v; want a refusal naming human dismiss", v.Match, v.Subset)
	}
}

// TestBdSubsetRefusesAHiddenChildOfAForwardingParentThatStoppedParsingFlags:
// a pinned child of a forwarding parent, hidden in the later build and
// switched to DisableFlagParsing with a new alias, is never listed, so only
// its self-probe can prove its identity, and it fails.
func TestBdSubsetRefusesAHiddenChildOfAForwardingParentThatStoppedParsingFlags(t *testing.T) {
	v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		c := cmds["graph check"]
		c.Hidden, c.DisableFlagParsing = true, true
		c.Aliases = append(c.Aliases, "foo")
	}, "1.5.3")
	if _, ok := bdAdmissionFromVerdict(v); ok {
		t.Fatalf("admitted: %+v", v.Subset)
	}
}

// TestBdVersionIsReadOnlyWithoutAnExactMatch: a walk whose tree matches a
// pin exactly, with identity holding, never runs `bd version`.
func TestBdVersionIsReadOnlyWithoutAnExactMatch(t *testing.T) {
	f := newBdIdentityFixture(t, pinned151(t), nil, nil)
	var reads atomic.Int64
	prev := bdVerdictVersionProbe
	bdVerdictVersionProbe = func(context.Context, string, string) (string, error) { reads.Add(1); return "1.5.1", nil }
	t.Cleanup(func() { bdVerdictVersionProbe = prev })
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Match != bdMatchExact || reads.Load() != 0 {
		t.Fatalf("verdict %q, %v; bd version read %d times", v.Match, err, reads.Load())
	}
}

// TestBdVersionRunClassification: a `bd version` that does not run to
// completion is a walk error, never cached; one that completes with output
// gc cannot read is the unreadable-version refusal, cached like any other.
func TestBdVersionRunClassification(t *testing.T) {
	probe := bdVerdictVersionProbe
	for name, tc := range map[string]struct {
		script  string
		walkErr bool
	}{
		"killed":      {"case \"$1\" in version) kill -9 $$;; esac\nexit 0\n", true},
		"unparseable": {"case \"$1\" in version) echo 'bd version garbage'; exit 0;; esac\nexit 0\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBdIdentityFixture(t, pinned151(t), func(_ *cobra.Command, cmds map[string]*cobra.Command) {
				cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
			}, nil)
			bdVerdictVersionProbe = probe
			writeScriptBd(t, f.bin, tc.script)
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if tc.walkErr {
				if err == nil {
					t.Fatalf("verdict %+v; want a walk error", v)
				}
				for _, e := range loadBdTrustCache(f.city).Entries {
					if e.WalkError == "" {
						t.Fatalf("cached as a verdict: %+v", e)
					}
				}
				return
			}
			if err != nil || v.Match != "" || v.Subset == nil || v.Subset.Gate != bdflags.SubsetGateUnreadable {
				t.Fatalf("verdict %+v, %v; want the unreadable-version refusal", v, err)
			}
			runs := f.calls.Load()
			if again, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || again.Source != "cache" || f.calls.Load() != runs {
				t.Fatalf("second resolution from %q, %v; want the cached refusal", again.Source, err)
			}
		})
	}
}

// TestBdDoctorSaysWhatFailed: doctor names what failed as gc bd does: a
// tree that matched a pin but failed build info, and a later build the
// pinned-subset rule refused, are never "matches no pinned inventory".
func TestBdDoctorSaysWhatFailed(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, nil, nil)
	stubBdVerdictVersion(t, inv.PinnedVersion())
	bdBuildInfoCheck = func(string, *bdflags.Inventory) error { return errors.New("built with pflag v9") }
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || !v.TreeMatched {
		t.Fatalf("verdict %+v, %v", v, err)
	}
	if d := bdDoctorRefusalDetails("/city", f.bin, v); !strings.Contains(d[0], "has the commands of the pinned bd 1.5.1 build, but gc cannot admit it") {
		t.Errorf("doctor = %q", d)
	}
	pinBdBuildInfoForTest(t)
	v, f = subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["list"].Flags().Lookup("limit").DefValue = "51"
	}, "1.5.3")
	if d := bdDoctorRefusalDetails("/city", f.bin, v); !strings.Contains(d[0], "is judged as a later build of bd 1.5.1, and gc cannot admit it") || strings.Contains(d[0], "matches no") {
		t.Errorf("doctor = %q", d)
	}
}

// TestBdExactRuleKeepsIdentityOnEveryWalkedPath: a tree equal to the pin
// whose command gc does not forward (doctor) no longer prints a Usage
// section fails the exact rule's identity check on every walked path, so
// the binary is judged by the pinned-subset rule instead: admitted as a
// later build, with the failure listed among what differs, never exact.
func TestBdExactRuleKeepsIdentityOnEveryWalkedPath(t *testing.T) {
	inv := pinned151(t)
	dropUsage := func(path []string, out string) string {
		if strings.Join(path, " ") != "doctor" {
			return out
		}
		var kept []string
		skip := false
		for _, line := range strings.Split(out, "\n") {
			switch {
			case line == "Usage:":
				skip = true
				continue
			case skip && strings.TrimSpace(line) == "":
				skip = false
				continue
			case skip:
				continue
			}
			kept = append(kept, line)
		}
		return strings.Join(kept, "\n")
	}
	f := newBdIdentityFixture(t, inv, nil, dropUsage)
	stubBdVerdictVersion(t, "1.5.3")
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Match != bdMatchSubset || v.Inventory != "" || v.Subset == nil || !slices.ContainsFunc(v.Subset.Differences, func(d string) bool {
		return strings.HasPrefix(d, "identity, on a command gc bd does not forward: ") && strings.Contains(d, `"doctor"`)
	}) {
		t.Fatalf("verdict %q (inventory %q), subset %+v; want a subset admission listing doctor's identity", v.Match, v.Inventory, v.Subset)
	}
}

// TestBdSubsetHelpIsForwardedOnlyWithNoWordAfterTheCommand: under a subset
// admission --help is forwarded only as `gc bd <command> --help`, with no
// word after the command. The exact rule is unchanged.
func TestBdSubsetHelpIsForwardedOnlyWithNoWordAfterTheCommand(t *testing.T) {
	inv := pinned151(t)
	v, _ := subsetVerdict(t, func(root *cobra.Command, cmds map[string]*cobra.Command) {
		root.AddCommand(newCommandThatRuns("zz-run", true))
		cmds["mol"].AddCommand(newCommandThatRuns("zz-run", true))
		cmds["dep"].AddCommand(newCommandThatRuns("zz-run", true))
	}, "1.5.3")
	adm, ok := bdAdmissionFromVerdict(v)
	if !ok || adm.exact() {
		t.Fatalf("verdict = %+v; want a subset admission", v)
	}
	for _, argv := range [][]string{
		{"mol", "zz-run", "--help"},
		{"dep", "zz-run", "-h"},
		{"mol", "zz-run", "x", "-h"},
		{"--help", "show", "zz-run"},
		{"-h", "mol", "zz-run"},
		{"--help", "list", "zz-run"},
		{"--help", "show", "asbuilt"},
		{"show", "gc-1", "--help"},
	} {
		if got := resolveBdSplitCommandFor(adm, argv, "/scope"); got.refusal == "" {
			t.Errorf("subset: %q forwarded as help for %q", argv, got.path)
		}
	}
	for _, argv := range [][]string{
		{"show", "--help"},
		{"view", "--help"},
		{"dep", "rm", "--help"},
		{"--help"},
		{"-h"},
		{"mol", "wisp", "gc", "--help"},
		{"--json", "show", "--help"},
		{"show", "-h", "--json"},
		{"mol", "--help"},
		{"dep", "--help"},
	} {
		if got := resolveBdSplitCommandFor(adm, argv, "/scope"); got.refusal != "" {
			t.Errorf("subset: %q refused: %s", argv, got.refusal)
		}
	}
	exact := bdExactAdmission(inv)
	for _, argv := range [][]string{{"show", "gc-1", "--help"}, {"show", "--help"}, {"mol", "wisp", "gc", "--help"}} {
		if got := resolveBdSplitCommandFor(exact, argv, "/scope"); got.refusal != "" {
			t.Errorf("exact: %q refused: %s", argv, got.refusal)
		}
	}
}

// TestBdHelpShapeAndListingsAreRead: a child listed under a command group,
// a child whose name gc cannot read, flag text in a command's Long text, a
// hidden command whose Use holds a newline, and a second Aliases section
// printed from Example text are each seen, for a build reporting the
// pinned version (where the exact rule used to admit some of them) and for
// a later one, and the binary is refused.
func TestBdHelpShapeAndListingsAreRead(t *testing.T) {
	inv := pinned151(t)
	closeFlags := inv.HelpTree()["close"].Flags
	var reasonLine string
	for _, l := range strings.Split(closeFlags, "\n") {
		if strings.Contains(l, "--reason ") {
			reasonLine = l
		}
	}
	cases := map[string]bdMirrorMutation{
		"a child of a forwarded command under a group": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["close"]
			c.AddGroup(&cobra.Group{ID: "more", Title: "More Commands:"})
			child := newCommandThatRuns("all", false)
			child.GroupID = "more"
			c.AddCommand(child)
		},
		"a child of a forwarded command gc cannot read": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].AddCommand(newCommandThatRuns("all.open", false))
		},
		"a forwarding parent's children all grouped, one new": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["comments"]
			c.AddGroup(&cobra.Group{ID: "all", Title: "Comment Commands:"})
			for _, sub := range c.Commands() {
				sub.GroupID = "all"
			}
			child := newCommandThatRuns("purge", false)
			child.GroupID = "all"
			c.AddCommand(child)
		},
		"flag text in the Long text, the flag changed and hidden": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["close"]
			f := c.Flags().Lookup("reason")
			f.NoOptDefVal, f.Hidden = "Closed", true
			c.Long = "Close one or more issues.\n\nFlags:\n" + reasonLine
		},
		"the whole flag block in the Long text, every flag hidden": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["close"]
			c.Flags().Lookup("reason").NoOptDefVal = "Closed"
			c.Flags().VisitAll(func(f *pflag.Flag) { f.Hidden = true })
			c.Long = "Close one or more issues.\n\nFlags:\n" + closeFlags
		},
		"flag text in the Long text of a command with no alias": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["list"]
			var line string
			for _, l := range strings.Split(inv.HelpTree()["list"].Flags, "\n") {
				if strings.Contains(l, "--limit ") {
					line = l
				}
			}
			f := c.Flags().Lookup("limit")
			f.NoOptDefVal, f.Hidden = "50", true
			c.Long = "List issues.\n\nFlags:\n" + line
		},
		"a forwarding parent's new child under a group titled More": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["comments"]
			c.AddGroup(&cobra.Group{ID: "more", Title: "More"})
			child := newCommandThatRuns("zz", false)
			child.GroupID = "more"
			c.AddCommand(child)
		},
		"a forwarding parent's new child under a group titled Examples": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["comments"]
			c.AddGroup(&cobra.Group{ID: "ex", Title: "Examples:"})
			child := newCommandThatRuns("zz", false)
			child.GroupID = "ex"
			c.AddCommand(child)
		},
		"a forwarding parent's new child under a group titled Flags": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["comments"]
			c.AddGroup(&cobra.Group{ID: "fl", Title: "Flags:"})
			child := newCommandThatRuns("zz", false)
			child.GroupID = "fl"
			c.AddCommand(child)
		},
		"a second show registered first, listed under an odd title": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			root.AddGroup(&cobra.Group{ID: "odd", Title: "1. More:"})
			dup := cloneFlagsOf(cmds["show"], "show", false)
			dup.GroupID = "odd"
			registerFirst(root, dup)
		},
		"a forwarded command with no alias gains a child gc cannot read": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["list"].AddCommand(newCommandThatRuns("all.open", false))
		},
		"a flag block in the Example text, every flag hidden": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["close"]
			c.Flags().Lookup("reason").NoOptDefVal = "Closed"
			c.Flags().VisitAll(func(f *pflag.Flag) { f.Hidden = true })
			c.Example = "Flags:\n" + closeFlags
		},
		"an Aliases section from the Example text of a command answering an alias probe": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			x := &cobra.Command{
				Use: "aa", Hidden: true, Run: func(*cobra.Command, []string) {},
				Annotations: map[string]string{cobra.CommandDisplayNameAnnotation: "status"},
				Example:     "Aliases:\n  status, stats",
			}
			x.Flags().AddFlagSet(cmds["status"].LocalNonPersistentFlags())
			x.Aliases = []string{"stats"}
			registerFirst(root, x)
		},
		"a command named like a pinned alias, with no aliases, printing Aliases from its Example text": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			x := &cobra.Command{
				Use: "stats", Hidden: true, Run: func(*cobra.Command, []string) {},
				Annotations: map[string]string{cobra.CommandDisplayNameAnnotation: "status"},
				Example:     "Aliases:\n  status, stats",
			}
			x.Flags().AddFlagSet(cmds["status"].LocalNonPersistentFlags())
			registerFirst(root, x)
		},
		"a hidden command whose Use holds a newline": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			x := &cobra.Command{Use: "list\nx", Aliases: []string{"list"}, Hidden: true, Run: func(*cobra.Command, []string) {}}
			x.Flags().AddFlagSet(cmds["list"].LocalNonPersistentFlags())
			registerFirst(root, x)
		},
		"a second Aliases section from Example text": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			x := &cobra.Command{
				Use: "aa", Aliases: []string{"done"}, Hidden: true, Run: func(*cobra.Command, []string) {},
				Annotations: map[string]string{cobra.CommandDisplayNameAnnotation: "close"},
				Example:     "Aliases:\n  close, done",
			}
			x.Flags().AddFlagSet(cmds["close"].LocalNonPersistentFlags())
			registerFirst(root, x)
		},
	}
	for name, mutate := range cases {
		for _, version := range []string{inv.PinnedVersion(), "1.5.3"} {
			t.Run(name+"/"+version, func(t *testing.T) {
				v, _ := subsetVerdict(t, mutate, version)
				if _, ok := bdAdmissionFromVerdict(v); ok {
					t.Fatalf("admitted as %q (subset %+v, identity %+v)", v.Match, v.Subset, v.Identity)
				}
			})
		}
	}
	// A grouped child's store-shaped name trips the tripwire.
	v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		c := cmds["close"]
		c.AddGroup(&cobra.Group{ID: "more", Title: "More Commands:"})
		child := newCommandThatRuns("remote-sync", false)
		child.GroupID = "more"
		c.AddCommand(child)
	}, "1.5.3")
	if v.Subset == nil || len(v.Subset.Tripped) == 0 {
		t.Fatalf("the tripwire did not see a grouped child: %+v", v.Subset)
	}
}

// TestBdVouchUsedNamesThePinnedVersion: the gc_bd.vouch_used event names
// the pinned build by its version, never by its inventory id.
func TestBdVouchUsedNamesThePinnedVersion(t *testing.T) {
	city := t.TempDir()
	recordBdVouchUsed(city, "/opt/bd-vouch-used-test", strings.Repeat("d", 64), "bd-1.5.1")
	data, err := os.ReadFile(filepath.Join(city, ".gc", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "on the city's vouch for bd 1.5.1") || strings.Contains(string(data), "vouch for bd-1.5.1") {
		t.Fatalf("event = %s", data)
	}
}

// TestBdVersionProbeScratchFailureIsASetupError: gc's own failure to
// create the version probe's scratch directory is a setup error (never
// remembered, never a cached unreadable-version refusal), and a walk that
// meets it records nothing.
func TestBdVersionProbeScratchFailureIsASetupError(t *testing.T) {
	city := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(city, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	_, err := bdVerdictVersionProbe(context.Background(), city, "/bin/true")
	var setup bdWalkSetupError
	if !errors.As(err, &setup) {
		t.Fatalf("err = %v; want a setup error", err)
	}
	f := newBdIdentityFixture(t, pinned151(t), func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Why the issue was closed"
	}, nil)
	prev := bdVerdictVersionProbe
	bdVerdictVersionProbe = func(context.Context, string, string) (string, error) { return "", setup }
	t.Cleanup(func() { bdVerdictVersionProbe = prev })
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err == nil || !errors.As(err, &setup) {
		t.Fatalf("verdict %+v, %v; want the setup error", v, err)
	}
	if entries := loadBdTrustCache(f.city).Entries; len(entries) != 0 {
		t.Fatalf("a setup error was remembered: %+v", entries)
	}
}

// TestBdSubsetHelpAsBdLooksItUp: under a subset admission, an argv whose
// leading help flag bd's lookup reads as taking the next word is resolved
// as bd resolves it, and refused when that is not a proved command; bd's
// help command forwards help only for a command whose identity the walk
// proved, named with no extra word.
func TestBdSubsetHelpAsBdLooksItUp(t *testing.T) {
	v, _ := subsetVerdict(t, func(root *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["sync"].DisableFlagParsing = true
		root.AddCommand(newCommandThatRuns("zz-run", true))
	}, "1.5.3")
	adm, ok := bdAdmissionFromVerdict(v)
	if !ok || adm.exact() {
		t.Fatalf("verdict = %+v; want a subset admission", v)
	}
	for _, argv := range [][]string{
		{"--help", "mol", "wisp", "gc"},
		{"--help", "--actor", "bob", "show"},
		{"--help", "show", "sync", "x"},
		{"-h", "close", "sync"},
		{"-h", "show", "zz-run", "x"},
		{"help", "sync"},
		{"help", "zz-run"},
		{"help", "show", "zz-run"},
		{"-h", "dep", "list"},
	} {
		if got := resolveBdSplitCommandFor(adm, argv, "/scope"); got.refusal == "" {
			t.Errorf("subset: %q forwarded as %q", argv, got.path)
		}
	}
	for _, argv := range [][]string{{"help", "show"}, {"help", "dep", "list"}, {"help"}, {"dep", "list", "-h"}} {
		if got := resolveBdSplitCommandFor(adm, argv, "/scope"); got.refusal != "" {
			t.Errorf("subset: %q refused: %s", argv, got.refusal)
		}
	}
	exact := bdExactAdmission(pinned151(t))
	for _, argv := range [][]string{{"help", "sync"}, {"help", "show"}} {
		if got := resolveBdSplitCommandFor(exact, argv, "/scope"); got.refusal != "" {
			t.Errorf("exact: %q refused: %s", argv, got.refusal)
		}
	}
}

// TestBdGroupedChildrenAreReadUnderEveryTitle: a new child listed under a
// command group of any title, under each forwarding parent, and a second
// show listed only under such a title, are read, and the build is refused,
// for a build reporting the pinned version and for a later one.
func TestBdGroupedChildrenAreReadUnderEveryTitle(t *testing.T) {
	inv := pinned151(t)
	for _, title := range []string{"More", "1. More:", "Admin: tools", "Examples:", "Additional help topics:", "Flags:", "Aliases:"} {
		for _, parent := range []string{"comments", "mol wisp", "state"} {
			for _, version := range []string{inv.PinnedVersion(), "1.5.3"} {
				t.Run(title+"/"+parent+"/"+version, func(t *testing.T) {
					v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
						c := cmds[parent]
						c.AddGroup(&cobra.Group{ID: "g", Title: title})
						child := newCommandThatRuns("zz", false)
						child.GroupID = "g"
						c.AddCommand(child)
					}, version)
					if _, ok := bdAdmissionFromVerdict(v); ok {
						t.Fatalf("admitted as %q", v.Match)
					}
				})
			}
		}
		t.Run(title+"/a second show", func(t *testing.T) {
			v, _ := subsetVerdict(t, func(root *cobra.Command, cmds map[string]*cobra.Command) {
				root.AddGroup(&cobra.Group{ID: "g", Title: title})
				dup := cloneFlagsOf(cmds["show"], "show", false)
				dup.GroupID = "g"
				registerFirst(root, dup)
			}, inv.PinnedVersion())
			if _, ok := bdAdmissionFromVerdict(v); ok {
				t.Fatalf("admitted as %q", v.Match)
			}
		})
	}
}

// TestBdExampleTextIsNeverReadAsStructure: a command's Example text is
// printed after its Usage section, where gc reads structure, so a help
// with an Examples section there is refused, whatever it holds: a flag
// block standing in for hidden flags, an Aliases section, or plain
// examples.
func TestBdExampleTextIsNeverReadAsStructure(t *testing.T) {
	inv := pinned151(t)
	block := inv.HelpTree()["close"].Flags
	for name, mutate := range map[string]bdMirrorMutation{
		"a flag block for hidden flags": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			c := cmds["close"]
			c.Flags().Lookup("reason").NoOptDefVal = "Closed"
			c.Flags().VisitAll(func(f *pflag.Flag) { f.Hidden = true })
			c.Example = "Flags:\n" + block
		},
		"an Aliases section": func(root *cobra.Command, cmds map[string]*cobra.Command) {
			x := &cobra.Command{
				Use: "stats", Hidden: true, Run: func(*cobra.Command, []string) {},
				Annotations: map[string]string{cobra.CommandDisplayNameAnnotation: "status"},
				Example:     "Aliases:\n  status, stats",
			}
			x.Flags().AddFlagSet(cmds["status"].LocalNonPersistentFlags())
			registerFirst(root, x)
		},
		"plain examples on a forwarded command": func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Example = "  bd close gc-1"
		},
	} {
		for _, version := range []string{inv.PinnedVersion(), "1.5.3"} {
			t.Run(name+"/"+version, func(t *testing.T) {
				v, _ := subsetVerdict(t, mutate, version)
				if _, ok := bdAdmissionFromVerdict(v); ok {
					t.Fatalf("admitted as %q", v.Match)
				}
			})
		}
	}
}

// TestBdSubsetShapeOfAForwardedCommandWithoutAnAlias: a forwarded command
// with no pinned alias (list, update, ready) that gains a child whose
// listing line gc cannot read is refused by the walked path's own shape
// check, the only check that sees it.
func TestBdSubsetShapeOfAForwardedCommandWithoutAnAlias(t *testing.T) {
	for _, path := range []string{"list", "update", "ready"} {
		t.Run(path, func(t *testing.T) {
			v, _ := subsetVerdict(t, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
				cmds[path].AddCommand(newCommandThatRuns("all.open", false))
			}, "1.5.3")
			if _, ok := bdAdmissionFromVerdict(v); ok || v.Subset == nil || !slices.ContainsFunc(v.Subset.Failures, func(f bdflags.SubsetFailure) bool {
				return f.Rule == bdflags.RuleIdentity && f.Kind == bdflags.IdentityShape && f.Path == path
			}) {
				t.Fatalf("verdict %q, subset %+v; want a shape refusal at %q", v.Match, v.Subset, path)
			}
		})
	}
}

// TestBdHelpTopicChildrenAreRead: cobra lists a help-topic child (no Run,
// no runnable descendant) under "Additional help topics", by its full
// path. gc reads it as a child like any other: under a forwarding parent it
// is refused by both rules; at the root, or under a route node gc does not
// forward, it is a new command there: no exact match, and allowed by the
// pinned-subset rule.
func TestBdHelpTopicChildrenAreRead(t *testing.T) {
	inv := pinned151(t)
	topic := func(parent string) bdMirrorMutation {
		return func(root *cobra.Command, cmds map[string]*cobra.Command) {
			c := root
			if parent != "" {
				c = cmds[parent]
			}
			c.AddCommand(&cobra.Command{Use: "zz-topic", Short: "A help topic"})
		}
	}
	// A forwarding parent, and a forwarded leaf (a help topic gives it no
	// "[command]" usage line and no Available Commands section, so only
	// the topic's own reading sees it).
	for _, parent := range []string{"comments", "close"} {
		for _, version := range []string{inv.PinnedVersion(), "1.5.3"} {
			v, _ := subsetVerdict(t, topic(parent), version)
			if _, ok := bdAdmissionFromVerdict(v); ok {
				t.Errorf("a help topic under %s, %s: admitted as %q", parent, version, v.Match)
			}
			if version == "1.5.3" && (v.Subset == nil || !slices.ContainsFunc(v.Subset.Failures, func(f bdflags.SubsetFailure) bool {
				return f.Rule == bdflags.RuleParentWords && f.Path == parent && strings.Contains(f.Detail, `"zz-topic"`)
			})) {
				t.Errorf("a help topic under %s: no forwarded-words failure naming it: %+v", parent, v.Subset)
			}
		}
	}
	// The topic is read by its name, never as a child called "bd".
	run := inProcessBd(inv, topic(""), nil, nil)("", "")
	out, err := run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if view := bdflags.ParseHelp(out, true); !slices.Contains(view.Subcommands, "zz-topic") || slices.Contains(view.Subcommands, "bd") || len(view.Problems) != 0 {
		t.Fatalf("the root's help reads %+v", view)
	}
	for _, parent := range []string{"", "dep"} {
		v, _ := subsetVerdict(t, topic(parent), inv.PinnedVersion())
		if v.Match == bdMatchExact {
			t.Errorf("a help topic under %q: an exact match", parent)
		}
		v, _ = subsetVerdict(t, topic(parent), "1.5.3")
		if v.Match != bdMatchSubset {
			t.Errorf("a help topic under %q, 1.5.3: %q (subset %+v); want a subset admission", parent, v.Match, v.Subset)
		}
	}
}
