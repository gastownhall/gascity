package sessionlog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/pathutil"
)

// TailMeta holds metadata extracted from the tail of a session file.
type TailMeta struct {
	Model        string
	ContextUsage *ContextUsage
	Activity     string // "idle", "in-turn", or "" (unknown)
	// MalformedTail is a tail-chunk heuristic. Full-file parser diagnostics
	// are authoritative for normalized history degradation.
	MalformedTail bool
}

// ContextUsage holds computed context usage data.
type ContextUsage struct {
	InputTokens   int `json:"input_tokens"`
	Percentage    int `json:"percentage"`
	ContextWindow int `json:"context_window"`
}

// tailChunkSize is the initial window for tail reads.
const tailChunkSize = 64 * 1024

// maxMetaScanBytes allows room for multi-megabyte request blobs after the
// last message while bounding synchronous work per session on each list poll.
const maxMetaScanBytes = 4 * 1024 * 1024

// ExtractTailMeta reads activity, model and context usage from a session
// tail without full DAG resolution. The JSONL window doubles from tailChunkSize
// until it finds activity, covers the file or reaches maxMetaScanBytes.
// It returns the metadata in that window, or nil if there is none.
// A gc ACP capture yields only activity from its JSON-RPC prompt/response pairing.
func ExtractTailMeta(path string) (*TailMeta, error) {
	return extractTailMeta(path, maxMetaScanBytes)
}

// extractTailMeta takes a scan cap so tests can exercise it with small files.
func extractTailMeta(path string, maxScanBytes int64) (*TailMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // best-effort close on read-only file

	if IsACPCapturePath(path) {
		return extractACPCaptureTailMeta(f)
	}

	// Anchor every window to the same end even as the writer appends.
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	for window := min(tailChunkSize, maxScanBytes); ; window = min(2*window, maxScanBytes) {
		data, startsMidLine, truncated, err := readTailWindowAt(f, size, window)
		if err != nil {
			return nil, err
		}
		lines, err := splitLines(data)
		if err != nil {
			return nil, err
		}
		meta := extractFromLines(lines, startsMidLine)
		if !truncated || window >= maxScanBytes || (meta != nil && meta.Activity != "") {
			return meta, nil
		}
	}
}

// ExtractTailMetaFromSearchPaths reads tail metadata only after verifying
// path resolves under one of the configured session-log search roots.
func ExtractTailMetaFromSearchPaths(searchPaths []string, path string) (*TailMeta, error) {
	safePath, err := validateSearchPathFile(searchPaths, path)
	if err != nil {
		return nil, err
	}
	return ExtractTailMeta(safePath)
}

func validateSearchPathFile(searchPaths []string, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("empty session log path")
	}
	cleanPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("resolving session log path: %w", err)
	}
	for _, root := range searchPaths {
		if strings.TrimSpace(root) == "" {
			continue
		}
		cleanRoot, err := filepath.Abs(filepath.Clean(root))
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(cleanRoot, cleanPath)
		if err != nil || rel == "." || filepath.IsAbs(rel) || pathutil.IsOutsideDir(rel) {
			continue
		}
		return cleanPath, nil
	}
	return "", fmt.Errorf("session log path is outside configured search paths")
}

// readTail reads the last tailChunkSize bytes of r (or the whole thing if smaller).
func readTail(r io.ReadSeeker) ([]byte, bool, error) {
	data, startsMidLine, _, err := readTailWindow(r, tailChunkSize)
	return data, startsMidLine, err
}

// readTailAt is readTail against a size snapshot the caller already took. A
// caller that scans two windows of the same file uses it so both windows are
// derived from one Seek: two independent SeekEnd snapshots of a file being
// appended to disagree, leaving the bytes written in between in neither window.
func readTailAt(r io.ReadSeeker, size, n int64) ([]byte, bool, error) {
	data, startsMidLine, _, err := readTailWindowAt(r, size, n)
	return data, startsMidLine, err
}

// readTailWindow also reports whether bytes before the returned window were
// omitted. A truncated window can begin exactly on a line boundary, so that
// state cannot be inferred from startsMidLine.
func readTailWindow(r io.ReadSeeker, n int64) ([]byte, bool, bool, error) {
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, false, false, err
	}
	return readTailWindowAt(r, size, n)
}

