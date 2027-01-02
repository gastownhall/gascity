package k8s

import (
	"context"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
)

// seamBackedProvider serves the legacy [runtime.Provider] through the
// de-conflated seams (via [runtime.NewProviderFromSeams]), passing SleepCapability
// through to the underlying *Provider. The early cut-over for the k8s provider.
//
// ExecProvider is not passed through: k8s's Exec (execInPod) is the connection
// the carrier drives over internally; no production caller type-asserts it.
type seamBackedProvider struct {
	runtime.Provider
	raw *Provider
}

var (
	_ runtime.Provider                  = (*seamBackedProvider)(nil)
	_ runtime.LivenessObserverWithError = (*seamBackedProvider)(nil)
	_ runtime.SleepCapabilityProvider   = (*seamBackedProvider)(nil)
	_ runtime.RelaunchProvider          = (*seamBackedProvider)(nil)
	_ runtime.ListingAttestation        = (*seamBackedProvider)(nil)
	_ runtime.SharedListing             = (*seamBackedProvider)(nil)
)

// NewSeamBacked constructs a k8s provider served through the seams.
func NewSeamBacked(opts ...Option) (runtime.Provider, error) {
	return NewSeamBackedWithConfig(PodSecurityConfig{}, nil, nil, opts...)
}

// NewSeamBackedWithConfig constructs a seam-backed K8s provider with optional
// pod-level UID, GID, and fsGroup values and the city's configured Secret
// projections from the city session config.
func NewSeamBackedWithConfig(config PodSecurityConfig, secretEnv []runtime.K8sSecretEnv, secretMounts []runtime.K8sSecretMount, opts ...Option) (runtime.Provider, error) {
	raw, err := NewProviderWithConfig(config, secretEnv, secretMounts)
	if err != nil {
		return nil, err
	}
	for _, opt := range opts {
		opt(raw)
	}
	rt, tp := raw.Seams()
	return &seamBackedProvider{Provider: runtime.NewProviderFromSeams(rt, tp), raw: raw}, nil
}

// ObserveLivenessWithError preserves Kubernetes probe uncertainty across the
// production seam wrapper. The generic seam adapter only has boolean
// IsRunning/ProcessAlive methods, which would turn a transient exec failure
// into a false zombie observation.
func (s *seamBackedProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	return s.raw.ObserveLivenessWithError(name, processNames)
}

// SleepCapability passes through to the underlying provider (non-seam).
func (s *seamBackedProvider) SleepCapability(name string) runtime.SessionSleepCapability {
	return s.raw.SleepCapability(name)
}

// Relaunch passes through to the underlying provider's warm-pod relaunch
// (respawn-pane via execInPod; B2, RelaunchProvider).
func (s *seamBackedProvider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	return s.raw.Relaunch(ctx, name, cfg)
}

// ListRunningComplete passes the underlying provider's listing attestation
// through; the seams route ListRunning to the same raw listing.
func (s *seamBackedProvider) ListRunningComplete() bool {
	return s.raw.ListRunningComplete()
}

// ListRunningShared passes the underlying provider's shared listing through.
func (s *seamBackedProvider) ListRunningShared() bool {
	return s.raw.ListRunningShared()
}

// Option configures a provider NewSeamBacked builds.
type Option func(*Provider)

// WithCityName names the controller's city: the name goes into each pod's
// remote-stage record.
func WithCityName(cityName string) Option {
	return func(p *Provider) { p.cityName = cityName }
}

// WithChannelHub binds the city's runtime-channel hub. A provider with a hub
// launches each new pod with the box agent as its entrypoint and a per-launch
// Secret, and serves that pod's steady-state operations over the box's
// authenticated connection. A nil hub means no channel in this process: pods
// launched with the channel stay unavailable from here, never reached over
// pods/exec. The provider only calls the hub; it never builds or serves it.
func WithChannelHub(h *boxchannel.Hub) Option {
	return func(p *Provider) { p.channelHub = h }
}

// WithChannelFirstConnectionTimeout bounds how long Start waits, after its
// setup, for the new box to authenticate and declare its protocol. A value of
// zero or less leaves the caller's context as the only bound. It has no effect
// without a bound hub or for a pod launched without the channel.
func WithChannelFirstConnectionTimeout(d time.Duration) Option {
	return func(p *Provider) { p.channelWindow = d }
}
