package worker

import (
	"context"
	"errors"
	"time"

	"github.com/gastownhall/gascity/internal/sessionlog"
)

// InputScan is what a session's transcript says about typed texts.
type InputScan = sessionlog.InputScan

// The verdicts of an InputScan.
const (
	InputUnknown = sessionlog.InputUnknown
	InputFound   = sessionlog.InputFound
	InputAbsent  = sessionlog.InputAbsent
)

// ErrNoReceiptSource means a session has no transcript that could ever
// record typed input.
var ErrNoReceiptSource = errors.New("worker: session has no source of typed-input receipts")

// TypedInput reports whether the session's transcript records texts typed at
// or after since.
func (h *SessionHandle) TypedInput(context.Context, time.Time, []string) (InputScan, error) {
	return InputScan{}, ErrNoReceiptSource
}

// TypedInput reports ErrNoReceiptSource: a runtime handle has no transcript.
func (h *RuntimeHandle) TypedInput(context.Context, time.Time, []string) (InputScan, error) {
	return InputScan{}, ErrNoReceiptSource
}