// readTailWindowAt is readTailWindow against a size snapshot the caller already
// took. The read is bounded to that snapshot: bytes appended after the caller
// measured size are not part of the window, so two windows derived from one
// snapshot never count the same appended bytes twice. A file that shrank below
// the snapshot yields the shorter data that is actually there.
func readTailWindowAt(r io.ReadSeeker, size, n int64) ([]byte, bool, bool, error) {
	offset := size - n
	if offset < 0 {
		offset = 0
	}
	if _, err := r.Seek(offset, io.SeekStart); err != nil {
		return nil, false, false, err
	}
	data, err := io.ReadAll(io.LimitReader(r, size-offset))
	if err != nil {
		return nil, false, false, err
	}
	startsMidLine := false
	if offset > 0 {
		if _, err := r.Seek(offset-1, io.SeekStart); err == nil {
			var prev [1]byte
			if _, err := io.ReadFull(r, prev[:]); err == nil {
				startsMidLine = prev[0] != '\n'
			}
		}
	}
	return data, startsMidLine, offset > 0, nil
}

// maxTailTokenBytes bounds a single JSONL line during a tail scan. Claude
// entries can be large (tool results with full file contents, base64 images),
// so the tail path uses the same 50MB ceiling the full-file reader adopted for
// exactly that reason (parseFileDetailed).
//
// The fixed windows passed to splitLines are tailChunkSize (64KB).
// ExtractTailMeta grows to at most maxMetaScanBytes (4MB) and
// ExtractTailUsageSince to maxUsageScanBytes (16MB). Keep both caps below
// this ceiling so a single oversized line cannot trigger bufio.ErrTooLong.
const maxTailTokenBytes = 50 * 1024 * 1024

// splitLines splits data into JSONL lines. Partial lines from a mid-file
// read are tolerated — they fail json.Unmarshal silently in the caller.
//
// A line longer than maxTailTokenBytes is reported rather than dropped:
// bufio.Scanner stops permanently on bufio.ErrTooLong, so swallowing that
// error would silently return a prefix of the window and hide every entry
// after the oversized line — including the newest ones the caller came for.
func splitLines(data []byte) ([][]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 256*1024), maxTailTokenBytes)
	var lines [][]byte
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		cp := make([]byte, len(line))
		copy(cp, line)
		lines = append(lines, cp)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("splitting session log tail: %w", err)
	}
	return lines, nil
}

// tailEntry is the minimal structure we decode from each JSONL line.
type tailEntry struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype,omitempty"`
	UUID      string          `json:"uuid"`
	Message   json.RawMessage `json:"message"`
	Timestamp tailTime        `json:"timestamp"`
}

// tailTime decodes a transcript entry timestamp without letting an
// off-format value reject the whole line. Anything that is not a parseable
// RFC3339 string decodes to the zero time, which is what TailUsage.Timestamp
// documents and what every consumer already handles via the fall-back-to-now
// path in modelUsageFact. A strict time.Time field would instead fail the
// whole json.Unmarshal, and both decode sites drop the entry on error —
// taking usage, model, context and activity with it.
type tailTime struct{ time.Time }

// UnmarshalJSON decodes an RFC3339 timestamp string, yielding the zero time
// for any other shape.
func (t *tailTime) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		t.Time = time.Time{}
		return nil
	}
	// parseCodexSessionTime is the package's lenient RFC3339Nano→RFC3339
	// parser (reader.go); despite the name it is format-generic and returns
	// the zero time rather than an error.
	t.Time = parseCodexSessionTime(s)
	return nil
}

// messageStopReason extracts stop_reason from an assistant message.
type messageStopReason struct {
	StopReason string `json:"stop_reason"`
}

// InferActivity derives session activity state from a JSONL entry.
//
// Returns:
//   - "idle" — session finished its turn (end_turn stop reason or turn_duration system event)
//   - "in-turn" — session is actively processing (tool_use stop reason or user message)
//   - "" — unknown / insufficient data
func InferActivity(entryType, subtype string, message json.RawMessage) string {
	switch entryType {
	case "system":
		if subtype == "turn_duration" {
			return "idle"
		}
	case "assistant":
		if len(message) == 0 {
			return ""
		}
		raw := unwrapJSONString(message)
		var msg messageStopReason
		if err := json.Unmarshal(raw, &msg); err != nil {
			return ""
		}
		if msg.StopReason == "" {
			return "" // no stop_reason yet — streaming or partial entry
		}
		if msg.StopReason == "tool_use" {
			return "in-turn"
		}
		// Any other stop_reason (end_turn, stop_sequence, max_tokens, etc.)
		// means the assistant finished its turn.
		return "idle"
	case "user":
		if len(message) > 0 {
			// Check for interrupt messages — these end the turn, not start one.
			if isInterruptMessage(message) {
				return "idle"
			}
			return "in-turn"
		}
	}
	return ""
}

// InferActivityFromEntries walks entries backwards to find the last
// activity-defining entry. This mirrors the backwards-walk in
// extractFromLines but operates on parsed Entry values (for SSE streams).
func InferActivityFromEntries(entries []*Entry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i] == nil {
			continue
		}
		if act := InferActivity(entries[i].Type, entries[i].Subtype, entries[i].Message); act != "" {
			return act
		}
	}
	return ""
}

