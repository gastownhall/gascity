//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

type hostedFirstStartFixture struct {
	gc, bd, port string
}

func newHostedFirstStartFixture(t *testing.T) hostedFirstStartFixture {
	t.Helper()
	gc := currentGCBinaryForTests(t)
	bd := bazeltest.DataPath(t, "GC_TEST_PINNED_BD_BIN")
	if bd == "" {
		var err error
		bd, err = findPreferredBinary("bd", os.Getenv("GC_TEST_BD_BIN"))
		if err != nil {
			t.Fatal("the real bd binary is required for the first-start identity proof")
		}
	}
	clearGCEnv(t)
	// Match the original empty-server/root reproduction. Authentication has
	// separate coverage; it must not stop this proof before identity bootstrap.
	_, port, _, cleanup := startRealDoltServer(t, "", "")
	t.Cleanup(cleanup)
	return hostedFirstStartFixture{gc: gc, bd: bd, port: fmt.Sprint(port)}
}

func TestHostedDoltFirstStartKeepsRequestedProjectIdentity(t *testing.T) {
	f := newHostedFirstStartFixture(t)
	for _, tc := range []struct {
		name, database, projectID string
	}{
		{"derived", "bd_cityb_first_start", "cityb_first_start"},
		{"explicit", "bd_unrelated_database", "11111111-2222-4333-8444-555555555555"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city, env := initHostedFirstStartCity(t, f, tc.database, tc.projectID, tc.name == "explicit")
			startHostedFirstTime(t, f, city, env, tc.database, tc.projectID, false)
		})
	}
}

func initHostedFirstStartCity(t *testing.T, f hostedFirstStartFixture, database, projectID string, explicit bool) (string, []string) {
	t.Helper()
	city := filepath.Join(t.TempDir(), "cityB")
	env := overlayEnvEntries(os.Environ(), map[string]string{
		"GC_HOME": t.TempDir(), "GC_SESSION": "fake", "GC_BEADS": "bd",
		"GC_DOLT": "", "GC_BOOTSTRAP": "skip", "GC_BIN": f.gc, "BD_BIN": f.bd,
	})
	args := []string{
		"init", "--template", "gascity", "--default-provider", "claude",
		"--skip-provider-readiness", "--dolt-host", "127.0.0.1", "--dolt-port", f.port,
		"--dolt-database", database, "--dolt-user", "root", "--no-start",
	}
	if explicit {
		args = append(args, "--dolt-project-id", projectID)
	}
	args = append(args, city)
	stdout, stderr, err := runGCBeadsBdCommand(t, env, f.gc, args...)
	if err != nil {
		t.Fatalf("hosted init failed before first start: %v\n%s\n%s", err, stdout, stderr)
	}
	identity, ok, err := contract.ReadProjectIdentity(fsys.OSFS{}, city)
	if err != nil || !ok || identity != projectID {
		t.Fatalf("init canonical identity = (%q,%t,%v), want %q", identity, ok, err, projectID)
	}
	return city, env
}

