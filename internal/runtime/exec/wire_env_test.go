package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// wireEnvSentinel is the raw bearer the controller holds in these tests. No
// start config sent to a pack whose boxes are not local may contain it.
const wireEnvSentinel = "raw-bearer-SENTINEL"

// wireEnvHandshakeFails makes a wireEnvFixture's `protocol` op fail.
const wireEnvHandshakeFails = "<handshake fails>"

// Handshakes of packs whose boxes are not declared local: no locality, a
// remote or unknown one, fs.host without locality (undeclared), and a
// version-0 script that prints nothing.
var remoteWireHandshakes = map[string]string{
	"no locality":               `{"version":0,"capabilities":[]}`,
	"remote locality":           `{"version":0,"capabilities":[],"locality":"remote"}`,
	"unknown locality":          `{"version":0,"locality":"cluster"}`,
	"fs.host without locality":  hostFSNoLocality,
	"empty version-0 handshake": ``,
	"failed handshake":          wireEnvHandshakeFails,
}

// Handshakes of packs whose boxes are declared local.
var localWireHandshakes = map[string]string{
	"locality local":         localWithoutFSHost,
	"locality local fs.host": hostFSHandshake,
}

// separableRemoteHandshake un-welds start through the `launch` op and
// declares no locality.
const separableRemoteHandshake = `{"version":0,"capabilities":["proc.provision","proc.launch","proc.exec"]}`

// wireEnvFixture is a pack that records the start config each `start`,
// `provision` or `launch` op receives ($S/<op>.<name>.json). Its `protocol`
// op prints the handshake, or fails for wireEnvHandshakeFails. It answers
// the observe.v1 ops too, so a v2-ready handshake can drive a fresh start.
type wireEnvFixture struct {
	script string
	state  string
}

func newWireEnvFixture(t *testing.T, handshake string) wireEnvFixture {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	protocol := `echo '` + handshake + `'`
	if handshake == wireEnvHandshakeFails {
		protocol = `echo 'handshake broke' >&2; exit 1`
	}
	body := `S='` + state + `'
op="$1"
name="$2"
case "$op" in
  protocol) ` + protocol + ` ;;
  observe)
    cat > /dev/null
    if [ -f "$S/$name.running" ]; then printf '{"state":"running","object":{"id":"o1","created":"c1"}}\n'; else printf '{"state":"absent"}\n'; fi ;;
  start|provision|launch) cat > "$S/$op.$name.json"; : > "$S/$name.running" ;;
  stop) rm -f "$S/$name.running" ;;
  is-running) if [ -f "$S/$name.running" ]; then echo true; else echo false; fi ;;
  is-attached) echo false ;;
  inventory) echo '{}' ;;
  exec) cmd=$(cat); case "$cmd" in *has-session*) exit 1 ;; *) exit 0 ;; esac ;;
  set-meta) cat > /dev/null ;;
  get-meta|remove-meta|peek) exit 0 ;;
  *) exit 2 ;;
esac
`
	return wireEnvFixture{script: writeScript(t, dir, body), state: state}
}

// sent returns the raw config op sent for name, or nil when it never ran.
func (f wireEnvFixture) sent(t *testing.T, op, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.state, op+"."+name+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sentEnv decodes the env of the config op sent for name, failing the test
// when the op never ran.
func (f wireEnvFixture) sentEnv(t *testing.T, op, name string) map[string]string {
	t.Helper()
	data := f.sent(t, op, name)
	if data == nil {
		t.Fatalf("the %s op never ran for %q", op, name)
	}
	var cfg struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("decoding the %s config: %v", op, err)
	}
	if cfg.Env == nil {
		cfg.Env = map[string]string{}
	}
	return cfg.Env
}

// httpCityConfig is the config of a session in a city with an http scope
// whose controller holds a raw token: the projection's controller values,
// and an operator who authored their own token helper and proxy for the box.
func httpCityConfig() runtime.Config {
	return runtime.Config{
		Command: "sleep 300",
		Env: map[string]string{
			"GC_AGENT":                  "mayor",
			"ANTHROPIC_API_KEY":         "provider-credential",
			"BEADS_HTTP_TOKEN":          wireEnvSentinel,
			"BEADS_CREDENTIALS_FILE":    "/controller/home/.config/beads/credentials",
			"BEADS_HTTP_TOKEN_COMMAND":  "/controller/bin/mint-token",
			"BEADS_HTTP_CA_FILE":        "api.gascity.com=/controller/ca.pem",
			"BEADS_HTTP_ALLOW_INSECURE": "",
			"HTTPS_PROXY":               "http://127.0.0.1:3128",
			"no_proxy":                  "localhost",
		},
		OperatorEnv: map[string]string{
			"GC_AGENT":                 "mayor",
			"BEADS_HTTP_TOKEN_COMMAND": "/opt/box/bin/mint-token",
			"HTTPS_PROXY":              "http://egress.cluster:3128",
		},
	}
}

