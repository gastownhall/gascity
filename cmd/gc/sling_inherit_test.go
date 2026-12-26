package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/sling"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// slingInheritEnv returns a getenv over vars, the env seam inheritSlingInitiator
// reads the caller's session identity through.
func slingInheritEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// mustCreateInheritBead creates b in store, failing the test on error.
func mustCreateInheritBead(t *testing.T, store beads.Store, b beads.Bead) beads.Bead {
	t.Helper()
	created, err := store.Create(b)
	if err != nil {
		t.Fatalf("Create(%q): %v", b.Title, err)
	}
	return created
}

// inheritClaimFor creates an in_progress claim assigned to assignee whose run chain
// names rootID under chainKey ("" for a claim that is its own root).
func inheritClaimFor(t *testing.T, store beads.Store, assignee, chainKey, rootID string, meta map[string]string) beads.Bead {
	t.Helper()
	if meta == nil {
		meta = map[string]string{}
	}
	if chainKey != "" {
		meta[chainKey] = rootID
	}
	return claimInheritBead(t, store, assignee, beads.Bead{Title: "claimed step", Type: "task", Metadata: meta})
}

// inheritEphemeralClaimFor is inheritClaimFor for an ephemeral (wisp-tier) claim,
// the storage wisp-policy steps get on a bd-compatibility split city.
func inheritEphemeralClaimFor(t *testing.T, store beads.Store, assignee, chainKey, rootID string) {
	t.Helper()
	claimInheritBead(t, store, assignee, beads.Bead{
		Title: "claimed wisp step", Type: "task", Ephemeral: true,
		Metadata: map[string]string{chainKey: rootID},
	})
}

// claimInheritBead creates b in store and claims it in_progress for assignee.
func claimInheritBead(t *testing.T, store beads.Store, assignee string, b beads.Bead) beads.Bead {
	t.Helper()
	b = mustCreateInheritBead(t, store, b)
	status, owner := "in_progress", assignee
	if err := store.Update(b.ID, beads.UpdateOpts{Status: &status, Assignee: &owner}); err != nil {
		t.Fatalf("Update(%s): %v", b.ID, err)
	}
	return b
}

// inheritRootWithInitiator creates a run root carrying initiator ("" for none).
func inheritRootWithInitiator(t *testing.T, store beads.Store, initiator string) beads.Bead {
	t.Helper()
	meta := map[string]string{}
	if initiator != "" {
		meta[beadmeta.InitiatorMetadataKey] = initiator
	}
	return mustCreateInheritBead(t, store, beads.Bead{Title: "run root", Type: "molecule", Metadata: meta})
}

// inheritClosedRootWithInitiator creates a run root carrying initiator and
// closes it: the earlier run a re-slung bead's stale workflow_id or
// molecule_id still names.
func inheritClosedRootWithInitiator(t *testing.T, store beads.Store, initiator string) beads.Bead {
	t.Helper()
	root := inheritRootWithInitiator(t, store, initiator)
	if err := store.Close(root.ID); err != nil {
		t.Fatalf("Close(%s): %v", root.ID, err)
	}
	return root
}

// inheritInputRun creates, in rootStore, a run root carrying initiator ("" for
// none) whose input convoy is created in workStore: the gc.input_convoy_id a
// graph.v2 --on launch or a drain item records.
func inheritInputRun(t *testing.T, rootStore, workStore beads.Store, initiator string) (root, convoy beads.Bead) {
	t.Helper()
	convoy = mustCreateInheritBead(t, workStore, beads.Bead{Title: "input convoy", Type: "convoy"})
	meta := map[string]string{beadmeta.InputConvoyIDMetadataKey: convoy.ID}
	if initiator != "" {
		meta[beadmeta.InitiatorMetadataKey] = initiator
	}
	root = mustCreateInheritBead(t, rootStore, beads.Bead{Title: "run root", Type: "molecule", Metadata: meta})
	return root, convoy
}

// inheritTrackedClaim creates, in the store of convoyID, a claim assigned to
// assignee that the convoy tracks: an input bead the worker claimed, as core
// mol-do-work tells it to.
func inheritTrackedClaim(t *testing.T, store beads.Store, assignee, convoyID string, meta map[string]string) {
	t.Helper()
	c := claimInheritBead(t, store, assignee, beads.Bead{Title: "claimed input bead", Type: "task", Metadata: meta})
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, convoyID, c.ID); err != nil {
		t.Fatalf("tracking %s in %s: %v", c.ID, convoyID, err)
	}
}

