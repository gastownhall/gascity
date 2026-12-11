package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	pinnedRigTestManagedPort = "3311"
	pinnedRigTestRigPort     = "4511"
)

// pinnedRigScriptRun is the observable result of one gc-beads-bd.sh run
// against fake bd, dolt and gc-helper binaries.
type pinnedRigScriptRun struct {
	out       string
	err       error
	rigPath   string
	doltLog   string
	bdLog     string
	helperLog string
}

// pinnedRigScriptOptions configures runPinnedRigGcBeadsBd.
type pinnedRigScriptOptions struct {
	op  string
	env []string
	// configTableMissing makes the fake dolt answer bd's config-table schema
	// probe with "table not found: config", as an empty database does, until
	// the fake bd init has run.
	configTableMissing bool
}

// runPinnedRigGcBeadsBd runs the real gc-beads-bd.sh for a rig scope
// ("pinned", prefix "pin") under a city whose gc helper reports the managed
// Dolt server on pinnedRigTestManagedPort. Every dolt, bd and gc-helper
// invocation is logged so callers can assert which endpoint each targeted.
func runPinnedRigGcBeadsBd(t *testing.T, opts pinnedRigScriptOptions) pinnedRigScriptRun {
	t.Helper()
	cityPath := t.TempDir()
	for _, dir := range []string{filepath.Join(cityPath, ".gc"), filepath.Join(cityPath, ".beads")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rigPath := filepath.Join(cityPath, "rigs", "pinned")
	if err := os.MkdirAll(filepath.Join(rigPath, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}

	materializeBuiltinPacksForTest(t, cityPath)
	script := gcBeadsBdScriptPath(cityPath)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logDir := t.TempDir()
	doltLog := filepath.Join(logDir, "dolt.log")
	bdLog := filepath.Join(logDir, "bd.log")
	helperLog := filepath.Join(logDir, "gc-helper.log")
	bdInitDone := filepath.Join(logDir, "bd-init-done")

	writeExec := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(filepath.Join(binDir, "bd"), `#!/bin/sh
printf '%s\n' "$*" >> '`+bdLog+`'
case "${1:-}" in
  --version|version) echo "bd version 1.2.1 (test)" ;;
  init) : > '`+bdInitDone+`' ;;
esac
exit 0
`)
	configProbe := ""
	if opts.configTableMissing {
		configProbe = `  *"SELECT 1 FROM config LIMIT 1"*)
    [ -f '` + bdInitDone + `' ] || { echo "table not found: config" >&2; exit 1; } ;;
`
	}
	writeExec(filepath.Join(binDir, "dolt"), `#!/bin/sh
printf '%s\n' "$*" >> '`+doltLog+`'
case "$*" in
`+configProbe+`esac
exit 0
`)
	// The city's managed Dolt server is live on the managed port, so the real
	// chooseManagedDoltPort answers with it ahead of GC_DOLT_PORT.
	fakeGC := filepath.Join(binDir, "gc-helper")
	writeExec(fakeGC, `#!/bin/sh
printf '%s\n' "$*" >> '`+helperLog+`'
case "$1 $2" in
  "dolt-state allocate-port") printf '`+pinnedRigTestManagedPort+`\n'; exit 0 ;;
  "dolt-config normalize-scope") exit 0 ;;
esac
exit 1
`)

	op := opts.op
	if op == "" {
		op = "init"
	}
	args := []string{op}
	if op == "init" {
		args = append(args, rigPath, "pin", "pinned")
	}
	cmd := exec.Command(script, args...)
	env := append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_BIN="+fakeGC,
		"GC_DOLT_INIT_LOCK_DIR="+t.TempDir(),
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)
	cmd.Env = sanitizedBaseEnv(append(env, opts.env...)...)
	out, err := cmd.CombinedOutput()

	readLog := func(path string) string {
		data, readErr := os.ReadFile(path)
		if readErr != nil && !os.IsNotExist(readErr) {
			t.Fatalf("read %s: %v", path, readErr)
		}
		return string(data)
	}
	return pinnedRigScriptRun{
		out:       string(out),
		err:       err,
		rigPath:   rigPath,
		doltLog:   readLog(doltLog),
		bdLog:     readLog(bdLog),
		helperLog: readLog(helperLog),
	}
}

// assertEveryDoltCallTargets fails unless the run made at least one dolt call
// and every one of them names host and port.
func assertEveryDoltCallTargets(t *testing.T, run pinnedRigScriptRun, host, port string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(run.doltLog), "\n")
	if strings.TrimSpace(run.doltLog) == "" {
		t.Fatalf("no dolt call made\nscript output:\n%s", run.out)
	}
	want := "--host " + host + " --port " + port + " "
	for _, line := range lines {
		if !strings.Contains(line, want) {
			t.Fatalf("dolt call does not target %s:%s:\n%s\nfull dolt log:\n%s", host, port, line, run.doltLog)
		}
	}
}

