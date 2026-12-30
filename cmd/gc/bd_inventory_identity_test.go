//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// The in-process fake bd: the walk's runner runs cobra's
// ExecuteC on a mirror of a pinned inventory's cobra tree, optionally
// mutated, so routing, help and usage are cobra's own, as bd's are.

// bdMirrorMutation changes a freshly built mirror before it runs; cmds maps
// each command path to its command.
type bdMirrorMutation func(root *cobra.Command, cmds map[string]*cobra.Command)

// inProcessBd is a bdWalkRunnerFor replacement serving inv's mirror, mutated.
// Every runnable command's Run prints "ran <path> <args>", so a command that
// stopped parsing flags (and so runs on --help) shows it. post, when set,
// rewrites one output (path is the argv before --help). calls counts runs.
func inProcessBd(inv *bdflags.Inventory, mutate bdMirrorMutation, post func(path []string, out string) string, calls *atomic.Int64) func(string, string) bdHelpRunner {
	return func(string, string) bdHelpRunner {
		return func(_ context.Context, path []string) (string, error) {
			if calls != nil {
				calls.Add(1)
			}
			_, out, err := inProcessBdExec(inv, mutate, append(append([]string(nil), path...), "--help"))
			if err != nil {
				// bd prints cobra's error and exits 1: a completed run.
				out += fmt.Sprintf("Error: %v\n", err)
			}
			if post != nil {
				out = post(path, out)
			}
			if err != nil {
				return out, bdHelpExitError{code: 1}
			}
			return out, nil
		}
	}
}

// inProcessBdExec runs cobra's ExecuteC on a fresh mirror of inv, mutated,
// with argv, and returns the path of the command that answered (ran, or
// printed its help), its output and ExecuteC's error. The mirror has no
// default help flags, as bd's tree has none before it runs: ExecuteC adds
// one to the command its lookup found.
func inProcessBdExec(inv *bdflags.Inventory, mutate bdMirrorMutation, argv []string) (string, string, error) {
	root, byCmd := inv.BuildMirror()
	cmds := map[string]*cobra.Command{}
	for c, p := range byCmd {
		cmds[p] = c
		if c.Runnable() {
			p := p
			c.Run = func(c *cobra.Command, args []string) { _, _ = fmt.Fprintf(c.OutOrStdout(), "ran %q %q\n", p, args) }
		}
	}
	// bd's help child is the root's help command, as cobra's
	// InitDefaultHelpCmd makes it in bd; without this ExecuteC adds a
	// second "help".
	if h := cmds["help"]; h != nil {
		root.SetHelpCommand(h)
	}
	if mutate != nil {
		mutate(root, cmds)
	}
	var b bytes.Buffer
	root.SetOut(&b)
	root.SetErr(&b)
	root.SetArgs(argv)
	answered, err := root.ExecuteC()
	path := ""
	if answered != nil {
		path = byCmd[answered]
	}
	return path, b.String(), err
}

// registerFirst adds c under parent ahead of every existing child: cobra's
// findNext takes the first command, in registration order, whose name or
// alias matches.
func registerFirst(parent, c *cobra.Command) {
	subs := slices.Clone(parent.Commands())
	parent.RemoveCommand(subs...)
	parent.AddCommand(c)
	parent.AddCommand(subs...)
}

// cloneFlagsOf is a hidden command named name with alias, carrying from's
// local flags, so its help differs from from's only in name and aliases.
func cloneFlagsOf(from *cobra.Command, name string, hidden bool, aliases ...string) *cobra.Command {
	c := &cobra.Command{Use: name, Aliases: aliases, Hidden: hidden, Run: func(c *cobra.Command, args []string) { _, _ = fmt.Fprintf(c.OutOrStdout(), "ran %q %q\n", name, args) }}
	c.Flags().AddFlagSet(from.LocalNonPersistentFlags())
	return c
}

// bdIdentityFixture is a city dir, a stand-in binary file (the in-process
// fake answers for it) and the fake's call counter.
type bdIdentityFixture struct {
	city, bin string
	calls     *atomic.Int64
}

func newBdIdentityFixture(t *testing.T, inv *bdflags.Inventory, mutate bdMirrorMutation, post func([]string, string) string) bdIdentityFixture {
	t.Helper()
	pinBdBuildInfoForTest(t)
	stubBdVerdictVersion(t, "1.5.3")
	f := bdIdentityFixture{city: t.TempDir(), calls: &atomic.Int64{}}
	f.bin = filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(f.bin, []byte("in-process fake bd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	prev := bdWalkRunnerFor
	bdWalkRunnerFor = inProcessBd(inv, mutate, post, f.calls)
	t.Cleanup(func() { bdWalkRunnerFor = prev })
	return f
}

// fullFakeWalk walks the fake's whole visible tree (no early stop) and runs
// inv's identity probes on it, then checks identity: what the walk would
// conclude if the tree matched.
func fullFakeWalk(t *testing.T, inv *bdflags.Inventory, mutate bdMirrorMutation) bdflags.IdentityResult {
	t.Helper()
	run := inProcessBd(inv, mutate, nil, nil)("", "")
	tree, err := bdflags.WalkHelp(func(path []string) (string, error) { return run(context.Background(), path) }, bdflags.SkipUnpinnedOrUnparsed, 8)
	if err != nil {
		t.Fatal(err)
	}
	identity, probes := bdSplitIdentitySets(inv, tree)
	answers := map[string]bdflags.ProbeAnswer{}
	for _, p := range probes {
		out, err := run(context.Background(), strings.Fields(p.Path))
		answers[p.Path] = bdflags.ProbeAnswer{View: bdflags.ParseHelp(out, false), Err: err}
	}
	return bdflags.CheckIdentity(inv, tree, identity, probes, answers)
}

func identityFailuresText(r bdflags.IdentityResult) string {
	var out []string
	for _, f := range r.Failures {
		out = append(out, f.String())
	}
	return strings.Join(out, "\n")
}

// pinned151 is the pinned 1.5.1 inventory gc 1.6 links (bd-1.5.1.json).
func pinned151(t *testing.T) *bdflags.Inventory {
	t.Helper()
	inv := bdflags.InventoryByName("bd-1.5.1")
	if inv == nil || inv.Version != "1.5.1" {
		t.Fatalf("bd-1.5.1 inventory = %+v; want the 1.5.1 dump", inv)
	}
	return inv
}

// TestBdTrustAliasProbeSetIsPinned pins 1.5.1's alias probes: every pinned
// alias of every command on a route to an allowlisted path, spelled under its
// canonical parent. The walk runs exactly these beyond the tree itself.
func TestBdTrustAliasProbeSetIsPinned(t *testing.T) {
	inv := pinned151(t)
	_, probes := bdSplitIdentitySets(inv, inv.HelpTree())
	var got []string
	for _, p := range probes {
		got = append(got, p.Path+" -> "+p.Canonical)
	}
	want := []string{
		"backup add -> backup init",
		"dep rm -> dep remove",
		"done -> close",
		"hb -> heartbeat",
		"new -> create",
		"protomolecule -> mol",
		"stats -> status",
		"view -> show",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("1.5.1 identity probes = %q, want %q", got, want)
	}
	required, parents := inv.RouteSets(bdSplitAllowlistPaths())
	if len(required) != 103 || !slices.Equal(parents, []string{"comments", "graph", "human", "mol wisp", "state"}) {
		t.Fatalf("1.5.1 R has %d paths (want 103), F = %v", len(required), parents)
	}
	identity := inv.IdentitySet(required, parents)
	for _, p := range []string{"graph check", "human dismiss", "human list", "human respond", "human stats", "mol wisp list"} {
		if !slices.Contains(identity, p) {
			t.Errorf("the identity set lacks %q, a pinned child of a forwarding parent", p)
		}
	}
}

// TestBdTrustExactFixturesPassIdentity: every pinned inventory's own tree,
// served by the in-process fake, matches exactly with identity holding, and
// the verdict records it.
func TestBdTrustExactFixturesPassIdentity(t *testing.T) {
	for _, inv := range bdflags.Inventories() {
		t.Run(inv.Name, func(t *testing.T) {
			f := newBdIdentityFixture(t, inv, nil, nil)
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Inventory != inv.Name || v.Match != bdMatchExact || v.AdmittedInventory != inv.Name || v.Policy != bdTrustPolicy(inv) {
				t.Fatalf("verdict = %+v, %v; want an exact %s match", v, err, inv.Name)
			}
			if v.Identity == nil || len(v.Identity.Failures) != 0 || !v.Identity.RootUsageOK || v.Identity.Paths < 100 || v.Identity.Probes == 0 {
				t.Fatalf("identity record = %+v", v.Identity)
			}
		})
	}
}

// TestBdTrustRootAliasCaptureFailsIdentity: a new root
// command aa with alias show, registered before show, answers `bd show`.
// Visible, it changes the root's listing; hidden, it still answers as
// "bd aa". Either way the binary is refused, and identity names the capture.
func TestBdTrustRootAliasCaptureFailsIdentity(t *testing.T) {
	inv := pinned151(t)
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprintf("hidden=%v", hidden), func(t *testing.T) {
			capture := func(root *cobra.Command, cmds map[string]*cobra.Command) {
				registerFirst(root, cloneFlagsOf(cmds["show"], "aa", hidden, "show"))
			}
			res := fullFakeWalk(t, inv, capture)
			if !strings.Contains(identityFailuresText(res), `"show" answers as "bd aa [flags]", not "bd show"`) {
				t.Fatalf("identity failures:\n%s", identityFailuresText(res))
			}
			f := newBdIdentityFixture(t, inv, capture, nil)
			if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Inventory != "" || v.Match != "" {
				t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
			}
		})
	}
}

