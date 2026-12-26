package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/test/dolttest"
)

func TestEnsureProjectIDCmdRequiresCityFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := newEnsureProjectIDCmd(&stdout, &stderr)
	metadataPath := filepath.Join(t.TempDir(), ".beads", "metadata.json")
	cmd.SetArgs([]string{
		"--metadata", metadataPath,
		"--port", "3306",
		"--database", "hq",
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("ensure-project-id without --city succeeded")
	}
	if !strings.Contains(err.Error(), `required flag(s) "city" not set`) {
		t.Fatalf("ensure-project-id error = %v, want required --city", err)
	}
}

// An explicitly empty --port is a managed caller's bug, not a request to
// resolve the endpoint from the provider-owned binding; it must fail loudly.
func TestEnsureProjectIDCmdEmptyPortFailsLoud(t *testing.T) {
	scope := t.TempDir()
	metadataPath := writeProjectIDMetadataFile(t, scope, "")
	var stdout, stderr bytes.Buffer
	cmd := newEnsureProjectIDCmd(&stdout, &stderr)
	cmd.SetArgs([]string{
		"--city", scope,
		"--metadata", metadataPath,
		"--port", "",
		"--database", "hq",
	})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	if err := cmd.Execute(); err == nil {
		t.Fatalf("ensure-project-id with empty --port succeeded; stdout=%q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "missing port") {
		t.Fatalf("ensure-project-id stderr = %q, want missing port", stderr.String())
	}
}

func TestResolveProviderOwnedProjectIdentityTarget(t *testing.T) {
	clearProxyEnvironment := func(t *testing.T) {
		t.Helper()
		for _, name := range []string{
			proxyendpoint.RootPathEnv,
			proxyendpoint.DoltDataDirEnv,
			proxyendpoint.SharedServerModeEnv,
			proxyendpoint.SharedServerDirEnv,
		} {
			t.Setenv(name, "")
		}
	}
	writeMetadata := func(t *testing.T, scope string, extra map[string]any) string {
		t.Helper()
		metadataPath := writeProjectIDMetadataFile(t, scope, "")
		data, err := os.ReadFile(metadataPath)
		if err != nil {
			t.Fatal(err)
		}
		var metadata map[string]any
		if err := json.Unmarshal(data, &metadata); err != nil {
			t.Fatal(err)
		}
		for key, value := range extra {
			metadata[key] = value
		}
		data, err = json.Marshal(metadata)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(metadataPath, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return metadataPath
	}
	writeConfig := func(t *testing.T, scope, config string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(scope, ".beads", "config.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeSidecar := func(t *testing.T, scope, rootPath string) {
		t.Helper()
		data, err := json.Marshal(proxyendpoint.Sidecar{RootPath: rootPath})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(proxyendpoint.SidecarPath(filepath.Join(scope, ".beads")), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	makeProxyRecord := func(t *testing.T, root string, pid, port int) proxyendpoint.Record {
		t.Helper()
		rootID, err := proxyendpoint.RootID(root)
		if err != nil {
			t.Fatalf("identify proxy root: %v", err)
		}
		return proxyendpoint.Record{
			PID:         pid,
			Port:        port,
			UpstreamID:  "step30-test-upstream",
			Schema:      proxyendpoint.SchemaV2,
			Kind:        proxyendpoint.RecordKind,
			Birth:       proxyendpoint.BirthToken("test-boot", fmt.Sprint(pid)),
			RootID:      rootID,
			ControlPort: port + 1,
		}
	}
	writeProxyRecord := func(t *testing.T, root string, record proxyendpoint.Record) {
		t.Helper()
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(proxyendpoint.PIDPath(root), data, 0o600); err != nil {
			t.Fatalf("write proxy endpoint record: %v", err)
		}
	}
	processTable := func(record proxyendpoint.Record, alive bool, argv []string, birth string) proxyendpoint.ProcessTable {
		return proxyendpoint.ProcessTable{
			Alive: func(pid int) bool { return alive && pid == record.PID },
			Argv:  func(int) ([]string, error) { return argv, nil },
			Birth: func(int) (string, error) { return birth, nil },
		}
	}
	proxyArgv := func(root string) []string {
		return []string{"bd", proxyendpoint.ChildVerb, proxyendpoint.RootFlag, root, proxyendpoint.IdleTimeoutFlag, "0"}
	}
	proxiedScope := func(t *testing.T, rootPath string) (string, string) {
		t.Helper()
		scope := t.TempDir()
		metadataPath := writeMetadata(t, scope, map[string]any{"dolt_mode": "proxied-server"})
		writeConfig(t, scope, "issue_prefix: gc\n")
		writeSidecar(t, scope, rootPath)
		return scope, metadataPath
	}

	t.Run("direct local reads bd server port", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope := t.TempDir()
		metadataPath := writeMetadata(t, scope, nil)
		writeConfig(t, scope, "issue_prefix: gc\n")
		listener := listenOnRandomPort(t)
		t.Cleanup(func() {
			if err := listener.Close(); err != nil {
				t.Errorf("close bd server fixture listener: %v", err)
			}
		})
		port := fmt.Sprintf("%d", listener.Addr().(*net.TCPAddr).Port)
		beadsDir := filepath.Join(scope, ".beads")
		if err := os.WriteFile(filepath.Join(beadsDir, "dolt-server.pid"), []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(beadsDir, "dolt-server.port"), []byte(port+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(metadataPath, scope, "hq", "provider-user", proxyendpoint.ProcessTable{})
		if err != nil {
			t.Fatalf("resolve provider-owned target: %v", err)
		}
		if target.Host != "127.0.0.1" || target.Port != port || target.Database != "hq" || target.User != "provider-user" {
			t.Fatalf("target = %+v, want local bd endpoint 127.0.0.1:%s/hq as provider-user", target, port)
		}
	})

	t.Run("direct external socket reads bd binding", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope := t.TempDir()
		metadataPath := writeMetadata(t, scope, map[string]any{
			"dolt_server_socket": "/run/dolt/provider.sock",
		})
		writeConfig(t, scope, "issue_prefix: gc\n")
		target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(metadataPath, scope, "hosted", "", proxyendpoint.ProcessTable{})
		if err != nil {
			t.Fatalf("resolve provider-owned target: %v", err)
		}
		if target.Socket != "/run/dolt/provider.sock" || target.Database != "hosted" {
			t.Fatalf("target = %+v, want socket endpoint and hosted database", target)
		}
	})

	t.Run("proxied local reads live proxy port", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope, metadataPath := proxiedScope(t, "relocated/proxy-root")
		beadsDir := filepath.Join(scope, ".beads")
		root := filepath.Join(beadsDir, "relocated", "proxy-root")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		record := makeProxyRecord(t, root, 4242, 45123)
		writeProxyRecord(t, root, record)
		target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(
			metadataPath, scope, "hq", "", processTable(record, true, proxyArgv(root), record.Birth),
		)
		if err != nil {
			t.Fatalf("resolve provider-owned target: %v", err)
		}
		if target.Host != proxyendpoint.Host || target.Port != "45123" || target.Database != "hq" {
			t.Fatalf("target = %+v, want canonical endpoint %s:45123/hq", target, proxyendpoint.Host)
		}
	})

	t.Run("proxied local refuses a BDPROXY1-marked record without a TCP target", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope, metadataPath := proxiedScope(t, "proxy-root")
		root := filepath.Join(scope, ".beads", "proxy-root")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		record := makeProxyRecord(t, root, 4247, 45128)
		record.ControlProto = 1
		writeProxyRecord(t, root, record)
		target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(
			metadataPath, scope, "hq", "", processTable(record, true, proxyArgv(root), record.Birth),
		)
		if !errors.Is(err, errProjectIdentityDataAuthRequired) || !errors.Is(err, proxyendpoint.ErrDataAuthRequired) {
			t.Fatalf("resolve marked proxy error = %v, want errProjectIdentityDataAuthRequired", err)
		}
		if target.Port != "" || target.Host != "" || target.Socket != "" {
			t.Fatalf("target = %+v, want no SQL endpoint for a BDPROXY1-marked record", target)
		}
	})

	t.Run("ensure never plain-dials a BDPROXY1-marked proxy port", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope, metadataPath := proxiedScope(t, "proxy-root")
		root := filepath.Join(scope, ".beads", "proxy-root")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(metadataPath)
		if err != nil {
			t.Fatal(err)
		}
		listener := listenOnRandomPort(t)
		var accepted atomic.Int32
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				accepted.Add(1)
				_ = conn.Close()
			}
		}()
		t.Cleanup(func() {
			_ = listener.Close()
			<-done
		})
		record := makeProxyRecord(t, root, 4248, listener.Addr().(*net.TCPAddr).Port)
		record.ControlProto = 1
		writeProxyRecord(t, root, record)

		report, err := ensureProviderOwnedProjectID(
			metadataPath, scope, "hq", "", processTable(record, true, proxyArgv(root), record.Birth), events.Discard,
		)
		if err != nil {
			t.Fatalf("ensure on marked proxy: %v, want a non-fatal skip", err)
		}
		if report.Source != projectIdentitySourceDataAuthRequired || report.MetadataUpdated || report.DatabaseUpdated || report.IdentityFileUpdated {
			t.Fatalf("report = %+v, want %s with no layer written", report, projectIdentitySourceDataAuthRequired)
		}
		if n := accepted.Load(); n != 0 {
			t.Fatalf("BDPROXY1 port accepted %d plain connection(s), want 0", n)
		}
		after, err := os.ReadFile(metadataPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Fatalf("metadata.json changed on a skipped reconcile:\nbefore %s\nafter  %s", before, after)
		}

		// Control: the same listener behind an unmarked record is the SQL target.
		record.ControlProto = 0
		writeProxyRecord(t, root, record)
		target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(
			metadataPath, scope, "hq", "", processTable(record, true, proxyArgv(root), record.Birth),
		)
		if err != nil {
			t.Fatalf("resolve unmarked control: %v", err)
		}
		if target.Port != strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) {
			t.Fatalf("control target = %+v, want the listener port", target)
		}
	})

	t.Run("proxied local follows ProviderRoot environment precedence", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope, metadataPath := proxiedScope(t, "persisted/proxy-root")
		beadsDir := filepath.Join(scope, ".beads")
		persistedRoot := filepath.Join(beadsDir, "persisted", "proxy-root")
		envRoot := filepath.Join(t.TempDir(), "operator-proxy-root")
		for _, root := range []string{persistedRoot, envRoot} {
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		persistedRecord := makeProxyRecord(t, persistedRoot, 4243, 45124)
		writeProxyRecord(t, persistedRoot, persistedRecord)
		envRecord := makeProxyRecord(t, envRoot, 4244, 45125)
		writeProxyRecord(t, envRoot, envRecord)
		t.Setenv(proxyendpoint.RootPathEnv, envRoot)
		target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(
			metadataPath, scope, "hq", "", processTable(envRecord, true, proxyArgv(envRoot), envRecord.Birth),
		)
		if err != nil {
			t.Fatalf("resolve provider-owned target: %v", err)
		}
		if target.Host != proxyendpoint.Host || target.Port != "45125" {
			t.Fatalf("target = %+v, want environment-selected endpoint %s:45125", target, proxyendpoint.Host)
		}
	})

	t.Run("proxied local refuses a copied wrong-root record", func(t *testing.T) {
		clearProxyEnvironment(t)
		scope, metadataPath := proxiedScope(t, "proxy-root")
		root := filepath.Join(scope, ".beads", "proxy-root")
		foreignRoot := filepath.Join(t.TempDir(), "original-proxy-root")
		for _, path := range []string{root, foreignRoot} {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		record := makeProxyRecord(t, foreignRoot, 4245, 45126)
		writeProxyRecord(t, root, record)
		aliveCalled := false
		table := proxyendpoint.ProcessTable{
			Alive: func(int) bool { aliveCalled = true; return true },
			Argv:  func(int) ([]string, error) { return proxyArgv(root), nil },
			Birth: func(int) (string, error) { return record.Birth, nil },
		}
		if _, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(metadataPath, scope, "hq", "", table); err == nil || !strings.Contains(err.Error(), "not_ours") {
			t.Fatalf("resolve copied proxy record error = %v, want canonical not_ours refusal", err)
		}
		if aliveCalled {
			t.Fatal("process liveness was checked for a copied wrong-root record")
		}
	})

	for _, tc := range []struct {
		name     string
		alive    bool
		argv     func(root string) []string
		birth    func(record proxyendpoint.Record) string
		wantText string
	}{
		{
			name:     "dead generation",
			alive:    false,
			argv:     proxyArgv,
			birth:    func(record proxyendpoint.Record) string { return record.Birth },
			wantText: "dead",
		},
		{
			name:     "foreign process",
			alive:    true,
			argv:     func(string) []string { return []string{"unrelated-process"} },
			birth:    func(record proxyendpoint.Record) string { return record.Birth },
			wantText: "foreign_process",
		},
		{
			name:     "restarted generation",
			alive:    true,
			argv:     proxyArgv,
			birth:    func(proxyendpoint.Record) string { return "different-generation" },
			wantText: "birth_mismatch",
		},
	} {
		t.Run("proxied local refuses "+tc.name, func(t *testing.T) {
			clearProxyEnvironment(t)
			scope, metadataPath := proxiedScope(t, "proxy-root")
			root := filepath.Join(scope, ".beads", "proxy-root")
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			record := makeProxyRecord(t, root, 4246, 45127)
			writeProxyRecord(t, root, record)
			table := processTable(record, tc.alive, tc.argv(root), tc.birth(record))
			if _, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(metadataPath, scope, "hq", "", table); err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("resolve non-live proxy error = %v, want canonical %s refusal", err, tc.wantText)
			}
		})
	}
}

