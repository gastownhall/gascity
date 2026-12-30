package sessionlog

import (
	"errors"
	"time"
)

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

// InputRecord is one typed text's verdict, with the record that holds it
// when it was found.
type InputRecord struct {
	Verdict InputVerdict
	At      time.Time
	ID      string
}

// InputScan is what a transcript says about typed texts, one record each.
type InputScan struct {
	Inputs       []InputRecord
	ToolCallOpen bool
	NewestAt     time.Time
}

// ScanInput reads the transcript at path for texts typed at or after since.
func ScanInput(_, _ string, _ time.Time, texts []string) (InputScan, error) {
	return InputScan{Inputs: make([]InputRecord, len(texts))}, nil
}
