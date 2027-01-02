package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/mail"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

func listOpenMessagesBothTiers(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{
		Type:      "message",
		Status:    "open",
		TierMode:  beads.TierBoth,
		AllowScan: true,
	})
	if err != nil {
		t.Fatalf("List messages: %v", err)
	}
	return all
}

func listOpenMessagesInTier(t *testing.T, store beads.Store, tier beads.TierMode) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{
		Type:      "message",
		Status:    "open",
		TierMode:  tier,
		AllowScan: true,
	})
	if err != nil {
		t.Fatalf("List messages in tier %v: %v", tier, err)
	}
	return all
}

func hasString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func listOpenBeadsBothTiers(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{
		Status:    "open",
		TierMode:  beads.TierBoth,
		AllowScan: true,
	})
	if err != nil {
		t.Fatalf("List open beads: %v", err)
	}
	return all
}

// handoffForTest runs gc handoff in text mode with no --key, --hook-format
// or --force.
func handoffForTest(args []string, target string, auto bool, stdout, stderr io.Writer) int {
	return cmdHandoff(handoffRun{args: args, target: target, auto: auto, stdout: stdout, jsonOut: stdout, stderr: stderr})
}

func TestHandoffSuccess(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer

	code := doHandoff(store, store, rec, dops, testRowFirstRestart("gc handoff", "mayor", dops, &stderr), "mayor", "mayor",
		[]string{"HANDOFF: context full"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Verify mail bead created.
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("got %d beads, want 1", len(all))
	}
	b := all[0]
	if b.Title != "HANDOFF: context full" {
		t.Errorf("Title = %q, want %q", b.Title, "HANDOFF: context full")
	}
	if b.Type != "message" {
		t.Errorf("Type = %q, want %q", b.Type, "message")
	}
	if b.Assignee != "mayor" {
		t.Errorf("Assignee = %q, want %q", b.Assignee, "mayor")
	}
	if b.From != "mayor" {
		t.Errorf("From = %q, want %q", b.From, "mayor")
	}
	if b.Description != "" {
		t.Errorf("Description = %q, want empty", b.Description)
	}
	if !b.Ephemeral {
		t.Errorf("Ephemeral = false, want true")
	}
	if issueMessages := listOpenMessagesInTier(t, store, beads.TierIssues); len(issueMessages) != 0 {
		t.Fatalf("issue-tier messages = %#v, want none", issueMessages)
	}

	// Verify restart-requested flag set.
	if !dops.restartRequested["mayor"] {
		t.Error("restart-requested flag not set")
	}

	// Verify events recorded.
	if len(rec.Events) != 2 {
		t.Fatalf("got %d events, want 2", len(rec.Events))
	}
	if rec.Events[0].Type != events.MailSent {
		t.Errorf("event[0].Type = %q, want %q", rec.Events[0].Type, events.MailSent)
	}
	if rec.Events[1].Type != events.SessionDraining {
		t.Errorf("event[1].Type = %q, want %q", rec.Events[1].Type, events.SessionDraining)
	}
	if rec.Events[1].Message != "handoff" {
		t.Errorf("event[1].Message = %q, want %q", rec.Events[1].Message, "handoff")
	}

	// Verify stdout confirmation.
	if !strings.Contains(stdout.String(), "Handoff: sent mail") {
		t.Errorf("stdout = %q, want confirmation message", stdout.String())
	}
}

func TestWaitForControllerRestartHandoffFlagCleared(t *testing.T) {
	dops := &drainOpsWithCountdown{fakeDrainOps: newFakeDrainOps(), remaining: 2}
	if err := dops.setRestartRequested("worker"); err != nil {
		t.Fatalf("setRestartRequested: %v", err)
	}

	var stderr bytes.Buffer
	code := waitForControllerRestart(context.Background(), dops, runtime.NewFake(), "worker",
		5*time.Second, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0 when flag cleared; stderr: %s", code, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	if dops.restartRequested["worker"] {
		t.Error("restart flag should be cleared by the simulated reconciler")
	}
}

// TestWaitForControllerRestartHandoffFlagClearedButSessionStillRunning covers
// Fix 2: the reconciler's pinned-session collateral-skip clears
// GC_RESTART_REQUESTED without stopping the session (see
// pinnedConfiguredNamedSessionKillProtected in session_reconciler.go), so a
// cleared flag alone must not be reported as success while the session is
// still running.
func TestWaitForControllerRestartHandoffFlagClearedButSessionStillRunning(t *testing.T) {
	dops := &drainOpsWithCountdown{fakeDrainOps: newFakeDrainOps(), remaining: 2}
	if err := dops.setRestartRequested("worker"); err != nil {
		t.Fatalf("setRestartRequested: %v", err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker", runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("start session: %v", err)
	}

	var stderr bytes.Buffer
	code := waitForControllerRestart(context.Background(), dops, sp, "worker",
		50*time.Millisecond, &stderr)
	if code != 1 {
		t.Fatalf("code = %d, want 1 (flag cleared but session still running is not success); stderr: %s", code, stderr.String())
	}
	if got := stderr.String(); !strings.Contains(got, "gc handoff: controller did not act within") {
		t.Errorf("stderr = %q, want handoff timeout diagnostic", got)
	}
}

func TestWaitForControllerRestartHandoffTimeout(t *testing.T) {
	dops := newFakeDrainOps()
	if err := dops.setRestartRequested("worker"); err != nil {
		t.Fatalf("setRestartRequested: %v", err)
	}

	var stderr bytes.Buffer
	code := waitForControllerRestart(context.Background(), dops, runtime.NewFake(), "worker",
		25*time.Millisecond, &stderr)
	if code != 1 {
		t.Fatalf("code = %d, want 1 on timeout", code)
	}
	if got := stderr.String(); !strings.Contains(got, "gc handoff: controller did not act within") {
		t.Errorf("stderr = %q, want handoff timeout diagnostic", got)
	}
	if !strings.Contains(stderr.String(), "gc dashboard") {
		t.Errorf("stderr = %q, want gc dashboard hint", stderr.String())
	}
}

func TestWaitForControllerRestartHandoffTimeoutReportsLastPollError(t *testing.T) {
	dops := newFakeDrainOps()
	if err := dops.setRestartRequested("worker"); err != nil {
		t.Fatalf("setRestartRequested: %v", err)
	}
	dops.restartReadErr = errors.New("metadata read failed")

	var stderr bytes.Buffer
	code := waitForControllerRestart(context.Background(), dops, runtime.NewFake(), "worker",
		25*time.Millisecond, &stderr)
	if code != 1 {
		t.Fatalf("code = %d, want 1 on timeout", code)
	}
	if got := stderr.String(); !strings.Contains(got, "last poll error: metadata read failed") {
		t.Errorf("stderr = %q, want last poll error", got)
	}
}

func TestWaitForControllerRestartHandoffContextCancel(t *testing.T) {
	dops := newFakeDrainOps()
	if err := dops.setRestartRequested("worker"); err != nil {
		t.Fatalf("setRestartRequested: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stderr bytes.Buffer

	done := make(chan int, 1)
	go func() {
		done <- waitForControllerRestart(ctx, dops, runtime.NewFake(), "worker",
			30*time.Second, &stderr)
	}()

	time.Sleep(30 * time.Millisecond)
	cancel()

	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-done:
			return true
		default:
			return false
		}
	}, "waitForControllerRestart exiting on context cancel")
	if code != 0 {
		t.Fatalf("code = %d, want 0 on context cancel", code)
	}
	if !dops.restartRequested["worker"] {
		t.Error("restart flag should remain set after context cancel")
	}
	if got := stderr.String(); !strings.Contains(got, "gc handoff: signal received; restart request remains set") {
		t.Errorf("stderr = %q, want pending restart warning", got)
	}
}

func TestCmdHandoffAutoSendsMailWithoutBlocking(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_ALIAS", "mayor")
	t.Setenv("GC_SESSION_NAME", "mayor")

	var stdout, stderr bytes.Buffer
	cmd := newHandoffCmd(&stdout, &stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--auto", "context cycle"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("gc handoff --auto failed: %v; stderr=%s", err, stderr.String())
	}

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("got %d open beads, want 1", len(all))
	}
	if got := all[0].Title; got != "context cycle" {
		t.Fatalf("mail title = %q, want context cycle", got)
	}
	if got := all[0].Type; got != "message" {
		t.Fatalf("mail type = %q, want message", got)
	}
	for _, want := range []string{mail.AutoHandoffLabel, mail.ArchiveAfterInjectLabel} {
		if !hasString(all[0].Labels, want) {
			t.Fatalf("auto handoff mail labels = %#v, want %q", all[0].Labels, want)
		}
	}
	if strings.Contains(stdout.String(), "requesting restart") {
		t.Fatalf("stdout = %q, --auto must not request restart", stdout.String())
	}
	if !strings.Contains(stdout.String(), "auto") {
		t.Fatalf("stdout = %q, want auto handoff confirmation", stdout.String())
	}
}

