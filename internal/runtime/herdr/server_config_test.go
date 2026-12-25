//go:build !windows

package herdr

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// ownedConfigFixture uses the production Provider constructor and server
// launch path. Only the herdr executable and socket observation are doubles.
// No real server, agent, socket listener or user config is used.
type ownedConfigFixture struct {
	p                                   *Provider
	f                                   *fakeServer
	root, checked, candidate, argv, cwd string
	serverBody                          string
}

func newOwnedConfigFixture(t *testing.T) *ownedConfigFixture {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	t.Setenv("HERDR_CONFIG_PATH", "")
	p := New("owned", filepath.Join(root, "meta"), root, 0, 0)
	f := newFakeServer(t, p.c.socketPath())
	body, err := os.ReadFile(f.bin)
	if err != nil {
		t.Fatal(err)
	}
	x := &ownedConfigFixture{p: p, f: f, root: root, checked: filepath.Join(root, "checked"), candidate: filepath.Join(root, "candidate"), argv: filepath.Join(root, "argv"), cwd: filepath.Join(root, "cwd"), serverBody: string(body)}
	x.checkResult(t, "config: ok\n", 0)
	p.c.bin = f.bin
	p.c.dialUnix = f.dial(dialErr(syscall.ENOENT))
	p.c.unixListening = func(string) (bool, error) { return false, nil }
	return x
}

func (x *ownedConfigFixture) checkResult(t *testing.T, output string, status int) {
	t.Helper()
	q := shellquote.Quote
	prefix := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" config check "*)
    printf '%%s' "$HERDR_CONFIG_PATH" > %s
    cat "$HERDR_CONFIG_PATH" > %s
    printf '%%s' %s
    exit %d ;;
  *" server "*)
    printf '%%s\n' "$@" > %s
    pwd > %s
    %s
    exit 0 ;;
esac
shift 2
case "$1 $2" in
  'agent list') printf '%%s' '{"result":{"agents":[]}}' ;;
  'agent get') printf '%%s' '{"error":{"code":"agent_not_found","message":"no agent"}}' ;;
  *) exit 1 ;;
