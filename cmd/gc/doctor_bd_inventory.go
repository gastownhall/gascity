package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/pathutil"
)

// bdInventoryCheck is the doctor check behind the split-city bd trust policy
// (bd_inventory_trust.go): every bd-backed scope's bd binary must have a
// command tree that matches a pinned gc bd inventory, or gc bd refuses every
// command there — refusals a script's `|| true` would otherwise hide. It is
// warm-up eligible, so `gc start` warns about it too.
//
// It has no fix: the remedy for a bd that matches nothing is a pinned bd
// build. `gc storage vouch-bd` records a vouch for a binary that does match
// (so gc bd skips the walk).
//
// gc doctor walks each distinct binary once per run, so neither an edited
// vouch nor an edited cache row survives it; a walked verdict that differs
// from what the cache or vouch claimed is reported. In gc start's warm-up
// (cacheOnly) it walks nothing: it reports cached verdicts, and a binary
// with none is "pending", not a failure.
type bdInventoryCheck struct {
	cityPath  string
	cfg       *config.City
	cacheOnly bool
	// cachedOnce resolves as gc bd does (cache, vouch, a walk on a miss)
	// instead of walking every binary: the controller-start check.
	cachedOnce bool
	// resolve is resolveBdInventory, injectable for tests.
	resolve func(cityPath, bdPath string, opts bdTrustOpts) (bdTrustVerdict, error)
}

func newBdInventoryCheck(cityPath string, cfg *config.City) *bdInventoryCheck {
	return &bdInventoryCheck{cityPath: cityPath, cfg: cfg, resolve: resolveBdInventory}
}

// newWarmupBdInventoryCheck is the check gc start's warm-up runs: from the
// cache only.
func newWarmupBdInventoryCheck(cityPath string, cfg *config.City) *bdInventoryCheck {
	c := newBdInventoryCheck(cityPath, cfg)
	c.cacheOnly = true
	return c
}

func (c *bdInventoryCheck) Name() string                     { return "bd-command-inventory" }
func (c *bdInventoryCheck) CanFix() bool                     { return false }
func (c *bdInventoryCheck) Fix(_ *doctor.CheckContext) error { return nil }
func (c *bdInventoryCheck) WarmupEligible() bool             { return true }

// scopes returns the city scope and every bound rig scope.
func (c *bdInventoryCheck) scopes() []execStoreTarget {
	out := []execStoreTarget{bdCityScopeTarget(c.cityPath, c.cfg)}
	for _, rig := range c.cfg.Rigs {
		if strings.TrimSpace(rig.Path) != "" {
			out = append(out, bdRigScopeTarget(c.cityPath, rig))
		}
	}
	return out
}

