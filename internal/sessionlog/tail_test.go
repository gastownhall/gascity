package sessionlog

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractTailMetaBasic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	// Build a minimal JSONL with an assistant message containing model + usage.
	lines := []map[string]any{
		{
			"type":    "user",
			"message": map[string]any{"role": "user", "content": "hello"},
		},
		{
			"type": "assistant",
			"message": map[string]any{
				"role":  "assistant",
				"model": "claude-opus-4-5-20251101",
				"usage": map[string]any{
					"input_tokens":                10000,
					"cache_read_input_tokens":     5000,
					"cache_creation_input_tokens": 2000,
				},
			},
		},
	}

	writeTailJSONL(t, path, lines)

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	if meta.Model != "claude-opus-4-5-20251101" {
		t.Errorf("Model = %q, want %q", meta.Model, "claude-opus-4-5-20251101")
	}
	if meta.ContextUsage == nil {
		t.Fatal("expected non-nil ContextUsage")
	}
	if meta.ContextUsage.InputTokens != 17000 {
		t.Errorf("InputTokens = %d, want 17000", meta.ContextUsage.InputTokens)
	}
	if meta.ContextUsage.ContextWindow != 200_000 {
		t.Errorf("ContextWindow = %d, want 200000", meta.ContextUsage.ContextWindow)
	}
	// 17000/200000 * 100 = 8.5 → int truncation = 8
	if meta.ContextUsage.Percentage != 8 {
		t.Errorf("Percentage = %d, want 8", meta.ContextUsage.Percentage)
	}
}

func TestExtractTailMetaFromSearchPathsRejectsEscapedPath(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "session.jsonl")
	writeTailJSONL(t, outside, []map[string]any{{
		"type":    "assistant",
		"message": map[string]any{"model": "claude-opus-4-5-20251101"},
	}})

	if _, err := ExtractTailMetaFromSearchPaths([]string{root}, outside); err == nil {
		t.Fatal("ExtractTailMetaFromSearchPaths outside root = nil error, want rejection")
	}
}

func TestExtractTailMetaWithCompaction(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	// Compaction boundaries are in the file but should NOT affect context
	// usage — the post-compaction assistant usage already reflects the
	// current context window content.
	lines := []map[string]any{
		{
			"type":    "system",
			"subtype": "compact_boundary",
			"compactMetadata": map[string]any{
				"trigger":   "auto",
				"preTokens": 50000,
			},
		},
		{
			"type": "assistant",
			"message": map[string]any{
				"role":  "assistant",
				"model": "claude-sonnet-4-5-20251101",
				"usage": map[string]any{
					"input_tokens":                30000,
					"cache_read_input_tokens":     10000,
					"cache_creation_input_tokens": 0,
				},
			},
		},
	}

	writeTailJSONL(t, path, lines)

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	// 30000 + 10000 + 0 = 40000 (compaction preTokens NOT added)
	if meta.ContextUsage.InputTokens != 40000 {
		t.Errorf("InputTokens = %d, want 40000", meta.ContextUsage.InputTokens)
	}
	// 40000/200000 * 100 = 20
	if meta.ContextUsage.Percentage != 20 {
		t.Errorf("Percentage = %d, want 20", meta.ContextUsage.Percentage)
	}
}

func TestExtractTailMetaEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.jsonl")
	if err := os.WriteFile(path, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		t.Error("expected nil TailMeta for empty file")
	}
}

func TestExtractTailMetaNoUsage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	lines := []map[string]any{
		{
			"type": "assistant",
			"message": map[string]any{
				"role":  "assistant",
				"model": "claude-opus-4-5-20251101",
			},
		},
	}

	writeTailJSONL(t, path, lines)

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	if meta.Model != "claude-opus-4-5-20251101" {
		t.Errorf("Model = %q, want expected model", meta.Model)
	}
	if meta.ContextUsage != nil {
		t.Error("expected nil ContextUsage when no usage data")
	}
}

func TestExtractTailMetaUnknownModel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	lines := []map[string]any{
		{
			"type": "assistant",
			"message": map[string]any{
				"role":  "assistant",
				"model": "unknown-model-xyz",
				"usage": map[string]any{
					"input_tokens": 10000,
				},
			},
		},
	}

	writeTailJSONL(t, path, lines)

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	if meta.Model != "unknown-model-xyz" {
		t.Errorf("Model = %q, want %q", meta.Model, "unknown-model-xyz")
	}
	// Unknown model → no context window → no usage
	if meta.ContextUsage != nil {
		t.Error("expected nil ContextUsage for unknown model")
	}
}

