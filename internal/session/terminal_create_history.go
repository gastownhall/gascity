package session

import (
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// LatestEphemeralTerminalFailures returns the latest valid terminal failure
// grouped by template and resolved worker directory. It reads open and closed
// history alike (a failed-create row is closed at once, so the open set alone
// never sees it) in one session-store scan, so a controller pass can share the
// result across several pool templates. Rows stamped after notAfter are
// skipped, since a failure cannot postdate the moment it is asked about, as
// are rows with no terminal-error reason or with a missing or unparseable
// timestamp. A failed read is returned as an error, never as "no history", so
// the caller decides how to degrade.
func (s *Store) LatestEphemeralTerminalFailures(notAfter time.Time) (map[string]map[string]time.Time, error) {
	latestByTemplate := make(map[string]map[string]time.Time)
	if s == nil || s.store == (beads.SessionStore{}) {
		return latestByTemplate, nil
	}
	rows, err := ListAllSessionBeads(s.store, beads.ListQuery{
		IncludeClosed:  true,
		HasMetadataKey: "provider_terminal_error",
		Metadata: map[string]string{
			"session_origin": "ephemeral",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("listing ephemeral session history: %w", err)
	}
	for _, row := range rows {
		if row.Metadata["session_origin"] != "ephemeral" ||
			strings.TrimSpace(row.Metadata["provider_terminal_error"]) == "" {
			continue
		}
		failedAt, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(row.Metadata["provider_terminal_error_at"]))
		if parseErr != nil || failedAt.After(notAfter) {
			continue
		}
		template := row.Metadata["template"]
		workDir := WorkerDirFromInfo(infoFromPersistedBead(row))
		byWorkDir := latestByTemplate[template]
		if byWorkDir == nil {
			byWorkDir = make(map[string]time.Time)
			latestByTemplate[template] = byWorkDir
		}
		if latest, ok := byWorkDir[workDir]; !ok || failedAt.After(latest) {
			byWorkDir[workDir] = failedAt
		}
	}
	return latestByTemplate, nil
}