func writeProjectIDMetadataFile(t *testing.T, scopeRoot string, projectID string) string {
	t.Helper()
	beadsDir := filepath.Join(scopeRoot, ".beads")
	if err := os.MkdirAll(beadsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{
		"backend":       "dolt",
		"database":      "dolt",
		"dolt_database": "hq",
		"dolt_mode":     "server",
	}
	if projectID != "" {
		meta["project_id"] = projectID
	}
	encoded, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	metadataPath := filepath.Join(beadsDir, "metadata.json")
	if err := os.WriteFile(metadataPath, encoded, 0o644); err != nil {
		t.Fatal(err)
	}
	return metadataPath
}

func startProjectIDTestServer(t *testing.T, setupQueries ...string) (string, func()) {
	t.Helper()
	repoDir := filepath.Join(t.TempDir(), "hq")
	_, port, _, cleanup := startPasswordedDoltServer(t, repoDir, setupQueries...)
	return fmt.Sprintf("%d", port), cleanup
}

func seedDatabaseProjectIDQueries(projectID string) []string {
	return []string{
		"CREATE TABLE IF NOT EXISTS metadata (`key` VARCHAR(255) PRIMARY KEY, value LONGTEXT)",
		fmt.Sprintf("INSERT INTO metadata (`key`, value) VALUES ('_project_id', '%s') ON DUPLICATE KEY UPDATE value = VALUES(value)", projectID),
	}
}

// nativeStorageFixtureBootTimeout bounds fixture cold-boot of a passworded
// Dolt server before beads.OpenNativeStorage. Isolated cost is ~4s; 60s
// leaves headroom for shard-parallel host contention (ga-uswva7).
const nativeStorageFixtureBootTimeout = 60 * time.Second

// TestNativeStorageFixtureBootTimeoutSurvivesShardContention guards against
// ga-uswva7: a 15s budget left ~11s margin over the ~4s isolated cold-boot,
// which shard-parallel contention intermittently exceeded.
func TestNativeStorageFixtureBootTimeoutSurvivesShardContention(t *testing.T) {
	const minSafeBootTimeout = 60 * time.Second
	if nativeStorageFixtureBootTimeout < minSafeBootTimeout {
		t.Fatalf("nativeStorageFixtureBootTimeout = %s, want >= %s (see ga-uswva7: isolated cold-boot ~4s, shard-parallel contention intermittently exceeded 15s)",
			nativeStorageFixtureBootTimeout, minSafeBootTimeout)
	}
}

func startPasswordedDoltServer(t *testing.T, repoDir string, setupQueries ...string) (string, int, int, func()) {
	t.Helper()
	return startRealDoltServer(t, repoDir, "secret", setupQueries...)
}

// startRealDoltServer starts a real dolt sql-server in repoDir and exports
// password as GC_DOLT_PASSWORD. A non-empty password is set on root@'%'; an
// empty one leaves dolt's passwordless root in place.
func startRealDoltServer(t *testing.T, repoDir, password string, setupQueries ...string) (string, int, int, func()) {
	t.Helper()
	skipSlowCmdGCTest(t, "requires a real Dolt server; run make test-cmd-gc-process for full coverage")
	configureTestDoltIdentityEnv(t)

	doltPath := os.Getenv("GC_DOLT_REAL_BINARY")
	var err error
	if doltPath == "" {
		doltPath, err = exec.LookPath("dolt")
		if err != nil {
			t.Skip("dolt not installed")
		}
	}
	if repoDir == "" {
		repoDir = t.TempDir()
	}
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", repoDir, err)
	}

	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(doltPath, args...)
		cmd.Dir = repoDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("dolt %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}

	run("init")
	for _, query := range setupQueries {
		run("sql", "-q", query)
	}
	if password != "" {
		run("sql", "-q", "CREATE USER 'root'@'%' IDENTIFIED BY '"+password+"'; GRANT ALL ON *.* TO 'root'@'%';")
	}

	srv := dolttest.StartSQLServer(t, dolttest.SQLServerSpec{
		Dolt: doltPath,
		Args: func(port int) []string {
			return []string{"sql-server", "--host", "127.0.0.1", "--port", fmt.Sprintf("%d", port), "--allow-cleartext-passwords", "--loglevel=warning"}
		},
		Dir: repoDir,
	})
	port := srv.Port
	cleanup := func() {
		_ = srv.Process.Kill()
		<-srv.Exited
	}

	t.Setenv("GC_DOLT_PASSWORD", password)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := managedDoltQueryProbeDirect("127.0.0.1", fmt.Sprintf("%d", port), "root"); err == nil {
			return repoDir, port, srv.PID, cleanup
		}
		time.Sleep(250 * time.Millisecond)
	}

	cleanup()
	serverLog, _ := os.ReadFile(srv.LogPath)
	t.Fatalf("dolt sql-server on %d did not become query-ready:\n%s", port, serverLog)
	return "", 0, 0, func() {}
}

