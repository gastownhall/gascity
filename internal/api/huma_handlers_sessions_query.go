package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"

	"github.com/gastownhall/gascity/internal/api/apierr"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sessionlog"
	"github.com/gastownhall/gascity/internal/worker"
	"golang.org/x/sync/errgroup"
)

// Query-side session handlers (list, get, transcript, pending, agent-list,
// agent-get). Split out of huma_handlers_sessions.go to isolate read-side
// logic from mutations and streaming.

func (s *Server) humaHandleSessionList(ctx context.Context, input *SessionListInput) (*SessionListOutput, error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}
	// Validate the cursor before the read-model listing and per-session
	// runtime enrichment — a garbage cursor gets its 400 without paying the
	// full probe cost (matching the convoy and mail handlers).
	seek, err := keysetSeek(input.Cursor)
	if err != nil {
		return nil, err
	}
	mgr := s.sessionManager(store)
	cfg := s.state.Config()

	listings, partialErrors, err := sessionReadModelListings(session.NewStore(store), input.State)
	if err != nil {
		return nil, apierr.Internal.Msg(err.Error())
	}
	sessions, responseByID := filterEnrichReadModel(mgr, listings, input.State, input.Template)

	// Unified page contract (S4): default 100 like every other keyset list.
	// The offset-cursor era defaulted sessions to the 1000-row server cap;
	// truncated responses now always mint next_cursor, so a default-size
	// fetch of a large fleet is walkable instead of silently oversized.
	limit := defaultPaginationLimit
	if input.Limit > 0 {
		limit = input.Limit
		if limit > maxPaginationLimit {
			limit = maxPaginationLimit
		}
	}

	// The read model returns sessions in the canonical (created_at DESC, id
	// DESC) total order. Resolve the page before runtime/transcript enrichment:
	// Codex exact-key lookup can probe bounded date directories, so off-page
	// rows must not pay that I/O on every dashboard poll. The keyset boundary is
	// compared and minted from the UNDERLYING session times (sessions[i]),
	// never the response's RFC3339-formatted string, so sub-second precision
	// survives the round trip — hence the index-keyed reuse of the shared
	// helpers. Total keeps its full-match-count meaning, and a truncated
	// response always carries next_cursor — cursor-less requests previously
	// truncated silently, the #3208 defect class the bead list already fixed.
	rowIdx := make([]int, len(sessions))
	for i := range rowIdx {
		rowIdx[i] = i
	}
	infoKey := func(i int) keysetKey {
		return keysetKey{CreatedAt: sessions[i].CreatedAt, ID: sessions[i].ID}
	}
	pageIdx, total, hasMore := resolveKeysetPage(rowIdx, infoKey, seek, limit)
	nextCursor := mintKeysetNextCursor(pageIdx, infoKey, hasMore)

	wantPeek := input.Peek
	hasDeferredQueue := strings.TrimSpace(s.state.CityPath()) != ""
	pageSessions := make([]session.Info, len(pageIdx))
	for j, i := range pageIdx {
		pageSessions[j] = sessions[i]
	}
	keyedTranscriptPaths := session.ResolveKeyedTranscriptPaths(sessionTranscriptLookupCandidates(pageSessions), s.sessionLogPaths(), sessionTranscriptProviderFallback(cfg))
	page := make([]sessionResponse, len(pageSessions))
	activeWork := s.newActiveWorkLookup(ctx)
	for j, sess := range pageSessions {
		page[j] = sessionResponseWithReason(sess, responseByID[sess.ID], cfg, s.state.SessionProvider(), hasDeferredQueue)
		s.enrichSessionResponseWithKeyedPaths(&page[j], sess, cfg, s.runtimeSessionResponseHandle(sess), wantPeek, activeWork, false, 0, keyedTranscriptPaths)
	}
	if input.WakeReasons {
		s.setSessionListWakeReasons(page, pageSessions, listings)
	}
	freshness := cacheAgeSeconds(store)
	return &SessionListOutput{
		Index:        index,
		CacheAgeS:    freshness.ageS,
		CacheRefresh: freshness.refresh,
		Body: ListBodySessionResponse{
			ListBody: ListBody[sessionResponse]{
				Items:         page,
				Total:         total,
				NextCursor:    nextCursor,
				Partial:       len(partialErrors) > 0,
				PartialErrors: partialErrors,
			},
			ActiveWorkErrors: activeWork.failures(),
		},
	}, nil
}

