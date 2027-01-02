package boxchannel

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestTypedBoxSettingsRoundTrip(t *testing.T) {
	// City-config defaults belong to the provider scope. Here they and custom
	// values are Secret parameters, never independently filled in.
	for _, want := range []boxSettings{
		{PingInterval: 5 * time.Second, MissedPings: 3, ExecDeadline: 30 * time.Second, CancelGrace: 2 * time.Second, ReconnectMin: time.Second, ReconnectMax: 30 * time.Second, MaxInflight: 4, OutputCap: 512 << 10},
		{PingInterval: 2 * time.Second, MissedPings: 4, ExecDeadline: 20 * time.Second, CancelGrace: time.Second, ReconnectMin: 2 * time.Second, ReconnectMax: 20 * time.Second, MaxInflight: 3, OutputCap: 256 << 10},
	} {
		wire, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeBoxSettings(wire)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("typed settings changed valid values: got=%+v want=%+v err=%v", got, want, err)
		}
	}
}

func TestBoxSettingsRejectMalformedOrWrongTypeRecords(t *testing.T) {
	for _, wire := range []string{"", "{", "null", "[]", "{}", `{"ping_interval":true}`, `{"max_inflight":"unbounded"}`, `{"output_cap":9223372036854775808}`} {
		if _, err := decodeBoxSettings([]byte(wire)); err == nil {
			t.Errorf("accepted malformed/wrong-type settings %q", wire)
		}
	}
}

func TestBoxSettingsClampUnsafeResourceValues(t *testing.T) {
	for _, value := range []int{-1, 0, math.MaxInt} {
		input := boxSettings{PingInterval: time.Duration(value), MissedPings: value, ExecDeadline: time.Duration(value), CancelGrace: time.Duration(value), ReconnectMin: time.Duration(value), ReconnectMax: time.Duration(value), MaxInflight: value, OutputCap: value}
		wire, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		settings, err := decodeBoxSettings(wire)
		if err != nil {
			t.Fatalf("valid typed record should range-clamp: %v", err)
		}
		if settings.PingInterval <= 0 || settings.MissedPings <= 0 || settings.ExecDeadline <= 0 || settings.CancelGrace <= 0 || settings.ReconnectMin <= 0 || settings.ReconnectMax < settings.ReconnectMin || settings.MaxInflight <= 0 || settings.OutputCap <= 0 || settings.OutputCap > 1<<20 {
			t.Errorf("unsafe/unbounded box settings survived clamping: %+v", settings)
		}
	}
}

func TestBoxSettingsExcludeHubOnlyAndProtocolConstantKnobs(t *testing.T) {
	typ := reflect.TypeFor[boxSettings]()
	for i := range typ.NumField() {
		name := typ.Field(i).Tag.Get("json")
		for _, forbidden := range []string{"listen", "master_key", "first_connection_window", "hello_cap", "pre_auth_deadline", "max_unauthenticated", "control_frame_limit", "stream_chunk_limit"} {
			if name == forbidden {
				t.Errorf("box Secret settings contain hub-only or protocol-constant field %q", name)
			}
		}
	}
}
