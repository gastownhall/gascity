package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/dispatch"
)

// expandedWorkflowRootMeta is the metadata compile.go leaves on a graph.v2
// root once it materialized child steps, routed like the pool its steps run
// on so only the topology guard keeps it out of the claim and demand paths.
func expandedWorkflowRootMeta() map[string]string {
	return map[string]string{
		beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
		"gc.formula_contract":                "graph.v2",
		beadmeta.WorkflowExpandedMetadataKey: "true",
		beadmeta.RoutedToMetadataKey:         "worker",
	}
}

// TestExpandedWorkflowParkedRootFinalizesAfterChildCloses pins the parked
// expanded-root lifecycle: while a live session holds the root's only real
// child, and after that child closes, the root is never handed out as fresh
// pool work or counted as worker demand, and workflow-finalize — not a pool
// worker — settles both itself and the root. The edges are the compiler's
// (finalizer blocks on the child, root tracks the finalizer). The expired
// deferral variant leaves the root ready by every generic filter, so only the
// topology guard can keep it from a worker.
func TestExpandedWorkflowParkedRootFinalizesAfterChildCloses(t *testing.T) {
	now := time.Now()
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	parkings := []struct {
		name string
		park func(*beads.Bead)
	}{
		{"future defer_until", func(b *beads.Bead) { b.DeferUntil = &future }},
		{"deferred status", func(b *beads.Bead) { b.IndefinitelyDeferred = true }},
		{"expired defer_until", func(b *beads.Bead) { b.DeferUntil = &past }},
	}
	for _, label := range beadmeta.DispatchHoldLabels {
		parkings = append(parkings, struct {
			name string
			park func(*beads.Bead)
		}{"hold " + label, func(b *beads.Bead) { b.Labels = append(b.Labels, label) }})
	}
	for _, tc := range parkings {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			rootSpec := beads.Bead{Title: "parked workflow", Type: "molecule", Metadata: expandedWorkflowRootMeta()}
			tc.park(&rootSpec)
			root := f.create(rootSpec)
			child := f.step("implement", root.ID, nil)
			inProgress, live := "in_progress", "live-session"
			if err := f.store.Update(child.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &live}); err != nil {
				t.Fatal(err)
			}
			finalizer := f.create(beads.Bead{Title: "finalize", Type: "task", Metadata: map[string]string{
				beadmeta.KindMetadataKey:       beadmeta.KindWorkflowFinalize,
				beadmeta.RootBeadIDMetadataKey: root.ID,
			}})
			if err := f.store.DepAdd(finalizer.ID, child.ID, "blocks"); err != nil {
				t.Fatal(err)
			}
			if err := f.store.DepAdd(root.ID, finalizer.ID, "tracks"); err != nil {
				t.Fatal(err)
			}
			f.served = []string{root.ID, child.ID}
			ops := f.ops()
			// bd reports a store-recorded deferral as status "deferred" on the
			// raw rows the hook reads.
			ops.Runner = func(string, string) (string, error) {
				rows := []beads.Bead{}
				for _, id := range f.served {
					b := f.get(id)
					if b.Status == "closed" {
						continue
					}
					if b.IndefinitelyDeferred {
						b.Status = "deferred"
					}
					rows = append(rows, b)
				}
				out, err := json.Marshal(rows)
				return string(out), err
			}
			finalize := func() error {
				_, err := dispatch.ProcessControl(beadstest.Graph(f.store), f.get(finalizer.ID), dispatch.ProcessOptions{CityPath: t.TempDir()})
				return err
			}
			wantRootNeverOffered := func(stage string) {
				t.Helper()
				if got := runTopologyHookClaim(t, ops); got != "" {
					t.Fatalf("%s: hook handed out %q, want no work (root %s, live child %s)", stage, got, root.ID, child.ID)
				}
				for _, claimed := range f.claims {
					if claimed == root.ID {
						t.Fatalf("%s: claim CAS ran on expanded root %s (claims=%v); topology must be rejected before mutation", stage, root.ID, f.claims)
					}
				}
				if demand := controllerDemandRouteCandidates(f.get(root.ID)); demand != nil {
					t.Fatalf("%s: expanded root counts as worker demand for %v", stage, demand)
				}
			}

			wantRootNeverOffered("child live")
			if err := finalize(); !errors.Is(err, dispatch.ErrControlPending) {
				t.Fatalf("finalize with live child = %v, want ErrControlPending", err)
			}
			if got := f.get(child.ID); got.Status != "in_progress" || got.Assignee != live {
				t.Fatalf("live child = status %q assignee %q, want untouched in_progress %s", got.Status, got.Assignee, live)
			}
			if got := f.get(root.ID); got.Status == "closed" {
				t.Fatalf("root closed while its child was live: %+v", got.Metadata)
			}

			f.closeAs(child.ID, "pass", nil)
			wantRootNeverOffered("child closed, finalize pending")

			if err := finalize(); err != nil {
				t.Fatalf("finalize after child closed: %v", err)
			}
			f.wantClosed(root.ID, "pass")
			f.wantClosed(finalizer.ID, "pass")
			wantRootNeverOffered("finalized")
		})
	}
}

// runTopologyHookClaim runs one `gc hook --claim` as worker-1 on the worker
// route and returns the bead it handed out (empty when none).
func runTopologyHookClaim(t *testing.T, ops hookClaimOps) string {
	t.Helper()
	code, stdout, stderr := doTopologyHookClaim(t, ops, "worker-1")
	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stdout=%s stderr=%s", code, stdout, stderr)
	}
	return hookClaimWorkBead(t, stdout)
}

// doTopologyHookClaim runs one `gc hook --claim --drain-ack --json` for
// assignee on the worker route. It never fails the test itself, so concurrent
// claimants can call it off the test goroutine.
func doTopologyHookClaim(t *testing.T, ops hookClaimOps, assignee string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", t.TempDir(), hookClaimOptions{
		Assignee:           assignee,
		IdentityCandidates: []string{assignee},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}, ops, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// hookClaimWorkBead returns the bead id of the work receipt in a claim's JSON
// output, or empty when the claim handed out no work.
func hookClaimWorkBead(t *testing.T, stdout string) string {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		var result hookClaimJSONResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode claim result %q: %v", line, err)
		}
		if result.Action == "work" {
			return result.BeadID
		}
	}
	return ""
}
