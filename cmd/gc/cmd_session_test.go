package main

import (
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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/tmux"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/worker"
)

type attachmentAwareProvider struct {
	*runtime.Fake
	sleepCapability runtime.SessionSleepCapability
	pending         *runtime.PendingInteraction
	pendingErr      error
	responded       runtime.InteractionResponse
	respondErr      error
}

func (p *attachmentAwareProvider) SleepCapability(string) runtime.SessionSleepCapability {
	return p.sleepCapability
}

func (p *attachmentAwareProvider) Pending(string) (*runtime.PendingInteraction, error) {
	if p.pendingErr != nil {
		return nil, p.pendingErr
	}
	if p.pending == nil {
		return nil, nil
	}
	pendingCopy := *p.pending
	return &pendingCopy, nil
}

func (p *attachmentAwareProvider) Respond(_ string, response runtime.InteractionResponse) error {
	if p.respondErr != nil {
		return p.respondErr
	}
	p.responded = response
	return nil
}

type transportCapableSessionProvider struct {
	*runtime.Fake
}

func (p *transportCapableSessionProvider) SupportsTransport(transport string) bool {
	return transport == "acp"
}

type routedRejectingSessionProvider struct {
	*runtime.Fake
}

func (p *routedRejectingSessionProvider) SupportsTransport(string) bool {
	return false
}

