//go:build !windows

package subprocess

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// A local session runs on the controller host, so the Beads Cloud http
// credential projection (host pointers and a held raw BEADS_HTTP_TOKEN) is
// correct there and must reach the child unchanged. The k8s and ssh providers
// filter the same keys (runtime.RemoteSessionEnv); this pins that the filter
// stays remote-only.
func TestStartCarriesTheHTTPCredentialProjectionUnchanged(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "env.txt")
	projection := map[string]string{
		runtime.BeadsHTTPTokenEnv:   "local-raw-bearer",
		"BEADS_CREDENTIALS_FILE":    "/controller/home/.config/beads/credentials.json",
		"BEADS_HTTP_TOKEN_COMMAND":  "/controller/bin/beads-token",
		"BEADS_HTTP_CA_FILE":        "/controller/ca.pem",
		"BEADS_HTTP_ALLOW_INSECURE": "1",
		"HTTP_PROXY":                "http://proxy.controller:3128",
		"HTTPS_PROXY":               "http://proxy.controller:3128",
		"NO_PROXY":                  "localhost,.internal",
		"http_proxy":                "http://proxy.controller:3128",
		"https_proxy":               "http://proxy.controller:3128",
		"no_proxy":                  "localhost,.internal",
	}
	p := newTestProvider(t)
	if err := p.Start(context.Background(), "http-projection", runtime.Config{
		Command: "env > " + marker,
		Env:     projection,
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Stop("http-projection") //nolint:errcheck
	p.mu.Lock()
	conn := p.procs["http-projection"]
	p.mu.Unlock()
	if conn == nil {
		t.Fatal("environment child was not tracked")
	}
	select {
	case <-conn.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for environment child process")
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	for key, want := range projection {
		found := false
		for _, line := range lines {
			if line == key+"="+want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("local session did not receive %s unchanged", key)
		}
	}
}