// TestExtractTailMetaToleratesOffFormatTimestamp guards the shared tailEntry
// decoder: model, context and activity must survive a top-level timestamp
// that is not an RFC3339 string, and the entry must not be counted as a
// malformed tail. A strict time.Time field would reject the whole line, and
// this path backs every non-codex provider — the loss would be invisible.
func TestExtractTailMetaToleratesOffFormatTimestamp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	writeTailJSONL(t, path, []map[string]any{
		{
			"type":      "assistant",
			"timestamp": 1770000000, // numeric epoch, not an RFC3339 string
			"message": map[string]any{
				"role":        "assistant",
				"model":       "claude-opus-4-5-20251101",
				"stop_reason": "end_turn",
				"content":     "done",
				"usage":       map[string]any{"input_tokens": 10000},
			},
		},
	})

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	if meta.Model != "claude-opus-4-5-20251101" {
		t.Errorf("Model = %q, want %q", meta.Model, "claude-opus-4-5-20251101")
	}
	if meta.ContextUsage == nil {
		t.Fatal("expected non-nil ContextUsage")
	}
	if meta.ContextUsage.InputTokens != 10000 {
		t.Errorf("InputTokens = %d, want 10000", meta.ContextUsage.InputTokens)
	}
	if meta.Activity != "idle" {
		t.Errorf("Activity = %q, want %q", meta.Activity, "idle")
	}
	if meta.MalformedTail {
		t.Error("MalformedTail = true, want false (an off-format timestamp is not a malformed line)")
	}
}

func TestExtractTailMetaValidUnterminatedTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	content := `{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-5-20251101","usage":{"input_tokens":1000}}}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	if meta.MalformedTail {
		t.Error("expected valid unterminated JSON line to stay unmarked")
	}
}

func TestExtractTailMetaMalformedTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	content := `{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-5-20251101","usage":{"input_tokens":1000}}}` + "\n" +
		`{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-5-20251101"`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	meta, err := ExtractTailMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil {
		t.Fatal("expected non-nil TailMeta")
	}
	if !meta.MalformedTail {
		t.Fatal("expected malformed tail to be marked")
	}
	if meta.Model != "claude-opus-4-5-20251101" {
		t.Errorf("Model = %q, want %q", meta.Model, "claude-opus-4-5-20251101")
	}
}

func TestExtractTailMetaMissingFile(t *testing.T) {
	_, err := ExtractTailMeta("/nonexistent/path.jsonl")
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestExtractTailMetaIgnoresPartialLeadingTailLine(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-5-20251101"`),
	}

	meta := extractFromLines(lines, true)
	if meta != nil {
		t.Fatalf("expected nil TailMeta for a mid-chunk partial line, got %#v", meta)
	}

	meta = extractFromLines(lines, false)
	if meta == nil {
		t.Fatal("expected malformed first line at file start to be marked")
	}
	if !meta.MalformedTail {
		t.Fatal("expected malformed tail to be marked at file start")
	}
}

