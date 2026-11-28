package session

import "github.com/gastownhall/gascity/internal/runtime"

// CreateOptions is the single, field-named description of a session to create
// through Manager.CreateSession. It replaces the telescoping family of
// positional Create* worker parameters: every optional knob is a named field,
// so a transposed template/title or provider/transport is unrepresentable at
// compile time.
//
// When BeadOnly is true the session bead is created in the "start-pending"
// state without starting a runtime process (the reconciler starts it later);
// Env and Hints are ignored on that path. Otherwise the runtime session is
// started immediately.
type CreateOptions struct {
	Alias        string
	ExplicitName string
	Template     string
	Title        string
	Command      string
	WorkDir      string
	Provider     string
	Transport    string
	Env          map[string]string
	Resume       ProviderResume
	Hints        runtime.Config
	ExtraMeta    map[string]string
	BeadOnly     bool
}

// defaultSessionOrigin returns the session_origin to record when ExtraMeta does
// not set one explicitly. Started sessions default to "manual"; bead-only
// (deferred) sessions default to "ephemeral". This reproduces the per-path
// defaulting that the retired Create* wrappers each applied.
//
// The "manual" default is reserved for human- or client-driven sessions, and it
// is not inert: a manual session of a provider's implicit agent is primed as a
// client's chat, with no worker persona, so a caller that starts a worker must
// stamp its origin ("ephemeral" or "named") explicitly.
func (o CreateOptions) defaultSessionOrigin() string {
	if o.BeadOnly {
		return "ephemeral"
	}
	return "manual"
}

// SessionOriginExplicitMetadataKey marks a row whose session_origin its
// creator chose ("true"). The controller keeps a marked ephemeral origin
// instead of re-inferring it from the row's shape: the configured-agent API
// create stamps it so its adhoc worker keeps GC_SESSION_ORIGIN=ephemeral and
// reaches routed pool demand (#5009), while the row still carries no pool
// ownership (SESSION-RECON-015). Only server code writes it; clients cannot.
const SessionOriginExplicitMetadataKey = "session_origin_explicit"
