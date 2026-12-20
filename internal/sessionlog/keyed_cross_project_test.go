package sessionlog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeKeyedTranscript(t *testing.T, projects, slug, key string, mtime time.Time) string {
	t.Helper()
	dir := filepath.Join(projects, slug)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, key+".jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return path
}

// A session whose provider ran in another directory than the bead's work_dir
// (its process cwd moved) writes its keyed transcript under that directory's
// project slug. The key names one conversation, so a reader finds it there.
func TestFindSessionFileByIDFindsKeyUnderAnotherProjectDir(t *testing.T) {
	projects := t.TempDir()
	key := "2a7799d0-1111-4222-8333-444444444444"
	want := writeKeyedTranscript(t, projects, "-home-u-elsewhere-task", key, time.Now())
	writeKeyedTranscript(t, projects, "-home-u-city-project", "99999999-0000-4000-8000-000000000000", time.Now())

	if got := FindSessionFileByIDAnyProject([]string{projects}, "/home/u/city/project", key); got != want {
		t.Fatalf("keyed transcript = %q, want the one under the other project dir %q", got, want)
	}
	// The exact lookup a resume probe uses stays on the work dir's project
	// dirs: the provider resumes only conversations of its launch directory.
	if got := FindSessionFileByID([]string{projects}, "/home/u/city/project", key); got != "" {
		t.Fatalf("exact keyed lookup = %q, want no file outside the work dir's project dirs", got)
	}
}

// The work_dir's own project dir stays first: a copy of the key elsewhere does
// not displace it, even when newer.
func TestFindSessionFileByIDPrefersWorkDirProjectDir(t *testing.T) {
	projects := t.TempDir()
	key := "3b8800e1-1111-4222-8333-444444444444"
	want := writeKeyedTranscript(t, projects, "-home-u-city-project", key, time.Now().Add(-time.Hour))
	writeKeyedTranscript(t, projects, "-home-u-elsewhere", key, time.Now())

	if got := FindSessionFileByIDAnyProject([]string{projects}, "/home/u/city/project", key); got != want {
		t.Fatalf("keyed transcript = %q, want the work_dir one %q", got, want)
	}
}

func TestFindSessionFileByIDUnknownKeyStaysUnresolved(t *testing.T) {
	projects := t.TempDir()
	writeKeyedTranscript(t, projects, "-home-u-city-project", "99999999-0000-4000-8000-000000000000", time.Now())
	if got := FindSessionFileByIDAnyProject([]string{projects}, "/home/u/city/project", "4c9911f2-1111-4222-8333-444444444444"); got != "" {
		t.Fatalf("an unknown key resolved to %q, want no file", got)
	}
}
