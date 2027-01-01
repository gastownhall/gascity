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
// Every exact admission also passes the identity checks
// (bdflags.CheckIdentity): each walked command, and each pinned alias on a
// route to a command gc bd forwards (probed in the same scratch directory
// and environment), must answer --help with cobra Usage sections naming it,
// and the root's usage must show the pinned root's runnable state. A
// verdict, a cached entry and a vouch carry the trust policy they were
// judged under (bdTrustPolicy: the rule version, the allowlist-derived sets,
// the judges' reads, the tripwire's words and the parser set); one under
// another policy is re-judged.
//
// A binary whose tree matches no pin exactly (or whose identity fails only
// on commands gc bd neither forwards nor routes through) can still be
// admitted by the pinned-subset rule (bdflags.CheckSubset, judgeBdSubset):
// a later build of a pinned OSS series, at or above the newest pin of that
// series (bdflags.SubsetCandidate), that keeps every command and flag gc bd
// forwards, and every word and flag bd's command lookup uses to reach them,
// unchanged, with gc's cobra and pflag. argv then still resolves against
// that pinned inventory, so the allowed set never grows; help is forwarded
// only for identity-verified forwarded paths (resolveBdSplitCommandFor); the
// doctor warns about every such admission; and the vouch never records one.
//
// Hidden commands and flags are not in --help, so a walk can only prove the
// visible tree; hidden elements come from the vetted inventory, dumped from
// bd's own source. A bd `__command-tree --json` would close that gap; the
// proposal is in the PR that introduced this file.

// bdTrustVerdict is what gc concluded about one bd binary.
//
// Records an older gc cannot misread: every gc since the trust policy reads
// Inventory as "this binary matched that inventory exactly" and admits it.
// Only an exact verdict ever sets it. A non-exact admission (a pinned-subset
// match or an operator override, which later gc versions add) leaves it
// empty, so an older gc sharing the cache reads "no match" and refuses, and
// names its inventory in AdmittedInventory instead (newBdNonExactVerdict).
type bdTrustVerdict struct {
	// Inventory is the exactly matched pinned inventory's id, "" when none
	// matched exactly.
	Inventory string `json:"inventory,omitempty"`
	// Diffs, for a refused binary, are up to bdDoctorDiffLimit one-line
	// differences from Closest (bdflags.DiffHelpTrees), the identity
	// failures, or the one build-info failure; DiffCount is how many there
	// are in all.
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
	// Match is how the binary was admitted: bdMatchExact, bdMatchSubset or
	// bdMatchOverride; "" when it was refused. An override verdict admits
	// only while the override record for this path and digest exists
	// (bdOverrideAdmission).
	Match string `json:"match,omitempty"`
	// AdmittedInventory is the inventory argv resolves against when the
	// binary is admitted, however it was admitted.
	AdmittedInventory string `json:"admitted_inventory,omitempty"`
	// Policy is the trust policy the verdict was judged under
	// (bdTrustPolicy); a verdict under another policy is re-judged.
	Policy string `json:"policy,omitempty"`
	// Identity is the walk's identity checks (I1, I2), when it ran them.
	Identity *bdIdentityRecord `json:"identity,omitempty"`
	// Judged is, for a refusal, the pinned inventory the rules were applied
	// against (the tree's exact match, or the scope gate's candidate), ""
	// when none was. A refusal's policy covers that inventory's sets.
	Judged string `json:"judged,omitempty"`
	// TreeMatched reports, for a refusal, that the binary's visible tree
	// equals Judged's projection exactly: what failed is identity or build
	// info, not the commands.
	TreeMatched bool `json:"tree_matched,omitempty"`
	// Subset is the pinned-subset rule's record: what it found, for an
	// admission or a refusal it judged, or why it did not apply.
	Subset *bdSubsetRecord `json:"subset,omitempty"`
	// Source is how the verdict was reached: vouched, cache, walk.
	Source string `json:"-"`
}

// How a verdict admitted its binary (bdTrustVerdict.Match).
const (
	bdMatchExact    = "exact"
	bdMatchSubset   = "subset"
	bdMatchOverride = "override"
)

