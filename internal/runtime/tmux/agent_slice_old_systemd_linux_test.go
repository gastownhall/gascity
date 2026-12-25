package tmux

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
)

func TestAgentSliceOldSystemdRemainsScoped(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	body := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
for arg do
  if [ "$arg" = --expand-environment=no ]; then
    echo 'unrecognized option --expand-environment=no' >&2
    exit 64
  fi
done
exit 0
`, log)
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var warnings strings.Builder
	wrapper := &agentSliceWrapper{warn: &warnings}
	command := `exec env LITERAL='${HOME}' sh -c 'printf "$$"'`
	want := []string{"systemd-run", "--user", "--scope", "--slice=test-old-agent.slice", "--collect", "--quiet", "--", "sh", "-c", command}
	for i := 0; i < 3; i++ {
		got := wrapper.wrap("test-old-agent.slice", command)
		if !slices.Equal(shellquote.Split(got), want) {
			t.Errorf("pane call %d = %q, want scope without the unsupported option and unchanged child %q", i, got, want)
		}
	}
	if warnings.Len() != 0 {
		t.Errorf("available scopes warned: %q", warnings.String())
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(calls) != 2 || !strings.Contains(calls[0], "--expand-environment=no") || strings.Contains(calls[len(calls)-1], "--expand-environment") {
		t.Errorf("pane wrapper did not negotiate and cache old-systemd support: %q", calls)
	}
}
