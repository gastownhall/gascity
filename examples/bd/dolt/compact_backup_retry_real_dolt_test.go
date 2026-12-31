//go:build (integration || dolt_integration) && unix

package dolt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Real-Dolt regressions for #10239: a file:// backup remote that missed a push
// must catch up, and one that missed nothing must keep up across flattens.

type backupRetryCity struct {
	*historyProtectionCity
	origin string
	backup string
	marker string
}

// newBackupRetryCity starts a city whose database already has its watermark,
// with an authoritative remote and a file:// backup that both hold its HEAD.
func newBackupRetryCity(t *testing.T) *backupRetryCity {
	t.Helper()
	c := &backupRetryCity{historyProtectionCity: newHistoryProtectionCity(t)}
	c.origin, c.backup = filepath.Join(t.TempDir(), "origin"), filepath.Join(t.TempDir(), "backup")
	for _, dir := range []string{c.origin, c.backup} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c.marker = filepath.Join(c.city, ".gc", "runtime", "packs", "dolt", "compact-pending-push-backup", "beads.backup")
	seedTeamHistory(t, c.dolt, c.dbDir(), 2)
	runDoltForCompactTest(t, c.dolt, c.dbDir(), "remote", "add", "origin", "file://"+c.origin)
	runDoltForCompactTest(t, c.dolt, c.dbDir(), "remote", "add", "backup", "file://"+c.backup)
	c.start()
	c.compactWindow()
	c.push("origin")
	c.push("backup")
	return c
}

func (c *backupRetryCity) push(remote string) {
	c.t.Helper()
	c.sql("CALL DOLT_PUSH('--force', '" + remote + "', 'main')")
}

func (c *backupRetryCity) compactWindow() string {
	c.t.Helper()
	return c.compact("GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=3")
}

// breakBackup hides the backup, as an unmounted volume would, and returns a
// function that brings it back.
func (c *backupRetryCity) breakBackup() func() {
	c.t.Helper()
	away := c.backup + ".away"
	if err := os.Rename(c.backup, away); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(c.backup, []byte("not a directory"), 0o600); err != nil {
		c.t.Fatal(err)
	}
	return func() {
		c.t.Helper()
		if err := os.Remove(c.backup); err != nil {
			c.t.Fatal(err)
		}
		if err := os.Rename(away, c.backup); err != nil {
			c.t.Fatal(err)
		}
	}
}

// remoteHead reads a remote's main from a fresh clone, never from the city's
// own tracking refs.
func (c *backupRetryCity) remoteHead(dir string) string {
	c.t.Helper()
	parent := c.t.TempDir()
	runDoltForCompactTest(c.t, c.dolt, parent, "clone", "file://"+dir, "probe")
	out := runDoltForCompactTest(c.t, c.dolt, filepath.Join(parent, "probe"), "sql", "-r", "csv", "-q", "SELECT HASHOF('HEAD')")
	lines := strings.Fields(out)
	return lines[len(lines)-1]
}

func (c *backupRetryCity) assertBackupCurrent(out string) {
	c.t.Helper()
	if got, want := c.remoteHead(c.backup), c.head(); got != want {
		c.t.Fatalf("backup HEAD = %s, want the local HEAD %s\n%s", got, want, out)
	}
	if _, err := os.Stat(c.marker); !os.IsNotExist(err) {
		c.t.Fatalf("backup is current but its marker remains (stat err=%v)\n%s", err, out)
	}
}

func (c *backupRetryCity) assertBackupPending(want, out string) {
	c.t.Helper()
	if _, err := os.Stat(c.marker); err != nil {
		c.t.Fatalf("missed backup push left no marker: %v\n%s", err, out)
	}
	if got := c.remoteHead(c.backup); got != want {
		c.t.Fatalf("backup HEAD = %s, want it untouched at %s\n%s", got, want, out)
	}
}

func TestCompactBackupRetryRealDoltBelowThreshold(t *testing.T) {
	c := newBackupRetryCity(t)
	old := c.head()
	c.addCommits(100, 4)
	restore := c.breakBackup()
	out := c.compactWindow()
	restore()
	c.assertBackupPending(old, out)
	if got := c.remoteHead(c.origin); got != c.head() {
		t.Fatalf("a failed backup push held back origin: %s\n%s", got, out)
	}

	out = c.compactWindow()
	if !strings.Contains(out, "below_threshold=3") {
		t.Fatalf("the retry must not depend on another flatten:\n%s", out)
	}
	c.assertBackupCurrent(out)
}

func TestCompactBackupRetryRealDoltAfterMissedFlattens(t *testing.T) {
	c := newBackupRetryCity(t)
	old := c.head()
	restore := c.breakBackup()
	var out string
	for i := 1; i <= 2; i++ {
		c.addCommits(100*i, 4)
		out = c.compactWindow()
	}
	restore()
	c.assertBackupPending(old, out)
	c.assertBackupCurrent(c.compactWindow())
}

func TestCompactBackupRealDoltFollowsEveryFlatten(t *testing.T) {
	c := newBackupRetryCity(t)
	for i := 1; i <= 3; i++ {
		c.addCommits(100*i, 4)
		c.assertBackupCurrent(c.compactWindow())
	}
}

// A backup holding commits this database never had is not overwritten.
func TestCompactBackupRetryRealDoltKeepsForeignCommits(t *testing.T) {
	c := newBackupRetryCity(t)
	clone := filepath.Join(t.TempDir(), "clone")
	runDoltForCompactTest(t, c.dolt, filepath.Dir(clone), "clone", "file://"+c.backup, "clone")
	runDoltForCompactTest(t, c.dolt, clone, "config", "--local", "--add", "user.name", "other writer")
	runDoltForCompactTest(t, c.dolt, clone, "config", "--local", "--add", "user.email", "other@example.invalid")
	runDoltForCompactTest(t, c.dolt, clone, "sql", "-q", "INSERT INTO beads VALUES (900, 'foreign')")
	runDoltForCompactTest(t, c.dolt, clone, "commit", "-Am", "foreign commit")
	runDoltForCompactTest(t, c.dolt, clone, "push", "origin", "main")
	foreign := c.remoteHead(c.backup)

	c.addCommits(100, 4)
	c.assertBackupPending(foreign, c.compactWindow())
	c.assertBackupPending(foreign, c.compactWindow())
	c.addCommits(200, 4)
	c.assertBackupPending(foreign, c.compactWindow())
}
