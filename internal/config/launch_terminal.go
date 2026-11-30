package config

import (
	"errors"
	"fmt"
	"strings"
)

// ErrLaunchNeedsTerminal is matched (errors.Is) by the error returned when a
// provider whose launch is an interactive terminal UI is paired with a
// session runtime that starts sessions with no terminal.
var ErrLaunchNeedsTerminal = errors.New("provider launch needs a terminal the session runtime does not provide")

// LaunchNeedsTerminal reports whether launching rp over transport needs an
// interactive terminal. An ACP session never runs the provider's
// command-line launch, so it needs none.
func (rp *ResolvedProvider) LaunchNeedsTerminal(transport string) bool {
	return rp != nil && rp.RequiresTerminal && strings.TrimSpace(transport) != SessionTransportACP
}

// LaunchNeedsTerminalError returns the refusal for launching rp on the
// session runtime selected by runtimeName, which starts sessions with no
// terminal. The error matches ErrLaunchNeedsTerminal.
func LaunchNeedsTerminalError(rp *ResolvedProvider, runtimeName string) error {
	provider := ""
	if rp != nil {
		provider = rp.Name
	}
	return &launchNeedsTerminalError{provider: provider, runtime: strings.TrimSpace(runtimeName)}
}

type launchNeedsTerminalError struct {
	provider string
	runtime  string
}

func (e *launchNeedsTerminalError) Error() string {
	return fmt.Sprintf("provider %q launches an interactive terminal UI, but session runtime %q starts sessions with no terminal or input; "+
		"run this agent on a runtime with terminals (for the default tmux runtime, remove [session] provider = %q) "+
		"or use a provider that supports ACP with session = \"acp\"",
		e.provider, e.runtime, e.runtime)
}

func (e *launchNeedsTerminalError) Is(target error) bool {
	return target == ErrLaunchNeedsTerminal
}
