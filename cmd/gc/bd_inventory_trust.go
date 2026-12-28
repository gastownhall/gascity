package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
)

// The bd trust policy for split cities: gc bd's allowlist is pinned to bd
// COMMAND TREES, not to version strings. Version strings cannot be trusted —
// the pinned Enterprise build says 1.3.0 like OSS 1.3.0, and OSS main says
// 1.3.2 with a tree that differs from the v1.3.2 tag's — so a binary is
// accepted only when its command tree equals the visible projection of a
// pinned inventory (bdflags.MatchHelpTree), and that inventory's decisions
// then apply.
//
// How a binary's verdict is reached, cheapest first:
//
//  1. The per-city cache (.gc/cache/bd-inventory.json, locked across
//     processes), keyed by the binary's resolved path, device, inode, size,
//     mtime and ctime and by the embedded inventory set: a hit answers
//     without reading the binary.
//  2. The city's vouch (.gc/bd-inventory-vouch.json, bd_inventory_vouch.go),
//     which `gc storage vouch-bd` writes after a structural walk matched: the
//     binary at exactly that path with exactly that sha256 is admitted as that
//     inventory without a walk, and a gc_bd.vouch_used event says so. The
//     vouch is a convenience, not a security boundary; the doctor re-walks
//     vouched binaries. It is never in city.toml, which every older gc must
//     still load.
//  3. A cached verdict for the same sha256 under another path.
//  4. A structural walk of the binary's --help tree (bdflags.WalkHelpUntil)
//     in a scratch directory under .gc/cache/tmp with a fixed minimal
//     environment, stopping at the first level no inventory matches and
//     never running a command no inventory knows, matched against every pinned inventory, plus
//     a build-info check (bd's cmd/bd, the inventory's cobra and pflag). Only
//     a conclusive verdict is cached; a failed or empty walk is an error,
//     remembered for a minute.
//
// Hidden commands and flags are not in --help, so a walk can only prove the
// visible tree; hidden elements come from the vetted inventory, dumped from
// bd's own source. A bd `__command-tree --json` would close that gap; the
// proposal is in the PR that introduced this file.

// bdTrustVerdict is what gc concluded about one bd binary.
type bdTrustVerdict struct {
	// Inventory is the matched pinned inventory's id, "" when none matched.
	Inventory string `json:"inventory,omitempty"`
	// Diffs, for a refused binary, are up to bdDoctorDiffLimit one-line
	// differences from Closest (bdflags.DiffHelpTrees), or the one build-info
	// failure; DiffCount is how many there are in all.
	Diffs     []string `json:"diffs,omitempty"`
	DiffCount int      `json:"diff_count,omitempty"`
	// Closest is the inventory id of the pinned build a refused binary was
	// compared with (bdClosestPinned), the build a remedy names.
	Closest string `json:"closest,omitempty"`
	// Version is the version a refused binary reports (`bd version`), ""
	// when gc could not read one.
	Version string `json:"version,omitempty"`
	SHA256  string `json:"sha256"`
	// Vouched reports that the city's vouch file, not a walk,
	// admitted the binary. The doctor re-walks vouched binaries.
	Vouched bool `json:"vouched,omitempty"`
	// Source is how the verdict was reached: vouched, cache, walk.
	Source string `json:"-"`
}

// bdBinaryID identifies one bd binary file for the verdict cache. Every
// usual way of replacing a binary changes at least one field: cp, install
// and rsync rewrite it (mtime and ctime), cp -p, install -p, rsync -t and tar
// restore the mtime but not the ctime, and a rename into place changes the
// inode.
type bdBinaryID struct {
	Path  string `json:"path"`
	Dev   uint64 `json:"dev"`
	Ino   uint64 `json:"ino"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime_unix_nano"`
	CTime int64  `json:"ctime_unix_nano"`
}

// statBdBinary resolves bdPath's symlinks and identifies the file.
func statBdBinary(bdPath string) (bdBinaryID, error) {
	// canonical-path-exception: existence/resolvability only, not comparison
	// preparation. The verdict cache identifies the physical binary file, so
	// a missing, broken-link or looping bd path must fail here instead of
	// falling back to its lexical spelling (TestBdBinaryIdentityStillRejectsUnresolvablePaths).
	abs, err := filepath.EvalSymlinks(bdPath)
	if err != nil {
		return bdBinaryID{}, fmt.Errorf("resolving bd binary %s: %w", bdPath, err)
	}
	if abs, err = filepath.Abs(abs); err != nil {
		return bdBinaryID{}, err
	}
	id, err := statBdBinaryFile(abs)
	if err != nil {
		return bdBinaryID{}, fmt.Errorf("reading bd binary %s: %w", abs, err)
	}
	return id, nil
}