func TestCmdHandoffAutoHookFormatCodex(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_ALIAS", "mayor")
	t.Setenv("GC_SESSION_NAME", "mayor")

	var stdout, stderr bytes.Buffer
	cmd := newHandoffCmd(&stdout, &stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--auto", "--hook-format", "codex", "context cycle"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("gc handoff --auto --hook-format codex failed: %v; stderr=%s", err, stderr.String())
	}

	// Codex's PreCompactCommandOutputWire has no HookSpecificOutputWire
	// counterpart: it sets deny_unknown_fields and accepts only
	// continue/stopReason/suppressOutput/systemMessage, so the
	// hookSpecificOutput envelope every other codex hook event accepts is
	// rejected outright for PreCompact (gastownhall/gascity#6349). Pin the
	// flat shape, and that no hookSpecificOutput key leaks through.
	var raw map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		t.Fatalf("stdout is not Codex hook JSON: %v\n%s", err, stdout.String())
	}
	if _, ok := raw["hookSpecificOutput"]; ok {
		t.Fatalf("stdout = %s, want no hookSpecificOutput envelope for PreCompact under codex format", stdout.String())
	}
	systemMessage, _ := raw["systemMessage"].(string)
	if !strings.Contains(systemMessage, "Handoff: sent auto mail") {
		t.Fatalf("systemMessage = %q, want handoff confirmation", systemMessage)
	}
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("open beads = %d, want handoff mail", len(all))
	}
	if !strings.Contains(systemMessage, all[0].ID) {
		t.Fatalf("systemMessage = %q, want handoff mail id %s", systemMessage, all[0].ID)
	}
}

func TestDoHandoffAutoReportsHookOutputWriteError(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	var stderr bytes.Buffer

	code := doHandoffAuto(store, store, rec, "mayor", []string{"context cycle"}, "codex", errWriter{}, &stderr)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "writing hook output") {
		t.Fatalf("stderr = %q, want hook output write error", stderr.String())
	}
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("open beads = %d, want handoff mail still created", len(all))
	}
}

func TestDoHandoffAutoDeduplicatesPendingMailPerSession(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	var firstOut, secondOut, stderr bytes.Buffer

	if code := doHandoffAuto(store, store, rec, "session-a", []string{"context cycle"}, "codex", &firstOut, &stderr); code != 0 {
		t.Fatalf("first code = %d, want 0; stderr=%s", code, stderr.String())
	}
	first := listOpenMessagesBothTiers(t, store)
	if len(first) != 1 {
		t.Fatalf("messages after first call = %d, want 1", len(first))
	}
	if got, want := first[0].Metadata[mail.DedupKeyMetadataKey], "auto-handoff:session-a"; got != want {
		t.Fatalf("dedup key = %q, want %q", got, want)
	}

	stderr.Reset()
	if code := doHandoffAuto(store, store, rec, "session-a", []string{"context cycle"}, "codex", &secondOut, &stderr); code != 0 {
		t.Fatalf("second code = %d, want 0; stderr=%s", code, stderr.String())
	}
	second := listOpenMessagesBothTiers(t, store)
	if len(second) != 1 {
		t.Fatalf("messages after second call = %d, want 1", len(second))
	}
	want := fmt.Sprintf("Handoff: auto mail %s already pending.", first[0].ID)
	if !strings.Contains(secondOut.String(), want) {
		t.Fatalf("second hook output = %q, want %q", secondOut.String(), want)
	}
	// Codex's PreCompactCommandOutputWire has no HookSpecificOutputWire
	// counterpart (gastownhall/gascity#6349): PreCompact under codex format
	// gets the flat shape, not the envelope every other codex hook event
	// accepts.
	var raw map[string]any
	if err := json.Unmarshal(secondOut.Bytes(), &raw); err != nil {
		t.Fatalf("second hook output is not JSON: %v", err)
	}
	if _, ok := raw["hookSpecificOutput"]; ok {
		t.Fatalf("second hook output = %s, want no hookSpecificOutput envelope for PreCompact under codex format", secondOut.String())
	}
	if systemMessage, _ := raw["systemMessage"].(string); systemMessage != want {
		t.Fatalf("systemMessage = %q, want %q", systemMessage, want)
	}
	if len(rec.Events) != 1 {
		t.Fatalf("mail events = %d, want 1", len(rec.Events))
	}
}

