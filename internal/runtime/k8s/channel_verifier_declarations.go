package k8s

import (
	"context"
	"errors"
)

// verifyChannelPod is the compile-only C18 test seam. It currently refuses
// every identity; the provider implementation must replace this declaration
// with the informer-backed verification and bounded direct confirmation.
func (*Provider) verifyChannelPod(context.Context, string, string, string, string) (bool, error) {
	return false, errors.New("runtime channel pod verifier not implemented")
}
