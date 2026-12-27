package beads

import "strings"

// BDRemoteSelectorEnvKeys are bd's ambient remote selectors. From beads 1.5 a
// shell can select a saved remote (`bd remote add`, `bd remote login`) for
// every bd command with BD_REMOTE, and bd resolves it ahead of BEADS_DIR,
// BEADS_DB and workspace discovery. gc owns the resolution from scope to store
// itself (BEADS_DIR and the rig registry), the same reason it switches off bd's
// contributor routing for the bd it runs (cmd/gc
// bdContributorRoutingOptOutEnvKeys): a BD_REMOTE an operator exported for
// their own shell would send a city's reads and writes to another service. So
// no bd child gc starts for its store, lifecycle or probe work carries one, and
// agent sessions start with it unset (internal/processenv pins the same name
// empty). A bd argv's explicit -R/--remote is the caller's choice and is left
// alone.
var BDRemoteSelectorEnvKeys = []string{"BD_REMOTE"}

// WithoutBDRemoteSelectorEnv returns environ without any entry for a
// BDRemoteSelectorEnvKeys variable. Every bd child env builder applies it last,
// beside WithoutBDMigrateConsentEnv, so neither an inherited value nor an
// override reaches the child.
func WithoutBDRemoteSelectorEnv(environ []string) []string {
	out := environ[:0:0]
	for _, entry := range environ {
		if isBDRemoteSelectorEntry(entry) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isBDRemoteSelectorEntry(entry string) bool {
	key, _, _ := strings.Cut(entry, "=")
	for _, selector := range BDRemoteSelectorEnvKeys {
		if key == selector {
			return true
		}
	}
	return false
}
