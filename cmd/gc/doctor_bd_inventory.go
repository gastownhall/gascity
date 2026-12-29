package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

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
// gc doctor walks each distinct binary once per run, so neither a forged
// vouch nor a forged cache row survives it; a walked verdict that differs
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

func (c *bdInventoryCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name()}
	if c.cfg == nil || workStoreClassHolds(c.cfg) == nil {
		r.Status = doctor.StatusOK
		r.Message = "single-store city: gc bd forwards every command, whatever the bd build"
		return r
	}
	var bad, warn, pending []string
	badScopes := 0
	fail := func(lines ...string) {
		badScopes++
		bad = append(bad, lines...)
	}
	if _, err := loadBdVouches(c.cityPath); err != nil {
		warn = append(warn, fmt.Sprintf("the vouch file is ignored: %v (gc storage vouch-bd rewrites it)", err))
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
		seen[key] = true
		if c.cacheOnly {
			v, err := c.resolve(c.cityPath, bdPath, bdTrustOpts{cacheOnly: true})
			switch {
			case errors.Is(err, errBdVerdictPending):
				pending = append(pending, bdPath)
			case err != nil:
				fail(fmt.Sprintf("%s: %v", target.ScopeRoot, err))
			case v.Inventory == "":
				fail(bdDoctorRefusalDetails(target.ScopeRoot, bdPath, v)...)
			}
			continue
		}
		// What the cache or a vouch claims, then (in gc doctor) a real walk,
		// unless the claim was itself one.
		claimed, claimErr := c.resolve(c.cityPath, bdPath, bdTrustOpts{})
		v, err := claimed, claimErr
		if !c.cachedOnce && (claimErr != nil || claimed.Source != "walk") {
			v, err = c.resolve(c.cityPath, bdPath, bdTrustOpts{forceWalk: true})
		}
		if claimErr == nil && err == nil && claimed.Inventory != "" && claimed.Inventory != v.Inventory {
			how := "cached"
			if claimed.Vouched {
				how = "vouched for"
			}
			head := fmt.Sprintf("%s: %s was %s as bd %s, but its command tree matches %s", target.ScopeRoot, bdPath, how, bdInventoryLabel(claimed.Inventory), orNone(v.Inventory))
			if v.Inventory == "" {
				head += fmt.Sprintf("; differences from bd %s:", bdPinnedBuildLabel(bdVerdictClosest(v)))
			}
			lines := []string{head}
			if v.Inventory == "" {
				lines = append(lines, bdDoctorDiffLines(v)...)
			}
			fail(lines...)
			continue
		}
		switch {
		case err != nil:
			fail(fmt.Sprintf("%s: %v", target.ScopeRoot, err))
		case v.Inventory == "":
			fail(bdDoctorRefusalDetails(target.ScopeRoot, bdPath, v)...)
		}
	}
	if len(bad) > 0 {
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("%d scope(s) run a bd whose command tree matches no pinned gc bd inventory, so gc bd refuses every command there", badScopes)
		bad = append(bad, warn...)
		r.Details = bad
		r.FixHint = fmt.Sprintf("install a bd build gc supports: %s (each scope's details name the build its differences are from), or have the gc maintainers inventory this build", bdPinnedVersionList())
		return r
	}
	if len(warn) > 0 {
		r.Status = doctor.StatusWarning
		r.Message = "every scope's bd matches a pinned gc bd inventory, but the vouch file is unreadable"
		r.Details = warn
		r.FixHint = "`gc storage vouch-bd` walks the city's bd and rewrites the vouch file"
		return r
	}
	r.Status = doctor.StatusOK
	r.Message = "every scope's bd matches a pinned gc bd inventory"
	if len(pending) > 0 {
		r.Message = fmt.Sprintf("pending: no verdict yet for %s (the first gc bd call or gc doctor walks it)", strings.Join(pending, ", "))
	}
	return r
}

// orNone names the pinned build a verdict matched by its version, or "no
// pinned inventory".
func orNone(s string) string {
	if s == "" {
		return "no pinned inventory"
	}
	return "bd " + bdInventoryLabel(s)
}

// bdDoctorRefusalDetails are a refused binary's doctor details: one line
// naming the scope, the binary's reported version, path and short sha256,
// and the closest pinned build, then its differences (bdDoctorDiffLines).
func bdDoctorRefusalDetails(scopeRoot, bdPath string, v bdTrustVerdict) []string {
	head := fmt.Sprintf("%s: %s matches no pinned gc bd inventory; differences from bd %s:", scopeRoot, bdBinaryLabel(v.Version, bdPath, v.SHA256), bdPinnedBuildLabel(bdVerdictClosest(v)))
	return append([]string{head}, bdDoctorDiffLines(v)...)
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
