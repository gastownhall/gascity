// Package boxchannel owns the backend-neutral runtime-channel protocol.
package boxchannel

// These compile-only declarations let the acceptance tests run before the
// option-B implementation is written, as required by the P2 build contract.

func deriveLaunchKey(_ []byte, _, _ string) ([]byte, error) {
	return nil, nil
}

func handshakeProof(_ []byte, _ string, _, _, _ []byte) ([]byte, error) {
	return nil, nil
}
