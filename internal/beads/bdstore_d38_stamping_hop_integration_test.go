//go:build integration

package beads_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest/stampinghop"
)

// D38 stamping-hop e2e: a real bd (GC_TEST_BD_BIN, 1.4.x) attached by
// `bd connect` to a real bd serve behind a hop that applies the Beads Cloud
// gateway's actor stamping (stampinghop.StampingHop). Two agents of one city
// share the developer's token, as they do on Beads Cloud.
//
//	GC_TEST_BD_BIN=/path/to/bd-1.4.0 go test -tags integration ./internal/beads -run D38StampingHop

const (
	d38AgentA = "city/worker-1"
	d38AgentB = "city/worker-2"
)

// d38HopStore is agent's BdStore on the hop's client workspace: its bd runs
// as agent (BEADS_ACTOR) with the developer's token, as a session's does.
func d38HopStore(hop *stampinghop.StampingHop, agent string) *beads.BdStore {
	return beads.NewBdStore(hop.ClientDir(), beads.ExecCommandRunnerWithExactEnvContext(context.Background(), hop.EnvMap(agent)))
}

// TestD38StampingHopServerClaimStoresTheSubject is the control: the hop
// really stamps, so bd's own claim (1.5.2's Claim, `bd update --claim`) stores
// the developer's subject as the holder, not the agent.
func TestD38StampingHopServerClaimStoresTheSubject(t *testing.T) {
	hop := stampinghop.StartStampingHop(t, stampinghop.RequireStampingHopTools(t, os.Getenv("GC_TEST_BD_BIN")))
	id := hop.Create("control")

	if _, _, err := d38HopStore(hop, d38AgentA).Claim(id); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if status, assignee := hop.Row(id); status != "in_progress" || assignee != stampinghop.StampingHopSubject {
		t.Fatalf("%s after bd's own claim = %s/%q, want in_progress held by the stamped subject %q (the D38 hazard)", id, status, assignee, stampinghop.StampingHopSubject)
	}
	if len(hop.Overrides()) == 0 {
		t.Fatal("the hop overrode no actor; it is not stamping")
	}
}

