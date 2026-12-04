package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gastownhall/gascity/internal/api/apierr"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// Session handler shared helpers. Handler methods now live in
// huma_handlers_sessions_query.go, _command.go, and _stream.go.

// --- Huma error helpers for session endpoints ---
//
// These helpers emit RFC 9457 Problem Details via Huma's error constructors.
// Messages are prefixed with a short `code: ` token (e.g. "pending_interaction:
// session has a pending interaction") so callers can still string-match on
// the semantic code while reading the typed Problem Details body.

// humaResolveError maps session.ResolveSessionID errors to Huma errors.
func humaResolveError(err error) error {
	switch {
	case errors.Is(err, session.ErrAmbiguous), errors.Is(err, errConfiguredNamedSessionConflict):
		return apierr.SessionConflict.Msg("ambiguous: " + err.Error())
	case errors.Is(err, session.ErrSessionNotFound):
		return apierr.SessionNotFound.Msg("not_found: " + err.Error())
	default:
		return apierr.Internal.Msg("internal: " + err.Error())
	}
}

// humaSessionManagerError maps session manager errors to Huma errors.

func humaSessionManagerError(err error) error {
	switch {
	case errors.Is(err, session.ErrInvalidSessionName):
		return apierr.InvalidRequest.Msg("invalid: " + err.Error())
	case errors.Is(err, session.ErrSessionNameExists):
		return apierr.SessionConflict.Msg("conflict: " + err.Error())
	case errors.Is(err, session.ErrInvalidSessionAlias):
		return apierr.InvalidRequest.Msg("invalid: " + err.Error())
	case errors.Is(err, session.ErrWorkDirCollision):
		return apierr.SessionConflict.Msg("workdir_collision: " + err.Error())
	case errors.Is(err, session.ErrWorkDirLivenessUnavailable):
		return apierr.ServiceUnavailable.Msg("workdir_liveness_unavailable: " + err.Error())
	case errors.Is(err, session.ErrSessionAliasExists):
		return apierr.SessionConflict.Msg("conflict: " + err.Error())
	case errors.Is(err, session.ErrInvalidSessionTitle):
		return apierr.InvalidRequest.Msg("invalid: " + err.Error())
	case errors.Is(err, session.ErrInteractionUnsupported):
		return apierr.NotImplemented.Msg("unsupported: " + err.Error())
	case errors.Is(err, session.ErrTurnInterruptUnsupported):
		return apierr.NotImplemented.Msg(turnInterruptUnsupportedCode + ": " + err.Error())
	case errors.Is(err, session.ErrPendingInteraction):
		return apierr.SessionConflict.Msg("pending_interaction: " + err.Error())
	case errors.Is(err, session.ErrNoPendingInteraction):
		return apierr.SessionConflict.Msg("no_pending: " + err.Error())
	case errors.Is(err, session.ErrInteractionMismatch):
		return apierr.SessionConflict.Msg("invalid_interaction: " + err.Error())
	case errors.Is(err, session.ErrConversationRetained):
		// Not retryable as is: the kept conversation's resume failed, and the
		// message names the explicit reset that starts the session fresh.
		return apierr.SessionConflict.Msg("conversation_retained: " + err.Error())
	case errors.As(err, new(*worker.LiveSubagentsError)):
		// Not retryable as is: the kill would destroy live background
		// subagents; force overrides the refusal.
		return apierr.SessionConflict.Msg("live_subagents: " + err.Error())
	case errors.Is(err, session.ErrSessionClosed), errors.Is(err, session.ErrResumeRequired), errors.Is(err, session.ErrSessionKillPending):
		return apierr.SessionConflict.Msg("conflict: " + err.Error())
	case errors.Is(err, session.ErrSessionActive), errors.Is(err, session.ErrSessionInactive):
		return apierr.SessionConflict.Msg("conflict: " + err.Error())
	case errors.Is(err, session.ErrSessionStarting):
		// Retryable: another holder (usually the controller) has the runtime lease.
		return apierr.SessionConflict.Msg("session_starting: " + err.Error())
	case errors.Is(err, session.ErrSessionStopping):
		// Retryable: the controller is stopping the runtime (drain-ack).
		return apierr.SessionConflict.Msg("session_stopping: " + err.Error())
	case errors.Is(err, session.ErrNotSession):
		return apierr.InvalidRequest.Msg("invalid: " + err.Error())
	case errors.Is(err, session.ErrIllegalTransition):
		return apierr.SessionConflict.Msg("illegal_transition: " + err.Error())
	case errors.Is(err, runtime.ErrRuntimeUnavailable):
		// Retryable: the runtime could not be observed, so nothing was done.
		return apierr.ServiceUnavailable.Msg("runtime_unavailable: " + err.Error())
	case errors.Is(err, runtime.ErrNudgeRejected):
		// The runtime refused the turn in its current state: nothing was delivered.
		return apierr.SessionConflict.Msg("nudge_rejected: " + err.Error())
	default:
		return humaStoreError(err)
	}
}

// humaStoreError maps bead store errors to Huma errors.

func humaStoreError(err error) error {
	if errors.Is(err, beads.ErrNotFound) {
		return apierr.SessionNotFound.Msg("not_found: " + err.Error())
	}
	// A store write that lost a serialization race, or ran its metadata
	// compare-and-set out of attempts, and exhausted the store's bounded retry
	// is transient, not a server fault: the transaction never committed and
	// the same request succeeds on a retry (beads.IsRetryableConflict names
	// exactly that class; ambiguous connection failures are not in it, because
	// the write may have landed). Surfacing it as 500
	// both misreports the cause and is undeclared on these routes, which
	// declare 503 (internal/api/supervisor_city_routes.go).
	if beads.IsRetryableConflict(err) {
		return apierr.StoreUnavailable.Msg("store_conflict: " + err.Error())
	}
	// A write the store committed but could not read back in time is not a
	// server fault either, and not a failure: it may have landed. Callers
	// that can settle it by a re-read (session close) already have; what
	// reaches here is unsettled, so answer the declared, retryable 503 and
	// let the client re-read or retry an idempotent request.
	if errors.Is(err, beads.ErrWriteUnconfirmed) {
		return apierr.StoreUnavailable.Msg("write_unconfirmed: " + err.Error())
	}
	return apierr.Internal.Msg("internal: " + err.Error())
}

func writeHumaStatusError(w http.ResponseWriter, err error) {
	var statusErr huma.StatusError
	if errors.As(err, &statusErr) {
		code := "error"
		msg := statusErr.Error()
		if before, after, ok := strings.Cut(msg, ": "); ok {
			code = before
			msg = after
		}
		writeError(w, statusErr.GetStatus(), code, msg)
		return
	}
	writeError(w, http.StatusInternalServerError, "internal", err.Error())
}

// --- Session List ---

// humaHandleSessionList is the Huma-typed handler for GET /v0/sessions.
