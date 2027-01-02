package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/platform/localsocket"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gastownhall/gascity/internal/workspacesvc"
)

type closerSpy struct {
	closed bool
}

func (c *closerSpy) Close() error {
	c.closed = true
	return nil
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type workspaceServiceSentinel struct {
	pgid int
}

func stubSupervisorRunningPreserveSignalReady(t *testing.T, ready bool) {
	t.Helper()
	old := supervisorRunningPreserveSignalReady
	supervisorRunningPreserveSignalReady = func() (int, bool, error) {
		return 4242, ready, nil
	}
	t.Cleanup(func() {
		supervisorRunningPreserveSignalReady = old
	})
}

func stubSupervisorSystemctlUserAvailable(t *testing.T, available bool) {
	t.Helper()
	old := supervisorSystemctlUserAvailable
	supervisorSystemctlUserAvailable = func() bool {
		return available
	}
	t.Cleanup(func() {
		supervisorSystemctlUserAvailable = old
	})
}

func writeSupervisorProcEnv(t *testing.T, procRoot string, pid int, env map[string]string) {
	t.Helper()
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", dir, err)
	}
	var data []byte
	for key, value := range env {
		data = append(data, (key + "=" + value)...)
		data = append(data, 0)
	}
	if err := os.WriteFile(filepath.Join(dir, "environ"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(environ): %v", err)
	}
}

func setSupervisorProcTestHooks(t *testing.T, procRoot string, getpgid func(int) (int, error)) {
	t.Helper()
	oldRoot := supervisorProcRoot
	oldReadDir := supervisorProcReadDir
	oldReadFile := supervisorProcReadFile
	oldGetpgid := supervisorGetpgid
	oldGetpgrp := supervisorGetpgrp
	supervisorProcRoot = procRoot
	supervisorProcReadDir = os.ReadDir
	supervisorProcReadFile = os.ReadFile
	supervisorGetpgid = getpgid
	supervisorGetpgrp = func() int { return 4242 }
	t.Cleanup(func() {
		supervisorProcRoot = oldRoot
		supervisorProcReadDir = oldReadDir
		supervisorProcReadFile = oldReadFile
		supervisorGetpgid = oldGetpgid
		supervisorGetpgrp = oldGetpgrp
	})
}

func startTestSupervisorSocket(t *testing.T, sockPath string, handler func(string) string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(sockPath), err)
	}
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(unix, %q): %v", sockPath, err)
	}
	t.Cleanup(func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	})

	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close() //nolint:errcheck
				buf := make([]byte, 64)
				n, err := conn.Read(buf)
				if err != nil || n == 0 {
					return
				}
				resp := handler(strings.TrimSpace(string(buf[:n])))
				if resp != "" {
					io.WriteString(conn, resp) //nolint:errcheck
				}
			}(conn)
		}
	}()
}

func shortTempDir(t *testing.T, prefix string) string {
	t.Helper()
	return testutil.ShortTempDir(t, prefix)
}

func installFakeSystemctl(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "systemctl.log")
	script := filepath.Join(binDir, "systemctl")
	content := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$*\" >> \"$GC_TEST_SYSTEMCTL_LOG\"\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("WriteFile(%q): %v", script, err)
	}
	t.Setenv("GC_TEST_SYSTEMCTL_LOG", logFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logFile
}

func readCommandLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return string(data)
}

func TestDoSupervisorLogsNoFile(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	code := doSupervisorLogs(50, false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doSupervisorLogs code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "log file not found") {
		t.Fatalf("stderr = %q, want missing log file message", stderr.String())
	}
}

func TestSupervisorAliveFallsBackToDefaultHomeSocket(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		if cmd == "ping" {
			return "4242\n"
		}
		return ""
	})

	gotPath, gotPID := runningSupervisorSocket()
	if !samePath(gotPath, sockPath) {
		t.Fatalf("runningSupervisorSocket path = %q, want %q", gotPath, sockPath)
	}
	if gotPID != 4242 {
		t.Fatalf("runningSupervisorSocket pid = %d, want 4242", gotPID)
	}
	if pid := supervisorAlive(); pid != 4242 {
		t.Fatalf("supervisorAlive() = %d, want 4242", pid)
	}
}

func TestSupervisorAliveIgnoresSharedXDGSocketForIsolatedGCHome(t *testing.T) {
	homeDir := shortTempDir(t, "home-")
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(runtimeDir, "gc", "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		if cmd == "ping" {
			return "4242\n"
		}
		return ""
	})

	gotPath, gotPID := runningSupervisorSocket()
	if gotPath != "" || gotPID != 0 {
		t.Fatalf("runningSupervisorSocket() = (%q, %d), want no shared XDG supervisor for isolated GC_HOME", gotPath, gotPID)
	}
	if pid := supervisorAlive(); pid != 0 {
		t.Fatalf("supervisorAlive() = %d, want 0 when only shared XDG socket exists", pid)
	}
}

func TestReloadSupervisorFallsBackToDefaultHomeSocket(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			return "4242\n"
		case "reload":
			return "ok\n"
		default:
			return ""
		}
	})

	var stdout, stderr bytes.Buffer
	if code := reloadSupervisor(&stdout, &stderr); code != 0 {
		t.Fatalf("reloadSupervisor code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Reconciliation triggered.") {
		t.Fatalf("stdout = %q, want reload confirmation", stdout.String())
	}
}

func TestSupervisorSocketPathForDirShortDirUnchanged(t *testing.T) {
	dir := shortTempDir(t, "gc-supervisor-")

	want := filepath.Join(dir, "supervisor.sock")
	if got := supervisorSocketPathForDir(dir); got != want {
		t.Fatalf("supervisorSocketPathForDir(%q) = %q, want %q", dir, got, want)
	}
}

func TestSupervisorSocketPathForDirLongDirFallsBackToHashedTempPath(t *testing.T) {
	base := shortTempDir(t, "gc-supervisor-long-")

	longDir := filepath.Join(base, "segment")
	for len(filepath.Join(longDir, "supervisor.sock")) <= localsocket.PathLimit {
		longDir = filepath.Join(longDir, "segment")
	}
	otherLongDir := filepath.Join(base, "other-segment")
	for len(filepath.Join(otherLongDir, "supervisor.sock")) <= localsocket.PathLimit {
		otherLongDir = filepath.Join(otherLongDir, "segment")
	}

	got := supervisorSocketPathForDir(longDir)
	if dir := filepath.Dir(got); dir != localsocket.FallbackDir("gascity-supervisor") {
		t.Fatalf("supervisorSocketPathForDir(%q) = %q, want under /tmp/gascity-supervisor", longDir, got)
	}
	if len(got) > localsocket.PathLimit {
		t.Fatalf("fallback socket path length = %d, want <= %d: %s", len(got), localsocket.PathLimit, got)
	}

	if again := supervisorSocketPathForDir(longDir); again != got {
		t.Fatalf("supervisorSocketPathForDir(%q) is not deterministic: %q != %q", longDir, again, got)
	}

	if other := supervisorSocketPathForDir(otherLongDir); other == got {
		t.Fatalf("supervisorSocketPathForDir(%q) and supervisorSocketPathForDir(%q) collided on %q", longDir, otherLongDir, got)
	}
}

func TestRenderSupervisorLaunchdTemplate(t *testing.T) {
	data := &supervisorServiceData{
		GCPath:        "/usr/local/bin/gc",
		LogPath:       "/home/user/.gc/supervisor.log",
		GCHome:        "/home/user/.gc",
		XDGRuntimeDir: "/tmp/gc-run",
		LaunchdLabel:  defaultSupervisorLaunchdLabel,
		Path:          "/usr/local/bin:/usr/bin:/bin",
		ExtraEnv: []supervisorServiceEnvVar{
			{Name: "ANTHROPIC_API_KEY", Value: `sk-&<"'>`},
			{Name: "OPENAI_API_KEY", Value: "sk-openai-123"},
		},
	}

	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}

	for _, check := range []string{
		"com.gascity.supervisor",
		"/usr/local/bin/gc",
		"supervisor",
		"run",
		"/home/user/.gc/supervisor.log",
		"GC_HOME",
		"XDG_RUNTIME_DIR",
		"/tmp/gc-run",
		"<key>PATH</key>",
		"<key>ANTHROPIC_API_KEY</key>",
		"<string>sk-&amp;&lt;&quot;&apos;&gt;</string>",
		"<key>OPENAI_API_KEY</key>",
		"<string>sk-openai-123</string>",
		"<key>GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL</key>",
		"<string>1</string>",
	} {
		if !strings.Contains(content, check) {
			t.Fatalf("launchd template missing %q", check)
		}
	}
}

func TestRenderSupervisorLaunchdTemplateUsesPreserveEnvFromData(t *testing.T) {
	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/usr/local/bin/gc",
		LogPath:      "/home/user/.gc/supervisor.log",
		GCHome:       "/home/user/.gc",
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<key>GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL</key>",
		"<string>1</string>",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("launchd template missing preserve env %q:\n%s", want, content)
		}
	}
}

func TestRenderSupervisorSystemdTemplate(t *testing.T) {
	data := &supervisorServiceData{
		GCPath:        "/usr/local/bin/gc",
		LogPath:       "/home/user/.gc/supervisor.log",
		GCHome:        "/home/user/.gc",
		XDGRuntimeDir: "/tmp/gc-run",
		LaunchdLabel:  defaultSupervisorLaunchdLabel,
		Path:          "/usr/local/bin:/usr/bin:/bin",
		ExtraEnv: []supervisorServiceEnvVar{
			{Name: "ANTHROPIC_API_KEY", Value: `sk-"ant"\value`},
			{Name: "OPENAI_API_KEY", Value: "sk-openai-123"},
		},
	}

	content, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}

	for _, check := range []string{
		"[Service]",
		`KillMode=process`,
		`Environment=GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL="1"`,
		`ExecStart=/usr/local/bin/gc supervisor run`,
		`StandardOutput=append:/home/user/.gc/supervisor.log`,
		`Environment=GC_HOME="/home/user/.gc"`,
		`Environment=XDG_RUNTIME_DIR="/tmp/gc-run"`,
		`Environment=PATH="/usr/local/bin:/usr/bin:/bin"`,
		`Environment=ANTHROPIC_API_KEY="sk-\"ant\"\\value"`,
		`Environment=OPENAI_API_KEY="sk-openai-123"`,
	} {
		if !strings.Contains(content, check) {
			t.Fatalf("systemd template missing %q", check)
		}
	}
	wantBlock := "[Service]\nType=simple\n# Signal only the main supervisor PID on stop. The systemd default\n" +
		"# (control-group) would cascade SIGTERM to tmux servers spawned by\n" +
		"# 'gc supervisor run' that live in this cgroup, killing one-per-bead\n" +
		"# session conversation history. The reconciler re-adopts tmux on start.\n" +
		"KillMode=process\nExecStart=/usr/local/bin/gc supervisor run\n"
	if !strings.Contains(content, wantBlock) {
		t.Fatalf("systemd template missing ordered KillMode=process block under [Service]; got:\n%s", content)
	}
}

func TestRenderSupervisorSystemdTemplateUsesPreserveEnvFromData(t *testing.T) {
	content, err := renderSupervisorTemplate(supervisorSystemdTemplate, &supervisorServiceData{
		GCPath:  "/usr/local/bin/gc",
		LogPath: "/home/user/.gc/supervisor.log",
		GCHome:  "/home/user/.gc",
		Path:    "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `Environment=GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL="1"`
	if !strings.Contains(content, want) {
		t.Fatalf("systemd template missing preserve env %q:\n%s", want, content)
	}
}

func TestBuildSupervisorServiceDataTreatsPreserveSignalEnvAsFixed(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", supervisorPreserveSessionsOnSignalEnv)
	t.Setenv(supervisorPreserveSessionsOnSignalEnv, "0")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv); got[supervisorPreserveSessionsOnSignalEnv] != "" {
		t.Fatalf("ExtraEnv[%s] = %q, want omitted fixed value (all env: %#v)", supervisorPreserveSessionsOnSignalEnv, got[supervisorPreserveSessionsOnSignalEnv], got)
	}

	launchdContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(launchdContent, supervisorPreserveSessionsOnSignalEnv); count != 1 {
		t.Fatalf("launchd preserve env occurrences = %d, want 1:\n%s", count, launchdContent)
	}

	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(systemdContent, supervisorPreserveSessionsOnSignalEnv); count != 1 {
		t.Fatalf("systemd preserve env occurrences = %d, want 1:\n%s", count, systemdContent)
	}
}

// TestBuildSupervisorServiceDataDoesNotPersistLogTeeByDefault pins the
// install contract for GC_SUPERVISOR_LOG_TEE: gc-generated service files
// redirect supervisor output into supervisor.log themselves, so the file is
// already the single sink there and the tee opt-out is for hand-managed
// units. The variable is not captured from the shell automatically.
func TestBuildSupervisorServiceDataDoesNotPersistLogTeeByDefault(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv(supervisorLogTeeEnv, "0")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv); got[supervisorLogTeeEnv] != "" {
		t.Fatalf("ExtraEnv[%s] = %q, want omitted without explicit opt-in (all env: %#v)", supervisorLogTeeEnv, got[supervisorLogTeeEnv], got)
	}
}

// AC-8: the installed supervisor keeps the TMUX_TMPDIR its operator's tmux
// servers run under, so the socket paths it probes are theirs; TMPDIR, which
// tmux ignores, is not persisted.
func TestBuildSupervisorServiceDataPersistsTMUXTMPDIRNotTMPDIR(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	tmuxTmpDir := filepath.Join(homeDir, "tmux-sockets")
	t.Setenv("TMUX_TMPDIR", tmuxTmpDir)
	t.Setenv("TMPDIR", filepath.Join(homeDir, "scratch"))

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["TMUX_TMPDIR"] != tmuxTmpDir {
		t.Fatalf("ExtraEnv[TMUX_TMPDIR] = %q, want %q (all env: %#v)", got["TMUX_TMPDIR"], tmuxTmpDir, got)
	}
	if v, ok := got["TMPDIR"]; ok {
		t.Fatalf("ExtraEnv[TMPDIR] = %q, want omitted (all env: %#v)", v, got)
	}
}

// TestBuildSupervisorServiceDataPersistsLogTeeViaSupervisorEnvOptIn pins the
// documented persistence escape hatch: GC_SUPERVISOR_ENV=GC_SUPERVISOR_LOG_TEE
// carries the tee opt-out into generated launchd and systemd service files,
// for operators who hand-edit the generated unit's output redirection.
func TestBuildSupervisorServiceDataPersistsLogTeeViaSupervisorEnvOptIn(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", supervisorLogTeeEnv)
	t.Setenv(supervisorLogTeeEnv, "0")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv); got[supervisorLogTeeEnv] != "0" {
		t.Fatalf("ExtraEnv[%s] = %q, want %q (all env: %#v)", supervisorLogTeeEnv, got[supervisorLogTeeEnv], "0", got)
	}

	launchdContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(launchdContent, "<key>"+supervisorLogTeeEnv+"</key>") {
		t.Fatalf("launchd plist missing %s env:\n%s", supervisorLogTeeEnv, launchdContent)
	}

	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(systemdContent, "Environment="+supervisorLogTeeEnv+`="0"`) {
		t.Fatalf("systemd unit missing %s env:\n%s", supervisorLogTeeEnv, systemdContent)
	}
}

// TestBuildSupervisorServiceDataPersistsBDVersionGuard pins the documented
// escape hatch for an out-of-range bd: `GC_BD_VERSION_GUARD=warn gc start`
// regenerates the service file, and the supervisor's own bd range check
// (supervisorCheckBDRange) reads the override from that service environment.
// Without the variable in the service file, the shell's override relaxed only
// gc start's check while the supervisor refused the city. Units written by
// gc 1.5.2 carry the key too, so a regenerated unit keeps it.
func TestBuildSupervisorServiceDataPersistsBDVersionGuard(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv(bdVersionGuardEnv, "warn")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv); got[bdVersionGuardEnv] != "warn" {
		t.Fatalf("ExtraEnv[%s] = %q, want %q without a GC_SUPERVISOR_ENV opt-in (all env: %#v)", bdVersionGuardEnv, got[bdVersionGuardEnv], "warn", got)
	}

	launchdContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(launchdContent, "<key>"+bdVersionGuardEnv+"</key>") {
		t.Fatalf("launchd plist missing %s env:\n%s", bdVersionGuardEnv, launchdContent)
	}
	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(systemdContent, "Environment="+bdVersionGuardEnv+`="warn"`) {
		t.Fatalf("systemd unit missing %s env:\n%s", bdVersionGuardEnv, systemdContent)
	}

	// Unset in the shell: the regenerated service file drops it, so a later
	// plain `gc start` puts the supervisor back on the enforced range.
	t.Setenv(bdVersionGuardEnv, "")
	data, err = buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got, ok := supervisorServiceEnvMap(data.ExtraEnv)[bdVersionGuardEnv]; ok {
		t.Fatalf("ExtraEnv[%s] = %q, want omitted when the shell does not set it", bdVersionGuardEnv, got)
	}
}

func TestBuildSupervisorServiceDataIncludesProviderEnv(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-123")
	t.Setenv("ANTHROPIC_BASE_URL", "https://anthropic.example.test")
	t.Setenv("OPENAI_API_KEY", "sk-openai-123")
	t.Setenv("GEMINI_API_KEY", "gemini-123")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gc-project")
	t.Setenv("DEEPSEEK_API_KEY", "ds-123")
	t.Setenv("OLLAMA_HOST", "http://localhost:11434")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIA123")
	t.Setenv("AWS_PAGER", "less")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(homeDir, ".claude"))
	t.Setenv("GC_SUPERVISOR_ENV", "CUSTOM_PROVIDER_TOKEN,IGNORED_EMPTY")
	t.Setenv("CUSTOM_PROVIDER_TOKEN", "custom-token")
	t.Setenv("IGNORED_EMPTY", "")
	t.Setenv("UNRELATED_SECRET", "do-not-persist")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	got := supervisorServiceEnvMap(data.ExtraEnv)
	for key, want := range map[string]string{
		"ANTHROPIC_API_KEY":     "sk-ant-123",
		"ANTHROPIC_BASE_URL":    "https://anthropic.example.test",
		"OPENAI_API_KEY":        "sk-openai-123",
		"GEMINI_API_KEY":        "gemini-123",
		"GOOGLE_CLOUD_PROJECT":  "gc-project",
		"DEEPSEEK_API_KEY":      "ds-123",
		"OLLAMA_HOST":           "http://localhost:11434",
		"AWS_ACCESS_KEY_ID":     "AKIA123",
		"CLAUDE_CONFIG_DIR":     filepath.Join(homeDir, ".claude"),
		"CUSTOM_PROVIDER_TOKEN": "custom-token",
	} {
		if got[key] != want {
			t.Fatalf("ExtraEnv[%s] = %q, want %q (all env: %#v)", key, got[key], want, got)
		}
	}
	for _, key := range []string{"GC_HOME", "PATH", "XDG_RUNTIME_DIR", "IGNORED_EMPTY", "UNRELATED_SECRET", "AWS_PAGER"} {
		if _, ok := got[key]; ok {
			t.Fatalf("ExtraEnv should not include %s: %#v", key, got)
		}
	}
}

func TestBuildSupervisorServiceDataOmitsProviderEnvWhenOptedOut(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-123")
	t.Setenv("ANTHROPIC_BASE_URL", "https://anthropic.example.test")
	t.Setenv("OPENAI_API_KEY", "sk-openai-123")
	t.Setenv("GEMINI_API_KEY", "gemini-123")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gc-project")
	t.Setenv("DEEPSEEK_API_KEY", "ds-123")
	t.Setenv("OLLAMA_HOST", "http://localhost:11434")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIA123")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(homeDir, ".claude"))
	t.Setenv("GC_SUPERVISOR_ENV", "CUSTOM_PROVIDER_TOKEN")
	t.Setenv("CUSTOM_PROVIDER_TOKEN", "custom-token")
	t.Setenv(supervisorOmitProviderCredsEnv, "1")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	got := supervisorServiceEnvMap(data.ExtraEnv)
	for _, key := range []string{
		"ANTHROPIC_API_KEY",
		"ANTHROPIC_BASE_URL",
		"OPENAI_API_KEY",
		"GEMINI_API_KEY",
		"GOOGLE_CLOUD_PROJECT",
		"DEEPSEEK_API_KEY",
		"OLLAMA_HOST",
		"AWS_ACCESS_KEY_ID",
	} {
		if _, ok := got[key]; ok {
			t.Fatalf("ExtraEnv should not include provider key %s when %s=1: %#v",
				key, supervisorOmitProviderCredsEnv, got)
		}
	}
	for key, want := range map[string]string{
		"CLAUDE_CONFIG_DIR":     filepath.Join(homeDir, ".claude"),
		"CUSTOM_PROVIDER_TOKEN": "custom-token",
	} {
		if got[key] != want {
			t.Fatalf("ExtraEnv[%s] = %q, want %q (all env: %#v)", key, got[key], want, got)
		}
	}
}

func supervisorServiceEnvMap(vars []supervisorServiceEnvVar) map[string]string {
	m := make(map[string]string, len(vars))
	for _, item := range vars {
		m[item.Name] = item.Value
	}
	return m
}

// writeSupervisorSecretsEnvFile writes dotenv content to ${GC_HOME}/secrets.env,
// creating GC_HOME if needed. GC_HOME must already be set in the environment.
func writeSupervisorSecretsEnvFile(t *testing.T, content string) {
	t.Helper()
	path := supervisorSecretsEnvFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("creating GC_HOME for secrets file: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing secrets file: %v", err)
	}
}

// TestBuildSupervisorServiceDataMergesSecretsEnvFile asserts the durable fix
// for credentials that live only in ${GC_HOME}/secrets.env: with the secret
// absent from the calling shell, it still reaches the service env. A
// non-allowlisted key in the file is dropped; a GC_SUPERVISOR_ENV opt-in key
// present only in the file is honored.
func TestBuildSupervisorServiceDataMergesSecretsEnvFile(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "CUSTOM_PROVIDER_TOKEN")
	// Ensure the keys are NOT present in the calling shell's environment.
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("CUSTOM_PROVIDER_TOKEN", "")
	t.Setenv("UNRELATED_SECRET", "")

	writeSupervisorSecretsEnvFile(t, `# machine-local provider secrets
ANTHROPIC_AUTH_TOKEN=sk-from-file
CUSTOM_PROVIDER_TOKEN=custom-from-file
UNRELATED_SECRET=do-not-persist
`)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	got := supervisorServiceEnvMap(data.ExtraEnv)
	for key, want := range map[string]string{
		"ANTHROPIC_AUTH_TOKEN":  "sk-from-file",
		"CUSTOM_PROVIDER_TOKEN": "custom-from-file",
	} {
		if got[key] != want {
			t.Fatalf("ExtraEnv[%s] = %q, want %q (all env: %#v)", key, got[key], want, got)
		}
	}
	if _, ok := got["UNRELATED_SECRET"]; ok {
		t.Fatalf("ExtraEnv should not include non-allowlisted UNRELATED_SECRET: %#v", got)
	}
}

// TestBuildSupervisorServiceDataShellEnvWinsOverSecretsFile asserts the
// gap-fill precedence: a value exported in the calling shell takes precedence
// over the same key in ${GC_HOME}/secrets.env.
func TestBuildSupervisorServiceDataShellEnvWinsOverSecretsFile(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "sk-from-shell")

	writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=sk-from-file\n")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	if got := supervisorServiceEnvMap(data.ExtraEnv); got["ANTHROPIC_AUTH_TOKEN"] != "sk-from-shell" {
		t.Fatalf("ExtraEnv[ANTHROPIC_AUTH_TOKEN] = %q, want shell value %q",
			got["ANTHROPIC_AUTH_TOKEN"], "sk-from-shell")
	}
}

// TestBuildSupervisorServiceDataSecretsFileRespectsOmitProviderCreds asserts
// that the provider-credential opt-out also suppresses provider keys sourced
// from the secrets file.
func TestBuildSupervisorServiceDataSecretsFileRespectsOmitProviderCreds(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv(supervisorOmitProviderCredsEnv, "1")

	writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=sk-from-file\n")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	if _, ok := supervisorServiceEnvMap(data.ExtraEnv)["ANTHROPIC_AUTH_TOKEN"]; ok {
		t.Fatalf("ExtraEnv should not include provider key from secrets file when %s=1",
			supervisorOmitProviderCredsEnv)
	}
}

// TestBuildSupervisorServiceDataMissingSecretsFileIsNotAnError asserts that the
// absence of ${GC_HOME}/secrets.env is the normal case and does not fail.
func TestBuildSupervisorServiceDataMissingSecretsFileIsNotAnError(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")

	if _, err := buildSupervisorServiceData(); err != nil {
		t.Fatalf("buildSupervisorServiceData with no secrets file: %v", err)
	}
}

// TestBuildSupervisorServiceDataMalformedSecretsFileDegradesGracefully asserts
// the fix for #5982: a malformed line in the secrets file does not block
// service file generation (no error) and does not wipe out the entries that
// parsed cleanly — only the malformed line itself is skipped, the good entry
// still reaches ExtraEnv.
func TestBuildSupervisorServiceDataMalformedSecretsFileDegradesGracefully(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")

	writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=sk-from-file\nMALFORMED LINE WITHOUT EQUALS\n")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData with malformed secrets file: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv)["ANTHROPIC_AUTH_TOKEN"]; got != "sk-from-file" {
		t.Fatalf("ExtraEnv[ANTHROPIC_AUTH_TOKEN] = %q, want %q (a malformed later line must not drop a good earlier entry)",
			got, "sk-from-file")
	}
}

// TestBuildSupervisorServiceDataMultiLineQuotedSecretSkipsBlock is the
// end-to-end check for #6022 (plus #5982): the issue's multi-line quoted
// script is skipped as one block, even with both the script key and the
// continuation-line key opted in via GC_SUPERVISOR_ENV, so neither a truncated
// GC_NOMAD_AGENT_LAUNCH_SCRIPT nor a stray CODEX_HOME reaches the service env.
// The valid entry after the block still does, and the stderr diagnostic names
// the key and line range without echoing any value.
func TestBuildSupervisorServiceDataMultiLineQuotedSecretSkipsBlock(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "GC_NOMAD_AGENT_LAUNCH_SCRIPT CODEX_HOME")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("GC_NOMAD_AGENT_LAUNCH_SCRIPT", "")
	t.Setenv("CODEX_HOME", "")

	writeSupervisorSecretsEnvFile(t, `GC_NOMAD_AGENT_LAUNCH_SCRIPT="export PATH=/mnt/nomad/gc/bin/current:$PATH
export CODEX_HOME=$NOMAD_SECRETS_DIR/codex-home"
ANTHROPIC_AUTH_TOKEN=sk-from-file
`)

	var (
		data *supervisorServiceData
		err  error
	)
	stderr := captureSweepStderr(t, func() {
		data, err = buildSupervisorServiceData()
	})
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["ANTHROPIC_AUTH_TOKEN"] != "sk-from-file" {
		t.Fatalf("ExtraEnv[ANTHROPIC_AUTH_TOKEN] = %q, want %q (all env: %#v)", got["ANTHROPIC_AUTH_TOKEN"], "sk-from-file", got)
	}
	for _, key := range []string{"GC_NOMAD_AGENT_LAUNCH_SCRIPT", "CODEX_HOME"} {
		if v, ok := got[key]; ok {
			t.Errorf("ExtraEnv[%s] = %q, want absent (multi-line quoted block must be skipped)", key, v)
		}
	}
	if !strings.Contains(stderr, "lines 1-2") || !strings.Contains(stderr, "GC_NOMAD_AGENT_LAUNCH_SCRIPT") {
		t.Errorf("stderr = %q, want a diagnostic naming lines 1-2 and GC_NOMAD_AGENT_LAUNCH_SCRIPT", stderr)
	}
	for _, leak := range []string{"/mnt/nomad", "NOMAD_SECRETS_DIR", "sk-from-file"} {
		if strings.Contains(stderr, leak) {
			t.Errorf("stderr leaks value material %q: %q", leak, stderr)
		}
	}
}

