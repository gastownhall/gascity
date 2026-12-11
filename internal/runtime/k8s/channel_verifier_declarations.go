package k8s

import (
	"context"
	"errors"
)

// verifyChannelPod is the compile-only C18 test seam. It currently refuses
// every identity; the provider implementation must replace this declaration
// with exactly one consistent GET under the caller's handshake context.
func (*Provider) verifyChannelPod(context.Context, string, string, string) (bool, error) {
	return false, errors.New("runtime channel pod verifier not implemented")
}
