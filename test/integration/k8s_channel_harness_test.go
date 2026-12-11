//go:build integration && unix

package integration

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/testutil"
)

// ga-b2duv677: these execute the real harness, using the existing tool-boundary
// fixture. They prove wiring and refusal, not pod networking or lane acceptance.
// RUNTIME_CHANNEL and CHANNEL_ENDPOINT_HOST are fixture bindings for the lane
// switch and current-lane dial candidate; a private binding may be renamed with
// its caller. Only the generated product channel_* config is a product contract.
func TestKindChannelHarnessSwitchIsIsolatedAcrossAllAndStages(t *testing.T) {
	for _, mode := range []string{"omitted", "off", "on"} {
		for _, staged := range []bool{false, true} {
			name := mode + "/all"
			if staged {
				name = mode + "/staged"
			}
			t.Run(name, func(t *testing.T) {
				f := newKindChannelHarnessFixture(t)
				if mode != "omitted" {
					f.env["RUNTIME_CHANNEL"] = mode
				}
				if staged {
					for _, stage := range []string{"up", "build", "push", "deploy", "city", "smoke", "down", "report"} {
						if log, err := f.run(t, stage); err != nil {
							t.Fatalf("stage %s: %v\n%s", stage, err, log)
						}
					}
				} else if log, err := f.run(t, "all"); err != nil {
					t.Fatalf("all: %v\n%s", err, log)
				}
				cfg := kindChannelObservedConfig(t, f)
				keys := cfg.Session.K8s
				if mode != "on" {
					for key := range keys {
						if strings.HasPrefix(key, "channel_") {
							t.Errorf("%s inherited channel key %q", mode, key)
						}
					}
				} else {
					listen, _ := keys["channel_listen"].(string)
					host, port, err := net.SplitHostPort(listen)
					if err != nil || host != "192.0.2.19" {
						t.Fatalf("listen = %q, want the discovered specific IPv4 and a per-run port: %v", listen, err)
					}
					if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
						t.Fatalf("invalid allocated port %q", port)
					}
					endpoint, _ := keys["channel_endpoint"].(string)
					u, err := url.Parse(endpoint)
					if err != nil || u.Scheme != "wss" || u.Hostname() != f.env["CHANNEL_ENDPOINT_HOST"] || u.Port() != port {
						t.Fatalf("pod endpoint %q did not preserve independently supplied dial host and allocated port", endpoint)
					}
					if mode, ok := keys["channel_trust"].(string); ok && mode != "pinned" {
						t.Errorf("lane selected unauthorised trust mode %q", mode)
					}
					for _, key := range []string{"run_as_user", "run_as_group", "fs_group"} {
						if _, exists := keys[key]; exists {
							t.Errorf("default A5 mount measurement preselected identity key %q", key)
						}
					}
					if len(cfg.Orders.Skip) == 0 {
						t.Error("counted lane city did not skip order helpers")
					}
					calls := kindChannelCalls(t, f)
					var dialConfirmed bool
					for _, call := range calls {
						if call.Tool == "kubectl" && (slices.Contains(call.Args, "exec") || slices.Contains(call.Args, "run")) && strings.Contains(strings.Join(call.Args, " "), u.Hostname()) {
							dialConfirmed = true
						}
					}
					if !dialConfirmed {
						t.Error("pod-dial candidate was never checked from the lane")
					}
					// ga-dqg6t7tx F1: a gc CLI is a gc-binary process the census would count
					// as a helper, so the counted smoke reaches the controller over its HTTP API.
					var routed bool
					for _, call := range calls {
						if call.Tool == "controller-api" && len(call.Args) == 2 && call.Args[0] == "POST" && strings.HasSuffix(call.Args[1], "/sling") {
							routed = true
						}
					}
					if !routed {
						t.Error("the counted smoke never routed its bead through the controller API")
					}
					for _, call := range calls {
						if call.Tool == "gc" && len(call.Args) > 0 && (call.Args[0] == "sling" || (len(call.Args) > 1 && call.Args[0] == "bd" && call.Args[1] == "show")) {
							t.Errorf("the counted channel smoke ran a gc CLI: gc %s", strings.Join(call.Args, " "))
						}
					}
				}
				for _, call := range kindChannelCalls(t, f) {
					if call.Tool == "claude" || strings.Contains(strings.Join(call.Args, " "), "claude-credentials") {
						t.Error("channel probe used model credentials/inference")
					}
				}
				if report := f.report(t); report.Outcome != "pass" || !report.Smoke.Closed {
					t.Errorf("switch mode lost exact-bead smoke verification: %+v\n%s", report, kindChannelProblems(f))
				}
				if mode == "on" {
					body, err := os.ReadFile(filepath.Join(f.reportDir, "report.json"))
					if err != nil {
						t.Fatal(err)
					}
					var report struct {
						Channel struct {
							Enabled bool
							Final   string `json:"final_acceptance"`
						} `json:"runtime_channel"`
					}
					if err := json.Unmarshal(body, &report); err != nil {
						t.Fatal(err)
					}
					if !report.Channel.Enabled || report.Channel.Final != "pending" {
						t.Error("real harness report did not carry enabled channel evidence and pending final acceptance")
					}
				}
			})
		}
	}
}

