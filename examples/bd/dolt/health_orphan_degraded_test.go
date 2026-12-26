package dolt_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestHealthScriptOrphanCheckDegraded guards that an orphan list built from the
// metadata fallback over an incomplete rig set is reported as unknown, never as
// confirmed orphans: live external rig databases show up there when
// `gc rig list` fails or times out under Dolt load.
func TestHealthScriptOrphanCheckDegraded(t *testing.T) {
	if _, errT := exec.LookPath("timeout"); errT != nil {
		if _, errG := exec.LookPath("gtimeout"); errG != nil {
			t.Skip("neither timeout nor gtimeout installed; skipping")
		}
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed; skipping")
	}

	const (
		rigListOK      = `printf '{"rigs":[]}'; exit 0`
		rigListFails   = `exit 1`
		rigListSlow    = `sleep 5; printf '{"rigs":[]}'; exit 0`
		rigListGarbage = `printf 'not json'; exit 0`
		rigListSilent  = `exit 0`
		cleanupFails   = `exit 1`
		cleanupOK      = `printf '{"dropped":{"names":["extdb"]}}'; exit 0`
	)
	cases := []struct {
		name         string
		rigList      string
		cleanup      string
		wantDegraded bool
	}{
		{"rig list fails, fallback used", rigListFails, cleanupFails, true},
		{"rig list times out, fallback used", rigListSlow, cleanupFails, true},
		{"rig list unparseable, fallback used", rigListGarbage, cleanupFails, true},
		{"rig list silent, fallback used", rigListSilent, cleanupFails, true},
		{"rig list confirms no rigs, fallback used", rigListOK, cleanupFails, false},
		{"rig list fails but cleanup authority answers", rigListFails, cleanupOK, false},
	}

	root := repoRoot(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
				[]byte(`{"dolt_database":"hq"}`), 0o644); err != nil {
				t.Fatalf("write metadata: %v", err)
			}
			dataDir := t.TempDir()
			for _, db := range []string{"hq", "extdb"} {
				if err := os.MkdirAll(filepath.Join(dataDir, db, ".dolt"), 0o755); err != nil {
					t.Fatalf("mkdir db %s: %v", db, err)
				}
			}
			binDir := t.TempDir()
			writeExecutable(t, filepath.Join(binDir, "gc"), "#!/bin/sh\n"+
				"if [ \"$1\" = rig ]; then "+tc.rigList+"; fi\n"+
				"if [ \"$1\" = dolt-cleanup ]; then "+tc.cleanup+"; fi\n"+
				"exit 1\n")
			for _, name := range []string{"lsof", "nc", "dolt"} {
				writeExecutable(t, filepath.Join(binDir, name), "#!/bin/sh\nexit 1\n")
			}
			env := append(filteredEnv("PATH"),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GC_CITY_PATH="+cityPath,
				"GC_PACK_DIR="+root,
				"GC_DOLT_DATA_DIR="+dataDir,
				"GC_DOLT_HOST=127.0.0.1",
				"GC_DOLT_PORT="+strconv.Itoa(59996),
				"GC_DOLT_USER=root",
				"GC_DOLT_PASSWORD=",
				"GC_DOLT_RIG_LIST_TIMEOUT_SECS=1",
				"GC_HEALTH_SKIP_ZOMBIE_SCAN=1",
			)

			out, err := newHealthScriptCmd(root, env, "--json").Output()
			if err != nil {
				t.Fatalf("health run.sh --json failed: %v\n%s", err, out)
			}
			var report struct {
				Degraded *bool `json:"orphan_check_degraded"`
			}
			if err := json.Unmarshal(out, &report); err != nil {
				t.Fatalf("parse health JSON: %v\n%s", err, out)
			}
			if report.Degraded == nil {
				t.Fatalf("orphan_check_degraded missing:\n%s", out)
			}
			if *report.Degraded != tc.wantDegraded {
				t.Errorf("orphan_check_degraded = %v, want %v\n%s", *report.Degraded, tc.wantDegraded, out)
			}

			// The server is unreachable, so human mode exits non-zero.
			human, _ := newHealthScriptCmd(root, env).CombinedOutput()
			if got := strings.Contains(string(human), "Orphans: UNKNOWN"); got != tc.wantDegraded {
				t.Errorf("human output says UNKNOWN = %v, want %v\n%s", got, tc.wantDegraded, human)
			}
			if tc.wantDegraded && strings.Contains(string(human), "Orphans: 1") {
				t.Errorf("degraded scan reported as a confirmed orphan count\n%s", human)
			}
		})
	}
}