// remoteWireEnv is what a pack whose boxes are not local receives for
// httpCityConfig: no raw token, no controller pointer, the operator's
// pointers with the operator's values, and the rest of the env as it was.
var remoteWireEnv = map[string]string{
	"GC_AGENT":                 "mayor",
	"ANTHROPIC_API_KEY":        "provider-credential",
	"BEADS_HTTP_TOKEN_COMMAND": "/opt/box/bin/mint-token",
	"HTTPS_PROXY":              "http://egress.cluster:3128",
}

// assertRemoteWire checks that the config op sent for session s1 holds
// exactly remoteWireEnv and that no controller value appears anywhere in it.
func assertRemoteWire(t *testing.T, f wireEnvFixture, op string) {
	t.Helper()
	const name = "s1"
	if got := f.sentEnv(t, op, name); !maps.Equal(got, remoteWireEnv) {
		t.Errorf("%s config env = %v, want %v", op, got, remoteWireEnv)
	}
	raw := string(f.sent(t, op, name))
	for _, leak := range []string{wireEnvSentinel, "/controller/", "127.0.0.1:3128"} {
		if strings.Contains(raw, leak) {
			t.Errorf("%s config carries the controller's %q: %s", op, leak, raw)
		}
	}
}

// A welded `start` to a pack whose boxes are not declared local, or whose
// handshake fails, carries no raw token and no controller host pointer: the
// operator's own pointers go through with the operator's values.
func TestWeldedStartToANonLocalPackKeepsHostCredentialsOut(t *testing.T) {
	for label, handshake := range remoteWireHandshakes {
		t.Run(label, func(t *testing.T) {
			f := newWireEnvFixture(t, handshake)
			p := NewProviderForCity(f.script, "city", t.TempDir())
			var warnings bytes.Buffer
			p.setupWarnings = &warnings
			cfg := httpCityConfig()
			if err := p.Start(context.Background(), "s1", cfg); err != nil {
				t.Fatalf("Start: %v", err)
			}
			assertRemoteWire(t, f, "start")
			if cfg.Env["BEADS_HTTP_TOKEN"] != wireEnvSentinel {
				t.Error("the start modified the caller's env")
			}
		})
	}
}