// setSessionListWakeReasons fills each page row's wake_reasons from the
// State's SessionListWakeReasoner, asked once for the whole page. A State
// without the capability leaves them unset.
func (s *Server) setSessionListWakeReasons(page []sessionResponse, pageSessions []session.Info, listings []session.ListedSession) {
	reasoner, ok := s.state.(SessionListWakeReasoner)
	if !ok || len(pageSessions) == 0 {
		return
	}
	onPage := make(map[string]bool, len(pageSessions))
	for _, sess := range pageSessions {
		onPage[sess.ID] = true
	}
	persisted := make(map[string]session.Info, len(pageSessions))
	for _, listing := range listings {
		if onPage[listing.Info.ID] {
			persisted[listing.Info.ID] = listing.Info
		}
	}
	reasons := reasoner.SessionListWakeReasons(pageSessions, persisted)
	for j := range page {
		page[j].WakeReasons = reasons[page[j].ID]
	}
}

// --- Session Get ---

// resolveSessionGetID picks the resolver for GET /session/{id}. With exact_id
// the identifier is a durable bead id by the caller's own claim, so the read is
// the single store.Get of session.ResolveSessionIDByExactID (which finds closed
// sessions too) and a miss is a 404 straight away. Without it the full target
// ladder runs — configured name, live, path alias, closed — whose closed-
// inclusive steps scan the closed session population by metadata; that is what a
// caller holding a durable id (the dashboard's run detail, one read per retired
// seat on every render) must never pay for a miss. With peek_strict the live-
// session ladder runs instead, as for gc session peek's local path: a closed
// session is found only by its exact bead id.
func (s *Server) resolveSessionGetID(store beads.SessionStore, input *SessionGetInput) (string, error) {
	if input.ExactID {
		return session.ResolveSessionIDByExactID(store, input.ID)
	}
	if input.PeekStrict {
		return s.resolveSessionIDWithConfig(store, input.ID)
	}
	return s.resolveSessionIDAllowClosedWithConfig(store, input.ID)
}

// humaHandleSessionGet is the Huma-typed handler for GET /v0/session/{id}.

func (s *Server) humaHandleSessionGet(ctx context.Context, input *SessionGetInput) (*IndexOutput[sessionResponse], error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}
	mgr := s.sessionManager(store)
	cfg := s.state.Config()
	sp := s.state.SessionProvider()

	id, err := s.resolveSessionGetID(store, input)
	if err != nil {
		return nil, humaResolveError(err)
	}
	info, pr, err := sessionGetEnriched(session.NewStore(store), mgr, id)
	if err != nil {
		return nil, humaSessionManagerError(err)
	}
	var strictOutput string
	if input.PeekStrict {
		handle, handleErr := s.workerHandleForSession(store, id)
		if handleErr != nil {
			return nil, humaSessionManagerError(fmt.Errorf("peeking session %s: %w", id, handleErr))
		}
		strictOutput, err = strictSessionPeek(ctx, handle, id, input.PeekLines)
		if err != nil {
			return nil, err
		}
	}
	wantPeek := input.Peek && !input.PeekStrict
	resp := sessionResponseWithReason(info, pr, cfg, s.state.SessionProvider(), strings.TrimSpace(s.state.CityPath()) != "")
	s.enrichSessionResponse(&resp, info, cfg, sp, wantPeek, nil, true, input.PeekLines)
	if input.PeekStrict {
		resp.LastOutput = strictOutput
	}
	if len(s.conversationLaneKinds()) > 0 {
		resp.Turn = s.observedSessionTurn(id, info.Generation)
	}
	freshness := cacheAgeSeconds(store)
	return &IndexOutput[sessionResponse]{
		Index:        index,
		CacheAgeS:    freshness.ageS,
		CacheRefresh: freshness.refresh,
		Body:         resp,
	}, nil
}

