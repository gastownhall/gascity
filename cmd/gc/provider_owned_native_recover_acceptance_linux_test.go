package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	bdpack "github.com/gastownhall/gascity/examples/bd"
	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

// Linux-only: these tests reuse the Linux script fixtures. The builder's
// production helpers must remain untagged and accept plain inputs.
func TestNativeBdFsyncStallEnvFollowsTheScript(t *testing.T) {
	values := []string{"", "0", "00", "abc", "12x", "-5", " 5", "5 ", "0500", "0900", "1000", "007", "3600000", "3600001", "12345678901234567890", "5\n", "5\n\n", "\n", "5\n6"}
	var body strings.Builder
	for i, value := range values {
		fmt.Fprintf(&body, "TEST_FSYNC_VALUE=%s; printf 'r%d=%%s\\n' \"$(fsync_stall_env_ms TEST_FSYNC_VALUE 1000)\"\n", shellSingleQuote(value), i)
	}
	body.WriteString("TEST_FSYNC_VALUE=0; printf 'custom=%s\\n' \"$(fsync_stall_env_ms TEST_FSYNC_VALUE 250)\"\n")
	lines := nativeRecoverOracle(t, nativeRecoverHarness(t, []string{"fsync_stall_env_ms"}, nil, body.String()), len(values)+1)
	for i, value := range append(values, "0") {
		t.Run(fmt.Sprintf("%d=%q", i, value), func(t *testing.T) {
			def := "1000"
			if i == len(values) {
				def = "250"
			}
			_, want, _ := strings.Cut(lines[i], "=")
			if got := fsyncStallEnvMS(value, def); got != want {
				t.Errorf("threshold(%q, %q)=%q; script=%q", value, def, got, want)
			}
		})
	}
}

type nativeRecoverProbeCase struct {
	name, mode string
	ms         int64
	result     fsyncprobe.Result
}

func nativeRecoverProbeCases(threshold int64) []nativeRecoverProbeCase {
	return []nativeRecoverProbeCase{
		{"unfinished", "unfinished", threshold, fsyncprobe.Result{Status: fsyncprobe.StatusUnfinished, FsyncMS: threshold}},
		{"finished below", "finished", threshold - 1, fsyncprobe.Result{Status: fsyncprobe.StatusFinished, FsyncMS: threshold - 1}},
		{"finished at", "finished", threshold, fsyncprobe.Result{Status: fsyncprobe.StatusFinished, FsyncMS: threshold}},
		{"finished above", "finished", threshold + 1, fsyncprobe.Result{Status: fsyncprobe.StatusFinished, FsyncMS: threshold + 1}},
		{"error", "error", 0, fsyncprobe.Result{Status: fsyncprobe.StatusError, Error: "stat failed"}},
		{"exit1", "exit1", 0, fsyncprobe.Result{Status: fsyncprobe.StatusError, Error: "exit 1"}},
		{"garbage", "garbage", 0, fsyncprobe.Result{Status: "unknown"}},
		{"negative finished", "finished", -1, fsyncprobe.Result{Status: fsyncprobe.StatusFinished, FsyncMS: -1}},
	}
}

