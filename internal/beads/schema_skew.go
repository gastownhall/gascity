package beads

import (
	"context"
	"os"
	"os/exec"
	"strings"

	beadsschema "github.com/steveyegge/beads/schema"
)

// BDIgnoreSchemaSkewEnv is bd's escape hatch that turns off the linked beads
// library's only forward-drift guard (beads v1.3.2 CheckForwardDrift honours
// it inside gc's process, because the native open does not withhold BD_*
// variables). gc never sets it and never suggests it.
const BDIgnoreSchemaSkewEnv = "BD_IGNORE_SCHEMA_SKEW"

const (
	// BeadsGateIgnoreSchemaSkewEnv is the gate recorded when a scope is kept off
	// the native store because BD_IGNORE_SCHEMA_SKEW is set in gc's
	// environment. It is not an expected fallback: the operator should unset
	// the variable.
	BeadsGateIgnoreSchemaSkewEnv = "ignore_schema_skew_env"
	// BeadsGateSchemaSkew is the gate recorded when the native open itself
	// failed with the library's SchemaSkewError: the store is ahead of the
	// linked library. It is an expected fallback on the bridge release.
	BeadsGateSchemaSkew = "schema_skew"
)

// IsSchemaSkewError reports whether err (or anything it wraps) is the linked
// beads library's *SchemaSkewError — a store whose schema is ahead of the
// library. It matches the typed error only, never message text.
func IsSchemaSkewError(err error) bool {
	return err != nil && beadsschema.IsSchemaSkewError(err)
}

// BDIgnoreSchemaSkewSet reports whether BD_IGNORE_SCHEMA_SKEW is set to
// anything other than empty, "0" or "false". The library itself honours only
// "1"; gc refuses more broadly so a near-miss spelling cannot slip through
// a future library that widens its own parsing.
func BDIgnoreSchemaSkewSet() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(BDIgnoreSchemaSkewEnv)))
	return value != "" && value != "0" && value != "false"
}

// ReadBDVersionLine runs `bd version` from PATH and returns its first line.
// bd version opens no store. It exists for callers outside this package that
// gate on bd's release series (see contract.ClassifyBDSeries) and must not
// exec bd themselves.
func ReadBDVersionLine(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "bd", "version").Output()
	if err != nil {
		return "", err
	}
	return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0], nil
}