func TestDoHandoffAutoCreatesMailAfterArchive(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer

	if code := doHandoffAuto(store, store, rec, "session-a", nil, "codex", &stdout, &stderr); code != 0 {
		t.Fatalf("first code = %d, want 0; stderr=%s", code, stderr.String())
	}
	first := listOpenMessagesBothTiers(t, store)
	if len(first) != 1 {
		t.Fatalf("messages after first call = %d, want 1", len(first))
	}
	if err := newTestBeadMail(store).Archive(first[0].ID); err != nil {
		t.Fatalf("archive first mail: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := doHandoffAuto(store, store, rec, "session-a", nil, "codex", &stdout, &stderr); code != 0 {
		t.Fatalf("second code = %d, want 0; stderr=%s", code, stderr.String())
	}
	second := listOpenMessagesBothTiers(t, store)
	if len(second) != 1 {
		t.Fatalf("messages after archive and resend = %d, want 1", len(second))
	}
	if second[0].ID == first[0].ID {
		t.Fatalf("resend id = %q, want a new message", second[0].ID)
	}
}

func TestDoHandoffAutoDoesNotDeduplicateDifferentSessions(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	var stdout, stderr bytes.Buffer

	for _, sessionAddress := range []string{"session-a", "session-b"} {
		stdout.Reset()
		stderr.Reset()
		if code := doHandoffAuto(store, store, rec, sessionAddress, nil, "codex", &stdout, &stderr); code != 0 {
			t.Fatalf("%s code = %d, want 0; stderr=%s", sessionAddress, code, stderr.String())
		}
	}
	if got := len(listOpenMessagesBothTiers(t, store)); got != 2 {
		t.Fatalf("messages = %d, want 2", got)
	}
}

func TestCmdHandoffAutoUsesDefaultSubject(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_ALIAS", "mayor")
	t.Setenv("GC_SESSION_NAME", "mayor")

	var stdout, stderr bytes.Buffer
	cmd := newHandoffCmd(&stdout, &stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--auto"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("gc handoff --auto failed: %v; stderr=%s", err, stderr.String())
	}

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("got %d open beads, want 1", len(all))
	}
	if got := all[0].Title; got != "context cycle" {
		t.Fatalf("mail title = %q, want context cycle", got)
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestCmdHandoffAutoRejectsTarget(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := handoffForTest([]string{"context cycle"}, "mayor", true, &stdout, &stderr); code == 0 {
		t.Fatal("cmdHandoff returned 0 for --auto with --target")
	}
	if !strings.Contains(stderr.String(), "--auto cannot be used with --target") {
		t.Fatalf("stderr = %q, want --auto/--target conflict", stderr.String())
	}
}

// Regression for gastownhall/gascity#744:
// gc handoff on a named (human-attended) session used to call
// setRestartRequested unconditionally. The controller cannot respawn a
// user-started session, so the PreCompact hook crashed the user to their shell
// on every context compaction. doHandoff must recognize the named-session
// case, still send the handoff mail, and skip both the tmux and bead restart
// flags.
func TestDoHandoff_Regression744_NamedSessionSkipsRestart(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer

	b, err := store.Create(beads.Bead{
		Type:   sessionBeadType,
		Labels: []string{"gc:session"},
	})
	if err != nil {
		t.Fatalf("seeding session bead: %v", err)
	}
	if err := store.SetMetadata(b.ID, "session_name", "mayor"); err != nil {
		t.Fatalf("set session_name: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_session", "true"); err != nil {
		t.Fatalf("set configured_named_session: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_mode", "on_demand"); err != nil {
		t.Fatalf("set configured_named_mode: %v", err)
	}
	if err := store.SetMetadata(b.ID, "restart_requested", "true"); err != nil {
		t.Fatalf("set restart_requested: %v", err)
	}
	if err := store.SetMetadata(b.ID, "continuation_reset_pending", "true"); err != nil {
		t.Fatalf("set continuation_reset_pending: %v", err)
	}
	dops.restartRequested["mayor"] = true

	persistCalled := false
	restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
	restart.record = func(string) error {
		persistCalled = true
		return nil
	}
	checkCalled := false
	restart.check = func(string) error {
		checkCalled = true
		return session.ErrStaleRestartRequest
	}
	outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor", []string{"HANDOFF: context full"}, &stdout, &stderr)
	if outcome.code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", outcome.code, stderr.String())
	}
	if outcome.restartRequested {
		t.Fatal("restartRequested = true, want false for on-demand named session")
	}
	if checkCalled {
		t.Error("the restart fence was checked for a session the controller does not restart")
	}

	mailFound := false
	all := listOpenMessagesBothTiers(t, store)
	for _, got := range all {
		if got.Title == "HANDOFF: context full" && got.Type == "message" {
			mailFound = true
			break
		}
	}
	if !mailFound {
		t.Fatalf("handoff mail not created; beads=%v", all)
	}
	if dops.restartRequested["mayor"] {
		t.Errorf("restart-requested flag is still set; named sessions must skip restart")
	}
	if persistCalled {
		t.Error("persistRestart was called; named sessions must skip persisted restart requests")
	}
	refreshed, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("fetching seeded bead: %v", err)
	}
	if refreshed.Metadata["restart_requested"] != "" {
		t.Errorf("bead restart_requested = %q, want cleared for named session", refreshed.Metadata["restart_requested"])
	}
	if refreshed.Metadata["continuation_reset_pending"] != "" {
		t.Errorf("continuation_reset_pending = %q, want cleared for named session", refreshed.Metadata["continuation_reset_pending"])
	}
	if strings.Contains(stdout.String(), "requesting restart") {
		t.Errorf("stdout = %q, must not promise a restart for named sessions", stdout.String())
	}
	if len(rec.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(rec.Events))
	}
	if rec.Events[0].Type != events.MailSent {
		t.Fatalf("event[0].Type = %q, want %q", rec.Events[0].Type, events.MailSent)
	}
}

func TestDoHandoff_NamedSessionClearRestartFailureReturnsError(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	dops.err = errors.New("tmux borked")
	var stdout, stderr bytes.Buffer

	b, err := store.Create(beads.Bead{
		Type:   sessionBeadType,
		Labels: []string{"gc:session"},
	})
	if err != nil {
		t.Fatalf("seeding session bead: %v", err)
	}
	if err := store.SetMetadata(b.ID, "session_name", "mayor"); err != nil {
		t.Fatalf("set session_name: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_session", "true"); err != nil {
		t.Fatalf("set configured_named_session: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_mode", "on_demand"); err != nil {
		t.Fatalf("set configured_named_mode: %v", err)
	}

	outcome := doHandoffWithOutcome(store, store, rec, dops, testRowFirstRestart("gc handoff", "mayor", dops, &stderr), "mayor", "mayor",
		[]string{"HANDOFF: context full"}, &stdout, &stderr)
	if outcome.code != 1 {
		t.Fatalf("code = %d, want 1", outcome.code)
	}
	if outcome.restartRequested {
		t.Fatal("restartRequested = true, want false")
	}
	if !strings.Contains(stderr.String(), "clearing stale restart request") {
		t.Fatalf("stderr = %q, want stale restart cleanup error", stderr.String())
	}
	if strings.Contains(stdout.String(), "restart skipped") {
		t.Fatalf("stdout = %q, must not report success when cleanup fails", stdout.String())
	}
}

func TestDoHandoff_NamedAlwaysSessionRequestsRestart(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer

	b, err := store.Create(beads.Bead{
		Type:   sessionBeadType,
		Labels: []string{"gc:session"},
	})
	if err != nil {
		t.Fatalf("seeding session bead: %v", err)
	}
	if err := store.SetMetadata(b.ID, "session_name", "mayor"); err != nil {
		t.Fatalf("set session_name: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_session", "true"); err != nil {
		t.Fatalf("set configured_named_session: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_mode", "always"); err != nil {
		t.Fatalf("set configured_named_mode: %v", err)
	}

	persistCalled := false
	restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
	restart.record = func(string) error {
		persistCalled = true
		return nil
	}
	outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor", []string{"HANDOFF: context full"}, &stdout, &stderr)
	if outcome.code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", outcome.code, stderr.String())
	}
	if !outcome.restartRequested {
		t.Fatal("restartRequested = false, want true for always-mode named session")
	}
	if !dops.restartRequested["mayor"] {
		t.Error("restart-requested flag not set for always-mode named session")
	}
	if !persistCalled {
		t.Error("persistRestart was not called for always-mode named session")
	}
	if len(rec.Events) != 2 {
		t.Fatalf("got %d events, want 2", len(rec.Events))
	}
	if rec.Events[1].Type != events.SessionDraining {
		t.Fatalf("event[1].Type = %q, want %q", rec.Events[1].Type, events.SessionDraining)
	}
}

// TestDoHandoff_RowWriteFailureRecordsNothing pins SG-3's contract for a
// restartable handoff, pinned or not: the row write is the request, so when it
// is unavailable or fails the handoff exits 1, sets no runtime hint, records
// no session.draining and promises no restart.
func TestDoHandoff_RowWriteFailureRecordsNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pinned bool
		check  func(string) error
		record func(string) error
	}{
		{name: "no session store"},
		{name: "row write error", record: func(string) error { return errors.New("worker boundary unavailable") }},
		{name: "pinned, row write error", pinned: true, record: func(string) error { return errors.New("worker boundary unavailable") }},
		{
			name:   "check cannot decide, row write error",
			check:  func(string) error { return errors.New("worker boundary unavailable") },
			record: func(string) error { return errors.New("worker boundary unavailable") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			rec := events.NewFake()
			dops := newFakeDrainOps()
			var stdout, stderr bytes.Buffer

			b, err := store.Create(beads.Bead{
				Type:   sessionBeadType,
				Labels: []string{"gc:session"},
			})
			if err != nil {
				t.Fatalf("seeding session bead: %v", err)
			}
			meta := map[string]string{
				"session_name":             "mayor",
				"configured_named_session": "true",
				"configured_named_mode":    "always",
			}
			if tc.pinned {
				meta["pin_awake"] = "true"
			}
			if err := store.SetMetadataBatch(b.ID, meta); err != nil {
				t.Fatalf("seed metadata: %v", err)
			}
			restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
			restart.check = tc.check
			restart.record = tc.record

			outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor",
				[]string{"HANDOFF: context full"}, &stdout, &stderr)
			if outcome.code != 1 {
				t.Fatalf("code = %d, want 1; stderr: %s", outcome.code, stderr.String())
			}
			if outcome.restartRequested {
				t.Fatal("restartRequested = true, want false when the row write fails")
			}
			if dops.restartRequested["mayor"] {
				t.Error("runtime restart hint set although the row write failed")
			}
			if strings.Contains(stdout.String(), "requesting restart") {
				t.Errorf("stdout = %q, must not promise a restart the row does not record", stdout.String())
			}
			if !strings.Contains(stderr.String(), "restart not recorded") {
				t.Errorf("stderr = %q, want the not-recorded diagnostic", stderr.String())
			}
			if len(rec.Events) != 1 || rec.Events[0].Type != events.MailSent {
				t.Fatalf("events = %v, want the mail only (no SessionDraining)", rec.Events)
			}
		})
	}
}

// TestDoHandoff_NoInstanceTokenRefusesBeforeTheMail pins the SG-3 deviation
// "no token: refuse before the mail": a restartable handoff that names no
// incarnation exits 1 before it sends the mail, so a retry with the token
// does not deliver the handoff twice. Nothing is written anywhere.
func TestDoHandoff_NoInstanceTokenRefusesBeforeTheMail(t *testing.T) {
	for _, token := range []string{"", " \t"} {
		t.Run(fmt.Sprintf("token %q", token), func(t *testing.T) {
			store := beads.NewMemStore()
			rec := events.NewFake()
			dops := newFakeDrainOps()
			var stdout, stderr bytes.Buffer
			restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
			restart.token = token
			recorded := false
			restart.record = func(string) error { recorded = true; return nil }

			outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor",
				[]string{"HANDOFF: context full"}, &stdout, &stderr)
			if outcome.code != 1 || outcome.restartRequested {
				t.Fatalf("outcome = %+v, want exit 1 with no restart; stderr: %s", outcome, stderr.String())
			}
			if msgs := listOpenMessagesBothTiers(t, store); len(msgs) != 0 {
				t.Fatalf("messages = %d, want no mail sent before the token check", len(msgs))
			}
			if recorded || dops.restartRequested["mayor"] || len(rec.Events) != 0 {
				t.Fatalf("recorded %t, hint %t, events %v; want nothing", recorded, dops.restartRequested["mayor"], rec.Events)
			}
			if !strings.Contains(stderr.String(), "gc handoff: restart not recorded: GC_INSTANCE_TOKEN is not set") {
				t.Fatalf("stderr = %q, want the no-token diagnostic", stderr.String())
			}
		})
	}
}