// bdIdentityRecord is the identity checks a walk ran on the inventory it
// matched (bdflags.CheckIdentity).
type bdIdentityRecord struct {
	// Paths and Probes count what was checked: every walked path (I1), and
	// every probe (each pinned alias on a route to a forwarded command, and
	// each identity-set path the walk did not list).
	Paths  int `json:"paths"`
	Probes int `json:"probes"`
	// RootUsage is the root's usage lines; RootUsageOK is I2, the root's
	// runnable state equal to the pinned root's.
	RootUsage   []string `json:"root_usage,omitempty"`
	RootUsageOK bool     `json:"root_usage_ok"`
	// Failures are the checks that failed, one line each.
	Failures []string `json:"failures,omitempty"`
}

// newBdExactVerdict is an exact match: the legacy Inventory field set, as
// every gc reads it.
func newBdExactVerdict(sum string, inv *bdflags.Inventory) bdTrustVerdict {
	return bdTrustVerdict{SHA256: sum, Inventory: inv.Name, Match: bdMatchExact, AdmittedInventory: inv.Name, Policy: bdTrustPolicy(inv)}
}

// newBdNonExactVerdict is a subset or override admission. Its legacy
// Inventory field stays EMPTY, so no older gc reads it as an exact match
// (TestBdTrustNewRecordsRefusedByLegacyGc).
func newBdNonExactVerdict(sum, match string, inv *bdflags.Inventory) bdTrustVerdict {
	return bdTrustVerdict{SHA256: sum, Match: match, AdmittedInventory: inv.Name, Policy: bdTrustPolicy(inv)}
}

// newBdRefusedVerdict is a binary admitted by no rule, judged against the
// pinned inventory judged (nil when no rule applied to one). Its policy
// covers judged's sets, so a gc that changes them re-judges the refusal
// too; every refusal carries a policy, so a refused binary is served from
// the cache, never walked on every call.
func newBdRefusedVerdict(sum string, judged *bdflags.Inventory, diffs []string) bdTrustVerdict {
	v := bdTrustVerdict{SHA256: sum, Diffs: diffs, Policy: bdTrustPolicy(judged)}
	if judged != nil {
		v.Judged = judged.Name
	}
	return v
}

// bdSubsetRecord is what the pinned-subset rule found for one binary.
type bdSubsetRecord struct {
	// Gate is why the rule did not apply (bdflags.SubsetGateReason), ""
	// when it did.
	Gate bdflags.SubsetGateReason `json:"gate,omitempty"`
	// Failures are every check that failed (each says what it affects:
	// a path, a flag block, a flag, a flag name at a route node, or a whole
	// forwarding parent), in rule order.
	Failures []bdflags.SubsetFailure `json:"failures,omitempty"`
	// Tripped are the tripwire's matches, one line each.
	Tripped []string `json:"tripped,omitempty"`
	// Differences are what the binary's tree changes from the pin, one line
	// each, at most bdSubsetDifferenceKeep; DifferenceCount is how many in
	// all. For an admission, every one is outside what gc bd forwards.
	Differences     []string `json:"differences,omitempty"`
	DifferenceCount int      `json:"difference_count,omitempty"`
	// Overridable reports a refusal (or an override admission) an operator
	// override may admit: the rule judged the binary (a supported OSS
	// series, at or above its pin) and refused it, and the binary is a Go
	// build of bd's cmd/bd with gc's own cobra and pflag that is not an
	// Enterprise build. NoOverride says why not, when the rule judged it.
	Overridable bool   `json:"overridable,omitempty"`
	NoOverride  string `json:"no_override,omitempty"`
}

// bdSubsetDifferenceKeep bounds the differences a subset verdict keeps:
// doctor shows bdDoctorDiffLimit, and every kept one under --verbose.
const bdSubsetDifferenceKeep = 200

