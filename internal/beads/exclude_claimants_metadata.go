package beads

import (
	"encoding/json"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// excludeClaimantsFromJSON renders a stored gc.exclude_claimants value, raw
// JSON, for the string-valued Bead.Metadata projection, and reports whether
// the key belongs in it, by the rule excludeClaimantsFromValue states. bd's
// JSON (StringMap) and the DoltLite metadata column read the key through it.
func excludeClaimantsFromJSON(raw json.RawMessage) (string, bool) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		// raw is a member of an object that already decoded, so this does not
		// happen; a value no decoder can read names no identity either.
		return beadmeta.ExcludeEveryClaimant, true
	}
	return excludeClaimantsFromValue(value)
}

// excludeClaimantsFromValue renders a decoded stored gc.exclude_claimants
// value, and reports whether the key belongs in the projection. A string is
// its own text. A null names no one, so the key reads as absent. Any other
// value (an array, a number, a boolean, an object) would name no identity as
// text and the exclusion would fail open, so it reads as
// beadmeta.ExcludeEveryClaimant: no one may claim the bead until the value is
// repaired, and the row stays readable to every list, cache and demand read.
// The native store reads the key through it.
func excludeClaimantsFromValue(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case nil:
		return "", false
	default:
		return beadmeta.ExcludeEveryClaimant, true
	}
}
