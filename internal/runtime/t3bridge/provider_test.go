package t3bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/runtimetest"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

type t3SessionStatusExpectation struct {
	name            string
	status          string
	includeStatus   bool
	malformed       bool
	wantLive        bool
	wantUnavailable bool
}

func t3SessionStatusExpectations() []t3SessionStatusExpectation {
	return []t3SessionStatusExpectation{
		{name: "idle", status: "idle", includeStatus: true, wantLive: true},
		{name: "starting", status: "starting", includeStatus: true, wantLive: true},
		{name: "running", status: "running", includeStatus: true, wantLive: true},
		{name: "ready", status: "ready", includeStatus: true, wantLive: true},
		{name: "interrupted", status: "interrupted", includeStatus: true},
		{name: "stopped", status: "stopped", includeStatus: true},
		{name: "error", status: "error", includeStatus: true},
		{name: "legacy none", status: "none", includeStatus: true},
		{name: "legacy gone", status: "gone", includeStatus: true},
		{name: "unknown", status: "future-state", includeStatus: true, wantUnavailable: true},
		{name: "missing", wantUnavailable: true},
	}
}

func t3SessionStatusSnapshot(name string, tc t3SessionStatusExpectation) map[string]interface{} {
	session := map[string]interface{}{}
	if tc.includeStatus {
		session["status"] = tc.status
	}
	thread := map[string]interface{}{
		"id":             "thread-" + name,
		"customMetadata": map[string]interface{}{"gc.sessionName": name},
		"session":        session,
	}
	if !tc.malformed {
		thread["projectId"] = "project-1"
	}
	return map[string]interface{}{"threads": []interface{}{thread}}
}

func newSeamBackedSnapshotTestProvider(t *testing.T, wsURL string) (*seamBackedProvider, runtime.Provider) {
	t.Helper()
	resetBridgeAuthCacheForTest(t)
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() { defaultWSURLCandidates = oldDefaults })

	t.Setenv("GC_EXEC_STATE_DIR", t.TempDir())
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("T3_WS_URL", wsURL)
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	sp := NewSeamBacked()
	backed, ok := sp.(*seamBackedProvider)
	if !ok {
		t.Fatalf("NewSeamBacked() type = %T, want *seamBackedProvider", sp)
	}
	return backed, sp
}

func TestResolveProviderModel_PrefersCurrentConfigOverStoredEnvelope(t *testing.T) {
	cfg := runtime.Config{
		Command: "codex --dangerously-bypass-approvals-and-sandbox",
		Env: map[string]string{
			"GC_MODEL": "gpt-5.4-mini",
		},
	}
	envelope := StartupEnvelope{
		Runtime: RuntimeSection{
			Provider: "claudeAgent",
			Model:    "claude-sonnet-4-6",
		},
	}

	provider, model := resolveProviderModel(cfg, envelope)
	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != "gpt-5.4-mini" {
		t.Fatalf("model = %q, want gpt-5.4-mini", model)
	}
}

func TestResolveProviderModel_NormalizesClaudeProviderName(t *testing.T) {
	cfg := runtime.Config{
		Env: map[string]string{
			"GC_PROVIDER": "claude",
			"GC_MODEL":    "claude-sonnet-4-6",
		},
	}

	provider, model := resolveProviderModel(cfg, StartupEnvelope{})
	if provider != "claudeAgent" {
		t.Fatalf("provider = %q, want claudeAgent", provider)
	}
	if model != "claude-sonnet-4-6" {
		t.Fatalf("model = %q, want claude-sonnet-4-6", model)
	}
}

func TestResolveProviderModel_InfersCodexFromGptModelWhenProviderMissing(t *testing.T) {
	cfg := runtime.Config{
		Env: map[string]string{
			"GC_MODEL": "gpt-5.4-mini",
		},
	}

	provider, model := resolveProviderModel(cfg, StartupEnvelope{})
	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != "gpt-5.4-mini" {
		t.Fatalf("model = %q, want gpt-5.4-mini", model)
	}
}

func TestResolveProviderModel_DefaultsCodexToGPT54WhenModelMissing(t *testing.T) {
	cfg := runtime.Config{
		Command: "codex --dangerously-bypass-approvals-and-sandbox",
	}

	provider, model := resolveProviderModel(cfg, StartupEnvelope{})
	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != defaultCodexModel {
		t.Fatalf("model = %q, want %s", model, defaultCodexModel)
	}
}

func TestDecodeIssuedBearerSessionToken(t *testing.T) {
	token, err := decodeIssuedBearerSessionToken([]byte(`{"sessionId":"session-1","token":"test-bearer","role":"owner"}`))
	if err != nil {
		t.Fatalf("decodeIssuedBearerSessionToken: %v", err)
	}
	if token != "test-bearer" {
		t.Fatalf("token = %q, want test-bearer", token)
	}
}

func TestDecodeIssuedBearerSessionToken_EmptyToken(t *testing.T) {
	_, err := decodeIssuedBearerSessionToken([]byte(`{"sessionId":"session-1","token":"","role":"owner"}`))
	if err == nil || !strings.Contains(err.Error(), "empty token") {
		t.Fatalf("err = %v, want empty token", err)
	}
}

func TestResolveWsURLCandidates_PrefersRuntimeStateOverStaleWSURL(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("T3_HOME", filepath.Join(tempHome, ".t3"))
	t.Setenv("T3_WS_URL", "")
	if err := os.MkdirAll(filepath.Join(tempHome, ".t3", "dev"), 0o755); err != nil {
		t.Fatalf("mkdir dev dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tempHome, ".t3", "ws-url"), []byte("ws://127.0.0.1:3773/ws"), 0o644); err != nil {
		t.Fatalf("write ws-url: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(tempHome, ".t3", "dev", "server-runtime.json"),
		[]byte(`{"origin":"http://127.0.0.1:3774"}`),
		0o644,
	); err != nil {
		t.Fatalf("write server-runtime.json: %v", err)
	}

	candidates := resolveWsURLCandidates()
	if len(candidates) == 0 {
		t.Fatal("resolveWsURLCandidates returned no candidates")
	}
	if candidates[0] != "ws://127.0.0.1:3774/ws" {
		t.Fatalf("first candidate = %q, want ws://127.0.0.1:3774/ws", candidates[0])
	}
}

func TestResolveWsURLCandidates_DiscoversDesktopUserdataRuntimeState(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("T3_HOME", "")
	t.Setenv("T3_BASE_DIR", "")
	t.Setenv("T3CODE_HOME", "")
	t.Setenv("T3_WS_URL", "")
	userdataDir := filepath.Join(tempHome, ".t3", "userdata")
	if err := os.MkdirAll(userdataDir, 0o755); err != nil {
		t.Fatalf("mkdir userdata dir: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(tempHome, ".t3", "server-runtime.json"),
		[]byte(`{"origin":"http://127.0.0.1:4999"}`),
		0o644,
	); err != nil {
		t.Fatalf("write stale root server-runtime.json: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(userdataDir, "server-runtime.json"),
		[]byte(`{"origin":"http://127.0.0.1:4888"}`),
		0o644,
	); err != nil {
		t.Fatalf("write userdata server-runtime.json: %v", err)
	}

	candidates := resolveWsURLCandidates()
	if len(candidates) == 0 {
		t.Fatal("resolveWsURLCandidates returned no candidates")
	}
	if candidates[0] != "ws://127.0.0.1:4888/ws" {
		t.Fatalf("first candidate = %q, want ws://127.0.0.1:4888/ws", candidates[0])
	}
}

func TestProcessAlive_ReadyCountsAsAlive(t *testing.T) {
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":        "thread-1",
				"projectId": "project-1",
				"customMetadata": map[string]interface{}{
					"gc.agent":       "mayor",
					"gc.sessionName": "mayor",
				},
				"session": map[string]interface{}{
					"status": "ready",
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if !p.ProcessAlive("mayor", nil) {
		t.Fatal("ProcessAlive(ready) = false, want true")
	}
}

func TestProcessAlive_ReadyCountsAsAlive_WithResultWrappedSnapshot(t *testing.T) {
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"result": map[string]interface{}{
			"threads": []interface{}{
				map[string]interface{}{
					"id":        "thread-1",
					"projectId": "project-1",
					"customMetadata": map[string]interface{}{
						"gc.agent":       "gascity/gastown.polecat",
						"gc.sessionName": "gastown__polecat-gc-qghp",
					},
					"session": map[string]interface{}{
						"status": "ready",
					},
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if !p.ProcessAlive("gastown__polecat-gc-qghp", nil) {
		t.Fatal("ProcessAlive(result-wrapped ready) = false, want true")
	}
}

func TestIsRunning_UsesCachedSnapshotWithinTTL(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() {
		defaultWSURLCandidates = oldDefaults
	})

	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":        "thread-1",
				"projectId": "project-1",
				"customMetadata": map[string]interface{}{
					"gc.agent":       "mayor",
					"gc.sessionName": "mayor",
				},
				"session": map[string]interface{}{
					"status": "ready",
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if !p.IsRunning("mayor") {
		t.Fatal("IsRunning(first) = false, want true")
	}
	if !p.IsRunning("mayor") {
		t.Fatal("IsRunning(second) = false, want true")
	}
	if calls := server.snapshotCalls(); calls != 1 {
		t.Fatalf("snapshot HTTP calls = %d, want 1", calls)
	}
}

func TestAuthenticatedWsURL_ExchangesBearerForShortLivedLoopbackWebSocketTicket(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())
	wsURL, headers, err := authenticatedWsURL(context.Background(), server.wsURL())
	if err != nil {
		t.Fatalf("authenticatedWsURL: %v", err)
	}
	if !strings.Contains(wsURL, "wsTicket=test-ws-ticket") {
		t.Fatalf("wsURL = %q, want short-lived wsTicket", wsURL)
	}
	if got := headers.Get("Authorization"); got != "" {
		t.Fatalf("websocket authorization = %q, want ticket-only upgrade", got)
	}
	if got := server.lastAuthAuthorization(); got != "Bearer test-bearer" {
		t.Fatalf("ticket authorization = %q, want Bearer test-bearer", got)
	}
}

func TestAuthenticatedWsURL_RedactsBearerEchoedByTicketEndpoint(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{})
	server.setAuthFailures(1, http.StatusUnauthorized, "rejected test-bearer")
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	_, _, err := authenticatedWsURL(context.Background(), server.wsURL())
	if err == nil {
		t.Fatal("authenticatedWsURL error = nil, want ticket rejection")
	}
	if strings.Contains(err.Error(), "test-bearer") {
		t.Fatalf("authenticatedWsURL leaked bearer in error: %v", err)
	}
}

func TestAuthenticatedWsURL_FallsBackToBearerHeaderWhenTicketEndpointUnsupported(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{})
	server.setAuthFailures(1, http.StatusNotFound, "not found")
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	wsURL, headers, err := authenticatedWsURL(context.Background(), server.wsURL())
	if err != nil {
		t.Fatalf("authenticatedWsURL: %v", err)
	}
	if wsURL != server.wsURL() {
		t.Fatalf("wsURL = %q, want legacy URL %q", wsURL, server.wsURL())
	}
	if got := headers.Get("Authorization"); got != "Bearer test-bearer" {
		t.Fatalf("authorization = %q, want Bearer test-bearer", got)
	}
}

func TestAuthenticatedWsURL_FallsBackToBearerHeaderWhenTicketEndpointReturnsHTML(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{})
	server.setAuthRawBody("text/html", "<!doctype html><html><body>t3</body></html>")
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	wsURL, headers, err := authenticatedWsURL(context.Background(), server.wsURL())
	if err != nil {
		t.Fatalf("authenticatedWsURL: %v", err)
	}
	if wsURL != server.wsURL() {
		t.Fatalf("wsURL = %q, want legacy URL %q", wsURL, server.wsURL())
	}
	if got := headers.Get("Authorization"); got != "Bearer test-bearer" {
		t.Fatalf("authorization = %q, want Bearer test-bearer", got)
	}
}

func TestRPCSnapshot_UsesAuthenticatedHTTPForStockT3(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	if _, err := p.rpcSnapshot(); err != nil {
		t.Fatalf("rpcSnapshot: %v", err)
	}
	if calls := server.snapshotCalls(); calls != 1 {
		t.Fatalf("snapshot HTTP calls = %d, want 1", calls)
	}
	if got := server.lastSnapshotAuthorization(); got != "Bearer test-bearer" {
		t.Fatalf("snapshot authorization = %q, want Bearer test-bearer", got)
	}
	if calls := server.wsCalls(); calls != 0 {
		t.Fatalf("snapshot websocket calls = %d, want 0", calls)
	}
}

func TestRPCSnapshot_RedactsBearerEchoedByHTTP(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{})
	server.setSnapshotFailure(http.StatusUnauthorized, "rejected test-bearer")
	defer server.Close()
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() { defaultWSURLCandidates = oldDefaults })
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	_, err := p.rpcSnapshot()
	if err == nil {
		t.Fatal("rpcSnapshot error = nil, want HTTP rejection")
	}
	if strings.Contains(err.Error(), "test-bearer") {
		t.Fatalf("rpcSnapshot leaked bearer in error: %v", err)
	}
}

func TestRPCSnapshot_FallsBackToLegacyWebSocketWhenHTTPEndpointUnsupported(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{},
	})
	server.setSnapshotFailure(http.StatusNotFound, "not found")
	server.setAuthFailures(1, http.StatusNotFound, "not found")
	defer server.Close()
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() { defaultWSURLCandidates = oldDefaults })
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	if _, err := p.rpcSnapshot(); err != nil {
		t.Fatalf("rpcSnapshot legacy fallback: %v", err)
	}
	if calls := server.wsCalls(); calls != 1 {
		t.Fatalf("legacy snapshot websocket calls = %d, want 1", calls)
	}
}

