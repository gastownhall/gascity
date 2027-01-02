package boxchannel

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"

	"github.com/gastownhall/gascity/internal/clock"
)

func facadeConfig(t *testing.T) HubConfig {
	t.Helper()
	root := t.TempDir()
	return HubConfig{
		Endpoint: "wss://127.0.0.1:8443", TLSMode: "pinned",
		MasterKeyPath: filepath.Join(root, "private", "master"), IdentityDir: filepath.Join(root, "identity"),
		HandshakeDeadline: 5 * time.Second, HelloCap: 4096, MaxPreAuth: 4,
		PingInterval: 5 * time.Second, MissedPings: 3, ExecDeadline: 30 * time.Second,
		CancelGrace: 2 * time.Second, ReconnectMin: time.Second, ReconnectMax: 30 * time.Second,
		MaxInflight: 4, OutputCap: 512 << 10,
		PodSynced: func() bool { return true },
		VerifyPod: func(context.Context, string, string, string) (bool, error) { return true, nil },
		Meter:     noop.NewMeterProvider().Meter("facade-test"),
	}
}

func TestHubFacadeAcceptsFullySpecifiedConfig(t *testing.T) {
	if hub, err := NewHub(facadeConfig(t)); err != nil || hub == nil {
		t.Fatalf("valid explicit facade configuration = %v, %v", hub, err)
	}
}

func TestHubFacadeDefaultsItsRetentionClockToRealTime(t *testing.T) {
	hub, err := NewHub(facadeConfig(t))
	if err != nil || hub == nil {
		t.Fatalf("valid facade configuration = %v", err)
	}
	if _, ok := hub.clock.(clock.Real); !ok {
		t.Fatal("facade did not initialize the approved retention clock to clock.Real")
	}
}

func TestHubFacadeAcceptsInclusiveLimitBoundaries(t *testing.T) {
	for _, boundary := range []string{"minimum", "ceiling"} {
		t.Run(boundary, func(t *testing.T) {
			cfg := facadeConfig(t)
			cfg.HelloCap, cfg.MaxPreAuth = 1, 1
			cfg.HandshakeDeadline, cfg.PingInterval, cfg.ExecDeadline, cfg.CancelGrace = 1, 1, 1, 1
			cfg.MissedPings, cfg.MaxInflight, cfg.OutputCap = 1, 1, 1
			cfg.ReconnectMin, cfg.ReconnectMax = 1, 1
			if boundary == "ceiling" {
				cfg.HelloCap, cfg.PingInterval, cfg.ExecDeadline, cfg.CancelGrace = maxControlBytes, maxPingInterval, maxExecDeadline, maxCancelGrace
				cfg.MissedPings, cfg.MaxInflight, cfg.OutputCap = maxMissedPings, maxInflightCap, maxOutputCap
				cfg.ReconnectMin, cfg.ReconnectMax = maxReconnect, maxReconnect
			}
			if hub, err := NewHub(cfg); err != nil || hub == nil {
				t.Fatalf("inclusive %s configuration = %v, %v", boundary, hub, err)
			}
		})
	}
}

func TestHubFacadeRefusesInvalidFieldsWithoutEcho(t *testing.T) {
	for _, tc := range []struct {
		field string
		value any
	}{
		{"Endpoint", "https://secret-endpoint.invalid/value"},
		{"Endpoint", "wss:///missing-host"},
		{"TLSMode", "secret-unsupported-mode"},
		{"TLSMode", "PINNED"},
		{"TLSMode", "system "},
		{"IdentityDir", ""},
		{"CertFile", "secret-unexpected-certificate"},
		{"KeyFile", "secret-unexpected-key"},
		{"MasterKeyPath", ""},
		{"PodSynced", (func() bool)(nil)},
		{"VerifyPod", (func(context.Context, string, string, string) (bool, error))(nil)},
		{"Meter", nil},
	} {
		t.Run(tc.field, func(t *testing.T) {
			cfg := facadeConfig(t)
			field := reflect.ValueOf(&cfg).Elem().FieldByName(tc.field)
			if tc.value == nil {
				field.SetZero()
			} else {
				field.Set(reflect.ValueOf(tc.value))
			}
			got, err := NewHub(cfg)
			if got != nil || err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.field)) {
				t.Fatalf("invalid %s = %v, %v; want field-naming refusal", tc.field, got, err)
			}
			if strings.Contains(err.Error(), "secret-") {
				t.Error("field validation echoed input")
			}
		})
	}
}

