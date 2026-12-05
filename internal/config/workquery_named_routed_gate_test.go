package config

import (
	"strings"
	"testing"
)

// C2 defect (ga-6wkhl): a named session never discovered work routed to its own
// claim identity. buildWorkQuery's routed (pool-demand) tier sits behind an
// origin gate that exit-0s for any non-ephemeral GC_SESSION_ORIGIN, so a named
// session (GC_SESSION_ORIGIN=named) short-circuited before probe_pool_demand and
// the frontier bead routed_to=<self>/assignee="" was never a claim candidate.
// The live specimen was olivia: GC_SESSION_ORIGIN=named, GC_ALIAS=olivia,
// poolDemandTarget()=olivia, frontier bead routed_to=olivia. The assigned tier is
// ungated, which is why assignee=olivia work always worked.
//
// The fix widens both origin gates (the plain gate used by the split-tier
// EffectiveRoutedPoolQuery and the graph-anchor-fallback gate used by the
// combined EffectiveWorkQuery) so a non-ephemeral session continues to the
// routed tier when the probe target equals its own claim identity ($1 ==
// GC_ALIAS) and only then. Identity alignment: poolDemandTarget() ($1),
// RoutedToIdentity() (the claim-match primary route target), and GC_ALIAS all
// resolve to the same raw QualifiedName() for a plain named session, so the
// gate-admit identity equals the claim-match identity.

// fakeBDSelfRoutedFrontier returns a fake bd whose only ready work is a single
// unassigned bead routed to route, served to any ready read that probes
// gc.routed_to=route. Every other verb is empty, so the assigned and
// migration/ephemeral tiers all miss — the bead is discoverable ONLY through the
// routed (pool-demand) tier keyed on gc.routed_to=route. That isolates the
// origin gate: if the routed tier never runs, the bead never surfaces.
func fakeBDSelfRoutedFrontier(route, beadID string) string {
	return fakeBDRoutedFrontier(route, beadID, "", routedReadGlob(route))
}

// routedReadGlob is the sh `case` pattern for a `bd ready` argv that probes
// gc.routed_to=route, whatever else the read carries. Matching the field alone
// keeps the fakes independent of the order PoolDemandServeRules.ShellArgs()
// happens to render the serve flags in — which flags the routed read carries,
// and that they follow the route predicate immediately, are pinned against the
// production rendering by TestWorkQueryGolden,
// TestPoolDemandPredicateSharedWithWorkQuery and
// TestBdReadyPoolDemandShellExcludesDispatchHoldLabels.
func routedReadGlob(route string) string {
	return `*"--metadata-field gc.routed_to=` + route + `"*`
}

// fakeBDRoutedFrontier is this package's single `bd ready` fake for routed-tier
// tests: one unassigned bead routed to route, served to reads whose argv matches
// serveGlob, with an optional earlier skipGlob arm that is always answered empty.
// All other verbs and all non-matching reads are empty.
//
// The two globs are what let one fake cover every routed-tier regime this
// package pins: a self-route serve (skipGlob empty), and an over-claim control
// that inverts it — skipGlob naming the seat's own route so only a read that
// does NOT key on that identity reaches serveGlob and surfaces foreign work.
func fakeBDRoutedFrontier(route, beadID, skipGlob, serveGlob string) string {
	skipArm := ""
	if skipGlob != "" {
		skipArm = "      " + skipGlob + ")\n        printf '[]'\n        ;;\n"
	}
	return `#!/bin/sh
set -eu
case "$1" in
  ready)
    case "$*" in
` + skipArm + `      ` + serveGlob + `)
        printf '[{"id":"` + beadID + `","status":"open","assignee":"","metadata":{"gc.routed_to":"` + route + `"}}]'
        ;;
      *)
        printf '[]'
        ;;
    esac
    ;;
  *)
    printf '[]'
    ;;
esac
`
}

// TestEffectiveWorkQueryNamedSessionSurfacesSelfRoutedWork is the primary RED pin
// for the C2 defect: the combined work query (graph-anchor-fallback gate) must
// surface a named session's own routed, unassigned work. Fails on the pre-fix
// gate, which exit-0s for GC_SESSION_ORIGIN=named before probe_pool_demand.
func TestEffectiveWorkQueryNamedSessionSurfacesSelfRoutedWork(t *testing.T) {
	a := Agent{Name: "olivia"}
	out := runEffectiveWorkQuery(t, a, map[string]string{
		"GC_SESSION_ORIGIN": "named",
		"GC_ALIAS":          "olivia",
	}, fakeBDSelfRoutedFrontier("olivia", "gcg-frontier"))
	if !strings.Contains(out, "gcg-frontier") {
		t.Fatalf("named session (origin=named, alias=olivia) did not surface its own routed unassigned work.\nEffectiveWorkQuery output = %q\nwant candidate gcg-frontier", out)
	}
}

