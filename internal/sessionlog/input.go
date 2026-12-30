package sessionlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Typed-input receipts. A text typed into a provider's terminal arrived when
// the provider's own transcript records it as user input. Claude Code writes
// it as a user entry, or as a queued_command attachment when it was absorbed
// into a running turn (a queue-operation line is no record: a queued line can
// be removed). Codex writes a user response item or a user_message event.

// InputVerdict is whether a transcript records a typed text as user input.
type InputVerdict int

// The verdicts. The zero value is InputUnknown, never an absence.
const (
	// InputUnknown means the transcript cannot tell.
	InputUnknown InputVerdict = iota
	// InputFound means a user input record holds the text.
	InputFound
	// InputAbsent means the transcript was read and holds no such record.
	InputAbsent
)

// ErrInputUnsupported means the provider family has no input reader.
var ErrInputUnsupported = errors.New("sessionlog: provider records no readable input")

// ReadsTypedInput reports whether provider's family has an input reader.
func ReadsTypedInput(provider string) bool {
	family := turnFamilyKey(provider)
	return family == "claude" || family == "codex"
}

// InputRecord is one typed text's verdict, with the record that holds it
// when it was found.
type InputRecord struct {
	Verdict InputVerdict
	At      time.Time
	ID      string
}

// InputScan is what a transcript says about typed texts, one record each.
type InputScan struct {
	Inputs []InputRecord
	// ToolCallOpen reports a tool call with no result and no later user
	// input or turn end.
	ToolCallOpen bool
	// NewestAt is the newest record's time.
	NewestAt time.Time
}

// inputRow is what one transcript line says about typed input.
type inputRow struct {
	at    time.Time
	timed bool
	id    string
	// input marks a user input record, holding text.
	input bool
	text  string
	// prompt marks an input record that begins the provider's next step, so
	// it is written in order and leaves no earlier tool call running. A
	// queued command absorbed into a running turn is not one.
	prompt bool
	// ended and aborted mark a turn end, and an aborted one.
	ended, aborted bool
	// calls and results are the tool call ids the line issues and answers.
	calls, results []string
}

