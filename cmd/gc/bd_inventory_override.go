package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
)

// The override file: an operator's record that one bd binary (exact path and
// sha256) in a pinned bd series may be admitted although neither the exact
// rule nor the pinned-subset rule admits it, with the commands and flags it
// changed refused (the quarantine, recomputed at every admission, never read
// from here: bd_inventory_quarantine.go). `gc storage vouch-bd --override`
// writes it (newStorageVouchBdCmd), from a terminal only.
//
// Who can be overridden: a binary the scope gate let the pinned-subset rule
// judge (bdSubsetGate: not an Enterprise build, reporting a version in a
// supported pinned OSS series at or above that series' pin) and the rule
// refused, that is a Go build of bd's cmd/bd with exactly gc's cobra and
// pflag (bdOverrideBlocker: there is no override for parser drift). An
// exact or subset match needs no override. The operator names the binary
// by its full sha256, which must be the digest of the binary gc resolves for
// that scope.
//
// Admission (bdOverrideAdmission) needs the override record for exactly
// this path and digest, read again at every admission, so removing it
// revokes the override at once, and a fresh verdict under this gc's trust
// policy, from a walk that read every pinned path (a binary a record names
// is always walked in full). A bd with other bytes at that path has another
// digest, so the record no longer names it, and the refusal says so. An
// override verdict is cached for its own path only, never reused for the
// same bytes elsewhere (bdTrustCacheEntryReusable).
//
// It is a separate file from the vouch, by design: every gc since the vouch
// reads .gc/bd-inventory-vouch.json and admits a binary whose path, sha256,
// inventory set and inventory match, with no quarantine. An override must
// never be readable that way, so it lives in its own file, under its own
// top-level key ("overrides", not "vouches"), and names its inventory
// series_inventory, never inventory, with no inventory_set: even copied into
// the vouch file, no older gc matches it (TestBdTrustNewRecordsRefusedByLegacyGc).

// bdOverride is one overridden binary.
type bdOverride struct {
	BinaryPath string `json:"binary_path"`
	SHA256     string `json:"sha256"`
	// Version is the version the binary reported (bd version).
	Version string `json:"version"`
	// SeriesInventory is the pinned inventory of the binary's series that
	// argv resolves against.
	SeriesInventory string `json:"series_inventory"`
	Note            string `json:"note,omitempty"`
	// Reasons are why the pinned-subset rule refused the binary when the
	// override was written; for display only.
	Reasons   []string  `json:"reasons,omitempty"`
	WrittenAt time.Time `json:"written_at"`
	// WrittenBy is advisory: it comes from the environment.
	WrittenBy string `json:"written_by"`
}

type bdOverrideFile struct {
	Overrides []bdOverride `json:"overrides"`
}

func bdOverridePath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "bd-inventory-override.json")
}

