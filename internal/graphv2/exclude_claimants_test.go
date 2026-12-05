package graphv2

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// exclusionRecipe is a recipe whose root step authors rootExclusion.
func exclusionRecipe(rootExclusion string) *formula.Recipe {
	root := formula.RecipeStep{ID: "run", IsRoot: true}
	if rootExclusion != "" {
		root.Metadata = map[string]string{beadmeta.ExcludeClaimantsMetadataKey: rootExclusion}
	}
	return &formula.Recipe{Steps: []formula.RecipeStep{root, {ID: "run.work"}}}
}

// trackExclusionMember creates a member with exclusion in status and tracks
// it from convoyID.
func trackExclusionMember(t *testing.T, store beads.Store, convoyID, status, exclusion string) string {
	t.Helper()
	member, err := store.Create(beads.Bead{
		Title:    "member",
		Type:     "task",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: exclusion},
	})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	if status == "closed" {
		if err := store.Close(member.ID); err != nil {
			t.Fatalf("close member %s: %v", member.ID, err)
		}
	}
	if err := store.DepAdd(convoyID, member.ID, "tracks"); err != nil {
		t.Fatalf("track member %s: %v", member.ID, err)
	}
	return member.ID
}

func newExclusionInputConvoy(t *testing.T, store beads.Store, exclusion string) string {
	t.Helper()
	convoy, err := store.Create(beads.Bead{
		Title:    "convoy",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: exclusion},
	})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	return convoy.ID
}

// The root step receives the sorted, deduplicated union of its authored
// members, the input convoy's and every tracked member's, a closed member's
// included; a dangling tracks edge adds nothing, and no other step is touched.
func TestStampInputExclusionsUnionsConvoyAndEveryMember(t *testing.T) {
	store := beads.NewMemStore()
	convoyID := newExclusionInputConvoy(t, store, "alice")
	trackExclusionMember(t, store, convoyID, "open", "bob")
	trackExclusionMember(t, store, convoyID, "closed", "carol, alice")
	trackExclusionMember(t, store, convoyID, "open", "")
	if err := store.DepAdd(convoyID, "gc-missing-member", "tracks"); err != nil {
		t.Fatalf("track dangling member: %v", err)
	}
	recipe := exclusionRecipe("dave")

	if err := StampInputExclusions(recipe, beadstest.Work(store), map[string]string{ConvoyIDVar: convoyID}); err != nil {
		t.Fatalf("StampInputExclusions: %v", err)
	}
	if got, want := recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey], "alice,bob,carol,dave"; got != want {
		t.Fatalf("root %s = %q, want %q", beadmeta.ExcludeClaimantsMetadataKey, got, want)
	}
	if got := recipe.Steps[1].Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "" {
		t.Fatalf("non-root step %s = %q; the stamp writes only the root, molecule hands it down", beadmeta.ExcludeClaimantsMetadataKey, got)
	}
}

// A recipe with no input convoy, or an input that excludes no one, is left as
// it came: no empty key is written.
func TestStampInputExclusionsWritesNothingWithoutExclusions(t *testing.T) {
	store := beads.NewMemStore()
	convoyID := newExclusionInputConvoy(t, store, "")
	trackExclusionMember(t, store, convoyID, "open", "")
	for name, vars := range map[string]map[string]string{
		"no input convoy":  nil,
		"no one excluded":  {ConvoyIDVar: convoyID},
		"blank convoy var": {ConvoyIDVar: "  "},
	} {
		t.Run(name, func(t *testing.T) {
			recipe := exclusionRecipe("")
			if err := StampInputExclusions(recipe, beadstest.Work(store), vars); err != nil {
				t.Fatalf("StampInputExclusions: %v", err)
			}
			if _, ok := recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey]; ok {
				t.Fatalf("root metadata = %v, want no %s key", recipe.Steps[0].Metadata, beadmeta.ExcludeClaimantsMetadataKey)
			}
		})
	}
}

