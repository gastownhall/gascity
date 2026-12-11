// Package boxchannel owns the backend-neutral runtime-channel protocol.
package boxchannel

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

// The option-B handshake binds a per-launch key to the TLS exporter and both
// nonces. HANDSHAKE.md beside this file is the review packet: exact byte
// layouts, known-answer vectors, failure edges and threat rows.

const (
	// hkdfLabel is the first field of the HKDF info string.
	hkdfLabel = "gc-box.v1"
	// exporterLabel is the TLS exporter label (RFC 8446 section 7.5) the
	// proofs bind; the exporter context is nil.
	exporterLabel = "gc-box.v1 binding"
	// exporterLength is the exporter output width in bytes.
	exporterLength = 32
	// masterKeyLength is the width of the hub's master key in bytes.
	masterKeyLength = 32
	// nonceLength is the width of each side's handshake nonce in bytes.
	nonceLength = 32

	proofLabelHub = "hub"
	proofLabelBox = "box"
)

// lengthPrefixed appends each field as a 4-byte big-endian length and the
// field's bytes, so no two distinct field lists share an encoding.
func lengthPrefixed(fields ...[]byte) []byte {
	size := 0
	for _, field := range fields {
		size += 4 + len(field)
	}
	out := make([]byte, 0, size)
	for _, field := range fields {
		out = binary.BigEndian.AppendUint32(out, uint32(len(field)))
		out = append(out, field...)
	}
	return out
}

// deriveLaunchKey derives the per-session, per-launch key K with HKDF-SHA256
// from the hub's master key. The salt is absent and the info string is the
// length-prefixed label, session and launch id.
func deriveLaunchKey(master []byte, session, launchID string) ([]byte, error) {
	if len(master) != masterKeyLength {
		return nil, fmt.Errorf("deriving launch key: master key has %d bytes, want %d", len(master), masterKeyLength)
	}
	info := lengthPrefixed([]byte(hkdfLabel), []byte(session), []byte(launchID))
	key, err := hkdf.Key(sha256.New, master, nil, string(info), sha256.Size)
	if err != nil {
		return nil, fmt.Errorf("deriving launch key: %w", err)
	}
	return key, nil
}

// handshakeProof computes HMAC-SHA256 under key over the length-prefixed
// label, the two nonces in the given order and the TLS exporter value. The
// hub proof passes (nonce_b, nonce_h); the box proof passes (nonce_h,
// nonce_b), so a proof cannot be reflected as the other side's.
func handshakeProof(key []byte, label string, first, second, exporter []byte) ([]byte, error) {
	if label != proofLabelHub && label != proofLabelBox {
		return nil, fmt.Errorf("computing %q proof: unknown proof label", label)
	}
	if len(exporter) != exporterLength {
		return nil, fmt.Errorf("computing %s proof: exporter has %d bytes, want %d", label, len(exporter), exporterLength)
	}
	if len(key) == 0 {
		return nil, errors.New("computing proof: empty key")
	}
	mac := hmac.New(sha256.New, key)
	if _, err := mac.Write(lengthPrefixed([]byte(label), first, second, exporter)); err != nil {
		return nil, fmt.Errorf("computing %s proof: %w", label, err)
	}
	return mac.Sum(nil), nil
}