func TestNativeBdFsyncStallDecisionFollowsTheScript(t *testing.T) {
	type row struct {
		name, dir, threshold, log, errPath string
		probe                              nativeRecoverProbeCase
	}
	var rows []row
	var body strings.Builder
	for _, threshold := range []struct {
		text string
		ms   int64
	}{{"", 1000}, {"0", 1000}, {"abc", 1000}, {"0500", 500}, {"250", 250}, {"empty dir with invalid bound", 3600001}} {
		probes := nativeRecoverProbeCases(threshold.ms)
		if threshold.ms == 3600001 {
			probes = probes[:1]
		}
		for _, probe := range probes {
			root := t.TempDir()
			bin, log := writeStallProbeGC(t, root)
			dir, text := t.TempDir(), threshold.text
			if threshold.ms == 3600001 {
				dir, text = "", "3600001"
			}
			errPath := filepath.Join(root, "stderr")
			i := len(rows)
			rows = append(rows, row{threshold.text + "/" + probe.name, dir, text, log, errPath, probe})
			fmt.Fprintf(&body, "( export GC_BIN=%s DATA_DIR=%s GC_DOLT_FSYNC_WARN_MS=%s FAKE_PROBE_MODE=%s FAKE_PROBE_MS=%s FAKE_PROBE_BOUND=%s; if recovery_should_skip_due_to_fsync_stall 2>%s; then echo r%d=true; else echo r%d=false; fi )\n", shellSingleQuote(bin), shellSingleQuote(dir), shellSingleQuote(text), shellSingleQuote(probe.mode), shellSingleQuote(strconv.FormatInt(probe.ms, 10)), shellSingleQuote(strconv.FormatInt(threshold.ms, 10)), shellSingleQuote(errPath), i, i)
		}
	}
	lines := nativeRecoverOracle(t, nativeRecoverHarness(t, []string{"fsync_stall_env_ms", "fsync_stall_gc_bin", "load_fsync_probe_from_gc", "recovery_should_skip_due_to_fsync_stall"}, []string{"resolve_gc_helper_bin"}, body.String()), len(rows))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			wantSkip := strings.HasSuffix(lines[i], "=true")
			wantErr := nativeRecoverRead(t, row.errPath)
			wantCalls := bdCalls(t, row.log)
			var gotErr bytes.Buffer
			var calls []string
			gotSkip := fsyncStallSkips(row.dir, row.threshold, func(dir string, timeout time.Duration) fsyncprobe.Result {
				calls = append(calls, fmt.Sprintf("--dir %s --timeout-ms %d", dir, timeout.Milliseconds()))
				return row.probe.result
			}, &gotErr)
			if gotSkip != wantSkip {
				t.Errorf("skip=%v; script=%v", gotSkip, wantSkip)
			}
			if gotErr.String() != wantErr {
				t.Errorf("stderr=%q; script=%q", gotErr.String(), wantErr)
			}
			if !slices.Equal(calls, wantCalls) {
				t.Errorf("probe args=%q; script=%q", calls, wantCalls)
			}
			if row.dir == "" && wantErr != "warning: fsync-stall guard skipped: data directory unknown\n" {
				t.Fatalf("REOPEN: data directory must win over an invalid bound: %q", wantErr)
			}
		})
	}
}

func TestNativeBdFsyncStallBoundFollowsTheScript(t *testing.T) {
	for _, value := range []string{"1", "1000", "3600000", "3600001", "9223372036854775807", "9223372036854775808", "12345678901234567890"} {
		t.Run(value, func(t *testing.T) {
			dir := t.TempDir()
			result := fsyncprobe.Result{Status: fsyncprobe.StatusFinished, FsyncMS: 0}
			oracleDir, oracleTimeout := stubFsyncProbe(t, result)
			_, _, code := runFsyncProbeCmd(t, "--dir", dir, "--timeout-ms", value)
			accepted := code == 0
			var called bool
			var gotDir string
			var gotTimeout time.Duration
			var stderr bytes.Buffer
			skip := fsyncStallSkips(dir, value, func(d string, timeout time.Duration) fsyncprobe.Result {
				called, gotDir, gotTimeout = true, d, timeout
				return result
			}, &stderr)
			if called != accepted {
				t.Errorf("probe called=%v; command accepted=%v", called, accepted)
			}
			if accepted {
				if gotDir != *oracleDir || gotTimeout != *oracleTimeout {
					t.Errorf("probe=(%q,%v); command=(%q,%v)", gotDir, gotTimeout, *oracleDir, *oracleTimeout)
				}
				if stderr.Len() != 0 {
					t.Errorf("valid bound warning=%q", stderr.String())
				}
			} else if got, want := stderr.String(), "warning: fsync-stall guard skipped: probe helper failed or reported an error\n"; got != want {
				t.Errorf("invalid bound warning=%q; want=%q", got, want)
			}
			if skip {
				t.Error("finished zero-ms probe or rejected bound must not skip retire")
			}
		})
	}
}

