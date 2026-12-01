package k8s

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"gopkg.in/yaml.v3"
)

// These B1 tests specify the projection independently of Start/stage wiring.
// Test seam: readStoreProjection returns relative filenames and rendered bytes;
// rigStoreStageEligible returns the selected root on eligibility, otherwise "".
// The nine errStoreProjectionRxx sentinels identify refusals without disclosing
// source contents. The builder may adapt this seam to its private result shape
// while retaining every behavioral assertion below.

func TestRigStoreStageEligibleShapes(t *testing.T) {
	city := filepath.Join(t.TempDir(), "city")
	rig := filepath.Join(city, "rigs", "frontend")
	for _, tc := range []struct {
		name     string
		work     string
		store    string
		city     string
		overlay  string
		copyFile bool
		prebaked bool
		endpoint bool
		want     string
	}{
		{name: "A descendant workdir", work: filepath.Join(rig, "src", "feature"), city: city, endpoint: true, want: rig},
		{name: "A-prime unrelated in-city workdir", work: filepath.Join(city, "other"), city: city, endpoint: true, want: rig},
		{name: "B workdir equals store condition6", work: rig, city: city, endpoint: true},
		{name: "C no staging condition4", work: city, city: city, endpoint: true},
		{name: "C overlay", work: city, city: city, endpoint: true, overlay: "overlay", want: rig},
		{name: "C copy_files", work: city, city: city, endpoint: true, copyFile: true, want: rig},
		{name: "D store inside workdir condition6", work: filepath.Join(city, "rigs"), city: city, endpoint: true},
		{name: "E city store condition5", work: filepath.Join(rig, "src"), city: city, store: city, endpoint: true},
		{name: "F external store condition5", work: filepath.Join(rig, "src"), city: city, store: filepath.Join(filepath.Dir(city), "outside"), endpoint: true},
		{name: "prebaked condition1", work: filepath.Join(rig, "src"), city: city, endpoint: true, prebaked: true},
		{name: "no city condition2", work: filepath.Join(rig, "src"), endpoint: true},
		{name: "no endpoint condition3", work: filepath.Join(rig, "src"), city: city},
		{name: "explicit rig overrides different scope", work: filepath.Join(rig, "src"), city: city, store: rig, endpoint: true, want: rig},
		{name: "dotdot escape", work: filepath.Join(rig, "src"), city: city, store: city + "/../outside", endpoint: true},
		{name: "shared-prefix sibling", work: filepath.Join(rig, "src"), city: city, store: city + "-sibling/rigs/frontend", endpoint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := runtime.Config{WorkDir: tc.work, OverlayDir: tc.overlay, Env: map[string]string{
				"GC_CITY": tc.city, "GC_BEADS_SCOPE_ROOT": rig, "GC_STORE_ROOT": tc.store,
			}}
			if tc.store == rig {
				cfg.Env["GC_BEADS_SCOPE_ROOT"] = filepath.Join(city, "rigs", "backend")
			}
			if tc.endpoint {
				cfg.Env["GC_DOLT_MANAGED_LOCAL"] = "1"
			}
			if tc.copyFile {
				cfg.CopyFiles = []runtime.CopyEntry{{Src: "source", RelDst: "destination"}}
			}
			got, ok := rigStoreStageEligible(cfg, tc.prebaked, podManagedDoltHost, podManagedDoltPort)
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("eligibility = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.want != "")
			}
		})
	}
}

