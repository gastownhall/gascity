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
// BDRemoteSelectorEnvKeys variable. WithoutBDAmbientRemotes applies it, and
// every bd child env builder applies that last, beside
// WithoutBDMigrateConsentEnv, so neither an inherited value nor an override
// reaches the child.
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

// BDPersonalRemotesOptOutEnv is bd's orchestrator opt-out from personal
// remotes and saved logins (processenv.BeadsPersonalRemotesOptOutEnv).
const BDPersonalRemotesOptOutEnv = processenv.BeadsPersonalRemotesOptOutEnv

// WithoutBDAmbientRemotes returns environ with bd's ambient remote selection
// off, for a bd child gc starts for its store, lifecycle or probe work: no
// BDRemoteSelectorEnvKeys entry, no inherited BDPersonalRemotesOptOutEnv value,
// and BDPersonalRemotesOptOutEnv=1 last. So the child never selects a personal
// remote and never sends the user's saved login for the store's URL; it
// authenticates through the credential ladder gc projects, the one gc's
// in-process store reads. Every bd child env builder applies it last, beside
// WithoutBDMigrateConsentEnv.
func WithoutBDAmbientRemotes(environ []string) []string {
	scrubbed := WithoutBDRemoteSelectorEnv(environ)
	out := scrubbed[:0:0]
	for _, entry := range scrubbed {
		key := envEntryKey(entry)
		if processenv.IsBeadsPersonalRemotesOptOutEnv(key) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, BDPersonalRemotesOptOutEnv+"=1")
}

func isBDRemoteSelectorEntry(entry string) bool {
	key := envEntryKey(entry)
	return processenv.IsBeadsRemoteSelectorEnv(key)
}

// envEntryKey returns the KEY of a KEY=VALUE entry: everything before its
// first "=", or the whole entry when it has none.
func envEntryKey(entry string) string {
	for i := 0; i < len(entry); i++ {
		if entry[i] == '=' {
			return entry[:i]
		}
	}
	return entry
}