func TestRPCSnapshot_TriesNextCandidateBeforeLegacyFallback(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	stale := newT3BridgeTestServer(t, map[string]interface{}{})
	stale.setSnapshotFailure(http.StatusNotFound, "not found")
	defer stale.Close()
	current := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{},
	})
	defer current.Close()
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() { defaultWSURLCandidates = oldDefaults })
	t3Home := t.TempDir()
	if err := os.WriteFile(filepath.Join(t3Home, "ws-url"), []byte(current.wsURL()), 0o644); err != nil {
		t.Fatalf("write ws-url: %v", err)
	}
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", stale.wsURL())
	t.Setenv("T3_HOME", t3Home)
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	if _, err := p.rpcSnapshot(); err != nil {
		t.Fatalf("rpcSnapshot current candidate: %v", err)
	}
	if calls := stale.snapshotCalls(); calls != 1 {
		t.Fatalf("stale snapshot HTTP calls = %d, want 1", calls)
	}
	if calls := stale.wsCalls(); calls != 0 {
		t.Fatalf("stale snapshot websocket calls = %d, want 0", calls)
	}
	if calls := current.snapshotCalls(); calls != 1 {
		t.Fatalf("current snapshot HTTP calls = %d, want 1", calls)
	}
}

func TestRPCSnapshot_FallsBackToLegacyWebSocketWhenHTTPSnapshotReturnsHTML(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{},
	})
	server.setSnapshotRawBody("text/html", "<!doctype html><html><body>t3</body></html>")
	server.setAuthFailures(1, http.StatusNotFound, "not found")
	defer server.Close()
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() { defaultWSURLCandidates = oldDefaults })
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	if _, err := p.rpcSnapshot(); err != nil {
		t.Fatalf("rpcSnapshot legacy fallback: %v", err)
	}
	if calls := server.wsCalls(); calls != 1 {
		t.Fatalf("legacy snapshot websocket calls = %d, want 1", calls)
	}
}

func TestRPCSnapshot_HandlesResultWrappedHTTPSnapshot(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"result": map[string]interface{}{
			"threads": []interface{}{
				map[string]interface{}{
					"id":        "thread-1",
					"projectId": "project-1",
					"customMetadata": map[string]interface{}{
						"gc.agent":       "mayor",
						"gc.sessionName": "mayor",
					},
					"session": map[string]interface{}{
						"status": "ready",
					},
				},
			},
		},
	})
	defer server.Close()
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() { defaultWSURLCandidates = oldDefaults })
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	if !p.IsRunning("mayor") {
		t.Fatal("IsRunning(result-wrapped HTTP snapshot) = false, want true")
	}
	if calls := server.snapshotCalls(); calls != 1 {
		t.Fatalf("snapshot HTTP calls = %d, want 1", calls)
	}
	if calls := server.wsCalls(); calls != 0 {
		t.Fatalf("snapshot websocket calls = %d, want 0", calls)
	}
}

func TestStart_ReusedThreadDoesNotInjectStartupTurns(t *testing.T) {
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"projects": []interface{}{
			map[string]interface{}{
				"id":            "project-1",
				"workspaceRoot": "/tmp/mayor",
			},
		},
		"threads": []interface{}{
			map[string]interface{}{
				"id": "thread-1",
				"session": map[string]interface{}{
					"status": "ready",
				},
			},
		},
	})
	defer server.Close()

	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}
	cfg := runtime.Config{
		WorkDir:      "/tmp/mayor",
		Command:      "codex",
		PromptSuffix: "gc prime --hook",
		Nudge:        "Check mail and hook status, then act accordingly.",
		Env: map[string]string{
			"GC_CITY_PATH": "/tmp/gc",
			"GC_ALIAS":     "mayor",
			"GC_TEMPLATE":  "mayor",
			"GC_PROVIDER":  "codex",
			"GC_MODEL":     "gpt-5.4",
		},
	}
	server.snapshot["threads"] = []interface{}{
		map[string]interface{}{
			"id":        "thread-1",
			"projectId": "project-1",
			"title":     "mayor · mayor",
			"model":     "gpt-5.4",
			"customMetadata": map[string]interface{}{
				"gc.agent":           "mayor",
				"gc.sessionName":     "mayor",
				"gc.startupTemplate": "mayor",
				"gc.startupWorkDir":  cfg.WorkDir,
				"gc.runtimeProvider": "codex",
				"gc.startupModel":    "gpt-5.4",
			},
			"session": map[string]interface{}{
				"status": "ready",
			},
		},
	}

	if err := p.Start(context.Background(), "mayor", cfg); err != nil {
		t.Fatalf("Start(reuse): %v", err)
	}

	for _, typ := range server.commandTypes() {
		if typ == "thread.turn.start" {
			t.Fatalf("reused thread received startup turn: commands=%v", server.commandTypes())
		}
	}
}

