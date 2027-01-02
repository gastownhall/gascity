package config

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// The config boundary is TOML, not Go field names or a new resolver API.
// The exact operator names and declarations are the architect's A4 contract.
func k8sChannelField(t *testing.T, cfg K8sConfig, key string) (reflect.StructField, reflect.Value) {
	t.Helper()
	typ, value := reflect.TypeOf(cfg), reflect.ValueOf(cfg)
	for index := range typ.NumField() {
		field := typ.Field(index)
		if strings.Split(field.Tag.Get("toml"), ",")[0] == key {
			return field, value.Field(index)
		}
	}
	t.Fatalf("session.k8s has no operator config field %s", key)
	return reflect.StructField{}, reflect.Value{}
}

func TestK8sChannelParsesEveryOperatorInput(t *testing.T) {
	inputs := []struct {
		key, literal, value string
	}{
		{"channel_endpoint", `"wss://hub.example.invalid:8443"`, "wss://hub.example.invalid:8443"},
		{"channel_listen", `"127.0.0.1:8443"`, "127.0.0.1:8443"},
		{"channel_trust", `"pinned"`, "pinned"},
		{"channel_master_key_file", `"/operator/private/master"`, "/operator/private/master"},
		{"channel_tls_cert_file", `"/operator/tls/cert.pem"`, "/operator/tls/cert.pem"},
		{"channel_tls_key_file", `"/operator/tls/key.pem"`, "/operator/tls/key.pem"},
		{"channel_handshake_deadline", `"130ms"`, "130ms"},
		{"channel_hello_cap_bytes", "8192", "8192"},
		{"channel_max_pre_auth", "7", "7"},
		{"channel_ping_interval", `"3s"`, "3s"},
		{"channel_missed_pings", "4", "4"},
		{"channel_exec_deadline", `"17s"`, "17s"},
		{"channel_cancel_grace", `"700ms"`, "700ms"},
		{"channel_reconnect_min", `"150ms"`, "150ms"},
		{"channel_reconnect_max", `"2300ms"`, "2300ms"},
		{"channel_max_inflight", "7", "7"},
		{"channel_output_cap_bytes", "131071", "131071"},
		{"channel_first_connection_timeout", `"650ms"`, "650ms"},
	}
	for _, input := range inputs {
		t.Run(input.key, func(t *testing.T) {
			cfg, err := Parse([]byte("[session.k8s]\n" + input.key + " = " + input.literal + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			_, value := k8sChannelField(t, cfg.Session.K8s, input.key)
			if value.Kind() == reflect.Pointer {
				if value.IsNil() {
					t.Fatal("explicit count was lost")
				}
				value = value.Elem()
			}
			if got := fmt.Sprint(value.Interface()); got != input.value {
				t.Fatalf("parsed %s = %q, want %q", input.key, got, input.value)
			}
		})
	}
}

func TestK8sChannelDefaultsRemainOffAndArePublished(t *testing.T) {
	cfg, err := Parse([]byte("[session]\nprovider = \"k8s\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, endpoint := k8sChannelField(t, cfg.Session.K8s, "channel_endpoint")
	if endpoint.Kind() != reflect.String || endpoint.String() != "" {
		t.Fatal("an absent endpoint enabled the runtime channel")
	}
	for key, want := range map[string]string{
		"channel_trust": "pinned", "channel_hello_cap_bytes": "4096",
		"channel_ping_interval": "5s", "channel_missed_pings": "3",
		"channel_exec_deadline": "30s", "channel_cancel_grace": "2s",
		"channel_reconnect_min": "1s", "channel_reconnect_max": "30s",
		"channel_max_inflight": "4", "channel_output_cap_bytes": "524288",
		"channel_handshake_deadline": "10s", "channel_max_pre_auth": "64", "channel_first_connection_timeout": "30s",
	} {
		t.Run(key, func(t *testing.T) {
			field, _ := k8sChannelField(t, cfg.Session.K8s, key)
			var got string
			for _, tag := range strings.Split(field.Tag.Get("jsonschema"), ",") {
				if strings.HasPrefix(tag, "default=") {
					got = strings.TrimPrefix(tag, "default=")
				}
			}
			if got != want {
				t.Fatalf("published %s default = %q, want %q", key, got, want)
			}
		})
	}
}

func TestK8sChannelLoaderRejectsInvalidTrustAndListenerInputs(t *testing.T) {
	for _, input := range []struct{ key, literal string }{
		{"channel_endpoint", `"https://private-canary.invalid"`},
		{"channel_endpoint", `"wss:///private-canary"`},
		{"channel_trust", `"private-canary"`},
		{"channel_trust", `"PINNED"`},
		{"channel_trust", `"system "`},
		{"channel_listen", `"127.0.0.1:70000"`},
		{"channel_listen", `"127.0.0.1:-1"`},
		{"channel_listen", `"private-canary:no-port"`},
	} {
		t.Run(input.key+"="+input.literal, func(t *testing.T) {
			loadInvalidK8sChannel(t, input.key, input.literal)
		})
	}
}

func TestK8sChannelLoaderRejectsNonpositiveAndOverflowedLimits(t *testing.T) {
	for _, key := range []string{
		"channel_handshake_deadline", "channel_ping_interval", "channel_exec_deadline", "channel_cancel_grace",
		"channel_reconnect_min", "channel_reconnect_max", "channel_first_connection_timeout",
	} {
		for _, literal := range []string{`"0s"`, `"-1ns"`, `"9223372036854775808ns"`, `"private-canary"`} {
			t.Run(key+"="+literal, func(t *testing.T) { loadInvalidK8sChannel(t, key, literal) })
		}
	}
	for _, key := range []string{"channel_hello_cap_bytes", "channel_max_pre_auth", "channel_missed_pings", "channel_max_inflight", "channel_output_cap_bytes"} {
		for _, literal := range []string{"0", "-1", "9223372036854775808"} {
			t.Run(key+"="+literal, func(t *testing.T) { loadInvalidK8sChannel(t, key, literal) })
		}
	}
}

func TestK8sChannelLoaderRejectsValuesTheBoxWouldClamp(t *testing.T) {
	for key, literal := range map[string]string{
		"channel_hello_cap_bytes": "1048577", "channel_missed_pings": "11", "channel_max_inflight": "65", "channel_output_cap_bytes": "1048577",
		"channel_ping_interval": `"60000000001ns"`, "channel_exec_deadline": `"3600000000001ns"`,
		"channel_cancel_grace": `"60000000001ns"`, "channel_reconnect_min": `"600000000001ns"`, "channel_reconnect_max": `"600000000001ns"`,
	} {
		t.Run(key, func(t *testing.T) { loadInvalidK8sChannel(t, key, literal) })
	}
}

func loadInvalidK8sChannel(t *testing.T, key, literal string) {
	t.Helper()
	values := map[string]string{
		"channel_endpoint": `"wss://127.0.0.1:8443"`, "channel_listen": `"127.0.0.1:8443"`, "channel_trust": `"pinned"`,
	}
	values[key] = literal
	var text strings.Builder
	text.WriteString("[workspace]\nname = \"channel-test\"\n[session]\nprovider = \"k8s\"\n[session.k8s]\n")
	for field, value := range values {
		fmt.Fprintf(&text, "%s = %s\n", field, value)
	}
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(text.String())
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil || !strings.Contains(err.Error(), key) {
		t.Fatalf("invalid %s was not refused with field context: %v", key, err)
	}
}

func TestK8sChannelLoaderAcceptsInclusiveSharedCeilings(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "channel-test"
[session]
provider = "k8s"
[session.k8s]
channel_endpoint = "wss://127.0.0.1:8443"
channel_listen = "127.0.0.1:8443"
channel_trust = "pinned"
channel_hello_cap_bytes = 1048576
channel_missed_pings = 10
channel_max_inflight = 64
channel_output_cap_bytes = 1048576
channel_ping_interval = "1m"
channel_exec_deadline = "1h"
channel_cancel_grace = "1m"
channel_reconnect_min = "10m"
channel_reconnect_max = "10m"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("inclusive upper bounds were refused: %v", err)
	}
	_, value := k8sChannelField(t, cfg.Session.K8s, "channel_output_cap_bytes")
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Int() != 1048576 {
		t.Fatal("loader clamped the inclusive output-cap ceiling")
	}
}

func TestK8sChannelLoaderRejectsTrustFileConflictsAndBackoffInversion(t *testing.T) {
	cert, key := filepath.Join(t.TempDir(), "cert"), filepath.Join(t.TempDir(), "key")
	for _, tc := range []struct{ name, fields, want string }{
		{"pinned certificate", fmt.Sprintf("channel_trust = \"pinned\"\nchannel_tls_cert_file = %q", cert), "channel_tls_cert_file"},
		{"pinned key", fmt.Sprintf("channel_trust = \"pinned\"\nchannel_tls_key_file = %q", key), "channel_tls_key_file"},
		{"system missing certificate", fmt.Sprintf("channel_trust = \"system\"\nchannel_tls_key_file = %q", key), "channel_tls_cert_file"},
		{"system missing key", fmt.Sprintf("channel_trust = \"system\"\nchannel_tls_cert_file = %q", cert), "channel_tls_key_file"},
		{"backoff inverted", "channel_reconnect_min = \"2s\"\nchannel_reconnect_max = \"1s\"", "channel_reconnect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte("[workspace]\nname = \"channel-test\"\n[session]\nprovider = \"k8s\"\n[session.k8s]\nchannel_endpoint = \"wss://127.0.0.1:8443\"\n" + tc.fields + "\n")
			_, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid trust/backoff combination = %v, want %s context", err, tc.want)
			}
		})
	}
}