// bdTrustCacheEntry is one cached verdict, or one remembered walk failure.
type bdTrustCacheEntry struct {
	bdBinaryID
	// InventorySet is the embedded inventory set the verdict was judged
	// against (bdflags.InventorySetFingerprint); an entry from another set
	// is never used.
	InventorySet string    `json:"inventory_set"`
	CheckedAt    time.Time `json:"checked_at"`
	// WalkError, with ErrorUntil, remembers a walk that failed or was
	// inconclusive, so a broken binary is not re-walked on every call. It is
	// never a verdict: the caller gets the error, not a refusal.
	WalkError  string    `json:"walk_error,omitempty"`
	ErrorUntil time.Time `json:"error_until,omitempty"`
	// Format is the verdict format the entry was written in. A refusal
	// written in an older format (whose diffs were raw flag blocks against
	// every inventory) is re-judged, never shown.
	Format int `json:"format,omitempty"`
	bdTrustVerdict
}

// bdTrustVerdictFormat is the verdict format this gc writes: refusals carry
// one-line differences from the closest pinned build, and the binary's
// reported version.
const bdTrustVerdictFormat = 2

// usable reports whether a cached entry's verdict may be used: a refusal
// must be in the current format.
func (e bdTrustCacheEntry) usable() bool {
	return e.WalkError != "" || e.Inventory != "" || e.Format >= bdTrustVerdictFormat
}

type bdTrustCache struct {
	Entries []bdTrustCacheEntry `json:"entries"`
}

// bdWalkErrorTTL is how long a failed walk is remembered.
var bdWalkErrorTTL = time.Minute

// bdWalkDeadline bounds a whole structural walk; bdWalkCommandTimeout bounds
// one `bd <path> --help`.
var (
	bdWalkDeadline       = 2 * time.Minute
	bdWalkCommandTimeout = 20 * time.Second
)

var bdTrustCacheMu sync.Mutex

func bdTrustCachePath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "cache", "bd-inventory.json")
}

