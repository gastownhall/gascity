package beads

import (
	"encoding/json"
	"fmt"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// ValidateRawMetadata reports whether raw bead metadata decodes safely into
// Bead.Metadata. gc.exclude_claimants is the one key with a type contract —
// a comma-separated list of identity strings, enforced on every claim path —
// so a present non-string value is corruption, not a value to coerce:
// coercion would silently change which identities the list names (true →
// "true" names an identity called "true", null → "" empties the list and
// fails open, an array decodes to JSON text no identity matches while
// looking populated). Read edges therefore refuse the bead instead: Get
// returns the error (wrapping ErrMetadataParse), and list reads skip the
// row, reporting a partial result.
func ValidateRawMetadata(raw map[string]json.RawMessage) error {
	value, ok := raw[beadmeta.ExcludeClaimantsMetadataKey]
	if !ok {
		return nil
	}
	if len(value) == 0 || value[0] != '"' {
		return fmt.Errorf("metadata %s must be a string: %w", beadmeta.ExcludeClaimantsMetadataKey, ErrMetadataParse)
	}
	return nil
}