func TestK8sChannelCountsPreserveExplicitZero(t *testing.T) {
	for _, key := range []string{"channel_hello_cap_bytes", "channel_max_pre_auth", "channel_missed_pings", "channel_max_inflight", "channel_output_cap_bytes"} {
		t.Run(key, func(t *testing.T) {
			explicit, err := Parse([]byte("[session.k8s]\n" + key + " = 0\n"))
			if err != nil {
				t.Fatal(err)
			}
			_, value := k8sChannelField(t, explicit.Session.K8s, key)
			if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Int || value.Elem().Int() != 0 {
				t.Fatal("explicit zero was defaulted or erased before validation")
			}
			absent, err := Parse([]byte("[session.k8s]\n"))
			if err != nil {
				t.Fatal(err)
			}
			_, value = k8sChannelField(t, absent.Session.K8s, key)
			if value.Kind() != reflect.Pointer || !value.IsNil() {
				t.Fatal("an absent count became an explicit value before resolution")
			}
		})
	}
}

func TestK8sChannelLoadCannotRepairIncompleteTOMLFromAmbientEnv(t *testing.T) {
	t.Setenv("GC_K8S_CHANNEL_TLS_CERT_FILE", filepath.Join(t.TempDir(), "cert"))
	t.Setenv("GC_K8S_CHANNEL_TLS_KEY_FILE", filepath.Join(t.TempDir(), "key"))
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte("[workspace]\nname = \"channel-test\"\n[session]\nprovider = \"k8s\"\n[session.k8s]\nchannel_endpoint = \"wss://127.0.0.1:8443\"\nchannel_trust = \"system\"\n")
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil || !strings.Contains(err.Error(), "[session.k8s]") || !strings.Contains(err.Error(), "channel_tls_") {
		t.Fatalf("ambient env repaired incomplete system-trust TOML at load: %v", err)
	}
}

