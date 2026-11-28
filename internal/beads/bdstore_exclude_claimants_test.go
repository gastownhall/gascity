package beads_test

import (
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// malformedExclusionValues are the non-string JSON forms a stored
// gc.exclude_claimants can take; each must be rejected, never coerced.
var malformedExclusionValues = []string{`42`, `["alice","bob"]`, `true`, `null`}

// A bd row whose gc.exclude_claimants is not a JSON string fails Get with
// ErrMetadataParse (never ErrNotFound or a coerced value), and a list read
// omits it while returning the other rows.
func TestBdStoreRejectsNonStringExcludeClaimants(t *testing.T) {
	for _, value := range malformedExclusionValues {
		t.Run(value, func(t *testing.T) {
			bad := `{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"` +
				beadmeta.ExcludeClaimantsMetadataKey + `":` + value + `}}`
			good := `{"id":"bd-good","title":"good","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"` +
				beadmeta.ExcludeClaimantsMetadataKey + `":"alice"}}`
			runner := fakeRunner(map[string]struct {
				out []byte
				err error
			}{
				`bd show --json bd-bad`: {out: []byte(`[` + bad + `]`)},
				`bd list --json --include-infra --include-gates --limit 0`: {out: []byte(`[` + bad + `,` + good + `]`)},
			})
			s := beads.NewBdStore("/city", runner)

			got, err := s.Get("bd-bad")
			if !errors.Is(err, beads.ErrMetadataParse) {
				t.Fatalf("Get(bd-bad) = %+v, %v; want an error wrapping ErrMetadataParse", got.Metadata, err)
			}
			if errors.Is(err, beads.ErrNotFound) {
				t.Fatalf("Get(bd-bad) error %v reads as ErrNotFound; the bead exists", err)
			}

			list, err := s.ListOpen()
			if len(list) != 1 || list[0].ID != "bd-good" || list[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey] != "alice" {
				t.Fatalf("ListOpen() = %+v, want only bd-good with its exclusion", list)
			}
			if !beads.IsPartialResult(err) || !errors.Is(err, beads.ErrMetadataParse) {
				t.Fatalf("ListOpen() error = %v, want a PartialResultError wrapping ErrMetadataParse", err)
			}
		})
	}
}