// TestBdTrustHiddenAliasCaptureHardensTheExactRule: a hidden root command
// with alias done, registered first, leaves every walked help byte-identical
// (the tree matches 1.5.1 exactly), but `bd done` now runs it. Only the alias
// probe sees that, and today's exact rule now refuses the binary.
func TestBdTrustHiddenAliasCaptureHardensTheExactRule(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, func(root *cobra.Command, cmds map[string]*cobra.Command) {
		registerFirst(root, cloneFlagsOf(cmds["close"], "aa", true, "done"))
	}, nil)
	w, err := walkBdHelpTree(f.city, f.bin)
	if err != nil || w.inv != inv {
		t.Fatalf("walk matched %v (%v); the visible tree should still match 1.5.1 exactly", w.inv, err)
	}
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" || v.Match != "" {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	if want := `identity: "done" answers as "bd aa [flags]", not "bd close"`; !slices.Contains(v.Diffs, want) {
		t.Fatalf("diffs = %q, want %q", v.Diffs, want)
	}
	// The refusal has the shape of every refusal: the matched build as the
	// closest, the reported version, the count, the policy of the build it
	// was judged against, and a message naming versions, never inventory
	// ids.
	if v.Closest != inv.Name || v.Version != "1.5.3" || v.DiffCount != len(v.Diffs) || v.Judged != inv.Name || v.Policy != bdTrustPolicy(inv) {
		t.Fatalf("refusal = %+v", v)
	}
	msg := newBdUninventoriedError(f.bin, v).Error()
	if !v.TreeMatched {
		t.Fatalf("refusal = %+v; the tree matched", v)
	}
	for _, want := range []string{"bd 1.5.3 at " + f.bin, "has the commands of the pinned bd 1.5.1 build, but gc cannot admit it: identity: \"done\""} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "bd-1.5.1") {
		t.Errorf("refusal %q names an inventory id", msg)
	}
}

// TestBdTrustRefusalsAreCachedUnderThePolicy: every refusal carries the
// policy, so a refused binary is answered from the cache on the next call
// instead of being walked again (seconds on a real bd) — for an identity
// failure, a tree the pinned-subset rule refuses, a tree no rule applies
// to (a series gc pins no build of), and a build-info failure. A refusal
// judged against a pinned build carries that build's policy, any other
// the policy of no build.
func TestBdTrustRefusalsAreCachedUnderThePolicy(t *testing.T) {
	inv := pinned151(t)
	for _, tc := range []struct {
		name    string
		mutate  bdMirrorMutation
		version string
		judged  *bdflags.Inventory
	}{
		{"identity", func(root *cobra.Command, cmds map[string]*cobra.Command) {
			registerFirst(root, cloneFlagsOf(cmds["close"], "aa", true, "done"))
		}, "1.5.3", inv},
		{"subset", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Flags().Lookup("reason").DefValue = "done"
		}, "1.5.3", inv},
		{"tree", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Flags().Lookup("reason").Usage = "changed"
		}, "1.6.0", nil},
		{"build info", nil, "1.5.3", inv},
		{"build info of a subset candidate", func(_ *cobra.Command, cmds map[string]*cobra.Command) {
			cmds["close"].Flags().Lookup("reason").Usage = "changed"
		}, "1.5.3", inv},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBdIdentityFixture(t, inv, tc.mutate, nil)
			stubBdVerdictVersion(t, tc.version)
			if strings.HasPrefix(tc.name, "build info") {
				bdBuildInfoCheck = func(string, *bdflags.Inventory) error { return errors.New("built with pflag v9") }
			}
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Inventory != "" || v.Match != "" || v.Source != "walk" || v.Policy != bdTrustPolicy(tc.judged) || !v.currentPolicy() || len(v.Diffs) == 0 {
				t.Fatalf("first verdict = %+v, %v; want a refusal under the policy", v, err)
			}
			walks := f.calls.Load()
			v, err = resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Inventory != "" || v.Source != "cache" || f.calls.Load() != walks {
				t.Fatalf("second verdict = %+v, %v (runs %d -> %d); want the cached refusal, no walk", v, err, walks, f.calls.Load())
			}
		})
	}
}

