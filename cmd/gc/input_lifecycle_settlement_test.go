package main

// Compiled end-to-end coverage for the input_lifecycle declaration (#8870).
// A workflow compiled with input_lifecycle = "graph" owns settling its input
// convoy's work: when the input settles mid-run, the claim path must keep
// serving the workflow's tail instead of retiring it as done. The drive loop
// interleaves the real claim-path retirement — retireDoneWorkflowCandidates
// over the production workflowInputDone verdict and skipDoneWorkflow retire
// seams — with control dispatch and one-at-a-time worker claims, so the buggy
// shape (retirement closing the tail the moment the input settles) fails the
// assertions rather than silently passing.
//
// The tests mutate package-level seams (slingPokeController, the feature
// flags), so none of them is parallel.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/runtime"
)

const inputLifecycleFormulaName = "input-lifecycle-notice"

// inputLifecycleNoticeCountMetadata counts notice executions on the workflow
// root. A test-local key (not the gc. registry) on purpose: it observes the
// tail ran, it is not contract.
const inputLifecycleNoticeCountMetadata = "test_notice_count"

// inputLifecycleCheckScript fails its first invocation and passes from the
// second on, counting runs beside itself. A checked step whose gate needs one
// retry proves the workflow's control machinery is still alive — spawning the
// next attempt — after the input settled.
const inputLifecycleCheckScript = `#!/bin/sh
COUNT_FILE="$(dirname "$0")/report-check.count"
n=0
[ -f "$COUNT_FILE" ] && n=$(cat "$COUNT_FILE")
n=$((n+1))
echo "$n" > "$COUNT_FILE"
[ "$n" -ge 2 ] && exit 0
exit 1
`

// inputLifecycleFormulaTOML is the workflow under test: settle-input (whose
// execution settles the input member, standing in for the external input
// lane), a checked report that needs one gate retry, and notice — the tail
// the pre-fix retirement closed as skipped. notice also carries a copied
// gc.input_convoy_id stamp, pinning that a step may carry the copy.
func inputLifecycleFormulaTOML(lifecycle string) string {
	return fmt.Sprintf(`formula = %q
description = "input_lifecycle settlement e2e (#8870)"
input_lifecycle = %q

[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "settle-input"
title = "Settle the input work"

[[steps]]
id = "report"
title = "Checked report"
needs = ["settle-input"]

[steps.check]
max_attempts = 2

[steps.check.check]
mode = "exec"
path = ".gc/scripts/report-check.sh"
timeout = "30s"

[[steps]]
id = "notice"
title = "Notice after settlement"
needs = ["report"]
metadata = { "gc.input_convoy_id" = "{{convoy_id}}" }
`, inputLifecycleFormulaName, lifecycle)
}

type inputLifecycleFixture struct {
	store    *beads.MemStore
	rootID   string
	convoyID string
	memberID string
	cityPath string
}

// startInputLifecycleSettlementWorkflow slings the formula over an input
// convoy whose single member starts open, so the input settles mid-run when
// the settle-input step executes.
func startInputLifecycleSettlementWorkflow(t *testing.T, lifecycle string) inputLifecycleFixture {
	t.Helper()
	cityPath := t.TempDir()
	scriptDir := filepath.Join(cityPath, ".gc", "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("mkdir scripts: %v", err)
	}
	if err := os.WriteFile(filepath.Join(scriptDir, "report-check.sh"), []byte(inputLifecycleCheckScript), 0o755); err != nil {
		t.Fatalf("write check script: %v", err)
	}
	// The exec check resolves its script against the city root, which it finds
	// by city.toml.
	cityToml := "[workspace]\nname = \"test-city\"\nprovider = \"claude\"\n\n[providers.claude]\nbase = \"builtin:claude\"\n\n[[agent]]\nname = \"worker\"\nmax_active_sessions = 1\n\n[[agent]]\nname = \"control-dispatcher\"\nmax_active_sessions = 1\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, inputLifecycleFormulaName+".toml"), []byte(inputLifecycleFormulaTOML(lifecycle)), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	runner := newFakeRunner()
	cfg := &config.City{
		Daemon:        config.DaemonConfig{FormulaV2: boolPtr(true)},
		Workspace:     config.Workspace{Name: "test-city"},
		FormulaLayers: config.FormulaLayers{City: []string{formulaDir}},
		Agents:        []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(1)}},
	}
	addTestControlDispatcherAgents(cfg, "")
	applyFeatureFlags(cfg)
	t.Cleanup(func() { applyFeatureFlags(&config.City{}) })

	store := beads.NewMemStore()
	member, err := store.Create(beads.Bead{Title: "input work", Type: "task"})
	if err != nil {
		t.Fatalf("create input member: %v", err)
	}
	conv, err := store.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create input convoy: %v", err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, conv.ID, member.ID); err != nil {
		t.Fatalf("track input member: %v", err)
	}

	deps, stdout, stderr := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = slingDepsWithStore(deps, store)
	deps.CityPath = cityPath
	worker, ok := resolveAgentIdentity(cfg, "worker", "")
	if !ok {
		t.Fatal("resolveAgentIdentity(worker) failed")
	}
	oldPoke := slingPokeController
	slingPokeController = func(string) error { return nil }
	t.Cleanup(func() { slingPokeController = oldPoke })

	opts := testOpts(worker, conv.ID)
	opts.OnFormula = inputLifecycleFormulaName
	if code := doSling(opts, deps, store, stdout, stderr); code != 0 {
		t.Fatalf("doSling returned %d; stderr=%s", code, stderr.String())
	}
	roots, err := store.ListByMetadata(map[string]string{"gc.input_convoy_id": conv.ID, "gc.kind": "workflow"}, 1)
	if err != nil || len(roots) != 1 {
		t.Fatalf("workflow roots = %d err=%v", len(roots), err)
	}
	return inputLifecycleFixture{store: store, rootID: roots[0].ID, convoyID: conv.ID, memberID: member.ID, cityPath: cityPath}
}