func hostedFirstStartDatabase(t *testing.T, f hostedFirstStartFixture, database string) *sql.DB {
	t.Helper()
	db, err := managedDoltOpenDatabase("127.0.0.1", f.port, "root", database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func startHostedFirstTime(t *testing.T, f hostedFirstStartFixture, city string, env []string, database, projectID string, mismatch bool) {
	t.Helper()
	identityBefore, err := os.ReadFile(contract.ProjectIdentityPath(city))
	if err != nil {
		t.Fatal(err)
	}
	// Preview traverses the real startup store bootstrap without launching
	// an agent or a supervisor. There is no dry-run-and-copy repair here:
	// this FIRST bootstrap must succeed and retain the requested identity.
	stdout, stderr, err := runGCBeadsBdCommand(t, env, f.gc, "start", "--dry-run", city)
	identityAfter, readErr := os.ReadFile(contract.ProjectIdentityPath(city))
	if readErr != nil || string(identityAfter) != string(identityBefore) {
		t.Fatal("startup rewrote the operator's canonical identity")
	}
	if mismatch {
		if err == nil || !strings.Contains(stderr, "PROJECT IDENTITY MISMATCH") {
			t.Errorf("wrong-project startup must be rejected by identity, not adopted: %v\n%s\n%s", err, stdout, stderr)
		}
		return
	}
	if err != nil {
		t.Fatalf("first start must bootstrap the external ledger without identity repair: %v\n%s\n%s", err, stdout, stderr)
	}
	db := hostedFirstStartDatabase(t, f, database)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	storedID, exists, err := readDatabaseProjectID(ctx, db)
	if err != nil || !exists || storedID != projectID {
		t.Fatalf("actual requested database identity = (%q,%t,%v), want %q", storedID, exists, err, projectID)
	}
	var metadata struct {
		ProjectID    string `json:"project_id"`
		DoltDatabase string `json:"dolt_database"`
	}
	body, err := os.ReadFile(scopeMetadataJSONPath(city))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.ProjectID != projectID || metadata.DoltDatabase != database {
		t.Errorf("startup cache lost the actual requested identity/database: %+v", metadata)
	}
	if !strings.Contains(stdout, "No agents started") {
		t.Error("startup did not reach preview completion after the real ledger bootstrap")
	}
}

func seedExistingHostedFirstStartStore(t *testing.T, f hostedFirstStartFixture, database string) (*sql.DB, string) {
	t.Helper()
	env := overlayEnvEntries(os.Environ(), map[string]string{
		"BEADS_DIR":              filepath.Join(t.TempDir(), ".beads"),
		"BEADS_DOLT_SERVER_HOST": "127.0.0.1", "BEADS_DOLT_SERVER_PORT": f.port,
		"BEADS_DOLT_SERVER_USER": "root", "BEADS_DOLT_SERVER_PASSWORD": "",
		"BD_NON_INTERACTIVE": "1", "BD_BACKUP_ENABLED": "false", "BD_EXPORT_AUTO": "false",
	})
	stdout, stderr, err := runGCBeadsBdCommand(t, env, f.bd, "init", "--server", "--external",
		"--server-host", "127.0.0.1", "--server-port", f.port, "--server-user", "root", "--server-socket", "",
		"--database", database, "-p", "gc", "--skip-hooks", "--skip-agents")
	if err != nil {
		t.Fatalf("seed real bd store: %v\n%s\n%s", err, stdout, stderr)
	}
	stdout, stderr, err = runGCBeadsBdCommand(t, env, f.bd, "create", "existing store sentinel", "--json")
	if err != nil {
		t.Fatalf("seed existing user work: %v\n%s\n%s", err, stdout, stderr)
	}
	db := hostedFirstStartDatabase(t, f, database)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, ok, err := readDatabaseProjectID(ctx, db)
	if err != nil || !ok || id == "" {
		t.Fatalf("read real bd-minted identity: (%q,%t,%v)", id, ok, err)
	}
	return db, id
}

func hostedFirstStartStoreSnapshot(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, "SELECT CONCAT('metadata:', `key`), COALESCE(value, '<NULL>') FROM metadata UNION ALL SELECT CONCAT('config:', `key`), COALESCE(value, '<NULL>') FROM config UNION ALL SELECT CONCAT('issue:', id), CONCAT(title, '|', status) FROM issues")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	snapshot := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		snapshot[key] = value
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestHostedDoltFirstStartAcceptsExistingMatchingIdentity(t *testing.T) {
	f := newHostedFirstStartFixture(t)
	const database = "bd_existing_matching_first_start"
	db, id := seedExistingHostedFirstStartStore(t, f, database)
	before := hostedFirstStartStoreSnapshot(t, db)
	city, env := initHostedFirstStartCity(t, f, database, id, true)
	startHostedFirstTime(t, f, city, env, database, id, false)
	after := hostedFirstStartStoreSnapshot(t, db)
	for key, want := range before {
		if strings.HasPrefix(key, "issue:") && after[key] != want {
			t.Errorf("matching startup changed existing user work %s", key)
		}
	}
}

func TestHostedDoltFirstStartRejectsMismatchWithoutStoreMutation(t *testing.T) {
	f := newHostedFirstStartFixture(t)
	const database = "bd_existing_mismatched_first_start"
	const wrongID = "22222222-3333-4444-8555-666666666666"
	db, actualID := seedExistingHostedFirstStartStore(t, f, database)
	if actualID == wrongID {
		t.Fatal("fixture's real database identity unexpectedly matches the wrong project")
	}
	before := hostedFirstStartStoreSnapshot(t, db)
	city, env := initHostedFirstStartCity(t, f, database, wrongID, true)
	startHostedFirstTime(t, f, city, env, database, wrongID, true)
	after := hostedFirstStartStoreSnapshot(t, db)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("rejected wrong-project startup mutated the existing store:\nbefore=%v\nafter=%v", before, after)
	}
}