func TestKindChannelHarnessRejectsMalformedSwitchBeforeResourceCreation(t *testing.T) {
	for _, value := range []string{"ON", "yes", "false", "1", "disabled", "on;echo injected", " on "} {
		t.Run(value, func(t *testing.T) {
			f := newKindChannelHarnessFixture(t)
			f.env["RUNTIME_CHANNEL"] = value
			log, err := f.run(t, "all")
			if err == nil {
				t.Fatal("malformed channel switch silently became a successful default mode")
			}
			if !strings.Contains(strings.ToLower(log), "channel") {
				t.Errorf("refusal does not name the channel input: %s", log)
			}
			if kindFixtureSawArg(kindChannelCalls(t, f), "kind", "create") {
				t.Error("invalid switch created a cluster")
			}
		})
	}
}

func TestKindChannelHarnessUsesCurrentRouteAndVerifiesListenerTeardown(t *testing.T) {
	for _, address := range []string{"192.0.2.41", "198.51.100.29"} {
		t.Run(address, func(t *testing.T) {
			f := newKindChannelHarnessFixture(t)
			f.env["RUNTIME_CHANNEL"] = "on"
			f.options(t, map[string]any{"route_v4": address})
			if log, err := f.run(t, "all"); err != nil {
				t.Fatalf("channel run: %v\n%s", err, log)
			}
			cfg := kindChannelObservedConfig(t, f)
			listen, _ := cfg.Session.K8s["channel_listen"].(string)
			host, _, err := net.SplitHostPort(listen)
			if err != nil || host != address {
				t.Errorf("listen %q ignored current route %s", listen, address)
			}
			body, err := os.ReadFile(filepath.Join(f.root, "channel-ss.jsonl"))
			if err != nil {
				t.Fatalf("no before/during/after ss evidence: %v", err)
			}
			var phases []string
			for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
				var row struct{ Phase, Address string }
				if err := json.Unmarshal([]byte(line), &row); err != nil {
					t.Fatal(err)
				}
				phases = append(phases, row.Phase)
				if row.Phase == "during" && !strings.HasPrefix(row.Address, address+":") {
					t.Errorf("during sample is not the discovered specific bind: %q", row.Address)
				}
			}
			before, during, after := slices.Index(phases, "before"), slices.Index(phases, "during"), slices.Index(phases, "after")
			if before < 0 || during <= before || after <= during {
				t.Errorf("listener evidence order = %v, want before/during/after", phases)
			}
			f.assertScopedCleanup(t)
		})
	}
}

func TestKindChannelHarnessCannotPassUnreachableOrUnverifiedListener(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options map[string]any
	}{
		{"no default IPv4", map[string]any{"route_v4": ""}},
		{"wildcard only", map[string]any{"route_v4": "0.0.0.0"}},
		{"IPv6 only", map[string]any{"route_v4": "2001:db8::19"}},
		{"loopback only", map[string]any{"route_v4": "127.0.0.1", "dial_failure": true}},
		{"pod dial refused", map[string]any{"dial_failure": true}},
		{"ss unreadable", map[string]any{"ss_error": true}},
		{"foreign listener", map[string]any{"foreign_listener": true}},
		{"listener survived stop", map[string]any{"listener_leftover": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newKindChannelHarnessFixture(t)
			f.env["RUNTIME_CHANNEL"] = "on"
			f.options(t, tc.options)
			if _, err := f.run(t, "all"); err == nil {
				t.Error("unreachable/unverified channel listener became a successful harness run")
			}
			if report := f.report(t); report.Outcome == "pass" {
				t.Error("report lost the channel reachability/ownership/teardown failure")
			}
			for _, call := range kindChannelCalls(t, f) {
				if slices.Contains([]string{"firewall-cmd", "sysctl", "nft", "iptables"}, call.Tool) {
					t.Errorf("refusal attempted host-wide change: %+v", call)
				}
			}
		})
	}
}