esac
`, q(x.checked), q(x.candidate), q(output), status, q(x.argv), q(x.cwd), x.serverBody)
	if err := os.WriteFile(x.f.bin, []byte(prefix), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (x *ownedConfigFixture) source(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(x.root, "user", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_CONFIG_PATH", path)
	return path
}

func (x *ownedConfigFixture) launch(t *testing.T) (string, []byte, map[string]any) {
	t.Helper()
	if err := x.p.ConfigureServer(); err != nil {
		t.Fatalf("ConfigureServer: %v", err)
	}
	env := x.f.serverEnviron(t)
	path := env["HERDR_CONFIG_PATH"]
	if path == "" || !filepath.IsAbs(path) || filepath.Dir(path) != x.p.metaDir || sanitize(filepath.Base(path)) == filepath.Base(path) {
		t.Fatalf("server config = %q; want an absolute reserved file directly in provider metadata %q", path, x.p.metaDir)
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("private config stat = %v, %v", fi, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := decodeOwnedConfig(t, raw)
	assertRestoreDisabled(t, cfg)
	return path, raw, cfg
}

func decodeOwnedConfig(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var cfg map[string]any
	if _, err := toml.Decode(strings.TrimPrefix(string(raw), "\ufeff"), &cfg); err != nil {
		t.Fatalf("config does not parse: %v\n%s", err, raw)
	}
	return cfg
}

func assertRestoreDisabled(t *testing.T, cfg map[string]any) {
	t.Helper()
	session, ok := cfg["session"].(map[string]any)
	if !ok || session["resume_agents_on_restore"] != false {
		t.Fatalf("session = %#v; want resume_agents_on_restore=false", cfg["session"])
	}
}

func captureOwnedConfigWarnings(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "warnings")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	oldStderr, oldLog := os.Stderr, log.Writer()
	os.Stderr = f
	log.SetOutput(f)
	t.Cleanup(func() { os.Stderr = oldStderr; log.SetOutput(oldLog); _ = f.Close() })
	return func() string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
}

func TestOwnedHerdrConfigT1LaunchEnvironment(t *testing.T) {
	x := newOwnedConfigFixture(t)
	t.Setenv("HERDR_PANE_ID", "inherited-pane")
	t.Setenv("HERDR_OTHER", "inherited-setting")
	source := x.source(t, "[session]\nresume_agents_on_restore = true\n")
	path, _, _ := x.launch(t)
	if path == source {
		t.Fatal("launched with the user config")
	}
	for k, v := range x.f.serverEnviron(t) {
		if strings.HasPrefix(k, "HERDR_") && k != "HERDR_CONFIG_PATH" {
			t.Errorf("server inherited %s=%q", k, v)
		}
	}
	args, err := os.ReadFile(x.argv)
	if err != nil || string(args) != "--session\nowned\nserver\n" {
		t.Fatalf("server argv = %q, %v", args, err)
	}
	cwd, err := os.ReadFile(x.cwd)
	if err != nil || strings.TrimSpace(string(cwd)) != x.root {
		t.Fatalf("server cwd = %q, %v", cwd, err)
	}
	checked, err := os.ReadFile(x.checked)
	if err != nil || string(checked) != path {
		t.Fatalf("checked path = %q, %v; want %q", checked, err, path)
	}
	candidate, err := os.ReadFile(x.candidate)
	if err != nil {
		t.Fatal(err)
	}
	assertRestoreDisabled(t, decodeOwnedConfig(t, candidate))
}

func TestOwnedHerdrConfigT2PreservesSettingsAndOwnership(t *testing.T) {
	x := newOwnedConfigFixture(t)
	content := "theme = 'solarized'\n[session]\nresume_agents_on_restore = true\nrestore = true\n[ui]\nmouse = false\n[custom]\nvalues = ['one', 'two']\n"
	source := x.source(t, content)
	old := time.Unix(1234567890, 0)
	if err := os.Chtimes(source, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	path, raw, cfg := x.launch(t)
	want := decodeOwnedConfig(t, []byte(content))
	want["session"].(map[string]any)["resume_agents_on_restore"] = false
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("derived = %#v; want preserved %#v", cfg, want)
	}
	after, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := os.ReadFile(source)
	if err != nil || string(unchanged) != content || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("source changed: %q, %v, before %v after %v", unchanged, err, before.ModTime(), after.ModTime())
	}
	if err := x.p.SetMeta("child", "owned-key", "value"); err != nil {
		t.Fatal(err)
	}
	if err := x.p.Stop("child"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(x.p.metaDir, sanitize("child"))); !os.IsNotExist(err) {
		t.Fatalf("Stop did not clear the child's metadata: %v", err)
	}
	kept, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(kept, raw) {
		t.Fatalf("Stop removed/changed server config: %q, %v", kept, err)
	}
	// An open reader retains the complete old version across the next launch.
	// A truncate/rewrite of the same inode would change what this reader sees.
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close() //nolint:errcheck
	if err := os.WriteFile(source, []byte(strings.Replace(content, "solarized", "changed", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(x.f.ready); err != nil {
		t.Fatal(err)
	}
	path2, _, updated := x.launch(t)
	if path2 != path || updated["theme"] != "changed" {
		t.Fatalf("next launch config %q %#v; want same owned path and source edit", path2, updated)
	}
	oldBytes := make([]byte, len(raw))
	if n, err := reader.Read(oldBytes); err != nil || n != len(raw) || !bytes.Equal(oldBytes, raw) {
		t.Fatalf("atomic replacement reader = %q (%d, %v)", oldBytes, n, err)
	}
}

func TestOwnedHerdrConfigT3SessionForms(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"existing_true", "[session]\nresume_agents_on_restore = true\nrestore = true\n"},
		{"inline", "session = { resume_agents_on_restore = true, restore = true }\n"},
		{"utf8_bom", "\ufeff[session]\nresume_agents_on_restore = true\nrestore = true\n"},
		{"missing_session", "theme = 'light'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newOwnedConfigFixture(t)
			x.source(t, tc.source)
			_, _, cfg := x.launch(t)
			want := decodeOwnedConfig(t, []byte(tc.source))
			if want["session"] == nil {
				want["session"] = map[string]any{}
			}
			want["session"].(map[string]any)["resume_agents_on_restore"] = false
			if !reflect.DeepEqual(cfg, want) {
				t.Fatalf("derived %#v, want %#v", cfg, want)
			}
		})
	}
}

func TestOwnedHerdrConfigT4SourceResolution(t *testing.T) {
	for _, mode := range []string{"default", "absolute", "relative", "explicit_empty"} {
		t.Run(mode, func(t *testing.T) {
			x := newOwnedConfigFixture(t)
			source := x.source(t, "theme = 'selected'\n")
			switch mode {
			case "default":
				defaultPath := filepath.Join(herdrConfigDir(), "herdr", "config.toml")
				if err := os.MkdirAll(filepath.Dir(defaultPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(defaultPath, []byte("theme = 'selected'\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Unsetenv("HERDR_CONFIG_PATH"); err != nil {
					t.Fatal(err)
				}
			case "relative":
				rel, err := filepath.Rel(x.root, source)
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("HERDR_CONFIG_PATH", rel)
			case "explicit_empty":
				defaultPath := filepath.Join(herdrConfigDir(), "herdr", "config.toml")
				if err := os.MkdirAll(filepath.Dir(defaultPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(defaultPath, []byte("theme = 'must-not-load'\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("HERDR_CONFIG_PATH", "")
			}
			warnings := captureOwnedConfigWarnings(t)
			_, _, cfg := x.launch(t)
			if mode == "explicit_empty" {
				if len(cfg) != 1 {
					t.Fatalf("explicit empty loaded user/default settings: %#v", cfg)
				}
			} else if cfg["theme"] != "selected" {
				t.Fatalf("selected source not preserved: %#v", cfg)
			}
			if got := warnings(); got != "" {
				t.Fatalf("valid/no-file source warned: %s", got)
			}
		})
	}
}

func TestOwnedHerdrConfigT5InheritedDerivedPath(t *testing.T) {
	x := newOwnedConfigFixture(t)
	source := x.source(t, "theme = 'original'\n")
	first, raw, _ := x.launch(t)
	line, _, ok := strings.Cut(string(raw), "\n")
	if !ok || !strings.HasPrefix(line, "#") {
		t.Fatalf("first line %q has no source provenance", line)
	}
	if err := os.WriteFile(first, []byte(line+"\ntheme = 'pane-edit'\n[session]\nresume_agents_on_restore = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("theme = 'original-updated'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_CONFIG_PATH", first)
	p := New("next-owned", filepath.Join(x.root, "next-meta"), x.root, 0, 0)
	x.p = p
	x.f = newFakeServer(t, p.c.socketPath())
	body, err := os.ReadFile(x.f.bin)
	if err != nil {
		t.Fatal(err)
	}
	x.serverBody = string(body)
	x.checkResult(t, "config: ok\n", 0)
	p.c.bin, p.c.dialUnix = x.f.bin, x.f.dial(dialErr(syscall.ENOENT))
	p.c.unixListening = func(string) (bool, error) { return false, nil }
	second, _, cfg := x.launch(t)
	if first == second || cfg["theme"] != "original-updated" {
		t.Fatalf("inherited path derived from the copy: %q %#v", second, cfg)
	}
}

func TestOwnedHerdrConfigT6SourceRelativeSoundPaths(t *testing.T) {
	x := newOwnedConfigFixture(t)
	source := x.source(t, "[ui.sound]\npath = 'sounds/ping.wav'\ndone_path = '~/done.wav'\nrequest_path = '/absolute/request.wav'\n")
	_, _, cfg := x.launch(t)
	sound := cfg["ui"].(map[string]any)["sound"].(map[string]any)
	want := map[string]any{"path": filepath.Join(filepath.Dir(source), "sounds/ping.wav"), "done_path": filepath.Join(filepath.Dir(source), "~/done.wav"), "request_path": "/absolute/request.wav"}
	if !reflect.DeepEqual(sound, want) {
		t.Fatalf("sound = %#v, want source-relative %#v", sound, want)
	}
}

func TestOwnedHerdrConfigT7ValidationAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, source, output string
		status               int
		fallback             bool
		reason               string
	}{
		{"rejected", "theme = 'kept'\n", "config: issues found\nusing defaults\n", 1, true, "default|reject|check"},
		{"malformed", "[session\n", "config: ok\n", 0, true, "pars|decod|toml"},
		{"unreadable", "", "config: ok\n", 0, true, "read|directory"},
		{"check_unavailable", "theme = 'kept'\n", "", 127, true, "check"},
		{"not_a_check_result", "theme = 'kept'\n", "unrelated command output\n", 0, true, "check"},
		{"harmless_exit_one", "theme = 'kept'\n", "config: issues found\nwarning: unrelated diagnostic\n", 1, false, ""},
		{"ok_exit_one", "theme = 'kept'\n", "config: ok\n", 1, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newOwnedConfigFixture(t)
			source := x.source(t, tc.source)
			if tc.name == "unreadable" {
				t.Setenv("HERDR_CONFIG_PATH", filepath.Dir(source))
				source = filepath.Dir(source)
			}
			x.checkResult(t, tc.output, tc.status)
			warnings := captureOwnedConfigWarnings(t)
			_, _, cfg := x.launch(t)
			if tc.fallback {
				if len(cfg) != 1 {
					t.Fatalf("fallback retained rejected source settings: %#v", cfg)
				}
				text := warnings()
				namedReason := false
				for _, reason := range strings.Split(tc.reason, "|") {
					namedReason = namedReason || strings.Contains(strings.ToLower(text), reason)
				}
				if !strings.Contains(text, source) || !namedReason {
					t.Fatalf("warning %q must name source %q and reason %q", text, source, tc.reason)
				}
			} else if cfg["theme"] != "kept" || warnings() != "" {
				t.Fatalf("harmless check discarded/warned: %#v %q", cfg, warnings())
			}
		})
	}
}

func TestOwnedHerdrConfigT8MissingSourceIsQuiet(t *testing.T) {
	x := newOwnedConfigFixture(t)
	t.Setenv("HERDR_CONFIG_PATH", filepath.Join(x.root, "absent.toml"))
	warnings := captureOwnedConfigWarnings(t)
	_, _, cfg := x.launch(t)
	if len(cfg) != 1 || warnings() != "" {
		t.Fatalf("missing file = %#v, warnings %q; want quiet override only", cfg, warnings())
	}
}

func TestOwnedHerdrConfigT9WriteFailurePreventsLaunch(t *testing.T) {
	x := newOwnedConfigFixture(t)
	x.source(t, "theme = 'kept'\n")
	// A regular file as the metadata root fails even when the test runs as root.
	if err := os.WriteFile(x.p.metaDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.p.ConfigureServer(); err == nil {
		t.Error("ConfigureServer accepted an unwritable derived-config location")
	}
	if x.f.launched() {
		t.Fatal("server launched without the mandatory private restore-disabled config")
	}
}

func TestOwnedHerdrConfigT10ResponsiveServerIsUntouched(t *testing.T) {
	x := newOwnedConfigFixture(t)
	source := x.source(t, "[session]\nresume_agents_on_restore = true\n")
	x.p.c.dialUnix = func(context.Context, string) (net.Conn, error) { a, b := net.Pipe(); _ = b.Close(); return a, nil }
	if _, err := os.Stat(x.p.metaDir); !os.IsNotExist(err) {
		t.Fatalf("constructor wrote metadata: %v", err)
	}
	if err := x.p.ConfigureServer(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{x.p.metaDir, x.checked, x.f.ready, x.f.env} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("responsive server caused a write to %q: %v", path, err)
		}
	}
	raw, err := os.ReadFile(source)
	if err != nil || string(raw) != "[session]\nresume_agents_on_restore = true\n" {
		t.Fatalf("existing server's source changed: %q, %v", raw, err)
	}
}

func TestOwnedHerdrConfigT11ListRunningIgnoresConfigFile(t *testing.T) {
	x := newOwnedConfigFixture(t)
	if err := os.MkdirAll(x.p.metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.p.metaDir, "server..config.toml"), []byte("[session]\nresume_agents_on_restore = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := x.p.ListRunning("")
	if err != nil || len(names) != 0 {
		t.Fatalf("ListRunning = %v, %v; config file is not a session", names, err)
	}
}
