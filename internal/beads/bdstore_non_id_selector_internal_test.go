package beads

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestIsBdIDSelector(t *testing.T) {
	for _, id := range []string{
		"bd-42", "bd-a3f8e9", "bd-a3f8e9.1", "bd-a3f8e9.1.2",
		"bead-me-up-3e9", "gc-wisp-dv78", "rig--pack__agent", "",
	} {
		if !isBdIDSelector(id) {
			t.Errorf("isBdIDSelector(%q) = false, want true", id)
		}
	}
	for _, id := range []string{
		"rig/agent.name", "a/b", "/x/y", "issues/team-a/bd-42", "x@y", "bd-a3f8e9@3", "bd-a3f8e9@current",
	} {
		if isBdIDSelector(id) {
			t.Errorf("isBdIDSelector(%q) = true, want false", id)
		}
	}
}

// TestBlockerStatusesAsksBdOnlyAboutBeadIDs: a blocker id that cannot be a
// bead id is absent, as bd 1.4 confirmed, and is never handed to bd show,
// whose bd 1.5 refuses a "/" selector mixed with bd IDs outright.
func TestBlockerStatusesAsksBdOnlyAboutBeadIDs(t *testing.T) {
	var shows [][]string
	s := NewBdStore(t.TempDir(), func(_, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "show" {
			shows = append(shows, append([]string(nil), args...))
			return []byte(`[{"id":"tst-1","title":"t","status":"open","issue_type":"task"}]`), nil
		}
		t.Errorf("unexpected bd %s", strings.Join(args, " "))
		return nil, errors.New("unexpected")
	})

	status, _, err := s.blockerStatuses([]string{"a/b", "/x/y", "x@y"})
	if err != nil || len(status) != 0 || len(shows) != 0 {
		t.Fatalf("blockerStatuses(non-ids) = %v, %v with %d bd show(s); want absent and no bd", status, err, len(shows))
	}

	status, _, err = s.blockerStatuses([]string{"tst-1", "rig/agent.name"})
	if err != nil {
		t.Fatalf("blockerStatuses: %v", err)
	}
	if status["tst-1"] != "open" || len(status) != 1 {
		t.Fatalf("blockerStatuses = %v, want only tst-1 open", status)
	}
	if len(shows) != 1 || slices.Contains(shows[0], "rig/agent.name") {
		t.Fatalf("bd show argv = %v, want one show without rig/agent.name", shows)
	}
}
