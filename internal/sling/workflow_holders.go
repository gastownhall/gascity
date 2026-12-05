package sling

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// WorkflowHolderScope names where a work bead and the roots attached to it
// live: Work holds the work bead (its convoys, molecule_id / workflow_id
// stamps and DB children) and Graph the graph binding a root may be poured
// into. A zero Graph, or one that is Work's own store, searches Work alone.
// SourceStoreRef, when set, is the work bead's store ref: it qualifies
// gc.source_bead_id edges, so a root launched for a same-ID bead of another
// store never holds this one.
type WorkflowHolderScope struct {
	Work           beads.WorkStore
	Graph          beads.GraphStore
	SourceStoreRef string
}

// LiveWorkflowHolders returns the live attached roots that hold work: the
// roots whose execution would be orphaned if work were recycled open and
// unassigned. It unions every durable attachment edge a launch leaves:
//
//   - molecule_id / workflow_id stamps and DB-child roots (CollectAttachments);
//   - gc.source_bead_id edges of workflow roots, qualified by the work bead's
//     store ref when the scope names one;
//   - the synthetic input convoy a convoy-first launch mints for the bead
//     alone, whose roots carry gc.input_convoy_id.
//
// A non-terminal workflow root holds the bead for its whole life, inter-step
// gaps included. A v1 molecule holds it only while a worker holds one of its
// steps: a v1 molecule runs in the claimer's own session, so with no held step
// there is no executor to orphan. The work bead's own containing root
// (gc.root_bead_id) never holds it, so a dead holder's step is released as
// before. Holders are deduplicated by store and ID and sorted by ID.
//
// A dangling molecule_id / workflow_id (no store holds it) holds nothing. Any
// other read failure is returned beside what was read: the caller cannot tell
// the bead is unheld.
func LiveWorkflowHolders(work beads.Bead, scope WorkflowHolderScope) ([]beads.Bead, error) {
	workID := strings.TrimSpace(work.ID)
	if workID == "" || scope.Work == (beads.WorkStore{}) {
		return nil, nil
	}
	split := scope.Graph != (beads.GraphStore{}) && !beads.SameStore(scope.Graph, scope.Work)
	att := attachmentScope{work: scope.Work}
	if split {
		att.graph = scope.Graph
	}
	ownRoot := strings.TrimSpace(work.Metadata[beadmeta.RootBeadIDMetadataKey])
	var (
		holders []beads.Bead
		errs    []error
	)
	type key struct {
		graph bool
		id    string
	}
	seen := make(map[key]struct{})
	add := func(root beads.Bead, inGraph bool) {
		id := strings.TrimSpace(root.ID)
		if id == "" || id == ownRoot || id == workID || convoycore.IsTerminalStatus(root.Status) {
			return
		}
		k := key{graph: inGraph, id: id}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		holders = append(holders, root)
	}

	attachments, err := CollectAttachments(work, scope.Work, att.stores()...)
	if err != nil && !errors.Is(err, beads.ErrNotFound) {
		errs = append(errs, fmt.Errorf("reading attachments of %s: %w", workID, err))
	}
	for _, a := range attachments {
		if convoycore.IsTerminalStatus(a.Bead.Status) {
			continue
		}
		inGraph := split && beads.SameStore(a.Store, scope.Graph)
		if IsWorkflowAttachment(a.Bead) {
			add(a.Bead, inGraph)
			continue
		}
		held, unreadable := attachmentActiveWork(a)
		if unreadable != nil {
			errs = append(errs, fmt.Errorf("reading the subtree of %s %s attached to %s: %w", AttachmentLabel(a.Bead), a.Bead.ID, workID, unreadable))
			continue
		}
		if len(held) > 0 {
			add(a.Bead, inGraph)
		}
	}

	// Each root store, graph binding first, with the ref a legacy root
	// carrying no gc.source_store_ref is read as belonging to.
	type rootStore struct {
		molecule beads.MoleculeTarget
		graph    bool
		ref      string
	}
	rootStores := []rootStore{{molecule: beads.WorkMolecule(scope.Work), ref: scope.SourceStoreRef}}
	if split {
		rootStores = append([]rootStore{{molecule: beads.GraphMolecule(scope.Graph), graph: true}}, rootStores...)
	}

	for _, rs := range rootStores {
		roots, err := sourceworkflow.ListLiveRoots(rs.molecule, workID, scope.SourceStoreRef, rs.ref)
		if err != nil {
			errs = append(errs, fmt.Errorf("listing source workflows of %s: %w", workID, err))
			continue
		}
		for _, root := range roots {
			add(root, rs.graph)
		}
	}

	convoys, err := convoycore.TrackingConvoysForItem(scope.Work, workID)
	if err != nil {
		errs = append(errs, fmt.Errorf("listing tracking convoys of %s: %w", workID, err))
	}
	for _, convoy := range convoys {
		if beads.HasReadyExcludedLabel(convoy) || strings.TrimSpace(convoy.Metadata[beadmeta.SyntheticMetadataKey]) != "true" {
			continue
		}
		for _, rs := range rootStores {
			matches, err := rs.molecule.ListByMetadata(map[string]string{beadmeta.InputConvoyIDMetadataKey: convoy.ID}, 0, beads.WithBothTiers)
			if err != nil {
				errs = append(errs, fmt.Errorf("listing workflow roots of input convoy %s: %w", convoy.ID, err))
				continue
			}
			for _, root := range matches {
				if sourceworkflow.IsWorkflowRoot(root) {
					add(root, rs.graph)
				}
			}
		}
	}

	slices.SortFunc(holders, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
	return holders, errors.Join(errs...)
}

// BeadIDs returns the IDs of bs, in order.
func BeadIDs(bs []beads.Bead) []string {
	ids := make([]string, 0, len(bs))
	for _, b := range bs {
		ids = append(ids, b.ID)
	}
	return ids
}
