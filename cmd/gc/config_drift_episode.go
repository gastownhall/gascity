package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// A config-drift deferral under a hold keeps the session on its old config
// for as long as the hold stands: an ordinary seat's open work (#8345), or
// the operator's pin on a configured named session, which no elapsed time
// lifts. Both reconcilers keep that protection and make the wait visible:
// the episode's start and drift key ride config_drift_deferred_{at,key}, and
// its first observation records session.config_drift_deferred; once the
// episode outlasts its horizon ([daemon] drift_deferral_escalate_after), one
// escalated event follows, config_drift_escalated_at marking it sent.

// configDriftEscalatedAtMetadata marks a held drift episode's one
// escalation.
const configDriftEscalatedAtMetadata = "config_drift_escalated_at"

// pinnedDriftRemedy names the explicit acts that apply a pinned session's
// held config drift. gc session reset and gc runtime request-restart record
// the explicit reset the pin lets through in every mode; gc handoff records
// it only for a named session in mode "always"
// (sessionRestartableByController), so it is named for that mode alone.
const pinnedDriftRemedy = `apply it with gc session reset, gc runtime request-restart from the session (or gc handoff, in mode "always"), or gc session unpin`

// Kinds of driftHold, as session.config_drift_deferred's payload names them.
const (
	driftHoldWork = api.ConfigDriftHoldWork
	driftHoldPin  = api.ConfigDriftHoldPin
)

// driftHold is what holds a drifted session's restart back: open work bead
// WorkBeadID (driftHoldWork), or the operator's pin (driftHoldPin, no bead).
type driftHold struct {
	Kind       string
	WorkBeadID string
}

// driftEpisodeStep is one observation of a held drift episode: the
// patch to write (nil: nothing), the episode's start, whether the patch
// escalates it, and when a waiting episode escalates (zero: never).
type driftEpisodeStep struct {
	Patch     session.MetadataPatch
	Since     time.Time
	Escalated bool
	Due       time.Time
}

// driftEpisode observes the held drift episode under key at now: a
// stamp that does not parse, lies after now or names another drift key
// starts the episode at now, clearing any escalation marker; an episode under horizon waits until it; past
// it, an episode without an escalation marker between its start and now
// escalates; one with such a marker writes nothing.
func driftEpisode(info session.Info, key string, now time.Time, horizon time.Duration) driftEpisodeStep {
	since, ok := parseRFC3339Metadata(info.ConfigDriftDeferredAt)
	if !ok || since.After(now) || info.ConfigDriftDeferredKey != key {
		return driftEpisodeStep{Since: now, Patch: driftEpisodePatch(key, now, false)}
	}
	if m, ok := parseRFC3339Metadata(info.ConfigDriftEscalatedAt); ok && !m.Before(since) && !m.After(now) {
		return driftEpisodeStep{Since: since}
	}
	if due := since.Add(horizon); now.Before(due) {
		return driftEpisodeStep{Since: since, Due: due}
	}
	return driftEpisodeStep{Since: since, Escalated: true, Patch: driftEpisodePatch(key, now, true)}
}

// driftEpisodePatch is a held drift episode's write at now: its one
// escalation's marker, or else the start of an episode under key, clearing
// any escalation marker an earlier episode left.
func driftEpisodePatch(key string, now time.Time, escalated bool) session.MetadataPatch {
	at := now.UTC().Format(time.RFC3339)
	if escalated {
		return session.MetadataPatch{configDriftEscalatedAtMetadata: at}
	}
	return session.MetadataPatch{
		namedSessionConfigDriftDeferredAtMetadata:  at,
		namedSessionConfigDriftDeferredKeyMetadata: key,
		configDriftEscalatedAtMetadata:             "",
	}
}

// driftDeferralHorizon is cfg's held drift escalation horizon, the default
// without a config.
func driftDeferralHorizon(cfg *config.City) time.Duration {
	if cfg == nil {
		return config.DefaultDriftDeferralEscalateAfter
	}
	return cfg.Daemon.DriftDeferralEscalateAfterDuration()
}

// configDriftDeferredEvent is the session.config_drift_deferred event for
// info's drift held by hold since since, observed at now, escalated or a
// first observation: the drifted field names, or "field details
// unavailable" with none.
func configDriftDeferredEvent(info session.Info, fields []string, hold driftHold, since, now time.Time, escalated bool) events.Event {
	name := strings.TrimSpace(info.SessionNameMetadata)
	detail := "field details unavailable"
	if len(fields) > 0 {
		detail = "drifted fields: " + strings.Join(fields, ", ")
	}
	pending := now.Sub(since).Round(time.Second)
	var msg string
	switch {
	case hold.Kind == driftHoldPin && escalated:
		msg = fmt.Sprintf("config drift on session %q still held after %s by its pin (%s); it still runs its old config: %s", name, pending, detail, pinnedDriftRemedy)
	case hold.Kind == driftHoldPin:
		msg = fmt.Sprintf("config drift on session %q held %s by its pin (%s); the reconciler never restarts a pinned session for config drift: %s", name, pending, detail, pinnedDriftRemedy)
	case escalated:
		msg = fmt.Sprintf("config drift on session %q still deferred after %s by open work %s (%s); it runs its old config until the work closes or an operator acts", name, pending, hold.WorkBeadID, detail)
	default:
		msg = fmt.Sprintf("config drift on session %q deferred %s by open work %s (%s)", name, pending, hold.WorkBeadID, detail)
	}
	return events.Event{
		Type:      events.SessionConfigDriftDeferred,
		Ts:        now,
		Actor:     "gc",
		Subject:   info.ID,
		Message:   msg,
		SessionID: info.ID,
		Payload:   api.SessionConfigDriftDeferredPayloadJSON(info.ID, name, info.Template, fields, hold.Kind, hold.WorkBeadID, since, pending, escalated),
	}
}