// TestDoHandoff_RefusedIncarnationSendsNoMail pins that a restartable self
// handoff whose fence check refuses the caller's incarnation, the row being
// closed or it and its live runtime naming another incarnation, exits 1
// before the mail: the handoff address names the session, so the mail of a
// process left over from an earlier incarnation would reach its successor,
// once per retry. Nothing is written anywhere.
func TestDoHandoff_RefusedIncarnationSendsNoMail(t *testing.T) {
	for _, tc := range []struct {
		name       string
		refusal    error
		wantStderr string
	}{
		{"another incarnation", session.ErrStaleRestartRequest, "gc handoff: restart not recorded: this process does not run in session mayor's current incarnation"},
		{"another incarnation, wrapped", fmt.Errorf("deciding: %w", session.ErrStaleRestartRequest), "gc handoff: restart not recorded: this process does not run in session mayor's current incarnation"},
		{"closed row", session.ErrSessionClosed, "gc handoff: restart not recorded: " + session.ErrSessionClosed.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			rec := events.NewFake()
			dops := newFakeDrainOps()
			var stdout, stderr bytes.Buffer
			restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
			checked := ""
			restart.check = func(token string) error { checked = token; return tc.refusal }
			recorded := false
			restart.record = func(string) error { recorded = true; return nil }

			outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor",
				[]string{"HANDOFF: context full"}, &stdout, &stderr)
			if outcome.code != 1 || outcome.restartRequested {
				t.Fatalf("outcome = %+v, want exit 1 with no restart; stderr: %s", outcome, stderr.String())
			}
			if checked != testRestartToken {
				t.Fatalf("check saw token %q, want the caller's", checked)
			}
			if msgs := listOpenMessagesBothTiers(t, store); len(msgs) != 0 {
				t.Fatalf("messages = %d, want no mail sent for a refused incarnation", len(msgs))
			}
			if recorded || dops.restartRequested["mayor"] || len(rec.Events) != 0 {
				t.Fatalf("recorded %t, hint %t, events %v; want nothing", recorded, dops.restartRequested["mayor"], rec.Events)
			}
			if !strings.HasPrefix(stderr.String(), tc.wantStderr) || strings.Contains(stderr.String(), "sent mail") {
				t.Fatalf("stderr = %q, want prefix %q and no mail", stderr.String(), tc.wantStderr)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want nothing", stdout.String())
			}
		})
	}
}