// TestBuildSupervisorServiceDataForwardsRepresentativeProviderPrefixes asserts
// that representative provider-prefix credentials are forwarded into the
// supervisor's persistent env. internal/processenv owns complete allowlist
// coverage; this test covers the supervisor integration boundary.
func TestBuildSupervisorServiceDataForwardsRepresentativeProviderPrefixes(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")

	// One canonical probe key per documented prefix.
	probes := map[string]string{
		"ANTHROPIC_API_KEY":    "sk-ant-probe",
		"AZURE_OPENAI_API_KEY": "azure-openai-probe",
		"CEREBRAS_API_KEY":     "cb-probe",
		"COHERE_API_KEY":       "cohere-probe",
		"DEEPSEEK_API_KEY":     "ds-probe",
		"FIREWORKS_API_KEY":    "fw-probe",
		"GEMINI_API_KEY":       "gemini-probe",
		"GOOGLE_CLOUD_PROJECT": "google-probe-project",
		"GROQ_API_KEY":         "groq-probe",
		"MISTRAL_API_KEY":      "mistral-probe",
		"OLLAMA_HOST":          "http://localhost:11434",
		"OPENAI_API_KEY":       "sk-openai-probe",
		"OPENROUTER_API_KEY":   "or-probe",
		"TOGETHER_API_KEY":     "together-probe",
		"VERTEX_PROJECT_ID":    "vertex-probe-project",
		"XAI_API_KEY":          "xai-probe",
	}
	for k, v := range probes {
		t.Setenv(k, v)
	}

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	for k, want := range probes {
		if got[k] != want {
			t.Errorf("ExtraEnv[%s] = %q, want %q", k, got[k], want)
		}
	}
}

func TestBuildSupervisorServiceDataForwardsCuratedProviderCredentialEnvKeys(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")

	probes := map[string]string{
		"AWS_ACCESS_KEY_ID":                      "AKIA-probe",
		"AWS_BEARER_TOKEN_BEDROCK":               "bedrock-bearer-probe",
		"AWS_CA_BUNDLE":                          "/tmp/aws-ca-bundle.pem",
		"AWS_CONFIG_FILE":                        "/tmp/aws-config",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN":      "container-auth-probe",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI":     "http://127.0.0.1/credentials",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "/v2/credentials/probe",
		"AWS_DEFAULT_REGION":                     "us-west-2",
		"AWS_EC2_METADATA_DISABLED":              "true",
		"AWS_ENDPOINT_URL":                       "https://aws.example.test",
		"AWS_ENDPOINT_URL_BEDROCK":               "https://bedrock.example.test",
		"AWS_PROFILE":                            "gascity",
		"AWS_REGION":                             "us-east-1",
		"AWS_ROLE_ARN":                           "arn:aws:iam::123456789012:role/gascity",
		"AWS_SDK_LOAD_CONFIG":                    "1",
		"AWS_SECRET_ACCESS_KEY":                  "aws-secret-probe",
		"AWS_SESSION_TOKEN":                      "aws-session-probe",
		"AWS_SHARED_CREDENTIALS_FILE":            "/tmp/aws-credentials",
		"AWS_USE_DUALSTACK_ENDPOINT":             "true",
		"AWS_USE_FIPS_ENDPOINT":                  "true",
		"AWS_WEB_IDENTITY_TOKEN_FILE":            "/tmp/aws-web-identity-token",
	}
	for k, v := range probes {
		t.Setenv(k, v)
	}
	for _, key := range []string{"AWS_EXECUTION_ENV", "AWS_PAGER", "AWS_VAULT"} {
		t.Setenv(key, "not-provider-auth")
	}

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	for k, want := range probes {
		if got[k] != want {
			t.Errorf("ExtraEnv[%s] = %q, want %q - exact provider key may be missing", k, got[k], want)
		}
	}
	for _, key := range []string{"AWS_EXECUTION_ENV", "AWS_PAGER", "AWS_VAULT"} {
		if _, ok := got[key]; ok {
			t.Errorf("ExtraEnv should not include broad AWS runtime state %s", key)
		}
	}
}

func TestBuildSupervisorServiceDataReadsAllowlistedDoltCredentialKeysFromLaunchctl(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")
	for _, key := range []string{
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		"GC_DOLT_LOGLEVEL",
	} {
		t.Setenv(key, "")
	}

	stub := map[string]string{
		"GC_DOLT_USER":     "gc_user",
		"GC_DOLT_PASSWORD": "redacted-test-value",
		"GC_DOLT_LOGLEVEL": "debug",
	}
	prev := supervisorLaunchctlGetenv
	supervisorLaunchctlGetenv = func(key string) string { return stub[key] }
	t.Cleanup(func() { supervisorLaunchctlGetenv = prev })

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	for key, want := range stub {
		if got[key] != want {
			t.Fatalf("ExtraEnv[%s] = %q, want %q (all env: %#v)", key, got[key], want, got)
		}
	}
}

func TestBuildSupervisorServiceDataSkipsDoltEndpointEnvUnlessExplicitlyOptedIn(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")
	t.Setenv("GC_DOLT_HOST", "127.0.0.1")
	t.Setenv("GC_DOLT_PORT", "3306")

	prev := supervisorLaunchctlGetenv
	supervisorLaunchctlGetenv = func(key string) string {
		switch key {
		case "GC_DOLT_HOST":
			return "launchctl.example"
		case "GC_DOLT_PORT":
			return "4406"
		default:
			return ""
		}
	}
	t.Cleanup(func() { supervisorLaunchctlGetenv = prev })

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT"} {
		if _, ok := got[key]; ok {
			t.Fatalf("ExtraEnv should not include default Dolt endpoint key %s (all env: %#v)", key, got)
		}
	}

	t.Setenv("GC_SUPERVISOR_ENV", "GC_DOLT_HOST GC_DOLT_PORT")
	data, err = buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData with explicit opt-in: %v", err)
	}
	got = supervisorServiceEnvMap(data.ExtraEnv)
	for key, want := range map[string]string{
		"GC_DOLT_HOST": "127.0.0.1",
		"GC_DOLT_PORT": "3306",
	} {
		if got[key] != want {
			t.Fatalf("ExtraEnv[%s] = %q, want %q after explicit opt-in (all env: %#v)", key, got[key], want, got)
		}
	}
}

func TestBuildSupervisorServiceDataPrefersOSEnvOverLaunchctl(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_DOLT_LOGLEVEL", "trace")

	prev := supervisorLaunchctlGetenv
	supervisorLaunchctlGetenv = func(key string) string {
		if key == "GC_DOLT_LOGLEVEL" {
			return "debug"
		}
		return ""
	}
	t.Cleanup(func() { supervisorLaunchctlGetenv = prev })

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["GC_DOLT_LOGLEVEL"] != "trace" {
		t.Fatalf("ExtraEnv[GC_DOLT_LOGLEVEL] = %q, want %q (os.Environ should win over launchctl)",
			got["GC_DOLT_LOGLEVEL"], "trace")
	}
}

func TestBuildSupervisorServiceDataReadsExplicitEnvOptInFromLaunchctl(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "GC_DOLT_DATA_DIR")
	// GC_DOLT_DATA_DIR is not in os.Environ; only launchctl has it.
	t.Setenv("GC_DOLT_DATA_DIR", "")

	prev := supervisorLaunchctlGetenv
	supervisorLaunchctlGetenv = func(key string) string {
		if key == "GC_DOLT_DATA_DIR" {
			return "/srv/gc/dolt"
		}
		return ""
	}
	t.Cleanup(func() { supervisorLaunchctlGetenv = prev })

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["GC_DOLT_DATA_DIR"] != "/srv/gc/dolt" {
		t.Fatalf("ExtraEnv[GC_DOLT_DATA_DIR] = %q, want %q (launchctl fallback for GC_SUPERVISOR_ENV opt-in)",
			got["GC_DOLT_DATA_DIR"], "/srv/gc/dolt")
	}
}

func TestBuildSupervisorServiceDataDeduplicatesLaunchctlFallbackProbes(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "GC_DOLT_LOGLEVEL CUSTOM_ONLY")
	t.Setenv("GC_DOLT_LOGLEVEL", "")
	t.Setenv("CUSTOM_ONLY", "")

	calls := map[string]int{}
	prev := supervisorLaunchctlGetenv
	supervisorLaunchctlGetenv = func(key string) string {
		calls[key]++
		return ""
	}
	t.Cleanup(func() { supervisorLaunchctlGetenv = prev })

	if _, err := buildSupervisorServiceData(); err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	for _, key := range []string{"GC_DOLT_LOGLEVEL", "CUSTOM_ONLY"} {
		if calls[key] != 1 {
			t.Fatalf("launchctl getenv calls for %s = %d, want 1 (all calls: %#v)", key, calls[key], calls)
		}
	}
}

func TestSupervisorLaunchctlGetenvSkipsNonDarwin(t *testing.T) {
	oldGOOS := supervisorRuntimeGOOS
	supervisorRuntimeGOOS = "linux"
	t.Cleanup(func() { supervisorRuntimeGOOS = oldGOOS })

	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "launchctl.log")
	script := filepath.Join(binDir, "launchctl")
	content := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$GC_TEST_LAUNCHCTL_LOG\"\nprintf 'should-not-run\\n'\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("WriteFile(%q): %v", script, err)
	}
	t.Setenv("GC_TEST_LAUNCHCTL_LOG", logFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if got := supervisorLaunchctlGetenv("GC_DOLT_LOGLEVEL"); got != "" {
		t.Fatalf("supervisorLaunchctlGetenv on linux = %q, want empty", got)
	}
	if log := readCommandLog(t, logFile); log != "" {
		t.Fatalf("launchctl was invoked on linux: %q", log)
	}
}

func TestSupervisorLaunchctlGetenvStripsDarwinOutputNewline(t *testing.T) {
	oldGOOS := supervisorRuntimeGOOS
	supervisorRuntimeGOOS = "darwin"
	t.Cleanup(func() { supervisorRuntimeGOOS = oldGOOS })

	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "launchctl.log")
	script := filepath.Join(binDir, "launchctl")
	content := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$*\" >> \"$GC_TEST_LAUNCHCTL_LOG\"\nif [ \"$1\" = \"getenv\" ] && [ \"$2\" = \"GC_DOLT_LOGLEVEL\" ]; then\n  printf '  debug  \\n'\n  exit 0\nfi\nexit 1\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("WriteFile(%q): %v", script, err)
	}
	t.Setenv("GC_TEST_LAUNCHCTL_LOG", logFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if got := supervisorLaunchctlGetenv("GC_DOLT_LOGLEVEL"); got != "  debug  " {
		t.Fatalf("supervisorLaunchctlGetenv = %q, want %q", got, "  debug  ")
	}
	if log := readCommandLog(t, logFile); strings.TrimSpace(log) != "getenv GC_DOLT_LOGLEVEL" {
		t.Fatalf("launchctl log = %q, want getenv GC_DOLT_LOGLEVEL", log)
	}
}

func TestBuildSupervisorServiceDataExpandsUserManagedPath(t *testing.T) {
	homeDir := t.TempDir()
	t.Cleanup(supervisor.SetAccountHomeForTest(homeDir))
	nvmBin := filepath.Join(homeDir, ".nvm", "versions", "node", "v22.14.0", "bin")
	if err := os.MkdirAll(nvmBin, 0o755); err != nil {
		t.Fatalf("mkdir nvm bin: %v", err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if !slices.Contains(filepath.SplitList(data.Path), nvmBin) {
		t.Fatalf("buildSupervisorServiceData PATH %q missing nvm bin %q", data.Path, nvmBin)
	}
	if data.XDGRuntimeDir != "/tmp/gc-run" {
		t.Fatalf("buildSupervisorServiceData XDGRuntimeDir = %q, want /tmp/gc-run", data.XDGRuntimeDir)
	}
}

func TestSupervisorServiceNamesUseAccountDefaultAcrossLauncherHOME(t *testing.T) {
	accountHome, xdg := t.TempDir(), t.TempDir()
	t.Cleanup(supervisor.SetAccountHomeForTest(accountHome))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", filepath.Join(accountHome, ".gc"))
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	if supervisor.UsesIsolatedGCHomeOverride() {
		t.Error("account-default GC_HOME must not be isolated under launcher HOME")
	}
	if got := supervisor.RuntimeDir(); got != filepath.Join(xdg, "gc") {
		t.Errorf("RuntimeDir() = %q, want %q", got, filepath.Join(xdg, "gc"))
	}
	if got := supervisorServiceSuffix(); got != "" {
		t.Errorf("supervisorServiceSuffix() = %q, want empty", got)
	}
	if got := supervisorSystemdServiceName(); got != defaultSupervisorSystemdUnit {
		t.Errorf("supervisorSystemdServiceName() = %q, want %q", got, defaultSupervisorSystemdUnit)
	}
	if got := supervisorLaunchdLabel(); got != defaultSupervisorLaunchdLabel {
		t.Errorf("supervisorLaunchdLabel() = %q, want %q", got, defaultSupervisorLaunchdLabel)
	}
}

func TestEmitSupervisorLoadCityConfigWarningsOncePerCity(t *testing.T) {
	var stderr bytes.Buffer
	prov := &config.Provenance{
		Warnings: []string{
			`/city/pack.toml: [agents] is a deprecated compatibility alias for [agent_defaults]; rewrite the table name to [agent_defaults]`,
			`/city/pack.toml: [agents] is a deprecated compatibility alias for [agent_defaults]; rewrite the table name to [agent_defaults]`,
		},
	}
	cityPath := filepath.Join(t.TempDir(), "city")
	otherCityPath := filepath.Join(t.TempDir(), "other-city")

	emitSupervisorLoadCityConfigWarnings(&stderr, cityPath, prov)
	emitSupervisorLoadCityConfigWarnings(&stderr, cityPath, prov)
	emitSupervisorLoadCityConfigWarnings(&stderr, otherCityPath, prov)

	const want = "[agents] is a deprecated compatibility alias for [agent_defaults]"
	if got := strings.Count(stderr.String(), want); got != 2 {
		t.Fatalf("warning count = %d, want 2 (once per city); stderr=%q", got, stderr.String())
	}
}

func TestBuildSupervisorServiceDataOmitsXDGRuntimeDirForIsolatedGCHome(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if data.GCHome != gcHome {
		t.Fatalf("buildSupervisorServiceData GCHome = %q, want %q", data.GCHome, gcHome)
	}
	if data.XDGRuntimeDir != "" {
		t.Fatalf("buildSupervisorServiceData XDGRuntimeDir = %q, want empty for isolated GC_HOME", data.XDGRuntimeDir)
	}
}

func TestBuildSupervisorServiceDataCanonicalizesIsolatedGCHome(t *testing.T) {
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(t.TempDir(), "isolated-home")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkHome := filepath.Join(t.TempDir(), "isolated-home-link")
	if err := os.Symlink(canonicalHome, symlinkHome); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", symlinkHome)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if data.GCHome != normalizePathForCompare(symlinkHome) {
		t.Fatalf("buildSupervisorServiceData GCHome = %q, want canonical %q", data.GCHome, normalizePathForCompare(symlinkHome))
	}
}

func TestRenderSupervisorTemplateUsesCanonicalRelativeGCHome(t *testing.T) {
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(homeDir, "isolated-home")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(homeDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	})
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", "isolated-home")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(systemdContent, `Environment=GC_HOME="`+canonicalHome+`"`) {
		t.Fatalf("systemd template missing canonical GC_HOME %q:\n%s", canonicalHome, systemdContent)
	}

	launchdContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(launchdContent, "<key>GC_HOME</key>") || !strings.Contains(launchdContent, "<string>"+xmlEscape(canonicalHome)+"</string>") {
		t.Fatalf("launchd template missing canonical GC_HOME %q:\n%s", canonicalHome, launchdContent)
	}
}

func TestSupervisorLaunchdPlistPathUsesIsolatedLabelForIsolatedGCHome(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), "isolated-home"))

	label := supervisorLaunchdLabel()
	if label == defaultSupervisorLaunchdLabel {
		t.Fatalf("supervisorLaunchdLabel() = %q, want isolated label", label)
	}
	if !strings.HasPrefix(label, "com.gascity.supervisor.isolated-home-") {
		t.Fatalf("supervisorLaunchdLabel() = %q, want isolated-home-prefixed label", label)
	}
	wantPath := filepath.Join(homeDir, "Library", "LaunchAgents", label+".plist")
	if got := supervisorLaunchdPlistPath(); got != wantPath {
		t.Fatalf("supervisorLaunchdPlistPath() = %q, want %q", got, wantPath)
	}
}

func TestSupervisorServiceSuffixUsesFullGCHomePath(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	first := filepath.Join(t.TempDir(), "isolated-home")
	second := filepath.Join(t.TempDir(), "isolated-home")

	t.Setenv("GC_HOME", first)
	firstName := supervisorSystemdServiceName()
	firstLabel := supervisorLaunchdLabel()

	t.Setenv("GC_HOME", second)
	secondName := supervisorSystemdServiceName()
	secondLabel := supervisorLaunchdLabel()

	if firstName == defaultSupervisorSystemdUnit || secondName == defaultSupervisorSystemdUnit {
		t.Fatalf("isolated service name fell back to default: first=%q second=%q", firstName, secondName)
	}
	if firstName == secondName {
		t.Fatalf("supervisorSystemdServiceName() collided for distinct GC_HOME values: %q", firstName)
	}
	if firstLabel == secondLabel {
		t.Fatalf("supervisorLaunchdLabel() collided for distinct GC_HOME values: %q", firstLabel)
	}
}

func TestSupervisorServiceSuffixNormalizesEquivalentGCHomePaths(t *testing.T) {
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(t.TempDir(), "isolated-home")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkHome := filepath.Join(t.TempDir(), "isolated-home-link")
	if err := os.Symlink(canonicalHome, symlinkHome); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)

	t.Setenv("GC_HOME", canonicalHome)
	canonicalName := supervisorSystemdServiceName()
	canonicalLabel := supervisorLaunchdLabel()

	t.Setenv("GC_HOME", symlinkHome)
	symlinkName := supervisorSystemdServiceName()
	symlinkLabel := supervisorLaunchdLabel()

	if canonicalName != symlinkName {
		t.Fatalf("supervisorSystemdServiceName() mismatch for equivalent GC_HOME paths: canonical=%q symlink=%q", canonicalName, symlinkName)
	}
	if canonicalLabel != symlinkLabel {
		t.Fatalf("supervisorLaunchdLabel() mismatch for equivalent GC_HOME paths: canonical=%q symlink=%q", canonicalLabel, symlinkLabel)
	}
}

func TestSupervisorServiceSuffixNormalizesRelativeGCHomePaths(t *testing.T) {
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(homeDir, "isolated-home")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(homeDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	})
	t.Setenv("HOME", homeDir)

	t.Setenv("GC_HOME", canonicalHome)
	canonicalName := supervisorSystemdServiceName()
	canonicalLabel := supervisorLaunchdLabel()

	t.Setenv("GC_HOME", "isolated-home")
	relativeName := supervisorSystemdServiceName()
	relativeLabel := supervisorLaunchdLabel()

	if canonicalName != relativeName {
		t.Fatalf("supervisorSystemdServiceName() mismatch for equivalent GC_HOME paths: canonical=%q relative=%q", canonicalName, relativeName)
	}
	if canonicalLabel != relativeLabel {
		t.Fatalf("supervisorLaunchdLabel() mismatch for equivalent GC_HOME paths: canonical=%q relative=%q", canonicalLabel, relativeLabel)
	}
}

func TestSupervisorServiceSuffixDoesNotFallBackWhenBasenameSanitizesEmpty(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), "---"))

	if got := supervisorSystemdServiceName(); got == defaultSupervisorSystemdUnit {
		t.Fatalf("supervisorSystemdServiceName() = %q, want isolated non-default name", got)
	}
	if got := supervisorLaunchdLabel(); got == defaultSupervisorLaunchdLabel {
		t.Fatalf("supervisorLaunchdLabel() = %q, want isolated non-default label", got)
	}
}

func TestLaunchdPrintReportsRunningAnchorsStateLine(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{
			name: "top-level running state",
			out:  "gui/501/com.gascity.supervisor = {\n\tstate = running\n\tprogram = /usr/local/bin/gc\n}\n",
			want: true,
		},
		{
			name: "stopped state with nested running text",
			out:  "gui/501/com.gascity.supervisor = {\n\tstate = waiting\n\tlast exit code = 0\n\tpath = /tmp/state = running.log\n}\n",
			want: false,
		},
		{
			name: "running suffix is not a state token",
			out:  "gui/501/com.gascity.supervisor = {\n\tstate = running-old\n}\n",
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := launchdPrintReportsRunning([]byte(tt.out)); got != tt.want {
				t.Fatalf("launchdPrintReportsRunning() = %v, want %v for output:\n%s", got, tt.want, tt.out)
			}
		})
	}
}

func TestSupervisorInstallUnsupportedOS(t *testing.T) {
	if goruntime.GOOS == "darwin" || goruntime.GOOS == "linux" {
		t.Skip("unsupported-os test only applies outside darwin/linux")
	}
	t.Setenv("GC_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	code := doSupervisorInstall(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("doSupervisorInstall code = %d, want 1", code)
	}
}

func TestInstallSupervisorSystemdWarmRefreshGracefullySignalsMainPIDWhenUnitChangesAndServiceActive(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	tmuxHome(t)
	homeDir := os.Getenv("HOME")
	service := supervisorSystemdServiceName()

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(homeDir, ".gc", "supervisor.log"),
		GCHome:        filepath.Join(homeDir, ".gc"),
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		call := strings.Join(args, " ")
		calls = append(calls, call)
		return nil
	}
	supervisorSystemctlActive = func(name string) bool {
		if name != service {
			return false
		}
		for _, call := range calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+service {
				return false
			}
		}
		return true
	}
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user daemon-reload",
		"--user enable " + service,
		"--user kill --kill-who=main --signal=SIGTERM " + service,
		"--user reset-failed " + service,
		"--user start " + service,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
	if strings.Contains(joined, "--user restart "+service) {
		t.Fatalf("systemctl calls = %v, should signal the old main PID before starting the refreshed unit", calls)
	}
	if strings.Contains(joined, "--signal=SIGKILL") {
		t.Fatalf("systemctl calls = %v, should not hard-kill after graceful warm-refresh stop succeeds", calls)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%q): %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("systemd unit mode after warm upgrade = %03o, want 600", got)
	}
}

func TestInstallSupervisorSystemdWarmRefreshRefusesActivePrePreserveSupervisor(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	tmuxHome(t)
	homeDir := os.Getenv("HOME")
	service := supervisorSystemdServiceName()

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(homeDir, ".gc", "supervisor.log"),
		GCHome:        filepath.Join(homeDir, ".gc"),
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := []byte("old unit\n")
	if err := os.WriteFile(path, previous, 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(name string) bool {
		return name == service
	}
	// Bypass the systemd-user availability probe so it doesn't appear in
	// the recorded call list; this test asserts no side-effecting
	// systemctl invocations between the bail-early probe and the
	// preserve-mode guard.
	stubSupervisorSystemctlUserAvailable(t, true)
	stubSupervisorRunningPreserveSignalReady(t, false)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if len(calls) != 0 {
		t.Fatalf("systemctl calls = %v, want none before preserve-mode migration guard passes", calls)
	}
	gotContent, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	if !bytes.Equal(gotContent, previous) {
		t.Fatalf("unit content changed despite guarded warm refresh: got %q want %q", gotContent, previous)
	}
	for _, want := range []string{"does not have " + supervisorPreserveSessionsOnSignalEnv, "gc supervisor stop --wait"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
		}
	}
}

func TestInstallSupervisorSystemdWarmRefreshFallsBackToKillWhenGracefulSignalDoesNotStop(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	service := supervisorSystemdServiceName()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	oldTimeout := supervisorSystemdWarmRefreshStopTimeout
	oldPoll := supervisorSystemdWarmRefreshPollInterval
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(string) bool { return true }
	stubSupervisorRunningPreserveSignalReady(t, true)
	supervisorSystemdWarmRefreshStopTimeout = time.Millisecond
	supervisorSystemdWarmRefreshPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
		supervisorSystemdWarmRefreshStopTimeout = oldTimeout
		supervisorSystemdWarmRefreshPollInterval = oldPoll
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user kill --kill-who=main --signal=SIGTERM " + service,
		"--user kill --kill-who=main --signal=SIGKILL " + service,
		"--user reset-failed " + service,
		"--user start " + service,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
}

func TestCleanupSupervisorWorkspaceServicesForSupervisorStartSkipsMissingProc(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityPath, "bright-lights"); err != nil {
		t.Fatalf("Register(%q): %v", cityPath, err)
	}

	oldRoot := supervisorProcRoot
	oldReadDir := supervisorProcReadDir
	supervisorProcRoot = filepath.Join(t.TempDir(), "missing-proc")
	supervisorProcReadDir = os.ReadDir
	t.Cleanup(func() {
		supervisorProcRoot = oldRoot
		supervisorProcReadDir = oldReadDir
	})

	if err := cleanupSupervisorWorkspaceServicesForSupervisorStart(gcHome); err != nil {
		t.Fatalf("cleanupSupervisorWorkspaceServicesForSupervisorStart: %v", err)
	}
}

func TestCleanupSupervisorWorkspaceServicesForSupervisorStartWarnsWhenProcCleanupUnsupported(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityPath, "bright-lights"); err != nil {
		t.Fatalf("Register(%q): %v", cityPath, err)
	}

	oldGOOS := supervisorRuntimeGOOS
	oldWarnings := supervisorWorkspaceServiceCleanupWarnings
	var warnings bytes.Buffer
	supervisorRuntimeGOOS = "darwin"
	supervisorWorkspaceServiceCleanupWarnings = &warnings
	t.Cleanup(func() {
		supervisorRuntimeGOOS = oldGOOS
		supervisorWorkspaceServiceCleanupWarnings = oldWarnings
	})

	if err := cleanupSupervisorWorkspaceServicesForSupervisorStart(gcHome); err != nil {
		t.Fatalf("cleanupSupervisorWorkspaceServicesForSupervisorStart: %v", err)
	}
	if got := warnings.String(); !strings.Contains(got, "workspace-service startup cleanup is not available on darwin") ||
		!strings.Contains(got, citylayout.RuntimeServicesDir(cityPath)) ||
		!strings.Contains(got, "GC_SERVICE_STATE_ROOT") {
		t.Fatalf("cleanup warning = %q, want macOS operator guidance", got)
	}
}

func TestFindSupervisorWorkspaceServiceProcessesFiltersOwnershipAndRequiredEnv(t *testing.T) {
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	otherHome := filepath.Join(t.TempDir(), "other-home")
	cityPath := filepath.Join(t.TempDir(), "city")
	otherCity := filepath.Join(t.TempDir(), "other-city")
	serviceRoot := filepath.Join(cityPath, ".gc", "services", "bridge")
	procRoot := t.TempDir()
	baseEnv := map[string]string{
		"GC_HOME":                   gcHome,
		"GC_CITY_PATH":              cityPath,
		"GC_SERVICE_NAME":           "bridge",
		"GC_SERVICE_STATE_ROOT":     serviceRoot,
		"GC_SERVICE_SECRETS_DIR":    filepath.Join(serviceRoot, "secrets"),
		"GC_SERVICE_SOCKET":         filepath.Join(t.TempDir(), "bridge.sock"),
		"GC_CITY_RUNTIME_DIR":       filepath.Join(cityPath, ".gc", "runtime"),
		"GC_SERVICE_RUN_ROOT":       filepath.Join(serviceRoot, "run"),
		"GC_SERVICE_URL_PREFIX":     "/svc/bridge",
		"GC_SERVICE_VISIBILITY":     "private",
		"GC_PUBLISHED_SERVICES":     filepath.Join(cityPath, ".gc", "services", ".published"),
		"GC_PUBLISHED_SERVICES_DIR": filepath.Join(cityPath, ".gc", "services", ".published"),
	}
	writeSupervisorProcEnv(t, procRoot, 101, baseEnv)
	missingSocket := map[string]string{}
	for k, v := range baseEnv {
		missingSocket[k] = v
	}
	delete(missingSocket, "GC_SERVICE_SOCKET")
	writeSupervisorProcEnv(t, procRoot, 102, missingSocket)
	otherHomeEnv := map[string]string{}
	for k, v := range baseEnv {
		otherHomeEnv[k] = v
	}
	otherHomeEnv["GC_HOME"] = otherHome
	writeSupervisorProcEnv(t, procRoot, 103, otherHomeEnv)
	otherCityEnv := map[string]string{}
	for k, v := range baseEnv {
		otherCityEnv[k] = v
	}
	otherCityEnv["GC_CITY_PATH"] = otherCity
	otherCityEnv["GC_SERVICE_STATE_ROOT"] = filepath.Join(otherCity, ".gc", "services", "bridge")
	writeSupervisorProcEnv(t, procRoot, 104, otherCityEnv)
	outsideStateEnv := map[string]string{}
	for k, v := range baseEnv {
		outsideStateEnv[k] = v
	}
	outsideStateEnv["GC_SERVICE_STATE_ROOT"] = filepath.Join(cityPath, ".gc", "not-services", "bridge")
	writeSupervisorProcEnv(t, procRoot, 105, outsideStateEnv)

	setSupervisorProcTestHooks(t, procRoot, func(pid int) (int, error) {
		return pid + 1000, nil
	})
	scope := supervisorWorkspaceServiceCleanupScope{
		gcHome: normalizePathForCompare(gcHome),
		cityPaths: map[string]string{
			normalizePathForCompare(cityPath): normalizePathForCompare(cityPath),
		},
	}
	procs, err := findSupervisorWorkspaceServiceProcesses(scope)
	if err != nil {
		t.Fatalf("findSupervisorWorkspaceServiceProcesses: %v", err)
	}
	if len(procs) != 1 || procs[0].pid != 101 || procs[0].pgid != 1101 {
		t.Fatalf("procs = %#v, want only owned pid 101", procs)
	}
}