// A separable pack's `provision` and `launch` ops, and the `launch` of a
// relaunch, filter the same way: every op that sends a start config does.
func TestSeparableLaunchToANonLocalPackKeepsHostCredentialsOut(t *testing.T) {
	f := newWireEnvFixture(t, separableRemoteHandshake)
	raw := NewProviderForCity(f.script, "city", t.TempDir())
	raw.setupWarnings = &bytes.Buffer{}
	if !raw.supportsSeparableLaunch() {
		t.Fatal("the fixture's handshake must un-weld start")
	}
	if err := seamBacked(raw).Start(context.Background(), "s1", httpCityConfig()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	assertRemoteWire(t, f, "provision")
	assertRemoteWire(t, f, "launch")

	if err := os.Remove(filepath.Join(f.state, "launch.s1.json")); err != nil {
		t.Fatal(err)
	}
	if err := raw.Relaunch(context.Background(), "s1", httpCityConfig()); err != nil {
		t.Fatalf("Relaunch: %v", err)
	}
	assertRemoteWire(t, f, "launch")
}

// The v2 reconciler starts every session of a v2-ready pack fresh
// (FreshOnly), through startFresh and createFresh rather than Start's own
// path. A welded fresh start's `start` and a separable one's `provision` and
// `launch` filter the same way; the identity a fresh start mints is the only
// env they add.
func TestFreshOnlyStartToANonLocalPackKeepsHostCredentialsOut(t *testing.T) {
	for label, tc := range map[string]struct {
		handshake string
		ops       []string
	}{
		"welded":    {`{"version":0,"capabilities":["observe.v1","report-attachment"]}`, []string{"start"}},
		"separable": {`{"version":0,"capabilities":["observe.v1","report-attachment","proc.provision","proc.launch","proc.exec"]}`, []string{"provision", "launch"}},
	} {
		t.Run(label, func(t *testing.T) {
			f := newWireEnvFixture(t, tc.handshake)
			raw := NewProviderForCity(f.script, "city", t.TempDir())
			raw.setupWarnings = &bytes.Buffer{}
			if !raw.v2Ready() {
				t.Fatal("the fixture's handshake must be v2-ready")
			}
			cfg := httpCityConfig()
			cfg.FreshOnly = true
			if err := seamBacked(raw).Start(context.Background(), "s1", cfg); err != nil {
				t.Fatalf("fresh Start: %v", err)
			}
			for _, op := range tc.ops {
				got := f.sentEnv(t, op, "s1")
				for _, minted := range []string{"GC_INSTANCE_TOKEN", "BEADS_HOLDER_TOKEN"} {
					if got[minted] == "" {
						t.Errorf("%s config lacks the %s a fresh start mints", op, minted)
					}
					delete(got, minted)
				}
				if !maps.Equal(got, remoteWireEnv) {
					t.Errorf("%s config env = %v, want %v plus the minted identity", op, got, remoteWireEnv)
				}
				sent := string(f.sent(t, op, "s1"))
				for _, leak := range []string{wireEnvSentinel, "/controller/", "127.0.0.1:3128"} {
					if strings.Contains(sent, leak) {
						t.Errorf("%s config carries the controller's %q: %s", op, leak, sent)
					}
				}
				if !strings.Contains(sent, `"fresh_only":true`) {
					t.Errorf("%s config is not a fresh-only start's: %s", op, sent)
				}
			}
		})
	}
}

// A pack whose boxes are declared local runs them on the controller's host,
// as tmux does, so it gets the env unchanged, projection and raw token
// included, and no warning.
func TestStartToALocalPackCarriesTheEnvUnchanged(t *testing.T) {
	for label, handshake := range localWireHandshakes {
		t.Run(label, func(t *testing.T) {
			f := newWireEnvFixture(t, handshake)
			p := NewProviderForCity(f.script, "city", t.TempDir())
			var warnings bytes.Buffer
			p.setupWarnings = &warnings
			cfg := httpCityConfig()
			if err := p.Start(context.Background(), "s1", cfg); err != nil {
				t.Fatalf("Start: %v", err)
			}
			if got := f.sentEnv(t, "start", "s1"); !maps.Equal(got, cfg.Env) {
				t.Errorf("start config env = %v, want the session env unchanged %v", got, cfg.Env)
			}
			if strings.Contains(warnings.String(), "BEADS_HTTP_TOKEN") {
				t.Errorf("a local pack warned about the token: %s", warnings.String())
			}
		})
	}
}

// The provider warns once, naming the token but never its value, however
// many sessions it starts; an operator-authored token is dropped too.
func TestNonLocalPackWarnsOnceAboutTheDroppedToken(t *testing.T) {
	f := newWireEnvFixture(t, remoteWireHandshakes["no locality"])
	p := NewProviderForCity(f.script, "city", t.TempDir())
	var warnings bytes.Buffer
	p.setupWarnings = &warnings
	for _, name := range []string{"s1", "s2"} {
		cfg := httpCityConfig()
		cfg.OperatorEnv["BEADS_HTTP_TOKEN"] = "operator-" + wireEnvSentinel
		if err := p.Start(context.Background(), name, cfg); err != nil {
			t.Fatalf("Start %s: %v", name, err)
		}
		if env := f.sentEnv(t, "start", name); env["BEADS_HTTP_TOKEN"] != "" {
			t.Fatalf("%s: BEADS_HTTP_TOKEN reached the pack", name)
		}
	}
	out := warnings.String()
	if n := strings.Count(out, "BEADS_HTTP_TOKEN was not sent"); n != 1 {
		t.Fatalf("token warnings = %d, want 1:\n%s", n, out)
	}
	if !strings.Contains(out, `session "s1"`) || !strings.Contains(out, `city "city"`) {
		t.Errorf("the warning names neither the first session nor the city: %s", out)
	}
	if strings.Contains(out, wireEnvSentinel) {
		t.Errorf("the warning carries the token: %s", out)
	}
}

// A session that holds no token (the projection pins it empty, or a blank
// value) is not warned about, and the empty pin is not sent: an empty value
// would unset a credential the box provides for itself.
func TestNonLocalPackSendsNoTokenPinAndDoesNotWarnWithoutAToken(t *testing.T) {
	for _, token := range []string{"", " \t"} {
		f := newWireEnvFixture(t, remoteWireHandshakes["no locality"])
		p := NewProviderForCity(f.script, "city", t.TempDir())
		var warnings bytes.Buffer
		p.setupWarnings = &warnings
		cfg := httpCityConfig()
		cfg.Env["BEADS_HTTP_TOKEN"] = token
		if err := p.Start(context.Background(), "s1", cfg); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if _, ok := f.sentEnv(t, "start", "s1")["BEADS_HTTP_TOKEN"]; ok {
			t.Errorf("token %q: the start config carries a BEADS_HTTP_TOKEN key", token)
		}
		if strings.Contains(warnings.String(), "BEADS_HTTP_TOKEN") {
			t.Errorf("token %q: warned without a token: %s", token, warnings.String())
		}
	}
}