// --- Session Create ---

// humaHandleSessionCreate is the Huma-typed handler for POST /v0/sessions.

func (s *Server) humaHandleSessionTranscript(ctx context.Context, input *SessionTranscriptInput) (*IndexOutput[sessionTranscriptGetResponse], error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}

	id, err := s.resolveSessionIDAllowClosedWithConfig(store, input.ID)
	if err != nil {
		return nil, humaResolveError(err)
	}

	mgr := s.sessionManager(store)
	info, err := mgr.Get(id)
	if err != nil {
		return nil, humaSessionManagerError(err)
	}

	path, err := mgr.TranscriptPath(id, s.sessionLogPaths())
	if err != nil {
		return nil, humaSessionManagerError(err)
	}

	wantRaw := input.Format == "raw"
	wantStructured := input.Format == "structured"
	before := strings.TrimSpace(input.Before)
	after := strings.TrimSpace(input.After)
	if before != "" && after != "" {
		return nil, apierr.ValidationFailed.Msg("before and after are mutually exclusive")
	}
	if path == "" {
		if cursorErr := transcriptCursorAbsentError(before, after); cursorErr != nil {
			return nil, transcriptCursorInvalidatedProblem(cursorErr, "reading session log")
		}
	}

	if path != "" {
		// Compactions() returns (n, provided). When the client omitted
		// ?tail the transcript endpoint has historically returned all
		// entries, so default to 0 (sessionlog's "no pagination"
		// sentinel) rather than 1 compaction.
		tail, _ := input.Compactions()
		handle, handleErr := s.workerHandleForSession(store, id)
		if handleErr != nil {
			return nil, humaSessionManagerError(handleErr)
		}

		if wantStructured {
			history, historyErr := handle.History(worker.WithoutOperationEvents(ctx), worker.HistoryRequest{
				TailCompactions: tail,
				BeforeEntryID:   before,
				AfterEntryID:    after,
			})
			if historyErr != nil {
				if errors.Is(historyErr, worker.ErrHistoryUnavailable) {
					return s.structuredTranscriptFallback(index, info, input.IncludeThinking)
				}
				if problem := transcriptCursorInvalidatedProblem(historyErr, "reading session history"); problem != nil {
					return nil, problem
				}
				return nil, apierr.Internal.Msg("reading session history: " + historyErr.Error())
			}
			messages, _ := historySnapshotStructuredMessages(history, input.IncludeThinking)
			projection := structuredSnapshotProjection(SessionStreamStructuredMessageEvent{
				ID:                 info.ID,
				Template:           info.Template,
				Provider:           info.Provider,
				Format:             "structured",
				SchemaVersion:      sessionStructuredSchemaVersion,
				History:            structuredHistoryFromSnapshot(history),
				StructuredMessages: messages,
				Pagination:         history.Pagination,
			}, input.IncludeThinking)
			body := structuredTranscriptResponseFromEvent(projection)
			body.ProviderSessionID = strings.TrimSpace(history.ProviderSessionID)
			if observed := history.Generation.ObservedAt; !observed.IsZero() {
				written := observed.UTC()
				body.TranscriptLastEntryAt = &written
			}
			return &IndexOutput[sessionTranscriptGetResponse]{
				Index: index,
				Body:  body,
			}, nil
		}

		if wantRaw {
			transcript, err := handle.Transcript(ctx, worker.TranscriptRequest{
				TailCompactions: tail,
				BeforeEntryID:   before,
				AfterEntryID:    after,
				Raw:             true,
			})
			if err != nil {
				if problem := transcriptCursorInvalidatedProblem(err, "reading session log"); problem != nil {
					return nil, problem
				}
				return nil, apierr.Internal.Msg("reading session log: " + err.Error())
			}
			return &IndexOutput[sessionTranscriptGetResponse]{
				Index: index,
				Body: sessionTranscriptGetResponse{
					ID:         info.ID,
					Template:   info.Template,
					Provider:   info.Provider,
					Format:     "raw",
					Messages:   rawMessagesField(wrapRawFrameBytes(transcript.RawMessages)),
					Pagination: transcript.Session.Pagination,
				}.withTranscriptSource(transcript),
			}, nil
		}

		transcript, err := handle.Transcript(ctx, worker.TranscriptRequest{
			TailCompactions: tail,
			BeforeEntryID:   before,
			AfterEntryID:    after,
		})
		if err != nil {
			if problem := transcriptCursorInvalidatedProblem(err, "reading session log"); problem != nil {
				return nil, problem
			}
			return nil, apierr.Internal.Msg("reading session log: " + err.Error())
		}
		sess := transcript.Session

		turns := make([]outputTurn, 0, len(sess.Messages))
		for _, entry := range sess.Messages {
			turn := entryToTurn(entry)
			if turn.Text == "" {
				continue
			}
			turns = append(turns, turn)
		}
		return &IndexOutput[sessionTranscriptGetResponse]{
			Index: index,
			Body: sessionTranscriptGetResponse{
				ID:         info.ID,
				Template:   info.Template,
				Provider:   info.Provider,
				Format:     "conversation",
				Turns:      turns,
				Pagination: sess.Pagination,
			}.withTranscriptSource(transcript),
		}, nil
	}

	if wantStructured {
		return s.structuredTranscriptFallback(index, info, input.IncludeThinking)
	}

	if wantRaw {
		return &IndexOutput[sessionTranscriptGetResponse]{
			Index: index,
			Body: sessionTranscriptGetResponse{
				ID:       info.ID,
				Template: info.Template,
				Provider: info.Provider,
				Format:   "raw",
				Messages: rawMessagesField(nil),
			},
		}, nil
	}

	if info.State == session.StateActive && s.state.SessionProvider().IsRunning(info.SessionName) {
		output, peekErr := s.state.SessionProvider().Peek(info.SessionName, 100)
		if peekErr != nil {
			return nil, apierr.Internal.Msg(peekErr.Error())
		}
		turns := []outputTurn{}
		if output != "" {
			turns = append(turns, outputTurn{Role: "output", Text: output})
		}
		return &IndexOutput[sessionTranscriptGetResponse]{
			Index: index,
			Body: sessionTranscriptGetResponse{
				ID:       info.ID,
				Template: info.Template,
				Provider: info.Provider,
				Format:   "text",
				Turns:    turns,
			},
		}, nil
	}

	return &IndexOutput[sessionTranscriptGetResponse]{
		Index: index,
		Body: sessionTranscriptGetResponse{
			ID:       info.ID,
			Template: info.Template,
			Provider: info.Provider,
			Format:   "conversation",
			Turns:    []outputTurn{},
		},
	}, nil
}