func (p *routedRejectingSessionProvider) RouteACP(string) {}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Second, "30s"},
		{5 * time.Minute, "5m"},
		{3 * time.Hour, "3h"},
		{48 * time.Hour, "2d"},
	}
	for _, tt := range tests {
		got := formatDuration(tt.d)
		if got != tt.want {
			t.Errorf("formatDuration(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

// TestSessionAttachHelpNamesHerdrAttach pins that the attach help does not
// describe every runtime as tmux: on herdr, attach focuses the session's tab
// and opens herdr's full client.
func TestSessionAttachHelpNamesHerdrAttach(t *testing.T) {
	long := newSessionAttachCmd(io.Discard, io.Discard).Long
	for _, want := range []string{"herdr", "full UI", "tab"} {
		if !strings.Contains(long, want) {
			t.Errorf("gc session attach help does not mention %q:\n%s", want, long)
		}
	}
	if strings.Contains(long, "If the session is active with a live tmux session, reattaches.") {
		t.Errorf("gc session attach help still describes attach as tmux-only:\n%s", long)
	}
}

func TestSessionKillHelpDistinguishesProviderConversationContinuity(t *testing.T) {
	long := newSessionKillCmd(io.Discard, io.Discard).Long
	for _, want := range []string{
		"Gas City bead continuity",
		"provider resume",
		"provider conversation continuity is not guaranteed",
		"lifecycle state to asleep",
		"An idle pool seat (no started work and no ready work) is replaced",
		"holding started or ready work\nrestarts in place on its bead",
		"with no route is kept",
	} {
		if !strings.Contains(long, want) {
			t.Fatalf("session kill help missing %q:\n%s", want, long)
		}
	}
	for _, unwanted := range []string{
		"without losing its conversation history",
		"remains marked as active",
		"without changing its bead state",
	} {
		if strings.Contains(long, unwanted) {
			t.Fatalf("session kill help still carries stale claim %q:\n%s", unwanted, long)
		}
	}
}

func TestSessionExplicitNameForNewSessionTmuxAliasPrecedence(t *testing.T) {
	agent := &config.Agent{
		Name:              "worker",
		MaxActiveSessions: intPtr(3),
		TmuxAlias:         "crew--{{.CityName}}",
	}

	got, err := sessionExplicitNameForNewSession(t.TempDir(), "test-city", nil, agent, "operator")
	if err != nil {
		t.Fatalf("sessionExplicitNameForNewSession: %v", err)
	}
	if got != "crew--test-city" {
		t.Fatalf("explicit name = %q, want tmux_alias to take precedence over --alias", got)
	}
}

func TestSessionExplicitNameForNewSessionRejectsInvalidTmuxAlias(t *testing.T) {
	agent := &config.Agent{
		Name:              "worker",
		MaxActiveSessions: intPtr(3),
		TmuxAlias:         "s-worker",
	}

	_, err := sessionExplicitNameForNewSession(t.TempDir(), "test-city", nil, agent, "")
	if err == nil {
		t.Fatal("sessionExplicitNameForNewSession: want invalid tmux_alias error")
	}
	if !strings.Contains(err.Error(), "reserved prefix") {
		t.Fatalf("sessionExplicitNameForNewSession error = %v, want reserved prefix context", err)
	}
}

func TestSessionExplicitNameForNewSessionReturnsTemplateError(t *testing.T) {
	agent := &config.Agent{
		Name:              "worker",
		MaxActiveSessions: intPtr(3),
		TmuxAlias:         "{{.NotAField}}",
	}

	_, err := sessionExplicitNameForNewSession(t.TempDir(), "test-city", nil, agent, "")
	if err == nil {
		t.Fatal("sessionExplicitNameForNewSession: want template resolution error")
	}
	if !strings.Contains(err.Error(), "resolving tmux_alias") {
		t.Fatalf("sessionExplicitNameForNewSession error = %v, want tmux_alias context", err)
	}
}

func TestSessionExplicitNameForNewSessionAliasKeepsGeneratedNameOff(t *testing.T) {
	agent := &config.Agent{
		Name:              "worker",
		MaxActiveSessions: intPtr(3),
	}

	got, err := sessionExplicitNameForNewSession(t.TempDir(), "test-city", nil, agent, "operator")
	if err != nil {
		t.Fatalf("sessionExplicitNameForNewSession: %v", err)
	}
	if got != "" {
		t.Fatalf("explicit name = %q, want empty when --alias owns the manual identity", got)
	}
}

func TestParsePruneDuration(t *testing.T) {
	tests := []struct {
		input   string
		want    time.Duration
		wantErr bool
	}{
		{"7d", 7 * 24 * time.Hour, false},
		{"1d", 24 * time.Hour, false},
		{"24h", 24 * time.Hour, false},
		{"30m", 30 * time.Minute, false},
		{"-5d", 0, true},
		{"0d", 0, true},
		{"-24h", 0, true},
		{"0h", 0, true},
		{"1.5d", 0, true},
		{"7dd", 0, true},
		{"abc", 0, true},
		{"d", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parsePruneDuration(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("parsePruneDuration(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("parsePruneDuration(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestSessionNewJSONRequiresNoAttach(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdSessionNew([]string{"worker"}, "", "", "", false, true, 0, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("cmdSessionNew --json without --no-attach = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty stdout", stdout.String())
	}
	if !strings.Contains(stderr.String(), "--json requires --no-attach") {
		t.Fatalf("stderr = %q, want --no-attach rationale", stderr.String())
	}
}

func TestParsePruneStates(t *testing.T) {
	tests := []struct {
		input   string
		want    []worker.SessionState
		wantErr bool
	}{
		{"suspended", []worker.SessionState{worker.SessionStateSuspended}, false},
		{"asleep", []worker.SessionState{worker.SessionStateAsleep}, false},
		{"drained", []worker.SessionState{worker.SessionStateDrained}, false},
		{"asleep,suspended", []worker.SessionState{worker.SessionStateAsleep, worker.SessionStateSuspended}, false},
		{"asleep,suspended,drained", []worker.SessionState{worker.SessionStateAsleep, worker.SessionStateSuspended, worker.SessionStateDrained}, false},
		{" suspended , asleep ", []worker.SessionState{worker.SessionStateSuspended, worker.SessionStateAsleep}, false},
		{"ASLEEP", []worker.SessionState{worker.SessionStateAsleep}, false},
		{"suspended,suspended", []worker.SessionState{worker.SessionStateSuspended}, false},
		{"", nil, true},
		{",", nil, true},
		{"active", nil, true},
		{"draining", nil, true},
		{"suspended,bogus", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parsePruneStates(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parsePruneStates(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parsePruneStates(%q) = %v, want %v", tt.input, got, tt.want)
			}
			for i, st := range got {
				if st != tt.want[i] {
					t.Errorf("parsePruneStates(%q)[%d] = %q, want %q", tt.input, i, st, tt.want[i])
				}
			}
		})
	}
}

func TestCmdSessionPruneStateFilterClosesSelectedDormantSessions(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	createSession := func(name string, metadata map[string]string) beads.Bead {
		t.Helper()
		metadata["session_name"] = name
		metadata["template"] = "test"
		created, err := store.Create(beads.Bead{
			Title:    name,
			Type:     session.BeadType,
			Labels:   []string{session.LabelSession},
			Metadata: metadata,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return created
	}
	asleep := createSession("asleep-old", map[string]string{
		"state":    string(session.StateAsleep),
		"slept_at": old,
	})
	suspended := createSession("suspended-old", map[string]string{
		"state":        string(session.StateSuspended),
		"suspended_at": old,
	})
	drained := createSession("drained-old", map[string]string{
		"state":    string(session.StateDrained),
		"drain_at": old,
	})
	active := createSession("active", map[string]string{
		"state": string(session.StateActive),
	})

	var stdout, stderr bytes.Buffer
	if code := cmdSessionPrune("7d", "asleep,suspended,drained", &stdout, &stderr, true); code != 0 {
		t.Fatalf("cmdSessionPrune = %d, want 0; stderr=%s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	var got sessionActionResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v; stdout=%q", err, stdout.String())
	}
	if got.Action != "prune" {
		t.Fatalf("action = %q, want prune; stdout=%q", got.Action, stdout.String())
	}
	if got.State != "asleep,suspended,drained" {
		t.Fatalf("state = %q, want asleep,suspended,drained; stdout=%q", got.State, stdout.String())
	}
	if got.Count == nil || *got.Count != 3 {
		t.Fatalf("count = %v, want 3; stdout=%q", got.Count, stdout.String())
	}

	for _, id := range []string{asleep.ID, suspended.ID, drained.ID} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "closed" {
			t.Fatalf("session %s status = %q, want closed", id, b.Status)
		}
	}
	b, err := store.Get(active.ID)
	if err != nil {
		t.Fatalf("Get(active): %v", err)
	}
	if b.Status != "open" {
		t.Fatalf("active status = %q, want open", b.Status)
	}
}

func TestResolveWorkDir(t *testing.T) {
	cityPath := t.TempDir()
	rigRoot := filepath.Join(t.TempDir(), "my-rig")
	tests := []struct {
		name    string
		cfg     *config.City
		agent   *config.Agent
		want    string
		wantErr bool
	}{
		{
			name:  "city-scoped",
			cfg:   &config.City{Workspace: config.Workspace{Name: "city"}},
			agent: &config.Agent{},
			want:  cityPath,
		},
		{
			name: "work-dir override",
			cfg: &config.City{
				Workspace: config.Workspace{Name: "city"},
				Rigs:      []config.Rig{{Name: "my-rig", Path: rigRoot}},
			},
			agent: &config.Agent{Dir: "my-rig", WorkDir: ".gc/worktrees/{{.Rig}}/refinery"},
			want:  filepath.Join(cityPath, ".gc", "worktrees", "my-rig", "refinery"),
		},
		{
			name: "rig-scoped defaults to configured rig root",
			cfg: &config.City{
				Workspace: config.Workspace{Name: "city"},
				Rigs:      []config.Rig{{Name: "my-rig", Path: rigRoot}},
			},
			agent: &config.Agent{Dir: "my-rig"},
			want:  rigRoot,
		},
		{
			name: "invalid work-dir template returns error",
			cfg: &config.City{
				Workspace: config.Workspace{Name: "city"},
				Rigs:      []config.Rig{{Name: "my-rig", Path: rigRoot}},
			},
			agent:   &config.Agent{Dir: "my-rig", WorkDir: ".gc/worktrees/{{.RigName}}/refinery"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveWorkDir(cityPath, tt.cfg, tt.agent)
			if tt.wantErr {
				if err == nil {
					t.Fatal("resolveWorkDir error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveWorkDir error = %v", err)
			}
			if got != tt.want {
				t.Errorf("resolveWorkDir = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCmdSessionNew_PoolTemplateUsesAliasBackedWorkDirIdentity(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	for _, alias := range []string{"demo/ant-fenrir", "demo/ant-grendel"} {
		stdout.Reset()
		stderr.Reset()
		if code := cmdSessionNew([]string{"demo/ant"}, alias, "", "", true, false, 0, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdSessionNew(%q) = %d, want 0; stderr=%s", alias, code, stderr.String())
		}
	}

	all := sessionBeads(t, cityDir)
	if len(all) != 2 {
		t.Fatalf("session beads = %d, want 2", len(all))
	}

	wantWorkDir := map[string]string{
		"demo/ant-fenrir":  filepath.Join(cityDir, ".gc", "worktrees", "demo", "ants", "ant-fenrir"),
		"demo/ant-grendel": filepath.Join(cityDir, ".gc", "worktrees", "demo", "ants", "ant-grendel"),
	}
	seenWorkDir := make(map[string]string, len(all))
	for _, bead := range all {
		alias := bead.Metadata["alias"]
		want, ok := wantWorkDir[alias]
		if !ok {
			t.Fatalf("unexpected alias %q in bead metadata", alias)
		}
		if got := bead.Metadata["work_dir"]; got != want {
			t.Fatalf("work_dir(%q) = %q, want %q", alias, got, want)
		}
		if otherAlias, collision := seenWorkDir[bead.Metadata["work_dir"]]; collision {
			t.Fatalf("work_dir collision: %q and %q both use %q", otherAlias, alias, bead.Metadata["work_dir"])
		}
		seenWorkDir[bead.Metadata["work_dir"]] = alias
	}
}

func TestCmdSessionNew_PoolTemplateCanonicalizesQualifiedAliasCollisions(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"demo/ant"}, "ant-fenrir", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(first) = %d, want 0; stderr=%s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := cmdSessionNew([]string{"demo/ant"}, "demo/ant-fenrir", "", "", true, false, 0, &stdout, &stderr); code == 0 {
		t.Fatal("cmdSessionNew(second) = 0, want alias conflict")
	}
	if !strings.Contains(stderr.String(), session.ErrSessionAliasExists.Error()) {
		t.Fatalf("stderr = %q, want alias conflict", stderr.String())
	}

	all := sessionBeads(t, cityDir)
	if len(all) != 1 {
		t.Fatalf("session beads = %d, want 1", len(all))
	}
	if got := all[0].Metadata["alias"]; got != "demo/ant-fenrir" {
		t.Fatalf("alias = %q, want canonical qualified alias", got)
	}
}

func TestCmdSessionNew_PoolTemplateBareAliasStillResolves(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"demo/ant"}, "ant-fenrir", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew = %d, want 0; stderr=%s", code, stderr.String())
	}

	cfg, err := loadCityConfig(cityDir)
	if err != nil {
		t.Fatalf("loadCityConfig(%q): %v", cityDir, err)
	}
	store, code := openCityStore(io.Discard, "test")
	if store == nil {
		t.Fatalf("openCityStore = nil, code=%d", code)
	}
	// Session resolution and session-row writes go through the session-class
	// store, as the CLI's own callers do (cliSessionStore): the fixture now
	// matches the production path.
	store = cliSessionStore(store, cfg, cityDir)

	id, err := resolveSessionIDMaterializingNamed(cityDir, cfg, store, "ant-fenrir", nil)
	if err != nil {
		t.Fatalf("resolveSessionIDMaterializingNamed(ant-fenrir): %v", err)
	}
	all := sessionBeads(t, cityDir)
	if len(all) != 1 {
		t.Fatalf("session beads = %d, want 1", len(all))
	}
	if id != all[0].ID {
		t.Fatalf("resolved ID = %q, want %q", id, all[0].ID)
	}
}

func TestCmdSessionNew_PoolTemplateWithoutAliasUsesGeneratedWorkDirIdentity(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	for i := 0; i < 2; i++ {
		stdout.Reset()
		stderr.Reset()
		if code := cmdSessionNew([]string{"demo/ant"}, "", "", "", true, false, 0, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdSessionNew(aliasless #%d) = %d, want 0; stderr=%s", i+1, code, stderr.String())
		}
	}

	all := sessionBeads(t, cityDir)
	if len(all) != 2 {
		t.Fatalf("session beads = %d, want 2", len(all))
	}

	seenSessionName := make(map[string]bool, len(all))
	seenWorkDir := make(map[string]bool, len(all))
	for _, bead := range all {
		if got := bead.Metadata["alias"]; got != "" {
			t.Fatalf("alias = %q, want empty for aliasless pooled session", got)
		}
		sessionName := bead.Metadata["session_name"]
		if sessionName == "" {
			t.Fatal("session_name should be populated for aliasless pooled session")
		}
		if got := bead.Metadata["session_name_explicit"]; got != boolMetadata(true) {
			t.Fatalf("session_name_explicit = %q, want %q", got, boolMetadata(true))
		}
		if !strings.HasPrefix(sessionName, "ant-adhoc-") {
			t.Fatalf("session_name = %q, want ant-adhoc-*", sessionName)
		}
		if seenSessionName[sessionName] {
			t.Fatalf("duplicate session_name %q for aliasless pooled sessions", sessionName)
		}
		seenSessionName[sessionName] = true
		workDir := bead.Metadata["work_dir"]
		if filepath.Dir(workDir) != filepath.Join(cityDir, ".gc", "worktrees", "demo", "ants") {
			t.Fatalf("work_dir(%q) parent = %q, want %q", sessionName, filepath.Dir(workDir), filepath.Join(cityDir, ".gc", "worktrees", "demo", "ants"))
		}
		base := filepath.Base(workDir)
		if base == "ant" {
			t.Fatalf("work_dir(%q) base = %q, want unique generated identity", sessionName, base)
		}
		if !strings.HasPrefix(base, "ant-adhoc-") {
			t.Fatalf("work_dir(%q) base = %q, want ant-adhoc-*", sessionName, base)
		}
		if seenWorkDir[workDir] {
			t.Fatalf("duplicate work_dir %q for aliasless pooled sessions", workDir)
		}
		seenWorkDir[workDir] = true
		if got := bead.Metadata["agent_name"]; got != "demo/"+sessionName {
			t.Fatalf("agent_name(%q) = %q, want %q", sessionName, got, "demo/"+sessionName)
		}
	}
}

func TestCmdSessionNew_ACPTemplatePersistsStoredMCPMetadata(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-mcp-")
	t.Setenv("GC_CITY", cityDir)
	writePoolACPSessionCityTOML(t, cityDir)
	writeCatalogFile(t, cityDir, "mcp/identity.template.toml", `
name = "identity"
command = "/bin/mcp"
args = ["{{.AgentName}}", "{{.WorkDir}}", "{{.TemplateName}}"]
`)

	sockPath := filepath.Join(cityDir, ".gc", "controller.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	defer lis.Close() //nolint:errcheck

	commands := make(chan string, 3)
	errCh := make(chan error, 1)
	go func() {
		defer close(commands)
		for i := 0; i < 3; i++ {
			conn, err := lis.Accept()
			if err != nil {
				errCh <- err
				return
			}
			buf := make([]byte, 64)
			n, err := conn.Read(buf)
			if err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			reply := "ok\n"
			if cmd == "ping\n" {
				reply = "123\n"
			}
			if _, err := conn.Write([]byte(reply)); err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			conn.Close() //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"demo/ant"}, "", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(acp) = %d, want 0; stderr=%s", code, stderr.String())
	}

	gotCommands := make([]string, 0, 3)
	deadline := time.After(2 * time.Second)
	for len(gotCommands) < 3 {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("controller socket: %v", err)
			}
		case cmd, ok := <-commands:
			if !ok {
				if len(gotCommands) != 3 {
					t.Fatalf("controller commands = %v, want ping plus 2 pokes", gotCommands)
				}
				break
			}
			gotCommands = append(gotCommands, cmd)
		case <-deadline:
			t.Fatalf("timed out waiting for controller pokes, got %v", gotCommands)
		}
	}

	bead := onlySessionBead(t, cityDir)
	if got := bead.Metadata[session.MCPIdentityMetadataKey]; got == "" {
		t.Fatal("mcp_identity metadata = empty, want persisted identity")
	}
	if got, want := bead.Metadata[session.MCPIdentityMetadataKey], bead.Metadata["agent_name"]; got != want {
		t.Fatalf("mcp_identity = %q, want agent_name %q", got, want)
	}
	if got := bead.Metadata[session.MCPServersSnapshotMetadataKey]; got == "" {
		t.Fatal("mcp_servers_snapshot metadata = empty, want persisted snapshot")
	}

	servers, err := session.DecodeMCPServersSnapshot(bead.Metadata[session.MCPServersSnapshotMetadataKey])
	if err != nil {
		t.Fatalf("DecodeMCPServersSnapshot: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("len(snapshot) = %d, want 1", len(servers))
	}
	if got, want := servers[0].Args[0], bead.Metadata[session.MCPIdentityMetadataKey]; got != want {
		t.Fatalf("snapshot Args[0] = %q, want %q", got, want)
	}
	if got, want := servers[0].Args[1], bead.Metadata["work_dir"]; got != want {
		t.Fatalf("snapshot Args[1] = %q, want %q", got, want)
	}
	if got, want := servers[0].Args[2], "demo/ant"; got != want {
		t.Fatalf("snapshot Args[2] = %q, want %q", got, want)
	}
}

func TestCmdSessionNew_CustomACPProviderDefaultsAgentSessionToACP(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	oldBuild := buildSessionProviderByName
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })
	buildSessionProviderByName = func(cfg *config.City, name string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
		if name == "acp" {
			return &transportCapableSessionProvider{Fake: runtime.NewFake()}, nil
		}
		return oldBuild(cfg, name, sc, cityName, cityPath)
	}

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolProviderDefaultACPSessionCityTOML(t, cityDir)
	writeCatalogFile(t, cityDir, "mcp/identity.template.toml", `
name = "identity"
command = "/bin/mcp"
args = ["{{.AgentName}}", "{{.WorkDir}}", "{{.TemplateName}}"]
`)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"demo/ant"}, "", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(custom provider acp default) = %d, want 0; stderr=%s", code, stderr.String())
	}

	bead := onlySessionBead(t, cityDir)
	if got := bead.Metadata["transport"]; got != "acp" {
		t.Fatalf("transport = %q, want %q", got, "acp")
	}
	if got := bead.Metadata[session.MCPServersSnapshotMetadataKey]; got == "" {
		t.Fatal("mcp_servers_snapshot metadata = empty, want persisted snapshot")
	}
}

func TestCmdSessionNewRejectsExplicitTmuxAgentWhenCitySessionProviderIsACP(t *testing.T) {
	t.Setenv("GC_BEADS", "file")

	oldBuild := buildSessionProviderByName
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })
	buildSessionProviderByName = func(cfg *config.City, name string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
		if name == "acp" {
			return &transportCapableSessionProvider{Fake: runtime.NewFake()}, nil
		}
		return oldBuild(cfg, name, sc, cityName, cityPath)
	}

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolACPCityExplicitTmuxAgentTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"demo/ant"}, "", "", "", true, false, 0, &stdout, &stderr); code == 0 {
		t.Fatalf("cmdSessionNew(explicit tmux on ACP city) = %d, want failure", code)
	}
	if !strings.Contains(stderr.String(), "requires tmux transport") {
		t.Fatalf("stderr = %q, want tmux transport error", stderr.String())
	}
	if got := sessionBeads(t, cityDir); len(got) != 0 {
		t.Fatalf("session bead count = %d, want 0", len(got))
	}
}

func TestCmdSessionNew_PoolTemplateRejectsAliasMatchingConcreteIdentity(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writePoolSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"demo/ant"}, "", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(aliasless) = %d, want 0; stderr=%s", code, stderr.String())
	}

	all := sessionBeads(t, cityDir)
	if len(all) != 1 {
		t.Fatalf("session beads = %d, want 1", len(all))
	}
	sessionName := all[0].Metadata["session_name"]
	if sessionName == "" {
		t.Fatal("session_name should be populated for aliasless pooled session")
	}

	stdout.Reset()
	stderr.Reset()
	if code := cmdSessionNew([]string{"demo/ant"}, "demo/"+sessionName, "", "", true, false, 0, &stdout, &stderr); code == 0 {
		t.Fatal("cmdSessionNew(alias collision) = 0, want conflict")
	}
	if !strings.Contains(stderr.String(), session.ErrSessionAliasExists.Error()) {
		t.Fatalf("stderr = %q, want alias conflict", stderr.String())
	}
}

// NOTE: session kill is tested via internal/session.Manager.Kill which
// delegates to Provider.Stop. The CLI layer (cmdSessionKill) is a thin
// wrapper that resolves the session ID and calls mgr.Kill, so it does
// not warrant a separate unit test beyond integration coverage.

// NOTE: session nudge is tested implicitly — the critical path components
// (resolveAgentIdentity, sessionName, Provider.Nudge) each have dedicated
// tests. The CLI layer (cmdSessionNudge) is a thin integration wrapper.

func TestShouldAttachNewSession(t *testing.T) {
	tests := []struct {
		name      string
		noAttach  bool
		transport string
		want      bool
	}{
		{name: "default transport attaches", noAttach: false, transport: "", want: true},
		{name: "explicit no-attach wins", noAttach: true, transport: "", want: false},
		{name: "acp skips attach", noAttach: false, transport: "acp", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldAttachNewSession(tt.noAttach, tt.transport); got != tt.want {
				t.Fatalf("shouldAttachNewSession(%v, %q) = %v, want %v", tt.noAttach, tt.transport, got, tt.want)
			}
		})
	}
}

func TestBuildAttachmentCache_CachesWorkerObservedAttachmentState(t *testing.T) {
	cache := buildAttachmentCache([]session.Info{
		{SessionName: "active-attached", State: session.StateActive, Attached: true},
		{SessionName: "active-detached", State: session.StateActive, Attached: false},
		{SessionName: "sleeping", State: session.StateAsleep, Attached: false},
		{SessionName: "suspended", State: session.StateSuspended, Attached: false},
		{State: session.StateActive, Attached: true},
	}, func(info session.Info) (bool, error) {
		if info.SessionName == "sleeping" {
			return true, nil
		}
		return info.Attached, nil
	})

	if len(cache) != 4 {
		t.Fatalf("cache entries = %d, want 4", len(cache))
	}
	if got, ok := cache["active-attached"]; !ok || !got {
		t.Fatalf("cache[active-attached] = (%v, %v), want (true, true)", got, ok)
	}
	if got, ok := cache["active-detached"]; !ok || got {
		t.Fatalf("cache[active-detached] = (%v, %v), want (false, true)", got, ok)
	}
	if got, ok := cache["sleeping"]; !ok || !got {
		t.Fatalf("cache[sleeping] = (%v, %v), want (true, true)", got, ok)
	}
	if got, ok := cache["suspended"]; !ok || got {
		t.Fatalf("cache[suspended] = (%v, %v), want (false, true)", got, ok)
	}
}

func TestBuildAttachmentCache_UsesSessionInfoForActiveSessions(t *testing.T) {
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "sleeping", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sp.SetAttached("active", false)
	sp.SetAttached("sleeping", true)

	cache := buildAttachmentCache([]session.Info{
		{SessionName: "active", State: session.StateActive, Attached: true},
		{SessionName: "sleeping", State: session.StateAsleep, Attached: false},
	}, func(info session.Info) (bool, error) {
		if info.State == session.StateActive || sp == nil {
			return info.Attached, nil
		}
		return sessionAttachedForWakeReason(sp, info.SessionName), nil
	})

	if got, ok := cache["active"]; !ok || !got {
		t.Fatalf("cache[active] = (%v, %v), want (true, true)", got, ok)
	}
	if got, ok := cache["sleeping"]; !ok || !got {
		t.Fatalf("cache[sleeping] = (%v, %v), want (true, true)", got, ok)
	}

	activeCalls := 0
	activeRunningCalls := 0
	sleepingCalls := 0
	sleepingRunningCalls := 0
	for _, call := range sp.Calls {
		switch call.Method {
		case "IsAttached", "IsAttachedWithError":
			switch call.Name {
			case "active":
				activeCalls++
			case "sleeping":
				sleepingCalls++
			}
		case "IsRunning":
			switch call.Name {
			case "active":
				activeRunningCalls++
			case "sleeping":
				sleepingRunningCalls++
			}
		}
	}
	if activeCalls != 0 {
		t.Fatalf("IsAttached(active) calls = %d, want 0", activeCalls)
	}
	if activeRunningCalls != 0 {
		t.Fatalf("IsRunning(active) calls = %d, want 0", activeRunningCalls)
	}
	if sleepingCalls != 1 {
		t.Fatalf("IsAttached(sleeping) calls = %d, want 1", sleepingCalls)
	}
	if sleepingRunningCalls != 1 {
		t.Fatalf("IsRunning(sleeping) calls = %d, want 1", sleepingRunningCalls)
	}
}

func TestSessionListTargetPrefersAlias(t *testing.T) {
	info := session.Info{
		Alias:       "hal",
		SessionName: "s-gc-123",
		Title:       "debug auth flow",
	}

	if got := sessionListTarget(info); got != "hal" {
		t.Fatalf("sessionListTarget(alias) = %q, want %q", got, "hal")
	}
	if got := sessionListTitle(info); got != "debug auth flow" {
		t.Fatalf("sessionListTitle(title) = %q, want %q", got, "debug auth flow")
	}
}

func TestSessionListTargetFallsBackToSessionName(t *testing.T) {
	info := session.Info{
		SessionName: "s-gc-123",
	}

	if got := sessionListTarget(info); got != "s-gc-123" {
		t.Fatalf("sessionListTarget(session_name) = %q, want %q", got, "s-gc-123")
	}
	if got := sessionListTitle(info); got != "-" {
		t.Fatalf("sessionListTitle(empty) = %q, want %q", got, "-")
	}
}

func TestSessionListTitleTruncatesLongHumanTitle(t *testing.T) {
	info := session.Info{Title: "this is a very long session title that should be truncated"}

	got := sessionListTitle(info)
	if got != "this is a very long session..." {
		t.Fatalf("sessionListTitle(truncate) = %q, want %q", got, "this is a very long session...")
	}
}

func TestBuildResumeCommandUsesResolvedProviderCommand(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", Provider: "wrapped"},
		},
		Providers: map[string]config.ProviderSpec{
			"wrapped": {
				DisplayName:       "Wrapped Gemini",
				Command:           "aimux",
				Args:              []string{"run", "gemini", "--", "--approval-mode", "yolo"},
				PathCheck:         "true", // use /usr/bin/true so LookPath succeeds in CI
				ReadyPromptPrefix: "> ",
				Env: map[string]string{
					"GC_HOME": "/tmp/gc-accept-home",
				},
			},
		},
	}

	info := session.Info{
		Template: "mayor",
		Command:  "gemini --approval-mode yolo",
		Provider: "wrapped",
		WorkDir:  "/tmp/workdir",
	}

	cmd, hints := buildResumeCommand(t.TempDir(), cfg, info, "", nil, io.Discard)
	if got, want := cmd, "aimux run gemini -- --approval-mode yolo"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
	if got, want := hints.WorkDir, "/tmp/workdir"; got != want {
		t.Fatalf("hints.WorkDir = %q, want %q", got, want)
	}
	if got, want := hints.ReadyPromptPrefix, "> "; got != want {
		t.Fatalf("hints.ReadyPromptPrefix = %q, want %q", got, want)
	}
	if got, want := hints.Env["GC_HOME"], "/tmp/gc-accept-home"; got != want {
		t.Fatalf("hints.Env[GC_HOME] = %q, want %q", got, want)
	}
}

func TestBuildResumeCommandIncludesSettingsAndDefaultArgs(t *testing.T) {
	cityDir := t.TempDir()
	// Write a .gc/settings.json so settingsArgs finds it.
	gcDir := filepath.Join(cityDir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gcDir, "settings.json"), []byte(`{"hooks":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: builtinProviderAliasesForTest("claude"),
		Agents: []config.Agent{
			{Name: "mayor", Provider: "claude"},
		},
	}
	info := session.Info{
		Template:   "mayor",
		Command:    "claude",
		Provider:   "claude",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
		ResumeFlag: "--resume",
	}

	cmd, _ := buildResumeCommand(cityDir, cfg, info, "", nil, io.Discard)

	// Must include --settings pointing to .gc/settings.json.
	wantSettings := fmt.Sprintf("--settings %q", filepath.Join(gcDir, "settings.json"))
	if !strings.Contains(cmd, "--settings") {
		t.Fatalf("resume command missing --settings:\n  got: %s", cmd)
	}
	if !strings.Contains(cmd, wantSettings) {
		t.Fatalf("resume command has wrong --settings path:\n  got:  %s\n  want: ...%s...", cmd, wantSettings)
	}
	if got := strings.Count(cmd, "--settings"); got != 1 {
		t.Fatalf("resume command has %d --settings flags, want 1:\n  got: %s", got, cmd)
	}

	// Must include --resume flag.
	if !strings.Contains(cmd, "--resume abc-123") {
		t.Fatalf("resume command missing --resume flag:\n  got: %s", cmd)
	}

	// Must include default args (--dangerously-skip-permissions for claude).
	if !strings.Contains(cmd, "--dangerously-skip-permissions") {
		t.Fatalf("resume command missing default args:\n  got: %s", cmd)
	}
}

func TestBuildResumeCommandUsesBuiltinAncestorForClaudeSettings(t *testing.T) {
	cityDir := t.TempDir()
	base := "builtin:claude"
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", Provider: "claude-max"},
		},
		Providers: map[string]config.ProviderSpec{
			"claude-max": {Base: &base},
		},
	}
	info := session.Info{
		Template: "mayor",
		Command:  "claude",
		Provider: "claude-max",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _ := buildResumeCommand(cityDir, cfg, info, "", nil, io.Discard)

	wantSettings := fmt.Sprintf("--settings %q", filepath.Join(cityDir, ".gc", "settings.json"))
	if !strings.Contains(cmd, wantSettings) {
		t.Fatalf("wrapped Claude resume command missing settings:\n  got:  %s\n  want: ...%s...", cmd, wantSettings)
	}
	if got := strings.Count(cmd, "--settings"); got != 1 {
		t.Fatalf("wrapped Claude resume command has %d --settings flags, want 1:\n  got: %s", got, cmd)
	}
}

func TestBuildResumeCommandIncludesWrappedCodexResumeDefaults(t *testing.T) {
	cityDir := t.TempDir()
	base := "builtin:codex"
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "codex-mini"},
		},
		Providers: map[string]config.ProviderSpec{
			"codex-mini": {
				Base:    &base,
				Command: "aimux",
				Args: []string{
					"run", "codex", "--",
					"--dangerously-bypass-approvals-and-sandbox",
					"-m", "gpt-5.3-codex",
					"-c", "model_reasoning_effort=\"medium\"",
				},
				PathCheck:     "true",
				ResumeCommand: "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.3-codex resume {{.SessionKey}}",
			},
		},
	}
	info := session.Info{
		Template:   "worker",
		Command:    "codex",
		Provider:   "codex-mini",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(cityDir, cfg, info, "", nil, io.Discard)
	want := "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.3-codex resume -c model_reasoning_effort=medium abc-123"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildResumeCommandAppliesTemplateOverrides(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "codex-provider"},
		},
		Providers: map[string]config.ProviderSpec{
			"codex-provider": {
				Command:    "codex",
				ResumeFlag: "--resume",
				OptionsSchema: []config.ProviderOption{
					{
						Key: "permission_mode",
						Choices: []config.OptionChoice{
							{Value: "default", FlagArgs: []string{"--ask-for-approval", "on-request"}},
							{Value: "plan", FlagArgs: []string{"--ask-for-approval", "never"}},
						},
					},
				},
			},
		},
	}
	info := session.Info{
		Template:   "worker",
		Command:    "codex --ask-for-approval on-request",
		Provider:   "codex-provider",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(t.TempDir(), cfg, info, "", map[string]string{
		"template_overrides": `{"permission_mode":"plan"}`,
	}, io.Discard)
	want := "codex --resume abc-123 --ask-for-approval never"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildResumeCommandAppliesTemplateOverridesToExplicitResumeCommand(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "codex-provider"},
		},
		Providers: map[string]config.ProviderSpec{
			"codex-provider": {
				Command:       "codex",
				ResumeCommand: "codex resume {{.SessionKey}} --ask-for-approval on-request",
				OptionsSchema: []config.ProviderOption{
					{
						Key: "permission_mode",
						Choices: []config.OptionChoice{
							{Value: "default", FlagArgs: []string{"--ask-for-approval", "on-request"}},
							{Value: "plan", FlagArgs: []string{"--ask-for-approval", "never"}},
						},
					},
				},
			},
		},
	}
	info := session.Info{
		Template:   "worker",
		Command:    "codex --ask-for-approval on-request",
		Provider:   "codex-provider",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(t.TempDir(), cfg, info, "", map[string]string{
		"template_overrides": `{"permission_mode":"plan"}`,
	}, io.Discard)
	want := "codex resume --ask-for-approval never abc-123"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildResumeCommandFallsBackToDefaultArgsWhenOverridesInvalid(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "codex-provider"},
		},
		Providers: map[string]config.ProviderSpec{
			"codex-provider": {
				Command:    "codex",
				Args:       []string{"--ask-for-approval", "on-request"},
				ResumeFlag: "--resume",
				OptionsSchema: []config.ProviderOption{
					{
						Key: "permission_mode",
						Choices: []config.OptionChoice{
							{Value: "default", FlagArgs: []string{"--ask-for-approval", "on-request"}},
							{Value: "plan", FlagArgs: []string{"--ask-for-approval", "never"}},
						},
					},
				},
			},
		},
	}
	info := session.Info{
		Template:   "worker",
		Command:    "codex",
		Provider:   "codex-provider",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(t.TempDir(), cfg, info, "", map[string]string{
		"template_overrides": `{"permission_mode":"invalid"}`,
	}, io.Discard)
	want := "codex --resume abc-123 --ask-for-approval on-request"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildResumeCommandProviderKindSkipsTemplateCollision(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "runner", Provider: "agent-provider"},
		},
		Providers: map[string]config.ProviderSpec{
			"runner": {
				Command:    "true",
				Args:       []string{"provider"},
				ResumeFlag: "--resume",
			},
			"agent-provider": {
				Command:    "true",
				Args:       []string{"agent"},
				ResumeFlag: "--resume",
			},
		},
	}
	info := session.Info{
		Template:   "runner",
		Command:    "stale",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(t.TempDir(), cfg, info, "provider", nil, io.Discard)
	want := "true provider --resume abc-123"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildResumeCommandManualProviderMetadataSkipsTemplateCollision(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "runner", Provider: "agent-provider"},
		},
		Providers: map[string]config.ProviderSpec{
			"runner": {
				Command:    "true",
				Args:       []string{"provider"},
				ResumeFlag: "--resume",
			},
			"agent-provider": {
				Command:    "true",
				Args:       []string{"agent"},
				ResumeFlag: "--resume",
			},
		},
	}
	info := session.Info{
		Template:   "runner",
		Provider:   "runner",
		Command:    "stale",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(t.TempDir(), cfg, info, "", map[string]string{
		"session_origin": "manual",
	}, io.Discard)
	want := "true provider --resume abc-123"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildResumeCommandProviderKindPrefersPersistedProvider(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"stored-provider": {
				Command:    "true",
				Args:       []string{"stored"},
				ResumeFlag: "--resume",
			},
			"template-provider": {
				Command:    "true",
				Args:       []string{"template"},
				ResumeFlag: "--resume",
			},
		},
	}
	info := session.Info{
		Template:   "template-provider",
		Provider:   "stored-provider",
		Command:    "stale",
		WorkDir:    "/tmp/workdir",
		SessionKey: "abc-123",
	}

	cmd, _ := buildResumeCommand(t.TempDir(), cfg, info, "provider", nil, io.Discard)
	want := "true stored --resume abc-123"
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestSessionReason_FallsThroughToProviderForSleepingAttachment(t *testing.T) {
	provider := runtime.NewFake()
	if err := provider.Start(context.Background(), "sleeping-worker", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cfg := &config.City{}
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "sleeping-worker",
			"state":        "asleep",
		},
	}
	info := session.Info{
		ID:          "gc-1",
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "sleeping-worker",
		Attached:    false,
	}
	wrapped := &attachmentCachingProvider{
		Provider: provider,
		cache: buildAttachmentCache([]session.Info{info}, func(info session.Info) (bool, error) {
			return info.SessionName == "sleeping-worker", nil
		}),
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		cfg,
		wrapped,
		nil,
		nil,
	)
	if reason != string(WakeAttached) {
		t.Fatalf("sessionReason = %q, want %q", reason, WakeAttached)
	}
}

// TestSessionReason_IndexMissReturnsDash pins the miss-path guard: a session
// missing from the reason-projection index (infoIndex) must render "-", never a
// zero-value session.Info fed to wakeReasonsInfo (which would silently emit a
// wrong REASON cell). WI-6 R5: the projection reads only the typed Info snapshot
// (the raw beadIndex is gone — Info.SessionCircuitState carries the last field
// the display reason needed), so infoIndex is the single guarded index.
func TestSessionReason_IndexMissReturnsDash(t *testing.T) {
	bead := beads.Bead{
		ID:     "gc-miss",
		Status: "open",
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "worker-miss",
			"state":        "asleep",
			"sleep_reason": "user-hold",
		},
	}
	s := session.Info{
		ID:          "gc-miss",
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "worker-miss",
	}
	full := seedSessionInfo(bead)
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}

	// Missing from infoIndex → "-".
	if got := sessionReason(s, map[string]session.Info{}, cfg, nil, nil, nil); got != "-" {
		t.Fatalf("sessionReason(missing from infoIndex) = %q, want -", got)
	}
	// Sanity: present renders the real reason, so the guard above is not trivially
	// returning "-" for a resolvable session.
	if got := sessionReason(s, map[string]session.Info{s.ID: full}, cfg, nil, nil, nil); got != "user-hold" {
		t.Fatalf("sessionReason(present) = %q, want user-hold", got)
	}
}

func TestSessionReason_SleepReasonOverridesWakeReason(t *testing.T) {
	provider := runtime.NewFake()
	if err := provider.Start(context.Background(), "sleeping-worker", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cfg := &config.City{}
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "sleeping-worker",
			"state":        "asleep",
			"sleep_reason": "idle-timeout",
		},
	}
	info := session.Info{
		ID:          "gc-1",
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "sleeping-worker",
		Attached:    false,
	}
	wrapped := &attachmentCachingProvider{
		Provider: provider,
		cache: buildAttachmentCache([]session.Info{info}, func(info session.Info) (bool, error) {
			return info.SessionName == "sleeping-worker", nil
		}),
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		cfg,
		wrapped,
		nil,
		nil,
	)
	if reason != "idle-timeout" {
		t.Fatalf("sessionReason = %q, want idle-timeout before wake reasons", reason)
	}
}

func TestSessionReason_ResetPendingLiveRuntimeOverridesOtherReasons(t *testing.T) {
	provider := runtime.NewFake()
	if err := provider.Start(context.Background(), "worker-live", runtime.Config{Command: "echo"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cfg := &config.City{
		Agents: []config.Agent{{
			Name:         "worker",
			StartCommand: "true",
		}},
	}
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":                  "worker",
			"session_name":              "worker-live",
			"state":                     "asleep",
			"sleep_reason":              "user-hold",
			"pin_awake":                 "true",
			"restart_requested":         "true",
			sessionCircuitStateMetadata: circuitOpen.String(),
		},
	}
	before := cloneSessionReasonMetadata(bead.Metadata)
	info := session.Info{
		ID:          bead.ID,
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "worker-live",
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		cfg,
		provider,
		nil,
		nil,
	)
	if reason != resetPendingReason {
		t.Fatalf("sessionReason = %q, want %q", reason, resetPendingReason)
	}
	assertStringMapEqual(t, bead.Metadata, before)
}

func TestSessionReason_ResetPendingNotLiveFallsBack(t *testing.T) {
	provider := runtime.NewFake()
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":          "worker",
			"session_name":      "worker-not-live",
			"state":             "asleep",
			"sleep_reason":      "user-hold",
			"restart_requested": "true",
		},
	}
	before := cloneSessionReasonMetadata(bead.Metadata)
	info := session.Info{
		ID:          bead.ID,
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "worker-not-live",
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		nil,
		provider,
		nil,
		nil,
	)
	if reason != "user-hold" {
		t.Fatalf("sessionReason = %q, want user-hold for non-live runtime", reason)
	}
	assertStringMapEqual(t, bead.Metadata, before)
}

func TestSessionReason_CircuitOpenMetadataVisible(t *testing.T) {
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":                     "worker",
			"session_name":                 "worker-circuit",
			"state":                        "asleep",
			"sleep_reason":                 "user-hold",
			sessionCircuitStateMetadata:    circuitOpen.String(),
			sessionCircuitRestartsMetadata: `["2026-04-10T12:00:00Z"]`,
		},
	}
	before := cloneSessionReasonMetadata(bead.Metadata)
	info := session.Info{
		ID:          bead.ID,
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "worker-circuit",
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		nil,
		runtime.NewFake(),
		nil,
		nil,
	)
	if reason != "circuit-open" {
		t.Fatalf("sessionReason = %q, want circuit-open", reason)
	}
	assertStringMapEqual(t, bead.Metadata, before)
}

func TestSessionReason_CircuitOpenNonMatchingMetadataFallsBack(t *testing.T) {
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":                  "worker",
			"session_name":              "worker-circuit",
			"state":                     "asleep",
			"sleep_reason":              "user-hold",
			sessionCircuitStateMetadata: "open",
		},
	}
	before := cloneSessionReasonMetadata(bead.Metadata)
	info := session.Info{
		ID:          bead.ID,
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "worker-circuit",
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		nil,
		runtime.NewFake(),
		nil,
		nil,
	)
	if reason != "user-hold" {
		t.Fatalf("sessionReason = %q, want user-hold for non-matching circuit metadata", reason)
	}
	assertStringMapEqual(t, bead.Metadata, before)
}

func TestSessionReason_PriorityMatrix(t *testing.T) {
	const agentName = "worker"
	cfg := &config.City{
		Agents: []config.Agent{{
			Name:              agentName,
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(3),
		}},
	}
	poolDesired := map[string]int{agentName: 1}

	newBead := func(metadata map[string]string) beads.Bead {
		base := map[string]string{
			"template":     agentName,
			"session_name": "worker-session",
			"state":        "asleep",
		}
		for k, v := range metadata {
			base[k] = v
		}
		return beads.Bead{
			ID:       "gc-1",
			Status:   "open",
			Metadata: base,
		}
	}
	newInfo := func(sessionName string) session.Info {
		return session.Info{
			ID:          "gc-1",
			Template:    agentName,
			State:       session.StateAsleep,
			SessionName: sessionName,
		}
	}

	tests := []struct {
		name        string
		metadata    map[string]string
		cfg         *config.City
		poolDesired map[string]int
		live        bool
		want        string
	}{
		{
			name: "reset-pending beats circuit open and sleep",
			metadata: map[string]string{
				"restart_requested":         "true",
				sessionCircuitStateMetadata: circuitOpen.String(),
				"sleep_reason":              "idle-timeout",
				"pool_slot":                 "1",
			},
			cfg:         cfg,
			poolDesired: poolDesired,
			live:        true,
			want:        resetPendingReason,
		},
		{
			name: "circuit-open beats sleep reason",
			metadata: map[string]string{
				sessionCircuitStateMetadata: circuitOpen.String(),
				"sleep_reason":              "idle-timeout",
				"pool_slot":                 "1",
			},
			cfg:         cfg,
			poolDesired: poolDesired,
			want:        circuitOpenReason,
		},
		{
			name: "sleep reason beats wake config",
			metadata: map[string]string{
				"sleep_reason": "idle-timeout",
				"pool_slot":    "1",
			},
			cfg:         cfg,
			poolDesired: poolDesired,
			want:        "idle-timeout",
		},
		{
			name: "wake config falls through after blocking states",
			metadata: map[string]string{
				"pool_slot": "1",
			},
			cfg:         cfg,
			poolDesired: poolDesired,
			want:        string(WakeConfig),
		},
		{
			name: "no config fallback remains empty reason",
			metadata: map[string]string{
				"pool_slot": "1",
			},
			want: "-",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := runtime.NewFake()
			sessionName := "worker-session"
			if tt.live {
				if err := provider.Start(context.Background(), sessionName, runtime.Config{Command: "echo"}); err != nil {
					t.Fatalf("Start: %v", err)
				}
			}
			bead := newBead(tt.metadata)
			before := cloneSessionReasonMetadata(bead.Metadata)

			reason := sessionReason(
				newInfo(sessionName),
				map[string]session.Info{bead.ID: seedSessionInfo(bead)},
				tt.cfg,
				provider,
				tt.poolDesired,
				nil,
			)
			if reason != tt.want {
				t.Fatalf("sessionReason = %q, want %q", reason, tt.want)
			}
			assertStringMapEqual(t, bead.Metadata, before)
		})
	}
}

func cloneSessionReasonMetadata(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func assertStringMapEqual(t *testing.T, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("metadata length = %d, want %d; got=%v want=%v", len(got), len(want), got, want)
	}
	for k, wantValue := range want {
		if got[k] != wantValue {
			t.Fatalf("metadata[%q] = %q, want %q; got=%v want=%v", k, got[k], wantValue, got, want)
		}
	}
}

func TestSessionReason_OmitsExpiredLifecycleHold(t *testing.T) {
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "sleeping-worker",
			"state":        "asleep",
			"held_until":   time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		},
	}
	info := session.Info{
		ID:          "gc-1",
		Template:    "worker",
		State:       session.StateAsleep,
		SessionName: "sleeping-worker",
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		nil,
		runtime.NewFake(),
		nil,
		nil,
	)
	if reason != "-" {
		t.Fatalf("sessionReason = %q, want - after expired hold", reason)
	}
}

func TestSessionReason_SuppressesWakeReasonsForHistoricalArchivedBead(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker"}},
	}
	bead := beads.Bead{
		ID:     "gc-1",
		Status: "open",
		Metadata: map[string]string{
			"template":                 "worker",
			"session_name":             "old-worker",
			"state":                    "archived",
			"continuity_eligible":      "false",
			"configured_named_session": "true",
			"configured_named_mode":    "always",
			"pin_awake":                "true",
		},
	}
	info := session.Info{
		ID:          "gc-1",
		Template:    "worker",
		State:       session.StateArchived,
		SessionName: "old-worker",
	}

	reason := sessionReason(
		info,
		map[string]session.Info{bead.ID: seedSessionInfo(bead)},
		cfg,
		runtime.NewFake(),
		nil,
		nil,
	)
	if reason != "-" {
		t.Fatalf("sessionReason = %q, want - for historical archived bead", reason)
	}
}

// TestSessionReason_MultiReasonColumnCharacterization pins the exact
// comma-joined REASON cell that `gc session` emits today. It is a
// byte-identical gate: the wake-helper cleanup (ga-6aaj6q) retires the legacy
// drain/dependency wake path but must not change what the CLI displays, which
// still runs through evaluateWakeReasonsInfo. If a literal ever drifts, this test
// fails and forces a deliberate decision rather than a silent regression.
func TestSessionReason_MultiReasonColumnCharacterization(t *testing.T) {
	const agentName = "worker"
	const sessionName = "reason-worker"
	cfg := &config.City{
		Agents: []config.Agent{{Name: agentName}},
	}

	newBead := func(state string, extra map[string]string) beads.Bead {
		md := map[string]string{
			"template":     agentName,
			"session_name": sessionName,
			"state":        state,
		}
		for k, v := range extra {
			md[k] = v
		}
		return beads.Bead{ID: "gc-1", Status: "open", Metadata: md}
	}
	newInfo := func(state session.State) session.Info {
		return session.Info{
			ID:          "gc-1",
			Template:    agentName,
			State:       state,
			SessionName: sessionName,
		}
	}
	attachingProvider := func(attached bool) runtime.Provider {
		return &attachmentCachingProvider{
			Provider: runtime.NewFake(),
			cache: buildAttachmentCache([]session.Info{newInfo(session.StateActive)}, func(session.Info) (bool, error) {
				return attached, nil
			}),
		}
	}

	type matchMode int
	const (
		matchExact matchMode = iota
		matchContains
		matchSuffix
	)

	tests := []struct {
		name        string
		bead        beads.Bead
		info        session.Info
		provider    runtime.Provider
		poolDesired map[string]int
		readyWait   map[string]bool
		mode        matchMode
		want        string
	}{
		{
			name:        "active pool session attached emits ordered multi-reason cell",
			bead:        newBead("active", nil),
			info:        newInfo(session.StateActive),
			provider:    attachingProvider(true),
			poolDesired: map[string]int{agentName: 1},
			mode:        matchExact,
			want:        "session,config,attached",
		},
		{
			name:      "asleep session with ready wait shows wait reason",
			bead:      newBead("asleep", nil),
			info:      newInfo(session.StateAsleep),
			provider:  runtime.NewFake(),
			readyWait: map[string]bool{"gc-1": true},
			mode:      matchContains,
			want:      string(WakeWait),
		},
		{
			name:        "pin_awake appends pin as the final reason",
			bead:        newBead("active", map[string]string{"pin_awake": "true"}),
			info:        newInfo(session.StateActive),
			provider:    attachingProvider(false),
			poolDesired: map[string]int{agentName: 1},
			mode:        matchSuffix,
			want:        "," + string(WakePin),
		},
		{
			name:     "no reasons collapses to dash",
			bead:     newBead("asleep", nil),
			info:     newInfo(session.StateAsleep),
			provider: runtime.NewFake(),
			mode:     matchExact,
			want:     "-",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := cloneSessionReasonMetadata(tt.bead.Metadata)
			got := sessionReason(
				tt.info,
				map[string]session.Info{tt.bead.ID: seedSessionInfo(tt.bead)},
				cfg,
				tt.provider,
				tt.poolDesired,
				tt.readyWait,
			)
			switch tt.mode {
			case matchExact:
				if got != tt.want {
					t.Fatalf("sessionReason = %q, want %q", got, tt.want)
				}
			case matchContains:
				if !strings.Contains(got, tt.want) {
					t.Fatalf("sessionReason = %q, want it to contain %q", got, tt.want)
				}
			case matchSuffix:
				if !strings.HasSuffix(got, tt.want) {
					t.Fatalf("sessionReason = %q, want it to end with %q", got, tt.want)
				}
			}
			assertStringMapEqual(t, tt.bead.Metadata, before)
		})
	}
}

func TestAttachmentCachingProvider_DelegatesSleepCapability(t *testing.T) {
	provider := &attachmentAwareProvider{
		Fake:            runtime.NewFake(),
		sleepCapability: runtime.SessionSleepCapabilityTimedOnly,
	}
	wrapped := &attachmentCachingProvider{Provider: provider, cache: map[string]bool{}}

	if got := resolveSleepCapability(wrapped, "worker"); got != runtime.SessionSleepCapabilityTimedOnly {
		t.Fatalf("resolveSleepCapability = %q, want %q", got, runtime.SessionSleepCapabilityTimedOnly)
	}
}

func TestAttachmentCachingProvider_DelegatesPendingInteraction(t *testing.T) {
	provider := &attachmentAwareProvider{
		Fake: runtime.NewFake(),
		pending: &runtime.PendingInteraction{
			RequestID: "req-1",
			Kind:      "approval",
		},
	}
	wrapped := &attachmentCachingProvider{Provider: provider, cache: map[string]bool{}}

	if !pendingInteractionReady(wrapped, "worker") {
		t.Fatal("pendingInteractionReady should delegate to wrapped provider")
	}

	response := worker.InteractionResponse{RequestID: "req-1", Action: "approve"}
	if err := workerRespondSessionTargetWithConfig("", nil, provider, nil, "worker", response); err != nil {
		t.Fatalf("Respond error = %v", err)
	}
	if provider.responded.RequestID != response.RequestID || provider.responded.Action != response.Action {
		t.Fatalf("responded = %+v, want request_id=%q action=%q", provider.responded, response.RequestID, response.Action)
	}
}

func TestAttachmentCachingProvider_RejectsUnsupportedInteraction(t *testing.T) {
	wrapped := &attachmentCachingProvider{cache: map[string]bool{}}

	pending, err := workerSessionTargetPendingWithConfig("", nil, wrapped, nil, "worker")
	if err != nil {
		t.Fatalf("Pending error = %v, want nil for unsupported interaction", err)
	}
	if pending != nil {
		t.Fatalf("Pending = %+v, want nil for unsupported interaction", pending)
	}
	if err := workerRespondSessionTargetWithConfig("", nil, wrapped, nil, "worker", worker.InteractionResponse{Action: "approve"}); !errors.Is(err, runtime.ErrInteractionUnsupported) {
		t.Fatalf("Respond error = %v, want ErrInteractionUnsupported", err)
	}
}

func TestSessionNewAliasOwner_UsesConfiguredNamedIdentity(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "mayor"},
			{Name: "worker", MaxActiveSessions: intPtr(3)},
		},
		NamedSessions: []config.NamedSession{
			{Template: "mayor"},
		},
	}

	if got := sessionNewAliasOwner(cfg, &cfg.Agents[0]); got != "mayor" {
		t.Fatalf("sessionNewAliasOwner(mayor) = %q, want mayor", got)
	}
	if got := sessionNewAliasOwner(cfg, &cfg.Agents[1]); got != "" {
		t.Fatalf("sessionNewAliasOwner(worker) = %q, want empty", got)
	}
}

func TestCmdSessionListJSONNoSessionsReturnsEmptyEnvelope(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionList("", "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionList(--json) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if strings.Contains(stdout.String(), "No sessions found") {
		t.Fatalf("stdout = %q, want JSON only", stdout.String())
	}
	var got sessionListJSON
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not a JSON session list object: %v; stdout=%q", err, stdout.String())
	}
	if got.SchemaVersion != "1" {
		t.Fatalf("schema_version = %q, want 1; stdout=%q", got.SchemaVersion, stdout.String())
	}
	if got.Sessions == nil {
		t.Fatalf("sessions JSON = nil, want empty array; stdout=%q", stdout.String())
	}
	if len(got.Sessions) != 0 || got.Summary.Total != 0 {
		t.Fatalf("sessions = %d summary=%+v, want empty; stdout=%q", len(got.Sessions), got.Summary, stdout.String())
	}
}

func TestRenderSessionListFromAPIJSONUsesSnakeCaseSessionFields(t *testing.T) {
	var stdout bytes.Buffer
	code := renderSessionListFromAPI(api.CachedRead[[]api.SessionListView]{
		AgeSeconds: 1.25,
		Body: []api.SessionListView{
			{
				ID:          "gc-abc",
				Template:    "worker",
				State:       "active",
				Reason:      "assigned",
				Title:       "Worker session",
				Alias:       "worker-1",
				SessionName: "worker-gc-abc",
				WorkDir:     "/tmp/gc/workspaces/worker",
				CreatedAt:   time.Date(2026, 4, 23, 10, 0, 0, 0, time.UTC),
				LastActive:  time.Date(2026, 4, 23, 12, 0, 0, 0, time.UTC),
				Attached:    true,
				Running:     true,
				LastOutput:  "ready",
			},
		},
	}, "", "", true, &stdout, &bytes.Buffer{})
	if code != 0 {
		t.Fatalf("renderSessionListFromAPI(--json) = %d, want 0", code)
	}
	out := stdout.String()
	for _, want := range []string{`"id"`, `"session_name"`, `"work_dir"`, `"created_at"`, `"last_active"`, `"last_output"`, `"filters"`, `"summary"`, `"closed"`, `"name"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("API JSON output missing %s:\n%s", want, out)
		}
	}
	for _, oldName := range []string{`"ID"`, `"SessionName"`, `"CreatedAt"`, `"LastActive"`, `"LastOutput"`} {
		if strings.Contains(out, oldName) {
			t.Fatalf("API JSON output contains Go field name %s:\n%s", oldName, out)
		}
	}

	var got struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v; stdout=%q", err, out)
	}
	if len(got.Sessions) != 1 {
		t.Fatalf("sessions length = %d, want 1; stdout=%s", len(got.Sessions), out)
	}
	if got.Sessions[0]["session_name"] != "worker-gc-abc" {
		t.Fatalf("session_name = %#v, want worker-gc-abc; row=%#v", got.Sessions[0]["session_name"], got.Sessions[0])
	}
	if got.Sessions[0]["work_dir"] != "/tmp/gc/workspaces/worker" {
		t.Fatalf("work_dir = %#v, want /tmp/gc/workspaces/worker; row=%#v", got.Sessions[0]["work_dir"], got.Sessions[0])
	}
}