func TestK8sChannelLoadIgnoresAnInvalidAmbientOverride(t *testing.T) {
	t.Setenv("GC_K8S_CHANNEL_TRUST", "private-canary")
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte("[workspace]\nname = \"channel-test\"\n[session.k8s]\nchannel_endpoint = \"wss://127.0.0.1:8443\"\n")
	if _, _, err := LoadWithIncludes(fs, "/city/city.toml"); err != nil {
		t.Fatalf("load consulted ambient channel env: %v", err)
	}
}

func TestK8sChannelIncludesKeepWholeSessionReplacement(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte("include = [\"infra.toml\"]\n[workspace]\nname = \"channel-test\"\n[session]\nprovider = \"k8s\"\n[session.k8s]\nchannel_endpoint = \"wss://127.0.0.1:8443\"\nchannel_ping_interval = \"7s\"\n")
	fs.Files["/city/infra.toml"] = []byte("[session]\nprovider = \"k8s\"\n[session.k8s]\nchannel_endpoint = \"wss://127.0.0.1:9443\"\nchannel_hello_cap_bytes = 8192\n")
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Session.K8s
	if got.ChannelEndpoint != "wss://127.0.0.1:9443" || got.ChannelPingInterval != "" || got.ChannelHelloCapBytes == nil || *got.ChannelHelloCapBytes != 8192 {
		t.Fatalf("include merged channel keys instead of replacing the session: %+v", got)
	}
}
