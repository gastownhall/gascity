package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/execenv"
	gitpkg "github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/sling"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
	"github.com/gastownhall/gascity/internal/storeref"
)

type slingBody struct {
	Rig            string            `json:"rig"`
	Target         string            `json:"target"`
	Bead           string            `json:"bead"`
	Formula        string            `json:"formula"`
	AttachedBeadID string            `json:"attached_bead_id"`
	Title          string            `json:"title"`
	Vars           map[string]string `json:"vars"`
	ScopeKind      string            `json:"scope_kind"`
	ScopeRef       string            `json:"scope_ref"`
	Force          bool              `json:"force"`
	Reassign       bool              `json:"reassign"`
	Merge          string            `json:"merge"`
	NoConvoy       bool              `json:"no_convoy"`
	Owned          bool              `json:"owned"`
	NoFormula      bool              `json:"no_formula"`
}

type slingResponse struct {
	Status         string              `json:"status" enum:"slung,partial" doc:"slung: the sling completed. partial: a convoy sling routed some children and failed others; the request changed state, so do not retry it as a whole. children names each child's outcome, and batch.failed counts the failures."`
	Target         string              `json:"target"`
	Formula        string              `json:"formula,omitempty"`
	Bead           string              `json:"bead,omitempty"`
	WorkflowID     string              `json:"workflow_id,omitempty"`
	RootBeadID     string              `json:"root_bead_id,omitempty"`
	AttachedBeadID string              `json:"attached_bead_id,omitempty"`
	Mode           string              `json:"mode,omitempty"`
	Warnings       []string            `json:"warnings,omitempty"`
	DashboardURL   string              `json:"dashboard_url,omitempty" doc:"Absolute dashboard deep link for the slung work: the run detail view when a graph workflow was launched, otherwise the runs list. Present only when the serving process also hosts the dashboard (the supervisor listener); the standalone controller API omits it."`
	Run            *RunRef             `json:"run,omitempty" doc:"Reference to the launched run resource, present only when a graph workflow was launched (the same run the Location header addresses)."`
	MoleculeID     string              `json:"molecule_id,omitempty" doc:"Root of the formula wisp attached to the bead, when a non-graph (v1) formula was attached. Matches gc sling --json molecule_id."`
	ConvoyID       string              `json:"convoy_id,omitempty" doc:"Auto-convoy tracking the routed bead, when one was created or reused. Matches gc sling --json convoy_id."`
	Batch          *SlingBatchSummary  `json:"batch,omitempty" doc:"Per-child outcome counts, present only when the bead was a convoy whose open children were routed one by one (as gc sling does). Matches gc sling --json batch."`
	Children       []SlingChildOutcome `json:"children,omitempty" doc:"One entry per child of the expanded convoy, in the order gc sling reports them: routed, failed (with the reason) or skipped. Present whenever batch is."`
}

// Sling response statuses (slingResponse.Status).
const (
	// SlingStatusSlung is a sling that completed.
	SlingStatusSlung = "slung"
	// SlingStatusPartial is a convoy sling that routed some children and
	// failed others.
	SlingStatusPartial = "partial"
)

// SlingChildOutcome is the outcome of one child of a convoy sling. It mirrors
// the per-child lines gc sling prints for a convoy.
type SlingChildOutcome struct {
	BeadID     string              `json:"bead_id" doc:"Child bead ID."`
	Outcome    string              `json:"outcome" enum:"routed,failed,skipped" doc:"routed: this sling routed the child (or attached a formula to it). failed: routing it failed; see reason. skipped: already routed to the target, or not open (see status)."`
	Status     string              `json:"status,omitempty" doc:"The child's bead status when it was skipped because it was not open."`
	Reason     string              `json:"reason,omitempty" doc:"Why routing the child failed. Present only for outcome failed."`
	Formula    string              `json:"formula,omitempty" doc:"Formula attached to the child, when one was."`
	WorkflowID string              `json:"workflow_id,omitempty" doc:"Graph workflow launched for the child, when one was."`
	MoleculeID string              `json:"molecule_id,omitempty" doc:"Root of the formula wisp attached to the child, when a non-graph formula was attached."`
	Conflict   *SlingChildConflict `json:"conflict,omitempty" doc:"Set when the child failed because its source bead already has a live workflow."`
}