func TestInferActivity(t *testing.T) {
	tests := []struct {
		name    string
		typ     string
		subtype string
		message string
		wantAct string
	}{
		{
			name:    "system turn_duration → idle",
			typ:     "system",
			subtype: "turn_duration",
			wantAct: "idle",
		},
		{
			name:    "system compact_boundary → unknown",
			typ:     "system",
			subtype: "compact_boundary",
			wantAct: "",
		},
		{
			name:    "assistant end_turn → idle",
			typ:     "assistant",
			message: `{"role":"assistant","stop_reason":"end_turn","content":"done"}`,
			wantAct: "idle",
		},
		{
			name:    "assistant tool_use → in-turn",
			typ:     "assistant",
			message: `{"role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use"}]}`,
			wantAct: "in-turn",
		},
		{
			name:    "assistant no stop_reason → unknown",
			typ:     "assistant",
			message: `{"role":"assistant","content":"partial"}`,
			wantAct: "",
		},
		{
			name:    "assistant empty message → unknown",
			typ:     "assistant",
			wantAct: "",
		},
		{
			name:    "user with message → in-turn",
			typ:     "user",
			message: `{"role":"user","content":"hello"}`,
			wantAct: "in-turn",
		},
		{
			name:    "user empty message → unknown",
			typ:     "user",
			wantAct: "",
		},
		{
			name:    "tool_result → unknown",
			typ:     "tool_result",
			message: `{"role":"tool","content":"result"}`,
			wantAct: "",
		},
		{
			name:    "assistant end_turn string-wrapped → idle",
			typ:     "assistant",
			message: `"{\"role\":\"assistant\",\"stop_reason\":\"end_turn\",\"content\":\"done\"}"`,
			wantAct: "idle",
		},
		{
			name:    "assistant tool_use string-wrapped → in-turn",
			typ:     "assistant",
			message: `"{\"role\":\"assistant\",\"stop_reason\":\"tool_use\"}"`,
			wantAct: "in-turn",
		},
		{
			name:    "assistant stop_sequence → idle",
			typ:     "assistant",
			message: `{"role":"assistant","stop_reason":"stop_sequence","content":[{"type":"text","text":"API Error: 401"}]}`,
			wantAct: "idle",
		},
		{
			name:    "assistant max_tokens → idle",
			typ:     "assistant",
			message: `{"role":"assistant","stop_reason":"max_tokens","content":[{"type":"text","text":"..."}]}`,
			wantAct: "idle",
		},
		{
			name:    "user interrupt array content → idle",
			typ:     "user",
			message: `{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}`,
			wantAct: "idle",
		},
		{
			name:    "user interrupt string content → idle",
			typ:     "user",
			message: `{"role":"user","content":"[Request interrupted by user]"}`,
			wantAct: "idle",
		},
		{
			name:    "user normal message → in-turn",
			typ:     "user",
			message: `{"role":"user","content":[{"type":"text","text":"Please fix the bug"}]}`,
			wantAct: "in-turn",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var msg json.RawMessage
			if tt.message != "" {
				msg = json.RawMessage(tt.message)
			}
			got := InferActivity(tt.typ, tt.subtype, msg)
			if got != tt.wantAct {
				t.Errorf("InferActivity(%q, %q, ...) = %q, want %q", tt.typ, tt.subtype, got, tt.wantAct)
			}
		})
	}
}

func TestExtractTailMetaActivity(t *testing.T) {
	tests := []struct {
		name    string
		lines   []map[string]any
		wantAct string
	}{
		{
			name: "ends with end_turn → idle",
			lines: []map[string]any{
				{"type": "user", "message": map[string]any{"role": "user", "content": "hello"}},
				{"type": "assistant", "message": map[string]any{
					"role": "assistant", "model": "claude-opus-4-5-20251101",
					"stop_reason": "end_turn", "content": "done",
					"usage": map[string]any{"input_tokens": 1000},
				}},
			},
			wantAct: "idle",
		},
		{
			name: "ends with tool_use → in-turn",
			lines: []map[string]any{
				{"type": "assistant", "message": map[string]any{
					"role": "assistant", "model": "claude-opus-4-5-20251101",
					"stop_reason": "tool_use",
					"content":     []map[string]any{{"type": "tool_use"}},
					"usage":       map[string]any{"input_tokens": 1000},
				}},
			},
			wantAct: "in-turn",
		},
		{
			name: "ends with user message → in-turn",
			lines: []map[string]any{
				{"type": "assistant", "message": map[string]any{
					"role": "assistant", "model": "claude-opus-4-5-20251101",
					"stop_reason": "end_turn", "content": "done",
					"usage": map[string]any{"input_tokens": 1000},
				}},
				{"type": "user", "message": map[string]any{"role": "user", "content": "next"}},
			},
			wantAct: "in-turn",
		},
		{
			name: "ends with turn_duration → idle",
			lines: []map[string]any{
				{"type": "user", "message": map[string]any{"role": "user", "content": "hello"}},
				{"type": "assistant", "message": map[string]any{
					"role": "assistant", "model": "claude-opus-4-5-20251101",
					"stop_reason": "end_turn", "content": "done",
					"usage": map[string]any{"input_tokens": 1000},
				}},
				{"type": "system", "subtype": "turn_duration"},
			},
			wantAct: "idle",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "session.jsonl")
			writeTailJSONL(t, path, tt.lines)

			meta, err := ExtractTailMeta(path)
			if err != nil {
				t.Fatal(err)
			}
			if meta == nil {
				t.Fatal("expected non-nil TailMeta")
			}
			if meta.Activity != tt.wantAct {
				t.Errorf("Activity = %q, want %q", meta.Activity, tt.wantAct)
			}
		})
	}
}