// executeInputLifecycleWorkerBead plays the worker for one executable step.
// settle-input's execution settles the input member — the external input lane
// finishing while the workflow runs. notice counts its executions on the root.
func executeInputLifecycleWorkerBead(t *testing.T, fx inputLifecycleFixture, bead beads.Bead) {
	t.Helper()
	ref := beadRef(bead)
	switch {
	case strings.Contains(ref, ".settle-input"):
		if err := fx.store.Close(fx.memberID); err != nil {
			t.Fatalf("close input member: %v", err)
		}
	case strings.Contains(ref, ".notice"):
		root := mustGetMemBead(t, fx.store, fx.rootID)
		count := 0
		if raw := root.Metadata[inputLifecycleNoticeCountMetadata]; raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				t.Fatalf("parse notice count %q: %v", raw, err)
			}
			count = parsed
		}
		count++
		if err := fx.store.SetMetadata(fx.rootID, inputLifecycleNoticeCountMetadata, strconv.Itoa(count)); err != nil {
			t.Fatalf("count notice: %v", err)
		}
	}
	if err := fx.store.SetMetadata(bead.ID, "gc.outcome", "pass"); err != nil {
		t.Fatalf("SetMetadata(gc.outcome=pass): %v", err)
	}
	if err := fx.store.Close(bead.ID); err != nil {
		t.Fatalf("Close(%s): %v", bead.ID, err)
	}
}

// runInputLifecycleSettlement drives the workflow to a terminal root with the
// claim path's input retirement running every round, mirroring `gc hook
// --claim`'s order: process control work, retire candidates whose workflow's
// input has settled, then claim from what survives — one bead at a time.
func runInputLifecycleSettlement(t *testing.T, fx inputLifecycleFixture) {
	t.Helper()
	const workerSession = "worker"
	retireOpts := hookClaimOptions{
		IdentityCandidates: []string{workerSession},
		RouteTargets:       []string{workerSession},
	}
	retireOps := hookClaimOps{
		InputVerdict: func(ctx context.Context, _ string, _ []string, candidate beads.Bead, identityCandidates []string, _ workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputDone(ctx, beadstest.Work(fx.store), candidate, identityCandidates, nil)
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			return skipDoneWorkflow(fx.store, verdict.RootID)
		},
	}
	for round := 0; round < 200; round++ {
		if mustGetMemBead(t, fx.store, fx.rootID).Status == "closed" {
			return
		}
		progressed := false
		for _, bead := range memGraphReady(t, fx.store) {
			if !graphroute.IsControlDispatcherKind(bead.Metadata["gc.kind"]) {
				continue
			}
			result, err := dispatch.ProcessControl(beadstest.Graph(fx.store), bead, dispatch.ProcessOptions{CityPath: fx.cityPath, Work: beadstest.Work(fx.store)})
			if err != nil {
				if errors.Is(err, dispatch.ErrControlPending) {
					continue
				}
				t.Fatalf("ProcessControl(%s): %v", bead.ID, err)
			}
			progressed = progressed || result.Processed
		}
		retireDoneWorkflowCandidates(memGraphReady(t, fx.store), retireOpts, retireOps, fx.cityPath, io.Discard)
		ready := memGraphReady(t, fx.store)
		for {
			if i, ok := firstClaimableGraphWorkerBead(ready, workerSession); ok {
				candidate := ready[i]
				writer, ok := beads.ConditionalWriterFor(fx.store)
				if !ok {
					t.Fatal("memory workflow store does not support conditional claims")
				}
				assignee := workerSession
				if err := writer.UpdateIfMatch(candidate.ID, candidate.Revision, beads.UpdateOpts{Assignee: &assignee}); err != nil {
					t.Fatalf("claim routed worker bead %s: %v", candidate.ID, err)
				}
				ready[i] = mustGetMemBead(t, fx.store, candidate.ID)
			}
			bead, ok, err := selectExecutableGraphWorkerBead(ready, workerSession)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			executeInputLifecycleWorkerBead(t, fx, bead)
			progressed = true
			ready = memGraphReady(t, fx.store)
		}
		if progressed {
			continue
		}
		var summary []string
		for _, bead := range ready {
			summary = append(summary, fmt.Sprintf("%s kind=%s ref=%s assignee=%s status=%s outcome=%s",
				bead.ID, bead.Metadata["gc.kind"], beadRef(bead), bead.Assignee, bead.Status, bead.Metadata["gc.outcome"]))
		}
		t.Fatalf("workflow %s made no progress; ready=%v", fx.rootID, summary)
	}
	t.Fatalf("workflow %s did not finish within round budget", fx.rootID)
}