// structuredTranscriptFallback builds the degraded structured transcript from
// info when no structured history is available. index is the caller's
// handler-entry capture, taken before info was read, so it never covers an
// event the body does not reflect. A running session reports unknown
// activity: pane output alone does not show whether the agent is mid-turn.
func (s *Server) structuredTranscriptFallback(index uint64, info session.Info, includeThinking bool) (*IndexOutput[sessionTranscriptGetResponse], error) {
	activity := string(worker.TailActivityIdle)
	output := ""
	if info.State == session.StateActive && s.state.SessionProvider().IsRunning(info.SessionName) {
		activity = string(worker.TailActivityUnknown)
		peekOutput, peekErr := s.state.SessionProvider().Peek(info.SessionName, 100)
		if peekErr != nil {
			return nil, apierr.Internal.Msg("peeking session: " + peekErr.Error())
		}
		output = peekOutput
	}
	projection := structuredSnapshotProjection(SessionStreamStructuredMessageEvent{
		ID:                 info.ID,
		Template:           info.Template,
		Provider:           info.Provider,
		Format:             "structured",
		SchemaVersion:      sessionStructuredSchemaVersion,
		History:            structuredFallbackHistory(info, activity),
		StructuredMessages: structuredFallbackMessages(info.ID, info.Provider, output),
	}, includeThinking)
	return &IndexOutput[sessionTranscriptGetResponse]{
		Index: index,
		Body:  structuredTranscriptResponseFromEvent(projection),
	}, nil
}

