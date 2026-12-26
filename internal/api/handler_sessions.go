package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api/apierr"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// sessionResponse is the JSON representation of a chat session.
type sessionResponse struct {
	ID          string `json:"id"`
	Kind        string `json:"kind,omitempty"`
	Template    string `json:"template"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	Title       string `json:"title"`
	Alias       string `json:"alias,omitempty"`
	AgentName   string `json:"agent_name" required:"false" doc:"The concrete agent identity the session runs as: the agent's qualified name or a pool slot such as rig/worker-1. Sent on every session by Gas City 1.6 and later servers, empty when the session records none; older servers omit it."`
	Provider    string `json:"provider"`
	Transport   string `json:"transport,omitempty" doc:"How gc drives the session runtime, for example tmux or acp. Empty when unknown."`
	DisplayName string `json:"display_name,omitempty"`
	SessionName string `json:"session_name"`
	WorkDir     string `json:"work_dir,omitempty"`
	WorkerDir   string `json:"worker_dir,omitempty" doc:"The agent process's canonical working directory (a per-bead worktree when it has one), which work_dir may not be."`
	CreatedAt   string `json:"created_at"`
	LastActive  string `json:"last_active,omitempty"`
	// LastNudgeDeliveredAt is the most recent successful nudge delivery
	// timestamp for this session.
	LastNudgeDeliveredAt string `json:"last_nudge_delivered_at,omitempty"`
	Attached             bool   `json:"attached"`

	// Classification fields derived from config (for dashboard grouping).
	Rig  string `json:"rig,omitempty"`
	Pool string `json:"pool,omitempty"`

	// AgentKind classifies the agent backing the session so dashboards can
	// route it to the right panel without re-deriving from template names.
	// One of: "crew" (persistent named worker under a <rig>/crew dir),
	// "pool" (multi-instance agent), or "role" (singleton). Empty when the
	// session's template does not resolve to a configured agent.
	AgentKind string `json:"agent_kind,omitempty"`

	// Enrichment fields for dashboard consumption.
	//
	// Running is a point-in-time observation of the session's runtime, in any
	// open state: whether the provider held it live when this response was
	// built (sessionRuntimeRunning). On tmux that is a pane whose process has
	// not exited, not proof the agent itself is up: a launch wrapper or shell
	// pane reads true, a remain-on-exit corpse reads false. A session in a
	// transitional state (creating, start-pending, draining) can start or stop
	// its process right after that.
	Running       bool   `json:"running" doc:"Whether the session's runtime was live when this response was built, in any open state. It observes the runtime, not the agent: on tmux it is true while the session has a pane whose process has not exited, so a pane still running a launch wrapper or shell before the agent starts reads true, and a pane kept by remain-on-exit after its process exited reads false. GET /session/{id} and GET /sessions read the same probe, which tmux serves from a fleet snapshot refreshed at most every 2 s. Point-in-time: a session in a transitional state (creating, start-pending, draining) can start or stop its process right after; a client confirming quiescence should re-read after its last transition settles."`
	ActiveBead    string `json:"active_bead,omitempty"`
	LastOutput    string `json:"last_output,omitempty"`
	Model         string `json:"model,omitempty"`
	ContextPct    *int   `json:"context_pct,omitempty"`
	ContextWindow *int   `json:"context_window,omitempty"`

	// Activity indicates session turn state: "idle", "in-turn", or omitted.
	Activity string `json:"activity,omitempty"`
	// ActivitySource names where Activity came from. Set only while
	// ProgramStatus is shown.
	ActivitySource string `json:"activity_source,omitempty" enum:"program,transcript" doc:"Where activity came from: program (the session program's own report, under the city's program_status switch on) or transcript. Set only while program_status is present. The session stream's activity frames stay transcript-derived; its program_status frame carries the program's report."`
	// ProgramStatus is the session program's own status report; absent
	// means unknown, never idle.
	ProgramStatus *SessionProgramStatus `json:"program_status,omitempty" doc:"The session program's own status report (OSC 7501), present while the city's program_status switch is shadow or on and the reading is valid. Absent means the status is unknown, never idle."`

	// WakeReasons are the reasons the controller keeps an open session awake,
	// set only when the list request asks for them (they cost runtime probes).
	WakeReasons []string `json:"wake_reasons,omitempty" doc:"Why the controller keeps this open session awake (for example session, config, create, attached, keep-warm, wait, pending, pin), as gc session list's REASON column shows them when no lifecycle reason applies. Sent only on GET /sessions?wake_reasons=true, by servers that compute them."`

	// SubmissionCapabilities describes which semantic submit intents the
	// session runtime can honor.
	SubmissionCapabilities session.SubmissionCapabilities `json:"submission_capabilities,omitempty"`

	// ConfiguredNamedSession marks canonical singleton sessions materialized from
	// [[named_session]] configuration.
	ConfiguredNamedSession bool `json:"configured_named_session,omitempty"`

	// Options contains the effective per-session option overrides from
	// template_overrides bead metadata (e.g., {"permission_mode":"unrestricted"}).
	Options map[string]string `json:"options,omitempty"`

	// Metadata exposes real_world_app_-prefixed bead metadata for external consumers.
	Metadata map[string]string `json:"metadata,omitempty"`

	// Turn is the turn the session's conversation-lane observer last
	// recorded (X11 §5.3). Set on GET /session/{id} only, and only while
	// the city's lane host runs with a kind to execute.
	Turn *SessionTurn `json:"turn,omitempty" doc:"The turn the session's conversation lane last observed, with the runtime's turn capabilities. Set on a single-session read while the city's conversation lane host runs with a kind of [ops] authoritative, once its observer has recorded the session's runtime row."`
}

type sessionResponseHandle interface {
	worker.StateHandle
	worker.PeekHandle
}

// runtimeSessionResponseHandle returns the runtime handle the list endpoints
// enrich a session from. Every open session gets one, not only active ones:
// running must report a live agent in a transitional state (creating,
// start-pending, draining) too.
func (s *Server) runtimeSessionResponseHandle(info session.Info) sessionResponseHandle {
	if info.Closed {
		return nil
	}
	return newProviderSessionResponseHandle(s.state.SessionProvider(), info.SessionName, info.Provider)
}

// sessionProviderInfo is resolveProviderInfo for a session: the provider it
// recorded, else the workspace default. A control-dispatcher session records
// none because its agent has none (agentProviderName), so it inherits none.
func sessionProviderInfo(info session.Info, cfg *config.City) (provider, displayName string) {
	if strings.TrimSpace(info.Provider) == "" && isControlDispatcherSession(info, cfg) {
		return "", ""
	}
	return resolveProviderInfo(info.Provider, cfg)
}

// isControlDispatcherSession reports whether a session's template resolves to
// the SDK's providerless control dispatcher
// (config.IsDeterministicControlDispatcher).
func isControlDispatcherSession(info session.Info, cfg *config.City) bool {
	if cfg == nil {
		return false
	}
	a, ok := findAgent(cfg, info.Template)
	return ok && config.IsDeterministicControlDispatcher(&a)
}

func sessionToResponse(info session.Info, cfg *config.City) sessionResponse {
	provider, displayName := info.Provider, ""
	if cfg != nil {
		provider, displayName = sessionProviderInfo(info, cfg)
	}
	rig, _ := config.ParseQualifiedName(info.Template)
	state := string(info.State)
	if info.Closed {
		// session.Info blanks State on a closed bead and carries closure in
		// Closed; the wire reports it as the closed lifecycle state.
		state = string(session.BaseStateClosed)
	}
	r := sessionResponse{
		ID:          info.ID,
		Template:    info.Template,
		State:       state,
		Title:       info.Title,
		Alias:       info.Alias,
		AgentName:   info.AgentName,
		Provider:    provider,
		Transport:   info.Transport,
		DisplayName: displayName,
		SessionName: info.SessionName,
		WorkDir:     info.WorkDir,
		WorkerDir:   strings.TrimSpace(info.WorkerDir),
		CreatedAt:   info.CreatedAt.Format(time.RFC3339),
		Attached:    info.Attached,
		Rig:         rig,
	}
	// Populate pool and agent_kind from config lookup. The pool field is
	// the agent's base name (e.g., "polecat"), useful for dashboard type
	// classification. AgentKind tells the dashboard which panel a session
	// belongs to (crew/pool/role).
	if cfg != nil {
		if agent, ok := findAgent(cfg, info.Template); ok {
			if isMultiSessionAgent(agent) {
				r.Pool = agent.Name
			}
			r.AgentKind = classifyAgentKind(agent)
		}
	}
	if !info.LastActive.IsZero() {
		r.LastActive = info.LastActive.Format(time.RFC3339)
	}
	if !info.LastNudgeDeliveredAt.IsZero() {
		r.LastNudgeDeliveredAt = info.LastNudgeDeliveredAt.Format(time.RFC3339)
	}
	return r
}

// asProviderSession marks r as a provider session. A provider session is a
// conversation with a provider, not a member of an agent's pool, so it carries
// no pool or agent_kind even when its template names the provider's implicit
// agent (which sessionToResponse classifies as a pool).
func asProviderSession(r *sessionResponse) {
	r.Kind = "provider"
	r.Pool = ""
	r.AgentKind = ""
}

// sessionResponseWithReason builds a session response from session.Info plus the
// persisted-response projection (status + metadata). It is the keystone of the
// session-response path: scalar fields come from Info, and the
// status/metadata-derived fields (reason, options, kind, submission
// capabilities, configured-named-session, exposable metadata) come from the
// PersistedResponse projection. No raw *beads.Bead crosses into the response
// builder; bead serialization is confined to session.PersistedResponseFromBead.
//
// A zero-value PersistedResponse (Status == "" and nil Metadata) corresponds to
// "no persisted bead found" — the same case the pre-S2 path handled with a nil
// bead — and the reason and metadata-derived fields are omitted.
func sessionResponseWithReason(info session.Info, pr session.PersistedResponse, cfg *config.City, sp runtime.Provider, hasDeferredQueue bool) sessionResponse {
	r := sessionToResponse(info, cfg)
	hasPersisted := pr.Status != "" || pr.Metadata != nil
	// Expose effective options: provider EffectiveDefaults merged with
	// per-session template_overrides. The dashboard uses this to display
	// the actual permission mode and other settings.
	if hasPersisted && cfg != nil {
		agentTemplateOK := true
		agent, agentFound := findAgent(cfg, info.Template)
		if session.UseAgentTemplateForProviderResolution(legacySessionKind(pr.Metadata), pr.Metadata, info.Provider, agent.Provider, agentFound) {
			r.Kind = "agent"
			agentTemplateOK = agentFound
		} else {
			asProviderSession(&r)
		}
		if agentTemplateOK {
			rp, _ := resolveProviderForSessionOptions(info, pr.Metadata, cfg)
			if rp != nil {
				overrides, _ := session.ParseTemplateOverrides(pr.Metadata) // malformed ones do not apply
				if options := rp.EffectiveOptions(overrides); len(options) > 0 {
					r.Options = options
				}
			}
		}
	}
	if !hasPersisted || info.Closed {
		return r
	}
	var isRunning func(string) bool
	if sp != nil {
		isRunning = sp.IsRunning
	}
	r.Reason = session.LifecycleDisplayReasonWithLiveness(pr.Status, pr.Metadata, time.Now().UTC(), info.SessionName, isRunning)
	r.ConfiguredNamedSession = strings.TrimSpace(pr.Metadata[apiNamedSessionMetadataKey]) == "true"
	r.SubmissionCapabilities = session.SubmissionCapabilitiesForRuntime(pr.Metadata, hasDeferredQueue, runtime.TurnInterruptModeFor(sp, info.SessionName), runtime.SteerModeFor(sp, info.SessionName))
	// Expose only real_world_app_* prefixed metadata keys to API consumers.
	// Internal fields (session_key, command, work_dir, etc.) are redacted.
	r.Metadata = filterMetadata(pr.Metadata)
	return r
}

// filterMetadataAllowedKeys lists non-real_world_app_ metadata keys that are safe to expose.
var filterMetadataAllowedKeys = map[string]bool{
	"template_overrides": true,
}

// filterMetadata returns only metadata keys with the "real_world_app_" prefix plus
// explicitly allowlisted keys. This prevents leaking internal bead fields
// (session_key, command, work_dir, quarantine state) to API consumers.
func filterMetadata(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	filtered := make(map[string]string)
	for k, v := range m {
		if k == "real_world_app_session_kind" {
			continue
		}
		if strings.HasPrefix(k, "real_world_app_") || filterMetadataAllowedKeys[k] {
			filtered[k] = v
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

// writeResolveError maps session.ResolveSessionID errors to HTTP responses.
func writeResolveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrAmbiguous), errors.Is(err, errConfiguredNamedSessionConflict):
		writeError(w, http.StatusConflict, "ambiguous", err.Error())
	case errors.Is(err, session.ErrSessionNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func (s *Server) handleSessionList(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}
	mgr := s.sessionManager(store)
	cfg := s.state.Config()

	q := r.URL.Query()
	stateFilter := q.Get("state")
	templateFilter := q.Get("template")
	wantPeek := q.Get("peek") == "true"

	listings, partialErrors, err := sessionReadModelListings(session.NewStore(store), stateFilter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	sessions, responseByID := filterEnrichReadModel(mgr, listings, stateFilter, templateFilter)

	// Resolve the legacy offset page before runtime/transcript enrichment so
	// off-page sessions do not perform filesystem discovery on every list poll.
	pp := parsePagination(r, maxPaginationLimit)
	rowIdx := make([]int, len(sessions))
	for i := range rowIdx {
		rowIdx[i] = i
	}
	pageIdx := rowIdx
	var total int
	nextCursor := ""
	if !pp.IsPaging {
		if pp.Limit < len(pageIdx) {
			pageIdx = pageIdx[:pp.Limit]
		}
		total = len(pageIdx)
	} else {
		pageIdx, total, nextCursor = paginate(rowIdx, pp)
		if pageIdx == nil {
			pageIdx = []int{}
		}
	}

	pageSessions := make([]session.Info, len(pageIdx))
	for i, row := range pageIdx {
		pageSessions[i] = sessions[row]
	}
	activeWork := newActiveWorkLookup(r.Context())
	pageWork := s.pageActiveWork(activeWork)
	keyedTranscriptPaths := session.ResolveKeyedTranscriptPaths(sessionTranscriptLookupCandidates(pageSessions), s.sessionLogPaths(), sessionTranscriptProviderFallback(cfg))
	items := make([]sessionResponse, len(pageSessions))
	hasDeferredQueue := strings.TrimSpace(s.state.CityPath()) != ""
	for i, sess := range pageSessions {
		items[i] = sessionResponseWithReason(sess, responseByID[sess.ID], cfg, s.state.SessionProvider(), hasDeferredQueue)
		s.enrichSessionResponseWithKeyedPaths(&items[i], sess, cfg, s.runtimeSessionResponseHandle(sess), wantPeek, activeWork, false, 0, keyedTranscriptPaths, pageWork)
	}

	// nextCursor stays empty unless the request pages.
	writeJSON(w, http.StatusOK, ListBodySessionResponse{
		ListBody: ListBody[sessionResponse]{
			Items:         items,
			Total:         total,
			NextCursor:    nextCursor,
			Partial:       len(partialErrors) > 0,
			PartialErrors: partialErrors,
		},
		ActiveWorkErrors: activeWork.failures(),
	})
}

func sessionTranscriptLookupCandidates(infos []session.Info) []session.Info {
	candidates := make([]session.Info, 0, len(infos))
	for _, info := range infos {
		if info.State == session.StateActive && strings.TrimSpace(info.WorkDir) != "" && strings.TrimSpace(info.SessionKey) != "" {
			candidates = append(candidates, info)
		}
	}
	return candidates
}

func sessionTranscriptProviderFallback(cfg *config.City) string {
	if cfg == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Workspace.Provider)
}

func (s *Server) handleSessionGet(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}
	cfg := s.state.Config()

	id, err := s.resolveSessionIDAllowClosedWithConfig(store, r.PathValue("id"))
	if err != nil {
		writeResolveError(w, err)
		return
	}
	info, pr, err := sessionGetEnriched(session.NewStore(store), s.sessionManager(store), id)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	wantPeek := r.URL.Query().Get("peek") == "true"
	resp := sessionResponseWithReason(info, pr, cfg, s.state.SessionProvider(), strings.TrimSpace(s.state.CityPath()) != "")
	handle, err := s.workerHandleForSession(store, id)
	if err == nil {
		s.enrichSessionResponse(&resp, info, cfg, handle, wantPeek, nil, true, 0)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSessionSuspend(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}

	id, err := s.resolveSessionIDMaterializingNamedWithContext(r.Context(), store, r.PathValue("id"))
	if err != nil {
		writeResolveError(w, err)
		return
	}
	handle, err := s.workerHandleForSession(store, id)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	if err := handle.Stop(r.Context(), s.actor(session.ActorOperator)); err != nil {
		writeSessionManagerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleSessionClose(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}
	id, err := s.resolveSessionIDWithConfig(store, r.PathValue("id"))
	if err != nil {
		writeResolveError(w, err)
		return
	}
	handle, err := s.workerHandleForSession(store, id)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	closeResult, err := handle.CloseDetailed(r.Context(), s.actor(session.ActorOperator))
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	// The city's nudge queue withdraws the nudges and closes their shadows in
	// the nudges class.
	if err := s.withdrawQueuedWaitNudges(closeResult.WaitNudgeIDs); err != nil {
		log.Printf("gc api: withdrawing queued wait nudges after close %s: %v", id, err)
	}

	// Optional: permanently delete the bead after closing.
	if r.URL.Query().Get("delete") == "true" {
		if err := deleteSessionBeadAfterClose(store, id); err != nil {
			log.Printf("gc api: deleting bead after close %s: %v", id, err)
			writeError(w, http.StatusInternalServerError, "internal", "closed but delete failed: "+err.Error())
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func deleteSessionBeadAfterClose(store beads.SessionStore, id string) error {
	const maxAttempts = 5
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = store.Delete(id)
		if err == nil {
			return nil
		}
		if errors.Is(err, beads.ErrNotFound) {
			log.Printf("gc api: deleting bead after close %s: already gone", id)
			return nil
		}
		if !beads.IsRetryableConflict(err) || attempt == maxAttempts-1 {
			return err
		}
		time.Sleep(time.Duration(attempt+1) * 25 * time.Millisecond)
	}
	return err
}

func (s *Server) handleSessionPermissionMode(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(csrfHeaderName) == "" {
		writeError(w, http.StatusForbidden, "csrf", "X-GC-Request header required on mutation endpoints")
		return
	}
	var body SessionPermissionModeBody
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	resp, err := s.updateSessionPermissionMode(r.PathValue("id"), body)
	if err != nil {
		writeHumaStatusError(w, err)
		return
	}
	w.Header().Set("X-GC-Index", fmt.Sprintf("%d", resp.Index))
	writeJSON(w, http.StatusOK, resp.Body)
}

// handleSessionWake clears hold and quarantine on a session.
func (s *Server) handleSessionWake(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}

	id, err := s.resolveSessionIDMaterializingNamedWithContext(r.Context(), store, r.PathValue("id"))
	if err != nil {
		writeResolveError(w, err)
		return
	}

	res, err := session.NewStore(store).WakeSession(id, time.Now().UTC(), session.WakeOpts{})
	if err != nil {
		if errors.Is(err, session.ErrNotSessionBead) {
			writeError(w, http.StatusBadRequest, "invalid", id+" is not a session")
			return
		}
		if state, conflict := session.WakeConflictState(err); conflict {
			writeError(w, http.StatusConflict, "conflict", "session "+id+" is "+state)
			return
		}
		writeStoreError(w, err)
		return
	}
	// The city's nudge queue withdraws the nudges and closes their shadows in
	// the nudges class.
	if err := s.withdrawQueuedWaitNudges(res.NudgeIDs); err != nil {
		log.Printf("gc api: withdrawing queued wait nudges after wake %s: %v", id, err)
	}
	// Clear in-memory crash tracker so the reconciler doesn't immediately
	// re-quarantine the session based on stale crash history. Read the RAW
	// SessionNameMetadata (not Info.SessionName, which falls back to
	// sessionNameFor(ID)) to preserve the skip-when-unset behavior. res.Info is
	// the typed WakeResult projection (WI-4), so no raw bead is cracked here.
	sessionName := res.Info.SessionNameMetadata
	if sessionName != "" {
		s.state.ClearCrashHistory(sessionName)
	}
	// Recorded, but a demand-only singleton's pool session will not start
	// from it (#6858); same enqueue, refusal and code as the Huma route.
	if msg := demandOnlySingletonWakeRefusal(s.state.Config(), res.Info); msg != "" {
		s.state.Enqueue(reconcilekey.Session(id))
		writeError(w, apierr.DemandOnlySingleton.Status, apierr.DemandOnlySingleton.Code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "id": id})
}

// handleSessionRename updates a session's title.
func (s *Server) handleSessionRename(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}

	id, err := s.resolveSessionIDWithConfig(store, r.PathValue("id"))
	if err != nil {
		writeResolveError(w, err)
		return
	}

	var body struct {
		Title string `json:"title"`
	}
	if decErr := decodeBody(r, &body); decErr != nil {
		writeError(w, http.StatusBadRequest, "invalid", decErr.Error())
		return
	}
	if strings.TrimSpace(body.Title) == "" {
		writeError(w, http.StatusBadRequest, "invalid", "title is required")
		return
	}

	// Validate through the session front door (mirrors handleSessionPatch): the
	// codec stays confined inside Store.Get, and nothing downstream reads the raw
	// bead — rename operates by id. Present-but-non-session → the existing "not a
	// session" 400; absent → beads.ErrNotFound → 404.
	sessFront := session.NewStore(store)
	info, err := sessFront.Get(id)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			writeError(w, http.StatusBadRequest, "invalid", id+" is not a session")
			return
		}
		writeStoreError(w, err)
		return
	}
	if info.Type == "" {
		sessFront.RepairTypeBestEffort(id)
	}

	handle, err := s.workerHandleForSession(store, id)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	if err := handle.Rename(r.Context(), body.Title); err != nil {
		writeSessionManagerError(w, err)
		return
	}

	// Re-fetch to return the updated session, consistent with PATCH.
	info, pr, err := sessionGetEnriched(session.NewStore(store), s.sessionManager(store), id)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	rresp := sessionResponseWithReason(info, pr, s.state.Config(), s.state.SessionProvider(), strings.TrimSpace(s.state.CityPath()) != "")
	writeJSON(w, http.StatusOK, rresp)
}

// defaultSessionPeekLines is the preview line count used when a caller
// requests peek=true without specifying peek_lines. Matches the long-standing
// 5-line dashboard preview.
const defaultSessionPeekLines = 5

// enrichSessionResponse populates runtime fields on a session response:
// running state, active bead, peek output, and model/context metadata.
//
// activeWork is the list response's bounded active-work lookup; nil reads the
// active bead live, for single-session views. peekLines controls the line count for the preview when wantPeek is true.
// Zero means "use default" (defaultSessionPeekLines).
func (s *Server) enrichSessionResponse(resp *sessionResponse, info session.Info, cfg *config.City, runtimeHandle any, wantPeek bool, activeWork *activeWorkLookup, allowWorkdirTranscriptDiscovery bool, peekLines int) {
	s.enrichSessionResponseWithKeyedPaths(resp, info, cfg, runtimeHandle, wantPeek, activeWork, allowWorkdirTranscriptDiscovery, peekLines, nil, nil)
}

// pageActiveWork reads each eligible store's in-progress set at most once for
// a sessions page. Keep the list lookup's shared timeout, cache and error
// reporting, and preserve identity precedence before store precedence.
func (s *Server) pageActiveWork(lookup *activeWorkLookup) func(session.Info) string {
	var byStore []map[string]string
	failed := -1
	return func(info session.Info) string {
		if byStore == nil {
			st := s.state.Stores()
			stores, names := activeBeadSearchScope(workStoresByName(st, s.state.CityName()), s.loadCacheColdRigs(), "")
			byStore = make([]map[string]string, 0, len(names))
			for _, name := range names {
				rows, ok := lookup.list(s.state, st, name, stores[name], beads.ListQuery{Status: "in_progress", Sort: beads.SortCreatedDesc})
				if !ok {
					failed = len(byStore)
					break
				}
				first := make(map[string]string)
				for _, row := range rows {
					if row.Assignee != "" && first[row.Assignee] == "" {
						first[row.Assignee] = row.ID
					}
				}
				byStore = append(byStore, first)
			}
		}
		seen := make(map[string]bool, 4)
		for _, identity := range []string{info.ID, info.SessionName, info.Alias, info.Template} {
			identity = strings.TrimSpace(identity)
			if identity == "" || seen[identity] {
				continue
			}
			seen[identity] = true
			for _, first := range byStore {
				if id := first[identity]; id != "" {
					return id
				}
			}
			if failed >= 0 {
				return "" // An unread store could hold this higher-priority identity.
			}
		}
		return ""
	}
}

// enrichSessionResponseWithKeyedPaths accepts an optional page-level map of
// exact transcript paths. A non-nil map is authoritative, including misses,
// so list callers can batch Codex discovery once instead of scanning per row.
func (s *Server) enrichSessionResponseWithKeyedPaths(resp *sessionResponse, info session.Info, cfg *config.City, runtimeHandle any, wantPeek bool, activeWork *activeWorkLookup, allowWorkdirTranscriptDiscovery bool, peekLines int, keyedTranscriptPaths map[string]string, pageWork func(session.Info) string) {
	if info.Closed || runtimeHandle == nil {
		return
	}
	// running reports the runtime in every open state: a start-pending or
	// draining session can have a live agent, and a client checking for
	// quiescence must see it. It is the runtime probe, the same one for every
	// endpoint, never the worker phase: that phase is derived from the
	// lifecycle state, so a start-pending or creating session reads
	// "starting" before any agent process exists, and the single-session read
	// would claim a runtime the list endpoints do not see. The rest of the
	// enrichment is for active sessions only.
	resp.Running = sessionRuntimeRunning(s.state.SessionProvider(), info.SessionName)
	if info.State != session.StateActive {
		return
	}

	// Active bead: search rig stores for in_progress work assigned to the
	// concrete session first, then fall back to alias/runtime/session names.
	// Alias inclusion preserves compatibility with role flows that assign
	// by alias (e.g., mayor, sky, wolf) until all assigners migrate to the
	// concrete session ID.
	//
	// Search all rig stores for concrete session ownership first, then fall
	// back to alias/runtime/session names for older assigners.
	// A previous fix accidentally passed info.Alias as the first positional
	// (rig) argument, which silently narrowed the search to a rig named after
	// the alias — so alias-assigned work still disappeared from ActiveBead.
	switch {
	case pageWork != nil:
		resp.ActiveBead = pageWork(info)
	case activeWork == nil:
		resp.ActiveBead = s.findLiveActiveBeadForAssignees("", info.ID, info.SessionName, info.Alias, info.Template)
	default:
		resp.ActiveBead = s.findActiveBeadForAssignees(activeWork, "", info.ID, info.SessionName, info.Alias, info.Template)
	}

	// Peek preview (opt-in, only when running). peekLines=0 means "use
	// default" so existing callers that omit the query param keep the
	// historical 5-line preview.
	if wantPeek && resp.Running {
		if peekHandle := s.sessionPeekHandle(runtimeHandle, info); peekHandle != nil {
			lines := peekLines
			if lines <= 0 {
				lines = defaultSessionPeekLines
			}
			if output, err := peekHandle.Peek(context.Background(), lines); err == nil {
				resp.LastOutput = output
			}
		}
	}

	s.applySessionModelContext(resp, info, cfg, allowWorkdirTranscriptDiscovery, keyedTranscriptPaths)
	if resp.Running {
		published, sp := configuredProgramStatusMode(cfg), s.state.SessionProvider()
		ps := programStatusUnder(published, sp, info.SessionName)
		shadowObservation(published, sp, ps, info.SessionName, info.ID, session.ProviderFamilyFromInfo(info, ""), resp.Activity)
		obs := observeProgram(ps, resp.Activity)
		resp.ProgramStatus, resp.Activity, resp.ActivitySource = obs.status, obs.activity, obs.activitySource
	}
}

// sessionPeekHandle resolves the peek handle for an active session from its
// runtime handle. It returns nil when none is usable (unsupported handle type,
// missing bead store, or a worker lookup error). A bare runtime provider is
// resolved to the session's worker handle only here, when a peek is wanted.
func (s *Server) sessionPeekHandle(runtimeHandle any, info session.Info) worker.PeekHandle {
	switch v := runtimeHandle.(type) {
	case worker.Handle:
		return v
	case sessionResponseHandle:
		return v
	case runtime.Provider:
		store := s.state.Stores().Sessions()
		if store == (beads.SessionStore{}) {
			return nil
		}
		resolved, err := s.workerHandleForSession(store, info.ID)
		if err != nil {
			return nil
		}
		return resolved
	default:
		return nil
	}
}

// applySessionModelContext fills the best-effort model and context-occupancy
// fields on a running session response from its transcript tail metadata.
func (s *Server) applySessionModelContext(resp *sessionResponse, info session.Info, cfg *config.City, allowWorkdirTranscriptDiscovery bool, keyedTranscriptPaths map[string]string) {
	if !resp.Running || info.WorkDir == "" {
		return
	}
	workDir := info.WorkDir
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	factory, err := s.workerFactory(s.state.Stores().Sessions())
	if err != nil {
		return
	}
	// Prefer session-key lookup to avoid cross-reading another session's transcript.
	provider := info.Provider
	if strings.TrimSpace(provider) == "" && cfg != nil {
		if isControlDispatcherSession(info, cfg) {
			// The control dispatcher runs no model, so it writes no
			// transcript: one found in its work dir is another session's.
			return
		}
		provider, _ = resolveProviderInfo(provider, cfg)
	}
	transcriptProvider := session.ProviderFamilyFromInfo(info, provider)
	sessionFile := s.resolveSessionTranscriptFile(info, workDir, transcriptProvider, factory, allowWorkdirTranscriptDiscovery, keyedTranscriptPaths)
	if sessionFile == "" {
		return
	}
	meta, err := factory.TailMetaForProvider(transcriptProvider, sessionFile)
	if err != nil || meta == nil {
		return
	}
	resp.Model = meta.Model
	if meta.ContextUsage != nil {
		resp.ContextPct = &meta.ContextUsage.Percentage
		resp.ContextWindow = &meta.ContextUsage.ContextWindow
	}
	resp.Activity = meta.Activity
}

// resolveSessionTranscriptFile picks the exact transcript file for one session.
// Get/create callers allow same-workdir discovery; list callers pass a
// pre-batched keyed map where a missing entry is an authoritative miss.
func (s *Server) resolveSessionTranscriptFile(info session.Info, workDir, transcriptProvider string, factory *worker.Factory, allowWorkdirTranscriptDiscovery bool, keyedTranscriptPaths map[string]string) string {
	switch {
	case allowWorkdirTranscriptDiscovery:
		return factory.DiscoverTranscript(transcriptProvider, workDir, info.SessionKey)
	case keyedTranscriptPaths != nil:
		return keyedTranscriptPaths[info.ID]
	default:
		// Defensive exact-attribution path for a not-yet-existing caller that
		// wants keyed telemetry without a prebuilt page map. No current handler
		// reaches this branch: list callers pass a non-nil keyed map and
		// get/create callers pass allowWorkdirTranscriptDiscovery=true. It is
		// kept so any future caller resolves one exact session instead of
		// silently getting "", and never falls back to a same-workdir file.
		lookupInfo := info
		lookupInfo.WorkDir = workDir
		return session.ResolveKeyedTranscriptPath(lookupInfo, s.sessionLogPaths())
	}
}

// handleSessionPatch handles PATCH /v0/session/{id}. Title and alias are mutable.
func (s *Server) handleSessionPatch(w http.ResponseWriter, r *http.Request) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "no bead store configured")
		return
	}

	id, err := s.resolveSessionIDWithConfig(store, r.PathValue("id"))
	if err != nil {
		writeResolveError(w, err)
		return
	}

	var body map[string]any
	if decErr := decodeBody(r, &body); decErr != nil {
		writeError(w, http.StatusBadRequest, "invalid", decErr.Error())
		return
	}

	// Reject any field other than "title" or "alias".
	for key := range body {
		if key != "title" && key != "alias" {
			writeError(w, http.StatusForbidden, "forbidden",
				fmt.Sprintf("field %q is immutable on sessions; only 'title' and 'alias' can be patched", key))
			return
		}
	}

	var titlePtr *string
	if rawTitle, ok := body["title"]; ok {
		title, isString := rawTitle.(string)
		if !isString || strings.TrimSpace(title) == "" {
			writeError(w, http.StatusBadRequest, "invalid", "title must be a non-empty string")
			return
		}
		titlePtr = &title
	}

	var aliasPtr *string
	if rawAlias, ok := body["alias"]; ok {
		alias, isString := rawAlias.(string)
		if !isString {
			writeError(w, http.StatusBadRequest, "invalid", "alias must be a string")
			return
		}
		aliasPtr = &alias
	}
	if titlePtr == nil && aliasPtr == nil {
		writeError(w, http.StatusBadRequest, "invalid", "at least one of 'title' or 'alias' is required")
		return
	}

	// Validate through the session front door: the codec stays confined inside
	// Store.Get, so no raw session bead is cracked in the handler. A present-but-
	// non-session bead yields ErrSessionNotFound → the existing "not a session"
	// 400; an absent id stays on the beads.ErrNotFound chain → 404.
	sessFront := session.NewStore(store)
	info, err := sessFront.Get(id)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			writeError(w, http.StatusBadRequest, "invalid", id+" is not a session")
			return
		}
		writeStoreError(w, err)
		return
	}
	// Preserve the empty-type heal RepairEmptyType performed on the raw bead.
	if info.Type == "" {
		sessFront.RepairTypeBestEffort(id)
	}

	catalog, err := s.workerSessionCatalog(store)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	updateFn := func() error {
		return catalog.UpdatePresentation(id, titlePtr, aliasPtr)
	}
	if aliasPtr != nil {
		// agent_name comes off the persisted Info from the front door — the
		// controller-managed-alias gate; the codec projection of the persisted
		// agent_name field, with no raw bead in the handler's hands.
		if strings.TrimSpace(info.AgentName) != "" {
			writeError(w, http.StatusForbidden, "forbidden", "alias is controller-managed for this session")
			return
		}
		if err := session.WithCitySessionAliasLock(s.state.CityPath(), *aliasPtr, func() error {
			if err := session.EnsureAliasAvailableWithConfig(store, s.state.Config(), *aliasPtr, id); err != nil {
				return err
			}
			return updateFn()
		}); err != nil {
			writeSessionManagerError(w, err)
			return
		}
	} else if err := updateFn(); err != nil {
		writeSessionManagerError(w, err)
		return
	}

	// Re-fetch to get updated state.
	info, pr, err := sessionGetEnriched(session.NewStore(store), s.sessionManager(store), id)
	if err != nil {
		writeSessionManagerError(w, err)
		return
	}
	presp := sessionResponseWithReason(info, pr, s.state.Config(), s.state.SessionProvider(), strings.TrimSpace(s.state.CityPath()) != "")
	writeJSON(w, http.StatusOK, presp)
}

func resolveProviderForSessionOptions(info session.Info, metadata map[string]string, cfg *config.City) (*config.ResolvedProvider, error) {
	if cfg == nil {
		return nil, fmt.Errorf("no config")
	}
	agent, agentFound := findAgent(cfg, info.Template)
	if session.UseAgentTemplateForProviderResolution(legacySessionKind(metadata), metadata, info.Provider, agent.Provider, agentFound) {
		if !agentFound {
			return nil, fmt.Errorf("agent template %q not found", info.Template)
		}
		return config.ResolveProvider(&agent, &cfg.Workspace, cfg.Providers, exec.LookPath)
	}
	var lastErr error
	for _, providerName := range []string{info.Provider, info.Template} {
		providerName = strings.TrimSpace(providerName)
		if providerName == "" {
			continue
		}
		rp, err := config.ResolveProvider(&config.Agent{Provider: providerName}, &cfg.Workspace, cfg.Providers, exec.LookPath)
		if err == nil {
			return rp, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("provider for session %q not found", info.ID)
}
