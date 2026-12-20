package beads_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

// This is the second of the two regression tests Risk R1 requires (design
// ga-cm2o5t.1 secs 3, 13.1), alongside the end-to-end reroute test: a
// repo-wide static scan enumerating every non-test call site that writes
// beadmeta.RoutedToMetadataKey, requiring each one to be on this explicit,
// reviewed allow-list.
//
// A raw text scan cannot tell whether a given call site's Store traces back
// to a composition root wrapped with WithRouteChangeClearing -- that would
// need full data-flow analysis. So this test enumerates matches and demands
// each one carry a reviewed justification, same shape as the worker-boundary
// denylist in cmd/gc/worker_boundary_import_test.go: it is a tripwire against
// silent, unreviewed new write sites, not a runtime wrap-verification.
//
// A site is exempt from wrapping only when it can never leave stale
// executor-identity stamps behind. Two proven exemption shapes recur:
//
//   - creation-time-only: the write lands in an in-memory *beads.Bead /
//     recipe / metadata map before that bead's first store.Create. No prior
//     bead -- and so no prior stamps -- exist yet.
//   - deferred-activation: the write supplies the first real gc.routed_to for
//     a bead that was fenced (type="gate", real key deleted, not merely
//     stale) from its own creation until this activation call. The bead was
//     never dispatchable before the write, so it never received live stamps.
//
// Everything else that writes a possibly-different route onto a bead able to
// have been dispatched under a prior route is in scope and must eventually
// route through a wrapped Store.
func TestRoutedToMetadataWriteSitesAreWrappedOrAllowlisted(t *testing.T) {
	repoRoot := findRepoRoot(t)

	allowed := make(map[string]routedToSite, len(routedToAllowlist))
	for _, s := range routedToAllowlist {
		key := allowlistKey(s.path, s.fn)
		if _, dup := allowed[key]; dup {
			t.Fatalf("duplicate allow-list entry %s", key)
		}
		allowed[key] = s
	}
	found := make(map[string]int, len(routedToAllowlist))
	var unlisted []string

	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", "node_modules", "testdata":
				return filepath.SkipDir
			}
			if name != "." && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}

		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("reading %s: %w", path, readErr)
		}
		if isGeneratedGoFile(data) {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return fmt.Errorf("relativizing %s: %w", path, relErr)
		}
		rel = filepath.ToSlash(rel)

		lines := strings.Split(string(data), "\n")
		var matchedLines []int // 1-indexed
		for i, line := range lines {
			for _, p := range routedToPatterns {
				if p.MatchString(line) {
					matchedLines = append(matchedLines, i+1)
					break
				}
			}
		}
		if len(matchedLines) == 0 {
			return nil
		}
		spans, spanErr := funcSpans(rel, data)
		if spanErr != nil {
			return spanErr
		}
		for _, lineNo := range matchedLines {
			key := allowlistKey(rel, enclosingFunc(spans, lineNo))
			if _, ok := allowed[key]; ok {
				found[key]++
				continue
			}
			unlisted = append(unlisted, fmt.Sprintf("%s:%d (in %s): %s", rel, lineNo, key, strings.TrimSpace(lines[lineNo-1])))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", repoRoot, err)
	}

	for _, s := range routedToAllowlist {
		key := allowlistKey(s.path, s.fn)
		want := s.count
		if want == 0 {
			want = 1
		}
		if got := found[key]; got != want {
			t.Errorf("allow-list entry %s reviewed %d beadmeta.RoutedToMetadataKey write pattern(s) in that function but the scan found %d -- a new or removed write in a reviewed function needs a fresh review: update count (or remove the entry) once each site is justified\n  recorded reason: %s", key, want, got, s.reason)
		}
	}
	if len(unlisted) > 0 {
		sort.Strings(unlisted)
		t.Errorf("found %d beadmeta.RoutedToMetadataKey write call site(s) not on the reviewed allow-list in route_clear_store_conformance_test.go:\n%s\n\nEach one must either route through a Store wrapped with beads.WithRouteChangeClearing, or be added to routedToAllowlist with a reviewed justification (design ga-cm2o5t.1 sec 13.1, Risk R1).", len(unlisted), strings.Join(unlisted, "\n"))
	}
}

