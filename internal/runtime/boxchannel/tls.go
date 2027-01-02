package boxchannel

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
)

// boxTLSConfig builds the box's dial configuration. Pinned mode trusts exactly
// the hub key whose SHA-256 SubjectPublicKeyInfo digest is pin. System mode
// verifies the chain against roots (nil means the system pool) and serverName.
// Both require TLS 1.3, and a failure ends the handshake before any HTTP byte.
func boxTLSConfig(mode string, pin []byte, roots *x509.CertPool, serverName string) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: serverName}
	switch mode {
	case tlsModeSystem:
		config.RootCAs = roots
		return config, nil
	case tlsModePinned:
		if len(pin) != sha256.Size {
			return nil, fmt.Errorf("TLS pin has %d bytes, want %d", len(pin), sha256.Size)
		}
		want := append([]byte(nil), pin...)
		// The chain is not path-validated in pinned mode: the pin is the trust
		// anchor, checked below in VerifyConnection.
		config.InsecureSkipVerify = true //nolint:gosec // replaced by the SPKI pin check in VerifyConnection
		config.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("hub presented no certificate")
			}
			got := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if subtle.ConstantTimeCompare(got[:], want) != 1 {
				return errors.New("hub key does not match the pinned key")
			}
			return nil
		}
		return config, nil
	}
	return nil, fmt.Errorf("unknown TLS mode %q", mode)
}

// hubTLSConfig builds the hub listener's configuration: TLS 1.3 only.
func hubTLSConfig(certificate tls.Certificate) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}}
}