// judgedInventory is the inventory the verdict was judged against: the
// exact match, else the admitted one; nil for a refusal. ok is false for a
// verdict naming an inventory this gc does not embed, or whose fields
// contradict its Match (the legacy field set on a non-exact verdict).
func (v bdTrustVerdict) judgedInventory() (inv *bdflags.Inventory, ok bool) {
	name := ""
	switch v.Match {
	case bdMatchExact:
		if v.Inventory == "" || v.AdmittedInventory != v.Inventory {
			return nil, false
		}
		name = v.Inventory
	case bdMatchSubset, bdMatchOverride:
		if v.Inventory != "" || v.AdmittedInventory == "" {
			return nil, false
		}
		name = v.AdmittedInventory
	case "":
		if v.Inventory != "" || v.AdmittedInventory != "" {
			return nil, false
		}
		if v.Judged == "" {
			return nil, true
		}
		inv = bdflags.InventoryByName(v.Judged)
		return inv, inv != nil
	default:
		return nil, false
	}
	inv = bdflags.InventoryByName(name)
	return inv, inv != nil
}

// currentPolicy reports that the verdict was judged under the policy this gc
// applies to its inventory, and is well formed.
func (v bdTrustVerdict) currentPolicy() bool {
	inv, ok := v.judgedInventory()
	return ok && v.Policy == bdTrustPolicy(inv)
}

// bdTrustRuleVersion names the admission rules. A change to what a verdict
// means bumps it, so every cached verdict and vouch is re-judged once.
// Version 1 (no policy recorded) was the exact tree match alone; 2 adds the
// identity checks (I1: every walked path and every pinned alias on a route
// answers as itself; I2: the root's runnable state); 3 adds the
// pinned-subset rule and its scope gate; 4 reads every command listing and
// refuses a help that is not cobra's shape, checks the parser modules' path
// and checksum, and widens the tripwire's matching (plurals, compounds,
// camelCase).
const bdTrustRuleVersion = "gc-bd-trust/4 exact+identity+subset"

// bdTrustPolicy is the policy hash a verdict judged against inv is valid
// under: sha256 of the rule version, the required set R and the forwarding
// parents F (computed from inv and bdSplitAllowlist, so an allowlist change
// re-judges), the bd reads gc's own judges run (J), the tripwire's word
// lists (bdflags.TripwirePolicy), the pinned builds the scope gate admits
// later builds of (bdSupportedPinnedBuilds), and the cobra/pflag set gc's
// mirror parses with. inv is nil for a refusal no rule judged against an inventory, which
// then depends on everything but R and F.
func bdTrustPolicy(inv *bdflags.Inventory) string {
	var required, parents []string
	if inv != nil {
		required, parents = inv.RouteSets(bdSplitAllowlistPaths())
	}
	return bdTrustPolicyHash(bdTrustRuleVersion, required, parents, bdSplitJudgeReads(), bdflags.TripwirePolicy(), bdSupportedPinNames(), bdflags.VettedParserSet())
}

// bdSupportedPinNames names the scope gate's input, bdSupportedPinnedBuilds,
// for the policy hash.
func bdSupportedPinNames() []string {
	var out []string
	for _, inv := range bdSupportedPinnedBuilds() {
		out = append(out, inv.Name)
	}
	return out
}

