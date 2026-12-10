package boxchannel

import (
	"context"
	"io"
)

type authFailure struct {
	closeCode int
	class     string
}

// Error declares the redacted authentication-error boundary for the tests.
func (*authFailure) Error() string { return "" }

type authSession struct {
	metrics  *channelMetrics
	master   []byte
	exporter []byte
	nonce    func() ([]byte, error)
	synced   func() bool
	verify   func(context.Context, string, string, string) (bool, error)
	register func(hello) error
	onData   func(controlFrame)
}

func (*authSession) acceptHello(_ context.Context, _ hello) (hubProof, error) {
	return hubProof{}, nil
}

func (*authSession) acceptProof(_ boxProof) error                    { return nil }
func (*authSession) receiveData(_ controlFrame) error                { return nil }
func makeBoxProof(_ []byte, _ hubProof, _, _ []byte) ([]byte, error) { return nil, nil }
func randomNonce(_ io.Reader) ([]byte, error)                        { return nil, nil }