// TestBdTrustDisableFlagParsingFailsIdentity: a required command (close), or
// a child of a forwarding parent gc does not itself forward (graph check),
// switched to DisableFlagParsing runs its code on --help and prints
// no Usage section: identity fails, and the binary is refused.
func TestBdTrustDisableFlagParsingFailsIdentity(t *testing.T) {
	inv := pinned151(t)
	for _, path := range []string{"close", "graph check"} {
		t.Run(path, func(t *testing.T) {
			dfp := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
				cmds[path].DisableFlagParsing = true
				cmds[path].Aliases = append(cmds[path].Aliases, "foo")
			}
			res := fullFakeWalk(t, inv, dfp)
			if want := fmt.Sprintf("%q printed no Usage section", path); !strings.Contains(identityFailuresText(res), want) {
				t.Fatalf("identity failures lack %s:\n%s", want, identityFailuresText(res))
			}
			f := newBdIdentityFixture(t, inv, dfp, nil)
			if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Inventory != "" {
				t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
			}
		})
	}
}

// TestBdTrustMissingUsageFailsIdentity: a walked path whose help has no
// Usage section (the flag blocks and listing otherwise intact, so the tree
// matches exactly) is refused: gc cannot tell which command answered.
func TestBdTrustMissingUsageFailsIdentity(t *testing.T) {
	inv := pinned151(t)
	usage := regexp.MustCompile(`(?s)Usage:\n.*?\n\n`)
	f := newBdIdentityFixture(t, inv, nil, func(path []string, out string) string {
		if strings.Join(path, " ") == "list" {
			return usage.ReplaceAllString(out, "")
		}
		return out
	})
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	if want := `identity: "list" printed no Usage section, so it is not answering as "bd list" (bd may no longer parse its flags)`; !slices.Contains(v.Diffs, want) {
		t.Fatalf("diffs = %q, want %q", v.Diffs, want)
	}
}

// TestBdTrustUsageBlockInLongTextFailsIdentity: bd prints a command's Long
// text before cobra's usage. A "Usage:" block there naming the right path
// does not rescue a command that answers as another: every Usage block must
// name the path.
func TestBdTrustUsageBlockInLongTextFailsIdentity(t *testing.T) {
	inv := pinned151(t)
	res := fullFakeWalk(t, inv, func(root *cobra.Command, cmds map[string]*cobra.Command) {
		aa := cloneFlagsOf(cmds["show"], "aa", true, "show")
		aa.Long = "Shows an issue.\n\nUsage:\n  bd show [id...] [flags]\n\nMore prose."
		registerFirst(root, aa)
	})
	if !strings.Contains(identityFailuresText(res), `"show" answers as "bd aa [flags]", not "bd show"`) {
		t.Fatalf("identity failures:\n%s", identityFailuresText(res))
	}
}

// TestBdTrustRootRunnableStateIsI2: the root's runnable state flipped (bare
// `gc bd` would no longer run bd's root) leaves every flag block and listing
// equal, so the tree matches exactly; I2 refuses it.
func TestBdTrustRootRunnableStateIsI2(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, func(root *cobra.Command, _ map[string]*cobra.Command) { root.Run = nil }, nil)
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" || v.Identity == nil || v.Identity.RootUsageOK {
		t.Fatalf("verdict = %+v (identity %+v), %v; want an I2 refusal", v, v.Identity, err)
	}
	if want := `identity: the root's usage is ["bd [command]"], not ["bd [flags]" "bd [command]"] (runnable false, pinned true)`; !slices.Contains(v.Diffs, want) {
		t.Fatalf("diffs = %q, want %q", v.Diffs, want)
	}
}

// TestBdTrustDuplicateNamesFailIdentity: a second visible "show"
// registered first is the one bd runs; the root's listing names it twice.
func TestBdTrustDuplicateNamesFailIdentity(t *testing.T) {
	inv := pinned151(t)
	res := fullFakeWalk(t, inv, func(root *cobra.Command, cmds map[string]*cobra.Command) {
		registerFirst(root, cloneFlagsOf(cmds["show"], "show", false))
	})
	if !strings.Contains(identityFailuresText(res), `"show" is listed twice under "bd"`) {
		t.Fatalf("identity failures:\n%s", identityFailuresText(res))
	}
}

// TestBdTrustBlankLineInFlagUsageParses: a flag usage holding a blank line
// keeps the rest of its block in the parse, equal to pflag's own rendering of
// it, and the Global Flags after it stay their own block.
func TestBdTrustBlankLineInFlagUsageParses(t *testing.T) {
	inv := pinned151(t)
	var mutated *cobra.Command
	run := inProcessBd(inv, func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["close"].Flags().Lookup("reason").Usage = "Reason for closing\n\nsecond paragraph"
		mutated = cmds["close"]
	}, nil, nil)("", "")
	out, err := run(context.Background(), []string{"close"})
	if err != nil {
		t.Fatal(err)
	}
	got := bdflags.ParseHelp(out, false)
	var want []string
	for _, l := range strings.Split(strings.Trim(mutated.LocalFlags().FlagUsages(), "\n"), "\n") {
		want = append(want, strings.TrimRight(l, " \t"))
	}
	if got.Flags != strings.Join(want, "\n") {
		t.Fatalf("close's flag block:\n%s\n--- want pflag's ---\n%s", got.Flags, strings.Join(want, "\n"))
	}
	if !strings.Contains(got.Flags, "--suggest-next") || got.GlobalFlags == "" || strings.Contains(got.Flags, "Output in JSON format") {
		t.Fatalf("the block was truncated, or the global flags lost or absorbed: flags\n%s\nglobal\n%s", got.Flags, got.GlobalFlags)
	}
	if !got.AnswersAs("close") {
		t.Fatalf("usage = %q", got.Usage)
	}
}

// TestBdTrustPolicyHashInvalidates: the cache, the cross-path reuse and the
// vouch answer only under the current policy. A verdict judged under another
// allowlist (R and F change) or by an older gc (no policy recorded) is
// re-judged by a walk.
func TestBdTrustPolicyHashInvalidates(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, nil, nil)
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "walk" || v.Inventory != inv.Name {
		t.Fatalf("first verdict = %+v, %v", v, err)
	}
	walks := f.calls.Load()
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "cache" || f.calls.Load() != walks {
		t.Fatalf("second verdict = %+v, %v; want a cache hit", v, err)
	}

	// An older gc's verdict: no policy.
	cache := loadBdTrustCache(f.city)
	for i := range cache.Entries {
		cache.Entries[i].Policy = ""
	}
	saveBdTrustCache(f.city, cache)
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "walk" || v.Policy != bdTrustPolicy(inv) {
		t.Fatalf("over a policy-less verdict = %+v, %v; want a re-walk", v, err)
	}

	// The allowlist grows: R changes, and so does the policy.
	before := bdTrustPolicy(inv)
	bdSplitAllowlist["dolt pull"] = bdSplitCommand{why: "test"}
	t.Cleanup(func() { delete(bdSplitAllowlist, "dolt pull") })
	if bdTrustPolicy(inv) == before {
		t.Fatal("the policy hash did not change with the allowlist")
	}
	if bdTrustPolicy(nil) == before {
		t.Fatal("a refusal's policy equals an inventory's")
	}
	walks = f.calls.Load()
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "walk" || f.calls.Load() == walks || v.Policy != bdTrustPolicy(inv) {
		t.Fatalf("after the allowlist grew = %+v, %v; want a re-walk under the new policy", v, err)
	}

	// Cross-path reuse: a copy of the binary under another path reuses
	// only a verdict under the current policy.
	other := filepath.Join(t.TempDir(), "bd")
	data, _ := os.ReadFile(f.bin)
	if err := os.WriteFile(other, data, 0o755); err != nil {
		t.Fatal(err)
	}
	cache = loadBdTrustCache(f.city)
	for i := range cache.Entries {
		cache.Entries[i].Policy = before
	}
	saveBdTrustCache(f.city, cache)
	walks = f.calls.Load()
	if v, err := resolveBdInventory(f.city, other, bdTrustOpts{}); err != nil || v.Source != "walk" || f.calls.Load() == walks {
		t.Fatalf("a copy under another path over a stale-policy verdict = %+v, %v; want a walk", v, err)
	}

	// A vouch from an older gc (no policy) is ignored.
	id, _ := statBdBinary(f.bin)
	sum, _ := fileSHA256(f.bin)
	if err := writeBdVouch(f.city, bdVouch{BinaryPath: id.Path, SHA256: sum, Inventory: inv.Name, InventorySet: bdflags.InventorySetFingerprint()}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(bdTrustCachePath(f.city)); err != nil {
		t.Fatal(err)
	}
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Vouched || v.Source != "walk" {
		t.Fatalf("an older gc's vouch = %+v, %v; want a walk", v, err)
	}
}