// --- Session Pending ---

// humaHandleSessionPending is the Huma-typed handler for GET /v0/session/{id}/pending.

func (s *Server) humaHandleSessionPending(_ context.Context, input *SessionIDInput) (*IndexOutput[sessionPendingResponse], error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}

	id, err := s.resolveSessionIDWithConfig(store, input.ID)
	if err != nil {
		return nil, humaResolveError(err)
	}

	if b, bErr := store.Get(id); bErr == nil && b.Metadata["state"] == "creating" {
		return &IndexOutput[sessionPendingResponse]{
			Index: index,
			Body:  sessionPendingResponse{Supported: false},
		}, nil
	}

	mgr := s.sessionManager(store)
	pending, supported, err := mgr.Pending(id)
	if err != nil {
		return nil, humaSessionManagerError(err)
	}
	return &IndexOutput[sessionPendingResponse]{
		Index: index,
		Body: sessionPendingResponse{
			Supported: supported,
			Pending:   pending,
		},
	}, nil
}

// --- City Pending Aggregate ---

// cityPendingProbeConcurrency bounds the city pending aggregate's per-session
// probe fan-out so a many-session city neither serializes expensive runtime
// probes nor floods the provider with unbounded concurrent captures.
const cityPendingProbeConcurrency = 8

// cityPendingProbeRow is one probed session and its pending-probe outcome.
type cityPendingProbeRow struct {
	info      session.Info
	pending   *runtime.PendingInteraction
	supported bool
	err       error
}

// cityPendingSnapshot is one pass over the city's probe set: every session
// probed, in deterministic order, plus the listing's own partial errors.
// listingPartial means the session listing itself was incomplete, so a session
// missing from rows may still exist.
type cityPendingSnapshot struct {
	rows           []cityPendingProbeRow
	listingErrors  []string
	listingPartial bool
}

// probeCityPending probes every session that could be holding a pending
// decision. It backs GET /v0/city/{cityName}/pending. The controller's
// pending-interaction lane (cmd/gc pending_interaction_lane.go), which
// publishes session.pending transitions, probes the same active set through
// the same runtime detector.
//
// The probe set is active sessions plus legacy empty-state ("none") beads,
// which the codebase treats as active for upgrade/bootstrap cities (see
// resolveLiveSessionByPathAlias in session_resolution.go and the
// StateNone->StateActive normalization in session/manager.go). A live runtime
// predating the state-metadata field can still hold a PendingInteraction, so
// it must be probed too. Asleep, draining, creating, and closed beads stay
// excluded: they have no live runtime that could be holding a pending
// decision. Pending() itself degrades gracefully (runtime-gone -> no pending),
// so over-including a dormant empty-state bead is harmless.
func (s *Server) probeCityPending() (cityPendingSnapshot, error) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return cityPendingSnapshot{}, errNoSessionsStore
	}
	mgr := s.sessionManager(store)

	infos, partialErrors, err := sessionReadModelInfos(session.NewStore(store))
	if err != nil {
		return cityPendingSnapshot{}, err
	}
	// ListFromInfos takes a comma-separated state filter; StateNone is the empty
	// string, so this resolves to "active," — both states, closed beads still
	// excluded by the status guard (sessionMatchesFiltersInfo).
	stateFilter := strings.Join([]string{string(session.StateActive), string(session.StateNone)}, ",")
	sessions := mgr.ListFromInfos(infos, stateFilter, "")

	// Probe sessions concurrently with bounded fan-out. Pending() can be
	// expensive per session (e.g. a tmux pane capture), so probing a
	// many-session city sequentially adds avoidable latency and provider load;
	// the limit keeps a large city from spawning an unbounded probe storm.
	// PendingByName reuses each session's already-resolved runtime name,
	// skipping the redundant per-session bead-store lookup that Pending(id)
	// would perform. Each goroutine writes its own slot in rows, so the
	// result stays in session order regardless of probe completion order.
	rows := make([]cityPendingProbeRow, len(sessions))
	group := new(errgroup.Group)
	group.SetLimit(cityPendingProbeConcurrency)
	for i, sess := range sessions {
		group.Go(func() error {
			pending, supported, pErr := mgr.PendingByName(sess.SessionName)
			rows[i] = cityPendingProbeRow{info: sess, pending: pending, supported: supported, err: pErr}
			return nil
		})
	}
	_ = group.Wait()

	return cityPendingSnapshot{
		rows:           rows,
		listingErrors:  partialErrors,
		listingPartial: len(partialErrors) > 0,
	}, nil
}

