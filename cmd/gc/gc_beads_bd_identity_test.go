//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnsureDoltIdentityErrorMessages exercises the ensure_dolt_identity
// helper from examples/bd/assets/scripts/gc-beads-bd.sh against stub `dolt`
// and `git` binaries on PATH. The bug being guarded against: when a user
// has set ONLY `dolt config --global --add user.name`, the previous
// implementation reported "git user.name not available" and told the user
// to set user.name (which they already had). The corrected helper reports
// the field that is actually missing — user.email.
func TestEnsureDoltIdentityErrorMessages(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	root := repoRootForLint(t)
	scriptPath := filepath.Join(root, "examples", "bd", "assets", "scripts", "gc-beads-bd.sh")
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	fnSrc := extractShellFunction(t, string(scriptBytes), "ensure_dolt_identity")

	type fakeStore struct {
		name  string
		email string
	}
	type wantOutcome struct {
		exitOK             bool
		mustContain        []string
		mustNotContain     []string
		expectDoltNameSet  string
		expectDoltEmailSet string
	}
	cases := []struct {
		name string
		dolt fakeStore
		git  fakeStore
		want wantOutcome
	}{
		{
			name: "dolt_has_both_returns_ok",
			dolt: fakeStore{name: "Roger", email: "roger@example.com"},
			want: wantOutcome{exitOK: true},
		},
		{
			name: "dolt_only_name_git_empty_reports_email_missing_not_name",
			dolt: fakeStore{name: "Roger"},
			want: wantOutcome{
				exitOK:         false,
				mustContain:    []string{"user.email"},
				mustNotContain: []string{`add user.name "Your Name"`},
			},
		},
		{
			name: "dolt_only_email_git_empty_reports_name_missing_not_email",
			dolt: fakeStore{email: "roger@example.com"},
			want: wantOutcome{
				exitOK:         false,
				mustContain:    []string{"user.name"},
				mustNotContain: []string{`add user.email "you@example.com"`},
			},
		},
		{
			name: "dolt_empty_git_empty_reports_both_missing",
			want: wantOutcome{
				exitOK:      false,
				mustContain: []string{"user.name", "user.email"},
			},
		},
		{
			name: "dolt_empty_git_has_both_backfills_dolt",
			git:  fakeStore{name: "Roger", email: "roger@example.com"},
			want: wantOutcome{
				exitOK:             true,
				expectDoltNameSet:  "Roger",
				expectDoltEmailSet: "roger@example.com",
			},
		},
		{
			name: "dolt_name_git_email_backfills_only_email",
			dolt: fakeStore{name: "Roger"},
			git:  fakeStore{email: "roger@example.com"},
			want: wantOutcome{
				exitOK:             true,
				expectDoltEmailSet: "roger@example.com",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			writeFakeDolt(t, binDir, tc.dolt.name, tc.dolt.email)
			writeFakeGit(t, binDir, tc.git.name, tc.git.email)

			doltLog := filepath.Join(binDir, "dolt-set.log")
			origPath := os.Getenv("PATH")

			script := fnSrc + "\n" +
				"die() { printf '%s\\n' \"$*\" >&2; exit 1; }\n" +
				"ensure_dolt_identity\n"

			_, stderr, runErr := runGCBeadsBdCommand(t, append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+origPath,
				"FAKE_DOLT_LOG="+doltLog,
			), "bash", "-c", script)

			if tc.want.exitOK {
				if runErr != nil {
					t.Fatalf("expected success, got %v\nstderr:\n%s", runErr, stderr)
				}
			} else {
				if runErr == nil {
					t.Fatalf("expected non-zero exit, got success\nstderr:\n%s", stderr)
				}
			}
			out := stderr
			for _, frag := range tc.want.mustContain {
				if !strings.Contains(out, frag) {
					t.Errorf("stderr missing %q:\n%s", frag, out)
				}
			}
			for _, frag := range tc.want.mustNotContain {
				if strings.Contains(out, frag) {
					t.Errorf("stderr should not contain %q (it is misleading guidance):\n%s", frag, out)
				}
			}
			if tc.want.expectDoltNameSet != "" {
				if !logContains(doltLog, "set user.name "+tc.want.expectDoltNameSet) {
					t.Errorf("expected dolt user.name to be set to %q; log:\n%s",
						tc.want.expectDoltNameSet, readFile(doltLog))
				}
			}
			if tc.want.expectDoltEmailSet != "" {
				if !logContains(doltLog, "set user.email "+tc.want.expectDoltEmailSet) {
					t.Errorf("expected dolt user.email to be set to %q; log:\n%s",
						tc.want.expectDoltEmailSet, readFile(doltLog))
				}
			}
		})
	}
}

func writeFakeDolt(t *testing.T, dir, name, email string) {
	t.Helper()
	body := `#!/usr/bin/env bash
# Stub: only handles "config --global --get|--add user.name|user.email".
set -e
log_file=${FAKE_DOLT_LOG:-/dev/null}
case "$1 $2" in
  "config --global")
    case "$3" in
      --get)
        case "$4" in
          user.name)
` + emitGetIf(name) + `
            ;;
          user.email)
` + emitGetIf(email) + `
            ;;
        esac
        ;;
      --add)
        echo "set $4 $5" >> "$log_file"
        exit 0
        ;;
    esac
    ;;
esac
exit 0
`
	writeExecutable(t, filepath.Join(dir, "dolt"), body)
}

