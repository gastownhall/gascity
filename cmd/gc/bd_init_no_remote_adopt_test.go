//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// gc's stores never adopt a Dolt remote derived from git origin. Given no
// remote, bd 1.5 derives one from origin and refuses a non-interactive
// `bd init` whose origin already has Dolt history (gastownhall/beads#8353),
// and a rig is often a clone of a project that has some. So every bd init gc
// spawns carries BD_NO_REMOTE_ADOPT=1 (bd 1.4.x init has no --no-adopt flag
// and ignores the variable), and no other bd command gc runs does: `bd dolt
// push` and `bd sync` read it too.

// TestGcBeadsBdInitsAloneOptOutOfOriginAdoption runs each bd init the bundled
// provider script has, and the same bd runners with other commands, against a
// bd that records the BD_NO_REMOTE_ADOPT it was handed. Each case runs in a
// subshell of its own, so the answer does not depend on whether the shell
// keeps an assignment made before a function call once the call returns.
func TestGcBeadsBdInitsAloneOptOutOfOriginAdoption(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRootForLint(t), "examples", "bd", "assets", "scripts", "gc-beads-bd.sh"))
	if err != nil {
		t.Fatal(err)
	}
	var harness strings.Builder
	harness.WriteString("connect_host() { echo 127.0.0.1; }\n" +
		"dump_bd_init_forensics() { :; }\n" +
		"scope_is_proxied() { return 1; }\n" +
		"scope_pins_shared_server_off() { return 1; }\n")
	for _, part := range []string{
		"die", "trace_bd_argv", "run_bd_pinned", "run_bd_init_pinned", "run_bd_init_pinned_over_verified_empty",
		"require_proxied_idle_timeout", "pin_proxied_shared_server_off", "run_bd_init_proxied",
		"run_bd_doltlite", "run_bd_doltlite_init", "run_provider_owned_bd",
	} {
		harness.WriteString(extractShellFunction(t, string(data), part) + "\n")
	}
	type row struct{ label, call, argv string }
	rows := []row{
		{"init-pinned", `run_bd_init_pinned "$SCOPE" fe fe_db 127.0.0.1`, "init --quiet --server -p fe --database fe_db "},
		{"init-pinned-force", `run_bd_init_pinned "$SCOPE" fe fe_db 127.0.0.1 true`, "init --force --quiet --server -p fe "},
		{"init-verified-empty", `run_bd_init_pinned_over_verified_empty "$SCOPE" fe fe_db 127.0.0.1`, "init --quiet --server -p fe --database fe_db "},
		{"init-proxied", `run_bd_init_proxied "$SCOPE" fe fe_db`, "init --quiet --proxied-server --proxied-server-idle-timeout 0 "},
		{"init-doltlite", `run_bd_doltlite_init "$SCOPE" fe fe_db`, "init --quiet -p fe --database fe_db "},
		{"init-doltlite-reinit", `run_bd_doltlite_init "$SCOPE" fe fe_db true`, "init --reinit-local --quiet -p fe "},
		{"pinned-other", `run_bd_pinned "$SCOPE" config get issue_prefix`, "config get issue_prefix"},
		{"doltlite-other", `run_bd_doltlite "$SCOPE" config get issue_prefix`, "config get issue_prefix"},
		{"provider-owned-other", `run_provider_owned_bd "$SCOPE" ping`, "ping"},
	}
	harness.WriteString("DOLT_PORT=3307 DOLT_USER=root DOLT_PASSWORD=\n" +
		"GC_BEADS_PROXIED_IDLE_TIMEOUT=0\n" +
		"run_case() { label=$1; shift; ( NOADOPT_CASE=$label; export NOADOPT_CASE; \"$@\" ) || echo \"case $label failed\" >&2; }\n")
	for _, r := range rows {
		harness.WriteString("run_case " + r.label + " " + r.call + "\n")
	}

	scope := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	bd := writeNamedTestScript(t, "bd", "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$NOADOPT_CASE\" \"${BD_NO_REMOTE_ADOPT-<unset>}\" \"$*\" >> "+shellSingleQuote(logPath)+"\n")
	var base []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GC_") || strings.HasPrefix(key, "BEADS_") || strings.HasPrefix(key, "BD_") {
			continue
		}
		base = append(base, entry)
	}
	base = append(base, "BD_BIN="+bd, "SCOPE="+scope)

	for _, shell := range [][]string{{"sh"}, {"bash", "--posix"}} {
		for _, inherited := range []string{"", "0"} {
			name := strings.Join(shell, " ") + "/inherited=" + inherited
			t.Run(name, func(t *testing.T) {
				_ = os.Remove(logPath)
				env := append([]string(nil), base...)
				want := "<unset>"
				if inherited != "" {
					env = append(env, "BD_NO_REMOTE_ADOPT="+inherited)
					want = inherited
				}
				args := append(append([]string(nil), shell[1:]...), "-c", harness.String())
				stdout, stderr, runErr := runGCBeadsBdCommand(t, env, shell[0], args...)
				if runErr != nil || strings.Contains(stderr, "failed") {
					t.Fatalf("harness: err=%v\nstdout=%s\nstderr=%s", runErr, stdout, stderr)
				}
				logged, err := os.ReadFile(logPath)
				if err != nil {
					t.Fatalf("no bd ran: %v\nstderr=%s", err, stderr)
				}
				lines := strings.Split(strings.TrimSuffix(string(logged), "\n"), "\n")
				if len(lines) != len(rows) {
					t.Fatalf("bd ran %d times, want %d:\n%s", len(lines), len(rows), logged)
				}
				for i, r := range rows {
					fields := strings.SplitN(lines[i], "|", 3)
					if len(fields) != 3 || fields[0] != r.label || !strings.HasPrefix(fields[2], r.argv) {
						t.Errorf("bd run %d = %q, want case %s with argv %q...", i, lines[i], r.label, r.argv)
						continue
					}
					wantAdopt := want
					if strings.HasPrefix(r.label, "init-") {
						wantAdopt = "1"
					}
					if fields[1] != wantAdopt {
						t.Errorf("%s: bd %q saw BD_NO_REMOTE_ADOPT=%s, want %s", r.label, fields[2], fields[1], wantAdopt)
					}
				}
			})
		}
	}
}

