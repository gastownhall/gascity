// Package sling implements work routing operations for Gas City.
// It provides DoSling and DoSlingBatch for dispatching beads to agents,
// including formula instantiation, graph workflow decoration, and
// convoy auto-creation.
package sling

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
)

// BeadQuerier can retrieve a single bead by ID.
type BeadQuerier interface {
	Get(id string) (beads.Bead, error)
}

// BeadChildQuerier extends BeadQuerier with the ability to query child beads.
type BeadChildQuerier interface {
	BeadQuerier
	List(query beads.ListQuery) ([]beads.Bead, error)
}

// SlingOpts captures the user's intent for a sling operation.
type SlingOpts struct {
	Target        config.Agent
	BeadOrFormula string
	IsFormula     bool
	OnFormula     string
	NoFormula     bool
	SkipPoke      bool
	Title         string
	Vars          []string
	Merge         string // "", "direct", "mr", "local"
	NoConvoy      bool
	Owned         bool
	Nudge         bool
	Force         bool
	DryRun        bool
	// Reassign clears any existing human assignee on the bead before
	// routing so the target pool/agent can claim it. Without this, a
	// bead claimed by a human (`bd update --claim`) stays invisible
	// to the pool's claim filter even after sling sets gc.routed_to.
	// See gastownhall/gascity#1007.
	Reassign bool
	// InlineText is set only by the CLI path for ad-hoc task text. API
	// callers always provide explicit bead or formula references.
	InlineText bool
	ScopeKind  string
	ScopeRef   string
	// Initiator names who launched this sling: the verified principal of the
	// API request (a write-grant key id), or, for a local `gc sling` run from
	// inside a session, the initiator of the work that session has claimed:
	// that of the open run a claimed bead is the input of, else the claimed
	// bead's own stamp, else its open run root's (cmd/gc sling_inherit.go).
	// An inherited value is only as trustworthy as that stamp and the session
	// identity in the caller's environment. When set, sling records it as
	// gc.initiator on every root it instantiates and on the bead it routes,
	// before routing, so the stamp is present before any worker can claim the
	// work. Empty stamps nothing.
	Initiator string
}

// rootMetadata is the metadata sling asks molecule to write on every root it
// instantiates for these options.
func (o SlingOpts) rootMetadata() map[string]string {
	if o.Initiator == "" {
		return nil
	}
	return map[string]string{beadmeta.InitiatorMetadataKey: o.Initiator}
}

// AgentResolver resolves an agent name to a config.Agent.
type AgentResolver interface {
	ResolveAgent(cfg *config.City, name, rigContext string) (config.Agent, bool)
}

// BranchResolver resolves the default branch for a directory and checks the
// refs a sling hands to a formula as base_branch.
type BranchResolver interface {
	DefaultBranch(dir string) string
	// BaseRefMissing reports true only when dir is a git repository in which
	// ref resolves to no commit. Anything it cannot decide (dir is not a
	// repository, git is unavailable) reports false.
	BaseRefMissing(dir, ref string) bool
}

// Notifier sends wake notifications to the controller and control
// dispatcher. Methods are best-effort.
type Notifier interface {
	PokeController(cityPath string)
	PokeControlDispatch(cityPath string)
}

// BeadRouter routes a bead to an agent using typed structured data.
// Replaces the shell-string SlingRunner for callers using the intent API.
type BeadRouter interface {
	Route(ctx context.Context, req RouteRequest) error
}

// SourceWorkflowStore is one entry from the list of bead stores the sling
// layer should consult when enforcing source-workflow singleton invariants.
// StoreRef identifies the store scope (e.g. "city:foo" / "rig:alpha").
type SourceWorkflowStore struct {
	Store    beads.Store
	StoreRef string
	// Strict marks a store whose live-root scan failure must abort the sling
	// instead of degrading to a SourceWorkflowStoreScanWarning. The selected
	// source store is always strict; a caller sets this for any other store that
	// structurally HOLDS the answer the singleton guard depends on — on a
	// converged split city that is the relocated graph binding, where every live
	// workflow root lives. Tolerating a fault there would answer "no conflict"
	// from the one store that could have said otherwise.
	Strict bool
}

// RouteRequest describes a bead routing operation in typed terms.
type RouteRequest struct {
	BeadID   string
	Target   string            // qualified agent name
	Metadata map[string]string // gc.routed_to, pool label, etc.
	WorkDir  string            // rig directory for command execution
	Env      map[string]string // extra env vars (GC_SLING_TARGET, etc.)
	Force    bool              // allow best-effort routing when the bead is absent
	// Store is the molecule target that holds BeadID and that built-in
	// routing must stamp. An absent target means the router's own default
	// store (the work store the sling was configured with). A formula wisp
	// root is minted in the graph store (SlingDeps.GraphStore), which on a
	// city whose graph class is relocated to a [storage] binding is not the
	// work store (#6054).
	Store beads.MoleculeTarget
}

// SlingDeps bundles infrastructure dependencies for sling operations.
type SlingDeps struct {
	CityName string
	CityPath string
	Cfg      *config.City
	SP       runtime.Provider
	Runner   SlingRunner
	// Store is the work store of the sling's scope: the city's, or the rig's
	// for a rig-scope sling. It holds the source bead and its convoys.
	Store beads.WorkStore
	// GraphStore owns graph (workflow/v2) beads: the workflow molecule a sling
	// materializes (root + steps + deps) and its graph-routing metadata. The
	// source bead a workflow is launched from stays in Store (the work-class
	// store). It is the graph store at the sling's scope (storeref
	// Stores.GraphFor): the binding on a city that relocates the graph class,
	// else Store's own store. The caller supplies it; DoSling refuses a zero
	// one.
	GraphStore beads.GraphStore
	// Sessions is the city's sessions store, whatever the sling's scope:
	// session beads live only there (the city store, or the binding a split
	// city relocates the class to), never in a rig store. A zero handle reads
	// no session store.
	Sessions beads.SessionStore
	// Events records best-effort current execution facts after graph workflow
	// materialization. Nil leaves sling event-silent.
	Events events.Recorder
	// ExecutionWorkStore, when set, is the work-store leg execution-fact
	// projection reads through instead of Store. On a split-store city the
	// launch beads a convoy tracks may be resident in a per-rig store, so the
	// caller supplies a read leg that routes a primary miss to the owning
	// store. Nil keeps the single-store behavior of reading Store.
	ExecutionWorkStore beads.Store
	StoreRef           string
	// ValidationQuerier overrides Store for existence checks when a caller has
	// already resolved the bead through a narrower view.
	ValidationQuerier BeadQuerier
	// SourceWorkflowStores lists every bead store that may contain workflow
	// roots for source-workflow singleton checks and recovery.
	SourceWorkflowStores func() ([]SourceWorkflowStore, error)
	// SourceWorkflowStoreScanWarning reports a non-source store whose live-root
	// scan failed and was skipped. When nil, scan failures remain fatal. The
	// source store identified by StoreRef is always strict and is never skipped.
	SourceWorkflowStoreScanWarning func(storeRef string, err error)
	Tracer                         func(format string, args ...any)

	// Narrow interfaces (matches established internal package patterns).
	Resolver AgentResolver  // agent name resolution
	Branches BranchResolver // git default branch lookup (nil = skip)
	Notify   Notifier       // controller/dispatcher wake (nil = skip)
	Router   BeadRouter     // typed bead routing (nil = use Runner)
	// DirectSessionResolver optionally materializes direct graph assignee
	// targets to concrete session bead IDs.
	DirectSessionResolver graphroute.DirectSessionResolver
}

// moleculeTargetFor is the molecule target a compiled recipe's molecule is
// poured into: the graph store for a graph-class recipe (a graph.v2
// workflow, a root-only wisp), the work store for a work-class one (a v1
// POURED molecule container with plain steps). This is the rule order
// dispatch, `gc order run` and `gc formula cook` follow (moleculeClassStore
// in cmd/gc), so a v1 poured molecule stays visible to every work-scope
// reader. On a single-store city both are the same store.
func (deps SlingDeps) moleculeTargetFor(recipe *formula.Recipe) beads.MoleculeTarget {
	if molecule.RecipeClass(recipe) == coordclass.ClassGraph {
		return beads.GraphMolecule(deps.GraphStore)
	}
	return beads.WorkMolecule(deps.Store)
}

// graphrouteDeps projects the graph-routing subset of SlingDeps into
// graphroute.Deps. Store, city name, and config travel as explicit
// parameters on every graphroute entry point, so only these fields cross
// the boundary.
func (deps SlingDeps) graphrouteDeps() graphroute.Deps {
	return graphroute.Deps{
		CityPath:              deps.CityPath,
		Resolver:              deps.Resolver,
		DirectSessionResolver: deps.DirectSessionResolver,
	}
}