// TestBdTrustOverrideVerdictIsNeverReusedAcrossPaths: an override is for one
// path and digest; a copy of the bytes elsewhere is walked, never admitted
// on it.
func TestBdTrustOverrideVerdictIsNeverReusedAcrossPaths(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, nil, nil)
	id, _ := statBdBinary(f.bin)
	sum, _ := fileSHA256(f.bin)
	saveBdTrustCache(f.city, bdTrustCache{Entries: []bdTrustCacheEntry{{bdBinaryID: id, InventorySet: bdflags.InventorySetFingerprint(), CheckedAt: time.Now(), bdTrustVerdict: newBdNonExactVerdict(sum, bdMatchOverride, inv)}}})
	// The same path: the cache answers (this gc does not admit on it; the
	// override's admission will).
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "cache" || v.Match != bdMatchOverride || v.Inventory != "" {
		t.Fatalf("the override's own path = %+v, %v", v, err)
	}
	other := filepath.Join(t.TempDir(), "bd")
	data, _ := os.ReadFile(f.bin)
	if err := os.WriteFile(other, data, 0o755); err != nil {
		t.Fatal(err)
	}
	walks := f.calls.Load()
	v, err := resolveBdInventory(f.city, other, bdTrustOpts{})
	if err != nil || v.Source != "walk" || v.Match != bdMatchExact || f.calls.Load() == walks {
		t.Fatalf("a copy under another path = %+v, %v; want a walk, not the override", v, err)
	}
	// A subset verdict under the current policy is reused across paths.
	saveBdTrustCache(f.city, bdTrustCache{Entries: []bdTrustCacheEntry{{bdBinaryID: id, InventorySet: bdflags.InventorySetFingerprint(), CheckedAt: time.Now(), bdTrustVerdict: newBdNonExactVerdict(sum, bdMatchSubset, inv)}}})
	if v, err := resolveBdInventory(f.city, other, bdTrustOpts{}); err != nil || v.Source != "cache" || v.Match != bdMatchSubset {
		t.Fatalf("a subset verdict under another path = %+v, %v; want reused", v, err)
	}
}

// TestBdVouchHoldsExactMatchesOnly: only an exact verdict becomes a vouch.
func TestBdVouchHoldsExactMatchesOnly(t *testing.T) {
	inv := pinned151(t)
	sum := strings.Repeat("a", 64)
	if _, err := bdVouchFromVerdict("/bin/bd", newBdExactVerdict(sum, inv)); err != nil {
		t.Fatalf("an exact verdict: %v", err)
	}
	malformed := newBdExactVerdict(sum, inv)
	malformed.Match = bdMatchSubset
	for name, v := range map[string]bdTrustVerdict{
		"subset":    newBdNonExactVerdict(sum, bdMatchSubset, inv),
		"override":  newBdNonExactVerdict(sum, bdMatchOverride, inv),
		"refused":   newBdRefusedVerdict(sum, nil, []string{"x"}),
		"malformed": malformed,
	} {
		if vouch, err := bdVouchFromVerdict("/bin/bd", v); err == nil {
			t.Errorf("a %s verdict became a vouch: %+v", name, vouch)
		}
	}
}

// --- Records an older gc cannot misread ---------------------------------
//
// A frozen snapshot of the trust records and matching logic on main before
// this change (bd_inventory_trust.go, bd_inventory_vouch.go at 0536f9ae48),
// as a gc 1.6.0-rc2 reads them. Do not update it to follow the live code:
// it stands for binaries already shipped.

type legacyBdTrustVerdict struct {
	Inventory string   `json:"inventory,omitempty"`
	Diffs     []string `json:"diffs,omitempty"`
	SHA256    string   `json:"sha256"`
	Vouched   bool     `json:"vouched,omitempty"`
}

type legacyBdTrustCacheEntry struct {
	bdBinaryID
	InventorySet string    `json:"inventory_set"`
	CheckedAt    time.Time `json:"checked_at"`
	WalkError    string    `json:"walk_error,omitempty"`
	ErrorUntil   time.Time `json:"error_until,omitempty"`
	legacyBdTrustVerdict
}

type legacyBdTrustCache struct {
	Entries []legacyBdTrustCacheEntry `json:"entries"`
}

type legacyBdVouch struct {
	BinaryPath   string    `json:"binary_path"`
	SHA256       string    `json:"sha256"`
	Inventory    string    `json:"inventory"`
	InventorySet string    `json:"inventory_set"`
	WrittenAt    time.Time `json:"written_at"`
	WrittenBy    string    `json:"written_by"`
}

type legacyBdVouchFile struct {
	Vouches []legacyBdVouch `json:"vouches"`
}

// legacyCacheLookup is main's cache hit in resolveBdInventory.
func legacyCacheLookup(c legacyBdTrustCache, id bdBinaryID, set string, now time.Time) (legacyBdTrustVerdict, bool) {
	same := func(e legacyBdTrustCacheEntry) bool { return e.bdBinaryID == id && e.InventorySet == set }
	for _, e := range c.Entries {
		if !same(e) {
			continue
		}
		if e.WalkError != "" {
			if now.Before(e.ErrorUntil) {
				return legacyBdTrustVerdict{}, false
			}
			continue
		}
		if e.Inventory != "" && bdflags.InventoryByName(e.Inventory) == nil {
			continue
		}
		return e.legacyBdTrustVerdict, true
	}
	return legacyBdTrustVerdict{}, false
}