// SlingChildConflict names the live workflows that refused a convoy child's
// launch: the per-child form of the sling-source-workflow-conflict problem.
type SlingChildConflict struct {
	SourceBeadID        string   `json:"source_bead_id" doc:"Source bead whose live workflow refused the launch."`
	BlockingWorkflowIDs []string `json:"blocking_workflow_ids" doc:"Live workflow roots that refused the launch."`
	Hint                string   `json:"hint" doc:"Command that deletes the blocking workflows. Re-slinging with force launches beside them instead."`
}

// slingChildOutcomes projects the domain's per-child results onto the wire.
// storeRef scopes the cleanup hint of a child refused on a source-workflow
// conflict, as it does for a whole-request conflict.
func slingChildOutcomes(children []sling.SlingChildResult, storeRef string) []SlingChildOutcome {
	if len(children) == 0 {
		return nil
	}
	out := make([]SlingChildOutcome, 0, len(children))
	for _, child := range children {
		outcome := SlingChildOutcome{
			BeadID:     child.BeadID,
			Outcome:    child.Outcome(),
			Status:     child.Status,
			Formula:    child.FormulaName,
			WorkflowID: child.WorkflowID,
			MoleculeID: child.WispRootID,
		}
		if child.Failed {
			outcome.Reason = child.FailReason
		}
		if c := child.Conflict; c != nil {
			outcome.Conflict = &SlingChildConflict{
				SourceBeadID:        c.SourceBeadID,
				BlockingWorkflowIDs: append([]string{}, c.WorkflowIDs...),
				Hint:                sourceWorkflowCleanupHint(c, storeRef),
			}
		}
		out = append(out, outcome)
	}
	return out
}

// SlingBatchSummary counts the outcome of a convoy sling that routed each
// open child separately. Field names match gc sling --json.
type SlingBatchSummary struct {
	ContainerType string `json:"container_type,omitempty" doc:"Container bead type, e.g. convoy."`
	Total         int    `json:"total" doc:"Children tracked by the container."`
	Routed        int    `json:"routed" doc:"Children routed by this sling."`
	Failed        int    `json:"failed" doc:"Children whose routing failed."`
	Skipped       int    `json:"skipped" doc:"Children skipped: already routed, or not open."`
	Idempotent    int    `json:"idempotent" doc:"Children skipped because they were already routed to the target."`
}

var apiSlingStderr = func() io.Writer { return os.Stderr }

