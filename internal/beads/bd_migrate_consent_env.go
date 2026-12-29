package beads

import (
	goruntime "runtime"
	"strings"
)

// BDMigrateConsentEnvKeys are bd's migrate-consent variables. Set to a true
// value in a bd process's environment, either one consents to a one-way schema
// migration of an existing database the next time bd (and, from beads 1.4,
// the library under it) opens it. Migrating changes the schema for every
// client of the database at once, so the decision is the operator's: gc's own
// bd children for store, lifecycle and probe work never carry either, whatever
// the operator's shell exported (PHASE3 P3-03b, OD-P3-1). Agent sessions keep
// the operator's environment, and `bd migrate schema` needs neither variable:
// the verb is its own consent. The one place gc names BD_ALLOW_REMOTE_MIGRATE
// on purpose is the beads.allow_schema_behind_migrate projection into a
// direct native open, which is not a bd child.
var BDMigrateConsentEnvKeys = []string{"BD_ALLOW_MIGRATE", "BD_ALLOW_REMOTE_MIGRATE"}

// WithoutBDMigrateConsentEnv returns environ without any entry for a
// BDMigrateConsentEnvKeys variable. It is the scrub every bd child env builder
// applies last, so neither an inherited value nor an override reaches the
// child.
func WithoutBDMigrateConsentEnv(environ []string) []string {
	out := environ[:0:0]
	for _, entry := range environ {
		if isBDMigrateConsentEntry(entry) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isBDMigrateConsentEntry(entry string) bool {
	return isBDMigrateConsentEntryOn(goruntime.GOOS, entry)
}

// isBDMigrateConsentEntryOn is isBDMigrateConsentEntry under goos's rule for
// environment names, so both rules are testable on any host.
func isBDMigrateConsentEntryOn(goos, entry string) bool {
	key, _, _ := strings.Cut(entry, "=")
	for _, consent := range BDMigrateConsentEnvKeys {
		// Windows environment names are case-insensitive, and bd there reads
		// bd_allow_migrate as BD_ALLOW_MIGRATE.
		if key == consent || (goos == "windows" && strings.EqualFold(key, consent)) {
			return true
		}
	}
	return false
}