func (c *bdInventoryCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	verbose := ctx != nil && ctx.Verbose
	r := &doctor.CheckResult{Name: c.Name()}
	if c.cfg == nil || workStoreClassHolds(c.cfg) == nil {
		r.Status = doctor.StatusOK
		r.Message = "single-store city: gc bd forwards every command, whatever the bd build"
		return r
	}
	var bad, warn, subset, overridden, pending []string
	badScopes, subsetScopes, overrideScopes := 0, 0, 0
	fail := func(lines ...string) {
		badScopes++
		bad = append(bad, lines...)
	}
	// judged is each judged binary's resolved path and digest, which the
	// override records are checked against.
	judged := map[string]string{}
	// resolved is every scope binary's resolved path, judged or not.
	resolved := map[string]bool{}
	// judge files a verdict: a refusal fails, a subset admission and an
	// override admission warn (never OK: neither is a reviewed build).
	judge := func(target execStoreTarget, bdPath string, v bdTrustVerdict) {
		scopeRoot := target.ScopeRoot
		if id, err := statBdBinary(bdPath); err == nil {
			judged[id.Path] = v.SHA256
		}
		if v.Match == bdMatchOverride {
			if a, ok := bdOverrideAdmission(c.cityPath, bdPath, v); ok {
				overrideScopes++
				overridden = append(overridden, bdDoctorOverrideDetails(c.cityPath, scopeRoot, bdPath, v, a, verbose)...)
				return
			}
			v = bdOverrideVerdictAsRefusal(v)
		}
		a, ok := bdAdmissionFromVerdict(v)
		switch {
		case !ok:
			lines := bdDoctorRefusalDetails(scopeRoot, bdPath, v)
			if bdSubsetRuleRefused(v) && v.Subset.Overridable {
				lines = append(lines, "  an override may admit this exact build: "+bdOverrideCommand(v.SHA256, target.RigName)+" (with --dry-run first), from a terminal")
			}
			fail(lines...)
		case !a.exact():
			subsetScopes++
			subset = append(subset, bdDoctorSubsetDetails(scopeRoot, bdPath, v, verbose)...)
		}
	}
	if _, err := loadBdVouches(c.cityPath); err != nil {
		warn = append(warn, fmt.Sprintf("the vouch file is ignored: %v (gc storage vouch-bd rewrites it)", err))
	}
	overrides, overrideErr := loadBdOverrides(c.cityPath)
	if overrideErr != nil {
		warn = append(warn, fmt.Sprintf("the override file is ignored, so no override applies: %v", overrideErr))
	}
	// One check per resolved binary: a city whose rigs share one bd walks it
	// once.
	seen := map[string]bool{}
	for _, target := range c.scopes() {
		if !providerUsesBdStoreContract(rawBeadsProviderForScope(target.ScopeRoot, c.cityPath)) {
			continue
		}
		bdPath, err := resolveBdBinaryForScope(c.cityPath, target.ScopeRoot)
		if err != nil {
			fail(fmt.Sprintf("%s: %v", target.ScopeRoot, err))
			continue
		}
		key := pathutil.NormalizePathForCompare(bdPath)
		if seen[key] {
			continue
		}
		if id, err := statBdBinary(bdPath); err == nil {
			resolved[id.Path] = true
		}
		seen[key] = true
		if c.cacheOnly {
			v, err := c.resolve(c.cityPath, bdPath, bdTrustOpts{cacheOnly: true})
			switch {
			case errors.Is(err, errBdVerdictPending):
				pending = append(pending, bdPath)
			case err != nil:
				fail(fmt.Sprintf("%s: %v", target.ScopeRoot, err))
			default:
				judge(target, bdPath, v)
			}
			continue
		}
		// What the cache or a vouch claims, then (in gc doctor) a real walk,
		// unless the claim was itself one.
		claimed, claimErr := c.resolve(c.cityPath, bdPath, bdTrustOpts{})
		if claimErr == nil && claimed.Match == bdMatchOverride {
			if _, ok := bdOverrideAdmission(c.cityPath, bdPath, claimed); !ok {
				// Its record is gone: the cache claims the refusal it was.
				claimed = bdOverrideVerdictAsRefusal(claimed)
			}
		}
		v, err := claimed, claimErr
		if !c.cachedOnce && (claimErr != nil || claimed.Source != "walk") {
			v, err = c.resolve(c.cityPath, bdPath, bdTrustOpts{forceWalk: true})
		}
		if claimErr == nil && err == nil && claimed.AdmittedInventory != "" && (claimed.AdmittedInventory != v.AdmittedInventory || claimed.Match != v.Match) {
			how := "cached"
			if claimed.Vouched {
				how = "vouched for"
			}
			head := fmt.Sprintf("%s: %s was %s as %s, but its command tree %s", target.ScopeRoot, bdPath, how, bdAdmissionLabel(claimed), bdWalkedAsLabel(v))
			_, admitted := bdAdmissionFromVerdict(v)
			if !admitted {
				head += fmt.Sprintf("; differences from bd %s:", bdPinnedBuildLabel(bdVerdictClosest(v)))
			}
			lines := []string{head}
			if !admitted {
				lines = append(lines, bdDoctorDiffLines(v)...)
			}
			fail(lines...)
			continue
		}
		switch {
		case err != nil:
			fail(fmt.Sprintf("%s: %v", target.ScopeRoot, err))
		default:
			judge(target, bdPath, v)
		}
	}
	// An override record that names no judged binary as it is now is
	// stale: the binary was reinstalled or upgraded (another digest), or no
	// scope runs it. It admits nothing; it is shown so it can be removed.
	if !c.cacheOnly {
		for _, o := range overrides {
			if sum, ok := judged[o.BinaryPath]; ok && sum == o.SHA256 || !ok && resolved[o.BinaryPath] {
				continue // in use, or a scope's binary gc could not judge this run
			}
			warn = append(warn, bdDoctorStaleOverrideLine(c.cityPath, o, judged))
		}
	}
	if len(bad) > 0 {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("%d scope(s) run a bd whose command tree matches no pinned gc bd inventory, so gc bd refuses every command there", badScopes)
		bad = append(bad, overridden...)
		bad = append(bad, subset...)
		bad = append(bad, warn...)
		r.Details = bad
		r.FixHint = fmt.Sprintf("install a bd build gc supports: %s (each scope's details name the build its differences are from), or have the gc maintainers inventory this build", bdPinnedVersionList())
		return r
	}
	if len(overridden) > 0 {
		r.Status = doctor.StatusWarning
		r.Message = fmt.Sprintf("%d scope(s) run a bd build admitted only by an operator override; gc bd resolves against the series' pinned build and refuses the commands and flags the build changed", overrideScopes)
		if subsetScopes > 0 {
			r.Message += fmt.Sprintf("; %d more run a later build the pinned-subset rule admits", subsetScopes)
		}
		r.Details = append(append(append([]string(nil), overridden...), subset...), warn...)
		r.FixHint = fmt.Sprintf("an override admits one exact build: install %s for an exact match, or remove its entry from %s to revoke it", bdPinnedVersionList(), bdOverridePath(c.cityPath))
		return r
	}
	if len(subset) > 0 {
		r.Status = doctor.StatusWarning
		r.Message = fmt.Sprintf("%d scope(s) run a later bd build that gc admits because everything gc bd forwards is unchanged from a pinned build; gc bd resolves against that pinned build and refuses help for commands it has not vetted", subsetScopes)
		r.Details = append(append([]string(nil), subset...), warn...)
		r.FixHint = fmt.Sprintf("nothing is refused; for an exact match install %s, or have the gc maintainers inventory this build", bdPinnedVersionList())
		return r
	}
	if len(warn) > 0 {
		r.Status = doctor.StatusWarning
		r.Message = "every scope's bd matches a pinned gc bd inventory, but the vouch or override file needs attention"
		r.Details = warn
		r.FixHint = "`gc storage vouch-bd` walks the city's bd and rewrites the vouch file; remove a stale override's entry from " + bdOverridePath(c.cityPath)
		return r
	}
	r.Status = doctor.StatusOK
	r.Message = "every scope's bd matches a pinned gc bd inventory"
	if len(pending) > 0 {
		r.Message = fmt.Sprintf("pending: no verdict yet for %s (the first gc bd call or gc doctor walks it)", strings.Join(pending, ", "))
	}
	return r
}