func TestRenderSessionListFromAPIHumanIncludesTitleAndWorkDir(t *testing.T) {
	var stdout bytes.Buffer
	code := renderSessionListFromAPI(api.CachedRead[[]api.SessionListView]{
		Body: []api.SessionListView{
			{
				ID:          "gc-abc",
				Template:    "gascity-packs/packer.packsmith",
				State:       "active",
				Reason:      "assigned",
				Title:       "jjw: update workspace docs",
				Alias:       "worker-1",
				SessionName: "worker-gc-abc",
				WorkDir:     "/tmp/gc/.gc/workspaces/gascity-packs/packs/jjw",
				CreatedAt:   time.Date(2026, 4, 23, 10, 0, 0, 0, time.UTC),
				LastActive:  time.Date(2026, 4, 23, 12, 0, 0, 0, time.UTC),
			},
		},
	}, "", "", false, &stdout, &bytes.Buffer{})
	if code != 0 {
		t.Fatalf("renderSessionListFromAPI() = %d, want 0", code)
	}
	out := stdout.String()
	for _, want := range []string{"TITLE", "WORKDIR", "LAST NUDGE", "jjw: update workspace docs", "/tmp/gc/.gc/workspaces/gascity-packs/packs/jjw"} {
		if !strings.Contains(out, want) {
			t.Fatalf("API human output missing %q:\n%s", want, out)
		}
	}
}

