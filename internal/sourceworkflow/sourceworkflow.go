// Package sourceworkflow provides primitives for enforcing the "one live
// graph workflow per source bead" invariant. It owns the singleton scanner
// (ListLiveRoots), the cross-process launch lock (WithLock), the conflict
// error type (ConflictError), and helpers for snapshotting / closing /
// restoring workflow subtrees during force-replacement flows. Callers in
// internal/sling and cmd/gc use this package to gate graph launches and
// to drive the `gc workflow delete-source` / `reopen-source` recovery
// commands.
package sourceworkflow

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/closeorder"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/platform/filelock"
)

// ConflictError is returned when a graph workflow launch is blocked by one
// or more already-live workflow roots for the same source bead. The CLI
// maps this to exit code 3 and renders a cleanup hint (`gc workflow
// delete-source`, or `gc workflow delete <root> --force` for a convoy-tracked
// root); the API maps it to HTTP 409.
type ConflictError struct {
	SourceBeadID string
	WorkflowIDs  []string
	// ConvoyTrackedWorkflowIDs is the subset of WorkflowIDs reachable only
	// through the source bead's input-convoy tracking edge. Those roots carry
	// no gc.source_bead_id, so `gc workflow delete-source` cannot clear them.
	ConvoyTrackedWorkflowIDs []string
}

// HasSourceBeadRoots reports whether `gc workflow delete-source` can clear at
// least part of the conflict: some root in WorkflowIDs is not convoy-tracked,
// or WorkflowIDs names none (nothing to rule delete-source out).
func (e *ConflictError) HasSourceBeadRoots() bool {
	if len(e.WorkflowIDs) == 0 {
		return true
	}
	for _, id := range e.WorkflowIDs {
		if !slices.Contains(e.ConvoyTrackedWorkflowIDs, id) {
			return true
		}
	}
	return false
}

// SourceStoreRefMetadataKey is the bead metadata key recording which store
// a workflow root's source bead lives in (e.g. "city:foo" or "rig:alpha").
// Used by WorkflowMatchesSource to scope cross-store singleton checks.
const SourceStoreRefMetadataKey = beadmeta.SourceStoreRefMetadataKey

// WorkflowSubtreeClosedReason is stamped on workflow subtree force-closes so
// strict stores that require a human-readable close reason accept the cleanup.
const WorkflowSubtreeClosedReason = "source workflow cleanup: subtree force-closed by CloseWorkflowSubtree"

// WorkflowSpecSidecarClosedReason is stamped on generated spec sidecars when
// their owning workflow root has closed. These beads are topology hints, not
// executable work, so leaving them open after the root closes makes them appear
// as leaked work.
const WorkflowSpecSidecarClosedReason = "workflow cleanup: generated spec sidecar closed with workflow root"

// WorkflowSkippedCloseReason is the canonical close_reason stamped on
// workflow-subtree beads when they are force-closed via the
// gc.outcome=skipped cleanup path (gc convoy delete --skip, force-replace
// flows, or workflow-cleanup HTTP endpoints). Without an explicit reason
// of >=20 chars, bd's validation.on-close=error rejects the close, the
// bead stays open, and the cleanup is incomplete.
//
// Used in tandem with the gc.outcome=skipped metadata stamp (which
// records the workflow-level outcome): close_reason satisfies the
// validator; gc.outcome carries the semantic.
const WorkflowSkippedCloseReason = "workflow cleanup: subtree bead force-closed via skip directive"

// RunCanceledCloseReason is the close_reason POST /runs/{id}/cancel stamps on
// every open bead of the run's workflow subtrees it winds down, distinguishing
// an operator cancel from a skip-directive teardown. It lives here, beside the
// other subtree-close reasons, so a reader that must tell a controller close
// from an operator close (dispatch's cross-store gates) can name it.
const RunCanceledCloseReason = "run canceled via POST /runs/{id}/cancel"

// HookSkipDoneWorkflowCloseReason is the close_reason `gc hook --claim`
// stamps on every open bead under a workflow root (by gc.root_bead_id) whose
// input convoy work is already terminal (cmd/gc skipDoneWorkflow, which keeps
// its own copy; a cmd/gc test pins that the two agree).
const HookSkipDoneWorkflowCloseReason = "hook --claim: input convoy work already terminal; nothing to do"

// HookInputPurgedWorkflowCloseReason is the close_reason `gc hook --claim`
// stamps on every open bead under a graph.v2 workflow root (by
// gc.root_bead_id) whose input convoy work is proven to exist in no store of
// the city (cmd/gc failPurgedWorkflow), beside gc.outcome=fail,
// gc.failure_class=hard and gc.failure_reason=input_purged.
const HookInputPurgedWorkflowCloseReason = "hook --claim: workflow input convoy work no longer exists in any store"

// StaleOrderWispCloseReason is the close_reason the order-tracking sweep
// stamps on every bead of a stale order wisp subtree it closes (cmd/gc
// closeStaleOrderWispIDs, which keeps its own copy; a cmd/gc test pins that
// the two agree).
const StaleOrderWispCloseReason = "order-tracking sweep: stale order wisp subtree exceeded retention window"