func TestReadStoreProjectionAllowList(t *testing.T) {
	f := newStoreProjectionFixture(t)
	f.write("metadata.json", `{"backend":"dolt","database":"frontend.db","dolt_database":"bd_prj_frontend","dolt_mode":"server","project_id":"prj_frontend",`+
		`"dolt_server_host":"SENTINEL-NOT-A-SECRET-host","dolt_server_port":1234,"dolt_server_user":"SENTINEL-NOT-A-SECRET-user",`+
		`"dolt_password":"SENTINEL-NOT-A-SECRET-password","unknown":"SENTINEL-NOT-A-SECRET-unknown"}`)
	// All eleven observed top-level config names, plus unknown/deprecated keys.
	f.write("config.yaml", `issue_prefix: fe
issue-prefix: fe
dolt.auto-start: SENTINEL-NOT-A-SECRET-autostart
dolt:
  shared-server: SENTINEL-NOT-A-SECRET-shared
export.auto: SENTINEL-NOT-A-SECRET-export
backup.enabled: SENTINEL-NOT-A-SECRET-backup
gc.endpoint_origin: SENTINEL-NOT-A-SECRET-origin
gc.endpoint_status: SENTINEL-NOT-A-SECRET-status
types.custom: task,bug,feature
dolt.mode: server
sync:
  disable-event-flush: SENTINEL-NOT-A-SECRET-sync
dolt.shared-server: SENTINEL-NOT-A-SECRET-flat-shared
dolt.password: SENTINEL-NOT-A-SECRET-config-password
unknown: SENTINEL-NOT-A-SECRET-config-unknown
`)
	f.write("identity.toml", "# SENTINEL-NOT-A-SECRET-leading\n  [project]\nid   =   'prj_frontend' # SENTINEL-NOT-A-SECRET-trailing\n")
	for _, name := range []string{".beads-credential-key", ".env", "dolt/data", "backup/archive"} {
		writeProjectionTestFile(t, filepath.Join(f.rig, ".beads", name), "SENTINEL-NOT-A-SECRET-sibling")
	}
	assertProjectionIdentity(t, f.rig, "prj_frontend")
	got := requireStoreProjection(t, f.cfg)
	wantMeta := map[string]any{"backend": "dolt", "database": "frontend.db", "dolt_database": "bd_prj_frontend", "dolt_mode": "server", "project_id": "prj_frontend"}
	var metadata map[string]any
	if err := json.Unmarshal(got[".beads/metadata.json"], &metadata); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(metadata, wantMeta) {
		t.Fatalf("projected metadata = %#v, want exact allow-list %#v", metadata, wantMeta)
	}
	wantConfig := map[string]any{"issue_prefix": "fe", "issue-prefix": "fe", "types.custom": "task,bug,feature", "dolt.mode": "server"}
	var config map[string]any
	if err := yaml.Unmarshal(got[".beads/config.yaml"], &config); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config, wantConfig) {
		t.Fatalf("projected config = %#v, want exact allow-list %#v", config, wantConfig)
	}
	expectedRoot := t.TempDir()
	if err := contract.WriteProjectIdentity(fsys.OSFS{}, expectedRoot, "prj_frontend"); err != nil {
		t.Fatal(err)
	}
	wantIdentity, err := os.ReadFile(contract.ProjectIdentityPath(expectedRoot))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[".beads/identity.toml"], wantIdentity) {
		t.Fatalf("identity was not regenerated by the shared writer: %q", got[".beads/identity.toml"])
	}
	assertProjectionIdentity(t, materializeStoreProjection(t, got), "prj_frontend")
	if again := requireStoreProjection(t, f.cfg); !reflect.DeepEqual(got, again) {
		t.Fatal("two projections of the same source produced different bytes")
	}
	for _, key := range []string{"GC_BEADS_SCOPE_ROOT", "GC_RIG_ROOT", "BEADS_DIR"} {
		if strings.Contains(f.cfg.Env[key], "backend") {
			t.Fatalf("fixture accidentally selected backend: %s", key)
		}
	}
}

