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
		"bead-me-up-3e9", "gc-wisp-dv78", "rig--pack__agent", "bd-a-",
	} {
		if !IsBdIDSelector(id) {
			t.Errorf("IsBdIDSelector(%q) = false, want true", id)
		}
	}
	for _, id := range []string{
		"rig/agent.name", "a/b", "/x/y", "//work/x", "issues/team-a/bd-42",
		"x@y", "bd-a3f8e9@3", "bd-a3f8e9@current",
		"--remote=x", "-Rx", "-R=x", "-bd-42", "--remote=x-1",
		"--db=/tmp/x", "-C/tmp/x", "-C", "--db", "--global", "--scope=x", "--database=x",
	} {
		if IsBdIDSelector(id) {
			t.Errorf("IsBdIDSelector(%q) = true, want false", id)
		}
	}
	// After "--" a leading '-' is literal; '/' and '@' are not.
	if !isBdIDOperand("-bd-42") || isBdIDOperand("a/b") || isBdIDOperand("x@y") {
		t.Error("isBdIDOperand must admit a leading '-' and refuse '/' and '@'")
	}
}

// TestBlockerStatusesAsksBdOnlyAboutBdIDOperands: a blocker id holding '/' or
// '@' is absent and never handed to bd show, whose bd 1.5 refuses a "/"
// selector mixed with bd IDs outright. One starting with '-' is looked up,
// after "--".
func TestBlockerStatusesAsksBdOnlyAboutBdIDOperands(t *testing.T) {
	var shows [][]string
	s := NewBdStore(t.TempDir(), func(_, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "show" {
			shows = append(shows, append([]string(nil), args...))
			return []byte(`[{"id":"tst-1","title":"t","status":"open","issue_type":"task"},{"id":"-tst-2","title":"t","status":"closed","issue_type":"task"}]`), nil
		}
		t.Errorf("unexpected bd %s", strings.Join(args, " "))
		return nil, errors.New("unexpected")
	})

	status, _, err := s.blockerStatuses([]string{"a/b", "/x/y", "//work/x", "x@y"})
	if err != nil || len(status) != 0 || len(shows) != 0 {
		t.Fatalf("blockerStatuses(path or pinned) = %v, %v with %d bd show(s); want absent and no bd", status, err, len(shows))
	}

	status, _, err = s.blockerStatuses([]string{"tst-1", "rig/agent.name", "-tst-2"})
	if err != nil {
		t.Fatalf("blockerStatuses: %v", err)
	}
	if status["tst-1"] != "open" || status["-tst-2"] != "closed" || len(status) != 2 {
		t.Fatalf("blockerStatuses = %v, want tst-1 open and -tst-2 closed", status)
	}
	want := []string{"show", "--json", "--", "tst-1", "-tst-2"}
	if len(shows) != 1 || !slices.Equal(shows[0], want) {
		t.Fatalf("bd show argv = %v, want one %v", shows, want)
	}
}

// setMetadataBatchAll refuses an id BdStore never addresses as a bead id
// itself, whatever its caller checked.
func TestSetMetadataBatchAllRefusesANonIDWithoutBd(t *testing.T) {
	s := NewBdStore(t.TempDir(), func(_, _ string, args ...string) ([]byte, error) {
		t.Errorf("unexpected bd %s", strings.Join(args, " "))
		return nil, errors.New("unexpected")
	})
	for _, id := range []string{"a/b", "x@y", "-Rx"} {
		if err := s.setMetadataBatchAll([]string{"tst-1", id}, map[string]string{"k": "v"}); !errors.Is(err, ErrNotBeadID) {
			t.Errorf("setMetadataBatchAll([tst-1 %q]) = %v, want ErrNotBeadID", id, err)
		}
	}
}

// bdWriteTarget names the bead after "--" for write-conflict telemetry.
func TestBdWriteTargetReadsTheIDAfterDoubleDash(t *testing.T) {
	for _, tc := range []struct {
		args []string
		op   string
		id   string
	}{
		{[]string{"update", "--json", "--title", "t", "--", "bd-1"}, "update", "bd-1"},
		{[]string{"close", "--force", "--json", "--reason", "r", "--", "bd-2", "bd-3"}, "close", "bd-2"},
		{[]string{"dep", "add", "--type", "blocks", "--", "bd-4", "bd-5"}, "dep", "bd-4"},
		{[]string{"delete", "--force", "--"}, "delete", ""},
	} {
		op, id := bdWriteTarget(tc.args)
		if op != tc.op || id != tc.id {
			t.Errorf("bdWriteTarget(%q) = %q, %q; want %q, %q", tc.args, op, id, tc.op, tc.id)
		}
	}
}