// TestD38StampingHopGuardedClaimKeepsEachAgentAsHolder: through the stamping
// hop, ClaimFor on the http workspace keeps the agent as the holder, refuses
// the second agent, accepts the holder's re-claim, serves a slung bead to its
// assignee only, and lets exactly one of two racing agents win.
func TestD38StampingHopGuardedClaimKeepsEachAgentAsHolder(t *testing.T) {
	hop := stampinghop.StartStampingHop(t, stampinghop.RequireStampingHopTools(t, os.Getenv("GC_TEST_BD_BIN")))
	storeA, storeB := d38HopStore(hop, d38AgentA), d38HopStore(hop, d38AgentB)

	t.Run("two agents, one bead", func(t *testing.T) {
		id := hop.Create("two agents")
		claimed, won, err := storeA.ClaimFor(id, d38AgentA)
		if err != nil || !won || claimed.Assignee != d38AgentA || claimed.Status != "in_progress" {
			t.Fatalf("A ClaimFor = (%+v, %v, %v), want won in_progress by %s", claimed, won, err, d38AgentA)
		}
		if _, won, err := storeB.ClaimFor(id, d38AgentB); err != nil || won {
			t.Fatalf("B ClaimFor of A's bead = (%v, %v), want lost", won, err)
		}
		if status, assignee := hop.Row(id); status != "in_progress" || assignee != d38AgentA {
			t.Fatalf("%s = %s/%q, want in_progress held by %s", id, status, assignee, d38AgentA)
		}
	})

	t.Run("re-claim by the holder", func(t *testing.T) {
		id := hop.Create("re-claim")
		if _, won, err := storeA.ClaimFor(id, d38AgentA); err != nil || !won {
			t.Fatalf("A ClaimFor = (%v, %v), want won", won, err)
		}
		again, won, err := storeA.ClaimFor(id, d38AgentA)
		if err != nil || !won || again.Assignee != d38AgentA {
			t.Fatalf("A re-claim = (%+v, %v, %v), want the idempotent win", again, won, err)
		}
		if status, assignee := hop.Row(id); status != "in_progress" || assignee != d38AgentA {
			t.Fatalf("%s = %s/%q, want in_progress held by %s", id, status, assignee, d38AgentA)
		}
	})

	t.Run("slung bead", func(t *testing.T) {
		id := hop.Create("slung")
		if _, errOut, code := hop.Bd("", "update", id, "--assignee", d38AgentB); code != 0 {
			t.Fatalf("sling %s to %s: exit %d: %s", id, d38AgentB, code, errOut)
		}
		if status, assignee := hop.Row(id); status != "open" || assignee != d38AgentB {
			t.Fatalf("%s after the sling = %s/%q, want open for %s", id, status, assignee, d38AgentB)
		}
		if _, won, err := storeA.ClaimFor(id, d38AgentA); err != nil || won {
			t.Fatalf("A ClaimFor of B's slung bead = (%v, %v), want lost", won, err)
		}
		claimed, won, err := storeB.ClaimFor(id, d38AgentB)
		if err != nil || !won || claimed.Assignee != d38AgentB {
			t.Fatalf("B ClaimFor of its slung bead = (%+v, %v, %v), want won", claimed, won, err)
		}
		if status, assignee := hop.Row(id); status != "in_progress" || assignee != d38AgentB {
			t.Fatalf("%s = %s/%q, want in_progress held by %s", id, status, assignee, d38AgentB)
		}
	})

	t.Run("lost race", func(t *testing.T) {
		for round := 0; round < 3; round++ {
			id := hop.Create("race")
			type outcome struct {
				agent string
				won   bool
				err   error
			}
			results := make([]outcome, 2)
			var start, done sync.WaitGroup
			start.Add(1)
			for i, pair := range []struct {
				agent string
				store *beads.BdStore
			}{{d38AgentA, storeA}, {d38AgentB, storeB}} {
				done.Add(1)
				go func(i int, agent string, store *beads.BdStore) {
					defer done.Done()
					start.Wait()
					_, won, err := store.ClaimFor(id, agent)
					results[i] = outcome{agent, won, err}
				}(i, pair.agent, pair.store)
			}
			start.Done()
			done.Wait()
			winners := []string{}
			for _, r := range results {
				if r.err != nil {
					t.Fatalf("round %d: %s ClaimFor error: %v", round, r.agent, r.err)
				}
				if r.won {
					winners = append(winners, r.agent)
				}
			}
			if len(winners) != 1 {
				t.Fatalf("round %d: winners = %v, want exactly one", round, winners)
			}
			if status, assignee := hop.Row(id); status != "in_progress" || assignee != winners[0] {
				t.Fatalf("round %d: %s = %s/%q, want in_progress held by the winner %s", round, id, status, assignee, winners[0])
			}
		}
	})

	t.Run("release by the holder", func(t *testing.T) {
		id := hop.Create("release")
		if _, won, err := storeA.ClaimFor(id, d38AgentA); err != nil || !won {
			t.Fatalf("A ClaimFor = (%v, %v), want won", won, err)
		}
		if released, err := storeB.ReleaseIfCurrent(id, d38AgentB); err != nil || released {
			t.Fatalf("B ReleaseIfCurrent of A's bead = (%v, %v), want not released", released, err)
		}
		if released, err := storeA.ReleaseIfCurrent(id, d38AgentA); err != nil || !released {
			t.Fatalf("A ReleaseIfCurrent = (%v, %v), want released", released, err)
		}
		if status, assignee := hop.Row(id); status != "open" || assignee != "" {
			t.Fatalf("%s after the release = %s/%q, want open and unassigned", id, status, assignee)
		}
	})

	for _, o := range hop.Overrides() {
		if strings.Contains(o, "assignee") {
			t.Fatalf("the hop recorded an assignee override %q; only the principal member may be stamped", o)
		}
	}
}

// TestD38LocalDoltClaimForIsBdsClaim is the local regression against a real
// bd on a local (embedded Dolt) workspace: ClaimFor runs exactly 1.5.2's
// claim, `bd update <id> --claim --json` as the store's BEADS_ACTOR, and the
// row carries what bd's own claim writes.
func TestD38LocalDoltClaimForIsBdsClaim(t *testing.T) {
	bd := stampinghop.RequireStampingHopTools(t, os.Getenv("GC_TEST_BD_BIN"))
	dir, env := stampinghop.LocalBdWorkspace(t, bd)
	env["BEADS_ACTOR"] = d38AgentA
	exec := beads.ExecCommandRunnerWithExactEnvContext(context.Background(), env)
	var calls [][]string
	record := func(dir, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return exec(dir, name, args...)
	}
	store := beads.NewBdStore(dir, record)
	created, err := store.Create(beads.Bead{Title: "local", Type: "task"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	calls = nil
	claimed, won, err := store.ClaimFor(created.ID, d38AgentA)
	if err != nil || !won {
		t.Fatalf("ClaimFor = (%+v, %v, %v), want won", claimed, won, err)
	}
	if want := [][]string{{"bd", "update", created.ID, "--claim", "--json"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("bd calls = %q, want exactly 1.5.2's claim %q", calls, want)
	}
	if claimed.Status != "in_progress" || claimed.Assignee != d38AgentA {
		t.Fatalf("claimed = %+v, want in_progress for the actor %s", claimed, d38AgentA)
	}

	// A second agent loses on bd's own claim, exactly as on 1.5.2.
	envB := map[string]string{}
	for key, value := range env {
		envB[key] = value
	}
	envB["BEADS_ACTOR"] = d38AgentB
	storeB := beads.NewBdStore(dir, beads.ExecCommandRunnerWithExactEnvContext(context.Background(), envB))
	if _, won, err := storeB.ClaimFor(created.ID, d38AgentB); err != nil || won {
		t.Fatalf("B ClaimFor of A's bead = (%v, %v), want lost", won, err)
	}
}