// TestCmdSessionList_RendersLastNudgeColumn pins the table rendering of the
// "LAST NUDGE" column added by the warm-idle ACP nudge fix: the header is
// emitted, sessions stamped with metadata.last_nudge_delivered_at render as
// "<duration> ago", and sessions without the stamp fall back to "-".
func TestCmdSessionList_RendersLastNudgeColumn(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}

	nudgeStamp := time.Now().Add(-2*time.Hour - 30*time.Minute).UTC().Format(time.RFC3339)
	if _, err := store.Create(beads.Bead{
		Title:  "nudged-session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":                       "nudged-session",
			"template":                           "worker",
			"state":                              "asleep",
			"work_dir":                           "/tmp/gc/workspaces/nudged",
			session.MetadataLastNudgeDeliveredAt: nudgeStamp,
		},
	}); err != nil {
		t.Fatalf("store.Create(nudged session bead): %v", err)
	}

	if _, err := store.Create(beads.Bead{
		Title:  "quiet-session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "quiet-session",
			"template":     "worker",
			"state":        "asleep",
			"work_dir":     "/tmp/gc/workspaces/quiet",
		},
	}); err != nil {
		t.Fatalf("store.Create(quiet session bead): %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSessionList("", "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionList() = %d, want 0; stderr=%s", code, stderr.String())
	}

	out := stdout.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) < 1 || !strings.Contains(lines[0], "LAST NUDGE") {
		t.Fatalf("missing LAST NUDGE column header; first line = %q\nfull output:\n%s", firstLine(lines), out)
	}
	if !strings.Contains(lines[0], "WORKDIR") {
		t.Fatalf("missing WORKDIR column header; first line = %q\nfull output:\n%s", firstLine(lines), out)
	}
	if !strings.Contains(out, "/tmp/gc/workspaces/nudged") || !strings.Contains(out, "/tmp/gc/workspaces/quiet") {
		t.Fatalf("output missing session work dirs:\n%s", out)
	}
	if !strings.Contains(out, "2h ago") {
		t.Fatalf("output missing formatted LAST NUDGE (want %q) for nudged session:\n%s", "2h ago", out)
	}

	nudgedRow := findRowContaining(lines, "nudged-session")
	if nudgedRow == "" {
		t.Fatalf("output missing row for nudged session:\n%s", out)
	}
	if got := lastField(nudgedRow); got != "ago" {
		t.Fatalf("nudged-session row last field = %q, want %q; row=%q", got, "ago", nudgedRow)
	}

	quietRow := findRowContaining(lines, "quiet-session")
	if quietRow == "" {
		t.Fatalf("output missing row for quiet session:\n%s", out)
	}
	if got := lastField(quietRow); got != "-" {
		t.Fatalf("quiet-session LAST NUDGE = %q, want %q; row=%q", got, "-", quietRow)
	}
}