func loadBdTrustCache(cityPath string) bdTrustCache {
	var c bdTrustCache
	data, err := os.ReadFile(bdTrustCachePath(cityPath))
	if err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

func saveBdTrustCache(cityPath string, c bdTrustCache) {
	sort.Slice(c.Entries, func(i, j int) bool { return c.Entries[i].CheckedAt.After(c.Entries[j].CheckedAt) })
	if len(c.Entries) > 32 {
		c.Entries = c.Entries[:32]
	}
	data, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return
	}
	path := bdTrustCachePath(cityPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = fsys.WriteFileIfChangedAtomic(fsys.OSFS{}, path, data, 0o644)
}

// lockBdTrustCache takes the city's cross-process verdict-cache lock, so a
// cold cache costs one walk however many gc processes ask at once: the rest
// wait and then read the first one's verdict.
func lockBdTrustCache(cityPath string) (func(), error) {
	path := bdTrustCachePath(cityPath) + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(bdWalkDeadline + 30*time.Second)
	for {
		release, busy, err := tryLockBdTrustCacheFile(f)
		if err == nil {
			return release, nil
		}
		if !busy {
			_ = f.Close()
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, errBdTrustCacheBusy
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// errBdTrustCacheBusy is a lock still held after the longest walk: another
// gc process is wedged, which is worth reporting, not working around.
var errBdTrustCacheBusy = errors.New("another gc process has been checking the bd binary for longer than a walk can take")

// bdHelpRunner runs `bd <path...> --help` for a structural walk.
type bdHelpRunner func(ctx context.Context, path []string) (string, error)

// bdTrustOpts selects how much of the cache and vouch a resolution may use.
type bdTrustOpts struct {
	// forceWalk ignores the cache and the vouch: `gc storage vouch-bd` and
	// gc doctor walk for real.
	forceWalk bool
	// cacheOnly answers from the cache alone and never walks or hashes the
	// binary; a binary with no cached verdict is errBdVerdictPending. gc
	// start's warm-up uses it.
	cacheOnly bool
}

// errBdVerdictPending is a cache-only resolution of a binary gc has not
// judged yet: the first gc bd call (or gc doctor) will walk it.
var errBdVerdictPending = errors.New("no verdict yet for this bd binary; the first gc bd call or gc doctor walks it")

// bdVouchUsedOnce rate-limits gc_bd.vouch_used to once per binary per
// process, cache hits included.
var bdVouchUsedOnce sync.Map

// bdBuildInfoCheck verifies that the binary is a Go build of bd's cmd/bd
// with the cobra and pflag the matched inventory was dumped with (a mise or
// asdf shim, a wrapper script, or a pflag bump fails). Tests whose fake bd is
// a shell script replace it.
var bdBuildInfoCheck = func(path string, inv *bdflags.Inventory) error {
	bi, err := readGoBuildInfo(path)
	if err != nil {
		return fmt.Errorf("gc could not read Go build info from %s (%w): it must be bd's own Go binary, as built (a shim, a wrapper script and a packed binary all hide it)", path, err)
	}
	return checkBdBuildInfo(bi, inv)
}

// checkBdBuildInfo is bdBuildInfoCheck's rule on decoded build info.
func checkBdBuildInfo(bi *debug.BuildInfo, inv *bdflags.Inventory) error {
	if !strings.HasSuffix(bi.Path, "/cmd/bd") {
		return fmt.Errorf("its main package is %q, not bd's cmd/bd", bi.Path)
	}
	want := map[string]string{
		"github.com/spf13/cobra": inv.Provenance.CobraVersion,
		"github.com/spf13/pflag": inv.Provenance.PflagVersion,
	}
	for _, dep := range bi.Deps {
		m := dep
		if dep.Replace != nil {
			m = dep.Replace
		}
		if v, ok := want[dep.Path]; ok {
			if m.Version != v {
				name := dep.Path[strings.LastIndex(dep.Path, "/")+1:]
				return fmt.Errorf("built with %s %s; gc parses with %s; install a bd built with %s or upgrade gc", name, m.Version, v, v)
			}
			delete(want, dep.Path)
		}
	}
	for path := range want {
		return fmt.Errorf("its build info lists no %s", path)
	}
	return nil
}

// bdWalkSetupError is a failure of gc's own preparation for a walk (its
// scratch directory), not of the bd binary: it is never remembered.
type bdWalkSetupError struct{ err error }

func (e bdWalkSetupError) Error() string { return e.err.Error() }
func (e bdWalkSetupError) Unwrap() error { return e.err }

// resolveBdInventory returns the verdict for the bd binary at bdPath, walking
// it (when it must) with a fixed minimal environment.
//
// Only a conclusive verdict is cached: a walk whose root lists subcommands,
// matched or not. A walk that fails, times out or parses to an empty root is
// an error the caller reports (and remembered for bdWalkErrorTTL), never a
// cached refusal, so one caller's broken environment cannot disable gc bd for
// the city. When the city's .gc cannot be written (a read-only mount), the
// binary is walked without the cache rather than refused.
func resolveBdInventory(cityPath, bdPath string, opts bdTrustOpts) (bdTrustVerdict, error) {
	id, err := statBdBinary(bdPath)
	if err != nil {
		return bdTrustVerdict{}, err
	}
	set := bdflags.InventorySetFingerprint()
	bdTrustCacheMu.Lock()
	defer bdTrustCacheMu.Unlock()
	cached := true
	unlock, err := lockBdTrustCache(cityPath)
	switch {
	case errors.Is(err, errBdTrustCacheBusy):
		return bdTrustVerdict{}, err
	case err != nil:
		// A read-only .gc: the cache is still read, only never written.
		cached = false
	default:
		defer unlock()
	}
	cache := loadBdTrustCache(cityPath)
	now := time.Now()
	same := func(e bdTrustCacheEntry) bool { return e.bdBinaryID == id && e.InventorySet == set }
	if !opts.forceWalk {
		for _, e := range cache.Entries {
			if !same(e) {
				continue
			}
			if e.WalkError != "" {
				if now.Before(e.ErrorUntil) {
					return bdTrustVerdict{}, fmt.Errorf("checking %s's command tree failed %s ago: %s", id.Path, now.Sub(e.CheckedAt).Round(time.Second), e.WalkError)
				}
				continue
			}
			if e.Inventory != "" && bdflags.InventoryByName(e.Inventory) == nil {
				continue
			}
			if !e.usable() {
				continue
			}
			v := e.bdTrustVerdict
			v.Source = "cache"
			if v.Vouched {
				recordBdVouchUsed(cityPath, id.Path, v.SHA256, v.Inventory)
			}
			return v, nil
		}
	}
	if opts.cacheOnly {
		return bdTrustVerdict{}, errBdVerdictPending
	}
	record := func(e bdTrustCacheEntry) {
		if !cached {
			return
		}
		e.bdBinaryID, e.InventorySet, e.CheckedAt, e.Format = id, set, time.Now().UTC(), bdTrustVerdictFormat
		kept := make([]bdTrustCacheEntry, 0, len(cache.Entries)+1)
		for _, old := range cache.Entries {
			if old.bdBinaryID != id {
				kept = append(kept, old)
			}
		}
		kept = append(kept, e)
		cache.Entries = kept
		saveBdTrustCache(cityPath, cache)
	}
	sum, err := fileSHA256(id.Path)
	if err != nil {
		return bdTrustVerdict{}, err
	}
	if !opts.forceWalk {
		if vouch, ok := findBdVouch(cityPath, id.Path, sum, set); ok {
			inv := bdflags.InventoryByName(vouch.Inventory)
			v := bdTrustVerdict{Inventory: vouch.Inventory, SHA256: sum, Vouched: true}
			if err := bdBuildInfoCheck(id.Path, inv); err != nil {
				v = bdBuildInfoRefusal(cityPath, id.Path, sum, inv, err)
			}
			record(bdTrustCacheEntry{bdTrustVerdict: v})
			if v.Vouched {
				recordBdVouchUsed(cityPath, id.Path, sum, vouch.Inventory)
			}
			v.Source = "vouched"
			return v, nil
		}
		for _, e := range cache.Entries {
			if e.InventorySet == set && e.WalkError == "" && e.SHA256 == sum && e.usable() && (e.Inventory == "" || bdflags.InventoryByName(e.Inventory) != nil) {
				record(bdTrustCacheEntry{bdTrustVerdict: e.bdTrustVerdict})
				v := e.bdTrustVerdict
				v.Source = "cache"
				return v, nil
			}
		}
	}
	tree, depth, stopped, walkErr := walkBdHelpTree(cityPath, id.Path)
	var setup bdWalkSetupError
	if errors.As(walkErr, &setup) {
		return bdTrustVerdict{}, fmt.Errorf("preparing to check %s: %w", id.Path, walkErr)
	}
	if walkErr == nil && len(tree[""].Subcommands) == 0 {
		walkErr = errors.New("bd's root help listed no commands, so the walk proves nothing")
	}
	if walkErr != nil {
		record(bdTrustCacheEntry{WalkError: walkErr.Error(), ErrorUntil: time.Now().Add(bdWalkErrorTTL)})
		return bdTrustVerdict{}, fmt.Errorf("checking %s's command tree: %w", id.Path, walkErr)
	}
	v := bdTrustVerdict{SHA256: sum}
	var inv *bdflags.Inventory
	if stopped {
		inv, _ = bdflags.MatchHelpTreeToDepth(tree, depth)
	} else {
		inv, _ = bdflags.MatchHelpTree(tree)
	}
	if inv != nil {
		if err := bdBuildInfoCheck(id.Path, inv); err != nil {
			v = bdBuildInfoRefusal(cityPath, id.Path, sum, inv, err)
		} else {
			v.Inventory = inv.Name
		}
	} else {
		walked := -1
		if stopped {
			walked = depth
		}
		v.Version = bdVerdictVersionProbe(cityPath, id.Path)
		closest := bdClosestPinned(v.Version)
		v.Closest = closest.Name
		all := bdflags.DiffInventory(closest, tree, walked, -1)
		v.DiffCount = len(all)
		for i, d := range all {
			if i >= bdDoctorDiffLimit {
				break
			}
			v.Diffs = append(v.Diffs, bdTruncateUTF8(d, bdDiffDetailCap))
		}
	}
	record(bdTrustCacheEntry{bdTrustVerdict: v})
	v.Source = "walk"
	return v, nil
}

// bdBuildInfoRefusal is the verdict for a binary whose tree matched inv but
// whose build info failed bdBuildInfoCheck: refused, with that one
// difference, against inv (or, when inv is the Enterprise build, the closest
// OSS pin).
func bdBuildInfoRefusal(cityPath, bdPath, sum string, inv *bdflags.Inventory, err error) bdTrustVerdict {
	version := bdVerdictVersionProbe(cityPath, bdPath)
	if inv.Enterprise() {
		// Messages never recommend the Enterprise build.
		inv = bdClosestPinned(version)
	}
	return bdTrustVerdict{
		SHA256:    sum,
		Diffs:     []string{bdTruncateUTF8("build info: "+err.Error(), bdDiffDetailCap)},
		DiffCount: 1,
		Closest:   inv.Name,
		Version:   version,
	}
}

// bdVerdictVersionProbe reads the version a refused binary reports (`bd
// version`) in the walk's sandbox (bdSandboxCommand), or "" when it cannot.
// Tests replace it.
var bdVerdictVersionProbe = func(cityPath, bdPath string) string {
	home, err := bdWalkScratchDir(cityPath)
	if err != nil {
		return ""
	}
	defer os.RemoveAll(home) //nolint:errcheck // best-effort cleanup
	ctx, cancel := context.WithTimeout(context.Background(), bdWalkCommandTimeout)
	defer cancel()
	out, err := bdSandboxCommand(ctx, bdPath, home, "version").Output()
	if err != nil {
		return ""
	}
	version := parseDepVersionLine(bdFirstLine(string(out)))
	if _, err := bdflags.CompareBdVersions(version, version); err != nil {
		return ""
	}
	return version
}

// bdDiffDetailCap bounds one difference's text in a verdict.
const bdDiffDetailCap = 400

// bdWalkScratchDir creates the walk's HOME, cwd and TMPDIR: under the city's
// .gc/cache/tmp, else (a read-only .gc) under the system temp directory.
// bd never sees the caller's TMPDIR.
func bdWalkScratchDir(cityPath string) (string, error) {
	base := filepath.Join(cityPath, ".gc", "cache", "tmp")
	removeStaleBdWalkDirs(base)
	dir := ""
	if err := os.MkdirAll(base, 0o755); err == nil {
		dir, _ = os.MkdirTemp(base, "bd-walk-")
	}
	if dir == "" {
		var err error
		if dir, err = os.MkdirTemp("", "gc-bd-walk-"); err != nil {
			return "", err
		}
	}
	// The empty directory the sandbox's BEADS_DIR names (bdSandboxEnv).
	if err := os.Mkdir(filepath.Join(dir, bdSandboxNoBeadsDir), 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// removeStaleBdWalkDirs removes walk scratch dirs a killed gc left behind:
// any bd-walk-* older than the longest a walk can take.
func removeStaleBdWalkDirs(base string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-2 * bdWalkDeadline)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "bd-walk-") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(base, e.Name()))
		}
	}
}

// walkBdHelpTree walks the binary's --help tree under one total deadline,
// stopping at the first level no pinned inventory matches.
func walkBdHelpTree(cityPath, bdPath string) (bdflags.HelpTree, int, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bdWalkDeadline)
	defer cancel()
	home, err := bdWalkScratchDir(cityPath)
	if err != nil {
		return nil, 0, false, bdWalkSetupError{fmt.Errorf("creating a scratch directory for the walk: %w", err)}
	}
	defer os.RemoveAll(home) //nolint:errcheck // best-effort cleanup
	help := bdHelpRunnerFor(bdPath, home)
	return bdflags.WalkHelpUntil(func(path []string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("the walk exceeded %s", bdWalkDeadline)
		}
		return help(ctx, path)
	}, bdflags.SkipUnpinnedOrUnparsed, 8, func(tree bdflags.HelpTree, depth int) bool {
		inv, _ := bdflags.MatchHelpTreeToDepth(tree, depth)
		return inv == nil
	})
}

