package main

import (
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// workflowDrainStepsQuery selects the drain steps of the workflow rooted at
// rootID that fanned out convoyID, open or closed and from both tiers: by the
// time a step after the drain is claimable, the drain step is normally closed.
// Only drain controls carry gc.drain_parent_convoy_id (a drain's unit convoys
// carry gc.parent_convoy_id), so the two keys pick out exactly those drains.
func workflowDrainStepsQuery(rootID, convoyID string) beads.ListQuery {
	return beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:          rootID,
			beadmeta.DrainParentConvoyIDMetadataKey: convoyID,
		},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	}
}

// drainFannedOutItems reports whether any of drains fanned its convoy out into
// at least one item. Every drain control stamps gc.drain_parent_convoy_id and
// gc.drain_count when it expands, and closing the control keeps them; its
// manifest lists only the members that were open at expansion. A drain with
// rows therefore took live work from the convoy, so that work going terminal
// is the workflow's own progress, not input that was already done when the
// workflow was poured.
func drainFannedOutItems(drains []beads.Bead) bool {
	for _, drain := range drains {
		if count := strings.TrimSpace(drain.Metadata[beadmeta.DrainCountMetadataKey]); count != "" && count != "0" {
			return true
		}
	}
	return false
}