func TestCmdSessionListJSONOmitZeroLastNudgeDeliveredAt(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}

	nudgeStamp := time.Now().Add(-5 * time.Minute).UTC().Truncate(time.Second)
	if _, err := store.Create(beads.Bead{
		Title:  "nudged-session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":                       "nudged-session",
			"template":                           "worker",
			"state":                              "asleep",
			session.MetadataLastNudgeDeliveredAt: nudgeStamp.Format(time.RFC3339),
		},
	}); err != nil {
		t.Fatalf("store.Create(nudged session bead): %v", err)
	}

	if _, err := store.Create(beads.Bead{
		Title:  "quiet-session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "quiet-session",
			"template":     "worker",
			"state":        "asleep",
		},
	}); err != nil {
		t.Fatalf("store.Create(quiet session bead): %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSessionList("", "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionList(--json) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), `"last_nudge_delivered_at": "0001-01-01`) {
		t.Fatalf("stdout contains zero-time last nudge timestamp:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "LastNudgeDeliveredAt") {
		t.Fatalf("stdout uses Go field name for last nudge timestamp:\n%s", stdout.String())
	}

	var got sessionListJSON
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not a JSON session list object: %v; stdout=%q", err, stdout.String())
	}
	quiet := sessionListJSONRowBySessionName(got.Sessions, "quiet-session")
	if quiet == nil {
		t.Fatalf("missing quiet-session row in JSON output:\n%s", stdout.String())
	}
	if quiet.LastNudgeDeliveredAt != nil {
		t.Fatalf("quiet-session last_nudge_delivered_at present, want omitted: %#v", quiet)
	}

	nudged := sessionListJSONRowBySessionName(got.Sessions, "nudged-session")
	if nudged == nil {
		t.Fatalf("missing nudged-session row in JSON output:\n%s", stdout.String())
	}
	if got, want := nudged.LastNudgeDeliveredAt.Format(time.RFC3339), nudgeStamp.Format(time.RFC3339); got != want {
		t.Fatalf("nudged-session last_nudge_delivered_at = %#v, want %q; row=%#v", got, want, nudged)
	}
}

func TestCmdSessionPeekJSONSuccessIsJSONOnly(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	fakeProvider := runtime.NewFake()
	fakeProvider.SetPeekOutput("runtime-session", "hello\nworld\n")
	oldBuild := buildSessionProviderByName
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return fakeProvider, nil
	}
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	b, err := store.Create(beads.Bead{
		Title:  "json peek session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "runtime-session",
			"template":     "worker",
			"state":        "awake",
			"work_dir":     cityDir,
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session): %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSessionPeek([]string{b.ID}, 2, true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionPeek(--json) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout lines = %d, want 1 JSONL record: %q", len(lines), stdout.String())
	}
	var got sessionPeekJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not parseable JSON: %v\n%s", err, stdout.String())
	}
	if got.SchemaVersion != "1" || got.SessionID != b.ID || got.Output != "hello\nworld\n" || got.LineCount != 2 {
		t.Fatalf("peek JSON = %+v", got)
	}
}

func sessionListJSONRowBySessionName(rows []sessionListJSONRow, name string) *sessionListJSONRow {
	for _, row := range rows {
		if row.SessionName == name {
			return &row
		}
	}
	return nil
}

func firstLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}

func findRowContaining(lines []string, needle string) string {
	for _, line := range lines {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

func lastField(row string) string {
	fields := strings.Fields(row)
	if len(fields) == 0 {
		return ""
	}
	return fields[len(fields)-1]
}

func TestCmdSessionNew_AllowsReservedNamedAliasWithController(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-new-")
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	sockPath := filepath.Join(cityDir, ".gc", "controller.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	defer lis.Close() //nolint:errcheck

	commands := make(chan string, 3)
	errCh := make(chan error, 1)
	go func() {
		defer close(commands)
		for i := 0; i < 3; i++ {
			conn, err := lis.Accept()
			if err != nil {
				errCh <- err
				return
			}
			buf := make([]byte, 64)
			n, err := conn.Read(buf)
			if err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			reply := "ok\n"
			if cmd == "ping\n" {
				reply = "123\n"
			}
			if _, err := conn.Write([]byte(reply)); err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			conn.Close() //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "mayor", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(controller) = %d, want 0; stderr=%s", code, stderr.String())
	}

	gotCommands := make([]string, 0, 3)
	deadline := time.After(2 * time.Second)
	for len(gotCommands) < 3 {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("controller socket: %v", err)
			}
		case cmd, ok := <-commands:
			if !ok {
				if len(gotCommands) != 3 {
					t.Fatalf("controller commands = %v, want ping plus 2 pokes", gotCommands)
				}
				break
			}
			gotCommands = append(gotCommands, cmd)
		case <-deadline:
			t.Fatalf("timed out waiting for controller pokes, got %v", gotCommands)
		}
	}
	b := onlySessionBead(t, cityDir)
	// The probe poke is key-less; the post-create enqueue carries the new
	// session's key.
	wantCommands := []string{"ping\n", "poke\n", keyedPokeCommand(reconcilekey.Session(b.ID)) + "\n"}
	for i, want := range wantCommands {
		if gotCommands[i] != want {
			t.Fatalf("controller command %d = %q, want %q", i, gotCommands[i], want)
		}
	}
	if got := b.Metadata["alias"]; got != "mayor" {
		t.Fatalf("alias = %q, want mayor", got)
	}
	if got := b.Metadata["state"]; got != string(session.StateStartPending) {
		t.Fatalf("state = %q, want start-pending", got)
	}
}

func TestCmdSessionNew_AllowsReservedNamedAliasWithoutController(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "mayor", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(fallback) = %d, want 0; stderr=%s", code, stderr.String())
	}

	b := onlySessionBead(t, cityDir)
	if got := b.Metadata["alias"]; got != "mayor" {
		t.Fatalf("alias = %q, want mayor", got)
	}
	if got := b.Metadata["session_name"]; got == "" {
		t.Fatal("session_name should be populated on fallback create")
	}
}

func TestCmdSessionNew_IgnoresUnmanagedSupervisorSocket(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_HOME", shortSocketTempDir(t, "gc-home-"))
	t.Setenv("XDG_RUNTIME_DIR", shortSocketTempDir(t, "gc-run-"))

	cityDir := shortSocketTempDir(t, "gc-session-city-")
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	if err := os.MkdirAll(filepath.Dir(supervisorSocketPath()), 0o755); err != nil {
		t.Fatalf("MkdirAll(supervisor socket dir): %v", err)
	}
	lis, err := net.Listen("unix", supervisorSocketPath())
	if err != nil {
		t.Fatalf("Listen(%q): %v", supervisorSocketPath(), err)
	}
	defer lis.Close() //nolint:errcheck

	commandCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		conn, err := lis.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close() //nolint:errcheck
		buf := make([]byte, 64)
		n, err := conn.Read(buf)
		if err != nil {
			errCh <- err
			return
		}
		commandCh <- string(buf[:n])
	}()

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "mayor", "", "", true, false, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(unmanaged supervisor) = %d, want 0; stderr=%s", code, stderr.String())
	}

	select {
	case cmd := <-commandCh:
		t.Fatalf("unexpected supervisor command %q for unmanaged city", cmd)
	case err := <-errCh:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("supervisor socket accept/read: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
	}

	b := onlySessionBead(t, cityDir)
	if got := b.Metadata["session_name"]; got == "" {
		t.Fatal("session_name should be populated on direct fallback create")
	}
	if got := b.Metadata["state"]; got == "creating" {
		t.Fatalf("state = %q, want direct-start state (not creating)", got)
	}
}

// newSupervisorDownSessionCity writes the named-session fixture city under a
// test GC_HOME and runtime dir in which no controller or supervisor socket
// listens, as while a supervisor restarts.
func newSupervisorDownSessionCity(t *testing.T) string {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_HOME", shortSocketTempDir(t, "gc-home-"))
	t.Setenv("XDG_RUNTIME_DIR", shortSocketTempDir(t, "gc-run-"))
	cityDir := shortSocketTempDir(t, "gc-session-city-")
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)
	return cityDir
}

// registerCityWithSupervisorForTest registers cityDir under the fixture's
// workspace name in the test GC_HOME's supervisor registry without starting a
// supervisor.
func registerCityWithSupervisorForTest(t *testing.T, cityDir string) {
	t.Helper()
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityDir, namedSessionTestWorkspace); err != nil {
		t.Fatalf("Register(%q): %v", cityDir, err)
	}
}

// writeCorruptSupervisorRegistryForTest writes a cities.toml that cannot be
// parsed at the test GC_HOME's registry path and returns that path.
func writeCorruptSupervisorRegistryForTest(t *testing.T) string {
	t.Helper()
	path := supervisor.RegistryPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("[[cities]\npath = \"unterminated\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
	return path
}

// neverStartedDeadlineForTest is the RFC 3339 deadline by which a controller
// must start the deferred session b before the reconciler rolls it back: its
// pending_create_started_at plus pendingCreateNeverStartedTimeout.
func neverStartedDeadlineForTest(t *testing.T, b beads.Bead) string {
	t.Helper()
	started, err := time.Parse(time.RFC3339, b.Metadata["pending_create_started_at"])
	if err != nil {
		t.Fatalf("pending_create_started_at = %q: %v", b.Metadata["pending_create_started_at"], err)
	}
	return started.Add(pendingCreateNeverStartedTimeout).UTC().Format(time.RFC3339)
}

// assertDeferredSessionBead fails unless b was created for the reconciler to
// start: start-pending with the pending-create claim.
func assertDeferredSessionBead(t *testing.T, b beads.Bead) {
	t.Helper()
	if got := b.Metadata["state"]; got != string(session.StateStartPending) {
		t.Fatalf("state = %q, want %q (deferred to the reconciler)", got, session.StateStartPending)
	}
	if got := b.Metadata["pending_create_claim"]; got != "true" {
		t.Fatalf("pending_create_claim = %q, want true", got)
	}
}

func TestCmdSessionNewRegisteredCitySupervisorDownDefersStart(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "", "", "", true, true, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(registered, supervisor down) = %d, want 0; stderr=%s", code, stderr.String())
	}
	var got sessionNewJSON
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("decoding JSON %q: %v", stdout.String(), err)
	}
	if !got.DeferredStart {
		t.Fatalf("deferred_start = false, want true; stdout=%s", stdout.String())
	}
	b := onlySessionBead(t, cityDir)
	assertDeferredSessionBead(t, b)
	if got.SessionID != b.ID {
		t.Fatalf("session_id = %q, want %q", got.SessionID, b.ID)
	}
	errText := stderr.String()
	if n := strings.Count(errText, "gc session new: warning: poke failed:"); n != 1 {
		t.Fatalf("poke-failed warnings = %d, want 1; stderr=%s", n, errText)
	}
	for _, want := range []string{b.ID, "gc supervisor start", "rolled back if none has started it by " + neverStartedDeadlineForTest(t, b)} {
		if !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	}
}

// TestCmdSessionNewRegisteredCitySupervisorDownDoesNotWaitToAttach covers an
// attaching gc session new whose poke reached no controller: it returns once
// the bead is written and says how to start and attach, instead of waiting
// for a start that cannot come until the supervisor runs.
func TestCmdSessionNewRegisteredCitySupervisorDownDoesNotWaitToAttach(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "", "", "", false, false, time.Millisecond, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(attach, supervisor down) = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	b := onlySessionBead(t, cityDir)
	assertDeferredSessionBead(t, b)
	out := stdout.String()
	if strings.Contains(out, "Waiting for session to start...") {
		t.Fatalf("stdout = %q, want no wait for a start no controller will make", out)
	}
	for _, want := range []string{"gc supervisor start", "by " + neverStartedDeadlineForTest(t, b) + ", or the reconciler rolls this session back", "gc session attach " + b.ID} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout = %q, want it to contain %q", out, want)
		}
	}
}

// TestCmdSessionNewWaitsToAttachWhileAControllerIsUp covers an attaching gc
// session new whose probe poke failed while a controller is up: one that
// answers ping but not the poke, or one that came up after the probe and
// answers the enqueue. Either starts the session at its next reconcile, so
// the command waits for the start, bounded by --wait-timeout, instead of
// telling the operator to start the supervisor.
func TestCmdSessionNewWaitsToAttachWhileAControllerIsUp(t *testing.T) {
	for _, tc := range []struct {
		name string
		// respond answers each command line the city's controller socket gets.
		respond         func(line string) string
		registered      bool
		wantPokeWarning bool
	}{
		{
			name: "controller answers ping but not the poke",
			respond: func(line string) string {
				if line == "ping" {
					return "4242\n"
				}
				return ""
			},
			wantPokeWarning: true,
		},
		{
			name: "controller answers only the enqueue",
			respond: func(line string) string {
				if strings.HasPrefix(line, pokeKeyedCommandPrefix) {
					return "ok\n"
				}
				return ""
			},
			registered: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := newSupervisorDownSessionCity(t)
			if tc.registered {
				registerCityWithSupervisorForTest(t, cityDir)
			}
			startFakeUnixSocket(t, controllerSocketPath(cityDir), tc.respond)

			var stdout, stderr bytes.Buffer
			code := cmdSessionNew([]string{"mayor"}, "", "", "", false, false, time.Millisecond, &stdout, &stderr)
			out, errText := stdout.String(), stderr.String()
			// Nothing in the test starts the session, so the wait times out.
			if code != 1 || !strings.Contains(errText, "did not start within") {
				t.Fatalf("cmdSessionNew = %d, want 1 from the bounded wait timing out; stdout=%s stderr=%s", code, out, errText)
			}
			if !strings.Contains(out, "Waiting for session to start...") {
				t.Fatalf("stdout = %q, want the wait for the controller's start", out)
			}
			if strings.Contains(out, "No controller answered") || strings.Contains(out, "gc supervisor start") {
				t.Fatalf("stdout = %q, want no supervisor advice while a controller is up", out)
			}
			assertDeferredSessionBead(t, onlySessionBead(t, cityDir))
			if got := strings.Contains(errText, "gc session new: warning: poke failed:"); got != tc.wantPokeWarning {
				t.Fatalf("stderr = %q; poke-failed warning = %v, want %v", errText, got, tc.wantPokeWarning)
			}
		})
	}
}

// TestCmdSessionPinRegisteredCitySupervisorDownDefersNamedStart pins a
// configured named session with no bead yet in a registered city whose
// supervisor is down: the row the pin materializes is left start-pending for
// the reconciler, and one warning says a controller starts it. Pin clears
// the pending-create claim, so the row is never rolled back and the warning
// states no limit.
func TestCmdSessionPinRegisteredCitySupervisorDownDefersNamedStart(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionPin([]string{"mayor"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionPin(registered, supervisor down) = %d, want 0; stderr=%s", code, stderr.String())
	}
	b := onlySessionBead(t, cityDir)
	if got := b.Metadata["state"]; got != string(session.StateStartPending) {
		t.Fatalf("state = %q, want %q (left for the reconciler, not started here)", got, session.StateStartPending)
	}
	if got := b.Metadata["pin_awake"]; got != "true" {
		t.Fatalf("pin_awake = %q, want true", got)
	}
	errText := stderr.String()
	if n := strings.Count(errText, "gc session pin: warning: poke failed:"); n != 1 {
		t.Fatalf("poke-failed warnings = %d, want 1; stderr=%s", n, errText)
	}
	for _, want := range []string{b.ID, "gc supervisor start"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	}
	if strings.Contains(errText, "rolled back") {
		t.Fatalf("stderr = %q, want no rollback limit for a row with no pending-create claim", errText)
	}
}

// TestDeferredSessionStartRollsBackAfterNeverStartedTimeout pins the limit gc
// session new states for a start it defers to the reconciler while no
// controller runs: a bead-only create, the row worker.CreateModeDeferred
// writes, that a controller first reconciles within
// pendingCreateNeverStartedTimeout is started, and one it first reconciles
// after that is rolled back.
func TestDeferredSessionStartRollsBackAfterNeverStartedTimeout(t *testing.T) {
	limit := fmt.Sprintf("%d minutes", int(pendingCreateNeverStartedTimeout/time.Minute))
	if help := newSessionNewCmd(io.Discard, io.Discard).Long; !strings.Contains(help, limit) {
		t.Fatalf("gc session new help does not state the %s limit:\n%s", limit, help)
	}
	t.Run("controller back within the limit", func(t *testing.T) {
		h := newSessionChaosHarness(t, 20261028)
		h.createSessionIntent()
		h.env.clk.Advance(pendingCreateNeverStartedTimeout - time.Minute)
		h.reconcileTick()
		h.assertStarted()
	})
	t.Run("controller back after the limit", func(t *testing.T) {
		h := newSessionChaosHarness(t, 20261028)
		h.createSessionIntent()
		h.env.clk.Advance(pendingCreateNeverStartedTimeout + time.Minute)
		h.reconcileTick()
		b := h.mustBead()
		if b.Status != "closed" || b.Metadata["state"] != string(session.StateFailedCreate) {
			t.Fatalf("status = %q, state = %q, want closed %q", b.Status, b.Metadata["state"], session.StateFailedCreate)
		}
		if h.env.sp.IsRunning(h.sessionName) {
			t.Fatalf("runtime %q started after the never-started timeout", h.sessionName)
		}
	})
}

// TestCmdSessionNewCorruptRegistryFailsLoudly: a cities.toml that cannot be
// parsed is not read as "unregistered", so gc session new refuses to start the
// session in this process and names the registry file.
func TestCmdSessionNewCorruptRegistryFailsLoudly(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registryPath := writeCorruptSupervisorRegistryForTest(t)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "", "", "", true, false, 0, &stdout, &stderr); code == 0 {
		t.Fatalf("cmdSessionNew(corrupt registry) = 0, want non-zero; stdout=%s", stdout.String())
	}
	errText := stderr.String()
	for _, want := range []string{registryPath, "parsing registry"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	}
	if all := sessionBeads(t, cityDir); len(all) != 0 {
		t.Fatalf("session beads = %d, want 0", len(all))
	}
}

