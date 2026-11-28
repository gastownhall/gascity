package sling

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/graphv2"
)

// stampInputExclusions writes onto a graph.v2 recipe's root step the union of
// its authored gc.exclude_claimants, the input convoy's and every tracked
// member's, so the workflow root carries every restriction its input carried.
// molecule then hands the root's set to every bead it creates under the root.
// The value is written only when the union is non-empty.
//
// A convoy or membership read failure fails the sling: stamping nothing
// would silently drop the input's restriction. A member whose metadata cannot
// be parsed (a non-string exclusion) fails it too, naming the member. A
// dangling tracks edge contributes nothing.
func stampInputExclusions(recipe *formula.Recipe, store beads.WorkStore, vars map[string]string) error {
	if recipe == nil || len(recipe.Steps) == 0 {
		return nil
	}
	convoyID := strings.TrimSpace(vars[graphv2.ConvoyIDVar])
	if convoyID == "" {
		return nil
	}
	convoyBead, err := store.Get(convoyID)
	if err != nil {
		return fmt.Errorf("reading %s of input convoy %s: %w", beadmeta.ExcludeClaimantsMetadataKey, convoyID, err)
	}
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: store}, convoyID, false)
	if err != nil {
		return fmt.Errorf("reading %s of input convoy %s members: %w", beadmeta.ExcludeClaimantsMetadataKey, convoyID, err)
	}
	root := &recipe.Steps[0]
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