func TestHubFacadeRejectsZeroNegativeAndOversizedLimits(t *testing.T) {
	for _, name := range []string{
		"HandshakeDeadline", "HelloCap", "MaxPreAuth", "PingInterval", "MissedPings", "ExecDeadline",
		"CancelGrace", "ReconnectMin", "ReconnectMax", "MaxInflight", "OutputCap",
	} {
		for _, value := range []int64{0, -1} {
			t.Run(name+"/nonpositive", func(t *testing.T) {
				cfg := facadeConfig(t)
				reflect.ValueOf(&cfg).Elem().FieldByName(name).SetInt(value)
				if got, err := NewHub(cfg); got != nil || err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(name)) {
					t.Fatalf("%s=%d was defaulted or not identified: %v, %v", name, value, got, err)
				}
			})
		}
	}
	for name, ceiling := range map[string]int64{
		"HelloCap": maxControlBytes, "PingInterval": int64(maxPingInterval), "MissedPings": maxMissedPings,
		"ExecDeadline": int64(maxExecDeadline), "CancelGrace": int64(maxCancelGrace),
		"ReconnectMin": int64(maxReconnect), "ReconnectMax": int64(maxReconnect),
		"MaxInflight": maxInflightCap, "OutputCap": maxOutputCap,
	} {
		t.Run(name+"/ceiling", func(t *testing.T) {
			cfg := facadeConfig(t)
			reflect.ValueOf(&cfg).Elem().FieldByName(name).SetInt(ceiling + 1)
			if got, err := NewHub(cfg); got != nil || err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(name)) {
				t.Fatalf("oversized %s was clamped or not identified: %v, %v", name, got, err)
			}
		})
	}
	cfg := facadeConfig(t)
	cfg.ReconnectMax = cfg.ReconnectMin - 1
	if got, err := NewHub(cfg); got != nil || err == nil {
		t.Fatalf("reversed reconnect bounds = %v, %v", got, err)
	}
}