// tailAttachment sizes the entire record, including the newline writeJSONL adds.
func tailAttachment(size int) string {
	const prefix = `{"type":"attachment","attachment":{"type":"invoked_skills","content":"`
	const suffix = `"}}`
	return prefix + strings.Repeat("x", size-len(prefix)-len(suffix)-1) + suffix
}

// Claude Code can append a single attachment larger than the first window
// after an assistant starts a tool call (#10395).
func TestExtractTailMetaAfterAttachment(t *testing.T) {
	const toolUse = `{"type":"assistant","message":{"stop_reason":"tool_use","model":"claude-opus-4-5-20251101","usage":{"input_tokens":10000}}}`
	wantUsage := ContextUsage{InputTokens: 10000, Percentage: 5, ContextWindow: 200_000}
	for _, kb := range []int{10, 60, 64, 70, 600} {
		t.Run(fmt.Sprintf("%dKB", kb), func(t *testing.T) {
			// At exactly 64KB the window starts on a line boundary but
			// still omits the assistant entry.
			path := writeJSONL(t, toolUse, tailAttachment(kb*1024))
			meta, err := ExtractTailMeta(path)
			if err != nil {
				t.Fatal(err)
			}
			if meta == nil || meta.Activity != "in-turn" || meta.Model != "claude-opus-4-5-20251101" || meta.MalformedTail {
				t.Fatalf("got %+v, want in-turn with the assistant model and a valid tail", meta)
			}
			if meta.ContextUsage == nil || *meta.ContextUsage != wantUsage {
				t.Errorf("ContextUsage = %+v, want %+v", meta.ContextUsage, wantUsage)
			}
		})
	}
}

func TestExtractTailMetaWindowGrowth(t *testing.T) {
	const (
		toolUse   = `{"type":"assistant","message":{"stop_reason":"tool_use"}}`
		endTurn   = `{"type":"assistant","message":{"stop_reason":"end_turn"}}`
		duration  = `{"type":"system","subtype":"turn_duration"}`
		modelOnly = `{"type":"assistant","message":{"model":"claude-opus-4-5-20251101"}}`
	)
	large := tailAttachment(70 * 1024)
	for _, tt := range []struct {
		name  string
		lines []string
		want  TailMeta
	}{
		{"end_turn", []string{endTurn, large}, TailMeta{Activity: "idle"}},
		{"turn_duration", []string{toolUse, duration, large}, TailMeta{Activity: "idle"}},
		{"multiple", []string{toolUse, large, large, large}, TailMeta{Activity: "in-turn"}},
		{"malformed_tail", []string{toolUse, large, `{"type":`}, TailMeta{Activity: "in-turn", MalformedTail: true}},
		{"model_without_activity", []string{modelOnly, large}, TailMeta{Model: "claude-opus-4-5-20251101"}},
		{"model_before_activity_found", []string{toolUse, large, modelOnly}, TailMeta{Activity: "in-turn", Model: "claude-opus-4-5-20251101"}},
		{"stop_at_activity", []string{modelOnly, large, toolUse}, TailMeta{Activity: "in-turn"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			meta, err := ExtractTailMeta(writeJSONL(t, tt.lines...))
			if err != nil {
				t.Fatal(err)
			}
			if meta == nil || *meta != tt.want {
				t.Fatalf("got %+v, want %+v", meta, tt.want)
			}
		})
	}
}

func TestExtractTailMetaScanCap(t *testing.T) {
	// A full doubling to 128KB would incorrectly recover the tool call in
	// both files. The cap falls between the first and second window sizes.
	const maxScanBytes = 96 * 1024
	const toolUse = `{"type":"assistant","message":{"stop_reason":"tool_use"}}`
	path := writeJSONL(t, toolUse, tailAttachment(100*1024))
	meta, err := extractTailMeta(path, maxScanBytes)
	if err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		t.Errorf("got %+v, want nil for a single partial attachment", meta)
	}

	// The model is outside the first window but inside the cap.
	path = writeJSONL(t, toolUse, tailAttachment(30*1024),
		`{"type":"assistant","message":{"model":"claude-opus-4-5-20251101"}}`, tailAttachment(70*1024))
	meta, err = extractTailMeta(path, maxScanBytes)
	if err != nil {
		t.Fatal(err)
	}
	want := TailMeta{Model: "claude-opus-4-5-20251101"}
	if meta == nil || *meta != want {
		t.Errorf("got %+v, want %+v", meta, want)
	}
}