// ScanInput reads the transcript at path for texts typed at or after since.
// An error means the transcript cannot tell: it does not read, a line since
// the typing does not decode, its records since the typing exceed the scan
// bound, or it holds no input record the reader recognizes. No error carries
// transcript text.
func ScanInput(provider, path string, since time.Time, texts []string) (_ InputScan, err error) {
	var parse func([]byte) (inputRow, bool)
	switch turnFamilyKey(provider) {
	case "claude":
		parse = parseClaudeInputRow
	case "codex":
		parse = parseCodexInputRow
	default:
		return InputScan{}, ErrInputUnsupported
	}
	file, err := os.Open(path)
	if err != nil {
		return InputScan{}, fmt.Errorf("opening transcript: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return InputScan{}, fmt.Errorf("reading transcript size: %w", err)
	}
	return scanInput(file, info.Size(), parse, since, texts)
}

func scanInput(r io.ReaderAt, size int64, parse func([]byte) (inputRow, bool), since time.Time, texts []string) (InputScan, error) {
	search := newInputSearch(since, texts)
	stopped, err := eachLineBackward(r, size, turnScanBudget, func(line []byte) bool {
		if len(bytes.TrimSpace(line)) == 0 {
			return false
		}
		row, ok := parse(line)
		if !ok {
			search.undecoded = search.undecoded || !search.older
			return false
		}
		return search.visit(row)
	})
	if err != nil {
		return InputScan{}, fmt.Errorf("reading transcript: %w", err)
	}
	cut := !stopped && size > turnScanBudget
	switch {
	case len(search.pending) == 0:
	case search.undecoded:
		return InputScan{}, errors.New("sessionlog: a transcript line since the typing does not decode")
	case cut && !search.older:
		return InputScan{}, errors.New("sessionlog: transcript records since the typing exceed the scan bound")
	case !search.recognized:
		return InputScan{}, errors.New("sessionlog: transcript holds no recognized input record")
	}
	for i := range search.pending {
		search.scan.Inputs[i].Verdict = InputAbsent
	}
	return search.scan, nil
}

// inputSearch is one backward read for typed texts.
type inputSearch struct {
	cutoff time.Time
	// pending maps a text's index to its collapsed form until it is found.
	// A text the provider rewrites is never pending: its verdict stays
	// unknown.
	pending map[int]string
	scan    InputScan
	// older: a record from before the typing was read. recognized: an input
	// record was read. movedOn: a prompt or turn end was read, so an older
	// unanswered call is not running.
	older, recognized, movedOn, undecoded bool
	answered                              map[string]bool
}

func newInputSearch(since time.Time, texts []string) *inputSearch {
	s := &inputSearch{
		cutoff:   since.Truncate(time.Millisecond),
		pending:  make(map[int]string, len(texts)),
		scan:     InputScan{Inputs: make([]InputRecord, len(texts))},
		answered: map[string]bool{},
	}
	for i, text := range texts {
		if want := collapseSpace(text); want != "" && !rewrittenInput(want) {
			s.pending[i] = want
		}
	}
	return s
}

// rewrittenInput reports text a provider records as something other than what
// was typed: a slash command, a shell command or a memory note.
func rewrittenInput(text string) bool {
	return strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") || strings.HasPrefix(text, "#")
}

// visit folds the next older row, and reports whether nothing further back
// can matter: a prompt from before the typing.
func (s *inputSearch) visit(row inputRow) bool {
	before := row.timed && row.at.Before(s.cutoff)
	s.older = s.older || before
	if row.at.After(s.scan.NewestAt) {
		s.scan.NewestAt = row.at
	}
	for _, id := range row.results {
		s.answered[id] = true
	}
	for _, id := range row.calls {
		if !s.movedOn && !s.answered[id] {
			s.scan.ToolCallOpen = true
		}
	}
	s.movedOn = s.movedOn || row.prompt || row.ended
	if !row.input {
		return false
	}
	s.recognized = true
	if row.timed && !before {
		s.match(row)
	}
	return before && row.prompt
}

func (s *inputSearch) match(row inputRow) {
	if len(s.pending) == 0 {
		return
	}
	text := collapseSpace(row.text)
	for i, want := range s.pending {
		if strings.Contains(text, want) {
			s.scan.Inputs[i] = InputRecord{Verdict: InputFound, At: row.at, ID: row.id}
			delete(s.pending, i)
		}
	}
}

// collapseSpace folds every run of whitespace in s to one space.
func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func parseClaudeInputRow(line []byte) (inputRow, bool) {
	var e struct {
		Type             string          `json:"type"`
		UUID             string          `json:"uuid"`
		Timestamp        string          `json:"timestamp"`
		IsSidechain      bool            `json:"isSidechain"`
		IsMeta           bool            `json:"isMeta"`
		IsCompactSummary bool            `json:"isCompactSummary"`
		Message          json.RawMessage `json:"message"`
		Attachment       json.RawMessage `json:"attachment"`
	}
	if json.Unmarshal(line, &e) != nil {
		return inputRow{}, false
	}
	if e.IsSidechain {
		return inputRow{}, true
	}
	row := inputRow{id: e.UUID}
	row.at, row.timed = parseTurnTime(e.Timestamp)
	// A compaction summary quotes earlier input, and a meta entry is Claude's
	// own.
	if e.IsCompactSummary || e.IsMeta {
		return row, true
	}
	switch e.Type {
	case "user":
		row.calls, row.results = claudeToolIDs(e.Message)
		if len(row.results) == 0 {
			row.text = claudeMessageText(e.Message)
			row.input = row.text != ""
			row.prompt = row.input
		}
	case "assistant":
		row.calls, row.results = claudeToolIDs(e.Message)
	case "attachment":
		row.text = claudeQueuedCommand(e.Attachment)
		row.input = row.text != ""
	}
	return row, true
}

// claudeToolIDs is the tool call ids a message issues and answers.
func claudeToolIDs(message json.RawMessage) (calls, results []string) {
	var msg struct {
		Content []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			ToolUseID string `json:"tool_use_id"`
		} `json:"content"`
	}
	// String content holds no tool blocks.
	if json.Unmarshal(unwrapJSONString(message), &msg) != nil {
		return nil, nil
	}
	for _, block := range msg.Content {
		switch block.Type {
		case "tool_use":
			calls = append(calls, block.ID)
		case "tool_result":
			results = append(results, block.ToolUseID)
		}
	}
	return calls, results
}

