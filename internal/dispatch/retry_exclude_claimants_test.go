package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// A retry attempt bead is the work a pool worker claims next, so it must keep
// the workflow's claimant exclusions (the AGENTS.md layering invariant). The
// clone path preserves non-ephemeral metadata wholesale, so the exclusion
// rides along; this pins that so a future cleanup of retryAttemptBead's
// metadata cannot silently drop it and hand an excluded identity the retry.
func TestRetryAttemptBeadCarriesClaimantExclusions(t *testing.T) {
	prev := beads.Bead{
		ID:     "gc-a",
		Title:  "build",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.StepIDMetadataKey:           "build",
			beadmeta.RootBeadIDMetadataKey:       "gc-root",
			beadmeta.RetryAttemptMetadataKey:     "1",
			beadmeta.ExcludeClaimantsMetadataKey: "alice,bob",
		},
	}
	clone := retryAttemptBead(prev, "gc-logical", "build.run.2", 2, (*config.City)(nil))
	if got := clone.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("retry attempt gc.exclude_claimants = %q, want %q", got, "alice,bob")
	}
}
