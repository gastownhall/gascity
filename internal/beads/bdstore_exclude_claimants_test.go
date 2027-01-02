package beads_test

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// nonStringExclusionMetadata are stored metadata objects whose
// gc.exclude_claimants is not a JSON string, the key's escaped spelling
// included. Each must read as beadmeta.ExcludeEveryClaimant, never as its text
// and never as an unreadable row.
var nonStringExclusionMetadata = map[string]string{
	"number":            `{"gc.exclude_claimants":42}`,
	"array":             `{"gc.exclude_claimants":["alice","bob"]}`,
	"boolean":           `{"gc.exclude_claimants":true}`,
	"escaped key array": `{"gc\u002eexclude_claimants":["alice"]}`,
}

// A bd row whose gc.exclude_claimants is not a JSON string stays readable on
// every read path and reads as excluding every claimant: Get returns it, a
// list read returns it beside the other rows as a complete result (no
// PartialResultError for the caller to degrade on), the exact batch resolves
// it, and a claim bd committed on it decodes, so the hook's exclusion check
// gives the claim back.
func TestBdStoreReadsNonStringExcludeClaimantsAsEveryClaimant(t *testing.T) {
	for name, metadata := range nonStringExclusionMetadata {
		t.Run(name, func(t *testing.T) {
			bad := `{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":` + metadata + `}`
			good := `{"id":"bd-good","title":"good","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"` +
				beadmeta.ExcludeClaimantsMetadataKey + `":"alice"}}`
			claimed := `{"id":"bd-bad","title":"bad","status":"in_progress","assignee":"worker-1","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":` + metadata + `}`
			runner := fakeRunner(map[string]struct {
				out []byte
				err error
			}{
				`bd show --json -- bd-bad`:                                 {out: []byte(`[` + bad + `]`)},
				`bd show --json -- bd-good bd-bad`:                         {out: []byte(`[` + good + `,` + bad + `]`)},
				`bd list --json --include-infra --include-gates --limit 0`: {out: []byte(`[` + bad + `,` + good + `]`)},
				`bd update --claim --json -- bd-bad`:                       {out: []byte(`[` + claimed + `]`)},
			})
			s := beads.NewBdStore("/city", runner)

			got, err := s.Get("bd-bad")
			if err != nil || got.Metadata[beadmeta.ExcludeClaimantsMetadataKey] != beadmeta.ExcludeEveryClaimant {
				t.Fatalf("Get(bd-bad) = %v, %v; want the bead with %s = %q",
					got.Metadata, err, beadmeta.ExcludeClaimantsMetadataKey, beadmeta.ExcludeEveryClaimant)
			}

			list, err := s.ListOpen()
			if err != nil {
				t.Fatalf("ListOpen() error = %v; a non-string exclusion must not make the read partial", err)
			}
			byID := map[string]string{}
			for _, b := range list {
				byID[b.ID] = b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]
			}
			if len(list) != 2 || byID["bd-bad"] != beadmeta.ExcludeEveryClaimant || byID["bd-good"] != "alice" {
				t.Fatalf("ListOpen() exclusions = %v, want bd-bad %q and bd-good alice", byID, beadmeta.ExcludeEveryClaimant)
			}

			found, unresolved, err := s.GetExactBatch([]string{"bd-good", "bd-bad"})
			if err != nil || len(unresolved) != 0 || len(found) != 2 ||
				found["bd-bad"].Metadata[beadmeta.ExcludeClaimantsMetadataKey] != beadmeta.ExcludeEveryClaimant {
				t.Fatalf("GetExactBatch = %v, unresolved %v, err %v; want both rows, bd-bad excluding every claimant", found, unresolved, err)
			}

			bead, ok, err := s.Claim("bd-bad")
			if err != nil || !ok || !beadmeta.ExcludesClaimant(bead.Metadata, "worker-1") {
				t.Fatalf("Claim(bd-bad) = %v, ok=%v, err=%v; want the claimed bead, excluding its claimant", bead.Metadata, ok, err)
			}
		})
	}
}

// A stored null gc.exclude_claimants names no one: the key reads as absent and
// the bead's other metadata is untouched.
func TestBdStoreReadsNullExcludeClaimantsAsAbsent(t *testing.T) {
	row := `{"id":"bd-null","title":"null","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"` +
		beadmeta.ExcludeClaimantsMetadataKey + `":null,"gc.routed_to":"myrig/review"}}`
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- bd-null`: {out: []byte(`[` + row + `]`)},
	})
	got, err := beads.NewBdStore("/city", runner).Get("bd-null")
	if err != nil {
		t.Fatalf("Get(bd-null): %v", err)
	}
	if value, present := got.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; present {
		t.Fatalf("Get(bd-null) %s = %q, want it absent", beadmeta.ExcludeClaimantsMetadataKey, value)
	}
	if got.Metadata["gc.routed_to"] != "myrig/review" || beadmeta.ExcludesClaimant(got.Metadata, "myrig/review.one") {
		t.Fatalf("Get(bd-null) metadata = %v, want gc.routed_to kept and no one excluded", got.Metadata)
	}
}
