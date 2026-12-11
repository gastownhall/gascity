package config

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/fsys"
)

// The config boundary is TOML, not Go field names or a new resolver API.
// Clause (c)'s placeholder names follow K8sConfig's existing flat convention.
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
		{"channel_hello_cap", "8192", "8192"},
		{"channel_max_pre_auth", "7", "7"},
		{"channel_ping_interval", `"3s"`, "3s"},
		{"channel_missed_pings", "4", "4"},
		{"channel_exec_deadline", `"17s"`, "17s"},
		{"channel_cancel_grace", `"700ms"`, "700ms"},
		{"channel_reconnect_min", `"150ms"`, "150ms"},
		{"channel_reconnect_max", `"2300ms"`, "2300ms"},
		{"channel_max_inflight", "7", "7"},
		{"channel_output_cap", "131071", "131071"},
		{"channel_start_window", `"650ms"`, "650ms"},
	}
	for _, input := range inputs {
		t.Run(input.key, func(t *testing.T) {
			cfg, err := Parse([]byte("[session.k8s]\n" + input.key + " = " + input.literal + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			_, value := k8sChannelField(t, cfg.Session.K8s, input.key)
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
		"channel_trust": "pinned", "channel_hello_cap": "4096",
		"channel_ping_interval": "5s", "channel_missed_pings": "3",
		"channel_exec_deadline": "30s", "channel_cancel_grace": "2s",
		"channel_reconnect_min": "1s", "channel_reconnect_max": "30s",
		"channel_max_inflight": "4", "channel_output_cap": "524288",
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
		"channel_reconnect_min", "channel_reconnect_max", "channel_start_window",
	} {
		for _, literal := range []string{`"0s"`, `"-1ns"`, `"9223372036854775808ns"`, `"private-canary"`} {
			t.Run(key+"="+literal, func(t *testing.T) { loadInvalidK8sChannel(t, key, literal) })
		}
	}
	for _, key := range []string{"channel_hello_cap", "channel_max_pre_auth", "channel_missed_pings", "channel_max_inflight", "channel_output_cap"} {
		for _, literal := range []string{"0", "-1", "9223372036854775808"} {
			t.Run(key+"="+literal, func(t *testing.T) { loadInvalidK8sChannel(t, key, literal) })
		}
	}
}

func TestK8sChannelLoaderRejectsValuesTheBoxWouldClamp(t *testing.T) {
	for key, literal := range map[string]string{
		"channel_hello_cap": "1048577", "channel_missed_pings": "11", "channel_max_inflight": "65", "channel_output_cap": "1048577",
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
channel_hello_cap = 1048576
channel_missed_pings = 10
channel_max_inflight = 64
channel_output_cap = 1048576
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
	_, value := k8sChannelField(t, cfg.Session.K8s, "channel_output_cap")
	if fmt.Sprint(value.Interface()) != "1048576" {
		t.Fatal("loader clamped the inclusive output-cap ceiling")
	}
}

func TestK8sChannelLoaderRejectsTrustFileConflictsAndBackoffInversion(t *testing.T) {
	for _, tc := range []struct{ name, fields, want string }{
		{"pinned certificate", "channel_trust = \"pinned\"\nchannel_tls_cert_file = \"/cert\"", "channel_tls_cert_file"},
		{"pinned key", "channel_trust = \"pinned\"\nchannel_tls_key_file = \"/key\"", "channel_tls_key_file"},
		{"system missing certificate", "channel_trust = \"system\"\nchannel_tls_key_file = \"/key\"", "channel_tls_cert_file"},
		{"system missing key", "channel_trust = \"system\"\nchannel_tls_cert_file = \"/cert\"", "channel_tls_key_file"},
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

func TestK8sChannelUnspecifiedTimingDefaultsArePositive(t *testing.T) {
	for _, key := range []string{"channel_start_window", "channel_handshake_deadline", "channel_max_pre_auth"} {
		t.Run(key, func(t *testing.T) {
			field, _ := k8sChannelField(t, K8sConfig{}, key)
			var value string
			for _, tag := range strings.Split(field.Tag.Get("jsonschema"), ",") {
				if strings.HasPrefix(tag, "default=") {
					value = strings.TrimPrefix(tag, "default=")
				}
			}
			if key == "channel_max_pre_auth" {
				count, err := strconv.Atoi(value)
				if err != nil || count <= 0 {
					t.Fatalf("published %s default is not positive: %q", key, value)
				}
			} else if duration, err := time.ParseDuration(value); err != nil || duration <= 0 {
				t.Fatalf("published %s default is not a positive duration: %q", key, value)
			}
		})
	}
}
