package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Linux-only because the oracles execute the POSIX provider script and reuse
// runProviderOwnedScriptOp, whose definition is Linux-only. The builder's Go
// decisions must be untagged, take plain values, and run here on Linux.
func TestNativeBdConfigValueFollowsTheScript(t *testing.T) {
	type fixture struct{ name, text, kind string }
	fixtures := []fixture{
		{name: "gc flat", text: "{key}: value\n"},
		{name: "nested only", text: "{section}:\n  {field}: nested\n"},
		{name: "flat wins", text: "{section}:\n  {field}: nested\n{key}: flat\n"},
		{name: "empty flat wins", text: "{key}: ''\n{section}:\n  {field}: nested\n"},
		{name: "first flat wins", text: "{key}: first\n{key}: second\n"},
		{name: "trailing comment", text: "{key}: value # tail\n"},
		{name: "only comment", text: "{key}: # tail\n"},
		{name: "double quotes", text: "{key}: \"value\"\n"},
		{name: "single quotes", text: "{key}: 'value'\n"},
		{name: "lone quote", text: "{key}: '\n"},
		{name: "mismatched quotes", text: "{key}: 'value\"\n"},
		{name: "flat CRLF", text: "{key}: value\r\n"},
		{name: "nested CRLF", text: "{section}:\r\n  {field}: nested\r\n"},
		{name: "empty nested then value", text: "{section}:\n  {field}: ''\n  {field}: nested\n"},
		{name: "first nonempty nested wins", text: "{section}:\n  {field}: first\n  {field}: second\n"},
		{name: "deeper key ignored", text: "{section}:\n  child:\n    {field}: wrong\n  {field}: nested\n"},
		{name: "shallower key ignored", text: "{section}:\n    other: value\n  {field}: wrong\n    {field}: nested\n"},
		{name: "commented opener", text: "{section}: # comment\n  {field}: nested\n"},
		{name: "valued opener", text: "{section}: {}\n  {field}: wrong\n"},
		{name: "blank and comment preserve section", text: "{section}:\n\n # ignored\n    # ignored too\n  {field}: nested\n"},
		{name: "different section", text: "elsewhere:\n  {field}: wrong\n"},
		{name: "indented flat ignored", text: "  {key}: wrong\n"},
		{name: "top level closes section", text: "{section}:\n  other: value\nelsewhere:\n  {field}: wrong\n"},
		{name: "hash without space retained", text: "{key}: value#suffix\n"},
		{name: "POSIX whitespace", text: "{section}:\n\t{field}:\v\fvalue\t # comment\n"},
		{name: "empty file"},
		{name: "missing file", kind: "missing"},
		{name: "directory", kind: "directory"},
		{name: "symlink to file", text: "{key}: linked\n", kind: "link"},
		{name: "dangling symlink", kind: "dangling"},
	}
	for _, name := range []string{"bd-1.3.0-set-over-gc-canonical.yaml", "bd-1.3.1-set-over-gc-canonical.yaml", "bd-1.3.0-set-over-init-template.yaml", "bd-1.3.1-set-over-init-template.yaml"} {
		fixtures = append(fixtures, fixture{name: name, text: bdConfigFixture(t, name)})
	}
	type row struct{ name, path, key string }
	var rows []row
	var body strings.Builder
	for i, fixture := range fixtures {
		for j, key := range []string{"gc.endpoint_origin", "dolt.auto-start", "dolt.host", "dolt.port", "dolt.socket", "dolt.mode"} {
			section, field, _ := strings.Cut(key, ".")
			text := strings.NewReplacer("{key}", key, "{section}", section, "{field}", field).Replace(fixture.text)
			path := filepath.Join(t.TempDir(), "config.yaml")
			switch fixture.kind {
			case "missing":
			case "directory":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "link", "dangling":
				target := path + ".target"
				if fixture.kind == "link" {
					nativeConfigWrite(t, target, text)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			default:
				nativeConfigWrite(t, path, text)
			}
			name := fmt.Sprintf("r%d_%d", i, j)
			rows = append(rows, row{fixture.name + "/" + key, path, key})
			fmt.Fprintf(&body, "printf '%%s=%%s\\n' %s \"$(beads_config_value %s %s)\"\n", name, shellSingleQuote(path), shellSingleQuote(key))
		}
	}
	lines := nativeConfigOracleLines(t, gcBeadsBdConfigHarness(t, body.String()), len(rows))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, want, _ := strings.Cut(lines[i], "=")
			if got := beadsConfigValue(row.path, row.key); got != want {
				t.Errorf("beadsConfigValue(%q, %q) = %q; script = %q", row.path, row.key, got, want)
			}
		})
	}
}

