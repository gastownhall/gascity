package main

import (
	"fmt"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// workflowDrainRecordLister is the read the drain-record lookup makes of the
// workflow's graph half: one List over both tiers, closed steps included.
type workflowDrainRecordLister interface {
	List(query beads.ListQuery) ([]beads.Bead, error)
}

// workflowRootDrainedConvoy reports whether a drain step of the workflow
// rooted at rootID fanned convoyID out into at least one item: a step of that
// root carrying gc.drain_parent_convoy_id=convoyID whose gc.drain_count is
// other than 0. Such a convoy is the workflow's own work in progress — the
// drain took on its live members, so the members going terminal is the
// drain's progress, not proof the workflow has nothing left to do
// (gastownhall/gascity#9325). Only drain controls carry
// gc.drain_parent_convoy_id (unit convoys use gc.parent_convoy_id), so the
// two-key match selects exactly this root's drains of this convoy. Closed
// steps are included: by the time a later step is claimable, the drain step
// is normally closed, and its record survives the close.
func workflowRootDrainedConvoy(graph workflowDrainRecordLister, rootID, convoyID string) (bool, error) {
	steps, err := graph.List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:          rootID,
			beadmeta.DrainParentConvoyIDMetadataKey: convoyID,
		},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return false, fmt.Errorf("listing drain records of workflow %s over convoy %s: %w", rootID, convoyID, err)
	}
	for _, step := range steps {
		if step.Metadata[beadmeta.DrainCountMetadataKey] != "0" {
			return true, nil
		}
	}
	return false, nil
}