// TestCmdSessionNewUnregisteredCityStartsDirectly: a city absent from the
// supervisor registry, with no controller, still starts the session in this
// process.
func TestCmdSessionNewUnregisteredCityStartsDirectly(t *testing.T) {
	for _, tc := range []struct {
		name     string
		register func(t *testing.T)
	}{
		{name: "no registry file", register: func(*testing.T) {}},
		{name: "other city registered", register: func(t *testing.T) {
			other := shortSocketTempDir(t, "gc-other-city-")
			if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(other, "other-city"); err != nil {
				t.Fatalf("Register(%q): %v", other, err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := newSupervisorDownSessionCity(t)
			tc.register(t)

			var stdout, stderr bytes.Buffer
			if code := cmdSessionNew([]string{"mayor"}, "", "", "", true, true, 0, &stdout, &stderr); code != 0 {
				t.Fatalf("cmdSessionNew(unregistered) = %d, want 0; stderr=%s", code, stderr.String())
			}
			var got sessionNewJSON
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatalf("decoding JSON %q: %v", stdout.String(), err)
			}
			if got.DeferredStart {
				t.Fatalf("deferred_start = true, want false; stdout=%s", stdout.String())
			}
			b := onlySessionBead(t, cityDir)
			if state := b.Metadata["state"]; state == string(session.StateStartPending) || state == "creating" {
				t.Fatalf("state = %q, want a direct-start state", state)
			}
			if strings.Contains(stderr.String(), "poke failed") {
				t.Fatalf("stderr = %q, want no poke-failed warning", stderr.String())
			}
		})
	}
}

// TestCmdSessionNewLiveControllerPokeFailureDefers: a controller that answers
// ping owns the start even when its poke fails, so the session is left
// start-pending for it with the poke-failed warning.
func TestCmdSessionNewLiveControllerPokeFailureDefers(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	startFakeUnixSocket(t, controllerSocketPath(cityDir), func(line string) string {
		if line == "ping" {
			return "4242\n"
		}
		return ""
	})

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"mayor"}, "", "", "", true, true, 0, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionNew(live controller, poke fails) = %d, want 0; stderr=%s", code, stderr.String())
	}
	var got sessionNewJSON
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("decoding JSON %q: %v", stdout.String(), err)
	}
	if !got.DeferredStart {
		t.Fatalf("deferred_start = false, want true; stdout=%s", stdout.String())
	}
	assertDeferredSessionBead(t, onlySessionBead(t, cityDir))
	if !strings.Contains(stderr.String(), "gc session new: warning: poke failed:") {
		t.Fatalf("stderr = %q, want the poke-failed warning", stderr.String())
	}
}

// TestCmdSessionAttachRegisteredCitySupervisorDownLeavesNamedStartToReconciler
// attaches to a configured named session with no bead yet in a registered
// city whose supervisor is down. The row the resolution materializes is left
// start-pending for the reconciler, with one warning saying so, and attach
// does not start it from this process: it says how to start the supervisor
// and attach, and fails.
func TestCmdSessionAttachRegisteredCitySupervisorDownLeavesNamedStartToReconciler(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionAttach([]string{"mayor"}, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdSessionAttach(registered, supervisor down) = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	b := onlySessionBead(t, cityDir)
	assertDeferredSessionBead(t, b)
	if strings.Contains(stdout.String(), "Attaching to session") {
		t.Fatalf("stdout = %q, want no attach to a session no controller has started", stdout.String())
	}
	errText := stderr.String()
	if n := strings.Count(errText, "session materialize: warning: poke failed:"); n != 1 {
		t.Fatalf("deferred-start warnings = %d, want 1; stderr=%s", n, errText)
	}
	for _, want := range []string{"not attaching", "gc supervisor start", "by " + neverStartedDeadlineForTest(t, b) + ", or the reconciler rolls this session back", "gc session attach " + b.ID} {
		if !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	}
}

// TestCmdSessionAttachRegisteredCitySupervisorDownLeavesDeferredSessionToReconciler
// attaches, while the supervisor is still down, to the session an earlier gc
// session new --no-attach left to the reconciler: attach does not start it
// from this process either.
func TestCmdSessionAttachRegisteredCitySupervisorDownLeavesDeferredSessionToReconciler(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)
	if code := cmdSessionNew([]string{"mayor"}, "", "", "", true, true, 0, io.Discard, io.Discard); code != 0 {
		t.Fatalf("cmdSessionNew(--no-attach) = %d, want 0", code)
	}
	created := onlySessionBead(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionAttach([]string{created.ID}, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdSessionAttach(deferred session, supervisor down) = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	b := onlySessionBead(t, cityDir)
	if b.ID != created.ID {
		t.Fatalf("session bead = %s, want %s", b.ID, created.ID)
	}
	assertDeferredSessionBead(t, b)
	if errText := stderr.String(); !strings.Contains(errText, "not attaching") || !strings.Contains(errText, "gc supervisor start") {
		t.Fatalf("stderr = %q, want the not-attaching notice", errText)
	}
}

// TestCmdSessionAttachUnregisteredCityStartsNamedSession: in an unregistered
// city with no controller, attach still starts and attaches the named
// session in this process.
func TestCmdSessionAttachUnregisteredCityStartsNamedSession(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionAttach([]string{"mayor"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionAttach(unregistered) = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Attaching to session") {
		t.Fatalf("stdout = %q, want the attach", stdout.String())
	}
	if state := onlySessionBead(t, cityDir).Metadata["state"]; state == string(session.StateStartPending) {
		t.Fatalf("state = %q, want a session this process started", state)
	}
	if errText := stderr.String(); strings.Contains(errText, "not attaching") || strings.Contains(errText, "poke failed") {
		t.Fatalf("stderr = %q, want no deferral", errText)
	}
}

// TestCmdSessionSubmitRegisteredCitySupervisorDownLeavesNamedStartToReconciler
// submits to a configured named session with no bead yet in a registered city
// whose supervisor is down. The default intent queues the message for the
// session the reconciler starts and reports the deferred start once; an intent
// that would start the runtime in this process is refused.
func TestCmdSessionSubmitRegisteredCitySupervisorDownLeavesNamedStartToReconciler(t *testing.T) {
	t.Run("default intent queues", func(t *testing.T) {
		cityDir := newSupervisorDownSessionCity(t)
		registerCityWithSupervisorForTest(t, cityDir)

		var stdout, stderr bytes.Buffer
		if code := cmdSessionSubmit([]string{"mayor", "hello"}, session.SubmitIntentDefault, "", false, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdSessionSubmit(default) = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "Queued") {
			t.Fatalf("stdout = %q, want the message queued", stdout.String())
		}
		b := onlySessionBead(t, cityDir)
		assertDeferredSessionBead(t, b)
		errText := stderr.String()
		if n := strings.Count(errText, "session materialize: warning: poke failed:"); n != 1 {
			t.Fatalf("deferred-start warnings = %d, want 1; stderr=%s", n, errText)
		}
		if want := "rolled back if none has started it by " + neverStartedDeadlineForTest(t, b); !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	})
	for _, intent := range []session.SubmitIntent{session.SubmitIntentFollowUp, session.SubmitIntentInterruptNow} {
		t.Run(string(intent)+" refuses", func(t *testing.T) {
			cityDir := newSupervisorDownSessionCity(t)
			registerCityWithSupervisorForTest(t, cityDir)

			var stdout, stderr bytes.Buffer
			if code := cmdSessionSubmit([]string{"mayor", "hello"}, intent, "", false, &stdout, &stderr); code != 1 {
				t.Fatalf("cmdSessionSubmit(%s) = %d, want 1; stdout=%s stderr=%s", intent, code, stdout.String(), stderr.String())
			}
			assertDeferredSessionBead(t, onlySessionBead(t, cityDir))
			errText := stderr.String()
			for _, want := range []string{"has not started", "gc supervisor start", "default intent"} {
				if !strings.Contains(errText, want) {
					t.Fatalf("stderr = %q, want it to contain %q", errText, want)
				}
			}
		})
	}
}

// TestCmdSessionNudgeRegisteredCitySupervisorDownLeavesStartToReconciler
// nudges a configured named session in a registered city whose supervisor is
// down. The nudge is queued with a wake for the reconciler; the session is not
// started from this process, whether the nudge materialized its row or the
// row already slept.
func TestCmdSessionNudgeRegisteredCitySupervisorDownLeavesStartToReconciler(t *testing.T) {
	t.Run("missing named session", func(t *testing.T) {
		cityDir := newSupervisorDownSessionCity(t)
		registerCityWithSupervisorForTest(t, cityDir)

		var stdout, stderr bytes.Buffer
		if code := cmdSessionNudge([]string{"mayor", "hello"}, nudgeDeliveryWaitIdle, "", false, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdSessionNudge = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "Queued nudge for") {
			t.Fatalf("stdout = %q, want the nudge queued", stdout.String())
		}
		b := onlySessionBead(t, cityDir)
		assertDeferredSessionBead(t, b)
		errText := stderr.String()
		if n := strings.Count(errText, "session materialize: warning: poke failed:"); n != 1 {
			t.Fatalf("deferred-start warnings = %d, want 1; stderr=%s", n, errText)
		}
		if want := "rolled back if none has started it by " + neverStartedDeadlineForTest(t, b); !strings.Contains(errText, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errText, want)
		}
	})
	t.Run("asleep named session", func(t *testing.T) {
		cityDir := newSupervisorDownSessionCity(t)
		registerCityWithSupervisorForTest(t, cityDir)
		id := asleepNamedSessionForTest(t, cityDir)

		var stdout, stderr bytes.Buffer
		if code := cmdSessionNudge([]string{"mayor", "hello"}, nudgeDeliveryWaitIdle, "", false, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdSessionNudge = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "Queued nudge for") {
			t.Fatalf("stdout = %q, want the nudge queued", stdout.String())
		}
		b := onlySessionBead(t, cityDir)
		if b.ID != id {
			t.Fatalf("session bead = %s, want %s", b.ID, id)
		}
		if got := b.Metadata["state"]; got != string(session.StateAsleep) {
			t.Fatalf("state = %q, want %q: the session is left for the reconciler to wake", got, session.StateAsleep)
		}
		if got := b.Metadata["wake_request"]; got != string(session.WakeCauseExplicit) {
			t.Fatalf("wake_request = %q, want %q", got, session.WakeCauseExplicit)
		}
	})
}

// TestDeliverMailNotifyRegisteredCitySupervisorDownRequestsWake: a mail
// notice to a stopped session in a registered city whose supervisor is down
// is queued with a wake for the reconciler, as while the supervisor runs.
func TestDeliverMailNotifyRegisteredCitySupervisorDownRequestsWake(t *testing.T) {
	cityDir := newSupervisorDownSessionCity(t)
	registerCityWithSupervisorForTest(t, cityDir)
	id := asleepNamedSessionForTest(t, cityDir)
	cfg, err := loadCityConfig(cityDir, io.Discard)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}
	nudges := openNudgeBeadStore(cityDir)
	target, err := resolveNudgeTargetInStore(cityDir, cfg, nudges, "mayor", false, false, nil)
	if err != nil {
		t.Fatalf("resolveNudgeTargetInStore: %v", err)
	}

	queued, err := deliverMailNotifyLegacy(target, nudges.Store, runtime.NewFake(), mailNotifyText("human"), "")
	if err != nil || !queued {
		t.Fatalf("deliverMailNotifyLegacy = (%v, %v), want (true, nil)", queued, err)
	}
	b := onlySessionBead(t, cityDir)
	if b.ID != id {
		t.Fatalf("session bead = %s, want %s", b.ID, id)
	}
	if got := b.Metadata["wake_request"]; got != string(session.WakeCauseExplicit) {
		t.Fatalf("wake_request = %q, want %q", got, session.WakeCauseExplicit)
	}
}

// asleepNamedSessionForTest leaves the fixture's configured named session as
// an asleep row in cityDir, as one is after a controller stopped it, and
// returns its id.
func asleepNamedSessionForTest(t *testing.T, cityDir string) string {
	t.Helper()
	if code := cmdSessionNew([]string{"mayor"}, "", "", "", true, true, 0, io.Discard, io.Discard); code != 0 {
		t.Fatalf("cmdSessionNew(--no-attach) = %d, want 0", code)
	}
	b := onlySessionBead(t, cityDir)
	if err := openCitySessionStoreForTest(t, cityDir).Update(b.ID, beads.UpdateOpts{Metadata: map[string]string{
		"state":                     string(session.StateAsleep),
		"pending_create_claim":      "",
		"pending_create_started_at": "",
		"last_woke_at":              time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		"slept_at":                  time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
	}}); err != nil {
		t.Fatalf("Update(%s): %v", b.ID, err)
	}
	return b.ID
}

// namedSessionTestWorkspace is the workspace_name this fixture writes to
// .gc/site.toml. gc derives the tmux socket from the workspace name, so any
// test using this fixture that reaches the real tmux adapter drives a real
// server on "tmux -L test-city".
const namedSessionTestWorkspace = "test-city"

// killNamedSessionTmuxServer tears down the real tmux server this fixture's
// workspace name binds to.
//
// Registering it as a t.Cleanup is what keeps the server from outliving the
// test. TestMain points TMUX_TMPDIR at a process-wide socket root
// (tmuxtest.ConfigureProcessEnv, cmd/gc/main_test.go) that is removed only
// after m.Run() returns, so this cleanup can always reach the server by
// socket name no matter when it runs. What leaked before was servers
// surviving until that end-of-package removal unlinked their sockets: at
// that point no client can find them to kill by name, and they just sit
// there.
//
// The "test-city" server is shared by every caller of this fixture, so the
// teardown is only safe while none of them call t.Parallel(): a parallel
// caller's cleanup would kill a server another test is still using.
//
// Kill failures are ignored: most tests never start a server, so "no server"
// is the common case, not an error.
func killNamedSessionTmuxServer(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		tm := tmux.NewTmuxWithConfig(tmux.Config{SocketName: namedSessionTestWorkspace})
		_ = tm.TeardownServer()
	})
}

func writeNamedSessionCityTOML(t *testing.T, dir string) {
	t.Helper()
	killNamedSessionTmuxServer(t)
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(`[pack]
name = "test-city"
schema = 2

[[named_session]]
template = "mayor"
`), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(`[workspace]

[beads]
provider = "file"
`), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	writeBuiltinImportsFixture(t, dir, "core")
	siteTOML := fmt.Sprintf("workspace_name = %q\n", namedSessionTestWorkspace)
	if err := os.WriteFile(filepath.Join(dir, ".gc", "site.toml"), []byte(siteTOML), 0o644); err != nil {
		t.Fatalf("WriteFile(.gc/site.toml): %v", err)
	}
	writeCatalogFile(t, dir, "agents/mayor/agent.toml", "provider = \"codex\"\nstart_command = \"echo\"\n")
}

func writePoolSessionCityTOML(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	rigRoot := filepath.Join(dir, "repos", "demo")
	if err := os.MkdirAll(rigRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(rig root): %v", err)
	}
	data := []byte(fmt.Sprintf(`[workspace]
name = "test-city"

[beads]
provider = "file"

[providers.codex]
base = "builtin:codex"

[[rigs]]
name = "demo"
path = %q

[[agent]]
name = "ant"
dir = "demo"
provider = "codex"
start_command = "echo"
work_dir = ".gc/worktrees/{{.Rig}}/ants/{{.AgentBase}}"
min_active_sessions = 0
max_active_sessions = 4
`, rigRoot))
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
}

