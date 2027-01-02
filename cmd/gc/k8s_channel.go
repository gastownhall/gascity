package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"sync"

	"go.opentelemetry.io/otel"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"
)

// k8sChannelMeterName is the instrumentation scope the telemetry recorder uses.
const k8sChannelMeterName = "github.com/gastownhall/gascity"

// k8sChannelHubs maps a city name to the runtime-channel hub its controller
// owns. A city has at most one hub and it lives exactly as long as the city's
// pod-informer lease; providers built for that city while it lives route
// through it. A process with no lease has no entry, so a CLI one-shot or a
// poller gets no hub and its channel pods are reported unavailable.
var k8sChannelHubs sync.Map // city name -> *k8sChannelHub

// k8sChannelHub is one city's hub and the provider options that carry it, or
// the error that kept the city's hub from starting. A failed entry makes every
// provider built for the city under that lease fail with the error, so the
// city's start fails loudly at the provider-construction guard it already has.
type k8sChannelHub struct {
	options []sessionk8s.Option
	err     error
}

// k8sChannelProviderOptions returns the provider options for cityName's hub:
// none when the city has no hub, and the start error when its hub failed.
func k8sChannelProviderOptions(cityName string) ([]sessionk8s.Option, error) {
	entry, ok := k8sChannelHubs.Load(cityName)
	if !ok {
		return nil, nil
	}
	hub := entry.(*k8sChannelHub)
	return hub.options, hub.err
}

// k8sChannelHubConfig maps the resolved channel configuration onto the hub's.
func k8sChannelHubConfig(r config.K8sChannel, binding *sessionk8s.ChannelBinding) boxchannel.HubConfig {
	return boxchannel.HubConfig{
		Endpoint: r.Endpoint, TLSMode: r.Trust,
		MasterKeyPath: r.MasterKeyFile, IdentityDir: r.IdentityDir,
		CertFile: r.TLSCertFile, KeyFile: r.TLSKeyFile,
		HandshakeDeadline: r.HandshakeDeadline, HelloCap: r.HelloCap, MaxPreAuth: r.MaxPreAuth,
		PingInterval: r.PingInterval, MissedPings: r.MissedPings, ExecDeadline: r.ExecDeadline,
		CancelGrace: r.CancelGrace, ReconnectMin: r.ReconnectMin, ReconnectMax: r.ReconnectMax,
		MaxInflight: r.MaxInflight, OutputCap: r.OutputCap,
		PodSynced: binding.PodSynced,
		VerifyPod: binding.VerifyPod,
		Meter:     otel.GetMeterProvider().Meter(k8sChannelMeterName),
	}
}

// startK8sChannel starts cityName's runtime-channel hub under the city's
// pod-informer lease, when the city uses the Kubernetes runtime and configures
// a channel endpoint. leaseCtx is the lease's context (nil when no lease was
// taken: no hub); the hub's listener and every connection end with it. A bad
// configuration, a hub that cannot be built and a listener that cannot be
// bound all fail the city's start: the city must not run with a channel it
// asked for and does not have. The failure is recorded for the city, and the
// provider constructor reports it (see k8sChannelHub).
func startK8sChannel(leaseCtx context.Context, cfg *config.City, cityName, cityPath string, stderr io.Writer) {
	err := openK8sChannel(leaseCtx, cfg, cityName, cityPath, stderr)
	if err == nil {
		return
	}
	failed := &k8sChannelHub{err: err}
	if _, loaded := k8sChannelHubs.LoadOrStore(cityName, failed); !loaded {
		context.AfterFunc(leaseCtx, func() { k8sChannelHubs.CompareAndDelete(cityName, failed) })
	}
}

// openK8sChannel is startK8sChannel's work: it returns the error the start
// failed with.
func openK8sChannel(leaseCtx context.Context, cfg *config.City, cityName, cityPath string, stderr io.Writer) error {
	if leaseCtx == nil || !k8sChannelRuntime(cfg) {
		return nil
	}
	resolved, err := cfg.Session.K8s.ResolveChannel(cityPath, os.Getenv)
	if err != nil {
		return err
	}
	if !resolved.Enabled {
		return nil
	}
	binding := sessionk8s.NewChannelBinding()
	hub, err := boxchannel.NewHub(k8sChannelHubConfig(resolved, binding))
	if err != nil {
		return fmt.Errorf("runtime channel for city %q: %w", cityName, err)
	}
	listener, err := net.Listen("tcp", resolved.ListenAddr)
	if err != nil {
		return fmt.Errorf("runtime channel for city %q: listening on %s: %w", cityName, resolved.ListenAddr, err)
	}
	entry := &k8sChannelHub{options: []sessionk8s.Option{
		binding.Option(hub),
		sessionk8s.WithChannelFirstConnectionTimeout(resolved.FirstConnectionTimeout),
	}}
	if _, loaded := k8sChannelHubs.LoadOrStore(cityName, entry); loaded {
		_ = listener.Close()
		return fmt.Errorf("runtime channel for city %q: a hub for this city is already running", cityName)
	}
	context.AfterFunc(leaseCtx, func() { k8sChannelHubs.CompareAndDelete(cityName, entry) })
	go func() {
		if err := hub.Serve(leaseCtx, listener); err != nil {
			fmt.Fprintf(stderr, "gc: runtime channel for city %q: %v\n", cityName, err) //nolint:errcheck // best-effort stderr
		}
	}()
	return nil
}

// k8sChannelRuntime reports whether the city's session runtime can carry pods
// the channel serves.
func k8sChannelRuntime(cfg *config.City) bool {
	switch effectiveProviderName(cfg.Session.Provider) {
	case "k8s", "hybrid":
		return true
	}
	return false
}
