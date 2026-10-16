package beads_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// listArgsFor runs one BdStore.List and returns the argv the runner saw.
func listArgsFor(t *testing.T, q beads.ListQuery) []string {
	t.Helper()
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	if _, err := beads.NewBdStore("/city", runner).List(q); err != nil {
		t.Fatal(err)
	}
	return gotArgs
}

// TestBdStoreListForwardsHasMetadataKey pins that a HasMetadataKey query reaches
// bd list as --has-metadata-key KEY, two argv elements.
func TestBdStoreListForwardsHasMetadataKey(t *testing.T) {
	args := listArgsFor(t, beads.ListQuery{
		Type:           "session",
		HasMetadataKey: "configured_named_identity",
		IncludeClosed:  true,
		Sort:           beads.SortCreatedDesc,
	})
	if args[0] != "list" {
		t.Fatalf("args = %q, want a bd list call", args)
	}
	i := slices.Index(args, "--has-metadata-key")
	if i < 0 || i+1 >= len(args) || args[i+1] != "configured_named_identity" {
		t.Fatalf("args = %q, want --has-metadata-key configured_named_identity", strings.Join(args, " "))
	}
	if slices.Contains(args, "--metadata-field") {
		t.Fatalf("args = %q, an existence filter must not become an exact --metadata-field pair", strings.Join(args, " "))
	}
}

// TestBdStoreListOmitsHasMetadataKeyWhenUnset pins that a query without the
// field passes no --has-metadata-key flag.
func TestBdStoreListOmitsHasMetadataKeyWhenUnset(t *testing.T) {
	args := listArgsFor(t, beads.ListQuery{Type: "session", IncludeClosed: true})
	if slices.Contains(args, "--has-metadata-key") {
		t.Fatalf("args = %q, did not want --has-metadata-key", strings.Join(args, " "))
	}
}

// TestBdStoreListKeepsExactMetadataBesideHasMetadataKey pins that the exact
// metadata pair and the existence key are both forwarded when a query carries both.
func TestBdStoreListKeepsExactMetadataBesideHasMetadataKey(t *testing.T) {
	args := listArgsFor(t, beads.ListQuery{
		Type:           "session",
		HasMetadataKey: "configured_named_identity",
		Metadata:       map[string]string{"state": "asleep"},
	})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--metadata-field state=asleep") || !strings.Contains(joined, "--has-metadata-key configured_named_identity") {
		t.Fatalf("args = %q, want both the exact pair and the existence key", joined)
	}
}

// The existence filter must not leak into any ready read: gc ready rejects the
// flag, so it can only ever travel on bd list.
func TestBdStoreReadyNeverCarriesHasMetadataKey(t *testing.T) {
	var all [][]string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		all = append(all, args)
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.Ready(); err != nil {
		t.Fatal(err)
	}
	for _, args := range all {
		if slices.Contains(args, "--has-metadata-key") {
			t.Fatalf("ready path sent %q", strings.Join(args, " "))
		}
	}
}