// TestInputLifecycleCompiledSettlementToNotice is the compiled #8870 success
// path: the compiler stamps the graph declaration on the root, the input
// settles mid-run, and the workflow still runs its whole tail — the checked
// report retries its gate and passes, notice runs exactly once, and the root
// finalizes pass.
func TestInputLifecycleCompiledSettlementToNotice(t *testing.T) {
	t.Run("graph", func(t *testing.T) {
		fx := startInputLifecycleSettlementWorkflow(t, "graph")

		root := mustGetMemBead(t, fx.store, fx.rootID)
		if got := root.Metadata[beadmeta.InputLifecycleMetadataKey]; got != beadmeta.InputLifecycleGraph {
			t.Fatalf("root %s = %q, want %q (compiler stamp)", beadmeta.InputLifecycleMetadataKey, got, beadmeta.InputLifecycleGraph)
		}

		runInputLifecycleSettlement(t, fx)

		root = mustGetMemBead(t, fx.store, fx.rootID)
		if root.Status != "closed" || root.Metadata["gc.outcome"] != "pass" {
			t.Fatalf("root = %s/%s, want closed/pass", root.Status, root.Metadata["gc.outcome"])
		}
		if got := root.Metadata[inputLifecycleNoticeCountMetadata]; got != "1" {
			t.Fatalf("notice count = %q, want exactly one notice after settlement", got)
		}
		countRaw, err := os.ReadFile(filepath.Join(fx.cityPath, ".gc", "scripts", "report-check.count"))
		if err != nil {
			t.Fatalf("read report-check.count: %v", err)
		}
		if got := strings.TrimSpace(string(countRaw)); got != "2" {
			t.Fatalf("report check ran %s times, want 2 (fail, then pass after retry)", got)
		}
		if member := mustGetMemBead(t, fx.store, fx.memberID); member.Status != "closed" {
			t.Fatalf("input member = %s, want closed", member.Status)
		}
	})

	// The control leg: an explicit external declaration keeps the
	// terminal-input retirement. The same drive loop, the same mid-run
	// settlement — but the claim path retires the workflow the moment the
	// input settles, so the tail never runs and the root closes skipped.
	// A graph branch that widened to "any stamp keeps the workflow" would
	// flip this leg and the unit pin together.
	t.Run("external", func(t *testing.T) {
		fx := startInputLifecycleSettlementWorkflow(t, "external")

		root := mustGetMemBead(t, fx.store, fx.rootID)
		if got := root.Metadata[beadmeta.InputLifecycleMetadataKey]; got != beadmeta.InputLifecycleExternal {
			t.Fatalf("root %s = %q, want %q (compiler stamp)", beadmeta.InputLifecycleMetadataKey, got, beadmeta.InputLifecycleExternal)
		}

		runInputLifecycleSettlement(t, fx)

		root = mustGetMemBead(t, fx.store, fx.rootID)
		if root.Status != "closed" || root.Metadata["gc.outcome"] != "skipped" {
			t.Fatalf("root = %s/%s, want closed/skipped (terminal-input retirement)", root.Status, root.Metadata["gc.outcome"])
		}
		if got := root.Metadata[inputLifecycleNoticeCountMetadata]; got != "" {
			t.Fatalf("notice count = %q, want none: the tail retired with the workflow", got)
		}
		if member := mustGetMemBead(t, fx.store, fx.memberID); member.Status != "closed" {
			t.Fatalf("input member = %s, want closed", member.Status)
		}
	})
}
