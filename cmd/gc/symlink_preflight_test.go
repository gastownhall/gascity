package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/doctor"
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

func TestWarnIfSymlinksUnavailable(t *testing.T) {
	var stderr bytes.Buffer
	warnIfSymlinksUnavailable("start", func() error { return nil }, &stderr)
	if stderr.Len() != 0 {
		t.Fatalf("warning with symlinks available: %q", stderr.String())
	}
	warnIfSymlinksUnavailable("start", func() error { return errors.New("symbolic links are unavailable") }, &stderr)
	got := stderr.String()
	if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "gc start: warning: symbolic links are unavailable") || !strings.Contains(got, "gc doctor") {
		t.Fatalf("warning = %q, want one line naming gc doctor", got)
	}
}

// Without symlinks, gc init and gc start warn and carry on: each reaches
// the next failure its arguments set up instead of stopping at the probe.
func TestInitAndStartWarnInsteadOfRefusingWithoutSymlinks(t *testing.T) {
	old := symlinkProbe
	t.Cleanup(func() { symlinkProbe = old })
	symlinkProbe = func() error { return errors.New("symbolic links are unavailable; test denial") }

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

func TestWindowsSymlinksCheck(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		if c := newWindowsSymlinksCheck(goos, func() error { t.Fatal("probed on " + goos); return nil }); c != nil {
			t.Fatalf("%s registered %s", goos, c.Name())
		}
	}

	ok := newWindowsSymlinksCheck("windows", func() error { return nil })
	if ok.Name() != "windows-symlinks" || ok.CanFix() || ok.WarmupEligible() {
		t.Fatalf("check identity: name %q canFix %v warmup %v", ok.Name(), ok.CanFix(), ok.WarmupEligible())
	}
	if r := ok.Run(&doctor.CheckContext{}); r.Status != doctor.StatusOK {
		t.Fatalf("available: status %v, message %q", r.Status, r.Message)
	}

	denied := newWindowsSymlinksCheck("windows", func() error { return errors.New("test denial") })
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
}