// TestGcBeadsBdInitForPinnedRigUsesRigEndpointNotManagedPort reproduces
// gastownhall/gascity#9122: gc projects a pinned rig's GC_DOLT_HOST and
// GC_DOLT_PORT onto the provider init op and marks the endpoint explicit with
// GC_DOLT_MANAGED_LOCAL=0, but the script replaced DOLT_PORT with
// `gc dolt-state allocate-port`, which prefers the city's live managed server.
// Every Dolt call the rig's init makes must target the rig's own endpoint, and
// the managed port helper must not be consulted at all.
func TestGcBeadsBdInitForPinnedRigUsesRigEndpointNotManagedPort(t *testing.T) {
	run := runPinnedRigGcBeadsBd(t, pinnedRigScriptOptions{env: []string{
		"GC_DOLT_MANAGED_LOCAL=0",
		"GC_DOLT_HOST=127.0.0.1",
		"GC_DOLT_PORT=" + pinnedRigTestRigPort,
	}})
	if run.err != nil {
		t.Fatalf("gc-beads-bd init failed: %v\n%s", run.err, run.out)
	}
	if strings.Contains(run.doltLog, "--port "+pinnedRigTestManagedPort) {
		t.Fatalf("pinned rig init talked to the city's managed Dolt port %s instead of the rig's port %s:\n%s", pinnedRigTestManagedPort, pinnedRigTestRigPort, run.doltLog)
	}
	assertEveryDoltCallTargets(t, run, "127.0.0.1", pinnedRigTestRigPort)
	if strings.Contains(run.helperLog, "dolt-state allocate-port") {
		t.Fatalf("explicit-endpoint init asked the gc helper for the managed port:\n%s", run.helperLog)
	}
}

// TestGcBeadsBdExplicitInitEndpointHosts covers the host shapes an explicit
// endpoint can take: a remote host is used verbatim, while an empty host and
// the loopback spellings connect through 127.0.0.1.
func TestGcBeadsBdExplicitInitEndpointHosts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		host     string
		wantHost string
	}{
		{name: "remote host", host: "db.example.test", wantHost: "db.example.test"},
		{name: "port only", host: "", wantHost: "127.0.0.1"},
		{name: "localhost", host: "localhost", wantHost: "127.0.0.1"},
		{name: "ipv6 loopback", host: "::1", wantHost: "127.0.0.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runPinnedRigGcBeadsBd(t, pinnedRigScriptOptions{env: []string{
				"GC_DOLT_MANAGED_LOCAL=0",
				"GC_DOLT_HOST=" + tc.host,
				"GC_DOLT_PORT=" + pinnedRigTestRigPort,
			}})
			if run.err != nil {
				t.Fatalf("gc-beads-bd init failed: %v\n%s", run.err, run.out)
			}
			assertEveryDoltCallTargets(t, run, tc.wantHost, pinnedRigTestRigPort)
			if strings.Contains(run.helperLog, "dolt-state allocate-port") {
				t.Fatalf("explicit-endpoint init asked the gc helper for the managed port:\n%s", run.helperLog)
			}
		})
	}
}