func TestNativeBdScopeClassificationFollowsTheScript(t *testing.T) {
	type row struct {
		name, config, mode, target, binding          string
		ambient, nonDolt, missing, external          bool
		checkProxy, wantProxy, checkLocal, wantLocal bool
	}
	rows := []row{
		{name: "non Dolt backend", nonDolt: true, mode: "proxied-server", ambient: true, checkProxy: true},
		{name: "metadata proxied", mode: "proxied-server", checkProxy: true, wantProxy: true},
		{name: "metadata server", mode: "server", ambient: true, checkProxy: true},
		{name: "metadata unknown", mode: "unknown", ambient: true, checkProxy: true},
		{name: "metadata wins", mode: "proxied-server", config: "dolt.mode: server\n", checkProxy: true, wantProxy: true},
		{name: "target local no config", target: "local", missing: true, checkLocal: true, wantLocal: true},
		{name: "target external no config", target: "external", missing: true, checkLocal: true},
		{name: "no config", missing: true, checkLocal: true},
		{name: "proxied local", mode: "proxied-server", checkLocal: true, wantLocal: true},
		{name: "proxied external key", mode: "proxied-server", external: true, checkLocal: true},
		{name: "metadata host binding", binding: "dolt_server_host", checkLocal: true},
		{name: "metadata socket binding", binding: "dolt_server_socket", checkLocal: true},
		{name: "nested direct-external reads as not local", config: "dolt:\n  host: db.example\n  port: 3310\n", checkLocal: true},
	}
	for _, config := range []struct {
		name, text string
		empty      bool
	}{
		{"flat", "dolt.mode: server\n", false},
		{"nested", "dolt:\n  mode: server\n", false},
		{"quoted", "dolt.mode: 'server'\n", false},
		{"commented", "dolt.mode: server # comment\n", false},
		{"quoted space", "dolt.mode: '   '\n", true},
		{"config proxied is drift", "dolt.mode: proxied-server\n", false},
		{"no markers", "", true},
	} {
		for _, ambient := range []bool{false, true} {
			rows = append(rows, row{name: fmt.Sprintf("proxy %s ambient=%v", config.name, ambient), config: config.text, ambient: ambient, checkProxy: true, wantProxy: config.empty && ambient})
		}
	}
	for _, config := range []struct {
		name, text string
		local      bool
	}{
		{"managed flat", "gc.endpoint_origin: managed_city\ndolt.host: external\n", true},
		{"managed quoted", "gc.endpoint_origin: 'managed_city'\ndolt.host: external\n", true},
		{"managed commented", "gc.endpoint_origin: managed_city # comment\ndolt.host: external\n", true},
		{"managed CRLF", "gc.endpoint_origin: managed_city\r\ndolt.host: external\r\n", true},
		{"managed indented ignored", "  gc.endpoint_origin: managed_city\ndolt.host: external\n", false},
		{"managed elsewhere ignored", "elsewhere:\n  gc.endpoint_origin: managed_city\ndolt.host: external\n", false},
		{"canonical flat true", "gc.endpoint_origin: city_canonical\ndolt.auto-start: true\n", true},
		{"canonical nested true", "gc.endpoint_origin: city_canonical\ndolt:\n  auto-start: true\n", true},
		{"canonical quoted true", "gc.endpoint_origin: 'city_canonical'\ndolt.auto-start: 'true'\n", true},
		{"canonical false", "gc.endpoint_origin: city_canonical\ndolt.auto-start: false\n", false},
		{"canonical absent", "gc.endpoint_origin: city_canonical\n", false},
		{"canonical case sensitive", "gc.endpoint_origin: city_canonical\ndolt.auto-start: True\n", false},
		{"explicit", "gc.endpoint_origin: explicit\n", false},
	} {
		rows = append(rows, row{name: config.name, config: config.text, checkLocal: true, wantLocal: config.local})
	}
	for _, field := range []string{"host", "port", "socket"} {
		for _, style := range []struct {
			name, text string
			local      bool
		}{
			{"flat", "dolt.{field}: endpoint\n", false},
			{"nested", "dolt:\n  {field}: endpoint\n", false},
			{"quoted", "dolt.{field}: 'endpoint'\n", false},
			{"empty", "dolt.{field}: ''\n", true},
			{"commented out", "# dolt.{field}: endpoint\n", true},
		} {
			rows = append(rows, row{name: field + " " + style.name, config: strings.ReplaceAll(style.text, "{field}", field), checkLocal: true, wantLocal: style.local})
		}
	}
	var body strings.Builder
	var paths []string
	for i, row := range rows {
		backend := "dolt"
		if row.nonDolt {
			backend = "doltlite"
		}
		metadata := fmt.Sprintf(`{"backend":%q`, backend)
		if row.mode != "" {
			metadata += fmt.Sprintf(`,"dolt_mode":%q`, row.mode)
		}
		if row.binding != "" {
			metadata += fmt.Sprintf(`,%q:"db.example"`, row.binding)
		}
		scope := writeBdConfigScope(t, t.TempDir(), "scope", row.config, metadata+"}")
		config := filepath.Join(scope, ".beads", "config.yaml")
		if row.missing {
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
		}
		if row.external {
			nativeConfigWrite(t, filepath.Join(scope, ".beads", "proxied_server_client_info.json"), `{"external": false}`)
		}
		paths = append(paths, config)
		ambient := ""
		if row.ambient {
			ambient = "1"
		}
		fmt.Fprintf(&body, "( export GC_BEADS_TARGET=%s BEADS_DOLT_PROXIED_SERVER=%s; if scope_is_proxied %s; then echo r%d.proxy=true; else echo r%d.proxy=false; fi; if provider_owned_scope_is_local %s; then echo r%d.local=true; else echo r%d.local=false; fi )\n", shellSingleQuote(row.target), shellSingleQuote(ambient), shellSingleQuote(scope), i, i, shellSingleQuote(scope), i, i)
	}
	lines := nativeConfigOracleLines(t, gcBeadsBdConfigHarness(t, body.String()), 2*len(rows))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			wantProxy := strings.HasSuffix(lines[2*i], "=true")
			wantLocal := strings.HasSuffix(lines[2*i+1], "=true")
			if row.checkProxy && wantProxy != row.wantProxy {
				t.Fatalf("REOPEN: script proxy=%v, contract=%v", wantProxy, row.wantProxy)
			}
			if row.checkLocal && wantLocal != row.wantLocal {
				t.Fatalf("REOPEN: script local=%v, contract=%v", wantLocal, row.wantLocal)
			}
			gotProxy := nativeBdScopeIsProxied(!row.nonDolt, row.mode, paths[i], row.ambient)
			if gotProxy != wantProxy {
				t.Errorf("Go proxied=%v; script=%v", gotProxy, wantProxy)
			}
			// Feed the script's proxy result to isolate local classification's
			// own decisions from a preceding proxy-classification regression.
			if got := nativeBdScopeIsLocal(row.target, paths[i], wantProxy, row.external, row.binding != ""); got != wantLocal {
				t.Errorf("Go local=%v; script=%v", got, wantLocal)
			}
		})
	}
}

