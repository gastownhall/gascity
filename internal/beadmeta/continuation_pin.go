package beadmeta

import "strings"

// SessionAffinityRequire is the SessionAffinityMetadataKey value stamped
// beside a continuation group (by graphroute for a formula's group on a
// pool-routed step, by the drain dispatcher for its own): the group's members
// run on the one seat that claims the first of them.
const SessionAffinityRequire = "require"

// SharedDrainContinuationGroupPrefix begins every continuation group the
// drain dispatcher mints for its members ("drain:<control>[:<suffix>]"):
// replaceable bookkeeping, not a formula's declaration.
const SharedDrainContinuationGroupPrefix = "drain:"

// IsContinuationPinned reports whether meta pins a bead to the seat that
// claims its continuation group: a group other than the drain dispatcher's
// shared-drain bookkeeping, with required session affinity. graphroute
// stamps that affinity beside every group a formula declares on a
// pool-routed step, so every grouped pool step matches. Ancestry and kind
// alone never pin a bead.
func IsContinuationPinned(meta map[string]string) bool {
	group := strings.TrimSpace(meta[ContinuationGroupMetadataKey])
	return group != "" &&
		!strings.HasPrefix(group, SharedDrainContinuationGroupPrefix) &&
		strings.TrimSpace(meta[SessionAffinityMetadataKey]) == SessionAffinityRequire
}
