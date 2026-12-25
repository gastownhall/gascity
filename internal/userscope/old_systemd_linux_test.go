package userscope

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOldSystemdUnavailableAfterRetry(t *testing.T) {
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
echo 'retry: user bus is unavailable' >&2
exit 42
`, log)
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var reports []error
	wrapper := &Wrapper{Unavailable: func(slice string, err error) {
		if slice != "test-old.slice" {
			t.Errorf("reported slice = %q", slice)
		}
		reports = append(reports, err)
	}}
	argv := []string{"dolt", "sql-server", "${LITERAL}", "$$"}
	for i := 0; i < 3; i++ {
		got, wrapped := wrapper.WrapScope(Scope{Slice: "test-old.slice"}, argv)
		if wrapped || !slices.Equal(got, argv) || wrapper.Active("test-old.slice") {
			t.Errorf("call %d = %q, wrapped=%v; failed retry must remain unavailable", i, got, wrapped)
		}
	}
	if len(reports) != 1 || !strings.Contains(reports[0].Error(), "retry: user bus is unavailable") || strings.Contains(reports[0].Error(), "unrecognized option") {
		t.Errorf("Unavailable reports = %v, want the retry error once", reports)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(calls) != 2 {
		t.Fatalf("probe calls = %d, want two cached calls: %q", len(calls), data)
	}
	if !strings.Contains(calls[0], "--expand-environment=no") || strings.Contains(calls[1], "--expand-environment") {
		t.Errorf("probe negotiation = %q, want option probe then option-free retry", calls)
	}
}