func TestManagedDoltHealthCheckWithPasswordUsesDirectHelpersAgainstRealServer(t *testing.T) {
	binDir := t.TempDir()
	realDolt, err := exec.LookPath("dolt")
	if err != nil {
		t.Skip("dolt not installed")
	}
	t.Setenv("GC_DOLT_REAL_BINARY", realDolt)
	fakeDolt := filepath.Join(binDir, "dolt")
	if err := os.WriteFile(fakeDolt, []byte("#!/bin/sh\nexit 99\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, port, _, cleanup := startPasswordedDoltServer(t, "")
	defer cleanup()

	report, err := managedDoltHealthCheck("0.0.0.0", fmt.Sprintf("%d", port), "root")
	if err != nil {
		t.Fatalf("managedDoltHealthCheck() error = %v", err)
	}
	if !report.QueryReady || report.ReadOnly != "false" {
		t.Fatalf("managedDoltHealthCheck() = %+v, want query-ready writable server", report)
	}
	if report.ConnectionCount == "" {
		t.Fatalf("managedDoltHealthCheck() = %+v, want connection count", report)
	}
}

func TestManagedDoltWaitReadyWithPasswordUsesDirectQueryProbe(t *testing.T) {
	binDir := t.TempDir()
	realDolt, err := exec.LookPath("dolt")
	if err != nil {
		t.Skip("dolt not installed")
	}
	t.Setenv("GC_DOLT_REAL_BINARY", realDolt)
	fakeDolt := filepath.Join(binDir, "dolt")
	if err := os.WriteFile(fakeDolt, []byte("#!/bin/sh\nexit 99\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	repoDir, port, pid, cleanup := startPasswordedDoltServer(t, "")
	defer cleanup()

	report, err := waitForManagedDoltReady(repoDir, "0.0.0.0", fmt.Sprintf("%d", port), "root", pid, 5*time.Second, false)
	if err != nil {
		t.Fatalf("waitForManagedDoltReady() error = %v", err)
	}
	if !report.Ready || !report.PIDAlive {
		t.Fatalf("waitForManagedDoltReady() = %+v, want ready pid_alive", report)
	}
}

func TestRecoverManagedDoltProcessWithPasswordReusesHealthyRealServer(t *testing.T) {
	skipSlowCmdGCTest(t, "requires a managed dolt server; run make test-cmd-gc-process for full coverage")
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	_, port, pid, cleanup := startPasswordedDoltServer(t, layout.DataDir, "CREATE DATABASE IF NOT EXISTS `hq`")
	defer cleanup()
	t.Cleanup(func() {
		if state, err := readDoltRuntimeStateFile(layout.StateFile); err == nil && state.PID > 0 {
			_ = terminateManagedDoltPID("", state.PID)
		}
	})

	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	if err := os.WriteFile(layout.PIDFile, []byte(fmt.Sprintf("%d\n", pid)), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", fmt.Sprintf("%d", port), "root", "warning", 10*time.Second)
	if err != nil {
		t.Fatalf("recoverManagedDoltProcess() error = %v", err)
	}
	if !report.Ready || !report.Healthy {
		t.Fatalf("recoverManagedDoltProcess() = %+v, want ready healthy", report)
	}
	if !report.HadPID {
		t.Fatalf("recoverManagedDoltProcess() HadPID = false, want true")
	}
	if report.PID != pid {
		t.Fatalf("recoverManagedDoltProcess() pid = %d, want reused pid %d", report.PID, pid)
	}
	if report.Port != port {
		t.Fatalf("recoverManagedDoltProcess() port = %d, want %d", report.Port, port)
	}
	if report.Restarted {
		t.Fatalf("recoverManagedDoltProcess() Restarted = true, want false")
	}
}

func TestProjectIdentityL3AdapterContractAndManagedComposition(t *testing.T) {
	skipSlowCmdGCTest(t, "requires a managed dolt server; run make test-cmd-gc-process for full coverage")
	cityDir := t.TempDir()
	repoDir := filepath.Join(cityDir, "hq")
	_, port, _, cleanup := startPasswordedDoltServer(t, repoDir)
	defer cleanup()
	portString := fmt.Sprintf("%d", port)

	db, err := managedDoltOpenDatabase("127.0.0.1", portString, "root", "hq")
	if err != nil {
		t.Fatalf("managedDoltOpenDatabase: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext with password: %v", err)
	}

	runProjectIdentityL3SeedContract(
		t,
		func(ctx context.Context) (string, bool, error) {
			return readDatabaseProjectID(ctx, db)
		},
		func(ctx context.Context, projectID string) (bool, error) {
			return seedDatabaseProjectID(ctx, db, projectID)
		},
	)

	if _, err := db.ExecContext(ctx, "DELETE FROM metadata WHERE `key` = '_project_id'"); err != nil {
		t.Fatalf("delete database _project_id: %v", err)
	}
	if projectID, ok, err := readDatabaseProjectID(ctx, db); err != nil || ok || projectID != "" {
		t.Fatalf("L3 after contract reset = (%q, %v, %v), want absent", projectID, ok, err)
	}

	scopeRoot := filepath.Join(cityDir, "rigs", "demo")
	metadataPath := writeProjectIDMetadataFile(t, scopeRoot, "composition-id")
	if err := contract.WriteProjectIdentity(fsys.OSFS{}, scopeRoot, "composition-id"); err != nil {
		t.Fatalf("WriteProjectIdentity: %v", err)
	}
	recorder := &projectIdentityApplyRecordingRecorder{}
	report, err := ensureManagedDoltProjectIDWithRecorder(metadataPath, "127.0.0.1", portString, "root", "hq", cityDir, recorder)
	if err != nil {
		t.Fatalf("ensureManagedDoltProjectIDWithRecorder: %v", err)
	}
	wantReport := managedDoltProjectIDReport{
		ProjectID:       "composition-id",
		DatabaseUpdated: true,
		Source:          "l3-seed",
		Layer:           "l1",
	}
	if report != wantReport {
		t.Fatalf("report = %+v, want %+v", report, wantReport)
	}
	assertProjectIdentityApplyStampedEvents(t, recorder.records, []projectIdentityApplyStampedEvent{
		{source: "cache_repair", layer: "L3", newID: "composition-id"},
	})
	l1, l1OK, err := contract.ReadProjectIdentity(fsys.OSFS{}, scopeRoot)
	if err != nil {
		t.Fatalf("ReadProjectIdentity: %v", err)
	}
	l2, err := readManagedMetadataProjectID(metadataPath)
	if err != nil {
		t.Fatalf("readManagedMetadataProjectID: %v", err)
	}
	l3, l3OK, err := readDatabaseProjectID(ctx, db)
	if err != nil {
		t.Fatalf("readDatabaseProjectID: %v", err)
	}
	if !l1OK || !l3OK || l1 != "composition-id" || l2 != "composition-id" || l3 != "composition-id" {
		t.Fatalf("composition state = (L1:%q/%v L2:%q L3:%q/%v), want composition-id in all layers", l1, l1OK, l2, l3, l3OK)
	}
}

// startCityUserDoltServer starts a real Dolt server whose database "hq" holds
// a project_id and is reachable by the non-root account cityuser (password
// citypass) as well as by a passwordless root. It clears every ambient source
// of Dolt credentials so a test names the one it wants.
func startCityUserDoltServer(t *testing.T, extraQueries ...string) (port string, cleanup func()) {
	t.Helper()
	// Creating any account makes Dolt persist its privileges, which drops the
	// implicit passwordless root, so root is created explicitly too.
	queries := append(append(seedDatabaseProjectIDQueries("p-real"), extraQueries...),
		"CREATE USER 'root'@'%'",
		"GRANT ALL ON *.* TO 'root'@'%'",
		"CREATE USER 'cityuser'@'%' IDENTIFIED BY 'citypass'",
		"GRANT ALL ON hq.* TO 'cityuser'@'%'",
	)
	repoDir := filepath.Join(t.TempDir(), "hq")
	_, serverPort, _, stop := startRealDoltServer(t, repoDir, "", queries...)
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "no-credentials"))
	return fmt.Sprintf("%d", serverPort), stop
}

// writeScopeDoltPassword stores password where bd keeps a scope's own Dolt
// password.
func writeScopeDoltPassword(t *testing.T, scopeRoot, password string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scopeRoot, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "BEADS_DOLT_PASSWORD=" + password + "\n"
	if err := os.WriteFile(filepath.Join(scopeRoot, ".beads", ".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An external server's non-root account reaches ensure-project-id as the scope
// resolves it: the user on the target, and the password from the scope's own
// .beads/.env when GC_DOLT_PASSWORD is not set.
func TestEnsureManagedDoltProjectIDAtTargetUsesScopeAccountOnExternalServer(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	metadataPath := writeProjectIDMetadataFile(t, city, "")
	writeScopeDoltPassword(t, city, "citypass")

	target := contract.DoltConnectionTarget{Host: "127.0.0.1", Port: port, User: "cityuser", Database: "hq", External: true}
	report, err := ensureManagedDoltProjectIDAtTarget(metadataPath, target, city, events.Discard)
	if err != nil {
		t.Fatalf("ensureManagedDoltProjectIDAtTarget as cityuser: %v", err)
	}
	if report.ProjectID != "p-real" {
		t.Fatalf("database project_id = %q, want p-real", report.ProjectID)
	}
}

// GC_DOLT_USER names the account when the target carries none, the same order
// doltauth gives every other gc connection.
func TestEnsureManagedDoltProjectIDAtTargetReadsAccountFromEnvironment(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	metadataPath := writeProjectIDMetadataFile(t, city, "")
	t.Setenv("GC_DOLT_USER", "cityuser")
	t.Setenv("GC_DOLT_PASSWORD", "citypass")

	target := contract.DoltConnectionTarget{Host: "127.0.0.1", Port: port, Database: "hq", External: true}
	report, err := ensureManagedDoltProjectIDAtTarget(metadataPath, target, city, events.Discard)
	if err != nil {
		t.Fatalf("ensureManagedDoltProjectIDAtTarget with GC_DOLT_USER: %v", err)
	}
	if report.ProjectID != "p-real" {
		t.Fatalf("database project_id = %q, want p-real", report.ProjectID)
	}
}

// Nothing configured still means root: an external target with no user and no
// password reaches a passwordless root.
func TestEnsureManagedDoltProjectIDAtTargetFallsBackToRootWhenNothingConfigured(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	metadataPath := writeProjectIDMetadataFile(t, city, "")

	target := contract.DoltConnectionTarget{Host: "127.0.0.1", Port: port, Database: "hq", External: true}
	report, err := ensureManagedDoltProjectIDAtTarget(metadataPath, target, city, events.Discard)
	if err != nil {
		t.Fatalf("ensureManagedDoltProjectIDAtTarget as root: %v", err)
	}
	if report.ProjectID != "p-real" {
		t.Fatalf("database project_id = %q, want p-real", report.ProjectID)
	}
}

// A managed local Dolt keeps its account: an ambient GC_DOLT_USER that was
// ignored by these helpers before must not redirect the connection now. An
// account the server does not know would fail if it did.
func TestEnsureManagedDoltProjectIDAtTargetIgnoresAmbientUserOnManagedServer(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	metadataPath := writeProjectIDMetadataFile(t, city, "")
	t.Setenv("GC_DOLT_USER", "nobody")

	target := contract.DoltConnectionTarget{Host: "127.0.0.1", Port: port, Database: "hq"}
	report, err := ensureManagedDoltProjectIDAtTarget(metadataPath, target, city, events.Discard)
	if err != nil {
		t.Fatalf("ensureManagedDoltProjectIDAtTarget on a managed target: %v", err)
	}
	if report.ProjectID != "p-real" {
		t.Fatalf("database project_id = %q, want p-real", report.ProjectID)
	}
}

// writeBdBoundScope writes a scope bd bound to a direct external server: the
// endpoint, and the account when user is not empty, live only in metadata.json.
func writeBdBoundScope(t *testing.T, scopeRoot, port, user string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scopeRoot, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{
		"database": "dolt", "backend": "dolt", "dolt_mode": "server", "dolt_database": "hq",
		"dolt_server_host": "127.0.0.1", "dolt_server_port": json.Number(port),
	}
	if user != "" {
		meta["dolt_server_user"] = user
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scopeRoot, ".beads", "config.yaml"), []byte("issue_prefix: gc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scopeRoot, ".beads", "metadata.json"), append(encoded, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ensure-project-id with no --port resolves the scope from the binding bd
// persisted, which is where the account lives for a scope bd owns. It connects
// as that account, with the password the scope keeps, when nothing in the
// process environment names either.
func TestEnsureProjectIDCmdUsesAccountBdRecordedInBinding(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	writeBdBoundScope(t, city, port, "cityuser")
	writeScopeDoltPassword(t, city, "citypass")

	var stdout, stderr bytes.Buffer
	cmd := newEnsureProjectIDCmd(&stdout, &stderr)
	cmd.SetArgs([]string{
		"--city", city,
		"--metadata", filepath.Join(city, ".beads", "metadata.json"),
		"--database", "hq",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("ensure-project-id from the persisted binding: %v\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "p-real") {
		t.Fatalf("ensure-project-id output = %q, want the database's p-real", stdout.String())
	}
}

// A binding that records no account is still read as root.
func TestEnsureProjectIDCmdFallsBackToRootWithoutRecordedAccount(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	writeBdBoundScope(t, city, port, "")

	var stdout, stderr bytes.Buffer
	cmd := newEnsureProjectIDCmd(&stdout, &stderr)
	cmd.SetArgs([]string{
		"--city", city,
		"--metadata", filepath.Join(city, ".beads", "metadata.json"),
		"--database", "hq",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("ensure-project-id from a binding without an account: %v\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "p-real") {
		t.Fatalf("ensure-project-id output = %q, want the database's p-real", stdout.String())
	}
}

// writeGCClaimedExternalScope writes a scope whose config.yaml gc wrote for an
// external server with an account: the shape the identity preflight reaches,
// where the account is a dolt.user the scope records itself.
func writeGCClaimedExternalScope(t *testing.T, scopeRoot, port, user string) {
	t.Helper()
	writeProjectIDMetadataFile(t, scopeRoot, "")
	config := "issue_prefix: gc\n" +
		"gc.endpoint_origin: city_canonical\n" +
		"gc.endpoint_status: verified\n" +
		"dolt.mode: server\n" +
		"dolt.host: 127.0.0.1\n" +
		"dolt.port: " + port + "\n" +
		"dolt.auto-start: false\n"
	if user != "" {
		config += "dolt.user: " + user + "\n"
	}
	if err := os.WriteFile(filepath.Join(scopeRoot, ".beads", "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The identity preflight reads a gc-claimed external scope's project_id as the
// scope's own dolt.user, with the password the scope keeps in .beads/.env.
func TestPreflightDatabaseProjectIDReaderUsesTheScopesAccount(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	writeGCClaimedExternalScope(t, city, port, "cityuser")
	writeScopeDoltPassword(t, city, "citypass")

	projectID, ok, err := preflightDatabaseProjectIDReader(city)(city)
	if err != nil || !ok || projectID != "p-real" {
		t.Fatalf("database project_id = (%q, %v, %v), want p-real read as cityuser", projectID, ok, err)
	}
}

// withScopeDoltConn, which the schema preflight runs through, connects as the
// same account.
func TestWithScopeDoltConnUsesTheScopesAccount(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	writeGCClaimedExternalScope(t, city, port, "cityuser")
	writeScopeDoltPassword(t, city, "citypass")

	var currentUser string
	ran, err := withScopeDoltConn(city, city, func(ctx context.Context, conn *sql.Conn, _ contract.DoltConnectionTarget) error {
		return conn.QueryRowContext(ctx, "SELECT SUBSTRING_INDEX(USER(), '@', 1)").Scan(&currentUser)
	})
	if err != nil || !ran {
		t.Fatalf("withScopeDoltConn = (%v, %v), want it to run", ran, err)
	}
	if currentUser != "cityuser" {
		t.Fatalf("connected as %q, want cityuser", currentUser)
	}
}

// A scope that records no account is still reached as root.
func TestPreflightDatabaseProjectIDReaderFallsBackToRootWithoutAnAccount(t *testing.T) {
	port, cleanup := startCityUserDoltServer(t)
	defer cleanup()
	city := t.TempDir()
	writeGCClaimedExternalScope(t, city, port, "")

	projectID, ok, err := preflightDatabaseProjectIDReader(city)(city)
	if err != nil || !ok || projectID != "p-real" {
		t.Fatalf("database project_id = (%q, %v, %v), want p-real read as root", projectID, ok, err)
	}
}