// TestDoHandoff_RequireRefusalSendsNoMail pins the handoff's pre-mail check
// of the write itself: under require, a session store that cannot fence
// refuses the fenced write, so the check refuses before the mail and the
// handoff exits 1 having sent nothing and recorded nothing.
func TestDoHandoff_RequireRefusalSendsNoMail(t *testing.T) {
	rowStore := beads.NewMemStore()
	if err := beads.StampOpenedStore(rowStore, "MemStore", gate.Require, false, nil, nil); err != nil {
		t.Fatalf("stamp: %v", err)
	}
	row, err := rowStore.Create(beads.Bead{Type: session.BeadType, Labels: []string{session.LabelSession}, Metadata: map[string]string{
		"session_name": "mayor", "state": "awake", "instance_token": testRestartToken,
	}})
	if err != nil {
		t.Fatal(err)
	}
	rowStore.DisableConditionalWrites = true
	mgr := session.NewManagerWithOptions(beadstest.Sessions(rowStore), runtime.NewFake(), session.WithCityPath(t.TempDir()))

	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer
	restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
	var checkErr error
	restart.check = func(token string) error {
		checkErr = mgr.CheckFreshRestartFenced(row.ID, token, nil)
		return checkErr
	}
	restart.record = func(token string) error { return mgr.RequestFreshRestartFenced(row.ID, token, nil) }

	outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor",
		[]string{"HANDOFF: context full"}, &stdout, &stderr)
	if !beads.IsConditionalWritesRequired(checkErr) {
		t.Fatalf("check err = %v, want the require refusal", checkErr)
	}
	if outcome.code != 1 || outcome.restartRequested {
		t.Fatalf("outcome = %+v, want exit 1 with no restart; stderr: %s", outcome, stderr.String())
	}
	if msgs := listOpenMessagesBothTiers(t, store); len(msgs) != 0 {
		t.Fatalf("messages = %d, want no mail sent when the write is refused", len(msgs))
	}
	if want := "gc handoff: restart not recorded: " + checkErr.Error() + "\n"; stderr.String() != want {
		t.Fatalf("stderr = %q, want %q", stderr.String(), want)
	}
	if dops.restartRequested["mayor"] || len(rec.Events) != 0 || stdout.Len() != 0 {
		t.Fatalf("hint %t, events %v, stdout %q; want nothing", dops.restartRequested["mayor"], rec.Events, stdout.String())
	}
	got, err := rowStore.Get(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["restart_requested"] != "" || got.Metadata["continuation_reset_pending"] != "" {
		t.Fatalf("row = %v, want nothing recorded", got.Metadata)
	}
}

// TestDoHandoff_UndecidedCheckLeavesTheWriteTheAuthority pins that a fence
// check that cannot decide (a failed read) refuses nothing before the mail:
// the fenced write after it decides, and here it records the request.
func TestDoHandoff_UndecidedCheckLeavesTheWriteTheAuthority(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer
	restart := testRowFirstRestart("gc handoff", "mayor", dops, &stderr)
	restart.check = func(string) error { return errors.New("store read timed out") }
	recorded := false
	restart.record = func(string) error { recorded = true; return nil }

	outcome := doHandoffWithOutcome(store, store, rec, dops, restart, "mayor", "mayor",
		[]string{"HANDOFF: context full"}, &stdout, &stderr)
	if outcome.code != 0 || !outcome.restartRequested {
		t.Fatalf("outcome = %+v, want exit 0 with the restart recorded; stderr: %s", outcome, stderr.String())
	}
	if !recorded {
		t.Fatal("the fenced write was not made after an undecided check")
	}
	if msgs := listOpenMessagesBothTiers(t, store); len(msgs) != 1 {
		t.Fatalf("messages = %d, want the handoff mail", len(msgs))
	}
}

func TestHandoffWithMessage(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer

	code := doHandoff(store, store, rec, dops, testRowFirstRestart("gc handoff", "gc-city-polecat-1", dops, &stderr), "polecat-1", "gc-city-polecat-1",
		[]string{"HANDOFF: PR review needed", "PR #42 is open, tests passing, needs review from refinery"},
		&stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}

	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("got %d beads, want 1", len(all))
	}
	b := all[0]
	if b.Description != "PR #42 is open, tests passing, needs review from refinery" {
		t.Errorf("Description = %q, want body text", b.Description)
	}
}

func TestCmdHandoff_Regression744_NamedSessionReturnsWithoutBlocking(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_ALIAS", "mayor")
	t.Setenv("GC_SESSION_NAME", "mayor")

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	b, err := store.Create(beads.Bead{
		Type:   sessionBeadType,
		Labels: []string{"gc:session"},
	})
	if err != nil {
		t.Fatalf("seeding session bead: %v", err)
	}
	if err := store.SetMetadata(b.ID, "session_name", "mayor"); err != nil {
		t.Fatalf("set session_name: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_session", "true"); err != nil {
		t.Fatalf("set configured_named_session: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_mode", "on_demand"); err != nil {
		t.Fatalf("set configured_named_mode: %v", err)
	}

	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- handoffForTest([]string{"HANDOFF: context full"}, "", false, &stdout, &stderr)
	}()

	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-done:
			return true
		default:
			return false
		}
	}, "cmdHandoff returning for named on-demand session")
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "restart skipped") {
		t.Fatalf("stdout = %q, want restart skipped confirmation", stdout.String())
	}
}

