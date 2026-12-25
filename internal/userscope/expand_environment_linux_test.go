//go:build linux

package userscope

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The CLI fake owns option support and availability independently. It models
// expansion of two controlled literals when a new systemd gets no opt-out,
// then execs the actual test child; it never reaches a host user manager.
func fakeExpansionSystemd(t *testing.T, mode string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	body := fmt.Sprintf(`#!/bin/bash
printf 'CALL\n' >> %q
printf '%%s\n' "$@" >> %q
mode=%q
case "$mode" in
bus) echo 'Failed to connect to bus: No medium found' >&2; exit 1 ;;
permission) echo 'Failed to start transient scope: Access denied' >&2; exit 1 ;;
other_option) echo "systemd-run: unrecognized option '--different-option'" >&2; exit 1 ;;
esac
expand=yes
while [[ $# -gt 0 && "$1" != -- ]]; do
  if [[ "$1" == --expand-environment=no ]]; then
    if [[ "$mode" == old ]]; then
      echo "systemd-run: unrecognized option '--expand-environment=no'" >&2
      exit 1
    fi
    expand=no
  fi
  shift
done
[[ $# -gt 0 ]] || exit 2
shift
args=("$@")
if [[ "$mode" == supported && "$expand" == yes ]]; then
  for i in "${!args[@]}"; do
    args[$i]="${args[$i]//\$\{GC_SCOPE_LITERAL\}/expanded}"
    args[$i]="${args[$i]//\$\$/expanded-pid}"
  done
fi
exec "${args[@]}"
`, log, log, mode)
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestWrapScopeNegotiatesLiteralEnvironmentOption(t *testing.T) {
	for _, tc := range []struct {
		mode            string
		probes, options int
	}{
		{"supported", 1, 1},
		{"old", 2, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			log := fakeExpansionSystemd(t, tc.mode)
			reported := 0
			w := &Wrapper{Unavailable: func(string, error) { reported++ }}
			argv := []string{"/bin/sh", "-c", `printf '%s' "$1"`, "child", `${GC_SCOPE_LITERAL} $$`}
			for call := 0; call < 3; call++ {
				got, wrapped := w.WrapScope(Scope{Slice: "test.slice", Unit: "literal.scope", Description: "literal test"}, argv)
				if !wrapped || len(got) == 0 || got[0] != "systemd-run" || !slices.Contains(got, "--scope") || !slices.Contains(got, "--slice=test.slice") {
					t.Fatalf("WrapScope = %q, %t; want scoped containment", got, wrapped)
				}
				n := 0
				for _, arg := range got {
					if arg == "--expand-environment=no" {
						n++
					}
				}
				if n != tc.options {
					t.Errorf("option count = %d, want %d: %q", n, tc.options, got)
				}
				sep := slices.Index(got, "--")
				if sep < 0 || !slices.Equal(got[sep+1:], argv) {
					t.Errorf("child argv changed: %q", got)
				}
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(calls), "CALL\n"); n != tc.probes {
				t.Errorf("probe count = %d, want %d: %s", n, tc.probes, calls)
			}
			if !strings.Contains(string(calls), "--expand-environment=no\n") {
				t.Error("probe did not test the exact expansion option")
			}
			if reported != 0 {
				t.Errorf("Unavailable calls = %d for an available scope", reported)
			}
		})
	}
}

func TestWrapScopeLiteralArgumentsReachChild(t *testing.T) {
	for _, mode := range []string{"supported", "old"} {
		t.Run(mode, func(t *testing.T) {
			fakeExpansionSystemd(t, mode)
			w := &Wrapper{}
			payload := `${GC_SCOPE_LITERAL} $$`
			argv, wrapped := w.WrapScope(Scope{Slice: "test.slice"}, []string{"/bin/sh", "-c", `printf '%s' "$1"`, "child", payload})
			if !wrapped {
				t.Fatal("available systemd must keep the child scoped")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
			if err != nil {
				t.Fatalf("scoped child: %v: %s", err, out)
			}
			if string(out) != payload {
				t.Errorf("child saw %q, want literal %q", out, payload)
			}
		})
	}
}

func TestWrapScopeOtherProbeFailuresKeepUnavailableFallback(t *testing.T) {
	for _, mode := range []string{"bus", "permission", "other_option"} {
		t.Run(mode, func(t *testing.T) {
			log := fakeExpansionSystemd(t, mode)
			var reports []error
			w := &Wrapper{Unavailable: func(_ string, err error) { reports = append(reports, err) }}
			argv := []string{"command", `${GC_SCOPE_LITERAL} $$`}
			for call := 0; call < 3; call++ {
				got, wrapped := w.WrapScope(Scope{Slice: "test.slice"}, argv)
				if wrapped || !slices.Equal(got, argv) {
					t.Errorf("unavailable scope = %q, %t; want original argv", got, wrapped)
				}
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(calls), "CALL\n"); n != 1 {
				t.Errorf("unrelated probe failure retried as unsupported: %d calls", n)
			}
			if len(reports) != 1 || reports[0] == nil {
				t.Errorf("unavailable reports = %v, want one real error", reports)
			}
		})
	}
}