// bdTruncateUTF8 cuts s to at most n bytes on a rune boundary.
func bdTruncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func bdFirstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// bdHelpRunnerFor runs the bd binary at bdPath for a structural walk, in
// home, in the sandbox every judging run shares (bdSandboxCommand): the
// caller's environment never reaches the walk, because CLICOLOR_FORCE,
// BD_NAME, TMPDIR, a BEADS_DIR or a scope's config can all change what
// --help prints. Each run is its own process group, killed whole on timeout.
func bdHelpRunnerFor(bdPath, home string) bdHelpRunner {
	return func(ctx context.Context, path []string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, bdWalkCommandTimeout)
		defer cancel()
		out, err := bdSandboxCommand(ctx, bdPath, home, append(append([]string(nil), path...), "--help")...).CombinedOutput()
		return string(out), err
	}
}

// bdSandboxNoBeadsDir is the empty directory, inside a walk's scratch
// directory, that BEADS_DIR names in the sandbox.
const bdSandboxNoBeadsDir = "no-beads"

// bdSandboxEnv is the whole environment of every bd process gc runs to judge
// a binary (the help walk and the version probe): a fixed PATH; HOME and
// TMPDIR the scratch directory, so no user config or caller's temp is read;
// BEADS_DIR an empty directory, so a city inside a git work tree cannot
// bind its .beads; and bd's metrics opt-outs (BD_DISABLE_METRICS,
// DO_NOT_TRACK, BD_DISABLE_EVENT_FLUSH). The opt-out matters because the
// sandbox hides the user's own (it lives in the environment or under HOME),
// and `bd version` runs bd's root pre-run hook, which starts metrics.
func bdSandboxEnv(home string) []string {
	return []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + home,
		"TMPDIR=" + home,
		"BEADS_DIR=" + filepath.Join(home, bdSandboxNoBeadsDir),
		"BD_DISABLE_METRICS=1",
		"DO_NOT_TRACK=1",
		"BD_DISABLE_EVENT_FLUSH=1",
	}
}

