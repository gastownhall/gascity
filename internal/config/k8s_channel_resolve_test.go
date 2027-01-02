package config

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func channelNoEnv(string) string { return "" }

func channelResolverDefaults(city string) K8sChannel {
	return K8sChannel{
		Enabled: true, Endpoint: "wss://127.0.0.1:8443", ListenAddr: "127.0.0.1:8443", Trust: "pinned",
		MasterKeyFile: filepath.Join(city, ".gc", "secrets", "channel", "master.key"),
		IdentityDir:   filepath.Join(city, ".gc", "secrets", "channel", "identity"),
		PingInterval:  5 * time.Second, MissedPings: 3, ExecDeadline: 30 * time.Second, CancelGrace: 2 * time.Second,
		ReconnectMin: time.Second, ReconnectMax: 30 * time.Second, MaxInflight: 4, OutputCap: 524288,
		HandshakeDeadline: 10 * time.Second, HelloCap: 4096, MaxPreAuth: 64, FirstConnectionTimeout: 30 * time.Second,
	}
}

func TestK8sChannelResolverDefaultsMatchTheOperatorContract(t *testing.T) {
	city := filepath.Join(t.TempDir(), "does-not-exist")
	cfg := K8sConfig{ChannelEndpoint: "wss://127.0.0.1:8443"}
	got, err := cfg.ResolveChannel(city, channelNoEnv)
	if err != nil || !reflect.DeepEqual(got, channelResolverDefaults(city)) {
		t.Fatalf("enabled defaults = %+v, %v; want %+v", got, err, channelResolverDefaults(city))
	}
}

type channelResolveKey struct {
	key, field, toml, env string
	system                bool
}

func channelResolveKeys(t *testing.T) []channelResolveKey {
	t.Helper()
	root := filepath.Join(t.TempDir(), "not-created")
	return []channelResolveKey{
		{"channel_endpoint", "Endpoint", "wss://127.0.0.1:8443", "wss://127.0.0.1:9443/box", false},
		{"channel_listen", "ListenAddr", "127.0.0.1:8443", "[::1]:9443", false},
		{"channel_trust", "Trust", "pinned", "system", true},
		{"channel_tls_cert_file", "TLSCertFile", filepath.Join(root, "old-cert"), filepath.Join(root, "new-cert"), true},
		{"channel_tls_key_file", "TLSKeyFile", filepath.Join(root, "old-key"), filepath.Join(root, "new-key"), true},
		{"channel_master_key_file", "MasterKeyFile", filepath.Join(root, "old-master"), filepath.Join(root, "new-master"), false},
		{"channel_ping_interval", "PingInterval", "2s", "3s", false},
		{"channel_missed_pings", "MissedPings", "4", "5", false},
		{"channel_exec_deadline", "ExecDeadline", "17s", "19s", false},
		{"channel_cancel_grace", "CancelGrace", "700ms", "900ms", false},
		{"channel_reconnect_min", "ReconnectMin", "150ms", "250ms", false},
		{"channel_reconnect_max", "ReconnectMax", "2300ms", "3300ms", false},
		{"channel_max_inflight", "MaxInflight", "7", "9", false},
		{"channel_output_cap_bytes", "OutputCap", "131071", "131073", false},
		{"channel_handshake_deadline", "HandshakeDeadline", "130ms", "170ms", false},
		{"channel_hello_cap_bytes", "HelloCap", "8192", "16384", false},
		{"channel_max_pre_auth", "MaxPreAuth", "7", "9", false},
		{"channel_first_connection_timeout", "FirstConnectionTimeout", "650ms", "950ms", false},
	}
}