// TestEffectiveRoutedPoolQueryNamedSessionSurfacesSelfRoutedWork is the RED pin
// for the split-tier prompt path (plain gate via routedPoolWorkQueryProbeScript).
// A pack that spells out the routed-pool tier as its own prompt slot hit the same
// deadlock; the plain gate must admit self-target work too.
func TestEffectiveRoutedPoolQueryNamedSessionSurfacesSelfRoutedWork(t *testing.T) {
	a := Agent{Name: "olivia"}
	out := runShellWithFakeBd(t, a.EffectiveRoutedPoolQuery(), map[string]string{
		"GC_SESSION_ORIGIN": "named",
		"GC_ALIAS":          "olivia",
	}, fakeBDSelfRoutedFrontier("olivia", "gcg-frontier"))
	if !strings.Contains(out, "gcg-frontier") {
		t.Fatalf("named session split-tier routed-pool query did not surface self-routed work.\nEffectiveRoutedPoolQuery output = %q\nwant gcg-frontier", out)
	}
}

// TestEffectiveWorkQueryEphemeralSessionStillSurfacesRoutedWork is the control
// for the positive pins: a pool seat (GC_SESSION_ORIGIN=ephemeral) already
// discovered routed work and must keep doing so. Green before and after; if it
// ever reddens, the fix broke the untouched ephemeral arm rather than the named
// arm.
func TestEffectiveWorkQueryEphemeralSessionStillSurfacesRoutedWork(t *testing.T) {
	a := Agent{Name: "olivia"}
	out := runEffectiveWorkQuery(t, a, map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
	}, fakeBDSelfRoutedFrontier("olivia", "gcg-frontier"))
	if !strings.Contains(out, "gcg-frontier") {
		t.Fatalf("ephemeral session lost routed discovery (untouched arm regressed): %q", out)
	}
}

// TestEffectiveWorkQueryNamedSessionDoesNotSurfaceOtherPoolRoutedWork guards the
// over-claim boundary: a named identity that ALSO backs a pool (PoolName set) has
// poolDemandTarget()=PoolName, so its probe target is the POOL, not its own claim
// identity (GC_ALIAS). The self-target admit must NOT fire — else the session
// would claim work routed to a different (pool) queue. This is the sentinel for
// the "delete the whole gate" mutation.
func TestEffectiveWorkQueryNamedSessionDoesNotSurfaceOtherPoolRoutedWork(t *testing.T) {
	a := Agent{Name: "olivia", PoolName: "crew"}
	out := runEffectiveWorkQuery(t, a, map[string]string{
		"GC_SESSION_ORIGIN": "named",
		"GC_ALIAS":          "olivia",
	}, fakeBDSelfRoutedFrontier("crew", "crew-bead"))
	if strings.Contains(out, "crew-bead") {
		t.Fatalf("named+pool hybrid over-claimed pool-routed work through the self-target admit (target=crew != alias=olivia must stay gated): %q", out)
	}
}

// TestEffectiveWorkQueryNamedSessionWithoutAliasStaysGated pins fail-closed
// behavior: origin=named but no GC_ALIAS in the environment. The [ -n "$GC_ALIAS" ]
// guard keeps the routed tier gated rather than admitting generic
// pool-demand-shaped discovery under no identity.
func TestEffectiveWorkQueryNamedSessionWithoutAliasStaysGated(t *testing.T) {
	a := Agent{Name: "olivia"}
	out := runEffectiveWorkQuery(t, a, map[string]string{
		"GC_SESSION_ORIGIN": "named",
		// GC_ALIAS deliberately unset.
	}, fakeBDSelfRoutedFrontier("olivia", "gcg-frontier"))
	if strings.Contains(out, "gcg-frontier") {
		t.Fatalf("named session with empty GC_ALIAS admitted routed discovery; must fail closed: %q", out)
	}
}

// TestEffectiveWorkQueryNamedSessionStillFindsAssignedWork is the control proving
// the ungated assigned (crash-recovery) tier is untouched: assignee=<self> work
// is served regardless of origin, which is why the defect only ever hid routed,
// unassigned work.
func TestEffectiveWorkQueryNamedSessionStillFindsAssignedWork(t *testing.T) {
	a := Agent{Name: "olivia"}
	out := runEffectiveWorkQuery(t, a, map[string]string{
		"GC_SESSION_ORIGIN": "named",
		"GC_ALIAS":          "olivia",
	}, `#!/bin/sh
set -eu
case "$1" in
  list)
    case "$*" in
      *"--assignee=olivia"*)
        printf '[{"id":"assigned-bead","status":"in_progress","assignee":"olivia","metadata":{"gc.routed_to":"olivia"}}]'
        ;;
      *) printf '[]' ;;
    esac
    ;;
  show)
    printf '[{"id":"assigned-bead","dependencies":[]}]'
    ;;
  ready|query)
    printf '[]'
    ;;
  *)
    printf '[]'
    ;;
esac
`)
	if !strings.Contains(out, "assigned-bead") {
		t.Fatalf("named session lost its ungated assigned (crash-recovery) tier: %q", out)
	}
}

