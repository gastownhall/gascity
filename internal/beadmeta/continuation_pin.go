package beadmeta

import "strings"

// SessionAffinityRequire is the SessionAffinityMetadataKey value a declared
// continuation group carries: its members run on the one seat that claims
// the first of them.
const SessionAffinityRequire = "require"

// SharedDrainContinuationGroupPrefix begins every continuation group the
// drain dispatcher mints for its members ("drain:<control>[:<suffix>]"):
// replaceable bookkeeping, not a formula's declaration.
const SharedDrainContinuationGroupPrefix = "drain:"

// IsContinuationPinned reports whether meta declares a continuation pin: a
// continuation group a formula authored (not a shared-drain group) with
// required session affinity. Ancestry and kind alone never pin a bead.
func IsContinuationPinned(meta map[string]string) bool {
	group := strings.TrimSpace(meta[ContinuationGroupMetadataKey])
	return group != "" &&
		!strings.HasPrefix(group, SharedDrainContinuationGroupPrefix) &&
		strings.TrimSpace(meta[SessionAffinityMetadataKey]) == SessionAffinityRequire
}