// isInterruptMessage checks if a user message is an interrupt marker.
// Claude Code writes these when the user presses Escape/Ctrl-C mid-turn.
// The session is idle afterwards (waiting at the prompt), not starting a new turn.
func isInterruptMessage(message json.RawMessage) bool {
	raw := unwrapJSONString(message)
	// Try object form: {"content": [{"text": "..."}]} or {"content": "..."}
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || len(msg.Content) == 0 {
		return false
	}
	// String content
	if msg.Content[0] == '"' {
		var s string
		if json.Unmarshal(msg.Content, &s) == nil {
			return containsInterruptMarker(s)
		}
	}
	// Array content: [{"type":"text","text":"..."}]
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(msg.Content, &blocks) == nil {
		for _, b := range blocks {
			if containsInterruptMarker(b.Text) {
				return true
			}
		}
	}
	return false
}

// Both native markers terminate a turn. Preserve legacy matching and require
// the new tool-use marker to stand alone, not appear in ordinary user prose.
func containsInterruptMarker(text string) bool {
	return bytes.Contains([]byte(text), []byte("[Request interrupted by user]")) ||
		bytes.Equal(bytes.TrimSpace([]byte(text)), []byte("[Request interrupted by user for tool use]"))
}

// unwrapJSONString handles JSONL files where the message field is stored
// as a JSON string (e.g. "message":"{\"role\":...}") rather than an
// object. If raw is a JSON string, it returns the unquoted inner bytes;
// otherwise returns raw unchanged.
func unwrapJSONString(raw json.RawMessage) json.RawMessage {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return json.RawMessage(s)
		}
	}
	return raw
}

// assistantMessage is the structure inside the "message" field for assistant entries.
type assistantMessage struct {
	// ID is the provider message identifier (msg_*). Claude Code writes one
	// assistant entry per content block of a single API response; every
	// block entry repeats the same message ID and usage object.
	ID    string `json:"id"`
	Role  string `json:"role"`
	Model string `json:"model"`
	Usage *struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// extractFromLines walks lines backwards to find model, context usage, and activity.
func extractFromLines(lines [][]byte, startsMidLine bool) *TailMeta {
	var (
		model         string
		lastUsage     *assistantMessage
		activity      string
		malformedTail bool
	)

	// Walk backwards — we want the last entries.
	for i := len(lines) - 1; i >= 0; i-- {
		var entry tailEntry
		if err := json.Unmarshal(lines[i], &entry); err != nil {
			if i == len(lines)-1 && (i != 0 || !startsMidLine) {
				malformedTail = true
			}
			continue
		}

		// Unwrap string-encoded JSON once for reuse.
		rawMsg := entry.Message
		if entry.Type == "assistant" && len(rawMsg) > 0 {
			rawMsg = unwrapJSONString(rawMsg)
		}

		// Infer activity from the last valid entry (first hit walking backwards).
		if activity == "" {
			activity = InferActivity(entry.Type, entry.Subtype, rawMsg)
			if activity == "" {
				activity = kimiCodeTailActivity(entry.Type, lines[i])
			}
		}

		// Check for assistant message with model/usage.
		if entry.Type == "assistant" && len(rawMsg) > 0 {
			var msg assistantMessage
			if err := json.Unmarshal(rawMsg, &msg); err != nil {
				continue
			}
			if model == "" && msg.Model != "" {
				model = msg.Model
			}
			if lastUsage == nil && msg.Usage != nil && msg.Usage.InputTokens > 0 {
				lastUsage = &msg
			}
		}

		// Once we have everything, stop scanning.
		if model != "" && lastUsage != nil && activity != "" {
			break
		}
	}

	if model == "" && lastUsage == nil && activity == "" && !malformedTail {
		return nil
	}

	result := &TailMeta{Model: model, Activity: activity, MalformedTail: malformedTail}

	if lastUsage != nil && lastUsage.Usage != nil {
		effectiveModel := model
		if effectiveModel == "" && lastUsage.Model != "" {
			effectiveModel = lastUsage.Model
		}

		contextWindow := ModelContextWindow(effectiveModel)
		if contextWindow > 0 {
			totalInput := lastUsage.Usage.InputTokens +
				lastUsage.Usage.CacheReadInputTokens +
				lastUsage.Usage.CacheCreationInputTokens

			pct := totalInput * 100 / contextWindow
			if pct > 100 {
				pct = 100
			}

			result.ContextUsage = &ContextUsage{
				InputTokens:   totalInput,
				Percentage:    pct,
				ContextWindow: contextWindow,
			}
		}
	}

	return result
}