// execSling calls the intent-based Sling API directly. The Huma handler
// humaHandleSling performs all validation before calling this.
//
// Return tuple:
//   - resp: the success body (nil when code != "")
//   - status: HTTP status for the success or error case
//   - code: short error code ("" on success)
//   - message: human-readable error message ("" on success)
//   - conflict: populated when code == "conflict"; carries the blocking
//     source_bead_id, workflow IDs, and cleanup hint the caller needs
//     to render a rich 409 Problem Details body. Returning it out-of-band
//     keeps Huma's structured error path available without widening the
//     (*slingResponse, int, string, string) shape every non-conflict
//     caller already consumes.
func (s *Server) execSling(ctx context.Context, body slingBody, _ string) (*slingResponse, int, string, string, *sourceworkflow.ConflictError) {
	cfg := s.state.Config()
	agentCfg, _ := findAgent(cfg, body.Target)

	formulaName := strings.TrimSpace(body.Formula)
	attachedBeadID := strings.TrimSpace(body.AttachedBeadID)
	storeBeadID := slingStoreBeadID(body)

	// Build deps and construct Sling instance.
	st := s.state.Stores()
	store, scope := s.findSlingStore(st, body.Rig, agentCfg, storeBeadID)
	storeRef := s.slingStoreRef(body.Rig, agentCfg, storeBeadID)
	if store == (beads.WorkStore{}) && allowsForceStoreFallback(body, agentCfg) {
		store, scope = s.findSlingStore(st, body.Rig, agentCfg, "")
		storeRef = s.slingStoreRef(body.Rig, agentCfg, "")
	}
	if store == (beads.WorkStore{}) {
		message := fmt.Sprintf("bead prefix store %s is not registered; cannot verify bead %q", storeRef, storeBeadID)
		return nil, http.StatusBadRequest, "missing_bead", message, nil
	}
	// Mirror the CLI's tolerant source-workflow scan: a non-source rig store
	// whose live-root scan fails degrades to an operator-visible warning
	// instead of aborting the sling. Without this sink the domain keeps every
	// non-source scan failure fatal (internal/sling/sling_core.go), so a single
	// schema-skewed rig store would abort every workflow-launching sling that
	// routes through a running city. Dedup per store ref so one degraded rig
	// warns once per request, and collect the ordered messages so they surface
	// to the caller in the response `warnings` field, not only the server log: a
	// running-city sling routes through this handler, so the invoking human or
	// agent sees only the JSON response and would otherwise be blind to the
	// degraded cross-store conflict coverage.
	sourceWorkflowScanWarnings := make(map[string]struct{})
	var sourceWorkflowScanMessages []string
	deps := sling.SlingDeps{
		CityName: s.state.CityName(),
		CityPath: s.state.CityPath(),
		Cfg:      s.state.Config(),
		SP:       s.state.SessionProvider(),
		Store:    store,
		// The graph store at the sling's scope: the relocated graph binding,
		// else the selected work store itself, so the workflow is cooked next
		// to its source bead, the rule `gc sling` applies. The city's graph
		// store on a city that relocates nothing is the city store, which put
		// a rig bead's workflow where the rig's pool workers never look.
		GraphStore: graphAt(st, scope),
		Sessions:   st.Sessions(),
		Events:     s.state.EventProvider(),
		StoreRef:   storeRef,
		SourceWorkflowStores: func() ([]sling.SourceWorkflowStore, error) {
			return s.sourceWorkflowStores(), nil
		},
		SourceWorkflowStoreScanWarning: func(scanStoreRef string, scanErr error) {
			key := strings.TrimSpace(scanStoreRef)
			if _, warned := sourceWorkflowScanWarnings[key]; warned {
				return
			}
			sourceWorkflowScanWarnings[key] = struct{}{}
			message := fmt.Sprintf(
				"source-workflow singleton scan skipped unavailable store %s (%v); cross-store roots in that store are invisible",
				scanStoreRef, scanErr)
			sourceWorkflowScanMessages = append(sourceWorkflowScanMessages, message)
			fmt.Fprintf(apiSlingStderr(), "warning: %s\n", message) //nolint:errcheck
		},
		Runner:   s.slingRunner(),
		Router:   apiBeadRouter{server: s, store: store, binding: graphBinding(st)},
		Resolver: apiAgentResolver{},
		Branches: apiBranchResolver{cityPath: s.state.CityPath()},
		Notify:   &apiNotifier{state: s.state},
		Tracer: func(format string, args ...any) {
			fmt.Fprintf(apiSlingStderr(), format+"\n", args...) //nolint:errcheck
		},
	}
	sl, err := sling.New(deps)
	if err != nil {
		return nil, http.StatusInternalServerError, "internal", err.Error(), nil
	}

	// Build vars slice from map (sorted for determinism).
	var varSlice []string
	if len(body.Vars) > 0 {
		keys := make([]string, 0, len(body.Vars))
		for k := range body.Vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			varSlice = append(varSlice, k+"="+body.Vars[k])
		}
	}

	// Build the caller's whole intent and hand it to the same domain entry
	// point `gc sling` uses, so the two cannot drift: the target's default
	// formula, title and vars on it, --on, --no-formula and convoy expansion
	// are all decided in one place.
	opts := sling.SlingOpts{
		Target:    agentCfg,
		NoFormula: body.NoFormula,
		Title:     strings.TrimSpace(body.Title),
		Vars:      varSlice,
		Merge:     body.Merge,
		NoConvoy:  body.NoConvoy,
		Owned:     body.Owned,
		Reassign:  body.Reassign,
		Force:     body.Force,
		ScopeKind: body.ScopeKind,
		ScopeRef:  body.ScopeRef,
	}
	// Who launched this is server fact from the verified write grant, never
	// a client field or var.
	opts.Initiator, _ = VerifiedPrincipal(ctx)
	mode := "direct"
	switch {
	case attachedBeadID != "":
		mode = "attached"
		opts.BeadOrFormula = attachedBeadID
		opts.OnFormula = formulaName
	case formulaName != "":
		mode = "standalone"
		opts.BeadOrFormula = formulaName
		opts.IsFormula = true
	default:
		opts.BeadOrFormula = strings.TrimSpace(body.Bead)
	}
	result, err := sl.Dispatch(ctx, opts, beads.WorkStore{Store: liveGetStore{store.Store}})
	partial := err != nil && result.PartialFailure()
	if partial {
		// Some children were routed before others failed. A bare error would
		// hide which ones, and a client retrying the whole request would route
		// them again; answer with the per-child outcomes instead, as gc sling
		// prints them.
		fmt.Fprintf(apiSlingStderr(), "gc api sling: %s partially failed: %v\n", opts.BeadOrFormula, err) //nolint:errcheck
		err = nil
	}
	if err != nil {
		// A probe that could not read an attachment is a store fault: the
		// guard cannot tell whether a live molecule is attached. It is checked
		// before the conflicts, which it may accompany in a batch.
		var probeErr *sling.AttachmentProbeError
		if errors.As(err, &probeErr) {
			fmt.Fprintf(apiSlingStderr(), "gc api sling: %v\n", err) //nolint:errcheck
			return nil, http.StatusInternalServerError, "attachment_probe_failed", probeErr.Error(), nil
		}
		var conflictErr *sourceworkflow.ConflictError
		if errors.As(err, &conflictErr) {
			return nil, http.StatusConflict, "conflict", err.Error(), conflictErr
		}
		var attachedErr *sling.MoleculeAttachedError
		if errors.As(err, &attachedErr) {
			return nil, http.StatusConflict, "molecule_attached", err.Error(), nil
		}
		var lookupErr *sling.BeadLookupError
		if errors.As(err, &lookupErr) {
			fmt.Fprintf(apiSlingStderr(), "gc api sling: %v\n", lookupErr) //nolint:errcheck
			return nil, http.StatusInternalServerError, "internal", "sling bead lookup failed", nil
		}
		var missingBeadErr *sling.MissingBeadError
		if errors.As(err, &missingBeadErr) {
			return nil, http.StatusBadRequest, "missing_bead", err.Error(), nil
		}
		var crossRigErr *sling.CrossRigError
		if errors.As(err, &crossRigErr) {
			return nil, http.StatusBadRequest, "cross_rig", err.Error(), nil
		}
		var crossStoreErr *sling.CrossStoreRouteError
		if errors.As(err, &crossStoreErr) {
			return nil, http.StatusBadRequest, "cross_store", err.Error(), nil
		}
		return nil, http.StatusBadRequest, "invalid", err.Error(), nil
	}

	// Surface both the domain's non-fatal metadata errors and the tolerated
	// source-workflow scan warnings to the caller. The scan messages reach only
	// the server log otherwise, leaving a remote caller blind to degraded
	// cross-store conflict coverage.
	warnings := result.MetadataErrors
	if len(sourceWorkflowScanMessages) > 0 {
		warnings = append(append([]string(nil), result.MetadataErrors...), sourceWorkflowScanMessages...)
	}
	status := SlingStatusSlung
	if partial {
		status = SlingStatusPartial
	}
	resp := &slingResponse{
		Status:     status,
		Target:     body.Target,
		Bead:       body.Bead,
		Mode:       mode,
		Warnings:   warnings,
		MoleculeID: result.WispRootID,
		ConvoyID:   result.ConvoyID,
	}
	if result.ContainerType != "" {
		resp.Batch = &SlingBatchSummary{
			ContainerType: result.ContainerType,
			Total:         result.Total,
			Routed:        result.Routed,
			Failed:        result.Failed,
			Skipped:       result.Skipped,
			Idempotent:    result.IdempotentCt,
		}
		resp.Children = slingChildOutcomes(result.Children, storeRef)
	}
	explicitFormula := opts.IsFormula || opts.OnFormula != ""
	// The domain names the formula it cooked. On a plain bead that is the
	// target's default formula, which `gc sling` reports as an attachment.
	defaultFormulaApplied := !explicitFormula && result.FormulaName != ""
	if !explicitFormula && !defaultFormulaApplied {
		return resp, http.StatusOK, "", "", nil
	}
	if defaultFormulaApplied {
		resp.Mode = "attached"
		formulaName = result.FormulaName
		attachedBeadID = opts.BeadOrFormula
	}

	resp.Formula = formulaName
	resp.AttachedBeadID = attachedBeadID
	// Use structured result fields directly -- no stdout parsing needed.
	resp.WorkflowID = result.WorkflowID
	resp.RootBeadID = result.BeadID
	if resp.WorkflowID == "" && resp.RootBeadID == "" {
		return nil, http.StatusInternalServerError, "internal", "sling did not produce a workflow or bead id", nil
	}
	return resp, http.StatusOK, "", "", nil
}

