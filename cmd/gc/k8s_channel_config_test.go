package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/metric/noop"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
)

func TestK8sChannelResolvedDefaultsAndCeilingsBuildTheApprovedHub(t *testing.T) {
	for _, boundary := range []string{"defaults", "ceiling"} {
		t.Run(boundary, func(t *testing.T) {
			city := filepath.Join(t.TempDir(), "city")
			cfg := config.K8sConfig{ChannelEndpoint: "wss://127.0.0.1:8443"}
			if boundary == "ceiling" {
				missed, inflight, bytes, preAuth := 10, 64, 1048576, 1024
				cfg.ChannelPingInterval, cfg.ChannelMissedPings = "1m", &missed
				cfg.ChannelExecDeadline, cfg.ChannelCancelGrace = "1h", "1m"
				cfg.ChannelReconnectMin, cfg.ChannelReconnectMax = "10m", "10m"
				cfg.ChannelMaxInflight, cfg.ChannelOutputCapBytes = &inflight, &bytes
				cfg.ChannelHandshakeDeadline, cfg.ChannelHelloCapBytes, cfg.ChannelMaxPreAuth = "1m", &bytes, &preAuth
				cfg.ChannelFirstConnectionTimeout = "10m"
			}
			resolved, err := cfg.ResolveChannel(city, func(string) string { return "" })
			if err != nil {
				t.Fatalf("resolver refused its %s boundary: %v", boundary, err)
			}
			// This independent field-by-field copy pins the two public sides;
			// the production mapping's name and late binding remain the builder's.
			hub, err := boxchannel.NewHub(boxchannel.HubConfig{
				Endpoint: resolved.Endpoint, TLSMode: resolved.Trust,
				MasterKeyPath: resolved.MasterKeyFile, IdentityDir: resolved.IdentityDir,
				CertFile: resolved.TLSCertFile, KeyFile: resolved.TLSKeyFile,
				HandshakeDeadline: resolved.HandshakeDeadline, HelloCap: resolved.HelloCap, MaxPreAuth: resolved.MaxPreAuth,
				PingInterval: resolved.PingInterval, MissedPings: resolved.MissedPings, ExecDeadline: resolved.ExecDeadline,
				CancelGrace: resolved.CancelGrace, ReconnectMin: resolved.ReconnectMin, ReconnectMax: resolved.ReconnectMax,
				MaxInflight: resolved.MaxInflight, OutputCap: resolved.OutputCap,
				PodSynced: func() bool { return true },
				VerifyPod: func(context.Context, string, string, string) (bool, error) { return true, nil },
				Meter:     noop.NewMeterProvider().Meter("channel-config-parity"),
			})
			if err != nil || hub == nil {
				t.Fatalf("resolver's accepted %s values do not construct a hub: %v", boundary, err)
			}
		})
	}
}

func writeK8sChannelReloadConfig(t *testing.T, fields string) (string, string) {
	t.Helper()
	city := t.TempDir()
	path := filepath.Join(city, "city.toml")
	data := "[workspace]\nname = \"channel-test\"\n[daemon]\nsession_reconciler = \"legacy\"\n[session]\nprovider = \"k8s\"\n[session.k8s]\n" + fields + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return city, path
}

func TestK8sChannelReloadRefusesInvalidTOML(t *testing.T) {
	city, path := writeK8sChannelReloadConfig(t, "channel_endpoint = \"wss://127.0.0.1:8443\"\nchannel_hello_cap_bytes = 0")
	_, err := tryReloadConfig(path, "channel-test", city)
	if err == nil || !strings.Contains(err.Error(), "[session.k8s] channel_hello_cap_bytes") {
		t.Fatalf("reload accepted an explicit zero hello cap: %v", err)
	}
}

func TestK8sChannelReloadAcceptsValidSettingsWithoutSwappingProvider(t *testing.T) {
	city, path := writeK8sChannelReloadConfig(t, "channel_endpoint = \"wss://127.0.0.1:8443\"\nchannel_ping_interval = \"7s\"")
	result, err := tryReloadConfig(path, "channel-test", city)
	if err != nil || result == nil || result.Cfg == nil || result.Cfg.Session.K8s.ChannelPingInterval != "7s" {
		t.Fatalf("valid channel reload was refused or dropped: %+v, %v", result, err)
	}
	old := *result.Cfg
	old.Session.K8s = config.K8sConfig{}
	if sessionProviderRebuildNeeded(&old, result.Cfg, "k8s", "k8s") {
		t.Fatal("valid channel setting triggered an in-process provider swap")
	}
}

func TestK8sChannelAllFieldsRemainInertInTheProviderReloadDetector(t *testing.T) {
	for _, field := range []string{
		`channel_endpoint = "wss://127.0.0.1:8443"`, `channel_listen = "127.0.0.1:8443"`, `channel_trust = "system"`,
		`channel_tls_cert_file = "/cert"`, `channel_tls_key_file = "/key"`, `channel_master_key_file = "/master"`,
		`channel_ping_interval = "7s"`, `channel_missed_pings = 4`, `channel_exec_deadline = "17s"`,
		`channel_cancel_grace = "700ms"`, `channel_reconnect_min = "150ms"`, `channel_reconnect_max = "2300ms"`,
		`channel_max_inflight = 7`, `channel_output_cap_bytes = 131071`, `channel_handshake_deadline = "130ms"`,
		`channel_hello_cap_bytes = 8192`, `channel_max_pre_auth = 7`, `channel_first_connection_timeout = "650ms"`,
	} {
		t.Run(strings.Split(field, " = ")[0], func(t *testing.T) {
			for _, provider := range []string{"k8s", "hybrid"} {
				old := &config.City{Session: config.SessionConfig{Provider: provider}}
				changed, err := config.Parse([]byte("[session]\nprovider = \"" + provider + "\"\n[session.k8s]\n" + field + "\n"))
				if err != nil {
					t.Fatal(err)
				}
				if sessionProviderRebuildNeeded(old, changed, provider, provider) {
					t.Fatalf("%s channel-only reload rebuilt the provider: %s", provider, field)
				}
			}
		})
	}
}