func TestNativeBdSharedServerPinFollowsTheScript(t *testing.T) {
	type row struct {
		name, config, transport                    string
		init, metadataProxy, ambient, missing, pin bool
	}
	rows := []row{
		{name: "init proxied without config", transport: "proxied", init: true, missing: true, pin: true},
		{name: "nested", config: "dolt:\n  shared-server: false\n", pin: true},
		{name: "flat", config: "dolt.shared-server: false\n", pin: true},
		{name: "comment", config: "dolt:\n  shared-server: false # pin\n", pin: true},
		{name: "CRLF", config: "dolt:\r\n  shared-server: false\r\n", pin: true},
		{name: "no space", config: "dolt.shared-server:false\n", pin: true},
		{name: "deeper mapping", config: "dolt:\n  child:\n    shared-server: false\n", pin: true},
		{name: "true", config: "dolt:\n  shared-server: true\n"},
		{name: "no pin", config: "issue-prefix: ex\n"},
		{name: "no config", missing: true},
		{name: "quoted false is not pin", config: "dolt:\n  shared-server: \"false\"\n"},
		{name: "other section", config: "dolt:\nother:\n  shared-server: false\n"},
		{name: "direct pin stays inherited", transport: "direct", config: "dolt.shared-server: false\n"},
		{name: "direct init stays inherited", transport: "direct", init: true, config: "dolt.shared-server: false\n"},
		{name: "direct transport persisted proxy", transport: "direct", metadataProxy: true, config: "dolt.shared-server: false\n", pin: true},
		{name: "direct ambient proxy ignored", transport: "direct", ambient: true, config: "dolt.shared-server: false\n"},
	}
	// The pin parser intentionally differs from beadsConfigValue: any depth
	// counts, quotes do not, and a comment line does not close the section.
	pinHarness := nativeConfigPinHarness(t)
	var pinBody strings.Builder
	var scopes []string
	for i := range rows {
		row := &rows[i]
		if row.transport == "" {
			row.transport = "proxied"
		}
		metadata := `{"backend":"dolt"}`
		if row.metadataProxy {
			metadata = `{"backend":"dolt","dolt_mode":"proxied-server"}`
		}
		scope := writeBdConfigScope(t, t.TempDir(), "scope", row.config, metadata)
		if row.missing {
			if err := os.Remove(filepath.Join(scope, ".beads", "config.yaml")); err != nil {
				t.Fatal(err)
			}
		}
		scopes = append(scopes, scope)
		fmt.Fprintf(&pinBody, "if scope_pins_shared_server_off %s; then echo r%d=true; else echo r%d=false; fi\n", shellSingleQuote(scope), i, i)
	}
	nativeConfigWrite(t, pinHarness, nativeConfigRead(t, pinHarness)+pinBody.String())
	pinLines := nativeConfigOracleLines(t, pinHarness, len(rows))
	for i, row := range rows {
		for _, inherited := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/inherited=%v", row.name, inherited), func(t *testing.T) {
				scope := scopes[i]
				wantConfigPin := strings.HasSuffix(pinLines[i], "=true")
				if got := scopePinsSharedServerOff(filepath.Join(scope, ".beads", "config.yaml")); got != wantConfigPin {
					t.Errorf("config pin=%v; script=%v", got, wantConfigPin)
				}
				binDir := t.TempDir()
				bin, logPath := writeEnvRecordingBd(t, binDir)
				env := providerOwnedScriptEnv(scope, scope, bin)
				for _, key := range []string{"GC_BIN", "GC_BEADS_PROVIDER_INIT", "BEADS_DOLT_SHARED_SERVER", "BD_DOLT_SHARED_SERVER", "GC_BEADS_TRANSPORT", "BEADS_DOLT_PROXIED_SERVER"} {
					env = removeEnvKey(env, key)
				}
				env = append(env, "GC_BIN=", "GC_BEADS_TRANSPORT="+row.transport)
				if row.init {
					env = append(env, "GC_BEADS_PROVIDER_INIT=1")
				}
				if row.ambient {
					env = append(env, "BEADS_DOLT_PROXIED_SERVER=1")
				}
				if inherited {
					env = append(env, "BEADS_DOLT_SHARED_SERVER=1")
				}
				out, err := runProviderOwnedScriptOp(t, env, "health")
				if err != nil {
					t.Fatalf("script health: %v\n%s", err, out)
				}
				calls := bdCalls(t, logPath)
				if len(calls) != 1 {
					t.Fatalf("script bd calls=%q; want one ping; output=%s", calls, out)
				}
				want := "BEADS_DOLT_SHARED_SERVER=unset BD_DOLT_SHARED_SERVER=unset args=ping"
				if inherited {
					want = "BEADS_DOLT_SHARED_SERVER=1 BD_DOLT_SHARED_SERVER=unset args=ping"
				}
				if row.pin {
					want = "BEADS_DOLT_SHARED_SERVER=0 BD_DOLT_SHARED_SERVER=false args=ping"
				}
				if calls[0] != want {
					t.Fatalf("REOPEN: script child env=%q; contract=%q", calls[0], want)
				}
				// run-bd scrubs the ambient selector before its scope check.
				// Only persisted metadata is proxied for these fixtures.
				gotPin := nativeBdRunPinsSharedServerOff(filepath.Join(scope, ".beads", "config.yaml"), row.transport, row.init, row.metadataProxy)
				actual := map[string]string{"BEADS_DOLT_SHARED_SERVER": "unset", "BD_DOLT_SHARED_SERVER": "unset"}
				if inherited {
					actual["BEADS_DOLT_SHARED_SERVER"] = "1"
				}
				if gotPin {
					pin := pinProxiedSharedServerOff()
					if len(pin) != 2 {
						t.Errorf("shared pin has %d variables; want exactly the two script exports", len(pin))
					}
					for _, pair := range pin {
						actual[pair[0]] = pair[1]
					}
				}
				got := fmt.Sprintf("BEADS_DOLT_SHARED_SERVER=%s BD_DOLT_SHARED_SERVER=%s args=ping", actual["BEADS_DOLT_SHARED_SERVER"], actual["BD_DOLT_SHARED_SERVER"])
				if got != calls[0] {
					t.Errorf("Go child env=%q; script=%q (pin decision=%v)", got, calls[0], gotPin)
				}
			})
		}
	}
}

func nativeConfigWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func nativeConfigRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func nativeConfigOracleLines(t *testing.T, harness string, count int) []string {
	t.Helper()
	out := string(runShHarness(t, harness, "native config oracle", os.Environ()))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != count {
		t.Fatalf("oracle rows=%d; want=%d\n%s", len(lines), count, out)
	}
	return lines
}

func nativeConfigPinHarness(t *testing.T) string {
	t.Helper()
	script := nativeConfigRead(t, filepath.Join(repoRootForLint(t), "examples", "bd", "assets", "scripts", "gc-beads-bd.sh"))
	path := filepath.Join(t.TempDir(), "pin.sh")
	nativeConfigWrite(t, path, "#!/bin/sh\nset -u\n"+extractShellFunction(t, script, "scope_pins_shared_server_off")+"\n")
	return path
}

// run_provider_owned_bd hands bd a durable store, so it drops an ambient
// BEADS_EPHEMERAL_ROOT=1 on a proxied provider init (bd refuses the marker
// beside a never-idle timeout) and on no other run. The Windows twin applies
// nativeBdRunDropsEphemeralRoot; the script is the oracle on every
// transport/init pair.
func TestNativeBdRunDropsEphemeralRootLikeTheScript(t *testing.T) {
	for _, row := range []struct {
		transport string
		init      bool
	}{
		{"proxied", true}, {"proxied", false}, {"direct", true}, {"direct", false},
	} {
		t.Run(fmt.Sprintf("%s/init=%v", row.transport, row.init), func(t *testing.T) {
			scope := t.TempDir()
			bin, logPath := writeMarkerRecordingBd(t, t.TempDir())
			env := providerOwnedScriptEnv(scope, scope, bin)
			for _, key := range []string{"GC_BIN", "GC_BEADS_PROVIDER_INIT", "GC_BEADS_TRANSPORT", "BEADS_DOLT_PROXIED_SERVER", "BEADS_EPHEMERAL_ROOT"} {
				env = removeEnvKey(env, key)
			}
			env = append(env, "GC_BIN=", "GC_BEADS_TRANSPORT="+row.transport, "BEADS_EPHEMERAL_ROOT=1")
			if row.init {
				env = append(env, "GC_BEADS_PROVIDER_INIT=1")
			}
			out, err := runProviderOwnedScriptOp(t, env, "health")
			if err != nil {
				t.Fatalf("script health: %v\n%s", err, out)
			}
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("script ran no bd: %v\n%s", err, out)
			}
			marker, _, _ := strings.Cut(strings.SplitN(string(data), "\n", 2)[0], "\t")
			scriptDrops := marker != "1"
			if got := nativeBdRunDropsEphemeralRoot(row.transport, row.init); got != scriptDrops {
				t.Errorf("Go drops the marker=%v; script drops it=%v (bd saw %q)", got, scriptDrops, marker)
			}
		})
	}
}