// bdSandboxCommand is one bd run in a walk's sandbox: in home, with
// bdSandboxEnv and no stdin, as its own process group killed whole when ctx
// ends.
func bdSandboxCommand(ctx context.Context, bdPath, home string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bdPath, args...)
	cmd.Dir = home
	cmd.Env = bdSandboxEnv(home)
	cmd.Stdin = nil
	cancelBdCommandAsGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// errBdUninventoried is wrapped by the error a split city returns for a bd
// whose command tree matches no pinned inventory.
var errBdUninventoried = errors.New("bd has no pinned gc bd inventory")

// bdSplitInventoryResolver is the resolver doBd uses; tests whose fake bd has
// no real command tree pin it to an inventory (pinTestBdInventory).
var bdSplitInventoryResolver = bdInventoryForScope

// bdInventoryForScope returns the pinned inventory the scope's bd binary
// matches, or a *bdUninventoriedError (wrapping errBdUninventoried) that
// names the binary and its first differences from the closest pinned build.
func bdInventoryForScope(cityPath string, _ *config.City, target execStoreTarget) (*bdflags.Inventory, error) {
	bdPath, err := resolveBdBinaryForScope(cityPath, target.ScopeRoot)
	if err != nil {
		return nil, err
	}
	v, err := resolveBdInventory(cityPath, bdPath, bdTrustOpts{})
	if err != nil {
		return nil, err
	}
	inv := bdflags.InventoryByName(v.Inventory)
	if v.Inventory == "" || inv == nil {
		return nil, newBdUninventoriedError(bdPath, v)
	}
	return inv, nil
}

