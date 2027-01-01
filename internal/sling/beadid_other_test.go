//go:build !windows

package sling

import (
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

const slingQueryBeadIDRefusal = "sling_query: refusing bead ID"

// TestSlingQueryRefusesABeadIDBdWouldNotRead pins that off Windows a bead ID
// is substituted into a sling_query only when gc's bd store would address it
// as a bead ID: not empty, not starting with '-' and holding no '/' or '@'.
// A forced sling skips the store lookup, so the ID is caller text, and
// runtime.ShellQuote keeps it one sh word without changing how bd reads that
// word.
func TestSlingQueryRefusesABeadIDBdWouldNotRead(t *testing.T) {
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1), SlingQuery: "custom-dispatch {}"}
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}, Agents: []config.Agent{a}}
	for _, id := range bdNonIDSlingBeadIDs {
		runner := newFakeRunner()
		deps := testDeps(cfg, runtime.NewFake(), runner.run)
		_, err := DoSling(SlingOpts{Target: a, BeadOrFormula: id, Force: true}, deps, nil)
		if err == nil || !strings.Contains(err.Error(), slingQueryBeadIDRefusal) {
			t.Errorf("DoSling(%q) = %v, want the bead ID refused", id, err)
		}
		if len(runner.calls) != 0 {
			t.Errorf("DoSling(%q) ran %q", id, runner.calls)
		}
	}
	for _, id := range routableSlingBeadIDs {
		runner := newFakeRunner()
		deps := testDeps(cfg, runtime.NewFake(), runner.run)
		if _, err := DoSling(SlingOpts{Target: a, BeadOrFormula: id, Force: true}, deps, nil); err != nil {
			t.Errorf("DoSling(%q) = %v, want it routed", id, err)
		}
		if want := "custom-dispatch " + runtime.ShellQuote(id); len(runner.calls) != 1 || runner.calls[0] != want {
			t.Errorf("DoSling(%q) ran %q, want %q", id, runner.calls, want)
		}
	}
}

// TestCheckSlingQueryBeadIDOffWindows pins the predicate itself, so each shape
// is refused by this check rather than by an earlier step of a sling.
func TestCheckSlingQueryBeadIDOffWindows(t *testing.T) {
	for _, id := range bdNonIDSlingBeadIDs {
		if err := CheckSlingQueryBeadID(id); err == nil || !strings.Contains(err.Error(), "bead ID") {
			t.Errorf("CheckSlingQueryBeadID(%q) = %v, want a refusal", id, err)
		}
	}
	for _, id := range routableSlingBeadIDs {
		if err := CheckSlingQueryBeadID(id); err != nil {
			t.Errorf("CheckSlingQueryBeadID(%q) = %v, want nil", id, err)
		}
	}
}

// TestSlingBatchRefusesAChildIDBdWouldNotRead pins the same rule for the
// children of a convoy: a child whose ID gc's bd store would not address as a
// bead ID fails on its own, and its siblings, before and after it, still run.
func TestSlingBatchRefusesAChildIDBdWouldNotRead(t *testing.T) {
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1), SlingQuery: "custom-dispatch {}"}
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}, Agents: []config.Agent{a}}
	unfit := []string{"-x", "a/b", "a@b"}
	children := []beads.Bead{{ID: "BL-0", Title: "convoy", Type: "convoy", Status: "open", Metadata: map[string]string{}}}
	for _, id := range append([]string{"BL-1"}, append(unfit, "BL-9")...) {
		children = append(children, beads.Bead{ID: id, Title: "child", Type: "task", Status: "open", ParentID: "BL-0", Metadata: map[string]string{}})
	}
	runner := newFakeRunner()
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps.Store = beadstest.Work(beads.NewMemStoreFrom(0, children, nil))

	result, _ := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: "BL-0"}, deps, deps.Store)
	ran := slices.Clone(runner.calls)
	slices.Sort(ran)
	want := []string{"custom-dispatch " + runtime.ShellQuote("BL-1"), "custom-dispatch " + runtime.ShellQuote("BL-9")}
	if !slices.Equal(ran, want) {
		t.Errorf("the batch ran %q, want only %q", runner.calls, want)
	}
	seen := map[string]SlingChildResult{}
	for _, child := range result.Children {
		seen[child.BeadID] = child
	}
	for _, id := range unfit {
		child, ok := seen[id]
		if !ok || !child.Failed || !strings.Contains(child.FailReason, slingQueryBeadIDRefusal) {
			t.Errorf("child %s = %+v, want it failed for its bead ID", id, child)
		}
	}
	for _, id := range []string{"BL-1", "BL-9"} {
		if child := seen[id]; !child.Routed || child.Failed {
			t.Errorf("child %s = %+v, want it routed", id, child)
		}
	}
}
