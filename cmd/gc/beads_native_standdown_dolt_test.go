package main

// WI-5 against a real Dolt sql-server (inside the Bazel test action): the
// monitor's per-tick cost on a bd 1.3 (native) city of one city and ten rig
// scopes, and the detection of a mid-run migrate of one rig store. Adopted
// from the v1.5.2 final review B probe. Skips when dolt is not on PATH.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/doltpool"
	"github.com/gastownhall/gascity/internal/events"
)

type standDownDolt struct {
	bin, dataDir string
	port         int
	cmd          *exec.Cmd
}

func startStandDownDolt(t *testing.T) *standDownDolt {
	t.Helper()
	bin, err := exec.LookPath("dolt")
	if err != nil {
		t.Skip("dolt not on PATH")
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := lis.Addr().(*net.TCPAddr).Port
	_ = lis.Close()
	d := &standDownDolt{bin: bin, dataDir: filepath.Join(t.TempDir(), "data"), port: port}
	if err := os.MkdirAll(d.dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "sql-server", "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--data-dir", d.dataDir)
	cmd.Env = append(os.Environ(), "DOLT_ROOT_PATH="+d.dataDir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	d.cmd = cmd
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	db, err := doltpool.Open("127.0.0.1", strconv.Itoa(port), "root", "", "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for db.Ping() != nil {
		if time.Now().After(deadline) {
			t.Fatal("dolt not ready")
		}
		time.Sleep(200 * time.Millisecond)
	}
	return d
}

func writeStandDownDoltScope(t *testing.T, dir, origin string, port int, database string) {
	t.Helper()
	beadsDir := filepath.Join(dir, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"backend":"dolt","database":%q,"dolt_database":%q,"dolt_mode":"server","dolt_server_host":"127.0.0.1","dolt_server_port":%d,"project_id":"p-%s"}`, database, database, port, database)
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	admin, err := doltpool.Open("127.0.0.1", strconv.Itoa(port), "root", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("CREATE DATABASE IF NOT EXISTS `" + database + "`"); err != nil {
		t.Fatalf("create database: %v", err)
	}
	cfg := fmt.Sprintf("issue_prefix: fb\ngc.endpoint_origin: %s\ngc.endpoint_status: verified\ndolt.auto-start: false\ndolt.host: 127.0.0.1\ndolt.port: %d\n", origin, port)
	if err := os.WriteFile(filepath.Join(beadsDir, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Per-tick cost of the WI-5 monitor on a bd 1.3 direct (native) city, against
// a real Dolt sql-server, plus the real detection path for a mid-run migrate.
func TestNativeStandDownRealDoltTickCostAndDetection(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	d := startStandDownDolt(t)
	root := t.TempDir()
	city := filepath.Join(root, "city")
	scopes := []string{city}
	writeStandDownDoltScope(t, city, "city_canonical", d.port, "fbcity")
	for i := 0; i < 10; i++ {
		rig := filepath.Join(root, fmt.Sprintf("rig%02d", i))
		writeStandDownDoltScope(t, rig, "explicit", d.port, fmt.Sprintf("fbrig%02d", i))
		scopes = append(scopes, rig)
	}
	// Fake bd 1.3.4 on PATH so the fingerprint stat path is the real one.
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte("#!/bin/sh\necho 'bd version 1.3.4 (fake)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx := context.Background()
	var stores []*beads.NativeDoltStore
	for _, scope := range scopes {
		store, err := beads.OpenNativeDoltStoreAt(ctx, scope, nil)
		if err != nil {
			t.Fatalf("native open %s: %v", scope, err)
		}
		t.Cleanup(func() { _ = store.CloseStore() })
		stores = append(stores, store)
	}
	first := newBeadsPreflightChecker(city, "bd").CheckSchemaCompat(city)
	t.Logf("schema_compat(city) at v66: %s %q details=%+v", first.State, first.Summary, first.Details)
	rig := newBeadsPreflightChecker(city, "bd").CheckSchemaCompat(scopes[1])
	t.Logf("schema_compat(rig00) at v66: %s %q", rig.State, rig.Summary)
	if first.State != contract.PreflightCheckPass || rig.State != contract.PreflightCheckPass {
		t.Fatalf("cursor reader did not read the real store; measurement would be meaningless")
	}

	const rounds = 20
	start := time.Now()
	for k := 0; k < rounds; k++ {
		checker := newBeadsPreflightChecker(city, "bd")
		for _, scope := range scopes {
			_ = checker.CheckSchemaCompat(scope)
		}
	}
	perTick := time.Since(start) / rounds
	t.Logf("MEASURE schema_compat over %d native scopes: %v per tick (%v per scope)", len(scopes), perTick, perTick/time.Duration(len(scopes)))

	start = time.Now()
	for k := 0; k < rounds; k++ {
		_, _ = bdBinaryFingerprintForCity(city)
	}
	t.Logf("MEASURE bd fingerprint (stat only): %v per tick", time.Since(start)/rounds)

	reopens := 0
	rec := events.NewFake()
	held := stores
	m := &nativeStandDownMonitor{
		cityPath:    city,
		fingerprint: func() (string, error) { return bdBinaryFingerprintForCity(city) },
		checker:     func() nativeStandDownChecker { return newBeadsPreflightChecker(city, "bd") },
		held:        func() []*beads.NativeDoltStore { return held },
		reopen:      func() { reopens++; held = nil },
		recorder:    rec,
		logf:        func(format string, args ...any) { t.Logf("monitor: "+format, args...) },
	}
	m.tick() // first tick also runs bd_series once
	start = time.Now()
	for k := 0; k < rounds; k++ {
		m.tick()
	}
	t.Logf("MEASURE full monitor tick, %d native scopes, bd unchanged: %v per tick (reopens=%d)", len(scopes), time.Since(start)/rounds, reopens)
	if reopens != 0 {
		t.Fatalf("bd 1.3 city stood down: reopens=%d", reopens)
	}
	if _, ok, _ := beads.ReadNativeStandDownMarker(city); ok {
		t.Fatal("marker written on a healthy bd 1.3 city")
	}

	// Mid-run migrate of ONE rig store (cursor half of bd migrate schema).
	raw, err := doltpool.Open("127.0.0.1", strconv.Itoa(d.port), "root", "", "fbrig03")
	if err != nil {
		t.Fatal(err)
	}
	for v := 67; v <= 74; v++ {
		if _, err := raw.Exec("INSERT INTO schema_migrations (version) VALUES (?)", v); err != nil {
			t.Fatalf("bump: %v", err)
		}
	}
	target := stores[4]
	if beads.NativeDoltStoreScope(target) != filepath.Clean(scopes[4]) {
		t.Fatalf("scope mismatch %q vs %q", beads.NativeDoltStoreScope(target), scopes[4])
	}
	m.tick()
	t.Logf("after migrate of rig03: reopens=%d fenced(rig03)=%v fenced(city)=%v", reopens, beads.NativeDoltStoreStoodDown(target), beads.NativeDoltStoreStoodDown(stores[0]))
	if !beads.NativeDoltStoreStoodDown(target) || reopens != 1 {
		t.Fatal("migrated rig store not stood down within one tick")
	}
	var before, after int
	_ = raw.QueryRow("SELECT COUNT(*) FROM issues").Scan(&before)
	if _, err := target.Create(beads.Bead{Title: "must not land", Type: "task"}); !errors.Is(err, beads.ErrNativeSchemaSkew) {
		t.Fatalf("create on stood-down rig = %v", err)
	}
	_ = raw.QueryRow("SELECT COUNT(*) FROM issues").Scan(&after)
	if before != after {
		t.Fatalf("write landed after stand-down: %d -> %d", before, after)
	}
	if beads.NativeDoltStoreStoodDown(stores[0]) {
		t.Fatal("city store fenced by a rig's migrate")
	}
	for _, e := range rec.Events {
		t.Logf("event %s subject=%s", e.Type, e.Subject)
	}
	marker, ok, _ := beads.ReadNativeStandDownMarker(city)
	t.Logf("marker ok=%v %+v", ok, marker)
}

// The per-tick cursor read is one round trip with no information_schema
// probes; a missing cursor table still reads as version 0 (behind, not
// gated), and a lane ahead of the library still FAILs.
func TestNativeStandDownRealDoltCursorReadToleratesMissingTables(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	d := startStandDownDolt(t)
	root := t.TempDir()
	city := filepath.Join(root, "city")
	writeStandDownDoltScope(t, city, "city_canonical", d.port, "fbmissing")
	raw, err := doltpool.Open("127.0.0.1", strconv.Itoa(d.port), "root", "", "fbmissing")
	if err != nil {
		t.Fatal(err)
	}
	checker := newBeadsPreflightChecker(city, "bd")
	if got := checker.CheckSchemaCompat(city); got.State != contract.PreflightCheckPass || got.Details.SchemaVersion != 0 {
		t.Fatalf("no cursor tables: %s %q main=%d, want PASS at 0", got.State, got.Summary, got.Details.SchemaVersion)
	}
	if _, err := raw.Exec("CREATE TABLE schema_migrations (version INT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("INSERT INTO schema_migrations VALUES (66)"); err != nil {
		t.Fatal(err)
	}
	if got := checker.CheckSchemaCompat(city); got.State != contract.PreflightCheckPass || got.Details.SchemaVersion != 66 {
		t.Fatalf("main only at 66: %s %q main=%d, want PASS at 66", got.State, got.Summary, got.Details.SchemaVersion)
	}
	if _, err := raw.Exec("INSERT INTO schema_migrations VALUES (74)"); err != nil {
		t.Fatal(err)
	}
	if got := checker.CheckSchemaCompat(city); got.State != contract.PreflightCheckFail {
		t.Fatalf("main at 74, ignored table missing: %s %q, want FAIL", got.State, got.Summary)
	}
}