func writeFakeGit(t *testing.T, dir, name, email string) {
	t.Helper()
	body := `#!/usr/bin/env bash
set -e
case "$1 $2" in
  "config --global")
    case "$3" in
      user.name)
` + emitGetIf(name) + `
        ;;
      user.email)
` + emitGetIf(email) + `
        ;;
    esac
    ;;
esac
exit 0
`
	writeExecutable(t, filepath.Join(dir, "git"), body)
}

func emitGetIf(value string) string {
	if value == "" {
		return "            exit 1"
	}
	return "            echo " + value + "; exit 0"
}

func logContains(path, want string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), want)
}

func readFile(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

// TestEnsureBeadsRoleReadsEffectiveConfig guards ensure_beads_role: a
// beads.role set only through include.path (which `git config --global`
// ignores) must leave the global file untouched, and the default is written
// only when git reports the key missing. A blank value or a read failure is
// reported as one warning on stderr, writes nothing and still succeeds, the
// control flow the helper had when `git config --global` found the key.
func TestEnsureBeadsRoleReadsEffectiveConfig(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := repoRootForLint(t)
	scriptBytes, err := os.ReadFile(filepath.Join(root, "examples", "bd", "assets", "scripts", "gc-beads-bd.sh"))
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	fnSrc := extractShellFunction(t, string(scriptBytes), "ensure_beads_role")

	includeOnly := "[include]\n\tpath = .gitconfig.local\n"
	contributor := "[beads]\n\trole = contributor\n"
	cases := []struct {
		name         string
		global       string
		local        string // contents of the included file; empty = no included file
		repoConfig   string // local config of the directory argument; empty = plain directory
		unsearchable bool   // directory argument exists but cannot be entered
		wantWrite    bool
		wantWarn     string // substring of the single stderr warning; empty = no warning
	}{
		{name: "absent", global: "", wantWrite: true},
		{name: "direct", global: contributor},
		{name: "included", global: includeOnly, local: "[beads]\n\trole = maintainer\n"},
		{name: "included_empty", global: includeOnly, local: "[beads]\n\trole =\n", wantWarn: "beads.role is blank in git config"},
		{name: "included_whitespace", global: includeOnly, local: "[beads]\n\trole = \" \"\n", wantWarn: "beads.role is blank in git config"},
		{name: "malformed_repo_config", global: contributor, repoConfig: "not valid\n", wantWarn: "cannot read beads.role"},
		{name: "blank_repo_override", global: contributor, repoConfig: "[beads]\n\trole =\n", wantWarn: "blank in git config (file:.git/config)"},
		{name: "unsearchable_dir", global: contributor, unsearchable: true, wantWarn: "cannot read beads.role"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.unsearchable && os.Geteuid() == 0 {
				t.Skip("root bypasses directory permissions")
			}
			home := t.TempDir()
			cfg := filepath.Join(home, ".gitconfig")
			if err := os.WriteFile(cfg, []byte(tc.global), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.local != "" {
				if err := os.WriteFile(filepath.Join(home, ".gitconfig.local"), []byte(tc.local), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			dir := home
			if tc.repoConfig != "" {
				dir = filepath.Join(home, "city")
				gitDir := filepath.Join(dir, ".git")
				for _, d := range []string{"objects", "refs"} {
					if err := os.MkdirAll(filepath.Join(gitDir, d), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(tc.repoConfig), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsearchable {
				dir = filepath.Join(home, "city")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
			}
			script := "set -e\ndie() { echo \"$*\" >&2; exit 1; }\n" + fnSrc + "\nensure_beads_role \"$1\"\n"
			// t.TempDir does not stop git from discovering a parent
			// repository when TMPDIR sits inside one; cap discovery at the
			// fixture's parent.
			ceiling, err := filepath.EvalSymlinks(filepath.Dir(home))
			if err != nil {
				t.Fatal(err)
			}
			env := []string{
				"PATH=" + os.Getenv("PATH"),
				"HOME=" + home,
				"GIT_CONFIG_GLOBAL=" + cfg,
				"GIT_CONFIG_NOSYSTEM=1",
				"GIT_CEILING_DIRECTORIES=" + ceiling,
			}
			_, stderr, runErr := runGCBeadsBdCommand(t, env, "sh", "-c", script, "sh", dir)
			if runErr != nil {
				t.Fatalf("ensure_beads_role failed: %v\nstderr: %s", runErr, stderr)
			}
			warnings := 0
			for _, line := range strings.Split(stderr, "\n") {
				if strings.Contains(line, "warning:") {
					warnings++
					if !strings.Contains(line, tc.wantWarn) {
						t.Errorf("warning %q does not contain %q", line, tc.wantWarn)
					}
				}
			}
			wantWarnings := 0
			if tc.wantWarn != "" {
				wantWarnings = 1
			}
			if warnings != wantWarnings {
				t.Errorf("warning lines = %d, want %d; stderr:\n%s", warnings, wantWarnings, stderr)
			}
			got, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatal(err)
			}
			wrote := string(got) != tc.global
			if wrote != tc.wantWrite {
				t.Errorf("wrote default = %v, want %v; global config:\n%s", wrote, tc.wantWrite, got)
			}
		})
	}
}