func writeTailJSONL(t *testing.T, path string, lines []map[string]any) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // test helper
	enc := json.NewEncoder(f)
	for _, line := range lines {
		if err := enc.Encode(line); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReadTailWindowAtStopsAtSizeSnapshot pins readTailWindowAt's contract with
// its caller: the window ends at the size the caller snapshotted. A caller that
// scans two windows of one file derives both from a single Seek so the bytes
// between them cannot fall in neither; a read that runs past the snapshot to
// whatever EOF has become would hand the later bytes to this window as well as
// to whoever reads from the snapshot on.
func TestReadTailWindowAtStopsAtSizeSnapshot(t *testing.T) {
	const body = "alpha\nbravo\ncharlie\n"
	const appended = "delta\necho\n"

	tests := []struct {
		name          string
		n             int64
		want          string
		startsMidLine bool
		truncated     bool
	}{
		{name: "window narrower than the snapshot", n: 9, want: "\ncharlie\n", startsMidLine: true, truncated: true},
		{name: "window on a line boundary", n: 8, want: "charlie\n", startsMidLine: false, truncated: true},
		{name: "window wider than the snapshot", n: 1 << 20, want: body, startsMidLine: false, truncated: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close() //nolint:errcheck // read-only handle

			size, err := f.Seek(0, io.SeekEnd)
			if err != nil {
				t.Fatal(err)
			}

			// The writer appends between the caller's snapshot and the read.
			w, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.WriteString(appended); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}

			data, startsMidLine, truncated, err := readTailWindowAt(f, size, tt.n)
			if err != nil {
				t.Fatalf("readTailWindowAt: %v", err)
			}
			if string(data) != tt.want {
				t.Errorf("window = %q, want %q: it must end at the snapshot (offset %d), not at the appended bytes", data, tt.want, size)
			}
			if startsMidLine != tt.startsMidLine {
				t.Errorf("startsMidLine = %v, want %v", startsMidLine, tt.startsMidLine)
			}
			if truncated != tt.truncated {
				t.Errorf("truncated = %v, want %v", truncated, tt.truncated)
			}
		})
	}
}

// TestReadTailWindowAtShrunkBelowSnapshot pins the other half of the contract
// the size snapshot sets: when the file lost bytes after the caller measured
// size, the window is the bytes still inside [size-n, size), returned as they
// are and without an error. Bounding the read to the snapshot must not turn a
// shorter file into a failed read, so a window that reaches past the end of
// the file is shorter, never an error.
func TestReadTailWindowAtShrunkBelowSnapshot(t *testing.T) {
	const body = "alpha\nbravo\ncharlie\n"

	tests := []struct {
		name          string
		shrunkTo      int64
		n             int64
		want          string
		startsMidLine bool
		truncated     bool
	}{
		{name: "shrunk inside the window", shrunkTo: 15, n: 9, want: "\ncha", startsMidLine: true, truncated: true},
		{name: "shrunk to the window start", shrunkTo: 11, n: 9, want: "", startsMidLine: true, truncated: true},
		{name: "shrunk below the window start", shrunkTo: 4, n: 9, want: "", startsMidLine: false, truncated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close() //nolint:errcheck // read-only handle

			size, err := f.Seek(0, io.SeekEnd)
			if err != nil {
				t.Fatal(err)
			}

			// The file loses its tail between the caller's snapshot and the read.
			if err := os.Truncate(path, tt.shrunkTo); err != nil {
				t.Fatal(err)
			}

			data, startsMidLine, truncated, err := readTailWindowAt(f, size, tt.n)
			if err != nil {
				t.Fatalf("readTailWindowAt: %v", err)
			}
			if string(data) != tt.want {
				t.Errorf("window = %q, want %q: a file that shrank below the snapshot yields the bytes that remain", data, tt.want)
			}
			if startsMidLine != tt.startsMidLine {
				t.Errorf("startsMidLine = %v, want %v", startsMidLine, tt.startsMidLine)
			}
			if truncated != tt.truncated {
				t.Errorf("truncated = %v, want %v", truncated, tt.truncated)
			}
		})
	}
}
