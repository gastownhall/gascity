package main

import (
	"cmp"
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
	// SampleBeadID, SampleBeadType and SampleStoreRef describe the counted
	// row with the least store ref, then bead ID: the same row for the same
	// rows, whatever order a cached List returned them in. A row several legs
	// listed takes the least of their refs.
	SampleBeadID   string
	SampleBeadType string
	SampleStoreRef string
}

// add counts row b, read from the store ref, in its class, and makes it the
// sample when it is the first row counted or sorts before the sample.
func (g *RoutedWorkUncountedGap) add(b beads.Bead, ref string, hidden bool) {
	first := g.HiddenFromReady+g.OutsideProbeLegs == 0
	if hidden {
		g.HiddenFromReady++
	} else {
		g.OutsideProbeLegs++
	}
	if first || cmp.Or(strings.Compare(ref, g.SampleStoreRef), strings.Compare(b.ID, g.SampleBeadID)) < 0 {
		g.SampleBeadID, g.SampleBeadType, g.SampleStoreRef = b.ID, b.Type, ref
	}
}

// routedWorkUncountedGaps classifies in's open unassigned routed rows against
// the templates eligible to report one (routedWorkUncountedEligible), in
// template order. It names none when storePartial: the pass's assigned-work
// or session census read was partial, which can drop a pool's live work from
// poolDesired, so the pass does not trust a zero there. A row counts once
// (routedWorkUncountedRows) toward an eligible template its route resolves to
// when it is not control work (openControlDispatcherDemand's) and either its
// type is step or molecule, or it is Ready-visible and no leg that listed it
// is one of the template's probe legs. A Ready-visible row inside a probed leg
// never counts: whatever kept it uncounted (a blocker, a deferral, a guard) is
// a reason the work is waiting, not a blind spot.
func routedWorkUncountedGaps(cfg *config.City, in collectedDemand, poolDesired map[string]int, storePartial bool) []RoutedWorkUncountedGap {
	if cfg == nil || storePartial || in.UnassignedRoutedPartial {
		return nil
	}
	eligible := routedWorkUncountedEligible(cfg, in, poolDesired)
	if len(eligible) == 0 {
		return nil
	}
	gaps := make(map[string]*RoutedWorkUncountedGap)
	for _, row := range routedWorkUncountedRows(cfg, in, eligible) {
		hidden := isScaffoldingType(row.bead.Type)
		outside := !beads.IsReadyExcludedType(row.bead.Type) && row.ref != "" && !row.probed
		if !hidden && !outside {
			continue
		}
		gap := gaps[row.template]
		if gap == nil {
			gap = &RoutedWorkUncountedGap{Template: row.template}
			gaps[row.template] = gap
		}
		gap.add(row.bead, row.ref, hidden)
	}
	out := make([]RoutedWorkUncountedGap, 0, len(gaps))
	for _, gap := range gaps {
		out = append(out, *gap)
	}
	slices.SortFunc(out, func(a, b RoutedWorkUncountedGap) int { return strings.Compare(a.Template, b.Template) })
	return out
}

// uncountedRow is one routed bead an eligible template serves, folded over
// every leg that listed it.
type uncountedRow struct {
	template string
	bead     beads.Bead
	// ref is the least non-empty store ref a leg listed the bead under.
	ref string
	// probed reports that one of those legs is one of the template's
	// default-probe legs.
	probed bool
}

// routedWorkUncountedRows folds in's routed rows into one row per template and
// bead ID, in collection order, skipping control work and rows no eligible
// template serves. Legs over one backing store list the same bead once each:
// a rig store aliasing the city DB as a distinct Store (a legacy shared file
// store, or a rig whose bd walk-up reaches the city DB). Bead IDs are unique
// within a deployment, the premise the default probe's own cross-leg dedupe
// rests on, so each folded row is one bead, counted once.
func routedWorkUncountedRows(cfg *config.City, in collectedDemand, eligible map[string]struct{}) []uncountedRow {
	type rowKey struct{ template, id string }
	index := make(map[rowKey]int)
	var rows []uncountedRow
	for i, b := range in.UnassignedRouted {
		if beadmeta.IsControlKind(strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey])) {
			continue
		}
		template, ok := demandServableForTemplates(cfg, b, eligible)
		if !ok {
			continue
		}
		key := rowKey{template: template, id: b.ID}
		j, seen := index[key]
		if !seen {
			j = len(rows)
			index[key] = j
			rows = append(rows, uncountedRow{template: template, bead: b})
		}
		var ref string
		if i < len(in.UnassignedRoutedRefs) {
			ref = in.UnassignedRoutedRefs[i]
		}
		if ref == "" {
			continue
		}
		row := &rows[j]
		row.probed = row.probed || probesStore(in.DefaultProbeRefs[template], ref)
		if row.ref == "" || ref < row.ref {
			row.ref = ref
		}
	}
	return rows
}

// routedWorkUncountedEligible is the templates that may report a gap: each
// has a default-probe target this build, none of its demand reads is
// partial, its resolved max_active_sessions (agent, then rig, then workspace)
// is not 0, and poolDesired holds it at zero.
func routedWorkUncountedEligible(cfg *config.City, in collectedDemand, poolDesired map[string]int) map[string]struct{} {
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
	return eligible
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
