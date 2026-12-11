package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/platform/localsocket"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// shortTempDir returns a temp directory short enough for Unix socket paths
// (macOS limit is 104 bytes). t.TempDir() paths often exceed this.
func shortTempDir(t *testing.T) string {
	t.Helper()
	return testutil.ShortTempDir(t, "gc-t-")
}

// newTestProvider creates an ACP provider with an isolated temp directory.
func newTestProvider(t *testing.T) *Provider {
	t.Helper()
	dir := filepath.Join(shortTempDir(t), "acp")
	return NewProviderWithDir(dir, Config{
		HandshakeTimeout:  5 * time.Second,
		NudgeBusyTimeout:  2 * time.Second,
		OutputBufferLines: 100,
	})
}

var testCounter atomic.Int64

func testName() string {
	return fmt.Sprintf("gc-acp-test-%d", testCounter.Add(1))
}

// fakeACPCommand returns a shell command that runs a minimal ACP server
// implemented as a Go test binary using the testdata/fakeacp program.
// For unit tests, we use a simple shell script instead.
func fakeACPShellCommand() string {
	// This script implements a minimal ACP server in shell:
	// Reads JSON-RPC from stdin, responds to initialize and session/new,
	// echoes session/prompt text as session/update notifications.
	return `exec python3 -u -c '
import sys, json

def respond(id, result):
    msg = {"jsonrpc": "2.0", "id": id, "result": result}
    print(json.dumps(msg), flush=True)

def notify(method, params):
    msg = {"jsonrpc": "2.0", "method": method, "params": params}
    print(json.dumps(msg), flush=True)

session_id = "test-session-1"

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except:
        continue
    method = msg.get("method", "")
    msg_id = msg.get("id")

    if method == "initialize":
        respond(msg_id, {"serverInfo": {"name": "fakeacp", "version": "1.0"}})
    elif method == "initialized":
        pass  # notification, no response
    elif method == "session/new":
        respond(msg_id, {"sessionId": session_id})
    elif method == "session/prompt":
        params = msg.get("params", {})
        blocks = params.get("prompt", [])
        text = ""
        for b in blocks:
            text += b.get("text", "")
        # Send update notification with echoed text
        notify("session/update", {
            "sessionId": session_id,
            "update": {
                "sessionUpdate": "agent_message_chunk",
                "content": {"type": "text", "text": "echo: " + text}
            }
        })
        # Send prompt response
        respond(msg_id, {})
'`
}

func TestStart_HandshakeSuccess(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	if !p.IsRunning(name) {
		t.Error("IsRunning = false after Start, want true")
	}
}

func TestStart_EmptyEnvOverrideIsAbsentFromAgent(t *testing.T) {
	t.Setenv("BEADS_DB", "ambient-database")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "ambient.example")
	marker := filepath.Join(t.TempDir(), "env.txt")
	command := `env | sort > "$GC_ENV_MARKER"; ` + fakeACPShellCommand()
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: command,
		WorkDir: t.TempDir(),
		Env: map[string]string{
			"BEADS_DB":               "",
			"BEADS_DOLT_SERVER_HOST": "",
			"BEADS_DIR":              "/selected/.beads",
			"GC_ENV_MARKER":          marker,
		},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.Contains(got, "BEADS_DB=") || strings.Contains(got, "BEADS_DOLT_SERVER_HOST=") {
		t.Fatalf("withheld variables reached agent: %q", got)
	}
	if !strings.Contains(got, "BEADS_DIR=/selected/.beads\n") {
		t.Fatalf("explicit environment did not reach agent: %q", got)
	}
}

// The control-socket marker is provider-authoritative: FindRuntimesBySessionID
// decides tracking from it, so a caller must not be able to set it (pointing
// at a live listener to look tracked) or withhold it with the empty spelling
// that withholds inherited variables.
func TestStart_ControlSocketMarkerOutranksEnvOverride(t *testing.T) {
	for _, tt := range []struct {
		name     string
		override string
	}{
		{name: "forged value", override: "/tmp/gc-forged-marker.sock"},
		{name: "withheld", override: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "env.txt")
			command := `env | sort > "$GC_ENV_MARKER"; ` + fakeACPShellCommand()
			p := newTestProvider(t)
			name := testName()
			if err := p.Start(context.Background(), name, runtime.Config{
				Command: command,
				WorkDir: t.TempDir(),
				Env: map[string]string{
					controlSocketEnv: tt.override,
					"GC_ENV_MARKER":  marker,
				},
			}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { _ = p.Stop(name) })

			data, err := os.ReadFile(marker)
			if err != nil {
				t.Fatal(err)
			}
			got := string(data)
			want := controlSocketEnv + "=" + p.controlSocketMarker(name) + "\n"
			if !strings.Contains(got, want) {
				t.Fatalf("agent environment lacks the provider marker %q: %q", want, got)
			}
			if tt.override != "" && strings.Contains(got, tt.override) {
				t.Fatalf("caller override %q reached agent: %q", tt.override, got)
			}
		})
	}
}