// SlingResult holds the structured output of a sling operation.
// Contains only data fields -- callers format display strings.
type SlingResult struct {
	BeadID      string // the routed bead ID (or wisp root for formula)
	Target      string // qualified agent name
	Method      string // "bead", "formula", "on-formula", "default-on-formula"
	WorkflowID  string // non-empty for graph workflow launches
	ConvoyID    string // non-empty if auto-convoy was created
	WispRootID  string // non-empty for on-formula/default-formula attachment
	FormulaName string // formula used (for display)
	Idempotent  bool   // true if bead was already routed (skipped)
	DryRun      bool   // true if this was a dry-run (no mutations)

	// routeOnly makes DoSling take the plain-bead route (see
	// BeadCheckResult.RouteOnly).
	routeOnly bool

	// Structured warnings (callers decide how to display).
	AgentSuspended bool     // target agent is suspended
	CitySuspended  bool     // the city is effectively suspended
	SuspendedRig   string   // non-empty: name of the target's rig, which is suspended
	PoolEmpty      bool     // pool max=0
	AutoBurned     []string // IDs of auto-burned stale molecules
	MetadataErrors []string // non-fatal metadata write failures
	BeadWarnings   []string // pre-flight bead state warnings
	Deprecations   []string // deprecated formula constructs (graph.v2 issue alias)

	// Batch fields (populated by DoSlingBatch).
	ContainerType string // "convoy", "epic", etc. (batch only)
	Routed        int
	Failed        int
	Skipped       int // total skipped (idempotent + not open at dispatch turn + not open at listing)
	IdempotentCt  int // how many were skipped due to idempotency
	NotOpenCt     int // how many were listed open but no longer open at their dispatch turn
	Total         int
	NudgeAgent    *config.Agent // non-nil if caller should nudge

	// Per-child results for batch operations.
	Children []SlingChildResult
}

// SlingChildResult holds the outcome for a single child in batch sling.
type SlingChildResult struct {
	BeadID      string
	Status      string // bead status (for skipped non-open children)
	Routed      bool
	Skipped     bool // idempotent or non-open
	Failed      bool
	FailReason  string
	WorkflowID  string // if graph workflow attached
	WispRootID  string // if formula attached
	FormulaName string // formula used
	// Conflict is the live source workflow that refused the child's launch,
	// when that is why it failed.
	Conflict *sourceworkflow.ConflictError
}

// Sling provides intent-based work routing operations. Construct via New.
type Sling struct {
	deps SlingDeps
}

// New creates a Sling instance after validating required deps.
func New(deps SlingDeps) (*Sling, error) {
	if err := validateDeps(deps); err != nil {
		return nil, err
	}
	return &Sling{deps: deps}, nil
}

// RouteOpts holds options for plain bead routing.
type RouteOpts struct {
	Merge    string // "", "direct", "mr", "local"
	NoConvoy bool
	Owned    bool
	// Reassign clears any existing human assignee on the bead before routing,
	// so a sling can hand a bead claimed via `bd update --claim` to a new
	// target's pool. Mapped straight to SlingOpts.Reassign; without it neither
	// RouteBead nor the API sling path can express --reassign. See #1007.
	Reassign bool
	Nudge    bool
	Force    bool
	DryRun   bool
	// InlineText is set only by the CLI path for ad-hoc task text. API
	// callers always provide explicit bead or formula references.
	InlineText bool
	SkipPoke   bool
	// NoFormula suppresses default_sling_formula attachment even when the
	// target agent has one configured. Without this field, ExpandConvoy
	// cannot propagate --no-formula through DoSlingBatch.
	NoFormula bool
	// Initiator mirrors SlingOpts.Initiator. Without it the plain-route hop
	// from Dispatch through ExpandConvoy would drop the verified principal.
	Initiator string
}

// FormulaOpts holds options for formula-based operations.
type FormulaOpts struct {
	Title string
	Vars  []string
	Merge string
	Nudge bool
	Force bool
	// NoConvoy and Owned mirror RouteOpts. Meaningful on AttachFormula (attached
	// routes are !IsFormula so auto-convoy applies); a no-op on a fresh
	// LaunchFormula, matching the Reassign precedent below. Kept here so the API
	// formula paths honor the wire no_convoy/owned fields.
	NoConvoy bool
	Owned    bool
	// Reassign clears any existing human assignee before routing. Meaningful
	// on AttachFormula (an existing bead may be claimed, and the attach route
	// is !IsFormula); a guaranteed no-op on a fresh LaunchFormula, whose
	// IsFormula route is skipped by shouldReopenForReassign so the formula name
	// is never mistaken for a bead ID. Kept here so the API formula paths honor
	// the wire reassign field, matching RouteOpts.
	Reassign  bool
	DryRun    bool
	SkipPoke  bool
	ScopeKind string
	ScopeRef  string
	// Initiator mirrors SlingOpts.Initiator.
	Initiator string
}

// RouteBead routes a plain bead to an agent.
func (s *Sling) RouteBead(_ context.Context, beadID string, target config.Agent, opts RouteOpts) (SlingResult, error) {
	return DoSling(SlingOpts{
		Target:        target,
		BeadOrFormula: beadID,
		Merge:         opts.Merge,
		NoConvoy:      opts.NoConvoy,
		Owned:         opts.Owned,
		Reassign:      opts.Reassign,
		Nudge:         opts.Nudge,
		Force:         opts.Force,
		SkipPoke:      opts.SkipPoke,
		DryRun:        opts.DryRun,
		InlineText:    opts.InlineText,
		NoFormula:     opts.NoFormula,
		Initiator:     opts.Initiator,
	}, s.deps, s.deps.Store)
}

// LaunchFormula instantiates a formula and routes the resulting wisp.
func (s *Sling) LaunchFormula(_ context.Context, formulaName string, target config.Agent, opts FormulaOpts) (SlingResult, error) {
	return DoSling(SlingOpts{
		Target:        target,
		BeadOrFormula: formulaName,
		IsFormula:     true,
		Title:         opts.Title,
		Vars:          opts.Vars,
		Merge:         opts.Merge,
		NoConvoy:      opts.NoConvoy,
		Owned:         opts.Owned,
		Nudge:         opts.Nudge,
		Force:         opts.Force,
		Reassign:      opts.Reassign,
		SkipPoke:      opts.SkipPoke,
		DryRun:        opts.DryRun,
		ScopeKind:     opts.ScopeKind,
		ScopeRef:      opts.ScopeRef,
		Initiator:     opts.Initiator,
	}, s.deps, s.deps.Store)
}

// AttachFormula attaches a formula wisp to an existing bead and routes the bead.
func (s *Sling) AttachFormula(_ context.Context, formulaName, beadID string, target config.Agent, opts FormulaOpts) (SlingResult, error) {
	return DoSling(SlingOpts{
		Target:        target,
		BeadOrFormula: beadID,
		OnFormula:     formulaName,
		Title:         opts.Title,
		Vars:          opts.Vars,
		Merge:         opts.Merge,
		NoConvoy:      opts.NoConvoy,
		Owned:         opts.Owned,
		Nudge:         opts.Nudge,
		Force:         opts.Force,
		Reassign:      opts.Reassign,
		SkipPoke:      opts.SkipPoke,
		DryRun:        opts.DryRun,
		ScopeKind:     opts.ScopeKind,
		ScopeRef:      opts.ScopeRef,
		Initiator:     opts.Initiator,
	}, s.deps, s.deps.Store)
}

// Dispatch is the one entry point `gc sling` and POST /v0/city/{c}/sling share
// for an explicit target. It takes the caller's whole intent as SlingOpts (bead
// or formula, --on, --no-formula, title, vars, scope and the routing flags)
// and lets the domain decide what it means: a standalone formula launch, an
// explicit or default-formula attachment, a plain route, or a convoy whose open
// children are routed one by one. Keeping that decision here rather than in
// each transport is what keeps the API from drifting from the CLI; the API
// once skipped convoy expansion and dropped title and vars on the target's
// default formula. querier is the store the bead or convoy is read from.
//
// A convoy's members are read through convoy.MembersIn, which follows its
// tracks edges, only when querier is the work handle (beads.WorkStore, as
// both doors pass SlingDeps.Store); any other querier expands to the
// convoy's DB children alone, and a tracks-only member is not routed.
func (s *Sling) Dispatch(ctx context.Context, opts SlingOpts, querier BeadChildQuerier) (SlingResult, error) {
	if opts.IsFormula || opts.OnFormula != "" || (!opts.NoFormula && opts.Target.EffectiveDefaultSlingFormula() != "") {
		// Formula paths attach per child (or treat a convoy as one graph.v2
		// input), which DoSlingBatch handles directly.
		return DoSlingBatch(opts, s.deps, querier)
	}
	return s.ExpandConvoy(ctx, opts.BeadOrFormula, opts.Target, RouteOpts{
		Merge:      opts.Merge,
		NoConvoy:   opts.NoConvoy,
		Owned:      opts.Owned,
		Reassign:   opts.Reassign,
		Nudge:      opts.Nudge,
		Force:      opts.Force,
		SkipPoke:   opts.SkipPoke,
		DryRun:     opts.DryRun,
		InlineText: opts.InlineText,
		NoFormula:  opts.NoFormula,
		Initiator:  opts.Initiator,
	}, querier)
}

// ExpandConvoy expands a convoy and routes each open child.
//
// A convoy's members are read through convoy.MembersIn, which follows its
// tracks edges, only when querier is the work handle (beads.WorkStore, as
// both doors pass SlingDeps.Store); any other querier expands to the
// convoy's DB children alone, and a tracks-only member is not routed.
func (s *Sling) ExpandConvoy(_ context.Context, convoyID string, target config.Agent, opts RouteOpts, querier BeadChildQuerier) (SlingResult, error) {
	return DoSlingBatch(SlingOpts{
		Target:        target,
		BeadOrFormula: convoyID,
		Merge:         opts.Merge,
		NoConvoy:      opts.NoConvoy,
		Owned:         opts.Owned,
		Reassign:      opts.Reassign,
		Nudge:         opts.Nudge,
		Force:         opts.Force,
		SkipPoke:      opts.SkipPoke,
		DryRun:        opts.DryRun,
		InlineText:    opts.InlineText,
		NoFormula:     opts.NoFormula,
		Initiator:     opts.Initiator,
	}, s.deps, querier)
}