// bdAdmissionLabel names how a verdict admitted its binary: "bd 1.4.2",
// "a later build of bd 1.5.0-rc.2" for a subset admission, or "an operator
// override of bd 1.5.0-rc.2".
func bdAdmissionLabel(v bdTrustVerdict) string {
	if v.Match == bdMatchOverride {
		return "an operator override of bd " + bdInventoryLabel(v.AdmittedInventory)
	}
	if v.Match == bdMatchSubset {
		return "a later build of bd " + bdInventoryLabel(v.AdmittedInventory)
	}
	return "bd " + bdInventoryLabel(v.AdmittedInventory)
}

// bdWalkedAsLabel says what a walk found: "matches bd 1.4.2", "is a later
// build of bd 1.5.0-rc.2", or "matches no pinned inventory".
func bdWalkedAsLabel(v bdTrustVerdict) string {
	if _, ok := bdAdmissionFromVerdict(v); !ok {
		return "matches no pinned inventory"
	}
	if v.Match == bdMatchSubset {
		return "is " + bdAdmissionLabel(v)
	}
	return "matches " + bdAdmissionLabel(v)
}

// bdDoctorSubsetDetails are a subset admission's doctor details: one line
// naming the scope, the binary and the pinned build gc bd resolves against,
// then what the binary changes from that build, up to bdDoctorDiffLimit
// lines (every kept one when verbose), then "(and N more)", then what the
// tripwire saw, if anything.
func bdDoctorSubsetDetails(scopeRoot, bdPath string, v bdTrustVerdict, verbose bool) []string {
	head := fmt.Sprintf("%s: %s is admitted as a later build of bd %s: everything gc bd forwards, and every word and flag bd's command lookup uses to reach it, is unchanged; gc bd resolves against bd %s and refuses help for commands it has not vetted; it differs from the pin in:", scopeRoot, bdBinaryLabel(v.Version, bdPath, v.SHA256), bdInventoryLabel(v.AdmittedInventory), bdInventoryLabel(v.AdmittedInventory))
	out := []string{head}
	var diffs []string
	total := 0
	if v.Subset != nil {
		diffs, total = v.Subset.Differences, v.Subset.DifferenceCount
	}
	limit := bdDoctorDiffLimit
	if verbose {
		limit = len(diffs)
	}
	for i, d := range diffs {
		if i >= limit {
			break
		}
		out = append(out, "  "+d)
	}
	if len(diffs) == 0 {
		out = append(out, "  (nothing gc bd's help walk can see)")
	}
	total = max(total, len(diffs))
	if more := total - min(limit, len(diffs)); more > 0 {
		hint := ""
		if !verbose && len(diffs) > limit {
			hint = "; gc doctor --verbose lists more"
		}
		out = append(out, fmt.Sprintf("  (and %d more%s)", more, hint))
	}
	return out
}

