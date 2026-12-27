package beads

import "github.com/gastownhall/gascity/internal/processenv"

// BDRemoteSelectorEnvKeys are bd's ambient remote selectors. From beads 1.5
// (gastownhall/beads#8971) a shell can select a saved remote (`bd remote add`,
// `bd remote login`) with BD_REMOTE, which bd follows for a call whose
// environment names no workspace (BEADS_DIR, BEADS_DB or BD_DB), ahead of
// workspace discovery. A city-scoped agent's session starts with BEADS_DIR
// unset, so an exported BD_REMOTE would send that agent's bd to another
// service. gc owns the resolution from scope to store itself (BEADS_DIR and the
// rig registry), the same reason it switches off bd's contributor routing for
// the bd it runs (cmd/gc bdContributorRoutingOptOutEnvKeys). So agent sessions
// start with it unset (internal/processenv pins the same names empty, and owns
// the list), and no bd child gc starts for its store, lifecycle or probe work
// carries one: those name their store in BEADS_DIR, which bd ranks first, so
// for them this is defense in depth. A bd argv's explicit -R/--remote is the
// caller's choice and is left alone.
var BDRemoteSelectorEnvKeys = processenv.BeadsRemoteSelectorEnvKeys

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
	key, _, _ := cutEnvEntry(entry)
	return processenv.IsBeadsRemoteSelectorEnv(key)
}

// cutEnvEntry splits a KEY=VALUE entry at its first "=".
func cutEnvEntry(entry string) (key, value string, ok bool) {
	for i := 0; i < len(entry); i++ {
		if entry[i] == '=' {
			return entry[:i], entry[i+1:], true
		}
	}
	return entry, "", false
}