func TestFindSupervisorWorkspaceServiceProcessesSkipsUnsafeAndVanished(t *testing.T) {
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	cityPath := filepath.Join(t.TempDir(), "city")
	procRoot := t.TempDir()
	for _, pid := range []int{201, 202, 203, 204} {
		writeSupervisorProcEnv(t, procRoot, pid, map[string]string{
			"GC_HOME":               gcHome,
			"GC_CITY_PATH":          cityPath,
			"GC_SERVICE_NAME":       "bridge",
			"GC_SERVICE_STATE_ROOT": filepath.Join(cityPath, ".gc", "services", "bridge"),
			"GC_SERVICE_SOCKET":     filepath.Join(t.TempDir(), "bridge.sock"),
		})
	}
	setSupervisorProcTestHooks(t, procRoot, func(pid int) (int, error) {
		switch pid {
		case 201:
			return 0, syscall.ESRCH
		case 202:
			return 1, nil
		case 203:
			return 4242, nil
		case 204:
			return 5204, nil
		default:
			return pid + 1000, nil
		}
	})
	scope := supervisorWorkspaceServiceCleanupScope{
		gcHome: normalizePathForCompare(gcHome),
		cityPaths: map[string]string{
			normalizePathForCompare(cityPath): normalizePathForCompare(cityPath),
		},
	}
	oldWarnings := supervisorWorkspaceServiceCleanupWarnings
	var warnings bytes.Buffer
	supervisorWorkspaceServiceCleanupWarnings = &warnings
	t.Cleanup(func() {
		supervisorWorkspaceServiceCleanupWarnings = oldWarnings
	})

	procs, err := findSupervisorWorkspaceServiceProcesses(scope)
	if err != nil {
		t.Fatalf("findSupervisorWorkspaceServiceProcesses: %v", err)
	}
	if len(procs) != 1 || procs[0].pid != 204 || procs[0].pgid != 5204 {
		t.Fatalf("procs = %#v, want only safe pid 204", procs)
	}
	if got := warnings.String(); !strings.Contains(got, "unsafe process group 1") || !strings.Contains(got, "unsafe process group 4242") {
		t.Fatalf("warnings = %q, want unsafe process group diagnostics", got)
	}
}

func TestTerminateProcessGroupTreatsESRCHAsAlreadyStopped(t *testing.T) {
	oldKill := supervisorKill
	oldPoll := supervisorProcessGroupPollPeriod
	supervisorKill = func(_ int, _ syscall.Signal) error {
		return syscall.ESRCH
	}
	supervisorProcessGroupPollPeriod = time.Millisecond
	t.Cleanup(func() {
		supervisorKill = oldKill
		supervisorProcessGroupPollPeriod = oldPoll
	})

	if err := terminateProcessGroup(999999, time.Millisecond); err != nil {
		t.Fatalf("terminateProcessGroup ESRCH = %v, want nil", err)
	}
}

func TestInstallSupervisorSystemdWarmRefreshPreservesNewUnitWhenStartFails(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	unitName := supervisorSystemdServiceName()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := []byte("old unit\n")
	if err := os.WriteFile(path, previous, 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var (
		calls      []string
		startCalls int
	)
	supervisorSystemctlRun = func(args ...string) error {
		call := strings.Join(args, " ")
		calls = append(calls, call)
		if call == "--user start "+unitName {
			startCalls++
			if startCalls == 1 {
				return errors.New("start failed")
			}
		}
		return nil
	}
	supervisorSystemctlActive = func(service string) bool {
		if service != unitName {
			return false
		}
		for _, call := range calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+unitName {
				return false
			}
		}
		return true
	}
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	gotContent, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	if bytes.Equal(gotContent, previous) || !bytes.Contains(gotContent, []byte("KillMode=process")) {
		t.Fatalf("unit after failed warm refresh = %q, want refreshed unit with KillMode=process", gotContent)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user kill --kill-who=main --signal=SIGTERM " + unitName,
		"--user reset-failed " + unitName,
		"--user start " + unitName,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
	if strings.Contains(joined, "--user stop "+unitName) {
		t.Fatalf("systemctl calls = %v, should not stop and restart a previous unit after failed warm refresh", calls)
	}
	if startCalls != 1 {
		t.Fatalf("systemctl start calls = %d, want only failed refresh start; calls=%v", startCalls, calls)
	}
	if !strings.Contains(stderr.String(), "systemctl --user start "+unitName+": start failed") {
		t.Fatalf("stderr = %q, want failed refresh start", stderr.String())
	}
	if !strings.Contains(stderr.String(), "leaving refreshed systemd unit") {
		t.Fatalf("stderr = %q, want refreshed-unit rollback guidance", stderr.String())
	}
}

func TestInstallSupervisorSystemdWarmRefreshPreservesNewUnitWhenCleanupFails(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        gcHome,
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	unitName := supervisorSystemdServiceName()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := []byte("old unit\n")
	if err := os.WriteFile(path, previous, 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(t.TempDir(), "city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityPath, "bright-lights"); err != nil {
		t.Fatalf("Register(%q): %v", cityPath, err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	oldReadDir := supervisorProcReadDir
	var (
		calls      []string
		startCalls int
	)
	supervisorSystemctlRun = func(args ...string) error {
		call := strings.Join(args, " ")
		calls = append(calls, call)
		if call == "--user start "+unitName {
			startCalls++
		}
		return nil
	}
	supervisorSystemctlActive = func(service string) bool {
		if service != unitName {
			return false
		}
		for _, call := range calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+unitName {
				return false
			}
		}
		return true
	}
	stubSupervisorRunningPreserveSignalReady(t, true)
	supervisorProcReadDir = func(string) ([]os.DirEntry, error) {
		return nil, errors.New("proc scan failed")
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
		supervisorProcReadDir = oldReadDir
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	gotContent, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	if bytes.Equal(gotContent, previous) || !bytes.Contains(gotContent, []byte("KillMode=process")) {
		t.Fatalf("unit after failed cleanup = %q, want refreshed unit with KillMode=process", gotContent)
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "--user kill --kill-who=main --signal=SIGTERM "+unitName) {
		t.Fatalf("systemctl calls = %v, want warm-refresh graceful signal", calls)
	}
	if strings.Contains(joined, "--user stop "+unitName) {
		t.Fatalf("systemctl calls = %v, should not stop and restart a previous unit after failed cleanup", calls)
	}
	if startCalls != 0 {
		t.Fatalf("systemctl start calls = %d, want no start after cleanup failure; calls=%v", startCalls, calls)
	}
	if !strings.Contains(stderr.String(), "workspace-service cleanup after systemctl --user kill") {
		t.Fatalf("stderr = %q, want cleanup failure", stderr.String())
	}
	if !strings.Contains(stderr.String(), "leaving refreshed systemd unit") {
		t.Fatalf("stderr = %q, want refreshed-unit rollback guidance", stderr.String())
	}
}

func TestInstallSupervisorSystemdWritesPrivateUnitFile(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:  "/tmp/gc-new",
		LogPath: "/tmp/gc-home/supervisor.log",
		GCHome:  "/tmp/gc-home",
		Path:    "/usr/local/bin:/usr/bin:/bin",
		ExtraEnv: []supervisorServiceEnvVar{
			{Name: "OPENAI_API_KEY", Value: "sk-openai-123"},
		},
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	supervisorSystemctlRun = func(_ ...string) error {
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	info, err := os.Stat(supervisorSystemdServicePath())
	if err != nil {
		t.Fatalf("Stat(%q): %v", supervisorSystemdServicePath(), err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("systemd unit mode = %03o, want 600", got)
	}
}

func TestInstallSupervisorSystemdStartsInactiveService(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	tmuxHome(t)
	homeDir := os.Getenv("HOME")
	service := supervisorSystemdServiceName()

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(homeDir, ".gc", "supervisor.log"),
		GCHome:        filepath.Join(homeDir, ".gc"),
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "--user start "+service) {
		t.Fatalf("systemctl calls = %v, want start for inactive service", calls)
	}
	if strings.Contains(joined, "--user restart "+service) {
		t.Fatalf("systemctl calls = %v, should not restart inactive service", calls)
	}
}

func TestInstallSupervisorSystemdUsesIsolatedUnitNameForIsolatedGCHome(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	isolatedHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("GC_HOME", isolatedHome)

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(isolatedHome, "supervisor.log"),
		GCHome:        isolatedHome,
		XDGRuntimeDir: "",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}

	wantName := supervisorSystemdServiceName()
	if wantName == defaultSupervisorSystemdUnit {
		t.Fatalf("supervisorSystemdServiceName() = %q, want isolated unit name", wantName)
	}
	if !strings.HasPrefix(wantName, "gascity-supervisor-isolated-home-") {
		t.Fatalf("supervisorSystemdServiceName() = %q, want isolated-home-prefixed name", wantName)
	}
	wantPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", wantName)
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("Stat(%q): %v", wantPath, err)
	}
	defaultPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", "gascity-supervisor.service")
	if _, err := os.Stat(defaultPath); !os.IsNotExist(err) {
		t.Fatalf("default systemd unit %q should stay absent; err=%v", defaultPath, err)
	}

	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user enable " + wantName,
		"--user start " + wantName,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
	if strings.Contains(joined, "gascity-supervisor.service") {
		t.Fatalf("systemctl calls = %v, should not target the default unit when GC_HOME is isolated", calls)
	}
}

func TestUnloadSupervisorServiceSkipsDefaultUnitForIsolatedGCHome(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), "isolated-home"))
	logFile := installFakeSystemctl(t)

	defaultPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", "gascity-supervisor.service")
	if err := os.MkdirAll(filepath.Dir(defaultPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defaultPath, []byte("[Unit]\nDescription=test\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := unloadSupervisorService(); err != nil {
		t.Fatal(err)
	}

	if got := strings.TrimSpace(readCommandLog(t, logFile)); got != "" {
		t.Fatalf("unloadSupervisorService invoked systemctl for default unit under isolated GC_HOME: %q", got)
	}
}

func TestUnloadSupervisorServiceUsesIsolatedUnitWhenPresent(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(t.TempDir(), "isolated-home"))
	logFile := installFakeSystemctl(t)

	unitPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", supervisorSystemdServiceName())
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte("[Unit]\nDescription=test\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := unloadSupervisorService(); err != nil {
		t.Fatal(err)
	}

	got := strings.TrimSpace(readCommandLog(t, logFile))
	if !strings.Contains(got, "--user stop "+supervisorSystemdServiceName()) {
		t.Fatalf("systemctl log = %q, want isolated unit stop", got)
	}
	if strings.Contains(got, "--user stop gascity-supervisor.service") {
		t.Fatalf("systemctl log = %q, should not target the default unit", got)
	}
}

func TestUnloadSupervisorServiceStopsMatchingLegacyDefaultUnitForIsolatedGCHome(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	logFile := installFakeSystemctl(t)

	legacyPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", defaultSupervisorSystemdUnit)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := unloadSupervisorService(); err != nil {
		t.Fatal(err)
	}

	got := strings.TrimSpace(readCommandLog(t, logFile))
	if !strings.Contains(got, "--user stop "+defaultSupervisorSystemdUnit) {
		t.Fatalf("systemctl log = %q, want legacy default unit stop", got)
	}
}

func TestUnloadSupervisorServiceDarwinDisablesBootsOutAndVerifiesAbsent(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	path := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldLoaded := supervisorLaunchdLoaded
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorLaunchdLoaded = func(string) (bool, bool, string) { return false, true, "" }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorLaunchdLoaded = oldLoaded
	})

	if err := unloadSupervisorService(); err != nil {
		t.Fatalf("unloadSupervisorService returned error: %v", err)
	}
	if err := verifySupervisorServiceStopped(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("verifySupervisorServiceStopped returned error: %v", err)
	}

	target := supervisorLaunchdServiceTarget(supervisorLaunchdLabel())
	wantCalls := []string{
		"disable " + target,
		"bootout " + target,
	}
	if strings.Join(calls, "|") != strings.Join(wantCalls, "|") {
		t.Fatalf("launchctl calls = %v, want %v", calls, wantCalls)
	}
	if strings.Contains(strings.Join(calls, "|"), "unload "+path) {
		t.Fatalf("launchctl calls = %v, should not use legacy unload after bootout succeeds", calls)
	}
}

func TestUnloadSupervisorServiceDarwinWaitsThroughSIGTERMedUntilAbsent(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	path := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldLoaded := supervisorLaunchdLoaded
	oldTimeout := supervisorLaunchdStopTimeout
	oldPoll := supervisorLaunchdStopPollInterval
	var calls []string
	var checks int
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorLaunchdLoaded = func(label string) (bool, bool, string) {
		checks++
		if checks < 3 {
			return true, false, "state = SIGTERMed\npid = 4242\nlabel = " + label
		}
		return false, true, ""
	}
	supervisorLaunchdStopTimeout = time.Second
	supervisorLaunchdStopPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorLaunchdLoaded = oldLoaded
		supervisorLaunchdStopTimeout = oldTimeout
		supervisorLaunchdStopPollInterval = oldPoll
	})

	if err := unloadSupervisorService(); err != nil {
		t.Fatalf("unloadSupervisorService returned error: %v", err)
	}
	if checks != 0 {
		t.Fatalf("unloadSupervisorService probed launchd %d times, want the poll to stay in verifySupervisorServiceStopped", checks)
	}
	if err := verifySupervisorServiceStopped(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("verifySupervisorServiceStopped returned error: %v", err)
	}
	if checks < 3 {
		t.Fatalf("launchd loaded checks = %d, want polling through SIGTERMed", checks)
	}
	target := supervisorLaunchdServiceTarget(supervisorLaunchdLabel())
	wantCalls := []string{
		"disable " + target,
		"bootout " + target,
	}
	if strings.Join(calls, "|") != strings.Join(wantCalls, "|") {
		t.Fatalf("launchctl calls = %v, want %v", calls, wantCalls)
	}
}

func TestUnloadSupervisorServiceDarwinFailsWhenTargetStillLoaded(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	path := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldLoaded := supervisorLaunchdLoaded
	oldTimeout := supervisorLaunchdStopTimeout
	oldPoll := supervisorLaunchdStopPollInterval
	supervisorLaunchctlRun = func(_ ...string) error { return nil }
	supervisorLaunchdLoaded = func(label string) (bool, bool, string) {
		return true, false, "state = running\npid = 4242\nlabel = " + label
	}
	supervisorLaunchdStopTimeout = 5 * time.Millisecond
	supervisorLaunchdStopPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorLaunchdLoaded = oldLoaded
		supervisorLaunchdStopTimeout = oldTimeout
		supervisorLaunchdStopPollInterval = oldPoll
	})

	if err := unloadSupervisorService(); err != nil {
		t.Fatalf("unloadSupervisorService returned error: %v", err)
	}
	err := verifySupervisorServiceStopped(time.Now().Add(5 * time.Millisecond))
	if err == nil {
		t.Fatal("verifySupervisorServiceStopped returned nil, want loaded launchd target failure")
	}
	got := err.Error()
	for _, want := range []string{"launchd target", "still loaded", supervisorLaunchdLabel(), "pid = 4242"} {
		if !strings.Contains(got, want) {
			t.Fatalf("error = %q, want %q", got, want)
		}
	}
}

// TestVerifySupervisorServiceStoppedDarwinFailsWhenAbsenceUnconfirmed is the
// regression guard for the tri-state probe: a `launchctl print` that fails
// for an unrelated reason is not evidence the job is gone, so the absence
// postcondition must not pass on it.
func TestVerifySupervisorServiceStoppedDarwinFailsWhenAbsenceUnconfirmed(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	path := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldLoaded := supervisorLaunchdLoaded
	oldTimeout := supervisorLaunchdStopTimeout
	oldPoll := supervisorLaunchdStopPollInterval
	supervisorLaunchdLoaded = func(string) (bool, bool, string) {
		return false, false, "Bootstrap failed: 5: Input/output error"
	}
	supervisorLaunchdStopTimeout = 5 * time.Millisecond
	supervisorLaunchdStopPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorLaunchdLoaded = oldLoaded
		supervisorLaunchdStopTimeout = oldTimeout
		supervisorLaunchdStopPollInterval = oldPoll
	})

	err := verifySupervisorServiceStopped(time.Now().Add(5 * time.Millisecond))
	if err == nil {
		t.Fatal("verifySupervisorServiceStopped returned nil for an unknown probe result, want failure")
	}
	for _, want := range []string{"could not be confirmed unloaded", supervisorLaunchdLabel(), "Input/output error"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
}

// TestVerifySupervisorServiceStoppedDarwinHonorsShorterCallerDeadline pins
// that the absence poll returns by the caller's --wait-timeout deadline
// even when that deadline is shorter than supervisorLaunchdStopTimeout.
// The check shares the caller's budget; it must never silently extend it,
// which would make stop block past the documented timeout.
func TestVerifySupervisorServiceStoppedDarwinHonorsShorterCallerDeadline(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	path := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldLoaded := supervisorLaunchdLoaded
	oldTimeout := supervisorLaunchdStopTimeout
	oldPoll := supervisorLaunchdStopPollInterval
	supervisorLaunchdLoaded = func(label string) (bool, bool, string) {
		return true, false, "state = running\npid = 4242\nlabel = " + label
	}
	supervisorLaunchdStopTimeout = 45 * time.Second
	supervisorLaunchdStopPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorLaunchdLoaded = oldLoaded
		supervisorLaunchdStopTimeout = oldTimeout
		supervisorLaunchdStopPollInterval = oldPoll
	})

	callerBudget := 20 * time.Millisecond
	start := time.Now()
	err := verifySupervisorServiceStopped(start.Add(callerBudget))
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("verifySupervisorServiceStopped returned nil for a still-loaded target, want failure")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("absence poll took %s for a caller budget of %s, want it bounded by the caller deadline rather than supervisorLaunchdStopTimeout (%s)", elapsed, callerBudget, supervisorLaunchdStopTimeout)
	}
}

// stubExitError carries a process exit status the way *exec.ExitError
// does, so the exit-code branch of launchdPrintReportsNotFound is covered
// without spawning a subprocess.
type stubExitError struct{ code int }

func (e stubExitError) Error() string { return "exit status " + strconv.Itoa(e.code) }

func (e stubExitError) ExitCode() int { return e.code }

// TestLaunchdPrintReportsNotFound pins which `launchctl print` failures
// count as proof the service is absent. Anything else is "unknown".
func TestLaunchdPrintReportsNotFound(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		detail string
		want   bool
	}{
		{name: "not found message", err: errors.New("exit status 113"), detail: "Could not find service \"com.gastownhall.gc.supervisor\" in domain for login", want: true},
		{name: "permission denied", err: errors.New("exit status 1"), detail: "Operation not permitted"},
		{name: "no aqua session", err: errors.New("exit status 5"), detail: "Bootstrap failed: 5: Input/output error"},
		{name: "launchctl missing", err: errors.New("exec: \"launchctl\": executable file not found in $PATH")},
		{name: "exit status 113 without output", err: stubExitError{code: launchdPrintNotFoundExitCode}, want: true},
		{name: "other exit status without output", err: stubExitError{code: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := launchdPrintReportsNotFound(tc.err, tc.detail); got != tc.want {
				t.Fatalf("launchdPrintReportsNotFound(%v, %q) = %v, want %v", tc.err, tc.detail, got, tc.want)
			}
		})
	}
}

func TestUnloadSupervisorServiceDarwinReturnsLaunchctlFailures(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	path := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		switch args[0] {
		case "disable":
			return errors.New("disable denied")
		case "bootout":
			return errors.New("bootout denied")
		case "unload":
			return errors.New("unload denied")
		default:
			return nil
		}
	}
	t.Cleanup(func() { supervisorLaunchctlRun = oldRun })

	err := unloadSupervisorService()
	if err == nil {
		t.Fatal("unloadSupervisorService returned nil, want launchctl failure")
	}
	for _, want := range []string{"launchctl disable", "disable denied", "launchctl bootout", "bootout denied", "launchctl unload", "unload denied"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
	target := supervisorLaunchdServiceTarget(supervisorLaunchdLabel())
	wantCalls := []string{"disable " + target, "bootout " + target, "unload " + path}
	if strings.Join(calls, "|") != strings.Join(wantCalls, "|") {
		t.Fatalf("launchctl calls = %v, want %v", calls, wantCalls)
	}
}

func TestLegacySupervisorTargetsCurrentHomeLaunchdDecodesEscapedGC_HOME(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated&home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	if !legacySupervisorTargetsCurrentHome(legacyPath) {
		t.Fatalf("legacySupervisorTargetsCurrentHome(%q) = false, want true for escaped GC_HOME", legacyPath)
	}
}

