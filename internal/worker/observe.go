package worker

import (
	"context"
	"fmt"
	"time"

	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// LiveObservation is the worker-owned runtime observation surface used by API
// and CLI read models.
type LiveObservation struct {
	Running          bool
	Alive            bool
	Suspended        bool
	Attached         bool
	LastActivity     *time.Time
	RuntimeSessionID string
	SessionID        string
	SessionName      string

	// Closed reports persisted closure, even if the runtime still exists.
	Closed bool

	// AttachedErr is set when the attachment probe could not tell (any error
	// other than runtime.ErrSessionNotFound); Attached is false then. Running
	// and Alive are unaffected. A caller gating a destructive action treats it
	// as attached.
	AttachedErr error
}

// ObserveHandle returns worker-owned runtime observations for handles that
// support them.
func ObserveHandle(ctx context.Context, h LiveObservationHandle) (LiveObservation, error) {
	if h == nil {
		return LiveObservation{}, fmt.Errorf("%w: live observation unavailable", ErrOperationUnsupported)
	}
	return h.LiveObservation(ctx)
}

// LiveObservation reports runtime presence and attachment metadata for a
// bead-backed session handle.
func (h *SessionHandle) LiveObservation(ctx context.Context) (LiveObservation, error) {
	id := h.currentSessionID()
	if id == "" {
		return LiveObservation{}, nil
	}
	info, err := h.manager.Get(id)
	if err != nil {
		return LiveObservation{}, err
	}
	return h.liveObservationForInfo(ctx, info)
}

func (h *SessionHandle) liveObservationForInfo(_ context.Context, info sessionpkg.Info) (LiveObservation, error) {
	runtimeObs, err := h.manager.ObserveRuntimeForInfo(info, h.session.Hints.ProcessNames)
	if err != nil {
		return LiveObservation{}, err
	}
	obs := LiveObservation{
		Running:          runtimeObs.Running,
		Alive:            runtimeObs.Alive,
		Closed:           info.Closed,
		Suspended:        info.State == sessionpkg.StateSuspended,
		Attached:         runtimeObs.Attached,
		AttachedErr:      runtimeObs.AttachedErr,
		RuntimeSessionID: info.ID,
		SessionID:        info.ID,
		SessionName:      runtimeObs.SessionName,
	}
	if !runtimeObs.LastActive.IsZero() {
		last := runtimeObs.LastActive
		obs.LastActivity = &last
	}
	return obs, nil
}
