package main

import (
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/storeref"
)

// RoutedWorkUncountedGap names one pool template held at zero desired
// sessions while open, unassigned work routed to it is structurally invisible
// to its demand, and counts that work by class. It is observability only: the
// build that finds a gap changes no count because of it.
type RoutedWorkUncountedGap struct {
	Template string
	// HiddenFromReady counts step and molecule rows: formula scaffolding the
	// Ready read never returns, so no default probe counts it.
	HiddenFromReady int
	// OutsideProbeLegs counts Ready-visible rows in a store none of the
	// template's default-probe legs read.
	OutsideProbeLegs int
	// SampleBeadID, SampleBeadType and SampleStoreRef describe the first
	// counted row in collection order.
	SampleBeadID   string
	SampleBeadType string
	SampleStoreRef string
}

// routedWorkUncountedGaps classifies in's open unassigned routed rows against
// the templates eligible to report one, in template order. A template is
// eligible when it has a default-probe target this build, none of its demand
// reads is partial, its resolved max_active_sessions (agent, then rig, then
// workspace) is not 0, and poolDesired holds it at zero. A row counts toward
// an eligible template its route resolves to when it is not control work
// (openControlDispatcherDemand's) and either its type is step or molecule, or
// it is Ready-visible and read from a store none of the template's probe legs
// read. A Ready-visible row inside a probed leg never counts: whatever kept it
// uncounted (a blocker, a deferral, a guard) is a reason the work is waiting,
// not a blind spot.
func routedWorkUncountedGaps(cfg *config.City, in collectedDemand, poolDesired map[string]int) []RoutedWorkUncountedGap {
	if cfg == nil || in.UnassignedRoutedPartial {
		return nil
	}
	eligible := make(map[string]struct{})
	for template, refs := range in.DefaultProbeRefs {
		if len(refs) == 0 || poolDesired[template] != 0 ||
			in.CustomPartials[template] || in.DefaultPartials[template] || in.NamedPartials[template] {
			continue
		}
		agent := findAgentByTemplate(cfg, template)
		if agent == nil {
			continue
		}
		if m := agent.ResolvedMaxActiveSessions(cfg); m != nil && *m == 0 {
			continue
		}
		eligible[template] = struct{}{}
	}
	if len(eligible) == 0 {
		return nil
	}
	gaps := make(map[string]*RoutedWorkUncountedGap)
	for i, b := range in.UnassignedRouted {
		if beadmeta.IsControlKind(strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey])) {
			continue
		}
		template, ok := demandServableForTemplates(cfg, b, eligible)
		if !ok {
			continue
		}
		var ref string
		if i < len(in.UnassignedRoutedRefs) {
			ref = in.UnassignedRoutedRefs[i]
		}
		hidden := isScaffoldingType(b.Type)
		outside := !beads.IsReadyExcludedType(b.Type) && ref != "" && !probesStore(in.DefaultProbeRefs[template], ref)
		if !hidden && !outside {
			continue
		}
		gap := gaps[template]
		if gap == nil {
			gap = &RoutedWorkUncountedGap{Template: template, SampleBeadID: b.ID, SampleBeadType: b.Type, SampleStoreRef: ref}
			gaps[template] = gap
		}
		if hidden {
			gap.HiddenFromReady++
		} else {
			gap.OutsideProbeLegs++
		}
	}
	out := make([]RoutedWorkUncountedGap, 0, len(gaps))
	for _, gap := range gaps {
		out = append(out, *gap)
	}
	slices.SortFunc(out, func(a, b RoutedWorkUncountedGap) int { return strings.Compare(a.Template, b.Template) })
	return out
}

// isScaffoldingType reports the Ready-excluded types a formula materializes
// as scaffolding (beads.IsReadyExcludedType), which a route can still name.
func isScaffoldingType(t string) bool {
	return (t == "step" || t == "molecule") && beads.IsReadyExcludedType(t)
}

// probesStore reports whether refs, a template's default-probe store keys,
// include the store a row was read from.
func probesStore(refs map[string]struct{}, rowRef string) bool {
	_, ok := refs[normalizeDemandStoreRef(rowRef)]
	return ok
}

// defaultProbeRefsByTemplate is each template's default-probe store keys,
// normalized onto the vocabulary normalizeDemandStoreRef gives a row's store
// ref: "city" for the city and its class-binding legs, "rig:<name>" for a
// rig.
func defaultProbeRefsByTemplate(targets []defaultScaleCheckTarget) map[string]map[string]struct{} {
	var out map[string]map[string]struct{}
	for _, target := range targets {
		if target.template == "" {
			continue
		}
		if out == nil {
			out = make(map[string]map[string]struct{})
		}
		refs := out[target.template]
		if refs == nil {
			refs = make(map[string]struct{})
			out[target.template] = refs
		}
		refs[normalizeProbeStoreKey(target.storeKey)] = struct{}{}
	}
	return out
}

// normalizeProbeStoreKey normalizes a default-probe target's storeKey. The
// cold-wake probe names a rig leg by its bare rig name (buildDemandTargets'
// activeStores); every other key is already a store ref.
func normalizeProbeStoreKey(key string) string {
	key = strings.TrimSpace(key)
	switch {
	case key == "city", strings.HasPrefix(key, "city:"), strings.HasPrefix(key, "rig:"), storeref.IsClassRef(key):
		return normalizeDemandStoreRef(key)
	default:
		return "rig:" + key
	}
}