func TestHandoffMissingSubject(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	dops := newFakeDrainOps()
	var stdout, stderr bytes.Buffer

	// Cobra enforces RangeArgs(1, 2), so doHandoff won't be called with 0 args.
	// Test at the cobra level.
	cmd := newHandoffCmd(&stdout, &stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Error("handoff with no args should fail")
	}

	// Verify no side effects.
	all := listOpenBeadsBothTiers(t, store)
	if len(all) != 0 {
		t.Errorf("got %d beads, want 0", len(all))
	}
	if len(rec.Events) != 0 {
		t.Errorf("got %d events, want 0", len(rec.Events))
	}
	if len(dops.restartRequested) != 0 {
		t.Error("restart-requested should not be set")
	}
}

func TestHandoffNotInSessionContext(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := newHandoffCmd(&stdout, &stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_SESSION_ID", "")
	t.Setenv("GC_CITY", "")
	cmd.SetArgs([]string{"HANDOFF: test"})
	err := cmd.Execute()
	if err == nil {
		t.Error("handoff without session context should fail")
	}
	if !strings.Contains(stderr.String(), "not in session context") {
		t.Errorf("stderr = %q, want 'not in session context' error", stderr.String())
	}
}

func TestHandoffRemoteRunning(t *testing.T) {
	city := t.TempDir()
	store := beads.NewMemStore()
	rec := events.NewFake()
	sp := runtime.NewFake()
	// Start the target session.
	if err := sp.Start(context.Background(), "deacon", runtime.Config{Command: "echo"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := doHandoffRemoteWithForce(city, store, store, rec, sp, "deacon", "deacon", "mayor",
		[]string{"Context refresh", "Check beads for current state"}, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Verify mail sent to target.
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("got %d beads, want 1", len(all))
	}
	b := all[0]
	if b.Assignee != "deacon" {
		t.Errorf("Assignee = %q, want %q", b.Assignee, "deacon")
	}
	if b.From != "mayor" {
		t.Errorf("From = %q, want %q", b.From, "mayor")
	}
	if b.Description != "Check beads for current state" {
		t.Errorf("Description = %q, want body text", b.Description)
	}

	// Verify session killed.
	if sp.IsRunning("deacon") {
		t.Error("target session should be stopped")
	}

	// Verify events: MailSent + SessionStopped.
	if len(rec.Events) != 2 {
		t.Fatalf("got %d events, want 2", len(rec.Events))
	}
	if rec.Events[0].Type != events.MailSent {
		t.Errorf("event[0].Type = %q, want %q", rec.Events[0].Type, events.MailSent)
	}
	if rec.Events[1].Type != events.SessionStopped {
		t.Errorf("event[1].Type = %q, want %q", rec.Events[1].Type, events.SessionStopped)
	}

	// Verify stdout says killed.
	if !strings.Contains(stdout.String(), "killed session") {
		t.Errorf("stdout = %q, want 'killed session'", stdout.String())
	}
}

func TestHandoffRemoteNamedOnDemandSkipsKill(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "mayor", runtime.Config{Command: "echo"}); err != nil {
		t.Fatal(err)
	}
	b, err := store.Create(beads.Bead{
		Type:   sessionBeadType,
		Labels: []string{"gc:session"},
	})
	if err != nil {
		t.Fatalf("seeding session bead: %v", err)
	}
	if err := store.SetMetadata(b.ID, "session_name", "mayor"); err != nil {
		t.Fatalf("set session_name: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_session", "true"); err != nil {
		t.Fatalf("set configured_named_session: %v", err)
	}
	if err := store.SetMetadata(b.ID, "configured_named_mode", "on_demand"); err != nil {
		t.Fatalf("set configured_named_mode: %v", err)
	}
	if err := store.SetMetadata(b.ID, "restart_requested", "true"); err != nil {
		t.Fatalf("set restart_requested: %v", err)
	}
	if err := store.SetMetadata(b.ID, "continuation_reset_pending", "true"); err != nil {
		t.Fatalf("set continuation_reset_pending: %v", err)
	}
	if err := sp.SetMeta("mayor", "GC_RESTART_REQUESTED", "1"); err != nil {
		t.Fatalf("set runtime restart meta: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := doHandoffRemoteWithForce(t.TempDir(), store, store, rec, sp, "mayor", "mayor", "deacon",
		[]string{"Context refresh", "Please pick this up manually"}, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}
	if !sp.IsRunning("mayor") {
		t.Error("named on-demand target should still be running")
	}
	if len(rec.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(rec.Events))
	}
	if rec.Events[0].Type != events.MailSent {
		t.Fatalf("event[0].Type = %q, want %q", rec.Events[0].Type, events.MailSent)
	}
	if strings.Contains(stdout.String(), "killed session") {
		t.Errorf("stdout = %q, must not report killing a named on-demand session", stdout.String())
	}
	if !strings.Contains(stdout.String(), "named session") {
		t.Errorf("stdout = %q, want named-session skip confirmation", stdout.String())
	}
	refreshed, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("fetching seeded bead: %v", err)
	}
	if refreshed.Metadata["restart_requested"] != "" {
		t.Errorf("bead restart_requested = %q, want cleared for named target", refreshed.Metadata["restart_requested"])
	}
	if refreshed.Metadata["continuation_reset_pending"] != "" {
		t.Errorf("continuation_reset_pending = %q, want cleared for named target", refreshed.Metadata["continuation_reset_pending"])
	}
	if got, err := sp.GetMeta("mayor", "GC_RESTART_REQUESTED"); err != nil || got != "" {
		t.Errorf("runtime restart meta = %q, err=%v; want cleared", got, err)
	}
}

func TestHandoffRemoteNotRunning(t *testing.T) {
	store := beads.NewMemStore()
	rec := events.NewFake()
	sp := runtime.NewFake()
	var stdout, stderr bytes.Buffer
	code := doHandoffRemoteWithForce(t.TempDir(), store, store, rec, sp, "deacon", "deacon", "human",
		[]string{"Please check on PR #42"}, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Mail still sent even if session not running.
	all := listOpenMessagesBothTiers(t, store)
	if len(all) != 1 {
		t.Fatalf("got %d beads, want 1", len(all))
	}

	// Only MailSent event (no SessionStopped since not running).
	if len(rec.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(rec.Events))
	}

	// Stdout mentions not running.
	if !strings.Contains(stdout.String(), "not running") {
		t.Errorf("stdout = %q, want 'not running' mention", stdout.String())
	}
}

func TestCmdHandoffRemoteDefaultSenderFallsBackToGCAliasWhenSessionIDMissing(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_MAIL", "")

	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	t.Setenv("GC_CITY", cityPath)

	store, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	senderBead, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"alias":        "sender",
			"session_name": "sender-gc-42",
		},
	})
	if err != nil {
		t.Fatalf("Create sender: %v", err)
	}
	if _, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"alias":        "recipient",
			"session_name": "recipient-gc-42",
		},
	}); err != nil {
		t.Fatalf("Create recipient: %v", err)
	}

	t.Setenv("GC_SESSION_ID", "gc-does-not-match")
	t.Setenv("GC_ALIAS", "sender")
	_ = os.Unsetenv("GC_AGENT")

	var stdout, stderr bytes.Buffer
	code := cmdHandoffRemote([]string{"Context refresh", "Check current state"}, "recipient", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHandoffRemote() = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	storeAfter, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("openCityStoreAt after handoff: %v", err)
	}
	all := listOpenMessagesBothTiers(t, storeAfter)
	var msg beads.Bead
	found := false
	for _, b := range all {
		if b.Type == "message" {
			msg = b
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("message bead not found; beads=%#v", all)
	}
	if msg.From != "sender" {
		t.Fatalf("message From = %q, want sender", msg.From)
	}
	if msg.Metadata["mail.from_session_id"] != senderBead.ID {
		t.Fatalf("mail.from_session_id = %q, want %q", msg.Metadata["mail.from_session_id"], senderBead.ID)
	}
	if msg.Metadata["mail.from_display"] != "sender" {
		t.Fatalf("mail.from_display = %q, want sender", msg.Metadata["mail.from_display"])
	}
	if msg.Assignee != "recipient" {
		t.Fatalf("message Assignee = %q, want recipient", msg.Assignee)
	}
}