func TestBuildThreadEnv_DropsStartupEnvelopeAndDoltliteServerEnv(t *testing.T) {
	env := buildThreadEnv(map[string]string{
		"GC_STARTUP_ENVELOPE":      `{"runtime":{"provider":"claudeAgent","model":"claude-sonnet-4-6"}}`,
		"GC_BEADS_BACKEND":         "doltlite",
		"GC_NATIVE_DOLTLITE_BEADS": "true",
		"GC_MODEL":                 "gpt-5.4-mini",
		"GC_SESSION_NAME":          "gc--mayor",
		"GC_DOLT_HOST":             "127.0.0.1",
		"GC_DOLT_PORT":             "35819",
		"BEADS_DOLT_SHARED_SERVER": "1",
		"NOT_GC":                   "ignore",
	})

	if _, ok := env["GC_STARTUP_ENVELOPE"]; ok {
		t.Fatal("GC_STARTUP_ENVELOPE should not persist into thread env")
	}
	if env["GC_MODEL"] != "gpt-5.4-mini" {
		t.Fatalf("GC_MODEL = %q, want gpt-5.4-mini", env["GC_MODEL"])
	}
	if env["GC_SESSION_NAME"] != "gc--mayor" {
		t.Fatalf("GC_SESSION_NAME = %q, want gc--mayor", env["GC_SESSION_NAME"])
	}
	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "BEADS_DOLT_SHARED_SERVER", "BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT", "BEADS_DOLT_SERVER_MODE"} {
		if _, ok := env[key]; ok {
			t.Fatalf("%s should not persist into DoltLite thread env", key)
		}
	}
	if _, ok := env["NOT_GC"]; ok {
		t.Fatal("non-GC key should not persist into thread env")
	}
}

func TestBuildThreadEnv_MirrorsDoltEndpointForNonDoltliteSessions(t *testing.T) {
	env := buildThreadEnv(map[string]string{
		"GC_BEADS_BACKEND":         "dolt",
		"GC_NATIVE_DOLTLITE_BEADS": "true",
		"GC_DOLT_HOST":             "dolt.example.internal",
		"GC_DOLT_PORT":             "4407",
		"BEADS_DOLT_SERVER_HOST":   "stale.example.invalid",
		"BEADS_DOLT_SERVER_PORT":   "9999",
		"BEADS_DOLT_PORT":          "9998",
		"BEADS_DOLT_SERVER_MODE":   "0",
		"BEADS_DOLT_SHARED_SERVER": "1",
		"GC_STARTUP_ENVELOPE":      `{"runtime":{"provider":"claudeAgent","model":"claude-sonnet-4-6"}}`,
		"NOT_GC":                   "ignore",
	})

	want := map[string]string{
		"GC_DOLT_HOST":           "dolt.example.internal",
		"GC_DOLT_PORT":           "4407",
		"BEADS_DOLT_SERVER_HOST": "dolt.example.internal",
		"BEADS_DOLT_SERVER_PORT": "4407",
		"BEADS_DOLT_PORT":        "4407",
		"BEADS_DOLT_SERVER_MODE": "1",
	}
	for key, value := range want {
		if env[key] != value {
			t.Fatalf("%s = %q, want %q", key, env[key], value)
		}
	}
	for _, key := range []string{"GC_STARTUP_ENVELOPE", "BEADS_DOLT_SHARED_SERVER", "NOT_GC"} {
		if _, ok := env[key]; ok {
			t.Fatalf("%s should not persist into non-DoltLite thread env", key)
		}
	}
}

