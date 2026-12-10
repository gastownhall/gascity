package boxchannel

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
)

func TestStandardLibraryTLSExporterBindsTheActualConnection(t *testing.T) {
	certificate, roots, _ := channelTLSIdentity(t, false)
	var previous []byte
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
		defer cancel()
		serverPipe, clientPipe := net.Pipe()
		t.Cleanup(func() { _ = serverPipe.Close(); _ = clientPipe.Close() })
		server := tls.Server(serverPipe, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}})
		client := tls.Client(clientPipe, &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: "localhost"})
		done := make(chan error, 1)
		go func() { done <- server.HandshakeContext(ctx) }()
		if err := client.HandshakeContext(ctx); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("TLS reference handshake did not finish")
		}
		serverState, clientState := server.ConnectionState(), client.ConnectionState()
		hubExporter, err := serverState.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
		if err != nil {
			t.Fatal(err)
		}
		boxExporter, err := clientState.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
		if err != nil || len(hubExporter) != 32 || !bytes.Equal(hubExporter, boxExporter) {
			t.Fatalf("TLS peers did not derive the same 32-byte binding: %v", err)
		}
		if previous != nil && bytes.Equal(previous, hubExporter) {
			t.Fatal("a new TLS connection reused the previous exporter")
		}
		previous = bytes.Clone(hubExporter)
		_ = serverPipe.Close()
		_ = clientPipe.Close()
	}
}

func TestHubRequiresTLS13(t *testing.T) {
	config := hubTLSConfig(tls.Certificate{})
	if config == nil || config.MinVersion < tls.VersionTLS13 {
		t.Fatal("hub permits TLS older than 1.3")
	}
}

func TestBoxRequiresTLS13(t *testing.T) {
	config, err := boxTLSConfig("pinned", make([]byte, 32), nil, "localhost")
	if err != nil || config == nil || config.MinVersion < tls.VersionTLS13 {
		t.Fatalf("box TLS configuration does not require 1.3: err=%v", err)
	}
}