func writePoolACPSessionCityTOML(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	rigRoot := filepath.Join(dir, "repos", "demo")
	if err := os.MkdirAll(rigRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(rig root): %v", err)
	}
	data := []byte(fmt.Sprintf(`[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "demo"
path = %q

[[agent]]
name = "ant"
dir = "demo"
provider = "stub"
session = "acp"
work_dir = ".gc/worktrees/{{.Rig}}/ants/{{.AgentBase}}"
min_active_sessions = 0
max_active_sessions = 4

[providers.stub]
command = "/bin/echo"
path_check = "true"
supports_acp = true
acp_command = "/bin/echo"
acp_args = ["acp"]
`, rigRoot))
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
}

func writePoolProviderDefaultACPSessionCityTOML(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	rigRoot := filepath.Join(dir, "repos", "demo")
	if err := os.MkdirAll(rigRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(rig root): %v", err)
	}
	data := []byte(fmt.Sprintf(`[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "demo"
path = %q

[[agent]]
name = "ant"
dir = "demo"
provider = "custom-acp"
work_dir = ".gc/worktrees/{{.Rig}}/ants/{{.AgentBase}}"
min_active_sessions = 0
max_active_sessions = 4

[providers.custom-acp]
command = "/bin/echo"
path_check = "true"
supports_acp = true
acp_command = "/bin/echo"
acp_args = ["acp"]
`, rigRoot))
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
}

func writePoolACPCityExplicitTmuxAgentTOML(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	rigRoot := filepath.Join(dir, "repos", "demo")
	if err := os.MkdirAll(rigRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(rig root): %v", err)
	}
	data := []byte(fmt.Sprintf(`[workspace]
name = "test-city"

[beads]
provider = "file"

[session]
provider = "acp"

[providers.codex]
base = "builtin:codex"

[[rigs]]
name = "demo"
path = %q

[[agent]]
name = "ant"
dir = "demo"
provider = "codex"
session = "tmux"
work_dir = ".gc/worktrees/{{.Rig}}/ants/{{.AgentBase}}"
min_active_sessions = 0
max_active_sessions = 4
`, rigRoot))
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
}

// openCityWorkStoreForTest opens cityDir's work store, failing the test on
// error.
func openCityWorkStoreForTest(t *testing.T, cityDir string) beads.Store {
	t.Helper()
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
	}
	return store
}

// openCitySessionStoreForTest opens cityDir's store routed to the
// session-class store, as the CLI's session commands do (cliSessionStore).
// On a single-store city that is the city store; under the split-strict gate
// it is the class view that holds session rows, which the work view
// openCityStoreAt returns hides. A fixture that seeds, reads or stamps a
// session row goes through it, so it reads the row where production put it.
func openCitySessionStoreForTest(t *testing.T, cityDir string) beads.Store {
	t.Helper()
	return cliSessionStore(openCityWorkStoreForTest(t, cityDir), nil, cityDir)
}

// openCityMailStoreForTest is openCitySessionStoreForTest for the messaging
// class (cliMailStore): the store the CLI's mail and handoff commands write
// mail beads to.
func openCityMailStoreForTest(t *testing.T, cityDir string) beads.Store {
	t.Helper()
	return cliMailStore(openCityWorkStoreForTest(t, cityDir), nil, cityDir).Store
}

func sessionBeads(t *testing.T, cityDir string) []beads.Bead {
	t.Helper()
	store := openCitySessionStoreForTest(t, cityDir)
	all, err := store.ListByLabel(session.LabelSession, 0)
	if err != nil {
		t.Fatalf("ListByLabel(session): %v", err)
	}
	return all
}

func onlySessionBead(t *testing.T, cityDir string) beads.Bead {
	t.Helper()
	all := sessionBeads(t, cityDir)
	if len(all) != 1 {
		t.Fatalf("session beads = %d, want 1", len(all))
	}
	return all[0]
}

// --- Auto-title tests for issue #500 ---

func TestCmdSessionNew_AutoTitleFromMessage(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")
	// Force provider resolution to fail so auto-title falls back to
	// truncation deterministically — prevents flaky auto-detection from PATH.
	t.Setenv("PATH", "")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	code := cmdSessionNew([]string{"mayor"}, "mayor", "", "fix the login redirect loop", true, false, 0, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdSessionNew = %d, want 0; stderr=%s", code, stderr.String())
	}

	b := onlySessionBead(t, cityDir)
	// With no provider available, MaybeGenerateTitleAsync truncates the
	// message as the immediate title.
	if b.Title == "mayor" {
		t.Fatalf("title should be auto-generated from message, got template name %q", b.Title)
	}
	if !strings.Contains(b.Title, "fix the login redirect loop") {
		t.Fatalf("title = %q, want to contain message text", b.Title)
	}
}

func TestCmdSessionNew_ExplicitTitlePreserved(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	code := cmdSessionNew([]string{"mayor"}, "mayor", "my explicit title", "some message", true, false, 0, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdSessionNew = %d, want 0; stderr=%s", code, stderr.String())
	}

	b := onlySessionBead(t, cityDir)
	// Explicit title should be preserved; auto-title should NOT overwrite it.
	if b.Title != "my explicit title" {
		t.Fatalf("title = %q, want %q", b.Title, "my explicit title")
	}
}

func TestCmdSessionNew_NoMessageKeepsTemplateName(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	writeNamedSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	code := cmdSessionNew([]string{"mayor"}, "mayor", "", "", true, false, 0, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdSessionNew = %d, want 0; stderr=%s", code, stderr.String())
	}

	b := onlySessionBead(t, cityDir)
	// No message → no auto-title → keeps default (template name or similar).
	if b.Title == "" {
		t.Fatal("title should not be empty")
	}
}

