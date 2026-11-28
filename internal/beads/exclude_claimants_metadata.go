package beads

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// CheckExcludeClaimantsMetadata reports a stored gc.exclude_claimants that is
// not a JSON string (a number, array, object, boolean or null) as an error
// wrapping ErrMetadataParse. The key is a comma-separated identity list; any
// other JSON value rendered as text names no claimant, so the exclusion would
// fail open. Store read edges call it on the raw metadata object before
// coercing values to strings: Get rejects the bead and list reads skip it. A
// missing key is not an error.
func CheckExcludeClaimantsMetadata(raw map[string]json.RawMessage) error {
	v, ok := raw[beadmeta.ExcludeClaimantsMetadataKey]
	if !ok {
		return nil
	}
	if v = bytes.TrimSpace(v); len(v) == 0 || v[0] != '"' {
		return fmt.Errorf("metadata %s must be a string, got %s: %w",
			beadmeta.ExcludeClaimantsMetadataKey, truncateRawOutput(v, 64), ErrMetadataParse)
	}
	return nil
}

// checkExcludeClaimantsMetadataJSON applies CheckExcludeClaimantsMetadata to a
// raw metadata column. A column that is not a JSON object is left to the
// caller's own metadata decode, which owns that failure.
func checkExcludeClaimantsMetadataJSON(raw []byte) error {
	if !bytes.Contains(raw, []byte(beadmeta.ExcludeClaimantsMetadataKey)) {
		return nil
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	return CheckExcludeClaimantsMetadata(decoded)
}