// loadBdOverrides reads the city's overrides. A missing file is no
// overrides; an unreadable or malformed one is an error.
func loadBdOverrides(cityPath string) ([]bdOverride, error) {
	data, err := os.ReadFile(bdOverridePath(cityPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f bdOverrideFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s does not parse: %w", bdOverridePath(cityPath), err)
	}
	return f.Overrides, nil
}

// writeBdOverride records o, replacing any override for the same binary
// path, under the verdict cache's lock (the vouch's lock).
func writeBdOverride(cityPath string, o bdOverride) error {
	unlock, err := lockBdTrustCache(cityPath)
	if err != nil {
		return err
	}
	defer unlock()
	overrides, err := loadBdOverrides(cityPath)
	if err != nil {
		overrides = nil // a malformed file is replaced, not merged
	}
	kept := overrides[:0]
	for _, old := range overrides {
		if old.BinaryPath != o.BinaryPath {
			kept = append(kept, old)
		}
	}
	kept = append(kept, o)
	sort.Slice(kept, func(i, j int) bool { return kept[i].BinaryPath < kept[j].BinaryPath })
	data, err := json.MarshalIndent(bdOverrideFile{Overrides: kept}, "", "  ")
	if err != nil {
		return err
	}
	path := bdOverridePath(cityPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsys.WriteFileIfChangedAtomic(fsys.OSFS{}, path, append(data, '\n'), 0o644)
}

// findBdOverride returns the override for exactly this binary: its resolved
// path and its bytes (sha256). An unreadable override file names nothing
// (gc doctor reports it).
func findBdOverride(cityPath, binaryPath, sum string) (bdOverride, bool) {
	overrides, _ := loadBdOverrides(cityPath)
	for _, o := range overrides {
		if o.BinaryPath == binaryPath && o.SHA256 == sum {
			return o, true
		}
	}
	return bdOverride{}, false
}

// bdStaleOverrideFor returns the override recorded for binaryPath under
// another digest than sum: the bytes at that path have changed since.
func bdStaleOverrideFor(cityPath, binaryPath, sum string) (bdOverride, bool) {
	overrides, _ := loadBdOverrides(cityPath)
	for _, o := range overrides {
		if o.BinaryPath == binaryPath && o.SHA256 != sum {
			return o, true
		}
	}
	return bdOverride{}, false
}

// bdRefusalAnOverrideNames reports a cached refusal an override may admit
// whose binary an override record now names: it is judged again, with the
// record, instead of served from the cache.
func bdRefusalAnOverrideNames(cityPath, binaryPath string, v bdTrustVerdict) bool {
	if v.Match != "" || v.Subset == nil || !v.Subset.Overridable {
		return false
	}
	_, ok := findBdOverride(cityPath, binaryPath, v.SHA256)
	return ok
}

// bdOverrideBlocker says why an override cannot admit the binary at bdPath,
// which the pinned-subset rule judged against cand and refused; "" when one
// can. The scope gate already admitted it (bdSubsetGate: an OSS build in a
// supported pinned series, at or above that series' pin); it must also be
// a Go build of bd's cmd/bd with exactly cand's cobra and pflag: there is
// no override for parser drift.
func bdOverrideBlocker(bdPath string, cand *bdflags.Inventory) string {
	if err := bdBuildInfoCheck(bdPath, cand); err != nil {
		return "build info: " + err.Error()
	}
	return ""
}

// bdOverrideVerdictOf is the override admission for a refusal the
// pinned-subset rule judged against inv, which an override may admit: the
// same record (every failure, the identity checks, the reported version),
// admitted against inv. Its legacy inventory field stays empty, like a
// subset admission's.
func bdOverrideVerdictOf(refusal bdTrustVerdict, inv *bdflags.Inventory) bdTrustVerdict {
	v := newBdNonExactVerdict(refusal.SHA256, bdMatchOverride, inv)
	v.Diffs, v.DiffCount, v.Closest, v.Version = refusal.Diffs, refusal.DiffCount, refusal.Closest, refusal.Version
	v.Identity, v.Subset = refusal.Identity, refusal.Subset
	return v
}

// bdOverrideVerdictAsRefusal is an override verdict whose record no longer
// names its binary (it was removed): the refusal the pinned-subset rule
// reached for it.
func bdOverrideVerdictAsRefusal(v bdTrustVerdict) bdTrustVerdict {
	r := newBdRefusedVerdict(v.SHA256, bdflags.InventoryByName(v.AdmittedInventory), v.Diffs)
	r.DiffCount, r.Closest, r.Version, r.Identity, r.Subset = v.DiffCount, v.Closest, v.Version, v.Identity, v.Subset
	return r
}

// bdOverrideAdmission is where an override verdict (served from the cache
// on its own path) becomes an admission. It re-reads the override record for
// exactly this path and digest, so that removing the record revokes the
// admission at once, and computes the quarantine from the verdict's current
// failures under this gc's policy (never from the record). Help is forwarded
// only to the forwarded and routing paths whose identity held and that the
// quarantine leaves alone (rule H, less the quarantine).
func bdOverrideAdmission(cityPath, bdPath string, v bdTrustVerdict) (bdSplitAdmission, bool) {
	if v.Match != bdMatchOverride || !v.currentPolicy() || v.Subset == nil || !v.Subset.Overridable {
		return bdSplitAdmission{}, false
	}
	inv, ok := v.judgedInventory()
	if !ok || inv == nil {
		return bdSplitAdmission{}, false
	}
	id, err := statBdBinary(bdPath)
	if err != nil {
		return bdSplitAdmission{}, false
	}
	if _, ok := findBdOverride(cityPath, id.Path, v.SHA256); !ok {
		return bdSplitAdmission{}, false
	}
	q := newBdQuarantine(inv, v.Subset.Failures)
	a := bdSplitAdmission{inv: inv, match: bdMatchOverride, verified: map[string]bool{}, quarantine: q}
	required, _ := inv.RouteSets(bdSplitAllowlistPaths())
	for _, p := range required {
		if _, _, covered := q.covers(p); !covered {
			a.verified[p] = true
		}
	}
	aliases := inv.Aliases()
	for _, f := range v.Subset.Failures {
		if f.Rule != bdflags.RuleIdentity {
			continue
		}
		delete(a.verified, f.Path)
		if canonical, ok := aliases[f.Path]; ok {
			delete(a.verified, canonical)
		}
	}
	a.rootRunnable = v.Identity != nil && v.Identity.RootUsageOK
	return a, true
}

// bdOverrideStdinIsTerminal reports whether stdin is a terminal: an override
// is an operator's decision, typed at one. Tests replace it.
var bdOverrideStdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// bdOverrideCallerRefusal says why this process may not write an override,
// or "": not from an agent session (GC_AGENT, GC_SESSION_ID or GC_ALIAS set),
// and only with a terminal on stdin.
func bdOverrideCallerRefusal() string {
	for _, key := range []string{"GC_AGENT", "GC_SESSION_ID", "GC_ALIAS"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return key + " is set: an override is an operator's decision, and is never written from an agent session"
		}
	}
	if !bdOverrideStdinIsTerminal() {
		return "stdin is not a terminal: an override is written by an operator at a terminal"
	}
	return ""
}

// bdOverridePlan is what an override of one binary would record and refuse.
type bdOverridePlan struct {
	binaryPath string
	verdict    bdTrustVerdict
	inv        *bdflags.Inventory
	quarantine *bdQuarantine
	reasons    []string
}

// bdOverrideResolve is resolveBdInventory, for planBdOverride; a test
// replaces it to change the binary between gc's two hashes of it.
var bdOverrideResolve = resolveBdInventory

// planBdOverride judges the scope's bd for an override: sum must be the
// full sha256 of the binary gc resolves for the scope, which is walked for
// real and in full; only a refusal an override may admit is planned. An
// exact or subset match, and anything else, is refused with why.
func planBdOverride(cityPath string, target execStoreTarget, sum string) (bdOverridePlan, error) {
	bdPath, err := resolveBdBinaryForScope(cityPath, target.ScopeRoot)
	if err != nil {
		return bdOverridePlan{}, err
	}
	id, err := statBdBinary(bdPath)
	if err != nil {
		return bdOverridePlan{}, err
	}
	actual, err := fileSHA256(id.Path)
	if err != nil {
		return bdOverridePlan{}, err
	}
	if sum != actual {
		return bdOverridePlan{}, fmt.Errorf("--sha256 %s is not the digest of %s, the bd gc runs for %s (sha256 %s); an override names one exact build", sum, id.Path, target.ScopeRoot, actual)
	}
	v, err := bdOverrideResolve(cityPath, bdPath, bdTrustOpts{forceWalk: true, fullWalk: true})
	if err != nil {
		return bdOverridePlan{}, fmt.Errorf("checking %s: %w", id.Path, err)
	}
	if v.SHA256 != sum {
		// The walk hashed the file again; the record binds that digest, so
		// it must be the one checked above.
		return bdOverridePlan{}, fmt.Errorf("%s changed while gc checked it (sha256 %s, then %s); run again with its digest", id.Path, sum, v.SHA256)
	}
	label := bdBinaryLabel(v.Version, id.Path, v.SHA256)
	if adm, ok := bdAdmissionFromVerdict(v); ok {
		how := "an exact match of bd " + bdPinnedBuildLabel(adm.inv)
		if !adm.exact() {
			how = "a later build of bd " + bdPinnedBuildLabel(adm.inv) + " (gc doctor lists what differs)"
		}
		return bdOverridePlan{}, fmt.Errorf("nothing to override: gc bd already admits %s as %s", label, how)
	}
	if why := bdOverrideIneligible(v); why != "" {
		return bdOverridePlan{}, fmt.Errorf("an override cannot admit %s: %s", label, why)
	}
	name := v.Judged
	if v.Match == bdMatchOverride {
		name = v.AdmittedInventory
	}
	inv := bdflags.InventoryByName(name)
	if inv == nil {
		return bdOverridePlan{}, fmt.Errorf("an override cannot admit %s: it was judged against no pinned build this gc embeds", label)
	}
	plan := bdOverridePlan{binaryPath: id.Path, verdict: v, inv: inv, quarantine: newBdQuarantine(inv, v.Subset.Failures)}
	for _, f := range v.Subset.Failures {
		plan.reasons = append(plan.reasons, bdTruncateUTF8(f.String(), bdDiffDetailCap))
	}
	return plan, nil
}

// bdOverrideIneligible says why an override cannot admit the binary a
// verdict judged, or "" when one can.
func bdOverrideIneligible(v bdTrustVerdict) string {
	if v.Subset != nil && v.Subset.Overridable && (v.Match == "" || v.Match == bdMatchOverride) {
		return ""
	}
	if v.Subset != nil && v.Subset.NoOverride != "" {
		return v.Subset.NoOverride
	}
	if v.Subset != nil {
		switch v.Subset.Gate {
		case bdflags.SubsetGateUnreadable:
			return "gc cannot read the version it reports, and an override needs a build in a pinned series; " + bdInstallRemedy(v.Version)
		case bdflags.SubsetGateNoSeries, bdflags.SubsetGateBelowPin:
			return "an override needs a build in a supported pinned series at or above its pin; " + bdInstallRemedy(v.Version)
		case bdflags.SubsetGateUnsupported:
			return "it is in a bd series gc admits on an exact match only; " + bdInstallRemedy(v.Version)
		case bdflags.SubsetGateEnterpriseBuild:
			return "it is an Enterprise build, which gc admits on an exact match only; " + bdInstallRemedy(v.Version)
		}
	}
	if len(v.Diffs) > 0 && strings.HasPrefix(v.Diffs[0], "build info: ") {
		return v.Diffs[0]
	}
	return "the pinned-subset rule did not judge it; " + bdInstallRemedy(v.Version)
}

// bdOverrideWrittenEvent is recorded when `gc storage vouch-bd --override`
// writes an override.
const bdOverrideWrittenEvent = "gc_bd.override_written"

// recordBdOverrideWritten appends the gc_bd.override_written event. Best
// effort: a log that cannot be opened loses the event, never the record.
func recordBdOverrideWritten(cityPath string, o bdOverride, refused int) {
	label := bdInventoryLabel(o.SeriesInventory)
	payload, err := json.Marshal(struct {
		Binary          string `json:"binary"`
		SHA256          string `json:"sha256"`
		Version         string `json:"version,omitempty"`
		SeriesInventory string `json:"series_inventory"`
		PinnedVersion   string `json:"pinned_version"`
		Note            string `json:"note,omitempty"`
		WrittenBy       string `json:"written_by"`
		Quarantined     int    `json:"quarantined"`
	}{o.BinaryPath, o.SHA256, o.Version, o.SeriesInventory, label, o.Note, o.WrittenBy, refused})
	if err != nil {
		return
	}
	rec := openCityRecorderAt(cityPath, io.Discard)
	rec.Record(events.Event{Type: bdOverrideWrittenEvent, Ts: time.Now().UTC(), Actor: eventActor(), Subject: o.BinaryPath, Message: fmt.Sprintf("an override admits %s against bd %s; gc bd refuses %d commands and flags it changed", bdBinaryLabel(o.Version, o.BinaryPath, o.SHA256), label, refused), Payload: payload})
	if closer, ok := rec.(io.Closer); ok {
		_ = closer.Close()
	}
}

// bdOverrideRequest is `gc storage vouch-bd --override`'s input.
type bdOverrideRequest struct {
	sha256 string
	note   string
	dryRun bool
}

// overrideBdForScope is `gc storage vouch-bd --override`: it plans the
// override (planBdOverride), prints the quarantine it would apply now and
// why the rule refused the build, and, unless dryRun, writes the record
// and the gc_bd.override_written event, then judges the binary again so
// the cache holds its override verdict. --dry-run writes no record and no
// event. Writing is refused from an agent session or without a terminal.
func overrideBdForScope(cityPath string, target execStoreTarget, req bdOverrideRequest, stdout io.Writer) error {
	if !req.dryRun {
		if why := bdOverrideCallerRefusal(); why != "" {
			return fmt.Errorf("refusing to write an override: %s (--dry-run shows what it would refuse, and writes no record and no event)", why)
		}
	}
	plan, err := planBdOverride(cityPath, target, req.sha256)
	if err != nil {
		return err
	}
	v := plan.verdict
	lines := plan.quarantine.lines()
	fmt.Fprintf(stdout, "%s is refused by the pinned-subset rule against bd %s because:\n", bdBinaryLabel(v.Version, plan.binaryPath, v.SHA256), bdPinnedBuildLabel(plan.inv)) //nolint:errcheck // best-effort stdout
	for _, r := range plan.reasons {
		fmt.Fprintf(stdout, "  %s\n", r) //nolint:errcheck // best-effort stdout
	}
	fmt.Fprintf(stdout, "under an override, gc bd resolves every argv against bd %s and also refuses (%d):\n", bdPinnedBuildLabel(plan.inv), len(lines)) //nolint:errcheck // best-effort stdout
	for _, l := range lines {
		fmt.Fprintf(stdout, "  %s\n", l) //nolint:errcheck // best-effort stdout
	}
	if len(lines) == 0 {
		fmt.Fprintln(stdout, "  nothing more (every difference is outside what gc bd forwards)") //nolint:errcheck // best-effort stdout
	}
	if req.dryRun {
		fmt.Fprintf(stdout, "dry run: no record or event was written; run the same command without --dry-run, from a terminal, to record the override in %s\n", bdOverridePath(cityPath)) //nolint:errcheck // best-effort stdout
		return nil
	}
	o := bdOverride{
		BinaryPath: plan.binaryPath, SHA256: v.SHA256, Version: v.Version, SeriesInventory: plan.inv.Name,
		Note: req.note, Reasons: plan.reasons, WrittenAt: time.Now().UTC(), WrittenBy: eventActor(),
	}
	if err := writeBdOverride(cityPath, o); err != nil {
		return fmt.Errorf("writing %s: %w", bdOverridePath(cityPath), err)
	}
	recordBdOverrideWritten(cityPath, o, len(lines))
	again, err := resolveBdInventory(cityPath, plan.binaryPath, bdTrustOpts{forceWalk: true})
	if err != nil {
		return fmt.Errorf("the override is recorded in %s, but judging %s again failed: %w", bdOverridePath(cityPath), plan.binaryPath, err)
	}
	if _, ok := bdOverrideAdmission(cityPath, plan.binaryPath, again); !ok {
		return fmt.Errorf("the override is recorded in %s, but gc bd still does not admit %s; run gc doctor", bdOverridePath(cityPath), plan.binaryPath)
	}
	fmt.Fprintf(stdout, "override recorded for %s (sha256 %s) in %s: gc bd admits it against bd %s and refuses what is listed above; gc doctor warns about it. Remove the entry to revoke it; a bd with other bytes at that path is not covered.\n", plan.binaryPath, shortSHA(v.SHA256), bdOverridePath(cityPath), bdPinnedBuildLabel(plan.inv)) //nolint:errcheck // best-effort stdout
	return nil
}
