package beads

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/fanout"
)

// Cross-store references: the one place gc decides what a blocking edge's
// target names and how to read the beads such targets name.
//
// bd (beads v1.3.2, issueops.IsExternalDepTarget) never blocks a dependent on
// an "external:" target or on a target whose id prefix differs from the
// dependent's own. gc keeps that answer byte for byte on a city with no class
// binding. On a split city gc enforces the owner rule instead — a blocker
// held in another store blocks until it is closed wherever it is held — and to
// do that it must say which bead an edge names:
//
//   - "external:<id>" names the bead <id> held somewhere else: the prefix is
//     stripped and the real bead is looked up.
//   - "external:<rig>:<capability>" names a capability, not a bead. bd treats
//     it as never blocking, and so does gc.
//   - anything else names a bead id as written.

// externalDepPrefix is bd's marker for a dependency target outside the store.
const externalDepPrefix = "external:"

// ExternalBlockerTarget reports which bead a blocking edge's target names.
// capability is true for an "external:<rig>:<capability>" ref, which names no
// bead and never blocks; target is then "". Otherwise target is the bead id,
// with an "external:" marker stripped.
func ExternalBlockerTarget(dependsOnID string) (target string, capability bool) {
	id := strings.TrimSpace(dependsOnID)
	rest, ok := strings.CutPrefix(id, externalDepPrefix)
	if !ok {
		return id, false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.Contains(rest, ":") {
		return "", true
	}
	return rest, false
}

// BdIDPrefix is bd's id prefix (types.ExtractPrefix): everything up to and
// including the first "-", or "" for an id with none. bd judges a dependency
// target with the same prefix as its dependent as held by the dependent's own
// database, and any other as external.
func BdIDPrefix(id string) string {
	idx := strings.Index(id, "-")
	if idx < 0 {
		return ""
	}
	return id[:idx+1]
}

// BlockingTargetIsExternalLiteral reports whether targetID, the target of a
// blocking edge of dependentID, is a ':'-holding id that bd files as external
// to that dependent: it holds a ':' and its bd prefix (BdIDPrefix) differs
// from the dependent's. A reader that turns blocking edges into ids to read
// does not read such a target; it gives the edge the answer it gives a target
// no store holds.
//
// It is bd's own external-filing rule, restricted to targets holding a ':'.
// bd (beads v1.4.2, internal/storage/issueops/dependencies.go:116-119) files
// a dependency target as external by
//
//	func IsExternalDepTarget(sourceID, targetID string) bool {
//		return strings.HasPrefix(targetID, "external:") ||
//			types.ExtractPrefix(sourceID) != types.ExtractPrefix(targetID)
//	}
//
// and stores such a target in depends_on_external, the one target column with
// no foreign key into issues; bd never blocks a dependent on it. A typed
// dependency literal stored as a blocks target has that shape. bd before v1.4
// took `bd dep add <row> discovered-from:<id>` as a foreign id and stored the
// whole string as the target (cmd/bd/dep.go refuseMalformedDepTarget, which
// v1.4 added to refuse it), and ExtractPrefix, which stops at the first '-',
// gives such a literal its type's prefix ("discovered-", or "related:gc-" for
// related:gc-2) rather than its dependent's. It names no bead in its
// dependent's store, and a remote store may refuse it outright, a ':' in a URL
// path, instead of answering not-found, which fails every id in the batch it
// rides in, on every read.
//
// A target with its dependent's bd prefix is not one, ':' or not: bd files
// it under depends_on_issue_id (or the wisp column), with a foreign key into
// issues (fk_dep_issue_target, migration 0043), as a bead its dependent's
// store holds, and bd accepts such an id (`bd create --id gc-a:b`) though it
// never mints one.
// Nor is a cross-prefix target with no ':', which on a split city names a
// bead another store may hold. targetID is the target the caller would read:
// the edge's DependsOnID where bd's own verdict stands, or
// ExternalBlockerTarget's answer where gc reads "external:<id>" as the bead
// <id>.
func BlockingTargetIsExternalLiteral(dependentID, targetID string) bool {
	return strings.Contains(targetID, ":") && BdIDPrefix(targetID) != BdIDPrefix(dependentID)
}

// getManyChunk bounds one batched read's id list.
const getManyChunk = 200

// getManyFanOut bounds the concurrent Gets that read a store with no exact
// batch read.
const getManyFanOut = 8

// GetMany reads the beads ids name from store, open and closed alike, and
// returns the ones the store holds. An id the store does not hold is simply
// absent from the result; a failed read is an error.
//
// Every read is keyed by id and goes through the store's LIVE handle, so a
// caching store answers from its backing store, never from its read cache:
//
//   - Where the live handle reaches an exact batch read (ExactBatchGetter: bd,
//     the native Dolt store and the proxied store, through each wrapper that
//     forwards it), one batched read per getManyChunk ids. An id the batch
//     leaves unresolved reads as absent. bd's batch is `bd show`, which reads
//     only the issues table, so a wisp a bd ledger holds reads as absent here.
//   - Everywhere else, one Get per id, at most getManyFanOut at once. A miss
//     (a substring collision included), a Get that answers a different bead,
//     and a store stating it holds no row under a relocated class's reserved
//     prefix (ErrBdSQLClassRelocated) read as absent.
//
// Every id is read, whatever it holds. A caller that turns blocking edges
// into ids leaves out the targets BlockingTargetIsExternalLiteral names first:
// one id a store refuses fails the whole batch it rides in.
//
// It never lists. Neither bd (`bd list` has no --id) nor the native store can
// narrow a listing to ids, so a listing by id walks the whole ledger, both
// tiers, closed rows included (#8360 review, iteration 2).
func GetMany(store StoreReader, ids []string) (map[string]Bead, error) {
	out := make(map[string]Bead, len(ids))
	if store == nil || len(ids) == 0 {
		return out, nil
	}
	seen := make(map[string]bool, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	live := LiveFor(store)
	getter, batched := live.(ExactBatchGetter)
	for start := 0; start < len(unique); start += getManyChunk {
		chunk := unique[start:min(start+getManyChunk, len(unique))]
		if batched {
			found, _, err := getter.GetExactBatch(chunk)
			if err == nil {
				for _, id := range chunk {
					if b, ok := found[id]; ok {
						out[id] = b
					}
				}
				continue
			}
			if !errors.Is(err, ErrExactBatchGetUnsupported) {
				return nil, err
			}
			batched = false
		}
		if err := getEach(live, chunk, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// getEach reads ids with one Get each through live, at most getManyFanOut at
// once, and adds every bead the store holds under its exact id to out.
func getEach(live LiveReader, ids []string, out map[string]Bead) error {
	got := make([]Bead, len(ids))
	errs := make([]error, len(ids))
	fanout.Bounded(len(ids), getManyFanOut, func(i int) {
		got[i], errs[i] = live.Get(ids[i])
	})
	for i, id := range ids {
		switch err := errs[i]; {
		case err == nil:
			if got[i].ID == id {
				out[id] = got[i]
			}
		case errors.Is(err, ErrNotFound), errors.Is(err, ErrBdSQLClassRelocated):
		default:
			return fmt.Errorf("getting bead %q: %w", id, err)
		}
	}
	return nil
}
