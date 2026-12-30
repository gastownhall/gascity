package worker

import (
	"context"
	"errors"
	"strings"
	"time"

	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

// InputScan is what a session's transcript says about typed texts.
type InputScan = sessionlog.InputScan

// InputVerdictKind is an InputScan's verdict on one text.
type InputVerdictKind = sessionlog.InputVerdict

// The verdicts of an InputScan.
const (
	InputUnknown = sessionlog.InputUnknown
	InputFound   = sessionlog.InputFound
	InputAbsent  = sessionlog.InputAbsent
)

// ErrNoReceiptSource means a session has no transcript that could ever
// record typed input.
var ErrNoReceiptSource = errors.New("worker: session has no source of typed-input receipts")

// TypedInput reports whether the transcript of the conversation under key,
// the session's current one when key is empty, records each of texts as user
// input stamped at or after since (TurnHandle.TypedInput). The transcript is
// resolved as turn reads resolve it (conversationTranscript).
func (h *SessionHandle) TypedInput(ctx context.Context, key string, since time.Time, texts []string) (InputScan, error) {
	plan, err := h.planTurnsWithin(ctx)
	if err != nil {
		return InputScan{}, err
	}
	info := plan.info
	if info.ID == "" || !h.manager.RuntimeTurnTraits(info).LocalTranscripts ||
		strings.TrimSpace(info.WorkDir) == "" || !sessionlog.ReadsTypedInput(plan.provider) ||
		!sessionpkg.HasKeyedTranscriptLookup(info, plan.provider) {
		return InputScan{}, ErrNoReceiptSource
	}
	if key != "" {
		plan.info.SessionKey = key
	}
	path, err := h.conversationTranscript(ctx, plan)
	if err != nil {
		return InputScan{}, err
	}
	return sessionlog.ScanInput(plan.provider, path, since, texts)
}

// TypedInput reports ErrNoReceiptSource: a runtime handle has no transcript.
func (h *RuntimeHandle) TypedInput(context.Context, string, time.Time, []string) (InputScan, error) {
	return InputScan{}, ErrNoReceiptSource
}
