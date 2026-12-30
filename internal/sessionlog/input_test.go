package sessionlog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var inputSince = time.Date(2026, 10, 13, 5, 0, 0, 0, time.UTC)

func inputFile(t *testing.T, rows ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "conversation.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func inputJSON(t *testing.T, row map[string]any) string {
	t.Helper()
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(b)
}

// after is a record stamp d after the typing.
func after(d time.Duration) string { return inputSince.Add(d).Format(time.RFC3339Nano) }

func claudeInputRow(t *testing.T, d time.Duration, content any) string {
	t.Helper()
	return inputJSON(t, map[string]any{"type": "user", "uuid": "u1", "isSidechain": false, "timestamp": after(d), "message": map[string]any{"role": "user", "content": content}})
}

func claudeAssistantRow(t *testing.T, d time.Duration, block map[string]any) string {
	t.Helper()
	return inputJSON(t, map[string]any{"type": "assistant", "isSidechain": false, "timestamp": after(d), "message": map[string]any{"role": "assistant", "content": []any{block}}})
}

func claudeToolUse(t *testing.T, d time.Duration) string {
	t.Helper()
	return claudeAssistantRow(t, d, map[string]any{"type": "tool_use", "id": "toolu_1", "name": "Bash"})
}

func claudeToolResult(t *testing.T, d time.Duration, content string) string {
	t.Helper()
	return claudeInputRow(t, d, []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": content}})
}

func codexRow(t *testing.T, d time.Duration, typ string, payload map[string]any) string {
	t.Helper()
	return inputJSON(t, map[string]any{"timestamp": after(d), "type": typ, "payload": payload})
}

func codexUserRow(t *testing.T, d time.Duration, text string) string {
	t.Helper()
	return codexRow(t, d, "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}})
}

func scanOne(t *testing.T, provider, path, text string) InputVerdict {
	t.Helper()
	scan, err := ScanInput(provider, path, inputSince, []string{text})
	if err != nil {
		t.Fatalf("ScanInput: %v", err)
	}
	if len(scan.Inputs) != 1 {
		t.Fatalf("ScanInput = %+v, want one verdict", scan.Inputs)
	}
	return scan.Inputs[0].Verdict
}

func TestScanInputVerdicts(t *testing.T) {
	old := claudeInputRow(t, -time.Minute, "hello world")
	for _, tc := range []struct {
		name, provider string
		rows           []string
		want           InputVerdict
	}{
		{"claude user row", "claude", []string{old, claudeInputRow(t, time.Second, "hello world")}, InputFound},
		{"claude text blocks", "claude", []string{claudeInputRow(t, time.Second, []any{map[string]any{"type": "text", "text": "hello world"}})}, InputFound},
		{"claude queued command", "claude", []string{old, inputJSON(t, map[string]any{"type": "attachment", "uuid": "q1", "timestamp": after(time.Second), "attachment": map[string]any{"type": "queued_command", "prompt": "hello world"}})}, InputFound},
		{"whitespace and a note", "claude", []string{claudeInputRow(t, time.Second, "(a note)\nhello   \n world")}, InputFound},
		{"older identical text", "claude", []string{old}, InputAbsent},
		{"queue operation alone", "claude", []string{old, inputJSON(t, map[string]any{"type": "queue-operation", "operation": "enqueue", "timestamp": after(time.Second), "content": "hello world"})}, InputAbsent},
		{"tool result", "claude", []string{old, claudeToolResult(t, time.Second, "hello world")}, InputAbsent},
		{"assistant quoting it", "claude", []string{old, claudeAssistantRow(t, time.Second, map[string]any{"type": "text", "text": "hello world"})}, InputAbsent},
		{"codex response item", "codex", []string{codexUserRow(t, time.Second, "hello world")}, InputFound},
		{"codex user message", "codex", []string{codexRow(t, time.Second, "event_msg", map[string]any{"type": "user_message", "message": "hello world"})}, InputFound},
		{"codex older", "codex", []string{codexUserRow(t, -time.Minute, "hello world")}, InputAbsent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := scanOne(t, tc.provider, inputFile(t, tc.rows...), "hello world"); got != tc.want {
				t.Fatalf("verdict = %v, want %v", got, tc.want)
			}
		})
	}
}

// Claude Code records a slash, shell or memory command as something other
// than the typed text.
func TestScanInputCommandInputCannotBeTold(t *testing.T) {
	path := inputFile(t, claudeInputRow(t, time.Second, "hello world"))
	for _, text := range []string{"/clear", "!ls", "# remember this"} {
		if got := scanOne(t, "claude", path, text); got != InputUnknown {
			t.Errorf("verdict for %q = %v, want unknown", text, got)
		}
	}
}

func TestScanInputBatchReadsEachText(t *testing.T) {
	scan, err := ScanInput("claude", inputFile(t, claudeInputRow(t, time.Second, "first payload")), inputSince, []string{"first payload", "second payload"})
	if err != nil {
		t.Fatalf("ScanInput: %v", err)
	}
	if len(scan.Inputs) != 2 || scan.Inputs[0].Verdict != InputFound || scan.Inputs[1].Verdict != InputAbsent {
		t.Fatalf("ScanInput = %+v, want found then absent", scan.Inputs)
	}
	if got := scan.Inputs[0]; got.ID != "u1" || !got.At.Equal(inputSince.Add(time.Second)) {
		t.Fatalf("record = %q at %s, want u1 a second after the typing", got.ID, got.At)
	}
}

func TestScanInputToolCallAndNewestRecord(t *testing.T) {
	for _, tc := range []struct {
		name, provider string
		rows           []string
		open           bool
	}{
		{"claude unanswered", "claude", []string{claudeInputRow(t, -time.Minute, "x"), claudeToolUse(t, 2*time.Second)}, true},
		{"claude answered", "claude", []string{claudeInputRow(t, -time.Minute, "x"), claudeToolUse(t, time.Second), claudeToolResult(t, 2*time.Second, "done")}, false},
		{"codex unanswered", "codex", []string{codexUserRow(t, -time.Minute, "x"), codexRow(t, 2*time.Second, "response_item", map[string]any{"type": "function_call", "call_id": "c1"})}, true},
		{"codex answered", "codex", []string{codexUserRow(t, -time.Minute, "x"), codexRow(t, time.Second, "response_item", map[string]any{"type": "function_call", "call_id": "c1"}), codexRow(t, 2*time.Second, "response_item", map[string]any{"type": "function_call_output", "call_id": "c1"})}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan, err := ScanInput(tc.provider, inputFile(t, tc.rows...), inputSince, []string{"hello"})
			if err != nil {
				t.Fatalf("ScanInput: %v", err)
			}
			if scan.ToolCallOpen != tc.open || !scan.NewestAt.Equal(inputSince.Add(2*time.Second)) {
				t.Fatalf("open %v newest %s, want open %v newest %s", scan.ToolCallOpen, scan.NewestAt, tc.open, inputSince.Add(2*time.Second))
			}
		})
	}
}

func TestScanInputCannotTell(t *testing.T) {
	// More than the backward scan's bound of records, none older than the
	// typing.
	long := make([]string, 0, 20)
	for range 18 {
		long = append(long, claudeInputRow(t, time.Second, strings.Repeat("x", 1<<20)))
	}
	for name, path := range map[string]string{
		"missing":                   filepath.Join(t.TempDir(), "none.jsonl"),
		"not a transcript":          inputFile(t, "not json"),
		"no recognized input row":   inputFile(t, claudeAssistantRow(t, time.Second, map[string]any{"type": "text", "text": "a reply"})),
		"bound reached before olds": inputFile(t, long...),
	} {
		t.Run(name, func(t *testing.T) {
			if scan, err := ScanInput("claude", path, inputSince, []string{"hello"}); err == nil {
				t.Fatalf("ScanInput = %+v, want a cannot-tell error", scan)
			}
		})
	}
}

func TestScanInputUnsupportedFamily(t *testing.T) {
	_, err := ScanInput("gemini", inputFile(t, claudeInputRow(t, time.Second, "hello")), inputSince, []string{"hello"})
	if !errors.Is(err, ErrInputUnsupported) {
		t.Fatalf("ScanInput = %v, want ErrInputUnsupported", err)
	}
}