// routedToPatterns are the four line-level regexes that flag a candidate
// non-test write call site for beadmeta.RoutedToMetadataKey.
var routedToPatterns = []*regexp.Regexp{
	// Direct Store-method calls -- unambiguous writes.
	regexp.MustCompile(`\.SetMetadata(Batch)?\(.*beadmeta\.RoutedToMetadataKey`),
	// Single-key metadata compare-and-set. The CAS capability is resolved
	// past the route-clearing decorator, so a CAS onto gc.routed_to reaches
	// the engine without passing the decorator's own gate; every such site
	// is reviewed here.
	regexp.MustCompile(`\.(CompareAndSetMetadataKey|ApplyMetadataCAS)\(.*beadmeta\.RoutedToMetadataKey`),
	// Composite-literal map-key position. NOT unambiguous: matches both
	// write-shaped structs (UpdateOpts.Metadata, Bead.Metadata) and
	// read/filter-shaped structs (ListQuery.Metadata). Every match is
	// individually triaged in the allow-list below.
	regexp.MustCompile(`beadmeta\.RoutedToMetadataKey\s*:`),
	// Map-index assignment, dotted or bare receiver, excluding == / !=.
	regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_.]*\[beadmeta\.RoutedToMetadataKey\]\s*=[^=]`),
}

// TestRoutedToPatternsClassifyLines pins what each scan pattern does and does
// not flag, so a regex edit cannot silently narrow the tripwire.
func TestRoutedToPatternsClassifyLines(t *testing.T) {
	cases := []struct {
		name string
		line string
		want bool
	}{
		{"SetMetadata", `store.SetMetadata(id, beadmeta.RoutedToMetadataKey, target)`, true},
		{"SetMetadataBatch", `s.SetMetadataBatch(id, map[string]string{beadmeta.RoutedToMetadataKey: t})`, true},
		{"CAS method", `swapped, err := writer.CompareAndSetMetadataKey(live.ID, beadmeta.RoutedToMetadataKey, "", route)`, true},
		{"ApplyMetadataCAS", `out, err := beads.ApplyMetadataCAS(store, id, beadmeta.RoutedToMetadataKey, old, next)`, true},
		{"CAS on another key", `ok, err := w.CompareAndSetMetadataKey(id, beadmeta.SessionNameMetadataKey, "", name)`, false},
		{"ApplyMetadataCAS on another key", `beads.ApplyMetadataCAS(store, id, "gc.lease", "", owner)`, false},
		{"composite literal", `Metadata: map[string]string{beadmeta.RoutedToMetadataKey: pool}`, true},
		{"map assignment", `md[beadmeta.RoutedToMetadataKey] = route`, true},
		{"map comparison", `if md[beadmeta.RoutedToMetadataKey] == route {`, false},
		{"read", `route := bead.Metadata[beadmeta.RoutedToMetadataKey]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := false
			for _, p := range routedToPatterns {
				if p.MatchString(tc.line) {
					got = true
					break
				}
			}
			if got != tc.want {
				t.Fatalf("patterns flag %q = %v, want %v", tc.line, got, tc.want)
			}
		})
	}
}

// TestRoutedToFuncKeysNameEnclosingDeclarations pins how the scan names the
// function around a match, so an allow-list entry means what it says.
func TestRoutedToFuncKeysNameEnclosingDeclarations(t *testing.T) {
	src := `package p

var seed = map[string]string{key: "v"}

func plain() {
	a := 1
}

func (r Recv) value() {
	b := 2
}

func (r *Recv) pointer() {
	c := 3
}

func (r *Gen[T]) generic() {
	d := 4
}

func (r Multi[K, V]) multi() {
	e := 5
}
`
	spans, err := funcSpans("p.go", []byte(src))
	if err != nil {
		t.Fatalf("funcSpans: %v", err)
	}
	cases := []struct {
		marker string
		want   string
	}{
		{`seed = map`, packageScope},
		{`a := 1`, "plain"},
		{`b := 2`, "Recv.value"},
		{`c := 3`, "(*Recv).pointer"},
		{`d := 4`, "(*Gen).generic"},
		{`e := 5`, "Multi.multi"},
	}
	lines := strings.Split(src, "\n")
	for _, tc := range cases {
		line := 0
		for i, l := range lines {
			if strings.Contains(l, tc.marker) {
				line = i + 1
				break
			}
		}
		if line == 0 {
			t.Fatalf("marker %q not in the fixture", tc.marker)
		}
		if got := enclosingFunc(spans, line); got != tc.want {
			t.Errorf("enclosingFunc(line of %q) = %q, want %q", tc.marker, got, tc.want)
		}
	}
	if _, err := funcSpans("bad.go", []byte("package p\nfunc (")); err == nil {
		t.Error("funcSpans accepted a file that does not parse; a write site in it would pass unreviewed")
	}
}

