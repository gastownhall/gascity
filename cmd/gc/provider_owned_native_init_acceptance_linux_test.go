package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Linux-only because the real provider script is driven through the existing
// Linux subprocess helper. Production decisions belong in untagged helpers.
func TestNativeBdInitArgvFollowsTheScript(t *testing.T) {
	type row struct {
		name, transport, target, idle, host, port, socket, proxyHost, proxyPort, proxySocket, prefix, database, user string
		refuse, noDir                                                                                                bool
	}
	rows := []row{
		{name: "direct local", transport: "direct", target: "local"},
		{name: "direct external TCP", transport: "direct", target: "external", host: "::1", port: "3310"},
		{name: "direct external socket wins", transport: "direct", target: "external", host: "ignored", port: "3310", socket: "/tmp/direct.sock"},
		{name: "direct external TCP with a configured user", transport: "direct", target: "external", host: "::1", port: "3310", user: "cityuser"},
		{name: "direct external socket with a configured user", transport: "direct", target: "external", host: "ignored", port: "3310", socket: "/tmp/direct.sock", user: "cityuser"},
		{name: "direct local ignores a configured user", transport: "direct", target: "local", user: "cityuser"},
		{name: "proxied external ignores a configured user", transport: "proxied", target: "external", idle: "45s", proxyHost: "db.example", proxyPort: "3311", user: "cityuser"},
		{name: "proxied local", transport: "proxied", target: "local", idle: "45s"},
		{name: "proxied external TCP", transport: "proxied", target: "external", idle: "45s", proxyHost: "db.example", proxyPort: "3311"},
		{name: "proxied external socket wins", transport: "proxied", target: "external", idle: "45s", proxyHost: "ignored", proxyPort: "3311", proxySocket: "/tmp/proxy.sock"},
		{name: "idle text is not validated", transport: "proxied", target: "local", idle: "bad duration"},
		{name: "optional database omitted", transport: "direct", target: "local", database: "omit"},
		{name: "proxied local no idle", transport: "proxied", target: "local", refuse: true},
		{name: "idle refusal precedes external endpoint", transport: "proxied", target: "external", refuse: true},
		{name: "direct external no endpoint", transport: "direct", target: "external", refuse: true},
		{name: "direct external no port", transport: "direct", target: "external", host: "db.example", refuse: true},
		{name: "direct external no host", transport: "direct", target: "external", port: "3310", refuse: true},
		{name: "proxied external no endpoint", transport: "proxied", target: "external", idle: "45s", refuse: true},
		{name: "proxied external no port", transport: "proxied", target: "external", idle: "45s", proxyHost: "db.example", refuse: true},
		{name: "proxied external no host", transport: "proxied", target: "external", idle: "45s", proxyPort: "3311", refuse: true},
		{name: "invalid pair", transport: "other", target: "local", refuse: true},
		{name: "invalid target", transport: "direct", target: "other", refuse: true},
		{name: "usage no prefix", transport: "direct", target: "local", prefix: "omit", refuse: true},
		{name: "usage no dir", transport: "direct", target: "local", noDir: true, refuse: true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			scope := filepath.Join(t.TempDir(), "scope")
			mustMkdirAll(t, scope)
			log := filepath.Join(t.TempDir(), "argv")
			bd := writeNamedTestScript(t, "bd", "#!/bin/sh\nprintf '%s\\000' \"$@\" > "+shellSingleQuote(log)+"\n")
			values := map[string]string{"GC_BEADS_TRANSPORT": row.transport, "GC_BEADS_TARGET": row.target, "GC_BEADS_PROXIED_IDLE_TIMEOUT": row.idle, "GC_DOLT_HOST": row.host, "GC_DOLT_PORT": row.port, "GC_DOLT_USER": row.user, "BEADS_DOLT_SERVER_SOCKET": row.socket, "GC_BEADS_PROXY_EXTERNAL_HOST": row.proxyHost, "GC_BEADS_PROXY_EXTERNAL_PORT": row.proxyPort, "GC_BEADS_PROXY_EXTERNAL_SOCKET": row.proxySocket}
			prefix, database := "fe", "fixture_db"
			if row.prefix == "omit" {
				prefix = ""
			}
			if row.database == "omit" {
				database = ""
			}
			dir := scope
			if row.noDir {
				dir = ""
			}
			env := nativeInitEnvironment(t, t.TempDir(), scope, bd, values)
			out, scriptErr := runProviderOwnedScriptOp(t, env, "init", dir, prefix, database)
			if (scriptErr != nil) != row.refuse {
				t.Fatalf("REOPEN: script error=%v; refuse=%v; out=%s", scriptErr, row.refuse, out)
			}
			goScope := filepath.Join(t.TempDir(), "scope")
			mustMkdirAll(t, goScope)
			goDir := goScope
			if row.noDir {
				goDir = ""
			}
			got, err := nativeBdInitArgv(goDir, prefix, database, func(key string) string { return values[key] })
			if row.refuse {
				if err == nil {
					t.Errorf("Go accepted refusal: script=%q", out)
				} else if nativeInitNormalize(err.Error(), goScope) != nativeInitNormalize(strings.TrimSuffix(out, "\n"), scope) {
					t.Errorf("Go refusal=%q; script=%q", err.Error(), out)
				}
				for _, root := range []string{scope, goScope} {
					if _, statErr := os.Stat(filepath.Join(root, ".beads")); !os.IsNotExist(statErr) {
						t.Errorf("refusal created .beads under %s (stat=%v)", root, statErr)
					}
				}
				if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
					t.Errorf("refusal invoked bd (stat=%v)", statErr)
				}
				if len(got) != 0 {
					t.Errorf("refusal argv=%q", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := nativeInitReadArgv(t, log)
			for i := range want {
				if want[i] == scope {
					want[i] = goScope
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("init argv=%q; script=%q", got, want)
			}
			// Parity alone would pass with neither side passing the account, so
			// pin it: a direct-external init hands bd the configured user, and
			// nothing else does.
			wantUser := row.user != "" && row.transport == "direct" && row.target == "external"
			idx := slices.Index(want, "--server-user")
			switch {
			case wantUser && (idx < 0 || idx+1 >= len(want) || want[idx+1] != row.user):
				t.Errorf("script argv=%q, want --server-user %s", want, row.user)
			case !wantUser && idx >= 0:
				t.Errorf("script argv=%q carries --server-user without a configured direct-external account", want)
			}
		})
	}
}

func TestNativeBdFreshDirAnchorFollowsTheScript(t *testing.T) {
	shapes := []string{"no beads", "beads file", "empty beads", "metadata", "config", "dolt directory", "embedded directory", "dolt file", "foo.db", "vc.db", "backup db", "hidden db", "dangling db", "dangling config"}
	type anchorRow struct{ name, shell, goScope, out, err string }
	var rows []anchorRow
	var body strings.Builder
	for i, shape := range shapes {
		shellScope, goScope := filepath.Join(t.TempDir(), "scope"), filepath.Join(t.TempDir(), "scope")
		for _, scope := range []string{shellScope, goScope} {
			nativeInitAnchorFixture(t, scope, shape)
		}
		out, errPath := filepath.Join(t.TempDir(), "out"), filepath.Join(t.TempDir(), "err")
		rows = append(rows, anchorRow{shape, shellScope, goScope, out, errPath})
		fmt.Fprintf(&body, "( if anchor_fresh_beads_dir %s; then echo anchored; else echo existing; fi ) >%s 2>%s; echo r%d=$?\n", shellSingleQuote(shellScope), shellSingleQuote(out), shellSingleQuote(errPath), i)
	}
	lines := nativeInitOracle(t, nativeInitHarness(t, []string{"die", "ensure_beads_dir_permissions", "anchor_fresh_beads_dir", "release_fresh_beads_dir_anchor"}, body.String()), len(rows))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, status, _ := strings.Cut(lines[i], "=")
			wantAnchored := nativeInitRead(t, row.out) == "anchored\n"
			wantErr := nativeInitRead(t, row.err)
			// The final stderr line is the script's die diagnostic. mkdir
			// may also report an OS-specific error before die runs.
			diagnostic := strings.TrimSuffix(wantErr, "\n")
			if at := strings.LastIndex(diagnostic, "\n"); at >= 0 {
				diagnostic = diagnostic[at+1:]
			}
			anchored, err := nativeBdAnchorFreshDir(row.goScope)
			if (err != nil) != (status != "0") {
				t.Errorf("anchor error=%v; script status=%s, stderr=%q", err, status, wantErr)
			}
			if err != nil && nativeInitNormalize(err.Error(), row.goScope) != nativeInitNormalize(diagnostic, row.shell) {
				t.Errorf("anchor error=%q; script=%q", err.Error(), wantErr)
			}
			if anchored != wantAnchored {
				t.Errorf("anchored=%v; script=%v", anchored, wantAnchored)
			}
			for _, relative := range []string{".beads", ".beads/config.yaml"} {
				nativeInitComparePath(t, filepath.Join(row.goScope, relative), filepath.Join(row.shell, relative))
			}
		})
	}
	// The release function's table runs in one shell. Caller-only controls
	// additionally pin the failed-init/ownership/cancellation gate in Go.
	type releaseRow struct {
		name, text                                 string
		metadata, owned, failed, canceled, symlink bool
	}
	releases := []releaseRow{
		{name: "empty anchor", owned: true, failed: true},
		{name: "empty symlink anchor", owned: true, failed: true, symlink: true},
		{name: "nonempty anchor", text: "another writer", owned: true, failed: true},
		{name: "metadata appeared", metadata: true, owned: true, failed: true},
		{name: "not our anchor", failed: true},
		{name: "init succeeded", owned: true},
		{name: "canceled operation", owned: true, failed: true, canceled: true},
	}
	var releaseBody strings.Builder
	var pairs [][2]string
	for i, row := range releases {
		pair := [2]string{filepath.Join(t.TempDir(), "scope"), filepath.Join(t.TempDir(), "scope")}
		for _, scope := range pair {
			mustMkdirAll(t, filepath.Join(scope, ".beads"))
			if row.symlink {
				target := filepath.Join(scope, "anchor-target")
				nativeInitWrite(t, target, row.text)
				if err := os.Symlink(target, filepath.Join(scope, ".beads/config.yaml")); err != nil {
					t.Fatal(err)
				}
			} else {
				nativeInitWrite(t, filepath.Join(scope, ".beads/config.yaml"), row.text)
			}
			if row.metadata {
				nativeInitWrite(t, filepath.Join(scope, ".beads/metadata.json"), "{}")
			}
		}
		pairs = append(pairs, pair)
		if row.owned && row.failed && !row.canceled {
			fmt.Fprintf(&releaseBody, "release_fresh_beads_dir_anchor %s\n", shellSingleQuote(pair[0]))
		}
		fmt.Fprintf(&releaseBody, "echo r%d=done\n", i)
	}
	nativeInitOracle(t, nativeInitHarness(t, []string{"release_fresh_beads_dir_anchor"}, releaseBody.String()), len(releases))
	for i, row := range releases {
		t.Run("release/"+row.name, func(t *testing.T) {
			nativeBdReleaseFreshDirAnchor(pairs[i][1], row.owned, row.failed, row.canceled)
			nativeInitComparePath(t, filepath.Join(pairs[i][1], ".beads/config.yaml"), filepath.Join(pairs[i][0], ".beads/config.yaml"))
			if row.symlink {
				_, gotErr := os.Lstat(filepath.Join(pairs[i][1], ".beads/config.yaml"))
				_, wantErr := os.Lstat(filepath.Join(pairs[i][0], ".beads/config.yaml"))
				if os.IsNotExist(gotErr) != os.IsNotExist(wantErr) {
					t.Errorf("released symlink: Go stat=%v; script stat=%v", gotErr, wantErr)
				}
				nativeInitComparePath(t, filepath.Join(pairs[i][1], "anchor-target"), filepath.Join(pairs[i][0], "anchor-target"))
			}
		})
	}
}

