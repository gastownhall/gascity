package herdr

import "errors"

type paneRoot struct {
	PID   int
	Start string
}

type rootOwnership int

const (
	rootUnverified rootOwnership = iota
	rootOwned
	rootMismatch
)

var errRootIdentityUnknown = errors.New("herdr: pane root identity unknown")

// classifyRoot supplies the ownership seam for the acceptance suite.
func classifyRoot(_ paneRoot, _ int, _ func(int) (string, error)) (rootOwnership, error) {
	return rootUnverified, nil
}

type bindingState int

const (
	bindingAbsent bindingState = iota
	bindingLive
	bindingLaunching
	bindingMismatch
)

// classifyBinding supplies the binding-state seam for the acceptance suite.
func classifyBinding(_ paneLookupOps) (string, bindingState, error) {
	return "", bindingAbsent, nil
}