// bdVouchUsedEvent is recorded the first time a gc process admits a binary
// on the city's vouch file (whether from the vouch itself or from the cached
// verdict it produced), once per binary per process. The vouch file,
// not a walk, admits a bd binary. The vouch is the owner's convenience, not a
// security boundary (anyone who can write .gc can write it), so its
// use is visible.
const bdVouchUsedEvent = "gc_bd.vouch_used"

func recordBdVouchUsed(cityPath, bdPath, sum, inventory string) {
	if _, seen := bdVouchUsedOnce.LoadOrStore(bdPath+"\x00"+sum, true); seen {
		return
	}
	payload, err := json.Marshal(map[string]string{"binary": bdPath, "sha256": sum, "inventory": inventory})
	if err != nil {
		return
	}
	rec := openCityRecorderAt(cityPath, io.Discard)
	rec.Record(events.Event{Type: bdVouchUsedEvent, Ts: time.Now().UTC(), Actor: eventActor(), Subject: bdPath, Message: "gc bd admitted " + bdPath + " on the city's vouch for " + inventory, Payload: payload})
	if closer, ok := rec.(io.Closer); ok {
		_ = closer.Close()
	}
}

// bdSplitRefusalEvent is the gc_bd.refused event: one per split-city gc bd
// refusal, so a refusal swallowed by a script's `|| true` (for example
// a pack script's mol burn) still shows up in the city's event log, and so the
// allowlist's burn-in can see which commands callers actually need.
const bdSplitRefusalEvent = "gc_bd.refused"