func TestLegacySupervisorTargetsCurrentHomeRequiresExactSystemdGC_HOMEMatch(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content, err := renderSupervisorTemplate(supervisorSystemdTemplate, &supervisorServiceData{
		GCPath: "/tmp/gc",
		LogPath: filepath.Join(
			gcHome,
			"supervisor.log",
		),
		GCHome: filepath.Join(filepath.Dir(gcHome), filepath.Base(gcHome)+"-other"),
		Path:   "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	if legacySupervisorTargetsCurrentHome(legacyPath) {
		t.Fatalf("legacySupervisorTargetsCurrentHome(%q) = true, want false for non-exact GC_HOME match", legacyPath)
	}
}

func TestLegacySupervisorTargetsCurrentHomeMatchesEquivalentSystemdHomePaths(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	canonicalHome := filepath.Join(t.TempDir(), "isolated-home")
	if err := os.MkdirAll(canonicalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkHome := filepath.Join(t.TempDir(), "isolated-home-link")
	if err := os.Symlink(canonicalHome, symlinkHome); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", symlinkHome)

	legacyPath := legacySupervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content, err := renderSupervisorTemplate(supervisorSystemdTemplate, &supervisorServiceData{
		GCPath:   "/tmp/gc",
		LogPath:  filepath.Join(canonicalHome, "supervisor.log"),
		GCHome:   canonicalHome,
		Path:     "/usr/local/bin:/usr/bin:/bin",
		SafeName: sanitizeServiceName(filepath.Base(canonicalHome)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	if !legacySupervisorTargetsCurrentHome(legacyPath) {
		t.Fatalf("legacySupervisorTargetsCurrentHome(%q) = false, want true for equivalent GC_HOME paths", legacyPath)
	}
}

func TestInstallSupervisorSystemdRemovesMatchingLegacyDefaultUnitForIsolatedGCHome(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", defaultSupervisorSystemdUnit)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy systemd unit %q should be removed; err=%v", legacyPath, err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user stop " + defaultSupervisorSystemdUnit,
		"--user disable " + defaultSupervisorSystemdUnit,
		"--user enable " + supervisorSystemdServiceName(),
		"--user start " + supervisorSystemdServiceName(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorSystemdIgnoresLegacyStopDisableFailures(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	supervisorSystemctlRun = func(args ...string) error {
		if len(args) >= 3 && args[1] == "stop" && args[2] == defaultSupervisorSystemdUnit {
			return errors.New("legacy stop failed")
		}
		if len(args) >= 3 && args[1] == "disable" && args[2] == defaultSupervisorSystemdUnit {
			return errors.New("legacy disable failed")
		}
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy systemd unit %q should be removed despite stop/disable failures; err=%v", legacyPath, err)
	}
}

func TestInstallSupervisorSystemdKeepsLegacyUnitWhenNewServiceFails(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(args) >= 3 && args[1] == "start" && args[2] == supervisorSystemdServiceName() {
			return errors.New("new unit failed to start")
		}
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	currentPath := supervisorSystemdServicePath()
	if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
		t.Fatalf("new systemd unit %q should be removed during rollback; err=%v", currentPath, err)
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy systemd unit %q should remain after failed install; err=%v", legacyPath, err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user stop " + defaultSupervisorSystemdUnit,
		"--user start " + supervisorSystemdServiceName(),
		"--user disable " + supervisorSystemdServiceName(),
		"--user start " + defaultSupervisorSystemdUnit,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorSystemdKeepsLegacyUnitWhenEarlySetupFails(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	for _, tc := range []struct {
		name     string
		failVerb string
	}{
		{name: "daemon-reload", failVerb: "daemon-reload"},
		{name: "enable", failVerb: "enable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homeDir := t.TempDir()
			gcHome := filepath.Join(t.TempDir(), "isolated-home")
			t.Setenv("HOME", homeDir)
			t.Setenv("GC_HOME", gcHome)

			legacyPath := legacySupervisorSystemdServicePath()
			if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(legacyPath, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			data := &supervisorServiceData{
				GCPath:        "/tmp/gc-new",
				LogPath:       filepath.Join(gcHome, "supervisor.log"),
				GCHome:        gcHome,
				XDGRuntimeDir: "",
				LaunchdLabel:  supervisorLaunchdLabel(),
				Path:          "/usr/local/bin:/usr/bin:/bin",
			}

			oldRun := supervisorSystemctlRun
			oldActive := supervisorSystemctlActive
			var calls []string
			failed := false
			supervisorSystemctlRun = func(args ...string) error {
				call := strings.Join(args, " ")
				calls = append(calls, call)
				if !failed && len(args) >= 2 && args[1] == tc.failVerb {
					failed = true
					return errors.New("early setup failed")
				}
				return nil
			}
			supervisorSystemctlActive = func(_ string) bool {
				return false
			}
			t.Cleanup(func() {
				supervisorSystemctlRun = oldRun
				supervisorSystemctlActive = oldActive
			})

			var stdout, stderr bytes.Buffer
			if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
				t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
			}
			currentPath := supervisorSystemdServicePath()
			if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
				t.Fatalf("new systemd unit %q should be removed during rollback; err=%v", currentPath, err)
			}
			if _, err := os.Stat(legacyPath); err != nil {
				t.Fatalf("legacy systemd unit %q should remain after failed install; err=%v", legacyPath, err)
			}
			joined := strings.Join(calls, "\n")
			for _, notWant := range []string{
				"--user stop " + defaultSupervisorSystemdUnit,
				"--user start " + defaultSupervisorSystemdUnit,
			} {
				if strings.Contains(joined, notWant) {
					t.Fatalf("systemctl calls = %v, did not want %q before legacy unload", calls, notWant)
				}
			}
		})
	}
}

func TestInstallSupervisorSystemdRestoresPreviousCurrentUnitWhenUpdateFails(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentPath := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	oldContent := []byte("old isolated unit\n")
	if err := os.WriteFile(currentPath, oldContent, 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	startCalls := 0
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(args) >= 3 && args[1] == "start" && args[2] == supervisorSystemdServiceName() {
			startCalls++
			if startCalls == 1 {
				return errors.New("new unit failed to start")
			}
		}
		return nil
	}
	supervisorSystemctlActive = func(_ string) bool {
		return false
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	gotContent, err := os.ReadFile(currentPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", currentPath, err)
	}
	if !bytes.Equal(gotContent, oldContent) {
		t.Fatalf("restored systemd unit = %q, want original %q", gotContent, oldContent)
	}
	info, err := os.Stat(currentPath)
	if err != nil {
		t.Fatalf("Stat(%q): %v", currentPath, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("restored systemd unit mode = %03o, want 600", got)
	}
	if startCalls != 2 {
		t.Fatalf("systemctl start call count = %d, want 2 (failed install + rollback restore); calls=%v", startCalls, calls)
	}
}

func TestUninstallSupervisorSystemdRemovesMatchingLegacyDefaultUnitForIsolatedGCHome(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", supervisorSystemdServiceName())
	legacyPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", defaultSupervisorSystemdUnit)
	for _, path := range []string{currentPath, legacyPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	oldRun := supervisorSystemctlRun
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorSystemd(&supervisorServiceData{}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstallSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	for _, path := range []string{currentPath, legacyPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("systemd unit %q should be removed; err=%v", path, err)
		}
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user stop " + supervisorSystemdServiceName(),
		"--user disable " + supervisorSystemdServiceName(),
		"--user stop " + defaultSupervisorSystemdUnit,
		"--user disable " + defaultSupervisorSystemdUnit,
		"--user daemon-reload",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", calls, want)
		}
	}
}

func TestUninstallSupervisorSystemdIgnoresLegacyStopDisableFailures(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", supervisorSystemdServiceName())
	legacyPath := legacySupervisorSystemdServicePath()
	for _, path := range []string{currentPath, legacyPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("Environment=GC_HOME=\""+gcHome+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	oldRun := supervisorSystemctlRun
	supervisorSystemctlRun = func(args ...string) error {
		if len(args) >= 3 && args[1] == "stop" && args[2] == defaultSupervisorSystemdUnit {
			return errors.New("legacy stop failed")
		}
		if len(args) >= 3 && args[1] == "disable" && args[2] == defaultSupervisorSystemdUnit {
			return errors.New("legacy disable failed")
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorSystemd(&supervisorServiceData{}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstallSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	for _, path := range []string{currentPath, legacyPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("systemd unit %q should be removed despite legacy stop/disable failures; err=%v", path, err)
		}
	}
}

func TestUninstallSupervisorSystemdRefusesActiveServiceWithoutControlSocket(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := shortTempDir(t, "gc-home-")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	currentPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", supervisorSystemdServiceName())
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(currentPath), err)
	}
	if err := os.WriteFile(currentPath, []byte("current unit\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", currentPath, err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(service string) bool {
		return service == supervisorSystemdServiceName()
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorSystemd(&supervisorServiceData{}, &stdout, &stderr); code != 1 {
		t.Fatalf("uninstallSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); err != nil {
		t.Fatalf("active systemd unit %q should remain after guarded uninstall; err=%v", currentPath, err)
	}
	if len(calls) != 0 {
		t.Fatalf("systemctl calls = %v, want none when active service has no control socket", calls)
	}
	for _, want := range []string{"control socket is unavailable", "gc supervisor start"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
		}
	}
}

func TestUninstallSupervisorSystemdUsesControlSocketWhenServiceActive(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := shortTempDir(t, "gc-home-")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	currentPath := filepath.Join(homeDir, ".local", "share", "systemd", "user", supervisorSystemdServiceName())
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(currentPath), err)
	}
	if err := os.WriteFile(currentPath, []byte("current unit\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", currentPath, err)
	}

	var (
		mu                         sync.Mutex
		socketStopSeen             bool
		stopped                    bool
		systemctlStopBeforeSocket  bool
		systemctlDisableCurrentHit bool
	)
	sockPath := supervisorSocketPath()
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		switch cmd {
		case "ping":
			if stopped {
				return ""
			}
			return "4242\n"
		case "stop":
			socketStopSeen = true
			stopped = true
			return "ok\ndone:ok\n"
		}
		return ""
	})

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	supervisorSystemctlRun = func(args ...string) error {
		mu.Lock()
		defer mu.Unlock()
		if len(args) >= 3 && args[1] == "stop" && args[2] == supervisorSystemdServiceName() && !socketStopSeen {
			systemctlStopBeforeSocket = true
		}
		if len(args) >= 3 && args[1] == "disable" && args[2] == supervisorSystemdServiceName() {
			systemctlDisableCurrentHit = true
		}
		return nil
	}
	supervisorSystemctlActive = func(service string) bool {
		return service == supervisorSystemdServiceName()
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorSystemd(&supervisorServiceData{}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstallSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
		t.Fatalf("systemd unit %q should be removed; err=%v", currentPath, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if systemctlStopBeforeSocket {
		t.Fatal("uninstall stopped the systemd unit before requesting destructive socket shutdown")
	}
	if !socketStopSeen {
		t.Fatal("uninstall did not request shutdown through the supervisor control socket")
	}
	if !systemctlDisableCurrentHit {
		t.Fatal("uninstall did not disable the current systemd unit")
	}
}

func TestInstallSupervisorLaunchdRemovesMatchingLegacyDefaultPlistForIsolatedGCHome(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := filepath.Join(homeDir, "Library", "LaunchAgents", defaultSupervisorLaunchdLabel+".plist")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc-legacy",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(legacyContent), 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy launchd plist %q should be removed; err=%v", legacyPath, err)
	}
	joined := strings.Join(calls, "\n")
	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	for _, want := range []string{
		"unload " + legacyPath,
		"unload " + currentPath,
		"load " + currentPath,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorLaunchdWritesPrivatePlist(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	data := &supervisorServiceData{
		GCPath:       "/tmp/gc-new",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: supervisorLaunchdLabel(),
		Path:         "/usr/local/bin:/usr/bin:/bin",
		ExtraEnv: []supervisorServiceEnvVar{
			{Name: "OPENAI_API_KEY", Value: "sk-openai-123"},
		},
	}

	oldRun := supervisorLaunchctlRun
	supervisorLaunchctlRun = func(_ ...string) error {
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	path := supervisorLaunchdPlistPath()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%q): %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("launchd plist mode = %03o, want 600", got)
	}
}

func TestInstallSupervisorLaunchdEnablesAndKickstartsLoadedService(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	label := supervisorLaunchdLabel()
	data := &supervisorServiceData{
		GCPath:       "/tmp/gc-new",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: label,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}

	path := supervisorLaunchdPlistPath()
	target := "gui/" + strconv.Itoa(os.Getuid()) + "/" + label
	wantSequence := []string{
		"unload " + path,
		"enable " + target,
		"load " + path,
		"kickstart -p " + target,
	}
	last := -1
	for _, want := range wantSequence {
		idx := slices.Index(calls[last+1:], want)
		if idx < 0 {
			t.Fatalf("launchctl calls = %v, want %q after index %d", calls, want, last)
		}
		last += idx + 1
	}
}

func TestInstallSupervisorLaunchdIgnoresLegacyUnloadFailures(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc-legacy",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(legacyContent), 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorLaunchctlRun
	supervisorLaunchctlRun = func(args ...string) error {
		if len(args) == 2 && args[0] == "unload" && args[1] == legacyPath {
			return errors.New("legacy unload failed")
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy launchd plist %q should be removed despite unload failures; err=%v", legacyPath, err)
	}
}

func TestInstallSupervisorLaunchdKeepsLegacyPlistWhenNewServiceFails(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc-legacy",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(legacyContent), 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(args) == 2 && args[0] == "load" && args[1] == currentPath {
			return errors.New("new plist failed to load")
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
		t.Fatalf("new launchd plist %q should be removed during rollback; err=%v", currentPath, err)
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy launchd plist %q should remain after failed install; err=%v", legacyPath, err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"unload " + legacyPath,
		"load " + currentPath,
		"load " + legacyPath,
		"enable gui/" + strconv.Itoa(os.Getuid()) + "/" + defaultSupervisorLaunchdLabel,
		"kickstart -p gui/" + strconv.Itoa(os.Getuid()) + "/" + defaultSupervisorLaunchdLabel,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorLaunchdRestoresLegacyPlistWhenEnableFails(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc-legacy",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(legacyContent), 0o644); err != nil {
		t.Fatal(err)
	}

	label := supervisorLaunchdLabel()
	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  label,
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", label+".plist")
	currentTarget := "gui/" + strconv.Itoa(os.Getuid()) + "/" + label
	legacyTarget := "gui/" + strconv.Itoa(os.Getuid()) + "/" + defaultSupervisorLaunchdLabel
	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(args) == 2 && args[0] == "enable" && args[1] == currentTarget {
			return errors.New("new plist failed to enable")
		}
		if len(args) == 3 && args[0] == "kickstart" && args[2] == legacyTarget {
			return errors.New("legacy plist failed to restart")
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
		t.Fatalf("new launchd plist %q should be removed during rollback; err=%v", currentPath, err)
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy launchd plist %q should remain after failed install; err=%v", legacyPath, err)
	}
	if strings.Contains(stderr.String(), "rollback after launchctl failure") {
		t.Fatalf("stderr = %q, want rollback restart failure to be warning-only", stderr.String())
	}
	if !strings.Contains(stderr.String(), "warning: restoring launchd service: kickstart -p "+legacyTarget) {
		t.Fatalf("stderr = %q, want warning for best-effort legacy restart", stderr.String())
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"enable " + currentTarget,
		"load " + legacyPath,
		"enable " + legacyTarget,
		"kickstart -p " + legacyTarget,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorLaunchdRestoresLegacyPlistWhenKickstartFails(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	legacyPath := legacySupervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc-legacy",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: defaultSupervisorLaunchdLabel,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(legacyContent), 0o644); err != nil {
		t.Fatal(err)
	}

	label := supervisorLaunchdLabel()
	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  label,
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", label+".plist")
	currentTarget := "gui/" + strconv.Itoa(os.Getuid()) + "/" + label
	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(args) == 3 && args[0] == "kickstart" && args[2] == currentTarget {
			return errors.New("new plist failed to start")
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
		t.Fatalf("new launchd plist %q should be removed during rollback; err=%v", currentPath, err)
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy launchd plist %q should remain after failed install; err=%v", legacyPath, err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"kickstart -p " + currentTarget,
		"load " + legacyPath,
		"enable gui/" + strconv.Itoa(os.Getuid()) + "/" + defaultSupervisorLaunchdLabel,
		"kickstart -p gui/" + strconv.Itoa(os.Getuid()) + "/" + defaultSupervisorLaunchdLabel,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorLaunchdRestoresPreviousCurrentPlistWhenUpdateFails(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	oldContent := []byte("old isolated plist\n")
	if err := os.WriteFile(currentPath, oldContent, 0o644); err != nil {
		t.Fatal(err)
	}

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	label := supervisorLaunchdLabel()
	target := "gui/" + strconv.Itoa(os.Getuid()) + "/" + label
	oldRun := supervisorLaunchctlRun
	var calls []string
	loadCalls := 0
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if len(args) == 2 && args[0] == "load" && args[1] == currentPath {
			loadCalls++
			if loadCalls == 1 {
				return errors.New("new plist failed to load")
			}
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	gotContent, err := os.ReadFile(currentPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", currentPath, err)
	}
	if !bytes.Equal(gotContent, oldContent) {
		t.Fatalf("restored launchd plist = %q, want original %q", gotContent, oldContent)
	}
	info, err := os.Stat(currentPath)
	if err != nil {
		t.Fatalf("Stat(%q): %v", currentPath, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("restored launchd plist mode = %03o, want 600", got)
	}
	if loadCalls != 2 {
		t.Fatalf("launchctl load call count = %d, want 2 (failed install + rollback restore); calls=%v", loadCalls, calls)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"unload " + currentPath,
		"load " + currentPath,
		"enable " + target,
		"kickstart -p " + target,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestInstallSupervisorLaunchdSkipsReloadWhenUnchangedAndSupervisorAlive(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-same",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(currentPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorAliveHook = func() int { return 4242 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if len(calls) != 0 {
		t.Fatalf("launchctl calls = %v, want none for unchanged running service", calls)
	}
	if !strings.Contains(stdout.String(), "Installed launchd service: "+currentPath) {
		t.Fatalf("stdout = %q, want install confirmation for %s", stdout.String(), currentPath)
	}
}

func TestInstallSupervisorLaunchdReloadsWhenUnchangedButSupervisorStopped(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-same",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		LaunchdLabel:  supervisorLaunchdLabel(),
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(currentPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorAliveHook = func() int { return 0 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"unload " + currentPath,
		"load " + currentPath,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestUninstallSupervisorLaunchdRemovesMatchingLegacyDefaultPlistForIsolatedGCHome(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	legacyPath := filepath.Join(homeDir, "Library", "LaunchAgents", defaultSupervisorLaunchdLabel+".plist")
	for _, path := range []string{currentPath, legacyPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		label := supervisorLaunchdLabel()
		if path == legacyPath {
			label = defaultSupervisorLaunchdLabel
		}
		content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
			GCPath:       "/tmp/gc-legacy",
			LogPath:      filepath.Join(gcHome, "supervisor.log"),
			GCHome:       gcHome,
			LaunchdLabel: label,
			Path:         "/usr/local/bin:/usr/bin:/bin",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorLaunchd(&supervisorServiceData{}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstallSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	for _, path := range []string{currentPath, legacyPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("launchd plist %q should be removed; err=%v", path, err)
		}
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"unload " + currentPath,
		"disable gui/" + strconv.Itoa(os.Getuid()) + "/" + supervisorLaunchdLabel(),
		"unload " + legacyPath,
		"disable gui/" + strconv.Itoa(os.Getuid()) + "/" + defaultSupervisorLaunchdLabel,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
}

func TestUninstallSupervisorLaunchdUsesControlSocketWhenSupervisorRunning(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := shortTempDir(t, "gc-home-")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
		GCPath:       "/tmp/gc-current",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: supervisorLaunchdLabel(),
		Path:         "/usr/local/bin:/usr/bin:/bin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(currentPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu                 sync.Mutex
		socketStopSeen     bool
		stopped            bool
		unloadBeforeSocket bool
		launchdDisableSeen bool
	)
	sockPath := supervisorSocketPath()
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		switch cmd {
		case "ping":
			if stopped {
				return ""
			}
			return "4242\n"
		case "stop":
			socketStopSeen = true
			stopped = true
			return "ok\ndone:ok\n"
		}
		return ""
	})

	oldRun := supervisorLaunchctlRun
	supervisorLaunchctlRun = func(args ...string) error {
		mu.Lock()
		defer mu.Unlock()
		if len(args) == 2 && args[0] == "unload" && args[1] == currentPath && !socketStopSeen {
			unloadBeforeSocket = true
		}
		if len(args) == 2 && args[0] == "disable" && args[1] == supervisorLaunchdServiceTarget(supervisorLaunchdLabel()) {
			launchdDisableSeen = true
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorLaunchd(&supervisorServiceData{}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstallSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); !os.IsNotExist(err) {
		t.Fatalf("launchd plist %q should be removed; err=%v", currentPath, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if unloadBeforeSocket {
		t.Fatal("launchd uninstall unloaded the service before requesting destructive socket shutdown")
	}
	if !socketStopSeen {
		t.Fatal("launchd uninstall did not request shutdown through the supervisor control socket")
	}
	if !launchdDisableSeen {
		t.Fatal("launchd uninstall did not disable the current launchd service")
	}
}

func TestUninstallSupervisorLaunchdRefusesActiveServiceWithoutControlSocket(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := shortTempDir(t, "gc-home-")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(currentPath, []byte("current plist\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldActive := supervisorLaunchdActive
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorLaunchdActive = func(label string) bool {
		return label == supervisorLaunchdLabel()
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorLaunchdActive = oldActive
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorLaunchd(&supervisorServiceData{}, &stdout, &stderr); code != 1 {
		t.Fatalf("uninstallSupervisorLaunchd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(currentPath); err != nil {
		t.Fatalf("active launchd plist %q should remain after guarded uninstall; err=%v", currentPath, err)
	}
	if len(calls) != 0 {
		t.Fatalf("launchctl calls = %v, want none when active service has no control socket", calls)
	}
	for _, want := range []string{"launchd service", "control socket is unavailable", "gc supervisor start"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
		}
	}
}

func TestUninstallSupervisorLaunchdIgnoresLegacyUnloadFailures(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentPath := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	legacyPath := legacySupervisorLaunchdPlistPath()
	for _, path := range []string{currentPath, legacyPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		label := supervisorLaunchdLabel()
		if path == legacyPath {
			label = defaultSupervisorLaunchdLabel
		}
		content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &supervisorServiceData{
			GCPath:       "/tmp/gc-legacy",
			LogPath:      filepath.Join(gcHome, "supervisor.log"),
			GCHome:       gcHome,
			LaunchdLabel: label,
			Path:         "/usr/local/bin:/usr/bin:/bin",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	oldRun := supervisorLaunchctlRun
	supervisorLaunchctlRun = func(args ...string) error {
		if len(args) == 2 && args[0] == "unload" && args[1] == legacyPath {
			return errors.New("legacy unload failed")
		}
		return nil
	}
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
	})

	var stdout, stderr bytes.Buffer
	if code := uninstallSupervisorLaunchd(&supervisorServiceData{}, &stdout, &stderr); code != 0 {
		t.Fatalf("uninstallSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	for _, path := range []string{currentPath, legacyPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("launchd plist %q should be removed despite legacy unload failures; err=%v", path, err)
		}
	}
}

func TestDoSupervisorStartRejectsHomeOverride(t *testing.T) {
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skip("platform supervisor home override guard only applies on linux/darwin")
	}
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		t.Skip("user lookup home unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	var stdout, stderr bytes.Buffer
	if code := doSupervisorStart(&stdout, &stderr); code != 1 {
		t.Fatalf("doSupervisorStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("stderr = %q, want HOME override guidance", stderr.String())
	}
	if !strings.Contains(stderr.String(), lookup.HomeDir) {
		t.Fatalf("stderr = %q, want current home %q", stderr.String(), lookup.HomeDir)
	}
}

func TestDoSupervisorInstallRejectsHomeOverride(t *testing.T) {
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skip("platform supervisor home override guard only applies on linux/darwin")
	}
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		t.Skip("user lookup home unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	if code := doSupervisorInstall(&stdout, &stderr); code != 1 {
		t.Fatalf("doSupervisorInstall code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("stderr = %q, want HOME override guidance", stderr.String())
	}
	if !strings.Contains(stderr.String(), lookup.HomeDir) {
		t.Fatalf("stderr = %q, want current home %q", stderr.String(), lookup.HomeDir)
	}
}

func TestEnsureSupervisorRunningRejectsHomeOverride(t *testing.T) {
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skip("platform supervisor home override guard only applies on linux/darwin")
	}
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		t.Skip("user lookup home unavailable")
	}
	t.Setenv("HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	if code := ensureSupervisorRunning(&stdout, &stderr); code != 1 {
		t.Fatalf("ensureSupervisorRunning code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("stderr = %q, want HOME override guidance", stderr.String())
	}
	if !strings.Contains(stderr.String(), lookup.HomeDir) {
		t.Fatalf("stderr = %q, want current home %q", stderr.String(), lookup.HomeDir)
	}
}

// A supervisor that is already running needs no start, so a HOME override
// (which only blocks installing or starting a platform unit) must not make
// ensureSupervisorRunning fail. The shared-city pod runs gc with HOME on its
// volume, different from the passwd home, and `gc register` there reported
// "supervisor did not start" while the supervisor was serving the city.
func TestEnsureSupervisorRunningHomeOverrideAcceptsRunningSupervisor(t *testing.T) {
	requireHomeOverrideGuard(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv(supervisorIsolatedHomeEnv, "")

	oldAlive := supervisorAliveHook
	t.Cleanup(func() { supervisorAliveHook = oldAlive })
	supervisorAliveHook = func() int { return 4242 }

	var stdout, stderr bytes.Buffer
	if code := ensureSupervisorRunning(&stdout, &stderr); code != 0 {
		t.Fatalf("ensureSupervisorRunning code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want nothing for an already-running supervisor", stderr.String())
	}
}

// requireHomeOverrideGuard skips unless the platform HOME guard applies here.
func requireHomeOverrideGuard(t *testing.T) {
	t.Helper()
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skip("platform supervisor home override guard only applies on linux/darwin")
	}
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		t.Skip("user lookup home unavailable")
	}
}

// An isolated run (a test harness giving gc a throwaway HOME beside its own
// GC_HOME) opts in with GC_SUPERVISOR_ISOLATED_HOME=1. ensureSupervisorRunning
// must then bare-start the supervisor rather than refuse, and must never write
// a platform service unit under the throwaway HOME.
func TestEnsureSupervisorRunningIsolatedHomeSkipsPlatformInstall(t *testing.T) {
	requireHomeOverrideGuard(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv(supervisorIsolatedHomeEnv, "1")

	oldAlive := supervisorAliveHook
	t.Cleanup(func() { supervisorAliveHook = oldAlive })
	supervisorAliveHook = func() int { return 4242 }

	var stdout, stderr bytes.Buffer
	if code := ensureSupervisorRunning(&stdout, &stderr); code != 0 {
		t.Fatalf("ensureSupervisorRunning code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "HOME override") {
		t.Fatalf("stderr = %q, want no HOME override refusal under %s=1", stderr.String(), supervisorIsolatedHomeEnv)
	}
	for _, dir := range []string{
		filepath.Join(home, ".config", "systemd"),
		filepath.Join(home, "Library", "LaunchAgents"),
	} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("platform service dir %q exists under the isolated HOME (err=%v); an isolated run must not install a platform unit", dir, err)
		}
	}
}

// The opt-in admits a bare start only; it never lets gc install a platform
// unit, which the service manager would run under the real HOME.
func TestDoSupervisorInstallRejectsHomeOverrideEvenWhenIsolated(t *testing.T) {
	requireHomeOverrideGuard(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv(supervisorIsolatedHomeEnv, "1")

	var stdout, stderr bytes.Buffer
	if code := doSupervisorInstall(&stdout, &stderr); code != 1 {
		t.Fatalf("doSupervisorInstall code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("stderr = %q, want HOME override guidance", stderr.String())
	}
}

// seedSupervisorServiceUnit writes a gc-owned platform unit at the path this
// platform's uninstall would remove, derived from the current (test) HOME, and
// returns that path.
func seedSupervisorServiceUnit(t *testing.T) string {
	t.Helper()
	path := supervisorSystemdServicePath()
	if goruntime.GOOS == "darwin" {
		path = supervisorLaunchdPlistPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("Environment=GC_HOME=\""+os.Getenv("GC_HOME")+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// uninstall resolves the unit path from $HOME, so under an overridden HOME it
// would look in the wrong place and report success while the real unit,
// installed under the real HOME, stays enabled. It must refuse instead, and
// must not reach the platform uninstall at all.
func TestDoSupervisorUninstallRejectsHomeOverride(t *testing.T) {
	requireHomeOverrideGuard(t)
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	unit := seedSupervisorServiceUnit(t)

	var systemctlCalls, launchctlCalls []string
	oldSystemctl, oldLaunchctl := supervisorSystemctlRun, supervisorLaunchctlRun
	supervisorSystemctlRun = func(args ...string) error {
		systemctlCalls = append(systemctlCalls, strings.Join(args, " "))
		return nil
	}
	supervisorLaunchctlRun = func(args ...string) error {
		launchctlCalls = append(launchctlCalls, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() {
		supervisorSystemctlRun, supervisorLaunchctlRun = oldSystemctl, oldLaunchctl
	})

	var stdout, stderr bytes.Buffer
	if code := doSupervisorUninstall(&stdout, &stderr); code != 1 {
		t.Fatalf("doSupervisorUninstall code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if !strings.HasPrefix(stderr.String(), "gc supervisor uninstall: ") {
		t.Fatalf("stderr = %q, want a 'gc supervisor uninstall:' refusal", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("stderr = %q, want HOME override guidance", stderr.String())
	}
	if !strings.Contains(stderr.String(), lookup.HomeDir) {
		t.Fatalf("stderr = %q, want current home %q", stderr.String(), lookup.HomeDir)
	}
	if len(systemctlCalls) != 0 || len(launchctlCalls) != 0 {
		t.Fatalf("service manager reached under a HOME override: systemctl=%q launchctl=%q", systemctlCalls, launchctlCalls)
	}
	if _, err := os.Stat(unit); err != nil {
		t.Fatalf("unit %q must survive a refused uninstall; stat err=%v", unit, err)
	}
}

// The refusal comes after the delegated-mode warning, so a delegated operator
// still sees why gc's own service files are left alone.
func TestDoSupervisorUninstallHomeOverrideKeepsDelegationWarning(t *testing.T) {
	requireHomeOverrideGuard(t)
	if goruntime.GOOS != "linux" {
		t.Skip("systemd delegation only applies on linux")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	setDelegationEnvForTest(t, "gascity-prod.service", "")

	var stdout, stderr bytes.Buffer
	if code := doSupervisorUninstall(&stdout, &stderr); code != 1 {
		t.Fatalf("doSupervisorUninstall code = %d, want 1; stderr=%q", code, stderr.String())
	}
	warning := strings.Index(stderr.String(), "does not touch the delegated unit")
	refusal := strings.Index(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs")
	if warning < 0 || refusal < 0 || warning > refusal {
		t.Fatalf("stderr = %q, want the delegation warning, then the HOME override refusal", stderr.String())
	}
}

// The opt-in requires an explicit GC_HOME: without one, supervisor state would
// land in the throwaway HOME's default ~/.gc with nothing tying the run to an
// isolated installation.
func TestDoSupervisorStartIsolatedHomeRequiresGCHome(t *testing.T) {
	requireHomeOverrideGuard(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv(supervisorIsolatedHomeEnv, "1")

	var stdout, stderr bytes.Buffer
	if code := doSupervisorStart(&stdout, &stderr); code != 1 {
		t.Fatalf("doSupervisorStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("stderr = %q, want HOME override guidance", stderr.String())
	}
}

// The opt-in admits a bare start beside a GC_HOME of the run's own: the
// HOME override no longer blocks `gc supervisor start`.
func TestBareSupervisorHomeOverrideErrorAdmitsIsolatedGCHome(t *testing.T) {
	requireHomeOverrideGuard(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv(supervisorIsolatedHomeEnv, "1")

	if msg, blocked := bareSupervisorHomeOverrideError(); blocked {
		t.Fatalf("bareSupervisorHomeOverrideError() blocked = true (%q), want an isolated run admitted", msg)
	}
}

// GC_HOME naming the operator's default ~/.gc is not isolation: under the
// throwaway HOME, gc would resolve its lock and socket under that ~/.gc rather
// than $XDG_RUNTIME_DIR/gc, miss the operator's running supervisor, and start
// a second one over the same cities.toml registry.
func TestBareSupervisorHomeOverrideErrorRejectsHostDefaultGCHome(t *testing.T) {
	requireHomeOverrideGuard(t)
	lookup, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", filepath.Join(lookup.HomeDir, ".gc"))
	t.Setenv(supervisorIsolatedHomeEnv, "1")

	if supervisorIsolatedHome() {
		t.Fatal("supervisorIsolatedHome() = true with GC_HOME at the operator's default ~/.gc, want false")
	}
	msg, blocked := bareSupervisorHomeOverrideError()
	if !blocked {
		t.Fatal("bareSupervisorHomeOverrideError() blocked = false with GC_HOME at the operator's default ~/.gc, want true")
	}
	if !strings.Contains(msg, "Keep HOME unchanged and use GC_HOME for isolated runs") {
		t.Fatalf("msg = %q, want HOME override guidance", msg)
	}
}

func TestWaitForSupervisorReadyUsesHookedTimeout(t *testing.T) {
	oldAlive := supervisorAliveHook
	oldTimeout := supervisorReadyTimeout
	oldPoll := supervisorReadyPollInterval
	calls := 0
	supervisorAliveHook = func() int {
		calls++
		if calls < 4 {
			return 0
		}
		return 4242
	}
	supervisorReadyTimeout = 25 * time.Millisecond
	supervisorReadyPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorReadyTimeout = oldTimeout
		supervisorReadyPollInterval = oldPoll
	})

	var stderr bytes.Buffer
	if code := waitForSupervisorReady(&stderr); code != 0 {
		t.Fatalf("waitForSupervisorReady code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if calls < 4 {
		t.Fatalf("supervisorAliveHook called %d times, want at least 4", calls)
	}
}

func TestWaitForSupervisorReadySucceedsWhenAlreadyReadyEvenWithZeroTimeout(t *testing.T) {
	oldAlive := supervisorAliveHook
	oldTimeout := supervisorReadyTimeout
	oldPoll := supervisorReadyPollInterval
	supervisorAliveHook = func() int { return 4242 }
	supervisorReadyTimeout = 0
	supervisorReadyPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorReadyTimeout = oldTimeout
		supervisorReadyPollInterval = oldPoll
	})

	var stderr bytes.Buffer
	if code := waitForSupervisorReady(&stderr); code != 0 {
		t.Fatalf("waitForSupervisorReady code = %d, want 0; stderr=%q", code, stderr.String())
	}
}

// pinRealHome points HOME at the invoking user's passwd home for the duration
// of the test.
//
// A non-delegated `gc supervisor start` deliberately refuses to run when HOME
// is overridden (platformSupervisorHomeOverrideError) because the platform
// supervisor requires the real HOME. That guard is production behavior and must
// not be weakened. Any test that drives a non-delegated start therefore has to
// present the real HOME, or it trips the guard instead of exercising the
// behavior under test — deterministically, in every harness that isolates
// itself with a custom HOME (CI sandboxes, agent worktrees).
//
// Isolate supervisor state with GC_HOME, never by overriding HOME.
func pinRealHome(t *testing.T) {
	t.Helper()
	lu, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lu.HomeDir) == "" {
		return
	}
	t.Setenv("HOME", lu.HomeDir)
}

func TestDoSupervisorStartAlreadyRunning(t *testing.T) {
	pinRealHome(t) // before the already-running check
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	lock, err := acquireSupervisorLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close() //nolint:errcheck // test cleanup
	// A lock holder that never answers on the control socket is waited for
	// (ga-96smfk.85) only as long as the readiness budget.
	oldTimeout := supervisorReadyTimeout
	supervisorReadyTimeout = 50 * time.Millisecond
	t.Cleanup(func() { supervisorReadyTimeout = oldTimeout })

	var stdout, stderr bytes.Buffer
	code := doSupervisorStart(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("doSupervisorStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "already running") {
		t.Fatalf("stderr = %q, want already running message", stderr.String())
	}
}

func TestDoSupervisorStartDetectsSupervisorOnFallbackSocket(t *testing.T) {
	pinRealHome(t) // before the already-running check
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		if cmd == "ping" {
			return "4242\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := doSupervisorStart(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("doSupervisorStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "already running") {
		t.Fatalf("stderr = %q, want already running message", stderr.String())
	}
}

func TestRunSupervisorRejectsSupervisorOnFallbackSocket(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		if cmd == "ping" {
			return "4242\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "already running") {
		t.Fatalf("stderr = %q, want already running message", stderr.String())
	}
}

func TestRunSupervisorSIGTERMPreservesSessionsEndToEnd(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("HOME", filepath.Dir(gcHome))
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("GC_BEADS", "file")
	t.Setenv(supervisorPreserveSessionsOnSignalEnv, "1")

	if err := os.WriteFile(supervisor.ConfigPath(), []byte("[supervisor]\nport = "+freeLoopbackPort(t)+"\npatrol_interval = \"10m\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	sigChReady := make(chan chan<- os.Signal, 1)
	oldSignalNotify := supervisorSignalNotify
	supervisorSignalNotify = func(c chan<- os.Signal, _ ...os.Signal) {
		sigChReady <- c
	}
	t.Cleanup(func() {
		supervisorSignalNotify = oldSignalNotify
	})

	var stdout, stderr lockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- runSupervisor(&stdout, &stderr)
	}()

	var sigCh chan<- os.Signal
	select {
	case sigCh = <-sigChReady:
	case <-time.After(hangBudget):
		t.Fatalf("timed out waiting for supervisor signal hook; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	deadline := time.Now().Add(hangBudget)
	for time.Now().Before(deadline) && !strings.Contains(stdout.String(), "Launching city 'bright-lights'") {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(stdout.String(), "Launching city 'bright-lights'") {
		t.Fatalf("timed out waiting for city launch; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	sigCh <- syscall.SIGTERM

	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-done:
			return true
		default:
			return false
		}
	}, "runSupervisor exiting after SIGTERM")
	if code != 0 {
		t.Fatalf("runSupervisor code = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	got := stdout.String()
	for _, want := range []string{
		"Preserving city '" + cityPath + "' sessions for re-adoption...",
		"Preserving agent sessions for supervisor re-adoption.",
		"City '" + cityPath + "' preserved.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout = %q, want %q; stderr=%q", got, want, stderr.String())
		}
	}
	if strings.Contains(got, "Stopping city 'bright-lights'") {
		t.Fatalf("stdout = %q, should use preserve-mode shutdown for SIGTERM", got)
	}
}

func TestRunSupervisorFailsWhenAPIPortUnavailable(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close() //nolint:errcheck

	port := lis.Addr().(*net.TCPAddr).Port
	cfg := []byte("[supervisor]\nport = " + strconv.Itoa(port) + "\n")
	if err := os.WriteFile(supervisor.ConfigPath(), cfg, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "api: listen") {
		t.Fatalf("stderr = %q, want API listen failure", stderr.String())
	}
}

// TestRunSupervisorPortCollisionWithForeignHTTPBinderFallsThroughToExit1
// covers the /health gate's discrimination case that the bare-listener test
// above cannot: a binder that DOES speak HTTP on the shared port but is not
// a gc supervisor (no {"status":"ok"} payload). EADDRINUSE alone must not be
// treated as proof of a duplicate gc supervisor — only a positive /health
// identification does (gc-r0k40, MAJOR-B).
func TestRunSupervisorPortCollisionWithForeignHTTPBinderFallsThroughToExit1(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"hello":"world"}`) //nolint:errcheck
	}))
	defer foreign.Close()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(foreign.URL, "http://"))
	if err != nil {
		t.Fatalf("split foreign server addr: %v", err)
	}
	cfg := []byte("[supervisor]\nport = " + port + "\n")
	if err := os.WriteFile(supervisor.ConfigPath(), cfg, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1 (foreign binder, not a duplicate); stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "api: listen") {
		t.Fatalf("stderr = %q, want API listen failure", stderr.String())
	}
}

// TestRunSupervisorPortCollisionWithRespondingGCSupervisorExitsDuplicate
// covers the true-duplicate case: the binder on the shared port answers
// /health like a gc supervisor, so runSupervisor must take the exit-3
// duplicate path (gc-r0k40, MAJOR-B).
func TestRunSupervisorPortCollisionWithRespondingGCSupervisorExitsDuplicate(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"ok","version":"1.2.3","build_id":"deadbeef"}`) //nolint:errcheck
	}))
	defer other.Close()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(other.URL, "http://"))
	if err != nil {
		t.Fatalf("split other server addr: %v", err)
	}
	cfg := []byte("[supervisor]\nport = " + port + "\n")
	if err := os.WriteFile(supervisor.ConfigPath(), cfg, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != supervisorExitCodePortInUse {
		t.Fatalf("runSupervisor code = %d, want %d (duplicate gc supervisor); stderr=%q", code, supervisorExitCodePortInUse, stderr.String())
	}
	if !strings.Contains(stderr.String(), "already in use") {
		t.Fatalf("stderr = %q, want port-in-use message", stderr.String())
	}
}

func TestControllerStatusForSupervisorManagedCity(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	dir := t.TempDir()
	cityPath := filepath.Join(dir, "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	oldAlive := supervisorAliveHook
	oldRunning := supervisorCityRunningHook
	supervisorAliveHook = func() int { return 4242 }
	supervisorCityRunningHook = func(string) (bool, string, bool) { return true, "", true }
	defer func() {
		supervisorAliveHook = oldAlive
		supervisorCityRunningHook = oldRunning
	}()

	ctrl := controllerStatusForCity(cityPath)
	if !ctrl.Running || ctrl.PID != 4242 || ctrl.Mode != "supervisor" {
		t.Fatalf("controller status = %+v, want running supervisor PID", ctrl)
	}
}

func TestSupervisorCityAPIClientRequiresRunning(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	oldAlive := supervisorAliveHook
	oldRunning := supervisorCityRunningHook
	supervisorAliveHook = func() int { return 4242 }
	supervisorCityRunningHook = func(string) (bool, string, bool) { return false, "", true }
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorCityRunningHook = oldRunning
	})

	if client := supervisorCityAPIClient(cityPath); client != nil {
		t.Fatalf("supervisorCityAPIClient(%q) = %#v, want nil for stopped city", cityPath, client)
	}
}

func TestCityRegistryReportsRunningOnlyAfterStartup(t *testing.T) {
	cs := &controllerState{}
	mc := &managedCity{
		cr:     &CityRuntime{cityName: "bright-lights", cs: cs},
		name:   "bright-lights",
		status: "adopting_sessions",
	}
	reg := newCityRegistry()
	reg.Add("/city", mc)

	cities := reg.ListCities()
	if len(cities) != 1 || cities[0].Running {
		t.Fatalf("ListCities before startup = %+v, want one stopped city", cities)
	}
	if cities[0].Status != "adopting_sessions" {
		t.Fatalf("ListCities before startup Status = %q, want adopting_sessions", cities[0].Status)
	}
	if got := reg.CityState("bright-lights"); got != nil {
		t.Fatalf("CityState before startup = %#v, want nil", got)
	}

	reg.UpdateCallback("/city", func(m *managedCity) {
		m.started = true
	})
	cities = reg.ListCities()
	if len(cities) != 1 || !cities[0].Running {
		t.Fatalf("ListCities after startup = %+v, want one running city", cities)
	}
	if cities[0].Status != "" {
		t.Fatalf("ListCities after startup Status = %q, want empty", cities[0].Status)
	}
	if got := reg.CityState("bright-lights"); got != cs {
		t.Fatalf("CityState after startup = %#v, want controller state", got)
	}
}

func TestDeleteManagedCityIfCurrentKeepsReplacementCity(t *testing.T) {
	oldCity := &managedCity{name: "bright-lights"}
	newCity := &managedCity{name: "bright-lights"}
	cities := map[string]*managedCity{"/city": newCity}

	if deleted := deleteManagedCityIfCurrent(cities, "/city", oldCity); deleted {
		t.Fatal("deleteManagedCityIfCurrent returned true for stale city pointer")
	}
	if got := cities["/city"]; got != newCity {
		t.Fatalf("city at /city = %#v, want replacement city %#v", got, newCity)
	}
}

func TestDeleteManagedCityIfCurrentRemovesMatchingCity(t *testing.T) {
	current := &managedCity{name: "bright-lights"}
	cities := map[string]*managedCity{"/city": current}

	if deleted := deleteManagedCityIfCurrent(cities, "/city", current); !deleted {
		t.Fatal("deleteManagedCityIfCurrent returned false, want true")
	}
	if _, ok := cities["/city"]; ok {
		t.Fatalf("cities still contains /city after delete: %#v", cities["/city"])
	}
}

func TestControllerAliveNoSocket(t *testing.T) {
	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := controllerAlive(dir); got != 0 {
		t.Fatalf("controllerAlive = %d, want 0", got)
	}
}

func TestStartHiddenLegacyFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := newStartCmd(&stdout, &stderr)

	for _, name := range []string{"foreground", "controller", "file", "no-strict"} {
		flag := cmd.Flags().Lookup(name)
		if flag == nil {
			t.Fatalf("missing %s flag", name)
		}
		if !flag.Hidden {
			t.Fatalf("%s flag should be hidden", name)
		}
	}

	if flag := cmd.Flags().Lookup("dry-run"); flag == nil || flag.Hidden {
		t.Fatal("dry-run flag should remain visible")
	}
}

func TestDoStartRequiresInitializedCity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doStart([]string{dir}, false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "not in a city directory") {
		t.Fatalf("stderr = %q, want city-directory error", stderr.String())
	}
	if !strings.Contains(stderr.String(), `gc init `+dir) {
		t.Fatalf("stderr = %q, want init guidance", stderr.String())
	}
}

func TestDoStartForegroundRejectsSupervisorManagedCity(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doStart([]string{cityPath}, true, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "registered with the supervisor") {
		t.Fatalf("stderr = %q, want supervisor registration error", stderr.String())
	}
}

func TestDoStartRejectsStandaloneOnlyFlagsUnderSupervisor(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldExtraConfigFiles := extraConfigFiles
	oldNoStrictMode := noStrictMode
	extraConfigFiles = []string{"override.toml"}
	noStrictMode = true
	t.Cleanup(func() {
		extraConfigFiles = oldExtraConfigFiles
		noStrictMode = oldNoStrictMode
	})

	var stdout, stderr bytes.Buffer
	code := doStart([]string{cityPath}, false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doStart code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "only apply to the legacy standalone controller") {
		t.Fatalf("stderr = %q, want standalone-flag rejection", stderr.String())
	}
}

func TestStopManagedCityForcesCleanupAfterTimeout(t *testing.T) {
	cityPath := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	closer := &closerSpy{}
	forceStop := &atomic.Bool{}
	mc := &managedCity{
		name:   "bright-lights",
		cancel: func() {},
		done:   make(chan struct{}),
		closer: closer,
		cr: &CityRuntime{
			cfg: &config.City{
				Session: config.SessionConfig{StartupTimeout: "20ms"},
				Daemon: config.DaemonConfig{
					ShutdownTimeout:   "20ms",
					DriftDrainTimeout: "20ms",
				},
			},
			sp:                runtime.NewFake(),
			rec:               events.Discard,
			stdout:            io.Discard,
			stderr:            io.Discard,
			forceStopShutdown: forceStop,
		},
	}

	var stderr bytes.Buffer
	start := time.Now()
	err := stopManagedCity(mc, cityPath, &stderr)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("stopManagedCity took %s, want bounded timeout", elapsed)
	}
	if err == nil {
		t.Fatal("stopManagedCity err = nil, want non-nil because city never exited")
	}
	if !strings.Contains(err.Error(), "did not exit") {
		t.Fatalf("stopManagedCity err = %q, want 'did not exit' detail", err.Error())
	}
	if !strings.Contains(stderr.String(), "did not exit within") {
		t.Fatalf("stderr = %q, want forced-timeout warning", stderr.String())
	}
	if !closer.closed {
		t.Fatal("expected closer to be closed after forced cleanup")
	}
	if !forceStop.Load() {
		t.Fatal("expected forced cleanup to request force-stop shutdown")
	}

	ops := readOpLog(t, logFile)
	assertSingleStopWithBenignNoise(t, ops)
}

func TestStopManagedCityAllowsForcedShutdownToUnwind(t *testing.T) {
	cityPath := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	done := make(chan struct{})
	time.AfterFunc(60*time.Millisecond, func() {
		close(done)
	})
	closer := &closerSpy{}
	forceStop := &atomic.Bool{}
	mc := &managedCity{
		name:   "bright-lights",
		cancel: func() {},
		done:   done,
		closer: closer,
		cr: &CityRuntime{
			cfg: &config.City{
				Daemon: config.DaemonConfig{
					ShutdownTimeout: "20ms",
				},
			},
			sp:                runtime.NewFake(),
			rec:               events.Discard,
			stdout:            io.Discard,
			stderr:            io.Discard,
			forceStopShutdown: forceStop,
		},
	}

	var stderr bytes.Buffer
	err := stopManagedCity(mc, cityPath, &stderr)
	if err != nil {
		t.Fatalf("stopManagedCity: %v; stderr=%q", err, stderr.String())
	}
	if !forceStop.Load() {
		t.Fatal("expected forced cleanup to request force-stop shutdown")
	}
	if !closer.closed {
		t.Fatal("expected closer to be closed after forced cleanup")
	}
	if strings.Contains(stderr.String(), "after forced shutdown") {
		t.Fatalf("stderr = %q, want no forced-shutdown timeout", stderr.String())
	}

	ops := readOpLog(t, logFile)
	assertSingleStopWithBenignNoise(t, ops)
}

func TestStopManagedCityDoesNotUseStartupOrDriftTimeouts(t *testing.T) {
	cityPath := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	closer := &closerSpy{}
	mc := &managedCity{
		name:   "bright-lights",
		cancel: func() {},
		done:   make(chan struct{}),
		closer: closer,
		cr: &CityRuntime{
			cfg: &config.City{
				Session: config.SessionConfig{StartupTimeout: "3m"},
				Daemon: config.DaemonConfig{
					ShutdownTimeout:   "20ms",
					DriftDrainTimeout: "2m",
				},
			},
			sp:     runtime.NewFake(),
			rec:    events.Discard,
			stdout: io.Discard,
			stderr: io.Discard,
		},
	}

	var stderr bytes.Buffer
	start := time.Now()
	err := stopManagedCity(mc, cityPath, &stderr)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("stopManagedCity took %s, want shutdown-timeout bound", elapsed)
	}
	if err == nil {
		t.Fatal("stopManagedCity err = nil, want non-nil because city never exited")
	}
	if !strings.Contains(stderr.String(), "20ms") {
		t.Fatalf("stderr = %q, want shutdown-timeout warning", stderr.String())
	}
	if !closer.closed {
		t.Fatal("expected closer to be closed after forced cleanup")
	}

	ops := readOpLog(t, logFile)
	assertSingleStopWithBenignNoise(t, ops)
}

// hangingListProvider holds ListRunning until the test releases it. This
// simulates a dependency without a context that outlives the shutdown budget,
// while allowing the shutdown goroutine to finish during test cleanup.
type hangingListProvider struct {
	runtime.Provider
	entered *atomic.Bool
	release <-chan struct{}
}

func (p hangingListProvider) ListRunning(string) ([]string, error) {
	p.entered.Store(true)
	<-p.release
	return nil, nil
}

func TestStopManagedCityBoundsForcedShutdownWhenRuntimeHangs(t *testing.T) {
	cityPath := t.TempDir()
	// Provider subprocess shutdown is covered by TestStopManagedCityForcesCleanupAfterTimeout.
	// This proof owns the composition of the grace and forced-runtime timers.
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	synctest.Test(t, func(t *testing.T) {
		entered := &atomic.Bool{}
		release := make(chan struct{})
		defer close(release)
		closer := &closerSpy{}
		forceStop := &atomic.Bool{}
		mc := &managedCity{
			name:   "bright-lights",
			cancel: func() {},
			done:   make(chan struct{}), // never closes: city never exits on its own
			closer: closer,
			cr: &CityRuntime{
				cfg: &config.City{
					Daemon: config.DaemonConfig{
						ShutdownTimeout: "20ms",
					},
				},
				sp: hangingListProvider{
					Provider: runtime.NewFake(),
					entered:  entered,
					release:  release,
				},
				rec:               events.Discard,
				stdout:            io.Discard,
				stderr:            io.Discard,
				forceStopShutdown: forceStop,
			},
		}

		var stderr bytes.Buffer
		start := time.Now()
		err := stopManagedCity(mc, cityPath, &stderr)
		// ShutdownTimeout is 20ms, so the forced-stop timeout (5x) is
		// 100ms. Fake time must advance by exactly grace + forced, even
		// though neither shutdown nor mc.done completes. Waiting the
		// forced budget twice advances to 220ms and fails this assertion.
		if elapsed := time.Since(start); elapsed != 120*time.Millisecond {
			t.Fatalf("stopManagedCity advanced fake time by %s, want grace+forced = 120ms", elapsed)
		}
		if !entered.Load() {
			t.Fatal("expected shutdown to reach the hanging runtime ListRunning call")
		}
		if err == nil {
			t.Fatal("stopManagedCity err = nil, want non-nil because city never exited and shutdown hung")
		}
		if !strings.Contains(err.Error(), "did not exit") {
			t.Fatalf("stopManagedCity err = %q, want 'did not exit' detail", err.Error())
		}
		if !forceStop.Load() {
			t.Fatal("expected forced cleanup to request force-stop shutdown")
		}
		if !closer.closed {
			t.Fatal("expected closer to be closed even though CityRuntime.shutdown never returned")
		}
	})
}

func TestCityRuntimeShutdownPreservesSessionsWhenRequested(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "agent-one", runtime.Config{}); err != nil {
		t.Fatalf("Start(agent-one): %v", err)
	}
	cr := &CityRuntime{
		cfg: &config.City{
			Daemon: config.DaemonConfig{ShutdownTimeout: "20ms"},
		},
		sp:     sp,
		rec:    events.Discard,
		stdout: io.Discard,
		stderr: io.Discard,
	}
	cr.preserveSessionsOnShutdown()

	cr.shutdown()

	running, err := sp.ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	if !slices.Contains(running, "agent-one") {
		t.Fatalf("running sessions = %v, want agent-one preserved", running)
	}
	for _, call := range sp.Calls {
		if call.Method == "Interrupt" || call.Method == "Stop" {
			t.Fatalf("preserve-mode shutdown called %s for %q; calls=%v", call.Method, call.Name, sp.Calls)
		}
	}
}

func TestCityRuntimeShutdownPreserveModeRecordsTrace(t *testing.T) {
	cityPath := t.TempDir()
	cr := &CityRuntime{
		cityPath: cityPath,
		cityName: "bright-lights",
		cfg: &config.City{
			Daemon: config.DaemonConfig{ShutdownTimeout: "20ms"},
		},
		sp:     runtime.NewFake(),
		rec:    events.Discard,
		stdout: io.Discard,
		stderr: io.Discard,
		trace:  newSessionReconcilerTraceManager(cityPath, "bright-lights", io.Discard),
	}
	cr.preserveSessionsOnShutdown()

	cr.shutdown()

	records, err := ReadTraceRecords(traceCityRuntimeDir(cityPath), TraceFilter{})
	if err != nil {
		t.Fatalf("ReadTraceRecords: %v", err)
	}
	if !slices.ContainsFunc(records, func(record SessionReconcilerTraceRecord) bool {
		return record.RecordType == TraceRecordCycleResult &&
			record.Fields["mode"] == "preserve_sessions" &&
			record.Fields["city_name"] == "bright-lights" &&
			record.Fields["reason"] == "supervisor_shutdown_preserve_mode"
	}) {
		t.Fatalf("trace records missing preserve shutdown cycle result: %#v", records)
	}
}

func TestStopManagedCityPreservingSessionsSkipsBeadsProviderShutdown(t *testing.T) {
	cityPath := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	closer := &closerSpy{}
	done := make(chan struct{})
	canceled := false
	mc := &managedCity{
		name: "bright-lights",
		cancel: func() {
			canceled = true
			close(done)
		},
		done:   done,
		closer: closer,
		cr: &CityRuntime{
			cfg: &config.City{
				Daemon: config.DaemonConfig{ShutdownTimeout: "20ms"},
			},
			sp:     runtime.NewFake(),
			rec:    events.Discard,
			stdout: io.Discard,
			stderr: io.Discard,
		},
	}

	if err := stopManagedCityPreservingSessions(mc, cityPath, io.Discard); err != nil {
		t.Fatalf("stopManagedCityPreservingSessions: %v", err)
	}
	if !canceled {
		t.Fatal("expected city context to be canceled so the CityRuntime goroutine can exit")
	}
	if !closer.closed {
		t.Fatal("expected recorder closer to be closed after preserve-mode teardown")
	}
	if ops := readOpLog(t, logFile); len(ops) != 0 {
		t.Fatalf("beads provider ops = %v, want none in preserve mode", ops)
	}
}

// preserveModeShutdownMessage is printed by CityRuntime.shutdown only after
// its workspace services have finished closing.
const preserveModeShutdownMessage = "Preserving agent sessions for supervisor re-adoption."

// closeDoneOnPreserveMessageWriter is the CityRuntime stdout for the
// preserve-mode shutdown tests. The preserve-mode message is the last thing
// shutdown prints, after svc.Close has returned, which is the point where a
// real city goroutine would return and close mc.done. Closing done there ends
// the stop call's tail wait on the shutdown actually completing rather than on
// a wall-clock deadline, and the lock makes the captured text safe to read
// while an abandoned shutdown goroutine is still writing.
type closeDoneOnPreserveMessageWriter struct {
	lockedBuffer
	done chan struct{}
	once sync.Once
}

func (w *closeDoneOnPreserveMessageWriter) Write(p []byte) (int, error) {
	n, err := w.lockedBuffer.Write(p)
	if strings.Contains(w.String(), preserveModeShutdownMessage) {
		w.once.Do(func() { close(w.done) })
	}
	return n, err
}

// gatedCloseService is a workspace service whose Close parks on a gate the
// test controls. It holds the service in "stopping" for exactly as long as a
// test needs, so the test rendezvouses with the shutdown lifecycle instead of
// racing a real process's exit time.
type gatedCloseService struct {
	closeEntered chan struct{}
	releaseClose chan struct{}
	enterOnce    sync.Once
}

func newGatedCloseService() *gatedCloseService {
	return &gatedCloseService{
		closeEntered: make(chan struct{}),
		releaseClose: make(chan struct{}),
	}
}

func (s *gatedCloseService) Status() workspacesvc.Status {
	return workspacesvc.Status{State: "ready", LocalState: "ready"}
}

func (s *gatedCloseService) HandleHTTP(http.ResponseWriter, *http.Request, string) bool {
	return false
}

func (s *gatedCloseService) Tick(context.Context, time.Time) {}

func (s *gatedCloseService) Close() error {
	s.enterOnce.Do(func() { close(s.closeEntered) })
	<-s.releaseClose
	return nil
}

// gatedCloseServiceConfig registers svc as the workflow contract named after
// the test and returns the service config that selects it. The workspacesvc
// registry has no unregister, so the entry stays for the life of the test
// binary; the contract name is unique to the test and nothing else selects it.
func gatedCloseServiceConfig(t *testing.T, svc *gatedCloseService) config.Service {
	t.Helper()
	contract := "cmd-gc-test.gated-close." + t.Name()
	workspacesvc.RegisterWorkflowContract(contract, func(workspacesvc.RuntimeContext, config.Service) (workspacesvc.Instance, error) {
		return svc, nil
	})
	return config.Service{
		Name:     "bridge",
		Kind:     "workflow",
		Workflow: config.ServiceWorkflowConfig{Contract: contract},
	}
}

// newPreserveShutdownCity builds a managedCity whose runtime owns one workspace
// service and whose city goroutine never exits on its own, so the stop call has
// to force the runtime shutdown after shutdownTimeout. The caller owns done.
func newPreserveShutdownCity(t *testing.T, shutdownTimeout string, svc config.Service, stdout io.Writer, done chan struct{}) *managedCity {
	t.Helper()
	cityPath := t.TempDir()
	cr := &CityRuntime{
		cityPath: cityPath,
		cityName: "bright-lights",
		cfg: &config.City{
			Daemon:   config.DaemonConfig{ShutdownTimeout: shutdownTimeout},
			Services: []config.Service{svc},
		},
		sp:     runtime.NewFake(),
		rec:    events.Discard,
		stdout: stdout,
		stderr: io.Discard,
	}
	cr.svc = workspacesvc.NewManager(&serviceRuntime{cr: cr})
	if err := cr.svc.Reload(); err != nil {
		t.Fatalf("service Reload: %v", err)
	}
	if status := requireServiceStatus(t, cr, svc.Name); status.LocalState != "ready" {
		t.Fatalf("service %s local_state = %q, want ready; status=%#v", svc.Name, status.LocalState, status)
	}
	return &managedCity{
		name:   "bright-lights",
		cancel: func() {},
		done:   done,
		cr:     cr,
	}
}

func requireServiceStatus(t *testing.T, cr *CityRuntime, name string) workspacesvc.Status {
	t.Helper()
	status, ok := cr.svc.Get(name)
	if !ok {
		t.Fatalf("service %s missing from runtime service manager", name)
	}
	return status
}

// The stop call spends its whole grace period before forcing the runtime
// shutdown (mc.done only closes once the forced shutdown finishes), so the
// forced budget of 5x this timeout is spent entirely on the wait under test.
// The gate is released only after the test has seen the service stopping and
// the stop call still waiting, and the stop call ends when shutdown prints its
// final message, so no assertion depends on how long Close takes.
func TestStopManagedCityPreservingSessionsWaitsForRuntimeShutdownOnTimeout(t *testing.T) {
	gate := newGatedCloseService()
	done := make(chan struct{})
	stdout := &closeDoneOnPreserveMessageWriter{done: done}
	var stderr lockedBuffer
	mc := newPreserveShutdownCity(t, "500ms", gatedCloseServiceConfig(t, gate), stdout, done)

	stopErr := make(chan error, 1)
	go func() { stopErr <- stopManagedCityPreservingSessions(mc, mc.cr.cityPath, &stderr) }()

	select {
	case <-gate.closeEntered:
	case err := <-stopErr:
		t.Fatalf("stop returned before the forced runtime shutdown closed the service; err=%v stderr=%q", err, stderr.String())
	case <-time.After(hangBudget):
		t.Fatalf("forced runtime shutdown did not reach service Close within the hang budget (%s)", hangBudget)
	}
	if status := requireServiceStatus(t, mc.cr, "bridge"); status.LocalState != "stopping" {
		t.Fatalf("service bridge local_state = %q while Close is in flight, want stopping; status=%#v", status.LocalState, status)
	}
	select {
	case err := <-stopErr:
		t.Fatalf("stop returned while the service Close was still in flight; err=%v", err)
	default:
	}

	close(gate.releaseClose)
	select {
	case err := <-stopErr:
		if err != nil {
			t.Fatalf("stopManagedCityPreservingSessions error = %v, want nil once the forced shutdown finished", err)
		}
	case <-time.After(hangBudget):
		t.Fatalf("stop did not return within the hang budget (%s) after the service Close finished", hangBudget)
	}
	if status := requireServiceStatus(t, mc.cr, "bridge"); status.LocalState != "stopped" {
		t.Fatalf("service bridge local_state = %q, want stopped after preserve-mode shutdown wait; status=%#v", status.LocalState, status)
	}
	if want := "did not exit within 500ms after preserve-mode cancel"; !strings.Contains(stderr.String(), want) {
		t.Fatalf("stderr = %q, want it to report the grace period expiring (%q)", stderr.String(), want)
	}
	if !strings.Contains(stdout.String(), preserveModeShutdownMessage) {
		t.Fatalf("runtime stdout = %q, want preserve-mode shutdown message", stdout.String())
	}
}

// A service Close that never returns must not turn the stop call into an
// unbounded wait: the call gives up at the forced-stop budget with a timeout
// error and leaves the service stopping. Close is gated for the whole call and
// released only by cleanup, so nothing here depends on timing beyond the call
// returning at all.
func TestStopManagedCityPreservingSessionsBoundsRuntimeShutdownWait(t *testing.T) {
	gate := newGatedCloseService()
	t.Cleanup(func() { close(gate.releaseClose) })
	done := make(chan struct{})
	mc := newPreserveShutdownCity(t, "20ms", gatedCloseServiceConfig(t, gate), io.Discard, done)

	stopErr := make(chan error, 1)
	go func() { stopErr <- stopManagedCityPreservingSessions(mc, mc.cr.cityPath, io.Discard) }()

	select {
	case err := <-stopErr:
		if err == nil {
			t.Fatal("stopManagedCityPreservingSessions error = nil, want timeout error while service Close is wedged")
		}
	case <-time.After(hangBudget):
		t.Fatalf("stop did not give up within the hang budget (%s); the runtime shutdown wait is unbounded", hangBudget)
	}
	select {
	case <-gate.closeEntered:
	case <-time.After(hangBudget):
		t.Fatalf("forced runtime shutdown did not reach service Close within the hang budget (%s)", hangBudget)
	}
	if status := requireServiceStatus(t, mc.cr, "bridge"); status.LocalState != "stopping" {
		t.Fatalf("service bridge local_state = %q while Close is wedged, want stopping; status=%#v", status.LocalState, status)
	}
}

// Real-process composition proof: the same stop path against an actual
// proxy_process service. The forced-stop budget is 5x the shutdown timeout and
// a proxy process Close allows 2s (proxyProcessShutdownWait) before SIGKILL, so
// a 1s timeout gives the process 5s to go away, enough for the slowest Close
// under scheduler load. The stop call ends when shutdown finishes, so the budget
// is headroom, not a wait.
func TestStopManagedCityPreservingSessionsStopsProxyProcessServiceOnTimeout(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("proxy process service shutdown uses process groups on linux")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not in PATH")
	}
	serviceScript := filepath.Join(t.TempDir(), "service.sh")
	if err := os.WriteFile(serviceScript, []byte(`#!/usr/bin/env python3
import os
import signal
import socket
import sys

sock_path = os.environ["GC_SERVICE_SOCKET"]
try:
    os.unlink(sock_path)
except FileNotFoundError:
    pass

def stop(_signum, _frame):
    sys.exit(0)

signal.signal(signal.SIGTERM, stop)
listener = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
listener.bind(sock_path)
listener.listen(1)
while True:
    conn, _ = listener.accept()
    conn.close()
`), 0o755); err != nil {
		t.Fatalf("WriteFile(service script): %v", err)
	}
	done := make(chan struct{})
	stdout := &closeDoneOnPreserveMessageWriter{done: done}
	var stderr lockedBuffer
	mc := newPreserveShutdownCity(t, "1s", config.Service{
		Name: "bridge",
		Kind: "proxy_process",
		Process: config.ServiceProcessConfig{
			Command: []string{serviceScript},
		},
	}, stdout, done)

	stopErr := make(chan error, 1)
	go func() { stopErr <- stopManagedCityPreservingSessions(mc, mc.cr.cityPath, &stderr) }()

	select {
	case err := <-stopErr:
		if err != nil {
			t.Fatalf("stopManagedCityPreservingSessions error = %v, want nil once the forced shutdown finished; stderr=%q", err, stderr.String())
		}
	case <-time.After(hangBudget):
		t.Fatalf("stop did not return within the hang budget (%s)", hangBudget)
	}
	if status := requireServiceStatus(t, mc.cr, "bridge"); status.LocalState != "stopped" {
		t.Fatalf("service bridge local_state = %q, want stopped after preserve-mode shutdown wait; status=%#v", status.LocalState, status)
	}
	if want := "did not exit within 1s after preserve-mode cancel"; !strings.Contains(stderr.String(), want) {
		t.Fatalf("stderr = %q, want it to report the grace period expiring (%q)", stderr.String(), want)
	}
	if !strings.Contains(stdout.String(), preserveModeShutdownMessage) {
		t.Fatalf("runtime stdout = %q, want preserve-mode shutdown message", stdout.String())
	}
}

func TestShutdownSupervisorCitiesPreserveSessions(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "agent-one", runtime.Config{}); err != nil {
		t.Fatalf("Start(agent-one): %v", err)
	}
	done := make(chan struct{})
	mc := &managedCity{
		name: "bright-lights",
		cancel: func() {
			close(done)
		},
		done: done,
		cr: &CityRuntime{
			cfg: &config.City{Daemon: config.DaemonConfig{ShutdownTimeout: "20ms"}},
			sp:  sp, rec: events.Discard, stdout: io.Discard, stderr: io.Discard,
		},
	}
	if err := stopManagedCityPreservingSessions(mc, t.TempDir(), io.Discard); err != nil {
		t.Fatalf("stopManagedCityPreservingSessions: %v", err)
	}
	mc.cr.shutdown()
	running, err := sp.ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	if !slices.Contains(running, "agent-one") {
		t.Fatalf("running sessions = %v, want agent-one preserved", running)
	}
}

func TestSupervisorShutdownControllerDestructiveRequestIsSticky(t *testing.T) {
	tests := []struct {
		name     string
		requests []supervisorShutdownMode
		want     bool
	}{
		{name: "no request", want: false},
		{name: "preserve only", requests: []supervisorShutdownMode{supervisorShutdownPreserveSessions}, want: true},
		{name: "destructive only", requests: []supervisorShutdownMode{supervisorShutdownDestructive}, want: false},
		{name: "destructive then preserve", requests: []supervisorShutdownMode{supervisorShutdownDestructive, supervisorShutdownPreserveSessions}, want: false},
		{name: "preserve then destructive", requests: []supervisorShutdownMode{supervisorShutdownPreserveSessions, supervisorShutdownDestructive}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctl := newSupervisorShutdownController()
			for _, req := range tt.requests {
				ctl.request(req)
			}
			if got := ctl.preservesSessions(); got != tt.want {
				t.Fatalf("preservesSessions() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSupervisorShutdownControllerSettlesLateDestructiveRequest(t *testing.T) {
	ctl := newSupervisorShutdownController()
	ctl.request(supervisorShutdownPreserveSessions)

	go func() {
		time.Sleep(10 * time.Millisecond)
		ctl.request(supervisorShutdownDestructive)
	}()

	if got := ctl.preservesSessionsAfterSettle(200 * time.Millisecond); got {
		t.Fatal("preservesSessionsAfterSettle() = true, want false after late destructive request")
	}
}

func TestSupervisorSignalLoopKeepsLateDestructiveEscalationUntilShutdownDone(t *testing.T) {
	t.Setenv(supervisorPreserveSessionsOnSignalEnv, "1")
	sigCh := make(chan os.Signal, 2)
	done := make(chan struct{})
	shutdownStarted := make(chan struct{})
	var shutdownStartedOnce sync.Once
	ctl := newSupervisorShutdownController()

	go supervisorSignalLoop(sigCh, done, func(mode supervisorShutdownMode, _ shutdownTrigger) bool {
		repeatedDestructive := ctl.request(mode)
		if !repeatedDestructive {
			shutdownStartedOnce.Do(func() { close(shutdownStarted) })
		}
		return repeatedDestructive
	}, func() {}, io.Discard)

	sigCh <- syscall.SIGTERM
	awaitClose(t, shutdownStarted, "preserve shutdown request")
	sigCh <- syscall.SIGINT
	defer close(done)

	if got := ctl.preservesSessionsAfterSettle(200 * time.Millisecond); got {
		t.Fatal("preservesSessionsAfterSettle() = true, want false after late SIGINT escalation")
	}
}

// TestSupervisorSignalLoopRecordsSignalAttribution ensures the signal
// loop forwards the triggering signal name to requestShutdown so the
// supervisor can log/emit it. Without this attribution, a graceful
// exit via SIGTERM/SIGINT leaves no forensic trail (see gc-exue3).
func TestSupervisorSignalLoopRecordsSignalAttribution(t *testing.T) {
	sigCh := make(chan os.Signal, 1)
	done := make(chan struct{})
	defer close(done)

	gotMode := make(chan supervisorShutdownMode, 1)
	gotTrigger := make(chan shutdownTrigger, 1)
	go supervisorSignalLoop(sigCh, done, func(mode supervisorShutdownMode, trigger shutdownTrigger) bool {
		gotMode <- mode
		gotTrigger <- trigger
		return false
	}, func() {}, io.Discard)

	sigCh <- syscall.SIGTERM
	var mode supervisorShutdownMode
	awaitCond(t, func() bool {
		select {
		case mode = <-gotMode:
			return true
		default:
			return false
		}
	}, "shutdown request after SIGTERM")
	if mode != supervisorShutdownDestructive {
		t.Fatalf("mode = %v, want destructive (SIGTERM without preserve env)", mode)
	}
	trigger := <-gotTrigger
	if trigger.Source != "signal" {
		t.Errorf("trigger.Source = %q, want %q", trigger.Source, "signal")
	}
	if trigger.Signal == "" {
		t.Error("trigger.Signal is empty; want non-empty signal name (e.g. \"terminated\")")
	}
}

func TestRequestSupervisorShutdownRecordsBreadcrumbAndEvent(t *testing.T) {
	var stderr bytes.Buffer
	rec := events.NewFake()
	ctl := newSupervisorShutdownController()
	ctx, cancel := context.WithCancel(context.Background())

	requestSupervisorShutdown(&stderr, rec, ctl, cancel, supervisorShutdownPreserveSessions, shutdownTrigger{
		Source: "signal",
		Signal: "terminated",
	})

	wantLine := "gc supervisor: shutdown requested: source=signal signal=\"terminated\" client=\"\" mode=preserve_sessions\n"
	if got := stderr.String(); got != wantLine {
		t.Fatalf("stderr = %q, want %q", got, wantLine)
	}
	if !ctl.preservesSessions() {
		t.Fatal("shutdown controller did not record preserve-sessions mode")
	}
	awaitClose(t, ctx.Done(), "shutdown cancel to be called")

	if len(rec.Events) != 1 {
		t.Fatalf("recorded events = %d, want 1", len(rec.Events))
	}
	event := rec.Events[0]
	if event.Type != events.SupervisorShutdownRequested {
		t.Fatalf("event.Type = %q, want %q", event.Type, events.SupervisorShutdownRequested)
	}
	if event.Actor != "supervisor" {
		t.Fatalf("event.Actor = %q, want %q", event.Actor, "supervisor")
	}
	if event.Subject != "supervisor" {
		t.Fatalf("event.Subject = %q, want %q", event.Subject, "supervisor")
	}
	var payload api.SupervisorShutdownPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal payload: %v", err)
	}
	if payload.Source != "signal" || payload.Signal != "terminated" || payload.ClientAddr != "" || payload.Mode != "preserve_sessions" {
		t.Fatalf("payload = %+v, want signal/terminated/empty/preserve_sessions", payload)
	}
}

func TestRequestSupervisorShutdownWithoutRecorderStillLogsAndCancels(t *testing.T) {
	var stderr bytes.Buffer
	ctl := newSupervisorShutdownController()
	ctx, cancel := context.WithCancel(context.Background())

	requestSupervisorShutdown(&stderr, nil, ctl, cancel, supervisorShutdownDestructive, shutdownTrigger{
		Source:     "socket_stop",
		ClientAddr: "pipe",
	})

	wantLine := "gc supervisor: shutdown requested: source=socket_stop signal=\"\" client=\"pipe\" mode=destructive\n"
	if got := stderr.String(); got != wantLine {
		t.Fatalf("stderr = %q, want %q", got, wantLine)
	}
	if ctl.preservesSessions() {
		t.Fatal("shutdown controller recorded preserve-sessions mode for destructive shutdown")
	}
	awaitClose(t, ctx.Done(), "shutdown cancel to be called")
}

// TestHandleSupervisorConnStopRecordsSocketAttribution ensures the
// socket "stop" handler forwards a socket_stop trigger to
// requestShutdown so future silent exits via the controller socket
// have an attributable cause in supervisor.log.
func TestHandleSupervisorConnStopRecordsSocketAttribution(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close() //nolint:errcheck
	defer server.Close() //nolint:errcheck

	gotMode := make(chan supervisorShutdownMode, 1)
	gotTrigger := make(chan shutdownTrigger, 1)
	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		handleSupervisorConn(server, func(mode supervisorShutdownMode, trigger shutdownTrigger) bool {
			gotMode <- mode
			gotTrigger <- trigger
			return false
		}, nil, nil)
	}()

	if _, err := client.Write([]byte("stop\n")); err != nil {
		t.Fatalf("Write(stop): %v", err)
	}
	var mode supervisorShutdownMode
	awaitCond(t, func() bool {
		select {
		case mode = <-gotMode:
			return true
		default:
			return false
		}
	}, "shutdown request after socket stop")
	if mode != supervisorShutdownDestructive {
		t.Fatalf("mode = %v, want destructive (socket stop is always destructive)", mode)
	}
	trigger := <-gotTrigger
	if trigger.Source != "socket_stop" {
		t.Errorf("trigger.Source = %q, want %q", trigger.Source, "socket_stop")
	}
	if trigger.ClientAddr == "" {
		t.Error("trigger.ClientAddr is empty; want non-empty peer address")
	}
	ack := make([]byte, len("ok\n"))
	client.SetReadDeadline(time.Now().Add(time.Second)) //nolint:errcheck
	if _, err := io.ReadFull(client, ack); err != nil {
		t.Fatalf("ReadFull(ok): %v", err)
	}
	if string(ack) != "ok\n" {
		t.Fatalf("ack = %q, want %q", string(ack), "ok\n")
	}
	awaitClose(t, handlerDone, "socket handler to exit")
}

func TestSupervisorShutdownModeNameHandlesKnownAndUnknownModes(t *testing.T) {
	tests := []struct {
		name string
		mode supervisorShutdownMode
		want string
	}{
		{name: "preserve", mode: supervisorShutdownPreserveSessions, want: "preserve_sessions"},
		{name: "destructive", mode: supervisorShutdownDestructive, want: "destructive"},
		{name: "none", mode: supervisorShutdownNone, want: "unknown"},
		{name: "future", mode: supervisorShutdownMode(99), want: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := supervisorShutdownModeName(tt.mode); got != tt.want {
				t.Fatalf("supervisorShutdownModeName(%v) = %q, want %q", tt.mode, got, tt.want)
			}
		})
	}
}

func TestSupervisorShutdownExitCode(t *testing.T) {
	tests := []struct {
		name    string
		shutErr error
		want    int
	}{
		{name: "clean shutdown exits cleanly", want: 0},
		{name: "shutdown errors fail", shutErr: errors.New("city failed to stop"), want: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := supervisorShutdownExitCode(tt.shutErr); got != tt.want {
				t.Fatalf("supervisorShutdownExitCode(%v) = %d, want %d", tt.shutErr, got, tt.want)
			}
		})
	}
}

func TestSupervisorShutdownModeForSignalPreservesOnlySIGTERMWhenConfigured(t *testing.T) {
	t.Setenv(supervisorPreserveSessionsOnSignalEnv, "1")
	if got := supervisorShutdownModeForSignal(syscall.SIGTERM); got != supervisorShutdownPreserveSessions {
		t.Fatalf("SIGTERM shutdown mode = %v, want preserve", got)
	}
	if got := supervisorShutdownModeForSignal(syscall.SIGINT); got != supervisorShutdownDestructive {
		t.Fatalf("SIGINT shutdown mode = %v, want destructive", got)
	}
}

// installHardExitHook replaces supervisorHardExit with a test hook that
// records the exit code and signals via the returned channel instead of
// terminating the test process. Restores the original on cleanup.
func installHardExitHook(t *testing.T) <-chan int {
	t.Helper()
	calls := make(chan int, 1)
	prev := supervisorHardExit
	supervisorHardExit = func(_ io.Writer, code int) {
		select {
		case calls <- code:
		default:
		}
	}
	t.Cleanup(func() { supervisorHardExit = prev })
	return calls
}

func recordingShutdownRequester(ctl *supervisorShutdownController, shutdowns chan<- supervisorShutdownMode) func(supervisorShutdownMode, shutdownTrigger) bool {
	return func(mode supervisorShutdownMode, _ shutdownTrigger) bool {
		repeatedDestructive := ctl.request(mode)
		if !repeatedDestructive {
			shutdowns <- mode
		}
		return repeatedDestructive
	}
}

func TestSupervisorSignalLoopHardExitsOnSecondDestructiveSignal(t *testing.T) {
	hardExitCalls := installHardExitHook(t)

	sigCh := make(chan os.Signal, 2)
	done := make(chan struct{})
	shutdowns := make(chan supervisorShutdownMode, 4)
	ctl := newSupervisorShutdownController()

	go supervisorSignalLoop(sigCh, done, recordingShutdownRequester(ctl, shutdowns), func() {}, io.Discard)
	defer close(done)

	sigCh <- syscall.SIGTERM
	var mode supervisorShutdownMode
	awaitCond(t, func() bool {
		select {
		case mode = <-shutdowns:
			return true
		default:
			return false
		}
	}, "first SIGTERM to trigger requestShutdown")
	if mode != supervisorShutdownDestructive {
		t.Fatalf("first signal mode = %v, want destructive", mode)
	}
	select {
	case code := <-hardExitCalls:
		t.Fatalf("hard exit fired after only one destructive signal, code=%d", code)
	case <-time.After(50 * time.Millisecond):
	}

	sigCh <- syscall.SIGTERM
	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-hardExitCalls:
			return true
		default:
			return false
		}
	}, "second SIGTERM to trigger hard exit")
	if code != supervisorHardExitCodeRepeatedShutdown {
		t.Fatalf("hard exit code = %d, want %d", code, supervisorHardExitCodeRepeatedShutdown)
	}
	select {
	case mode := <-shutdowns:
		t.Fatalf("second SIGTERM should hard-exit before calling requestShutdown; got mode %v", mode)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSupervisorSignalLoopHardExitsAfterSocketShutdownThenDestructiveSignal(t *testing.T) {
	hardExitCalls := installHardExitHook(t)
	ctl := newSupervisorShutdownController()
	ctl.request(supervisorShutdownDestructive)

	sigCh := make(chan os.Signal, 1)
	done := make(chan struct{})
	shutdowns := make(chan supervisorShutdownMode, 1)

	go supervisorSignalLoop(sigCh, done, recordingShutdownRequester(ctl, shutdowns), func() {}, io.Discard)
	defer close(done)

	sigCh <- syscall.SIGTERM
	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-hardExitCalls:
			return true
		default:
			return false
		}
	}, "SIGTERM after socket shutdown to trigger hard exit")
	if code != supervisorHardExitCodeRepeatedShutdown {
		t.Fatalf("hard exit code = %d, want %d", code, supervisorHardExitCodeRepeatedShutdown)
	}
	select {
	case mode := <-shutdowns:
		t.Fatalf("SIGTERM after socket shutdown should hard-exit before calling requestShutdown; got mode %v", mode)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSupervisorSignalLoopHardExitsOnDestructiveAfterPreserveEscalation(t *testing.T) {
	t.Setenv(supervisorPreserveSessionsOnSignalEnv, "1")
	hardExitCalls := installHardExitHook(t)

	sigCh := make(chan os.Signal, 3)
	done := make(chan struct{})
	shutdowns := make(chan supervisorShutdownMode, 4)
	ctl := newSupervisorShutdownController()

	go supervisorSignalLoop(sigCh, done, recordingShutdownRequester(ctl, shutdowns), func() {}, io.Discard)
	defer close(done)

	sigCh <- syscall.SIGTERM
	var mode supervisorShutdownMode
	awaitCond(t, func() bool {
		select {
		case mode = <-shutdowns:
			return true
		default:
			return false
		}
	}, "first SIGTERM to trigger requestShutdown")
	if mode != supervisorShutdownPreserveSessions {
		t.Fatalf("first signal mode = %v, want preserve", mode)
	}

	sigCh <- syscall.SIGINT
	awaitCond(t, func() bool {
		select {
		case mode = <-shutdowns:
			return true
		default:
			return false
		}
	}, "SIGINT escalation to trigger requestShutdown")
	if mode != supervisorShutdownDestructive {
		t.Fatalf("escalation mode = %v, want destructive", mode)
	}
	select {
	case code := <-hardExitCalls:
		t.Fatalf("hard exit fired during normal preserve→destructive escalation, code=%d", code)
	case <-time.After(50 * time.Millisecond):
	}

	sigCh <- syscall.SIGINT
	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-hardExitCalls:
			return true
		default:
			return false
		}
	}, "second destructive signal after escalation to trigger hard exit")
	if code != supervisorHardExitCodeRepeatedShutdown {
		t.Fatalf("hard exit code = %d, want %d", code, supervisorHardExitCodeRepeatedShutdown)
	}
}

func TestSupervisorSignalLoopSIGHUPDoesNotCountTowardHardExit(t *testing.T) {
	hardExitCalls := installHardExitHook(t)

	sigCh := make(chan os.Signal, 4)
	done := make(chan struct{})
	shutdowns := make(chan supervisorShutdownMode, 4)
	reconciles := make(chan struct{}, 4)
	ctl := newSupervisorShutdownController()

	go supervisorSignalLoop(sigCh, done, recordingShutdownRequester(ctl, shutdowns), func() {
		reconciles <- struct{}{}
	}, io.Discard)
	defer close(done)

	sigCh <- syscall.SIGHUP
	sigCh <- syscall.SIGHUP
	for i := 0; i < 2; i++ {
		awaitClose(t, reconciles, fmt.Sprintf("SIGHUP %d to trigger reconcile", i+1))
	}
	select {
	case code := <-hardExitCalls:
		t.Fatalf("SIGHUP triggered hard exit, code=%d", code)
	case <-time.After(50 * time.Millisecond):
	}

	sigCh <- syscall.SIGTERM
	var mode supervisorShutdownMode
	awaitCond(t, func() bool {
		select {
		case mode = <-shutdowns:
			return true
		default:
			return false
		}
	}, "SIGTERM after SIGHUPs to trigger requestShutdown")
	if mode != supervisorShutdownDestructive {
		t.Fatalf("SIGTERM after SIGHUPs mode = %v, want destructive", mode)
	}
	select {
	case code := <-hardExitCalls:
		t.Fatalf("first SIGTERM after SIGHUPs triggered hard exit, code=%d", code)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestStopSupervisorWithWaitStopsSystemdServiceAfterAckBeforeDone(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("HOME", filepath.Dir(gcHome))
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	unitPath := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(unitPath), err)
	}
	if err := os.WriteFile(unitPath, []byte("unit\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", unitPath, err)
	}

	var (
		mu                    sync.Mutex
		stopped               bool
		serviceStopBeforeAck  bool
		doneSentBeforeService bool
		serviceStopSeen       bool
		serviceStopOnce       sync.Once
	)
	ackSent := make(chan struct{})
	serviceStopped := make(chan struct{})
	oldRun := supervisorSystemctlRun
	supervisorSystemctlRun = func(args ...string) error {
		mu.Lock()
		if len(args) >= 3 && args[1] == "stop" && args[2] == supervisorSystemdServiceName() {
			select {
			case <-ackSent:
			default:
				serviceStopBeforeAck = true
			}
			serviceStopSeen = true
			serviceStopOnce.Do(func() { close(serviceStopped) })
		}
		mu.Unlock()
		return nil
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
	})

	sockPath := supervisorSocketPath()
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(sockPath), err)
	}
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(unix, %q): %v", sockPath, err)
	}
	t.Cleanup(func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	})
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close() //nolint:errcheck
				r := bufio.NewReader(conn)
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				switch strings.TrimSpace(line) {
				case "ping":
					mu.Lock()
					defer mu.Unlock()
					if stopped {
						return
					}
					io.WriteString(conn, "4242\n") //nolint:errcheck
				case "stop":
					mu.Lock()
					stopped = true
					mu.Unlock()
					close(ackSent)
					io.WriteString(conn, "ok\n") //nolint:errcheck
					select {
					case <-serviceStopped:
					case <-time.After(200 * time.Millisecond):
						mu.Lock()
						doneSentBeforeService = true
						mu.Unlock()
					}
					io.WriteString(conn, "done:ok\n") //nolint:errcheck
				}
			}(conn)
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := stopSupervisorWithWait(&stdout, &stderr, true, time.Second); code != 0 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 0; stderr=%q", code, stderr.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if serviceStopBeforeAck {
		t.Fatal("platform service was stopped before the supervisor acknowledged the destructive socket stop")
	}
	if doneSentBeforeService {
		t.Fatal("supervisor reported done:ok before systemd stop was requested")
	}
	if !serviceStopSeen {
		t.Fatal("systemd service was not stopped after the supervisor acknowledged the destructive socket stop")
	}
}

// TestStopSupervisorWithWaitBlocksUntilSocketStops exercises the --wait
// path of `gc supervisor stop`. The fake socket answers "ping" with a PID
// (so supervisorAliveAtPath keeps returning alive) for ~200ms after the
// "stop" request, then closes the listener. stopSupervisorWithWait must
// block across that window and return success.
func TestStopSupervisorWithWaitBlocksUntilSocketStops(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	})

	stopDelay := 200 * time.Millisecond
	// stopRequested/stopAt are touched by the "stop" handler goroutine and
	// read concurrently by every "ping" handler goroutine. Guard with a
	// mutex so `go test -race` doesn't flag this fake server.
	var (
		mu            sync.Mutex
		stopRequested bool
		stopAt        time.Time
	)
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close() //nolint:errcheck
				buf := make([]byte, 64)
				n, err := conn.Read(buf)
				if err != nil || n == 0 {
					return
				}
				cmd := strings.TrimSpace(string(buf[:n]))
				switch cmd {
				case "ping":
					mu.Lock()
					finished := stopRequested && time.Now().After(stopAt)
					mu.Unlock()
					if finished {
						// Stop answering ping so the waiter sees us as gone.
						return
					}
					io.WriteString(conn, "4242\n") //nolint:errcheck
				case "stop":
					mu.Lock()
					stopRequested = true
					stopAt = time.Now().Add(stopDelay)
					mu.Unlock()
					io.WriteString(conn, "ok\n") //nolint:errcheck
					// New protocol: --wait clients also read a final
					// status line. Emit done:ok after the stop delay so
					// this test exercises the happy path of the new
					// protocol in addition to the socket-close fallback.
					time.Sleep(stopDelay)
					io.WriteString(conn, "done:ok\n") //nolint:errcheck
				}
			}(conn)
		}
	}()

	start := time.Now()
	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 5*time.Second)
	elapsed := time.Since(start)

	if code != 0 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 0; stderr: %s", code, stderr.String())
	}
	if elapsed < stopDelay {
		t.Fatalf("returned after %s, expected at least %s (must have waited for socket to stop answering)", elapsed, stopDelay)
	}
	if !strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout = %q, want final confirmation message", stdout.String())
	}
}

// TestStopSupervisorWithoutWaitReturnsAfterAck confirms the default
// (non-wait) path returns as soon as the supervisor ACKs the stop. The
// fake socket keeps answering "ping" indefinitely; without --wait,
// stopSupervisor must not block on the ping result.
func TestStopSupervisorWithoutWaitReturnsAfterAck(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			return "4242\n"
		case "stop":
			return "ok\n"
		}
		return ""
	})

	start := time.Now()
	var stdout, stderr bytes.Buffer
	code := stopSupervisor(&stdout, &stderr)
	elapsed := time.Since(start)

	if code != 0 {
		t.Fatalf("stopSupervisor code = %d, want 0; stderr: %s", code, stderr.String())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("returned after %s, expected fast return (no wait) — waited anyway?", elapsed)
	}
	if !strings.Contains(stdout.String(), "Supervisor stopping...") {
		t.Fatalf("stdout = %q, want 'Supervisor stopping...' message", stdout.String())
	}
	if strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout unexpectedly contains 'Supervisor stopped.' — wait flag was false")
	}
}

// TestStopSupervisorWithWaitPropagatesDoneErr exercises the new
// post-shutdown status protocol: the server sends "ok\n" to ack the
// stop request, then "done:err:<detail>\n" when shutdown finished with
// errors (e.g., a managed city failed to quiesce). --wait must surface
// the error to stderr and exit non-zero so test cleanup sees the flake
// instead of believing shutdown was clean.
func TestStopSupervisorWithWaitPropagatesDoneErr(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	})

	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close() //nolint:errcheck
				r := bufio.NewReader(conn)
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				switch strings.TrimSpace(line) {
				case "ping":
					io.WriteString(conn, "4242\n") //nolint:errcheck
				case "stop":
					io.WriteString(conn, "ok\n")                                             //nolint:errcheck
					io.WriteString(conn, "done:err:city \"alpha\" did not exit within 5s\n") //nolint:errcheck
				}
			}(conn)
		}
	}()

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 2*time.Second)

	if code != 1 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 1 (propagated done:err); stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "alpha") || !strings.Contains(stderr.String(), "did not exit") {
		t.Fatalf("stderr = %q, want it to include the server's done:err detail", stderr.String())
	}
	if strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout unexpectedly contains 'Supervisor stopped.' — shutdown reported errors")
	}
}