func allowsForceStoreFallback(body slingBody, agentCfg config.Agent) bool {
	if !body.Force || strings.TrimSpace(body.Bead) == "" {
		return false
	}
	if strings.TrimSpace(body.Formula) != "" || strings.TrimSpace(body.AttachedBeadID) != "" {
		return false
	}
	return agentCfg.EffectiveDefaultSlingFormula() == ""
}

func slingStoreBeadID(body slingBody) string {
	// Formula attachment validates the attached bead, not the formula name.
	if attachedBeadID := strings.TrimSpace(body.AttachedBeadID); attachedBeadID != "" {
		return attachedBeadID
	}
	return strings.TrimSpace(body.Bead)
}

// sourceWorkflowCleanupHint renders the CLI commands that clear the blocking
// source workflows, joined with "; ". Surfaced in the conflict response body so
// users can fix the state without grepping docs. A convoy-tracked root carries
// no gc.source_bead_id, so delete-source cannot see it and it needs `gc
// workflow delete <root> --force` (the bare delete only previews).
func sourceWorkflowCleanupHint(c *sourceworkflow.ConflictError, storeRef string) string {
	var cmds []string
	if c.HasSourceBeadRoots() {
		args := []string{"gc", "workflow", "delete-source", c.SourceBeadID}
		if storeRef = strings.TrimSpace(storeRef); storeRef != "" {
			args = append(args, "--store-ref", storeRef)
		}
		args = append(args, "--apply")
		cmds = append(cmds, shellquote.Join(args))
	}
	for _, id := range c.ConvoyTrackedWorkflowIDs {
		cmds = append(cmds, shellquote.Join([]string{"gc", "workflow", "delete", id, "--force"}))
	}
	return strings.Join(cmds, "; ")
}

