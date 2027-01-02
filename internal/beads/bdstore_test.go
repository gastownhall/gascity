package beads_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// fakeRunner returns a CommandRunner that returns canned output for specific
// commands, or an error if the command is unrecognized.
func fakeRunner(responses map[string]struct {
	out []byte
	err error
},
) beads.CommandRunner {
	return func(_, name string, args ...string) ([]byte, error) {
		key := name + " " + strings.Join(args, " ")
		if resp, ok := responses[key]; ok {
			return resp.out, resp.err
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func doltliteBdStoreTestDir(t *testing.T) string {
	return doltliteBdStoreMetadataTestDir(t, `{"backend":"doltlite"}`)
}

func doltliteBdStoreMetadataTestDir(t *testing.T, metadata string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// --- Dir ---

// TestBdStoreDirReturnsConstructionDir proves Dir() reports the exact root
// a BdStore was constructed with, so callers that need to build an
// equivalent throwaway store elsewhere (e.g. a ctx-bound clone for a
// bounded read, gascity ga-cdmx6x) don't need a second, parallel way to
// track it.
func TestBdStoreDirReturnsConstructionDir(t *testing.T) {
	store := beads.NewBdStore("/city/root", fakeRunner(nil))
	if got := store.Dir(); got != "/city/root" {
		t.Fatalf("Dir() = %q, want /city/root", got)
	}
}

func TestBdStoreDirHandlesNilReceiver(t *testing.T) {
	var store *beads.BdStore
	if got := store.Dir(); got != "" {
		t.Fatalf("Dir() on nil store = %q, want empty string", got)
	}
}

// --- Create ---

func TestBdStoreCreate(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd create --json --title=Build a widget -t task`: {
			out: []byte(`{"id":"bd-abc-123","title":"Build a widget","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","owner":""}`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	b, err := s.Create(beads.Bead{Title: "Build a widget"})
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "bd-abc-123" {
		t.Errorf("ID = %q, want %q", b.ID, "bd-abc-123")
	}
	if b.Title != "Build a widget" {
		t.Errorf("Title = %q, want %q", b.Title, "Build a widget")
	}
	if b.Status != "open" {
		t.Errorf("Status = %q, want %q", b.Status, "open")
	}
	if b.Type != "task" {
		t.Errorf("Type = %q, want %q", b.Type, "task")
	}
}

func TestBdStoreCreateDefaultsTypeToTask(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{Title: "test"})
	if err != nil {
		t.Fatal(err)
	}
	// Should pass -t task when Type is empty.
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "-t task") {
		t.Errorf("args = %q, want to contain '-t task'", args)
	}
}

func TestBdStoreCreatePreservesExplicitType(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"bug","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{Title: "test", Type: "bug"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "-t bug") {
		t.Errorf("args = %q, want to contain '-t bug'", args)
	}
}

func TestBdStoreCreatePassesExplicitID(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"mc-session-abc123","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)

	created, err := s.Create(beads.Bead{ID: "mc-session-abc123", Title: "test"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--id mc-session-abc123") {
		t.Fatalf("args = %q, want explicit --id", args)
	}
	if created.ID != "mc-session-abc123" {
		t.Fatalf("created.ID = %q, want mc-session-abc123", created.ID)
	}
}

func TestBdStoreCreatePassesDeps(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{
		Title: "test",
		Needs: []string{"bd-1", "validates:bd-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--deps bd-1,validates:bd-2") {
		t.Errorf("args = %q, want combined deps flag", args)
	}
}

func TestBdStoreCreatePassesPriority(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","priority":1}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	priority := 1
	created, err := s.Create(beads.Bead{Title: "test", Priority: &priority})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--priority 1") {
		t.Fatalf("args = %q, want priority flag", args)
	}
	if created.Priority == nil || *created.Priority != 1 {
		t.Fatalf("created.Priority = %v, want 1", created.Priority)
	}
}

func TestBdStoreCreatePassesDeferUntil(t *testing.T) {
	var gotArgs []string
	deferUntil := time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","defer_until":"` + deferUntil.Format(time.RFC3339) + `"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	created, err := s.Create(beads.Bead{Title: "test", DeferUntil: &deferUntil})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--defer "+deferUntil.Format(time.RFC3339)) {
		t.Fatalf("args = %q, want defer flag", args)
	}
	if created.DeferUntil == nil || !created.DeferUntil.Equal(deferUntil) {
		t.Fatalf("created.DeferUntil = %v, want %s", created.DeferUntil, deferUntil.Format(time.RFC3339))
	}
}

func TestBdStoreCreateError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{Title: "test"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd create") {
		t.Errorf("error = %q, want to contain 'bd create'", err)
	}
}

func TestBdStoreCreateBadJSON(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`{not json`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{Title: "test"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "parsing JSON") {
		t.Errorf("error = %q, want to contain 'parsing JSON'", err)
	}
}

func TestBdStoreCreatePassesAssigneeAndFromMetadata(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-msg-1","title":"Update reminder","status":"open","issue_type":"message","created_at":"2025-01-15T10:30:00Z","assignee":"corp/lawrence","metadata":{"from":"priya"}}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	b, err := s.Create(beads.Bead{
		Title:       "Update reminder",
		Type:        "message",
		Assignee:    "corp/lawrence",
		From:        "priya",
		Description: "Friendly nudge",
	})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--assignee corp/lawrence") {
		t.Fatalf("args = %q, want assignee flag", args)
	}
	if !strings.Contains(args, `"from":"priya"`) {
		t.Fatalf("args = %q, want sender metadata", args)
	}
	if b.Assignee != "corp/lawrence" {
		t.Fatalf("Assignee = %q, want corp/lawrence", b.Assignee)
	}
	if b.From != "priya" {
		t.Fatalf("From = %q, want priya", b.From)
	}
}

func TestBdStoreCreateRetriesDoltliteTransientWrite(t *testing.T) {
	dir := doltliteBdStoreTestDir(t)
	calls := 0
	var gotArgs [][]string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = append(gotArgs, append([]string(nil), args...))
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("Error 1213 (40001): serialization failure")
		}
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore(dir, runner)
	if _, err := s.Create(beads.Bead{Title: "test"}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 transient retry attempts", calls)
	}
	for i, args := range gotArgs {
		if got := strings.Join(args[:3], " "); got != "--dolt-auto-commit off create" {
			t.Fatalf("call[%d] args = %q, want DoltLite auto-commit guard before create", i, strings.Join(args, " "))
		}
	}
}

func TestBdStoreCreateUsesDoltliteWriteGuardForNativeReadMetadata(t *testing.T) {
	dir := doltliteBdStoreMetadataTestDir(t, `{"database":"doltlite","dolt_database":"hq"}`)
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = append([]string(nil), args...)
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}

	s := beads.NewBdStore(dir, runner)
	if _, err := s.Create(beads.Bead{Title: "test"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(gotArgs[:3], " "); got != "--dolt-auto-commit off create" {
		t.Fatalf("args = %q, want DoltLite auto-commit guard for database=doltlite metadata", strings.Join(gotArgs, " "))
	}
}

func TestBdStoreCreateDoesNotRetryIdlessAmbiguousConnectionLoss(t *testing.T) {
	dir := doltliteBdStoreTestDir(t)
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		return nil, fmt.Errorf("read tcp 127.0.0.1:53001->127.0.0.1:3306: connection reset by peer")
	}

	s := beads.NewBdStore(dir, runner)
	if _, err := s.Create(beads.Bead{Title: "post-commit ambiguous"}); err == nil {
		t.Fatal("Create() error = nil, want ambiguous connection error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 so an id-less ambiguous create is not replayed", calls)
	}
}

// TestBdStoreCreateWithoutIDDoesNotRetryOwnExecTimeout guards that the
// read-path timeout exclusion leaves write ambiguity alone: an id-less create
// killed at its exec deadline may have committed, so it is never replayed.
func TestBdStoreCreateWithoutIDDoesNotRetryOwnExecTimeout(t *testing.T) {
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		return nil, fmt.Errorf("timed out after 2m0s: %w", beads.ErrBDCommandTimeout)
	}
	_, err := beads.NewBdStore("/city", runner).Create(beads.Bead{Title: "maybe committed"})
	if !errors.Is(err, beads.ErrBDCommandTimeout) {
		t.Fatalf("Create() error = %v, want it to wrap ErrBDCommandTimeout", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 so an id-less timed-out create is not replayed", calls)
	}
}

// --- Get ---

func TestBdStoreGet(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- bd-abc-123`: {
			out: []byte(`[{"id":"bd-abc-123","title":"Build a widget","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","assignee":"alice"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	b, err := s.Get("bd-abc-123")
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "bd-abc-123" {
		t.Errorf("ID = %q, want %q", b.ID, "bd-abc-123")
	}
	if b.Assignee != "alice" {
		t.Errorf("Assignee = %q, want %q", b.Assignee, "alice")
	}
}

func TestBdStoreGetFallsBackToEphemeralForWisps(t *testing.T) {
	// bd show does not query the wisps table, so Get for a wisp ID returns
	// ErrNotFound from bd show. Get must fall back to bd query with
	// ephemeral=true so that wisp-tier beads (e.g. auto-handoff mail created
	// by gc handoff --auto) are retrievable.
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- gc-wisp-abc`: {
			err: fmt.Errorf("issue gc-wisp-abc not found"),
		},
		`bd query --json ephemeral=true AND id=gc-wisp-abc --all --limit 1`: {
			out: []byte(`[{"id":"gc-wisp-abc","title":"context cycle","status":"open","issue_type":"message","assignee":"claude","ephemeral":true}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	b, err := s.Get("gc-wisp-abc")
	if err != nil {
		t.Fatalf("Get wisp: %v", err)
	}
	if b.ID != "gc-wisp-abc" {
		t.Errorf("ID = %q, want %q", b.ID, "gc-wisp-abc")
	}
	if !b.Ephemeral {
		t.Error("Ephemeral = false, want true")
	}
}

func TestBdStoreGetEphemeralFallbackReturnsErrNotFoundWhenMissing(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- gc-wisp-missing`: {
			err: fmt.Errorf("issue gc-wisp-missing not found"),
		},
		`bd query --json ephemeral=true AND id=gc-wisp-missing --all --limit 1`: {
			out: []byte(`[]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("gc-wisp-missing")
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// A failed wisp fallback leaves absence unproven: Get must return the query's
// real error, not ErrNotFound, so callers that act on "confirmed absent" (the
// process-table orphan sweep kills live runtimes on it) do not act on a
// transient read failure.
func TestBdStoreGetEphemeralFallbackErrorIsNotErrNotFound(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- gc-wisp-live`: {
			err: fmt.Errorf("issue gc-wisp-live not found"),
		},
		`bd query --json ephemeral=true AND id=gc-wisp-live --all --limit 1`: {
			err: fmt.Errorf("exit status 1: dolt: connection refused"),
		},
	})
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("gc-wisp-live")
	if err == nil {
		t.Fatal("Get succeeded, want the wisp query error")
	}
	if errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("err = %v; a failed wisp fallback must not read as ErrNotFound", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("err = %v, want the underlying wisp query error", err)
	}
}

// A wisp fallback that itself reports a bead-level miss is still a miss.
func TestBdStoreGetEphemeralFallbackNotFoundErrorIsErrNotFound(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- gc-wisp-gone`: {
			err: fmt.Errorf("issue gc-wisp-gone not found"),
		},
		`bd query --json ephemeral=true AND id=gc-wisp-gone --all --limit 1`: {
			err: fmt.Errorf("exit status 1: no issues found"),
		},
	})
	s := beads.NewBdStore("/city", runner)
	if _, err := s.Get("gc-wisp-gone"); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// Infrastructure failures whose text happens to say "not found" (a missing bd
// binary, Dolt's "database not found" mid-restart) say nothing about the bead
// and must not map to ErrNotFound.
func TestBdStoreGetInfraNotFoundIsNotErrNotFound(t *testing.T) {
	for _, msg := range []string{
		`exec: "bd": executable file not found in $PATH`,
		"exit status 1: Error: database not found: beads",
		"exit status 1: Error 1146: table not found: wisps",
		"exit status 1: beads workspace not found: /city/.beads",
		"sh: 1: bd: command not found",
	} {
		t.Run(msg, func(t *testing.T) {
			runner := func(_, _ string, _ ...string) ([]byte, error) {
				return nil, errors.New(msg)
			}
			s := beads.NewBdStore("/city", runner)
			_, err := s.Get("gc-wisp-abc")
			if err == nil {
				t.Fatal("Get succeeded, want an error")
			}
			if errors.Is(err, beads.ErrNotFound) {
				t.Fatalf("err = %v; an infrastructure failure must not read as ErrNotFound", err)
			}
		})
	}
}

func TestBdStoreListUsesDecodedUpdatedAtForUpdatedBefore(t *testing.T) {
	cutoff := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return nil, fmt.Errorf("unexpected command name %q", name)
		}
		if strings.Join(args, " ") != "list --json --label=stale --include-infra --include-gates --limit 0" {
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
		return []byte(`[
			{"id":"old","title":"old","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z","labels":["stale"]},
			{"id":"recent","title":"recent","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-04T00:00:00Z","labels":["stale"]}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Label:         "stale",
		UpdatedBefore: cutoff,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "old" {
		t.Fatalf("List(UpdatedBefore) = %+v, want only old bead", got)
	}
	if !got[0].UpdatedAt.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("UpdatedAt = %s, want decoded updated_at", got[0].UpdatedAt)
	}
}

func TestBdIssueToBeadFallsBackToMetadataFrom(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- bd-msg-1`: {
			out: []byte(`[{"id":"bd-msg-1","title":"Update reminder","status":"open","issue_type":"message","created_at":"2025-01-15T10:30:00Z","assignee":"corp/lawrence","metadata":{"from":"priya"}}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	b, err := s.Get("bd-msg-1")
	if err != nil {
		t.Fatal(err)
	}
	if b.From != "priya" {
		t.Fatalf("From = %q, want priya", b.From)
	}
}

func TestBdStoreGetNotFound(t *testing.T) {
	// Real "not found" scenario: bd show returns an empty JSON array.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("nonexistent-999")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestBdStoreGetCLIError(t *testing.T) {
	// CLI error should NOT be wrapped as ErrNotFound.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("nonexistent-999")
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, beads.ErrNotFound) {
		t.Errorf("CLI error should not be ErrNotFound, got %v", err)
	}
}

func TestBdStoreGetCLINotFound(t *testing.T) {
	// bd CLI "not found" error should be wrapped as ErrNotFound.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1: Error fetching x: no issue found matching \"x\"")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("x")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestBdStoreGetWispTierFailureIsNotNotFound(t *testing.T) {
	// bd show misses (the bead may be a wisp), then the wisp-tier lookup
	// itself fails. Absence is unproven, so Get must not report ErrNotFound.
	runner := func(_, _ string, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return nil, fmt.Errorf("exit status 1: Error fetching gc-1: no issue found matching \"gc-1\"")
		}
		return nil, fmt.Errorf("exit status 1: dial tcp 127.0.0.1:3307: connection refused")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("gc-1")
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want the wisp-tier failure, not ErrNotFound", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("error = %v, want it to carry the wisp-tier failure", err)
	}
}

func TestBdStoreGetWispTierSchemaErrorIsNotNotFound(t *testing.T) {
	// "not found" in a failure message is not bd reporting a missing bead.
	runner := func(_, _ string, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return nil, fmt.Errorf("exit status 1: Error fetching gc-1: no issue found matching \"gc-1\"")
		}
		return nil, fmt.Errorf("exit status 1: Error 1146: table wisps not found")
	}
	_, err := beads.NewBdStore("/city", runner).Get("gc-1")
	if err == nil || errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get with an unreadable wisp table = %v, want the query failure, not ErrNotFound", err)
	}
}

func TestBdStoreGetMalformedWispTierOutputIsNotNotFound(t *testing.T) {
	// Truncated output that happens to contain bd's no-match wording is a
	// parse failure, not bd reporting a missing bead.
	runner := func(_, _ string, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return nil, fmt.Errorf("exit status 1: Error fetching gc-1: no issue found matching \"gc-1\"")
		}
		return []byte(`[{"id":"gc-1","title":"no issue found","status":"open"`), nil
	}
	_, err := beads.NewBdStore("/city", runner).Get("gc-1")
	if err == nil || errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get with malformed wisp-tier output = %v, want the parse failure, not ErrNotFound", err)
	}
}

func TestBdStoreGetRetriesTransientWispTierFailure(t *testing.T) {
	queries := 0
	runner := func(_, _ string, args ...string) ([]byte, error) {
		if args[0] == "show" {
			return nil, fmt.Errorf("exit status 1: Error fetching gc-1: no issue found matching \"gc-1\"")
		}
		queries++
		if queries == 1 {
			return nil, fmt.Errorf("exit status 1: invalid connection")
		}
		return []byte(`[{"id":"gc-1","title":"wisp","status":"open","issue_type":"task","ephemeral":true}]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.Get("gc-1")
	if err != nil {
		t.Fatalf("Get after one transient wisp-tier failure: %v", err)
	}
	if got.ID != "gc-1" || queries != 2 {
		t.Fatalf("Get = %+v after %d wisp queries, want gc-1 after a retry", got, queries)
	}
}

// TestBdStoreReadDoesNotRetryOwnExecTimeout pins #5256's residual: a read
// whose own exec deadline fired is returned after one attempt instead of being
// retried, which multiplied the 120s read budget against a wedged Dolt.
func TestBdStoreReadDoesNotRetryOwnExecTimeout(t *testing.T) {
	for name, timeoutErr := range map[string]error{
		"per-command":                 fmt.Errorf("timed out after 2m0s: %w", beads.ErrBDCommandTimeout),
		"caller deadline":             fmt.Errorf("timed out after 500ms (caller deadline): %w", beads.ErrBDCommandTimeout),
		"per-command with stderr":     fmt.Errorf("%w: dial tcp 127.0.0.1:3306: i/o timeout", fmt.Errorf("timed out after 2m0s: %w", beads.ErrBDCommandTimeout)),
		"caller deadline with stderr": fmt.Errorf("%w: invalid connection", fmt.Errorf("timed out after 500ms (caller deadline): %w", beads.ErrBDCommandTimeout)),
	} {
		t.Run(name, func(t *testing.T) {
			lists := 0
			runner := func(_, _ string, args ...string) ([]byte, error) {
				if args[0] == "list" {
					lists++
				}
				return nil, timeoutErr
			}
			_, err := beads.NewBdStore("/city", runner).List(beads.ListQuery{Label: "order-run:dolt-health"})
			if !errors.Is(err, beads.ErrBDCommandTimeout) {
				t.Fatalf("List error = %v, want it to wrap ErrBDCommandTimeout", err)
			}
			if lists != 1 {
				t.Fatalf("bd list ran %d times, want 1: a read whose own exec deadline fired must not be retried", lists)
			}
		})
	}
}

// TestBdStoreReadRetriesTransportErrors guards that excluding the exec
// runner's own deadline from read retry does not over-exclude: transport
// faults, including deadline text that bd itself reported, stay retryable.
func TestBdStoreReadRetriesTransportErrors(t *testing.T) {
	for _, failure := range []string{
		"invalid connection",
		"driver: bad connection",
		"read tcp 127.0.0.1:53001->127.0.0.1:3306: connection reset by peer",
		"write tcp 127.0.0.1:53001->127.0.0.1:3306: broken pipe",
		"dial tcp 127.0.0.1:3306: i/o timeout",
		"Error: dial tcp 127.0.0.1:3306: context deadline exceeded",
		"exit status 1: bd: query timed out after 5s",
	} {
		t.Run(failure, func(t *testing.T) {
			lists := 0
			runner := func(_, _ string, args ...string) ([]byte, error) {
				if args[0] != "list" {
					return nil, fmt.Errorf("unexpected bd %s", args[0])
				}
				lists++
				if lists == 1 {
					return nil, errors.New("exit status 1: " + failure)
				}
				return []byte(`[{"id":"gc-1","title":"run","status":"open","issue_type":"task","labels":["order-run:dolt-health"]}]`), nil
			}
			got, err := beads.NewBdStore("/city", runner).List(beads.ListQuery{Label: "order-run:dolt-health"})
			if err != nil {
				t.Fatalf("List after one %q failure: %v", failure, err)
			}
			if lists != 2 || len(got) != 1 || got[0].ID != "gc-1" {
				t.Fatalf("List = %+v after %d bd list runs, want gc-1 after one retry", got, lists)
			}
		})
	}
}

func TestBdStoreGetWispTierFailureWithNoMatchTextIsNotNotFound(t *testing.T) {
	// A failure can carry bd's no-match wording without bd having answered:
	// a transport fault that outlasted the read retries, or an infrastructure
	// failure. Nor does bd show's "issue X not found" wording count: bd query
	// answers a miss with an empty list, so that text on its failure path came
	// from somewhere other than a lookup. Absence is unproven, so Get must not
	// report ErrNotFound.
	for name, failure := range map[string]string{
		"transport":      "exit status 1: connection reset by peer; no issues found in retry",
		"infrastructure": "exit status 1: database not found; no issues found",
		"show wording":   "exit status 1: issue gc-1 not found",
	} {
		t.Run(name, func(t *testing.T) {
			runner := func(_, _ string, args ...string) ([]byte, error) {
				if args[0] == "show" {
					return nil, fmt.Errorf("exit status 1: Error fetching gc-1: no issue found matching \"gc-1\"")
				}
				return nil, errors.New(failure)
			}
			_, err := beads.NewBdStore("/city", runner).Get("gc-1")
			if err == nil || errors.Is(err, beads.ErrNotFound) || !strings.Contains(err.Error(), failure) {
				t.Fatalf("Get with wisp-tier failure %q = %v, want that failure, not ErrNotFound", failure, err)
			}
		})
	}
}

func TestBdStoreGetBadJSON(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`not json`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("bd-abc-123")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "parsing JSON") {
		t.Errorf("error = %q, want to contain 'parsing JSON'", err)
	}
}

func TestBdStoreGetEmptyArray(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("bd-abc-123")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

// TestBdStoreGetExactIDGuard verifies that BdStore.Get returns ErrIDCollision
// (which wraps ErrNotFound) when bd's fuzzy resolver returns a different bead
// than requested (gcy-g4o). e.g. requesting "gcy-dv7" must NOT silently accept
// "gcy-wisp-dv78". Both errors.Is(err, ErrNotFound) and
// errors.Is(err, ErrIDCollision) must hold so mutation guards can distinguish
// a genuine collision from a plain absent bead.
func TestBdStoreGetExactIDGuard(t *testing.T) {
	// bd returns a bead whose ID is a superset of the requested ID.
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- gcy-dv7`: {
			out: []byte(`[{"id":"gcy-wisp-dv78","title":"Wrong bead","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	_, err := s.Get("gcy-dv7")
	if err == nil {
		t.Fatal("Get returned nil error, want ErrIDCollision")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("Get error = %v, want errors.Is(err, ErrNotFound) true", err)
	}
	if !errors.Is(err, beads.ErrIDCollision) {
		t.Errorf("Get error = %v, want errors.Is(err, ErrIDCollision) true", err)
	}
}

// TestBdStoreMutationsPassThroughOnNotFound verifies that Update/Delete/Close
// always reach bd directly (internal hot-path callers supply canonical full IDs;
// the exact-ID collision guard lives at the CLI/API entry points — gcy-g4o).
func TestBdStoreMutationsPassThroughOnNotFound(t *testing.T) {
	var updateCalled, deleteCalled, closeCalled bool
	runner := func(_, name string, args ...string) ([]byte, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch {
		case strings.HasPrefix(cmd, "bd update "):
			updateCalled = true
			return nil, fmt.Errorf("bd: issue not found")
		case strings.HasPrefix(cmd, "bd delete "):
			deleteCalled = true
			return nil, fmt.Errorf("bd: issue not found")
		case strings.HasPrefix(cmd, "bd close "):
			closeCalled = true
			return nil, fmt.Errorf("bd: issue not found")
		}
		return nil, fmt.Errorf("unexpected: %s", cmd)
	}
	s := beads.NewBdStore("/city", runner)
	title := "x"
	_ = s.Update("gcy-dv7", beads.UpdateOpts{Title: &title})
	_ = s.Delete("gcy-dv7")
	_ = s.Close("gcy-dv7")
	if !updateCalled {
		t.Error("Update did not reach bd when bead was not-found (should pass through)")
	}
	if !deleteCalled {
		t.Error("Delete did not reach bd when bead was not-found (should pass through)")
	}
	if !closeCalled {
		t.Error("Close did not reach bd when bead was not-found (should pass through)")
	}
}

// --- Close ---

func TestBdStoreClose(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd close --force --json -- bd-abc-123`: {
			out: []byte(`[{"id":"bd-abc-123","title":"test","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	if err := s.Close("bd-abc-123"); err != nil {
		t.Fatal(err)
	}
}

func TestBdStoreCloseForwardsStampedCloseReason(t *testing.T) {
	const reason = "nudge failed: queue terminalization rejected delivery"
	var closeArgs []string
	var closed bool
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return nil, fmt.Errorf("unexpected command name: %s", name)
		}
		switch strings.Join(args, " ") {
		case "show --json -- bd-abc-123":
			status := "open"
			if closed {
				status = "closed"
			}
			return []byte(`[{"id":"bd-abc-123","title":"test","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"close_reason":"` + reason + `"}}]`), nil
		case "close --force --json --reason " + reason + " -- bd-abc-123":
			closeArgs = append([]string(nil), args...)
			closed = true
			return []byte(`[{"id":"bd-abc-123","title":"test","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
	}

	s := beads.NewBdStore("/city", runner)
	if err := s.Close("bd-abc-123"); err != nil {
		t.Fatal(err)
	}

	want := []string{"close", "--force", "--json", "--reason", reason, "--", "bd-abc-123"}
	if got := fmt.Sprint(closeArgs); got != fmt.Sprint(want) {
		t.Fatalf("close args = %v, want %v", closeArgs, want)
	}
}

func TestBdStoreCloseWithReasonUsesExplicitReasonWithoutShow(t *testing.T) {
	const reason = "convoy autoclose: all children closed"
	var closeArgs []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return nil, fmt.Errorf("unexpected command name: %s", name)
		}
		if len(args) > 0 && args[0] == "show" {
			return nil, fmt.Errorf("unexpected bd show before explicit-reason close")
		}
		switch strings.Join(args, " ") {
		case "close --force --json --reason " + reason + " -- bd-x":
			closeArgs = append([]string(nil), args...)
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"convoy","created_at":"2025-01-15T10:30:00Z"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
	}

	s := beads.NewBdStore("/city", runner)
	if err := s.CloseWithReason("bd-x", "  "+reason+"  "); err != nil {
		t.Fatal(err)
	}

	want := []string{"close", "--force", "--json", "--reason", reason, "--", "bd-x"}
	if got := fmt.Sprint(closeArgs); got != fmt.Sprint(want) {
		t.Fatalf("close args = %v, want %v", closeArgs, want)
	}
}

func TestBdStoreReopenUsesReopenCommand(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd reopen --json -- bd-abc-123`: {
			out: []byte(`{"id":"bd-abc-123","status":"open"}`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	if err := s.Reopen("bd-abc-123"); err != nil {
		t.Fatalf("Reopen() error = %v", err)
	}
}

// TestBdStoreReopenClearsStaleCloseReasonFirst pins that a reopen clears the
// metadata.close_reason Close forwards as --reason, before bd reopen runs, so a
// later close without a reason does not report the previous close's reason.
func TestBdStoreReopenClearsStaleCloseReasonFirst(t *testing.T) {
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return nil, fmt.Errorf("unexpected command name: %s", name)
		}
		call := strings.Join(args, " ")
		calls = append(calls, call)
		switch call {
		case "show --json -- bd-abc-123":
			return []byte(`[{"id":"bd-abc-123","title":"test","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z","close_reason":"duplicate of bd-1","metadata":{"close_reason":"duplicate of bd-1"}}]`), nil
		case "update --json --set-metadata close_reason= -- bd-abc-123":
			return []byte(`[{"id":"bd-abc-123","status":"closed"}]`), nil
		case "reopen --json -- bd-abc-123":
			return []byte(`{"id":"bd-abc-123","status":"open"}`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", call)
		}
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.Reopen("bd-abc-123"); err != nil {
		t.Fatalf("Reopen() error = %v", err)
	}
	want := []string{"show --json -- bd-abc-123", "update --json --set-metadata close_reason= -- bd-abc-123", "reopen --json -- bd-abc-123"}
	if fmt.Sprint(calls) != fmt.Sprint(want) {
		t.Fatalf("bd calls = %q, want %q", calls, want)
	}
}

func TestBdStoreCloseNotFound(t *testing.T) {
	// Generic CLI error without "not found" should NOT be ErrNotFound.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.Close("nonexistent-999")
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, beads.ErrNotFound) {
		t.Errorf("generic CLI error should not be ErrNotFound, got %v", err)
	}
}

func TestBdStoreCloseCLINotFound(t *testing.T) {
	// bd CLI "issue not found" should be wrapped as ErrNotFound.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		// close returns "not found", Get also returns "not found" → truly not found.
		return nil, fmt.Errorf("exit status 1: Error closing x: issue not found: x")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.Close("x")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

// TestBdStoreCloseForwardsMetadataReason verifies that when a bead has
// metadata.close_reason set, BdStore.Close() forwards it as the
// --reason argument to bd close. This is required for cities running
// with validation.on-close=error, where bd rejects close calls without
// an explicit reason. Callers (e.g. session_reconcile, convoy
// autoclose) set metadata.close_reason before invoking Close; this
// test pins that the value flows through.
func TestBdStoreCloseForwardsMetadataReason(t *testing.T) {
	const reason = "convoy autoclose: all children closed"
	var closeArgs []string
	var closed bool
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "show":
			status := "open"
			if closed {
				status = "closed"
			}
			return []byte(`[{"id":"bd-x","title":"t","status":"` + status + `","issue_type":"convoy","created_at":"2025-01-15T10:30:00Z","metadata":{"close_reason":"convoy autoclose: all children closed"}}]`), nil
		case "close":
			closeArgs = append([]string{}, args...)
			closed = true
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"convoy","created_at":"2025-01-15T10:30:00Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.Close("bd-x"); err != nil {
		t.Fatal(err)
	}

	want := []string{"close", "--force", "--json", "--reason", reason, "--", "bd-x"}
	if !reflect.DeepEqual(closeArgs, want) {
		t.Errorf("close args = %v, want %v", closeArgs, want)
	}
}

// TestBdStoreCloseOmitsReasonWhenMetadataAbsent verifies that when no
// close_reason metadata is present, BdStore.Close() does not pass
// --reason and lets bd assign its default. This preserves backward
// compatibility for callers that don't pre-stamp a reason.
func TestBdStoreCloseOmitsReasonWhenMetadataAbsent(t *testing.T) {
	var closeArgs []string
	var closed bool
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "show":
			status := "open"
			if closed {
				status = "closed"
			}
			return []byte(`[{"id":"bd-x","title":"t","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		case "close":
			closeArgs = append([]string{}, args...)
			closed = true
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.Close("bd-x"); err != nil {
		t.Fatal(err)
	}

	want := []string{"close", "--force", "--json", "--", "bd-x"}
	if !reflect.DeepEqual(closeArgs, want) {
		t.Errorf("close args = %v, want %v (no --reason when metadata absent)", closeArgs, want)
	}
}

// TestBdStoreCloseTrimsMetadataReason verifies that whitespace
// surrounding metadata.close_reason is stripped before forwarding, so
// leading/trailing newlines or spaces from metadata persistence don't
// pass through to bd's validator.
func TestBdStoreCloseTrimsMetadataReason(t *testing.T) {
	var closeArgs []string
	var closed bool
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "show":
			status := "open"
			if closed {
				status = "closed"
			}
			return []byte(`[{"id":"bd-x","title":"t","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"close_reason":"  convoy autoclose: all children closed  \n"}}]`), nil
		case "close":
			closeArgs = append([]string{}, args...)
			closed = true
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.Close("bd-x"); err != nil {
		t.Fatal(err)
	}

	const want = "convoy autoclose: all children closed"
	for i, arg := range closeArgs {
		if arg == "--reason" && i+1 < len(closeArgs) {
			if closeArgs[i+1] != want {
				t.Errorf("forwarded reason = %q, want %q (trimmed)", closeArgs[i+1], want)
			}
			return
		}
	}
	t.Errorf("close args missing --reason: %v", closeArgs)
}

// TestBdStoreCloseWhitespaceMetadataReason verifies that a
// whitespace-only metadata.close_reason is treated as absent — no
// --reason is forwarded. Mirrors the trim-then-empty-check pattern.
func TestBdStoreCloseWhitespaceMetadataReason(t *testing.T) {
	var closeArgs []string
	var closed bool
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "show":
			status := "open"
			if closed {
				status = "closed"
			}
			return []byte(`[{"id":"bd-x","title":"t","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"close_reason":"   "}}]`), nil
		case "close":
			closeArgs = append([]string{}, args...)
			closed = true
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.Close("bd-x"); err != nil {
		t.Fatal(err)
	}

	for _, arg := range closeArgs {
		if arg == "--reason" {
			t.Errorf("close args contain --reason for whitespace-only metadata: %v", closeArgs)
			return
		}
	}
}

// TestBdStoreCloseHonestyGuardRejectsUnclosedAfterSuccess pins the honesty
// guard: when bd close exits 0 but a re-read shows the bead is still open,
// close must NOT report success. bd's import-revert race
// (gastownhall/beads#3948) can roll a committed close back to open after the
// CLI has already returned 0, so the exit code alone is not trustworthy.
func TestBdStoreCloseHonestyGuardRejectsUnclosedAfterSuccess(t *testing.T) {
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "close":
			// bd reports success...
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		case "show":
			// ...but the bead is actually still open (race reverted it).
			return []byte(`[{"id":"bd-x","title":"t","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	err := s.CloseWithReason("bd-x", "deterministic test reason value")
	if err == nil {
		t.Fatal("expected error when bd close exits 0 but status stays open")
	}
	if !strings.Contains(err.Error(), "gastownhall/beads#3948") {
		t.Errorf("error %q must name gastownhall/beads#3948", err)
	}
}

// TestBdStoreCloseHonestyGuardAcceptsConfirmedClose verifies the guard does
// not reject a close that genuinely landed: bd exits 0 and the re-read
// confirms status closed.
func TestBdStoreCloseHonestyGuardAcceptsConfirmedClose(t *testing.T) {
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "close", "show":
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.CloseWithReason("bd-x", "deterministic test reason value"); err != nil {
		t.Fatalf("confirmed close should succeed, got %v", err)
	}
}

// TestBdStoreCloseHonestyGuardToleratesReadFailure verifies the guard does not
// convert a transient post-close read failure into a close failure: bd
// reported success, so absent positive evidence of a revert we trust it.
func TestBdStoreCloseHonestyGuardToleratesReadFailure(t *testing.T) {
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "close":
			return []byte(`[{"id":"bd-x","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		case "show":
			return nil, fmt.Errorf("exit status 1: transient backend error")
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.CloseWithReason("bd-x", "deterministic test reason value"); err != nil {
		t.Fatalf("close should succeed when post-close read fails, got %v", err)
	}
}

func TestBdStoreUpdateCLINotFound(t *testing.T) {
	// bd CLI "not found" from update should be wrapped as ErrNotFound.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1: Error resolving x: no issue found matching \"x\"")
	}
	s := beads.NewBdStore("/city", runner)
	desc := "whatever"
	err := s.Update("x", beads.UpdateOpts{Description: &desc})
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestBdStoreUpdateEmptyOpts(t *testing.T) {
	// Update with no fields should be a no-op (no bd call).
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		t.Fatal("runner should not be called for empty update")
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.Update("bd-abc-123", beads.UpdateOpts{}); err != nil {
		t.Errorf("empty Update should succeed, got %v", err)
	}
}

func TestBdStoreClaimReturnsClaimedBead(t *testing.T) {
	var gotArgs []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			t.Fatalf("name = %q, want bd", name)
		}
		gotArgs = append([]string(nil), args...)
		return []byte(`[{"id":"bd-42","title":"Do it","status":"in_progress","assignee":"worker-1","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	claimed, ok, err := s.Claim("bd-42")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("Claim ok = false, want true")
	}
	if claimed.ID != "bd-42" || claimed.Status != "in_progress" || claimed.Assignee != "worker-1" {
		t.Fatalf("claimed bead = %+v, want claimed bd-42 assigned to worker-1", claimed)
	}
	if got := strings.Join(gotArgs, " "); got != "update --claim --json -- bd-42" {
		t.Fatalf("args = %q, want bd claim update args", got)
	}
}

func TestBdStoreClaimConflictReturnsFalse(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`{"error":"issue is already assigned to worker-2"}`), fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	claimed, ok, err := s.Claim("bd-42")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("Claim ok = true, want false; claimed=%+v", claimed)
	}
}

func TestBdStoreUpdatePassesPriority(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-42","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	priority := 0
	if err := s.Update("bd-42", beads.UpdateOpts{Priority: &priority}); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--priority 0") {
		t.Fatalf("args = %q, want priority flag", args)
	}
}

// TestBdStoreTxRunsBeforeTxHookFirst: the WithBdStoreBeforeTx hook runs once
// per transaction, before the callback reads anything.
func TestBdStoreTxRunsBeforeTxHookFirst(t *testing.T) {
	var events []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		events = append(events, strings.Join(args, " "))
		return []byte(`[{"id":"bd-42","title":"before","status":"open","issue_type":"task","priority":2,"created_at":"2025-01-15T10:30:00Z"}]`), nil
	}
	store := beads.NewBdStore(t.TempDir(), runner, beads.WithBdStoreBeforeTx(func() {
		events = append(events, "before-tx")
	}))
	errAbort := errors.New("abort")
	title := "after"
	err := store.Tx("test", func(tx beads.Tx) error {
		if err := tx.Update("bd-42", beads.UpdateOpts{Title: &title}); err != nil {
			return err
		}
		return errAbort
	})
	if !errors.Is(err, errAbort) {
		t.Fatalf("Tx = %v, want the callback's error", err)
	}
	if got, want := strings.Join(events, " | "), "before-tx | show --json -- bd-42"; got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestBdStoreTxCombinesWritesForSameBead(t *testing.T) {
	var commands []string
	closed := false
	description := "seed"
	metadata := map[string]string{"existing": "kept"}
	runner := func(_, name string, args ...string) ([]byte, error) {
		commands = append(commands, name+" "+strings.Join(args, " "))
		switch strings.Join(args, " ") {
		case "show --json -- bd-42":
			status := "open"
			if closed {
				status = "closed"
			}
			payload := fmt.Sprintf(
				`[{"id":"bd-42","title":"before","status":%q,"issue_type":"task","priority":2,"created_at":"2025-01-15T10:30:00Z","description":%q,"metadata":%s}]`,
				status,
				description,
				mustJSON(t, metadata),
			)
			return []byte(payload), nil
		case "close --force --json --reason completed during transaction -- bd-42":
			closed = true
			description = ""
			metadata = map[string]string{}
			return []byte(`[{"id":"bd-42","title":"before","status":"closed","issue_type":"task","priority":2,"created_at":"2025-01-15T10:30:00Z","description":"","metadata":{}}]`), nil
		case "update --json --title before --type task --priority 2 --description after --set-metadata close_reason=completed during transaction --set-metadata existing=kept --set-metadata tx=applied -- bd-42":
			description = "after"
			metadata["close_reason"] = "completed during transaction"
			metadata["existing"] = "kept"
			metadata["tx"] = "applied"
			return []byte(`[{"id":"bd-42","title":"before","status":"open","issue_type":"task","priority":2,"created_at":"2025-01-15T10:30:00Z","description":"after","metadata":{"close_reason":"completed during transaction","existing":"kept","tx":"applied"}}]`), nil
		case "update --json --title before --status closed --type task --priority 2 --description after --set-metadata close_reason=completed during transaction --set-metadata existing=kept --set-metadata tx=applied -- bd-42":
			closed = true
			description = "after"
			metadata["close_reason"] = "completed during transaction"
			metadata["existing"] = "kept"
			metadata["tx"] = "applied"
			return []byte(`[{"id":"bd-42","title":"before","status":"closed","issue_type":"task","priority":2,"created_at":"2025-01-15T10:30:00Z","description":"after","metadata":{"close_reason":"completed during transaction","existing":"kept","tx":"applied"}}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
	}
	s := beads.NewBdStore("/city", runner)

	desc := "after"
	err := s.Tx("combine", func(tx beads.Tx) error {
		if err := tx.Update("bd-42", beads.UpdateOpts{Description: &desc}); err != nil {
			return err
		}
		if err := tx.SetMetadataBatch("bd-42", map[string]string{"tx": "applied"}); err != nil {
			return err
		}
		if err := tx.SetMetadataBatch("bd-42", map[string]string{"close_reason": "completed during transaction"}); err != nil {
			return err
		}
		return tx.Close("bd-42")
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("bd-42")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "closed" {
		t.Fatalf("Status after Tx = %q, want closed", got.Status)
	}
	if got.Description != "after" {
		t.Fatalf("Description after Tx = %q, want after", got.Description)
	}
	if got.Metadata["tx"] != "applied" {
		t.Fatalf("Metadata[tx] after Tx = %q, want applied", got.Metadata["tx"])
	}
	if got.Metadata["close_reason"] != "completed during transaction" {
		t.Fatalf("Metadata[close_reason] after Tx = %q, want completed during transaction", got.Metadata["close_reason"])
	}

	want := []string{
		"bd show --json -- bd-42", // Tx initial Get
		"bd update --json --title before --type task --priority 2 --description after --set-metadata close_reason=completed during transaction --set-metadata existing=kept --set-metadata tx=applied -- bd-42",
		"bd show --json -- bd-42", // honesty re-read after update (close's honesty guard)
		"bd close --force --json --reason completed during transaction -- bd-42",
		"bd show --json -- bd-42", // honesty re-read after close (close's honesty guard)
		"bd update --json --title before --status closed --type task --priority 2 --description after --set-metadata close_reason=completed during transaction --set-metadata existing=kept --set-metadata tx=applied -- bd-42",
		"bd show --json -- bd-42", // Tx final Get
		"bd show --json -- bd-42", // final Get after Tx
	}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("commands = %#v, want %#v", commands, want)
	}
}

func TestBdStoreTxCloseOnlyUsesCloseCommand(t *testing.T) {
	var commands []string
	var closed bool
	runner := func(_, name string, args ...string) ([]byte, error) {
		commands = append(commands, name+" "+strings.Join(args, " "))
		switch strings.Join(args, " ") {
		case "show --json -- bd-42":
			status := "open"
			if closed {
				status = "closed"
			}
			return []byte(`[{"id":"bd-42","title":"before","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"close_reason":"completed during transaction"}}]`), nil
		case "close --force --json --reason completed during transaction -- bd-42":
			closed = true
			return []byte(`[{"id":"bd-42","title":"before","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
	}
	s := beads.NewBdStore("/city", runner)

	if err := s.Tx("close", func(tx beads.Tx) error {
		return tx.Close("bd-42")
	}); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"bd show --json -- bd-42", // Tx initial Get
		"bd close --force --json --reason completed during transaction -- bd-42",
		"bd show --json -- bd-42", // honesty re-read after close
	}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("commands = %#v, want %#v", commands, want)
	}
}

func TestBdStoreTxRetriesTransientUpdateApply(t *testing.T) {
	updateCalls := 0
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "show --json -- bd-42":
			return []byte(`[{"id":"bd-42","title":"before","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		case "update --json --title before --status open --type task --set-metadata tx=applied -- bd-42":
			updateCalls++
			if updateCalls == 1 {
				return nil, fmt.Errorf("exit status 1: Error updating bd-42: dolt commit: Error 1213 (40001): serialization failure: this transaction conflicts with a committed transaction from another client, try restarting transaction")
			}
			return []byte(`[{"id":"bd-42","title":"before","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"tx":"applied"}}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
	}
	s := beads.NewBdStore("/city", runner)

	err := s.Tx("retry", func(tx beads.Tx) error {
		return tx.SetMetadataBatch("bd-42", map[string]string{"tx": "applied"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if updateCalls != 2 {
		t.Fatalf("updateCalls = %d, want 2", updateCalls)
	}
}

func TestBdStoreTxPreservesAddsAndRemovesLabels(t *testing.T) {
	var commands []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		commands = append(commands, name+" "+strings.Join(args, " "))
		switch strings.Join(args, " ") {
		case "show --json -- bd-42":
			return []byte(`[{"id":"bd-42","title":"before","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","labels":["a","b"]}]`), nil
		case "update --json --title before --status open --type task --add-label b --add-label c --remove-label a -- bd-42":
			return []byte(`[{"id":"bd-42","title":"before","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","labels":["b","c"]}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
	}
	s := beads.NewBdStore("/city", runner)

	if err := s.Tx("labels", func(tx beads.Tx) error {
		return tx.Update("bd-42", beads.UpdateOpts{
			Labels:       []string{"c"},
			RemoveLabels: []string{"a"},
		})
	}); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"bd show --json -- bd-42", // Tx initial Get
		"bd update --json --title before --status open --type task --add-label b --add-label c --remove-label a -- bd-42",
	}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("commands = %#v, want %#v", commands, want)
	}
}

func TestBdStoreUpdateAllBatchesIDsAndRetriesTransientWrite(t *testing.T) {
	var calls [][]string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return nil, fmt.Errorf("unexpected command name %q", name)
		}
		calls = append(calls, append([]string(nil), args...))
		if len(calls) == 1 {
			return nil, fmt.Errorf("Error 1213 (40001): serialization failure")
		}
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	status := "closed"
	updated, err := s.UpdateAll([]string{"bd-1", "bd-2"}, beads.UpdateOpts{
		Status: &status,
		Metadata: map[string]string{
			"phase":      "abort",
			"gc.outcome": "skipped",
		},
	})
	if err != nil {
		t.Fatalf("UpdateAll: %v", err)
	}
	if updated != 2 {
		t.Fatalf("updated = %d, want 2", updated)
	}
	want := []string{
		"update", "--json",
		"--status", "closed",
		"--set-metadata", "gc.outcome=skipped",
		"--set-metadata", "phase=abort",
		"--", "bd-1", "bd-2",
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2 transient retry attempts", len(calls))
	}
	for i, got := range calls {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("call[%d] = %v, want %v", i, got, want)
		}
	}
}

func TestBdStoreWaitForParentProjection(t *testing.T) {
	var mu sync.Mutex
	showCalls := 0
	parentListCalls := 0

	runner := func(_, _ string, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")

		mu.Lock()
		defer mu.Unlock()

		switch cmd {
		case "show --json -- bd-child":
			showCalls++
			if showCalls == 1 {
				return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
			}
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-parent"}]`), nil
		case "list --json --all --include-infra --include-gates --limit 0 --parent bd-parent":
			parentListCalls++
			if parentListCalls == 1 {
				return []byte(`[]`), nil
			}
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-parent"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", cmd)
		}
	}

	s := beads.NewBdStore("/city", runner)
	if err := s.WaitForParentProjection(context.Background(), "bd-child", "", "bd-parent"); err != nil {
		t.Fatalf("WaitForParentProjection: %v", err)
	}
	if parentListCalls < 2 {
		t.Fatalf("parentListCalls = %d, want at least 2", parentListCalls)
	}
}

func TestBdStoreWaitForParentRemovalProjection(t *testing.T) {
	var mu sync.Mutex
	showCalls := 0
	oldParentListCalls := 0

	runner := func(_, _ string, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")

		mu.Lock()
		defer mu.Unlock()

		switch cmd {
		case "show --json -- bd-child":
			showCalls++
			if showCalls == 1 {
				return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-parent"}]`), nil
			}
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		case "list --json --all --include-infra --include-gates --limit 0 --parent bd-parent":
			oldParentListCalls++
			if oldParentListCalls == 1 {
				return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-parent"}]`), nil
			}
			return []byte(`[]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", cmd)
		}
	}

	s := beads.NewBdStore("/city", runner)
	if err := s.WaitForParentProjection(context.Background(), "bd-child", "bd-parent", ""); err != nil {
		t.Fatalf("WaitForParentProjection: %v", err)
	}
	if oldParentListCalls < 2 {
		t.Fatalf("oldParentListCalls = %d, want at least 2", oldParentListCalls)
	}
}

func TestBdStoreWaitForParentProjectionDetectsSupersededParent(t *testing.T) {
	runner := func(_, _ string, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		switch cmd {
		case "list --json --all --include-infra --include-gates --limit 0 --parent bd-new":
			return []byte(`[]`), nil
		case "list --json --all --include-infra --include-gates --limit 0 --parent bd-old":
			return []byte(`[]`), nil
		case "show --json -- bd-child":
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-other"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", cmd)
		}
	}

	s := beads.NewBdStore("/city", runner)
	err := s.WaitForParentProjection(context.Background(), "bd-child", "bd-old", "bd-new")
	if !errors.Is(err, beads.ErrParentProjectionSuperseded) {
		t.Fatalf("err = %v, want ErrParentProjectionSuperseded", err)
	}
}

func TestBdStoreWaitForParentProjectionGetsBeforeListing(t *testing.T) {
	var mu sync.Mutex
	showCalls := 0
	listedBeforeCurrentParentChanged := false

	runner := func(_, _ string, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")

		mu.Lock()
		defer mu.Unlock()

		switch cmd {
		case "show --json -- bd-child":
			showCalls++
			if showCalls == 1 {
				return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-old"}]`), nil
			}
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-new"}]`), nil
		case "list --json --all --include-infra --include-gates --limit 0 --parent bd-old":
			if showCalls < 2 {
				listedBeforeCurrentParentChanged = true
			}
			return []byte(`[]`), nil
		case "list --json --all --include-infra --include-gates --limit 0 --parent bd-new":
			if showCalls < 2 {
				listedBeforeCurrentParentChanged = true
			}
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-new"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: bd %s", cmd)
		}
	}

	s := beads.NewBdStore("/city", runner)
	if err := s.WaitForParentProjection(context.Background(), "bd-child", "bd-old", "bd-new"); err != nil {
		t.Fatalf("WaitForParentProjection: %v", err)
	}
	if listedBeforeCurrentParentChanged {
		t.Fatal("WaitForParentProjection listed parent children before Get observed the new parent")
	}
}

func TestBdStoreCloseCLIError(t *testing.T) {
	// CLI error should NOT be wrapped as ErrNotFound.
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("connection refused")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.Close("bd-abc-123")
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, beads.ErrNotFound) {
		t.Errorf("CLI error should not be ErrNotFound, got %v", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("error should contain original message, got %v", err)
	}
}

func TestBdStoreCloseAllReturnsMetadataWriteFailure(t *testing.T) {
	metadataErr := errors.New("metadata write failed")
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd update --json --set-metadata source=wave1 -- bd-abc-123`: {
			err: metadataErr,
		},
		`bd close --force --json -- bd-abc-123`: {
			out: []byte(`[{"id":"bd-abc-123","title":"test","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	closed, err := s.CloseAll([]string{"bd-abc-123"}, map[string]string{"source": "wave1"})
	if err == nil {
		t.Fatal("expected error")
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if !strings.Contains(err.Error(), `setting metadata on "bd-abc-123"`) {
		t.Fatalf("error = %q, want metadata context", err)
	}
	if !errors.Is(err, metadataErr) {
		t.Fatalf("error = %v, want wrapped metadata error", err)
	}
}

func TestBdStoreCloseAllWritesSharedMetadataInSingleBatch(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd update --json --set-metadata source=wave1 -- bd-1 bd-2`: {
			out: []byte(`[]`),
		},
		`bd close --force --json -- bd-1 bd-2`: {
			out: []byte(`[
				{"id":"bd-1","title":"one","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-2","title":"two","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}
			]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	closed, err := s.CloseAll([]string{"bd-1", "bd-2"}, map[string]string{"source": "wave1"})
	if err != nil {
		t.Fatalf("CloseAll: %v", err)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2", closed)
	}
}

func TestBdStoreCloseAllReturnsPartialCountAndErrorOnFallbackFailure(t *testing.T) {
	batchErr := errors.New("batch close failed")
	individualErr := errors.New("single close failed")
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd close --force --json -- bd-1 bd-2`: {
			err: batchErr,
		},
		`bd close --force --json -- bd-1`: {
			out: []byte(`[{"id":"bd-1","title":"one","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
		`bd close --force --json -- bd-2`: {
			err: individualErr,
		},
		`bd show --json -- bd-2`: {
			out: []byte(`[{"id":"bd-2","title":"two","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	closed, err := s.CloseAll([]string{"bd-1", "bd-2"}, nil)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, batchErr) {
		t.Fatalf("error = %v, want wrapped batch error", err)
	}
	if !errors.Is(err, individualErr) {
		t.Fatalf("error = %v, want wrapped individual error", err)
	}
	if !strings.Contains(err.Error(), `closing bead "bd-2"`) {
		t.Fatalf("error = %q, want failing bead context", err)
	}
}

func TestBdStoreCloseAllFallbackSuccessReturnsNil(t *testing.T) {
	batchErr := errors.New("batch close failed")
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd close --force --json -- bd-1 bd-2`: {
			err: batchErr,
		},
		`bd close --force --json -- bd-1`: {
			out: []byte(`[{"id":"bd-1","title":"one","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
		`bd close --force --json -- bd-2`: {
			out: []byte(`[{"id":"bd-2","title":"two","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	closed, err := s.CloseAll([]string{"bd-1", "bd-2"}, nil)
	if err != nil {
		t.Fatalf("CloseAll returned error after successful fallback: %v", err)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2", closed)
	}
}

func TestBdStoreCloseAllFallbackForwardsCloseReason(t *testing.T) {
	const reason = "order-tracking sweep: stale beyond watchdog window"
	batchErr := errors.New("batch close failed")
	var closeCalls [][]string
	closedIDs := map[string]bool{}
	runner := func(_, _ string, args ...string) ([]byte, error) {
		switch args[0] {
		case "update":
			return []byte(`[]`), nil
		case "close":
			call := append([]string(nil), args...)
			closeCalls = append(closeCalls, call)
			key := strings.Join(args, " ")
			switch key {
			case "close --force --json --reason " + reason + " -- bd-1 bd-2":
				return nil, batchErr
			case "close --force --json --reason " + reason + " -- bd-1":
				closedIDs["bd-1"] = true
				return []byte(`[{"id":"bd-1","title":"one","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
			case "close --force --json --reason " + reason + " -- bd-2":
				closedIDs["bd-2"] = true
				return []byte(`[{"id":"bd-2","title":"two","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
			default:
				return nil, fmt.Errorf("unexpected close args: %v", args)
			}
		case "show":
			id := args[len(args)-1]
			status := "open"
			if closedIDs[id] {
				status = "closed"
			}
			return []byte(`[{"id":"` + id + `","title":"open","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: %v", args)
		}
	}

	s := beads.NewBdStore("/city", runner)
	closed, err := s.CloseAll([]string{"bd-1", "bd-2"}, map[string]string{
		"close_reason": reason,
	})
	if err != nil {
		t.Fatalf("CloseAll returned error after reason-aware fallback: %v", err)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2", closed)
	}

	want := [][]string{
		{"close", "--force", "--json", "--reason", reason, "--", "bd-1", "bd-2"},
		{"close", "--force", "--json", "--reason", reason, "--", "bd-1"},
		{"close", "--force", "--json", "--reason", reason, "--", "bd-2"},
	}
	if got := fmt.Sprint(closeCalls); got != fmt.Sprint(want) {
		t.Fatalf("close calls = %v, want %v", closeCalls, want)
	}
}

// captureCloseAllRunner returns a CommandRunner that records the args
// of any `close` invocation into the provided slice and returns canned
// closed-status JSON for every bead in the batch. update calls (from
// SetMetadataBatch) succeed with empty output. Used by the
// CloseAll-close-reason-forwarding tests below to assert the exact
// shape of the bd close argv.
func captureCloseAllRunner(closeArgs *[]string, ids ...string) beads.CommandRunner {
	closedJSON := []byte(`[`)
	for i, id := range ids {
		if i > 0 {
			closedJSON = append(closedJSON, ',')
		}
		closedJSON = append(closedJSON, []byte(`{"id":"`+id+`","title":"t","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`)...)
	}
	closedJSON = append(closedJSON, ']')
	return func(_, _ string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("empty args")
		}
		switch args[0] {
		case "update":
			return []byte(`[]`), nil
		case "close":
			*closeArgs = append([]string{}, args...)
			return closedJSON, nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
}

// TestBdStoreCloseAllForwardsCloseReason verifies that when the metadata
// map passed to CloseAll contains a close_reason value, BdStore forwards
// it as the --reason argument to bd close. This is required for cities
// running with validation.on-close=error, where bd rejects close calls
// without an explicit reason of >=20 characters. Mirrors the per-bead
// BdStore.Close pattern for the batch path: CloseAll uses the shared
// metadata map's close_reason because callers stamp the same metadata
// on every bead in the batch.
func TestBdStoreCloseAllForwardsCloseReason(t *testing.T) {
	const reason = "order-tracking sweep: stale beyond watchdog window"
	var closeArgs []string
	runner := captureCloseAllRunner(&closeArgs, "bd-1", "bd-2")

	s := beads.NewBdStore("/city", runner)
	n, err := s.CloseAll([]string{"bd-1", "bd-2"}, map[string]string{
		"close_reason": reason,
	})
	if err != nil {
		t.Fatalf("CloseAll: %v", err)
	}
	if n != 2 {
		t.Fatalf("closed = %d, want 2", n)
	}

	// Expected argv: close --force --json --reason "<phrase>" -- bd-1 bd-2
	want := []string{"close", "--force", "--json", "--reason", reason, "--", "bd-1", "bd-2"}
	if len(closeArgs) != len(want) {
		t.Fatalf("close args length = %d, want %d\ngot:  %v\nwant: %v", len(closeArgs), len(want), closeArgs, want)
	}
	for i := range want {
		if closeArgs[i] != want[i] {
			t.Errorf("close args[%d] = %q, want %q\nfull args: %v", i, closeArgs[i], want[i], closeArgs)
		}
	}
}

func TestBdStoreCloseAllWithReasonSkipsMetadataWrites(t *testing.T) {
	const reason = "mail archive: bounded advisory cleanup"
	commands := make([]string, 0, 1)
	runner := func(_ string, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		commands = append(commands, cmd)
		if strings.HasPrefix(cmd, "bd update ") {
			t.Fatalf("CloseAllWithReason must not pre-write metadata: %s", cmd)
		}
		if cmd != "bd close --force --json --reason "+reason+" -- bd-1 bd-2" {
			return nil, fmt.Errorf("unexpected command: %s", cmd)
		}
		return []byte(`[
			{"id":"bd-1","title":"one","status":"closed","issue_type":"message","created_at":"2025-01-15T10:30:00Z"},
			{"id":"bd-2","title":"two","status":"closed","issue_type":"message","created_at":"2025-01-15T10:30:00Z"}
		]`), nil
	}

	s := beads.NewBdStore("/city", runner)
	closed, err := s.CloseAllWithReason([]string{"bd-1", "bd-2"}, reason)
	if err != nil {
		t.Fatalf("CloseAllWithReason: %v", err)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2", closed)
	}
	if len(commands) != 1 {
		t.Fatalf("commands = %v, want exactly one close command", commands)
	}
}

// TestBdStoreCloseAllOmitsReasonWhenAbsent verifies that when no
// close_reason is present in the metadata map, CloseAll does not pass
// --reason and lets bd assign its default. Preserves backward
// compatibility for callers that don't pre-stamp a reason.
func TestBdStoreCloseAllOmitsReasonWhenAbsent(t *testing.T) {
	var closeArgs []string
	runner := captureCloseAllRunner(&closeArgs, "bd-1")

	s := beads.NewBdStore("/city", runner)
	if _, err := s.CloseAll([]string{"bd-1"}, map[string]string{
		"source": "wave1",
	}); err != nil {
		t.Fatalf("CloseAll: %v", err)
	}

	for _, arg := range closeArgs {
		if arg == "--reason" {
			t.Errorf("close args contain --reason for metadata without close_reason: %v", closeArgs)
			return
		}
	}
}

// TestBdStoreCloseAllOmitsReasonWhenNilMetadata verifies that when nil
// metadata is passed, CloseAll does not pass --reason. Same shape as
// the absent-key case but exercises the empty-map branch (nil maps
// read as empty in Go).
func TestBdStoreCloseAllOmitsReasonWhenNilMetadata(t *testing.T) {
	var closeArgs []string
	runner := captureCloseAllRunner(&closeArgs, "bd-1")

	s := beads.NewBdStore("/city", runner)
	if _, err := s.CloseAll([]string{"bd-1"}, nil); err != nil {
		t.Fatalf("CloseAll: %v", err)
	}

	for _, arg := range closeArgs {
		if arg == "--reason" {
			t.Errorf("close args contain --reason for nil metadata: %v", closeArgs)
			return
		}
	}
}

// TestBdStoreCloseAllTrimsCloseReason verifies that whitespace
// surrounding metadata.close_reason is stripped before forwarding, so
// leading/trailing newlines or spaces from metadata persistence don't
// pass through to bd's validator.
func TestBdStoreCloseAllTrimsCloseReason(t *testing.T) {
	var closeArgs []string
	runner := captureCloseAllRunner(&closeArgs, "bd-1")

	s := beads.NewBdStore("/city", runner)
	if _, err := s.CloseAll([]string{"bd-1"}, map[string]string{
		"close_reason": "  order-tracking sweep: stale beyond watchdog window  \n",
	}); err != nil {
		t.Fatalf("CloseAll: %v", err)
	}

	const want = "order-tracking sweep: stale beyond watchdog window"
	for i, arg := range closeArgs {
		if arg == "--reason" && i+1 < len(closeArgs) {
			if closeArgs[i+1] != want {
				t.Errorf("forwarded reason = %q, want %q (trimmed)", closeArgs[i+1], want)
			}
			return
		}
	}
	t.Errorf("close args missing --reason: %v", closeArgs)
}

// TestBdStoreCloseAllWhitespaceCloseReason verifies that a
// whitespace-only close_reason is treated as absent — no --reason is
// forwarded. Mirrors the trim-then-empty-check pattern.
func TestBdStoreCloseAllWhitespaceCloseReason(t *testing.T) {
	var closeArgs []string
	runner := captureCloseAllRunner(&closeArgs, "bd-1")

	s := beads.NewBdStore("/city", runner)
	if _, err := s.CloseAll([]string{"bd-1"}, map[string]string{
		"close_reason": "   \n",
	}); err != nil {
		t.Fatalf("CloseAll: %v", err)
	}

	for _, arg := range closeArgs {
		if arg == "--reason" {
			t.Errorf("close args contain --reason for whitespace-only close_reason: %v", closeArgs)
			return
		}
	}
}

func TestBdStoreDoltliteLifecycleMutationsRetryTransientWrites(t *testing.T) {
	tests := []struct {
		name string
		run  func(*beads.BdStore) error
	}{
		{
			name: "CloseWithReason",
			run:  func(s *beads.BdStore) error { return s.CloseWithReason("bd-1", "done") },
		},
		{
			name: "CloseAll",
			run: func(s *beads.BdStore) error {
				_, err := s.CloseAll([]string{"bd-1"}, nil)
				return err
			},
		},
		{
			name: "CloseAllWithReason",
			run: func(s *beads.BdStore) error {
				_, err := s.CloseAllWithReason([]string{"bd-1"}, "done")
				return err
			},
		},
		{
			name: "Reopen",
			run:  func(s *beads.BdStore) error { return s.Reopen("bd-1") },
		},
		{
			name: "Delete",
			run:  func(s *beads.BdStore) error { return s.Delete("bd-1") },
		},
		{
			name: "DepRemove",
			run:  func(s *beads.BdStore) error { return s.DepRemove("bd-1", "bd-2") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := doltliteBdStoreTestDir(t)
			closed := false
			var writes [][]string
			runner := func(_, name string, args ...string) ([]byte, error) {
				if name != "bd" {
					return nil, fmt.Errorf("unexpected command name %q", name)
				}
				unwrapped := stripDoltliteAutoCommitArgs(args)
				switch unwrapped[0] {
				case "show":
					status := "open"
					if closed {
						status = "closed"
					}
					return []byte(`[{"id":"bd-1","title":"one","status":"` + status + `","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
				case "close", "reopen", "delete", "dep":
					writes = append(writes, append([]string(nil), args...))
					if len(writes) == 1 {
						return nil, fmt.Errorf("Error 1213 (40001): serialization failure")
					}
					if unwrapped[0] == "close" {
						closed = true
					}
					return []byte(`[{"id":"bd-1","title":"one","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
				default:
					return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
				}
			}
			s := beads.NewBdStore(dir, runner)
			if err := tt.run(s); err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			if len(writes) != 2 {
				t.Fatalf("write calls = %d, want 2 transient retry attempts: %v", len(writes), writes)
			}
			for i, args := range writes {
				if got := strings.Join(args[:2], " "); got != "--dolt-auto-commit off" {
					t.Fatalf("write[%d] args = %q, want DoltLite auto-commit guard", i, strings.Join(args, " "))
				}
			}
		})
	}
}

func stripDoltliteAutoCommitArgs(args []string) []string {
	if len(args) >= 2 && args[0] == "--dolt-auto-commit" && args[1] == "off" {
		return args[2:]
	}
	return args
}

// --- List ---

func TestBdStoreList(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --include-infra --include-gates --limit 0`: {
			out: []byte(`[{"id":"bd-aaa","title":"first","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},{"id":"bd-bbb","title":"second","status":"closed","issue_type":"bug","created_at":"2025-01-15T10:31:00Z"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("ListOpen() returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-aaa" {
		t.Errorf("got[0].ID = %q, want %q", got[0].ID, "bd-aaa")
	}
	if got[0].Status != "open" {
		t.Errorf("got[0].Status = %q, want %q", got[0].Status, "open")
	}
}

func TestBdStoreListDecodesIsBlockedProjection(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --include-infra --include-gates --limit 0`: {
			out: []byte(`[
				{"id":"bd-blocked","title":"blocked","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","is_blocked":1},
				{"id":"bd-ready","title":"ready","status":"open","issue_type":"task","created_at":"2025-01-15T10:31:00Z","is_blocked":false}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("ListOpen() returned %d beads, want 2", len(got))
	}
	if got[0].IsBlocked == nil || !*got[0].IsBlocked {
		t.Fatalf("got[0].IsBlocked = %v, want true", got[0].IsBlocked)
	}
	if got[1].IsBlocked == nil || *got[1].IsBlocked {
		t.Fatalf("got[1].IsBlocked = %v, want false", got[1].IsBlocked)
	}
}

func TestBdStoreListEmpty(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --include-infra --include-gates --limit 0`: {out: []byte(`[]`)},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("List() returned %d beads, want 0", len(got))
	}
}

func TestBdStoreListEmptyOutputMeansNoBeads(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --include-infra --include-gates --limit 0`: {out: []byte(" \n\t")},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListOpen()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("List() returned %d beads, want 0", len(got))
	}
}

func TestBdStoreListSkipLabelsEmitsFlagWhenOptedIn(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "version" {
			t.Fatal("bd list --skip-labels support must come from explicit store config, not a bd version probe")
		}
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner, beads.WithBdStoreListSkipLabels(true))
	if _, err := s.List(beads.ListQuery{AllowScan: true, SkipLabels: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotCmd, "--skip-labels") {
		t.Fatalf("bd list command = %q, want --skip-labels flag", gotCmd)
	}
}

// TestBdStoreListSkipLabelsOmittedByDefault is the regression test for the
// unconditional --skip-labels emit introduced in 994d544fc: bd 1.0.4 (the
// supported floor) rejects the flag, so the default store must fall back to
// normal label hydration unless the caller opts into bd 1.0.5 semantics.
func TestBdStoreListSkipLabelsOmittedByDefault(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "version" {
			t.Fatal("bd list --skip-labels support must come from explicit store config, not a bd version probe")
		}
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.List(beads.ListQuery{AllowScan: true, SkipLabels: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotCmd, "--skip-labels") {
		t.Fatalf("bd list command = %q, bd 1.0.4 does not support --skip-labels", gotCmd)
	}
}

func TestBdStoreListSkipLabelsOmittedWhenOptedOut(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "version" {
			t.Fatal("bd list --skip-labels support must come from explicit store config, not a bd version probe")
		}
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner, beads.WithBdStoreListSkipLabels(false))
	if _, err := s.List(beads.ListQuery{AllowScan: true, SkipLabels: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotCmd, "--skip-labels") {
		t.Fatalf("bd list command = %q, want --skip-labels omitted when opted out", gotCmd)
	}
}

func TestBdStoreListAcceptsBdListEnvelope(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "version" {
			t.Fatal("bd list --skip-labels support must come from explicit store config, not a bd version probe")
		}
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`{
			"issues": [
				{"id":"bd-envelope","title":"from envelope","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}
			],
			"meta": {"count": 1, "skip_labels": true},
			"schema_version": 1
		}`), nil
	}
	s := beads.NewBdStore("/city", runner, beads.WithBdStoreListSkipLabels(true))
	got, err := s.List(beads.ListQuery{AllowScan: true, SkipLabels: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotCmd, "--skip-labels") {
		t.Fatalf("bd list command = %q, want --skip-labels flag", gotCmd)
	}
	if len(got) != 1 || got[0].ID != "bd-envelope" {
		t.Fatalf("List() = %+v, want bd-envelope from envelope", got)
	}
}

func TestBdStoreListSkipLabelsOmittedForLabelFilter(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.List(beads.ListQuery{Label: "order-tracking", SkipLabels: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotCmd, "--skip-labels") {
		t.Fatalf("bd list command = %q, --skip-labels cannot combine with label filters", gotCmd)
	}
}

func TestBdStoreListError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.ListOpen()
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd list") {
		t.Errorf("error = %q, want to contain 'bd list'", err)
	}
}

func TestBdStoreListReturnsPartialResultsOnCorruptEntries(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --include-infra --include-gates --limit 0`: {
			out: []byte(`[
				{"id":"bd-good","title":"good","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"not-a-time"}
			]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	got, err := s.ListOpen()
	if len(got) != 1 || got[0].ID != "bd-good" {
		t.Fatalf("ListOpen() = %v, want only bd-good", got)
	}
	var partial *beads.PartialResultError
	if !errors.As(err, &partial) {
		t.Fatalf("ListOpen() error = %v, want *beads.PartialResultError so callers can distinguish complete from partial results", err)
	}
	if partial.Op != "bd list" {
		t.Errorf("PartialResultError.Op = %q, want %q", partial.Op, "bd list")
	}
	if partial.Err == nil {
		t.Errorf("PartialResultError.Err is nil; want wrapped parse error")
	}
}

func TestBdStoreListReturnsHardErrorWithoutUsableSurvivors(t *testing.T) {
	tests := []struct {
		name string
		out  []byte
	}{
		{
			name: "malformed top-level json",
			out:  []byte(`{not-json`),
		},
		{
			name: "all entries corrupt",
			out: []byte(`[
				{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"not-a-time"}
			]`),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := fakeRunner(map[string]struct {
				out []byte
				err error
			}{
				`bd list --json --include-infra --include-gates --limit 0`: {out: tc.out},
			})

			s := beads.NewBdStore("/city", runner)
			got, err := s.ListOpen()
			if err == nil {
				t.Fatal("ListOpen() error = nil, want hard parse error")
			}
			if len(got) != 0 {
				t.Fatalf("ListOpen() returned %v, want no usable survivors", got)
			}
			var partial *beads.PartialResultError
			if errors.As(err, &partial) {
				t.Fatalf("ListOpen() error = %v, want hard parse error not *PartialResultError", err)
			}
			if !strings.Contains(err.Error(), "bd list") {
				t.Fatalf("ListOpen() error = %q, want bd list context", err)
			}
		})
	}
}

// TestBdStoreListErrorIncludesRawBdOutput is a regression net for the
// gascity #1726 / #2040 failure mode: when `bd list --json` returns non-JSON
// output, the resulting error must include the raw bd stdout so the failure
// surface is diagnosable rather than the opaque json.Unmarshal message
// (e.g. "invalid character 'N' looking for beginning of value" with no clue
// what 'N' was). Historical example: bd shipped with Gas City v1.0.0
// returned the literal string "None\n" instead of a JSON array.
func TestBdStoreListErrorIncludesRawBdOutput(t *testing.T) {
	tests := []struct {
		name        string
		out         []byte
		wantInError string
	}{
		{
			name:        "literal None (historical #1726 shape)",
			out:         []byte("None\n"),
			wantInError: "None",
		},
		{
			name:        "plain text error accidentally on stdout",
			out:         []byte("error: connection refused\n"),
			wantInError: "connection refused",
		},
		{
			name:        "truncated JSON",
			out:         []byte(`[{"id":"bd-aaa","title":"first"`),
			wantInError: `bd-aaa`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := fakeRunner(map[string]struct {
				out []byte
				err error
			}{
				`bd list --json --include-infra --include-gates --limit 0`: {out: tc.out},
			})

			s := beads.NewBdStore("/city", runner)
			got, err := s.ListOpen()
			if err == nil {
				t.Fatalf("ListOpen() error = nil, want diagnostic parse error")
			}
			if len(got) != 0 {
				t.Fatalf("ListOpen() returned %v, want no usable survivors", got)
			}
			if !strings.Contains(err.Error(), tc.wantInError) {
				t.Errorf("ListOpen() error = %q; want substring %q so callers can see the raw bd output",
					err.Error(), tc.wantInError)
			}
			if !strings.Contains(err.Error(), "bd list") {
				t.Errorf("ListOpen() error = %q; want 'bd list' context prefix", err.Error())
			}
		})
	}
}

func TestBdStoreReadyReturnsPartialResultErrorOnCorruptEntries(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[
				{"id":"bd-good","title":"good","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"not-a-time"}
			]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if len(got) != 1 || got[0].ID != "bd-good" {
		t.Fatalf("Ready() = %v, want only bd-good", got)
	}
	var partial *beads.PartialResultError
	if !errors.As(err, &partial) {
		t.Fatalf("Ready() error = %v, want *beads.PartialResultError", err)
	}
	if partial.Op != "bd ready" {
		t.Errorf("PartialResultError.Op = %q, want %q", partial.Op, "bd ready")
	}
}

func TestBdStoreReadyReturnsHardErrorWithoutUsableSurvivors(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[
				{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"not-a-time"}
			]`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err == nil {
		t.Fatal("Ready() error = nil, want hard parse error")
	}
	if len(got) != 0 {
		t.Fatalf("Ready() returned %v, want no usable survivors", got)
	}
	var partial *beads.PartialResultError
	if errors.As(err, &partial) {
		t.Fatalf("Ready() error = %v, want hard parse error not *PartialResultError", err)
	}
	if !strings.Contains(err.Error(), "bd ready") {
		t.Fatalf("Ready() error = %q, want bd ready context", err)
	}
}

func TestBdStoreListIncludesInfra(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.ListOpen(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "--include-infra") {
		t.Fatalf("args = %q, want --include-infra", strings.Join(gotArgs, " "))
	}
}

func TestBdStoreListRetriesOnInvalidConnection(t *testing.T) {
	calls := 0
	goodJSON := []byte(`[{"id":"bd-x","title":"t","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`)
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("begin read tx: invalid connection")
		}
		return goodJSON, nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListOpen()
	if err != nil {
		t.Fatalf("ListOpen() error = %v, want nil after retry recovered", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListOpen() returned %d beads, want 1", len(got))
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (1 transient + 1 success)", calls)
	}
}

func TestBdStoreListRetryBoundedReturnsErrorAfterExhaustion(t *testing.T) {
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		return nil, fmt.Errorf("begin read tx: invalid connection")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.ListOpen()
	if err == nil {
		t.Fatal("ListOpen() error = nil, want error after retries exhausted")
	}
	if calls < 2 {
		t.Fatalf("calls = %d, want >= 2 (retry must be attempted)", calls)
	}
}

// --- Ready ---

func TestBdStoreReady(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[{"id":"bd-aaa","title":"ready one","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready() returned %d beads, want 1", len(got))
	}
	if got[0].Title != "ready one" {
		t.Errorf("got[0].Title = %q, want %q", got[0].Title, "ready one")
	}
}

func TestBdStoreReadyWithAssigneeAndLimit(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --assignee worker-1 --limit 0`: {
			out: []byte(`[
				{"id":"bd-worker","title":"ready one","status":"open","issue_type":"task","assignee":"worker-1","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-other","title":"wrong assignee","status":"open","issue_type":"task","assignee":"worker-2","created_at":"2025-01-15T10:31:00Z"}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready(beads.ReadyQuery{Assignee: "worker-1", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready(assignee) returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-worker" {
		t.Fatalf("Ready(assignee)[0].ID = %q, want bd-worker", got[0].ID)
	}
}

func TestBdStoreReadyWithTierBothAssigneeAppliesLimitAfterClientFilter(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --include-ephemeral --assignee worker-1 --limit 0`: {
			out: []byte(`[
				{"id":"bd-session","title":"session marker","status":"open","issue_type":"task","assignee":"worker-1","created_at":"2025-01-15T10:29:00Z","labels":["gc:session"]},
				{"id":"bd-worker","title":"ready one","status":"open","issue_type":"task","assignee":"worker-1","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-wisp","title":"ready wisp","status":"open","issue_type":"task","assignee":"worker-1","created_at":"2025-01-15T10:31:00Z","ephemeral":true}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready(beads.ReadyQuery{Assignee: "worker-1", Limit: 2, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("Ready(TierBoth, assignee) returned %d beads, want 2", len(got))
	}
	if got[1].ID != "bd-wisp" {
		t.Fatalf("Ready(TierBoth, assignee)[1].ID = %q, want bd-wisp", got[1].ID)
	}
}

func TestBdStoreReadyWispsAppliesLimitAfterTierFilter(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`[
			{"id":"bd-issue","title":"normal ready work","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
			{"id":"bd-wisp","title":"ready wisp","status":"open","issue_type":"task","created_at":"2025-01-15T10:31:00Z","ephemeral":true},
			{"id":"bd-wisp-2","title":"second ready wisp","status":"open","issue_type":"task","created_at":"2025-01-15T10:32:00Z","ephemeral":true}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready(beads.ReadyQuery{TierMode: beads.TierWisps, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotCmd, "--include-ephemeral") {
		t.Fatalf("bd ready command = %q, want --include-ephemeral", gotCmd)
	}
	if strings.Contains(gotCmd, "--limit 1") {
		t.Fatalf("bd ready command = %q, must not pre-limit before wisp filtering", gotCmd)
	}
	if !strings.Contains(gotCmd, "--limit 0") {
		t.Fatalf("bd ready command = %q, want unbounded pre-filter read", gotCmd)
	}
	if len(got) != 1 || got[0].ID != "bd-wisp" {
		t.Fatalf("Ready(TierWisps, Limit:1) = %+v, want first wisp after tier filtering", got)
	}
}

func TestBdStoreReadyDoesNotSpecialCaseSyntheticMetadata(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[
				{"id":"bd-synthetic","title":"synthetic unit","status":"open","issue_type":"task","created_at":"2025-01-15T10:29:00Z","metadata":{"gc.synthetic":"true"}},
				{"id":"bd-task","title":"ready one","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-extra","title":"ready two","status":"open","issue_type":"task","created_at":"2025-01-15T10:31:00Z"}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready(beads.ReadyQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready(limit) returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-synthetic" {
		t.Fatalf("Ready(limit)[0].ID = %q, want bd-synthetic", got[0].ID)
	}
}

func TestBdStoreReadyFiltersExcludedLabelsBeforeLimit(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[
				{"id":"bd-order","title":"order bookkeeping","status":"open","issue_type":"task","labels":["order-tracking"],"created_at":"2025-01-15T10:29:00Z"},
				{"id":"bd-task","title":"ready one","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-extra","title":"ready two","status":"open","issue_type":"task","created_at":"2025-01-15T10:31:00Z"}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready(beads.ReadyQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready(limit) returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-task" {
		t.Fatalf("Ready(limit)[0].ID = %q, want bd-task after excluded label filtering", got[0].ID)
	}
}

func TestBdStoreReadyFiltersInfraTypes(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[
				{"id":"bd-task","title":"ready one","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-session","title":"infra session","status":"open","issue_type":"session","created_at":"2025-01-15T10:31:00Z"},
				{"id":"bd-convoy","title":"sling convoy","status":"open","issue_type":"convoy","created_at":"2025-01-15T10:32:00Z"}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready() returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-task" {
		t.Fatalf("Ready()[0].ID = %q, want %q", got[0].ID, "bd-task")
	}
}

func TestBdStoreReadyFiltersFutureDeferredRows(t *testing.T) {
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`[
				{"id":"bd-task","title":"ready one","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},
				{"id":"bd-deferred","title":"not yet","status":"open","issue_type":"task","created_at":"2025-01-15T10:31:00Z","defer_until":"` + future + `"}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready() returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-task" {
		t.Fatalf("Ready()[0].ID = %q, want bd-task", got[0].ID)
	}
}

// bdStoreWorkOutcomeReadyRunner builds a runner for the witnessed
// inline-dependency path: "bd ready" answers with a dependent whose
// dependency_count matches its inline blocking edges (which is what latches
// the inline-projection witness), and the blocker lookup that follows answers
// with the blocker row carrying blockerMetadata via a targeted "bd show"
// call. Every "bd show" arg vector is recorded so a test can pin that the
// lookup is a targeted show of the blocker's own ID, not an unbounded
// "bd list --status=closed --all" scan of the whole ledger — bd list has no
// --id flag, so an IDs-filtered List degrades into exactly that scan
// (ga-ntr7gn).
func bdStoreWorkOutcomeReadyRunner(blockerMetadata string) (beads.CommandRunner, *[]string) {
	showArgs := &[]string{}
	readyRows := []byte(`[
		{"id":"bd-dependent","title":"dependent","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z",
		 "dependency_count":1,
		 "dependencies":[{"issue_id":"bd-dependent","depends_on_id":"bd-blocker","type":"blocks"}]}
	]`)
	blockerRows := []byte(`[
		{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z"` +
		blockerMetadata + `}
	]`)
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", name)
		}
		switch args[0] {
		case "ready":
			return readyRows, nil
		case "show":
			*showArgs = append(*showArgs, strings.Join(args, " "))
			return blockerRows, nil
		case "query":
			// The wisp-tier fallback for a blocker bd show did not resolve;
			// the blocker is not ephemeral, so it has nothing to add.
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	return runner, showArgs
}

// TestBdStoreReadyExcludesDependentWhenBlockerClosedAsWorkOutcomeBlocked pins
// the veto on the path it actually runs on: bd offers a candidate because its
// blocking dependency IS closed (bd's own check is satisfied), and gc removes
// it because that close recorded gc.work_outcome=blocked. This only reaches
// the veto when the inline dependency projection is witnessed, which is why
// the ready row carries a dependency_count matching its inline edges.
func TestBdStoreReadyExcludesDependentWhenBlockerClosedAsWorkOutcomeBlocked(t *testing.T) {
	runner, showArgs := bdStoreWorkOutcomeReadyRunner(`,"metadata":{"gc.work_outcome":"blocked"}`)
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: a blocker closed with gc.work_outcome=blocked must not satisfy the dependent's blocking dependency", got)
	}
	if len(*showArgs) == 0 {
		t.Fatal("Ready() never issued the blocker lookup: the work-outcome veto cannot fire without it")
	}
	// The lookup must be a targeted "bd show bd-blocker", not an unbounded
	// "bd list --status=closed --all" scan of the whole ledger: bd list has
	// no --id flag, so an IDs-filtered List degrades into a full scan of
	// every closed bead (ga-ntr7gn). A regression back to bd list would
	// reintroduce that scan.
	for _, args := range *showArgs {
		if !strings.Contains(args, "bd-blocker") {
			t.Fatalf("blocker lookup %q does not target bd-blocker", args)
		}
		if strings.Contains(args, "--status") || strings.Contains(args, "--all") {
			t.Fatalf("blocker lookup %q looks like an unbounded bd list scan, not a targeted bd show", args)
		}
	}
}

// TestBdStoreReadyNeverLooksUpAnExternalLiteralBlocker: a ready row whose
// blocks edges include a typed dependency literal ("discovered-from:<id>",
// written by bd before v1.4) next to a real blocker. bd files the literal as
// external to the row (its prefix is "discovered-", not "bd-") and never
// blocks on it, so the work-outcome lookup reads the real blocker only. A
// store that refuses an id holding a ':' (as a remote transport does) would
// otherwise fail the lookup, and with it every Ready, on every read, since the
// edge never goes away by itself.
func TestBdStoreReadyNeverLooksUpAnExternalLiteralBlocker(t *testing.T) {
	var looked []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		looked = append(looked, call)
		if len(args) > 0 && args[0] != "ready" && strings.Contains(call, ":") {
			return nil, errors.New("404 ROUTE_NOT_FOUND")
		}
		switch {
		case len(args) > 0 && args[0] == "ready":
			return []byte(`[
				{"id":"bd-dependent","title":"dependent","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z",
				 "dependency_count":2,
				 "dependencies":[
					{"issue_id":"bd-dependent","depends_on_id":"bd-blocker","type":"blocks"},
					{"issue_id":"bd-dependent","depends_on_id":"discovered-from:bd-origin","type":"blocks"}]}
			]`), nil
		case len(args) > 0 && args[0] == "show":
			return []byte(`[{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z"}]`), nil
		case len(args) > 0 && args[0] == "query":
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", call)
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatalf("Ready() = %v; a blocker bd files as external must not fail the lookup", err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]", got)
	}
	sawBlocker := false
	for _, call := range looked {
		if strings.HasPrefix(call, "bd ready") {
			continue
		}
		if strings.Contains(call, "discovered-from") {
			t.Errorf("Ready() looked up %q: a typed literal bd files as external is never read", call)
		}
		sawBlocker = sawBlocker || strings.Contains(call, "bd-blocker")
	}
	if !sawBlocker {
		t.Errorf("Ready() ran %q, never reading the real blocker bd-blocker", looked)
	}
}

// TestBdStoreReadyVetoesOnASamePrefixBlockerHoldingAColon: bd accepts a bead
// id holding a ':' (`bd create --id bd-a:b`), and a blocks edge to one with
// its dependent's prefix is an issues-table edge bd judged closed. Closed with
// gc.work_outcome=blocked, it releases nothing, so the dependent is vetoed as
// for any other blocker: only a ':'-holding target bd files as external to
// its dependent goes unread.
func TestBdStoreReadyVetoesOnASamePrefixBlockerHoldingAColon(t *testing.T) {
	var shown []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", name)
		}
		switch args[0] {
		case "ready":
			return []byte(`[
				{"id":"bd-dependent","title":"dependent","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z",
				 "dependency_count":1,
				 "dependencies":[{"issue_id":"bd-dependent","depends_on_id":"bd-a:b","type":"blocks"}]}
			]`), nil
		case "show":
			shown = append(shown, strings.Join(args, " "))
			return []byte(`[{"id":"bd-a:b","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`), nil
		case "query":
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: blocker bd-a:b closed with gc.work_outcome=blocked holds its same-prefix dependent", got)
	}
	if len(shown) != 1 || !strings.Contains(shown[0], "bd-a:b") {
		t.Fatalf("blocker lookups = %q, want one bd show of bd-a:b", shown)
	}
}

// TestBdStoreReadyKeepsDependentWhenBlockerClosedWithNoWorkOutcome is the
// paired negative: the same shape, but the blocker closed carrying no
// gc.work_outcome at all (the legacy/pre-ADR-0009 case). That must still
// satisfy the dependency — the veto is narrow, not a re-block of every closed
// blocker the lookup now returns.
func TestBdStoreReadyKeepsDependentWhenBlockerClosedWithNoWorkOutcome(t *testing.T) {
	runner, _ := bdStoreWorkOutcomeReadyRunner("")
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]: a blocker closed with no gc.work_outcome must still satisfy the dependency", got)
	}
}

// TestBdStoreReadyKeepsDependentWhenBlockerStepPassedDespiteWorkOutcomeBlocked
// is the shape that stalled real builds: a graph.v2 step closed with the
// control-plane result gc.outcome=pass, which dispatch advances on, while its
// worker recorded gc.work_outcome=blocked (a plan review that found required
// changes). Vetoing the dependent here leaves the workflow waiting on work the
// controller never counts as demand.
func TestBdStoreReadyKeepsDependentWhenBlockerStepPassedDespiteWorkOutcomeBlocked(t *testing.T) {
	runner, _ := bdStoreWorkOutcomeReadyRunner(`,"metadata":{"gc.step_ref":"review","gc.outcome":"pass","gc.work_outcome":"blocked"}`)
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]: a blocker whose step passed must satisfy the dependency whatever its gc.work_outcome", got)
	}
}

// TestBdStoreReadyExcludesDependentWhenWorkBeadPassedWithWorkOutcomeBlocked
// pins the default worker path: core mol-do-work stamps gc.outcome=pass on the
// work bead itself (no gc.step_ref) even when the work is blocked, so the pass
// must not release the blocked work's dependents.
func TestBdStoreReadyExcludesDependentWhenWorkBeadPassedWithWorkOutcomeBlocked(t *testing.T) {
	runner, _ := bdStoreWorkOutcomeReadyRunner(`,"metadata":{"gc.outcome":"pass","gc.work_outcome":"blocked"}`)
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: a non-step work bead closed with gc.outcome=pass and gc.work_outcome=blocked must not satisfy its dependent", got)
	}
}

// TestBdStoreReadyChecksEphemeralBlockerWorkOutcome pins the wisp-tier
// reach: bd show only queries the issues table (bdstore.go's Get has the
// same gap), so a blocking dependency on an ephemeral/wisp-tier bead must
// still be found via the per-ID both-tier exact-ID "bd query id=..."
// confirmation, and the work-outcome veto must still fire against what it
// finds.
func TestBdStoreReadyChecksEphemeralBlockerWorkOutcome(t *testing.T) {
	readyRows := []byte(`[
		{"id":"bd-dependent","title":"dependent","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z",
		 "dependency_count":1,
		 "dependencies":[{"issue_id":"bd-dependent","depends_on_id":"bd-wisp-blocker","type":"blocks"}]}
	]`)
	wispRow := []byte(`[
		{"id":"bd-wisp-blocker","title":"wisp blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}
	]`)
	var queryArgs []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", name)
		}
		switch args[0] {
		case "ready":
			return readyRows, nil
		case "show":
			// bd show cannot see wisp-tier beads: nothing matches, the same
			// "no issues found" envelope a real bd show emits for an
			// all-missing batch.
			return []byte(`{"error":"no issues found matching the provided IDs","schema_version":1}`),
				fmt.Errorf(`exit status 1: no issue found matching "bd-wisp-blocker"`)
		case "query":
			queryArgs = append(queryArgs, strings.Join(args, " "))
			return wispRow, nil
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: an ephemeral blocker closed with gc.work_outcome=blocked must not satisfy the dependent's blocking dependency", got)
	}
	if len(queryArgs) == 0 {
		t.Fatal("Ready() never fell back to the wisp-tier query for a blocker bd show could not see")
	}
}

// blockerLookupCalls records the arg vectors blockerLookupRunner received for
// the two bd commands a Ready() blocker lookup issues after "bd ready".
type blockerLookupCalls struct {
	show  [][]string
	query [][]string
}

// blockerLookupRunner stands in for bd across one Ready() call: "bd ready"
// returns readyRows, and the blocker lookup that follows is answered by show
// (the batched "bd show") and query (the per-ID both-tier exact-ID "bd query"
// confirming an ID bd show did not return). Every arg vector is recorded.
func blockerLookupRunner(readyRows []byte, show, query func(args []string) ([]byte, error)) (beads.CommandRunner, *blockerLookupCalls) {
	calls := &blockerLookupCalls{}
	runner := func(_, name string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("unexpected command: %s", name)
		}
		switch args[0] {
		case "ready":
			return readyRows, nil
		case "show":
			calls.show = append(calls.show, append([]string(nil), args...))
			return show(args)
		case "query":
			calls.query = append(calls.query, append([]string(nil), args...))
			return query(args)
		}
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	return runner, calls
}

// blockedReadyRows renders "bd ready" rows for dependents that each carry one
// inline blocking edge, with a dependency_count matching it so the
// inline-projection witness latches and the work-outcome veto path runs.
// pairs is dependentID, blockerID, dependentID, blockerID, ...
func blockedReadyRows(t *testing.T, pairs ...string) []byte {
	t.Helper()
	if len(pairs)%2 != 0 {
		t.Fatalf("blockedReadyRows needs dependent/blocker pairs, got %d values", len(pairs))
	}
	rows := make([]string, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		rows = append(rows, fmt.Sprintf(`{"id":%q,"title":%q,"status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","dependency_count":1,"dependencies":[{"issue_id":%q,"depends_on_id":%q,"type":"blocks"}]}`,
			pairs[i], pairs[i], pairs[i], pairs[i+1]))
	}
	return []byte("[" + strings.Join(rows, ",") + "]")
}

// blockerShowMiss is bd show answering that none of the requested IDs exist in
// the issues table: the same "no issues found" envelope a real all-missing
// batch emits, with the error text of the one-ID case for bd-blocker.
func blockerShowMiss([]string) ([]byte, error) {
	return []byte(`{"error":"no issues found matching the provided IDs","schema_version":1}`),
		errors.New(`exit status 1: no issue found matching "bd-blocker"`)
}

// blockerWispAbsent is the wisp tier answering that no ephemeral bead matches:
// the empty result bd query returns for a miss.
func blockerWispAbsent([]string) ([]byte, error) { return []byte(`[]`), nil }

// Infrastructure failures whose text happens to say "not found" (a missing bd
// binary, Dolt's "database not found" mid-restart) say nothing about whether a
// blocker exists. Reading one as "none of these blockers exist" fails the
// work-outcome veto open: Ready() would serve a dependent whose blocker closed
// with gc.work_outcome=blocked. The lookup must fail loudly instead, as an
// error with no "not found" text at all already does (the last row). The wisp
// tier answers cleanly here so that only the bd show classification can fail
// the read: a failing wisp lookup would otherwise mask it, and the fallback
// must not run at all once bd show itself has failed.
func TestBdStoreReadyFailsLoudWhenBlockerLookupHitsInfraNotFound(t *testing.T) {
	for _, msg := range []string{
		`exec: "bd": executable file not found in $PATH`,
		"exit status 1: Error: database not found: beads",
		"exit status 1: Error 1146: table not found: wisps",
		"exit status 1: beads workspace not found: /city/.beads",
		"sh: 1: bd: command not found",
		"exit status 1: Error: connection refused",
	} {
		t.Run(msg, func(t *testing.T) {
			infra := func([]string) ([]byte, error) { return nil, errors.New(msg) }
			runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), infra, blockerWispAbsent)
			got, err := beads.NewBdStore("/city", runner).Ready()
			if err == nil {
				t.Fatalf("Ready() = %+v, nil error: a blocker lookup that failed on infrastructure was served as \"no blockers\"", got)
			}
			if len(calls.query) != 0 {
				t.Errorf("wisp-tier fallback ran after bd show failed on infrastructure: %v", calls.query)
			}
		})
	}
}

// The exact-ID confirming query is the "this blocker is absent" verdict (Get
// applies the same rule): when it fails for any reason other than a
// bead-level miss, absence is unproven, so Ready() must fail rather than serve
// a dependent whose blocker it could not read. The error names the blocker so
// the operator can tell which lookup failed.
func TestBdStoreReadyFailsLoudWhenWispFallbackFails(t *testing.T) {
	for _, tc := range []struct{ name, msg string }{
		{"query failure", "exit status 1: Error: wisps query failed: storage unavailable"},
		{"infra not found", "exit status 1: Error: database not found: beads"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fail := func([]string) ([]byte, error) { return nil, errors.New(tc.msg) }
			runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowMiss, fail)
			got, err := beads.NewBdStore("/city", runner).Ready()
			if err == nil {
				t.Fatalf("Ready() = %+v, nil error: the wisp-tier blocker lookup failed and was swallowed", got)
			}
			if len(calls.query) == 0 {
				t.Fatal("the wisp-tier fallback never ran, so this case does not exercise it")
			}
			if !strings.Contains(err.Error(), "bd-blocker") {
				t.Errorf("Ready() error = %q, want it to name the blocker whose lookup failed", err)
			}
		})
	}
}

// Control for the test above: a wisp tier that simply has no such bead is the
// ordinary way a blocker turns out to be absent everywhere, and it must keep
// the degrade filterReadyByWorkOutcome documents (no evidence of blocking, so
// the dependent is served) instead of turning every unresolvable blocker into
// a failed read.
func TestBdStoreReadyServesDependentWhenBlockerIsAbsentFromBothTiers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query func([]string) ([]byte, error)
	}{
		{"empty wisp result", blockerWispAbsent},
		{"bead-level miss", func([]string) ([]byte, error) {
			return nil, errors.New(`exit status 1: no issue found matching "bd-blocker"`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowMiss, tc.query)
			got, err := beads.NewBdStore("/city", runner).Ready()
			if err != nil {
				t.Fatalf("Ready() error = %v, want nil: a blocker absent from both tiers is the intended no-evidence degrade", err)
			}
			if len(got) != 1 || got[0].ID != "bd-dependent" {
				t.Fatalf("Ready() = %+v, want [bd-dependent]", got)
			}
			// Both exact-ID legs run: the unqualified query, then the
			// ephemeral=true-qualified wisp-tier query.
			if len(calls.query) != 2 {
				t.Fatalf("exact-ID confirmation ran %d queries, want 2 (unqualified, then wisp tier): %v", len(calls.query), calls.query)
			}
		})
	}
}

// ephemeralOnlyBlockerQuery answers only the wisp-tier exact-ID clause for
// bd-blocker with wisp; the unqualified id="bd-blocker" query finds nothing,
// as it would if bd's unqualified query covered the issues table alone.
func ephemeralOnlyBlockerQuery(wisp func() ([]byte, error)) func([]string) ([]byte, error) {
	return func(args []string) ([]byte, error) {
		switch {
		case slices.Contains(args, `ephemeral=true AND id="bd-blocker"`):
			return wisp()
		case slices.Contains(args, `id="bd-blocker"`):
			return []byte(`[]`), nil
		}
		return nil, fmt.Errorf("unexpected query: %v", args)
	}
}

// The unqualified exact-ID query is not relied on to reach the wisp tier: a
// wisp-tier blocker it does not return is confirmed with the explicit
// ephemeral=true AND id=… clause Get uses, and a closed
// gc.work_outcome=blocked row found there vetoes the dependent.
func TestBdStoreReadyFindsWispBlockerOnlyViaEphemeralQualifiedQuery(t *testing.T) {
	wispRow := []byte(`[{"id":"bd-blocker","title":"wisp blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`)
	query := ephemeralOnlyBlockerQuery(func() ([]byte, error) { return wispRow, nil })
	runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowMiss, query)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: a wisp-tier blocker closed gc.work_outcome=blocked, found only by the ephemeral-qualified query, must veto its dependent", got)
	}
	if len(calls.query) != 2 {
		t.Fatalf("bd query ran %d times, want 2 (unqualified, then wisp tier): %v", len(calls.query), calls.query)
	}
}

// The same wisp-tier confirmation, but the ephemeral-qualified query fails:
// the blocker is unproven, so Ready() must fail, naming it, rather than serve
// the dependent.
func TestBdStoreReadyFailsWhenEphemeralQualifiedBlockerQueryFails(t *testing.T) {
	query := ephemeralOnlyBlockerQuery(func() ([]byte, error) {
		return nil, errors.New("exit status 1: Error: connection refused")
	})
	runner, _ := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowMiss, query)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err == nil {
		t.Fatalf("Ready() = %+v, nil error: a blocker whose wisp-tier confirmation failed was served as absent", got)
	}
	if !strings.Contains(err.Error(), "bd-blocker") {
		t.Errorf("Ready() error = %q, want it to name the blocker whose lookup failed", err)
	}
}

// bd show exits 0 for a batch in which at least one ID resolves and simply
// leaves the others out, so a lookup that mixes an issues-table blocker with a
// wisp-tier one must resolve each from its own tier: the issues-table blocker
// satisfies its dependent, the wisp-tier blocker closed gc.work_outcome=blocked
// vetoes its own, and only the ID bd show left out is queried as a wisp.
func TestBdStoreReadyResolvesMixedBlockerBatchAcrossBothTiers(t *testing.T) {
	issueRow := []byte(`[{"id":"bd-issue-blocker","title":"issue blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z"}]`)
	wispRow := []byte(`[{"id":"bd-wisp-blocker","title":"wisp blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`)
	show := func([]string) ([]byte, error) { return issueRow, nil }
	query := func(args []string) ([]byte, error) {
		if !slices.Contains(args, `id="bd-wisp-blocker"`) {
			return nil, fmt.Errorf("unexpected wisp query for an ID bd show resolved: %v", args)
		}
		return wispRow, nil
	}
	runner, calls := blockerLookupRunner(
		blockedReadyRows(t, "bd-dep-issue", "bd-issue-blocker", "bd-dep-wisp", "bd-wisp-blocker"), show, query)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-dep-issue" {
		t.Fatalf("Ready() = %+v, want only [bd-dep-issue]: the wisp-tier blocker closed gc.work_outcome=blocked must veto bd-dep-wisp while the issues-table blocker satisfies bd-dep-issue", got)
	}
	if len(calls.show) != 1 {
		t.Fatalf("bd show ran %d times, want one batched lookup: %v", len(calls.show), calls.show)
	}
	if len(calls.query) != 1 {
		t.Fatalf("wisp-tier fallback ran %d times, want once for the ID bd show left out: %v", len(calls.query), calls.query)
	}
}

// The step-pass rule (beads.ReadinessWorkOutcome) holds for a blocker found in
// the wisp tier exactly as for one bd show returns: a graph.v2 step that closed
// with gc.outcome=pass advanced the workflow whatever gc.work_outcome its worker
// recorded, so its dependent stays ready. Reading the raw gc.work_outcome on the
// wisp tier alone would veto a dependent that the same step releases when it
// lives in the issues table.
func TestBdStoreReadyKeepsDependentWhenEphemeralBlockerStepPassedDespiteWorkOutcomeBlocked(t *testing.T) {
	wispRow := []byte(`[{"id":"bd-blocker","title":"wisp blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.step_ref":"review","gc.outcome":"pass","gc.work_outcome":"blocked"}}]`)
	query := func([]string) ([]byte, error) { return wispRow, nil }
	runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowMiss, query)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-dependent" {
		t.Fatalf("Ready() = %+v, want [bd-dependent]: a wisp-tier blocker whose step passed must satisfy the dependency whatever its gc.work_outcome", got)
	}
	if len(calls.query) != 1 {
		t.Fatalf("wisp-tier fallback ran %d times, want once: %v", len(calls.query), calls.query)
	}
}

// Blocker IDs come from dependency rows that agents can write, and reach bd as
// positional arguments. One that begins with "-" would be parsed as a flag and
// fail the whole lookup (and with it every gc ready whose candidates include
// it), so the IDs must follow a "--" terminator.
func TestBdStoreReadyPassesBlockerIDsToBdShowAfterDoubleDash(t *testing.T) {
	runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "-bd-dash-blocker"), blockerShowMiss, blockerWispAbsent)
	if _, err := beads.NewBdStore("/city", runner).Ready(); err != nil {
		t.Fatal(err)
	}
	want := []string{"show", "--json", "--", "-bd-dash-blocker"}
	if len(calls.show) != 1 || !reflect.DeepEqual(calls.show[0], want) {
		t.Fatalf("bd show arg vectors = %v, want exactly one: %v", calls.show, want)
	}
}

// A bd show that exits 0 but whose output cannot be decoded gives no evidence
// about the blockers it was asked for. That must fail the read with the
// lookup's own context, not read as "no blockers": a corrupt row is exactly
// where a closed gc.work_outcome=blocked record could be hiding.
func TestBdStoreReadyFailsLoudWhenBlockerShowOutputIsUnparseable(t *testing.T) {
	for _, tc := range []struct{ name, out string }{
		{"not json", "None"},
		{"corrupt row", `[{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"not-a-time"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			show := func([]string) ([]byte, error) { return []byte(tc.out), nil }
			runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), show, blockerWispAbsent)
			got, err := beads.NewBdStore("/city", runner).Ready()
			if err == nil {
				t.Fatalf("Ready() = %+v, nil error: undecodable bd show output was served as \"no blockers\"", got)
			}
			if !strings.Contains(err.Error(), "bd show (blockers)") {
				t.Errorf("Ready() error = %q, want the %q context", err, "bd show (blockers)")
			}
			if len(calls.query) != 0 {
				t.Errorf("wisp-tier fallback ran after an undecodable bd show: %v", calls.query)
			}
		})
	}
}

// dottedWispBlockerRow is a closed molecule step in the wisp tier: a dotted
// child ID, closed with gc.work_outcome=blocked.
const dottedWispBlockerRow = `[{"id":"bd-abc.1","title":"step","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`

// dottedWispQuery answers the exact-ID query for bd-abc.1 only when
// it carries the ID as a quoted literal, the only form bd's query lexer reads
// a dotted ID in.
func dottedWispQuery(args []string) ([]byte, error) {
	if slices.Contains(args, `id="bd-abc.1"`) {
		return []byte(dottedWispBlockerRow), nil
	}
	return nil, fmt.Errorf("unexpected wisp query: %v", args)
}

// Molecule steps live in the wisp tier under dotted child IDs ("bd-abc.1").
// bd show cannot see them, so the wisp-tier fallback must reach them with a
// quoted exact clause; skipping them reads the blocker as absent and serves a
// dependent whose blocker closed gc.work_outcome=blocked.
func TestBdStoreReadyChecksDottedEphemeralBlockerWorkOutcome(t *testing.T) {
	runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-abc.1"), blockerShowMiss, dottedWispQuery)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: a dotted wisp-tier blocker closed with gc.work_outcome=blocked must veto its dependent", got)
	}
	if len(calls.query) != 1 {
		t.Fatalf("wisp-tier fallback ran %d times, want once: %v", len(calls.query), calls.query)
	}
}

// A mixed batch of an issues-table blocker and a dotted wisp-tier blocker
// resolves each from its own tier: only the dotted ID bd show left out is
// queried, and only its dependent is vetoed.
func TestBdStoreReadyResolvesMixedBatchWithDottedWispBlocker(t *testing.T) {
	issueRow := []byte(`[{"id":"bd-issue-blocker","title":"issue blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z"}]`)
	show := func([]string) ([]byte, error) { return issueRow, nil }
	runner, calls := blockerLookupRunner(
		blockedReadyRows(t, "bd-dep-issue", "bd-issue-blocker", "bd-dep-step", "bd-abc.1"), show, dottedWispQuery)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-dep-issue" {
		t.Fatalf("Ready() = %+v, want only [bd-dep-issue]: the dotted wisp-tier blocker closed gc.work_outcome=blocked must veto bd-dep-step", got)
	}
	if len(calls.show) != 1 {
		t.Fatalf("bd show ran %d times, want one batched lookup: %v", len(calls.show), calls.show)
	}
	if len(calls.query) != 1 {
		t.Fatalf("wisp-tier fallback ran %d times, want once for the ID bd show left out: %v", len(calls.query), calls.query)
	}
}

// blockerShowHTTPRefusal is bd show against a remote bd serve
// (BEADS_SERVER_URL): stderr never says "not found", and stdout carries only
// bd's not-found envelope, which cannot tell a missing blocker from a failed
// lookup.
func blockerShowHTTPRefusal([]string) ([]byte, error) {
	return []byte(`{"error": "no issues found matching the provided IDs", "schema_version": 1}`),
		errors.New("exit status 1: bd show is not supported against HTTP workspace http://100.64.0.1:7491: part of this command is not served over HTTP; run it in a local workspace")
}

// A bd show that fails with only the not-found envelope has not proven the
// issues table lacks the blocker, so each blocker is confirmed with the
// both-tier exact-ID query; a closed gc.work_outcome=blocked row it returns
// vetoes the dependent, and the lookup does not fail.
func TestBdStoreReadyConfirmsBlockerWhenBdShowReturnsOnlyNotFoundEnvelope(t *testing.T) {
	blockerRow := []byte(`[{"id":"bd-blocker","title":"blocker","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`)
	query := func(args []string) ([]byte, error) {
		if slices.Contains(args, `id="bd-blocker"`) {
			return blockerRow, nil
		}
		return nil, fmt.Errorf("unexpected query: %v", args)
	}
	runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowHTTPRefusal, query)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatalf("Ready() error = %v, want nil: the both-tier query confirmed the blocker", err)
	}
	if len(got) != 0 {
		t.Fatalf("Ready() = %+v, want empty: the confirmed blocker closed gc.work_outcome=blocked must veto its dependent", got)
	}
	if len(calls.query) != 1 {
		t.Fatalf("bd query ran %d times, want once (the confirmation found the blocker, so no wisp leg): %v", len(calls.query), calls.query)
	}
}

// The same envelope-only bd show, but the confirming query fails: the blocker
// is unproven either way, so Ready() must fail rather than serve the
// dependent.
func TestBdStoreReadyFailsWhenEnvelopeOnlyBlockerConfirmationFails(t *testing.T) {
	fail := func([]string) ([]byte, error) {
		return nil, errors.New("exit status 1: Error: connection refused")
	}
	runner, _ := blockerLookupRunner(blockedReadyRows(t, "bd-dependent", "bd-blocker"), blockerShowHTTPRefusal, fail)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err == nil {
		t.Fatalf("Ready() = %+v, nil error: a blocker whose confirming query failed was served as absent", got)
	}
	if !strings.Contains(err.Error(), "bd-blocker") {
		t.Errorf("Ready() error = %q, want it to name the blocker whose lookup failed", err)
	}
}

// omittedBlockerShow is bd show answering a batch of bd-a and bd-b with only
// bd-a and exit 0: bd skips an ID whose own fetch failed and still succeeds
// when any other ID resolves, so the omission says nothing about bd-b.
func omittedBlockerShow([]string) ([]byte, error) {
	return []byte(`[{"id":"bd-a","title":"a","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z"}]`), nil
}

// An issues-table blocker that a successful batched bd show left out is
// confirmed with the both-tier exact-ID query; a closed
// gc.work_outcome=blocked row it returns vetoes its dependent.
func TestBdStoreReadyConfirmsBlockerOmittedFromSuccessfulBatch(t *testing.T) {
	blockerRow := []byte(`[{"id":"bd-b","title":"b","status":"closed","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.work_outcome":"blocked"}}]`)
	query := func(args []string) ([]byte, error) {
		if slices.Contains(args, `id="bd-b"`) {
			return blockerRow, nil
		}
		return nil, fmt.Errorf("unexpected query: %v", args)
	}
	runner, calls := blockerLookupRunner(blockedReadyRows(t, "bd-dep-a", "bd-a", "bd-dep-b", "bd-b"), omittedBlockerShow, query)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-dep-a" {
		t.Fatalf("Ready() = %+v, want only [bd-dep-a]: the omitted blocker bd-b closed gc.work_outcome=blocked must veto bd-dep-b", got)
	}
	if len(calls.query) != 1 {
		t.Fatalf("bd query ran %d times, want once for the ID bd show left out: %v", len(calls.query), calls.query)
	}
}

// The same omitted blocker, but the confirming query fails: bd-b is unproven
// either way, so Ready() must fail, naming it, rather than serve bd-dep-b.
func TestBdStoreReadyFailsWhenOmittedBlockerConfirmationFails(t *testing.T) {
	fail := func([]string) ([]byte, error) {
		return nil, errors.New("exit status 1: Error: connection refused")
	}
	runner, _ := blockerLookupRunner(blockedReadyRows(t, "bd-dep-a", "bd-a", "bd-dep-b", "bd-b"), omittedBlockerShow, fail)
	got, err := beads.NewBdStore("/city", runner).Ready()
	if err == nil {
		t.Fatalf("Ready() = %+v, nil error: a blocker whose confirming query failed was served as absent", got)
	}
	if !strings.Contains(err.Error(), "bd-b") {
		t.Errorf("Ready() error = %q, want it to name the blocker whose lookup failed", err)
	}
}

func TestBdStoreReadyEmpty(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {out: []byte(`[]`)},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("Ready() returned %d beads, want 0", len(got))
	}
}

func TestBdStoreReadyError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Ready()
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd ready") {
		t.Errorf("error = %q, want to contain 'bd ready'", err)
	}
}

func TestBdStoreReadyReturnsParseErrorOnMalformedJSON(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd ready --json --limit 0`: {
			out: []byte(`{not json`),
		},
	})

	s := beads.NewBdStore("/city", runner)
	_, err := s.Ready()
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "parsing JSON") {
		t.Fatalf("error = %q, want parsing JSON context", err)
	}
}

// --- Status mapping ---

func TestBdStoreStatusMapping(t *testing.T) {
	past := time.Now().UTC().Add(-24 * time.Hour)
	future := time.Now().UTC().Add(24 * time.Hour)
	now := time.Now().UTC()
	tests := []struct {
		bdStatus          string
		bdDeferUntil      *time.Time
		wantStatus        string
		wantStoreDeferred bool // IndefinitelyDeferred: the store records the deferral
		wantDeferred      bool // IsDeferred: either half of the deferral holds
	}{
		{"open", nil, "open", false, false},
		{"in_progress", nil, "in_progress", false, false},
		{"blocked", nil, "open", false, false},
		{"deferred", nil, "open", true, true},
		// bd's deferred status is a deferral in its own right, dated or not
		// (#6207): the date only says when bd's sweep may lift it, so both
		// dated rows stay deferred until the store records the wake.
		{"deferred", &past, "open", true, true},
		{"deferred", &future, "open", true, true},
		// A raw-open row keeps governing a deferral through the date alone:
		// deferred until the date passes, with no store-recorded hold.
		{"open", &past, "open", false, false},
		{"open", &future, "open", false, true},
		{"review", nil, "open", false, false},
		{"testing", nil, "open", false, false},
		{"closed", nil, "closed", false, false},
	}
	for _, tt := range tests {
		name := tt.bdStatus
		if tt.bdDeferUntil != nil {
			if tt.bdDeferUntil.After(now) {
				name += "+future-defer_until"
			} else {
				name += "+past-defer_until"
			}
		}
		t.Run(name, func(t *testing.T) {
			row := fmt.Sprintf(`[{"id":"bd-x","title":"test","status":%q,"issue_type":"task","created_at":"2025-01-15T10:30:00Z"`, tt.bdStatus)
			if tt.bdDeferUntil != nil {
				row += fmt.Sprintf(`,"defer_until":%q`, tt.bdDeferUntil.Format(time.RFC3339Nano))
			}
			row += `}]`
			runner := fakeRunner(map[string]struct {
				out []byte
				err error
			}{
				`bd show --json -- bd-x`: {
					out: []byte(row),
				},
			})
			s := beads.NewBdStore("/city", runner)
			b, err := s.Get("bd-x")
			if err != nil {
				t.Fatal(err)
			}
			if b.Status != tt.wantStatus {
				t.Errorf("status %q → %q, want %q", tt.bdStatus, b.Status, tt.wantStatus)
			}
			if b.IndefinitelyDeferred != tt.wantStoreDeferred {
				t.Errorf("IndefinitelyDeferred = %v, want %v", b.IndefinitelyDeferred, tt.wantStoreDeferred)
			}
			if beads.IsDeferred(b, now) != tt.wantDeferred {
				t.Errorf("IsDeferred(status %q, defer %v) = %v, want %v", tt.bdStatus, tt.bdDeferUntil, beads.IsDeferred(b, now), tt.wantDeferred)
			}
			if b.SourceStatus != tt.bdStatus {
				t.Errorf("SourceStatus = %q, want bd's %q", b.SourceStatus, tt.bdStatus)
			}
		})
	}
}

// --- Init ---

func TestBdStoreInit(t *testing.T) {
	var gotDir, gotName string
	var gotArgs []string
	runner := func(dir, name string, args ...string) ([]byte, error) {
		gotDir = dir
		gotName = name
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/my/city", runner)
	if err := s.Init("bright-lights", "", ""); err != nil {
		t.Fatal(err)
	}
	if gotDir != "/my/city" {
		t.Errorf("dir = %q, want %q", gotDir, "/my/city")
	}
	if gotName != "bd" {
		t.Errorf("name = %q, want %q", gotName, "bd")
	}
	wantArgs := "init --server -p bright-lights --skip-hooks"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

func TestBdStoreInitWithServerHost(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/my/city", runner)
	if err := s.Init("gc", "dolt.gc.svc.cluster.local", "3307"); err != nil {
		t.Fatal(err)
	}
	wantArgs := "init --server -p gc --skip-hooks --server-host dolt.gc.svc.cluster.local --server-port 3307"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

func TestBdStoreInitError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte("init failed"), fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.Init("test", "", "")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd init") {
		t.Errorf("error = %q, want to contain 'bd init'", err)
	}
}

// --- ConfigSet ---

func TestBdStoreConfigSet(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.ConfigSet("issue_prefix", "bl"); err != nil {
		t.Fatal(err)
	}
	wantArgs := "config set issue_prefix bl"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

func TestBdStoreConfigSetError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte("config failed"), fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.ConfigSet("issue_prefix", "bl")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd config set") {
		t.Errorf("error = %q, want to contain 'bd config set'", err)
	}
}

// --- Purge ---

func TestBdStorePurge(t *testing.T) {
	var gotArgs []string
	var gotDir string
	var gotEnv []string
	s := beads.NewBdStore("/city", nil)
	s.SetPurgeRunner(func(dir string, env []string, args ...string) ([]byte, error) {
		gotDir = dir
		gotArgs = args
		gotEnv = env
		return []byte(`{"purged_count": 5}`), nil
	})
	result, err := s.Purge("/city/rigs/fe/.beads", false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Purged != 5 {
		t.Errorf("Purged = %d, want 5", result.Purged)
	}
	// Verify args include purge --json (no --allow-stale: bd purge
	// does not support that flag).
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "purge") || !strings.Contains(args, "--json") {
		t.Errorf("args = %q, want purge --json", args)
	}
	// Should NOT contain --dry-run.
	if strings.Contains(args, "--dry-run") {
		t.Errorf("args = %q, should not contain --dry-run", args)
	}
	// A real purge must confirm with --force: unforced bd purge only
	// previews and exits non-zero when anything matches.
	if !slices.Contains(gotArgs, "--force") {
		t.Errorf("args = %q, want --force for a non-dry-run purge", args)
	}
	// Dir should be parent of beads dir.
	if gotDir != "/city/rigs/fe" {
		t.Errorf("dir = %q, want %q", gotDir, "/city/rigs/fe")
	}
	// Env should contain BEADS_DIR.
	foundBeadsDir := false
	for _, e := range gotEnv {
		if e == "BEADS_DIR=/city/rigs/fe/.beads" {
			foundBeadsDir = true
		}
	}
	if !foundBeadsDir {
		t.Errorf("env missing BEADS_DIR; got %v", gotEnv)
	}
}

func TestBdStorePurgeDryRun(t *testing.T) {
	var gotArgs []string
	s := beads.NewBdStore("/city", nil)
	s.SetPurgeRunner(func(_ string, _ []string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"purged_count": 0}`), nil
	})
	_, err := s.Purge("/city/.beads", true)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !slices.Contains(gotArgs, "--dry-run") {
		t.Errorf("args = %q, want --dry-run", args)
	}
	// A preview must never confirm the deletion.
	if slices.Contains(gotArgs, "--force") {
		t.Errorf("args = %q, dry-run must not contain --force", args)
	}
}

func TestBdStorePurgeError(t *testing.T) {
	s := beads.NewBdStore("/city", nil)
	s.SetPurgeRunner(func(_ string, _ []string, _ ...string) ([]byte, error) {
		return []byte("purge failed"), fmt.Errorf("exit status 1")
	})
	_, err := s.Purge("/city/.beads", false)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd purge") {
		t.Errorf("error = %q, want to contain 'bd purge'", err)
	}
}

func TestBdStorePurgeBadJSON(t *testing.T) {
	s := beads.NewBdStore("/city", nil)
	s.SetPurgeRunner(func(_ string, _ []string, _ ...string) ([]byte, error) {
		return []byte("not json"), nil
	})
	_, err := s.Purge("/city/.beads", false)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "unexpected output") {
		t.Errorf("error = %q, want to contain 'unexpected output'", err)
	}
}

func TestBdStorePurgeMissingCount(t *testing.T) {
	s := beads.NewBdStore("/city", nil)
	s.SetPurgeRunner(func(_ string, _ []string, _ ...string) ([]byte, error) {
		return []byte(`{"other_field": true}`), nil
	})
	result, err := s.Purge("/city/.beads", false)
	if err != nil {
		t.Fatal(err)
	}
	// Missing purged_count should return 0 (not an error).
	if result.Purged != 0 {
		t.Errorf("Purged = %d, want 0 (missing field)", result.Purged)
	}
}

// --- Create with labels and parent ---

func TestBdStoreCreateWithLabels(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"convoy","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	created, err := s.Create(beads.Bead{Title: "test", Type: "convoy", Labels: []string{"owned"}})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--labels owned") {
		t.Errorf("args = %q, want to contain '--labels owned'", args)
	}
	if len(created.Labels) != 0 {
		t.Errorf("created.Labels = %#v, want empty until backend confirms labels", created.Labels)
	}
}

func TestBdStoreCreateWithMultipleLabelsUsesSingleFlag(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"convoy","created_at":"2025-01-15T10:30:00Z","labels":["owned","session:gc-x"]}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{Title: "test", Type: "convoy", Labels: []string{"owned", "session:gc-x"}})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--labels owned,session:gc-x") {
		t.Errorf("args = %q, want to contain '--labels owned,session:gc-x'", args)
	}
	if strings.Count(args, "--labels") != 1 {
		t.Errorf("args = %q, want a single --labels flag", args)
	}
}

func TestBdStoreCreateWithParentID(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	created, err := s.Create(beads.Bead{Title: "test", ParentID: "bd-parent-1"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--parent bd-parent-1") {
		t.Errorf("args = %q, want to contain '--parent bd-parent-1'", args)
	}
	if created.ParentID != "" {
		t.Errorf("created.ParentID = %q, want empty until backend confirms parent", created.ParentID)
	}
}

func TestBdStoreCreateDoesNotBackfillUnconfirmedFields(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"accepted":"true"}}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	created, err := s.Create(beads.Bead{
		Title:       "test",
		Description: "local description",
		ParentID:    "bd-parent-1",
		Labels:      []string{"owned"},
		Needs:       []string{"bd-2"},
		Metadata: map[string]string{
			"local": "value",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Description != "" {
		t.Fatalf("created.Description = %q, want empty until backend confirms it", created.Description)
	}
	if created.ParentID != "" {
		t.Fatalf("created.ParentID = %q, want empty until backend confirms it", created.ParentID)
	}
	if len(created.Labels) != 0 {
		t.Fatalf("created.Labels = %#v, want empty until backend confirms them", created.Labels)
	}
	if len(created.Needs) != 0 {
		t.Fatalf("created.Needs = %#v, want empty until backend confirms them", created.Needs)
	}
	if len(created.Metadata) != 1 || created.Metadata["accepted"] != "true" {
		t.Fatalf("created.Metadata = %#v, want backend metadata only", created.Metadata)
	}
}

func TestBdStoreDepAddParentChildAlreadyParentedIsNoop(t *testing.T) {
	calls := make([]string, 0, 1)
	runner := func(_, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		switch call {
		case "bd show --json -- bd-child":
			return []byte(`[{"id":"bd-child","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"bd-parent"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: %s", call)
		}
	}
	s := beads.NewBdStore("/city", runner)

	if err := s.DepAdd("bd-child", "bd-parent", "parent-child"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %v, want only bd show", calls)
	}
}

func TestBdStoreGetNormalizesShowStyleDependencies(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- bd-child`: {
			out: []byte(`[
				{
					"id":"bd-child",
					"title":"child",
					"status":"open",
					"issue_type":"task",
					"created_at":"2025-01-15T10:30:00Z",
					"dependencies":[
						{
							"id":"bd-parent",
							"title":"parent",
							"status":"open",
							"issue_type":"task",
							"dependency_type":"parent-child"
						},
						{
							"issue_id":"",
							"depends_on_id":"",
							"type":""
						}
					],
					"parent":"bd-parent"
				}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)

	got, err := s.Get("bd-child")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got.Dependencies) != 1 {
		t.Fatalf("Dependencies = %#v, want one normalized dependency", got.Dependencies)
	}
	dep := got.Dependencies[0]
	if dep.IssueID != "bd-child" || dep.DependsOnID != "bd-parent" || dep.Type != "parent-child" {
		t.Fatalf("dependency = %+v, want child -> parent parent-child", dep)
	}
}

func TestBdStoreListInfersParentFromParentChildDependency(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --label=real-world-app-contract --include-infra --include-gates --limit 50`: {
			out: []byte(`[
				{
					"id":"bd-child",
					"title":"child",
					"status":"open",
					"issue_type":"task",
					"created_at":"2025-01-15T10:30:00Z",
					"labels":["real-world-app-contract"],
					"dependencies":[
						{
							"issue_id":"bd-child",
							"depends_on_id":"bd-parent",
							"type":"parent-child"
						}
					]
				}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)

	got, err := s.List(beads.ListQuery{Label: "real-world-app-contract", Limit: 50})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d beads, want 1", len(got))
	}
	if got[0].ParentID != "bd-parent" {
		t.Fatalf("ParentID = %q, want bd-parent", got[0].ParentID)
	}
}

// TestBdStoreListPushesCallerLimitForIssuesTierDefaultSort pins the gc-i4j3y
// fix: an issues-tier query with default ordering and none of the residual
// Go-side filters must forward the caller's real Limit to bd list instead of
// forcing an unbounded --limit 0 scan.
func TestBdStoreListPushesCallerLimitForIssuesTierDefaultSort(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --label=bounded-caller --include-infra --include-gates --limit 7`: {
			out: []byte(`[{"id":"bd-a","title":"a","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","labels":["bounded-caller"]}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Label: "bounded-caller", Limit: 7})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ID != "bd-a" {
		t.Fatalf("got = %+v, want single bd-a", got)
	}
}

// TestBdStoreListForcesUnboundedForIDs pins that ListQuery.IDs — a Go-side-
// only residual filter bd list has no flag for — still forces --limit 0 so a
// bd-side limit can never truncate before the ID match runs.
func TestBdStoreListForcesUnboundedForIDs(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --label=bounded-caller --include-infra --include-gates --limit 0`: {
			out: []byte(`[
				{"id":"bd-a","title":"a","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","labels":["bounded-caller"]},
				{"id":"bd-b","title":"b","status":"open","issue_type":"task","created_at":"2026-05-02T00:00:00Z","labels":["bounded-caller"]}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Label: "bounded-caller", Limit: 1, IDs: []string{"bd-b"}})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ID != "bd-b" {
		t.Fatalf("got = %+v, want single bd-b matched Go-side after unbounded fetch", got)
	}
}

// TestBdStoreListPushesCallerLimitForSortCreatedDesc preserves the bounded
// issues-tier fast path for callers that explicitly accept backing-order ties.
func TestBdStoreListPushesCallerLimitForSortCreatedDesc(t *testing.T) {
	assertBdStoreCreatedPage(t, mixedPriorityCreatedRows(), beads.ListQuery{
		Label:                    "bounded-caller",
		IncludeClosed:            true,
		Limit:                    2,
		Sort:                     beads.SortCreatedDesc,
		AllowBackingCreatedLimit: true,
	}, []string{"bd-new-low", "bd-middle"}, 2)
}

// TestBdStoreListCreatedDescSelectsNewestPopulation checks membership after
// the backing has ordered and truncated a mixed-priority population (#9415).
func TestBdStoreListCreatedDescSelectsNewestPopulation(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    beads.ListQuery
	}{
		{"closed_report", beads.ListQuery{Status: "closed", IncludeClosed: true}},
		{"label_filtered", beads.ListQuery{Label: "bounded-caller", IncludeClosed: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.q.Sort = beads.SortCreatedDesc
			tc.q.Limit = 2
			assertBdStoreCreatedPage(t, mixedPriorityCreatedRows(), tc.q,
				[]string{"bd-new-low", "bd-middle"}, -1)
		})
	}
}

func TestBdStoreListCreatedDescKeepsLargestIDsAtBoundary(t *testing.T) {
	var rows []beads.Bead
	for _, id := range []string{"bd-a", "bd-m", "bd-z"} {
		row := mixedPriorityCreatedRows()[2]
		row.ID = id
		rows = append(rows, row)
	}
	for _, tc := range []struct {
		name       string
		backing    bool
		want       []string
		fetchLimit int
	}{
		{"exact", false, []string{"bd-z", "bd-m"}, -1},
		{"backing_ties_opt_in", true, []string{"bd-m", "bd-a"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertBdStoreCreatedPage(t, rows, beads.ListQuery{
				Label:                    "bounded-caller",
				IncludeClosed:            true,
				Sort:                     beads.SortCreatedDesc,
				Limit:                    2,
				AllowBackingCreatedLimit: tc.backing,
			}, tc.want, tc.fetchLimit)
		})
	}
}

func TestBdStoreListCreatedPopulationControls(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    beads.ListQuery
		want []string
	}{
		{"unlimited", beads.ListQuery{Sort: beads.SortCreatedDesc}, []string{"bd-new-low", "bd-middle", "bd-old-high"}},
		{"default_bounded", beads.ListQuery{Limit: 2}, []string{"bd-old-high", "bd-middle"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.q.Status = "closed"
			tc.q.IncludeClosed = true
			assertBdStoreCreatedPage(t, mixedPriorityCreatedRows(), tc.q, tc.want, tc.q.Limit)
		})
	}
}

func mixedPriorityCreatedRows() []beads.Bead {
	base := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	rows := make([]beads.Bead, 0, 4)
	for i, id := range []string{"bd-old-high", "bd-middle", "bd-new-low", "bd-unrelated"} {
		priority := i * 2
		if priority > 4 {
			priority = 0
		}
		row := beads.Bead{
			ID: id, Title: id, Type: "task", Status: "closed", Priority: &priority,
			CreatedAt: base.Add(time.Duration(i) * time.Hour), Labels: []string{"bounded-caller"},
		}
		if id == "bd-unrelated" {
			row.Status = "open"
			row.Labels = []string{"other-label"}
		}
		rows = append(rows, row)
	}
	return rows
}

// assertBdStoreCreatedPage models bd's default priority ASC, created_at DESC,
// id ASC order and its --sort created variant (created_at DESC, id ASC). It
// filters and limits that population BEFORE returning JSON to the store, so
// client-side sorting cannot repair a prematurely truncated page.
// wantBackingLimit=-1 leaves the exact-read fetching strategy unconstrained.
func assertBdStoreCreatedPage(t *testing.T, rows []beads.Bead, q beads.ListQuery, want []string, wantBackingLimit int) {
	t.Helper()
	var calls []string
	backingLimit := -1
	runner := func(_, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name != "bd" || len(args) == 0 || args[0] != "list" {
			return nil, fmt.Errorf("unexpected command: %s %v", name, args)
		}
		value := func(flag string) string {
			for i, arg := range args {
				if arg == flag && i+1 < len(args) {
					return args[i+1]
				}
				if strings.HasPrefix(arg, flag+"=") {
					return strings.TrimPrefix(arg, flag+"=")
				}
			}
			return ""
		}
		if _, err := fmt.Sscan(value("--limit"), &backingLimit); err != nil {
			return nil, fmt.Errorf("reading backing limit: %w", err)
		}
		page := make([]beads.Bead, 0, len(rows))
		for _, row := range rows {
			if label := value("--label"); label != "" && !slices.Contains(row.Labels, label) {
				continue
			}
			if status := value("--status"); status != "" && row.Status != status {
				continue
			}
			if !slices.Contains(args, "--all") && row.Status == "closed" {
				continue
			}
			page = append(page, row)
		}
		slices.SortFunc(page, func(a, b beads.Bead) int {
			if value("--sort") != "created" && *a.Priority != *b.Priority {
				return *a.Priority - *b.Priority
			}
			if cmp := b.CreatedAt.Compare(a.CreatedAt); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.ID, b.ID)
		})
		if backingLimit > 0 && len(page) > backingLimit {
			page = page[:backingLimit]
		}
		return json.Marshal(page)
	}
	got, err := beads.NewBdStore("/city", runner).List(q)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := make([]string, len(got))
	for i, row := range got {
		ids[i] = row.ID
	}
	if !slices.Equal(ids, want) {
		t.Errorf("List returned IDs %v, want %v (backing calls: %v)", ids, want, calls)
	}
	if wantBackingLimit >= 0 && backingLimit != wantBackingLimit {
		t.Errorf("backing limit = %d, want %d to preserve the bounded/unlimited contract; calls: %v", backingLimit, wantBackingLimit, calls)
	}
}

// TestBdStoreListForcesUnboundedForSortCreatedAsc is the SortCreatedAsc twin
// of TestBdStoreListForcesUnboundedForSortCreatedDesc, confirming the
// pre-existing guard still holds under the relaxed TierIssues condition.
func TestBdStoreListForcesUnboundedForSortCreatedAsc(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --label=bounded-caller --include-infra --include-gates --limit 0`: {
			out: []byte(`[{"id":"bd-a","title":"a","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","labels":["bounded-caller"]}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	_, err := s.List(beads.ListQuery{Label: "bounded-caller", Limit: 1, Sort: beads.SortCreatedAsc})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
}

func TestBdStoreListMapsUpdatedAt(t *testing.T) {
	created := time.Date(2026, 5, 30, 6, 52, 8, 0, time.UTC)
	updated := time.Date(2026, 5, 30, 23, 52, 11, 0, time.UTC)
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --all --include-infra --include-gates --limit 0`: {
			out: []byte(`[
				{
					"id":"ga-updated",
					"title":"updated bead",
					"status":"closed",
					"issue_type":"task",
					"created_at":"` + created.Format(time.RFC3339) + `",
					"updated_at":"` + updated.Format(time.RFC3339) + `"
				}
			]`),
		},
	})
	s := beads.NewBdStore("/city", runner)

	got, err := s.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d beads, want 1", len(got))
	}
	if !got[0].UpdatedAt.Equal(updated) {
		t.Fatalf("UpdatedAt = %s, want %s", got[0].UpdatedAt, updated)
	}
}

func TestBdStoreCreateNoLabelsNoParent(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Create(beads.Bead{Title: "test"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if strings.Contains(args, "--labels") {
		t.Errorf("args = %q, should not contain --labels when Labels is nil", args)
	}
	if strings.Contains(args, "--parent") {
		t.Errorf("args = %q, should not contain --parent when ParentID is empty", args)
	}
}

// --- Update with labels ---

func TestBdStoreUpdateWithLabels(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.Update("bd-42", beads.UpdateOpts{Labels: []string{"pool:hw/polecat", "urgent"}})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--add-label pool:hw/polecat") {
		t.Errorf("args = %q, want --add-label pool:hw/polecat", args)
	}
	if !strings.Contains(args, "--add-label urgent") {
		t.Errorf("args = %q, want --add-label urgent", args)
	}
}

func TestBdStoreUpdateNoLabels(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	desc := "updated"
	err := s.Update("bd-42", beads.UpdateOpts{Description: &desc})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if strings.Contains(args, "--add-label") {
		t.Errorf("args = %q, should not contain --add-label when Labels is nil", args)
	}
}

// --- SetMetadata ---

func TestBdStoreSetMetadata(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.SetMetadata("bd-42", "merge_strategy", "mr")
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := "update --json --set-metadata merge_strategy=mr -- bd-42"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

func TestBdStoreSetMetadataDisablesAutoCommitForDoltlite(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(`{"backend":"doltlite"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore(dir, runner)
	if err := s.SetMetadata("bd-42", "merge_strategy", "mr"); err != nil {
		t.Fatal(err)
	}
	wantArgs := "--dolt-auto-commit off update --json --set-metadata merge_strategy=mr -- bd-42"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

func TestBdStoreSetMetadataError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.SetMetadata("bd-42", "key", "value")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "setting metadata") {
		t.Errorf("error = %q, want to contain 'setting metadata'", err)
	}
}

// --- SetLocalString / GetLocalString ---

func TestBdStoreSetLocalStringRoundTrip(t *testing.T) {
	dir := t.TempDir()
	runner := func(_, name string, args ...string) ([]byte, error) {
		t.Fatalf("unexpected bd invocation: %s %s", name, strings.Join(args, " "))
		return nil, nil
	}
	s := beads.NewBdStore(dir, runner)

	if err := s.SetLocalString("bd-1", "last_woke_at", "2026-07-14T00:00:00Z"); err != nil {
		t.Fatalf("SetLocalString: %v", err)
	}
	got, err := s.GetLocalString("bd-1", "last_woke_at")
	if err != nil {
		t.Fatalf("GetLocalString: %v", err)
	}
	if got != "2026-07-14T00:00:00Z" {
		t.Errorf("GetLocalString = %q, want persisted value", got)
	}
}

func TestBdStoreGetLocalStringUnsetReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	runner := func(_, name string, args ...string) ([]byte, error) {
		t.Fatalf("unexpected bd invocation: %s %s", name, strings.Join(args, " "))
		return nil, nil
	}
	s := beads.NewBdStore(dir, runner)

	got, err := s.GetLocalString("bd-1", "never_set")
	if err != nil {
		t.Fatalf("GetLocalString: %v", err)
	}
	if got != "" {
		t.Errorf("GetLocalString unset = %q, want empty", got)
	}
}

// TestBdStoreLocalStringNeverInvokesCommandRunner asserts the property
// documented on BdStore.SetLocalString: clone-local writes are persisted to
// a sidecar JSON file and never shell out to bd, so they never touch Dolt
// sync or bd's on_update hook. The runner fails the test immediately if
// invoked at all.
func TestBdStoreLocalStringNeverInvokesCommandRunner(t *testing.T) {
	dir := t.TempDir()
	runner := func(_, name string, args ...string) ([]byte, error) {
		t.Fatalf("SetLocalString/GetLocalString must never invoke bd, got: %s %s", name, strings.Join(args, " "))
		return nil, nil
	}
	s := beads.NewBdStore(dir, runner)

	if err := s.SetLocalString("bd-1", "k1", "v1"); err != nil {
		t.Fatalf("SetLocalString k1: %v", err)
	}
	if err := s.SetLocalString("bd-1", "k2", "v2"); err != nil {
		t.Fatalf("SetLocalString k2: %v", err)
	}
	if _, err := s.GetLocalString("bd-1", "k1"); err != nil {
		t.Fatalf("GetLocalString k1: %v", err)
	}
	if _, err := s.GetLocalString("bd-1", "k2"); err != nil {
		t.Fatalf("GetLocalString k2: %v", err)
	}
	if err := s.SetLocalString("bd-1", "k1", ""); err != nil {
		t.Fatalf("SetLocalString clear k1: %v", err)
	}
}

func TestBdStoreSetLocalStringPersistsAcrossNewInstanceSameDir(t *testing.T) {
	dir := t.TempDir()
	failRunner := func(_, name string, args ...string) ([]byte, error) {
		t.Fatalf("unexpected bd invocation: %s %s", name, strings.Join(args, " "))
		return nil, nil
	}

	first := beads.NewBdStore(dir, failRunner)
	if err := first.SetLocalString("bd-1", "last_woke_at", "2026-07-14T00:00:00Z"); err != nil {
		t.Fatalf("SetLocalString: %v", err)
	}

	// A fresh *BdStore at the same dir simulates a new process/session
	// opening the same clone; clone-local data must survive that restart.
	second := beads.NewBdStore(dir, failRunner)
	got, err := second.GetLocalString("bd-1", "last_woke_at")
	if err != nil {
		t.Fatalf("GetLocalString from fresh instance: %v", err)
	}
	if got != "2026-07-14T00:00:00Z" {
		t.Errorf("GetLocalString from fresh instance at same dir = %q, want persisted value", got)
	}
}

func TestBdStoreDeleteRemovesLocalStrings(t *testing.T) {
	dir := t.TempDir()
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			return nil, fmt.Errorf("unexpected command name %q", name)
		}
		if len(args) == 0 || args[0] != "delete" {
			return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
		}
		return nil, nil
	}
	s := beads.NewBdStore(dir, runner)

	if err := s.SetLocalString("bd-1", "k", "v"); err != nil {
		t.Fatalf("SetLocalString: %v", err)
	}
	if err := s.Delete("bd-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	got, err := s.GetLocalString("bd-1", "k")
	if err != nil {
		t.Fatalf("GetLocalString after Delete: %v", err)
	}
	if got != "" {
		t.Errorf("GetLocalString after Delete = %q, want empty (sidecar entry removed)", got)
	}
}

func TestBdStoreSetMetadataBatchRetriesDoltSerializationFailure(t *testing.T) {
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("exit status 1: Error updating bd-42: dolt commit: Error 1213 (40001): serialization failure: this transaction conflicts with a committed transaction from another client, try restarting transaction")
		}
		return []byte(`{"id":"bd-42"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.SetMetadataBatch("bd-42", map[string]string{"state": "active"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestBdStoreSetMetadataCLINotFound(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1: Error updating x: issue not found: bd-42")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.SetMetadata("bd-42", "key", "value")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestBdStoreSetMetadataBatchCLINotFound(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1: Error updating x: no issue found matching \"bd-42\"")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.SetMetadataBatch("bd-42", map[string]string{"key": "value"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, beads.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestBdStoreReadPathsSurfaceSilentFallbackMarkerPair(t *testing.T) {
	binDir := t.TempDir()
	bdPath := filepath.Join(binDir, "bd")
	script := `#!/bin/sh
echo "auto-importing 220929 bytes from .beads/issues.jsonl into empty database..." >&2
case "$1" in
  show)
    printf '[{"id":"bd-42","title":"fallback read","status":"open","issue_type":"task","created_at":"2026-06-07T00:00:00Z"}]'
    ;;
  list)
    printf '[]'
    ;;
  *)
    echo "unexpected bd command: $*" >&2
    exit 2
    ;;
esac
`
	if err := os.WriteFile(bdPath, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile fake bd: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	runner := beads.ExecCommandRunnerWithEnv(nil)
	s := beads.NewBdStore(t.TempDir(), runner)

	if _, err := s.Get("bd-42"); !errors.Is(err, beads.ErrBDSilentFallback) {
		t.Fatalf("Get error = %v, want ErrBDSilentFallback", err)
	}
	if _, err := s.List(beads.ListQuery{AllowScan: true}); !errors.Is(err, beads.ErrBDSilentFallback) {
		t.Fatalf("List error = %v, want ErrBDSilentFallback", err)
	}
}

func TestBdStoreReadPathsRequireCompleteSilentFallbackMarkerPair(t *testing.T) {
	binDir := t.TempDir()
	bdPath := filepath.Join(binDir, "bd")
	script := `#!/bin/sh
echo "auto-importing schema into initialized local store" >&2
case "$1" in
  show)
    printf '[{"id":"bd-42","title":"normal read","status":"open","issue_type":"task","created_at":"2026-06-07T00:00:00Z"}]'
    ;;
  list)
    printf '[{"id":"bd-42","title":"normal read","status":"open","issue_type":"task","created_at":"2026-06-07T00:00:00Z"}]'
    ;;
  *)
    echo "unexpected bd command: $*" >&2
    exit 2
    ;;
esac
`
	if err := os.WriteFile(bdPath, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile fake bd: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	runner := beads.ExecCommandRunnerWithEnv(nil)
	s := beads.NewBdStore(t.TempDir(), runner)

	got, err := s.Get("bd-42")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != "bd-42" {
		t.Fatalf("Get ID = %q, want bd-42", got.ID)
	}
	list, err := s.List(beads.ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].ID != "bd-42" {
		t.Fatalf("List = %+v, want bd-42", list)
	}
}

// --- ListByLabel ---

// ListByLabel is an exact created-desc read: bd list --limit would keep
// priority-ordered rows, so the limit is applied Go-side (--limit 0, #9415).
func TestBdStoreListByLabel(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --label=order-run:digest --include-infra --include-gates --limit 0`: {
			out: []byte(`[{"id":"bd-aaa","title":"digest wisp","status":"open","issue_type":"task","created_at":"2026-02-27T10:00:00Z","labels":["order-run:digest"]}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListByLabel("order-run:digest", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("ListByLabel returned %d beads, want 1", len(got))
	}
	if got[0].ID != "bd-aaa" {
		t.Errorf("got[0].ID = %q, want %q", got[0].ID, "bd-aaa")
	}
	if len(got[0].Labels) != 1 || got[0].Labels[0] != "order-run:digest" {
		t.Errorf("got[0].Labels = %v, want [order-run:digest]", got[0].Labels)
	}
}

func TestBdStoreListCreatedBeforeForwardsFilter(t *testing.T) {
	before := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	wantCmd := `bd list --json --label=order-run:digest --all --created-before ` +
		before.Format(time.RFC3339Nano) + ` --include-infra --include-gates --limit 0`
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		wantCmd: {
			out: []byte(`[{"id":"bd-old","title":"digest wisp","status":"closed","issue_type":"task","created_at":"2026-04-20T11:59:00Z","labels":["order-run:digest"]}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Label:         "order-run:digest",
		CreatedBefore: before,
		Limit:         1,
		IncludeClosed: true,
		Sort:          beads.SortCreatedDesc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-old" {
		t.Fatalf("List returned %+v, want bd-old", got)
	}
}

func TestBdStoreListByLabelEmpty(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --label=order-run:none --include-infra --include-gates --limit 0`: {out: []byte(`[]`)},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.ListByLabel("order-run:none", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("ListByLabel returned %d beads, want 0", len(got))
	}
}

func TestBdStoreListByLabelError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.ListByLabel("order-run:digest", 1)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "bd list") {
		t.Errorf("error = %q, want to contain 'bd list'", err)
	}
}

func TestBdStoreListByLabelZeroLimit(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.ListByLabel("order-run:digest", 0)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--limit 0") {
		t.Errorf("args = %q, want --limit 0 for unlimited", args)
	}
	if !strings.Contains(args, "--include-infra") {
		t.Errorf("args = %q, want --include-infra", args)
	}
	if !strings.Contains(args, "--include-gates") {
		t.Errorf("args = %q, want --include-gates", args)
	}
	if strings.Contains(args, "--all") {
		t.Errorf("args = %q, did not want --all by default", args)
	}
}

func TestBdStoreListByLabelIncludeClosedAddsAll(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.ListByLabel("order-run:digest", 1, beads.IncludeClosed); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--all") {
		t.Fatalf("args = %q, want --all when IncludeClosed is set", args)
	}
}

func TestBdStoreListByAssigneeIncludesInfra(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.ListByAssignee("mayor", "open", 0); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--assignee=mayor") {
		t.Fatalf("args = %q, want --assignee=mayor", args)
	}
	if !strings.Contains(args, "--status=open") {
		t.Fatalf("args = %q, want --status=open", args)
	}
	if !strings.Contains(args, "--include-infra") {
		t.Fatalf("args = %q, want --include-infra", args)
	}
}

func TestBdStoreListByMetadataIncludesInfra(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.ListByMetadata(map[string]string{"alias": "mayor"}, 0); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--metadata-field alias=mayor") {
		t.Fatalf("args = %q, want metadata filter", args)
	}
	if !strings.Contains(args, "--include-infra") {
		t.Fatalf("args = %q, want --include-infra", args)
	}
	if strings.Contains(args, "--all") {
		t.Fatalf("args = %q, did not want --all by default", args)
	}
}

func TestBdStoreListByMetadataIncludeClosedAddsAll(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.ListByMetadata(map[string]string{"alias": "mayor"}, 0, beads.IncludeClosed); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--all") {
		t.Fatalf("args = %q, want --all when IncludeClosed is set", args)
	}
}

// --- Verify working directory is passed ---

func TestBdStorePassesDir(t *testing.T) {
	var gotDir string
	runner := func(dir, _ string, _ ...string) ([]byte, error) {
		gotDir = dir
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/my/city", runner)
	_, _ = s.ListOpen()
	if gotDir != "/my/city" {
		t.Errorf("dir = %q, want %q", gotDir, "/my/city")
	}
}

// --- DepAdd ---

func TestBdStoreDepAdd(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.DepAdd("bd-42", "bd-41", "blocks")
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := "dep add --type blocks -- bd-42 bd-41"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

func TestBdStoreDepAddRetriesTransientDoltConnectionError(t *testing.T) {
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("exit status 1: [mysql] read tcp 127.0.0.1:54108->127.0.0.1:4306: i/o timeout: failed to check for dependency cycle: invalid connection")
		}
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.DepAdd("bd-42", "bd-41", "blocks")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

// TestBdStoreDepAddRetriesSqliteBusyError proves a sqlite-backed bd write
// that loses a lock race ("database is locked (5) (SQLITE_BUSY)") goes
// through the same transient-write retry loop as Dolt serialization
// failures instead of failing permanently on first contention.
func TestBdStoreDepAddRetriesSqliteBusyError(t *testing.T) {
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("exit status 1: adding dependency: database is locked (5) (SQLITE_BUSY)")
		}
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.DepAdd("bd-42", "bd-41", "blocks"); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (1 sqlite busy + 1 retry success)", calls)
	}
}

func TestBdStoreDepAddError(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return nil, fmt.Errorf("exit status 1")
	}
	s := beads.NewBdStore("/city", runner)
	err := s.DepAdd("bd-42", "bd-41", "blocks")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "adding dep") {
		t.Errorf("error = %q, want 'adding dep'", err)
	}
}

// TestBdStoreDepAddCrossStoreFailsLoudly proves a dep add across two
// different bead-ID prefixes (i.e. two different stores) fails with a
// non-zero error naming both bead ids and both store prefixes, and never
// reaches the underlying bd write -- instead of the historical silent
// exit-0 no-op (ga-q5dgaz).
func TestBdStoreDepAddCrossStoreFailsLoudly(t *testing.T) {
	called := false
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		called = true
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.DepAdd("ga-111111", "gm-222222", "blocks")
	if err == nil {
		t.Fatal("expected cross-store error, got nil")
	}
	for _, want := range []string{"ga-111111", "gm-222222", "ga", "gm"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
	if called {
		t.Error("underlying bd dep add write must not run when the dependency is cross-store")
	}
}

// TestBdStoreDepAddSameStoreStillSucceeds guards against a regression: two
// bead ids sharing the same prefix are NOT cross-store and must continue to
// add the dependency exactly as before.
func TestBdStoreDepAddSameStoreStillSucceeds(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.DepAdd("ga-111111", "ga-222222", "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	wantArgs := "dep add --type blocks -- ga-111111 ga-222222"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

// TestBdStoreDepAddExternalTargetIsNotCrossStore proves an "external:"-
// prefixed dependsOnID -- the established escape hatch for referencing
// something outside the bead-ID scheme entirely -- is never misclassified
// as cross-store, mirroring NativeDoltStore's shouldPrevalidateNativeDependency.
func TestBdStoreDepAddExternalTargetIsNotCrossStore(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	if err := s.DepAdd("ga-111111", "external:some-ticket", "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	wantArgs := "dep add --type blocks -- ga-111111 external:some-ticket"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

// TestBdStoreDepAddCrossStoreParentChildShortCircuits proves the parent-child
// short-circuit in DepAdd stays AHEAD of the cross-store guard: a cross-store
// parent-child whose child already records the foreign parent still no-ops
// with a nil error and issues no write. Cross-store molecule attach rides on
// exactly this ordering (internal/molecule/molecule.go sets ParentID at create
// time so the attach never reaches the guard), so reordering the two blocks
// would break it.
func TestBdStoreDepAddCrossStoreParentChildShortCircuits(t *testing.T) {
	calls := make([]string, 0, 1)
	runner := func(_, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		switch call {
		case "bd show --json -- ga-111111":
			return []byte(`[{"id":"ga-111111","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"gm-222222"}]`), nil
		default:
			return nil, fmt.Errorf("unexpected command: %s", call)
		}
	}
	s := beads.NewBdStore("/city", runner)

	if err := s.DepAdd("ga-111111", "gm-222222", "parent-child"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %v, want only the bd show lookup", calls)
	}
}

// TestBdStoreDepAddCrossStoreParentChildWithoutMatchingParentErrors pins the
// other half of that ordering: when the child does NOT already record the
// foreign parent, the short-circuit declines and the cross-store guard fires.
// The failure is intentional -- bd has no cross-store parent-child model --
// and must stay visible rather than emergent.
func TestBdStoreDepAddCrossStoreParentChildWithoutMatchingParentErrors(t *testing.T) {
	wrote := false
	runner := func(_, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		switch call {
		case "bd show --json -- ga-111111":
			return []byte(`[{"id":"ga-111111","title":"child","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","parent":"ga-999999"}]`), nil
		default:
			wrote = true
			return nil, nil
		}
	}
	s := beads.NewBdStore("/city", runner)

	err := s.DepAdd("ga-111111", "gm-222222", "parent-child")
	if err == nil {
		t.Fatal("expected cross-store error, got nil")
	}
	for _, want := range []string{"ga-111111", "gm-222222", "ga", "gm"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
	if wrote {
		t.Error("underlying bd dep add write must not run when the dependency is cross-store")
	}
}

// --- DepRemove ---

func TestBdStoreDepRemove(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	s := beads.NewBdStore("/city", runner)
	err := s.DepRemove("bd-42", "bd-41")
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := "dep remove -- bd-42 bd-41"
	if strings.Join(gotArgs, " ") != wantArgs {
		t.Errorf("args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
	}
}

// --- DepList ---

func TestBdStoreDepListDown(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd dep list --json -- bd-42`: {
			out: []byte(`[{"id":"bd-41","title":"blocker","status":"open","issue_type":"task","created_at":"2026-03-06T10:00:00Z","dependency_type":"blocks"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	deps, err := s.DepList("bd-42", "down")
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 {
		t.Fatalf("DepList = %d deps, want 1", len(deps))
	}
	if deps[0].IssueID != "bd-42" {
		t.Errorf("IssueID = %q, want %q", deps[0].IssueID, "bd-42")
	}
	if deps[0].DependsOnID != "bd-41" {
		t.Errorf("DependsOnID = %q, want %q", deps[0].DependsOnID, "bd-41")
	}
	if deps[0].Type != "blocks" {
		t.Errorf("Type = %q, want %q", deps[0].Type, "blocks")
	}
}

func TestBdStoreDepListUp(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd dep list --json --direction=up -- bd-41`: {
			out: []byte(`[{"id":"bd-42","title":"dependent","status":"open","issue_type":"task","created_at":"2026-03-06T10:00:00Z","dependency_type":"blocks"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	deps, err := s.DepList("bd-41", "up")
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 {
		t.Fatalf("DepList = %d deps, want 1", len(deps))
	}
	// "up" on bd-41: bd-42 depends on bd-41.
	if deps[0].IssueID != "bd-42" {
		t.Errorf("IssueID = %q, want %q", deps[0].IssueID, "bd-42")
	}
	if deps[0].DependsOnID != "bd-41" {
		t.Errorf("DependsOnID = %q, want %q", deps[0].DependsOnID, "bd-41")
	}
}

func TestBdStoreDepListEmpty(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd dep list --json -- bd-42`: {out: []byte(`[]`)},
	})
	s := beads.NewBdStore("/city", runner)
	deps, err := s.DepList("bd-42", "down")
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 0 {
		t.Errorf("DepList = %d deps, want 0", len(deps))
	}
}

func TestExecCommandRunnerWithEnvOverridesInheritedValues(t *testing.T) {
	t.Setenv("GC_CITY_PATH", "/wrong")
	t.Setenv("GC_DOLT_PORT", "9999")

	dir := t.TempDir()
	runner := beads.ExecCommandRunnerWithEnv(map[string]string{
		"GC_CITY_PATH": "/city",
		"GC_DOLT_PORT": "31364",
	})

	out, err := runner(dir, "sh", "-c", `printf '%s\n%s\n' "$GC_CITY_PATH" "$GC_DOLT_PORT"`)
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %q, want 2 lines", string(out))
	}
	if lines[0] != "/city" {
		t.Fatalf("GC_CITY_PATH = %q, want %q", lines[0], "/city")
	}
	if lines[1] != "31364" {
		t.Fatalf("GC_DOLT_PORT = %q, want %q", lines[1], "31364")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("runner should preserve working dir usability: %v", err)
	}
}

func TestExecCommandRunnerWithEnvSurfacesBdJSONErrorFromStdout(t *testing.T) {
	binDir := t.TempDir()
	bdPath := filepath.Join(binDir, "bd")
	script := `#!/bin/sh
printf '%s\n' 'bd warning before json'
printf '%s\n' '{"error":"resolving dependency: no issue found bd-missing","schema_version":1}'
exit 1
`
	if err := os.WriteFile(bdPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	runner := beads.ExecCommandRunnerWithEnv(map[string]string{
		"GC_CITY_PATH": "/city",
	})

	out, err := runner(t.TempDir(), "bd", "dep", "list", "bd-missing", "--json")
	if err == nil {
		t.Fatal("runner error = nil, want bd exit error")
	}
	if !strings.Contains(err.Error(), "resolving dependency: no issue found bd-missing") {
		t.Fatalf("runner error = %q, want stdout JSON error detail", err.Error())
	}
	if !strings.Contains(string(out), `"schema_version":1`) {
		t.Fatalf("runner stdout = %q, want original bd stdout preserved", string(out))
	}
}

func TestBdStoreApplyGraphPlan(t *testing.T) {
	dir := t.TempDir()
	var capturedPlan beads.GraphApplyPlan
	runner := func(cmdDir, name string, args ...string) ([]byte, error) {
		if cmdDir != dir {
			t.Fatalf("runner dir = %q, want %q", cmdDir, dir)
		}
		if name != "bd" {
			t.Fatalf("runner name = %q, want bd", name)
		}
		if len(args) != 4 || args[0] != "create" || args[1] != "--graph" || args[3] != "--json" {
			t.Fatalf("args = %q", args)
		}
		data, err := os.ReadFile(args[2])
		if err != nil {
			t.Fatalf("reading plan file: %v", err)
		}
		if err := json.Unmarshal(data, &capturedPlan); err != nil {
			t.Fatalf("unmarshal plan file: %v", err)
		}
		return []byte(`{"ids":{"mol.root":"bd-1","mol.step":"bd-2"}}`), nil
	}

	s := beads.NewBdStore(dir, runner)
	result, err := s.ApplyGraphPlan(t.Context(), &beads.GraphApplyPlan{
		CommitMessage: "gc: instantiate mol",
		Nodes: []beads.GraphApplyNode{
			{Key: "mol.root", Title: "Root"},
			{Key: "mol.step", Title: "Step"},
		},
		Edges: []beads.GraphApplyEdge{
			{FromKey: "mol.step", ToKey: "mol.root", Type: "parent-child"},
		},
	})
	if err != nil {
		t.Fatalf("ApplyGraphPlan: %v", err)
	}
	if got := result.IDs["mol.step"]; got != "bd-2" {
		t.Fatalf("result ID = %q, want bd-2", got)
	}
	if got := capturedPlan.CommitMessage; got != "gc: instantiate mol" {
		t.Fatalf("captured commit message = %q", got)
	}
	if len(capturedPlan.Nodes) != 2 || len(capturedPlan.Edges) != 1 {
		t.Fatalf("captured plan = %+v", capturedPlan)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, ".gc", "tmp", "graph-apply-*.json")); len(matches) != 0 {
		t.Fatalf("temp graph apply files were not cleaned up: %v", matches)
	}
}

func TestBdStoreApplyGraphPlanWithStorageNoHistory(t *testing.T) {
	dir := t.TempDir()
	var capturedPlan beads.GraphApplyPlan
	var gotArgs []string
	runner := func(cmdDir, name string, args ...string) ([]byte, error) {
		if cmdDir != dir {
			t.Fatalf("runner dir = %q, want %q", cmdDir, dir)
		}
		if name != "bd" {
			t.Fatalf("runner name = %q, want bd", name)
		}
		gotArgs = append([]string(nil), args...)
		graphPath := args[2]
		data, err := os.ReadFile(graphPath)
		if err != nil {
			t.Fatalf("reading plan file: %v", err)
		}
		if err := json.Unmarshal(data, &capturedPlan); err != nil {
			t.Fatalf("unmarshal plan file: %v", err)
		}
		return []byte(`{"ids":{"root":"bd-1"}}`), nil
	}

	s := beads.NewBdStore(dir, runner)
	result, err := s.ApplyGraphPlanWithStorage(t.Context(), &beads.GraphApplyPlan{
		Nodes: []beads.GraphApplyNode{{Key: "root", Title: "Root"}},
	}, beads.StorageNoHistory)
	if err != nil {
		t.Fatalf("ApplyGraphPlan: %v", err)
	}
	if got := result.IDs["root"]; got != "bd-1" {
		t.Fatalf("result ID = %q, want bd-1", got)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--no-history") {
		t.Fatalf("args = %q, want --no-history graph flag", args)
	}
	if data := mustJSON(t, capturedPlan); strings.Contains(data, "no_history") || strings.Contains(data, "ephemeral") {
		t.Fatalf("captured graph JSON = %s, storage must travel as CLI flags only", data)
	}
}

// graphSerializationConflict is bd's exit text when its own commit-retry
// budget runs out on a Dolt serialization failure. The transaction rolled back,
// so replaying the identical graph create cannot make a second graph.
const graphSerializationConflict = "exit status 1: Error: graph create: Error 1213 (40001): serialization failure: this transaction conflicts with a committed transaction from another client, try restarting transaction."

// graphApplyRunner returns a runner that answers call n with errs[n-1] (nil,
// or a call past the end of errs, succeeds with a one-node result), plus a
// func that returns the args of every call so far.
func graphApplyRunner(errs ...error) (beads.CommandRunner, func() [][]string) {
	var calls [][]string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		n := len(calls)
		if n <= len(errs) && errs[n-1] != nil {
			return nil, errs[n-1]
		}
		return fmt.Appendf(nil, `{"ids":{"root":"bd-%d"}}`, n), nil
	}
	return runner, func() [][]string { return calls }
}

func graphApplyOnePlan() *beads.GraphApplyPlan {
	return &beads.GraphApplyPlan{Nodes: []beads.GraphApplyNode{{Key: "root", Title: "Root"}}}
}

func TestBdStoreApplyGraphPlanRetriesSerializationConflict(t *testing.T) {
	runner, calls := graphApplyRunner(errors.New(graphSerializationConflict))
	s := beads.NewBdStore(t.TempDir(), runner)

	result, err := s.ApplyGraphPlan(t.Context(), graphApplyOnePlan())
	if err != nil {
		t.Fatalf("ApplyGraphPlan after one rolled-back serialization conflict: %v (runner calls = %d)", err, len(calls()))
	}
	if got := result.IDs["root"]; got != "bd-2" {
		t.Fatalf("result ID = %q, want bd-2 from the second call", got)
	}
	got := calls()
	if len(got) != 2 {
		t.Fatalf("runner calls = %d, want 2", len(got))
	}
	if !slices.Equal(got[0], got[1]) {
		t.Fatalf("retry args = %q, want identical to first attempt %q (same plan file)", got[1], got[0])
	}
}

func TestBdStoreApplyGraphPlanStopsAfterSerializationAttempts(t *testing.T) {
	conflict := errors.New(graphSerializationConflict)
	runner, calls := graphApplyRunner(conflict, conflict, conflict, conflict, conflict)
	s := beads.NewBdStore(t.TempDir(), runner)

	_, err := s.ApplyGraphPlan(t.Context(), graphApplyOnePlan())
	if err == nil {
		t.Fatal("ApplyGraphPlan error = nil, want the last serialization conflict")
	}
	if !strings.HasPrefix(err.Error(), "bd create --graph: ") {
		t.Fatalf("error = %q, want prefix %q", err.Error(), "bd create --graph: ")
	}
	if !strings.Contains(err.Error(), "Error 1213 (40001)") {
		t.Fatalf("error = %q, want the 1213 text kept for callers", err.Error())
	}
	if n := len(calls()); n != 3 {
		t.Fatalf("runner calls = %d, want exactly 3", n)
	}
}

// TestBdStoreApplyGraphPlanDoesNotReplayAmbiguousErrors pins gastownhall/gascity#5511:
// a timeout or dropped connection can follow a commit that landed, so replaying
// the graph create would build a duplicate workflow.
func TestBdStoreApplyGraphPlanDoesNotReplayAmbiguousErrors(t *testing.T) {
	for _, msg := range []string{
		"exit status 1: timed out after 45s",
		"exit status 1: i/o timeout",
		"exit status 1: invalid connection",
		"exit status 1: broken pipe",
		"exit status 1: context deadline exceeded",
	} {
		t.Run(msg, func(t *testing.T) {
			runner, calls := graphApplyRunner(errors.New(msg), nil)
			s := beads.NewBdStore(t.TempDir(), runner)

			_, err := s.ApplyGraphPlan(t.Context(), graphApplyOnePlan())
			if err == nil || !strings.Contains(err.Error(), msg) {
				t.Fatalf("error = %v, want it to carry %q", err, msg)
			}
			if n := len(calls()); n != 1 {
				t.Fatalf("runner calls = %d, want exactly 1 (ambiguous errors stay fail-fast)", n)
			}
		})
	}
}

func TestBdStoreApplyGraphPlanDoesNotRetryInvalidPlan(t *testing.T) {
	runner, calls := graphApplyRunner(errors.New("exit status 1: Error: invalid graph plan: missing node key"), nil)
	s := beads.NewBdStore(t.TempDir(), runner)

	_, err := s.ApplyGraphPlan(t.Context(), graphApplyOnePlan())
	if err == nil || !strings.Contains(err.Error(), "invalid graph plan") {
		t.Fatalf("error = %v, want the invalid-plan error", err)
	}
	if n := len(calls()); n != 1 {
		t.Fatalf("runner calls = %d, want exactly 1", n)
	}
}

func TestBdStoreSupportsEphemeralGraphApply(t *testing.T) {
	store := beads.NewBdStore(t.TempDir(), nil)
	if !store.SupportsEphemeralGraphApply() {
		t.Fatal("SupportsEphemeralGraphApply() = false, want true")
	}
}

func TestBdStoreApplyGraphPlanRejectsMissingIDs(t *testing.T) {
	dir := t.TempDir()
	runner := func(string, string, ...string) ([]byte, error) {
		return []byte(`{"ids":{"mol.root":"bd-1"}}`), nil
	}

	s := beads.NewBdStore(dir, runner)
	_, err := s.ApplyGraphPlan(t.Context(), &beads.GraphApplyPlan{
		Nodes: []beads.GraphApplyNode{
			{Key: "mol.root", Title: "Root"},
			{Key: "mol.step", Title: "Step"},
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "missing IDs for keys: mol.step") {
		t.Fatalf("error = %q, want missing key detail", err)
	}
}

// --- Ephemeral / wisps tier ---

func TestBdStoreCreatePassesEphemeralFlag(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-w","title":"wisp","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","ephemeral":true}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	created, err := s.Create(beads.Bead{Title: "wisp", Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--ephemeral") {
		t.Fatalf("args = %q, want --ephemeral flag", args)
	}
	if !created.Ephemeral {
		t.Fatalf("created.Ephemeral = false, want true")
	}
}

func TestBdStoreCreateWithStoragePassesNoHistoryFlag(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"test","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z","no_history":true}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	created, err := s.CreateWithStorage(beads.Bead{Title: "test"}, beads.StorageNoHistory)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(gotArgs, " ")
	if !strings.Contains(args, "--no-history") {
		t.Fatalf("args = %q, want --no-history flag", args)
	}
	if created.Ephemeral || !created.NoHistory {
		t.Fatalf("created storage = ephemeral:%v no_history:%v, want no-history", created.Ephemeral, created.NoHistory)
	}
}

func TestBdStoreCreateOmitsEphemeralFlagByDefault(t *testing.T) {
	var gotArgs []string
	runner := func(_, _ string, args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(`{"id":"bd-x","title":"plain","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z"}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.Create(beads.Bead{Title: "plain"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(gotArgs, " "), "--ephemeral") {
		t.Fatalf("args = %q, must not contain --ephemeral", gotArgs)
	}
}

func TestBdStoreListWispsUsesBdListWithClientTierFilter(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, gotCmd)
		callsMu.Unlock()
		if strings.HasPrefix(gotCmd, "bd query ") {
			return []byte(`[
				{"id":"bd-w","title":"wisp","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:02Z","ephemeral":true,"labels":["order-tracking"]}
			]`), nil
		}
		return []byte(`[
			{"id":"bd-i","title":"issue","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","labels":["order-tracking"]},
			{"id":"bd-nh","title":"no-history","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:01Z","no_history":true,"labels":["order-tracking"]}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Label: "order-tracking", TierMode: beads.TierWisps})
	if err != nil {
		t.Fatal(err)
	}
	gotCmd := firstCommandWithPrefix(calls, "bd list ")
	if !strings.HasPrefix(gotCmd, "bd list --json ") {
		t.Fatalf("cmd = %q, want bd list prefix", gotCmd)
	}
	if strings.Contains(gotCmd, "--include-ephemeral") {
		t.Fatalf("cmd = %q, bd list does not support --include-ephemeral", gotCmd)
	}
	if !strings.Contains(gotCmd, "--include-templates") {
		t.Fatalf("cmd = %q, want --include-templates for wisp-aware list", gotCmd)
	}
	if !strings.Contains(gotCmd, "--label=order-tracking") {
		t.Fatalf("cmd = %q, want label flag", gotCmd)
	}
	if queryCmd := firstCommandWithPrefix(calls, "bd query "); !strings.Contains(queryCmd, "ephemeral=true AND label=order-tracking") {
		t.Fatalf("calls = %#v, want matching bd query ephemeral read", calls)
	}
	if len(got) != 2 || got[0].ID != "bd-nh" || got[1].ID != "bd-w" || !got[0].NoHistory || !got[1].Ephemeral {
		t.Fatalf("got = %+v, want no-history and ephemeral rows only", got)
	}
}

func TestBdStoreListWispsRequestsUnlimitedResultsByDefault(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, gotCmd)
		callsMu.Unlock()
		var b strings.Builder
		b.WriteByte('[')
		for i := 0; i < 55; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"id":"bd-w-%02d","title":"wisp","status":"open","issue_type":"task","created_at":"2026-05-01T00:%02d:00Z","ephemeral":true,"labels":["order-tracking"]}`, i, i)
		}
		b.WriteByte(']')
		return []byte(b.String()), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Label: "order-tracking", TierMode: beads.TierWisps})
	if err != nil {
		t.Fatal(err)
	}
	gotCmd := firstCommandWithPrefix(calls, "bd list ")
	if !strings.Contains(gotCmd, "--limit 0") {
		t.Fatalf("cmd = %q, want explicit --limit 0 so bd list does not apply its default page size", gotCmd)
	}
	if len(got) != 55 {
		t.Fatalf("got %d wisps, want all 55 rows", len(got))
	}
}

func TestBdStoreListWispsAppliesMetadataBeforeClientLimit(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, gotCmd)
		callsMu.Unlock()
		if !strings.Contains(gotCmd, "--limit 0") {
			return []byte(`[{"id":"bd-new","title":"wrong first page","status":"closed","issue_type":"task","created_at":"2026-05-03T00:00:00Z","ephemeral":true,"labels":["order-run:o"],"metadata":{"phase":"skip"}}]`), nil
		}
		return []byte(`[
			{"id":"bd-new","title":"wrong metadata","status":"closed","issue_type":"task","created_at":"2026-05-03T00:00:00Z","ephemeral":true,"labels":["order-run:o"],"metadata":{"phase":"skip"}},
			{"id":"bd-old","title":"matching metadata","status":"closed","issue_type":"task","created_at":"2026-05-01T00:00:00Z","ephemeral":true,"labels":["order-run:o"],"metadata":{"phase":"keep"}}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Label:         "order-run:o",
		Metadata:      map[string]string{"phase": "keep"},
		Limit:         1,
		IncludeClosed: true,
		TierMode:      beads.TierWisps,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotCmd := firstCommandWithPrefix(calls, "bd list ")
	if !strings.Contains(gotCmd, "--limit 0") {
		t.Fatalf("wisps query = %q, want --limit 0 before client-side metadata filtering", gotCmd)
	}
	if len(got) != 1 || got[0].ID != "bd-old" {
		t.Fatalf("got = %+v, want metadata-matching wisp after client filter then Limit", got)
	}
}

func TestBdStoreListWispsReturnsPartialRowsWithErrorOnCorruptEntries(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --include-infra --include-gates --include-templates --limit 0`: {
			out: []byte(`[
				{"id":"bd-good","title":"good","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","ephemeral":true},
				{"id":"bd-bad","title":"bad","status":"open","issue_type":"task","created_at":"not-a-time","ephemeral":true}
			]`),
		},
		`bd query --json ephemeral=true --limit 0`: {out: []byte(`[]`)},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierWisps})
	if len(got) != 1 || got[0].ID != "bd-good" {
		t.Fatalf("List(wisps) = %v, want surviving row bd-good", got)
	}
	var partial *beads.PartialResultError
	if !errors.As(err, &partial) {
		t.Fatalf("List(wisps) error = %v, want *beads.PartialResultError", err)
	}
	if partial.Op != "bd list wisps tier" {
		t.Errorf("PartialResultError.Op = %q, want %q", partial.Op, "bd list wisps tier")
	}
}

func TestBdStoreListBothTiersUnionsBdListAndEphemeralQuery(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		full := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, full)
		callsMu.Unlock()
		if strings.Contains(full, "--include-ephemeral") {
			t.Fatalf("bd list command = %q, --include-ephemeral is only valid for bd ready", full)
		}
		if strings.HasPrefix(full, "bd query ") {
			return []byte(`[
				{"id":"bd-w","title":"wisp","status":"open","issue_type":"task","created_at":"2026-05-02T00:00:00Z","ephemeral":true,"labels":["order-run:o"]}
			]`), nil
		}
		if !strings.HasPrefix(full, "bd list ") {
			return nil, fmt.Errorf("unexpected: %s", full)
		}
		return []byte(`[
			{"id":"bd-i","title":"issue","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","labels":["order-run:o"]}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Label: "order-run:o", TierMode: beads.TierBoth, Sort: beads.SortCreatedDesc})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d runner calls, want 2: %v", len(calls), calls)
	}
	if len(got) != 2 {
		t.Fatalf("got %d beads, want 2: %+v", len(got), got)
	}
	if got[0].ID != "bd-w" || got[1].ID != "bd-i" {
		t.Fatalf("merge order = [%s,%s], want [bd-w, bd-i] (desc by CreatedAt)", got[0].ID, got[1].ID)
	}
}

func TestBdStoreListBothTiersAppliesCreatedBeforeBeforeMergedLimit(t *testing.T) {
	before := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		full := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, full)
		callsMu.Unlock()
		if strings.Contains(full, "--include-ephemeral") {
			t.Fatalf("bd list command = %q, --include-ephemeral is only valid for bd ready", full)
		}
		if strings.HasPrefix(full, "bd query ") {
			return []byte(`[]`), nil
		}
		if !strings.HasPrefix(full, "bd list ") {
			return nil, fmt.Errorf("unexpected: %s", full)
		}
		if !strings.Contains(full, "--limit 0") {
			return []byte(`[{"id":"bd-new","title":"newer","status":"closed","issue_type":"task","created_at":"2026-05-03T00:00:00Z","ephemeral":true,"labels":["order-run:o"]}]`), nil
		}
		return []byte(`[
			{"id":"bd-new","title":"newer","status":"closed","issue_type":"task","created_at":"2026-05-03T00:00:00Z","ephemeral":true,"labels":["order-run:o"]},
			{"id":"bd-old","title":"older","status":"closed","issue_type":"task","created_at":"2026-05-01T00:00:00Z","ephemeral":true,"labels":["order-run:o"]}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Label:         "order-run:o",
		CreatedBefore: before,
		Limit:         1,
		IncludeClosed: true,
		Sort:          beads.SortCreatedDesc,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		t.Fatal(err)
	}
	queryCmd := firstCommandWithPrefix(calls, "bd list ")
	if !strings.Contains(queryCmd, "--limit 0") {
		t.Fatalf("bd list query = %q, want unlimited --limit 0 before CreatedBefore client filtering", queryCmd)
	}
	if len(got) != 1 || got[0].ID != "bd-old" {
		t.Fatalf("got = %+v, want only older wisp after CreatedBefore then Limit", got)
	}
}

func TestBdStoreListBothTiersMessageUnionsEphemeralQueryWithoutTierFiltering(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		full := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, full)
		callsMu.Unlock()
		if strings.HasPrefix(full, "bd query ") {
			return []byte(`[]`), nil
		}
		if strings.HasPrefix(full, "bd list ") {
			return []byte(`[{"id":"bd-msg","title":"message","status":"open","issue_type":"message","assignee":"mayor","created_at":"2026-05-01T00:00:00Z","ephemeral":true}]`), nil
		}
		return nil, fmt.Errorf("unexpected: %s", full)
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Type: "message", Status: "open", TierMode: beads.TierBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d runner calls, want 2: %v", len(calls), calls)
	}
	if strings.Contains(calls[0], "--include-templates") {
		t.Fatalf("bd list command = %q, message TierBoth fast path must not include template rows", calls[0])
	}
	if len(got) != 1 || got[0].ID != "bd-msg" || !got[0].Ephemeral {
		t.Fatalf("got = %+v, want TierBoth bd message row bd-msg with Ephemeral=true", got)
	}
}

func TestBdStoreListAssigneesSingleUsesAssigneeFlag(t *testing.T) {
	var gotCmd string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd = name + " " + strings.Join(args, " ")
		return []byte(`[{"id":"bd-route-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:00Z"}]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Assignees: []string{"route-a"}, Type: "message", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotCmd, "--assignee=route-a") {
		t.Fatalf("cmd = %q, want single Assignees value mapped to --assignee", gotCmd)
	}
	if len(got) != 1 || got[0].ID != "bd-route-a" {
		t.Fatalf("got = %+v, want bd-route-a", got)
	}
}

// TestBdStoreListAssigneesMultipleFansOutPerAssignee pins GH#7794's fix: two
// or more Assignees used to clear the predicate and scan every row of the
// type (one deployment measured ~1,300 rows per multi-route inbox read).
// Each distinct Assignees value now gets its own predicated
// `bd list --assignee=X` read instead. Sort is explicit (SortCreatedDesc, not the default) so the
// combined limit below proves a real cross-assignee merge, not just
// whichever assignee happens to be listed first in query.Assignees:
// route-b's row is newer than route-a's, so it must win the cut even though
// route-a is read first.
func TestBdStoreListAssigneesMultipleFansOutPerAssignee(t *testing.T) {
	// The fanned-out reads run concurrently, so the runner records under a
	// lock and reports a bad command as an error (t.Fatalf must not run off
	// the test goroutine).
	var (
		callsMu sync.Mutex
		calls   []string
	)
	rows := map[string]string{
		"route-a": `{"id":"bd-route-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:01Z"}`,
		"route-b": `{"id":"bd-route-b","title":"message","status":"open","issue_type":"message","assignee":"route-b","created_at":"2026-05-01T00:00:02Z"}`,
	}
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, gotCmd)
		callsMu.Unlock()
		if strings.Contains(gotCmd, "assignee=route-c") {
			t.Errorf("cmd = %q, a route not asked for must not be queried", gotCmd)
			return nil, fmt.Errorf("unexpected route-c read: %s", gotCmd)
		}
		if !strings.Contains(gotCmd, "--limit 0") {
			t.Errorf("cmd = %q, want each fanned-out read unlimited before the combined client limit", gotCmd)
		}
		if !strings.Contains(gotCmd, "--status=open") || !strings.Contains(gotCmd, "--type=message") {
			t.Errorf("cmd = %q, want each fanned-out read to keep the query's --status and --type", gotCmd)
		}
		for route, row := range rows {
			if strings.Contains(gotCmd, "--assignee="+route) {
				return []byte("[" + row + "]"), nil
			}
		}
		t.Errorf("cmd = %q, want exactly one --assignee=<route> per Assignees value", gotCmd)
		return nil, fmt.Errorf("unexpected command: %s", gotCmd)
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Assignees: []string{"route-a", "route-b"},
		Type:      "message",
		Status:    "open",
		Sort:      beads.SortCreatedDesc,
		Limit:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %v, want exactly 2 (one bd list per Assignees value)", calls)
	}
	if len(got) != 1 || got[0].ID != "bd-route-b" {
		t.Fatalf("got = %+v, want bd-route-b: newer, so it must win the combined limit despite being read second", got)
	}
}

// TestBdStoreListAssigneesFanOutNormalizesTheSet pins that the fan-out reads
// the set nativeListFanOutAssignees picks for NativeDoltStore's plan: a
// repeated assignee is read once, and an empty entry ("unassigned", which
// --assignee cannot say) keeps the single unpredicated read.
func TestBdStoreListAssigneesFanOutNormalizesTheSet(t *testing.T) {
	const (
		unassigned = `{"id":"bd-unassigned","title":"message","status":"open","issue_type":"message","created_at":"2026-05-01T00:00:00Z"}`
		routeA     = `{"id":"bd-route-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:01Z"}`
		routeC     = `{"id":"bd-route-c","title":"message","status":"open","issue_type":"message","assignee":"route-c","created_at":"2026-05-01T00:00:02Z"}`
	)
	// runner answers like bd list: route-a's row for --assignee=route-a, and
	// every row of the type for a read with no --assignee.
	runner := func(calls *[]string) beads.CommandRunner {
		return func(_, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			*calls = append(*calls, cmd)
			if strings.Contains(cmd, "--assignee=route-a") {
				return []byte("[" + routeA + "]"), nil
			}
			if strings.Contains(cmd, "--assignee=") {
				return nil, fmt.Errorf("unexpected assignee read: %s", cmd)
			}
			return []byte("[" + unassigned + "," + routeA + "," + routeC + "]"), nil
		}
	}

	t.Run("repeated assignee is read once", func(t *testing.T) {
		var calls []string
		s := beads.NewBdStore("/city", runner(&calls))
		got, err := s.List(beads.ListQuery{Assignees: []string{"route-a", "route-a"}, Type: "message", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || !strings.Contains(calls[0], "--assignee=route-a") {
			t.Fatalf("calls = %v, want one bd list --assignee=route-a", calls)
		}
		if ids := beadIDs(got); !reflect.DeepEqual(ids, []string{"bd-route-a"}) {
			t.Fatalf("got ids %v, want [bd-route-a] once", ids)
		}
	})

	t.Run("empty entry keeps the single read", func(t *testing.T) {
		var calls []string
		s := beads.NewBdStore("/city", runner(&calls))
		got, err := s.List(beads.ListQuery{Assignees: []string{"", "route-a"}, Type: "message", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || strings.Contains(calls[0], "--assignee=") || !strings.Contains(calls[0], "--limit 0") {
			t.Fatalf("calls = %v, want one unpredicated bd list --limit 0: --assignee cannot ask for unassigned rows", calls)
		}
		if ids := beadIDs(got); !reflect.DeepEqual(ids, []string{"bd-unassigned", "bd-route-a"}) {
			t.Fatalf("got ids %v, want [bd-unassigned bd-route-a]", ids)
		}
	})
}

// TestBdStoreListAssigneesFanOutUnionsByID pins the union. The reads are
// several snapshots, so a bead reassigned from route-a to route-b between them
// can come back from both; it is returned once, as the first read saw it.
func TestBdStoreListAssigneesFanOutUnionsByID(t *testing.T) {
	runner := func(_, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		for _, route := range []string{"route-a", "route-b"} {
			if strings.Contains(cmd, "--assignee="+route) {
				return []byte(`[{"id":"bd-moved","title":"message","status":"open","issue_type":"message","assignee":"` + route + `","created_at":"2026-05-01T00:00:01Z"}]`), nil
			}
		}
		return nil, fmt.Errorf("unexpected command: %s", cmd)
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Assignees: []string{"route-a", "route-b"}, Type: "message", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "bd-moved" || got[0].Assignee != "route-a" {
		t.Fatalf("got = %+v, want bd-moved once, as the route-a read returned it", got)
	}
}

// TestBdStoreListAssigneesFanOutKeepsBdDefaultOrder pins the SortDefault
// union. bd list answers in priority, then newest-first, then id order, and a
// Limit on the single scan this fan-out replaces kept that order's prefix. The
// union is put back into that order, so route-b's newer row outranks route-a's
// older one of the same priority although route-a is read first.
func TestBdStoreListAssigneesFanOutKeepsBdDefaultOrder(t *testing.T) {
	runner := func(_, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(cmd, "--assignee=route-a"):
			return []byte(`[
				{"id":"bd-a-urgent","title":"message","status":"open","issue_type":"message","assignee":"route-a","priority":0,"created_at":"2026-05-01T00:00:00Z"},
				{"id":"bd-a-old","title":"message","status":"open","issue_type":"message","assignee":"route-a","priority":2,"created_at":"2026-05-01T00:00:01Z"}
			]`), nil
		case strings.Contains(cmd, "--assignee=route-b"):
			return []byte(`[{"id":"bd-b-new","title":"message","status":"open","issue_type":"message","assignee":"route-b","priority":2,"created_at":"2026-05-01T00:00:03Z"}]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", cmd)
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Assignees: []string{"route-a", "route-b"}, Type: "message", Status: "open", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if ids := beadIDs(got); !reflect.DeepEqual(ids, []string{"bd-a-urgent", "bd-b-new"}) {
		t.Fatalf("got ids %v, want [bd-a-urgent bd-b-new]: the first two rows of the single scan, in bd's default order", ids)
	}
}

// TestBdStoreListAssigneesFanOutReturnsPartialResults pins bd list's partial
// contract across the fan-out, as TestBdStoreListReturnsPartialResultsOnCorruptEntries
// pins it for one read: a row parseIssuesTolerant drops from any one read
// marks the whole answer partial, and an answer with no surviving row is an
// error rather than an empty success.
func TestBdStoreListAssigneesFanOutReturnsPartialResults(t *testing.T) {
	const (
		routeA  = `{"id":"bd-route-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:01Z"}`
		routeB  = `{"id":"bd-route-b","title":"message","status":"open","issue_type":"message","assignee":"route-b","created_at":"2026-05-01T00:00:02Z"}`
		corrupt = `{"id":"bd-corrupt","title":"message","status":"open","issue_type":"message","assignee":"route-b","created_at":"not-a-time"}`
	)
	runner := func(answers map[string]string) beads.CommandRunner {
		return func(_, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			for route, out := range answers {
				if strings.Contains(cmd, "--assignee="+route) {
					return []byte(out), nil
				}
			}
			return nil, fmt.Errorf("unexpected command: %s", cmd)
		}
	}
	query := beads.ListQuery{Assignees: []string{"route-a", "route-b"}, Type: "message", Status: "open", Sort: beads.SortCreatedAsc}

	t.Run("surviving rows come back marked partial", func(t *testing.T) {
		s := beads.NewBdStore("/city", runner(map[string]string{
			"route-a": "[" + routeA + "]",
			"route-b": "[" + routeB + "," + corrupt + "]",
		}))
		got, err := s.List(query)
		var partial *beads.PartialResultError
		if !errors.As(err, &partial) || partial.Op != "bd list" {
			t.Fatalf("err = %v, want a bd list *beads.PartialResultError: route-b's read dropped a row", err)
		}
		if ids := beadIDs(got); !reflect.DeepEqual(ids, []string{"bd-route-a", "bd-route-b"}) {
			t.Fatalf("got ids %v, want both surviving rows [bd-route-a bd-route-b]", ids)
		}
	})

	t.Run("no surviving row is an error", func(t *testing.T) {
		s := beads.NewBdStore("/city", runner(map[string]string{
			"route-a": "[]",
			"route-b": "[" + corrupt + "]",
		}))
		got, err := s.List(query)
		var partial *beads.PartialResultError
		if err == nil || errors.As(err, &partial) {
			t.Fatalf("List() = %+v, %v; want a hard error: the reads' only row was dropped", got, err)
		}
	})
}

// fanOutHoldRunner answers `bd list --assignee=<route>` for routes, one row
// per route, and holds every such read until release is closed. inFlight
// counts the reads holding now and peak the most that ever held at once.
func fanOutHoldRunner(routes []string, release <-chan struct{}, inFlight, peak *atomic.Int32) beads.CommandRunner {
	return func(_, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		route := ""
		for _, r := range routes {
			if strings.Contains(cmd, "--assignee="+r+" ") {
				route = r
				break
			}
		}
		if route == "" {
			return nil, fmt.Errorf("unexpected command: %s", cmd)
		}
		now := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			old := peak.Load()
			if now <= old || peak.CompareAndSwap(old, now) {
				break
			}
		}
		<-release
		return []byte(`[{"id":"bd-` + route + `","title":"message","status":"open","issue_type":"message","assignee":"` + route + `","created_at":"2026-05-01T00:00:00Z"}]`), nil
	}
}

// listWithHeldReads runs query against a store whose per-assignee reads all
// hold, waits until every goroutine of the bubble is blocked, and reports how
// many reads were in flight then; it then releases them and returns the List's
// result and the peak number of reads that held at once. It must run inside a
// synctest bubble.
func listWithHeldReads(t *testing.T, query beads.ListQuery) (inFlightWhileHeld int32, peak int32, got []beads.Bead, err error) {
	t.Helper()
	var inFlight, peakReads atomic.Int32
	release := make(chan struct{})
	s := beads.NewBdStore("/city", fanOutHoldRunner(query.Assignees, release, &inFlight, &peakReads))
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, err = s.List(query)
	}()
	synctest.Wait()
	inFlightWhileHeld = inFlight.Load()
	close(release)
	<-done
	return inFlightWhileHeld, peakReads.Load(), got, err
}

// TestBdStoreListAssigneesFanOutReadsConcurrently pins that the per-assignee
// bd list reads of a fanned-out List run at once, not one after another. Each
// read is its own bd subprocess round trip, and a session's own inbox reads
// three routes (id, alias, session name) on every `gc mail check --inject` and
// `gc prime --hook`: read in series they put two extra round trips on each
// hook's critical path (ga-59slarrd). With every read held, all three must be
// in flight before any returns.
func TestBdStoreListAssigneesFanOutReadsConcurrently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		routes := []string{"route-a", "route-b", "route-c"}
		inFlight, _, got, err := listWithHeldReads(t, beads.ListQuery{Assignees: routes, Type: "message", Status: "open", Sort: beads.SortCreatedAsc})
		if inFlight != int32(len(routes)) {
			t.Errorf("with every read held, %d of the %d per-assignee bd list reads were in flight; want all of them: the fan-out must not wait for one read before it starts the next", inFlight, len(routes))
		}
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if ids := beadIDs(got); !reflect.DeepEqual(ids, []string{"bd-route-a", "bd-route-b", "bd-route-c"}) {
			t.Fatalf("got ids %v, want one row per route [bd-route-a bd-route-b bd-route-c]", ids)
		}
	})
}

// TestBdStoreListAssigneesFanOutBoundsConcurrentReads pins the bound on that
// concurrency: a mailbox with a long alias history reads more routes than
// BdListAssigneeFanOutLimitForTest, and exactly that many of its bd list reads
// are in flight while they hold — not one more, so one read cannot fork a bd
// subprocess per route, and not one fewer — and the rest still run once slots
// free.
func TestBdStoreListAssigneesFanOutBoundsConcurrentReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limit := int32(beads.BdListAssigneeFanOutLimitForTest)
		routes := make([]string, limit+2)
		for i := range routes {
			routes[i] = fmt.Sprintf("route-%d", i)
		}
		inFlight, peak, got, err := listWithHeldReads(t, beads.ListQuery{Assignees: routes, Type: "message", Status: "open"})
		if inFlight != limit {
			t.Errorf("with every read held, %d bd list reads were in flight; want exactly the limit %d", inFlight, limit)
		}
		if peak != limit {
			t.Errorf("peak concurrent bd list reads = %d, want exactly the limit %d", peak, limit)
		}
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if len(got) != len(routes) {
			t.Fatalf("got %d rows, want one per route (%d)", len(got), len(routes))
		}
	})
}

// TestBdStoreListAssigneesFanOutCombinesInAssigneeOrder pins that the
// concurrent reads are combined in Assignees order, not in the order they
// finish: route-a's read returns only after route-b's has, and still the union
// keeps route-a's copy of a bead both returned, and of two failed reads the
// List reports route-a's error.
func TestBdStoreListAssigneesFanOutCombinesInAssigneeOrder(t *testing.T) {
	// runner answers route-b at once and route-a only after route-b's answer
	// is out. The 10s fallback lets a fan-out that reads one assignee at a
	// time return too; in the synctest bubble it costs no wall time.
	runner := func(answer func(route string) ([]byte, error)) beads.CommandRunner {
		bDone := make(chan struct{})
		var bOnce sync.Once
		return func(_, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch {
			case strings.Contains(cmd, "--assignee=route-b"):
				defer bOnce.Do(func() { close(bDone) })
				return answer("route-b")
			case strings.Contains(cmd, "--assignee=route-a"):
				select {
				case <-bDone:
				case <-time.After(10 * time.Second):
				}
				return answer("route-a")
			}
			return nil, fmt.Errorf("unexpected command: %s", cmd)
		}
	}
	query := beads.ListQuery{Assignees: []string{"route-a", "route-b"}, Type: "message", Status: "open"}

	t.Run("union keeps the first assignee's copy", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := beads.NewBdStore("/city", runner(func(route string) ([]byte, error) {
				return []byte(`[{"id":"bd-moved","title":"message","status":"open","issue_type":"message","assignee":"` + route + `","created_at":"2026-05-01T00:00:01Z"}]`), nil
			}))
			got, err := s.List(query)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].ID != "bd-moved" || got[0].Assignee != "route-a" {
				t.Fatalf("got = %+v, want bd-moved once, as the route-a read returned it although it finished last", got)
			}
		})
	})

	t.Run("first assignee's error wins", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := beads.NewBdStore("/city", runner(func(route string) ([]byte, error) {
				return nil, fmt.Errorf("%s read failed", route)
			}))
			got, err := s.List(query)
			if err == nil || !strings.Contains(err.Error(), "route-a read failed") {
				t.Fatalf("List() = %+v, %v; want route-a's error, the first in Assignees order", got, err)
			}
		})
	})

	t.Run("a later assignee's error still fails the List", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := beads.NewBdStore("/city", runner(func(route string) ([]byte, error) {
				if route == "route-b" {
					return nil, fmt.Errorf("route-b read failed")
				}
				return []byte(`[{"id":"bd-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:01Z"}]`), nil
			}))
			got, err := s.List(query)
			if err == nil || !strings.Contains(err.Error(), "route-b read failed") || got != nil {
				t.Fatalf("List() = %+v, %v; want no rows and route-b's error: a hard error from any one read fails the whole List", got, err)
			}
		})
	})
}

// TestBdStoreListBothTiersAssigneesMultipleFansOutTheListLegOnly pins both
// legs of a multi-assignee TierBoth read, the shape of a multi-route mail
// inbox. The bd list leg fans out to one --assignee read per route; the
// listEphemeral bd query leg still carries no assignee clause and reads every
// open ephemeral message, the part of GH#7794 the fan-out does not fix.
func TestBdStoreListBothTiersAssigneesMultipleFansOutTheListLegOnly(t *testing.T) {
	// Both legs, and the bd list leg's per-route reads, run concurrently: the
	// runner records under a lock, and the reads are compared in sorted order.
	var (
		callsMu               sync.Mutex
		listCalls, queryCalls []string
	)
	runner := func(_, name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		defer callsMu.Unlock()
		switch {
		case strings.HasPrefix(cmd, "bd list "):
			listCalls = append(listCalls, cmd)
			return []byte(`[]`), nil
		case strings.HasPrefix(cmd, "bd query "):
			queryCalls = append(queryCalls, cmd)
			return []byte(`[
				{"id":"bd-wisp-c","title":"message","status":"open","issue_type":"message","assignee":"route-c","created_at":"2026-05-01T00:00:00Z","ephemeral":true},
				{"id":"bd-wisp-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:01Z","ephemeral":true}
			]`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", cmd)
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Assignees: []string{"route-a", "route-b"},
		Type:      "message",
		Status:    "open",
		TierMode:  beads.TierBoth,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(listCalls) != 2 {
		t.Fatalf("bd list calls = %v, want one per route", listCalls)
	}
	slices.Sort(listCalls)
	for i, route := range []string{"route-a", "route-b"} {
		if !strings.Contains(listCalls[i], "--assignee="+route) || !strings.Contains(listCalls[i], "--status=open") || !strings.Contains(listCalls[i], "--type=message") {
			t.Fatalf("bd list call %d = %q, want --assignee=%s with the query's --status and --type", i, listCalls[i], route)
		}
	}
	if len(queryCalls) != 1 || strings.Contains(queryCalls[0], "assignee=") || !strings.Contains(queryCalls[0], "--limit 0") {
		t.Fatalf("bd query calls = %v, want one unbounded read with no assignee clause: bd query cannot yet ask for one of several assignees, so GH#7794 stays open for this leg (when it can, update this test and listViaBDList's comment)", queryCalls)
	}
	if ids := beadIDs(got); !reflect.DeepEqual(ids, []string{"bd-wisp-a"}) {
		t.Fatalf("got ids %v, want [bd-wisp-a]: route-c's row is filtered client-side", ids)
	}
}

func TestBdStoreListWispsAssigneesSingleUsesAssigneeClause(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, gotCmd)
		callsMu.Unlock()
		return []byte(`[{"id":"bd-wisp-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:00Z","ephemeral":true}]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Assignees: []string{"route-a"}, Type: "message", Status: "open", TierMode: beads.TierWisps})
	if err != nil {
		t.Fatal(err)
	}
	gotCmd := firstCommandWithPrefix(calls, "bd query ")
	if !strings.Contains(gotCmd, "assignee=route-a") {
		t.Fatalf("cmd = %q, want single Assignees value mapped to query assignee clause", gotCmd)
	}
	if len(got) != 1 || got[0].ID != "bd-wisp-a" {
		t.Fatalf("got = %+v, want bd-wisp-a", got)
	}
}

// TestBdStoreListWispsAssigneesMultipleFallsBackToClientFilter also pins the
// TierWisps carve-out on listViaBDList's fan-out: the runner refuses every
// --assignee flag, so a wisps-tier bd list leg that fanned out fails here.
func TestBdStoreListWispsAssigneesMultipleFallsBackToClientFilter(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		gotCmd := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, gotCmd)
		callsMu.Unlock()
		if strings.Contains(gotCmd, "--assignee=") {
			t.Errorf("cmd = %q, multi-route Assignees must not emit one --assignee", gotCmd)
			return nil, fmt.Errorf("unexpected --assignee read: %s", gotCmd)
		}
		if strings.Contains(gotCmd, "--limit 1") {
			return []byte(`[{"id":"bd-wisp-c","title":"message","status":"open","issue_type":"message","assignee":"route-c","created_at":"2026-05-01T00:00:00Z","ephemeral":true}]`), nil
		}
		return []byte(`[
			{"id":"bd-wisp-c","title":"message","status":"open","issue_type":"message","assignee":"route-c","created_at":"2026-05-01T00:00:00Z","ephemeral":true},
			{"id":"bd-wisp-b","title":"message","status":"open","issue_type":"message","assignee":"route-b","created_at":"2026-05-01T00:00:01Z","ephemeral":true},
			{"id":"bd-wisp-a","title":"message","status":"open","issue_type":"message","assignee":"route-a","created_at":"2026-05-01T00:00:02Z","ephemeral":true}
		]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{
		Assignees: []string{"route-a", "route-b"},
		Type:      "message",
		Status:    "open",
		Limit:     1,
		TierMode:  beads.TierWisps,
	})
	if err != nil {
		t.Fatal(err)
	}
	callsMu.Lock()
	gotCalls := append([]string(nil), calls...)
	callsMu.Unlock()
	if len(gotCalls) == 0 {
		t.Fatal("runner never called")
	}
	for _, c := range gotCalls {
		if !strings.Contains(c, "--limit 0") {
			t.Fatalf("cmd = %q, want unlimited server query before multi-Assignees client filtering", c)
		}
	}
	if len(got) != 1 || got[0].ID != "bd-wisp-b" {
		t.Fatalf("got = %+v, want first matching wisp after client filter", got)
	}
}

func TestBdStoreListIssuesTierDoesNotIssueQuery(t *testing.T) {
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		full := name + " " + strings.Join(args, " ")
		calls = append(calls, full)
		return []byte(`[]`), nil
	}
	s := beads.NewBdStore("/city", runner)
	if _, err := s.List(beads.ListQuery{Label: "order-tracking"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range calls {
		if strings.HasPrefix(c, "bd query ") {
			t.Fatalf("default tier issued bd query: %v", calls)
		}
	}
}

func firstCommandWithPrefix(calls []string, prefix string) string {
	for _, call := range calls {
		if strings.HasPrefix(call, prefix) {
			return call
		}
	}
	return ""
}

func TestBdStoreListBothTiersReturnsWholeReadError(t *testing.T) {
	var callsMu sync.Mutex
	var calls []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		full := name + " " + strings.Join(args, " ")
		callsMu.Lock()
		calls = append(calls, full)
		callsMu.Unlock()
		if strings.Contains(full, "--include-ephemeral") {
			t.Fatalf("bd list command = %q, --include-ephemeral is only valid for bd ready", full)
		}
		return nil, fmt.Errorf("simulated bd list outage")
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{Label: "order-run:o", TierMode: beads.TierBoth})
	if err == nil {
		t.Fatalf("err = nil, want bd list error")
	}
	if beads.IsPartialResult(err) {
		t.Fatalf("err = %v, want whole-read failure, not PartialResultError", err)
	}
	if !strings.Contains(err.Error(), "bd list") {
		t.Fatalf("err = %v, want bd list context", err)
	}
	if got != nil {
		t.Fatalf("got = %+v, want nil rows on whole-read failure", got)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %#v, want bd list and bd query calls", calls)
	}
}

func TestBdStoreListWispAwareTiersTolerateAdaptersWithoutBdQuery(t *testing.T) {
	cases := []struct {
		name string
		tier beads.TierMode
		want string
	}{
		{name: "wisps", tier: beads.TierWisps, want: "bd-no-history"},
		{name: "both", tier: beads.TierBoth, want: "bd-history"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var callsMu sync.Mutex
			var calls []string
			runner := func(_, name string, args ...string) ([]byte, error) {
				full := name + " " + strings.Join(args, " ")
				callsMu.Lock()
				calls = append(calls, full)
				callsMu.Unlock()
				if strings.HasPrefix(full, "bd query ") {
					return nil, fmt.Errorf("bd: unknown subcommand \"query\"")
				}
				return []byte(`[
					{"id":"bd-history","title":"history","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z"},
					{"id":"bd-no-history","title":"no-history","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:01Z","no_history":true}
				]`), nil
			}
			s := beads.NewBdStore("/city", runner)
			got, err := s.List(beads.ListQuery{Status: "open", TierMode: tc.tier})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if firstCommandWithPrefix(calls, "bd query ") == "" {
				t.Fatalf("calls = %#v, want bd query attempt for wisp-aware tier", calls)
			}
			if len(got) == 0 || got[0].ID != tc.want {
				t.Fatalf("got = %+v, want first row %s", got, tc.want)
			}
		})
	}
}

// TestBdStoreListWispsQuotesNonBareQueryValues pins two contracts. The bd list
// leg has no ephemeral-only flag, so wisp reads filter the storage tier
// client-side. The bd query leg sends a value outside the bare-token set as a
// quoted predicate; dropping it would scan every row of that type.
func TestBdStoreListWispsQuotesNonBareQueryValues(t *testing.T) {
	cases := []struct {
		name       string
		query      beads.ListQuery
		want       string
		wantClause string
	}{
		{
			name:       "slash assignee",
			query:      beads.ListQuery{Assignee: "gascity/workflows.codex-max", Type: "message", Status: "open", TierMode: beads.TierWisps},
			want:       "bd-match-assignee",
			wantClause: `assignee="gascity/workflows.codex-max"`,
		},
		{
			name:       "label with space",
			query:      beads.ListQuery{Label: "order tracking", TierMode: beads.TierWisps},
			want:       "bd-match-label",
			wantClause: `label="order tracking"`,
		},
		{
			name:       "type reserved token",
			query:      beads.ListQuery{Type: "or", TierMode: beads.TierWisps},
			want:       "bd-match-type",
			wantClause: `type="or"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var callsMu sync.Mutex
			var calls []string
			runner := func(_, name string, args ...string) ([]byte, error) {
				gotCmd := name + " " + strings.Join(args, " ")
				callsMu.Lock()
				calls = append(calls, gotCmd)
				callsMu.Unlock()
				return []byte(`[
					{"id":"bd-match-assignee","title":"message","status":"open","issue_type":"message","assignee":"gascity/workflows.codex-max","created_at":"2026-05-01T00:00:00Z","ephemeral":true},
					{"id":"bd-match-label","title":"label","status":"open","issue_type":"task","created_at":"2026-05-01T00:00:00Z","ephemeral":true,"labels":["order tracking"]},
					{"id":"bd-match-type","title":"reserved","status":"open","issue_type":"or","created_at":"2026-05-01T00:00:00Z","ephemeral":true},
					{"id":"bd-other","title":"other","status":"open","issue_type":"task","assignee":"someone-else","created_at":"2026-05-01T00:00:00Z","ephemeral":true}
				]`), nil
			}
			s := beads.NewBdStore("/city", runner)
			got, err := s.List(tc.query)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			gotCmd := firstCommandWithPrefix(calls, "bd list ")
			if !strings.Contains(gotCmd, "bd list --json") {
				t.Fatalf("cmd = %q, want wisps bd list", gotCmd)
			}
			if strings.Contains(gotCmd, "--include-ephemeral") {
				t.Fatalf("cmd = %q, bd list does not support --include-ephemeral", gotCmd)
			}
			if !strings.Contains(gotCmd, "--include-templates") {
				t.Fatalf("cmd = %q, want --include-templates for wisp-aware list", gotCmd)
			}
			queryCmd := firstCommandWithPrefix(calls, "bd query ")
			if !strings.Contains(queryCmd, tc.wantClause) {
				t.Fatalf("query cmd = %q, want quoted predicate %s", queryCmd, tc.wantClause)
			}
			if len(got) != 1 || got[0].ID != tc.want {
				t.Fatalf("List() = %+v, want only %s after client filtering", got, tc.want)
			}
		})
	}
}

// --- Read retry ---

func TestBdStoreReadyRetriesOnInvalidConnection(t *testing.T) {
	calls := 0
	goodJSON := []byte(`[{"id":"bd-x","title":"t","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`)
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("begin read tx: invalid connection")
		}
		return goodJSON, nil
	}
	s := beads.NewBdStore("/city", runner)
	got, err := s.Ready()
	if err != nil {
		t.Fatalf("Ready() error = %v, want nil after retry recovered", err)
	}
	if len(got) != 1 {
		t.Fatalf("Ready() returned %d beads, want 1", len(got))
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (1 transient + 1 success)", calls)
	}
}

func TestBdStoreReadyRetryBoundedReturnsErrorAfterExhaustion(t *testing.T) {
	calls := 0
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		return nil, fmt.Errorf("begin read tx: invalid connection")
	}
	s := beads.NewBdStore("/city", runner)
	_, err := s.Ready()
	if err == nil {
		t.Fatal("Ready() error = nil, want error after retries exhausted")
	}
	if calls < 2 {
		t.Fatalf("calls = %d, want >= 2 (retry must be attempted)", calls)
	}
}

// TestIsIssueTypeRefused pins the classifier for a store refusing a type its
// registry does not define, however the store wrapped bd's answer.
func TestIsIssueTypeRefused(t *testing.T) {
	refusal := errors.New(`Error: invalid issue type "session" (valid: bug, feature, task, epic, chore, decision)`)
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"bd's answer", refusal, true},
		{"both tiers, hard", fmt.Errorf("bd list both tiers: bd list: %w", refusal), true},
		{"both tiers, partial", &beads.PartialResultError{Op: "bd list both tiers", Err: fmt.Errorf("bd list: %w", refusal)}, true},
		{"a failed read is not a refusal", errors.New("bd list: dial tcp 127.0.0.1:3307: connect: connection refused"), false},
		{"a timeout is not a refusal", errors.New("timed out after 30s"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := beads.IsIssueTypeRefused(tc.err); got != tc.want {
				t.Fatalf("IsIssueTypeRefused(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

// TestIsTimeoutError pins the narrow timeout classifier used to distinguish a
// store/bd query that ran out of time (a contention signal callers may safely
// relax for idempotent work) from a genuine store-read failure or a plain
// cancellation. Both must NOT be treated as timeouts: a connection failure is a
// real error, and a cancellation is a shutdown signal, not contention.
func TestIsTimeoutError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"bd exec timeout", errors.New("timed out after 30s"), true},
		{"bd list both tiers wisp timeout", fmt.Errorf("bd list both tiers: bd query: %w", errors.New("timed out after 30s")), true},
		{"caller-deadline timeout", errors.New("timed out after 500ms (caller deadline)"), true},
		{"context deadline sentinel", fmt.Errorf("gate: %w", context.DeadlineExceeded), true},
		{"deadline exceeded text", errors.New("context deadline exceeded"), true},
		{"partial result wrapping timeout", &beads.PartialResultError{Op: "bd list both tiers", Err: errors.New("bd query: timed out after 30s")}, true},
		{"context canceled is NOT a timeout", fmt.Errorf("gate: %w", context.Canceled), false},
		{"genuine store read failure", errors.New("dolt: read failed"), false},
		{"connection reset is NOT a timeout", errors.New("connection reset by peer"), false},

		// A chain mixing a timeout leaf with a hard-failure leaf reports TRUE.
		// This is a deliberate, reviewed decision, not an accident of substring
		// matching, and it is pinned here so a later "tightening" to
		// all-leaves-must-be-timeout cannot silently reintroduce the vp-gprv
		// starvation. The only join that reaches the gate carrying a timeout leaf
		// is mergeListTierResults, which fires ONLY when both list tiers fail —
		// i.e. worse store contention than the single-tier failure that starved
		// code-review-gate in the first place. Failing CLOSED there would starve
		// an idempotent order at exactly the moment relaxing it matters most, and
		// would make this classifier stricter than isBdAmbiguousWriteError, which
		// already groups "timed out after" and "connection reset" as one transient
		// family. Both leaf orderings are pinned because errors.Join flattens to
		// newline-joined text and the guarantee must not depend on leaf order.
		{"join of timeout and hard failure is a contention timeout", errors.Join(errors.New("timed out after 30s"), errors.New("dolt: read failed")), true},
		{"join with the hard failure first is still a contention timeout", errors.Join(errors.New("dolt: read failed"), errors.New("timed out after 30s")), true},
		// Negative control: a join carrying NO timeout leaf must stay false, so
		// the two cases above pin "a timeout leaf is present", not "any join".
		{"join of two hard failures is NOT a timeout", errors.Join(errors.New("dolt: read failed"), errors.New("connection reset by peer")), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := beads.IsTimeoutError(tc.err); got != tc.want {
				t.Errorf("IsTimeoutError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestBdStoreReclaimStaleReturnsPreviousOwner covers ga-7rj87d FR2: the
// reclaim call must be scoped to exactly the one candidate ID (bd reclaim
// --id <id>), not a bare sweep, and must surface the previous owner so the
// caller can report it on the hook.claim.reclaimed_stale event (FR5).
func TestBdStoreReclaimStaleReturnsPreviousOwner(t *testing.T) {
	var gotArgs []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			t.Fatalf("name = %q, want bd", name)
		}
		gotArgs = append([]string(nil), args...)
		return []byte(`{"reclaimed":[{"id":"bd-42","previous_owner":"worker-1"}],"count":1,"scoped":true}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	reclaimed, previousOwner, err := s.ReclaimStale("bd-42")
	if err != nil {
		t.Fatal(err)
	}
	if !reclaimed {
		t.Fatal("ReclaimStale reclaimed = false, want true")
	}
	if previousOwner != "worker-1" {
		t.Fatalf("previousOwner = %q, want worker-1", previousOwner)
	}
	if got := strings.Join(gotArgs, " "); got != "reclaim --id bd-42 --json" {
		t.Fatalf("args = %q, want scoped single-id reclaim args", got)
	}
}

// TestBdStoreReclaimStaleReportsNothingReclaimed covers ga-7rj87d FR4: when
// bd reclaim reports nothing reclaimed for the scoped id, ReclaimStale must
// report false without error so the caller leaves the candidate untouched.
func TestBdStoreReclaimStaleReportsNothingReclaimed(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`{"reclaimed":[],"count":0,"scoped":true}`), nil
	}
	s := beads.NewBdStore("/city", runner)
	reclaimed, previousOwner, err := s.ReclaimStale("bd-42")
	if err != nil {
		t.Fatal(err)
	}
	if reclaimed {
		t.Fatalf("ReclaimStale reclaimed = true, want false; previousOwner=%q", previousOwner)
	}
}

// bd stores the reason given to `bd close --reason` in its close_reason column
// and returns it from show and list; BdStore must carry it onto Bead
// (gastownhall/gascity#2663).
func TestBdStoreGetReadsCloseReason(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd show --json -- bd-closed`: {
			out: []byte(`[{"id":"bd-closed","title":"done","status":"closed","issue_type":"task","created_at":"2025-01-15T10:30:00Z","close_reason":"fixed in commit abc123; tests pass"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	b, err := s.Get("bd-closed")
	if err != nil {
		t.Fatal(err)
	}
	if b.CloseReason != "fixed in commit abc123; tests pass" {
		t.Errorf("CloseReason = %q, want %q", b.CloseReason, "fixed in commit abc123; tests pass")
	}
}

func TestBdStoreListReadsCloseReason(t *testing.T) {
	runner := fakeRunner(map[string]struct {
		out []byte
		err error
	}{
		`bd list --json --all --include-infra --include-gates --limit 0`: {
			out: []byte(`[{"id":"bd-open","title":"open","status":"open","issue_type":"task","created_at":"2025-01-15T10:30:00Z"},{"id":"bd-closed","title":"done","status":"closed","issue_type":"task","created_at":"2025-01-15T10:31:00Z","close_reason":"superseded by bd-open"}]`),
		},
	})
	s := beads.NewBdStore("/city", runner)
	got, err := s.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, b := range got {
		reasons[b.ID] = b.CloseReason
	}
	if reasons["bd-closed"] != "superseded by bd-open" {
		t.Errorf("bd-closed CloseReason = %q, want %q", reasons["bd-closed"], "superseded by bd-open")
	}
	if reasons["bd-open"] != "" {
		t.Errorf("bd-open CloseReason = %q, want empty", reasons["bd-open"])
	}
}

// TestBdStoreCloseNotificationConformance runs the close-notification contract
// through a CachingStore over a BdStore driving a fake bd, so bd's row shapes
// (JSON rows, show/list refreshes, close --reason forwarding) are covered.
func TestBdStoreCloseNotificationConformance(t *testing.T) {
	beadstest.RunCloseNotificationTests(t, func(*testing.T) beads.Store {
		return beadstest.NewFakeBd().NewBdStore()
	})
}

// TestBdStoreReportsNoGuardedBatches pins that BdStore is not a guarded
// batcher: bd has no CLI behind the native batch applier, so a caller that
// needs atomic guarded batches must refuse a bd-backed store at startup
// rather than discover the gap at its first write. Wrapping it in a cache
// does not manufacture the capability either.
func TestBdStoreReportsNoGuardedBatches(t *testing.T) {
	store := beads.NewBdStore("/city", fakeRunner(nil))
	if batcher, ok := beads.GuardedBatcherFor(store); ok {
		t.Fatalf("GuardedBatcherFor(BdStore) = (%T, true), want no capability", batcher)
	}
	if batcher, ok := beads.GuardedBatcherFor(beads.NewCachingStoreForTest(store, nil)); ok {
		t.Fatalf("GuardedBatcherFor(CachingStore over BdStore) = (%T, true), want no capability", batcher)
	}
}

// staleProjectionBd fakes a bd whose writes exit 0 but whose reads can lag
// them, the shape behind a session close that answered 500 while the close had
// landed: `bd close` drops the row's metadata (as in dolt-server mode) and the
// post-close `bd update` that re-asserts it exits 0 without a read showing it.
// hidePreClose makes the pre-close update read back stale instead.
type staleProjectionBd struct {
	mu            sync.Mutex
	closed        bool
	metadata      map[string]string
	hidePreClose  bool
	failPostClose bool
	updates       int
}

func (f *staleProjectionBd) run(_, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch args[0] {
	case "show":
		status := "open"
		if f.closed {
			status = "closed"
		}
		return []byte(fmt.Sprintf(`[{"id":"bd-7","title":"before","status":%q,"issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":%s}]`,
			status, mustJSONPlain(f.metadata))), nil
	case "close":
		f.closed = true
		f.metadata = map[string]string{}
		return []byte(`[{"id":"bd-7","status":"closed"}]`), nil
	case "update":
		f.updates++
		postClose := strings.Contains(strings.Join(args, " "), "--status closed")
		if postClose && f.failPostClose {
			return nil, errors.New("exit status 1: Error updating bd-7: disk full")
		}
		if postClose || f.hidePreClose {
			return []byte(`[{"id":"bd-7"}]`), nil // exit 0; no read shows it
		}
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "--set-metadata" {
				k, v, _ := strings.Cut(args[i+1], "=")
				f.metadata[k] = v
			}
		}
		return []byte(`[{"id":"bd-7"}]`), nil
	}
	return nil, fmt.Errorf("unexpected command: bd %s", strings.Join(args, " "))
}

func mustJSONPlain(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func runStaleProjectionCloseTx(f *staleProjectionBd) error {
	s := beads.NewBdStore("/city", f.run)
	s.SetTxProjectionTimeoutForTest(200 * time.Millisecond)
	return s.Tx("close", func(tx beads.Tx) error {
		if err := tx.SetMetadataBatch("bd-7", map[string]string{"tx": "applied"}); err != nil {
			return err
		}
		return tx.Close("bd-7")
	})
}

// TestBdStoreTxUnconfirmedPostCloseUpdateIsWriteUnconfirmed: a staged
// close whose writes all exited 0, but whose last update never read back,
// reports ErrWriteUnconfirmed rather than a bare deadline, so a caller can tell
// "committed, not confirmed" from "failed". The close itself ran.
func TestBdStoreTxUnconfirmedPostCloseUpdateIsWriteUnconfirmed(t *testing.T) {
	f := &staleProjectionBd{metadata: map[string]string{}}
	err := runStaleProjectionCloseTx(f)
	if !errors.Is(err, beads.ErrWriteUnconfirmed) {
		t.Fatalf("Tx error = %v, want ErrWriteUnconfirmed", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Tx error = %v, want it to keep the deadline cause", err)
	}
	if !f.closed {
		t.Fatal("bd close did not run, want the close applied before the unconfirmed update")
	}
}

// TestBdStoreTxUnconfirmedPreCloseUpdateStopsBeforeTheClose: an update that
// never reads back before the close is also unconfirmed, and the Tx stops
// there: the close does not run on an unconfirmed row.
func TestBdStoreTxUnconfirmedPreCloseUpdateStopsBeforeTheClose(t *testing.T) {
	f := &staleProjectionBd{metadata: map[string]string{}, hidePreClose: true}
	err := runStaleProjectionCloseTx(f)
	if !errors.Is(err, beads.ErrWriteUnconfirmed) {
		t.Fatalf("Tx error = %v, want ErrWriteUnconfirmed", err)
	}
	if f.closed {
		t.Fatal("bd close ran after an unconfirmed update, want the Tx to stop before it")
	}
}

// TestBdStoreTxFailedUpdateIsNotWriteUnconfirmed: an update bd refused is a
// failed write, never an unconfirmed one.
func TestBdStoreTxFailedUpdateIsNotWriteUnconfirmed(t *testing.T) {
	f := &staleProjectionBd{metadata: map[string]string{}, failPostClose: true}
	err := runStaleProjectionCloseTx(f)
	if err == nil {
		t.Fatal("Tx error = nil, want the refused update's error")
	}
	if errors.Is(err, beads.ErrWriteUnconfirmed) {
		t.Fatalf("Tx error = %v, want a failed write, not ErrWriteUnconfirmed", err)
	}
}

// bdNotClaimableRefusal is bd's verbatim stderr, as the exec runner folds it
// into the error, for `bd update <id> --claim --json` refused because the
// bead's status is not claimable. verb is "updating" on bd's direct update path
// and "claiming" on its proxied-server path.
func bdNotClaimableRefusal(verb, id, status string) error {
	label := "Error updating"
	if verb == "claiming" {
		label = "Error claiming"
	}
	return fmt.Errorf("exit status 1: %s %s: issue not claimable: status %s\n"+
		`{"error":"1 of 1 issues failed to update","failed":[{"id":%q,"error":"%s issue: issue not claimable: status %s"}],"schema_version":1}`,
		label, id, status, id, verb, status)
}

// TestBdStoreClaimNotClaimableRefusalReturnsFalse pins bd's status refusal as a
// claim this caller did not win. bd refuses `update --claim` with "issue not
// claimable: status <status>" when the bead was closed, deferred or set blocked
// after the caller read it as ready. Like another actor holding the bead, that
// refusal wrote nothing and leaves nothing for this caller to resolve, so Claim
// reports ok=false with a nil error, the verdict SQLiteStore.Claim and
// NativeDoltStore.Claim already return for an ineligible status.
func TestBdStoreClaimNotClaimableRefusalReturnsFalse(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"closed, direct update path", bdNotClaimableRefusal("updating", "bd-42", "closed")},
		{"deferred, direct update path", bdNotClaimableRefusal("updating", "bd-42", "deferred")},
		{"blocked status, proxied server path", bdNotClaimableRefusal("claiming", "bd-42", "blocked")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(_, _ string, _ ...string) ([]byte, error) { return nil, tc.err }
			claimed, ok, err := beads.NewBdStore("/city", runner).Claim("bd-42")
			if err != nil {
				t.Fatalf("Claim error = %v, want nil: a status refusal is a claim not won, not a failed write", err)
			}
			if ok {
				t.Fatalf("Claim ok = true, want false; claimed=%+v", claimed)
			}
		})
	}
}

// bdClaimBlockedRefusal is what bd 1.5 prints for `bd update <id> --claim
// --json` when the issue still has a live local blocker (beads #8360): the
// lifecycle's ErrClaimBlocked refusal with the --force hint on stderr, and
// the same text in the --json failure envelope. Nothing was written.
func bdClaimBlockedRefusal(id, blocker string) error {
	text := fmt.Sprintf("cannot claim blocked issue: %s is blocked by [%s] (use --force to override)", id, blocker)
	return fmt.Errorf("exit status 1: %s\n"+
		`{"error":"1 of 1 issues failed to update","failed":[{"id":%q,"error":%q}],"schema_version":1}`,
		text, id, text)
}

// TestBdStoreClaimBlockedRefusalReturnsFalse pins bd 1.5's refusal to claim an
// issue with a live local blocker as a claim this caller did not win: like a
// status refusal, it wrote nothing and leaves nothing to resolve. Before, it
// came back as an error, so gc hook --claim logged a failed claim for a fresh
// candidate and stopped (exit 1) on a ready assignment.
func TestBdStoreClaimBlockedRefusalReturnsFalse(t *testing.T) {
	runner := func(_, _ string, _ ...string) ([]byte, error) { return nil, bdClaimBlockedRefusal("bd-42", "bd-41") }
	claimed, ok, err := beads.NewBdStore("/city", runner).Claim("bd-42")
	if err != nil {
		t.Fatalf("Claim error = %v, want nil: a blocked refusal is a claim not won, not a failed write", err)
	}
	if ok {
		t.Fatalf("Claim ok = true, want false; claimed=%+v", claimed)
	}
	if !beads.IsBdClaimConflictText("cannot claim blocked issue: bd-42 is blocked by [bd-41] (use --force to override)") {
		t.Fatal("IsBdClaimConflictText does not recognize bd 1.5's blocked-claim refusal")
	}
}

// TestBdStoreClaimNonRefusalFailureStaysAnError keeps the false verdict to bd's
// refusals: a claim that failed for any other reason is still an error.
func TestBdStoreClaimNonRefusalFailureStaysAnError(t *testing.T) {
	for _, tc := range []struct{ name, err string }{
		{name: "a read-only table", err: "exit status 1: Error updating bd-42: updating: table is read only"},
		// bd's external-dependency guard refuses a claim with ErrCloseBlocked,
		// which --force cannot waive: not the bead's own state, so it stays an
		// error, and it pins the edge of the blocked-claim match.
		{name: "an external dependency", err: "exit status 1: Error updating bd-42: cannot close blocked issue: bd-42 is blocked by [external:proj:cap]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(_, _ string, _ ...string) ([]byte, error) { return nil, errors.New(tc.err) }
			_, ok, err := beads.NewBdStore("/city", runner).Claim("bd-42")
			if err == nil || ok {
				t.Fatalf("Claim = (ok=%v, err=%v), want an error for a failure that is not a claim refusal", ok, err)
			}
		})
	}
}