// TestStopSupervisorWithWaitSucceedsWhenServiceAbsenceConfirmed covers the
// happy half of the split: unload reports no command errors and the absence
// verifier positively confirms the service is gone, so stop exits 0.
func TestStopSupervisorWithWaitSucceedsWhenServiceAbsenceConfirmed(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	oldUnload := unloadSupervisorServiceHook
	oldVerify := verifySupervisorServiceStoppedHook
	var verified int
	unloadSupervisorServiceHook = func() error { return nil }
	verifySupervisorServiceStoppedHook = func(time.Time) error {
		verified++
		return nil
	}
	t.Cleanup(func() {
		unloadSupervisorServiceHook = oldUnload
		verifySupervisorServiceStoppedHook = oldVerify
	})

	var stopped atomic.Bool
	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			if stopped.Load() {
				return ""
			}
			return "4242\n"
		case "stop":
			stopped.Store(true)
			return "ok\ndone:ok\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 2*time.Second)

	if code != 0 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if verified != 1 {
		t.Fatalf("absence verifier ran %d times, want exactly 1", verified)
	}
	if !strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout = %q, want it to report the supervisor stopped", stdout.String())
	}
}

// TestStopSupervisorWithWaitFailsWhenServiceAbsenceUnconfirmed is the
// load-bearing case: the unload commands all succeeded, but the platform
// service could not be confirmed gone. That must not read as success.
func TestStopSupervisorWithWaitFailsWhenServiceAbsenceUnconfirmed(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	oldUnload := unloadSupervisorServiceHook
	oldVerify := verifySupervisorServiceStoppedHook
	unloadSupervisorServiceHook = func() error { return nil }
	verifySupervisorServiceStoppedHook = func(time.Time) error {
		return errors.New("launchd target could not be confirmed unloaded after stop")
	}
	t.Cleanup(func() {
		unloadSupervisorServiceHook = oldUnload
		verifySupervisorServiceStoppedHook = oldVerify
	})

	var stopped atomic.Bool
	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			if stopped.Load() {
				return ""
			}
			return "4242\n"
		case "stop":
			stopped.Store(true)
			return "ok\ndone:ok\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 2*time.Second)

	if code != 1 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "platform service did not stop durably") ||
		!strings.Contains(stderr.String(), "could not be confirmed unloaded") {
		t.Fatalf("stderr = %q, want the unconfirmed-absence failure", stderr.String())
	}
	if strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout unexpectedly reports success when absence was unconfirmed: %q", stdout.String())
	}
}