// bdDoctorOverrideDetails are an override admission's doctor details: one
// line naming the scope, the binary, the pinned build gc bd resolves
// against, and when, by whom and with what note the override was written;
// then the quarantine as this admission computed it (a changed default
// quarantines its whole command, which the line says), up to
// bdDoctorDiffLimit lines (every one when verbose), then "(and N more)";
// then what the tripwire saw, and the reasons recorded with the override.
func bdDoctorOverrideDetails(cityPath, scopeRoot, bdPath string, v bdTrustVerdict, a bdSplitAdmission, verbose bool) []string {
	written := ""
	if id, err := statBdBinary(bdPath); err == nil {
		if o, ok := findBdOverride(cityPath, id.Path, v.SHA256); ok {
			written = fmt.Sprintf(" (written %s by %s", o.WrittenAt.UTC().Format(time.RFC3339), o.WrittenBy)
			if o.Note != "" {
				written += fmt.Sprintf(", note %q", o.Note)
			}
			written += ")"
		}
	}
	lines := a.quarantine.lines()
	head := fmt.Sprintf("%s: %s is admitted by an operator override%s against bd %s; gc bd resolves against bd %s and refuses %d command(s) and flag(s) the build changed:", scopeRoot, bdBinaryLabel(v.Version, bdPath, v.SHA256), written, bdInventoryLabel(v.AdmittedInventory), bdInventoryLabel(v.AdmittedInventory), len(lines))
	out := []string{head}
	limit := bdDoctorDiffLimit
	if verbose {
		limit = len(lines)
	}
	for i, l := range lines {
		if i >= limit {
			break
		}
		out = append(out, "  "+l)
	}
	if len(lines) == 0 {
		out = append(out, "  (nothing: every difference is outside what gc bd forwards)")
	}
	if more := len(lines) - min(limit, len(lines)); more > 0 {
		out = append(out, fmt.Sprintf("  (and %d more; gc doctor --verbose lists them)", more))
	}
	if v.Subset != nil {
		for _, t := range v.Subset.Tripped {
			out = append(out, "  tripwire: "+t)
		}
		var reasons []string
		for _, f := range v.Subset.Failures {
			reasons = append(reasons, f.String())
		}
		out = append(out, "  why the pinned-subset rule refuses it: "+bdDiffSummary(reasons, len(reasons), bdRefusalDiffLimit))
	}
	return out
}

// bdDoctorStaleOverrideLine is a doctor warning for an override record that
// admits nothing: its path now holds another build (judged maps each judged
// binary's resolved path to its digest), or no scope of the city runs it.
func bdDoctorStaleOverrideLine(cityPath string, o bdOverride, judged map[string]string) string {
	if sum, ok := judged[o.BinaryPath]; ok {
		return fmt.Sprintf("the override for %s is for another build (sha256 %s, now %s): bd was reinstalled or upgraded, so it no longer applies; remove its entry from %s, or judge the new build with gc storage vouch-bd --override --dry-run --sha256 %s", o.BinaryPath, shortSHA(o.SHA256), shortSHA(sum), bdOverridePath(cityPath), sum)
	}
	return fmt.Sprintf("the override for %s (sha256 %s) names a binary no scope of this city runs, so it applies to nothing; remove its entry from %s", o.BinaryPath, shortSHA(o.SHA256), bdOverridePath(cityPath))
}