// errNoSessionsStore reports a city with no session bead store configured.
var errNoSessionsStore = errors.New("no bead store configured")

// humaHandleCityPending is the Huma-typed handler for GET
// /v0/city/{cityName}/pending. It returns the snapshot of active sessions
// currently awaiting a human decision by probing each active session's
// PendingInteraction via the session manager — the city-wide poll-based
// complement to the per-session GET .../session/{id}/pending endpoint, the
// per-session SSE pending frame, and the session.pending /
// session.pending_cleared events on the city event stream. Per-session probe
// failures are surfaced as Partial/PartialErrors rather than failing the whole
// aggregate, so one gone runtime session does not blind the operator to the
// rest.
func (s *Server) humaHandleCityPending(_ context.Context, _ *CityPendingInput) (*ListOutput[cityPendingEntry], error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}
	snap, err := s.probeCityPending()
	if err != nil {
		return nil, apierr.Internal.Msg(err.Error())
	}

	partialErrors := snap.listingErrors
	entries := make([]cityPendingEntry, 0, len(snap.rows))
	for _, row := range snap.rows {
		if row.err != nil {
			partialErrors = append(partialErrors, fmt.Sprintf("session %s: %v", row.info.ID, row.err))
			continue
		}
		if !row.supported || row.pending == nil {
			continue
		}
		entries = append(entries, cityPendingEntry{
			SessionID: row.info.ID,
			RequestID: row.pending.RequestID,
			Kind:      row.pending.Kind,
		})
	}

	freshness := cacheAgeSeconds(store)
	return &ListOutput[cityPendingEntry]{
		Index:        index,
		CacheAgeS:    freshness.ageS,
		CacheRefresh: freshness.refresh,
		Body: ListBody[cityPendingEntry]{
			Items:         entries,
			Total:         len(entries),
			Partial:       len(partialErrors) > 0,
			PartialErrors: partialErrors,
		},
	}, nil
}

// --- Session Patch ---

// humaHandleSessionPatch is the Huma-typed handler for PATCH /v0/session/{id}.

func (s *Server) humaHandleSessionAgentList(_ context.Context, input *SessionIDInput) (*IndexOutput[sessionAgentListResponse], error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}

	id, err := s.resolveSessionIDAllowClosedWithConfig(store, input.ID)
	if err != nil {
		return nil, humaResolveError(err)
	}

	mgr := s.sessionManager(store)
	logPath, err := mgr.TranscriptPath(id, s.sessionLogPaths())
	if err != nil {
		return nil, humaSessionManagerError(err)
	}
	if logPath == "" {
		return &IndexOutput[sessionAgentListResponse]{
			Index: index,
			Body:  sessionAgentListResponse{Agents: []sessionlog.AgentMapping{}},
		}, nil
	}

	mappings, err := sessionlog.FindAgentMappings(logPath)
	if err != nil {
		log.Printf("gc api: session %s agent mapping failed for %s: %v", id, logPath, err)
		return nil, apierr.Internal.Msg("failed to list agents")
	}
	if mappings == nil {
		mappings = []sessionlog.AgentMapping{}
	}
	return &IndexOutput[sessionAgentListResponse]{
		Index: index,
		Body:  sessionAgentListResponse{Agents: mappings},
	}, nil
}