func TestNativeBdProjectIdentityFollowsTheScript(t *testing.T) {
	for _, row := range []struct {
		name, transport, target, socket, user, metadata string
		noGC                                            bool
	}{
		{name: "direct local default user", transport: "direct", target: "local", metadata: "db"},
		{name: "direct external TCP", transport: "direct", target: "external", user: "operator", metadata: "db"},
		{name: "direct external socket", transport: "direct", target: "external", socket: "/tmp/direct.sock", metadata: "db"},
		{name: "proxied local pinned", transport: "proxied", target: "local", metadata: "db"},
		{name: "proxied external pinned", transport: "proxied", target: "external", metadata: "db"},
		{name: "GC_BIN empty", transport: "direct", target: "local", metadata: "db", noGC: true},
		{name: "metadata absent", transport: "direct", target: "local"},
		{name: "dolt database empty", transport: "direct", target: "local", metadata: "empty"},
	} {
		t.Run(row.name, func(t *testing.T) {
			scope, city, capture := t.TempDir(), t.TempDir(), t.TempDir()
			bdSource := "#!/bin/sh\nset -eu\nscope=''\nfor arg in \"$@\"; do scope=\"$arg\"; done\n"
			// The init child's view of the keys nativeBdInitRunEnv decides.
			initKeys := []string{"BEADS_DOLT_SHARED_SERVER", "BD_DOLT_SHARED_SERVER", "GC_BEADS_PROVIDER_INIT"}
			for i, key := range initKeys {
				bdSource += "printf '%s' \"${" + key + "-<unset>}\" > " + shellSingleQuote(filepath.Join(capture, "init-"+strconv.Itoa(i))) + "\n"
			}
			if row.metadata != "" {
				meta := `{"dolt_database":"fixture_db"}`
				if row.metadata == "empty" {
					meta = `{"dolt_database":""}`
				}
				bdSource += "printf '%s' " + shellSingleQuote(meta) + " > \"$scope/.beads/metadata.json\"\n"
			}
			bd := writeNamedTestScript(t, "bd", bdSource)
			argvPath := filepath.Join(capture, "argv")
			gcSource := "#!/bin/sh\nset -eu\nprintf '%s\\000' \"$@\" > " + shellSingleQuote(argvPath) + "\n"
			keys := []string{"GC_CITY_PATH", "GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "BEADS_DOLT_SERVER_SOCKET", "BEADS_DIR", "BEADS_DOLT_SHARED_SERVER", "BD_DOLT_SHARED_SERVER", "GC_BEADS_PROVIDER_INIT", "FAKE_IDENTITY_PASSTHROUGH"}
			for i, key := range keys {
				gcSource += "printf '%s' \"${" + key + "-<unset>}\" > " + shellSingleQuote(filepath.Join(capture, strconv.Itoa(i))) + "\n"
			}
			gcBin := writeNamedTestScript(t, "gc", gcSource)
			if row.noGC {
				gcBin = ""
			}
			values := map[string]string{"GC_BEADS_TRANSPORT": row.transport, "GC_BEADS_TARGET": row.target, "GC_BEADS_PROXIED_IDLE_TIMEOUT": "45s", "GC_DOLT_HOST": "::1", "GC_DOLT_PORT": "3310", "GC_DOLT_USER": row.user, "BEADS_DOLT_SERVER_SOCKET": row.socket, "GC_BEADS_PROXY_EXTERNAL_HOST": "upstream.example", "GC_BEADS_PROXY_EXTERNAL_PORT": "3311", "GC_BIN": gcBin, "BEADS_DIR": filepath.Join(city, "original-beads"), "BEADS_DOLT_SHARED_SERVER": "1", "BD_DOLT_SHARED_SERVER": "true", "FAKE_IDENTITY_PASSTHROUGH": "retain-me"}
			env := nativeInitEnvironment(t, city, scope, bd, values)
			out, err := runProviderOwnedScriptOp(t, env, "init", scope, "fe", "fixture_db")
			if err != nil {
				t.Fatalf("script identity init: %v\n%s", err, out)
			}
			initEnv := nativeInitEnvMap(nativeBdInitRunEnv(env))
			for i, key := range initKeys {
				want := nativeInitRead(t, filepath.Join(capture, "init-"+strconv.Itoa(i)))
				got, exists := initEnv[key]
				if !exists {
					got = "<unset>"
				}
				if got != want {
					t.Errorf("init environment %s=%q; script=%q", key, got, want)
				}
			}
			database := ""
			if row.metadata == "db" {
				database = "fixture_db"
			}
			gotBin, gotArgs, gotEnv := nativeBdProjectIdentityPlan(scope, database, env)
			wantSkip := row.noGC || database == ""
			if wantSkip {
				if _, statErr := os.Stat(argvPath); !os.IsNotExist(statErr) {
					t.Fatalf("REOPEN: identity ran on a skip row (stat=%v)", statErr)
				}
				if gotBin != "" || len(gotArgs) != 0 {
					t.Errorf("identity skip produced binary %q args=%q", gotBin, gotArgs)
				}
				return
			}
			if gotBin != gcBin {
				t.Errorf("identity binary=%q; script=%q", gotBin, gcBin)
			}
			if want := nativeInitReadArgv(t, argvPath); !slices.Equal(gotArgs, want) {
				t.Errorf("identity argv=%q; script=%q", gotArgs, want)
			}
			gotMap := nativeInitEnvMap(gotEnv)
			if len(gotMap) != len(nativeInitEnvMap(env)) {
				t.Errorf("identity environment has %d keys; op environment has %d", len(gotMap), len(nativeInitEnvMap(env)))
			}
			for i, key := range keys {
				want := nativeInitRead(t, filepath.Join(capture, strconv.Itoa(i)))
				got, exists := gotMap[key]
				if !exists {
					got = "<unset>"
				}
				if got != want {
					t.Errorf("identity environment %s=%q; script=%q", key, got, want)
				}
			}
			// Every fixture environment key is synthetic except PATH. Assert all
			// remaining keys are carried through too, without dumping ambient env.
			for key, value := range nativeInitEnvMap(env) {
				if key == "BEADS_DOLT_SHARED_SERVER" || key == "BD_DOLT_SHARED_SERVER" {
					continue
				}
				if gotMap[key] != value {
					t.Errorf("identity environment did not preserve %s", key)
				}
			}
		})
	}
}

func TestNativeBdInitRunEnvPinsProxiedInit(t *testing.T) {
	for _, row := range []struct {
		name, transport, target  string
		wantShared, wantBDShared string
	}{
		{name: "proxied local", transport: "proxied", target: "local", wantShared: "0", wantBDShared: "false"},
		{name: "proxied external", transport: "proxied", target: "external", wantShared: "0", wantBDShared: "false"},
		{name: "direct local", transport: "direct", target: "local", wantShared: "1", wantBDShared: "true"},
	} {
		t.Run(row.name, func(t *testing.T) {
			env := []string{
				"GC_BEADS_TRANSPORT=" + row.transport,
				"GC_BEADS_TARGET=" + row.target,
				"BEADS_DOLT_SHARED_SERVER=1",
				"BD_DOLT_SHARED_SERVER=true",
				"FAKE_PASSTHROUGH=retain-me",
				"PATH=/usr/bin",
			}
			input := slices.Clone(env)
			got := nativeInitEnvMap(nativeBdInitRunEnv(env))
			if !slices.Equal(env, input) {
				t.Errorf("input mutated: %q; was %q", env, input)
			}
			want := map[string]string{
				"GC_BEADS_TRANSPORT":       row.transport,
				"GC_BEADS_TARGET":          row.target,
				"BEADS_DOLT_SHARED_SERVER": row.wantShared,
				"BD_DOLT_SHARED_SERVER":    row.wantBDShared,
				"GC_BEADS_PROVIDER_INIT":   "1",
				"FAKE_PASSTHROUGH":         "retain-me",
				"PATH":                     "/usr/bin",
			}
			if len(got) != len(want) {
				t.Errorf("init environment=%v; want=%v", got, want)
			}
			for key, value := range want {
				if got[key] != value {
					t.Errorf("init environment %s=%q; want=%q", key, got[key], value)
				}
			}
		})
	}
}

func TestNativeBdGCBinGuardFollowsTheScript(t *testing.T) {
	root := t.TempDir()
	executable := writeNamedTestScript(t, "gc", "#!/bin/sh\nexit 0\n")
	nonExecutable := filepath.Join(root, "nonexec")
	nativeInitWrite(t, nonExecutable, "file")
	type row struct {
		name, op, bin, out, err string
		executable              bool
	}
	var rows []row
	var body strings.Builder
	for _, file := range []struct {
		name, path string
		executable bool
	}{{"empty", "", false}, {"executable", executable, true}, {"missing", filepath.Join(root, "missing"), false}, {"directory", root, false}, {"non executable", nonExecutable, false}} {
		for _, op := range []string{"init", "recover", "health", "stop", "shutdown"} {
			i := len(rows)
			out, errPath := filepath.Join(t.TempDir(), "out"), filepath.Join(t.TempDir(), "err")
			rows = append(rows, row{file.name + "/" + op, op, file.path, out, errPath, file.executable})
			fmt.Fprintf(&body, "( export GC_BIN=%s; require_executable_gc_bin %s; printf '%%s' \"$GC_BIN\" ) >%s 2>%s; echo r%d=$?\n", shellSingleQuote(file.path), shellSingleQuote(op), shellSingleQuote(out), shellSingleQuote(errPath), i)
		}
	}
	lines := nativeInitOracle(t, nativeInitHarness(t, []string{"die", "require_executable_gc_bin"}, body.String()), len(rows))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, status, _ := strings.Cut(lines[i], "=")
			calls := 0
			bin, warning, err := nativeBdGCBinGuard(row.bin, row.op, func(path string) bool {
				calls++
				if path != row.bin {
					t.Errorf("predicate path=%q; want=%q", path, row.bin)
				}
				return row.executable
			})
			if row.bin == "" && calls != 0 {
				t.Error("empty GC_BIN called executable predicate")
			}
			if (err != nil) != (status != "0") {
				t.Errorf("guard error=%v; script status=%s", err, status)
			}
			gotErr := warning
			if err != nil {
				gotErr = err.Error() + "\n"
			}
			if want := nativeInitRead(t, row.err); gotErr != want {
				t.Errorf("guard stderr=%q; script=%q", gotErr, want)
			}
			if err == nil {
				if want := nativeInitRead(t, row.out); bin != want {
					t.Errorf("GC_BIN after guard=%q; script=%q", bin, want)
				}
			}
		})
	}
	// Reuse the shell's accepted/refused answers while driving the opposite
	// Unix mode through the injected Windows executable predicate.
	for _, tc := range []struct {
		name, path, oracle string
		executable         bool
	}{
		{"predicate refuses executable Unix file", executable, "non executable/init", false},
		{"predicate accepts nonexecutable Unix file", nonExecutable, "executable/init", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var oracle row
			for _, candidate := range rows {
				if candidate.name == tc.oracle {
					oracle = candidate
				}
			}
			if oracle.name == "" {
				t.Fatal("missing shell oracle row")
			}
			bin, warning, err := nativeBdGCBinGuard(tc.path, "init", func(path string) bool {
				if path != tc.path {
					t.Errorf("predicate path=%q; want=%q", path, tc.path)
				}
				return tc.executable
			})
			if (err == nil) != tc.executable {
				t.Errorf("predicate=%v; guard error=%v", tc.executable, err)
			}
			gotErr := warning
			if err != nil {
				gotErr = err.Error() + "\n"
			}
			wantErr := strings.ReplaceAll(nativeInitRead(t, oracle.err), oracle.bin, tc.path)
			if gotErr != wantErr {
				t.Errorf("predicate-driven stderr=%q; script=%q", gotErr, wantErr)
			}
			if err == nil && bin != tc.path {
				t.Errorf("accepted GC_BIN=%q; want=%q", bin, tc.path)
			}
		})
	}
}

