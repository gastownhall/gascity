package herdr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// statusFrameExcerpt bounds how much of an offending wire line a judge error
// repeats, so a runaway frame cannot flood a lane packet.
const statusFrameExcerpt = 512

// checkStatusFrame judges one wire frame without discarding a read error.
//
// It returns nil only for exactly one JSON object (at most one trailing
// newline) whose event is pane.agent_status_changed and whose data.pane_id and
// data.agent_status equal pane and want as raw strings, with no case or space
// folding. Unknown extra fields are allowed. A read error is never a frame,
// even beside a valid-looking line. The check is finite: it judges the one
// line it is given, observes the wire and does not gate it, so a herdr that
// respells a field is a version-movement signal and fails here by design.
func checkStatusFrame(pane, want string, line []byte, readErr error) error {
	if pane == "" || want == "" {
		return errors.New("status frame judge misuse: pane and want must be non-empty")
	}
	if readErr != nil {
		return fmt.Errorf("no status frame for pane %q: read error: %w", pane, readErr)
	}
	excerpt := line[:min(len(line), statusFrameExcerpt)]
	raw := bytes.TrimSuffix(line, []byte("\n"))
	if bytes.Contains(raw, []byte("\n")) {
		return fmt.Errorf("status frame is not exactly one line: %q", excerpt)
	}
	var frame struct {
		Event string `json:"event"`
		Data  struct {
			PaneID      string `json:"pane_id"`
			AgentStatus string `json:"agent_status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return fmt.Errorf("status frame is not one JSON object: %w (line %q)", err, excerpt)
	}
	if frame.Event != "pane.agent_status_changed" || frame.Data.PaneID != pane || frame.Data.AgentStatus != want {
		return fmt.Errorf("status frame event=%q pane=%q status=%q, want event=%q pane=%q status=%q (line %q)",
			frame.Event, frame.Data.PaneID, frame.Data.AgentStatus,
			"pane.agent_status_changed", pane, want, excerpt)
	}
	return nil
}

// checkFreshPaneID judges a successor against every previously observed ID.
//
// It returns nil only when seen and next are non-empty and next differs from
// every element of seen by exact string equality, with no prefix, substring or
// ordering logic. "Observed" is finite: the IDs the test saw in one server
// lifetime; panes the server created unannounced are covered by the pinned
// source proof, and no claim is made about arbitrary future uniqueness.
func checkFreshPaneID(seen []string, next string) error {
	if len(seen) == 0 {
		return errors.New("fresh pane ID judge misuse: no previously observed pane IDs")
	}
	if next == "" {
		return errors.New("successor pane ID is empty")
	}
	if slices.Contains(seen, next) {
		return fmt.Errorf("successor pane ID %q was already observed in this server lifetime (seen %q)", next, seen)
	}
	return nil
}