// ScaleInfo holds pool scaling parameters for an agent.
type ScaleInfo struct {
	Min int
	Max int
}

// SlingRunner executes a shell command in the given directory with optional
// extra env vars and returns combined output.
type SlingRunner func(dir, command string, env map[string]string) (string, error)

// SlingTracef calls the package-level trace function if set. Wire via
// SetTracer at process startup; the domain package never opens files or
// reads environment variables directly.
func SlingTracef(format string, args ...any) {
	if globalTracer != nil {
		globalTracer(format, args...)
	}
}

var globalTracer func(format string, args ...any)

// SetTracer installs the package-level trace function. Call once at
// process startup from the CLI edge.
func SetTracer(fn func(format string, args ...any)) {
	globalTracer = fn
}

// FindRigByPrefix finds a rig whose effective prefix matches (case-insensitive).
func FindRigByPrefix(cfg *config.City, prefix string) (config.Rig, bool) {
	if cfg == nil {
		return config.Rig{}, false
	}
	lp := strings.ToLower(prefix)
	for _, r := range cfg.Rigs {
		if strings.ToLower(r.EffectivePrefix()) == lp {
			return r, true
		}
	}
	return config.Rig{}, false
}

// IsHQPrefix reports whether prefix matches the city's HQ bead prefix.
func IsHQPrefix(cfg *config.City, prefix string) bool {
	prefix = strings.TrimSpace(prefix)
	return cfg != nil && prefix != "" && strings.EqualFold(prefix, config.EffectiveHQPrefix(cfg))
}

// RigDirForBead resolves the rig directory for a bead ID by extracting
// the bead prefix and looking up the rig path. Honors hyphenated rig
// prefixes via BeadPrefixForCity.
func RigDirForBead(cfg *config.City, beadID string) string {
	bp := BeadPrefixForCity(cfg, beadID)
	if bp == "" {
		return ""
	}
	if rig, ok := FindRigByPrefix(cfg, bp); ok {
		return rig.Path
	}
	return ""
}

// RigDirForAgent returns the rig directory for an agent by matching its Dir
// field to a rig name or configured rig path.
func RigDirForAgent(cfg *config.City, a config.Agent) string {
	rigName := rigNameForAgent(cfg, a)
	if rigName == "" {
		return ""
	}
	for _, r := range cfg.Rigs {
		if r.Name == rigName {
			return r.Path
		}
	}
	return ""
}

// SlingDirForBead returns the directory for sling command execution.
func SlingDirForBead(cfg *config.City, cityPath, beadID string) string {
	if dir := RigDirForBead(cfg, beadID); dir != "" {
		return dir
	}
	return cityPath
}

// BuildSlingCommand replaces {} in the sling query template with the bead ID.
// The bead ID is quoted as one literal argument of the interpreter the command
// runs under (runtime.ShellQuote) to prevent command injection: POSIX quoting
// does not protect a command PowerShell runs. That quoting protects only the
// interpreter: on Windows, when the sling program is a batch file, cmd.exe
// reads the ID again and runs or expands what it holds whatever the quoting,
// so a caller that runs the result first checks the ID with
// CheckSlingQueryBeadID.
func BuildSlingCommand(template, beadID string) string {
	return strings.ReplaceAll(template, "{}", runtime.ShellQuote(beadID))
}

// BuildSlingCommandForAgent expands any PathContext placeholders in a custom
// sling_query, then replaces {} with the bead ID. Malformed templates fall back
// to the raw sling_query so routing behavior remains non-fatal. The returned
// warning is non-empty when template expansion failed and the raw template was
// used as fallback.
func BuildSlingCommandForAgent(fieldName, template, beadID, cityPath, cityName string, a config.Agent, rigs []config.Rig) (command, warning string) {
	if strings.Contains(template, "{{") {
		expanded, err := workdirutil.ExpandCommandTemplate(template, cityPath, cityName, a, rigs)
		if err != nil {
			if fieldName == "" {
				fieldName = "sling_query"
			}
			warning = fmt.Sprintf("BuildSlingCommandForAgent: agent %q field %q: %v (using raw command)", a.QualifiedName(), fieldName, err)
		} else {
			template = expanded
		}
	}
	return BuildSlingCommand(template, beadID), warning
}

// FormatBeadLabel formats a bead ID with optional title for display.
func FormatBeadLabel(id, title string) string {
	if title != "" {
		return id + " — " + fmt.Sprintf("%q", title)
	}
	return id
}

// BeadPrefix extracts the rig prefix from a bead ID using a config-free
// last-hyphen heuristic. "HW-7" -> "hw", "pieces-annotator-x8o" ->
// "pieces-annotator".
//
// If the final segment looks word-like rather than ID-like, it falls back to
// the first dash so ordinary prose such as "code-review-please" still resolves
// as "code". Callers with city config should use BeadPrefixForCity for
// deterministic longest-prefix resolution.
func BeadPrefix(beadID string) string {
	return beadPrefixHeuristic(beadID)
}

func beadPrefixHeuristic(beadID string) string {
	beadID = strings.TrimSpace(beadID)
	lastIdx := strings.LastIndex(beadID, "-")
	if lastIdx <= 0 {
		return ""
	}
	suffix := beadID[lastIdx+1:]
	if suffix == "" {
		return strings.ToLower(strings.TrimRight(beadID[:lastIdx], "-"))
	}
	base := suffix
	if dot := strings.IndexByte(suffix, '.'); dot > 0 {
		base = suffix[:dot]
	}
	if isBeadNumeric(base) || isBeadHash(base) {
		return strings.ToLower(strings.TrimRight(beadID[:lastIdx], "-"))
	}
	firstIdx := strings.Index(beadID, "-")
	if firstIdx <= 0 {
		return ""
	}
	return strings.ToLower(beadID[:firstIdx])
}

func isBeadNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// isBeadHash is only the config-free BeadPrefix heuristic's suffix gate. It
// intentionally rejects longer all-letter words so prose like
// "code-review-please" falls back to the first dash instead of being treated
// as a hyphenated rig prefix. Config-aware routing must use BeadPrefixForCity
// and the configured-prefix matchers instead.
func isBeadHash(s string) bool {
	if len(s) < 3 || len(s) > 8 {
		return false
	}
	hasDigit := len(s) == 3
	for _, c := range s {
		if c >= '0' && c <= '9' {
			hasDigit = true
			continue
		}
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return hasDigit
}

// BeadPrefixForCity returns the configured rig (or HQ) prefix that beadID
// belongs to, preferring the longest match so hyphenated rig prefixes resolve
// correctly. It does not require the suffix to pass the short bead-ID shape
// gate; callers that need to decide bead ID vs inline text should use
// LooksLikeConfiguredBeadID. Falls back to BeadPrefix when no configured
// prefix matches. Returns "" if the bead has no dash and no configured-prefix
// match.
func BeadPrefixForCity(cfg *config.City, beadID string) string {
	if p := matchConfiguredBeadPrefixCandidate(cfg, beadID); p != "" {
		return p
	}
	return BeadPrefix(beadID)
}

// LooksLikeConfiguredBeadID reports whether s parses as a bead ID whose
// prefix matches the city's HQ prefix or any configured rig's effective
// prefix. Unlike BeadIDParts, it accepts hyphenated rig prefixes
// (e.g. "agent-diagnostics-hnn" with rig "agent-diagnostics"). The
// trailing suffix must be alphanumeric (allowing an optional ".child"
// hierarchical part) and at most 8 characters long.
func LooksLikeConfiguredBeadID(cfg *config.City, s string) bool {
	return matchConfiguredBeadPrefix(cfg, s) != ""
}

// matchConfiguredBeadPrefix returns the longest configured prefix
// (HQ or rig) that beadID begins with, provided the trailing suffix
// passes the bead-suffix shape gate. Match is case-insensitive on the
// prefix; the returned value is the lower-cased configured prefix.
// Returns "" if no configured prefix matches.
func matchConfiguredBeadPrefix(cfg *config.City, beadID string) string {
	return matchConfiguredBeadPrefixBySuffix(cfg, beadID, true)
}

func matchConfiguredBeadPrefixCandidate(cfg *config.City, beadID string) string {
	return matchConfiguredBeadPrefixBySuffix(cfg, beadID, false)
}

func matchConfiguredBeadPrefixBySuffix(cfg *config.City, beadID string, requireValidSuffix bool) string {
	beadID = strings.TrimSpace(beadID)
	if cfg == nil || beadID == "" || strings.ContainsAny(beadID, " \t\n") {
		return ""
	}
	candidates := configuredBeadPrefixes(cfg)
	// Track the longest matching prefix; equal-length ties keep the first
	// match, matching the order semantics of FindRigByPrefix.
	best := ""
	bestLen := 0
	lower := strings.ToLower(beadID)
	for _, p := range candidates {
		lp := strings.ToLower(p)
		if len(lp) <= bestLen {
			continue
		}
		if !strings.HasPrefix(lower, lp+"-") {
			continue
		}
		if requireValidSuffix {
			suffix := beadID[len(lp)+1:]
			if !validBeadSuffix(suffix) {
				continue
			}
		}
		best = lp
		bestLen = len(lp)
	}
	return best
}

// configuredBeadPrefixes returns every prefix the city accepts for bead
// IDs: the city's HQ prefix plus each rig's effective prefix. Empty
// entries are skipped. The caller picks the longest match; order only
// matters when equal-length matches tie, in which case the first match
// (HQ before rigs, then cfg.Rigs declaration order) is kept. Note that
// config validation rejects duplicate prefixes, so ties should not
// appear in valid configs.
func configuredBeadPrefixes(cfg *config.City) []string {
	if cfg == nil {
		return nil
	}
	out := make([]string, 0, len(cfg.Rigs)+1)
	if hq := config.EffectiveHQPrefix(cfg); hq != "" {
		out = append(out, hq)
	}
	for i := range cfg.Rigs {
		if p := cfg.Rigs[i].EffectivePrefix(); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// validBeadSuffix reports whether suffix is a plausible bead-ID suffix:
// a non-empty alphanumeric base of at most 8 characters, optionally
// followed by ".child" hierarchical parts. The hierarchical portion is
// not validated, matching BeadIDParts which truncates at the first dot before
// validating the base. This is the configured-prefix suffix gate for
// LooksLikeConfiguredBeadID; it does not try to distinguish hash-like IDs from
// prose because the prefix has already matched city config.
func validBeadSuffix(suffix string) bool {
	base := suffix
	if dot := strings.IndexByte(suffix, '.'); dot > 0 {
		base = suffix[:dot]
	}
	if base == "" || len(base) > 8 {
		return false
	}
	for _, c := range base {
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// RigPrefixForAgent returns the rig prefix that an agent's rig uses for bead IDs.
func RigPrefixForAgent(a config.Agent, cfg *config.City) string {
	if a.Dir == "" || cfg == nil {
		return ""
	}
	for _, r := range cfg.Rigs {
		if r.Name == a.Dir {
			return r.EffectivePrefix()
		}
	}
	return ""
}

// CheckCrossRig returns a warning message if a rig-scoped agent receives
// a bead from a different rig. Returns "" if routing is safe.
func CheckCrossRig(beadID string, a config.Agent, cfg *config.City) string {
	err := CrossRigRouteError(beadID, a, cfg)
	if err == nil {
		return ""
	}
	return err.Error()
}

// CrossRigError reports that a rig-scoped agent was asked to route a bead from
// a different rig.
type CrossRigError struct {
	BeadID     string
	BeadPrefix string
	Target     string
	RigPrefix  string
	// ForceRefused reports that --force would not route the bead either:
	// the target cannot read the store the bead lives in, so the cross-store
	// check refuses the forced sling. The message then leaves --force out of
	// its remedies.
	ForceRefused bool
}

// Error returns the cross-rig routing diagnostic.
func (e *CrossRigError) Error() string {
	remedy := "Re-file the bead in that rig, pick a city-scope target, or pass --force to override."
	if e.ForceRefused {
		remedy = "Re-file the bead in that rig or pick a city-scope target; --force does not " +
			"override this one, because the target cannot read the bead's store."
	}
	return fmt.Sprintf("gc sling: refusing cross-rig route: bead %s (prefix %q) "+
		"does not belong to %s (rig prefix %q); nothing was routed. %s",
		e.BeadID, e.BeadPrefix, e.Target, e.RigPrefix, remedy)
}

// CrossRigRouteError returns a typed cross-rig error when routing is unsafe.
func CrossRigRouteError(beadID string, a config.Agent, cfg *config.City) *CrossRigError {
	if cfg == nil || a.Dir == "" {
		return nil
	}
	bp := BeadPrefixForCity(cfg, beadID)
	if bp == "" {
		return nil
	}
	rp := RigPrefixForAgent(a, cfg)
	if rp == "" {
		return nil
	}
	if strings.EqualFold(bp, rp) {
		return nil
	}
	return &CrossRigError{
		BeadID:     beadID,
		BeadPrefix: bp,
		Target:     a.QualifiedName(),
		RigPrefix:  rp,
	}
}

// CrossStoreRouteError reports that a target agent cannot read the workflow
// store containing the routed bead.
type CrossStoreRouteError struct {
	BeadID            string
	StoreRef          string
	Target            string
	ReachableStoreRef string
}

// Error returns the cross-store routing diagnostic.
func (e *CrossStoreRouteError) Error() string {
	source := routeStoreLabel(e.StoreRef)
	reachable := routeStoreLabel(e.ReachableStoreRef)
	return fmt.Sprintf(
		"gc sling: refusing cross-store route: bead %s lives in %s but target %q reads %s; "+
			"re-file the bead in %s (or pick a target reachable from %s). "+
			"Cross-store routes silently wedge pools — see tr-6s7yx",
		e.BeadID, source, e.Target, reachable, reachable, source)
}

func routeStoreLabel(storeRef string) string {
	if strings.TrimSpace(storeRef) == "" {
		return "<unclassified store>"
	}
	return storeRef
}

// ProbeBeadInStore checks if a bead exists in the given store and surfaces
// non-not-found lookup errors.
func ProbeBeadInStore(store BeadQuerier, id string) (bool, error) {
	return probeBeadInQuerier(store, id)
}

func probeBeadInQuerier(querier BeadQuerier, id string) (bool, error) {
	if absentQuerier(querier) {
		return false, fmt.Errorf("store unavailable")
	}
	_, err := querier.Get(id)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, beads.ErrNotFound) {
		return false, nil
	}
	return false, err
}

// LooksLikeBeadID reports whether a string loosely resembles a bead ID.
//
// Deprecated: use BeadIDParts for the stricter routing heuristic.
func LooksLikeBeadID(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if strings.ContainsAny(s, " \t\n/\\") {
		return false
	}
	for _, c := range s {
		if c >= '0' && c <= '9' {
			return true
		}
	}
	return false
}

// BeadIDParts trims surrounding whitespace and parses a bead-like string into
// prefix and base suffix, ignoring any hierarchical ".child" suffix. It
// validates the structured bead-ID shape used by the CLI's stricter routing
// heuristic.
func BeadIDParts(s string) (prefix, baseSuffix string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, " \t\n") {
		return "", "", false
	}
	i := strings.Index(s, "-")
	if i <= 0 || i == len(s)-1 || strings.Count(s, "-") != 1 {
		return "", "", false
	}
	prefix = s[:i]
	for idx, c := range prefix {
		if idx == 0 {
			if ('A' > c || c > 'Z') && ('a' > c || c > 'z') {
				return "", "", false
			}
			continue
		}
		if ('0' > c || c > '9') && ('a' > c || c > 'z') && ('A' > c || c > 'Z') {
			return "", "", false
		}
	}
	suffix := s[i+1:]
	baseSuffix = suffix
	if dot := strings.IndexByte(suffix, '.'); dot > 0 {
		baseSuffix = suffix[:dot]
	}
	if baseSuffix == "" {
		return "", "", false
	}
	for _, c := range baseSuffix {
		if ('0' > c || c > '9') && ('a' > c || c > 'z') && ('A' > c || c > 'Z') {
			return "", "", false
		}
	}
	return prefix, baseSuffix, true
}

// MissingBeadError reports that a requested bead reference did not resolve in
// the target store.
type MissingBeadError struct {
	BeadID   string
	StoreRef string
}

// Error returns the missing-bead diagnostic.
func (e *MissingBeadError) Error() string {
	return fmt.Sprintf("bead %q not found in store %s", e.BeadID, e.StoreRef)
}

// BeadLookupError reports an operational failure while checking whether a bead
// exists in the target store.
type BeadLookupError struct {
	BeadID   string
	StoreRef string
	Err      error
}

// Error returns the lookup-failure diagnostic.
func (e *BeadLookupError) Error() string {
	return fmt.Sprintf("getting bead %q from store %s: %v", e.BeadID, e.StoreRef, e.Err)
}

// Unwrap returns the underlying lookup failure.
func (e *BeadLookupError) Unwrap() error {
	return e.Err
}

func normalizeSlingQuery(query string) string {
	return strings.Join(strings.Fields(query), " ")
}

// IsCustomSlingQuery reports whether the agent has a user-defined sling_query
// whose behavior differs from the built-in metadata-stamping default. Explicit
// pins of the documented default command retain default routing semantics;
// bd-based queries with extra side effects still count as custom.
func IsCustomSlingQuery(a config.Agent) bool {
	q := strings.TrimSpace(a.SlingQuery)
	if q == "" {
		return false
	}
	return normalizeSlingQuery(q) != normalizeSlingQuery(a.DefaultSlingQuery())
}

// BeadPriorityOverride reads the priority from an existing bead for use
// as a priority override when creating child beads.
func BeadPriorityOverride(store BeadQuerier, beadID string) *int {
	if absentQuerier(store) || beadID == "" {
		return nil
	}
	bead, err := store.Get(beadID)
	if err != nil {
		return nil
	}
	return ClonePriorityPtr(bead.Priority)
}

// ClonePriorityPtr returns a copy of an *int, or nil if nil.
func ClonePriorityPtr(v *int) *int {
	if v == nil {
		return nil
	}
	cloned := *v
	return &cloned
}

// BeadMetadataTarget walks the bead's parent chain looking for a "target"
// metadata value (used for branch targeting).
func BeadMetadataTarget(store BeadQuerier, beadID string) string {
	if absentQuerier(store) || beadID == "" {
		return ""
	}

	seen := make(map[string]struct{}, 8)
	rootID := beadID
	for beadID != "" {
		if _, ok := seen[beadID]; ok {
			return ""
		}
		seen[beadID] = struct{}{}

		b, err := store.Get(beadID)
		if err != nil {
			return ""
		}
		if target := strings.TrimSpace(b.Metadata["target"]); target != "" {
			if beadID == rootID || b.Type == "convoy" {
				return target
			}
		}
		beadID = strings.TrimSpace(b.ParentID)
	}
	return ""
}

// SlingFormulaSearchPaths returns the formula search paths for the current
// sling context.
//
// FormulaLayers.SearchPaths is keyed by rig NAME, but agent.Dir may be
// either a rig name OR a filesystem path (the docs/examples allow both).
// Resolve to the rig name first so pack-imported formula layers (under
// fl.Rigs[<name>]) are reachable when an agent is configured with a path
// instead of a name. Without this resolution the lookup silently falls
// back to fl.City and pack-imported formulas appear "not found in search
// paths" — `gc formula list` would still find them by scanning every
// configured search path (city + every rig), so the lookup-versus-list
// asymmetry is the surface symptom. See gastownhall/gascity#1801.
func SlingFormulaSearchPaths(deps SlingDeps, a config.Agent) []string {
	if deps.Cfg == nil {
		return nil
	}
	rigName := rigNameForAgent(deps.Cfg, a)
	return deps.Cfg.FormulaLayers.SearchPaths(rigName)
}

// rigNameForAgent returns the rig name for an agent. Handles both
// configuration shapes:
//   - a.Dir is a rig name (`dir = "gascity"`) — return as-is after a
//     defensive existence check against cfg.Rigs.
//   - a.Dir is a filesystem path (`dir = "/home/ds/gascity"`) — find the
//     rig whose Path matches (after symlink resolution + normalization)
//     and return its Name.
//
// Returns "" when the agent is city-scoped (a.Dir empty) or no rig
// matches; SearchPaths handles "" by returning city-level layers.
func rigNameForAgent(cfg *config.City, a config.Agent) string {
	dir := strings.TrimSpace(a.Dir)
	if dir == "" {
		return ""
	}
	for _, r := range cfg.Rigs {
		if r.Name == dir {
			return r.Name
		}
	}
	for _, r := range cfg.Rigs {
		if strings.TrimSpace(r.Path) == "" {
			continue
		}
		// Use SamePath so paths that differ only by trailing slashes,
		// symlink resolution (/tmp vs /private/tmp on macOS), or other
		// normalization quirks still match. Strict string equality
		// would re-introduce the #1801 fall-through under those
		// conditions.
		if pathutil.SamePath(r.Path, dir) {
			return r.Name
		}
	}
	return ""
}

// SlingFormulaUsesBaseBranch reports whether the formula conventionally
// uses a base_branch variable.
func SlingFormulaUsesBaseBranch(formulaName string) bool {
	return strings.HasPrefix(formulaName, "mol-polecat-") || formulaName == "mol-scoped-work"
}

// SlingFormulaUsesTargetBranch reports whether the formula conventionally
// uses a target_branch variable.
func SlingFormulaUsesTargetBranch(formulaName string) bool {
	return formulaName == "mol-refinery-patrol"
}

// checkSlingBaseBranch refuses a formula sling whose base_branch names no ref
// in the repository the work will be built in. The molecule's workspace step
// would otherwise fail on it after the bead was already routed and its
// molecule created. The check reads local refs only (no fetch) and passes
// whenever the resolver cannot decide, so it refuses only on proof.
func checkSlingBaseBranch(formulaName, beadID string, opts SlingOpts, deps SlingDeps, a config.Agent) error {
	if deps.Branches == nil {
		return nil
	}
	ref := BuildSlingFormulaVars(formulaName, beadID, opts.Vars, a, deps)["base_branch"]
	if ref == "" {
		return nil
	}
	repoDir := SlingFormulaRepoDir(beadID, deps, a)
	if deps.Branches.BaseRefMissing(repoDir, ref) {
		// Name the repository by its base name only: the API echoes this error
		// to clients, and an absolute path is host detail they should not see.
		return fmt.Errorf("base_branch %q resolves to no ref (neither origin/%s nor %s) in the build repository %q; fetch it or correct base_branch, do not retry unchanged", ref, ref, ref, filepath.Base(repoDir))
	}
	return nil
}

// SlingFormulaRepoDir returns the best repo directory for formula variable
// resolution.
func SlingFormulaRepoDir(beadID string, deps SlingDeps, a config.Agent) string {
	if deps.Cfg != nil {
		if dir := RigDirForBead(deps.Cfg, beadID); dir != "" {
			return resolveScopeRoot(deps.CityPath, dir)
		}
		if dir := RigDirForAgent(deps.Cfg, a); dir != "" {
			return resolveScopeRoot(deps.CityPath, dir)
		}
	}
	return resolveScopeRoot(deps.CityPath, deps.CityPath)
}

func resolveScopeRoot(cityPath, storePath string) string {
	scopeRoot := strings.TrimSpace(storePath)
	if scopeRoot == "" {
		scopeRoot = cityPath
	}
	if !filepath.IsAbs(scopeRoot) {
		scopeRoot = filepath.Join(cityPath, scopeRoot)
	}
	return filepath.Clean(scopeRoot)
}

// SlingFormulaTargetBranch resolves the target branch for formula variables.
// Resolution order:
//  1. metadata.target on the work bead (per-bead override)
//  2. DefaultBranch recorded on the bead's rig in city.toml (set by gc rig add)
//  3. DefaultBranch recorded on the agent's rig in city.toml
//  4. Live probe via deps.Branches.DefaultBranch (git symbolic-ref origin/HEAD)
func SlingFormulaTargetBranch(beadID string, deps SlingDeps, a config.Agent) string {
	if target := BeadMetadataTarget(deps.Store, beadID); target != "" {
		return target
	}
	if branch := rigStoredDefaultBranch(deps.Cfg, beadID, a); branch != "" {
		return branch
	}
	if deps.Branches != nil {
		return deps.Branches.DefaultBranch(SlingFormulaRepoDir(beadID, deps, a))
	}
	return ""
}

// SlingMergeStrategy resolves the merge strategy to stamp on a routed bead.
// Resolution order:
//  1. the explicit --merge value the caller passed
//  2. DefaultMergeStrategy recorded on the bead's rig in city.toml
//  3. DefaultMergeStrategy recorded on the agent's rig in city.toml
//
// An empty result means nothing is stamped and consumers keep applying their
// own implicit default. Rigs that deliver work through a pull request set
// default_merge_strategy = "mr" so a bare `gc sling` records the shape the rig
// actually uses instead of the one its consumers assume.
func SlingMergeStrategy(explicit, beadID string, deps SlingDeps, a config.Agent) string {
	if explicit := strings.TrimSpace(explicit); explicit != "" {
		return explicit
	}
	return rigStoredValue(deps.Cfg, beadID, a, (*config.Rig).EffectiveDefaultMergeStrategy)
}

// rigStoredDefaultBranch returns the DefaultBranch recorded on the rig the
// bead/agent belongs to, or empty string if no match has a stored value.
func rigStoredDefaultBranch(cfg *config.City, beadID string, a config.Agent) string {
	return rigStoredValue(cfg, beadID, a, (*config.Rig).EffectiveDefaultBranch)
}

// rigStoredValue returns pick applied to the rig the bead/agent belongs to, or
// empty string if no match yields a value. Bead lookup wins over agent lookup
// so cross-rig sling targets still pick the right rig.
func rigStoredValue(cfg *config.City, beadID string, a config.Agent, pick func(*config.Rig) string) string {
	if cfg == nil {
		return ""
	}
	if beadID != "" {
		if bp := BeadPrefixForCity(cfg, beadID); bp != "" && !IsHQPrefix(cfg, bp) {
			if rig, ok := FindRigByPrefix(cfg, bp); ok {
				if value := pick(&rig); value != "" {
					return value
				}
			}
		}
	}
	if rigName := rigNameForAgent(cfg, a); rigName != "" {
		for i := range cfg.Rigs {
			if cfg.Rigs[i].Name == rigName {
				if value := pick(&cfg.Rigs[i]); value != "" {
					return value
				}
			}
		}
	}
	return ""
}

// BuildSlingFormulaVars builds the variable map for formula instantiation.
// Precedence (highest wins): explicit --var > rig.formula_vars > routing-injected
// defaults (issue/rig_name/base_branch/...) > formula-level [vars.*].default.
func BuildSlingFormulaVars(formulaName, beadID string, userVars []string, a config.Agent, deps SlingDeps) map[string]string {
	return buildSlingFormulaVars(formulaName, beadID, userVars, a, deps, true)
}

func buildGraphV2SlingFormulaVars(formulaName, beadID string, userVars []string, a config.Agent, deps SlingDeps) map[string]string {
	return buildSlingFormulaVars(formulaName, beadID, userVars, a, deps, false)
}

func buildSlingFormulaVars(formulaName, beadID string, userVars []string, a config.Agent, deps SlingDeps, includeIssue bool) map[string]string {
	vars := make(map[string]string, len(userVars)+6)
	for _, v := range userVars {
		key, value, ok := strings.Cut(v, "=")
		if ok && key != "" {
			vars[key] = value
		}
	}
	mergeRigFormulaVars(vars, deps.Cfg, a)
	addVar := func(key, value string) {
		if value == "" {
			return
		}
		if _, explicit := vars[key]; explicit {
			return
		}
		vars[key] = value
	}
	addRoutingVar := func(key, value string) {
		if _, explicit := vars[key]; explicit {
			return
		}
		vars[key] = value
	}

	if includeIssue && beadID != "" {
		addVar("issue", beadID)
	}
	addRoutingVar("rig_name", a.Dir)
	addRoutingVar("binding_name", a.BindingName)
	addRoutingVar("binding_prefix", a.BindingPrefix())

	autoBranch := SlingFormulaTargetBranch(beadID, deps, a)
	if SlingFormulaUsesBaseBranch(formulaName) {
		addVar("base_branch", autoBranch)
	}
	if SlingFormulaUsesTargetBranch(formulaName) {
		addVar("target_branch", autoBranch)
	}

	return vars
}

// mergeRigFormulaVars folds rig-scoped formula_vars defaults into vars.
// Explicit --var entries already in vars are preserved. The lookup uses
// rigNameForAgent so agents whose Dir is a filesystem path still resolve
// to the correct rig.
func mergeRigFormulaVars(vars map[string]string, cfg *config.City, a config.Agent) {
	if cfg == nil {
		return
	}
	rigName := rigNameForAgent(cfg, a)
	if rigName == "" {
		return
	}
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name != rigName {
			continue
		}
		for k, v := range cfg.Rigs[i].FormulaVars {
			if _, explicit := vars[k]; explicit {
				continue
			}
			vars[k] = v
		}
		return
	}
}

// ResolveSlingEnv returns extra env vars for the sling command.
//
// Two env vars are projected:
//   - GC_SLING_TARGET: the concrete session name, for single-session
//     agents only (pool/polecat agents resolve their session name per
//     claim and do not need this).
//   - GC_ARTIFACT_DIR: a molecule-scoped artifact directory rooted under
//     <cityPath>/.gc/molecules/<rootID>/artifacts/<beadID>/. Set only when
//     the bead carries gc.root_bead_id metadata, so that ralph-loop and
//     other stateful steps survive worker (polecat) teardown and
//     re-sling.
//
// Callers that already have the bead fetched should prefer
// ResolveSlingEnvForBead to avoid a redundant store lookup.
func ResolveSlingEnv(a config.Agent, deps SlingDeps, beadID string) map[string]string {
	var bead beads.Bead
	if deps.Store != (beads.WorkStore{}) && strings.TrimSpace(beadID) != "" {
		if got, err := deps.Store.Get(beadID); err == nil {
			bead = got
		}
	}
	return ResolveSlingEnvForBead(a, deps, bead)
}

// ResolveSlingEnvForBead is the bead-already-fetched variant of
// ResolveSlingEnv. A zero-value bead disables molecule artifact
// resolution; callers without the bead should use ResolveSlingEnv.
func ResolveSlingEnvForBead(a config.Agent, deps SlingDeps, bead beads.Bead) map[string]string {
	env := map[string]string{}

	if !agentutil.IsMultiSessionAgent(&a) {
		var sessionTemplate string
		if deps.Cfg != nil {
			sessionTemplate = deps.Cfg.Workspace.SessionTemplate
		}
		sn := agentutil.LookupSessionName(deps.Sessions, deps.CityName, a.QualifiedName(), sessionTemplate)
		env["GC_SLING_TARGET"] = sn
	}

	if dir := resolveMoleculeArtifactDir(deps, bead); dir != "" {
		env["GC_ARTIFACT_DIR"] = dir
	}

	// Preserve nil-vs-empty contract for callers that forward env to
	// exec.Command — TestDoSlingEnvPassthrough asserts pool agents with
	// no molecule context receive nil env so the subprocess inherits the
	// parent environment unmodified.
	if len(env) == 0 {
		return nil
	}
	return env
}

// resolveMoleculeArtifactDir returns the per-bead molecule artifact
// directory when the bead is a molecule member, or the empty string
// otherwise. The directory is created eagerly so pack scripts can write
// to it immediately after dispatch.
//
// Best-effort: any failure (empty bead, no molecule context, mkdir error)
// yields "" and the env var is omitted. Pack scripts that rely on
// GC_ARTIFACT_DIR must handle its absence gracefully (typically by
// falling back to worktree-local storage).
func resolveMoleculeArtifactDir(deps SlingDeps, bead beads.Bead) string {
	if strings.TrimSpace(bead.ID) == "" || strings.TrimSpace(deps.CityPath) == "" {
		return ""
	}
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" {
		return ""
	}
	dir, err := molecule.EnsureArtifactDir(fsys.OSFS{}, deps.CityPath, rootID, bead.ID)
	if err != nil {
		return ""
	}
	return dir
}

// TargetType returns a human-readable label for the agent type.
func TargetType(a *config.Agent) string {
	if a == nil {
		return "unknown"
	}
	if a.SupportsInstanceExpansion() {
		return "pool"
	}
	return "agent"
}

// WorkflowStoreRefForDir maps a store directory to a "city:<name>" or
// "rig:<name>" store ref string.
func WorkflowStoreRefForDir(storeDir, cityPath, cityName string, cfg *config.City) string {
	if strings.TrimSpace(storeDir) == "" || strings.TrimSpace(cityPath) == "" {
		return ""
	}
	storeDir = pathutil.NormalizePathForCompare(storeDir)
	cityPath = pathutil.NormalizePathForCompare(cityPath)
	if storeDir == cityPath {
		cityName = strings.TrimSpace(cityName)
		if cityName == "" {
			cityName = "city"
		}
		return "city:" + cityName
	}
	if cfg == nil {
		return ""
	}
	for _, rig := range cfg.Rigs {
		rigPath := rig.Path
		if !filepath.IsAbs(rigPath) {
			rigPath = filepath.Join(cityPath, rigPath)
		}
		if pathutil.SamePath(rigPath, storeDir) {
			return "rig:" + rig.Name
		}
	}
	return ""
}

// IsGraphWorkflowAttachment checks whether a bead is a graph.v2 workflow root.
func IsGraphWorkflowAttachment(store BeadQuerier, rootID string) bool {
	if absentQuerier(store) || rootID == "" {
		return false
	}
	b, err := store.Get(rootID)
	if err != nil {
		return false
	}
	return b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow && b.Metadata[beadmeta.FormulaContractMetadataKey] == beadmeta.FormulaContractGraphV2
}

// InstantiateSlingFormula compiles and instantiates a formula, applying
// graph routing if the formula is a graph.v2 workflow.
func InstantiateSlingFormula(ctx context.Context, formulaName string, searchPaths []string, opts molecule.Options, sourceBeadID, scopeKind, scopeRef string, a config.Agent, deps SlingDeps, forceGraphV2Replace ...bool) (*molecule.Result, error) {
	SlingTracef("instantiate start formula=%s source=%s agent=%s parent=%s", formulaName, sourceBeadID, a.QualifiedName(), opts.ParentID)
	compileStart := time.Now()
	recipe, err := formula.CompileWithoutRuntimeVarValidation(ctx, formulaName, searchPaths, opts.Vars)
	if err != nil {
		SlingTracef("instantiate compile-error formula=%s dur=%s err=%v", formulaName, time.Since(compileStart), err)
		return nil, err
	}
	SlingTracef("instantiate compiled formula=%s dur=%s steps=%d", formulaName, time.Since(compileStart), len(recipe.Steps))
	return InstantiateCompiledSlingFormula(ctx, recipe, formulaName, opts, sourceBeadID, scopeKind, scopeRef, a, deps, forceGraphV2Replace...)
}

// InstantiateCompiledSlingFormula materializes an already-compiled formula
// recipe, applying graph routing when the recipe is a graph.v2 workflow. It is
// the single instantiation chokepoint for every sling launch shape: the caller
// compiles the recipe exactly once (compile-once, S14 I11/I12) and hands the
// same *formula.Recipe here, so the recipe that decides isGraph is the recipe
// that is validated and instantiated.
//
// The at-most-one-live-root-per-RootKey invariant (I1) is enforced by a
// cross-process sourceworkflow file lock on the RootKey — replacing the former
// process-local striped mutex that two processes (CLI + API) could each pass,
// which was the #1053 duplicate-molecule window. The RootKey lock nests inside
// any source-bead lock the caller already holds, preserving the fixed
// source→root acquisition order (I5); the keys never collide, so nesting is
// deadlock-free.
func InstantiateCompiledSlingFormula(ctx context.Context, recipe *formula.Recipe, formulaName string, opts molecule.Options, sourceBeadID, scopeKind, scopeRef string, a config.Agent, deps SlingDeps, forceGraphV2Replace ...bool) (*molecule.Result, error) {
	if opts.PriorityOverride == nil && sourceBeadID != "" {
		opts.PriorityOverride = BeadPriorityOverride(deps.Store, sourceBeadID)
	}
	if err := molecule.ValidateRecipeRuntimeVars(recipe, opts); err != nil {
		SlingTracef("instantiate validate-error formula=%s err=%v", formulaName, err)
		return nil, err
	}
	graphWorkflow := graphroute.IsCompiledGraphWorkflow(recipe)
	rootKey := ""
	if graphWorkflow {
		stampGraphV2RootMetadata(recipe, formulaName, opts.Vars, scopeKind, scopeRef)
		if err := stampGraphV2InputExclusions(recipe, opts.Vars, deps); err != nil {
			SlingTracef("instantiate exclusion-stamp-error formula=%s err=%v", formulaName, err)
			return nil, err
		}
		sourceBeadID = ""
		rootKey = strings.TrimSpace(recipe.Steps[0].Metadata[beadmeta.Graphv2RootKeyMetadataKey])
	}

	materialize := func() (*molecule.Result, error) {
		return materializeCompiledSlingFormula(ctx, recipe, formulaName, opts, sourceBeadID, scopeKind, scopeRef, graphWorkflow, a, deps, forceGraphV2Replace...)
	}
	if !graphWorkflow || rootKey == "" {
		return materialize()
	}
	var result *molecule.Result
	err := sourceworkflow.WithLock(ctx, deps.CityPath, sourceWorkflowLockScope(deps), rootKey, func() error {
		var innerErr error
		result, innerErr = materialize()
		return innerErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// materializeCompiledSlingFormula performs the routing, dedupe lookup, and
// instantiation for a compiled recipe. For graph workflows the caller invokes
// it under the RootKey file lock so the live-root lookup and creation are
// atomic across processes.
func materializeCompiledSlingFormula(ctx context.Context, recipe *formula.Recipe, formulaName string, opts molecule.Options, sourceBeadID, scopeKind, scopeRef string, graphWorkflow bool, a config.Agent, deps SlingDeps, forceGraphV2Replace ...bool) (*molecule.Result, error) {
	graphStore := deps.GraphStore
	// Session targets resolve in the city's sessions store: the graph store at
	// a rig scope is the rig's store, which holds no session beads.
	if err := graphroute.ApplyGraphRouting(recipe, &a, agentutil.RoutedToIdentity(&a), opts.Vars, sourceBeadID, scopeKind, scopeRef, deps.StoreRef, deps.Sessions, deps.CityName, deps.Cfg, deps.graphrouteDeps()); err != nil {
		SlingTracef("instantiate decorate-error formula=%s err=%v", formulaName, err)
		return nil, err
	}
	privatizeAttachedRootOnlyWisp(recipe, sourceBeadID, deps.StoreRef)
	var replacedRootID string
	if graphWorkflow {
		if err := closeFailedGraphV2Roots(graphStore, recipe); err != nil {
			return nil, err
		}
		if existing, err := existingGraphV2Root(graphStore, recipe); err != nil {
			return nil, err
		} else if existing != nil {
			if len(forceGraphV2Replace) > 0 && forceGraphV2Replace[0] {
				replacedRootID = existing.RootID
			} else {
				SlingTracef("instantiate graphv2 idempotent formula=%s root=%s", formulaName, existing.RootID)
				return existing, nil
			}
		}
	}
	instantiateStart := time.Now()
	var replacedSnapshots []sourceworkflow.WorkflowBeadSnapshot
	if replacedRootID != "" {
		var err error
		replacedSnapshots, err = closeReplacedGraphV2Root(graphStore, replacedRootID)
		if err != nil {
			return nil, err
		}
	}
	result, err := molecule.Instantiate(ctx, deps.moleculeTargetFor(recipe), recipe, opts)
	if err != nil {
		SlingTracef("instantiate molecule-error formula=%s dur=%s err=%v", formulaName, time.Since(instantiateStart), err)
		if len(replacedSnapshots) > 0 {
			var rollbackErr error
			if cleanupErr := closeFailedGraphV2Roots(graphStore, recipe); cleanupErr != nil {
				rollbackErr = errors.Join(rollbackErr, cleanupErr)
			}
			if restoreErr := sourceworkflow.RestoreWorkflowBeads(beads.GraphMolecule(graphStore), replacedSnapshots); restoreErr != nil {
				rollbackErr = errors.Join(rollbackErr, fmt.Errorf("restore replaced formulas v2 root %s: %w", replacedRootID, restoreErr))
			}
			if rollbackErr != nil {
				return nil, errors.Join(err, rollbackErr)
			}
		} else if graphWorkflow {
			if cleanupErr := closeFailedGraphV2Roots(graphStore, recipe); cleanupErr != nil {
				return nil, errors.Join(err, cleanupErr)
			}
		}
		return nil, err
	}
	SlingTracef("instantiate done formula=%s dur=%s root=%s created=%d graph=%t", formulaName, time.Since(instantiateStart), result.RootID, result.Created, result.GraphWorkflow)
	if graphWorkflow {
		emitCurrentExecutionFacts(deps, graphStore, result.RootID, a.QualifiedName(), formulaName)
	}
	return result, nil
}

func emitCurrentExecutionFacts(deps SlingDeps, graphStore beads.GraphStore, rootID, actor, formulaName string) {
	workStore := deps.Store
	if deps.ExecutionWorkStore != nil {
		workStore = beads.WorkStore{Store: deps.ExecutionWorkStore}
	}
	if err := executionevent.EmitCurrent(deps.Events, graphStore, workStore, rootID, actor); err != nil {
		depsTracef(deps, "execution snapshot projection failed formula=%s root=%s err=%v", formulaName, rootID, err)
	}
}

func closeReplacedGraphV2Root(store beads.GraphStore, rootID string) ([]sourceworkflow.WorkflowBeadSnapshot, error) {
	storeMolecule := beads.GraphMolecule(store)
	root, err := store.Get(rootID)
	if err != nil {
		return nil, fmt.Errorf("loading replaced formulas v2 root %s: %w", rootID, err)
	}
	if root.Status == "closed" {
		return nil, nil
	}
	snapshots, err := sourceworkflow.SnapshotOpenWorkflowBeads(storeMolecule, rootID)
	if err != nil {
		return nil, fmt.Errorf("snapshot replaced formulas v2 root %s: %w", rootID, err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtree(storeMolecule, rootID); err != nil {
		restoreErr := sourceworkflow.RestoreWorkflowBeads(storeMolecule, snapshots)
		return nil, errors.Join(
			fmt.Errorf("closing replaced formulas v2 subtree %s: %w", rootID, err),
			restoreErr,
		)
	}
	if err := store.SetMetadata(rootID, beadmeta.FailureReasonMetadataKey, "graphv2_force_replaced"); err != nil {
		if restoreErr := sourceworkflow.RestoreWorkflowBeads(storeMolecule, snapshots); restoreErr != nil {
			return nil, errors.Join(fmt.Errorf("marking replaced formulas v2 root %s: %w", rootID, err), restoreErr)
		}
		return nil, fmt.Errorf("marking replaced formulas v2 root %s: %w", rootID, err)
	}
	return snapshots, nil
}

type graphV2ReplacementSnapshot struct {
	rootID    string
	snapshots []sourceworkflow.WorkflowBeadSnapshot
}

func snapshotGraphV2ReplacementRoot(store beads.GraphStore, formulaName string, vars map[string]string, scopeKind, scopeRef string, force bool) (graphV2ReplacementSnapshot, error) {
	storeMolecule := beads.GraphMolecule(store)
	if !force || store == (beads.GraphStore{}) {
		return graphV2ReplacementSnapshot{}, nil
	}
	inputConvoyID := strings.TrimSpace(vars[graphv2.ConvoyIDVar])
	if inputConvoyID == "" {
		return graphV2ReplacementSnapshot{}, nil
	}
	key := graphv2.RootKey(inputConvoyID, formulaName, vars, scopeKind, scopeRef)
	if key == "" {
		return graphV2ReplacementSnapshot{}, nil
	}
	if err := closeFailedGraphV2RootsByKey(storeMolecule, key); err != nil {
		return graphV2ReplacementSnapshot{}, err
	}
	matches, err := sourceworkflow.KeyedRoots(storeMolecule, beadmeta.Graphv2RootKeyMetadataKey, key, beads.WithBothTiers)
	if err != nil {
		return graphV2ReplacementSnapshot{}, fmt.Errorf("looking up formulas v2 root key %s: %w", key, err)
	}
	if len(matches) == 0 {
		return graphV2ReplacementSnapshot{}, nil
	}
	if len(matches) > 1 {
		return graphV2ReplacementSnapshot{}, fmt.Errorf("formulas v2 root key %s has multiple live roots: %s, %s", key, matches[0].ID, matches[1].ID)
	}
	snapshots, err := sourceworkflow.SnapshotOpenWorkflowBeads(storeMolecule, matches[0].ID)
	if err != nil {
		return graphV2ReplacementSnapshot{}, fmt.Errorf("snapshot replaced formulas v2 root %s: %w", matches[0].ID, err)
	}
	if len(snapshots) == 0 {
		return graphV2ReplacementSnapshot{}, nil
	}
	return graphV2ReplacementSnapshot{
		rootID:    matches[0].ID,
		snapshots: snapshots,
	}, nil
}

func rollbackGraphV2ReplacementLaunch(store beads.GraphStore, replacementRootID string, snapshot graphV2ReplacementSnapshot) error {
	storeMolecule := beads.GraphMolecule(store)
	if store == (beads.GraphStore{}) || snapshot.rootID == "" || len(snapshot.snapshots) == 0 {
		return nil
	}
	var rollbackErr error
	replacementRootID = strings.TrimSpace(replacementRootID)
	if replacementRootID != "" && replacementRootID != snapshot.rootID {
		if _, err := sourceworkflow.CloseWorkflowSubtree(storeMolecule, replacementRootID); err != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("close replacement formulas v2 root %s: %w", replacementRootID, err))
		}
	}
	if err := sourceworkflow.RestoreWorkflowBeads(storeMolecule, snapshot.snapshots); err != nil {
		rollbackErr = errors.Join(rollbackErr, fmt.Errorf("restore replaced formulas v2 root %s: %w", snapshot.rootID, err))
	}
	return rollbackErr
}

func closeFailedGraphV2Roots(store beads.GraphStore, recipe *formula.Recipe) error {
	if store == (beads.GraphStore{}) || recipe == nil || len(recipe.Steps) == 0 {
		return nil
	}
	key := strings.TrimSpace(recipe.Steps[0].Metadata[beadmeta.Graphv2RootKeyMetadataKey])
	if key == "" {
		return nil
	}
	return closeFailedGraphV2RootsByKey(beads.GraphMolecule(store), key)
}

func closeFailedGraphV2RootsByKey(store beads.MoleculeTarget, key string) error {
	matches, err := sourceworkflow.KeyedRoots(store, beadmeta.Graphv2RootKeyMetadataKey, key, beads.WithBothTiers)
	if err != nil {
		return fmt.Errorf("looking up failed formulas v2 roots for key %s: %w", key, err)
	}
	for _, root := range matches {
		if root.Status == "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" {
			continue
		}
		if _, err := sourceworkflow.CloseWorkflowSubtree(store, root.ID); err != nil {
			return fmt.Errorf("closing failed formulas v2 root %s: %w", root.ID, err)
		}
	}
	return nil
}

// stampGraphV2InputExclusions unions the input's claimant exclusions — the
// input convoy bead's own gc.exclude_claimants and every tracked member's —
// with the recipe root's authored value onto the root step, before any bead is
// created. Without this, a graph workflow drops the restriction an input bead
// or convoy carried: nothing on the materialization path copied the key, so an
// excluded identity could claim a step it could not claim on the input.
//
// The read is the drain's membership read (convoy.MembersIn), whose member
// resolution collapses both a dangling tracks edge and an undecodable member
// into an unresolved placeholder. A placeholder is therefore re-read directly:
// a member that no longer exists (ErrNotFound) contributes nothing, while one
// whose stored exclusion cannot be decoded (ErrMetadataParse) fails the sling
// before any bead is created — a malformed exclusion must not silently narrow
// into nothing. A convoy read failure also fails the sling; it never silently
// stamps nothing.
func stampGraphV2InputExclusions(recipe *formula.Recipe, vars map[string]string, deps SlingDeps) error {
	if recipe == nil || len(recipe.Steps) == 0 {
		return nil
	}
	inputConvoyID := strings.TrimSpace(vars[graphv2.ConvoyIDVar])
	if inputConvoyID == "" || deps.Store == (beads.WorkStore{}) {
		return nil
	}
	values := []string{recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey]}
	convoyBead, err := deps.Store.Get(inputConvoyID)
	if err != nil {
		return fmt.Errorf("reading input convoy %s for claimant exclusions: %w", inputConvoyID, err)
	}
	values = append(values, convoyBead.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: deps.Store}, inputConvoyID, false)
	if err != nil {
		return fmt.Errorf("listing members of input convoy %s for claimant exclusions: %w", inputConvoyID, err)
	}
	for _, member := range members {
		if value := member.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; value != "" {
			values = append(values, value)
			continue
		}
		if !convoycore.IsUnresolvedTrackedItem(member) {
			continue
		}
		fresh, err := deps.Store.Get(member.ID)
		switch {
		case err == nil:
			values = append(values, fresh.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
		case errors.Is(err, beads.ErrNotFound):
			// A dangling tracks edge: drain expansion already rejects
			// unresolved members, and an absent bead excludes nobody.
		default:
			return fmt.Errorf("reading tracked member %s of input convoy %s for claimant exclusions: %w", member.ID, inputConvoyID, err)
		}
	}
	unioned := beadmeta.UnionExcludedClaimants(values...)
	if unioned == "" {
		return nil
	}
	root := &recipe.Steps[0]
	if root.Metadata == nil {
		root.Metadata = make(map[string]string, 1)
	}
	root.Metadata[beadmeta.ExcludeClaimantsMetadataKey] = unioned
	return nil
}

func stampGraphV2RootMetadata(recipe *formula.Recipe, formulaName string, vars map[string]string, scopeKind, scopeRef string) {
	if recipe == nil || len(recipe.Steps) == 0 {
		return
	}
	inputConvoyID := strings.TrimSpace(vars[graphv2.ConvoyIDVar])
	if inputConvoyID == "" {
		return
	}
	root := &recipe.Steps[0]
	if root.Metadata == nil {
		root.Metadata = make(map[string]string)
	}
	root.Metadata[beadmeta.InputConvoyIDMetadataKey] = inputConvoyID
	root.Metadata[beadmeta.Graphv2RootKeyMetadataKey] = graphv2.RootKey(inputConvoyID, formulaName, vars, scopeKind, scopeRef)
	runtimeVars := graphv2.RuntimeVarsMetadata(vars)
	if runtimeVars == "" {
		return
	}
	root.Metadata[graphv2.RuntimeVarsMetadataKey] = runtimeVars
	for i := range recipe.Steps {
		if recipe.Steps[i].Metadata[beadmeta.KindMetadataKey] != beadmeta.KindDrain {
			continue
		}
		if recipe.Steps[i].Metadata == nil {
			recipe.Steps[i].Metadata = make(map[string]string)
		}
		recipe.Steps[i].Metadata[graphv2.RuntimeVarsMetadataKey] = runtimeVars
	}
}

func existingGraphV2Root(store beads.GraphStore, recipe *formula.Recipe) (*molecule.Result, error) {
	if store == (beads.GraphStore{}) || recipe == nil || len(recipe.Steps) == 0 {
		return nil, nil
	}
	key := strings.TrimSpace(recipe.Steps[0].Metadata[beadmeta.Graphv2RootKeyMetadataKey])
	if key == "" {
		return nil, nil
	}
	matches, err := sourceworkflow.KeyedRoots(beads.GraphMolecule(store), beadmeta.Graphv2RootKeyMetadataKey, key, beads.WithBothTiers)
	if err != nil {
		return nil, fmt.Errorf("looking up formulas v2 root key %s: %w", key, err)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("formulas v2 root key %s has multiple live roots: %s, %s", key, matches[0].ID, matches[1].ID)
	}
	return &molecule.Result{
		RootID:        matches[0].ID,
		GraphWorkflow: true,
		IDMapping:     map[string]string{recipe.RootStep().ID: matches[0].ID},
	}, nil
}

// privatizeAttachedRootOnlyWisp keeps an attached root-only wisp out of
// Ready(): the source bead it is attached to is the routed, claimable unit, so
// the root is typed as a molecule container instead of an executable task.
//
// The root KEEPS its gc.kind=wisp marker. It is still a wisp — graph class,
// poured through the graph store — and the marker is what classifies it so.
// Stripping it (as this did before) turned the root into a work-class
// molecule: on a city that relocates the graph class that is a work row in
// the binding, invisible to work readers and refused by the containment
// checks, and on any city it hid the wisp from the wisp GC's root scan.
// Readers that treat a gc.kind=wisp bead as executable all exclude the
// molecule type (see beads.IsMoleculeType), so the type alone keeps it private.
//
// It also records the one source the root is attached to
// (gc.source_bead_id, and gc.source_store_ref when the sling knows its
// store). The source's molecule_id is the forward pointer; this is the back
// pointer, which lets the wisp GC's holder guard ask that one source instead
// of scanning every store — and refuse only when that source's own rig is
// suspended, not whenever any rig is.
func privatizeAttachedRootOnlyWisp(recipe *formula.Recipe, sourceBeadID, sourceStoreRef string) {
	sourceBeadID = strings.TrimSpace(sourceBeadID)
	if recipe == nil || !recipe.RootOnly || sourceBeadID == "" || len(recipe.Steps) == 0 {
		return
	}
	root := &recipe.Steps[0]
	if root.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindWisp {
		return
	}
	root.Type = "molecule"
	meta := maps.Clone(root.Metadata)
	meta[beadmeta.SourceBeadIDMetadataKey] = sourceBeadID
	if ref := strings.TrimSpace(sourceStoreRef); ref != "" {
		meta[beadmeta.SourceStoreRefMetadataKey] = ref
	}
	root.Metadata = meta
}

// ShouldPromoteWorkflowLaunchStatus reports whether a bead's status should
// be promoted to in_progress when a workflow launches.
//
// It doubles as the single classifier for "not yet claimed by a worker": the
// periodic wisp GC decides whether a stepless root was ever picked up by asking
// this same question rather than testing its own status literals (see
// steplessRootIsAbandoned in cmd/gc/wisp_gc.go). That shares the STATUS SET,
// not a write path — the GC side reaches roots this function's caller never
// promoted. Of the statuses below only "open" reaches the GC today, since its
// candidate query (openWispGCRootCandidates) asks for exactly open and
// in_progress; widening that query is what would put the rest in play.
func ShouldPromoteWorkflowLaunchStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "open", "ready", "todo", "triage", "backlog":
		return true
	default:
		return false
	}
}

// PromoteWorkflowLaunchBead sets a bead to in_progress if its current status
// is eligible for promotion.
func PromoteWorkflowLaunchBead(store beads.GraphStore, beadID string) error {
	beadID = strings.TrimSpace(beadID)
	if beadID == "" {
		return nil
	}
	bead, err := store.Get(beadID)
	if err != nil {
		return err
	}
	if !ShouldPromoteWorkflowLaunchStatus(bead.Status) {
		return nil
	}
	status := "in_progress"
	return store.Update(beadID, beads.UpdateOpts{Status: &status})
}

// BeadCheckResult holds the result of pre-flight bead state checks.
type BeadCheckResult struct {
	Idempotent bool
	// RouteOnly is set when the target already claims the bead but
	// gc.routed_to names another target: the sling re-stamps the route and
	// must not attach a formula onto the claimed work.
	RouteOnly bool
	Warnings  []string
	// Status is the bead status the check read, empty when the bead could not
	// be read. It is reported alongside the routing verdict, not folded into
	// it: DoSlingBatch skips a child it listed as open whose status here is no
	// longer open (#5927), and single-bead sling ignores it.
	Status string
}

// BeadCheckOptions configures pre-flight bead state checks for a route.
type BeadCheckOptions struct {
	NoConvoy bool
}

// graphWorkflowAttachmentInGraphStore is IsGraphWorkflowAttachment asked of
// the graph store for a root a recipe just poured: a v1 poured root (work
// class) lives in the work store, and missing it there is the right answer
// ("not graph.v2").
func graphWorkflowAttachmentInGraphStore(graphStore beads.GraphStore, rootID string) (graph bool) {
	_ = beads.FederatedRead(func() error {
		graph = IsGraphWorkflowAttachment(graphStore, rootID)
		return nil
	})
	return graph
}