// TestStopSupervisorWithoutWaitSkipsServiceAbsenceVerification guards the
// documented async contract: without --wait, stop returns as soon as the
// supervisor acknowledges, so it must not block on the absence poll.
func TestStopSupervisorWithoutWaitSkipsServiceAbsenceVerification(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	oldUnload := unloadSupervisorServiceHook
	oldVerify := verifySupervisorServiceStoppedHook
	var verified int
	unloadSupervisorServiceHook = func() error { return nil }
	verifySupervisorServiceStoppedHook = func(time.Time) error {
		verified++
		return errors.New("absence poll must not run on the async path")
	}
	t.Cleanup(func() {
		unloadSupervisorServiceHook = oldUnload
		verifySupervisorServiceStoppedHook = oldVerify
	})

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			return "4242\n"
		case "stop":
			return "ok\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, false, 2*time.Second)

	if code != 0 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if verified != 0 {
		t.Fatalf("absence verifier ran %d times without --wait, want 0", verified)
	}
}

func TestStopSupervisorWithWaitFailsWhenPlatformServiceDoesNotStop(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	oldUnload := unloadSupervisorServiceHook
	unloadSupervisorServiceHook = func() error {
		return errors.New("launchd job is still loaded")
	}
	t.Cleanup(func() { unloadSupervisorServiceHook = oldUnload })

	var stopped atomic.Bool
	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			if stopped.Load() {
				return ""
			}
			return "4242\n"
		case "stop":
			stopped.Store(true)
			return "ok\ndone:ok\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 2*time.Second)

	if code != 1 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "platform service did not stop durably") || !strings.Contains(stderr.String(), "launchd job is still loaded") {
		t.Fatalf("stderr = %q, want durable platform-service failure", stderr.String())
	}
	if strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout unexpectedly contains 'Supervisor stopped.' when platform service teardown failed")
	}
}