func TestReadStoreProjectionRefusals(t *testing.T) {
	type refusal struct {
		name, rule, file string
		want             error
		mutate           func(*storeProjectionFixture)
	}
	cases := []refusal{
		{"realpath escapes city", "R01", ".beads", errStoreProjectionR01, func(f *storeProjectionFixture) {
			outside := t.TempDir()
			if err := os.Rename(f.rig, filepath.Join(outside, "frontend")); err != nil {
				f.t.Fatal(err)
			}
			f.symlink(filepath.Join(outside, "frontend"), f.rig)
		}},
		{"ancestor component escapes city", "R01", ".beads", errStoreProjectionR01, func(f *storeProjectionFixture) {
			outside := t.TempDir()
			if err := os.Rename(filepath.Dir(f.rig), filepath.Join(outside, "rigs")); err != nil {
				f.t.Fatal(err)
			}
			f.symlink(filepath.Join(outside, "rigs"), filepath.Dir(f.rig))
		}},
		{"missing beads", "R02", ".beads", errStoreProjectionR02, func(f *storeProjectionFixture) { f.remove(".") }},
		{"beads is file", "R02", ".beads", errStoreProjectionR02, func(f *storeProjectionFixture) { f.remove("."); f.write(".", "SENTINEL-NOT-A-SECRET-file") }},
		{"beads is symlink", "R02", ".beads", errStoreProjectionR02, func(f *storeProjectionFixture) {
			f.remove(".")
			f.symlink(t.TempDir(), filepath.Join(f.rig, ".beads"))
		}},
		{"redirect", "R03", "redirect", errStoreProjectionR03, func(f *storeProjectionFixture) { f.write("redirect", "SENTINEL-NOT-A-SECRET-redirect") }},
		{"malformed metadata", "R05", "metadata.json", errStoreProjectionR05, func(f *storeProjectionFixture) {
			f.write("metadata.json", `{"SENTINEL-NOT-A-SECRET-malformed":`)
			_, _, err := contract.LoadMetadataState(fsys.OSFS{}, filepath.Join(f.rig, ".beads", "metadata.json"))
			var parseErr *contract.MetadataParseError
			if !errors.As(err, &parseErr) {
				f.t.Fatalf("fixture must fail the shared typed parse gate: %v", err)
			}
		}},
		{"wrong metadata backend", "R05", "metadata.json", errStoreProjectionR05, func(f *storeProjectionFixture) { f.metadata("backend", "sqlite") }},
		{"wrong metadata mode", "R05", "metadata.json", errStoreProjectionR05, func(f *storeProjectionFixture) { f.metadata("dolt_mode", "embedded") }},
		{"empty database", "R05", "metadata.json", errStoreProjectionR05, func(f *storeProjectionFixture) { f.metadata("dolt_database", "") }},
		{"metadata wrong field type", "R05", "metadata.json", errStoreProjectionR05, func(f *storeProjectionFixture) { f.metadata("project_id", []string{"SENTINEL-NOT-A-SECRET-type"}) }},
		{"strict YAML parse before tolerant prefix reader", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) {
			f.write("config.yaml", "issue_prefix: fe\n: not yaml\n")
			prefix, ok, err := contract.ReadIssuePrefix(fsys.OSFS{}, filepath.Join(f.rig, ".beads", "config.yaml"))
			if err != nil || !ok || prefix != "fe" {
				f.t.Fatalf("tolerant prefix precondition = %q, %v, %v", prefix, ok, err)
			}
		}},
		{"nonmapping YAML", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) { f.write("config.yaml", "- fe\n") }},
		{"no prefix despite frontend name", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) { f.write("config.yaml", "dolt.mode: server\n") }},
		{"empty prefix", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) { f.write("config.yaml", "issue_prefix: ''\n") }},
		{"prefix spellings disagree", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) { f.write("config.yaml", "issue_prefix: fe\nissue-prefix: be\n") }},
		{"wrong config mode", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) { f.write("config.yaml", "issue_prefix: fe\ndolt.mode: embedded\n") }},
		{"custom types sequence", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) {
			f.write("config.yaml", "issue_prefix: fe\ntypes.custom: [task, bug]\n")
		}},
		{"custom types mapping", "R06", "config.yaml", errStoreProjectionR06, func(f *storeProjectionFixture) {
			f.write("config.yaml", "issue_prefix: fe\ntypes.custom: {task: bug}\n")
		}},
		{"malformed identity", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) {
			f.write("identity.toml", "[project\nid = 'SENTINEL-NOT-A-SECRET-toml'\n")
		}},
		{"identity without project", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) { f.write("identity.toml", "# no project\n") }},
		{"identity empty id", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) { f.write("identity.toml", "[project]\nid = ' '\n") }},
		{"identity differs from metadata", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) { f.write("identity.toml", "[project]\nid = 'prj_other'\n") }},
		{"shared database rule without metadata id", "R07", "metadata.json", errStoreProjectionR07, func(f *storeProjectionFixture) {
			f.metadata("project_id", nil)
			f.metadata("dolt_database", "not-derived")
		}},
		{"R07-a unknown top-level key", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) {
			f.strictIdentity("version = 'SENTINEL-NOT-A-SECRET-a'\n[project]\nid = 'prj_frontend'\n")
		}},
		{"R07-b unknown project key", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) {
			f.strictIdentity("[project]\nid = 'prj_frontend'\nname = 'SENTINEL-NOT-A-SECRET-b'\n")
		}},
		{"R07-c nested table", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) {
			f.strictIdentity("[project]\nid = 'prj_frontend'\n[project.extra]\nvalue = 'SENTINEL-NOT-A-SECRET-c'\n")
		}},
		{"R07-d writer rejects quote", "R07", "identity.toml", errStoreProjectionR07, func(f *storeProjectionFixture) {
			id := "SENTINEL-NOT-A-SECRET-writer\"id"
			f.metadata("project_id", id)
			f.write("identity.toml", "[project]\nid = "+strconv.Quote(id)+"\n")
			assertProjectionIdentity(f.t, f.rig, id)
			if err := contract.WriteProjectIdentity(fsys.OSFS{}, t.TempDir(), id); err == nil {
				f.t.Fatal("writer-refusal fixture was accepted")
			}
		}},
		{"different nonempty prefix", "R08", "config.yaml", errStoreProjectionR08, func(f *storeProjectionFixture) { f.cfg.Env["GC_BEADS_PREFIX"] = "other" }},
		{"BEADS_DIR selects city", "R09", ".beads", errStoreProjectionR09, func(f *storeProjectionFixture) { f.cfg.Env["BEADS_DIR"] = filepath.Join(f.city, ".beads") }},
		{"BEADS_DIR selects other rig", "R09", ".beads", errStoreProjectionR09, func(f *storeProjectionFixture) {
			f.cfg.Env["BEADS_DIR"] = filepath.Join(f.city, "rigs", "backend", ".beads")
		}},
	}
	for _, name := range []string{"metadata.json", "identity.toml", "config.yaml"} {
		for _, shape := range []string{"missing", "symlink", "directory", "oversize"} {
			cases = append(cases, refusal{name + " " + shape, "R04", name, errStoreProjectionR04, func(f *storeProjectionFixture) {
				if shape == "oversize" {
					f.pad(name, (1<<20)+1)
					return
				}
				f.remove(name)
				switch shape {
				case "directory":
					if err := os.Mkdir(filepath.Join(f.rig, ".beads", name), 0o755); err != nil {
						f.t.Fatal(err)
					}
				case "symlink":
					// A malformed symlink target must still be R04, before readers.
					target := filepath.Join(t.TempDir(), "malformed")
					writeProjectionTestFile(f.t, target, "SENTINEL-NOT-A-SECRET-symlink")
					f.symlink(target, filepath.Join(f.rig, ".beads", name))
				}
			}})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newStoreProjectionFixture(t)
			tc.mutate(f)
			got, err := readStoreProjection(f.cfg)
			if !errors.Is(err, tc.want) {
				t.Fatalf("refusal = %v, want %s sentinel", err, tc.rule)
			}
			for i, other := range []error{errStoreProjectionR01, errStoreProjectionR02, errStoreProjectionR03, errStoreProjectionR04, errStoreProjectionR05, errStoreProjectionR06, errStoreProjectionR07, errStoreProjectionR08, errStoreProjectionR09} {
				if rule := fmt.Sprintf("R%02d", i+1); rule != tc.rule && errors.Is(err, other) {
					t.Errorf("%s refusal also matches %s", tc.rule, rule)
				}
			}
			if len(got) != 0 {
				t.Fatalf("refusal returned partial payload: %v", projectionFileNames(got))
			}
			for _, part := range []string{f.rig, tc.file, tc.rule} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("diagnostic %q lacks %q", err, part)
				}
			}
			if strings.Contains(err.Error(), "SENTINEL-NOT-A-SECRET-") {
				t.Fatalf("refusal disclosed source contents: %s", err)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func(*storeProjectionFixture)
	}{
		{"empty prefix", func(f *storeProjectionFixture) { f.cfg.Env["GC_BEADS_PREFIX"] = "" }},
		{"equal prefix", func(f *storeProjectionFixture) { f.cfg.Env["GC_BEADS_PREFIX"] = "fe" }},
		{"empty BEADS_DIR", func(f *storeProjectionFixture) { f.cfg.Env["BEADS_DIR"] = "" }},
		{"equal BEADS_DIR", func(f *storeProjectionFixture) { f.cfg.Env["BEADS_DIR"] = filepath.Join(f.rig, ".beads") }},
		{"metadata id absent derived database", func(f *storeProjectionFixture) { f.metadata("project_id", nil) }},
		{"optional database absent", func(f *storeProjectionFixture) { f.metadata("database", nil) }},
		{"alias prefix only optional config absent", func(f *storeProjectionFixture) { f.write("config.yaml", "issue-prefix: fe\n") }},
		{"canonical prefix only scalar bool", func(f *storeProjectionFixture) { f.write("config.yaml", "issue_prefix: fe\ntypes.custom: true\n") }},
		{"metadata at 1 MiB", func(f *storeProjectionFixture) { f.pad("metadata.json", 1<<20) }},
		{"identity at 1 MiB", func(f *storeProjectionFixture) { f.pad("identity.toml", 1<<20) }},
		{"config at 1 MiB", func(f *storeProjectionFixture) { f.pad("config.yaml", 1<<20) }},
	} {
		t.Run("accepted/"+tc.name, func(t *testing.T) {
			f := newStoreProjectionFixture(t)
			tc.mutate(f)
			requireStoreProjection(t, f.cfg)
		})
	}
}