// --- Session Agent Get ---

// humaHandleSessionAgentGet is the Huma-typed handler for GET /v0/session/{id}/agents/{agentId}.

func (s *Server) humaHandleSessionAgentGet(_ context.Context, input *SessionAgentGetInput) (*IndexOutput[sessionAgentGetResponse], error) {
	index := s.latestIndex()
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil, apierr.ServiceUnavailable.Msg("no bead store configured")
	}

	id, err := s.resolveSessionIDAllowClosedWithConfig(store, input.ID)
	if err != nil {
		return nil, humaResolveError(err)
	}

	if input.AgentID == "" {
		return nil, apierr.InvalidRequest.Msg("agentId is required")
	}
	if err := sessionlog.ValidateAgentID(input.AgentID); err != nil {
		return nil, apierr.InvalidRequest.Msg(err.Error())
	}

	mgr := s.sessionManager(store)
	logPath, err := mgr.TranscriptPath(id, s.sessionLogPaths())
	if err != nil {
		return nil, humaSessionManagerError(err)
	}
	if logPath == "" {
		return nil, apierr.SessionNotFound.Msg("no transcript found for session " + id)
	}

	agentSession, err := sessionlog.ReadAgentSession(logPath, input.AgentID)
	if err != nil {
		if errors.Is(err, sessionlog.ErrAgentNotFound) {
			return nil, apierr.AgentNotFound.Msg("agent not found")
		}
		return nil, apierr.Internal.Msg("failed to read agent transcript")
	}

	return &IndexOutput[sessionAgentGetResponse]{
		Index: index,
		Body: sessionAgentGetResponse{
			Messages: agentSession.RawPayloads(),
			Status:   agentSession.Status,
		},
	}, nil
}

// --- Session Stream (SSE) ---

// sessionStreamState holds the state resolved by checkSessionStream that
// streamSession needs. The Huma input caches it per request so the stream
// body can reuse the initial History/State resolution instead of reloading
// the transcript before the first byte is written.
type sessionStreamState struct {
	info       session.Info
	handle     worker.Handle
	history    *worker.HistorySnapshot
	historyReq worker.HistoryRequest
	hasHistory bool
	running    bool
}

// withTranscriptSource is r with its source fields set from the transcript
// that was read: the provider session id it
// records and when its file was last written. A failed stat leaves the time
// out and is logged without the path; the transcript itself was read.
func (r sessionTranscriptGetResponse) withTranscriptSource(transcript *worker.TranscriptResult) sessionTranscriptGetResponse {
	if transcript == nil {
		return r
	}
	if transcript.Session != nil {
		r.ProviderSessionID = strings.TrimSpace(transcript.Session.ID)
	}
	path := strings.TrimSpace(transcript.TranscriptPath)
	if path == "" {
		return r
	}
	info, err := os.Stat(path)
	if err != nil {
		// Neither the path nor err (which embeds it) is logged: a transcript
		// path carries user and project directory names.
		log.Printf("gc api: session %s: transcript last-write time unavailable (file missing: %t); transcript_last_entry_at omitted", r.ID, errors.Is(err, fs.ErrNotExist))
		return r
	}
	written := info.ModTime().UTC()
	r.TranscriptLastEntryAt = &written
	return r
}

// resolveSessionStream is the shared resolution logic used by both the
// precheck and the stream callback. It returns the resolved state or an
// error suitable for HTTP response.