// claudeQueuedCommand is a queued_command attachment's prompt, a string or
// content blocks; other attachments have none.
func claudeQueuedCommand(attachment json.RawMessage) string {
	var a struct {
		Type   string          `json:"type"`
		Prompt json.RawMessage `json:"prompt"`
	}
	if json.Unmarshal(attachment, &a) != nil || a.Type != "queued_command" || len(a.Prompt) == 0 {
		return ""
	}
	message, err := json.Marshal(map[string]json.RawMessage{"content": a.Prompt})
	if err != nil {
		return ""
	}
	return claudeMessageText(message)
}

// codexAbortedMarker opens the user item Codex writes for an aborted turn.
const codexAbortedMarker = "<turn_aborted>"

func parseCodexInputRow(line []byte) (inputRow, bool) {
	var e struct {
		Timestamp string          `json:"timestamp"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil {
		return inputRow{}, false
	}
	var row inputRow
	row.at, row.timed = parseTurnTime(e.Timestamp)
	var kind struct {
		Type   string `json:"type"`
		Role   string `json:"role"`
		ID     string `json:"id"`
		CallID string `json:"call_id"`
	}
	// A payload of another shape bears on no input.
	if json.Unmarshal(e.Payload, &kind) != nil {
		return row, true
	}
	call := kind.CallID
	if call == "" {
		call = kind.ID
	}
	switch e.Type + "/" + kind.Type {
	case "response_item/message":
		if kind.Role == "user" {
			text := codexContentText(e.Payload)
			row.aborted = strings.Contains(text, codexAbortedMarker)
			row.ended = row.aborted
			row.input = text != "" && !row.aborted
			row.prompt, row.text, row.id = row.input, text, kind.ID
		}
	case "event_msg/user_message":
		var payload struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Payload, &payload) == nil {
			row.text = payload.Message
			row.input = row.text != ""
			row.prompt = row.input
		}
	case "event_msg/turn_aborted":
		row.ended, row.aborted = true, true
	case "event_msg/task_complete":
		row.ended = true
	case "response_item/function_call", "response_item/custom_tool_call", "response_item/local_shell_call":
		row.calls = []string{call}
	case "response_item/function_call_output", "response_item/custom_tool_call_output":
		row.results = []string{call}
	}
	return row, true
}

func codexContentText(payload json.RawMessage) string {
	var p struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return ""
	}
	var text strings.Builder
	for _, part := range p.Content {
		text.WriteString(part.Text)
		text.WriteString("\n")
	}
	return strings.TrimSpace(text.String())
}

// CodexSubmitRecord reads a rollout tail for message submitted at since:
// landed when a user input record stamped at or after since holds it,
// whitespace collapsed, and aborted when a turn aborted since. Lines that do
// not decode (the tail's first, torn one) are skipped.
func CodexSubmitRecord(tail string, since time.Time, message string) (landed, aborted bool) {
	want := collapseSpace(message)
	if want == "" {
		return false, false
	}
	cutoff := since.Truncate(time.Millisecond)
	for _, line := range strings.Split(tail, "\n") {
		row, ok := parseCodexInputRow([]byte(strings.TrimSpace(line)))
		if !ok || !row.timed || row.at.Before(cutoff) {
			continue
		}
		landed = landed || row.input && strings.Contains(collapseSpace(row.text), want)
		aborted = aborted || row.aborted
	}
	return landed, aborted
}
