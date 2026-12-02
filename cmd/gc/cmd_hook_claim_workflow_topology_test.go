package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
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

// TestConcurrentWorkflowHookClaimsHaveOneStepOwner races two pool sessions
// through `gc hook --claim` from one candidate snapshot that lists the
// expanded root first, a child a third live session holds second, and the
// only ready sibling third. Claims run through the real SQLite claim CAS, so
// the store — not the test — picks the winner. Exactly one session receives
// and owns the sibling, the other receives no work, and neither the root nor
// the live child changes: the root must never be the consolation prize.
func TestConcurrentWorkflowHookClaimsHaveOneStepOwner(t *testing.T) {
	opened, err := beads.OpenSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	store := opened.(*beads.SQLiteStore)
	t.Cleanup(func() { _ = store.CloseStore() })
	create := func(b beads.Bead) beads.Bead {
		t.Helper()
		created, err := store.Create(b)
		if err != nil {
			t.Fatalf("create %q: %v", b.Title, err)
		}
		return created
	}
	get := func(id string) beads.Bead {
		t.Helper()
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		return b
	}
	stepMeta := func(rootID string) map[string]string {
		return map[string]string{beadmeta.RootBeadIDMetadataKey: rootID, beadmeta.RoutedToMetadataKey: "worker"}
	}

	root := create(beads.Bead{Title: "workflow", Type: "molecule", Metadata: expandedWorkflowRootMeta()})
	child := create(beads.Bead{Title: "implement", Type: "task", Metadata: stepMeta(root.ID)})
	inProgress, live := "in_progress", "live-session"
	if err := store.Update(child.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &live}); err != nil {
		t.Fatal(err)
	}
	sibling := create(beads.Bead{Title: "review", Type: "task", Metadata: stepMeta(root.ID)})
	rootBefore, childBefore := get(root.ID), get(child.ID)
	snapshotRows, err := json.Marshal([]beads.Bead{rootBefore, childBefore, get(sibling.ID)})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := string(snapshotRows)
	countBeads := func() int {
		t.Helper()
		all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
		if err != nil {
			t.Fatalf("list beads: %v", err)
		}
		return len(all)
	}
	beadsBefore := countBeads()

	// Both sessions read the snapshot before either may claim. The wait is
	// bounded so a claimant that never queries fails the run instead of
	// hanging it.
	const barrierTimeout = 10 * time.Second
	var arrivedMu sync.Mutex
	arrived := 0
	bothRead := make(chan struct{})
	readSnapshot := func() error {
		arrivedMu.Lock()
		arrived++
		if arrived == 2 {
			close(bothRead)
		}
		arrivedMu.Unlock()
		select {
		case <-bothRead:
			return nil
		case <-time.After(barrierTimeout):
			return errors.New("timed out waiting for both claimants to read the snapshot")
		}
	}

	var claimsMu sync.Mutex
	var claims []string
	claimantOps := func() hookClaimOps {
		return hookClaimOps{
			Runner: func(string, string) (string, error) {
				if err := readSnapshot(); err != nil {
					return "", err
				}
				return snapshot, nil
			},
			Claim: func(_ context.Context, _ string, _ []string, id, assignee string) (beads.Bead, bool, error) {
				claimsMu.Lock()
				claims = append(claims, id)
				claimsMu.Unlock()
				return hookClaimThroughStore(id, assignee, func() (beads.Bead, bool, error) {
					return store.Claim(id, assignee)
				}, store.Get)
			},
			Release: func(_ context.Context, _ string, _ []string, id, assignee string) (bool, error) {
				current, err := store.Get(id)
				if err != nil || current.Status != "in_progress" || current.Assignee != assignee {
					return false, err
				}
				status, none := "open", ""
				return true, store.Update(id, beads.UpdateOpts{Status: &status, Assignee: &none})
			},
			ReadWorkMeta: func(_ context.Context, _ string, _ []string, id, _ string) (beads.Bead, error) {
				return store.Get(id)
			},
			ListContinuation: func(_ context.Context, _ string, _ []string, rootID, group string) ([]beads.Bead, error) {
				return store.List(beads.ListQuery{
					Status:   "open",
					Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: rootID, "gc.continuation_group": group},
				})
			},
			AssignContinuation: func(_ context.Context, _ string, _ []string, id, assignee string) error {
				return store.Update(id, beads.UpdateOpts{Assignee: &assignee})
			},
			WorkflowStore:            func(context.Context, string, []string, string, string) beads.Store { return store },
			StampWorkMeta:            func(context.Context, string, []string, string, string, map[string]string) error { return nil },
			StampSessionClaim:        func(string, string) error { return nil },
			PublishRunMap:            func(string, string, ...string) error { return nil },
			EmitExecutionStepStarted: func(beads.Bead, string, []string, string) {},
			EmitClaimRejected:        func(string, string, string) {},
			EnqueueContinuationNudge: func(string, string, io.Writer) {},
			ResolveWorkBranch:        func(hookClaimWorkTree) string { return "" },
			ResolveSessionWorkDir:    func(string) string { return "" },
			DrainAck:                 func(io.Writer) error { return nil },
		}
	}

	type claimRun struct {
		code           int
		stdout, stderr string
	}
	claimants := []string{"worker-a", "worker-b"}
	runs := make([]claimRun, len(claimants))
	var wg sync.WaitGroup
	for i, assignee := range claimants {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, stdout, stderr := doTopologyHookClaim(t, claimantOps(), assignee)
			runs[i] = claimRun{code: code, stdout: stdout, stderr: stderr}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * barrierTimeout):
		t.Fatal("concurrent hook claims did not finish")
	}

	winner := ""
	drains := 0
	for i, run := range runs {
		if run.code != 0 {
			t.Fatalf("%s: doHookClaim = %d, want 0; stdout=%s stderr=%s", claimants[i], run.code, run.stdout, run.stderr)
		}
		result := hookClaimReceipt(t, run.stdout)
		switch result.Action {
		case "work":
			if result.BeadID != sibling.ID {
				t.Fatalf("%s received %q, want only the ready sibling %s (root %s, live child %s); stdout=%s", claimants[i], result.BeadID, sibling.ID, root.ID, child.ID, run.stdout)
			}
			if result.Assignee != claimants[i] || result.Reason != "claimed" {
				t.Fatalf("%s work receipt = assignee %q reason %q, want assignee %q reason claimed", claimants[i], result.Assignee, result.Reason, claimants[i])
			}
			if winner != "" {
				t.Fatalf("both %s and %s received the sibling %s", winner, claimants[i], sibling.ID)
			}
			winner = claimants[i]
		case "drain":
			if result.Reason != "no_work" || result.BeadID != "" {
				t.Fatalf("%s drain receipt = %+v, want no_work with no bead", claimants[i], result)
			}
			drains++
		default:
			t.Fatalf("%s reported action %q, want work or drain; stdout=%s", claimants[i], result.Action, run.stdout)
		}
	}
	if winner == "" || drains != 1 {
		t.Fatalf("winner %q with %d drains, want one claimant to receive the sibling %s and the other to drain; runs=%+v", winner, drains, sibling.ID, runs)
	}
	for _, claimed := range claims {
		if claimed == root.ID || claimed == child.ID {
			t.Fatalf("claim CAS ran on %s (claims=%v); only the ready sibling may reach mutation", claimed, claims)
		}
	}
	if got := get(sibling.ID); got.Status != "in_progress" || got.Assignee != winner || got.ClaimFence != 1 {
		t.Fatalf("sibling = status %q assignee %q fence %d, want in_progress owned by %s after one ownership transition", got.Status, got.Assignee, got.ClaimFence, winner)
	}
	if got := get(root.ID); got.Status != rootBefore.Status || got.Assignee != rootBefore.Assignee || got.ClaimFence != rootBefore.ClaimFence {
		t.Fatalf("root = status %q assignee %q fence %d, want unchanged %q %q %d", got.Status, got.Assignee, got.ClaimFence, rootBefore.Status, rootBefore.Assignee, rootBefore.ClaimFence)
	}
	if got := get(child.ID); got.Status != childBefore.Status || got.Assignee != childBefore.Assignee || got.ClaimFence != childBefore.ClaimFence {
		t.Fatalf("live child = status %q assignee %q fence %d, want unchanged %q %q %d", got.Status, got.Assignee, got.ClaimFence, childBefore.Status, childBefore.Assignee, childBefore.ClaimFence)
	}
	if got := countBeads(); got != beadsBefore {
		t.Fatalf("bead count = %d, want %d: a claim must not create beads", got, beadsBefore)
	}

	// A store that reports a successful mutation owned by another claimant is
	// a lost race, not a claim: the post-mutation classification must reject
	// it and surface the true owner.
	t.Run("duplicate success mutation is rejected", func(t *testing.T) {
		canonical := beads.Bead{ID: "step-1", Status: "in_progress", Assignee: "claimant-a"}
		gotBead, ok, err := hookClaimThroughStore("step-1", "claimant-b",
			func() (beads.Bead, bool, error) {
				return beads.Bead{ID: "step-1", Status: "in_progress", Assignee: "claimant-a"}, true, nil
			},
			func(string) (beads.Bead, error) { return canonical, nil })
		if err != nil {
			t.Fatalf("hookClaimThroughStore: %v", err)
		}
		if ok {
			t.Fatal("hookClaimThroughStore ok = true, want false: a success projection owned by another claimant is a lost race")
		}
		if gotBead.Assignee != "claimant-a" {
			t.Fatalf("returned bead assignee = %q, want the true owner claimant-a", gotBead.Assignee)
		}
	})
}

// hookClaimReceipt decodes the single JSON receipt a claim prints.
func hookClaimReceipt(t *testing.T, stdout string) hookClaimJSONResult {
	t.Helper()
	var result hookClaimJSONResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &result); err != nil {
		t.Fatalf("decode claim receipt %q: %v", stdout, err)
	}
	return result
}
