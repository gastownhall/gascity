//go:build integration

package k8s

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/gastownhall/gascity/internal/testutil"
)

// The only synthetic transport dependency is Kubernetes. Authentication,
// protocol negotiation, frame dispatch and process execution are the real
// hub/box composition through the architect's approved facade.
type channelAdapterRig struct {
	hub    *boxchannel.Hub
	config boxchannel.HubConfig
}

func newChannelAdapterRig(t *testing.T, mutate func(*boxchannel.HubConfig)) *channelAdapterRig {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	root := t.TempDir()
	cfg := boxchannel.HubConfig{
		Endpoint: "wss://" + l.Addr().String(), TLSMode: "pinned",
		MasterKeyPath: filepath.Join(root, "private", "master"), IdentityDir: filepath.Join(root, "identity"),
		HandshakeDeadline: 2 * time.Second, HelloCap: 4096, MaxPreAuth: 4,
		PingInterval: 5 * time.Second, MissedPings: 3, ExecDeadline: 30 * time.Second,
		CancelGrace: 50 * time.Millisecond, ReconnectMin: time.Second, ReconnectMax: 30 * time.Second,
		MaxInflight: 4, OutputCap: 512 << 10,
		PodSynced: func() bool { return true },
		VerifyPod: func(context.Context, string, string, string) (bool, error) { return true, nil },
		Meter:     noop.NewMeterProvider().Meter("channel-adapter-test"),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	hub, err := boxchannel.NewHub(cfg)
	if err != nil || hub == nil {
		t.Fatalf("constructing the real channel facade: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- hub.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("stopping the city's hub: %v", err)
			}
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("hub retained a connection handler after cancellation")
		}
	})
	return &channelAdapterRig{hub: hub, config: cfg}
}

func (r *channelAdapterRig) box(t *testing.T, session, launch, podName, podUID string) {
	t.Helper()
	data, err := r.hub.BoxSecretData(session, launch)
	if err != nil {
		t.Fatal(err)
	}
	r.boxFromData(t, data, session, launch, podName, podUID)
}

func (r *channelAdapterRig) boxFromData(t *testing.T, data map[string][]byte, session, launch, podName, podUID string) {
	t.Helper()
	mount := boxchannel.AgentConfig{SecretDir: t.TempDir(), PodInfoDir: t.TempDir()}
	for name, value := range data {
		if err := os.WriteFile(filepath.Join(mount.SecretDir, name), value, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"session": session, "launch_id": launch, "pod_name": podName, "pod_uid": podUID} {
		if err := os.WriteFile(filepath.Join(mount.PodInfoDir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var diagnostics channelAdapterLog
	go func() {
		_, err := boxchannel.Serve(ctx, mount, []string{"/bin/sh", "-c", "exec sleep 86400"}, io.Discard, &diagnostics, nil)
		done <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("stopping the real box: %v (%s)", err, diagnostics.String())
			}
		case <-time.After(testutil.ExecRaceTimeout):
			t.Error("box retained its supervised child or connection loop")
		}
	})
	waitCtx, stop := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer stop()
	if err := r.hub.WaitReady(waitCtx, session, launch); err != nil {
		t.Fatalf("real box did not authenticate and declare proc.exec: %v (%s)", err, diagnostics.String())
	}
}

type channelAdapterLog struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *channelAdapterLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *channelAdapterLog) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

func channelAdapterProvider(t *testing.T, mutate func(*boxchannel.HubConfig)) (*Provider, *fakeK8sOps, *channelAdapterRig) {
	t.Helper()
	p, fake, pod := channelRoutingFixture()
	pod.UID = "pod-session-uid"
	pod.Annotations["gc-launch-id"] = verifierLaunchID
	rig := newChannelAdapterRig(t, func(c *boxchannel.HubConfig) {
		c.VerifyPod = p.verifyChannelPod
		if mutate != nil {
			mutate(c)
		}
	})
	WithChannelHub(rig.hub)(p)
	rig.box(t, pod.Labels["gc-session"], verifierLaunchID, pod.Name, string(pod.UID))
	if gets := countInformerCalls(fake, "getPod"); gets != 1 {
		t.Fatalf("real provider verifier made %d GETs for the admitted hello, want one", gets)
	}
	fake.calls = nil // Seal admission; all subsequent operations must add no GET.
	return p, fake, rig
}

func assertChannelDidNotUseSPDY(t *testing.T, fake *fakeK8sOps) {
	t.Helper()
	if countInformerCalls(fake, "execInPod") != 0 {
		t.Fatalf("channel operation used SPDY: %#v", fake.calls)
	}
	if countInformerCalls(fake, "getPod") != 0 || countInformerCalls(fake, "listPods") > 1 {
		t.Fatalf("steady channel operation added a Kubernetes lookup: %#v", fake.calls)
	}
}