// IsWorkflowRoot reports whether a bead is a source-workflow root. It must
// stay in sync with sling.IsWorkflowAttachment: roots may be marked via the
// legacy gc.kind=workflow label, via gc.formula_contract=graph.v2, or both.
// Queries that only match one label miss graph.v2-only roots and allow
// --force to spawn duplicates. A controller-owned row (a session row, a
// startup-health episode, a convergence root) is never one, whatever marks
// it carries: no workflow lookup, teardown or cancel takes it (architecture
// B).
func IsWorkflowRoot(b beads.Bead) bool {
	return (strings.EqualFold(strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey]), beadmeta.KindWorkflow) ||
		strings.EqualFold(strings.TrimSpace(b.Metadata[beadmeta.FormulaContractMetadataKey]), beadmeta.FormulaContractGraphV2)) &&
		!coordclass.ControllerOwned(b)
}

// KeyedRoots lists the workflow roots (IsWorkflowRoot) carrying metadata
// key=value, every match read (opts as ListByMetadata's): a lookup by an
// idempotence key (gc.graphv2_root_key, a drain's item-root key) takes only
// a root, so another bead carrying the key (a task's) neither stands in for
// the root a launch would mint nor makes it ambiguous (architecture B).
func KeyedRoots(store beads.MoleculeTarget, key, value string, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	matches, err := store.ListByMetadata(map[string]string{key: value}, 0, opts...)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(matches, func(b beads.Bead) bool { return !IsWorkflowRoot(b) }), nil
}

func (e *ConflictError) Error() string {
	if e == nil {
		return "source workflow conflict"
	}
	if len(e.WorkflowIDs) == 0 {
		return fmt.Sprintf("source bead %s already has a live workflow", e.SourceBeadID)
	}
	return fmt.Sprintf(
		"source bead %s already has live workflow(s): %s",
		e.SourceBeadID,
		strings.Join(e.WorkflowIDs, ","),
	)
}

// NormalizeSourceBeadID trims whitespace from a source bead ID so equality
// checks don't fail on stray spaces from user-entered labels.
func NormalizeSourceBeadID(sourceBeadID string) string {
	return strings.TrimSpace(sourceBeadID)
}

// NormalizeSourceStoreRef trims whitespace from a store ref for comparison.
func NormalizeSourceStoreRef(sourceStoreRef string) string {
	return strings.TrimSpace(sourceStoreRef)
}

// CanonicalSourceStoreRef returns the comparison form of a store ref inside
// the city named cityName.
//
// A bare "city:" names this city's store. Callers that build the ref from
// city.toml alone stamp and select that form when the city has no
// [workspace] name, while gc renders the same store as "city:<name>" from the
// effective city name (the city directory's basename when unnamed). Both
// spellings mean the same store, so the bare form canonicalizes to
// "city:<cityName>", falling back to "city:city" the same way gc renders an
// unnamed city store. A ref naming another city keeps its name and stays
// distinct. The name part of city and rig refs is trimmed, matching how the
// store-ref resolver reads it. A bare "rig:" has no store to name and stays
// as it is; other schemes are only whitespace-normalized.
func CanonicalSourceStoreRef(sourceStoreRef, cityName string) string {
	ref := NormalizeSourceStoreRef(sourceStoreRef)
	scheme, name, ok := strings.Cut(ref, ":")
	if !ok {
		return ref
	}
	name = strings.TrimSpace(name)
	switch scheme {
	case "city":
		if name == "" {
			name = strings.TrimSpace(cityName)
		}
		if name == "" {
			name = "city"
		}
		return "city:" + name
	case "rig":
		return "rig:" + name
	default:
		return ref
	}
}

// SameSourceStoreRef reports whether two store refs name the same store inside
// the city named cityName. See CanonicalSourceStoreRef. An empty ref names no
// store and never matches.
func SameSourceStoreRef(a, b, cityName string) bool {
	canonical := CanonicalSourceStoreRef(a, cityName)
	return canonical != "" && canonical == CanonicalSourceStoreRef(b, cityName)
}

// GraphStoreRefPrefix tags a city's relocated graph binding in a store ref, the
// way "city" and "rig" tag a scope root. It is not a scope kind — graph roots
// carry scope metadata of their own — only a store-identity tag, so a singleton
// scan that consults both the binding and the city work store never conflates
// them. internal/api mints and round-trips the same spelling for the workflow
// snapshot scan (workflowGraphStoreRefPrefix), and this is that constant: one
// spelling, or the store_ref a conflict reports cannot be parsed back.
const GraphStoreRefPrefix = "graph"

// GraphStoreRef returns the source-workflow store ref for a city's relocated
// graph binding. An unnamed city falls back to "graph:city" so the ref is never
// the bare prefix, which would parse as a scope-less sentinel.
func GraphStoreRef(cityName string) string {
	cityName = strings.TrimSpace(cityName)
	if cityName == "" {
		cityName = "city"
	}
	return GraphStoreRefPrefix + ":" + cityName
}