// legacyFindBdVouch is main's findBdVouch.
func legacyFindBdVouch(vouches []legacyBdVouch, binaryPath, sum, set string) (legacyBdVouch, bool) {
	for _, v := range vouches {
		if v.BinaryPath == binaryPath && v.SHA256 == sum && v.InventorySet == set && bdflags.InventoryByName(v.Inventory) != nil {
			return v, true
		}
	}
	return legacyBdVouch{}, false
}

// legacyCrossPathReuse is main's reuse of a verdict for the same sha256.
func legacyCrossPathReuse(c legacyBdTrustCache, set, sum string) (legacyBdTrustVerdict, bool) {
	for _, e := range c.Entries {
		if e.InventorySet == set && e.WalkError == "" && e.SHA256 == sum && (e.Inventory == "" || bdflags.InventoryByName(e.Inventory) != nil) {
			return e.legacyBdTrustVerdict, true
		}
	}
	return legacyBdTrustVerdict{}, false
}

// legacyAdmits is main's admission in bdInventoryForScope.
func legacyAdmits(v legacyBdTrustVerdict) bool {
	return v.Inventory != "" && bdflags.InventoryByName(v.Inventory) != nil
}

// legacyResolve is main's resolveBdInventory up to the walk, over the city's
// files as written: it reports whether the records alone admit the binary.
// Not admitted means the binary is refused or re-judged by a walk.
func legacyResolve(t *testing.T, city string, id bdBinaryID, sum string) (admitted bool, how string) {
	t.Helper()
	set := bdflags.InventorySetFingerprint()
	var cache legacyBdTrustCache
	if data, err := os.ReadFile(bdTrustCachePath(city)); err == nil {
		if err := json.Unmarshal(data, &cache); err != nil {
			t.Fatal(err)
		}
	}
	if v, ok := legacyCacheLookup(cache, id, set, time.Now()); ok {
		return legacyAdmits(v), "cache"
	}
	var vouches legacyBdVouchFile
	if data, err := os.ReadFile(bdVouchPath(city)); err == nil {
		_ = json.Unmarshal(data, &vouches)
	}
	if _, ok := legacyFindBdVouch(vouches.Vouches, id.Path, sum, set); ok {
		return true, "vouch"
	}
	if v, ok := legacyCrossPathReuse(cache, set, sum); ok {
		return legacyAdmits(v), "reuse"
	}
	return false, "walk"
}

