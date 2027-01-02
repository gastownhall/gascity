package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// TestLibraryBackendSessionProjectionKeysAreRemoteHostContext keeps the k8s
// and ssh session filter (runtime.RemoteSessionEnv) in step with the http
// credential projection: every key projectLibraryBackendSessionEnv sets is
// either the raw token, which remote providers always drop, or a host pointer
// they keep out unless the operator authored it. A key added to the
// projection without extending the runtime table fails here.
func TestLibraryBackendSessionProjectionKeysAreRemoteHostContext(t *testing.T) {
	if beadsHTTPTokenEnv != runtime.BeadsHTTPTokenEnv {
		t.Fatalf("raw token key drifted: cmd/gc %q, runtime %q", beadsHTTPTokenEnv, runtime.BeadsHTTPTokenEnv)
	}
	projected := append([]string{beadsCredentialsFileEnv}, libraryBackendPinnedSessionKeys...)
	projected = append(projected, httpProxyEnvKeys...)
	for _, key := range projected {
		if key == beadsHTTPTokenEnv {
			continue
		}
		if !runtime.IsRemoteSessionHostCredentialEnvKey(key) {
			t.Errorf("projected http credential key %s would reach k8s pods and ssh boxes", key)
		}
	}
}