// LockScopeForStoreRef returns the filesystem scope used for source-workflow
// locks for a source bead's resident store ref.
func LockScopeForStoreRef(cityPath, defaultStorePath, storeRef string, rigPath func(string) (string, bool)) string {
	cityPath = strings.TrimSpace(cityPath)
	defaultStorePath = strings.TrimSpace(defaultStorePath)
	storeRef = strings.TrimSpace(storeRef)
	if storeRef == "" {
		switch {
		case defaultStorePath != "":
			return filepath.Clean(defaultStorePath)
		case cityPath != "":
			return filepath.Clean(cityPath)
		default:
			return ""
		}
	}
	if cityPath == "" {
		return filepath.Clean(storeRef)
	}
	switch {
	case strings.HasPrefix(storeRef, "city:"):
		return filepath.Clean(cityPath)
	case strings.HasPrefix(storeRef, "rig:"):
		rigName := strings.TrimSpace(strings.TrimPrefix(storeRef, "rig:"))
		if rigPath != nil {
			if path, ok := rigPath(rigName); ok {
				path = strings.TrimSpace(path)
				if path != "" {
					if !filepath.IsAbs(path) {
						path = filepath.Join(cityPath, path)
					}
					return filepath.Clean(path)
				}
			}
		}
	}
	return filepath.Clean(storeRef)
}

// WorkflowMatchesSource reports whether a workflow root belongs to the
// given source bead and (optionally) a specific source store ref. Legacy
// roots without SourceStoreRefMetadataKey are treated as belonging to the
// store they physically live in (rootStoreRef).
func WorkflowMatchesSource(root beads.Bead, sourceBeadID, sourceStoreRef, rootStoreRef string) bool {
	return workflowMatchesSource(root, sourceBeadID, sourceStoreRef, rootStoreRef, exactStoreRefs)
}

// WorkflowMatchesSourceInCity is WorkflowMatchesSource with store refs
// compared by SameSourceStoreRef inside the city named cityName, so a bare
// "city:" on either side matches "city:<cityName>".
func WorkflowMatchesSourceInCity(root beads.Bead, sourceBeadID, sourceStoreRef, rootStoreRef, cityName string) bool {
	return workflowMatchesSource(root, sourceBeadID, sourceStoreRef, rootStoreRef, cityStoreRefs(cityName))
}

func exactStoreRefs(a, b string) bool { return a == b }

func cityStoreRefs(cityName string) func(a, b string) bool {
	return func(a, b string) bool { return SameSourceStoreRef(a, b, cityName) }
}

func workflowMatchesSource(root beads.Bead, sourceBeadID, sourceStoreRef, rootStoreRef string, sameStoreRef func(a, b string) bool) bool {
	sourceBeadID = NormalizeSourceBeadID(sourceBeadID)
	if sourceBeadID == "" {
		return false
	}
	if NormalizeSourceBeadID(root.Metadata[beadmeta.SourceBeadIDMetadataKey]) != sourceBeadID {
		return false
	}
	sourceStoreRef = NormalizeSourceStoreRef(sourceStoreRef)
	if sourceStoreRef == "" {
		return true
	}
	rootSourceStoreRef := NormalizeSourceStoreRef(root.Metadata[SourceStoreRefMetadataKey])
	if rootSourceStoreRef != "" {
		return sameStoreRef(rootSourceStoreRef, sourceStoreRef)
	}
	rootStoreRef = NormalizeSourceStoreRef(rootStoreRef)
	if rootStoreRef == "" {
		return false
	}
	return sameStoreRef(rootStoreRef, sourceStoreRef)
}

// ListLiveRoots returns the live (not-closed) workflow roots in store that
// belong to sourceBeadID, scoped to sourceStoreRef when set. The query
// indexes on gc.source_bead_id and filters via IsWorkflowRoot so both
// legacy gc.kind=workflow roots and graph.v2-only roots are visible.
func ListLiveRoots(store beads.MoleculeTarget, sourceBeadID, sourceStoreRef, rootStoreRef string) ([]beads.Bead, error) {
	return listLiveRoots(store, sourceBeadID, sourceStoreRef, rootStoreRef, exactStoreRefs)
}

// ListLiveRootsInCity is ListLiveRoots with store refs compared by
// SameSourceStoreRef inside the city named cityName (see
// WorkflowMatchesSourceInCity).
func ListLiveRootsInCity(store beads.MoleculeTarget, sourceBeadID, sourceStoreRef, rootStoreRef, cityName string) ([]beads.Bead, error) {
	return listLiveRoots(store, sourceBeadID, sourceStoreRef, rootStoreRef, cityStoreRefs(cityName))
}

