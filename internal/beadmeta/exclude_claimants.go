package beadmeta

import (
	"slices"
	"sort"
	"strings"
)

// ExcludeClaimantsMetadataKey (gc.exclude_claimants, declared in keys.go)
// names, comma-separated, the fully qualified identities that must not claim,
// adopt or be continuation-pinned to a bead even when it is routed to their
// pool. A pack writes it; `gc hook --claim` enforces it.

// ExcludeEveryClaimant is the gc.exclude_claimants member that excludes every
// claimant. No identity can spell it: agent, alias and session names never
// contain "*". The bead stores' read edges render a stored value that is not a
// JSON string (an array, a number, a boolean, an object) as this member, so a
// value no one can read as identities keeps everyone from claiming the bead
// rather than no one; a stored null reads as no value at all. A bead carrying
// it is not pool demand either (cmd/gc demandRowServable and the generated
// pool-demand count), since no seat could be served it.
const ExcludeEveryClaimant = "*"

// ExcludedClaimants parses a gc.exclude_claimants value into its member
// identities: comma-separated, each trimmed, empty members dropped. A nil
// result means the bead excludes nobody.
func ExcludedClaimants(value string) []string {
	var out []string
	for _, member := range strings.Split(value, ",") {
		if member = strings.TrimSpace(member); member != "" {
			out = append(out, member)
		}
	}
	return out
}

// ExcludesClaimant reports whether metadata's gc.exclude_claimants names any
// of identities. It is the one predicate every work-serving decision in
// `gc hook --claim` answers with: the fresh claim, the ready-assignment
// promotion, adoption of an in_progress bead, the canonical readback after a
// claim, and continuation-group pre-assignment. The default work query's jq
// clause (internal/config) mirrors it so an excluded head never hides allowed
// work from a bounded read.
//
// Matching is exact after trimming, and case-sensitive like route identities:
// config accepts case-differing agent names as distinct agents. Members are
// identities, not routes, so excluding one seat never excludes its pool. An
// empty identity never matches. An ExcludeEveryClaimant member matches every
// caller, one that passes no identity included.
func ExcludesClaimant(metadata map[string]string, identities ...string) bool {
	excluded := ExcludedClaimants(metadata[ExcludeClaimantsMetadataKey])
	if len(excluded) == 0 {
		return false
	}
	if slices.Contains(excluded, ExcludeEveryClaimant) {
		return true
	}
	for _, identity := range identities {
		identity = strings.TrimSpace(identity)
		if identity == "" {
			continue
		}
		for _, member := range excluded {
			if member == identity {
				return true
			}
		}
	}
	return false
}

// ExcludesEveryClaimant reports whether metadata's gc.exclude_claimants holds
// the ExcludeEveryClaimant member, so no claimant can take the bead.
func ExcludesEveryClaimant(metadata map[string]string) bool {
	return slices.Contains(ExcludedClaimants(metadata[ExcludeClaimantsMetadataKey]), ExcludeEveryClaimant)
}

// UnionExcludedClaimants merges gc.exclude_claimants values into one value:
// every member of every input, parsed as ExcludedClaimants does, deduplicated
// and sorted so the result is deterministic for any input order. It returns ""
// when no input names anyone, so a caller writes the key only when the union
// is non-empty. Exclusions only grow as work is materialized: a workflow's
// beads carry the union of every exclusion that reached them, never an
// intersection that would let one input's restriction drop.
func UnionExcludedClaimants(values ...string) string {
	seen := make(map[string]bool)
	var members []string
	for _, value := range values {
		for _, member := range ExcludedClaimants(value) {
			if !seen[member] {
				seen[member] = true
				members = append(members, member)
			}
		}
	}
	sort.Strings(members)
	return strings.Join(members, ",")
}