func TestStopSupervisorWithWaitFailsWhenLaunchdStopFails(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("launchd path only applies on darwin")
	}
	homeDir := t.TempDir()
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	plistPath := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		switch args[0] {
		case "bootout":
			return errors.New("launchd bootout denied")
		case "unload":
			return errors.New("launchd unload denied")
		}
		return nil
	}
	t.Cleanup(func() { supervisorLaunchctlRun = oldRun })

	var stopped atomic.Bool
	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			if stopped.Load() {
				return ""
			}
			return "4242\n"
		case "stop":
			stopped.Store(true)
			return "ok\ndone:ok\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 2*time.Second)

	if code != 1 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 1; stdout=%q stderr=%q launchctlCalls=%v", code, stdout.String(), stderr.String(), calls)
	}
	target := supervisorLaunchdServiceTarget(supervisorLaunchdLabel())
	for _, want := range []string{"disable " + target, "bootout " + target, "unload " + plistPath} {
		if !slices.Contains(calls, want) {
			t.Fatalf("launchctl calls = %v, want %q", calls, want)
		}
	}
	if strings.Contains(stdout.String(), "Supervisor stopped.") {
		t.Fatalf("stdout unexpectedly contains success when launchd stop failed: %q", stdout.String())
	}
}

// TestStopSupervisorWithWaitTimesOutWhenSocketKeepsAnswering guards the
// wait-timeout path. The fake socket keeps answering ping forever; --wait
// with a tiny timeout must return non-zero and mention the timeout.
func TestStopSupervisorWithWaitTimesOutWhenSocketKeepsAnswering(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			return "4242\n"
		case "stop":
			return "ok\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	code := stopSupervisorWithWait(&stdout, &stderr, true, 300*time.Millisecond)

	if code != 1 {
		t.Fatalf("stopSupervisorWithWait code = %d, want 1 (timeout)", code)
	}
	if !strings.Contains(stderr.String(), "timed out") {
		t.Fatalf("stderr = %q, want timeout message", stderr.String())
	}
}

// writeHomebrewGCKeg writes a stand-in gc into the gascity keg for version
// under a Homebrew prefix, <prefix>/Cellar/gascity/<version>/bin/gc, and
// returns its path. On Linux that keg path is what os.Executable reports for
// a Homebrew gc.
func writeHomebrewGCKeg(t *testing.T, prefix, version string) string {
	t.Helper()
	binDir := filepath.Join(prefix, "Cellar", "gascity", version, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir keg bin: %v", err)
	}
	gc := filepath.Join(binDir, "gc")
	if err := os.WriteFile(gc, []byte("#!/bin/sh\n# gascity "+version+"\n"), 0o755); err != nil {
		t.Fatalf("write keg gc: %v", err)
	}
	return gc
}

// linkHomebrewGCKeg points the prefix's links at the gascity keg for version
// with relative symlinks, as `brew install` and `brew upgrade` do:
// opt/gascity -> ../Cellar/gascity/<version> and
// bin/gc -> ../Cellar/gascity/<version>/bin/gc.
func linkHomebrewGCKeg(t *testing.T, prefix, version string) {
	t.Helper()
	for _, l := range []struct{ link, target string }{
		{filepath.Join(prefix, "opt", "gascity"), filepath.Join("..", "Cellar", "gascity", version)},
		{filepath.Join(prefix, "bin", "gc"), filepath.Join("..", "Cellar", "gascity", version, "bin", "gc")},
	} {
		if err := os.MkdirAll(filepath.Dir(l.link), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(l.link), err)
		}
		if err := os.Remove(l.link); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove %s: %v", l.link, err)
		}
		if err := os.Symlink(l.target, l.link); err != nil {
			t.Fatalf("symlink %s -> %s: %v", l.link, l.target, err)
		}
	}
}

func TestResolveStableSupervisorBinaryPath(t *testing.T) {
	// The search path is a candidate source too; only the cases that are
	// about it set one.
	t.Setenv("PATH", "")
	newRunningExe := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "gc")
		if err := os.WriteFile(path, []byte{}, 0o755); err != nil {
			t.Fatalf("write running exe: %v", err)
		}
		return path
	}
	newDecoyDir := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "gc"), []byte("decoy"), 0o755); err != nil {
			t.Fatalf("write decoy: %v", err)
		}
		return dir
	}
	searchPath := func(dirs ...string) string {
		return strings.Join(dirs, string(os.PathListSeparator))
	}

	cases := []struct {
		name  string
		setup func(t *testing.T) (homeDir, gopath, currentExe, want string)
	}{
		{
			name: "local_bin_symlink_resolves_to_running_exe",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				homeDir := t.TempDir()
				binDir := filepath.Join(homeDir, ".local", "bin")
				if err := os.MkdirAll(binDir, 0o755); err != nil {
					t.Fatalf("mkdir local bin: %v", err)
				}
				symlink := filepath.Join(binDir, "gc")
				if err := os.Symlink(running, symlink); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return homeDir, "", running, symlink
			},
		},
		{
			name: "local_bin_hardlink_matches_running_exe_inode",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				homeDir := t.TempDir()
				binDir := filepath.Join(homeDir, ".local", "bin")
				if err := os.MkdirAll(binDir, 0o755); err != nil {
					t.Fatalf("mkdir local bin: %v", err)
				}
				hardlink := filepath.Join(binDir, "gc")
				if err := os.Link(running, hardlink); err != nil {
					t.Skipf("os.Link not supported on this filesystem: %v", err)
				}
				return homeDir, "", running, hardlink
			},
		},
		{
			name: "only_gopath_bin_matches_running_exe",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				homeDir := t.TempDir()
				gopath := t.TempDir()
				binDir := filepath.Join(gopath, "bin")
				if err := os.MkdirAll(binDir, 0o755); err != nil {
					t.Fatalf("mkdir gopath bin: %v", err)
				}
				symlink := filepath.Join(binDir, "gc")
				if err := os.Symlink(running, symlink); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return homeDir, gopath, running, symlink
			},
		},
		{
			name: "candidates_point_to_different_binary_falls_through",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				other := filepath.Join(t.TempDir(), "other-gc")
				if err := os.WriteFile(other, []byte("decoy"), 0o755); err != nil {
					t.Fatalf("write decoy: %v", err)
				}
				homeDir := t.TempDir()
				gopath := t.TempDir()
				localBin := filepath.Join(homeDir, ".local", "bin")
				if err := os.MkdirAll(localBin, 0o755); err != nil {
					t.Fatalf("mkdir local bin: %v", err)
				}
				if err := os.Symlink(other, filepath.Join(localBin, "gc")); err != nil {
					t.Fatalf("symlink local: %v", err)
				}
				gopathBin := filepath.Join(gopath, "bin")
				if err := os.MkdirAll(gopathBin, 0o755); err != nil {
					t.Fatalf("mkdir gopath bin: %v", err)
				}
				if err := os.Symlink(other, filepath.Join(gopathBin, "gc")); err != nil {
					t.Fatalf("symlink gopath: %v", err)
				}
				return homeDir, gopath, running, running
			},
		},
		{
			name: "no_candidates_exist_falls_through",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				return t.TempDir(), t.TempDir(), running, running
			},
		},
		{
			name: "local_bin_not_executable_falls_through",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				homeDir := t.TempDir()
				binDir := filepath.Join(homeDir, ".local", "bin")
				if err := os.MkdirAll(binDir, 0o755); err != nil {
					t.Fatalf("mkdir local bin: %v", err)
				}
				if err := os.WriteFile(filepath.Join(binDir, "gc"), []byte{}, 0o644); err != nil {
					t.Fatalf("write non-executable: %v", err)
				}
				return homeDir, "", running, running
			},
		},
		{
			// Linux reports a Homebrew gc by its versioned keg path.
			name: "homebrew_keg_prefers_formula_opt_link",
			setup: func(t *testing.T) (string, string, string, string) {
				prefix := t.TempDir()
				keg := writeHomebrewGCKeg(t, prefix, "1.6.2")
				linkHomebrewGCKeg(t, prefix, "1.6.2")
				return t.TempDir(), t.TempDir(), keg, filepath.Join(prefix, "opt", "gascity", "bin", "gc")
			},
		},
		{
			name: "homebrew_keg_without_opt_link_uses_prefix_bin_link",
			setup: func(t *testing.T) (string, string, string, string) {
				prefix := t.TempDir()
				keg := writeHomebrewGCKeg(t, prefix, "1.6.2")
				linkHomebrewGCKeg(t, prefix, "1.6.2")
				if err := os.Remove(filepath.Join(prefix, "opt", "gascity")); err != nil {
					t.Fatalf("remove opt link: %v", err)
				}
				return t.TempDir(), t.TempDir(), keg, filepath.Join(prefix, "bin", "gc")
			},
		},
		{
			// An older keg run directly, with the links on a newer one.
			name: "homebrew_links_to_another_keg_fall_through",
			setup: func(t *testing.T) (string, string, string, string) {
				prefix := t.TempDir()
				oldKeg := writeHomebrewGCKeg(t, prefix, "1.6.1")
				writeHomebrewGCKeg(t, prefix, "1.6.2")
				linkHomebrewGCKeg(t, prefix, "1.6.2")
				return t.TempDir(), t.TempDir(), oldKeg, oldKeg
			},
		},
		{
			name: "homebrew_keg_without_links_falls_through",
			setup: func(t *testing.T) (string, string, string, string) {
				keg := writeHomebrewGCKeg(t, t.TempDir(), "1.6.2")
				t.Setenv("PATH", searchPath(newDecoyDir(t)))
				return t.TempDir(), t.TempDir(), keg, keg
			},
		},
		{
			name: "local_bin_wins_over_homebrew_links",
			setup: func(t *testing.T) (string, string, string, string) {
				prefix := t.TempDir()
				keg := writeHomebrewGCKeg(t, prefix, "1.6.2")
				linkHomebrewGCKeg(t, prefix, "1.6.2")
				homeDir := t.TempDir()
				binDir := filepath.Join(homeDir, ".local", "bin")
				if err := os.MkdirAll(binDir, 0o755); err != nil {
					t.Fatalf("mkdir local bin: %v", err)
				}
				local := filepath.Join(binDir, "gc")
				if err := os.Symlink(filepath.Join(prefix, "bin", "gc"), local); err != nil {
					t.Fatalf("symlink local: %v", err)
				}
				return homeDir, "", keg, local
			},
		},
		{
			name: "homebrew_links_win_over_path_entry",
			setup: func(t *testing.T) (string, string, string, string) {
				prefix := t.TempDir()
				keg := writeHomebrewGCKeg(t, prefix, "1.6.2")
				linkHomebrewGCKeg(t, prefix, "1.6.2")
				pathDir := t.TempDir()
				if err := os.Symlink(keg, filepath.Join(pathDir, "gc")); err != nil {
					t.Fatalf("symlink path entry: %v", err)
				}
				t.Setenv("PATH", searchPath(pathDir))
				return t.TempDir(), t.TempDir(), keg, filepath.Join(prefix, "opt", "gascity", "bin", "gc")
			},
		},
		{
			name: "first_path_entry_resolving_to_running_exe",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				linkDir := t.TempDir()
				if err := os.Symlink(running, filepath.Join(linkDir, "gc")); err != nil {
					t.Fatalf("symlink path entry: %v", err)
				}
				laterDir := t.TempDir()
				if err := os.Symlink(running, filepath.Join(laterDir, "gc")); err != nil {
					t.Fatalf("symlink later path entry: %v", err)
				}
				t.Setenv("PATH", searchPath(newDecoyDir(t), t.TempDir(), linkDir, laterDir))
				return t.TempDir(), t.TempDir(), running, filepath.Join(linkDir, "gc")
			},
		},
		{
			// A shell already runs it by name; a link to it in an
			// earlier PATH directory (a shim) may not outlive the session.
			name: "running_exe_in_a_path_directory_is_kept",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				shimDir := t.TempDir()
				if err := os.Symlink(running, filepath.Join(shimDir, "gc")); err != nil {
					t.Fatalf("symlink shim: %v", err)
				}
				t.Setenv("PATH", searchPath(shimDir, filepath.Dir(running)))
				return t.TempDir(), t.TempDir(), running, running
			},
		},
		{
			name: "relative_path_entries_are_skipped",
			setup: func(t *testing.T) (string, string, string, string) {
				running := newRunningExe(t)
				cwd := t.TempDir()
				if err := os.MkdirAll(filepath.Join(cwd, "bin"), 0o755); err != nil {
					t.Fatalf("mkdir relative bin: %v", err)
				}
				for _, link := range []string{filepath.Join(cwd, "gc"), filepath.Join(cwd, "bin", "gc")} {
					if err := os.Symlink(running, link); err != nil {
						t.Fatalf("symlink %s: %v", link, err)
					}
				}
				t.Chdir(cwd)
				t.Setenv("PATH", searchPath("", ".", "bin"))
				return t.TempDir(), t.TempDir(), running, running
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homeDir, gopath, currentExe, want := tc.setup(t)
			got := resolveStableSupervisorBinaryPath(homeDir, gopath, currentExe)
			if got != want {
				t.Fatalf("resolveStableSupervisorBinaryPath(%q, %q, %q) = %q, want %q",
					homeDir, gopath, currentExe, got, want)
			}
		})
	}
}

func TestBuildSupervisorServiceDataPrefersUserLocalBinExecPath(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("symlink behavior not exercised on windows here")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")

	runningExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	binDir := filepath.Join(homeDir, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir local bin: %v", err)
	}
	stable := filepath.Join(binDir, "gc")
	if err := os.Symlink(runningExe, stable); err != nil {
		t.Fatalf("symlink stable path: %v", err)
	}

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if data.GCPath != stable {
		t.Fatalf("GCPath = %q, want %q (stable user-local-bin path)", data.GCPath, stable)
	}

	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatalf("renderSupervisorTemplate: %v", err)
	}
	wantExec := `ExecStart=` + stable + ` supervisor run`
	if !strings.Contains(systemdContent, wantExec) {
		t.Fatalf("systemd unit missing %q:\n%s", wantExec, systemdContent)
	}
}

// On Linux os.Executable reports the resolved binary, so a gc run through a
// link on PATH used to put the link's target in the unit. The unit records
// the link.
func TestBuildSupervisorServiceDataRecordsPATHLinkToRunningBinary(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("symlink behavior not exercised on windows here")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("GOPATH", filepath.Join(homeDir, "go"))
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")

	runningExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir PATH bin: %v", err)
	}
	link := filepath.Join(binDir, "gc")
	if err := os.Symlink(runningExe, link); err != nil {
		t.Fatalf("symlink PATH link: %v", err)
	}
	t.Setenv("PATH", strings.Join([]string{binDir, "/usr/bin", "/bin"}, string(os.PathListSeparator)))

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if data.GCPath != link {
		t.Fatalf("GCPath = %q, want the PATH link %q", data.GCPath, link)
	}
	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatalf("renderSupervisorTemplate: %v", err)
	}
	if wantExec := `ExecStart=` + link + ` supervisor run`; !strings.Contains(systemdContent, wantExec) {
		t.Fatalf("systemd unit missing %q:\n%s", wantExec, systemdContent)
	}
}

func TestInstallSupervisorSystemdRefreshesStaleTmpExecStart(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	tmuxHome(t)
	homeDir := os.Getenv("HOME")
	service := supervisorSystemdServiceName()

	runningExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	binDir := filepath.Join(homeDir, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir local bin: %v", err)
	}
	stable := filepath.Join(binDir, "gc")
	if err := os.Symlink(runningExe, stable); err != nil {
		t.Fatalf("symlink stable: %v", err)
	}

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if data.GCPath != stable {
		t.Fatalf("GCPath = %q, want %q", data.GCPath, stable)
	}

	path := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir unit dir: %v", err)
	}
	stale := "[Unit]\nDescription=Gas City machine supervisor\n[Service]\nExecStart=/tmp/gc supervisor run\n"
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatalf("write stale unit: %v", err)
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	oldForce := supervisorInstallForce
	supervisorInstallForce = true // recovering a stale ExecStart requires --force
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		call := strings.Join(args, " ")
		calls = append(calls, call)
		return nil
	}
	supervisorSystemctlActive = func(name string) bool {
		if name != service {
			return false
		}
		for _, call := range calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+service {
				return false
			}
		}
		return true
	}
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
		supervisorInstallForce = oldForce
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read refreshed unit: %v", err)
	}
	wantExec := `ExecStart=` + stable + ` supervisor run`
	if !strings.Contains(string(contents), wantExec) {
		t.Fatalf("refreshed unit missing %q:\n%s", wantExec, string(contents))
	}
	if strings.Contains(string(contents), "ExecStart=/tmp/gc ") {
		t.Fatalf("refreshed unit still references stale /tmp/gc:\n%s", string(contents))
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user daemon-reload",
		"--user kill --kill-who=main --signal=SIGTERM " + service,
		"--user start " + service,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q (warm-refresh path)", calls, want)
		}
	}
}

func TestRenderSupervisorSystemdTemplateQuotesGCPathWithSpaces(t *testing.T) {
	cases := []struct {
		name   string
		gcPath string
		want   string
	}{
		{
			name:   "plain_ascii",
			gcPath: "/usr/local/bin/gc",
			want:   `ExecStart=/usr/local/bin/gc supervisor run`,
		},
		{
			name:   "home_derived_spacy_path",
			gcPath: "/home/user with spaces/.local/bin/gc",
			want:   `ExecStart="/home/user with spaces/.local/bin/gc" supervisor run`,
		},
		{
			name:   "gopath_derived_spacy_path",
			gcPath: "/opt/go path/bin/gc",
			want:   `ExecStart="/opt/go path/bin/gc" supervisor run`,
		},
		{
			name:   `path_with_embedded_backslash`,
			gcPath: `/opt/foo\bar/gc`,
			want:   `ExecStart="/opt/foo\\bar/gc" supervisor run`,
		},
		{
			name:   `paranoia_spaces_and_embedded_quotes`,
			gcPath: `/srv/binaries/edge "case"/gc`,
			want:   `ExecStart="/srv/binaries/edge \"case\"/gc" supervisor run`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := &supervisorServiceData{
				GCPath:  tc.gcPath,
				LogPath: "/tmp/gc-home/supervisor.log",
				GCHome:  "/tmp/gc-home",
				Path:    "/usr/local/bin:/usr/bin:/bin",
			}
			content, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
			if err != nil {
				t.Fatalf("renderSupervisorTemplate: %v", err)
			}
			if !strings.Contains(content, tc.want) {
				t.Fatalf("rendered systemd unit missing %q; full:\n%s", tc.want, content)
			}
		})
	}
}

// TestInstallSupervisorSystemdBailsCleanlyWhenUserManagerMissing repro of
// the noisy install-on-EC2 case: when there is no per-user systemd
// instance, the previous implementation wrote the unit file, then
// produced 2-3 cascading "systemctl --user daemon-reload" errors as
// daemon-reload + the rollback's daemon-reload + enable all fell over.
// The current implementation should detect the missing user manager up
// front, exit non-zero with one actionable message, and not touch the
// unit file or invoke any systemctl --user write operations.
func TestInstallSupervisorSystemdBailsCleanlyWhenUserManagerMissing(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	stubSupervisorSystemctlUserAvailable(t, false)

	oldRun := supervisorSystemctlRun
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() { supervisorSystemctlRun = oldRun })

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	var stdout, stderr bytes.Buffer
	code := installSupervisorSystemd(data, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	got := stderr.String()
	for _, want := range []string{
		"per-user systemd instance is not available",
		"loginctl enable-linger",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr missing %q:\n%s", want, got)
		}
	}
	// The cascading-rollback regression: a single early-bail must not
	// leave behind two daemon-reload error lines.
	if strings.Count(got, "daemon-reload during rollback") > 0 {
		t.Errorf("stderr should not surface rollback daemon-reload errors when we never started the install:\n%s", got)
	}
	if len(calls) > 0 {
		t.Errorf("expected zero systemctl write operations, got %v", calls)
	}
	if _, err := os.Stat(supervisorSystemdServicePath()); !os.IsNotExist(err) {
		t.Errorf("unit file should not have been written when user manager is missing; stat err=%v", err)
	}
}

func TestInstallSupervisorSystemdCreatesLogDirBeforeStartingService(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "fresh-gc-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	stubSupervisorSystemctlUserAvailable(t, true)
	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if args[len(args)-1] == supervisorSystemdServiceName() {
			if _, err := os.Stat(filepath.Dir(supervisorLogPath())); err != nil {
				t.Fatalf("log dir missing before systemctl %s: %v", strings.Join(args, " "), err)
			}
		}
		return nil
	}
	supervisorSystemctlActive = func(string) bool { return false }
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       filepath.Join(gcHome, "supervisor.log"),
		GCHome:        gcHome,
		XDGRuntimeDir: "",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Dir(data.LogPath)); err != nil {
		t.Fatalf("log dir was not created: %v", err)
	}
	if !slices.Contains(calls, "--user start "+supervisorSystemdServiceName()) {
		t.Fatalf("systemctl calls = %v, want service start", calls)
	}
}