// routedToSite is one reviewed allow-list entry. Sites are keyed by enclosing
// function, not by line number: an unrelated edit elsewhere in the file moves a
// line without changing what was reviewed, and a line-keyed list went stale
// every time main moved. A write added to, or removed from, a reviewed function
// still trips the count check below.
type routedToSite struct {
	path   string // relative to repo root, forward slashes
	fn     string // enclosing function as funcName reports it
	count  int    // matching lines reviewed in fn; 0 means 1
	reason string
}

// routedToAllowlist is the full, reviewed inventory of every non-test
// beadmeta.RoutedToMetadataKey write-pattern match in the repo as of this
// test's authorship (ga-cm2o5t.1.1). Composition-root numbers (#N) refer to
// the Sec 15 Integrations table on parent design ga-cm2o5t.1.
var routedToAllowlist = []routedToSite{
	// --- In scope: genuine reroute writes to pre-existing beads, mapped to
	// an already-documented Sec 15 composition root. Needs
	// WithRouteChangeClearing wrapped in during the GREEN phase. ---
	{
		path:   "cmd/gc/build_desired_state.go",
		fn:     "canonicalizeLegacyBoundAssignedWork",
		reason: "write to a pre-existing bead (canonicalize routed_to spelling on assignee-change repair pass); Root #5 (build_desired_state.go reconciliation loop) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/build_desired_state.go",
		fn:     "canonicalizeLegacyBoundUnassignedRoutedWork",
		reason: "write to a pre-existing bead (canonicalizeLegacyBoundUnassignedRoutedWork); Root #5 (build_desired_state.go reconciliation loop) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/build_desired_state.go",
		fn:     "(*controlDispatcherRouteRepair).write",
		reason: "write to a pre-existing bead (controlDispatcherRouteRepair.persist, repairControlDispatcherRoutesForStoreScope); Root #5 (build_desired_state.go reconciliation loop) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/build_desired_state.go",
		fn:     "applyRouteRepairInMemory",
		reason: "in-memory mirror of the persisted write in (*controlDispatcherRouteRepair).write (applyRouteRepairInMemory), applied only after that durable write already succeeded; same Root #5 -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/cmd_convoy_dispatch.go",
		fn:     "cmdWorkflowReopenSource",
		reason: "write to a pre-existing bead; Root #7 (cmd_convoy_dispatch.go openStoreAtForCity) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/cmd_github.go",
		fn:     "refreshGitHubPRRepairBead",
		reason: "write to a pre-existing bead (refreshGitHubPRRepairBead refreshes route across GitHub re-evaluations of the same PR/head -- one of the flows Risk R1 names for e2e coverage); Root #7 (openGitHubPRRepairStore, transitively via cmd_convoy_dispatch.go per design sec 15) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/cmd_sling.go",
		fn:     "cliBeadRouter.Route",
		reason: "write to a pre-existing bead; Root #3 (cmd_sling.go slingDeps.Store) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/doctor_hold_label_routed_to.go",
		fn:     "(*holdLabelRoutedToCheck).Fix",
		reason: "write to a pre-existing bead; Root #6 (cmd_doctor.go openStoreForCity/storeFactory, shared by all doctor checks) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/doctor_routed_to_checks.go",
		fn:     "(*v2RoutedToNamespaceCheck).Fix",
		reason: "write to a pre-existing bead ((*v2RoutedToNamespaceCheck).Fix rewrites gc.routed_to to its canonical binding-qualified form); Root #6 (cmd_doctor.go openStoreForCity/storeFactory) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "cmd/gc/doctor_run_target_backfill.go",
		fn:     "(*runTargetRoutedToBackfillCheck).Fix",
		reason: "write to a pre-existing bead; Root #6 (cmd_doctor.go openStoreForCity/storeFactory) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "internal/api/handler_sling.go",
		fn:     "apiBeadRouter.Route",
		reason: "write to a pre-existing bead; Root #4 (internal/api/handler_sling.go, API sling composition root per design sec 15) -- wrap that root's store construction in GREEN phase",
	},
	{
		path:   "internal/sling/sling_core.go",
		fn:     "restampWorkBeadRouting",
		reason: "write to a pre-existing bead (restampWorkBeadRouting restamps gc.execution_routed_to and clears gc.routed_to/gc.run_target through deps.Store.SetMetadataBatch); deps.Store is wrapped at both sling roots: Root #3 (cmd_sling.go slingDeps.Store, opened by openAuthoritativeStoreAtForCity, whose wrap is main.go WithRouteChangeClearing; gc sling is not an invocationStoreMemoCommands verb, so it is never handed the undecorated memo store) and Root #4 (handler_sling.go findSlingStore, whose CityBeadStore/BeadStore are policy-wrapped controller stores that wrapWithCachingStoreFeed re-decorates)",
	},

	// --- In scope: genuine reroute writes to pre-existing beads. RESOLVED
	// (previously tracked as candidate Root #9): route_recovery_lane.go,
	// detached_orphan_lane.go, pool_detached_orphan_sweep.go, and
	// demand_serve_predicate.go share CityRuntime store plumbing rooted in a
	// routeRecoveryLane singleton (cmd/gc/route_recovery.go,
	// routeRecoveryLaneOf). Traced in full (ga-cm2o5t.1.1 RED phase): under
	// the common controller-managed path (CityRuntime.cs != nil), the stores
	// for all four sites resolve via controllerState.CityBeadStore/BeadStores,
	// whose only assignment sites (api_state.go constructor and reload path)
	// funnel through wrapWithCachingStore -- the same function that is
	// Root #1. Under the standalone path (CityRuntime.cs == nil), both the
	// standalone city store (openCityStoreAt chain) and standalone rig stores
	// (openStandaloneRigStores calling openStoreAtForCity per rig) converge on
	// the identical terminal function openStoreResultAtForCityWithConfig in
	// main.go -- the same shared factory chain already used by Root #7
	// (cmd_convoy_dispatch.go). So these four sites are not an independent
	// ninth root: wrapping Root #1 and Root #7 in the GREEN phase covers all
	// four. ---
	{
		path:   "cmd/gc/demand_serve_predicate.go",
		fn:     "collapseSlotSuffixedRoutedWork",
		reason: "write to a pre-existing bead (collapseSlotSuffixedRoutedWork persists the base route for a live slot-suffix route -- the FR-2 pool-slot-suffix-collapse scenario the collapsingNormalizer unit test already covers as a normalized no-op); resolves to Root #1 (controller-managed) or Root #7 (standalone), not an independent root -- see block comment above; wrap those roots in GREEN phase",
	},
	{
		path:   "cmd/gc/detached_orphan_lane.go",
		fn:     "restoreDetachedOrphanRoute",
		reason: "write to a pre-existing bead (restoreDetachedOrphanRoute); resolves to Root #1 (controller-managed) or Root #7 (standalone), not an independent root -- see block comment above; wrap those roots in GREEN phase",
	},
	{
		path:   "cmd/gc/pool_detached_orphan_sweep.go",
		fn:     "sweepDetachedHandoffOrphansOnLeg",
		reason: "write to a pre-existing bead (sweepDetachedHandoffOrphansWithRouteStore); resolves to Root #1 (controller-managed) or Root #7 (standalone), not an independent root -- see block comment above; wrap those roots in GREEN phase",
	},
	{
		path:  "cmd/gc/route_recovery_lane.go",
		fn:    "(*routeRecoveryLane).restoreRoute",
		count: 2,
		reason: "two writes to a pre-existing, long-lived, flap-tracked bead in routeRecoveryLane.restoreRoute. (1) The metadata CAS is gated at the capability seam: MetadataCASWriterFor returns the route-clearing gate's wrapper for a store behind the decorator, so a landed swap clears the previous executor's stamps (pinned by TestRouteClearSeam_GenuineRerouteThroughCapabilityClearsStamps and TestRouteRecoveryLaneRestoreToANewExecutorClearsStaleStamps). " +
			"(2) The SetMetadataBatch restore path resolves to Root #1 (controller-managed) or Root #7 (standalone), not an independent root -- see block comment above; wrap those roots in GREEN phase",
	},

	// --- Out of scope: creation-time-only. Each mutates an in-memory
	// *beads.Bead / recipe / metadata map strictly before that bead's first
	// store.Create (or, for the resume/idempotent path, the mutation is
	// discarded entirely rather than applied to a pre-existing bead). No
	// prior bead -- and so no prior stamps -- can exist at mutation time. ---
	{
		path:   "cmd/gc/cmd_order.go",
		fn:     "doOrderRunWithJSON",
		reason: "creation-time-only: labels/routes the bead moments after molecule.Instantiate creates it, in the same call -- no prior stamps possible",
	},
	{
		path:   "cmd/gc/cmd_github.go",
		fn:     "githubPRRepairMetadata",
		reason: "creation-time-only: githubPRRepairMetadata builds the metadata map passed directly to store.Create in the same file (the Metadata field of the beads.Bead handed to store.Create) -- no prior bead exists yet",
	},
	{
		path:   "cmd/gc/order_dispatch.go",
		fn:     "(*memoryOrderDispatcher).dispatchWisp",
		reason: "creation-time-only: identical fresh-creation labeling pattern to doOrderRunWithJSON in cmd_order.go -- no prior stamps possible",
	},
	{
		path:   "internal/dispatch/control.go",
		fn:     "applyAttemptStepRoute",
		count:  2,
		reason: "creation-time-only: both writes in applyAttemptStepRoute mutate *formula.RecipeStep.Metadata in-memory before molecule.Attach creates the retry-attempt bead (spawnNextAttempt) -- no prior bead exists yet",
	},
	{
		path:   "internal/dispatch/control.go",
		fn:     "applyAttemptControlStepRoute",
		reason: "creation-time-only: applyAttemptControlStepRoute mutates *formula.RecipeStep.Metadata before molecule.Attach -- no prior bead exists yet",
	},
	{
		path:   "internal/graphroute/graphroute.go",
		fn:     "ApplyGraphRouteBinding",
		reason: "creation-time-only: mutates *formula.RecipeStep.Metadata before molecule.Instantiate/InstantiateFragment; routing is discarded entirely (not applied to the pre-existing bead) on the idempotent-resume path -- no prior stamps possible",
	},
	{
		path:   "internal/graphroute/graphroute.go",
		fn:     "ApplyGraphControlRouteBinding",
		reason: "creation-time-only: same ApplyGraphRouting pattern as ApplyGraphRouteBinding -- no prior stamps possible",
	},
	{
		path:   "internal/graphroute/graphroute.go",
		fn:     "DecorateGraphWorkflowRecipeWithDefaultBinding",
		reason: "creation-time-only: same ApplyGraphRouting pattern as ApplyGraphRouteBinding -- no prior stamps possible",
	},
	{
		path:   "internal/graphroute/graphroute.go",
		fn:     "stampLegacyRecipeRouting",
		reason: "creation-time-only: same ApplyGraphRouting pattern as ApplyGraphRouteBinding -- no prior stamps possible",
	},

	// --- Out of scope: deferred-activation. Each write supplies the first
	// real gc.routed_to for a bead/wisp fenced (type forced non-dispatchable,
	// real key deleted via deferBeadMetadataValue, not merely stale) since
	// its own creation. Never dispatchable before this call, so never
	// received live-executor stamps to clear. ---
	{
		path:   "cmd/gc/convergence_store.go",
		fn:     "activateDeferredAssigneesIn",
		reason: "deferred-activation: activateDeferredAssignees writes the first real gc.routed_to for a fenced wisp (molecule.DeferredRoutedToMetadataKey pending activation) via ActivateWisp; the wisp is not dispatchable before activation, so it never received live-executor stamps to clear -- same mechanism as deferredRoutingActivationUpdate in internal/molecule/molecule.go",
	},
	{
		path:   "internal/molecule/molecule.go",
		fn:     "deferredRoutingActivationUpdate",
		reason: "deferred-activation: deferredRoutingActivationUpdate writes the first real gc.routed_to for a bead fenced (type=\"gate\", real key deleted via deferBeadMetadataValue, not merely stale) since its own creation in the same Instantiate/InstantiateFragment call (fenceGraphWorkflowBead in molecule.go) or a crash-recovery re-activation of that same never-dispatched state (activateAttachCandidate). The bead is never dispatchable before activation, so it never received live-executor stamps to clear",
	},

	// --- Not writes at all: false positives of the ambiguous composite-
	// literal pattern. ListQuery.Metadata (internal/beads/query.go) is a
	// read/query filter field, not a Store mutation. ---
	{
		path:   "cmd/gc/doctor_pool_idle_routed_work_check.go",
		fn:     "unclaimedRoutedWork",
		reason: "not a write: beads.ListQuery{Metadata: ...} filters a Live.List read by current gc.routed_to value -- ListQuery.Metadata is a query filter field (internal/beads/query.go), not a Store mutation",
	},
	{
		path:   "cmd/gc/wisp_step_inject.go",
		fn:     "stepResolution.rootViaRoutedBridgeIn",
		reason: "not a write: stepResolution.rootViaRoutedBridgeIn calls r.work.List(beads.ListQuery{Metadata: ...}) per assignee to find an already-routed bridge bead -- a pure lookup, no write anywhere in this function",
	},
}

