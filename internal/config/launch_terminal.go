package config

import (
	"errors"
	"strings"
)

// ErrLaunchNeedsTerminal is matched (errors.Is) by the error returned when a
// provider whose launch is an interactive terminal UI is paired with a
// session runtime that starts sessions with no terminal. The runtime
// selection (GC_SESSION over [session] provider) belongs to the caller,
// which builds that error and names the setting to change.
var ErrLaunchNeedsTerminal = errors.New("provider launch needs a terminal the session runtime does not provide")

// LaunchNeedsTerminal reports whether launching rp over transport needs an
// interactive terminal. An ACP session never runs the provider's
// command-line launch, so it needs none.
func (rp *ResolvedProvider) LaunchNeedsTerminal(transport string) bool {
	return rp != nil && rp.RequiresTerminal && strings.TrimSpace(transport) != SessionTransportACP
}