func TestReadStoreProjectionDoesNotWriteTheRigTree(t *testing.T) {
	f := newStoreProjectionFixture(t)
	before := snapshotProjectionTree(t, f.city)
	requireStoreProjection(t, f.cfg)
	requireStoreProjection(t, f.cfg)
	if after := snapshotProjectionTree(t, f.city); !reflect.DeepEqual(before, after) {
		t.Fatal("successful projection changed controller bytes or metadata")
	}
	f.write("redirect", "SENTINEL-NOT-A-SECRET-redirect")
	before = snapshotProjectionTree(t, f.city)
	got, err := readStoreProjection(f.cfg)
	if !errors.Is(err, errStoreProjectionR03) || len(got) != 0 {
		t.Fatalf("refusal = %v, files = %v", err, projectionFileNames(got))
	}
	if after := snapshotProjectionTree(t, f.city); !reflect.DeepEqual(before, after) {
		t.Fatal("refused projection changed controller bytes or metadata")
	}
}

func TestRigStoreProjectionBindsWithTheUnchangedPatch(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("T-14 requires real python3 in the Bazel runtime (U15): %v", err)
	}
	python, err = filepath.Abs(python)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := runScriptCommand([]string{"PYTHONDONTWRITEBYTECODE=1"}, nil, python, "-c", "import json; print(json.dumps({'ready': True}))")
	if err != nil || strings.TrimSpace(string(probe)) != `{"ready": true}` {
		t.Fatalf("T-14 requires a usable real Python JSON runtime (U15): %v, %s", err, probe)
	}
	for _, tc := range []struct {
		name, prefix       string
		projected, callsBD bool
	}{
		{name: "existing projected identity", projected: true},
		{name: "missing metadata empty prefix refuses"},
		{name: "missing metadata nonempty prefix creates negative control", prefix: "fe", callsBD: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStoreProjectionFixture(t)
			root := t.TempDir()
			var files map[string][]byte
			if tc.projected {
				files = requireStoreProjection(t, f.cfg)
				root = materializeStoreProjection(t, files)
			}
			f.cfg.Env["GC_BEADS_PREFIX"] = tc.prefix
			fake := newFakeK8sOps()
			if err := initBeadsInPod(context.Background(), fake, "projection-test", f.cfg, "/workspace/rigs/frontend/src/feature", podManagedDoltHost, podManagedDoltPort); err != nil {
				t.Fatal(err)
			}
			var script string
			for _, call := range fake.calls {
				if call.method == "execInPod" && len(call.cmd) == 3 && call.cmd[0] == "sh" && call.cmd[1] == "-c" {
					if script != "" {
						t.Fatal("unexpected second patch invocation")
					}
					script = call.cmd[2]
				}
			}
			const separator = " && cd \"$WD\""
			cut := strings.Index(script, separator)
			if cut < 0 || !strings.HasPrefix(script, "WD=$(echo '") {
				t.Fatalf("unchanged leading WD assignment missing: %q", script)
			}
			patched := "WD=$(echo '" + base64.StdEncoding.EncodeToString([]byte(root)) + "' | base64 -d)" + script[cut:]
			bin := t.TempDir()
			log := filepath.Join(t.TempDir(), "bd-calls")
			writeProjectionTestFile(t, log, "")
			writeProjectionTestFile(t, filepath.Join(bin, "bd"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$BD_TEST_LOG\"\nexit 73\n")
			if err := os.Chmod(filepath.Join(bin, "bd"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(python, filepath.Join(bin, "python3")); err != nil {
				t.Fatal(err)
			}
			// Explicit child env: no credentials, inherited city or controller HOME.
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + t.TempDir(), "BD_TEST_LOG=" + log, "PYTHONDONTWRITEBYTECODE=1"}
			out, runErr := runScriptCommand(env, nil, "/bin/sh", "-c", patched)
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if tc.projected {
				if runErr != nil {
					t.Fatalf("unchanged patch failed: %v\n%s", runErr, out)
				}
				var before, after map[string]any
				if err := json.Unmarshal(files[".beads/metadata.json"], &before); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(filepath.Join(root, ".beads", "metadata.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, &after); err != nil {
					t.Fatal(err)
				}
				delete(before, "project_id")
				before["dolt_server_host"] = podManagedDoltHost
				port, err := strconv.Atoi(podManagedDoltPort)
				if err != nil {
					t.Fatal(err)
				}
				before["dolt_server_port"] = float64(port)
				if !reflect.DeepEqual(before, after) {
					t.Fatalf("patch changed binding beyond endpoint/id pop: got %#v, want %#v", after, before)
				}
				for _, name := range []string{"identity.toml", "config.yaml"} {
					data, err := os.ReadFile(filepath.Join(root, ".beads", name))
					if err != nil || !bytes.Equal(data, files[".beads/"+name]) {
						t.Fatalf("patch changed %s: %v", name, err)
					}
				}
			} else {
				var exit *exec.ExitError
				wantExit := 1
				if tc.callsBD {
					wantExit = 73
				}
				if !errors.As(runErr, &exit) || exit.ExitCode() != wantExit {
					t.Fatalf("negative patch exit = %v, want %d; output %s", runErr, wantExit, out)
				}
				if !tc.callsBD && !strings.Contains(string(out), "missing GC_BEADS_PREFIX and no .beads/metadata.json") {
					t.Fatalf("missing refusal diagnostic: %s", out)
				}
			}
			if tc.callsBD {
				if !strings.Contains(string(calls), "init --server --server-host "+podManagedDoltHost+" --server-port "+podManagedDoltPort+" -p fe") {
					t.Fatalf("negative control did not reach bd init: %q", calls)
				}
			} else if len(calls) != 0 {
				t.Fatalf("unexpected store creation: %s", calls)
			}
			for _, data := range []string{script, patched, string(out), string(calls), strings.Join(env, "\n")} {
				if strings.Contains(data, "SENTINEL-NOT-A-SECRET-") {
					t.Fatal("shell boundary disclosed a sentinel")
				}
			}
		})
	}
}

type storeProjectionFixture struct {
	t         *testing.T
	city, rig string
	cfg       runtime.Config
}

func newStoreProjectionFixture(t *testing.T) *storeProjectionFixture {
	t.Helper()
	city := t.TempDir()
	for _, scope := range []struct{ root, id, prefix, database string }{
		{city, "prj_city", "ct", "city.db"},
		{filepath.Join(city, "rigs", "frontend"), "prj_frontend", "fe", "frontend.db"},
		{filepath.Join(city, "rigs", "backend"), "prj_backend", "be", "backend.db"},
	} {
		if err := contract.WriteProjectIdentity(fsys.OSFS{}, scope.root, scope.id); err != nil {
			t.Fatal(err)
		}
		writeProjectionTestFile(t, filepath.Join(scope.root, ".beads", "metadata.json"), fmt.Sprintf(`{"backend":"dolt","database":%q,"dolt_database":%q,"dolt_mode":"server","project_id":%q}`, scope.database, "bd_"+scope.id, scope.id))
		writeProjectionTestFile(t, filepath.Join(scope.root, ".beads", "config.yaml"), "issue_prefix: "+scope.prefix+"\nissue-prefix: "+scope.prefix+"\ntypes.custom: task,bug\ndolt.mode: server\n")
	}
	rig := filepath.Join(city, "rigs", "frontend")
	return &storeProjectionFixture{t: t, city: city, rig: rig, cfg: runtime.Config{WorkDir: filepath.Join(rig, "src", "feature"), Env: map[string]string{
		"GC_CITY": city, "GC_BEADS_SCOPE_ROOT": rig, "GC_RIG_ROOT": rig, "BEADS_DIR": filepath.Join(rig, ".beads"), "BEADS_DOLT_AUTO_START": "0", "GC_DOLT_MANAGED_LOCAL": "1",
	}}}
}

func (f *storeProjectionFixture) write(name, data string) {
	f.t.Helper()
	writeProjectionTestFile(f.t, filepath.Join(f.rig, ".beads", name), data)
}

func (f *storeProjectionFixture) remove(name string) {
	f.t.Helper()
	if err := os.RemoveAll(filepath.Join(f.rig, ".beads", name)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *storeProjectionFixture) symlink(target, name string) {
	f.t.Helper()
	if err := os.Symlink(target, name); err != nil {
		f.t.Fatal(err)
	}
}

func (f *storeProjectionFixture) metadata(key string, value any) {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.rig, ".beads", "metadata.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	var metadata map[string]any
	if err := json.Unmarshal(data, &metadata); err != nil {
		f.t.Fatal(err)
	}
	if value == nil {
		delete(metadata, key)
	} else {
		metadata[key] = value
	}
	data, err = json.Marshal(metadata)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write("metadata.json", string(data))
}

func (f *storeProjectionFixture) strictIdentity(body string) {
	f.t.Helper()
	f.write("identity.toml", body)
	if _, _, err := contract.ReadProjectIdentity(fsys.OSFS{}, f.rig); err == nil {
		f.t.Fatal("strict-reader refusal fixture was accepted")
	}
}

func (f *storeProjectionFixture) pad(name string, size int) {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.rig, ".beads", name))
	if err != nil {
		f.t.Fatal(err)
	}
	if len(data) > size {
		f.t.Fatal("padding target is smaller than source")
	}
	f.write(name, string(data)+strings.Repeat(" ", size-len(data)))
}