// TestBuildThreadEnv_ForwardsSharedServerOptOutForWithheldDoltPort pins the
// thread half of the gastownhall/gascity#1656 withhold. With the managed port
// withheld, nothing in the thread env outranks a HOME-level
// dolt.shared-server: true any more, so the thread's bd would read and write
// the host-wide shared server instead of the managed one the scope's
// .beads/dolt-server.port mirror tracks. The session env's shared-server
// opt-out must therefore reach the thread, and no port may be rebuilt from it.
func TestBuildThreadEnv_ForwardsSharedServerOptOutForWithheldDoltPort(t *testing.T) {
	sessionEnv := runtimetest.WithheldManagedDoltEnv()
	sessionEnv["GC_BEADS_BACKEND"] = "dolt"
	sessionEnv["GC_SESSION_NAME"] = "gc--worker"

	env := buildThreadEnv(sessionEnv)

	for key, want := range map[string]string{
		"BEADS_DOLT_SHARED_SERVER": "0",
		"BD_DOLT_SHARED_SERVER":    "false",
		"GC_DOLT_MANAGED_LOCAL":    "1",
	} {
		if got := env[key]; got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{"GC_DOLT_PORT", "BEADS_DOLT_PORT", "BEADS_DOLT_SERVER_PORT", "BEADS_DOLT_SERVER_MODE"} {
		if got, ok := env[key]; ok {
			t.Fatalf("%s = %q rebuilt for a withheld port; the thread's bd must follow the scope's port mirror", key, got)
		}
	}
}

// TestBuildThreadEnv_PreservesHolderTokenAlignedToInstanceToken proves the GC_
// allowlist does not strip the incarnation credential: BEADS_HOLDER_TOKEN
// (BEADS_-prefixed, so dropped by the allowlist) is realigned to the surviving
// GC_INSTANCE_TOKEN on BOTH the doltlite and normal return paths, so the visible
// T3 thread presents the same holder token bd would see from any other provider.
func TestBuildThreadEnv_PreservesHolderTokenAlignedToInstanceToken(t *testing.T) {
	for _, backend := range []string{"doltlite", "dolt"} {
		env := buildThreadEnv(map[string]string{
			"GC_BEADS_BACKEND":   backend,
			"GC_INSTANCE_TOKEN":  "tok-abc",
			"BEADS_HOLDER_TOKEN": "stale-mismatch", // BEADS_-prefixed: stripped, then realigned
			"GC_SESSION_NAME":    "gc--worker",
		})
		if env["BEADS_HOLDER_TOKEN"] != "tok-abc" {
			t.Errorf("backend=%s: BEADS_HOLDER_TOKEN = %q, want realigned to GC_INSTANCE_TOKEN tok-abc", backend, env["BEADS_HOLDER_TOKEN"])
		}
		if env["GC_INSTANCE_TOKEN"] != "tok-abc" {
			t.Errorf("backend=%s: GC_INSTANCE_TOKEN = %q, want tok-abc", backend, env["GC_INSTANCE_TOKEN"])
		}
	}
}

// TestBuildThreadEnv_NoHolderTokenWithoutInstanceToken proves the holder token is
// not fabricated when there is no incarnation to align to.
func TestBuildThreadEnv_NoHolderTokenWithoutInstanceToken(t *testing.T) {
	env := buildThreadEnv(map[string]string{"GC_SESSION_NAME": "gc--worker"})
	if _, ok := env["BEADS_HOLDER_TOKEN"]; ok {
		t.Errorf("BEADS_HOLDER_TOKEN set without a GC_INSTANCE_TOKEN: %q", env["BEADS_HOLDER_TOKEN"])
	}
}

func TestBuildGCMetadata_UsesFirstClassT3BridgeProviderName(t *testing.T) {
	meta := buildGCMetadata(StartupEnvelope{}, "codex", nil)
	if got := meta["gc.provider"]; got != "t3bridge" {
		t.Fatalf("gc.provider = %v, want t3bridge", got)
	}
}

func TestDeriveProjectWorkspaceRoot_UsesCityRootForCityAgents(t *testing.T) {
	root := deriveProjectWorkspaceRoot("/data/projects/gc/.gc/agents/deacon", StartupEnvelope{
		GC: GCSection{
			CityPath: "/data/projects/gc",
			Agent:    "deacon",
		},
	})

	if root != "/data/projects/gc" {
		t.Fatalf("root = %q, want /data/projects/gc", root)
	}
}

func TestDeriveProjectWorkspaceRoot_UsesRigRootForRigAgents(t *testing.T) {
	root := deriveProjectWorkspaceRoot("/data/projects/gc/.gc/agents/t3code/witness", StartupEnvelope{
		GC: GCSection{
			CityPath: "/data/projects/gc",
			RigPath:  "/data/projects/t3code",
			RigName:  "t3code",
			Agent:    "t3code/witness",
		},
	})

	if root != "/data/projects/t3code" {
		t.Fatalf("root = %q, want /data/projects/t3code", root)
	}
}

func TestDeriveProjectTitle_UsesWorkspaceRootInsteadOfAgentCwd(t *testing.T) {
	title := deriveProjectTitle("deacon", "/data/projects/gc", StartupEnvelope{
		GC: GCSection{
			Agent: "deacon",
		},
	})

	if title != "gc" {
		t.Fatalf("title = %q, want gc", title)
	}
}

func TestResolveActiveProjectID_UsesResultWrappedSnapshot(t *testing.T) {
	snapshot := map[string]interface{}{
		"result": map[string]interface{}{
			"projects": []interface{}{
				map[string]interface{}{
					"id":            "project-1",
					"workspaceRoot": "/data/projects/gascity",
				},
			},
		},
	}

	if got := resolveActiveProjectID(snapshot, "/data/projects/gascity"); got != "project-1" {
		t.Fatalf("resolveActiveProjectID(result-wrapped) = %q, want project-1", got)
	}
}

func TestWaitForThreadGCMetadata_RecognizesProjectedSessionEnv(t *testing.T) {
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":        "thread-1",
				"projectId": "project-1",
				"customMetadata": map[string]interface{}{
					"gc.agent":       "t3code/crew",
					"gc.sessionName": "t3code--crew",
					"gc.rig":         "t3code",
					"gc.sessionEnv":  `{"GC_SESSION_NAME":"t3code--crew","GC_AGENT":"t3code/crew","GC_ALIAS":"t3code/crew","GC_CITY":"gc","GC_CITY_PATH":"/data/projects/gc","GC_TEMPLATE":"t3code/crew","GC_RIG":"t3code","GC_RIG_ROOT":"/data/projects/t3code"}`,
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if err := p.waitForThreadGCMetadata("thread-1", 500*time.Millisecond); err != nil {
		t.Fatalf("waitForThreadGCMetadata: %v", err)
	}
}

func TestResolveBindingProviderModel_DefaultsCodexToGPT54WhenModelMissing(t *testing.T) {
	provider, model := resolveBindingProviderModel(threadBinding{
		Provider: "codex",
	}, nil)

	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != defaultCodexModel {
		t.Fatalf("model = %q, want %s", model, defaultCodexModel)
	}
}

func TestSetMetaGetMetaRemoveMeta_UsesNativeStateStore(t *testing.T) {
	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":        "thread-1",
				"projectId": "project-1",
				"customMetadata": map[string]interface{}{
					"gc.agent":       "t3code/crew",
					"gc.sessionName": "t3code--crew",
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if err := p.SetMeta("t3code--crew", "GC_DRAIN", "123"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	got, err := p.GetMeta("t3code--crew", "GC_DRAIN")
	if err != nil {
		t.Fatalf("GetMeta: %v", err)
	}
	if got != "123" {
		t.Fatalf("GC_DRAIN = %q, want 123", got)
	}
	if err := p.RemoveMeta("t3code--crew", "GC_DRAIN"); err != nil {
		t.Fatalf("RemoveMeta: %v", err)
	}
	got, err = p.GetMeta("t3code--crew", "GC_DRAIN")
	if err != nil {
		t.Fatalf("GetMeta(after remove): %v", err)
	}
	if got != "" {
		t.Fatalf("GC_DRAIN after remove = %q, want empty", got)
	}
}

func TestMetaFilePath_SanitizesNameAndKey(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("GC_T3BRIDGE_STATE_DIR", stateDir)

	path := metaFilePath("../crew/name", "../../GC/DRAIN")
	rel, err := filepath.Rel(stateDir, path)
	if err != nil {
		t.Fatalf("rel meta path: %v", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		t.Fatalf("meta path escaped state dir: %q", path)
	}
	if got, want := filepath.Base(path), ".._crew_name.meta..._.._GC_DRAIN"; got != want {
		t.Fatalf("meta filename = %q, want %q", got, want)
	}
}

func TestCopyTo_UsesThreadWorkDir(t *testing.T) {
	workDir := t.TempDir()
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "note.txt")
	if err := os.WriteFile(srcFile, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write src file: %v", err)
	}

	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":        "thread-1",
				"projectId": "project-1",
				"customMetadata": map[string]interface{}{
					"gc.agent":          "t3code/crew",
					"gc.sessionName":    "t3code--crew",
					"gc.startupWorkDir": workDir,
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if err := p.CopyTo("t3code--crew", srcFile, "nested/copied.txt"); err != nil {
		t.Fatalf("CopyTo: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(workDir, "nested", "copied.txt"))
	if err != nil {
		t.Fatalf("read copied file: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("copied file = %q, want hello", string(data))
	}
}

func TestCopyTo_RejectsRelDstEscapingWorkDir(t *testing.T) {
	parent := t.TempDir()
	workDir := filepath.Join(parent, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir workDir: %v", err)
	}
	srcFile := filepath.Join(parent, "note.txt")
	if err := os.WriteFile(srcFile, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write src file: %v", err)
	}

	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":        "thread-1",
				"projectId": "project-1",
				"customMetadata": map[string]interface{}{
					"gc.agent":          "t3code/crew",
					"gc.sessionName":    "t3code--crew",
					"gc.startupWorkDir": workDir,
				},
			},
		},
	})
	defer server.Close()
	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_WS_URL", server.wsURL())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if err := p.CopyTo("t3code--crew", srcFile, "../outside.txt"); err != nil {
		t.Fatalf("CopyTo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "outside.txt")); !os.IsNotExist(err) {
		t.Fatalf("outside file stat err = %v, want not exist", err)
	}
}

type t3BridgeTestServer struct {
	t              *testing.T
	server         *httptest.Server
	mu             sync.Mutex
	commands       []string
	payloads       []map[string]interface{}
	rejectCommands map[string]interface{}
	snapshot       map[string]interface{}
	snapshots      []map[string]interface{}
	commandHook    func(payload map[string]interface{})
	// snapshotHook runs as the server answers a snapshot read, after it
	// chose the snapshot it answers.
	snapshotHook       func()
	commandDrops       int
	commandDropClose   []byte
	stalled            bool
	authStalled        bool
	upgradeStalled     bool
	released           chan struct{}
	closeOnce          sync.Once
	authFailures       int
	authFailureStatus  int
	authFailureBody    string
	authRequestCount   int
	authAuthorization  []string
	authRawType        string
	authRawBody        string
	snapshotRequests   int
	snapshotAuth       []string
	snapshotFailStatus int
	snapshotFailBody   string
	snapshotRawType    string
	snapshotRawBody    string
	wsAuthorization    []string
	wsRequestCount     int

	// stateful, projects, and threads back newStatefulT3BridgeTestServer:
	// instead of returning the fixed snapshot field, orchestration.getSnapshot
	// recomputes its response from state that orchestration.dispatchCommand
	// calls actually mutate.
	stateful bool
	projects map[string]map[string]interface{}
	threads  map[string]map[string]interface{}
}

func newT3BridgeTestServer(t *testing.T, snapshot map[string]interface{}) *t3BridgeTestServer {
	t.Helper()
	return newT3BridgeTestServerCore(t, snapshot, false)
}

// newStatefulT3BridgeTestServer starts a hermetic T3 bridge fake whose
// project/thread state is derived dynamically from dispatched commands
// (project.create, thread.create, thread.session.stop, thread.meta.update,
// thread.archive) rather than a fixed snapshot, so a conformance suite can
// exercise the full create/reuse/observe/stop lifecycle against a real
// provider without a live T3 Code process. It shares newT3BridgeTestServer's
// connection handling (one WebSocket upgrade per RPC call, matching the
// production client's dial-per-request behavior) and its single
// httptest.NewServer call site.
func newStatefulT3BridgeTestServer(t *testing.T) *t3BridgeTestServer {
	t.Helper()
	return newT3BridgeTestServerCore(t, nil, true)
}

func newT3BridgeTestServerCore(t *testing.T, snapshot map[string]interface{}, stateful bool) *t3BridgeTestServer {
	t.Helper()
	ts := &t3BridgeTestServer{
		t:        t,
		released: make(chan struct{}),
		snapshot: snapshot,
		stateful: stateful,
		projects: make(map[string]map[string]interface{}),
		threads:  make(map[string]map[string]interface{}),
	}
	upgrader := websocket.Upgrader{}
	ts.server = httptest.NewServer(testutil.IgnoreForeignLoopbackProbes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/ws-token" || r.URL.Path == "/api/auth/bridge-ws-token" || r.URL.Path == "/api/auth/websocket-ticket" {
			ts.mu.Lock()
			ts.authRequestCount++
			ts.authAuthorization = append(ts.authAuthorization, r.Header.Get("Authorization"))
			failuresRemaining := ts.authFailures
			if ts.authFailures > 0 {
				ts.authFailures--
			}
			failureStatus := ts.authFailureStatus
			failureBody := ts.authFailureBody
			rawType := ts.authRawType
			rawBody := ts.authRawBody
			authStalled := ts.authStalled
			ts.mu.Unlock()
			if authStalled {
				select {
				case <-r.Context().Done():
				case <-ts.released:
				}
				return
			}
			if failuresRemaining > 0 {
				if failureStatus == 0 {
					failureStatus = http.StatusServiceUnavailable
				}
				if failureBody == "" {
					failureBody = "bridge warming up"
				}
				http.Error(w, failureBody, failureStatus)
				return
			}
			if rawBody != "" {
				w.Header().Set("Content-Type", rawType)
				_, _ = io.WriteString(w, rawBody)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/auth/websocket-ticket" {
				_ = json.NewEncoder(w).Encode(map[string]string{
					"ticket":    "test-ws-ticket",
					"expiresAt": "2099-01-01T00:00:00Z",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "test-ws-token"})
			return
		}
		if r.URL.Path == "/api/orchestration/snapshot" {
			ts.mu.Lock()
			ts.snapshotRequests++
			ts.snapshotAuth = append(ts.snapshotAuth, r.Header.Get("Authorization"))
			failureStatus := ts.snapshotFailStatus
			failureBody := ts.snapshotFailBody
			rawType := ts.snapshotRawType
			rawBody := ts.snapshotRawBody
			stalled := ts.stalled
			ts.mu.Unlock()
			if stalled {
				select {
				case <-r.Context().Done():
				case <-ts.released:
				}
				return
			}
			snapshot, ok := ts.nextSnapshot()
			if !ok {
				http.Error(w, "bridge warming up", http.StatusServiceUnavailable)
				return
			}
			if failureStatus != 0 {
				http.Error(w, failureBody, failureStatus)
				return
			}
			if rawBody != "" {
				w.Header().Set("Content-Type", rawType)
				_, _ = io.WriteString(w, rawBody)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(snapshot)
			return
		}
		ts.mu.Lock()
		ts.wsRequestCount++
		ts.wsAuthorization = append(ts.wsAuthorization, r.Header.Get("Authorization"))
		upgradeStalled := ts.upgradeStalled
		ts.mu.Unlock()
		if upgradeStalled {
			select {
			case <-r.Context().Done():
			case <-ts.released:
			}
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()

		var req struct {
			ID      string          `json:"id"`
			Tag     string          `json:"tag"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := conn.ReadJSON(&req); err != nil {
			t.Errorf("read websocket request: %v", err)
			return
		}

		value := map[string]interface{}{}
		switch req.Tag {
		case "orchestration.getSnapshot":
			ts.mu.Lock()
			stalled := ts.stalled
			ts.mu.Unlock()
			if stalled {
				_, _, _ = conn.ReadMessage() // unanswered: returns when the client leaves
				return
			}
			snapshot, ok := ts.nextSnapshot()
			if !ok {
				return // an outage: the connection closes without an answer
			}
			value = snapshot
		case "orchestration.dispatchCommand":
			var payload map[string]interface{}
			if err := json.Unmarshal(req.Payload, &payload); err != nil {
				t.Errorf("decode dispatch payload: %v", err)
				return
			}
			ts.recordCommand(commandType(payload))
			ts.recordPayload(payload)
			ts.mu.Lock()
			hook := ts.commandHook
			dropped := ts.commandDrops > 0
			if dropped {
				ts.commandDrops--
			}
			dropClose := ts.commandDropClose
			ts.mu.Unlock()
			if hook != nil {
				hook(payload)
			}
			if dropped {
				if dropClose != nil {
					if err := conn.WriteMessage(websocket.CloseMessage, dropClose); err != nil {
						t.Errorf("write websocket close: %v", err)
					}
				}
				return // taken, but the connection closes without an answer
			}
			if ts.stateful {
				ts.applyCommand(commandType(payload), payload)
			}
		}

		exit := map[string]interface{}{
			"_tag":  "Success",
			"value": value,
		}
		if cause, rejected := ts.rejection(req.Tag, req.Payload); rejected {
			exit = map[string]interface{}{
				"_tag":  "Failure",
				"cause": cause,
			}
		}
		resp := map[string]interface{}{
			"_tag":      "Exit",
			"requestId": req.ID,
			"exit":      exit,
		}
		if err := conn.WriteJSON(resp); err != nil {
			t.Errorf("write websocket response: %v", err)
		}
	})))
	return ts
}

func (ts *t3BridgeTestServer) Close() {
	ts.closeOnce.Do(func() { close(ts.released) })
	ts.server.CloseClientConnections()
	ts.server.Close()
}

// setStalled makes every snapshot read, over HTTP or the WebSocket, go
// unanswered until the client gives up or the server closes.
func (ts *t3BridgeTestServer) setStalled() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.stalled = true
}

// setAuthStalled makes every auth request (ws token or websocket ticket) go
// unanswered until the client gives up or the server closes.
func (ts *t3BridgeTestServer) setAuthStalled() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.authStalled = true
}

// setUpgradeStalled leaves every WebSocket upgrade request unanswered, so the
// client's handshake stalls until it gives up or the server closes.
func (ts *t3BridgeTestServer) setUpgradeStalled() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.upgradeStalled = true
}

func (ts *t3BridgeTestServer) wsURL() string {
	return "ws" + strings.TrimPrefix(ts.server.URL, "http")
}

// setSnapshots scripts the snapshots the server answers: each snapshot read,
// over HTTP or the WebSocket, takes the next, and the last repeats. A nil
// entry is an outage: HTTP answers 503 and the WebSocket closes unanswered.
func (ts *t3BridgeTestServer) setSnapshots(seq ...map[string]interface{}) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.snapshots = seq
}

// setCommandHook runs hook on every dispatched command, after it is recorded
// and before it is answered.
func (ts *t3BridgeTestServer) setCommandHook(hook func(payload map[string]interface{})) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.commandHook = hook
}

// dropNextCommand makes the next dispatched command go unanswered: it is
// recorded and its hook runs, then its connection closes, as when T3 took a
// command and the answer was lost.
func (ts *t3BridgeTestServer) dropNextCommand() {
	ts.closeCommands(1, nil)
}

// closeCommands is dropCommands whose connections send closeMessage, a close
// frame's payload, before they close, as when T3 took a command and shut down
// before answering. A nil closeMessage sends no close frame.
func (ts *t3BridgeTestServer) closeCommands(n int, closeMessage []byte) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.commandDrops = n
	ts.commandDropClose = closeMessage
}

// nextSnapshot is the snapshot the next read answers; false for an outage.
func (ts *t3BridgeTestServer) nextSnapshot() (map[string]interface{}, bool) {
	if ts.stateful {
		return ts.dynamicSnapshot(), true
	}
	ts.mu.Lock()
	next, ok := ts.snapshot, true
	if len(ts.snapshots) > 0 {
		next = ts.snapshots[0]
		ok = next != nil
		if len(ts.snapshots) > 1 {
			ts.snapshots = ts.snapshots[1:]
		}
	}
	hook := ts.snapshotHook
	ts.mu.Unlock()
	if hook != nil {
		hook()
	}
	return next, ok
}

func (ts *t3BridgeTestServer) recordCommand(typ string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.commands = append(ts.commands, typ)
}

func (ts *t3BridgeTestServer) recordPayload(payload map[string]interface{}) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.payloads = append(ts.payloads, payload)
}

// commandPayloads returns every dispatched command payload of the given type.
func (ts *t3BridgeTestServer) commandPayloads(typ string) []map[string]interface{} {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	var out []map[string]interface{}
	for _, payload := range ts.payloads {
		if commandType(payload) == typ {
			out = append(out, payload)
		}
	}
	return out
}

// rejectCommand makes the bridge answer every dispatched command of the given
// type with an Exit Failure whose cause is a Fail carrying T3's command
// invariant error with message: T3's definitive rejection.
func (ts *t3BridgeTestServer) rejectCommand(typ, message string) {
	ts.failCommand(typ, map[string]interface{}{
		"_tag":  "Fail",
		"error": map[string]interface{}{"_tag": "OrchestrationCommandInvariantError", "message": message},
	})
}

// failCommand makes the bridge answer every dispatched command of the given
// type with an Exit Failure carrying cause verbatim.
func (ts *t3BridgeTestServer) failCommand(typ string, cause interface{}) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.rejectCommands == nil {
		ts.rejectCommands = make(map[string]interface{})
	}
	ts.rejectCommands[typ] = cause
}

func (ts *t3BridgeTestServer) rejection(tag string, raw json.RawMessage) (interface{}, bool) {
	if tag != "orchestration.dispatchCommand" {
		return nil, false
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, false
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	cause, ok := ts.rejectCommands[commandType(payload)]
	return cause, ok
}

func (ts *t3BridgeTestServer) commandTypes() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]string(nil), ts.commands...)
}

func (ts *t3BridgeTestServer) setAuthFailures(count, status int, body string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.authFailures = count
	ts.authFailureStatus = status
	ts.authFailureBody = body
}

func (ts *t3BridgeTestServer) setSnapshotFailure(status int, body string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.snapshotFailStatus = status
	ts.snapshotFailBody = body
}

// setAuthRawBody makes the auth routes answer 200 with a verbatim body and
// content type, standing in for a bridge whose SPA catch-all serves HTML at an
// unknown API path.
func (ts *t3BridgeTestServer) setAuthRawBody(contentType, body string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.authRawType = contentType
	ts.authRawBody = body
}

// setSnapshotRawBody makes the orchestration-snapshot route answer 200 with a
// verbatim body and content type.
func (ts *t3BridgeTestServer) setSnapshotRawBody(contentType, body string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.snapshotRawType = contentType
	ts.snapshotRawBody = body
}

func (ts *t3BridgeTestServer) authCalls() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.authRequestCount
}

func (ts *t3BridgeTestServer) lastAuthAuthorization() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.authAuthorization) == 0 {
		return ""
	}
	return ts.authAuthorization[len(ts.authAuthorization)-1]
}

func (ts *t3BridgeTestServer) snapshotCalls() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.snapshotRequests
}

func (ts *t3BridgeTestServer) lastSnapshotAuthorization() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.snapshotAuth) == 0 {
		return ""
	}
	return ts.snapshotAuth[len(ts.snapshotAuth)-1]
}

func (ts *t3BridgeTestServer) wsCalls() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.wsRequestCount
}

// applyCommand mutates ts's dynamic project/thread state to reflect a
// dispatched command. Only meaningful when stateful is true; the six
// handle*Locked helpers below assume ts.mu is already held.
func (ts *t3BridgeTestServer) applyCommand(typ string, payload map[string]interface{}) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	switch typ {
	case "project.create":
		ts.handleProjectCreateLocked(payload)
	case "thread.create":
		ts.handleThreadCreateLocked(payload)
	case "thread.session.stop":
		ts.setThreadSessionStatusLocked(payload, "stopped")
	case "thread.meta.update":
		ts.handleThreadMetaUpdateLocked(payload)
	case "thread.archive":
		ts.handleThreadArchiveLocked(payload)
	case "thread.activity.append", "thread.turn.start", "thread.turn.interrupt":
		// No state mutation needed: conformance assertions only cover
		// project/thread/session/metadata shape, not activity/turn history.
	}
}

// dynamicSnapshot computes the current orchestration.getSnapshot response
// from ts's project/thread state. It returns deep copies built while ts.mu is
// held, so the caller can encode the snapshot outside the lock while
// applyCommand keeps mutating the live thread and project maps.
func (ts *t3BridgeTestServer) dynamicSnapshot() map[string]interface{} {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	threads := make([]interface{}, 0, len(ts.threads))
	for _, thread := range ts.threads {
		threads = append(threads, cloneStatefulThread(thread))
	}
	projects := make([]interface{}, 0, len(ts.projects))
	for _, project := range ts.projects {
		projects = append(projects, cloneStringInterfaceMap(project))
	}
	return map[string]interface{}{"threads": threads, "projects": projects}
}

func (ts *t3BridgeTestServer) handleProjectCreateLocked(payload map[string]interface{}) {
	projectID, _ := payload["projectId"].(string)
	if projectID == "" {
		return
	}
	ts.projects[projectID] = map[string]interface{}{
		"id":            projectID,
		"workspaceRoot": payload["workspaceRoot"],
		"title":         payload["title"],
		"deletedAt":     nil,
	}
}

func (ts *t3BridgeTestServer) handleThreadCreateLocked(payload map[string]interface{}) {
	threadID, _ := payload["threadId"].(string)
	if threadID == "" {
		return
	}
	provider, model := "", ""
	if modelSelection, ok := payload["modelSelection"].(map[string]interface{}); ok {
		provider, _ = modelSelection["provider"].(string)
		model, _ = modelSelection["model"].(string)
	}
	customMetadata, ok := payload["customMetadata"].(map[string]interface{})
	if !ok || customMetadata == nil {
		customMetadata = map[string]interface{}{}
	} else {
		customMetadata = cloneStringInterfaceMap(customMetadata)
	}
	ts.threads[threadID] = map[string]interface{}{
		"id":             threadID,
		"projectId":      payload["projectId"],
		"title":          payload["title"],
		"provider":       provider,
		"model":          model,
		"customMetadata": customMetadata,
		"session":        map[string]interface{}{"status": "running"},
		"deletedAt":      nil,
	}
}

func (ts *t3BridgeTestServer) setThreadSessionStatusLocked(payload map[string]interface{}, status string) {
	threadID, _ := payload["threadId"].(string)
	thread := ts.threads[threadID]
	if thread == nil {
		return
	}
	thread["session"] = map[string]interface{}{"status": status}
}

func (ts *t3BridgeTestServer) handleThreadMetaUpdateLocked(payload map[string]interface{}) {
	threadID, _ := payload["threadId"].(string)
	thread := ts.threads[threadID]
	if thread == nil {
		return
	}
	if customMetadata, ok := payload["customMetadata"].(map[string]interface{}); ok {
		existing, _ := thread["customMetadata"].(map[string]interface{})
		if existing == nil {
			existing = map[string]interface{}{}
		}
		for k, v := range customMetadata {
			existing[k] = v
		}
		thread["customMetadata"] = existing
	}
	if modelSelection, ok := payload["modelSelection"].(map[string]interface{}); ok {
		if provider, ok := modelSelection["provider"].(string); ok && provider != "" {
			thread["provider"] = provider
		}
		if model, ok := modelSelection["model"].(string); ok && model != "" {
			thread["model"] = model
		}
	}
}

func (ts *t3BridgeTestServer) handleThreadArchiveLocked(payload map[string]interface{}) {
	threadID, _ := payload["threadId"].(string)
	thread := ts.threads[threadID]
	if thread == nil {
		return
	}
	thread["deletedAt"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// cloneStatefulThread copies a stateful-fake thread together with its nested
// customMetadata and session maps, the values applyCommand mutates in place.
func cloneStatefulThread(thread map[string]interface{}) map[string]interface{} {
	out := cloneStringInterfaceMap(thread)
	for _, key := range []string{"customMetadata", "session"} {
		if nested, ok := out[key].(map[string]interface{}); ok {
			out[key] = cloneStringInterfaceMap(nested)
		}
	}
	return out
}

func cloneStringInterfaceMap(m map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// TestT3BridgeStatefulSnapshotIsolated pins that a snapshot taken from the
// stateful fake is a deep copy: commands applied after it is taken must not
// reach the captured thread, which the HTTP handler encodes outside ts.mu.
func TestT3BridgeStatefulSnapshotIsolated(t *testing.T) {
	ts := newStatefulT3BridgeTestServer(t)
	t.Cleanup(ts.Close)

	ts.applyCommand("project.create", map[string]interface{}{
		"projectId":     "project-1",
		"workspaceRoot": t.TempDir(),
		"title":         "project",
	})
	ts.applyCommand("thread.create", map[string]interface{}{
		"threadId":       "thread-1",
		"projectId":      "project-1",
		"title":          "thread",
		"customMetadata": map[string]interface{}{"gc.session_name": "session-1"},
	})
	snapshot := ts.dynamicSnapshot()

	ts.applyCommand("thread.session.stop", map[string]interface{}{"threadId": "thread-1"})
	ts.applyCommand("thread.meta.update", map[string]interface{}{
		"threadId":       "thread-1",
		"customMetadata": map[string]interface{}{"gc.added_later": "yes"},
	})
	ts.applyCommand("thread.archive", map[string]interface{}{"threadId": "thread-1"})

	threads, _ := snapshot["threads"].([]interface{})
	if len(threads) != 1 {
		t.Fatalf("snapshot threads = %d, want 1", len(threads))
	}
	thread, _ := threads[0].(map[string]interface{})
	session, _ := thread["session"].(map[string]interface{})
	if got := session["status"]; got != "running" {
		t.Errorf("snapshot session status = %v, want running", got)
	}
	if got := thread["deletedAt"]; got != nil {
		t.Errorf("snapshot deletedAt = %v, want nil", got)
	}
	metadata, _ := thread["customMetadata"].(map[string]interface{})
	if _, ok := metadata["gc.added_later"]; ok {
		t.Errorf("snapshot customMetadata = %v, want no gc.added_later key", metadata)
	}
	if got := metadata["gc.session_name"]; got != "session-1" {
		t.Errorf("snapshot gc.session_name = %v, want session-1", got)
	}
}

func resetBridgeAuthCacheForTest(t *testing.T) {
	t.Helper()
	reset := func() {
		if err := lockBridgeAuth(context.Background()); err != nil {
			t.Fatal(err)
		}
		cachedBridgeWSToken = ""
		cachedBridgeWSTokenBaseURL = ""
		cachedBridgeWSTokenExpiresAt = time.Time{}
		unlockBridgeAuth()
	}
	reset()
	t.Cleanup(reset)
}

func commandType(payload map[string]interface{}) string {
	if typ, _ := payload["type"].(string); typ != "" {
		return typ
	}
	if nested, _ := payload["command"].(map[string]interface{}); nested != nil {
		typ, _ := nested["type"].(string)
		return typ
	}
	return ""
}

func TestResolveBindingProviderModel_FallsBackToThreadEnvModel(t *testing.T) {
	provider, model := resolveBindingProviderModel(threadBinding{
		Provider: "",
		Model:    "",
	}, map[string]string{
		"GC_PROVIDER": "codex",
		"GC_MODEL":    "gpt-5.4-mini",
	})
	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != "gpt-5.4-mini" {
		t.Fatalf("model = %q, want gpt-5.4-mini", model)
	}
}

func TestResolveBindingProviderModel_InfersCodexFromStoredGptModel(t *testing.T) {
	provider, model := resolveBindingProviderModel(threadBinding{
		Provider: "",
		Model:    "gpt-5.4-mini",
	}, nil)
	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != "gpt-5.4-mini" {
		t.Fatalf("model = %q, want gpt-5.4-mini", model)
	}
}

func TestRPCSnapshot_UsesUnauthenticatedLoopbackWebSocketUpgrade(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() {
		defaultWSURLCandidates = oldDefaults
	})

	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{},
	})
	server.setAuthFailures(2, http.StatusServiceUnavailable, "warming")
	defer server.Close()

	t.Setenv("T3_BEARER_TOKEN", "")
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("T3_WS_URL", server.wsURL())
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if _, err := p.rpcSnapshot(); err != nil {
		t.Fatalf("rpcSnapshot unauth loopback: %v", err)
	}
	if calls := server.authCalls(); calls != 0 {
		t.Fatalf("auth calls = %d, want 0", calls)
	}
}

func TestRPCSnapshot_FallsBackToWSURLFileWhenEnvStale(t *testing.T) {
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() {
		defaultWSURLCandidates = oldDefaults
	})

	server := newT3BridgeTestServer(t, map[string]interface{}{
		"threads": []interface{}{},
	})
	defer server.Close()

	t3Home := t.TempDir()
	if err := os.WriteFile(filepath.Join(t3Home, "ws-url"), []byte(server.wsURL()), 0o644); err != nil {
		t.Fatalf("write ws-url: %v", err)
	}
	t.Setenv("T3_HOME", t3Home)
	t.Setenv("T3_WS_URL", "ws://127.0.0.1:1/ws")

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	if _, err := p.rpcSnapshot(); err != nil {
		t.Fatalf("rpcSnapshot fallback: %v", err)
	}
}

func TestStart_TransientBridgeFailureReturnsInitializing(t *testing.T) {
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() {
		defaultWSURLCandidates = oldDefaults
	})

	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("T3_WS_URL", "ws://127.0.0.1:1/ws")

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	err := p.Start(context.Background(), "deacon", runtime.Config{
		WorkDir: "/tmp/deacon",
		Command: "codex",
		Env: map[string]string{
			"GC_CITY_PATH": "/tmp/gc",
			"GC_TEMPLATE":  "deacon",
			"GC_PROVIDER":  "codex",
			"GC_MODEL":     "gpt-5.4",
		},
	})
	if !errors.Is(err, runtime.ErrSessionInitializing) {
		t.Fatalf("Start error = %v, want ErrSessionInitializing", err)
	}
}

func TestPeek_TransientBridgeFailureSoftDegrades(t *testing.T) {
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() {
		defaultWSURLCandidates = oldDefaults
	})

	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("T3_WS_URL", "ws://127.0.0.1:1/ws")

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	out, err := p.Peek("deacon", 10)
	if err != nil {
		t.Fatalf("Peek error = %v, want nil", err)
	}
	if !strings.Contains(out, "temporarily unavailable") {
		t.Fatalf("Peek output = %q, want temporary-unavailable message", out)
	}
}

func TestResolveConfigProviderModel_PrefersStoredEnvelopeIntent(t *testing.T) {
	rawEnvelope, err := json.Marshal(StartupEnvelope{
		Runtime: RuntimeSection{
			Provider: "codex",
			Model:    "gpt-5.4-mini",
			WorkDir:  "/data/projects/gc/.gc/worktrees/t3code/refinery",
		},
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}

	provider, model, ok := resolveConfigProviderModel(&execStartConfig{
		Command:         "claude --print",
		Env:             map[string]string{},
		StartupEnvelope: rawEnvelope,
	})
	if !ok {
		t.Fatal("expected config provider/model to resolve")
	}
	if provider != "codex" {
		t.Fatalf("provider = %q, want codex", provider)
	}
	if model != "gpt-5.4-mini" {
		t.Fatalf("model = %q, want gpt-5.4-mini", model)
	}
}

// A transiently unreachable bridge is a failed observation, not an
// authoritative claim that no T3 sessions are running.
func TestListRunningSoftUnavailableIsRuntimeUnavailable(t *testing.T) {
	resetBridgeAuthCacheForTest(t)
	oldDefaults := defaultWSURLCandidates
	defaultWSURLCandidates = nil
	t.Cleanup(func() {
		defaultWSURLCandidates = oldDefaults
	})

	t.Setenv("T3_BEARER_TOKEN", "test-bearer")
	t.Setenv("T3_HOME", t.TempDir())
	t.Setenv("T3_WS_URL", "ws://127.0.0.1:1/ws")
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())

	p := &Provider{
		watchers:     make(map[string]context.CancelFunc),
		recentStarts: make(map[string]time.Time),
	}

	names, err := p.ListRunning("")
	if err == nil {
		t.Fatalf("ListRunning during bridge outage returned (%v, nil); empty success would be read as authoritative absence", names)
	}
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ListRunning error = %v, want errors.Is(runtime.ErrRuntimeUnavailable)", err)
	}
	if runtime.IsPartialListError(err) {
		t.Fatalf("ListRunning error = %v, want total observation failure rather than partial usable results", err)
	}
	if len(names) != 0 {
		t.Fatalf("ListRunning names = %v, want none alongside total observation failure", names)
	}
}

// The production seam-backed provider must distinguish a reachable empty T3
// snapshot from a snapshot failure. Cached snapshots keep the positive and
// confirmed-absent cases deterministic; the unreachable loopback endpoint owns
// the transport-failure edge.
func TestSeamBackedLivenessObservationPreservesSnapshotUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name        string
		wsURL       string
		recentStart bool
	}{
		{name: "unreachable snapshot is unknown", wsURL: "ws://127.0.0.1:1/ws"},
		{name: "hard snapshot setup error is unknown", wsURL: "not-a-websocket-url"},
		{name: "unreachable snapshot during recent start is provisionally live", wsURL: "ws://127.0.0.1:1/ws", recentStart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backed, sp := newSeamBackedSnapshotTestProvider(t, tc.wsURL)
			if tc.recentStart {
				backed.raw.setRecentStart("worker", time.Now())
			}

			obs, err := runtime.ObserveLivenessWithError(sp, "worker", nil)
			if tc.recentStart {
				if err != nil {
					t.Fatalf("ObserveLivenessWithError: %v", err)
				}
				if obs != (runtime.Liveness{Running: true, Alive: true}) {
					t.Fatalf("ObserveLivenessWithError observation = %+v, want provisional liveness", obs)
				}
				return
			}
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("ObserveLivenessWithError error = %v, want runtime unavailable", err)
			}
			if obs != (runtime.Liveness{}) {
				t.Fatalf("ObserveLivenessWithError observation = %+v, want zero with unknown result", obs)
			}
		})
	}

	for _, tc := range []struct {
		name        string
		recentStart bool
		wantLive    bool
	}{
		{name: "ordinary reachable empty snapshot confirms absence"},
		{name: "reachable empty snapshot during recent start is provisionally live", recentStart: true, wantLive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backed, sp := newSeamBackedSnapshotTestProvider(t, "ws://127.0.0.1:1/ws")
			backed.raw.cacheSnapshot(map[string]interface{}{"threads": []interface{}{}})
			if tc.recentStart {
				backed.raw.setRecentStart("worker", time.Now())
			}

			obs, err := runtime.ObserveLivenessWithError(sp, "worker", nil)
			if err != nil {
				t.Fatalf("ObserveLivenessWithError: %v", err)
			}
			want := runtime.Liveness{Running: tc.wantLive, Alive: tc.wantLive}
			if obs != want {
				t.Fatalf("ObserveLivenessWithError observation = %+v, want %+v", obs, want)
			}
			if got := backed.raw.IsRunning("worker"); got != tc.wantLive {
				t.Fatalf("IsRunning = %v, want %v", got, tc.wantLive)
			}
			if got := backed.raw.ProcessAlive("worker", nil); got != tc.wantLive {
				t.Fatalf("ProcessAlive = %v, want %v", got, tc.wantLive)
			}
		})
	}

	for _, tc := range t3SessionStatusExpectations() {
		t.Run("reachable matching thread with "+tc.name+" status", func(t *testing.T) {
			backed, sp := newSeamBackedSnapshotTestProvider(t, "ws://127.0.0.1:1/ws")
			backed.raw.cacheSnapshot(t3SessionStatusSnapshot("worker", tc))

			obs, err := runtime.ObserveLivenessWithError(sp, "worker", nil)
			if tc.wantUnavailable {
				if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
					t.Fatalf("ObserveLivenessWithError error = %v, want runtime unavailable", err)
				}
				if obs != (runtime.Liveness{}) {
					t.Fatalf("ObserveLivenessWithError observation = %+v, want zero with unknown result", obs)
				}
			} else {
				if err != nil {
					t.Fatalf("ObserveLivenessWithError: %v", err)
				}
				want := runtime.Liveness{Running: tc.wantLive, Alive: tc.wantLive}
				if obs != want {
					t.Fatalf("ObserveLivenessWithError observation = %+v, want %+v", obs, want)
				}
			}

			if got := backed.raw.IsRunning("worker"); got != tc.wantLive {
				t.Fatalf("IsRunning = %v, want %v", got, tc.wantLive)
			}
			if got := backed.raw.ProcessAlive("worker", nil); got != tc.wantLive {
				t.Fatalf("ProcessAlive = %v, want %v", got, tc.wantLive)
			}
		})
	}

	for _, status := range []string{"none", "gone"} {
		t.Run("recent start keeps legacy "+status+" provisionally live", func(t *testing.T) {
			backed, sp := newSeamBackedSnapshotTestProvider(t, "ws://127.0.0.1:1/ws")
			backed.raw.cacheSnapshot(map[string]interface{}{
				"threads": []interface{}{map[string]interface{}{
					"id":        "thread-1",
					"projectId": "project-1",
					"customMetadata": map[string]interface{}{
						"gc.sessionName": "worker",
					},
					"session": map[string]interface{}{"status": status},
				}},
			})
			backed.raw.setRecentStart("worker", time.Now())

			obs, err := runtime.ObserveLivenessWithError(sp, "worker", nil)
			if err != nil {
				t.Fatalf("ObserveLivenessWithError: %v", err)
			}
			if obs != (runtime.Liveness{Running: true, Alive: true}) {
				t.Fatalf("ObserveLivenessWithError observation = %+v, want provisional liveness", obs)
			}
			if !backed.raw.IsRunning("worker") {
				t.Fatal("IsRunning = false, want startup grace for legacy pre-session status")
			}
		})
	}

	t.Run("reachable matching malformed thread is unknown", func(t *testing.T) {
		backed, sp := newSeamBackedSnapshotTestProvider(t, "ws://127.0.0.1:1/ws")
		backed.raw.cacheSnapshot(map[string]interface{}{
			"threads": []interface{}{map[string]interface{}{
				"id": "thread-1",
				"customMetadata": map[string]interface{}{
					"gc.sessionName": "worker",
				},
				"session": map[string]interface{}{"status": "ready"},
			}},
		})

		obs, err := runtime.ObserveLivenessWithError(sp, "worker", nil)
		if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
			t.Fatalf("ObserveLivenessWithError error = %v, want runtime unavailable", err)
		}
		if obs != (runtime.Liveness{}) {
			t.Fatalf("ObserveLivenessWithError observation = %+v, want zero with malformed binding", obs)
		}
		if backed.raw.IsRunning("worker") {
			t.Fatal("IsRunning = true, want legacy false for malformed binding")
		}
		if backed.raw.ProcessAlive("worker", nil) {
			t.Fatal("ProcessAlive = true, want legacy false for malformed binding")
		}
	})
}

func TestListRunningClassifiesT3SessionStatuses(t *testing.T) {
	cases := append(t3SessionStatusExpectations(), t3SessionStatusExpectation{
		name: "malformed binding", status: "ready", includeStatus: true, malformed: true, wantUnavailable: true,
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &Provider{}
			p.cacheSnapshot(t3SessionStatusSnapshot("worker", tc))

			names, err := p.ListRunning("")
			if tc.wantUnavailable {
				if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
					t.Fatalf("ListRunning error = %v, want runtime unavailable", err)
				}
				if runtime.IsPartialListError(err) {
					t.Fatalf("ListRunning error = %v, want total failure with no usable names", err)
				}
			} else if err != nil {
				t.Fatalf("ListRunning: %v", err)
			}
			wantNames := []string(nil)
			if tc.wantLive {
				wantNames = []string{"worker"}
			}
			if strings.Join(names, ",") != strings.Join(wantNames, ",") {
				t.Fatalf("ListRunning names = %v, want %v", names, wantNames)
			}
		})
	}
}

func TestT3LivenessSurfacesSelectNewestEligibleDuplicateThread(t *testing.T) {
	thread := func(id, status, updatedAt, state string, deleted bool) map[string]interface{} {
		meta := map[string]interface{}{"gc.sessionName": "worker"}
		if state != "" {
			meta["gc.state"] = state
		}
		got := map[string]interface{}{
			"id":             id,
			"projectId":      "project-1",
			"updatedAt":      updatedAt,
			"customMetadata": meta,
			"session":        map[string]interface{}{"status": status},
		}
		if deleted {
			got["deletedAt"] = "2026-08-23T00:03:00Z"
		}
		return got
	}

	olderStopped := thread("thread-old", "stopped", "2026-08-23T00:01:00Z", "", false)
	newerReady := thread("thread-new", "ready", "2026-08-23T00:02:00Z", "", false)
	olderReady := thread("thread-live", "ready", "2026-08-23T00:01:00Z", "", false)
	newerArchived := thread("thread-archived", "stopped", "2026-08-23T00:02:00Z", "archived", false)
	newerDeleted := thread("thread-deleted", "stopped", "2026-08-23T00:02:00Z", "", true)

	for _, tc := range []struct {
		name     string
		threads  []interface{}
		wantLive bool
	}{
		{name: "newest live after stale stopped", threads: []interface{}{olderStopped, newerReady}, wantLive: true},
		{name: "snapshot order does not change selection", threads: []interface{}{newerReady, olderStopped}, wantLive: true},
		{name: "archived replacement is ineligible", threads: []interface{}{olderReady, newerArchived}, wantLive: true},
		{name: "deleted replacement is ineligible", threads: []interface{}{olderReady, newerDeleted}, wantLive: true},
		{name: "archived and deleted only are absent", threads: []interface{}{newerArchived, newerDeleted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Provider{}
			p.cacheSnapshot(map[string]interface{}{"threads": tc.threads})

			names, err := p.ListRunning("")
			if err != nil {
				t.Fatalf("ListRunning: %v", err)
			}
			listed := strings.Join(names, ",") == "worker"
			if listed != tc.wantLive {
				t.Fatalf("ListRunning names = %v, want live=%v", names, tc.wantLive)
			}

			obs, err := runtime.ObserveLivenessWithError(p, "worker", nil)
			if err != nil {
				t.Fatalf("ObserveLivenessWithError: %v", err)
			}
			if obs.Running != tc.wantLive || obs.Alive != tc.wantLive {
				t.Fatalf("ObserveLivenessWithError = %+v, want live=%v", obs, tc.wantLive)
			}
			if got := p.IsRunning("worker"); got != tc.wantLive {
				t.Fatalf("IsRunning = %v, want %v", got, tc.wantLive)
			}
			if got := p.ProcessAlive("worker", nil); got != tc.wantLive {
				t.Fatalf("ProcessAlive = %v, want %v", got, tc.wantLive)
			}
		})
	}
}

func TestListRunningIncludesRecentStartsBeforeSnapshotMaterialization(t *testing.T) {
	p := &Provider{recentStarts: map[string]time.Time{
		"worker":       time.Now(),
		"other-worker": time.Now(),
	}}
	p.cacheSnapshot(map[string]interface{}{"threads": []interface{}{}})

	names, err := p.ListRunning("work")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	if strings.Join(names, ",") != "worker" {
		t.Fatalf("ListRunning names = %v, want recent prefix-matching worker", names)
	}
}

func TestListRunningReturnsLiveNamesWithPartialErrorForUnknownStatus(t *testing.T) {
	p := &Provider{}
	p.cacheSnapshot(map[string]interface{}{
		"threads": []interface{}{
			map[string]interface{}{
				"id":             "thread-live",
				"projectId":      "project-1",
				"customMetadata": map[string]interface{}{"gc.sessionName": "live-worker"},
				"session":        map[string]interface{}{"status": "idle"},
			},
			map[string]interface{}{
				"id":             "thread-unknown",
				"projectId":      "project-1",
				"customMetadata": map[string]interface{}{"gc.sessionName": "unknown-worker"},
				"session":        map[string]interface{}{},
			},
		},
	})

	names, err := p.ListRunning("")
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ListRunning error = %v, want runtime unavailable", err)
	}
	if !runtime.IsPartialListError(err) {
		t.Fatalf("ListRunning error = %v, want partial-list classification", err)
	}
	if strings.Join(names, ",") != "live-worker" {
		t.Fatalf("ListRunning names = %v, want live-worker partial result", names)
	}
}

func TestSeamBackedLastActivityPreservesSnapshotUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name  string
		wsURL string
	}{
		{name: "soft transport outage", wsURL: "ws://127.0.0.1:1/ws"},
		{name: "hard snapshot setup error", wsURL: "not-a-websocket-url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, sp := newSeamBackedSnapshotTestProvider(t, tc.wsURL)
			lastActivity, err := sp.GetLastActivity("worker")
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("GetLastActivity error = %v, want runtime unavailable", err)
			}
			if !lastActivity.IsZero() {
				t.Fatalf("GetLastActivity = %v, want zero with unknown result", lastActivity)
			}
		})
	}
}

// clearBridgeMeta is the third eraser of an agent acknowledgement, and the only
// one that can run while the session stays alive: Stop reaches it on the
// isPersistentAgent branch, which deliberately leaves the pane running with the
// same instance_token. The acknowledgement's provenance must therefore go with
// the acknowledgement — left behind, the next drain of that same incarnation
// reads the dead drain's ack as current and declines to remind in silence
// (ga-o6uw0). The cmd/gc eraser census is the other half of this pin; this one
// is what makes the removal observable on the provider that owns the keys.
func TestClearBridgeMetaRemovesTheAcknowledgementProvenance(t *testing.T) {
	t.Setenv("GC_T3BRIDGE_STATE_DIR", t.TempDir())
	const name = "worker"
	keys := []string{
		"GC_DRAIN",
		"GC_DRAIN_ACK",
		"GC_DRAIN_ACK_SOURCE",
		"GC_DRAIN_ACK_REQUESTER_INSTANCE_TOKEN",
		"drained",
	}
	for _, key := range keys {
		if err := writeMetaValue(name, key, "1"); err != nil {
			t.Fatalf("writeMetaValue %s: %v", key, err)
		}
	}

	(&Provider{}).clearBridgeMeta(name)

	for _, key := range keys {
		got, err := readMetaValue(name, key)
		if err != nil {
			t.Fatalf("readMetaValue %s: %v", key, err)
		}
		if got != "" {
			t.Errorf("%s = %q after clearBridgeMeta, want cleared with the acknowledgement it belongs to", key, got)
		}
	}
}

// T3 runs every session with full access. A start whose command carries a
// restriction is refused, and no thread is created for it. Any other goes on.
func TestStartRefusesARestrictionT3CannotCarry(t *testing.T) {
	for _, tt := range []struct{ provider, command, restriction, refused string }{
		{provider: "codex", command: "codex --ask-for-approval never --sandbox read-only", refused: "--sandbox read-only"},
		{provider: "codex", command: "aimux run codex -- -s workspace-write", refused: "-s workspace-write"},
		{provider: "claude", command: "claude --permission-mode plan --effort max", refused: "--permission-mode plan"},
		{provider: "claude", command: "claude --effort max", restriction: `permission_mode = "ask" (providers.p)`, refused: `permission_mode = "ask"`},
		{provider: "codex", command: "codex --dangerously-bypass-approvals-and-sandbox"},
		{provider: "codex", command: "timeout -s KILL 3600 codex --ask-for-approval never"},
		{provider: "claude", command: "claude"},
	} {
		t.Run(tt.command, func(t *testing.T) {
			server := newStatefulT3BridgeTestServer(t)
			defer server.Close()
			t.Setenv("T3_BEARER_TOKEN", "test-bearer")
			t.Setenv("T3_WS_URL", server.wsURL())
			p := &Provider{watchers: make(map[string]context.CancelFunc), recentStarts: make(map[string]time.Time)}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			err := p.Start(ctx, "scout", runtime.Config{
				WorkDir: t.TempDir(), Command: tt.command, PermissionRestriction: tt.restriction, PromptSuffix: "read this issue",
				Env: map[string]string{"GC_CITY_PATH": t.TempDir(), "GC_ALIAS": "scout", "GC_TEMPLATE": "scout", "GC_PROVIDER": tt.provider, "GC_MODEL": "gpt-5.4"},
			})
			created := len(server.commandPayloads("thread.create"))
			if tt.refused != "" && (err == nil || !strings.Contains(err.Error(), tt.refused) || created != 0) {
				t.Errorf("Start = %v with %d threads created, want it refused over %s", err, created, tt.refused)
			}
			if tt.refused == "" && (err != nil || created != 1) {
				t.Errorf("Start = %v with %d threads created, want one", err, created)
			}
		})
	}
}

// A T3 thread carries bd's personal-remote opt-out as its session does, on both
// the doltlite and the server return paths; a session without it gets none.
func TestBuildThreadEnv_ForwardsPersonalRemotesOptOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"pinned on", map[string]string{"GC_AGENT": "a", "BD_NO_PERSONAL_REMOTES": "1"}, "1"},
		{"config opt-back-in", map[string]string{"GC_AGENT": "a", "BD_NO_PERSONAL_REMOTES": "0"}, "0"},
		{"doltlite path", map[string]string{"GC_AGENT": "a", "GC_BEADS_BACKEND": "doltlite", "BD_NO_PERSONAL_REMOTES": "1"}, "1"},
		{"absent", map[string]string{"GC_AGENT": "a"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := buildThreadEnv(tc.env)["BD_NO_PERSONAL_REMOTES"]
			if tc.want == "" {
				if ok {
					t.Fatalf("thread env BD_NO_PERSONAL_REMOTES = %q, want it absent", got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("thread env BD_NO_PERSONAL_REMOTES = %q, want %q", got, tc.want)
			}
		})
	}
}