func listLiveRoots(store beads.MoleculeTarget, sourceBeadID, sourceStoreRef, rootStoreRef string, sameStoreRef func(a, b string) bool) ([]beads.Bead, error) {
	sourceBeadID = NormalizeSourceBeadID(sourceBeadID)
	if store.Absent() || sourceBeadID == "" {
		return nil, nil
	}
	roots, err := beads.LiveFor(store).List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.SourceBeadIDMetadataKey: sourceBeadID,
		},
	})
	if err != nil {
		return nil, err
	}
	roots = slices.DeleteFunc(roots, func(root beads.Bead) bool {
		if !IsWorkflowRoot(root) {
			return true
		}
		return !workflowMatchesSource(root, sourceBeadID, sourceStoreRef, rootStoreRef, sameStoreRef)
	})
	slices.SortFunc(roots, func(a, b beads.Bead) int {
		return strings.Compare(a.ID, b.ID)
	})
	return roots, nil
}

// BlockingWorkflowIDs extracts sorted root IDs from a list of blocking
// workflows for rendering in ConflictError messages and cleanup hints.
func BlockingWorkflowIDs(roots []beads.Bead) []string {
	ids := make([]string, 0, len(roots))
	for _, root := range roots {
		if root.ID == "" {
			continue
		}
		ids = append(ids, root.ID)
	}
	slices.Sort(ids)
	return ids
}

var (
	localLocksMu sync.Mutex
	localLocks   = map[string]*localLock{}
)

const fileLockRetryInterval = 25 * time.Millisecond

type localLock struct {
	token chan struct{}
	refs  int
}

// WithLock acquires a per-source-bead lock (in-process mutex + on-disk
// flock) rooted at cityPath before invoking fn. Guarantees at-most-one
// concurrent graph-workflow launch or recovery per (scopeRef, sourceBeadID)
// across processes. Honors ctx cancellation for both mutex and flock waits.
func WithLock(ctx context.Context, cityPath, scopeRef, sourceBeadID string, fn func() error) error {
	sourceBeadID = NormalizeSourceBeadID(sourceBeadID)
	if sourceBeadID == "" {
		return fn()
	}
	lockPath, key, err := lockIdentity(cityPath, scopeRef, sourceBeadID)
	if err != nil {
		return err
	}
	mu := inProcessMutex(key)
	defer releaseInProcessMutex(key, mu)
	if err := mu.Lock(ctx); err != nil {
		return err
	}
	defer mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return fmt.Errorf("create source workflow lock dir: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open source workflow lock: %w", err)
	}
	defer f.Close() //nolint:errcheck // best-effort cleanup
	lock, err := lockFile(ctx, f, sourceBeadID)
	if err != nil {
		return err
	}
	defer lock.Release() //nolint:errcheck // best-effort unlock
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

func inProcessMutex(key string) *localLock {
	localLocksMu.Lock()
	defer localLocksMu.Unlock()
	mu := localLocks[key]
	if mu == nil {
		mu = newLocalLock()
		localLocks[key] = mu
	}
	mu.refs++
	return mu
}

func releaseInProcessMutex(key string, mu *localLock) {
	localLocksMu.Lock()
	defer localLocksMu.Unlock()
	current := localLocks[key]
	if current == nil || current != mu {
		return
	}
	if current.refs > 0 {
		current.refs--
	}
	if current.refs == 0 {
		delete(localLocks, key)
	}
}

func newLocalLock() *localLock {
	lock := &localLock{token: make(chan struct{}, 1)}
	lock.token <- struct{}{}
	return lock
}

func (l *localLock) Lock(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.token:
		return nil
	}
}

func (l *localLock) Unlock() {
	l.token <- struct{}{}
}

