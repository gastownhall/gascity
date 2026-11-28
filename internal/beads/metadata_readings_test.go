package beads

import (
	"encoding/json"
	"errors"
	"maps"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	beadslib "github.com/steveyegge/beads"
)

// TestMetadataReadingsAreTheBdCLIAndNativeReadings: MetadataReadings is the
// bd CLI's StringMap decode and the native store's metadataMapFromNative,
// exactly, and a JSON null is where they part.
func TestMetadataReadingsAreTheBdCLIAndNativeReadings(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"gc.root_bead_id":"gc-1","note":"x"}`,
		`{"gc.root_bead_id":null,"session_id":null}`,
		`{"n":1.50,"e":1e3,"b":true,"o":{"b":1, "a":2},"a":[1, 2]}`,
	} {
		readings, err := MetadataReadings([]byte(raw))
		if err != nil || len(readings) != 2 {
			t.Fatalf("MetadataReadings(%s) = %v, %v; want two readings", raw, readings, err)
		}
		var cli StringMap
		if err := json.Unmarshal([]byte(raw), &cli); err != nil {
			t.Fatal(err)
		}
		native, err := metadataMapFromNative(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(readings[0], cli) {
			t.Errorf("%s: first reading %q, want the bd CLI's StringMap reading %q", raw, readings[0], cli)
		}
		if !maps.Equal(readings[1], native) {
			t.Errorf("%s: second reading %q, want the native store's reading %q", raw, readings[1], native)
		}
	}
	readings, err := MetadataReadings([]byte(`{"gc.root_bead_id":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := readings[0]["gc.root_bead_id"]; got != "" {
		t.Errorf("the bd CLI reads a stored null as %q, want empty", got)
	}
	if got := readings[1]["gc.root_bead_id"]; got != "null" {
		t.Errorf("the native store reads a stored null as %q, want the text null", got)
	}
	for _, raw := range []string{`[1]`, `"x"`, `1`, `{`} {
		if _, err := MetadataReadings([]byte(raw)); err == nil {
			t.Errorf("MetadataReadings(%s) read a body that is not a JSON object", raw)
		}
	}
}

// gc.exclude_claimants is the one metadata key with a type contract — a
// comma-separated list of identity strings, enforced on every claim path —
// so a present non-string value is corruption, not a value to coerce.
// Coercion would silently change which identities the list names: true →
// "true" names an identity called "true", 42 → "42" names "42", null → ""
// empties the list entirely (fail open), and ["alice"] would decode to JSON
// text no identity matches while looking populated. The bd JSON edge
// therefore refuses the bead: a Get fails outright, and a list skips the row
// (parseIssuesTolerant) and reports a partial result. This is the second
// place the two readings part: StringMap rejects the key's non-string
// values while metadataMapFromNative still coerces — its other callers read
// beads the store must still be able to repair — and beadFromNativeIssue
// applies the same refusal before using its result
// (TestBeadFromNativeIssueRejectsNonStringExcludeClaimants).
func TestStringMapRejectsNonStringExcludeClaimants(t *testing.T) {
	for _, value := range []string{`["alice","bob"]`, `42`, `true`, `null`, `{"a":1}`} {
		var m StringMap
		err := json.Unmarshal([]byte(`{"`+beadmeta.ExcludeClaimantsMetadataKey+`":`+value+`}`), &m)
		if err == nil {
			t.Fatalf("StringMap accepted non-string gc.exclude_claimants %s: got %q", value, m[beadmeta.ExcludeClaimantsMetadataKey])
		}
		if !errors.Is(err, ErrMetadataParse) {
			t.Fatalf("StringMap error for %s = %v, want it to wrap ErrMetadataParse", value, err)
		}
	}
	// The rejection is scoped to the one key with a type contract: a string
	// value passes through, foreign keys still coerce, a map without the key
	// is untouched.
	var ok StringMap
	if err := json.Unmarshal([]byte(`{"`+beadmeta.ExcludeClaimantsMetadataKey+`":"alice,bob","flag":true,"n":8}`), &ok); err != nil {
		t.Fatalf("string exclusion alongside foreign coercion: %v", err)
	}
	if got := ok[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("string exclusion = %q, want alice,bob", got)
	}
	if got := ok["flag"]; got != "true" {
		t.Fatalf("foreign boolean coercion = %q, want true", got)
	}
}

// The native projection edge refuses the same corruption before using the
// coerced map, wrapping ErrMetadataParse like every other read edge, while
// metadataMapFromNative itself keeps coercing (its CAS, close-reason and
// readiness callers read beads the store must still be able to repair).
// Native lists drop the refused row (the existing
// isNativeIssueMetadataParseError skip); native Get surfaces the refusal.
func TestBeadFromNativeIssueRejectsNonStringExcludeClaimants(t *testing.T) {
	bad := &beadslib.Issue{ID: "gc-bad", Metadata: json.RawMessage(`{"` + beadmeta.ExcludeClaimantsMetadataKey + `":["alice"]}`)}
	if _, err := beadFromNativeIssue(bad); !errors.Is(err, ErrMetadataParse) {
		t.Fatalf("beadFromNativeIssue(non-string exclusion) = %v, want ErrMetadataParse", err)
	}
	good := &beadslib.Issue{ID: "gc-good", Metadata: json.RawMessage(`{"` + beadmeta.ExcludeClaimantsMetadataKey + `":"alice,bob","n":8}`)}
	b, err := beadFromNativeIssue(good)
	if err != nil {
		t.Fatalf("beadFromNativeIssue(string exclusion) = %v, want success", err)
	}
	if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("string exclusion = %q, want alice,bob", got)
	}
	if got := b.Metadata["n"]; got != "8" {
		t.Fatalf("foreign number coercion = %q, want 8", got)
	}
	// The coercion reading itself is unchanged: a non-string value still
	// coerces for the callers that repair beads.
	coerced, err := metadataMapFromNative(bad.Metadata)
	if err != nil {
		t.Fatalf("metadataMapFromNative(non-string exclusion) = %v, want coercion", err)
	}
	if got := coerced[beadmeta.ExcludeClaimantsMetadataKey]; got != `["alice"]` {
		t.Fatalf("coerced exclusion = %q, want the JSON text", got)
	}
}