func TestNativeBdRecoverDataRootFollowsTheScript(t *testing.T) {
	type row struct {
		name, transport, shape, proxy string
		sidecar, symlink              bool
	}
	rows := []row{
		{name: "direct dolt directory", transport: "direct", shape: "dolt"},
		{name: "direct no dolt", transport: "direct"},
		{name: "direct dolt regular file", transport: "direct", shape: "file"},
		{name: "direct no beads", transport: "direct", shape: "missing"},
		{name: "proxied absolute existing", transport: "proxied", proxy: "absolute", sidecar: true},
		{name: "proxied relative", transport: "proxied", proxy: "dolt", shape: "dolt", sidecar: true},
		{name: "proxied relative dotdot", transport: "proxied", proxy: "../shared", sidecar: true},
		{name: "proxied absent absolute", transport: "proxied", proxy: "absent", sidecar: true},
		{name: "proxied absent relative preserves text", transport: "proxied", proxy: "../absent/./dolt", sidecar: true},
		{name: "proxied no sidecar", transport: "proxied"},
		{name: "proxied empty root", transport: "proxied", sidecar: true},
		{name: "scope symlink physical", transport: "direct", shape: "dolt", symlink: true},
		{name: "empty transport is direct", shape: "dolt", proxy: "absolute", sidecar: true},
	}
	type input struct{ scope, transport string }
	var inputs []input
	var body strings.Builder
	for i, row := range rows {
		root := t.TempDir()
		scope := filepath.Join(root, "scope")
		if err := os.MkdirAll(scope, 0o700); err != nil {
			t.Fatal(err)
		}
		if row.shape != "missing" {
			mustMkdirAll(t, filepath.Join(scope, ".beads"))
		}
		switch row.shape {
		case "dolt":
			mustMkdirAll(t, filepath.Join(scope, ".beads", "dolt"))
		case "file":
			nativeRecoverWrite(t, filepath.Join(scope, ".beads", "dolt"), "file")
		}
		proxy := row.proxy
		switch proxy {
		case "absolute":
			proxy = t.TempDir()
		case "absent":
			proxy = filepath.Join(root, "absent")
		case "../shared":
			mustMkdirAll(t, filepath.Join(scope, "shared"))
		}
		if row.sidecar {
			nativeRecoverWrite(t, filepath.Join(scope, ".beads", "proxied_server_client_info.json"), fmt.Sprintf(`{"root_path":%q}`, proxy))
		}
		if row.symlink {
			alias := filepath.Join(root, "alias")
			if err := os.Symlink(scope, alias); err != nil {
				t.Fatal(err)
			}
			scope = alias
		}
		inputs = append(inputs, input{scope, row.transport})
		fmt.Fprintf(&body, "( export GC_BEADS_TRANSPORT=%s; printf 'r%d.proxy=%%s\\n' \"$(provider_owned_proxy_root %s)\"; printf 'r%d.root=%%s\\n' \"$(provider_owned_data_root %s)\" )\n", shellSingleQuote(row.transport), i, shellSingleQuote(scope), i, shellSingleQuote(scope))
	}
	lines := nativeRecoverOracle(t, nativeRecoverHarness(t, nil, []string{"provider_owned_proxy_root", "provider_owned_data_root"}, body.String()), 2*len(rows))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, proxy, _ := strings.Cut(lines[2*i], "=")
			_, want, _ := strings.Cut(lines[2*i+1], "=")
			got := recoverDataRoot(inputs[i].scope, inputs[i].transport, proxy)
			if physical, ok := nativeRecoverPhysicalDirectory(got); ok {
				got = physical
			}
			if got != want {
				t.Errorf("physical data root=%q; script=%q (script proxy root=%q)", got, want, proxy)
			}
		})
	}
}