func channelResolveFixture(t *testing.T, row channelResolveKey) K8sConfig {
	t.Helper()
	cfg := K8sConfig{ChannelEndpoint: "wss://127.0.0.1:8443", ChannelListen: "127.0.0.1:8443"}
	if row.system {
		root := filepath.Join(t.TempDir(), "not-created")
		cfg.ChannelTrust, cfg.ChannelTLSCertFile, cfg.ChannelTLSKeyFile = "system", filepath.Join(root, "cert"), filepath.Join(root, "key")
	}
	field, _ := k8sChannelField(t, cfg, row.key)
	value := reflect.ValueOf(&cfg).Elem().FieldByIndex(field.Index)
	if value.Kind() == reflect.String {
		value.SetString(row.toml)
	} else {
		number, err := strconv.Atoi(row.toml)
		if err != nil {
			t.Fatal(err)
		}
		value.Set(reflect.ValueOf(&number))
	}
	return cfg
}

func TestK8sChannelResolverEnvOverridesEveryTOMLKey(t *testing.T) {
	for _, row := range channelResolveKeys(t) {
		t.Run(row.key, func(t *testing.T) {
			cfg := channelResolveFixture(t, row)
			_, input := k8sChannelField(t, cfg, row.key)
			var originalCount int64
			if input.Kind() == reflect.Pointer {
				originalCount = input.Elem().Int()
			}
			name := "GC_K8S_" + strings.ToUpper(row.key)
			getenv := func(key string) string {
				if key == name {
					return " \t" + row.env + "\n"
				}
				return ""
			}
			got, err := cfg.ResolveChannel(filepath.Join(t.TempDir(), "missing-city"), getenv)
			if err != nil {
				t.Fatal(err)
			}
			value := reflect.ValueOf(got).FieldByName(row.field)
			want := row.env
			if value.IsValid() && value.Type() == reflect.TypeFor[time.Duration]() {
				duration, parseErr := time.ParseDuration(row.env)
				if parseErr != nil {
					t.Fatal(parseErr)
				}
				want = duration.String()
			}
			if !value.IsValid() || fmt.Sprint(value.Interface()) != want {
				t.Fatalf("effective %s = %v, want env %q", row.key, got, row.env)
			}
			if input.Kind() == reflect.Pointer && input.Elem().Int() != originalCount {
				t.Fatalf("resolver mutated the caller's %s count pointer", row.key)
			}
		})
	}
}

func TestK8sChannelResolverBlankEnvIsUnsetForEveryKey(t *testing.T) {
	for _, blank := range []string{"", " \t\n"} {
		t.Run(strconv.Quote(blank), func(t *testing.T) {
			city := filepath.Join(t.TempDir(), "missing-city")
			cfg := K8sConfig{ChannelEndpoint: "wss://127.0.0.1:8443"}
			got, err := cfg.ResolveChannel(city, func(string) string { return blank })
			if err != nil || !reflect.DeepEqual(got, channelResolverDefaults(city)) {
				t.Fatalf("blank env replaced TOML/defaults: %+v, %v", got, err)
			}
		})
	}
}

