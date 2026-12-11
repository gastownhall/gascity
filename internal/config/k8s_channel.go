package config

import (
	"errors"
	"time"
)

// K8sChannel is the architect-approved resolved runtime-channel configuration.
// The compile-only resolver below implements no activation or validation yet.
type K8sChannel struct {
	Enabled                                                                          bool
	Endpoint, ListenAddr, Trust, TLSCertFile, TLSKeyFile, MasterKeyFile, IdentityDir string
	PingInterval, ExecDeadline, CancelGrace, ReconnectMin, ReconnectMax              time.Duration
	HandshakeDeadline, FirstConnectionTimeout                                        time.Duration
	MissedPings, MaxInflight, OutputCap, HelloCap, MaxPreAuth                        int
}

// ResolveChannel is a compile-only declaration of A4's pure strict resolver.
// It deliberately refuses all inputs until the provider build implements it.
func (K8sConfig) ResolveChannel(string, func(string) string) (K8sChannel, error) {
	return K8sChannel{}, errors.New("runtime channel configuration resolver not implemented")
}