// TestGcBeadsBdStateFirstPortOutsideExplicitInit pins that the explicit
// endpoint marker changes init alone: an init without it (or with "1") and a
// health op with it still take allocate_port's managed answer over
// GC_DOLT_PORT, so long-lived agents keep their stale-port protection.
func TestGcBeadsBdStateFirstPortOutsideExplicitInit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		op     string
		marker []string
	}{
		{name: "init without marker", op: "init"},
		{name: "init with managed-local marker", op: "init", marker: []string{"GC_DOLT_MANAGED_LOCAL=1"}},
		{name: "health with explicit marker", op: "health", marker: []string{"GC_DOLT_MANAGED_LOCAL=0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := append([]string{
				"GC_DOLT_HOST=127.0.0.1",
				"GC_DOLT_PORT=" + pinnedRigTestRigPort,
			}, tc.marker...)
			run := runPinnedRigGcBeadsBd(t, pinnedRigScriptOptions{op: tc.op, env: env})
			if !strings.Contains(run.helperLog, "dolt-state allocate-port") {
				t.Fatalf("%s did not ask the gc helper for the managed port:\nhelper log:\n%s\nscript output:\n%s", tc.op, run.helperLog, run.out)
			}
			if strings.Contains(run.doltLog, "--port "+pinnedRigTestRigPort) || strings.Contains(run.out, ":"+pinnedRigTestRigPort) {
				t.Fatalf("%s used GC_DOLT_PORT %s instead of the managed port:\ndolt log:\n%s\nscript output:\n%s", tc.op, pinnedRigTestRigPort, run.doltLog, run.out)
			}
			if tc.op == "init" {
				if run.err != nil {
					t.Fatalf("gc-beads-bd init failed: %v\n%s", run.err, run.out)
				}
				assertEveryDoltCallTargets(t, run, "127.0.0.1", pinnedRigTestManagedPort)
				return
			}
			// Nothing listens on the managed port, so health fails naming the
			// endpoint it probed.
			if !strings.Contains(run.out, "127.0.0.1:"+pinnedRigTestManagedPort) && !strings.Contains(run.doltLog, "--port "+pinnedRigTestManagedPort) {
				t.Fatalf("health did not probe the managed port %s:\ndolt log:\n%s\nscript output:\n%s", pinnedRigTestManagedPort, run.doltLog, run.out)
			}
		})
	}
}

// TestGcBeadsBdExplicitInitRejectsInvalidPort pins that an explicit-endpoint
// init whose GC_DOLT_PORT is not a decimal TCP port fails before any dolt or
// bd call, naming the scope and the rejected port, instead of falling back to
// the city's managed server.
func TestGcBeadsBdExplicitInitRejectsInvalidPort(t *testing.T) {
	for _, port := range []string{"", "abc", "0", "070000", "65536", "12a"} {
		t.Run("port="+port, func(t *testing.T) {
			run := runPinnedRigGcBeadsBd(t, pinnedRigScriptOptions{env: []string{
				"GC_DOLT_MANAGED_LOCAL=0",
				"GC_DOLT_HOST=127.0.0.1",
				"GC_DOLT_PORT=" + port,
			}})
			if run.err == nil {
				t.Fatalf("init with explicit endpoint port %q succeeded, want refusal:\n%s", port, run.out)
			}
			if !strings.Contains(run.out, run.rigPath) || !strings.Contains(run.out, "GC_DOLT_PORT='"+port+"'") {
				t.Fatalf("refusal does not name the scope %s and the rejected port %q:\n%s", run.rigPath, port, run.out)
			}
			if run.doltLog != "" {
				t.Fatalf("refused init still called dolt:\n%s", run.doltLog)
			}
			if run.bdLog != "" {
				t.Fatalf("refused init still called bd:\n%s", run.bdLog)
			}
			if strings.Contains(run.helperLog, "dolt-state allocate-port") {
				t.Fatalf("refused init asked the gc helper for the managed port:\n%s", run.helperLog)
			}
		})
	}
}

