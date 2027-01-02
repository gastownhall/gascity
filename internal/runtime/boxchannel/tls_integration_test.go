//go:build integration

package boxchannel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

type countedTLSListener struct {
	net.Listener
	config *tls.Config
	bytes  *atomic.Int64
}

// Accept counts bytes returned after TLS decryption, before HTTP parsing.
func (l *countedTLSListener) Accept() (net.Conn, error) {
	connection, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &countedTLSConnection{Conn: tls.Server(connection, l.config), bytes: l.bytes}, nil
}

type countedTLSConnection struct {
	net.Conn
	bytes *atomic.Int64
}

// Read records application bytes, excluding the handshake and TLS alerts.
func (c *countedTLSConnection) Read(data []byte) (int, error) {
	n, err := c.Conn.Read(data)
	c.bytes.Add(int64(n))
	return n, err
}

func TestChannelTLSBothTrustModesAndPreUpgradeRefusals(t *testing.T) {
	for _, name := range []string{"pinned accepted", "system accepted", "wrong pin", "untrusted chain", "expired chain", "wrong hostname", "TLS12 refused"} {
		t.Run(name, func(t *testing.T) {
			cert, roots, pin := channelTLSIdentity(t, name == "expired chain")
			mode, serverName := "pinned", "localhost"
			if name == "system accepted" || name == "untrusted chain" || name == "expired chain" || name == "wrong hostname" {
				mode = "system"
			}
			if name == "wrong pin" {
				pin[0] ^= 1
			}
			if name == "untrusted chain" {
				roots = x509.NewCertPool()
			}
			if name == "wrong hostname" {
				serverName = "different.invalid"
			}
			clientTLS, err := boxTLSConfig(mode, pin, roots, serverName)
			if err != nil {
				t.Fatalf("construct trust configuration: %v", err)
			}
			if clientTLS == nil || clientTLS.MinVersion < tls.VersionTLS13 {
				t.Fatal("box dial configuration permits TLS older than 1.3")
			}
			var upgrades atomic.Int32
			var applicationBytes atomic.Int64
			upgrader := websocket.Upgrader{Subprotocols: []string{"gc-box.v1"}}
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upgrades.Add(1)
				connection, err := upgrader.Upgrade(w, r, nil)
				if err == nil {
					_ = connection.Close()
				}
			}))
			server.Config.ErrorLog = log.New(io.Discard, "", 0)
			serverTLS := hubTLSConfig(cert)
			if serverTLS == nil || serverTLS.MinVersion < tls.VersionTLS13 {
				t.Fatal("hub listener configuration permits TLS older than 1.3")
			}
			if name == "TLS12 refused" {
				serverTLS.MinVersion, serverTLS.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
			}
			server.Listener = &countedTLSListener{Listener: server.Listener, config: serverTLS, bytes: &applicationBytes}
			server.Start()
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
			defer cancel()
			dialer := websocket.Dialer{TLSClientConfig: clientTLS, Subprotocols: []string{"gc-box.v1"}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
			connection, response, dialErr := dialer.DialContext(ctx, "wss"+strings.TrimPrefix(server.URL, "http"), nil)
			if response != nil && response.Body != nil {
				_ = response.Body.Close()
			}
			if connection != nil {
				_ = connection.Close()
			}
			accepted := name == "pinned accepted" || name == "system accepted"
			if accepted {
				if dialErr != nil || upgrades.Load() != 1 || applicationBytes.Load() == 0 {
					t.Fatalf("valid trust did not upgrade: handlers=%d err=%v", upgrades.Load(), dialErr)
				}
			} else if dialErr == nil || upgrades.Load() != 0 || applicationBytes.Load() != 0 || response != nil {
				t.Fatalf("TLS refusal crossed into HTTP: handlers=%d application_bytes=%d http_response=%t err=%v", upgrades.Load(), applicationBytes.Load(), response != nil, dialErr)
			}
		})
	}
}