// bdDoctorRefusalDetails are a refused binary's doctor details: one line
// naming the scope, the binary's reported version, path and short sha256,
// and what failed, as bdRefusalSummary says it (a tree that matched a pin
// but failed identity or build info, a later build of a pinned series the
// pinned-subset rule refused, or a tree that matches no pin, with the
// closest pinned build); then, when the pinned-subset rule did not apply,
// one line saying why (bdSubsetGateLine); then its reasons
// (bdDoctorDiffLines), the tripwire's among them.
func bdDoctorRefusalDetails(scopeRoot, bdPath string, v bdTrustVerdict) []string {
	binary := bdBinaryLabel(v.Version, bdPath, v.SHA256)
	head := fmt.Sprintf("%s: %s matches no pinned gc bd inventory; differences from bd %s:", scopeRoot, binary, bdPinnedBuildLabel(bdVerdictClosest(v)))
	judged := bdflags.InventoryByName(v.Judged)
	switch {
	case v.TreeMatched && judged != nil && !judged.Enterprise():
		head = fmt.Sprintf("%s: %s has the commands of the pinned bd %s build, but gc cannot admit it:", scopeRoot, binary, bdPinnedBuildLabel(judged))
	case v.TreeMatched:
		head = fmt.Sprintf("%s: %s has the commands of a pinned bd build, but gc cannot admit it:", scopeRoot, binary)
	case bdSubsetRuleRefused(v) && judged != nil:
		head = fmt.Sprintf("%s: %s is judged as a later build of bd %s, and gc cannot admit it:", scopeRoot, binary, bdPinnedBuildLabel(judged))
	}
	out := []string{head}
	if line := bdSubsetGateLine(v); line != "" {
		out = append(out, "  "+line)
	}
	return append(out, bdDoctorDiffLines(v)...)
}

// bdSubsetGateLine says, in one line, why the pinned-subset rule did not
// apply to a refused binary, or "" when it did or the verdict does not say.
func bdSubsetGateLine(v bdTrustVerdict) string {
	if v.Subset == nil {
		return ""
	}
	switch v.Subset.Gate {
	case bdflags.SubsetGateEnterpriseBuild:
		return "(Enterprise builds are matched exactly only)"
	case bdflags.SubsetGateUnreadable:
		return "(gc cannot read the version it reports, so only an exact match admits it)"
	case bdflags.SubsetGateNoSeries:
		return "(gc pins no bd build of the series it reports, so only an exact match admits it)"
	case bdflags.SubsetGateBelowPin:
		return "(it reports a version below its series' pinned build, so only an exact match admits it)"
	case bdflags.SubsetGateUnsupported:
		return "(its series is matched exactly only)"
	}
	return ""
}

// bdDoctorDiffLines are a refusal verdict's differences, one detail line
// each, up to bdDoctorDiffLimit, then "(and N more)". A line never starts
// with a flag block's indentation.
func bdDoctorDiffLines(v bdTrustVerdict) []string {
	var out []string
	for i, d := range v.Diffs {
		if i >= bdDoctorDiffLimit {
			break
		}
		out = append(out, "  "+d)
	}
	total := max(v.DiffCount, len(v.Diffs))
	if more := total - len(out); more > 0 {
		out = append(out, fmt.Sprintf("  (and %d more)", more))
	}
	return out
}

func shortSHA(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}
	return sum
}

// bdUninventoriedEvent is recorded when a controller starts on a split city
// whose bd (city or rig scope) matches no pinned inventory: every gc bd
// command there will be refused, and a script that swallows the refusal
// would otherwise hide it.
const bdUninventoriedEvent = "gc_bd.uninventoried"

// bdInventoryStartFinding runs the bd-command-inventory check for a starting
// controller and returns the event to record, or nil when every scope's bd
// matches (or the city is not split). A warning — every bd matches, but the
// vouch file is unreadable — is no event: gc bd works there, and the doctor
// and gc start's warm-up print it.
func bdInventoryStartFinding(check *bdInventoryCheck) *events.Event {
	if check.cfg == nil || workStoreClassHolds(check.cfg) == nil {
		return nil
	}
	r := check.Run(&doctor.CheckContext{CityPath: check.cityPath})
	if r.Status != doctor.StatusError {
		return nil
	}
	payload, err := json.Marshal(struct {
		Details []string `json:"details"`
		FixHint string   `json:"fix_hint,omitempty"`
	}{r.Details, r.FixHint})
	if err != nil {
		payload = nil
	}
	return &events.Event{Type: bdUninventoriedEvent, Ts: time.Now().UTC(), Actor: "gc", Subject: check.Name(), Message: r.Message, Payload: payload}
}

// warnBdInventoryAtControllerStart records the gc_bd.uninventoried event
// when the city's bd matches no pinned inventory. It runs in the background
// and never blocks or fails a start (an uncached walk takes seconds); a
// single-store city pays nothing. The doctor check and gc start's warm-up
// print the same finding.
func warnBdInventoryAtControllerStart(cityPath string, cfg *config.City, rec events.Recorder) {
	if cfg == nil || workStoreClassHolds(cfg) == nil || rec == nil {
		return
	}
	go func() {
		defer func() { _ = recover() }() // best-effort: never take the controller down
		check := newBdInventoryCheck(cityPath, cfg)
		check.cachedOnce = true
		if ev := bdInventoryStartFinding(check); ev != nil {
			rec.Record(*ev)
		}
	}()
}