func TestNativeBdRecoverRetireFollowsTheScript(t *testing.T) {
	for _, kind := range []stallScopeKind{stallDirectLocal, stallProxiedOwnRoot} {
		for _, threshold := range []struct {
			text string
			ms   int64
		}{{"", 1000}, {"250", 250}} {
			for _, probe := range nativeRecoverProbeCases(threshold.ms) {
				t.Run(fmt.Sprintf("%s/%s/%s", kind, threshold.text, probe.name), func(t *testing.T) {
					fixture := newStallScope(t, kind).with("GC_DOLT_FSYNC_WARN_MS="+threshold.text, "FAKE_PROBE_MODE="+probe.mode, fmt.Sprintf("FAKE_PROBE_MS=%d", probe.ms), fmt.Sprintf("FAKE_PROBE_BOUND=%d", threshold.ms))
					out, code := fixture.run("recover")
					if code != 0 {
						t.Fatalf("script recover=%d: %s", code, out)
					}
					wantRetire := slices.Contains(fixture.calls(), "dolt stop")
					wantCalls := fixture.probes()
					if len(wantCalls) != 1 || wantCalls[0] != fmt.Sprintf("--dir %s --timeout-ms %d", fixture.probeDir, threshold.ms) {
						t.Fatalf("script probe=%q; data root=%q", wantCalls, fixture.probeDir)
					}
					transport, proxy := "direct", ""
					if kind == stallProxiedOwnRoot {
						transport, proxy = "proxied", fixture.probeDir
					}
					for _, retireFails := range []bool{false, true} {
						t.Run(fmt.Sprintf("retire_error=%v", retireFails), func(t *testing.T) {
							var stderr bytes.Buffer
							var calls []string
							retired := false
							sentinel := errors.New("retire failed")
							err := recoverRetire(fixture.scope, transport, proxy, threshold.text, func(dir string, timeout time.Duration) fsyncprobe.Result {
								calls = append(calls, fmt.Sprintf("--dir %s --timeout-ms %d", dir, timeout.Milliseconds()))
								return probe.result
							}, nativeRecoverPhysicalDirectory, func() error {
								retired = true
								if retireFails {
									return sentinel
								}
								return nil
							}, &stderr)
							if retired != wantRetire {
								t.Errorf("retired=%v; script=%v", retired, wantRetire)
							}
							if stderr.String() != out {
								t.Errorf("stderr=%q; script=%q", stderr.String(), out)
							}
							if !slices.Equal(calls, wantCalls) {
								t.Errorf("probe args=%q; script=%q", calls, wantCalls)
							}
							var wantErr error
							if retireFails && wantRetire {
								wantErr = sentinel
							}
							if err != wantErr { //nolint:errorlint // Contract requires the identical retire error, without wrapping.
								t.Errorf("retire error=%v; want identical %v", err, wantErr)
							}
						})
					}
				})
			}
		}
	}
}

// nativeRecoverPhysicalDirectory is the Linux stand-in for the Windows glue's
// physicalDirectory: resolve the absolute directory through symlinks; leave an
// absent or non-directory path as its original text in the caller.
func nativeRecoverPhysicalDirectory(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	physical, err := filepath.EvalSymlinks(absolute)
	return physical, err == nil
}

func nativeRecoverWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func nativeRecoverRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func nativeRecoverOracle(t *testing.T, path string, count int) []string {
	t.Helper()
	out := string(runShHarness(t, path, "native recover oracle", os.Environ()))
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != count {
		t.Fatalf("oracle rows=%d; want=%d\n%s", len(lines), count, out)
	}
	return lines
}

func nativeRecoverHarness(t *testing.T, stallParts, providerParts []string, body string) string {
	t.Helper()
	stall, err := bdpack.PackFS.ReadFile("assets/scripts/dolt-fsync-stall.sh")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := bdpack.PackFS.ReadFile("assets/scripts/gc-beads-bd.sh")
	if err != nil {
		t.Fatal(err)
	}
	var harness strings.Builder
	harness.WriteString("#!/bin/sh\nset -u\n")
	for _, part := range providerParts {
		harness.WriteString(extractShellFunction(t, string(provider), part))
		harness.WriteByte('\n')
	}
	for _, part := range stallParts {
		harness.WriteString(extractShellFunction(t, string(stall), part))
		harness.WriteByte('\n')
	}
	harness.WriteString(body)
	path := filepath.Join(t.TempDir(), "recover.sh")
	nativeRecoverWrite(t, path, harness.String())
	return path
}