func lockFile(ctx context.Context, f *os.File, sourceBeadID string) (*filelock.Lock, error) {
	for {
		lock, err := filelock.Acquire(f, filelock.Options{
			Mode:        filelock.Exclusive,
			NonBlocking: true,
			Label:       f.Name(),
		})
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, filelock.ErrBusy) {
			return nil, fmt.Errorf("lock source workflow %q: %w", sourceBeadID, err)
		}
		timer := time.NewTimer(fileLockRetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func lockIdentity(cityPath, scopeRef, sourceBeadID string) (lockPath, key string, _ error) {
	cityPath, err := canonicalCityPath(cityPath)
	if err != nil {
		return "", "", err
	}
	scopeRef = canonicalScopeRef(scopeRef)
	if scopeRef == "" {
		scopeRef = "city"
	}
	hash := sha256.Sum256([]byte(scopeRef + "\x00" + sourceBeadID))
	key = cityPath + "\x00" + scopeRef + "\x00" + sourceBeadID
	lockPath = filepath.Join(
		citylayout.RuntimeDataDir(cityPath),
		"sling-source-locks",
		hex.EncodeToString(hash[:])+".lock",
	)
	return lockPath, key, nil
}

func canonicalScopeRef(scopeRef string) string {
	scopeRef = strings.TrimSpace(scopeRef)
	if scopeRef == "" {
		return ""
	}
	if isStoreScopeSentinel(scopeRef) {
		return scopeRef
	}
	return pathutil.NormalizePathForCompare(scopeRef)
}

// isStoreScopeSentinel reports whether ref is a logical store reference such
// as "rig:alpha" or "city:main" rather than a filesystem path.
// LockScopeForStoreRef falls through to the literal ref when a rig name cannot
// be resolved to a path; absolutizing that sentinel would make the derived
// lock key and lock filename depend on the caller's working directory and
// silently weaken mutual exclusion. A single-character scheme (a Windows drive
// letter) is a path, not a sentinel.
func isStoreScopeSentinel(ref string) bool {
	i := strings.IndexByte(ref, ':')
	if i < 2 {
		return false
	}
	return !strings.ContainsAny(ref[:i], `/\`)
}

// ListWorkflowBeads returns the root and all descendant beads tagged with
// gc.root_bead_id=rootID (closed included). Used by CloseWorkflowSubtree
// and force-replacement snapshot/restore.
func ListWorkflowBeads(store beads.MoleculeTarget, rootID string) ([]beads.Bead, error) {
	rootID = strings.TrimSpace(rootID)
	if store.Absent() || rootID == "" {
		return nil, nil
	}
	reader := beads.LiveFor(store)
	root, err := reader.Get(rootID)
	if err != nil {
		return nil, err
	}
	descendants, err := reader.List(beads.ListQuery{
		IncludeClosed: true,
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
		},
	})
	if err != nil {
		return nil, err
	}
	beadsByID := map[string]beads.Bead{
		root.ID: root,
	}
	for _, bead := range descendants {
		beadsByID[bead.ID] = bead
	}
	out := make([]beads.Bead, 0, len(beadsByID))
	for _, bead := range beadsByID {
		out = append(out, bead)
	}
	slices.SortFunc(out, func(a, b beads.Bead) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// maxNestedDrainDepth bounds WorkflowTree. Real drain nesting is a handful of
// levels deep, so a deeper chain is a corrupt or cyclic link.
const maxNestedDrainDepth = 16

// WorkflowTreeNode is one workflow of a run tree: its root and the members
// ListWorkflowBeads read for it, the root included.
type WorkflowTreeNode struct {
	Root    beads.Bead
	Members []beads.Bead
}

// WorkflowTree returns the workflow rooted at rootID together with every drain
// item workflow nested under it at any depth, closed ones included, each with
// its members, deepest first and rootID's own workflow last. A drain item
// workflow is a root of its own: its steps carry ITS id in gc.root_bead_id, so
// ListWorkflowBeads(rootID) never reaches them. Its only link to the parent is
// gc.drain_control_id, naming a drain control that is a member of the parent
// workflow. Deepest-first is the order a terminal sweep must close them in, so
// an interrupted sweep leaves the outer levels open for its retry to find. The
// members are the walk's own reads, so a caller that needs them (to find the
// work in progress, say) reads each workflow once.
func WorkflowTree(store beads.MoleculeTarget, rootID string) ([]WorkflowTreeNode, error) {
	rootID = strings.TrimSpace(rootID)
	if store.Absent() || rootID == "" {
		return nil, nil
	}
	reader := beads.LiveFor(store)
	var out []WorkflowTreeNode
	seen := map[string]bool{rootID: true}
	var walk func(id string, depth int) error
	walk = func(id string, depth int) error {
		members, err := ListWorkflowBeads(store, id)
		if err != nil {
			return err
		}
		node := WorkflowTreeNode{Members: members}
		for _, member := range members {
			if member.ID == id {
				node.Root = member
			}
			if depth >= maxNestedDrainDepth || member.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindDrain {
				continue
			}
			items, err := reader.List(beads.ListQuery{
				IncludeClosed: true,
				Metadata:      map[string]string{beadmeta.DrainControlIDMetadataKey: member.ID},
			})
			if err != nil {
				return err
			}
			slices.SortFunc(items, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
			for _, item := range items {
				// The unit convoys a drain creates carry the same link; only
				// workflow roots are nested runs.
				if !IsWorkflowRoot(item) || seen[item.ID] {
					continue
				}
				seen[item.ID] = true
				if err := walk(item.ID, depth+1); err != nil {
					return err
				}
			}
		}
		out = append(out, node)
		return nil
	}
	if err := walk(rootID, 0); err != nil {
		return nil, err
	}
	return out, nil
}

// CloseWorkflowSubtree closes the root and every open descendant of a
// workflow, marking each gc.outcome=skipped. It closes descendants before the
// root and honors in-batch "blocks" dependencies so strict stores can close
// workflow step chains without rejecting blocked-before-blocker order. Returns
// the count of newly closed beads.
func CloseWorkflowSubtree(store beads.MoleculeTarget, rootID string) (int, error) {
	return CloseWorkflowSubtreeAs(store, rootID, beadmeta.OutcomeSkipped, WorkflowSubtreeClosedReason, nil)
}

// CancelWorkflowSubtree closes one workflow root and its open members as
// canceled with the run-cancel close reason, stamping the cancel-intent marker
// on the root alone and sparing its teardown tail. A nested drain item root is
// canceled exactly like the run root: it is a workflow root in its own right,
// so its own controls read gc.cancel_requested off it and its own teardown
// tail still runs. This is the wind-down POST /runs/{id}/cancel performs per
// workflow, and the one the claim-time failed-cancel recovery reuses.
func CancelWorkflowSubtree(store beads.MoleculeTarget, rootID string) (int, error) {
	exclude, err := molecule.TeardownTailExclusion(store, rootID)
	if err != nil {
		return 0, err
	}
	return CloseWorkflowSubtreeAsExcept(
		store,
		rootID,
		beadmeta.OutcomeCanceled,
		RunCanceledCloseReason,
		map[string]string{beadmeta.CancelRequestedMetadataKey: "true"},
		exclude,
	)
}

// CancelWorkflowTree finishes the wind-down of a canceled run: it cancels the
// workflow rooted at rootID and every drain item workflow nested under it,
// deepest first (WorkflowTree's order), through CancelWorkflowSubtree.
// Workflows already closed keep their outcome. It stops at the first error,
// so the outer levels, the run root last of all, stay open for a retry to
// find. It returns the count of newly closed beads, including those a failing
// workflow closed before its error.
func CancelWorkflowTree(store beads.MoleculeTarget, rootID string) (int, error) {
	tree, err := WorkflowTree(store, rootID)
	if err != nil {
		return 0, fmt.Errorf("reading workflow tree of %s: %w", rootID, err)
	}
	total := 0
	for _, node := range tree {
		if node.Root.ID == "" || node.Root.Status == "closed" {
			continue
		}
		n, err := CancelWorkflowSubtree(store, node.Root.ID)
		total += n
		if err != nil {
			return total, fmt.Errorf("canceling workflow %s of run %s: %w", node.Root.ID, rootID, err)
		}
	}
	return total, nil
}

// CloseWorkflowSubtreeAs closes the root and every open descendant of a workflow
// with gc.outcome=outcome and the given close_reason, using the same
// descendant-before-root + blocker-first ordering as CloseWorkflowSubtree so a
// strict store accepts the batch. When rootExtra is non-empty its entries are
// stamped ONLY on the root's close (never smeared onto member beads, e.g. run
// cancel's gc.cancel_requested intent) and the root is closed last, in its own
// batch. On a store whose Tx commits atomically (beads.StoreSupportsAtomicTx),
// that root metadata write and close share one transaction, so a failed close
// persists NEITHER and the root never lingers open carrying a half-set marker.
// On a non-atomic store the write falls back to a set-then-close batch that
// durably records the marker, so the caller's returned error is a retryable
// signal that completes the wind-down rather than losing the intent. Returns
// the count of newly closed beads.
func CloseWorkflowSubtreeAs(store beads.MoleculeTarget, rootID, outcome, reason string, rootExtra map[string]string) (int, error) {
	return CloseWorkflowSubtreeAsExcept(store, rootID, outcome, reason, rootExtra, nil)
}

// CloseWorkflowSubtreeAsExcept is CloseWorkflowSubtreeAs with an exclusion
// predicate: any member for which exclude reports true is left untouched, even
// when it is otherwise open. A nil predicate closes the whole subtree, matching
// CloseWorkflowSubtreeAs.
//
// The exclusion exists for members that stay executable after the workflow
// reaches a terminal state — the teardown tail, which by contract runs after
// the root settles or is canceled (see molecule.TeardownTailExclusion). Callers
// own the policy; this function only skips.
func CloseWorkflowSubtreeAsExcept(store beads.MoleculeTarget, rootID, outcome, reason string, rootExtra map[string]string, exclude func(beads.Bead) bool) (int, error) {
	ordered, err := orderedOpenWorkflowSubtree(store, rootID, exclude)
	if err != nil {
		return 0, err
	}
	if len(ordered) == 0 {
		return 0, nil
	}
	base := map[string]string{
		beadmeta.OutcomeMetadataKey: outcome,
		"close_reason":              reason,
	}
	if len(rootExtra) == 0 {
		return store.CloseAll(ordered, base)
	}

	rootID = strings.TrimSpace(rootID)
	descendants := make([]string, 0, len(ordered))
	rootOpen := false
	for _, id := range ordered {
		if id == rootID {
			rootOpen = true
			continue
		}
		descendants = append(descendants, id)
	}
	total := 0
	if len(descendants) > 0 {
		n, err := store.CloseAll(descendants, base)
		if err != nil {
			return total, err
		}
		total += n
	}
	if rootOpen {
		rootMeta := map[string]string{
			beadmeta.OutcomeMetadataKey: outcome,
			"close_reason":              reason,
		}
		for k, v := range rootExtra {
			rootMeta[k] = v
		}
		n, err := closeRootWithMarker(store, rootID, rootMeta)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// closeRootWithMarker closes the workflow root and stamps its close-only metadata
// (e.g. run cancel's gc.cancel_requested intent). On a store whose Tx commits
// atomically it writes the metadata and closes the root in one transaction, so a
// failed close rolls the marker back and the root never lingers open half-marked;
// on a non-atomic store it falls back to CloseAll's set-then-close, which durably
// records the marker so a retry can complete the wind-down. Returns 1 if the root
// was newly closed, 0 if it was already closed — matching CloseAll's count of
// newly closed beads.
func closeRootWithMarker(store beads.MoleculeTarget, rootID string, rootMeta map[string]string) (int, error) {
	if atomic, ok := beads.As[beads.AtomicTxStore](store); !ok || !atomic.AtomicTx() {
		return store.CloseAll([]string{rootID}, rootMeta)
	}
	// Re-read as close to the write as possible and skip an already-closed root,
	// so a concurrently finalized root is not re-stamped. CloseAll is no such
	// guard: whether it stamps a closed id is store-specific (see the
	// beads.Store CloseAll doc).
	current, err := store.Get(rootID)
	if err != nil {
		return 0, err
	}
	if current.Status == "closed" {
		return 0, nil
	}
	if err := store.Tx("gc: close workflow root "+rootID, func(tx beads.Tx) error {
		if err := tx.SetMetadataBatch(rootID, rootMeta); err != nil {
			return err
		}
		return tx.Close(rootID)
	}); err != nil {
		return 0, err
	}
	return 1, nil
}

// orderedOpenWorkflowSubtree returns the open beads of the workflow rooted at
// rootID (root included) ordered deepest-descendant-first and then blocker-first
// via closeorder.Order, so a strict store accepts the close batch and the root
// sorts last. Closed beads are excluded so an already-terminal member keeps its
// recorded outcome. A non-nil exclude also drops any member it reports true
// for, even though it is open.
func orderedOpenWorkflowSubtree(store beads.MoleculeTarget, rootID string, exclude func(beads.Bead) bool) ([]string, error) {
	matched, err := ListWorkflowBeads(store, rootID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]beads.Bead, len(matched))
	for _, bead := range matched {
		byID[bead.ID] = bead
	}
	depthMemo := make(map[string]int, len(matched))
	const visitingDepth = -1
	var depth func(string) int
	depth = func(id string) int {
		if d, ok := depthMemo[id]; ok {
			if d == visitingDepth {
				return 0
			}
			return d
		}
		bead, ok := byID[id]
		if !ok {
			return 0
		}
		parentID := strings.TrimSpace(bead.ParentID)
		if parentID == "" || parentID == id {
			depthMemo[id] = 0
			return 0
		}
		parent, ok := byID[parentID]
		if !ok || parent.ID == "" {
			depthMemo[id] = 0
			return 0
		}
		depthMemo[id] = visitingDepth
		d := depth(parentID) + 1
		depthMemo[id] = d
		return d
	}
	slices.SortFunc(matched, func(a, b beads.Bead) int {
		if da, db := depth(a.ID), depth(b.ID); da != db {
			return cmp.Compare(db, da)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	ids := make([]string, 0, len(matched))
	for _, bead := range matched {
		// A controller-owned row (a session row, a startup-health episode,
		// a convergence root) is never a workflow member to close, whatever
		// gc.root_bead_id or gc.kind it carries: its owner closes it
		// (mc-dkblm, architecture B).
		if bead.ID == "" || bead.Status == "closed" || coordclass.ControllerOwned(bead) {
			continue
		}
		if exclude != nil && exclude(bead) {
			continue
		}
		ids = append(ids, bead.ID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return closeorder.Order(store, ids)
}

// CloseSpecSidecarsForRoot closes open generated spec sidecars owned by the
// workflow root. It is safe to call after the root has already been closed.
func CloseSpecSidecarsForRoot(store beads.MoleculeTarget, rootID, reason string) (int, error) {
	if store.Absent() {
		return 0, fmt.Errorf("bead store unavailable")
	}
	rootID = strings.TrimSpace(rootID)
	if rootID == "" {
		return 0, nil
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = WorkflowSpecSidecarClosedReason
	}

	matched, err := beads.LiveFor(store).List(beads.ListQuery{
		IncludeClosed: true,
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
		},
		TierMode: beads.TierBoth,
	})
	if err != nil {
		return 0, fmt.Errorf("listing workflow spec sidecars for %s: %w", rootID, err)
	}
	ids := make([]string, 0, len(matched))
	for _, bead := range matched {
		if bead.ID == "" || bead.Status == "closed" || !IsGeneratedSpecSidecar(bead) || coordclass.ControllerOwned(bead) {
			continue
		}
		ids = append(ids, bead.ID)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	slices.Sort(ids)
	ordered, err := closeorder.Order(store, ids)
	if err != nil {
		return 0, fmt.Errorf("ordering workflow spec sidecars for %s: %w", rootID, err)
	}
	return store.CloseAll(ordered, map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass,
		"close_reason":              reason,
	})
}

// CloseSpecSidecarsForClosedRoots closes generated spec sidecars whose owning
// workflow root is already closed. It repairs residues left by older workflow
// finalizers and source-bead close hooks.
func CloseSpecSidecarsForClosedRoots(store beads.MoleculeTarget, reason string) (int, error) {
	if store.Absent() {
		return 0, fmt.Errorf("bead store unavailable")
	}
	specs, err := generatedSpecSidecarCandidates(store)
	if err != nil {
		return 0, err
	}
	rootIDs := make(map[string]struct{})
	for _, spec := range specs {
		rootID := strings.TrimSpace(spec.Metadata[beadmeta.RootBeadIDMetadataKey])
		if rootID == "" {
			continue
		}
		root, err := store.Get(rootID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return 0, fmt.Errorf("loading workflow root %s for spec %s: %w", rootID, spec.ID, err)
		}
		if root.Status == "closed" && IsWorkflowRoot(root) {
			rootIDs[rootID] = struct{}{}
		}
	}
	if len(rootIDs) == 0 {
		return 0, nil
	}
	orderedRoots := make([]string, 0, len(rootIDs))
	for rootID := range rootIDs {
		orderedRoots = append(orderedRoots, rootID)
	}
	slices.Sort(orderedRoots)

	closed := 0
	for _, rootID := range orderedRoots {
		n, err := CloseSpecSidecarsForRoot(store, rootID, reason)
		if err != nil {
			return closed, err
		}
		closed += n
	}
	return closed, nil
}

func generatedSpecSidecarCandidates(store beads.MoleculeTarget) ([]beads.Bead, error) {
	seen := map[string]struct{}{}
	var out []beads.Bead
	appendUnique := func(items []beads.Bead) {
		for _, item := range items {
			if item.ID == "" || item.Status == "closed" || !IsGeneratedSpecSidecar(item) {
				continue
			}
			if _, ok := seen[item.ID]; ok {
				continue
			}
			seen[item.ID] = struct{}{}
			out = append(out, item)
		}
	}

	typed, err := beads.LiveFor(store).List(beads.ListQuery{
		Type:          "spec",
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return nil, fmt.Errorf("listing open spec sidecars by type: %w", err)
	}
	appendUnique(typed)

	marked, err := beads.LiveFor(store).List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.KindMetadataKey: beadmeta.KindSpec},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return nil, fmt.Errorf("listing open spec sidecars by metadata: %w", err)
	}
	appendUnique(marked)

	return out, nil
}

// IsGeneratedSpecSidecar reports whether a bead is a generated workflow spec
// sidecar rather than executable work.
func IsGeneratedSpecSidecar(bead beads.Bead) bool {
	return strings.EqualFold(strings.TrimSpace(bead.Metadata[beadmeta.KindMetadataKey]), beadmeta.KindSpec) ||
		strings.EqualFold(strings.TrimSpace(bead.Type), "spec")
}

// WorkflowBeadSnapshot captures the mutable fields of a workflow subtree
// bead so force-replacement can restore them if the replacement's finalize
// or post-finalize invariant check fails.
type WorkflowBeadSnapshot struct {
	ID            string
	Status        string
	Assignee      string
	Outcome       string
	FailureReason string
	CloseReason   string
}

// SnapshotOpenWorkflowBeads records the status/assignee/outcome of every
// open bead in a workflow subtree, used to roll back a force-replacement
// on finalize failure.
func SnapshotOpenWorkflowBeads(store beads.MoleculeTarget, rootID string) ([]WorkflowBeadSnapshot, error) {
	matched, err := ListWorkflowBeads(store, rootID)
	if err != nil {
		return nil, err
	}
	out := make([]WorkflowBeadSnapshot, 0, len(matched))
	for _, bead := range matched {
		if bead.ID == "" || bead.Status == "closed" {
			continue
		}
		out = append(out, WorkflowBeadSnapshot{
			ID:            bead.ID,
			Status:        bead.Status,
			Assignee:      bead.Assignee,
			Outcome:       bead.Metadata[beadmeta.OutcomeMetadataKey],
			FailureReason: bead.Metadata[beadmeta.FailureReasonMetadataKey],
			CloseReason:   bead.Metadata["close_reason"],
		})
	}
	return out, nil
}

// RestoreWorkflowBeads re-applies a prior WorkflowBeadSnapshot set.
// Continues past individual failures and joins them into one error so the
// caller sees every restoration problem at once.
func RestoreWorkflowBeads(store beads.MoleculeTarget, snapshots []WorkflowBeadSnapshot) error {
	var restoreErr error
	for _, snapshot := range snapshots {
		if strings.TrimSpace(snapshot.ID) == "" {
			continue
		}
		status := snapshot.Status
		assignee := snapshot.Assignee
		if err := store.Update(snapshot.ID, beads.UpdateOpts{
			Status:   &status,
			Assignee: &assignee,
		}); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore bead %s: %w", snapshot.ID, err))
			continue
		}
		if err := store.SetMetadata(snapshot.ID, beadmeta.OutcomeMetadataKey, snapshot.Outcome); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore bead %s outcome: %w", snapshot.ID, err))
		}
		if err := store.SetMetadata(snapshot.ID, beadmeta.FailureReasonMetadataKey, snapshot.FailureReason); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore bead %s failure reason: %w", snapshot.ID, err))
		}
		if err := store.SetMetadata(snapshot.ID, "close_reason", snapshot.CloseReason); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore bead %s close reason: %w", snapshot.ID, err))
		}
	}
	return restoreErr
}

func canonicalCityPath(cityPath string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(cityPath))
	if cleaned == "" || cleaned == "." {
		return "", fmt.Errorf("source workflow lock requires city path")
	}
	return pathutil.NormalizePathForCompare(cleaned), nil
}
