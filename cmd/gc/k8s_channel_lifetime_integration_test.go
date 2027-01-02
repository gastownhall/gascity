//go:build integration

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/testutil"
)

func channelControllerCertificate(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "channel-fixture"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		BasicConstraintsValid: true, IsCA: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("fixture certificate was not parseable")
	}
	return certPath, keyPath, roots
}

// Only the Kubernetes server is synthetic. The controller entry point,
// native provider construction, P1 registry/lease and per-city hub are real.
// An empty pod LIST plus a held WATCH is enough for cities with no agents.
func channelControllerKubernetes(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/pods") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("watch") == "true" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "fixture accepts only pod reads", http.StatusMethodNotAllowed)
			return
		}
		pods := corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}, ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: []corev1.Pod{}}
		if err := json.NewEncoder(w).Encode(pods); err != nil {
			t.Errorf("writing fixture LIST: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	data := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: fixture\n  cluster:\n    server: %s\ncontexts:\n- name: context-a\n  context:\n    cluster: fixture\ncurrent-context: context-a\n", server.URL)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("GC_K8S_CONTEXT", "context-a")
	t.Setenv("GC_K8S_NAMESPACE", "test-ns")
	t.Setenv("GC_K8S_IMAGE", "fixture-image:unused")
}

func channelControllerTLS(t *testing.T, address string, roots *x509.CertPool) {
	t.Helper()
	connection, err := tls.DialWithDialer(&net.Dialer{Timeout: testutil.GoroutineRaceTimeout}, "tcp", address, &tls.Config{
		RootCAs: roots, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"},
	})
	if err != nil {
		t.Fatalf("city's actual hub listener did not serve its configured TLS identity: %v", err)
	}
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
}

func stopChannelControllerCity(t *testing.T, cr *cityRegistry, path string) {
	t.Helper()
	if done := cr.CancelCity(path); done != nil {
		select {
		case <-done:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Errorf("city %s retained its controller goroutine", path)
		}
	}
}

// The real listener's closure has no public notification. This one black-box
// boundary owner polls only bind state, with a context and the last error.
func awaitChannelControllerPortRelease(t *testing.T, address string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		listener, err := net.Listen("tcp", address)
		if err == nil {
			_ = listener.Close()
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("stopped city's hub port never became reusable: %v", err)
		}
	}
}

func TestK8sChannelSupervisorStopsOnlyTheOwningCityHub(t *testing.T) {
	clearGCEnv(t)
	t.Setenv("GC_HOME", shortSocketTempDir(t, "gc-channel-home-"))
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	t.Chdir(t.TempDir())
	channelControllerKubernetes(t)
	certPath, keyPath, roots := channelControllerCertificate(t)
	previousPrepare := supervisorPrepareCity
	t.Cleanup(func() { supervisorPrepareCity = previousPrepare })
	// Existing tests substitute the unrelated storage-preparation step too;
	// runtime/provider/hub construction and lease adoption remain real.
	supervisorPrepareCity = func(string, string, *config.City, io.Writer, func(string)) error { return nil }
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	cr := newCityRegistry()
	var stdout, stderr lockedBuffer
	var cities, addresses []string
	var cityConfigs []string
	for _, name := range []string{"channel-a", "channel-b"} {
		city := canonicalTestPath(shortSocketTempDir(t, "gc-"+name+"-"))
		if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o700); err != nil {
			t.Fatal(err)
		}
		address := fmt.Sprintf("127.0.0.1:%d", reserveRandomTCPPort(t))
		data := fmt.Sprintf("[workspace]\nname = %q\n[beads]\nprovider = \"file\"\n[daemon]\nsession_reconciler = \"legacy\"\nshutdown_timeout = \"100ms\"\n[session]\nprovider = \"k8s\"\n[session.k8s]\nchannel_endpoint = %q\nchannel_listen = %q\nchannel_trust = \"system\"\nchannel_tls_cert_file = %q\nchannel_tls_key_file = %q\n", name, "wss://"+address, address, certPath, keyPath)
		if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := reg.Register(city, name); err != nil {
			t.Fatal(err)
		}
		cities, addresses = append(cities, city), append(addresses, address)
		cityConfigs = append(cityConfigs, data)
		t.Cleanup(func() { stopChannelControllerCity(t, cr, city) })
		startOneCity(supervisor.CityEntry{Path: city, Name: name}, reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
		if !cr.Has(city) {
			t.Fatalf("real city startup failed before publishing its runtime: %s", stderr.String())
		}
		channelControllerTLS(t, address, roots)
	}
	// A valid reload is accepted but cannot rebind or replace a live hub.
	futureAddress := fmt.Sprintf("127.0.0.1:%d", reserveRandomTCPPort(t))
	changed := strings.ReplaceAll(cityConfigs[0], addresses[0], futureAddress)
	if err := os.WriteFile(filepath.Join(cities[0], "city.toml"), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	var running *CityRuntime
	cr.UpdateCallback(cities[0], func(city *managedCity) { running = city.cr })
	if running == nil {
		t.Fatal("published city has no runtime to reload")
	}
	provider := "k8s"
	reloadCtx, endReload := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer endReload()
	reply := running.reloadConfigTraced(reloadCtx, &provider, cities[0], nil, reloadSourceManual)
	if reply.Outcome == reloadOutcomeFailed {
		t.Fatalf("valid channel change was refused on reload: %s", reply.Error)
	}
	channelControllerTLS(t, addresses[0], roots)
	unused, err := net.Listen("tcp", futureAddress)
	if err != nil {
		t.Fatalf("reload bound the next-start listener %q: %v", futureAddress, err)
	}
	_ = unused.Close()
	stopChannelControllerCity(t, cr, cities[0])
	awaitChannelControllerPortRelease(t, addresses[0])
	if !cr.Has(cities[1]) {
		t.Fatal("stopping A removed B's active city")
	}
	channelControllerTLS(t, addresses[1], roots)
	startOneCity(supervisor.CityEntry{Path: cities[0], Name: "channel-a"}, reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if !cr.Has(cities[0]) {
		t.Fatalf("city restart refused its valid changed channel config: %s", stderr.String())
	}
	channelControllerTLS(t, futureAddress, roots)
	channelControllerTLS(t, addresses[1], roots)
}