// TestDefaultRigBdStoreInitOptsOutOfOriginAdoption pins the same rule on gc's
// own rig-store initializer, on both of its arms: its bd init carries
// BD_NO_REMOTE_ADOPT=1, and any other bd it runs does not.
func TestDefaultRigBdStoreInitOptsOutOfOriginAdoption(t *testing.T) {
	for _, tc := range []struct {
		name, arm string
		proxied   bool
	}{
		{name: "proxied", arm: "--proxied-server", proxied: true},
		{name: "direct", arm: "--server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			city := t.TempDir()
			rig := filepath.Join(city, "rigs", "api")
			mustMkdirAll(t, rig)
			var runs string
			if tc.proxied {
				runs = recordDefaultRigInit(t, city, rig, "api")
			} else {
				// A non-bd-contract city keeps the direct --server arm (see
				// TestDefaultRigBdStoreKeepsDirectServerForNonBdContractCity).
				cityTOML := "[workspace]\nname = \"tincan-city\"\n\n[beads]\nprovider = \"doltlite\"\n\n" +
					"[[rigs]]\nname = \"api\"\npath = " + strconv.Quote(rig) + "\nprefix = \"api\"\n"
				if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(cityTOML), 0o644); err != nil { //nolint:gosec // fixture
					t.Fatal(err)
				}
				runs = recordDefaultRigBdRuns(t, city, rig, "api")
			}
			inits := 0
			for _, line := range strings.Split(strings.TrimSuffix(runs, "\n"), "\n") {
				if !strings.HasPrefix(line, "init ") {
					if !strings.HasSuffix(line, " BD_NO_REMOTE_ADOPT=<unset>") {
						t.Errorf("a bd run other than init was handed BD_NO_REMOTE_ADOPT: %s", line)
					}
					continue
				}
				inits++
				if !strings.HasPrefix(line, "init "+tc.arm+" ") {
					t.Errorf("bd init = %s, want the %s arm", line, tc.arm)
				}
				if !strings.HasSuffix(line, " BD_NO_REMOTE_ADOPT=1") {
					t.Errorf("bd init was not handed BD_NO_REMOTE_ADOPT=1: %s", line)
				}
			}
			if inits == 0 {
				t.Fatalf("the initializer ran no bd init:\n%s", runs)
			}
		})
	}
}