// A strict executable fixture records the actual argv received by the box.
// Existing provider tests already fake these commands at the Kubernetes port;
// here the fixture crosses the real codec and exec boundary instead.
func channelSteadyExecutables(t *testing.T) string {
	t.Helper()
	dir, trace := t.TempDir(), filepath.Join(t.TempDir(), "argv")
	t.Setenv("CHANNEL_ADAPTER_ARGV", trace)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `#!/bin/sh
name=${0##*/}
{ printf '%s\000' "$name" "$@"; printf '\n'; } >> "$CHANNEL_ADAPTER_ARGV"
case "$name:$*" in
  'tmux:has-session -t main'|'pgrep:-f sample-process') exit 0;;
  'tmux:display-message -t main -p #{session_attached}') printf '1\n';;
  'tmux:show-environment -t main EXAMPLE') printf 'EXAMPLE=value\n';;
  'tmux:show-environment -t main GC_SESSION_ID') printf 'GC_SESSION_ID=identity\n';;
  'tmux:set-environment -t main EXAMPLE value with '\''quotes'\''
--'|'tmux:set-environment -t main -u EXAMPLE') exit 0;;
  *) printf 'unexpected fixture argv' >&2; exit 97;;
esac
`
	for _, command := range []string{"tmux", "pgrep"} {
		if err := os.WriteFile(filepath.Join(dir, command), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return trace
}

func TestChannelAdapterEverySteadySiteUsesAuthenticatedBox(t *testing.T) {
	for _, tc := range channelSteadySites() {
		t.Run(tc.name, func(t *testing.T) {
			trace := channelSteadyExecutables(t)
			p, fake, _ := channelAdapterProvider(t, nil)
			pod := fake.pods["pod-session"]
			if tc.name == "Exec" {
				// NUL is valid output but cannot be an operating-system argv
				// byte. The codec's arbitrary-argv case has its own core owner.
				out, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "printf 'raw\\000\\377\\n'"})
				if string(out) != "raw\x00\xff\n" || code != 0 || err != nil {
					t.Fatalf("real byte output = %q, %d, %v", out, code, err)
				}
			} else {
				if got := tc.invoke(p, pod); !reflect.DeepEqual(got, tc.legacy) {
					t.Fatalf("channel result = %#v, want legacy result %#v", got, tc.legacy)
				}
				got, err := os.ReadFile(trace)
				var want bytes.Buffer
				for _, argv := range tc.argv {
					for _, arg := range argv {
						want.WriteString(arg)
						want.WriteByte(0)
					}
					want.WriteByte('\n')
				}
				if err != nil || !bytes.Equal(got, want.Bytes()) {
					t.Fatalf("argv received by box = %q, %v; want %q", got, err, want.Bytes())
				}
			}
			assertChannelDidNotUseSPDY(t, fake)
		})
	}
}

func TestChannelAdapterExitParity(t *testing.T) {
	for _, tc := range []struct {
		name, script, stdout string
		code                 int
	}{
		{name: "success drops stderr", script: "printf 'out\\000\\377'; printf 'ignored error' >&2", stdout: "out\x00\xff"},
		{name: "nonzero with stderr", script: "printf 'out\\000\\377'; printf '  failed\\n' >&2; exit 7", stdout: "out\x00\xff", code: 7},
		{name: "nonzero without stderr", script: "exit 23", code: 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, fake, _ := channelAdapterProvider(t, nil)
			out, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", tc.script})
			if string(out) != tc.stdout || code != tc.code {
				t.Fatalf("exec output/status = %q/%d, want %q/%d", out, code, tc.stdout, tc.code)
			}
			if err != nil {
				t.Fatalf("completed command became a transport error: %v", err)
			}
			assertChannelDidNotUseSPDY(t, fake)
		})
	}
}

func TestChannelAdapterStartFailureIsUnavailableWithoutExit(t *testing.T) {
	p, fake, _ := channelAdapterProvider(t, nil)
	_, code, err := p.Exec(t.Context(), "city/session", []string{filepath.Join(t.TempDir(), "missing-secret-command")})
	var exit execerr.ExitError
	if code != -1 || !errors.Is(err, runtime.ErrRuntimeUnavailable) || errors.As(err, &exit) {
		t.Fatalf("could-not-start = %d, %v; want unavailable without exit status", code, err)
	}
	if strings.Contains(err.Error(), "missing-secret-command") {
		t.Fatal("facade/adapter failure echoed command contents")
	}
	assertChannelDidNotUseSPDY(t, fake)
}

func TestChannelAdapterLivenessPreservesSPDYExitError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\nprintf 'ignored stdout'; printf '  failed\\n' >&2; exit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p, fake, _ := channelAdapterProvider(t, nil)
	alive, definitive, err := p.probeTmuxLiveness(t.Context(), fake.pods["pod-session"])
	if alive || !definitive {
		t.Fatalf("completed nonzero liveness probe = alive %t, definitive %t", alive, definitive)
	}
	var exit execerr.ExitError
	if !errors.As(err, &exit) || !exit.Exited() || exit.ExitStatus() != 7 {
		t.Fatalf("liveness probe lost CodeExitError: %v", err)
	}
	spdyError := fmt.Errorf("exec in pod pod-session: failed: %w", execerr.CodeExitError{Err: errors.New("command terminated with exit code 7"), Code: 7})
	if err.Error() != spdyError.Error() {
		t.Fatalf("channel/SPDY error text differs: %q, want %q", err, spdyError)
	}
	assertChannelDidNotUseSPDY(t, fake)
}