func nativeInitEnvironment(t *testing.T, city, scope, bd string, values map[string]string) []string {
	t.Helper()
	base := map[string]string{"PATH": os.Getenv("PATH"), "HOME": t.TempDir(), "GC_CITY_PATH": city, "BEADS_DIR": filepath.Join(scope, ".beads"), "GC_BEADS_PROVIDER_OWNED": "1", "GC_BIN": "", "BD_BIN": bd}
	for key, value := range values {
		base[key] = value
	}
	var env []string
	for key, value := range base {
		env = append(env, key+"="+value)
	}
	slices.Sort(env)
	return env
}

func nativeInitEnvMap(env []string) map[string]string {
	values := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	return values
}

func nativeInitAnchorFixture(t *testing.T, scope, shape string) {
	t.Helper()
	mustMkdirAll(t, scope)
	beads := filepath.Join(scope, ".beads")
	if shape == "no beads" {
		return
	}
	if shape == "beads file" {
		nativeInitWrite(t, beads, "obstruction")
		return
	}
	mustMkdirAll(t, beads)
	if err := os.Chmod(beads, 0o755); err != nil {
		t.Fatal(err)
	}
	switch shape {
	case "metadata":
		nativeInitWrite(t, filepath.Join(beads, "metadata.json"), "{}")
	case "config":
		nativeInitWrite(t, filepath.Join(beads, "config.yaml"), "existing")
	case "dolt directory":
		mustMkdirAll(t, filepath.Join(beads, "dolt"))
	case "embedded directory":
		mustMkdirAll(t, filepath.Join(beads, "embeddeddolt"))
	case "dolt file":
		nativeInitWrite(t, filepath.Join(beads, "dolt"), "file")
	case "foo.db":
		nativeInitWrite(t, filepath.Join(beads, "foo.db"), "database")
	case "vc.db":
		nativeInitWrite(t, filepath.Join(beads, "vc.db"), "ignored")
	case "backup db":
		nativeInitWrite(t, filepath.Join(beads, "x.backup1.db"), "ignored")
	case "hidden db":
		nativeInitWrite(t, filepath.Join(beads, ".x.db"), "ignored")
	case "dangling db", "dangling config":
		name := "foo.db"
		if shape == "dangling config" {
			name = "config.yaml"
		}
		if err := os.Symlink(filepath.Join(scope, "absent"), filepath.Join(beads, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func nativeInitComparePath(t *testing.T, gotPath, wantPath string) {
	t.Helper()
	got, gotErr := os.Stat(gotPath)
	want, wantErr := os.Stat(wantPath)
	if (gotErr != nil) != (wantErr != nil) {
		t.Errorf("path %s: stat=%v; script stat=%v", gotPath, gotErr, wantErr)
		return
	}
	if gotErr != nil {
		return
	}
	if got.Mode() != want.Mode() {
		t.Errorf("path %s: mode=%v; script=%v", gotPath, got.Mode(), want.Mode())
	}
	if got.Mode().IsRegular() {
		if gotData, wantData := nativeInitRead(t, gotPath), nativeInitRead(t, wantPath); gotData != wantData {
			t.Errorf("path %s: data=%q; script=%q", gotPath, gotData, wantData)
		}
	}
}

func nativeInitNormalize(text, scope string) string {
	return strings.ReplaceAll(text, scope, "<scope>")
}

func nativeInitReadArgv(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	chunks := bytes.Split(bytes.TrimSuffix(data, []byte{0}), []byte{0})
	args := make([]string, len(chunks))
	for i, chunk := range chunks {
		args[i] = string(chunk)
	}
	return args
}

func nativeInitWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func nativeInitRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func nativeInitOracle(t *testing.T, path string, count int) []string {
	t.Helper()
	out := string(runShHarness(t, path, "native init oracle", os.Environ()))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != count {
		t.Fatalf("oracle rows=%d; want=%d\n%s", len(lines), count, out)
	}
	return lines
}

func nativeInitHarness(t *testing.T, parts []string, body string) string {
	t.Helper()
	script := nativeInitRead(t, filepath.Join(repoRootForLint(t), "examples/bd/assets/scripts/gc-beads-bd.sh"))
	var source strings.Builder
	source.WriteString("#!/bin/sh\nset -u\n")
	for _, part := range parts {
		source.WriteString(extractShellFunction(t, script, part))
		source.WriteByte('\n')
	}
	source.WriteString(body)
	path := filepath.Join(t.TempDir(), "init.sh")
	nativeInitWrite(t, path, source.String())
	return path
}