// TestOriginGatesAdmitOnlySelfTargetOrClaimsRoutedWork is the per-clause
// mutation pin on the generated gate strings themselves. Both origin gates must:
//   - keep the ephemeral / no-origin arm a plain fall-through (pool seats and the
//     reconciler's session-less demand detection are unchanged), and
//   - admit a non-ephemeral session's routed tier only when both the alias is set
//     and the probe target equals it ([ -n "$GC_ALIAS" ] && [ "$1" = "$GC_ALIAS" ]),
//     or when the session claims routed work ([ "$GC_CLAIMS_ROUTED_WORK" = true ]),
//     the self-target pair first so that sh's left-to-right && and || keep it
//     grouped.
//
// The graph-anchor variant must additionally still emit a remembered assigned
// workflow anchor on the GATED path so a named holder's launch anchor is not
// dropped when it is not probing self-routed demand.
func TestOriginGatesAdmitOnlySelfTargetOrClaimsRoutedWork(t *testing.T) {
	plain := poolDemandOriginGateScript()
	anchor := poolDemandOriginGateScriptWithGraphAnchorFallback()
	const admit = `*) [ -n "$GC_ALIAS" ] && [ "$1" = "$GC_ALIAS" ] || [ "$GC_CLAIMS_ROUTED_WORK" = true ] || `
	const unchangedArm = `case "$GC_SESSION_ORIGIN" in ephemeral|"") ;; `

	for name, gate := range map[string]string{"plain": plain, "graph-anchor": anchor} {
		if !strings.Contains(gate, admit) {
			t.Fatalf("%s origin gate lost the admit clauses %q: %q", name, admit, gate)
		}
		if !strings.HasPrefix(gate, unchangedArm) {
			t.Fatalf("%s origin gate changed the ephemeral/no-origin fall-through arm: %q", name, gate)
		}
	}
	if !strings.Contains(anchor, "gc_assigned_workflow_anchor_json") {
		t.Fatalf("graph-anchor origin gate dropped the assigned-anchor fallback on the gated path: %q", anchor)
	}
}

// TestPoolDemandQueryHasNoOriginGate pins the constraint that the origin gate
// lives ONLY on the claim-discovery paths (work + routed pool). The reconciler
// scale-check (buildPoolDemandQuery -> poolDemandCountShell) must never carry it,
// so widening the gate cannot move a pool scale decision. The golden fixtures pin
// the exact PoolDemand bytes; this states the invariant directly.
func TestPoolDemandQueryHasNoOriginGate(t *testing.T) {
	topos := []QueryTopology{
		{},
		{Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility105}},
		{FederatedReady: true},
	}
	for _, a := range []Agent{{Name: "olivia"}, {Name: "worker", PoolName: "crew"}} {
		for _, topo := range topos {
			q := a.EffectivePoolDemandQueryFor(topo)
			if strings.Contains(q, "GC_SESSION_ORIGIN") {
				t.Fatalf("pool-demand query carries the origin gate: %q", q)
			}
			if strings.Contains(q, "GC_ALIAS") {
				t.Fatalf("pool-demand query references GC_ALIAS: %q", q)
			}
		}
	}
}

// TestOriginGatesAdmitAClaimsRoutedWorkManualSession is #5009's gate: a
// configured-agent API session runs with GC_SESSION_ORIGIN=manual (the
// controller keeps its lifecycle manual) and an adhoc GC_ALIAS that is not the
// probe target, so neither the ephemeral arm nor the self-target admit fires.
// Its server-stamped claims_routed_work marker reaches the gate as
// GC_CLAIMS_ROUTED_WORK=true, which admits it to the routed tier of both the
// combined and the split-tier query; any other value keeps the manual
// exclusion.
func TestOriginGatesAdmitAClaimsRoutedWorkManualSession(t *testing.T) {
	a := Agent{Name: "worker"}
	queries := map[string]string{"combined": a.EffectiveWorkQuery(), "split-tier": a.EffectiveRoutedPoolQuery()}
	for _, tc := range []struct {
		claims string
		want   bool
	}{{"true", true}, {"", false}, {"false", false}, {"1", false}} {
		for name, q := range queries {
			t.Run(name+"/claims="+tc.claims, func(t *testing.T) {
				out := runShellWithFakeBd(t, q, map[string]string{
					"GC_SESSION_ORIGIN":     "manual",
					"GC_ALIAS":              "worker-adhoc-a9a54b3960",
					"GC_CLAIMS_ROUTED_WORK": tc.claims,
				}, fakeBDSelfRoutedFrontier("worker", "pool-work"))
				if got := strings.Contains(out, "pool-work"); got != tc.want {
					t.Fatalf("GC_CLAIMS_ROUTED_WORK=%q: routed work surfaced = %v, want %v; output %q", tc.claims, got, tc.want, out)
				}
			})
		}
	}
}
