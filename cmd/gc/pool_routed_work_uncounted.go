package main

import (
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// RoutedWorkUncountedGap names one pool template held at zero desired
// sessions while open, unassigned work routed to it is structurally invisible
// to its demand, and counts that work. It is observability only: the
// build that finds a gap changes no count because of it.
type RoutedWorkUncountedGap struct {
	Template string
	// HiddenFromReady counts step and molecule rows: formula scaffolding the
	// Ready read never returns, so no default probe counts it.
	HiddenFromReady int
	// SampleBeadID, SampleBeadType and SampleStoreRef describe the first
	// counted row in collection order.
	SampleBeadID   string
	SampleBeadType string
	SampleStoreRef string
}

// routedWorkUncountedGaps classifies in's open unassigned routed rows against
// the templates eligible to report one, in template order. A template is
// eligible when it has a default-probe target this build, none of its demand
// reads is partial, it can hold a pool session, and poolDesired holds it at
// zero. A row counts toward an eligible template its route resolves to when
// it is not control work (openControlDispatcherDemand's) and its type is step
// or molecule. A Ready-visible row never counts: whatever kept it uncounted
// (a blocker, a deferral, a guard) is a reason the work is waiting, not a
// blind spot.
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
		if agent := findAgentByTemplate(cfg, template); agent == nil || !agent.SupportsGenericEphemeralSessions() {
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
		if !isScaffoldingType(b.Type) {
			continue
		}
		var ref string
		if i < len(in.UnassignedRoutedRefs) {
			ref = in.UnassignedRoutedRefs[i]
		}
		gap := gaps[template]
		if gap == nil {
			gap = &RoutedWorkUncountedGap{Template: template, SampleBeadID: b.ID, SampleBeadType: b.Type, SampleStoreRef: ref}
			gaps[template] = gap
		}
		gap.HiddenFromReady++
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

// defaultProbeRefsByTemplate is each template's default-probe store keys.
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
		refs[target.storeKey] = struct{}{}
	}
	return out
}