var handoffMailIDPattern = regexp.MustCompile(`sent auto mail (\S+)`)

// TestHandoffMailWritesTheBindingOnAMigratedCity pins that the handoff message
// bead follows the messaging class. It drives cmdHandoff rather than
// createHandoffMail because the defect is at the ROOT — which store the command
// derives — and a test that hands a routed store in would pass unrouted.
func TestHandoffMailWritesTheBindingOnAMigratedCity(t *testing.T) {
	cityPath, cfg := migratedOneShotCLICity(t)
	captureCLIStorageStderr(t)
	t.Setenv("GC_ALIAS", "worker")
	t.Setenv("GC_SESSION_NAME", "gc-worker")

	var stdout, stderr bytes.Buffer
	// --auto: the send without the restart request, so the assertion is about
	// the message bead and nothing else.
	if code := handoffForTest([]string{"context cycle"}, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("gc handoff --auto exited %d: %s", code, stderr.String())
	}
	match := handoffMailIDPattern.FindStringSubmatch(stdout.String())
	if match == nil {
		t.Fatalf("could not find the handoff mail id in %q", stdout.String())
	}
	msgID := match[1]

	// Close the funnel's handle first, so the assertions read durable bytes.
	if err := closeCLIStorageRoutes(); err != nil {
		t.Fatalf("closing the one-shot routes: %v", err)
	}
	binding := openMigratedDestination(t, mustResolveInfraTarget(t, cityPath, cfg))
	if _, err := binding.Get(msgID); err != nil {
		t.Errorf("the handoff message did not land in the binding: %v", err)
	}
	work, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("opening the retained work store: %v", err)
	}
	t.Cleanup(func() { _ = closeBeadStoreHandle(work) })
	if _, err := work.Get(msgID); err == nil {
		t.Errorf("the handoff message also landed in the work store as %s; a relocated class must be served from its binding only", msgID)
	} else if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("reading the work store for %s: %v", msgID, err)
	}
}

// TestHandoffLocalArmMailLandsInTheBindingOnAMigratedCity is the same defect on
// the arm the --auto row above cannot reach. cmdHandoff derives ONE msgStore and
// hands it to either doHandoffAuto or doHandoffWithOutcome, so today the two arms
// cannot disagree — but "today" is a property of one line of cmdHandoff, and the
// routed store is a parameter to both, which is exactly the shape that lets a
// later edit route one arm and not the other.
//
// A named on-demand session is the drivable shape: restartable is false, so the
// command sends the mail and returns without waiting on a controller.
func TestHandoffLocalArmMailLandsInTheBindingOnAMigratedCity(t *testing.T) {
	cityPath, cfg := migratedOneShotCLICity(t)
	captureCLIStorageStderr(t)
	t.Setenv("GC_ALIAS", "mayor")
	t.Setenv("GC_SESSION_NAME", "mayor")
	seedNamedOnDemandSession(t, cityPath, cfg, "mayor")

	var stdout, stderr bytes.Buffer
	if code := handoffForTest([]string{"context cycle"}, "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("gc handoff exited %d: %s", code, stderr.String())
	}
	id := handoffMailIDFromOutput(t, stdout.String(), "sent mail ")

	assertHandoffMailResidesInTheBinding(t, cityPath, cfg, id)
}

// TestHandoffRemoteArmMailLandsInTheBindingOnAMigratedCity covers the second
// derivation point. cmdHandoffRemote opens its own store and loads its own cfg,
// so its routing is genuinely independent of cmdHandoff's — nothing but this row
// stands between it and the same defect.
func TestHandoffRemoteArmMailLandsInTheBindingOnAMigratedCity(t *testing.T) {
	cityPath, cfg := migratedOneShotCLICity(t)
	captureCLIStorageStderr(t)
	t.Setenv("GC_MAIL", "")
	t.Setenv("GC_SESSION_ID", "")
	t.Setenv("GC_ALIAS", "sender")
	seedNamedOnDemandSession(t, cityPath, cfg, "sender")
	seedNamedOnDemandSession(t, cityPath, cfg, "recipient")

	var stdout, stderr bytes.Buffer
	if code := cmdHandoffRemote([]string{"context cycle"}, "recipient", &stdout, &stderr); code != 0 {
		t.Fatalf("gc handoff --target exited %d: %s %s", code, stdout.String(), stderr.String())
	}
	id := handoffMailIDFromOutput(t, stdout.String(), "sent mail ")

	assertHandoffMailResidesInTheBinding(t, cityPath, cfg, id)
}

// seedNamedOnDemandSession plants the session bead the handoff arms resolve
// through, in the SESSION-class store rather than the work store — on a migrated
// city those are different ledgers, and a bead seeded in the wrong one makes the
// command fail for a reason that has nothing to do with what is being asserted.
func seedNamedOnDemandSession(t *testing.T, cityPath string, cfg *config.City, alias string) {
	t.Helper()
	work, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("opening the city work store: %v", err)
	}
	t.Cleanup(func() { _ = closeBeadStoreHandle(work) })

	sess := cliSessionStore(work, cfg, cityPath)
	b, err := sess.Create(beads.Bead{
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"alias":                    alias,
			"session_name":             alias,
			"configured_named_session": "true",
			"configured_named_mode":    "on_demand",
		},
	})
	if err != nil {
		t.Fatalf("seeding the %q session bead: %v", alias, err)
	}
	if b.ID == "" {
		t.Fatalf("the %q session bead was created with no id", alias)
	}
}

