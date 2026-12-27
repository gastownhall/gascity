package runtime

import (
	"slices"
	"testing"
)

// remoteHTTPCredentialKeys is the literal list the http credential projection
// (cmd/gc projectLibraryBackendSessionEnv) carries besides the raw token.
// cmd/gc's TestLibraryBackendSessionProjectionKeysAreRemoteHostContext keeps
// the projection itself inside this table.
var remoteHTTPCredentialKeys = []string{
	"BEADS_CREDENTIALS_FILE", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE", "BEADS_HTTP_ALLOW_INSECURE",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
}

func TestRemoteSessionHostCredentialEnvKeysAreExactlyTheProjectedPointers(t *testing.T) {
	got := RemoteSessionHostCredentialEnvKeys()
	slices.Sort(got)
	want := slices.Clone(remoteHTTPCredentialKeys)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("remote host credential keys = %v, want %v", got, want)
	}
	if IsRemoteSessionHostCredentialEnvKey(BeadsHTTPTokenEnv) {
		t.Error("the raw token is not a pointer: an operator-authored one must not be forwarded either")
	}
}

func TestRemoteSessionEnvDropsTheRawTokenAndHostPointers(t *testing.T) {
	env := map[string]string{BeadsHTTPTokenEnv: "raw-bearer-sentinel", "GC_AGENT": "mayor", "ANTHROPIC_API_KEY": "kept"}
	for _, key := range remoteHTTPCredentialKeys {
		env[key] = "/HOST_SENTINEL/" + key
	}
	operator := map[string]string{
		BeadsHTTPTokenEnv:        "operator-bearer-sentinel",
		"BEADS_CREDENTIALS_FILE": "/remote/creds.json",
		"HTTPS_PROXY":            "",
	}
	out, dropped := RemoteSessionEnv(env, operator)
	if !dropped {
		t.Error("a dropped raw token must be reported")
	}
	if _, ok := out[BeadsHTTPTokenEnv]; ok {
		t.Error("BEADS_HTTP_TOKEN survived, controller- or operator-authored")
	}
	for _, key := range remoteHTTPCredentialKeys {
		got, ok := out[key]
		switch want, authored := operator[key]; {
		case authored && (!ok || got != want):
			t.Errorf("operator-authored %s = %q (present %v), want %q", key, got, ok, want)
		case !authored && ok:
			t.Errorf("controller host value of %s reached the remote env: %q", key, got)
		}
	}
	if out["GC_AGENT"] != "mayor" || out["ANTHROPIC_API_KEY"] != "kept" {
		t.Error("unrelated session env was filtered")
	}
	if env[BeadsHTTPTokenEnv] != "raw-bearer-sentinel" {
		t.Error("RemoteSessionEnv modified its input")
	}
	for _, blank := range []string{"", " \t"} {
		if _, dropped := RemoteSessionEnv(map[string]string{BeadsHTTPTokenEnv: blank}, nil); dropped {
			t.Errorf("a blank token %q is not a dropped credential", blank)
		}
	}
}