// TestGcBeadsBdExplicitInitDoesNotStampWitnessFromManagedDataDir pins that an
// explicit loopback endpoint gets the remote host's fail-closed witness rule:
// the city's DATA_DIR is not that server's disk, so a database answering "no
// bd schema" is not proof this invocation created it, and the cross-era
// version witness must not be stamped. Without the marker the same shape is a
// fresh managed store and is stamped.
func TestGcBeadsBdExplicitInitDoesNotStampWitnessFromManagedDataDir(t *testing.T) {
	for _, tc := range []struct {
		name      string
		marker    []string
		wantStamp bool
	}{
		{name: "explicit endpoint", marker: []string{"GC_DOLT_MANAGED_LOCAL=0"}, wantStamp: false},
		{name: "managed endpoint", wantStamp: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := append([]string{
				"GC_DOLT_HOST=127.0.0.1",
				"GC_DOLT_PORT=" + pinnedRigTestRigPort,
			}, tc.marker...)
			run := runPinnedRigGcBeadsBd(t, pinnedRigScriptOptions{env: env, configTableMissing: true})
			if run.err != nil {
				t.Fatalf("gc-beads-bd init failed: %v\n%s", run.err, run.out)
			}
			_, statErr := os.Stat(filepath.Join(run.rigPath, ".beads", ".local_version"))
			stamped := statErr == nil
			if statErr != nil && !os.IsNotExist(statErr) {
				t.Fatalf("stat witness: %v", statErr)
			}
			if stamped != tc.wantStamp {
				t.Fatalf("witness stamped = %v, want %v\nscript output:\n%s", stamped, tc.wantStamp, run.out)
			}
		})
	}
}

// TestGcBeadsBdExplicitInitStampsWitnessForADatabaseItCreated pins the
// version witness for an explicit endpoint, whose disk gc cannot sample. bd
// 1.3.0 refuses a server-mode workspace whose .beads/dolt root has no witness,
// and a city scope always has that root, so a first init over a fresh
// database on such an endpoint needs the stamp. The evidence is SQL: the
// server did not list the database until this init's CREATE DATABASE, and it
// then held nothing bd wrote. The metadata-present row registers the database
// a second time before bd init (its forced re-seed finds it listed), so that
// evidence has to outlive the registration that produced it. A database the
// CREATE found holding bd's tables, or one listed before the CREATE, is no
// proof this init created it and gets no stamp.
func TestGcBeadsBdExplicitInitStampsWitnessForADatabaseItCreated(t *testing.T) {
	for _, tc := range []struct {
		name         string
		withMetadata bool
		markers      []string
		wantStamp    bool
	}{
		{name: "fresh scope, database created empty", markers: []string{"database-absent"}, wantStamp: true},
		{name: "metadata present, database created empty", withMetadata: true, markers: []string{"database-absent"}, wantStamp: true},
		{name: "database read as absent, holding bd tables", markers: []string{"database-absent", "tables-present"}},
		{name: "database listed before the CREATE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.withMetadata {
				// The forced re-seed takes the init lock, which needs flock.
				requireFlockForTest(t)
			}
			h := newGcBeadsBdHealTest(t, tc.withMetadata, 0, append([]string{"reset-done"}, tc.markers...)...)
			if err := os.WriteFile(filepath.Join(filepath.Dir(h.sqlLog), "bd-version"), []byte("bd version 1.3.0 (test)\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := h.runInit(t,
				"GC_DOLT_MANAGED_LOCAL=0",
				"GC_DOLT_HOST=127.0.0.1",
				"GC_DOLT_PORT="+pinnedRigTestRigPort,
			)
			if err != nil {
				t.Fatalf("gc-beads-bd init failed: %v\n%s", err, out)
			}
			witness, readErr := os.ReadFile(filepath.Join(h.cityPath, ".beads", ".local_version"))
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("read witness: %v", readErr)
			}
			if stamped := readErr == nil; stamped != tc.wantStamp {
				t.Fatalf("witness stamped = %v, want %v\nscript output:\n%s", stamped, tc.wantStamp, out)
			}
			if tc.wantStamp && string(witness) != "1.3.0\n" {
				t.Fatalf("witness = %q, want the version of the bd about to run (%q)", witness, "1.3.0\n")
			}
		})
	}
}
