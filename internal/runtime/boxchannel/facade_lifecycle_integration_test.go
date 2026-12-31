//go:build integration

package boxchannel

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

func TestHubFacadeSystemSecretIsAcceptedByServe(t *testing.T) {
	operator := t.TempDir()
	if _, err := loadTLSIdentity(operator, "pinned", "", ""); err != nil {
		t.Fatal(err)
	}
	rig := newFacadeRig(t, func(cfg *HubConfig) {
		cfg.TLSMode, cfg.IdentityDir = "system", ""
		cfg.CertFile, cfg.KeyFile = filepath.Join(operator, pinnedCertFile), filepath.Join(operator, pinnedKeyFile)
	})
	launch := strings.Repeat("ab", 16)
	data, err := rig.hub.BoxSecretData("sample-session", launch)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 4 || string(data["tls_mode"]) != "system" || data["tls_pin"] != nil || data["ca.crt"] != nil {
		t.Fatal("system writer did not emit exactly its four approved mounted inputs")
	}
	inputs := AgentConfig{SecretDir: t.TempDir(), PodInfoDir: t.TempDir()}
	for key, value := range data {
		if err := os.WriteFile(filepath.Join(inputs.SecretDir, key), value, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range map[string]string{"session": "sample-session", "launch_id": launch, "pod_name": "sample-pod", "pod_uid": "sample-uid"} {
		if err := os.WriteFile(filepath.Join(inputs.PodInfoDir, key), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(t.TempDir(), "started")
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	// Child startup proves mounted-input acceptance. The independent TLS trust
	// tests own authentication; this child deliberately exits immediately.
	code, err := Serve(ctx, inputs, []string{os.Args[0], "-test.run=^TestMountedTrustRefusalChild$", "--", marker}, io.Discard, io.Discard, nil)
	if err != nil || code != 0 {
		t.Fatalf("Serve refused the system writer's exact Secret: %d, %v", code, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("valid system Secret did not start its child: %v", err)
	}
}

func facadeClientTLS(t *testing.T, rig *facadeRig) *tls.Config {
	t.Helper()
	data, err := rig.hub.BoxSecretData("probe", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := hex.DecodeString(string(data["tls_pin"]))
	if err != nil {
		t.Fatal(err)
	}
	config, err := boxTLSConfig("pinned", pin, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestHubFacadeDropsStalledTLSAndHeadersBeforeUpgrade(t *testing.T) {
	for _, stage := range []string{"TLS handshake", "HTTP headers"} {
		t.Run(stage, func(t *testing.T) {
			rig := newFacadeRig(t, func(c *HubConfig) {
				c.HandshakeDeadline = 100 * time.Millisecond
				c.MaxPreAuth = 1
			})
			var connection net.Conn
			var err error
			if stage == "TLS handshake" {
				connection, err = net.DialTimeout("tcp", rig.listener.Addr().String(), testutil.GoroutineRaceTimeout)
			} else {
				dialer := &tls.Dialer{Config: facadeClientTLS(t, rig)}
				connection, err = dialer.DialContext(t.Context(), "tcp", rig.listener.Addr().String())
				if err == nil {
					_, err = io.WriteString(connection, "GET / HTTP/1.1\r\nHost: probe\r\nX-Incomplete:")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = connection.Close() }()
			// The input deadline is the behavior under test. This observer
			// margin permits scheduling delay, while a missing server deadline
			// hits our own timeout instead of masquerading as a server close.
			if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(io.Discard, connection)
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				t.Fatalf("hub retained stalled %s past its configured pre-upgrade deadline", stage)
			}
			awaitPreAuthTransportSocketsClosed(t, rig)
			preAuthTransportPeer(t, rig, "tls")
		})
	}
}

func TestHubFacadeServesTLS13AndHTTP11Only(t *testing.T) {
	rig := newFacadeRig(t, nil)
	config := facadeClientTLS(t, rig)
	config.NextProtos = []string{"h2", "http/1.1"}
	connection, err := tls.DialWithDialer(&net.Dialer{Timeout: testutil.GoroutineRaceTimeout}, "tcp", rig.listener.Addr().String(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	state := connection.ConnectionState()
	if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "http/1.1" {
		t.Fatalf("hub negotiated version=%x ALPN=%q", state.Version, state.NegotiatedProtocol)
	}
	config.MinVersion, config.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	old, err := tls.DialWithDialer(&net.Dialer{Timeout: testutil.GoroutineRaceTimeout}, "tcp", rig.listener.Addr().String(), config)
	if old != nil {
		_ = old.Close()
	}
	if err == nil {
		t.Fatal("hub accepted TLS 1.2")
	}
}

func TestHubFacadeServeCalledTwiceIsRefused(t *testing.T) {
	rig := newFacadeRig(t, nil)
	_, message, _, _, _ := authFixture(t)
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- rig.hub.Serve(ctx, l) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("second Serve succeeded")
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("second Serve opened a competing listener lifetime")
	}
}

func TestHubFacadeStopClosesAuthenticatedAndPreAuthConnections(t *testing.T) {
	rig := newFacadeRig(t, nil)
	_, message, _, _, _ := authFixture(t)
	live := rig.handshake(t, message)
	rig.ready(t, message, live)
	preAuth, _, _, err := rig.dial(t, message)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.DialTimeout("tcp", rig.listener.Addr().String(), testutil.GoroutineRaceTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	pending := make(chan error, 1)
	go func() {
		_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"never-answer"}, nil)
		pending <- err
	}()
	frame, err := readPeerControl(live)
	if err != nil || frame.Request == nil {
		t.Fatalf("pending exec did not reach live box: %+v, %v", frame, err)
	}
	rig.stop()
	select {
	case err := <-rig.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("stopping did not join every accepted connection")
	}
	select {
	case err := <-pending:
		if err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("pending exec on stop = %v, want unavailable", err)
		}
	case <-ctx.Done():
		t.Fatal("stopping lost a pending caller")
	}
	if err := raw.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := raw.Read(b[:]); err == nil {
		t.Fatal("Serve returned with an accepted raw TLS socket alive")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("Serve did not close a raw TLS socket")
	}
	for _, peer := range []*websocket.Conn{live, preAuth} {
		if _, _, err := peer.ReadMessage(); err == nil {
			t.Fatal("Serve returned with a hijacked websocket alive")
		} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			t.Fatal("Serve retained a websocket until the test watchdog expired")
		}
	}
	rebound, err := net.Listen("tcp", rig.listener.Addr().String())
	if err != nil {
		t.Fatalf("stopped hub retained its listener: %v", err)
	}
	_ = rebound.Close()
}

func TestHubFacadeFailureClassesNeverCarryPayload(t *testing.T) {
	for _, class := range []failureCode{failureStart, failureTimeout, failureOutputTooLarge, failureOverloaded, failureSlowConsumer, failureInternal, failureUnavailable} {
		t.Run(string(class), func(t *testing.T) {
			rig := newFacadeRig(t, nil)
			_, message, _, _, _ := authFixture(t)
			peer := rig.handshake(t, message)
			rig.ready(t, message, peer)
			ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"secret-command"}, []byte("secret-stdin"))
				done <- err
			}()
			frame, err := readPeerControl(peer)
			if err != nil || frame.Request == nil {
				t.Fatalf("wire exec = %+v, %v", frame, err)
			}
			failure := failureFrame{ID: frame.Request.ID, Code: class, Message: "secret-output-key-detail"}
			if err := writePeerControl(peer, controlFrame{Failure: &failure}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), string(class)) || strings.Contains(err.Error(), "secret-") {
					t.Fatalf("facade error is not a redacted class: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("facade ignored the operation failure")
			}
		})
	}
}
