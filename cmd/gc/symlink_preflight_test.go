package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/supervisor"
)

func TestSymlinkPreflight(t *testing.T) {
	for _, denied := range []bool{false, true} {
		name := "supported"
		if denied {
			name = "denied"
		}
		t.Run(name, func(t *testing.T) {
			var probeDir string
			err := symlinkPreflight("windows", func(target, link string) error {
				probeDir = filepath.Dir(link)
				if target != probeDir {
					t.Fatalf("target = %q, want probe directory %q", target, probeDir)
				}
				if denied {
					return os.ErrPermission
				}
				// Stand in for a link so the case passes without the privilege.
				return os.WriteFile(link, nil, 0o644)
			})
			if denied {
				if !errors.Is(err, os.ErrPermission) {
					t.Fatalf("error = %v, want permission failure", err)
				}
				for _, hint := range []string{"unavailable", "Developer Mode", "elevated"} {
					if !strings.Contains(err.Error(), hint) {
						t.Errorf("error %q is missing %q", err, hint)
					}
				}
			} else if err != nil {
				t.Fatalf("preflight: %v", err)
			}
			if probeDir == "" {
				t.Fatal("preflight did not attempt a symlink")
			}
			if _, err := os.Stat(probeDir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("probe directory was not removed: %v", err)
			}
		})
	}
}

func TestSymlinkPreflightDoesNothingOnUnix(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		if err := symlinkPreflight(goos, func(string, string) error {
			t.Fatal("Unix preflight attempted a symlink")
			return os.ErrPermission
		}); err != nil {
			t.Fatalf("%s preflight: %v", goos, err)
		}
	}
}

func TestCheckSymlinksOrSafeGit(t *testing.T) {
	denied := errors.New("symbolic links are unavailable")
	oldGit := errors.New("found Git 2.53.0.windows.4")
	pass := func() error { return nil }
	noSymlinks := func() error { return denied }

	t.Run("symlinks available", func(t *testing.T) {
		var stderr bytes.Buffer
		err := checkSymlinksOrSafeGit("start", pass, func() error {
			t.Error("checked git although symlinks are available")
			return oldGit
		}, &stderr)
		if err != nil || stderr.Len() != 0 {
			t.Fatalf("error = %v, stderr = %q, want neither", err, stderr.String())
		}
	})
	t.Run("safe git", func(t *testing.T) {
		var stderr bytes.Buffer
		if err := checkSymlinksOrSafeGit("start", noSymlinks, pass, &stderr); err != nil {
			t.Fatalf("refused: %v", err)
		}
		got := stderr.String()
		if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "gc start: warning: symbolic links are unavailable") || !strings.Contains(got, "gc doctor") {
			t.Fatalf("warning = %q, want one line naming gc doctor", got)
		}
	})
	t.Run("unsafe git", func(t *testing.T) {
		var stderr bytes.Buffer
		err := checkSymlinksOrSafeGit("start", noSymlinks, func() error { return oldGit }, &stderr)
		if !errors.Is(err, oldGit) || !errors.Is(err, denied) {
			t.Fatalf("error = %v, want both causes", err)
		}
		got := stderr.String()
		if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "gc start: refusing to run") || !strings.Contains(got, "2.53.0.windows.4") {
			t.Fatalf("refusal = %q, want one line naming the git version", got)
		}
	})
}

// stubSymlinksUnavailable denies symlinks and makes the git check return
// gitErr.
func stubSymlinksUnavailable(t *testing.T, gitErr error) {
	t.Helper()
	oldProbe, oldCheck := symlinkProbe, junctionGitCheck
	t.Cleanup(func() { symlinkProbe, junctionGitCheck = oldProbe, oldCheck })
	symlinkProbe = func() error { return errors.New("symbolic links are unavailable; test denial") }
	junctionGitCheck = func() error { return gitErr }
}

// Without symlinks but with a safe git, gc init and gc start warn and carry on: each reaches
// the next failure its arguments set up instead of stopping at the probe.
func TestInitAndStartWarnInsteadOfRefusingWithoutSymlinks(t *testing.T) {
	stubSymlinksUnavailable(t, nil)

	t.Run("init", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := newInitCmd(&stdout, &stderr)
		cmd.SetArgs([]string{"--storage", "bogus", filepath.Join(t.TempDir(), "city")})
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		if err := cmd.Execute(); err == nil {
			t.Fatal("gc init with a bogus --storage succeeded")
		}
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		if len(lines) < 2 || lines[0] != "gc init: warning: symbolic links are unavailable; test denial; continuing without symlinks, see gc doctor" || !strings.Contains(stderr.String(), "bogus") {
			t.Fatalf("stderr = %q, want the warning and then the --storage error", stderr.String())
		}
	})

	t.Run("start", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "not-a-city")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		cmd := newStartCmd(&stdout, &stderr)
		cmd.SetArgs([]string{dir})
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		if err := cmd.Execute(); err == nil {
			t.Fatal("gc start of an uninitialized directory succeeded")
		}
		got := stderr.String()
		if !strings.HasPrefix(got, "gc start: warning: symbolic links are unavailable; test denial") || !strings.Contains(got, "not in a city directory") {
			t.Fatalf("stderr = %q, want the warning and then the city-directory error", got)
		}
	})
}