// findSlingStore returns st's work store for sling operations and the scope
// it is the work store of: the city's, or a rig's. The store is zero when the
// scope the bead's prefix names has none open.
func (s *Server) findSlingStore(st storeref.Stores, rig string, agentCfg config.Agent, beadID string) (beads.WorkStore, storeref.StoreRef) {
	// Match the CLI's bead-prefix-first resolution so existence checks consult
	// the bead's home store before any cross-rig guard runs.
	if resolvedRig, cityScope := s.slingStoreScopeForBead(beadID); cityScope {
		return st.Work(), storeref.WorkRef
	} else if resolvedRig != "" {
		store, _ := st.Rig(resolvedRig)
		return store, storeref.RigRef(resolvedRig)
	}
	if rig != "" {
		if store, ok := st.Rig(rig); ok {
			return store, storeref.RigRef(rig)
		}
	}
	if agentCfg.Dir != "" {
		if store, ok := st.Rig(agentCfg.Dir); ok {
			return store, storeref.RigRef(agentCfg.Dir)
		}
	}
	return st.Work(), storeref.WorkRef
}

// graphAt is st's graph store at scope, a scope findSlingStore named.
func graphAt(st storeref.Stores, scope storeref.StoreRef) beads.GraphStore {
	graph, _ := st.GraphFor(scope)
	return graph
}