func TestKindChannelHarnessScratchPathsPreserveSpacesAndUnicode(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		t.Run(mode, func(t *testing.T) {
			f := newKindChannelHarnessFixtureAt(t, "state 雪 with spaces")
			f.env["RUNTIME_CHANNEL"] = mode
			if log, err := f.run(t, "all"); err != nil {
				t.Fatalf("scratch path quoting failed: %v\n%s", err, log)
			}
			_ = kindChannelObservedConfig(t, f)
			if report := f.report(t); !report.Smoke.Closed || report.Outcome != "pass" {
				t.Errorf("scratch path changed exact-bead smoke or cleanup: %+v", report)
			}
			for _, call := range kindChannelCalls(t, f) {
				if call.Tool == "gc" && (call.Home == f.callerHome || call.GCHome == f.callerGCHome) {
					t.Error("scratch path caused a fallback to caller HOME/GC_HOME")
				}
			}
			f.assertScopedCleanup(t)
		})
	}
}

func TestKindChannelHarnessCanceledRunStillChecksListenerAfterCleanup(t *testing.T) {
	for _, signalName := range []string{"SIGTERM", "SIGINT"} {
		t.Run(signalName, func(t *testing.T) {
			f := newKindChannelHarnessFixture(t)
			f.env["RUNTIME_CHANNEL"] = "on"
			f.options(t, map[string]any{"pause_at_smoke": true})
			var env []string
			for key, value := range f.env {
				env = append(env, key+"="+value)
			}
			// Rendezvous before signaling: no startup sleeps, no saved process
			// identity, and only this test's process group can receive a signal.
			const driver = `import os, pathlib, selectors, signal, subprocess, sys, time
root, signame = pathlib.Path(sys.argv[1]), sys.argv[2]
fifo = root / "smoke-ready"
os.mkfifo(fifo)
fd = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK)
selector = selectors.DefaultSelector(); selector.register(fd, selectors.EVENT_READ)
process = subprocess.Popen(["bash", str(root / "source/contrib/k8s/kind/harness.sh"), "all"], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
try:
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if selector.select(0.1) and os.read(fd, 1024): break
        if process.poll() is not None: raise RuntimeError("harness exited before owned smoke boundary")
    else: raise RuntimeError("harness never acknowledged owned smoke boundary")
    os.killpg(process.pid, getattr(signal, signame))
    output, _ = process.communicate(timeout=10)
    sys.stdout.buffer.write(output)
    if process.returncode == 0: raise RuntimeError("canceled harness returned success")
finally:
    try: os.killpg(process.pid, signal.SIGKILL)
    except ProcessLookupError: pass
    if process.poll() is None: process.wait(timeout=10)
    selector.close(); os.close(fd)
`
			if log, err := runCommand(f.source, env, 4*testutil.ExecRaceTimeout, "python3", "-c", driver, f.root, signalName); err != nil {
				t.Fatalf("owned cancellation did not complete: %v\n%s", err, log)
			}
			if report := f.report(t); report.Outcome == "pass" || report.Cleanup.Result != "pass" {
				t.Errorf("cancellation lost failure/cleanup state: %+v", report)
			}
			body, err := os.ReadFile(filepath.Join(f.root, "channel-ss.jsonl"))
			if err != nil || !strings.Contains(string(body), `"phase": "after"`) {
				t.Errorf("%s cleanup never checked the listener after stopping its controller: %v", signalName, err)
			}
			f.assertScopedCleanup(t)
		})
	}
}

type kindChannelConfigFixture struct {
	Session struct{ K8s map[string]any }
	Orders  struct{ Skip []string }
}

func kindChannelObservedConfig(t *testing.T, f *kindHarnessFixture) kindChannelConfigFixture {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.root, "channel-city.toml"))
	if err != nil {
		t.Fatalf("foreground controller never received generated city config: %v", err)
	}
	var cfg kindChannelConfigFixture
	if _, err := toml.Decode(string(body), &cfg); err != nil {
		t.Fatalf("generated lane TOML: %v", err)
	}
	var typed struct {
		Session struct{ K8s config.K8sConfig }
	}
	if _, err := toml.Decode(string(body), &typed); err != nil {
		t.Fatal(err)
	}
	if _, err := typed.Session.K8s.ResolveChannel(filepath.Join(f.state, "run/city"), func(string) string { return "" }); err != nil {
		t.Fatalf("generated channel config failed the production resolver: %v", err)
	}
	return cfg
}