func TestHubFacadeSecretDataRoundTripsAndSurvivesRestart(t *testing.T) {
	cfg := facadeConfig(t)
	cfg.PingInterval, cfg.MissedPings = 3*time.Second, 4
	cfg.ExecDeadline, cfg.CancelGrace = 17*time.Second, 700*time.Millisecond
	cfg.ReconnectMin, cfg.ReconnectMax = 150*time.Millisecond, 2300*time.Millisecond
	cfg.MaxInflight, cfg.OutputCap = 7, 131071
	hub, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	const session, launch = "sample-session", "00112233445566778899aabbccddeeff"
	data, err := hub.BoxSecretData(session, launch)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for key := range data {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"endpoint", "launch_key", "settings.json", "tls_mode", "tls_pin"}; !slices.Equal(keys, want) {
		t.Fatalf("pinned Secret keys = %v, want %v", keys, want)
	}
	settings, err := decodeBoxSettings(data["settings.json"])
	wantSettings := boxSettings{PingInterval: cfg.PingInterval, MissedPings: cfg.MissedPings, ExecDeadline: cfg.ExecDeadline, CancelGrace: cfg.CancelGrace, ReconnectMin: cfg.ReconnectMin, ReconnectMax: cfg.ReconnectMax, MaxInflight: cfg.MaxInflight, OutputCap: cfg.OutputCap}
	if err != nil || settings != wantSettings || string(data["endpoint"]) != cfg.Endpoint || string(data["tls_mode"]) != "pinned" {
		t.Fatalf("Secret settings differ from the validated hub: %+v, %v", settings, err)
	}
	master, err := os.ReadFile(cfg.MasterKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	wantKey, err := deriveLaunchKey(master, session, launch)
	if err != nil || string(data["launch_key"]) != hex.EncodeToString(wantKey) {
		t.Fatal("Secret does not carry the session/launch-derived key")
	}
	certificate, err := loadTLSIdentity(cfg.IdentityDir, "pinned", "", "")
	if err != nil || string(data["tls_pin"]) != hex.EncodeToString(identityPin(t, certificate)) {
		t.Fatal("Secret pin does not match the persisted certificate's SPKI")
	}
	for path, mode := range map[string]os.FileMode{cfg.MasterKeyPath: 0o600, filepath.Dir(cfg.MasterKeyPath): 0o700} {
		info, err := os.Stat(path)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != mode) {
			t.Fatalf("private identity path mode: %v, want %o", err, mode)
		}
	}
	agent := AgentConfig{SecretDir: t.TempDir(), PodInfoDir: t.TempDir()}
	for key, value := range data {
		if err := os.WriteFile(filepath.Join(agent.SecretDir, key), value, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range map[string]string{"session": session, "launch_id": launch, "pod_name": "pod-probe", "pod_uid": "pod-probe-uid"} {
		if err := os.WriteFile(filepath.Join(agent.PodInfoDir, key), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := loadBoxLoopOptions(agent); err != nil {
		t.Fatalf("facade Secret rejected by the actual box loader: %v", err)
	}
	restarted, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	next, err := restarted.BoxSecretData(session, launch)
	if err != nil || !reflect.DeepEqual(data, next) {
		t.Fatal("identity restart changed existing box credentials")
	}
	data["launch_key"][0] ^= 1
	delete(data, "tls_pin")
	fresh, err := hub.BoxSecretData(session, launch)
	if err != nil || !reflect.DeepEqual(fresh, next) {
		t.Fatal("caller mutation altered hub-owned credentials")
	}
	for _, identity := range [][2]string{{"", launch}, {session, ""}, {session, strings.Repeat("AB", 16)}, {session, strings.Repeat("a", 31)}} {
		if values, err := hub.BoxSecretData(identity[0], identity[1]); err == nil || values != nil {
			t.Error("invalid session/launch produced credentials")
		}
	}
	other, err := hub.BoxSecretData(session+"-other", launch)
	if err != nil || bytes.Equal(other["launch_key"], next["launch_key"]) {
		t.Fatal("distinct sessions share a launch key")
	}
}

func TestHubFacadeSystemTrustDoesNotPublishAPinOrPrivateCA(t *testing.T) {
	operatorDir := t.TempDir()
	if _, err := loadTLSIdentity(operatorDir, "pinned", "", ""); err != nil {
		t.Fatal(err)
	}
	before := identityFiles(t, operatorDir)
	cfg := facadeConfig(t)
	cfg.TLSMode, cfg.IdentityDir = "system", ""
	cfg.CertFile, cfg.KeyFile = filepath.Join(operatorDir, pinnedCertFile), filepath.Join(operatorDir, pinnedKeyFile)
	hub, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	data, err := hub.BoxSecretData("sample-session", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for key := range data {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"endpoint", "launch_key", "settings.json", "tls_mode"}; !slices.Equal(keys, want) || string(data["tls_mode"]) != "system" {
		t.Fatalf("system Secret keys = %v, want %v and tls_mode=system", keys, want)
	}
	if !reflect.DeepEqual(identityFiles(t, operatorDir), before) {
		t.Fatal("system mode rewrote the operator's identity files")
	}
	for _, field := range []string{"CertFile", "KeyFile", "IdentityDir"} {
		t.Run(field, func(t *testing.T) {
			invalid := cfg
			value := ""
			if field == "IdentityDir" {
				value = "secret-unexpected-identity-directory"
			}
			reflect.ValueOf(&invalid).Elem().FieldByName(field).SetString(value)
			got, err := NewHub(invalid)
			if got != nil || err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(field)) || strings.Contains(err.Error(), "secret-") {
				t.Fatalf("system %s validation = %v, %v", field, got, err)
			}
		})
	}
}

// deadlineRecorder remembers the deadlines it was last given.
type deadlineRecorder struct {
	net.Conn
	read, write time.Time
}

func (r *deadlineRecorder) SetReadDeadline(t time.Time) error {
	r.read = t
	return nil
}

func (r *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	r.write = t
	return nil
}

type oneConnListener struct {
	net.Listener
	conn net.Conn
}

func (l oneConnListener) Accept() (net.Conn, error) { return l.conn, nil }

// preAuthAccepted accepts raw through a hub's listener, as Serve does, with
// one MaxPreAuth slot and deadline as the length of a phase.
func preAuthAccepted(t *testing.T, deadline time.Duration, raw net.Conn) (*Hub, *trackedConn) {
	t.Helper()
	hub, conn, _ := preAuthAcceptedTimed(t, deadline, raw)
	return hub, conn
}

// preAuthAcceptedTimed is preAuthAccepted with the timers it armed. The fake
// matters: raw may be a recorder that cannot be closed by a real timer.
func preAuthAcceptedTimed(t *testing.T, deadline time.Duration, raw net.Conn) (*Hub, *trackedConn, *lifetimeTimers) {
	t.Helper()
	timers := &lifetimeTimers{}
	hub := &Hub{
		cfg:       HubConfig{HandshakeDeadline: deadline},
		peers:     &preAuthBudget{clock: clock.Real{}, deadline: deadline, helloCap: 1, maxConnections: 1},
		conns:     map[*trackedConn]struct{}{},
		afterFunc: timers.arm,
	}
	conn, err := trackedListener{Listener: oneConnListener{conn: raw}, hub: hub}.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return hub, conn.(*trackedConn), timers
}

func TestHubPreAuthWriteDeadlineStaysInsideItsPhase(t *testing.T) {
	const phase = 100 * time.Millisecond
	// crypto/tls asks this much for its close_notify.
	closeNotify := func(time.Time) time.Time { return time.Now().Add(5 * time.Second) }
	for _, tc := range []struct {
		name  string
		after func(readsEnd, phaseEnd time.Time) time.Time // when to set the write deadline
		asked func(phaseEnd time.Time) time.Time
		calls int
		kept  bool // the asked deadline is inside the phase and stands
	}{
		{name: "a phase's first deadline stands", asked: func(end time.Time) time.Time { return end }, kept: true},
		{name: "an earlier one stands", asked: func(end time.Time) time.Time { return end.Add(-phase / 2) }, kept: true},
		{name: "a later one is cut to the phase end", asked: func(end time.Time) time.Time { return end.Add(time.Nanosecond) }},
		{name: "the alert ends exactly at the phase end", asked: closeNotify},
		{
			name:  "an expired read deadline ends the phase",
			after: func(reads, _ time.Time) time.Time { return reads },
			asked: func(end time.Time) time.Time { return end.Add(phase) },
		},
		{
			name:  "a peer still reading gets no time after the phase",
			after: func(_, end time.Time) time.Time { return end },
			asked: closeNotify,
		},
		{
			name:  "repeated calls after the phase end cannot extend it",
			after: func(_, end time.Time) time.Time { return end },
			asked: closeNotify, calls: 3,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := &deadlineRecorder{}
			_, conn := preAuthAccepted(t, phase, raw)
			end := time.Now().Add(phase)
			if err := conn.SetReadDeadline(end); err != nil {
				t.Fatal(err)
			}
			if tc.after != nil {
				<-time.After(time.Until(tc.after(raw.read, end)) + time.Millisecond)
			}
			for call := 0; call <= tc.calls; call++ {
				asked := tc.asked(end)
				want := end
				if tc.kept {
					want = asked
				}
				if err := conn.SetWriteDeadline(asked); err != nil {
					t.Fatal(err)
				}
				if !raw.write.Equal(want) {
					t.Fatalf("call %d: write deadline = %v past the phase end, want %v", call, raw.write.Sub(end), want.Sub(end))
				}
			}
		})
	}
}

func TestHubPreAuthReadsLeaveRoomForCloseNotifyInsideThePhase(t *testing.T) {
	var reserves []time.Duration
	for _, phase := range []time.Duration{100 * time.Millisecond, time.Second, 10 * time.Second} {
		raw := &deadlineRecorder{}
		_, conn := preAuthAccepted(t, phase, raw)
		start := time.Now()
		end := start.Add(phase)
		if err := conn.SetReadDeadline(end); err != nil {
			t.Fatal(err)
		}
		reserve := end.Sub(raw.read)
		if reserve <= 0 || !raw.read.After(start) {
			t.Fatalf("D=%v: reads end %v after the start, want after it and short of D", phase, raw.read.Sub(start))
		}
		reserves = append(reserves, reserve)
		conn.upgrade()
		if err := conn.SetReadDeadline(end); err != nil {
			t.Fatal(err)
		}
		if !raw.read.Equal(end) {
			t.Fatalf("D=%v: after the upgrade the read deadline moved by %v", phase, raw.read.Sub(end))
		}
	}
	if reserves[1] != 10*reserves[0] || reserves[2] != 10*reserves[1] {
		t.Fatalf("reserves for D=100ms, 1s, 10s = %v, want them to scale with D", reserves)
	}
}

// closeGate is a socket whose first Close lasts until released. Like a TCP
// connection, it answers a Close that overlaps that one at once.
type closeGate struct {
	net.Conn
	calls            atomic.Int32
	entered, release chan struct{}
	err              error
}

func (g *closeGate) Close() error {
	if g.calls.Add(1) > 1 {
		return net.ErrClosed
	}
	close(g.entered)
	<-g.release
	return g.err
}

func preAuthSlots(hub *Hub) int {
	hub.peers.mu.Lock()
	defer hub.peers.mu.Unlock()
	return len(hub.peers.active)
}

func TestHubPreAuthSlotIsHeldUntilTheSocketCloses(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "a clean close"},
		{name: "a failing close", err: errors.New("close failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := &closeGate{entered: make(chan struct{}), release: make(chan struct{}), err: tc.err}
			hub, conn := preAuthAccepted(t, time.Second, raw)
			first, second := make(chan error, 1), make(chan error, 1)
			go func() { first <- conn.Close() }()
			<-raw.entered
			if got := preAuthSlots(hub); got != 1 {
				t.Fatalf("slots held while the socket is closing = %d, want 1", got)
			}
			go func() { second <- conn.Close() }()
			// A Close that does not wait for the first one gets this long to
			// give the slot away.
			select {
			case err := <-second:
				second <- err
			case <-time.After(100 * time.Millisecond):
			}
			if got := preAuthSlots(hub); got != 1 {
				t.Fatalf("slots held after an overlapping Close = %d, want 1", got)
			}
			close(raw.release)
			if err := <-first; !errors.Is(err, tc.err) {
				t.Fatalf("Close = %v, want %v", err, tc.err)
			}
			<-second
			hub.mu.Lock()
			open := len(hub.conns)
			hub.mu.Unlock()
			if got := preAuthSlots(hub); got != 0 || open != 0 {
				t.Fatalf("after Close: slots = %d, tracked sockets = %d, want none", got, open)
			}
		})
	}
}

func TestHubPreAuthPhaseBoundsEndAtTheNextPhaseAndAtTheUpgrade(t *testing.T) {
	recorder := &deadlineRecorder{}
	conn := &trackedConn{Conn: recorder}
	soon, later := time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
	write := func(asked, want time.Time, when string) {
		t.Helper()
		if err := conn.SetWriteDeadline(asked); err != nil {
			t.Fatal(err)
		}
		if !recorder.write.Equal(want) {
			t.Fatalf("%s: write deadline = %v, want %v", when, recorder.write, want)
		}
	}
	write(soon, soon, "first phase")
	write(later, soon, "same phase")
	write(time.Time{}, time.Time{}, "cleared")
	if err := conn.SetReadDeadline(later); err != nil {
		t.Fatal(err)
	}
	write(later, later, "next phase")
	if err := conn.SetReadDeadline(soon); err != nil {
		t.Fatal(err)
	}
	write(soon, soon, "third phase")
	conn.upgrade()
	write(later, later, "after the upgrade")
}