func TestMaybeAutoTitle_NilProviderFallsBackToTruncation(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{Title: "template-name"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	var stderr bytes.Buffer
	maybeAutoTitle(sessionFrontDoor(store), b.ID, "", "fix the login redirect loop", nil, "", &stderr)

	// MaybeGenerateTitleAsync sets the truncated title synchronously before
	// starting the goroutine, and generateTitle(provider=nil) falls back to
	// the same truncation. Assert immediately — no polling needed.
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title == "template-name" {
		t.Fatalf("title unchanged; want auto-generated from message")
	}
	if !strings.Contains(got.Title, "fix the login redirect loop") {
		t.Fatalf("title = %q, want to contain message text", got.Title)
	}
}

func TestMaybeAutoTitle_ExplicitTitleSkipsGeneration(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{Title: "original"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	var stderr bytes.Buffer
	maybeAutoTitle(sessionFrontDoor(store), b.ID, "explicit", "some message", nil, "", &stderr)

	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "original" {
		t.Fatalf("title = %q, want unchanged %q", got.Title, "original")
	}
}

func TestMaybeAutoTitle_EmptyMessageSkipsGeneration(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{Title: "original"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	var stderr bytes.Buffer
	maybeAutoTitle(sessionFrontDoor(store), b.ID, "", "", nil, "", &stderr)

	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "original" {
		t.Fatalf("title = %q, want unchanged %q", got.Title, "original")
	}
}

func TestResolvedSessionCommandIncludesDefaultsAndSettings(t *testing.T) {
	cityPath := t.TempDir()
	settingsDir := filepath.Join(cityPath, ".gc")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatalf("mkdir settings dir: %v", err)
	}
	settingsPath := filepath.Join(settingsDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{}`), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}

	claude := config.BuiltinProviders()["claude"]
	resolved := &config.ResolvedProvider{
		Name:              "claude",
		Command:           claude.Command,
		OptionsSchema:     claude.OptionsSchema,
		EffectiveDefaults: config.ComputeEffectiveDefaults(claude.OptionsSchema, claude.OptionDefaults, nil),
	}

	got, err := resolvedSessionCommand(cityPath, resolved, nil, "")
	if err != nil {
		t.Fatalf("resolvedSessionCommand: %v", err)
	}
	if !strings.Contains(got, "--dangerously-skip-permissions") {
		t.Fatalf("command %q should include unrestricted default permissions", got)
	}
	if !strings.Contains(got, "--effort max") {
		t.Fatalf("command %q should include effort=max default", got)
	}
	wantSettings := `--settings "` + settingsPath + `"`
	if !strings.Contains(got, wantSettings) {
		t.Fatalf("command %q should include %s", got, wantSettings)
	}
}

func TestResolvedSessionCommandAppliesOverridesOverDefaults(t *testing.T) {
	cityPath := t.TempDir()
	claude := config.BuiltinProviders()["claude"]
	resolved := &config.ResolvedProvider{
		Name:              "claude",
		Command:           claude.Command,
		OptionsSchema:     claude.OptionsSchema,
		EffectiveDefaults: config.ComputeEffectiveDefaults(claude.OptionsSchema, claude.OptionDefaults, nil),
	}

	got, err := resolvedSessionCommand(cityPath, resolved, map[string]string{
		"permission_mode": "plan",
		"effort":          "low",
	}, "")
	if err != nil {
		t.Fatalf("resolvedSessionCommand: %v", err)
	}
	if strings.Contains(got, "--dangerously-skip-permissions") {
		t.Fatalf("command %q should not keep unrestricted default when overridden", got)
	}
	if !strings.Contains(got, "--permission-mode plan") {
		t.Fatalf("command %q should include plan permission override", got)
	}
	if !strings.Contains(got, "--effort low") {
		t.Fatalf("command %q should include effort=low override", got)
	}
}

func TestResolvedSessionCommandUsesACPTransportCommand(t *testing.T) {
	resolved := &config.ResolvedProvider{
		Name:       "opencode",
		Command:    "/bin/echo",
		ACPCommand: "/bin/echo",
		ACPArgs:    []string{"acp"},
	}

	got, err := resolvedSessionCommand("", resolved, nil, "acp")
	if err != nil {
		t.Fatalf("resolvedSessionCommand: %v", err)
	}
	if got != "/bin/echo acp" {
		t.Fatalf("command = %q, want %q", got, "/bin/echo acp")
	}
}

func TestValidateResolvedSessionTransportRejectsUnsupportedACPProvider(t *testing.T) {
	err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name: "opencode",
	}, "acp", &transportCapableSessionProvider{Fake: runtime.NewFake()})
	if err == nil || !strings.Contains(err.Error(), "does not support ACP transport") {
		t.Fatalf("validateResolvedSessionTransport() error = %v, want provider ACP support error", err)
	}
}

func TestValidateResolvedSessionTransportRejectsUnroutableACPProvider(t *testing.T) {
	err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name:        "opencode",
		SupportsACP: true,
	}, "acp", runtime.NewFake())
	if err == nil || !strings.Contains(err.Error(), "requires ACP transport") {
		t.Fatalf("validateResolvedSessionTransport() error = %v, want ACP routing error", err)
	}
}

func TestValidateResolvedSessionTransportAcceptsRoutedACPProvider(t *testing.T) {
	if err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name:        "opencode",
		SupportsACP: true,
	}, "acp", &transportCapableSessionProvider{Fake: runtime.NewFake()}); err != nil {
		t.Fatalf("validateResolvedSessionTransport() = %v, want nil", err)
	}
}

func TestValidateResolvedSessionTransportAcceptsTmuxTransport(t *testing.T) {
	if err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name: "opencode",
	}, config.SessionTransportTmux, runtime.NewFake()); err != nil {
		t.Fatalf("validateResolvedSessionTransport() = %v, want nil", err)
	}
}

func TestValidateResolvedSessionTransportRejectsTmuxWhenSessionProviderIsACPOnly(t *testing.T) {
	err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name: "opencode",
	}, config.SessionTransportTmux, &transportCapableSessionProvider{Fake: runtime.NewFake()})
	if err == nil || !strings.Contains(err.Error(), "requires tmux transport") {
		t.Fatalf("validateResolvedSessionTransport() error = %v, want tmux routing error", err)
	}
}

func TestValidateResolvedSessionTransportRejectsUnknownTransport(t *testing.T) {
	err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name: "opencode",
	}, "stdio", runtime.NewFake())
	if err == nil || !strings.Contains(err.Error(), "unknown session transport") {
		t.Fatalf("validateResolvedSessionTransport() error = %v, want unknown transport error", err)
	}
}

func TestValidateResolvedSessionTransportRejectsRoutedProviderWhenTransportCapabilityDisablesACP(t *testing.T) {
	err := validateResolvedSessionTransport(&config.ResolvedProvider{
		Name:        "opencode",
		SupportsACP: true,
	}, "acp", &routedRejectingSessionProvider{Fake: runtime.NewFake()})
	if err == nil || !strings.Contains(err.Error(), "requires ACP transport") {
		t.Fatalf("validateResolvedSessionTransport() error = %v, want ACP routing error", err)
	}
}

// writeSessionListTestCity sets up a minimal city that the fallback paths
// (doSessionListFallback, doSessionPeekFallback) can open. Returns the
// city path.
func writeSessionListTestCity(t *testing.T) string {
	t.Helper()
	cityDir := t.TempDir()
	writeNamedSessionCityTOML(t, cityDir)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	return cityDir
}

func TestSessionListProviderConstructionFailureReturnsThroughRun(t *testing.T) {
	if scenario, markerPath, stdoutPath, stderrPath, ok := sessionListProviderFailureHelperArgs(os.Args); ok {
		runSessionListProviderFailureHelper(t, scenario, markerPath, stdoutPath, stderrPath)
		return
	}

	for _, tc := range []struct {
		name       string
		scenario   string
		wantJSON   bool
		wantStdout string
		wantStderr string
	}{
		{
			name:       "text",
			scenario:   "text",
			wantStderr: "gc session list: constructing session provider: injected provider failure\n",
		},
		{
			name:       "json",
			scenario:   "json",
			wantJSON:   true,
			wantStderr: "gc session list: constructing session provider: injected provider failure",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helperRoot := t.TempDir()
			cityDir := filepath.Join(helperRoot, "city")
			writeNamedSessionCityTOML(t, cityDir)
			markerPath := filepath.Join(helperRoot, "returned-through-run")
			stdoutPath := filepath.Join(helperRoot, "run-stdout")
			stderrPath := filepath.Join(helperRoot, "run-stderr")
			cmd := exec.Command(
				os.Args[0],
				"-test.run=^TestSessionListProviderConstructionFailureReturnsThroughRun$",
				"--",
				"session-list-provider-failure-helper",
				tc.scenario,
				markerPath,
				stdoutPath,
				stderrPath,
			)
			cmd.Dir = cityDir
			cmd.Env = sanitizedBaseEnv(
				"GC_BEADS=file",
				"GC_BEADS_SCOPE_ROOT=",
				"GC_CITY="+cityDir,
				"GC_CITY_PATH="+cityDir,
				"GC_CEILING_DIRECTORIES="+helperRoot,
				"GC_HOME="+filepath.Join(helperRoot, "gc-home"),
				"GC_SESSION=broken",
				"OTEL_SDK_DISABLED=true",
			)
			var processStdout, processStderr bytes.Buffer
			cmd.Stdout = &processStdout
			cmd.Stderr = &processStderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("helper did not return through run: %v; stdout=%q stderr=%q", err, processStdout.String(), processStderr.String())
			}
			if marker, err := os.ReadFile(markerPath); err != nil {
				t.Fatalf("run-return marker missing: %v", err)
			} else if got, want := string(marker), "returned\n"; got != want {
				t.Fatalf("run-return marker = %q, want %q", got, want)
			}
			stdout, err := os.ReadFile(stdoutPath)
			if err != nil {
				t.Fatalf("read run stdout: %v", err)
			}
			stderr, err := os.ReadFile(stderrPath)
			if err != nil {
				t.Fatalf("read run stderr: %v", err)
			}

			if !tc.wantJSON {
				if got := string(stdout); got != tc.wantStdout {
					t.Fatalf("stdout = %q, want %q", got, tc.wantStdout)
				}
				if got := string(stderr); got != tc.wantStderr {
					t.Fatalf("stderr = %q, want %q", got, tc.wantStderr)
				}
				return
			}

			var output cliJSONErrorOutput
			if err := json.Unmarshal(stdout, &output); err != nil {
				t.Fatalf("stdout is not a JSON error: %v; stdout=%q", err, stdout)
			}
			if got, want := output.Error.Code, "session_provider_failed"; got != want {
				t.Fatalf("JSON error code = %q, want %q", got, want)
			}
			if got := output.Error.Message; got != tc.wantStderr {
				t.Fatalf("JSON error message = %q, want %q", got, tc.wantStderr)
			}
			if output.OK || output.Error.ExitCode != 1 {
				t.Fatalf("JSON error = %#v, want ok=false exit_code=1", output)
			}
			var diagnostic cliJSONDiagnostic
			if err := json.Unmarshal(stderr, &diagnostic); err != nil {
				t.Fatalf("stderr is not a JSON diagnostic: %v; stderr=%q", err, stderr)
			}
			if got, want := diagnostic.Code, "session_provider_failed"; got != want {
				t.Fatalf("JSON diagnostic code = %q, want %q", got, want)
			}
			if got := diagnostic.Message; got != tc.wantStderr {
				t.Fatalf("JSON diagnostic message = %q, want %q", got, tc.wantStderr)
			}
		})
	}
}

func sessionListProviderFailureHelperArgs(args []string) (string, string, string, string, bool) {
	for index, arg := range args {
		if arg == "--" && index+6 == len(args) && args[index+1] == "session-list-provider-failure-helper" {
			return args[index+2], args[index+3], args[index+4], args[index+5], true
		}
	}
	return "", "", "", "", false
}

func runSessionListProviderFailureHelper(t *testing.T, scenario, markerPath, stdoutPath, stderrPath string) {
	t.Helper()
	defer func() {
		if err := os.WriteFile(markerPath, []byte("returned\n"), 0o600); err != nil {
			t.Errorf("write run-return marker: %v", err)
		}
	}()
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return nil, errors.New("injected provider failure")
	}
	args := []string{"--city", ".", "session", "list"}
	if scenario == "json" {
		args = append(args, "--json")
	} else if scenario != "text" {
		t.Fatalf("unknown helper scenario %q", scenario)
	}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != 1 {
		t.Fatalf("run exit code = %d, want 1", code)
	}
	if err := os.WriteFile(stdoutPath, stdout.Bytes(), 0o600); err != nil {
		t.Fatalf("write run stdout: %v", err)
	}
	if err := os.WriteFile(stderrPath, stderr.Bytes(), 0o600); err != nil {
		t.Fatalf("write run stderr: %v", err)
	}
}

// okSessionsHandler serves a session list with one entry matching the test
// city config. Sets the non-stale X-GC-Cache-Age-S header so happy-path
// rows exercise the envelope-field wiring without tripping the stale
// banner threshold.
func okSessionsHandler(_ *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sessions") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-GC-Cache-Age-S", "2")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{
					"id":           "gc-abc",
					"template":     "mayor",
					"state":        "active",
					"reason":       "config",
					"title":        "Overseer",
					"alias":        "mayor",
					"agent_name":   "mayor",
					"session_name": "mayor",
					"provider":     "claude",
					"created_at":   "2026-04-23T10:00:00Z",
					"last_active":  "2026-04-23T12:00:00Z",
					"attached":     true,
					"running":      true,
				},
			},
			"total": 1,
		})
	})
}

func TestRouteSessionList_SixRowMatrix(t *testing.T) {
	tests := []struct {
		name         string
		handler      rigListMatrixHandler
		useNilClient bool
		nilReason    string
		wantExit     int
		wantRoute    string
		wantReason   string
		wantStderr   string
		wantStdout   string
	}{
		{
			name:       "api-happy-path",
			handler:    okSessionsHandler,
			wantExit:   0,
			wantRoute:  "api",
			wantStdout: "mayor",
		},
		{
			name:       "api-cache-not-live",
			handler:    problemHandler(http.StatusServiceUnavailable, "cache_not_live: supervisor cache is priming"),
			wantExit:   0,
			wantRoute:  "fallback",
			wantReason: "cache-not-live",
		},
		{
			name:       "api-500-fallback",
			handler:    problemHandler(http.StatusInternalServerError, "internal: something exploded"),
			wantExit:   0,
			wantRoute:  "fallback",
			wantReason: "conn-refused",
		},
		{
			name:       "api-404-error",
			handler:    problemHandler(http.StatusNotFound, "not_found: city not configured"),
			wantExit:   1,
			wantStderr: "not_found",
		},
		{
			name:         "controller-down",
			useNilClient: true,
			nilReason:    "controller-down",
			wantExit:     0,
			wantRoute:    "fallback",
			wantReason:   "controller-down",
		},
		{
			name:         "escape-hatch",
			useNilClient: true,
			nilReason:    "escape-hatch",
			wantExit:     0,
			wantRoute:    "fallback",
			wantReason:   "escape-hatch",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_DEBUG", "1")
			cityPath := writeSessionListTestCity(t)

			var c *api.Client
			if !tc.useNilClient {
				srv := httptest.NewServer(tc.handler(t))
				defer srv.Close()
				c = api.NewCityScopedClient(srv.URL, "test-city")
			}

			var stdout, stderr bytes.Buffer
			code := routeSessionList(cityPath, "", "", c, tc.nilReason, false, &stdout, &stderr)

			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d; stderr=%q stdout=%q", code, tc.wantExit, stderr.String(), stdout.String())
			}
			if tc.wantRoute != "" {
				want := "route=" + tc.wantRoute
				if tc.wantReason != "" {
					want += " reason=" + tc.wantReason
				}
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr missing %q:\n%s", want, stderr.String())
				}
				if n := strings.Count(stderr.String(), "route="); n != 1 {
					t.Errorf("route=... lines = %d, want 1:\n%s", n, stderr.String())
				}
			}
			if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr missing %q:\n%s", tc.wantStderr, stderr.String())
			}
			if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("stdout missing %q:\n%s", tc.wantStdout, stdout.String())
			}
			// Fallback rows must succeed against the test city — empty list
			// is the expected shape since no session beads were created.
			if tc.wantRoute == "fallback" {
				if !strings.Contains(stdout.String(), "No sessions found") {
					t.Errorf("fallback stdout missing empty-state message:\n%s", stdout.String())
				}
			}
		})
	}
}

func TestRouteSessionList_APIJSONIncludesCacheAge(t *testing.T) {
	t.Setenv("GC_DEBUG", "0")
	cityPath := writeSessionListTestCity(t)

	srv := httptest.NewServer(okSessionsHandler(t))
	defer srv.Close()
	c := api.NewCityScopedClient(srv.URL, "test-city")

	var stdout, stderr bytes.Buffer
	if code := routeSessionList(cityPath, "", "", c, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr=%q", code, stderr.String())
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal stdout: %v\n%s", err, stdout.String())
	}
	if _, ok := out["_cache_age_s"]; !ok {
		t.Errorf("_cache_age_s missing from API --json:\n%s", stdout.String())
	}
	sessions, ok := out["sessions"]
	if !ok {
		t.Fatalf("sessions key missing from API --json:\n%s", stdout.String())
	}
	arr, ok := sessions.([]any)
	if !ok {
		t.Fatalf("sessions is not a JSON array: %T", sessions)
	}
	if len(arr) != 1 {
		t.Errorf("sessions len = %d, want 1:\n%s", len(arr), stdout.String())
	}
	for _, key := range []string{"filters", "summary"} {
		if _, ok := out[key]; !ok {
			t.Errorf("%s missing from API --json:\n%s", key, stdout.String())
		}
	}
	for _, row := range arr {
		if _, ok := row.(map[string]any)["running"].(bool); !ok {
			t.Errorf("API row lacks a boolean running:\n%s", stdout.String())
		}
	}

	// The fallback path prints the same document without the API-only
	// _cache_age_s and running.
	stdout.Reset()
	stderr.Reset()
	if code := routeSessionList(cityPath, "", "", nil, "controller-down", true, &stdout, &stderr); code != 0 {
		t.Fatalf("fallback exit = %d, stderr=%q", code, stderr.String())
	}
	out = nil
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal fallback stdout: %v\n%s", err, stdout.String())
	}
	if _, ok := out["_cache_age_s"]; ok {
		t.Errorf("_cache_age_s must be absent on fallback:\n%s", stdout.String())
	}
	for _, key := range []string{"filters", "summary"} {
		if _, ok := out[key]; !ok {
			t.Errorf("%s missing from fallback --json:\n%s", key, stdout.String())
		}
	}
	rows, _ := out["sessions"].([]any)
	for _, row := range rows {
		if _, ok := row.(map[string]any)["running"]; ok {
			t.Errorf("fallback row carries running:\n%s", stdout.String())
		}
	}
}

func TestRouteSessionList_CacheAgeFooterOnStderr(t *testing.T) {
	t.Setenv("GC_DEBUG", "0")
	cityPath := writeSessionListTestCity(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		setBehindCacheHeaders(w)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{
					"id":           "gc-abc",
					"template":     "mayor",
					"state":        "active",
					"title":        "x",
					"agent_name":   "mayor",
					"session_name": "mayor",
					"provider":     "claude",
					"created_at":   "2026-04-23T10:00:00Z",
					"attached":     false,
					"running":      false,
				},
			},
			"total": 1,
		})
	}))
	defer srv.Close()
	c := api.NewCityScopedClient(srv.URL, "test-city")

	var stdout, stderr bytes.Buffer
	if code := routeSessionList(cityPath, "", "", c, "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr=%q", code, stderr.String())
	}
	assertCacheAgeFooterOnStderr(t, stdout.String(), stderr.String())
}

// okSessionPeekHandler serves a single-session GET response with a last-
// output preview, so peek's API path has something to render.
func okSessionPeekHandler(_ *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/session/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-GC-Cache-Age-S", "1")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           "gc-abc",
			"template":     "mayor",
			"state":        "active",
			"title":        "Overseer",
			"session_name": "mayor",
			"provider":     "claude",
			"created_at":   "2026-04-23T10:00:00Z",
			"attached":     true,
			"running":      true,
			"last_output":  "hello from peek\n",
		})
	})
}

func TestRouteSessionPeek_SixRowMatrix(t *testing.T) {
	tests := []struct {
		name         string
		handler      rigListMatrixHandler
		useNilClient bool
		nilReason    string
		wantExit     int
		wantRoute    string
		wantReason   string
		wantStderr   string
		wantStdout   string
	}{
		{
			name:       "api-happy-path",
			handler:    okSessionPeekHandler,
			wantExit:   0,
			wantRoute:  "api",
			wantStdout: "hello from peek",
		},
		{
			name:       "api-cache-not-live",
			handler:    problemHandler(http.StatusServiceUnavailable, "cache_not_live: supervisor cache is priming"),
			wantExit:   1, // fallback path has no session to resolve → non-zero
			wantRoute:  "fallback",
			wantReason: "cache-not-live",
		},
		{
			name:       "api-500-fallback",
			handler:    problemHandler(http.StatusInternalServerError, "internal: something exploded"),
			wantExit:   1,
			wantRoute:  "fallback",
			wantReason: "conn-refused",
		},
		{
			name:       "api-404-error",
			handler:    problemHandler(http.StatusNotFound, "not_found: no such session"),
			wantExit:   1,
			wantStderr: "not_found",
		},
		{
			name:         "controller-down",
			useNilClient: true,
			nilReason:    "controller-down",
			wantExit:     1,
			wantRoute:    "fallback",
			wantReason:   "controller-down",
		},
		{
			name:         "escape-hatch",
			useNilClient: true,
			nilReason:    "escape-hatch",
			wantExit:     1,
			wantRoute:    "fallback",
			wantReason:   "escape-hatch",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_DEBUG", "1")
			cityPath := writeSessionListTestCity(t)

			var c *api.Client
			if !tc.useNilClient {
				srv := httptest.NewServer(tc.handler(t))
				defer srv.Close()
				c = api.NewCityScopedClient(srv.URL, "test-city")
			}

			var stdout, stderr bytes.Buffer
			code := routeSessionPeek(cityPath, "mayor", 50, c, tc.nilReason, false, &stdout, &stderr)

			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d; stderr=%q stdout=%q", code, tc.wantExit, stderr.String(), stdout.String())
			}
			if tc.wantRoute != "" {
				want := "route=" + tc.wantRoute
				if tc.wantReason != "" {
					want += " reason=" + tc.wantReason
				}
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr missing %q:\n%s", want, stderr.String())
				}
				if n := strings.Count(stderr.String(), "route="); n != 1 {
					t.Errorf("route=... lines = %d, want 1:\n%s", n, stderr.String())
				}
			}
			if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr missing %q:\n%s", tc.wantStderr, stderr.String())
			}
			if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("stdout missing %q:\n%s", tc.wantStdout, stdout.String())
			}
		})
	}
}

// TestRouteSessionPeek_NoCacheAgeFooterWhenCacheStale pins that a stale
// X-GC-Cache-Age-S header does not add a footer to routed human peek output:
// the server reads pane output live, so the bead cache's age is unrelated to it
// and the API route must print exactly what the local route prints (#8453).
func TestRouteSessionPeek_NoCacheAgeFooterWhenCacheStale(t *testing.T) {
	t.Setenv("GC_DEBUG", "0")
	cityPath := writeSessionListTestCity(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-GC-Cache-Age-S", "45")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           "gc-abc",
			"template":     "mayor",
			"state":        "active",
			"title":        "x",
			"session_name": "mayor",
			"provider":     "claude",
			"created_at":   "2026-04-23T10:00:00Z",
			"attached":     false,
			"running":      true,
			"last_output":  "peeked\n",
		})
	}))
	defer srv.Close()
	c := api.NewCityScopedClient(srv.URL, "test-city")

	var stdout, stderr bytes.Buffer
	if code := routeSessionPeek(cityPath, "mayor", 50, c, "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr=%q", code, stderr.String())
	}
	if got := stdout.String(); got != "peeked\n" {
		t.Errorf("routed peek stdout = %q, want only the live pane output %q", got, "peeked\n")
	}
}

func TestRouteSessionPeekEmptyOutputNamesTheState(t *testing.T) {
	t.Setenv("GC_DEBUG", "0")
	cityPath := writeSessionListTestCity(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           "gc-abc",
			"template":     "mayor",
			"state":        "asleep",
			"title":        "x",
			"session_name": "mayor",
			"provider":     "claude",
			"created_at":   "2026-04-23T10:00:00Z",
			"attached":     false,
			"running":      false,
			"last_output":  "",
		})
	}))
	defer srv.Close()
	c := api.NewCityScopedClient(srv.URL, "test-city")

	var stdout, stderr bytes.Buffer
	if code := routeSessionPeek(cityPath, "mayor", 50, c, "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr=%q", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing (not even a newline)", stdout.String())
	}
	want := "gc session peek: mayor has no pane output (session state: asleep)\n"
	if stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}

	stdout.Reset()
	stderr.Reset()
	if code := routeSessionPeek(cityPath, "mayor", 50, c, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("json exit = %d, stderr=%q", code, stderr.String())
	}
	var got sessionPeekJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("json output %q: %v", stdout.String(), err)
	}
	if got.Output != "" || got.State != "asleep" {
		t.Errorf("json = %+v, want empty output and state asleep", got)
	}
}

// paneGoneProvider answers Peek the way tmux does for a seat with no pane.
type paneGoneProvider struct {
	*runtime.Fake
}

func (paneGoneProvider) Peek(string, int) (string, error) {
	return "", runtime.ErrSessionNotFound
}

func TestSessionPeekFallbackNoPaneOutput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider func() runtime.Provider
	}{
		{name: "empty-pane", provider: func() runtime.Provider {
			f := runtime.NewFake()
			f.SetPeekOutput("runtime-session", "")
			return f
		}},
		{name: "pane-gone", provider: func() runtime.Provider {
			return paneGoneProvider{Fake: runtime.NewFake()}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			clearInheritedCityRoutingEnv(t)
			t.Setenv("GC_BEADS", "file")
			t.Setenv("GC_SESSION", "fake")

			cityDir := t.TempDir()
			t.Setenv("GC_CITY", cityDir)
			writeNamedSessionCityTOML(t, cityDir)

			provider := tc.provider()
			oldBuild := buildSessionProviderByName
			buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
				return provider, nil
			}
			t.Cleanup(func() { buildSessionProviderByName = oldBuild })

			store, err := openCityStoreAt(cityDir)
			if err != nil {
				t.Fatalf("openCityStoreAt(%q): %v", cityDir, err)
			}
			b, err := store.Create(beads.Bead{
				Title:  "asleep peek session",
				Type:   session.BeadType,
				Labels: []string{session.LabelSession},
				Metadata: map[string]string{
					"session_name": "runtime-session",
					"template":     "worker",
					"state":        "asleep",
					"work_dir":     cityDir,
				},
			})
			if err != nil {
				t.Fatalf("store.Create(session): %v", err)
			}

			var stdout, stderr bytes.Buffer
			if code := doSessionPeekFallback(b.ID, 2, false, &stdout, &stderr); code != 0 {
				t.Fatalf("exit = %d, stderr=%q", code, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", stdout.String())
			}
			if !strings.Contains(stderr.String(), "has no pane output (session state: asleep)") {
				t.Errorf("stderr = %q, want the no-output line with the state", stderr.String())
			}
		})
	}
}