func TestStart_StagesKiroPackOverlayBeforeLaunch(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	workDir := t.TempDir()
	packOverlay := t.TempDir()
	agentConfig := filepath.Join(packOverlay, "per-provider", "kiro", ".kiro", "agents", "gascity.json")
	if err := os.MkdirAll(filepath.Dir(agentConfig), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(agentConfig), err)
	}
	if err := os.WriteFile(agentConfig, []byte(`{"name":"gascity"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", agentConfig, err)
	}
	fallbackInstructions := filepath.Join(packOverlay, "per-provider", "kiro", "AGENTS.md")
	if err := os.WriteFile(fallbackInstructions, []byte("fallback instructions"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", fallbackInstructions, err)
	}
	projectInstructions := filepath.Join(workDir, "AGENTS.md")
	if err := os.WriteFile(projectInstructions, []byte("project instructions"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", projectInstructions, err)
	}

	command := "test -f .kiro/agents/gascity.json && grep -q 'project instructions' AGENTS.md && " + fakeACPShellCommand()
	err := p.Start(context.Background(), name, runtime.Config{
		Command:         command,
		WorkDir:         workDir,
		ProviderName:    "kiro",
		PackOverlayDirs: []string{packOverlay},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	if _, err := os.Stat(filepath.Join(workDir, ".kiro", "agents", "gascity.json")); err != nil {
		t.Fatalf("expected Kiro ACP agent config to be staged: %v", err)
	}
	data, err := os.ReadFile(projectInstructions)
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if string(data) != "project instructions" {
		t.Fatalf("AGENTS.md = %q, want project instructions preserved", string(data))
	}
}

func TestStart_DuplicateReturnsError(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	err = p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	})
	if err == nil {
		t.Error("second Start should return error for duplicate name")
	}
}

func TestStart_HandshakeTimeout(t *testing.T) {
	p := newTestProvider(t)
	name := testName()

	// Use a command that doesn't speak ACP — just sleeps.
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	err := p.Start(ctx, name, runtime.Config{
		Command: "sleep 300",
		WorkDir: t.TempDir(),
	})
	if err == nil {
		t.Cleanup(func() { _ = p.Stop(name) })
		t.Fatal("Start should fail when handshake times out")
	}
	if !strings.Contains(err.Error(), "handshake") {
		t.Errorf("error should mention handshake, got: %v", err)
	}
}

// TestStart_ExpiredContextErrorNamesStage pins that a start whose context
// had already expired names the ACP start, and that a handshake timeout keeps
// its own handshake prefix.
func TestStart_ExpiredContextErrorNamesStage(t *testing.T) {
	t.Run("expired before start", func(t *testing.T) {
		p := newTestProvider(t)
		name := testName()
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		err := p.Start(ctx, name, runtime.Config{Command: "sleep 300", WorkDir: t.TempDir()})
		if err == nil {
			t.Cleanup(func() { _ = p.Stop(name) })
			t.Fatal("Start with an expired context succeeded")
		}
		if want := fmt.Sprintf("acp start for %q: ", name); !strings.HasPrefix(err.Error(), want) {
			t.Errorf("err = %q, want prefix %q", err.Error(), want)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("errors.Is(%v, context.DeadlineExceeded) = false", err)
		}
	})
	t.Run("handshake timeout", func(t *testing.T) {
		p := newTestProvider(t)
		name := testName()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		err := p.Start(ctx, name, runtime.Config{Command: "sleep 300", WorkDir: t.TempDir()})
		if err == nil {
			t.Cleanup(func() { _ = p.Stop(name) })
			t.Fatal("Start should fail when the handshake times out")
		}
		if want := fmt.Sprintf("acp handshake for %q: ", name); !strings.HasPrefix(err.Error(), want) {
			t.Errorf("err = %q, want prefix %q", err.Error(), want)
		}
	})
}

func TestStart_RequiresCommand(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	err := p.Start(context.Background(), name, runtime.Config{
		WorkDir: t.TempDir(),
	})
	if err == nil {
		t.Cleanup(func() { _ = p.Stop(name) })
		t.Error("Start with empty command should return error")
	}
}

func TestStop_MakesSessionNotRunning(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := p.Stop(name); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if p.IsRunning(name) {
		t.Error("IsRunning = true after Stop, want false")
	}
}

func TestStop_Idempotent(t *testing.T) {
	p := newTestProvider(t)
	if err := p.Stop("never-started"); err != nil {
		t.Errorf("Stop on never-started session: %v", err)
	}
}

func TestNudge_SendsPrompt(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	if err := p.Nudge(name, runtime.TextContent("hello world")); err != nil {
		t.Fatalf("Nudge: %v", err)
	}

	// Wait for the echoed output to appear in the buffer.
	var output string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		output, _ = p.Peek(name, 0)
		if strings.Contains(output, "echo: hello world") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if !strings.Contains(output, "echo: hello world") {
		t.Errorf("Peek output = %q, want to contain %q", output, "echo: hello world")
	}
}

func TestNudge_MissingSession(t *testing.T) {
	p := newTestProvider(t)
	err := p.Nudge("nonexistent", runtime.TextContent("hello"))
	if !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("Nudge missing session error = %v, want ErrSessionNotFound", err)
	}
}

func TestPeek_ReturnsOutput(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	// Send a nudge to generate output.
	_ = p.Nudge(name, runtime.TextContent("test line"))

	deadline := time.Now().Add(3 * time.Second)
	var output string
	for time.Now().Before(deadline) {
		output, _ = p.Peek(name, 10)
		if output != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if output == "" {
		t.Error("Peek returned empty output after nudge")
	}
}

func TestPeek_MissingSession(t *testing.T) {
	p := newTestProvider(t)
	output, err := p.Peek("nonexistent", 10)
	if err != nil {
		t.Fatalf("Peek error: %v", err)
	}
	if output != "" {
		t.Errorf("Peek on missing session = %q, want empty", output)
	}
}

func TestGetLastActivity_UpdatedOnOutput(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	before, _ := p.GetLastActivity(name)

	// Send nudge to trigger output.
	_ = p.Nudge(name, runtime.TextContent("activity test"))

	deadline := time.Now().Add(3 * time.Second)
	var after time.Time
	for time.Now().Before(deadline) {
		after, _ = p.GetLastActivity(name)
		if after.After(before) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if !after.After(before) {
		t.Error("GetLastActivity should increase after nudge")
	}
}

func TestClearScrollback_ClearsBuffer(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	_ = p.Nudge(name, runtime.TextContent("some text"))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		output, _ := p.Peek(name, 0)
		if output != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	_ = p.ClearScrollback(name)
	output, _ := p.Peek(name, 0)
	if output != "" {
		t.Errorf("Peek after ClearScrollback = %q, want empty", output)
	}
}

func TestMeta_RoundTrip(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	if err := p.SetMeta(name, "key1", "val1"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	val, err := p.GetMeta(name, "key1")
	if err != nil {
		t.Fatalf("GetMeta: %v", err)
	}
	if val != "val1" {
		t.Errorf("GetMeta = %q, want %q", val, "val1")
	}

	if err := p.RemoveMeta(name, "key1"); err != nil {
		t.Fatalf("RemoveMeta: %v", err)
	}
	val, err = p.GetMeta(name, "key1")
	if err != nil {
		t.Fatalf("GetMeta after remove: %v", err)
	}
	if val != "" {
		t.Errorf("GetMeta after remove = %q, want empty", val)
	}
}

func TestMetaPath_HashesUntrustedNameAndKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acp")
	p := NewProviderWithDir(dir, Config{})

	path := p.metaPath("../escape", "../key")
	if filepath.Dir(path) != dir {
		t.Fatalf("metaPath escaped provider dir: %q", path)
	}
	if base := filepath.Base(path); strings.Contains(base, "..") || strings.ContainsAny(base, `/\`) {
		t.Fatalf("metaPath base = %q, want hashed file name without path tokens", base)
	}

	if err := p.SetMeta("../escape", "../key", "secret"); err != nil {
		t.Fatalf("SetMeta with untrusted tokens: %v", err)
	}
	got, err := p.GetMeta("../escape", "../key")
	if err != nil {
		t.Fatalf("GetMeta with untrusted tokens: %v", err)
	}
	if got != "secret" {
		t.Fatalf("GetMeta = %q, want secret", got)
	}
	if err := p.RemoveMeta("../escape", "../key"); err != nil {
		t.Fatalf("RemoveMeta with untrusted tokens: %v", err)
	}
}

func TestStartStagesSingleFileCopyIntoWorkDirRoot(t *testing.T) {
	workDir := t.TempDir()
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "seed.txt")
	if err := os.WriteFile(src, []byte("seed data"), 0o644); err != nil {
		t.Fatalf("write src: %v", err)
	}

	p := newTestProvider(t)
	name := testName()
	err := p.Start(context.Background(), name, runtime.Config{
		Command:   fakeACPShellCommand(),
		WorkDir:   workDir,
		CopyFiles: []runtime.CopyEntry{{Src: src}},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	data, err := os.ReadFile(filepath.Join(workDir, "seed.txt"))
	if err != nil {
		t.Fatalf("read staged file: %v", err)
	}
	if string(data) != "seed data" {
		t.Fatalf("staged file = %q, want %q", string(data), "seed data")
	}
}

func TestStartFailsWhenCopyFileCannotBeStaged(t *testing.T) {
	workDir := t.TempDir()
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "seed.txt")
	if err := os.WriteFile(src, []byte("seed data"), 0o644); err != nil {
		t.Fatalf("write src: %v", err)
	}
	blocker := filepath.Join(workDir, "blocked")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	p := newTestProvider(t)
	name := testName()
	err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: workDir,
		CopyFiles: []runtime.CopyEntry{{
			Src:    src,
			RelDst: filepath.Join("blocked", "seed.txt"),
		}},
	})
	if err == nil {
		t.Fatal("Start should fail when staging a copy file fails")
	}
}

func TestAttach_ReturnsError(t *testing.T) {
	p := newTestProvider(t)
	if err := p.Attach("any"); err == nil {
		t.Error("Attach should return error for ACP provider")
	}
}

func TestIsAttached_AlwaysFalse(t *testing.T) {
	p := newTestProvider(t)
	if p.IsAttached("any") {
		t.Error("IsAttached should always be false for ACP provider")
	}
}

func TestProcessAlive_EmptyNamesReturnsTrue(t *testing.T) {
	p := newTestProvider(t)
	if !p.ProcessAlive("any", nil) {
		t.Error("ProcessAlive with nil names should return true")
	}
}

func TestBusyState_SetAndCleared(t *testing.T) {
	// Test the sessionConn busy tracking directly.
	sc := &sessionConn{
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	if sc.isBusy() {
		t.Error("should not be busy initially")
	}

	sc.setActivePrompt(42)
	if !sc.isBusy() {
		t.Error("should be busy after setActivePrompt")
	}

	// Simulate receiving a response that matches the active prompt.
	sc.abandonPrompt(42, errors.New("test abandon"))

	if sc.isBusy() {
		t.Error("should not be busy after clearing activePromptID")
	}
}

func TestWaitIdleUnblocksPromptlyWhenBusyStateClears(t *testing.T) {
	sc := &sessionConn{
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}
	sc.setActivePrompt(42)

	done := make(chan bool, 1)
	go func() {
		done <- sc.waitIdle(2 * time.Second)
	}()

	time.Sleep(20 * time.Millisecond)
	sc.abandonPrompt(42, errors.New("test abandon"))

	select {
	case ok := <-done:
		if !ok {
			t.Fatal("waitIdle returned false, want true after busy state clears")
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("waitIdle did not unblock promptly after busy state cleared")
	}
}

func TestOutputBuffer_CircularEviction(t *testing.T) {
	sc := &sessionConn{
		outputBufMax: 5,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	// Add 8 lines — should keep only the last 5.
	sc.mu.Lock()
	for i := 0; i < 8; i++ {
		sc.appendLine(fmt.Sprintf("line-%d", i))
	}
	sc.mu.Unlock()

	output := sc.peekLines(0)
	lines := strings.Split(output, "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 lines, got %d: %v", len(lines), lines)
	}
	if lines[0] != "line-3" {
		t.Errorf("first line = %q, want %q", lines[0], "line-3")
	}
	if lines[4] != "line-7" {
		t.Errorf("last line = %q, want %q", lines[4], "line-7")
	}
}

func TestOutputBuffer_PeekNLines(t *testing.T) {
	sc := &sessionConn{
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	sc.mu.Lock()
	for i := 0; i < 10; i++ {
		sc.appendLine(fmt.Sprintf("line-%d", i))
	}
	sc.mu.Unlock()

	output := sc.peekLines(3)
	lines := strings.Split(output, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	if lines[0] != "line-7" {
		t.Errorf("first peeked line = %q, want %q", lines[0], "line-7")
	}
}

func TestDispatch_RoutesUpdateNotification(t *testing.T) {
	sc := &sessionConn{
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	contentJSON, _ := json.Marshal(ContentBlock{Type: "text", Text: "hello"})
	params, _ := json.Marshal(SessionUpdateParams{
		SessionID: "s1",
		Update: SessionUpdateContent{
			Type:    "agent_message_chunk",
			Content: contentJSON,
		},
	})
	sc.dispatch(JSONRPCMessage{
		JSONRPC: "2.0",
		Method:  "session/update",
		Params:  params,
	})

	output := sc.peekLines(0)
	if output != "hello" {
		t.Errorf("output = %q, want %q", output, "hello")
	}

	if sc.getLastActivity().IsZero() {
		t.Error("lastActivity should be set after update")
	}
}

func TestHandleUpdate_Variants(t *testing.T) {
	tests := []struct {
		name       string
		update     map[string]any
		wantOutput string
		wantActive bool
	}{
		{
			name: "agent_message_chunk with text",
			update: map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "hello"},
			},
			wantOutput: "hello",
			wantActive: true,
		},
		{
			name: "tool_call with title",
			update: map[string]any{
				"sessionUpdate": "tool_call",
				"title":         "Read",
			},
			wantOutput: "[tool: Read]",
			wantActive: true,
		},
		{
			name: "agent_message_chunk with multiline text",
			update: map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "line1\nline2\nline3"},
			},
			wantOutput: "line1\nline2\nline3",
			wantActive: true,
		},
		{
			name: "tool_call_update with title and content",
			update: map[string]any{
				"sessionUpdate": "tool_call_update",
				"title":         "Bash",
				"content": []map[string]any{{
					"type":    "content",
					"content": map[string]any{"type": "text", "text": "output"},
				}},
			},
			wantOutput: "[tool: Bash]\noutput",
			wantActive: true,
		},
		{
			name: "tool_call content without title",
			update: map[string]any{
				"sessionUpdate": "tool_call",
				"content": []map[string]any{{
					"type":    "content",
					"content": map[string]any{"type": "text", "text": "first\nsecond"},
				}},
			},
			wantOutput: "first\nsecond",
			wantActive: true,
		},
		{
			name: "unknown variant still updates lastActivity",
			update: map[string]any{
				"sessionUpdate": "usage_update",
			},
			wantOutput: "",
			wantActive: true,
		},
		{
			name: "agent_thought_chunk",
			update: map[string]any{
				"sessionUpdate": "agent_thought_chunk",
				"content":       map[string]any{"type": "text", "text": "thinking..."},
			},
			wantOutput: "thinking...",
			wantActive: true,
		},
		{
			name: "non-text content block ignored",
			update: map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "image", "data": "base64..."},
			},
			wantOutput: "",
			wantActive: true,
		},
		{
			name: "null content on chunk type",
			update: map[string]any{
				"sessionUpdate": "agent_message_chunk",
			},
			wantOutput: "",
			wantActive: true,
		},
		{
			name: "user_message_chunk with text",
			update: map[string]any{
				"sessionUpdate": "user_message_chunk",
				"content":       map[string]any{"type": "text", "text": "user input"},
			},
			wantOutput: "user input",
			wantActive: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := &sessionConn{outputBufMax: 100}
			params, _ := json.Marshal(map[string]any{
				"sessionId": "s1",
				"update":    tt.update,
			})
			sc.dispatch(JSONRPCMessage{
				JSONRPC: "2.0",
				Method:  "session/update",
				Params:  params,
			})

			output := sc.peekLines(0)
			if output != tt.wantOutput {
				t.Errorf("output = %q, want %q", output, tt.wantOutput)
			}
			if tt.wantActive && sc.getLastActivity().IsZero() {
				t.Error("lastActivity should be set")
			}
		})
	}
}

func TestHandleUpdate_LegacyContentFallback(t *testing.T) {
	sc := &sessionConn{outputBufMax: 100}
	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1",
		"content": []map[string]any{{
			"type": "text",
			"text": "legacy line1\nlegacy line2",
		}},
	})
	sc.dispatch(JSONRPCMessage{
		JSONRPC: "2.0",
		Method:  "session/update",
		Params:  params,
	})

	output := sc.peekLines(0)
	if output != "legacy line1\nlegacy line2" {
		t.Errorf("output = %q, want %q", output, "legacy line1\nlegacy line2")
	}
	if sc.getLastActivity().IsZero() {
		t.Error("lastActivity should be set")
	}
}

func TestDispatch_RoutesResponseToWaiter(t *testing.T) {
	sc := &sessionConn{
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	ch := make(chan JSONRPCMessage, 1)
	id := int64(7)
	sc.mu.Lock()
	sc.pending[id] = ch
	sc.mu.Unlock()

	result, _ := json.Marshal(map[string]string{"ok": "true"})
	sc.dispatch(JSONRPCMessage{
		JSONRPC: "2.0",
		ID:      &id,
		Result:  result,
	})

	select {
	case resp := <-ch:
		if resp.ID == nil || *resp.ID != 7 {
			t.Errorf("response ID = %v, want 7", resp.ID)
		}
	default:
		t.Error("expected response on channel")
	}
}

func TestDispatch_ClearsActivePromptOnResponse(t *testing.T) {
	sc := &sessionConn{
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	ch := make(chan JSONRPCMessage, 1)
	id := int64(42)
	sc.mu.Lock()
	sc.pending[id] = ch
	sc.activePromptID = id
	sc.mu.Unlock()

	sc.dispatch(JSONRPCMessage{
		JSONRPC: "2.0",
		ID:      &id,
		Result:  json.RawMessage(`{}`),
	})

	if sc.isBusy() {
		t.Error("should not be busy after prompt response")
	}
}

func TestListRunning_FindsSessions(t *testing.T) {
	p := newTestProvider(t)
	name := testName()
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	names, err := p.ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	found := false
	for _, n := range names {
		if n == name {
			found = true
		}
	}
	if !found {
		t.Errorf("ListRunning should include %q, got %v", name, names)
	}
}

func TestStartLongSocketPathUsesShortSocketName(t *testing.T) {
	root := shortTempDir(t)
	const name = "control-dispatcher"
	// Unix socket sun_path is 104 bytes on macOS / 108 on Linux. Use the
	// macOS limit so the constructed path binds on either platform.
	const sockPathLimit = 104
	// Step by a single byte per iteration: the valid window (legacy too
	// long, short fits) is only a few bytes wide, so a 10-byte step (as the
	// original "deep-path-" repeater used) can skip past it entirely
	// depending on len(root) — root length varies because os.MkdirTemp's
	// random suffix is a uint32 stringified to a variable number of digits.
	longDir := ""
	for i := 1; i <= 128; i++ {
		candidate := filepath.Join(root, strings.Repeat("x", i), "acp")
		p := NewProviderWithDir(candidate, Config{
			HandshakeTimeout:  5 * time.Second,
			NudgeBusyTimeout:  2 * time.Second,
			OutputBufferLines: 100,
		})
		if len(p.legacySockPath(name)) > sockPathLimit && len(p.sockPath(name)) < sockPathLimit {
			longDir = candidate
			break
		}
	}
	if longDir == "" {
		t.Skipf("cannot construct path where legacy socket exceeds %d bytes but short socket fits; len(root)=%d (likely TMPDIR=%q too long)", sockPathLimit, len(root), os.TempDir())
	}
	if err := os.MkdirAll(longDir, 0o755); err != nil {
		t.Fatalf("mkdir longDir: %v", err)
	}

	p := NewProviderWithDir(longDir, Config{
		HandshakeTimeout:  5 * time.Second,
		NudgeBusyTimeout:  2 * time.Second,
		OutputBufferLines: 100,
	})
	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })

	if _, err := os.Stat(p.sockPath(name)); err != nil {
		t.Fatalf("short socket path missing: %v", err)
	}
	if got, want := filepath.Base(p.sockPath(name)), name+".sock"; got == want {
		t.Fatalf("socket filename = %q, want shortened hashed filename", got)
	}
	if len(p.sockPath(name)) >= len(p.legacySockPath(name)) {
		t.Fatalf("short socket path = %q, legacy = %q; want shorter path", p.sockPath(name), p.legacySockPath(name))
	}
}

func TestStartVeryLongSocketDirFallsBackToPrivateShortDir(t *testing.T) {
	root := shortTempDir(t)

	longDir := filepath.Join(root, strings.Repeat("p", 120), "runtime", "gc", "acp", "hash")
	if err := os.MkdirAll(longDir, 0o755); err != nil {
		t.Fatalf("mkdir longDir: %v", err)
	}

	p := NewProviderWithDir(longDir, Config{
		HandshakeTimeout:  5 * time.Second,
		NudgeBusyTimeout:  2 * time.Second,
		OutputBufferLines: 100,
	})
	t.Cleanup(func() { _ = os.RemoveAll(p.fallbackDir()) })
	name := "dog-gc-112"
	localShort := filepath.Join(longDir, p.sockKey(name)+".sock")
	if len(localShort) <= localsocket.PathLimit {
		t.Fatalf("test setup failed: %q does not exceed socket path limit", localShort)
	}
	if got, want := filepath.Dir(p.sockPath(name)), p.fallbackDir(); got != want {
		t.Fatalf("sockPath(%q) dir = %q, want fallback %q", name, got, want)
	}
	if !strings.HasPrefix(p.fallbackDir(), fallbackSocketRoot()+string(filepath.Separator)) {
		t.Fatalf("fallbackDir() = %q, want under %q", p.fallbackDir(), fallbackSocketRoot())
	}
	if len(p.sockPath(name)) > localsocket.PathLimit {
		t.Fatalf("sockPath(%q) = %q exceeds limit %d", name, p.sockPath(name), localsocket.PathLimit)
	}

	if err := p.Start(context.Background(), name, runtime.Config{
		Command: fakeACPShellCommand(),
		WorkDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop(name) })
	if goruntime.GOOS != "windows" {
		for _, dir := range []string{fallbackSocketRoot(), p.fallbackDir()} {
			info, err := os.Lstat(dir)
			if err != nil {
				t.Fatalf("Lstat(%q): %v", dir, err)
			}
			if got := info.Mode().Perm(); got != 0o700 {
				t.Fatalf("%q mode = %04o, want 0700", dir, got)
			}
		}
	}

	p2 := NewProviderWithDir(longDir, Config{
		HandshakeTimeout:  5 * time.Second,
		NudgeBusyTimeout:  2 * time.Second,
		OutputBufferLines: 100,
	})
	if !p2.socketAlive(name) {
		t.Fatalf("fallback socket for %q should be visible cross-process", name)
	}
	got, err := p2.ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	if len(got) != 1 || got[0] != name {
		t.Fatalf("ListRunning = %#v, want [%q]", got, name)
	}
}

func TestEnsureSocketDirRejectsSymlinkedFallbackRoot(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	base := shortTempDir(t)
	p := NewProviderWithDir(filepath.Join(base, "acp"), Config{})
	target := filepath.Join(base, "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}
	root := filepath.Join(base, "root")
	if err := os.Symlink(target, root); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := p.ensureSocketDir(filepath.Join(root, "leaf")); err == nil {
		t.Fatal("ensureSocketDir accepted a fallback whose root is a symlink")
	}
	if _, err := os.Stat(filepath.Join(target, "leaf")); !os.IsNotExist(err) {
		t.Fatalf("ensureSocketDir created a leaf through the symlink (stat err = %v)", err)
	}
}

func TestSendKeysAndRunLive_NoOp(t *testing.T) {
	p := newTestProvider(t)
	if err := p.SendKeys("any", "Enter"); err != nil {
		t.Errorf("SendKeys: %v", err)
	}
	if err := p.RunLive("any", runtime.Config{}); err != nil {
		t.Errorf("RunLive: %v", err)
	}
}

func TestStopBySocket_ReturnsErrorWhenSocketRejectsStop(t *testing.T) {
	p := newTestProvider(t)
	name := testName()

	if err := os.WriteFile(p.sockNamePath(name), []byte(name), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	lis, err := net.Listen("unix", p.sockPath(name))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })

	gotCommand := make(chan string, 1)
	go func() {
		conn, acceptErr := lis.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close() //nolint:errcheck

		line, readErr := bufio.NewReader(conn).ReadString('\n')
		if readErr == nil {
			gotCommand <- strings.TrimSpace(line)
		}
		_, _ = conn.Write([]byte("nope\n"))
	}()

	err = p.stopBySocket(name)
	if err == nil {
		t.Fatal("stopBySocket succeeded, want error")
	}
	if !strings.Contains(err.Error(), "unexpected response") {
		t.Fatalf("stopBySocket error = %v, want unexpected response", err)
	}
	if got := <-gotCommand; got != "stop" {
		t.Fatalf("socket command = %q, want stop", got)
	}
	if _, statErr := os.Stat(p.sockPath(name)); statErr != nil {
		t.Fatalf("socket path err = %v, want socket preserved after failed stop", statErr)
	}
	if _, statErr := os.Stat(p.sockNamePath(name)); statErr != nil {
		t.Fatalf("socket name path err = %v, want socket name preserved after failed stop", statErr)
	}
}

func TestStopBySocket_FallsBackToLegacySocketWhenCanonicalRejectsStop(t *testing.T) {
	p := newTestProvider(t)
	name := testName()

	canonical, err := net.Listen("unix", p.sockPath(name))
	if err != nil {
		t.Fatalf("Listen canonical: %v", err)
	}
	t.Cleanup(func() { _ = canonical.Close() })

	legacy, err := net.Listen("unix", p.legacySockPath(name))
	if err != nil {
		t.Fatalf("Listen legacy: %v", err)
	}
	t.Cleanup(func() { _ = legacy.Close() })

	go func() {
		conn, acceptErr := canonical.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close() //nolint:errcheck

		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = conn.Write([]byte("nope\n"))
	}()

	gotLegacy := make(chan string, 1)
	go func() {
		conn, acceptErr := legacy.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close() //nolint:errcheck

		line, readErr := bufio.NewReader(conn).ReadString('\n')
		if readErr == nil {
			gotLegacy <- strings.TrimSpace(line)
		}
		_, _ = conn.Write([]byte("ok\n"))
	}()

	if err := p.stopBySocket(name); err != nil {
		t.Fatalf("stopBySocket error = %v, want legacy fallback success", err)
	}
	if got := <-gotLegacy; got != "stop" {
		t.Fatalf("legacy socket command = %q, want stop", got)
	}
}

func TestStop_PreservesMetadataWhenSocketRejectsStop(t *testing.T) {
	p := newTestProvider(t)
	name := testName()

	if err := p.SetMeta(name, "key1", "val1"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	if err := os.WriteFile(p.sockNamePath(name), []byte(name), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	lis, err := net.Listen("unix", p.sockPath(name))
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })

	go func() {
		conn, acceptErr := lis.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close() //nolint:errcheck

		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = conn.Write([]byte("nope\n"))
	}()

	err = p.Stop(name)
	if err == nil {
		t.Fatal("Stop succeeded, want error")
	}
	if !strings.Contains(err.Error(), "unexpected response") {
		t.Fatalf("Stop error = %v, want unexpected response", err)
	}

	val, err := p.GetMeta(name, "key1")
	if err != nil {
		t.Fatalf("GetMeta after failed stop: %v", err)
	}
	if val != "val1" {
		t.Fatalf("GetMeta after failed stop = %q, want val1", val)
	}
}

func TestHandshakeTimeout_RespectsConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acp")
	p := NewProviderWithDir(dir, Config{
		HandshakeTimeout: 500 * time.Millisecond, // short timeout
	})
	name := testName()

	// Use a long parent context — the handshake timeout should still apply.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := time.Now()
	err := p.Start(ctx, name, runtime.Config{
		Command: "sleep 300", // doesn't speak ACP
		WorkDir: t.TempDir(),
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Cleanup(func() { _ = p.Stop(name) })
		t.Fatal("Start should fail when handshake times out")
	}

	// Should fail in ~500ms, not 30s.
	if elapsed > 3*time.Second {
		t.Errorf("handshake took %v, expected ~500ms (handshake_timeout should apply)", elapsed)
	}
}

func TestReadLoopDeath_ClearsBusyState(t *testing.T) {
	sc := &sessionConn{
		done:         make(chan struct{}),
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	// Set up busy state with a pending response.
	ch := make(chan JSONRPCMessage, 1)
	sc.mu.Lock()
	sc.activePromptID = 42
	sc.pending[42] = ch
	sc.mu.Unlock()

	if !sc.isBusy() {
		t.Fatal("should be busy before drainPending")
	}

	// Simulate readLoop exit (calls drainPending).
	sc.drainPending(nil)

	if sc.isBusy() {
		t.Error("should not be busy after drainPending")
	}

	// The pending channel should be closed.
	_, ok := <-ch
	if ok {
		t.Error("pending channel should be closed after drainPending")
	}
}

func TestDrainPending_Idempotent(t *testing.T) {
	sc := &sessionConn{
		done:         make(chan struct{}),
		outputBufMax: 100,
		pending:      make(map[int64]chan JSONRPCMessage),
	}

	ch := make(chan JSONRPCMessage, 1)
	sc.mu.Lock()
	sc.pending[1] = ch
	sc.mu.Unlock()

	// Call twice — should not panic on double-close.
	sc.drainPending(nil)
	sc.drainPending(nil) // second call should be a no-op

	if sc.isBusy() {
		t.Error("should not be busy after double drain")
	}
}

func TestStderrCaptured_InHandshakeError(t *testing.T) {
	p := newTestProvider(t)
	name := testName()

	// Use a command that writes to stderr then exits.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := p.Start(ctx, name, runtime.Config{
		Command: "echo 'fatal: bad config' >&2; sleep 300",
		WorkDir: t.TempDir(),
	})
	if err == nil {
		t.Cleanup(func() { _ = p.Stop(name) })
		t.Fatal("Start should fail on handshake timeout")
	}

	if !strings.Contains(err.Error(), "fatal: bad config") {
		t.Errorf("error should contain stderr output, got: %v", err)
	}
}

// closedPipeStdin models a stdin pipe whose agent end has exited: the first
// Write signals that the recovery path is about to run, then returns
// io.ErrClosedPipe. Subsequent writes are idempotent.
type closedPipeStdin struct {
	writeCalled chan struct{}
	once        sync.Once
}

func (c *closedPipeStdin) Write(_ []byte) (int, error) {
	c.once.Do(func() { close(c.writeCalled) })
	return 0, io.ErrClosedPipe
}

func (*closedPipeStdin) Close() error { return nil }

// erroringStdin returns a fixed error on every Write — used to model a
// non-lifecycle failure (e.g. the equivalent of a marshal error) that must
// bypass the sc.done drain path.
type erroringStdin struct{ err error }

func (e *erroringStdin) Write(_ []byte) (int, error) { return 0, e.err }
func (*erroringStdin) Close() error                  { return nil }

// TestNudge_ReturnsNilWhenAgentExitsDuringSend pins the recovery branch in
// Provider.Nudge: when sendRequest fails with a pipe-write error and the
// monitor goroutine closes sc.done shortly after, Nudge honors its
// best-effort nil contract instead of surfacing a spurious error. This is
// independent of fakeacp's SIGINT handling, so a future refactor of either
// cannot silently undo the fix.
func TestNudge_ReturnsNilWhenAgentExitsDuringSend(t *testing.T) {
	p := NewProviderWithDir(shortTempDir(t), Config{NudgeBusyTimeout: 2 * time.Second})
	name := testName()

	stdin := &closedPipeStdin{writeCalled: make(chan struct{})}
	sc := newSessionConn(nil, stdin, nil, 100, nil)
	sc.sessionID = "session-1"

	p.mu.Lock()
	p.conns[name] = sc
	p.mu.Unlock()

	// Mimic the monitor goroutine converging lifecycle state after the
	// child exits: close sc.done as soon as the failing write is observed.
	go func() {
		<-stdin.writeCalled
		close(sc.done)
	}()

	done := make(chan error, 1)
	go func() {
		done <- p.Nudge(name, []runtime.ContentBlock{{Type: "text", Text: "hi"}})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected nil error when agent exits during send, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Nudge did not return within 3s — recovery select likely timed out")
	}
}

// TestNudge_NonPipeErrorSurfacesImmediately verifies that sendRequest
// failures unrelated to the agent lifecycle (modeled here by a writer
// returning a non-pipe error) do NOT stall on sc.done and instead surface
// immediately — the pipe-origin gate is doing its job.
func TestNudge_NonPipeErrorSurfacesImmediately(t *testing.T) {
	p := NewProviderWithDir(shortTempDir(t), Config{NudgeBusyTimeout: 2 * time.Second})
	name := testName()

	stubErr := errors.New("disk quota exceeded")
	sc := newSessionConn(nil, &erroringStdin{err: stubErr}, nil, 100, nil)
	sc.sessionID = "session-1"

	p.mu.Lock()
	p.conns[name] = sc
	p.mu.Unlock()

	// sc.done is intentionally left open: if the new branch mis-routes
	// non-pipe errors through the select, the call will hang until
	// the configured stop grace and the test will fail.
	done := make(chan error, 1)
	go func() {
		done <- p.Nudge(name, []runtime.ContentBlock{{Type: "text", Text: "hi"}})
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected non-pipe error to surface, got nil")
		}
		if !errors.Is(err, stubErr) {
			t.Fatalf("expected wrapped %v, got %v", stubErr, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Nudge stalled on non-pipe error — origin gate should have bypassed sc.done wait")
	}
}

// LL6, I24: acp is already fresh-only. A held name returns ErrSessionExists
// with FreshOnly set, and the holder is neither replaced nor stopped. Kills a
// recycle of a held name inside Start.
func TestAcpSubprocessAlreadyFreshOnly(t *testing.T) {
	p := NewProviderWithDir(shortTempDir(t), Config{})
	holder := &sessionConn{done: make(chan struct{})}
	p.conns["held"] = holder

	err := p.Start(context.Background(), "held", runtime.Config{Command: "true", FreshOnly: true})
	if !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("Start = %v, want runtime.ErrSessionExists", err)
	}
	if p.conns["held"] != holder || !holder.alive() {
		t.Fatal("Start replaced or stopped the runtime holding the name")
	}
}
