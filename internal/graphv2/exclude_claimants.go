package graphv2

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/formula"
)

// StampInputExclusions writes onto a graph.v2 recipe's root step the union of
// its authored gc.exclude_claimants, the input convoy's (vars[ConvoyIDVar])
// and every member the convoy tracks, closed members included, so the
// workflow root carries every restriction its input carried. molecule then
// hands the root's set to every bead it creates under the root. Every
// surface that launches a graph.v2 workflow over an input convoy calls it
// before instantiating: `gc sling` and `gc formula cook --attach`. The value
// is written only when the union is non-empty, and a recipe without an input
// convoy is left untouched.
//
// store is the work store that holds the input convoy and its membership.
// A convoy or membership read failure is returned: stamping nothing would
// silently drop the input's restriction. An input whose exclusion holds
// beadmeta.ExcludeEveryClaimant (how the store read edges render a stored value
// that is not a string) fails the launch too, naming the bead and its repair:
// every bead of the workflow would inherit the member, and no one could claim
// one. A dangling tracks edge contributes nothing.
func StampInputExclusions(recipe *formula.Recipe, store beads.WorkStore, vars map[string]string) error {
	if recipe == nil || len(recipe.Steps) == 0 {
		return nil
	}
	convoyID := strings.TrimSpace(vars[ConvoyIDVar])
	if convoyID == "" {
		return nil
	}
	convoyBead, err := store.Get(convoyID)
	if err != nil {
		return fmt.Errorf("reading %s of input convoy %s: %w", beadmeta.ExcludeClaimantsMetadataKey, convoyID, err)
	}
	// A closed member still restricts its claimants: which members a run
	// executes is the formula's business, not this union's.
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: store}, convoyID, true)
	if err != nil {
		return fmt.Errorf("reading %s of input convoy %s members: %w", beadmeta.ExcludeClaimantsMetadataKey, convoyID, err)
	}
	root := &recipe.Steps[0]
	if beadmeta.ExcludesEveryClaimant(root.Metadata) {
		return fmt.Errorf("formula root step %s: %s %q excludes every claimant, so no one could claim the workflow",
			root.ID, beadmeta.ExcludeClaimantsMetadataKey, root.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
	}
	if err := refuseInputExcludingEveryClaimant("input convoy", convoyBead); err != nil {
		return err
	}
	values := []string{root.Metadata[beadmeta.ExcludeClaimantsMetadataKey], convoyBead.Metadata[beadmeta.ExcludeClaimantsMetadataKey]}
	for _, member := range members {
		if convoycore.IsUnresolvedTrackedItem(member) {
			resolved, err := store.Get(member.ID)
			switch {
			case err == nil:
				member = resolved
			case errors.Is(err, beads.ErrNotFound):
				continue
			default:
				return fmt.Errorf("reading %s of input convoy %s member %s: %w", beadmeta.ExcludeClaimantsMetadataKey, convoyID, member.ID, err)
			}
		}
		if err := refuseInputExcludingEveryClaimant("input convoy "+convoyID+" member", member); err != nil {
			return err
		}
		values = append(values, member.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
	}
	union := beadmeta.UnionExcludedClaimants(values...)
	if union == "" {
		return nil
	}
	if root.Metadata == nil {
		root.Metadata = make(map[string]string, 1)
	}
	root.Metadata[beadmeta.ExcludeClaimantsMetadataKey] = union
	return nil
}

// refuseInputExcludingEveryClaimant returns the launch refusal for an input
// bead whose gc.exclude_claimants excludes every claimant, naming the bead, the
// value its store read and the repair, or nil when it names claimants only.
func refuseInputExcludingEveryClaimant(role string, bead beads.Bead) error {
	if !beadmeta.ExcludesEveryClaimant(bead.Metadata) {
		return nil
	}
	key := beadmeta.ExcludeClaimantsMetadataKey
	return fmt.Errorf("%s %s: %s %q excludes every claimant (a stored value that is not a string reads as %q), "+
		"so no one could claim the workflow; set it to the identities to exclude "+
		"(bd update %s --set-metadata %s=<identities>) or remove it (bd update %s --unset-metadata %s)",
		role, bead.ID, key, bead.Metadata[key], beadmeta.ExcludeEveryClaimant, bead.ID, key, bead.ID, key)
}