// bdSplitRefusalPayload is the gc_bd.refused event's payload.
type bdSplitRefusalPayload struct {
	Kind    string `json:"kind"`
	Path    string `json:"path,omitempty"`
	Verb    string `json:"verb,omitempty"`
	Scope   string `json:"scope"`
	Caller  string `json:"caller,omitempty"`
	Session string `json:"session,omitempty"`
	Reason  string `json:"reason"`
}

// recordBdSplitRefusal appends the gc_bd.refused event to the city's event
// log. Best-effort: a log that cannot be opened loses the event, never the
// refusal.
func recordBdSplitRefusal(cityPath, scopeRoot string, bdArgs []string, g bdClassGuard) {
	verb, _, _ := bdRelocatedClassVerb(bdArgs)
	reason := bdTruncateUTF8(g.refusal, 400)
	payload, err := json.Marshal(bdSplitRefusalPayload{
		Kind: g.kind, Path: g.path, Verb: verb, Scope: scopeRoot,
		Caller: strings.TrimSpace(os.Getenv("GC_AGENT")), Session: strings.TrimSpace(os.Getenv("GC_SESSION_NAME")),
		Reason: reason,
	})
	if err != nil {
		return
	}
	rec := openCityRecorderAt(cityPath, io.Discard)
	rec.Record(events.Event{
		Type:    bdSplitRefusalEvent,
		Ts:      time.Now().UTC(),
		Actor:   eventActor(),
		Subject: g.path,
		Message: bdFirstLine(g.refusal),
		Payload: payload,
	})
	if closer, ok := rec.(io.Closer); ok {
		_ = closer.Close()
	}
}

// bdHeldByBinding reports which ids a class binding holds, building the
// residency topology once for the whole set (a refused city's per-id relic
// proof is the one case that needs a per-id topology).
func bdHeldByBinding(cityPath string, ids []string) (map[string]bool, error) {
	base := residencyTopologyForCity(cityPath, nil, newUnprobedWorkResidual(), nil)
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		topo := base
		if base.Refused != nil {
			topo = byIDResidencyTopology(cityPath, nil, newUnprobedWorkResidual(), nil, id)
		}
		_, owned, err := byIDBindingOwnerForTopology(topo, id)
		if err != nil {
			return nil, err
		}
		out[id] = owned
	}
	return out, nil
}

// bdEndpointScope returns the work scope an edge endpoint lives in, by its id
// prefix: the city's or a bound rig's (longest prefix wins), else fallback.
func bdEndpointScope(cityPath string, cfg *config.City, id, fallback string) string {
	best, bestLen := fallback, 0
	consider := func(prefix, root string) {
		prefix = strings.TrimSpace(prefix)
		if prefix == "" || root == "" {
			return
		}
		if strings.HasPrefix(id, prefix+"-") && len(prefix) > bestLen {
			best, bestLen = root, len(prefix)
		}
	}
	if cfg != nil {
		consider(config.EffectiveHQPrefix(cfg), cityPath)
		for _, rig := range cfg.Rigs {
			if strings.TrimSpace(rig.Path) != "" {
				consider(rig.EffectivePrefix(), resolveStoreScopeRoot(cityPath, rig.Path))
			}
		}
	}
	return best
}

// bdGuardReadArgsProblem returns the first positional argument of a judge
// read that bdIDSelectorUnsafe rejects: any argument not starting with -
// before --, and every argument after it.
func bdGuardReadArgsProblem(args []string) (string, bool) {
	operands := false
	for _, a := range args {
		switch {
		case operands:
			if bdIDSelectorUnsafe(a) {
				return a, true
			}
		case a == "--":
			operands = true
		case !strings.HasPrefix(a, "-") && bdIDSelectorUnsafe(a):
			return a, true
		}
	}
	return "", false
}

