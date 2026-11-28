package beads

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// storedExclusionCases are stored gc.exclude_claimants spellings and how every
// read edge renders them: a JSON string is its own text, a null is no value,
// and any other value reads as beadmeta.ExcludeEveryClaimant, so no one can
// claim the bead and the row stays readable. The key may be spelled with JSON
// escapes; it decodes to the same key.
var storedExclusionCases = []struct {
	name     string
	metadata string
	present  bool
	want     string
}{
	{name: "string", metadata: `{"gc.exclude_claimants":"alice, bob"}`, present: true, want: "alice, bob"},
	{name: "number", metadata: `{"gc.exclude_claimants":42}`, present: true, want: beadmeta.ExcludeEveryClaimant},
	{name: "array", metadata: `{"gc.exclude_claimants":["alice","bob"]}`, present: true, want: beadmeta.ExcludeEveryClaimant},
	{name: "empty array", metadata: `{"gc.exclude_claimants":[]}`, present: true, want: beadmeta.ExcludeEveryClaimant},
	{name: "boolean", metadata: `{"gc.exclude_claimants":false}`, present: true, want: beadmeta.ExcludeEveryClaimant},
	{name: "object", metadata: `{"gc.exclude_claimants":{"alice":true}}`, present: true, want: beadmeta.ExcludeEveryClaimant},
	{name: "null", metadata: `{"gc.exclude_claimants":null}`, present: false},
	{name: "escaped key array", metadata: `{"gc\u002eexclude_claimants":["alice"]}`, present: true, want: beadmeta.ExcludeEveryClaimant},
	{name: "escaped key string", metadata: `{"gc\u002eexclude_claimants":"alice"}`, present: true, want: "alice"},
}

// checkStoredExclusion fails t unless metadata renders the stored case as the
// read edges must.
func checkStoredExclusion(t *testing.T, decoder string, metadata map[string]string, present bool, want string) {
	t.Helper()
	got, ok := metadata[beadmeta.ExcludeClaimantsMetadataKey]
	if ok != present || got != want {
		t.Fatalf("%s rendered %s = %q (present %v), want %q (present %v)",
			decoder, beadmeta.ExcludeClaimantsMetadataKey, got, ok, want, present)
	}
}

// bd's JSON (StringMap) and the native store render a stored
// gc.exclude_claimants by the one rule, and leave every other key's coercion
// as it was.
func TestReadEdgesRenderStoredExcludeClaimants(t *testing.T) {
	for _, tc := range storedExclusionCases {
		t.Run(tc.name, func(t *testing.T) {
			var stringMap StringMap
			if err := json.Unmarshal([]byte(tc.metadata), &stringMap); err != nil {
				t.Fatalf("StringMap decode %s: %v", tc.metadata, err)
			}
			checkStoredExclusion(t, "StringMap", stringMap, tc.present, tc.want)

			native, err := metadataMapFromNative(json.RawMessage(tc.metadata))
			if err != nil {
				t.Fatalf("native decode %s: %v", tc.metadata, err)
			}
			checkStoredExclusion(t, "native", native, tc.present, tc.want)
		})
	}
}

func TestReadEdgesKeepOtherMetadataCoercion(t *testing.T) {
	raw := `{"gc.exclude_claimants":["alice"],"flag":true,"count":42,"name":"x"}`
	var stringMap StringMap
	if err := json.Unmarshal([]byte(raw), &stringMap); err != nil {
		t.Fatalf("StringMap decode: %v", err)
	}
	native, err := metadataMapFromNative(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("native decode: %v", err)
	}
	for decoder, metadata := range map[string]map[string]string{"StringMap": stringMap, "native": native} {
		if metadata["flag"] != "true" || metadata["count"] != "42" || metadata["name"] != "x" {
			t.Fatalf("%s metadata = %v, want flag=true count=42 name=x", decoder, metadata)
		}
	}
}

// An open bead with an array gc.exclude_claimants, an ordinary `bd update
// --metadata` result, leaves the read cache over bd live: the prime's list
// read is complete, so the cache records no partial prime and serves the bead,
// read as excluding every claimant, beside the rest of the store.
func TestCachingStoreStaysLiveOverNonStringExcludeClaimants(t *testing.T) {
	t.Parallel()

	rows := `[` +
		`{"id":"bd-array","title":"array","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","metadata":{"` +
		beadmeta.ExcludeClaimantsMetadataKey + `":["alice","bob"]}},` +
		`{"id":"bd-good","title":"good","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:01Z","metadata":{"` +
		beadmeta.ExcludeClaimantsMetadataKey + `":"alice"}}]`
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch {
		case len(args) > 0 && args[0] == "version":
			return []byte("bd version 1.0.4\n"), nil
		case len(args) > 0 && args[0] == "list" && !strings.Contains(strings.Join(args, " "), "--status=closed"):
			return []byte(rows), nil
		default:
			return []byte(`[]`), nil
		}
	}
	cache := NewCachingStoreForTest(NewBdStore("/city", runner), nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if !cache.cacheFullyPrimed() {
		cache.mu.RLock()
		state, partialErr := cache.state, cache.primePartialErr
		cache.mu.RUnlock()
		t.Fatalf("cache state = %v, prime partial error = %v; want a live cache with a complete prime", state, partialErr)
	}
	cached, ok := cache.CachedList(ListQuery{AllowScan: true})
	if !ok {
		t.Fatal("CachedList refused; a non-string exclusion must not take the cache out of service")
	}
	byID := map[string]string{}
	for _, b := range cached {
		byID[b.ID] = b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]
	}
	if len(cached) != 2 || byID["bd-array"] != beadmeta.ExcludeEveryClaimant || byID["bd-good"] != "alice" {
		t.Fatalf("CachedList exclusions = %v, want bd-array %q and bd-good alice", byID, beadmeta.ExcludeEveryClaimant)
	}
	listed, err := cache.List(ListQuery{AllowScan: true})
	if err != nil || len(listed) != 2 {
		t.Fatalf("List = %d rows, err %v; want both rows and no partial result", len(listed), err)
	}
}