// Without symlinks and with a git that deletes through junctions, every
// entry point refuses before it does any work.
func TestInitStartAndSupervisorRefuseWithoutSymlinksOnOldGit(t *testing.T) {
	stubSymlinksUnavailable(t, errors.New("found Git 2.53.0.windows.4"))
	checkRefusal := func(t *testing.T, command, stderr string) {
		t.Helper()
		if !strings.HasPrefix(stderr, "gc "+command+": refusing to run") || !strings.Contains(stderr, "2.53.0.windows.4") || strings.Count(stderr, "\n") != 1 {
			t.Fatalf("stderr = %q, want only the gc %s refusal", stderr, command)
		}
	}

	t.Run("init", func(t *testing.T) {
		city := filepath.Join(t.TempDir(), "city")
		var stdout, stderr bytes.Buffer
		cmd := newInitCmd(&stdout, &stderr)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{city})
		if err := cmd.Execute(); err == nil {
			t.Fatal("gc init succeeded")
		}
		checkRefusal(t, "init", stderr.String())
		if _, err := os.Lstat(city); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("refused gc init created %s: %v", city, err)
		}
	})

	t.Run("start", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := newStartCmd(&stdout, &stderr)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{t.TempDir()})
		if err := cmd.Execute(); err == nil {
			t.Fatal("gc start succeeded")
		}
		checkRefusal(t, "start", stderr.String())
	})

	t.Run("supervisor", func(t *testing.T) {
		gcHome := filepath.Join(t.TempDir(), "fresh-home")
		t.Setenv("GC_HOME", gcHome)
		oldLoadConfig := supervisorLoadConfig
		t.Cleanup(func() { supervisorLoadConfig = oldLoadConfig })
		supervisorLoadConfig = func(string) (supervisor.Config, error) {
			t.Error("the supervisor went on to load its config")
			return supervisor.Config{}, errors.New("not refused")
		}
		var stdout, stderr bytes.Buffer
		if code := runSupervisor(&stdout, &stderr); code != 1 {
			t.Fatalf("runSupervisor = %d, want 1", code)
		}
		checkRefusal(t, "supervisor", stderr.String())
		log, err := os.ReadFile(filepath.Join(gcHome, "supervisor.log"))
		if err != nil || !strings.Contains(string(log), "gc supervisor: refusing to run") {
			t.Fatalf("supervisor.log = %q, %v; want the refusal", log, err)
		}
	})
}

func TestWindowsSymlinksCheck(t *testing.T) {
	safeGit := func() error { return nil }
	for _, goos := range []string{"linux", "darwin"} {
		if c := newWindowsSymlinksCheck(goos, func() error { t.Fatal("probed on " + goos); return nil }, safeGit); c != nil {
			t.Fatalf("%s registered %s", goos, c.Name())
		}
	}

	ok := newWindowsSymlinksCheck("windows", func() error { return nil }, func() error {
		t.Error("checked git although symlinks are available")
		return nil
	})
	if ok.Name() != "windows-symlinks" || ok.CanFix() || ok.WarmupEligible() {
		t.Fatalf("check identity: name %q canFix %v warmup %v", ok.Name(), ok.CanFix(), ok.WarmupEligible())
	}
	if r := ok.Run(&doctor.CheckContext{}); r.Status != doctor.StatusOK {
		t.Fatalf("available: status %v, message %q", r.Status, r.Message)
	}

	denied := newWindowsSymlinksCheck("windows", func() error { return errors.New("test denial") }, safeGit)
	r := denied.Run(&doctor.CheckContext{})
	if r.Status != doctor.StatusWarning || r.Severity != doctor.SeverityAdvisory {
		t.Fatalf("unavailable: status %v severity %v", r.Status, r.Severity)
	}
	for _, want := range []string{"external bd", "junctions"} {
		if !strings.Contains(r.Message, want) {
			t.Errorf("message %q is missing %q", r.Message, want)
		}
	}
	details := strings.Join(r.Details, "\n")
	for _, want := range []string{"test denial", "no files are copied"} {
		if !strings.Contains(details, want) {
			t.Errorf("details %q are missing %q", details, want)
		}
	}
	if !strings.Contains(r.FixHint, "Developer Mode") {
		t.Errorf("fix hint %q does not name Developer Mode", r.FixHint)
	}

	blocked := newWindowsSymlinksCheck("windows", func() error { return errors.New("test denial") },
		func() error { return errors.New("found Git 2.53.0.windows.4") })
	r = blocked.Run(&doctor.CheckContext{})
	if r.Status != doctor.StatusError || r.Severity != doctor.SeverityBlocking {
		t.Fatalf("unsafe git: status %v severity %v", r.Status, r.Severity)
	}
	if !strings.Contains(r.Message, "refuses to run") {
		t.Errorf("message %q does not say gc refuses to run", r.Message)
	}
	if details := strings.Join(r.Details, "\n"); !strings.Contains(details, "test denial") || !strings.Contains(details, "2.53.0.windows.4") {
		t.Errorf("details %q do not name both causes", details)
	}
	for _, want := range []string{"Git for Windows 2.54.0 or later", "Developer Mode", "elevated"} {
		if !strings.Contains(r.FixHint, want) {
			t.Errorf("fix hint %q is missing %q", r.FixHint, want)
		}
	}
}