// slingStoreRef returns a store ref string for the sling context.
func (s *Server) slingStoreRef(rig string, agentCfg config.Agent, beadID string) string {
	if resolvedRig, cityScope := s.slingStoreScopeForBead(beadID); cityScope {
		return "city:" + s.state.CityName()
	} else if resolvedRig != "" {
		return "rig:" + resolvedRig
	}
	if rig != "" {
		return "rig:" + rig
	}
	if agentCfg.Dir != "" {
		return "rig:" + agentCfg.Dir
	}
	return "city:" + s.state.CityName()
}

func (s *Server) slingStoreScopeForBead(beadID string) (rigName string, cityScope bool) {
	beadID = strings.TrimSpace(beadID)
	if beadID == "" {
		return "", false
	}
	cfg := s.state.Config()
	prefix := sling.BeadPrefixForCity(cfg, beadID)
	if prefix == "" {
		return "", false
	}
	if sling.IsHQPrefix(cfg, prefix) {
		return "", true
	}
	rig, ok := sling.FindRigByPrefix(cfg, prefix)
	if !ok {
		return "", false
	}
	return rig.Name, false
}

// sourceWorkflowStores lists every store the source-bead singleton guard must
// scan for a live workflow root.
//
// Graph-first, for the same reason workflowStores() leads with the graph store:
// a workflow root is graph class, so on a city that relocates the graph class
// every live root is in the binding and NOT in the work stores below. Scanning
// only those answered "no conflict" from stores that structurally cannot hold
// the answer, and the sling admitted a second live workflow beside the first
// (ga-nqdff). The leg is STRICT — a fault on the store that holds the answer
// refuses the sling instead of degrading to the tolerated non-source-store
// warning, because a binding fault is an error, never absence.
//
// It is skipped on a default (non-relocated) city, where Stores().Graph()
// wraps CityBeadStore(), so the single-store enumeration stays byte-identical
// and no store is scanned twice. Its ref reuses workflowStores()'s
// "graph:<city>" spelling so the store_ref round trip has one parse, not two.
func (s *Server) sourceWorkflowStores() []sling.SourceWorkflowStore {
	stores := make([]sling.SourceWorkflowStore, 0, len(s.state.BeadStores())+2)
	cityStore := s.state.CityBeadStore()
	if graph, ok := relocatedGraphStore(s.state); ok {
		stores = append(stores, sling.SourceWorkflowStore{
			Store:    graph,
			StoreRef: sourceworkflow.GraphStoreRef(s.state.CityName()),
			Strict:   true,
		})
	}
	if cityStore != nil {
		stores = append(stores, sling.SourceWorkflowStore{
			Store:    cityStore,
			StoreRef: "city:" + s.state.CityName(),
		})
	}
	for rigName, store := range s.state.BeadStores() {
		if store == nil {
			continue
		}
		stores = append(stores, sling.SourceWorkflowStore{
			Store:    store,
			StoreRef: "rig:" + rigName,
		})
	}
	return stores
}

// slingRunner returns the SlingRunner for the API context.
// Uses SlingRunnerFunc if set (for tests), otherwise a real shell runner.
func (s *Server) slingRunner() sling.SlingRunner {
	if s.SlingRunnerFunc != nil {
		return s.SlingRunnerFunc
	}
	return func(dir, command string, env map[string]string) (string, error) {
		if reason := runtime.ShellCommandUnavailable(command); reason != "" {
			return "", fmt.Errorf("sling query refused: %s", reason)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd, err := runtime.ShellCommandContext(ctx, command)
		if err != nil {
			return "", fmt.Errorf("running %q: %w", command, err)
		}
		if dir != "" {
			cmd.Dir = dir
		}
		cmd.Env = mergeEnvForSling(env)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("running %q: %w", command, err)
		}
		return string(out), nil
	}
}