// assertHandoffMailResidesInTheBinding is the identity assertion the two rows
// above share: the message bead is in the store the messaging class was migrated
// onto, and is NOT in the work store the migration retained. Both halves are
// needed — "it is in the binding" alone passes on a co-resident write, which is
// the shape a handoff that routes its read but not its write produces.
func assertHandoffMailResidesInTheBinding(t *testing.T, cityPath string, cfg *config.City, id string) {
	t.Helper()
	// The funnel's own handle goes first, so what follows reads durable bytes
	// rather than state an open connection is holding.
	if err := closeCLIStorageRoutes(); err != nil {
		t.Fatalf("closing the one-shot routes: %v", err)
	}
	binding := openMigratedDestination(t, mustResolveInfraTarget(t, cityPath, cfg))
	if _, err := binding.Get(id); err != nil {
		t.Errorf("the handoff mail did not land in the binding: %v", err)
	}

	retained, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("opening the retained work store: %v", err)
	}
	t.Cleanup(func() { _ = closeBeadStoreHandle(retained) })
	if _, err := retained.Get(id); err == nil {
		t.Errorf("the handoff mail also landed in the work store as %s; a relocated class must be served from its binding only", id)
	} else if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("reading the retained work store for %s: %v", id, err)
	}
}

// handoffMailIDFromOutput pulls the mail id out of an arm's confirmation line,
// which is the only place the command reports what it wrote.
func handoffMailIDFromOutput(t *testing.T, out, marker string) string {
	t.Helper()
	i := strings.Index(out, marker)
	if i < 0 {
		t.Fatalf("gc handoff printed no mail id (marker %q): %q", marker, out)
	}
	id, _, _ := strings.Cut(strings.TrimSpace(out[i+len(marker):]), " ")
	if id == "" {
		t.Fatalf("gc handoff printed an empty mail id: %q", out)
	}
	return id
}

// handoffMessagingForbidden are the call shapes that hand a doHandoff* arm the
// raw city work store as its message-persistence leg. Each one is the defect
// written out: the first parameter of all three arms feeds nothing but
// createHandoffMail, so passing `store` there is passing an unrouted store to a
// messaging-class write.
var handoffMessagingForbidden = []string{
	"doHandoffAuto(store,",
	"doHandoffWithOutcome(store,",
	"doHandoffRemoteWithForce(cityPath, store,",
	"beads.MailStore{Store: store}",
}

// TestHandoffRootsRouteMailThroughTheMessagingClassStore is the TRIPWIRE, not the
// pin. What each existing root actually writes is asserted by store identity on a
// migrated city (TestHandoffMailWritesTheBindingOnAMigratedCity for the --auto arm
// and the local/remote rows above), and those rows are what would go red if a root
// stopped routing. This scan covers the one thing they structurally cannot: a root
// that does not exist yet. A fourth arm added with the raw store passed straight
// through gets no behavioral row until someone writes one, so the source shape is
// guarded here.
//
// Mirrors TestSessionRelocationRootsRouteThroughSessionClassStore.
func TestHandoffRootsRouteMailThroughTheMessagingClassStore(t *testing.T) {
	content := handoffCommandSource(t)
	for _, needle := range handoffMessagingForbidden {
		if strings.Contains(content, needle) {
			t.Errorf("cmd_handoff.go contains unrouted messaging-class write %q — the handoff roots must derive their message store through cliMailStore(store, cfg, cityPath) so a [beads.classes.messaging] relocation reaches them", needle)
		}
	}
	calls := strings.Count(content, "cliMailStore(")
	if calls != 2 {
		t.Errorf("cmd_handoff.go calls cliMailStore( %d time(s), want 2 — one per command root (cmdHandoff, cmdHandoffRemote); a third root needs its own store-identity row beside the two above, not just this scan", calls)
	}
	// Every one of those calls must unwrap. beads.MailStore embeds beads.Store,
	// so handing the wrapper to doHandoff* compiles and delivers mail correctly
	// — and moves every optional-capability assertion downstream onto the
	// wrapper, which answers no to all of them. Nothing else in the tree fails
	// on that, so the shape is pinned here.
	if unwrapped := len(mailStoreUnwrapCall.FindAllString(content, -1)); unwrapped != calls {
		t.Errorf("cmd_handoff.go unwraps %d of its %d cliMailStore( call(s); the doHandoff* arms take the messaging store as a beads.Store and must be handed the embedded store, not the typed wrapper around it", unwrapped, calls)
	}
}

// mailStoreUnwrapCall matches a cliMailStore call that reads its embedded store.
// The argument list is matched without nested parens because both roots pass
// three plain identifiers; a call that grew a nested expression would stop
// matching and fail the count above, which is the direction that wants a human.
//
// It is scoped to cmd_handoff.go on purpose. `gc order` holds the wrapper
// deliberately (cmd_order.go), and a tree-wide scan would call that a defect.
var mailStoreUnwrapCall = regexp.MustCompile(`cliMailStore\([^()]*\)\.Store`)

// TestHandoffMessagingScanDetectsTheDefectItGuards is the control the scan above
// cannot supply for itself. A source scan over a clean file passes identically
// whether the needles describe the defect or describe nothing at all — a typo in
// any one of them, or a rename in cmd_handoff.go that leaves the needle behind,
// turns the guard into decoration with no test going red. Running the same scan
// over source that DOES contain the defect proves it can still fire.
func TestHandoffMessagingScanDetectsTheDefectItGuards(t *testing.T) {
	content := handoffCommandSource(t)
	for _, needle := range handoffMessagingForbidden {
		// The needle must name a call shape the file actually has, differing only
		// in the store argument. Otherwise it guards a spelling nothing would ever
		// produce.
		routed := strings.Replace(needle, "(store,", "(msgStore,", 1)
		if routed == needle {
			routed = strings.Replace(needle, ", store,", ", msgStore,", 1) // a store after the city path
		}
		if routed == needle {
			routed = strings.Replace(needle, "{Store: store}", "{Store: msgStore}", 1) // the messaging handle beadmail takes
		}
		if routed == needle {
			t.Errorf("forbidden needle %q does not name a store argument, so it cannot be the unrouted spelling of anything", needle)
			continue
		}
		if !strings.Contains(content, routed) {
			t.Errorf("cmd_handoff.go contains no %q, so the forbidden needle %q guards a call shape that does not exist — the scan would stay green through the defect", routed, needle)
		}
		if !strings.Contains(strings.Replace(content, routed, needle, 1), needle) {
			t.Errorf("planting %q in the source did not make the scan match it", needle)
		}
	}
}

// handoffCommandSource reads cmd_handoff.go beside this test file.
func handoffCommandSource(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := goruntime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	srcDir := ""
	if root := bazeltest.OverrideRoot(); root != "" {
		srcDir = filepath.Join(root, "cmd", "gc")
	} else {
		srcDir = filepath.Dir(currentFile)
	}
	path := filepath.Join(srcDir, "cmd_handoff.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return string(data)
}