func TestResolveInheritedInitiator(t *testing.T) {
	const session = "gc-sess-1"
	for _, tc := range []struct {
		name          string
		build         func(t *testing.T, work, graph beads.Store) (currentClaim string)
		want          string
		wantStderr    []string
		wantNoStderr  bool
		identities    []string
		currentClaimE error
	}{
		{
			name: "formula step claim inherits from molecule root",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				return ""
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "plain bead claim is its own root",
			build: func(t *testing.T, work, _ beads.Store) string {
				inheritClaimFor(t, work, session, "", "", map[string]string{beadmeta.InitiatorMetadataKey: "alice"})
				return ""
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "a re-slung claim's own stamp outranks the closed run its stale workflow_id names",
			build: func(t *testing.T, work, graph beads.Store) string {
				old := inheritClosedRootWithInitiator(t, graph, "alice")
				inheritClaimFor(t, work, session, "workflow_id", old.ID, map[string]string{beadmeta.InitiatorMetadataKey: "bob"})
				return ""
			},
			want:         "bob",
			wantNoStderr: true,
		},
		{
			name: "an unstamped claim whose stale workflow_id names a closed run inherits nothing",
			build: func(t *testing.T, work, graph beads.Store) string {
				old := inheritClosedRootWithInitiator(t, graph, "alice")
				inheritClaimFor(t, work, session, "workflow_id", old.ID, nil)
				return ""
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "an unstamped claim whose stale molecule_id names a closed molecule inherits nothing",
			build: func(t *testing.T, work, _ beads.Store) string {
				old := inheritClosedRootWithInitiator(t, work, "dave")
				inheritClaimFor(t, work, session, beadmeta.MoleculeIDMetadataKey, old.ID, nil)
				return ""
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "an unstamped claim of a closed run conflicts with an attributed live claim",
			build: func(t *testing.T, work, graph beads.Store) string {
				live := inheritRootWithInitiator(t, work, "carol")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, live.ID, nil)
				old := inheritClosedRootWithInitiator(t, graph, "alice")
				inheritClaimFor(t, work, session, "workflow_id", old.ID, nil)
				return ""
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "carol", "=(none)"},
		},
		{
			name: "a claim's own stamp outranks a dangling molecule_id",
			build: func(t *testing.T, work, _ beads.Store) string {
				inheritClaimFor(t, work, session, beadmeta.MoleculeIDMetadataKey, "gc-purged-molecule", map[string]string{beadmeta.InitiatorMetadataKey: "bob"})
				return ""
			},
			want:         "bob",
			wantNoStderr: true,
		},
		{
			name: "a claim's own stamp agrees with another claim's run root",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritClaimFor(t, work, session, "", "", map[string]string{beadmeta.InitiatorMetadataKey: "alice"})
				return ""
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "a claim's own stamp conflicts with another claim's run root on another initiator",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritClaimFor(t, work, session, "", "", map[string]string{beadmeta.InitiatorMetadataKey: "bob"})
				return ""
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "bob"},
		},
		{
			name: "a claimed input bead counts as the run whose input convoy tracks it",
			build: func(t *testing.T, work, graph beads.Store) string {
				root, convoy := inheritInputRun(t, graph, work, "alice")
				inheritClaimFor(t, graph, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritTrackedClaim(t, work, session, convoy.ID, nil)
				return ""
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "a run's initiator outranks the own stamp of its claimed input bead",
			build: func(t *testing.T, work, graph beads.Store) string {
				root, convoy := inheritInputRun(t, graph, work, "alice")
				inheritClaimFor(t, graph, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritTrackedClaim(t, work, session, convoy.ID, map[string]string{beadmeta.InitiatorMetadataKey: "bob"})
				return ""
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "an input bead whose stale workflow_id names a closed run counts as the live run it is the input of",
			build: func(t *testing.T, work, graph beads.Store) string {
				root, convoy := inheritInputRun(t, graph, work, "alice")
				inheritClaimFor(t, graph, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				old := inheritClosedRootWithInitiator(t, graph, "carol")
				inheritTrackedClaim(t, work, session, convoy.ID, map[string]string{"workflow_id": old.ID})
				return ""
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "an unattributed run's claimed input bead inherits nothing, not its own stamp",
			build: func(t *testing.T, work, graph beads.Store) string {
				root, convoy := inheritInputRun(t, graph, work, "")
				inheritClaimFor(t, graph, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritTrackedClaim(t, work, session, convoy.ID, map[string]string{beadmeta.InitiatorMetadataKey: "bob"})
				return ""
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "an input bead of a run the session holds no other claim in keeps its own stamp",
			build: func(t *testing.T, work, graph beads.Store) string {
				_, convoy := inheritInputRun(t, graph, work, "alice")
				inheritTrackedClaim(t, work, session, convoy.ID, map[string]string{beadmeta.InitiatorMetadataKey: "bob"})
				return ""
			},
			want:         "bob",
			wantNoStderr: true,
		},
		{
			name: "a claim only another convoy tracks is not the run's input",
			build: func(t *testing.T, work, graph beads.Store) string {
				root, _ := inheritInputRun(t, graph, work, "alice")
				inheritClaimFor(t, graph, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				other := mustCreateInheritBead(t, work, beads.Bead{Title: "unrelated convoy", Type: "convoy"})
				inheritTrackedClaim(t, work, session, other.ID, nil)
				return ""
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "=(none)"},
		},
		{
			name: "a claim the run's input convoy only blocks is not the run's input",
			build: func(t *testing.T, work, graph beads.Store) string {
				root, convoy := inheritInputRun(t, graph, work, "alice")
				inheritClaimFor(t, graph, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				blocked := inheritClaimFor(t, work, session, "", "", nil)
				if err := work.DepAdd(convoy.ID, blocked.ID, "blocks"); err != nil {
					t.Fatalf("DepAdd: %v", err)
				}
				return ""
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "=(none)"},
		},
		{
			name: "graph workflow root relocated to the graph store resolves",
			build: func(t *testing.T, work, graph beads.Store) string {
				root := inheritRootWithInitiator(t, graph, "carol")
				inheritClaimFor(t, work, session, "workflow_id", root.ID, nil)
				return ""
			},
			want:         "carol",
			wantNoStderr: true,
		},
		{
			name: "graph step claimed in the graph store resolves",
			build: func(t *testing.T, _, graph beads.Store) string {
				root := inheritRootWithInitiator(t, graph, "carol")
				inheritClaimFor(t, graph, session, "workflow_id", root.ID, nil)
				return ""
			},
			want:         "carol",
			wantNoStderr: true,
		},
		{
			name: "an ephemeral graph claim with no current-claim pointer inherits",
			build: func(t *testing.T, _, graph beads.Store) string {
				root := inheritRootWithInitiator(t, graph, "carol")
				inheritEphemeralClaimFor(t, graph, session, "workflow_id", root.ID)
				return ""
			},
			want:         "carol",
			wantNoStderr: true,
		},
		{
			name: "an ephemeral graph claim on another initiator conflicts with the pointer claim",
			build: func(t *testing.T, work, graph beads.Store) string {
				a := inheritRootWithInitiator(t, work, "alice")
				pointed := inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, a.ID, nil)
				b := inheritRootWithInitiator(t, graph, "bob")
				inheritEphemeralClaimFor(t, graph, session, "workflow_id", b.ID)
				return pointed.ID
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "bob"},
		},
		{
			name: "session current claim assigned under another identity inherits",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "dave")
				c := inheritClaimFor(t, work, "pool-seat-identity", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				return c.ID
			},
			want:         "dave",
			wantNoStderr: true,
		},
		{
			name: "claims assigned to the session name and alias count",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "erin")
				inheritClaimFor(t, work, "rig/worker-1", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritClaimFor(t, work, "worker-alias", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				return ""
			},
			identities:   []string{session, "rig/worker-1", "worker-alias"},
			want:         "erin",
			wantNoStderr: true,
		},
		{
			name: "two claims on one root agree",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				a := inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				return a.ID
			},
			want:         "alice",
			wantNoStderr: true,
		},
		{
			name: "a claimed run without an initiator conflicts with an attributed one",
			build: func(t *testing.T, work, _ beads.Store) string {
				stamped := inheritRootWithInitiator(t, work, "alice")
				bare := inheritRootWithInitiator(t, work, "")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, stamped.ID, nil)
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, bare.ID, nil)
				return ""
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "=(none)"},
		},
		{
			name: "a current claim on an unattributed run conflicts with an older attributed claim",
			build: func(t *testing.T, work, _ beads.Store) string {
				stamped := inheritRootWithInitiator(t, work, "alice")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, stamped.ID, nil)
				bare := inheritRootWithInitiator(t, work, "")
				return inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, bare.ID, nil).ID
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "=(none)"},
		},
		{
			name: "conflicting claims warn and stamp nothing",
			build: func(t *testing.T, work, _ beads.Store) string {
				a := inheritRootWithInitiator(t, work, "alice")
				b := inheritRootWithInitiator(t, work, "bob")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, a.ID, nil)
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, b.ID, nil)
				return ""
			},
			want:       "",
			wantStderr: []string{"gc.initiator", "alice", "bob"},
		},
		{
			name:         "no claims is a no-op",
			build:        func(*testing.T, beads.Store, beads.Store) string { return "" },
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "claims whose roots carry no initiator are a no-op",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				return ""
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "a closed current claim is not consulted",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				c := inheritClaimFor(t, work, "someone-else", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
				if err := work.Close(c.ID); err != nil {
					t.Fatalf("Close: %v", err)
				}
				return c.ID
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "a current claim another session reclaimed is not consulted",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				return inheritClaimFor(t, work, "other-seat", beadmeta.RootBeadIDMetadataKey, root.ID,
					map[string]string{beadmeta.SessionIDMetadataKey: "gc-sess-2"}).ID
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "a current claim released to the queue is not consulted",
			build: func(t *testing.T, work, _ beads.Store) string {
				root := inheritRootWithInitiator(t, work, "alice")
				return mustCreateInheritBead(t, work, beads.Bead{
					Title: "released step", Type: "task",
					Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID},
				}).ID
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "a reclaimed current claim does not conflict with the session's live claim",
			build: func(t *testing.T, work, _ beads.Store) string {
				a := inheritRootWithInitiator(t, work, "alice")
				stale := inheritClaimFor(t, work, "other-seat", beadmeta.RootBeadIDMetadataKey, a.ID,
					map[string]string{beadmeta.SessionIDMetadataKey: "gc-sess-2"})
				b := inheritRootWithInitiator(t, work, "bob")
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, b.ID, nil)
				return stale.ID
			},
			want:         "bob",
			wantNoStderr: true,
		},
		{
			name: "a dangling current claim id is ignored",
			build: func(*testing.T, beads.Store, beads.Store) string {
				return "gc-does-not-exist"
			},
			want:         "",
			wantNoStderr: true,
		},
		{
			name: "an unresolvable root warns and stamps nothing",
			build: func(t *testing.T, work, _ beads.Store) string {
				inheritClaimFor(t, work, session, beadmeta.RootBeadIDMetadataKey, "gc-missing-root", nil)
				return ""
			},
			want:       "",
			wantStderr: []string{"gc-missing-root"},
		},
		{
			name:          "a failed current-claim read warns and stamps nothing",
			build:         func(*testing.T, beads.Store, beads.Store) string { return "" },
			currentClaimE: errors.New("session store offline"),
			want:          "",
			wantStderr:    []string{"session store offline"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := beads.NewMemStore()
			graph := beads.NewMemStoreFrom(1000, nil, nil)
			current := tc.build(t, work, graph)
			ids := tc.identities
			if ids == nil {
				ids = []string{session}
			}
			var stderr bytes.Buffer
			got := resolveInheritedInitiator(slingInheritSources{
				sessionID:  session,
				identities: ids,
				currentClaim: func() (string, error) {
					return current, tc.currentClaimE
				},
				stores: []slingInheritReader{graph, work},
			}, &stderr)
			if got != tc.want {
				t.Fatalf("initiator = %q, want %q; stderr=%q", got, tc.want, stderr.String())
			}
			if tc.wantNoStderr && stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
			for _, w := range tc.wantStderr {
				if !strings.Contains(stderr.String(), w) {
					t.Fatalf("stderr = %q, want it to mention %q", stderr.String(), w)
				}
			}
			if n := strings.Count(stderr.String(), "\n"); n > 1 {
				t.Fatalf("stderr has %d lines, want a single warning line: %q", n, stderr.String())
			}
		})
	}
}

// TestResolveInheritedInitiator_ListFailureStampsNothing proves a store that
// cannot be listed disables inheritance with a warning instead of letting a
// partial view pick an initiator a hidden claim would have contradicted.
func TestResolveInheritedInitiator_ListFailureStampsNothing(t *testing.T) {
	work := beads.NewMemStore()
	root := inheritRootWithInitiator(t, work, "alice")
	inheritClaimFor(t, work, "s1", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
	var stderr bytes.Buffer
	got := resolveInheritedInitiator(slingInheritSources{
		identities: []string{"s1"},
		stores:     []slingInheritReader{work, inheritListFailStore{Store: beads.NewMemStore()}},
	}, &stderr)
	if got != "" {
		t.Fatalf("initiator = %q, want none", got)
	}
	if !strings.Contains(stderr.String(), "list exploded") {
		t.Fatalf("stderr = %q, want the list failure named", stderr.String())
	}
}

type inheritListFailStore struct{ beads.Store }

func (inheritListFailStore) List(beads.ListQuery) ([]beads.Bead, error) {
	return nil, errors.New("list exploded")
}

// TestResolveInheritedInitiator_TrackingReadFailureStampsNothing proves a
// failed read of the convoys tracking a claim disables inheritance with a
// warning: unread, the claim could be the input of the session's run or a run
// of its own.
func TestResolveInheritedInitiator_TrackingReadFailureStampsNothing(t *testing.T) {
	work := beads.NewMemStore()
	root, convoy := inheritInputRun(t, work, work, "alice")
	inheritClaimFor(t, work, "s1", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
	inheritTrackedClaim(t, work, "s1", convoy.ID, nil)
	var stderr bytes.Buffer
	got := resolveInheritedInitiator(slingInheritSources{
		identities: []string{"s1"},
		stores:     []slingInheritReader{inheritDepListFailStore{Store: work}},
	}, &stderr)
	if got != "" {
		t.Fatalf("initiator = %q, want none", got)
	}
	if !strings.Contains(stderr.String(), "dep list exploded") {
		t.Fatalf("stderr = %q, want the tracking read failure named", stderr.String())
	}
}

type inheritDepListFailStore struct{ beads.Store }

func (inheritDepListFailStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, errors.New("dep list exploded")
}

func TestInheritSlingInitiator_Gates(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts slingOpts
		env  map[string]string
		want string
	}{
		{
			name: "no session env is a no-op",
			opts: slingOpts{BeadOrFormula: "mol-deploy", IsFormula: true},
			env:  map[string]string{"GC_ALIAS": "worker"},
			want: "",
		},
		{
			name: "explicit initiator is never overridden",
			opts: slingOpts{BeadOrFormula: "mol-deploy", IsFormula: true, Initiator: "explicit"},
			env:  map[string]string{"GC_SESSION_ID": "gc-sess-1"},
			want: "explicit",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			var stderr bytes.Buffer
			// With no claim-store opener a run past the gate would warn: a
			// silent, unchanged result proves the gate held.
			inheritSlingInitiator(&opts, nil, slingInheritEnv(tc.env), &stderr)
			if opts.Initiator != tc.want {
				t.Fatalf("Initiator = %q, want %q", opts.Initiator, tc.want)
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

// inheritCityStoresFixture is an on-disk city with a rig, and its claim stores
// opened the way cmdSlingWithJSON opens them.
func inheritCityStoresFixture(t *testing.T) (cityDir, rigDir string, claimStores slingClaimStores) {
	t.Helper()
	cityDir, rigDir = setupCmdSlingMultiDefaultTargetsFixture(t, nil)
	cfg, _, err := loadSlingCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadSlingCityConfig: %v", err)
	}
	resolveRigPaths(cityDir, cfg.Rigs)
	return cityDir, rigDir, slingClaimStoresFor(cfg, cityDir, loadedCityName(cfg, cityDir), "", func(excluded map[string][]string) ([]convoyStoreView, []sourceWorkflowStoreSkip, error) {
		return openSourceWorkflowStoresWithProvider(cfg, cityDir, "", func(scopeRoot string) string {
			return authoritativeBeadsProviderForScope(scopeRoot, cityDir)
		}, func(dir string) (beads.Store, error) {
			return openAuthoritativeStoreAtForCity(dir, cityDir)
		}, excluded)
	})
}

// TestInheritSlingInitiator_CityStores drives the production claim-store wiring
// over an on-disk city with a rig: claims in the rig and city stores, assigned
// to the session's id and name, resolve to the run root's gc.initiator for both
// a formula sling and a plain bead sling, and claims on two initiators stamp
// nothing. The claims are sources of poured molecules (molecule_id), which a
// split city keeps in its scope stores, as it keeps graph step claims in the
// binding.
func TestInheritSlingInitiator_CityStores(t *testing.T) {
	cityDir, rigDir, claimStores := inheritCityStoresFixture(t)
	rigStore, err := openStoreAtForCity(rigDir, cityDir)
	if err != nil {
		t.Fatalf("open rig store: %v", err)
	}
	cityStore, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open city store: %v", err)
	}
	root := inheritRootWithInitiator(t, rigStore, "alice")
	inheritClaimFor(t, rigStore, "foundations/worker-a", beadmeta.MoleculeIDMetadataKey, root.ID, nil)
	env := slingInheritEnv(map[string]string{"GC_SESSION_ID": "gc-no-such-session", "GC_SESSION_NAME": "foundations/worker-a"})

	for _, opts := range []slingOpts{
		{BeadOrFormula: "mol-deploy", IsFormula: true},
		{BeadOrFormula: "fo-multi-work"},
	} {
		var stderr bytes.Buffer
		inheritSlingInitiator(&opts, claimStores, env, &stderr)
		if opts.Initiator != "alice" {
			t.Fatalf("%s: Initiator = %q, want alice; stderr=%q", opts.BeadOrFormula, opts.Initiator, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("%s: stderr = %q, want empty", opts.BeadOrFormula, stderr.String())
		}
	}

	other := inheritRootWithInitiator(t, cityStore, "bob")
	inheritClaimFor(t, cityStore, "gc-no-such-session", beadmeta.MoleculeIDMetadataKey, other.ID, nil)
	opts := slingOpts{BeadOrFormula: "fo-multi-work"}
	var stderr bytes.Buffer
	inheritSlingInitiator(&opts, claimStores, env, &stderr)
	if opts.Initiator != "" {
		t.Fatalf("conflicting claims: Initiator = %q, want none", opts.Initiator)
	}
	for _, w := range []string{root.ID, other.ID} {
		if !strings.Contains(stderr.String(), w) {
			t.Fatalf("stderr = %q, want root %s named", stderr.String(), w)
		}
	}
}

// TestInheritSlingInitiator_UnopenedClaimStoreStampsNothing proves a claim
// store that does not open disables inheritance with a warning naming it, even
// though every claim in the stores that did open agrees: the claims in the
// unopened store are invisible, and one could name another run.
func TestInheritSlingInitiator_UnopenedClaimStoreStampsNothing(t *testing.T) {
	cityDir, rigDir, claimStores := inheritCityStoresFixture(t)
	cityStore, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open city store: %v", err)
	}
	root := inheritRootWithInitiator(t, cityStore, "alice")
	inheritClaimFor(t, cityStore, "foundations/worker-a", beadmeta.MoleculeIDMetadataKey, root.ID, nil)
	env := slingInheritEnv(map[string]string{"GC_SESSION_NAME": "foundations/worker-a"})

	opts := slingOpts{BeadOrFormula: "mol-deploy", IsFormula: true}
	var stderr bytes.Buffer
	inheritSlingInitiator(&opts, claimStores, env, &stderr)
	if opts.Initiator != "alice" || stderr.Len() != 0 {
		t.Fatalf("with every store open: Initiator = %q, stderr = %q; want alice and no warning", opts.Initiator, stderr.String())
	}

	if err := os.WriteFile(filepath.Join(rigDir, ".gc", "beads.json"), []byte("not json\n"), 0o644); err != nil {
		t.Fatalf("corrupting the rig store: %v", err)
	}
	opts = slingOpts{BeadOrFormula: "mol-deploy", IsFormula: true}
	stderr.Reset()
	inheritSlingInitiator(&opts, claimStores, env, &stderr)
	if opts.Initiator != "" {
		t.Fatalf("with the rig store unopened: Initiator = %q, want none", opts.Initiator)
	}
	for _, w := range []string{"gc.initiator", "did not open", rigDir} {
		if !strings.Contains(stderr.String(), w) {
			t.Fatalf("stderr = %q, want it to mention %q", stderr.String(), w)
		}
	}
	if n := strings.Count(stderr.String(), "\n"); n != 1 {
		t.Fatalf("stderr has %d lines, want a single warning line: %q", n, stderr.String())
	}
}

func TestSlingClaimViewsSuspended(t *testing.T) {
	city, active, _ := inheritCityStoresFixture(t)
	parked := filepath.Join(city, "parked")
	cfg := &config.City{Rigs: []config.Rig{
		{Name: "foundations", Path: active, Prefix: "fo"},
		{Name: "parked", Path: parked, Prefix: "pk", Suspended: true},
	}}
	for _, tc := range []struct {
		name, callerRig, target, current string
		shared, wantParked               bool
	}{
		{name: "unrelated"},
		{name: "caller", callerRig: "parked", wantParked: true},
		{name: "target", target: parked, wantParked: true},
		{name: "current claim", current: "pk-claim", wantParked: true},
		{name: "shared with awake rig", shared: true, wantParked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := *cfg
			local.Rigs = append([]config.Rig(nil), cfg.Rigs...)
			if tc.shared {
				local.Rigs = append(local.Rigs, config.Rig{Name: "awake", Path: parked, Prefix: "aw"})
			}
			var opened []string
			provider := func(string) string { return "bd" }
			opener := func(dir string) (beads.Store, error) { //nolint:unparam // matches the store opener contract
				opened = append(opened, dir)
				return beads.NewMemStore(), nil
			}
			_, skips, _, err := openSlingClaimViews(&local, city, tc.target, tc.callerRig, tc.current, func(excluded map[string][]string) ([]convoyStoreView, []sourceWorkflowStoreSkip, error) {
				return openSourceWorkflowStoresWithProvider(&local, city, "", provider, opener, excluded)
			})
			if err != nil || len(skips) != 0 {
				t.Fatalf("open: skips=%v err=%v", skips, err)
			}
			found := false
			for _, dir := range opened {
				if samePath(dir, parked) {
					found = true
				}
			}
			if found != tc.wantParked {
				t.Fatalf("opened %v; parked=%v, want %v", opened, found, tc.wantParked)
			}
		})
	}
}

func TestSlingClaimViewsInheritance(t *testing.T) {
	city, active, _ := inheritCityStoresFixture(t)
	parked := filepath.Join(city, "parked")
	cfg := &config.City{Rigs: []config.Rig{
		{Name: "foundations", Path: active, Prefix: "fo"},
		{Name: "parked", Path: parked, Prefix: "pk", Suspended: true},
	}}
	for _, tc := range []struct {
		name, target, caller, current        string
		parkedClaim, missingRoot, failActive bool
		want, warning                        string
	}{
		{name: "active claim", want: "alice"},
		{name: "caller claim", caller: "parked", parkedClaim: true, want: "alice"},
		{name: "target claim", target: parked, parkedClaim: true, want: "alice"},
		{name: "current claim", current: "pk-claim", parkedClaim: true, want: "alice"},
		{name: "active store failure", failActive: true, warning: "did not open"},
		{name: "root in suspended rig", missingRoot: true, warning: "suspended rigs were not read: parked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stores := map[string]beads.Store{city: beads.NewMemStore(), active: beads.NewMemStoreFrom(1000, nil, nil), parked: beads.NewMemStoreFrom(2000, nil, nil)}
			claimStore := stores[active]
			if tc.parkedClaim {
				claimStore = stores[parked]
			}
			rootStore := claimStore
			if tc.missingRoot {
				rootStore = stores[parked]
			}
			root := inheritRootWithInitiator(t, rootStore, "alice")
			inheritClaimFor(t, claimStore, "worker", beadmeta.RootBeadIDMetadataKey, root.ID, nil)
			var opened []string
			provider := func(string) string { return "bd" }
			opener := func(dir string) (beads.Store, error) {
				opened = append(opened, dir)
				if tc.failActive && samePath(dir, active) {
					return nil, errors.New("offline")
				}
				return stores[dir], nil
			}
			views, skips, omitted, err := openSlingClaimViews(cfg, city, tc.target, tc.caller, tc.current, func(excluded map[string][]string) ([]convoyStoreView, []sourceWorkflowStoreSkip, error) {
				return openSourceWorkflowStoresWithProvider(cfg, city, "", provider, opener, excluded)
			})
			if err != nil {
				t.Fatal(err)
			}
			src := slingInheritSources{identities: []string{"worker"}, suspendedRigs: omitted}
			for _, view := range views {
				src.stores = append(src.stores, view.store)
			}
			var stderr bytes.Buffer
			var got string
			if len(skips) > 0 {
				warnSlingInitiatorNotInherited(&stderr, slingClaimStoreSkipsReason(skips))
			} else {
				got = resolveInheritedInitiator(src, &stderr)
			}
			if got != tc.want || (tc.warning == "" && stderr.Len() != 0) || (tc.warning != "" && !strings.Contains(stderr.String(), tc.warning)) {
				t.Fatalf("got %q, stderr %q, opened %v; want %q warning %q", got, stderr.String(), opened, tc.want, tc.warning)
			}
		})
	}
}

// TestSlingSourceWorkflowViewsStillOpenSuspended pins the provider contract:
// a nil closedRoots set opens every candidate, including a suspended rig.
// The sling scan does not pass nil; openSlingSingletonViews does.
func TestSlingSourceWorkflowViewsStillOpenSuspended(t *testing.T) {
	city, active, _ := inheritCityStoresFixture(t)
	parked := filepath.Join(city, "parked")
	cfg := &config.City{Rigs: []config.Rig{
		{Name: "foundations", Path: active},
		{Name: "parked", Path: parked, Suspended: true},
	}}
	var opened []string
	_, _, err := openSourceWorkflowStoresWithProvider(cfg, city, "", func(string) string { return "bd" }, func(dir string) (beads.Store, error) {
		opened = append(opened, dir)
		return beads.NewMemStore(), nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range opened {
		if samePath(dir, parked) {
			return
		}
	}
	t.Fatalf("source-workflow stores opened %v, missing %s", opened, parked)
}

// TestInheritSlingInitiator_PassesCallerRig proves the caller's own rig reaches
// the claim-store opener as the caller rig, so a session in a suspended rig
// still has that rig's claims read.
func TestInheritSlingInitiator_PassesCallerRig(t *testing.T) {
	var gotRig, gotClaim string
	claimStores := func(callerRig, currentClaim string) ([]sling.SourceWorkflowStore, []sourceWorkflowStoreSkip, []string, error) {
		gotRig, gotClaim = callerRig, currentClaim
		return nil, nil, nil, nil
	}
	var stderr bytes.Buffer
	env := slingInheritEnv(map[string]string{"GC_SESSION_NAME": "parked/worker", "GC_RIG": "parked"})
	inheritSlingInitiator(&slingOpts{BeadOrFormula: "fo-work"}, claimStores, env, &stderr)
	if gotRig != "parked" || gotClaim != "" {
		t.Fatalf("claim stores opened for rig %q and claim %q, want rig \"parked\" and no claim", gotRig, gotClaim)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

// singletonScanCity is a city whose parked rig is suspended and whose other
// rig stays awake. other is a second suspended rig that cannot hold this
// sling's source-workflow root.
func singletonScanCity(t *testing.T) (city, active, parked, other string, cfg *config.City) {
	t.Helper()
	city, active, _ = inheritCityStoresFixture(t)
	parked = filepath.Join(city, "parked")
	other = filepath.Join(city, "other")
	cfg = &config.City{Rigs: []config.Rig{
		{Name: "foundations", Path: active, Prefix: "fo"},
		{Name: "parked", Path: parked, Prefix: "pk", Suspended: true},
		{Name: "other", Path: other, Prefix: "ot", Suspended: true},
	}}
	return city, active, parked, other, cfg
}

func singletonOpen(cfg *config.City, city, storeDir, sourceID string, target config.Agent, stores map[string]beads.Store) (opened []string, views []convoyStoreView, err error) {
	views, skips, err := openSlingSingletonViews(cfg, city, storeDir, sourceID, target, func(excluded map[string][]string) ([]convoyStoreView, []sourceWorkflowStoreSkip, error) {
		return openSourceWorkflowStoresWithProvider(cfg, city, "", func(string) string { return "bd" }, func(dir string) (beads.Store, error) {
			opened = append(opened, dir)
			for path, st := range stores {
				if samePath(path, dir) {
					return st, nil
				}
			}
			return beads.NewMemStore(), nil
		}, excluded)
	})
	if err != nil {
		return opened, nil, err
	}
	if len(skips) != 0 {
		return opened, nil, fmt.Errorf("skips = %v", skips)
	}
	return opened, views, nil
}

func pathOpened(opened []string, dir string) bool {
	for _, got := range opened {
		if samePath(got, dir) {
			return true
		}
	}
	return false
}

func putSingletonRoot(t *testing.T, store beads.Store, id, sourceID, sourceStoreRef string) {
	t.Helper()
	// MemStore.Create mints its own id unless HonorExplicitIDs is set, and it
	// always stores status open. LiveFor still returns that root.
	if mem, ok := store.(*beads.MemStore); ok {
		mem.HonorExplicitIDs = true
	}
	if _, err := store.Create(beads.Bead{
		ID:     id,
		Title:  id,
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			"gc.kind":                                "workflow",
			"gc.source_bead_id":                      sourceID,
			sourceworkflow.SourceStoreRefMetadataKey: sourceStoreRef,
		},
	}); err != nil {
		t.Fatalf("Create(%s): %v", id, err)
	}
}

// TestSlingSingletonViewsSkipUnrelatedSuspended: a suspended rig that is
// neither the scope store, the source bead's rig, nor the target agent's rig
// is not opened. Each of those three is opened even while suspended.
func TestSlingSingletonViewsSkipUnrelatedSuspended(t *testing.T) {
	city, active, parked, other, cfg := singletonScanCity(t)
	awake := config.Agent{Name: "worker", Dir: "foundations"}
	for _, tc := range []struct {
		name, storeDir, sourceID string
		target                   config.Agent
		wantParked               bool
	}{
		{name: "unrelated", storeDir: active, sourceID: "fo-work", target: awake},
		{name: "source rig", storeDir: active, sourceID: "pk-work", target: awake, wantParked: true},
		{name: "scope store", storeDir: parked, sourceID: "fo-work", target: awake, wantParked: true},
		{name: "target rig", storeDir: active, sourceID: "fo-work", target: config.Agent{Name: "worker", Dir: "parked"}, wantParked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opened, _, err := singletonOpen(cfg, city, tc.storeDir, tc.sourceID, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			if pathOpened(opened, other) {
				t.Fatalf("opened %v, want %s left closed", opened, other)
			}
			if pathOpened(opened, parked) != tc.wantParked {
				t.Fatalf("opened %v; parked opened=%v, want %v", opened, pathOpened(opened, parked), tc.wantParked)
			}
			if !pathOpened(opened, active) || !pathOpened(opened, city) {
				t.Fatalf("opened %v, want the city and the awake rig", opened)
			}
		})
	}
}

// TestSlingSingletonScanFindsInProgressRoot: the stores the scan does open
// still surface an in-progress root, including a root that lives in a
// suspended rig the scan kept. A root that exists only in a suspended rig
// the scan skipped stays unseen because that store is not opened.
func TestSlingSingletonScanFindsInProgressRoot(t *testing.T) {
	city, active, parked, other, cfg := singletonScanCity(t)
	activeStore := beads.NewMemStore()
	parkedStore := beads.NewMemStore()
	otherStore := beads.NewMemStore()
	stores := map[string]beads.Store{city: beads.NewMemStore(), active: activeStore, parked: parkedStore, other: otherStore}
	awake := config.Agent{Name: "worker", Dir: "foundations"}

	t.Run("awake store", func(t *testing.T) {
		const beadID = "fo-work"
		selected := workflowStoreRefForDir(active, city, "city", cfg)
		putSingletonRoot(t, activeStore, "wf-awake", beadID, selected)
		putSingletonRoot(t, otherStore, "wf-other", beadID, selected)
		opened, views, err := singletonOpen(cfg, city, active, beadID, awake, stores)
		if err != nil {
			t.Fatal(err)
		}
		if pathOpened(opened, other) {
			t.Fatalf("opened %v, want %s left closed", opened, other)
		}
		ids := singletonRootIDs(t, views, city, cfg, beadID, selected)
		if !slices.Contains(ids, "wf-awake") || slices.Contains(ids, "wf-other") {
			t.Fatalf("roots = %v, want wf-awake and not wf-other", ids)
		}
	})

	t.Run("suspended source rig", func(t *testing.T) {
		const beadID = "pk-work"
		selected := workflowStoreRefForDir(parked, city, "city", cfg)
		putSingletonRoot(t, parkedStore, "wf-parked", beadID, selected)
		opened, views, err := singletonOpen(cfg, city, parked, beadID, awake, stores)
		if err != nil {
			t.Fatal(err)
		}
		if !pathOpened(opened, parked) {
			t.Fatalf("opened %v, want the suspended source rig", opened)
		}
		if pathOpened(opened, other) {
			t.Fatalf("opened %v, want %s left closed", opened, other)
		}
		ids := singletonRootIDs(t, views, city, cfg, beadID, selected)
		if !slices.Contains(ids, "wf-parked") {
			t.Fatalf("roots = %v, want wf-parked", ids)
		}
	})
}

func singletonRootIDs(t *testing.T, views []convoyStoreView, city string, cfg *config.City, beadID, selected string) []string {
	t.Helper()
	var ids []string
	for _, view := range views {
		roots, err := sourceworkflow.ListLiveRoots(beadstest.GraphMolecule(view.store), beadID, selected, workflowStoreRefForDir(view.path, city, "city", cfg))
		if err != nil {
			t.Fatalf("ListLiveRoots(%s): %v", view.path, err)
		}
		for _, root := range roots {
			ids = append(ids, root.ID)
		}
	}
	return ids
}