// bdTrustPolicyHash is bdTrustPolicy's pure hash of its inputs. Each list is
// length-prefixed under its own name, so no element can move between inputs
// without changing the hash.
func bdTrustPolicyHash(rule string, required, parents, judgeReads, tripwire, supported, parsers []string) string {
	h := sha256.New()
	field := func(name string, vals []string) {
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", name, len(vals))
		for _, s := range vals {
			_, _ = fmt.Fprintf(h, "%s\x00", s)
		}
	}
	field("rule", []string{rule})
	field("R", required)
	field("F", parents)
	field("J", judgeReads)
	field("T", tripwire)
	field("supported", supported)
	field("parsers", parsers)
	return hex.EncodeToString(h.Sum(nil))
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
// must be in the current format, and a pinned-subset refusal must say
// whether an override may admit it. An admission of any kind (exact,
// subset, override) is usable in any format.
func (e bdTrustCacheEntry) usable() bool {
	if bdSubsetRefusalPredatesOverride(e.bdTrustVerdict) {
		return false
	}
	return e.WalkError != "" || e.Inventory != "" || e.Match != "" || e.Format >= bdTrustVerdictFormat
}

// bdSubsetRefusalPredatesOverride reports a pinned-subset refusal that says
// neither that an override may admit it nor why not: a gc without the
// override wrote it, under the same trust policy, and this gc never does.
// Served from the cache, it would neither offer the override nor see an
// override record, so it is judged again once instead. Only this shape is
// re-judged: bumping bdTrustRuleVersion would also re-judge every exact
// and subset admission and set aside every vouch.
func bdSubsetRefusalPredatesOverride(v bdTrustVerdict) bool {
	return bdSubsetRuleRefused(v) && !v.Subset.Overridable && v.Subset.NoOverride == ""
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
	// fullWalk walks every pinned path with no early stop, so a refusal
	// lists every failure: `gc storage vouch-bd --override` computes the
	// quarantine from it. A binary an override record names is always walked
	// in full.
	fullWalk bool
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

// checkBdBuildInfo is bdBuildInfoCheck's rule on decoded build info: bd's
// cmd/bd, built with the inventory's cobra and pflag, which must be the
// vetted modules themselves: not replaced by another module (a replacement
// with the same path and version is the module itself), and with the
// vetted go.sum checksum (a vendored or locally modified build records
// none, or another).
func checkBdBuildInfo(bi *debug.BuildInfo, inv *bdflags.Inventory) error {
	if !strings.HasSuffix(bi.Path, "/cmd/bd") {
		return fmt.Errorf("its main package is %q, not bd's cmd/bd", bi.Path)
	}
	want := map[string]string{
		"github.com/spf13/cobra": inv.Provenance.CobraVersion,
		"github.com/spf13/pflag": inv.Provenance.PflagVersion,
	}
	sums := map[string]string{}
	for _, p := range bdflags.VettedParsers() {
		sums[p.Path+" "+p.Version] = p.Sum
	}
	for _, dep := range bi.Deps {
		v, ok := want[dep.Path]
		if !ok {
			continue
		}
		name := dep.Path[strings.LastIndex(dep.Path, "/")+1:]
		m := dep
		if dep.Replace != nil {
			if dep.Replace.Path != dep.Path || dep.Replace.Version != dep.Version {
				return fmt.Errorf("its build replaces %s %s with %s %s; gc parses with %s %s itself; install a bd built with it or upgrade gc", name, dep.Version, dep.Replace.Path, dep.Replace.Version, name, v)
			}
			m = dep.Replace
		}
		if m.Version != v {
			return fmt.Errorf("built with %s %s; gc parses with %s; install a bd built with %s or upgrade gc", name, m.Version, v, v)
		}
		if want := sums[dep.Path+" "+v]; m.Sum != want {
			return fmt.Errorf("built with %s %s whose checksum is %q, not the vetted %q (a vendored or modified copy); install a bd built from the released module or upgrade gc", name, v, m.Sum, want)
		}
		delete(want, dep.Path)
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
	if !opts.forceWalk {
		for _, e := range cache.Entries {
			if !bdTrustCacheEntrySame(e, id, set) {
				continue
			}
			if bdRefusalAnOverrideNames(cityPath, id.Path, e.bdTrustVerdict) {
				// An override was recorded for this build after the refusal
				// was cached: judge it again, in full, with the record.
				continue
			}
			if e.WalkError != "" {
				if now.Before(e.ErrorUntil) {
					return bdTrustVerdict{}, fmt.Errorf("checking %s's command tree failed %s ago: %s", id.Path, now.Sub(e.CheckedAt).Round(time.Second), e.WalkError)
				}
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
	override, overridden := findBdOverride(cityPath, id.Path, sum)
	if !opts.forceWalk {
		if vouch, ok := findBdVouch(cityPath, id.Path, sum, set); ok {
			inv := bdflags.InventoryByName(vouch.Inventory)
			v := newBdExactVerdict(sum, inv)
			v.Vouched = true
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
			if bdTrustCacheEntryReusable(e, set, sum) && (!overridden || e.Match != "") {
				record(bdTrustCacheEntry{bdTrustVerdict: e.bdTrustVerdict})
				v := e.bdTrustVerdict
				v.Source = "cache"
				return v, nil
			}
		}
	}
	walk, walkErr := walkBdHelpTreeFor(cityPath, id.Path, overridden || opts.fullWalk)
	if overridden {
		walk.override = &override
	}
	var setup bdWalkSetupError
	if errors.As(walkErr, &setup) {
		return bdTrustVerdict{}, fmt.Errorf("preparing to check %s: %w", id.Path, walkErr)
	}
	if walkErr == nil && len(walk.tree[""].Subcommands) == 0 {
		walkErr = errors.New("bd's root help listed no commands, so the walk proves nothing")
	}
	if walkErr != nil {
		record(bdTrustCacheEntry{WalkError: walkErr.Error(), ErrorUntil: time.Now().Add(bdWalkErrorTTL), bdTrustVerdict: bdTrustVerdict{Policy: bdTrustPolicy(nil)}})
		return bdTrustVerdict{}, fmt.Errorf("checking %s's command tree: %w", id.Path, walkErr)
	}
	v, err := judgeBdWalk(cityPath, id.Path, sum, walk)
	if errors.As(err, &setup) {
		return bdTrustVerdict{}, fmt.Errorf("preparing to check %s: %w", id.Path, err)
	}
	if err != nil {
		record(bdTrustCacheEntry{WalkError: err.Error(), ErrorUntil: time.Now().Add(bdWalkErrorTTL), bdTrustVerdict: bdTrustVerdict{Policy: bdTrustPolicy(nil)}})
		return bdTrustVerdict{}, fmt.Errorf("checking %s's command tree: %w", id.Path, err)
	}
	record(bdTrustCacheEntry{bdTrustVerdict: v})
	v.Source = "walk"
	return v, nil
}

// bdCapVerdictDiffs keeps the first bdDoctorDiffLimit differences, each cut
// to bdDiffDetailCap: what a verdict stores (messages show fewer).
func bdCapVerdictDiffs(all []string) []string {
	var out []string
	for i, d := range all {
		if i >= bdDoctorDiffLimit {
			break
		}
		out = append(out, bdTruncateUTF8(d, bdDiffDetailCap))
	}
	return out
}

// bdRefusalClosest is the pinned build a refusal names for a binary whose
// tree matched inv: inv itself, or, when inv is the Enterprise build (which
// messages never recommend), the closest OSS pin for the reported version.
func bdRefusalClosest(inv *bdflags.Inventory, version string) *bdflags.Inventory {
	if inv.Enterprise() {
		return bdClosestPinned(version)
	}
	return inv
}

// bdTrustCacheEntrySame is the cache's lookup: an entry answers for this
// binary only when it is for this file (path, device, inode, size, times),
// judged under this inventory set, in a usable format, and under the trust
// policy this gc applies now. A verdict under another policy (older rules,
// another allowlist) is re-judged.
func bdTrustCacheEntrySame(e bdTrustCacheEntry, id bdBinaryID, set string) bool {
	return e.bdBinaryID == id && e.InventorySet == set && e.usable() && e.currentPolicy()
}

// bdTrustCacheEntryReusable is the cross-path reuse rule: a conclusive
// verdict for the same bytes (sha256) under another path, judged under this
// inventory set, in a usable format and under this policy. An override
// verdict is never reused: an override is for one path and digest.
func bdTrustCacheEntryReusable(e bdTrustCacheEntry, set, sum string) bool {
	return e.InventorySet == set && e.WalkError == "" && e.SHA256 == sum && e.Match != bdMatchOverride && e.usable() && e.currentPolicy()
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
var bdSplitInventoryResolver = bdAdmissionForScope

// bdSplitAdmission is how gc bd admitted the scope's bd binary: the pinned
// inventory argv resolves against, and how much of it the binary proved.
type bdSplitAdmission struct {
	inv *bdflags.Inventory
	// match is bdMatchExact, bdMatchSubset or bdMatchOverride.
	match string
	// verified, for a non-exact admission, is the forwarded and routing
	// paths (R) whose identity the walk proved, less any the quarantine
	// covers; help is forwarded only to them.
	verified map[string]bool
	// quarantine, for an override admission, is what gc bd refuses on top of
	// the pinned allowlist: the commands and flags the binary changed,
	// computed from its current verdict at this admission
	// (newBdQuarantine). nil refuses nothing.
	quarantine *bdQuarantine
	// rootRunnable is I2: the root's runnable state is the pinned root's,
	// so bare `gc bd` may run bd's root.
	rootRunnable bool
}

// bdExactAdmission is an exact match of inv: everything the tree shows is
// the pinned tree, so every rule of the exact match applies unchanged.
func bdExactAdmission(inv *bdflags.Inventory) bdSplitAdmission {
	return bdSplitAdmission{inv: inv, match: bdMatchExact, rootRunnable: true}
}

func (a bdSplitAdmission) exact() bool { return a.match == bdMatchExact }

// bdAdmissionFromVerdict is the admission an admitting verdict grants: an
// exact match, or a subset match whose verified paths are R minus every
// path an identity failure names. ok is false for a refusal, an override
// verdict (which this gc does not admit on), or a verdict naming an
// inventory this gc does not embed.
func bdAdmissionFromVerdict(v bdTrustVerdict) (bdSplitAdmission, bool) {
	inv, ok := v.judgedInventory()
	if !ok || inv == nil {
		return bdSplitAdmission{}, false
	}
	switch v.Match {
	case bdMatchExact:
		return bdExactAdmission(inv), true
	case bdMatchSubset:
		a := bdSplitAdmission{inv: inv, match: bdMatchSubset, verified: map[string]bool{}}
		required, _ := inv.RouteSets(bdSplitAllowlistPaths())
		for _, p := range required {
			a.verified[p] = true
		}
		// A subset admission today has no identity failure and passed I2,
		// so these two only matter for an admission that records some (an
		// operator's admission of a build the rule refused): it keeps the
		// paths that failed identity unverified and bare gc bd refused.
		if v.Subset != nil {
			for _, f := range v.Subset.Failures {
				if f.Rule == bdflags.RuleIdentity {
					delete(a.verified, f.Path)
				}
			}
		}
		a.rootRunnable = v.Identity != nil && v.Identity.RootUsageOK
		return a, true
	}
	return bdSplitAdmission{}, false
}

// bdAdmissionForScope returns how the scope's bd binary is admitted, or a
// *bdUninventoriedError (wrapping errBdUninventoried) that names the binary
// and its first differences from the closest pinned build.
func bdAdmissionForScope(cityPath string, _ *config.City, target execStoreTarget) (bdSplitAdmission, error) {
	bdPath, err := resolveBdBinaryForScope(cityPath, target.ScopeRoot)
	if err != nil {
		return bdSplitAdmission{}, err
	}
	v, err := resolveBdInventory(cityPath, bdPath, bdTrustOpts{})
	if err != nil {
		return bdSplitAdmission{}, err
	}
	a, ok := bdAdmissionFromVerdict(v)
	revoked := false
	if v.Match == bdMatchOverride {
		if a, ok = bdOverrideAdmission(cityPath, bdPath, v); !ok {
			v, revoked = bdOverrideVerdictAsRefusal(v), true
		}
	}
	if !ok {
		return bdSplitAdmission{}, newBdUninventoriedErrorForScope(cityPath, bdPath, target.RigName, v, revoked)
	}
	return a, nil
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
	label := bdInventoryLabel(inventory)
	payload, err := json.Marshal(map[string]string{"binary": bdPath, "sha256": sum, "inventory": inventory, "pinned_version": label})
	if err != nil {
		return
	}
	rec := openCityRecorderAt(cityPath, io.Discard)
	rec.Record(events.Event{Type: bdVouchUsedEvent, Ts: time.Now().UTC(), Actor: eventActor(), Subject: bdPath, Message: "gc bd admitted " + bdPath + " on the city's vouch for bd " + label, Payload: payload})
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
