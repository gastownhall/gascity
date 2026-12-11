package boxchannel

import (
	"context"
	"errors"
	"net"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/gastownhall/gascity/internal/clock"
)

// HubConfig is the architect-approved provider facade configuration. These
// compile-only declarations permit assertion RED before implementation of
// the contract recorded on ga-38jje5k2 at 2026-12-11T06:39Z.
type HubConfig struct {
	Endpoint          string
	TLSMode           string
	MasterKeyPath     string
	IdentityDir       string
	CertFile          string
	KeyFile           string
	HandshakeDeadline time.Duration
	HelloCap          int
	MaxPreAuth        int
	PingInterval      time.Duration
	MissedPings       int
	ExecDeadline      time.Duration
	CancelGrace       time.Duration
	ReconnectMin      time.Duration
	ReconnectMax      time.Duration
	MaxInflight       int
	OutputCap         int
	PodSynced         func() bool
	VerifyPod         func(context.Context, string, string, string) (bool, error)
	Meter             metric.Meter
}

// Hub is the compile-only declaration of the per-city authenticated hub.
type Hub struct {
	clock clock.Clock // D2's approved clock seam; no facade behavior yet.
}

// ExecResult preserves command exit status and arbitrary output bytes.
type ExecResult struct {
	Exit   int
	Stdout []byte
	Stderr []byte
}

// NewHub is a compile-only declaration; it intentionally refuses all configs.
func NewHub(HubConfig) (*Hub, error) {
	return nil, errors.New("runtime channel hub facade not implemented")
}

// Serve is a compile-only declaration of the caller-owned listener lifetime.
func (*Hub) Serve(context.Context, net.Listener) error {
	return errors.New("runtime channel hub facade not implemented")
}

// WaitReady is a compile-only declaration of authenticated protocol readiness.
func (*Hub) WaitReady(context.Context, string, string) error {
	return errors.New("runtime channel hub facade not implemented")
}

// Exec is a compile-only declaration of one launch-addressed execution.
func (*Hub) Exec(context.Context, string, string, []string, []byte) (ExecResult, error) {
	return ExecResult{}, errors.New("runtime channel hub facade not implemented")
}

// BoxSecretData is a compile-only declaration of the typed per-launch mount.
func (*Hub) BoxSecretData(string, string) (map[string][]byte, error) {
	return nil, errors.New("runtime channel hub facade not implemented")
}
