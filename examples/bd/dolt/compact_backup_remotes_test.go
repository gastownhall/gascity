//go:build unix

package dolt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCompactScriptReconcilesFileBackupRemoteAlongsideOrigin asserts that a
// file:// backup remote gets fetched and pushed using the same
// push_remote_after_compaction protocol as the authoritative remote, right
// alongside the origin push, with no separate opt-in required.
func TestCompactScriptReconcilesFileBackupRemoteAlongsideOrigin(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	out, err := fixture.run(t, "backup_remote_reconcile", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should succeed with a reconcilable file:// backup remote: %v\n%s", err, out)
	}

	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)

	if !strings.Contains(log, "DOLT_FETCH('backup')") {
		t.Fatalf("file:// backup remote must be fetched during compaction:\n%s", log)
	}
	if !strings.Contains(log, "DOLT_PUSH('--force', '--set-upstream', 'backup', 'main')") {
		t.Fatalf("file:// backup remote must be pushed using the same protocol as origin:\n%s", log)
	}

	primaryMarker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(primaryMarker); !os.IsNotExist(err) {
		t.Fatalf("origin push succeeded; must not leave a pending-push marker (stat err=%v)", err)
	}
	backupMarker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push-backup", "beads.backup")
	if _, err := os.Stat(backupMarker); !os.IsNotExist(err) {
		t.Fatalf("backup push succeeded; must not leave a backup pending-push marker (stat err=%v)", err)
	}
}

// TestCompactScriptIsolatesBackupPushFailureFromPrimaryPush asserts that a
// failed push to a file:// backup remote is deferred into its own
// compact-pending-push-backup marker, namespaced separately from the
// authoritative remote's compact-pending-push marker, and never blocks or
// fails the authoritative push.
func TestCompactScriptIsolatesBackupPushFailureFromPrimaryPush(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	out, err := fixture.run(t, "backup_remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("a failed backup push must not fail the overall compact run: %v\n%s", err, out)
	}

	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)

	if !strings.Contains(log, "DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") {
		t.Fatalf("authoritative remote must still be pushed when the backup push fails:\n%s", log)
	}

	primaryMarker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(primaryMarker); !os.IsNotExist(err) {
		t.Fatalf("origin push succeeded; a failing backup push must not create a primary pending-push marker (stat err=%v)", err)
	}

	backupMarker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push-backup", "beads.backup")
	if _, err := os.Stat(backupMarker); err != nil {
		t.Fatalf("failed backup push must be deferred into a compact-pending-push-backup marker: %v\n%s", err, out)
	}
	if remote := compactMarkerValue(t, backupMarker, "remote"); remote != "backup" {
		t.Fatalf("backup marker must record remote=backup, got %q", remote)
	}
}

// TestCompactScriptExcludesNonFileRemotesAndAuthoritativeFromBackupReconciliation
// asserts that backup reconciliation only ever targets file:// remotes other
// than the authoritative remote: a non-file:// remote (e.g. a second hosted
// mirror) is never fetched or pushed as a backup, and the authoritative
// remote is never reconciled a second time against itself.
func TestCompactScriptExcludesNonFileRemotesAndAuthoritativeFromBackupReconciliation(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	out, err := fixture.run(t, "backup_remote_filters_non_file_and_authoritative", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should succeed with a mixed-scheme remote set: %v\n%s", err, out)
	}

	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)

	if !strings.Contains(log, "DOLT_FETCH('backup')") {
		t.Fatalf("file:// backup remote must still be fetched:\n%s", log)
	}
	if !strings.Contains(log, "DOLT_PUSH('--force', '--set-upstream', 'backup', 'main')") {
		t.Fatalf("file:// backup remote must still be pushed:\n%s", log)
	}
	if strings.Contains(log, "mirror") {
		t.Fatalf("non-file:// remote must never be fetched or pushed as a backup:\n%s", log)
	}
	if got := strings.Count(log, "DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')"); got != 1 {
		t.Fatalf("authoritative remote must be pushed exactly once (as primary, not reconciled again as a backup), got %d:\n%s", got, log)
	}
}

const backupPushQuery = "DOLT_PUSH('--force', '--set-upstream', 'backup', 'main')"

// missedBackupPushFixture flattens once with a failing backup push. It returns
// the marker that leaves, with the dolt log emptied for the next run.
func missedBackupPushFixture(t *testing.T) (compactScriptFixture, string) {
	t.Helper()
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "backup_remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("a failed backup push must not fail compact: %v\n%s", err, out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push-backup", "beads.backup")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("failed backup push left no marker: %v\n%s", err, out)
	}
	if err := os.WriteFile(fixture.doltLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return fixture, marker
}

// TestCompactScriptRetriesPendingBackupPush covers #10239: a backup that
// missed a push is retried on the next run, which is normally below the
// flatten threshold because the last flatten just squashed the history.
func TestCompactScriptRetriesPendingBackupPush(t *testing.T) {
	const old = "2020-01-01T00:00:00Z"
	for _, tc := range []struct {
		name       string
		mode       string
		env        []string
		noSync     bool
		createdAt  string
		wantPushes []int // backup pushes of each consecutive run
		wantMarker bool
		wantOut    string
	}{
		{name: "success clears the marker", mode: "backup_remote_below_threshold", wantPushes: []int{1, 0}, wantOut: "retrying backup push"},
		{name: "failure keeps the marker", mode: "backup_remote_below_threshold_push_failure", wantPushes: []int{1, 1}, wantMarker: true, wantOut: "retrying backup push"},
		{name: "stale marker gets one last retry", mode: "backup_remote_below_threshold_push_failure", createdAt: old, wantPushes: []int{1, 0}, wantMarker: true},
		{name: "dry run changes nothing", mode: "backup_remote_below_threshold", env: []string{"GC_DOLT_COMPACT_DRY_RUN=1"}, wantPushes: []int{0}, wantMarker: true, wantOut: "would retry backup push"},
		{name: "no-sync clears without pushing", mode: "backup_remote_below_threshold", noSync: true, wantPushes: []int{0}, wantOut: "clearing deferred push"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture, marker := missedBackupPushFixture(t)
			if tc.createdAt != "" {
				replaceCompactMarkerCreatedAt(t, marker, tc.createdAt)
			}
			if tc.noSync {
				if err := os.WriteFile(filepath.Join(fixture.dataDir, "beads", ".no-sync"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			env := append([]string{"GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500"}, tc.env...)
			seen := 0
			for i, want := range tc.wantPushes {
				out, err := fixture.run(t, tc.mode, env...)
				if err != nil {
					t.Fatalf("run %d: a backup retry must never fail compact: %v\n%s", i+1, err, out)
				}
				if !strings.Contains(out, "below_threshold=500") {
					t.Fatalf("run %d did not go on to the threshold check:\n%s", i+1, out)
				}
				if i == 0 && !strings.Contains(out, tc.wantOut) {
					t.Fatalf("output missing %q:\n%s", tc.wantOut, out)
				}
				data, err := os.ReadFile(fixture.doltLog)
				if err != nil {
					t.Fatal(err)
				}
				total := strings.Count(string(data), backupPushQuery)
				if total-seen != want {
					t.Fatalf("run %d pushed the backup %d times, want %d\n%s\n%s", i+1, total-seen, want, out, data)
				}
				seen = total
				if strings.Contains(string(data), "'origin', 'main')") {
					t.Fatalf("a backup retry must not push origin:\n%s", data)
				}
			}
			if _, err := os.Stat(marker); (err == nil) != tc.wantMarker {
				t.Fatalf("marker present = %v, want %v", err == nil, tc.wantMarker)
			}
		})
	}
}