// bdReadEdgeEndpoints reads edge endpoints across the city's work stores,
// grouped by the store each id's prefix names, batched where the store can.
func bdReadEdgeEndpoints(cityPath string, cfg *config.City, scopeRoot string, ids []string) map[string]bdReadResult {
	byScope := map[string][]string{}
	for _, id := range ids {
		s := bdEndpointScope(cityPath, cfg, id, scopeRoot)
		byScope[s] = append(byScope[s], id)
	}
	out := make(map[string]bdReadResult, len(ids))
	for scope, group := range byScope {
		store := bdWriteGuardStore(scope, cityPath, cfg)
		pending := group
		if getter, ok := store.(beads.ExactBatchGetter); ok && len(group) > 1 {
			if found, unresolved, err := getter.GetExactBatch(group); err == nil {
				for id := range found {
					out[id] = bdReadFound
				}
				pending = unresolved
			}
		}
		for _, id := range pending {
			_, err := store.Get(id)
			switch {
			case err == nil:
				out[id] = bdReadFound
			case errors.Is(err, beads.ErrIDCollision):
				out[id] = bdReadCollision
			case errors.Is(err, beads.ErrNotFound):
				out[id] = bdReadNotFound
			default:
				out[id] = bdReadFailed
			}
		}
	}
	return out
}

// bdBindingDependents returns, per work id, the class-binding beads with a
// dependency on it.
func bdBindingDependents(cityPath string, ids []string) (map[string][]string, error) {
	binding, relocated, err := cliSoleClassBinding(cityPath) // residency:allow — a reverse dependency lookup in the sole class binding for the delete guard; resolves no bead owner
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	if !relocated {
		return out, nil
	}
	for _, id := range ids {
		deps, err := binding.Store.DepList(id, "up")
		if err != nil {
			return nil, fmt.Errorf("listing the binding's dependents of %s: %w", id, err)
		}
		for _, d := range deps {
			if d.DependsOnID == id && d.IssueID != "" {
				out[id] = append(out[id], d.IssueID)
			}
		}
		// A cross-store gate is a graph bead, and the sole class binding holds
		// the relocated classes, graph among them. The binding is still a raw
		// residency leg, so this relabels it (typed-store T7 types it).
		gates, err := dispatch.OpenCrossStoreGatesNaming(beads.GraphStore{Store: binding.Store}, id)
		if err != nil {
			return nil, fmt.Errorf("listing the binding's open gates waiting on %s: %w", id, err)
		}
		for _, gate := range gates {
			out[id] = append(out[id], gate.ID)
		}
	}
	return out, nil
}

// bdGuardReadTimeout bounds one bd read a split-city judge makes.
var bdGuardReadTimeout = 2 * time.Minute

// bdGuardRead runs a read-only bd command for a split-city judge exactly as
// doBd runs the command it judges: the scope's bd binary, in the scope root,
// with the passthrough's environment. It returns bd's stdout. The run is its
// own process group, killed whole on timeout.
//
// A positional argument that bd would not read as a plain local id (one
// containing / or @, or after -- starting with -) is never passed: the read
// is refused instead (bdGuardReadArgsProblem).
func bdGuardRead(cityPath string, cfg *config.City, target execStoreTarget, args []string) ([]byte, error) {
	if arg, bad := bdGuardReadArgsProblem(args); bad {
		return nil, fmt.Errorf("gc bd: refused to read %q as a bead id: it is not a plain local id", arg)
	}
	bdPath, err := resolveBdBinaryForScope(cityPath, target.ScopeRoot)
	if err != nil {
		return nil, err
	}
	env, err := bdCommandEnv(cityPath, cfg, target)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), bdGuardReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bdPath, args...)
	cmd.Dir = target.ScopeRoot
	cmd.Env = workQueryEnvForDir(env, cmd.Dir)
	cancelBdCommandAsGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("bd %s: %w: %s", strings.Join(args, " "), err, bdTruncateUTF8(strings.TrimSpace(stderr.String()), 400))
	}
	return out, nil
}
