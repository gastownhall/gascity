package main

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"
	"github.com/gastownhall/gascity/internal/testutil"
)

func TestK8sChannelHubConfigCopiesEveryResolvedField(t *testing.T) {
	r := config.K8sChannel{
		Endpoint: "wss://e", Trust: "system", MasterKeyFile: "/m", IdentityDir: "/i", TLSCertFile: "/c", TLSKeyFile: "/k",
		HandshakeDeadline: 11 * time.Second, HelloCap: 12, MaxPreAuth: 13,
		PingInterval: 14 * time.Second, MissedPings: 15, ExecDeadline: 16 * time.Second, CancelGrace: 17 * time.Second,
		ReconnectMin: 18 * time.Second, ReconnectMax: 19 * time.Second, MaxInflight: 20, OutputCap: 21,
	}
	got := k8sChannelHubConfig(r, sessionk8s.NewChannelBinding())
	want := map[string]any{
		"Endpoint": r.Endpoint, "TLSMode": r.Trust, "MasterKeyPath": r.MasterKeyFile, "IdentityDir": r.IdentityDir,
		"CertFile": r.TLSCertFile, "KeyFile": r.TLSKeyFile, "HandshakeDeadline": r.HandshakeDeadline,
		"HelloCap": r.HelloCap, "MaxPreAuth": r.MaxPreAuth, "PingInterval": r.PingInterval, "MissedPings": r.MissedPings,
		"ExecDeadline": r.ExecDeadline, "CancelGrace": r.CancelGrace, "ReconnectMin": r.ReconnectMin,
		"ReconnectMax": r.ReconnectMax, "MaxInflight": r.MaxInflight, "OutputCap": r.OutputCap,
	}
	value := reflect.ValueOf(got)
	for name, expected := range want {
		if actual := value.FieldByName(name).Interface(); actual != expected {
			t.Errorf("HubConfig.%s = %v, want %v", name, actual, expected)
		}
	}
	if got.PodSynced == nil || got.VerifyPod == nil || got.Meter == nil {
		t.Fatal("hub config lacks the pod gate, the verifier or the meter")
	}
	if got.PodSynced() {
		t.Fatal("the gate is open before any provider is bound")
	}
}

func channelWiringCity(endpoint string) *config.City {
	return &config.City{Session: config.SessionConfig{Provider: "k8s", K8s: config.K8sConfig{ChannelEndpoint: endpoint}}}
}

func TestStartK8sChannelStartsNothingWithoutALeaseTheRuntimeOrAnEndpoint(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	leased, end := context.WithCancel(context.Background())
	defer end()
	other := channelWiringCity("wss://127.0.0.1:1")
	other.Session.Provider = "tmux"
	for name, c := range map[string]struct {
		ctx  context.Context
		city *config.City
	}{
		"no lease":    {nil, channelWiringCity("wss://127.0.0.1:1")},
		"tmux":        {leased, other},
		"no endpoint": {leased, channelWiringCity("")},
	} {
		t.Run(name, func(t *testing.T) {
			city := "wiring-none-" + strings.ReplaceAll(name, " ", "-")
			startK8sChannel(c.ctx, c.city, city, t.TempDir(), &bytes.Buffer{})
			if options, err := k8sChannelProviderOptions(city); options != nil || err != nil {
				t.Fatalf("a city that needs no hub got options %v, error %v", options, err)
			}
		})
	}
}

func TestStartK8sChannelRefusesAnInvalidConfigurationAndAnUnbindableListener(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	lease, end := context.WithCancel(context.Background())
	defer end()
	bad := channelWiringCity("wss://127.0.0.1:8443")
	bad.Session.K8s.ChannelHelloCapBytes = new(int)
	err := openK8sChannel(lease, bad, "wiring-bad", t.TempDir(), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "channel_hello_cap_bytes") {
		t.Fatalf("an invalid channel setting did not fail the start: %v", err)
	}
	// A documentation-range address is owned by no interface, so binding it
	// fails without the test holding a socket.
	const unbindable = "192.0.2.1:8443"
	city := channelWiringCity("wss://127.0.0.1:8443")
	city.Session.K8s.ChannelListen = unbindable
	city.Session.K8s.ChannelTrust = "pinned"
	err = openK8sChannel(lease, city, "wiring-bound", t.TempDir(), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), unbindable) {
		t.Fatalf("a listener that cannot be bound did not fail the start: %v", err)
	}
	// The failure is what the city's provider construction reports, for as long
	// as the lease lives and no longer.
	startK8sChannel(lease, city, "wiring-bound", t.TempDir(), &bytes.Buffer{})
	options, err := k8sChannelProviderOptions("wiring-bound")
	if options != nil || err == nil || !strings.Contains(err.Error(), unbindable) {
		t.Fatalf("a failed start left options %v and error %v for the provider constructor", options, err)
	}
	end()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	for {
		if _, err := k8sChannelProviderOptions("wiring-bound"); err == nil {
			break
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatal("a failed start outlived its lease")
		}
	}
}

func TestStartK8sChannelHubLivesExactlyAsLongAsItsLease(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	address := fmt.Sprintf("127.0.0.1:%d", reserveRandomTCPPort(t))
	city := channelWiringCity("wss://" + address)
	city.Session.K8s.ChannelTrust = "pinned"
	lease, end := context.WithCancel(context.Background())
	defer end()
	startK8sChannel(lease, city, "wiring-lease", t.TempDir(), &bytes.Buffer{})
	options, err := k8sChannelProviderOptions("wiring-lease")
	if len(options) != 2 || err != nil {
		t.Fatalf("provider options = %d, error %v; want the hub and the first-connection window", len(options), err)
	}
	if err := openK8sChannel(lease, city, "wiring-lease", t.TempDir(), &bytes.Buffer{}); err == nil {
		t.Fatal("a second hub for one city was started")
	}
	startK8sChannel(lease, city, "wiring-lease", t.TempDir(), &bytes.Buffer{})
	if again, err := k8sChannelProviderOptions("wiring-lease"); len(again) != 2 || err != nil {
		t.Fatalf("a duplicate start displaced the running hub: %d options, %v", len(again), err)
	}
	end()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	for {
		if options, _ := k8sChannelProviderOptions("wiring-lease"); len(options) == 0 {
			break
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatal("the hub's provider options outlived its lease")
		}
	}
}