func TestInstallSupervisorLaunchdCreatesLogDirBeforeLoadingService(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "fresh-gc-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	label := supervisorLaunchdLabel()
	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "load" {
			if _, err := os.Stat(filepath.Dir(supervisorLogPath())); err != nil {
				t.Fatalf("log dir missing before launchctl load: %v", err)
			}
		}
		return nil
	}
	t.Cleanup(func() { supervisorLaunchctlRun = oldRun })

	data := &supervisorServiceData{
		GCPath:       "/tmp/gc-new",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: label,
		Path:         "/usr/local/bin:/usr/bin:/bin",
	}

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Dir(data.LogPath)); err != nil {
		t.Fatalf("log dir was not created: %v", err)
	}
	if !slices.Contains(calls, "load "+supervisorLaunchdPlistPath()) {
		t.Fatalf("launchctl calls = %v, want plist load", calls)
	}
}

// TestCurrentUsernameForSystemdHintFallback covers the fallback branch of
// currentUsernameForSystemdHint: when osuser.Current returns an error or
// an empty username, the diagnostic still has a placeholder a user can
// recognize and replace.
func TestCurrentUsernameForSystemdHintFallback(t *testing.T) {
	old := currentUserForSystemdHint
	t.Cleanup(func() { currentUserForSystemdHint = old })

	t.Run("error_falls_back", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return nil, errors.New("no current user")
		}
		if got := currentUsernameForSystemdHint(); got != "<your-user>" {
			t.Fatalf("got %q, want fallback placeholder", got)
		}
	})

	t.Run("empty_username_falls_back", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return &user.User{Username: "  "}, nil
		}
		if got := currentUsernameForSystemdHint(); got != "<your-user>" {
			t.Fatalf("got %q, want fallback placeholder", got)
		}
	})

	t.Run("real_username_used", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return &user.User{Username: "alice"}, nil
		}
		if got := currentUsernameForSystemdHint(); got != "alice" {
			t.Fatalf("got %q, want %q", got, "alice")
		}
	})
}

// ensureSupervisorLinger: regression coverage for gascity#3683. Installing
// the --user supervisor unit must enable systemd lingering so the supervisor
// survives logout, with a loud warning (not a failed install) when linger
// cannot be enabled.
func TestEnsureSupervisorLinger(t *testing.T) {
	oldUser := currentUserForSystemdHint
	oldRun := supervisorLoginctlRun
	oldEnabled := supervisorLingerEnabled
	t.Cleanup(func() {
		currentUserForSystemdHint = oldUser
		supervisorLoginctlRun = oldRun
		supervisorLingerEnabled = oldEnabled
	})

	t.Run("enables_when_disabled", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return &user.User{Username: "alice"}, nil
		}
		supervisorLingerEnabled = func(string) bool { return false }
		var got []string
		supervisorLoginctlRun = func(args ...string) error {
			got = args
			return nil
		}
		var stdout, stderr bytes.Buffer
		ensureSupervisorLinger(&stdout, &stderr)
		if want := []string{"enable-linger", "alice"}; !slices.Equal(got, want) {
			t.Fatalf("loginctl args = %v, want %v", got, want)
		}
		if !strings.Contains(stdout.String(), "Enabled systemd lingering for alice") {
			t.Fatalf("stdout = %q, want linger-enabled confirmation", stdout.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("stderr = %q, want empty on success", stderr.String())
		}
	})

	t.Run("skips_when_already_enabled", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return &user.User{Username: "alice"}, nil
		}
		supervisorLingerEnabled = func(string) bool { return true }
		called := false
		supervisorLoginctlRun = func(...string) error {
			called = true
			return nil
		}
		var stdout, stderr bytes.Buffer
		ensureSupervisorLinger(&stdout, &stderr)
		if called {
			t.Fatalf("loginctl enable-linger must not run when linger is already enabled")
		}
		if stdout.Len() != 0 || stderr.Len() != 0 {
			t.Fatalf("expected no output when already enabled; stdout=%q stderr=%q", stdout.String(), stderr.String())
		}
	})

	t.Run("warns_when_enable_fails", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return &user.User{Username: "alice"}, nil
		}
		supervisorLingerEnabled = func(string) bool { return false }
		supervisorLoginctlRun = func(...string) error { return errors.New("polkit denied") }
		var stdout, stderr bytes.Buffer
		ensureSupervisorLinger(&stdout, &stderr)
		msg := stderr.String()
		if !strings.Contains(msg, "could not enable systemd lingering for alice") ||
			!strings.Contains(msg, "polkit denied") ||
			!strings.Contains(msg, "sudo loginctl enable-linger alice") {
			t.Fatalf("stderr = %q, want loud warning with cause and sudo remediation", msg)
		}
	})

	t.Run("warns_when_user_unresolved", func(t *testing.T) {
		currentUserForSystemdHint = func() (*user.User, error) {
			return nil, errors.New("no current user")
		}
		supervisorLingerEnabled = func(string) bool {
			t.Fatalf("must not query linger when the user is unresolved")
			return false
		}
		supervisorLoginctlRun = func(...string) error {
			t.Fatalf("must not run loginctl when the user is unresolved")
			return nil
		}
		var stdout, stderr bytes.Buffer
		ensureSupervisorLinger(&stdout, &stderr)
		if !strings.Contains(stderr.String(), "could not resolve the current user") ||
			!strings.Contains(stderr.String(), "sudo loginctl enable-linger <your-user>") {
			t.Fatalf("stderr = %q, want unresolved-user warning with placeholder remediation", stderr.String())
		}
	})
}

// TestInstallSupervisorSystemdEnablesLinger pins that the normal install
// path (not just the no-user-manager error path) enables lingering, the
// regression in gascity#3683.
func TestInstallSupervisorSystemdEnablesLinger(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	oldUser := currentUserForSystemdHint
	oldEnabled := supervisorLingerEnabled
	oldLoginctl := supervisorLoginctlRun
	supervisorSystemctlRun = func(...string) error { return nil }
	supervisorSystemctlActive = func(string) bool { return false }
	currentUserForSystemdHint = func() (*user.User, error) {
		return &user.User{Username: "alice"}, nil
	}
	supervisorLingerEnabled = func(string) bool { return false }
	var lingerArgs []string
	supervisorLoginctlRun = func(args ...string) error {
		lingerArgs = args
		return nil
	}
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
		currentUserForSystemdHint = oldUser
		supervisorLingerEnabled = oldEnabled
		supervisorLoginctlRun = oldLoginctl
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if want := []string{"enable-linger", "alice"}; !slices.Equal(lingerArgs, want) {
		t.Fatalf("loginctl args = %v, want %v (install must enable linger on the normal path)", lingerArgs, want)
	}
}

// TestRunSupervisorEnsuresHomeDirAndWritesLog confirms the fix for the
// "Supervisor logs: log file not found" symptom seen on first start under
// systemd/launchd/container — where the original `gc supervisor start`
// mkdir+open codepath is bypassed. runSupervisor now creates ~/.gc/ and
// opens the log file itself before doing any work.
func TestRunSupervisorEnsuresHomeDirAndWritesLog(t *testing.T) {
	gcHome := filepath.Join(t.TempDir(), "fresh-home")
	t.Setenv("GC_HOME", gcHome)

	// Sanity: the home dir does NOT exist yet — this is the systemd/launchd
	// fresh-install scenario.
	if _, err := os.Stat(gcHome); !os.IsNotExist(err) {
		t.Fatalf("precondition: %s must not exist yet, got err=%v", gcHome, err)
	}

	oldLoadConfig := supervisorLoadConfig
	supervisorLoadConfig = func(string) (supervisor.Config, error) {
		return supervisor.Config{}, errors.New("stop after log setup")
	}
	t.Cleanup(func() { supervisorLoadConfig = oldLoadConfig })

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "stop after log setup") {
		t.Fatalf("stderr = %q, want stubbed config failure", stderr.String())
	}

	// The home dir must now exist (created by runSupervisor's MkdirAll).
	if info, err := os.Stat(gcHome); err != nil || !info.IsDir() {
		t.Fatalf("after runSupervisor, %s should exist as a directory; err=%v", gcHome, err)
	}

	// The log file must exist (created by runSupervisor's openSupervisorLogForTee).
	logPath := filepath.Join(gcHome, "supervisor.log")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("after runSupervisor, %s should exist; err=%v", logPath, err)
	}
	logContent, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read supervisor log: %v", err)
	}
	if !strings.Contains(string(logContent), "stop after log setup") {
		t.Fatalf("supervisor log = %q, want stubbed config failure", string(logContent))
	}
}

func TestRunSupervisorWarnsWhenLogTeeOpenFails(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)
	if err := os.Mkdir(filepath.Join(gcHome, "supervisor.log"), 0o700); err != nil {
		t.Fatalf("seed log path as directory: %v", err)
	}

	oldLoadConfig := supervisorLoadConfig
	supervisorLoadConfig = func(string) (supervisor.Config, error) {
		return supervisor.Config{}, errors.New("stop after log setup")
	}
	t.Cleanup(func() { supervisorLoadConfig = oldLoadConfig })

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	got := stderr.String()
	if !strings.Contains(got, "gc supervisor: tee disabled: opening supervisor log") {
		t.Fatalf("stderr = %q, want tee-open warning", got)
	}
	if !strings.Contains(got, "stop after log setup") {
		t.Fatalf("stderr = %q, want stubbed config failure", got)
	}
}

// TestRunSupervisorLogTeeDisabledSkipsTeeFile confirms GC_SUPERVISOR_LOG_TEE=0
// opts `gc supervisor run` out of teeing output into ~/.gc/supervisor.log so
// the service manager's log (e.g. journald under systemd) is the single sink.
func TestRunSupervisorLogTeeDisabledSkipsTeeFile(t *testing.T) {
	gcHome := filepath.Join(t.TempDir(), "fresh-home")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv(supervisorLogTeeEnv, "0")

	oldLoadConfig := supervisorLoadConfig
	supervisorLoadConfig = func(string) (supervisor.Config, error) {
		return supervisor.Config{}, errors.New("stop after log setup")
	}
	t.Cleanup(func() { supervisorLoadConfig = oldLoadConfig })

	var stdout, stderr bytes.Buffer
	code := runSupervisor(&stdout, &stderr)
	if code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "stop after log setup") {
		t.Fatalf("stderr = %q, want stubbed config failure", stderr.String())
	}
	if !strings.Contains(stderr.String(), "log tee disabled") {
		t.Fatalf("stderr = %q, want explicit log-tee-disabled notice", stderr.String())
	}

	// The tee file must NOT have been created or written.
	logPath := filepath.Join(gcHome, "supervisor.log")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("after runSupervisor with %s=0, %s must not exist; err=%v", supervisorLogTeeEnv, logPath, err)
	}
}

// TestRunSupervisorLogTeeNonZeroValueKeepsTee confirms only the exact value
// "0" disables the tee; any other value keeps the default behavior.
func TestRunSupervisorLogTeeNonZeroValueKeepsTee(t *testing.T) {
	gcHome := filepath.Join(t.TempDir(), "fresh-home")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv(supervisorLogTeeEnv, "1")

	oldLoadConfig := supervisorLoadConfig
	supervisorLoadConfig = func(string) (supervisor.Config, error) {
		return supervisor.Config{}, errors.New("stop after log setup")
	}
	t.Cleanup(func() { supervisorLoadConfig = oldLoadConfig })

	var stdout, stderr bytes.Buffer
	if code := runSupervisor(&stdout, &stderr); code != 1 {
		t.Fatalf("runSupervisor code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	logPath := filepath.Join(gcHome, "supervisor.log")
	logContent, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read supervisor log: %v", err)
	}
	if !strings.Contains(string(logContent), "stop after log setup") {
		t.Fatalf("supervisor log = %q, want stubbed config failure", string(logContent))
	}
}

// TestDoSupervisorLogsTeeDisabledWarnsAndTailsExistingFile confirms
// `gc supervisor logs` still tails an existing log file when
// GC_SUPERVISOR_LOG_TEE=0: most deployment shapes write the file via fd/unit
// redirection regardless of the env, so refusing on env alone would misdirect
// incident debugging away from live logs. A staleness warning goes to stderr.
func TestDoSupervisorLogsTeeDisabledWarnsAndTailsExistingFile(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)
	t.Setenv(supervisorLogTeeEnv, "0")
	if err := os.WriteFile(filepath.Join(gcHome, "supervisor.log"), []byte("redirected tee content\n"), 0o644); err != nil {
		t.Fatalf("seed log: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := doSupervisorLogs(50, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doSupervisorLogs code = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "redirected tee content") {
		t.Fatalf("stdout = %q, want existing log file tailed", stdout.String())
	}
	if !strings.Contains(stderr.String(), supervisorLogTeeEnv+"=0") {
		t.Fatalf("stderr = %q, want %s=0 staleness warning", stderr.String(), supervisorLogTeeEnv)
	}
}

// TestDoSupervisorLogsTeeDisabledRefusesWhenFileAbsent confirms the refusal
// plus service-manager pointer is reserved for the case where the tee is
// disabled and no log file exists: there is nothing to tail.
func TestDoSupervisorLogsTeeDisabledRefusesWhenFileAbsent(t *testing.T) {
	gcHome := filepath.Join(t.TempDir(), "fresh-home")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv(supervisorLogTeeEnv, "0")

	var stdout, stderr bytes.Buffer
	code := doSupervisorLogs(50, false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doSupervisorLogs code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty (nothing to tail)", stdout.String())
	}
	if !strings.Contains(stderr.String(), supervisorLogTeeEnv+"=0") {
		t.Fatalf("stderr = %q, want %s=0 mention", stderr.String(), supervisorLogTeeEnv)
	}
	if !strings.Contains(stderr.String(), "service manager log") {
		t.Fatalf("stderr = %q, want service manager log pointer", stderr.String())
	}
}

// TestSupervisorLogsTeeDisabledHint pins the operator-facing pointer:
// journalctl on linux (with the unit name and the requested -n/-f flags),
// no journalctl reference elsewhere.
func TestSupervisorLogsTeeDisabledHint(t *testing.T) {
	linuxHint := supervisorLogsTeeDisabledHint("linux", 50, false)
	wantCmd := "journalctl --user -u " + supervisorSystemdServiceName() + " -n 50"
	if !strings.Contains(linuxHint, wantCmd) {
		t.Fatalf("linux hint = %q, want journalctl pointer %q", linuxHint, wantCmd)
	}
	if strings.Contains(linuxHint, "-n 50 -f") {
		t.Fatalf("linux hint = %q, must not include -f without --follow", linuxHint)
	}

	followHint := supervisorLogsTeeDisabledHint("linux", 10, true)
	if !strings.Contains(followHint, "-n 10 -f") {
		t.Fatalf("follow hint = %q, want -f for --follow", followHint)
	}

	darwinHint := supervisorLogsTeeDisabledHint("darwin", 50, false)
	if strings.Contains(darwinHint, "journalctl") {
		t.Fatalf("darwin hint = %q, must not point at journalctl", darwinHint)
	}
	if !strings.Contains(darwinHint, supervisorLogTeeEnv) {
		t.Fatalf("darwin hint = %q, want %s mention", darwinHint, supervisorLogTeeEnv)
	}
}

// TestSupervisorLogsTeeDisabledWarning pins the warn-and-tail message printed
// when the tee is disabled in the CLI's environment but the log file exists:
// it names the env, the possibly-stale file, and (on linux) the journalctl
// command with the requested -n/-f flags.
func TestSupervisorLogsTeeDisabledWarning(t *testing.T) {
	logPath := "/home/user/.gc/supervisor.log"
	linuxWarning := supervisorLogsTeeDisabledWarning("linux", logPath, 50, false)
	if !strings.Contains(linuxWarning, supervisorLogTeeEnv+"=0") {
		t.Fatalf("linux warning = %q, want %s=0 mention", linuxWarning, supervisorLogTeeEnv)
	}
	if !strings.Contains(linuxWarning, logPath) {
		t.Fatalf("linux warning = %q, want log path %q", linuxWarning, logPath)
	}
	wantCmd := "journalctl --user -u " + supervisorSystemdServiceName() + " -n 50"
	if !strings.Contains(linuxWarning, wantCmd) {
		t.Fatalf("linux warning = %q, want journalctl pointer %q", linuxWarning, wantCmd)
	}

	followWarning := supervisorLogsTeeDisabledWarning("linux", logPath, 10, true)
	if !strings.Contains(followWarning, "-n 10 -f") {
		t.Fatalf("follow warning = %q, want -f for --follow", followWarning)
	}

	darwinWarning := supervisorLogsTeeDisabledWarning("darwin", logPath, 50, false)
	if strings.Contains(darwinWarning, "journalctl") {
		t.Fatalf("darwin warning = %q, must not point at journalctl", darwinWarning)
	}
}

const ephemeralPortThresholdForTest = 32768

func freeEphemeralLoopbackPort(t *testing.T) int {
	t.Helper()
	return holdLoopbackPort(t, ephemeralPortThresholdForTest)
}

func freeLowLoopbackPort(t *testing.T) int {
	t.Helper()
	for port := 10000; port < ephemeralPortThresholdForTest; port += 37 {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			_ = l.Close()
			return port
		}
	}
	t.Skip("no free port below 32768 found in test probe range")
	return 0
}

func TestRunSupervisorWarnsOnEphemeralAPIPort(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)
	port := freeEphemeralLoopbackPort(t)
	cfg := "[supervisor]\nport = " + strconv.Itoa(port) + "\n"
	if err := os.WriteFile(supervisor.ConfigPath(), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	sockPath := supervisorSocketPath()
	if err := os.MkdirAll(sockPath, 0o755); err != nil {
		t.Fatal(err)
	}
	// sockPath may resolve outside t.TempDir() when GC_HOME exceeds
	// localsocket.PathLimit and the fallback triggers, so Go's own
	// cleanup will not reap it.
	t.Cleanup(func() { _ = os.RemoveAll(sockPath) })
	if err := os.WriteFile(filepath.Join(sockPath, "sentinel"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	_ = runSupervisor(&stdout, &stderr)
	if !strings.Contains(stderr.String(), "WARNING: API binding to ephemeral port") {
		t.Errorf("stderr = %q, want ephemeral-port warning for port %d", stderr.String(), port)
	}
	if !strings.Contains(stderr.String(), strconv.Itoa(port)) {
		t.Errorf("stderr = %q, want port number %d in warning", stderr.String(), port)
	}
	if !strings.Contains(stdout.String(), "Supervisor API listening") {
		t.Errorf("stdout = %q, want API listening message (warning must not make startup fatal)", stdout.String())
	}
}

func TestRunSupervisorNoWarningForLowAPIPort(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)
	port := freeLowLoopbackPort(t)
	cfg := "[supervisor]\nport = " + strconv.Itoa(port) + "\n"
	if err := os.WriteFile(supervisor.ConfigPath(), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	sockPath := supervisorSocketPath()
	if err := os.MkdirAll(sockPath, 0o755); err != nil {
		t.Fatal(err)
	}
	// sockPath may resolve outside t.TempDir() when GC_HOME exceeds
	// localsocket.PathLimit and the fallback triggers, so Go's own
	// cleanup will not reap it.
	t.Cleanup(func() { _ = os.RemoveAll(sockPath) })
	if err := os.WriteFile(filepath.Join(sockPath, "sentinel"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	_ = runSupervisor(&stdout, &stderr)
	if strings.Contains(stderr.String(), "WARNING: API binding to ephemeral port") {
		t.Errorf("stderr = %q, must not warn for low port %d (below threshold %d)", stderr.String(), port, ephemeralPortThresholdForTest)
	}
	if !strings.Contains(stdout.String(), "Supervisor API listening") {
		t.Errorf("stdout = %q, want API listening message for low port", stdout.String())
	}
}

// TestBuildSupervisorServiceDataMergesPoolTimeoutKeysFromSecretsEnvFile pins
// the survival path for beads' pooled per-I/O deadline overrides: the
// supervisor's in-process store opens honor only the env rung, so the two
// keys must persist into the service env from ${GC_HOME}/secrets.env without
// a GC_SUPERVISOR_ENV opt-in — that is what the allowlist entry buys. Red on
// base by construction (the keys were not allowlisted).
func TestBuildSupervisorServiceDataMergesPoolTimeoutKeysFromSecretsEnvFile(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	// Ensure the keys are NOT present in the calling shell's environment.
	t.Setenv("BEADS_DOLT_POOL_READ_TIMEOUT", "")
	t.Setenv("BEADS_DOLT_POOL_WRITE_TIMEOUT", "")

	writeSupervisorSecretsEnvFile(t, `# machine-local store deadlines
BEADS_DOLT_POOL_READ_TIMEOUT=90s
BEADS_DOLT_POOL_WRITE_TIMEOUT=90s
`)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	got := supervisorServiceEnvMap(data.ExtraEnv)
	for _, key := range []string{"BEADS_DOLT_POOL_READ_TIMEOUT", "BEADS_DOLT_POOL_WRITE_TIMEOUT"} {
		if got[key] != "90s" {
			t.Fatalf("ExtraEnv[%s] = %q, want 90s (all env: %#v)", key, got[key], got)
		}
	}
}

// TestBuildSupervisorServiceDataReadsPoolTimeoutKeysFromLaunchctl pins the
// launchctl fallback tier for the same two keys, mirroring the GC_DOLT_*
// credential test above.
func TestBuildSupervisorServiceDataReadsPoolTimeoutKeysFromLaunchctl(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/gc-run")
	for _, key := range []string{
		"BEADS_DOLT_POOL_READ_TIMEOUT",
		"BEADS_DOLT_POOL_WRITE_TIMEOUT",
	} {
		t.Setenv(key, "")
	}

	stub := map[string]string{
		"BEADS_DOLT_POOL_READ_TIMEOUT":  "120s",
		"BEADS_DOLT_POOL_WRITE_TIMEOUT": "120s",
	}
	prev := supervisorLaunchctlGetenv
	supervisorLaunchctlGetenv = func(key string) string { return stub[key] }
	t.Cleanup(func() { supervisorLaunchctlGetenv = prev })

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}

	got := supervisorServiceEnvMap(data.ExtraEnv)
	for key, want := range stub {
		if got[key] != want {
			t.Fatalf("ExtraEnv[%s] = %q, want %q (all env: %#v)", key, got[key], want, got)
		}
	}
}

// A forked supervisor that exits during startup fails `gc supervisor start`
// at once, naming the exit and the log lines that explain it, instead of
// polling the socket of a dead process for supervisorReadyTimeout and
// pointing at a log file that, in CI, is gone with the test's temp dir
// (ga-96smfk.45: the cause, "API address ... is already in use", was only in
// that log).
func TestWaitForStartedSupervisorReportsAnEarlyExitAtOnce(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)
	logLines := "gc supervisor: started: previous_exit=clean\ngc supervisor: API address 127.0.0.1:42509 is already in use.\n"
	if err := os.WriteFile(supervisorLogPath(), []byte(logLines), 0o644); err != nil {
		t.Fatal(err)
	}
	oldAlive := supervisorAliveHook
	oldTimeout := supervisorReadyTimeout
	oldPoll := supervisorReadyPollInterval
	supervisorAliveHook = func() int { return 0 }
	supervisorReadyTimeout = time.Minute
	supervisorReadyPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorReadyTimeout = oldTimeout
		supervisorReadyPollInterval = oldPoll
	})
	exited := make(chan error, 1)
	exited <- errors.New("exit status 1")

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := waitForStartedSupervisor(&stdout, &stderr, false, "see "+supervisorLogPath(), exited)
	if code == 0 {
		t.Fatalf("waitForStartedSupervisor = 0 for an exited supervisor; stdout=%q", stdout.String())
	}
	if waited := time.Since(start); waited > 10*time.Second {
		t.Fatalf("waited %s for a supervisor that had already exited", waited)
	}
	got := stderr.String()
	for _, want := range []string{"exited before it became ready", "exit status 1", "is already in use"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stderr = %q, want it to contain %q", got, want)
		}
	}
}

// A supervisor that answers on its socket is reported started even when the
// launcher also watches the forked process.
func TestWaitForStartedSupervisorReportsAReadySupervisor(t *testing.T) {
	oldAlive := supervisorAliveHook
	oldPoll := supervisorReadyPollInterval
	calls := 0
	supervisorAliveHook = func() int {
		calls++
		if calls < 3 {
			return 0
		}
		return 4242
	}
	supervisorReadyPollInterval = time.Millisecond
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorReadyPollInterval = oldPoll
	})
	var stdout, stderr bytes.Buffer
	if code := waitForStartedSupervisor(&stdout, &stderr, false, "", make(chan error)); code != 0 {
		t.Fatalf("waitForStartedSupervisor = %d; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Supervisor started (PID 4242)") {
		t.Fatalf("stdout = %q, want the started PID", stdout.String())
	}
}

// When the forked child exits because a concurrent start's instance holds the
// single-instance lock, the start keeps waiting for that instance's socket,
// as it did before the launcher watched its child.
func TestWaitForStartedSupervisorWaitsForAConcurrentInstance(t *testing.T) {
	oldAlive := supervisorAliveHook
	oldPoll := supervisorReadyPollInterval
	oldHeld := supervisorInstanceLockHeld
	var calls atomic.Int32
	supervisorAliveHook = func() int {
		if calls.Add(1) < 20 {
			return 0
		}
		return 4343
	}
	supervisorReadyPollInterval = time.Millisecond
	supervisorInstanceLockHeld = func() bool { return true }
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorReadyPollInterval = oldPoll
		supervisorInstanceLockHeld = oldHeld
	})
	exited := make(chan error, 1)
	exited <- errors.New("exit status 1")
	var stdout, stderr bytes.Buffer
	if code := waitForStartedSupervisor(&stdout, &stderr, false, "", exited); code != 0 {
		t.Fatalf("waitForStartedSupervisor = %d; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "PID 4343") {
		t.Fatalf("stdout = %q, want the concurrent instance's PID", stdout.String())
	}
}

// The log tail keeps the last lines and tolerates a log without a trailing
// newline.
func TestSupervisorLogTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supervisor.log")
	if got := supervisorLogTail(path, 2); got != "" {
		t.Fatalf("tail of a missing log = %q, want empty", got)
	}
	if err := os.WriteFile(path, []byte("one\ntwo\nthree"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := supervisorLogTail(path, 2), "two\nthree\n"; got != want {
		t.Fatalf("tail = %q, want %q", got, want)
	}
}

// TestBuildSupervisorServiceDataPersistsRemoteListOneReadKillSwitch pins the
// remedy for the one-request raw-open listing on an http work store (#10321):
// the controller reads GC_REMOTE_LIST_ONE_READ in the supervisor's process,
// so `GC_REMOTE_LIST_ONE_READ=off gc start` must write it into the service
// file, and a later plain `gc start` must drop it.
func TestBuildSupervisorServiceDataPersistsRemoteListOneReadKillSwitch(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv(beads.RemoteListOneReadEnv, "off")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv); got[beads.RemoteListOneReadEnv] != "off" {
		t.Fatalf("ExtraEnv[%s] = %q, want %q without a GC_SUPERVISOR_ENV opt-in (all env: %#v)", beads.RemoteListOneReadEnv, got[beads.RemoteListOneReadEnv], "off", got)
	}
	systemdContent, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(systemdContent, "Environment="+beads.RemoteListOneReadEnv+`="off"`) {
		t.Fatalf("systemd unit missing %s env:\n%s", beads.RemoteListOneReadEnv, systemdContent)
	}
	launchdContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(launchdContent, "<key>"+beads.RemoteListOneReadEnv+"</key>") {
		t.Fatalf("launchd plist missing %s env:\n%s", beads.RemoteListOneReadEnv, launchdContent)
	}

	t.Setenv(beads.RemoteListOneReadEnv, "")
	data, err = buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if _, ok := supervisorServiceEnvMap(data.ExtraEnv)[beads.RemoteListOneReadEnv]; ok {
		t.Fatalf("ExtraEnv still carries %s after it was unset", beads.RemoteListOneReadEnv)
	}
}