// unreadableMemberStore fails the read of one bead the way the native store
// refuses a metadata column that is not a JSON object.
type unreadableMemberStore struct {
	*beads.MemStore
	unreadable string
}

func (s *unreadableMemberStore) Get(id string) (beads.Bead, error) {
	if id == s.unreadable {
		return beads.Bead{}, fmt.Errorf("parsing metadata for bead %q: %w", id, beads.ErrMetadataParse)
	}
	return s.MemStore.Get(id)
}

// A member whose exclusion cannot be read fails the stamp, naming the member,
// and leaves the recipe unstamped: an unreadable restriction must not drop out
// of the union silently.
func TestStampInputExclusionsRefusesUnreadableMember(t *testing.T) {
	mem := beads.NewMemStore()
	convoyID := newExclusionInputConvoy(t, mem, "alice")
	malformed := trackExclusionMember(t, mem, convoyID, "open", "bob")
	store := &unreadableMemberStore{MemStore: mem, unreadable: malformed}
	recipe := exclusionRecipe("")

	err := StampInputExclusions(recipe, beadstest.Work(store), map[string]string{ConvoyIDVar: convoyID})
	if !errors.Is(err, beads.ErrMetadataParse) || !strings.Contains(err.Error(), malformed) {
		t.Fatalf("StampInputExclusions error = %v, want it to name member %s and wrap ErrMetadataParse", err, malformed)
	}
	if got := recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "" {
		t.Fatalf("root %s = %q after a failed stamp, want it unstamped", beadmeta.ExcludeClaimantsMetadataKey, got)
	}
}

// An input whose exclusion excludes every claimant (beadmeta.ExcludeEveryClaimant,
// how the store read edges render a stored value that is not a string) fails
// the launch, naming the bead and how to repair it, and leaves the recipe
// unstamped: every bead of the workflow would inherit the member, and no one
// could ever claim one.
func TestStampInputExclusionsRefusesInputNoClaimantCanTake(t *testing.T) {
	every := beadmeta.ExcludeEveryClaimant
	for _, tc := range []struct {
		name            string
		rootExclusion   string
		convoyExclusion string
		memberStatus    string
		memberExclusion string
		wantMember      bool
		wantNamed       string
	}{
		{name: "input convoy", convoyExclusion: every, memberStatus: "open", memberExclusion: "bob"},
		{name: "open member", convoyExclusion: "alice", memberStatus: "open", memberExclusion: every, wantMember: true},
		{name: "closed member among names", convoyExclusion: "alice", memberStatus: "closed", memberExclusion: "bob, " + every, wantMember: true},
		{name: "formula root", rootExclusion: every, convoyExclusion: "alice", memberStatus: "open", memberExclusion: "bob", wantNamed: "run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			convoyID := newExclusionInputConvoy(t, store, tc.convoyExclusion)
			memberID := trackExclusionMember(t, store, convoyID, tc.memberStatus, tc.memberExclusion)
			recipe := exclusionRecipe(tc.rootExclusion)
			named := tc.wantNamed
			switch {
			case named != "":
			case tc.wantMember:
				named = memberID
			default:
				named = convoyID
			}

			err := StampInputExclusions(recipe, beadstest.Work(store), map[string]string{ConvoyIDVar: convoyID})
			if err == nil {
				t.Fatalf("StampInputExclusions succeeded; want it to refuse %s, which excludes every claimant", named)
			}
			for _, want := range []string{named, beadmeta.ExcludeClaimantsMetadataKey, "excludes every claimant"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("StampInputExclusions error = %q, want it to contain %q", err, want)
				}
			}
			if named != tc.wantNamed && !strings.Contains(err.Error(), "bd update "+named+" --set-metadata "+beadmeta.ExcludeClaimantsMetadataKey+"=") {
				t.Fatalf("StampInputExclusions error = %q, want the repair command for %s", err, named)
			}
			if got := recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != tc.rootExclusion {
				t.Fatalf("root %s = %q after a refused stamp, want the authored %q", beadmeta.ExcludeClaimantsMetadataKey, got, tc.rootExclusion)
			}
		})
	}
}
