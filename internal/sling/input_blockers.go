package sling

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/molecule"
)

// inputBlockerPlan is how a graph.v2 workflow slung onto an input bead waits
// for that input's open blockers: the create-time edges its steps carry.
type inputBlockerPlan struct {
	ExternalDeps []molecule.ExternalDep
}

// planInputBlockers reads the ready-blocking dependencies of the slung input
// bead inputID and returns the edges every non-root step of recipe carries so
// the workflow is not claimable while the input itself is not. The root gets
// none: it is promoted in_progress at launch and is never the claimed unit.
//
// Each blocker edge is copied as written, so the store judges a step exactly
// as it judges the input (bd gates, waits-for, a closed blocked outcome,
// external refs).
func planInputBlockers(deps SlingDeps, recipe *formula.Recipe, inputID string) (inputBlockerPlan, error) {
	var plan inputBlockerPlan
	if recipe == nil || len(recipe.Steps) < 2 {
		return plan, nil
	}
	inputDeps, err := deps.Store.DepList(inputID, "down")
	if err != nil {
		return plan, fmt.Errorf("reading the blockers of %s: %w", inputID, err)
	}
	var targets []inputBlockerEdge
	seen := make(map[inputBlockerEdge]bool)
	for _, dep := range inputDeps {
		if !beads.IsReadyBlockingDependencyType(dep.Type) {
			continue
		}
		edge := inputBlockerEdge{target: strings.TrimSpace(dep.DependsOnID), depType: dep.Type}
		if edge.target == "" || edge.target == inputID || seen[edge] {
			continue
		}
		seen[edge] = true
		targets = append(targets, edge)
	}
	if len(targets) == 0 {
		return plan, nil
	}
	rootID := recipe.RootStep().ID
	for _, step := range recipe.Steps {
		if step.ID == rootID {
			continue
		}
		for _, edge := range targets {
			plan.ExternalDeps = append(plan.ExternalDeps, molecule.ExternalDep{
				StepID:      step.ID,
				DependsOnID: edge.target,
				Type:        edge.depType,
			})
		}
	}
	return plan, nil
}

// inputBlockerEdge is one blocker a workflow step waits on: the bead it names
// in the graph store and the dependency type it carries.
type inputBlockerEdge struct {
	target  string
	depType string
}
