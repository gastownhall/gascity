package k8s

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Two refresh tokens that belong to MCP servers, not to Claude. Claude Code
// keeps those logins in the same .credentials.json, under mcpOAuth.
const (
	credentialMCPRefreshSentinelA = "SYNTHETIC_MCP_REFRESH_SYNC_12_m93a"
	credentialMCPRefreshSentinelB = "SYNTHETIC_MCP_REFRESH_SYNC_12_m93b"
	credentialMCPAccessSentinel   = "SYNTHETIC_MCP_ACCESS_SYNC_12_m94"
)

// credentialSourceWithMCP12 is credentialSource12(true) plus two mcpOAuth
// entries that each carry their own refresh token.
func credentialSourceWithMCP12(t *testing.T) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(credentialSource12(true)), &doc); err != nil {
		t.Fatal(err)
	}
	doc["mcpOAuth"] = map[string]any{
		"fixture-server-a|0a1b": map[string]any{
			"serverName": "fixture-server-a", "serverUrl": "https://mcp-a.invalid/mcp",
			"accessToken": credentialMCPAccessSentinel, "refreshToken": credentialMCPRefreshSentinelA,
			"expiresAt": 4102444800000, "scope": "read",
		},
		"fixture-server-b|2c3d": map[string]any{
			"serverName": "fixture-server-b", "serverUrl": "https://mcp-b.invalid/mcp",
			"accessToken": "SYNTHETIC_MCP_ACCESS_SYNC_12_m95", "refreshToken": credentialMCPRefreshSentinelB,
			"expiresAt": 4102444800000,
		},
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(body) + "\n"
}

// withoutRefreshTokens returns v with every "refreshToken" key removed at any
// depth: the shape the Secret must have.
func withoutRefreshTokens(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, value := range typed {
			if key != "refreshToken" {
				out[key] = withoutRefreshTokens(value)
			}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, value := range typed {
			out[i] = withoutRefreshTokens(value)
		}
		return out
	default:
		return v
	}
}

// TestK8sCredentialProducersExcludeEveryRefreshToken pins that no refresh
// material of any kind, the MCP servers' included, is copied into the cluster
// Secret by make k8s-secret, sync-creds or deploy, and that every other field
// of .credentials.json (access tokens, expiries, scopes) is kept.
func TestK8sCredentialProducersExcludeEveryRefreshToken(t *testing.T) {
	sentinels := []string{credentialRefreshSentinel, credentialMCPRefreshSentinelA, credentialMCPRefreshSentinelB}
	for _, path := range []string{"make", "sync", "deploy"} {
		t.Run(path, func(t *testing.T) {
			f := newCredentialFixture12(t)
			source := credentialSourceWithMCP12(t)
			f.setSource(t, ".credentials.json", source)
			output, err := f.run(t, path)
			if err != nil {
				t.Fatalf("valid credential update failed: %v\n%s", err, output)
			}
			secret, ok := f.state(t)["claude-credentials"]
			if !ok {
				t.Fatal("credential producer left no Claude Secret")
			}
			var want, got any
			if err := json.Unmarshal([]byte(source), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(secret.Data[".credentials.json"], &got); err != nil {
				t.Fatal("credential producer wrote invalid authentication JSON")
			}
			if !reflect.DeepEqual(got, withoutRefreshTokens(want)) {
				t.Errorf("Secret must equal the source minus every refreshToken, at any depth; got %s", secret.Data[".credentials.json"])
			}
			for _, sentinel := range sentinels {
				if credentialContains12(string(secret.Data[".credentials.json"]), sentinel) {
					t.Errorf("the Secret holds refresh material %s", sentinel)
				}
				if credentialContains12(output, sentinel) {
					t.Errorf("credential producer printed refresh material %s", sentinel)
				}
				for _, request := range f.requests(t) {
					if credentialContains12(strings.Join(request.Args, "\n")+request.Input+string(request.Prepared), sentinel) {
						t.Errorf("credential producer sent refresh material %s in a kubectl call", sentinel)
					}
				}
			}
			for name, body := range f.original {
				if name != ".credentials.json" && string(secret.Data[name]) != body {
					t.Errorf("credential producer changed supported %s content", name)
				}
			}
			f.assertSourceAndBoundaries(t, output)
		})
	}
}