// TestBdTrustNewRecordsRefusedByLegacyGc is the compatibility test: every
// new record shape this gc (or a later one) writes — a subset verdict, an
// override verdict, an override file entry, alone, copied into the vouch
// file, or reused under another path — is read by the frozen legacy logic as
// "not admitted". The positive controls prove the snapshot can admit.
func TestBdTrustNewRecordsRefusedByLegacyGc(t *testing.T) {
	inv := pinned151(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "bd")
	if err := os.WriteFile(bin, []byte("a bd binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	id, err := statBdBinary(bin)
	if err != nil {
		t.Fatal(err)
	}
	sum, _ := fileSHA256(bin)
	otherPath := bdBinaryID{Path: filepath.Join(dir, "elsewhere", "bd"), Dev: id.Dev, Ino: id.Ino + 1, Size: id.Size}
	set := bdflags.InventorySetFingerprint()

	entry := func(bid bdBinaryID, v bdTrustVerdict) bdTrustCacheEntry {
		return bdTrustCacheEntry{bdBinaryID: bid, InventorySet: set, CheckedAt: time.Now(), bdTrustVerdict: v}
	}
	override := bdOverride{BinaryPath: id.Path, SHA256: sum, Version: "1.5.1", SeriesInventory: inv.Name, Note: "test", Reasons: []string{"a pinned flag changed"}, WrittenAt: time.Now(), WrittenBy: "op"}

	type shape struct {
		name  string
		write func(city string)
		// lookup is the binary the legacy gc resolves.
		lookup bdBinaryID
		admit  bool
	}
	shapes := []shape{
		{name: "control: exact verdict", lookup: id, admit: true, write: func(city string) {
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{entry(id, newBdExactVerdict(sum, inv))}})
		}},
		{name: "control: exact verdict reused under another path", lookup: otherPath, admit: true, write: func(city string) {
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{entry(id, newBdExactVerdict(sum, inv))}})
		}},
		{name: "control: this gc's vouch", lookup: id, admit: true, write: func(city string) {
			vouch, err := bdVouchFromVerdict(id.Path, newBdExactVerdict(sum, inv))
			if err != nil {
				t.Fatal(err)
			}
			if err := writeBdVouch(city, vouch); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "subset verdict", lookup: id, write: func(city string) {
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{entry(id, newBdNonExactVerdict(sum, bdMatchSubset, inv))}})
		}},
		{name: "subset verdict under another path", lookup: otherPath, write: func(city string) {
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{entry(id, newBdNonExactVerdict(sum, bdMatchSubset, inv))}})
		}},
		{name: "override verdict", lookup: id, write: func(city string) {
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{entry(id, newBdNonExactVerdict(sum, bdMatchOverride, inv))}})
		}},
		{name: "override verdict under another path", lookup: otherPath, write: func(city string) {
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{entry(id, newBdNonExactVerdict(sum, bdMatchOverride, inv))}})
		}},
		{name: "format-2 refusal with closest", lookup: id, write: func(city string) {
			v := newBdRefusedVerdict(sum, nil, []string{"identity: x"})
			v.DiffCount, v.Closest, v.Version = 1, inv.Name, "1.5.3"
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{{bdBinaryID: id, InventorySet: set, CheckedAt: time.Now(), Format: bdTrustVerdictFormat, bdTrustVerdict: v}}})
		}},
		{name: "format-2 refusal with closest under another path", lookup: otherPath, write: func(city string) {
			v := newBdRefusedVerdict(sum, nil, []string{"identity: x"})
			v.DiffCount, v.Closest, v.Version = 1, inv.Name, "1.5.3"
			saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{{bdBinaryID: id, InventorySet: set, CheckedAt: time.Now(), Format: bdTrustVerdictFormat, bdTrustVerdict: v}}})
		}},
		{name: "override file entry", lookup: id, write: func(city string) {
			if err := writeBdOverride(city, override); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "override file copied over the vouch file", lookup: id, write: func(city string) {
			if err := writeBdOverride(city, override); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(bdOverridePath(city))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bdVouchPath(city), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "override entry spliced into the vouch file", lookup: id, write: func(city string) {
			entryJSON, err := json.Marshal(override)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(bdVouchPath(city)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bdVouchPath(city), []byte(`{"vouches":[`+string(entryJSON)+`]}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, s := range shapes {
		t.Run(s.name, func(t *testing.T) {
			city := t.TempDir()
			s.write(city)
			if got, how := legacyResolve(t, city, s.lookup, sum); got != s.admit {
				t.Fatalf("the legacy gc admitted=%v (by %s); want %v", got, how, s.admit)
			}
		})
	}

	// The override file round-trips through its helpers, under the lock.
	city := t.TempDir()
	if err := writeBdOverride(city, override); err != nil {
		t.Fatal(err)
	}
	second := override
	second.BinaryPath = otherPath.Path
	if err := writeBdOverride(city, second); err != nil {
		t.Fatal(err)
	}
	got, err := loadBdOverrides(city)
	if err != nil || len(got) != 2 || got[0].SeriesInventory != inv.Name {
		t.Fatalf("overrides = %+v, %v", got, err)
	}
	// And this gc never reads an override file as a vouch either.
	if err := os.WriteFile(bdVouchPath(city), mustReadFile(t, bdOverridePath(city)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := findBdVouch(city, id.Path, sum, set); ok {
		t.Fatal("this gc read an override file as a vouch")
	}
	// A real override, written by gc storage vouch-bd --override, with the
	// override verdict its admission cached.
	t.Run("a real override record and verdict", assertRealOverrideRefusedByLegacyGc)
}

// TestBdTrustNeverCachesAKilledProbe: an identity probe that
// fails to run (killed at its timeout) proves nothing about identity. It is a
// walk error, remembered for bdWalkErrorTTL like any other, never a cached
// refusal; the next healthy walk admits the binary.
func TestBdTrustNeverCachesAKilledProbe(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, nil, nil)
	healthy := bdWalkRunnerFor
	var kill atomic.Bool
	kill.Store(true)
	bdWalkRunnerFor = func(bdPath, home string) bdHelpRunner {
		run := healthy(bdPath, home)
		return func(ctx context.Context, path []string) (string, error) {
			if kill.Load() && strings.Join(path, " ") == "done" {
				return "", errors.New("signal: killed")
			}
			return run(ctx, path)
		}
	}
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err == nil || !strings.Contains(err.Error(), "bd done --help: signal: killed") || v.Inventory != "" || len(v.Diffs) != 0 {
		t.Fatalf("a killed probe = %+v, %v; want a walk error naming it", v, err)
	}
	for _, e := range loadBdTrustCache(f.city).Entries {
		if e.WalkError == "" {
			t.Fatalf("a killed probe was cached as a verdict: %+v", e)
		}
	}
	kill.Store(false)
	cache := loadBdTrustCache(f.city)
	for i := range cache.Entries {
		cache.Entries[i].ErrorUntil = time.Now().Add(-time.Second)
	}
	saveBdTrustCache(f.city, cache)
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Inventory != inv.Name || v.Source != "walk" {
		t.Fatalf("the next healthy walk = %+v, %v; want an exact match", v, err)
	}
}

// TestBdTrustPolicyHashCoversEveryInput: each input of the policy
// hash — the rule version, R, F, J, the tripwire's words, the supported
// pins and the parser set — changes it, and so does moving an element from one input to another.
func TestBdTrustPolicyHashCoversEveryInput(t *testing.T) {
	inv := pinned151(t)
	required, parents := inv.RouteSets(bdSplitAllowlistPaths())
	base := []any{bdTrustRuleVersion, required, parents, bdSplitJudgeReads(), bdflags.TripwirePolicy(), bdSupportedPinNames(), bdflags.VettedParserSet()}
	hash := func(in []any) string {
		return bdTrustPolicyHash(in[0].(string), in[1].([]string), in[2].([]string), in[3].([]string), in[4].([]string), in[5].([]string), in[6].([]string))
	}
	want := hash(base)
	if got := bdTrustPolicy(inv); got != want {
		t.Fatalf("bdTrustPolicy = %s, its pure hash %s", got, want)
	}
	if got := bdTrustPolicy(nil); got != bdTrustPolicyHash(bdTrustRuleVersion, nil, nil, bdSplitJudgeReads(), bdflags.TripwirePolicy(), bdSupportedPinNames(), bdflags.VettedParserSet()) {
		t.Fatalf("a refusal's policy = %s", got)
	}
	extra := func(s []string) []string { return append(slices.Clone(s), "x") }
	for i, name := range []string{"rule version", "R", "F", "J", "tripwire words", "supported pins", "parsers"} {
		in := slices.Clone(base)
		if i == 0 {
			in[0] = bdTrustRuleVersion + "+1"
		} else {
			in[i] = extra(in[i].([]string))
		}
		if hash(in) == want {
			t.Errorf("changing %s left the policy hash unchanged", name)
		}
	}
	moved := slices.Clone(base)
	moved[1] = append(slices.Clone(required), parents[0])
	moved[2] = parents[1:]
	if hash(moved) == want {
		t.Error("moving an element from F to R left the policy hash unchanged")
	}
	if !slices.Contains(bdSplitJudgeReads(), strings.Join(bdDryRunJSONArgs([]string{"mol", "wisp", "gc", "<judged argv>"}), " ")) {
		t.Errorf("J = %q lacks the dry-run re-run", bdSplitJudgeReads())
	}
}

// TestBdTrustHiddenChildOfForwardingParentFailsIdentity: a pinned
// HIDDEN child of a forwarding parent (graph check, made hidden in a
// synthetic 1.5.1) is never listed, so the walk does not read it; the live
// build switched it to DisableFlagParsing with a new alias. Its self-probe
// must fail identity. This kills an identity set of visible children only.
func TestBdTrustHiddenChildOfForwardingParentFailsIdentity(t *testing.T) {
	data, err := json.Marshal(pinned151(t))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	hid := false
	for _, c := range raw["commands"].([]any) {
		if cmd := c.(map[string]any); cmd["path"] == "graph check" {
			cmd["hidden"] = true
			hid = true
		}
	}
	if !hid {
		t.Fatal("1.5.1 has no graph check")
	}
	data, _ = json.Marshal(raw)
	syn, err := bdflags.ParseInventory("bd-syn", data)
	if err != nil {
		t.Fatal(err)
	}
	dfp := func(_ *cobra.Command, cmds map[string]*cobra.Command) {
		cmds["graph check"].DisableFlagParsing = true
		cmds["graph check"].Aliases = append(cmds["graph check"].Aliases, "foo")
	}
	run := inProcessBd(syn, dfp, nil, nil)("", "")
	live, err := bdflags.WalkHelp(func(p []string) (string, error) { return run(context.Background(), p) }, bdflags.SkipUnpinnedOrUnparsed, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, walked := live["graph check"]; walked {
		t.Fatal("the walk read the hidden graph check; the fixture does not exercise the self-probe")
	}
	identity, probes := bdSplitIdentitySets(syn, live)
	if !slices.Contains(probes, bdflags.AliasProbe{Path: "graph check", Canonical: "graph check"}) {
		t.Fatalf("probes = %v; want a self-probe of the hidden graph check", probes)
	}
	answers := map[string]bdflags.ProbeAnswer{}
	for _, p := range probes {
		out, err := run(context.Background(), strings.Fields(p.Path))
		answers[p.Path] = bdflags.ProbeAnswer{View: bdflags.ParseHelp(out, false), Err: err}
	}
	res := bdflags.CheckIdentity(syn, live, identity, probes, answers)
	if !slices.ContainsFunc(res.Failures, func(f bdflags.IdentityFailure) bool { return f.Path == "graph check" }) {
		t.Fatalf("a hidden child of a forwarding parent switched to DisableFlagParsing passed identity:\n%s", identityFailuresText(res))
	}
}

// TestBdTrustUsageLineNamingAnotherPathFailsByTheAliasesLine: a hidden
// root command registered first, with alias done and a newline in its Use
// that makes its usage section also print "bd close [flags]", leaves the
// visible tree exact. The help reader records the unindented line, and its
// Aliases line still starts with its own name, so identity refuses it.
func TestBdTrustUsageLineNamingAnotherPathFailsByTheAliasesLine(t *testing.T) {
	inv := pinned151(t)
	namesClose := func(root *cobra.Command, cmds map[string]*cobra.Command) {
		aa := cloneFlagsOf(cmds["close"], "aa", true, "done")
		aa.Use = "aa\nbd close"
		registerFirst(root, aa)
	}
	run := inProcessBd(inv, namesClose, nil, nil)("", "")
	out, err := run(context.Background(), []string{"done"})
	if err != nil {
		t.Fatal(err)
	}
	// The newline prints "bd close [flags]" unindented: the help reader
	// records it as a line outside cobra's sections, and the Aliases line
	// still starts with the command's own name. Both refuse it.
	if view := bdflags.ParseHelp(out, false); len(view.Problems) == 0 || view.Name != "aa" {
		t.Fatalf("the fixture reaches neither check, so it tests nothing: %+v", view)
	}
	f := newBdIdentityFixture(t, inv, namesClose, nil)
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" {
		t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
	}
	if !slices.ContainsFunc(v.Diffs, func(d string) bool { return strings.HasPrefix(d, `identity: "done" `) }) {
		t.Fatalf("diffs = %q, want an identity failure for done", v.Diffs)
	}
}

// TestBdTrustContradictoryVerdictsAreIgnored: a verdict whose
// fields contradict its match is never honored — by the cache, by
// cross-path reuse, or as a vouch — and the binary is walked again.
func TestBdTrustContradictoryVerdictsAreIgnored(t *testing.T) {
	inv := pinned151(t)
	sum := strings.Repeat("b", 64)
	exact := newBdExactVerdict(sum, inv)
	subset := newBdNonExactVerdict(sum, bdMatchSubset, inv)
	refused := newBdRefusedVerdict(sum, nil, nil)
	mut := func(v bdTrustVerdict, f func(*bdTrustVerdict)) bdTrustVerdict { f(&v); return v }
	for _, tc := range []struct {
		name string
		v    bdTrustVerdict
		ok   bool
	}{
		{"exact", exact, true},
		{"subset", subset, true},
		{"override", newBdNonExactVerdict(sum, bdMatchOverride, inv), true},
		{"refused", refused, true},
		{"exact without inventory", mut(exact, func(v *bdTrustVerdict) { v.Inventory = "" }), false},
		{"exact admitting another inventory", mut(exact, func(v *bdTrustVerdict) { v.AdmittedInventory = "bd-1.4.2" }), false},
		{"subset with the legacy inventory", mut(subset, func(v *bdTrustVerdict) { v.Inventory = inv.Name }), false},
		{"subset admitting nothing", mut(subset, func(v *bdTrustVerdict) { v.AdmittedInventory = "" }), false},
		{"refused naming an inventory", mut(refused, func(v *bdTrustVerdict) { v.Inventory = inv.Name }), false},
		{"refused admitting an inventory", mut(refused, func(v *bdTrustVerdict) { v.AdmittedInventory = inv.Name }), false},
		{"unknown match", mut(exact, func(v *bdTrustVerdict) { v.Match = "partial" }), false},
		{"unknown inventory", mut(exact, func(v *bdTrustVerdict) { v.Inventory, v.AdmittedInventory = "bd-9.9.9", "bd-9.9.9" }), false},
	} {
		if got := tc.v.currentPolicy(); got != tc.ok {
			t.Errorf("%s: currentPolicy = %v, want %v", tc.name, got, tc.ok)
		}
		if tc.ok {
			continue
		}
		e := bdTrustCacheEntry{InventorySet: bdflags.InventorySetFingerprint(), bdTrustVerdict: tc.v}
		if bdTrustCacheEntrySame(e, e.bdBinaryID, e.InventorySet) || bdTrustCacheEntryReusable(e, e.InventorySet, sum) {
			t.Errorf("%s: honored by the cache or by cross-path reuse", tc.name)
		}
		if _, err := bdVouchFromVerdict("/bin/bd", tc.v); err == nil {
			t.Errorf("%s: became a vouch", tc.name)
		}
	}

	// End to end: a contradictory cached row for the binary is walked over.
	f := newBdIdentityFixture(t, inv, nil, nil)
	id, _ := statBdBinary(f.bin)
	fsum, _ := fileSHA256(f.bin)
	bad := newBdNonExactVerdict(fsum, bdMatchSubset, inv)
	bad.Inventory = inv.Name
	saveBdTrustCache(f.city, bdTrustCache{Entries: []bdTrustCacheEntry{{bdBinaryID: id, InventorySet: bdflags.InventorySetFingerprint(), CheckedAt: time.Now(), bdTrustVerdict: bad}}})
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "walk" || v.Match != bdMatchExact {
		t.Fatalf("over a contradictory row = %+v, %v; want a walk", v, err)
	}
}

// TestBdTrustFormatIsCheckedBesideThePolicy: a refusal in an older verdict
// format is re-judged even when it carries the current policy (a format
// bump need not change the policy), by the cache lookup and by cross-path
// reuse; an admission is usable in any format.
func TestBdTrustFormatIsCheckedBesideThePolicy(t *testing.T) {
	inv := pinned151(t)
	f := newBdIdentityFixture(t, inv, nil, nil)
	id, _ := statBdBinary(f.bin)
	sum, _ := fileSHA256(f.bin)
	set := bdflags.InventorySetFingerprint()
	oldRefusal := bdTrustCacheEntry{bdBinaryID: id, InventorySet: set, CheckedAt: time.Now(), Format: bdTrustVerdictFormat - 1, bdTrustVerdict: newBdRefusedVerdict(sum, nil, []string{"an old-format diff"})}
	if bdTrustCacheEntrySame(oldRefusal, id, set) || bdTrustCacheEntryReusable(oldRefusal, set, sum) {
		t.Fatal("an old-format refusal under the current policy was honored")
	}
	oldMatch := oldRefusal
	oldMatch.bdTrustVerdict = newBdExactVerdict(sum, inv)
	if !bdTrustCacheEntrySame(oldMatch, id, set) || !bdTrustCacheEntryReusable(oldMatch, set, sum) {
		t.Fatal("an old-format exact match under the current policy was not honored")
	}
	saveBdTrustCache(f.city, bdTrustCache{Entries: []bdTrustCacheEntry{oldRefusal}})
	if v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{}); err != nil || v.Source != "walk" || v.Match != bdMatchExact {
		t.Fatalf("over an old-format refusal = %+v, %v; want a walk", v, err)
	}
	other := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(other, mustReadFile(t, f.bin), 0o755); err != nil {
		t.Fatal(err)
	}
	saveBdTrustCache(f.city, bdTrustCache{Entries: []bdTrustCacheEntry{oldRefusal}})
	walks := f.calls.Load()
	if v, err := resolveBdInventory(f.city, other, bdTrustOpts{}); err != nil || v.Source != "walk" || f.calls.Load() == walks {
		t.Fatalf("a copy over an old-format refusal = %+v, %v; want a walk", v, err)
	}
}

// TestBdTrustUseStartingWithTheCanonicalNameFailsIdentity: a hidden root
// command registered first, with alias done and a Use that starts with
// "close" followed by a newline, prints a usage line naming bd close and an
// Aliases line whose first name is close; the newline splits that line, so
// done is not listed. The visible tree matches exactly. The alias probe's
// answer must list the alias, so identity refuses it.
func TestBdTrustUseStartingWithTheCanonicalNameFailsIdentity(t *testing.T) {
	inv := pinned151(t)
	for _, use := range []string{"close\nx y", "close\nbd close"} {
		t.Run(strings.ReplaceAll(use, "\n", `\n`), func(t *testing.T) {
			startsWithClose := func(root *cobra.Command, cmds map[string]*cobra.Command) {
				aa := cloneFlagsOf(cmds["close"], "aa", true, "done")
				aa.Use = use
				registerFirst(root, aa)
			}
			run := inProcessBd(inv, startsWithClose, nil, nil)("", "")
			out, err := run(context.Background(), []string{"done"})
			if err != nil {
				t.Fatal(err)
			}
			if view := bdflags.ParseHelp(out, false); !view.AnswersAs("close") || view.Name != "close" || slices.Contains(view.Aliases, "done") {
				t.Fatalf("the fixture does not reach the alias check, so it tests nothing: %+v", view)
			}
			f := newBdIdentityFixture(t, inv, startsWithClose, nil)
			v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
			if err != nil || v.Inventory != "" {
				t.Fatalf("verdict = %+v, %v; want a refusal", v, err)
			}
			// The usage-shape check (a Use holding a newline prints a usage
			// line that is not the pinned shape) refuses it first; the
			// Aliases-line check is its second layer.
			if !slices.ContainsFunc(v.Diffs, func(d string) bool { return strings.HasPrefix(d, `identity: "done" `) }) {
				t.Fatalf("diffs = %q, want an identity failure for done", v.Diffs)
			}
		})
	}
}

// TestSplitBdVouchStatusChecksPolicyAndFormat: the split preflight's status
// line reads a cached verdict only under the current policy and, for a
// refusal, the current format; otherwise the binary is "not checked".
func TestSplitBdVouchStatusChecksPolicyAndFormat(t *testing.T) {
	city := storageTestRequest(t, &config.City{}).CityPath
	bin := t.TempDir()
	bd := filepath.Join(bin, "bd")
	if err := os.WriteFile(bd, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	id, err := statBdBinary(bd)
	if err != nil {
		t.Fatal(err)
	}
	sum, _ := fileSHA256(bd)
	inv := pinned151(t)
	set := bdflags.InventorySetFingerprint()
	noPolicy := newBdExactVerdict(sum, inv)
	noPolicy.Policy = ""
	for name, e := range map[string]bdTrustCacheEntry{
		"policy-less exact verdict": {bdBinaryID: id, InventorySet: set, CheckedAt: time.Now(), Format: bdTrustVerdictFormat, bdTrustVerdict: noPolicy},
		"old-format refusal":        {bdBinaryID: id, InventorySet: set, CheckedAt: time.Now(), Format: bdTrustVerdictFormat - 1, bdTrustVerdict: newBdRefusedVerdict(sum, nil, []string{"a diff"})},
	} {
		saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{e}})
		if got, ok := splitBdVouchStatus(city); ok || !strings.HasPrefix(got, "not checked") {
			t.Errorf("%s: %q, %t; want not checked", name, got, ok)
		}
	}
	current := bdTrustCacheEntry{bdBinaryID: id, InventorySet: set, CheckedAt: time.Now(), Format: bdTrustVerdictFormat, bdTrustVerdict: newBdExactVerdict(sum, inv)}
	saveBdTrustCache(city, bdTrustCache{Entries: []bdTrustCacheEntry{current}})
	if got, ok := splitBdVouchStatus(city); !ok || !strings.Contains(got, "matched pinned bd "+bdPinnedBuildLabel(inv)) {
		t.Errorf("a current exact verdict: %q, %t", got, ok)
	}
}

// TestBdCapVerdictDiffsCutsEachTo400: a verdict stores each difference cut to
// bdDiffDetailCap (400 bytes), and at most bdDoctorDiffLimit of them.
func TestBdCapVerdictDiffsCutsEachTo400(t *testing.T) {
	if bdDiffDetailCap != 400 {
		t.Fatalf("bdDiffDetailCap = %d, want 400", bdDiffDetailCap)
	}
	long := strings.Repeat("x", 1000)
	var all []string
	for range bdDoctorDiffLimit + 5 {
		all = append(all, long)
	}
	got := bdCapVerdictDiffs(all)
	if len(got) != bdDoctorDiffLimit {
		t.Fatalf("kept %d differences, want %d", len(got), bdDoctorDiffLimit)
	}
	if want := strings.Repeat("x", 400) + "…"; got[0] != want {
		t.Fatalf("a 1000-byte difference is stored as %d bytes, want 400 plus the ellipsis", len(got[0]))
	}
}

// TestBdRefusalClosestNeverStoresEnterprise: a refusal of a binary whose tree
// matched the pinned Enterprise build names the closest OSS build instead,
// as a unit and end to end through an identity refusal.
func TestBdRefusalClosestNeverStoresEnterprise(t *testing.T) {
	var ent *bdflags.Inventory
	for _, inv := range bdflags.Inventories() {
		if inv.Enterprise() {
			ent = inv
		}
	}
	if ent == nil {
		t.Fatal("no pinned Enterprise build")
	}
	for _, version := range []string{"", ent.PinnedVersion(), "1.5.3"} {
		if c := bdRefusalClosest(ent, version); c.Enterprise() {
			t.Errorf("version %q: closest is the Enterprise build %s", version, c.Name)
		}
	}
	if c := bdRefusalClosest(pinned151(t), "1.5.3"); c != pinned151(t) {
		t.Errorf("an OSS match's closest = %s, want itself", c.Name)
	}
	f := newBdIdentityFixture(t, ent, func(root *cobra.Command, _ map[string]*cobra.Command) { root.Run = nil }, nil)
	v, err := resolveBdInventory(f.city, f.bin, bdTrustOpts{})
	if err != nil || v.Inventory != "" || v.Identity == nil || v.Identity.RootUsageOK {
		t.Fatalf("verdict = %+v, %v; want an I2 refusal of the Enterprise tree", v, err)
	}
	if c := bdflags.InventoryByName(v.Closest); c == nil || c.Enterprise() {
		t.Fatalf("the refusal's closest = %q; want an OSS build", v.Closest)
	}
	sum, _ := fileSHA256(f.bin)
	if b := bdBuildInfoRefusal(f.city, f.bin, sum, ent, errors.New("x")); bdflags.InventoryByName(b.Closest).Enterprise() {
		t.Fatalf("a build-info refusal's closest = %q", b.Closest)
	}
}