// mergeEnvForSling merges extra env vars into the current process env. A
// sling query runs bd against the scope's store, so the result carries
// neither bd's migrate consent nor a bd remote selector, and it pins bd's
// personal-remote opt-out on, as gc's other bd child envs (cmd/gc
// mergeRuntimeEnv) do.
func mergeEnvForSling(extra map[string]string) []string {
	return beads.WithoutBDAmbientRemotes(beads.WithoutBDMigrateConsentEnv(execenv.MergeMap(os.Environ(), extra)))
}

// apiAgentResolver implements sling.AgentResolver for the API context.
// Mirrors the CLI's rig-context behavior for bare agent names while still
// delegating qualified and city-scoped lookups to findAgent.
type apiAgentResolver struct{}

func (apiAgentResolver) ResolveAgent(cfg *config.City, name, rigContext string) (config.Agent, bool) {
	if rigContext != "" && !strings.Contains(name, "/") {
		if a, ok := findAgent(cfg, rigContext+"/"+name); ok {
			return a, true
		}
	}
	return findAgent(cfg, name)
}

// qualifySlingTarget prepends a rig directory to a bare target when the
// caller supplied a rig context and the qualified form resolves.
func qualifySlingTarget(cfg *config.City, target, rigContext string) string {
	if rigContext == "" || strings.Contains(target, "/") {
		return target
	}
	qualified := rigContext + "/" + target
	if _, ok := findAgent(cfg, qualified); ok {
		return qualified
	}
	return target
}

// slingRigContext derives the effective rig context for target qualification.
// scope_ref wins for explicit rig scope; otherwise body.Rig is used for legacy
// dashboard dispatches that pass --rig without scope metadata.
func slingRigContext(body slingBody) string {
	if body.ScopeKind == "rig" && body.ScopeRef != "" {
		return body.ScopeRef
	}
	if body.ScopeKind == "" && body.Rig != "" {
		return body.Rig
	}
	return ""
}

// apiBranchResolver implements sling.BranchResolver for the API context.
// Uses the same git resolution as the CLI.
type apiBranchResolver struct {
	cityPath string
}