func TestChannelAdapterOutputLimitKeepsConnectionUsable(t *testing.T) {
	p, fake, _ := channelAdapterProvider(t, func(c *boxchannel.HubConfig) { c.OutputCap = 8 })
	_, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "printf 'secret-output-too-long'"})
	if code != -1 || !errors.Is(err, runtime.ErrRuntimeUnavailable) || !strings.Contains(err.Error(), "output_too_large") {
		t.Fatalf("output overflow = %d, %v; want classed unavailable", code, err)
	}
	if strings.Contains(err.Error(), "secret-output-too-long") {
		t.Fatal("output overflow leaked captured contents")
	}
	fake.calls = nil
	out, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "printf ok"})
	if string(out) != "ok" || code != 0 || err != nil {
		t.Fatalf("exec after overflow = %q, %d, %v", out, code, err)
	}
	assertChannelDidNotUseSPDY(t, fake)
}

func TestChannelPeekOverflowIsCountedAndLoggedOncePerSession(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\nprintf 'private-canary-output-too-long'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = meter.Shutdown(context.Background()) })
	p, fake, rig := channelAdapterProvider(t, func(c *boxchannel.HubConfig) {
		c.OutputCap = 8
		c.Meter = meter.Meter("provider-output-cap")
	})
	var diagnostics channelAdapterLog
	p.stderr = &diagnostics
	addRunningPod(fake, "pod-other", "other-session")
	other := fake.pods["pod-other"]
	other.UID = "other-uid"
	other.Annotations = map[string]string{"gc-launch-id": strings.Repeat("ab", 16)}
	rig.box(t, "other-session", other.Annotations["gc-launch-id"], other.Name, string(other.UID))
	fake.calls = nil // Seal the second session's admission too.
	for _, session := range []string{"city/session", "city/session", "other-session", "other-session"} {
		if output, err := p.Peek(session, 40); output != "" || err != nil {
			t.Fatalf("overflowing best-effort Peek = %q, %v", output, err)
		}
	}
	if got := channelAdmissionMetric(t, reader, "gc.runtime_channel.output_too_large"); got != 4 {
		t.Fatalf("four overflowing peeks moved the output metric by %d", got)
	}
	log := diagnostics.String()
	if strings.Count(log, "output_too_large") != 2 {
		t.Fatalf("overflow log must occur once for each distinct session: %q", log)
	}
	if strings.Contains(log, "private-canary") {
		t.Fatal("overflow diagnostic leaked command output")
	}
	if countInformerCalls(fake, "execInPod") != 0 {
		t.Fatal("overflowing Peek fell back to SPDY")
	}
}

func TestChannelAdapterCanceledCallKeepsCauseAndConnection(t *testing.T) {
	p, fake, _ := channelAdapterProvider(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, code, err := p.Exec(ctx, "city/session", []string{"/bin/sh", "-c", "exit 97"})
	if code != -1 || !errors.Is(err, runtime.ErrRuntimeUnavailable) || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled exec = %d, %v; want unavailable wrapping cancellation", code, err)
	}
	fake.calls = nil
	out, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "printf alive"})
	if string(out) != "alive" || code != 0 || err != nil {
		t.Fatalf("exec after caller cancel = %q, %d, %v", out, code, err)
	}
	assertChannelDidNotUseSPDY(t, fake)
}

func TestChannelAdapterAnotherLaunchNeverUsesLiveConnection(t *testing.T) {
	p, fake, _ := channelAdapterProvider(t, nil)
	fake.pods["pod-session"].Annotations["gc-launch-id"] = strings.Repeat("ab", 16)
	_, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "exit 97"})
	if code != -1 || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("different launch used the registered box: %d, %v", code, err)
	}
	assertChannelDidNotUseSPDY(t, fake)
}

func TestChannelAdapterEnabledProviderKeepsLegacyPodOnSPDY(t *testing.T) {
	for _, tc := range channelSteadySites() {
		t.Run(tc.name, func(t *testing.T) {
			p, fake, pod := channelRoutingFixture()
			rig := newChannelAdapterRig(t, nil)
			WithChannelHub(rig.hub)(p)
			if got := tc.invoke(p, pod); !reflect.DeepEqual(got, tc.legacy) {
				t.Fatalf("legacy pod on enabled provider = %#v, want %#v", got, tc.legacy)
			}
			if got := countInformerCalls(fake, "execInPod"); got != len(tc.argv) {
				t.Fatalf("legacy SPDY calls = %d, want %d", got, len(tc.argv))
			}
		})
	}
}