func allowlistKey(path, fn string) string {
	return path + "#" + fn
}

// funcSpan is the 1-indexed, inclusive line range of one top-level function.
type funcSpan struct {
	name       string
	start, end int
}

// packageScope names a match outside every function declaration (a package
// level var initializer, for instance).
const packageScope = "<package scope>"

// funcSpans parses one non-test source file and returns its function
// declarations. A file that does not parse is an error: skipping it would let a
// write site in it pass unreviewed.
func funcSpans(rel string, src []byte) ([]funcSpan, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", rel, err)
	}
	var spans []funcSpan
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		spans = append(spans, funcSpan{
			name:  funcName(fd),
			start: fset.Position(fd.Pos()).Line,
			end:   fset.Position(fd.End()).Line,
		})
	}
	return spans, nil
}

// enclosingFunc names the function whose body holds line, or packageScope.
func enclosingFunc(spans []funcSpan, line int) string {
	for _, sp := range spans {
		if line >= sp.start && line <= sp.end {
			return sp.name
		}
	}
	return packageScope
}

// funcName renders a declaration as it is written in routedToAllowlist: a
// pointer receiver is "(*T).Name", a value receiver "T.Name", a plain function
// "Name". Type parameters on the receiver are dropped.
func funcName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	expr := fd.Recv.List[0].Type
	ptr := false
	if star, ok := expr.(*ast.StarExpr); ok {
		ptr = true
		expr = star.X
	}
	switch x := expr.(type) {
	case *ast.IndexExpr:
		expr = x.X
	case *ast.IndexListExpr:
		expr = x.X
	}
	recv := "?"
	if id, ok := expr.(*ast.Ident); ok {
		recv = id.Name
	}
	if ptr {
		return "(*" + recv + ")." + fd.Name.Name
	}
	return recv + "." + fd.Name.Name
}

// isGeneratedGoFile reports whether data begins (within its first few lines)
// with a standard "Code generated ... DO NOT EDIT" marker, so generated
// clients/stubs never need their own allow-list entries.
func isGeneratedGoFile(data []byte) bool {
	lines := strings.SplitN(string(data), "\n", 20)
	for _, l := range lines {
		if strings.Contains(l, "Code generated") && strings.Contains(l, "DO NOT EDIT") {
			return true
		}
	}
	return false
}

// findRepoRoot returns the module root. Under Bazel the runfiles tree (this
// test's //:go.mod + //:repo_go_srcs data) is the module, because Bazel
// compiles with runfiles-relative paths and runtime.Caller arithmetic lands on
// "." rather than the root. Elsewhere it walks up from this test file's own
// directory to the nearest ancestor containing go.mod.
func findRepoRoot(t *testing.T) string {
	t.Helper()
	if root := bazeltest.OverrideRoot(); root != "" {
		return root
	}
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(currentFile)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find go.mod above %s", filepath.Dir(currentFile))
		}
		dir = parent
	}
}