func writeProjectionTestFile(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func requireStoreProjection(t *testing.T, cfg runtime.Config) map[string][]byte {
	t.Helper()
	files, err := readStoreProjection(cfg)
	if err != nil {
		t.Fatalf("valid frontend projection: %v", err)
	}
	want := []string{".beads/config.yaml", ".beads/identity.toml", ".beads/metadata.json"}
	if got := projectionFileNames(files); !reflect.DeepEqual(got, want) {
		t.Fatalf("projection file set = %v, want exactly %v", got, want)
	}
	for name, data := range files {
		if bytes.Contains(data, []byte("SENTINEL-NOT-A-SECRET-")) {
			t.Fatalf("%s disclosed a sentinel", name)
		}
	}
	return files
}

func projectionFileNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func materializeStoreProjection(t *testing.T, files map[string][]byte) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		writeProjectionTestFile(t, filepath.Join(root, filepath.FromSlash(name)), string(data))
	}
	return root
}

func assertProjectionIdentity(t *testing.T, root, want string) {
	t.Helper()
	id, ok, err := contract.ReadProjectIdentity(fsys.OSFS{}, root)
	if err != nil || !ok || id != want {
		t.Fatalf("shared identity reader = (%q, %v, %v), want %q", id, ok, err, want)
	}
}

type projectionTreeEntry struct {
	Data  string
	Size  int64
	Mode  fs.FileMode
	Mtime time.Time
}

func snapshotProjectionTree(t *testing.T, root string) map[string]projectionTreeEntry {
	t.Helper()
	snapshot := make(map[string]projectionTreeEntry)
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		item := projectionTreeEntry{Size: info.Size(), Mode: info.Mode(), Mtime: info.ModTime()}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			item.Data = string(data)
		}
		snapshot[rel] = item
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