func assertChannelResolverRefusal(t *testing.T, cfg K8sConfig, key, value string) {
	t.Helper()
	name := "GC_K8S_" + strings.ToUpper(key)
	_, err := cfg.ResolveChannel(filepath.Join(t.TempDir(), "missing-city"), func(field string) string {
		if field == name {
			return value
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "[session.k8s] "+key) || !strings.Contains(err.Error(), name) {
		t.Fatalf("bad env %s lacks exact config/env context: %v", key, err)
	}
	if strings.Contains(err.Error(), "private-canary") {
		t.Fatal("strict channel resolver echoed an input value")
	}
}

func TestK8sChannelResolverBadEnvNeverFallsBackToValidTOML(t *testing.T) {
	for _, row := range channelResolveKeys(t) {
		t.Run(row.key, func(t *testing.T) {
			cfg := channelResolveFixture(t, row)
			if row.key == "channel_trust" {
				cfg.ChannelTrust = "system" // Keep the un-overridden TOML fully valid.
			}
			assertChannelResolverRefusal(t, cfg, row.key, "private-canary")
		})
	}
}

func TestK8sChannelResolverRejectsEveryRangeAndShapeBoundary(t *testing.T) {
	invalid := map[string][]string{
		"channel_endpoint":      {"ws://private-canary.invalid:8443", "https://private-canary.invalid", "wss:///private-canary", "wss://user:private-canary@host:8443", "wss://host:8443?private-canary", "wss://host:8443?", "wss://host:8443#private-canary", "wss://host:8443#", "wss://host:", "wss://host:0", "wss://host:65536", "wss://host:private-canary", "wss://0.0.0.0:8443", "wss://[::]:8443"},
		"channel_listen":        {":8443", "private-canary.invalid:8443", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:", "[fe80::1%private-canary]:8443"},
		"channel_trust":         {"Pinned", "private-canary"},
		"channel_tls_cert_file": {"relative/private-canary"}, "channel_tls_key_file": {"relative/private-canary"}, "channel_master_key_file": {"relative/private-canary"},
		"channel_ping_interval":            {"0s", "-1ns", "60000000001ns", "9223372036854775808ns", "private-canary"},
		"channel_missed_pings":             {"0", "-1", "11", "9223372036854775808", "1.5", "private-canary"},
		"channel_exec_deadline":            {"0s", "-1ns", "3600000000001ns", "9223372036854775808ns", "private-canary"},
		"channel_cancel_grace":             {"0s", "-1ns", "60000000001ns", "9223372036854775808ns", "private-canary"},
		"channel_reconnect_min":            {"0s", "-1ns", "600000000001ns", "9223372036854775808ns", "private-canary"},
		"channel_reconnect_max":            {"0s", "-1ns", "600000000001ns", "9223372036854775808ns", "private-canary"},
		"channel_max_inflight":             {"0", "-1", "65", "9223372036854775808", "private-canary"},
		"channel_output_cap_bytes":         {"0", "-1", "1048577", "9223372036854775808", "private-canary"},
		"channel_handshake_deadline":       {"0s", "-1ns", "60000000001ns", "9223372036854775808ns", "private-canary"},
		"channel_hello_cap_bytes":          {"0", "-1", "1048577", "9223372036854775808", "private-canary"},
		"channel_max_pre_auth":             {"0", "-1", "1025", "9223372036854775808", "private-canary"},
		"channel_first_connection_timeout": {"0s", "-1ns", "600000000001ns", "9223372036854775808ns", "private-canary"},
	}
	for key, values := range invalid {
		for _, value := range values {
			t.Run(key+"="+value, func(t *testing.T) {
				cfg := K8sConfig{ChannelEndpoint: "wss://127.0.0.1:8443", ChannelListen: "127.0.0.1:8443"}
				if key == "channel_tls_cert_file" || key == "channel_tls_key_file" {
					root := filepath.Join(t.TempDir(), "missing")
					cfg.ChannelTrust, cfg.ChannelTLSCertFile, cfg.ChannelTLSKeyFile = "system", filepath.Join(root, "cert"), filepath.Join(root, "key")
				}
				assertChannelResolverRefusal(t, cfg, key, value)
			})
		}
	}
}

func TestK8sChannelResolverDoesNotTrimTOML(t *testing.T) {
	for _, value := range []string{" pinned", "pinned "} {
		t.Run(strconv.Quote(value), func(t *testing.T) {
			cfg := K8sConfig{ChannelEndpoint: "wss://127.0.0.1:8443", ChannelTrust: value}
			_, err := cfg.ResolveChannel("", channelNoEnv)
			if err == nil || !strings.Contains(err.Error(), "[session.k8s] channel_trust") {
				t.Fatalf("TOML enum was silently trimmed: %v", err)
			}
		})
	}
}

func TestK8sChannelResolverDisabledValidatesOnlyPresentKeys(t *testing.T) {
	one := 1
	root := filepath.Join(t.TempDir(), "missing")
	for _, cfg := range []K8sConfig{
		{},
		{ChannelTrust: "system"},
		{ChannelListen: "0.0.0.0:8443"},
		{ChannelPingInterval: "7s"},
		{ChannelTLSCertFile: filepath.Join(root, "cert")},
		{ChannelMasterKeyFile: filepath.Join(root, "master")},
		{ChannelHelloCapBytes: &one},
	} {
		got, err := cfg.ResolveChannel("not-an-existing-city", channelNoEnv)
		if err != nil || !reflect.DeepEqual(got, K8sChannel{}) {
			t.Fatalf("disabled channel activated or required absent cross-fields: %+v, %v", got, err)
		}
	}
	cfg := K8sConfig{ChannelTrust: "private-canary"}
	_, err := cfg.ResolveChannel("", channelNoEnv)
	if err == nil || !strings.Contains(err.Error(), "[session.k8s] channel_trust") || strings.Contains(err.Error(), "private-canary") {
		t.Fatalf("disabled typo was ignored or echoed: %v", err)
	}
}

func TestK8sChannelResolverEnvCanEnableAnOtherwiseDisabledFile(t *testing.T) {
	city := filepath.Join(t.TempDir(), "not-created")
	got, err := (K8sConfig{}).ResolveChannel(city, func(key string) string {
		if key == "GC_K8S_CHANNEL_ENDPOINT" {
			return " wss://127.0.0.1:8443 "
		}
		return ""
	})
	if err != nil || !reflect.DeepEqual(got, channelResolverDefaults(city)) {
		t.Fatalf("env-only activation = %+v, %v", got, err)
	}
}

func TestK8sChannelResolverDisabledRejectsInvalidPresentEnv(t *testing.T) {
	assertChannelResolverRefusal(t, K8sConfig{}, "channel_hello_cap_bytes", "0")
}

func TestK8sChannelResolverListenerSelectionNeverInfersWildcard(t *testing.T) {
	for _, row := range []struct{ endpoint, listen, want string }{
		{"wss://127.0.0.1:8443/box", "", "127.0.0.1:8443"},
		{"wss://[::1]:8443", "", "[::1]:8443"},
		{"wss://hub.example.invalid:8443/box", "127.0.0.1:9443", "127.0.0.1:9443"},
		{"wss://127.0.0.1:8443", "0.0.0.0:9443", "0.0.0.0:9443"},
		{"wss://[::1]:8443", "[::]:9443", "[::]:9443"},
	} {
		t.Run(row.endpoint+"/"+row.listen, func(t *testing.T) {
			got, err := (K8sConfig{ChannelEndpoint: row.endpoint, ChannelListen: row.listen}).ResolveChannel("", channelNoEnv)
			if err != nil || got.ListenAddr != row.want || got.Endpoint != row.endpoint {
				t.Fatalf("listener/endpoint = %+v, %v; want bind %s and verbatim endpoint", got, err, row.want)
			}
		})
	}
	for _, endpoint := range []string{"wss://127.0.0.1", "wss://[::1]", "wss://hub.example.invalid:8443"} {
		_, err := (K8sConfig{ChannelEndpoint: endpoint}).ResolveChannel("", channelNoEnv)
		if err == nil || !strings.Contains(err.Error(), "channel_endpoint") || !strings.Contains(err.Error(), "channel_listen") {
			t.Fatalf("implicit bind without a literal and explicit port = %v", err)
		}
	}
}

func TestK8sChannelResolverAcceptsInclusiveNumericBounds(t *testing.T) {
	one, ten, sixtyFour, maxBytes, maxPreAuth := 1, 10, 64, 1048576, 1024
	for _, row := range []struct {
		name string
		cfg  K8sConfig
	}{
		{"minimum", K8sConfig{
			ChannelPingInterval: "1ns", ChannelMissedPings: &one, ChannelExecDeadline: "1ns", ChannelCancelGrace: "1ns",
			ChannelReconnectMin: "1ns", ChannelReconnectMax: "1ns", ChannelMaxInflight: &one, ChannelOutputCapBytes: &one,
			ChannelHandshakeDeadline: "1ns", ChannelHelloCapBytes: &one, ChannelMaxPreAuth: &one, ChannelFirstConnectionTimeout: "1ns",
		}},
		{"ceiling", K8sConfig{
			ChannelPingInterval: "1m", ChannelMissedPings: &ten, ChannelExecDeadline: "1h", ChannelCancelGrace: "1m",
			ChannelReconnectMin: "10m", ChannelReconnectMax: "10m", ChannelMaxInflight: &sixtyFour, ChannelOutputCapBytes: &maxBytes,
			ChannelHandshakeDeadline: "1m", ChannelHelloCapBytes: &maxBytes, ChannelMaxPreAuth: &maxPreAuth, ChannelFirstConnectionTimeout: "10m",
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			cfg := row.cfg
			cfg.ChannelEndpoint = "wss://127.0.0.1:8443"
			got, err := cfg.ResolveChannel(filepath.Join(t.TempDir(), "missing-city"), channelNoEnv)
			if err != nil || !got.Enabled {
				t.Fatalf("inclusive %s bounds were refused: %+v, %v", row.name, got, err)
			}
			if got.ReconnectMin != got.ReconnectMax {
				t.Fatal("equal reconnect bounds were changed")
			}
		})
	}
}

func TestK8sChannelResolverCrossFieldErrorsNameBothKeys(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-created")
	for _, row := range []struct {
		name  string
		cfg   K8sConfig
		other string
	}{
		{"pinned certificate", K8sConfig{ChannelTLSCertFile: filepath.Join(root, "cert")}, "channel_tls_cert_file"},
		{"pinned key", K8sConfig{ChannelTLSKeyFile: filepath.Join(root, "key")}, "channel_tls_key_file"},
		{"system missing certificate", K8sConfig{ChannelTrust: "system", ChannelTLSKeyFile: filepath.Join(root, "key")}, "channel_tls_cert_file"},
		{"system missing key", K8sConfig{ChannelTrust: "system", ChannelTLSCertFile: filepath.Join(root, "cert")}, "channel_tls_key_file"},
		{"backoff inverted", K8sConfig{ChannelReconnectMin: "2s", ChannelReconnectMax: "1s"}, "channel_reconnect_max"},
	} {
		t.Run(row.name, func(t *testing.T) {
			cfg := row.cfg
			cfg.ChannelEndpoint = "wss://127.0.0.1:8443"
			_, err := cfg.ResolveChannel(root, channelNoEnv)
			first := "channel_trust"
			if row.name == "backoff inverted" {
				first = "channel_reconnect_min"
			}
			if err == nil || !strings.Contains(err.Error(), "[session.k8s]") || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), row.other) {
				t.Fatalf("cross-field error did not name %s and %s: %v", first, row.other, err)
			}
		})
	}
}

func TestK8sChannelResolverPreservesSystemPathBytesWithoutReadingFiles(t *testing.T) {
	city := filepath.Join(t.TempDir(), "not-created")
	cfg := K8sConfig{
		ChannelEndpoint: "wss://127.0.0.1:8443", ChannelTrust: "system",
		ChannelTLSCertFile: filepath.Join(city, "certificate "), ChannelTLSKeyFile: filepath.Join(city, "key "),
		ChannelMasterKeyFile: filepath.Join(city, "master "),
	}
	got, err := cfg.ResolveChannel(city, channelNoEnv)
	if err != nil || got.TLSCertFile != cfg.ChannelTLSCertFile || got.TLSKeyFile != cfg.ChannelTLSKeyFile || got.MasterKeyFile != cfg.ChannelMasterKeyFile || got.IdentityDir != "" {
		t.Fatalf("system paths were trimmed, read, defaulted or given a pinned identity: %+v, %v", got, err)
	}
}
