package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/storeref"
)

// reapOrphanCloseReason is the close_reason metadata value stamped on
// molecule subtrees closed by reapOrphanMolecules, distinct from
// moleculeAutocloseReason/moleculeSourceAutocloseReason so an operator
// reading bd show can tell a crn-vbsr0 orphan reap apart from the ordinary
// step-terminal or source-bead-close autoclose triggers.
const reapOrphanCloseReason = "molecule reap-orphans: root non-terminal, target(s) terminal, all steps never entered (crn-vbsr0)"

// reapOrphansOptions configures reapOrphanMolecules.
type reapOrphansOptions struct {
	// DryRun reports what would be reaped without closing anything.
	DryRun bool
}

// reapOrphanResult describes one molecule subtree reapOrphanMolecules closed,
// or would close under DryRun.
type reapOrphanResult struct {
	RootID string
	Title  string
	Closed int
	DryRun bool
}

// reapOrphanMolecules finds molecule roots left open with no runnable work and
// closes their subtrees (crn-vbsr0). A molecule's root and steps live together
// in the graph store or, for v1 poured molecules on a split city, in the work
// store. The legs scanned come from the MoleculeRoots plan: the graph store,
// then the work store when it is a different store. Each is read at both
// tiers, and a failed read of either is an error, never an empty answer. A
// work-store root the graph store also holds is a leftover copy and is
// skipped, as is a bd proto template. The attached target beads are work
// beads, always read through the work store. A root qualifies when: (1) it is a
// non-terminal "molecule" bead; (2) it has at least one attached target bead
// (metadata.molecule_id == root.ID) and every such target is terminal —
// exactly the shape attachedMoleculeIsParked already protects, since #3474 is
// this function's counterpart, not a competing check; and (3) every
// descendant in its subtree has never been touched since creation, which is
// the discriminator that makes closing safe here: a molecule with any
// touched-but-open step is genuinely in flight (parked, not orphaned) and
// must be left alone. Molecules with zero descendants are skipped too, since
// that shape means instantiation has not finished yet rather than that the
// molecule is orphaned. Each closed root is announced on rec with the same
// bead.closed / molecule.resolved pair the autoclose path records; a dry run
// closes nothing and records nothing.
func reapOrphanMolecules(stores storeref.Stores, rec events.Recorder, opts reapOrphansOptions, stdout io.Writer) ([]reapOrphanResult, error) {
	var workRefs []storeref.StoreRef
	if !beads.SameStore(stores.Graph(), stores.Work()) {
		workRefs = []storeref.StoreRef{storeref.WorkRef}
	}
	plan, err := stores.Plan(storeref.Molecule{
		Kind: storeref.MoleculeRoots, Scope: storeref.WorkRef, Work: workRefs,
	})
	if err != nil {
		return nil, fmt.Errorf("planning molecule roots: %w", err)
	}

	var results []reapOrphanResult
	var graph beads.FederatedReader // the plan's first leg, set before any work leg is visited
	walked, err := storeref.Sweep(plan, func(leg storeref.TypedLeg, owner beads.ResidentStore) error {
		if leg.Role == storeref.RoleAuthority {
			graph = leg.Reader
		}
		reaped, err := reapOrphanMoleculesInLeg(leg, owner, graph, stores.Work(), rec, opts, stdout)
		results = append(results, reaped...)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("reaping orphan molecules: %w", err)
	}
	if err := reapOrphansPartialError(walked); err != nil {
		return nil, err
	}
	return results, nil
}

// reapOrphansPartialError is the error for a sweep that could not read every
// leg, or nil for a complete one. The plan degrades on a failed work leg; a
// manual command must not report that as "nothing to reap".
func reapOrphansPartialError(walked storeref.WalkResult) error {
	var errs []error
	for _, legErr := range walked.LegErrors {
		errs = append(errs, fmt.Errorf("reaping orphan molecules in store %q: %w", legErr.Ref, legErr.Err))
	}
	if walked.Partial && len(errs) == 0 {
		errs = append(errs, errors.New("reaping orphan molecules: not every store was read"))
	}
	return errors.Join(errs...)
}

// reapOrphanMoleculesInLeg reaps the orphan molecules resident in leg, one leg
// of the plan reapOrphanMolecules sweeps. owner is the writable handle on leg's
// store; graph reads the graph store, for the leftover-copy check.
func reapOrphanMoleculesInLeg(leg storeref.TypedLeg, owner beads.ResidentStore, graph beads.FederatedReader, work beads.WorkStore, rec events.Recorder, opts reapOrphansOptions, stdout io.Writer) ([]reapOrphanResult, error) {
	candidates, err := leg.Reader.List(beads.ListQuery{Type: "molecule", TierMode: beads.FederatedReadTier})
	if err != nil {
		return nil, fmt.Errorf("listing open molecules: %w", err)
	}

	var results []reapOrphanResult
	for _, root := range candidates {
		if slices.Contains(root.Labels, bdTemplateLabel) {
			continue
		}
		if leg.Role != storeref.RoleAuthority {
			leftover, err := graphStoreHolds(graph, root.ID)
			if err != nil {
				return nil, err
			}
			if leftover {
				continue
			}
		}

		target := storeref.MoleculeAt(owner, root)
		orphan, err := isOrphanMolecule(target, work, root)
		if err != nil {
			return nil, fmt.Errorf("checking molecule %s: %w", root.ID, err)
		}
		if !orphan {
			continue
		}

		if opts.DryRun {
			results = append(results, reapOrphanResult{RootID: root.ID, Title: root.Title, DryRun: true})
			fmt.Fprintf(stdout, "would reap orphan molecule %s %q\n", root.ID, root.Title) //nolint:errcheck // best-effort stdout
			continue
		}

		closed, err := molecule.CloseSubtreeWithMetadata(target, root.ID, map[string]string{
			"close_reason": reapOrphanCloseReason,
		})
		if err != nil {
			return nil, fmt.Errorf("closing orphan molecule %s: %w", root.ID, err)
		}
		recordMoleculeClosed(rec, root, root.Status, reapOrphanCloseReason)
		results = append(results, reapOrphanResult{RootID: root.ID, Title: root.Title, Closed: closed})
		fmt.Fprintf(stdout, "reaped orphan molecule %s %q (%d beads closed)\n", root.ID, root.Title, closed) //nolint:errcheck // best-effort stdout
	}
	return results, nil
}

// graphStoreHolds reports whether the graph store owns a bead with this id, in
// which case a work-store bead with the same id is a leftover copy whose state
// says nothing about the live molecule.
func graphStoreHolds(graph beads.FederatedReader, id string) (bool, error) {
	_, err := graph.Get(id)
	if errors.Is(err, beads.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking graph store for molecule %s: %w", id, err)
	}
	return true, nil
}

// isOrphanMolecule applies the crn-vbsr0 reap predicate to a single
// candidate root resident in leg. See reapOrphanMolecules for the full rationale.
func isOrphanMolecule(leg beads.MoleculeTarget, work beads.WorkStore, root beads.Bead) (bool, error) {
	if root.Type != "molecule" || convoycore.IsTerminalStatus(root.Status) {
		return false, nil
	}

	targets, err := work.ListByMetadata(map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		return false, fmt.Errorf("listing target beads for molecule %s: %w", root.ID, err)
	}
	if len(targets) == 0 {
		// Vacuous truth guard: a molecule never slung to a target has not
		// started yet, not orphaned.
		return false, nil
	}
	for _, target := range targets {
		if !convoycore.IsTerminalStatus(target.Status) {
			return false, nil
		}
	}

	subtree, err := molecule.ListSubtree(leg, root.ID)
	if err != nil {
		return false, fmt.Errorf("listing subtree for molecule %s: %w", root.ID, err)
	}
	descendants := 0
	for _, b := range subtree {
		if b.ID == root.ID {
			continue
		}
		descendants++
		if beadWasEntered(b) {
			// Touched-but-open descendant: this is the #3474 parked-molecule
			// shape, not an orphan. Veto the whole subtree.
			return false, nil
		}
	}
	if descendants == 0 {
		// Root only — instantiation in progress or already-cleaned
		// scaffolding. Leave it; closing here would race the instantiator.
		return false, nil
	}
	return true, nil
}

// beadWasEntered reports whether b has been touched since creation. A status
// other than open counts on its own, because some stores truncate timestamps
// to whole seconds and a step claimed in the second it was created then has
// equal timestamps. Legacy open beads with a zero UpdatedAt are treated as
// untouched, matching UpdatedBefore's documented CreatedAt fallback elsewhere
// in this package.
func beadWasEntered(b beads.Bead) bool {
	if b.Status != "" && b.Status != "open" {
		return true
	}
	return !b.UpdatedAt.IsZero() && !b.UpdatedAt.Equal(b.CreatedAt)
}

// newMoleculeReapOrphansCmd is a manually-invoked maintenance command: an
// operator cds into a city or rig and runs it to clear molecule roots
// stranded by crn-vbsr0. Unlike the autoclose hook commands it is not
// best-effort — failures are surfaced to the caller.
func newMoleculeReapOrphansCmd(stdout, stderr io.Writer) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:    "reap-orphans",
		Short:  "Close molecule roots left open with no runnable work",
		Hidden: true,
		Args:   cobra.NoArgs,
		Long: strings.TrimSpace(`
Finds molecule roots whose attached target beads have all reached a terminal
status and whose step descendants were never entered, then closes each
orphaned subtree. Use --dry-run to preview without closing anything.
`),
		RunE: func(*cobra.Command, []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("getting working directory: %w", err)
			}
			storeRoot := convoyAutocloseStoreRoot(cwd)
			cityPath := autocloseCityPathForStoreRoot(storeRoot)
			store, err := openStoreAtForCity(storeRoot, cityPath)
			if err != nil {
				return fmt.Errorf("opening store: %w", err)
			}
			results, err := reapOrphanMolecules(cliStores(cityPath, store), openCityRecorderAt(cityPath, stderr), reapOrphansOptions{DryRun: dryRun}, stdout)
			if err != nil {
				return err
			}
			if len(results) == 0 {
				fmt.Fprintln(stdout, "no orphan molecules found") //nolint:errcheck // best-effort stdout
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview what would be reaped without closing anything")
	return cmd
}