func newKindChannelHarnessFixture(t *testing.T) *kindHarnessFixture {
	t.Helper()
	return newKindChannelHarnessFixtureAt(t, "")
}

func newKindChannelHarnessFixtureAt(t *testing.T, stateName string) *kindHarnessFixture {
	t.Helper()
	f := newKindHarnessFixture(t)
	if stateName != "" {
		newState := filepath.Join(f.root, stateName)
		if err := os.Rename(f.state, newState); err != nil {
			t.Fatal(err)
		}
		f.state = newState
		f.env["HARNESS_STATE"] = newState
	}
	f.env["CHANNEL_ENDPOINT_HOST"] = "203.0.113.17"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.env["API_PORT"] = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) // the fixture controller serves its API here
	_ = listener.Close()
	root, _ := json.Marshal(f.root)
	state, _ := json.Marshal(f.state)
	base := strings.ReplaceAll(kindToolStubFixture, `root / "state/run/city"`, `pathlib.Path(CHANNEL_STATE) / "run/city"`)
	stub := "#!/usr/bin/env python3\nROOT = " + string(root) + "\nCHANNEL_STATE = " + string(state) + "\n" + kindChannelToolPreludeFixture + base
	for _, tool := range []string{"gc", "bd", "kubectl", "ip", "ss", "firewall-cmd", "sysctl", "nft", "iptables"} {
		for _, dir := range []string{f.source, filepath.Join(f.root, "bin"), filepath.Join(f.state, "bin")} {
			if err := os.WriteFile(filepath.Join(dir, tool), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	return f
}

// Synthetic documentation addresses only. No command in this fixture contacts
// a cluster, changes a host route/firewall or opens a real LAN listener.
const kindChannelToolPreludeFixture = `import json, os, pathlib, signal, sys, tomllib
cr = pathlib.Path(ROOT)
ct, ca = pathlib.Path(sys.argv[0]).name, sys.argv[1:]
co = json.loads((cr / "options.json").read_text())
def controller_pids():
    found = []
    for proc in pathlib.Path('/proc').glob('[0-9]*'):
        try: argv = (proc / 'cmdline').read_bytes().decode().split('\0')
        except (OSError, UnicodeError): continue
        if '--foreground' in argv and str(pathlib.Path(CHANNEL_STATE) / 'run/city') in argv:
            found.append(int(proc.name))
    return found
def serve_controller_api(port):
    # The controller's loopback HTTP API, as far as the counted smoke uses it. A request is
    # recorded as tool "controller-api"; the bead and agent work is the stub's own sling/bd show,
    # run unlogged, so the CLI call log shows only what the harness itself ran.
    import http.server, subprocess, threading
    me = os.path.realpath(sys.argv[0])
    def stub(*args):
        return subprocess.run([me, *args], env=dict(os.environ, KIND_FIXTURE_UNLOGGED="1"), capture_output=True, text=True)
    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args): pass
        def reply(self, code, body):
            data = json.dumps(body).encode()
            self.send_response(code); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(data))); self.end_headers(); self.wfile.write(data)
        def note(self):
            with (cr / "calls.jsonl").open("a") as out: out.write(json.dumps(dict(tool="controller-api", args=[self.command, self.path])) + "\n")
        def do_POST(self):
            body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
            self.note()
            if self.headers.get("X-GC-Request") != "true": return self.reply(403, {"error": "missing X-GC-Request"})
            if self.path.endswith("/beads"): return self.reply(200, {"id": "be-fixture-smoke", "status": "open"})
            if self.path.endswith("/sling"):
                done = stub("sling", json.loads(body or b"{}").get("target", "probe"), "fixture smoke")
                return self.reply(200 if done.returncode == 0 else 500, {"status": "slung"} if done.returncode == 0 else {"error": done.stderr})
            self.reply(404, {"error": "no route"})
        def do_GET(self):
            self.note()
            if "/bead/" not in self.path: return self.reply(404, {"error": "no route"})
            shown = stub("bd", "show", self.path.rsplit("/", 1)[1], "--json")
            if shown.returncode != 0: return self.reply(500, {"error": "lookup"})
            self.reply(200, json.loads(shown.stdout)[0])
    server = http.server.ThreadingHTTPServer(("127.0.0.1", int(port)), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
if ct == "gc" and ca[:1] == ["start"] and "--foreground" in ca:
    (cr / "channel-city.toml").write_bytes((pathlib.Path(ca[-1]) / "city.toml").read_bytes())
    with (cr / "calls.jsonl").open("a") as out: out.write(json.dumps(dict(tool=ct, args=ca, home=os.environ.get("HOME", ""), gc_home=os.environ.get("GC_HOME", ""))) + "\n")
    serve_controller_api(tomllib.loads((pathlib.Path(ca[-1]) / "city.toml").read_text()).get("api", {}).get("port", 0))
    print("City started", flush=True)
    signal.pause()  # a live owned controller, discovered through /proc, never a PID file
if ct == "gc" and ca[:1] == ["stop"]:
    for pid in controller_pids():
        try: os.kill(pid, signal.SIGTERM)
        except ProcessLookupError: pass
if ct in ("ip", "ss", "firewall-cmd", "sysctl", "nft", "iptables"):
    with (cr / "calls.jsonl").open("a") as out: out.write(json.dumps(dict(tool=ct, args=ca)) + "\n")
    if ct == "ip":
        address = co.get("route_v4", "192.0.2.19")
        if not address: sys.exit(1)
        if "-j" in ca or "-json" in ca:
            if "addr" in ca or "address" in ca: print(json.dumps([dict(ifname="fixture0", addr_info=[dict(family="inet", local=address, prefixlen=24)])]))
            else: print(json.dumps([dict(dst="default", gateway="192.0.2.1", dev="fixture0", prefsrc=address, src=address)]))
        else: print("default via 192.0.2.1 dev fixture0 src " + address)
    elif ct == "ss":
        if co.get("ss_error"): sys.exit(71)
        cfg = cr / "channel-city.toml"
        pids = controller_pids()
        phase = "during" if pids else "after" if cfg.exists() else "before"
        listen = tomllib.loads(cfg.read_text()).get("session", {}).get("k8s", {}).get("channel_listen", "") if cfg.exists() else ""
        row = dict(phase=phase, address=listen)
        with (cr / "channel-ss.jsonl").open("a") as out: out.write(json.dumps(row) + "\n")
        if listen and (pids or (phase == "after" and co.get("listener_leftover"))):
            foreign = co.get('foreign_listener') or not pids
            owner, pid = ('foreign', 777) if foreign else ('gc', pids[0])
            print('LISTEN 0 4096 ' + listen + ' 0.0.0.0:* users:(("' + owner + '",pid=' + str(pid) + ',fd=9))')
    else: sys.exit(73)
    sys.exit(0)
if ct == "kubectl" and ca[:2] == ["auth", "whoami"] and not co.get("whoami_unavailable"):
    with (cr / "calls.jsonl").open("a") as out: out.write(json.dumps(dict(tool=ct, args=ca)) + "\n")
    print("fixture-audited-user")  # the identity the API server audits, from kubectl auth whoami
    sys.exit(0)
if ct == "kubectl" and ("exec" in ca or "run" in ca) and co.get("dial_failure"):
    with (cr / "calls.jsonl").open("a") as out: out.write(json.dumps(dict(tool=ct, args=ca)) + "\n")
    print("fixture: pod cannot dial the proposed authenticated endpoint", file=sys.stderr)
    sys.exit(72)
`

func kindChannelCalls(t *testing.T, f *kindHarnessFixture) []kindToolCallFixture {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.root, "calls.jsonl"))
	if os.IsNotExist(err) || (err == nil && len(strings.TrimSpace(string(body))) == 0) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return f.calls(t)
}

// kindChannelProblems returns the runtime_channel problems the report recorded, for a failure message.
func kindChannelProblems(f *kindHarnessFixture) string {
	body, err := os.ReadFile(filepath.Join(f.reportDir, "report.json"))
	if err != nil {
		return "no report.json: " + err.Error()
	}
	var report struct {
		Channel struct {
			Problems []string
		} `json:"runtime_channel"`
	}
	if err := json.Unmarshal(body, &report); err != nil {
		return "unreadable report.json: " + err.Error()
	}
	return "channel problems: " + strings.Join(report.Channel.Problems, "; ")
}