func (r apiBranchResolver) DefaultBranch(dir string) string {
	if dir == "" {
		dir = r.cityPath
	}
	// Best-effort: read git's origin/HEAD ref for the default branch.
	// Falls back to empty string if git is unavailable.
	cmd := exec.CommandContext(context.Background(), "git", "-C", dir,
		"symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	// Sanitize the environment so a leaked GIT_DIR from a parent repo or hook
	// cannot redirect resolution to the wrong repository's default branch.
	cmd.Env = gitpkg.SanitizedEnv()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/"))
}

func (r apiBranchResolver) BaseRefMissing(dir, ref string) bool {
	if dir == "" {
		dir = r.cityPath
	}
	return gitpkg.New(dir).BaseRefMissing(ref)
}

// apiNotifier implements sling.Notifier for the API context.
type apiNotifier struct {
	state State
}

// PokeController enqueues the allocator: sling routed work to a template,
// and demand for a template is the allocator's to turn into wakes.
func (n *apiNotifier) PokeController(_ string) {
	n.state.Enqueue(reconcilekey.Allocator())
}

// PokeControlDispatch enqueues the control-dispatch key, matching the CLI's
// "control-dispatcher" socket command. It used to call the generic poke,
// so API workflow launches never ran the targeted control-dispatcher
// reconcile (OQ-6).
func (n *apiNotifier) PokeControlDispatch(_ string) {
	n.state.Enqueue(reconcilekey.ControlDispatch())
}

// liveGetStore reads single beads from the backing store instead of the
// controller's cache. The sling core asks its querier whether a bead is already
// routed, and answers "slung" without calling the router when it is; a cache
// still holding a route the store lost would turn the retry of a failed sling
// into a false success.
type liveGetStore struct {
	beads.Store
}

func (s liveGetStore) Get(id string) (beads.Bead, error) {
	return beads.LiveFor(s.Store).Get(id)
}

// Handles forwards the wrapped store's handles, which embedding hides.
func (s liveGetStore) Handles() beads.StoreHandles {
	return beads.HandlesFor(s.Store)
}

type apiBeadRouter struct {
	server *Server
	store  beads.WorkStore
	// binding is the request's relocated graph binding, zero on a city that
	// does not relocate graph (graphBinding).
	binding beads.GraphStore
}

// graphBinding is st's graph store when the city relocates the graph class,
// else the zero handle: on a city that relocates nothing the graph store is
// the city's work store.
func graphBinding(st storeref.Stores) beads.GraphStore {
	if beads.SameStore(st.Graph(), st.Work()) {
		return beads.GraphStore{}
	}
	return st.Graph()
}

func (r apiBeadRouter) Route(_ context.Context, req sling.RouteRequest) error {
	if r.server == nil {
		return fmt.Errorf("sling router: missing server")
	}
	cfg := r.server.state.Config()
	if cfg != nil {
		if agentCfg, ok := findAgentByQualifiedTemplate(cfg, req.Target); ok && sling.IsCustomSlingQuery(agentCfg) {
			runner := r.server.slingRunner()
			if runner == nil {
				return fmt.Errorf("custom sling_query requires a runner")
			}
			if err := sling.CheckSlingQueryBeadID(req.BeadID); err != nil {
				return err
			}
			slingCmd, slingWarn := sling.BuildSlingCommandForAgent("sling_query", agentCfg.EffectiveSlingQuery(), req.BeadID, r.server.state.CityPath(), r.server.state.CityName(), agentCfg, cfg.Rigs)
			if slingWarn != "" {
				fmt.Fprintf(apiSlingStderr(), "gc api sling: %s\n", slingWarn) //nolint:errcheck
			}
			_, err := runner(req.WorkDir, slingCmd, req.Env)
			return err
		}
	}
	// The core names the store that holds the bead. Honor it only when it is
	// the relocated graph binding (a --formula wisp root minted there, #6054);
	// on a city that relocates nothing the request keeps routing through the
	// sling's own store, unchanged. Identity is SameStore's: a class handle
	// over the binding is the binding, where == between a handle and the raw
	// store would be false.
	var store beads.Store
	if r.store != (beads.WorkStore{}) {
		store = r.store
	}
	if beads.SameStore(req.Store, r.binding) {
		store = req.Store
	}
	if store == nil {
		return fmt.Errorf("built-in sling routing requires a store")
	}
	routedTo := req.Target
	if cfg != nil {
		routedTo = agentutil.NormalizePoolRouteTarget(cfg, req.Target)
	}
	if err := store.SetMetadata(req.BeadID, beadmeta.RoutedToMetadataKey, routedTo); err != nil {
		if req.Force && errors.Is(err, beads.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("setting gc.routed_to on %s: %w", req.BeadID, err)
	}
	// A nil from SetMetadata is not proof the write stuck. Read the bead back
	// from the store that took the write, through its live reader: the
	// controller's CachingStore answers Get from memory, which holds the value
	// even when the backing store does not if the post-write refresh failed.
	written, err := beads.LiveFor(store).Get(req.BeadID)
	if err != nil {
		if req.Force && errors.Is(err, beads.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("verifying gc.routed_to on %s after write: %w", req.BeadID, err)
	}
	if got := written.Metadata[beadmeta.RoutedToMetadataKey]; got != routedTo {
		return fmt.Errorf("gc.routed_to write on %s did not take effect (wrote %q, read back %q)", req.BeadID, routedTo, got)
	}
	// Same handoff as the CLI router, so it records the same gc.routed_at the
	// sr-wz8.3 settle window reads; without it, API-routed escalations would skip
	// the liveness preserve entirely. Best-effort: an absent stamp reads as
	// "settled", which is the pre-window behavior, so a failure here must not
	// fail a route that has already landed.
	if err := store.SetMetadata(req.BeadID, beadmeta.RoutedAtMetadataKey, beadmeta.FormatRoutedAt(time.Now())); err != nil {
		fmt.Fprintf(apiSlingStderr(), "gc api sling: setting %s on %s: %v (route stands; settle window will read as elapsed)\n", beadmeta.RoutedAtMetadataKey, req.BeadID, err) //nolint:errcheck
	}
	return nil
}
