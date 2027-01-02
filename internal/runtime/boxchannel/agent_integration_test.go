//go:build integration

package boxchannel

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

// TestMountedTLSRefusesBeforeStartingChild proves the fail-fast contract
// through Serve and a portable child-process marker.
func TestMountedTLSRefusesBeforeStartingChild(t *testing.T) {
	settings, err := json.Marshal(boxSettings{})
	if err != nil {
		t.Fatal(err)
	}
	secrets := mountedTrustDir(t, map[string]string{
		"settings.json": string(settings), "endpoint": "wss://127.0.0.1:0",
		"launch_key": strings.Repeat("12", 32), "tls_mode": "pinned",
	})
	podInfo := mountedTrustDir(t, map[string]string{
		"session": "sample-session", "launch_id": strings.Repeat("ab", 16),
		"pod_name": "sample-pod", "pod_uid": "sample-uid",
	})
	marker := filepath.Join(t.TempDir(), "child-started")
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	code, err := Serve(ctx, AgentConfig{SecretDir: secrets, PodInfoDir: podInfo},
		[]string{os.Args[0], "-test.run=^TestMountedTrustRefusalChild$", "--", marker}, &stdout, &stderr, nil)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "tls_pin") {
		t.Errorf("Serve with a missing required pin = %d, %v; want 2 and tls_pin refusal", code, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("invalid mounted trust started the workload (marker stat: %v)", err)
	}
}

// TestMountedTrustRefusalChild is the integration test's portable child. It
// writes the marker only if Serve actually starts it; ordinary runs do nothing.
func TestMountedTrustRefusalChild(t *testing.T) {
	if flag.NArg() != 1 {
		return
	}
	if err := os.WriteFile(flag.Arg(0), []byte("started"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestMountedTLSUsesOnlyTheSelectedCA crosses the real mounted-input/TLS
// boundary. A failed chain check sends no HTTP bytes and has no close code.
func TestMountedTLSUsesOnlyTheSelectedCA(t *testing.T) {
	for _, tc := range []struct {
		name             string
		otherCA, expired bool
	}{
		{name: "matching CA"},
		{name: "other CA", otherCA: true},
		{name: "expired chain", expired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			certificate, _, _ := channelTLSIdentity(t, tc.expired)
			rootCertificate := certificate
			if tc.otherCA {
				rootCertificate, _, _ = channelTLSIdentity(t, false)
			}
			files := map[string]string{"tls_mode": "system", "ca.crt": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootCertificate.Certificate[0]}))}
			clientTLS, err := loadMountedTLS(mountedTrustDir(t, files))
			if err != nil {
				t.Fatal(err)
			}
			var upgrades atomic.Int32
			var applicationBytes atomic.Int64
			upgrader := websocket.Upgrader{Subprotocols: []string{subprotocol}}
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upgrades.Add(1)
				connection, err := upgrader.Upgrade(w, r, nil)
				if err == nil {
					_ = connection.Close()
				}
			}))
			server.Config.ErrorLog = log.New(io.Discard, "", 0)
			server.Listener = &countedTLSListener{
				Listener: server.Listener,
				config:   &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}}, bytes: &applicationBytes,
			}
			server.Start()
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
			defer cancel()
			dialer := websocket.Dialer{TLSClientConfig: clientTLS, Subprotocols: []string{subprotocol}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
			connection, response, dialErr := dialer.DialContext(ctx, "wss"+strings.TrimPrefix(server.URL, "http"), nil)
			if response != nil && response.Body != nil {
				_ = response.Body.Close()
			}
			if connection != nil {
				_ = connection.Close()
			}
			if !tc.otherCA && !tc.expired {
				if dialErr != nil || upgrades.Load() != 1 || applicationBytes.Load() == 0 {
					t.Fatalf("matching mounted CA failed to upgrade: %v", dialErr)
				}
				return
			}
			if dialErr == nil || response != nil || upgrades.Load() != 0 || applicationBytes.Load() != 0 {
				t.Fatalf("mounted CA refusal crossed TLS: error=%v HTTP=%t upgrades=%d application-bytes=%d", dialErr, response != nil, upgrades.Load(), applicationBytes.Load())
			}
			var unknown x509.UnknownAuthorityError
			var invalid x509.CertificateInvalidError
			if tc.otherCA && !errors.As(dialErr, &unknown) || tc.expired && !errors.As(dialErr, &invalid) {
				t.Errorf("refusal = %v, want the selected CA's certificate verification failure", dialErr)
			}
		})
	}
}
